package budget_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/takezoh/credproxy/core/budget"
)

func TestClampTimeout(t *testing.T) {
	cases := []struct {
		ceiling, requested, want time.Duration
	}{
		{5 * time.Second, 2 * time.Second, 2 * time.Second},
		{5 * time.Second, 0, 5 * time.Second},
		{5 * time.Second, 9 * time.Second, 5 * time.Second},
		{0, 9 * time.Second, 9 * time.Second},
	}
	for _, tc := range cases {
		if got := budget.ClampTimeout(tc.ceiling, tc.requested); got != tc.want {
			t.Errorf("ClampTimeout(%s, %s) = %s, want %s", tc.ceiling, tc.requested, got, tc.want)
		}
	}
}

func TestRefreshInterval(t *testing.T) {
	cases := []struct {
		name string
		ttls []time.Duration
		want time.Duration
	}{
		{"none", nil, 0},
		{"no positive ttl", []time.Duration{0, -time.Second}, 0},
		{"shortest wins", []time.Duration{time.Hour, 20 * time.Minute}, 10 * time.Minute},
		{"minimum one minute", []time.Duration{30 * time.Second}, time.Minute},
		{"maximum thirty minutes", []time.Duration{4 * time.Hour}, 30 * time.Minute},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := budget.RefreshInterval(tc.ttls); got != tc.want {
				t.Errorf("RefreshInterval = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestAdmit(t *testing.T) {
	cases := []struct {
		inFlight, limit int
		want            bool
	}{
		{0, 2, true},
		{1, 2, true},
		{2, 2, false},
		{100, 0, true},
	}
	for _, tc := range cases {
		if got := budget.Admit(tc.inFlight, tc.limit); got != tc.want {
			t.Errorf("Admit(%d, %d) = %v, want %v", tc.inFlight, tc.limit, got, tc.want)
		}
	}
}

func TestLimiterBoundsConcurrency(t *testing.T) {
	var current, peak int32
	limiter := budget.NewLimiter(2)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := limiter.Do(context.Background(), func() error {
				running := atomic.AddInt32(&current, 1)
				for {
					seen := atomic.LoadInt32(&peak)
					if running <= seen || atomic.CompareAndSwapInt32(&peak, seen, running) {
						break
					}
				}
				time.Sleep(5 * time.Millisecond)
				atomic.AddInt32(&current, -1)
				return nil
			})
			if err != nil {
				t.Errorf("Do: %v", err)
			}
		}()
	}
	wg.Wait()
	if peak > 2 {
		t.Fatalf("peak concurrency = %d, want <= 2", peak)
	}
}

func TestLimiterRespectsCancellationWhileWaiting(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	limiter := budget.NewLimiter(1)
	go func() {
		_ = limiter.Do(context.Background(), func() error {
			<-release
			return nil
		})
	}()
	time.Sleep(20 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	err := limiter.Do(ctx, func() error { return nil })
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Do = %v, want context deadline", err)
	}
}
