package proxy

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/mikluko/mcp-proxy/pkg/jsonrpc"
)

func TestPatternToRegex(t *testing.T) {
	tests := []struct {
		pattern string
		input   string
		match   bool
	}{
		// Exact match
		{"deleteTool", "deleteTool", true},
		{"deleteTool", "deleteTools", false},
		{"deleteTool", "xdeleteTool", false},

		// Prefix wildcard
		{"delete*", "deleteTool", true},
		{"delete*", "deleteUser", true},
		{"delete*", "delete", true},
		{"delete*", "xdelete", false},

		// Suffix wildcard
		{"*Tool", "deleteTool", true},
		{"*Tool", "createTool", true},
		{"*Tool", "Tool", true},
		{"*Tool", "Toolx", false},

		// Both wildcards (case-sensitive)
		{"*delete*", "candeleteUser", true},
		{"*delete*", "delete", true},
		{"*delete*", "deleteAll", true},
		{"*Delete*", "canDeleteUser", true},

		// Middle wildcard
		{"get*User", "getUser", true},
		{"get*User", "getCurrentUser", true},
		{"get*User", "getUsers", false},

		// Special regex chars should be escaped
		{"test.tool", "test.tool", true},
		{"test.tool", "testXtool", false},
		{"test[0]", "test[0]", true},
		{"test[0]", "test0", false},
	}

	for _, tt := range tests {
		t.Run(tt.pattern+"_"+tt.input, func(t *testing.T) {
			re := patternToRegex(tt.pattern)
			got := re.MatchString(tt.input)
			if got != tt.match {
				t.Errorf("patternToRegex(%q).MatchString(%q) = %v, want %v",
					tt.pattern, tt.input, got, tt.match)
			}
		})
	}
}

func TestProxy_ShouldIncludeTool(t *testing.T) {
	// Note: patterns are case-sensitive
	p := New(&Config{
		Upstream:     &mockTransport{},
		Downstream:   &mockTransport{},
		IgnoredTools: []string{"delete*", "*Dangerous*", "exactMatch"},
	})

	tests := []struct {
		name    string
		include bool
	}{
		{"deleteTool", false},
		{"deleteUser", false},
		{"createTool", true},
		{"someDangerousThing", false}, // matches *Dangerous*
		{"dangerousAction", true},     // case-sensitive: no match
		{"exactMatch", false},
		{"exactMatchPlus", true},
		{"safeOperation", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := p.shouldIncludeTool(tt.name)
			if got != tt.include {
				t.Errorf("shouldIncludeTool(%q) = %v, want %v", tt.name, got, tt.include)
			}
		})
	}
}

func TestProxy_ShouldIncludeTool_NoPatterns(t *testing.T) {
	p := New(&Config{
		Upstream:     &mockTransport{},
		Downstream:   &mockTransport{},
		IgnoredTools: nil,
	})

	// All tools should be included when no patterns
	tools := []string{"anything", "delete", "dangerous"}
	for _, tool := range tools {
		if !p.shouldIncludeTool(tool) {
			t.Errorf("shouldIncludeTool(%q) = false, want true (no patterns)", tool)
		}
	}
}

func TestProxy_FilterToolsListResponse(t *testing.T) {
	p := New(&Config{
		Upstream:     &mockTransport{},
		Downstream:   &mockTransport{},
		IgnoredTools: []string{"delete*", "remove*"},
	})

	// Create a tools/list response
	result := map[string]any{
		"tools": []map[string]any{
			{"name": "createUser", "description": "Creates a user"},
			{"name": "deleteUser", "description": "Deletes a user"},
			{"name": "listUsers", "description": "Lists users"},
			{"name": "removeItem", "description": "Removes an item"},
		},
	}
	resultJSON, _ := json.Marshal(result)

	msg := &jsonrpc.Message{
		JSONRPC: "2.0",
		ID:      1,
		Result:  resultJSON,
	}

	p.filterToolsListResponse(msg)

	// Parse filtered result
	var filtered struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(msg.Result, &filtered); err != nil {
		t.Fatalf("Failed to unmarshal filtered result: %v", err)
	}

	// Should only have createUser and listUsers
	if len(filtered.Tools) != 2 {
		t.Errorf("Expected 2 tools, got %d", len(filtered.Tools))
	}

	for _, tool := range filtered.Tools {
		if strings.HasPrefix(tool.Name, "delete") || strings.HasPrefix(tool.Name, "remove") {
			t.Errorf("Tool %q should have been filtered out", tool.Name)
		}
	}
}

