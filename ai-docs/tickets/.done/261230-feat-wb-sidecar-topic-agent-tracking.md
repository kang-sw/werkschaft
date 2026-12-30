---
title: 화이트보드 사이드카 활성 시 토픽-에이전트 상태 전달 및 board_index 연계 메타데이터 추가
related:
  261216-feat-whiteboard-sidecar-agent: introduced the persistent whiteboard executor whose Lead handoff this ticket extends
  261219-feat-whiteboard-sidecar-curator-and-board-index: introduced the mechanical board_index this ticket extends
  261227-chore-whiteboard-hygiene-review-followups: adjacent open whiteboard follow-ups; also edits toolsot/08_board_tracker.d.ts
  261201-feat-ws-whiteboard-topic-agent-relate: introduced wb:relate / wb:unrelate and the resident relation index this ticket reads
  261230-feat-wb-rubber-stamp-activation-phrase: edits other clauses of the same two sidecar Lead guides and rsrc/manifest.json; either may land first, and the second regenerates the manifest
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 60695e63dc947226
sage-review-completeness-reviewed: 60695e63dc947226
promoted: 2026-12-30
completed: 2026-12-30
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
   active, `mcp/whiteboard_text.go` (`executeGuidePart`, spliced in by
   `playbook_render.go`) routes the Lead to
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
- **(10680) [confirmed]** Expose resident `TopicAgentRelations()` as an optional
  sorted `agents: [{id, role}]` slice, plus an `omitted_agents` count on budget
  truncation (both `omitempty`), on detailed `touched` topics in `board_index`.
  This stays purely inside the `BoardDB` boundary with zero extra I/O or
  lock-ordering/snapshot races, keeps the 4096-byte cap unchanged, and respects
  the existing split where the Lead owns live child status (`agent_list`) and the
  dashboard UI resolves live status at render time once `<wb:relate>` is recorded.
  - *Rejected:* live-enriching `{id, role, status}` via
    `dashboard_agent_relations.go`.
  - *Rejected:* adding agent arrays to `other_open` summaries, which must stay
    compact so panels and items are not displaced under the byte cap.
- **(10681) [confirmed]** Sidecar prompt contract:
  `agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md` and
  `vanilla-whiteboard-execute.md` have the Lead include each affected topic's
  tracked child agent IDs (`id:<reply-id>`), roles, current status context, and
  attach/detach/replace instructions in `whiteboard.execute` intents and
  reconcile against the linked agents returned by `board_index`.
  `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md` has the
  executor emit `<wb:relate agent="id:<reply-id>" role="..."/>` and
  `<wb:unrelate .../>` strictly from Lead-supplied IDs, never guess, search for,
  or invent agent IDs, and report missing or contradictory metadata in
  `## Issues`. Regenerate `rsrc/manifest.json` and embedded Go package assets via
  `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`.
  This fixes the exact sidecar contract gap with minimal blast radius.
  - *Rejected:* modifying direct-mode `rsrc/whiteboard/whiteboard.md`.
  - *Rejected:* modifying `wswhiteboard/query.go`.
- **(10682) [confirmed]** Standalone ticket, T0 vs `v0.57.1` with no Compat Ledger
  row. Update `internal/mcp/toolsot/08_board_tracker.d.ts`, run
  `go generate ./internal/mcp`, and update `testdata/tools_golden.json` and
  `testdata/return-shapes/baseline.json` (+ `conv-board.txt`) if reachable shapes
  change. Verify with targeted Go tests, `generate-package-assets.py --check`,
  Python unittest discovery, and structural contract tests without brittle
  prose pins.

- **(10701) Auto-confirmed (technical):** `agents[].id` carries the full address
  form `id:<reply-id>` in JSON and text, so the Lead can compare it with
  `agent.list` and pass it on unchanged for `<wb:relate>` / `<wb:unrelate>`, which
  refuse an ID without the `id:` prefix (`applyRelate`). `IndexTopic` keeps the
  bare reply ID, as `TopicAgentLink` does, and `mcp` adds the prefix. Rejected: the
  bare reply ID on the wire, which every reader would have to re-prefix.
- **(10702) Auto-confirmed (technical):** Linked agents also appear in the restore
  rendering of the index (`### Whiteboard topics`, `renderBoardIndex`), whose
  topics are all detailed and which has no touched group. That section is what the
  Lead sees right after a compaction, which is the visibility (10673) asks for.
  `other_open` summaries still carry none (10680). Rejected: agents on execute
  results only, which leaves the Lead blind until its next write to each topic.
