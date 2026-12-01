---
title: "화이트보드 토픽 에이전트 연관 추적 (<wb:relate>) 및 자동 상태 로그"
related:
  261116-bug-ws-whiteboard-eta-owner-correction: sibling topic state/ETA owner hygiene
  261115-feat-ws-revive-topic-state-summaries: complementary topic state summary & revival context
  261130-refactor-drop-ws-plugin-unify-wsflow: "retires agents-plugin/ and the wsflow mirror; Phase 1 docs target whichever canonical rsrc tree exists at implementation time"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a2ea3be23499b904
sage-review-completeness-reviewed: a2ea3be23499b904
completed: 2026-12-01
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
  - Zero filesystem writes on status ticks (`ai-docs/manuals/performance.md` Rules 1-2, lines 17-24: memory is the source of truth, and an unchanged state writes nothing).
  - *Rejected alternatives:* (b) logging only link/unlink without lifecycle transitions; (c) auto-appending full turn-done summary text into topic logs (excessive log noise).

- **Technical Decision `(104)` — Source of the `closed` badge status:**
  - `wslive.Agent.Status` carries only `running` / `done` / `failed` (`agents-plugin-tool/internal/wslive/snapshot.go#L107-L111`), so the daemon-side `AgentResolver` derives `closed` from the in-memory runner closure: `wsagent.AgentStatus(...) == wsagent.AgentClosed` (`agents-plugin-tool/internal/wsagent/agent_tools.go#L292-L316`, covering `StatusClosed` and `StatusHandedOff`) or a non-empty `Record.ClosedAt`, which the dashboard already reads in memory through `AgentMetadataHost.AgentRecord` (`agents-plugin-tool/internal/wsdashboard/session_visibility.go#L46-L53`). Closure takes precedence over the `wslive.Agent` status; an agent found in neither source renders unknown/unavailable.
  - *Rejected:* inferring `closed` from a row missing in the `wslive` snapshot (absence is ambiguous with not-yet-observed, pruned, or foreign-scope rows); deriving live `closed` from persisted lifecycle log entries (the log is audit history, not live state, and would require board reads on status ticks).

