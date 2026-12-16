---
title: "Pi SDK 멀티플렉싱·pi-rpc 스트리밍 출력 퇴화 루프 감지 서킷브레이커 및 형제 안전 자동 중단"
related:
  261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover: shard host virtual-stdio vchild lifecycle & sibling-safe isolation
---

# Streaming output-degeneration circuit breaker and sibling-safe abort for Pi SDK multiplexing and pi-rpc

## Background

During the 24-trial `bundle:deepseek` blind benchmark on `pi-rpc` (OpenRouter / DeepInfra `fp8`), 2 of 24 trials (8.3%) entered runaway output-degeneration loops that streamed continuously for 10–14 minutes without making tool-call progress:

- **`E1:large` (~300 KB, 10.9 min):** Repeated broken tool-call closing tags (`</parameter>`) tens of thousands of times in a single text stream.
- **`R1:medium` (~104 KB, 14.2 min):** Repeated a single Arabic conjunction (`و`) tens of thousands of times without stopping.

Code inspection of `agents-plugin-tool/internal/wsagent/` identified three concrete gaps:

1. `pirpcMapper.handleMessageUpdate` (`pirpc_mapper.go:450-488`) accumulates `text_delta` into `replyBuf` without any repetition or no-progress cap, and `thinking_delta` (`:480-481`) emits only `ModelActivity`/`ModelContent` signals without inspecting the delta text at all—so runaway thinking loops are completely blind.
2. `pirpcProcess.Interrupt()` (`pirpc_process.go:397-400`) sends JSON-RPC `{"type":"abort"}` with `pirpcRequestTimeout = 30s` (`pirpc_process.go:22,320-331`). Waiting 30 seconds on an unresponsive runaway loop wastes time and tokens, and under Pi SDK single-process multiplexing (`261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover`, where up to 8 concurrent `vchild` sessions share one `pi-mux-host.mjs` Node process and stdout pipe), killing the shared OS process would terminate healthy sibling sessions while an unchecked 300 KB flood degrades sibling stdio backpressure.
3. Unlike `agy_watchdog.go:560-629` (silence watchdog + bounded retry), `wsagent` currently has no streaming output-degeneration detector or automatic safe retry/escalation path.

## Decisions

- **Circuit breaker + hybrid role posture (`(5396)=a`):** Build a deterministic streaming output-degeneration circuit breaker for `pi-rpc` / Pi SDK shard sessions so cost-effective models (such as `bundle:deepseek` on `explore:small`/`medium` and bounded low-risk implementation) can run safely without 10–15 minute runaway loops or sibling disruption.
- **Auto-retry boundary (`(5404)=a`):**
  - Automatically retry **at most once** ONLY when the aborted turn had **no side-effecting tool execution yet** — i.e., `authority: "read-only"` turns OR `workdir-write` turns before the first `tool_execution_start` in that turn.
  - If degeneration occurs after any tool execution has already run in the turn (or on a second consecutive degeneration trip), do NOT silently retry: abort cleanly, truncate/tag the runaway output so hundreds of KB do not pollute session history, and report `degeneration_aborted` (with triggering signal, byte count, and short sample) to the parent lead via `child_mail.go:21-59`.
  - *Rejected:* Never auto-retrying on any turn (`(5404)` option `b`) and restricting auto-retry strictly to `authority: "read-only"` even before any tool has executed (`(5404)` option `c`).
- **Pi SDK single-process multiplexing architecture & detection contract (`(5405)=ok`):**
  - **Backend-neutral detector module (`internal/wsagent/`):** Implement a deterministic, O(1)-memory `degenerationDetector` and wire it into `pirpcMapper.handleMessageUpdate` (`pirpc_mapper.go:450-488`) so BOTH `text_delta` AND `thinking_delta` raw delta payloads are inspected before `thinking_delta` text is discarded, resetting per-segment counters on `tool_execution_start`, `message_end`, and `turn_end` (`pirpc_mapper.go:307-315`). Because Pi SDK shards reuse `pirpcMapper` over framed `vchild` stdout (`261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover`), the detector is inherited automatically.
  - **Three-tier deterministic signals (avoiding false positives on legitimate large code/diffs/JSON):**
    1. **Sliding-window repetition / entropy collapse:** Maintain an 8 KiB ring buffer per active text/thinking segment; trip when a short 1..64 byte pattern repeats consecutively >= 32 times OR sustained n-gram/compression ratio collapses over >= 4 KiB.
    2. **Broken tool-tag early trip:** Trip early at >= 2 KiB when broken tool-call closing tags (such as `</parameter>`, `</tool_call>`) repeat inside plain text/thinking streams.
    3. **No-tool-progress hard cap:** Trip at 96 KiB of continuous single-segment `text_delta` or `thinking_delta` without any `tool_execution_start` or `turn_end` (kept separate from tool-call arguments so large file writes do not false-trip).
  - **Sibling-safe 3-step abort ladder (designed for Pi SDK `wsholdergo` single-process multiplexing):**
    1. **L1 (`vchild` JSON-RPC abort):** Send `{"type":"abort"}` to the offending `vchild` with a **3-second grace** (instead of `pirpcRequestTimeout = 30s`) to cancel its Pi SDK `AbortController` / HTTP SSE stream cleanly.
    2. **L2 (sibling-safe single-`vchild` teardown):** If L1 does not settle within 3s, send a **`vchild`-scoped `close`/dispose** that aborts ONLY that session's SDK instance and underlying HTTP fetch stream without touching sibling `vchild` sessions on the shared `pi-mux-host.mjs` Node process. (For dedicated 1:1 non-sharded processes only, L2 maps to `stopProcess("")` OS termination.) **NEVER `SIGKILL` a shared shard OS process for a single degenerating `vchild`.**
    3. **L3 (host-unresponsive fallback only):** If the shared shard host itself stops responding to `vchild` close frames, trigger `Hub.DrainShards` (`drainOnly`) to stop admitting new sessions while protecting live healthy siblings until they finish.
