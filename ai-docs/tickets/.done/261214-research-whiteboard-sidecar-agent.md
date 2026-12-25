---
title: 화이트보드 전담 사이드카 에이전트 및 whiteboard.execute 동기·비동기 위임 아키텍처 리서치
completed: 2026-12-25
---

# Research: Dedicated Whiteboard Sidecar Agent and Sync-First `whiteboard.execute` Delegation

## Background

Hosted top-level leads currently own all whiteboard rendering, XML command syntax, `<ws:view>` authoring, Korean prose maintenance, and board querying directly inside the lead's own context window. Empirical measurement of a live hosted lead session (`id:cardiacboundlessdiametergoldmine`) and static prompt inspection show that whiteboard instructions, tool traffic, XML syntax retries, and Hangul board payloads consume a large fraction of both static and runtime lead context.

The goal of this research is to design a **strictly per-session opt-in** whiteboard sidecar architecture that completely strips whiteboard authoring skills, Korean prose maintenance, query log noise, and visual/XML grammar from the lead's context while preserving deterministic `(nn)` ID synchronization and safe turn/inbox semantics via a sync-first (60s) / async-fallback `whiteboard.execute` MCP surface.

## Empirical Prompt and Context Budget Analysis

Measured on `develop` (`ns=ws`, `skeptical_posture=on`, `tracker_enabled=off`, `parallel_worktree=off`, excluding `<tool-catalog>` and outer `instructions.md` framing):

| Component | Source / Assembly Site | Bytes | Chars | Rough Tokens (~3.5-4 chars/tok) |
|---|---|---:|---:|---:|
| Baseline static manual (`whiteboard_enabled=off`, Codex) | `internal/mcp/testdata/harness-wording/codex-workflow-manual.golden` | 36,700 | 36,629 | 9,157 - 10,465 |
| Baseline static manual (`whiteboard_enabled=off`, Claude) | `internal/mcp/testdata/harness-wording/claude-workflow-manual.golden` | 37,285 | 37,214 | 9,304 - 10,633 |
| `## Workflow tools` + `### Command syntax` | `agents-plugin-wsflow/rsrc/lead-workflow-manual/command-syntax.md` via `command_syntax.go:38-54` | 1,244 | 1,240 | 310 - 354 |
| `### Whiteboard` mandate + `whiteboard.md` body | `whiteboard_text.go:30-45,137-174` + `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` | 12,939 | 12,925 | 3,231 - 3,693 |
| Discussion counter swap (`NoCounter` -> `StoreCounter`) | `whiteboard_text.go:20-26,124` | +126 | +126 | +32 - +36 |
| Total whiteboard + command-syntax tax in `r.static` (knobs off) | `whiteboard_text.go:90-130` | **14,313** | **14,295** | **3,574 - 4,084** |
| `# Interactive views` (full `ws-view.md`, `WhiteboardOnly` leads) | `internal/wsdoc/conventions/ws-view.md` via `runner_instructions.go:169-174` | 3,573 | 3,569 | 892 - 1,020 |
| `<ws:view>` 4-line summary (`!WhiteboardOnly` leads) | `runner_instructions.go:175-180` | 456 | 456 | 114 - 130 |
| `### Whiteboard XML Quick-Card` (hosted restore bundles) | `workflow_manual.go:139-147,217-219` | 696 | 696 | 174 - 199 |
| Ambient `### Whiteboard topics` (volatile `## Session State`) | `session_state_bounds.go:14-80` | 0 - 4,096 | <= 4,096 | 0 - 1,170 |

- **Static prompt share (before `<tool-catalog>`):**
  - Standard hosted lead (`!WhiteboardOnly`, `whiteboard_enabled=on`): `14,313 / 51,013` bytes = **28.06%** (`14,769 / 51,469` = **28.69%** with the 456 B `<ws:view>` summary).
  - `WhiteboardOnly` lead: `17,886 / 54,586` bytes = **32.77%** (~4,467–5,105 tokens). With default `mcp.code_mode="on"` adding `<tool-catalog>` (`tools_generated.go`: 134 cataloged tools, 10,940 chars raw Tier-2 briefs before role filtering), the effective share remains in the mid-20% range.
