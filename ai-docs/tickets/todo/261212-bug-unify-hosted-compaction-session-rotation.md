---
title: 호스트 세션 압축 메커니즘 단일 로테이션 통일 및 워커 폭주 가드
related:
  261114-epic-ws-common-session-foundation: shared hosted harness lifecycle foundation
  261119-bug-ws-agent-v2-dogfood-surprises: sibling hosted compaction observability & badge work
  261125-feat-ws-daemon-prompt-injection-mcp-output-budget: adjacent prompt/envelope payload budgeting
---

# Unify Hosted Compaction Onto Session Rotation and Add Worker Runaway Guards

## Background

On 2026-12-12 KST, four hosted Codex `gpt-6.3-astra` (`effort=persistent`) ticket workers burned **1,109.5M tokens** (`84.9%` of the day's `1,306.8M` `gpt-6.3-astra` total) over 5.2–8.3 hours each, with **892.7M tokens (`68.3%`)** consumed after post-compaction context floors exceeded 80K tokens.

Forensic analysis of the Codex rollouts and `agents-plugin-tool/internal/wsagent/compaction.go` traced the burn to a deliberate role-asymmetric exception introduced by prior decision `(1829)=a` (commits `9a1334e27c0d` / `48ecaeed23be`):

1. **Summary-less `ws`-mode workers and automatic leads forced in-place native compaction:** In `conv.compactIdle` (`internal/wsagent/compaction.go`), `wantsNativeFirst := c.wsManagedWorkerCompaction() || (c.wsManagedLeadCompaction() && req.auto)` forced `useNativeFirst = true` and `req.rotate = false` whenever `ws/compact` was invoked without a `summary`. While manual hosted leads rotated cleanly to fresh Codex threads (baseline 49K–55K), hosted Codex workers ran `thread/compact/start` in-place 24–36 times each (121 total).
2. **Repeated 26–30KB recovery `user` messages stacked inside Codex's retained history:** After each in-place native compaction, `CompactEnd` called `queueRestore` + `appendRestoreInstructions`. Because Codex's harness descriptor sets `PromptPersists=false`, each recovery injected both the dynamic `<ws-restore cause="compaction">` bundle (~14.4KB, including pretty-printed agenda JSON with only an 8KiB advisory nudge) and the worker's static `systemPrompt` (~12.3KB) as a new `user` message (~26.8KB total). Codex's `replacement_history` retains `user` messages verbatim across subsequent compactions (observed: 6 full recovery messages = 143.7KB retained in a single compacted thread), ratcheting the post-compaction baseline from 36–39K up to 102–106K tokens.
3. **Missing lifetime guardrails:** Native-first fallback only checked immediate shrink (`post < pre`, so 190K -> 100K passed), and the automatic compaction cap (`compactTurnRotations = 3`) reset on every manual `ws/compact` or resumed input, allowing 24–36 cycles across 5–8 hours even on workers that ultimately ended `blocked`.

Meanwhile, `rotateExternalSession` and `finishExternalSessionRotation` already support both `startLead` and `startWorker`, preserving logical identity (`ReplyID`, `WSKey`, `Parent`), worktree `cwd` and parent-admitted authority, pending account-slot switches, mailbox delivery, audit capture, and token accounting.

## Decisions

- **(2768)=a — Reverse `(1829)=a` and unify all `ws`-mode compaction onto fresh native session rotation:** Remove the `wantsNativeFirst` exception for summary-less `ws`-mode workers and automatic leads. Every `ws`-managed compaction (lead or worker, manual MCP `ws/compact`, dashboard `/compact`, or hard-cap automatic trigger, with or without `summary`, across Codex, Claude, and AGY) runs the single unified rotation pipeline via `rotateExternalSession` / `finishExternalSessionRotation`.
  - Missing `summary` uses the configured summary path (`pooled` summary or deterministic fallback such as `BuildWorkerFallbackSummary` / lead fallback), never an in-place native-first bypass.
  - Static launch instructions / worker system prompts are installed strictly via fresh-session launch (`startLead` / `startWorker` / Codex `developer_instructions`), never duplicated into the `<ws-restore>` `user` recovery message on rotated sessions.
  - If harness-native auto-compaction fires before `ws` acts on a `ws`-mode session, do not inject another full `<ws-restore>` into the retained native thread; coalesce with any pending managed compaction and schedule a managed rotation at the next safe turn boundary while holding parent worker settlement until recovery finishes.
  - Explicit `compaction.worker_mode=native` and `compaction.lead_mode=native` config settings remain honored for backwards compatibility, and Werk's in-process durable compaction (`internal/werk/compaction.go`) stays intact.
  - *Rejected:* Removing only the worker branch while keeping `req.auto` lead native-first (leaves role/trigger asymmetry); keeping `(1829)=a` native-first with an added floor-rise fallback (preserves unnecessary in-place complexity and Codex `replacement_history` risk).
- **(2769)=a (refined per owner feedback) — Add lean worker lifetime compaction cap and post-rotation payload sanity without a multi-cycle floor-rise tracker:** Because fresh native session rotation eliminates in-place retained-history floor creep structurally, do **not** add a multi-cycle in-place floor-rise tracking state machine. Instead, add two focused Phase 2 guards:
  1. A **session-lifetime cumulative compaction/rotation cap** on hosted workers (default cap `10` compactions per worker lifetime, not reset by manual `ws/compact` or resumed turns) that halts runaway continuation and escalates/notifies the parent lead with a clear `blocked` diagnostic.
  2. A **single post-rotation restore-payload budget & initial-context sanity guard** that bounds oversized dynamic restore blobs (agenda/mail truncation beyond budget instead of nudge-only) and alerts if a freshly rotated session's initial post-restore context still exceeds `55%` of the context window.
  - *Rejected:* Separate ticket for runaway guards (leaves `effort=persistent` workers exposed to multi-hour infinite rotation loops); multi-cycle in-place floor-rise tracker (obsolete clutter once sessions rotate cleanly).
- **Compatibility Tier — T0 transparent (daemon-internal):** Unified worker/lead rotation reuses existing `Record` fields (`ReplyID`, `WSKey`, `Parent`, `SessionID`, `SessionFile`), `PendingCompaction` stages, `audit_capture`, `startLead`/`startWorker`, `ws/compact` arguments, and existing `compaction.*` config keys without adding required on-disk schema fields or breaking old callers. Verify final directional old/new read-write scenarios against `ai-docs/manuals/release-compatibility.md` before landing.

## Constraints

- **Implementation Conventions (read before editing):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (if any shipped playbook or agent-facing string changes)
  - `ai-docs/manuals/release-compatibility.md` (cross-version T0 verification)
  - `ai-docs/manuals/performance.md` (bounded hot-path I/O and restore payload sizing)
  - `ai-docs/manuals/testing.md` (event-driven sync, deterministic tests, `-race` safety)
  - `ai-docs/manuals/ws-mcp.md` (if `internal/mcp/` restore rendering or compact dispatch is touched)
- **Preserve existing invariants during rotation:**
  - Logical identity (`ReplyID`, `WSKey`, `Parent`), mailbox routing and held-mail ownership (`compaction_restore.go`), worktree `cwd` and parent authority re-admission (`startWorker`), pending account-slot switches (`PendingAccountSlotID`, `targetSlotID`, `slotOverrideRev`), nested tool-envelope cut semantics (`cutAtToolBoundary` / `consumeCompactCut`), crash-recovery `PendingCompaction` handoffs, and authoritative dashboard audit logs (`native_discard_lifecycle.go`).
  - Do not drop real user/parent messages or unread mailbox deliveries during payload bounding; deduplication/truncation applies only to repeated/oversized restore scaffolding and historical restore blocks.

## Phases

### Phase 1: Unify ws-Managed Compaction Onto Fresh Session Rotation Across All Roles and Harnesses

Replace the role/trigger-split native-first branch with one shared rotation lifecycle for all `ws`-mode hosted sessions:

```text
request/coalesce
  -> establish safe boundary (preserving nested tool-envelope accepted cuts)
  -> capture checkpoint inputs (excluding prior <ws-restore> blocks from dialog)
  -> obtain bounded summary (caller summary, pooled summary, or deterministic fallback)
  -> retire native holder (preserving pending account-slot / slot-override semantics)
  -> start fresh native session (startLead or startWorker with original cwd, authority, and static instructions)
  -> commit checkpoint and PendingCompaction recovery handoff
  -> deliver ONE dynamic <ws-restore cause="compaction"> bundle (no static prompt duplication)
  -> resume or settle according to request intent
```

**Scope:**
1. Remove `wantsNativeFirst` in `internal/wsagent/compaction.go` (`conv.compactIdle`) so `ws`-mode workers and automatic leads rotate via `rotateExternalSession` / `finishExternalSessionRotation` just like manual leads, using pooled or deterministic fallback summaries when `summary` is omitted.
2. Eliminate static prompt duplication in `appendRestoreInstructions` on rotated sessions (and Codex worker launches): static system prompts/playbooks are installed solely through the fresh-session launch path (`developer_instructions` / launch args), never re-appended to the `<ws-restore>` `user` recovery message. Ensure checkpoint dialog reconstruction excludes prior `<ws-restore>` recovery messages.
3. Reconcile harness-native auto-compaction on `ws`-mode sessions (Codex `contextCompaction`/`thread/compacted`, Claude native compact, AGY usage-drop inference): coalesce with pending compaction, suppress repeated `<ws-restore>` injection into the retained native thread, and schedule a managed rotation at the next safe boundary while holding parent worker settlement until recovery completes.
4. Keep explicit `lead_mode=native` / `worker_mode=native` settings working as configured and keep Werk's in-process durable compaction (`internal/werk/compaction.go`) untouched.
5. Update existing compaction tests (replacing `(1829)=a`-specific assertions such as `TestNativeFirstFallbackPreservesSessionOnShrink` where they assert `ws`-mode native-first retention) and add targeted `-race` regression tests covering:
   - Summary-less `ws/compact` on Codex, Claude, and AGY workers rotating cleanly via `startWorker` without duplicating `c.systemPrompt` in the recovery message.
   - Automatic lead compaction rotating cleanly instead of staying in-place.
   - Native auto-compaction firing mid-turn on a `ws`-mode Codex worker deferring to a single managed rotation at the next safe boundary without stacking `<ws-restore>`.
   - Nested tool-envelope cut (`mcp__ws__compact` accepted before enclosing `exec` abort), pending account-slot switches, and mailbox arrival during rotation.

**Verification:**
- `go test -race -count=1 ./internal/wsagent/... ./internal/wscompact/... ./internal/mcp/...` (using `-timeout 40m` for `./internal/mcp/...`) passes with zero flakes.
- `go vet ./...` passes cleanly.

### Phase 2: Worker Lifetime Compaction Cap, Post-Rotation Restore Budget, and Observability

Builds sequentially on Phase 1's unified rotation pipeline to close the remaining runaway-token vectors without adding redundant multi-cycle floor-rise state machines.

**Scope:**
1. **Session-lifetime worker compaction cap:** Track cumulative compactions/rotations across a hosted worker's entire lifetime (never reset by manual `ws/compact` calls or ordinary resumed turns). Enforce a default cap of `10` compactions per worker lifetime (T0 internal default; no new required schema or breaking config surface). When a worker attempts to exceed the cap, stop auto-continuation cleanly, record a clear `blocked` / lifetime-compaction-cap diagnostic, and deliver the failure/escalation report to the parent lead.
2. **Post-rotation restore-payload budget & initial-context sanity:** Bound the dynamic `<ws-restore>` payload size in `internal/mcp/` / `internal/wscompact/` (deterministically capping/summarizing oversized agenda JSON or non-critical restore sections past a hard byte ceiling while preserving active session key, work target, and unread/critical pointers) instead of relying solely on an 8KiB advisory nudge. After a fresh rotation completes its first turn, if reported input context still exceeds `55%` of the model's context window, emit a structured warning/diagnostic event for observability (and parent visibility for workers).
3. **Observability parity:** Ensure dashboard/ring compaction telemetry (`CompactionBytes`, rotation count, lifetime cap state) accurately reflects the rotated session's actual delivered restore size and cumulative rotation count.
4. **Tests:** Add deterministic unit/integration tests for lifetime cap persistence across manual compactions and resumed turns, parent-lead escalation on cap breach, oversized agenda payload bounding, and initial post-rotation `>= 55%` sanity warning emission.

**Verification:**
- `go test -race -count=1 ./internal/wsagent/... ./internal/wscompact/... ./internal/wslive/... ./internal/mcp/...` (with `-timeout 40m` for `./internal/mcp/...`) and `go vet ./...` pass cleanly.
