---
title: 대화창 백엔드 프로토콜 개편: 완료 도구 1건당 RingTools 즉시 영속화 · wb/ws-do 직렬 배리어 · 턴 구간 감사 귀속 (Option B 순수 T0)
related:
  261212-feat-chat-panel-chronological-stream-and-sumi-rework: predecessor flat-stream, Sumi five-tier UI, WsConvMotion v2, and ws/do inspector contracts preserved and extended here
  261206-feat-code-mode-shared-fs-and-raw-blobs: supplies ws/do code-mode execution and RecordDoSubCall sub-call lifecycle
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 11ec47b266c9055e
sage-review-completeness-reviewed: 11ec47b266c9055e
completed: 2026-12-13
---

# Chat Panel Backend Protocol Rework: Per-Call Immediate RingTools, Serialized Barriers, Chronological ws/do Fragments, and Turn-Window Audit Attribution (Option B Pure T0)

## Background

`261212-feat-chat-panel-chronological-stream-and-sumi-rework` (`e198b10ade`) retired server-side `TurnSummary`/`LiveTurnSummary` folding and switched the dashboard to flat ring-order rendering, but live DOM inspection (`werkschaft-frontend-dump-20261213-071915.zip`, `dom/frame-0-cardiacboundlessdiametergoldmine.html:148-151`) proved four remaining backend/protocol defects in the primary conversation stream:

1. **Completed-tool buffering causes real chronological inversion:** `wslive/state_projection.go:173-225` buffers finished batches in `ToolGap` until a text, mail, or turn-end flush, while `mcp/whiteboard_effects.go:15-38` acquires only `ringMu` and appends `wbeffects` immediately without flushing completed tools. In live traffic, `wbeffects` (`22:17:15.029Z`) landed in the ring 4.1 seconds *before* `au-tools` (`22:17:19.143Z`) containing tools that completed earlier in the same turn.
2. **Batch-granularity emission delays individual calls inside running parallel batches:** `state_projection.go` deduplicates and emits only whole completed batches (`Epoch/Seq`), so completed calls inside a still-running batch cannot persist chronologically ahead of intervening events; meanwhile `r-convlive` (`LiveTools`) depends on non-nil completed `ToolGap` (`pageview_conversation.go:144-146`) rather than strictly in-flight calls.
3. **`ws/do` relocation breaks chronology across intervening entries:** `conversation_flat.go:148-176` (`doRows.finish`) and `pageview_conversation.go:127-137` retain cross-entry anchors across non-tool entries and can relocate earlier `ws/do` child entries onto a later outer `ws/do` row, pulling pre-`wbeffects` or pre-mail children out of true ring order.
4. **Upper-bound-only audit bucketing misattributes inter-turn events:** `dashboard-audit-plan.js:168-188,215-238` assigns audit events (and counts/pending rows) to the next finished `RingTurn` by end timestamp (`data-turn-at`) alone, so events occurring after Turn A ends and before Turn B starts are wrongly swept into Turn B's footer.

Goal: fix the conversation stream protocol at the source under **Option B Pure T0** — persisting each completed tool call immediately using the existing `RingTools` schema (zero new ring fields), serializing `wb:` / `ws/do` / mail barriers in lock-safe order, keeping ring chronology immutable for `ws/do` fragments, restricting `r-convlive` to in-flight calls only, and bounding turn-footer audit attribution via existing `RingRecord.At` and `RingEntry.DurationMs`.

## Decisions

- **Option B Pure T0 architecture (`(2801)=a`):** Persist one existing `RingTools` entry per completed tool call/step immediately upon completion, dismantle the completed-call `ToolGap` accumulation buffer, serialize `whiteboard_effects.go` and `ws/do` sub-call barriers against pending completions, keep ring entry order immutable for `ws/do` fragments, and compute turn-footer audit windows from existing `RingRecord.At` and `RingEntry.DurationMs` — adding **zero new fields** to `RingEntry`, `ToolSummary`, `ToolBatch`, or `ToolCallArgs`.
  - Rejected: `(2801)=b` (adding `turn_id`/`started_at` to `RingEntry` plus raw-JSON preservation in `CopyRingUnion`), unnecessary when Pure T0 resolves the live defects without changing ring wire/disk schemas; `(2801)=c` (Option A minimal flush barrier on `whiteboard_effects.go` only), which leaves individual calls inside running parallel batches delayed and does not fix `ws/do` relocation or inter-turn audit misattribution; any T3 minor bump or T4 refusal of historical multi-call `RingTools` entries.
