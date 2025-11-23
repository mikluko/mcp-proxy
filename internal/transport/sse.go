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
	"net/url"
	"strings"
	"sync"

	"github.com/mikluko/mcp-proxy/pkg/jsonrpc"
)

// SSETransport implements the Server-Sent Events transport for MCP.
// MCP SSE protocol flow:
// 1. Client opens GET request to establish SSE stream
// 2. Server sends "endpoint" event with URL for POSTing messages
// 3. Client sends messages via POST to the endpoint URL
// 4. Server sends responses via the SSE stream
type SSETransport struct {
	config    *Config
	client    *http.Client
	receive   chan *jsonrpc.Message
	done      chan struct{}
	closeOnce sync.Once
	resp      *http.Response
	mu        sync.Mutex

	// endpoint is the URL to POST messages to (received from server)
	endpoint   *url.URL
	endpointMu sync.RWMutex

	// endpointReady signals when the endpoint has been received
	endpointReady chan struct{}
}

// NewSSETransport creates a new SSE transport.
func NewSSETransport(cfg *Config) *SSETransport {
	slog.Debug("creating SSE transport", "url", cfg.ServerURL)
	return &SSETransport{
		config:        cfg,
		client:        &http.Client{},
		receive:       make(chan *jsonrpc.Message, 100),
		done:          make(chan struct{}),
		endpointReady: make(chan struct{}),
	}
}

// Start establishes the SSE connection and waits for the endpoint event.
func (t *SSETransport) Start(ctx context.Context) error {
	slog.Debug("SSE transport starting", "url", t.config.ServerURL)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.config.ServerURL, nil)
	if err != nil {
		slog.Debug("SSE failed to create request", "error", err)
		return fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("Connection", "keep-alive")

	// Add custom headers
	for k, v := range t.config.Headers {
		req.Header.Set(k, v)
		slog.Debug("SSE adding custom header", "key", k)
	}

	// Add authorization header if auth provider is available
	if t.config.AuthProvider != nil {
		token, err := t.config.AuthProvider.GetAccessToken(ctx)
		if err == nil && token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
			slog.Debug("SSE added authorization header")
		}
	}

	slog.Debug("SSE sending GET request", "url", t.config.ServerURL)
	resp, err := t.client.Do(req)
	if err != nil {
		slog.Debug("SSE connection failed", "error", err)
		return fmt.Errorf("failed to connect: %w", err)
	}

	slog.Debug("SSE received response", "status", resp.StatusCode, "content_type", resp.Header.Get("Content-Type"))

	if resp.StatusCode == http.StatusUnauthorized {
		resp.Body.Close()
		slog.Debug("SSE unauthorized response")
		return ErrUnauthorized
	}

	if resp.StatusCode == http.StatusMethodNotAllowed {
		resp.Body.Close()
		slog.Debug("SSE method not allowed")
		return ErrMethodNotAllowed
	}

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		slog.Debug("SSE unexpected status", "status", resp.StatusCode, "body", string(body))
		return fmt.Errorf("unexpected status %d: %s", resp.StatusCode, string(body))
	}

	t.mu.Lock()
	t.resp = resp
	t.mu.Unlock()

	// Start reading SSE events
	slog.Debug("SSE connection established, starting event reader")
	go t.readEvents(resp.Body)

	// Wait for endpoint event before returning
	slog.Debug("SSE waiting for endpoint event")
	select {
	case <-t.endpointReady:
		slog.Info("SSE transport ready", "endpoint", t.endpoint.String())
		return nil
	case <-ctx.Done():
		slog.Debug("SSE context cancelled while waiting for endpoint")
		t.Close()
		return ctx.Err()
	case <-t.done:
		slog.Debug("SSE transport closed while waiting for endpoint")
		return ErrClosed
	}
}

// readEvents reads SSE events from the response body.
func (t *SSETransport) readEvents(body io.ReadCloser) {
	defer body.Close()
	slog.Debug("SSE event reader started")

	scanner := bufio.NewScanner(body)
	var event strings.Builder
	var lineCount int

	for scanner.Scan() {
		select {
		case <-t.done:
			slog.Debug("SSE event reader stopping (done signal)")
			return
		default:
		}

		line := scanner.Text()
		lineCount++
		slog.Debug("SSE raw line", "line_num", lineCount, "content", line)

		if line == "" {
			// Empty line indicates end of event
			if event.Len() > 0 {
				eventStr := event.String()
				slog.Debug("SSE complete event received", "event", eventStr)
				t.processEvent(eventStr)
				event.Reset()
			}
			continue
		}

		if strings.HasPrefix(line, ":") {
			slog.Debug("SSE comment line ignored", "content", line)
			continue
		}

		event.WriteString(line)
		event.WriteString("\n")
	}

	if err := scanner.Err(); err != nil {
		slog.Warn("SSE scanner error", "error", err)
	}
	slog.Debug("SSE event reader ended", "lines_read", lineCount)
}

