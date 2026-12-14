---
title: 압축 회전 지연 시 압축 배지·구분선 분리 및 감사 팝업 클릭 무반응 수정
review-posture:
  design: pending
  completeness: pending
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 104bf8eda56cb818
completed: 2026-12-14
---

# Fix compaction badge and divider split when external session rotation exceeds 10s

## Background

When an external session compaction rotation takes longer than 10 seconds to retire the old harness process and spawn the replacement process, the dashboard conversation timeline splits the compaction record: a standalone `.au-hid.au-kind-compaction` row appears above the purple compaction divider pill, and the divider loses `data-has-audit` so clicking the purple pill does nothing.

Verified root causes:
1. **Backend (`agents-plugin-tool/internal/wsagent/compaction.go`):** `finishExternalSessionRotation` stamps `cut.At` (via `c.r.opts.Now()` / `time.Now()`) when constructing `cut` with `wsaudit.NewEnvelope(..., wsaudit.KindCompaction)` *before* calling `c.retireCompactionProcess()` and `start(fresh, rp.Definition, false)`. Later, `committer.commitAuditCheckpoint` (`agents-plugin-tool/internal/wsagent/stream.go#L213` -> `auditCapture.commitCheckpoint` / `writeCheckpoint` in `agents-plugin-tool/internal/wsagent/audit_capture.go#L309-350`) preserves the pre-retire `cut.ev.At`, while `c.compactEvent(...CompactEnd)` / `c.apply(...CompactEnd)` (`agents-plugin-tool/internal/wslive/state.go#L638-660`, `agents-plugin-tool/internal/wslive/ring.go#L174-183`) creates the `RingCompact` divider stamped at completion time. Whenever process retirement and respawn exceed 10 seconds, `RingCompact`'s rendered `data-at` trails `cut.At` by more than 10 seconds.
2. **Frontend (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-plan.js`):** `auAssignCompactionOwners` marks `cut` (`Subkind` `"auto"` / `"manual"`) as closing its cycle (`cyc.closed = true`, `cyc.endAt = cut.at`), and in Step 2 rejects any candidate divider where `cyc.closed && auDeltaMs(cand.at, cyc.endAt) > AU_COMPACT_POST_SKEW_MS` (`10000` ms). Consequently, both slow new rotations and already-persisted historical sessions with a >10s gap fail divider pairing and render as split unclickable rows.

## Decisions

- `(3860)` Fix both backend timestamp alignment and frontend historical divider pairing in one unified bug ticket:
  - **Backend:** Refresh `cut.At` using the runner's clock after `start(fresh, ...)` succeeds and immediately before `commitAuditCheckpoint` and `CompactEnd` emission in `finishExternalSessionRotation`, so new compaction audit envelopes align with `RingCompact`'s completion timestamp regardless of process retirement or respawn latency.
  - **Frontend:** Relax the post-close forward divider tolerance in `auAssignCompactionOwners` when a `RingCompact` divider trails `cyc.endAt` with no intervening compaction cycle or divider (remaining within the existing `AU_COMPACT_PRE_MS` ceiling), so historical sessions persisted before the backend fix re-attach cleanly into the clickable purple compaction pill (`data-has-audit`).
  - **Rejected:** Backend-only fix (leaves historical sessions split and unclickable) and frontend-only tolerance without backend alignment (leaves distorted audit-vs-divider timestamps on new slow rotations).
- **Compatibility tier:** **T0 (transparent).** No MCP tool/argument, `/mcp` hello, ring storage layout, or config manifest field changes. `cut.At` remains a standard `wsaudit.Envelope.At` RFC3339Nano timestamp, and frontend divider pairing is client-only.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Before editing, read applicable implementation convention manuals: `ai-docs/manuals/testing.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/frontend-authoring.md`, and `ai-docs/manuals/shipped-surface-boundary.md`.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-plan.js` is canonical classic JS (no TypeScript source under `agents-plugin-tool/frontend/src/`); keep it in place and do not convert it to TS in this fix.
- Preserve injectable clock semantics (`c.r.opts.Now()`) in `finishExternalSessionRotation` rather than bypassing it with raw `time.Now()`.
- Preserve strict cycle-isolation invariants in `auAssignCompactionOwners`: never attach a closed compaction cycle to a divider across an intervening compaction cycle or an already-claimed/intervening divider, and stay bounded by the existing `AU_COMPACT_PRE_MS` (`300000` ms) window.
- Follow `ai-docs/manuals/testing.md`: use injectable clocks in Go tests and deterministic timestamps in JS tests — no wall-clock sleeps.

## Prior Decisions

- 58d4560eb9 (2026-12-13, commit): "dashboard-audit-plan.js splits compaction cycles on unlabeled end markers (cur.hasUnlabeledEnd) or post-skew gaps instead of merging consecutive manual compactions." — bearing: constrains
- b8d0578d08 (2026-12-13, commit): "replaced per-event symmetric nearest-divider assignment in dashboard-audit-plan.js with two-step cycle partitioning + causal divider matching (auAssignCompactionOwners)" — bearing: constrains
- b880358e41 (2026-12-13, commit): "Added pure auSelectCompactionPrimaryEvent helper in dashboard-audit-plan.js preferring non-estimated kind=compaction with output, then any owned event with output" — bearing: supports
- 261214-bug-compaction-ui-status-indicator (2026-12-14, commit): "Compatibility tier T0/T1 (RAM-only AgentSessionMeta.Compacting + conv.applyRAM early CompactStart, zero disk/ring schema change)." — bearing: supports
- 261213-feat-compaction-medium-lever-and-transcript-search (2026-12-14, commit): "Invariants across retire -> summarize -> respawn: compactCommand, summaryPending (retired=true) and cmpActive stay set and the inbox stays held; finishExternalSessionRotation runs with c.proc == nil" — bearing: constrains
- 261214-bug-compaction-hard-cap-latch-and-post-cap-drain (2026-12-14, commit): "finishExternalSessionRotation and compactEvent intentionally stay in compaction.go to minimize merge overlap with 261214-feat-trim-compaction-mechanical-context (wsagent rotation paths)." — bearing: supports
- 261212-bug-unify-hosted-compaction-session-rotation (2026-12-13, Result (6ebb3138ff) - 2026-12-13): "**Harness-switch fix** in `6ebb3138ff`: `finishExternalSessionRotation` arms the floor check only when `req.target == nil`." — bearing: constrains
- 261214-feat-worker-compaction-steer-reliability-and-wording (2026-12-14, commit): "Decision (2975): the deferred re-run calls steerWorkerMilestone only, never steerCompaction(true): an MCP call end is not a tool boundary" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsagent/compaction.go`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-plan.js`, `agents-plugin-tool/internal/wsagent/ws_managed_compaction_test.go`, `agents-plugin-tool/internal/wsdashboard/frontend-audit-rows.test.js` |
| scope.surface | internal | `conv.finishExternalSessionRotation` in `compaction.go` and file-scoped `auAssignCompactionOwners` in `dashboard-audit-plan.js` |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | none (`wsaudit.Envelope.At` and `RingCompact` event schema unchanged) |
| scope.test_surface | existing | `agents-plugin-tool/internal/wsagent/ws_managed_compaction_test.go`, `agents-plugin-tool/internal/wsagent/compaction_rotation_test.go`, `agents-plugin-tool/internal/wsdashboard/frontend-audit-rows.test.js` |
| complexity.reuse_points | confirmed | reuses `c.r.opts.Now()`, `wsaudit.Envelope.At`, and `AU_COMPACT_PRE_MS` / `auDeltaMs` / cycle partitioning in `auAssignCompactionOwners` |
| complexity.side_effect_risk | moderate | changes post-spawn checkpoint timestamp timing in `finishExternalSessionRotation` and Step 2 cycle-to-divider pairing in `auAssignCompactionOwners` |
| risk.correctness | moderate | relaxing post-close divider tolerance in `auAssignCompactionOwners` could mis-pair adjacent or empty compaction cycles if intervening-cycle guards miss an edge case |
| risk.fit | low | follows existing `c.r.opts.Now()` usage in `compaction.go` and two-step cycle partitioning in `dashboard-audit-plan.js` |
| risk.test | moderate | needs deterministic `Now` clock-advance test across `retireCompactionProcess`/`start` and multi-cycle skew regression cases in `frontend-audit-rows.test.js` |
| risk.security_or_contract | low | T0 internal timestamp alignment and client-only pairing tolerance with no auth, store schema, or external protocol changes |

## Phases

### Phase 1: Align rotation audit checkpoint timestamp and relax historical divider pairing

1. **Backend timestamp refresh (`agents-plugin-tool/internal/wsagent/compaction.go`):**
   - In `finishExternalSessionRotation` (find via `finishExternalSessionRotation` / `commitAuditCheckpoint`), refresh `cut.At` (via the runner's clock helper, e.g., `c.r.opts.Now()` fallback `time.Now()`) after `start(fresh, rp.Definition, false)` succeeds and right before `committer.commitAuditCheckpoint` and `CompactEnd` emission.
   - Confirm sibling compaction paths (`startPooledRotation` in `pooled_compaction.go`, `recordInferredCompaction` in `compaction.go`) do not stamp a `KindCompaction` audit envelope ahead of a slow retire/respawn boundary.
2. **Frontend historical divider pairing (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-plan.js`):**
   - In `auAssignCompactionOwners` Step 2, relax the `cyc.closed && auDeltaMs(cand.at, cyc.endAt) > AU_COMPACT_POST_SKEW_MS` rejection when `cand` is a trailing `RingCompact` divider within `AU_COMPACT_PRE_MS` and no subsequent compaction cycle starts before `cand.at` (and no earlier unclaimed divider already matched `cyc`), so historical slow-rotation sessions attach `cut` to the purple compaction divider (`data-has-audit`) without rendering a standalone `.au-hid.au-kind-compaction` row.
   - Keep Step 1 cycle partitioning and multi-cycle separation intact so distinct compactions remain separated on their own dividers.
3. **Verification:**
   - Add a Go unit test in `agents-plugin-tool/internal/wsagent/` (alongside `ws_managed_compaction_test.go` / `compaction_rotation_test.go`) that advances the injectable `Now` clock by >10s (e.g., +25s) across `retireCompactionProcess` / `start(fresh, ...)` and asserts `cut.At` matches the post-`start` `Now()` completion time (alongside `RingCompact` / `CompactEnd` emission) rather than pre-retire time (`agents-plugin-tool/internal/wslive/ring.go#L165-183` uses `wslive.ringNow` for disk ring stamps).
   - Add JS unit tests in `agents-plugin-tool/internal/wsdashboard/frontend-audit-rows.test.js` covering:
     - Historical slow rotation where `RingCompact` trails `cut.At` by >10s (e.g., 25s–90s) with no intervening cycle/divider -> attaches cleanly to the purple divider with `data-has-audit` clickable and zero standalone `.au-hid.au-kind-compaction` row.
     - Distinct consecutive compaction cycles (or an intervening cycle before a later divider) -> do not cross-attach or merge onto the wrong divider.
     - Existing `auAssignCompactionOwners` and badge-click tests remain green.
   - From `agents-plugin-tool/`, run targeted Go tests (`./internal/wsagent/...`, `./internal/frontendcontract/...`, targeted `./internal/wsdashboard/...`), `node frontend/build.mjs --install`, `node --test internal/wsdashboard/frontend-audit-rows.test.js`, and `python scripts/generate-package-assets.py --check`.

### Result (c915911b08) - 2026-12-14

- **Backend (`16823feb99`):** `finishExternalSessionRotation` re-stamps `cut.At` from `c.r.opts.Now()` (fallback `time.Now()`), UTC, after `start(fresh, ...)` succeeds and before `commitAuditCheckpoint` / `CompactEnd`. Sibling paths checked: `recordInferredCompaction` stamps at observation with no retire boundary; `startPooledRotation` emits no `KindCompaction` envelope.
- **Go test (`3fe1045e3a`):** `TestWSManagedRotationRestampsAuditCheckpointAfterSlowRetireAndRespawn` (`ws_managed_compaction_test.go`) advances the injectable clock +10s on retire and +15s on respawn, then asserts the committed audit `At` equals the post-start UTC time. It fails without the fix (At = pre-retire time) and passes with it, including under `-race`.
- **Frontend (`c915911b08`):** `auAssignCompactionOwners` Step 2 now accepts a closed cycle's trailing divider beyond `AU_COMPACT_POST_SKEW_MS` (still within `AU_COMPACT_PRE_MS`) only when no later same-partition cycle starts at or before it and no other compaction divider (failed or not, claimed or not) lies strictly between `cyc.endAt` and the candidate. Step 1 partitioning is unchanged. New tests cover auto +25s and manual +90s attaches, the >300s ceiling, an intervening cycle, and intervening divider cases including a failed divider.
- **Verification:** `go test ./internal/wsagent/... -count=1` ok (183s); `node --test internal/wsdashboard/frontend-audit-rows.test.js` 55/55; `node frontend/build.mjs --install` ok (0 new warnings; 1 pre-existing bundle-size note on untouched `remote-chat.mjs`); `generate-package-assets.py --check` ok; `npm run --prefix frontend verify` ok; `go test ./internal/frontendcontract/...` ok; `go test ./internal/wsdashboard/ -run 'Asset|Audit|Frontend'` ok.
- **Review (lite + performance):** both clean. Minor findings left unfixed: a redundant `time.Now()` before the `opts.Now` override; `nextCycleStart` ignores a divider-less intervening cycle from the opposite failed partition (rare, conservative); the Go test does not assert the RingCompact timestamp itself (`wslive.ringNow` is unexported).