- **Runtime traffic & Hangul payload tax (31-minute active window on live lead `id:cardiacboundlessdiametergoldmine`):**
  - `whiteboard.update` accounted for **21 / 93** tool calls (**22.6%**), with a **15.8%** XML/state validation failure/retry rate and **2.4 KB** average payload per call.
  - Ring `whiteboard-effects`: **209.4 KB** (**21.4%** of ring bytes, **74.1%** Hangul characters).
  - Audit `tool_call` payloads: **31.5%** of bytes (**99.2%** Hangul characters).

## Codebase Authority, Plumbing, and Precedents

1. **Board access & store binding:**
   - `sessionToolAccess` (`internal/mcp/server_inventory.go:536-538`) delegates to `whiteboardToolAccess` (`:556-577`), restricting `whiteboard.update`/`query`/`explore`/`load` to `entry.isTopLevelLead()` (`:501-503,533-535`).
   - `WhiteboardStores` (`whiteboard_registry.go:22-40`, `whiteboard_store.go:21-40,160`) keys board directories by `wsmailbox.ReplyID(key)` and serializes writes via `whiteboardSlot.mu` and `BoardDB.UpdateWithBundles`.
2. **Existing scoped child-to-parent-board precedents:**
   - `subleadBoardFor` (`session_sublead.go:104-144`): immutable `sublead.json` marker outside `recordParts` resolves `boardKey` by walking `Parent` to the live top-level lead; `server_dispatch.go:252-259` rewrites `params.Arguments["session_key"] = sublead.boardKey`.
   - `boardExplorerFor` (`whiteboard_explorer.go:15-150`, `whiteboard_explore.go:96-103`): writes `board-explorer.json` (`{"board_key": <leadKey>}`) + `PlaybookBoardExplorerMarker` (`owned_turn.go:16`), granting read-only `whiteboard.query` + `whiteboard.read_referenced` against `boardKey`.
3. **Sync-first / async-fallback child execution precedent:**
   - `whiteboard.explore` (`whiteboard_explore.go:23-166`) spawns a child via `AgentSpawnPlaybook` with `OwnedTurn` (`owned_turn.go:21-97`), waiting inline for 30s via `Owned.Done()` and detaching to async completion mail on timeout.
4. **Silent/filtered child reporting and support conversations:**
   - `conv.settleTurn` -> `c.reportLast()` (`spawn.go:429,447-509`) already supports suppression via `c.owned.claim(last.Result)` (`ownedInline`/`ownedCancelled`, `owned_turn.go:91-97`) and `c.r.opts.suppressReportDelivery` (`runner.go:484`, `spawn.go:472-474`).
   - Persistent daemon-managed companions and support agents exist in `companion_brain_identity.go` / `companion_brain_prompt.go` (live deltas in `<ws-ambient>` to preserve prompt cache) and `tracker_support.go:10-81` / `wsagent/builtin.go:18-39`.
5. **User input routing and provenance traps:**
   - `POST /s/<reply-id>/message` (`inbox_routes.go:475-541`) writes `<wb:answers>`, `<wb:selection>`, `<wb:close-request>`, and text via `wsinbox/inbox.go:357-391`, `answers.go:50-90`, `user_message.go:56-79`.
   - `whiteboardOnlyAfter` (`whiteboard_only.go:63-68`, `runner_conv_input.go:756,1102-1114`) folds `WhiteboardFirst` into `rec.WhiteboardOnly`; finishing a turn without a board mutation arms `whiteboardOnlyAdvisory` (`whiteboard_only.go:27-29`).
   - `stampBoardInputs` (`whiteboard_inputs.go:23-105`) stamps drained `inbox_id`/`chip_ids` onto newly written board entries (currently skipped for `subleadBoard` at `whiteboard_tools.go:246-248`).

## Target Architecture Direction (Per-Session Opt-In Sidecar)

Per owner direction on `(2931)` (2026-12-14), the architecture under investigation is a **strictly per-session opt-in** dedicated whiteboard sidecar:

1. **Per-session opt-in activation:** Enabled per lead session in the same manner as whiteboard mode today. When opted in, the daemon switches the lead's system prompt, manages a dedicated child sidecar agent bound to that lead's board, and swaps the lead's exposed whiteboard MCP surface.
2. **Stripped lead surface:** Remove whiteboard authoring skills (`whiteboard.md`, `command-syntax.md`, `ws-view.md`, XML quick-card, raw `whiteboard.update`/`whiteboard.query`) from the lead. Expose only:
   - `whiteboard.execute` — thin MCP syntactic sugar over the dedicated sidecar subagent.
   - `whiteboard.explore` — retained on the lead for read-only broad board lookups when needed.
