---
title: "화이트보드 토픽 에이전트 연관 추적 (<wb:relate>) 및 자동 상태 로그"
related:
  261116-bug-ws-whiteboard-eta-owner-correction: sibling topic state/ETA owner hygiene
  261115-feat-ws-revive-topic-state-summaries: complementary topic state summary & revival context
---

# Whiteboard Topic–Agent Relation Tracking (`<wb:relate>`) and Automatic Lifecycle Logs

## Background

When a lead delegates bounded tasks to hosted subagents via `ws/agent.spawn` and tracks work across whiteboard topics, there is currently no explicit topic-level binding connecting a topic to the active or historical subagent (`id:<reply-id>`) working on it. Leads must manually paste agent IDs into topic prose or logs, and topic headers show no live agent liveness/status badges or direct `/s/<ReplyID>` deep-links.

This ticket introduces `<wb:relate>` inside `<wb:topic>` to bind hosted subagents to whiteboard topics with explicit add/remove commands, automatic deduplicated `EntrySystem` lifecycle logging, zero-I/O live status badges via `AgentResolver`, and append-only compatibility preservation.

## Decisions

- **Confirmed Decision `(101)=a` — Syntax & Scope (`<wb:relate>`):**
  - Add `<wb:relate agent="id:..." role?="..." action?="add|remove"/>` as a scoped empty command inside `<wb:topic>` (`agents-plugin-tool/internal/wswhiteboard/commands.go:22-43`), with `action` defaulting to `"add"`.
  - Scope v1 exclusively to hosted subagents identified by `id:<reply-id>`, with an optional short `role` label.
  - Keep existing `<wb:topic tickets="...">` untouched, and keep declared workflow `wb:state` `owner` independent of observed agent state.
  - Closed or ended agents are **never** auto-removed from a topic's relation set (retained for post-hoc auditability and displayed with closed/unavailable status); removal occurs only via explicit `action="remove"`.
  - *Rejected alternatives:* (b) general multi-entity `<wb:relate>` covering branches, worktrees, etc. in v1; (c) a replace-list `wb:topic agents="..."` attribute, which loses explicit add/remove history and forces leads to re-list every related agent on every update.

- **Confirmed Decision `(100)=a` — Auto Lifecycle Logs + Zero-I/O Live Status Badges:**
  - Persist link/unlink actions and key lifecycle transitions (run started, turn completed, turn failed, session closed — deduplicated by durable event/run identity so reconnects and replays do not emit duplicate rows) as single-line `EntrySystem` log entries carrying both human-readable `Text` and additive structured metadata.
  - Render live agent status (`running`, `done` with `Holding`/`Alive` idle distinction, `closed`, `failed`, tier/model, and label) and clickable `/s/<ReplyID>` dashboard session deep-links (handled via dashboard session navigation, **never** overloading `data-wb-nav` board navigation) purely in memory through an injected `AgentResolver` on `wswhiteboard.ViewInput` (following the exact precedent of `TicketResolver` at `wswhiteboard/view.go:259-261, 574, 680`, reading live snapshot data from `wslive.Agent` in `wslive/snapshot.go:383-443`).
  - Zero filesystem writes on status ticks (`ai-docs/manuals/performance.md:17-34`).
  - *Rejected alternatives:* (b) logging only link/unlink without lifecycle transitions; (c) auto-appending full turn-done summary text into topic logs (excessive log noise).

- **Compatibility Tier (`(103)=a`, T1/T2 via append-only entry log — NO T3 boundary):**
  - Per `ai-docs/manuals/release-compatibility.md`, `boardDBTopic` / `TopicDoc` JSON (`agents-plugin-tool/internal/wswhiteboard/board_db_import.go:179-185`, `board_db_write.go:153-159, 263-270`) drops unknown topic-level fields when an older binary executes an `INSERT ... ON CONFLICT DO UPDATE` (`topic_json` rewrite), whereas `Entry.UnmarshalJSON` / `MarshalJSON` (`agents-plugin-tool/internal/wswhiteboard/entry_json.go:14-48`) preserves unknown JSON fields (`e.unknown`) on append-only entries (`entries` rows are immutable after insert, `board_db_write.go:162-167`).
  - Therefore, authoritative topic–agent relation recovery derives from the append-only `EntrySystem` relation/lifecycle entries (which older binaries render as readable plain system log lines and retain intact across topic edits/rewrites), avoiding whole-file data loss on old binaries and keeping the change at **T1/T2** (patch-safe, no T3 minor bump required).
  - *Rejected alternative:* storing authoritative relations solely as a new `TopicDoc` field, which an older binary would strip on any `wb:state` / `wb:close` / item update to that topic.

## Constraints

- **Implementation manuals to read before editing:**
  - `ai-docs/manuals/shipped-surface-boundary.md` (all shipped text under `agents-plugin/`, `agents-plugin-wsflow/`, and `agents-plugin-tool/` must stay downstream-first)
  - `ai-docs/manuals/skill-authoring.md` (when editing `agents-plugin/rsrc/whiteboard/whiteboard.md`)
  - `ai-docs/manuals/wsflow-mirroring.md` (regenerate canonical manifest + byte-identical `agents-plugin-wsflow/rsrc/` mirror; `TestWsflowRsrcMirrorUpToDate` must pass)
  - `ai-docs/manuals/performance.md` (zero filesystem writes or extra disk I/O on agent status ticks; live status resolved strictly from in-memory `AgentResolver` / `wslive.Snapshot`)
  - `ai-docs/manuals/release-compatibility.md` (T1/T2 patch-safe compatibility; authoritative relation recovery from append-only `EntrySystem` entries rather than `TopicDoc`)
  - `ai-docs/manuals/dashboard-style.md` (borderless Material tonal badge styling in topic bars, matching `.wb-*` tokens and `font-variant-numeric`)
