package main

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/takezoh/credproxy/providers/onepassword"
)

// errStoreUnavailable reports a credential store that was never published, so
// the caller can tell "the daemon is still initializing" from "this dependency
// failed" without panicking on a nil store.
var errStoreUnavailable = errors.New("credential store unavailable")

// storeRef publishes the credential store after the server has bound its
// listeners.
//
// The daemon binds its socket before it initializes the 1Password SDK, so a
// restart never refuses a client's connection. Requests that arrive while the
// store is being initialized wait for it here instead of failing: losing the
// in-memory cache is a delay, not an outage.
type storeRef struct {
	once  sync.Once
	ready chan struct{}
	mu    sync.Mutex
	store *onepassword.Provider
	err   error
}

func newStoreRef() *storeRef {
	return &storeRef{ready: make(chan struct{})}
}

// publish makes the store visible to every waiter. Only the first call counts:
// a later failure cannot retract a store that is already being used.
func (r *storeRef) publish(store *onepassword.Provider, err error) {
	r.once.Do(func() {
		r.mu.Lock()
		if err == nil && store == nil {
			err = fmt.Errorf("%w: none configured", errStoreUnavailable)
		}
		r.store, r.err = store, err
		r.mu.Unlock()
		close(r.ready)
	})
}

// Get returns the store, waiting until it is published or ctx ends.
func (r *storeRef) Get(ctx context.Context) (*onepassword.Provider, error) {
	select {
	case <-r.ready:
	case <-ctx.Done():
		return nil, fmt.Errorf("%w: %w", errStoreUnavailable, ctx.Err())
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return nil, r.err
	}
	return r.store, nil
}
