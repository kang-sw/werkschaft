---
title: "internal/wsagent 대형 Go 파일 3종(runner·runner_conv_input·runner_events) 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 2 Batch 1A parallel lane 2 (internal/wsagent Go)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 3368fbf399c0c0bb
sage-review-completeness-reviewed: 3368fbf399c0c0bb
completed: 2026-12-24
---

# Split Oversized `internal/wsagent` Runner Go Files (`runner.go`, `runner_conv_input.go`, `runner_events.go`) `<= 30 KiB`

## Background

Three clean production Go files under `agents-plugin-tool/internal/wsagent/` exceed the repository's `40 KiB` soft size limit (`agents-plugin-tool/internal/mcp/git_merge_size.go`) with zero live filename test pins on `develop @ 86b6c5b7a072`:

- `agents-plugin-tool/internal/wsagent/runner.go` (`50,236 B`, `942` lines)
- `agents-plugin-tool/internal/wsagent/runner_conv_input.go` (`49,708 B`, `1,383` lines)
- `agents-plugin-tool/internal/wsagent/runner_events.go` (`48,883 B`, `1,451` lines)

Under Owner decisions `(6927)=a` and `(6928)=a` (umbrella `261127-refactor-split-oversized-multi-responsibility-files`), Wave 2 Batch 1A parallel lane 2 splits these 3 files mechanically into 7 cohesive same-package Go files, each `<= 30 KiB` (`<= 30,720 B`), with zero behavior or contract changes.

## Decisions

- **Pure mechanical zero-behavior-change same-package split (`T0 transparent`):** Preserve all exported and unexported types, struct fields/tags, functions, methods, package initialization order, lock ordering, and wire/event semantics verbatim.
- **Exact 7-file cohesive split layout** (baseline line ranges and raw slice byte counts verified on `develop @ 061022eec661`, unchanged from `86b6c5b7a072`; boundaries adjusted to keep leading declaration comments attached to their declarations):
  1. `agents-plugin-tool/internal/wsagent/runner.go` (`50,236 B`, `942 L`) -> 2 files `<= 30,720 B`:
     - `runner.go` (`L1–199` + `L565–942`, `27,971 B` with existing header before import trimming): interfaces, `LeadSession`, `ClaimedMail`, `AuditViewReader`, `WorkerToolExposure`, `Runner` doc comment (`L565`) + `Runner` struct (`L566+`), `environ`/`lookPathFn`/`harnessResolver` (pre-existing dangling `L942` `NewRunner` comment stays verbatim; do not edit `runner_startup.go`).
     - `runner_options.go` (`L200–563`, `22,264 B` raw + `<= 770 B` header `<= 23.0 KiB`): `type Options struct` and its field doc comments.
  2. `agents-plugin-tool/internal/wsagent/runner_conv_input.go` (`49,708 B`, `1,383 L`) -> 2 files `<= 30,720 B`:
     - `runner_conv_input.go` (`L1–522` + `L1311–1383`, `20,982 B` with existing header before import trimming): `mailChanged`, `tellRefusedWake`, `holdSender`, `steerMail`, `inboxChanged`, `canKick`, `kick*`, `refuseStart`, `voidCancelled` doc comment (`L1311–1315`) + `voidCancelled` (`L1316+`), `nextTurn`, `holdPendingProcessStart`.
     - `runner_conv_kick_input.go` (`L523–1309`, `28,725 B` raw + `<= 217 B` header `<= 29.0 KiB`): `kickInput`.
  3. `agents-plugin-tool/internal/wsagent/runner_events.go` (`48,883 B`, `1,451 L`) -> 3 files `<= 30,720 B` (siblings `runner_events_approvals.go`, `runner_events_process.go` exist; zero collision with `_turn.go`/`_state.go`):
     - `runner_events.go` (`L1–626`, `20,691 B` with existing header): `accumulateFinalReply` and `handle`.
     - `runner_events_turn.go` (`L627–1096`, `17,047 B` raw + `<= 159 B` header `<= 17.2 KiB`): token usage accounting and turn lifecycle handlers.
     - `runner_events_state.go` (`L1097–1451`, `11,145 B` raw + `<= 159 B` header `<= 11.3 KiB`): settings, idle, close, companion, and denial event handlers.
- **Rejected alternatives:**
  - Leaving `L1–565` together in `runner.go` (`30,957 B`) or `L523–1383` together in `runner_conv_kick_input.go` (`31,119 B`) exceeds the `30,720 B` target.
  - Including `internal/wsagent/record.go` (`51,092 B`) in Batch 1 was deferred to wsagent Batch 2 because `record.go` carries 4 live file-path test pins (`harness_name_scan_test.go:177,182` and `writeFileAtomic` caller-site tests).
