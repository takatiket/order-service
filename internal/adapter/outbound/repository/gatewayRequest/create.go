package gatewayRequest

import (
	"context"
	"go-projects/order-service/internal/adapter/outbound/entity"
)

// Create mencatat satu request/response payment gateway. Selalu memakai koneksi
// utama (bukan trx caller) supaya log tetap tersimpan walau trx bisnis rollback.
func (r gatewayRequest) Create(ctx context.Context, req entity.GatewayRequest) error {
	return r.Package.DB.WithContext(ctx).Create(&req).Error
}

type ICreate interface {
	Create(ctx context.Context, req entity.GatewayRequest) error
}
