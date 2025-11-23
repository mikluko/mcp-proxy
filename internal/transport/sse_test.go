package transport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mikluko/mcp-proxy/pkg/jsonrpc"
)

func TestNewSSETransport(t *testing.T) {
	transport := NewSSETransport(&Config{
		ServerURL: "https://example.com/sse",
	})

	if transport == nil {
		t.Fatal("NewSSETransport() returned nil")
	}
	if transport.receive == nil {
		t.Error("receive channel should not be nil")
	}
	if transport.done == nil {
		t.Error("done channel should not be nil")
	}
	if transport.endpointReady == nil {
		t.Error("endpointReady channel should not be nil")
	}
}

func TestSSETransport_Start_Unauthorized(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	transport := NewSSETransport(&Config{ServerURL: server.URL})

	err := transport.Start(t.Context())
	if err != ErrUnauthorized {
		t.Errorf("Start() error = %v, want ErrUnauthorized", err)
	}
}

func TestSSETransport_Start_MethodNotAllowed(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusMethodNotAllowed)
	}))
	defer server.Close()

	transport := NewSSETransport(&Config{ServerURL: server.URL})

	err := transport.Start(t.Context())
	if err != ErrMethodNotAllowed {
		t.Errorf("Start() error = %v, want ErrMethodNotAllowed", err)
	}
}

func TestSSETransport_Start_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify SSE headers
		if r.Header.Get("Accept") != "text/event-stream" {
			t.Errorf("Accept header = %q, want %q", r.Header.Get("Accept"), "text/event-stream")
		}

		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		// Send the endpoint event first (required by MCP SSE protocol)
		fmt.Fprintf(w, "event: endpoint\ndata: /messages\n\n")
		w.(http.Flusher).Flush()

		// Send an SSE message event
		msg := jsonrpc.Message{
			JSONRPC: "2.0",
			ID:      1,
			Result:  json.RawMessage(`{"status":"ok"}`),
		}
		data, _ := json.Marshal(msg)
		fmt.Fprintf(w, "event: message\ndata: %s\n\n", data)
		w.(http.Flusher).Flush()
	}))
	defer server.Close()

	transport := NewSSETransport(&Config{ServerURL: server.URL})
	defer transport.Close()

	err := transport.Start(t.Context())
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	// Wait for message
	select {
	case msg := <-transport.Receive():
		if msg.JSONRPC != "2.0" {
			t.Errorf("JSONRPC = %q, want %q", msg.JSONRPC, "2.0")
		}
	case <-time.After(time.Second):
		t.Error("Timeout waiting for SSE message")
	}
}

func TestSSETransport_Start_WaitsForEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		// Don't send endpoint event - Start should block/timeout
	}))
	defer server.Close()

	transport := NewSSETransport(&Config{ServerURL: server.URL})
	defer transport.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	err := transport.Start(ctx)
	if err != context.DeadlineExceeded {
		t.Errorf("Start() error = %v, want context.DeadlineExceeded", err)
	}
}

func TestSSETransport_Send(t *testing.T) {
	var receivedMethod string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var msg jsonrpc.Message
			json.NewDecoder(r.Body).Decode(&msg)
			receivedMethod = msg.Method
			w.WriteHeader(http.StatusOK)
			return
		}
		// For GET (SSE connection) - send endpoint event
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, "event: endpoint\ndata: /messages\n\n")
		w.(http.Flusher).Flush()

		// Keep connection open
		<-r.Context().Done()
	}))
	defer server.Close()

	transport := NewSSETransport(&Config{ServerURL: server.URL})
	defer transport.Close()

	ctx := t.Context()
	err := transport.Start(ctx)
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	msg, _ := jsonrpc.NewRequest(1, "test/method", nil)

	err = transport.Send(ctx, msg)
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}

	if receivedMethod != "test/method" {
		t.Errorf("receivedMethod = %q, want %q", receivedMethod, "test/method")
	}
}

func TestSSETransport_Send_WithoutEndpoint(t *testing.T) {
	transport := NewSSETransport(&Config{ServerURL: "https://example.com"})
	defer transport.Close()

	msg, _ := jsonrpc.NewRequest(1, "test", nil)

	err := transport.Send(t.Context(), msg)
	if err == nil {
		t.Error("Send() should error when endpoint not set")
	}
}

func TestSSETransport_Send_Unauthorized(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			// SSE connection - send endpoint event
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			fmt.Fprintf(w, "event: endpoint\ndata: /messages\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		// POST returns unauthorized
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	transport := NewSSETransport(&Config{ServerURL: server.URL})
	defer transport.Close()

	ctx := t.Context()
	err := transport.Start(ctx)
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	msg, _ := jsonrpc.NewRequest(1, "test", nil)

	err = transport.Send(ctx, msg)
	if err != ErrUnauthorized {
		t.Errorf("Send() error = %v, want ErrUnauthorized", err)
	}
}

func TestSSETransport_CustomHeaders(t *testing.T) {
	var receivedHeaders http.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedHeaders = r.Header
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		// Send endpoint event so Start() completes
		fmt.Fprintf(w, "event: endpoint\ndata: /messages\n\n")
		w.(http.Flusher).Flush()
	}))
	defer server.Close()

	transport := NewSSETransport(&Config{
		ServerURL: server.URL,
		Headers: map[string]string{
			"X-Custom-Header": "custom-value",
		},
	})
	defer transport.Close()

	transport.Start(t.Context())

	if receivedHeaders.Get("X-Custom-Header") != "custom-value" {
		t.Error("Custom header not received")
	}
}

