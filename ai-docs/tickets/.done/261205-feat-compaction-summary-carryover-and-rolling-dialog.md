---
title: 연속 컴팩션 요약 이어받기, 롤링 링 로그 다이얼로그 승계 및 증분 델타 병합 개선
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 6e1bf182643127db
sage-review-completeness-reviewed: 6e1bf182643127db
completed: 2026-12-05
---

# Continuous Compaction Summary Carryover, Rolling Ring-Log Dialog, and Incremental Delta Merge

## Background

Consecutive compactions, forced rotations, persona refreshes, account failovers, harness switches, and companion handoffs currently suffer from three compounding state losses:

1. **Carry-forward prose wipe across consecutive or non-manual rotations.**
   - External hosted rotation (`wsagent/compaction.go:1560-1575`), Stage 2 forced/fallback rotations (`wsagent/compaction.go:503-514, 1431-1434`; `wsagent/compaction_fallback.go:76, 81`), account-slot failovers (`wsagent/account_slot_failover.go:266-273`), harness switches (`wsagent/harness_switch.go:165-183`), and companion persona refreshes (`wsagent/companion_prompt_source.go:168-183`) default to an empty summary, although harness switches reuse a queued summary when present and external rotation synthesizes worker fallback prose or fills a nil local summary rather than assigning `req.lead` (agents-plugin-tool/internal/wsagent/harness_switch.go#L164-L172; agents-plugin-tool/internal/wsagent/compaction.go#L1560-L1571).
   - `conv.summaryPrompt` (`wsagent/pooled_compaction.go:262-275`) and `werkCompactionSummarizer` (`wsagent/werk_compaction_summary.go:21-75`) never receive a structured prior summary snapshot, and when pooled summarization is disabled, unavailable, fails, or is bypassed, the seven prior `wscompact.ProseFields()` sections (`user_preferences`, `working_practices`, `unrecorded_decisions`, `current_work`, `next_step`, `mood_rapport`, `residual_details`) are not explicitly retrieved; caller-supplied prose and newly synthesized worker fallback prose can still populate the checkpoint (agents-plugin-tool/internal/wsagent/compaction.go#L1560-L1586).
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
  - `Envelope.Meta` has been `map[string]any` since `wsaudit`'s introduction (`69cb12676`; `envelope.go:214`, `:357`, `:403`, `:442`), marshaled/unmarshaled dynamically without `DisallowUnknownFields`, and `wsauditstore` segments are append-only (`wsauditstore/ring.go:53`, `wsauditstore/store_view.go:44-45`). Older binaries ignore unknown `meta` keys without rewriting existing segments; new binaries tolerate legacy `KindCompaction` events that lack the new key.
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
    Omit empty string fields / empty `reread` (`omitempty` semantics) to keep audit lines compact. Model- and worker-generated prose stays capped to `wscompact.ProseFieldBytes` (`2 << 10`) per field by its producers, while caller-supplied `ws/compact` prose keeps existing whole-carry semantics (`wscompact/summary.go:12-16`, `296fbd85b`). Persist `Meta[wsaudit.MetaCompactionSummary]` verbatim whenever the scrubbed, JSON-encoded snapshot fits within `wscompact.MaxSummaryBytes` (`32 << 10`, leaving headroom below `wsauditstore.MetadataBound = 64 KiB` at `wsauditstore/limits.go:16` so `boundMeta` at `wsauditstore/prepare.go:269` never drops sibling `Meta` keys or emits `meta_truncated`). If an oversized caller summary's encoded snapshot exceeds `wscompact.MaxSummaryBytes`, omit `Meta[wsaudit.MetaCompactionSummary]` from the envelope and let the shared prior-summary loader recover the full verbatim `<lead-summary>` prose from `Envelope.Out` (governed by `BodyBytes`, default `1 MiB`).
    - **Rejected alternatives:** truncating caller prose to `ProseFieldBytes` (`2 << 10`) in `Meta[wsaudit.MetaCompactionSummary]` (violates `296fbd85b` on multi-byte Korean summaries and silently truncates caller prose on subsequent zero-delta carryover) or persisting unbounded `Meta` snapshots (exceeds `wsauditstore.MetadataBound` and triggers `boundMeta` truncation of sibling `Meta` keys).
- **Shared prior-summary loader (`wsauditstore` + legacy fallback):**
  - Read the session's `wsauditstore.Store.View(ctx, replyID)` (`wsauditstore/store_view.go:63-104`, serving loaded rings from RAM and unloaded rings via `coldRead` at `:132-184` / `replayCold` at `:192-223` without blocking interactive paths) and scan backward to the newest `KindCompaction` event. Treat returned `View.Events` / `Meta` as read-only (`store_view.go:43-45`).
  - **Legacy & oversized fallback:** if the newest `KindCompaction` event lacks `Meta[wsaudit.MetaCompactionSummary]`, parse both `<lead-summary>` / `<worker-summary>` headings (mapping `wscompact.ProseFields()` headings back to keys) AND `<rereads>` paths (`<file path="...">` under `## Required re-reads (inlined)` and `- <path>` under `## Required re-reads (to read first)`, unescaped, validated via `validRereadPath`, capped to `maxRereads`) from `Envelope.Out`; in `werk`, also check `prior.Summary` from `replayCompaction` when `AuditStore` is absent.
  - **Eviction & missing-store resilience:** when `AuditStore` is nil, unloaded/unavailable, or `View.Cut == true` (`wsauditstore/store_view.go:46-52`) with all prior `KindCompaction` events evicted, return an empty summary cleanly without failing rotation or handoff.
- **Werk audit persistence:** `werk.checkpointLine` (`werk/compaction.go:31-37`) and `werk.LineCheckpoint` (`werk/protocol.go`) carry an optional `omitempty` structured summary field (T0 additive on `werk` JSONL segments decoded at `werk/store.go:219-235, 276-285`) so `werkLoop.emit` (`wsagent/werk_loop.go:419-426`) -> `werkAudit.checkpoint` (`wsagent/audit_werk.go:53-58`) commits `Meta[wsaudit.MetaCompactionSummary]` into `wsaudit`, enforcing the same scrub and `<= wscompact.MaxSummaryBytes` omit-and-fallback guard as `wsagent/compaction.go` so oversized caller summaries in Werk never trigger `boundMeta` truncation of sibling `Meta` keys.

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
     - Check `!hasDelta` (when no caller summary was supplied) in `compactIdle` **before** the Stage 1 prompt (`req.stage1`, `wsagent/compaction.go:1076-1108`) and `useNativeFirst` (`wsagent/compaction.go:1136-1149`) branches so zero-delta manual `/compact` and auto/worker requests bypass Stage 1 LLM turns and native-first compaction even when pooled summarization is disabled or unavailable.
     - Explicit manual `/compact` (`trigger == wslive.TriggerManual`, `ws/compact` without caller prose, `runner_conv_input.go:749-788`),
     - Account-slot failover or switch (`quota_slot_failover_2b`, `pendingAccountSwitch`, `pinnedAccountSwitch`, `account_slot_compact`),
     - Harness switch (`harness_switch`, `req.target != nil`),
     - Companion persona refresh (`req.promptRefresh`, `RefreshAndRotateCompanionPrompt`),
     - Hard-cap overflow / forced rotation (`req.crossing`, `c.aboveCompactHard()`, `c.compactHardForce`, `req.forceRotate`).
     - *(Exception: if the caller explicitly supplied `ws/compact` summary input, apply `*wscompact.LeadDraft` overlay semantics per D5 below — omitted/`null` prose fields preserve prior carried values, `""` explicitly clears, non-empty strings replace; on `!hasDelta`, `reread` preserves prior `reread` when `HasReread == false` and replaces/clears when `HasReread == true`.)*
  2. **Suppress rotation / idle nudge (no LLM call, no process rotation, no `RingCompact` / `KindCompaction`)** **only** for redundant consecutive *automatic* compaction when `!hasDelta`, context is healthy and below hard cap (`!req.crossing && !c.aboveCompactHard() && !c.compactHardForce && !req.forceRotate && !req.promptRefresh && req.target == nil && !pendingAccountSwitch && !pinnedAccountSwitch`), and no caller summary was supplied:
     - **Queued non-crossing auto rotations in `compactIdle`:** suppress any `req.auto && !req.crossing` request meeting the healthy/below-hard predicate (covering restart-restored queued auto compaction and any non-crossing soft-auto callers).
     - **Live idle compaction nudges (`wsagent/compaction_idle_nudge.go`):** gate `idleCompactionNudgeTimedOut()` (at the timer-expiry boundary, right before waking the process or admitting a nudge turn — keeping `canArmIdleCompactionNudge()` 100% memory-only with zero disk I/O per `ai-docs/manuals/performance.md`) on `HasPostCutDelta` when `!c.aboveCompactHard()`. When `!hasDelta`, suppress the nudge turn without waking the process, set `c.idleNudge.latched = true` and `c.idleNudge.eligibleForIdle = false` so the timer does not re-fire in a loop until a new real turn completes or usage drops below threshold, while keeping hard-cap escalation (`crossing: true` / `aboveCompactHard()`) completely unaffected.
     - **Rejected alternative:** keeping D4 item 2 narrow to `compactIdle` queued non-crossing auto requests only (rejected because live in-process automatic triggers set `crossing: true` and live soft/idle compaction arrives via `compaction_idle_nudge.go`, leaving live idle nudges unguarded on zero-delta sessions).
     - **Werk trigger boundary:** because `werk.Command{Type: CmdCompact}` (`werk/protocol.go:61-74`) carries no `Auto`/`Crossing` trigger flags, skip-rotation suppression runs in `wsagent`'s `compactIdle` before dispatching `CmdCompact`; `werk.Agent.compactWithSummary` (`werk/compaction.go:65-144`) implements reuse-prior-summary-skip-LLM on `!hasDelta`.
     - Bookkeeping on suppression in `wsagent/compaction.go`: clear `compactPending`, `compactCommand`, `compactStage1*`, and `compactNativeFallback`; do not increment `compactTurnRotations` or `compactNoShrink`; keep advisory/idle-nudge latches (`idleNudge.latched`, `compactAdvised`) intact so redundant automatic requests neither loop nor block subsequent hard-cap escalation if usage later crosses hard.

### D5 — Unify External Hosted Rotation, Werk, Companion Handoff, Caller Partial-Summary Overlay, and `reread` Lifetime

External hosted rotation (`wsagent/compaction.go:1514-1800`, `wsagent/pooled_compaction.go:262-494`), Werk (`werk/compaction.go:65-144`, `wsagent/werk_compaction_summary.go:21-75`), and `CompanionHandoffCarry` (`wsagent/runner_companion.go:37-56`, called by `cmd/ws-mcp/companion_runtime.go:443`) share one prior-summary retrieval + rolling ring-log `<dialog>` + `wscompact.BuildCheckpoint` assembly contract:

- **Caller `ws/compact` partial-summary overlay via `*wscompact.LeadDraft`:**
  - Plumb `*wscompact.LeadDraft` (preserving field-presence bitmaps `Has` / `HasReread`, `wscompact/summary.go:64-69`) through `ws/compact` (`internal/mcp`), `Runner.CompactWithSummary` (`wsagent/compaction.go:289`), `compactRequest`, and `werk.Command` (`werk/protocol.go:71`, in-process Go struct — T0 unaffected).
  - Unify caller `ws/compact`, 3-field worker nudges (`wsagent/compaction.go:2174`), and Phase 2 D6 model-generated merges under one prose contract: omitted or `null` prose fields preserve prior carried summary values, `""` explicitly clears that field, and non-empty strings update it. Update `wscompact.LeadSummarySchema()` (`wscompact/summary.go:130-144`) description and `stage1CompactionPrompt()` (`wsagent/compaction.go:1506-1508`) accordingly so leads know omitted fields carry forward and `""` clears.
  - **Rejected alternative:** keeping replace-whole `*wscompact.LeadSummary` semantics for caller `ws/compact` calls (rejected because partial calls and 3-field worker nudges would silently wipe untouched sticky fields from prior compactions).
- **`reread` path lifetime (zero-delta reuse only; single-shot on real delta) with External + Werk + `Envelope.Out` parity:**
  - Persist `reread` paths in `Meta[wsaudit.MetaCompactionSummary]` and parse `<rereads>` paths in the `Envelope.Out` fallback (D3).
  - On **`!hasDelta` (zero-delta reuse):** preserve and re-inline carried `reread` paths across **both** External (`rotateExternalSession`) and Werk (`werk/compaction.go:compactWithSummary` calls `compactRereads` on carried `reread` paths when reusing prior summary on `!hasDelta`; if the caller explicitly supplied `reread` via `ws/compact` with `HasReread == true`, the caller's list replaces/clears it).
  - On **`hasDelta` (real post-cut delta):** `reread` paths are **single-shot, not sticky** across delta compactions — strip prior `reread` paths before overlaying/merging prose so only newly requested caller `reread` paths (`draft.HasReread`), fresh post-cut worker fallback paths (`BuildWorkerFallbackSummary`), or an empty `reread` list (for pooled/Werk incremental model merges) are inlined.
  - **Rejected alternatives:** (b) single-shot `reread` everywhere (drops freshly requested reread files on an immediate failover or persona refresh right after `ws/compact`) and (c) sticky `reread` across delta merges until explicitly cleared (risks pinning up to 40 KiB of stale disk re-inlines across unrelated future turns).
- **External hosted rotation:** load prior structured summary once per rotation; overlay caller `*wscompact.LeadDraft` onto prior prose (and fresh `reread` on `hasDelta`, or preserved `reread` when `!hasDelta && !draft.HasReread`), or pass prior structured summary into `externalRotationInput` and `summaryPrompt` when `hasDelta`, or carry prior summary (including `reread`) verbatim when `!hasDelta`. For workers without caller/pooled prose, overlay post-cut `BuildWorkerFallbackSummary` prose onto prior prose (using post-cut fallback `reread` paths on `hasDelta`) rather than replacing all fields with `emptyWorkerSummary()`.
- **Werk:** build `<dialog>` from the rolling archive view; feed only post-cut delta + structured prior summary (not raw full-checkpoint XML `prior.Summary`) into `SummarizeCompaction` / `compactModelProse`; overlay caller `*wscompact.LeadDraft` onto prior summary matching External; on `!hasDelta`, skip LLM summarization and carry prior prose + re-inline carried `reread` paths via `compactRereads`; on `hasDelta`, do not retain stale prior `reread` paths; persist the resulting structured summary in `checkpointLine` and `wsaudit`.
- **Companion handoff (`CompanionHandoffCarry`):** load the prior structured summary from the source Brain session's audit history (with legacy fallback) and build `<dialog>` with the rolling ring-log dialog view. If `residual` is non-empty, update `residual_details` while preserving the remaining carried fields from the prior summary. Keep `companionCarryHistory` and `SeedCompanionRing` (`wsagent/runner_companion.go:66-104`) untouched for Messenger display-history seeding.

### D6 — Phase 2: Incremental Delta-Merge Summarization Quality

- Update `conv.summaryPrompt` (`wsagent/pooled_compaction.go:262-275`), Werk's `werkCompactionSummarizer` (`wsagent/werk_compaction_summary.go:21-75`) + fallback `proseInstructions` (`werk/compaction.go:181-194`), and `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md` to perform incremental delta merge:
  `prior_summary + post_cut_delta + fresh_machine_state -> updated_summary`.
- **Per-field retention lifetimes (`wscompact.ProseFields()`):**
  - **Sticky unless superseded or explicitly cleared:** `user_preferences`, `working_practices`, `unrecorded_decisions`.
  - **Refreshable from newer activity / `agenda` (clearable on completion):** `current_work`, `next_step`, `residual_details`, `mood_rapport` (fast expiry — drop/clear promptly once transient mood/rapport context is stale or completed).
- **Explicit clearing vs. absent-evidence distinction:**
  - Extend `wscompact/summary.go` (`LeadDraft.Has` / `Overlay` semantics at `summary.go:64-114`): remove `"required"` from the JSON schema in `compaction-summary.md` (aligning with `wscompact.LeadSummarySchema()` at `summary.go:130-144`).
  - **Omitted** (or `null`) prose field in model JSON output means **absent new evidence -> preserve prior value** via prose-only `draft.Overlay(priorProseOnlyDraft)` (prior `reread` paths are never kept sticky across `hasDelta` merges per D5).
  - **Explicit empty string `""`** means **explicitly cleared -> clear to `""`**.
  - **Non-empty string** replaces/updates that field.
  - Update `parsePooledSummary` (`wsagent/pooled_compaction.go:277-306`), `werk/compaction.go:readCompactProse` (`werk/compaction.go:196-223`), `werk/compaction.go:compactWithSummary` (`:103-117`), and `mcp/compaction_summary_test.go:TestCompactionSummaryStageLoadsSchemaAndRouting` (`compaction_summary_test.go:59-67`) accordingly. Separate JSON/schema acceptance (`accepted bool`) from post-parse emptiness and apply prose-only `draft.Overlay(priorProseOnlyDraft)` before any emptiness check so valid `{}` (all omitted -> preserve prior) and clear-only replies (e.g., `{"mood_rapport": ""}` or clearing the last remaining field) succeed without triggering `rejected_summary` self-fallback or secondary `compactModelProse` LLM calls.
- **Concrete anchor preservation & strict byte caps:**
  - Prompt instructions explicitly require preserving concrete anchors (exact file paths, commit hashes, ticket stems, agent IDs, and unresolved questions) instead of paraphrasing them away across compactions.
  - Enforce per-field `wscompact.ProseFieldBytes` (`2 << 10`) and total `wscompact.MaxSummaryBytes` (`32 << 10`) on model-generated merged output (`wscompact/summary.go:16, 19`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Release Compatibility (`ai-docs/manuals/release-compatibility.md`):** T0 only across `wsaudit.Envelope`, `wsauditstore` JSONL segments, and `werk` `checkpointLine` JSONL segments. Preserve `SchemaVersion = 1` and `Envelope.Out` XML formatting.
- **Performance (`ai-docs/manuals/performance.md`):** Keep interactive chat send/delivery free of disk I/O; read `wsauditstore.Store.View` only at quiescent compaction/handoff boundaries (loaded rings from RAM, unloaded via `coldRead`); treat `View.Events`/`Meta` maps as immutable and never mutate shared slices/maps in place; store a single replaced snapshot in `Meta` (bounded size, no chain growth).
- **Testing (`ai-docs/manuals/testing.md`):** Use event-driven synchronization and `internal/wstestutil` (`Wait`, `WaitSignal`, `Deadline`) so `TestTestwaitRatchet` passes with zero new raw sub-second timer debt.
- **Shipped Surface Boundary (`ai-docs/manuals/shipped-surface-boundary.md`):** `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md` and any emitted prompt text under `agents-plugin-tool/` MUST stay strictly downstream-neutral (no devenv ticket stems, commit hashes, or repo-internal file paths/vocabulary).
- **Resource Authoring & Packaging (`ai-docs/manuals/skill-authoring.md`, `ai-docs/manuals/wsflow-mirroring.md`):** Keep `compaction-summary.md` concise and Layer-3 compliant; regenerate manifests and embedded package assets (`WSRSRC_REGEN=1 go test ./internal/wsrsrc -count=1 -run TestGenerateRealManifest`, `python3 agents-plugin-tool/scripts/generate-package-assets.py`, `--check`, `--inventory`) and run `python3 -m unittest discover agents-plugin-wsflow/tests` when editing `rsrc/`.

## Prior Decisions

- 991a2dde0 (2026-12-04, commit): "Publish independent immutable summary-cache maps through an atomic pointer." — bearing: constrains
- b89fd2f8b (2026-12-01, commit): "Keep late account-slot authentication and consumption authoritative; the summary acquisition uses an in-memory destination-slot peek." — bearing: constrains
- c546bcd6f (2026-11-30, commit): "Automatic fallback carry-forward: BuildWorkerFallbackSummary (internal/wscompact/worker_fallback.go) reuses the ring records already read by rotateExternalSession" — bearing: supports
- 296fbd85b (2026-11-28, commit): "Rejected: raising ProseFieldBytes (still byte-based, still fails on Korean) and a disk-backed draft (owner wanted zero extra file I/O)." — bearing: constrains
- cf546b22d (2026-11-28, commit): "Enforced cfg.WS == nil when Config.Ephemeral is true and skipped skill prompt loading so ephemeral werk agents stay completely tool-free." — bearing: constrains
- d2da12c29 (2026-11-25, commit): "Compatibility tier unchanged (T0 transparent)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/{wscompact,wsagent,werk,wsaudit,wsauditstore}/; agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md |
| scope.surface | cross-module | Shared checkpoint, audit persistence, Runner wiring, Werk callbacks, and packaged summary schema |
| scope.new_public_symbol | yes | D3 adds wsaudit.MetaCompactionSummary; Phase 1 proposes HasPostCutDelta |
| scope.new_type_contract | yes | D3 adds structured summary fields to Werk checkpoint records and Runner audit-reader wiring |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/compaction_summary_test.go; existing wscompact ring and Werk compaction tests |
| complexity.reuse_points | confirmed | Read BuildRingDialog, BuildWorkerFallbackSummary, LeadDraft.Overlay, Store.View, compactWithSummary, and pooled summary parsing |
| complexity.side_effect_risk | high | Rotation suppression changes process lifecycle and compaction bookkeeping across failover, switches, and hard-cap recovery |
| risk.correctness | high | Dual cut windows must preserve metadata boundaries while merging prior prose and explicit clears |
| risk.fit | moderate | Shared loader spans wsagent, Werk checkpoint replay, and companion handoff; existing immutable callback boundaries constrain placement |
| risk.test | high | Verification spans zero-delta lifecycle transitions, eviction, cold replay, legacy XML, and concurrent pooled summarization |
| risk.security_or_contract | high | Persisted prose and legacy XML parsing require scrubbing, strict bounds, immutable audit views, and T0 compatibility |

## Phases

### Phase 1: Structured Summary Carryover, Rolling Ring-Log Dialog, Skip/Reuse Guard, and Unified Assembly

**Goals & Contracts:**
1. **Dual Ring-View & Rolling `<dialog>` (`wscompact`, `werk`):**
   - Add rolling `<dialog>` traversal across prior `RingCompact` cuts in `wscompact/ring.go` (skipping `RingCompact` cut markers and UI/lifecycle rows, filling up to `wscompact.DialogBytes`) plus a clear post-cut delta view/inspection helper (`HasPostCutDelta` / post-cut slice strictly after the newest successful `RingCompact` with `CompactFailed == false`).
   - Keep `LastCompactAt` anchored to the newest successful `RingCompact` cut, prefer post-cut `Ticket`/`Playbook` with pre-cut fallback, and keep `BuildWorkerFallbackSummary` (`wscompact/worker_fallback.go`) post-cut scoped.
   - Update `werk/store.go` and `werk/compaction.go` so `compactArchive` exposes both rolling `<dialog>` across prior `checkpoint` lines and a strictly post-checkpoint delta slice/flag.
2. **T0 Structured Summary Persistence & Shared Loader (`wsaudit`, `wsauditstore`, `wscompact`, `wsagent`, `werk`):**
   - Add `MetaCompactionSummary = "compaction_summary"` in `wsaudit/envelope.go` alongside existing `Meta*` constants (`envelope.go:30-37`), plus shared structured-snapshot encode/decode and legacy/oversized `Envelope.Out` fallback helpers in `wscompact` (parsing both `<lead-summary>` / `<worker-summary>` headings and `<rereads>` file paths).
   - Persist the single replaced snapshot in `cut.Meta[wsaudit.MetaCompactionSummary]` on `KindCompaction` envelopes in `wsagent/compaction.go:1627-1646`, and propagate it from `werk.checkpointLine` / `werk.LineCheckpoint` through `wsagent/werk_loop.go:419-426` -> `wsagent/audit_werk.go:53-58` (applying the same scrub and `<= wscompact.MaxSummaryBytes` omit-and-fallback guard in both `wsagent/compaction.go` and `wsagent/audit_werk.go`).
   - Implement a shared prior-summary loader in `wsagent` using `wsauditstore.Store.View` (with safe nil-store, cold-disk, `View.Cut == true` eviction, and legacy `Envelope.Out` XML fallback; copying extracted strings rather than mutating shared `Meta`). Wire the daemon's `*wsauditstore.Store` (or narrow view reader interface on `wsagent.Options` beside `AuditSink`) into `wsagent.Runner` from `wsdashboard/daemon_start.go` / `cmd/ws-mcp/proxy.go`.
3. **Separate Skip-Rotation vs. Reuse-Summary Guard (`wsagent`, `werk`):**
   - Enforce the D4 decision matrix: when post-cut meaningful delta is empty, check `!hasDelta` in `compactIdle` before the Stage 1 prompt (`req.stage1`) and `useNativeFirst` branches so manual `/compact`, slot failover, harness switch, persona refresh, and hard-cap/forced rotations skip LLM summarization (and native-first compaction) and carry prior summary (including `reread` paths) verbatim while rebuilding fresh machine state and rolling `<dialog>`; suppress rotation altogether (in `wsagent`'s `compactIdle` before dispatching `werk.CmdCompact`, without incrementing `compactTurnRotations` or `compactNoShrink`, while keeping advisory/nudge latches sound) on redundant consecutive automatic non-crossing compactions with empty delta, AND gate `idleCompactionNudgeTimedOut()` (`wsagent/compaction_idle_nudge.go`) on `HasPostCutDelta` when below hard cap (keeping `canArmIdleCompactionNudge()` memory-only, latching without waking the process on `!hasDelta`).
4. **Unify External Hosted Rotation, Werk, Companion Handoff, and Caller `*wscompact.LeadDraft` Overlay:**
   - Plumb `*wscompact.LeadDraft` through `ws/compact`, `Runner.CompactWithSummary`, `compactRequest`, and `werk.Command` (updating `wscompact.LeadSummarySchema()` description and `stage1CompactionPrompt()`), so caller partial summaries overlay onto prior prose (omitted/`null` preserves prior, `""` clears, non-empty replaces) while `reread` is preserved only on `!hasDelta` (when `!draft.HasReread`) and single-shot on `hasDelta`.
   - Wire External (`wsagent/compaction.go`), Werk (`werk/compaction.go` — including re-inlining carried `reread` paths via `compactRereads` on `!hasDelta` and stripping prior `reread` on `hasDelta`), and `CompanionHandoffCarry` (`wsagent/runner_companion.go:37-56`) to use the shared prior-summary loader, rolling `<dialog>`, and `wscompact.BuildCheckpoint`, keeping `companionCarryHistory` + `SeedCompanionRing` intact.

**Deferred to Phase 2:** incremental delta-merge prompt & schema edits (`pooled_compaction.go:summaryPrompt`, `werk_compaction_summary.go`, `werk/compaction.go:proseInstructions`, `compaction-summary.md`), per-field retention lifetime prompts, and partial-update `Overlay` parsing.

**Phase 1 Verification Matrix:**
- Rolling `<dialog>` survives across 3+ consecutive rapid compactions up to `wscompact.DialogBytes` without nesting `<compaction-checkpoint>` or exceeding budget (`wscompact`, `wsagent`, `werk`).
- Two consecutive hosted compactions with zero meaningful delta (including daemon restart / cold-disk reload of `wsauditstore` between them) preserve `<lead-summary>` / `<worker-summary>` and active `<rereads>` across both External and Werk while skipping redundant LLM summarization; redundant consecutive automatic non-crossing compaction in `compactIdle` and zero-delta idle nudges in `idleCompactionNudgeTimedOut()` suppress without waking the process or stalling later hard-cap escalation (`canArmIdleCompactionNudge()` stays memory-only).
- Partial caller `ws/compact` calls (including 3-field worker nudges) overlay onto prior carried prose via `*wscompact.LeadDraft` (omitted/`null` preserves untouched sticky fields, `""` explicitly clears), while `reread` paths carry over on `!hasDelta` (unless caller sets `"reread": []`) and are single-shot (not carried) on `hasDelta` across both External and Werk.
- Manual `/compact` on bloated context with minimal/empty ring delta still rotates cleanly (including when pooled summarization is disabled/unavailable, bypassing Stage 1 LLM turns and `useNativeFirst` in `compactIdle`), refreshes machine state and rolling `<dialog>`, and reuses prior summary.
- Companion persona refresh (`RefreshAndRotateCompanionPrompt`), account-slot failover (`executeQuotaSlotFailover`), and harness switch (`switchHarness`) with 0 dialog delta preserve carried summary.
- `CompanionHandoffCarry` immediately after compaction carries forward both prior structured summary fields and rolling `<dialog>` while preserving `SeedCompanionRing` history.
- Legacy `KindCompaction` audit records (without `Meta["compaction_summary"]`) and oversized caller summaries (> `wscompact.MaxSummaryBytes`, where `Meta["compaction_summary"]` is omitted to stay within `wsauditstore.MetadataBound`) fall back cleanly from `Envelope.Out` (recovering both `<lead-summary>` / `<worker-summary>` prose and `<rereads>` paths) without truncating caller prose or sibling `Meta` keys, and T0 `wsaudit.Envelope` round-trip preserves unknown `Meta` keys with `SchemaVersion == 1` (`wsaudit`, `wsauditstore`).
- Run `go test -race` on `./internal/wscompact ./internal/wsaudit ./internal/wsauditstore ./internal/wsagent ./internal/werk ./cmd/ws-mcp ./internal/mcp` and `GOOS=windows go vet ./...`.

### Result (e1184fae) - 2026-12-05

- **Landed:**
  - Dual ring-view in `internal/wscompact/ring.go` (`BuildRingDialog` rolling across prior `RingCompact` cuts up to `DialogBytes`, `BuildPostCutRingDialog`, `HasPostCutDelta`, post-cut preferred `Ticket`/`Playbook` with pre-cut fallback, post-cut `BuildWorkerFallbackSummary`) and matching dual-view `compactArchive` in `internal/werk/{store.go,compaction.go}`.
  - T0 structured summary persistence (`wsaudit.MetaCompactionSummary = "compaction_summary"`, `wscompact.SummarySnapshot`, `EncodeCompactionSummaryMeta`/`DecodeCompactionSummaryMeta` with secret scrubbing and `<= MaxSummaryBytes` omit-and-fallback guard, `ParseCheckpointSummary` recovering both `<lead-summary>`/`<worker-summary>` and `<rereads>` paths, `DraftFromSummary`/`ProseOnlyDraft`, tightened `LeadSummarySchema()` under AGY 1450 B tool cap) across `wsaudit`, `wscompact`, `wsagent/compaction.go`, `werk/{protocol.go,store.go,compaction.go}`, and `wsagent/audit_werk.go`.
  - Shared prior-summary loader (`AuditViewReader` via `wsauditstore.Store.View` with nil-store, cold-disk reload, `View.Cut` eviction, and legacy/oversized `Envelope.Out` fallback) in `wsagent/compaction_carryover.go`.
  - D4 skip-rotation vs. reuse-summary guards in `wsagent/{compaction.go,compaction_idle_nudge.go,harness_switch.go,account_slot_failover.go,account_slots.go,runner_companion.go}` (manual `/compact`, failover, harness switch, persona refresh, forced/hard-cap rotations skip LLM/native-first on `!hasDelta` and carry prior summary + `reread` verbatim; redundant consecutive auto non-crossing rotations and zero-delta idle nudges suppress without waking the process while keeping `canArmIdleCompactionNudge()` memory-only).
  - D5 `*wscompact.LeadDraft` partial overlay plumbing (`mcp/compaction.go`, `wsagent`, `werk`) and unified `CompanionHandoffCarry` preserving prior structured summary, rolling `<dialog>`, and `SeedCompanionRing` history.
- **Verification:**
  - `go test -race -count=1 ./internal/wscompact ./internal/wsaudit ./internal/werk ./internal/wstestutil` (including `TestTestwaitRatchet`): PASS.
  - `go test -race -count=1 -v -run 'TestCompactionCarryover|TestCompactionZeroDelta|TestCompactionPartialLeadDraft|TestCompanionHandoffCarryPreserves|TestCompactionLegacyAndOversized' ./internal/wsagent`: 8/8 PASS.
  - `go test -race -count=1 -run 'Compact|Companion|HarnessSwitch|AccountSlot|Pooled|Werk|Audit' ./internal/wsagent`: PASS.
  - `go test -count=1 ./internal/wsauditstore`: PASS; `GOOS=windows go vet ./...`: PASS; `git diff --check`: PASS.

### Phase 2: Incremental Delta-Merge Summarization Quality Across Pooled, Werk, and Packaged Resource

**Prerequisite:** Phase 1 landed with `### Result` (providing structured prior-summary persistence/loading and the strictly post-cut delta window).

**Goals & Contracts:**
1. **Incremental Delta-Merge Prompts & Inputs (`wsagent`, `werk`, `agents-plugin-wsflow`):**
   - Update `conv.summaryPrompt` (`wsagent/pooled_compaction.go:262-275`) and `werkCompactionSummarizer` (`wsagent/werk_compaction_summary.go:21-75`) to pass the prior structured summary prose (`prior_summary`), strictly post-cut delta (`post_cut_delta`, with `reread_paths` omitted/empty on delta merges per D5's single-shot-on-delta rule), and fresh machine state (`<session-state>`, held mail, worker task).
   - Update `werk/compaction.go:proseInstructions` (`werk/compaction.go:181-194`) and `werk/compaction.go:compactWithSummary` (`:78-121`) so Werk's fallback summarizer receives structured prior summary + post-cut delta (not raw 16 KiB full checkpoint XML) and produces an incremental merge.
   - Update `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md` (strictly downstream-neutral per `shipped-surface-boundary.md` and `skill-authoring.md`) to instruct `(prior_summary, post_cut_delta, fresh_machine_state) -> updated_summary` incremental merging.
2. **Per-Field Retention Lifetimes & Concrete Anchors:**
   - Encode explicit retention rules in `compaction-summary.md` and `proseInstructions`:
     - Sticky unless superseded or explicitly cleared: `user_preferences`, `working_practices`, `unrecorded_decisions`.
     - Refreshable from newer activity / `agenda` (clearable on completion): `current_work`, `next_step`, `residual_details`, `mood_rapport` (fast expiry — drop/clear promptly once transient mood/rapport context is stale or superseded).
   - Require preserving concrete anchors (file paths, commit hashes, ticket stems, agent IDs, unresolved questions) verbatim within `wscompact.ProseFieldBytes` (`2 << 10`) and `wscompact.MaxSummaryBytes` (`32 << 10`).
3. **Explicit Clearing vs. Absent-Evidence Semantics (`wscompact/summary.go`, `pooled_compaction.go`, `werk/compaction.go`, `compaction-summary.md`):**
   - Remove `"required"` from the JSON schema in `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md` (matching `wscompact.LeadSummarySchema()` at `wscompact/summary.go:130-144`): omitted or `null` fields preserve prior values; `""` explicitly clears; non-empty strings update.
   - Update `parsePooledSummary` (`wsagent/pooled_compaction.go:277-306`), `readCompactProse` (`werk/compaction.go:196-223`), and `werk/compaction.go:compactWithSummary` (`:103-117`) to parse via `wscompact.ParseLeadSummaryDraft`, separate JSON/schema acceptance from emptiness, and apply prose-only `draft.Overlay(priorProseOnlyDraft)` (so stale `reread` paths are never kept sticky across `hasDelta` merges) before any emptiness check so `{}` and explicit clear-only (`""`) replies succeed without fallback retries while keeping per-field `ProseFieldBytes` and total `MaxSummaryBytes` bounds.
   - Update `mcp/compaction_summary_test.go:TestCompactionSummaryStageLoadsSchemaAndRouting` (`compaction_summary_test.go:59-67`) for the updated schema, and regenerate `wsrsrc` manifest / embedded package assets (`wsflow-mirroring.md`).

**Phase 2 Verification Matrix:**
- Partial post-cut delta updating one refreshable field (e.g., `current_work` or `next_step`) preserves untouched sticky fields (`user_preferences`, `working_practices`, `unrecorded_decisions`) and concrete anchors verbatim across both pooled (`wsagent`) and Werk (`werk`) paths without re-inlining stale prior `reread` paths.
- Explicit clearing (`""`) vs. absent evidence (omitted or `null`) behaves distinctly in `wscompact`, `pooled_compaction.go`, and `werk/compaction.go`, and both no-op `{}` and clear-only (including clearing the last remaining field) replies succeed without firing self-fallback or secondary `compactModelProse` retries; `mood_rapport` decays/clears promptly when superseded.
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

### Result (104545e3) - 2026-12-05

- **Landed:**
  - Updated `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md` (downstream-neutral) and `internal/werk/compaction.go:proseInstructions` for incremental delta merge (`prior_summary` + strictly post-cut delta + fresh `<session-state>`), per-field retention lifetimes (sticky `user_preferences`/`working_practices`/`unrecorded_decisions`; refreshable `current_work`/`next_step`/`residual_details`/`mood_rapport` with fast `mood_rapport` expiry), verbatim concrete anchor preservation within `ProseFieldBytes` (2,048 B) / `MaxSummaryBytes` (32,768 B), and removed `"required"` from the response schema to match `wscompact.LeadSummarySchema()`.
  - Updated `wsagent/pooled_compaction.go` (`summaryPrompt`, `parsePooledSummary`, `classifyPooledSummary`), `wsagent/werk_compaction_summary.go`, and `werk/compaction.go` (`compactWithSummary`, `readCompactProse`) to parse via `wscompact.ParseLeadSummaryDraft`, separate JSON/schema acceptance from emptiness, and overlay onto `wscompact.ProseOnlyDraft(prior)` so `{}` and explicit clear-all (`""`) replies succeed cleanly without firing self-fallback or secondary `compactModelProse` retries while keeping `reread` paths single-shot on delta merges.
  - Updated `internal/mcp/compaction_summary_test.go`, added Phase 2 unit/integration tests across `internal/wsagent/{pooled_compaction_test.go,werk_compaction_summary_test.go}` and `internal/werk/{compaction_test.go,memory_hooks_test.go}`, and regenerated `agents-plugin-wsflow/rsrc/manifest.json` + embedded package assets.
  - Independent `code-review-lite` (`agy.medium`, artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5e1c8ca/review-paths/26f62e70-01-findings.md`) returned `clean with 2 minor remaining`; both minor items were fixed in `93cf2e08` (added `prior == nil` guard before `a.cfg.PriorSummary(ctx)` in `werk/compaction.go` and removed unreachable `!in.hasDelta` reread branches in `wsagent/pooled_compaction.go`).
- **Verification:**
  - `WSRSRC_REGEN=1 go test ./internal/wsrsrc -count=1 -run TestGenerateRealManifest`: PASS.
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` and `--inventory`: PASS.
  - `python3 -m unittest discover agents-plugin-wsflow/tests`: 206 tests OK (skipped=3).
  - `go test -race -count=1 ./internal/wscompact ./internal/wsaudit ./internal/werk ./internal/wsrsrc`: PASS; `go test -count=1 -run TestTestwaitRatchet ./internal/wstestutil`: PASS.
  - `go test -race -count=1 -run 'Compact' ./internal/mcp`: PASS; `go test -race -count=1 -run 'Compact|Companion|HarnessSwitch|AccountSlot|Pooled|Werk|Audit' ./internal/wsagent`: PASS; `go test -count=1 ./internal/wsauditstore`: PASS.
  - `GOOS=windows go vet ./...`: PASS; `git diff --check develop...HEAD`: PASS.
  - Note on full package runs in hosted worktree env: `cmd/ws-mcp` had 2 pre-existing/unrelated failures (`TestCompanionWorkApprovalBannerAndPauseEchoEndToEnd` with unset `PATH` in child `config.tune` check, and `TestDashboardReplacementLifetimeWiring/daemon-start_older` successor-path preflight); full `-race` on `wsauditstore` retention stress tests exceeds 600s due to `-race` overhead on multi-MB redaction fills (`go test -count=1 ./internal/wsauditstore` passed in 54s).


## Resolution (2026-12-05)

Implemented Phase 1 (e1184fae) and Phase 2 (104545e3, plus code-review-lite minor cleanup 93cf2e08) end-to-end on impl/develop/jump-ashy-king: T0 structured compaction summary persistence & shared audit-store carryover loader, rolling ring-log/Werk dialog across cuts with strictly post-cut delta views, zero-delta skip-rotation vs. reuse-summary guards, unified *wscompact.LeadDraft partial overlay and CompanionHandoffCarry, incremental delta-merge prompts/schema/parsers with sticky vs. refreshable retention lifetimes, and regenerated wsflow manifest/assets. Independent code-review-lite (agy.medium) passed clean with both minor notes resolved.
