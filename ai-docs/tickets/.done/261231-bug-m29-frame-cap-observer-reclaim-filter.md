---
title: "M29 스윕 수선: dashboard-frame-cap MutationObserver의 무관한 DOM 변경에 의한 rAF 재스케줄링 제거"
related:
  261231-feat-dashboard-session-switch-relay-and-fastpath: exposing commit dff4ce25a505 moved frameCapObserve to first mount, exposing pre-existing overbroad reclaim predicate on initial loads
  261213-feat-frontend-dom-residency-ledger-and-rolling-eviction: owns residency ledger and frame-cap protection lease contract
  261217-bug-session-swap-detached-docframe-and-observer-retention: owns frame-cap session-reset teardown and observer cleanup
  261231-bug-m27-closing-suite-browser-regressions: preceding M27 closing full-suite browser regression repair pattern
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 84a06d3b41daf821
sage-review-completeness-reviewed: 84a06d3b41daf821
promoted: 2026-12-31
completed: 2026-12-31
---

# Narrow `dashboard-frame-cap` MutationObserver Reclaim Scheduling for M29 Suite Repair

## Background

During the M29 immediate watermark sweep over `develop` range `34e889f381c946b20bc082418642ecadff42ea6b..198c46d5c357207e26c774c8feda47cd8ddb058c` (graded findings artifact `c14f8bc4-01-findings.md`), `code-review-integration:large` passed clean (`7614c439-01-findings.md`, 0C/0I/0M) and 16 of 17 declared full-suite steps passed. The sole blocking failure is Critical `M29-SUITE-001`: unlisted `TestDigitalMotionBrowser` in `browser wsdashboard 2/4` failed both its initial execution (`21.24s`) and its single permitted labelled retry (`21.66s`) on the dark-theme 10-second active callback classification audit (`digital-motion.browser.cjs:631`, `:655`, `:868`; `digital_motion_browser_test.go:120`), reporting **20 executions of `requestAnimationFrame(frameCapReclaim)` scheduled from `frameCapSchedule` via `MutationObserver`.

Root-cause diagnosis traced the regression to a latent overbroad observer predicate newly exposed on initial page loads by RTM #57:
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frame-cap.js:317-336` attaches a single `MutationObserver` on `doc.body` with `childList: true, subtree: true` and `attributeFilter: ['data-docked', 'data-active', 'data-overview-live', 'data-max', 'data-has-panel-max', 'hidden', 'open', 'aria-pressed']`.
- In that callback, **every** `childList` mutation with any removed node (`record.removedNodes.length > 0`, including replaced text nodes during 1Hz relative clock `textContent` updates from `tickTimes` and running Exec HUD elapsed ticks from `xhRender(false)`) and **every** delivered attribute mutation unconditionally sets `reclaim = true` (`dashboard-frame-cap.js:325-326`), scheduling `requestAnimationFrame(frameCapReclaim)` whenever any frame is tracked or parked (`:333`) — without checking whether the mutation affects a frame or any frame-cap protection owner.
- Before M29, `dashboard-frame-cap.js` installed that observer only inside `onSessionBoot` (after an in-place session swap). Commit `dff4ce25a50577d3b21e005c310db7483510f2e1` (landed via RTM #57 `c1051dba1c09b3014693e46839bd510fe6bbbe42`) extracted `frameCapObserve` and invoked it from `frameCapMount` on initial page load so orphan image relays cancel synchronously before the first swap (`318bbc97d2db7b55314dd2d833e88467ee6a6401`). That change exposed the pre-existing overbroad predicate during initial-load idle motion traces and causes continuous ~2Hz unnecessary `frameCapReclaim` rAF wakeups whenever clocks or HUD timers tick on a settled dashboard page.

## Decisions

- **Fix invalidation at the observer source rather than allowlisting `frameCapReclaim` in the motion test:** Narrow `dashboard-frame-cap.js`'s `MutationObserver` reclaim predicate so unrelated DOM mutations do not schedule `frameCapReclaim` rAF wakeups.
  - *Rejected:* adding `frameCapReclaim` to the test-local maintenance regex in `agents-plugin-tool/internal/wsdashboard/testdata/digital-motion.browser.cjs` — that leaves wasted 2Hz idle rAF churn in production and weakens the motion audit.
- **Preserve all first-mount, protection-lease, and synchronous hidden-tab orphan-relay invariants:**
  - Keep `frameCapObserve` activation on first mount (`dff4ce25a505`).
  - Keep synchronous orphan image-relay cancellation inside the `MutationObserver` callback (`318bbc97d2db`) — never defer relay release to `requestAnimationFrame`, which can pause in background/hidden tabs.
  - Keep added `iframe.doc-frame` registration, moved-frame handling, parked/paused placeholder cleanup, protection-owner attribute transitions (`data-docked`, `data-active`, `data-overview-live`, `data-max`, `data-has-panel-max`, `hidden`, `open`, `aria-pressed`), `frameCapTask` coalescing, and `onSessionReset` teardown intact.
- **Compatibility tier: T0 transparent:** Internal classic browser JS and tests only; zero wire, store, manifest, or MCP surface changes; no Compatibility Ledger row needed.
- **Keep `dashboard-frame-cap.js` as a classic script fragment:** Follow `ai-docs/manuals/frontend-authoring.md` (do not opportunistically migrate existing classic fragments to TypeScript as a side effect). Keep `testdata/image-relay.test.cjs` compatible (update its synthetic `MutationRecord` helper only if `record.target` is required by the narrowed predicate).

- (01) **Ancestor/self attribute ownership (auto-confirmed technical, autonomous design review):** Match watched attribute records to tracked frames or parked/paused placeholders through self/ancestor ownership. Rejected: adding a speculative control-to-frame lookup; production pin controls also publish the ancestor `data-docked` state (`agents-plugin-tool/internal/wsdashboard/assets/cards-unit.js#L36-L38`, `#L576-L577`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)

