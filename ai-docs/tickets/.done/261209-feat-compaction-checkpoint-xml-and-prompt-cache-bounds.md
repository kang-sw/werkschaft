---
title: 압축 체크포인트 XML 원복 · 서머라이저 분리 · 프롬프트 프리픽스 안정화 및 컨텍스트 상한
related:
  261208-feat-audit-compaction-window-retention-and-compaction-tool-outputs: postmortem follow-up separating checkpoint restore format from ephemeral summarizer tool evidence
  261124-feat-ws-managed-compaction: original shared checkpoint architecture; XML framing followed in 0af99b554 (2026-11-27)
  260907-bug-ws-pi-fork-first-call-prompt-cache-miss: prior empirical reference for session-boundary prompt cache behavior
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: e63dfaa6ae3db12c
sage-review-design-reviewed: e63dfaa6ae3db12c
completed: 2026-12-09
---

# Compaction Checkpoint XML Restoration, Summarizer Separation, and Prompt Prefix Cache & Context Bounds

## Background

All `internal/` paths and Go verification commands below are relative to `agents-plugin-tool/` (agents-plugin-tool/go.mod).

A live wire audit of a hosted Claude lead immediately after compaction (`slot claude-cc0a1a57`, 2026-12-09 18:34 KST) measured `97,240` input tokens (`11,823 cache_read` + `85,415 cache_creation` + `2 input`; an earlier post-rotation turn hit ~`102,801` input tokens with `90,976 cache_creation` vs. `11,823 cache_read`), with `instructions.md` totaling `78,111 B` (`# Workflow Manual` = `44,411 B` incl. `## Workflow tools` whiteboard `10,945 B`, `<tool-catalog>` = `18,662 B`, `# Notes` = `8,859 B`, `# Manuals` = `4,136 B`, preamble = `2,000 B`) and post-compaction `<ws-restore>` + `<compaction-checkpoint>` totaling `74,900 B` (`<compaction-checkpoint>` alone = `69,298 B`). The prompt cache broke right at `L20 system[2]` where `instructions.md` begins. A two-part postmortem and prompt-assembly audit uncovered four structural regressions and inefficiencies:

1. **Unscoped `Transcript` wiring into restore checkpoints (`261208-feat-audit-compaction-window-retention-and-compaction-tool-outputs` Phase 2):** While the 2026-12-08 directive scoped causally interleaved JSONL tool evidence to the *ephemeral compaction summarizer*, external harness rotation (`internal/wsagent/compaction.go`), native session recovery (`internal/wsagent/native_session_recovery.go`), and companion handoff (`internal/wsagent/runner_companion.go`) wired `CheckpointInput.Transcript` into `BuildCheckpoint` across all paths — including explicit self-authored lead compactions (`req.lead != nil`). Only `werk` (`internal/werk/compaction.go`) kept clean XML `<dialog>` on checkpoints while sending `Transcript.JSONL` to the summarizer.
2. **Success-body hoarding and double/HTML-escaping bloat:** `selectTranscriptTools` (`internal/wscompact/transcript_tools.go`) allocates 16 KiB to failed results and then fills the entire remaining 48–64 KiB of `ToolBodyBudgetBytes` with *passing* `tool_result` outputs (up to 8 KiB each, plus 512 B per `ws/do` inner subcall from `internal/mcp/do_tool.go`). Meanwhile `transcriptDialog` (`internal/wscompact/transcript.go`) wraps rendered `<dialog>` XML verbatim inside JSONL `"text"` strings (breaking adjacent `<tool-calls>` folding), skips `prepareTool` condensation on `ToolEvidenceCall.Args`, omits `<recent-mail>` deduplication on checkpoints and `"transcript"` from `MailProjection` protected tags (`internal/wscompact/projection.go`), and outer `json.Marshal` calls in `pooled_compaction.go`, `werk_compaction_summary.go`, `werk/compaction_evidence.go`, and `tool_preview.go` leave `SetEscapeHTML(true)` enabled — inflating `<`, `>`, `&` 6× (`\u003c`/`\u003e`/`\u0026`, ~3–4 tokens each).
3. **Volatile-before-static hosted lead prompt ordering:** `renderWorkflowManual` (`internal/mcp/workflow_manual.go`) and `composeLeadInstructions` (`internal/wsagent/runner_instructions.go`) place volatile sections (`review-watermark` nudges, `# Manuals` [`4,136 B`], ephemeral banners) above the `# Workflow Manual` (`44,411 B`) and place `# Notes` (`8,859 B`, which prints `WrittenAt` timestamps on every line via `internal/wsnote/inject.go`) above `<tool-catalog>` (`18,662 B`) and `# Interactive views` (`3.6 KB` for whiteboard-only leads). As observed at `L20 system[2]`, any review merge tick, manual edit, or note write mutates prefix bytes ahead of the large static blocks across process launches and compaction rotations.
4. **Unbounded ambient/restore sections and `workflow_state` catalog duplication:** Lead `# Notes` has only a count cap (20 body + 30 key-only, machine notes exempt) and worker `# Worker Notes` (`internal/wsnote/cache.go`) is completely uncapped with no total byte limit; `<session-state>` in restore bundles emits uncapped whiteboard topic summaries and sibling `<direct-children>` inside `<ws-restore>` (`agents-plugin-tool/internal/mcp/workflow_manual.go#L207-L246`) emits uncapped active children; and hosted `workflow_state` calls re-emit the full `<tool-catalog>` (`18,662 B` in the live audit) even though it is already present in the system prompt.

