//go:build integration

package ticket

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go-projects/order-service/config"
	"go-projects/order-service/internal/adapter/outbound"
	"go-projects/order-service/internal/adapter/outbound/cache"
	cacheTicket "go-projects/order-service/internal/adapter/outbound/cache/ticket"
	obEntity "go-projects/order-service/internal/adapter/outbound/entity"
	"go-projects/order-service/internal/adapter/outbound/externals"
	"go-projects/order-service/internal/adapter/outbound/externals/duitku"
	eventClient "go-projects/order-service/internal/adapter/outbound/externals/event"
	"go-projects/order-service/internal/adapter/outbound/repository"
	"go-projects/order-service/internal/adapter/outbound/repository/gatewayRequest"
	"go-projects/order-service/internal/adapter/outbound/repository/transaction"
	"go-projects/order-service/internal/adapter/outbound/repository/user"
	"go-projects/order-service/internal/adapter/outbound/repository/userRegistration"
	"go-projects/order-service/internal/adapter/outbound/repository/userTicket"
	ucEntity "go-projects/order-service/internal/service/entity/ticket"
	"go-projects/order-service/migration"
	"go-projects/order-service/pkg"

	"github.com/alicebob/miniredis/v2"
	embeddedpostgres "github.com/fergusstrange/embedded-postgres"
	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/redis/go-redis/v9"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormLogger "gorm.io/gorm/logger"
)

// Integration test menjalankan service ticket terhadap Postgres sungguhan
// (embedded, seluruh migration order-service), Redis (miniredis), server
// Duitku palsu (httptest), dan fake internal API backoffice.
//
//	go test -tags integration ./internal/service/ticket/...

const (
	testMerchantCode = "DTEST"
	testAPIKey       = "test-api-key"
	// pemilik seluruh event test; sengaja bukan id baris di tabel users.
	testAuthorID int64 = 77
)

var (
	testDB  *gorm.DB
	testDSN string
	nextID  atomic.Int64
)

func TestMain(m *testing.M) {
	os.Exit(runWithPostgres(m))
}

func runWithPostgres(m *testing.M) int {
	port, err := freePort()
	if err != nil {
		fmt.Fprintln(os.Stderr, "free port:", err)
		return 1
	}

	runtime, err := os.MkdirTemp("", "order-service-pg")
	if err != nil {
		fmt.Fprintln(os.Stderr, "tempdir:", err)
		return 1
	}
	defer os.RemoveAll(runtime)

	cfg := embeddedpostgres.DefaultConfig().
		Port(uint32(port)).
		RuntimePath(runtime).
		Logger(nil)
	if dir, err := os.UserCacheDir(); err == nil {
		cfg = cfg.CachePath(filepath.Join(dir, "embedded-postgres-go"))
	}
	pg := embeddedpostgres.NewDatabase(cfg)
	if err := pg.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "start postgres:", err)
		return 1
	}
	defer pg.Stop()

	testDSN = fmt.Sprintf("postgres://postgres:postgres@localhost:%d/postgres?sslmode=disable", port)
	if err := migrateUp(testDSN); err != nil {
		fmt.Fprintln(os.Stderr, "migrate:", err)
		return 1
	}

	testDB, err = gorm.Open(postgres.Open(testDSN), &gorm.Config{
		SkipDefaultTransaction: true,
		Logger:                 gormLogger.Default.LogMode(gormLogger.Silent),
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "gorm:", err)
		return 1
	}
	nextID.Store(1000)

	return m.Run()
}

// migrateUp menjalankan migration order-service. Tabel events milik
// backoffice-service (masih jadi target FK, lihat G15/6.1) dibuat sebagai stub
// setelah migration 000001 yang men-drop skema lama.
func migrateUp(dsn string) error {
	m, err := newMigrate(dsn)
	if err != nil {
		return err
	}
	defer m.Close()

	if err := m.Steps(1); err != nil {
		return err
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: gormLogger.Default.LogMode(gormLogger.Silent)})
	if err != nil {
		return err
	}
	if err := db.Exec(`CREATE TABLE IF NOT EXISTS events (id BIGINT PRIMARY KEY)`).Error; err != nil {
		return err
	}
	sqlDB, _ := db.DB()
	sqlDB.Close()

	return m.Up()
}

