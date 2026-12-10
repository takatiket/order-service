package token

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func newKey(t *testing.T, bits int) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func sign(t *testing.T, method jwt.SigningMethod, key any, kid string, claims Claims) string {
	t.Helper()
	tok := jwt.NewWithClaims(method, claims)
	if kid != "" {
		tok.Header["kid"] = kid
	}
	s, err := tok.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func validClaims(typ string) Claims {
	return Claims{
		UserID: 7,
		Role:   RoleAuthor,
		Type:   typ,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    issuer,
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
		},
	}
}

func TestParseAccess(t *testing.T) {
	signer := newKey(t, 2048)
	m, err := NewWithKey(&signer.PublicKey)
	if err != nil {
		t.Fatal(err)
	}

	claims, err := m.ParseAccess(sign(t, jwt.SigningMethodRS256, signer, "eventku", validClaims(typeAccess)))
	if err != nil || claims.UserID != 7 || claims.Role != RoleAuthor {
		t.Fatalf("ParseAccess = %+v, %v", claims, err)
	}

	pubDER, err := x509.MarshalPKIXPublicKey(&signer.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})

	expired := validClaims(typeAccess)
	expired.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Minute))
	noExp := validClaims(typeAccess)
	noExp.ExpiresAt = nil

	otherIssuer := validClaims(typeAccess)
	otherIssuer.Issuer = "backoffice-service"
	noIssuer := validClaims(typeAccess)
	noIssuer.Issuer = ""

	rejected := map[string]string{
		"penerbit lain":               sign(t, jwt.SigningMethodRS256, signer, "eventku", otherIssuer),
		"tanpa iss":                   sign(t, jwt.SigningMethodRS256, signer, "eventku", noIssuer),
		"key lain":                    sign(t, jwt.SigningMethodRS256, newKey(t, 2048), "eventku", validClaims(typeAccess)),
		"HS256 pakai public key":      sign(t, jwt.SigningMethodHS256, pubPEM, "eventku", validClaims(typeAccess)),
		"HS256 secret lama":           sign(t, jwt.SigningMethodHS256, []byte("dev-secret-change-me"), "eventku", validClaims(typeAccess)),
		"alg none":                    sign(t, jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, "eventku", validClaims(typeAccess)),
		"kid beda":                    sign(t, jwt.SigningMethodRS256, signer, "lain", validClaims(typeAccess)),
		"kedaluwarsa":                 sign(t, jwt.SigningMethodRS256, signer, "eventku", expired),
		"tanpa exp":                   sign(t, jwt.SigningMethodRS256, signer, "eventku", noExp),
		"refresh dipakai jadi access": sign(t, jwt.SigningMethodRS256, signer, "eventku", validClaims("refresh")),
	}
	for name, tok := range rejected {
		t.Run(name, func(t *testing.T) {
			if _, err := m.ParseAccess(tok); err == nil {
				t.Fatal("token diterima, harusnya ditolak")
			}
		})
	}
}

func TestNewFromEnv(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "jwt_public.pem")
	der, err := x509.MarshalPKIXPublicKey(&newKey(t, 2048).PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("JWT_PUBLIC_KEY_FILE", keyPath)
	if _, err := New(); err != nil {
		t.Fatalf("New dengan public key valid: %v", err)
	}

	t.Setenv("JWT_PUBLIC_KEY_FILE", "")
	if _, err := New(); err == nil {
		t.Fatal("New tanpa JWT_PUBLIC_KEY_FILE harusnya gagal")
	}

	if _, err := NewWithKey(&newKey(t, 1024).PublicKey); err == nil {
		t.Fatal("key 1024 bit harusnya ditolak")
	}
}
