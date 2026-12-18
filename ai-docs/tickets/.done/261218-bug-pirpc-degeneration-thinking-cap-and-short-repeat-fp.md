---
title: "pi-rpc 퇴행 감지 추론 상한 상향 및 단주기 반복 오탐 수정"
blocked-by:
  - 261216-feat-pirpc-output-degeneration-circuit-breaker
related:
  261216-feat-pirpc-output-degeneration-circuit-breaker: completed predecessor; original degeneration detector contract (L39 short-period repetition, L41 96 KiB no-tool-progress cap)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e7ea7709efa73836
sage-review-completeness-reviewed: e7ea7709efa73836
completed: 2026-12-18
---

# Fix pi-rpc degeneration thinking cap and short-period repetition false positives

## Background

The streaming output-degeneration circuit breaker landed in
`261216-feat-pirpc-output-degeneration-circuit-breaker` (completed
2026-12-18) and inspects both `text_delta` and `thinking_delta` payloads through
one shared deterministic detector implementation with separate per-stream
instances (`agents-plugin-tool/internal/wsagent/pirpc_degeneration.go#L32-L64`).

Two thresholds from that original contract
(predecessor L39 and L41) now cause confirmed false-positive aborts on healthy
`pi-rpc` DeepSeek reasoning turns:

- **Owner-reported live operational pain (not independently corroborated by a
  tracked log artifact):** 4 false-positive aborts on healthy
  `pi-rpc` DeepSeek reasoning turns — 3 on Home Mac Core Holder Child 1 and 1
  on Office PC at 10:09 KST during coherent CSS planning at 98,304 bytes
  (96 KiB).
- **H1 — shared 96 KiB no-tool-progress cap:** `degeneration_detector.go`
  defines a single `degenerationNoProgressMax = 96 * 1024` that applies to both
  stream types because `degenerationSegments` (`pirpc_degeneration.go`) owns two
  `degenerationDetector` instances with identical limits. A healthy, long
  reasoning turn in `thinking_delta` therefore aborts at 96 KiB even though no
  tool progress cap violation has occurred.
- **H2 — short-period 32-byte repetition:** `degenerationMinRepeats = 32` and
  the `repRun[p] >= (degenerationMinRepeats-1)*p` check in
  `degeneration_detector.go` trip on any consecutive pattern of period `p=1..64`
  repeated 32 times. For `p<=4` this fires after only 32–128 matched bytes, so
  legitimate repeated whitespace or punctuation runs — markdown table
  separators (`----` rows of 32+ chars), code banners (`====`), 32+ alignment
  spaces, box-drawing runs (`─`), and hex zero padding — trip the repetition
  signal.

Evidence in the landed implementation and tests (source anchors; line hints,
verify before editing):

- `agents-plugin-tool/internal/wsagent/degeneration_detector.go`: constants at
  L6-26 (`degenerationNoProgressMax = 96 * 1024` at L16,
  `degenerationMinRepeats = 32` at L12, `degenerationMaxShortPeriod = 64` at
  L11); short-period trip at L107-116; broken-tool-tag check at L118-139;
  entropy-collapse/compression scan at L141-145 and L175-238; shared no-progress
  cap at L147-149; signal enum at L28-L32 emits `repetition`,
  `entropy_collapse`, `broken_tool_tag`, and `no_tool_progress`.
- `agents-plugin-tool/internal/wsagent/pirpc_degeneration.go`:
  `degenerationSegments` keeps independent `text` and `thinking` detectors and
  routes `text_delta`/`text_end` vs `thinking_delta`; both mapper and audit use
  this helper.
- `agents-plugin-tool/internal/wsagent/degeneration_detector_test.go`: L101
  locks the 96 KiB `no_tool_progress` cap; L50-78 asserts the 32-repeat trip for
  every period `p=1..64`; L124-151 negative fixtures cover Go source, Markdown
  table rows, JSON, multi-script prose, isolated tags, one duplicated span, and
  31 repeats of a 64-byte pattern, but lack markdown separator/banner/alignment,
  box-drawing, hex-zero-padding, and >96 KiB healthy-thinking fixtures.
