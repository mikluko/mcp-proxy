// Package config handles configuration and cache directory management.
package config

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const appName = "mcp-proxy"

// Dir returns the application cache directory.
// Uses os.UserCacheDir() for platform-appropriate paths:
//   - Linux: ~/.cache/mcp-proxy/
//   - macOS: ~/Library/Caches/mcp-proxy/
//   - Windows: %LocalAppData%\mcp-proxy\
func Dir() (string, error) {
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("failed to get user cache dir: %w", err)
	}
	return filepath.Join(cacheDir, appName), nil
}

// EnsureDir creates the config directory if it doesn't exist.
func EnsureDir() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		slog.Error("config: failed to create directory", "path", dir, "error", err)
		return "", fmt.Errorf("failed to create config dir: %w", err)
	}
	slog.Debug("config: ensured directory exists", "path", dir)
	return dir, nil
}

// ServerHash generates a unique hash for a server configuration.
// Includes server URL, resource, and headers to isolate OAuth sessions.
func ServerHash(serverURL string, resource string, headers map[string]string) string {
	parts := []string{serverURL}
	if resource != "" {
		parts = append(parts, resource)
	}
	if len(headers) > 0 {
		keys := make([]string, 0, len(headers))
		for k := range headers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		data, _ := json.Marshal(headers)
		parts = append(parts, string(data))
	}
	hash := md5.Sum([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(hash[:])
}

// FilePath returns the full path for a config file.
func FilePath(serverHash, filename string) (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, fmt.Sprintf("%s_%s", serverHash, filename)), nil
}

// ReadJSON reads and unmarshals a JSON config file.
func ReadJSON(serverHash, filename string, v any) error {
	path, err := FilePath(serverHash, filename)
	if err != nil {
		return err
	}
	slog.Debug("config: reading JSON file", "path", path)
	data, err := os.ReadFile(path)
	if err != nil {
		slog.Debug("config: failed to read file", "path", path, "error", err)
		return err
	}
	return json.Unmarshal(data, v)
}

// WriteJSON marshals and writes a JSON config file.
func WriteJSON(serverHash, filename string, v any) error {
	dir, err := EnsureDir()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		slog.Error("config: failed to marshal JSON", "error", err)
		return err
	}
	path := filepath.Join(dir, fmt.Sprintf("%s_%s", serverHash, filename))
	slog.Debug("config: writing JSON file", "path", path)
	return os.WriteFile(path, data, 0600)
}

// DeleteFile removes a config file.
func DeleteFile(serverHash, filename string) error {
	path, err := FilePath(serverHash, filename)
	if err != nil {
		return err
	}
	slog.Debug("config: deleting file", "path", path)
	return os.Remove(path)
}
