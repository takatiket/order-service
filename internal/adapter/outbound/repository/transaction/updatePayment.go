package transaction

import (
	"context"
	"go-projects/order-service/internal/adapter/outbound/entity"

	"gorm.io/gorm"
)

// UpdatePayment menyimpan reference & payment URL hasil inquiry Duitku.
func (r transaction) UpdatePayment(ctx context.Context, orm *gorm.DB, txID, reference, paymentUrl string) error {
	return orm.WithContext(ctx).
		Model(&entity.Transaction{}).
		Where("tx_id = ?", txID).
		Updates(map[string]interface{}{
			"payment_reference": reference,
			"payment_url":       paymentUrl,
		}).Error
}

type IUpdatePayment interface {
	UpdatePayment(ctx context.Context, orm *gorm.DB, txID, reference, paymentUrl string) error
}
