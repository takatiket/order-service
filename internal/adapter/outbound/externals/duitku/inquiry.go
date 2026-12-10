package duitku

import (
	"context"

	"go-projects/order-service/internal/adapter/outbound/entity"
)

// Inquiry mengisi merchantCode/callbackUrl/returnUrl/signature dari
// konfigurasi lalu memanggil "Request Transaction" (v2 Inquiry) Duitku.
// Caller cukup mengisi field spesifik order (amount, order id, item/customer
// detail, payment method opsional).
func (e *external) Inquiry(ctx context.Context, req entity.DuitkuInquiryRequest) (entity.DuitkuInquiryResponse, error) {
	req.MerchantCode = e.merchantCode
	req.CallbackUrl = e.callbackUrl
	req.ReturnUrl = e.returnUrl
	req.Signature = e.inquirySignature(req.MerchantOrderId, req.PaymentAmount)

	var resp entity.DuitkuInquiryResponse
	if err := e.call(ctx, entity.GatewayActionInquiry, req.MerchantOrderId, DuitkuInquiryEndpoint, req, &resp); err != nil {
		return entity.DuitkuInquiryResponse{}, err
	}

	return resp, nil
}

type IInquiry interface {
	Inquiry(ctx context.Context, req entity.DuitkuInquiryRequest) (entity.DuitkuInquiryResponse, error)
}
