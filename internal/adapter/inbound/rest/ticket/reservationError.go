package ticket

import (
	"errors"

	cacheTicket "go-projects/order-service/internal/adapter/outbound/cache/ticket"
	ticketService "go-projects/order-service/internal/service/ticket"

	"github.com/gofiber/fiber/v2"
)

// reservationErrorStatus memetakan error init-order/claim ke status HTTP;
// 500 = bukan error yang dikenal.
func reservationErrorStatus(err error) int {
	switch {
	case errors.Is(err, ticketService.ErrUserRequired):
		return fiber.StatusUnauthorized
	case errors.Is(err, ticketService.ErrInvalidQuantity):
		return fiber.StatusBadRequest
	case errors.Is(err, ticketService.ErrEventNotFound), errors.Is(err, cacheTicket.ErrReservationNotFound):
		return fiber.StatusNotFound
	case errors.Is(err, cacheTicket.ErrReservationForbidden):
		return fiber.StatusForbidden
	case errors.Is(err, cacheTicket.ErrQuotaSoldOut), errors.Is(err, cacheTicket.ErrReservationBusy):
		return fiber.StatusConflict
	case errors.Is(err, cacheTicket.ErrReservationExpired), errors.Is(err, ticketService.ErrEventEnded):
		return fiber.StatusGone
	default:
		return fiber.StatusInternalServerError
	}
}
