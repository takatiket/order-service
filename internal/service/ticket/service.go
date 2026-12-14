package ticket

import (
	"time"

	"go-projects/order-service/config"
	"go-projects/order-service/internal/adapter/outbound"
	"go-projects/order-service/pkg"
)

type TicketService interface {
	IPurchase
	IPurchaseCallback
	IRedeem
	IInitOrder
	IListEventTickets
	ISweeper
}

type service struct {
	outbound.Outbound
	cache      *pkg.Redis
	repository *pkg.SQL
	logger     *pkg.Logger
	cfg        config.ReservationConfig
	// now: nil = time.Now (diganti di test).
	now func() time.Time
}

func (s service) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func New(
	outbound outbound.Outbound,
	pkg pkg.Package,
) TicketService {
	return &service{
		Outbound:   outbound,
		cache:      pkg.Cache,
		repository: pkg.DB,
		logger:     pkg.Log,
		cfg:        config.LoadReservationConfig(),
	}
}
