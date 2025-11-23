// Package proxy implements the bidirectional MCP proxy.
package proxy

import (
	"context"
	"encoding/json"
	"log/slog"
	"regexp"
	"strings"
	"sync"

	"github.com/mikluko/mcp-proxy/pkg/jsonrpc"
)

// Transport defines the interface for MCP transports (both upstream and downstream).
type Transport interface {
	// Send sends a JSON-RPC message.
	Send(ctx context.Context, msg *jsonrpc.Message) error

	// Receive returns a channel for incoming messages.
	Receive() <-chan *jsonrpc.Message

	// Close closes the transport.
	Close() error
}

// Proxy handles bidirectional communication between downstream (client) and upstream (server) transports.
type Proxy struct {
	upstream     Transport
	downstream   Transport
	ignoredTools []string
	patterns     []*regexp.Regexp
	pending      sync.Map // map[any]*jsonrpc.Message - pending requests
}

// Config holds proxy configuration.
type Config struct {
	Upstream     Transport
	Downstream   Transport
	IgnoredTools []string
}

// New creates a new proxy instance.
func New(cfg *Config) *Proxy {
	slog.Debug("proxy: creating new proxy instance", "ignored_tools_count", len(cfg.IgnoredTools))

	p := &Proxy{
		upstream:     cfg.Upstream,
		downstream:   cfg.Downstream,
		ignoredTools: cfg.IgnoredTools,
	}

	// Compile ignore patterns
	for _, pattern := range cfg.IgnoredTools {
		slog.Debug("proxy: adding ignore pattern", "pattern", pattern)
		p.patterns = append(p.patterns, patternToRegex(pattern))
	}

	return p
}

// Run starts the proxy and blocks until context is cancelled.
func (p *Proxy) Run(ctx context.Context) error {
	slog.Info("proxy: starting bidirectional proxy")
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	errCh := make(chan error, 2)

	// Read from downstream (client) and forward to upstream (server)
	go func() {
		slog.Debug("proxy: starting downstream reader")
		if err := p.readDownstream(ctx); err != nil && ctx.Err() == nil {
			slog.Error("proxy: downstream reader error", "error", err)
			errCh <- err
		}
		slog.Debug("proxy: downstream reader stopped")
	}()

	// Read from upstream (server) and forward to downstream (client)
	go func() {
		slog.Debug("proxy: starting upstream reader")
		if err := p.readUpstream(ctx); err != nil && ctx.Err() == nil {
			slog.Error("proxy: upstream reader error", "error", err)
			errCh <- err
		}
		slog.Debug("proxy: upstream reader stopped")
	}()

	select {
	case <-ctx.Done():
		slog.Info("proxy: shutting down", "reason", ctx.Err())
		return ctx.Err()
	case err := <-errCh:
		slog.Error("proxy: fatal error", "error", err)
		return err
	}
}

// readDownstream reads JSON-RPC messages from downstream and forwards to upstream.
func (p *Proxy) readDownstream(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case msg, ok := <-p.downstream.Receive():
			if !ok {
				slog.Debug("proxy: downstream receive channel closed")
				return nil
			}

			slog.Debug("proxy: received from downstream", "id", msg.ID, "method", msg.Method)

			// Handle tool call filtering
			if msg.Method == "tools/call" && msg.ID != nil {
				var params struct {
					Name string `json:"name"`
				}
				if err := json.Unmarshal(msg.Params, &params); err == nil {
					if !p.shouldIncludeTool(params.Name) {
						slog.Debug("proxy: blocking ignored tool call", "tool", params.Name)
						// Send error response back to client
						errResp := jsonrpc.NewErrorResponse(msg.ID, jsonrpc.CodeInternalError,
							"Tool \""+params.Name+"\" is not available")
						p.sendDownstream(ctx, errResp)
						continue
					}
				}
			}

			// Store request for response transformation
			if msg.IsRequest() {
				p.pending.Store(msg.ID, msg)
			}

			// Modify initialize message to include proxy info
			if msg.Method == "initialize" {
				slog.Debug("proxy: modifying initialize message")
				p.modifyInitialize(msg)
			}

			slog.Debug("proxy: forwarding to upstream", "id", msg.ID, "method", msg.Method)

			if err := p.upstream.Send(ctx, msg); err != nil {
				slog.Error("proxy: failed to send to upstream", "error", err, "id", msg.ID)
				return err
			}
		}
	}
}

