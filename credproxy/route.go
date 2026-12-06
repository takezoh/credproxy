package credproxy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"

	"github.com/takezoh/credproxy/core/failure"
)

// maxBodyBuffer is the maximum request-body size buffered for refresh-retry replay.
const maxBodyBuffer = 1 << 20 // 1 MiB

// errNeedsRefresh is a sentinel returned from ReverseProxy.ModifyResponse to trigger
// a credential refresh + retry via ErrorHandler.
var errNeedsRefresh = errors.New("credproxy: upstream returned refresh-triggering status")

// retryStateKey is the context key for per-request retry state.
type retryStateKey struct{}

// retryState carries per-request data needed by the ErrorHandler retry path.
type retryState struct {
	body     []byte
	proxyReq Request
	retried  bool
}

type routeHandler struct {
	cfg      Route
	proxy    *httputil.ReverseProxy
	log      *slog.Logger
	routeLog string
}

func newRouteHandler(cfg Route, log *slog.Logger, transport http.RoundTripper) (*routeHandler, error) {
	h := &routeHandler{
		cfg:      cfg,
		log:      log,
		routeLog: strings.TrimPrefix(cfg.Path, "/"),
	}
	if cfg.Upstream != "" {
		upstream, err := url.Parse(cfg.Upstream)
		if err != nil {
			return nil, err
		}
		h.proxy = &httputil.ReverseProxy{
			Transport: transport,
			Rewrite: func(r *httputil.ProxyRequest) {
				exactPath := r.Out.URL.Path == ""
				r.SetURL(upstream)
				if exactPath {
					// SetURLはempty pathをslashとしてjoinする。exact routeでは
					// configured upstream pathをそのまま保ち、末尾slashを足さない。
					r.Out.URL.Path = upstream.Path
					r.Out.URL.RawPath = upstream.RawPath
				}
				r.Out.Host = upstream.Host
			},
			ModifyResponse: h.modifyResponse,
			ErrorHandler:   h.errorHandler,
		}
	}
	return h, nil
}

func (h *routeHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, ok := h.bufferForRetry(w, r)
	if !ok {
		return
	}
	clientID, _ := r.Context().Value(tokenIDKey{}).(string)
	if len(h.cfg.AllowedClientIDs) > 0 && !clientAllowed(h.cfg.AllowedClientIDs, clientID) {
		h.log.Warn("client not allowed for route", "route", h.routeLog, "client", clientID)
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	proxyReq := requestFor(r, clientID)
	injection, err := h.cfg.Provider.Get(r.Context(), proxyReq)
	if err != nil {
		h.log.Error("provider.Get failed", "route", h.routeLog, "err", err)
		h.writeCredentialError(w, err, "credential error")
		return
	}
	if !h.deliverOrForward(w, r, body, proxyReq, injection) {
		return
	}
}

// bufferForRetry reads the body only when a refresh-retry may need to replay it.
func (h *routeHandler) bufferForRetry(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if len(h.cfg.RefreshOnStatus) == 0 {
		return nil, true
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBuffer+1))
	if err != nil {
		http.Error(w, "request read error", http.StatusBadRequest)
		return nil, false
	}
	// If the body exceeded the limit, forward once without enabling retry.
	if len(body) > maxBodyBuffer {
		r.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(body), r.Body), r.Body}
		return nil, true
	}
	_ = r.Body.Close()
	return body, true
}

func requestFor(r *http.Request, clientID string) Request {
	request := Request{Method: r.Method, Path: r.URL.Path, Host: r.Host}
	if clientID != "" {
		request.Metadata = map[string]string{"token_id": clientID}
	}
	if peer, ok := r.Context().Value(peerCredKey{}).(peerCred); ok && peer.available {
		if request.Metadata == nil {
			request.Metadata = map[string]string{}
		}
		request.Metadata["peer_uid"] = strconv.FormatUint(uint64(peer.UID), 10)
		request.Metadata["peer_pid"] = strconv.FormatInt(int64(peer.PID), 10)
	}
	return request
}

