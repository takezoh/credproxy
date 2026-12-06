// Package delivery owns the pure request-shaping and body-shaping decisions
// for credential delivery. It touches no http.Request; the transport adapter
// applies the resulting plan.
package delivery

import (
	"encoding/json"
	"strings"

	"github.com/takezoh/credproxy/core/model"
)

// Action describes what the route handler should do with a resolved Injection.
type Action int

const (
	// ActionForward injects headers/query into the request and forwards upstream.
	ActionForward Action = iota
	// ActionReturnBody returns Injection.BodyReplace directly to the client.
	ActionReturnBody
	// ActionNoUpstream means no upstream is configured and no body replace is set.
	ActionNoUpstream
)

// DecideAction returns the action for a route configuration and injection.
func DecideAction(upstream string, bodyReplace []byte) Action {
	if len(bodyReplace) > 0 {
		return ActionReturnBody
	}
	if upstream == "" {
		return ActionNoUpstream
	}
	return ActionForward
}

// Plan holds the mutations to apply to an outbound request.
type Plan struct {
	SetHeaders    map[string]string
	MergeHeaders  map[string]string
	DeleteHeaders []string
	Query         map[string]string
}

// BuildPlan computes the mutations needed to inject credentials. StripInboundAuth
// removes the client's Authorization header before the injected values are set.
func BuildPlan(stripInboundAuth bool, injection *model.Injection) Plan {
	plan := Plan{
		SetHeaders:   map[string]string{},
		MergeHeaders: map[string]string{},
		Query:        map[string]string{},
	}
	if stripInboundAuth {
		plan.DeleteHeaders = []string{"Authorization"}
	}
	if injection == nil {
		return plan
	}
	for key, value := range injection.Headers {
		plan.SetHeaders[key] = value
	}
	for key, value := range injection.AppendHeaders {
		plan.MergeHeaders[key] = value
	}
	for key, value := range injection.Query {
		plan.Query[key] = value
	}
	return plan
}

// HeaderInjection returns a header map for a single delivered credential.
func HeaderInjection(header, prefix, value string) map[string]string {
	return map[string]string{header: prefix + value}
}

// EnvBody encodes an env delivery as the documented {"env":{...}} body.
func EnvBody(values map[string]string) ([]byte, error) {
	return json.Marshal(struct {
		Env map[string]string `json:"env"`
	}{Env: values})
}

// MergeCSV merges add into existing as a comma-separated token list, preserving
// the order of existing tokens and appending only tokens not already present.
// Both arguments may themselves be comma-separated; surrounding spaces are trimmed.
func MergeCSV(existing, add string) string {
	out := make([]string, 0, 4)
	seen := make(map[string]struct{}, 4)
	appendToken := func(token string) {
		token = strings.TrimSpace(token)
		if token == "" {
			return
		}
		if _, duplicate := seen[token]; duplicate {
			return
		}
		seen[token] = struct{}{}
		out = append(out, token)
	}
	for _, token := range strings.Split(existing, ",") {
		appendToken(token)
	}
	for _, token := range strings.Split(add, ",") {
		appendToken(token)
	}
	return strings.Join(out, ", ")
}

// NeedsRefresh reports whether status is listed in refreshOn.
func NeedsRefresh(refreshOn []int, status int) bool {
	for _, candidate := range refreshOn {
		if candidate == status {
			return true
		}
	}
	return false
}
