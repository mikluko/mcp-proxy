package auth

import (
	"github.com/mikluko/mcp-proxy/internal/config"
)

// ClientInfo holds OAuth client registration information.
type ClientInfo struct {
	ClientID                string   `json:"client_id"`
	ClientSecret            string   `json:"client_secret,omitempty"`
	ClientIDIssuedAt        int64    `json:"client_id_issued_at,omitempty"`
	ClientSecretExpiresAt   int64    `json:"client_secret_expires_at,omitempty"`
	RedirectURIs            []string `json:"redirect_uris"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method,omitempty"`
	GrantTypes              []string `json:"grant_types,omitempty"`
	ResponseTypes           []string `json:"response_types,omitempty"`
	ClientName              string   `json:"client_name,omitempty"`
	ClientURI               string   `json:"client_uri,omitempty"`
	Scope                   string   `json:"scope,omitempty"`
}

// ClientMetadata holds OAuth client metadata for registration.
type ClientMetadata struct {
	RedirectURIs            []string `json:"redirect_uris"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method,omitempty"`
	GrantTypes              []string `json:"grant_types,omitempty"`
	ResponseTypes           []string `json:"response_types,omitempty"`
	ClientName              string   `json:"client_name,omitempty"`
	ClientURI               string   `json:"client_uri,omitempty"`
	Scope                   string   `json:"scope,omitempty"`
	SoftwareID              string   `json:"software_id,omitempty"`
	SoftwareVersion         string   `json:"software_version,omitempty"`
}

// SaveClientInfo persists client info to the config directory.
func SaveClientInfo(serverHash string, info *ClientInfo) error {
	return config.WriteJSON(serverHash, "client_info.json", info)
}

// LoadClientInfo loads client info from the config directory.
func LoadClientInfo(serverHash string) (*ClientInfo, error) {
	var info ClientInfo
	if err := config.ReadJSON(serverHash, "client_info.json", &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// DeleteClientInfo removes stored client info.
func DeleteClientInfo(serverHash string) error {
	return config.DeleteFile(serverHash, "client_info.json")
}
