package ticket

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	obEntity "go-projects/order-service/internal/adapter/outbound/entity"
	eventClient "go-projects/order-service/internal/adapter/outbound/externals/event"
	trxRepo "go-projects/order-service/internal/adapter/outbound/repository/transaction"
	entity "go-projects/order-service/internal/service/entity/ticket"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

var (
	ErrTransactionNotFound = errors.New("transaction not found")
	ErrAmountMismatch      = errors.New("callback amount does not match transaction amount")
	ErrPaymentNotFinal     = errors.New("duitku reports payment is not final yet")
	// callback lain sedang memproses transaksi yang sama (status PROCESSING).
	ErrTransactionInProgress = errors.New("transaction is being processed")
)

// PurchaseCallback memproses notifikasi status pembayaran Duitku. Aman
// dipanggil berulang & paralel: setiap transisi status compare-and-set, dan
// hanya satu callback yang bisa mengklaim PENDING -> PROCESSING.
//
// Error yang dikembalikan menentukan balasan HTTP (lihat handler): nil = 200
// (Duitku berhenti retry), error sementara = non-2xx (Duitku retry).
func (s service) PurchaseCallback(ctx context.Context, req entity.PurchaseCallbackRequest) error {
	orm := s.repository.DB
	log := s.logger.With(
		zap.String("flow", "purchase_callback"),
		zap.String("tx_id", req.MerchantOrderId),
	)

	if _, err := s.External.Duitku.Callback(ctx, obEntity.DuitkuCallbackRequest{
		Amount:          req.Amount,
		MerchantOrderId: req.MerchantOrderId,
		Signature:       req.Signature,
		RawBody:         req.RawBody,
		RawHeader:       req.RawHeader,
	}); err != nil {
		log.Warn("callback rejected", zap.Error(err))
		return err
	}

	record, err := s.Repository.Transaction.GetByTxID(ctx, orm, req.MerchantOrderId)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrTransactionNotFound
		}
		return err
	}

	if !amountMatches(req.Amount, record.Amount) {
		log.Warn("callback amount mismatch", zap.String("amount", req.Amount), zap.Float64("expected", record.Amount))
		return ErrAmountMismatch
	}

	// idempotent: Duitku bisa mengirim ulang notifikasi. Hanya PENDING yang
	// diproses; CANCELLED tetap dicek karena bisa jadi tagihannya ternyata
	// dibayar (mis. inquiry timeout tapi tagihan tetap terbit).
	switch record.Status {
	case obEntity.TransactionStatusPending, obEntity.TransactionStatusCancelled:
	case obEntity.TransactionStatusProcessing:
		return ErrTransactionInProgress
	default:
		log.Info("callback ignored: transaction already final", zap.String("status", record.Status))
		return nil
	}

	// resultCode di callback tidak dipercaya mentah-mentah: status final
	// diambil dari API cek transaksi Duitku.
	check, err := s.External.Duitku.TransactionCheck(ctx, obEntity.DuitkuTransactionCheckRequest{
		MerchantOrderId: record.TxID,
	})
	if err != nil {
		return err
	}
	if !amountMatches(check.Amount, record.Amount) {
		log.Warn("transaction check amount mismatch", zap.String("amount", check.Amount), zap.Float64("expected", record.Amount))
		return ErrAmountMismatch
	}
	if check.StatusCode != req.ResultCode {
		log.Warn("duitku callback resultCode differs from transaction check",
			zap.String("callback_result_code", req.ResultCode),
			zap.String("check_status_code", check.StatusCode),
		)
	}

	switch check.StatusCode {
	case obEntity.DuitkuResultCodeSuccess:
		if record.Status == obEntity.TransactionStatusCancelled {
			// slot Redis sudah dikembalikan saat dibatalkan.
			return s.markRefundRequired(ctx, record, obEntity.TransactionStatusCancelled,
				errors.New("paid after transaction was cancelled"), false)
		}
		return s.completePaidTransaction(ctx, record, log)

	case obEntity.DuitkuResultCodeFailed:
		if record.Status == obEntity.TransactionStatusCancelled {
			return nil
		}
		return s.cancelPending(ctx, record, "payment failed or expired at duitku")

	default:
		return ErrPaymentNotFinal
	}
}

// completePaidTransaction menjalankan alur sukses (§4.3 IMPLEMENTATION_PLAN):
// klaim PENDING -> PROCESSING lalu fulfilPaidTransaction.
func (s service) completePaidTransaction(ctx context.Context, record obEntity.Transaction, log *zap.Logger) error {
	claim := obEntity.Transaction{TxID: record.TxID, Status: obEntity.TransactionStatusProcessing}
	if err := s.Repository.Transaction.UpdateStatus(ctx, s.repository.DB, claim, obEntity.TransactionStatusPending); err != nil {
		if errors.Is(err, trxRepo.ErrStatusConflict) {
			return s.concurrentOutcome(ctx, record.TxID)
		}
		return err
	}
	return s.fulfilPaidTransaction(ctx, record, log)
}

