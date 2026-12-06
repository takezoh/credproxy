package secretenv_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/takezoh/credproxy/port"
	"github.com/takezoh/credproxy/secretenv"
)

type hookRunner struct {
	mu      sync.Mutex
	results []port.Result
	errs    []error
	calls   int
}

func (r *hookRunner) Run(_ context.Context, _ port.Command) (port.Result, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	index := r.calls
	r.calls++
	if index < len(r.errs) && r.errs[index] != nil {
		return r.results[index], r.errs[index]
	}
	if index >= len(r.results) {
		index = len(r.results) - 1
	}
	return r.results[index], nil
}

func (r *hookRunner) callCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

type hookClock struct{ now time.Time }

func (c *hookClock) Now() time.Time { return c.now }

func TestScriptHookUsesProcessPort(t *testing.T) {
	runner := &hookRunner{results: []port.Result{{Stdout: []byte(`{"value":"dummy-secret"}`)}}}
	hook := secretenv.NewScriptHookWithPorts([]string{"hook"}, time.Second, secretenv.Ports{Runner: runner, Clock: &hookClock{now: time.Now()}})
	value, err := hook.Resolve(context.Background(), "op://dummy/item/field")
	if err != nil || value != "dummy-secret" {
		t.Fatalf("Resolve = %q, %v", value, err)
	}
	if runner.callCount() != 1 {
		t.Fatalf("calls = %d", runner.callCount())
	}
}

func TestScriptHookClassifiesFailure(t *testing.T) {
	runner := &hookRunner{
		results: []port.Result{{Stderr: []byte("hook failed")}},
		errs:    []error{errors.New("exit")},
	}
	hook := secretenv.NewScriptHookWithPorts([]string{"hook"}, time.Second, secretenv.Ports{Runner: runner, Clock: &hookClock{now: time.Now()}})
	if _, err := hook.Resolve(context.Background(), "op://dummy/item/field"); err == nil {
		t.Fatal("expected an error")
	}
}

func TestScriptHookCacheUsesInjectedClock(t *testing.T) {
	clock := &hookClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	runner := &hookRunner{results: []port.Result{{Stdout: []byte(`{"value":"dummy-secret","expires_in_sec":3600}`)}}}
	hook := secretenv.NewScriptHookWithPorts([]string{"hook"}, time.Second, secretenv.Ports{Runner: runner, Clock: clock})
	for i := 0; i < 2; i++ {
		if _, err := hook.Resolve(context.Background(), "op://dummy/item/field"); err != nil {
			t.Fatal(err)
		}
	}
	if runner.callCount() != 1 {
		t.Fatalf("calls = %d, want cached", runner.callCount())
	}
	clock.now = clock.now.Add(2 * time.Hour)
	if _, err := hook.Resolve(context.Background(), "op://dummy/item/field"); err != nil {
		t.Fatal(err)
	}
	if runner.callCount() != 2 {
		t.Fatalf("calls = %d, want refresh", runner.callCount())
	}
}

func TestScriptHookEmptyValueIsError(t *testing.T) {
	runner := &hookRunner{results: []port.Result{{Stdout: []byte(`{"value":""}`)}}}
	hook := secretenv.NewScriptHookWithPorts([]string{"hook"}, time.Second, secretenv.Ports{Runner: runner, Clock: &hookClock{now: time.Now()}})
	if _, err := hook.Resolve(context.Background(), "op://dummy/item/field"); err == nil {
		t.Fatal("expected an empty-value error")
	}
}
