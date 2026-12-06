# credproxy

Brokers credentials to sandboxed agent processes (Docker containers, VMs) so they never hold secrets directly. Routes either inject auth headers into proxied requests, or serve a synthetic body that emulates a credential endpoint (e.g. AWS ECS).

Also ships as `credproxyd` — a standalone shared daemon for hook-script-based providers.

## Library Usage

```go
import "github.com/takezoh/credproxy/credproxy"

srv, err := credproxy.New(credproxy.ServerConfig{
    ListenTCP:  "127.0.0.1:0",          // ephemeral port
    AuthTokens: []credproxy.TokenAuth{{Token: myBearerToken, ID: "my-client"}},
    Routes: []credproxy.Route{
        {
            Path:             "/anthropic",
            Upstream:         "https://api.anthropic.com",
            Provider:         myAnthropicProvider,
            RefreshOnStatus:  []int{401},
            StripInboundAuth: true,
        },
        {
            Path:     "/aws-credentials",
            Provider: myAWSSSOProvider, // uses BodyReplace, no upstream
        },
    },
})
addr := srv.Addr() // "127.0.0.1:PORT" — resolved immediately after New()
go srv.Run(ctx)    // blocks until ctx is cancelled
```

## Provider Interface

```go
type Provider interface {
    Get(ctx context.Context, req Request) (*Injection, error)
    Refresh(ctx context.Context, req Request) (*Injection, error)
}
```

`Get` is called for every request (cache internally). `Refresh` is called when the upstream returns a status in `RefreshOnStatus`; the request is then retried once.

`Injection.BodyReplace`, when non-nil, is returned directly to the client without upstream forwarding (useful for credential endpoint emulation, e.g. AWS ECS credential provider).

## Store Interface

```go
type Store interface {
    Load(ctx context.Context, key string) ([]byte, error)
    Save(ctx context.Context, key string, data []byte) error
}
```

`FileStore` is provided:

```go
import "github.com/takezoh/credproxy/credproxy/store"

s := store.NewFileStore("~/.mytool/credentials", 0) // mode 0600 enforced
```

## Container Providers

For agents running in containers, `container.Provider` abstracts the per-launch contribution of env vars and bind-mounts a credential backend needs. Pre-built implementations live under `providers/`:

```go
import (
    "github.com/takezoh/credproxy/container"
    "github.com/takezoh/credproxy/providers/awssso"
    "github.com/takezoh/credproxy/providers/gcloudcli"
    "github.com/takezoh/credproxy/providers/sshagent"
)

type Provider interface {
    Name() string
    Init() error                       // create host-side directories etc.
    Routes() []credproxy.Route         // HTTP routes to register on the proxy (may be nil)
    ContainerSpec(ctx, projectPath) (container.Spec, error)
}
```

Each provider is constructed from a typed `Config` plus caller-supplied callbacks (project allowlists, token providers). Providers contain no caller-specific concepts and can be used independently of the proxy server.

| Provider | Mechanism |
|---|---|
| [`providers/awssso`](providers/awssso/README.md) | HTTP route serving `credential_process` JSON via the proxy |
| [`providers/gcloudcli`](providers/gcloudcli/README.md) | Synthetic `CLOUDSDK_CONFIG` directory + bind-mounted access token |
| [`providers/sshagent`](providers/sshagent/README.md) | Per-project ephemeral `ssh-agent` with bind-mounted socket |

---

## credproxyd — Shared Daemon

`credproxyd` is a standalone daemon that uses `ScriptProvider` to delegate credential operations to external hook scripts. Providers are configured via `~/.config/credproxyd/config.toml` — no recompilation required.

### Quick Start

```sh
bash install.sh   # builds and installs credproxyd + credproxy to ~/.local/bin
```

`install.sh` builds both executables from this checkout and places them on the
user PATH (`$HOME/.local/bin`, override with `BINDIR=/some/dir`). It only installs
credproxy's own binaries; config, hooks, and the service are owned by the
consuming environment. `make install` is a thin alias for `bash install.sh`.

