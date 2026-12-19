---
title: "공통 wsagent 인터페이스 상위 다계층(L1/L2) 메모리 아키텍처 리서치 (암시적 ambient 주입 · Werk 특화 철회)"
related:
  261204-feat-werk-compactor-ephemeral-pool-and-memory-hooks: Phase 1 base wiring (done; SummarizeCompaction wired in wsagent, TransformInput/AfterTurn unwired in production)
  261122-feat-ws-builtin-agent-harness: origin of internal/werk append-only JSONL store and loop
  261214-epic-pi-sdk-multiplexer-bundle-and-pirpc-replacement: separated general coding onto Pi SDK while leaving Werk as a standalone track (now frozen under (6146)=a)
---

# Werk cost-efficient multi-tier memory architecture research (STM sprint, LTM, and prefix-cache telemetry)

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
| scope.surface | internal | Research concerns agents-plugin-tool/internal/werk/ and daemon stores. |
| scope.new_public_symbol | no | Research authorizes no implementation. |
| scope.new_type_contract | no | Candidate contracts remain proposals. |
| scope.test_surface | none | Experiment plan only; no test edits specified. |
| complexity.reuse_points | confirmed | Read werk/store.go, wsconvidx/store.go, wsmeta/store.go and wscompact framing under agents-plugin-tool/internal/. |
| complexity.side_effect_risk | low | Research findings do not change runtime behavior. |
| risk.correctness | moderate | Recall must respect truncation, checkpoint cuts and cache accounting. |
| risk.fit | moderate | Five open policies govern persistence, recall, sharing and optimization. |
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

### Confirmed Decisions

- **(6146)=a (2026-12-19):** Withdraw the `werk`-specialized harness track and L0 in-place projection; pivot this research to a **harness-agnostic L1/L2 multi-tier memory layer above the common `wsagent` interface** (including compaction-threshold and rotation-cost analysis); **freeze `internal/werk/` as-is** (keep as zero-dependency pure-Go built-in/fallback harness, stop new feature investment). Supersedes `(2216)=a`.
- **(6146) Owner research direction (2026-12-19):** Include **"context-driven implicit memory injection"** (a lightweight agent dynamically searches memory and injects only needed memories into `ambient` without relying on lead recall tool calls) as a primary exploratory research direction.
- **(2217)=a:** Adaptive trigger + async lightweight summary direction (avoid per-turn prefix-cache thrashing).
- **(2218)=a:** Split deep memory architecture research/design from Phase 1 `EphemeralPool` base wiring (`261204-feat-werk-compactor-ephemeral-pool-and-memory-hooks`, completed).
- **(2219)=b + owner note:** Expand research/design scope beyond short-term memory sprint to cover cost-efficient multi-tier memory including Long-Term Memory (LTM) for handling complex tasks with expensive API models.
- **(2221)=a:** Create both Ticket 1 (`ready/` base wiring, now `.done/`) and Ticket 2 (`todo/` deep multi-tier memory research/design).

### Proposals

- **Context-driven implicit `ambient` memory injection (Owner sketch, 2026-12-19):** A lightweight background/sidecar agent observes conversation context, searches L1/L2 memory stores autonomously, and injects only high-relevance memory snippets through the existing `ambient` tail channel (`wsagent/ambient.go:84-131`) — removing dependence on explicit recall tool calls by the lead agent while preserving prompt prefix stability (since `ambient` is appended last).
- **Harness-agnostic L1/L2 architecture above `internal/wsagent/`:** Pair tuned `wsconfig/compaction.go` thresholds (evaluating `ws-managed` rotation cost vs native `/compact` per harness) with off-loop `EphemeralPool` L1/L2 distillation and a provenance-backed L2 LTM store shared across all harnesses (`claude`, `codex`, `agy`, `pi-rpc`, `werk`).
- *(Historical / superseded baseline)* **3-tier L0 / L1 / L2 hierarchy** built on `werk.Config.TransformInput` (L0 non-destructive projection) — L0 withdrawn by `(6146)=a`; L1/L2 distillation, provenance, and Windows V3 storage constraints carry forward above the common interface.

### Open Questions

- **Implicit `ambient` injection mechanics (from `(6146)` sketch):** How should the lightweight memory-retriever agent be triggered (per-turn async pre-fetch vs topic/intent-shift trigger vs compaction-boundary refresh), bounded in token/latency budget, scoped across harnesses, and evaluated against false-positive context noise?
- **Compaction frequency vs rotation cost per harness:** Where is the net-USD / latency sweet spot for lowering `wsconfig/compaction.go` thresholds across `ws-managed` rotation (retire + respawn + cold cache) vs native `/compact`?
- **(2236) L2 Long-Term Memory (LTM) persistence backend and compatibility tier:** Dedicated held SQLite WAL+FTS5 (`memory.sqlite`, T0 additive, recommended) vs additive tables in `conv-index.sqlite` vs `metadata.sqlite`.
- **(2237) L1/L2 recall invocation model:** Re-evaluate in light of `(6146)`'s implicit `ambient` injection sketch (implicit lightweight-agent `ambient` injection only vs hybrid with explicit on-demand recall tool fallback).
- **(2238) L2 LTM default scope and sharing boundary:** Clone-scoped daemon store + explicit promotion to Git-tracked `ai-docs/ws-notes/` (`repo` layer) vs worktree-scoped vs clone-only.
- **(2239) Default optimization objective and telemetry visibility:** Provider-aware policy + cache-hit / offload / injection-relevance telemetry in dashboard usage views.
- *(Withdrawn)* **(2235) `werk/<session>.jsonl` L1 raw offset index storage** — superseded by `(6146)=a` withdrawing the Werk-specific L0/L1 track.

### Rejected Alternatives

- **Specializing `werk` as a dedicated multi-tier memory harness with L0 `TransformInput` projection** — withdrawn by `(6146)=a` (2026-12-19); L1/L2 and compaction thresholds belong above the common `wsagent` interface for all harnesses, and `werk` is frozen as-is.
- **Immediate retirement/deletion of `internal/werk/`** — rejected by `(6146)=a` for now; freeze as-is to retain zero-dependency pure-Go built-in/fallback capability without migration/T3 churn.
- **Per-turn sliding-window summarization/trimming** — rejected by `(2217)=a`; invalidates provider prompt-cache prefixes every turn and can raise net API spend.
- **Bundling deep L1/L2 memory architecture into Phase 1 base wiring** — rejected by `(2218)=a`; Phase 1 shipped cleanly as T0 hook/pool wiring.
- **Using `wsnote` JSON RMW for per-turn L1/L2 writes** — rejected under `ai-docs/manuals/performance.md` Rules 2 & 4 (unacceptable Windows V3 file-touch overhead).
- **Reusing `wslive` / `wsconvidx` alone for lossless raw tool recall** — insufficient because `wslive` evicts at `RingHistoryCap` and `wsconvidx` clips at 64 KiB while omitting raw tool payloads (`wsconvidx/store.go:47,859-870`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
