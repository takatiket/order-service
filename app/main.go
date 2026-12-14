package main

import (
	"context"
	"time"

	"go-projects/order-service/config"
	"go-projects/order-service/internal/adapter/inbound/rest"
	ticketService "go-projects/order-service/internal/service/ticket"
	"go-projects/order-service/pkg"
	"go-projects/order-service/pkg/di"

	"github.com/gofiber/fiber/v2"
)

func main() {
	var app = fiber.New()

	container, err := di.Container()
	if err != nil {
		panic(err)
	}

	err = container.Invoke(func(pkg pkg.Package, inbound rest.Inbound) error {
		inbound.ApiRoutes(app)
		go runSweeper(inbound.Ticket.Service.Ticket, config.LoadReservationConfig().SweepInterval)

		app.Listen(":8080")

		return nil
	})
	if err != nil {
		panic(err)
	}

}

// runSweeper membersihkan reservasi & pembayaran kedaluwarsa secara berkala.
func runSweeper(svc ticketService.TicketService, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for ; ; <-ticker.C {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		svc.Sweep(ctx)
		cancel()
	}
}
