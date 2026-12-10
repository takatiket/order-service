package ticket

// PurchaseCallbackRequest adalah bentuk use-case dari notifikasi callback
// Duitku, sudah dilepas dari detail transport (form fields) inbound adapter.
type PurchaseCallbackRequest struct {
	MerchantOrderId string
	Amount          string
	ResultCode      string
	Reference       string
	Signature       string

	// RawBody & RawHeader: payload mentah untuk audit log gateway_requests.
	RawBody   string
	RawHeader string
}