- **Explicitly excluded (live `ready/` overlaps & non-mechanical deferral):** `runner_conv.go` (struct decomposition deferred), `children.go` (`#320`), `backend.go` & `ephemeral_pool.go` (`pre-router`), `codex_mapper.go` (`261122`), and `spawn.go` (`261214`).

## Constraints

- `T0 transparent`: zero behavior, signature, struct-field, JSON-tag, or concurrency/lock-order changes.
- Every resulting file (`runner.go`, `runner_options.go`, `runner_conv_input.go`, `runner_conv_kick_input.go`, `runner_events.go`, `runner_events_turn.go`, `runner_events_state.go`) must measure `<= 30,720 B` (`30 KiB`, including `package` and `import` headers) after `gofmt`.
- Zero `.gitattributes` or `allowlist.tsv` edits; leave historical SHA fixture `internal/wslive/testdata/historical-summary/wsagent.json:51` untouched.
- Verify `TestCommonCodeHasNoHarnessNameBranch` (`internal/wsagent/harness_name_scan_test.go`) stays green (and update `classDeclarative` / `site(...)` entries in the same commit only if any moved declaration triggers an existing harness-token allowlist entry).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

## Prior Decisions

- 261127-refactor-split-oversized-multi-responsibility-files (2026-12-24, Result): "All 15/15 Wave 1 child tickets landed cleanly; range sweep caught missing classDeclarative entry in harness_name_scan_test.go, establishing the Wave 2 harness-token verification rule" — bearing: constrains
- e72035b295 (2026-11-29, commit): "Pure intra-package split of runner_conv.go (94.5 KiB) into four cohesive files under 40 KiB each with zero behavioral, lock-order, or wire-format change" — bearing: supports
- 261114-refactor-ws-split-oversized-source-files (2026-11-17, Result): "Move-only split of wsagent/runner.go extracted runner_conv.go, runner_events.go, and runner_process.go without behavioral changes" — bearing: supports
- 7ee914ba98 (2026-12-23, commit): "261223-feat-hud-card-last-wakeup-timestamp persisted hosted subagent last-wakeup timestamp with T0 compatibility in internal/wsagent" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 3 source files edited and 4 new same-package Go files created under agents-plugin-tool/internal/wsagent/ (7 resulting files) |
| scope.surface | internal | intra-package declaration relocation inside package wsagent only; zero exported signature, struct-field, or wire changes |
| scope.new_public_symbol | no | verbatim relocation of existing symbols only; zero new exported types, functions, vars, or consts |
| scope.new_type_contract | no | Options, Runner, and event struct fields/tags move verbatim with zero contract changes |
| scope.test_surface | existing | covered by 477 matching internal/wsagent tests (Runner|Kick|Input|Event|Turn|Steer) plus TestCommonCodeHasNoHarnessNameBranch |
| complexity.reuse_points | not-applicable | pure verbatim code split with no new abstractions or helper extractions |
| complexity.side_effect_risk | low | verified zero func init() and zero cross-boundary package-level var init dependencies across all 3 files; zero harness_name_scan_test.go allowlist sites move |
| risk.correctness | low | pure same-package Go relocation verified by host + Windows go vet, full package test, and targeted -race suite; zero lock-order or concurrency edits |
| risk.fit | low | follows Wave 1 261127 mechanical split pattern; non-colliding sibling filenames verified (runner_events_approvals.go, runner_events_process.go); all 7 slices <= 29.0 KiB (<= 30,720 B) |
| risk.test | low | existing internal/wsagent unit and -race suites cover runner/kick/input/events/turn/steer paths; zero test edits needed |
| risk.security_or_contract | low | T0 transparent move-only refactor; zero harness-scanner allowlist changes, permission/lock changes, or wire/store schema changes |

## Phases

### Phase 1: Split `runner.go`, `runner_conv_input.go`, and `runner_events.go` Into 7 Cohesive Files `<= 30 KiB`

Move declarations verbatim from the 3 target files under `agents-plugin-tool/internal/wsagent/` into the 7 same-package files specified in `## Decisions`, adding minimal `package wsagent` and `import (...)` headers to the 4 new files, trimming unused imports in the 3 original files, and keeping leading doc comments attached to their declarations.

Out of scope: logic/concurrency changes, `record.go`, `runner_conv.go`, remaining `35–48 KiB` `wsagent` files, live-`ready/` excluded files (`children.go`, `backend.go`, `ephemeral_pool.go`, `codex_mapper.go`, `spawn.go`), and `.gitattributes`.

