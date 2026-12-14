package event

import (
	"context"
	"fmt"
	"net/http"

	"go-projects/order-service/internal/adapter/outbound/entity"
)

var (
	BackofficeQuotaIncEndpoint = "/backoffice/v1/internal/events/%d/quota/increment"
)

func (c *external) IncrementQuota(ctx context.Context, id, qty int64, reference string) error {
	err := c.http.Do(ctx, http.MethodPost, fmt.Sprintf(BackofficeQuotaIncEndpoint, id), entity.QuotaRequest{Quantity: qty, Reference: reference}, nil)
	return mapErr(err)
}
