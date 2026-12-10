//go:build integration

package ticket

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	obEntity "go-projects/order-service/internal/adapter/outbound/entity"
	"go-projects/order-service/internal/adapter/outbound/externals/duitku"
	eventClient "go-projects/order-service/internal/adapter/outbound/externals/event"
	ucEntity "go-projects/order-service/internal/service/entity/ticket"
)

const ticketPrice = 150000

// placePaidOrder: init-order + claim event berbayar -> transaksi PENDING.
func (e *env) placePaidOrder(eventID, qty int64) string {
	e.t.Helper()
	init, err := e.svc.InitOrder(e.ctx(), ucEntity.InitOrderRequest{EventID: eventID, Quantity: qty})
	if err != nil {
		e.t.Fatalf("init order: %v", err)
	}
	resp, err := e.svc.Purchase(e.ctx(), ucEntity.PurchaseRequest{
		TxID:          init.TxID,
		Email:         "buyer@test.local",
		PaymentMethod: "BC",
	})
	if err != nil {
		e.t.Fatalf("purchase: %v", err)
	}
	if resp.Status != obEntity.TransactionStatusPending {
		e.t.Fatalf("purchase status = %s, want PENDING", resp.Status)
	}
	return init.TxID
}

// 1.3 + 1.7: transaksi PENDING ter-commit lengkap dengan data pembayaran dan
// tercatat di gateway_requests.
func TestPurchasePaid_PersistsPaymentDataAndLogsInquiry(t *testing.T) {
	e := newEnv(t)
	eventID := e.createEvent(ticketPrice, 10)

	txID := e.placePaidOrder(eventID, 2)

	trx := e.transaction(txID)
	if trx.Status != obEntity.TransactionStatusPending {
		t.Fatalf("status = %s, want PENDING", trx.Status)
	}
	if trx.Amount != 2*ticketPrice {
		t.Fatalf("amount = %v, want %v", trx.Amount, 2*ticketPrice)
	}
	if trx.PaymentReference.String != "REF-"+txID || trx.PaymentUrl.String == "" {
		t.Fatalf("payment reference/url not stored: %+v / %+v", trx.PaymentReference, trx.PaymentUrl)
	}
	if trx.PaymentMethod.String != "BC" {
		t.Fatalf("payment_method = %q, want BC", trx.PaymentMethod.String)
	}
	if trx.ExpiresAt == nil || time.Until(*trx.ExpiresAt) < 55*time.Minute {
		t.Fatalf("expires_at = %v, want ~60 minutes ahead", trx.ExpiresAt)
	}
	if got := e.redisQuota(eventID); got != 8 {
		t.Fatalf("redis quota = %d, want 8 (slot held by PENDING)", got)
	}
	if got := e.gatewayActions(txID); !slices.Equal(got, []string{obEntity.GatewayActionInquiry}) {
		t.Fatalf("gateway_requests actions = %v, want [inquiry]", got)
	}
}

// 1.3: inquiry gagal tidak meninggalkan PENDING dan kuota Redis pulih.
func TestPurchasePaid_InquiryFailureCancelsAndReleasesQuota(t *testing.T) {
	e := newEnv(t)
	eventID := e.createEvent(ticketPrice, 5)
	e.duitku.setInquiryFail(true)

	init, err := e.svc.InitOrder(e.ctx(), ucEntity.InitOrderRequest{EventID: eventID, Quantity: 2})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Purchase(e.ctx(), ucEntity.PurchaseRequest{TxID: init.TxID, Email: "buyer@test.local"}); err == nil {
		t.Fatal("purchase succeeded, want inquiry error")
	}

	trx := e.transaction(init.TxID)
	if trx.Status != obEntity.TransactionStatusCancelled {
		t.Fatalf("status = %s, want CANCELLED", trx.Status)
	}
	if !trx.StatusReason.Valid {
		t.Fatal("status_reason empty")
	}
	if got := e.redisQuota(eventID); got != 5 {
		t.Fatalf("redis quota = %d, want 5 (restored)", got)
	}
	// request inquiry yang gagal tetap tercatat beserta kode responsnya.
	var logged obEntity.GatewayRequest
	if err := testDB.Where("tx_id = ? AND action = ?", init.TxID, obEntity.GatewayActionInquiry).First(&logged).Error; err != nil {
		t.Fatal(err)
	}
	if logged.ResponseCode == nil || *logged.ResponseCode != 502 {
		t.Fatalf("logged response_code = %v, want 502", logged.ResponseCode)
	}
}