// readUpstream reads messages from upstream and forwards to downstream.
func (p *Proxy) readUpstream(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case msg, ok := <-p.upstream.Receive():
			if !ok {
				slog.Debug("proxy: upstream receive channel closed")
				return nil
			}

			slog.Debug("proxy: received from upstream", "id", msg.ID, "method", msg.Method, "is_response", msg.IsResponse())

			// Transform tools/list response to filter ignored tools
			if msg.IsResponse() {
				if req, ok := p.pending.LoadAndDelete(msg.ID); ok {
					reqMsg := req.(*jsonrpc.Message)
					if reqMsg.Method == "tools/list" && msg.Result != nil {
						slog.Debug("proxy: filtering tools/list response")
						p.filterToolsListResponse(msg)
					}
				}
			}

			slog.Debug("proxy: forwarding to downstream", "id", msg.ID)
			p.sendDownstream(ctx, msg)
		}
	}
}

// filterToolsListResponse filters out ignored tools from the response.
func (p *Proxy) filterToolsListResponse(msg *jsonrpc.Message) {
	if len(p.ignoredTools) == 0 {
		return
	}

	var result struct {
		Tools []struct {
			Name        string          `json:"name"`
			Description string          `json:"description,omitempty"`
			InputSchema json.RawMessage `json:"inputSchema,omitempty"`
		} `json:"tools"`
	}

	if err := json.Unmarshal(msg.Result, &result); err != nil {
		slog.Warn("proxy: failed to parse tools/list response", "error", err)
		return
	}

	originalCount := len(result.Tools)
	filtered := make([]any, 0, len(result.Tools))
	for _, tool := range result.Tools {
		if p.shouldIncludeTool(tool.Name) {
			filtered = append(filtered, tool)
		} else {
			slog.Debug("proxy: filtering out tool", "tool", tool.Name)
		}
	}

	slog.Debug("proxy: filtered tools list", "original", originalCount, "filtered", len(filtered))

	newResult := map[string]any{"tools": filtered}
	if data, err := json.Marshal(newResult); err == nil {
		msg.Result = data
	}
}

// modifyInitialize modifies the initialize message to include proxy info.
func (p *Proxy) modifyInitialize(msg *jsonrpc.Message) {
	var params map[string]any
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		return
	}

	if clientInfo, ok := params["clientInfo"].(map[string]any); ok {
		if name, ok := clientInfo["name"].(string); ok {
			clientInfo["name"] = name + " (via mcp-proxy)"
		}
	}

	if data, err := json.Marshal(params); err == nil {
		msg.Params = data
	}
}

// sendDownstream sends a message to downstream.
func (p *Proxy) sendDownstream(ctx context.Context, msg *jsonrpc.Message) {
	if err := p.downstream.Send(ctx, msg); err != nil {
		slog.Error("proxy: failed to send to downstream", "error", err, "id", msg.ID)
	}
}

// shouldIncludeTool checks if a tool should be included (not ignored).
func (p *Proxy) shouldIncludeTool(name string) bool {
	for _, pattern := range p.patterns {
		if pattern.MatchString(name) {
			return false
		}
	}
	return true
}

// patternToRegex converts a glob pattern to a regex.
func patternToRegex(pattern string) *regexp.Regexp {
	// Escape special regex characters except *
	escaped := regexp.QuoteMeta(pattern)
	// Replace \* with .*
	escaped = strings.ReplaceAll(escaped, `\*`, `.*`)
	return regexp.MustCompile("^" + escaped + "$")
}