func TestProxy_ModifyInitialize(t *testing.T) {
	p := New(&Config{
		Upstream:   &mockTransport{},
		Downstream: &mockTransport{},
	})

	params := map[string]any{
		"protocolVersion": "2024-11-05",
		"clientInfo": map[string]any{
			"name":    "TestClient",
			"version": "1.0",
		},
	}
	paramsJSON, _ := json.Marshal(params)

	msg := &jsonrpc.Message{
		JSONRPC: "2.0",
		ID:      1,
		Method:  "initialize",
		Params:  paramsJSON,
	}

	p.modifyInitialize(msg)

	// Parse modified params
	var modified map[string]any
	if err := json.Unmarshal(msg.Params, &modified); err != nil {
		t.Fatalf("Failed to unmarshal modified params: %v", err)
	}

	clientInfo := modified["clientInfo"].(map[string]any)
	name := clientInfo["name"].(string)

	if !strings.Contains(name, "via mcp-proxy") {
		t.Errorf("Client name should contain proxy identifier, got: %s", name)
	}
	if !strings.Contains(name, "TestClient") {
		t.Errorf("Client name should preserve original name, got: %s", name)
	}
}

// mockTransport implements Transport for testing
type mockTransport struct {
	messages chan *jsonrpc.Message
	sent     []*jsonrpc.Message
}

func (m *mockTransport) Send(_ context.Context, msg *jsonrpc.Message) error {
	m.sent = append(m.sent, msg)
	return nil
}

func (m *mockTransport) Receive() <-chan *jsonrpc.Message {
	if m.messages == nil {
		m.messages = make(chan *jsonrpc.Message, 10)
	}
	return m.messages
}

func (m *mockTransport) Close() error {
	return nil
}

