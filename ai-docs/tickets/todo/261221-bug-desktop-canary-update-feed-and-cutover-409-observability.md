---
title: "데스크톱 카나리 업데이터 1 MiB 초과 오류 수정 및 Full Stop 409·컷오버 로그 관측성 확보"
related:
  261221-bug-win-nsis-infallible-rename-aside-install: "sibling fix in v0.56.0-canary.3 Windows 11 bundle (independent; no file conflict)"
---

# Fix Desktop Canary Update Feed 1 MiB Cap Overflow and Expose Full Stop 409 & Cutover Observability

## Background

Native Windows 11 field acceptance of `v0.56.0-canary.2` against a live `0.55.13-dev` daemon exposed two distinct diagnosis and upgrade blockers:

1. **In-app canary update check fails with 1 MiB JSON cap overflow**: `%LOCALAPPDATA%\dev.werkschaft.desktop\logs\shell.log` recorded `Shell update check failed: The update response exceeded its expected size.` In `agents-plugin-tool/desktop/electron/update-feed.cjs`, `Feed.check('canary', ...)` paginates `GET /repos/kang-sw/werkschaft/releases?per_page=30&page=N` through `Feed.json()`, which enforces `MAX_JSON = 1 << 20` (1 MiB) on both `content-length` and streamed body size. With ~33 assets per release, a 30-release GitHub API response exceeds 1 MiB and aborts the canary check before release selection.
2. **Full Stop HTTP 409 observability and cutover logging blind spot**: When the `0.56.0-canary.2` cutover modal triggered `POST /shutdown/all`, the `0.55.13-dev` daemon returned HTTP 409 (`394 stopped, 11 remaining`) with the full `remaining[]` array (`wsholder.Info` + `error` + `lock_domain`). However:
   - `agents-plugin-tool/internal/wsdashboard/daemon_http.go` logged only aggregate counts (`%d session(s) stopped, %d remain`) and omitted individual remaining entries.
   - `agents-plugin-tool/desktop/electron/daemon-endpoint.cjs` (`classifyFullStop`) reduced `remaining[]` to `remaining.length`, discarding all per-item IDs, PIDs, causes, and errors.
   - `agents-plugin-tool/desktop/electron/runtime-manager.cjs` logged zero `shell.log` entries across the cutover consent modal, `fullStop`, `abortCutover`, and owner revalidation.
   - Both native dialogs (`fullStopMessage` in `runtime-manager.cjs` and `fullStopReport` in `close.cjs`) showed only the count (`11`), making root-cause diagnosis of stubborn holders impossible after the fact.

## Decisions

- `(6374)=a` (confirmed 2026-12-21): Bundle both fixes into `v0.56.0-canary.3` (parallel to sibling ticket `261221-bug-win-nsis-infallible-rename-aside-install`):
  1. Fix canary update-feed pagination and JSON response-size headroom in `update-feed.cjs` so multi-asset (~33 assets/release) canary release pages succeed via in-app update check.
  2. Expose individual HTTP 409 `remaining[]` identifiers and error reasons across the Desktop UI dialogs (cutover abort and Full quit), `shell.log`, and the Go daemon log, and log the cutover flow lifecycle (modal prompt/choice, `fullStop`, `abortCutover`) to `shell.log`.

## Constraints

- **Mandatory secret/capability redaction allowlist**: `wsholder.Info.Session` (`remaining[].session`) copies consumer-defined session blobs; for hosted exec jobs (`agents-plugin-tool/internal/execjob/hosted_types.go` `hostedHolderSession`), that blob includes `cancel_token` and `cancel_address`. Neither Go daemon logs (`daemon_http.go`) nor Electron parsing/logging/dialogs (`daemon-endpoint.cjs`, `runtime-manager.cjs`, `close.cjs`) may ever log, forward into user-facing text, or display `session`, endpoints, or bearer tokens (`daemon-endpoint.cjs` header contract: "Never log an endpoint or token"). Extract and emit ONLY an explicit allowlist of safe diagnostic fields: `id`, `pid`, `attached`, `cause`, `lock_domain` (or `lockDomain` in JS), and `error`.
- **Compatibility tier: T0 (`ai-docs/manuals/release-compatibility.md`)**: Do not change the `POST /shutdown/all` HTTP 409 JSON wire schema (`shutting_down`, `stopped`, `remaining[]`) or HTTP status codes (`202`, `409`, `503`). Both `0.55.13-dev` and `0.56.0-dev` daemons already return `remaining[]` (`internal/wsdashboard/full_stop_test.go`), so `0.56.0-canary.3` Desktop will immediately log and display remaining item details even when talking to an un-upgraded `0.55.13-dev` daemon.
- **Recognized update-check error contract**: `agents-plugin-tool/desktop/electron/shell-updater.cjs` (`RECOGNIZED_CHECK_ERRORS`) matches `'The update response exceeded its expected size.'`. Preserve that normalized user-facing message for genuine overflows while ensuring diagnostic context (URL host/path without query secrets, limit/observed bytes) reaches `shell.log`.
- **Native dialog readability**: Both cutover abort (`fullStopMessage` in `runtime-manager.cjs`) and tray/menu Full quit (`fullStopReport` in `close.cjs`) display through Electron native `dialog.showMessageBox` (no renderer or i18n layer). Cap inline remaining-item lines (e.g. a small readable preview plus "+N more — see shell.log") so native dialogs remain usable when many holders remain, while writing the full allowlisted list (with a sane upper bound) to `shell.log`.
- **Out of scope**: Changing `GET /holders` wire redaction (tracked separately), changing daemon stop timeout budgets (`20s` per legacy holder / `30s` hub call), or modifying NSIS installer files (owned by `261221-bug-win-nsis-infallible-rename-aside-install`).
- **Manuals**: Follow `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md` (unified Go test wait criteria; no fixed sleeps/timeouts in tests).

