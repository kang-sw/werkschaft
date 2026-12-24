---
title: "공통 wsagent 상위 블랙보드(Blackboard) · 다계층(L1~L4) 암묵지 메모리 아키텍처 리서치 (Werk 특화 철회)"
related:
  261204-feat-werk-compactor-ephemeral-pool-and-memory-hooks: Phase 1 base wiring (done; SummarizeCompaction wired in wsagent, TransformInput/AfterTurn unwired in production)
  261122-feat-ws-builtin-agent-harness: origin of internal/werk append-only JSONL store and loop
  261216-feat-user-message-ephemeral-pre-router: existing user-message-router extended by (11)=a (done)
  261218-feat-pre-router-session-controls-mode: pre-router per-session mode (done)
  261222-bug-whiteboard-first-pre-router-explore-admission: board / explore admission split reused for Blackboard admission (done)
  260909-research-ws-refoundation-evidence-audit: Binding Anchor truth criterion for non-derivable tacit knowledge
  261108-feat-ws-tracker-wiki-git-branch: Git-ref precedent (human wiki, not agent memory)
  261219-feat-whiteboard-sidecar-curator-and-board-index: persistent hosted-child curator precedent
  261203-research-ws-code-review-graph-go-port-and-roi: orthogonal Plane 1 semantic code-navigation research (kept separate from Blackboard tacit knowledge)
  261214-epic-pi-sdk-multiplexer-bundle-and-pirpc-replacement: separated general coding onto Pi SDK while leaving Werk as a standalone track (now frozen under (6146)=a)
---

# Common wsagent upper-layer Blackboard and multi-tier (L1~L4) tacit-knowledge memory architecture research (Werk-specific track withdrawn)

## Prior Decisions

- 757ca9cc6 (2026-11-28, commit): "Keyed by (provider, account_key, model) with turn-pinned OpenAI ClientID attribution (1809) and 30s debounce + shutdown flush (1812)" — bearing: constrains
- c9c26e506 (2026-11-25, commit): "Enforce per-turn search budget in werk using pre-request reservation with post-response settlement to reported usage" — bearing: constrains
- df4f9d9a7 (2026-11-25, commit): "Persist Response.UsageMissing (optional T0 JSON field usage_missing,omitempty) in durable turn journals" — bearing: constrains
- 3e9e7eabd (2026-11-24, commit): "File evidence adds one ordered log append and a flush per admitted mutation. Replay loads the evidence separately from model input." — bearing: constrains
- e81c6398a (2026-11-24, commit): "Decisions 14, 19 and 24 require an intact raw log, a quiescent input replacement and a replayable compaction cut." — bearing: constrains
- 2a014c4fb (2026-11-23, commit): "Persist completed response output, usage and ID in one JSONL row." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | single-file | Research deliverable is this ticket; implementation deferred to derived tickets. |
| scope.surface | internal | Research concerns internal/wsagent router and spawn seams, daemon stores, and hidden Git refs. |
| scope.new_public_symbol | no | Research authorizes no implementation. |
| scope.new_type_contract | no | Candidate contracts remain proposals. |
| scope.test_surface | none | Experiment plan only; no test edits specified. |
| complexity.reuse_points | confirmed | Read werk/store.go, wsconvidx/store.go, wsmeta/store.go and wscompact framing under agents-plugin-tool/internal/. |
| complexity.side_effect_risk | low | Research findings do not change runtime behavior. |
| risk.correctness | moderate | Recall must respect truncation, checkpoint cuts and cache accounting. |
| risk.fit | moderate | Card schema, budgets, tier cost, MVP cutline and compatibility tier remain open after (02)/(04)/(05)/(11)/(12)/(13). |
| risk.test | moderate | Replay A/B and Windows V3 measurements have no results yet. |
| risk.security_or_contract | moderate | Cross-session provenance and scope need policy and compatibility decisions. |

## Background

`werk` is Werkschaft's in-process, daemon-owned agent harness (`agents-plugin-tool/internal/werk/`, `agents-plugin-tool/internal/wsagent/werk_loop.go`). Unlike external CLI harnesses (`claude`, `codex`, `agy`), Werkschaft controls every layer of `werk`'s prompt construction, transcript persistence, tool execution, and compaction lifecycle inside the daemon process; daemon tools use an HTTP MCP client (`agents-plugin-tool/internal/wsagent/werk_loop.go#L270-L277`).

Today, however, `werk` sends its entire growing `a.transcript` slice verbatim on every model request (`agents-plugin-tool/internal/werk/agent.go:892-896`) until a full compaction checkpoint replaces the active context (`agents-plugin-tool/internal/werk/compaction.go:96-108`). On long, complex engineering tasks powered by expensive frontier API models, raw tool outputs (file reads, test logs, grep results) accumulate rapidly, driving up input token bills and forcing abrupt full compactions that discard fine-grained working details.

This research ticket defines the architectural design space, storage reuse/gaps, core failure modes, experiment plan, and open policy decisions for a **cost-efficient 3-tier memory architecture (L0 / L1 / L2)** in `werk`, building directly on the Phase 1 hooks (`SummarizeCompaction`, `TransformInput`, `AfterTurn`) defined in `261204-feat-werk-compactor-ephemeral-pool-and-memory-hooks` (pending implementation).

### Confirmed Owner Directives

- **(6146)=a (2026-12-19, supersedes `(2216)=a`):** Withdraw the `werk`-specialized harness track and L0 in-place `TransformInput` projection. Pivot this research to a **harness-agnostic L1/L2 multi-tier memory layer built above the common `internal/wsagent/` interface** (including compaction-threshold and rotation-cost evaluation), and **freeze `internal/werk/` as-is** (keep as pure-Go zero-dependency built-in/fallback harness without deletion or new feature investment).
- **(6146) Owner research sketch direction (2026-12-19):** Explore **"context-driven implicit memory injection"** — a lightweight agent searches memory dynamically per context and injects only the relevant memories via `ambient`, without depending on explicit lead recall tool calls (sketch-level hypothesis to investigate alongside L1/L2 architecture).
- **(2217)=a:** Adaptive trigger + async lightweight summary direction (avoid per-turn prefix-cache thrashing).
- **(2218)=a:** Split deep memory architecture research/design from Phase 1 `EphemeralPool` base wiring (Phase 1 shipped in `.done/261204-feat-werk-compactor-ephemeral-pool-and-memory-hooks`).
- **(2219)=b + owner note:** Expand research/design scope beyond short-term memory sprint to cover **cost-efficient multi-tier memory including Long-Term Memory (LTM)** for handling complex tasks with expensive API models.
- **(2221)=a:** Create both Ticket 1 (Phase 1 base wiring, now `.done/`) and Ticket 2 (this `todo/` deep multi-tier memory research/design ticket).
- **(02)=a / (04)=a / (05)=a / (11)=a / (12)=a / (13)=a (2026-12-22 ~ 2026-12-24):** see the 2026-12-22 ~ 2026-12-24 Blackboard Architecture section and Confirmed Decisions in the Outcome Ledger.
- *(Superseded)* **(2216)=a:** Werk-native differentiation first (do not alter external harnesses) — withdrawn on 2026-12-19 by `(6146)=a` in favor of building L1/L2 memory above the common `wsagent` harness interface.

## 2026-12-19 Pivot: Memory Layer Above the Common Harness Interface

A 2026-12-19 codebase audit confirmed that the Phase 1 `TransformInput`/`AfterTurn` hooks on `internal/werk` (`agents-plugin-tool/internal/werk/agent.go:132-144`) were never wired in production (`agents-plugin-tool/internal/wsagent/werk_loop.go:258-272`), whereas nearly all L1/L2 building blocks already live in the common harness-agnostic `internal/wsagent/` layer:

