package duitku

import (
	"context"
	"net/http"

	"go-projects/order-service/config"
	"go-projects/order-service/internal/adapter/outbound/entity"
	"go-projects/order-service/internal/adapter/outbound/repository/gatewayRequest"
	"go-projects/order-service/pkg"
	pkgHttp "go-projects/order-service/pkg/http"

	"go.uber.org/zap"
)

var (
	DuitkuInquiryEndpoint          = "/api/merchant/v2/inquiry"
	DuitkuTransactionCheckEndpoint = "/api/merchant/transactionStatus"
)

type External interface {
	// Inquiry membuat transaksi baru di Duitku ("Request Transaction") dan
	// mengembalikan PaymentUrl untuk diselesaikan oleh customer.
	Inquiry(ctx context.Context, req entity.DuitkuInquiryRequest) (entity.DuitkuInquiryResponse, error)
	// TransactionCheck mengecek status transaksi ke Duitku (dipakai sebagai
	// fallback kalau callback tidak/belum diterima).
	TransactionCheck(ctx context.Context, req entity.DuitkuTransactionCheckRequest) (entity.DuitkuTransactionCheckResponse, error)
	// Callback memverifikasi signature notifikasi callback yang dikirim
	// Duitku ke order-service. Tidak melakukan panggilan HTTP keluar; murni
	// validasi berbasis merchant code & API key.
	Callback(ctx context.Context, req entity.DuitkuCallbackRequest) (entity.DuitkuCallbackRequest, error)
}

type external struct {
	http         *pkgHttp.Client
	merchantCode string
	apiKey       string
	callbackUrl  string
	returnUrl    string
	// audit mencatat setiap panggilan/callback ke gateway_requests.
	audit  gatewayRequest.ICreate
	logger *pkg.Logger
}

// New membangun klien dari config/duitku.go (DUITKU_URL, DUITKU_API_KEY,
// DUITKU_MERCHANT_CODE, DUITKU_CALLBACK_URL, DUITKU_RETURN_URL). Duitku tidak
// pakai header auth statis; kredensial dikirim per-request lewat body +
// signature, jadi tidak ada header default di sini.
func New(audit gatewayRequest.Repository, p pkg.Package) External {
	return NewWithConfig(config.LoadDuitkuConfig(), audit, p.Log)
}

// NewWithConfig sama dengan New tanpa membaca env (dipakai test).
func NewWithConfig(cfg config.DuitkuConfig, audit gatewayRequest.ICreate, logger *pkg.Logger) External {
	return &external{
		http:         pkgHttp.New(cfg.Url, map[string]string{}, 0),
		merchantCode: cfg.MerchantCode,
		apiKey:       cfg.ApiKey,
		callbackUrl:  cfg.CallbackUrl,
		returnUrl:    cfg.ReturnUrl,
		audit:        audit,
		logger:       logger,
	}
}

// call mengirim request ke Duitku, mencatatnya ke gateway_requests, lalu
// men-decode response. Gagal mencatat tidak menggagalkan panggilan.
func (e *external) call(ctx context.Context, action, txID, path string, body, out any) error {
	ex, err := e.http.Exchange(ctx, http.MethodPost, path, body)
	e.record(ctx, entity.GatewayRequest{
		Providers:      entity.GatewayProviderDuitku,
		Action:         action,
		TxID:           txID,
		Request:        truncate(string(ex.RequestBody)),
		RequestHeader:  headerJSON(ex.RequestHeader),
		Response:       truncate(responseText(ex, err)),
		ResponseHeader: headerJSON(ex.ResponseHeader),
		ResponseCode:   responseCode(ex),
	})
	if err != nil {
		return err
	}
	return ex.Decode(out)
}

func (e *external) record(ctx context.Context, row entity.GatewayRequest) {
	if e.audit == nil {
		return
	}
	// log tetap ditulis walau request sudah dibatalkan/timeout.
	if err := e.audit.Create(context.WithoutCancel(ctx), row); err != nil && e.logger != nil {
		e.logger.Error("failed to record gateway request",
			zap.String("provider", row.Providers),
			zap.String("action", row.Action),
			zap.String("tx_id", row.TxID),
			zap.Error(err),
		)
	}
}
