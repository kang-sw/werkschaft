---
title: "지연 기록 UI 개편 (UI 10건 + 서버 단기 HTTP API 0.4초 기준 10건)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 2d9cceb20d68d952
sage-review-completeness-reviewed: 2d9cceb20d68d952
completed: 2026-12-14
---

# Latency Log UI Overhaul (UI 10-Entry + Daemon-Global 10-Slot >=400ms Short Dashboard HTTP API Ring)

## Background

The dashboard gear menu currently exposes a client-side UI stall log ("UI stall log" / "UI 지연 기록", dialog title "UI stall recorder" / "UI 지연 비행 기록기", in `dashboard-jank.js:5,8,22,28,838,1170-1195`, `dashboard-lifecycle.js:276,313`, `ko.json/en.json:2161,2170`) that records only browser-side UI slow frames/interactions. When the dashboard feels sluggish during interactive navigation (such as session switching fragment fetches or whiteboard topic/panel queries), users cannot tell from that dialog whether the pause happened in the browser UI or in a slow short-lived dashboard HTTP handler on the daemon.

Adding a fixed-size, zero-disk-I/O, daemon-global 10-entry in-memory ring buffer for slow short dashboard HTTP requests (`>= 400ms`) and uniting it with the existing UI latency log inside a renamed "Latency Log" / "지연 기록" dialog gives immediate side-by-side diagnosis of UI vs. server responsiveness without adding background polling, SSE overhead, or disk writes.

## Decisions

- **`(3835)=b` (confirmed 2026-12-14):** Scope Phase 1 server latency recording strictly to **short-lived dashboard HTTP API requests** (for example, session-switch fragments, whiteboard topic/panel queries, rail/session list endpoints, and other short request/response routes). Exclude long-lived connections (SSE streams, WebSockets, terminal/proxy upgrades, long-streaming endpoints) and leave short MCP tool calls out of Phase 1 (deferred to a potential follow-up if needed).
- **`(3836)=a` (confirmed 2026-12-14):** Store server slow requests in a **daemon-global fixed 10-slot in-memory ring buffer** (newest/bounded 10 entries across the daemon, tagging each entry with its associated session label when resolvable) and fetch a snapshot **only when the user opens the Latency Log modal** (plus explicit refresh/clear inside the modal; zero polling and zero SSE push while the modal is closed).
- **`(3846)=ok` (confirmed 2026-12-14):**
  - **Compatibility tier: Pure T0 (transparent).** Additive read/clear HTTP endpoint(s) plus a daemon-RAM fixed 10-slot ring buffer with **zero disk writes** and **zero on-disk schema changes**. Against an older daemon that lacks the new endpoint (404), the UI server section degrades gracefully with a safe fallback message without breaking the UI latency tab/section.
  - **Measurement, exclusion, and privacy rules:**
    * Record only completed short-lived dashboard HTTP requests whose end-to-end handler duration is **`>= 400ms`**.
    * Exclude SSE (`sse.go:578`), WebSocket/terminal upgrades (`terminal_routes.go:314`), proxy/streaming upgrades (`proxy.go:209`), and any other long-lived/hijacked streaming routes.
    * Any `http.ResponseWriter` wrapper used to capture status code and completion timing MUST preserve optional Go interfaces (`http.Flusher`, `http.Hijacker`, `http.ResponseController` / `Unwrap() http.ResponseWriter`) so SSE, terminal WebSockets, and proxy upgrades never lose flushing or hijacking capability.
    * Record **only** sanitized metadata per entry: route template/path pattern (never raw query strings), HTTP method, HTTP status code, duration (ms), completion timestamp, and best-effort session label (never query parameters, request/response bodies, cookies, tokens, or auth headers).
  - **UI & modal behavior:**
    * Rename the gear menu item and dialog title to **"Latency Log"** / **"지연 기록"** (updating `en.json`, `ko.json`, and all sibling locale tables under `agents-plugin-tool/internal/wsi18n/tables/`).
    * Fetch the daemon's 10-entry server latency snapshot only on modal open (and on manual refresh inside the modal); zero background polling or SSE traffic while closed.
    * Display **UI latency (up to 10 entries)** and **Server latency (>=400ms, up to 10 entries)** in distinct tabs or sections inside the dialog.
    * **Copy** exports both the UI latency entries and the Server latency entries together in a clean diagnostic text block; **Clear** clears each domain cleanly (per-section clear, with an endpoint to clear the daemon server ring when clearing the server section).
