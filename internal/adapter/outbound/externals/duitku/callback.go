package duitku

import (
	"context"
	"crypto/subtle"

	"go-projects/order-service/internal/adapter/outbound/entity"
)

// Callback mencatat notifikasi callback mentah ke gateway_requests (termasuk
// yang signature-nya salah, untuk audit) lalu memverifikasi signature-nya.
// Tidak ada panggilan HTTP di sini -- Duitku yang memanggil kita, bukan
// sebaliknya. Mengembalikan req apa adanya kalau signature valid, atau
// ErrInvalidSignature kalau tidak.
func (e *external) Callback(ctx context.Context, req entity.DuitkuCallbackRequest) (entity.DuitkuCallbackRequest, error) {
	e.record(ctx, entity.GatewayRequest{
		Providers:     entity.GatewayProviderDuitku,
		Action:        entity.GatewayActionCallback,
		TxID:          req.MerchantOrderId,
		Request:       truncate(req.RawBody),
		RequestHeader: truncate(req.RawHeader),
	})

	// constant-time supaya signature tidak bisa ditebak lewat timing.
	expected := e.callbackSignature(req.Amount, req.MerchantOrderId)
	if subtle.ConstantTimeCompare([]byte(expected), []byte(req.Signature)) != 1 {
		return entity.DuitkuCallbackRequest{}, ErrInvalidSignature
	}

	return req, nil
}

type ICallback interface {
	Callback(ctx context.Context, req entity.DuitkuCallbackRequest) (entity.DuitkuCallbackRequest, error)
}
