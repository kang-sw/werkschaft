---
title: "internal/wsdashboard 대형 Go 파일 3종(composer_exec·sse·pageview_inbox) 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 2 Batch 1A parallel lane 4 (internal/wsdashboard Go)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 37f5c5cabdf163fa
sage-review-completeness-reviewed: 37f5c5cabdf163fa
completed: 2026-12-24
---

# Split Oversized `internal/wsdashboard` Go Files (`composer_exec.go`, `sse.go`, `pageview_inbox.go`) `<= 30 KiB`

## Background

Three clean production Go files under `agents-plugin-tool/internal/wsdashboard/` exceed the repository's `40 KiB` soft size limit (`agents-plugin-tool/internal/mcp/git_merge_size.go`) with zero `pages.go` coupling and zero `harness_name_scan_test.go` pins on `develop @ 86b6c5b7a072`:

- `agents-plugin-tool/internal/wsdashboard/composer_exec.go` (`52,428 B`, `1,460` lines)
- `agents-plugin-tool/internal/wsdashboard/sse.go` (`47,173 B`, `1,451` lines)
- `agents-plugin-tool/internal/wsdashboard/pageview_inbox.go` (`46,937 B`, `1,344` lines)

Under Owner decisions `(6927)=a` and `(6928)=a` (umbrella `261127-refactor-split-oversized-multi-responsibility-files`), Wave 2 Batch 1A parallel lane 4 splits these 3 files mechanically into 6 cohesive same-package Go files, each `<= 30 KiB` (`<= 30,720 B`), completely disjoint from `pages.go`, `asset_source_test.go`, and `assets/`.

## Decisions

- **Pure mechanical zero-behavior-change same-package split (`T0 transparent`):** Preserve all exported and unexported types, HTTP/SSE/HTML handlers, structs, JSON tags, package initialization order, and wire semantics verbatim.
- **Exact 6-file cohesive split layout** (baseline line ranges and raw slice byte counts verified on `develop @ 061022eec661`, unchanged from `86b6c5b7a072`; boundaries adjusted to keep leading declaration comments attached to their declarations):
  1. `agents-plugin-tool/internal/wsdashboard/composer_exec.go` (`52,428 B`, `1,460 L`) -> 2 files `<= 30,720 B`:
     - `composer_exec.go` (`L1–674`, `26,071 B` with existing header): interfaces, `composerExec`, `composerSub`/`composerCard`, and HTTP handlers (`handleComposerExec`, `composerSubmit`, `composerAnswer`).
     - `composer_exec_run.go` (`L676–1460`, `26,356 B` raw + `~276 B` header `~= 26.6 KiB`): `composerAdmission` doc comment (`L676`), `composerAdmission`, trim/peek/find, `composerRun`, artifact helpers, `composerFinalize`, receipts, `composerSettle`, show/list/output/write, `composerLoop`/`composerSweep`/`composerPrune`.
  2. `agents-plugin-tool/internal/wsdashboard/sse.go` (`47,173 B`, `1,451 L`) -> 2 files `<= 30,720 B`:
     - `sse.go` (`L1–588`, `20,387 B` with existing header): `broker`, `subscription`, `regionEvent`, `handleSessionEvents`/`handleRailEvents`/`sessionPageSource*`, `regionFilter`, `handleIndexEvents`.
     - `sse_stream.go` (`L590–1451`, `26,785 B` raw + `~257 B` header `~= 27.0 KiB`): `stream` doc comment (`L590–603`), `func (d *Daemon) stream`, `sidePart`, `sendRegions`, `streamSink`/`sseSink`, `sortedRegionNames`, `newDaemonBootID`, `assetsEvent`.
  3. `agents-plugin-tool/internal/wsdashboard/pageview_inbox.go` (`46,937 B`, `1,344 L`) -> 2 files `<= 30,720 B`:
     - `pageview_inbox.go` (`L1–768`, `27,490 B` with existing header): `HeldView`/`TextRefView`/`TextFileView`, `hydratedUserMessage`, `inlineHydrator` + `hydrateProse`, `renderSelectionInlineHTML`, `hydrateUserMessage`.
     - `pageview_inbox_parse.go` (`L770–1344`, `19,446 B` raw + `~240 B` header `~= 19.7 KiB`): `HeldView.Answers` doc comment (`L770–771`), `HeldView.Answers`, `AttachmentView`, `SelectionContentPart`/`SelectionView`, `splitSelectionContent`/`splitUserEntries`, `parseExecNoticeWithAt`, `parseUserContent`, `userImages`, `SentMark`/`heldViews*`/`sentMarks`, `userImagesOutsideCommands`.
