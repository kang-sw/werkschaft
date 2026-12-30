---
title: "M26 마감 풀 스위트 재현성 실패 4건(C1–C4) 수정 및 wsrsrc 원격 동기화 매뉴얼 보완"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e25f2e1cab179b37
sage-review-completeness-reviewed: e25f2e1cab179b37
promoted: 2026-12-30
completed: 2026-12-30
---

# Fix M26 Closing Full-Suite Regressions (C1–C4) and wsrsrc Remote Sync Recipe

## Background

During the M26 immediate-sweep closing full-suite verification on exact commit `da2cc1eb034300529140f9acd57b6260e0f6b0a2` (findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/cf69da71-01-findings.md`, range `3ef965e0b7a3..da2cc1eb0343`), integration review passed clean (`4774020b-01-findings.md`, 0 findings), but Step 5 reported four independently reproducible Critical suite failures (each failed initially and on all 5 labelled retries) plus one remote-sync manual omission that invalidated remote `internal/wsrsrc` coverage:

1. **M26-C1 (`internal/mcp` — Darwin only):** `TestWebResearchCachedCodeModeProjectionAndLiveConfig` (`agents-plugin-tool/internal/mcp/server_web_research_test.go`) fails on macOS (`projection file I/O=12` under canonical `/private/var` `TMPDIR`, `11` under default `/var` `TMPDIR`, expected `0`) while passing on Linux (`0.64s`). Empirical per-site probing pinned the Pass-1 delta to `file_io_site:wsdirwatch/watch_file_darwin.go:67:stat` (`+12` in Pass 1, `0` in Pass 2, `file_io_watch=0`): Darwin kqueue vnode `NOTE_WRITE` events carry no entry name, so background watcher goroutines issue `Fstatat` in `syncFile` on parent-directory writes. The same package already defines `projectionFileIO()` in `agents-plugin-tool/internal/mcp/code_mode_catalog_test.go` (`8931400cd7`) specifically to exclude background config directory watcher rescans while still catching synchronous cold projection file I/O; `server_web_research_test.go` was missed when that helper was introduced.
2. **M26-C2 (`cmd/ws-mcp`):** `TestCompanionWorkLaunchUsesRegisteredWorkspaceRoot` (`agents-plugin-tool/cmd/ws-mcp/companion_runtime_test.go`) fails with `ensureWorkSession: companion is disabled`. Commit `8db2317448235ac76e137990d6fe1aeb1dc54ef4` added a legitimate daemon-RAM disabled admission guard (`ensureBrainLocked`), exposing that this older test constructs `StartDaemon` without `Config` (`LoadCompanion`), leaving daemon RAM at default `LevelOff` instead of matching the shared fixture's `Config.LoadCompanion` callback.
3. **M26-C3 (`internal/wsagent` — real concurrency bug):** `TestConvRecStaticGuard` fails on `sessionRecoveryOf(c.rec)` at two actor helper sites in `agents-plugin-tool/internal/wsagent/compaction.go` (`clearDroppedPendingCompaction` and `clearRetiredSummaryHandoff`), both introduced in `0145efe4fc343992ec09003c5e516eb7a54b2f80`. Because `sessionRecoveryOf` takes `Record` by value, passing live `c.rec` without `c.mu` copies concurrently writable fields (`Sends`, `LastActiveAt` written under `c.mu` by `Send` in `runner_operations.go`).
4. **M26-C4 (`internal/wsagent`):** `TestDoCallbacksPassNoRecordFieldAsCallArgument` fails on `f.route = c.migrationSummaryRoute(f.rec)` in `agents-plugin-tool/internal/wsagent/companion_handoff_fold.go` (introduced in `78a19d8f894e71cb05c4dd02bd8a86472d3fbba7`). Here `f` is `*CompanionFold` (not `*conv`) and `f.rec` holds an already-frozen deep clone from `cloneMigrationRecord(c.record())`, so the older syntactic `.rec` argument scanner (`conv_do_scan_test.go`) reports a syntactic match on a safe snapshot.
5. **M26-M1 (`ai-docs/manuals/testing.md`):** The declared `wsl-build` remote `sync_dirs` recipe omits `".github/workflows"`, causing 33 `internal/wsrsrc` workflow/packaging contract tests (which currently read six files under `.github/workflows/`: `ws-mcp-ci.yml`, `ws-mcp-release.yml`, `ws-canary.yml`, `werkschaft-tauri-build.yml`, `ws-mcp-browser-ci.yml`, and `pages.yml`; see `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go#L2794-L2800,#L2885-L2900`) to fail as host-invalid missing-file errors on fresh remote checkouts.

All four code/test sites are unchanged between `da2cc1eb0343` and draft source baseline `ce2affd64b4c1100a844525409bd1cf15a64e8e0`. Because the combined repair spans four Go files across three Go packages plus one manual, five files total and includes a real shared-state synchronization fix (M26-C3), `AGENTS.md` Delegation Gate requires a ticket and `ticket-worker-elevated` rather than an unticketed lead delegate.

## Decisions

All five repairs are bounded, in-envelope immediate-sweep bug fixes and semantics-preserving manual updates settled autonomously under `pref.low-risk-autonomy-ci-soak-and-sweeps` (Owner 2026-12-16 11:57 KST), `## Review -> ### Immediate sweep` bounded repair authority, and `AGENTS.md` Approval Protocol (Auto-proceed: bug fixes, tests, semantics-preserving doc updates):

1. **Compatibility Tier: T0 (transparent).** Internal synchronization, test-fixture/measurement, and test-manual fixes only; zero changes to MCP tools/arguments, `/mcp` hello, durable stores, tracker events, or config/rsrc manifests. No release-compatibility ledger row is required.
2. **M26-C1 (`server_web_research_test.go` only):** Switch `TestWebResearchCachedCodeModeProjectionAndLiveConfig` to measure `projectionFileIO()` (defined in `agents-plugin-tool/internal/mcp/code_mode_catalog_test.go`) instead of raw process-global `wsstate` file I/O totals, and retain the `wsstate` import, which remains used by `TestWebResearchIneligibleBackendDoesNoConfigIO` at `agents-plugin-tool/internal/mcp/server_web_research_test.go#L315-L327`.
   - **Rejected:** Removing file I/O counting in `agents-plugin-tool/internal/wsdirwatch/watch_file_darwin.go` (hides real Darwin kqueue `Fstatat` I/O and breaks `watch_file_darwin_test.go`) or relaxing the zero-I/O assertion (would mask real synchronous cold reads from `wsconfig`/`ram_snapshot`).
   - **Verification guardrail:** Must verify on macOS under **both** default `TMPDIR` (where unmodified baseline reported `11`) and canonical `/private/var` `TMPDIR` (where unmodified baseline reported `12`). If default `TMPDIR` still shows any non-zero delta after switching to `projectionFileIO()`, inspect the remaining growing `file_io_site:` keys and resolve them before completing rather than masking them.
3. **M26-C2 (`companion_runtime_test.go` only):** Populate `Config` on the `StartDaemon` options in `TestCompanionWorkLaunchUsesRegisteredWorkspaceRoot` with `&wsdashboard.ConfigBackend{ LoadCompanion: func() (wsdashboard.CompanionConfig, error) { return wsdashboard.CompanionConfig{Enabled: true, Director: "agent"}, nil } }`, matching the shared daemon fixture in the same file.
   - **Rejected:** Relaxing or bypassing the production disabled-companion guard in `agents-plugin-tool/cmd/ws-mcp/companion_runtime.go` (added intentionally in `8db231744823`).
4. **M26-C3 (`compaction.go` only):** Replace `sessionRecoveryOf(c.rec)` with `sessionRecoveryOf(c.record())` in both `clearDroppedPendingCompaction` and `clearRetiredSummaryHandoff`, matching the existing safe pattern in `native_session_recovery.go` and `pooled_recovery.go`, preserving current short-circuit and recovery-retention semantics without changing helper signatures or adding guard allowlists.
   - **Rejected:** Adding allowlist entries to `conv_rec_guard_test.go` (unsafe: live `c.rec` is genuinely read concurrently with `Send`'s `c.mu`-protected writes).
5. **M26-C4 (`companion_handoff_fold.go` only):** Bind the cloned snapshot to a local variable (`snapshot := cloneMigrationRecord(c.record())`), assign `f.rec = snapshot`, and pass `snapshot` into `c.migrationSummaryRoute(snapshot)` so no `.rec` selector is passed directly as a call argument inside the `do` callback.
   - **Rejected:** Rewriting `conv_do_scan_test.go` to add type-aware exceptions or allowlists (unnecessary broadening of the repair surface; the local binding preserves exact behavior and keeps both static guards strictly enforced).
6. **M26-M1 (`ai-docs/manuals/testing.md` only):** Add `".github/workflows"` (not `.github/actions`, which does not exist and is not read) to the documented remote `wsl-build` `sync_dirs` recipe for full/rest remote suites so `internal/wsrsrc` workflow contract tests have all six workflow inputs.

- **(10581) [technical] Retain the C1 `wsstate` import (auto-confirmed from grounding, 2026-12-30):** `TestWebResearchIneligibleBackendDoesNoConfigIO` still calls `wsstate.FileIOCounters()` at `agents-plugin-tool/internal/mcp/server_web_research_test.go#L322-L326`. This corrects the draft's claim that the import becomes unused after Decision 2; the projection measurement change and all other repair contracts stand.
  - **Rejected:** Removing the still-used import, which would leave unresolved `wsstate` references in that test.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Implementation dispatch:** Use `ticket-worker-elevated` under `AGENTS.md` Delegation Gate because this repair touches five files and includes M26-C3 shared-state synchronization; the lead explicitly confirmed this route for promotion.
- **Do NOT modify static guard rules or production disable admission:** Keep `agents-plugin-tool/internal/wsagent/conv_rec_guard_test.go`, `agents-plugin-tool/internal/wsagent/conv_do_scan_test.go`, `agents-plugin-tool/cmd/ws-mcp/companion_runtime.go`, and `agents-plugin-tool/internal/wsdirwatch/watch_file_darwin.go` untouched.
- **Harness-name guard (`rule.wsagent-harness-name-guard`):** Because `agents-plugin-tool/internal/wsagent/` is modified, `go test ./internal/wsagent -run '^TestCommonCodeHasNoHarnessNameBranch$'` MUST pass before reporting done.
- **Unified test wait criteria (`rule.unified-test-wait-criteria`):** No new raw sleeps, timers, deadline loops, or ratchet baselines; run `TestWindowsTestStaticGuards` in `./internal/wstestutil`, which scans all test files under `internal/` and `cmd/` (`agents-plugin-tool/internal/wstestutil/wstestutil_test.go#L206-L222`; `ai-docs/manuals/testing.md#L185-L189`).
- **Execution hygiene (`policy.exec-locked-discipline`, `policy.worker-race-test-scope`):** Run narrow targeted `-run '^...'` checks on unlocked `ws/exec.shell`; run wider package tests or targeted `-race` via non-exclusive `ws/exec.locked` (never `exclusive: true`, never unfiltered mega-package `-race`).
- **Out of scope:** Do not rework pooled-handoff lifecycle/publication semantics, do not refactor `wsdirwatch` Darwin event delivery, and do not bundle unrelated `followups_backlog` items.

## Prior Art

- `projectionFileIO()` in `agents-plugin-tool/internal/mcp/code_mode_catalog_test.go` (`8931400cd7`) — canonical package helper for excluding async config-watcher rescans during cached code-mode projection I/O assertions.
- Shared companion daemon fixture in `agents-plugin-tool/cmd/ws-mcp/companion_runtime_test.go` (`Config.LoadCompanion` returning enabled `CompanionConfig`).
- Safe mutex-copied `sessionRecoveryOf(c.record())` usage in `agents-plugin-tool/internal/wsagent/native_session_recovery.go` and `agents-plugin-tool/internal/wsagent/pooled_recovery.go`.

## Prior Decisions

- ebb373dc9e (2026-12-30, commit): "Pure 1-file docs update on ai-docs/manuals/testing.md; will push alongside M25-C1 code repair." — bearing: supports
- fb0dedb9d0 (2026-12-30, commit): "Keep the bounded tool evidence, ring, prior cut and prior prose frozen during preparation; cap the remaining prior lookup at the short capture deadline." — bearing: constrains
- 261230-refactor-llm-compaction-part2-b1-b3 (2026-12-30, commit 0145efe4fc): "Reuse existing rotation and audit boundaries rather than starting inference on the actor or constructing fallback evidence during ACP teardown." — bearing: constrains
- 8931400cd7 (2026-12-27, commit): "prepare.mode is memoized per session against the config generation because resolving it on every cached catalog projection did file I/O on a path that must stay in memory." — bearing: supports
- 80860f602d (2026-11-29, commit): "fix(companion): align Brain workspace, prompt, and peeks with plain-folder roots" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names four Go files and ai-docs/manuals/testing.md, five files total. |
| scope.surface | cross-module | agents-plugin-tool/internal/mcp/server_web_research_test.go#L182-L214; agents-plugin-tool/cmd/ws-mcp/companion_runtime_test.go#L561-L568; agents-plugin-tool/internal/wsagent/compaction.go#L288-L293; agents-plugin-tool/internal/wsagent/companion_handoff_fold.go#L66-L70. |
| scope.new_public_symbol | no | Decisions 2-6 modify existing function bodies and the remote sync recipe; no new exported symbol. |
| scope.new_type_contract | no | Decisions 2-6 preserve Record, CompanionFold, DaemonOptions and ConfigBackend shapes; agents-plugin-tool/internal/wsagent/companion_handoff_fold.go#L26-L46. |
| scope.test_surface | existing | Existing server_web_research_test.go, companion_runtime_test.go, conv_rec_guard_test.go, conv_do_scan_test.go, companion_handoff_fold_test.go, pooled_recovery_test.go and internal/wsrsrc contract tests. |
| complexity.reuse_points | confirmed | projectionFileIO at agents-plugin-tool/internal/mcp/code_mode_catalog_test.go#L611-L622; mutex-protected record at agents-plugin-tool/internal/wsagent/runner_conv_state.go#L302-L312; sessionRecoveryOf at agents-plugin-tool/internal/wsagent/pooled_recovery.go#L92-L97. |
| complexity.side_effect_risk | moderate | M26-C3 changes how actor cleanup copies shared Record state; preserve short-circuit order and recovery retention at agents-plugin-tool/internal/wsagent/compaction.go#L288-L293,#L771-L778. |
| risk.correctness | moderate | sessionRecoveryOf takes Record by value; c.record locks c.mu before copying; agents-plugin-tool/internal/wsagent/pooled_recovery.go#L92-L97; runner_conv_state.go#L302-L312. |
| risk.fit | low | Decisions 2-6 specify existing helper reuse, an existing enabled fixture, a local snapshot binding and one documented sync directory; no new component or lifecycle policy. |
| risk.test | moderate | M26-C1 is Darwin-specific, M26-C3 needs targeted race coverage and M26-M1 requires complete remote inputs; Phase 1 Verification; ai-docs/manuals/testing.md#L185-L189,#L423-L434. |
| risk.security_or_contract | low | Decision 1 keeps T0 and all wire/store contracts; Decisions 2-5 preserve production disable admission and both static guard rules. |

## Phases

### Phase 1: Fix M26-C1 through M26-C4 and update wsrsrc remote sync manual

Apply all five bounded fixes cleanly on a single branch (grouped in clean logical commits if helpful, or one cohesive commit covering the sweep repair):

1. **M26-C1 (`agents-plugin-tool/internal/mcp/server_web_research_test.go`):**
   - Update `TestWebResearchCachedCodeModeProjectionAndLiveConfig` to use `projectionFileIO()` before and after the cached projection loop and retain the `wsstate` import, which remains used by `TestWebResearchIneligibleBackendDoesNoConfigIO` at `agents-plugin-tool/internal/mcp/server_web_research_test.go#L315-L327`.
2. **M26-C2 (`agents-plugin-tool/cmd/ws-mcp/companion_runtime_test.go`):**
   - Add `Config: &wsdashboard.ConfigBackend{ LoadCompanion: func() (wsdashboard.CompanionConfig, error) { return wsdashboard.CompanionConfig{Enabled: true, Director: "agent"}, nil } }` to the `StartDaemon` options in `TestCompanionWorkLaunchUsesRegisteredWorkspaceRoot`.
3. **M26-C3 (`agents-plugin-tool/internal/wsagent/compaction.go`):**
   - Replace `sessionRecoveryOf(c.rec)` with `sessionRecoveryOf(c.record())` in both `clearDroppedPendingCompaction` and `clearRetiredSummaryHandoff`.
4. **M26-C4 (`agents-plugin-tool/internal/wsagent/companion_handoff_fold.go`):**
   - Store `snapshot := cloneMigrationRecord(c.record())`, set `f.rec = snapshot`, and call `c.migrationSummaryRoute(snapshot)`.
5. **M26-M1 (`ai-docs/manuals/testing.md`):**
   - Update the remote `wsl-build` `sync_dirs` recipe to include `".github/workflows"` so `internal/wsrsrc` workflow contract tests run cleanly on fresh remote checkouts.

#### Verification

Run from `agents-plugin-tool/` (preserving real `GOCACHE`/`GOMODCACHE`, `env -u GOTMPDIR`, non-exclusive `ws/exec.locked` for wider suites/targeted `-race`, unlocked `ws/exec.shell` for narrow `-run` checks):

1. **M26-C1 (Darwin default `TMPDIR` AND canonical `/private/var` `TMPDIR`):**
   - Default `TMPDIR`: `go test ./internal/mcp -run '^TestWebResearchCachedCodeModeProjectionAndLiveConfig$' -count=10`
   - Canonical `/private/var` `TMPDIR` (`sandbox=$(mktemp -d); sandbox=$(cd "$sandbox" && pwd -P); TMPDIR="$sandbox" HOME="$sandbox"`): `go test ./internal/mcp -run '^TestWebResearchCachedCodeModeProjectionAndLiveConfig$' -count=10`
   - Package family: `go test ./internal/mcp -run '^(TestWebResearch.*|TestCodeModeCatalog.*)$' -count=1`
2. **M26-C2:**
   - `go test ./cmd/ws-mcp -run '^TestCompanionWorkLaunchUsesRegisteredWorkspaceRoot$' -count=5`
   - `go test ./cmd/ws-mcp -run '^TestCompanion.*$' -count=1`
3. **M26-C3 & M26-C4 (static guards + targeted `-race` + harness-name guard):**
   - `go test ./internal/wsagent -run '^(TestConvRecStaticGuard|TestDoCallbacksPassNoRecordFieldAsCallArgument|TestCommonCodeHasNoHarnessNameBranch)$' -count=1`
   - The selected `TestCompanionPooled...` and `TestPooledRecovery...` names are defined in `agents-plugin-tool/internal/wsagent/companion_handoff_fold_test.go#L126-L566`, `pooled_recovery_test.go#L71-L188`, and `acp_pooled_recovery_test.go#L65-L200`.
   - Targeted `-race` (in non-exclusive local `exec.locked`): `go test -race ./internal/wsagent -run '^(TestCompaction.*|TestCompanionHandoff.*|TestCompanionPooled.*|TestPooledRecovery.*|Test.*PendingCompaction.*|Test.*SummaryHandoff.*)$' -count=1`
4. **M26-M1 (`internal/wsrsrc` + Windows static guards):**
   - Verify `go test ./internal/wsrsrc -count=1` passes cleanly (and confirm on `wsl-build` with `".github/workflows"` included in `sync_dirs` if remote lane is reachable, or verify locally + verify the documented `sync_dirs` covers all six workflow files read by `ci_contract_test.go` / `ci_browser_contract_test.go` / `packaging_contract_test.go` / `notices_packaging_contract_test.go`).
   - Run `go test ./internal/wstestutil -run '^TestWindowsTestStaticGuards$' -count=1`; this guard scans the touched `internal/mcp`, `cmd/ws-mcp`, and `internal/wsagent` test files from its owning package.

### Result (18c2807d45ea) - 2026-12-30

Implemented all five bounded repairs on `impl/develop/pasta-finer-icon`:

- C1/C2: `073af6a82ad66d64fda20a8ca25e10ae7dcf0a0c` reuses `projectionFileIO()` while retaining the required `wsstate` import, and supplies the enabled agent companion fixture configuration.
- C3/C4: `00e4d02d405b2246d2a1f4811746fe6b9a1f7828` uses the existing locked record snapshot for both recovery guards and binds the resident companion clone locally before routing. Guard ordering, recovery retention and parked fallback remain unchanged.
- M1: `18c2807d45ea28b3c7591d33e93db8d62e393767` adds `.github/workflows` to the remote sync recipe and names all six workflow inputs verified against the four wsrsrc contract readers.
- Compatibility remains **T0 transparent**: no MCP, hello, durable-store, event or manifest contract changes; no compatibility ledger row required.
- Static guards, `companion_runtime.go`, `watch_file_darwin.go` and `useralarms_e2e_test.go` are untouched; no ratchet rows or guard allowlist entries were added.

verification: All local commands below ran from `agents-plugin-tool/` with `env -u GOTMPDIR`, real `GOCACHE`/`GOMODCACHE` preserved and isolated HOME/XDG roots, against exact integrated head `18c2807d45ea28b3c7591d33e93db8d62e393767`. Counts are top-level / including subtests (repeated executions included).

| Command | Result |
|---|---|
| `go test -json ./internal/mcp -run '^TestWebResearchCachedCodeModeProjectionAndLiveConfig$' -count=10`, inherited default `/var` TMPDIR | exit 0; 10 / 10 pass; 0 skip; 0 warnings |
| Same command, canonical `/private/var` TMPDIR and HOME | exit 0; 10 / 10 pass; 0 skip; 0 warnings |
| `go test -json ./internal/mcp -run '^(TestWebResearch.*|TestCodeModeCatalog.*)$' -count=1` | exit 0; 35 / 130 pass; 0 skip; 0 warnings |
| `go test -json ./cmd/ws-mcp -run '^TestCompanionWorkLaunchUsesRegisteredWorkspaceRoot$' -count=5` | exit 0; 5 / 5 pass; 0 skip; 0 warnings |
| `go test -json ./cmd/ws-mcp -run '^TestCompanion.*$' -count=1` | exit 0; 73 / 122 pass; 0 skip; 0 warnings; zero leaked direct children |
| `go test -json ./internal/wsagent -run '^(TestConvRecStaticGuard|TestDoCallbacksPassNoRecordFieldAsCallArgument|TestCommonCodeHasNoHarnessNameBranch)$' -count=1` | exit 0; 3 / 3 pass; 0 skip; 0 warnings |
| `go test -json ./internal/wstestutil -run '^TestWindowsTestStaticGuards$' -count=1` | exit 0; 1 / 1 pass; 0 skip; 0 warnings |
| `go test -json -race ./internal/wsagent -run '^(TestCompaction.*|TestCompanionHandoff.*|TestCompanionPooled.*|TestPooledRecovery.*|Test.*PendingCompaction.*|Test.*SummaryHandoff.*)$' -count=1` | exit 0; 175 / 462 pass; 0 skip; no race/failure/panic; 28 expected fixture warning lines |
| `GOMAXPROCS=2 go test -json -race ./internal/wsagent -run '^(TestCompanionPooled.*|TestPooledRecovery.*)$' -count=5` | exit 0; 145 / 680 pass; 0 skip; 0 warnings |
| `go test -json ./internal/wsrsrc -count=1`, local | exit 0; 140 / 416 pass; 2 skips; 0 warnings |
| `go test ./internal/wsrsrc -count=1`, remote `wsl-build`, workflows included in sync | exit 0; package passed in 34.601s; 0 compiler/test warnings; 1 SSH transport advisory |
| `gofmt` on changed Go files; `git diff --check`; six workflow input/source-reader comparison | pass; 0 warnings |

Race and package suites used non-exclusive `exec.locked`; narrow non-race commands used `exec.shell`. No live daemon credentials or windowed browser/Electron sessions were used.

The 28 race-run warning lines are intentional diagnostics from existing `compaction_floor_test.go` fixtures: first-usage threshold (1), milestone warnings for lead=false/true (12 each), continued-running advisory (2), and persisted warning counter (1). No compiler/test warnings were emitted. Three unlocked focused-check jobs also emitted runner CPU-use advisories (fixture leaf, integrated MCP, integrated companion); they did not alter test results.

omitted: The two local wsrsrc skips are regeneration-only opt-ins: `TestRegenerateShippedManifest` requires `WS_REGEN_MANIFEST=1`; `TestGenerateRealManifest` requires `WSRSRC_REGEN=1`. Both remain disabled to avoid rewriting manifests. No required ticket verification was omitted.

review: Lead selected **full**, completed independent uncapped large correctness, fit, test and performance reviews over **all three branch commits**, exact range `d6edcd964680f0ed135974b1a59774623c1b9daa..18c2807d45ea28b3c7591d33e93db8d62e393767`. All four artifacts were inspected, including for escalation signals: clean, no findings, no emitted escalation, no deferred minors or follow-ups. Each reviewer recorded an authenticated same-daemon read-only clean receipt.

Review artifact paths (clone-local):

- Correctness: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@c0670dfb/review-paths/35671611-01-findings.md`
- Fit: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@c0670dfb/review-paths/5feb90f8-01-findings.md`
- Test: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@c0670dfb/review-paths/fb7236cf-01-findings.md`
- Performance: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@c0670dfb/review-paths/73d4bc28-01-findings.md`

decisions: Reused existing contracts exactly as ticketed; no new interface/spine definitions or new tests were needed. Verification logs and summaries are namespaced under the parent scratch directory `261230-bug-m26-closing-suite-regressions-and-wsrsrc-sync/`. No `.verification.local/` or untracked scratch files were created inside the worktree. Branch retained without merge or push.

unresolved: none.
dogfood_surprises: none.
