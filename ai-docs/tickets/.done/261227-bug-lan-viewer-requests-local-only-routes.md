---
title: "LAN에서 읽기 전용으로 열면 로컬 전용 주소를 불러 오류가 쌓임"
blocked-by: 261227-chore-browser-test-stale-expectations-and-fixtures#phase1
related:
  261227-chore-browser-test-stale-expectations-and-fixtures: Phase 1 (4e2f3cc4f8) wires Config on TestGalleryGlobalPanelsBrowser (gallery_browser_test.go:269) so scenario 4b can run; left that test red for this ticket
  261227-chore-browser-test-stale-expectations-batch-3: shard 2 diagnosis (ai-docs/ref/261227-browser-red-diagnosis-shard2.md) assigned TestExecCompletionRowBrowser here
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: its allow-list needs this stem until the fix lands
  261113-refactor-ws-dashboard-drop-lan-serving: plans to retire LAN serving in a later minor while keeping localViewer checks; does not block this fix
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 27ee14fecb802381
sage-review-completeness-reviewed: 27ee14fecb802381
promoted: 2026-12-27
completed: 2026-12-27
---

# A read-only LAN page calls routes that only a local page may use

## Background

A dashboard page opened from another machine on the LAN is read-only: the server
leaves out the local marker (`data-sysopen="1"` on `<html>`, emitted by
`assets/dashboard.tmpl:50,141,569` from `.SysOpen`/`.Local` via
`page_routes.go:34,613`, `fragment_route.go:235,299`, and
`session_migration_views.go:301`) and refuses local-only routes. The page's
scripts call local-only routes anyway on load or ambient events, so every LAN
page collects failed requests in its console.

Seen in scenario 4b of `TestGalleryGlobalPanelsBrowser`
(`agents-plugin-tool/internal/wsdashboard/gallery_browser_test.go:260-341`,
`testdata/gallery-global-panels.browser.cjs:248-269`, assertion `"4b zero errors"`
at `:267`), also when the test runs alone. Verified against HEAD `4db59d3f06`
(all paths under `agents-plugin-tool/internal/wsdashboard/` unless noted;
initial report from `261227-chore-browser-test-stale-expectations-and-fixtures`
at `4e2f3cc4f8`):

- `403 /api/config/snapshot?scope=global`, twice. `handleConfigSnapshot`
  (`config_routes.go:409-416`) refuses non-`localBrowseViewer` (`local_browse.go:17-19`).
  `wsBootstrapDisabledHarnessBadges` (`assets/dashboard-stream-patches.js:290-307`,
  fetch at `:299`, sole caller `connect()` in `assets/dashboard-stream-connect.js:2`)
  guards only once per window (`wsBadgeBootstrapStarted`) with no local check.
  Because `dashboard.js` runs in both the top-level shell document
  (`data-mode="shell"`) and the framed session document (`data-mode="live"`),
  each document calls `wsBootstrapDisabledHarnessBadges()` once on connect,
  producing both 403s. `assets/dashboard-onboarding.js:328` (`P.snapshot`) is
  NOT a LAN caller: `assets/dashboard-onboarding-render.js:422-436` `boot()`
  returns early on shell unless tour (local only) and on index unless
  `data-sysopen`. The other `scope=global` callers (`dashboard-settings-account.js:55`,
  `dashboard-settings-adapters.js:183`, `dashboard-settings-voice.js:690`) live
  inside Settings, which `handleSettings` (`config_routes.go:360-367`) already
  gates with `localBrowseViewer` and `dashboard.tmpl:181` omits unless `.SysOpen`.
- `404 /api/http-auth/requests`. `handleHTTPAuth` (`http_auth_routes.go:107-113`)
  refuses `!local` (`TrustedWrite`) with 404 for the entire `/api/http-auth/`
  prefix (`daemon_http.go:109`). `assets/dashboard-http-auth-requests.js`
  auto-starts at `:455-468` gated only on `WsHTTPAuthModel`, `wsT`, and
  `#d-hire-badge` (`dashboard.tmpl:152`, always present) and calls `load()`
  (`:121-137`) + `start()` (`:413-420`, poll + `ws:http-auth-changed` +
  `visibilitychange`) with no local check.
