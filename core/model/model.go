// Package model holds the provider-agnostic types shared by the pure core,
// the ports, and the adapters. It has no I/O and no knowledge of any backend.
package model

import (
	"context"
	"time"
)

// Provider supplies credentials for one route.
// It must be safe for concurrent use.
type Provider interface {
	Get(ctx context.Context, req Request) (*Injection, error)
	Refresh(ctx context.Context, req Request) (*Injection, error)
}

// Request describes the inbound HTTP request being proxied.
type Request struct {
	Method   string
	Path     string
	Host     string
	Metadata map[string]string
}

// Injection describes what the proxy should inject before forwarding.
type Injection struct {
	Headers       map[string]string
	AppendHeaders map[string]string
	Query         map[string]string
	BodyReplace   []byte
	ExpiresAt     time.Time
}

// Route maps a path prefix to a provider and upstream.
type Route struct {
	Path             string
	Upstream         string
	Provider         Provider
	RefreshOnStatus  []int
	StripInboundAuth bool
	AllowedClientIDs []string
}

// TokenAuth pairs a bearer token with a caller-assigned identifier.
type TokenAuth struct {
	Token string
	ID    string
}

// Store is a simple key/value byte store used by providers.
type Store interface {
	Load(ctx context.Context, key string) ([]byte, error)
	Save(ctx context.Context, key string, data []byte) error
}

// PeriodicJob is a background task that runs on a fixed interval.
type PeriodicJob struct {
	Name  string
	Every time.Duration
	Run   func(ctx context.Context) error
}
