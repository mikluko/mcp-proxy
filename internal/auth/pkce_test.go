package auth

import (
	"crypto/sha256"
	"encoding/base64"
	"testing"
)

func TestNewPKCE(t *testing.T) {
	pkce, err := NewPKCE()
	if err != nil {
		t.Fatalf("NewPKCE() error = %v", err)
	}

	// Verify verifier is non-empty and correct length (32 bytes base64url = 43 chars)
	if len(pkce.Verifier) != 43 {
		t.Errorf("Verifier length = %d, want 43", len(pkce.Verifier))
	}

	// Verify challenge is non-empty and correct length (32 bytes SHA256 base64url = 43 chars)
	if len(pkce.Challenge) != 43 {
		t.Errorf("Challenge length = %d, want 43", len(pkce.Challenge))
	}

	// Verify method is S256
	if pkce.Method != "S256" {
		t.Errorf("Method = %q, want %q", pkce.Method, "S256")
	}

	// Verify challenge is SHA256 of verifier
	hash := sha256.Sum256([]byte(pkce.Verifier))
	expectedChallenge := base64.RawURLEncoding.EncodeToString(hash[:])
	if pkce.Challenge != expectedChallenge {
		t.Errorf("Challenge = %q, want %q", pkce.Challenge, expectedChallenge)
	}
}

func TestNewPKCE_Uniqueness(t *testing.T) {
	// Generate multiple PKCE pairs and ensure they're unique
	seen := make(map[string]bool)
	for i := 0; i < 100; i++ {
		pkce, err := NewPKCE()
		if err != nil {
			t.Fatalf("NewPKCE() error = %v", err)
		}
		if seen[pkce.Verifier] {
			t.Errorf("Duplicate verifier generated: %s", pkce.Verifier)
		}
		seen[pkce.Verifier] = true
	}
}

func TestPKCE_VerifierIsBase64URLSafe(t *testing.T) {
	pkce, err := NewPKCE()
	if err != nil {
		t.Fatalf("NewPKCE() error = %v", err)
	}

	// Verify the verifier can be decoded as base64url
	_, err = base64.RawURLEncoding.DecodeString(pkce.Verifier)
	if err != nil {
		t.Errorf("Verifier is not valid base64url: %v", err)
	}

	// Verify the challenge can be decoded as base64url
	_, err = base64.RawURLEncoding.DecodeString(pkce.Challenge)
	if err != nil {
		t.Errorf("Challenge is not valid base64url: %v", err)
	}
}