- **Rejected alternatives:**
  - Including `internal/wsdashboard/plan_usage.go` (`44,435 B`) in Batch 1 was deferred to wsdashboard Go Batch 2 because `internal/wsagent/harness_name_scan_test.go:204-215,227` pins 13 exact per-file allowlist entries on `plan_usage.go` that must be updated atomically with its split.
- **Explicitly excluded (live `ready/` overlaps & serialized asset axis):** `pages.go` (serialized asset loader axis), `index.go` (`261214`), `daemon.go` (`261212`), `rail_layout.go` (`261122`), and all `internal/wsdashboard/assets/*` files.

## Constraints

- `T0 transparent`: zero behavior, HTTP route, SSE payload, HTML rendering, signature, or JSON-tag changes.
- Every resulting file (`composer_exec.go`, `composer_exec_run.go`, `sse.go`, `sse_stream.go`, `pageview_inbox.go`, `pageview_inbox_parse.go`) must measure `<= 30,720 B` (`30 KiB`, including `package` and `import` headers) after `gofmt`.
- Zero edits to `pages.go`, `asset_source_test.go`, `assets/`, `.gitattributes`, `allowlist.tsv`, or historical SHA fixtures (`internal/wslive/testdata/historical-summary/wsagent.json:187,212`).
- Verify `TestCommonCodeHasNoHarnessNameBranch` (`internal/wsagent/harness_name_scan_test.go`) stays green.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

## Prior Decisions

- 261127-refactor-split-oversized-multi-responsibility-files (2026-12-24, Decisions): "(6927)=a and (6928)=a expand Bucket A production-first mechanical splits to 35-60 KiB in disjoint 3-5 file parallel child tickets targeting <= 30 KiB with T0 transparent parity" — bearing: supports
- 6f198a7af6 (2026-11-29, commit): "Pure, behavior-preserving 3-way split of wsdashboard/companion_phone.go within package wsdashboard under 261127" — bearing: supports
- 2a3ce5214f (2026-12-22, commit): "261222-feat-topbar-git-badge-worktree-retention-and-no-flicker added per-source gitBadgeSlot reuse and reacquired wakeup handling in internal/wsdashboard" — bearing: constrains
- 90adbd5f1d (2026-12-22, commit): "handleSessionEvents in sse.go routes initial display=1 WebSocket acquisition through watch to preserve metadata-gated git badge restoration" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 3 source files edited and 3 new same-package Go files created under agents-plugin-tool/internal/wsdashboard/ (6 resulting files) |
| scope.surface | internal | intra-package declaration relocation inside package wsdashboard only; zero HTTP route, SSE payload, HTML, or exported signature changes |
| scope.new_public_symbol | no | verbatim relocation of existing symbols only; zero new exported types, functions, vars, or consts |
| scope.new_type_contract | no | zero new or modified struct tags, HTTP/SSE wire payloads, or template/HTML contracts |
| scope.test_surface | existing | covered by existing internal/wsdashboard tests (composer_exec_test.go, pageview_inbox_test.go, pages_stream_test.go, stream_cache_test.go, session_gc_test.go) plus TestCommonCodeHasNoHarnessNameBranch |
| complexity.reuse_points | not-applicable | pure verbatim code split with no new abstractions or shared helper extractions |
| complexity.side_effect_risk | low | verified zero func init() and zero cross-boundary package-level var init dependencies across all 3 files; zero pages.go, asset_source_test.go, or harness_name_scan_test.go edits |
| risk.correctness | low | pure same-package Go relocation verified by host + Windows go vet, targeted -race suite, and full package test |
| risk.fit | low | follows Wave 1 261127 mechanical split pattern; non-colliding filenames verified; all 6 comment-preserving slices estimate <= 27.5 KiB (<= 30,720 B) |
| risk.test | low | existing internal/wsdashboard unit and -race suites cover composer/SSE/stream/broker/inbox/hydration paths; zero test edits needed |
| risk.security_or_contract | low | T0 transparent move-only refactor; zero origin-check, composer authority, SSE framing, or HTML escaping behavior changes |

## Phases

### Phase 1: Split `composer_exec.go`, `sse.go`, and `pageview_inbox.go` Into 6 Cohesive Files `<= 30 KiB`

Move declarations verbatim from the 3 target files under `agents-plugin-tool/internal/wsdashboard/` into the 6 same-package files specified in `## Decisions`, adding minimal `package wsdashboard` and `import (...)` headers to the 3 new files, trimming unused imports in the 3 original files, and keeping leading doc comments attached to their declarations.