Verification:
1. `(cd agents-plugin-tool && go vet ./internal/wsagent)` and `(cd agents-plugin-tool && GOOS=windows go vet ./internal/wsagent)`
2. `(cd agents-plugin-tool && go test -count=1 -run 'TestCommonCodeHasNoHarnessNameBranch' ./internal/wsagent)`
3. `(cd agents-plugin-tool && go test -count=1 -timeout 15m ./internal/wsagent)` (run via `ws/exec.locked`)
4. `(cd agents-plugin-tool && go test -race -count=1 -run 'Runner|Kick|Input|Event|Turn|Steer' ./internal/wsagent)` (run via `ws/exec.locked`)
5. Confirm `gofmt -l` is clean and `wc -c <= 30,720` on all 7 files (`runner.go`, `runner_options.go`, `runner_conv_input.go`, `runner_conv_kick_input.go`, `runner_events.go`, `runner_events_turn.go`, `runner_events_state.go`).

### Result (f11a1d87ad) - 2026-12-24

- Split `agents-plugin-tool/internal/wsagent/{runner.go,runner_conv_input.go,runner_events.go}` verbatim into 7 same-package Go files (commit `f11a1d87ad77f9cf713432e081a0bb065f83cf9c`, base `d593496c5a299abf4e2ef8cb02ce155fc6025019`, branch `impl/develop/ether-exit-grip`), `T0 transparent` with zero behavior, signature, struct-field, JSON-tag, or lock-order changes:
  - `runner.go`: `27,668 B`
  - `runner_options.go`: `22,791 B`
  - `runner_conv_input.go`: `20,971 B`
  - `runner_conv_kick_input.go`: `28,884 B`
  - `runner_events.go`: `20,644 B`
  - `runner_events_turn.go`: `17,151 B`
  - `runner_events_state.go`: `11,278 B`
- Left `// Options configures a Runner.` verbatim in `runner.go` (`runner.go:183`, shifted from base line 191 after import trimming) per the ticket's `L1–199` / `L200–563` boundary, left the pre-existing dangling `NewRunner` comment at `runner.go:569` untouched, and left `.gitattributes` and `internal/wslive/testdata/historical-summary/wsagent.json:51` untouched.
- Verification (all PASS on `f11a1d87ad77f9cf713432e081a0bb065f83cf9c`):
  - Byte/line conservation & exact slice order check: PASS (`875 + 1,347 + 1,408` non-empty body lines; independently SHA-256 verified by `fit` and `test` reviewers)
  - `gofmt -l` on all 7 files: clean
  - `wc -c` on all 7 files: max `28,884 B` (`<= 30,720 B`)
  - `env -u WS_MCP_NAMESPACE go vet ./internal/wsagent`: PASS
  - `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./internal/wsagent`: PASS
  - `env -u WS_MCP_NAMESPACE go test -count=1 -run 'TestCommonCodeHasNoHarnessNameBranch' ./internal/wsagent`: PASS (`3.851s`)
  - `env -u WS_MCP_NAMESPACE go test -count=1 -timeout 15m ./internal/wsagent` (`ws/exec.locked`): PASS (`431.147s`)
  - `env -u WS_MCP_NAMESPACE go test -race -count=1 -run 'Runner|Kick|Input|Event|Turn|Steer' ./internal/wsagent` (`ws/exec.locked`): PASS (`82.559s`)
- Full 4-lens review (`d593496c5a299abf4e2ef8cb02ce155fc6025019..f11a1d87ad77f9cf713432e081a0bb065f83cf9c`, clamped from `:large` to `:medium` by worker's `medium` tier cap; zero `escalation:` signals; 4 independent same-daemon `read-only` review receipts recorded):
  - `code-review-correctness:medium` (`id:snoopermutualganderfervor`): clean (1 minor: commit `## AI Context` wording)
  - `code-review-fit:medium` (`id:probioticbrokerscenicshowy`): clean (2 minor: stale comment follow-up `internal/wslive/ctxbreakdown.go:256`, commit `## AI Context` wording)
  - `code-review-test:medium` (`id:concludediffusionbarstoolhandpick`): clean (1 minor: commit `## AI Context` wording)
  - `code-review-performance:medium` (`id:commutingchoosingunframedacrobat`): clean
- Note on commit message wording: `f11a1d87ad` `## AI Context` described intermediate draft header edits ("added slices to runner_conv_input.go..., removed unused context from runner_options.go"); against base `d593496c`, `slices` was already imported in `runner_conv_input.go` (only `strings` was removed) and `context` was omitted when creating `runner_options.go`. No amend performed per worker protocol.
