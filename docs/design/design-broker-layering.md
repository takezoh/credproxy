---
id: design-broker-layering
kind: design
title: 'Broker layering: pure core, ports, and adapters'
status: active
created: '2026-12-06'
scope_type: component
responsibilities:
- id: RESP-001
  statement: Keep route resolution, cache expiry, delivery shaping, failure classification,
    concurrency and budget decisions, auth decisions, and config validation in pure
    packages with no host I/O.
- id: RESP-002
  statement: Name every host facility as a port interface so callers receive the
    facility and never construct it.
- id: RESP-003
  statement: Keep SDK, OS, subprocess, socket, clock, and upstream HTTP calls in
    adapter packages or provider-local adapter files.
- id: RESP-004
  statement: Keep cmd/ as wiring that loads files, builds ports/adapters, and starts
    the server.
- id: RESP-005
  statement: Keep provider-specific acquisition, allowlists, and cache policy under
    providers/<name>/.
invariants:
- id: INV-001
  statement: No package under core/ imports os, os/exec, net, syscall, an adapter,
    credproxy, a provider, or cmd.
  enforcement: test
- id: INV-002
  statement: credproxy/ and cmd/credproxyd/ do not start consumer or provider processes
    directly; provider hooks and helpers receive a process port.
  enforcement: test
- id: INV-003
  statement: credproxy/ contains no provider-specific branch; backend knowledge stays
    in providers/<name>/ or a fixed provider helper.
  enforcement: review
- id: INV-004
  statement: A provider failure is classified by a typed core failure kind; only
    its reason token reaches the client, and wrapped detail stays server-side.
  enforcement: test
- id: INV-005
  statement: CLI commands and flags, documented config keys, route prefixes, discovery,
    socket paths/modes, and header/env delivery remain stable across the layering.
  enforcement: contract
boundaries:
  provides:
  - id: BND-PROVIDES-001
    statement: Pure decision functions for route, cache, delivery, failure, budget,
      auth, and config.
  - id: BND-PROVIDES-002
    statement: Port interfaces for clock, files, listeners, process execution, token
      source, and upstream transport.
  - id: BND-PROVIDES-003
    statement: System adapters that implement each port.
  consumes:
  - id: BND-CONSUMES-001
    statement: Host SDKs, OS files, subprocesses, sockets, clocks, and HTTP transport
      through adapters.
  forbidden:
  - id: BND-FORBIDDEN-001
    statement: Host I/O or upward package dependencies inside core/.
  - id: BND-FORBIDDEN-002
    statement: Provider-specific acquisition or branching in credproxy/.
  - id: BND-FORBIDDEN-003
    statement: Selecting, admitting, or executing a credential consumer operation.
variability:
  fixed:
  - id: VAR-FIXED-001
    statement: The layer direction core <- port <- adapter <- wiring, with providers
      depending on ports rather than host APIs.
  - id: VAR-FIXED-002
    statement: Failure classification and the client-visible reason token boundary.
  free:
  - id: VAR-FREE-001
    statement: Which adapter supplies a port (system, fake, or alternate host).
  - id: VAR-FREE-002
    statement: Provider-specific acquisition and cache implementations.
capabilities:
- id: cap:broker-layering
  uniqueness: per-boundary
failure_responsibilities:
- id: FAIL-001
  statement: A provider classifies failures (down, empty, malformed, timeout, auth,
    busy) and the transport renders a 502 without leaking wrapped detail.
- id: FAIL-002
  statement: An unavailable port fails closed; a missing or failing adapter never
    becomes an empty credential.
trust_boundaries:
- id: TRUST-001
  statement: Host facility adapter to broker core.
- id: TRUST-002
  statement: Provider output to upstream request mutation.
compatibility_policies:
- id: COMPAT-001
  statement: New tests use fake ports; existing integration tests may remain only
    where the property itself is host-specific, and they must skip rather than fail
    when the host is unavailable.
- id: COMPAT-002
  statement: Config changes that tighten validation must be recorded in an ADR and
    preserve every documented key.
