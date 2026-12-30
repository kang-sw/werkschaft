---
title: 화이트보드 사이드카 활성 시 토픽-에이전트 상태 전달 및 board_index 연계 메타데이터 추가
related:
  261216-feat-whiteboard-sidecar-agent: introduced the persistent whiteboard executor whose Lead handoff this ticket extends
  261219-feat-whiteboard-sidecar-curator-and-board-index: introduced the mechanical board_index this ticket extends
  261227-chore-whiteboard-hygiene-review-followups: adjacent open whiteboard follow-ups
---

# Whiteboard Sidecar Topic-Agent Tracking Contract and Board Index Agent Metadata

## Background

Under the `whiteboard-executor` sidecar mode, whiteboard topic-to-agent matching
breaks: active topics display 0 matched agents even while 6+ child agents are
running in the HUD.

A codebase audit (`internal/wswhiteboard`, `internal/mcp`,
`agents-plugin-wsflow/rsrc`) established three causes:

1. **Explicit-only relation model.** The whiteboard UI renders topic agent badges
   and live status strips strictly from explicit
   `<wb:relate agent="id:<reply-id>" role="..."/>` / `<wb:unrelate .../>` history
   (`wswhiteboard/agent_relations.go`, `topic_facts.go`, `view_build.go`,
   `assets/page.tmpl`). Once linked, live status
   (`running`/`done`/`failed`/`closed`) is resolved at render time via
   `mcp/dashboard_agent_relations.go`, and lifecycle events propagate to related
   open topics. Without `<wb:relate>`, `.Agents` is empty.
2. **Sidecar prompt asymmetry and zero sidecar discovery.** Direct whiteboard
   mode (`rsrc/whiteboard/whiteboard.md`) instructs the Lead to call
   `<wb:relate>` / `<wb:unrelate>` for active descendants. When sidecar mode is
   active, `workflow_manual_core.go` and `playbook_render.go` route the Lead to
   `whiteboard-execute.md` / `vanilla-whiteboard-execute.md`, and neither those
   Lead guides nor `whiteboard-executor.md` mention `<wb:relate>`,
   `<wb:unrelate>`, or passing tracked agent IDs and statuses. The sidecar
   executor has strictly 6 board tools plus `compact`
   (`wsagent/board_sidecar.go`) with no `agent.list` or spawn visibility (by
   design), so it cannot discover topic-agent links on its own.
3. **`board_index` blind spot.** `wswhiteboard/board_index.go` and
   `mcp/whiteboard_index.go` expose topic state, rubber-stamp flag, panels, and
   open items, but omit linked agent relations (`TopicAgentRelations()`). After
   compaction or long sessions, the Lead cannot see already-attached or stale
   links on touched topics from `board_index` alone.

## Decisions

- **(10673) [confirmed]** Implement Option A (T0): add an explicit per-topic
  tracked-agent handoff and `<wb:relate>` / `<wb:unrelate>` rules to both sidecar
  Lead guides and the executor playbook, AND add additive optional linked-agent
  metadata to `board_index` so the Lead retains visibility of attached and stale
  links across compactions.
  - *Rejected:* Option B (prompt-only, without `board_index` agent metadata):
    leaves the Lead blind to stale or existing links in `board_index` after
    compaction.
  - *Rejected:* Option C (Lead sidecar prompt only): leaves
    `whiteboard-executor.md` without a self-contained anti-guessing contract and
    leaves `board_index` blind.

## Constraints

- **Compatibility (T0 vs `v0.57.1`).** All new `board_index` fields must be
  additive and `omitempty` (old clients ignore them; new clients tolerate their
  omission by old servers). Keep the existing 15-topic / 4096-byte `board_index`
  response bounds unchanged. No durable store migration, no minor bump, no Compat
  Ledger row required.
- **Hot-path I/O and locking boundary.** Keep `board_index` construction inside
  the resident `BoardDB` projection (`TopicAgentRelations()` under the `BoardDB`
  lock) with zero extra SQLite queries, zero live-agent resolver calls across the
  `BoardDB`/`boards` boundary, and zero lock-ordering hazards.
- **Sidecar boundary (downstream-neutral).** Do not grant `agent.list`, shell,
  file, or spawn-inspection tools to `whiteboard-executor`. Keep all shipped
  prompt text strictly downstream-neutral per
  `ai-docs/manuals/shipped-surface-boundary.md`, and mirror/regenerate assets
  cleanly via `agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`
  (never hand-edit generated outputs).
- **Out of scope.** Direct-mode `rsrc/whiteboard/whiteboard.md` (already
  documents `<wb:relate>` / `<wb:unrelate>`), `whiteboard.query` schema changes,
  live-status enrichment inside `board_index`, and
  `261115-feat-ws-whiteboard-agent-card`.
- **Testing discipline.** Follow `ai-docs/manuals/testing.md`: no brittle
  verbatim prose-pin tests; assert structural contracts and behavior.
- **Conventions:**
  - Convention: `ai-docs/manuals/shipped-surface-boundary.md` (paths: `agents-plugin-wsflow/`, `agents-plugin-tool/`)
  - Convention: `ai-docs/manuals/skill-authoring.md` (paths: `agents-plugin-wsflow/rsrc/`)
  - Convention: `ai-docs/manuals/wsflow-mirroring.md` (paths: `agents-plugin-wsflow/`)
  - Convention: `ai-docs/manuals/release-compatibility.md` (paths: `agents-plugin-tool/internal/`)
  - Convention: `ai-docs/manuals/performance.md` (paths: `agents-plugin-tool/`)
  - Convention: `ai-docs/manuals/testing.md` (paths: `agents-plugin-tool/`)

## Open Decision Queue