3. **Sync-first (60s) / async-fallback `whiteboard.execute` with mandatory ID mapping:**
   - `whiteboard.execute` waits synchronously up to **60 seconds** for the sidecar turn to finish.
   - If the sidecar exceeds 60 seconds, `whiteboard.execute` transitions cleanly into standard async subagent completion semantics (returning an in-flight handle and waking the lead on completion without polling).
   - **Mandatory ID-mapping contract:** The sidecar must always return an explicit deterministic mapping showing which whiteboard ID (`(nn)` item, `pN` panel, `eN` entry) each requested intent/item was mapped to, so the lead retains exact ID synchronization (for tickets/ODQs, citations, and follow-up turns) without guessing or extra round-trips.
4. **Sidecar internal delegation:**
   - The sidecar subagent itself keeps `whiteboard.explore` open and can delegate bounded sub-tasks (e.g., querying prior board panels/history or formatting complex views) to `small` subagents.

## Core Design Surfaces to Investigate Before Implementation

1. **Incoming user board inputs (`<wb:answers>`, `<wb:selection>`, `<wb:comment>`, `<wb:close-request>`):** How to deliver the semantic meaning of user board actions (what `(nn)` asked, what `entry="eN"` quoted) to a lead whose prompt has no whiteboard XML/query tools, without flooding the lead with raw board logs or breaking `stampBoardInputs` / `whiteboardOnlyAdvisory`.
2. **>60s async fallback interaction with `whiteboardOnlyAdvisory` / `stampBoardInputs`:** Per owner direction (2026-12-14), spilling past 60s requires **no** custom async queueing or idempotency machinery — it simply falls back to ordinary subagent mailbox reply delivery (matching existing `OwnedTurn` in `whiteboard_explore.go`). Only the interaction with `whiteboardOnlyAdvisory` suppression and `stampBoardInputs` provenance when the lead's turn closes while the sidecar is still running remains to be verified.
3. **Sidecar lifecycle & resilience:** Tier/model selection, prompt-cache retention across idle periods, survival across lead or sidecar compaction and daemon restart, and graceful error/quota escalation back to the lead.
4. **Exact `whiteboard.execute` schema & ODQ synchronization:** Designing the minimal English/structured input payload (including optional `floor` for ticket ODQ `<wb:floor>`) and mandatory structured return mapping (`ref -> id/panel/entry`) plus compatibility tier (T0–T3) assessment for any `Record` / MCP catalog additions.

## Outcome Ledger

### Verified Findings

- Static whiteboard + command-syntax instructions occupy **14,313 / 51,013 bytes (28.06%)** of Codex `r.static` on standard hosted leads (`14,769 / 51,469 = 28.69%` with `<ws:view>` summary) and **17,886 / 54,586 bytes (32.77%)** on `WhiteboardOnly` leads including full `ws-view.md` (`3,573 B`), before `<tool-catalog>` (`workflow_manual_render.go:42-230`, `whiteboard_text.go:20-234`, `runner_instructions.go:139-197`).
- Live 31-minute session audit (`id:cardiacboundlessdiametergoldmine`): `whiteboard.update` was **21 / 93** calls (**22.6%**), with a **15.8%** failure/retry rate and **2.4 KB** average call payload; ring `whiteboard-effects` was **209.4 KB** (**21.4%**, **74.1%** Hangul); audit `tool_call` payloads were **31.5%** of bytes (**99.2%** Hangul).
- Scoped child access to a parent lead's whiteboard already has direct immutable-marker precedents (`sublead.json` at `session_sublead.go:104-144`; `board-explorer.json` at `whiteboard_explorer.go:15-150`) and sync-first/async-fallback child turn execution (`OwnedTurn` 30s inline wait at `whiteboard_explore.go:23-166`, `owned_turn.go:21-97`).
- Two runtime coupling traps must be handled explicitly when board writes move off the lead: `whiteboardOnlyAdvisory` (`whiteboard_only.go:27-29`, `runner_conv_input.go:756`) and `stampBoardInputs` (`whiteboard_inputs.go:23-105`, `whiteboard_tools.go:246-248`).

