package credproxy

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/takezoh/credproxy/adapter/clock"
	"github.com/takezoh/credproxy/adapter/listener"
	"github.com/takezoh/credproxy/adapter/upstream"
	"github.com/takezoh/credproxy/core/route"
	"github.com/takezoh/credproxy/port"
)

const defaultShutdownTimeout = 15 * time.Second
const defaultUnixMode = 0o600

// reservedPaths are endpoints the server itself owns. A configured route may
// not claim one: silently shadowing liveness or discovery would turn a config
// typo into a broken control, so New() rejects the collision instead.
var reservedPaths = map[string]bool{
	"/healthz": true,
	"/_routes": true,
}

// Server is the credential proxy HTTP server.
type Server struct {
	cfg          ServerConfig
	log          *slog.Logger
	tokensMu     sync.RWMutex
	tokens       []tokenEntry
	mux          *http.ServeMux
	routes       *route.Table
	handlers     map[string]http.Handler
	listeners    []net.Listener
	opener       port.Listeners
	transport    http.RoundTripper
	clock        port.Clock
	tcpAddr      string
	periodicJobs []PeriodicJob
}

// New creates and binds a Server. Listeners are opened immediately so that
// Addr() returns the resolved address before Run() is called.
func New(cfg ServerConfig) (*Server, error) {
	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}
	entries := make([]tokenEntry, len(cfg.AuthTokens))
	for i, token := range cfg.AuthTokens {
		entries[i] = tokenEntry{Value: []byte(token.Token), ID: token.ID}
	}
	if err := validatePeerListenerPolicy(cfg); err != nil {
		return nil, err
	}
	if err := validateClientRestrictions(cfg); err != nil {
		return nil, err
	}
	table, err := buildRouteTable(cfg.Routes)
	if err != nil {
		return nil, err
	}
	s := &Server{
		cfg:       cfg,
		log:       log,
		tokens:    entries,
		mux:       http.NewServeMux(),
		routes:    table,
		handlers:  map[string]http.Handler{},
		opener:    listenersOrDefault(cfg.Listeners),
		transport: transportOrDefault(cfg.Transport),
		clock:     clockOrDefault(cfg.Clock),
	}
	if err := s.registerRoutes(); err != nil {
		return nil, err
	}
	if err := s.openListeners(); err != nil {
		return nil, err
	}
	if len(s.listeners) == 0 {
		return nil, fmt.Errorf("credproxy: no listeners configured")
	}
	return s, nil
}

func listenersOrDefault(provided port.Listeners) port.Listeners {
	if provided != nil {
		return provided
	}
	return listener.New()
}

func transportOrDefault(provided http.RoundTripper) http.RoundTripper {
	if provided != nil {
		return provided
	}
	return upstream.New()
}

func clockOrDefault(provided port.Clock) port.Clock {
	if provided != nil {
		return provided
	}
	return clock.System{}
}

func validateClientRestrictions(cfg ServerConfig) error {
	for _, r := range cfg.Routes {
		if len(r.AllowedClientIDs) > 0 && cfg.AllowUnauthenticated {
			return fmt.Errorf("credproxy: route %s: AllowedClientIDs requires bearer authentication (AllowUnauthenticated is set)", r.Path)
		}
	}
	return nil
}

func buildRouteTable(routes []Route) (*route.Table, error) {
	definitions := make([]route.Definition, 0, len(routes))
	for _, r := range routes {
		if reservedPaths[strings.TrimSuffix(r.Path, "/")] {
			return nil, fmt.Errorf("credproxy: route %s: path is reserved by the server", r.Path)
		}
		definitions = append(definitions, route.Definition{
			Path:             r.Path,
			Upstream:         r.Upstream,
			AllowedClientIDs: r.AllowedClientIDs,
		})
	}
	table, err := route.New(definitions)
	if err != nil {
		return nil, fmt.Errorf("credproxy: %w", err)
	}
	return table, nil
}

func validatePeerListenerPolicy(cfg ServerConfig) error {
	if cfg.RequireSamePeerUID {
		if !peerCredSupported {
			return errPeerCredUnsupported
		}
		if cfg.ListenTCP != "" {
			return fmt.Errorf("credproxy: RequireSamePeerUID cannot be enforced on a TCP listener")
		}
	}
	if cfg.RequirePeerSID == "" {
		return nil
	}
	if !peerSIDSupported {
		return fmt.Errorf("credproxy: RequirePeerSID is unsupported on this platform")
	}
	if cfg.ListenPipe == "" || cfg.ListenTCP != "" || cfg.ListenUnix != "" {
		return fmt.Errorf("credproxy: RequirePeerSID requires a named-pipe-only listener")
	}
	return nil
}

// Addr returns the resolved TCP listen address (e.g. "127.0.0.1:PORT").
func (s *Server) Addr() string { return s.tcpAddr }

// AddAuthToken registers a bearer token with the given id.
// Idempotent: an existing entry with the same id is replaced.
// Safe for concurrent use; may be called after New() to register tokens dynamically.
func (s *Server) AddAuthToken(token, id string) {
	entry := tokenEntry{Value: []byte(token), ID: id}
	s.tokensMu.Lock()
	defer s.tokensMu.Unlock()
	for i, existing := range s.tokens {
		if existing.ID == id {
			s.tokens[i] = entry
			return
		}
	}
	s.tokens = append(s.tokens, entry)
}

func (s *Server) tokenCount() int {
	s.tokensMu.RLock()
	defer s.tokensMu.RUnlock()
	return len(s.tokens)
}

