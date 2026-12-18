---
title: "wsconfig RAM 스냅샷 별칭 경로(8.3·심볼릭 링크) 동기 갱신·무효화 보강"
related:
  261216-bug-ci-soak-run1-windows-shard-fixtures-and-diagnostics: companion fixture fix that surfaced this latent production cache weakness
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 7b46779693f2c9c6
sage-review-design-reviewed: 7b46779693f2c9c6
completed: 2026-12-16
---

# Alias-Aware Sync Publish and Invalidation in wsconfig RAM Snapshot Cache

## Background

The related CI soak Run 1 ticket reports Cluster B (`TestCompanionBrainPersonaDriftPropagatesWithoutHandoff`). Source inspection confirms a weakness in `agents-plugin-tool/internal/wsconfig/ram_snapshot.go`:

- RAM config snapshots are keyed by `filepath.Clean(path)` (`ram_snapshot.go:122-127`).
- When a reader opens a repo-scope config via a canonical path (e.g., `EvalSymlinks`-resolved path from `canonicalSetupRoot` / `PlainRoot`), the native directory watch is marked healthy and trusted until an OS file event arrives (`ram_snapshot.go:157-162`).
- Synchronous writes (`publishConfigPath` at `ram_snapshot.go:323-337`) and explicit invalidations (`InvalidatePath` at `:213-223`) only touch the snapshot key matching the writer's exact spelling; if `previous == nil`, `publishConfigPath` returns early without updating an alias entry pointing to the same canonical directory. Cross-process notifications (`config.go:966-967` -> `notify.go:147-160` -> `wsdashboard/config_changed.go:103-111`) transmit the filepath.Clean spelling without resolving its symlinks; canonicalizing the notification destination does not canonicalize the payload.
- Primary production config writers (`config.tune` via `mcp/server_config.go:85-93`, dashboard `wsdashboard/config_routes.go:255-263`) use session/worktree roots. Non-canonical directory aliases are rejected for healthy-watch trust (`agents-plugin-tool/internal/wsconfig/ram_snapshot.go#L89-L96`) and unhealthy/untracked snapshots use a 2s revalidation lease. Healthy tracked canonical readers have no independent 2s bound: they trust the watch revision (`agents-plugin-tool/internal/wsconfig/ram_snapshot.go#L157-L172`). Thus an alias write can leave a canonical reader stale until native event delivery or another invalidation; the source does not establish a universal maximum latency. The callers at `agents-plugin-tool/cmd/ws-mcp/hosted_cli.go#L53-L63` and `agents-plugin-tool/internal/wsagent/tier_bundle.go#L26-L27` do not resolve root symlinks themselves.

## Decisions

- **(4587)=ok [technical] — Strategy for alias-aware config snapshot updates and caller canonicalization:** Fan out `publishConfigPath` and `InvalidatePath` across every known snapshot entry sharing the same canonical directory using the leased `canonicalNotifyKey` cache (zero per-read `EvalSymlinks`), AND canonicalize `RepoRoot` at the two non-canonical callers (`cmd/ws-mcp/hosted_cli.go:53-63`, `wsagent/tier_bundle.go:26`). *Rejected:* adding `EvalSymlinks` on every cache read or canonicalizing callers alone (would either add hot-read symlink I/O or leave cross-process raw-spelling notifications unprotected).

- **(4592) [announced] Match directory aliases of the same config file.** Decision (4587) covers directory aliases such as symlinked roots and Windows short names. Keep bounded revalidation for file-level symlinks (`ram_snapshot.go:167-172`). The writer's rename and locking semantics for a symlinked `config.json` are separate work in `260930-bug-wsconfig-writer-replaces-symlinked-config`. *Rejected:* treating a link to a file in another directory as a directory alias.
- **(4593) [announced] Keep the cleaned root on resolution failure.** Follow `resolveWorktreePath` in `agents-plugin-tool/internal/wsagent/agent_spawn.go:580-600`. Both config callers have no error return and the tier hint must remain optional. Retry resolution on a later request if the root becomes available. *Rejected:* introducing a launch error or retaining a failed lookup across requests.

- **T0 compatibility** follows 4b9fef36ce. Both versions read and write the same config JSON and deliver the same `path` payload (`internal/wsconfig/config.go:922-967`, `internal/wsconfig/notify.go:147-160`, `internal/wsdashboard/config_changed.go:103-111` under `agents-plugin-tool/`). Reopening reads the existing files. The change affects in-memory matching and caller roots only.