- **(10703) Auto-confirmed (technical):** Within a topic, agents are allocated last,
  after its panels and open items, in both budget layers (`buildBoardIndexLocked`
  and `allocateIdx`), stopping at the first link that does not fit. The omission
  marker is reserved only for topics that have links, so an index without links
  stays byte-identical to today. Accepted cost: a `whiteboard.execute` that touches
  no topic reads the restore view, so on a crowded board links that `other_open`
  drops can shorten a later topic's `open_item_ids`. The loss is counted in
  `omitted_open_items`, as it already is for panels. Rejected: agents before panels
  and items, which would displace them under the cap.
- **(10704) Auto-confirmed (technical):** The index reads each selected topic's links
  from the cached display facts (`topicDisplaySummary.Facts.Agents`), the same
  resident links that `TopicAgentRelations()` returns. Rejected: calling
  `TopicAgentRelations()` from `BoardIndex`, which would deadlock because both take
  the non-reentrant `b.mu`.
- **(10705) Auto-confirmed (announced):** The two Lead guides describe linking,
  unlinking, and replacing in plain words and never contain a `wb:` literal; only
  the executor playbook names `<wb:relate>` / `<wb:unrelate>`. Citation:
  `checkSidecarText` in `mcp/whiteboard_sidecar_prompt_test.go` rejects `wb:` in the
  rendered Lead prompt, and (10681) gives the Lead instructions and the executor
  the tags.
- **(10706) Auto-confirmed (announced):** The Lead asks to unlink an agent when it
  is done with the topic or replaced, and the executor changes links only when the
  Lead's intent asks. Citation: direct mode already unlinks "when done/replaced"
  (`rsrc/whiteboard/whiteboard.md`), links are never removed automatically
  (261201-feat-ws-whiteboard-topic-agent-relate), and (10681) limits the executor
  to what the Lead supplies.

## Constraints

- **Compatibility (T0 vs `v0.57.1`).** All new `board_index` fields must be
  additive and `omitempty` (old clients ignore them; new clients tolerate their
  omission by old servers). Keep the existing 15-topic / 4096-byte `board_index`
  response bounds unchanged. No durable store migration, no minor bump, no Compat
  Ledger row required.
- **Hot-path I/O and locking boundary.** Keep `board_index` construction inside
  the resident `BoardDB` projection, under the `b.mu` lock `BoardIndex` already
  holds (10704), with zero extra SQLite queries, zero live-agent resolver calls
  across the `BoardDB`/`boards` boundary, and zero lock-ordering hazards.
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
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/skill-authoring.md` (declared for `agents-plugin-wsflow/rsrc/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

## Prior Decisions

- 261219-feat-whiteboard-sidecar-curator-and-board-index (2026-12-19, Decisions (07)): "emitting `board_index` only on `whiteboard.execute` returns (leaves the lead blind after restore / before first execute)" — bearing: supports (rejected alternative; see (10702))
- 261219-feat-whiteboard-sidecar-curator-and-board-index (2026-12-19, Decisions (6134)): "deterministically omit nested metadata tails with explicit per-topic omitted counts, then whole topic tails with omitted_topics" — bearing: constrains
- 261219-feat-whiteboard-sidecar-curator-and-board-index (2026-12-19, Decisions (6137)): "Reuse current-generation cached topic/panel facts for the index through a narrow exported internal BoardDB metadata-projection accessor shared by execute and restore." — bearing: supports
- d3910d7566 (2026-12-20, commit): "one allocator (allocateIdx) driven by per-representation codecs that measure actual encoded values" — bearing: constrains
- 261201-feat-ws-whiteboard-topic-agent-relate (2026-12-01, Decisions): "Closed or ended agents are **never** auto-removed from a topic's relation set" — bearing: supports (stale links stay until the Lead asks for removal)
- 261201-feat-ws-whiteboard-topic-agent-relate (2026-12-01, Decisions (105)): "skips the lineage check, so a stale relation can always be removed" — bearing: supports
- bfaa2ccbd9 (2026-12-10, commit): "Owner (3482)=a approved tightening the 75-word wb:relate bullet to a 31-word 1-liner" — bearing: constrains (keep the new prompt text short)

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wswhiteboard/board_index.go, mcp/whiteboard_index.go, mcp/whiteboard_execute_result.go, mcp/toolsot/08_board_tracker.d.ts, three rsrc prompts, rsrc/manifest.json |
| scope.surface | cross-module | wswhiteboard.BoardIndex feeds the mcp whiteboard.execute result and the restore section; prompts ship in wsflow |
| scope.new_public_symbol | yes | a new exported index agent type and IndexTopic fields in internal/wswhiteboard/board_index.go |
| scope.new_type_contract | yes | optional agents and omitted_agents on boardIndexTopic, reflected into the whiteboard.execute return shape |
| scope.test_surface | existing | board_index_test.go, whiteboard_index_test.go, whiteboard_execute_index_test.go, whiteboard_sidecar_prompt_test.go |
| complexity.reuse_points | confirmed | topicDisplaySummary.Facts.Agents, TopicAgentLink, allocateIdx, idxCodec, cleanseKeys, generate-package-assets.py --regen-manifest |
| complexity.side_effect_risk | moderate | links share the 4096-byte cap, so a link on an earlier topic can shorten a later topic's tail |
| risk.correctness | moderate | two budget layers, two codecs, memo cloning and omission counts must agree |
| risk.fit | low | follows the held and rubber-stamp additions to the same index |
| risk.test | low | existing budget, determinism and codec tests extend directly |
| risk.security_or_contract | moderate | additive T0 wire fields; roles are free text and need the same session-key scrub as titles |

