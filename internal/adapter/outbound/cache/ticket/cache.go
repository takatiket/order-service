package ticket

import "go-projects/order-service/pkg"

const (
	keyDecrQuota = "tickets:event:%d"
	// hash berisi data reservasi; tanpa TTL, dibersihkan claim atau sweeper
	// supaya slotnya tidak pernah hilang diam-diam.
	keyReservation = "tickets:reservation:%s"
	// penunjuk reservasi aktif seorang pembeli pada sebuah event.
	keyActive = "tickets:active:%d:%d"
	// ZSET tx_id -> waktu reservasi boleh disapu.
	keyReservations = "tickets:reservations"
)

type Cache interface {
	IReservation
	IIncrTicketQuota
	ISetTicketQuota
}

type ticketCache struct {
	Package pkg.Package
}

func New(pkg pkg.Package) Cache {
	return &ticketCache{
		Package: pkg,
	}
}
