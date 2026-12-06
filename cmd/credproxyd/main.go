package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/takezoh/credproxy/cmd/credproxyd/admin"
	"github.com/takezoh/credproxy/cmd/credproxyd/config"
	"github.com/takezoh/credproxy/cmd/credproxyd/providers/script"
	"github.com/takezoh/credproxy/credproxy"
	"github.com/takezoh/credproxy/providers/onepassword"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "credproxyd:", err)
		os.Exit(1)
	}
}

func run() error {
	cfgPath := flag.String("config", "", "path to config.toml (required)")
	logFile := flag.String("log-file", "", "append JSON logs to this file instead of stderr")
	flag.Parse()

	if *cfgPath == "" {
		flag.Usage()
		return fmt.Errorf("--config is required")
	}
	if *logFile == "" {
		return serve(*cfgPath)
	}
	out, err := openLogFile(*logFile)
	if err != nil {
		return fmt.Errorf("log file: %w", err)
	}
	logOutput = out
	// Record failures before the configured level is known, and the final
	// error: without a console they would otherwise be lost.
	initLogger("")
	if err := serve(*cfgPath); err != nil {
		slog.Error("credproxyd failed", "error", err)
		return err
	}
	return nil
}

func serve(cfgPath string) error {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}

	initLogger(cfg.LogLevel)
	slog.Info("credproxyd starting", "config", cfgPath)

	var rawTokens []config.Token
	if cfg.AuthTokensFile != "" {
		rawTokens, err = config.LoadTokens(cfg.AuthTokensFile)
		if err != nil {
			return err
		}
	}
	tokens := make([]credproxy.TokenAuth, len(rawTokens))
	ids := make([]string, len(rawTokens))
	for i, t := range rawTokens {
		id := t.ID
		if id == "" {
			id = fmt.Sprintf("token-%d", i)
		}
		tokens[i] = credproxy.TokenAuth{Token: t.Value, ID: id}
		ids[i] = id
	}
	if err := config.ValidateClientIDs(cfg.Routes, ids); err != nil {
		return err
	}

	stores := newStoreRef()
	routes := buildRoutes(cfg.Routes, stores, time.Duration(cfg.ResolveTimeoutSec)*time.Second)

	// New binds the listeners. The SDK is initialized afterwards, so a restart
	// never refuses a client's connection: a request that arrives during
	// initialization waits in storeRef instead of failing.
	srv, err := credproxy.New(credproxy.ServerConfig{
		ListenTCP:            cfg.ListenTCP,
		ListenUnix:           cfg.ListenUnix,
		ListenPipe:           cfg.ListenPipe,
		RequirePeerSID:       cfg.RequirePeerSID,
		AuthTokens:           tokens,
		AllowUnauthenticated: cfg.ListenTCP == "" && len(tokens) == 0,
		Routes:               routes,
	})
	if err != nil {
		return err
	}

	store, err := openStore(cfg)
	stores.publish(store, err)
	if err != nil {
		return err
	}

	if store != nil {
		if every := refreshInterval(cfg.Credentials); every > 0 {
			srv.RegisterPeriodic(credproxy.PeriodicJob{
				Name:  "credential-refresh",
				Every: every,
				Run: func(ctx context.Context) error {
					refreshAll(ctx, store, cfg.Credentials)
					return nil
				},
			})
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var adminDone <-chan error
	adminFailure := make(chan error, 1)
	if store != nil {
		socket, err := admin.DefaultSocketPath()
		if err != nil {
			return err
		}
		adminDone, err = admin.Start(ctx, socket, adminRefresher{store})
		if err != nil {
			return fmt.Errorf("admin socket: %w", err)
		}
		go func() {
			if err := <-adminDone; err != nil {
				slog.Error("admin socket stopped", "error", err)
				adminFailure <- err
				stop()
			}
		}()
	}

	if err := srv.Run(ctx); err != nil {
		return fmt.Errorf("server: %w", err)
	}
	select {
	case err := <-adminFailure:
		return fmt.Errorf("admin socket: %w", err)
	default:
	}
	slog.Info("credproxyd stopped")
	return nil
}

func buildRoutes(cfgRoutes []config.Route, stores *storeRef, ceiling time.Duration) []credproxy.Route {
	routes := make([]credproxy.Route, 0, len(cfgRoutes))
	for _, r := range cfgRoutes {
		// The daemon-wide budget is a ceiling for every provider, including
		// script hooks, so one route cannot outwait the caller on its own.
		timeout := time.Duration(r.HookTimeoutSec) * time.Second
		if ceiling > 0 && (timeout == 0 || timeout > ceiling) {
			timeout = ceiling
		}
		var provider credproxy.Provider = script.New(
			trimPrefix(r.Path),
			r.CredentialCommand,
			r.RefreshCommand,
			timeout,
		)
		if r.Delivery != "" {
			provider = &onePasswordRoute{stores: stores, credential: r.Credential, delivery: r.Delivery, header: r.Header, prefix: r.Prefix, env: r.Env}
		}
		routes = append(routes, credproxy.Route{
			Path:             r.Path,
			Upstream:         r.Upstream,
			Provider:         provider,
			RefreshOnStatus:  r.RefreshOnStatus,
			StripInboundAuth: r.StripInboundAuth,
			AllowedClientIDs: r.AllowedClientIDs,
		})
	}
	return routes
}

// refreshInterval keeps the request path off the provider: values are refreshed
// well before their TTL ends, so a steady-state request normally reads the
// cache only. The shortest TTL wins, clamped so that a misconfiguration cannot
// turn into a request storm.
func refreshInterval(credentials []config.Credential) time.Duration {
	shortest := time.Duration(0)
	for _, item := range credentials {
		if item.TTLSec <= 0 {
			continue
		}
		ttl := time.Duration(item.TTLSec) * time.Second
		if shortest == 0 || ttl < shortest {
			shortest = ttl
		}
	}
	if shortest == 0 {
		return 0
	}
	every := shortest / 2
	if every < time.Minute {
		every = time.Minute
	}
	if every > 30*time.Minute {
		every = 30 * time.Minute
	}
	return every
}

// refreshAll replaces each credential on its own lock. A failure is logged and
// leaves the previous value in place; the next request still reads the cache
// until the TTL ends.
func refreshAll(ctx context.Context, store *onepassword.Provider, credentials []config.Credential) {
	// One credential's slow provider must not delay the others' refresh. The
	// resolver's limiter still bounds how many run at once.
	var wg sync.WaitGroup
	for _, item := range credentials {
		wg.Add(1)
		go func(item config.Credential) {
			defer wg.Done()
			if _, err := store.Refresh(ctx, item.Name); err != nil {
				slog.Warn("credential refresh failed", "credential", item.Name, "error", err)
			}
		}(item)
	}
	wg.Wait()
}

// openStore is the store initializer. It is a variable so a test can hold it
// open and observe that the listeners are already bound while it runs.
var openStore = initializeStore

// initializeStore resolves the credential store after the listeners are bound.
// A caller publishes the result through storeRef, so a failure reaches the
// requests that are already waiting as a typed error rather than a panic.
func initializeStore(cfg *config.Config) (*onepassword.Provider, error) {
	if len(cfg.Credentials) == 0 {
		return nil, nil
	}
	resolver, err := onepassword.NewSDK(context.Background(), cfg.OnePasswordTokenFile)
	if err != nil {
		return nil, err
	}
	// A single resolution is bounded here, not by each caller, so every route
	// obeys the same daemon-wide budget.
	bounded := timeoutResolver{next: resolver, timeout: time.Duration(cfg.ResolveTimeoutSec) * time.Second}
	specs := make([]onepassword.Credential, 0, len(cfg.Credentials))
	for _, item := range cfg.Credentials {
		specs = append(specs, onepassword.Credential{Name: item.Name, Ref: item.SecretRef, Preload: item.Preload, TTL: time.Duration(item.TTLSec) * time.Second})
	}
	limited := newLimitedResolver(bounded, cfg.MaxConcurrentResolutions)
	store, err := onepassword.New(limited, specs)
	if err != nil {
		return nil, err
	}
	store.SetMaxStale(time.Duration(cfg.MaxStaleSec) * time.Second)
	if err := store.Preload(context.Background()); err != nil {
		return nil, err
	}
	return store, nil
}

// limitedResolver bounds how many provider resolutions run at once across every
// credential, so a burst of expiries cannot stampede the provider. Waiting for a
// slot is bounded by the caller's context and does not eat the resolve budget.
type limitedResolver struct {
	next  onepassword.Resolver
	slots chan struct{}
}

func newLimitedResolver(next onepassword.Resolver, limit int) onepassword.Resolver {
	if limit <= 0 {
		return next
	}
	return &limitedResolver{next: next, slots: make(chan struct{}, limit)}
}

func (r *limitedResolver) Resolve(ctx context.Context, ref string) (string, error) {
	select {
	case r.slots <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { <-r.slots }()
	return r.next.Resolve(ctx, ref)
}

// timeoutResolver bounds every provider resolution with the daemon-wide budget.
type timeoutResolver struct {
	next    onepassword.Resolver
	timeout time.Duration
}

func (r timeoutResolver) Resolve(ctx context.Context, ref string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	return r.next.Resolve(ctx, ref)
}

func trimPrefix(path string) string {
	if len(path) > 0 && path[0] == '/' {
		return path[1:]
	}
	return path
}
