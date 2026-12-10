package listenbrainz

import (
	"errors"
	"fmt"
	"time"
)

// ErrorKind describes whether an operation should be retried automatically.
type ErrorKind string

const (
	ErrorTransient ErrorKind = "transient"
	ErrorRateLimit ErrorKind = "rate_limit"
	ErrorPermanent ErrorKind = "permanent"
)

// APIError preserves the HTTP retry semantics returned by ListenBrainz.
type APIError struct {
	Operation  string
	StatusCode int
	Kind       ErrorKind
	RetryAfter time.Duration
	Message    string
	Err        error
}

func (e *APIError) Error() string {
	if e == nil {
		return ""
	}
	if e.StatusCode > 0 {
		return fmt.Sprintf("listenbrainz %s failed (HTTP %d): %s", e.Operation, e.StatusCode, e.Message)
	}
	if e.Err != nil {
		return fmt.Sprintf("listenbrainz %s failed: %v", e.Operation, e.Err)
	}
	return fmt.Sprintf("listenbrainz %s failed: %s", e.Operation, e.Message)
}

func (e *APIError) Unwrap() error { return e.Err }

// ClassifyError returns retry metadata without requiring callers to inspect strings.
func ClassifyError(err error) (ErrorKind, time.Duration) {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Kind, apiErr.RetryAfter
	}
	return ErrorTransient, 0
}

func isAuthenticationError(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && (apiErr.StatusCode == 401 || apiErr.StatusCode == 403)
}
