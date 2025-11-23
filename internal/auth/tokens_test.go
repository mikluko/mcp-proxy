package auth

import (
	"testing"
	"time"
)

func TestTokens_IsExpired(t *testing.T) {
	tests := []struct {
		name     string
		tokens   *Tokens
		want     bool
	}{
		{
			name: "zero expiry time - not expired",
			tokens: &Tokens{
				AccessToken: "test-token",
				ExpiresAt:   time.Time{},
			},
			want: false,
		},
		{
			name: "future expiry - not expired",
			tokens: &Tokens{
				AccessToken: "test-token",
				ExpiresAt:   time.Now().Add(time.Hour),
			},
			want: false,
		},
		{
			name: "past expiry - expired",
			tokens: &Tokens{
				AccessToken: "test-token",
				ExpiresAt:   time.Now().Add(-time.Hour),
			},
			want: true,
		},
		{
			name: "expiry within 30 second buffer - expired",
			tokens: &Tokens{
				AccessToken: "test-token",
				ExpiresAt:   time.Now().Add(20 * time.Second),
			},
			want: true,
		},
		{
			name: "expiry beyond 30 second buffer - not expired",
			tokens: &Tokens{
				AccessToken: "test-token",
				ExpiresAt:   time.Now().Add(60 * time.Second),
			},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.tokens.IsExpired(); got != tt.want {
				t.Errorf("Tokens.IsExpired() = %v, want %v", got, tt.want)
			}
		})
	}
}