On Windows, run `.\install.ps1` from PowerShell. It builds `credproxyd.exe` and
`credproxy.exe` into `$env:USERPROFILE\.local\bin` (override with `$env:BINDIR`);
config, hooks, and services remain owned by the consuming environment.
`credproxyd.exe` is built without a console (`-H=windowsgui`) so that a logon task
does not show a window that stops the daemon when it is closed; it starts every
helper process without a window as well. It has no stderr, so pass
`--log-file <path>` to keep its logs. `credproxy.exe` stays a console program.

Configure:

```sh
mkdir -p ~/.config/credproxyd/hooks
cp hooks/*.sh ~/.config/credproxyd/hooks/
chmod +x ~/.config/credproxyd/hooks/*.sh

openssl rand -hex 32 > ~/.config/credproxyd/token
chmod 600 ~/.config/credproxyd/token
```

Create `~/.config/credproxyd/config.toml`:

```toml
listen_tcp      = "127.0.0.1:9787"
auth_tokens_file = "~/.config/credproxyd/token"

# Daemon-wide and required. Both apply to every route.
# resolve_timeout_sec (1..9) bounds one provider resolution; a sandbox's command
# source is cut at 30s and the client waits 10s by default, so the daemon must
# finish inside the shorter wait. max_stale_sec (0..86400) is how long an
# expired value may still be served after a failed refresh; 0 never serves one.
resolve_timeout_sec = 5
max_stale_sec       = 0

# Required. How many provider resolutions may run at once across all routes;
# a burst of expiries cannot stampede the provider. 1..32.
max_concurrent_resolutions = 4

[[route]]
path                = "/anthropic"
upstream            = "https://api.anthropic.com"
credential_command  = ["bash", "-c", "exec ${HOME}/.config/credproxyd/hooks/anthropic-get.sh"]
refresh_command     = ["bash", "-c", "exec ${HOME}/.config/credproxyd/hooks/anthropic-refresh.sh"]
refresh_on_status   = [401]
hook_timeout_sec    = 10
strip_inbound_auth  = true

[[route]]
path               = "/aws-credentials"
credential_command = ["bash", "-c", "exec ${HOME}/.config/credproxyd/hooks/aws-sso-get.sh"]
hook_timeout_sec   = 10
```

#### Native Windows transport

Windows uses a local named pipe. When `listen_tcp`, `listen_unix`, and
`listen_pipe` are all unset, the daemon selects
`\\.\pipe\credproxyd-broker-<current SID>`. Set `listen_pipe` to choose a
different endpoint. The pipe DACL grants its owner SID and SYSTEM; the listener
rejects remote clients, refuses an occupied first instance, and admits a client
only after reading its impersonated token SID. `require_peer_sid` optionally
specifies the permitted client SID and is valid only with a pipe-only listener.
`RequireSamePeerUID` remains a Unix-socket policy.

The admin refresh endpoint uses a separate SID-scoped pipe. `credproxy env`,
`exec`, and `refresh` use the matching per-user defaults. Before sending an HTTP
request, Windows clients verify that the pipe server token SID matches the
current user, then compare the running image file identity with the protected
managed `credproxyd.exe` path. The image owner may be the current user, SYSTEM,
Administrators, or TrustedInstaller; other DACL principals may have only read
and execute access. This file-integrity policy is separate from the current-user
server identity check, so machine-managed installations remain usable.
`--server-executable` overrides the adjacent-binary default. A mismatched or
unverifiable server receives no request bytes.

For Windows 1Password service-account tokens, the token file and its parent and
grandparent directories must be owned by the current SID and have an effective
DACL granting access only to that SID and SYSTEM. Reparse components are
rejected, and the token is read from the validated, held file handle. Unix
continues to require its existing 0700 directories and 0600 token file.

#### Per-route client restriction