// Handler returns the underlying http.Handler (useful for testing without listeners).
func (s *Server) Handler() http.Handler { return s.mux }

// RegisterPeriodic adds a job to be run on a fixed interval. Must be called before Run.
func (s *Server) RegisterPeriodic(job PeriodicJob) {
	s.periodicJobs = append(s.periodicJobs, job)
}

// Run starts serving on the already-opened listeners and blocks until ctx is cancelled.
func (s *Server) Run(ctx context.Context) error {
	server := &http.Server{Handler: s.mux, ConnContext: connContext}
	go s.runScheduler(ctx)
	errCh := make(chan error, len(s.listeners))
	for _, ln := range s.listeners {
		go func(listener net.Listener) {
			if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
				errCh <- err
			}
		}(ln)
	}
	select {
	case <-ctx.Done():
		timeout := s.cfg.ShutdownTimeout
		if timeout <= 0 {
			timeout = defaultShutdownTimeout
		}
		shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		return server.Shutdown(shutdownCtx)
	case err := <-errCh:
		return err
	}
}

type scheduledJob struct {
	job      PeriodicJob
	nextFire time.Time
}

func (s *Server) runScheduler(ctx context.Context) {
	if len(s.periodicJobs) == 0 {
		return
	}
	entries := make([]scheduledJob, len(s.periodicJobs))
	now := s.clock.Now()
	for i, job := range s.periodicJobs {
		entries[i] = scheduledJob{job, now.Add(job.Every)}
	}
	for {
		if !waitUntil(ctx, s.nextFire(entries)) {
			return
		}
		now = s.clock.Now()
		for i := range entries {
			if !entries[i].nextFire.After(now) {
				if err := entries[i].job.Run(ctx); err != nil && ctx.Err() == nil {
					s.log.Warn("credproxy: periodic job failed", "job", entries[i].job.Name, "err", err)
				}
				entries[i].nextFire = s.clock.Now().Add(entries[i].job.Every)
			}
		}
	}
}

func (s *Server) nextFire(entries []scheduledJob) time.Time {
	next := entries[0].nextFire
	for _, entry := range entries[1:] {
		if entry.nextFire.Before(next) {
			next = entry.nextFire
		}
	}
	return next
}

func waitUntil(ctx context.Context, deadline time.Time) bool {
	delay := time.Until(deadline)
	if delay < 0 {
		delay = 0
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (s *Server) registerRoutes() error {
	s.mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	s.mux.Handle("/_routes", s.authMiddleware(http.HandlerFunc(s.handleRouteList)))
	for _, r := range s.cfg.Routes {
		h, err := newRouteHandler(r, s.log, s.transport)
		if err != nil {
			return fmt.Errorf("credproxy: route %s: %w", r.Path, err)
		}
		s.handlers[r.Path] = s.authMiddleware(http.StripPrefix(r.Path, h))
	}
	s.mux.Handle("/", http.HandlerFunc(s.dispatch))
	return nil
}

// dispatch resolves the request through the pure route table, then hands it to
// the already-wrapped route handler. ServeMux is only the HTTP adapter; the
// exact/prefix/priority decision belongs to core/route.
func (s *Server) dispatch(w http.ResponseWriter, r *http.Request) {
	definition, ok := s.routes.Match(r.URL.Path)
	if !ok {
		if target, redirect := s.subtreeRedirect(r.URL.Path); redirect {
			http.Redirect(w, r, target, http.StatusMovedPermanently)
			return
		}
		http.NotFound(w, r)
		return
	}
	s.handlers[definition.Path].ServeHTTP(w, r)
}

func (s *Server) subtreeRedirect(path string) (string, bool) {
	for _, entry := range s.routes.Entries() {
		if strings.HasSuffix(entry.Path, "/") && strings.TrimSuffix(entry.Path, "/") == path {
			return entry.Path, true
		}
	}
	return "", false
}

// handleRouteList answers the reserved /_routes endpoint with the routes this
// caller may fetch a credential body from. Discovery never triggers an
// upstream request and never advertises a route the caller could not use.
func (s *Server) handleRouteList(w http.ResponseWriter, r *http.Request) {
	clientID, _ := r.Context().Value(tokenIDKey{}).(string)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Routes []string `json:"routes"`
	}{Routes: s.routes.NamesFor(clientID)})
}

func (s *Server) openListeners() error {
	if addr := s.cfg.ListenTCP; addr != "" {
		ln, err := s.opener.TCP(addr)
		if err != nil {
			return fmt.Errorf("credproxy: listen tcp %s: %w", addr, err)
		}
		s.tcpAddr = ln.Addr().String()
		s.log.Info("credproxy: listening", "tcp", s.tcpAddr)
		s.listeners = append(s.listeners, ln)
	}
	if path := s.cfg.ListenUnix; path != "" {
		mode := s.cfg.UnixMode
		if mode == 0 {
			mode = defaultUnixMode
		}
		ln, err := s.opener.Unix(path, mode)
		if err != nil {
			return fmt.Errorf("credproxy: %w", err)
		}
		s.log.Info("credproxy: listening", "unix", path, "mode", fmt.Sprintf("%04o", mode))
		s.listeners = append(s.listeners, ln)
	}
	if path := s.cfg.ListenPipe; path != "" {
		ln, err := s.opener.Pipe(path, s.cfg.RequirePeerSID)
		if err != nil {
			return fmt.Errorf("credproxy: %w", err)
		}
		s.log.Info("credproxy: listening", "pipe", path)
		s.listeners = append(s.listeners, ln)
	}
	return nil
}
