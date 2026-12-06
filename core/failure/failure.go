// Package failure owns failure classification and the client-facing error
// shape. It is pure: providers classify with typed errors, and the transport
// asks this package what may cross the client boundary.
package failure

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Kind is a machine-readable failure class. Providers choose the class; the
// core never infers provider-specific meaning from a message.
type Kind string

const (
	KindUnknown   Kind = "unknown"
	KindProvider  Kind = "provider_failed"
	KindEmpty     Kind = "empty_response"
	KindMalformed Kind = "malformed_response"
	KindTimeout   Kind = "timeout"
	KindAuth      Kind = "auth_error"
	KindBusy      Kind = "concurrency_limit"
)

// Error attaches a failure class and an operation to an underlying error. The
// underlying detail stays server-side; only Reason crosses to a client.
type Error struct {
	Kind   Kind
	Op     string
	Reason string
	Err    error
}

// New classifies err under op.
func New(kind Kind, op string, err error) *Error {
	return &Error{Kind: kind, Op: op, Err: err}
}

// WithReason attaches a client-visible reason token.
func (e *Error) WithReason(reason string) *Error {
	e.Reason = reason
	return e
}

func (e *Error) Error() string {
	parts := make([]string, 0, 3)
	if e.Op != "" {
		parts = append(parts, e.Op)
	}
	if e.Reason != "" {
		parts = append(parts, e.Reason)
	}
	if e.Err != nil {
		parts = append(parts, e.Err.Error())
	}
	return strings.Join(parts, ": ")
}

func (e *Error) Unwrap() error { return e.Err }

// ReasonError carries a provider-owned reason token. It predates Error and is
// kept for the hook protocol, where only the reason line may cross the boundary.
type ReasonError struct {
	Reason string
	Err    error
}

func (e *ReasonError) Error() string {
	if e.Err == nil {
		return e.Reason
	}
	return e.Reason + ": " + e.Err.Error()
}

func (e *ReasonError) Unwrap() error { return e.Err }

// Classify returns the class carried by err. Caller context cancellation is a
// timeout for the caller's purposes; anything unclassified is a provider error
// unless it is nil.
func Classify(err error) Kind {
	if err == nil {
		return KindUnknown
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return KindTimeout
	}
	var classified *Error
	if errors.As(err, &classified) {
		return classified.Kind
	}
	var reason *ReasonError
	if errors.As(err, &reason) {
		return KindProvider
	}
	return KindProvider
}

// Reason returns the client-visible reason token carried by err, if any.
func Reason(err error) string {
	var classified *Error
	if errors.As(err, &classified) && classified.Reason != "" {
		return classified.Reason
	}
	var reason *ReasonError
	if errors.As(err, &reason) {
		return reason.Reason
	}
	return ""
}

// ClientResponse is the complete response the transport may write. It never
// contains the wrapped error detail.
type ClientResponse struct {
	Status      int
	ContentType string
	Body        []byte
}

const statusBadGateway = 502

// ClientResponseFor builds the client-facing response for a provider failure.
// A reason token produces the structured JSON body; everything else keeps the
// opaque legacy body. Neither path includes the underlying error.
func ClientResponseFor(route, fallback string, err error) ClientResponse {
	reason := Reason(err)
	if reason == "" {
		return ClientResponse{
			Status:      statusBadGateway,
			ContentType: "text/plain; charset=utf-8",
			Body:        []byte(fallback + "\n"),
		}
	}
	body, marshalErr := json.Marshal(map[string]string{
		"error":  "credential_unavailable",
		"route":  route,
		"reason": reason,
	})
	if marshalErr != nil {
		return ClientResponse{
			Status:      statusBadGateway,
			ContentType: "text/plain; charset=utf-8",
			Body:        []byte(fallback + "\n"),
		}
	}
	return ClientResponse{
		Status:      statusBadGateway,
		ContentType: "application/json",
		Body:        append(body, '\n'),
	}
}

// SafeSummary is a log-safe description: the class and operation, never the
// underlying detail. It exists so callers do not accidentally log a payload.
func SafeSummary(err error) string {
	if err == nil {
		return "none"
	}
	var classified *Error
	if errors.As(err, &classified) {
		if classified.Op == "" {
			return string(classified.Kind)
		}
		return fmt.Sprintf("%s (%s)", classified.Kind, classified.Op)
	}
	return "provider_failed"
}