// processEvent processes a single SSE event.
func (t *SSETransport) processEvent(eventData string) {
	var eventType string
	var data string

	for _, line := range strings.Split(eventData, "\n") {
		if strings.HasPrefix(line, "event:") {
			eventType = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		} else if strings.HasPrefix(line, "data:") {
			data = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		}
	}

	slog.Debug("SSE parsed event", "type", eventType, "data_length", len(data))

	if data == "" {
		slog.Debug("SSE ignoring event with empty data")
		return
	}

	// Handle "endpoint" event - this contains the URL to POST messages to
	if eventType == "endpoint" {
		slog.Info("SSE received endpoint event", "endpoint", data)
		t.setEndpoint(data)
		return
	}

	// Check if this looks like an endpoint URL (starts with / or http)
	// Some servers might send endpoint without event type
	if eventType == "" && (strings.HasPrefix(data, "/") || strings.HasPrefix(data, "http")) && !strings.HasPrefix(data, "{") {
		slog.Info("SSE detected endpoint URL (no event type)", "endpoint", data)
		t.setEndpoint(data)
		return
	}

	// Default: treat as JSON-RPC message
	var msg jsonrpc.Message
	if err := json.Unmarshal([]byte(data), &msg); err != nil {
		slog.Warn("SSE failed to parse JSON-RPC message", "error", err, "data", data[:min(len(data), 100)])
		return
	}

	slog.Debug("SSE received JSON-RPC message", "id", msg.ID, "method", msg.Method)

	select {
	case t.receive <- &msg:
		slog.Debug("SSE message queued for processing", "id", msg.ID)
	case <-t.done:
		slog.Debug("SSE transport closed, dropping message", "id", msg.ID)
	}
}

// setEndpoint parses and stores the endpoint URL from the server.
func (t *SSETransport) setEndpoint(data string) {
	serverURL, err := url.Parse(t.config.ServerURL)
	if err != nil {
		slog.Error("SSE failed to parse server URL", "url", t.config.ServerURL, "error", err)
		return
	}

	// Parse the endpoint URL (may be relative or absolute)
	endpointURL, err := url.Parse(data)
	if err != nil {
		slog.Error("SSE failed to parse endpoint URL", "endpoint", data, "error", err)
		return
	}

	// Resolve relative URLs against the server URL
	resolved := serverURL.ResolveReference(endpointURL)
	slog.Debug("SSE resolved endpoint URL", "raw", data, "resolved", resolved.String())

	// Verify the endpoint has the same origin as the server
	if resolved.Scheme != serverURL.Scheme || resolved.Host != serverURL.Host {
		slog.Error("SSE endpoint origin mismatch (security check failed)",
			"server_origin", serverURL.Scheme+"://"+serverURL.Host,
			"endpoint_origin", resolved.Scheme+"://"+resolved.Host)
		return
	}

	t.endpointMu.Lock()
	t.endpoint = resolved
	t.endpointMu.Unlock()

	slog.Debug("SSE endpoint set successfully", "endpoint", resolved.String())

	// Signal that endpoint is ready (only once)
	select {
	case <-t.endpointReady:
		slog.Debug("SSE endpoint already signaled ready")
	default:
		close(t.endpointReady)
		slog.Debug("SSE endpoint ready signal sent")
	}
}

// Send sends a JSON-RPC message via HTTP POST to the endpoint URL.
func (t *SSETransport) Send(ctx context.Context, msg *jsonrpc.Message) error {
	// Get the endpoint URL (set by the server via "endpoint" event)
	t.endpointMu.RLock()
	endpoint := t.endpoint
	t.endpointMu.RUnlock()

	if endpoint == nil {
		slog.Error("SSE send failed: endpoint not set")
		return fmt.Errorf("not connected: endpoint not received from server")
	}

	slog.Debug("SSE sending message", "id", msg.ID, "method", msg.Method, "endpoint", endpoint.String())

	data, err := json.Marshal(msg)
	if err != nil {
		slog.Error("SSE failed to marshal message", "error", err)
		return fmt.Errorf("failed to marshal message: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(data))
	if err != nil {
		slog.Error("SSE failed to create POST request", "error", err)
		return fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	// Add custom headers
	for k, v := range t.config.Headers {
		req.Header.Set(k, v)
	}

	// Add authorization header if auth provider is available
	if t.config.AuthProvider != nil {
		token, err := t.config.AuthProvider.GetAccessToken(ctx)
		if err == nil && token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
			slog.Debug("SSE POST request with auth header")
		}
	}

	slog.Debug("SSE sending POST request", "endpoint", endpoint.String(), "body_size", len(data))
	resp, err := t.client.Do(req)
	if err != nil {
		slog.Error("SSE POST request failed", "error", err)
		return fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	slog.Debug("SSE POST response", "status", resp.StatusCode)

	if resp.StatusCode == http.StatusUnauthorized {
		slog.Warn("SSE POST unauthorized")
		return ErrUnauthorized
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		slog.Error("SSE POST unexpected status", "status", resp.StatusCode, "body", string(body))
		return fmt.Errorf("unexpected status %d: %s", resp.StatusCode, string(body))
	}

	slog.Debug("SSE message sent successfully", "id", msg.ID)
	return nil
}

// Receive returns the channel for incoming messages.
func (t *SSETransport) Receive() <-chan *jsonrpc.Message {
	return t.receive
}

// Close closes the SSE transport.
func (t *SSETransport) Close() error {
	t.closeOnce.Do(func() {
		slog.Debug("SSE transport closing")
		close(t.done)
		t.mu.Lock()
		if t.resp != nil {
			t.resp.Body.Close()
		}
		t.mu.Unlock()
		slog.Debug("SSE transport closed")
	})
	return nil
}