- **Implementation manuals:**
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/live-ui-workflow.md`
- **Out of scope / untouched:** Do NOT modify `agents-plugin-tool/internal/wsdashboard/testdata/digital-motion.browser.cjs`, `scripts/browser-allow-list.txt`, CSS assets, Go production source, or `frontend/` TypeScript modules. Do NOT alter motion budgets or general layout-scheduler policy.
- **Test & host hygiene:** Follow `rule.unified-test-wait-criteria` (zero raw sleep/timers, zero new ratchet baselines), `rule.no-windowed-electron-on-home-mac`, `rule.no-live-daemon-credential-use`, `gotcha.darwin-isolated-tmpdir-canonicalize`, and local non-exclusive `ws/exec.locked` discipline (never `exclusive: true`).
- **Sweep repair review trace:** This ticket implements the bounded autonomous immediate-sweep repair for Critical `M29-SUITE-001` (`c14f8bc4-01-findings.md`); implementation verification must confirm both `TestDigitalMotionBrowser` and `TestImageRelaySwitchBrowser` pass with 0 skips and run `TestCommonCodeHasNoHarnessNameBranch`.

## Grounded Facts

- Observer source: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frame-cap.js#L317-L336`; first-mount activation: `#L113-L128`; coalesced scheduling: `#L110-L112`.
- Protection predicates are `frameCapReasons` and `frameCapProtected`, with lease synchronization in `frameCapSyncLeases`: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frame-cap.js#L243-L281`. The source has no `frameCapProtectedReason` or `frameCapShouldProtect` symbols.
- The observer watches all eight declared attributes, while `frameCapReasons` directly reads active, docked, overview and max ownership selectors; `hidden`, `open` and `aria-pressed` occur in the observer filter rather than the reason predicates: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frame-cap.js#L243-L281`, `#L335-L336`.
- Tracked frames, parked placeholders, and paused placeholders have separate collections. Reclaim removes disconnected entries from all three: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frame-cap.js#L130-L145`, `#L151-L202`, `#L283-L287`. Eviction replaces an iframe with a div placeholder: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames.js#L515-L533`.
- Existing VM coverage includes insertion/removal and first-mount/reset observer lifecycle in `agents-plugin-tool/internal/wsdashboard/testdata/frame-cap.test.cjs#L192-L221`, lease reconciliation and protected-exhaustion pause/resume in `#L325-L429`, and synchronous direct-row relay cancellation in `agents-plugin-tool/internal/wsdashboard/testdata/image-relay.test.cjs#L350-L418`. The relay fixture delivers synthetic child-list records without `target` at `#L92-L95`.

