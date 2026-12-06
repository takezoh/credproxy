---
change: change-20261206-responsibility-layer-ports
role: implementation
---

<!-- lifecycle is owned by change.md -->

# Implementation

## Content

### Structure map

| Layer | Packages | Owns |
|---|---|---|
| Pure core | `core/model`, `core/route`, `core/cache`, `core/delivery`, `core/failure`, `core/budget`, `core/auth`, `core/config` | Shared provider-agnostic types, route definition/match/discovery, cache freshness and stale windows, header/query/env plans, failure classes and client error shape, timeout/refresh/concurrency decisions, bearer-token decisions, config schema/defaults/validation/expansion. |
| Ports | `port` | `Clock`, `Files`, `Listeners`, `ProcessRunner` + `Command`/`Result`/`ExitError`, `TokenSource`. |
| Adapters | `adapter/clock`, `adapter/file`, `adapter/listener`, `adapter/process`, `adapter/token`, `adapter/upstream`; provider-local `providers/sshagent/agent_exec.go` | System clock, OS files, TCP/Unix/pipe listeners, subprocess execution, protected token file, HTTP transport, real ssh-agent. |
| HTTP transport | `credproxy` | Server, auth middleware, route handler, ReverseProxy, retry/drain, peer-credential context. It consumes core decisions and injected ports. |
| Providers | `providers/awssso`, `providers/gcloudcli`, `providers/onepassword`, `providers/sshagent`, `cmd/credproxyd/providers/script`, `secretenv` | Backend acquisition, allowlists, caching, hook protocol, and provider-local adapters. |
| Wiring | `cmd/credproxy`, `cmd/credproxyd` | Config/TOML loading, token file loading, provider construction, listener/server assembly, signals. |

### Core decisions moved

- `core/route`: validates definitions, rejects duplicate/overlapping paths,
  resolves exact/prefix paths, and applies the discovery filters.
- `core/cache`: `Usable`, `StaleUsable`, `Deadline`; 1Password and script
  providers now call these instead of open-coding time comparisons.
- `core/delivery`: `DecideAction`, `BuildPlan`, `HeaderInjection`, `EnvBody`,
  `MergeCSV`, `NeedsRefresh`; `credproxy` and the 1Password env route delegate.
- `core/failure`: classified provider errors (`provider_failed`, `empty_response`,
  `malformed_response`, `timeout`, `auth_error`, `concurrency_limit`), reason
  extraction, client response shape, and a log-safe summary.
- `core/budget`: timeout ceiling, refresh cadence, admission, and the concurrency
  limiter used by the daemon.
- `core/auth`: bearer extraction, client allowlists, constant-time token match.
- `core/config`: schema, defaults, environment/home expansion, validation, token
  parsing, and client-id cross-checks. `cmd/credproxyd/config` is now only a TOML
  and filesystem adapter.

### Ports and adapters

- `credproxy.ServerConfig` accepts `Listeners`, `Transport`, and `Clock`; nil
  fields use system adapters. This is how the listener and upstream tests run
  without binding a real socket or starting an HTTP server.
- AWS SSO receives `Ports{Clock, Runner, Files, HomeDir}`; its `aws` invocations
  go through `port.ProcessRunner`.
- gcloud CLI receives `Ports{Clock, Runner, Files}`; token acquisition goes
  through the runner and token writes through `port.Files`.
- script hooks receive `Ports{Runner, Clock}`; `secretenv.ScriptHook` does the
  same for env-file hooks.
- sshagent receives an `AgentFactory`; the real factory in
  `agent_exec.go` owns `ssh-agent`/`ssh-add` and the socket wait.
- 1Password keeps its existing `Resolver` port. The protected token file moved
  from `providers/onepassword` to `adapter/token`, and `NewSDKWithTokenSource`
  accepts a fake token source.
- `credproxy/store.FileStore` accepts `port.Files` with a system default.

### Compatibility notes

- `credproxy` type names remain aliases to `core/model`; existing callers keep
  the same fields.
- `ServerConfig` only gains optional fields, so existing construction compiles.
- Provider constructors (`New`, `NewSpecBuilder`, `NewScriptHook`) keep their
  signatures; `WithPorts`/`WithAgents`/`WithTokenSource` variants are additive.
- Unknown TOML keys are rejected. This is the only intentional config behavior
  change and is recorded in the ADR.
- `go test ./architecture` now also checks that `core/` imports no host facility
  or upward package.