func newMigrate(dsn string) (*migrate.Migrate, error) {
	source, err := iofs.New(migration.SQL, "sql")
	if err != nil {
		return nil, err
	}
	return migrate.NewWithSourceInstance("iofs", source, dsn)
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// env adalah satu service ticket lengkap dengan dependency palsunya.
type env struct {
	t       *testing.T
	svc     service
	redis   *miniredis.Miniredis
	backoff *fakeBackoffice
	duitku  *fakeDuitku
	userID  int64
}

func newEnv(t *testing.T) *env {
	t.Helper()

	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { rdb.Close() })

	logger, err := pkg.NewLogger()
	if err != nil {
		t.Fatal(err)
	}

	p := pkg.Package{
		DB:    &pkg.SQL{DB: testDB},
		Cache: &pkg.Redis{Client: rdb},
		Log:   logger,
	}

	fd := newFakeDuitku(t)
	fb := newFakeBackoffice()

	auditRepo := gatewayRequest.New(p)
	svc := service{
		Outbound: outbound.Outbound{
			Cache: cache.Cache{Ticket: cacheTicket.New(p)},
			Repository: repository.Repository{
				User:             user.New(p),
				UserTicket:       userTicket.New(p),
				Transaction:      transaction.New(p),
				UserRegistration: userRegistration.New(p),
				GatewayRequest:   auditRepo,
			},
			External: externals.External{
				Event: fb,
				Duitku: duitku.NewWithConfig(config.DuitkuConfig{
					MerchantCode: testMerchantCode,
					ApiKey:       testAPIKey,
					Url:          fd.server.URL,
					CallbackUrl:  "https://gateway.test/order/v1/tickets/purchase-callback",
					ReturnUrl:    "https://app.test/order/status",
				}, auditRepo, logger),
			},
		},
		cache:      p.Cache,
		repository: p.DB,
		logger:     logger,
		cfg:        config.DefaultReservationConfig(),
	}

	e := &env{t: t, svc: svc, redis: mr, backoff: fb, duitku: fd}
	e.userID = e.createUser()
	return e
}

func (e *env) createUser() int64 {
	e.t.Helper()
	id := nextID.Add(1)
	err := testDB.Exec(`INSERT INTO users (id, name, email, password) VALUES (?, ?, ?, 'x')`,
		id, fmt.Sprintf("buyer-%d", id), fmt.Sprintf("buyer-%d@test.local", id)).Error
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

// createEvent mendaftarkan event di stub tabel events (target FK), fake
// backoffice (quota_remaining), dan counter Redis (gerbang reservasi).
func (e *env) createEvent(price float64, quota int64) int64 {
	e.t.Helper()
	id := nextID.Add(1)
	if err := testDB.Exec(`INSERT INTO events (id) VALUES (?)`, id).Error; err != nil {
		e.t.Fatal(err)
	}
	start := time.Now().Add(7 * 24 * time.Hour).Truncate(time.Second)
	e.backoff.add(obEntity.EventResponse{
		ID:        id,
		Name:      fmt.Sprintf("Event %d", id),
		Price:     price,
		StartDate: start,
		EndDate:   start.Add(6 * time.Hour),
		AuthorID:  testAuthorID,
	}, quota)
	e.redis.Set(redisQuotaKey(id), strconv.FormatInt(quota, 10))
	return id
}

func (e *env) ctx() context.Context {
	return context.WithValue(context.Background(), "x-user-id", strconv.FormatInt(e.userID, 10))
}

func redisQuotaKey(eventID int64) string {
	return fmt.Sprintf("tickets:event:%d", eventID)
}

func (e *env) redisQuota(eventID int64) int64 {
	e.t.Helper()
	v, err := e.redis.Get(redisQuotaKey(eventID))
	if err != nil {
		e.t.Fatal(err)
	}
	n, _ := strconv.ParseInt(v, 10, 64)
	return n
}

func (e *env) transaction(txID string) obEntity.Transaction {
	e.t.Helper()
	var trx obEntity.Transaction
	if err := testDB.Where("tx_id = ?", txID).First(&trx).Error; err != nil {
		e.t.Fatal(err)
	}
	return trx
}

func (e *env) ticketCount(txUserID, eventID int64) int64 {
	e.t.Helper()
	var n int64
	testDB.Model(&obEntity.UserTicket{}).Where("user_id = ? AND event_id = ?", txUserID, eventID).Count(&n)
	return n
}

func (e *env) gatewayActions(txID string) []string {
	e.t.Helper()
	var actions []string
	testDB.Model(&obEntity.GatewayRequest{}).Where("tx_id = ?", txID).Order("id").Pluck("action", &actions)
	return actions
}

// callbackRequest menyusun notifikasi callback Duitku bertanda tangan valid.
func callbackRequest(txID string, amount int64, resultCode string) ucEntity.PurchaseCallbackRequest {
	amt := strconv.FormatInt(amount, 10)
	sum := md5.Sum([]byte(testMerchantCode + amt + txID + testAPIKey))
	return ucEntity.PurchaseCallbackRequest{
		MerchantOrderId: txID,
		Amount:          amt,
		ResultCode:      resultCode,
		Signature:       hex.EncodeToString(sum[:]),
		RawBody:         "merchantOrderId=" + txID,
	}
}

// --- fake backoffice internal API ---

type fakeBackoffice struct {
	mu        sync.Mutex
	events    map[int64]obEntity.EventResponse
	remaining map[int64]int64
	holds     map[string]int64

	decrementCalls atomic.Int64
	incrementCalls atomic.Int64
	// decrementErrs: error yang dikembalikan berurutan oleh DecrementQuota
	// sebelum perilaku normal (nil = perilaku normal).
	decrementErrs []error
}

func newFakeBackoffice() *fakeBackoffice {
	return &fakeBackoffice{events: map[int64]obEntity.EventResponse{}, remaining: map[int64]int64{}, holds: map[string]int64{}}
}

func (f *fakeBackoffice) add(ev obEntity.EventResponse, quota int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events[ev.ID] = ev
	f.remaining[ev.ID] = quota
}

func (f *fakeBackoffice) quotaRemaining(id int64) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.remaining[id]
}