- `404 /api/frontend-errors`. `handleFrontendError` (`frontend_error_route.go:22-27`)
  refuses `!local` (`TrustedWrite`) with 404. `agents-plugin-tool/frontend/src/frontend-recovery/http.ts:5,7-15,20,40`
  (`localFetch`) currently checks only `location.hostname`
  (`localhost`/`127.0.0.1`/`[::1]`), not `data-sysopen`. A real LAN-IP page
  therefore never posts, but a loopback-proxied non-local viewer (including
  `TestGalleryGlobalPanelsBrowser`'s httptest proxy at
  `gallery_browser_test.go:319-331`, which rewrites `RemoteAddr` to
  `198.51.100.10`) passes the hostname check and posts a
  `ResizeObserver loop completed with undelivered notifications.` report.
  Note: `frontend/src/frontend-recovery/banner.ts:143` already checks `data-sysopen`.
- **Additional local-only routes called on LAN load (grounded):**
  - Confirmed: `404 /api/voice/capabilities`. `assets/dashboard-voice-controller.js:312`
    attaches whenever `#cvox` exists (`dashboard.tmpl:79` is not gated by
    `.SysOpen`) and calls `autoDiscover` (`:284` -> `:54-55`) ->
    `assets/dashboard-voice.js:326-330` fetch, which `voice_routes.go:260-263`
    refuses with 404 for `!localViewer`. `testdata/gallery-global-panels.browser.cjs:12`
    currently hides this in `BASELINE`. It also re-fires on `ws-account-changed`
    and `ws-voice-capabilities-refresh` (`:278-282`).
  - Conditional: `/api/weather/state` (`assets/dashboard-weather-feed.js:66-73`,
    gated by `localBrowseViewer` at `weather_routes.go:21`) when a
    weather-eligible companion scene subscribes
    (`assets/dashboard-companion-stage-window.js:55-61`).
- **Existing local-viewer marker & helper:** `data-sysopen="1"` on `<html>`
  (`dashboard.tmpl:50,141,569`). No `window`-wide shared helper exists today —
  only a file-local `isLocalViewer()` in `assets/cards-gallery-global.js:44`
  (used by `cards-gallery-cursor.js:39`, `cards-gallery-global-panels.js:139`)
  plus direct `data-sysopen` attribute checks across `assets/` and `frontend/src/`.
  Note load order: `{{template "capture" .}}` (`assets/generated/frontend-recovery-classic.mjs`,
  built by `node agents-plugin-tool/frontend/build.mjs` from
  `frontend/src/frontend-recovery/classic.ts`, git-ignored and embedded via
  `generated_assets.go:16-22`) runs first in `<head>` on `session` (`:51`),
  `shell` (`:142`), and `index` (`:570`) before `dashboard.js`, right after
  `<html ... data-sysopen="1">` is parsed.

The server side is right: these routes are meant for local pages only.

Also seen in shard 2 (`ai-docs/ref/261227-browser-red-diagnosis-shard2.md`, Part A):
`TestExecCompletionRowBrowser` (`exec_completion_row_browser_test.go:28`,
`testdata/exec-completion-row.browser.cjs:32,54-68`) opens `/s/livesession` on a
LAN hostname (`dashboard-lan.test`) with a `ws_dashboard_token` cookie, ignores
`404`/`503` console errors at `:32`, and fails `assert.deepEqual(lanErrors, [], ...)`
at `:68` on two `403`s. The shard 2 diagnosis infers with medium-high confidence
(the failing URLs were not printed in the shard log) that these are the same two
`403 /api/config/snapshot?scope=global` calls from the shell document and session
iframe as `(8652)`.

## Decisions

Technical item settled by the lead under the Owner's standing low-risk autonomy.

