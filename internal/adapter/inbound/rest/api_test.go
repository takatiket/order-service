package rest

import (
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"go-projects/order-service/pkg"
	"go-projects/order-service/pkg/token"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
)

// Rute penyelenggara harus menolak sebelum handler tersentuh (handler di sini
// kosong, jadi lolos dari middleware akan terlihat sebagai panic/500).
func TestOrganizerRoutesRequireRole(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := token.NewWithKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	app := fiber.New()
	Inbound{Package: pkg.Package{Token: manager}}.ApiRoutes(app)

	bearer := func(role string) string {
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, token.Claims{
			UserID: 7, Role: role, Type: "access",
			RegisteredClaims: jwt.RegisteredClaims{
				Issuer:    "identity-service",
				ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
			},
		})
		tok.Header["kid"] = "eventku"
		signed, err := tok.SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return "Bearer " + signed
	}

	routes := []struct{ method, path string }{
		{http.MethodPost, "/order/v1/tickets/redeem"},
		{http.MethodGet, "/order/v1/authors/users"},
		{http.MethodGet, "/order/v1/authors/events/1/tickets"},
		{http.MethodGet, "/order/v1/authors/events/1/tickets/export"},
	}
	status := func(method, path, authz string) int {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("x-user-id", "1") // header klien tidak boleh dipercaya
		if authz != "" {
			req.Header.Set("Authorization", authz)
		}
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode
	}

	for _, r := range routes {
		if got := status(r.method, r.path, ""); got != http.StatusUnauthorized {
			t.Errorf("%s tanpa token = %d, want 401", r.path, got)
		}
		if got := status(r.method, r.path, bearer(token.RoleCustomer)); got != http.StatusForbidden {
			t.Errorf("%s token customer = %d, want 403", r.path, got)
		}
	}
	if got := status(http.MethodGet, "/order/v1/authors/users", bearer(token.RoleAuthor)); got != http.StatusForbidden {
		t.Errorf("daftar user oleh author = %d, want 403", got)
	}
}