func (f *fakeBackoffice) GetByID(_ context.Context, id int64) (obEntity.EventResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ev, ok := f.events[id]
	if !ok {
		return obEntity.EventResponse{}, eventClient.ErrEventNotFound
	}
	ev.QuotaRemaining = f.remaining[id]
	return ev, nil
}

func (f *fakeBackoffice) GetFormFieldsByEvent(context.Context, int64) ([]obEntity.EventFormField, error) {
	return nil, nil
}

func (f *fakeBackoffice) DecrementQuota(_ context.Context, id, qty int64, ref string) error {
	f.decrementCalls.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.decrementErrs) > 0 {
		err := f.decrementErrs[0]
		f.decrementErrs = f.decrementErrs[1:]
		if err != nil {
			return err
		}
	}
	if _, ok := f.events[id]; !ok {
		return eventClient.ErrEventNotFound
	}
	if _, held := f.holds[ref]; held {
		return nil
	}
	if f.remaining[id] < qty {
		return eventClient.ErrInsufficientQuota
	}
	f.remaining[id] -= qty
	f.holds[ref] = qty
	return nil
}

func (f *fakeBackoffice) IncrementQuota(_ context.Context, id, _ int64, ref string) error {
	f.incrementCalls.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.remaining[id] += f.holds[ref]
	delete(f.holds, ref)
	return nil
}

// --- fake Duitku HTTP API ---

type fakeDuitku struct {
	server *httptest.Server

	mu sync.Mutex
	// status per merchantOrderId untuk transactionStatus (default "01").
	status      map[string]string
	inquiryFail bool
	checkAmount map[string]string

	// checkGate: bila diisi, request cek status ditahan sampai sebanyak
	// checkGateN request tiba bersamaan -- memaksa callback paralel benar-benar
	// balapan di langkah klaim status.
	checkGate     chan struct{}
	checkGateN    int
	checkArrivals int
}

func newFakeDuitku(t *testing.T) *fakeDuitku {
	f := &fakeDuitku{status: map[string]string{}, checkAmount: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc(duitku.DuitkuInquiryEndpoint, func(w http.ResponseWriter, r *http.Request) {
		var req obEntity.DuitkuInquiryRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		fail := f.inquiryFail
		f.checkAmount[req.MerchantOrderId] = strconv.FormatInt(req.PaymentAmount, 10)
		f.mu.Unlock()
		if fail {
			http.Error(w, `{"Message":"upstream down"}`, http.StatusBadGateway)
			return
		}
		_ = json.NewEncoder(w).Encode(obEntity.DuitkuInquiryResponse{
			MerchantCode:  req.MerchantCode,
			Reference:     "REF-" + req.MerchantOrderId,
			PaymentUrl:    "https://sandbox.duitku.test/pay/" + req.MerchantOrderId,
			Amount:        strconv.FormatInt(req.PaymentAmount, 10),
			StatusCode:    "00",
			StatusMessage: "SUCCESS",
		})
	})
	mux.HandleFunc(duitku.DuitkuTransactionCheckEndpoint, func(w http.ResponseWriter, r *http.Request) {
		var req obEntity.DuitkuTransactionCheckRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.waitCheckGate()
		f.mu.Lock()
		code, ok := f.status[req.MerchantOrderId]
		amount := f.checkAmount[req.MerchantOrderId]
		f.mu.Unlock()
		if !ok {
			code = obEntity.DuitkuResultCodePending
		}
		_ = json.NewEncoder(w).Encode(obEntity.DuitkuTransactionCheckResponse{
			MerchantOrderId: req.MerchantOrderId,
			Reference:       "REF-" + req.MerchantOrderId,
			Amount:          amount,
			StatusCode:      code,
		})
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeDuitku) setStatus(txID, code string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status[txID] = code
}

// gateChecks menahan request cek status sampai n request tiba (maks. 5 detik).
func (f *fakeDuitku) gateChecks(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checkGate = make(chan struct{})
	f.checkGateN = n
	f.checkArrivals = 0
}

func (f *fakeDuitku) waitCheckGate() {
	f.mu.Lock()
	gate := f.checkGate
	if gate == nil {
		f.mu.Unlock()
		return
	}
	f.checkArrivals++
	if f.checkArrivals == f.checkGateN {
		close(gate)
		f.checkGate = nil
	}
	f.mu.Unlock()

	select {
	case <-gate:
	case <-time.After(5 * time.Second):
	}
}

func (f *fakeDuitku) setInquiryFail(fail bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inquiryFail = fail
}

// isInProgress: hasil yang sah untuk callback yang kalah balapan.
func isInProgress(err error) bool {
	return errors.Is(err, ErrTransactionInProgress)
}
