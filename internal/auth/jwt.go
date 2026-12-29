package auth

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

var (
	ErrMissingToken = errors.New("missing authorization bearer token")
	ErrInvalidToken = errors.New("invalid or expired token")
	ErrForbidden    = errors.New("insufficient role permissions")
)

// Claims represents the custom JWT payload verified by the gateway.
type Claims struct {
	Roles []string `json:"roles,omitempty"`
	jwt.RegisteredClaims
}

// Verifier validates HS256 JWT tokens.
type Verifier struct {
	secret []byte
	issuer string
}

// NewVerifier creates a JWT verifier with the given HMAC secret and optional issuer.
func NewVerifier(secret, issuer string) *Verifier {
	return &Verifier{
		secret: []byte(secret),
		issuer: issuer,
	}
}

// VerifyRequest extracts and verifies the Bearer token from an HTTP request.
func (v *Verifier) VerifyRequest(r *http.Request) (*Claims, error) {
	header := r.Header.Get("Authorization")
	if header == "" {
		return nil, ErrMissingToken
	}
	parts := strings.SplitN(header, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || strings.TrimSpace(parts[1]) == "" {
		return nil, ErrMissingToken
	}
	return v.VerifyToken(strings.TrimSpace(parts[1]))
}

// VerifyToken parses and validates a raw JWT string.
func (v *Verifier) VerifyToken(tokenStr string) (*Claims, error) {
	opts := []jwt.ParserOption{
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
	}
	if v.issuer != "" {
		opts = append(opts, jwt.WithIssuer(v.issuer))
	}

	claims := &Claims{}
	token, err := jwt.ParseWithClaims(tokenStr, claims, func(t *jwt.Token) (any, error) {
		return v.secret, nil
	}, opts...)
	if err != nil || !token.Valid {
		return nil, fmt.Errorf("%w: %v", ErrInvalidToken, err)
	}
	return claims, nil
}

// HasAnyRole returns true if required is empty or claims contains at least one required role.
func HasAnyRole(claims *Claims, required []string) bool {
	if len(required) == 0 {
		return true
	}
	roleSet := make(map[string]struct{}, len(claims.Roles))
	for _, r := range claims.Roles {
		roleSet[r] = struct{}{}
	}
	for _, req := range required {
		if _, ok := roleSet[req]; ok {
			return true
		}
	}
	return false
}

// SignToken creates a signed HS256 JWT (useful for testing and local development).
func SignToken(secret, issuer, subject string, roles []string, ttl time.Duration) (string, error) {
	now := time.Now()
	claims := Claims{
		Roles: roles,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    issuer,
			Subject:   subject,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
		},
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return tok.SignedString([]byte(secret))
}