- A tracked frame moved within one delivery stays connected, and `frameCapMount` returns early for an already-tracked frame: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frame-cap.js#L113-L118`. Current direct/ancestor removal coverage must distinguish this from disconnection; the Phase 1 moved-frame requirement includes lease reconciliation when ownership changes.
- Existing attribute fixtures omit `attributeName`: `agents-plugin-tool/internal/wsdashboard/testdata/frame-cap.test.cjs#L156`, `#L374`, `#L424`. Relay fixtures omit child-list `target` and frame `contains`; their `q` helper filters connected frames without honoring a root: `agents-plugin-tool/internal/wsdashboard/testdata/image-relay.test.cjs#L29`, `#L71-L78`, `#L92-L95`. These are synthetic fixture shapes, not new browser record contracts.
- The current scheduling guard includes tracked and parked counts, but not paused-only count: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frame-cap.js#L333`; pausing currently occurs under ledger protected exhaustion at `#L195-L200`. A false-negative relevance match skips reconciliation until another scheduled reclaim; a false positive schedules one coalesced task per delivery while pending, and repeating timer mutations can recur: `#L110-L112`, `#L283-L307`, `#L370-L378`.

## Prior Decisions

- dff4ce25a505 (2026-12-31, commit): "frameCapObserve is idempotent and called from frameCapMount and the boot hook, so no initial full scan. frameCapReset teardown is unchanged." — bearing: constrains
- 318bbc97d2db (2026-12-31, commit): "Rejected: patching each removal site, and deferring to frameCapReclaim (rAF does not run in hidden tabs)." — bearing: constrains
- 47ae9fd4a00f (2026-12-10, commit): "Reuse the page MutationObserver across session boots, reclaim on protection transitions, and preserve the no-IntersectionObserver scroll fallback without adding a scroll writer." — bearing: constrains
- 261213-feat-frontend-dom-residency-ledger-and-rolling-eviction (2026-12-13, Result — Open Minor review items): "Frame-cap re-syncs leases on every reclaim." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 edits dashboard-frame-cap.js and existing frame-cap.test.cjs; image-relay.test.cjs fixture alignment is conditional. |
| scope.surface | internal | Existing internal/wsdashboard classic browser asset and VM fixtures; Decisions preserve first-mount, relay, lease and reset behavior. |
| scope.new_public_symbol | no | Phase 1 narrows the existing observer callback; Decisions prohibit wire, store, manifest and MCP changes. |
| scope.new_type_contract | no | Existing MutationRecord delivery and frame-cap collections remain the contract; no new type or record shape is required by Phase 1. |
| scope.test_surface | existing | internal/wsdashboard/testdata/frame-cap.test.cjs and image-relay.test.cjs already exist; browser wrappers digital_motion_browser_test.go and image_relay_switch_browser_test.go already exist. |
| complexity.reuse_points | confirmed | dashboard-frame-cap.js#L110-L112 frameCapSchedule; #L243-L281 protection and leases; #L309-L336 frameCapScan and observer; existing VM harnesses in frame-cap.test.cjs and image-relay.test.cjs. |
| complexity.side_effect_risk | moderate | Observer delivery controls synchronous disconnected-frame relay cancellation, frame registration and deferred reclaim; dashboard-frame-cap.js#L319-L336. |
| risk.correctness | high | Overfiltering can miss frame removal or protection transitions and prevent lease reconciliation; Phase 1 preserves mounted, parked and paused lifecycle behavior; dashboard-frame-cap.js#L243-L307. |
| risk.fit | moderate | Predicate narrowing must preserve the existing classic fragment, first-mount observer and reset hooks; dashboard-frame-cap.js#L113-L128 and #L314-L369. |
| risk.test | moderate | Existing VM records omit target on child-list removal; browser acceptance must separately verify idle callbacks and synchronous relay cancellation; image-relay.test.cjs#L92-L95 and Verification boundary. |
| risk.security_or_contract | moderate | Decisions retain synchronous orphan-relay cancellation and residency protection leases; dashboard-frame-cap.js#L265-L281 and #L328-L336; T0 with no wire or durable-store change. |

