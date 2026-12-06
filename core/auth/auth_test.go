package auth_test

import (
	"testing"

	"github.com/takezoh/credproxy/core/auth"
)

func TestExtractBearer(t *testing.T) {
	cases := []struct {
		name      string
		values    []string
		wantToken string
		wantOK    bool
	}{
		{"valid", []string{"Bearer mytoken"}, "mytoken", true},
		{"valid lowercase scheme", []string{"bearer mytoken"}, "mytoken", true},
		{"valid mixed case", []string{"BEARER mytoken"}, "mytoken", true},
		{"token with spaces trimmed", []string{"Bearer  tok "}, "tok", true},
		{"empty header list", []string{}, "", false},
		{"multiple values", []string{"Bearer a", "Bearer b"}, "", false},
		{"no bearer prefix", []string{"Basic dXNlcjpwYXNz"}, "", false},
		{"bare token no scheme", []string{"mytoken"}, "", false},
		{"bearer only no token", []string{"Bearer "}, "", false},
		{"bearer with only spaces", []string{"Bearer   "}, "", false},
		{"empty string", []string{""}, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := auth.ExtractBearer(tc.values)
			if ok != tc.wantOK || got != tc.wantToken {
				t.Errorf("ExtractBearer(%v) = (%q, %v), want (%q, %v)", tc.values, got, ok, tc.wantToken, tc.wantOK)
			}
		})
	}
}

func TestClientAllowed(t *testing.T) {
	cases := []struct {
		allowed []string
		id      string
		want    bool
	}{
		{nil, "any", true},
		{[]string{"a"}, "a", true},
		{[]string{"a"}, "b", false},
		{[]string{"a"}, "", false},
	}
	for _, tc := range cases {
		if got := auth.ClientAllowed(tc.allowed, tc.id); got != tc.want {
			t.Errorf("ClientAllowed(%v, %q) = %v, want %v", tc.allowed, tc.id, got, tc.want)
		}
	}
}

func TestMatchToken(t *testing.T) {
	tokens := []auth.Token{
		{Value: []byte("alpha"), ID: "id-alpha"},
		{Value: []byte("beta"), ID: "id-beta"},
	}
	cases := []struct {
		presented []byte
		wantID    string
		wantOK    bool
	}{
		{[]byte("alpha"), "id-alpha", true},
		{[]byte("beta"), "id-beta", true},
		{[]byte("gamma"), "", false},
		{[]byte(""), "", false},
		{[]byte("alph"), "", false},
		{[]byte("alphax"), "", false},
	}
	for _, tc := range cases {
		gotID, gotOK := auth.MatchToken(tokens, tc.presented)
		if gotOK != tc.wantOK || gotID != tc.wantID {
			t.Errorf("MatchToken(%q) = (%q, %v), want (%q, %v)", tc.presented, gotID, gotOK, tc.wantID, tc.wantOK)
		}
	}
}
