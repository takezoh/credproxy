---
id: change-20261206-responsibility-layer-ports
kind: change
title: Structure the broker by pure core, ports, and adapters
status: active
created: '2026-12-06'
profile: sdd@1
intent: >-
  Make the broker's decision logic and failure paths testable without the host's
  real 1Password SDK, secure token file, subprocesses, Unix sockets, clock, or
  upstream HTTP. Separate pure decisions, port interfaces, host adapters, and
  command wiring while preserving the CLI, config schema, route behavior,
  sockets, and env/header delivery.
outcomes:
- Pure core packages own route resolution, cache expiry, delivery shaping, failure
  classification, budget decisions, and config validation, and are tested with
  no host facility.
- Ports name every host facility; adapter packages are the only code that calls
  the SDK, host filesystem, subprocess API, clocks, listeners, or upstream HTTP.
- Route, cache, delivery, failure, provider, config, and listener scenarios are
  pinned with fakes instead of real SDKs, sockets, or processes.
- The external CLI, config schema, route matching, socket endpoints, and
  env/header delivery remain unchanged.
scope:
- core/
- port/
- adapter/
- credproxy/
- providers/awssso/
- providers/gcloudcli/
- providers/onepassword/
- providers/sshagent/
- secretenv/
- cmd/credproxyd/
- architecture/
- docs/design/design-broker-layering.md
- docs/adr/adr-20261206-separate-pure-decisions-from-host-adapte.md
non_goals:
- Changing CLI commands or flags, route prefixes, socket paths, delivery formats,
  or documented config keys.
- Adding provider-specific decisions to credproxy/.
- Replacing the Windows named-pipe or peer-identity implementation.
change_classes:
- responsibility
- boundary
- invariant
- internal_design
governance:
  gate: auto
  reasons: []
members:
- role: requirements
  path: changes/change-20261206-responsibility-layer-ports/requirements.md
  required: true
- role: implementation
  path: changes/change-20261206-responsibility-layer-ports/implementation.md
  required: true
- role: verification
  path: changes/change-20261206-responsibility-layer-ports/verification.md
  required: true
evidence_refs:
- type: test
  ref: go test ./...
- type: test
  ref: go test ./architecture
- type: command
  ref: go vet ./...
- type: command
  ref: GOOS=windows GOARCH=amd64 go build ./...
- type: test
  ref: go test ./core/... (route, cache, delivery, failure, budget, auth, config, model)
- type: test
  ref: go test ./credproxy/ -run TestServerUsesInjectedListenerAndStops
- type: test
  ref: go test ./providers/awssso/ -run TestGet_UsesProcessPort
- type: test
  ref: go test ./providers/gcloudcli/ -run TestMaterializeWritesTokenFromProcessPort
- type: test
  ref: go test ./providers/sshagent/ -run TestSpecBuilderUsesAgentPort
- type: test
  ref: go test ./cmd/credproxyd/providers/script/ -run TestProviderUsesProcessPort
promotion:
- action: none
  reason: The layering rule is recorded directly in design-broker-layering for this
    structural change; no further persistent design edit is needed.
unresolved_decisions: []
tags:
- architecture
- testing
- ports
owners: []
relations:
- {type: conformsTo, target: design-broker-layering}
- {type: conformsTo, target: design-credential-broker}
- {type: references, target: adr-20261206-separate-pure-decisions-from-host-adapte}
source_paths:
- core/model/model.go
- core/route/route.go
- core/cache/cache.go
- core/delivery/delivery.go
- core/failure/failure.go
- core/budget/budget.go
- core/auth/auth.go
- core/config/config.go
- port/port.go
- adapter/clock/clock.go
- adapter/file/file.go
- adapter/listener/listener.go
- adapter/process/process.go
- adapter/token/token.go
- adapter/upstream/upstream.go
- credproxy/types.go
- credproxy/server.go
- credproxy/route.go
- credproxy/auth.go
- credproxy/store/file.go
- providers/awssso/provider.go
- providers/gcloudcli/spec.go
- providers/gcloudcli/metadata.go
- providers/onepassword/provider.go
- providers/sshagent/provider.go
- providers/sshagent/agent_exec.go
- secretenv/scripthook.go
- cmd/credproxyd/config/config.go
- cmd/credproxyd/main.go
- cmd/credproxyd/providers/script/script.go
- architecture/layering_test.go
summary: Separate pure decisions, ports, adapters, and thin command wiring so host-free
  fakes can pin route, cache, delivery, failure, provider, config, and listener behavior.
updated: '2026-12-06'
---

## Summary

Credential acquisition and forwarding mixed pure decisions with host calls. A
test that wanted to exercise a cache expiry, a malformed provider response, or a
route decision had to start a real process, bind a socket, or initialize the
1Password SDK. The same mix made the failure path depend on the host that was
supposed to be tested.

This change introduces four layers:

- **pure core** (`core/`): route resolution, cache expiry, delivery planning,
  failure classification, budget decisions, auth decisions, and config rules.
- **ports** (`port/`): clock, files, listeners, process execution, token source,
  and upstream transport.
- **adapters** (`adapter/` and provider-local adapter files): the only code that
  calls the SDK, OS, subprocess API, sockets, or HTTP transport.
- **wiring** (`cmd/` and small constructors): assembles core and adapters.

The structure map and its invariants are in
[`design-broker-layering`](../../design/design-broker-layering.md); the decision
is recorded in
[`adr-20261206-separate-pure-decisions-from-host-adapte`](../../adr/adr-20261206-separate-pure-decisions-from-host-adapte.md).

## Behavior kept

CLI commands and flags, the documented config keys, route prefix matching and
discovery, socket paths and modes, header/env delivery, and the structured 502
reason body are unchanged. The one intentional validation tightening is that an
unknown TOML key now fails startup instead of being silently ignored; a typo no
longer leaves a control silently inert.

## Closure Notes

The remaining host-only checks are listed in the verification member.
