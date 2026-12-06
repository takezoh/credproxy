package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sort"
	"strings"
	"time"
)

// maxRouteListResponse bounds the /_routes body read into memory.
const maxRouteListResponse = 1 << 16 // 64 KiB

// routeListPath is the broker's reserved route-discovery endpoint.
const routeListPath = "_routes"

// envCmd implements "credproxy env": fetch every broker route that serves an
// env map and print it as shell exports (or JSON). It exists so that adding a
// credential is a route definition on the daemon side and nothing else — the
// consumer stays the single fixed line `eval "$(credproxy env)"`, with no
// per-key snippet to write, and route discovery replaces the hardcoded name.
//
// It degrades quietly by design: a missing or unreachable broker prints nothing
// on stdout and exits 0, because this runs in shell startup and a broken
// eval would cost the user their shell, not just their credentials.
func envCmd(args []string) error {
	return runEnvCmd(args, os.Stdout, os.Stderr)
}

// routeList collects a repeatable --route flag.
type routeList []string

type envOptions struct {
	socket           string
	serverExecutable string
	tokenFile        string
	format           string
	strict           bool
	timeout          time.Duration
	routes           routeList
}

func (r *routeList) String() string { return strings.Join(*r, ",") }

func (r *routeList) Set(v string) error {
	*r = append(*r, v)
	return nil
}

func runEnvCmd(args []string, stdout, stderr io.Writer) error {
	options, err := parseEnvOptions(args, stderr)
	if err != nil {
		return err
	}
	endpoint, expectedExe, err := brokerTarget(options.socket, options.serverExecutable)
	if err != nil {
		return err
	}
	token, ok := loadBrokerToken(options.tokenFile, stderr)
	if !ok {
		if options.strict {
			return fmt.Errorf("broker token unavailable")
		}
		return nil
	}
	start := time.Now()
	ctx, stop := signal.NotifyContext(context.Background(), commandSignals()...)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, options.timeout)
	defer cancel()
	// The daemon may be restarting. Waiting here turns that into latency
	// instead of a failed request: losing the in-memory cache is not an outage.
	if err := waitForBrokerEndpoint(ctx, endpoint); err != nil {
		recordFailure("daemon_unavailable", time.Since(start))
		return unavailableBroker(options, endpoint, err, stderr)
	}
	if err := fetchSelectedRoutes(ctx, options, endpoint, expectedExe, token, stdout, stderr); err != nil {
		reason := failureReason(err)
		recordFailure(reason, time.Since(start))
		return fmt.Errorf("%s: %w", reason, err)
	}
	return nil
}

func parseEnvOptions(args []string, stderr io.Writer) (envOptions, error) {
	fs := flag.NewFlagSet("env", flag.ContinueOnError)
	fs.SetOutput(stderr)
	socket := fs.String("socket", "", "credproxyd Unix socket or named-pipe endpoint")
	serverExecutable := fs.String("server-executable", "", "expected protected credproxyd executable on Windows")
	tokenFile := fs.String("token-file", "", "file containing the bearer token (optional)")
	format := fs.String("format", "sh", "output format: sh, json or value")
	strict := fs.Bool("strict", false, "fail if the broker or any selected env route is unavailable")
	timeoutSec := fs.Int("timeout-sec", 10, "broker request timeout in seconds")
	var routes routeList
	fs.Var(&routes, "route", "broker route to fetch (repeatable; default: every env-serving route)")

	if err := fs.Parse(args); err != nil {
		return envOptions{}, err
	}
	if *format != "sh" && *format != "json" && *format != "value" {
		return envOptions{}, fmt.Errorf("--format must be sh, json or value")
	}
	// The sandbox cuts a command source at 30s and the daemon resolves inside its
	// own (<=9s) budget, so the client must sit between the two.
	if *timeoutSec < 1 || *timeoutSec > 25 {
		return envOptions{}, fmt.Errorf("--timeout-sec must be 1..25")
	}
	// A single-value caller reads stdout as the credential itself, so the quiet
	// shell-startup behavior (empty stdout, exit 0) would hand it an empty
	// secret. Failures must reach it as an error instead.
	if *format == "value" {
		*strict = true
	}
	for _, r := range routes {
		if !validRouteName(r) {
			return envOptions{}, fmt.Errorf("--route must match [a-z0-9_-]+")
		}
	}
	return envOptions{
		socket: *socket, serverExecutable: *serverExecutable, tokenFile: *tokenFile,
		format: *format, strict: *strict, timeout: time.Duration(*timeoutSec) * time.Second,
		routes: routes,
	}, nil
}

