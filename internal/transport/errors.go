package transport

import "errors"

// Transport errors.
var (
	ErrUnauthorized     = errors.New("unauthorized")
	ErrNotFound         = errors.New("not found (404)")
	ErrMethodNotAllowed = errors.New("method not allowed (405)")
	ErrClosed           = errors.New("transport closed")
)