## Decisions

1. **Separate restore checkpoint format from ephemeral summarizer evidence (`(3158)=a`, refining `(2974)=a` and superseding `(3153)=a`):**
   - Restore clean Pi-style XML `<dialog>` (`DialogBytes`) on `BuildCheckpoint` across all external rotation, native recovery, and companion handoff paths, matching `werk`'s separation.
   - Explicit self-authored lead compactions (`req.lead != nil`) include **0 bytes** of tool result bodies in the restore checkpoint.
   - Non-self-authored compactions (`req.lead == nil`), native session recoveries, and companion handoffs emit XML `<dialog>` plus at most a compact, bounded `<failed-tools>` diagnostic summary of failed tool results (no passing tool bodies).
   - *Rejected:* Keeping 120 KiB `Transcript` JSONL + tool bodies on `BuildCheckpoint` with smaller numeric constants (original `(3153)=a`), because checkpoints should carry clean dialog and concise recovery state rather than duplicating raw passing tool payloads.
2. **Summarizer-only `ToolEvidence`, failure-focused selection, and clean encoding (`(3158)=a`):**
   - Keep full `ToolEvidence` exclusively in off-loop / ephemeral summarizer inputs (`summaryPrompt`, `werkSummaryPrompt`, `werk` `summaryInput`).
   - Stop filling `ToolBodyBudgetBytes` with passing tool output bodies: prioritize and restrict tool result bodies to failed/error tool outcomes, apply `prepareTool`-style condensation (`whiteboard_update`, `mailbox.send`) to `ToolEvidenceCall.Args`, and suppress redundant `ws/do` inner subcall body duplication alongside outer `do` results.
   - Remove XML-inside-JSONL double-escaping and `encoding/json` HTML-escaping (`\u003c`, `\u003e`, `\u0026`) across all compaction and summarizer serialization paths (`pooled_compaction.go`, `werk_compaction_summary.go`, `werk/compaction_evidence.go`, `tool_preview.go`, `transcript.go`) by using structured dialog records (or raw unescaped framing) and `SetEscapeHTML(false)` everywhere.
   - Deduplicate `<mail>` / `<wake cause="mail">` entries in restore checkpoints against `<ws-restore>`'s `<recent-mail>`, and keep `MailProjection` protected tags consistent (`projection.go`).
   - *Rejected:* Leaving `json.Marshal` default `SetEscapeHTML(true)` or wrapping XML tags inside JSONL `"text"` fields.
3. **Static-before-volatile hosted lead prompt ordering (`(3158)=a`; refined for hosted leads by Decision 8 `(3162)=a`):**
   - Reorder `renderWorkflowManual` and `composeLeadInstructions` so large static sections (`# Workflow Manual`, `<tool-catalog>`, `<ws:split/>`, `# Interactive views` / `<ws:view>` pointer) precede volatile sections (`review-watermark` / review-track nudges, `# Manuals`, `# Notes`, ephemeral banners).
   - Remove volatile `WrittenAt` timestamps from the ambient `# Notes` block (timestamps remain stored and returned by `ws/note.query`) so routine metadata reads/rewrites do not churn prefix bytes.
   - *Rejected:* Keeping volatile banners and `# Notes` ahead of static manual/catalog blocks.
4. **Context/restore bounds and `workflow_state` catalog deduplication (`(3158)=a`; concrete rules refined by Decisions 7, 9, and 12):**
   - Omit the redundant ~10 KB `<tool-catalog>` from mid-session hosted `workflow_state` responses when the system prompt already carries it (matching `# Notes` omission semantics and `<tool-catalog hash="..." status="current"/>` projection behavior).
   - Enforce a total byte cap (with priority-preserving key-only/overflow summary and `ws/note.query` pointer) on both lead `# Notes` (`wsnote/inject.go`) and worker `# Worker Notes` (`wsnote/cache.go`).
   - Bound `<session-state>` whiteboard topic summaries and active `<direct-children>` listings in restore bundles with explicit `+N more` counts pointing to `ws/whiteboard.query` and `ws/agent.list`.
5. **Single integrated Track A ticket (`(3158)=a`):**
   - Land checkpoint restoration, summarizer cleanup, prompt reordering, and context bounds together in one Track A ticket rather than splitting into a temporary hotfix plus a second refactor (Option b rejected) or deferring prompt/bounds cleanup (Option c rejected).
6. **Compatibility Tier — T0 transparent:**
   - All modified surfaces are in-process daemon prompt/checkpoint/summarizer assemblies and `workflow_state` prose rendering (`internal/wscompact`, `internal/wsagent`, `internal/werk`, `internal/mcp`, `internal/wsnote`, `cmd/ws-mcp`).
   - On-disk `wslive` rings, `wsauditstore` records, `wsnote` JSON files, and MCP tool argument/response contracts remain byte-compatible across versions; old and new binaries interoperate without migration or lockout.
