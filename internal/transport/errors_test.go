package transport

import (
	"errors"
	"testing"
)

func TestErrors(t *testing.T) {
	// Verify errors are distinct
	errs := []error{
		ErrUnauthorized,
		ErrNotFound,
		ErrMethodNotAllowed,
		ErrClosed,
	}

	for i, err1 := range errs {
		for j, err2 := range errs {
			if i != j && errors.Is(err1, err2) {
				t.Errorf("Errors should be distinct: %v and %v", err1, err2)
			}
		}
	}

	// Verify error messages are meaningful
	if ErrUnauthorized.Error() != "unauthorized" {
		t.Errorf("ErrUnauthorized message = %q", ErrUnauthorized.Error())
	}
	if ErrNotFound.Error() != "not found (404)" {
		t.Errorf("ErrNotFound message = %q", ErrNotFound.Error())
	}
	if ErrMethodNotAllowed.Error() != "method not allowed (405)" {
		t.Errorf("ErrMethodNotAllowed message = %q", ErrMethodNotAllowed.Error())
	}
	if ErrClosed.Error() != "transport closed" {
		t.Errorf("ErrClosed message = %q", ErrClosed.Error())
	}
}