The tokens file may name each client as `<id>=<token>` (one per line; bare
lines stay unnamed and get positional ids `token-0`, `token-1`, …). A route can
then be restricted to specific clients with `allowed_client_ids`; other
authenticated clients get 403. Every referenced id must exist as a named token
or the daemon refuses to start.

```toml
[[route]]
path               = "/anthropic"
upstream           = "https://api.anthropic.com"
credential_command = ["bash", "-c", "exec ${HOME}/.config/credproxyd/hooks/anthropic-get.sh"]
allowed_client_ids = ["ci-runner"]
```

Token id is attribution; `allowed_client_ids` is what turns it into
authorization.

#### Reserved endpoints

`/healthz` (liveness) and `/_routes` (route discovery) belong to the server. A
configured route may not claim either path — the daemon refuses to start rather
than let a config typo silently shadow one.

`/_routes` requires the same authentication as any route and answers with the
routes **this caller** may fetch a credential body from:

```json
{"routes": ["ctx-sync", "grok-x-search"]}
```

Names are paths without the leading slash — the same spelling hooks receive as
`route`. Two kinds of route are omitted: routes with an `upstream` (discovery
must have no side effects, and probing one would send a real request upstream
with a real credential attached) and routes whose `allowed_client_ids` exclude
the caller (the listing states what the caller may fetch, not what exists).

Start:

```sh
# Direct
credproxyd --config ~/.config/credproxyd/config.toml

# Append JSON logs to a file instead of stderr (required on Windows, where the
# daemon has no console). A file over 10 MiB is moved to <path>.1 at startup.
credproxyd --config ~/.config/credproxyd/config.toml --log-file ~/.local/state/credproxyd/credproxyd.log

# systemd
sudo systemctl enable --now credproxyd
```

Test:

```sh
TOKEN=$(cat ~/.config/credproxyd/token)
curl -s http://localhost:9787/healthz           # → ok
curl -H "Authorization: Bearer ${TOKEN}" http://localhost:9787/anthropic/v1/models
```

### Credential cache lifetime

Credential cache lifetime is managed by credproxyd. Each `[[credential]]` can omit
`ttl_sec`; omitted or zero values use the daemon default of 3600 seconds (one hour).
A positive `ttl_sec` overrides that default; negative values are invalid for
non-preloaded credentials. `preload = true` retains its existing preload behavior.

### Hook Protocol

Hooks receive a JSON object on stdin and must write a JSON object to stdout:

**stdin:**
```json
{
  "action": "get",
  "route": "anthropic",
  "request": {"method": "POST", "path": "/v1/messages", "host": "api.anthropic.com"},
  "context": {"client": "my-app", "project_path": "/workspace/foo"}
}
```

**stdout:**
```json
{
  "headers": {"Authorization": "Bearer <access-token>"},
  "append_headers": {"anthropic-beta": "oauth-2025-04-20"},
  "expires_in_sec": 3600
}
```

- `headers` → set on the upstream request, replacing any existing value
- `append_headers` → merged into the existing comma-separated header value (e.g. `anthropic-beta`) instead of overwriting it; useful when the client already sends values for the same header. Tokens already present are not duplicated
- `expires_in_sec > 30` → ScriptProvider caches the response; the hook is not re-executed until TTL expires
- `body_replace` → returned as-is to the client, upstream not contacted
- Non-zero exit → 502 to client

#### Typed failure reasons

A failing hook may classify the failure so the client can distinguish failure
classes (rate limit vs invalid credential vs unreachable) without parsing logs.
Print `reason:<token>` as the **first line of stderr** before exiting non-zero;
the token must match `[a-z0-9_]{1,64}`:

```sh
echo "reason:op_rate_limited" >&2
exit 1
```

The proxy then returns a structured 502 body — `{"error":"credential_unavailable","route":"<route>","reason":"op_rate_limited"}` —
instead of the opaque default. Only the reason token crosses to the client; the
rest of stderr stays in server logs, so a hook cannot leak a secret through this
channel even if it accidentally prints one. stderr without a valid `reason:` line
keeps the opaque 502.

### Reference Hooks

