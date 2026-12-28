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

## Constraints

- **Compatibility tier:** Target strict **T0** (backward-compatible patch/minor change) per \`ai-docs/manuals/release-compatibility.md\` (extending surface Row 128). Existing JSON callers (\`/health\`, \`/api/daemon/startup-status\`, \`/mcp/session\`, and non-navigation \`fetch()\` / API clients) must continue receiving the exact existing status codes and JSON bytes.
- **No external assets pre-ready:** During the pre-ready window the startup handler serves no static asset routes; any HTML response must be fully self-contained (inline CSS/JS, same-origin polling only).
- **Shell iframe framing trap:** \`writeHTMLStatus\` (\`agents-plugin-tool/internal/wsdashboard/page_history_routes.go\`) defaults to \`frame-ancestors 'none'\` and \`X-Frame-Options: DENY\`, which would blank the dashboard shell iframe. Framing headers must explicitly allow same-origin shell framing (\`admitShellFrame\` with \`frame-ancestors 'self'\`).
- **Electron \`loadFailed\` side-effect trap:** In \`agents-plugin-tool/desktop/electron/main.cjs\`, \`loadFailed\` feeds \`dashboardUnhealthy()\`, which causes \`startReload()\` to return false and diverts reload shortcuts to \`recover()\`. Any Electron 5xx recovery guard must avoid mutating \`loadFailed\`.
- **Conventions:** Follow \`ai-docs/manuals/release-compatibility.md\`, \`ai-docs/manuals/testing.md\`, \`ai-docs/manuals/performance.md\`, \`ai-docs/manuals/frontend-authoring.md\`, \`ai-docs/manuals/dashboard-style.md\`, and \`ai-docs/manuals/shipped-surface-boundary.md\` where applicable.
- **Test wait discipline:** Follow \`rule.unified-test-wait-criteria\` (condition-based waits, no raw sleeps or fixed deadline loops).
- **Confidentiality:** No external/proprietary repo names, paths, or screenshots; synthetic/repo-owned fixtures only.

## Prior Art

- Pre-ready HTTP handler and tests: \`agents-plugin-tool/internal/wsdashboard/startup_http.go\`, \`startup_http_test.go\`, \`daemon_reload_test.go\`, \`daemon_reload_browser_test.go\`.
- Same-origin framed HTML error precedent: \`admitShellFrame\` in \`agents-plugin-tool/internal/wsdashboard/page_history_routes.go\`, \`session_finding.go\`, \`dev_hold_test.go\`.
- Boot stage metadata, palette, theme/lang cookies: \`agents-plugin-tool/internal/wssplash/event.go\`, \`splash_windows.go\`, \`wsdashboard/theme.go\` (\`requestTheme\`), \`lang.go\` (\`requestLang\`), \`pwa.go\` (\`themeColorDark\`/\`themeColorLight\`).
- Reload overlay UI & copy: \`agents-plugin-tool/desktop/ui/reload-overlay.html\`, \`.css\`, \`.js\`; Electron shell & tests: \`desktop/electron/main.cjs\`, \`desktop/test/main.test.cjs\`, \`main-renderer-recovery.test.cjs\`, \`reload-overlay.test.cjs\`, \`runtime-manager.test.cjs\`.
- Dashboard shell iframe lifecycle: \`dashboard-shell-host.js\`, \`dashboard-shell-bridge.js\`, \`dashboard-shell-shortcuts.js\`, \`dashboard-session-swap.js\`.

## Open Decision Queue

Last ID: (10125)

- (10121) [open] [policy] Fix scope — whether to include in-app runtime-update (\`_applying\`) Electron overlay wiring in this ticket
  - Context: Serving a self-reloading 503 HTML boot page for document/iframe navigations in \`startup_http.go\` plus an isolated Electron \`settleReload\` 5xx guard already eliminates raw JSON exposure across browser tabs, shell iframes, older \`v0.57.0\` shells, F5 reloads, and in-app runtime updates. Separately, in-app runtime updates (\`runtime-manager-updates.cjs\`) currently suppress health watch during \`_applying\` and do not drive the Electron translucent reload overlay; wiring the overlay onto \`applying:true\` also touches cutover consent/decline and origin-move paths in \`main.cjs\`.
  - Options:
    - a (Recommended): Daemon 503 HTML boot page + isolated Electron \`settleReload\` 5xx reload guard only (keep dashboard session-swap/shell-host untouched; leave in-app \`_applying\` overlay wiring out of scope for a separate follow-up if ever desired).
    - b: Option a PLUS wire the Electron translucent reload overlay to in-app runtime update \`applying:true\` (covering progress mirroring, cutover consent/decline, and origin move).

- (10122) [open] [policy] Localization scope for the 503 HTML boot-wait page
  - Context: \`requestLang\` and \`requestTheme\` are cookie-based and usable pre-ready. \`wsi18n\` currently has no startup-stage keys, while the app maintains 11 locale JSON tables under \`internal/wsi18n/tables/*.json\` (and \`desktop/ui/reload-overlay.js\` embeds ko/en only).
  - Options:
    - a (Recommended): Add startup boot-page copy and stage labels across all 11 \`wsi18n\` locale tables (with English fallback), matching app-wide localization standards and respecting theme/lang cookies.
    - b: Embed compact ko/en strings directly in the startup HTML template without adding 11-locale \`wsi18n\` keys.

- (10123) [open] [technical] Exact content negotiation, framing/CSP headers, self-reload polling, shell-iframe non-modification, and isolated Electron 5xx flag
  - Choose \`GET/HEAD non-API navigation negotiation + admitShellFrame(frame-ancestors 'self') + inline /health poll with loop guard + zero session-swap/shell-host edits + dedicated settleReload-only 5xx flag\` over \`global Accept-only sniff, writeHTMLStatus default DENY, session-swap /health wait wrapper, or reusing loadFailed\` — path-excluding \`/health\`, \`/api/*\`, and \`/mcp/session\` protects JSON callers even with permissive \`Accept\`; \`admitShellFrame\` prevents blank iframes; self-reload to real page re-emits \`ready\` so \`dashboard-shell-shortcuts.js\` resends settings/shown without extra swap logic; and isolating the Electron 5xx flag prevents \`dashboardUnhealthy()\` from breaking \`startReload()\` and shortcuts during reload.
  - Details:
    - Serve 503 inline HTML only when method is \`GET\` or \`HEAD\`, path is NOT \`/health\`, \`/api/daemon/startup-status\`, \`/mcp/session\`, or \`/api/*\`, AND request indicates document navigation (\`Sec-Fetch-Mode: navigate\` or \`Sec-Fetch-Dest: document|iframe\`; when both \`Sec-Fetch-*\` headers are absent, fallback to \`Accept\` containing \`text/html\`). Apply consistently to both pre-swap and aborted branches of \`startup_http.go\`. All other requests retain exact existing status/JSON.
    - Headers: \`Cache-Control: no-store\`, \`X-Content-Type-Options: nosniff\`, \`admitShellFrame\` with strict inline-only CSP (\`default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline' [or nonce]; connect-src 'self'; frame-ancestors 'self'\`).
    - Recovery loop: inline script polls same-origin \`/health\` every 500ms–1s (\`cache: 'no-store'\`), updating visible stage/progress from 503 JSON, continuing on network error during listener restart (no 10s give-up timeout, supporting slow cutovers), and calling \`location.reload()\` upon HTTP 200 with a minimum delay / \`sessionStorage\` backoff guard against rapid reload loops.
    - Visual styling matches existing reload-overlay / splash palette using \`requestTheme\` dark/light tokens (\`#141518\`/\`#1e2024\` dark, \`#f3f3f0\` light).
    - No edits to \`dashboard-session-swap.js\` or \`dashboard-shell-host.js\`; add targeted verification covering picking another session (\`shLeave\`) while the boot page is displayed.
    - In \`desktop/electron/main.cjs\`, read \`httpResponseCode\` from \`did-navigate\` and set a dedicated flag (e.g., \`lastNavHttpError = httpResponseCode >= 500\`) cleared on \`< 500\` (including \`-1\` non-HTTP), consulted only in \`settleReload\` alongside \`loadFailed || rendererGone\`.

- (10124) [open] [announced] Ticket placement, target release, and compatibility ledger row
  - Citation: Owner \`(10118)=a\`, \`AGENTS.md\` release/ticket conventions, \`ai-docs/manuals/release-compatibility.md\`.
  - Standalone single-phase bug ticket \`261228-bug-daemon-reload-html-boot-page\` targeting \`v0.57.2\` on \`develop\` (branching from \`develop\`, not \`release/0.57.1\`), strict **T0** compatibility, appending the next free ledger row in \`ai-docs/manuals/release-compatibility.md\` at land time (currently Row 144 after in-flight Rows 140 and 143; do not renumber existing rows).

- (10125) [open] [policy] Ready promotion and remote execution handoff
  - Context: After settling \`(10121)\`–\`(10124)\`, this actionable ticket can either be promoted immediately to \`ready/\` (local Sage Design + Completeness review) and pushed to Home Main's \`v0.57.2\` queue, or parked in \`todo/\` backlog.
  - Options:
    - a (Recommended): Promote immediately to \`ready/\` locally via Sage review and hand off to Home Main for \`v0.57.2\` implementation.
    - b: Keep in \`todo/\` backlog for now.

## Phases

### Phase 1: Pre-ready HTML boot page and Electron 5xx reload recovery

- **Goal:** Eliminate raw \`503\` JSON exposure for human-facing document and iframe navigations during daemon startup/reload while preserving strict T0 JSON compatibility for all API, health, and MCP callers, and prevent the Electron shell from stranding a \`503\` top-level page after \`settleReload\`.
- **Scope:** To be finalized from settled Open Decision Queue items \`(10121)\`–\`(10124)\` before moving out of draft.
- **Verification boundary (expected):**
  - Go unit tests in \`agents-plugin-tool/internal/wsdashboard/startup_http_test.go\` covering navigation vs non-navigation content negotiation (including \`/health\`, \`/api/*\`, \`/mcp/session\` exclusions, \`Sec-Fetch-*\` vs \`Accept\` fallback, \`GET\`/\`HEAD\` vs \`POST\`, aborted branch, \`frame-ancestors 'self'\` framing header, theme/lang rendering, and self-reload script markers).
  - Targeted Electron tests in \`agents-plugin-tool/desktop/test/main.test.cjs\` / \`main-renderer-recovery.test.cjs\` verifying \`did-navigate\` HTTP \`>= 500\` triggers reload in \`settleReload\` without setting \`loadFailed\` or tripping \`dashboardUnhealthy()\`.
  - Targeted browser/Playwright or Go-hosted browser check verifying iframe navigation during pre-ready startup renders the HTML boot page inside the shell iframe, self-recovers cleanly when the daemon swaps to ready, and cleanly handles switching to another session (\`shLeave\`) mid-boot.
  - Compatibility ledger updated in \`ai-docs/manuals/release-compatibility.md\` (T0, next free row at land time).

