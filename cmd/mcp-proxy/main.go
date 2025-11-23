// Package main implements the mcp-proxy CLI application.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/alecthomas/kong"
	"github.com/mikluko/mcp-proxy/internal/auth"
	"github.com/mikluko/mcp-proxy/internal/config"
	"github.com/mikluko/mcp-proxy/internal/logging"
	"github.com/mikluko/mcp-proxy/internal/proxy"
	"github.com/mikluko/mcp-proxy/internal/server"
	"github.com/mikluko/mcp-proxy/internal/stdio"
	"github.com/mikluko/mcp-proxy/internal/transport"
	"github.com/pkg/browser"
)

var version = "dev"

// CLI defines the command-line interface.
type CLI struct {
	ServerURL string `arg:"" required:"" help:"Remote MCP server URL"`
	Port      int    `arg:"" optional:"" default:"3334" help:"OAuth callback port"`

	Listen      string     `help:"Listen address for HTTP mode (e.g., :8080)" short:"l"`
	Header      []string   `help:"Custom headers (KEY:VALUE)" short:"H"`
	Transport   string     `help:"Upstream transport strategy" enum:"http-first,sse-first,http-only,sse-only" default:"http-first"`
	Host        string     `help:"OAuth callback hostname" default:"localhost"`
	AllowHTTP   bool       `help:"Allow non-HTTPS connections"`
	LogLevel    slog.Level `help:"Log level (debug, info, warn, error)" default:"info"`
	EnableProxy bool       `help:"Use HTTP_PROXY/HTTPS_PROXY environment variables"`
	IgnoreTool  []string   `help:"Ignore tools matching pattern (wildcards supported)"`
	AuthTimeout int        `help:"OAuth callback timeout in seconds" default:"30"`
	Resource    string     `help:"OAuth resource parameter"`

	StaticOAuthClientMetadata string `help:"Static OAuth client metadata (JSON or @file)"`
	StaticOAuthClientInfo     string `help:"Static OAuth client info (JSON or @file)"`

	Version kong.VersionFlag `help:"Show version"`
}

func main() {
	var cli CLI
	ctx := kong.Parse(&cli,
		kong.Name("mcp-proxy"),
		kong.Description("Proxy for connecting MCP clients to remote MCP servers with OAuth support"),
		kong.Vars{"version": version},
	)

	// Initialize logging
	logging.Setup(cli.LogLevel)

	if err := run(ctx, &cli); err != nil {
		slog.Error("fatal error", "error", err)
		os.Exit(1)
	}
}