- **(4596) [technical] Validate current directory identity at mutation time.** Use leased keys for candidate selection and confirm current matches when publishing or invalidating. Reload uncertain entries from their own paths. *Rejected:* trusting a leased match as proof, because a retarget during the one-minute lease can send the new target's bytes into the old target's healthy snapshot.
- **(4597) [announced] Normalize both hosted config roots.** The ticket move resolver overwrites the default config root at `agents-plugin-tool/cmd/ws-mcp/hosted_cli.go:526-530`. Decision (4587) therefore covers this override as well. *Rejected:* normalizing only `config()`, which leaves the explicit root unresolved.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/mcp/config_registry_lookup.go, agents-plugin-tool/internal/mcp/config_tuning_catalog.go, agents-plugin-tool/internal/mcp/computer_use_config.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)

- **Performance guardrail (`ai-docs/manuals/performance.md`):** Hot read paths must **not** call `filepath.EvalSymlinks` on every read. Any alias matching must reuse bounded, leased canonical-directory metadata (such as the existing `canonicalNotifyKey` cache) so steady-state read I/O remains zero-stat / zero-symlink-resolution.
- Maintain the pre-rename directory identity and revision check for each affected entry (4b9fef36ce). Preserve bounded eviction, watch teardown and the rule that notifications refresh known entries only.

## Prior Decisions

- 261216-bug-ci-soak-run1-windows-shard-fixtures-and-diagnostics (2026-12-16, Decisions): "The 2s fallback does not bound healthy tracked readers." — bearing: supports
- 4b9fef36ce (2026-12-08, commit): "Capture publication identity/revision before rename so a concurrent un-flocked external edit cannot be mislabeled as the writer payload." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 changes internal/wsconfig/ram_snapshot.go, cmd/ws-mcp/hosted_cli.go and internal/wsagent/tier_bundle.go under agents-plugin-tool/. |
| scope.surface | cross-module | Existing exported wsconfig.InvalidatePath and Options.RepoRoot are used across wsconfig, wsagent and cmd/ws-mcp. |
| scope.new_public_symbol | no | Phase 1 extends existing functions and canonicalizes callers; no new exported symbol is requested. |
| scope.new_type_contract | no | Phase 1 requests no new shared type or signature; existing Options and InvalidatePath remain the contract. |
| scope.test_surface | existing | agents-plugin-tool/internal/wsconfig/ram_snapshot_test.go has TestRAMSnapshotSteadyReads and TestRAMSnapshotPublicationCannotSwallowExternalEvent; alias regressions can extend it. |
| complexity.reuse_points | confirmed | agents-plugin-tool/internal/wsconfig/notify.go#L207-L241 provides canonicalNotifyKey; lines 23-25 set a one-minute lease and 256-entry bound. |
| complexity.side_effect_risk | moderate | Shared snapshot fan-out and caller root normalization affect cache revisions and root identity across modules. |
| risk.correctness | high | Fan-out must preserve pre-rename publication identity/revision so concurrent external writes cannot be swallowed; ram_snapshot.go#L311-L337. |
| risk.fit | moderate | Reuse leased canonicalNotifyKey metadata while retaining bounded snapshots and zero extra hot-read symlink I/O. |
| risk.test | high | Healthy-watch delivery must be controlled to prove synchronous alias visibility; Windows 8.3 behavior needs platform verification. |
| risk.security_or_contract | moderate | Preserve authenticated notification admission and unknown-path non-admission; root normalization changes which config identity callers select. |

## Phases

### Phase 1: Make `wsconfig` RAM snapshot publish/invalidation alias-aware without hot-read symlink I/O

Per settled decision `(4587)=ok`:
- Extend `publishConfigPath` and `InvalidatePath` in `agents-plugin-tool/internal/wsconfig/ram_snapshot.go` to match and update/invalidate every active snapshot key sharing the same canonical directory via cached canonical key metadata. Apply (4596) even when the writer's cached key is stale. Recheck the current target at the mutation boundary so a retarget cannot hide the new directory or redirect committed bytes into the old one. Retain each match's pre-rename directory pointer and revision.
- Canonicalize the config `RepoRoot` at the request boundary in `agents-plugin-tool/cmd/ws-mcp/hosted_cli.go` and `agents-plugin-tool/internal/wsagent/tier_bundle.go` per (4593). Cover the hosted default and the ticket move override (4597). Leave general Git and document root handling unchanged. Keep the tier caller's `ProjectRoot` aligned with `RepoRoot`.
- Exercise publish and explicit invalidation in both directions between canonical and aliased directory spellings (4592). Include a writer spelling absent from the cache. Suppress native event delivery in the test to prove visibility on the next read without waiting for the alias lease. Only the canonical reader needs a healthy watch.