- **Harness-neutral compaction thresholds:** `wsconfig/compaction.go:33-45` and `wsagent/compaction.go:886-918` govern all harnesses (`claude`, `codex`, `agy`, `pi-rpc`, `werk`) via one shared policy table.
- **Daemon-wide async summarization pool:** `EphemeralPool` (`cmd/ws-mcp/dashboard.go:312-322`, `wsagent/ephemeral_pool.go:25-32`) runs off-loop and can be triggered on runner turn-end events (`wsagent/backend.go:244`).
- **Common text-level injection & recall:** `wsagent/ambient.go:84-131` (per-turn ambient block), `wsagent/compaction.go:2265-2299` (`compactInput` / `RestoreBundle` handoff), and harness-neutral MCP recall (`mcp/transcript_tools.go:19-27`, `wsnote`, `agenda`, `wiki`).

### Scope Boundary After Pivot

- **In scope (above the common `wsagent` interface):**
  1. Lowering / tuning compaction thresholds across harnesses and measuring the cost trade-off between `ws-managed` rotation (full control + `RestoreBundle` injection, but holder retire + respawn + cold prompt cache per cut; throttled at 3 rotations/turn in `compaction_hardcap.go:80-87`) vs native `/compact` (cheap in-process, but uncustomizable summary/hint dropped at `compaction.go:571-574`).
  2. External L1/L2 memory distillation and provenance-tracked storage (via `EphemeralPool`) shared across all harnesses.
  3. **Context-driven implicit memory injection (Owner sketch, 2026-12-19):** Rather than relying on the lead/main agent to remember to invoke explicit recall tools, investigate a lightweight background/sidecar agent that inspects current conversation context on the fly, retrieves only high-relevance memory slices, and injects them through the existing `ambient` channel (`ambient.go:84-131`) — while measuring token/latency/cache-stability trade-offs (especially prefix-cache impact vs trailing ambient placement).
- **Out of scope (withdrawn by `(6146)=a`):**
  - L0 in-place message-array projection (`werk.Config.TransformInput`) and harness-internal middle-turn tool-output stubbing (not expressible on `wsagent.Process` in `backend.go:241-260`; `pi-rpc` is also an external pinned subprocess in `pirpc.go:212-213`).
  - Further feature investment in `internal/werk/` (~9,268 LOC across core + adapter; frozen as-is for zero-dependency pure-Go built-in/fallback usage).

*(Note: The sections below — Mission, L0/L1/L2 diagram, and Werk-specific storage notes — preserve the original 2026-12-04 research baseline for reference; L0 and Werk-only assumptions are superseded by this pivot and the updated `## Outcome Ledger` below.)*

## 2026-12-22 ~ 2026-12-24 Blackboard Architecture (whiteboard topic `bg-memory-agent`)

On 2026-12-22 ~ 2026-12-24 the Owner settled six decisions `(02)=a`, `(04)=a`, `(05)=a`, `(11)=a`, `(12)=a`, `(13)=a` (recorded in the Outcome Ledger under Confirmed Decisions). They absorb the background memory agent, hierarchical Git-ref shared storage, and idle dreaming into this single harness-agnostic `wsagent` upper-layer memory architecture research (`(02)=a`). The pivot `(6146)=a` (harness-agnostic upper layer + implicit `<ws-ambient>` injection) remains the foundation; the sections below refine it. Everything here is research output: no implementation is authorized by this ticket.

### Four-Plane Division and the Identity of the Blackboard (`(11)=a`)

The term **Blackboard** names only non-derivable tacit knowledge. It must pass the Binding Anchor `260909-research-ws-refoundation-evidence-audit` truth criterion (a layer survives only if reconstructing its value on demand costs more than maintaining it), so it never duplicates what can be re-derived from code.

```text
1. Code / Git / tests         (Derivable Truth)      -> code.* / explore semantic navigation; NEVER copied into the Blackboard
2. AGENTS.md / Manuals         (Explicit Codified Rules) -> formal PR/review-gated procedure and invariants
3. Whiteboard                  (Frontstage Log)       -> human <-> lead discussion log, visual panels, (nn) decisions with verbatim answers
4. Blackboard                  (Backstage Tacit Pinboard) -> curator <-> agents; cards are pinned / unpinned in real time
```

Blackboard card categories (panel `p7`): purpose / North Star, owner development preferences, verbal or chat-level tacit rules outside the manuals, long-term goals of the current session/track, verified anti-patterns.

Card fields (panel `p7`, `Blackboard card schema` node): `category` (purpose / preference / tacit-rule / long-term-goal / anti-pattern), `scope` (session / branch / project / machine), `target_playbooks`, `strictness` (`must` / `prefer`), and provenance (session, date, verbatim source quote). Guardrail 2 additionally requires a validity range (TTL / branch-bound) so that a throwaway instruction ("for now do not touch X") cannot become a Ghost Directive. The exact JSON schema is NOT settled (see Open Questions).

### Router Extension (`(11)=a`)

The existing single-entry `user-message-router` (`261216-feat-user-message-ephemeral-pre-router`, `261218-feat-pre-router-session-controls-mode`, `261222-bug-whiteboard-first-pre-router-explore-admission`, all done) is **extended**, not duplicated:

- Keep existing `explore` routing and the 0ms bypass for `!e.User` entries (`system` / `event` / `cron` / `steer`), so peer mail, child reports and timed nudges never reach the curator.
- Add Blackboard pin / unpin routing.
- Gap found in the live code: voice input (`voice`) and structured board input (`wb:comment`) are bypassed by the explore-only path. The Blackboard admission path must be **separated** from that explore-only bypass so that `voice` and substantial `wb:comment` inputs ARE included in Blackboard routing (tacit rules most often surface in voice discussion and board comments).
- Flow (panel `p7`): user input (text / voice / board comment) -> extended router; continuation of context -> keep the currently pinned cards; topic / intent change -> Blackboard curator (Medium tier, 15-20s fail-open timeout) pins relevant and unpins irrelevant cards in the hot store -> only the selected pinned cards are injected through the `<ws-ambient>` tail suffix (preserving the prompt cache because ambient is appended last). After the lead turn an asynchronous tacit-knowledge extractor (Medium) updates cards (new instruction, preference, long-term goal, anti-pattern). Idle dreaming resolves contradictions, expires stale cards, and promotes to cold Git refs.

### Authority Hierarchy (`(12)=a`)

```text
Confirmed Tickets / Explicit Manuals (AGENTS.md, manuals)  >  Blackboard `must` directives  >  Blackboard `prefer` preferences
```

On conflict a worker must NOT silently override an explicit rule and must flag the contradiction to the lead (never silent). The Binding Anchor stop conditions (worker stops only on the closed list of the worker-interpreter epic `260909-epic-ws-worker-interpreter-refoundation`) mean the background agent must batch decisions rather than stop or report per turn.

### One-Shot Curated Worker Injection (`(12)=a`)

Blackboard cards tailored to the task are injected **once at spawn time** (never re-queried per worker turn) through the existing `SpawnSpec.PlaybookStem` + `WorkerNotes` composition seam in `runner_process.go`. Curated allowlist: `ticket-handler`, `ticket-worker*`, `delegate-implementer`, `review-handler`. Excluded: `explore`, `ops-runner`, and small helpers (prevents call / token blow-up). After the worker completes, an asynchronous feedback pass extracts verified anti-patterns only.

