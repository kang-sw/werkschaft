---
title: 압축 체크포인트 기계 이력(failed-tools·dialog·recent-mail·rereads) 기본 생략 및 라이브 상태 정제
related:
  261213-feat-compaction-medium-lever-and-transcript-search: related (Track 2 transcript search/read enabling mechanical replay removal)
---

# Trim Mechanical Compaction History Replay and Refine Live Restore State

## Background

When a hosted lead or worker completes `ws`-managed compaction, the resumed turn currently receives up to 42–82 KiB of mechanical historical replay on top of the LLM compaction summary (`<lead-summary>` / `<worker-summary>`) and `<hint>`:

1. **`<failed-tools>` (up to 16 KiB, 8 entries × 4 KiB):** `captureRotationEvidence` -> `writeFailedTools` (`internal/wscompact/checkpoint_failures.go`) scrapes every failed tool result from the post-prior-cut audit window regardless of whether the error was already resolved, injecting broken XML/argument payloads back into fresh context and inducing negative few-shot contamination.
2. **`## Dialog` / `<dialog>` (up to 16 KiB):** `BuildRingDialog` replays truncated pre-cut turns, `<tool-calls>`, and `<wake cause="mail">` / `<mail>` logs that the off-loop summarizer already condensed, causing temporal confusion and re-handling risk.
3. **`<recent-mail>` (up to 10 KiB, 5 entries):** `RenderHostedRestoreBundle` -> `renderHostedRestoreBundleWithMail` (`internal/mcp/workflow_manual.go`) unconditionally appends historical received mail even on `cause == "compaction"`, separate from live undelivered `<held-mail>`.
4. **`<rereads>` (up to 24–40 KiB) and dead `"reread"` summarizer schema:** `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md:41-43,58` still advertises `"reread"` in the off-loop summarizer JSON schema while callers (`pooled_compaction.go:275`, `werk_compaction_summary.go:207`) already send `"reread_paths": []` and drop any returned `reread` values; meanwhile worker fallback (`rotationFallback` / `compactFallback`) and internal `CompactWithSummary` still inline tens of KiB of full file bodies via `FormatRereadsWithBudget`.
5. **Inactive children and exited exec jobs:** `<direct-children>` (`session_state_bounds.go:121-156`) includes up to 3 `RecentInactive` (`closed`/dormant) entries plus summary counts, `<children>` (`compaction_snapshot.go:34-48`) includes `ChildrenFinished`, and `<exec-jobs>` (`compaction_snapshot.go:50-55`) lists terminal (`exited`/`stopped`/`failed`/`lost`/`timed_out`) jobs alongside live running ones.

Now that `ws/transcript.search` and `ws/transcript.read` (from `261213-feat-compaction-medium-lever-and-transcript-search`) and `ws/mailbox.history` / `ws/mailbox.read` allow exact on-demand retrieval, post-compaction checkpoints should carry only the authoritative summary, `<hint>`, `<omitted-range>` pointer, and live operational state (including live subagents and running exec jobs), omitting pre-summary mechanical replay by default.

## Decisions

- **(2904)=b — Trim mechanical compaction replay while preserving live subagents and running exec jobs:**
  - When an LLM compaction summary succeeds, omit `<failed-tools>`, `<dialog>`, `<recent-mail>`, and verbatim `<rereads>` file-body injection by default.
  - Keep `<dialog>` **only** as a safety-net fallback when all 5 off-loop summarizer passes fail (mechanical fallback).
  - Keep authoritative summary and live operational state: `<lead-summary>` / `<worker-summary>`, `<hint>`, `<omitted-range>` + `ws/transcript.*` guidance, `<session-state>` (`agenda`, open whiteboard topics, `Todos`), `<work-target>`, `<session>`, worker `<task>`, `<held-mail>` (undelivered continuation mail), `<tool-catalog>`, `# Manuals` / `# Notes`, active agent collections, **live subagents**, and **running exec jobs** (excluding exited/terminal exec jobs and finished/inactive child noise).
  - Clean up `rereads` on the **call/summarizer schema side** as well as the renderer: never naively inline tens of KiB of file bodies; expose referenced file paths with line counts only (`path (N lines)`) when referenced paths are emitted.
  - *Rejected:* Keeping `<rereads>` 40 KiB verbatim file-body inlining; keeping `<dialog>` or `<recent-mail>` in shortened form on successful LLM compactions; keeping `<failed-tools>` in compaction checkpoints; dropping live subagents or running exec jobs.