- (8652) The page stops asking: each of the three callers checks the page's
  existing local-viewer marker first and sends nothing when the page is not local.
  Rejected: opening the routes to LAN viewers, because that widens access to
  settings, HTTP-auth requests and error reports; and ignoring these errors in the
  browser test, because the failed requests are real.
- Compatibility tier: **T0** against `v0.56.2` (client-side read-only LAN page
  guards and tests only; no server route, status code, access rule, MCP, or
  persistent store changes).

## Constraints

- No route, status code or access rule changes on the server (T0).
- A local page keeps all three originally reported requests as well as
  `/api/voice/capabilities` and `/api/weather/state` exactly as they are.
- Use one shared check for "this page is local", not separate copies of the
  `data-sysopen` attribute name. Because no `window`-wide helper exists yet and
  `frontend-recovery` (`capture`) runs in `<head>` before `dashboard.js`, define
  one shared helper (readable by both `frontend-recovery/http.ts` and the
  classic `assets/*.js` callers) using `hasAttribute("data-sysopen")`. Never
  emit the literal substring `data-sysopen="1"` in inlined script code or
  comments (`4eff9d6b5a`: `TestSessionPageOffersSystemOpenToLocalViewersOnly`
  fails if a LAN page contains that literal).
- Note that `/settings` (`dashboard.tmpl:802-814`) and Rig Studio
  (`companion-rig-studio.tmpl:2`) are local-only documents that do not emit
  `data-sysopen` (and neither loads `{{template "capture" .}}`). Place guards
  at ambient start points and verify whether any guarded function (including
  `refreshCapabilities` used by `dashboard-voice-field.js`) is reused by those
  two documents; if one is reused there, keep `/settings` and Rig Studio making
  the request unchanged (for example, guard only on dashboard shell/session/index
  documents or only when `data-mode` is present without `data-sysopen`).
- A LAN page must stay usable without the answers: no disabled-harness badge from
  this source, no HTTP-auth list, no error report, no voice capabilities or
  weather state fetch.
- Keep modified classic fragments within the Wave 2 size ceiling (`<= 30,720 B`,
  LF-only): `dashboard-stream-patches.js` is `19,537 B`, `dashboard-http-auth-requests.js`
  is `21,380 B`. Rebuild `agents-plugin-tool/frontend` (`node build.mjs`) after
  editing `frontend/src/frontend-recovery/http.ts` so embedded `assets/generated/`
  matches source during verification.
- New/modified waits in tests must be condition-based (`ai-docs/manuals/testing.md`);
  use headless Playwright only on the Home Mac.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)

## Prior Decisions

