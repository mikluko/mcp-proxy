package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Provider implements OAuth authentication for MCP.
type Provider struct {
	serverURL    string
	serverHash   string
	callbackPort int
	callbackHost string
	clientName   string

	// Static configuration (optional)
	staticClientInfo     *ClientInfo
	staticClientMetadata *ClientMetadata

	// Runtime state
	metadata   *ServerMetadata
	clientInfo *ClientInfo
	tokens     *Tokens
	pkce       *PKCE

	mu sync.RWMutex
}

// ProviderConfig holds configuration for the auth provider.
type ProviderConfig struct {
	ServerURL            string
	ServerHash           string
	CallbackPort         int
	CallbackHost         string
	ClientName           string
	StaticClientInfo     *ClientInfo
	StaticClientMetadata *ClientMetadata
}

// NewProvider creates a new OAuth provider.
func NewProvider(cfg *ProviderConfig) *Provider {
	slog.Debug("creating OAuth provider",
		"server_url", cfg.ServerURL,
		"server_hash", cfg.ServerHash[:8]+"...",
		"callback_port", cfg.CallbackPort,
		"has_static_client_info", cfg.StaticClientInfo != nil,
		"has_static_client_metadata", cfg.StaticClientMetadata != nil)
	return &Provider{
		serverURL:            cfg.ServerURL,
		serverHash:           cfg.ServerHash,
		callbackPort:         cfg.CallbackPort,
		callbackHost:         cfg.CallbackHost,
		clientName:           cfg.ClientName,
		staticClientInfo:     cfg.StaticClientInfo,
		staticClientMetadata: cfg.StaticClientMetadata,
	}
}

// GetAccessToken returns the current access token.
func (p *Provider) GetAccessToken(ctx context.Context) (string, error) {
	p.mu.RLock()
	tokens := p.tokens
	p.mu.RUnlock()

	if tokens == nil {
		slog.Debug("auth: no tokens in memory, attempting to load from disk")
		// Try to load from disk
		loaded, err := LoadTokens(p.serverHash)
		if err != nil {
			slog.Debug("auth: no tokens available on disk", "error", err)
			return "", fmt.Errorf("no tokens available")
		}
		slog.Debug("auth: loaded tokens from disk")
		p.mu.Lock()
		p.tokens = loaded
		tokens = loaded
		p.mu.Unlock()
	}

	if tokens.IsExpired() && tokens.RefreshToken != "" {
		slog.Debug("auth: access token expired, attempting refresh")
		if err := p.RefreshToken(ctx); err != nil {
			slog.Warn("auth: token refresh failed", "error", err)
			return "", err
		}
		p.mu.RLock()
		tokens = p.tokens
		p.mu.RUnlock()
	}

	slog.Debug("auth: returning access token", "expires_at", tokens.ExpiresAt)
	return tokens.AccessToken, nil
}

// RefreshToken refreshes the access token.
func (p *Provider) RefreshToken(ctx context.Context) error {
	slog.Debug("auth: starting token refresh")

	p.mu.RLock()
	tokens := p.tokens
	clientInfo := p.clientInfo
	metadata := p.metadata
	p.mu.RUnlock()

	if tokens == nil || tokens.RefreshToken == "" {
		slog.Debug("auth: no refresh token available")
		return fmt.Errorf("no refresh token available")
	}

	if metadata == nil {
		slog.Debug("auth: fetching server metadata for refresh")
		var err error
		metadata, err = FetchServerMetadata(ctx, p.serverURL)
		if err != nil {
			slog.Error("auth: failed to fetch metadata for refresh", "error", err)
			return err
		}
		p.mu.Lock()
		p.metadata = metadata
		p.mu.Unlock()
	}

	if clientInfo == nil {
		slog.Debug("auth: loading client info for refresh")
		loaded, err := LoadClientInfo(p.serverHash)
		if err != nil {
			slog.Error("auth: no client info available for refresh", "error", err)
			return fmt.Errorf("no client info available: %w", err)
		}
		clientInfo = loaded
		p.mu.Lock()
		p.clientInfo = loaded
		p.mu.Unlock()
	}

	// Exchange refresh token
	data := url.Values{}
	data.Set("grant_type", "refresh_token")
	data.Set("refresh_token", tokens.RefreshToken)
	data.Set("client_id", clientInfo.ClientID)
	if clientInfo.ClientSecret != "" {
		data.Set("client_secret", clientInfo.ClientSecret)
	}

	slog.Debug("auth: sending refresh token request", "endpoint", metadata.TokenEndpoint)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, metadata.TokenEndpoint,
		strings.NewReader(data.Encode()))
	if err != nil {
		slog.Error("auth: failed to create refresh request", "error", err)
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		slog.Error("auth: refresh request failed", "error", err)
		return err
	}
	defer resp.Body.Close()

	slog.Debug("auth: refresh response", "status", resp.StatusCode)
	if resp.StatusCode != http.StatusOK {
		slog.Error("auth: token refresh failed", "status", resp.StatusCode)
		return fmt.Errorf("token refresh failed: %d", resp.StatusCode)
	}

	var newTokens Tokens
	if err := json.NewDecoder(resp.Body).Decode(&newTokens); err != nil {
		slog.Error("auth: failed to decode refresh response", "error", err)
		return err
	}

	// Calculate expiry time
	if newTokens.ExpiresIn > 0 {
		newTokens.ExpiresAt = time.Now().Add(time.Duration(newTokens.ExpiresIn) * time.Second)
	}

	p.mu.Lock()
	p.tokens = &newTokens
	p.mu.Unlock()

	slog.Info("auth: token refreshed successfully", "expires_at", newTokens.ExpiresAt)
	return SaveTokens(p.serverHash, &newTokens)
}

