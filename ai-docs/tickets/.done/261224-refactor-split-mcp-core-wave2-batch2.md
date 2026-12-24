---
title: "internal/mcp 대형 Go 파일 4종(live_snapshot·session_migration_stores·dashboard_page·worktree_release) 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 2 Batch 1B parallel lane 1 (internal/mcp Go)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 9b98296413b0a195
sage-review-design-reviewed: 9b98296413b0a195
completed: 2026-12-24
---

# Split Oversized `internal/mcp` Core Go Files (`live_snapshot.go`, `session_migration_stores.go`, `dashboard_page.go`, `worktree_release.go`) `<= 30 KiB`

## Background

Four clean production Go files under `agents-plugin-tool/internal/mcp/` exceed the repository's `40 KiB` soft / `35 KiB` target size threshold (`agents-plugin-tool/internal/mcp/git_merge_size.go`) with zero live filename test pins, zero `harness_name_scan_test.go` entries, zero `file_io_site:` pins, and zero `.gitattributes` overrides on `develop @ 77abec7f93b8`:

- `agents-plugin-tool/internal/mcp/live_snapshot.go` (`45,021 B`, `1,373` lines)
- `agents-plugin-tool/internal/mcp/session_migration_stores.go` (`36,368 B`, `1,206` lines)
- `agents-plugin-tool/internal/mcp/dashboard_page.go` (`36,216 B`, `893` lines)
- `agents-plugin-tool/internal/mcp/worktree_release.go` (`35,981 B`, `735` lines)

Under Owner decisions `(6927)=a` (Bucket A production-first 2-wave split, expanding to `35–60 KiB` in Wave 2) and `(6928)=a` (3–5 file disjoint parallel child tickets under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), Wave 2 Batch 1B parallel lane 1 (ticket stem suffix `wave2-batch2`, counterpart to Wave 2 Batch 1A stem suffix `wave2-batch1`) splits these 4 files mechanically into 8 cohesive same-package Go files, each `<= 30 KiB` (`<= 30,720 B`), with zero behavior change.

`agents-plugin-tool/internal/mcp/config_registry.go` (`47,315 B`) is intentionally excluded from this ticket because it is bound to `ai-docs/manuals/config-settings-ui.md` and requires a slice-helper extraction (`var configRegistry` alone spans `30,756 B`), so it will be handled in a separate dedicated ticket. `261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree` cites `mcp/live_snapshot.go#L1187-L1200` at line 36 as background context only (not listed in its `scope.span` Route Fact file inventory).

## Decisions