- 05d6f25174 (2026-12-27, commit): "Kept the direct /w/ load railMarks() microtask under the same data-sysopen gate so .wthd.worktree-selected still applies and LAN read-only viewers stay gated." — bearing: supports
- bffd3370f2 (2026-12-23, commit): "Gated dashboard-shell-host.js fallback badge initialization, message listener, and sync behind shell && root.hasAttribute('data-sysopen') so LAN read-only viewers never register listeners or hit 403." — bearing: supports
- deebbbadc0 (2026-12-15, commit): "Phase 3 of 261215-feat-frontend-whitescreen-crash-detection-and-recovery keeps T0 behavior on missing preload, absent observer/storage and older HTTP servers." — bearing: constrains
- 8ae3135ca9 (2026-12-04, commit): "Verified remote/LAN read-only gating through a real httptest reverse proxy rewriting RemoteAddr to a non-loopback address (198.51.100.10:54321) plus LAN auth cookie on a lanMode daemon." — bearing: supports
- 4eff9d6b5a (2026-11-26, commit): "dashboard-conversation.css: switched html[data-mode=live][data-sysopen=1] .exec-view-out to [data-sysopen] so the inlined stylesheet does not emit the literal data-sysopen=1 substring on LAN pages." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | assets/dashboard-stream-patches.js, assets/dashboard-http-auth-requests.js, assets/dashboard-voice-controller.js, assets/dashboard-weather-feed.js, frontend/src/frontend-recovery/http.ts, plus shared local-viewer helper and tests in internal/wsdashboard/ |
| scope.surface | internal | client-side LAN viewer gating only; no server route, HTTP contract, MCP, or store changes |
| scope.new_public_symbol | no | internal browser window/module helper only; no exported Go or MCP API |
| scope.new_type_contract | no | T0 client guard only |
| scope.test_surface | existing | gallery_browser_test.go:260-341, testdata/gallery-global-panels.browser.cjs:12,248-269, exec_completion_row_browser_test.go:28, testdata/exec-completion-row.browser.cjs:54-68, frontend_recovery_browser_test.go, testdata/http-auth-requests.test.cjs, frontend-voice-phase5.test.js:80,190, frontend-companion-stage-window.test.js:402-415, and unit/browser coverage for local vs LAN callers |
| complexity.reuse_points | confirmed | data-sysopen marker dashboard.tmpl:50,141,569; file-local isLocalViewer cards-gallery-global.js:44; httptest LAN proxy gallery_browser_test.go:319-331 |
| complexity.side_effect_risk | low | gating ambient fetches when data-sysopen is absent leaves local viewers unchanged and preserves server enforcement |
| risk.correctness | low | straightforward early-return guards on a small set of ambient callers, with clear load-order awareness between head capture and dashboard.js |
| risk.fit | low | aligns with existing data-sysopen gating (05d6f25174, bffd3370f2) and does not conflict with todo/261113-refactor-ws-dashboard-drop-lan-serving |
| risk.test | low | TestGalleryGlobalPanelsBrowser scenario 4b and TestExecCompletionRowBrowser exercise the real LAN read-only flow end-to-end; pure-Node/Vitest unit tests verify both local and non-local branches |
| risk.security_or_contract | low | T0; tightens client-side noise without relaxing any server-side localViewer/TrustedWrite/localBrowseViewer check |

## Phases

### Phase 1: Skip local-only requests on a LAN page

- Introduce one shared local-viewer check backed by the existing `data-sysopen`
  marker on `<html>` (accessible both from `frontend/src/frontend-recovery/http.ts`
  running in `<head>` and from classic `assets/*.js` scripts) and guard:
  1. `wsBootstrapDisabledHarnessBadges` in `assets/dashboard-stream-patches.js:290-307`
     (which runs in both the shell document and the session iframe via
     `assets/dashboard-stream-connect.js:2`, causing both `403 /api/config/snapshot?scope=global`
     calls on LAN pages);
  2. `assets/dashboard-http-auth-requests.js:121-137,413-420,455-468` (skipping
     initial load, polling, and refresh listeners on `/api/http-auth/requests`);
  3. `agents-plugin-tool/frontend/src/frontend-recovery/http.ts:7-15` (`localFetch`,
     checking the shared local-viewer marker in addition to loopback origin so
     loopback-proxied LAN viewers do not post to `/api/frontend-errors`).
- Guard the additional confirmed ambient LAN callers using the same shared check:
  - `/api/voice/capabilities`: place the guard inside `refreshCapabilities`
    (`assets/dashboard-voice-controller.js:54-56`) so it covers both composer
    `autoDiscover` (`:284`) and the voice field hub
    (`assets/dashboard-voice-field.js:123,148`), and check whether the `BASELINE`
    filter for `/api/voice/capabilities` at
    `testdata/gallery-global-panels.browser.cjs:12` can be removed once gated
    (or record why if kept);
  - `/api/weather/state` (`assets/dashboard-weather-feed.js:66-73`).
  - Update the local-viewer Node test fixtures that invoke these guarded callers
    without `data-sysopen` (`frontend-voice-phase5.test.js:80` stub `<html>`,
    `frontend-companion-stage-window.test.js:402-415` `document` stub, and
    `testdata/http-auth-requests.test.cjs` / `testdata/http-auth-fake-dom.cjs`
    where auto-start is exercised) so local-viewer assertions supply
    `data-sysopen` while non-local cases assert zero fetches.
