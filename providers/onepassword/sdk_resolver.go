package onepassword

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"
	_ "unsafe" // for the //go:linkname to the SDK's core release

	sdk "github.com/1password/onepassword-sdk-go"
)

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

// openTimeout bounds building a client on a fresh core and the first resolution
// on that core. The SDK compiles its WASM core without looking at the context
// (seconds on a real host, while the whole resolution is bounded by
// resolve_timeout_sec, 1..9 s), and the first resolution on a fresh core
// authenticates the service account and fetches the keys. Both run on a budget
// of their own instead of the caller's.
const openTimeout = 30 * time.Second

// Resolve returns the secret. When acquire opened the client in this call, the
// resolution runs on a context detached from the caller's deadline and bounded
// by openTimeout: the caller's budget (resolve_timeout_sec, 1..9 s) can be all
// spent by the open, and a first resolution cut off mid-request traps and drops
// the core it just built, so the next call compiles again. The credential owner
// caches the value even when the caller has already given up. On the client
// that was already open the caller's context applies, and a call that arrives
// with a context that is already over returns before it reaches the SDK: the
// host HTTP request would trap and poison the core it uses.
func (r *sdkResolver) Resolve(ctx context.Context, ref string) (string, error) {
	c, opened, err := r.acquire(ctx)
	if err != nil {
		return "", err
	}
	resolveCtx := ctx
	if opened {
		var cancel context.CancelFunc
		resolveCtx, cancel = context.WithTimeout(context.WithoutCancel(ctx), openTimeout)
		defer cancel()
	} else if err := ctx.Err(); err != nil {
		return "", err
	}
	value, err := r.resolveWith(resolveCtx, c, ref)
	if coreBroken(err) {
		r.dropBroken(c)
	}
	return value, err
}

// acquire returns the current client, opening one when there is none, and
// reports whether it opened it in this call. The open is detached from the
// caller's cancellation and bounded by openTimeout, so a budget the caller has
// already spent cannot fail the open or leave the fresh core trapped: the call
// that opened it resolves on the same detached budget, and the next resolution
// with a live context finds the core ready. A core that trapped while the
// client was being opened is dropped too.
func (r *sdkResolver) acquire(ctx context.Context) (c *sdk.Client, opened bool, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.client != nil {
		return r.client, false, nil
	}
	openCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), openTimeout)
	defer cancel()
	c, err = r.open(openCtx)
	if err != nil {
		if coreBroken(err) {
			r.release()
		}
		return nil, false, err
	}
	r.client = c
	return c, true, nil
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