// waitForBrokerEndpoint waits for the broker endpoint to appear, so a client
// that runs while the daemon restarts is delayed instead of failed. The
// caller's context bounds the wait.
func waitForBrokerEndpoint(ctx context.Context, endpoint string) error {
	err := brokerEndpointReady(endpoint)
	for err != nil {
		select {
		case <-ctx.Done():
			return err
		case <-time.After(25 * time.Millisecond):
		}
		err = brokerEndpointReady(endpoint)
	}
	return nil
}

func brokerTarget(socket, serverExecutable string) (string, string, error) {
	endpoint := socket
	if endpoint == "" {
		defaultEndpoint, err := defaultBrokerEndpoint()
		if err != nil {
			return "", "", fmt.Errorf("broker endpoint: %w", err)
		}
		endpoint = defaultEndpoint
	}
	expectedExe, err := expectedServerExecutable(serverExecutable)
	if err != nil {
		return "", "", fmt.Errorf("expected server executable: %w", err)
	}
	return endpoint, expectedExe, nil
}

func unavailableBroker(options envOptions, endpoint string, err error, stderr io.Writer) error {
	if options.strict {
		return fmt.Errorf("daemon_unavailable: broker endpoint %s: %w", endpoint, err)
	}
	fmt.Fprintf(stderr, "credproxy env: broker endpoint unavailable (%s); no variables exported\n", endpoint)
	return nil
}

func fetchSelectedRoutes(ctx context.Context, options envOptions, endpoint, expectedExe, token string, stdout, stderr io.Writer) error {
	if len(options.routes) == 0 {
		discovered, err := fetchRouteNames(ctx, endpoint, expectedExe, token, options.timeout, stderr)
		if err != nil {
			if options.strict {
				return fmt.Errorf("route discovery: %w", err)
			}
			fmt.Fprintf(stderr, "credproxy env: route discovery failed: %v\n", err)
			return nil
		}
		options.routes = discovered
	}

	if options.strict {
		env, err := collectRouteEnvStrict(ctx, endpoint, expectedExe, token, options.timeout, options.routes)
		if err != nil {
			return err
		}
		return writeEnv(stdout, stderr, options.format, env)
	}
	env := collectRouteEnv(ctx, endpoint, expectedExe, token, options.timeout, options.routes, stderr)
	return writeEnv(stdout, stderr, options.format, env)
}

func collectRouteEnvStrict(ctx context.Context, endpoint, expectedExe, token string, timeout time.Duration, routes []string) (map[string]string, error) {
	merged := make(map[string]string)
	for _, route := range routes {
		values, err := fetchRouteEnv(ctx, endpoint, expectedExe, route, token, timeout)
		if err != nil {
			return nil, fmt.Errorf("route %s: %w", route, err)
		}
		if values == nil {
			return nil, fmt.Errorf("route %s does not serve env", route)
		}
		for name, value := range values {
			merged[name] = value
		}
	}
	return merged, nil
}

// loadBrokerToken reads the bearer token file. A file that does not exist is
// treated as "broker not installed here" (quiet, no output) rather than an
// error, for the same reason an absent socket is: this runs in shell startup.
// ok=false means the caller should exit 0 without exporting anything.
func loadBrokerToken(path string, stderr io.Writer) (token string, ok bool) {
	if path == "" {
		return "", true
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(stderr, "credproxy env: token file unavailable (%s); no variables exported\n", path)
		} else {
			fmt.Fprintf(stderr, "credproxy env: token file: %v\n", err)
		}
		return "", false
	}
	return strings.TrimSpace(string(data)), true
}