- **`(3880)` (auto-confirmed, `announced`):** Restrict the server latency log endpoint to `localViewer(r)` only — deny non-local viewers early with `403` in `accessGuard` alongside `LockMetricsPath`/`SelfMetricsPath` (`access.go:239-245`) and guard in the handler, require the normal `accessGuard` localhost cookie (not `accessExempt`), reject `crossSiteFetch(r) || (Origin != "" && !sameOrigin(r))` on `GET`/`HEAD`, and require `TrustedWrite(r)` (`localViewer && sameOrigin`) plus `!crossSiteFetch(r)` on clear. *Citation:* the Latency Log gear menu is already gated on `data-sysopen` (`dashboard-lifecycle.js:279`, `SysOpen: localViewer(r)` in `fragment_route.go:200,259`), daemon-global metrics routes are `localViewer`-only (`access.go:239-245`, `self_metrics.go:145-158`), and daemon-global clearable history routes enforce `TrustedWrite(r)` (`alert_history.go:174-185`).
- **`(3881)` (auto-confirmed, `technical`):** Expose a single exported route constant `ServerLatencyLogPath = "/api/self/latency-log"` supporting `GET`/`HEAD` (snapshot) and `DELETE` (clear) over a split `POST /api/self/latency-log/clear` or `/api/latency-log` path. *Reasoning:* aligns with the sibling daemon-self diagnostic namespace (`SelfMetricsPath = "/api/self/metrics"`, `self_metrics.go:18`) and the single-resource `GET`/`HEAD`/`DELETE` snapshot+clear pattern (`handleAlertHistory`, `alert_history.go:186,202`), leaving one constant to register and exclude from self-recording.
- **`(3882)` (auto-confirmed, `announced`):** Retain both existing **Copy Markdown** and **Copy JSON** buttons (`dashboard-jank.js:1194-1197`) and update both `formatMarkdown()` and `formatJSON()` to include UI latency and Server latency together; keep `schema: "wsdashboard.jank.v1"` in `formatJSON()` with an additive `serverLatency` field. *Citation:* `dashboard-jank.js:1194-1197` already exposes both export buttons, `dashboard-frontend-dump-collect.js:213` and `testdata/jank-recorder.test.cjs:948` consume `WsJank.formatJSON()` expecting `wsdashboard.jank.v1`, and `(3846)=ok` requires Pure T0 additive compatibility without dropping existing export capability.
- **`(3883)` (auto-confirmed, `announced`):** Restrict server timing instrumentation strictly to authenticated browser/dashboard HTTP routes by bypassing the wrapper before `next.ServeHTTP` for every `accessExempt(r)` route (`localhost_auth.go:95-128`), machine/endpoint-bearer requests, internal/non-dashboard routes (`/holders`, `/support`, `/agents/`, `/debug/pprof/`, `/internal/`, `/meta/`, extension ingress `/api/ext/.../webhook/*` and `/api/ext/.../oauth/*`, `ServerLatencyLogPath`), and streaming/upgrade routes; construct recorded route labels strictly from exact registered patterns plus a fixed allowlist of normalized sub-route templates (collapsing unknown tails to pattern + `/*`, never echoing raw path segments). *Citation:* required to enforce `(3835)=b` (short dashboard HTTP APIs only) and `(3846)=ok` (sanitized route templates, zero secrets/raw paths) against `localhost_auth.go:95-128`, `extension_ingress_routes.go:22`, and `page_routes.go:55-440`.
- **`(3884)` (auto-confirmed, `technical`):** Use a two-tab modal layout (`UI` and `Server`) with per-active-tab **Clear** (and on-demand **Refresh** for the Server tab) over stacked sections; represent the additive `serverLatency` field in `formatJSON()` with an explicit status discriminant (`"not_fetched"` | `"ok"` | `"unsupported"` | `"error"`) so synchronous `dashboard-frontend-dump-collect.js:213` exports never trigger a fetch and stay distinct from an empty snapshot; reuse the status-capturing `ResponseWriter` wrapper via `sync.Pool` (bypassed for excluded routes and never returned to pool if hijacked) while forwarding `Unwrap()`, `http.Flusher`, `http.Hijacker`, and `io.ReaderFrom`. *Reasoning:* fits the existing master-detail modal cleanly without doubling scroll height or leaving Clear ambiguous, keeps `formatJSON()` synchronous and T0-safe, and achieves steady-state zero-alloc fast-path timing without breaking `http.ServeContent` or streaming handlers.
- **Rejected:**
  - `(3835)` option (a): Instrumenting short MCP tool calls in Phase 1 (owner explicitly scoped this tool to diagnosing frontend/dashboard HTTP responsiveness such as session-switch fragments and whiteboard topic queries).
  - `(3836)` option (b): Per-session 10-slot server rings (hides cross-session daemon lock/disk contention and increases memory footprint).
  - `(3881)` alternative: Split `POST /api/self/latency-log/clear` or top-level `/api/latency-log` paths (duplicates route constants and breaks symmetry with `SelfMetricsPath` and `handleAlertHistory`'s single-path `GET`/`DELETE` contract).
  - `(3882)` alternative: Removing `Copy JSON` or collapsing to a single Copy button (would drop existing export functionality and break `dashboard-frontend-dump-collect.js:213` expectations).
  - `(3884)` alternative: Stacked UI + Server sections inside the master-detail modal (awkwardly splits two independent master-detail lists and requires duplicate Clear controls or ambiguous single-Clear behavior) and unpooled per-request wrapper allocation (escapes to heap on every fast request).
  - Streaming server slow-request alerts over SSE or polling while the modal is closed (unnecessary wakeups and traffic).
  - Persisting latency ring entries to disk (violates `release-gate-daemon-file-io-20261117` zero hot-path file I/O).
  - Recording raw query strings, payloads, or authentication headers in server latency entries (privacy/secret-leakage risk).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- **Hot-path overhead & zero file I/O (`release-gate-daemon-file-io-20261117`, `performance.md`):**
  - Fast requests (`< 400ms`) must incur near-zero overhead: bypass wrapper allocation completely for excluded routes; reuse the status-capturing `ResponseWriter` wrapper via `sync.Pool` for eligible dashboard routes so steady-state `< 400ms` requests perform zero per-request heap allocations, zero mutex contention on the ring, zero session-index lookups, and zero disk I/O.
  - The server ring is strictly bounded to **10 entries** in daemon RAM.
- **ResponseWriter interface preservation:** Use a single `sync.Pool`-reused wrapper struct that implements `Unwrap() http.ResponseWriter`, `Flush()` and `Hijack()` (delegating via `http.NewResponseController(w.ResponseWriter)` so `Hijack()` returns `http.ErrNotSupported` when the underlying writer does not support it), and `ReadFrom(io.Reader)` (delegating to an underlying `io.ReaderFrom` or falling back to `io.Copy`) so SSE (`sse.go:578`), terminal WebSockets (`terminal_routes.go:314`), proxy streaming (`proxy.go:209`), and `http.ServeContent` static asset fast paths work cleanly without a wrapper-type matrix. Never return a wrapper to `sync.Pool` after `Hijack()` succeeds.
- **i18n parity:** Populate all new/renamed latency log keys across `agents-plugin-tool/internal/wsi18n/tables/en.json` and all 10 sibling locale tables (`TestOtherTablesHoldEveryEnglishKey`).
- **Frontend contract & fast verification (`frontend-fast-verify-policy-20261213`, `no-local-go-test-v3-20261116`):**
  - Pass `internal/frontendcontract` with zero new `allowlist.tsv` debt (no leaked timers/listeners, no sync layout thrash, borderless tonal styling per `dashboard-style.md`).
  - Never run local `go test` on Windows V3. Run Go tests on `w5090` via `ws/exec.locked(profile: "w5090", sync_mode: "incremental", sync_dirs: ["agents-plugin-tool"], ...)`, with `GOMAXPROCS=8 go test -p 2 -parallel 4`. Never run unfiltered `go test -tags browser ./internal/wsdashboard`.

## Prior Art

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-jank.js:5,8,22,28,838,1170-1195` and `dashboard-lifecycle.js:276,313` — existing client-side UI latency/jank ring, modal dialog, copy/clear controls, and gear menu wiring.
- `agents-plugin-tool/internal/wsdashboard/access.go:241`, `self_metrics.go:182`, `sse.go:578`, `proxy.go:209`, `terminal_routes.go:314` — dashboard HTTP middleware, metrics, and streaming/upgrade handlers.
- `agents-plugin-tool/internal/wsi18n/tables/ko.json:2161,2170` and `en.json:2161,2170` — existing jank-log translation keys.

## Prior Decisions

- `0562e43346` (2026-12-14, commit): "Ready-to-Merge packet from UI Lead (id:manhuntcanningcoltcathedral); independent code-review-lite CLEAR." — bearing: supports
- `5f3adf73fe` (2026-12-13, commit): "Use direct intake and continuous dashboard dispatch so per-call ServeStdio teardown cannot replace or revoke the proof being measured. Preserve resilience test ring count and latency assertions." — bearing: supports
- `c77435f988` (2026-12-10, commit): "Reuse SelfSampler and the lock-metrics clock seam to avoid new storage, per-query sampling, and per-tick file-map allocations. Live totals and top sites share one FileIOCounters snapshot per GET." — bearing: supports
- `261209-feat-exec-lock-resource-telemetry-backend` (2026-12-09, commit): "Leaf F for 261209-feat-exec-lock-resource-telemetry-backend, scoped to F1-F4 (five Important findings across the two reports). Preserve T0 additive compatibility; no frontend, hello Features, or..." — bearing: supports
- `261208-feat-ws-dashboard-loaf-phase4-slicing-and-attribution` (2026-12-08, Decisions): "**Compatibility Tier: `T0 (transparent)`** per `ai-docs/manuals/release-compatibility.md`: - Every change is client-side browser JS (`wsdashboard/assets/`, `wswhiteboard/assets/`) or additive..." — bearing: constrains
- `0b5ac84481` (2026-12-06, commit): "A closed UI Stall Recorder left its inner aria-modal element visible to :not([hidden]) selectors inside a hidden scrim, permanently yielding scenery." — bearing: constrains
- `261128-feat-ws-dashboard-control-mcp-api` (2026-11-28, commit): "Implements Phase 3 of 261128-feat-ws-dashboard-control-mcp-api: staged ws/daemon.screenshot (Tier A native Tauri WebView capture, Tier B optional runtime Playwright route render, Tier C honest..." — bearing: supports
- `261116-feat-ws-dashboard-localhost-token` (2026-11-17, commit): "Keep the overall T1 patch posture: old machine callers retain their existing handler checks; old browser shells display the gate; no shared-store or endpoint shape changes." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsdashboard/` Go ring/middleware/routes + `assets/dashboard-jank.js`, `dashboard-jank.css`, `dashboard-lifecycle.js` + 11 `agents-plugin-tool/internal/wsi18n/tables/` files |
| scope.surface | cross-module | Daemon HTTP snapshot/clear API consumed by dashboard UI plus `wsi18n` locale tables |
| scope.new_public_symbol | yes | `ServerLatencyLogPath = "/api/self/latency-log"` in `agents-plugin-tool/internal/wsdashboard/` (matching `SelfMetricsPath` / `LockMetricsPath`); additive `WsJank` modal/server-snapshot helpers |
| scope.new_type_contract | yes | JSON schema for server latency snapshot/clear endpoints and unified Latency Log export/UI model |
| scope.test_surface | new-files | New Go unit tests in `agents-plugin-tool/internal/wsdashboard/` alongside existing `testdata/jank-recorder.test.cjs` and `wsi18n/keys_test.go` |
| complexity.reuse_points | confirmed | Reuses `WsJank` (`dashboard-jank.js`), `jankMenuMount` (`dashboard-lifecycle.js:277`), `accessGuard` (`access.go:222`), and `self_metrics.go:182` lock/snapshot pattern |
| complexity.side_effect_risk | moderate | Wrapping dashboard HTTP mux risks `http.Flusher`/`http.Hijacker` breakage on SSE (`sse.go:578`), terminal WS (`terminal_routes.go:314`), and proxy (`proxy.go:209`) upgrades |
| risk.correctness | moderate | Lock-free fast path `< 400ms`, 10-slot ring wrap-around, and streaming exclusion require careful timing and concurrency handling |
| risk.fit | moderate | Spans classic JS (`dashboard-jank.js`, `dashboard-lifecycle.js`), CSS, Go middleware/routes, and 11 `wsi18n` tables under `frontendcontract` |
| risk.test | moderate | Injectable clock tests required per `testing.md` without `time.Sleep`, plus `frontendcontract` and `TestOtherTablesHoldEveryEnglishKey` |
| risk.security_or_contract | high | Middleware sees all dashboard requests (must strip queries/headers/cookies/tokens/bodies), clear/snapshot auth/CSRF boundaries, and T0 404 fallback |

## Phases

### Phase 1: Daemon-Global 10-Slot >=400ms Short HTTP Ring, Snapshot/Clear API, and Renamed Latency Log UI

**Goal:** Add a zero-disk-I/O, Flusher/Hijacker-safe daemon-global 10-entry ring buffer for completed short dashboard HTTP requests (`>= 400ms`), expose on-demand snapshot and clear endpoints, and overhaul the dashboard Jank Log into a unified "Latency Log / 지연 기록" modal displaying UI (10) and Server (10) latency side by side.

**Scope:**
1. **Daemon-global 10-slot slow HTTP ring buffer (`agents-plugin-tool/internal/wsdashboard/`):**
   - Implement a thread-safe, fixed-capacity 10-slot circular buffer storing completed short dashboard HTTP requests with `duration >= 400ms`.
   - Each entry records only sanitized metadata: allowlist-normalized route template (built strictly from exact registered mux patterns plus a fixed sub-route allowlist for prefix routes such as `/s/{session}`, `/s/{session}/fragment`, `/s/{session}/board/topics`, `/s/{session}/board/overview-agents`, `/s/{session}/files`, `/s/{session}/file`, `/s/{session}/fs/{op}`, `/s/{session}/git`, `/s/{session}/git/{action}`, `/s/{session}/history`, `/s/{session}/topic`, `/s/{session}/notes`, `/s/{session}/usage`, `/s/{asset}`, `/w/{worktree}`, `/api/alerts/{id}/{action}`, `/api/insights/jobs/{id}`, `/api/insights/reports/{id}`, etc.; unknown prefix tails collapse to `<pattern>/*` and **never** echo raw path segments, session reply IDs, worktree names, filenames, or secrets), HTTP method, status code, duration in milliseconds, completion timestamp (RFC 3339 / Unix ms), and best-effort human-readable session label (resolved from `d.index` only on the slow `>= 400ms` path when `/s/<validReplyID>...` matches; never falls back to raw paths or tokens). Never store query strings, headers, cookies, auth tokens, or request/response bodies.
   - Support atomic `Snapshot()` (newest-first up to 10 entries) and `Clear()`.
2. **Flusher/Hijacker/ReaderFrom-safe timing middleware & strict dashboard-only classifier:**
   - Hook timing at the dashboard HTTP middleware boundary inside `d.accessGuard(...)` (`daemon_http.go:169`) and run a fast eligibility classifier **before** wrapping `http.ResponseWriter`:
     * Immediately bypass wrapping and recording for every `accessExempt(r)` request (`localhost_auth.go:95-128`, excluding `RuntimeFetchPath`, `Meta*`, `/agents/by-token/`, `/nudge`, `LockWakePath`/`LockTelemetryPath`/`LockTransferTunePath`, `/internal/user-alert`, `/auth/*`, `/health`, `/mcp`, `/mcp/session`, extension ingress `/api/ext/.../webhook/*` and `/api/ext/.../oauth/*`, machine `SelfMetricsPath`, PWA), any request carrying machine/endpoint `Authorization: Bearer`, non-dashboard/internal routes (`/holders`, `/holders/`, `/support`, `/support/`, `/agents/`, `/debug/pprof/`, `/internal/`, `/meta/`, `/api/ext/.../webhook/`, `/api/ext/.../oauth/`, `ServerLatencyLogPath`), and known streaming/upgrade paths (`/events`, `/rail/events`, `/s/*/events`, `/s/*/terminals/*` WS/stream upgrades, `Upgrade` header).
     * For eligible short dashboard routes, borrow a single `sync.Pool`-reused status-capturing wrapper struct implementing `Unwrap() http.ResponseWriter`, `Flush()`/`Hijack()` (delegating through `http.NewResponseController(w.ResponseWriter)`, so `Hijack()` returns `http.ErrNotSupported` when unsupported), and `ReadFrom(io.Reader)` (forwarding to underlying `io.ReaderFrom` or falling back to `io.Copy`), time `next.ServeHTTP`, and return the wrapper to the pool afterward unless `Hijack()` was invoked.
     * Skip recording on completion if `duration < 400ms` (zero ring mutex acquisition, zero session lookup), if `Hijack()` was called, or if the response `Content-Type` is `text/event-stream` (catching any unexpected SSE/streaming handler).
3. **On-demand HTTP snapshot & clear endpoint (`ServerLatencyLogPath = "/api/self/latency-log"`, Pure T0):**
   - Register `ServerLatencyLogPath = "/api/self/latency-log"` on the dashboard mux (`daemon_http.go`, alongside `SelfMetricsPath`), supporting `GET`/`HEAD` (returning the newest-first up to 10-entry server ring plus threshold/capacity metadata) and `DELETE` (clearing the server ring and returning an empty/ok JSON response); answer `405` with `Allow: GET, HEAD, DELETE` for other methods.
   - Enforce `localViewer`-only access (`access.go:239-245` early `403` for non-local viewers plus `localViewer(r)` handler check), normal `accessGuard` localhost-cookie authentication (not `accessExempt`), `crossSiteFetch(r) || (Origin != "" && !sameOrigin(r))` rejection on `GET`/`HEAD`, and `TrustedWrite(r)` (`localViewer && sameOrigin`) plus `!crossSiteFetch(r)` on `DELETE`, with `Cache-Control: no-store` and `X-Content-Type-Options: nosniff`.
   - Exclude `ServerLatencyLogPath` itself from slow-request recording so opening, refreshing, or clearing the modal never pollutes the ring.
4. **Overhaul Jank Log UI -> "Latency Log / 지연 기록" (`dashboard-jank.js`, `dashboard-lifecycle.js`, CSS, i18n):**
   - Rename gear menu item and dialog title to "Latency Log" (`en.json`) / "지연 기록" (`ko.json`) and update all 11 locale tables in `agents-plugin-tool/internal/wsi18n/tables/` cleanly.
   - Keep client-side UI latency log bounded to the latest 10 entries (`STALL_CAP = 10` in `dashboard-jank.js:8`) and implement a two-tab modal layout (**UI** tab for browser stalls and **Server** tab for daemon HTTP `>= 400ms` entries, up to 10 entries each) while keeping `scrim.hidden` and `dialog.hidden` synchronized (per `0b5ac84481`).
   - Fetch `GET /api/self/latency-log` **only** when the modal opens (plus an explicit **Refresh** button for the Server tab inside the modal); perform zero background polling or SSE subscriptions while closed; handle 404/unavailable responses gracefully with a safe fallback state for T0 backward compatibility.
   - Keep both **Copy Markdown** and **Copy JSON** actions (`dashboard-jank.js:1194-1197`) and update both `formatMarkdown()` and `formatJSON()` to include UI latency and Server latency together:
     * `formatJSON()` keeps `schema: "wsdashboard.jank.v1"` and adds a discriminated `serverLatency` object: `{ status: "not_fetched", thresholdMs: 400, capacity: 10, entries: [] }` before any modal fetch (preserving synchronous, zero-I/O `dashboard-frontend-dump-collect.js:213` exports), `{ status: "ok", thresholdMs, capacity, fetchedAt, entries }` on snapshot success, `{ status: "unsupported", httpStatus: 404, entries: [] }` on 404, and `{ status: "error", httpStatus, message, entries: [] }` on transient failure.
     * `formatMarkdown()` renders a dedicated Server HTTP Latency section reflecting the same states (`not_fetched`, `unsupported`, `error`, empty, or newest-first entries).
   - Make **Clear** act unambiguously on the active tab (clearing the local UI ring when the UI tab is active, or calling `DELETE /api/self/latency-log` and refreshing state when the Server tab is active).
5. **Tests & Verification:**
   - Add Go unit tests (`agents-plugin-tool/internal/wsdashboard/`, zero `time.Sleep`, using injectable clock / fake duration per `ai-docs/manuals/testing.md`) covering:
     * 10-slot ring wrap-around, newest-first ordering, and `Clear()`.
     * `>= 400ms` threshold boundary (`399ms` ignored, `400ms` recorded).
     * Exclusion of `accessExempt` machine routes (e.g., slow `RuntimeFetchPath` / `/nudge`), slow extension-ingress webhook routes (`/api/ext/<id>/webhook/<secret>/...`), internal/non-dashboard routes (`/holders`, `/debug/pprof/`), SSE, WebSocket/terminal upgrade, proxy streaming routes, and `ServerLatencyLogPath`, plus `http.Flusher` / `http.Hijacker` / `io.ReaderFrom` / `Unwrap()` preservation on the pooled wrapper.
     * Strict allowlist route normalization and privacy sanitization (verify webhook-secret path, `/s/<replyID>/file?path=/secret/file.txt`, `/s/<replyID>/fs/stat`, unknown prefix tails, query strings, and auth headers never leak raw segments, filenames, secrets, or headers into recorded entries).
     * `GET`/`HEAD`/`DELETE /api/self/latency-log` auth/CSRF contract (`localViewer`-only 403/404, localhost cookie via `accessGuard`, `crossSiteFetch` & cross-origin rejection, `TrustedWrite` on `DELETE`, `405` on unsupported methods) and JSON schema.
     * `wsi18n` locale parity (`TestOtherTablesHoldEveryEnglishKey`).
   - Update/add JS unit tests (`agents-plugin-tool/internal/wsdashboard/testdata/jank-recorder.test.cjs`) covering synchronous `formatJSON()` (`wsdashboard.jank.v1` with `serverLatency.status === "not_fetched"` before modal open), unified Markdown & JSON export across `ok`/`unsupported`/`error` states, on-open server fetch, per-active-tab Clear (`UI` vs `Server`), and graceful 404 fallback.
   - Run all Go tests on `w5090` via `ws/exec.locked(profile: "w5090", sync_mode: "incremental", sync_dirs: ["agents-plugin-tool"], ...)`:
     * `GOMAXPROCS=8 go test -p 2 -parallel 4 ./internal/wsdashboard/... ./internal/wsi18n/... ./internal/frontendcontract/...`
   - Run local Windows-V3-safe frontend checks if applicable (`npm run --prefix agents-plugin-tool/frontend typecheck`, `npm run --prefix agents-plugin-tool/frontend test`, `node agents-plugin-tool/frontend/build.mjs --install`).
   - Record `### Result` on the branch and report `next: merge`.

### Result (17745e9976) - 2026-12-14

**Landed** (`6f0aef97c1..17745e9976`, branch `impl/develop/mace-yen-spool`):
- `b9e2444636` spine: `ServerLatencyLogPath = "/api/self/latency-log"`, 400ms inclusive threshold, 10-slot capacity, snake_case JSON shapes (`latency_log.go`).
- `e8d67ba4f7` Go: zero-value `serverLatencyRing` (fixed `[10]` + mutex, `now` clock seam, newest-first `Snapshot`, `Clear` returns removed count) as a `Daemon` value field. `serveTimed` runs only in `accessGuard`'s authenticated branches, so `accessExempt` routes are never wrapped. An allocation-free `latencyEligible` classifier bypasses Bearer, Upgrade, `Accept: text/event-stream`, SSE/terminal/proxy/fs-watch, internal/machine prefixes, extension ingress and the log route itself. A pooled `latencyWriter` forwards `Unwrap`/`Flush`/`FlushError`/`Hijack`/`ReadFrom`/`WriteString` and is never re-pooled after a hijack. The allowlist `latencyRoute` normalizer uses `r.Pattern` plus fixed `/s/{session}/...`, `/w/{worktree}`, alerts and insights templates, collapsing unknown tails to `*`. Session labels come from in-memory `d.labels` only (no `label.json` read). `handleServerLatencyLog` serves GET/HEAD/DELETE with the ticket's auth/CSRF contract, `405` with `Allow: GET, HEAD, DELETE`, `no-store` and `nosniff`; `accessGuard` returns an early non-local `403`. `remote_chat_routes.go` now walks the `Unwrap` chain to find `*remoteGuardWriter`, which the new inner wrapper had hidden.
- `69652b9cdc` UI: the Latency Log / 지연 기록 modal has UI and Server tabs (tablist semantics, arrow keys) and keeps `scrim.hidden`/`dialog.hidden` in sync. Fetches happen only on open, Refresh, or Server-tab Clear (DELETE then refetch), using a sequence counter and an AbortController so stale responses are dropped; there is no polling or SSE. `formatJSON()` keeps `wsdashboard.jank.v1` and adds `serverLatency` with status `not_fetched`/`ok`/`unsupported`/`error`. `formatMarkdown()` adds a `## Server HTTP Latency` section. Copy MD/JSON are kept. New and renamed keys are in all 11 `wsi18n` tables.
- `17745e9976` review repair: `FlushError` now propagates the underlying error. `serveTimed` skips wrapping for writers without `http.Flusher`, which keeps the `boundedCurlRecorder` fail-fast behavior intact. Six more streaming/WS routes are bypassed: scenery packs events, companion studio events, ext chat events, pi native-login events, pi login ws, and remote local ws.

**Verification** (HEAD `17745e9976`):
- w5090 `go build ./...` and `go vet ./internal/wsdashboard/`: exit 0; gofmt clean on the touched files.
- w5090 `go test -count=1 -p 2 -parallel 4 -run 'Latency|AccessGuard|SelfMetrics|DaemonCurl|Remote|SSE|Terminal|Proxy|Events|Guard|Login|Localhost|Jank|Scenery|Companion.*Studio|ExtChat|AlertHistory|Fragment|BoardTopics|Webcard|FrontendDump|Asset' ./internal/wsdashboard/`: ok, 1277 PASS, 0 FAIL. `go test -race -run Latency`: ok. The fast-path `AllocsPerRun` test asserts 0 allocs when not under race.
- w5090 `./internal/frontendcontract/...`: ok, no allowlist change. `./internal/wsi18n/...`: `TestOtherTablesHoldEveryEnglishKey` and `TestEveryEnglishKeyIsUsed` PASS. `TestEveryUsedKeyIsInTheEnglishTable` fails only on `js.remote.text.인터랙티브 카드` from the untouched `frontend/src/remote-chat/ui-strings.ts`; that key is absent from `en.json` on base and HEAD alike, so the failure predates this branch.
- Local `node frontend/build.mjs --install`: exit 0, 74 bundles, 0 warnings. `tsc -p tsconfig.json && tsc -p tsconfig.test.json`: exit 0. `node --test testdata/jank-recorder.test.cjs testdata/loaf-phase4-assets.test.cjs testdata/frontend-dump.test.cjs`: 64/64 pass.
- Review: `code-review-performance:medium` found nothing. `code-review-lite` raised 2 Important findings (FlushError swallowing; streaming routes and the non-Flusher daemon.curl contract), both fixed in `17745e9976`, and no Minor findings.

**Omitted / pre-existing:**
- An earlier unfiltered untagged `./internal/wsdashboard/...` sweep exceeded the 10m default timeout. A rerun with `-timeout 40m` was stopped after about 13m at the lead's request, under `frontend-fast-verify-policy-20261213`, and replaced by the targeted run above.
- The only package failures that sweep reported were also reproduced on base `6f0aef97c1`: `TestBoardJSONGoldenParity` (stale golden hashes) and `TestAssembleDashboardScriptsUTF16SourceMap` (the remote tree lacks the generated `lock-pool-classic.mjs`).
- `generate-package-assets.py --check` failed because the gitignored wsflow `wspackage/generated` assets were never generated in this worktree; this diff touches none of them.
- Not run: `npm run verify`'s `contract` step (local `go test`, forbidden under the V3 policy; `frontendcontract` ran on w5090 instead), any `-tags browser` suite, and a live visual check of the modal.

**Decisions:**
- Timing hooks into the authenticated branches of `accessGuard` rather than re-evaluating `accessExempt`.
- Allowlisted literal git and alert actions appear in labels (for example `/s/{session}/git/push`); a commit SHA becomes `{commit}`.
- Writers without a Flusher are never wrapped.
- Server JSON uses snake_case; the frontend maps it to camelCase in `formatJSON`.
- `dashboard-lifecycle.js` needed no change, because the gear item reads `js.jank.open`.
