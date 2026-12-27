---
title: 완전종료 후속 데몬 보고서 (2145) 프로브 창·런처 재연결 타이밍 불일치 수정
related:
  261122-feat-werkschaft-tray-notifications-full-quit: follow-up from Phase 4 macOS packaged verification (Decision (2145))
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e9a4b5f566b4b2d4
sage-review-completeness-reviewed: e9a4b5f566b4b2d4
promoted: 2026-12-26
completed: 2026-12-26
---

# Fix Full-Quit Successor Daemon Report Timing vs Launcher Recovery

## Background

During packaged macOS Phase 4 verification of `261122-feat-werkschaft-tray-notifications-full-quit`, an observed launcher-recovered successor daemon started **22.6 s** after `POST /shutdown/all`, so the Electron shell's single post-shutdown successor probe never detected or reported it.

Source evidence (re-grounded on `develop @ de671c3eef`, 2026-12-26; originally `c2e266ef0d`):

- **Electron shell single delayed probe:**
  - `agents-plugin-tool/desktop/electron/close.cjs#L35` defines `SUCCESSOR_DELAY_MS = 1500`; `createExitController.fullQuit()` (`close.cjs#L451-L461`) waits once and calls `runtime.successor()` once before showing `successorMessage()` — but only when `runtime.fullStop()` left `outcome.successor === undefined`. The production `RuntimeManager.fullStop()` always answers `successor: null | { version }`, so this close.cjs branch is a fallback for runtimes that do not probe themselves.
  - Production probe: `RuntimeManager.fullStop()` (`runtime-manager.cjs#L290`) is now a delegator into `runtime-manager-recovery.cjs` `fullStop()` (`#L174-L209`, split by `261224-refactor-split-desktop-runtime-manager`), which routes ordinary Full Quit to the shared `_stopDaemon()` (`#L304-L376`, `stopWatch: true`). `_stopDaemon()` waits up to `WAIT_STOPPED_MS` (20 s) for exit, then `delay(this.timers, SUCCESSOR_GRACE_MS)` and calls `daemon.successor()` once (`#L359-L360`). `SUCCESSOR_GRACE_MS = 1500` lives in `runtime-manager-helpers.cjs#L21`. `main.cjs#L1191-L1193` wires `runtime` into `close.createExitController`.
  - `_stopDaemon()` is also the cutover stop path (`_cutoverFullStop`, `runtime-manager-recovery.cjs#L509` export; successor revalidation in `runtime-manager-cutover.cjs#L447-L449`).
  - `DaemonEndpoint.successor()` (`daemon-endpoint.cjs#L613-L618`) re-discovers the endpoint under the same cache root and answers a different daemon or `null`; it is a cheap single read, reusable for repeated polls.
- **External-client signal (gap):** the daemon counts open hosted MCP proxy sessions (launcher clients on `ProxyPath = "/mcp"`) via `Daemon.ProxySessions()` (`agents-plugin-tool/internal/wsdashboard/proxy.go#L361-L366`), but it has no non-test caller and is not exposed over HTTP. `/shutdown/all` (`daemon_http.go#L348-L431`, `FullStopResult` `#L324-L327`) answers only `shutting_down`, `stopped`, `remaining`, and Electron's `classifyFullStop()` (`daemon-endpoint.cjs`) reduces a 202 to `{ kind: 'stopped' }`. The only pre-stop count Electron already reads is `runningSessions()` = `/holders` length (`daemon-endpoint.cjs#L330-L345`, used at `close.cjs#L328-L330`), which counts daemon-launched holders (sessions, subagents, terminals, exec jobs), not external launcher clients.
- **Launcher recovery cadence:**
  - `agents-plugin-wsflow/bin/ws-mcp-launcher.py` uses `DAEMON_RETRY_POLL_SECONDS = 3.0`, `DAEMON_SWAP_GRACE_SECONDS = 20.0`, `DAEMON_RETRY_SECONDS = 75.0`, and `DAEMON_SUCCESSOR_LOCK_WAIT = 180.0` (`#L987-L994`; `wait_daemon_connection()` `#L1759`, `McpProxy.recover()` `#L2309`).
  - Tool-side replacement uses 50 ms polling (`agents-plugin-tool/internal/wsdashboard/ensure.go#L526`, `daemon.go#L50`) with `SuccessorLockWait = 180 * time.Second` (`daemon.go#L47`); holder shutdown (`agents-plugin-tool/internal/wsholder/manager.go#L75`) has a 20 s stop budget.
