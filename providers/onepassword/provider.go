package onepassword

import (
	"context"
	"fmt"
	"log/slog"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	_ "unsafe" // for the //go:linkname to the SDK's core release

	sdk "github.com/1password/onepassword-sdk-go"
)

// Credential identifies a 1Password reference and its retention policy.
type Credential struct {
	Name    string
	Ref     string
	Preload bool
	TTL     time.Duration
}

type Resolver interface {
	Resolve(context.Context, string) (string, error)
}

// MinSecretLength is the shortest value a downstream consumer substitutes.
// A shorter value is skipped by the proxy rather than replaced, so passing one
// on would turn a credential failure into a silently wrong request.
const MinSecretLength = 8

type entry struct {
	value   string
	expires time.Time
	valid   bool
}

// Provider gives every credential one owner goroutine. A request for a
// credential is a message to that owner, so the value, its expiry and the next
// resolution are touched by exactly one goroutine. One resolution in flight per
// credential, no lost update, and an all-or-nothing replacement are therefore
// properties of the loop, not of a lock discipline spread across callers.
type Provider struct {
	resolver Resolver
	specs    map[string]Credential
	owners   map[string]*owner

	mu       sync.RWMutex // guards now and maxStale only
	now      func() time.Time
	maxStale time.Duration
}

type requestKind int

const (
	kindGet requestKind = iota
	kindRefresh
	kindProbe
	kindCommit
	kindAbort
)

type result struct {
	value string
	entry entry
	err   error
}

type request struct {
	kind  requestKind
	ctx   context.Context
	entry entry // kindCommit
	reply chan result
}

type owner struct {
	name  string
	spec  Credential
	reqs  chan request
	state entry
	held  *entry // a probed value waiting for commit
}

func New(resolver Resolver, specs []Credential) (*Provider, error) {
	if resolver == nil {
		return nil, fmt.Errorf("1Password resolver is nil")
	}
	p := &Provider{
		resolver: resolver,
		specs:    make(map[string]Credential),
		owners:   make(map[string]*owner),
		now:      time.Now,
	}
	for _, spec := range specs {
		if spec.Name == "" || !strings.HasPrefix(spec.Ref, "op://") || (!spec.Preload && spec.TTL <= 0) {
			return nil, fmt.Errorf("invalid 1Password credential %q", spec.Name)
		}
		if _, exists := p.specs[spec.Name]; exists {
			return nil, fmt.Errorf("duplicate 1Password credential %q", spec.Name)
		}
		p.specs[spec.Name] = spec
	}
	for name, spec := range p.specs {
		o := &owner{name: name, spec: spec, reqs: make(chan request)}
		p.owners[name] = o
		go o.run(p)
	}
	return p, nil
}

// SetMaxStale allows an expired value to be served when a refresh fails, for
// at most d. Zero keeps the strict behavior: a failed refresh is an error.
func (p *Provider) SetMaxStale(d time.Duration) {
	p.mu.Lock()
	p.maxStale = d
	p.mu.Unlock()
}

// SetClock replaces the clock. Tests use it to advance time; owners read it
// through clock(), so the replacement is synchronized.
func (p *Provider) SetClock(now func() time.Time) {
	p.mu.Lock()
	p.now = now
	p.mu.Unlock()
}

func (p *Provider) clock() time.Time {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.now()
}

func (p *Provider) staleWindow() time.Duration {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.maxStale
}