// fulfilPaidTransaction memproses transaksi PROCESSING: kurangi kuota final di
// backoffice lalu terbitkan tiket + SUCCESSFUL dalam satu trx lokal. Aman
// diulang (dipakai sweeper) karena potongan kuota idempoten per tx_id.
func (s service) fulfilPaidTransaction(ctx context.Context, record obEntity.Transaction, log *zap.Logger) error {
	event, err := s.External.Event.GetByID(ctx, record.EventID)
	if err != nil {
		if errors.Is(err, eventClient.ErrEventNotFound) {
			return s.markRefundRequired(ctx, record, obEntity.TransactionStatusProcessing, err, true)
		}
		return s.releaseClaim(ctx, record, err)
	}
	validUntil := event.StartDate
	if !event.EndDate.IsZero() {
		validUntil = event.EndDate
	}

	if err := s.External.Event.DecrementQuota(ctx, record.EventID, record.Quantity, record.TxID); err != nil {
		// kegagalan permanen: uang sudah masuk tapi tiket tidak mungkin terbit.
		if errors.Is(err, eventClient.ErrInsufficientQuota) || errors.Is(err, eventClient.ErrEventNotFound) {
			return s.markRefundRequired(ctx, record, obEntity.TransactionStatusProcessing, err, true)
		}
		// jaringan/5xx: kembali ke PENDING untuk dicoba ulang oleh retry Duitku.
		return s.releaseClaim(ctx, record, err)
	}

	if err := s.issuePaidTickets(ctx, record, validUntil); err != nil {
		// pemroses lain sudah memfinalkan: potongan kuotanya dipakai tiket itu,
		// jangan dikembalikan.
		if errors.Is(err, trxRepo.ErrStatusConflict) {
			return s.concurrentOutcome(ctx, record.TxID)
		}
		s.releaseQuotaHold(ctx, record.EventID, record.Quantity, record.TxID)
		return s.releaseClaim(ctx, record, err)
	}

	// TODO(email): distribusikan tiket ke email pendaftaran, sama seperti
	// free event di Purchase (menyusul bareng mekanisme email, Fase 4).

	log.Info("paid transaction completed", zap.Int64("event_id", record.EventID), zap.Int64("quantity", record.Quantity))
	return nil
}

// issuePaidTickets menerbitkan quantity tiket dan memfinalkan transaksi
// PROCESSING -> SUCCESSFUL secara atomik.
func (s service) issuePaidTickets(ctx context.Context, record obEntity.Transaction, validUntil time.Time) error {
	return s.repository.DB.Transaction(func(trx *gorm.DB) error {
		for i := int64(0); i < record.Quantity; i++ {
			ticket := obEntity.UserTicket{
				UserID:     record.UserID,
				EventID:    record.EventID,
				Code:       uuid.NewString(),
				Status:     obEntity.UserTicketStatusActive,
				ValidUntil: validUntil,
			}
			if err := s.Repository.UserTicket.Create(ctx, trx, ticket); err != nil {
				return err
			}
		}

		now := time.Now()
		done := obEntity.Transaction{TxID: record.TxID, Status: obEntity.TransactionStatusSuccessful, PaymentAt: &now}
		if err := s.Repository.Transaction.UpdateStatus(ctx, trx, done, obEntity.TransactionStatusProcessing); err != nil {
			return fmt.Errorf("finalize transaction: %w", err)
		}
		return nil
	})
}

// concurrentOutcome dipanggil saat klaim PENDING -> PROCESSING kalah dari
// callback lain: sukses (no-op) bila transaksi sudah final, selain itu minta
// Duitku mencoba lagi nanti.
func (s service) concurrentOutcome(ctx context.Context, txID string) error {
	current, err := s.Repository.Transaction.GetByTxID(ctx, s.repository.DB, txID)
	if err != nil {
		return err
	}
	switch current.Status {
	case obEntity.TransactionStatusPending, obEntity.TransactionStatusProcessing:
		return ErrTransactionInProgress
	default:
		return nil
	}
}

// amountMatches membandingkan amount string dari Duitku dengan amount lokal.
// Inquiry mengirim int64(amount), jadi perbandingan di level rupiah bulat.
func amountMatches(raw string, expected float64) bool {
	v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return false
	}
	return int64(v) == int64(expected)
}

type IPurchaseCallback interface {
	PurchaseCallback(ctx context.Context, req entity.PurchaseCallbackRequest) error
}
