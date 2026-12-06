package gcloudcli

import (
	"cmp"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/takezoh/credproxy/adapter/process"
	"github.com/takezoh/credproxy/core/failure"
	"github.com/takezoh/credproxy/port"
)

const (
	metadataTokenPath   = "/computeMetadata/v1/instance/service-accounts/default/token"
	metadataEmailPath   = "/computeMetadata/v1/instance/service-accounts/default/email"
	metadataScopesPath  = "/computeMetadata/v1/instance/service-accounts/default/scopes"
	metadataProjectPath = "/computeMetadata/v1/project/project-id"

	metadataSABase        = "/computeMetadata/v1/instance/service-accounts/"
	metadataSADefault     = "default"
	metadataTokenSuffix   = "/token"
	metadataEmailSuffix   = "/email"
	metadataScopesSuffix  = "/scopes"
	metadataFlavor        = "Google"
	metadataCloudPlatform = "https://www.googleapis.com/auth/cloud-platform"
)

type serviceAccountInfo struct {
	Aliases []string `json:"aliases"`
	Email   string   `json:"email"`
	Scopes  []string `json:"scopes"`
}

type tokenResponse struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int    `json:"expires_in"`
	TokenType   string `json:"token_type"`
}

// metadataHandler returns an http.Handler that emulates the GCE metadata server.
// After each successful token-fetch response, materialize (if non-nil) is invoked
// asynchronously so gcloud CLI's auth/access_token_file stays current. The HTTP
// response itself reflects only the token fetch outcome — file-write success is
// observed via materialize's error path and the periodic refresh sweep, not the
// endpoint (see adr-20260715-credproxy-metadata-handler-async-materialize).
func metadataHandler(account, serviceAccount, project string, materialize func(context.Context) error) http.Handler {
	return metadataHandlerWithToken(account, serviceAccount, project, materialize, gcpPrintAccessToken)
}

type tokenFunc func(context.Context, string, string) (string, error)

func metadataHandlerWithToken(account, serviceAccount, project string, materialize func(context.Context) error, accessToken tokenFunc) http.Handler {
	mux := http.NewServeMux()
	principal := cmp.Or(serviceAccount, account)

	mux.HandleFunc("/", serveMetadataDir("/", "0.1/\ncomputeMetadata/\n"))
	mux.HandleFunc("/computeMetadata/", serveMetadataDir("/computeMetadata/", "v1/\n"))
	mux.HandleFunc("/computeMetadata/v1/", serveMetadataDir("/computeMetadata/v1/", "instance/\nproject/\n"))

	for _, segment := range saSegments(principal) {
		registerServiceAccount(mux, segment, principal, account, serviceAccount, materialize, accessToken)
	}
	mux.HandleFunc(metadataProjectPath, func(w http.ResponseWriter, r *http.Request) {
		if !checkFlavor(w, r) {
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		w.Write([]byte(project)) //nolint:errcheck
	})
	return mux
}

func registerServiceAccount(mux *http.ServeMux, segment, principal, account, serviceAccount string, materialize func(context.Context) error, accessToken tokenFunc) {
	infoPath := metadataSABase + segment + "/"
	mux.HandleFunc(infoPath, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != infoPath {
			http.NotFound(w, r)
			return
		}
		if !checkFlavor(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(serviceAccountInfo{ //nolint:errcheck
			Aliases: []string{metadataSADefault},
			Email:   principal,
			Scopes:  []string{metadataCloudPlatform},
		})
	})
	mux.HandleFunc(metadataSABase+segment+metadataTokenSuffix, func(w http.ResponseWriter, r *http.Request) {
		if !checkFlavor(w, r) {
			return
		}
		token, err := accessToken(r.Context(), account, serviceAccount)
		if err != nil {
			http.Error(w, "token fetch failed", http.StatusInternalServerError)
			return
		}
		materializeAsync(materialize)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(tokenResponse{ //nolint:errcheck
			AccessToken: token,
			ExpiresIn:   1800,
			TokenType:   "Bearer",
		})
	})
	mux.HandleFunc(metadataSABase+segment+metadataEmailSuffix, func(w http.ResponseWriter, r *http.Request) {
		if !checkFlavor(w, r) {
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		w.Write([]byte(principal)) //nolint:errcheck
	})
	mux.HandleFunc(metadataSABase+segment+metadataScopesSuffix, func(w http.ResponseWriter, r *http.Request) {
		if !checkFlavor(w, r) {
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		w.Write([]byte(metadataCloudPlatform)) //nolint:errcheck
	})
}

func materializeAsync(materialize func(context.Context) error) {
	if materialize == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := materialize(ctx); err != nil {
			slog.Warn("gcloudcli: async materialize after metadata token fetch failed", "err", err)
		}
	}()
}

func saSegments(principal string) []string {
	if principal == metadataSADefault || principal == "" {
		return []string{metadataSADefault}
	}
	return []string{metadataSADefault, principal}
}

func serveMetadataDir(path, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path {
			http.NotFound(w, r)
			return
		}
		if !checkFlavor(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/text")
		w.Write([]byte(body)) //nolint:errcheck
	}
}

func checkFlavor(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("Metadata-Flavor") != metadataFlavor {
		http.Error(w, "Missing or invalid Metadata-Flavor header", http.StatusForbidden)
		return false
	}
	w.Header().Set("Metadata-Flavor", metadataFlavor)
	return true
}

func gcpPrintAccessToken(ctx context.Context, account, serviceAccount string) (string, error) {
	return gcpPrintAccessTokenWithRunner(ctx, process.New(), account, serviceAccount)
}

func gcpPrintAccessTokenWithRunner(ctx context.Context, runner port.ProcessRunner, account, serviceAccount string) (string, error) {
	args := buildPrintAccessTokenArgs(account, serviceAccount)
	result, err := runner.Run(ctx, port.Command{Path: "gcloud", Args: args})
	if err != nil {
		return "", classifyGcloudFailure("gcloud print-access-token", result, err)
	}
	token := strings.TrimSpace(string(result.Stdout))
	if token == "" {
		return "", failure.New(failure.KindEmpty, "gcloud print-access-token", nil).WithReason("gcloud_token_empty")
	}
	return token, nil
}

func classifyGcloudFailure(op string, result port.Result, err error) error {
	message := strings.ToLower(string(result.Stderr))
	for _, marker := range []string{"reauthentication", "not logged in", "login", "expired", "credentials"} {
		if strings.Contains(message, marker) {
			return failure.New(failure.KindAuth, op, err).WithReason("gcloud_login_required")
		}
	}
	return failure.New(failure.KindProvider, op, err)
}

// buildPrintAccessTokenArgs returns gcloud args for printing an access token.
// SA mode uses print-access-token + impersonation; user-account mode uses
// application-default print-access-token to obtain an ADC token (audience =
// Google auth library client) accepted by APIs such as Cloud Run RunJob.
func buildPrintAccessTokenArgs(account, serviceAccount string) []string {
	if serviceAccount != "" {
		args := []string{"auth", "print-access-token"}
		if account != "" {
			args = append(args, "--account="+account)
		}
		args = append(args, "--impersonate-service-account="+serviceAccount)
		return args
	}
	return []string{"auth", "application-default", "print-access-token"}
}
