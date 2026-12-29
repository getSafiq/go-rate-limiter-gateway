package auth

import (
	"testing"
	"time"
)

func TestSignAndVerifyToken(t *testing.T) {
	v := NewVerifier("secret-123", "my-issuer")
	tok, err := SignToken("secret-123", "my-issuer", "user-42", []string{"editor"}, time.Minute)
	if err != nil {
		t.Fatalf("SignToken: %v", err)
	}

	claims, err := v.VerifyToken(tok)
	if err != nil {
		t.Fatalf("VerifyToken: %v", err)
	}
	if claims.Subject != "user-42" {
		t.Fatalf("expected subject user-42, got %s", claims.Subject)
	}
	if !HasAnyRole(claims, []string{"admin", "editor"}) {
		t.Fatalf("expected editor role to match")
	}
	if HasAnyRole(claims, []string{"admin"}) {
		t.Fatalf("did not expect admin role to match")
	}

	// Expired token fails
	expired, _ := SignToken("secret-123", "my-issuer", "user-42", nil, -time.Second)
	if _, err := v.VerifyToken(expired); err == nil {
		t.Fatalf("expected expired token to fail verification")
	}
}
