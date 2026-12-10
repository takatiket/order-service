package ticket

import (
	"errors"
	baseEntity "go-projects/order-service/internal/adapter/inbound/rest/entity"
	"go-projects/order-service/internal/adapter/inbound/rest/ticket/entity"
	ticketRepo "go-projects/order-service/internal/adapter/outbound/repository/userTicket"
	ticketService "go-projects/order-service/internal/service/ticket"

	"github.com/gofiber/fiber/v2"
)

func (h *Handler) Redeem(fctx *fiber.Ctx) error {
	var request entity.RedeemRequest

	if err := fctx.BodyParser(&request); err != nil {
		return fctx.Status(fiber.StatusBadRequest).JSON(
			baseEntity.BaseResponse{}.ToResponse("body tidak valid", fiber.StatusBadRequest, nil, nil),
		)
	}

	ucRequest := request.ToUcEntity()
	ucRequest.Actor = actorFrom(fctx)

	if err := h.Service.Ticket.Redeem(fctx.UserContext(), ucRequest); err != nil {
		status := redeemErrorStatus(err)
		if status == fiber.StatusInternalServerError {
			return err
		}
		return fctx.Status(status).JSON(
			baseEntity.BaseResponse{}.ToResponse(err.Error(), status, nil, nil),
		)
	}

	return fctx.Status(fiber.StatusOK).JSON(
		baseEntity.BaseResponse{}.ToResponse(
			"Redeem Successfully",
			fiber.StatusOK,
			nil,
			nil,
		),
	)
}

func redeemErrorStatus(err error) int {
	switch {
	case errors.Is(err, ticketService.ErrTicketCodeRequired):
		return fiber.StatusBadRequest
	case errors.Is(err, ticketRepo.ErrTicketNotFound), errors.Is(err, ticketService.ErrEventNotFound):
		return fiber.StatusNotFound
	case errors.Is(err, ticketService.ErrNotEventOwner):
		return fiber.StatusForbidden
	case errors.Is(err, ticketRepo.ErrTicketAlreadyRedeemed):
		return fiber.StatusConflict
	case errors.Is(err, ticketRepo.ErrTicketExpired), errors.Is(err, ticketRepo.ErrTicketNotActive):
		return fiber.StatusUnprocessableEntity
	default:
		return fiber.StatusInternalServerError
	}
}