// 1.1: callback sukses paralel -> tepat satu set tiket & satu decrement.
func TestCallback_ParallelSuccessIssuesTicketsOnce(t *testing.T) {
	e := newEnv(t)
	eventID := e.createEvent(ticketPrice, 10)
	txID := e.placePaidOrder(eventID, 3)
	e.duitku.setStatus(txID, obEntity.DuitkuResultCodeSuccess)

	const callers = 12
	e.duitku.gateChecks(callers)
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
	)
	start := make(chan struct{})
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			err := e.svc.PurchaseCallback(context.Background(), callbackRequest(txID, 3*ticketPrice, obEntity.DuitkuResultCodeSuccess))
			mu.Lock()
			errs = append(errs, err)
			mu.Unlock()
		}()
	}
	close(start)
	wg.Wait()

	succeeded := 0
	for _, err := range errs {
		switch {
		case err == nil:
			succeeded++
		case isInProgress(err):
		default:
			t.Fatalf("unexpected callback error: %v", err)
		}
	}
	if succeeded == 0 {
		t.Fatal("no callback succeeded")
	}

	if got := e.transaction(txID).Status; got != obEntity.TransactionStatusSuccessful {
		t.Fatalf("status = %s, want SUCCESSFUL", got)
	}
	if got := e.ticketCount(e.userID, eventID); got != 3 {
		t.Fatalf("tickets = %d, want 3", got)
	}
	if got := e.backoff.decrementCalls.Load(); got != 1 {
		t.Fatalf("DecrementQuota calls = %d, want 1", got)
	}
	if got := e.backoff.quotaRemaining(eventID); got != 7 {
		t.Fatalf("quota_remaining = %d, want 7", got)
	}

	// retry setelah final -> no-op 200.
	if err := e.svc.PurchaseCallback(context.Background(), callbackRequest(txID, 3*ticketPrice, obEntity.DuitkuResultCodeSuccess)); err != nil {
		t.Fatalf("duplicate callback after success: %v", err)
	}
	if got := e.ticketCount(e.userID, eventID); got != 3 {
		t.Fatalf("tickets after duplicate = %d, want 3", got)
	}
}

// 1.4: callback gagal -> CANCELLED dan counter Redis kembali, sekali saja.
func TestCallback_FailedCancelsAndReleasesQuotaOnce(t *testing.T) {
	e := newEnv(t)
	eventID := e.createEvent(ticketPrice, 4)
	txID := e.placePaidOrder(eventID, 2)
	e.duitku.setStatus(txID, obEntity.DuitkuResultCodeFailed)

	for i := 0; i < 3; i++ {
		if err := e.svc.PurchaseCallback(context.Background(), callbackRequest(txID, 2*ticketPrice, obEntity.DuitkuResultCodeFailed)); err != nil {
			t.Fatalf("callback #%d: %v", i+1, err)
		}
	}

	if got := e.transaction(txID).Status; got != obEntity.TransactionStatusCancelled {
		t.Fatalf("status = %s, want CANCELLED", got)
	}
	if got := e.redisQuota(eventID); got != 4 {
		t.Fatalf("redis quota = %d, want 4 (restored exactly once)", got)
	}
	if got := e.backoff.decrementCalls.Load(); got != 0 {
		t.Fatalf("DecrementQuota calls = %d, want 0", got)
	}
	actions := e.gatewayActions(txID)
	if n := countOf(actions, obEntity.GatewayActionCallback); n != 3 {
		t.Fatalf("logged callbacks = %d, want 3 (%v)", n, actions)
	}
}

