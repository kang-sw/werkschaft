---
title: "wsagent compaction.go 30KiB 이하 기계적 파일 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 1 parallel lane 1 (wsagent Go)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 590c3ad24b22a34a
sage-review-completeness-reviewed: 590c3ad24b22a34a
completed: 2026-12-24
---

# Split `wsagent/compaction.go` Into 5 Cohesive Files `<= 30 KiB`

## Background

`agents-plugin-tool/internal/wsagent/compaction.go` is `95,247 B` (`2,594` lines), exceeding the repository's `80 KiB` hard size limit (`agents-plugin-tool/internal/mcp/git_merge_size.go`). Under Owner decisions `(6927)=a` and `(6928)=a` (umbrella `261127-refactor-split-oversized-multi-responsibility-files`), Wave 1 parallel lane 1 splits `compaction.go` into 5 cohesive same-package Go files, each `<= 30 KiB` (`<= 30,720 B`).

## Decisions

- **Pure mechanical zero-behavior-change same-package split (`T0 transparent`):** All types, exported and unexported symbols, package initialization order, wire semantics, and `PendingCompaction` (`compaction.go:64-87`) additive `Record` JSON shape remain identical.
- **5-file split layout** (merging policy + idle would exceed `30,720 B`):
  1. `agents-plugin-tool/internal/wsagent/compaction.go` (`L1–776`, `27,446 B` / `26.80 KiB`): constants, types (`RestoreCause`, `CompactionProtocol`, `PendingCompaction`, `compactRequest`, `compactionNudge`, `CompactResult`), handoff persistence/restore (`restorePendingCompaction`..`persistPendingCompactionHint`), worker instruction recovery, and public entry points (`Compact`..`compactUnsupported`).
  2. `agents-plugin-tool/internal/wsagent/compaction_policy.go` (`L777–1269`, `16,338 B` / `15.96 KiB`): config/threshold/mode/band/usage-drop policy (`compactionConfigGen`..`recordInferredCompaction`).
  3. `agents-plugin-tool/internal/wsagent/compaction_idle.go` (`L1270–1645`, `15,038 B` / `14.69 KiB`): `compactIdle`.
  4. `agents-plugin-tool/internal/wsagent/compaction_rotate.go` (`L1646–2160`, `20,628 B` / `20.14 KiB`): external session rotation & teardown (`rotateExternalSession`, `finishExternalSessionRotation`, `failStartedRotation`, `retireCompactionProcess`).
  5. `agents-plugin-tool/internal/wsagent/compaction_events.go` (`L2161–2594`, `15,797 B` / `15.43 KiB`): nudges, watchdog, cut commands, restore instructions, and event publishing (`compactionStateInstruction`..`queueRestore`).
- **Explicitly out of scope (deferred):** `agents-plugin-tool/internal/wsagent/runner_conv.go` (`61,471 B`; `type conv struct` alone is `47,069 B` with 332 `&conv{...}` literals across `internal/wsagent/`) and warm-branch files (`children.go`, `backend.go`, `ephemeral_pool.go`).

- **(6931) Comment-preserving cut correction (auto-confirmed technical grounding):** Keep leading declaration comments and section banners with their declarations or sections rather than leaving them at preceding file tails. Corrected ranges and raw slice byte counts above preserve all declarations, filenames, phase goals, and size limits. Evidence: agents-plugin-tool/internal/wsagent/compaction.go#L777-L784, agents-plugin-tool/internal/wsagent/compaction.go#L1270-L1272, agents-plugin-tool/internal/wsagent/compaction.go#L1646-L1649.
  - Rejected: literal cuts detaching declaration documentation or section banners.

## Constraints

