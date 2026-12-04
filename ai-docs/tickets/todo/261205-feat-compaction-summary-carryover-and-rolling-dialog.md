---
title: 연속 컴팩션 요약 이어받기, 롤링 링 로그 다이얼로그 승계 및 증분 델타 병합 개선
---

# Continuous Compaction Summary Carryover, Rolling Ring-Log Dialog, and Incremental Delta Merge

## Background

Consecutive compactions, forced rotations, persona refreshes, account failovers, harness switches, and companion handoffs currently suffer from two compounding state losses:

1. **Carry-forward prose wipe across consecutive or non-manual rotations.**
   - External hosted rotation (`wsagent/compaction.go:1560-1575`), Stage 2 forced/fallback rotations (`wsagent/compaction.go:503-514, 1431-1434`; `wsagent/compaction_fallback.go:76, 81`), account-slot failovers (`wsagent/account_slot_failover.go:266-273`), harness switches (`wsagent/harness_switch.go:165-183`), and companion persona refreshes (`wsagent/companion_prompt_source.go:168-183`) initialize `req.lead = emptyWorkerSummary()` (`wsagent/compaction.go:591-593`).
   - `conv.summaryPrompt` (`wsagent/pooled_compaction.go:262-275`) and `werkCompactionSummarizer` (`wsagent/werk_compaction_summary.go:21-75`) never receive a structured prior summary snapshot, and when pooled summarization is disabled, unavailable, fails, or is bypassed, all seven `wscompact.ProseFields()` sections (`user_preferences`, `working_practices`, `unrecorded_decisions`, `current_work`, `next_step`, `mood_rapport`, `residual_details`) are lost.
   - `Runner.CompanionHandoffCarry` (`wsagent/runner_companion.go:37-56`) builds a checkpoint with only `residual_details` (`prose[len(prose)-1]`) and discards any earlier compaction summary fields.
2. **Dialog wipe vs. raw re-summarization split between `wscompact` and `werk`.**
   - `wscompact.BuildRingDialog` (`wscompact/ring.go:22-31`) starts strictly after the newest successful `RingCompact` cut (`start = i + 1`). When multiple compactions occur in short succession (e.g., manual `/compact` followed by persona refresh, slot failover, or hard-cap retry), `<dialog>` inside `<compaction-checkpoint>` is wiped empty.
   - Conversely, `werk/store.go:237-285` and `werk/compaction.go:72-84, 95-121` keep pre-checkpoint turns in `compactArchive` and pass both the full prior checkpoint XML (`prior.Summary`, up to 16 KiB) and all historical turns back to the summarizer (`compactModelProse` / `SummarizeCompaction`), causing repeated re-summarization and drift.
3. **Missing zero-delta guard and non-incremental summary prompts.**
   - Consecutive compactions with zero meaningful post-cut delta still invoke the LLM summarizer or trigger redundant automatic rotations.
   - `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md` and `werk/compaction.go:181-223` require all seven fields in every reply (`"required": [...]`, `len(fields) != len(wscompact.ProseFields())`), offering no distinction between "absent new evidence (preserve prior)" and "explicitly cleared", and lacking per-field retention lifetimes.

## Decisions

### D1 — Owner Decision `(2333)=a`: Combined 2-Phase T0 Ticket + Rolling Ring-Log `<dialog>`

- Combine Track 1 (Phase 1: structured summary persistence & carryover, rolling ring-log `<dialog>`, skip-rotation vs. reuse-summary guard, and External/Werk/Companion unification) and Track 2 (Phase 2: incremental delta-merge summarization quality) into one phased **T0** ticket.
- `<dialog>` inside `<compaction-checkpoint>` behaves as a rolling ring buffer across consecutive compactions: recent user/agent dialog turns (plus tools, mail, wakes, and commands) survive across multiple `RingCompact` boundaries up to `wscompact.DialogBytes` (`40 << 10`, `wscompact/checkpoint.go:15`) rather than being cleared at every `RingCompact` cut.
- **Rejected alternative:** splitting into two independent tickets or keeping `<dialog>` strictly post-cut. Rejected because rapid consecutive rotations still leave empty `<dialog>` context under post-cut-only slicing, and Phase 2's incremental delta merge directly consumes Phase 1's dual ring view and structured summary snapshot.

