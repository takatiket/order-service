package ticket

import (
	"context"
	"errors"
	"strings"

	obEntity "go-projects/order-service/internal/adapter/outbound/entity"
	ticketRepo "go-projects/order-service/internal/adapter/outbound/repository/userTicket"
	entity "go-projects/order-service/internal/service/entity/ticket"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

var ErrTicketCodeRequired = errors.New("ticket_code wajib diisi")

// Redeem menandai tiket sudah dipakai (check-in). Validasi status, masa
// berlaku, dan anti double-redeem ditegakkan oleh UPDATE bersyarat di
// repository, jadi tidak perlu lock/trx terpisah di sini.
func (s service) Redeem(ctx context.Context, request entity.RedeemRequest) error {
	code := strings.TrimSpace(request.TicketCode)
	if code == "" {
		return ErrTicketCodeRequired
	}

	// check-in hanya oleh pemilik event tiket tersebut (atau admin).
	if !request.Actor.IsAdmin {
		found, err := s.Repository.UserTicket.GetOneByCode(ctx, s.repository.DB, obEntity.UserTicket{Code: code})
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ticketRepo.ErrTicketNotFound
			}
			return err
		}
		if err := s.authorizeEvent(ctx, found.EventID, request.Actor); err != nil {
			return err
		}
	}

	ticket, err := s.Repository.UserTicket.RedeemTicket(ctx, s.repository.DB, code)
	if err != nil {
		s.logger.Warn("ticket redeem rejected",
			zap.String("ticket_code", code),
			zap.Int64("event_id", ticket.EventID),
			zap.Error(err),
		)
		return err
	}

	s.logger.Info("ticket redeemed",
		zap.Int64("ticket_id", ticket.ID),
		zap.Int64("event_id", ticket.EventID),
	)
	return nil
}

type IRedeem interface {
	Redeem(ctx context.Context, request entity.RedeemRequest) error
}