- `agents-plugin-tool/internal/wsagent/pirpc_degeneration_audit_test.go`:
  L26-33 parity payloads feed the same 96 KiB "hard cap" through `text_delta`,
  `thinking_delta`, and `text_end`; this must become per-stream-cap parity.
- `agents-plugin-tool/internal/wsagent/pirpc_degeneration_mapper_test.go`:
  L54-78 expect 64-byte trips for `p=1` (`و`) and `p=2` (`ab`) repetition if
  the short-period threshold changes.
- Segment reset boundaries live in `pirpc_mapper.go` (`agent_start`, assistant
  `message_start`, `message_end`, `tool_execution_start`, `turn_end`) and
  `audit_pirpc.go` (`agent_start`, assistant `message_start`, `message_end`,
  `tool_execution_start`, `turn_end`); both adapters must remain aligned.

## Decisions

- **(5866) — Confirmed by Owner 2026-12-18 (supersedes predecessor
  `261216-feat-pirpc-output-degeneration-circuit-breaker` L41):** Split the
  `no_tool_progress` byte cap by stream type:
  - `text_delta` keeps `96 KiB` (`98,304` bytes).
  - The `thinking_delta` no-progress cap must be selected within the
    Owner-approved range `512 KiB` (`524,288` bytes) through `1 MiB`
    (`1,048,576` bytes); the concrete default is settled technically in (5875).
  - Repetition, entropy-collapse (`4–8 KiB`), and broken-tool-tag (`2 KiB`)
    detectors remain active on `thinking_delta`. Entropy-collapse and
    broken-tool-tag thresholds remain unchanged; the short-period repetition
    change in (5867) applies to both stream types.
  - Config-knob exposure is out of scope for this fast fix (deferred): no new
    config setting, so compatibility stays clean T0 with no cross-version config
    manifest churn.
- **(5867) — Confirmed by Owner 2026-12-18 (supersedes predecessor
  `261216-feat-pirpc-output-degeneration-circuit-breaker` L39):** Bundle the
  short-period (`p=1..4`) 32-byte consecutive repetition false-positive fix into
  this ticket:
  - Legitimate repeated whitespace/punctuation runs — `----` markdown table
    separators >=32 chars, `====` code banners, 32+ alignment spaces, `─`
    box-drawing runs, and hex zero padding — must NOT trip the
    `repetition` signal for these short-period runs.
  - Real token/word-loop repetition must remain detected.
  - Owner-cited acceptable approaches: require `>= 256` matched bytes for short
    periods `p<=4` and/or exempt pure whitespace/punctuation-only runs, while
    preserving real token/word-loop catches. (Exact implementation mechanism may
    be settled as a technical detail by `ticket-handler` without changing this
    outcome contract.)
  - Add realistic-corpus non-false-positive regression tests covering markdown
    tables with separator rows, code banners, alignment indentation,
    box-drawing, and >96 KiB healthy thinking turns.

- **(5875) — Technical, auto-confirmed from fact-populator decision gap:** Select
  `1 MiB` (`1,048,576` bytes) as the fixed thinking no-progress cap within the
  Owner-approved range in (5866). Choose `1 MiB` over `512 KiB` to provide more
  headroom for coherent long reasoning while retaining a finite byte bound and
  the unchanged entropy/broken-tag safeguards plus the corrected repetition
  detector. Evidence does not establish an optimal cap; this is a bounded
  default, not a claim that all healthy thinking fits below it.
  Rejected: `512 KiB`, which gives less headroom within the already-approved range.

