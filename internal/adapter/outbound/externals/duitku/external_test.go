package duitku

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"go-projects/order-service/config"
	"go-projects/order-service/internal/adapter/outbound/entity"
)

type fakeAudit struct {
	mu   sync.Mutex
	rows []entity.GatewayRequest
}

func (f *fakeAudit) Create(_ context.Context, row entity.GatewayRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rows = append(f.rows, row)
	return nil
}

func newTestExternal(url string, audit *fakeAudit) *external {
	return NewWithConfig(config.DuitkuConfig{MerchantCode: "DTEST", ApiKey: "key", Url: url}, audit, nil).(*external)
}

func sign(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestCallback_VerifiesSignatureAndAlwaysRecords(t *testing.T) {
	audit := &fakeAudit{}
	e := newTestExternal("http://unused", audit)

	valid := entity.DuitkuCallbackRequest{
		MerchantOrderId: "tx-1",
		Amount:          "150000",
		Signature:       sign("DTEST" + "150000" + "tx-1" + "key"),
		RawBody:         "merchantOrderId=tx-1",
	}
	if _, err := e.Callback(context.Background(), valid); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}

	forged := valid
	forged.Amount = "1000"
	if _, err := e.Callback(context.Background(), forged); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("forged amount err = %v, want ErrInvalidSignature", err)
	}

	if len(audit.rows) != 2 {
		t.Fatalf("recorded %d callbacks, want 2 (valid & forged)", len(audit.rows))
	}
	for _, row := range audit.rows {
		if row.Action != entity.GatewayActionCallback || row.TxID != "tx-1" || row.Request != "merchantOrderId=tx-1" {
			t.Fatalf("unexpected audit row: %+v", row)
		}
	}
}

func TestInquiry_RecordsRequestAndErrorResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"Message":"Minimum Payment 10000 IDR"}`, http.StatusBadRequest)
	}))
	defer srv.Close()

	audit := &fakeAudit{}
	e := newTestExternal(srv.URL, audit)

	_, err := e.Inquiry(context.Background(), entity.DuitkuInquiryRequest{MerchantOrderId: "tx-2", PaymentAmount: 5000})
	if err == nil {
		t.Fatal("inquiry succeeded, want status error")
	}

	if len(audit.rows) != 1 {
		t.Fatalf("recorded %d rows, want 1", len(audit.rows))
	}
	row := audit.rows[0]
	if row.Action != entity.GatewayActionInquiry || row.TxID != "tx-2" {
		t.Fatalf("row = %+v", row)
	}
	if row.ResponseCode == nil || *row.ResponseCode != http.StatusBadRequest {
		t.Fatalf("response_code = %v, want 400", row.ResponseCode)
	}
	wantSig := sign("DTEST" + "tx-2" + "5000" + "key")
	if !strings.Contains(row.Request, wantSig) {
		t.Fatalf("logged request lacks signature %s: %s", wantSig, row.Request)
	}
	if strings.Contains(row.Request, `"key"`) {
		t.Fatalf("logged request leaks api key: %s", row.Request)
	}
}

func TestTransactionCheck_RecordsNetworkFailure(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // koneksi ditolak

	audit := &fakeAudit{}
	e := newTestExternal(url, audit)

	if _, err := e.TransactionCheck(context.Background(), entity.DuitkuTransactionCheckRequest{MerchantOrderId: "tx-3"}); err == nil {
		t.Fatal("check succeeded, want network error")
	}
	if len(audit.rows) != 1 {
		t.Fatalf("recorded %d rows, want 1", len(audit.rows))
	}
	row := audit.rows[0]
	if row.Action != entity.GatewayActionCheck || row.ResponseCode != nil || row.Response == "" {
		t.Fatalf("row = %+v, want check with nil response_code and error text", row)
	}
}
