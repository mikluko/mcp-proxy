package auth

import (
	"testing"
)

func TestSaveLoadDeleteClientInfo(t *testing.T) {
	serverHash := "testclient_funcs"

	// Clean up at start and end
	defer DeleteClientInfo(serverHash)
	DeleteClientInfo(serverHash)

	info := &ClientInfo{
		ClientID:                "my-client-id",
		ClientSecret:            "my-client-secret",
		ClientIDIssuedAt:        1234567890,
		RedirectURIs:            []string{"http://localhost:9999/callback"},
		TokenEndpointAuthMethod: "client_secret_post",
		GrantTypes:              []string{"authorization_code", "refresh_token"},
		ResponseTypes:           []string{"code"},
		ClientName:              "Test App",
		Scope:                   "openid profile",
	}

	// Save
	err := SaveClientInfo(serverHash, info)
	if err != nil {
		t.Fatalf("SaveClientInfo() error = %v", err)
	}

	// Load
	loaded, err := LoadClientInfo(serverHash)
	if err != nil {
		t.Fatalf("LoadClientInfo() error = %v", err)
	}

	if loaded.ClientID != info.ClientID {
		t.Errorf("ClientID = %q, want %q", loaded.ClientID, info.ClientID)
	}
	if loaded.ClientSecret != info.ClientSecret {
		t.Errorf("ClientSecret = %q, want %q", loaded.ClientSecret, info.ClientSecret)
	}
	if loaded.TokenEndpointAuthMethod != info.TokenEndpointAuthMethod {
		t.Errorf("TokenEndpointAuthMethod = %q, want %q", loaded.TokenEndpointAuthMethod, info.TokenEndpointAuthMethod)
	}
	if len(loaded.RedirectURIs) != len(info.RedirectURIs) {
		t.Errorf("RedirectURIs length = %d, want %d", len(loaded.RedirectURIs), len(info.RedirectURIs))
	}
	if len(loaded.GrantTypes) != len(info.GrantTypes) {
		t.Errorf("GrantTypes length = %d, want %d", len(loaded.GrantTypes), len(info.GrantTypes))
	}

	// Delete
	err = DeleteClientInfo(serverHash)
	if err != nil {
		t.Fatalf("DeleteClientInfo() error = %v", err)
	}

	// Verify deleted
	_, err = LoadClientInfo(serverHash)
	if err == nil {
		t.Error("LoadClientInfo() should fail after delete")
	}
}

func TestLoadClientInfo_NotFound(t *testing.T) {
	_, err := LoadClientInfo("nonexistent_hash_12345")
	if err == nil {
		t.Error("LoadClientInfo() should fail for non-existent file")
	}
}

func TestClientMetadata_Fields(t *testing.T) {
	// Verify ClientMetadata struct can hold expected fields
	metadata := ClientMetadata{
		RedirectURIs:            []string{"http://localhost:8080/callback"},
		TokenEndpointAuthMethod: "none",
		GrantTypes:              []string{"authorization_code"},
		ResponseTypes:           []string{"code"},
		ClientName:              "MCP Remote",
		ClientURI:               "https://github.com/mikluko/mcp-proxy",
		Scope:                   "openid",
		SoftwareID:              "mcp-proxy",
		SoftwareVersion:         "1.0.0",
	}

	if metadata.ClientName != "MCP Remote" {
		t.Errorf("ClientName = %q, want %q", metadata.ClientName, "MCP Remote")
	}
	if metadata.SoftwareID != "mcp-proxy" {
		t.Errorf("SoftwareID = %q, want %q", metadata.SoftwareID, "mcp-proxy")
	}
}