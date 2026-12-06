package credproxy

import (
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/takezoh/credproxy/core/model"
	"github.com/takezoh/credproxy/port"
)

// Provider supplies credentials for one route.
// It must be safe for concurrent use.
type Provider = model.Provider

// Request describes the inbound HTTP request being proxied.
type Request = model.Request

// Injection describes what the proxy should inject before forwarding.
type Injection = model.Injection

// Store is a simple key/value byte store used by Providers.
type Store = model.Store

// Route maps a path prefix to a provider and upstream.
type Route = model.Route

// TokenAuth pairs a bearer token with a caller-assigned identifier.
type TokenAuth = model.TokenAuth

// PeriodicJob is a background task that runs on a fixed interval.
type PeriodicJob = model.PeriodicJob

// ServerConfig configures the proxy server.
type ServerConfig struct {
	// ListenTCP is the TCP address to listen on, e.g. "127.0.0.1:9787".
	// Use "127.0.0.1:0" for an ephemeral port; call Server.Addr() after New() to get the actual address.
	// Empty means no TCP listener.
	ListenTCP string
	// ListenUnix is the Unix socket path. Empty means no Unix listener.
	ListenUnix string
	// ListenPipe is the Windows named pipe path. Empty means no pipe listener.
	ListenPipe string
	// UnixMode is the file mode applied to the Unix socket. Defaults to 0600.
	UnixMode os.FileMode
	// AuthTokens is the set of valid bearer tokens.
	// If non-empty, every route request must carry a matching Authorization: Bearer header.
	// If empty, AllowUnauthenticated must be true; otherwise New() returns an error.
	AuthTokens []TokenAuth
	// AllowUnauthenticated disables bearer authentication entirely when true.
	// Should only be set for Unix-socket-only servers protected by OS file permissions.
	AllowUnauthenticated bool
	// RequireSamePeerUID rejects any connection whose peer process does not run
	// as the same UID as the server. It applies to Unix-socket connections;
	// New() returns an error if a TCP listener is configured (peer UID cannot be
	// enforced over TCP) or if the platform cannot read peer credentials.
	RequireSamePeerUID bool
	// RequirePeerSID restricts Windows named-pipe clients to this SID. Empty
	// selects the server process SID. It is unsupported on other transports.
	RequirePeerSID string
	// Routes defines the proxy routes.
	Routes []Route
	// ShutdownTimeout is the maximum time to wait for in-flight requests when the context is
	// cancelled. Defaults to 15 seconds.
	ShutdownTimeout time.Duration
	// Logger, if nil, uses the default slog logger.
	Logger *slog.Logger
	// Listeners opens the host transports. Nil uses the system adapter.
	Listeners port.Listeners
	// Transport carries upstream requests. Nil uses the host HTTP transport.
	Transport http.RoundTripper
	// Clock supplies time. Nil uses the system clock.
	Clock port.Clock
}
