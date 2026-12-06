package script_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/takezoh/credproxy/cmd/credproxyd/providers/script"
	"github.com/takezoh/credproxy/core/failure"
	"github.com/takezoh/credproxy/credproxy"
	"github.com/takezoh/credproxy/port"
)

type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time { return c.now }

type fakeRunner struct {
	mu      sync.Mutex
	results []port.Result
	errs    []error
	calls   int
}

func (r *fakeRunner) Run(_ context.Context, _ port.Command) (port.Result, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	index := r.calls
	r.calls++
	if index < len(r.errs) && r.errs[index] != nil {
		return r.results[index], r.errs[index]
	}
	if len(r.results) == 0 {
		return port.Result{}, nil
	}
	if index >= len(r.results) {
		index = len(r.results) - 1
	}
	return r.results[index], nil
}

func (r *fakeRunner) callCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

func credproxyRequest() credproxy.Request { return credproxy.Request{Method: "GET"} }

func newProvider(t *testing.T, runner port.ProcessRunner, clock port.Clock) *script.Provider {
	t.Helper()
	return script.NewWithPorts("test", []string{"hook"}, nil, time.Second, script.Ports{Runner: runner, Clock: clock})
}

func TestProviderUsesProcessPort(t *testing.T) {
	runner := &fakeRunner{results: []port.Result{{Stdout: []byte(`{"headers":{"Authorization":"Bearer dummy"},"expires_in_sec":3600}`)}}}
	provider := newProvider(t, runner, &fakeClock{now: time.Now()})
	injection, err := provider.Get(context.Background(), credproxyRequest())
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if injection.Headers["Authorization"] != "Bearer dummy" || runner.callCount() != 1 {
		t.Fatalf("injection=%v calls=%d", injection.Headers, runner.callCount())
	}
}

func TestProviderTimeoutClassified(t *testing.T) {
	runner := &fakeRunner{
		results: []port.Result{{Stderr: []byte("timed out")}},
		errs:    []error{context.DeadlineExceeded},
	}
	provider := newProvider(t, runner, &fakeClock{now: time.Now()})
	_, err := provider.Get(context.Background(), credproxyRequest())
	if failure.Classify(err) != failure.KindTimeout {
		t.Fatalf("Classify = %q, want timeout (err=%v)", failure.Classify(err), err)
	}
}

func TestProviderEmptyResponseClassified(t *testing.T) {
	provider := newProvider(t, &fakeRunner{}, &fakeClock{now: time.Now()})
	_, err := provider.Get(context.Background(), credproxyRequest())
	if failure.Classify(err) != failure.KindEmpty {
		t.Fatalf("Classify = %q, want empty (err=%v)", failure.Classify(err), err)
	}
}

func TestProviderMalformedResponseClassified(t *testing.T) {
	runner := &fakeRunner{results: []port.Result{{Stdout: []byte("not json")}}}
	provider := newProvider(t, runner, &fakeClock{now: time.Now()})
	_, err := provider.Get(context.Background(), credproxyRequest())
	if failure.Classify(err) != failure.KindMalformed {
		t.Fatalf("Classify = %q, want malformed (err=%v)", failure.Classify(err), err)
	}
}

func TestProviderReasonErrorFromStderr(t *testing.T) {
	runner := &fakeRunner{
		results: []port.Result{{Stderr: []byte("reason:op_rate_limited\ndetail")}},
		errs:    []error{&port.ExitError{Code: 1, Err: errors.New("exit")}},
	}
	provider := newProvider(t, runner, &fakeClock{now: time.Now()})
	_, err := provider.Get(context.Background(), credproxyRequest())
	if failure.Reason(err) != "op_rate_limited" {
		t.Fatalf("Reason = %q (err=%v)", failure.Reason(err), err)
	}
}

func TestProviderCacheUsesInjectedClock(t *testing.T) {
	clock := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	runner := &fakeRunner{results: []port.Result{
		{Stdout: []byte(`{"headers":{"X-A":"1"},"expires_in_sec":3600}`)},
		{Stdout: []byte(`{"headers":{"X-A":"2"},"expires_in_sec":3600}`)},
	}}
	provider := newProvider(t, runner, clock)
	first, err := provider.Get(context.Background(), credproxyRequest())
	if err != nil {
		t.Fatal(err)
	}
	clock.now = clock.now.Add(time.Minute)
	second, err := provider.Get(context.Background(), credproxyRequest())
	if err != nil {
		t.Fatal(err)
	}
	if first.Headers["X-A"] != "1" || second.Headers["X-A"] != "1" || runner.callCount() != 1 {
		t.Fatalf("first=%v second=%v calls=%d", first.Headers, second.Headers, runner.callCount())
	}
	clock.now = clock.now.Add(2 * time.Hour)
	third, err := provider.Get(context.Background(), credproxyRequest())
	if err != nil {
		t.Fatal(err)
	}
	if third.Headers["X-A"] != "2" || runner.callCount() != 2 {
		t.Fatalf("third=%v calls=%d", third.Headers, runner.callCount())
	}
}

func TestProviderRefreshFailureDoesNotServeOldValue(t *testing.T) {
	clock := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	runner := &fakeRunner{
		results: []port.Result{
			{Stdout: []byte(`{"headers":{"X-A":"old"},"expires_in_sec":3600}`)},
			{Stderr: []byte("refresh failed")},
			{Stdout: []byte(`{"headers":{"X-A":"new"},"expires_in_sec":3600}`)},
		},
		errs: []error{nil, &port.ExitError{Code: 1, Err: errors.New("exit")}, nil},
	}
	provider := newProvider(t, runner, clock)
	if _, err := provider.Get(context.Background(), credproxyRequest()); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Refresh(context.Background(), credproxyRequest()); err == nil {
		t.Fatal("expected refresh to fail")
	}
	value, err := provider.Get(context.Background(), credproxyRequest())
	if err != nil {
		t.Fatal(err)
	}
	if value.Headers["X-A"] != "new" {
		t.Fatalf("Get after failed refresh = %v, want a fresh resolve", value.Headers)
	}
}
