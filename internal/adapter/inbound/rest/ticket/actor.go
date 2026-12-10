package ticket

import (
	"errors"

	baseEntity "go-projects/order-service/internal/adapter/inbound/rest/entity"
	ucEntity "go-projects/order-service/internal/service/entity/ticket"
	ticketService "go-projects/order-service/internal/service/ticket"
	"go-projects/order-service/pkg/token"

	"github.com/gofiber/fiber/v2"
)

// actorFrom membaca identitas yang ditaruh middleware Auth. Tanpa middleware
// hasilnya Actor kosong, yang tidak memiliki event apa pun.
func actorFrom(fctx *fiber.Ctx) ucEntity.Actor {
	userID, _ := fctx.Locals("user-id").(int64)
	role, _ := fctx.Locals("role").(string)
	return ucEntity.Actor{UserID: userID, IsAdmin: role == token.RoleAdmin}
}

// ownerError membalas 403/404 untuk kegagalan cek kepemilikan; error lain
// diteruskan apa adanya.
func ownerError(fctx *fiber.Ctx, err error) error {
	var status int
	switch {
	case errors.Is(err, ticketService.ErrNotEventOwner):
		status = fiber.StatusForbidden
	case errors.Is(err, ticketService.ErrEventNotFound):
		status = fiber.StatusNotFound
	default:
		return err
	}
	return fctx.Status(status).JSON(
		baseEntity.BaseResponse{}.ToResponse(err.Error(), status, nil, nil),
	)
}
