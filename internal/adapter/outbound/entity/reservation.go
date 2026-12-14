package entity

// Reservation adalah slot yang ditahan di Redis antara init-order dan claim.
// tx_id yang sama kemudian menjadi id transaksi.
type Reservation struct {
	TxID     string
	UserID   int64
	EventID  int64
	Quantity int64
	Price    int64
	Date     string
	// ExpiresAt: unix detik.
	ExpiresAt int64
	// Locked: claim sempat dimulai atas reservasi ini dan belum selesai.
	Locked bool
}