### Confirmed Decisions

- **(2931) — Per-session opt-in dedicated whiteboard sidecar research direction (owner-confirmed 2026-12-14):**
  - Strictly **per-session opt-in** (same activation model as whiteboard mode today): opting in switches the lead prompt, binds a dedicated sidecar child agent, and adjusts the lead's exposed MCP tools.
  - Strip whiteboard authoring skills, Korean prose maintenance, query log noise, and XML/`<ws:view>` syntax out of the lead, leaving only `whiteboard.execute` (subagent sugar) and `whiteboard.explore` on the lead.
  - Expose `whiteboard.execute` with **up to 60 seconds synchronous wait**, falling back past 60s to ordinary subagent mailbox reply delivery with no extra custom async queueing machinery (matching existing `OwnedTurn`), and **requiring** the sidecar to return an explicit deterministic mapping from each passed item/intent to its assigned whiteboard ID (`(nn)` / panel / entry).
  - Grant the sidecar subagent access to `whiteboard.explore` and allow it to delegate bounded sub-tasks to `small` subagents.
  - Track as a `todo/` research ticket (`261214-research-whiteboard-sidecar-agent`) before actionable implementation ticketing.

### Proposals

- Use an immutable `board-sidecar.json` marker (`{"board_key": <leadKey>}`) validated against `entry.parent` and the live top-level lead (mirroring `board-explorer.json` and `sublead.json`) to grant scoped `whiteboard.update`/`query`/`read_referenced` + `whiteboard.explore` + `small` delegation authority.
- Extend `OwnedTurn` (`owned_turn.go`) with a 60s wait window and a structured JSON result envelope (`{mappings: [{ref, kind, id, topic}], warnings: [...]}`) for `whiteboard.execute`.
- Suppress `whiteboardOnlyAdvisory` when the lead invokes `whiteboard.execute` during a `WhiteboardOnly` turn and propagate `stampBoardInputs` provenance from the lead's drained inbox onto the sidecar's corresponding board write.

### Open Questions

1. **Incoming user board wakes:** How should `<wb:answers>`, `<wb:selection>`, `<wb:comment>`, and `<wb:close-request>` be resolved into concise semantic context for a lead that no longer holds raw whiteboard query/XML rules?
2. **`whiteboardOnlyAdvisory` & `stampBoardInputs` on detached >60s replies:** Confirm clean suppression of false `whiteboardOnlyAdvisory` and accurate `stampBoardInputs` attribution when a `whiteboard.execute` call detaches past 60s into standard subagent mailbox delivery.
3. **Sidecar lifecycle, tier, and failure recovery:** Which default role tier runs the sidecar, how is it restored across compaction and daemon restarts, and what happens if the sidecar fails or hits quota mid-session?
4. **Exact `whiteboard.execute` contract & ODQ floor:** Should `whiteboard.execute` take typed JSON operations, a structured English brief + keyed `items[]` array, or both, and how does `<wb:floor>` pass through for ticket ODQ synchronization?
5. **Compatibility tier (T0–T3):** Exact cross-version impact of the new per-session opt-in flag (`Record`), new `whiteboard.execute` MCP tool, and lead prompt/catalog toggle under `ai-docs/manuals/release-compatibility.md`.

### Rejected Alternatives

- **Option C hybrid as the primary target (keeping a thin JSON `log`/`state`/`add`/`answer` control plane directly on the lead):** Rejected by owner in favor of stripping all whiteboard authoring skills/tools from the lead except `whiteboard.execute` and `whiteboard.explore` under strict per-session opt-in.
- **Fire-and-forget silent sidecar without synchronous ID return:** Rejected because the lead needs deterministic `(nn)` ID mapping back for tickets, ODQs, and citations; replaced by sync-first (60s) `whiteboard.execute` with mandatory mapping return.
- **Global always-on sidecar for all leads:** Rejected in favor of strict per-session opt-in.
- **Custom async queue / idempotency engine for >60s `whiteboard.execute` spills:** Rejected by owner (2026-12-14) as unnecessary complexity; ordinary subagent mailbox reply semantics suffice past 60s.


## Resolution (2026-12-25)

Owner (7564)=a: direction (2931) shipped via 261216-feat-whiteboard-sidecar-agent and follow-on tickets; closing research ticket.