// deliverOrForward writes a synthetic body or forwards the planned request.
// It returns false when the response has already been written.
func (h *routeHandler) deliverOrForward(w http.ResponseWriter, r *http.Request, body []byte, proxyReq Request, injection *Injection) bool {
	switch decideAction(h.cfg, injection) {
	case actReturnBody:
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(injection.BodyReplace)
		return false
	case actNoUpstream:
		http.Error(w, "no upstream configured for route", http.StatusBadGateway)
		return false
	}
	state := &retryState{body: body, proxyReq: proxyReq}
	ctx := context.WithValue(r.Context(), retryStateKey{}, state)
	h.proxy.ServeHTTP(w, applyPlan(r.WithContext(ctx), body, planRequest(h.cfg, injection)))
	return true
}

// modifyResponse inspects the upstream status; if it matches RefreshOnStatus the response
// body is discarded and errNeedsRefresh is returned to trigger ErrorHandler.
// For all other responses the body streams transparently to the client.
func (h *routeHandler) modifyResponse(resp *http.Response) error {
	state, _ := resp.Request.Context().Value(retryStateKey{}).(*retryState)
	if state == nil || state.body == nil || !needsRefresh(h.cfg.RefreshOnStatus, resp.StatusCode) {
		return nil
	}
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(nil))
	return errNeedsRefresh
}

// errorHandler handles ReverseProxy errors, including the errNeedsRefresh sentinel.
func (h *routeHandler) errorHandler(w http.ResponseWriter, r *http.Request, err error) {
	if !errors.Is(err, errNeedsRefresh) {
		h.log.Error("proxy error", "route", h.routeLog, "err", err)
		http.Error(w, "upstream error", http.StatusBadGateway)
		return
	}

	state, _ := r.Context().Value(retryStateKey{}).(*retryState)
	if state == nil || state.retried {
		h.log.Warn("upstream auth failure after refresh", "route", h.routeLog)
		http.Error(w, "upstream auth failure after refresh", http.StatusBadGateway)
		return
	}

	refreshInj, err := h.cfg.Provider.Refresh(r.Context(), state.proxyReq)
	if err != nil {
		h.log.Error("provider.Refresh failed", "route", h.routeLog, "err", err)
		h.writeCredentialError(w, err, "credential refresh error")
		return
	}

	switch decideAction(h.cfg, refreshInj) {
	case actReturnBody:
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(refreshInj.BodyReplace)
		return
	case actNoUpstream:
		http.Error(w, "no upstream configured for route", http.StatusBadGateway)
		return
	}

	state.retried = true
	req := applyPlan(r, state.body, planRequest(h.cfg, refreshInj))
	h.proxy.ServeHTTP(w, req)
}

// writeCredentialError reports a Provider failure to the client. Only the
// machine-readable reason of a ReasonError crosses the boundary as a structured
// body; every other detail (hook stderr, wrapped errors) stays in server logs so
// that a misbehaving hook cannot leak secrets through the client-facing response.
func (h *routeHandler) writeCredentialError(w http.ResponseWriter, err error, fallback string) {
	reason := failure.Reason(err)
	if reason == "" {
		reason = "resolve_failed"
	}
	// The client keeps its own record; this line is the server-side half, so the
	// two can be matched when a provider answers 401 upstream.
	slog.Warn("credproxy: credential request failed", "route", h.routeLog, "reason", reason)
	response := failure.ClientResponseFor(h.routeLog, fallback, err)
	w.Header().Set("Content-Type", response.ContentType)
	w.WriteHeader(response.Status)
	_, _ = w.Write(response.Body)
}

// applyPlan returns a clone of r with the requestPlan mutations applied.
func applyPlan(r *http.Request, body []byte, p requestPlan) *http.Request {
	req := r.Clone(r.Context())
	if body != nil {
		req.Body = io.NopCloser(bytes.NewReader(body))
		req.ContentLength = int64(len(body))
	}
	for _, k := range p.DeleteHeaders {
		req.Header.Del(k)
	}
	for k, v := range p.SetHeaders {
		req.Header.Set(k, v)
	}
	for k, v := range p.MergeHeaders {
		req.Header.Set(k, mergeCSV(req.Header.Get(k), v))
	}
	if len(p.Query) > 0 {
		q := req.URL.Query()
		for k, v := range p.Query {
			q.Set(k, v)
		}
		req.URL.RawQuery = q.Encode()
	}
	return req
}
