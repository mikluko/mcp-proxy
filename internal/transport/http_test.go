package transport

import (
	"context"
	"encoding/json"
	"fmt"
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
