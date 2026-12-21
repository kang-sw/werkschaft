---
title: "데스크톱 카나리 업데이터 1 MiB 초과 오류 수정 및 Full Stop 409·컷오버 로그 관측성 확보"
related:
  261221-bug-win-nsis-infallible-rename-aside-install: "sibling fix in v0.56.0-canary.3 Windows 11 bundle (independent; no file conflict; absent on this branch and not a dependency)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 59e82b8abd40acc6
sage-review-completeness-reviewed: 59e82b8abd40acc6
---

# Fix Desktop Canary Update Feed 1 MiB Cap Overflow and Expose Full Stop 409 & Cutover Observability

## Background

User-reported native Windows 11 field acceptance of `v0.56.0-canary.2` against a live `0.55.13-dev` daemon exposed two distinct diagnosis and upgrade blockers:

1. **In-app canary update check fails with 1 MiB JSON cap overflow**: `%LOCALAPPDATA%\dev.werkschaft.desktop\logs\shell.log` recorded `Shell update check failed: The update response exceeded its expected size.` In `agents-plugin-tool/desktop/electron/update-feed.cjs`, `Feed.check('canary', ...)` paginates `GET /repos/kang-sw/werkschaft/releases?per_page=30&page=N` through `Feed.json()`, which enforces `MAX_JSON = 1 << 20` (1 MiB) on both `content-length` and streamed body size. The reported ~33 assets per release and >1 MiB live response are field observations, not an archived API fixture; the source independently confirms that either size guard aborts before release selection.
2. **Full Stop HTTP 409 observability and cutover logging blind spot**: When the `0.56.0-canary.2` cutover modal triggered `POST /shutdown/all`, the `0.55.13-dev` daemon returned HTTP 409 (`394 stopped, 11 remaining`) with the full `remaining[]` array (`wsholder.Info` + `error` + `lock_domain`). However:
   - `agents-plugin-tool/internal/wsdashboard/daemon_http.go` logged only aggregate counts (`%d session(s) stopped, %d remain`) and omitted individual remaining entries.
   - `agents-plugin-tool/desktop/electron/daemon-endpoint.cjs` (`classifyFullStop`) reduced `remaining[]` to `remaining.length`, discarding all per-item IDs, PIDs, causes, and errors.
   - `agents-plugin-tool/desktop/electron/runtime-manager.cjs` logged zero `shell.log` entries across the cutover consent modal, `fullStop`, `abortCutover`, and owner revalidation.
   - Both native dialogs (`fullStopMessage` in `runtime-manager.cjs` and `fullStopReport` in `close.cjs`) showed only the count (`11`), making root-cause diagnosis of stubborn holders impossible after the fact.

## Decisions

- `(6374)=a` (confirmed 2026-12-21): Bundle both fixes into `v0.56.0-canary.3` (parallel to sibling ticket `261221-bug-win-nsis-infallible-rename-aside-install`):
  1. Fix canary update-feed pagination and JSON response-size headroom in `update-feed.cjs` so multi-asset (~33 assets/release) canary release pages succeed via in-app update check.
  2. Expose individual HTTP 409 `remaining[]` identifiers and error reasons across the Desktop UI dialogs (cutover abort and Full quit), `shell.log`, and the Go daemon log, and log the cutover flow lifecycle (modal prompt/choice, `fullStop`, `abortCutover`) to `shell.log`.

- (6385) [technical, auto-confirmed from populator gap]: Use PAGE_SIZE=10, PAGES=30, MAX_JSON=4<<20; retain a bounded 300-release scan with smaller pages and 4 MiB headroom. Rejected: keeping 30-release pages or an unbounded response limit, which retain overflow pressure or remove memory bounds.
- (6386) [technical, auto-confirmed from populator gap]: Attach a safe structured updateDiagnostic to the recognized overflow Error and explicitly forward only host, pathname, limitBytes, observedBytes to shell.log in the updater catch path. Strip credentials, query and fragment; never forward raw URLs, headers or response bodies. Keep Error.message unchanged. Rejected: changing the recognized message or logging the original exception/URL wholesale, which breaks normalization or leaks secrets.
- (6387) [technical, auto-confirmed from populator gap]: Log up to 1000 remaining items per outcome, one structured allowlisted record per item plus total/logged/omitted counts; use the same cap for Go and shell logs. Bound diagnostic strings to 512 characters and escape control characters to prevent log injection and unbounded output. Rejected: unbounded dumps or count-only logging, which respectively amplify output or lose the required diagnosis.
- (6388) [technical, auto-confirmed from populator gap]: Both native dialogs show at most 5 item lines, each at most 160 characters, with ID, PID, cause and error when present; append '+N more — see shell.log' for undisplayed items and indicate truncated text. Rejected: all-item dialogs, which become unreadable; count-only remains the fallback when no usable details exist.
- (6389) [technical, auto-confirmed from populator gap]: Copy only own, correctly typed allowed fields from non-null non-array objects (string id/cause/lock_domain/error, positive safe-integer pid, boolean attached); omit invalid/missing fields, drop records with no usable fields, and keep remaining equal to the original wire array length. Normalize lock_domain to lockDomain; never coerce objects or stringify unknown values. Rejected: raw forwarding/coercion, which can leak session data, and changing the count to the sanitized length, which masks incomplete stops.