### Separated Ownership with `agenda` / `note` (`(04)=a`)

The background Blackboard agent owns dedicated auto-memory, working-summary and pinned-card slots. The lead's explicit `agenda` and `note` tools remain intact and conflict-free alongside it. Reduction or absorption of `note` (`expose_to_workers`, today's manual and static precursor of the Blackboard) is deferred until the Blackboard is proven in production; sunset criteria are open.

### Hot / Cold Storage (`(05)=a`) and 4-Layer Topology (`(13)=a`, supersedes `(10)`)

Hot path: real-time turn capture and FTS search on local `memory.sqlite` (WAL + FTS5; 1 WAL append per turn, Windows V3 safe, no per-turn Git writes; `performance.md` Storage Type 4 held SQLite, Rules 2 and 4). Cold path: distilled long-term project / branch memory is promoted into hidden Git refs (`refs/ws-blackboard*`) so working trees and PR diffs are never polluted.

```text
Layer 1  Session / Hot            local memory.sqlite (WAL+FTS5), NO Git writes
                                  auto-agenda, currently pinned card set, live L1 working snapshot, temporary hypotheses
                                  sync: session-internal; distilled upward at session end / milestone / dreaming
Layer 2  Personal / Branch / Local Git Ref
                                  .git common-dir local-only ref  refs/ws-blackboard-local/v1/...  + SQLite read cache
                                  personal user directives & preferences in this repo, active branch / ticket context
                                  shared automatically by ALL pooled worktrees of the same clone; NEVER pushed to origin
Layer 3  Project Coding Directives / Remote Git Ref
                                  hidden remote ref  refs/ws-blackboard/v1/project  + local cache / pending refs (internal/wsindex pattern)
                                  --force-with-lease CAS, 5 retries, packed-refs.lock retry, offline `pending` queue
                                  project coding directives, North Star intent, shared anti-patterns
Layer 4  Machine Global           ~/.ws/ SQLite / interop with existing `machine` notes
                                  OS / environment specifics (AhnLab V3, Playwright paths, ...); never written to any Git repo
```

**2-stage confidence gate (panel `p8`).** Only an **explicit user directive with a verbatim source quote and high confidence** triggers an immediate Layer 3 remote CAS push. Implicit patterns and inferences accumulate as Layer 2 local `candidate` cards and are promoted to Layer 3 only after repeated confirmation or Idle Dreaming verification. Rationale: a Medium background agent mistaking the lead's hypothetical talk for a project rule would otherwise broadcast the wrong rule to every machine and the next `ticket-worker` at once.

**`wsindex`-style opt-in repo init.** Remote push activates only when the remote ref already exists or the user explicitly initialized the repo (mirroring `ws/tickets.index_init`); uninitialized downstream / corporate repos fall back transparently to the Layer 2 local ref, so they never conflict with customer remote-branch policy.

**Lossless `card_id` 3-way merge (panel `p8`).**

```text
W[project-directive card changed] -> G{explicit user directive?}
  no  -> Layer 2 local `candidate` -> (repeated confirmation | Idle Dreaming verification) -> SYNC
  yes -> SYNC: Layer 3 remote CAS push
SYNC -> git commit-tree + force-with-lease
  success            -> local cache ref + SQLite updated
  offline / remote not initialized -> `pending` ref queued, kept locally
  CAS race (remote advanced) -> fetch, then card_id-level 3-way merge
      distinct card_id            -> conflict-free union merge -> retry push
      same card_id edited twice   -> both versions kept as `conflict_pair` -> retry push
      conflict_pair -> next Idle Dreaming (LLM synthesis proposal) or dashboard 1-click owner resolution
```

Cards are stored one file each as `cards/<card_id>.json` inside the ref tree (never one markdown blob), so two clones (home Mac, office PC) editing different cards merge with zero conflicts, and the same `card_id` is never silently overwritten. Semantically contradictory but distinct cards are detected by Idle Dreaming, which tidies or asks.

### Mapping of Prior Open Questions `(2236)` ~ `(2239)`

| prior question | status after 2026-12-24 |
|---|---|
| `(2236)` L2 persistence backend / tier | Substantially settled by `(05)=a` and `(13)=a`: held `memory.sqlite` (WAL+FTS5) for hot Layer 1, hidden Git refs for cold Layers 2 and 3, `~/.ws/` for Layer 4. Remaining: T0-T3 compatibility tier classification and Performance Rule 6 compliance of the curator process placement. |
| `(2237)` recall invocation model | Direction settled by `(11)=a` and `(12)=a`: implicit pinned-card injection via `<ws-ambient>` for the lead plus one-shot spawn injection for curated workers. Whether an explicit on-demand recall tool remains as a hybrid fallback is NOT decided. |
| `(2238)` default scope / sharing boundary | Replaced by the 4-layer topology of `(13)=a` (session / personal-branch local ref / project remote ref / machine). The earlier option of promotion into the Git-tracked `ai-docs/ws-notes/` repo layer is not part of the confirmed design. |
| `(2239)` optimization objective / telemetry | Still open: cost and latency benchmarks of curator / extractor / dreaming tiers, injection-relevance telemetry, dashboard visibility. |
| `(2235)` werk offset index | Remains withdrawn by `(6146)=a`. |

## Mission & Economic Model

### Mission

Make `werk` the standout harness for complex, multi-turn engineering tasks on expensive frontier API models by reserving frontier input and output tokens strictly for high-leverage reasoning, planning, and editing — while offloading summarization, indexing, episodic/semantic distillation, and targeted recall to cheap or local models (`EphemeralPool` / configured local `werk` bundles).

### Net Cost Model

Token count reduction alone is a misleading metric on modern frontier APIs with prompt caching (where providers apply substantial cache-read discounts alongside cache-write surcharges). A memory controller is cost-positive only when:

```text
Net Delta USD =
    (Frontier Uncached + CacheWrite + CacheRead + Output)_memory
  + OffloadCost(EphemeralPool / local)
  + RecallOverhead(extra frontier turns + recall payload tokens)
  - (Frontier Uncached + CacheWrite + CacheRead + Output)_baseline
```

Target properties:

1. **Prefix stability over per-turn trimming:** Rewriting the prompt prefix on every turn converts cheap `CachedTokens` into full-price uncached or `CacheWriteTokens` and can *increase* USD spend even while shrinking raw token count.
2. **Zero-cost local offload when available:** Routing L1/L2 distillation through `EphemeralPool` / local `werk` bundles drives `OffloadCost` near `$0` while keeping latency off the interactive path via `AfterTurn` / `AfterToolBatch`.
3. **Lossless grounding:** Frontier models never have to guess or re-run expensive commands to recover an earlier tool result when a deterministic, bounded recall path back to raw `werk/<session>.jsonl` exists.

## Three-Tier Memory Hierarchy (L0 / L1 / L2)

```text
                    +-------------------------------------------+
                    | L0 Working Set (Live Prompt Projection)   |
                    |  Hook: werk.Config.TransformInput         |
                    |  [Stable Prefix] + [Frozen L1 Bands]      |
                    |  + [Pinned L2 Facts] + [Live Recent Tail] |
                    +---------------------+---------------------+
                                          ^ (read-only projection;
                                          |  never mutates a.transcript)
          +-------------------------------+-------------------------------+
          |                                                               |
+---------+-----------------------------+   +-----------------------------+---------+
| L1 Short-Term Memory (STM) Sprint     |   | L2 Long-Term Memory (LTM)             |
|  Trigger: AfterTurn / AfterToolBatch  |   |  Trigger: AfterTurn / Compaction /    |
|  Worker:  Async EphemeralPool         |   |           Session Close               |
|  Bands:   Adaptive token/turn bands   |   |  Kinds:   Episodic, Semantic,         |
|  Recall:  Lossless raw JSONL lookup   |   |           Procedural (with provenance)|
|           by call_id / byte offset    |   |  Scope:   Session / Worktree /        |
+-------------------+-------------------+   |           Clone / Repo (TBD: 2238)    |
                    |                       +-----------------------------+---------+
                    v                                                     ^
        [werk/<session>.jsonl]  <------- provenance links ----------------+
        (append-only Type 1 log)
```