7. **Machine-note pinning exemption preserved; hard byte caps on non-machine notes only (`(3161)=a`):**
   - Preserve `261030-feat-note-layer-discipline-and-worker-readonly` (`a893f696`, `internal/wsnote/inject.go:41-44`): visible `machine`-layer notes always render first and remain exempt from count and byte caps so host-wide binding operating rules in `# Notes` and `# Worker Notes` are never truncated.
   - Enforce hard byte caps on non-machine (`worktree`/`clone`/`repo`) notes only: **6 KiB (`6144 B`)** for lead `# Notes` (`internal/wsnote/inject.go`, alongside existing `20 body / 30 key-only` count ceilings) and **4 KiB (`4096 B`)** for worker `# Worker Notes` (`internal/wsnote/cache.go`). Excess non-machine notes degrade gracefully to `Key only` / `+N hidden — note.query lists them.` (lead) or `+N more — call ws/note.query` (worker), truncating any single oversized non-machine body via UTF-8-safe `BoundedText` with a `note.query` pointer so non-machine bytes stay strictly under cap.
   - *Rejected:* Option B (superseding `261030` with a single cross-layer cap) and Option C (separate `12 KiB` machine safety valve).
8. **Static hosted-lead `instructions.md` (`system[2]`) with volatile lead sections moved to first-turn / `<ws-restore>` (`(3162)=a`, refining Decision 3 for hosted leads):**
   - Keep hosted-lead `instructions.md` (`system[2]`) **100% static** (`# Workflow Manual` incl. `injectParallelWorktreeDirective` + `<tool-catalog>` / callable index + `<ws:split/>` + `# Interactive views` / `<ws:view>`, plus static companion-work persona addendum when applicable) so Claude `system[2]` stays byte-identical across launches and compaction rotations (while also stabilizing Codex/OpenAI/Werk prefix caches).
   - Move volatile hosted-lead sections (`# Notes` [bounded per `(3161)=a`, `WrittenAt` omitted], `# Manuals`, `review-watermark`/`review-track` nudges, occupied-root / staleness / mailbox-address / notes-cleanup banners) out of `instructions.md` into the **first-turn** delivery (`RenderHostedSessionState` / `Options.LeadSessionState`) and **`<ws-restore>`** bundle (`RenderHostedRestoreBundle` / `Options.RestoreBundle`), re-emitting bounded `# Notes` and volatile sections in `<ws-restore>` after compaction or daemon restart so they survive rotation without mutating `system[2]`.
   - Update hosted `handleWorkflowState` (`internal/mcp/workflow_manual.go:561-563`) to continue omitting `# Notes` on mid-session refreshes while replacing the stale `(Notes already in system prompt; ...)` wording with an accurate pointer (`(Notes delivered at session start and restore; use note.query if fresh notes are needed.)`).
   - Non-hosted `handleWorkflowManual` (FRESH/CONTINUE) continues returning all sections in one tool response, ordered static-before-volatile per Decision 3.
   - *Rejected:* Option B (single `instructions.md` with rotation-only snapshot freeze), Option C (single `instructions.md` static-before-volatile only, leaving Claude `system[2]` invalidated on volatile edits), and Option D (multi-flag `--append-system-prompt-file` probe).
9. **Hash-matched `workflow_state` `<tool-catalog>` omission (`(3163)` [technical]):**
   - In hosted `handleWorkflowState` (`internal/mcp/workflow_manual.go`), omit the full `<tool-catalog>` body (`18,662 B` in the live audit) **only** when the current catalog hash matches the hash installed in the hosted session's system prompt (emitting `<tool-catalog hash="..." status="current"/>`), and emit the full `<tool-catalog>` block whenever the hashes differ so `applyCodeModeSurfacePiggyback` (`internal/mcp/code_mode_catalog.go:370`, `"refresh with ws/doc or ws/workflow_state"`) keeps working across config toggles, exec cutovers, and whiteboard knob changes.
   - Plumb `conv.installedCatalogHash` (`internal/wsagent/runner_lead_start.go`) into the live hosted MCP session state (in-process/daemon-local metadata, preserving T0 with no `/mcp` `ProxyHello` schema break).
   - *Rejected:* Unconditional omission matching `# Notes` (breaks the `applyCodeModeSurfacePiggyback` refresh contract whenever the tool surface changes mid-session).
10. **Static/volatile manual split, multi-consumer parity, and `injectParallelWorktreeDirective` classification (`(3164)` [technical]):**
    - Expose a structured split (`RenderLeadManualParts` returning `{Static, Volatile}`) so hosted `RenderLeadManual` supplies the 100% static manual to `composeLeadInstructions` (`internal/wsagent/runner_instructions.go`), the volatile part feeds first-turn (`RenderHostedSessionState`) and `<ws-restore>` (`RenderHostedRestoreBundle`) per `(3162)=a`, and standalone `handleWorkflowManual` joins static-before-volatile. Keep all manual consumers consistent (`ExtractToolCatalogHash`, `wsrsrc.LeadSectionHashes`, `permanentWhiteboardGuidance`, Pi `LeadSpec.Manual`, companion-work `combineLeadManualAndAddendum`, and `compactNote` in `appendRestoreInstructions`).
    - Classify `injectParallelWorktreeDirective` (`internal/mcp/workflow_manual.go:446-453`, gated on `ParallelWorktreeModeFresh`) as **static** within a worktree's lifetime inside `# Workflow Manual` rather than as a volatile per-tick banner.
    - *Rejected:* Leaving `RenderLeadManual` as one unsplit string containing volatile sections or moving `injectParallelWorktreeDirective` out of `### Worktree-based work mode` / `### Git`.
