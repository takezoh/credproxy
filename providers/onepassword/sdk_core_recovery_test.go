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
	stall    bool          // a call waits for its context to end, then traps
	latency  time.Duration // network time a host HTTP call needs
	poisoned bool
	entered  int
	onTrap   func()
	// reportedError is an error the guest returns normally, the way the API
	// reports a rate limit: it carries no wasm stack trace.
	reportedError func() error
}

const (
	trapSuffix       = " (recovered by wazero)\nwasm stack trace:\n\tinternal.(*ExtismCore).callWithCtx"
	unreachableError = "wasm error: unreachable\nwasm stack trace:\n\tno_threads::Condvar::wait"
)

func (c *fakeCore) resolve(ctx context.Context, ref string) (string, error) {
	c.mu.Lock()
	poisoned, stall, latency := c.poisoned, c.stall, c.latency
	c.entered++
	c.mu.Unlock()
	if poisoned {
		return "", errors.New(unreachableError)
	}
	if stall {
		<-ctx.Done()
	}
	if latency > 0 {
		select {
		case <-time.After(latency):
		case <-ctx.Done():
		}
	}
	// The host HTTP call runs under the caller's context: a context that is
	// already over, or that ends while the request is in flight, makes it
	// fail and its panic unwinds the guest stack without its cleanup. So the
	// core is poisoned from the moment a call arrives without a live context.
	if err := ctx.Err(); err != nil {
		c.mu.Lock()
		c.poisoned = true
		c.mu.Unlock()
		if c.onTrap != nil {
			c.onTrap()
		}
		return "", fmt.Errorf("%w%s", err, trapSuffix)
	}
	if c.reportedError != nil {
		if err := c.reportedError(); err != nil {
			return "", err
		}
	}
	return "synthetic-" + ref, nil
}

func (c *fakeCore) setLatency(d time.Duration) {
	c.mu.Lock()
	c.latency = d
	c.mu.Unlock()
}

func (c *fakeCore) enteredCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.entered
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
	mu            sync.Mutex
	core          *fakeCore
	stalls        int // cores created from now on trap on their first call
	openDelay     time.Duration
	latency       time.Duration // network time a resolution on a new core needs
	failOpen      error
	reportedError error
	opens         int
	releases      int
	traps         int
}

func (f *fakeSDK) open(context.Context) (*sdk.Client, error) {
	f.mu.Lock()
	f.opens++
	delay := f.openDelay
	f.mu.Unlock()
	// Compiling the SDK's WASM core does not look at the context, so a context
	// that ends during an open does not shorten it either.
	if delay > 0 {
		time.Sleep(delay)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failOpen != nil {
		return nil, f.failOpen
	}
	if f.core == nil {
		f.core = &fakeCore{
			latency: f.latency,
			onTrap: func() {
				f.mu.Lock()
				f.traps++
				f.mu.Unlock()
			},
			reportedError: f.reported,
		}
		if f.stalls > 0 {
			f.core.stall = true
			f.stalls--
		}
	}
	return &sdk.Client{SecretsAPI: fakeSecretsAPI{core: f.core}}, nil
}

func (f *fakeSDK) reported() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reportedError
}

// setReportedError makes every later call on the current core answer with err.
func (f *fakeSDK) setReportedError(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reportedError = err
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

// setOpenDelay makes every later open take d. It stands for the SDK compiling
// a fresh WASM core, which takes seconds and ignores the context.
func (f *fakeSDK) setOpenDelay(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.openDelay = d
}

// setLatency makes the current core and every core opened from now on need d
// of network time per resolution. A resolution whose context ends during that
// time traps in the host HTTP call and poisons the core, the way a timed out
// resolution against the real service does.
func (f *fakeSDK) setLatency(d time.Duration) {
	f.mu.Lock()
	f.latency = d
	core := f.core
	f.mu.Unlock()
	if core != nil {
		core.setLatency(d)
	}
}

// awaitEntered waits until n calls have reached the current core, so a test can
// let two calls share one core before their contexts end.
func (f *fakeSDK) awaitEntered(t *testing.T, n int) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		f.mu.Lock()
		core := f.core
		f.mu.Unlock()
		if core != nil && core.enteredCount() >= n {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("%d calls never reached the core", n)
		case <-time.After(time.Millisecond):
		}
	}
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

