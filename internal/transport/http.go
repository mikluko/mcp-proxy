package transport

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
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

	// Streamable HTTP session, assigned by the server via Mcp-Session-Id.
	sessionMu sync.RWMutex
	sessionID string
}

func (t *HTTPTransport) getSessionID() string {
	t.sessionMu.RLock()
	defer t.sessionMu.RUnlock()
	return t.sessionID
}

func (t *HTTPTransport) setSessionID(id string) {
	if id == "" {
		return
	}
	t.sessionMu.Lock()
	defer t.sessionMu.Unlock()
	if t.sessionID != id {
		t.sessionID = id
		slog.Debug("HTTP captured session id", "session", id)
	}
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

	// Probe with a well-formed initialize request. An empty body makes servers
	// that answer malformed input with 200 + a JSON-RPC parse error look
	// unauthenticated-friendly, so the 401 that drives the OAuth flow is never
	// observed. A valid request forces the server to apply its real auth policy.
	probe := []byte(`{"jsonrpc":"2.0","id":"probe","method":"initialize",` +
		`"params":{"protocolVersion":"2025-06-18","capabilities":{},` +
		`"clientInfo":{"name":"mcp-proxy","version":"probe"}}}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.config.ServerURL, bytes.NewReader(probe))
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

	// Echo the session assigned by the server on the initialize response.
	if sid := t.getSessionID(); sid != "" {
		req.Header.Set("Mcp-Session-Id", sid)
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

	// Capture the session the server assigns on initialize.
	t.setSessionID(resp.Header.Get("Mcp-Session-Id"))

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

	// Notifications and responses carrying no payload come back as 202 Accepted
	// with an empty body; there is nothing to decode.
	if resp.StatusCode == http.StatusAccepted || resp.ContentLength == 0 {
		slog.Debug("HTTP POST accepted with no body", "status", resp.StatusCode)
		return nil
	}

	// Streamable HTTP lets the server answer a POST with either application/json
	// or text/event-stream. Decode according to what it actually sent.
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		return t.dispatchSSE(ctx, resp.Body)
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

// dispatchSSE reads SSE frames from a response body and delivers every
// JSON-RPC message it finds to the receive channel.
func (t *HTTPTransport) dispatchSSE(ctx context.Context, body io.Reader) error {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	var data strings.Builder

	flush := func() error {
		if data.Len() == 0 {
			return nil
		}
		payload := data.String()
		data.Reset()
		var msg jsonrpc.Message
		if err := json.Unmarshal([]byte(payload), &msg); err != nil {
			slog.Error("SSE failed to decode frame", "error", err)
			return fmt.Errorf("failed to decode SSE frame: %w", err)
		}
		select {
		case t.receive <- &msg:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-t.done:
			return ErrClosed
		}
	}

	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if err := flush(); err != nil {
				return err
			}
		case strings.HasPrefix(line, "data:"):
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("SSE read error: %w", err)
	}
	return flush()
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