- Update `TestFrontendRecoveryBrowser` (`testdata/frontend-recovery.browser.cjs:40-58,77`):
  `brokenBoot(page, false)` strips `data-sysopen` on loopback and previously
  waited for two `204` POSTs to `/api/frontend-errors`; under `(8652)` that
  unauthorized variant must now expect no `/api/frontend-errors` POSTs while the
  recovery card still appears with only `Reload` and `Dismiss`, and
  `brokenBoot(page, true)` keeps both `204` reports.
- Check remaining ambient callers on a LAN page load using a bounded sweep:
  grep `agents-plugin-tool/internal/wsdashboard/assets/` and
  `agents-plugin-tool/frontend/src/` for `fetch("/api/` and `fetch('/api/`
  invoked on load or ambient listeners (such as `/api/account/status` in
  `usage-popover-render.js:439-444` and companion/alert feeds), cross-check
  each route against `localViewer`/`localBrowseViewer`/`TrustedWrite` gates in
  `internal/wsdashboard/*_routes.go`, guard any unconditional LAN-load caller
  that hits a local-only route using the same helper, and list the checked
  callers (and any conditional/non-firing ones) in the Result.
- Say in the Result where the `ResizeObserver` report comes from, if the reason is
  easy to see. Fixing it is not part of this ticket.

Verification:

- Prerequisite: implementation base must include `261227-chore-browser-test-stale-expectations-and-fixtures`
  Phase 1 (`4e2f3cc4f8`, which wires `Config` on `TestGalleryGlobalPanelsBrowser`
  at `gallery_browser_test.go:269`).
- Before applying the guard (or on the first run of `TestExecCompletionRowBrowser`),
  log/confirm the two failing `403` URLs in `TestExecCompletionRowBrowser` to
  verify the shard 2 diagnosis's medium-high inference that they are
  `/api/config/snapshot?scope=global`.
- From repo root: rebuild frontend bundles (`node agents-plugin-tool/frontend/build.mjs`)
  and run `npm run --prefix agents-plugin-tool/frontend verify`.
- From `agents-plugin-tool/`: run
  `go test -tags browser -run '^(TestGalleryGlobalPanelsBrowser|TestFrontendRecoveryBrowser|TestExecCompletionRowBrowser)$' ./internal/wsdashboard`
  with Playwright enabled (`WS_PLAYWRIGHT_MODULE` and `PLAYWRIGHT_BROWSERS_PATH`
  set so tests produce explicit `--- PASS` and cannot silently skip):
  `TestGalleryGlobalPanelsBrowser` passes with the `"4b zero errors"` assertion
  (`testdata/gallery-global-panels.browser.cjs:267`) unchanged,
  `TestExecCompletionRowBrowser` passes with its LAN zero-errors assertion
  (`testdata/exec-completion-row.browser.cjs:68`) unchanged, and
  `TestFrontendRecoveryBrowser` passes with the updated unauthorized-variant
  no-report expectation (`brokenBoot(page, false)`) and both 204 reports on
  `brokenBoot(page, true)`.
- From `agents-plugin-tool/`: run
  `go test -count=1 -run '^(TestSessionPageOffersSystemOpenToLocalViewersOnly)$' ./internal/wsdashboard`
  to confirm no literal `data-sysopen="1"` leaks into inlined scripts on LAN pages.
- From repo root: run
  `node --test agents-plugin-tool/internal/wsdashboard/frontend-voice-phase5.test.js agents-plugin-tool/internal/wsdashboard/frontend-companion-stage-window.test.js agents-plugin-tool/internal/wsdashboard/testdata/http-auth-requests.test.cjs`
  and confirm both local-viewer cases (with `data-sysopen`) and non-local zero-fetch
  cases pass.
- Add or extend tests proving that a LAN page (without `data-sysopen`) sends
  none of `/api/config/snapshot?scope=global`, `/api/http-auth/requests`,
  `/api/frontend-errors` (even over a loopback proxy), `/api/voice/capabilities`,
  or `/api/weather/state`, while a local page (with `data-sysopen`) still sends
  them.