| Script | Provider | Requires |
|---|---|---|
| `hooks/anthropic-get.sh` | Anthropic OAuth | `jq` |
| `hooks/anthropic-refresh.sh` | Anthropic OAuth refresh | `curl`, `jq` |
| `hooks/aws-sso-get.sh` | AWS SSO temporary credentials | `aws` CLI, `jq` |

---

## credproxy run — ad-hoc secret injection

`credproxy run` resolves opaque references in an env-file and injects the real values into a **single subprocess** environment. Follows the `op run --env-file` model.

```sh
credproxy run --env-file .secrets.env -- terraform apply
```

The env-file uses `NAME=ref` format. Lines with comments (`#`) or without `=` are skipped.

```ini
TF_VAR_db_password=op://infra/db/password
TF_VAR_api_key=op://infra/api/key
```

Configure hook in `~/.config/credproxy/config.toml`:

```toml
hook = ["/usr/local/bin/resolve-secret"]
hook_timeout_sec = 15   # default: 10
```

The hook receives one reference per call: `stdin: {"ref":"<ref>"}` → `stdout: {"value":"<secret>","expires_in_sec":N}`.

Resolved values are injected into the subprocess environment only. If resolution fails for any entry, the command is not executed. The subprocess runs via `syscall.Exec` — it replaces the credproxy process entirely, so signals are received directly.

**Note:** `credproxy run` is for bare-host use only (no gate). When running inside a roost devcontainer, the `credproxy` binary on PATH is the roost-provided shim, which routes through the host-side broker that enforces an env-file path allowlist.

## credproxy resolve — resolve env-file refs and print JSON env

`credproxy resolve` resolves the same env-file format as `run` but prints the result as JSON instead of executing a command. Useful for scripts that need the resolved values as structured data.

```sh
credproxy resolve --env-file .secrets.env
# stdout: {"env":{"TF_VAR_db_password":"actual-value","TF_VAR_api_key":"key-value"}}
```

Uses the same `~/.config/credproxy/config.toml` hook configuration as `run`.

**Security:** `resolve` outputs only the entries declared in the env-file. Host environment variables are never included in the output — only the resolved secret values cross the process boundary to the caller. This is the interface used by the roost container broker to resolve secrets on behalf of container-side processes.

## credproxy connect — authenticated broker byte stream

`credproxy connect` relays stdin and stdout over one broker connection. It
copies bytes unchanged and does not interpret HTTP methods, routes, or
consumers. On Windows it validates the connected server SID and protected
`credproxyd.exe`, completes the native pipe handshake, and only then begins
relaying bytes. The verified connection stays open for the whole relay; it is
never replaced by a second connection.

```sh
credproxy connect [--socket ENDPOINT] [--server-executable FILE]
```

With no `--socket`, the command uses the default per-user broker endpoint. A
Windows bridge can launch this command with stdin/stdout pipes and pass
`--server-executable` when the daemon binary is not next to `credproxy`. No
token or secret is passed in command-line arguments. For a one-request HTTP
bridge, send `Connection: close`, keep helper stdin open until response EOF,
then close and wait for the helper. Do not use `communicate(input=...)` as a
write-side half-close signal; Windows named pipes do not support half-close.
HTTP request framing defines request-body EOF while the response continues over
the same verified connection. Persistent bridges can keep the helper alive and
stop it on cancellation.

## credproxy exec — run a command with a broker route's env injected

`credproxy exec` fetches an env map from a running `credproxyd` over a Unix
socket or Windows named pipe and runs a command with those variables injected. Unlike `run`/`resolve`,
the caller cannot name refs or env-files — the only degree of freedom is the
route name, and the route → ref mapping lives on the daemon side.

```sh
credproxy exec --socket "$XDG_RUNTIME_DIR/credproxyd/broker.sock" \
  --route ctx-sync --token-file ~/.config/credproxyd/token -- ctx sync
```

