---
title: 데몬 리로드 중 페이지·iframe 원시 JSON 노출 수정 (자동 복구 HTML 부팅 화면)
related:
  261227-feat-daemon-early-health-and-shell-splash: extends pre-ready startup HTTP surface with document-navigation HTML fallback
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: a238a28895bceb77
promoted: 2026-12-28
completed: 2026-12-28
---

# Daemon Reload Pre-Ready HTML Boot Page and Electron 5xx Recovery

## Background

During daemon startup and reload (between listener bind and full handler swap, e.g., stage `agents` / `"Reattaching sessions"`), the pre-ready HTTP handler in `agents-plugin-tool/internal/wsdashboard/startup_http.go` answers `/health` and the default fallback branch unconditionally with `503` raw JSON, with no HTML/JSON content negotiation.

When a browser tab, PWA, older desktop shell (`v0.57.0`), in-app runtime update (where health watch is suppressed while `_applying`), or dashboard session iframe navigation (e.g., session swap fallback `location.replace(src)`, cold switch, or reload) reaches the daemon inside that startup window, Chromium renders its raw JSON viewer inside the main pane or tab instead of a boot/reload indicator.

Additionally, in the `v0.57.1+` Electron shell (`agents-plugin-tool/desktop/electron/main.cjs`), a main-frame `did-navigate` receiving HTTP `503` commits as a normal navigation and clears `loadFailed`, so `settleReload` on the same origin does not reload after the daemon becomes ready — leaving the `503` page on screen once the reload overlay hides.

`261227-feat-daemon-early-health-and-shell-splash` specified the `503` JSON contract for `/health` and the translucent reload overlay for live desktop reloads, but left document/iframe navigation responses during the pre-ready window unspecified.

## Decisions

- **(10118)=a (2026-12-28):** Address this issue structurally in a dedicated `v0.57.2` ticket on `develop` rather than holding or cherry-picking onto `release/0.57.1`.
  - *Rejected:* Cherry-picking into `v0.57.1` (delays already-cut release CI gate for a narrow startup-window visual defect); deferring indefinitely to backlog.
- **(10121)=a (2026-12-28):** Scope covers the daemon `503` self-reloading HTML boot page plus an isolated Electron `settleReload` `5xx` reload guard only; keep `dashboard-session-swap.js` and `dashboard-shell-host.js` unmodified, and leave wiring the Electron translucent reload overlay onto in-app runtime-update `_applying` out of scope.
  - *Rejected:* Adding Electron reload-overlay wiring for in-app `_applying` updates in the same ticket (broadens scope into cutover consent/decline and origin-move paths in `main.cjs`).
- **(10122)=a (2026-12-28):** Localize the `503` HTML boot-wait page copy and all 7 startup-stage labels across all 11 `wsi18n` locale tables (`agents-plugin-tool/internal/wsi18n/tables/*.json`, with English fallback), reading theme and language from existing cookie helpers (`requestTheme`, `requestLang`).
  - *Rejected:* Hardcoding compact ko/en strings inline without adding 11-locale `wsi18n` keys.
- **(10123)=ok (2026-12-28):** Exact pre-ready HTML negotiation, framing/CSP, self-reload polling, and Electron `5xx` recovery contract:
  - **Content negotiation (pre-swap and aborted branches in `startup_http.go`):** Serve `503` inline HTML ONLY when method is `GET` or `HEAD`, path is NOT `/health`, `/api/daemon/startup-status`, `/mcp/session`, or `/api/*`, AND request indicates document/iframe navigation (`Sec-Fetch-Mode: navigate` or `Sec-Fetch-Dest: document|iframe`; when both `Sec-Fetch-*` headers are absent, fallback to `Accept` containing `text/html`). Every other request retains the exact existing HTTP status code and JSON body.
  - **Headers and CSP:** Send `Cache-Control: no-store`, `X-Content-Type-Options: nosniff`, and call `admitShellFrame` with an inline-only CSP permitting same-origin shell framing (`default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'` [or per-response nonce]; `connect-src 'self'; frame-ancestors 'self'`).
  - **Self-recovery loop and visuals:** Inline script polls same-origin `/health` every `500ms–1s` (`cache: 'no-store'`), updating visible stage/progress from the `503` JSON snapshot, continuing through transient network errors during listener restart with NO 10s give-up cap (supporting slow cutovers), and calling `location.reload()` when `/health` returns `200`, guarded by a minimum delay / `sessionStorage` rapid-reload backoff guard. Inline CSS matches existing reload-overlay / splash visual language using `requestTheme` dark/light tokens (`#141518`/`#1e2024` dark, `#f3f3f0` light).
  - **Shell iframe contract:** No edits to `dashboard-session-swap.js` or `dashboard-shell-host.js` (when the frame self-reloads onto the real page, the real page posts `ready` and `dashboard-shell-shortcuts.js` resends settings/shown).
  - **Electron `5xx` defense-in-depth:** In `agents-plugin-tool/desktop/electron/main.cjs`, read `httpResponseCode` in the `did-navigate` handler and track a dedicated flag (e.g., `lastNavHttpError = httpResponseCode >= 500`, cleared on `< 500` including `-1` non-HTTP) consulted ONLY in `settleReload` alongside `loadFailed || rendererGone`, leaving `loadFailed` and `dashboardUnhealthy()` untouched.
  - *Rejected:* Global `Accept`-only sniffing (risks breaking API callers), default `writeHTMLStatus` `frame-ancestors 'none'` / `X-Frame-Options: DENY` (blanks shell iframe), duplicate `/health` waiting wrapper in `dashboard-session-swap.js`, reusing `loadFailed` for HTTP `>= 500` (breaks `startReload()` and reload shortcuts via `dashboardUnhealthy()`).
