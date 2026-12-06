package main

import (
	"context"

	"github.com/takezoh/credproxy/core/delivery"
	"github.com/takezoh/credproxy/credproxy"
	"github.com/takezoh/credproxy/providers/onepassword"
)

type onePasswordRoute struct {
	stores     *storeRef
	credential string
	delivery   string
	header     string
	prefix     string
	env        map[string]string
}

func (r *onePasswordRoute) Get(ctx context.Context, _ credproxy.Request) (*credproxy.Injection, error) {
	return r.inject(ctx, false)
}
func (r *onePasswordRoute) Refresh(ctx context.Context, _ credproxy.Request) (*credproxy.Injection, error) {
	return r.inject(ctx, true)
}

func (r *onePasswordRoute) inject(ctx context.Context, refresh bool) (*credproxy.Injection, error) {
	store, err := r.stores.Get(ctx)
	if err != nil {
		return nil, err
	}
	read := store.Get
	if refresh {
		read = store.Refresh
	}
	if r.delivery == "header" {
		value, err := read(ctx, r.credential)
		if err != nil {
			return nil, err
		}
		return &credproxy.Injection{Headers: delivery.HeaderInjection(r.header, r.prefix, value)}, nil
	}
	values := make(map[string]string, len(r.env))
	for key, name := range r.env {
		value, err := read(ctx, name)
		if err != nil {
			return nil, err
		}
		values[key] = value
	}
	body, err := delivery.EnvBody(values)
	if err != nil {
		return nil, err
	}
	return &credproxy.Injection{BodyReplace: body}, nil
}

type adminRefresher struct{ store *onepassword.Provider }

func (a adminRefresher) Refresh(ctx context.Context, names []string, allPreloaded bool) error {
	return a.store.RefreshMany(ctx, names, allPreloaded)
}
