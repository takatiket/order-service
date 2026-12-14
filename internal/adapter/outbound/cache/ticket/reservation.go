package ticket

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"go-projects/order-service/internal/adapter/outbound/entity"

	"github.com/redis/go-redis/v9"
)

var (
	// ErrQuotaSoldOut dikembalikan saat sisa kuota Redis tidak cukup direservasi.
	ErrQuotaSoldOut         = errors.New("event sold out")
	ErrReservationNotFound  = errors.New("reservation not found")
	ErrReservationExpired   = errors.New("reservation expired")
	ErrReservationForbidden = errors.New("reservation belongs to another user")
	ErrReservationBusy      = errors.New("reservation is being claimed")
)

// Semua perubahan reservasi + counter dilakukan dalam script Lua supaya atomik
// antar-request dan antar-instance (satu Redis, bukan cluster).

// KEYS: active, counter, reservation, zset
// ARGV: tx_id, user_id, event_id, quantity, price, date, expires_at, now, active_ttl_ms
var reserveScript = redis.NewScript(`
local existing = redis.call('GET', KEYS[1])
if existing then
	local expires = redis.call('HGET', 'tickets:reservation:' .. existing, 'expires_at')
	if expires and tonumber(expires) > tonumber(ARGV[8]) then return existing end
end
if tonumber(redis.call('GET', KEYS[2]) or '0') < tonumber(ARGV[4]) then return '' end
redis.call('DECRBY', KEYS[2], ARGV[4])
redis.call('HSET', KEYS[3], 'tx_id', ARGV[1], 'user_id', ARGV[2], 'event_id', ARGV[3],
	'quantity', ARGV[4], 'price', ARGV[5], 'date', ARGV[6], 'expires_at', ARGV[7])
redis.call('ZADD', KEYS[4], ARGV[7], ARGV[1])
redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[9])
return ARGV[1]
`)

// KEYS: reservation, zset
// ARGV: tx_id, user_id, now, locked_until
var lockScript = redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 0 then return 'missing' end
if redis.call('HGET', KEYS[1], 'user_id') ~= ARGV[2] then return 'forbidden' end
local expires = tonumber(redis.call('HGET', KEYS[1], 'expires_at'))
if expires <= tonumber(ARGV[3]) then return 'expired' end
if tonumber(redis.call('HGET', KEYS[1], 'locked_until') or '0') > tonumber(ARGV[3]) then return 'busy' end
redis.call('HSET', KEYS[1], 'locked_until', ARGV[4])
redis.call('ZADD', KEYS[2], math.max(expires, tonumber(ARGV[4])), ARGV[1])
return 'ok'
`)

// KEYS: reservation, zset
// ARGV: tx_id
var unlockScript = redis.NewScript(`
local expires = redis.call('HGET', KEYS[1], 'expires_at')
if not expires then return 0 end
redis.call('HDEL', KEYS[1], 'locked_until')
redis.call('ZADD', KEYS[2], expires, ARGV[1])
return 1
`)

// KEYS: reservation, zset, active, counter
// ARGV: tx_id, now (” = slot tetap dipakai, tidak dikembalikan ke counter)
var dropScript = redis.NewScript(`
if ARGV[2] ~= '' then
	local due = redis.call('ZSCORE', KEYS[2], ARGV[1])
	if not due or tonumber(due) > tonumber(ARGV[2]) then return 0 end
	local quantity = redis.call('HGET', KEYS[1], 'quantity')
	if quantity then redis.call('INCRBY', KEYS[4], quantity) end