11. **`<failed-tools>` concrete bounds/shape and `werk` exception (`(3165)` [technical]):**
    - Bound `<failed-tools>` on non-self-authored external checkpoints (`BuildCheckpoint`) to **16 KiB total** (`ToolFailureReserveBytes`), **4 KiB per failed output**, and **at most 8 entries** (newest-first selection, chronological emission), each framed as `<failed-tool tool="..." call-id="..." status="failed">...</failed-tool>` with `EscapeXMLAttr` on attributes, `EscapeFramingCloseTags` + `Scrub` on bodies, and a `+N older failed tools omitted` trailer when truncated.
    - Keep `werk` non-self-authored checkpoints on clean XML `<dialog>` with no `<failed-tools>` block because the Werk journal does not persist `LineToolEnd.Failed` (`internal/werk/compaction_evidence.go:39`, `261208` Phase 2 Result), while continuing to pass full `Transcript.JSONL` to `werkSummaryPrompt` / `summaryInput`.
    - *Rejected:* Unbounded `<failed-tools>` or heuristic text-guessing of tool failure status in Werk journals.
12. **`<session-state>` whiteboard topic cap and `<direct-children>` active cap (`(3166)` [technical]):**
    - Cap `renderWhiteboardSummaries` at **15 open topics** and **4 KiB total** (prioritizing open/active/recently-changed topics, UTF-8-safe per-topic summary truncation if needed, trailing `+N more open topics — call ws/whiteboard.query`) inside the shared `renderWhiteboardSummaries` helper used by `workflow_state`, `workflow_manual` CONTINUE, and `<ws-restore>`, preserving byte-identity between non-hosted `workflow_state` and `workflow_manual`'s `## Session State` suffix (`internal/mcp/workflow_manual.go:564-569`).
    - Cap active children in sibling `<direct-children>` inside `renderHostedRestoreBundleWithMail` (`internal/mcp/workflow_manual.go:215-246`) at **15 active entries** (prioritizing `running`/`starting`/awaiting-report/errored/most-recently-active, keeping the existing 3-entry recent-inactive cap and `view.summary()`, plus `+N more active children — call ws/agent.list`), leaving explicit `ws/agent.list(full: true)` uncapped.
    - *Rejected:* Capping whiteboard topics only in `<ws-restore>` (would diverge `workflow_state` from `workflow_manual`'s `## Session State` suffix) or leaving active children uncapped in restore bundles.

## Constraints

- **Implementation convention manuals (read before editing matching paths):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
- **Storage & framing invariants:**
  - Do not alter `wsauditstore` or `wslive` on-disk schemas (preserve `261208` Phase 1 two-tier RAM/disk separation and corporate V3 file-I/O discipline).
  - Preserve `EscapeFramingCloseTags` and `EscapeXMLAttr` boundary-spoofing defenses (`(1720)=a`) on all `<dialog>` and `<failed-tools>` XML framing.
  - Preserve the 5-step `80/60/40/20/0%` shedding ladder in `internal/wscompact/evidence.go` for summarizer overflow protection.
- **Out of scope:**
  - Claude user-installed personal/plugin skills list (`claude_lead_plugins.go`, ~17.4 KB).
  - `wspackage/generated` vs. `agents-plugin-wsflow` manual mirroring discrepancy (tracked separately).
  - External LLM provider session-boundary prompt-cache guarantees.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 0b394f6c0 (2026-12-09, commit): "Final 64 KiB body selection, chronological emission, independent dialog budget and original-selection oldest-prefix shedding remain intact." — bearing: constrains (chronological emission, independent dialog budget, oldest-prefix shedding) / refined by `(3158)=a` (passing-body fill replaced by failure-focused selection)
- 261205-feat-compaction-summary-carryover-and-rolling-dialog (2026-12-05, commit): "T0 compatibility only; wsaudit.SchemaVersion=1 and Envelope.Out XML format unchanged" — bearing: constrains
- 261201-feat-ws-compact-pooled-summarizer-and-restore-dedup (2026-12-01, commit): "Use a transient MailProjection over the complete already-budgeted delivered string." — bearing: supports
- 0af99b554 (2026-11-27, commit): "Neutralized closing framing tags case-insensitively via EscapeFramingCloseTags (and attribute escaping via EscapeXMLAttr) across all dynamic payloads" — bearing: constrains
- 261124-feat-ws-managed-compaction (2026-11-25, commit): "Compatibility tier: T0 transparent" — bearing: supports
- 261030-feat-note-layer-discipline-and-worker-readonly (a893f696, commit): "visible machine-layer notes always render first and are exempt from every cap and from the counts below" — bearing: constrains (preserved by `(3161)=a`; visible machine-layer notes remain exempt from count and byte caps)

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wscompact/, agents-plugin-tool/internal/wsagent/, agents-plugin-tool/internal/werk/, agents-plugin-tool/internal/mcp/, agents-plugin-tool/internal/wsnote/, agents-plugin-tool/cmd/ws-mcp/dashboard_runner.go |
| scope.surface | cross-module | Shared CheckpointInput and Transcript across daemon packages. |
| scope.new_public_symbol | yes | `RenderLeadManualParts` (and volatile hosted-lead context rendering) in `internal/mcp/hosted_render.go`, plus `<failed-tools>` / `CheckpointInput` fields in `internal/wscompact/checkpoint.go`. |
| scope.new_type_contract | yes | Checkpoint input must distinguish explicit self-authored compactions from recovery diagnostics; agents-plugin-tool/internal/wscompact/checkpoint.go. |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/compaction_evidence_drain_test.go; agents-plugin-tool/internal/mcp/testdata/harness-wording/ |
| complexity.reuse_points | confirmed | Read BuildCheckpoint, Transcript.JSONL, MailProjection, ComputeIn and WorkerNotesBlock. |
| complexity.side_effect_risk | high | Changes evidence retained across rotation, recovery and handoff. |
| risk.correctness | high | Missing failure context or incorrect mail deduplication can lose recovery information. |
| risk.fit | moderate | Prompt ordering spans MCP assembly and harness instruction composition. |
| risk.test | high | Recovery, overflow, prompt ordering and byte bounds require cross-path regression coverage. |
| risk.security_or_contract | high | Untrusted XML framing and secret scrubbing must survive serialization changes. |

## Phases

### Phase 1: Compaction Checkpoint XML `<dialog>` Restoration & Summarizer `ToolEvidence` Split

Restore clean XML `<dialog>` on all compaction/recovery checkpoints, isolate rich tool evidence to off-loop summarizers, restrict tool bodies to failure diagnostics, and eliminate double/HTML-escaping and checkpoint mail duplication.

**Scope:**
- `internal/wscompact/`:
  - Restore `BuildCheckpoint` to emit XML `<dialog>` (`DialogBytes`) cleanly; when non-self-authored recovery/handoff/auto-compaction supplies failed-tool diagnostics, emit a compact bounded `<failed-tools>` XML section (`16 KiB` total, `4 KiB` per output, max `8` entries, `<failed-tool tool="..." call-id="..." status="failed">` with `EscapeFramingCloseTags` / `EscapeXMLAttr` / `Scrub` and `+N older failed tools omitted` trailer per Decision 11 `(3165)`), and omit it completely when absent, for explicit self-authored lead compactions (`req.lead != nil`), or on `werk` checkpoints (where the journal does not persist `LineToolEnd.Failed`).
  - Update `selectTranscriptTools` and `transcriptToolMetadata` so summarizer `ToolEvidence` focuses tool result bodies on failed/error results instead of hoarding 48–64 KiB of passing outputs, runs `prepareTool`-style condensation on call args (`whiteboard_update`, `mailbox.send`), and suppresses redundant `ws/do` inner subcall body duplication alongside outer `do` results.
  - Replace XML-wrapped `"text"` strings in summarizer transcript emission with structured dialog fields (or raw unescaped framing) and switch `tool_preview.go` (`sanitizePreview`) and any JSON encoders to `SetEscapeHTML(false)`.
  - Deduplicate `<mail>` / `<wake cause="mail">` in checkpoint `<dialog>` against `<ws-restore>`'s `<recent-mail>`, and ensure `MailProjection` protected-tag coverage in `projection.go` stays consistent.
- `internal/wsagent/` & `internal/werk/`:
  - Stop wiring full `CheckpointInput.Transcript` into `BuildCheckpoint` in `rotateExternalSession` (`compaction.go`), `queueNativeRecoveryRestore` (`native_session_recovery.go`), and `CompanionHandoffCarry` (`runner_companion.go`); pass `req.lead != nil` awareness so explicit self-compaction attaches 0 tool bodies while non-self-authored paths attach only compact failed-tool summaries.
  - Keep `ToolEvidence` wired to `summaryPrompt` (`pooled_compaction.go`), `werkSummaryPrompt` (`werk_compaction_summary.go`), and `werk` `summaryInput` (`werk/compaction_evidence.go`), and eliminate outer `json.Marshal` HTML-escaping (`\u003c`/`\u003e`/`\u0026`) on all three summarizer prompt builders.
  - Update existing `261208` Phase 2 tests (`compaction_evidence_drain_test.go` and sibling tests) to assert the new checkpoint vs. summarizer boundary.

**Verification:**
- `go test -race ./internal/wscompact/... ./internal/wsagent/... ./internal/werk/...` (on `w5090` via `ws/exec.locked`).
- Regression tests asserting:
  1. Explicit lead self-compaction (`req.lead != nil`) produces `<dialog>` XML with 0 bytes of tool result bodies and no `<transcript format="jsonl">`.
  2. Non-self-authored recovery/handoff produces `<dialog>` XML plus bounded `<failed-tools>` only when failures exist, excluding passing tool output bodies.
  3. Summarizer prompts contain zero `\u003c`/`\u003e`/`\u0026` HTML-escaped angle brackets, apply `prepareTool` condensation, and exclude 48–64 KiB passing body hoarding.
  4. Checkpoint `<dialog>` deduplicates mail already carried in `<recent-mail>`.

### Result (1ef4819ea) - 2026-12-09

- Landed in `7f8cf9eba`, `5cf47b042`, and lite-review fix `1ef4819ea`:
  - Checkpoint: `BuildCheckpoint` emits clean XML `<dialog>` plus a bounded `<failed-tools>` section (`internal/wscompact/checkpoint_failures.go`). The 16 KiB budget covers the whole emitted block, including framing, escaped attributes, and the reserved trailer. Each output is capped at 4 KiB and at most 8 entries render, selected newest first and emitted chronologically, with a `+N older failed tools omitted` trailer.
  - Removed `CheckpointInput.Transcript` and `Transcript.Section`.
  - External rotation, native recovery, and companion handoff pass `Dialog` + `FailedTools`. Explicit lead self-compaction attaches zero tool bodies. Werk checkpoints stay dialog-only.
  - `MailProjection` protects the `transcript` and `failed-tools` tags.
- Summarizer evidence:
  - Bodies are failure-only. Passing results keep metadata skeletons, and call args are `prepareTool`-condensed.
  - Exact-`ParentID` dedupe of `ws/do` inner results runs after budgeting and shedding. It applies only when the outer result still carries a failed diagnostic.
  - The shared `SummaryInput` streams raw XML dialog plus JSON-line tool records outside the JSON snapshot for `summaryPrompt`, `werkSummaryPrompt`, and Werk `summaryInput`. HTML escaping is disabled (`SetEscapeHTML(false)`).
  - `internal/mcp/do_tool.go` assigns the inner `ParentID` only from incoming `ws/modelToolCallID` metadata, never from the synthetic call id.
- Verification ran locally on the Mac (per owner directive instead of `w5090`), with inherited `WS_*` stripped:
  - `go build ./...`, `go vet ./...`, and `GOOS=windows GOARCH=amd64 go vet ./...`: PASS.
  - `go test -race ./internal/wscompact/... ./internal/werk/... ./internal/wsnote/...`: PASS (126.5s / 24.7s / 7.6s).
  - `go test -race ./internal/wsagent/... -skip TestDeadBindingCheckoutDeleteWhileReleasePublishesEndedRow`: PASS (578.5s). The skipped test is a pre-existing `develop` deadlock.
  - `TestTestwaitRatchet`: PASS.
  - After the review fix, the wscompact/werk race suites and the wsagent compaction race selector were re-run: PASS.
  - Unweakened `TestTranscriptEncodedMetadataAndFields` race run: 585.95s before, 79.74s after.
- Decisions:
  - Renamed `JSONL`/`JSONLWithMail` to `Stream`/`StreamWithMail`.
  - Parent suppression is deferred until after shedding (lite review I1). The failed-tools budget charges the full block (lite review I2).
  - Duplicate inner bodies count toward the body budget until they are suppressed. This is bounded and accepted.
- Open: external harnesses that do not send `ws/modelToolCallID` cannot correlate inner `ws/do` audit events. They keep their bodies; there is no heuristic fallback.

### Phase 2: Static Hosted Lead `instructions.md`, Volatile First-Turn/Restore Split, `# Notes` & `<session-state>` Bounds, and `workflow_state` Deduplication

Keep hosted-lead `instructions.md` (`system[2]`) 100% static across launches and rotations by moving volatile lead sections to first-turn / `<ws-restore>` delivery (`(3162)=a`), reorder standalone `workflow_manual` static-before-volatile, bound non-machine `# Notes` and `<session-state>` / `<direct-children>` payload sizes (`(3161)=a`, `(3166)`), and eliminate redundant `workflow_state` `<tool-catalog>` duplication (`18,662 B` in the live audit, `(3163)`).

**Scope:**
- `internal/mcp/workflow_manual.go`, `internal/mcp/hosted_render.go`, `internal/wsagent/runner_instructions.go`, `internal/wsagent/runner_lead_start.go`, & `cmd/ws-mcp/dashboard_runner.go`:
  - Split static vs. volatile lead manual rendering via `RenderLeadManualParts` (`{Static, Volatile}`, Decision 10 `(3164)`):
    - Hosted `RenderLeadManual` returns the **100% static** manual (`# Workflow Manual` including `injectParallelWorktreeDirective` + `<tool-catalog>` / callable index), so `composeLeadInstructions` writes a byte-stable `instructions.md` (`system[2]`) containing only static intro + `# Workflow Manual` + `<tool-catalog>` + `<ws:split/>` + `# Interactive views` / `<ws:view>` (plus static companion-work persona addendum when applicable, per Decision 8 `(3162)=a`). Keep all manual consumers consistent (`ExtractToolCatalogHash`, `wsrsrc.LeadSectionHashes`, `permanentWhiteboardGuidance`, Pi `LeadSpec.Manual`, `combineLeadManualAndAddendum`, `appendRestoreInstructions`).
    - Route volatile hosted-lead sections (`# Notes` [bounded per `(3161)=a`, `WrittenAt` omitted], `# Manuals`, `review-watermark`/`review-track` nudges, occupied-root / staleness / mailbox-address / notes-cleanup banners) into first-turn delivery (`RenderHostedSessionState` / `Options.LeadSessionState` wired in `cmd/ws-mcp/dashboard_runner.go`) and `<ws-restore>` (`RenderHostedRestoreBundle` / `Options.RestoreBundle`):
      - Widen `Options.LeadSessionState` (`internal/wsagent/runner.go:218`, currently `func(key string)`) and `RenderHostedSessionState` (`internal/mcp/hosted_render.go:163-169`) to receive `(backend, dir, key)` (matching `RestoreBundle`) and render through `hostedRenderServer` so first-turn delivery has the backend env, root-scoped `wsnote.ComputeIn` state, git runner, and tracker needed for `# Notes`, `# Manuals`, watermark, and occupied-root rendering.
      - Re-emit bounded `# Notes`, `# Manuals`, and standing banners in `<ws-restore>` after compaction or daemon restart so they survive rotation without mutating `instructions.md`. Do **not** re-emit one-shot nudges (`reviewTrackNudge`, `notesCleanupWarning`) in `<ws-restore>`, and consume their side-effecting state (`setReviewTrackNudgeShown`, daily cleanup-warning slot at `internal/mcp/workflow_manual.go:822,831-835`) only upon **successful delivery** (not inside retryable `renderPendingNote` at `internal/wsagent/compaction_restore.go:10-12`, which re-renders on send failure).
    - Update non-hosted `handleWorkflowManual` (FRESH/CONTINUE) to emit static sections (`# Workflow Manual`, `<tool-catalog>`) ahead of volatile sections (banners, `# Manuals`, `# Notes`).
  - Update hosted `handleWorkflowState` (`internal/mcp/workflow_manual.go:549-563`):
    - Plumb `conv.installedCatalogHash` (`internal/wsagent/runner_lead_start.go`) into live hosted MCP session state and omit the full `<tool-catalog>` (`18,662 B`) **only** when the current catalog hash matches the installed hash (emitting `<tool-catalog hash="..." status="current"/>`), returning the full block whenever the hash differs so `applyCodeModeSurfacePiggyback` refreshes continue working (Decision 9 `(3163)`).
    - Keep omitting `# Notes` on mid-session hosted `workflow_state` calls while updating the stale `(Notes already in system prompt; ...)` line to `(Notes delivered at session start and restore; use note.query if fresh notes are needed.)` (Decision 8 `(3162)=a`).
  - Bound `renderWhiteboardSummaries` at **15 open topics / 4 KiB total** (prioritizing open/active/recently changed topics with `+N more open topics — call ws/whiteboard.query` tail, shared across `workflow_state`, `workflow_manual` CONTINUE, and `<ws-restore>`) and sibling `<direct-children>` listings in `renderHostedRestoreBundleWithMail` at **15 active entries** (prioritizing running/waiting/recent children with `+N more active children — call ws/agent.list` tail, keeping `ws/agent.list(full: true)` uncapped per Decision 12 `(3166)`).
- `internal/wsnote/inject.go` & `internal/wsnote/cache.go`:
  - Remove volatile `WrittenAt` timestamps from ambient `# Notes` prompt lines (keep `WrittenAt` intact in storage and `ws/note.query`).
  - Preserve `261030-feat-note-layer-discipline-and-worker-readonly` exemption for visible `machine`-layer notes (always rendered first, exempt from count and byte caps), and enforce hard byte budgets on **non-machine** (`worktree`/`clone`/`repo`) notes only: **6 KiB** lead `# Notes` and **4 KiB** worker `# Worker Notes`, degrading excess non-machine notes to `Key only` / `+N hidden — note.query lists them.` (lead) or `+N more — call ws/note.query` (worker) with UTF-8-safe `BoundedText` truncation for any single oversized non-machine body (Decision 7 `(3161)=a`).
- Golden & unit tests:
  - Update `internal/mcp/testdata/harness-wording/*.golden` and related render tests to match the static-before-volatile standalone ordering and hosted static `instructions.md` / volatile first-turn & `<ws-restore>` split.
  - Add targeted tests for static `instructions.md` invariance across note/manual/watermark mutations, volatile delivery in first-turn and `<ws-restore>`, non-machine `# Notes` / `# Worker Notes` byte caps with machine-note exemption preserved, `WrittenAt` omission in ambient blocks, `<session-state>` topic / sibling `<direct-children>` caps, and hosted `workflow_state` `<tool-catalog>` hash-match omission vs. hash-mismatch full refresh.

**Verification:**
- `go test -race ./internal/mcp/... ./internal/wsnote/... ./internal/wsagent/... ./cmd/ws-mcp/...` and `GOOS=windows go vet ./...` (on `w5090` via `ws/exec.locked`).
- Targeted unit tests confirming:
  1. Changing a note body, adding a manual, or ticking `review-watermark` leaves **100% of hosted `instructions.md` (`system[2]`) byte-identical** across launches and rotations (while delivering refreshed volatile `# Notes`/`# Manuals`/nudges in first-turn and `<ws-restore>` payloads, and keeping non-hosted `workflow_manual` static prefix byte-identical).
  2. Large non-machine note sets stay strictly under the `6 KiB` (lead) / `4 KiB` (worker) non-machine byte caps while visible `machine` notes remain exempt and render first verbatim (`261030` preserved).
  3. Large whiteboard topic lists (e.g. 50+ topics) in `<session-state>` and active children lists in sibling `<direct-children>` (agents-plugin-tool/internal/mcp/workflow_manual.go#L207-L246) are bounded at 15 / 4 KiB and 15 active respectively with accurate `+N more` counts, while non-hosted `workflow_state` stays byte-identical to `workflow_manual`'s `## Session State` suffix.
  4. Hosted `workflow_state` emits `<tool-catalog hash="..." status="current"/>` when the installed hash matches, emits the full `<tool-catalog>` block when the catalog hash changes mid-session, and reports the updated first-turn/restore notes pointer, while standalone/non-hosted behavior remains intact.
- Post-land live wire smoke check (when dogfooding on hosted Claude): write a note, rotate/relaunch a hosted Claude lead, and confirm `system[2]` (`instructions.md`) bytes remain unchanged and `cache_read` covers the static `system[2]` block rather than breaking at `L20 system[2]`.

### Result (aa4ba00e3) - 2026-12-09

- Landed:
  - `6287a9b76` (ambient notes caps, `internal/wsnote/ambient_bounds.go`):
    - Non-machine budgets are 6144 B for the lead `# Notes` and 4096 B for the worker `# Worker Notes`. Machine-layer notes render first and are exempt.
    - Lead overflow degrades to key-only lines and then `+N hidden`. Worker overflow ends with `+N more — call ws/note.query`. Single oversized bodies are truncated on a UTF-8 boundary.
    - `WrittenAt` is removed from ambient lines and kept in `note.query`.
  - `efe7f34a8` (`internal/mcp/session_state_bounds.go`):
    - Whiteboard summaries are capped at 15 topics / 4 KiB, with a `+N more open topics — call ws/whiteboard.query` tail.
    - Restore `<direct-children>` is capped at 15 active entries, with a `+N more active children — call ws/agent.list` tail. `agent.list(full: true)` is unchanged.
  - `159132ba4`..`3762304a9` (static/volatile manual split):
    - `RenderLeadManualParts{Static,Volatile}` lives in `internal/mcp/workflow_manual_render.go`. Hosted `RenderLeadManual` returns only Static, so `instructions.md` is static.
    - First turn: `RenderHostedLeadStartState` (`internal/mcp/hosted_lead_start.go`) backs the widened `Options.LeadSessionState(backend, dir, key) (LeadStartState, error)`. Its `Delivered` callback commits one-shot notices only after accepted input.
    - Restore: top-level-lead `<ws-restore>` re-emits the standing volatile context (Notes, Manuals, staleness, occupied-root, mailbox, and watermark banners) without one-shot nudges.
    - Standalone `workflow_manual` now orders static before volatile. Golden diffs only reorder lines.
  - `aa4ba00e3`: hosted `workflow_state` emits `<tool-catalog hash="..." status="current"/>` only when the daemon-local `Runner.InstalledCatalogHash` matches the current hash, and the full block otherwise. It also carries the new notes pointer wording.
- Verification ran locally on the Mac, with `WS_*` stripped:
  - Build, `go vet ./...`, and Windows amd64 vet: PASS.
  - `go test -race` for wsagent (with the deadlock skip) and wsnote: PASS.
  - Each leaf added targeted tests: `instructions.md` byte invariance across note-body, added-manual, and watermark changes; one-shot delivery on failed vs. accepted sends; cap boundaries; catalog hash match and mismatch. All pass.
  - `go test -race ./cmd/ws-mcp/...` fails only on tests outside this branch's diff:
    - `TestAgentWorkerPlaybookRenderMatchesConnection/hosted` (playbook wording vs. test drift).
    - `TestPruneFailureHelperKeepsZeroExit`.
    - Four remote-lock rsync tests, because macOS openrsync rejects `-s`.
  - `go test -race ./internal/mcp/...` fails only on known base failures (`TestListedToolSchemasFitByteCap`, `TestDevOnlyDiscovery`, `TestWhiteboardCommandAcceptanceFirstTextRetryAndSequence`, `TestRemoveOrphanPoolDirectory`) plus `TestMergeSizeAttributeOverrides`. That test failed only under full-suite load and passes in isolation.
- Decisions:
  - The launch path keeps the throttled tracker session check.
  - `workflow_manual.go` shrank from 40,401 to 25,855 B.
  - The catalog reader takes a resident-memory snapshot under `c.mu`, with no actor dispatch or I/O.
  - Compatibility tier stays T0: no `ProxyHello`, MCP schema, or store changes.
- Open: the post-land live wire smoke check on hosted Claude still needs to run after landing.


## Resolution (2026-12-09)

Both phases landed on impl/develop/fall-swept-relic (7f8cf9eba..1ef4819ea); lite review I1/I2 fixed; post-land hosted Claude cache smoke check pending.