- Allow-list handoff (`261226-feat-browser-playwright-sweep-lane-and-skip-visibility`):
  if the browser lane's allow-list names `TestGalleryGlobalPanelsBrowser` or
  `TestExecCompletionRowBrowser` under this stem when closing, remove those
  entries (otherwise note in the Result that the allow-list has not landed yet).

### Result (43692c0f32) - 2026-12-27

Landed client-side T0 LAN read-only guards (`98e9524f58`, `7634821364`, `43692c0f32`) with zero server route, status code, or access rule changes:

- **Shared local-viewer helper:** Defined `window.wsIsLocalViewer(doc)` once at the top of `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frontend-capture.js` (above the `WsFrontendLog` early return, loaded first in `<head>` on `session`, `shell`, and `index`) using `documentElement.hasAttribute("data-sysopen")` without emitting the literal `data-sysopen="1"` substring. Verified `/settings` and Rig Studio load none of the guarded scripts.
- **Guarded ambient callers (6):**
  1. `assets/dashboard-stream-patches.js` (`wsBootstrapDisabledHarnessBadges` -> `/api/config/snapshot?scope=global`)
  2. `assets/dashboard-http-auth-requests.js` (auto-start, `start()`, `load()` -> `/api/http-auth/requests`)
  3. `frontend/src/frontend-recovery/http.ts` + `capture.ts` (`localFetch` -> `/api/frontend-errors`)
  4. `assets/dashboard-voice-controller.js` (`refreshCapabilities` -> `/api/voice/capabilities`, covering composer and `dashboard-voice-field.js`); removed `/api/voice/capabilities` from `BASELINE` in `testdata/gallery-global-panels.browser.cjs:12`
  5. `assets/dashboard-weather-feed.js` (`connect()`, `fetchState()` -> `/api/weather/state`)
  6. `assets/dashboard-remote-chat.js` (`rcRefreshDirectory()` -> `/api/remote/sessions`, caught by bounded ambient sweep because `page_routes.go:618` emits `data-remote-bridge="1"` on LAN while `remote_chat_routes.go:316` requires `localViewer`)
- **Bounded ambient-fetch sweep summary:**
  - Guarded unconditionally on LAN load: the 6 callers above.
  - Already gated on `data-sysopen`, `localStream`, or template flags: `/api/account/status` (`dashboard-rail.js:95`), `/api/updates` (`updates-popover.ts`), `/api/alerts/history` (SSE gated by `localStream` at `sse_stream.go:179`), `/api/daemon/grants` (`daemonBridgeEnabled` at `dashboard-stream-reload.js:298`), `/api/locks` and ephemeral routes (template-gated), `dashboard-voice-meeting.js:157`.
  - Intentionally allowed for LAN viewers by server routes: `/api/companion/focus` and messenger/presence (`companionSignalViewer`), `/api/companion/packs`, `/api/scenery/packs`, `GET /api/gallery/global-panels`.
  - On-demand / conditional (not fired on LAN page load): `/api/self/latency-log`, `/api/companion/agents`, `/api/release-notes`, `/api/account/consent`, `/api/config/tier-routing`, and `dashboard-session-hire.js:77` (`/session-hire`, fires only if a hire request arrives while a LAN page is open; the 404 also tells the queue to display its LAN note).
