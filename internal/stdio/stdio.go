// Package stdio implements stdio-based MCP transport for client communication.
package stdio

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"sync"

	"github.com/mikluko/mcp-proxy/pkg/jsonrpc"
)

// Transport implements stdio-based communication with MCP clients.
type Transport struct {
	stdin   io.Reader
	stdout  io.Writer
	receive chan *jsonrpc.Message
	done    chan struct{}
	once    sync.Once
}

// Config holds stdio transport configuration.
type Config struct {
	Stdin  io.Reader
	Stdout io.Writer
}

// New creates a new stdio transport.
func New(cfg *Config) *Transport {
	stdin := cfg.Stdin
	if stdin == nil {
		stdin = os.Stdin
	}
	stdout := cfg.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}

	return &Transport{
		stdin:   stdin,
		stdout:  stdout,
		receive: make(chan *jsonrpc.Message, 100),
		done:    make(chan struct{}),
	}
}

// Start begins reading from stdin.
func (t *Transport) Start(ctx context.Context) error {
	slog.Debug("stdio: starting transport")
	go t.readLoop(ctx)
	return nil
}

// readLoop reads JSON-RPC messages from stdin.
func (t *Transport) readLoop(ctx context.Context) {
	scanner := bufio.NewScanner(t.stdin)
	// Increase buffer size for large messages
	scanner.Buffer(make([]byte, 1024*1024), 10*1024*1024)

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return
		case <-t.done:
			return
		default:
		}

		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}

		var msg jsonrpc.Message
		if err := json.Unmarshal(line, &msg); err != nil {
			slog.Warn("stdio: failed to parse message", "error", err)
			continue
		}

		slog.Debug("stdio: received message", "id", msg.ID, "method", msg.Method)

		select {
		case t.receive <- &msg:
		case <-ctx.Done():
			return
		case <-t.done:
			return
		}
	}

	if err := scanner.Err(); err != nil {
		slog.Error("stdio: scanner error", "error", err)
	}
	slog.Debug("stdio: read loop ended")
}

// Send writes a JSON-RPC message to stdout.
func (t *Transport) Send(_ context.Context, msg *jsonrpc.Message) error {
	data, err := json.Marshal(msg)
	if err != nil {
		slog.Error("stdio: failed to marshal message", "error", err)
		return err
	}

	slog.Debug("stdio: sending message", "id", msg.ID, "method", msg.Method)

	if _, err := t.stdout.Write(data); err != nil {
		return err
	}
	_, err = t.stdout.Write([]byte("\n"))
	return err
}

// Receive returns the channel for incoming messages.
func (t *Transport) Receive() <-chan *jsonrpc.Message {
	return t.receive
}

// Close closes the stdio transport.
func (t *Transport) Close() error {
	t.once.Do(func() {
		slog.Debug("stdio: closing transport")
		close(t.done)
	})
	return nil
}
