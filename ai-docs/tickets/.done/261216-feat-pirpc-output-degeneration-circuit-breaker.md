---
title: "Pi SDK 멀티플렉싱·pi-rpc 스트리밍 출력 퇴화 루프 감지 서킷브레이커 및 형제 안전 자동 중단"
blocked-by:
  - 261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover
related:
  261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover: shard host virtual-stdio vchild lifecycle & sibling-safe isolation
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 5dec8ebfe1f87e2c
sage-review-completeness-reviewed: 5dec8ebfe1f87e2c
completed: 2026-12-18
---

# Streaming output-degeneration circuit breaker and sibling-safe abort for Pi SDK multiplexing and pi-rpc

## Background

During the 24-trial `bundle:deepseek` blind benchmark on `pi-rpc` (OpenRouter / DeepInfra `fp8`), 2 of 24 trials (8.3%) entered runaway output-degeneration loops that streamed continuously for 10–14 minutes without making tool-call progress:

- **`E1:large` (~300 KB, 10.9 min):** Repeated broken tool-call closing tags (`</parameter>`) tens of thousands of times in a single text stream.
- **`R1:medium` (~104 KB, 14.2 min):** Repeated a single Arabic conjunction (`و`) tens of thousands of times without stopping.

Code inspection of `agents-plugin-tool/internal/wsagent/` identified three concrete gaps:

1. `pirpcMapper.handleMessageUpdate` (`pirpc_mapper.go:450-488`) accumulates `text_delta` into `replyBuf` without any repetition or no-progress cap, and `thinking_delta` (`:480-481`) emits only `ModelActivity`/`ModelContent` signals without inspecting the delta text at all—so runaway thinking loops are completely blind.
2. `pirpcProcess.Interrupt()` (`pirpc_process.go:443-446`) sends JSON-RPC `{"type":"abort"}` with `pirpcRequestTimeout = 30s` (`pirpc_process.go:23-24,376`). Waiting 30 seconds on an unresponsive runaway loop wastes time and tokens, and under Pi SDK single-process multiplexing (`261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover`, where up to 8 concurrent `vchild` sessions share one `pi-mux-host.mjs` Node process and stdout pipe), killing the shared OS process would terminate healthy sibling sessions while an unchecked 300 KB flood degrades sibling stdio backpressure.
3. Unlike `agy_watchdog.go:560-663` (silence watchdog, turn-end interception, bounded retry), `wsagent` currently has no streaming output-degeneration detector or automatic safe retry/escalation path.

## Decisions

- **Circuit breaker + hybrid role posture (`(5396)=a`):** Build a deterministic streaming output-degeneration circuit breaker for `pi-rpc` / Pi SDK shard sessions so cost-effective models (such as `bundle:deepseek` on `explore:small`/`medium` and bounded low-risk implementation) can run safely without 10–15 minute runaway loops or sibling disruption.
- **Auto-retry boundary (`(5404)=a`):**
  - Automatically retry **at most once** ONLY when the aborted turn had **no side-effecting tool execution yet** — i.e., `authority: "read-only"` turns OR `workdir-write` turns before the first `tool_execution_start` in that turn.
  - If degeneration occurs after any tool execution has already run in the turn (or on a second consecutive degeneration trip), do NOT silently retry: abort cleanly, truncate/tag the runaway output so hundreds of KB do not pollute session history, and report `degeneration_aborted` (with triggering signal, byte count, and short sample) to the parent lead via `child_mail.go:21-59`.
  - *Rejected:* Never auto-retrying on any turn (`(5404)` option `b`) and restricting auto-retry strictly to `authority: "read-only"` even before any tool has executed (`(5404)` option `c`).