- **`ResizeObserver` report origin:** Chromium synthesizes stackless native `error` events (`"ResizeObserver loop completed with undelivered notifications."`) during initial shell/frame/gallery layout on the 1440×900 viewport. `frontend-recovery/capture.ts` records them as non-fatal diagnostics and previously POSTed them to `/api/frontend-errors` because `http.ts` checked only `location.hostname` (which matched `127.0.0.1` via the httptest LAN proxy) instead of `wsIsLocalViewer`. Because native browser ResizeObserver loop errors carry no JS stack, attributing a single observer among the ~30 active observers was not pinpointed (fixing it is out of scope).
- **`TestExecCompletionRowBrowser` findings & handoff:**
  - Baseline run confirmed the two LAN 403s at `testdata/exec-completion-row.browser.cjs:68` were `/api/config/snapshot?scope=global` (shell + session iframe), alongside 404s on `/api/voice/capabilities` (x2) and `/api/http-auth/requests`.
  - With this change, Step 1 (LAN read-only view, lines 55–68) passes with 0 LAN errors (`assert.deepEqual(lanErrors, [], ...)` green).
  - Step 2 (localhost live session, line 102) fails deterministically (`locator('details.exec-notice[data-exec-id="exec_done_ok"]').first().locator('.wake-body')` stayed hidden after `summary.click()`, Timeout 5000ms; reproduced alone after initial run under load avg 12.50): commit `0d778f3225` moved `details.exec-notice > summary` clicks to `#d-conv-pop` (`dashboard-audit-rows-sync.js:492`, `dashboard-audit-rows-pop.js:110-130`) instead of expanding `<details>` inline, while `testdata/exec-completion-row.browser.cjs:101-161` and `dashboard-bg-exec-monitor.js:621` / `dashboard-bg-exec-monitor-state.js:287` still expect `details.exec-notice[open]`. Confirmed out of scope by lead for a separate follow-up ticket.
- **Allow-list handoff (`261226-feat-browser-playwright-sweep-lane-and-skip-visibility`):** No allow-list has landed on base `5924aec594`; once it lands, `TestGalleryGlobalPanelsBrowser` can be removed while `TestExecCompletionRowBrowser` remains allow-listed until the follow-up ticket lands.
- **Tests & verification (on final code HEAD `43692c0f32`):**
  - Updated local-viewer fixtures and added non-local zero-fetch coverage across all 6 callers (`reporter.test.ts`, `companion-remote-toggle.test.ts`, `frontend-harness-switch.test.js`, `testdata/harness-switch-env.cjs`, `frontend-voice*.test.js`, `frontend-companion-input-wiring.test.js`, `frontend-companion-stage-window.test.js`, `testdata/gallery-launch.test.cjs`, `testdata/http-auth-requests.test.cjs`, `testdata/http-auth-fake-dom.cjs`, `scripts/test-companion-remote-browser.mjs`, `testdata/frontend-recovery.browser.cjs`, `testdata/gallery-global-panels.browser.cjs`).
  - `node agents-plugin-tool/frontend/build.mjs` + `npm run --prefix agents-plugin-tool/frontend verify`: typecheck PASS, 5,582 `frontend/src` tests PASS, 2,644 `wsdashboard` Node tests PASS, 58 `wswhiteboard` Node tests PASS, `TestFrontendSourceContract` PASS; `TestJSTestwaitRatchet` failed only on the two pre-existing `23f370f2d2` files (`exec-hud-review.browser.cjs`, `exec-hud.browser.cjs`, repaired on develop `4e414a977b`), 0 findings in touched files.
  - `WS_REQUIRE_FRONTEND_BUILD=1` browser & contract tests on `43692c0f32`: `TestGalleryGlobalPanelsBrowser` PASS (35.90s, scenario 4b zero errors), `TestFrontendRecoveryBrowser` PASS (11.69s), `TestCompanionRemoteToggleBrowser` PASS (3.26s, dark + light), `TestSessionPageOffersSystemOpenToLocalViewersOnly` PASS (0.13s), `TestBoardJSONGoldenParity` PASS (0.17s), `TestCSSClassesDoNotCollideAcrossModules` PASS (0.03s), `TestScriptLineStartMetadata` PASS (0.19s, ran).
  - Full 4-lens `:large` code review (`claude.large`) completed over `5924aec594..43692c0f32` (Round 1 `correctness`/`performance` clean; Round 1 Important `scripts/test-companion-remote-browser.mjs` fixed in `43692c0f32`; Round 2 `fit`/`test` clean).
