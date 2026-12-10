package userTicket

import (
	"context"
	"errors"
	"go-projects/order-service/internal/adapter/outbound/entity"
	"time"

	"gorm.io/gorm"
)

var (
	ErrTicketNotFound        = errors.New("ticket not found")
	ErrTicketAlreadyRedeemed = errors.New("ticket already redeemed")
	ErrTicketExpired         = errors.New("ticket expired")
	ErrTicketNotActive       = errors.New("ticket is not active")
)

// RedeemTicket menandai tiket REDEEMED dengan satu UPDATE bersyarat
// (ACTIVE & belum lewat valid_until), sehingga dua redeem paralel tidak
// mungkin sama-sama sukses. Bila tidak ada baris yang berubah, alasannya dicari
// dari kondisi tiket saat ini.
func (r userTicket) RedeemTicket(ctx context.Context, orm *gorm.DB, code string) (entity.UserTicket, error) {
	now := time.Now()

	res := orm.WithContext(ctx).
		Model(&entity.UserTicket{}).
		Where("code = ? AND status = ? AND valid_until >= ?", code, entity.UserTicketStatusActive, now).
		Updates(map[string]interface{}{
			"status":      entity.UserTicketStatusRedeemed,
			"redeemed_at": now,
		})
	if res.Error != nil {
		return entity.UserTicket{}, res.Error
	}

	var ticket entity.UserTicket
	if err := orm.WithContext(ctx).Where("code = ?", code).First(&ticket).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return entity.UserTicket{}, ErrTicketNotFound
		}
		return entity.UserTicket{}, err
	}

	if res.RowsAffected == 1 {
		return ticket, nil
	}

	switch {
	case ticket.Status == entity.UserTicketStatusRedeemed:
		return ticket, ErrTicketAlreadyRedeemed
	case ticket.Status != entity.UserTicketStatusActive:
		return ticket, ErrTicketNotActive
	default:
		return ticket, ErrTicketExpired
	}
}

type IRedeemTicket interface {
	RedeemTicket(ctx context.Context, orm *gorm.DB, code string) (entity.UserTicket, error)
}
