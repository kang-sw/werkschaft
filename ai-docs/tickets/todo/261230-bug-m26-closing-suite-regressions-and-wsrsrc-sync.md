---
title: "M26 마감 풀 스위트 재현성 실패 4건(C1–C4) 수정 및 wsrsrc 원격 동기화 매뉴얼 보완"
---

# Fix M26 Closing Full-Suite Regressions (C1–C4) and wsrsrc Remote Sync Recipe

## Background

During the M26 immediate-sweep closing full-suite verification on exact commit `da2cc1eb034300529140f9acd57b6260e0f6b0a2` (findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/cf69da71-01-findings.md`, range `3ef965e0b7a3..da2cc1eb0343`), integration review passed clean (`4774020b-01-findings.md`, 0 findings), but Step 5 reported four independently reproducible Critical suite failures (each failed initially and on all 5 labelled retries) plus one remote-sync manual omission that invalidated remote `internal/wsrsrc` coverage:

1. **M26-C1 (`internal/mcp` — Darwin only):** `TestWebResearchCachedCodeModeProjectionAndLiveConfig` (`agents-plugin-tool/internal/mcp/server_web_research_test.go`) fails on macOS (`projection file I/O=12` under canonical `/private/var` `TMPDIR`, `11` under default `/var` `TMPDIR`, expected `0`) while passing on Linux (`0.64s`). Empirical per-site probing pinned the Pass-1 delta to `file_io_site:wsdirwatch/watch_file_darwin.go:67:stat` (`+12` in Pass 1, `0` in Pass 2, `file_io_watch=0`): Darwin kqueue vnode `NOTE_WRITE` events carry no entry name, so background watcher goroutines issue `Fstatat` in `syncFile` on parent-directory writes. The same package already defines `projectionFileIO()` in `agents-plugin-tool/internal/mcp/code_mode_catalog_test.go` (`8931400cd7`) specifically to exclude background config directory watcher rescans while still catching synchronous cold projection file I/O; `server_web_research_test.go` was missed when that helper was introduced.
2. **M26-C2 (`cmd/ws-mcp`):** `TestCompanionWorkLaunchUsesRegisteredWorkspaceRoot` (`agents-plugin-tool/cmd/ws-mcp/companion_runtime_test.go`) fails with `ensureWorkSession: companion is disabled`. Commit `8db2317448235ac76e137990d6fe1aeb1dc54ef4` added a legitimate daemon-RAM disabled admission guard (`ensureBrainLocked`), exposing that this older test constructs `StartDaemon` without `Config` (`LoadCompanion`), leaving daemon RAM at default `LevelOff` instead of matching the shared fixture's `Config.LoadCompanion` callback.
3. **M26-C3 (`internal/wsagent` — real concurrency bug):** `TestConvRecStaticGuard` fails on `sessionRecoveryOf(c.rec)` at two actor helper sites in `agents-plugin-tool/internal/wsagent/compaction.go` (`clearDroppedPendingCompaction` and `clearRetiredSummaryHandoff`), both introduced in `0145efe4fc343992ec09003c5e516eb7a54b2f80`. Because `sessionRecoveryOf` takes `Record` by value, passing live `c.rec` without `c.mu` copies concurrently writable fields (`Sends`, `LastActiveAt` written under `c.mu` by `Send` in `runner_operations.go`).
4. **M26-C4 (`internal/wsagent`):** `TestDoCallbacksPassNoRecordFieldAsCallArgument` fails on `f.route = c.migrationSummaryRoute(f.rec)` in `agents-plugin-tool/internal/wsagent/companion_handoff_fold.go` (introduced in `78a19d8f894e71cb05c4dd02bd8a86472d3fbba7`). Here `f` is `*CompanionFold` (not `*conv`) and `f.rec` holds an already-frozen deep clone from `cloneMigrationRecord(c.record())`, so the older syntactic `.rec` argument scanner (`conv_do_scan_test.go`) reports a syntactic match on a safe snapshot.
5. **M26-M1 (`ai-docs/manuals/testing.md`):** The declared `wsl-build` remote `sync_dirs` recipe omits `".github/workflows"`, causing 33 `internal/wsrsrc` workflow/packaging contract tests (which read five files under `.github/workflows/`: `ws-mcp-ci.yml`, `ws-mcp-release.yml`, `ws-canary.yml`, `werkschaft-tauri-build.yml`, `ws-mcp-browser-ci.yml`) to fail as host-invalid missing-file errors on fresh remote checkouts.

All four code/test sites are unchanged between `da2cc1eb0343` and current `develop` HEAD (`ce2affd64b4c1100a844525409bd1cf15a64e8e0`). Because the combined repair spans five files across three Go packages plus one manual and includes a real shared-state synchronization fix (M26-C3), `AGENTS.md` Delegation Gate requires a ticket and `ticket-worker-elevated` rather than an unticketed lead delegate.

## Decisions

All five repairs are bounded, in-envelope immediate-sweep bug fixes and semantics-preserving manual updates settled autonomously under `pref.low-risk-autonomy-ci-soak-and-sweeps` (Owner 2026-12-16 11:57 KST), `## Review -> ### Immediate sweep` bounded repair authority, and `AGENTS.md` Approval Protocol (Auto-proceed: bug fixes, tests, semantics-preserving doc updates):

1. **Compatibility Tier: T0 (transparent).** Internal synchronization, test-fixture/measurement, and test-manual fixes only; zero changes to MCP tools/arguments, `/mcp` hello, durable stores, tracker events, or config/rsrc manifests. No release-compatibility ledger row is required.
2. **M26-C1 (`server_web_research_test.go` only):** Switch `TestWebResearchCachedCodeModeProjectionAndLiveConfig` to measure `projectionFileIO()` (defined in `agents-plugin-tool/internal/mcp/code_mode_catalog_test.go`) instead of raw process-global `wsstate` file I/O totals, and remove the unused `wsstate` import.
   - **Rejected:** Removing file I/O counting in `agents-plugin-tool/internal/wsdirwatch/watch_file_darwin.go` (hides real Darwin kqueue `Fstatat` I/O and breaks `watch_file_darwin_test.go`) or relaxing the zero-I/O assertion (would mask real synchronous cold reads from `wsconfig`/`ram_snapshot`).
   - **Verification guardrail:** Must verify on macOS under **both** default `TMPDIR` (where unmodified baseline reported `11`) and canonical `/private/var` `TMPDIR` (where unmodified baseline reported `12`). If default `TMPDIR` still shows any non-zero delta after switching to `projectionFileIO()`, inspect the remaining growing `file_io_site:` keys and resolve them before completing rather than masking them.
3. **M26-C2 (`companion_runtime_test.go` only):** Populate `Config` on the `StartDaemon` options in `TestCompanionWorkLaunchUsesRegisteredWorkspaceRoot` with `&wsdashboard.ConfigBackend{ LoadCompanion: func() (wsdashboard.CompanionConfig, error) { return wsdashboard.CompanionConfig{Enabled: true, Director: "agent"}, nil } }`, matching the shared daemon fixture in the same file.
   - **Rejected:** Relaxing or bypassing the production disabled-companion guard in `agents-plugin-tool/cmd/ws-mcp/companion_runtime.go` (added intentionally in `8db231744823`).
4. **M26-C3 (`compaction.go` only):** Replace `sessionRecoveryOf(c.rec)` with `sessionRecoveryOf(c.record())` in both `clearDroppedPendingCompaction` and `clearRetiredSummaryHandoff`, matching the existing safe pattern in `native_session_recovery.go` and `pooled_recovery.go`, preserving current short-circuit and recovery-retention semantics without changing helper signatures or adding guard allowlists.
   - **Rejected:** Adding allowlist entries to `conv_rec_guard_test.go` (unsafe: live `c.rec` is genuinely read concurrently with `Send`'s `c.mu`-protected writes).
5. **M26-C4 (`companion_handoff_fold.go` only):** Bind the cloned snapshot to a local variable (`snapshot := cloneMigrationRecord(c.record())`), assign `f.rec = snapshot`, and pass `snapshot` into `c.migrationSummaryRoute(snapshot)` so no `.rec` selector is passed directly as a call argument inside the `do` callback.
   - **Rejected:** Rewriting `conv_do_scan_test.go` to add type-aware exceptions or allowlists (unnecessary broadening of the repair surface; the local binding preserves exact behavior and keeps both static guards strictly enforced).
6. **M26-M1 (`ai-docs/manuals/testing.md` only):** Add `".github/workflows"` (not `.github/actions`, which does not exist and is not read) to the documented remote `wsl-build` `sync_dirs` recipe for full/rest remote suites so `internal/wsrsrc` workflow contract tests have all five required workflow files.

## Constraints

- **Implementation Conventions (binding manuals to read before editing):**
  - `agents-plugin-tool/` -> `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`
  - `agents-plugin-tool/internal/` -> `ai-docs/manuals/release-compatibility.md`
- **Do NOT modify static guard rules or production disable admission:** Keep `agents-plugin-tool/internal/wsagent/conv_rec_guard_test.go`, `agents-plugin-tool/internal/wsagent/conv_do_scan_test.go`, `agents-plugin-tool/cmd/ws-mcp/companion_runtime.go`, and `agents-plugin-tool/internal/wsdirwatch/watch_file_darwin.go` untouched.
- **Harness-name guard (`rule.wsagent-harness-name-guard`):** Because `agents-plugin-tool/internal/wsagent/` is modified, `go test ./internal/wsagent -run '^TestCommonCodeHasNoHarnessNameBranch$'` MUST pass before reporting done.
- **Unified test wait criteria (`rule.unified-test-wait-criteria`):** No new raw sleeps, timers, deadline loops, or ratchet baselines; run `TestWindowsTestStaticGuards` across touched test packages.
- **Execution hygiene (`policy.exec-locked-discipline`, `policy.worker-race-test-scope`):** Run narrow targeted `-run '^...'` checks on unlocked `ws/exec.shell`; run wider package tests or targeted `-race` via non-exclusive `ws/exec.locked` (never `exclusive: true`, never unfiltered mega-package `-race`).
- **Out of scope:** Do not rework pooled-handoff lifecycle/publication semantics, do not refactor `wsdirwatch` Darwin event delivery, and do not bundle unrelated `followups_backlog` items.

## Prior Art

- `projectionFileIO()` in `agents-plugin-tool/internal/mcp/code_mode_catalog_test.go` (`8931400cd7`) — canonical package helper for excluding async config-watcher rescans during cached code-mode projection I/O assertions.
- Shared companion daemon fixture in `agents-plugin-tool/cmd/ws-mcp/companion_runtime_test.go` (`Config.LoadCompanion` returning enabled `CompanionConfig`).
- Safe mutex-copied `sessionRecoveryOf(c.record())` usage in `agents-plugin-tool/internal/wsagent/native_session_recovery.go` and `agents-plugin-tool/internal/wsagent/pooled_recovery.go`.

## Phases

### Phase 1: Fix M26-C1 through M26-C4 and update wsrsrc remote sync manual

Apply all five bounded fixes cleanly on a single branch (grouped in clean logical commits if helpful, or one cohesive commit covering the sweep repair):

1. **M26-C1 (`agents-plugin-tool/internal/mcp/server_web_research_test.go`):**
   - Update `TestWebResearchCachedCodeModeProjectionAndLiveConfig` to use `projectionFileIO()` before and after the cached projection loop and remove the unused `wsstate` import.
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
   - Targeted `-race` (in non-exclusive local `exec.locked`): `go test -race ./internal/wsagent -run '^(TestCompaction.*|TestCompanionHandoff.*|Test.*PendingCompaction.*|Test.*SummaryHandoff.*)$' -count=1`
4. **M26-M1 (`internal/wsrsrc` + Windows static guards):**
   - Verify `go test ./internal/wsrsrc -count=1` passes cleanly (and confirm on `wsl-build` with `".github/workflows"` included in `sync_dirs` if remote lane is reachable, or verify locally + verify the documented `sync_dirs` covers all five workflow files read by `ci_contract_test.go` / `ci_browser_contract_test.go` / `packaging_contract_test.go` / `notices_packaging_contract_test.go`).
   - Run `TestWindowsTestStaticGuards` across touched Go test packages (`./internal/mcp`, `./cmd/ws-mcp`, `./internal/wsagent`).
