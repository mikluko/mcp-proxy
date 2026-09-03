package transport

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mikluko/mcp-proxy/pkg/jsonrpc"
)

// idToString converts any ID to string for comparison
// This handles the JSON number type issue (float64 vs int)
func idToString(id any) string {
	switch v := id.(type) {
	case float64:
		if v == float64(int(v)) {
			return fmt.Sprintf("%d", int(v))
		}
		return fmt.Sprintf("%f", v)
	case int:
		return fmt.Sprintf("%d", v)
	case string:
		return v
	default:
		return fmt.Sprintf("%v", v)
	}
}

func TestHTTPTransport_Start(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	transport := NewHTTPTransport(&Config{ServerURL: server.URL})
	defer transport.Close()

	ctx := context.Background()
	err := transport.Start(ctx)
	if err != nil {
		t.Errorf("Start() error = %v", err)
	}
}

func TestHTTPTransport_Start_Unauthorized(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	transport := NewHTTPTransport(&Config{ServerURL: server.URL})
	defer transport.Close()

	ctx := context.Background()
	err := transport.Start(ctx)
	if err != ErrUnauthorized {
		t.Errorf("Start() error = %v, want ErrUnauthorized", err)
	}
}

func TestHTTPTransport_Send(t *testing.T) {
	// Create test server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Verify request
		if r.Method != http.MethodPost {
			t.Errorf("Expected POST, got %s", r.Method)
		}
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("Expected Content-Type application/json")
		}

		// For Start() call, body may be empty
		if r.ContentLength == 0 {
			w.WriteHeader(http.StatusOK)
			return
		}

		// Parse request
		var msg jsonrpc.Message
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			t.Errorf("Failed to decode request: %v", err)
		}

		// Send response
		resp := jsonrpc.Message{
			JSONRPC: "2.0",
			ID:      msg.ID,
			Result:  json.RawMessage(`{"status":"ok"}`),
		}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	transport := NewHTTPTransport(&Config{
		ServerURL: server.URL,
		Headers:   map[string]string{"X-Custom": "value"},
	})
	defer transport.Close()

	ctx := context.Background()
	msg, _ := jsonrpc.NewRequest(1, "test/method", nil)

	err := transport.Send(ctx, msg)
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}

	// Check response was received
	select {
	case resp := <-transport.Receive():
		// Use idToString to handle JSON number type issue (float64 vs int)
		if idToString(resp.ID) != idToString(msg.ID) {
			t.Errorf("Response ID = %v, want %v", resp.ID, msg.ID)
		}
	default:
		t.Error("No response received")
	}
}

func TestHTTPTransport_Send_Unauthorized(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	transport := NewHTTPTransport(&Config{ServerURL: server.URL})
	defer transport.Close()

	ctx := context.Background()
	msg, _ := jsonrpc.NewRequest(1, "test", nil)

	err := transport.Send(ctx, msg)
	if err != ErrUnauthorized {
		t.Errorf("Send() error = %v, want ErrUnauthorized", err)
	}
}

func TestHTTPTransport_Send_NotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	transport := NewHTTPTransport(&Config{ServerURL: server.URL})
	defer transport.Close()

	ctx := context.Background()
	msg, _ := jsonrpc.NewRequest(1, "test", nil)

	err := transport.Send(ctx, msg)
	if err != ErrNotFound {
		t.Errorf("Send() error = %v, want ErrNotFound", err)
	}
}

func TestHTTPTransport_Send_MethodNotAllowed(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusMethodNotAllowed)
	}))
	defer server.Close()

	transport := NewHTTPTransport(&Config{ServerURL: server.URL})
	defer transport.Close()

	ctx := context.Background()
	msg, _ := jsonrpc.NewRequest(1, "test", nil)

	err := transport.Send(ctx, msg)
	if err != ErrMethodNotAllowed {
		t.Errorf("Send() error = %v, want ErrMethodNotAllowed", err)
	}
}