func TestSSETransport_Close(t *testing.T) {
	transport := NewSSETransport(&Config{ServerURL: "https://example.com"})

	// Close should not panic and should be idempotent (even without Start)
	err := transport.Close()
	if err != nil {
		t.Errorf("Close() error = %v", err)
	}

	// Second close should be safe
	err = transport.Close()
	if err != nil {
		t.Errorf("Second Close() error = %v", err)
	}
}

func TestSSETransport_Receive(t *testing.T) {
	transport := NewSSETransport(&Config{ServerURL: "https://example.com"})

	ch := transport.Receive()
	if ch == nil {
		t.Error("Receive() returned nil channel")
	}
}

func TestSSETransport_ProcessEvent_InvalidJSON(t *testing.T) {
	transport := NewSSETransport(&Config{ServerURL: "https://example.com"})

	// This should not panic - invalid JSON is silently ignored
	transport.processEvent("data: invalid json\n")

	select {
	case <-transport.Receive():
		t.Error("Should not receive message for invalid JSON")
	default:
		// Expected - no message
	}
}

func TestSSETransport_ProcessEvent_EmptyData(t *testing.T) {
	transport := NewSSETransport(&Config{ServerURL: "https://example.com"})

	// Empty data should be ignored
	transport.processEvent("event: ping\n")

	select {
	case <-transport.Receive():
		t.Error("Should not receive message for empty data")
	default:
		// Expected - no message
	}
}

func TestSSETransport_ProcessEvent_ValidMessage(t *testing.T) {
	transport := NewSSETransport(&Config{ServerURL: "https://example.com"})
	defer transport.Close()

	msg := jsonrpc.Message{
		JSONRPC: "2.0",
		ID:      42,
		Method:  "test",
	}
	data, _ := json.Marshal(msg)
	transport.processEvent(fmt.Sprintf("data: %s\n", data))

	select {
	case received := <-transport.Receive():
		if idToString(received.ID) != "42" {
			t.Errorf("ID = %v, want 42", received.ID)
		}
	case <-time.After(100 * time.Millisecond):
		t.Error("Should receive valid message")
	}
}

func TestSSETransport_ProcessEvent_EndpointEvent(t *testing.T) {
	transport := NewSSETransport(&Config{ServerURL: "https://example.com/sse"})
	defer transport.Close()

	// Process endpoint event
	transport.processEvent("event: endpoint\ndata: /messages?session_id=abc123\n")

	// Wait for endpoint to be set
	select {
	case <-transport.endpointReady:
		// Good - endpoint was set
	case <-time.After(100 * time.Millisecond):
		t.Fatal("endpointReady channel should be closed")
	}

	// Verify endpoint was set correctly
	transport.endpointMu.RLock()
	endpoint := transport.endpoint
	transport.endpointMu.RUnlock()

	if endpoint == nil {
		t.Fatal("endpoint should be set")
	}

	expected := "https://example.com/messages?session_id=abc123"
	if endpoint.String() != expected {
		t.Errorf("endpoint = %q, want %q", endpoint.String(), expected)
	}
}

func TestSSETransport_ProcessEvent_RelativeEndpoint(t *testing.T) {
	transport := NewSSETransport(&Config{ServerURL: "https://example.com/v1/sse"})
	defer transport.Close()

	// Process endpoint event with relative URL
	transport.processEvent("event: endpoint\ndata: ../messages\n")

	// Wait for endpoint to be set
	select {
	case <-transport.endpointReady:
		// Good
	case <-time.After(100 * time.Millisecond):
		t.Fatal("endpointReady channel should be closed")
	}

	transport.endpointMu.RLock()
	endpoint := transport.endpoint
	transport.endpointMu.RUnlock()

	if endpoint == nil {
		t.Fatal("endpoint should be set")
	}

	expected := "https://example.com/messages"
	if endpoint.String() != expected {
		t.Errorf("endpoint = %q, want %q", endpoint.String(), expected)
	}
}

func TestSSETransport_ProcessEvent_DifferentOriginRejected(t *testing.T) {
	transport := NewSSETransport(&Config{ServerURL: "https://example.com/sse"})
	defer transport.Close()

	// Process endpoint event with different origin - should be rejected
	transport.processEvent("event: endpoint\ndata: https://evil.com/messages\n")

	// Endpoint should NOT be set
	select {
	case <-transport.endpointReady:
		t.Error("endpointReady should not be closed for different origin")
	case <-time.After(50 * time.Millisecond):
		// Expected - endpoint was rejected
	}

	transport.endpointMu.RLock()
	endpoint := transport.endpoint
	transport.endpointMu.RUnlock()

	if endpoint != nil {
		t.Errorf("endpoint should be nil for different origin, got %q", endpoint.String())
	}
}

func TestSSETransport_EndpointUsedForSend(t *testing.T) {
	var postPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			postPath = r.URL.Path + "?" + r.URL.RawQuery
			w.WriteHeader(http.StatusOK)
			return
		}
		// SSE connection - send endpoint with session_id
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, "event: endpoint\ndata: /messages?session_id=test123\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()

	transport := NewSSETransport(&Config{ServerURL: server.URL + "/sse"})
	defer transport.Close()

	ctx := t.Context()
	err := transport.Start(ctx)
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	msg, _ := jsonrpc.NewRequest(1, "test/method", nil)
	err = transport.Send(ctx, msg)
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}

	expected := "/messages?session_id=test123"
	if postPath != expected {
		t.Errorf("POST path = %q, want %q", postPath, expected)
	}
}