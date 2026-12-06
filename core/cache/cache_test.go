package cache_test

import (
	"testing"
	"time"

	"github.com/takezoh/credproxy/core/cache"
)

var base = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func TestUsable(t *testing.T) {
	cases := []struct {
		name    string
		now     time.Time
		expires time.Time
		want    bool
	}{
		{"within", base, base.Add(time.Minute), true},
		{"expired", base, base.Add(-time.Second), false},
		{"exactly at expiry", base, base, false},
		{"no ttl", base, time.Time{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cache.Usable(tc.now, tc.expires); got != tc.want {
				t.Errorf("Usable = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestStaleUsable(t *testing.T) {
	expires := base
	cases := []struct {
		name     string
		now      time.Time
		maxStale time.Duration
		want     bool
	}{
		{"disabled", base.Add(time.Second), 0, false},
		{"within window", base.Add(30 * time.Second), time.Minute, true},
		{"past window", base.Add(2 * time.Minute), time.Minute, false},
		{"no expiry", base, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cache.StaleUsable(tc.now, expires, tc.maxStale); got != tc.want {
				t.Errorf("StaleUsable = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDeadline(t *testing.T) {
	if got := cache.Deadline(base, time.Hour, 30*time.Second); !got.Equal(base.Add(time.Hour - 30*time.Second)) {
		t.Errorf("Deadline = %v", got)
	}
	for _, expiresIn := range []time.Duration{0, 10 * time.Second, 30 * time.Second} {
		if got := cache.Deadline(base, expiresIn, 30*time.Second); !got.IsZero() {
			t.Errorf("Deadline(%s) = %v, want zero", expiresIn, got)
		}
	}
}