#### Verification
- Extend `TestRAMSnapshotSteadyReads` and `TestRAMSnapshotPublicationCannotSwallowExternalEvent` coverage to aliases. Check zero extra steady-state file operations including symlink resolution, no cross-directory publication, and no admission of unknown keys. Exercise root canonicalization and unavailable-root fallback at both callers, including the hosted ticket move override.
- Prime a directory alias pointing to A, retarget it to B before the one-minute lease expires, then exercise both write-through publication and explicit invalidation with native events suppressed. Verify B is immediately current and A never serves B's bytes. The existing `TestNotifyCanonicalCacheSafePathChangesAndSymlinks` checks notification routing after expiry only.
- From `agents-plugin-tool/`: `go test -race -count=1 ./internal/wsconfig ./internal/wsagent ./cmd/ws-mcp` (runs all tests in these packages, including alias-invalidation and hot-read regressions).
- From `agents-plugin-tool/`: `go test ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'` (definitions: `internal/wstestutil/testwait_guard_test.go:98` and `internal/wstestutil/wstestutil_test.go:206`).

### Result (a90669a308) - 2026-12-16

- Final implementation SHA: `a90669a30899f736de1b4c8c845fdf07fd2233b0` (base `c9186646988a8967fc58f1b9fb52b51b346c9d84`, 7 files under `agents-plugin-tool/`: `internal/wsconfig/ram_snapshot.go`, `ram_snapshot_alias_test.go`, `ram_snapshot_alias_windows_test.go`, `cmd/ws-mcp/hosted_cli.go`, `hosted_cli_test.go`, `internal/wsagent/tier_bundle.go`, `tier_bundle_test.go`).
- Summary of changes:
  - Known config snapshots refresh synchronously across directory aliases using current directory identity, captured pointer/pre-rename revisions, and leased canonical hints (with preserved-spelling lookup on Windows mixed-case paths avoiding warm `EvalSymlinks` regression).
  - Hosted CLI and lead tier config roots resolve per request and retry unavailable fallbacks.
  - Pre-existing dangling symlinks recover via bounded revalidation without repeated native watch starts.
  - Watch-driven recovery explicitly covers both a previously absent canonical directory becoming a symlink (`658c4d1b26`) and an existing directly watched canonical directory replaced in-place by a symlink (`a90669a308`), preserving O(1) bounded mutation I/O (`3` publish stats / `1` invalidate stat, `0` `EvalSymlinks`, zero scaling across unrelated absent canonical directories).
  - T0 compatibility confirmed (no persisted shape or wire changes).
- Verification summary:
  - Full three-package `-race` suites passed at `3f23ad3b15` (8,622 tests/subtests, 20 skips, 33 expected compaction fixture warning lines; pinned Go 1.23.12 for `wsagent` and `cmd/ws-mcp`) plus full `./internal/wsconfig -race` (494 tests/subtests, 1 Linux skip, 0 warnings) after the surgical WSCA-1/WSCA-2 repair at `a90669a308`.
  - `go vet`, `GOOS=windows GOARCH=amd64 go test -c -o /dev/null`, `TestTestwaitRatchet` (4,100 files), `TestWindowsTestStaticGuards`, `TestHostedCLIConfigRootAliases`, `TestTierBundleConfigRootAliases`, `TestKeyedCallReadsKeyAndConfigAtMostOnce`, `TestConfigChanged*`, `gofmt -l`, and `git diff --check` all passed.
  - Native Windows 8.3 short-name execution (`TestRAMSnapshotAliasWindowsShortName`) still requires an 8.3-enabled Windows volume (Office PC follow-up).
- Review & deferred follow-ups:
  - Worker R1 (`c918664698..658c4d1b26`), Worker R2 (`658c4d1b26..4d72446c0f`), Independent Lead Full R1 (`c918664698..3f23ad3b15`, `c2b6bdba-01-findings.md`), and Lead Targeted Full Retry R2 (`3f23ad3b15..a90669a308`, `bee20b22-01-findings.md`); 0 Critical findings, WSCA-1 ordinary mixed-case Windows fixed, WSCA-2 closed under watch-driven recovery.
  - Deferred per `pref.lead-cut-codex-edgecase-loops`: Windows Turkish `U+0130` (`İ`) `strings.ToLower` vs `strings.EqualFold` mismatch at `ram_snapshot.go:347,387,462` (static-only extreme Unicode edge case), plus Minors `WSCA-3`..`WSCA-9`.
