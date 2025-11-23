package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"

	"github.com/mikluko/mcp-proxy/pkg/jsonrpc"
)

// HTTPTransport implements the Streamable HTTP transport for MCP.
type HTTPTransport struct {
	config   *Config
	client   *http.Client
	receive  chan *jsonrpc.Message
	done     chan struct{}
	closeOnce sync.Once
}

// NewHTTPTransport creates a new HTTP transport.
func NewHTTPTransport(cfg *Config) *HTTPTransport {
	slog.Debug("creating HTTP transport", "url", cfg.ServerURL)
	return &HTTPTransport{
		config:  cfg,
		client:  &http.Client{},
		receive: make(chan *jsonrpc.Message, 100),
		done:    make(chan struct{}),
	}
}

// Start initializes the HTTP transport by verifying connectivity.
func (t *HTTPTransport) Start(ctx context.Context) error {
	slog.Debug("HTTP transport starting", "url", t.config.ServerURL)

	// Make a test request to verify connectivity and auth status.
	// We send an empty POST to check if the server responds.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.config.ServerURL, nil)
	if err != nil {
		slog.Debug("HTTP failed to create request", "error", err)
		return fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")

	// Add custom headers
	for k, v := range t.config.Headers {
		req.Header.Set(k, v)
		slog.Debug("HTTP adding custom header", "key", k)
	}

	// Add authorization header if auth provider is available
	if t.config.AuthProvider != nil {
		token, err := t.config.AuthProvider.GetAccessToken(ctx)
		if err == nil && token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
			slog.Debug("HTTP added authorization header")
		}
	}

	slog.Debug("HTTP sending connectivity check", "url", t.config.ServerURL)
	resp, err := t.client.Do(req)
	if err != nil {
		slog.Debug("HTTP connectivity check failed", "error", err)
		return fmt.Errorf("connectivity check failed: %w", err)
	}
	defer resp.Body.Close()

	slog.Debug("HTTP received response", "status", resp.StatusCode)

	if resp.StatusCode == http.StatusUnauthorized {
		slog.Debug("HTTP unauthorized response")
		return ErrUnauthorized
	}

	if resp.StatusCode == http.StatusNotFound {
		slog.Debug("HTTP not found response")
		return ErrNotFound
	}

	if resp.StatusCode == http.StatusMethodNotAllowed {
		slog.Debug("HTTP method not allowed response")
		return ErrMethodNotAllowed
	}

	// Server is reachable - any other status (including 4xx for bad request) is fine
	// since we're just checking connectivity, not sending a valid message
	slog.Info("HTTP transport ready", "url", t.config.ServerURL)
	return nil
}

// Send sends a JSON-RPC message via HTTP POST.
func (t *HTTPTransport) Send(ctx context.Context, msg *jsonrpc.Message) error {
	slog.Debug("HTTP sending message", "id", msg.ID, "method", msg.Method)

	data, err := json.Marshal(msg)
	if err != nil {
		slog.Error("HTTP failed to marshal message", "error", err)
		return fmt.Errorf("failed to marshal message: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.config.ServerURL, bytes.NewReader(data))
	if err != nil {
		slog.Error("HTTP failed to create request", "error", err)
		return fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")

	// Add custom headers
	for k, v := range t.config.Headers {
		req.Header.Set(k, v)
	}

	// Add authorization header if auth provider is available
	if t.config.AuthProvider != nil {
		token, err := t.config.AuthProvider.GetAccessToken(ctx)
		if err == nil && token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
			slog.Debug("HTTP POST request with auth header")
		}
	}

	slog.Debug("HTTP sending POST request", "url", t.config.ServerURL, "body_size", len(data))
	resp, err := t.client.Do(req)
	if err != nil {
		slog.Error("HTTP POST request failed", "error", err)
		return fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	slog.Debug("HTTP POST response", "status", resp.StatusCode)

	if resp.StatusCode == http.StatusUnauthorized {
		slog.Warn("HTTP POST unauthorized")
		return ErrUnauthorized
	}

	if resp.StatusCode == http.StatusNotFound {
		slog.Debug("HTTP POST not found")
		return ErrNotFound
	}

	if resp.StatusCode == http.StatusMethodNotAllowed {
		slog.Debug("HTTP POST method not allowed")
		return ErrMethodNotAllowed
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		slog.Error("HTTP POST unexpected status", "status", resp.StatusCode, "body", string(body))
		return fmt.Errorf("unexpected status %d: %s", resp.StatusCode, string(body))
	}

	// Parse response
	var response jsonrpc.Message
	if err := json.NewDecoder(resp.Body).Decode(&response); err != nil {
		slog.Error("HTTP failed to decode response", "error", err)
		return fmt.Errorf("failed to decode response: %w", err)
	}

	slog.Debug("HTTP received response", "id", response.ID, "method", response.Method)

	// Send response to receive channel
	select {
	case t.receive <- &response:
		slog.Debug("HTTP response queued for processing", "id", response.ID)
	case <-ctx.Done():
		slog.Debug("HTTP context cancelled, dropping response", "id", response.ID)
		return ctx.Err()
	case <-t.done:
		slog.Debug("HTTP transport closed, dropping response", "id", response.ID)
		return ErrClosed
	}

	return nil
}

// Receive returns the channel for incoming messages.
func (t *HTTPTransport) Receive() <-chan *jsonrpc.Message {
	return t.receive
}

// Close closes the HTTP transport.
func (t *HTTPTransport) Close() error {
	t.closeOnce.Do(func() {
		slog.Debug("HTTP transport closing")
		close(t.done)
		slog.Debug("HTTP transport closed")
	})
	return nil
}