- **Test coverage gap:**
  - `agents-plugin-tool/desktop/test/close.test.cjs` only checks the single 1.5 s delay (`#L259-L266`) and an immediately returned successor (`#L306-L307`); `runtime-manager.test.cjs` Full Quit cases only assert `successor: null` (e.g. `#L762`, `#L841`, `#L2367`), with a cutover successor case at `#L1918`; `daemon-endpoint.test.cjs#L219` only verifies `successor()` → `null`. No Electron test exercises a successor appearing after +1.5 s.

Because launcher recovery sleeps at least 3 s and may stay in a 20 s swap grace window, a single +1.5 s probe structurally misses launcher-recovered successors.

## Constraints

- Preserve Decision `(2145)` from `261122-feat-werkschaft-tray-notifications-full-quit`: **"No launcher change."** Launcher recovery cadence must not be altered unless the owner explicitly reopens `(2145)`.
- Keep routine no-holder / no-external-client Full Quit responsive; do not introduce an unconditional long hang on ordinary quits unless explicitly chosen in `## Decisions`.
- Compatibility tier: **T1** per `(8800)`: one additive integer field `proxy_sessions` in the `/shutdown/all` 202/409 JSON body. No MCP wire, store, or launcher change; no existing `/shutdown/all` field changes meaning. Old shells ignore the unknown field; new shells talking to older daemons that omit it fall back to the short 1.5 s probe (graceful degradation, no data loss).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/, agents-plugin-wsflow/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)

## Decisions

- **(3731)=a confirmed (Owner WB `(7673)=a`, 2026-12-26 13:33 KST):** Poll repeatedly within a bounded window (~25 s) only when external MCP/launcher clients were detected at shutdown; keep the short probe when no external clients were present.
  - **Rejected:** Option (b), polling repeatedly up to a fixed bounded window (~25 s) on every Full Quit, because ordinary no-external-client quits should remain fast.
  - **Rejected:** Option (c), closing/hiding the window immediately and relying on a lightweight background watcher to notify only if a successor daemon appears.
- **(8801) [technical] confirmed (auto-confirmed from grounding, acknowledged in lead digest 2026-12-26):** Apply the `(3731)` bounded successor polling only on the ordinary Full Quit path (`runtime-manager-recovery.cjs` `fullStop()` → `_stopDaemon(..., { stopWatch: true })`, plus the `close.cjs` fallback branch); the cutover caller (`_cutoverFullStop`) keeps its single `SUCCESSOR_GRACE_MS` probe. Reason: `(3731)` scopes Full Quit, and cutover already revalidates any successor itself (`runtime-manager-cutover.cjs#L447-L449`); a 25 s poll there would delay cutover.
  - **Rejected:** Changing the shared `_stopDaemon()` probe for both Full Quit and cutover.
- **(8802) [announced] confirmed (lead digest 2026-12-26):** Real-Electron / packaged acceptance for Phase 1 runs on the ThinkPad Windows host launched into the interactive session; Home Mac runs only headless `node --test` units. Citation: machine rule `rule.no-windowed-electron-on-home-mac` (Owner 2026-12-25).
- **(8800)=a confirmed (Owner WB `(7689)=a`, 2026-12-26):** The external-client signal for `(3731)` is a new additive integer field `proxy_sessions` in the `/shutdown/all` 202/409 JSON body, set from `Daemon.ProxySessions()` in `handleShutdownAll` before `d.Close()` drains proxies. Electron carries it through `classifyFullStop()` and polls `successor()` within the ~25 s bound only when `proxy_sessions > 0`; `proxy_sessions == 0` keeps the short 1.5 s probe, and an older daemon that omits the field also falls back to the short 1.5 s probe. Compatibility tier T1 (additive field).
  - **Rejected:** (b) Electron-only heuristic `runningSessions() > 0`, because `/holders` counts daemon-launched holders and misses an external launcher client with no holder.
  - **Rejected:** (c) a separate read-only count route or `/health` field read before `POST /shutdown/all`, because it adds wire surface plus a read/stop race.
