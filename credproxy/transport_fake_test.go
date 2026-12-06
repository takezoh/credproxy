package credproxy_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/takezoh/credproxy/credproxy"
)

type recordingTransport struct {
	mu        sync.Mutex
	requests  []*http.Request
	responses []*http.Response
	err       error
}

func (t *recordingTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.requests = append(t.requests, request.Clone(context.Background()))
	if t.err != nil {
		return nil, t.err
	}
	index := len(t.requests) - 1
	if index >= len(t.responses) {
		index = len(t.responses) - 1
	}
	response := t.responses[index]
	response.Request = request
	return response, nil
}

func (t *recordingTransport) lastRequest() *http.Request {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.requests) == 0 {
		return nil
	}
	return t.requests[len(t.requests)-1]
}

func handlerOnlyConfig(t *testing.T, cfg credproxy.ServerConfig) credproxy.ServerConfig {
	t.Helper()
	cfg.ListenTCP = "fake:0"
	cfg.Listeners = &fakeListeners{listener: newFakeListener()}
	return cfg
}

func response(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Header:     make(http.Header),
		Body:       io.NopCloser(bytes.NewBufferString(body)),
	}
}

func TestDeliveryUsesTransportPortAndStripInboundAuth(t *testing.T) {
	transport := &recordingTransport{responses: []*http.Response{response(http.StatusOK, "upstream-ok")}}
	srv, err := credproxy.New(handlerOnlyConfig(t, credproxy.ServerConfig{
		AllowUnauthenticated: true,
		Transport:            transport,
		Routes: []credproxy.Route{{
			Path:             "/api",
			Upstream:         "https://upstream.example",
			StripInboundAuth: true,
			Provider: &fakeProvider{inj: &credproxy.Injection{
				Headers:       map[string]string{"Authorization": "Bearer dummy-injected"},
				AppendHeaders: map[string]string{"anthropic-beta": "oauth-dummy"},
			}},
		}},
	}))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/messages", nil)
	request.Header.Set("Authorization", "Bearer client-token")
	request.Header.Set("anthropic-beta", "existing-token")
	recorder := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK || recorder.Body.String() != "upstream-ok" {
		t.Fatalf("status=%d body=%q", recorder.Code, recorder.Body.String())
	}
	upstreamRequest := transport.lastRequest()
	if upstreamRequest == nil {
		t.Fatal("transport was not called")
	}
	if got := upstreamRequest.Header.Get("Authorization"); got != "Bearer dummy-injected" {
		t.Errorf("Authorization = %q", got)
	}
	if got := upstreamRequest.Header.Get("Anthropic-Beta"); got != "existing-token, oauth-dummy" {
		t.Errorf("Anthropic-Beta = %q", got)
	}
}

func TestUpstreamErrorPassesThrough(t *testing.T) {
	transport := &recordingTransport{responses: []*http.Response{response(http.StatusTeapot, `{"error":"upstream"}`)}}
	srv, err := credproxy.New(handlerOnlyConfig(t, credproxy.ServerConfig{
		AllowUnauthenticated: true,
		Transport:            transport,
		Routes: []credproxy.Route{{
			Path:     "/api",
			Upstream: "https://upstream.example",
			Provider: &fakeProvider{inj: &credproxy.Injection{}},
		}},
	}))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	recorder := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/test", nil))
	if recorder.Code != http.StatusTeapot {
		t.Errorf("status = %d, want %d", recorder.Code, http.StatusTeapot)
	}
	if recorder.Body.String() != `{"error":"upstream"}` {
		t.Errorf("body = %q", recorder.Body.String())
	}
}

func TestUpstreamTransportErrorBecomes502(t *testing.T) {
	transport := &recordingTransport{err: errors.New("dial failed")}
	srv, err := credproxy.New(handlerOnlyConfig(t, credproxy.ServerConfig{
		AllowUnauthenticated: true,
		Transport:            transport,
		Routes: []credproxy.Route{{
			Path:     "/api",
			Upstream: "https://upstream.example",
			Provider: &fakeProvider{inj: &credproxy.Injection{}},
		}},
	}))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	recorder := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/test", nil))
	if recorder.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", recorder.Code)
	}
}

func TestEnvDeliveryBodyDoesNotReachUpstream(t *testing.T) {
	transport := &recordingTransport{responses: []*http.Response{response(http.StatusOK, "unexpected")}}
	body := []byte(`{"env":{"API_KEY":"dummy-value"}}`)
	srv, err := credproxy.New(handlerOnlyConfig(t, credproxy.ServerConfig{
		AllowUnauthenticated: true,
		Transport:            transport,
		Routes: []credproxy.Route{{
			Path:     "/env",
			Provider: &fakeProvider{inj: &credproxy.Injection{BodyReplace: body}},
		}},
	}))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	recorder := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/env/", nil))
	if recorder.Code != http.StatusOK || string(recorder.Body.Bytes()) != string(body) {
		t.Fatalf("status=%d body=%q", recorder.Code, recorder.Body.String())
	}
	if transport.lastRequest() != nil {
		t.Fatal("body_replace route reached the upstream transport")
	}
}