tags:
- architecture
- ports
- testing
owners: []
relations:
- {type: references, target: design-credential-broker}
- {type: references, target: design-provider-boundaries}
- {type: references, target: adr-20261206-separate-pure-decisions-from-host-adapte}
source_paths:
- core
- port
- adapter
- architecture/layering_test.go
summary: Pure decisions and failure paths live in core/, host facilities enter through
  port/, adapters hold every SDK/OS/socket/process call, and cmd/ only wires them.
updated: '2026-12-06'
---

## Purpose

Let a test pin a route decision, cache expiry, delivery shape, failure class, or
listener lifecycle without a real 1Password SDK, keychain/secure file, subprocess,
Unix socket, clock, or upstream HTTP. The host is an implementation detail at the
edge, not a prerequisite for exercising the decision.

## Responsibilities

| Layer | Packages | Owns |
|---|---|---|
| Pure core | `core/model`, `core/route`, `core/cache`, `core/delivery`, `core/failure`, `core/budget`, `core/auth`, `core/config` | Shared provider-agnostic types, route match/validation/discovery, cache decisions, delivery plans, failure classes and client shape, budget/concurrency decisions, auth decisions, config schema and validation. |
| Ports | `port` | Clock, files, listeners, process execution, token source, and upstream transport. |
| Adapters | `adapter/clock`, `adapter/file`, `adapter/listener`, `adapter/process`, `adapter/token`, `adapter/upstream`, provider-local adapter files | System clock, OS files, TCP/Unix/pipe listeners, subprocess execution, protected token reading, HTTP transport, real ssh-agent. |
| Transport | `credproxy` | Server, auth middleware, route handler, ReverseProxy, retry/drain, peer-credential context. |
| Providers | `providers/<name>`, `cmd/credproxyd/providers/script`, `secretenv` | Backend acquisition, allowlists, caching, hook protocol, provider-local adapters. |
| Wiring | `cmd/credproxy`, `cmd/credproxyd` | File loading, provider construction, listener/server assembly, signals. |

## Boundaries

A port method describes a host facility in provider-agnostic terms: a clock, a
file operation, a listener, a process command, a token source, or a transport.
An adapter implements exactly that method. A provider decides what to acquire and
how to cache it; it does not decide how the process, socket, or clock is created.

`credproxy` may depend on core decisions and port interfaces, and it may select
default adapters for nil fields. It may not learn AWS, gcloud, 1Password, SSH, or
a consumer's operation.

## Invariants

- `core/` imports no host facility and no upward package. `TestCoreStaysPure`
  enforces the import direction.
- `credproxy/` and `cmd/credproxyd/` import no `os/exec`; provider helpers receive
  a process port. The existing consumer-command fitness function remains.
- A provider failure carries a class. The transport maps it to a 502 and only a
  reason token crosses the client boundary.
- The documented external behavior (CLI, config keys, routes, sockets, delivery)
  does not change because an internal layer moved. Unknown TOML keys are rejected
  as an explicit, recorded validation tightening.

## Collaboration

A test constructs the pure function directly, or supplies a fake port to the
provider/server constructor. Production uses the matching system adapter. A new
host facility is added by defining a port method and its system adapter, then
passing it from `cmd/`; it is not added to core or to the HTTP transport.

## Failure Responsibility

Every fake-port test fixes one failure path: provider down, empty response,
malformed JSON, timeout, authentication failure, concurrency limit, or missing
adapter. A host-only property (Windows DACL, named pipe, real account) belongs in
a host-specific test or an explicit real-device list, never in a fake-only test.

## Variability

The adapter for a port is free: system, test fake, or another host. Provider
acquisition and cache policy are free. The layer direction and the client error
boundary are fixed.

## Conformance

`go test ./architecture` is the fitness function. Core package tests, provider
fake-port tests, config tests, and listener tests in the change package verify
the behavior listed in `change-20261206-responsibility-layer-ports`.

## Related Decisions

- `adr-20261206-separate-pure-decisions-from-host-adapte`
- `design-credential-broker`
- `design-provider-boundaries`