- **(10124)=ok (2026-12-28):** Standalone single-phase bug ticket `261228-bug-daemon-reload-html-boot-page` targeting `v0.57.2` on `develop` (branching from `develop`, not `release/0.57.1`), strict **T0** compatibility, appending the next free ledger row in `ai-docs/manuals/release-compatibility.md` at land time (currently Row 144 after in-flight Rows 140 and 143; never renumber existing rows).
- **(10127) [technical, auto-confirmed 2026-12-28]:** Pre-ready stages outside the 7 canonical ones (`cutover`, `cutover-recovered`, any unknown value; their JSON omits `seq`/`total`) show the generic localized boot copy with indeterminate progress. This keeps the key set `(10122)` confirmed.
  - *Rejected:* Adding dedicated `cutover` / `cutover-recovered` label keys to all 11 tables (widens the confirmed key set).

## Constraints

- **Compatibility tier:** Strict **T0** (backward-compatible patch/minor change) per `ai-docs/manuals/release-compatibility.md` (extending surface Row 128). Existing JSON callers (`/health`, `/api/daemon/startup-status`, `/mcp/session`, and non-navigation `fetch()` / API clients) must continue receiving the exact existing status codes and JSON bytes.
- **No external assets pre-ready:** During the pre-ready window the startup handler serves no static asset routes; the `503` HTML response must be fully self-contained (inline CSS/JS, same-origin `/health` polling only).
- **Shell iframe framing trap:** `writeHTMLStatus` (`agents-plugin-tool/internal/wsdashboard/page_history_routes.go`) defaults to `frame-ancestors 'none'` and `X-Frame-Options: DENY`, which blanks the dashboard shell iframe. Framing headers must explicitly allow same-origin shell framing via `admitShellFrame` (`frame-ancestors 'self'`).
- **Opaque-origin frames:** HTML preview cards load `/s/<reply-id>/fs/cap/...` in an iframe with `sandbox="allow-scripts"` and no `allow-same-origin` (`fs_capability.go`, `assets/preview.js`), a path the `(10123)` negotiation does not exclude. There `sessionStorage` access throws and `/health` is unreadable, so the boot script must tolerate both without an uncaught error or a reload loop. Self-recovery is not expected in such a frame: its capability already stops working at a daemon restart.
- **Electron `loadFailed` side-effect trap:** In `agents-plugin-tool/desktop/electron/main.cjs`, `loadFailed` feeds `dashboardUnhealthy()`, which causes `startReload()` to return false and diverts reload shortcuts to `recover()`. Never set `loadFailed` on HTTP `>= 500` `did-navigate`.
- **Out of scope (deferred per `(10121)=a`):** Wiring the Electron translucent reload overlay onto in-app runtime-update `_applying` state (`runtime-manager-updates.cjs` / `runtime-manager-recovery.cjs` / `main.cjs` cutover consent & origin-move paths), and editing `dashboard-session-swap.js` or `dashboard-shell-host.js`.
- **Conventions:** Follow `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/dashboard-style.md`, and `ai-docs/manuals/shipped-surface-boundary.md`.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- **Test wait discipline:** Follow `rule.unified-test-wait-criteria` (condition-based waits, no raw sleeps or fixed deadline loops).
- **Confidentiality:** No external/proprietary repo names, paths, or screenshots; synthetic/repo-owned fixtures only.