func TestHTTPTransport_CustomHeaders(t *testing.T) {
	var receivedHeaders http.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedHeaders = r.Header
		resp := jsonrpc.Message{JSONRPC: "2.0", ID: 1}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	transport := NewHTTPTransport(&Config{
		ServerURL: server.URL,
		Headers: map[string]string{
			"X-Custom-Header": "custom-value",
			"X-Another":       "another-value",
		},
	})
	defer transport.Close()

	ctx := context.Background()
	msg, _ := jsonrpc.NewRequest(1, "test", nil)
	transport.Send(ctx, msg)

	if receivedHeaders.Get("X-Custom-Header") != "custom-value" {
		t.Error("Custom header not received")
	}
	if receivedHeaders.Get("X-Another") != "another-value" {
		t.Error("Another header not received")
	}
}

func TestHTTPTransport_Send_SSEResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"ok\":true}}\n\n")
	}))
	defer server.Close()

	transport := NewHTTPTransport(&Config{ServerURL: server.URL})
	defer transport.Close()

	ctx := context.Background()
	msg, _ := jsonrpc.NewRequest(1, "test", nil)

	if err := transport.Send(ctx, msg); err != nil {
		t.Fatalf("Send() error = %v", err)
	}

	select {
	case got := <-transport.Receive():
		if idToString(got.ID) != "1" {
			t.Errorf("received ID = %v, want 1", got.ID)
		}
	default:
		t.Error("no message delivered from SSE response")
	}
}

func TestHTTPTransport_Send_SSEMultipleFrames(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "data: {\"jsonrpc\":\"2.0\",\"id\":1}\n\ndata: {\"jsonrpc\":\"2.0\",\"id\":2}\n\n")
	}))
	defer server.Close()

	transport := NewHTTPTransport(&Config{ServerURL: server.URL})
	defer transport.Close()

	ctx := context.Background()
	msg, _ := jsonrpc.NewRequest(1, "test", nil)

	if err := transport.Send(ctx, msg); err != nil {
		t.Fatalf("Send() error = %v", err)
	}

	for _, want := range []string{"1", "2"} {
		select {
		case got := <-transport.Receive():
			if idToString(got.ID) != want {
				t.Errorf("received ID = %v, want %v", got.ID, want)
			}
		default:
			t.Fatalf("missing message with ID %v", want)
		}
	}
}

func TestHTTPTransport_Send_AcceptedNoBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	transport := NewHTTPTransport(&Config{ServerURL: server.URL})
	defer transport.Close()

	ctx := context.Background()
	msg := &jsonrpc.Message{JSONRPC: "2.0", Method: "notifications/initialized"}

	if err := transport.Send(ctx, msg); err != nil {
		t.Errorf("Send() error = %v, want nil for 202 with empty body", err)
	}
}

func TestHTTPTransport_SessionID(t *testing.T) {
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("Mcp-Session-Id"))
		w.Header().Set("Mcp-Session-Id", "session-abc")
		resp := jsonrpc.Message{JSONRPC: "2.0", ID: 1}
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	transport := NewHTTPTransport(&Config{ServerURL: server.URL})
	defer transport.Close()

	ctx := context.Background()
	msg, _ := jsonrpc.NewRequest(1, "initialize", nil)
	transport.Send(ctx, msg)
	<-transport.Receive()
	transport.Send(ctx, msg)

	if len(seen) != 2 {
		t.Fatalf("got %d requests, want 2", len(seen))
	}
	if seen[0] != "" {
		t.Errorf("first request sent session %q, want none", seen[0])
	}
	if seen[1] != "session-abc" {
		t.Errorf("second request sent session %q, want session-abc", seen[1])
	}
}

func TestHTTPTransport_Start_ProbeIsValidInitialize(t *testing.T) {
	var body []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	transport := NewHTTPTransport(&Config{ServerURL: server.URL})
	defer transport.Close()

	if err := transport.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	var probe jsonrpc.Message
	if err := json.Unmarshal(body, &probe); err != nil {
		t.Fatalf("probe body is not valid JSON-RPC: %v (body=%q)", err, body)
	}
	if probe.Method != "initialize" {
		t.Errorf("probe method = %q, want initialize", probe.Method)
	}
}