- **(8803) [technical] confirmed (auto-confirmed from design review, autonomous):** The ~25 s bound starts when `waitStopped` confirms daemon exit and replaces the 1.5 s `SUCCESSOR_GRACE_MS` delay on the polled path; `daemon.successor()` is polled every 1 s through the injected `delay(this.timers, …)` and stops at the first successor. Reason: covers the observed 22.6 s case from the same origin the current probe uses, and `successor()` is a cheap endpoint read.
  - **Rejected:** Measuring the bound from `POST /shutdown/all`, because the up-to-20 s `waitStopped` would eat most of the window.
- **(8804) [technical] confirmed (auto-confirmed from design review, autonomous):** Every path that lacks a trustworthy `proxySessions` count degrades to the single 1.5 s probe: the `close.cjs` fallback branch (`outcome.successor === undefined` means the runtime did not probe and carries no count), an older daemon omitting `proxy_sessions`, a malformed value, and a `_rescueRemoteLocks` replacement outcome that does not carry the count.
- **(8805) [technical] confirmed (auto-confirmed from design review, autonomous):** `_logFullStopOutcome` records the successor-probe mode as one closed-set token `polled | short | unknown` (never the raw count or body), so a missed successor is diagnosable.
- **(8806) [technical] confirmed (auto-confirmed from design review, autonomous):** The ~25 s wait when `proxy_sessions > 0` but no successor appears is the accepted cost of `(3731)` (`FULL_STOP_BOUND_MS` = 180 s is unaffected). If the implementer adds a "waiting for background clients" status, its text goes into both en and ko `i18n.cjs` catalogs with identical keys and placeholders (per 347698e954).
- **Compatibility tier [technical] (implementer, 2026-12-26):** T1, recorded as `ai-docs/manuals/release-compatibility.md` row 105 (next-row counter 106). If another branch claims 105 on `develop` first, renumber only this branch's new row at landing; never renumber rows already on `develop`.
- **Counting scope [technical] (implementer, 2026-12-26):** `proxy_sessions` counts launcher raw-stream `/mcp` sessions only (`proxyConn.launcher`, `launcherProxySessions()`). Token-scoped `/mcp/session` sessions are excluded, because the unfiltered `Daemon.ProxySessions()` also counts them and the 25 s poll would then fire on hosted-agent quits. The exported `ProxySessions()` keeps its total-count meaning for its existing callers. Electron carries the count on the 202 `stopped` outcome only; the 409 count stays on the wire.
  - **Accepted cost (review, 2026-12-26):** daemon-hosted harnesses that run the stdio launcher still connect over the raw stream, so they are counted too. A quit that races their socket teardown can wait the bounded 25 s without a successor, which `(8806)` accepts.
- **Poll bound [technical] (review round 1, 2026-12-26):** `_pollSuccessor` is capped at `ceil(SUCCESSOR_POLL_WINDOW_MS / SUCCESSOR_POLL_MS)` reads in addition to the wall-clock deadline, so a backward clock step cannot stretch the window.

## Prior Decisions