- **Pi SDK single-process multiplexing architecture & detection contract (`(5405)=ok`):**
  - **Backend-neutral detector module (`internal/wsagent/`):** Implement a deterministic, O(1)-memory `degenerationDetector` and wire it into `pirpcMapper.handleMessageUpdate` (`pirpc_mapper.go:450-488`) so BOTH `text_delta` AND `thinking_delta` raw delta payloads are inspected before `thinking_delta` text is discarded, resetting per-segment counters on `tool_execution_start`, `message_end`, and `turn_end` (`pirpc_mapper.go:305-315`). Because Pi SDK shards reuse `pirpcMapper` over framed `vchild` stdout (`261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover`), the detector is inherited automatically.
  - **Three-tier deterministic signals (avoiding false positives on legitimate large code/diffs/JSON):**
    1. **Sliding-window repetition / entropy collapse:** Maintain an 8 KiB ring buffer per active text/thinking segment; trip when a short 1..64 byte pattern repeats consecutively >= 32 times OR sustained n-gram/compression ratio collapses over >= 4 KiB.
    2. **Broken tool-tag early trip:** Trip early at >= 2 KiB when broken tool-call closing tags (such as `</parameter>`, `</tool_call>`) repeat inside plain text/thinking streams.
    3. **No-tool-progress hard cap:** Trip at 96 KiB of continuous single-segment `text_delta` or `thinking_delta` without any `tool_execution_start` or `turn_end` (kept separate from tool-call arguments so large file writes do not false-trip).
  - **Sibling-safe 3-step abort ladder (designed for Pi SDK `wsholdergo` single-process multiplexing):**
    1. **L1 (`vchild` JSON-RPC abort):** Send `{"type":"abort"}` to the offending `vchild` with a **3-second grace** (instead of `pirpcRequestTimeout = 30s`) to cancel its Pi SDK `AbortController` / HTTP SSE stream cleanly.
    2. **L2 (sibling-safe single-`vchild` teardown):** If L1 does not settle within 3s, send a **`vchild`-scoped `close`/dispose** that aborts ONLY that session's SDK instance and underlying HTTP fetch stream without touching sibling `vchild` sessions on the shared `pi-mux-host.mjs` Node process. (For dedicated 1:1 non-sharded processes only, L2 maps to `stopProcess("")` OS termination.) **NEVER `SIGKILL` a shared shard OS process for a single degenerating `vchild`.**
    3. **L3 (host-unresponsive fallback only):** If the shared shard host itself stops responding to `vchild` close frames, trigger `Hub.DrainShards` to force-drain current shards for the slot while protecting live healthy siblings until they finish.
- **Intake staging & fixture hygiene (`(5406)=ok`):**
  - Stage in `todo/` under Drain-First (`pref.drain-first-and-dogfood-batch-triage`).
  - Include compact (4–8 KiB) sanitized regression fixtures modeling the two real benchmark failures (`</parameter>` repetition and Arabic `و` repetition) alongside negative false-positive fixtures (legitimate large Go source, Markdown tables, JSON payloads, normal multi-script prose).
- **Compatibility Tier:** **T0 (transparent).** No MCP tool schema, `/mcp` hello, or on-disk store format changes. Circuit-breaker metadata flows through existing `wsagent` turn failure / `child_mail.go` parent notification paths.

- **L3 integration (5481, announced, auto-confirmed from fact-populator gap):** Keep the explicit runner-side `wsholder.ShardHost.DrainShards(harness, slot, 0)` fallback required by (5405). The landed `pishard.closeExpired` -> `Host.SetDrain` -> `Service.EnterDrain` remains the local admission fence; relying only on it would omit the confirmed Hub fallback. Citation: (5405) above; `internal/holderhub/shards.go:537-597` defines zero generation as graceful force-drain, not a kill.
- **Retry lifecycle (5482, technical, auto-confirmed from fact-populator gap):** Reuse a session after L1 only after terminal completion of the aborted attempt. After L2 disposal is confirmed, obtain a fresh vchild reservation through normal admission and resume from the clean pre-attempt conversation boundary. Preserve the one-retry budget across process/mapper replacement and suppress partial failed-attempt output. Never release or reuse uncertain capacity: if disposal or fresh admission fails, settle `degeneration_aborted`. Rejected: reusing a closed vchild or retrying before confirmed disposal, because either violates the landed capacity and isolation contract.

- **Truncation and sample persistence ((5483)=a, owner confirmed):** Keep only `[degeneration_aborted: output truncated]` in conversation view and transcript history. Completely exclude the failed attempt's repeated output from retry model context. Preserve the sanitized <=128-byte sample only in the parent diagnostic report. Rejected: (b) persisting the sample in conversation history; (c) omitting the truncation marker from conversation history.