- **Technical Decision `(105)` — Relatable-agent scope and agent → board mapping:**
  - `action="add"` accepts only a reply-id whose daemon agent record exists and whose parent lineage reaches the top-level lead that owns the board (whiteboards belong to that lead's session record; `agents-plugin-tool/internal/mcp/dashboard_page.go#L551-L589` builds the view from it). Anything else is refused with an error naming the reply-id. `action="remove"` skips the lineage check, so a stale relation can always be removed. The lineage is the conversation `Record.Parent` chain per Decision `(109)`; the add check and the hook walk use the same one.
  - The daemon maps a transitioning agent to its board by walking that same lineage to the top-level lead, and keeps an in-memory per-board relation index rebuilt from the append-only relation entries at load and updated on each relate apply. A transition of an agent with no relation costs no board read.
  - *Rejected:* accepting any well-formed `id:` and treating non-descendants as badge-only (lifecycle logs would silently never fire for them); scanning every board on each agent transition (per-event O(boards) work, against `ai-docs/manuals/performance.md` Rule 1).

- **Confirmed Decision `(109)=a` — Lineage notion for relatable agents:**
  - Decision `(105)`'s add check and agent → board hook walk both use the conversation `Record.Parent` (`ParentRef`, `agents-plugin-tool/internal/wsagent/record.go#L175-L179`, set for `agent.spawn` delegates). Whiteboard agent-card children, whose `ParentRef` ready ticket 261115-feat-ws-whiteboard-agent-card (Technical settlement 4) deliberately leaves unset, are refused on `add` and get no lifecycle logs in v1.
  - *Rejected:* (b) session-key parent lineage (would add card children as a second entity type to v1 and make the runner-side hook read key-directory lineage instead of the conversation record it already holds).

- **Technical Decision `(106)` — Lifecycle dedupe identity and metadata member:**
  - Turn transitions (run started, turn completed, turn failed) key on `(reply-id, Record.HolderID, Record.TurnStartSeq, kind)`. `TurnStartSeq` (`agents-plugin-tool/internal/wsagent/record.go#L283`) is taken from the current holder's line sequence (`runner_events.go`, restored from `Record.HolderSeq`, which is per `HolderID`: `record.go#L152-L160`), so it restarts after a revive or handoff to a new holder; `HolderID` keeps a later real turn from reproducing an earlier key. A conversation-wide ordinal that is monotonic across holders is an acceptable substitute if one exists at implementation time. "Session closed" has no turn of its own and keys on `(reply-id, Record.OpenGen, kind)` (`record.go#L244-L247`, counts explicit closes and survives revival). It fires where `Record.ClosedAt` is stamped, and every such site also increments `OpenGen` (`dead_binding.go` `stampClosed`, `durable_close.go`, `runner_events.go`). `StatusHandedOff` is lead-only (`runner_state.go`), so it never applies to a relatable `agent.spawn` delegate.
  - Not `TurnID` alone: durable turn identity exists only for durable-process backends (`Record.DurableTurn`), and several synthesized TurnEnd events carry no `TurnID` (`agents-plugin-tool/internal/wsagent/runner_events.go`). The key is stored in the entry's structured metadata and checked against the in-memory relation index of `(105)` before appending.
  - Relation and lifecycle metadata ride a new typed `json.RawMessage` member on `Entry`, modeled on `TopicState` / `BoardNotice` / `WaitingOn` (`agents-plugin-tool/internal/wswhiteboard/entries.go#L46-L50`); `board_notice.go` is the precedent for a daemon appending a system entry in response to a non-whiteboard event.
  - *Rejected:* `TurnID`-only keys (collapse or miss rows on paths that synthesize TurnEnd without an ID); `TurnStartSeq` without `HolderID` (silently suppresses real rows after a holder change).

- **Technical Decision `(107)` — Lifecycle entry placement and text:**
  - One lifecycle entry per related topic per transition (an agent related to several topics logs to each). Transitions the daemon did not observe are not backfilled. Topics that are closed receive no lifecycle entries, and relation/lifecycle entries never reopen a topic (system events do not reopen topics: `agents-plugin-tool/internal/wswhiteboard/entries.go#L133-L140`). They carry no `TopicState` / `WaitingOn`, so they do not count as stale-topic activity.
  - `Text` uses a prefix that collides with no existing system-event text matcher (for example the `Topic closed: ` / `Topic close result updated: ` matchers in `folders.go` and `board_db_mockup_gc.go`, panel events in `stream_view.go`, the item-event prefixes of 261201-feat-ws-unified-wref-syntax `(1917)`, and the all-`ItemID == 0` fold in `topic_state.go`), so old binaries render the lines as plain system logs. The authored `role` label renders literally inside the server-written text.
  - *Rejected:* backfilling unobserved transitions on restart (fabricates history from inference); logging to closed topics (reopens or clutters settled topics).

- **Technical Decision `(108)` — `<wb:relate>` edge cases:**
  - A repeat `add` of an already related agent with the same `role` is a no-op (no entry). With a different `role`, it appends a new add entry and the latest role wins. `remove` of an agent that is not related to the topic is refused with an error, consistent with the whiteboard's fail-loud refusals (e.g. `wb:eta`).
  - *Rejected:* silent no-op on removing an unrelated agent (hides a mistyped reply-id).

- **Compatibility Tier (`(103)=a`, T1/T2 via append-only entry log — NO T3 boundary):**
  - Per `ai-docs/manuals/release-compatibility.md`, `boardDBTopic` / `TopicDoc` JSON (`agents-plugin-tool/internal/wswhiteboard/board_db_import.go:179-185`, `board_db_write.go:153-159, 263-270`) drops unknown topic-level fields when an older binary executes an `INSERT ... ON CONFLICT DO UPDATE` (`topic_json` rewrite), whereas `Entry.UnmarshalJSON` / `MarshalJSON` (`agents-plugin-tool/internal/wswhiteboard/entry_json.go:14-48`) preserves unknown JSON fields (`e.unknown`) on append-only entries (`entries` rows are immutable after insert, `board_db_write.go:162-167`).
  - Therefore, authoritative topic–agent relation recovery derives from the append-only `EntrySystem` relation/lifecycle entries (which older binaries render as readable plain system log lines and retain intact across topic edits/rewrites), avoiding whole-file data loss on old binaries and keeping the change at **T1/T2** (patch-safe, no T3 minor bump required).
  - *Rejected alternative:* storing authoritative relations solely as a new `TopicDoc` field, which an older binary would strip on any `wb:state` / `wb:close` / item update to that topic.

## Constraints

- **Out of scope (v1):** relating whiteboard agent-card children (261115-feat-ws-whiteboard-agent-card leaves their conversation `ParentRef` unset). A follow-up may widen the lineage after that ticket lands (Decision `(109)`).

- **Implementation manuals to read before editing:**
  - `ai-docs/manuals/shipped-surface-boundary.md` (all shipped text under `agents-plugin/`, `agents-plugin-wsflow/`, and `agents-plugin-tool/` must stay downstream-first)
  - `ai-docs/manuals/skill-authoring.md` (when editing `agents-plugin/rsrc/whiteboard/whiteboard.md`)
  - `ai-docs/manuals/wsflow-mirroring.md` (while the mirror exists: regenerate canonical manifest + byte-identical `agents-plugin-wsflow/rsrc/` mirror; `TestWsflowRsrcMirrorUpToDate` must pass — see Phase 1 item 3 for the post-261130 case)
  - `ai-docs/manuals/performance.md` (zero filesystem writes or extra disk I/O on agent status ticks; live status resolved strictly from in-memory `AgentResolver` / `wslive.Snapshot`)
  - `ai-docs/manuals/release-compatibility.md` (T1/T2 patch-safe compatibility; authoritative relation recovery from append-only `EntrySystem` entries rather than `TopicDoc`)
  - `ai-docs/manuals/dashboard-style.md` (borderless Material tonal badge styling in topic bars, matching `.wb-*` tokens and `font-variant-numeric`)
- **Navigation isolation:** Agent badge `/s/<ReplyID>` deep-links must use dashboard session navigation (matching peer-session links) and must never hijack `data-wb-nav` board element jumping.
- **Routine `go test` runs on `w5090`** (do not run routine `go test` locally on Windows due to AhnLab V3).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin/, agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin/rsrc/, agents-plugin-wsflow/rsrc/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin/rsrc/, agents-plugin-wsflow/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)

