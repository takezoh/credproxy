package failure_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/takezoh/credproxy/core/failure"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want failure.Kind
	}{
		{"nil", nil, failure.KindUnknown},
		{"provider", failure.New(failure.KindProvider, "provider", errors.New("down")), failure.KindProvider},
		{"empty", failure.New(failure.KindEmpty, "provider", nil), failure.KindEmpty},
		{"malformed", failure.New(failure.KindMalformed, "provider", errors.New("json")), failure.KindMalformed},
		{"timeout", fmt.Errorf("resolve: %w", context.DeadlineExceeded), failure.KindTimeout},
		{"auth", failure.New(failure.KindAuth, "provider", nil), failure.KindAuth},
		{"busy", failure.New(failure.KindBusy, "provider", nil), failure.KindBusy},
		{"reason only", &failure.ReasonError{Reason: "op_rate_limited"}, failure.KindProvider},
		{"plain", errors.New("unknown"), failure.KindProvider},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := failure.Classify(tc.err); got != tc.want {
				t.Errorf("Classify = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestReason(t *testing.T) {
	if got := failure.Reason(failure.New(failure.KindAuth, "provider", nil).WithReason("op_token_invalid")); got != "op_token_invalid" {
		t.Errorf("Reason = %q", got)
	}
	if got := failure.Reason(&failure.ReasonError{Reason: "hook_reason"}); got != "hook_reason" {
		t.Errorf("Reason = %q", got)
	}
	if got := failure.Reason(errors.New("plain")); got != "" {
		t.Errorf("Reason = %q, want empty", got)
	}
}

func TestClientResponseForReason(t *testing.T) {
	err := &failure.ReasonError{Reason: "op_rate_limited", Err: errors.New("sensitive-blob")}
	response := failure.ClientResponseFor("api", "credential error", err)
	if response.Status != 502 || response.ContentType != "application/json" {
		t.Fatalf("response = %+v", response)
	}
	body := string(response.Body)
	for _, required := range []string{`"error":"credential_unavailable"`, `"route":"api"`, `"reason":"op_rate_limited"`} {
		if !strings.Contains(body, required) {
			t.Errorf("body %q does not contain %q", body, required)
		}
	}
	if strings.Contains(body, "sensitive-blob") {
		t.Errorf("body leaked wrapped detail: %q", body)
	}
}

func TestClientResponseForPlainError(t *testing.T) {
	response := failure.ClientResponseFor("api", "credential error", errors.New("sensitive-blob"))
	if response.Status != 502 || response.ContentType != "text/plain; charset=utf-8" {
		t.Fatalf("response = %+v", response)
	}
	if string(response.Body) != "credential error\n" {
		t.Errorf("body = %q", response.Body)
	}
	if strings.Contains(string(response.Body), "sensitive-blob") {
		t.Errorf("body leaked detail: %q", response.Body)
	}
}

func TestSafeSummaryDoesNotIncludeDetail(t *testing.T) {
	err := failure.New(failure.KindMalformed, "hook", errors.New("sensitive-blob"))
	summary := failure.SafeSummary(err)
	if strings.Contains(summary, "sensitive-blob") {
		t.Errorf("SafeSummary leaked detail: %q", summary)
	}
	if failure.SafeSummary(nil) != "none" {
		t.Errorf("SafeSummary(nil) = %q", failure.SafeSummary(nil))
	}
}