- **L2 expiry (5502, announced, auto-confirmed from completeness autonomous issue):** Reuse the landed one-second virtual-close deadline (`internal/pishard/process.go:119-138`), starting when close is queued; the immediate `session cleanup pending` return is not an expiry. Invoke L3 once disposal remains unconfirmed at that deadline, preserving the existing admission fence and siblings. Rejected: a different runner timeout, which would diverge from the landed forced-stop budget.
- **Sample sanitization (5503, technical, auto-confirmed from completeness autonomous issue):** For parent diagnostics only, remove ANSI escape sequences and control characters, collapse whitespace to single spaces, replace invalid UTF-8, and truncate to <=128 bytes at a UTF-8 boundary. Use a bounded streaming sanitizer over the retained detector window. Rejected: byte slicing or verbatim samples, which can split UTF-8 or carry terminal controls.

- **Clean-attempt boundaries (5504, technical, auto-confirmed from design autonomous issues D1/D2):** Establish a pre-attempt SDK conversation checkpoint or equivalent supported restoration boundary; whole-session resume alone (`agents-plugin-tool/scripts/pi-sdk-poc/rpc-session.mjs:17-31,102-106`) does not remove failed output. Both same-session and fresh-vchild retry must preserve earlier conversation history, exclude failed-attempt output, and suppress retry if restoration cannot be established. Apply (5483) to independent audit capture before mapper processing (`internal/wsagent/stream.go:291-305`), full assistant/thinking message-end capture (`audit_pirpc.go:18-48`), and outstanding live reply flush (`internal/wslive/state.go:498-504`). Rejected: mapper-only truncation or whole-session resume without restoration, because they leave failed text in audit/history or retry context.
- **Completion evidence (5505, technical, auto-confirmed from design autonomous issue D3):** Start an independent asynchronous runner L1 deadline when abort dispatch begins, covering the write and waiting through `agent_settled`; an abort response alone is not terminal completion. Existing request timing starts after write (`internal/wsagent/stream.go:465-490`). Carry actual disposal/expiry evidence into L2/L3 rather than trusting `Close` returning nil (`stream.go:503-516`). Preserve the logical-turn tool-execution latch through settlement, including late tool starts before teardown. Rejected: acknowledging abort/Close as completed teardown or clearing the latch on an intermediate event, which can allow unsafe retry.

## Constraints

- Follow all matching repository manuals before editing:
  - `ai-docs/manuals/shipped-surface-boundary.md` (parent-facing `degeneration_aborted` messages ship to downstream leads; keep copy host-neutral and downstream-first)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/` — O(1) bounded memory per active session via 8 KiB ring buffer, zero per-token heap churn or regex backtracking on hot streaming paths)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/` — unified `wstestutil.Wait*` criteria, no raw sleeps or non-compliant timers; use fake clock / `ShortTimeoutContext` <= 2s for 3s abort-grace tests)
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Coordinate with `261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover` (landed `.done`): the L2 `vchild` teardown seam is `virtualProcess.Close()`/`SignalTree` (`agents-plugin-tool/internal/pishard/process.go:67-121`), which queues a `{vchild, stream:"close"}` frame handled by `pi-mux-host.mjs` `Child.close` (aborts/disposes only that session; `agents-plugin-tool/scripts/pi-sdk-poc/pi-mux-host.mjs:133-178`); `closeExpired` (`process.go:124-138`) fences admission and calls `Host.SetDrain` (`agents-plugin-tool/internal/pishard/host.go:64-68`) wired to `Service.EnterDrain` (`agents-plugin-tool/internal/wsholdergo/shard.go:29-35,52-56`) without killing siblings. L3 maps to `Hub.DrainShards(harness, slot, credGen uint64)` (`agents-plugin-tool/internal/holderhub/shards.go:541-596`, `agents-plugin-tool/internal/wsholder/shard.go:14-17`), which force-drains current shards for the slot when `credGen == 0` while keeping active virtual children connected; `drainOnly` is a holderhub discovery/retirement flag, not a `DrainShards` parameter.
- Keep `pirpcMapper` line-scanning (`stream.go:230-318`) non-blocking; trigger abort/teardown asynchronously on the runner actor (following `agy_watchdog.go:560-663` and `runner_events_process.go:622-716`).

