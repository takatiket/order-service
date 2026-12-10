package repository

import (
	"go-projects/order-service/internal/adapter/outbound/repository/gatewayRequest"
	"go-projects/order-service/internal/adapter/outbound/repository/transaction"
	"go-projects/order-service/internal/adapter/outbound/repository/user"
	"go-projects/order-service/internal/adapter/outbound/repository/userRegistration"
	"go-projects/order-service/internal/adapter/outbound/repository/userTicket"

	"go.uber.org/dig"
)

type Repository struct {
	dig.In

	User             user.Repository
	UserTicket       userTicket.Repository
	Transaction      transaction.Repository
	UserRegistration userRegistration.Repository
	GatewayRequest   gatewayRequest.Repository
}

func Register(container *dig.Container) error {
	if err := container.Provide(user.New); err != nil {
		return err
	}
	if err := container.Provide(userTicket.New); err != nil {
		return err
	}
	if err := container.Provide(transaction.New); err != nil {
		return err
	}
	if err := container.Provide(userRegistration.New); err != nil {
		return err
	}
	if err := container.Provide(gatewayRequest.New); err != nil {
		return err
	}

	return nil
}