### L0: Working Set (Live Non-Destructive Projection)

- **Mechanism:** Plugs into `werk.Config.TransformInput` (defined in `261204-feat-werk-compactor-ephemeral-pool-and-memory-hooks`, pending implementation). Projects `a.transcript` into a compact, prefix-cache-friendly `[]json.RawMessage` right before `Endpoint.Respond` without mutating `a.transcript` or `werk/store.go`.
- **Prefix-stable layout:**
  1. **Static prefix:** System instructions + tool definitions + pinned session invariants (cache-locked).
  2. **Frozen L1 sprint bands:** Completed, immutable distilled band summaries appended monotonically as older raw turns cross a band threshold (so the prefix grows only at coarse band boundaries, preserving cache hits across intervening turns).
  3. **Pinned L2 working slice:** Session-start / band-boundary injected high-relevance LTM entries (placed *above* or *at* band boundaries rather than churned mid-band).
  4. **Live working tail:** Raw recent turns and open tool call/output pairs kept verbatim for exact reasoning and `pendingCalls` integrity.
- **Safety invariant:** Append-only `werk/<session>.jsonl`, `pendingCalls`/`repairPending` (`agents-plugin-tool/internal/werk/agent.go:347-389`), and `recoverToolCalls` (`agents-plugin-tool/internal/werk/durable_turn.go:240-287`) always operate on canonical `a.transcript` and `Store`, never on the L0 projection.

### L1: Short-Term Memory (STM) Sprint & Lossless Raw Recall

- **Adaptive sprint trigger (`(2217)=a`):** Rather than summarizing on every turn, trigger an asynchronous distillation job via `AfterTurn` (and optionally `AfterToolBatch` on heavy tool-burst turns) only when the unbanded raw tail crosses an adaptive threshold (e.g., token/byte band size or tool-output ratio, scaled to model context window and provider cache-write amortization break-even).
- **Async `EphemeralPool` distillation:** Distill the completed band into a structured summary block (key findings, files touched, command outcomes, decisions, and `call_id` pointers to elided large tool outputs). Because distillation runs asynchronously after `a.log.Flush()`, it adds zero latency to turn completion; the distilled band is adopted cleanly at the next band boundary by `TransformInput`.
- **Lossless on-demand recall:** Elided model-visible tool outputs, truncated before persistence (`agents-plugin-tool/internal/werk/agent.go#L1167-L1170`), (up to `werk.ToolOutputBytes` = 48 KiB each, `agents-plugin-tool/internal/werk/agent.go:128`) remain intact inside `werk/<session>.jsonl`. A lightweight `call_id` / turn -> `(byte_offset, byte_len)` sidecar index enables O(1) random-access `ReadAt` recall of exact raw tool outputs without sequentially rescanning the JSONL file and without relying on `wslive` / `wsconvidx` (which drop raw tool payloads and cap entries at 64 KiB).

### L2: Long-Term Memory (LTM)

- **Three memory classes:**
  - **Episodic:** What was tried and observed across turns and prior sessions (e.g., "root cause of race in X", "why approach Y failed on Windows V3").
  - **Semantic:** Stable project/worktree invariants and architectural facts distilled from verified code reads, tests, and tickets.
  - **Procedural:** Reusable build/test recipes, environment quirks, and operator preferences observed across sessions.
- **Distillation cadence:** Extracted asynchronously at low-frequency boundaries (turn-end of significant milestones, compaction checkpoints, or session close) via `EphemeralPool`, deduplicated against existing L2 records, and tagged with mandatory provenance pointers (session ID, JSONL byte offset / `call_id`, Git commit SHA / touched paths, or ticket stem).
- **Retrieval & injection:** Surfaced either via bounded pre-retrieval at session start / band boundaries or via an explicit recall tool (policy choice tracked in `(2237)`), respecting scope boundaries (`(2238)`).

## Existing Storage Inventory, Reuse & Gaps

Verified against current `develop` packages and `ai-docs/manuals/performance.md` storage classifications:

| Package / Store | Storage Type (`performance.md`) | What It Provides Today | Reusable Primitives | Gaps for L0 / L1 / L2 |
|---|---|---|---|---|
| `agents-plugin-tool/internal/werk/store.go` (`werk/<session>.jsonl`) | Type 1: Append-only log (`storeVersion = 1`, held `*os.File` + `flock`) | Canonical log of model-visible outputs (truncated before append: `agents-plugin-tool/internal/werk/agent.go#L1167-L1170`) and every `item`, `response`, `turn_start`, `turn_steer`, `turn_end`, `checkpoint`, `file_intent`, `exec_job`. | Authoritative source of retained model-visible output (`agents-plugin-tool/internal/werk/agent.go#L1167-L1170`) for L1 recall & L2 provenance; held file handle (`s.f`) already open. | Sequential full-file replay only (`readSegment`, `store.go:187-305`). No random-access `(call_id / turn) -> byte offset` index; `Rotate` (`store.go:367-410`) replaces file contents if ever invoked. |
| `agents-plugin-tool/internal/wsconvidx/` (`conv-index.sqlite`) | Type 4: Held SQLite WAL + FTS5 (`locking_mode=EXCLUSIVE`, `SchemaVersion = 1`) | Full-text FTS5 search across sessions' `wslive` ring records with idle/close WAL checkpointing (`store.go:29-51`). | Proven held SQLite + FTS5 + WAL checkpointing discipline (`wssqlite`, `CheckpointIdle`, `JournalSizeLimit`). | Mirrors `wslive` ring only (bounded by `wslive.RingHistoryCap`); clips every entry to `MaxEntryBytes = 64 KiB` (`store.go:47,776`); `DisplayText` for `wslive.RingTools` (`store.go:859-870`) stores only call-count tallies, omitting raw tool args/outputs; `conv.*` MCP tools are gated off for workers (`agents-plugin-tool/internal/mcp/conv_tools.go:79-100`). |
| `agents-plugin-tool/internal/wsmeta/` (`metadata.sqlite`) | Type 2/4: Held SQLite WAL (`locking_mode=EXCLUSIVE`, `SchemaVersion = 1`) | Daemon metadata, agent records, memos, usage deltas (`store.go:37-56`). | Proven T0 additive table pattern and held-handle WAL checkpoint lifecycle. | No FTS5 virtual tables today; coupling high-churn memory indexes/vectors into core daemon metadata risks lock contention and checkpoint bloat on unrelated interactive metadata writes. |
| `agents-plugin-tool/internal/wsnote/` (`notes.json` & `ai-docs/ws-notes/`) | Type 5: Plain files (4 layers: `machine`, `worktree`, `clone` JSON RMW under `flock`; `repo` per-key Markdown) | Human/agent-curated durable notes with 4-layer scoping and prompt injection (`inject.go`). | Layer scoping semantics (`machine`/`worktree`/`clone`/`repo`) and curated human-visible note injection model. | Whole-file JSON lock + rewrite + rename per write (`agents-plugin-tool/internal/wsnote/store.go#L148-L165`); explicitly unsuitable for per-turn or frequent L1/L2 writes on Windows V3 (`performance.md` Rules 2 & 4). |
| `agents-plugin-tool/internal/wscompact/` | Stateless library | `BuildCheckpoint`, `BuildDialog`, `Scrub`, `BoundedText`, `EscapeFramingCloseTags`, `MailProjection`, `ParseLeadSummary` (`checkpoint.go`, `dialog.go`, `summary.go`, `projection.go`; `agents-plugin-tool/internal/wscompact/dialog.go#L61-L61`, `agents-plugin-tool/internal/wscompact/dialog.go#L221-L221`). | Directly reusable framing, secret scrubbing, XML-escape, and mail-projection primitives for L0/L1/L2 prompts and distilled blocks. | Stateless formatter only; no storage, indexing, or cache-telemetry logic. |