- 261122-feat-werkschaft-tray-notifications-full-quit (2026-11-22, Decisions): "(2145)=a ... An MCP client still alive outside the holders may afterwards start a fresh empty daemon through the launcher's normal recovery ...; when the shell observes a successor daemon after the stop, its result says so instead of hiding it. No launcher change." — bearing: constrains
- 313f2066b8 (2026-11-22, commit): "Exit flows hold Connection.closing for their whole run, which also suppresses watch() recovery and connect(): during a full quit the shell must never restart the daemon it is stopping." — bearing: constrains
- b9bc66a5df (2026-12-23, commit): "ordinary Full Quit now bounds one graceful /shutdown/all attempt through the injected timers (FULL_STOP_BOUND_MS=180s, above the 150s transport bound)" — bearing: constrains
- 261224-refactor-split-desktop-runtime-manager (2026-12-24, commit ec0f16fecb): "Pure mechanical T0-transparent CommonJS split ...; zero behavior, IPC, packaging manifest, or test edits." — bearing: supports
- 02dd323130 (2026-12-24, commit): "Kept delegators as simple .call(this, ...) wrappers without eager default-parameter evaluation so default expressions ... run identically inside the extracted modules." — bearing: constrains
- 347698e954 (2026-12-22, commit): "populate the spine i18n.cjs catalog (identical en/ko keys, identical placeholders, zero ampersands) and thread an additive locale input" — bearing: constrains
- 6bdf4e745f (2026-11-30, commit): "Not exercised: full-quit daemon stop path, crash recovery/LKG fallback, real mic capture, anything on Windows." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wsdashboard/daemon_http.go, desktop/electron/daemon-endpoint.cjs, runtime-manager-recovery.cjs, runtime-manager-helpers.cjs, close.cjs, desktop/test/close.test.cjs, runtime-manager.test.cjs, daemon-endpoint.test.cjs, wsdashboard shutdown-all tests |
| scope.surface | cross-module | daemon /shutdown/all response body consumed by the Electron shell per (8800)=a |
| scope.new_public_symbol | yes | additive proxy_sessions JSON field on /shutdown/all 202/409 |
| scope.new_type_contract | yes | FullStopResult in daemon_http.go#L324-L327 gains ProxySessions int json proxy_sessions; Electron fullStop outcome gains proxySessions |
| scope.test_surface | existing | desktop/test/close.test.cjs, runtime-manager.test.cjs, daemon-endpoint.test.cjs; existing wsdashboard handleShutdownAll tests in internal/wsdashboard |
| complexity.reuse_points | confirmed | DaemonEndpoint.successor() daemon-endpoint.cjs#L613-L618; delay(this.timers, ...) injected timers in _stopDaemon; Daemon.ProxySessions() proxy.go#L361-L366 |
| complexity.side_effect_risk | moderate | _stopDaemon is shared by Full Quit and cutover; extra wait lengthens Full Quit exit while Connection.closing suppresses recovery |
| risk.correctness | moderate | must stop polling early on detection, respect the 25 s bound, and keep no-client quits on the short probe |
| risk.fit | moderate | (8800)=a settled; must not alter launcher cadence per (2145) and cutover keeps its single probe per (8801) |
| risk.test | moderate | fake-timer unit tests locally; real Electron acceptance only on ThinkPad Windows per (8802) |
| risk.security_or_contract | moderate | T1 additive /shutdown/all field; old-daemon fallback and old-shell ignore paths must both hold; endpoint bearer auth unchanged |

## Phases

### Phase 1: Align Electron Full-Quit Successor Probe With Launcher Recovery Timing

Replace the single +1.5 s successor probe in the Electron full-quit path (`close.cjs` / `runtime-manager-recovery.cjs`) with the owner-settled bounded observation strategy from `(3731)` so launcher-recovered successors appearing after >=3 s (including across the 20 s swap grace) are detected and reported per Decision `(2145)` without changing `ws-mcp-launcher.py`.

Scope per `(8800)=a` and `(8801)`:
- Daemon: add `proxy_sessions` (int) to `FullStopResult` (`daemon_http.go#L324-L327`) and set it from `d.ProxySessions()` in `handleShutdownAll` on both the 202 and 409 answers, before `go d.Close()` drains proxies.
- Electron: `classifyFullStop()` (`daemon-endpoint.cjs`) carries a non-negative integer `proxy_sessions` into the outcome (absent or malformed = unknown); ordinary Full Quit `_stopDaemon(..., { stopWatch: true })` polls `daemon.successor()` until found or the ~25 s bound when the count is `> 0`, and keeps the single `SUCCESSOR_GRACE_MS` probe when it is `0` or unknown. Bound origin, 1 s cadence and early stop per `(8803)`; unknown-count degradation (including the `close.cjs` fallback branch and rescue replacement outcomes) per `(8804)`; closed-set probe-mode log token per `(8805)`. Cutover (`_cutoverFullStop`) keeps its single probe.

Verification boundary:
- Unit tests in `agents-plugin-tool/desktop/test/close.test.cjs` and `runtime-manager.test.cjs` covering a successor appearing after +1.5 s (e.g., delayed beyond 3 s and within the settled window) as well as no-successor clean exit, the no-external-client short-probe path, the unknown-count degradation paths of `(8804)` (including a remote-lock-rescue replacement outcome), the `(8805)` log token, and the cutover path keeping its single probe per `(8801)`, all on injected fake timers. Local headless run: `cd agents-plugin-tool/desktop && node --test test/close.test.cjs test/runtime-manager.test.cjs test/daemon-endpoint.test.cjs`.
- `daemon-endpoint.test.cjs` covers `proxy_sessions` present, zero, absent (older daemon) and malformed in a 202 answer.
- Daemon: targeted `go test ./internal/wsdashboard -run '^(<touched shutdown-all tests>)$'` asserting `proxy_sessions` on 202 and 409 answers (no unfiltered `-race` on the `internal/wsdashboard` mega-package, per policy `(7569)=a`).
- Packaged or real Electron verification on the ThinkPad Windows host (`(8802)`; never a windowed Electron on the Home Mac) confirming the successor report fires when an isolated launcher client recovers a daemon after Full Quit.

