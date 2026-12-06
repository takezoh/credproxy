---
change: change-20261206-responsibility-layer-ports
role: requirements
---

<!-- lifecycle is owned by change.md -->

# Requirements

## Content

1. Pure core. Route resolution, cache expiry, delivery shaping, failure
   classification, concurrency/budget decisions, and config validation must be
   reachable without a host facility and must not import `os`, `os/exec`, `net`,
   or an adapter.
2. Ports. Clock, files, listeners, process execution, protected token reading,
   and upstream HTTP are named interfaces. Callers receive them; they do not
   construct host objects.
3. Adapters. SDK, OS, subprocess, socket, and HTTP transport calls appear only in
   `adapter/` or a provider-local adapter file.
4. Provider isolation. Backend-specific acquisition, allowlists, and cache policy
   stay under `providers/<name>/`; `credproxy/` gains no provider branch.
5. Thin wiring. `cmd/` loads files, constructs ports/adapters, and starts the
   server; it does not own decisions.
6. External behavior. CLI commands and flags, config keys, route prefixes,
   discovery, socket paths/modes, env/header delivery, and the structured 502
   reason body stay unchanged. Unknown TOML keys fail startup instead of being
   silently ignored.
7. Tests. The listed scenarios use fake ports only, with no real SDK, socket,
   process, or upstream. Real-host-only checks are reported, not forced.
8. Repository rules. Files stay under 500 lines and functions under 50 lines for
   new or moved code where practical; `go test ./architecture` remains the
   fitness function; no secret value appears in tests, logs, or errors.
