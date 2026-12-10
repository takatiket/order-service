package entity

import (
	"database/sql"
	"encoding/json"
	"time"
)

const (
	TransactionStatusPending = "PENDING"
	// callback sukses sedang diproses (kuota & tiket); diklaim lewat
	// compare-and-set dari PENDING supaya hanya satu callback yang memproses.
	TransactionStatusProcessing = "PROCESSING"
	TransactionStatusSuccessful = "SUCCESSFUL"
	TransactionStatusCancelled  = "CANCELLED"
	TransactionStatusRefunded   = "REFUNDED"
	// pembayaran terkonfirmasi tapi tiket tidak bisa terbit; refund manual.
	TransactionStatusRefundRequired = "REFUND_REQUIRED"
)

type Transaction struct {
	BaseModel
	ID              int64           `gorm:"column:id;primaryKey;autoIncrement" json:"id"`
	TxID            string          `gorm:"column:tx_id;not null;uniqueIndex" json:"tx_id"`
	UserID          int64           `gorm:"column:user_id;not null;index" json:"user_id"`
	EventID         int64           `gorm:"column:event_id;not null;index" json:"event_id"`
	// AuthorID: pemilik event (akun identity-service); NULL bila event belum ada pemilik.
	AuthorID        sql.NullInt64   `gorm:"column:author_id;index" json:"author_id"`
	Status          string          `gorm:"column:status;not null;default:PENDING;index" json:"status"`
	Quantity        int64           `gorm:"column:quantity;not null;default:1" json:"quantity"`
	Amount          float64         `gorm:"column:amount;not null" json:"amount"`
	AmountDeduction sql.NullFloat64 `gorm:"column:amount_deduction" json:"amount_deduction,omitempty"`
	PromoID         sql.NullInt64   `gorm:"column:promo_id" json:"promo_id,omitempty"`
	Tax             float64         `gorm:"column:tax;not null;default:0" json:"tax"`
	AdminFee        float64         `gorm:"column:admin_fee;not null;default:0" json:"admin_fee"`
	PaymentAt       *time.Time      `gorm:"column:payment_at" json:"payment_at,omitempty"`
	// PaymentReference & PaymentUrl diisi dari response inquiry Duitku.
	PaymentReference sql.NullString `gorm:"column:payment_reference" json:"payment_reference,omitempty"`
	PaymentUrl       sql.NullString `gorm:"column:payment_url" json:"payment_url,omitempty"`
	PaymentMethod    sql.NullString `gorm:"column:payment_method" json:"payment_method,omitempty"`
	// ExpiresAt: batas bayar transaksi berbayar (= expiryPeriod Duitku).
	ExpiresAt *time.Time `gorm:"column:expires_at" json:"expires_at,omitempty"`
	// StatusReason: alasan CANCELLED / REFUND_REQUIRED untuk tindak lanjut manual.
	StatusReason sql.NullString `gorm:"column:status_reason" json:"status_reason,omitempty"`

	// Event tidak lagi di-preload di sini: data event ada di backoffice-service
	// (lihat internal/adapter/outbound/externals/event). event_id tetap FK ke
	// tabel events di DB yang sama untuk sekarang (lihat readme.md).
	User User `gorm:"foreignKey:UserID;references:ID" json:"user"`
}

func (Transaction) TableName() string {
	return "transactions"
}

func (u Transaction) MarshalBinary() ([]byte, error) {
	return json.Marshal(u)
}

func (u Transaction) UnmarshalBinary(data []byte) error {
	return json.Unmarshal(data, &u)
}