// Preload resolves all pinned credentials before the listener opens.
func (p *Provider) Preload(ctx context.Context) error {
	names := make([]string, 0, len(p.specs))
	for name, spec := range p.specs {
		if spec.Preload {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		if _, err := p.Refresh(ctx, name); err != nil {
			return fmt.Errorf("preload %s: %w", name, err)
		}
	}
	return nil
}

// Get returns the cached value or asks the credential's owner to resolve it.
func (p *Provider) Get(ctx context.Context, name string) (string, error) {
	o, ok := p.owners[name]
	if !ok {
		return "", fmt.Errorf("unknown credential %q", name)
	}
	r, err := o.call(ctx, request{kind: kindGet})
	if err != nil {
		return "", err
	}
	return r.value, nil
}

// Refresh replaces only the named credential after successful resolution.
func (p *Provider) Refresh(ctx context.Context, name string) (string, error) {
	o, ok := p.owners[name]
	if !ok {
		return "", fmt.Errorf("unknown credential %q", name)
	}
	r, err := o.call(ctx, request{kind: kindRefresh})
	if err != nil {
		return "", err
	}
	return r.value, nil
}

// RefreshMany resolves the whole selected set before replacing any value.
// With allPreloaded, names are ignored and every pinned credential is selected.
func (p *Provider) RefreshMany(ctx context.Context, names []string, allPreloaded bool) error {
	selected, err := p.selectedNames(names, allPreloaded)
	if err != nil {
		return err
	}
	prepared := make([]struct {
		owner *owner
		entry entry
	}, 0, len(selected))
	for _, name := range selected {
		o := p.owners[name]
		r, err := o.call(ctx, request{kind: kindProbe})
		if err != nil {
			p.abort(ctx, selected)
			return fmt.Errorf("refresh %s: %w", name, err)
		}
		prepared = append(prepared, struct {
			owner *owner
			entry entry
		}{o, r.entry})
	}
	for _, item := range prepared {
		if _, err := item.owner.call(ctx, request{kind: kindCommit, entry: item.entry}); err != nil {
			return err
		}
	}
	return nil
}

// abort releases any probed value so the owner keeps serving the previous one.
func (p *Provider) abort(ctx context.Context, selected []string) {
	for _, name := range selected {
		_, _ = p.owners[name].call(ctx, request{kind: kindAbort})
	}
}

func (p *Provider) selectedNames(names []string, allPreloaded bool) ([]string, error) {
	selected := append([]string(nil), names...)
	if allPreloaded {
		selected = nil
		for name, spec := range p.specs {
			if spec.Preload {
				selected = append(selected, name)
			}
		}
	}
	if len(selected) == 0 {
		return nil, fmt.Errorf("no credentials selected for refresh")
	}
	sort.Strings(selected)
	unique := selected[:0]
	for _, name := range selected {
		if len(unique) == 0 || name != unique[len(unique)-1] {
			unique = append(unique, name)
		}
	}
	selected = unique
	for _, name := range selected {
		if _, ok := p.specs[name]; !ok {
			return nil, fmt.Errorf("unknown credential %q", name)
		}
	}
	return selected, nil
}

func (o *owner) run(p *Provider) {
	for req := range o.reqs {
		o.handle(p, req)
	}
}

func (o *owner) handle(p *Provider, req request) {
	if req.ctx != nil && req.ctx.Err() != nil {
		req.reply <- result{err: req.ctx.Err()}
		return
	}
	switch req.kind {
	case kindCommit:
		o.state = req.entry
		o.held = nil
		req.reply <- result{}
	case kindAbort:
		o.held = nil
		req.reply <- result{}
	case kindProbe:
		e, err := o.resolve(p, req.ctx)
		if err != nil {
			req.reply <- result{err: err}
			return
		}
		o.held = &e
		req.reply <- result{entry: e}
	case kindRefresh:
		e, err := o.resolve(p, req.ctx)
		if err != nil {
			o.replyFailure(p, req, err)
			return
		}
		o.state = e
		req.reply <- result{value: e.value}
	case kindGet:
		if o.held != nil {
			req.reply <- result{value: o.held.value}
			return
		}
		if o.fresh(p) {
			req.reply <- result{value: o.state.value}
			return
		}
		e, err := o.resolve(p, req.ctx)
		if err != nil {
			o.replyFailure(p, req, err)
			return
		}
		o.state = e
		req.reply <- result{value: e.value}
	}
}

// replyFailure serves the expired value when the route allows it, and reports
// the failure otherwise. The previous value is never discarded.
func (o *owner) replyFailure(p *Provider, req request, err error) {
	stale := p.staleWindow()
	if o.state.valid && stale > 0 && p.clock().Before(o.state.expires.Add(stale)) {
		slog.Warn("serving stale credential", "credential", o.name, "error", err)
		req.reply <- result{value: o.state.value}
		return
	}
	req.reply <- result{err: err}
}

func (o *owner) fresh(p *Provider) bool {
	return o.state.valid && (o.spec.Preload || p.clock().Before(o.state.expires))
}

// resolve asks the provider and validates the value. It does not touch the
// owner's state: the caller decides whether the result is committed.
func (o *owner) resolve(p *Provider, ctx context.Context) (entry, error) {
	value, err := p.resolver.Resolve(ctx, o.spec.Ref)
	if err != nil {
		return entry{}, fmt.Errorf("resolve %s: %w", o.name, err)
	}
	if value == "" {
		return entry{}, fmt.Errorf("resolve %s: 1Password returned an empty value", o.name)
	}
	if len(value) < MinSecretLength {
		return entry{}, fmt.Errorf("resolve %s: 1Password returned a value shorter than %d characters", o.name, MinSecretLength)
	}
	e := entry{value: value, valid: true}
	if !o.spec.Preload {
		e.expires = p.clock().Add(o.spec.TTL)
	}
	return e, nil
}

// call delivers one request to the owner and waits for its reply. A caller
// whose context ends before delivery never enters the queue, and a caller that
// gives up after delivery leaves a buffered reply behind rather than leaking.
func (o *owner) call(ctx context.Context, req request) (result, error) {
	req.ctx = ctx
	req.reply = make(chan result, 1)
	select {
	case o.reqs <- req:
	case <-ctx.Done():
		return result{}, ctx.Err()
	}
	select {
	case r := <-req.reply:
		return r, r.err
	case <-ctx.Done():
		return result{}, ctx.Err()
	}
}

// NewSDK builds the resolver for a service account token file and opens the
// first client eagerly, so a bad token fails at daemon startup.
func NewSDK(ctx context.Context, tokenPath string) (Resolver, error) {
	open := func(ctx context.Context) (*sdk.Client, error) {
		token, err := readProtectedToken(tokenPath)
		if err != nil {
			return nil, fmt.Errorf("read protected 1Password token: %w", err)
		}
		client, err := sdk.NewClient(ctx, sdk.WithServiceAccountToken(token), sdk.WithIntegrationInfo("credproxyd", "v1"))
		if err != nil {
			return nil, fmt.Errorf("initialize 1Password SDK: %w", err)
		}
		return client, nil
	}
	r := &sdkResolver{open: open, release: releaseSDKCore}
	client, err := open(ctx)
	if err != nil {
		return nil, err
	}
	r.client = client
	return r, nil
}

// sdkResolver retains the parent SDK client: SecretsAPI alone does not keep
// the client's finalizer from releasing the underlying native client ID.
//
// open reads the token file and builds a client; release drops the shared SDK
// core that the open clients run on. client is nil when a client must be
// opened before the next resolution.
//
// The SDK holds that core in one process-wide global with no lock of its own.
// Everything that reads or replaces the global (building a client in open,
// dropping it in release) happens under mu, and the daemon builds a single
// resolver, so no other user of the SDK shares the process.
type sdkResolver struct {
	open    func(context.Context) (*sdk.Client, error)
	release func()
	mu      sync.Mutex
	client  *sdk.Client
}

// openTimeout bounds building a client on a fresh core. The SDK compiles its
// WASM core without looking at the context (seconds on a real host, while the
// whole resolution is bounded by resolve_timeout_sec, 1..9 s), so the open
// runs on a budget of its own instead of the caller's.
const openTimeout = 30 * time.Second

func (r *sdkResolver) Resolve(ctx context.Context, ref string) (string, error) {
	c, err := r.acquire(ctx)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		// A call that reaches the SDK with a context that is already over
		// traps in the host HTTP request and poisons the core it uses. The
		// core acquire just opened, or kept, stays usable for the next call.
		return "", err
	}
	value, err := r.resolveWith(ctx, c, ref)
	if coreBroken(err) {
		r.dropBroken(c)
	}
	return value, err
}

