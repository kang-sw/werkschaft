---
title: "옵트인 Codex 샤드 레닥션 시 steer 수락 상관관계 복구"
related:
  261214-feat-codex-app-server-multiplexer: "Sweep 30 SW30-1 follow-up repair"
---

# Fix redacted steer acceptance correlation on opt-in Codex shards

## Background

Immediate Sweep 30 (`814a4c21..404a79fe`, finding `SW30-1` Important) surfaced a correctness regression introduced by `261214-feat-codex-app-server-multiplexer` (`2dbe57d48d58`).

When a parent steers an active worker running on an opted-in Codex shard (`codex.app_server_multiplexer=true`, default `false`) with an instruction containing text matched by `codexshard` privacy redaction (for example, `Check the fixture Authorization: Bearer example-token`), the accepted instruction can execute a second time as a separate turn after normal turn completion:

1. The runner journals `steeredReport{Text: originalText, Seq: seq}` and writes `turn/steer` verbatim (`internal/wsagent/children.go`, `internal/wsagent/codex.go`).
2. On the return path, `codexshard` `router.fromHost` scrubs every host frame via `privacy.scrub` before routing or buffering into the holder ring (`internal/codexshard/router.go`, `internal/codexshard/wire.go`), altering the nested `item/started` `userMessage` text.
3. The Codex mapper counts the successful control reply (`SteerAnswer`) while emitting the scrubbed text in `Event.UserTaken` (`internal/wsagent/codex_mapper.go`).
4. `steerTaken` checks exact string equality `s.Text == text` (`internal/wsagent/children.go`), which fails against the scrubbed echo and leaves the accepted entry in `c.steered`.
5. At normal turn completion, `unsteer` sees `Seq <= steerAnswers`, requeues the already-accepted original text back into `Reports`, and `kick()` wakes the worker for a duplicate turn (`internal/wsagent/runner_events.go`, `internal/wsagent/children.go`, `internal/wsagent/runner_conv_input.go`).

Dedicated Codex workers are unaffected. Existing tests missed this combination because `router_test.go` uses a shell-variable fixture (`$TOKEN`) exempted by `embeddedBearer` and `codex_shard_integration_test.go` uses a fake holder echoing unmodified prose.

## Decisions

All technical and announced decisions below are auto-confirmed under Owner standing directives for low-risk routine review-sweep repairs (`pref.low-risk-autonomy-ci-soak-and-sweeps`, `pref.ticket-settlement-autonomy`) and `AGENTS.md` Approval Protocol (bug fixes preserving existing semantics).

- **Pre-mask identity tagging in `internal/codexshard` before redaction (Auto-confirmed technical)**:
  - Before `privacy.scrub(m)` runs in `router.fromHost`, detect `item/started` notifications whose item is a `userMessage`, join its text parts using the exact same joining rule as `internal/wsagent/codex_mapper.go`, and compute an opaque domain-prefixed SHA-256 hex digest via a shared helper in `internal/codexshard` (imported by `internal/wsagent` so both sides share one canonical join/digest implementation):
    ```text
    wsPreMaskID = hex(sha256("ws-codexshard-premask-v1:" + joinedUserMessageText))
    ```
  - Run `privacy.scrub(m)` unchanged so credentials and matched bearer fixtures remain fully scrubbed in forwarded frames and the holder ring.
  - Attach the computed digest as an additive optional private JSON field on the forwarded `item/started` notification `params`:
    ```json
    {
      "method": "item/started",
      "params": {
        "turnId": "...",
        "item": { "type": "userMessage", "...": "..." },
        "wsPreMaskID": "<64-hex-sha256>"
      }
    }
    ```
- **Runner-side acceptance matching with legacy exact-text fallback (Auto-confirmed technical)**:
  - In `internal/wsagent/codex_mapper.go`, parse optional `wsPreMaskID` from `item/started` params and attach it to a new unexported field on `Event` alongside `UserTaken` (`internal/wsagent/backend.go`).
  - Pass that identity through `internal/wsagent/runner_events.go` into `children.go:steerTaken`.
  - Match pending `steeredReport` entries by exact text (`s.Text == text`) **or** (when the pre-mask identity is non-empty) by matching `PreMaskID(s.Text) == preMaskID`, removing one matching entry per echo. When `wsPreMaskID` is absent (dedicated Codex or older holder), fall back to exact-text matching unchanged.
  - Distinct instructions that redact to identical masked text (for example, `Bearer token-A` vs `Bearer token-B`) produce distinct `wsPreMaskID` digests and remain distinguishable when multiple steers are in flight.
  - Keep turn scoping (`p.TurnID == m.turnID`), steer refusal handling (`SteerAnswer`), and daemon reattach/replay behavior intact (the holder router tags lines before ring buffering and the runner restores `c.steered` from persisted `Record.Steered`).
- **Compatibility Tier — T0 transparent (Auto-confirmed announced)**:
  - Cross-version surface touched: internal holder-to-daemon forwarded `item/started` JSON notification `params` only (`wsPreMaskID` optional additive field).
  - No Codex app-server wire protocol change, no `/mcp` hello change, no persisted `Record` on-disk schema change, no MCP tool/argument change, and no config manifest change.
  - Old daemon + new holder: `codex_mapper.go` unmarshals `params` into a Go struct without `DisallowUnknownFields`, ignoring unknown `wsPreMaskID` and keeping existing exact-text matching (`internal/wsagent/codex_mapper.go`).
  - New daemon + old holder: `wsPreMaskID` is empty, so `steerTaken` falls back to existing exact-text matching (`internal/wsagent/children.go`).
  - Reopening/reattaching with the new daemon reads the tagged ring line and matches persisted `Record.Steered` cleanly. Verdict: **T0 transparent** (patch-eligible).