- `(6927)=a` (Owner, 2026-12-24): Execute Bucket A production-first mechanical split in 2 waves (Wave 1 `>= 60 KiB`, Wave 2 `35–60 KiB`); keep Bucket B test files out of scope and do not raise `.gitattributes` size limits.
- `(6928)=a` (Owner, 2026-12-24): Group splits into small 3–5 file parallel child tickets per disjoint lane under `261127-refactor-split-oversized-multi-responsibility-files`.
- **Compatibility tier: T0 (transparent).** Pure intra-package Go declaration moves (`package mcp`) with zero changes to exported symbols, MCP tool schemas, `/mcp` hello, persistence shapes, tracker events, or config manifests.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Pure mechanical same-package declaration moves only — zero logic, signature, error message, logging, concurrency, or behavioral edits.
- Every modified and newly created file must be `<= 30,720 B` (`<= 30 KiB`) on disk and use LF line endings only.
- Keep every leading doc comment attached to the declaration it documents.
- Do not introduce harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`) into any new Go filename or new string literals (`internal/wsagent/harness_name_scan_test.go` scans `internal/mcp`).
- Do not modify `config_registry.go`, test files (except if an unexpected compile error requires no behavior change — none expected), or `.gitattributes`.
- Disjoint from Wave 2 Batch 1A ticket `261224-refactor-split-mcp-core-wave2-batch1` (pending on parallel Batch 1A branch) (`session_state.go`, `server_fs.go`, `implement_resolver.go`).

## Affected Files

- `agents-plugin-tool/internal/mcp/live_snapshot.go` -> `live_snapshot.go` + `live_snapshot_intake.go`
- `agents-plugin-tool/internal/mcp/session_migration_stores.go` -> `session_migration_stores.go` + `session_migration_whiteboard_stores.go`
- `agents-plugin-tool/internal/mcp/dashboard_page.go` -> `dashboard_page.go` + `dashboard_page_board.go`
- `agents-plugin-tool/internal/mcp/worktree_release.go` -> `worktree_release.go` + `worktree_release_notice.go`

## Prior Decisions

- 261127-refactor-split-oversized-multi-responsibility-files (2026-12-24, Decisions): "(6927)=a Bucket A production-first 2-wave split (Wave 2 35-60 KiB) and (6928)=a small 3-5 file parallel child tickets, target <= 30 KiB, T0 transparent." — bearing: supports
- 1aed737c19f7 (2026-12-23, commit): "Hot dashboard sweep/page, whiteboard panel, and mailbox correspondents paths read a single reply entry under one store lock; reply-entry expiry rides 5-minute sweep." — bearing: constrains
- 72f331f830bf (2026-12-09, commit): "Short repo/pool registration followed by continuous per-worktree flock/fence/native-lock reservation; cancellation kills subprocess trees before hygiene cleanup." — bearing: constrains
- ffbbf85f1234 (2026-11-16, commit): "Retain the exact sessionStore cache, ten-second revocation bound, one cold key-record read, transient-read recovery and activity marking." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 4 existing files (`live_snapshot.go`, `session_migration_stores.go`, `dashboard_page.go`, `worktree_release.go`) -> 8 files under `agents-plugin-tool/internal/mcp/` |
| scope.surface | internal | intra-package `package mcp` declaration moves only; zero exported API or cross-module contract changes |
| scope.new_public_symbol | no | pure mechanical declaration moves; no new exported identifiers |
| scope.new_type_contract | no | zero new types, wire schemas, store formats, or config manifests |
| scope.test_surface | existing | 629 existing `*_test.go` files in `internal/mcp` plus `harness_name_scan_test.go` and `wstestutil` guards; no new test files |
| complexity.reuse_points | not-applicable | mechanical file split only; no new helpers or logic reuse paths |
| complexity.side_effect_risk | low | pure intra-package Go moves verified by compiler; zero logic, lock, I/O, or allowlist changes |
| risk.correctness | low | exact byte/line seams verified against `HEAD`; Go compiler + `go vet` + `go test ./internal/mcp` catch any missing import or symbol |
| risk.fit | low | directly implements Owner `(6927)=a` and `(6928)=a` under `261127`; disjoint from Batch 1A and `config_registry.go` |
| risk.test | low | zero test file edits required; existing `internal/mcp`, `TestCommonCodeHasNoHarnessNameBranch`, and `wstestutil` guards verify cleanly |
| risk.security_or_contract | low | T0 transparent mechanical split; zero MCP tool, `/mcp` hello, persistence, or harness-allowlist changes |

## Phases

### Phase 1: Mechanically split the 4 `internal/mcp` Go files `<= 30 KiB`

Move cohesive declaration blocks into same-package sibling files with minimal trimmed imports and zero behavior change:

1. **`live_snapshot.go` (`45,021 B`, `1,373` lines, `package`+`import` header `322 B` at `L1..19`):**
   - Retain `L1..628` (`20,886 B`) in `live_snapshot.go`.
   - Move `L629..1373` (`24,135 B`, starting at `func (s *Server) handleDashboardIntake`) into `live_snapshot_intake.go` (`<= 24,457 B` upper bound with full header).
2. **`session_migration_stores.go` (`36,368 B`, `1,206` lines, `package`+`import` header `548 B` at `L1..27`):**
   - Retain `L1..432` (`13,427 B`) in `session_migration_stores.go`.
   - Move `L433..1206` (`22,941 B`, starting at `// whiteboardMigrationArchiveMaxBytes...` attached to `const whiteboardMigrationArchiveMaxBytes` at `L437`) into `session_migration_whiteboard_stores.go` (`<= 23,489 B` upper bound).
3. **`dashboard_page.go` (`36,216 B`, `893` lines, `package`+`import` header `396 B` at `L1..20`):**
   - Retain `L1..466` (`19,095 B`) in `dashboard_page.go`.
   - Move `L467..893` (`17,121 B`, starting at `// BoardItems...` attached to `func (src *DashboardSessionSource) BoardItems` at `L472`) into `dashboard_page_board.go` (`<= 17,517 B` upper bound).
