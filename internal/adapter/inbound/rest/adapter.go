package rest

import (
	"go-projects/order-service/internal/adapter/inbound/rest/ticket"
	"go-projects/order-service/internal/adapter/inbound/rest/user"
	"go-projects/order-service/pkg"

	"go.uber.org/dig"
)

type Inbound struct {
	dig.In

	User    user.Handler
	Ticket  ticket.Handler
	Package pkg.Package
}
