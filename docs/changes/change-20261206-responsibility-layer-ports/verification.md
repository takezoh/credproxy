---
change: change-20261206-responsibility-layer-ports
role: verification
---

<!-- lifecycle is owned by change.md -->

# Verification

## Content

### Commands

- `go test ./...` — pass (all packages).
- `go test ./architecture` — pass (`TestConsumerCommandsStayOutsideCredproxy`,
  `TestCoreStaysPure`).
- `go vet ./...` — pass.
- `GOOS=windows GOARCH=amd64 go build ./...` — pass (cross-build; Windows tests
  were not run).
- `GOOS=darwin GOARCH=arm64 go build ./...` — pass.
- `make lint` — not run: `golangci-lint` is not installed in this worker
  environment. `gofmt` was applied to every touched Go file.

### Scenario-to-test map

| Scenario | Test |
|---|---|
| Route prefix, priority, unknown, duplicate/overlap | `TestTableResolvePrefixAndPriority`, `TestTableResolveTrailingSlashSubtree`, `TestTableRejectsDuplicateDefinition`, `TestTableRejectsOverlappingDefinition`, `TestTableRejectsInvalidPaths` |
| Cache within TTL, expired, no TTL, stale window | `TestUsable`, `TestStaleUsable`, `TestDeadline`, `TestTTLCache`, `TestRefreshFailureWithoutStaleReturnsError`, `TestRefreshFailureServesStaleWithinWindow`, `TestGet_CacheUsesInjectedClock` |
| Delivery headers/prefix, env body, strip inbound auth, upstream error pass-through | `TestBuildPlan`, `TestBuildPlanStripInboundAuth`, `TestHeaderInjection`, `TestEnvBody`, `TestDeliveryUsesTransportPortAndStripInboundAuth`, `TestEnvDeliveryBodyDoesNotReachUpstream`, `TestUpstreamErrorPassesThrough`, `TestUpstreamTransportErrorBecomes502` |
| Failure classification: down, empty, malformed, timeout, auth, concurrency | `TestClassify`, `TestProviderFailureClassesBecome502`, `TestGet_EmptyResponseClassified`, `TestGet_MalformedJSONClassified`, `TestGet_ProcessFailureClassified`, `TestGet_TimeoutClassified`, `TestProviderTimeoutClassified`, `TestProviderEmptyResponseClassified`, `TestProviderMalformedResponseClassified`, `TestMaterializeEmptyResponseClassified`, `TestMaterializeTimeoutClassified`, `TestMaterializeAuthFailureClassified`, `TestLimiterBoundsConcurrency`, `TestLimiterRespectsCancellationWhileWaiting` |
| onepassword with fake resolver / SDK seam | `TestPreloadAndRefreshAtomic`, `TestTTLCache`, `TestRefreshWaitsForInFlightGetAndReplacesIt`, `TestRefreshFailureWithoutStaleReturnsError`, `TestResolveRejectsEmptyAndShortValues`, `TestSDKResolverRetainsClientUntilResolveCompletes` |
| awssso with fake process | `TestGet_UsesProcessPort`, `TestGet_EmptyResponseClassified`, `TestGet_MalformedJSONClassified`, `TestGet_ProcessFailureClassified`, `TestGet_TimeoutClassified`, `TestGet_CacheUsesInjectedClock`, `TestGet_UnlistedProfileDoesNotCallProcess` |
| gcloudcli with fake process | `TestMaterializeWritesTokenFromProcessPort`, `TestMaterializeEmptyResponseClassified`, `TestMaterializeTimeoutClassified`, `TestMaterializeAuthFailureClassified`, `TestMaterializeProviderFailureClassified` |
| sshagent with fake agent | `TestSpecBuilderUsesAgentPort`, `TestSpecBuilderAgentStartFailure`, `TestSpecBuilderNoKeysDoesNotStartAgent` |
| Script hook with fake process | `TestProviderUsesProcessPort`, `TestProviderTimeoutClassified`, `TestProviderEmptyResponseClassified`, `TestProviderMalformedResponseClassified`, `TestProviderReasonErrorFromStderr`, `TestProviderCacheUsesInjectedClock`, `TestProviderRefreshFailureDoesNotServeOldValue` |
| env-file hook with fake process | `TestScriptHookUsesProcessPort`, `TestScriptHookClassifiesFailure`, `TestScriptHookCacheUsesInjectedClock`, `TestScriptHookEmptyValueIsError` |
| Config: legacy schema, unknown key, missing key, misconfiguration | `TestLoad_legacyScriptSchemaStillLoads`, `TestLoad_rejectsUnknownKeys`, `TestLoad_requiresTheDaemonWideBudget`, `TestLoad_rejectsABudgetOutsideTheChain`, `TestValidateDeliveryRoutes`, `TestValidateLegacyScriptRoute` |
| Listener start/stop/concurrent with fake net.Listener | `TestServerUsesInjectedListenerAndStops`, `TestServerHandlesConcurrentConnections` |
| Pure core boundary | `TestCoreStaysPure` |

### Real-host checks not performed

The following still require a real device or account and were not forced:

- Windows protected 1Password token file and DACL/owner policy
  (`adapter/token/token_windows.go`, `internal/winsecurefile`).
- Windows named-pipe listener, peer SID, and managed-image identity
  (`adapter/listener/pipe_windows.go`, `internal/nativeipc`).
- A real 1Password SDK client and service-account token
  (`providers/onepassword.NewSDK` / `NewSDKWithTokenSource`).
- Real `aws` CLI and an authenticated SSO session (`providers/awssso` system
  ports).
- Real `gcloud` CLI and an authenticated account (`providers/gcloudcli` system
  ports).
- A real `ssh-agent`/`ssh-add` with real keys (`providers/sshagent/agent_exec.go`).
- Real upstream TLS/HTTP behavior; the transport fake covers the contract only.
- Unix-socket permission/peer-credential behavior on Linux/macOS beyond the
  existing environment-gated tests.