- **(5876) — Technical, auto-confirmed from design autonomous issue:** Apply the
  short-period false-positive correction to equivalent longer periods of the
  same run, not only counters for `p=1..4`. Preserve detection for genuinely
  longer fundamental periods. Rejected: modifying only `p=1..4` counters, since
  160 dashes can still trip via `p=5`, and 64 box-drawing `─` characters can
  trip via `p=6` at 192 bytes. A whitespace/punctuation classifier alone is
  insufficient for `=`, `─`, and hex-zero padding. This refines (5867) without
  changing the approved outcome; the exact bounded streaming mechanism is
  implementation detail.

## Constraints

- **Compatibility tier: T0 (transparent).** No MCP tool or argument schema,
  `/mcp` hello, shared store shape, tracker event type, or config/rsrc manifest
  field changes; patch-safe per `ai-docs/manuals/release-compatibility.md`.
  Config-knob exposure for the split caps is deferred/out of scope.
- **Manuals for touched paths (`AGENTS.md` Implementation Conventions):**
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`): new or modified Go
    tests must use unified `internal/wstestutil` wait primitives and the 3-class
    escape taxonomy; no raw sleeps/timers; keep edits to the existing
    deterministic synchronous detector tests where possible.
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`):
    T0 compatibility boundary above.
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`): detector state must
    stay bounded O(1) per segment with zero hot-path allocations and no new file
    I/O; preserve the hot-stream allocation test.
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`): if
    any emitted marker/diagnostic text is touched (expected not required), it
    must not leak repository-only paths, ticket stems, or commit hashes.
  - `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`): not
    triggered because no MCP tool surface or `internal/mcp/` code changes.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Mapper/audit parity:** `pirpcMapper` and `pirpcAudit` own independent
  `degenerationSegments` values but must stay behaviorally identical across
  `text_delta`, `thinking_delta`, `text_end`, and every segment-reset boundary
  in `pirpc_mapper.go` and `audit_pirpc.go`. The per-stream cap change and
  short-period fix must not introduce mapper/audit divergence.
- **Preserve existing detector contracts:** broken tool-tag early trip at 2 KiB,
  entropy-collapse/compression detection over the 4–8 KiB windows, segment
  reset semantics, latched-trip suppression, and sibling-safe abort ladder
  behavior remain unchanged.
- Implementation is confined to `degeneration_detector.go`,
  `pirpc_degeneration.go`, and the existing degeneration tests in `wsagent`;
  non-`wsagent` adapters remain out of scope.

## Prior Decisions

- 261216-feat-pirpc-output-degeneration-circuit-breaker (2026-12-18, Result): "Added an 8 KiB streaming detector for text and thinking. Repetition, broken closing tags and the 96 KiB no-progress limit trip the same recovery path." — bearing: constrains
- 545e8da1 (2026-12-18, commit): "Kept streaming Feed path allocation-free and bounded; rejected refusing sequence length limits or lenient single-match compression thresholds because they caused the reported false positives" — bearing: constrains

## Route Facts

| fact | allowed values (write one in `value` column) | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/degeneration_detector.go pirpc_degeneration.go degeneration_detector_test.go pirpc_degeneration_audit_test.go pirpc_degeneration_mapper_test.go |
| scope.surface | internal | unexported degenerationDetector and degenerationTrip remain package-private |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | existing degenerationDetector and degenerationTrip signatures remain the contract |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/degeneration_detector_test.go pirpc_degeneration_audit_test.go pirpc_degeneration_mapper_test.go |
| complexity.reuse_points | confirmed | degenerationSegments shared helper used by mapper and audit plus existing detector tests |
| complexity.side_effect_risk | moderate | threshold errors can abort healthy turns or retain runaway turns without new external side effects |
| risk.correctness | high | short-period and cap changes can cause false aborts or miss loops across chunk boundaries |
| risk.fit | moderate | changes must preserve shared mapper audit detector reset and parity behavior |
| risk.test | high | fixtures must cover chunk invariance realistic non-FP cases both stream caps and mapper audit parity |
| risk.security_or_contract | moderate | T0 leaves wire and config surfaces unchanged while altering the internal abort trigger contract |

