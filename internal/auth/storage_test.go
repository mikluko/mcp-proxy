package auth

import (
	"testing"
	"time"
)

func TestFileStorage_Tokens(t *testing.T) {
	storage := NewFileStorage()
	serverHash := "teststorage_tokens"

	// Clean up at start and end
	defer storage.DeleteTokens(serverHash)
	storage.DeleteTokens(serverHash)

	tokens := &Tokens{
		AccessToken:  "access-token-123",
		RefreshToken: "refresh-token-456",
		TokenType:    "Bearer",
		ExpiresAt:    time.Now().Add(time.Hour),
	}

	// Save
	err := storage.SaveTokens(serverHash, tokens)
	if err != nil {
		t.Fatalf("SaveTokens() error = %v", err)
	}

	// Load
	loaded, err := storage.LoadTokens(serverHash)
	if err != nil {
		t.Fatalf("LoadTokens() error = %v", err)
	}

	if loaded.AccessToken != tokens.AccessToken {
		t.Errorf("AccessToken = %q, want %q", loaded.AccessToken, tokens.AccessToken)
	}
	if loaded.RefreshToken != tokens.RefreshToken {
		t.Errorf("RefreshToken = %q, want %q", loaded.RefreshToken, tokens.RefreshToken)
	}

	// Delete
	err = storage.DeleteTokens(serverHash)
	if err != nil {
		t.Fatalf("DeleteTokens() error = %v", err)
	}

	// Verify deleted
	_, err = storage.LoadTokens(serverHash)
	if err == nil {
		t.Error("LoadTokens() should fail after delete")
	}
}

func TestFileStorage_ClientInfo(t *testing.T) {
	storage := NewFileStorage()
	serverHash := "teststorage_client"

	// Clean up at start and end
	defer storage.DeleteClientInfo(serverHash)
	storage.DeleteClientInfo(serverHash)

	info := &ClientInfo{
		ClientID:     "client-id-123",
		ClientSecret: "client-secret-456",
		RedirectURIs: []string{"http://localhost:8080/callback"},
		ClientName:   "test-client",
	}

	// Save
	err := storage.SaveClientInfo(serverHash, info)
	if err != nil {
		t.Fatalf("SaveClientInfo() error = %v", err)
	}

	// Load
	loaded, err := storage.LoadClientInfo(serverHash)
	if err != nil {
		t.Fatalf("LoadClientInfo() error = %v", err)
	}

	if loaded.ClientID != info.ClientID {
		t.Errorf("ClientID = %q, want %q", loaded.ClientID, info.ClientID)
	}
	if loaded.ClientSecret != info.ClientSecret {
		t.Errorf("ClientSecret = %q, want %q", loaded.ClientSecret, info.ClientSecret)
	}
	if loaded.ClientName != info.ClientName {
		t.Errorf("ClientName = %q, want %q", loaded.ClientName, info.ClientName)
	}

	// Delete
	err = storage.DeleteClientInfo(serverHash)
	if err != nil {
		t.Fatalf("DeleteClientInfo() error = %v", err)
	}

	// Verify deleted
	_, err = storage.LoadClientInfo(serverHash)
	if err == nil {
		t.Error("LoadClientInfo() should fail after delete")
	}
}