- **Unverified SDK cancellation boundary:** Source confirms session-scoped `abort()`/`dispose()`, not underlying fetch/SSE termination. Verification must prove cancellation using an observable fake/instrumented stream and sibling completion; do not claim provider cancellation from `Close()` alone.

## Prior Decisions

- 261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover (2026-12-16, commit): "A close waits for SDK disposal before releasing capacity. A missed deadline fences admission and reports unconfirmed cleanup while preserving active siblings" — bearing: supports
- 38145746 (2026-12-16, commit): "Only a framed SDK exit or native Wait confirms disposal after the writer takes an open. EOF and successful signal delivery cannot prove it." — bearing: constrains
- 111ab928 (2026-11-29, commit): "Registered pi-rpc as a brand-new T0 transparent ProcessExternal backend leaving retired BackendPi" — bearing: supports
- 261203-bug-compaction-zero-tool-runaway-guard (2026-12-03, Result): "Implemented immediate zero-tool EMS on non-final, non-coalesced live usage at the configured native fallback ceiling." — bearing: supports
- 2e90ed4a (2026-11-28, commit): "Important fix (harness_switch.go, compaction.go): extend Invariant 3 loop-state reset to clear retired-process host state" — bearing: supports
- a990c0c0 (2026-12-16, commit): "Use the existing Hub slot index and lock to select the prior profile. Keep root-local opt-out tracking and reuse the graceful drain path so active children stay connected." — bearing: constrains
- 3602fde7 (2026-12-15, commit): "On LRU tail eviction in evictShardBucketTailLocked, set inst.draining = true and unindex without calling Close() or stopping siblings" — bearing: supports

## Route Facts

| fact | allowed values (write one in value column) | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent pirpc_mapper.go pirpc_process.go runner_events_process.go child_mail.go plus pishard/process.go and holderhub/shards.go |
| scope.surface | cross-module | wsagent mapper and runner across pishard virtualProcess and holderhub DrainShards boundaries |
| scope.new_public_symbol | unknown | ticket names only unexported degenerationDetector; emitted event and status symbol names are unspecified |
| scope.new_type_contract | yes | degenerationDetector trigger metadata kind bytes sample and degeneration event fields |
| scope.test_surface | new-files | new detector unit fixtures and runner plus shard integration tests |
| complexity.reuse_points | confirmed | existing pirpcMapper shared by shards pishard virtualProcess close seam and Hub.DrainShards |
| complexity.side_effect_risk | high | aborts turns and tears down vchild sessions on shared shard hosts where a wrong seam harms siblings |
| risk.correctness | high | streaming detector thresholds and 3-step teardown ladder can misclassify output or abort healthy turns |
| risk.fit | moderate | reuses existing mapper pishard close and drain seams with retry lifecycle and L3 expiry settled in Decisions 5482 and 5502; integration crosses mapper runner and shard ownership boundaries |
| risk.test | high | requires race-safe shared shard sibling integration and deterministic timeout grace tests |
| risk.security_or_contract | moderate | T0 transparent with no MCP or store schema change while parent-facing degeneration_aborted copy is shipped surface |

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
   - Reset detector state on `tool_execution_start` (`:307-308`), `message_end` (`:305-306`), and `turn_end` (`:311-315`), and track whether any tool execution has occurred in the current turn.
   - Emit a dedicated degeneration event on trip and stop appending runaway bytes into `replyBuf`. Apply Decision (5483): replace failed-attempt output in conversation view/transcript history with the short marker, exclude it from retry model context, and retain the <=128-byte sanitized sample only in parent diagnostics.

