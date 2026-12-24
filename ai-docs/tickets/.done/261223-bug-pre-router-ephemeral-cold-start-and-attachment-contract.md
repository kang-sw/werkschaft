---
title: 사전 라우터 콜드스타트 완료 보장 및 첨부 직행 계약 명시
related:
  - 261216-feat-user-message-ephemeral-pre-router: original pre-router contract and attachment filter
  - 261218-feat-pre-router-session-controls-mode: per-session pre-router toggle
  - 261222-bug-whiteboard-first-pre-router-explore-admission: idle and busy explore admission fix
  - 261222-feat-pre-router-observability-and-gate-cleanup: diagnostic ring and pre-exec skip visibility
  - 261223-bug-agy-lead-prerouter-ceiling-and-diagnostics: AGY permission ceiling fix that unblocked Execute and surfaced startup timeout sub-reason
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 9e1974ca767e6a39
sage-review-completeness-reviewed: 9e1974ca767e6a39
completed: 2026-12-24
---

# Pre-router ephemeral cold-start and attachment-direct contract

## Summary

Make synchronous pre-router classification complete within a generous 300-second end-to-end budget, including ephemeral startup and queueing, so a cold AGY start can finish instead of being failed prematurely. Retain a late-finishing start safely when the caller expires, prewarm on pre-router enable/initialization, and keep enabled-session warm slots for the configured 10-minute idle TTL. Preserve the deterministic text-only attachment rule: messages carrying images, files, picks, or consoles route directly to the Lead.

This is a standalone Compatibility Tier T0 transparent bug ticket. It has one implementation phase and cannot close without real-AGY native-Windows acceptance on the Office PC.

## Background

A verified Office PC failure on PID 22672 (`09b32942eb2f`, 2026-12-23 14:18–14:19 KST) showed that plain-text messages entering the AGY lead pre-router could fail with `타임아웃 (timeout): ephemeral pool: startup: context deadline exceeded`. The synchronous `ClassifyPageInput` path had a hard 3-second classification deadline, while `NewEphemeralPool` and `startSlot` retained a separate 2-minute default startup bound. `NewEphemeralPool` is lazy, and the AGY ephemeral slot (`agy acp --gemini-dir <isolated>` followed by `initialize`, `session/new`, `setModel`, and `setPermissionMode`, intentionally bypassing AGY mux shards at `agy_shard.go:33-36`) can cold-start much more slowly on Windows with AhnLab V3. A caller deadline could therefore kill or discard a process that finished booting late, leaving `slot.proc == nil` and repeating the cold-start failure.

The request path also had two additional bounded-time or residency mismatches: the pre-router pool could silently clip startup/queueing to `DefaultEphemeralStartupTimeout` (120 seconds) inside the classification window, and the composer used the ordinary 30-second outbox watchdog even when the server was legitimately spending longer on a pre-router cold start. Separately, `userRouter.idleTTL = 10 * time.Minute` was not propagated into `AcquireSpec`, so a warm pre-router slot did not retain the intended idle lifetime.

Attachment-bearing messages already bypass pre-router through the deterministic text-only attachment filter (`router_http.go:38-51`, `wsinbox/router.go:20-24`, `wsagent/router.go:140-144`), preserving visual/file context and routing straight to the Lead. The behavior was not surfaced in the UI hint, which caused users to interpret the direct route as a failed idle pre-router.

## Implementation Anchors

