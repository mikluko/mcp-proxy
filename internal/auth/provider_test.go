package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestNewProvider(t *testing.T) {
	cfg := &ProviderConfig{
		ServerURL:    "https://example.com",
		ServerHash:   "testhash",
		CallbackPort: 8080,
		CallbackHost: "localhost",
		ClientName:   "Test Client",
	}

	p := NewProvider(cfg)

	if p.serverURL != cfg.ServerURL {
		t.Errorf("serverURL = %q, want %q", p.serverURL, cfg.ServerURL)
	}
	if p.serverHash != cfg.ServerHash {
		t.Errorf("serverHash = %q, want %q", p.serverHash, cfg.ServerHash)
	}
	if p.callbackPort != cfg.CallbackPort {
		t.Errorf("callbackPort = %d, want %d", p.callbackPort, cfg.CallbackPort)
	}
}

func TestProvider_HasValidTokens(t *testing.T) {
	p := NewProvider(&ProviderConfig{
		ServerURL:  "https://example.com",
		ServerHash: "testhash",
	})

	// No tokens
	if p.HasValidTokens() {
		t.Error("HasValidTokens() should return false when no tokens")
	}

	// Set valid tokens
	p.tokens = &Tokens{
		AccessToken: "test-token",
		ExpiresAt:   time.Now().Add(time.Hour),
	}

	if !p.HasValidTokens() {
		t.Error("HasValidTokens() should return true with valid tokens")
	}

	// Set expired tokens
	p.tokens = &Tokens{
		AccessToken: "test-token",
		ExpiresAt:   time.Now().Add(-time.Hour),
	}

	if p.HasValidTokens() {
		t.Error("HasValidTokens() should return false with expired tokens")
	}
}

func TestProvider_GetAuthorizationURL(t *testing.T) {
	p := NewProvider(&ProviderConfig{
		ServerURL:    "https://example.com",
		ServerHash:   "testhash",
		CallbackPort: 8080,
		CallbackHost: "127.0.0.1",
	})

	// Not initialized - should fail
	_, err := p.GetAuthorizationURL("")
	if err == nil {
		t.Error("GetAuthorizationURL() should fail when not initialized")
	}

	// Set up metadata and client info
	p.metadata = &ServerMetadata{
		AuthorizationEndpoint: "https://example.com/authorize",
		TokenEndpoint:         "https://example.com/token",
	}
	p.clientInfo = &ClientInfo{
		ClientID: "test-client-id",
		Scope:    "openid profile",
	}

	url, err := p.GetAuthorizationURL("https://resource.example.com")
	if err != nil {
		t.Fatalf("GetAuthorizationURL() error = %v", err)
	}

	// Check URL contains expected parts
	if url == "" {
		t.Error("GetAuthorizationURL() returned empty URL")
	}

	// PKCE should be set
	if p.pkce == nil {
		t.Error("PKCE should be set after GetAuthorizationURL()")
	}
}

func TestProvider_ExchangeCode(t *testing.T) {
	// Create mock token server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("Expected POST, got %s", r.Method)
		}

		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm error: %v", err)
		}

		if r.Form.Get("grant_type") != "authorization_code" {
			t.Errorf("grant_type = %q, want %q", r.Form.Get("grant_type"), "authorization_code")
		}

		resp := map[string]any{
			"access_token":  "new-access-token",
			"refresh_token": "new-refresh-token",
			"token_type":    "Bearer",
			"expires_in":    3600,
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	serverHash := "testprovider_exchange"
	defer DeleteTokens(serverHash)
	defer DeleteClientInfo(serverHash)

	p := NewProvider(&ProviderConfig{
		ServerURL:    server.URL,
		ServerHash:   serverHash,
		CallbackPort: 8080,
		CallbackHost: "localhost",
	})

	// Set up state
	p.metadata = &ServerMetadata{
		TokenEndpoint: server.URL,
	}
	p.clientInfo = &ClientInfo{
		ClientID: "test-client",
	}
	p.pkce = &PKCE{
		Verifier:  "test-verifier",
		Challenge: "test-challenge",
		Method:    "S256",
	}

	ctx := context.Background()
	err := p.ExchangeCode(ctx, "test-auth-code")
	if err != nil {
		t.Fatalf("ExchangeCode() error = %v", err)
	}

	// Tokens should be set
	if p.tokens == nil {
		t.Fatal("tokens should be set after ExchangeCode()")
	}
	if p.tokens.AccessToken != "new-access-token" {
		t.Errorf("AccessToken = %q, want %q", p.tokens.AccessToken, "new-access-token")
	}
}

