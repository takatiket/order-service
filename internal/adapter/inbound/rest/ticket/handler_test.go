package ticket

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"go-projects/order-service/internal/adapter/outbound/externals/duitku"
	ticketRepo "go-projects/order-service/internal/adapter/outbound/repository/userTicket"
	"go-projects/order-service/internal/service"
	ucEntity "go-projects/order-service/internal/service/entity/ticket"
	ticketService "go-projects/order-service/internal/service/ticket"

	"github.com/gofiber/fiber/v2"
)

// fakeTicketService hanya mengimplementasikan method yang diuji; method lain
// panic lewat interface nil yang di-embed.
type fakeTicketService struct {
	ticketService.TicketService
	callbackErr  error
	redeemErr    error
	lastCallback ucEntity.PurchaseCallbackRequest
}

func (f *fakeTicketService) PurchaseCallback(_ context.Context, req ucEntity.PurchaseCallbackRequest) error {
	f.lastCallback = req
	return f.callbackErr
}

func (f *fakeTicketService) Redeem(context.Context, ucEntity.RedeemRequest) error {
	return f.redeemErr
}

func newTestApp(svc *fakeTicketService) *fiber.App {
	h := &Handler{Service: service.Service{Ticket: svc}}
	app := fiber.New()
	app.Post("/callback", h.PurchaseCallback)
	app.Post("/redeem", h.Redeem)
	return app
}

func TestPurchaseCallback_StatusMapping(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"processed", nil, http.StatusOK},
		{"invalid signature", duitku.ErrInvalidSignature, http.StatusUnauthorized},
		{"amount mismatch", ticketService.ErrAmountMismatch, http.StatusBadRequest},
		{"unknown transaction", ticketService.ErrTransactionNotFound, http.StatusNotFound},
		{"in progress", ticketService.ErrTransactionInProgress, http.StatusConflict},
		{"not final", ticketService.ErrPaymentNotFinal, http.StatusConflict},
		{"transient", errors.New("backoffice down"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &fakeTicketService{callbackErr: tc.err}
			form := url.Values{"merchantOrderId": {"tx-1"}, "amount": {"150000"}, "signature": {"abc"}, "resultCode": {"00"}}
			req := httptest.NewRequest(http.MethodPost, "/callback", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Authorization", "Bearer secret")

			resp, err := newTestApp(svc).Test(req)
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != tc.want {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.want)
			}

			got := svc.lastCallback
			if got.MerchantOrderId != "tx-1" || got.Amount != "150000" || got.ResultCode != "00" {
				t.Fatalf("parsed callback = %+v", got)
			}
			if got.RawBody != form.Encode() {
				t.Fatalf("raw body = %q, want %q", got.RawBody, form.Encode())
			}
			if strings.Contains(got.RawHeader, "secret") {
				t.Fatalf("raw header leaks Authorization: %s", got.RawHeader)
			}
		})
	}
}

func TestRedeem_StatusMapping(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"redeemed", nil, http.StatusOK},
		{"empty code", ticketService.ErrTicketCodeRequired, http.StatusBadRequest},
		{"not found", ticketRepo.ErrTicketNotFound, http.StatusNotFound},
		{"already redeemed", ticketRepo.ErrTicketAlreadyRedeemed, http.StatusConflict},
		{"expired", ticketRepo.ErrTicketExpired, http.StatusUnprocessableEntity},
		{"not active", ticketRepo.ErrTicketNotActive, http.StatusUnprocessableEntity},
		{"other organizer", ticketService.ErrNotEventOwner, http.StatusForbidden},
		{"unknown event", ticketService.ErrEventNotFound, http.StatusNotFound},
		{"db error", errors.New("db down"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/redeem", strings.NewReader(`{"ticket_code":"abc"}`))
			req.Header.Set("Content-Type", "application/json")

			resp, err := newTestApp(&fakeTicketService{redeemErr: tc.err}).Test(req)
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != tc.want {
				body, _ := io.ReadAll(resp.Body)
				t.Fatalf("status = %d, want %d (%s)", resp.StatusCode, tc.want, body)
			}
		})
	}
}
