package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestFindAvailablePort(t *testing.T) {
	// Find a port
	port, err := FindAvailablePort(0)
	if err != nil {
		t.Fatalf("FindAvailablePort() error = %v", err)
	}
	if port <= 0 {
		t.Errorf("FindAvailablePort() returned invalid port: %d", port)
	}

	// Find another port - should be different (or same if released)
	port2, err := FindAvailablePort(0)
	if err != nil {
		t.Fatalf("FindAvailablePort() error = %v", err)
	}
	if port2 <= 0 {
		t.Errorf("FindAvailablePort() returned invalid port: %d", port2)
	}
}

func TestCallbackServer_Port(t *testing.T) {
	cs, err := NewCallbackServer(0) // 0 = any available port
	if err != nil {
		t.Fatalf("NewCallbackServer() error = %v", err)
	}
	defer cs.Close()

	port := cs.Port()
	if port <= 0 {
		t.Errorf("Port() = %d, want > 0", port)
	}
}

func TestCallbackServer_HandleCallback(t *testing.T) {
	cs, err := NewCallbackServer(0)
	if err != nil {
		t.Fatalf("NewCallbackServer() error = %v", err)
	}
	defer cs.Close()
	cs.Start()

	// Test successful callback with code
	t.Run("success with code", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/callback?code=test-auth-code", nil)
		rec := httptest.NewRecorder()
		cs.server.Handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Errorf("status = %d, want %d", rec.Code, http.StatusOK)
		}
	})

	// Test callback without code
	t.Run("missing code", func(t *testing.T) {
		cs2, _ := NewCallbackServer(0)
		defer cs2.Close()

		req := httptest.NewRequest(http.MethodGet, "/callback", nil)
		rec := httptest.NewRecorder()
		cs2.server.Handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
		}
	})

	// Test callback with error
	t.Run("error response", func(t *testing.T) {
		cs3, _ := NewCallbackServer(0)
		defer cs3.Close()

		req := httptest.NewRequest(http.MethodGet, "/callback?error=access_denied&error_description=User+denied", nil)
		rec := httptest.NewRecorder()
		cs3.server.Handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
		}
	})
}

func TestCallbackServer_WaitForCode(t *testing.T) {
	cs, err := NewCallbackServer(0)
	if err != nil {
		t.Fatalf("NewCallbackServer() error = %v", err)
	}
	defer cs.Close()
	cs.Start()

	// Simulate callback in background
	go func() {
		time.Sleep(50 * time.Millisecond)
		req := httptest.NewRequest(http.MethodGet, "/callback?code=async-code", nil)
		rec := httptest.NewRecorder()
		cs.server.Handler.ServeHTTP(rec, req)
	}()

	ctx := context.Background()
	code, err := cs.WaitForCode(ctx, 5*time.Second)
	if err != nil {
		t.Fatalf("WaitForCode() error = %v", err)
	}
	if code != "async-code" {
		t.Errorf("WaitForCode() = %q, want %q", code, "async-code")
	}
}

func TestCallbackServer_WaitForCode_Timeout(t *testing.T) {
	cs, err := NewCallbackServer(0)
	if err != nil {
		t.Fatalf("NewCallbackServer() error = %v", err)
	}
	defer cs.Close()
	cs.Start()

	ctx := context.Background()
	_, err = cs.WaitForCode(ctx, 100*time.Millisecond)
	if err == nil {
		t.Error("WaitForCode() expected timeout error, got nil")
	}
}