### Result (318ddc06c6) - 2026-12-26

Landed on `impl/develop/waltz-yoyo-quirk` (base `706230d1b5`): `efdb1d37e9` implementation, `318ddc06c6` review repairs.

- Daemon: `FullStopResult` gains the additive integer `proxy_sessions`, set in `handleShutdownAll` on both 409 and 202 (on 202, before `go d.Close()`). The count comes from the new `launcherProxySessions()`, which counts only launcher raw-stream `/mcp` sessions (`proxyConn.launcher`).
- Electron:
  - `classifyFullStop()` carries `proxySessions` on a 202 only when it is a non-negative safe integer.
  - Ordinary Full Quit (`fullStop()` → `_stopDaemon(…, { pollSuccessor: true })`) polls `successor()` every `SUCCESSOR_POLL_MS` (1 s) from the confirmed exit. The poll is bounded by `SUCCESSOR_POLL_WINDOW_MS` (25 s) and by a 25-read cap, and it stops at the first hit.
  - The count drives the probe: when it is 0 the stop keeps the single `SUCCESSOR_GRACE_MS` probe; when it is unknown or malformed it keeps the legacy single probe.
  - A throwing `successor()` reads as no successor on both probe paths.
  - `_logFullStopOutcome` adds the closed-set token `successorProbe=polled|short|unknown`.
- Cutover is unaffected: on `develop` it stops through `stopPriorDaemonDirect` and never reaches `_stopDaemon`, so `(8801)` holds structurally. The `close.cjs` fallback changed only in a comment.
- Release compatibility: row 105 (T1); the next-row counter is now 106.

Verification:

- Home Mac:
  - `node --test test/close.test.cjs test/runtime-manager.test.cjs test/daemon-endpoint.test.cjs test/remote-lock-cutover.test.cjs` passes 183/183 at `318ddc06c6`. The backward-clock bound test fails once the read cap is removed (mutation check).
  - `go vet ./internal/wsdashboard ./internal/wsagent` is clean.
  - `go test ./internal/wsdashboard -run '^(TestFullStop.*|TestProxy.*|TestOrdinaryShutdownLeavesTheHolders|TestUnexemptMachinePostIsLoginRequired)$'` passes at `efdb1d37e9`; no Go file changed after that commit.
  - Full desktop suite at `efdb1d37e9`: 1250 pass / 8 fail / 6 skip. All 8 failures are Windows packaging tests that fail with `Cannot find module 'resedit'`, because the worktree has no `desktop/node_modules`; they are disjoint from this change.
- ThinkPad, real Electron 45.3.2 (`(8802)`). The commit was shipped as a `git archive`, and `git get-tar-commit-id` read `efdb1d37e9b34a…` on the host. The win32 daemon package was assembled from the same commit (`ws-mcp.exe` sha256 `b50ed47b…`, verified on the host). Runs used isolated HOME/LOCALAPPDATA/WS_CACHE_HOME, one stdio launcher MCP client, and tray Full Quit clicked through a scratch hook.
  - At `efdb1d37e9`: `shell.log` shows `full-stop outcome (kind=stopped exited=true successorProbe=polled)`. The successor info dialog ("…started a new empty background service (version 0.57.0-dev)") appeared 5.4 s after the click, and Electron exited with code 0.
  - Control with the `706230d1b5` electron sources: `full-stop outcome (kind=stopped exited=true)`, no successor dialog, and exit after 2.5 s, even though the launcher did start a successor daemon. This reproduces the original miss.
  - `318ddc06c6` only adds the poll's read cap, which is unit-covered; the ThinkPad run was not repeated for it.
- Review: full, four `:large` lenses over `706230d1b5..efdb1d37e9`.
  - Round 1: correctness, test and performance were clean. Fit raised one Important (the stale next-row counter), which `318ddc06c6` fixes.
  - Round 2 (correctness `:large`, `efdb1d37e9..318ddc06c6`): clean.


## Resolution (2026-12-26)

Full Quit polls for a launcher-recovered successor within 25 s when /shutdown/all reports launcher proxy sessions; verified on ThinkPad real Electron.
