package ticket

import (
	"context"
	"database/sql"
	"errors"
	"time"

	obEntity "go-projects/order-service/internal/adapter/outbound/entity"
	trxRepo "go-projects/order-service/internal/adapter/outbound/repository/transaction"

	"go.uber.org/zap"
)

// Transisi status transaksi selalu compare-and-set (UpdateStatus dengan
// fromStatus), sehingga efek sampingnya -- mengembalikan slot Redis, kompensasi
// kuota -- hanya dijalankan oleh pemanggil yang benar-benar memindahkan status.

// cancelPending memfinalkan transaksi PENDING menjadi CANCELLED lalu
// mengembalikan slotnya ke counter Redis. Transaksi yang sudah berpindah status
// (callback lain menang) dibiarkan.
func (s service) cancelPending(ctx context.Context, record obEntity.Transaction, reason string) error {
	cancel := obEntity.Transaction{
		TxID:         record.TxID,
		Status:       obEntity.TransactionStatusCancelled,
		StatusReason: sql.NullString{String: reason, Valid: true},
	}
	if err := s.Repository.Transaction.UpdateStatus(context.WithoutCancel(ctx), s.repository.DB, cancel, obEntity.TransactionStatusPending); err != nil {
		if errors.Is(err, trxRepo.ErrStatusConflict) {
			return nil
		}
		return err
	}

	s.logger.Info("transaction cancelled",
		zap.String("tx_id", record.TxID),
		zap.String("reason", reason),
	)
	s.releaseReservation(ctx, record)
	// percobaan fulfilment yang timeout bisa meninggalkan potongan kuota final.
	s.releaseQuotaHold(ctx, record.EventID, record.Quantity, record.TxID)
	return nil
}

// markRefundRequired memfinalkan transaksi yang sudah dibayar tapi tiketnya
// tidak bisa terbit. Refund diproses manual (Duitku tidak menyediakan API
// refund generik), jadi cukup ditandai + alasan + log untuk ditindaklanjuti
// (antrean refund = transaksi berstatus REFUND_REQUIRED). releaseSlot true bila
// slot Redis transaksi ini belum dikembalikan (asal PENDING/PROCESSING).
func (s service) markRefundRequired(ctx context.Context, record obEntity.Transaction, fromStatus string, cause error, releaseSlot bool) error {
	now := time.Now()
	update := obEntity.Transaction{
		TxID:         record.TxID,
		Status:       obEntity.TransactionStatusRefundRequired,
		PaymentAt:    &now,
		StatusReason: sql.NullString{String: cause.Error(), Valid: true},
	}
	if err := s.Repository.Transaction.UpdateStatus(context.WithoutCancel(ctx), s.repository.DB, update, fromStatus); err != nil {
		if errors.Is(err, trxRepo.ErrStatusConflict) {
			return nil
		}
		return err
	}

	s.logger.Error("paid transaction requires manual refund",
		zap.String("tx_id", record.TxID),
		zap.Int64("event_id", record.EventID),
		zap.Float64("amount", record.Amount),
		zap.NamedError("cause", cause),
	)
	if releaseSlot {
		s.releaseReservation(ctx, record)
	}
	return nil
}

// releaseClaim mengembalikan transaksi PROCESSING ke PENDING setelah kegagalan
// sementara (jaringan/5xx), supaya retry callback Duitku bisa memprosesnya
// lagi. cause dikembalikan apa adanya.
func (s service) releaseClaim(ctx context.Context, record obEntity.Transaction, cause error) error {
	pending := obEntity.Transaction{TxID: record.TxID, Status: obEntity.TransactionStatusPending}
	if err := s.Repository.Transaction.UpdateStatus(context.WithoutCancel(ctx), s.repository.DB, pending, obEntity.TransactionStatusProcessing); err != nil {
		// transaksi tertahan di PROCESSING; diselesaikan sweeper (Fase 3).
		s.logger.Error("failed to release processing claim",
			zap.String("tx_id", record.TxID),
			zap.NamedError("cause", cause),
			zap.Error(err),
		)
	}
	return cause
}

// releaseReservation: INCRBY counter Redis sebanyak quantity transaksi
// (pasangan DECRBY saat init-order). Gagal di sini hanya dilog -- selisihnya
// ditangkap job rekonsiliasi.
func (s service) releaseReservation(ctx context.Context, record obEntity.Transaction) {
	err := s.Cache.Ticket.IncrTicketQuota(context.WithoutCancel(ctx), obEntity.DecrTicketQuotaRequest{
		EventID:  record.EventID,
		Quantity: record.Quantity,
	})
	if err != nil {
		s.logger.Error("failed to release redis ticket quota",
			zap.String("tx_id", record.TxID),
			zap.Int64("event_id", record.EventID),
			zap.Int64("quantity", record.Quantity),
			zap.Error(err),
		)
	}
}

// releaseQuotaHold mengembalikan potongan kuota final milik tx_id di
// backoffice-service. Tidak berefek bila tidak ada potongan.
func (s service) releaseQuotaHold(ctx context.Context, eventID, quantity int64, txID string) {
	if err := s.External.Event.IncrementQuota(context.WithoutCancel(ctx), eventID, quantity, txID); err != nil {
		s.logger.Error("failed to return event quota",
			zap.String("tx_id", txID),
			zap.Int64("event_id", eventID),
			zap.Int64("quantity", quantity),
			zap.Error(err),
		)
	}
}
