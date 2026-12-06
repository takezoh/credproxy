package main

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type resolverFunc func(context.Context, string) (string, error)

func (f resolverFunc) Resolve(ctx context.Context, ref string) (string, error) {
	return f(ctx, ref)
}

// TestLimitedResolverBoundsConcurrency is the whole point of the limiter: a
// burst of expiries must not turn into an equal burst of provider calls.
func TestLimitedResolverBoundsConcurrency(t *testing.T) {
	var current, peak int32
	inner := resolverFunc(func(context.Context, string) (string, error) {
		running := atomic.AddInt32(&current, 1)
		for {
			seen := atomic.LoadInt32(&peak)
			if running <= seen || atomic.CompareAndSwapInt32(&peak, seen, running) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		atomic.AddInt32(&current, -1)
		return "synthetic-value", nil
	})
	limited := newLimitedResolver(inner, 2)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := limited.Resolve(context.Background(), "op://x"); err != nil {
				t.Errorf("resolve: %v", err)
			}
		}()
	}
	wg.Wait()
	if peak > 2 {
		t.Fatalf("peak concurrency = %d, want <= 2", peak)
	}
}

func TestLimitedResolver_respectsCancellationWhileWaiting(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	inner := resolverFunc(func(context.Context, string) (string, error) {
		<-release
		return "synthetic-value", nil
	})
	limited := newLimitedResolver(inner, 1)
	go func() { _, _ = limited.Resolve(context.Background(), "op://first") }()
	time.Sleep(20 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := limited.Resolve(ctx, "op://second"); err == nil {
		t.Fatal("want the waiting caller to end with its context")
	}
}