- **Navigation isolation:** Agent badge `/s/<ReplyID>` deep-links must use dashboard session navigation (matching peer-session links) and must never hijack `data-wb-nav` board element jumping.
- **Routine `go test` runs on `w5090`** (do not run routine `go test` locally on Windows due to AhnLab V3).

## Prior Art

- `agents-plugin-tool/internal/wswhiteboard/commands.go:22-43`: `grammar` and `Commands` map (`wb:topic` group and scoped empty commands such as `state`, `eta`).
- `agents-plugin-tool/internal/wswhiteboard/view.go:255-271, 560-585, 677-683`: `TicketResolver`, `TicketBadge`, and `ViewInput.Tickets` injection pattern.
- `agents-plugin-tool/internal/wslive/snapshot.go:383-443`: `Agent` (`ID`, `Label`, `ReplyID`, `Harness`, `Status`, `Model`, `Holding`, `Alive`).
- `agents-plugin-tool/internal/wswhiteboard/entry_json.go:14-48` vs `board_db_write.go:153-167, 263-270`: append-only entry unknown-field retention vs `TopicDoc` UPSERT overwrite behavior.

## Phases

### Phase 1: `<wb:relate>` Grammar, Append-Only Persistence & Recovery, `AgentResolver` Live Badges, Lifecycle Hooks, and Playbook Docs

**Goal:** Implement `<wb:relate agent="id:..." role?="..." action?="add|remove"/>`, durable append-only `EntrySystem` relation/lifecycle persistence & replay recovery, zero-I/O `AgentResolver` live status badges with `/s/<ReplyID>` deep-links, automated lifecycle logging hooks, and concise `whiteboard` playbook documentation.

**Scope & Behavior:**
1. **`wswhiteboard` Grammar, Append-Only Relation Persistence & `AgentResolver` Injection (`internal/wswhiteboard/`):**
   - Register `"relate"` (`wsxmlcmd.Empty`, `Attrs: []string{"agent", "role", "action"}`, `Scoped: true`) in `wswhiteboard/commands.go` and validate `agent` (`id:<reply-id>` format), optional short `role`, and `action` (`""` -> `"add"`, `"add"`, or `"remove"`).
   - Emit single-line `EntrySystem` relation add/remove entries carrying readable `Text` and additive structured metadata so relation state reconstructs deterministically from the append-only entry log across imports, reloads, and older-binary topic rewrites (`entry_json.go:14-48`). Closed/ended agents remain in the derived relation set until explicitly removed via `action="remove"`.
   - Define `AgentResolver` (mirroring `TicketResolver` at `view.go:259`) and inject it via `ViewInput.Agents`, producing `AgentBadge` view models per topic (status `running` / `done` + `Holding`/`Alive` distinction / `closed` / `failed` / unknown-unavailable, `role`, tier/`Model`, `Label`, and `ReplyID`).
2. **`wsdashboard` / `wsagent` Lifecycle Hooks & Topic-Bar Live Badge UI (`internal/wsdashboard/`, `internal/wsagent/`, `assets/`):**
   - Wire a daemon-side `AgentResolver` backed by in-memory `wslive` / runner state (`wslive.Agent` at `wslive/snapshot.go:383-443`) with zero per-tick disk I/O.
   - Hook subagent lifecycle transitions (run started, turn completed, turn failed, session closed) for agents currently related to a topic, appending deduplicated single-line `EntrySystem` lifecycle entries keyed by durable event/run identity so reconnects and replays never emit duplicate logs.
   - Render tonal agent status badges in the topic bar (`dashboard-style.md`) with SSE updates on agent status changes and clickable `/s/<ReplyID>` dashboard session navigation links (never overloading `data-wb-nav`).
3. **`whiteboard` Playbook Update & `wsflow` Mirror (`agents-plugin/rsrc/whiteboard/whiteboard.md`, `agents-plugin-wsflow/rsrc/`):**
   - Document `<wb:relate agent="id:..." role?="..." action?="add|remove"/>` concisely in `agents-plugin/rsrc/whiteboard/whiteboard.md` following `ai-docs/manuals/skill-authoring.md` and `ai-docs/manuals/shipped-surface-boundary.md`.
   - Regenerate canonical manifest and byte-identical `agents-plugin-wsflow/rsrc/` mirror per `ai-docs/manuals/wsflow-mirroring.md`.
4. **Tests & Verification (`w5090`):**
   - **Go unit & compatibility tests:** `<wb:relate>` parsing/validation (`add`/`remove`/default/invalid agent ID), append-only `EntrySystem` relation recovery, old-binary `TopicDoc` UPSERT + `Entry.unknown` round-trip preservation proving T1/T2 non-loss, `AgentResolver` badge projection (`running`, `Holding`/`Alive` idle, `closed`, `failed`), lifecycle log deduplication across reconnect/replay, concurrency safety, and `TestWsflowRsrcMirrorUpToDate`.
   - **Frontend / browser verification:** Topic bar badge rendering in Dark/Light themes, SSE live status badge refresh, closed-agent retention until explicit `action="remove"`, and clickable `/s/<ReplyID>` navigation without disturbing `data-wb-nav`.