## Four Core Pitfalls & Experiment / Validation Plan

### Pitfall 1: Prefix-Cache Destruction vs Token Savings

- **Risk:** Naive sliding-window pruning or per-turn summary updates mutate the beginning of `Request.Input` on every model turn, invalidating the changed prefix and all following tokens while only unchanged earlier prefixes can hit cache. On frontier APIs where cached input is 4–10x cheaper than uncached/cache-write input, a 40% token reduction with a cache-hit drop from 85% to 10% can *raise* total turn cost.
- **Design mitigation:** Use **prefix-stable banded compaction** — keep the active tail append-only until it reaches a band threshold `B` (derived from cache-write amortization), freeze a single immutable L1 band block once, and append subsequent turns after it. Only evict/fold at coarse band boundaries, never mid-band.
- **Measurement:** Record `InputTokens`, `CachedTokens`, `CacheWriteTokens`, `OutputTokens`, `CostUSD` (already emitted on `werk.LineUsage`, `agents-plugin-tool/internal/werk/agent.go:821-825`) alongside offload tokens/cost per turn. Compute cache-hit ratio `CachedTokens / max(InputTokens, 1)` and net USD delta vs unmodified baseline on identical replay transcripts.

### Pitfall 2: Recall Round-Trip Latency & Tool-Call Inflation

- **Risk:** Over-aggressive elision forces the frontier model to emit extra recall tool calls to recover line numbers, stack traces, or exact compiler output. Each recall round-trip costs one full frontier prompt pass plus wall-clock latency, quickly erasing savings.
- **Design mitigation:** Compare three recall patterns empirically:
  1. **Selective elision heuristics:** Keep recent turns and high-signal small/error outputs verbatim; elide only large (>N KiB) older read-only tool outputs first, leaving a compact stub containing `(call_id, tool_name, path/summary, byte_size)`.
  2. **Explicit on-demand recall tool:** Frontier model requests exact slices (`call_id`, byte/line range, or grep filter) only when needed.
  3. **Proactive lightweight pre-fetch:** Cheap/local model or FTS5/BM25 matcher predicts relevant L1/L2 entries at `AfterTurn` / pre-request and injects bounded excerpts at band boundaries.
- **Measurement:** Track extra frontier turns per task, recall hit/miss ratio (recalled items actually cited in subsequent edits/answers), and end-to-end task completion latency.

### Pitfall 3: Windows Corporate AV (AhnLab V3) File-Touch Budget

- **Risk:** Per `ai-docs/manuals/performance.md`, every file open/stat/lock/rename syscall on a Windows corporate PC running V3 incurs 10–100x scanner overhead. Per-turn JSON rewrites, per-entry files, or unheld index opens will stall the daemon and workers.
- **Design mitigation:**
  - Keep active L1 `call_id -> offset` maps in RAM (built incrementally as `werk.Store` appends lines; reconstructed once on startup or persisted via a single held append-only sidecar / WAL SQLite handle).
  - Never perform file I/O inside `TransformInput` (interactive request path, `performance.md` Rule 5).
  - Persist L2 updates as batched SQLite WAL commits on a single held handle with idle checkpointing (`performance.md` Rules 2 & 4, mirroring `wsconvidx`/`wsmeta`), never via `wsnote` JSON RMW.
- **Measurement:** Before/after per-turn and per-recall file-operation counts and latency on a Windows V3 baseline (`performance.md` `## Measuring`).

### Pitfall 4: LTM Pollution, Staleness & Provenance

- **Risk:** Autonomous LTM distillation can hallucinate invariants, persist obsolete workarounds after code refactors, or promote failed hypotheses as facts — poisoning future sessions and wasting frontier reasoning turns debugging false premises.
- **Design mitigation:**
  - **Mandatory provenance:** Every L2 record links to concrete source evidence (`session_id` + JSONL offset / `call_id`, Git commit SHA + touched file paths, or ticket stem). Records without verifiable provenance cannot enter the high-confidence tier.
  - **Staleness & invalidation:** Track referenced file paths / Git HEAD at write time; demote or revalidate L2 entries when referenced paths change across commits, or apply explicit time/access decay and supersession links.
  - **Class separation:** Store failed paths (`type: anti-pattern / dead-end`) distinctly from verified invariants (`type: fact / decision`) so the model never confuses what failed with what is true.
  - **Failure isolation:** Keep L2 retrieval opt-in/bounded and auditable (inspectable and deletable by the user), with fail-open fallback to raw context when the memory store is unavailable.

### Validation & Experiment Plan

1. **Stage 0 — Telemetry & Replay Harness (Offline, Zero Risk):** Replay captured multi-turn `werk/<session>.jsonl` traces offline to simulate band sizes `B`, elision policies, and cache-hit amortization curves against real provider pricing tables (OpenRouter / Anthropic / OpenAI cache-read & cache-write multipliers).
2. **Stage 1 — Shadow-Mode L1 Instrumentation:** Run `AfterTurn` async distillation in shadow mode (producing L1 bands without altering `Request.Input`), measuring offload latency, local/cheap model quality, and V3 file-touch counts.
3. **Stage 2 — Controlled L0 + L1 A/B Benchmarks:** Enable banded `TransformInput` projection + lossless raw JSONL recall on representative multi-file `devenv` coding tasks; measure net USD cost, cache-hit ratio, recall round-trips, and task success rate against baseline `werk`.
4. **Stage 3 — L2 Cross-Session LTM Evaluation:** Evaluate L2 distillation, provenance accuracy, staleness invalidation after refactors, and cross-session task speedup once Open Decision Queue items `(2235)`–`(2239)` are settled and split into implementation tickets.

## Outcome Ledger

### Verified Findings


