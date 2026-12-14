package entity

// QuotaRequest adalah payload internal API backoffice-service untuk
// menambah/mengurangi quota_remaining sebuah event (lihat
// externals/event.Client.DecrementQuota / IncrementQuota).
type QuotaRequest struct {
	Quantity  int64  `json:"quantity"`
	Reference string `json:"reference,omitempty"`
}