// Initialize prepares the OAuth provider for authentication.
func (p *Provider) Initialize(ctx context.Context) error {
	slog.Debug("auth: initializing provider")

	// Try to load existing tokens
	if tokens, err := LoadTokens(p.serverHash); err == nil {
		slog.Debug("auth: found existing tokens on disk")
		p.mu.Lock()
		p.tokens = tokens
		p.mu.Unlock()

		if !tokens.IsExpired() {
			slog.Info("auth: using existing valid tokens", "expires_at", tokens.ExpiresAt)
			return nil // Already authenticated
		}

		slog.Debug("auth: existing tokens expired, attempting refresh")
		if tokens.RefreshToken != "" {
			if err := p.RefreshToken(ctx); err == nil {
				slog.Info("auth: refreshed existing tokens")
				return nil
			}
			slog.Debug("auth: refresh failed, will need new authentication")
		}
	} else {
		slog.Debug("auth: no existing tokens found", "error", err)
	}

	// Fetch server metadata
	slog.Debug("auth: fetching server metadata", "url", p.serverURL)
	metadata, err := FetchServerMetadata(ctx, p.serverURL)
	if err != nil {
		slog.Error("auth: failed to fetch server metadata", "error", err)
		return fmt.Errorf("failed to fetch server metadata: %w", err)
	}
	slog.Debug("auth: server metadata retrieved",
		"issuer", metadata.Issuer,
		"has_registration", metadata.RegistrationEndpoint != "")
	p.mu.Lock()
	p.metadata = metadata
	p.mu.Unlock()

	// Use static client info or load/register
	if p.staticClientInfo != nil {
		slog.Debug("auth: using static client info", "client_id", p.staticClientInfo.ClientID)
		p.mu.Lock()
		p.clientInfo = p.staticClientInfo
		p.mu.Unlock()
	} else {
		clientInfo, err := LoadClientInfo(p.serverHash)
		if err != nil {
			slog.Debug("auth: no stored client info, attempting registration")
			// Need to register
			if metadata.RegistrationEndpoint == "" {
				slog.Error("auth: server does not support dynamic client registration")
				return fmt.Errorf("server does not support dynamic client registration and no static client info provided")
			}
			clientInfo, err = p.registerClient(ctx, metadata)
			if err != nil {
				slog.Error("auth: client registration failed", "error", err)
				return fmt.Errorf("failed to register client: %w", err)
			}
			slog.Info("auth: client registered successfully", "client_id", clientInfo.ClientID)
		} else {
			slog.Debug("auth: loaded stored client info", "client_id", clientInfo.ClientID)
		}
		p.mu.Lock()
		p.clientInfo = clientInfo
		p.mu.Unlock()
	}

	slog.Debug("auth: provider initialized")
	return nil
}

// registerClient performs dynamic client registration.
func (p *Provider) registerClient(ctx context.Context, metadata *ServerMetadata) (*ClientInfo, error) {
	redirectURI := fmt.Sprintf("http://%s:%d/callback", p.callbackHost, p.callbackPort)
	slog.Debug("auth: registering client", "redirect_uri", redirectURI, "endpoint", metadata.RegistrationEndpoint)

	clientMeta := &ClientMetadata{
		RedirectURIs:            []string{redirectURI},
		TokenEndpointAuthMethod: "none",
		GrantTypes:              []string{"authorization_code", "refresh_token"},
		ResponseTypes:           []string{"code"},
		ClientName:              p.clientName,
	}

	// Merge with static metadata if provided
	if p.staticClientMetadata != nil {
		slog.Debug("auth: merging static client metadata")
		if p.staticClientMetadata.Scope != "" {
			clientMeta.Scope = p.staticClientMetadata.Scope
		}
		if p.staticClientMetadata.SoftwareID != "" {
			clientMeta.SoftwareID = p.staticClientMetadata.SoftwareID
		}
		if p.staticClientMetadata.SoftwareVersion != "" {
			clientMeta.SoftwareVersion = p.staticClientMetadata.SoftwareVersion
		}
	}

	data, err := json.Marshal(clientMeta)
	if err != nil {
		slog.Error("auth: failed to marshal client metadata", "error", err)
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, metadata.RegistrationEndpoint,
		strings.NewReader(string(data)))
	if err != nil {
		slog.Error("auth: failed to create registration request", "error", err)
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	slog.Debug("auth: sending registration request")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		slog.Error("auth: registration request failed", "error", err)
		return nil, err
	}
	defer resp.Body.Close()

	slog.Debug("auth: registration response", "status", resp.StatusCode)
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		slog.Error("auth: registration failed", "status", resp.StatusCode)
		return nil, fmt.Errorf("registration failed: %d", resp.StatusCode)
	}

	var clientInfo ClientInfo
	if err := json.NewDecoder(resp.Body).Decode(&clientInfo); err != nil {
		slog.Error("auth: failed to decode registration response", "error", err)
		return nil, err
	}

	slog.Debug("auth: saving client info", "client_id", clientInfo.ClientID)
	if err := SaveClientInfo(p.serverHash, &clientInfo); err != nil {
		slog.Error("auth: failed to save client info", "error", err)
		return nil, err
	}

	return &clientInfo, nil
}

