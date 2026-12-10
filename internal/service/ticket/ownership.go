package ticket

import (
	"context"
	"errors"

	eventClient "go-projects/order-service/internal/adapter/outbound/externals/event"
	ucEntity "go-projects/order-service/internal/service/entity/ticket"

	"go.uber.org/zap"
)

var (
	ErrNotEventOwner = errors.New("anda bukan pemilik event ini")
	ErrEventNotFound = errors.New("event not found")
)

// authorizeEvent memastikan actor adalah pemilik event. Pemiliknya ditanyakan ke
// backoffice-service; bila tidak bisa dihubungi, akses ditolak.
func (s service) authorizeEvent(ctx context.Context, eventID int64, actor ucEntity.Actor) error {
	if actor.IsAdmin {
		return nil
	}

	event, err := s.External.Event.GetByID(ctx, eventID)
	if err != nil {
		if errors.Is(err, eventClient.ErrEventNotFound) {
			return ErrEventNotFound
		}
		return err
	}

	if !actor.Owns(event.AuthorID) {
		s.logger.Warn("access to another organizer's event rejected",
			zap.Int64("user_id", actor.UserID),
			zap.Int64("event_id", eventID),
		)
		return ErrNotEventOwner
	}
	return nil
}
