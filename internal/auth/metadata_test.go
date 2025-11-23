package auth

import (
	"testing"
)

func TestServerMetadata_ValidateScopes(t *testing.T) {
	tests := []struct {
		name      string
		supported []string
		requested []string
		want      []string
	}{
		{
			name:      "no supported scopes - return all requested",
			supported: nil,
			requested: []string{"read", "write"},
			want:      []string{"read", "write"},
		},
		{
			name:      "empty supported scopes - return all requested",
			supported: []string{},
			requested: []string{"read", "write"},
			want:      []string{"read", "write"},
		},
		{
			name:      "all requested scopes supported",
			supported: []string{"read", "write", "delete"},
			requested: []string{"read", "write"},
			want:      []string{"read", "write"},
		},
		{
			name:      "some requested scopes not supported",
			supported: []string{"read", "write"},
			requested: []string{"read", "write", "admin"},
			want:      []string{"read", "write"},
		},
		{
			name:      "no requested scopes supported",
			supported: []string{"read", "write"},
			requested: []string{"admin", "superuser"},
			want:      nil,
		},
		{
			name:      "empty requested scopes",
			supported: []string{"read", "write"},
			requested: []string{},
			want:      nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &ServerMetadata{
				ScopesSupported: tt.supported,
			}
			got := m.ValidateScopes(tt.requested)
			if len(got) != len(tt.want) {
				t.Errorf("ValidateScopes() = %v, want %v", got, tt.want)
				return
			}
			for i, v := range got {
				if v != tt.want[i] {
					t.Errorf("ValidateScopes()[%d] = %v, want %v", i, v, tt.want[i])
				}
			}
		})
	}
}

func TestServerMetadata_SupportsPKCE(t *testing.T) {
	tests := []struct {
		name    string
		methods []string
		want    bool
	}{
		{
			name:    "empty methods - assume supported",
			methods: nil,
			want:    true,
		},
		{
			name:    "S256 supported",
			methods: []string{"S256"},
			want:    true,
		},
		{
			name:    "s256 lowercase supported",
			methods: []string{"s256"},
			want:    true,
		},
		{
			name:    "S256 among others",
			methods: []string{"plain", "S256"},
			want:    true,
		},
		{
			name:    "only plain - not supported",
			methods: []string{"plain"},
			want:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &ServerMetadata{
				CodeChallengeMethodsSupported: tt.methods,
			}
			if got := m.SupportsPKCE(); got != tt.want {
				t.Errorf("SupportsPKCE() = %v, want %v", got, tt.want)
			}
		})
	}
}