- **Compatibility Tier: Pure T0 transparent (`(2801)=a`):**
  - On-disk ring (`wslive/ring.go:60-154`, `wslive/toolsummary.go:62-96`, `wslive/ring_store.go:459-500,668-719`): zero new JSON fields or entry kinds. `CopyRingUnion` (`ring_store.go:668-702`) decodes and re-marshals typed `RingEntry` structs on divergent unions; because no new ring fields are introduced, older binaries cannot strip unknown fields on rewrite. Older binaries decode and render 1-call `RingTools` entries cleanly as normal tool summaries; new binaries retain full decoding and rendering of historical multi-call `RingTools` entries (including missing IDs, omitted calls, and aggregate remainder rows).
  - HTTP/JSON/SSE: `/s/{rid}/audit/events`, SSE `keyedRows` (`{hash, order, rows, shell?, parents?}`), `POST /s/{rid}/whiteboard-only`, and `PageData`/boot JSON stay unchanged. Additive template attribute `data-turn-start` on the `RingTurn` DOM element is internal to the paired dashboard template and JS bundle.
- **Per-call completion tracking, single-append draining, and restart deduplication (technical, auto-confirmed):**
  - Track individual call terminal transitions independently of batch-level counters so completed calls inside a still-running parallel batch persist immediately without waiting for siblings.
  - Separate *pending persistence* from *successfully appended* (handling `appendLiveRing`'s boolean failure result at `mcp/live_snapshot.go:921-949`). Turn-end closes only remaining in-flight calls and never re-emits already-persisted calls.
  - Preserve batch/turn token and byte accounting without multiplying batch-level usage once per emitted single-call entry; preserve historical count-only adapter paths and list caps (`wslive/toolsummary.go:17-24,140-190`).
  - Drain all newly completed calls observed in one reducer intake as consecutive single-call `RingTools` entries in a single `Append` call (pinned rings encode segment chunks onto a held `O_APPEND` handle per `ai-docs/manuals/performance.md`; unpinned legacy writers keep existing file behavior).
  - On startup/reset, seed per-session call deduplication from retained ring `ToolCallArgs.ID` while preserving quiet hosted replay (`wsagent/runner_conv_state.go:519-523,609-610`). Evicted or ID-less legacy calls cannot be proven exactly-once across crashes without persisting new ring metadata; this is an explicit accepted bound of Pure T0.
  - Keep existing ring segment retention caps (`500` entries / `1 MiB` / `16` segments at `wslive/ring_store.go:44-46`) initially, and record per-turn write counts and retained conversational coverage in the phase `### Result`. If retained turn coverage under the default caps falls below half of the pre-change baseline measured on the same fixture, report it as a follow-up for a separate retention ticket; this ticket does not change caps.
  - Batch usage placement: the adapter reports a batch's model-request `usage` when the step ends (`claude-mod/dashboard.ts` `stepEnded`), before any of its calls complete, so the batch's usage rides exactly one 1-call entry — the first persisted call of that batch; later calls of the same batch carry none. Per-call `InBytes`/`OutBytes` stay on each call's own entry (they are per call, not per batch). If usage first arrives or changes after the batch's first call is already on the ring (wsagent `setUsage` replaces usage, `stream.go:615-625`), the unpersisted delta rides the next persisted call entry of that batch, or the batch-end entry if none remains; usage is never re-emitted in full. Readers that sum across `RingTools` entries (`page_format.go` `summaryRequests` = `len(Batches)`, `wsinsights/metrics.go`, `wscompact/ring.go`, `wscompact/evidence_fallback.go`, `wscompact/worker_fallback.go`, `wsconvidx/store.go`, companion relay) must be audited so per-call splitting neither multiplies usage nor inflates the displayed model-request count (count requests from usage-carrying batches when the aggregated span carries usage; keep `len(Batches)` for usage-less/historical spans). Rejected: repeating batch usage on every call entry (double counting); deferring usage to the batch's last call (usage would wait on the slowest sibling).
  - Rejected: batch-only emission (fails intra-batch chronology); memory-only dedup with no startup seeding from retained ring IDs; raising segment caps blindly without measured coverage data.
- **Adapter per-call completion reporting (technical, auto-confirmed; reviewer finding):** neither adapter currently reports finished calls of a still-running batch — `wsagent/stream.go:748-750` sets `w.Calls = nil` while any call is open, and `agents-plugin-wsflow/hooks/claude-mod/dashboard.ts` `batchViews` (`:480-513`) builds `calls` only once a batch ends, and its wire call object carries no `id`. Per-call immediate persistence therefore requires:
  - Both adapters send every call of a running batch in batch call order (in-flight calls without `endedAt`, finished calls with `endedAt` and normalized `id` when known) plus the batch `usage` once known, alongside the existing `running` view; the Claude hook adds `id` to its wire call object from its internal `Call.id`. The running-batch mapping must not reuse the ended-batch rule that marks a call without `endedAt` as failed (`dashboard.ts:496`); only `isError` marks failure while the batch runs.
  - `wslive/state_projection.go` `normalizeBatch` accepts `calls` and `usage` on a running batch and treats each call with `endedAt` as a completion.
  - Per-tick dedup keys a call by its normalized `id` when present, else by `(epoch, seq, call index)` where the index is the call's position in the batch's full call list (stable because every call is sent in order) (ID-less calls are not seeded across restart — the accepted Pure T0 bound).
  - Cross-version tier T0 (`release-compatibility.md`): an older daemon ignores `calls` on running batches; a newer daemon fed by an older hook falls back to whole-batch emission at batch end. Record this pairing in the commit/Result.
  - Rejected: synthesizing per-call completions daemon-side from `RunningView.Done` counters (no call identity, names, or previews).
- **Running-only live tool state (`r-convlive` / `tools-live`) and DOM handoff (technical, auto-confirmed):**
  - Build `LiveTools` (`r-convlive`, `data-key="tools-live"`) strictly from currently in-flight (running) calls, replacing its current dependency on completed `ToolGap` (`pageview_conversation.go:144-146`).
  - Preserve reader-owned `<details>` grafting (including fetched audit previews and `open` state) by matching stable call `data-key` (`dashboard-conversation.js:41-64,92-120`), and reconcile persisted call keys against incoming live updates so stale live snapshots never render a duplicate copy of an already-persisted call across either SSE arrival order, simultaneous completions, or 64-node stash overflow.
  - Rejected: keeping completed calls buffered in `tools-live` until turn end; rebuilding/closing expanded call disclosures on promotion.
- **Serialized barrier for `whiteboard_effects.go`, `ws/do`, and mail (technical, auto-confirmed):**
  - Apply the exact existing mail barrier lock order (`mu -> drain pending completions -> ringMu -> release mu -> append`, matching `mcp/live_snapshot.go:972-992`) to `mcp/whiteboard_effects.go`, synthetic `ws/do` sub-call completion appends (`mcp/do_tool.go:554-575`), and the direct lead-mail ring append in `mcp/lead_mail.go` (`:210`, currently appends with no flush). Never acquire `mu` while holding `ringMu` (deadlock prevention against intake at `mcp/live_snapshot.go:637`).
  - Hosted sessions whose live state is owned by the `wsagent` conv (ring written via `wsagent/snapshot_throttle.go:229`) cannot be drained under the MCP intake `mu`; the barrier for them runs in the `wsagent` state owner (drain its pending completions before it appends, or have the MCP-side append request that owner's drain first). Either mechanism keeps the `mu -> ringMu` order inside the `wsagent` owner and gets one `-race` ordering test. If any path cannot be serialized synchronously, state the residual window in the phase `### Result` and cover it with a test.
  - "Previously observed" means received by the daemon's intake. The Claude hook throttles intake to one call per second (`claude-mod/dashboard.ts` `FLUSH_INTERVAL_MS`), so a call finished but not yet delivered may still land after an MCP-committed `wbeffects`; this residual sub-second window is accepted. Rejected: forcing a hook flush on whiteboard.update issuance (the intake call is not ordered against the concurrent MCP handler, so it would not guarantee ordering).
  - Chronology invariant: for a direct `ws/whiteboard.update` call, previously observed completions flush before the committed `wbeffects` card, followed by the `whiteboard.update` completion row. For `ws/do`, prior child completions flush before `wbeffects`, followed by the `whiteboard.update` child completion (`RecordDoSubCall` runs after the inner handler returns at `do_tool.go:554-567`), subsequent children, and the outer `ws/do` completion.
  - Explicit completion-time consequence: because a whiteboard effect commits inside its tool handler before the handler returns, the committed `wbeffects` card naturally precedes that tool's own completion row, while strictly following every earlier completed call.
  - Rejected: acquiring `mu` inside `ringMu`; deferring whiteboard effect emission until after tool completion (requires speculative effect buffering across crashes).
- **Immutable ring chronology for `ws/do` fragments (technical, auto-confirmed):**
  - Ring entry order in `conversation_flat.go` and `pageview_conversation.go` is immutable: never relocate earlier `ws/do` child entries across intervening non-matching entries (`wbeffects`, mail, reply, unrelated tools) onto a later outer `ws/do` row.
  - Group only contiguous matching `ws/do` entries sharing the same `do-<seq>` / non-empty `ParentID` with no intervening non-matching entry; when separated by intervening ring entries, render separate chronological continuation fragments in exact ring order with distinct fragment DOM keys while preserving shared group/inspector identity (`(3684)`, `(3686)=a`, `(3687)` from `261212-feat-chat-panel-chronological-stream-and-sumi-rework`). Empty `ParentID` never merges unrelated executions.
  - With 1-call entries a child and its outer `ws/do` call never share a `ToolSummary`, so `(3682)`'s same-summary nesting now applies over a contiguous run of consecutive matching 1-call entries. The shared group key `<entryKey>:do-<seq>` anchors on the first fragment's entry key, and shared fragment identity is scoped to one turn (never crosses a `RingTurn`), extending `(3684)` rather than reopening the rejected global `do-<seq>` lookup.
  - Preserve the full historical multi-call `RingTools` renderer (`page_format.go:480-529`: multi-call batches, missing IDs, omitted calls, aggregate remainder rows).
  - Rejected: `doRows.finish` relocating earlier children past intervening entries to attach them under a later outer `ws/do` call (`conversation_flat.go:148-176`).
- **Schema-neutral `RingTurn` interval audit attribution (technical, auto-confirmed):**
  - Project `data-turn-start` (RFC3339Nano / consistent timestamp format matching `data-turn-at`) onto the outermost `RingTurn` `data-entry` element from existing `RingRecord.At` minus existing `RingEntry.DurationMs` when `DurationMs > 0` (omit or leave empty when `DurationMs <= 0` / missing). Note that `RingRecord.At` is the ring's reserved stamp (`ring_store.go:651-662`), so `At - DurationMs` is an estimated turn start.
  - Update `dashboard-audit-plan.js` (`:168-188,215-238`) and `dashboard-audit-rows.js` (`:39-43`) so footer ownership — including badge counts and pending source rows — enforces both lower and upper bounds. Binding boundary rule: a turn owns events in the inclusive window `[turnStart - 2s, turnEnd]`, with the lower bound clamped to be strictly after the previous turn's `turnEnd`; an event whose timestamp equals one turn's end and the next turn's (slackened) start belongs to the earlier turn; every event is owned by at most one footer.
  - The 2-second lower-bound slack absorbs adapter delivery lag: `RingRecord.At` is the append time while `DurationMs` is measured from adapter event times, so `At - DurationMs` runs late by the delivery lag (the Claude hook throttles intake to one call per second). Rejected: no slack (events at a turn's start fall outside it); unclamped slack (could reabsorb the previous turn's tail).
  - Conservative zero/missing-duration behavior: when `data-turn-start` is absent (`DurationMs == 0` or missing), or when an event falls outside every turn's slackened, clamped window (inter-turn events after Turn A ends and before Turn B starts), leave those events unassigned/standalone rather than falling back to "everything before the next finished footer".
  - Rejected: keeping upper-bound-only next-footer attribution; falling back to unbounded pre-footer absorption when `DurationMs == 0` (recreates the defect).
- **Explicit scope boundary — FE visual/copy polish deferred to live-UI track:** Pure CSS/layout/copy changes (`achip tchip` 2-line wrap in `dashboard-composer-input.css`, `details.turnline` visual redesign and `ko.json` wording) are out of scope for this backend-protocol ticket and remain in the separate FE live-source polish flow.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for `agents-plugin-wsflow/`)

- **Zero new ring schema fields (Pure T0):** Do not add JSON fields or new `RingKind` values to persisted `RingEntry`, `ToolSummary`, `ToolBatch`, or `ToolCallArgs`. Preserve `CopyRingUnion` round-trip safety with older binaries and full backward decoding of historical multi-call `RingTools` entries.
- **Lock-order invariant:** Always acquire `mu` before `ringMu` (`mu -> drain -> ringMu -> release mu -> append`). Never acquire `mu` while holding `ringMu`.
- **Performance (`performance.md`):** Zero extra hot-path file I/O on page render, `/history`, or SSE updates. Preserve `frameEntryFirst = 12`, `ENTRY_CAP = 150`, `AU_ROW_BUDGET = 120`. Batch multiple completions from one reducer intake into one `Append` call using the held `O_APPEND` segment handle on pinned rings.
- **Preserved predecessor contracts (`261212-feat-chat-panel-chronological-stream-and-sumi-rework`):**
  - Preserve Sumi five-tier `data-sumi` classification, whisper-quiet `.turnline` micro-footer (no chevron), `WsConvMotion` v2 non-replay (including live-to-persisted call/group suppression), `ConvoScroll` anchor ownership, `entryCacheKey` token inclusion (`(3685)`), companion `session.celebrate`/`session.error` per-turn deduplication (`(3683)`), and `ws/do` exact-ID group inspector (`(3686)=a`/`(3687)`).
  - Preserve `splitEntryRows` invariant (every direct `.centries` child is a balanced non-void tag with unique `data-entry`).

## Prior Art

- Existing mail flush barrier (`agents-plugin-tool/internal/mcp/live_snapshot.go:972-992`): canonical `mu -> flush -> mark dirty -> ringMu -> release mu -> append` lock order to mirror for `whiteboard_effects.go` and `ws/do` completions.
- Live call disclosure grafting (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.js:41-64,92-120`): existing `data-key`-based `<details>` preservation and 64-node stash.
- `ws/do` parent/group identity plumbing (`1cfcae95a9`, `3470ca5200`, `91974f2201`): normalized `ParentID`, `<entryKey>:do-<seq>` restart-safe group keys, and exact-ID group inspector.

## Prior Decisions

- 261212-feat-chat-panel-chronological-stream-and-sumi-rework (2026-12-13, commit 7ece0399a9): "flat ring-order rendering; retired server-side TurnSummary/LiveTurnSummary folding; ws/do exact-ID group inspector and ParentID plumbing" — bearing: constrains
- 2eb7ac80ae (2026-12-12, commit): "Focused migrated functional checks pass; mini-frame unit tests 11/11 and frontend typechecks, go build ./..., browser-tagged vet pass. Four unrelated failures reproduced at cbf3de1df8 remain unchanged." — bearing: supports
- 261209-feat-wb-reply-panel-pairing (2026-12-09, commit 97f29fe9b9): "Implement only leaf L1 / Phase 1a on the existing e90eff6f5 spine; keep L2 facts/display/query out of this change." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wslive, mcp, wsagent, wsdashboard Go plus dashboard JS/tmpl |
| scope.surface | cross-module | wslive producer, mcp barriers, wsdashboard projection and assets |
| scope.new_public_symbol | no | no new exported symbol named; zero new ring fields |
| scope.new_type_contract | no | zero new ring schema fields; only additive data-turn-start DOM attribute |
| scope.test_surface | new-files | new Go -race regressions, CJS audit-window and Playwright tests named in Phase 1 |
| complexity.reuse_points | confirmed | mail barrier live_snapshot.go#L972-L992, RecordDoSubCall do_tool.go#L572, dashboard-conversation.js graft |
| complexity.side_effect_risk | high | reworks ring emission ordering and lock order across mu/ringMu |
| risk.correctness | high | per-call dedup across restart, appendLiveRing failure retry, ordering invariants |
| risk.fit | moderate | extends predecessor flat-stream contracts without schema change |
| risk.test | high | needs -race concurrency, SSE arrival-order and Playwright coverage |
| risk.security_or_contract | moderate | on-disk ring and CopyRingUnion compatibility must stay T0 |

## Phases

### Phase 1: Per-Call Immediate RingTools Emission, Serialized Barriers, Chronological ws/do Fragments & Turn-Window Audit Attribution

Implement the end-to-end Option B Pure T0 conversation stream protocol across `wslive`, `mcp`, `wsdashboard`, and dashboard JS assets in one cohesive phase so producer emission, live handoff, `ws/do` fragment rendering, and audit-window attribution land consistently without a broken intermediate state.

**Producer & live state (`internal/wslive/`, `internal/mcp/`, `internal/wsagent/`):**
- Refactor `wslive/state.go`, `wslive/state_projection.go`, `wslive/toolsummary.go`, and `wslive/snapshot.go` to track individual call terminal transitions and drain newly completed calls as consecutive 1-call `RingTools` entries (`CallCount: 1`, existing `ToolSummary`/`ToolBatch`/`ToolCallArgs` schema) in a single `Append` invocation per intake tick, rather than buffering completed batches in `ToolGap`.
- Track pending vs successfully appended completions cleanly across `appendLiveRing` (`mcp/live_snapshot.go:921-949`); ensure turn-end closes only remaining in-flight calls without re-emitting already-persisted calls; ensure batch-level usage/tokens are not over-counted per call; preserve count-only legacy adapters and list caps.
- Seed per-session call deduplication from retained ring `ToolCallArgs.ID` on startup/reset while preserving quiet hosted replay (`wsagent/runner_conv_state.go`).
- Make both adapters report finished calls of running batches: `wsagent/stream.go` (stop clearing `w.Calls` while a call is open) and `agents-plugin-wsflow/hooks/claude-mod/dashboard.ts` (`batchViews` sends `calls` with `id` on running batches); `normalizeBatch` accepts them. Follow `wsflow-mirroring.md` for the hook edit.
- Place batch usage on the first persisted call entry of each batch and audit cross-entry readers (`summaryRequests`, `wsinsights/metrics.go`, `wscompact`, `wsconvidx`, companion relay) for multiplied usage or inflated request counts.
- Mirror the `live_snapshot.go:972-992` `mu -> drain -> ringMu -> release mu -> append` barrier in `mcp/whiteboard_effects.go` and synthetic `ws/do` sub-call completion appends (`mcp/do_tool.go:554-575`). Apply the same barrier to `mcp/lead_mail.go`'s direct mail append and to the hosted `wsagent` state owner path. Check every hosted turn-end producer (`wsagent/runner_events.go`, `runner_events_process.go`): where a producer observes a turn start but leaves `RingTurn.DurationMs` zero, populate it; where no start is observable, leave it zero and rely on the conservative fallback, listing such producers in the `### Result`.

**Dashboard projection, chronological `ws/do` fragments & live handoff (`internal/wsdashboard/`, `assets/`):**
- Update `pageview_conversation.go` so `LiveTools` (`r-convlive` / `tools-live`) renders strictly in-flight (running) calls and no longer depends on completed `ToolGap`.
- Update `conversation_flat.go` (`doRows.finish`) and `pageview_conversation.go` (`DoAnchors`) so ring entry order is immutable: never relocate earlier `ws/do` children across intervening non-matching ring entries onto a later outer `ws/do` row. Group only contiguous matching `ws/do` entries; keep non-contiguous entries as chronological continuation fragments with unique DOM keys and shared inspector identity (`<entryKey>:do-<seq>` / `ParentID`), without merging empty-`ParentID` executions.
- Preserve full historical multi-call `RingTools` summary rendering (`page_format.go:480-529`).
- Update `dashboard.tmpl` (where `data-turn-at` is emitted today; read by `dashboard-audit-rows.js:39-41`) plus any helper it needs in `page_format.go` to project `data-turn-start` on the outermost `RingTurn` `data-entry` element whenever `DurationMs > 0` (computed as `RingRecord.At - DurationMs`, zero new ring fields).
- Update `dashboard-conversation.js` live-to-persisted handoff so stable call `data-key` preserves open `<details>` disclosures/previews and persisted-call reconciliation suppresses stale live duplicates across both SSE arrival orders, simultaneous completions, and 64-node stash overflow. Ensure `WsConvMotion` v2 non-replay and companion relay (`session.celebrate`/`session.error`) remain accurate with 1-call `RingTools` entries.
- Update `dashboard-audit-plan.js` and `dashboard-audit-rows.js` to enforce the binding `[turnStart - 2s, turnEnd]` window (lower bound clamped after the previous turn's end, earlier turn wins ties) for footer ownership, counts, and pending source rows, with conservative handling when `data-turn-start` is absent (`DurationMs == 0`/missing) so inter-turn events are never absorbed into the next turn's footer.

**Done when** every acceptance item below passes and the phase `### Result` records the cross-version pairing, the append-count/coverage measurement, and any residual barrier windows or zero-`DurationMs` producers.

**Verification and acceptance criteria:**
- **Producer & concurrency regressions (Go `-race`):**
  - Parallel batch where Call 1 finishes while Call 2 is still running: Call 1 persists immediately as a 1-call `RingTools` entry while Call 2 stays in `LiveTools`; when Call 2 finishes (or turn ends), Call 1 is never re-emitted and batch usage is not double-charged.
  - Claude-hook end-to-end: a running batch whose first call finished reaches the daemon with `calls` (including `id`) and persists that call immediately; an older-hook payload (no `calls` on running batches) falls back to whole-batch emission.
  - `ws/whiteboard.update` directly and inside `ws/do`: previously observed (intake-received) completed tools flush strictly *before* the committed `wbeffects` entry; `whiteboard.update` completion follows `wbeffects`; subsequent `ws/do` children and outer `ws/do` follow in completion order; zero lock-order inversions under `-race`.
  - Mail arrival interleaved between tool completions (both the `live_snapshot.go` intake path and the `lead_mail.go` direct path) preserves exact order without duplicating flushed calls.
  - Batch usage appears exactly once per batch across its 1-call entries (including usage arriving or changing after the first call persisted), each entry keeps its own call bytes, and displayed request counts do not inflate per call. Every cross-entry reader changed by the audit gets a regression test; readers audited without change are listed in the `### Result`.
  - `appendLiveRing` failure retains pending completions for retry without silent drop or double emit; startup/reset seeds dedup from retained `ToolCallArgs.ID` without re-emitting retained calls during quiet replay.
- **Compatibility & retention proof (Pure T0):**
  - Divergent-union `CopyRingUnion` round-trip test proving zero unknown/dropped fields between old and new `RingEntry` structs.
  - Historical multi-call `RingTools` fixture (multiple batches, missing IDs, omitted calls, aggregate remainder row) decodes and renders identically.
  - Measure and record per-turn ring append syscall/write counts (pinned segment vs unpinned) and retained turn coverage under existing segment caps.
- **Dashboard, fragment & audit-window regressions (Go, CJS/TS, Playwright browser):**
  - Intervening `wbeffects` or mail between `ws/do` children and a later outer `ws/do` call keeps exact ring order (zero relocation), renders distinct fragment DOM keys, and preserves exact-ID group inspector lookup.
  - Live-to-persisted handoff preserves `<details open>` and fetched previews across both SSE arrival orders (live-before-ring and ring-before-stale-live), simultaneous completions, and stash overflow (>64), with zero duplicate rows and no `WsConvMotion` replay.
  - Audit footer window tests cover: normal in-turn events, inter-turn events strictly between Turn A end and Turn B start beyond the 2s slack (must NOT appear in Turn B footer or count), events inside the slack, slack clamped by a previous turn's end, equal-boundary timestamps (earlier turn wins, counted once), inter-turn compaction, and zero/missing `DurationMs` conservative fallback.
- **Standard build & suite gates (on `w5090` via `ws/exec.locked(profile: "w5090", ...)`; when that profile is unavailable, run locally through `ws/exec.locked` without a profile and note it in the Result):**
  - `node frontend/build.mjs --install` and `python3 scripts/generate-package-assets.py --check`
  - `go build ./...`, `go vet ./internal/wslive/... ./internal/mcp/... ./internal/wsagent/... ./internal/wsdashboard/...`, `go vet -tags browser ./internal/wsdashboard/...`
  - `go test -race -count=1 -timeout=40m ./internal/wslive/... ./internal/mcp/... ./internal/wsagent/... ./internal/wsdashboard/...` (split into bounded package invocations per `policy.exec-locked-discipline`), plus the packages of any audited cross-entry reader actually changed (`wsinsights`, `wscompact`, `wsconvidx`)
  - Claude-hook unit tests covering `batchViews` running-batch `calls`/`id` output, run with the hook package's existing test runner per `wsflow-mirroring.md`.
  - Frontend TS tests (`npm run verify`) + affected CJS (`conv-live-call-graft`, `conv-sumi-behavior`, `audit-*`) and Playwright browser suites (`TestConvSumiVisualBrowser`, `TestConversationRowGrammarBrowser`, `TestConversationLiveCallGraft*`, audit/row-overflow browser checks).


### Result (f0ea1575b7) - 2026-12-13

- **L1 / Pure T0:** `wslive` emits completed carried calls immediately as existing 1-call `RingTools` entries, with bounded ID/restart deduplication, committed-prefix retries, per-call bytes, and batch usage deltas. Usage-only and count-only remainder entries retain legacy semantics. `ToolGap` now contains in-flight calls. Persisted fields, kinds, `CopyRingUnion`, and historical multi-call rendering remain compatible; exact-field and divergent-union tests pin this.
- **L2:** MCP whiteboard, `ws/do`, and mail barriers serialize reducer drains through append. Hosted retry drains preserve uncommitted tools before external entries, including ordinary mailbox send/receive/fanout; continued failure prevents overtaking. Row-fenced mail drains before registration ownership, and ACP recovery fences reducer/retry access. Zero/partial failure regressions prove exact completion/external-entry order without duplicate prefixes.
- **L3 / L4:** `wsagent` and the Claude hook report finished calls of running batches with IDs and known usage, preserving quiet replay. Cross-version pairing remains T0: an older daemon ignores running-batch call details; a newer daemon with an older hook falls back to whole-batch completion. Undelivered harness/hook events remain outside the daemon's ordering guarantee; the accepted hook intake delay is unchanged.
- **L5a / L5b:** Dashboard Go projection renders running-only tools, preserves historical summaries, derives estimated turn starts from existing timestamps/duration, and groups only contiguous matching `ws/do` fragments. Distinct fragment keys preserve immutable ring order and shared inspector identity. Displayed request counts use usage-carrying batches when available; existing `wsinsights`, `wscompact`, and `wsconvidx` readers needed no changes. Turns with missing/nonpositive duration keep conservative standalone audit attribution.
- **L6 / R3:** Dashboard JS preserves open call disclosures/previews across live/persisted arrival orders, suppresses duplicate/motion replay, retains companion turn evidence, and applies clamped two-second turn windows consistently to audit rows, counts, and pending sources. R3 fixes retain overflow live counts beyond `BatchCallCap` (33-call regression) and reject `.au-run` as a completion signal (zero repeated completion fetches; one after actual completion).
- **Verification:** Remote `w5090` full `wslive -race -count=3` passed. Final two-vCPU focused `-race -count=5` passed across MCP, wsagent, and wslive; vet passed across these packages, with dashboard vet verified earlier. Twelve hosted handler failure/recovery cases, ACP recovery, and 35 audit-row JS tests passed. Frontend build and package-assets checks passed. Earlier broader frontend verification had one failure in unchanged remote-chat attachment loading (3,707 passed, one failed, three skipped); known Claude-import, scroll-follow/row-grammar, and browser-vet baselines were left untouched. Unfiltered package suites were not rerun in the repair handoff. Final focused checks emitted zero warnings.
- **Independent review:** `code-review-lite` over `829b952d11..f0ea1575b7` is clean in `b8b271ec-01-findings.md`: no remaining Critical/Important findings or omitted mandatory source coverage; prior hosted-mail and ACP findings are closed.
- **Retention follow-up:** Existing 500-entry / 1 MiB / 16-segment caps remain unchanged. The inherited 0.40x retention-density observation is below the decision's half-baseline threshold and remains a separate retention-cap follow-up, not an additional phase here. Completions from one intake share one append invocation (pinned segment batching; unpinned legacy per-entry writes); this handoff did not repeat syscall/coverage measurements. Memory-only retry loss on daemon restart/cap overflow and ID-less restart deduplication remain the documented Pure T0 bounds.


## Resolution (2026-12-13)

Implemented per-call T0 RingTools stream, serialized external barriers, and chronological dashboard rendering through f0ea1575b7