- **(2905)=a — Uniform Lead + Worker scope and execution route:**
  - Apply uniformly to both leads and workers (`wsagent` external rotation and `werk` in-process compaction), preserving worker `<task>` (original prompt and latest instruction).
  - Execute via `/lead-ticket` -> `/lead-run` in an isolated pooled worktree.
  - *Rejected:* Lead-only dogfooding first; deferring without implementation.
- **(2908)=ok — Compatibility Tier T0 and preservation of `restart` / non-compaction recovery paths:**
  - Compatibility tier: **T0 (transparent)** per `ai-docs/manuals/release-compatibility.md` (runtime prompt rendering only; zero wire, disk store, or MCP tool schema breaking changes).
  - Omit `<recent-mail>` and inactive `<direct-children>` strictly when `cause == "compaction"`, preserving `cause == "restart"` (daemon restart and `native_session_recovery.go`) and `runner_companion.go` handoff paths.
  - Keep `SummarySnapshot.Reread`, `ParseLeadSummaryDraft`, and `ws/compact` hidden legacy aliases (`summary`, `lead_summary`) tolerant on read/decode, and keep `captureRotationEvidence` audit reading intact for `hasDelta`/`priorCutID`/fallback preparation while passing `FailedTools: nil` to `BuildCheckpoint` on compaction rotations.
- **(2909)=ok — Explicit `usedFallback` signal, dead `reread` schema removal with `path (N lines)` index, and empty-section omission:**
  - Use an explicit `usedFallback` boolean (`hasDelta && req.lead == nil && summaryPass == 0` in `wsagent`; `hasDelta && draft == nil && link.Pass == 0` in `werk`) to gate `<dialog>` fallback retention so both leads and workers keep the 5-pass summarizer failure safety net.
  - Remove dead `"reread"` schema/prompt instructions from `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md` and `reread_paths` from `summaryPromptWithHint` / `werkSummaryPromptWithHint`.
  - Replace `FormatRereadsWithBudget`'s verbatim 40 KiB body inlining with a bounded chunked line-count index `- <path> (<N> lines)` (zero file I/O on normal LLM compactions where `Paths` is empty).
  - Omit empty `<direct-children>` (`view.Active == 0`), `<children>` (`ChildrenInFlight == 0`), and `<exec-jobs>` (`HostedRunning == 0`) blocks on compaction instead of emitting `(none)` boilerplate, and update internal `CompactWithSummary` tests to match.
  - *Rejected:* Using `in.autoFallback` (`len(fb.Paths) > 0`, which is always `false` for leads at `compaction_evidence.go:341-343`); keeping dead `"reread"` / `reread_paths` summarizer schema fields or verbatim file-body inlining; emitting empty `(none)` boilerplate blocks on compaction.
- **(2910)=ok — Standalone `feat` ticket placement and promotion route:**
  - Standalone feature ticket `261214-feat-trim-compaction-mechanical-context`, following `ai-docs/manuals/wsflow-mirroring.md` and `ai-docs/manuals/shipped-surface-boundary.md` for `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md`, promoted via `ticket-handler` to `ready/` and executed via `/lead-run` in an isolated pooled `full` worktree.

## Constraints

- **Required manuals (read before editing matching paths per `AGENTS.md` `### Implementation Conventions`):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-wsflow/`, `agents-plugin-tool/`)
  - `ai-docs/manuals/skill-authoring.md` (`agents-plugin-wsflow/rsrc/`)
  - `ai-docs/manuals/wsflow-mirroring.md` (`agents-plugin-wsflow/`)
  - `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/` — no extra hot-path file I/O; zero file reads on normal LLM compaction; bounded streaming/chunked line count without `ReadAll` memory spikes when counting fallback paths)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/` — event-driven synchronization, zero `time.Sleep`, `TestTestwaitRatchet`, `-race`)