## Prior Art

- `agents-plugin-tool/internal/wswhiteboard/commands.go:22-43`: `grammar` and `Commands` map (`wb:topic` group and scoped empty commands such as `state`, `eta`).
- `agents-plugin-tool/internal/wswhiteboard/view.go:255-271, 560-585, 677-683`: `TicketResolver`, `TicketBadge`, and `ViewInput.Tickets` injection pattern.
- `agents-plugin-tool/internal/wslive/snapshot.go:383-443`: `Agent` (`ID`, `Label`, `ReplyID`, `Harness`, `Status`, `Model`, `Holding`, `Alive`). (`Status` takes only `running`, `done`, or `failed` at `agents-plugin-tool/internal/wslive/snapshot.go#L108-L110`, and `Agent` has no closed field — a `closed` badge value must be derived outside `wslive.Agent`; searching `snapshot.go` for `closed` returns only the unrelated comment at line 407.)
- `agents-plugin-tool/internal/wswhiteboard/entry_json.go:14-48` vs `board_db_write.go:153-167, 263-270`: append-only entry unknown-field retention vs `TopicDoc` UPSERT overwrite behavior.

## Prior Decisions

- 261201-feat-ws-unified-wref-syntax (2026-12-01, Decisions): "Owner (1917)=a — server-written system events. The store writes brace item references into every item lifecycle event (search `\"Item {{%d}}` in `internal/wswhiteboard/store.go`..." — bearing: constrains
- 261113-feat-ws-whiteboard-topic-panels-and-log (2026-11-13, Decisions): "System-event folding (57=b): fold system events between agent log lines behind a `system events n` chip; panels and agent log lines are the main visible material." — bearing: constrains
- 261115-feat-ws-whiteboard-panel-first-stream (2026-11-15, Decisions): "Header summary remains the latest agent log. The topic header continues to use the latest agent log line, not a panel payload, question or system event." — bearing: constrains
- 261115-feat-ws-whiteboard-topic-waiting-on (2026-11-15, Result): "Added dependency/derived-owner/readiness chips ... Lifecycle values, badge children and state-filter order remain unchanged." — bearing: constrains
- 4da9a30c (2026-11-13, commit): "Embed budget cap raised 45% -> 46%: populated embed went 44.2% -> 44.9% (about 3.2 KB of head, badge, glow, pill, and popover CSS); the test comment records the step" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wswhiteboard/ (commands.go, view.go, entries.go), internal/mcp/dashboard_page.go, internal/wslive/, internal/wsdashboard/, internal/wsagent/, dashboard assets, agents-plugin/rsrc/whiteboard/whiteboard.md, agents-plugin-wsflow/rsrc/ |
| scope.surface | cross-module | wswhiteboard grammar and ViewInput, wslive snapshot reads, wsdashboard hooks and UI, shipped playbook text with wsflow mirror |
| scope.new_public_symbol | yes | AgentResolver, AgentBadge, ViewInput.Agents, wb:relate command |
| scope.new_type_contract | yes | AgentResolver interface mirroring TicketResolver at view.go#L255-L261; additive structured metadata on EntrySystem entries (new Entry member, kept by Entry.unknown in older binaries at entry_json.go#L14-L48) |
| scope.test_surface | unknown | wsrsrc/wsflow_mirror_test.go TestWsflowRsrcMirrorUpToDate exists; the ticket names new test behaviors but no test file paths, so new-files versus existing cannot be grounded |
| complexity.reuse_points | confirmed | TicketResolver, TicketBadge, ticketBadges at view.go#L255-L329; appendEntry with Kind EntrySystem at entries.go#L125; wslive.Agent at snapshot.go#L383-L443 |
| complexity.side_effect_risk | high | daemon-side lifecycle hook appends board entries on agent transitions, so dedupe across reconnect and replay and the no per-tick disk write rule of performance.md both bind |
| risk.correctness | high | relation set derived from append-only entries and lifecycle dedupe by durable event identity; closed state has no wslive.Agent field (snapshot.go#L108-L110) |
| risk.fit | moderate | closely follows the TicketResolver precedent, but the badge must stay isolated from data-wb-nav and the embed budget recorded in 4da9a30c |
| risk.test | high | needs SSE and Dark/Light browser verification plus old-binary round-trip tests, all run only on w5090 |
| risk.security_or_contract | moderate | T1/T2 compatibility depends on append-only entries rather than TopicDoc; agent id:<reply-id> input is validated and linked into dashboard session routes |

## Phases

### Phase 1: `<wb:relate>` Grammar, Append-Only Persistence & Recovery, `AgentResolver` Live Badges, Lifecycle Hooks, and Playbook Docs

**Goal:** Implement `<wb:relate agent="id:..." role?="..." action?="add|remove"/>`, durable append-only `EntrySystem` relation/lifecycle persistence & replay recovery, zero-I/O `AgentResolver` live status badges with `/s/<ReplyID>` deep-links, automated lifecycle logging hooks, and concise `whiteboard` playbook documentation.

**Scope & Behavior:**
1. **`wswhiteboard` Grammar, Append-Only Relation Persistence & `AgentResolver` Injection (`internal/wswhiteboard/`):**
   - Register `"relate"` (`wsxmlcmd.Empty`, `Attrs: []string{"agent", "role", "action"}`, `Scoped: true`) in `wswhiteboard/commands.go` and validate `agent` (`id:<reply-id>` format), optional short `role`, and `action` (`""` -> `"add"`, `"add"`, or `"remove"`). `role` is a single-line short label: reject newlines and control characters and cap its length, so relation and lifecycle `Text` stays single-line. Apply the lineage check of Decision `(105)` on `add` and the edge cases of Decision `(108)`.
   - Emit single-line `EntrySystem` relation add/remove entries carrying readable `Text` (Decision `(107)`) and additive structured metadata in a new typed `Entry` member (Decision `(106)`) so relation state reconstructs deterministically from the append-only entry log across imports, reloads, and older-binary topic rewrites (`entry_json.go:14-48`). Closed/ended agents remain in the derived relation set until explicitly removed via `action="remove"`.
   - Define `AgentResolver` (mirroring `TicketResolver` at `view.go:259`) and inject it via `ViewInput.Agents`, producing `AgentBadge` view models per topic (status `running` / `done` + `Holding`/`Alive` distinction / `closed` / `failed` / unknown-unavailable, `role`, tier/`Model`, `Label`, and `ReplyID`). `closed` comes from runner closure per Decision `(104)`, not from `wslive.Agent.Status`.
2. **`mcp` / `wsdashboard` / `wsagent` Lifecycle Hooks & Topic-Bar Live Badge UI (`internal/mcp/`, `internal/wsdashboard/`, `internal/wsagent/`, `assets/`):**
   - Wire a daemon-side `AgentResolver` backed by in-memory `wslive` / runner state (`wslive.Agent` at `wslive/snapshot.go:383-443`) with zero per-tick disk I/O. Inject it where the served `ViewInput` is built: `servedViewInput` in `agents-plugin-tool/internal/mcp/dashboard_page.go#L551-L589`, next to `Tickets: &whiteboardTickets{...}`, and wherever else a `ViewInput` with `Tickets` is built (e.g. `internal/mcp/whiteboard_nudges.go`) when that view renders topic bars.
   - Hook subagent lifecycle transitions (run started, turn completed, turn failed, session closed) for agents currently related to a topic, mapped and deduplicated per Decisions `(105)`–`(107)`, appending single-line `EntrySystem` lifecycle entries so reconnects and replays never emit duplicate logs.
   - Render tonal agent status badges in the topic bar (`dashboard-style.md`) with SSE updates on agent status changes and clickable `/s/<ReplyID>` dashboard session navigation links (never overloading `data-wb-nav`). Board re-render follows the dashboard page-cache dependency model (`agents-plugin-tool/internal/wsdashboard/stream_cache.go`): the board region depends on the related agents' status-relevant fields only (status, closure, `Holding`/`Alive`, model, label), never on every live-activity tick. Badge CSS stays within the embed budget recorded in `4da9a30c`.
3. **`whiteboard` Playbook Update & `wsflow` Mirror (`agents-plugin/rsrc/whiteboard/whiteboard.md`, `agents-plugin-wsflow/rsrc/`):**
   - Edit whichever canonical resource tree exists at implementation time, and run the mirror or single-package check that is current then: ready ticket 261130-refactor-drop-ws-plugin-unify-wsflow (Phase 2) retires `agents-plugin/` and the mirror machinery.
   - Document `<wb:relate agent="id:..." role?="..." action?="add|remove"/>` concisely in the canonical `whiteboard.md` (today `agents-plugin/rsrc/whiteboard/whiteboard.md`) following `ai-docs/manuals/skill-authoring.md` and `ai-docs/manuals/shipped-surface-boundary.md`.
   - While the mirror exists, regenerate the canonical manifest and byte-identical `agents-plugin-wsflow/rsrc/` mirror per `ai-docs/manuals/wsflow-mirroring.md`; after 261130 lands, run its single-package check instead.
4. **Tests & Verification (`w5090`):**
   - **Go unit & compatibility tests:** `<wb:relate>` parsing/validation (`add`/`remove`/default/invalid agent ID, non-descendant `add` refused including a card child with unset `ParentRef`, repeat `add` same/different role, `remove` of an unrelated agent refused), append-only `EntrySystem` relation recovery, old-binary `TopicDoc` UPSERT + `Entry.unknown` round-trip preservation proving T1/T2 non-loss, `AgentResolver` badge projection (`running`, `Holding`/`Alive` idle, `closed` from runner closure, `failed`, unknown), lifecycle log deduplication across reconnect/replay including TurnEnd events without `TurnID`, a holder change after revive (no suppressed real rows), and revive-then-close (`OpenGen`), one entry per related topic, no entry on closed topics and no reopen, concurrency safety, and the mirror/single-package resource check current at implementation time (`TestWsflowRsrcMirrorUpToDate` while the mirror exists).
   - **Frontend / browser verification:** Topic bar badge rendering in Dark/Light themes, SSE live status badge refresh, closed-agent retention until explicit `action="remove"`, and clickable `/s/<ReplyID>` navigation without disturbing `data-wb-nav`.

### Result (da9eba8) - 2026-12-01

Implemented scoped `wb:relate` add/remove commands with descendant validation, literal single-line roles capped at 64 Unicode characters, same-role no-op behavior, role replacement history, and stale-link removal. Relations and lifecycle identities live in additive `Entry.AgentEvent` metadata on immutable system entries; closed agents remain linked until explicit removal.

The runner captures holder/turn and close-generation identities at observed lifecycle edges. A draining daemon queue routes through the resident relation index and appends one deduplicated line per related open topic. Duplicate/unrelated events perform zero measured file operations and do not change board revisions. Closed topics stay closed, and relation/lifecycle events carry no topic-state or waiting-on stamps.

Related-agent topic badges resolve resident record and snapshot evidence, including running, idle, failed, closed and unavailable states, label, role, model and tier. Session links use `/s/<ReplyID>`. Board, topic, SSE and full-history caches depend on badge fields and retain unaffected topic units. Sources are bound at startup for direct history requests. The canonical wsflow whiteboard resource and generated manifest document the command; the retired package tree was not recreated.

Verification:

- `go test -short -timeout 30m ./internal/wswhiteboard ./internal/wsdashboard ./internal/wsagent ./internal/mcp ./internal/wspackage ./internal/wsrsrc ./internal/wslive`: passed all seven packages (MCP 1157.052s). This run compiled at `272b6c9`; the later review fixes were verified by the post-review race tests, final build and Windows vet below.
- Focused relation, lifecycle, clone, projection and cache tests with `-race` across `wswhiteboard`, `wsagent`, `mcp` and `wsdashboard`: passed. Post-review projection/history and startup-binding race tests passed; existing topic-history and board-cache regressions passed.
- `go build -o /private/tmp/ws-topic-agent-final ./cmd/ws-mcp` and `GOOS=windows go vet ./...`: passed.
- Chromium `TestTopicAgentBadgesBrowser` and `TestTopicAgentBadgeSSEBrowser`: Light and Dark passed, including live idle/closed refresh, closed retention and dashboard session navigation. Explicit removal is covered by relation and full-history tests.
- `python3 scripts/generate-package-assets.py` and `--check`: passed; real resource manifest generation test passed. `python3 -m unittest discover ../agents-plugin-wsflow/tests`: 203 tests, 3 skipped, passed.
- `node frontend/build.mjs --check` and frontend `npm run verify`: passed (165 TypeScript tests). Both required legacy globs ran together with `env -u WS_PLAYWRIGHT_MODULE node --test --test-reporter=dot internal/wsdashboard/*.test.js testdata/*.test.cjs`; ten existing dashboard failures remain: hidden-HUD animation assertion (1), toolbar extraction missing `opt` (3), settings fake DOM missing `appendChild` (5), and voice line-count assertion (1). Their failing tests and relevant loaded assets are byte-identical to `16f133f0f`. The root `testdata/*.test.cjs` command separately exited 0 with the same unset environment.
- LF, non-exempt byte limits, no new `:has(` CSS selectors, and `git diff 16f133f0f --check`: passed. Existing oversized source files did not grow; the harness-name scanner was reduced below the cap by extracting its MCP compatibility table.

Independent lite review: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f5a06e21/review-paths/d37c0020-01-findings.md`. The Critical misuse of identity-only `Runner.Lineage` as closure evidence and Important mock-fidelity gap were fixed in `b9834af`; closure now uses resident `ClosedAt`/`HandedOffAt`, and the test double reproduces the runner's closed-state identity projection. The minor cold-history binding finding was fixed too. No second review was requested under the lite allocation.

Compatibility remains T1/T2, with no T3 boundary: `entries.go:48` adds the metadata member, `entry_json.go:14-47` preserves unknown entry JSON for older readers, and `board_db_write.go:156-172` updates topic JSON separately while only inserting new entry rows. The old-entry round-trip and topic-UPSERT recovery test proves relation retention after reload. Persistence uses the existing Type 4 board SQLite store. `Env` and the MCP compatibility-name table moved into small companion files to meet the file budget. Relation indexing is rebuilt when a board loads; unobserved pre-load transitions are not backfilled.

Remaining limitation: the ten unchanged legacy dashboard JavaScript failures above are outside this ticket. No implementation or review finding remains open. No approved visual reference was linked for a side-by-side comparison.
