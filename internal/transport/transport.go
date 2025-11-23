// Package transport provides MCP transport implementations.
package transport

import (
	"context"
	"io"

	"github.com/mikluko/mcp-proxy/pkg/jsonrpc"
)

// Transport defines the interface for MCP transports.
type Transport interface {
	// Start initializes the transport connection.
	Start(ctx context.Context) error

	// Send sends a JSON-RPC message to the remote server.
	Send(ctx context.Context, msg *jsonrpc.Message) error

	// Receive returns a channel for incoming messages.
	Receive() <-chan *jsonrpc.Message

	// Close closes the transport connection.
	Close() error
}

// Strategy defines the transport selection strategy.
type Strategy string

// Transport strategy constants.
const (
	StrategyHTTPFirst Strategy = "http-first"
	StrategySSEFirst  Strategy = "sse-first"
	StrategyHTTPOnly  Strategy = "http-only"
	StrategySSEOnly   Strategy = "sse-only"
)

// ParseStrategy parses a strategy string.
func ParseStrategy(s string) Strategy {
	switch s {
	case "http-first":
		return StrategyHTTPFirst
	case "sse-first":
		return StrategySSEFirst
	case "http-only":
		return StrategyHTTPOnly
	case "sse-only":
		return StrategySSEOnly
	default:
		return StrategyHTTPFirst
	}
}

// AuthProvider provides OAuth tokens for authenticated requests.
type AuthProvider interface {
	// GetAccessToken returns the current access token.
	GetAccessToken(ctx context.Context) (string, error)

	// RefreshToken refreshes the access token.
	RefreshToken(ctx context.Context) error
}

// Config holds transport configuration.
type Config struct {
	ServerURL    string
	Headers      map[string]string
	AuthProvider AuthProvider
	Strategy     Strategy
}

// StdioTransport handles communication over stdin/stdout.
type StdioTransport struct {
	reader  io.Reader
	writer  io.Writer
	receive chan *jsonrpc.Message
	done    chan struct{}
}

// NewStdioTransport creates a new stdio transport.
func NewStdioTransport(reader io.Reader, writer io.Writer) *StdioTransport {
	return &StdioTransport{
		reader:  reader,
		writer:  writer,
		receive: make(chan *jsonrpc.Message, 100),
		done:    make(chan struct{}),
	}
}