- **Rejected alternatives**:
  - *Exempting `userMessage` text from `privacy.scrub`*: rejected because raw credentials would enter the holder ring and forwarded logs, violating `261214-feat-codex-app-server-multiplexer` privacy redaction guarantees.
  - *Repurposing Codex protocol `clientId` or `item.id`*: rejected because no observed fixture confirms Codex app-server echoes client-supplied `clientId` on `userMessage` items (`clientId: null` in `testdata/codex-0.160.0-hosted-lead.jsonl`) and overloading protocol fields risks upstream drift.
  - *Mapper-side in-memory hash-to-text map seeded from `Steer` + `RecoveredSteers`*: rejected because it duplicates mutable prompt text state across reattach boundaries whereas runner-side digest matching keeps persisted `Record.Steered` as the single source of truth.
  - *Holder-scoped keyed HMAC*: rejected because the holder ring and persisted `Record.Steered` already live under the same local user boundary, and an unkeyed domain-prefixed SHA-256 over the full joined prompt guarantees deterministic cross-restart replay correlation without introducing a new shared-key synchronization surface.

## Constraints

- Implementation conventions for `agents-plugin-tool/internal/`:
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
- **No unsupervised multiplexer activation (`rule.no-unsupervised-multiplexer-activation`)**: keep `codex.app_server_multiplexer` default `false` and never enable live multiplexing in tests, config, or local runs. All verification must use synthetic/in-process router-to-runner tests.
- **Unified test wait criteria (`rule.unified-test-wait-criteria`)**: all new or modified Go tests must use `wstestutil.Wait*` / causal barriers; no raw `time.Sleep`, `time.After`, or unbaselined waits.
- **Minimal `runner_events.go` footprint**: keep the `internal/wsagent/runner_events.go` edit to the minimal `ev.UserTaken` dispatch line to avoid conflicts with concurrent `internal/wsagent/` work (`261215-fix-turn-aborted-interrupted-and-replay-boundary`).
- **Out of scope**: Sweep 30 Minor follow-ups (`SW30-2`..`SW30-10`, `PI-FIT-02`) are explicitly deferred from this ticket.

## Phases

### Phase 1: Pre-Mask Identity Correlation and End-to-End Router-to-Runner Verification

Implement pre-mask SHA-256 identity tagging in `internal/codexshard` and runner-side acceptance matching in `internal/wsagent`, preserving full redaction and proving one-turn delivery end-to-end across the real router and runner.

- **Router pre-mask tagging (`internal/codexshard`)**:
  - Add a shared canonical join + domain-prefixed SHA-256 helper (e.g. `UserMessagePreMaskID`) used by both `codexshard` and `wsagent`.
  - In `router.fromHost`, compute `wsPreMaskID` from the pre-scrub `item/started` `userMessage` content before `r.privacy.scrub(m)`, scrub the frame completely as before, and attach `wsPreMaskID` onto the scrubbed `params` before buffering/forwarding.
  - Handle non-`userMessage` items and non-`item/started` frames with zero overhead or mutation.
- **Mapper and runner matching (`internal/wsagent`)**:
  - Parse optional `wsPreMaskID` in `codex_mapper.go`, thread it through an unexported field on `Event` (`backend.go`) and `runner_events.go` into `children.go:steerTaken`.
  - Update `steerTaken` to match by exact text or matching pre-mask digest of `s.Text`, removing one matching entry per echo while preserving exact-text fallback when `wsPreMaskID` is absent.
  - Ensure distinct instructions that redact to identical masked text remain distinguishable when multiple steers are queued/in flight, and verify turn scoping (`p.TurnID == m.turnID`), steer refusals, and reattach/replay recovery.
- **Verification**:
  - `internal/codexshard/router_test.go`: exercise a real bearer fixture matched by `embeddedBearer` (not exempted `$TOKEN` or unredacted prose), asserting (1) forwarded and buffered frames contain zero raw credential bytes, (2) `wsPreMaskID` matches the pre-mask digest, and (3) two distinct bearer instructions that redact identically produce distinct `wsPreMaskID` values.
  - `internal/wsagent` mapper unit tests: verify `wsPreMaskID` parsing and clean T0 fallback when `wsPreMaskID` is omitted.
  - True router-to-runner synthetic integration test (exercising the real `codexshard` router scrub+tag pipeline through `wsagent` `codex_mapper`, `steerTaken`, and turn completion `unsteer`/`kick`, not a fake unmodified echo):
    1. Steer an active opt-in shard worker with `Check the fixture Authorization: Bearer example-token`; assert one turn execution, zero duplicate wake after completion, zero pending `Steered`, zero requeued `Reports`, and zero raw `example-token` bytes in the holder ring/frames.
    2. Steer with two distinct bearer instructions that redact to identical masked text (e.g. `Authorization: Bearer token-alpha` and `Authorization: Bearer token-beta`); assert both correlate distinctly and each executes exactly once without cross-clearing or requeuing.
    3. Verify daemon reattach/replay correlation using a scrubbed+tagged ring frame against restored `Record.Steered`.
  - Run `go test -race -count=1 ./internal/codexshard/... ./internal/wsagent/...` (via `exec.locked`) plus `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