## Phases

### Phase 1: Add Sidecar Topic-Agent Tracking Prompt Contract and `board_index` Linked-Agent Projection

Goal: deliver the Option A contract (10673) as settled by (10680)-(10682).

1. **`board_index` projection and wire schema** ((10680), (10682), (10701)-(10704)):
   - **Store (`internal/wswhiteboard/board_index.go`):** add the linked agents
     (bare reply ID and role, sorted by reply ID) and an omitted count to
     `IndexTopic`; the cost helper counts the `id:` prefix that `mcp` adds (10701).
     Fill them from the cached facts per (10704), for touched topics when a touched
     set is given and for every selected topic in the restore view. Charge them to
     `boardIndexByteBudget` per (10703), and copy the new slice in
     `cloneBoardIndex` so callers cannot reach the memo.
   - **Wire (`internal/mcp/whiteboard_index.go`):** add `agents: [{id, role}]` and
     `omitted_agents` to `boardIndexTopic` (all `omitempty`, including `role`),
     carry them through `idxTopics`, `allocateIdx`, both codecs,
     `executeBoardIndex`, and `boardIndexSnapshot.text()`. Text follows the panel
     form: ` agents=id:<reply-id>=<role>,...` (no `=<role>` when it is empty) and
     ` +N more agents`. `boardIndexTopicSummary` does not change.
   - **Scrub (`boardIndexSnapshot` in `internal/mcp/whiteboard_execute_result.go`):**
     pass each role through `cleanseKeys`, as titles already are.
   - Relation-free topics omit both fields, no live resolver is called, and the
     15-topic / 4096-byte bounds stay as they are.
   - **Tool docs (`internal/mcp/toolsot/08_board_tracker.d.ts`):** name linked agent
     IDs and roles in the sentence that lists what `board_index` details. From
     `agents-plugin-tool/`, run `go generate ./internal/mcp`; the return shape comes
     from the Go types. The changed description needs a new
     `testdata/return-shapes/baseline.json`:
     `WS_REGEN_RETURN_SHAPE_BASELINE=1 go test ./internal/mcp -run '^TestDocReturnShapePreservesExistingSurfaces$'`.
     Regenerate `testdata/tools_golden.json` only if the `@wireDesc` text or input
     schema changes. `conv-board.txt` covers `conv.board` and should not change.
