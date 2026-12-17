package onepassword

import (
	"context"
	"testing"
	"time"
)

// A resolution on the client that was already open: bounded by
// resolve_timeout_sec (1..9 s). The open that has to replace a dropped client
// can be shorter than that budget while the resolution on the fresh core is
// not: the first resolution there authenticates the service account and
// fetches the item keys, so the open leaves too little of the budget for it.
// On the caller's context that resolution ends mid-request, traps, and drops
// the core it just built, so the next call compiles again and the recovery
// never converges. A call that opened the client must therefore resolve
// outside the caller's deadline: the credential owner caches the value even
// when the caller has already given up.
func TestSDKResolverRunsFirstResolutionOutsideCallBudget(t *testing.T) {
	f := &fakeSDK{}
	r := newWarmResolver(t, f)

	// A resolution that needs more than a whole call's budget ends mid-request
	// and poisons the core the client is bound to.
	const budget = 50 * time.Millisecond
	f.setLatency(80 * time.Millisecond)
	trapCtx, cancelTrap := context.WithTimeout(context.Background(), budget)
	if _, err := r.Resolve(trapCtx, "op://test/item/field"); !coreBroken(err) {
		t.Fatalf("interrupted resolution error = %v, want a wasm trap", err)
	}
	cancelTrap()
	trappedOpens, trappedReleases := f.counts()

	// The open fits inside a call's budget (35 ms of 50 ms); the 20 ms the
	// resolution on the fresh core needs does not.
	f.setOpenDelay(35 * time.Millisecond)
	f.setLatency(20 * time.Millisecond)
	const calls = 10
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
