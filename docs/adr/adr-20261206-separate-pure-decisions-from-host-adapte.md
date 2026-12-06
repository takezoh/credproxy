---
id: adr-20261206-separate-pure-decisions-from-host-adapte
kind: adr
title: Separate pure decisions from host adapters through explicit ports
status: accepted
created: '2026-12-06'
decision_makers:
- takezoh
confirmation: go test ./architecture
consequences:
  positive:
  - Decision logic and failure paths are testable with fake ports and no host SDK,
    socket, subprocess, clock, or upstream HTTP.
  - A new host facility has one place to implement and one place to wire.
  - Provider packages no longer construct host objects directly.
  negative:
  - More packages, constructor variants, and indirection than the previous
    in-place implementation.
  - Existing internal imports moved, so downstream code that reached unexported
    internals must follow the public seam.
  neutral:
  - System behavior and the documented config/CLI/socket/delivery surface stay the
    same; unknown TOML keys now fail startup instead of being ignored.
tags:
- architecture
- ports
- testing
owners: []
relations:
- {type: references, target: design-broker-layering}
- {type: references, target: design-credential-broker}
source_paths:
- core
- port
- adapter
- credproxy/server.go
- credproxy/route.go
- credproxy/types.go
- providers/awssso/provider.go
- providers/gcloudcli/spec.go
- providers/onepassword/provider.go
- providers/sshagent/provider.go
- secretenv/scripthook.go
- cmd/credproxyd/main.go
- architecture/layering_test.go
summary: Decide that pure decisions, port interfaces, host adapters, and command wiring
  are separate layers, with architecture tests enforcing the direction.
---

## Context

The broker's route, cache, delivery, and failure logic was interleaved with host
construction. Providers created subprocesses, read files, waited on sockets, and
used `time.Now` directly; the HTTP server opened listeners and selected HTTP
transport itself. A test for a cache decision could end up needing an SDK, and a
test for a failure class could end up needing a process or a socket. The owner of
the host environment was therefore asked to test behavior that did not depend on
the host at all.

## Decision

Use four explicit layers:

1. **Pure core** (`core/`) owns route resolution, cache expiry, delivery planning,
   failure classification, budget/concurrency decisions, auth decisions, and
   configuration rules. It imports no host facility and no upward package.
2. **Ports** (`port/`) declare clock, files, listeners, process execution, token
   source, and upstream transport.
3. **Adapters** (`adapter/`, plus a provider-local adapter file where the facility
   is provider-specific) are the only code that calls the SDK, OS, subprocess API,
   sockets, or HTTP transport.
4. **Wiring** (`cmd/` and thin constructors) loads files, builds adapters, and
   starts the server. It owns no decision.

The direction is fixed: core is independent; port is independent of core's
decisions; adapters implement port; providers and `credproxy` consume ports;
`cmd/` assembles them. `architecture/layering_test.go` enforces that `core/` does
not import host facilities or upward packages.

## Consequences

The same scenario can now be pinned with a fake resolver, runner, agent factory,
clock, filesystem, listener, or `http.RoundTripper`. The cost is more packages and
constructor variants. The public CLI/config/socket/delivery behavior is kept; the
only external validation change is that an unknown TOML key is rejected at
startup instead of being silently ignored. Existing tests that require a real host
are kept only where the property is host-specific and must skip when the host is
unavailable.
