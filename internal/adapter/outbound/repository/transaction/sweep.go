package transaction

import (
	"context"
	"go-projects/order-service/internal/adapter/outbound/entity"
	"time"

	"gorm.io/gorm"
)

// ListExpiredPending: transaksi berbayar yang batas bayarnya lewat sebelum t.
func (r transaction) ListExpiredPending(ctx context.Context, orm *gorm.DB, t time.Time, limit int) ([]entity.Transaction, error) {
	var out []entity.Transaction
	err := orm.WithContext(ctx).
		Where("status = ? AND expires_at < ?", entity.TransactionStatusPending, t).
		Order("expires_at").Limit(limit).Find(&out).Error
	return out, err
}

// ListStuckProcessing: transaksi PROCESSING yang tidak bergerak sejak t
// (proses pemrosesnya mati di tengah jalan).
func (r transaction) ListStuckProcessing(ctx context.Context, orm *gorm.DB, t time.Time, limit int) ([]entity.Transaction, error) {
	var out []entity.Transaction
	err := orm.WithContext(ctx).
		Where("status = ? AND updated_at < ?", entity.TransactionStatusProcessing, t).
		Order("updated_at").Limit(limit).Find(&out).Error
	return out, err
}

// OpenQuantities menjumlahkan slot yang dipegang transaksi belum final, per event.
func (r transaction) OpenQuantities(ctx context.Context, orm *gorm.DB) (map[int64]int64, error) {
	var rows []struct {
		EventID  int64
		Quantity int64
	}
	err := orm.WithContext(ctx).
		Model(&entity.Transaction{}).
		Select("event_id, SUM(quantity) AS quantity").
		Where("status IN ?", []string{entity.TransactionStatusPending, entity.TransactionStatusProcessing}).
		Group("event_id").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := map[int64]int64{}
	for _, row := range rows {
		out[row.EventID] = row.Quantity
	}
	return out, nil
}

type ISweep interface {
	ListExpiredPending(ctx context.Context, orm *gorm.DB, t time.Time, limit int) ([]entity.Transaction, error)
	ListStuckProcessing(ctx context.Context, orm *gorm.DB, t time.Time, limit int) ([]entity.Transaction, error)
	OpenQuantities(ctx context.Context, orm *gorm.DB) (map[int64]int64, error)
}