The daemon serves the route via a `body_replace` hook returning
`{"env":{"NAME":"value", ...}}` (the same schema as `resolve`). The values are
injected into the child environment only. Unix replaces the `credproxy exec`
process via `syscall.Exec`; Windows starts the child with the same standard
handles. The route name is charset-restricted (`[a-z0-9_-]+`) so it
cannot smuggle path segments into the broker URL; a broker error surfaces the
typed `reason` (see Typed failure reasons) rather than a bare status.

This is the client half of the fixed-wrapper pattern: a sandboxed agent gets to
pick *which wrapper to call*, never *which secret to resolve*. The resolved
secret still enters the child's environment, so `exec` narrows the attack
surface (no arbitrary ref/env-file, no `resolve`-style stdout dump) but does not
hide the value from the child process itself.

## credproxy env — export every broker route's env into a shell

`credproxy env` fetches the env map of every env-serving broker route and prints
it as shell exports. It exists so that adding a credential is a route definition
on the daemon side and nothing else: the consumer stays one fixed line that is
never edited again.

```sh
# ~/.zshrc — unchanged when a key is added, removed, or rotated
eval "$(credproxy env --token-file ~/.config/credproxyd/token)"
```

```
credproxy env [--socket S] [--server-executable F] [--token-file F] [--route R]... [--format sh|json|value] [--timeout-sec N]
```

- `--socket` defaults to the per-user broker socket on Unix and the
  `credproxyd-broker-<current SID>` named pipe on Windows.
- On Windows, `--server-executable` defaults to `credproxyd.exe` next to the
  running `credproxy`; set it explicitly when the daemon binary is elsewhere.
- Without `--route`, the routes come from `/_routes` (see Reserved endpoints) and
  their env maps are merged. A route whose body has no `env` key is skipped
  silently — it serves some other credential shape, which is not a failure.
- `--route` may be repeated to pin an explicit set instead.
- `--format sh` (default) prints `export NAME='value'`, single-quoted so that
  newlines, spaces, `$(...)`, backticks and backslashes survive `eval` verbatim.
  A variable whose name is not a plain identifier is dropped rather than quoted.
- `--format json` prints `{"env":{...}}`, the same schema as `resolve`.
- `--format value` prints the value of the one selected variable and nothing
  else, for a caller that reads stdout as the credential itself (for example a
  sandbox credential command). Exactly one variable must be selected: without
  `--route` the merged map is refused, and an empty value is an error, so a
  wrong or empty selection never reaches the caller as output.

**Degrades quietly by design.** A missing socket, an unreachable broker, an
absent token file, or a route that fails with a typed `reason` never produce
output on stdout and never a non-zero exit — the other routes still export.
`--format value` is the exception: it implies `--strict`, because an empty
stdout would be stored by such a caller as the credential.
This runs in shell startup, where a hard failure costs the user their shell
rather than one credential. Diagnostics go to stderr and name only the route and
the reason; values reach stdout and nowhere else — not argv, not the log, not an
error message.

`credproxy refresh [--socket ENDPOINT] [--server-executable FILE]` uses the
separate admin endpoint. Windows defaults to the current SID's admin named pipe
and verifies the running daemon executable before sending the refresh request.

## secretenv — resolver library

`secretenv/` is a roost-agnostic library for env-file parsing and secret resolution. It is used both by `cmd/credproxy` (bare-host) and by the roost `platform/secretenv` broker (container-side).

```go
import "github.com/takezoh/credproxy/secretenv"

hook := secretenv.NewScriptHook([]string{"/usr/local/bin/resolve"}, 10*time.Second)
resolver := secretenv.NewResolver(hook)
env, err := resolver.ResolveFile(ctx, ".secrets.env")
// env: map[string]string{"SECRET": "actual-value", ...}
```

`ScriptHook` caches resolved values per-ref using the TTL from `expires_in_sec` minus a 30-second safety margin. Concurrent `Resolve` calls for the same ref are deduplicated via singleflight.

## Architecture

Governing architecture is maintained in [`docs/design/`](docs/design/), with decision history in [`docs/adr/`](docs/adr/).
