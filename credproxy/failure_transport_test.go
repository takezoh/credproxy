package credproxy_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/takezoh/credproxy/core/failure"
	"github.com/takezoh/credproxy/credproxy"
)

type failingProvider struct{ err error }

func (p failingProvider) Get(context.Context, credproxy.Request) (*credproxy.Injection, error) {
	return nil, p.err
}

func (p failingProvider) Refresh(context.Context, credproxy.Request) (*credproxy.Injection, error) {
	return nil, p.err
}

func TestProviderFailureClassesBecome502(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		reason string
	}{
		{"provider down", failure.New(failure.KindProvider, "provider", errors.New("sensitive-blob")), ""},
		{"empty response", failure.New(failure.KindEmpty, "provider", errors.New("sensitive-blob")).WithReason("empty_response"), "empty_response"},
		{"malformed json", failure.New(failure.KindMalformed, "provider", errors.New("sensitive-blob")).WithReason("malformed_response"), "malformed_response"},
		{"timeout", failure.New(failure.KindTimeout, "provider", errors.New("sensitive-blob")).WithReason("timeout"), "timeout"},
		{"auth", failure.New(failure.KindAuth, "provider", errors.New("sensitive-blob")).WithReason("auth_error"), "auth_error"},
		{"concurrency", failure.New(failure.KindBusy, "provider", errors.New("sensitive-blob")).WithReason("provider_busy"), "provider_busy"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, err := credproxy.New(handlerOnlyConfig(t, credproxy.ServerConfig{
				AllowUnauthenticated: true,
				Routes: []credproxy.Route{{
					Path:     "/api",
					Upstream: "https://upstream.example",
					Provider: failingProvider{err: tc.err},
				}},
			}))
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			recorder := httptest.NewRecorder()
			srv.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/test", nil))
			if recorder.Code != http.StatusBadGateway {
				t.Fatalf("status = %d, want 502", recorder.Code)
			}
			body := recorder.Body.String()
			if strings.Contains(body, "sensitive-blob") {
				t.Fatalf("body leaked detail: %q", body)
			}
			if tc.reason == "" {
				if recorder.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
					t.Errorf("Content-Type = %q", recorder.Header().Get("Content-Type"))
				}
				return
			}
			if !strings.Contains(body, `"reason":"`+tc.reason+`"`) {
				t.Errorf("body = %q, want reason %q", body, tc.reason)
			}
		})
	}
}
