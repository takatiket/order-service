package ticket

import (
	"context"
	"errors"
	cacheTicket "go-projects/order-service/internal/adapter/outbound/cache/ticket"
	obEntity "go-projects/order-service/internal/adapter/outbound/entity"
	eventClient "go-projects/order-service/internal/adapter/outbound/externals/event"
	ucEntity "go-projects/order-service/internal/service/entity/ticket"
	"strconv"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

var (
	ErrUserRequired    = errors.New("user tidak dikenali")
	ErrInvalidQuantity = errors.New("jumlah tiket di luar batas yang diizinkan")
	ErrEventEnded      = errors.New("event sudah selesai")
)

// InitOrder menahan slot untuk pembeli selama ReservationTTL. Idempoten per
// (user, event): selama reservasi lama masih hidup, itu yang dikembalikan.
func (s service) InitOrder(ctx context.Context, req ucEntity.InitOrderRequest) (ucEntity.InitOrderResponse, error) {
	var (
		response  ucEntity.InitOrderResponse
		userIdCtx = ctx.Value("x-user-id").(string)
		userId, _ = strconv.ParseInt(userIdCtx, 10, 64)
	)

	// tanpa identitas, semua pemanggil akan berbagi satu reservasi.
	if userId <= 0 {
		return response, ErrUserRequired
	}
	if req.Quantity < 1 || req.Quantity > s.cfg.MaxTicketsPerOrder {
		return response, ErrInvalidQuantity
	}

	// tx_id diterbitkan di awal init order; dipakai sebagai kunci reservasi
	// (cache) sekaligus id transaksi saat purchase nanti.
	txID := uuid.NewString()

	log := s.logger.With(
		zap.String("flow", "init_order"),
		zap.String("tx_id", txID),
		zap.Int64("user_id", userId),
		zap.Int64("event_id", req.EventID),
		zap.Int64("quantity", req.Quantity),
	)
	log.Info("init order requested")

	// ambil event dari backoffice-service (date diisi server-side).
	event, err := s.External.Event.GetByID(ctx, req.EventID)
	if err != nil {
		if errors.Is(err, eventClient.ErrEventNotFound) {
			log.Warn("event not found")
			return response, ErrEventNotFound
		}
		log.Error("failed to fetch event", zap.Error(err))
		return response, err
	}

	now := s.clock()
	end := event.EndDate
	if end.IsZero() {
		end = event.StartDate.Add(24 * time.Hour)
	}
	if now.After(end) {
		return response, ErrEventEnded
	}

	reservation, err := s.Cache.Ticket.Reserve(ctx, obEntity.Reservation{
		TxID:      txID,
		UserID:    userId,
		EventID:   req.EventID,
		Quantity:  req.Quantity,
		Price:     int64(event.Price),
		Date:      event.StartDate.Format("2006-01-02"),
		ExpiresAt: now.Add(s.cfg.ReservationTTL).Unix(),
	}, now)
	if err != nil {
		if errors.Is(err, cacheTicket.ErrQuotaSoldOut) {
			log.Warn("event sold out, reservation rejected")
		} else {
			log.Error("failed to reserve tickets", zap.Error(err))
		}
		return response, err
	}

	if reservation.TxID != txID {
		log.Info("existing reservation returned", zap.String("existing_tx_id", reservation.TxID))
	} else {
		log.Info("init order initiated successfully")
	}
	return ucEntity.InitOrderResponse{
		TxID:      reservation.TxID,
		Date:      reservation.Date,
		EventID:   reservation.EventID,
		Quantity:  reservation.Quantity,
		Price:     reservation.Price,
		ExpiresAt: time.Unix(reservation.ExpiresAt, 0).UTC(),
	}, nil
}

type IInitOrder interface {
	InitOrder(ctx context.Context, req ucEntity.InitOrderRequest) (ucEntity.InitOrderResponse, error)
}