### D2 — Dual Ring-View Architecture (`wscompact`, `werk`)

Separate checkpoint dialog assembly from summarizer delta extraction while preserving existing metadata/state boundaries:

1. **Checkpoint restoration `<dialog>` (rolling across cuts):**
   - Traverse backward across prior `RingCompact` boundaries up to `wscompact.DialogBytes`, skipping `RingCompact` cut markers themselves (alongside UI/lifecycle rows already skipped at `wscompact/ring.go:121-123`) so raw turns fill the byte budget without recursive `<compaction-checkpoint>` nesting.
   - `withoutNewestRingCompact` (`wsagent/compaction.go:2097-2107`) continues to strip an unsuccessful native-no-shrink cut so recovery keeps the newest failed-shrink segment's activity and metadata.
2. **Summarizer delta window (strictly post-cut):**
   - Anchor summarizer evidence and 0-delta detection strictly to entries **after** the newest successful `RingCompact` record (`CompactFailed == false`, matching `wscompact/ring.go:26` and `wscompact/worker_fallback.go:27`). Failed compactions (`CompactFailed == true`) never move the cut.
   - In `werk/store.go:276-285`, track the newest `checkpoint` boundary in `compactArchive` so Werk feeds strictly post-checkpoint turns to `SummarizeCompaction` / `compactModelProse` while `archive.dialog` renders the rolling `<dialog>` across prior checkpoints.
3. **Metadata & state boundaries:**
   - `LastCompactAt` remains the timestamp of the newest successful `RingCompact` cut (`wscompact/ring.go:28`), keeping `compactionState(since)` (`wsagent/compaction.go:1571`, `werk/compaction.go:83, 128`) scoped to child agents finished since the previous compaction.
   - `Ticket` and `Playbook` metadata prefer post-cut observations and fall back to pre-cut ring records only when post-cut contains none.
   - `wscompact.BuildWorkerFallbackSummary` (`wscompact/worker_fallback.go:23-31`) stays anchored to the post-cut active segment for newly touched files/tools, while prior carried prose fills untouched fields.

### D3 — Compatibility Tier T0: Structured Summary Persistence in `wsaudit.Envelope.Meta`

- **Compatibility verdict: T0 (transparent, patch-safe).**
  - `wsaudit.SchemaVersion` stays `1` (`agents-plugin-tool/internal/wsaudit/envelope.go:14`, checked at `envelope.go:258-260`).
  - `Envelope.Out` (`envelope.go:213`, `:356`, `:402`, `:441`) retains the rendered checkpoint XML unchanged (`wsagent/compaction.go:1631`, `wsagent/audit_werk.go:55`).
  - `Envelope.Meta` is `map[string]any` (`envelope.go:214`, `:357`, `:403`, `:442`), marshaled/unmarshaled dynamically without `DisallowUnknownFields`, and preserved verbatim by `wsauditstore` (`wsauditstore/ring.go:53`, `wsauditstore/store_view.go:44-45`). Older binaries ignore unknown `meta` keys and preserve them on rewrite; new binaries tolerate legacy `KindCompaction` events that lack the new key.
- **Snapshot shape & single-snapshot replacement invariant:**
  - Define an optional well-known `Meta` key constant in `wsaudit` (alongside `MetaSignatureOnly` / `MetaEstimated` at `wsaudit/envelope.go:30-37`): `MetaCompactionSummary = "compaction_summary"`.
  - Store **one** bounded, named-field structured summary snapshot per `KindCompaction` event (replacing the prior snapshot rather than appending a chain):
    ```json
    {
      "user_preferences": "...",
      "working_practices": "...",
      "unrecorded_decisions": "...",
      "current_work": "...",
      "next_step": "...",
      "mood_rapport": "...",
      "residual_details": "...",
      "reread": ["path/a.go", "..."]
    }
    ```
    Omit empty string fields / empty `reread` (`omitempty` semantics) to keep audit lines compact; each prose field is scrubbed and capped to `wscompact.ProseFieldBytes` (`2 << 10`, except caller-supplied `ws/compact` prose which follows existing whole-carry rules or bounded audit snapshot caps documented in `wscompact/summary.go:12-16` — wait: audit `Meta` snapshot MUST stay bounded, e.g., clamping stored `Meta` snapshot fields safely within `ProseFieldBytes` / `MaxSummaryBytes` so a huge caller summary cannot bloat `wsauditstore` segments).
