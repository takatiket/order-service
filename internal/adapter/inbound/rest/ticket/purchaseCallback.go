package ticket

import (
	"encoding/json"
	"errors"
	"net/http"

	"go-projects/order-service/internal/adapter/inbound/rest/ticket/entity"
	"go-projects/order-service/internal/adapter/outbound/externals/duitku"
	ticketService "go-projects/order-service/internal/service/ticket"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/log"
)

// PurchaseCallback menerima notifikasi callback Duitku
// (application/x-www-form-urlencoded, lihat entity.PurchaseCallbackRequest).
// 200 berarti notifikasi selesai diproses (termasuk duplikat / no-op) sehingga
// Duitku berhenti retry; non-2xx dipakai untuk kegagalan yang layak dicoba
// ulang (jaringan, transaksi sedang diproses callback lain) atau payload yang
// ditolak (signature/amount salah).
func (h *Handler) PurchaseCallback(fctx *fiber.Ctx) error {
	var request entity.PurchaseCallbackRequest

	if err := fctx.BodyParser(&request); err != nil {
		log.Errorw("failed to parse duitku callback payload", "error", err)
		return fctx.Status(fiber.StatusBadRequest).SendString("BAD REQUEST")
	}

	uc := request.ToUcEntity()
	uc.RawBody = string(fctx.Body())
	uc.RawHeader = callbackHeaders(fctx)

	if err := h.Service.Ticket.PurchaseCallback(fctx.UserContext(), uc); err != nil {
		status := callbackErrorStatus(err)
		if status >= fiber.StatusInternalServerError {
			log.Errorw("failed to process duitku callback", "tx_id", request.MerchantOrderId, "error", err)
		}
		return fctx.Status(status).SendString(http.StatusText(status))
	}

	return fctx.Status(fiber.StatusOK).SendString("OK")
}

func callbackErrorStatus(err error) int {
	switch {
	case errors.Is(err, duitku.ErrInvalidSignature):
		return fiber.StatusUnauthorized
	case errors.Is(err, ticketService.ErrAmountMismatch):
		return fiber.StatusBadRequest
	case errors.Is(err, ticketService.ErrTransactionNotFound):
		return fiber.StatusNotFound
	case errors.Is(err, ticketService.ErrTransactionInProgress), errors.Is(err, ticketService.ErrPaymentNotFinal):
		return fiber.StatusConflict
	default:
		return fiber.StatusInternalServerError
	}
}

// callbackHeaders menyalin header request untuk audit log, tanpa header
// kredensial.
func callbackHeaders(fctx *fiber.Ctx) string {
	headers := fctx.GetReqHeaders()
	delete(headers, fiber.HeaderAuthorization)
	delete(headers, fiber.HeaderCookie)

	b, err := json.Marshal(headers)
	if err != nil {
		return ""
	}
	return string(b)
}