- `T0 transparent`: zero behavior, signature, JSON-tag, or wire/store changes.
- Each resulting `agents-plugin-tool/internal/wsagent/compaction*.go` file must measure `<= 30,720 B` (`30 KiB`, including its `package` and `import` header).
- No `.gitattributes` overrides or edits.
- Leave test payload literal `"internal/wsagent/compaction.go"` in `agents-plugin-tool/internal/mcp/compaction_worker_mode_test.go:124,126` and historical comment in `agents-plugin-tool/internal/wsagent/lead_compaction_restart_queue_test.go:456` untouched.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 261218-feat-session-launch-mode-pin-and-forced-rotation-banner (2026-12-23, commit): "Governing assignment (parent, ticket 261218-feat-session-launch-mode-pin-and-forced-rotation-banner read-only): fix TestSwitchHarnessDurableRollbackMatrix/werk_source=true/audit regression where a fai" — bearing: constrains
- ce9bfcad38b8 (2026-12-23, commit): "Governing constraints: bounded repair of verified integration risks in 28437ee0a5 on impl/develop/sushi-decal-dried; ticket read-only; preserve T0/schema (no record shape change; compactRequest.retire" — bearing: constrains
- 28437ee0a514 (2026-12-23, commit): "Governing: forced admission/rotation step on the launch-pin spine (99aa5f6b11 intent fields, 22e2fa5e49 launch capture, b68c8066dd provenance, 37b4f315c1 router propagation); ticket read-only, no sche" — bearing: constrains
- 261217-bug-compaction-boundary-unanswered-steer-carryover (2026-12-17, commit): "Phase 2 of 261217-bug-compaction-boundary-unanswered-steer-carryover requires preserving distinct receipts and sender attribution. Project only checkpoint history because projecting live deliveries ca" — bearing: constrains
- 261214-bug-compaction-hard-cap-latch-and-post-cap-drain (2026-12-14, commit): "Autonomous develop merge per owner standing directive (3788)=a and 2026-12-14 01:23Z authorization from peer lead id:cardiacboundlessdiametergoldmine RTM; included in v0.55.8 cut to ship the P0 hard-c" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/compaction.go |
| scope.surface | internal | agents-plugin-tool/internal/wsagent/compaction.go#L451-L779; existing same-package declarations and callers |
| scope.new_public_symbol | no | Decisions: preserve existing exported and unexported symbols |
| scope.new_type_contract | no | Decisions: preserve existing JSON, type, wire, store, and runtime contracts |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/lead_compaction_restart_queue_test.go#L50-L456; agents-plugin-tool/internal/wsagent/workflow_mode_acceptance_test.go |
| complexity.reuse_points | confirmed | agents-plugin-tool/internal/wsagent/compaction.go#L451-L779; existing same-package declarations and callers |
| complexity.side_effect_risk | moderate | Compaction persistence, session rotation, idle handling, and teardown declarations move; agents-plugin-tool/internal/wsagent/compaction.go |
| risk.correctness | moderate | Verbatim split requires complete declarations, attached comments, imports or fragment order; agents-plugin-tool/internal/wsagent/compaction.go |
| risk.fit | low | Owner-confirmed (6927)=a and (6928)=a; umbrella 261127 Decisions; this ticket Decisions and Phase 1 enumerate mappings |
| risk.test | moderate | Phase 1 lists existing regression commands; behavior suites are not run during ticket preparation; agents-plugin-tool/internal/wsagent/lead_compaction_restart_queue_test.go#L50-L456; agents-plugin-tool/internal/wsagent/workflow_mode_acceptance_test.go |
| risk.security_or_contract | moderate | Preserve all existing contracts for Compaction persistence, session rotation, idle handling, and teardown; agents-plugin-tool/internal/wsagent/compaction.go |

## Phases

### Phase 1: Split `compaction.go` Into 5 Cohesive Files `<= 30 KiB`

Move declarations verbatim from `agents-plugin-tool/internal/wsagent/compaction.go` into the 5 same-package files listed under `## Decisions`, adding minimal `package wsagent` and `import (...)` headers to the 4 new files and removing unused imports from `compaction.go`:

- `compaction.go` (`L1–776`, `27,446 B`)
- `compaction_policy.go` (`L777–1269`, `16,338 B`)
- `compaction_idle.go` (`L1270–1645`, `15,038 B`)
- `compaction_rotate.go` (`L1646–2160`, `20,628 B`)
- `compaction_events.go` (`L2161–2594`, `15,797 B`)