// 1.5: signature salah / amount beda ditolak tanpa mengubah transaksi.
func TestCallback_RejectsInvalidSignatureAndAmount(t *testing.T) {
	e := newEnv(t)
	eventID := e.createEvent(ticketPrice, 4)
	txID := e.placePaidOrder(eventID, 1)
	e.duitku.setStatus(txID, obEntity.DuitkuResultCodeSuccess)

	forged := callbackRequest(txID, ticketPrice, obEntity.DuitkuResultCodeSuccess)
	forged.Signature = "0000" + forged.Signature[4:]
	if err := e.svc.PurchaseCallback(context.Background(), forged); !errors.Is(err, duitku.ErrInvalidSignature) {
		t.Fatalf("forged signature err = %v, want ErrInvalidSignature", err)
	}

	// signature valid untuk amount lain (mis. dibuat dengan API key bocor
	// untuk tagihan lebih murah) tetap ditolak karena tidak cocok dengan DB.
	if err := e.svc.PurchaseCallback(context.Background(), callbackRequest(txID, 1000, obEntity.DuitkuResultCodeSuccess)); !errors.Is(err, ErrAmountMismatch) {
		t.Fatalf("amount mismatch err = %v, want ErrAmountMismatch", err)
	}

	if got := e.transaction(txID).Status; got != obEntity.TransactionStatusPending {
		t.Fatalf("status = %s, want PENDING", got)
	}
	if got := e.ticketCount(e.userID, eventID); got != 0 {
		t.Fatalf("tickets = %d, want 0", got)
	}
}

func TestCallback_UnknownTransaction(t *testing.T) {
	e := newEnv(t)
	err := e.svc.PurchaseCallback(context.Background(), callbackRequest("does-not-exist", 1000, obEntity.DuitkuResultCodeSuccess))
	if !errors.Is(err, ErrTransactionNotFound) {
		t.Fatalf("err = %v, want ErrTransactionNotFound", err)
	}
}

// 1.6: kuota final habis saat callback -> REFUND_REQUIRED, tanpa tiket, tidak
// di-retry (nil = 200), slot Redis dikembalikan.
func TestCallback_InsufficientQuotaMarksRefundRequired(t *testing.T) {
	e := newEnv(t)
	eventID := e.createEvent(ticketPrice, 5)
	txID := e.placePaidOrder(eventID, 2)
	e.backoff.decrementErrs = []error{eventClient.ErrInsufficientQuota}
	e.duitku.setStatus(txID, obEntity.DuitkuResultCodeSuccess)

	if err := e.svc.PurchaseCallback(context.Background(), callbackRequest(txID, 2*ticketPrice, obEntity.DuitkuResultCodeSuccess)); err != nil {
		t.Fatalf("callback err = %v, want nil (stop Duitku retry)", err)
	}

	trx := e.transaction(txID)
	if trx.Status != obEntity.TransactionStatusRefundRequired {
		t.Fatalf("status = %s, want REFUND_REQUIRED", trx.Status)
	}
	if trx.PaymentAt == nil || !trx.StatusReason.Valid {
		t.Fatalf("payment_at/status_reason not set: %v / %+v", trx.PaymentAt, trx.StatusReason)
	}
	if got := e.ticketCount(e.userID, eventID); got != 0 {
		t.Fatalf("tickets = %d, want 0", got)
	}
	if got := e.redisQuota(eventID); got != 5 {
		t.Fatalf("redis quota = %d, want 5", got)
	}

	// retry Duitku berikutnya -> no-op.
	if err := e.svc.PurchaseCallback(context.Background(), callbackRequest(txID, 2*ticketPrice, obEntity.DuitkuResultCodeSuccess)); err != nil {
		t.Fatalf("retry after refund_required: %v", err)
	}
	if got := e.redisQuota(eventID); got != 5 {
		t.Fatalf("redis quota after retry = %d, want 5", got)
	}
}