## Phases

### Phase 1: Narrow frame-cap MutationObserver reclaim predicate and add DOM-noise regression coverage

**Intended behavior:**
1. Update the `MutationObserver` callback in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frame-cap.js` so `reclaim` is scheduled only when a mutation is relevant to tracked/parked/paused frame topology or frame-cap protection ownership:
   - **Added nodes (`childList`):** Continue registering newly added `iframe.doc-frame` nodes (direct or descendant) and scheduling reclaim when a frame is added/moved into the document.
   - **Removed nodes (`childList`):** Keep synchronous orphan image-relay release for disconnected tracked frames inside the observer delivery, and set `reclaim = true` only when a removed node is/contains a tracked, parked, or paused frame (or a tracked/parked/paused frame actually became disconnected). Ignore removed text nodes (such as clock `textContent` replacements from `tickTimes` / `xhRender`) and unrelated non-frame DOM subtrees.
   - **Watched attributes (`attributes`):** Set `reclaim = true` only when `record.target` is a tracked frame, parked/paused placeholder, or an ancestor/container enclosing one. Protection-owner examples are `.bcard`, `section.topic`, and overview/dock/max state containers read by `frameCapReasons` / `frameCapProtected` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-frame-cap.js#L243-L281`). Ignore watched-attribute toggles on unrelated elements, including non-ancestor controls; preserve pinning through the actual ancestor `data-docked` transition rather than adding a control-to-frame lookup.
   - Preserve moved-frame handling (a tracked frame removed and re-inserted in the same mutation batch), including lease reconciliation after reparenting across protection-owner boundaries even when the frame remains connected. Preserve parked/paused cleanup, `frameCapTask` coalescing, and `onSessionReset` teardown.
2. Add focused unit regression coverage in `agents-plugin-tool/internal/wsdashboard/testdata/frame-cap.test.cjs` (and align synthetic `MutationRecord` fixtures in `agents-plugin-tool/internal/wsdashboard/testdata/image-relay.test.cjs` only if needed):
   - Negative DOM-noise tests proving repeated text-node removals and unrelated watched-attribute mutations on non-frame/non-owner elements schedule **0** `frameCapReclaim` `requestAnimationFrame` callbacks once settled.
   - Positive tests proving frame insertion, direct/ancestor frame removal, moved frames across protection-owner boundaries, hidden-tab synchronous orphan-relay release, and relevant ancestor/self watched-attribute transitions (`data-docked`, `data-active`, `data-overview-live`, `data-max`, `data-has-panel-max`, `hidden`, `open`, `aria-pressed`) continue to trigger reclaim and lease reconciliation accurately. Do not invent a non-ancestor `aria-pressed` protection assertion: actual pin controls publish `data-docked` on the enclosing owner (`agents-plugin-tool/internal/wsdashboard/assets/cards-unit.js#L36-L38`, `#L576-L577`). Keep fixtures that omit `attributeName` valid, and align synthetic node/record helpers only as needed for the tested ownership matching.

**Verification boundary (from `agents-plugin-tool/`, 0 skips on targeted runs):**
- Unit JS suites:
  `node --test internal/wsdashboard/testdata/frame-cap.test.cjs internal/wsdashboard/testdata/image-relay.test.cjs internal/wsdashboard/testdata/dashboard-conv-actions.test.cjs internal/wsdashboard/testdata/session-reset-retention.test.cjs`
