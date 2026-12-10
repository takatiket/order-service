package ticket

import (
	"context"
	"fmt"
	"go-projects/order-service/internal/adapter/outbound/entity"
)

// IncrTicketQuota mengembalikan slot ke counter kuota Redis, pasangan dari
// DecrTicketQuota saat reservasi/transaksi batal (CANCELLED, REFUND_REQUIRED
// sebelum tiket terbit).
func (c ticketCache) IncrTicketQuota(ctx context.Context, req entity.DecrTicketQuotaRequest) error {
	redisKey := fmt.Sprintf(keyDecrQuota, req.EventID)
	return c.Package.Cache.Client.IncrBy(ctx, redisKey, req.Quantity).Err()
}

type IIncrTicketQuota interface {
	IncrTicketQuota(ctx context.Context, req entity.DecrTicketQuotaRequest) error
}
