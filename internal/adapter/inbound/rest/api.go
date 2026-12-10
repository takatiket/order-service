package rest

import (
	"go-projects/order-service/internal/adapter/inbound/rest/middleware"
	"go-projects/order-service/pkg/token"

	"github.com/gofiber/fiber/v2"
)

func (i Inbound) ApiRoutes(app *fiber.App) {
	app.Get("/health-check", func(ctx *fiber.Ctx) error {
		return ctx.SendString("OK LURD")
	})

	v1Api := app.Group("order/v1")
	// daftar user hanya untuk author/admin (lihat grup authors di bawah);
	// tidak ada lagi GET /users publik.
	v1Api.Post("/register", i.User.RegisterUser)

	// browsing event kini di backoffice-service (GET /v1/api/events di sana).

	// user ticket
	ticket := v1Api.Group("tickets")
	ticket.Post("/init-order", i.Ticket.InitOrder)
	ticket.Post("/claim", i.Ticket.Purchase)
	// check-in oleh penyelenggara; service memastikan tiketnya milik event dia.
	ticket.Post("/redeem", middleware.Auth(i.Package.Token, token.RoleAuthor, token.RoleAdmin), i.Ticket.Redeem)
	// webhook publik Duitku (lihat DUITKU_CALLBACK_URL); otentikasi lewat
	// signature body, bukan middleware auth.
	ticket.Post("/purchase-callback", i.Ticket.PurchaseCallback)

	// author area. Akun & login ada di identity-service (di sini token hanya
	// diverifikasi); CRUD event ada di backoffice-service.
	author := v1Api.Group("authors")
	author.Use(middleware.Auth(i.Package.Token, token.RoleAuthor, token.RoleAdmin))

	// daftar seluruh pembeli berisi data pribadi: khusus admin.
	author.Get("/users", middleware.Auth(i.Package.Token, token.RoleAdmin), i.User.GetAll)

	authorEvent := author.Group("events")
	authorEvent.Get("/:id/tickets", i.Ticket.GetEventTickets)
	authorEvent.Get("/:id/tickets/export", i.Ticket.ExportEventTickets)
}