- Build & packaging checks:
  `node frontend/build.mjs --install && git diff --exit-code`
  `python3 scripts/generate-package-assets.py --check`
- Real Playwright headless browser tests (`-tags browser`, `WS_REQUIRE_FRONTEND_BUILD=1`, `WS_ALLOW_PLAYWRIGHT_SKIP=0`, durable `env.playwright-local-path` + `PLAYWRIGHT_BROWSERS_PATH`):
  `go test -v -count=1 -tags browser ./internal/wsdashboard -run '^(TestDigitalMotionBrowser|TestImageRelaySwitchBrowser)$'`
- Static & contract guards:
  `go test -v -count=1 ./internal/frontendcontract -run '^(TestFrontendSourceContract|TestJSTestwaitRatchet)$'`
  `go test -v -count=1 ./internal/wsdashboard -run '^(TestTopicBodyImageRelayStaysNarrow|TestConversationRowsShareNativeFrame|TestCSSClassesDoNotCollideAcrossModules)$'`
  `go test -v -count=1 ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'`
  `go test -v -count=1 ./internal/wsagent -run '^TestCommonCodeHasNoHarnessNameBranch$'`

### Result (0a4f991e06) - 2026-12-31

The dark-theme active trace recorded **zero** `frameCapReclaim` callbacks in 10 seconds, down from 20. The clock and HUD intervals still ran. The motion audit, budgets and allow-list stayed unchanged.

The observer now groups removed elements and watched attribute targets by identity and checks current ancestry for mounted frames and parked or paused placeholders. Text replacements bypass the scan. Connected moves reconcile protection leases, including additions of tracked frames. Disconnected image relays still drop during observer delivery, before any animation frame. A zero frame limit can leave only paused placeholders, so their map independently triggers cleanup. The relay fixture needed no change. This is T0 transparent. No protocol, store, manifest or MCP surface changed and no Compatibility Ledger row is needed.

Local verification on the implementation branch passed with zero targeted skips.

- `node --check` on the classic fragment, `git diff --check` and all 73 tests in the four Node suites above passed. Before the fix the focused tests reproduced unwanted idle scheduling and missed paused-only cleanup.
- `node frontend/build.mjs --install && git diff --exit-code` built 111 bundles. The only two warnings were size markers on unchanged `gallery-scenery.mjs` and `remote-chat.mjs`. Package generation and `python3 scripts/generate-package-assets.py --check` passed without tracked drift.
- `npm run --prefix frontend verify` passed typechecking, unit tests, Node suites and contracts. The separate `npm test --prefix frontend` count was 5,886 passed and 3 skipped. Dashboard had 5,762 passed and 3 skipped, whiteboard 341 passed and 0 skipped. The six optional Chromium cases were outside the pure Node runs.
- The two headless browser tests above passed. `TestDigitalMotionBrowser` recorded zero indicator callbacks and zero hidden paints. `TestImageRelaySwitchBrowser` confirmed cancellation and surviving-frame delivery.
- Ten top-level Go guards passed. The untagged commands above selected seven. `internal/wsdashboard/relay_test.go` requires the browser tag, so `go test -v -count=1 -tags browser ./internal/wsdashboard -run '^TestTopicBodyImageRelayStaysNarrow$'` covered it separately. `go test -v -count=1 ./internal/wsdashboard -run '^(TestScriptLineStartMetadata|TestBrowserTagGuard)$'` covered the other two. Both wait ratchets passed with zero baseline additions.
- `go vet ./...` passed for each of `GOOS=darwin`, `GOOS=linux` and `GOOS=windows`.

The lead's full Retry review of `dc124c662701acf251c36902cbce4d4d1991bd08..0a4f991e0630823b7562e340eed7ec0ae1ae8dbf` cleared all four uncapped large lenses with independent read-only receipts and zero findings (`347b67c6-01-findings.md`). The lead skipped duplicate worker review. The historical M29 range-suite gate for `M29-SUITE-001` remains pending the post-merge rerun.
