// Package logging provides structured logging setup for the application.
package logging

import (
	"log/slog"
	"os"

	"github.com/mikluko/slogging/pretty"
	"golang.org/x/term"
)

// Setup initializes the global logger with the specified level.
// Logs to stderr. Uses colored output only for TTY stderr.
func Setup(level slog.Level) {
	usePretty := term.IsTerminal(int(os.Stderr.Fd()))

	var handler slog.Handler
	if usePretty {
		handler = pretty.NewHandler(
			pretty.WithWriter(os.Stderr),
			pretty.WithLevel(level),
			pretty.WithColor(true),
		)
	} else {
		handler = slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
			Level: level,
		})
	}
	slog.SetDefault(slog.New(handler))
}
