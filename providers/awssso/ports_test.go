package awssso

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/takezoh/credproxy/core/failure"
	"github.com/takezoh/credproxy/port"
)

type fixedClock struct{ now time.Time }

func (c *fixedClock) Now() time.Time { return c.now }

type fakeRunner struct {
	mu     sync.Mutex
	result port.Result
	err    error
	calls  int
}

func (r *fakeRunner) Run(_ context.Context, _ port.Command) (port.Result, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	return r.result, r.err
}

func (r *fakeRunner) callCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

type emptyFiles struct{}

func (emptyFiles) ReadFile(string) ([]byte, error)             { return nil, os.ErrNotExist }
func (emptyFiles) WriteFile(string, []byte, os.FileMode) error { return nil }
func (emptyFiles) MkdirAll(string, os.FileMode) error          { return nil }
func (emptyFiles) Stat(string) (os.FileInfo, error)            { return nil, os.ErrNotExist }
func (emptyFiles) Remove(string) error                         { return nil }
func (emptyFiles) Rename(string, string) error                 { return nil }
func (emptyFiles) ReadDir(string) ([]os.DirEntry, error)       { return nil, os.ErrNotExist }

func fakeProvider(t *testing.T, clock port.Clock, runner port.ProcessRunner) *Provider {
	t.Helper()
	p := NewWithPorts(Ports{
		Clock:   clock,
		Runner:  runner,
		Files:   emptyFiles{},
		HomeDir: func() (string, error) { return t.TempDir(), nil },
	})
	p.SetAllowedProfiles("proj-A", []string{"default"})
	return p
}

func TestGet_UsesProcessPort(t *testing.T) {
	runner := &fakeRunner{result: port.Result{Stdout: []byte(`{"AccessKeyId":"dummy-id","SecretAccessKey":"dummy-secret","SessionToken":"dummy-token","Expiration":"2099-01-01T00:00:00Z"}`)}}
	p := fakeProvider(t, &fixedClock{now: time.Now()}, runner)
	inj, err := p.Get(context.Background(), req("proj-A", "/"))
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if len(inj.BodyReplace) == 0 || runner.callCount() != 1 {
		t.Fatalf("body=%q calls=%d", inj.BodyReplace, runner.callCount())
	}
}

func TestGet_EmptyResponseClassified(t *testing.T) {
	p := fakeProvider(t, &fixedClock{now: time.Now()}, &fakeRunner{})
	_, _, err := p.exportCredentials(context.Background(), "")
	if failure.Classify(err) != failure.KindEmpty {
		t.Fatalf("Classify = %q, want %q (err=%v)", failure.Classify(err), failure.KindEmpty, err)
	}
}

func TestGet_MalformedJSONClassified(t *testing.T) {
	runner := &fakeRunner{result: port.Result{Stdout: []byte("not json")}}
	p := fakeProvider(t, &fixedClock{now: time.Now()}, runner)
	_, _, err := p.exportCredentials(context.Background(), "")
	if failure.Classify(err) != failure.KindMalformed {
		t.Fatalf("Classify = %q, want %q (err=%v)", failure.Classify(err), failure.KindMalformed, err)
	}
}

func TestGet_ProcessFailureClassified(t *testing.T) {
	runner := &fakeRunner{
		result: port.Result{Stderr: []byte("session expired; run aws sso login"), ExitCode: 1},
		err:    &port.ExitError{Code: 1, Err: errors.New("exit status 1")},
	}
	p := fakeProvider(t, &fixedClock{now: time.Now()}, runner)
	_, err := p.Get(context.Background(), req("proj-A", "/"))
	if failure.Classify(err) != failure.KindAuth {
		t.Fatalf("Classify = %q, want %q (err=%v)", failure.Classify(err), failure.KindAuth, err)
	}
}

func TestGet_TimeoutClassified(t *testing.T) {
	runner := &fakeRunner{err: fmt.Errorf("run aws: %w", context.DeadlineExceeded)}
	p := fakeProvider(t, &fixedClock{now: time.Now()}, runner)
	_, _, err := p.exportCredentials(context.Background(), "")
	if failure.Classify(err) != failure.KindTimeout {
		t.Fatalf("Classify = %q, want %q (err=%v)", failure.Classify(err), failure.KindTimeout, err)
	}
}

func TestGet_CacheUsesInjectedClock(t *testing.T) {
	clock := &fixedClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	runner := &fakeRunner{result: port.Result{Stdout: []byte(`{"AccessKeyId":"dummy-id","SecretAccessKey":"dummy-secret","Expiration":"2026-01-01T00:02:00Z"}`)}}
	p := fakeProvider(t, clock, runner)
	if _, err := p.Get(context.Background(), req("proj-A", "/")); err != nil {
		t.Fatal(err)
	}
	clock.now = clock.now.Add(30 * time.Second)
	if _, err := p.Get(context.Background(), req("proj-A", "/")); err != nil {
		t.Fatal(err)
	}
	if runner.callCount() != 1 {
		t.Fatalf("calls = %d, want 1 (cached)", runner.callCount())
	}
	clock.now = clock.now.Add(2 * time.Minute)
	if _, err := p.Get(context.Background(), req("proj-A", "/")); err != nil {
		t.Fatal(err)
	}
	if runner.callCount() != 2 {
		t.Fatalf("calls = %d, want 2 (expired)", runner.callCount())
	}
}

func TestGet_UnlistedProfileDoesNotCallProcess(t *testing.T) {
	runner := &fakeRunner{}
	p := fakeProvider(t, &fixedClock{now: time.Now()}, runner)
	p.SetAllowedProfiles("proj-A", []string{"default"})
	if _, err := p.Get(context.Background(), req("proj-A", "/other")); err == nil {
		t.Fatal("expected an error")
	}
	if runner.callCount() != 0 {
		t.Fatalf("process called %d times for a denied profile", runner.callCount())
	}
}