- **Shared prior-summary loader (`wsauditstore` + legacy fallback):**
  - Read the session's `wsauditstore.Store.View(ctx, replyID)` (`wsauditstore/store_view.go:63-104`, serving loaded rings from RAM and unloaded rings via `coldRead` at `:132-184` / `replayCold` at `:192-223` without blocking interactive paths) and scan backward to the newest `KindCompaction` event. Treat returned `View.Events` / `Meta` as read-only (`store_view.go:43-45`).
  - **Legacy fallback:** if the newest `KindCompaction` event lacks `Meta[wsaudit.MetaCompactionSummary]`, parse `<lead-summary>` / `<worker-summary>` headings from `Envelope.Out` (mapping `wscompact.ProseFields()` headings back to keys); in `werk`, also check `prior.Summary` from `replayCompaction` when `AuditStore` is absent.
  - **Eviction & missing-store resilience:** when `AuditStore` is nil, unloaded/unavailable, or `View.Cut == true` (`wsauditstore/store_view.go:46-52`) with all prior `KindCompaction` events evicted, return an empty summary cleanly without failing rotation or handoff.
- **Werk audit persistence:** `werk.checkpointLine` (`werk/compaction.go:31-37`) and `werk.LineCheckpoint` (`werk/protocol.go`) carry an optional `omitempty` structured summary field (T0 additive on `werk` JSONL segments decoded at `werk/store.go:219-235, 276-285`) so `werkLoop.emit` (`wsagent/werk_loop.go:419-426`) -> `werkAudit.checkpoint` (`wsagent/audit_werk.go:53-58`) commits `Meta[wsaudit.MetaCompactionSummary]` into `wsaudit`.

### D4 — Separate Skip-Rotation vs. Reuse-Summary Guard

- **Meaningful post-cut delta predicate (`HasPostCutDelta`):**
  - Scan records strictly after the newest successful `RingCompact` cut (or newest `checkpoint` in `werk`).
  - Meaningful delta is present if any post-cut record is:
    - `wslive.RingUser` with non-whitespace `Text`,
    - `wslive.RingReply` with non-whitespace `Text`,
    - `wslive.RingTools` yielding >=1 visible tool call (`ringToolItems` / non-filtered calls),
    - `wslive.RingMail` or `wslive.RingWake`, or
    - `wslive.RingCommand` with non-empty command/output.
  - Pure UI/lifecycle records (`RingCompact`, `RingCard`, `RingUI`, `RingWhiteboardEffects`, notices, empty turns) do **not** constitute meaningful delta.