- (6390) [technical, auto-confirmed reviewer autonomous]: Project safe diagnostic values in Go and Electron before truncation, logs or dialogs; field allowlisting alone is insufficient. Replace credentials, endpoint-bearing and otherwise unsafe free text with a safe classification or redacted placeholder, preserving safe reasons. Never fall back to raw unclassified peer-supplied error text; keep HTTP response bytes unchanged. Rejected: relying on shell-log scrubText alone, which cannot protect daemon logs or native dialogs.
- (6391) [technical, auto-confirmed reviewer autonomous]: Capture a safe request-failure category at the fullStop request/bounded-read boundary and pass it to the existing RuntimeManager logger on the shared _stopDaemon path. Distinguish request-not-sent from uncertain stop. Preserve the existing _stopDaemon control flow and retry policy: the existing post-stop launch/cutover retry remains gated on confirmed stop and observed daemon exit; this adds no fullStop request retries. Rejected: classifier-only transport logging, because transport errors return before classification.
- (6392) [technical, auto-confirmed reviewer autonomous]: The 1000-item emission ceiling is subject to the existing 1 MiB full-stop reader and two 256 KiB shell-log segments. Report an oversized-response category without raw body, and emit summary/counts after records so summary survives rotation. Rejected: expanding either budget or promising retained full lists exceeding current retention.
- (6393) [technical, auto-confirmed reviewer autonomous]: Preserve the first-matching-page canary selection algorithm with PAGE_SIZE=10 and pin new page-boundary behavior in regression tests; update hardcoded shell-updater routes too. Header overflow metadata reports advertised length; stream overflow metadata includes the offending chunk in cumulative bytes. Rejected: silently changing to global candidate selection, which broadens the updater behavior change.

## Constraints

- **Mandatory secret/capability redaction allowlist**: `wsholder.Info.Session` (`remaining[].session`) copies consumer-defined session blobs; for hosted exec jobs (`agents-plugin-tool/internal/execjob/hosted_types.go` `hostedHolderSession`), that blob includes `cancel_token` and `cancel_address`. Neither Go daemon logs (`daemon_http.go`) nor Electron parsing/logging/dialogs (`daemon-endpoint.cjs`, `runtime-manager.cjs`, `close.cjs`) may ever log, forward into user-facing text, or display `session`, endpoints, or bearer tokens (`daemon-endpoint.cjs` header contract: "Never log an endpoint or token"). Extract and emit ONLY an explicit allowlist of safe diagnostic fields: `id`, `pid`, `attached`, `cause`, `lock_domain` (or `lockDomain` in JS), and `error`.
- **Compatibility tier: T0 (`ai-docs/manuals/release-compatibility.md`)**: Do not change the `POST /shutdown/all` HTTP 409 JSON wire schema (`shutting_down`, `stopped`, `remaining[]`) or HTTP status codes (`202`, `409`, `503`). Both `0.55.13-dev` and `0.56.0-dev` daemons already return `remaining[]` (the older-build observation is user-supplied field evidence; `internal/wsdashboard/full_stop_test.go` establishes current behavior only), so `0.56.0-canary.3` Desktop will immediately log and display remaining item details even when talking to an un-upgraded `0.55.13-dev` daemon.
- **Recognized update-check error contract**: `agents-plugin-tool/desktop/electron/shell-updater.cjs` (`RECOGNIZED_CHECK_ERRORS`) matches `'The update response exceeded its expected size.'`. Preserve that normalized user-facing message for genuine overflows while ensuring diagnostic context (URL host/path without query secrets, limit/observed bytes) reaches `shell.log`.
- **Native dialog readability**: Both cutover abort (`fullStopMessage` in `runtime-manager.cjs`) and tray/menu Full quit (`fullStopReport` in `close.cjs`) display through Electron native `dialog.showMessageBox` (no renderer or i18n layer). Cap inline remaining-item lines per (6388) so native dialogs remain usable when many holders remain, while writing allowlisted details within the emission/retention bounds in (6387)/(6392) to `shell.log`, followed by total/logged/omitted counts.
- **Out of scope**: Changing `GET /holders` wire redaction (no separate tracking ticket verified on this branch), changing daemon stop timeout budgets (`20s` per legacy holder / `30s` hub call), or modifying NSIS installer files (owned by sibling ticket `261221-bug-win-nsis-infallible-rename-aside-install`, which is absent on this branch and is not a dependency).
- **Manuals**: Follow `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md` (unified Go test wait criteria; no fixed sleeps/timeouts in tests).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Value-level secret redaction acceptance**: In both Go and Electron, project only safe values from allowed fields before truncation or formatting; secret- or endpoint-bearing and otherwise unsafe free text must become safe classifications or redacted placeholders. Protect daemon logs, shell.log and both native dialogs independently; do not depend solely on shell-log scrubbing. Keep wire values unchanged.
- **Resource bounds**: Retain the existing 1 MiB full-stop response reader and two 256 KiB shell-log segments; the 1000-item ceiling does not guarantee all records survive retention. Emit summaries last; classify oversized responses safely.