// Error sementara di backoffice -> kembali ke PENDING (Duitku retry), retry
// berikutnya menuntaskan transaksi.
func TestCallback_TransientErrorRevertsToPendingThenRetrySucceeds(t *testing.T) {
	e := newEnv(t)
	eventID := e.createEvent(ticketPrice, 5)
	txID := e.placePaidOrder(eventID, 1)
	transient := errors.New("backoffice: connection reset")
	e.backoff.decrementErrs = []error{transient}
	e.duitku.setStatus(txID, obEntity.DuitkuResultCodeSuccess)

	req := callbackRequest(txID, ticketPrice, obEntity.DuitkuResultCodeSuccess)
	if err := e.svc.PurchaseCallback(context.Background(), req); !errors.Is(err, transient) {
		t.Fatalf("first callback err = %v, want transient error", err)
	}
	if got := e.transaction(txID).Status; got != obEntity.TransactionStatusPending {
		t.Fatalf("status after transient error = %s, want PENDING", got)
	}

	if err := e.svc.PurchaseCallback(context.Background(), req); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if got := e.transaction(txID).Status; got != obEntity.TransactionStatusSuccessful {
		t.Fatalf("status = %s, want SUCCESSFUL", got)
	}
	if got := e.ticketCount(e.userID, eventID); got != 1 {
		t.Fatalf("tickets = %d, want 1", got)
	}
}

// Dibayar setelah dibatalkan (mis. inquiry timeout tapi tagihan terbit) ->
// REFUND_REQUIRED; slot Redis tidak dikembalikan dua kali.
func TestCallback_PaidAfterCancelMarksRefundRequired(t *testing.T) {
	e := newEnv(t)
	eventID := e.createEvent(ticketPrice, 3)
	txID := e.placePaidOrder(eventID, 1)

	e.duitku.setStatus(txID, obEntity.DuitkuResultCodeFailed)
	if err := e.svc.PurchaseCallback(context.Background(), callbackRequest(txID, ticketPrice, obEntity.DuitkuResultCodeFailed)); err != nil {
		t.Fatal(err)
	}
	e.duitku.setStatus(txID, obEntity.DuitkuResultCodeSuccess)
	if err := e.svc.PurchaseCallback(context.Background(), callbackRequest(txID, ticketPrice, obEntity.DuitkuResultCodeSuccess)); err != nil {
		t.Fatal(err)
	}

	if got := e.transaction(txID).Status; got != obEntity.TransactionStatusRefundRequired {
		t.Fatalf("status = %s, want REFUND_REQUIRED", got)
	}
	if got := e.redisQuota(eventID); got != 3 {
		t.Fatalf("redis quota = %d, want 3", got)
	}
	if got := e.ticketCount(e.userID, eventID); got != 0 {
		t.Fatalf("tickets = %d, want 0", got)
	}
}

// Status belum final di Duitku -> minta retry, transaksi tidak berubah.
func TestCallback_PendingAtDuitkuAsksForRetry(t *testing.T) {
	e := newEnv(t)
	eventID := e.createEvent(ticketPrice, 3)
	txID := e.placePaidOrder(eventID, 1)

	err := e.svc.PurchaseCallback(context.Background(), callbackRequest(txID, ticketPrice, obEntity.DuitkuResultCodeSuccess))
	if !errors.Is(err, ErrPaymentNotFinal) {
		t.Fatalf("err = %v, want ErrPaymentNotFinal", err)
	}
	if got := e.transaction(txID).Status; got != obEntity.TransactionStatusPending {
		t.Fatalf("status = %s, want PENDING", got)
	}
}

func countOf(list []string, v string) int {
	n := 0
	for _, s := range list {
		if s == v {
			n++
		}
	}
	return n
}
