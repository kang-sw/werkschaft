---
title: "옵트인 Codex 샤드 레닥션 시 steer 수락 상관관계 복구"
related:
  261214-feat-codex-app-server-multiplexer: "Sweep 30 SW30-1 follow-up repair"
  261215-fix-turn-aborted-interrupted-and-replay-boundary: "Concurrent runner_events.go settlement work, independent of UserTaken dispatch"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 1314946f360f901d
completed: 2026-12-17
---

# Fix redacted steer acceptance correlation on opt-in Codex shards

## Background

Source paths beginning with `internal/` are relative to `agents-plugin-tool/`; the capture fixture is under `agents-plugin-tool/internal/wsagent/testdata/`. Source evidence below was checked at `599be89fc6`.

Immediate Sweep 30 (`814a4c21..404a79fe`, finding `SW30-1` Important) surfaced a correctness regression introduced by `261214-feat-codex-app-server-multiplexer` (`2dbe57d48d58`).

When a parent steers an active worker running on an opted-in Codex shard (`codex.app_server_multiplexer=true`, default `false`) with an instruction containing text matched by `codexshard` privacy redaction (for example, `Check the fixture Authorization: Bearer example-token`), the accepted instruction can execute a second time as a separate turn after normal turn completion:

1. The runner journals the prepared `steeredReport.Text` and sends it verbatim via `turn/steer` (`internal/wsagent/queued_mail_steer.go:129-159,191-196`, `internal/wsagent/children.go:583-597`, `internal/wsagent/codex.go:769-784`).
2. On the return path, `codexshard` `router.fromHost` scrubs every host frame via `privacy.scrub` before routing or buffering into the holder ring (`internal/codexshard/router.go#L232-L240`, `internal/codexshard/wire.go#L166-L210`), altering the nested `item/started` `userMessage` text.
3. The Codex mapper counts the successful control reply (`SteerAnswer`) while emitting the scrubbed text in `Event.UserTaken` (`internal/wsagent/codex_mapper.go#L480-L494`, `internal/wsagent/codex_mapper.go#L548-L567`).
4. `steerTaken` checks exact string equality `s.Text == text` (`internal/wsagent/children.go#L662-L700`), which fails against the scrubbed echo and leaves the accepted entry in `c.steered`.
5. At normal turn completion, `unsteer` sees `Seq <= steerAnswers`, requeues the accepted worker entry via `s.requeued()` into `Reports`, and `kick()` wakes the worker for a duplicate turn (`internal/wsagent/runner_events.go#L802-L815`, `internal/wsagent/children.go:725-752,768-804`, `internal/wsagent/runner_conv_input.go:421,446,559,890`).

Dedicated Codex workers are unaffected. Existing tests missed this combination: `TestRouterPrivateMetadataAndPublicText` already checks real bearer masking (`internal/codexshard/router_test.go#L413-L443`), but `TestRouterSteerEchoThroughTurnCompletion` uses a shell-variable fixture (`$TOKEN`) exempted by `embeddedBearer` (`internal/codexshard/router_test.go#L446-L473`), and `TestCodexShardRunnerWorkerSteerEcho` uses a fake holder echoing unmodified prose (`internal/wsagent/codex_shard_integration_test.go#L230-L278`).

## Decisions

The lead confirmed (01) during promotion. The remaining technical and announced decisions follow `pref.low-risk-autonomy-ci-soak-and-sweeps` and `pref.ticket-settlement-autonomy` for this bug fix.

