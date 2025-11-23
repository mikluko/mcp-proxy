// Package server implements HTTP/SSE server for MCP client communication.
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"

	"github.com/mikluko/mcp-proxy/pkg/jsonrpc"
)

// Transport implements HTTP/SSE-based communication with MCP clients.
// It acts as an MCP server, accepting connections from MCP clients.
type Transport struct {
	addr     string
	server   *http.Server
	listener net.Listener

	// Channel for messages received from clients (to be forwarded upstream)
	receive chan *jsonrpc.Message

	// Channel for messages to send to clients (received from upstream)
	// Each connected client gets messages from this broadcast
	broadcast chan *jsonrpc.Message

	// Connected SSE clients
	clients   map[string]*sseClient
	clientsMu sync.RWMutex

	done chan struct{}
	once sync.Once
}

// sseClient represents a connected SSE client.
type sseClient struct {
	id       string
	messages chan *jsonrpc.Message
	done     chan struct{}
}

// New creates a new HTTP/SSE server transport.
func New(addr string) *Transport {
	return &Transport{
		addr:      addr,
		receive:   make(chan *jsonrpc.Message, 100),
		broadcast: make(chan *jsonrpc.Message, 100),
		clients:   make(map[string]*sseClient),
		done:      make(chan struct{}),
	}
}

// Start begins listening for HTTP connections.
func (t *Transport) Start(ctx context.Context) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/sse", t.handleSSE)
	mux.HandleFunc("/message", t.handleMessage)
	// Also handle root for convenience
	mux.HandleFunc("/", t.handleRoot)

	t.server = &http.Server{
		Handler: mux,
	}

	listener, err := net.Listen("tcp", t.addr)
	if err != nil {
		return fmt.Errorf("failed to listen on %s: %w", t.addr, err)
	}
	t.listener = listener

	slog.Info("server: listening", "addr", listener.Addr().String())

	// Start broadcast loop
	go t.broadcastLoop(ctx)

	// Start server
	go func() {
		if err := t.server.Serve(listener); err != nil && err != http.ErrServerClosed {
			slog.Error("server: serve error", "error", err)
		}
	}()

	return nil
}

// broadcastLoop sends messages to all connected clients.
func (t *Transport) broadcastLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.done:
			return
		case msg := <-t.broadcast:
			t.clientsMu.RLock()
			for _, client := range t.clients {
				select {
				case client.messages <- msg:
					slog.Debug("server: broadcast message to client", "client", client.id, "id", msg.ID)
				default:
					slog.Warn("server: client message buffer full", "client", client.id)
				}
			}
			t.clientsMu.RUnlock()
		}
	}
}

// handleRoot handles requests to the root path.
func (t *Transport) handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}

	// Check Accept header to determine if this is an SSE or HTTP request
	accept := r.Header.Get("Accept")
	if accept == "text/event-stream" {
		t.handleSSE(w, r)
		return
	}

	if r.Method == http.MethodPost {
		t.handleMessage(w, r)
		return
	}

	// Return basic info for GET requests
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"name":    "mcp-proxy",
		"version": "1.0",
		"sse":     "/sse",
		"message": "/message",
	})
}

// handleSSE handles SSE connections from clients.
func (t *Transport) handleSSE(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Check if client supports SSE
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "SSE not supported", http.StatusInternalServerError)
		return
	}

	// Generate client ID
	clientID := fmt.Sprintf("client-%d", len(t.clients)+1)

	slog.Info("server: SSE client connected", "client", clientID, "remote", r.RemoteAddr)

	// Set SSE headers
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Access-Control-Allow-Origin", "*")

	// Create client
	client := &sseClient{
		id:       clientID,
		messages: make(chan *jsonrpc.Message, 100),
		done:     make(chan struct{}),
	}

	// Register client
	t.clientsMu.Lock()
	t.clients[clientID] = client
	t.clientsMu.Unlock()

	defer func() {
		t.clientsMu.Lock()
		delete(t.clients, clientID)
		t.clientsMu.Unlock()
		close(client.done)
		slog.Info("server: SSE client disconnected", "client", clientID)
	}()

	// Send endpoint event (MCP SSE protocol requirement)
	fmt.Fprintf(w, "event: endpoint\ndata: /message\n\n")
	flusher.Flush()

	// Send messages to client
	for {
		select {
		case <-r.Context().Done():
			return
		case <-t.done:
			return
		case msg := <-client.messages:
			data, err := json.Marshal(msg)
			if err != nil {
				slog.Error("server: failed to marshal message", "error", err)
				continue
			}

			slog.Debug("server: sending SSE message", "client", clientID, "id", msg.ID)
			fmt.Fprintf(w, "event: message\ndata: %s\n\n", data)
			flusher.Flush()
		}
	}
}

// handleMessage handles POST messages from clients.
func (t *Transport) handleMessage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		slog.Error("server: failed to read request body", "error", err)
		http.Error(w, "Failed to read body", http.StatusBadRequest)
		return
	}
	defer r.Body.Close()

	var msg jsonrpc.Message
	if err := json.Unmarshal(body, &msg); err != nil {
		slog.Error("server: failed to parse JSON-RPC message", "error", err)
		http.Error(w, "Invalid JSON-RPC message", http.StatusBadRequest)
		return
	}

	slog.Debug("server: received message", "id", msg.ID, "method", msg.Method, "remote", r.RemoteAddr)

	// Forward message to proxy
	select {
	case t.receive <- &msg:
		w.WriteHeader(http.StatusAccepted)
	case <-t.done:
		http.Error(w, "Server shutting down", http.StatusServiceUnavailable)
	default:
		slog.Warn("server: receive buffer full")
		http.Error(w, "Server busy", http.StatusServiceUnavailable)
	}
}

// Send sends a message to all connected clients (for upstream responses).
func (t *Transport) Send(_ context.Context, msg *jsonrpc.Message) error {
	select {
	case t.broadcast <- msg:
		return nil
	case <-t.done:
		return fmt.Errorf("server closed")
	}
}

// Receive returns the channel for incoming messages from clients.
func (t *Transport) Receive() <-chan *jsonrpc.Message {
	return t.receive
}

// Close shuts down the HTTP server.
func (t *Transport) Close() error {
	t.once.Do(func() {
		slog.Debug("server: closing transport")
		close(t.done)

		if t.server != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 0)
			defer cancel()
			t.server.Shutdown(ctx)
		}
	})
	return nil
}

// Addr returns the address the server is listening on.
func (t *Transport) Addr() string {
	if t.listener != nil {
		return t.listener.Addr().String()
	}
	return t.addr
}