## Phases

### Phase 1: Split thinking no-progress cap and fix short-period repetition false positives

Implement the owner-confirmed contract from (5866) and (5867) in the
`wsagent` degeneration detector and tests.

**Required behavior:**

1. **Per-stream no-tool-progress cap (5866):**
   - `text_delta` (and its `text_end` fallback) trips `no_tool_progress` at
     `96 KiB` (`98,304` bytes) of continuous single-segment output with no
     tool/turn progress, matching the predecessor contract.
   - `thinking_delta` trips `no_tool_progress` at `1 MiB` (`1,048,576` bytes),
     the concrete default settled in (5875).
   - No trip occurs below the selected cap for non-repeating, non-collapsing,
     non-broken-tag healthy thinking.
   - Repetition, entropy-collapse (`4–8 KiB`), and broken-tool-tag (`2 KiB`)
     signals continue to run on `thinking_delta`. Entropy-collapse and
     broken-tool-tag thresholds remain unchanged; short-period repetition
     follows (5867) and continues to trip genuinely degenerating
     `thinking_delta` turns.
   - Keep config-knob exposure out of scope (deferred); do not modify config
     manifests or MCP tool schemas.
   - Keep mapper and audit segment state/limits aligned through the shared
     `degenerationSegments` helper and existing reset boundaries.

2. **Short-period repetition false-positive fix (5867):**
   - Make legitimate repeated whitespace/punctuation runs with `p=1..4` and
     32+ repeated bytes (e.g., `----` markdown table separator rows >=32 chars,
     `====` code banners, 32+ alignment spaces, `─` box-drawing runs, hex zero
     padding) not trip the `repetition` signal.
   - Preserve real token/word-loop detection (e.g., repeated Arabic `و`,
     repeated `ab`-style short tokens beyond the agreed threshold, longer
     periods `p=5..64` unchanged unless required by the chosen threshold
     mechanism) and keep broken-tool-tag and entropy-collapse behavior intact.
   - Apply (5876) across equivalent periods of the same short-period run;
     changing only `p=1..4` counters must not leave alias-period false positives.
     Preserve detection for genuinely longer fundamental periods.
   - Preserve chunk-boundary invariance (same trip signal and byte offset across
     arbitrary chunk splits) and zero hot-path allocations.
   - Update existing tests and fixtures that hard-code the old 64-byte
     short-period trip or the shared 96 KiB cap so they assert the settled
     per-stream and short-period contracts.

**Deferred scope:** config-knob exposure for the split caps, new degeneration
signals, abort-ladder changes, and non-`wsagent` adapters.

**Verification boundary:** focused `internal/wsagent` detector, mapper, audit,
and fixture degeneration tests; no live-provider or network verification.

### Result (deb853b607) - 2026-12-18

- Landed the per-stream policy and short-period correction in `0c1c8bbfc2`
  after the policy spine `9a11a58855`. Text and `text_end` retain the 98,304-byte
  cap; thinking uses 1,048,576 bytes through the shared segment helper, including
  zero-value use and every reset boundary.
- Short fundamental periods require 256 matched bytes (first trip at
  `256 + period` bytes). Longer-period aliases cannot bypass that floor;
  genuine fundamental periods 5–64 retain the 32-repeat threshold. Entropy,
  broken-tag, latch, and recovery behavior stay intact.
- Regression coverage in `deb853b607` includes realistic separator/banner,
  alignment, box-drawing, zero-padding, 192 KiB healthy prose/code thinking,
  exact cap boundaries, arbitrary byte chunks, reset persistence, mapper/audit
  parity, and the allocation-free hot stream. Review repair `efbb7ce674`
  pins the numeric threshold oracles independently of production constants.