- `ClassifyPageInput` must use a 300-second (`5 * time.Minute`) synchronous classification budget at `router.go:173-175,208-230`, and `router_classifier.go:86-95` must pass the remaining caller deadline to `EphemeralPool.Execute`.
- The pre-router pool must configure and honor a 300-second startup/queue budget rather than silently clipping to `DefaultEphemeralStartupTimeout` (120 seconds) at `ephemeral_pool.go:34-45,344-347,594-607`. Caller cancellation or deadline expiry bounds that caller's wait `(6821)`; the start attempt's own 300-second limit bounds the start and its cleanup `(6822)`. The daemon builds one shared pool at `cmd/ws-mcp/dashboard.go:327`, so the budget travels with the pre-router request `(6824)`.
- AGY startup has its own fixed step limits at `agy.go:142-144` (`initialize` 30s, session 2m, control 30s), read through `agy_dialect.go:22-26` and applied at `acp_process.go:129,182,427,450,470`. Ephemeral startup must use the remaining start-attempt budget instead `(6823)`.
- `startSlot` late-start publication at `ephemeral_pool_start.go:62-69,107-138` and the corresponding pool state at `ephemeral_pool.go:681-692` must retain a valid late-finishing process only when the slot, pool, and harness epoch are still current; otherwise it must clean up. Single-flight coordination must prevent duplicate starts.
- Standard non-pre-router composer `OUTBOX_WAIT` remains `30000` ms for transport-loss detection. When the outgoing message is pre-router-active, the watchdog at `dashboard-composer-delivery.js:470-474,868-872` must use `305000` ms, just beyond the server deadline, while preserving the existing spinner (`aria-busy=true`) and logical cancel button (`outboxCancel`). Check `dashboard-composer-input.js:95-123` so the pre-router marker reaches the delivery watchdog. `X-WS-Router` marks routing eligibility, not confirmed classification, and is currently chosen inside `post()` after the timer starts. Compute one eligibility value per outgoing message before starting its timer and use it for the watchdog; attachment-bearing (images, files, picks, consoles) and other non-pre-router sends keep `30000` ms. Server-confirmed routing arrives too late to select the timer.
- The dashboard HTTP server in `agents-plugin-tool/internal/wsdashboard/daemon_start.go#L718` sets only `ReadHeaderTimeout: 10s`; it has no `WriteTimeout` or handler timeout. No Go HTTP server timeout change is required for this ticket.
- Attachment-bearing messages continue to use the text-only filter and route directly to the Lead; they are not delayed by pre-router classification.
- `userRouter.idleTTL` at `router.go:15-19,30-40` must flow into the router `AcquireSpec`, keeping enabled warm ephemeral slots for up to 10 minutes of idleness.

Current-tree facts: `agents-plugin-tool/internal/wsagent/tiny.go#L50-L53` leaves `AcquireSpec.IdleTTL` unset; the pool applies its 5-minute default (`agents-plugin-tool/internal/wsagent/ephemeral_pool.go#L38`, `#L446-L449`), rather than immediate idle teardown. No `Prewarm` or `EnsureWarm` method exists in the current pool sources (bounded search: `internal/wsagent/ephemeral*.go`, `func .*Prewarm|func .*EnsureWarm`, zero matches); those names describe proposed work. The classifier already passes its remaining caller deadline as `Timeout` (`agents-plugin-tool/internal/wsagent/router_classifier.go#L86-L95`).

## Decisions

- `(6805)=c`: Immediately fix the pre-router cold-start failure loop in parallel with the P0 `v0.56.1` hotfix, and require real native-Windows Office PC AGY live acceptance before closing `.done/`. Acceptance measures cold versus warm duration and verifies actual classification success rather than relying on fake-only tests. Rejected: deferring this work until after `v0.56.1` for a full pool redesign (`b`).

- `(6806)=a`: Keep attachment-bearing messages (images, files, picks, and consoles) routing straight to the Lead using text-only classification, preserving visual/file context, and explicitly document and surface this rule in the UI hint and code comments. Rejected: classifying only the text portion of attachment-bearing messages (`b`).