// fetchRouteNames asks the broker which routes it can answer locally. Names the
// broker reports that a client could not address are dropped here rather than
// sent back as a URL component.
func fetchRouteNames(ctx context.Context, endpoint, expectedExe, token string, timeout time.Duration, stderr io.Writer) ([]string, error) {
	resp, err := brokerGet(ctx, endpoint, expectedExe, routeListPath, token, timeout)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	var out struct {
		Routes []string `json:"routes"`
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, maxRouteListResponse))
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("broker response: %w", err)
	}

	names := make([]string, 0, len(out.Routes))
	for _, n := range out.Routes {
		if !validRouteName(n) {
			fmt.Fprintf(stderr, "credproxy env: skipping unaddressable route name\n")
			continue
		}
		names = append(names, n)
	}
	sort.Strings(names)
	return names, nil
}

// collectRouteEnv resolves each route and merges the results. One route's
// failure must not cost the user every other credential, so a failing route is
// reported by name and reason only — never by value — and the rest continue.
func collectRouteEnv(ctx context.Context, endpoint, expectedExe, token string, timeout time.Duration, routes []string, stderr io.Writer) map[string]string {
	merged := make(map[string]string)
	origin := make(map[string]string)
	for _, route := range routes {
		env, err := fetchRouteEnv(ctx, endpoint, expectedExe, route, token, timeout)
		if err != nil {
			fmt.Fprintf(stderr, "credproxy env: route %s: %v\n", route, err)
			continue
		}
		// A route with no "env" key serves some other credential shape; it is
		// not an error, just not an env source.
		for name, value := range env {
			if prev, dup := origin[name]; dup {
				fmt.Fprintf(stderr, "credproxy env: %s from route %s overrides route %s\n", name, route, prev)
			}
			merged[name] = value
			origin[name] = route
		}
	}
	return merged
}

// writeEnv prints the merged map. Values reach stdout and nowhere else: not
// argv, not the log, not a diagnostic.
func writeEnv(stdout, stderr io.Writer, format string, env map[string]string) error {
	if format == "value" {
		return writeValue(stdout, env)
	}
	if format == "json" {
		return json.NewEncoder(stdout).Encode(struct {
			Env map[string]string `json:"env"`
		}{Env: env})
	}

	names := make([]string, 0, len(env))
	for name := range env {
		if !validEnvName(name) {
			fmt.Fprintf(stderr, "credproxy env: skipping variable with an unusable name\n")
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if _, err := fmt.Fprintf(stdout, "export %s=%s\n", name, shellQuote(env[name])); err != nil {
			return err
		}
	}
	return nil
}

// writeValue prints the value of the one selected variable, raw. A caller such
// as a sandbox credential command reads stdout as the secret, so selecting the
// wrong number of variables or printing an empty value is an error, not output.
func writeValue(stdout io.Writer, env map[string]string) error {
	if len(env) != 1 {
		return fmt.Errorf("--format value needs exactly one variable, got %d; select one --route", len(env))
	}
	for name, value := range env {
		if value == "" {
			return fmt.Errorf("route returned an empty value for %s", name)
		}
		if _, err := fmt.Fprintln(stdout, value); err != nil {
			return err
		}
	}
	return nil
}

// validEnvName restricts what may be emitted as a shell assignment. The broker
// side is trusted for values but the name becomes shell syntax, so anything
// that is not a plain identifier is dropped rather than quoted.
func validEnvName(s string) bool {
	if s == "" {
		return false
	}
	for i, c := range s {
		alpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
		if alpha || (i > 0 && c >= '0' && c <= '9') {
			continue
		}
		return false
	}
	return true
}

// shellQuote renders v as a single-quoted shell word. Inside single quotes the
// shell interprets nothing, so newlines, spaces, $(...), backticks and
// backslashes survive eval verbatim. An embedded single quote cannot be escaped
// inside that region, so it is emitted by closing the quoted region, adding a
// backslash-escaped quote, and reopening the region.
func shellQuote(v string) string {
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}