- Verification at `efbb7ce674` (commands run from `agents-plugin-tool/`):
  - `env -u WS_MCP_NAMESPACE go test -race ./internal/wsagent -run Degeneration -count=1`:
    exit 0, PASS, 41.605s; zero warnings.
  - `env -u WS_MCP_NAMESPACE go test ./internal/wstestutil -run "^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$" -count=1`:
    exit 0, PASS, 3.916s; zero warnings.
  - Focused changed-boundary tests, compile-only package check, formatting,
    and diff hygiene passed; zero warnings. Hot-stream allocation assertion
    remains zero.
- Review scope: **full**. Round 1 correctness, fit, test, and performance
  covered `9fde3f7eecbeaf230cb37d928d278e3bd4582a30..deb853b60744b30c4e6feb84367e735a9faa5f37`.
  No Critical or Important findings. The single Minor (numeric test-oracle
  independence) was fixed; a fresh Round 2 test reviewer cleared
  `deb853b60744b30c4e6feb84367e735a9faa5f37..efbb7ce67484d7fe1eaf27cda1c787a547a7d643`.
  Combined source coverage is through `efbb7ce67484d7fe1eaf27cda1c787a547a7d643`;
  no unresolved findings.
- Decisions: T0, no wire/config/store changes. Used Codex implementation/test
  leaves because the live daemon still contains the old detector; no daemon
  replacement or live-provider verification was needed. Clarified the stale
  ticket-drafting-only constraint to match the approved implementation phase.
- Omitted: live-provider/network checks and broad unrelated suites, per the
  ticket's focused verification boundary. Config knobs remain deferred.

## Verification

Run from `agents-plugin-tool/`; keep tests deterministic, chunk-invariant, and
compliant with `ai-docs/manuals/testing.md` (no raw `time.Sleep`/timers; use
`wstestutil.Wait`/`WaitSignal`/`WaitContext`/`WaitDeadline` for any asynchronous
assertion):

1. **Primary unit suite:**
   - `go test -race ./internal/wsagent -run Degeneration -count=1`
   - Confirm zero allocations in the hot-stream detector test and parity across
     mapper, audit, and detector only-trip samples.

2. **Realistic-corpus non-false-positive cases (negative fixtures):**
   - Markdown tables with separator rows (`----` / `| --- |` rows of 32+ chars).
   - Code banners (`====` runs) and 32+ alignment spaces.
   - Box-drawing runs (`─`) and hex zero padding. Include 160 dashes (which
     previously trip via `p=5`) and 64 `─` characters (192 UTF-8 bytes, which
     previously trip via `p=6`); both must remain untripped across chunk splits.
     Include `=` and `0` runs to prevent relying only on a whitespace/punctuation
     classification that misses these realistic cases.
   - Healthy thinking turns above `96 KiB` and below the selected thinking cap
     (non-repeating prose/code, e.g., 128–256 KiB) that must NOT trip
     `no_tool_progress`, repetition, or entropy collapse; also assert healthy
     `text_delta` remains capped at 96 KiB.
   - Run each fixture across multiple chunk sizes (including 1-byte and whole
     payload) and both `text_delta` and `thinking_delta` where applicable.

3. **Positive regression cases (must still trip):**
   - Real runaway repetition in `thinking_delta` and `text_delta` (e.g.,
     repeated Arabic conjunction / token loop) still trips `repetition`.
   - Entropy collapse (`4 KiB` low-entropy window and sustained compression
     pattern) still trips `entropy_collapse`.
   - Repeated broken tool-call closing tags (`</parameter>`, etc.) still trip
     `broken_tool_tag` (and `repetition` where applicable).
   - `text_delta` non-repeating output still trips `no_tool_progress` at
     98,304 bytes.
   - `thinking_delta` non-repeating output trips `no_tool_progress` at the
     selected cap of 1,048,576 bytes and does not trip below it.
   - `text_end` fallback and mapper/audit threshold parity tests updated for
     the per-stream caps.

4. **Guardrail tests:** run any focused repository test-wait/static guard tests
   covering newly modified Go tests (e.g., the testwait ratchet and Windows
   static guards touched by new test code) and resolve warnings.