// acquire returns the current client, opening one when there is none. The open
// is detached from the caller's cancellation and bounded by openTimeout, so a
// budget the caller has already spent cannot fail the open or leave the fresh
// core trapped: the next resolution with a live context finds it ready. A core
// that trapped while the client was being opened is dropped too.
func (r *sdkResolver) acquire(ctx context.Context) (*sdk.Client, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.client != nil {
		return r.client, nil
	}
	openCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), openTimeout)
	defer cancel()
	c, err := r.open(openCtx)
	if err != nil {
		if coreBroken(err) {
			r.release()
		}
		return nil, err
	}
	r.client = c
	return c, nil
}

// dropBroken discards the core that trapped, so the next resolution opens a
// client on a fresh one. Only the call holding the current client drops it, so
// concurrent failures on one core release it once instead of dropping a core
// that a later call has already opened.
func (r *sdkResolver) dropBroken(c *sdk.Client) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.client != c {
		return
	}
	r.release()
	r.client = nil
}

// resolveWith keeps the parent client alive for the length of the call: its
// finalizer releases the client ID the call uses.
func (r *sdkResolver) resolveWith(ctx context.Context, c *sdk.Client, ref string) (string, error) {
	defer runtime.KeepAlive(c)
	return c.Secrets().Resolve(ctx, ref)
}

// coreBroken reports an error raised inside the shared WASM core instead of
// one the 1Password API returned. wazero appends a stack trace to every trap
// and to every panic it recovers, while the guest reports its own failures
// (authentication, rate limits) as JSON without one. A trap unwinds the guest
// stack without running its cleanup, so a lock held at that moment can stay
// held in guest memory and the core never answers again.
func coreBroken(err error) bool {
	return err != nil && strings.Contains(err.Error(), "\nwasm stack trace:")
}

// releaseSDKCore drops the SDK's process-wide core, which the SDK exposes only
// inside its internal package. It relies on the module being pinned to
// onepassword-sdk-go v0.4.1 in go.mod: a version without ReleaseCore fails to
// link, but one where the core is no longer process-wide would go unnoticed.
//
//go:linkname releaseSDKCore github.com/1password/onepassword-sdk-go/internal.ReleaseCore
func releaseSDKCore()
