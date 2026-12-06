// Package cache owns the pure cache-expiry decisions shared by providers.
package cache

import "time"

// Usable reports whether a cached value with expires may be served at now.
// A zero expiry means "no TTL": the value is never considered usable from a
// TTL cache, so a caller asking for it must resolve again.
func Usable(now, expires time.Time) bool {
	return !expires.IsZero() && now.Before(expires)
}

// StaleUsable reports whether an expired value may still be served after a
// failed refresh. A non-positive maxStale never serves a stale value.
func StaleUsable(now, expires time.Time, maxStale time.Duration) bool {
	if maxStale <= 0 || expires.IsZero() {
		return false
	}
	return now.Before(expires.Add(maxStale))
}

// Deadline computes the cache deadline for a value whose upstream lifetime is
// expiresIn, keeping safety as a refresh margin. A non-positive result means
// the value must not be cached.
func Deadline(now time.Time, expiresIn, safety time.Duration) time.Time {
	ttl := expiresIn - safety
	if ttl <= 0 {
		return time.Time{}
	}
	return now.Add(ttl)
}