- `agents-plugin-tool/cmd/ws-mcp/dashboard.go:270-279`, `agents-plugin-tool/internal/wsagent/compaction_summary_wiring.go:7-35`, `agents-plugin-tool/internal/wsagent/pooled_compaction.go:44-95,314-456`: Daemon-wide `EphemeralPool` and `compaction-summary` stage already exist and serve external harnesses with cached `capSummaryRoute`-clamped routes and two-phase timeouts.
- `agents-plugin-tool/internal/werk/store.go:22-35,103-183,187-305`: `werk/<session>.jsonl` is a held Type 1 append-only lossless log (`storeVersion = 1`), preserving raw tool calls and truncated model-visible tool outputs (`agents-plugin-tool/internal/werk/agent.go#L1167-L1170`) (up to `werk.ToolOutputBytes = 48 KiB`, `agents-plugin-tool/internal/werk/agent.go:128`), but currently supports only full sequential replay (`readSegment`).
- `agents-plugin-tool/internal/wsconvidx/store.go:29-51,768-870`: `conv-index.sqlite` is a held Type 4 SQLite WAL+FTS5 store (`locking_mode=EXCLUSIVE`), but indexes only `wslive` ring records (capped at `wslive.RingHistoryCap` and `MaxEntryBytes = 64 KiB`) and reduces `wslive.RingTools` entries to call-count tallies without raw tool inputs/outputs; `agents-plugin-tool/internal/mcp/conv_tools.go:79-100` gates `conv.*` tools off for workers.
- `agents-plugin-tool/internal/wsmeta/store.go:37-56`: `metadata.sqlite` uses held `locking_mode=EXCLUSIVE` WAL with idle/close checkpointing (`SchemaVersion = 1`) and supports additive T0 tables, but has no FTS5 virtual tables.
- `agents-plugin-tool/internal/wsnote/store.go#L148-L165`: `wsnote` performs whole-file JSON lock + rewrite + rename per write across `machine`/`worktree`/`clone` layers, making it unsuitable for per-turn memory writes under Windows V3 (`ai-docs/manuals/performance.md` Rules 2 & 4).
- `agents-plugin-tool/internal/wscompact/checkpoint.go:13-100,177-282`: `wscompact` already provides stateless checkpoint framing, `Scrub`, `BoundedText`, `EscapeFramingCloseTags`, and `MailProjection`.
- `agents-plugin-tool/internal/werk/agent.go:819-825`: `werk.LineUsage` already emits `InputTokens`, `OutputTokens`, `CachedTokens`, `CacheWriteTokens`, `ReasoningTokens`, and `CostUSD` per model response, providing the telemetry substrate needed to measure prefix-cache economics.
- `agents-plugin-tool/internal/wsagent/werk_loop.go:258-272`, `agents-plugin-tool/internal/werk/memory_hooks_test.go:326,371` (2026-12-19 audit): Phase 1 `TransformInput` and `AfterTurn` hooks are defined in `internal/werk` but never wired in production (test-only); only `SummarizeCompaction` is wired via the common `wsagent` adapter (`werk_compaction_summary.go:58-87`).
- `agents-plugin-tool/internal/wsagent/backend.go:241-260`, `ambient.go:84-131`, `compaction.go:886-918,1692-1744,2265-2299`, `wsconfig/compaction.go:33-45`, `pirpc.go:206-213` (2026-12-19 audit): Common `wsagent` already owns harness-neutral compaction thresholds, `EphemeralPool` async summarization, `ambient` / `RestoreBundle` text injection, and MCP recall (`transcript.*`, `note.*`, `agenda.*`, `wiki.*`). Common `Process` has no message-array rewrite verb (and `pi-rpc` runs as an external pinned subprocess), so L0 in-place projection cannot sit above the interface; high-frequency `ws-managed` compaction pays holder retire + respawn + cold-cache overhead per cut while native `/compact` runs in-process without custom hints (`compaction.go:571-574`).
- `agents-plugin-tool/internal/wsagent/router.go:124-154`, `router.go:71-84`, `router_http.go:28-46`, `wsdashboard/inbox_routes.go:296-307` (2026-12-24 audit): an explicit user-message pre-router is already implemented. `routerInput` bypasses `!e.User`, interrupt, command / cron / system / event, steer, **voice** and attachments; only plain natural language is routed (query / explore). Admission re-checks `userMessagePreRouterActive`. The ingress marks `Entry.User=true`, excluding command / args / voice / attachments / ref / pick / console and slash / lead / file / ws markers. Implemented by `261216-feat-user-message-ephemeral-pre-router`, `261218-feat-pre-router-session-controls-mode`, `261222-bug-whiteboard-first-pre-router-explore-admission` (all done).
- `agents-plugin-tool/internal/wsagent/router_classifier.go:15-49`, `router_context.go:13-62`, `user_message_pre_router.go:7-79`, `wsdashboard/pre_router_route.go:12-21,93-135`: the classifier runs through `tinyAcquire` / `EphemeralRequest` (attribution `user-message-router/tiny`), only for a live top-level interactive Lead with the persisted `UserMessagePreRouter` toggle active, and returns route / confidence / mixed JSON.
- `agents-plugin-tool/internal/wsagent/agent_spawn.go:167-172,231-238`, `runner_process.go:583-613`, `runner_instructions.go:18-66,279-290`, `cmd/ws-mcp/dashboard_runner.go:56-61,151-157`, `wsnote/cache.go:307-366`: `SpawnSpec` records the playbook stem / role; non-attach worker start passes `c.workerNotes(rec)` to `composeInstructionsWithBytes`; note errors are logged, not spawn failures; `WorkerNotesBlock` renders only `visible && expose_to_workers` notes (machine first, 4096 B bound). `agents-plugin-wsflow/rsrc/manifest.json:13,60,65-66` registers `delegate-implementer`, `ticket-handler`, `ticket-worker-elevated`, `ticket-worker`; `review-handler` was not among the audited manifest lines and must be re-verified at implementation time.
- `agents-plugin-tool/internal/wsagent/ambient.go:12,41-142`, `ambient_epoch.go:110-160`, `runner_conv_input.go:1006-1030`, `backend.go:241-246,298-302` (2026-12-24 audit): hosted-session ambient is a cached `<ws-ambient>` suffix appended **last** to the user turn input (passive block -> compaction restore input -> body -> ambient); epoch-delta state avoids repeating unchanged directives; the system prompt / manual is written once per process launch (`--append-system-prompt-file`), so volatile per-turn state must live in the ambient suffix. ws registers no SessionStart / UserPromptSubmit / Stop / PreCompact hooks for hosted sessions; pre / post-turn behavior is implemented by intercepting sends in the runner loop and by daemon-side observers. No explicit prompt-cache-invalidation policy exists in non-test `wsagent` code (the cache constraint is inferred from launch-time composition).
- `agents-plugin-tool/internal/wsalarm/watcher.go:25-261`, `wsagent/alarms.go:82-104`, `wsagent/compaction_idle_nudge.go:12-98`, `mcp/whiteboard_nudges.go:20-33`: existing daemon-side turn-settled / idle observers (Stage-1 LLM judge over bounded ring tail, idle-compaction nudge, whiteboard nudge reconciler) deliver later turns / steers through the same `Process.Send` seam; they are the nearest precedent for an async post-turn extractor and for idle dreaming admission. No dreaming / memory-consolidation ticket exists.
- `agents-plugin-tool/internal/wsnote/record.go:23-72`, `wsnote/inject.go:37-149`, `wsnote/ambient_bounds.go:8-61`, `mcp/note_announcement.go:18-35`, `mcp/session_db.go:73-101`, `mcp/session_state.go:769-821`: `ws/note` has 4 layers (machine / worktree / clone JSON under flock RMW, repo one file per key) with `expose_to_workers` default false and byte-bounded injection (lead 6144 B, worker 4096 B); `ws/agenda` is an RFC 7396 merge-patch blob in `sessions.db`, local SQLite, never synced.
- `agents-plugin-tool/internal/wsindex/git.go:1-58`, `store.go:46-107`, `remote.go:36-218`, `client.go:18-93`, `record.go:23-83`: ticket index = one custom hidden ref on `origin` with single-file `index.json`, clone-shared local cache / pending refs in the git common dir, plumbing commits (`hash-object` / `mktree` / `commit-tree --no-gpg-sign`), `--force-with-lease --no-verify` push, `DefaultMaxAttempts=5` re-fetch and re-apply on CAS loss, bounded `packed-refs.lock` retry; with no `origin` remote the index is silently absent. Offline `pending` replay semantics in `wsindex/pending.go` were not traced.
- `agents-plugin-tool/internal/wsledger/wiki.go:11-57`, `wsledger/remote.go:18-63`, `wsledger/doc.go:1-35`: tracker wikis live on `refs/heads/wiki/<name>` in the tracker store repo with per-file three-way merge (`git merge-file`), push with lease, `wikiPushTries=5`, conflict refusal carrying both texts, and never-pruned local recovery refs; this is per-store-repo, not per-worktree, and carries human wiki pages, not agent memory. Prior design: `261108-feat-ws-tracker-wiki-git-branch`.
- `ai-docs/manuals/performance.md` (Rules 1-9, Storage Types 1-5, `## Measuring`) and `ai-docs/manuals/ws-mcp.md`: new persisted data must name its Storage Type; Windows V3 makes each file syscall 10-100x costlier; Rule 6 forbids new resident processes beyond the max-3 `ws-mcp` holders per owner / cache-root (daemon, Core, PTY) without owner approval; Rule 9 forbids O(N) sweeps per mutation / tick; measurement unit is file operations per user action on a V3 baseline. A hosted-session child (as the whiteboard sidecar) is not a new daemon process.
- `260909-research-ws-refoundation-evidence-audit` (Binding Anchor, as cited by the audit): truth criterion = a derived layer survives only if on-demand reconstruction costs more than maintenance; derived summaries must be cheap regenerable caches, not maintained truth. `260909-refactor-retire-spec-mental-model-layers` forbids reintroducing hand-maintained derived doc layers; `260807-epic-mechanical-project-memory` settled mechanical injection over behavioral reads and deferred selective-relevance injection; `260807-feat-note-memory-layers` defined the note layers.
- Whiteboard sidecar precedent (`261216-feat-whiteboard-sidecar-agent`, `261219-feat-whiteboard-sidecar-curator-and-board-index`): one persistent per-lead hosted-child curator with a daemon-written authority marker and compaction / restart rebind. Related unresolved research: `261214-research-whiteboard-sidecar-agent`. No active ticket covers dreaming, orphan-branch agent memory, hierarchical Git-ref LTM promotion, or per-turn background observer writing durable memory.