// GetAuthorizationURL returns the OAuth authorization URL.
func (p *Provider) GetAuthorizationURL(resource string) (string, error) {
	slog.Debug("auth: building authorization URL", "resource", resource)

	p.mu.RLock()
	metadata := p.metadata
	clientInfo := p.clientInfo
	p.mu.RUnlock()

	if metadata == nil || clientInfo == nil {
		slog.Error("auth: provider not initialized")
		return "", fmt.Errorf("provider not initialized")
	}

	// Generate PKCE
	slog.Debug("auth: generating PKCE challenge")
	pkce, err := NewPKCE()
	if err != nil {
		slog.Error("auth: failed to generate PKCE", "error", err)
		return "", err
	}
	p.mu.Lock()
	p.pkce = pkce
	p.mu.Unlock()

	redirectURI := fmt.Sprintf("http://%s:%d/callback", p.callbackHost, p.callbackPort)

	params := url.Values{}
	params.Set("response_type", "code")
	params.Set("client_id", clientInfo.ClientID)
	params.Set("redirect_uri", redirectURI)
	params.Set("code_challenge", pkce.Challenge)
	params.Set("code_challenge_method", pkce.Method)

	if resource != "" {
		params.Set("resource", resource)
	}

	if clientInfo.Scope != "" {
		params.Set("scope", clientInfo.Scope)
	}

	authURL := metadata.AuthorizationEndpoint + "?" + params.Encode()
	slog.Debug("auth: authorization URL built", "endpoint", metadata.AuthorizationEndpoint)
	return authURL, nil
}

// ExchangeCode exchanges an authorization code for tokens.
func (p *Provider) ExchangeCode(ctx context.Context, code string) error {
	slog.Debug("auth: exchanging authorization code for tokens")

	p.mu.RLock()
	metadata := p.metadata
	clientInfo := p.clientInfo
	pkce := p.pkce
	p.mu.RUnlock()

	if metadata == nil || clientInfo == nil || pkce == nil {
		slog.Error("auth: provider not initialized for code exchange")
		return fmt.Errorf("provider not initialized")
	}

	redirectURI := fmt.Sprintf("http://%s:%d/callback", p.callbackHost, p.callbackPort)

	data := url.Values{}
	data.Set("grant_type", "authorization_code")
	data.Set("code", code)
	data.Set("redirect_uri", redirectURI)
	data.Set("client_id", clientInfo.ClientID)
	data.Set("code_verifier", pkce.Verifier)
	if clientInfo.ClientSecret != "" {
		data.Set("client_secret", clientInfo.ClientSecret)
	}

	slog.Debug("auth: sending token exchange request", "endpoint", metadata.TokenEndpoint)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, metadata.TokenEndpoint,
		strings.NewReader(data.Encode()))
	if err != nil {
		slog.Error("auth: failed to create token exchange request", "error", err)
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		slog.Error("auth: token exchange request failed", "error", err)
		return err
	}
	defer resp.Body.Close()

	slog.Debug("auth: token exchange response", "status", resp.StatusCode)
	if resp.StatusCode != http.StatusOK {
		slog.Error("auth: token exchange failed", "status", resp.StatusCode)
		return fmt.Errorf("token exchange failed: %d", resp.StatusCode)
	}

	var tokens Tokens
	if err := json.NewDecoder(resp.Body).Decode(&tokens); err != nil {
		slog.Error("auth: failed to decode token response", "error", err)
		return err
	}

	if tokens.ExpiresIn > 0 {
		tokens.ExpiresAt = time.Now().Add(time.Duration(tokens.ExpiresIn) * time.Second)
	}

	p.mu.Lock()
	p.tokens = &tokens
	p.mu.Unlock()

	slog.Info("auth: tokens obtained successfully", "expires_at", tokens.ExpiresAt)
	return SaveTokens(p.serverHash, &tokens)
}

// HasValidTokens returns true if valid tokens are available.
func (p *Provider) HasValidTokens() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.tokens != nil && !p.tokens.IsExpired()
}
