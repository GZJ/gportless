package client

import "fmt"

// APIError carries the server's machine-readable error code.
type APIError struct {
	Status int
	Code   string
}

func (e *APIError) Error() string { return fmt.Sprintf("gportless: HTTP %d (%s)", e.Status, e.Code) }