3. **Runner-side sibling-safe 3-step abort & safe 1-retry (`runner_events_process.go`, `pirpc_process.go`, `child_mail.go`, Pi shard host/adapter):**
   - On degeneration event, execute the 3-step ladder:
     - L1: `vchild` `{"type":"abort"}` with a 3-second deadline (distinct from general `pirpcRequestTimeout = 30s` at `pirpc_process.go:23-24,376`).
     - L2: On L1 timeout/error, close ONLY the offending `vchild` session via the landed `pishard` seam `virtualProcess.Close()`/`SignalTree` (`agents-plugin-tool/internal/pishard/process.go:67-121`), which sends `{vchild, stream:"close"}`; `pi-mux-host.mjs` `Child.close` aborts/disposes only that session (`agents-plugin-tool/scripts/pi-sdk-poc/pi-mux-host.mjs:133-178`). On dedicated 1:1 non-sharded processes only, L2 maps to `stopProcess("")` OS termination.
     - L3: After the landed one-second virtual-close deadline expires without confirmed disposal (Decision 5502), on shard-host non-response to `vchild` close (pishard `closeExpired` at `agents-plugin-tool/internal/pishard/process.go:124-138` fences admission and calls `Host.SetDrain` -> `Service.EnterDrain`), invoke `Hub.DrainShards(harness, slot, 0)` via `wsholder.ShardHost` (`agents-plugin-tool/internal/holderhub/shards.go:541-596`, `agents-plugin-tool/internal/wsholder/shard.go:14-17`) to force-drain current shards for the slot via `Client.Drain` without killing active siblings; `drainOnly` is a holderhub discovery/retirement flag, not a `DrainShards` parameter.
   - Implement Decisions (5504)/(5505) across the SDK session adapter, independent audit/live transcript capture, and runner completion path. Preserve pre-attempt history via a verified checkpoint/restoration boundary on both retry paths; if restoration cannot be established, suppress retry. Observe abort dispatch through agent_settled with the independent L1 deadline, propagate disposal/expiry evidence, and retain the logical-turn tool-execution latch through late tool starts and settlement.
   - If no tool has executed yet in the turn (read-only turn or pre-tool write turn) and this is the first trip for the turn, perform 1 clean retry using the L1/L2 lifecycle and persistent retry budget in Decision (5482) (following `agy_watchdog.go:602-663`). Otherwise settle the turn with `degeneration_aborted` and report concise diagnostics to the parent via `child_mail.go:21-59`.

4. **Verification:**
   - Verify both L1 same-session and L2 fresh-vchild retry preserve earlier SDK conversation history while excluding failed output; unavailable/failed restoration must abort without retry.
   - Verify marker-only failed output through independent audit and ring transcript reads and live turn-end flush, including an aborted `message_end` carrying partial assistant/thinking output.
   - Verify abort write blocking and an early abort acknowledgement without `agent_settled` still hit the independent three-second L1 deadline; late tool execution start before teardown forbids retry. Verify L2 cleanup-pending/nil-close observations cannot stand in for actual disposal or close-expiry evidence.
   - Unit tests for `degenerationDetector`:
     - Positive fixtures: 4–8 KiB `</parameter>` loop (trips at <= 2–4 KiB), 4–8 KiB Arabic `و` loop (trips within first 8 KiB window), slow-drifting 96 KiB no-tool-progress text/thinking stream.
     - Negative false-positive fixtures: large valid Go source file, large Markdown table, repetitive-key JSON array, multi-language prose, and large multi-tool turn where `tool_execution_start` resets segment counters.
   - Runner + Pi shard integration tests (`go test -race ./internal/wsagent/...` and relevant shard tests):
     - `thinking_delta` loop triggers abort despite not being stored in `replyBuf`.
     - L1 3s timeout escalates to L2 `vchild`-only close while a concurrent sibling `vchild` on the same shared shard completes its turn undisturbed.
     - L3 unresponsive host triggers `DrainShards` without killing healthy siblings.
     - L1 terminal completion permits one same-session retry; L2 confirmed disposal permits one fresh-reservation retry from the clean pre-attempt boundary. Unconfirmed disposal/admission failure settles without retry, no capacity is released early, and mapper/process replacement cannot reset the retry budget.
     - Instrumented stream cancellation confirms the offending HTTP/SSE stream stops after session abort/dispose while a sibling completes; a close acknowledgement alone is insufficient.
     - Pre-tool / `read-only` turn retries once and succeeds; post-tool turn or second consecutive trip aborts immediately without retry and delivers `degeneration_aborted` mail to parent without 100 KB+ bloat. Assert the conversation/transcript contains only the truncation marker for the failed output, retry model context contains none of its repeated bytes, and the bounded sanitized sample appears only in parent diagnostics. Cover ANSI/control stripping, whitespace collapse, invalid UTF-8 replacement, and multibyte-safe <=128-byte truncation per Decision (5503). Assert L3 follows the existing one-second close deadline, not the immediate pending-cleanup error, using the fake clock.