func TestProxy_Run_ContextCancel(t *testing.T) {
	upstream := &mockTransport{
		messages: make(chan *jsonrpc.Message, 10),
	}
	downstream := &mockTransport{
		messages: make(chan *jsonrpc.Message, 10),
	}

	p := New(&Config{
		Upstream:   upstream,
		Downstream: downstream,
	})

	ctx, cancel := context.WithCancel(context.Background())

	errCh := make(chan error, 1)
	go func() {
		errCh <- p.Run(ctx)
	}()

	// Cancel context
	cancel()

	select {
	case err := <-errCh:
		if err != context.Canceled {
			t.Errorf("Run() error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Error("Run() did not return after context cancel")
	}
}

func TestProxy_ReadDownstream_ForwardsToUpstream(t *testing.T) {
	upstream := &mockTransport{
		messages: make(chan *jsonrpc.Message, 10),
	}
	downstream := &mockTransport{
		messages: make(chan *jsonrpc.Message, 10),
	}

	p := New(&Config{
		Upstream:   upstream,
		Downstream: downstream,
	})

	// Send a message from downstream
	msg := &jsonrpc.Message{
		JSONRPC: "2.0",
		ID:      1,
		Method:  "tools/list",
	}
	downstream.messages <- msg

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Run proxy in background
	go p.Run(ctx)

	// Wait for message to be forwarded
	time.Sleep(50 * time.Millisecond)
	cancel()

	// Check message was sent to upstream
	if len(upstream.sent) != 1 {
		t.Fatalf("Expected 1 message sent to upstream, got %d", len(upstream.sent))
	}
	if upstream.sent[0].Method != "tools/list" {
		t.Errorf("Method = %q, want %q", upstream.sent[0].Method, "tools/list")
	}
}

func TestProxy_ReadDownstream_Initialize(t *testing.T) {
	upstream := &mockTransport{
		messages: make(chan *jsonrpc.Message, 10),
	}
	downstream := &mockTransport{
		messages: make(chan *jsonrpc.Message, 10),
	}

	p := New(&Config{
		Upstream:   upstream,
		Downstream: downstream,
	})

	params := map[string]any{
		"clientInfo": map[string]any{
			"name":    "TestClient",
			"version": "1.0",
		},
	}
	paramsJSON, _ := json.Marshal(params)

	msg := &jsonrpc.Message{
		JSONRPC: "2.0",
		ID:      1,
		Method:  "initialize",
		Params:  paramsJSON,
	}
	downstream.messages <- msg

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go p.Run(ctx)

	time.Sleep(50 * time.Millisecond)
	cancel()

	// Check initialize was modified
	if len(upstream.sent) != 1 {
		t.Fatalf("Expected 1 message sent, got %d", len(upstream.sent))
	}

	var sentParams map[string]any
	json.Unmarshal(upstream.sent[0].Params, &sentParams)
	clientInfo := sentParams["clientInfo"].(map[string]any)
	name := clientInfo["name"].(string)

	if !strings.Contains(name, "mcp-proxy") {
		t.Errorf("Initialize should be modified, got name: %s", name)
	}
}

func TestProxy_ReadDownstream_ToolCallBlocked(t *testing.T) {
	upstream := &mockTransport{
		messages: make(chan *jsonrpc.Message, 10),
	}
	downstream := &mockTransport{
		messages: make(chan *jsonrpc.Message, 10),
	}

	p := New(&Config{
		Upstream:     upstream,
		Downstream:   downstream,
		IgnoredTools: []string{"delete*"},
	})

	params := map[string]any{
		"name": "deleteUser",
	}
	paramsJSON, _ := json.Marshal(params)

	msg := &jsonrpc.Message{
		JSONRPC: "2.0",
		ID:      1,
		Method:  "tools/call",
		Params:  paramsJSON,
	}
	downstream.messages <- msg

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go p.Run(ctx)

	time.Sleep(50 * time.Millisecond)
	cancel()

	// Should NOT be sent to upstream
	if len(upstream.sent) != 0 {
		t.Errorf("Blocked tool call should not be sent to upstream, got %d messages", len(upstream.sent))
	}

	// Error response should be sent to downstream
	if len(downstream.sent) != 1 {
		t.Errorf("Error response should be sent to downstream, got %d messages", len(downstream.sent))
	}
}

func TestProxy_ReadUpstream_ForwardsToDownstream(t *testing.T) {
	upstream := &mockTransport{
		messages: make(chan *jsonrpc.Message, 10),
	}
	downstream := &mockTransport{
		messages: make(chan *jsonrpc.Message, 10),
	}

	p := New(&Config{
		Upstream:   upstream,
		Downstream: downstream,
	})

	// Send a response from upstream
	resp := &jsonrpc.Message{
		JSONRPC: "2.0",
		ID:      1,
		Result:  json.RawMessage(`{"status":"ok"}`),
	}
	upstream.messages <- resp

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go p.Run(ctx)

	time.Sleep(50 * time.Millisecond)
	cancel()

	// Check response was sent to downstream
	if len(downstream.sent) != 1 {
		t.Fatalf("Expected 1 message sent to downstream, got %d", len(downstream.sent))
	}
}

func TestProxy_ReadUpstream_FilterToolsList(t *testing.T) {
	upstream := &mockTransport{
		messages: make(chan *jsonrpc.Message, 10),
	}
	downstream := &mockTransport{
		messages: make(chan *jsonrpc.Message, 10),
	}

	p := New(&Config{
		Upstream:     upstream,
		Downstream:   downstream,
		IgnoredTools: []string{"delete*"},
	})

	// First, send request from downstream to create pending entry
	reqMsg := &jsonrpc.Message{
		JSONRPC: "2.0",
		ID:      1,
		Method:  "tools/list",
	}
	downstream.messages <- reqMsg

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go p.Run(ctx)

	time.Sleep(50 * time.Millisecond)

	// Now send tools/list response from upstream
	result := map[string]any{
		"tools": []map[string]any{
			{"name": "createUser"},
			{"name": "deleteUser"},
		},
	}
	resultJSON, _ := json.Marshal(result)

	resp := &jsonrpc.Message{
		JSONRPC: "2.0",
		ID:      1,
		Result:  resultJSON,
	}
	upstream.messages <- resp

	time.Sleep(50 * time.Millisecond)
	cancel()

	// Find the response (should be after the initial request forward if any)
	var responseFound bool
	for _, sent := range downstream.sent {
		if sent.Result != nil {
			responseFound = true
			// deleteUser should be filtered out
			output := string(sent.Result)
			if strings.Contains(output, "deleteUser") {
				t.Error("deleteUser should be filtered out")
			}
			if !strings.Contains(output, "createUser") {
				t.Error("createUser should be present")
			}
		}
	}
	if !responseFound {
		t.Error("No response found in downstream sent messages")
	}
}
