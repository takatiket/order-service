package transaction

import (
	"context"
	"errors"
	"go-projects/order-service/internal/adapter/outbound/entity"

	"gorm.io/gorm"
)

// ErrStatusConflict: status transaksi sudah bukan fromStatus (mis. callback
// paralel sudah lebih dulu memfinalkannya).
var ErrStatusConflict = errors.New("transaction status changed concurrently")

// UpdateStatus mengubah status hanya bila status saat ini masih fromStatus
// (compare-and-set), supaya dua callback paralel tidak sama-sama lolos.
func (r transaction) UpdateStatus(ctx context.Context, orm *gorm.DB, trx entity.Transaction, fromStatus string) error {
	values := map[string]interface{}{"status": trx.Status}
	if trx.PaymentAt != nil {
		values["payment_at"] = trx.PaymentAt
	}
	if trx.StatusReason.Valid {
		values["status_reason"] = trx.StatusReason
	}

	// Model wajib supaya GORM tahu tabel target saat Updates pakai map.
	res := orm.WithContext(ctx).
		Model(&entity.Transaction{}).
		Where("tx_id = ? AND status = ?", trx.TxID, fromStatus).
		Updates(values)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrStatusConflict
	}

	return nil
}

type IUpdateStatus interface {
	UpdateStatus(ctx context.Context, orm *gorm.DB, trx entity.Transaction, fromStatus string) error
}
