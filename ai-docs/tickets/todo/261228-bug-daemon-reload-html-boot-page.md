---
title: 데몬 리로드 중 페이지·iframe 원시 JSON 노출 수정 (자동 복구 HTML 부팅 화면)
related:
  261227-feat-daemon-early-health-and-shell-splash: extends pre-ready startup HTTP surface with document-navigation HTML fallback
---

# Daemon Reload Pre-Ready HTML Boot Page and Electron 5xx Recovery

## Background

During daemon startup and reload (between listener bind and full handler swap, e.g., stage \`agents\` / \`"Reattaching sessions"\`), the pre-ready HTTP handler in \`agents-plugin-tool/internal/wsdashboard/startup_http.go\` answers \`/health\` and the default fallback branch unconditionally with \`503\` raw JSON, with no HTML/JSON content negotiation.

When a browser tab, PWA, older desktop shell (\`v0.57.0\`), in-app runtime update (where health watch is suppressed while \`_applying\`), or dashboard session iframe navigation (e.g., session swap fallback \`location.replace(src)\`, cold switch, or reload) reaches the daemon inside that startup window, Chromium renders its raw JSON viewer inside the main pane or tab instead of a boot/reload indicator.

Additionally, in the \`v0.57.1+\` Electron shell (\`agents-plugin-tool/desktop/electron/main.cjs\`), a main-frame \`did-navigate\` receiving HTTP \`503\` commits as a normal navigation and clears \`loadFailed\`, so \`settleReload\` on the same origin does not reload after the daemon becomes ready — leaving the \`503\` page on screen once the reload overlay hides.

\`261227-feat-daemon-early-health-and-shell-splash\` specified the \`503\` JSON contract for \`/health\` and the translucent reload overlay for live desktop reloads, but left document/iframe navigation responses during the pre-ready window unspecified.

## Decisions

- **(10118)=a (2026-12-28):** Address this issue structurally in a dedicated \`v0.57.2\` ticket on \`develop\` rather than holding or cherry-picking onto \`release/0.57.1\`.
  - *Rejected:* Cherry-picking into \`v0.57.1\` (delays already-cut release CI gate for a narrow startup-window visual defect); deferring indefinitely to backlog.
- **(10121)=a (2026-12-28):** Scope covers the daemon \`503\` self-reloading HTML boot page plus an isolated Electron \`settleReload\` \`5xx\` reload guard only; keep \`dashboard-session-swap.js\` and \`dashboard-shell-host.js\` unmodified, and leave wiring the Electron translucent reload overlay onto in-app runtime-update \`_applying\` out of scope.
  - *Rejected:* Adding Electron reload-overlay wiring for in-app \`_applying\` updates in the same ticket (broadens scope into cutover consent/decline and origin-move paths in \`main.cjs\`).
- **(10122)=a (2026-12-28):** Localize the \`503\` HTML boot-wait page copy and all 7 startup-stage labels across all 11 \`wsi18n\` locale tables (\`agents-plugin-tool/internal/wsi18n/tables/*.json\`, with English fallback), reading theme and language from existing cookie helpers (\`requestTheme\`, \`requestLang\`).
  - *Rejected:* Hardcoding compact ko/en strings inline without adding 11-locale \`wsi18n\` keys.
- **(10123)=ok (2026-12-28):** Exact pre-ready HTML negotiation, framing/CSP, self-reload polling, and Electron \`5xx\` recovery contract:
  - **Content negotiation (pre-swap and aborted branches in \`startup_http.go\`):** Serve \`503\` inline HTML ONLY when method is \`GET\` or \`HEAD\`, path is NOT \`/health\`, \`/api/daemon/startup-status\`, \`/mcp/session\`, or \`/api/*\`, AND request indicates document/iframe navigation (\`Sec-Fetch-Mode: navigate\` or \`Sec-Fetch-Dest: document|iframe\`; when both \`Sec-Fetch-*\` headers are absent, fallback to \`Accept\` containing \`text/html\`). Every other request retains the exact existing HTTP status code and JSON body.
  - **Headers and CSP:** Send \`Cache-Control: no-store\`, \`X-Content-Type-Options: nosniff\`, and call \`admitShellFrame\` with an inline-only CSP permitting same-origin shell framing (\`default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'\` [or per-response nonce]; \`connect-src 'self'; frame-ancestors 'self'\`).
  - **Self-recovery loop and visuals:** Inline script polls same-origin \`/health\` every \`500ms–1s\` (\`cache: 'no-store'\`), updating visible stage/progress from the \`503\` JSON snapshot, continuing through transient network errors during listener restart with NO 10s give-up cap (supporting slow cutovers), and calling \`location.reload()\` when \`/health\` returns \`200\`, guarded by a minimum delay / \`sessionStorage\` rapid-reload backoff guard. Inline CSS matches existing reload-overlay / splash visual language using \`requestTheme\` dark/light tokens (\`#141518\`/\`#1e2024\` dark, \`#f3f3f0\` light).
  - **Shell iframe contract:** No edits to \`dashboard-session-swap.js\` or \`dashboard-shell-host.js\` (when the frame self-reloads onto the real page, the real page posts \`ready\` and \`dashboard-shell-shortcuts.js\` resends settings/shown).
  - **Electron \`5xx\` defense-in-depth:** In \`agents-plugin-tool/desktop/electron/main.cjs\`, read \`httpResponseCode\` in the \`did-navigate\` handler and track a dedicated flag (e.g., \`lastNavHttpError = httpResponseCode >= 500\`, cleared on \`< 500\` including \`-1\` non-HTTP) consulted ONLY in \`settleReload\` alongside \`loadFailed || rendererGone\`, leaving \`loadFailed\` and \`dashboardUnhealthy()\` untouched.
  - *Rejected:* Global \`Accept\`-only sniffing (risks breaking API callers), default \`writeHTMLStatus\` \`frame-ancestors 'none'\` / \`X-Frame-Options: DENY\` (blanks shell iframe), duplicate \`/health\` waiting wrapper in \`dashboard-session-swap.js\`, reusing \`loadFailed\` for HTTP \`>= 500\` (breaks \`startReload()\` and reload shortcuts via \`dashboardUnhealthy()\`).
- **(10124)=ok (2026-12-28):** Standalone single-phase bug ticket \`261228-bug-daemon-reload-html-boot-page\` targeting \`v0.57.2\` on \`develop\` (branching from \`develop\`, not \`release/0.57.1\`), strict **T0** compatibility, appending the next free ledger row in \`ai-docs/manuals/release-compatibility.md\` at land time (currently Row 144 after in-flight Rows 140 and 143; never renumber existing rows).

## Constraints

- **Compatibility tier:** Strict **T0** (backward-compatible patch/minor change) per \`ai-docs/manuals/release-compatibility.md\` (extending surface Row 128). Existing JSON callers (\`/health\`, \`/api/daemon/startup-status\`, \`/mcp/session\`, and non-navigation \`fetch()\` / API clients) must continue receiving the exact existing status codes and JSON bytes.
- **No external assets pre-ready:** During the pre-ready window the startup handler serves no static asset routes; the \`503\` HTML response must be fully self-contained (inline CSS/JS, same-origin \`/health\` polling only).
- **Shell iframe framing trap:** \`writeHTMLStatus\` (\`agents-plugin-tool/internal/wsdashboard/page_history_routes.go\`) defaults to \`frame-ancestors 'none'\` and \`X-Frame-Options: DENY\`, which blanks the dashboard shell iframe. Framing headers must explicitly allow same-origin shell framing via \`admitShellFrame\` (\`frame-ancestors 'self'\`).
- **Electron \`loadFailed\` side-effect trap:** In \`agents-plugin-tool/desktop/electron/main.cjs\`, \`loadFailed\` feeds \`dashboardUnhealthy()\`, which causes \`startReload()\` to return false and diverts reload shortcuts to \`recover()\`. Never set \`loadFailed\` on HTTP \`>= 500\` \`did-navigate\`.
- **Out of scope (deferred per \`(10121)=a\`):** Wiring the Electron translucent reload overlay onto in-app runtime-update \`_applying\` state (\`runtime-manager-updates.cjs\` / \`runtime-manager-recovery.cjs\` / \`main.cjs\` cutover consent & origin-move paths), and editing \`dashboard-session-swap.js\` or \`dashboard-shell-host.js\`.
- **Conventions:** Follow \`ai-docs/manuals/release-compatibility.md\`, \`ai-docs/manuals/testing.md\`, \`ai-docs/manuals/performance.md\`, \`ai-docs/manuals/frontend-authoring.md\`, \`ai-docs/manuals/dashboard-style.md\`, and \`ai-docs/manuals/shipped-surface-boundary.md\`.
- **Test wait discipline:** Follow \`rule.unified-test-wait-criteria\` (condition-based waits, no raw sleeps or fixed deadline loops).
- **Confidentiality:** No external/proprietary repo names, paths, or screenshots; synthetic/repo-owned fixtures only.

## Prior Art

- Pre-ready HTTP handler and tests: \`agents-plugin-tool/internal/wsdashboard/startup_http.go\`, \`startup_http_test.go\`, \`daemon_reload_test.go\`, \`daemon_reload_browser_test.go\`.
- Same-origin framed HTML error precedent: \`admitShellFrame\` in \`agents-plugin-tool/internal/wsdashboard/page_history_routes.go\`, \`session_finding.go\`, \`dev_hold_test.go\`.
- Boot stage metadata, palette, theme/lang cookies: \`agents-plugin-tool/internal/wssplash/event.go\`, \`splash_windows.go\`, \`wsdashboard/theme.go\` (\`requestTheme\`), \`lang.go\` (\`requestLang\`), \`pwa.go\` (\`themeColorDark\`/\`themeColorLight\`), \`internal/wsi18n/tables/*.json\`.
- Reload overlay UI & copy: \`agents-plugin-tool/desktop/ui/reload-overlay.html\`, \`.css\`, \`.js\`; Electron shell & tests: \`desktop/electron/main.cjs\`, \`desktop/test/main.test.cjs\`, \`main-renderer-recovery.test.cjs\`, \`reload-overlay.test.cjs\`.
- Dashboard shell iframe lifecycle: \`dashboard-shell-host.js\`, \`dashboard-shell-bridge.js\`, \`dashboard-shell-shortcuts.js\`, \`dashboard-session-swap.js\`.

## Phases

### Phase 1: Pre-ready HTML boot page and Electron 5xx reload recovery

Implement the settled contract from \`## Decisions\` (\`(10118)\`, \`(10121)\`–\`(10124)\`):

1. **Daemon pre-ready HTML boot page (\`startup_http.go\` + \`wsi18n\`):**
   - Add startup boot-page copy and all 7 boot-stage labels across all 11 \`agents-plugin-tool/internal/wsi18n/tables/*.json\` tables (with English fallback).
   - In \`agents-plugin-tool/internal/wsdashboard/startup_http.go\`, add document-navigation detection on both the pre-swap default branch and the aborted branch: serve \`503\` self-contained inline HTML only for \`GET\`/\`HEAD\` requests outside \`/health\`, \`/api/daemon/startup-status\`, \`/mcp/session\`, and \`/api/*\` matching \`Sec-Fetch-Mode: navigate\`, \`Sec-Fetch-Dest: document|iframe\`, or (when both \`Sec-Fetch-*\` headers are absent) \`Accept\` containing \`text/html\`. Keep every other request on the exact existing status and JSON response.
   - Emit \`Cache-Control: no-store\`, \`X-Content-Type-Options: nosniff\`, and same-origin framing via \`admitShellFrame\` (\`frame-ancestors 'self'\`, strict inline-only CSP).
   - Render dark/light inline styling from \`requestTheme\` matching the reload-overlay / splash visual language, localized via \`requestLang\` + \`wsi18n\`, with an inline script that polls same-origin \`/health\` every \`500ms–1s\` (\`cache: 'no-store'\`), updates visible stage/progress on \`503\`, keeps retrying across transient connection failures without a 10s give-up timeout, and calls \`location.reload()\` on \`200\` behind a rapid-reload backoff/loop guard.
2. **Electron \`settleReload\` \`5xx\` defense-in-depth (\`desktop/electron/main.cjs\`):**
   - Capture \`httpResponseCode\` in the main-frame \`did-navigate\` handler into a dedicated boolean (set on \`httpResponseCode >= 500\`, cleared on \`< 500\` including \`-1\` non-HTTP) without mutating \`loadFailed\` or affecting \`dashboardUnhealthy()\` / \`startReload()\` / reload shortcuts.
   - Consult that dedicated flag in \`settleReload\` alongside \`loadFailed || rendererGone\` so a same-origin \`5xx\` page always reloads once the daemon settles.
3. **Compatibility ledger:**
   - Append a new **T0** row to \`ai-docs/manuals/release-compatibility.md\` (next free row number at land time; do not renumber existing rows), referencing Row 128 and targeting \`v0.57.2\`.
4. **Verification boundary:**
   - Go unit tests (\`agents-plugin-tool/internal/wsdashboard/startup_http_test.go\` + \`wsi18n\` table completeness tests) covering navigation vs non-navigation negotiation (\`/health\`, \`/api/*\`, \`/mcp/session\` exclusions, \`Sec-Fetch-*\` vs \`Accept\` fallback, \`GET\`/\`HEAD\` vs \`POST\`, pre-swap and aborted branches, \`admitShellFrame\` \`frame-ancestors 'self'\` + no \`X-Frame-Options: DENY\`, dark/light theme and 11-locale rendering, inline script markers).
   - Electron unit tests (\`agents-plugin-tool/desktop/test/main.test.cjs\` and/or \`main-renderer-recovery.test.cjs\`) proving \`did-navigate\` with \`httpResponseCode >= 500\` causes \`settleReload\` to reload on same origin, clears on \`200\` / \`-1\`, and does NOT set \`loadFailed\` or trip \`dashboardUnhealthy()\`.
   - Targeted browser test (Go-hosted browser test under \`internal/wsdashboard\`, e.g., extending \`daemon_reload_browser_test.go\` or \`shell_frame_browser_test.go\`) verifying an iframe navigation hitting the pre-ready handler renders the HTML boot page inside the shell iframe, self-recovers cleanly to the real session page when the daemon swaps to ready, and cleanly handles switching to another session (\`shLeave\`) while the boot page is displayed.