## Prior Decisions

- 6be5c2470f1e (2026-12-21, commit): "Removed the shared mutable _cutoverStopContext that routed ordinary Full Quit callers into cutover mode and duplicated the authenticated stop/wait logic." — bearing: constrains
- 261221-feat-056-cutover-modal-and-holder-stop (2026-12-21, commit): "Implements Owner-approved (6299)=a, (6309)=a, and (6323)=a required deliverable 2/2 for v0.56.0-canary.2." — bearing: supports
- 4e602e2189ef (2026-12-21, commit): "Approach: starter captures Go's unavailable JSON reason with bounded stdout drain after exit; launch/lifecycle forward --cutover-stop-holders and suppress breakaway retry on typed refusal" — bearing: constrains
- 3c5e0cb4743e (2026-12-21, commit): "Governing constraint (R1 evidence): v0.55.11 ensure returns OutcomeRunning to a missing-only startup when a winner appears" — bearing: constrains
- 261201-feat-ws-cross-platform-packaging-and-launch-surface (2026-12-02, commit): "Combined desktop inventory remains14: six payloads, six signatures, feed and Werkschaft-SHA256SUMS." — bearing: constrains
- dceacb0edf5c (2026-11-29, commit): "Built by 7 parallel workers (go, dash, rt, up, br, native, main); lead integrated" — bearing: supports
- 8b58bc0ee345 (2026-11-24, commit): "Reuse the holder list and stop responses so the existing desktop decoder counts and reports sessions without any new wire requirement." — bearing: constrains
- 261122-feat-werkschaft-tray-notifications-full-quit (2026-11-22, commit): "Ticket 261122-feat-werkschaft-tray-notifications-full-quit Phase 1, decisions (2089), (2142), (2088)." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/desktop/electron/shell-updater.cjs; agents-plugin-tool/desktop/test/shell-updater.test.cjs; agents-plugin-tool/desktop/electron/update-feed.cjs; agents-plugin-tool/desktop/test/update-feed.test.cjs; agents-plugin-tool/internal/wsdashboard/daemon_http.go; agents-plugin-tool/internal/wsdashboard/full_stop_test.go; agents-plugin-tool/desktop/electron/daemon-endpoint.cjs; agents-plugin-tool/desktop/electron/runtime-manager.cjs; agents-plugin-tool/desktop/electron/close.cjs; related desktop tests |
| scope.surface | cross-module | agents-plugin-tool/desktop/electron and agents-plugin-tool/internal/wsdashboard; the HTTP 409 JSON wire schema stays unchanged |
| scope.new_public_symbol | no | no new exported symbol is named; classifyFullStop remains the existing exported function |
| scope.new_type_contract | yes | classifyFullStop gains remainingItems with the confirmed allowlist id pid attached cause lockDomain error; the Go wire schema is unchanged |
| scope.test_surface | existing | agents-plugin-tool/desktop/test/shell-updater.test.cjs; agents-plugin-tool/desktop/test/update-feed.test.cjs; agents-plugin-tool/desktop/test/daemon-endpoint.test.cjs; agents-plugin-tool/desktop/test/runtime-manager.test.cjs; agents-plugin-tool/desktop/test/close.test.cjs; agents-plugin-tool/internal/wsdashboard/full_stop_test.go |
| complexity.reuse_points | confirmed | existing Feed.json size enforcement; classifyFullStop outcome; fullStopMessage; fullStopReport; wsholder.StopFailure remaining wire data |
| complexity.side_effect_risk | moderate | larger JSON limits and new diagnostics can change update-check behavior or leak forbidden session data if redaction fails |
| risk.correctness | moderate | pagination constants and per-item sanitization must preserve release selection and full-stop classification |
| risk.fit | moderate | the change fits the existing feed and full-stop paths but crosses daemon and Electron boundaries |
| risk.test | moderate | regression coverage spans JSON header and stream caps, redaction, lifecycle logs, and both native dialogs |
| risk.security_or_contract | high | remaining session can carry cancel_token and cancel_address; the strict allowlist and T0 wire preservation are mandatory |

