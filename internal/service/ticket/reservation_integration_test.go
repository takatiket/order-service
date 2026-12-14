//go:build integration

package ticket

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	cacheTicket "go-projects/order-service/internal/adapter/outbound/cache/ticket"
	obEntity "go-projects/order-service/internal/adapter/outbound/entity"
	ucEntity "go-projects/order-service/internal/service/entity/ticket"
)

func (e *env) reserve(eventID, qty int64) (ucEntity.InitOrderResponse, error) {
	return e.svc.InitOrder(e.ctx(), ucEntity.InitOrderRequest{EventID: eventID, Quantity: qty})
}

func (e *env) mustReserve(eventID, qty int64) ucEntity.InitOrderResponse {
	e.t.Helper()
	r, err := e.reserve(eventID, qty)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *env) claim(txID string) error {
	_, err := e.svc.Purchase(e.ctx(), ucEntity.PurchaseRequest{TxID: txID, Email: "buyer@test.local"})
	return err
}

// later menggeser jam service ke depan.
func (e *env) later(d time.Duration) {
	e.svc.now = func() time.Time { return time.Now().Add(d) }
	e.redis.FastForward(d)
}

// bersihkan transaksi test lain supaya sweeper hanya melihat milik test ini.
func clearOpenTransactions(t *testing.T) {
	t.Helper()
	err := testDB.Exec(`UPDATE transactions SET status = 'CANCELLED' WHERE status IN ('PENDING','PROCESSING')`).Error
	if err != nil {
		t.Fatal(err)
	}
}

func TestInitOrder_IdempotentPerUserAndEvent(t *testing.T) {
	e := newEnv(t)
	eventID := e.createEvent(0, 10)

	first := e.mustReserve(eventID, 2)
	second := e.mustReserve(eventID, 3)
	if second.TxID != first.TxID || second.Quantity != 2 {
		t.Fatalf("second = %+v, want reservasi pertama", second)
	}
	if got := e.redisQuota(eventID); got != 8 {
		t.Fatalf("counter = %d, want 8", got)
	}

	// sesudah claim, pembeli boleh memesan lagi.
	if err := e.claim(first.TxID); err != nil {
		t.Fatal(err)
	}
	if third := e.mustReserve(eventID, 1); third.TxID == first.TxID {
		t.Fatal("reservasi yang sudah di-claim dikembalikan lagi")
	}
}

func TestInitOrder_Rejections(t *testing.T) {
	e := newEnv(t)
	eventID := e.createEvent(0, 3)

	for _, qty := range []int64{0, -5, e.svc.cfg.MaxTicketsPerOrder + 1} {
		if _, err := e.reserve(eventID, qty); !errors.Is(err, ErrInvalidQuantity) {
			t.Errorf("qty %d: err = %v", qty, err)
		}
	}
	if _, err := e.reserve(eventID, 4); !errors.Is(err, cacheTicket.ErrQuotaSoldOut) {
		t.Errorf("melebihi stok: err = %v", err)
	}
	anonymous := context.WithValue(context.Background(), "x-user-id", "")
	if _, err := e.svc.InitOrder(anonymous, ucEntity.InitOrderRequest{EventID: eventID, Quantity: 1}); !errors.Is(err, ErrUserRequired) {
		t.Errorf("anonim: err = %v", err)
	}
	if got := e.redisQuota(eventID); got != 3 {
		t.Fatalf("counter berubah menjadi %d", got)
	}
}

func TestInitOrder_ParallelNeverOversells(t *testing.T) {
	e := newEnv(t)
	eventID := e.createEvent(0, 5)

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		success int
	)
	for i := 0; i < 20; i++ {
		userID := e.createUser()
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := context.WithValue(context.Background(), "x-user-id", strconv.FormatInt(userID, 10))
			_, err := e.svc.InitOrder(ctx, ucEntity.InitOrderRequest{EventID: eventID, Quantity: 1})
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				success++
			} else if !errors.Is(err, cacheTicket.ErrQuotaSoldOut) {
				t.Errorf("err = %v", err)
			}
		}()
	}
	wg.Wait()
	if success != 5 || e.redisQuota(eventID) != 0 {
		t.Fatalf("success = %d counter = %d, want 5 dan 0", success, e.redisQuota(eventID))
	}
}

func TestClaim_OwnerAndExpiry(t *testing.T) {
	e := newEnv(t)
	eventID := e.createEvent(0, 10)
	r := e.mustReserve(eventID, 1)

	owner := e.userID
	e.userID = e.createUser()
	if err := e.claim(r.TxID); !errors.Is(err, cacheTicket.ErrReservationForbidden) {
		t.Fatalf("claim milik orang lain: %v", err)
	}
	e.userID = owner

	e.later(e.svc.cfg.ReservationTTL + time.Second)
	if err := e.claim(r.TxID); !errors.Is(err, cacheTicket.ErrReservationExpired) {
		t.Fatalf("claim kedaluwarsa: %v", err)
	}
}

func TestClaim_FailureCanBeRetried(t *testing.T) {
	e := newEnv(t)
	eventID := e.createEvent(0, 10)
	r := e.mustReserve(eventID, 1)

	e.backoff.decrementErrs = []error{errors.New("backoffice timeout")}
	if err := e.claim(r.TxID); err == nil {
		t.Fatal("claim harusnya gagal")
	}
	if err := e.claim(r.TxID); err != nil {
		t.Fatalf("claim ulang: %v", err)
	}
	if got := e.backoff.quotaRemaining(eventID); got != 9 {
		t.Fatalf("quota_remaining = %d, want 9", got)
	}
}