- `(6807) [confirmed with Owner override 2026-12-23]`: Remove the 3-second hard classification cut and raise the end-to-end synchronous pre-router classification timeout budget to 300 seconds (5 minutes), while fixing mid-boot and late-finishing cold-start retention safely in `ephemeral_pool_start.go:62-69,107-138` and `ephemeral_pool.go:681-692`. Address all three sub-300-second caps along the request path:
  1. At `router.go:173-175,208-230`, raise `ClassifyPageInput` classification timeout to `300 * time.Second` (`5 * time.Minute`) and pass the remaining deadline to `EphemeralPool.Execute` through `router_classifier.go:86-95`.
  2. At `ephemeral_pool.go:34-45,344-347,594-607`, configure and honor a 300-second pre-router startup/queue budget rather than silently clipping to `DefaultEphemeralStartupTimeout` (120 seconds). Caller cancellation or expiry ends only that caller's wait `(6821)`; the start attempt and its cleanup are bounded at 300 seconds from launch `(6822)`.
  3. At `dashboard-composer-delivery.js:470-474,868-872`, retain standard non-pre-router `OUTBOX_WAIT` at `30000` ms but use `305000` ms for an outgoing pre-router-active message. Preserve `aria-busy=true` and `outboxCancel` so a valid 30-second-to-300-second cold start is not marked transport-unknown or paused prematurely. Check `dashboard-composer-input.js:95-123` for the marker handoff. The HTTP server fact in Implementation Anchors means no `daemon_start.go` write-timeout change is part of this decision.

- `(6808) [confirmed 2026-12-23]`: Trigger fire-and-forget `Prewarm` / `EnsureWarm` when pre-router is toggled ON and when an enabled session is initialized, and wire the existing 10-minute `userRouter.idleTTL` (`router.go:15-19,30-40`) into the router `AcquireSpec` so idle warm ephemeral slots stay warm for up to 10 minutes instead of the pool's 5-minute default. Keep all verified attachment-contract and cold-start fixes in this ticket intact.

- `(6809) [confirmed 2026-12-23]`: Keep this as a standalone Compatibility Tier T0 (transparent) bug ticket with a single Phase 1, mandatory Office PC real-AGY native-Windows acceptance, and updates to `js.controls.pre_router_hint` across all 11 locale files under `agents-plugin-tool/internal/wsi18n/`. The hint must describe prewarming, generous cold-start waiting, and the attachment-direct rule; it must contain no stale 3-second fail-open wording.

- `(6821) [announced; consequence of (6807)]`: Caller cancellation or caller-deadline expiry ends only that caller's wait. The in-flight start stays pool-owned and single-flight; it is installed as the warm slot when it succeeds while slot identity, pool state, and harness epoch are still current, and is cleaned up on start failure, `Close`, `InvalidateHarness`, or any stale identity. Retention under the pool's idle TTL is ownership, not a leak.

- `(6822) [confirmed 2026-12-23]`: Bound each pool-owned pre-router start attempt at 300 seconds from launch, independent of its callers' deadlines; on expiry cancel the attempt and clean up. Rejected: bounding it only by pool lifetime, because a hung start would hold single-flight ownership and make every later caller wait out its own 300 seconds.

- `(6823) [confirmed 2026-12-23]`: Ephemeral AGY startup steps (`initialize`, session, control) use the remaining start-attempt budget; non-ephemeral AGY limits stay unchanged. Rejected: keeping the fixed 30s/2m/30s limits for ephemeral startup, because they fail a slow handshake long before 300 seconds even after the three caps in `(6807)` are raised.

- `(6824) [confirmed 2026-12-23]`: Carry the 300-second startup/queue budget per request or acquire spec, set only by the pre-router. Rejected: raising `EphemeralPoolOptions.StartupTimeout`, because the pool at `cmd/ws-mcp/dashboard.go:327` is shared with compaction, companion, alarms, board audit, and import, whose 2-minute default must not change.

### Rejected

- Keeping the 3-second hard cut with a fail-open fallback is explicitly rejected by the Owner `(6807)` override in favor of generous 300-second completion. The fix must allow a valid cold start to finish within the end-to-end budget rather than converting it into an early fail-open route.

## Scope

In scope:

- Remove the synchronous pre-router hard classification cut and align the classifier, pre-router pool startup/queue, ephemeral AGY startup steps, and composer watchdog to the 300-second server contract.
- Retain or clean up mid-boot and late-finishing ephemeral starts safely, including slot identity, pool closed state, harness epoch, cancellation, timeout, and single-flight invariants.
- Fire-and-forget prewarming on toggle ON and enabled-session initialization, and propagate the 10-minute idle TTL.
- Preserve direct Lead routing for all attachment-bearing messages and document the rule in code comments and all 11 locale hints.
- Add focused Go, JS/TS, i18n, and native-Windows acceptance coverage for cold, warm, late, cancelled, attachment, and prewarm paths.

Out of scope:

- Startup budgets of other shared-pool callers and AGY limits of non-ephemeral sessions `(6823)`, `(6824)`.
- Routing ephemeral pre-router work through AGY mux shards; per-slot `--gemini-dir` isolation and zero-MCP behavior remain unchanged.
- Changing the dashboard HTTP server timeout configuration; the verified server has no write or handler timeout to extend.
- A new diagnostic reason enum or a broad ephemeral-pool redesign.
- Touching or terminating live host processes from unit tests.

## Affected Files

- `agents-plugin-tool/internal/wsagent/router.go`
- `agents-plugin-tool/internal/wsagent/router_classifier.go`
- `agents-plugin-tool/internal/wsagent/ephemeral_pool.go`
- `agents-plugin-tool/internal/wsagent/ephemeral_pool_start.go`
- `agents-plugin-tool/internal/wsagent/agy.go`, `agy_dialect.go`, and `acp_process.go` for the ephemeral startup step budget `(6823)`
- The existing pre-router toggle/initialization operation path (`runner_operations.go` / `user_message_pre_router.go`) for fire-and-forget `Prewarm` / `EnsureWarm`.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-delivery.js`
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-input.js` (handoff check/fix if needed)
- `agents-plugin-tool/internal/wsi18n/` — all 11 locale tables containing `js.controls.pre_router_hint`
- Focused tests adjacent to the changed Go and frontend modules, including `session-controls-pre-router.test.ts` and i18n parity tests.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Follow `ai-docs/manuals/testing.md` for every new or modified Go test: synchronize positive completion/publication/cancellation checks with `internal/wstestutil` (`Wait`, `WaitSignal`, `WaitContext`, or `WaitDeadline`); use a fake clock for intentional timeout-error paths where possible or `ShortTimeoutContext` / `ShortTimeoutTimer` only with a duration in `(0, 2s]`; establish causal barriers for negative/quiescence checks; and add zero raw `time.Sleep`, `time.After`, raw timer, arbitrary timeout/deadline, or positive-budget `WaitFor`/`Deadline` calls. Do not add test-wait baseline rows.
- Follow `ai-docs/manuals/frontend-authoring.md` and its JS/TS wait contract: use condition-based `waitUntil`/shared wait helpers and inherited harness defaults; add no per-test timeout literals, fixed `page.waitForTimeout`, non-zero `setTimeout` waits, or `node:test` `{ timeout }` literals. The 305-second value is production watchdog behavior, not a test timeout.
- Preserve AhnLab V3 file-I/O discipline and bounded idle slots (`MaxIdleWarmSlots=8`) under `ai-docs/manuals/performance.md`.
- This is Compatibility Tier T0 transparent under `ai-docs/manuals/release-compatibility.md`; there are no MCP, hello, store, or config-schema changes.
- Preserve pool concurrency and lifecycle invariants: no leaked processes or `ws-ephemeral-state-*` directories on `Close`, `InvalidateHarness`, or start failure, including after the caller has cancelled `(6821)`; one start per slot key under concurrent callers; and a clean `-race` run.
- Fire-and-forget prewarming must not block the toggle/initialization request or turn a failed prewarm into a user-visible classification failure; the later classification still uses the bounded 300-second path.
- Never touch or terminate live host processes in unit tests. Run real AGY acceptance explicitly on the Office PC after review/reload.

