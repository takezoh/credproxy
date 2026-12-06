package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestStoreRefWaitsForPublish(t *testing.T) {
	ref := newStoreRef()
	got := make(chan error, 1)
	go func() {
		_, err := ref.Get(context.Background())
		got <- err
	}()
	select {
	case <-got:
		t.Fatal("Get returned before the store was published")
	case <-time.After(50 * time.Millisecond):
	}
	ref.publish(nil, errors.New("sdk init failed"))
	if err := <-got; err == nil || err.Error() != "sdk init failed" {
		t.Fatalf("Get = %v, want the published error", err)
	}
}

func TestStoreRefRespectsContext(t *testing.T) {
	ref := newStoreRef()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := ref.Get(ctx); !errors.Is(err, errStoreUnavailable) {
		t.Fatalf("Get = %v, want errStoreUnavailable", err)
	}
}

func TestStoreRefPublishesOnce(t *testing.T) {
	ref := newStoreRef()
	ref.publish(nil, nil)
	if _, err := ref.Get(context.Background()); !errors.Is(err, errStoreUnavailable) {
		t.Fatalf("Get = %v, want errStoreUnavailable for a nil store", err)
	}
	ref.publish(nil, errors.New("late"))
	if _, err := ref.Get(context.Background()); err.Error() == "late" {
		t.Fatal("a later publish replaced the first result")
	}
}
