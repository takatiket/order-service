package ticket

import "time"

type (
	InitOrderRequest struct {
		EventID  int64 `json:"event_id"`
		Quantity int64 `json:"quantity"`
	}

	InitOrderResponse struct {
		TxID     string `json:"tx_id"`
		Date     string `json:"date"`
		EventID  int64  `json:"event_id"`
		Quantity int64  `json:"quantity"`
		Price    int64  `json:"price"`
		// ExpiresAt: claim harus dilakukan sebelum waktu ini.
		ExpiresAt time.Time `json:"expires_at"`
	}
)