## Prior Decisions

- 10226f11 (2026-12-23, commit): "routerLeadWorkflowMode(rec, proj) in workflow_mode_state.go settles one restriction from an atomic record+projection snapshot" — bearing: constrains
- 261222-bug-whiteboard-first-pre-router-explore-admission (2026-12-22, commit): "routerInput now treats only Chips/Topics/CloseRequests/Mentions/<wb: as structured board input" — bearing: constrains
- cb108713 (2026-12-23, commit): "Raw-markup gates preserved: routeCandidate still bypasses text containing <ws:/<ws-/textref/textfile/file markup" — bearing: supports
- 261222-feat-pre-router-observability-and-gate-cleanup (2026-12-23, commit): "frontend/src/router-stack.test.ts already covers the VM unit cases for WsRouterDiagnostics, header guards" — bearing: supports
- 261218-feat-pre-router-session-controls-mode (2026-12-19, commit): "per-session pre-router session controls mode" — bearing: constrains
- 56af3ae5 (2026-12-18, commit): "Gate classify, Admit, and initial/final admitBoard on live routerLead records using userMessagePreRouterCapable plus UserMessagePreRouter" — bearing: constrains
- 13d2f3de (2026-12-17, commit): "A stream close timeout or failed handshake cannot prove child exit." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsagent router/classifier/pool, dashboard composer, frontend tests, and 11 wsi18n tables named above |
| scope.surface | cross-module | Runner.ClassifyPageInput connects wsagent, wsdashboard, wsinbox and composer HTTP delivery |
| scope.new_public_symbol | unknown | Prewarm / EnsureWarm are proposed names; no pool methods currently exist and export choice is unspecified |
| scope.new_type_contract | unknown | Phase 1 requires prewarm single-flight state; final signatures and state representation are unspecified |
| scope.test_surface | existing | wsagent/ephemeral_pool_test.go, wsagent/router_classifier_test.go, frontend/src/lib/session-controls-pre-router.test.ts, wsi18n/keys_test.go |
| complexity.reuse_points | confirmed | tinyAcquire, AcquireSpec.IdleTTL, EphemeralPoolOptions.StartupTimeout, slot.gate, and existing X-WS-Router marker |
| complexity.side_effect_risk | high | Background AGY processes, state directories and delayed cleanup race cancellation and pool shutdown |
| risk.correctness | high | Late process publication must reject stale slots and harness epochs while preserving single-flight ownership |
| risk.fit | moderate | Shared pool and composer changes must remain scoped to pre-router traffic and existing per-session gates |
| risk.test | high | Race and fake-clock coverage cannot replace required real AGY native-Windows cold/warm acceptance |
| risk.security_or_contract | moderate | Preserve read-only isolated zero-MCP attachment-free inference and existing Lead fallback gates |

## Phases

### Phase 1: Align the 300-second pre-router contract, preserve attachments, and verify live on Windows

Implement the settled decisions `(6805)=c`, `(6806)=a`, `(6807)`, `(6808)`, `(6809)`, and `(6821)`-`(6824)`. Remove the old hard classification cut; pass the remaining 300-second caller deadline through classifier and pre-router pool startup/queue as a pre-router-only budget; let ephemeral AGY startup steps use the remaining start-attempt budget; bound each start attempt at 300 seconds from launch; retain late-finishing starts only when slot/pool/epoch state is still valid; and clean up every failed or stale start; caller cancellation alone does not discard a start `(6821)`. Add fire-and-forget prewarming on toggle ON and enabled-session initialization, propagate the 10-minute idle TTL, and keep the normal 30-second composer watchdog unchanged for non-pre-router traffic while using the 305-second pre-router watchdog. Preserve direct Lead routing for attachment-bearing messages and update the 11 locale hints so the user-visible contract is consistent.

The plan is complete only when the following verification boundary passes:

1. Focused Go tests, including `-race`, cover:
   - A cold start that runs within the 300-second caller budget and classifies successfully.
   - A start that finishes after an intermediate caller cancellation or failed attempt is retained only when slot identity, pool state, and harness epoch remain valid; the next `Execute` reuses one warm process (`Start` count == 1).
   - A concurrent second caller joins the single-flight operation without spawning a duplicate process.
   - Late failure, `Close`, and `InvalidateHarness`, each also exercised after the caller has cancelled, clean up without installing a process or leaking `process`/`stateDir` resources.
   - Pre-router startup/queue is not clipped at 120 seconds, while other shared-pool callers keep the 2-minute default; a start attempt that reaches 300 seconds from launch is cancelled and cleaned up, and the next caller can start fresh.
   - Ephemeral AGY `initialize`, session, and control steps can outlast their former 30s/2m/30s limits within the start-attempt budget; non-ephemeral AGY limits are unchanged.
   - Toggle-on and enabled-session initialization invoke fire-and-forget prewarming, and the resulting `AcquireSpec` carries the 10-minute idle TTL.
   - Attachment-bearing input bypasses classification and routes directly to the Lead.
   - i18n parity covers `js.controls.pre_router_hint` in all 11 locale tables.

   All Go tests in this phase must use `wstestutil` causal waits, fake clocks for timeout-error assertions where practical, or `ShortTimeoutContext` / `ShortTimeoutTimer` for a genuinely short timeout path; no raw `time.Sleep` or other ratchet-forbidden timer/wait construct is allowed.

2. Focused JS/TS tests cover the pre-router marker handoff, the 305-second pre-router outbox watchdog, preservation of `aria-busy=true` and `outboxCancel`, and unchanged 30-second transport-loss behavior for attachment-bearing and other non-pre-router sends. These tests must use condition-based shared wait helpers and inherited defaults; they must contain no per-test timeout literals or fixed sleeps.

3. Mandatory Office PC real-AGY native-Windows acceptance, with no fake-only close:
   - Enable pre-router on a real AGY lead and verify fire-and-forget prewarming starts without blocking the toggle.
   - Measure real cold versus warm durations through `GET /api/ephemeral/calls` and confirm both remain within the 300-second synchronous contract.
   - Verify `Start` count == 1 across message #1 and message #2, with message #2 and later classification succeeding rather than returning an early startup deadline failure.
   - Verify an attachment-bearing message routes directly to the Lead as a negative control and preserves its visual/file context.
   - Verify an enabled session initializes prewarming, a warm slot remains available through the 10-minute idle TTL, and at most one extra ephemeral `agy` process is retired cleanly after the TTL.

4. Run the applicable frontend and Go contract gates required by the linked manuals, recording exact commands and evidence. Do not run an unfiltered browser sweep for this ticket; any browser check is targeted to a named repro or contract.

### Result (45941087b4) - 2026-12-24

The pre-router now shares one 300-second caller budget across queueing, startup and classification. A pool-owned launch has its own 300-second limit and can serve the next caller after cancellation. The request-local override preserves the shared pool's 120-second default. Toggle-on and enabled-session initialization start background warming under a 10-minute idle TTL. The composer uses one eligibility decision for the routing header and watchdog. Eligible sends get 305 seconds. Attachments go directly to the Lead with the ordinary 30-second watchdog. All 11 locale hints describe this behavior.

**Office PC acceptance passed 5/5.** Office Main ran isolated real AGY on native Windows 11 at `origin/impl/develop/woozy-voice-acre` commit `45941087b44781811464a90390b2f305ee3d91e5` and reported zero defects and clean teardown.

