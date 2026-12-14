package event

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"go-projects/order-service/internal/adapter/outbound/entity"
)

var (
	ErrInsufficientQuota    = errors.New("insufficient event quota")
	BackofficeQuotaEndpoint = "/backoffice/v1/internal/events/%d/quota/decrement"
)

func (c *external) DecrementQuota(ctx context.Context, id, qty int64, reference string) error {
	err := c.http.Do(ctx, http.MethodPost, fmt.Sprintf(BackofficeQuotaEndpoint, id), entity.QuotaRequest{Quantity: qty, Reference: reference}, nil)
	return mapErr(err)
}
