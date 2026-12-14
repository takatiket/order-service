package ticket

import (
	"context"
	"database/sql"
	"strconv"
	"time"

	obEntity "go-projects/order-service/internal/adapter/outbound/entity"
	ucEvent "go-projects/order-service/internal/service/entity/event"
	ucEntity "go-projects/order-service/internal/service/entity/ticket"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// claimLock: lama reservasi dikunci untuk satu claim; jauh di atas durasi
// request normal.
const claimLock = 2 * time.Minute

func (s service) Purchase(ctx context.Context, req ucEntity.PurchaseRequest) (response ucEntity.PurchaseResponse, err error) {
	var (
		orm                 = s.repository.DB
		userIdCtx           = ctx.Value("x-user-id").(string)
		userId, _           = strconv.ParseInt(userIdCtx, 10, 64)
		quotaTouched        bool
		committed           bool
		decrementedEventID  int64
		decrementedQuantity int64
		paymentUrl          string
		reference           string
	)

	// reservasi dikunci untuk claim ini; hanya pemiliknya yang bisa.
	reservation, err := s.Cache.Ticket.LockReservation(ctx, req.TxID, userId, s.clock(), claimLock)
	if err != nil {
		return response, err
	}

	// Gagal sebelum transaksi tersimpan: lepas kunci supaya pembeli bisa mencoba
	// lagi, dan kembalikan kuota final bila sempat dipotong. DecrementQuota
	// adalah panggilan HTTP, tidak ikut DB transaction lokal; pengembaliannya
	// berdasar tx_id sehingga aman walau hasil potongnya tidak diketahui.
	defer func() {
		if err == nil || committed {
			return
		}
		if quotaTouched {
			s.releaseQuotaHold(ctx, decrementedEventID, decrementedQuantity, req.TxID)
		}
		if unlockErr := s.Cache.Ticket.UnlockReservation(context.WithoutCancel(ctx), req.TxID); unlockErr != nil {
			s.logger.Error("failed to unlock reservation", zap.String("tx_id", req.TxID), zap.Error(unlockErr))
		}
	}()

	// ambil event dari backoffice-service (tanpa validasi tanggal; date sudah
	// ditentukan server-side).
	event, err := s.External.Event.GetByID(ctx, reservation.EventID)
	if err != nil {
		return response, err
	}

	// event ber-form: email peserta + jawaban formulir (payload checkout) wajib &
	// divalidasi di sini. Event tanpa form melewati langkah ini.
	formFields, err := s.External.Event.GetFormFieldsByEvent(ctx, event.ID)
	if err != nil {
		return response, err
	}
	registration := ucEvent.SubmitRegistrationRequest{
		UserID:  userId,
		EventID: event.ID,
		Email:   req.Email,
		Answers: req.Answers,
	}
	if len(formFields) > 0 {
		if err = registration.Validate(formFields); err != nil {
			return response, err
		}
	}

	// masa berlaku tiket: pakai end date kalau event multi-hari, selain itu start date.
	validUntil := event.StartDate
	if !event.EndDate.IsZero() {
		validUntil = event.EndDate
	}

	// if event are free, then the transaction is automatically successful and tickets are issued immediately.
	status := obEntity.TransactionStatusPending
	if reservation.Price == 0 {
		status = obEntity.TransactionStatusSuccessful
	}

	trx := orm.Begin()
	defer func() {
		if r := recover(); r != nil {
			trx.Rollback()
		}
	}()

	// tax/admin_fee/amount_deduction/promo dibiarkan nol/null; diisi setelah
	// call payment gateway tersedia.
	transaction := obEntity.Transaction{
		TxID:     reservation.TxID,
		UserID:   userId,
		EventID:  event.ID,
		AuthorID: sql.NullInt64{Int64: event.AuthorID, Valid: event.AuthorID > 0},
		Status:   status,
		Quantity: reservation.Quantity,
		Amount:   event.Price * float64(reservation.Quantity),
	}
	if reservation.Price != 0 {
		expiresAt := s.clock().Add(s.cfg.PaymentTTL)
		transaction.ExpiresAt = &expiresAt
		if req.PaymentMethod != "" {
			transaction.PaymentMethod = sql.NullString{String: req.PaymentMethod, Valid: true}
		}
	}
	if err = s.Repository.Transaction.Create(ctx, trx, transaction); err != nil {
		trx.Rollback()
		return response, err
	}

	// registrasi peserta (create-or-update) bila event ber-form; disimpan dalam
	// transaksi yang sama dengan order.
	if len(formFields) > 0 {
		reg := registration.ToObEntity()
		if err = s.Repository.UserRegistration.Upsert(ctx, trx, &reg); err != nil {
			trx.Rollback()
			return response, err
		}
	}

	// Free event, issue tickets immediately. Paid event, wait for payment gateway callback to issue tickets.
	if reservation.Price == 0 {
		// decrement quota_remaining di backoffice-service. Ini panggilan HTTP,
		// bukan lagi bagian dari trx lokal — lihat defer kompensasi di atas.
		quotaTouched = true
		decrementedEventID = event.ID
		decrementedQuantity = reservation.Quantity
		if err = s.External.Event.DecrementQuota(ctx, event.ID, reservation.Quantity, reservation.TxID); err != nil {
			trx.Rollback()
			return response, err
		}

		for i := 0; i < int(reservation.Quantity); i++ {
			ticket := obEntity.UserTicket{
				UserID:     userId,
				EventID:    event.ID,
				Code:       uuid.NewString(),
				Status:     obEntity.UserTicketStatusActive,
				ValidUntil: validUntil,
			}
			if err = s.Repository.UserTicket.Create(ctx, trx, ticket); err != nil {
				trx.Rollback()
				return response, err
			}
		}

		// TODO(email): distribusikan tiket ke email pendaftaran (belum ada login).
		// Email tersimpan wajib di user_registrations; ambil via (user, event) lalu
		// kirim lewat mailer. Pengiriman ditunda — mekanisme email menyusul.
	}

	if err = trx.Commit().Error; err != nil {
		return response, err
	}

	committed = true

	// slot kini dipegang transaksi. Bila penghapusan gagal, sweeper yang
	// membersihkan (transaksinya sudah ada, jadi slot tidak dikembalikan).
	if dropErr := s.Cache.Ticket.CompleteReservation(context.WithoutCancel(ctx), reservation); dropErr != nil {
		s.logger.Error("failed to drop claimed reservation", zap.String("tx_id", reservation.TxID), zap.Error(dropErr))
	}

	if reservation.Price != 0 {
		inquiryResp, inquiryErr := s.External.Duitku.Inquiry(ctx, obEntity.DuitkuInquiryRequest{
			PaymentAmount:   int64(transaction.Amount),
			PaymentMethod:   req.PaymentMethod,
			MerchantOrderId: reservation.TxID,
			ProductDetails:  event.Name,
			Email:           req.Email,
			ItemDetails: []obEntity.DuitkuItemDetail{
				{Name: event.Name, Price: int64(event.Price), Quantity: reservation.Quantity},
			},
			CustomerDetail: obEntity.DuitkuCustomerDetail{
				FirstName: emailLocalPart(req.Email),
				Email:     req.Email,
			},
			ExpiryPeriod: int(s.cfg.PaymentTTL / time.Minute),
		})
		if inquiryErr != nil {
			// transaksi PENDING sudah ter-commit: batalkan & kembalikan slot
			// Redis supaya tidak ada tagihan menggantung / sold out palsu.
			if cancelErr := s.cancelPending(ctx, transaction, "duitku inquiry failed: "+inquiryErr.Error()); cancelErr != nil {
				s.logger.Error("failed to cancel transaction after duitku inquiry failure",
					zap.String("tx_id", reservation.TxID),
					zap.Error(cancelErr),
				)
			}
			return response, inquiryErr
		}
		paymentUrl = inquiryResp.PaymentUrl
		reference = inquiryResp.Reference

		// gagal simpan reference tidak menggagalkan order: tagihan sudah terbit
		// dan callback tetap dicocokkan lewat merchantOrderId (tx_id).
		if saveErr := s.Repository.Transaction.UpdatePayment(ctx, orm, reservation.TxID, reference, paymentUrl); saveErr != nil {
			s.logger.Error("failed to save duitku payment reference",
				zap.String("tx_id", reservation.TxID),
				zap.String("reference", reference),
				zap.Error(saveErr),
			)
		}
	}

	response = ucEntity.PurchaseResponse{Status: status, PaymentUrl: paymentUrl, Reference: reference}
	return response, nil
}

type IPurchase interface {
	Purchase(ctx context.Context, req ucEntity.PurchaseRequest) (ucEntity.PurchaseResponse, error)
}
