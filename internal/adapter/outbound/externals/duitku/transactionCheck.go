package duitku

import (
	"context"

	"go-projects/order-service/internal/adapter/outbound/entity"
)

// TransactionCheck mengecek status transaksi ke Duitku ("Check Transaction
// Status"). Dipakai sebagai fallback bila callback belum/tidak diterima.
func (e *external) TransactionCheck(ctx context.Context, req entity.DuitkuTransactionCheckRequest) (entity.DuitkuTransactionCheckResponse, error) {
	req.MerchantCode = e.merchantCode
	req.Signature = e.transactionCheckSignature(req.MerchantOrderId)

	var resp entity.DuitkuTransactionCheckResponse
	if err := e.call(ctx, entity.GatewayActionCheck, req.MerchantOrderId, DuitkuTransactionCheckEndpoint, req, &resp); err != nil {
		return entity.DuitkuTransactionCheckResponse{}, err
	}

	return resp, nil
}

type ITransactionCheck interface {
	TransactionCheck(ctx context.Context, req entity.DuitkuTransactionCheckRequest) (entity.DuitkuTransactionCheckResponse, error)
}
