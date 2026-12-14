package config

import (
	"log"
	"os"
	"strconv"
	"time"
)

// ReservationConfig mengatur umur reservasi dan pembayaran.
type ReservationConfig struct {
	// ReservationTTL: lama slot ditahan antara init-order dan claim.
	ReservationTTL time.Duration
	// PaymentTTL: batas bayar; dikirim ke Duitku (menit) dan disimpan sebagai
	// transactions.expires_at.
	PaymentTTL time.Duration
	// SweepInterval: jeda antar-putaran sweeper.
	SweepInterval time.Duration
	// MaxTicketsPerOrder: batas quantity satu order.
	MaxTicketsPerOrder int64
}

func DefaultReservationConfig() ReservationConfig {
	return ReservationConfig{
		ReservationTTL:     10 * time.Minute,
		PaymentTTL:         60 * time.Minute,
		SweepInterval:      time.Minute,
		MaxTicketsPerOrder: 5,
	}
}

// LoadReservationConfig membaca RESERVATION_TTL, PAYMENT_TTL, SWEEP_INTERVAL
// (format durasi Go, mis. "10m") dan MAX_TICKETS_PER_ORDER.
func LoadReservationConfig() ReservationConfig {
	cfg := DefaultReservationConfig()
	duration := func(key string, min time.Duration, dst *time.Duration) {
		raw := os.Getenv(key)
		if raw == "" {
			return
		}
		v, err := time.ParseDuration(raw)
		if err != nil || v < min {
			log.Printf("%s=%q tidak valid (minimal %s), memakai %s", key, raw, min, *dst)
			return
		}
		*dst = v
	}
	duration("RESERVATION_TTL", time.Second, &cfg.ReservationTTL)
	duration("PAYMENT_TTL", time.Minute, &cfg.PaymentTTL)
	duration("SWEEP_INTERVAL", time.Second, &cfg.SweepInterval)
	if raw := os.Getenv("MAX_TICKETS_PER_ORDER"); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
			cfg.MaxTicketsPerOrder = n
		} else {
			log.Printf("MAX_TICKETS_PER_ORDER=%q tidak valid, memakai %d", raw, cfg.MaxTicketsPerOrder)
		}
	}
	return cfg
}