Out of scope: logic changes, `plan_usage.go`, `global_panels.go`, `companion_pack_*`, `pages.go`, `index.go`, `daemon.go`, `rail_layout.go`, `assets/`, and `.gitattributes`.

Verification:
1. `(cd agents-plugin-tool && go vet ./internal/wsdashboard)` and `(cd agents-plugin-tool && GOOS=windows go vet ./internal/wsdashboard)`
2. `(cd agents-plugin-tool && go test -count=1 -run 'TestCommonCodeHasNoHarnessNameBranch' ./internal/wsagent)`
3. `(cd agents-plugin-tool && go test -race -count=1 -run 'ComposerExec|Composer|SSE|Stream|Broker|Region|Inbox|Held|Selection|PageView|Hydrat' ./internal/wsdashboard)` (run via `ws/exec.locked`)
4. `(cd agents-plugin-tool && go test -count=1 -timeout 15m ./internal/wsdashboard)` (run via `ws/exec.locked`)
5. Confirm `gofmt -l` is clean and `wc -c <= 30,720` on all 6 files (`composer_exec.go`, `composer_exec_run.go`, `sse.go`, `sse_stream.go`, `pageview_inbox.go`, `pageview_inbox_parse.go`).

### Result (e1fd8d3180) - 2026-12-24

Split the 3 target files verbatim into 6 cohesive same-package Go files under `agents-plugin-tool/internal/wsdashboard/`, keeping leading doc comments attached, trimming unused imports, preserving LF-only line endings, and leaving all excluded files (`pages.go`, `asset_source_test.go`, `assets/`, `.gitattributes`, `allowlist.tsv`, historical SHA fixtures) untouched:

- `composer_exec.go`: `25,966 B` (`667 L`, LF-only, `<= 30,720 B`)
- `composer_exec_run.go`: `26,604 B` (`807 L`, LF-only, `<= 30,720 B`)
- `sse.go`: `20,311 B` (`582 L`, LF-only, `<= 30,720 B`)
- `sse_stream.go`: `27,034 B` (`880 L`, LF-only, `<= 30,720 B`)
- `pageview_inbox.go`: `27,414 B` (`763 L`, LF-only, `<= 30,720 B`)
- `pageview_inbox_parse.go`: `19,686 B` (`591 L`, LF-only, `<= 30,720 B`)

Verification:
- `gofmt -l` on all 6 files: clean (0 output); Python byte-for-byte verbatim body check + LF-only + `<= 30,720 B`: PASS
- `env -u WS_MCP_NAMESPACE go vet ./internal/wsdashboard`: exit 0
- `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./internal/wsdashboard`: exit 0
- `env -u WS_MCP_NAMESPACE go test -count=1 -run 'TestCommonCodeHasNoHarnessNameBranch' ./internal/wsagent`: PASS (`3.444s`)
- `env -u WS_MCP_NAMESPACE go test -race -count=1 -run 'ComposerExec|Composer|SSE|Stream|Broker|Region|Inbox|Held|Selection|PageView|Hydrat' ./internal/wsdashboard`: PASS (`395.115s`)
- `env -u WS_MCP_NAMESPACE go test -count=1 -timeout 15m ./internal/wsdashboard`: timed out at `902.303s` (at `TestAlertCommandCompletionWakeWindow`; `TestTreeRowsStreams` and `TestUserAlarmSSERevision` cancelled by `t.Deadline()` clamping inside `streamTestContext`). Reran those 3 in isolation: PASS (`21.555s`). Reran full suite with `-timeout 30m`: PASS (`1240.321s`).

Review (`pre_review: full`, range `d593496c5a299abf4e2ef8cb02ce155fc6025019..e1fd8d3180e582cfa937bb255376ecf937663c80`, all 4 independent `read-only` lenses clamped `:large` -> `:medium` by caller tier cap):
- `correctness` (`id:culturesmashupblasphemedeed`): clean
- `fit` (`id:revolverditzyunwovenmarried`): clean (1 minor out-of-scope follow-up: prose/comment citations to `sse.go` for `Daemon.stream` now in `sse_stream.go` at `ai-docs/manuals/ws-mcp.md:1252`, `ai-docs/manuals/release-compatibility.md:211`, `pages.go:759`, `tracker_routes.go:106`, `assets/dashboard-session-swap.js:357`)
- `test` (`id:agonydeceptionexuberantmortally`): clean (also notes `companion_away.go:157`, `pages.go:24`, `assets/dashboard-stream.js:357`)
- `performance` (`id:catcherpastelfinalizecrook`): clean (receipt recorded via `ws/review.receipt`)

No `escalation:` lines emitted by any reviewer.
