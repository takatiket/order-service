package ticket

import (
	"context"
	ucEntity "go-projects/order-service/internal/service/entity/ticket"
)

// ListEventTickets mengembalikan seluruh tiket sebuah event beserta email
// peserta (pengelolaan sisi author).
func (s service) ListEventTickets(ctx context.Context, eventID int64, actor ucEntity.Actor) (ucEntity.ListEventTicketsResponse, error) {
	if err := s.authorizeEvent(ctx, eventID, actor); err != nil {
		return ucEntity.ListEventTicketsResponse{}, err
	}

	rows, err := s.Repository.UserTicket.ListByEventWithEmail(ctx, s.repository.DB, eventID)
	if err != nil {
		return ucEntity.ListEventTicketsResponse{}, err
	}
	return ucEntity.ToListEventTicketsResponse(eventID, rows), nil
}

type IListEventTickets interface {
	ListEventTickets(ctx context.Context, eventID int64, actor ucEntity.Actor) (ucEntity.ListEventTicketsResponse, error)
}