func run(_ *kong.Context, cli *CLI) error {
	// Validate URL
	if !strings.HasPrefix(cli.ServerURL, "https://") && !strings.HasPrefix(cli.ServerURL, "http://") {
		return fmt.Errorf("server URL must start with http:// or https://")
	}

	isHTTPS := strings.HasPrefix(cli.ServerURL, "https://")
	isLocalhost := strings.Contains(cli.ServerURL, "localhost") || strings.Contains(cli.ServerURL, "127.0.0.1")

	if !isHTTPS && !isLocalhost && !cli.AllowHTTP {
		return fmt.Errorf("non-HTTPS URLs are only allowed for localhost or with --allow-http flag")
	}

	// Parse headers
	headers := make(map[string]string)
	for _, h := range cli.Header {
		parts := strings.SplitN(h, ":", 2)
		if len(parts) != 2 {
			slog.Warn("ignoring invalid header", "header", h)
			continue
		}
		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])
		// Expand environment variables
		value = os.Expand(value, func(name string) string {
			if v, ok := os.LookupEnv(name); ok {
				return v
			}
			slog.Warn("environment variable not found", "name", name)
			return ""
		})
		headers[key] = value
	}

	// Calculate server hash
	serverHash := config.ServerHash(cli.ServerURL, cli.Resource, headers)

	// Parse static OAuth config
	var staticClientInfo *auth.ClientInfo
	var staticClientMetadata *auth.ClientMetadata

	if cli.StaticOAuthClientInfo != "" {
		data, err := loadJSONOrFile(cli.StaticOAuthClientInfo)
		if err != nil {
			return fmt.Errorf("failed to load static OAuth client info: %w", err)
		}
		staticClientInfo = &auth.ClientInfo{}
		if err := json.Unmarshal(data, staticClientInfo); err != nil {
			return fmt.Errorf("failed to parse static OAuth client info: %w", err)
		}
	}

	if cli.StaticOAuthClientMetadata != "" {
		data, err := loadJSONOrFile(cli.StaticOAuthClientMetadata)
		if err != nil {
			return fmt.Errorf("failed to load static OAuth client metadata: %w", err)
		}
		staticClientMetadata = &auth.ClientMetadata{}
		if err := json.Unmarshal(data, staticClientMetadata); err != nil {
			return fmt.Errorf("failed to parse static OAuth client metadata: %w", err)
		}
	}

	// Create auth provider
	authProvider := auth.NewProvider(&auth.ProviderConfig{
		ServerURL:            cli.ServerURL,
		ServerHash:           serverHash,
		CallbackPort:         cli.Port,
		CallbackHost:         cli.Host,
		ClientName:           "MCP Proxy",
		StaticClientInfo:     staticClientInfo,
		StaticClientMetadata: staticClientMetadata,
	})

	// Set up context with cancellation
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Handle signals
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		slog.Info("shutting down")
		cancel()
	}()

	// Create upstream transport config
	upstreamCfg := &transport.Config{
		ServerURL:    cli.ServerURL,
		Headers:      headers,
		AuthProvider: authProvider,
		Strategy:     transport.ParseStrategy(cli.Transport),
	}

	strategy := transport.ParseStrategy(cli.Transport)

	// Connect to upstream server (with auth if needed)
	upstream, err := connectWithAuth(ctx, upstreamCfg, strategy, authProvider, cli)
	if err != nil {
		return err
	}
	defer upstream.Close()

	slog.Info("connected to upstream server", "url", cli.ServerURL, "transport", cli.Transport)

	// Create downstream transport based on --listen flag
	var downstream proxy.Transport

	if cli.Listen != "" {
		// HTTP/SSE server mode
		slog.Info("starting HTTP/SSE server mode", "listen", cli.Listen)
		httpServer := server.New(cli.Listen)
		if err := httpServer.Start(ctx); err != nil {
			return fmt.Errorf("failed to start HTTP server: %w", err)
		}
		defer httpServer.Close()
		downstream = httpServer
		slog.Info("HTTP/SSE server listening", "addr", httpServer.Addr())
	} else {
		// Stdio mode (default)
		slog.Info("starting stdio mode")
		stdioTransport := stdio.New(&stdio.Config{})
		if err := stdioTransport.Start(ctx); err != nil {
			return fmt.Errorf("failed to start stdio transport: %w", err)
		}
		defer stdioTransport.Close()
		downstream = stdioTransport
	}

	// Create and run proxy
	p := proxy.New(&proxy.Config{
		Upstream:     upstream,
		Downstream:   downstream,
		IgnoredTools: cli.IgnoreTool,
	})

	return p.Run(ctx)
}