Last ID: (10683)

- **(10680) [open] [technical] Persisted `{id, role}` projection on detailed `touched` topics in `board_index` (no live resolver call, 4096-byte cap unchanged)**
  - Expose resident `TopicAgentRelations()` as an optional sorted
    `agents: [{id, role}]` slice (plus an `omitted_agents` count on budget
    truncation, both `omitempty`) on detailed `touched` topics in `board_index`,
    over live-enriching `{id, role, status}` via `dashboard_agent_relations.go`
    or adding agent arrays to `other_open` summaries. This stays purely inside
    the `BoardDB` boundary with zero extra I/O or lock-ordering/snapshot races,
    keeps `other_open` compact so panels and items are not displaced under the
    unchanged 4096-byte cap, and respects the existing split where the Lead owns
    live child status (`agent_list`) and the dashboard UI resolves live status at
    render time once `<wb:relate>` is recorded.

- **(10681) [open] [technical] Sidecar Lead and executor prompt contract (`whiteboard-execute.md`, `vanilla-whiteboard-execute.md`, `whiteboard-executor.md`)**
  - Update
    `agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md` and
    `vanilla-whiteboard-execute.md` so the Lead includes each affected topic's
    tracked child agent IDs (`id:<reply-id>`), roles, current status context, and
    attach/detach/replace instructions in `whiteboard.execute` intents and
    reconciles against returned `board_index` linked agents; update
    `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md` so the
    executor emits `<wb:relate agent="id:<reply-id>" role="..."/>` and
    `<wb:unrelate .../>` strictly from Lead-supplied IDs, never
    guesses/searches/invents agent IDs, and reports missing or contradictory
    metadata in `## Issues`, over touching direct
    `rsrc/whiteboard/whiteboard.md` or `wswhiteboard/query.go`. This fixes the
    exact sidecar contract gap with minimal blast radius. Regenerate
    `rsrc/manifest.json` and embedded Go package assets via
    `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`.

- **(10682) [open] [announced] T0 compatibility, placement, codegen/golden regeneration, and verification boundary**
  - Cited: `ai-docs/manuals/release-compatibility.md`,
    `ai-docs/manuals/shipped-surface-boundary.md`,
    `ai-docs/manuals/skill-authoring.md`, `ai-docs/manuals/wsflow-mirroring.md`,
    `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md`.
    Standalone `todo/` ticket `261230-feat-wb-sidecar-topic-agent-tracking`, T0
    vs `v0.57.1` (no Compat Ledger row); update
    `internal/mcp/toolsot/08_board_tracker.d.ts`, run
    `go generate ./internal/mcp` (`tools_generated.go`), inspect/update
    `testdata/tools_golden.json` and `testdata/return-shapes/baseline.json`
    (+ `conv-board.txt`) if reachable shapes change; verify with targeted Go
    tests (`wswhiteboard`, `mcp`, `wsdashboard`, `wsrsrc`),
    `generate-package-assets.py --check`, and
    `python3 -m unittest discover agents-plugin-wsflow/tests`.

- **(10683) [open] [policy] Promote `261230-feat-wb-sidecar-topic-agent-tracking` to `ready/` immediately after ODQ settlement?**
  - Options:
    - **a (Recommended):** Promote to `ready/` via local `ticket-handler` (Sage
      design + completeness review), push branch, and hand off to the primary
      implementation host execution queue.
    - **b:** Retain in `todo/` backlog for now.

## Phases

### Phase 1: Add Sidecar Topic-Agent Tracking Prompt Contract and `board_index` Linked-Agent Projection

Goal: deliver the confirmed Option A contract (10673). The mechanism details
below are proposals that depend on open items (10680)–(10682); reconcile this
phase with their settlement before implementation.

1. **`board_index` projection and wire schema** (pending (10680), (10682)):
   - Extend `internal/wswhiteboard/board_index.go` to project resident
     `TopicAgentRelations()` (`TopicAgentLink{ReplyID, Role}`) under the existing
     `BoardDB` mutex and byte budget, keeping relation-free topics omitting the
     field completely, with deterministic sort order and zero live-resolver
     calls.
   - Extend `internal/mcp/whiteboard_index.go` (JSON and compact text
     formatting, omission count propagation) and
     `internal/mcp/toolsot/08_board_tracker.d.ts`, run
     `go generate ./internal/mcp` (`tools_generated.go`), and update
     `testdata/tools_golden.json` and `testdata/return-shapes/baseline.json`
     (+ `conv-board.txt`) if reachable shapes change.
2. **Sidecar Lead and executor prompt contracts and shipped assets** (pending (10681)):
   - Update `agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md`,
     `agents-plugin-wsflow/rsrc/lead-workflow-manual/vanilla-whiteboard-execute.md`,
     and `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md`.
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` and embedded Go assets
     using `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`
     and verify with `--check`.
   - Keep `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` and
     `internal/wswhiteboard/query.go` untouched.
3. **Tests and verification** (pending (10682)):
   - Add or update tests covering relation-free omission, exact `{id, role}`
     projection without live-resolver calls, byte-budget and omission
     determinism, old-decoder tolerance (T0), and structural prompt contracts
     without brittle verbatim prose pins
     (`wswhiteboard/board_index_test.go`, `mcp/whiteboard_index_test.go`,
     `mcp/whiteboard_execute_index_test.go`,
     `mcp/whiteboard_sidecar_prompt_test.go`).
   - Run targeted Go suites (`internal/wswhiteboard`, `internal/mcp`,
     `internal/wsdashboard`, `internal/wsrsrc`),
     `generate-package-assets.py --check`, and
     `python3 -m unittest discover agents-plugin-wsflow/tests`.