2. **Sidecar Lead and executor prompt contracts and shipped assets** ((10681), (10705), (10706)):
   - `agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md` and
     `vanilla-whiteboard-execute.md`: for each affected topic, the Lead passes the
     tracked child agent IDs (`id:<reply-id>`), roles, current status context, and
     what to link, unlink, or replace, after comparing with the agents that
     `board_index` lists. State that the Lead asks to unlink an agent when it is
     done with the topic or replaced, not merely between turns (10706). Fold this into existing bullets:
     `TestWhiteboardSidecarLeadPrompts` expects exactly 12 rules in
     `whiteboard-execute.md` and a sidecar prompt shorter than the direct one.
   - `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md`: the
     executor emits `<wb:relate agent="id:<reply-id>" role="..."/>` and
     `<wb:unrelate agent="id:<reply-id>"/>` inside the dispatched topic, only from
     Lead-supplied IDs. A replacement is an unlink plus a link; a role change is a
     repeated relate with the new role. `role` is a short label for the agent's job,
     never its live status, which the board resolves at render time. The executor
     changes links only when the intent asks, even though the `whiteboard` playbook
     it reads tells a direct Lead to unlink finished agents (10706). It never
     guesses, searches for, or invents an ID, and reports missing or contradictory
     agent data and refused links under `## Issues`.
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` and the embedded Go assets
     from the repo root with
     `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`,
     and commit the manifest. The embedded output in
     `agents-plugin-tool/internal/wspackage/generated/` is untracked except for its
     `PLACEHOLDER`.
   - Keep `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` and
     `internal/wswhiteboard/query.go` untouched.
3. **Tests and verification** ((10682)):
   - `wswhiteboard/board_index_test.go`: links on touched and restore topics match
     `TopicAgentRelations()` on cold and warm boards, a relate or unrelate commit
     refreshes the memo, mutating a result does not reach later reads, links are
     cut last and counted, and untouched topics carry none in the touched view.
   - `mcp/whiteboard_index_test.go` and `mcp/whiteboard_execute_index_test.go`: exact
     `{id, role}` in JSON, text, and restore output; unchanged output for boards
     without links; no agents in `other_open`, including an execute that touches no
     topic on a crowded board, with its omission counts exact; all representations
     stay within 4096 bytes with kept plus omitted equal to the total; repeated renders are
     identical; a session key in a role is redacted; and a decoder without the new
     fields still reads the result (T0).
   - `mcp/whiteboard_sidecar_prompt_test.go`: keep the existing contracts passing.
     Add no sentence or phrase pins for the new guidance; compare the three
     rendered prompts with (10681), (10705), and (10706) by reading them, and record
     that in the Result.
   - From `agents-plugin-tool/`, run
     `go test -count=1 ./internal/wswhiteboard ./internal/wsrsrc`,
     `go test -count=1 -run 'BoardIndex|Whiteboard|BoardSidecar|RubberStamp|ReturnShape|ToolsGolden|HarnessWording' ./internal/mcp`,
     and `go test -count=1 -run 'Agent|Overview' ./internal/wsdashboard`.
   - From the repo root, run
     `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` and
     `python3 -m unittest discover agents-plugin-wsflow/tests`.

### Result (086a5ffa59) - 2026-12-30

The two sidecar Lead guides now request per-topic child addresses, roles, status
and explicit link instructions. The executor uses only supplied IDs, keeps
live status out of roles and reports ambiguous or refused changes. I read both
rendered guides and the spawned executor instructions against (10681), (10705)
and (10706). The Lead keeps links between turns and requests removal on
completion or replacement. Only the executor names the relation tags.

Detailed touched and restore topics expose sorted links and omission counts
from cached display facts. Both budgets allocate agents after panels and open
items. The 15-topic and 4096-byte limits remain, roles are scrubbed before
encoding, and `other_open` stays compact. The generated catalog and two
`whiteboard.execute` baseline hashes changed. The wire golden and
`conv-board.txt` remain unchanged. T0 transparent versus v0.57.1, with no
Compat Ledger row.

Two prerequisites approved by the lead were needed for real executor updates.

- Forwarding workers lack an agent host. After admission, only a non-router
  sidecar on the rewritten owner board may use RecordReader to supply ID
  and Parent to SpawnLead. Malformed chains fail closed. Unlinking a stale
  agent needs no fresh lineage check.
- Agent events are system entries outside semantic Effects. The Go-only
  `Outcome.AgentLinkTopics` records actual appends after rollback checks.
  Only committed changes count toward status and touched topics. An unchanged
  role remains a no-op. Neither change adds tools or durable fields.

Verification passed with zero warnings.

- The whiteboard and resource suites reported 4167 passing tests and subtests
  and 9 skips. The ticket's focused MCP run plus freshness and evidence checks
  reported 987 passes and 6 skips. Six targeted MCP race checks passed.
- Dashboard Agent and Overview checks passed using a non-hidden temporary
  fixture directory. Windows static guards and the wait ratchet passed
  with no baseline additions. Linux and Windows amd64 test builds passed for
  MCP and whiteboard.
- Package asset regeneration and check passed. Python discovery ran 285 tests
  with 5 skips. Return shape preservation, executor catalog, generated freshness
  and tool golden parity passed after regeneration.

Four independent read-only large reviewers recorded clean receipts for
`8f2cab15d0..086a5ffa59`. Correctness, tests and performance had no findings.
Fit noted two minor consistency points about zero-length slices and iteration
style. Neither affects serialized output or the detached projection.