- **Decision matrix when `!hasDelta` (zero meaningful post-cut delta):**
  1. **Forced / explicit / structural rotations STILL rotate**, but **skip the LLM summarizer call** (`startPooledRotation`, `werkCompactionSummarizer`, `compactModelProse`) and **carry forward the prior structured summary verbatim**, while regenerating fresh machine state (`compactionState`, `RestoreBundle`, `<children>`, `<exec-jobs>`, `<rereads>`) and the rolling ring-log `<dialog>`:
     - Explicit manual `/compact` (`trigger == wslive.TriggerManual`, `ws/compact` without caller prose, `runner_conv_input.go:749-788`),
     - Account-slot failover or switch (`quota_slot_failover_2b`, `pendingAccountSwitch`, `pinnedAccountSwitch`, `account_slot_compact`),
     - Harness switch (`harness_switch`, `req.target != nil`),
     - Companion persona refresh (`req.promptRefresh`, `RefreshAndRotateCompanionPrompt`),
     - Hard-cap overflow / forced rotation (`req.crossing`, `c.aboveCompactHard()`, `c.compactHardForce`, `req.forceRotate`).
     - *(Exception: if the caller explicitly supplied non-empty summary prose/rereads via `ws/compact`, honor the caller's input via `Overlay` as usual.)*
  2. **Suppress rotation (no LLM call, no process rotation, no `RingCompact` / `KindCompaction`)** **only** for redundant consecutive *automatic* compaction when `!hasDelta`, context is healthy and below hard cap (`!req.crossing && !c.aboveCompactHard() && !c.compactHardForce && !req.forceRotate && !req.promptRefresh && req.target == nil && !pendingAccountSwitch && !pinnedAccountSwitch`), and no caller summary was supplied.
     - Bookkeeping on suppression in `wsagent/compaction.go`: clear `compactPending`, `compactCommand`, `compactStage1*`, and `compactNativeFallback`; do not increment `compactTurnRotations` or `compactNoShrink`; keep advisory/idle-nudge latches (`idleNudge.latched`, `compactAdvised`) intact so redundant automatic requests neither loop nor block subsequent hard-cap escalation if usage later crosses hard.

### D5 — Unify External Hosted Rotation, Werk, and Companion Handoff

External hosted rotation (`wsagent/compaction.go:1514-1800`, `wsagent/pooled_compaction.go:262-494`), Werk (`werk/compaction.go:65-144`, `wsagent/werk_compaction_summary.go:21-75`), and `CompanionHandoffCarry` (`wsagent/runner_companion.go:37-56`, called by `cmd/ws-mcp/companion_runtime.go:443`) share one prior-summary retrieval + rolling ring-log `<dialog>` + `wscompact.BuildCheckpoint` assembly contract:

- **External hosted rotation:** load prior structured summary once per rotation; pass it into `externalRotationInput` and `summaryPrompt` when `hasDelta`, or carry it verbatim when `!hasDelta`. For workers without caller/pooled prose, overlay post-cut `BuildWorkerFallbackSummary` onto the prior summary rather than replacing all fields with `emptyWorkerSummary()`.
- **Werk:** build `<dialog>` from the rolling archive view; feed only post-cut delta + structured prior summary (not raw full-checkpoint XML `prior.Summary`) into `SummarizeCompaction` / `compactModelProse`; skip LLM summarization when `!hasDelta`; persist the resulting structured summary in `checkpointLine` and `wsaudit`.
- **Companion handoff (`CompanionHandoffCarry`):** load the prior structured summary from the source Brain session's audit history (with legacy fallback) and build `<dialog>` with the rolling ring-log dialog view. If `residual` is non-empty, update `residual_details` while preserving the remaining carried fields from the prior summary. Keep `companionCarryHistory` and `SeedCompanionRing` (`wsagent/runner_companion.go:66-104`) untouched for Messenger display-history seeding.

### D6 — Phase 2: Incremental Delta-Merge Summarization Quality

- Update `conv.summaryPrompt` (`wsagent/pooled_compaction.go:262-275`), Werk's `werkCompactionSummarizer` (`wsagent/werk_compaction_summary.go:21-75`) + fallback `proseInstructions` (`werk/compaction.go:181-194`), and `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md` to perform incremental delta merge:
  `prior_summary + post_cut_delta + fresh_machine_state -> updated_summary`.
- **Per-field retention lifetimes (`wscompact.ProseFields()`):**
  - **Sticky unless superseded or explicitly cleared:** `user_preferences`, `working_practices`, `unrecorded_decisions`.
  - **Refreshable from newer activity / `agenda` (clearable on completion):** `current_work`, `next_step`, `residual_details`, `mood_rapport` (fast expiry — drop/clear promptly once transient mood/rapport context is stale or completed).
- **Explicit clearing vs. absent-evidence distinction:**
  - Extend `wscompact/summary.go` (`LeadDraft.Has` / `Overlay` semantics at `summary.go:64-114`): remove `"required"` from the JSON schema in `compaction-summary.md` (aligning with `wscompact.LeadSummarySchema()` at `summary.go:130-144`).
  - **Omitted** (or `null`) field in model JSON output means **absent new evidence -> preserve prior value** via `draft.Overlay(priorDraft)`.
  - **Explicit empty string `""`** means **explicitly cleared -> clear to `""`**.
  - **Non-empty string** replaces/updates that field.
  - Update `parsePooledSummary` (`wsagent/pooled_compaction.go:277-306`), `werk/compaction.go:readCompactProse` (`werk/compaction.go:196-223`), and `mcp/compaction_summary_test.go:TestCompactionSummaryStageLoadsSchemaAndRouting` (`compaction_summary_test.go:59-67`) accordingly.
- **Concrete anchor preservation & strict byte caps:**
  - Prompt instructions explicitly require preserving concrete anchors (exact file paths, commit hashes, ticket stems, agent IDs, and unresolved questions) instead of paraphrasing them away across compactions.
  - Enforce per-field `wscompact.ProseFieldBytes` (`2 << 10`) and total `wscompact.MaxSummaryBytes` (`32 << 10`) on model-generated merged output (`wscompact/summary.go:16, 19`).

## Constraints

- **Release Compatibility (`ai-docs/manuals/release-compatibility.md`):** T0 only across `wsaudit.Envelope`, `wsauditstore` JSONL segments, and `werk` `checkpointLine` JSONL segments. Preserve `SchemaVersion = 1` and `Envelope.Out` XML formatting.
- **Performance (`ai-docs/manuals/performance.md`):** Keep interactive chat send/delivery free of disk I/O; read `wsauditstore.Store.View` only at quiescent compaction/handoff boundaries (loaded rings from RAM, unloaded via `coldRead`); treat `View.Events`/`Meta` maps as immutable and never mutate shared slices/maps in place; store a single replaced snapshot in `Meta` (bounded size, no chain growth).
- **Testing (`ai-docs/manuals/testing.md`):** Use event-driven synchronization and `internal/wstestutil` (`Wait`, `WaitSignal`, `Deadline`) so `TestTestwaitRatchet` passes with zero new raw sub-second timer debt.
- **Shipped Surface Boundary (`ai-docs/manuals/shipped-surface-boundary.md`):** `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md` and any emitted prompt text under `agents-plugin-tool/` MUST stay strictly downstream-neutral (no devenv ticket stems, commit hashes, or repo-internal file paths/vocabulary).
- **Resource Authoring & Packaging (`ai-docs/manuals/skill-authoring.md`, `ai-docs/manuals/wsflow-mirroring.md`):** Keep `compaction-summary.md` concise and Layer-3 compliant; regenerate manifests and embedded package assets (`WSRSRC_REGEN=1 go test ./internal/wsrsrc -count=1 -run TestGenerateRealManifest`, `python3 agents-plugin-tool/scripts/generate-package-assets.py`, `--check`, `--inventory`) and run `python3 -m unittest discover agents-plugin-wsflow/tests` when editing `rsrc/`.

## Phases

### Phase 1: Structured Summary Carryover, Rolling Ring-Log Dialog, Skip/Reuse Guard, and Unified Assembly

**Goals & Contracts:**
1. **Dual Ring-View & Rolling `<dialog>` (`wscompact`, `werk`):**
   - Add rolling `<dialog>` traversal across prior `RingCompact` cuts in `wscompact/ring.go` (skipping `RingCompact` cut markers and UI/lifecycle rows, filling up to `wscompact.DialogBytes`) plus a clear post-cut delta view/inspection helper (`HasPostCutDelta` / post-cut slice strictly after the newest successful `RingCompact` with `CompactFailed == false`).
   - Keep `LastCompactAt` anchored to the newest successful `RingCompact` cut, prefer post-cut `Ticket`/`Playbook` with pre-cut fallback, and keep `BuildWorkerFallbackSummary` (`wscompact/worker_fallback.go`) post-cut scoped.
   - Update `werk/store.go` and `werk/compaction.go` so `compactArchive` exposes both rolling `<dialog>` across prior `checkpoint` lines and a strictly post-checkpoint delta slice/flag.
2. **T0 Structured Summary Persistence & Shared Loader (`wsaudit`, `wsauditstore`, `wscompact`, `wsagent`, `werk`):**
   - Add `MetaCompactionSummary = "compaction_summary"` in `wsaudit/envelope.go` alongside existing `Meta*` constants (`envelope.go:30-37`), plus shared structured-snapshot encode/decode and legacy `<lead-summary>` / `<worker-summary>` XML fallback helpers in `wscompact`.
   - Persist the single replaced snapshot in `cut.Meta[wsaudit.MetaCompactionSummary]` on `KindCompaction` envelopes in `wsagent/compaction.go:1627-1646`, and propagate it from `werk.checkpointLine` / `werk.LineCheckpoint` through `wsagent/werk_loop.go:419-426` -> `wsagent/audit_werk.go:53-58`.
   - Implement a shared prior-summary loader in `wsagent` using `wsauditstore.Store.View` (with safe nil-store, cold-disk, `View.Cut == true` eviction, and legacy `Envelope.Out` XML fallback; copying extracted strings rather than mutating shared `Meta`). Wire the daemon's `*wsauditstore.Store` (or narrow view reader interface on `wsagent.Options` beside `AuditSink`) into `wsagent.Runner` from `wsdashboard/daemon_start.go` / `cmd/ws-mcp/proxy.go`.
3. **Separate Skip-Rotation vs. Reuse-Summary Guard (`wsagent`, `werk`):**
   - Enforce the D4 decision matrix: when post-cut meaningful delta is empty, skip LLM summarization and carry prior summary verbatim on manual `/compact`, slot failover, harness switch, persona refresh, and hard-cap/forced rotations while rebuilding fresh machine state and rolling `<dialog>`; suppress rotation altogether (without incrementing `compactTurnRotations` or `compactNoShrink`, while keeping advisory/nudge latches sound) only on redundant consecutive automatic non-crossing compactions with empty delta.
4. **Unify External Hosted Rotation, Werk, and Companion Handoff:**
   - Wire External (`wsagent/compaction.go`), Werk (`werk/compaction.go`), and `CompanionHandoffCarry` (`wsagent/runner_companion.go:37-56`) to use the shared prior-summary loader, rolling `<dialog>`, and `wscompact.BuildCheckpoint`, keeping `companionCarryHistory` + `SeedCompanionRing` intact.

**Deferred to Phase 2:** incremental delta-merge prompt & schema edits (`pooled_compaction.go:summaryPrompt`, `werk_compaction_summary.go`, `werk/compaction.go:proseInstructions`, `compaction-summary.md`), per-field retention lifetime prompts, and partial-update `Overlay` parsing.

**Phase 1 Verification Matrix:**
- Rolling `<dialog>` survives across 3+ consecutive rapid compactions up to `wscompact.DialogBytes` without nesting `<compaction-checkpoint>` or exceeding budget (`wscompact`, `wsagent`, `werk`).
- Two consecutive hosted compactions with zero meaningful delta (including daemon restart / cold-disk reload of `wsauditstore` between them) preserve `<lead-summary>` / `<worker-summary>` and skip redundant LLM summarization; redundant consecutive automatic non-crossing compaction suppresses rotation without stalling later hard-cap escalation.
- Manual `/compact` on bloated context with minimal/empty ring delta still rotates cleanly, refreshes machine state and rolling `<dialog>`, and reuses prior summary.
- Companion persona refresh (`RefreshAndRotateCompanionPrompt`), account-slot failover (`executeQuotaSlotFailover`), and harness switch (`switchHarness`) with 0 dialog delta preserve carried summary.
- `CompanionHandoffCarry` immediately after compaction carries forward both prior structured summary fields and rolling `<dialog>` while preserving `SeedCompanionRing` history.
- Legacy `KindCompaction` audit records (without `Meta["compaction_summary"]`) fall back cleanly from `Envelope.Out`, and T0 `wsaudit.Envelope` round-trip preserves unknown `Meta` keys with `SchemaVersion == 1` (`wsaudit`, `wsauditstore`).
- Run `go test -race` on `./internal/wscompact ./internal/wsaudit ./internal/wsauditstore ./internal/wsagent ./internal/werk ./cmd/ws-mcp ./internal/mcp` and `GOOS=windows go vet ./...`.

### Phase 2: Incremental Delta-Merge Summarization Quality Across Pooled, Werk, and Packaged Resource

**Prerequisite:** Phase 1 landed with `### Result` (providing structured prior-summary persistence/loading and the strictly post-cut delta window).

**Goals & Contracts:**
1. **Incremental Delta-Merge Prompts & Inputs (`wsagent`, `werk`, `agents-plugin-wsflow`):**
   - Update `conv.summaryPrompt` (`wsagent/pooled_compaction.go:262-275`) and `werkCompactionSummarizer` (`wsagent/werk_compaction_summary.go:21-75`) to pass the prior structured summary snapshot (`prior_summary`), strictly post-cut delta (`post_cut_delta` — omitting `reread_paths` or clearly separating prior reread paths from new delta), and fresh machine state (`<session-state>`, held mail, worker task).
   - Update `werk/compaction.go:proseInstructions` (`werk/compaction.go:181-194`) and `werk/compaction.go:compactWithSummary` (`:78-121`) so Werk's fallback summarizer receives structured prior summary + post-cut delta (not raw 16 KiB full checkpoint XML) and produces an incremental merge.
   - Update `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md` (strictly downstream-neutral per `shipped-surface-boundary.md` and `skill-authoring.md`) to instruct `(prior_summary, post_cut_delta, fresh_machine_state) -> updated_summary` incremental merging.
2. **Per-Field Retention Lifetimes & Concrete Anchors:**
   - Encode explicit retention rules in `compaction-summary.md` and `proseInstructions`:
     - Sticky unless superseded or explicitly cleared: `user_preferences`, `working_practices`, `unrecorded_decisions`.
     - Refreshable from newer activity / `agenda` (clearable on completion): `current_work`, `next_step`, `residual_details`, `mood_rapport` (fast expiry — drop/clear promptly once transient mood/rapport context is stale or superseded).
   - Require preserving concrete anchors (file paths, commit hashes, ticket stems, agent IDs, unresolved questions) verbatim within `wscompact.ProseFieldBytes` (`2 << 10`) and `wscompact.MaxSummaryBytes` (`32 << 10`).
3. **Explicit Clearing vs. Absent-Evidence Semantics (`wscompact/summary.go`, `pooled_compaction.go`, `werk/compaction.go`, `compaction-summary.md`):**
   - Remove `"required"` from the JSON schema in `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md` (matching `wscompact.LeadSummarySchema()` at `wscompact/summary.go:130-144`): omitted or `null` fields preserve prior values; `""` explicitly clears; non-empty strings update.
   - Update `parsePooledSummary` (`wsagent/pooled_compaction.go:277-306`) and `readCompactProse` (`werk/compaction.go:196-223`) to parse via `wscompact.ParseLeadSummaryDraft` and merge via `draft.Overlay(priorDraft)` while keeping per-field `ProseFieldBytes` and total `MaxSummaryBytes` bounds.
   - Update `mcp/compaction_summary_test.go:TestCompactionSummaryStageLoadsSchemaAndRouting` (`compaction_summary_test.go:59-67`) for the updated schema, and regenerate `wsrsrc` manifest / embedded package assets (`wsflow-mirroring.md`).

**Phase 2 Verification Matrix:**
- Partial post-cut delta updating one refreshable field (e.g., `current_work` or `next_step`) preserves untouched sticky fields (`user_preferences`, `working_practices`, `unrecorded_decisions`) and concrete anchors verbatim across both pooled (`wsagent`) and Werk (`werk`) paths.
- Explicit clearing (`""`) vs. absent evidence (omitted or `null`) behaves distinctly in `wscompact`, `pooled_compaction.go`, and `werk/compaction.go`; `mood_rapport` decays/clears promptly when superseded.
- Repeated incremental compactions keep fields within `wscompact.ProseFieldBytes` (`2 << 10`) and total reply within `wscompact.MaxSummaryBytes` (`32 << 10`) without telephone-game decay or duplicate/stale anchor bloat.
- All Phase 1 carryover, rolling `<dialog>`, 0-delta skip/reuse, and companion/failover/switch invariants remain green.
- Shipped-surface & packaging checks:
  - `WSRSRC_REGEN=1 go test ./internal/wsrsrc -count=1 -run TestGenerateRealManifest` (clean diff, committed if manifest hash updates)
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --inventory`
  - `python3 -m unittest discover agents-plugin-wsflow/tests`
- Full Go verification:
  - `env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/wscompact ./internal/wsaudit ./internal/wsauditstore ./internal/wsagent ./internal/werk ./cmd/ws-mcp ./internal/mcp`
  - `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...`
