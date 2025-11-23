package jsonrpc

import (
	"encoding/json"
	"testing"
)

func TestNewRequest(t *testing.T) {
	tests := []struct {
		name   string
		id     any
		method string
		params any
	}{
		{
			name:   "with int ID",
			id:     1,
			method: "test/method",
			params: nil,
		},
		{
			name:   "with string ID",
			id:     "req-123",
			method: "tools/list",
			params: nil,
		},
		{
			name:   "with params",
			id:     42,
			method: "tools/call",
			params: map[string]string{"name": "value"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := NewRequest(tt.id, tt.method, tt.params)
			if err != nil {
				t.Fatalf("NewRequest() error = %v", err)
			}

			if msg.JSONRPC != "2.0" {
				t.Errorf("JSONRPC = %q, want %q", msg.JSONRPC, "2.0")
			}
			if msg.ID != tt.id {
				t.Errorf("ID = %v, want %v", msg.ID, tt.id)
			}
			if msg.Method != tt.method {
				t.Errorf("Method = %q, want %q", msg.Method, tt.method)
			}

			if tt.params != nil && msg.Params == nil {
				t.Error("Params should not be nil")
			}
			if tt.params == nil && msg.Params != nil {
				t.Error("Params should be nil")
			}
		})
	}
}

func TestNewResponse(t *testing.T) {
	tests := []struct {
		name   string
		id     any
		result any
	}{
		{
			name:   "with nil result",
			id:     1,
			result: nil,
		},
		{
			name:   "with map result",
			id:     "resp-1",
			result: map[string]string{"status": "ok"},
		},
		{
			name:   "with struct result",
			id:     42,
			result: struct {
				Name string `json:"name"`
			}{Name: "test"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg, err := NewResponse(tt.id, tt.result)
			if err != nil {
				t.Fatalf("NewResponse() error = %v", err)
			}

			if msg.JSONRPC != "2.0" {
				t.Errorf("JSONRPC = %q, want %q", msg.JSONRPC, "2.0")
			}
			if msg.ID != tt.id {
				t.Errorf("ID = %v, want %v", msg.ID, tt.id)
			}
			if msg.Method != "" {
				t.Errorf("Method should be empty, got %q", msg.Method)
			}

			if tt.result != nil && msg.Result == nil {
				t.Error("Result should not be nil")
			}
			if tt.result == nil && msg.Result != nil {
				t.Error("Result should be nil")
			}
		})
	}
}

func TestNewErrorResponse(t *testing.T) {
	msg := NewErrorResponse(1, CodeMethodNotFound, "method not found")

	if msg.JSONRPC != "2.0" {
		t.Errorf("JSONRPC = %q, want %q", msg.JSONRPC, "2.0")
	}
	if msg.ID != 1 {
		t.Errorf("ID = %v, want 1", msg.ID)
	}
	if msg.Error == nil {
		t.Fatal("Error should not be nil")
	}
	if msg.Error.Code != CodeMethodNotFound {
		t.Errorf("Error.Code = %d, want %d", msg.Error.Code, CodeMethodNotFound)
	}
	if msg.Error.Message != "method not found" {
		t.Errorf("Error.Message = %q, want %q", msg.Error.Message, "method not found")
	}
}

func TestMessage_IsRequest(t *testing.T) {
	tests := []struct {
		name     string
		msg      Message
		expected bool
	}{
		{
			name:     "request with id and method",
			msg:      Message{ID: 1, Method: "test"},
			expected: true,
		},
		{
			name:     "notification (no id)",
			msg:      Message{Method: "test"},
			expected: false,
		},
		{
			name:     "response (no method)",
			msg:      Message{ID: 1, Result: []byte(`{}`)},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.msg.IsRequest(); got != tt.expected {
				t.Errorf("IsRequest() = %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestMessage_IsNotification(t *testing.T) {
	tests := []struct {
		name     string
		msg      Message
		expected bool
	}{
		{
			name:     "notification (method, no id)",
			msg:      Message{Method: "notifications/cancelled"},
			expected: true,
		},
		{
			name:     "request (has id)",
			msg:      Message{ID: 1, Method: "test"},
			expected: false,
		},
		{
			name:     "empty message",
			msg:      Message{},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.msg.IsNotification(); got != tt.expected {
				t.Errorf("IsNotification() = %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestMessage_IsResponse(t *testing.T) {
	tests := []struct {
		name     string
		msg      Message
		expected bool
	}{
		{
			name:     "response (id, no method)",
			msg:      Message{ID: 1, Result: []byte(`{}`)},
			expected: true,
		},
		{
			name:     "error response",
			msg:      Message{ID: 1, Error: &Error{Code: -32600}},
			expected: true,
		},
		{
			name:     "request (has method)",
			msg:      Message{ID: 1, Method: "test"},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.msg.IsResponse(); got != tt.expected {
				t.Errorf("IsResponse() = %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestMessage_JSONSerialization(t *testing.T) {
	// Create a request
	req, _ := NewRequest(1, "tools/list", nil)

	// Serialize
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}

	// Deserialize
	var parsed Message
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}

	if parsed.JSONRPC != req.JSONRPC {
		t.Errorf("JSONRPC = %q, want %q", parsed.JSONRPC, req.JSONRPC)
	}
	if parsed.Method != req.Method {
		t.Errorf("Method = %q, want %q", parsed.Method, req.Method)
	}
	// Note: ID comparison needs type-aware handling due to JSON number parsing
}

func TestMessage_OmitEmpty(t *testing.T) {
	// Response should omit method, params
	resp, _ := NewResponse(1, map[string]string{"key": "value"})

	data, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}

	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}

	if _, exists := raw["method"]; exists {
		t.Error("method should be omitted from response")
	}
	if _, exists := raw["params"]; exists {
		t.Error("params should be omitted from response")
	}
	if _, exists := raw["error"]; exists {
		t.Error("error should be omitted from success response")
	}
}

func TestErrorCodes(t *testing.T) {
	// Verify standard error codes
	if CodeParseError != -32700 {
		t.Errorf("CodeParseError = %d, want -32700", CodeParseError)
	}
	if CodeInvalidRequest != -32600 {
		t.Errorf("CodeInvalidRequest = %d, want -32600", CodeInvalidRequest)
	}
	if CodeMethodNotFound != -32601 {
		t.Errorf("CodeMethodNotFound = %d, want -32601", CodeMethodNotFound)
	}
	if CodeInvalidParams != -32602 {
		t.Errorf("CodeInvalidParams = %d, want -32602", CodeInvalidParams)
	}
	if CodeInternalError != -32603 {
		t.Errorf("CodeInternalError = %d, want -32603", CodeInternalError)
	}
}