### Confirmed Decisions


- **(6146)=a (2026-12-19):** Withdraw the `werk`-specialized harness track and L0 in-place projection; pivot this research to a **harness-agnostic L1/L2 multi-tier memory layer above the common `wsagent` interface** (including compaction-threshold and rotation-cost analysis); **freeze `internal/werk/` as-is** (keep as zero-dependency pure-Go built-in/fallback harness, stop new feature investment). Supersedes `(2216)=a`.
- **(6146) Owner research direction (2026-12-19):** Include **"context-driven implicit memory injection"** (a lightweight agent dynamically searches memory and injects only needed memories into `ambient` without relying on lead recall tool calls) as a primary exploratory research direction.
- **(2217)=a:** Adaptive trigger + async lightweight summary direction (avoid per-turn prefix-cache thrashing).
- **(2218)=a:** Split deep memory architecture research/design from Phase 1 `EphemeralPool` base wiring (`261204-feat-werk-compactor-ephemeral-pool-and-memory-hooks`, completed).
- **(2219)=b + owner note:** Expand research/design scope beyond short-term memory sprint to cover cost-efficient multi-tier memory including Long-Term Memory (LTM) for handling complex tasks with expensive API models.
- **(2221)=a:** Create both Ticket 1 (`ready/` base wiring, now `.done/`) and Ticket 2 (`todo/` deep multi-tier memory research/design).
- **(02)=a (2026-12-22 ~ 24):** Unify and expand into `261204`: absorb the background memory agent, hierarchical Git-ref shared storage, and idle dreaming into this single harness-agnostic `wsagent` upper-layer memory architecture research.
- **(04)=a:** Separated ownership / gradual migration. The background Blackboard agent owns dedicated auto-memory, working-summary and pinned-card slots; the lead's explicit `agenda` and `note` tools remain intact and conflict-free alongside it; reduction is deferred until proven in production.
- **(05)=a:** Hot SQLite + cold hidden Git ref. Real-time turn capture and FTS search run on local `memory.sqlite` (WAL + FTS5; 1 WAL append per turn, Windows V3 safe, no per-turn Git writes). Distilled long-term project / branch memory promotes into hidden Git refs (`refs/ws-blackboard*`) without polluting working trees or PR diffs.
- **(11)=a:** Name adopted (**Blackboard**) + extend the existing `user-message-router`. The term Blackboard is adopted for non-derivable tacit knowledge (passes the Binding Anchor `260909-research-ws-refoundation-evidence-audit` truth criterion; separated from code semantic navigation, formal manuals / tickets, and whiteboard decision logs). Extend the existing single-entry `user-message-router` (`internal/wsagent/router.go`, built in `261216-feat-user-message-ephemeral-pre-router`, `261218-feat-pre-router-session-controls-mode`, `261222-bug-whiteboard-first-pre-router-explore-admission`) with Blackboard pin / unpin routing, retaining `explore` routing and the 0ms bypass for `!e.User` (`system` / `event` / `cron` / `steer`). The Blackboard admission path is separated from the explore-only bypass so that voice inputs (`voice`) and substantial whiteboard comments (`wb:comment`) ARE included. The Medium curator runs with a 15-20s fail-open timeout and injects only pinned cards via the `<ws-ambient>` tail suffix (preserving the prompt cache).
- **(12)=a:** Curated playbook allowlist, 1-shot spawn injection, explicit-rule precedence. Tailored Blackboard cards are injected once at spawn time (never re-queried per worker turn) via the existing `SpawnSpec.PlaybookStem` / `runner_process.go` `WorkerNotes` seam for the allowlist only: `ticket-handler`, `ticket-worker*`, `delegate-implementer`, `review-handler` (excluding `explore`, `ops-runner`, and small helpers). Fixed precedence: Confirmed Tickets / Explicit Manuals (`AGENTS.md`, manuals) > Blackboard `must` directives > Blackboard `prefer` preferences; on conflict workers must NOT silently override explicit rules and must flag the contradiction to the lead. Post-completion async feedback extracts verified anti-patterns only.
- **(13)=a (supersedes `(10)`):** 4-layer Blackboard topology + 2-stage confidence gate + `wsindex`-style repo init + lossless `card_id` merge, exactly as recorded in `## 2026-12-22 ~ 2026-12-24 Blackboard Architecture`: Layer 1 session / hot `memory.sqlite`; Layer 2 personal / branch local-only ref `refs/ws-blackboard-local/v1/...` (shared by all pooled worktrees of a clone, never pushed); Layer 3 project coding directives on hidden remote ref `refs/ws-blackboard/v1/project` with `cache` / `pending` refs and `--force-with-lease` CAS (5 retries, `packed-refs.lock` retry, offline `pending` queue); Layer 4 machine global in `~/.ws/` (never in Git). Only explicit user directives with verbatim source quote and high confidence push to Layer 3 immediately; implicit inferences stay Layer 2 `candidate` cards until repeated confirmation or Idle Dreaming verification. Remote push activates only when the remote ref exists or the repo was explicitly initialized (mirroring `ws/tickets.index_init`); otherwise transparent Layer 2 fallback. Cards are `cards/<card_id>.json`; distinct `card_id`s merge as a conflict-free union, the same `card_id` edited concurrently is preserved losslessly as a `conflict_pair` for Idle Dreaming LLM synthesis or 1-click owner resolution in the dashboard.

