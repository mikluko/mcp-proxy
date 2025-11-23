package auth

import (
	"time"

	"github.com/mikluko/mcp-proxy/internal/config"
)

// Tokens holds OAuth tokens.
type Tokens struct {
	AccessToken  string    `json:"access_token"`
	TokenType    string    `json:"token_type"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	ExpiresIn    int       `json:"expires_in,omitempty"`
	ExpiresAt    time.Time `json:"expires_at,omitempty"`
	Scope        string    `json:"scope,omitempty"`
}

// IsExpired returns true if the access token is expired.
func (t *Tokens) IsExpired() bool {
	if t.ExpiresAt.IsZero() {
		return false
	}
	// Consider expired 30 seconds before actual expiry
	return time.Now().Add(30 * time.Second).After(t.ExpiresAt)
}

// SaveTokens persists tokens to the config directory.
func SaveTokens(serverHash string, tokens *Tokens) error {
	return config.WriteJSON(serverHash, "tokens.json", tokens)
}

// LoadTokens loads tokens from the config directory.
func LoadTokens(serverHash string) (*Tokens, error) {
	var tokens Tokens
	if err := config.ReadJSON(serverHash, "tokens.json", &tokens); err != nil {
		return nil, err
	}
	return &tokens, nil
}

// DeleteTokens removes stored tokens.
func DeleteTokens(serverHash string) error {
	return config.DeleteFile(serverHash, "tokens.json")
}
