package auth

// Storage defines the interface for persisting auth data.
type Storage interface {
	// SaveTokens persists tokens.
	SaveTokens(serverHash string, tokens *Tokens) error
	// LoadTokens loads tokens.
	LoadTokens(serverHash string) (*Tokens, error)
	// DeleteTokens removes tokens.
	DeleteTokens(serverHash string) error

	// SaveClientInfo persists client info.
	SaveClientInfo(serverHash string, info *ClientInfo) error
	// LoadClientInfo loads client info.
	LoadClientInfo(serverHash string) (*ClientInfo, error)
	// DeleteClientInfo removes client info.
	DeleteClientInfo(serverHash string) error
}

// FileStorage implements Storage using the config package.
type FileStorage struct{}

// NewFileStorage creates a new file-based storage.
func NewFileStorage() *FileStorage {
	return &FileStorage{}
}

// SaveTokens persists tokens to storage.
func (s *FileStorage) SaveTokens(serverHash string, tokens *Tokens) error {
	return SaveTokens(serverHash, tokens)
}

// LoadTokens loads tokens from storage.
func (s *FileStorage) LoadTokens(serverHash string) (*Tokens, error) {
	return LoadTokens(serverHash)
}

// DeleteTokens removes tokens from storage.
func (s *FileStorage) DeleteTokens(serverHash string) error {
	return DeleteTokens(serverHash)
}

// SaveClientInfo persists client info to storage.
func (s *FileStorage) SaveClientInfo(serverHash string, info *ClientInfo) error {
	return SaveClientInfo(serverHash, info)
}

// LoadClientInfo loads client info from storage.
func (s *FileStorage) LoadClientInfo(serverHash string) (*ClientInfo, error) {
	return LoadClientInfo(serverHash)
}

// DeleteClientInfo removes client info from storage.
func (s *FileStorage) DeleteClientInfo(serverHash string) error {
	return DeleteClientInfo(serverHash)
}