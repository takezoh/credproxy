package credproxy_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/takezoh/credproxy/credproxy"
)

type fakeAddr string

func (a fakeAddr) Network() string { return "fake" }
func (a fakeAddr) String() string  { return string(a) }

type fakeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newFakeListener() *fakeListener {
	return &fakeListener{conns: make(chan net.Conn), closed: make(chan struct{})}
}

func (l *fakeListener) Accept() (net.Conn, error) {
	select {
	case <-l.closed:
		return nil, net.ErrClosed
	case conn := <-l.conns:
		return conn, nil
	}
}

func (l *fakeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *fakeListener) Addr() net.Addr { return fakeAddr("fake:0") }

type fakeListeners struct {
	listener *fakeListener
}

func (f *fakeListeners) TCP(string) (net.Listener, error) { return f.listener, nil }
func (f *fakeListeners) Unix(string, os.FileMode) (net.Listener, error) {
	return f.listener, nil
}
func (f *fakeListeners) Pipe(string, string) (net.Listener, error) { return f.listener, nil }

func rawHTTPGet(t *testing.T, conn net.Conn) (*http.Response, string) {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, "http://fake/api/", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := request.Write(conn); err != nil {
		t.Fatalf("write request: %v", err)
	}
	response, err := http.ReadResponse(bufio.NewReader(conn), request)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	response.Body.Close()
	return response, string(body)
}

func TestServerUsesInjectedListenerAndStops(t *testing.T) {
	listeners := &fakeListeners{listener: newFakeListener()}
	srv, err := credproxy.New(credproxy.ServerConfig{
		ListenTCP:            "fake:0",
		AllowUnauthenticated: true,
		Listeners:            listeners,
		Routes: []credproxy.Route{{
			Path:     "/api",
			Provider: &fakeProvider{inj: &credproxy.Injection{BodyReplace: []byte(`{"ok":true}`)}},
		}},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()

	serverConn, clientConn := net.Pipe()
	listeners.listener.conns <- serverConn
	response, body := rawHTTPGet(t, clientConn)
	clientConn.Close()
	if response.StatusCode != http.StatusOK || !strings.Contains(body, "ok") {
		t.Fatalf("status=%d body=%q", response.StatusCode, body)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil && err != context.Canceled {
			t.Fatalf("Run = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop after context cancellation")
	}
	select {
	case <-listeners.listener.closed:
	default:
		t.Fatal("listener was not closed")
	}
}

func TestServerHandlesConcurrentConnections(t *testing.T) {
	listeners := &fakeListeners{listener: newFakeListener()}
	srv, err := credproxy.New(credproxy.ServerConfig{
		ListenTCP:            "fake:0",
		AllowUnauthenticated: true,
		Listeners:            listeners,
		Routes: []credproxy.Route{{
			Path:     "/api",
			Provider: &fakeProvider{inj: &credproxy.Injection{BodyReplace: []byte(`{"ok":true}`)}},
		}},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.Run(ctx) }()

	const concurrent = 8
	var wait sync.WaitGroup
	errs := make(chan error, concurrent)
	for i := 0; i < concurrent; i++ {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			if err := concurrentRequest(listeners.listener, index); err != nil {
				errs <- err
			}
		}(i)
	}
	wait.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent request: %v", err)
	}
}

func concurrentRequest(listener *fakeListener, index int) error {
	serverConn, clientConn := net.Pipe()
	listener.conns <- serverConn
	defer clientConn.Close()
	request, err := http.NewRequest(http.MethodGet, fmt.Sprintf("http://fake/api/%d", index), nil)
	if err != nil {
		return err
	}
	if err := request.Write(clientConn); err != nil {
		return err
	}
	response, err := http.ReadResponse(bufio.NewReader(clientConn), request)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", response.StatusCode)
	}
	return nil
}