// newWarmResolver returns a resolver that already holds a client, the way NewSDK
// leaves it after a successful startup open. A resolution on it therefore runs
// on the caller's own context.
func newWarmResolver(t *testing.T, f *fakeSDK) Resolver {
	t.Helper()
	c, err := f.open(context.Background())
	if err != nil {
		t.Fatalf("startup open: %v", err)
	}
	return &sdkResolver{open: f.open, release: f.release, client: c}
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
	r := newWarmResolver(t, f)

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
	p, err := New(newWarmResolver(t, f), []Credential{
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

// A failure the 1Password API reported carries no wasm stack trace, so the
// core that answered it is still healthy and must be kept.
func TestSDKResolverKeepsCoreOnReportedError(t *testing.T) {
	f := &fakeSDK{}
	r := newFakeResolver(f)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := r.Resolve(ctx, "op://test/item/field"); err != nil {
		t.Fatal(err)
	}
	f.setReportedError(errors.New("error resolving secret reference: performing a vault operation: rate limit exceeded"))
	if _, err := r.Resolve(ctx, "op://test/item/field"); err == nil || coreBroken(err) {
		t.Fatalf("reported error = %v, want a plain API error", err)
	}
	if opens, releases := f.counts(); opens != 1 || releases != 0 {
		t.Fatalf("opens = %d, releases = %d, want 1 and 0", opens, releases)
	}
}

// Two resolutions that were already in flight on one poisoned core must
// release it once, not drop the fresh core the next resolution opens.
func TestSDKResolverReleasesOnePoisonedCoreOnce(t *testing.T) {
	f := &fakeSDK{stalls: 1}
	r := newWarmResolver(t, f)

	// Both calls are in flight on one core when their contexts end.
	failCtx, fail := context.WithCancel(context.Background())
	defer fail()
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := r.Resolve(failCtx, "op://test/item/field"); !coreBroken(err) {
				t.Errorf("interrupted resolution error = %v, want a wasm trap", err)
			}
		}()
	}
	f.awaitEntered(t, 2)
	fail()
	wg.Wait()
	if _, releases := f.counts(); releases != 1 {
		t.Fatalf("releases after two failures on one core = %d, want 1", releases)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := r.Resolve(ctx, "op://test/item/field"); err != nil {
		t.Fatalf("resolution after both failures: %v", err)
	}
	if opens, releases := f.counts(); opens != 2 || releases != 1 {
		t.Fatalf("opens = %d, releases = %d, want 2 and 1", opens, releases)
	}
}

// A client that could not be opened leaves no client behind, so the next
// resolution tries again instead of failing for good.
func TestSDKResolverOpenFailureLeavesResolverUsable(t *testing.T) {
	f := &fakeSDK{}
	r := newFakeResolver(f)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	f.setFailOpen(errors.New("initialize 1Password SDK: token rejected"))
	if _, err := r.Resolve(ctx, "op://test/item/field"); err == nil || coreBroken(err) {
		t.Fatalf("open failure error = %v, want the open error", err)
	}
	if opens, releases := f.counts(); opens != 1 || releases != 0 {
		t.Fatalf("opens = %d, releases = %d, want 1 and 0", opens, releases)
	}

	f.setFailOpen(nil)
	value, err := r.Resolve(ctx, "op://test/item/field")
	if err != nil || value != "synthetic-op://test/item/field" {
		t.Fatalf("resolution after a failed open = %q, %v", value, err)
	}
	if opens, _ := f.counts(); opens != 2 {
		t.Fatalf("opens = %d, want 2", opens)
	}
}

// A resolution is bounded by resolve_timeout_sec (1..9 s) while the SDK
// compiles a fresh WASM core without looking at the context (seconds). If the
// replacement client is opened inside that budget, the budget is gone before
// the resolution on the fresh core starts: it traps in the host HTTP call, its
// core is dropped, and every later call opens and traps again. So the open
// gets its own bound, and a call whose context is already over returns before
// it can poison the fresh core.
func TestSDKResolverReopensCoreOutsideCallBudget(t *testing.T) {
	f := &fakeSDK{stalls: 1}
	r := newWarmResolver(t, f)

	if _, err := r.Resolve(deadlineContext(t), "op://test/item/field"); !coreBroken(err) {
		t.Fatalf("interrupted resolution error = %v, want a wasm trap", err)
	}
	trappedOpens, trappedReleases := f.counts()

	// Every open from here on costs more than a whole call's budget.
	f.setOpenDelay(80 * time.Millisecond)
	const calls = 10
	const budget = 50 * time.Millisecond
	failures := 0
	for i := range calls {
		ctx, cancel := context.WithTimeout(context.Background(), budget)
		value, err := r.Resolve(ctx, "op://test/item/field")
		cancel()
		if err == nil {
			if value != "synthetic-op://test/item/field" {
				t.Fatalf("call %d: value = %q", i, value)
			}
			continue
		}
		failures++
		if i > 0 {
			t.Errorf("call %d after one trapped resolution: %v", i, err)
		}
	}
	if failures > 1 {
		t.Errorf("%d of %d calls failed after one trapped resolution, want at most 1", failures, calls)
	}
	opens, releases := f.counts()
	if opens-trappedOpens != 1 || releases != trappedReleases {
		t.Errorf("after the trap: opens = %d, releases = %d, want 1 open and no further release",
			opens-trappedOpens, releases-trappedReleases)
	}
}

// An open that fails because the core itself trapped drops that core, so the
// next open compiles a fresh one.
func TestSDKResolverDropsCoreWhenOpenTraps(t *testing.T) {
	f := &fakeSDK{}
	r := newFakeResolver(f)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	f.setFailOpen(errors.New("initialize 1Password SDK: wasm error: unreachable\nwasm stack trace:\n\t..."))
	if _, err := r.Resolve(ctx, "op://test/item/field"); !coreBroken(err) {
		t.Fatalf("broken open error = %v, want a wasm trap", err)
	}
	if opens, releases := f.counts(); opens != 1 || releases != 1 {
		t.Fatalf("opens = %d, releases = %d, want 1 and 1", opens, releases)
	}

	f.setFailOpen(nil)
	if _, err := r.Resolve(ctx, "op://test/item/field"); err != nil {
		t.Fatalf("resolution after a trapping open: %v", err)
	}
}