end
redis.call('DEL', KEYS[1])
redis.call('ZREM', KEYS[2], ARGV[1])
if redis.call('GET', KEYS[3]) == ARGV[1] then redis.call('DEL', KEYS[3]) end
return 1
`)

// Reserve menahan slot untuk r. Bila pembeli sudah punya reservasi aktif pada
// event yang sama, reservasi lama itu yang dikembalikan dan counter tidak
// berubah (idempoten).
func (c ticketCache) Reserve(ctx context.Context, r entity.Reservation, now time.Time) (entity.Reservation, error) {
	activeTTL := time.Duration(r.ExpiresAt-now.Unix())*time.Second + time.Minute
	txID, err := reserveScript.Run(ctx, c.Package.Cache.Client,
		[]string{
			fmt.Sprintf(keyActive, r.UserID, r.EventID),
			fmt.Sprintf(keyDecrQuota, r.EventID),
			fmt.Sprintf(keyReservation, r.TxID),
			keyReservations,
		},
		r.TxID, r.UserID, r.EventID, r.Quantity, r.Price, r.Date, r.ExpiresAt, now.Unix(), activeTTL.Milliseconds(),
	).Text()
	if err != nil {
		return entity.Reservation{}, err
	}
	if txID == "" {
		return entity.Reservation{}, ErrQuotaSoldOut
	}
	return c.reservation(ctx, txID)
}

// LockReservation memberi satu claim hak eksklusif atas reservasi milik userID,
// sekaligus menahan sweeper selama lockFor. Lock lepas sendiri bila proses mati.
func (c ticketCache) LockReservation(ctx context.Context, txID string, userID int64, now time.Time, lockFor time.Duration) (entity.Reservation, error) {
	result, err := lockScript.Run(ctx, c.Package.Cache.Client,
		[]string{fmt.Sprintf(keyReservation, txID), keyReservations},
		txID, userID, now.Unix(), now.Add(lockFor).Unix(),
	).Text()
	if err != nil {
		return entity.Reservation{}, err
	}
	switch result {
	case "ok":
		return c.reservation(ctx, txID)
	case "forbidden":
		return entity.Reservation{}, ErrReservationForbidden
	case "expired":
		return entity.Reservation{}, ErrReservationExpired
	case "busy":
		return entity.Reservation{}, ErrReservationBusy
	default:
		return entity.Reservation{}, ErrReservationNotFound
	}
}

// UnlockReservation membatalkan lock (claim gagal): pembeli bisa mencoba lagi.
func (c ticketCache) UnlockReservation(ctx context.Context, txID string) error {
	return unlockScript.Run(ctx, c.Package.Cache.Client,
		[]string{fmt.Sprintf(keyReservation, txID), keyReservations}, txID,
	).Err()
}

// CompleteReservation menghapus reservasi yang slotnya sudah dipegang transaksi.
func (c ticketCache) CompleteReservation(ctx context.Context, r entity.Reservation) error {
	_, err := c.drop(ctx, r, "")
	return err
}

// ReleaseReservation menghapus reservasi yang sudah jatuh tempo dan
// mengembalikan slotnya. false = belum jatuh tempo atau sudah diurus pihak lain.
func (c ticketCache) ReleaseReservation(ctx context.Context, r entity.Reservation, now time.Time) (bool, error) {
	return c.drop(ctx, r, strconv.FormatInt(now.Unix(), 10))
}

func (c ticketCache) drop(ctx context.Context, r entity.Reservation, now string) (bool, error) {
	n, err := dropScript.Run(ctx, c.Package.Cache.Client,
		[]string{
			fmt.Sprintf(keyReservation, r.TxID),
			keyReservations,
			fmt.Sprintf(keyActive, r.UserID, r.EventID),
			fmt.Sprintf(keyDecrQuota, r.EventID),
		},
		r.TxID, now,
	).Int()
	return n == 1, err
}

// DueReservations mengembalikan reservasi yang sudah boleh disapu.
func (c ticketCache) DueReservations(ctx context.Context, now time.Time, limit int64) ([]entity.Reservation, error) {
	return c.reservationsByScore(ctx, strconv.FormatInt(now.Unix(), 10), limit)
}

// ReservedQuantities menjumlahkan slot yang sedang ditahan reservasi, per event.
func (c ticketCache) ReservedQuantities(ctx context.Context) (map[int64]int64, error) {
	all, err := c.reservationsByScore(ctx, "+inf", -1)
	if err != nil {
		return nil, err
	}
	sums := map[int64]int64{}
	for _, r := range all {
		sums[r.EventID] += r.Quantity
	}
	return sums, nil
}

func (c ticketCache) reservationsByScore(ctx context.Context, upper string, limit int64) ([]entity.Reservation, error) {
	ids, err := c.Package.Cache.Client.ZRangeByScore(ctx, keyReservations, &redis.ZRangeBy{
		Min: "-inf", Max: upper, Count: limit,
	}).Result()
	if err != nil {
		return nil, err
	}
	out := make([]entity.Reservation, 0, len(ids))
	for _, id := range ids {
		r, err := c.reservation(ctx, id)
		if errors.Is(err, ErrReservationNotFound) {
			continue // baru saja diselesaikan claim atau instance lain.
		}
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// Counters membaca seluruh counter kuota Redis, per event.
func (c ticketCache) Counters(ctx context.Context) (map[int64]int64, error) {
	prefix := strings.TrimSuffix(keyDecrQuota, "%d")
	out := map[int64]int64{}
	iter := c.Package.Cache.Client.Scan(ctx, 0, prefix+"*", 100).Iterator()
	for iter.Next(ctx) {
		eventID, err := strconv.ParseInt(strings.TrimPrefix(iter.Val(), prefix), 10, 64)
		if err != nil {
			continue
		}
		value, err := c.Package.Cache.Client.Get(ctx, iter.Val()).Int64()
		if errors.Is(err, redis.Nil) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out[eventID] = value
	}
	return out, iter.Err()
}

// TryLock mengambil lock sederhana supaya pekerjaan berkala tidak dijalankan
// semua instance sekaligus. Hanya penghemat kerja, bukan penjamin kebenaran.
func (c ticketCache) TryLock(ctx context.Context, name string, ttl time.Duration) (bool, error) {
	return c.Package.Cache.Client.SetNX(ctx, "tickets:lock:"+name, 1, ttl).Result()
}

func (c ticketCache) reservation(ctx context.Context, txID string) (entity.Reservation, error) {
	m, err := c.Package.Cache.Client.HGetAll(ctx, fmt.Sprintf(keyReservation, txID)).Result()
	if err != nil {
		return entity.Reservation{}, err
	}
	if len(m) == 0 {
		return entity.Reservation{}, ErrReservationNotFound
	}
	num := func(field string) int64 {
		v, _ := strconv.ParseInt(m[field], 10, 64)
		return v
	}
	return entity.Reservation{
		TxID:      txID,
		UserID:    num("user_id"),
		EventID:   num("event_id"),
		Quantity:  num("quantity"),
		Price:     num("price"),
		Date:      m["date"],
		ExpiresAt: num("expires_at"),
		Locked:    m["locked_until"] != "",
	}, nil
}

type IReservation interface {
	Reserve(ctx context.Context, r entity.Reservation, now time.Time) (entity.Reservation, error)
	LockReservation(ctx context.Context, txID string, userID int64, now time.Time, lockFor time.Duration) (entity.Reservation, error)
	UnlockReservation(ctx context.Context, txID string) error
	CompleteReservation(ctx context.Context, r entity.Reservation) error
	ReleaseReservation(ctx context.Context, r entity.Reservation, now time.Time) (bool, error)
	DueReservations(ctx context.Context, now time.Time, limit int64) ([]entity.Reservation, error)
	ReservedQuantities(ctx context.Context) (map[int64]int64, error)
	Counters(ctx context.Context) (map[int64]int64, error)
	TryLock(ctx context.Context, name string, ttl time.Duration) (bool, error)
}
