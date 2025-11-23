package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestServerHash(t *testing.T) {
	tests := []struct {
		name      string
		serverURL string
		resource  string
		headers   map[string]string
	}{
		{
			name:      "simple URL",
			serverURL: "https://example.com/mcp",
			resource:  "",
			headers:   nil,
		},
		{
			name:      "URL with resource",
			serverURL: "https://example.com/mcp",
			resource:  "https://tenant.example.com",
			headers:   nil,
		},
		{
			name:      "URL with headers",
			serverURL: "https://example.com/mcp",
			resource:  "",
			headers:   map[string]string{"Authorization": "Bearer token"},
		},
		{
			name:      "full config",
			serverURL: "https://example.com/mcp",
			resource:  "https://tenant.example.com",
			headers:   map[string]string{"Authorization": "Bearer token", "X-Custom": "value"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hash := ServerHash(tt.serverURL, tt.resource, tt.headers)

			// Hash should be 32 hex characters (MD5)
			if len(hash) != 32 {
				t.Errorf("ServerHash() length = %d, want 32", len(hash))
			}

			// Hash should be deterministic
			hash2 := ServerHash(tt.serverURL, tt.resource, tt.headers)
			if hash != hash2 {
				t.Errorf("ServerHash() not deterministic: %s != %s", hash, hash2)
			}
		})
	}
}

func TestServerHash_Uniqueness(t *testing.T) {
	// Different inputs should produce different hashes
	hash1 := ServerHash("https://example.com/a", "", nil)
	hash2 := ServerHash("https://example.com/b", "", nil)
	if hash1 == hash2 {
		t.Error("Different URLs should produce different hashes")
	}

	// Resource should affect hash
	hash3 := ServerHash("https://example.com", "", nil)
	hash4 := ServerHash("https://example.com", "resource", nil)
	if hash3 == hash4 {
		t.Error("Resource should affect hash")
	}

	// Headers should affect hash
	hash5 := ServerHash("https://example.com", "", nil)
	hash6 := ServerHash("https://example.com", "", map[string]string{"X-Key": "value"})
	if hash5 == hash6 {
		t.Error("Headers should affect hash")
	}
}

func TestServerHash_HeaderOrder(t *testing.T) {
	// Headers in different order should produce same hash (sorted internally)
	headers1 := map[string]string{"A": "1", "B": "2", "C": "3"}
	headers2 := map[string]string{"C": "3", "A": "1", "B": "2"}

	hash1 := ServerHash("https://example.com", "", headers1)
	hash2 := ServerHash("https://example.com", "", headers2)

	if hash1 != hash2 {
		t.Errorf("Header order should not affect hash: %s != %s", hash1, hash2)
	}
}

func TestDir(t *testing.T) {
	dir, err := Dir()
	if err != nil {
		t.Fatalf("Dir() error = %v", err)
	}

	// Should end with app name
	if filepath.Base(dir) != "mcp-proxy" {
		t.Errorf("Dir() = %s, should end with 'mcp-proxy'", dir)
	}

	// Should be absolute path
	if !filepath.IsAbs(dir) {
		t.Errorf("Dir() = %s, should be absolute path", dir)
	}
}

func TestReadWriteJSON(t *testing.T) {
	// Create temp directory for testing
	tmpDir := t.TempDir()

	// Temporarily override cache dir (we'll test with real paths instead)
	// For this test, we'll use the actual implementation which uses os.UserCacheDir()

	type testData struct {
		Name  string `json:"name"`
		Value int    `json:"value"`
	}

	serverHash := "testhash123"
	filename := "test.json"
	data := testData{Name: "test", Value: 42}

	// Write
	err := WriteJSON(serverHash, filename, &data)
	if err != nil {
		t.Fatalf("WriteJSON() error = %v", err)
	}

	// Read back
	var readData testData
	err = ReadJSON(serverHash, filename, &readData)
	if err != nil {
		t.Fatalf("ReadJSON() error = %v", err)
	}

	if readData.Name != data.Name || readData.Value != data.Value {
		t.Errorf("ReadJSON() = %+v, want %+v", readData, data)
	}

	// Clean up
	_ = DeleteFile(serverHash, filename)
	_ = tmpDir // silence unused warning
}

func TestDeleteFile(t *testing.T) {
	serverHash := "deletehash123"
	filename := "todelete.json"

	// Create a file first
	err := WriteJSON(serverHash, filename, map[string]string{"test": "data"})
	if err != nil {
		t.Fatalf("WriteJSON() error = %v", err)
	}

	// Verify it exists
	path, _ := FilePath(serverHash, filename)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Fatal("File should exist before delete")
	}

	// Delete it
	err = DeleteFile(serverHash, filename)
	if err != nil {
		t.Fatalf("DeleteFile() error = %v", err)
	}

	// Verify it's gone
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("File should not exist after delete")
	}
}

func TestFilePath(t *testing.T) {
	serverHash := "abc123"
	filename := "tokens.json"

	path, err := FilePath(serverHash, filename)
	if err != nil {
		t.Fatalf("FilePath() error = %v", err)
	}

	// Should contain serverHash_filename
	expected := serverHash + "_" + filename
	if filepath.Base(path) != expected {
		t.Errorf("FilePath() base = %s, want %s", filepath.Base(path), expected)
	}
}