## Prior Art

- Pre-ready HTTP handler and tests: `agents-plugin-tool/internal/wsdashboard/startup_http.go`, `startup_http_test.go`, `daemon_reload_test.go`, `daemon_reload_browser_test.go`.
- Same-origin framed HTML error precedent: `admitShellFrame` in `agents-plugin-tool/internal/wsdashboard/page_history_routes.go`, `session_finding.go`, `dev_hold_test.go`.
- Self-contained inline retry page (theme/lang cookies, spinner, reload on `200`): `findingTmpl` and `serveFindingSession` in `agents-plugin-tool/internal/wsdashboard/session_finding.go`. Its 10 s give-up does not apply here (`(10123)`).
- Non-canonical pre-ready stages: `successorStageCutover`, `successorStageCutoverRecovered` in `agents-plugin-tool/internal/wsdashboard/ensure.go`; `makeStartupStageSnapshot` in `startup_http.go` leaves `seq`/`total` unset for them.
- Boot stage metadata, palette, theme/lang cookies: `agents-plugin-tool/internal/wssplash/event.go`, `splash_windows.go`, `wsdashboard/theme.go` (`requestTheme`), `lang.go` (`requestLang`), `pwa.go` (`themeColorDark`/`themeColorLight`), `internal/wsi18n/tables/*.json`.
- Reload overlay UI & copy: `agents-plugin-tool/desktop/ui/reload-overlay.html`, `.css`, `.js`; Electron shell & tests: `desktop/electron/main.cjs`, `desktop/test/main.test.cjs`, `main-renderer-recovery.test.cjs`, `reload-overlay.test.cjs`.
- Dashboard shell iframe lifecycle: `dashboard-shell-host.js`, `dashboard-shell-bridge.js`, `dashboard-shell-shortcuts.js`, `dashboard-session-swap.js`.

## Prior Decisions

- 261227-feat-daemon-early-health-and-shell-splash (2026-12-27, Decisions (9747)): "all other non-startup routes keep returning immediate `503`" — bearing: constrains
- 261227-feat-daemon-early-health-and-shell-splash (2026-12-27, Decisions (9734)): "pre-ready `503` matches existing unreachable/not-ready handling in Go `Ensure` and Python `daemon_health`; no early `200` or early `endpoint.json`" — bearing: constrains
- 261227-feat-daemon-early-health-and-shell-splash (2026-12-27, Decisions (9739)): "keep the translucent reload overlay over the existing dashboard page with an inline Retry action" — bearing: supports
- 261227-feat-daemon-early-health-and-shell-splash (2026-12-27, Decisions (9751)): "On same-origin `/health` `200`, dismiss the reload overlay and let `dashboard-stream-reload.js#L150-L203` `bootId` reload preserve unsaved drafts" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/startup_http.go; 11 files in agents-plugin-tool/internal/wsi18n/tables/; agents-plugin-tool/desktop/electron/main.cjs; ai-docs/manuals/release-compatibility.md; tests |
| scope.surface | public-interface | daemon pre-ready HTTP response for document navigations changes from JSON to HTML; status stays 503 |
| scope.new_public_symbol | no | page template, negotiation helper and Electron flag are package- or module-private; no new route |
| scope.new_type_contract | no | StartupStatus JSON and the /health body stay unchanged |
| scope.test_surface | existing | startup_http_test.go, daemon_reload_browser_test.go and shell_frame_browser_test.go (browser tag), wsi18n/keys_test.go, desktop/test/main.test.cjs, desktop/test/main-renderer-recovery.test.cjs |
| complexity.reuse_points | confirmed | admitShellFrame and writeHTMLStatus in page_history_routes.go; findingTmpl in session_finding.go; requestTheme in theme.go; requestLang in lang.go; lostDaemon helper in desktop/test/main.test.cjs |
| complexity.side_effect_risk | moderate | the default and aborted branches of daemonHandlerSwitcher.ServeHTTP answer every other pre-ready route; did-navigate state also feeds dashboardUnhealthy |
| risk.correctness | moderate | Sec-Fetch and Accept negotiation, reload-loop guard, poll across listener restart, same-origin settleReload condition |
| risk.fit | low | session_finding.go already ships the same inline page pattern with the same helpers |
| risk.test | moderate | needs a paused startup behind a shell iframe in a browser-tag test plus a handler swap |
| risk.security_or_contract | moderate | CSP and framing headers on an unauthenticated loopback response; JSON callers must keep exact bytes |