func connectWithAuth(ctx context.Context, cfg *transport.Config, strategy transport.Strategy, authProvider *auth.Provider, cli *CLI) (transport.Transport, error) {
	// Try to initialize auth (loads existing tokens or prepares for auth)
	if err := authProvider.Initialize(ctx); err != nil {
		slog.Debug("auth initialization", "error", err)
	}

	// Track which transport type we should use (may change after fallback)
	useSSE := strategy == transport.StrategySSEOnly || strategy == transport.StrategySSEFirst

	// Create transport based on strategy
	var t transport.Transport
	if useSSE {
		t = transport.NewSSETransport(cfg)
	} else {
		t = transport.NewHTTPTransport(cfg)
	}

	// Try to connect
	slog.Debug("attempting connection", "transport", transportName(useSSE))
	err := t.Start(ctx)
	if err == nil {
		return t, nil
	}
	slog.Debug("connection failed", "transport", transportName(useSSE), "error", err)

	// Handle transport fallback
	if (strategy == transport.StrategyHTTPFirst && err == transport.ErrNotFound) ||
		(strategy == transport.StrategySSEFirst && err == transport.ErrMethodNotAllowed) {
		t.Close()

		// Switch transport type
		useSSE = !useSSE
		slog.Info("falling back to alternate transport", "transport", transportName(useSSE))

		if useSSE {
			t = transport.NewSSETransport(cfg)
		} else {
			t = transport.NewHTTPTransport(cfg)
		}

		err = t.Start(ctx)
		if err == nil {
			return t, nil
		}
	}

	// Handle authentication
	if err == transport.ErrUnauthorized {
		slog.Info("authentication required")

		// Start callback server
		callbackServer, err := auth.NewCallbackServer(cli.Port)
		if err != nil {
			return nil, fmt.Errorf("failed to start callback server: %w", err)
		}
		defer callbackServer.Close()
		callbackServer.Start()

		actualPort := callbackServer.Port()
		if actualPort != cli.Port {
			slog.Info("using alternate callback port", "port", actualPort, "requested", cli.Port)
		}

		// Get authorization URL
		authURL, err := authProvider.GetAuthorizationURL(cli.Resource)
		if err != nil {
			return nil, fmt.Errorf("failed to get authorization URL: %w", err)
		}

		slog.Info("opening browser for authorization", "url", authURL)

		if err := browser.OpenURL(authURL); err != nil {
			slog.Warn("failed to open browser", "error", err)
		}

		// Wait for callback
		code, err := callbackServer.WaitForCode(ctx, time.Duration(cli.AuthTimeout)*time.Second)
		if err != nil {
			return nil, fmt.Errorf("failed to receive authorization code: %w", err)
		}

		// Exchange code for tokens
		if err := authProvider.ExchangeCode(ctx, code); err != nil {
			return nil, fmt.Errorf("failed to exchange code: %w", err)
		}

		slog.Info("authorization successful")

		// Retry connection with the same transport type that needed auth
		t.Close()
		slog.Debug("retrying connection after auth", "transport", transportName(useSSE))
		if useSSE {
			t = transport.NewSSETransport(cfg)
		} else {
			t = transport.NewHTTPTransport(cfg)
		}

		retryErr := t.Start(ctx)
		if retryErr == nil {
			return t, nil
		}
		slog.Debug("retry failed", "error", retryErr)

		// Handle transport fallback after auth (e.g., HTTP returned 401, then 404 after auth)
		if (strategy == transport.StrategyHTTPFirst && retryErr == transport.ErrNotFound) ||
			(strategy == transport.StrategySSEFirst && retryErr == transport.ErrMethodNotAllowed) {
			t.Close()
			useSSE = !useSSE
			slog.Info("falling back to alternate transport after auth", "transport", transportName(useSSE))

			if useSSE {
				t = transport.NewSSETransport(cfg)
			} else {
				t = transport.NewHTTPTransport(cfg)
			}

			if err := t.Start(ctx); err != nil {
				return nil, fmt.Errorf("failed to connect after auth fallback: %w", err)
			}
			return t, nil
		}

		return nil, fmt.Errorf("failed to connect after auth: %w", retryErr)
	}

	return nil, err
}

func transportName(useSSE bool) string {
	if useSSE {
		return "SSE"
	}
	return "HTTP"
}

func loadJSONOrFile(input string) ([]byte, error) {
	if strings.HasPrefix(input, "@") {
		return os.ReadFile(strings.TrimPrefix(input, "@"))
	}
	return []byte(input), nil
}