func TestClaim_ParallelIssuesOnce(t *testing.T) {
	e := newEnv(t)
	eventID := e.createEvent(0, 10)
	r := e.mustReserve(eventID, 2)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _ = e.claim(r.TxID) }()
	}
	wg.Wait()

	if n := e.ticketCount(e.userID, eventID); n != 2 || e.backoff.quotaRemaining(eventID) != 8 {
		t.Fatalf("tiket = %d quota = %d, want 2 dan 8", n, e.backoff.quotaRemaining(eventID))
	}
}

// 3.3: reservasi yang ditinggalkan mengembalikan slot, tepat sekali.
func TestSweep_ReleasesAbandonedReservation(t *testing.T) {
	e := newEnv(t)
	eventID := e.createEvent(0, 10)
	e.mustReserve(eventID, 3)

	e.svc.Sweep(context.Background())
	if got := e.redisQuota(eventID); got != 7 {
		t.Fatalf("disapu sebelum kedaluwarsa: counter = %d", got)
	}

	e.later(e.svc.cfg.ReservationTTL + time.Second)
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := e.svc.sweepReservations(context.Background()); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got := e.redisQuota(eventID); got != 10 {
		t.Fatalf("counter = %d, want 10", got)
	}
}

// claim mati setelah commit sebelum membersihkan reservasi: slot tidak boleh
// dikembalikan.
func TestSweep_KeepsSlotWhenTransactionExists(t *testing.T) {
	e := newEnv(t)
	eventID := e.createEvent(100000, 10)
	r := e.mustReserve(eventID, 2)
	err := testDB.Create(&obEntity.Transaction{
		TxID: r.TxID, UserID: e.userID, EventID: eventID, Status: obEntity.TransactionStatusSuccessful,
		Quantity: 2, AuthorID: sql.NullInt64{Int64: testAuthorID, Valid: true},
	}).Error
	if err != nil {
		t.Fatal(err)
	}

	e.later(e.svc.cfg.ReservationTTL + time.Second)
	if err := e.svc.sweepReservations(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := e.redisQuota(eventID); got != 8 {
		t.Fatalf("counter = %d, want 8", got)
	}
}

// 3.4: pembayaran yang lewat batas diselesaikan tanpa menunggu callback.
func TestSweep_ExpiredPayments(t *testing.T) {
	clearOpenTransactions(t)
	e := newEnv(t)
	eventID := e.createEvent(100000, 10)

	unpaid := e.mustReserve(eventID, 2)
	if err := e.claim(unpaid.TxID); err != nil {
		t.Fatal(err)
	}
	e.userID = e.createUser()
	paid := e.mustReserve(eventID, 1)
	if err := e.claim(paid.TxID); err != nil {
		t.Fatal(err)
	}
	e.duitku.setStatus(paid.TxID, obEntity.DuitkuResultCodeSuccess)

	e.later(e.svc.cfg.PaymentTTL + paymentGrace + time.Second)
	if err := e.svc.sweepPayments(context.Background()); err != nil {
		t.Fatal(err)
	}

	if got := e.transaction(unpaid.TxID).Status; got != obEntity.TransactionStatusCancelled {
		t.Errorf("belum dibayar: status = %s", got)
	}
	if got := e.transaction(paid.TxID).Status; got != obEntity.TransactionStatusSuccessful {
		t.Errorf("sudah dibayar: status = %s", got)
	}
	if counter, remaining := e.redisQuota(eventID), e.backoff.quotaRemaining(eventID); counter != 9 || remaining != 9 {
		t.Errorf("counter = %d quota_remaining = %d, want 9 dan 9", counter, remaining)
	}
}

// PROCESSING yang ditinggal mati (kuota sudah terpotong) diselesaikan tanpa
// memotong dua kali.
func TestSweep_ResumesStuckProcessing(t *testing.T) {
	clearOpenTransactions(t)
	e := newEnv(t)
	eventID := e.createEvent(100000, 10)
	r := e.mustReserve(eventID, 2)
	if err := e.claim(r.TxID); err != nil {
		t.Fatal(err)
	}
	if err := testDB.Exec(`UPDATE transactions SET status = 'PROCESSING', updated_at = ? WHERE tx_id = ?`,
		time.Now(), r.TxID).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.backoff.DecrementQuota(context.Background(), eventID, 2, r.TxID); err != nil {
		t.Fatal(err)
	}

	e.later(processingStaleAfter + time.Minute)
	if err := e.svc.sweepPayments(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := e.transaction(r.TxID).Status; got != obEntity.TransactionStatusSuccessful {
		t.Fatalf("status = %s", got)
	}
	if n, q := e.ticketCount(e.userID, eventID), e.backoff.quotaRemaining(eventID); n != 2 || q != 8 {
		t.Fatalf("tiket = %d quota_remaining = %d, want 2 dan 8", n, q)
	}
}

// 3.6: selisih counter terdeteksi.
func TestReconcile_DetectsDrift(t *testing.T) {
	clearOpenTransactions(t)
	e := newEnv(t)
	eventID := e.createEvent(100000, 10)
	e.mustReserve(eventID, 2)
	e.userID = e.createUser()
	pending := e.mustReserve(eventID, 1)
	if err := e.claim(pending.TxID); err != nil {
		t.Fatal(err)
	}

	drifts, err := e.svc.reconcile(context.Background())
	if err != nil || len(drifts) != 0 {
		t.Fatalf("drift palsu: %+v err=%v", drifts, err)
	}

	e.redis.Set(redisQuotaKey(eventID), "9")
	drifts, err = e.svc.reconcile(context.Background())
	if err != nil || len(drifts) != 1 || drifts[0] != (QuotaDrift{EventID: eventID, Counter: 9, Expected: 7}) {
		t.Fatalf("drifts = %+v err=%v", drifts, err)
	}
}