func TestProvider_ExchangeCode_NotInitialized(t *testing.T) {
	p := NewProvider(&ProviderConfig{
		ServerURL:  "https://example.com",
		ServerHash: "testhash",
	})

	ctx := context.Background()
	err := p.ExchangeCode(ctx, "test-code")
	if err == nil {
		t.Error("ExchangeCode() should fail when not initialized")
	}
}

func TestProvider_RefreshToken(t *testing.T) {
	// Create mock token server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm error: %v", err)
		}

		if r.Form.Get("grant_type") != "refresh_token" {
			t.Errorf("grant_type = %q, want %q", r.Form.Get("grant_type"), "refresh_token")
		}

		resp := map[string]any{
			"access_token":  "refreshed-access-token",
			"refresh_token": "new-refresh-token",
			"token_type":    "Bearer",
			"expires_in":    3600,
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	serverHash := "testprovider_refresh"
	defer DeleteTokens(serverHash)
	defer DeleteClientInfo(serverHash)

	// Save client info for the provider
	SaveClientInfo(serverHash, &ClientInfo{
		ClientID: "test-client",
	})

	p := NewProvider(&ProviderConfig{
		ServerURL:    server.URL,
		ServerHash:   serverHash,
		CallbackPort: 8080,
		CallbackHost: "localhost",
	})

	// Set up state
	p.metadata = &ServerMetadata{
		TokenEndpoint: server.URL,
	}
	p.tokens = &Tokens{
		AccessToken:  "old-access-token",
		RefreshToken: "old-refresh-token",
		ExpiresAt:    time.Now().Add(-time.Hour), // expired
	}

	ctx := context.Background()
	err := p.RefreshToken(ctx)
	if err != nil {
		t.Fatalf("RefreshToken() error = %v", err)
	}

	if p.tokens.AccessToken != "refreshed-access-token" {
		t.Errorf("AccessToken = %q, want %q", p.tokens.AccessToken, "refreshed-access-token")
	}
}

func TestProvider_RefreshToken_NoRefreshToken(t *testing.T) {
	p := NewProvider(&ProviderConfig{
		ServerURL:  "https://example.com",
		ServerHash: "testhash",
	})

	// No tokens at all
	ctx := context.Background()
	err := p.RefreshToken(ctx)
	if err == nil {
		t.Error("RefreshToken() should fail with no tokens")
	}

	// Tokens but no refresh token
	p.tokens = &Tokens{
		AccessToken: "test",
	}
	err = p.RefreshToken(ctx)
	if err == nil {
		t.Error("RefreshToken() should fail with no refresh token")
	}
}

func TestProvider_GetAccessToken_WithValidTokens(t *testing.T) {
	serverHash := "testprovider_gettoken"
	defer DeleteTokens(serverHash)

	// Save valid tokens
	tokens := &Tokens{
		AccessToken: "saved-access-token",
		ExpiresAt:   time.Now().Add(time.Hour),
	}
	SaveTokens(serverHash, tokens)

	p := NewProvider(&ProviderConfig{
		ServerURL:  "https://example.com",
		ServerHash: serverHash,
	})

	ctx := context.Background()
	token, err := p.GetAccessToken(ctx)
	if err != nil {
		t.Fatalf("GetAccessToken() error = %v", err)
	}

	if token != "saved-access-token" {
		t.Errorf("token = %q, want %q", token, "saved-access-token")
	}
}

func TestProvider_GetAccessToken_NoTokens(t *testing.T) {
	p := NewProvider(&ProviderConfig{
		ServerURL:  "https://example.com",
		ServerHash: "nonexistent_hash_xyz",
	})

	ctx := context.Background()
	_, err := p.GetAccessToken(ctx)
	if err == nil {
		t.Error("GetAccessToken() should fail with no tokens")
	}
}

func TestProvider_Initialize_WithStaticClientInfo(t *testing.T) {
	// Create mock metadata server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := &ServerMetadata{
			Issuer:                "https://example.com",
			AuthorizationEndpoint: "https://example.com/authorize",
			TokenEndpoint:         "https://example.com/token",
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	staticClient := &ClientInfo{
		ClientID:     "static-client-id",
		ClientSecret: "static-secret",
	}

	p := NewProvider(&ProviderConfig{
		ServerURL:        server.URL,
		ServerHash:       "testinit_static",
		StaticClientInfo: staticClient,
	})

	ctx := context.Background()
	err := p.Initialize(ctx)
	if err != nil {
		t.Fatalf("Initialize() error = %v", err)
	}

	if p.clientInfo != staticClient {
		t.Error("clientInfo should be set to static client")
	}
}