- **Pre-mask identity tagging in `internal/codexshard` before redaction (Auto-confirmed technical)**:
  - Before `privacy.scrub(m)` runs in `router.fromHost`, detect `item/started` notifications whose item is a `userMessage`, join its text parts using the exact same joining rule as `internal/wsagent/codex_mapper.go`, and compute an opaque domain-prefixed SHA-256 hex digest via a shared helper in `internal/codexshard` (imported by `internal/wsagent` so both sides share one canonical join/digest implementation):
    ```text
    wsPreMaskID = hex(sha256("ws-codexshard-premask-v1:" + joinedUserMessageText))
    ```
  - (02) Classify by notification method and item type before doing identity work. Skip text assembly, hashing, tag insertion and identity-related re-encoding for other frames. Rejected: A literal zero-overhead guarantee cannot account for the classification check.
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
  - (01) When `wsPreMaskID` is non-empty, remove only the first pending entry whose `PreMaskID(s.Text)` matches it. A digest miss leaves the queue intact. For an absent or empty tag (dedicated Codex or an older holder), keep the first exact `s.Text == text` match. Each echo consumes at most one entry.
  - Hash the exact UTF-8 bytes of `steeredReport.Text`, including sender legends and ambient directives. Both mail (`queued_mail_steer.go:75-82,134-139,158-159,191-196`) and direct reports (`children.go:588-597`) journal the string passed to `Steer`. `codex.go:731-733,769-783` sends it as a single text part. For the pre-scrub echo, concatenate nonempty `type == "text"` parts in wire order with one LF between them (`codex_mapper.go:557-564`). Preserve spaces, whitespace-only parts, internal line endings and Unicode exactly. Do not trim, normalize, hash JSON encoding, or substitute `Mail` or `Clean`.
  - Distinct instructions that redact to identical masked text (for example, `Authorization: Bearer token-A` vs `Authorization: Bearer token-B`) produce distinct `wsPreMaskID` digests and remain distinguishable when multiple steers are in flight.
  - Keep turn scoping (`p.TurnID == m.turnID`), steer refusal handling (`SteerAnswer`), and daemon reattach/replay behavior intact (the holder router tags lines before ring buffering and the runner restores `c.steered` from persisted `Record.Steered`).
- **Compatibility Tier — T0 transparent (Auto-confirmed announced)**:
  - Cross-version surface touched: internal holder-to-daemon forwarded `item/started` JSON notification `params` only (`wsPreMaskID` optional additive field).
  - No Codex app-server wire protocol change, no `/mcp` hello change, no persisted `Record` on-disk schema change, no MCP tool/argument change, and no config manifest change.
  - Old daemon + new holder: `codex_mapper.go` unmarshals `params` into a Go struct without `DisallowUnknownFields`, ignoring unknown `wsPreMaskID` and keeping existing exact-text matching (`internal/wsagent/codex_mapper.go:287-305,553-565`, `internal/wsagent/children.go:665-668`).
  - New daemon + old holder: `router.fromHost` scrubs and routes without adding a tag (`internal/codexshard/router.go:232-240,304-320`). The new reader uses (01) with an empty ID. Both mixed pairs retain the old redacted-echo limitation.
  - New daemon + new holder: on intact ring replay, match the retained tagged line to the restored pending entry (`internal/wsagent/children.go:807-809`, `internal/wsagent/runner_conversation.go:418`, `internal/wsagent/runner_events.go:366-379`). Reopening cannot reconstruct a missing tag or undo an earlier duplicate. Verdict: **T0 transparent** (patch-eligible).
- **Rejected alternatives**:
  - (01) Rejected: Matching by exact text OR digest on a tagged echo can clear an earlier literal `[redacted]` entry when a later credential-bearing entry produces the same visible text.
  - *Exempting `userMessage` text from `privacy.scrub`*: rejected because raw credentials would enter the holder ring and forwarded logs, violating `261214-feat-codex-app-server-multiplexer` privacy redaction guarantees.
  - *Repurposing Codex protocol `clientId` or `item.id`*: rejected because no observed fixture confirms Codex app-server echoes client-supplied `clientId` on `userMessage` items (`clientId: null` in `testdata/codex-0.160.0-hosted-lead.jsonl`) and overloading protocol fields risks upstream drift.
  - *Mapper-side in-memory hash-to-text map seeded from `Steer` + `RecoveredSteers`*: rejected because it duplicates mutable prompt text state across reattach boundaries whereas runner-side digest matching keeps persisted `Record.Steered` as the single source of truth.
  - *Holder-scoped keyed HMAC*: rejected because the holder ring and persisted `Record.Steered` already live under the same local user boundary, and an unkeyed domain-prefixed SHA-256 over the full joined prompt guarantees deterministic cross-restart replay correlation without introducing a new shared-key synchronization surface.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Keep the `codexshard` import in adapter-owned `codex*.go` code. Common runner files must pass `TestCommonCodeHasNoHarnessNameBranch` without a new allowlist entry (`internal/wsagent/harness_name_scan_test.go:18-49,273-288,599`). Keep untagged recovery callers at `runner_acp_recovery.go:146` and `runner_reattach.go:555` on their existing exact-text semantics.