### Result (00f642ca1d) - 2026-12-18

- Added an 8 KiB streaming detector for text and thinking. Repetition, broken closing tags and the 96 KiB no-progress limit trip the same recovery path. Mapper and independent audit capture replace failed output with `[degeneration_aborted: output truncated]` in live, ring and stored transcripts. Only parent diagnostics receive the sanitized sample of up to 128 bytes.
- The runner starts a three-second deadline before dispatching abort and requires settlement. A missed deadline closes only the affected virtual child or stops its dedicated process. Only confirmed expiry of the existing one-second virtual close triggers a slot drain. Tests exercise a blocked write, early acknowledgement, pending cleanup, late tools, retained capacity and healthy sibling completion.
- One pre-tool retry requires verified SDK checkpoint restoration, unchanged input and current ownership. L1 reuses the settled session. L2 requires confirmed disposal and fresh admission. Retry state survives process replacement. Private silent workers can restore on L1 and fail through their private receipt after dedicated teardown because they have no persistent session.
- T0. Legacy holder stops keep their existing semantics. The new client checks the shard feature before requesting disposal evidence (`internal/wsholdergo/client.go:400-421`, `server_transport.go:422,612`). Missing SDK checkpoint evidence suppresses retry (`scripts/pi-sdk-poc/rpc-session.mjs:145-169`, `internal/wsagent/pirpc_degeneration_process.go:67-83,135-149`). No MCP or persisted schema changes.

#### Verification

- Rebuilt the Pi SDK bundle. Offline `node scripts/pi-sdk-poc/verify.mjs` passed on Node 25.9.0 and Electron 45.3.2. The loopback provider observed SSE and socket close, an unaffected sibling and clean retry context with earlier history for L1 and L2 across text and thinking. `python3 scripts/generate-package-assets.py --check` and `git diff --check` passed.
- `GOOS=windows go vet ./...`, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `TestJSTestwaitRatchet`, holder/shard package race tests and five `GOMAXPROCS=2` race repetitions of `Degeneration|ShardDisposal` passed.
- `go test -race -count=1 -parallel 4 -timeout 30m ./internal/wsagent/...` passed at `1576398a07` after correcting the harness-name guard. Both full runs at `00f642ca1d` failed solely in unrelated fixtures when macOS Git subprocesses crashed during `rev-parse`. The first three fixtures passed in isolation and in the second run. The second run's only failure, `TestInboxChangedWakesParkedChildAndRacesWithMaybePark`, passed in isolation with `-race -parallel 1 -count=3` using Command Line Tools Git. No data races were reported. Three failed full runs including the initial guard run emitted two expected capped-audit warnings each (six total).
- At `00f642ca1d`, `go test -race -count=1 -parallel 1 -timeout 20m -run '(?i)Degeneration|ShardDisposal|PiRPC|PiShard|PiSDK|^TestPi|Holder|Runner|Mapper|Audit' ./internal/wsagent/...` passed (226.708 s, zero warnings). The parallel selection had hit a Git subprocess crash in `TestShardWorkerHolderMatchesTokenAndIdentity`, which also passed three isolated race repetitions.
- Full correctness, fit, test and performance review covered `c64aacd339..1576398a07` and the repair range `1576398a07..00f642ca1d`. The sole Important finding concerned the silent router missing the trip. The actor integration and regression tests in `810ea92b33` and `00f642ca1d` closed it. No Critical or Important findings remain. Five minor fit notes concern timer injection, marker lookahead, dialog handling, unused constants and guarded duplicate trip dispatch.