4. **`worktree_release.go` (`35,981 B`, `735` lines, `package`+`import` header `179 B` at `L1..13`):**
   - Retain `L1..374` (`17,187 B`) in `worktree_release.go`.
   - Move `L375..735` (`18,794 B`, starting at `// checkWorktreeReleaseNotice...` attached to `func (s *Server) checkWorktreeReleaseNotice` at `L386`) into `worktree_release_notice.go` (`<= 18,973 B` upper bound).

Exact sibling filenames may be adjusted slightly only if needed for clarity while staying free of harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`) and keeping every file `<= 30,720 B`.

### Result (96567c729e) - 2026-12-24

- Split the 4 target `agents-plugin-tool/internal/mcp/` files verbatim into 8 same-package Go files (commit `96567c729e60a3f53c95dc2e0f5e72f410cf1e47`, zero `init()`, LF-only, all `<= 30,720 B`, trimmed imports only):
  - `live_snapshot.go` (`20,800 B`, 622 lines) + `live_snapshot_intake.go` (`24,450 B`, 764 lines)
  - `session_migration_stores.go` (`13,383 B`, 427 lines) + `session_migration_whiteboard_stores.go` (`23,248 B`, 796 lines)
  - `dashboard_page.go` (`19,071 B`, 463 lines) + `dashboard_page_board.go` (`17,371 B`, 442 lines)
  - `worktree_release.go` (`17,176 B`, 372 lines) + `worktree_release_notice.go` (`18,957 B`, 374 lines)
- Excluded `config_registry.go`, test files, and `.gitattributes`; stayed disjoint from Wave 2 Batch 1A (`session_state.go`, `server_fs.go`, `implement_resolver.go`).
- Verification:
  - Verbatim body reconstruction vs `5a8487e65fbee1b57058ea87cd5424af10b0d393`: `VERBATIM_OK` on all 4 pairs.
  - Size & LF check: all 8 files `<= 30,720 B`, zero CRLF bytes.
  - `gofmt -l` on all 8 files: empty; `go vet ./internal/mcp`: exit 0.
  - `go test -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent`: pass (3.196s).
  - `go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'`: pass (5.366s).
  - `go test -count=1 -run 'LiveSnapshot|DashboardIntake|SessionMigration|WhiteboardMigration|DashboardPage|BoardItems|WorktreeRelease' ./internal/mcp`: pass (167.832s).
  - `go test -timeout 40m ./internal/mcp`: pass (1856.777s). Note: initial run without `-timeout` hit Go's 10m default timeout and hit a parallel-load flake in `TestCodeModeCatalogVisibilityParityAndMemoryCache` (`code_mode_catalog_test.go:203,215` diffs process-global `file_io_total`), which passed in isolation (0.83s).
- Review (`pre_review: full`, clamped from `:large` to `:medium` because worker tier is `medium`, range `5a8487e65fbee1b57058ea87cd5424af10b0d393..96567c729e60a3f53c95dc2e0f5e72f410cf1e47`, zero `escalation:` signals):
  - `code-review-correctness:medium` (`id:undyingunluckilyarguablyradiation`): clean (`fc1981a7-01-findings.md`), receipt recorded.
  - `code-review-fit:medium` (`id:unplughelmetrearviewsway`): clean, 3 minor non-blocking notes (`9076179f-01-findings.md`), receipt recorded.
  - `code-review-test:medium` (`id:tinglysurchargechattingreentry`): clean (`7db782b8-01-findings.md`), receipt recorded.
  - `code-review-performance:medium` (`id:humancoliseumskirmishseduce`): clean (`706bbc88-01-findings.md`), receipt recorded.

## Verification

1. Byte-size & LF check on all 8 modified/created files: every file `<= 30,720 B` (`wc -c`) and zero CRLF bytes (`grep -n $'\r'` returns empty).
2. From `agents-plugin-tool/`, `gofmt -l` on all 8 files returns empty output, and `go vet ./internal/mcp` passes cleanly.
3. From `agents-plugin-tool/`, run targeted Go test suites (using `ws/exec.locked` for full-package tests per `policy.exec-locked-discipline`):
   - `go test ./internal/mcp`
   - `go test -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent`
   - `go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'`


## Resolution (2026-12-24)

Split 4 internal/mcp Go files verbatim into 8 files (<= 30,720 B each, LF-only, zero init()) at commit 96567c729e60a3f53c95dc2e0f5e72f410cf1e47; all verification and 4 full-scope read-only review lenses passed clean with receipts.