- **Deliberately untouched scope:**
  - Do not break `<held-mail>` delivery on continuation turns or `MailProjection` deduplication against triggering input.
  - Do not remove `ws/transcript.search` / `ws/transcript.read` guidance or `<omitted-range>` metadata from `<compaction-checkpoint>`.
  - Preserve worker `<task>` (original prompt + latest instruction), `<session-state>` (`agenda`, whiteboard topics, `Todos`), `<session>`, `<work-target>`, `# Manuals`, `# Notes`, `<tool-catalog>`, and active agent collections.

## Phases

### Phase 1: Omit mechanical compaction history replay and refine live restore state across wsagent, wscompact, mcp, werk, and summarizer schema

1. **Omit `<failed-tools>` and `<dialog>` on normal compaction (keep `<dialog>` only on 5-pass summarizer failure fallback):**
   - Update `wsagent` compaction rotation (`internal/wsagent/compaction.go`, `compaction_evidence.go`, `pooled_compaction.go`) and `werk` in-process compaction (`internal/werk/compaction.go`) to omit `<failed-tools>` and `<dialog>` whenever an LLM compaction summary succeeds (and on zero-delta / caller-supplied summaries), retaining `<dialog>` only when mechanical summarizer fallback is used.
   - Verify `compaction_restore.go` (`Agenda`-carried notice and `MailProjection.ProjectRestore`) behaves cleanly both when `<dialog>` is omitted and when fallback retains it.
2. **Omit `<recent-mail>` and filter `<direct-children>` / `<children>` / `<exec-jobs>` to live running entries on compaction:**
   - Update `internal/mcp/hosted_render.go`, `internal/mcp/workflow_manual.go`, and `internal/mcp/session_state_bounds.go` so compaction restores omit `<recent-mail>` and inactive/closed child noise while retaining live subagents.
   - Update `internal/wsagent/compaction_snapshot.go` and `internal/wscompact/checkpoint.go` so `<children>` retains only in-flight children (dropping finished children) and `<exec-jobs>` retains only running (`execjob.HostedRunning`) jobs (dropping terminal jobs).
3. **Clean up `rereads` on the summarizer call schema side and replace verbatim body inlining with referenced path + line count:**
   - Remove naive full-file `"reread"` semantics from the summarizer schema/prompt (`agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md` and `wsagent` summarizer input builders, keeping mirror/package assets synced per `wsflow-mirroring.md`).
   - Replace verbatim 24–40 KiB `<file>` body inlining in `internal/wscompact/checkpoint.go` (and `wsagent`/`werk` callers) with a lightweight path + line-count index (`- <path> (<N> lines)`) using bounded, safe local reading without full-file buffering.
4. **Verification:**
   - Update and add `-race` tests across `internal/wscompact/...`, `internal/wsagent/...`, `internal/mcp/...`, `internal/werk/...`, and `agents-plugin-wsflow/tests/` covering:
     - Successful LLM compaction (both lead and worker): zero `<failed-tools>`, zero `<dialog>`, zero `<recent-mail>`, zero `<rereads>` file bodies, live subagents & running exec jobs preserved, exited exec jobs & closed/finished children excluded, worker `<task>` & `<held-mail>` preserved.
     - 5-pass summarizer failure fallback (both lead and worker): `<dialog>` safety net retained, referenced files rendered as `path (N lines)` without file bodies.
     - Daemon `restart` / `native_session_recovery.go` / `runner_companion.go`: non-compaction recovery behavior preserved.
   - Run `gofmt`, `go vet`, `GOOS=windows go vet`, `TestTestwaitRatchet`, package asset sync check (`python3 agents-plugin-tool/scripts/generate-package-assets.py` / `agents-plugin-wsflow/tests/`), and heavy `-race` suites via `ws/exec.locked` (without `lane`).