## Phases

### Phase 1: Pre-ready HTML boot page and Electron 5xx reload recovery

Implement the settled contract from `## Decisions` (`(10118)`, `(10121)`–`(10124)`, `(10127)`):

1. **Daemon pre-ready HTML boot page (`startup_http.go` + `wsi18n`):**
   - Add startup boot-page copy and all 7 boot-stage labels across all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` tables (with English fallback). `wsi18n/keys_test.go` finds Go uses only as literal `wsi18n.T(<ident>, "key")` calls and fails on unused English keys, so each stage key needs its own literal call.
   - In `agents-plugin-tool/internal/wsdashboard/startup_http.go`, add document-navigation detection on both the pre-swap default branch and the aborted branch: serve `503` self-contained inline HTML only for `GET`/`HEAD` requests outside `/health`, `/api/daemon/startup-status`, `/mcp/session`, and `/api/*` matching `Sec-Fetch-Mode: navigate`, `Sec-Fetch-Dest: document|iframe`, or (when both `Sec-Fetch-*` headers are absent) `Accept` containing `text/html`. Keep every other request on the exact existing status and JSON response. Both branches serve the same page and boot-wait copy: after an abort the page keeps polling until a successor daemon answers on that origin, with no separate terminal error text.
   - Emit `Cache-Control: no-store`, `X-Content-Type-Options: nosniff`, and same-origin framing via `admitShellFrame` (`frame-ancestors 'self'`, strict inline-only CSP).
   - Render dark/light inline styling from `requestTheme` matching the reload-overlay / splash visual language, localized via `requestLang` + `wsi18n`, with an inline script that polls same-origin `/health` every `500ms–1s` (`cache: 'no-store'`), updates visible stage/progress on `503` (the JSON `label` is always English, so the page carries a localized map keyed by `stage`; stages outside that map follow `(10127)`), keeps retrying across transient connection failures without a 10s give-up timeout, and calls `location.reload()` on `200` behind a rapid-reload backoff/loop guard.
2. **Electron `settleReload` `5xx` defense-in-depth (`desktop/electron/main.cjs`):**
   - Capture `httpResponseCode` in the main-frame `did-navigate` handler into a dedicated boolean (set on `httpResponseCode >= 500`, cleared on `< 500` including `-1` non-HTTP) without mutating `loadFailed` or affecting `dashboardUnhealthy()` / `startReload()` / reload shortcuts.
   - Consult that dedicated flag in `settleReload` alongside `loadFailed || rendererGone` so a same-origin `5xx` page always reloads once the daemon settles.
3. **Compatibility ledger:**
   - Append a new **T0** row to `ai-docs/manuals/release-compatibility.md` (next free row number at land time; do not renumber existing rows), referencing Row 128 and targeting `v0.57.2`.
4. **Verification boundary:**
   - Go unit tests (`agents-plugin-tool/internal/wsdashboard/startup_http_test.go` + `wsi18n` table completeness tests) covering navigation vs non-navigation negotiation (`/health`, `/api/*`, `/mcp/session` exclusions, `Sec-Fetch-*` vs `Accept` fallback, `GET`/`HEAD` vs `POST`, pre-swap and aborted branches, `admitShellFrame` `frame-ancestors 'self'` + no `X-Frame-Options: DENY`, dark/light theme and 11-locale rendering, inline script markers). Also assert that excluded and non-navigation callers get the same status and JSON bytes as before, and that `cutover`, `cutover-recovered` and an unknown stage render the generic localized copy with indeterminate progress (`(10127)`).
   - Electron unit tests (`agents-plugin-tool/desktop/test/main.test.cjs` and/or `main-renderer-recovery.test.cjs`) proving `did-navigate` with `httpResponseCode >= 500` causes `settleReload` to reload on same origin, clears on `200` / `-1`, and does NOT set `loadFailed` or trip `dashboardUnhealthy()`.
   - Targeted browser test (Go-hosted browser test under `internal/wsdashboard`, e.g., extending `daemon_reload_browser_test.go` or `shell_frame_browser_test.go`) verifying an iframe navigation hitting the pre-ready handler renders the HTML boot page inside the shell iframe, self-recovers cleanly to the real session page when the daemon swaps to ready, and cleanly handles switching to another session (`shLeave`) while the boot page is displayed. Also cover the rapid-reload guard (repeated `200` polls that land back on the boot page do not reload in a tight loop) and an opaque-origin `sandbox="allow-scripts"` frame (no uncaught error, no reload loop).


### Result (9b431fdb16) - 2026-12-28

Implemented the T0 pre-ready HTML boot page and isolated Electron recovery guard for v0.57.2 on develop. Code candidate: `9b431fdb167a5ebb60fdec73ee308d6ddb7dc3b5`; cumulative reviewed range: `60631862249ce3710f0b075069ec4740e23c8f3b..9b431fdb167a5ebb60fdec73ee308d6ddb7dc3b5`.

- Landed: document-only GET/HEAD negotiation in startup and aborted fallbacks; exact existing JSON status/bytes preserved; self-contained dark/light page, same-origin shell framing and inline CSP, localized copy and seven literal stage lookups across all 11 locales; indefinite single-flight health polling, reload backoff, and inert opaque-origin previews. Electron tracks a dedicated navigation HTTP-error flag used only by settleReload. Compatibility Ledger Row 144 extends Row 128; next row is 145, with Row 143 reserved for parallel work.
- Commits: `80a62b9bee` (daemon/locales/unit coverage), `a7dfc1e3a8` (Electron), `28b70cc862` (browser acceptance), `c22916b019` (stale-error clearing assertion), `9b431fdb16` (ledger).
- Verification: `go test -count=1 -v -run '^(TestStartup|TestDaemonHandler)' ./internal/wsdashboard` passed 27 top-level tests; `TestStartupBoot*` also passed alone (11); `go test -count=1 -v ./internal/wsi18n` passed 42. Four affected Electron Node selectors passed, including true-to-false clearing after a seeded 503. Four independently runnable tagged browser scenarios passed 39/39 final iterations, covering real shell framing, handler swap, ready/settings/shown, shLeave, network failure/abort/successor recovery, rapid-reload backoff/reset, and opaque sandbox safety. Three mutation probes failed as expected when framing, backoff or opaque protection was removed. BrowserTagGuard passed. TestTestwaitRatchet, TestWindowsTestStaticGuards, TestPlaywrightResolutionGuard and TestJSTestwaitRatchet all passed without new baselines. `go vet -tags browser ./internal/wsdashboard ./internal/wsi18n` passed for Darwin, Linux and Windows; `git diff --check` passed. Final verification counts: 74 distinct non-browser Go tests, four Node tests, four browser scenarios (39 iterations); failures 0, skips 0, warnings 0. Dark/light headless screenshots inspected: tonal card, readable stage/progress, shell intact. No approved external visual reference was linked.
- Review: lead selected `pre_review: full`; four fresh independent read-only large lenses cleared the exact cumulative range above and recorded same-daemon clean receipts. Findings artifacts: correctness `0ffcd732-01-findings.md`, fit `28ec8db1-01-findings.md`, test `2dc9b501-01-findings.md`, performance `4cb3a989-01-findings.md`. All artifacts were read in full; no escalation signal, Critical or Important finding. Two optional Minor notes remain: document the intentionally distinct sibling navigation classifier; consider hidden-tab polling suspension. Neither requires a product change for this ticket. No post-review repair; subsequent diff is closure-only.
- Decisions: reuse html/template JavaScript-context JSON encoding (confirmed by Goja tests); opaque origins return before storage/fetch; test fake clocks establish retry timing without sleeps. Keep the dedicated Electron flag out of dashboardUnhealthy and loadFailed. All verification stayed local and non-exclusive after the forwarded quiet-window all-clear; no live daemon, credentials, headful browser, windowed Electron, release branch, merge or push was used.
- Omitted: unfiltered package/browser/race suites and real Electron/Windows GUI acceptance are outside this focused bug boundary; no new Go concurrency requires race testing. No frontend module changed, so frontend build/verify was unnecessary for the Go-literal page. Browser backoff covers 500 ms through 8 s; the 30 s cap and blocked-storage fallback are covered by Go fake-clock tests. Translation keys/completeness were verified; no native-speaker review was available.
- Documentation drift observed: the existing Released Baseline paragraph in release-compatibility.md still names v0.56.2 although AGENTS.md and recent scenario rows use v0.57.0; unrelated baseline wording was left for the lead.
- Dogfood surprises: none.