## Phases

### Phase 1: Raise canary update-feed headroom and expose allowlisted Full Stop 409 and cutover diagnostics

1. **Canary update feed (`agents-plugin-tool/desktop/electron/update-feed.cjs`, `agents-plugin-tool/desktop/test/update-feed.test.cjs`)**:
   - Reduce `PAGE_SIZE` for GitHub `/releases` pagination (e.g. from `30` to `10`) while scaling `PAGES` proportionally (e.g. `30`, preserving ~300-release scan depth) and raise `MAX_JSON` above 1 MiB (e.g. `4 << 20` = 4 MiB, matching existing desktop scripts `daemon-selection.cjs` / `runtime-archive.cjs`) so multi-asset canary pages stay comfortably under the limit.
   - Keep `MAX_PAYLOAD` unchanged and preserve the `'The update response exceeded its expected size.'` error message recognized by `shell-updater.cjs`, while surfacing diagnostic size/URL context into `shell.log` on overflow (e.g. via error detail or logger without leaking query/auth tokens).
   - Update constant pins in `test/update-feed.test.cjs` and add regression tests covering: (a) a >1 MiB multi-asset canary release-list page succeeding cleanly across pages, and (b) a genuinely oversized JSON response (> new `MAX_JSON`) failing cleanly on both `content-length` header and streamed chunks.
2. **Go daemon HTTP 409 logging (`agents-plugin-tool/internal/wsdashboard/daemon_http.go`, `agents-plugin-tool/internal/wsdashboard/full_stop_test.go`)**:
   - Keep the HTTP 409 JSON wire payload and status codes unchanged (T0).
   - Alongside the aggregate line (`dashboard: full stop incomplete: %d session(s) stopped, %d remain; the daemon keeps running`), log allowlisted per-item diagnostics (`id`, `pid`, `attached`, `cause`, `lock_domain`, `error`) for each remaining entry to `d.log`, strictly omitting `Info.Session`.
   - Add unit tests in `full_stop_test.go` asserting that 409 logs include the allowlisted remaining item fields and never contain `cancel_token`, `cancel_address`, or arbitrary `Info.Session` contents.
3. **Desktop 409 parsing, cutover logging, and dialogs (`agents-plugin-tool/desktop/electron/daemon-endpoint.cjs`, `runtime-manager.cjs`, `close.cjs`, and tests)**:
   - Update `classifyFullStop` in `daemon-endpoint.cjs` to preserve `remaining: remaining.length` and additionally return `remainingItems`: an array of sanitized allowlisted objects (`{ id, pid, attached, cause, lockDomain, error }`, defensively parsed, dropping `session` and unknown fields). Log sanitized non-202/transport full-stop outcomes without ever logging endpoints or tokens.
   - Add structured `shell.log` (`this.log`) entries across `RuntimeManager`'s cutover lifecycle: cutover modal shown & user choice (`confirmed` vs `cancelled`), `fullStop` requested & outcome (including allowlisted `remainingItems` details on 409), `abortCutover` with reason, and post-abort owner revalidation/fallback.
   - Update BOTH `fullStopMessage` (`runtime-manager.cjs`) and `fullStopReport` (`close.cjs`) to include a concise allowlisted summary of remaining items (ID + error/cause/PID, capped for native dialog readability with a pointer to `shell.log` for full details), degrading cleanly to the count-only message when `remainingItems` is absent or empty.
   - Update/add tests in `daemon-endpoint.test.cjs`, `runtime-manager.test.cjs`, and `close.test.cjs`, including an explicit redaction test supplying `remaining[].session` with `cancel_token` and `cancel_address` and verifying neither `shell.log` output nor dialog messages contain them.
4. **Verification**:
   - Run `npm test` in `agents-plugin-tool/desktop` (all existing and new tests pass).
   - Run targeted Go race tests (`go test -race ./internal/wsdashboard -run TestFullStop` and `go test ./internal/wsagent -run DurableClose`).
