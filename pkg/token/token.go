package token

import (
	"crypto/rsa"
	"errors"
	"fmt"
	"os"

	"github.com/golang-jwt/jwt/v5"
)

// Role yang dibawa di klaim JWT.
const (
	RoleAuthor   = "author"
	RoleAdmin    = "admin"
	RoleCustomer = "customer"
)

const typeAccess = "access"

// issuer: satu-satunya penerbit token yang dipercaya (identity-service).
const issuer = "identity-service"

// minKeyBits: batas bawah RSA untuk RS256 (RFC 7518 §3.3).
const minKeyBits = 2048

var ErrInvalidToken = errors.New("token tidak valid")

// Claims: identitas + role + jenis token (access/refresh).
type Claims struct {
	UserID int64  `json:"uid"`
	Role   string `json:"role"`
	Type   string `json:"typ"`
	jwt.RegisteredClaims
}

// Manager hanya memverifikasi token RS256 yang diterbitkan identity-service.
// Service ini sengaja cuma memegang public key, jadi tidak bisa mencetak token.
type Manager struct {
	publicKey *rsa.PublicKey
	kid       string
}

// New membangun Manager dari env. JWT_PUBLIC_KEY_FILE wajib diisi (tanpa
// default) supaya service gagal start bila key belum dipasang.
func New() (*Manager, error) {
	path := os.Getenv("JWT_PUBLIC_KEY_FILE")
	if path == "" {
		return nil, errors.New("JWT_PUBLIC_KEY_FILE wajib diisi (path public key RSA PEM dari identity-service)")
	}

	pem, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("gagal membaca JWT_PUBLIC_KEY_FILE: %w", err)
	}

	key, err := jwt.ParseRSAPublicKeyFromPEM(pem)
	if err != nil {
		return nil, fmt.Errorf("JWT_PUBLIC_KEY_FILE bukan public key RSA PEM: %w", err)
	}

	return NewWithKey(key)
}

// NewWithKey membangun Manager dari public key yang sudah di-load (dipakai test).
func NewWithKey(key *rsa.PublicKey) (*Manager, error) {
	if bits := key.N.BitLen(); bits < minKeyBits {
		return nil, fmt.Errorf("public key RSA %d bit, minimal %d", bits, minKeyBits)
	}

	return &Manager{publicKey: key, kid: kid()}, nil
}

func kid() string {
	if v := os.Getenv("JWT_KID"); v != "" {
		return v
	}
	return "eventku"
}

// parse hanya menerima RS256: token HS256 yang "ditandatangani" pakai public key
// (algorithm confusion) maupun alg none ditolak oleh WithValidMethods.
func (m *Manager) parse(tokenStr, wantType string) (Claims, error) {
	var claims Claims
	tok, err := jwt.ParseWithClaims(tokenStr, &claims, func(t *jwt.Token) (any, error) {
		if kid, _ := t.Header["kid"].(string); kid != m.kid {
			return nil, ErrInvalidToken
		}
		return m.publicKey, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodRS256.Alg()}), jwt.WithExpirationRequired(), jwt.WithIssuer(issuer))
	if err != nil || !tok.Valid || claims.Type != wantType || claims.UserID <= 0 {
		return Claims{}, ErrInvalidToken
	}
	return claims, nil
}

// ParseAccess memvalidasi access token dan mengembalikan klaimnya.
func (m *Manager) ParseAccess(tokenStr string) (Claims, error) {
	return m.parse(tokenStr, typeAccess)
}