- **No unsupervised multiplexer activation (`rule.no-unsupervised-multiplexer-activation`)**: keep `codex.app_server_multiplexer` default `false` and never enable live multiplexing in tests, config, or local runs. All verification must use synthetic/in-process router-to-runner tests.
- **Unified test wait criteria (`rule.unified-test-wait-criteria`)**: all new or modified Go tests must use `wstestutil.Wait*` / causal barriers; no raw `time.Sleep`, `time.After`, or unbaselined waits.
- **Minimal `runner_events.go` footprint**: keep the `internal/wsagent/runner_events.go` edit to the minimal `ev.UserTaken` dispatch line to avoid conflicts with concurrent `internal/wsagent/` work (`261215-fix-turn-aborted-interrupted-and-replay-boundary`).
- **Out of scope**: Sweep 30 Minor follow-ups (`SW30-2`..`SW30-10`, `PI-FIT-02`) are explicitly deferred from this ticket.

## Prior Decisions

- 261214-feat-codex-app-server-multiplexer (2026-12-16, Result, 62d5bfac7b and 6b0992741d): Preserve ordinary prose and shell placeholders while masking credentials. The two-file limit applied to that earlier repair. Keep the default off and live activation prohibited without supervision. — bearing: constrains
- aeb85df9d9 (2026-12-16, commit): "Scrub structural headers, embedded credentials and known bearer echoes before virtual output while preserving ordinary prose." — bearing: constrains
- d4192513c2 (2026-12-02, commit): Preserve one-time publication of deferred live events during quiet replay after removing the accepted entry from the journal. — bearing: constrains
- 2834b5d664 (2026-11-20, commit): "Persist worker steers before backend writes so a holder can outlive a daemon between acceptance and acknowledgement." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/codexshard/{router,wire}.go and internal/wsagent/{codex_mapper,backend,runner_events,children}.go plus tests |
| scope.surface | cross-module | Shared codexshard helper imported by wsagent; private holder-to-daemon notification params |
| scope.new_public_symbol | yes | Phase 1 requests exported shared helper such as codexshard.UserMessagePreMaskID |
| scope.new_type_contract | yes | Optional wsPreMaskID notification field and unexported Event identity field |
| scope.test_surface | existing | agents-plugin-tool/internal/codexshard/router_test.go and agents-plugin-tool/internal/wsagent/codex_shard_integration_test.go |
| complexity.reuse_points | confirmed | router.fromHost privacy.scrub, codexMapper.item text join, conv.steerTaken and Record.Steered recovery |
| complexity.side_effect_risk | moderate | Acceptance removal controls requeue, wake, send coverage and inbox acknowledgement |
| risk.correctness | high | Must correlate colliding masked echoes individually across turn completion and replay |
| risk.fit | moderate | Shared join helper and minimal runner_events dispatch must preserve mapper turn guards and concurrent settlement work |
| risk.test | high | Real router-to-runner synthetic tests must cover redaction, refusal, multiple steers and restored journal replay |
| risk.security_or_contract | high | Pre-scrub identity enters forwarded frames and ring while credential redaction and optional-field T0 fallback must hold |

## Phases

### Phase 1: Pre-Mask Identity Correlation and End-to-End Router-to-Runner Verification

Implement pre-mask SHA-256 identity tagging in `internal/codexshard` and runner-side acceptance matching in `internal/wsagent`, preserving full redaction and proving one-turn delivery end-to-end across the real router and runner.

- **Router pre-mask tagging (`internal/codexshard`)**:
  - Add a shared canonical join + domain-prefixed SHA-256 helper (e.g. `UserMessagePreMaskID`) used by both `codexshard` and `wsagent`.
  - In `router.fromHost`, compute `wsPreMaskID` from the pre-scrub `item/started` `userMessage` content before `r.privacy.scrub(m)`, scrub the frame completely as before, and attach `wsPreMaskID` onto the scrubbed `params` before buffering/forwarding.
  - Apply (02) and preserve existing privacy scrubbing and routing for all other frames.
- **Mapper and runner matching (`internal/wsagent`)**:
  - Parse optional `wsPreMaskID` in `codex_mapper.go`, thread it through an unexported field on `Event` (`backend.go`) and `runner_events.go` into `children.go:steerTaken`.
  - Apply (01) in `steerTaken`. Use digest equality alone for non-empty tags and exact text alone otherwise. Keep all acceptance side effects on the single matched entry.
  - Ensure distinct instructions that redact to identical masked text remain distinguishable when multiple steers are queued/in flight, and verify turn scoping (`p.TurnID == m.turnID`), steer refusals, and reattach/replay recovery.