### Proposals

*(Non-authoritative; nothing below is a decision.)*

- Context-driven implicit `ambient` memory injection (Owner sketch, 2026-12-19), now concretized by `(11)=a` as the pinned-card curator; the earlier sidecar / retriever framing remains the exploration vehicle for trigger, budget and noise evaluation.
- Harness-agnostic L1/L2 architecture above `internal/wsagent/`: tuned `wsconfig/compaction.go` thresholds (evaluate `ws-managed` rotation vs native `/compact`) plus off-loop `EphemeralPool` distillation shared across `claude`, `codex`, `agy`, `pi-rpc`, `werk`.
- *(Historical / superseded baseline)* 3-tier L0 / L1 / L2 hierarchy on `werk.Config.TransformInput`; L0 withdrawn by `(6146)=a`; L1/L2 distillation, provenance and Windows V3 storage constraints carry forward.
- Staged rollout slices (sketch): Phase 1 hot `memory.sqlite` + router extension + curator pin / unpin + ambient injection in shadow mode; Phase 2 one-shot spawn injection for the allowlist + extractor + Layer 2 local ref; Phase 3 Layer 3 remote CAS, Idle Dreaming, `conflict_pair` resolution.
- Dashboard Pin / Unpin view of currently pinned cards (one-click unpin / delete) and a `conflict_pair` inspector UI.
- Card JSON schema sketch: `card_id`, `category`, `scope`, `target_playbooks`, `strictness` (`must` / `prefer`), provenance (session, date, verbatim quote), validity (TTL / branch binding), status (`candidate` / `active` / `conflict_pair`).
- Per-turn injection budget cap of 1-2 KiB for pinned cards in the ambient suffix.
- TTL / branch-decay heuristics to retire stale cards (Ghost Directive prevention).

### Open Questions

- **Card schema and budgets:** exact card JSON schema, the per-turn injection token budget (1-2 KiB is only a proposal), and TTL / decay policy.
- **Dashboard UI:** Blackboard pin / unpin view and `conflict_pair` inspector design / mockup.
- **Tier cost and latency:** curator (Medium, 15-20s fail-open), extractor and Idle Dreaming tier selection, cost / latency benchmarks, injection-relevance evaluation, and how the curator is placed without violating Performance Rule 6 (max 3 resident `ws-mcp` per owner / cache-root; hosted-session child vs `EphemeralPool`).
- **Phase 1 MVP cutline** and T0-T3 compatibility tier classification (`ai-docs/manuals/release-compatibility.md`) for the `memory.sqlite` store, the ref namespaces and any new MCP / config surface.
- **`agenda` / `note` sunset criteria:** what evidence in production permits reducing the explicit tools (`(04)=a` defers it).
- **Disposition of the unwired hooks** of `261204-feat-werk-compactor-ephemeral-pool-and-memory-hooks` (`TransformInput` / `AfterTurn` exist but are test-only in production).
- **Hybrid recall (remainder of `(2237)`):** whether an explicit on-demand recall tool stays as a fallback beside implicit injection.
- **Compaction frequency vs rotation cost per harness:** the net-USD / latency sweet spot of lowering `wsconfig/compaction.go` thresholds across `ws-managed` rotation vs native `/compact`.
- **`(2239)` objective and telemetry visibility:** provider-aware policy and cache-hit / offload / injection-relevance telemetry in dashboard usage views.
- **Allowlist detail:** confirm the manifest identity of `review-handler` and the `ticket-worker*` variants at implementation time.
- *(Withdrawn)* **(2235)** `werk/<session>.jsonl` L1 raw offset index, superseded by `(6146)=a`.

### Rejected Alternatives

- **Specializing `werk` as a dedicated multi-tier memory harness with L0 `TransformInput` projection** — withdrawn by `(6146)=a`; L1/L2 belong above the common `wsagent` interface, `werk` frozen as-is.
- **Immediate retirement / deletion of `internal/werk/`** — rejected by `(6146)=a`; keep zero-dependency pure-Go fallback without migration / T3 churn.
- **Splitting the background memory agent, Git-ref shared storage and idle dreaming into separate tickets** — rejected by `(02)=a`; they are one architecture and are researched here.
- **Replacing or removing the lead's `agenda` / `note` tools up front, or letting the background agent write into them** — rejected by `(04)=a`; separated ownership first, reduction only after production proof.
- **Automating L2 long-term memory only while leaving short-term agenda purely manual** — rejected by `(04)=a` in favor of dedicated auto-memory / working-summary slots alongside explicit agenda / note.
- **Promoting shared long-term memory into Git-tracked `ai-docs/ws-notes/` files** — rejected by `(05)=a` (pollutes working trees and PR diffs).
- **Storing agent memory in a separate dedicated Git store repo (wsledger / wiki pattern) outside the code repo** — rejected by `(05)=a` in favor of hidden refs in the code repo's common Git dir.
- **Per-turn Git writes and Git-only storage for turn capture** — rejected by `(05)=a`; hot path is local SQLite (1 WAL append per turn), Git only for distilled cold memory.
- **Per-turn sliding-window summarization / trimming** — rejected by `(2217)=a`; invalidates prompt-cache prefixes every turn.
- **Bundling deep L1/L2 memory architecture into Phase 1 base wiring** — rejected by `(2218)=a`.
- **Using `wsnote` JSON RMW for per-turn L1/L2 writes** — rejected under `performance.md` Rules 2 and 4 (Windows V3 file-touch overhead).
- **Reusing `wslive` / `wsconvidx` alone for lossless raw tool recall** — insufficient (ring cap, 64 KiB clip, no raw tool payloads).
- **A second, separate router for the Blackboard, or reusing the explore-only bypass unchanged** — rejected by `(11)=a`; extend the existing `user-message-router` and separate Blackboard admission so `voice` and `wb:comment` are included.
- **Naming / treating the tacit-knowledge layer as a maintained derived doc layer duplicating code or manuals** — rejected by `(11)=a` via the `260909-research-ws-refoundation-evidence-audit` truth criterion.
- **Injecting Blackboard cards into every worker, or re-querying per worker turn** — rejected by `(12)=a`; curated allowlist, one shot at spawn (excludes `explore`, `ops-runner`, small helpers).
- **Letting Blackboard directives silently override confirmed tickets / explicit manuals, or workers silently resolving conflicts** — rejected by `(12)=a`; fixed precedence plus mandatory flag to the lead.
- **Stopping Blackboard intervention at lead + `ticket-handler` without injecting into code workers** — rejected by `(12)=a` (misses `delegate-implementer` and implementation / review stages).
- **Allowing mid-phase Blackboard re-queries on multi-phase elevated workers (`ticket-worker-elevated`)** — rejected by `(12)=a` to bound cost and latency to one shot at spawn.
- **Batch-only remote push / earlier Idle Dreaming remote-sync framing (`(10)`, superseded by `(13)=a`; and `(13)` option c)** — rejected in favor of immediate Layer 3 CAS push for high-confidence explicit project coding directives while keeping implicit inferences as Layer 2 local candidates.
- **Pushing every inferred card to the remote ref immediately** — rejected by `(13)=a`; 2-stage confidence gate keeps implicit inferences as local `candidate` cards.
- **Unconditional remote push in every repo** — rejected by `(13)=a`; `wsindex`-style opt-in init with Layer 2 fallback protects downstream / corporate repos.
- **One markdown blob / silent overwrite on concurrent edits** — rejected by `(13)=a`; per-`card_id` files with lossless `conflict_pair`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