Out of scope: any logic/comment cleanup unrelated to the split, `runner_conv.go`, warm-branch files (`children.go`, `backend.go`, `ephemeral_pool.go`), and `.gitattributes`.

Verification:
1. `(cd agents-plugin-tool && go vet ./internal/wsagent)`
2. `(cd agents-plugin-tool && go test -count=1 ./internal/wsagent -run 'Compact|Compaction|WorkflowMode')`
3. `(cd agents-plugin-tool && go test -race -count=1 ./internal/wsagent)` (run via `ws/exec.locked`)
4. Confirm `wc -c <= 30,720 B` on all 5 `agents-plugin-tool/internal/wsagent/compaction*.go` files.

### Result (0017765561b8) - 2026-12-24

- **Landed (`0017765561b8a2e561024ee1353e02c1dd3435c0`):** Mechanically split `agents-plugin-tool/internal/wsagent/compaction.go` (`95,247 B`, `2,594` lines) verbatim into 5 same-package Go files (`T0 transparent`, zero behavior/signature/JSON-tag/comment/test/`.gitattributes` changes):
  - `agents-plugin-tool/internal/wsagent/compaction.go`: `27,193 B` (`26.56 KiB`)
  - `agents-plugin-tool/internal/wsagent/compaction_policy.go`: `16,590 B` (`16.20 KiB`)
  - `agents-plugin-tool/internal/wsagent/compaction_idle.go`: `15,178 B` (`14.82 KiB`)
  - `agents-plugin-tool/internal/wsagent/compaction_rotate.go`: `20,942 B` (`20.45 KiB`)
  - `agents-plugin-tool/internal/wsagent/compaction_events.go`: `15,968 B` (`15.59 KiB`)
- **Verification:**
  - `wc -c`: all 5 files `<= 30,720 B` (max `27,193 B`).
  - `gofmt -l`: clean; programmatic body reconstruction vs `532b975912a7467aebe7aca2d8394f93c22d54c5:agents-plugin-tool/internal/wsagent/compaction.go` lines `23..2594`: exact byte-for-byte match.
  - `(cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go vet ./internal/wsagent)` and `GOOS=windows go vet ./internal/wsagent`: PASS.
  - `(cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -count=1 ./internal/wsagent -run 'Compact|Compaction|WorkflowMode')`: PASS (`49.498s`).
  - `(cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/wsagent -run 'Compact|Compaction|WorkflowMode')`: PASS (`69.861s`).
  - `(cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -count=1 -timeout 15m ./internal/wsagent)` (`ws/exec.locked`): PASS (`663.667s`).
  - Unfiltered full-package `-race` (`ws/exec.locked`): ran twice (`-timeout 25m` completed in `16m05s` with 0 data races and 3 pre-existing macOS Go 1.26.2 TSan-fork/load flakes—`TestQuotaContinuationDefaultOffAndWerkPlanPauseRules` TSan exit 66, `TestWorkflowModeProjectionResolve`, `TestEphemeralCallLogT12ContextClassificationAndImmediateHandoff`—all passing 2/2 in isolation under `-race -count=2`, `5.710s`; `-parallel 8` hit documented macOS Go 1.26.2 TSan `syscall.forkExec` pre-exec hang on `TestCutoverDurableTurnPreservedAndResumedAfterServing` plus one pre-existing `c.rec` data race in `TestCompactionTimingCommitsPendingAccountSlotAllHarnesses/agy_dashboard_compact_commits_pending_slot`, `appendRestoreInstructions` vs `enqueueInputLocked`, untouched verbatim lines—left unmodified per verbatim-split scope and reported to lead for separate tracking).
- **Review (`full`, 4 `:large` read-only lenses on `532b975912a7..0017765561b8`):** `correctness` clean (`c6b49b08-01-findings.md`), `fit` clean with 1 Minor import-group blank-line style note (`066a2077-01-findings.md`), `test` clean (`4702503a-01-findings.md`), `performance` clean (`9e382171-01-findings.md`). Authenticated clean `:large` `ws/review.receipt` entries recorded for `0017765561b8a2e561024ee1353e02c1dd3435c0`.