- **Verification**:
  - `internal/codexshard/router_test.go`: exercise a real bearer fixture matched by `embeddedBearer` (not exempted `$TOKEN` or unredacted prose), asserting (1) forwarded and buffered frames contain zero raw credential bytes, (2) `wsPreMaskID` matches the pre-mask digest, and (3) two distinct bearer instructions that redact identically produce distinct `wsPreMaskID` values.
  - Check (02) with a non-user item and a non-start notification. Confirm normal scrubbing and routing, no added tag and no identity work on those paths by code inspection.
  - Verify mapper tag parsing, exact fallback for omitted and empty tags, rejection of stale turns and foreign threads, and existing refusal requeue behavior. A successful control answer alone must never consume a pending steer.
  - True router-to-runner synthetic integration test (exercising the real `codexshard` router scrub+tag pipeline through `wsagent` `codex_mapper`, `steerTaken`, and turn completion `unsteer`/`kick`, not a fake unmodified echo):
    1. Steer an active opt-in shard worker with `Check the fixture Authorization: Bearer example-token`; assert one turn execution, zero duplicate wake after a causal barrier following `turn/completed` and `kick()`, zero pending `Steered`, zero requeued `Reports`, and zero raw `example-token` bytes in the holder ring/frames.
    2. Steer with two distinct bearer instructions that redact to identical masked text (e.g. `Authorization: Bearer token-alpha` and `Authorization: Bearer token-beta`); assert both correlate distinctly and each executes exactly once without cross-clearing or requeuing.
    3. Queue literal `(parent) [redacted]` before `(parent) Authorization: Bearer token-B`. Deliver the second tagged echo first. Assert that only the literal entry remains by sequence and text, deliver the second digest under a fresh item ID with no matching pending entry and confirm it clears nothing, then accept the literal entry once with its own tag.
    4. Compare the journaled `Text`, decoded `turn/steer` input, and joined pre-scrub echo byte for byte. Assert the tag against an independently computed digest of the journaled bytes. Include a sender legend, leading and trailing whitespace, Unicode, embedded line breaks, and a multipart echo with ignored empty and non-text parts and a retained whitespace-only part.
    5. Verify daemon reattach/replay correlation using a scrubbed+tagged ring frame against restored `Record.Steered`.
  - From `agents-plugin-tool/`, run `go test -race -count=1 -timeout 40m ./internal/codexshard/... ./internal/wsagent/...` via `exec.locked` (split by package if needed), plus `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil` (`internal/wstestutil/testwait_guard_test.go#L98`, `internal/wstestutil/wstestutil_test.go#L206`).

### Result (567caf5a21) - 2026-12-17

The holder computes the shared SHA-256 identity before scrubbing, then places it on scrubbed user-message starts before early buffering or delivery (`codexshard/router.go:237-243,310`). Other frames skip joining, hashing and tag encoding (`codexshard/wire.go:170-191`). The adapter supplies a private matcher so a tagged echo can accept only the first matching journal entry. The one-line dispatch change and the exact-text recovery path keep the common runner independent of the adapter (`wsagent/codex_mapper.go:390,509-510,572`, `runner_events.go:379`, `children.go:665-687`). T0 remains as decided. Mixed versions retain the earlier redacted-echo limitation.

Synthetic pipes connected the real shard router's output to the test holder ring and runner. The tests verified masked frames, out-of-order collisions, a fresh duplicate against literal masked text, byte-exact multipart text, selective acceptance after restart, and one worker turn with no pending or requeued work after the completion barrier. No live multiplexer was enabled.

Round 1 identified an already-applied echo that could accept the next identical steer after restart. `TestCodexShardSteerAppliedEchoReplay` reproduced the lost second entry before `9c820a3144` and passed afterward. That fix ignores only tagged echoes at or before the saved cursor (`wsagent/holder.go:517`, `stream.go:305-313`, `children.go:672-677`). Unseen offline frames and untagged recovery continue to match.

- Separate locked `go test -race -count=1 -timeout 40m` runs passed for `./internal/codexshard/...` (26 tests) and `./internal/wsagent/...` (2,981 top-level passes, eight existing skips for live probes, helpers and Python version, two expected warnings from the capped compaction fixture). The initial wsagent lock timed out without a test summary. The full rerun passed with `GOMAXPROCS=4 -parallel 8`.
- Focused `GOMAXPROCS=2` race tests passed five times in each package (80 top-level passes). `TestCommonCodeHasNoHarnessNameBranch`, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `go vet` for both packages, `gofmt -l` and `git diff --check` passed. These checks emitted no warnings.
- Full correctness, fit, test and performance review covered `8eace4287b..567caf5a21` and the repair `567caf5a21..9c820a3144`. All four reviewers confirmed closure of the replay finding. No Critical or Important issues remain. Two Minor notes remain on duplicate router test declarations and explicit nonzero send-mark coverage.