## Phases

### Phase 1: Raise canary update-feed headroom and expose allowlisted Full Stop 409 and cutover diagnostics

1. **Canary update feed (`agents-plugin-tool/desktop/electron/update-feed.cjs`, `agents-plugin-tool/desktop/test/update-feed.test.cjs`)**:
   - Set `PAGE_SIZE=10`, `PAGES=30` (300-release scan depth), and `MAX_JSON=4 << 20` (4 MiB) per (6385) so multi-asset canary pages stay comfortably under the limit. Preserve page-local release selection and pin the new page-boundary behavior per (6393); update hardcoded routes in shell-updater.test.cjs alongside feed tests.
   - Keep `MAX_PAYLOAD` unchanged and preserve the `'The update response exceeded its expected size.'` error message recognized by `shell-updater.cjs`, while surfacing diagnostic size/URL context into `shell.log` on overflow via the safe error metadata and explicit shell-updater.cjs forwarding in (6386), with advertised/cumulative byte semantics in (6393).
   - Update constant pins in `test/update-feed.test.cjs` and add regression tests covering: (a) a >1 MiB multi-asset canary release-list page succeeding cleanly across pages, and (b) a genuinely oversized JSON response (> new `MAX_JSON`) failing cleanly on both `content-length` header and streamed chunks.
2. **Go daemon HTTP 409 logging (`agents-plugin-tool/internal/wsdashboard/daemon_http.go`, `agents-plugin-tool/internal/wsdashboard/full_stop_test.go`)**:
   - Keep the HTTP 409 JSON wire payload and status codes unchanged (T0).
   - Alongside the aggregate line (`dashboard: full stop incomplete: %d session(s) stopped, %d remain; the daemon keeps running`), log allowlisted per-item diagnostics (`id`, `pid`, `attached`, `cause`, `lock_domain`, `error`) to `d.log`, strictly omitting `Info.Session`, applying value-level safe projection in (6390) and the shared bounds and summary-last reporting in (6387)/(6392).
   - Add unit tests in `full_stop_test.go` asserting that 409 logs include the allowlisted remaining item fields and never contain `cancel_token`, `cancel_address`, or arbitrary `Info.Session` contents.
3. **Desktop 409 parsing, cutover logging, and dialogs (`agents-plugin-tool/desktop/electron/daemon-endpoint.cjs`, `runtime-manager.cjs`, `close.cjs`, and tests)**:
   - Update `classifyFullStop` in `daemon-endpoint.cjs` to preserve `remaining: remaining.length` and additionally return `remainingItems`: an array of sanitized allowlisted objects (`{ id, pid, attached, cause, lockDomain, error }`, normalized per (6389) and bounded per (6387), dropping `session` and unknown fields). Apply (6390) value-level projection before formatting. Capture transport and bounded-read categories at the request boundary per (6391)/(6392), forwarding safe outcomes through the shared _stopDaemon RuntimeManager logger; never log endpoints or tokens.
   - Add structured `shell.log` (`this.log`) entries across `RuntimeManager`'s cutover lifecycle: cutover modal shown & user choice (`confirmed` vs `cancelled`), `fullStop` requested & outcome (including allowlisted `remainingItems` details on 409), `abortCutover` with reason, and post-abort owner revalidation/fallback.
   - Update BOTH `fullStopMessage` (`runtime-manager.cjs`) and `fullStopReport` (`close.cjs`) to include a concise allowlisted summary of remaining items (ID + error/cause/PID, formatted and capped per (6388), with a pointer to `shell.log` for bounded details), degrading cleanly to the count-only message when `remainingItems` is absent or empty.
   - Update/add tests in `daemon-endpoint.test.cjs`, `runtime-manager.test.cjs`, and `close.test.cjs`, plus the updater error-forwarding tests, including explicit secret-bearing allowed-string tests across Go logs, shell.log and both dialogs, plus a redaction test supplying `remaining[].session` with `cancel_token` and `cancel_address` and verifying neither `shell.log` output nor dialog messages contain them.
   - Test page-boundary selection, safe not-sent versus uncertain transport categories, oversized full-stop responses, summary-last ordering, unchanged retention/read budgets, malformed/mixed-type items, original remaining counts, log/dialog caps and omitted counts, control-character escaping, safe overflow metadata forwarding, and count-only fallback. Ensure lifecycle, transport, and owner-revalidation logs never serialize raw Error, endpoint, response, or session objects.
4. **Verification**:
   - Run `npm test` in `agents-plugin-tool/desktop` (all existing and new tests pass).
   - Run targeted Go race tests (`go test -race ./internal/wsdashboard -run TestFullStop` and `go test ./internal/wsagent -run DurableClose`).