- **Intake staging & fixture hygiene (`(5406)=ok`):**
  - Stage in `todo/` under Drain-First (`pref.drain-first-and-dogfood-batch-triage`).
  - Include compact (4–8 KiB) sanitized regression fixtures modeling the two real benchmark failures (`</parameter>` repetition and Arabic `و` repetition) alongside negative false-positive fixtures (legitimate large Go source, Markdown tables, JSON payloads, normal multi-script prose).
- **Compatibility Tier:** **T0 (transparent).** No MCP tool schema, `/mcp` hello, or on-disk store format changes. Circuit-breaker metadata flows through existing `wsagent` turn failure / `child_mail.go` parent notification paths.

## Constraints

- Follow all matching repository manuals before editing:
  - `ai-docs/manuals/shipped-surface-boundary.md` (parent-facing `degeneration_aborted` messages ship to downstream leads; keep copy host-neutral and downstream-first)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/` — O(1) bounded memory per active session via 8 KiB ring buffer, zero per-token heap churn or regex backtracking on hot streaming paths)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/` — unified `wstestutil.Wait*` criteria, no raw sleeps or non-compliant timers; use fake clock / `ShortTimeoutContext` <= 2s for 3s abort-grace tests)
- Coordinate with `261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover` when promoted to `ready/`: verify the exact `vchild` close / `AbortController` teardown seam on the landed Pi SDK shard adapter so L2 never kills sibling sessions.
- Keep `pirpcMapper` line-scanning (`stream.go:230-318`) non-blocking; trigger abort/teardown asynchronously on the runner actor (following `agy_watchdog.go:560-629` and `runner_events_process.go:605-690`).

## Phases

### Phase 1: Implement streaming degeneration detector, sibling-safe 3-step abort ladder, and bounded pre-tool auto-retry

1. **Backend-neutral `degenerationDetector` (`agents-plugin-tool/internal/wsagent/`):**
   - Implement a zero-allocation/bounded-memory (8 KiB ring buffer) streaming detector evaluating:
     - Short-period repetition (1..64 B pattern repeated consecutively >= 32x) and sustained >= 4 KiB compression/n-gram entropy collapse.
     - Early broken tool-tag spam (`</parameter>`, `</tool_call>`, etc.) at >= 2 KiB.
     - Single-segment no-tool-progress hard cap at 96 KiB.
   - Return structured trigger metadata (signal kind, observed segment bytes, short sanitized sample <= 128 B) and expose `Reset()` for segment boundaries (`tool_execution_start`, `message_end`, `turn_end`).

2. **Wire into `pirpcMapper.handleMessageUpdate` (`pirpc_mapper.go:450-488`):**
   - Feed both `text_delta` and `thinking_delta` raw delta text into the per-turn detector before `thinking_delta` text is discarded (`:480-481`).
   - Reset detector state on `tool_execution_start` (`:307-310`), `message_end`, and `turn_end` (`:311-315`), and track whether any tool execution has occurred in the current turn.
   - Emit a dedicated degeneration event on trip and stop appending runaway bytes into `replyBuf` so session history/transcripts are not bloated.

3. **Runner-side sibling-safe 3-step abort & safe 1-retry (`runner_events_process.go`, `pirpc_process.go`, `child_mail.go`, Pi shard host/adapter):**
   - On degeneration event, execute the 3-step ladder:
     - L1: `vchild` `{"type":"abort"}` with a 3-second deadline (distinct from general `pirpcRequestTimeout = 30s`).
     - L2: On L1 timeout/error, close ONLY the offending `vchild` session and abort its HTTP stream (sibling-safe on shared Pi SDK shards; OS process kill only on dedicated 1:1 processes).
     - L3: On shard-host non-response to `vchild` close, mark shard `drainOnly` via `Hub.DrainShards` without killing active siblings.
   - If no tool has executed yet in the turn (read-only turn or pre-tool write turn) and this is the first trip for the turn, perform 1 clean retry (following `agy_watchdog.go:614-629`). Otherwise settle the turn with `degeneration_aborted` and report concise diagnostics to the parent via `child_mail.go:21-59`.

4. **Verification:**
   - Unit tests for `degenerationDetector`:
     - Positive fixtures: 4–8 KiB `</parameter>` loop (trips at <= 2–4 KiB), 4–8 KiB Arabic `و` loop (trips within first 8 KiB window), slow-drifting 96 KiB no-tool-progress text/thinking stream.
     - Negative false-positive fixtures: large valid Go source file, large Markdown table, repetitive-key JSON array, multi-language prose, and large multi-tool turn where `tool_execution_start` resets segment counters.
   - Runner + Pi shard integration tests (`go test -race ./internal/wsagent/...` and relevant shard tests):
     - `thinking_delta` loop triggers abort despite not being stored in `replyBuf`.
     - L1 3s timeout escalates to L2 `vchild`-only close while a concurrent sibling `vchild` on the same shared shard completes its turn undisturbed.
     - L3 unresponsive host triggers `DrainShards` without killing healthy siblings.
     - Pre-tool / `read-only` turn retries once and succeeds; post-tool turn or second consecutive trip aborts immediately without retry and delivers `degeneration_aborted` mail to parent without 100 KB+ bloat.