1. Enabling the pre-router returned HTTP 200 in 1.3 ms. Background prewarming started PID 3288 in about 15 ms.
2. All three classifications succeeded on `agy` / `gemini-4-hydrogen` / `low` within 300 seconds. Cold message 1 took 3,995 ms end to end and warm messages 2 and 3 took 2,652 ms and 2,039 ms. Corresponding durations from `GET /api/ephemeral/calls` were 2,237 ms, 2,595 ms and 1,981 ms.
3. The three messages shared one process. The only observed PID was 3288.
4. A 1×1 PNG sent with `X-WS-Router: 1` went directly to the Lead in 2.3 ms (HTTP 200). The ephemeral call count stayed at 3 and diagnostics recorded `http_input_ineligible: 1`. The inbox retained the attachment and `imageNums: [1]`.
5. Enabled-session initialization returned HTTP 201 in 144.7 ms and prewarmed PID 22360. Warm message A took 1,954 ms with 0 ms queued. The process was present at 308.8, 510.1 and 603.0 seconds and had retired by 618.5 seconds with `remaining_pids=[]` and `state_dirs=0`.

**Local verification** passed on the reviewed code with zero warnings. The focused race runs passed 163 agent tests and 39 dashboard/inbox tests, including asset assembly. The opt-in real CLI probe skipped locally. Both timing tests, Windows amd64 cross-compilation, vet, locale parity, frontend contracts and both static guards passed. The frontend build produced 99 bundles. Frontend verification passed 7,662 tests with six optional skips. All 44 direct Node cases and 16 targeted browser-tagged tests passed. Commands ran from `agents-plugin-tool/` with a temporary output directory for the Windows binary and the configured Playwright environment for the browser run.

```sh
go test -v -race -parallel 8 -count=1 -run '^Test(Ephemeral|Router|UserMessagePreRouter|SetUserMessagePreRouter|PreRouter|WhiteboardRouter|AgyHandshake|AgyEphemeral|ACP.*(Startup|Budget)|Agy.*(Startup|Budget)|.*InvalidateHarness)' ./internal/wsagent
go test -v -race -parallel 8 -count=1 -run '^Test(DashboardAssetSourceAssembly|Router|PreRouter|EphemeralCalls)' ./internal/wsdashboard ./internal/wsinbox
go test -tags timing -timeout 15m -v -count=1 -run '^TestEphemeralPool(WarmTurnFasterThanColdRunOneShot|ReadyBudgetDoesNotConsumeInference)$' ./internal/wsagent
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -c -o "$out/wsagent.test.exe" ./internal/wsagent
go test -v -count=1 ./internal/frontendcontract/... ./internal/wsi18n
go test -v -count=1 -run '^Test(TestwaitRatchet|WindowsTestStaticGuards)$' ./internal/wstestutil
go vet ./internal/wsagent ./internal/wsdashboard ./internal/wsi18n
node frontend/build.mjs --install
python3 scripts/generate-package-assets.py --check
npm run --prefix frontend verify
(cd internal/wsdashboard && node --test testdata/composer-outbox-resilience.test.cjs testdata/steer-outbox.test.cjs)
go test -tags browser -v -count=1 -run '^Test(RouterStackBrowser|SessionControlsBrowser|ComposerOutboxCancel|ComposerAttachBrowser|ComposerOutboxLeavesOnDelivery|ComposerOutboxPersistsImmediateSend|ComposerOutboxStructuredContent|ComposerBoardIncarnation|ComposerRestoredAnswerIncarnation|ComposerOutcomesToast|ConversationSendRearmsBottomFollow|SlashPickerListsAndPicks|InsightsComposerCommand|SlashCommandRestoresAsSelection|UserMessageComposerSendsBrowserOffset|ComposerCarriesWebPicks)$' ./internal/wsdashboard
```

**Full review** cleared `6280597fbac47d0e5f149b6c78775ae89d124cd6..45941087b44781811464a90390b2f305ee3d91e5` in round 1. Independent large correctness, fit, test and performance reviewers recorded four clean receipts with zero Critical or Important findings. Three minor test coverage notes remain. The fast fake handshake does not independently exercise the extended timeout at the request boundary. The shutdown test can release the backend before observing cancellation. The two watchdog suites run separately from `npm run verify`.

