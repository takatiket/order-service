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

// paymentExpiry: batas bayar transaksi berbayar. Dikirim ke Duitku sebagai
// expiryPeriod (menit) dan disimpan sebagai transactions.expires_at.
const paymentExpiry = 60 * time.Minute

func (s service) Purchase(ctx context.Context, req ucEntity.PurchaseRequest) (response ucEntity.PurchaseResponse, err error) {
	var (
		orm                 = s.repository.DB
		userIdCtx           = ctx.Value("x-user-id").(string)
		userId, _           = strconv.ParseInt(userIdCtx, 10, 64)
		quotaDecremented    bool
		decrementedEventID  int64
		decrementedQuantity int64
		paymentUrl          string
		reference           string
	)

	// Kompensasi saga: DecrementQuota kini panggilan HTTP ke backoffice-service,
	// jadi tidak lagi ikut DB transaction lokal di bawah. Kalau langkah setelah
	// decrement gagal (insert tiket / commit), kuota di backoffice-service harus
	// dikembalikan manual di sini.
	defer func() {
		if err != nil && quotaDecremented {
			if compErr := s.External.Event.IncrementQuota(context.Background(), decrementedEventID, decrementedQuantity); compErr != nil {
				s.logger.Error("failed to compensate event quota after failed purchase",
					zap.Int64("event_id", decrementedEventID),
					zap.Int64("quantity", decrementedQuantity),
					zap.Error(compErr),
				)
			}
		}
	}()

	// ambil payload init order dari cache; reservasi di-key oleh tx_id yang
	// sudah diterbitkan saat InitOrder.
	cachedInitOrder, err := s.Cache.Ticket.GetInitOrder(ctx, obEntity.CacheInitOrderRequest{TxID: req.TxID})
	if err != nil {
		return response, err
	}

	// ambil event dari backoffice-service (tanpa validasi tanggal; date sudah
	// ditentukan server-side).
	event, err := s.External.Event.GetByID(ctx, cachedInitOrder.EventID)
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
	if cachedInitOrder.Price == 0 {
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
		TxID:     cachedInitOrder.TxID,
		UserID:   userId,
		EventID:  event.ID,
		AuthorID: sql.NullInt64{Int64: event.AuthorID, Valid: event.AuthorID > 0},
		Status:   status,
		Quantity: cachedInitOrder.Quantity,
		Amount:   event.Price * float64(cachedInitOrder.Quantity),
	}
	if cachedInitOrder.Price != 0 {
		expiresAt := time.Now().Add(paymentExpiry)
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
	if cachedInitOrder.Price == 0 {
		// decrement quota_remaining di backoffice-service. Ini panggilan HTTP,
		// bukan lagi bagian dari trx lokal — lihat defer kompensasi di atas.
		if err = s.External.Event.DecrementQuota(ctx, event.ID, cachedInitOrder.Quantity); err != nil {
			trx.Rollback()
			return response, err
		}
		quotaDecremented = true
		decrementedEventID = event.ID
		decrementedQuantity = cachedInitOrder.Quantity

		for i := 0; i < int(cachedInitOrder.Quantity); i++ {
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

	// Order sudah terbentuk; bersihkan cache init order (key tx_id).
	s.Cache.Ticket.ClearInitOrder(ctx, obEntity.CacheInitOrderRequest{TxID: cachedInitOrder.TxID})

	if cachedInitOrder.Price != 0 {
		inquiryResp, inquiryErr := s.External.Duitku.Inquiry(ctx, obEntity.DuitkuInquiryRequest{
			PaymentAmount:   int64(transaction.Amount),
			PaymentMethod:   req.PaymentMethod,
			MerchantOrderId: cachedInitOrder.TxID,
			ProductDetails:  event.Name,
			Email:           req.Email,
			ItemDetails: []obEntity.DuitkuItemDetail{
				{Name: event.Name, Price: int64(event.Price), Quantity: cachedInitOrder.Quantity},
			},
			CustomerDetail: obEntity.DuitkuCustomerDetail{
				FirstName: emailLocalPart(req.Email),
				Email:     req.Email,
			},
			ExpiryPeriod: int(paymentExpiry / time.Minute),
		})
		if inquiryErr != nil {
			// transaksi PENDING sudah ter-commit: batalkan & kembalikan slot
			// Redis supaya tidak ada tagihan menggantung / sold out palsu.
			if cancelErr := s.cancelPending(ctx, transaction, "duitku inquiry failed: "+inquiryErr.Error()); cancelErr != nil {
				s.logger.Error("failed to cancel transaction after duitku inquiry failure",
					zap.String("tx_id", cachedInitOrder.TxID),
					zap.Error(cancelErr),
				)
			}
			return response, inquiryErr
		}
		paymentUrl = inquiryResp.PaymentUrl
		reference = inquiryResp.Reference

		// gagal simpan reference tidak menggagalkan order: tagihan sudah terbit
		// dan callback tetap dicocokkan lewat merchantOrderId (tx_id).
		if saveErr := s.Repository.Transaction.UpdatePayment(ctx, orm, cachedInitOrder.TxID, reference, paymentUrl); saveErr != nil {
			s.logger.Error("failed to save duitku payment reference",
				zap.String("tx_id", cachedInitOrder.TxID),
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
