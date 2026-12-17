package onepassword

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	sdk "github.com/1password/onepassword-sdk-go"
)

// fakeCore models the one process-wide WASM core the SDK shares between every
// client it opens. A host call interrupted by its context deadline traps: the
// guest stack unwinds without running its cleanup, so the core stays poisoned
// and every later call on it fails with an unreachable error.
type fakeCore struct {
	mu       sync.Mutex
	stall    bool // a call waits for its context to end, then traps
	poisoned bool
	onTrap   func()
}

const (
	trapSuffix       = " (recovered by wazero)\nwasm stack trace:\n\tinternal.(*ExtismCore).callWithCtx"
	unreachableError = "wasm error: unreachable\nwasm stack trace:\n\tno_threads::Condvar::wait"
)

func (c *fakeCore) resolve(ctx context.Context, ref string) (string, error) {
	c.mu.Lock()
	poisoned, stall := c.poisoned, c.stall
	c.mu.Unlock()
	if poisoned {
		return "", errors.New(unreachableError)
	}
	if stall {
		<-ctx.Done()
		c.mu.Lock()
		c.poisoned = true
		c.mu.Unlock()
		if c.onTrap != nil {
			c.onTrap()
		}
		return "", fmt.Errorf("%w%s", ctx.Err(), trapSuffix)
	}
	return "synthetic-" + ref, nil
}

// fakeSecretsAPI is the Secrets surface of a client bound to one fake core.
type fakeSecretsAPI struct {
	sdk.SecretsAPI
	core *fakeCore
}

func (s fakeSecretsAPI) Resolve(ctx context.Context, ref string) (string, error) {
	return s.core.resolve(ctx, ref)
}

// fakeSDK stands in for the SDK's shared core and for internal.ReleaseCore:
// open binds a client to the current core, release drops the core so the next
// open gets a fresh one while clients of the old core keep it.
type fakeSDK struct {
	mu       sync.Mutex
	core     *fakeCore
	stalls   int // cores created from now on trap on their first call
	failOpen error
	opens    int
	releases int
	traps    int
}

func (f *fakeSDK) open(context.Context) (*sdk.Client, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opens++
	if f.failOpen != nil {
		return nil, f.failOpen
	}
	if f.core == nil {
		f.core = &fakeCore{onTrap: func() {
			f.mu.Lock()
			f.traps++
			f.mu.Unlock()
		}}
		if f.stalls > 0 {
			f.core.stall = true
			f.stalls--
		}
	}
	return &sdk.Client{SecretsAPI: fakeSecretsAPI{core: f.core}}, nil
}

func (f *fakeSDK) release() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.releases++
	f.core = nil
}

func (f *fakeSDK) counts() (opens, releases int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.opens, f.releases
}

func (f *fakeSDK) setFailOpen(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failOpen = err
}

// awaitTrap waits until a call has trapped inside the core. A Provider caller
// returns when its context ends, before its owner goroutine sees the trap.
func (f *fakeSDK) awaitTrap(t *testing.T) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		f.mu.Lock()
		trapped := f.traps
		f.mu.Unlock()
		if trapped > 0 {
			return
		}
		select {
		case <-deadline:
			t.Fatal("no call trapped inside the core")
		case <-time.After(time.Millisecond):
		}
	}
}

// awaitRelease waits for a core release. The resolution that trapped releases
// the core after its caller has already returned, so the next resolution has to
// wait for it; a resolver that never releases simply uses up the wait.
func (f *fakeSDK) awaitRelease() {
	deadline := time.After(200 * time.Millisecond)
	for {
		if _, releases := f.counts(); releases > 0 {
			return
		}
		select {
		case <-deadline:
			return
		case <-time.After(time.Millisecond):
		}
	}
}

func newFakeResolver(f *fakeSDK) Resolver {
	return &sdkResolver{open: f.open, release: f.release}
}

// deadlineContext returns a context that ends quickly enough to be used as the
// deadline of a call expected to trap inside the core.
func deadlineContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	t.Cleanup(cancel)
	return ctx
}

func TestSDKResolverRecoversAfterInterruptedResolution(t *testing.T) {
	f := &fakeSDK{stalls: 1}
	r := newFakeResolver(f)

	if _, err := r.Resolve(deadlineContext(t), "op://test/item/field"); !coreBroken(err) {
		t.Fatalf("interrupted resolution error = %v, want a wasm trap", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	value, err := r.Resolve(ctx, "op://test/item/field")
	if err != nil {
		t.Fatalf("resolution after an interrupted call: %v", err)
	}
	if value != "synthetic-op://test/item/field" {
		t.Fatalf("value = %q", value)
	}
}

// The production symptom: one credential's resolution timed out and a
// different credential failed from then on until the daemon restarted.
func TestProviderResolvesAnotherCredentialAfterInterruptedResolution(t *testing.T) {
	f := &fakeSDK{stalls: 1}
	p, err := New(newFakeResolver(f), []Credential{
		{Name: "a", Ref: "op://test/a/secret", TTL: time.Hour},
		{Name: "b", Ref: "op://test/b/secret", TTL: time.Hour},
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := p.Get(deadlineContext(t), "a"); err == nil {
		t.Fatal("interrupted resolution succeeded")
	}
	f.awaitTrap(t)
	f.awaitRelease()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	value, err := p.Get(ctx, "b")
	if err != nil {
		t.Fatalf("resolution of another credential after an interrupted call: %v", err)
	}
	if value != "synthetic-op://test/b/secret" {
		t.Fatalf("value = %q", value)
	}
}
