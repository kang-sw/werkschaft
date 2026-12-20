---
title: 0.56.0 최초 기동 시 이전 버전 홀더 종료 확인 모달 및 안전한 전환 흐름
related:
  261127-bug-ws-cutover-floor-downgrade-startup-guard: shares minor-floor forward-only cutover boundary
  261122-feat-werkschaft-tray-notifications-full-quit: provides existing close.cjs native dialog reveal and /shutdown/all full-stop flow
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 5a0dc16d837521a7
sage-review-completeness-reviewed: 5a0dc16d837521a7
completed: 2026-12-21
---

# 0.56.0 First-Boot Prior-Minor Holder Cutover Confirmation Modal and Safe Stop Flow

## Background

Crossing from `0.55.x` to `0.56.0` introduces a T3 forward-only minor floor (`daemon-minor-floor = 0.56`) and Core-only shard routing (`ai-docs/manuals/release-compatibility.md` Rows 62–63). On the first `0.56.0` crossing (`firstHolderCutoverCrossing`), `preflightHolderCutover` intentionally runs read-only before `updateFloor` and refuses daemon startup if any `0.55.x` holder still has active/reserved/unacked children or unresolved records/hosted-exec rows.

Today, two UX gaps affect Desktop users upgrading from `0.55.x` to `0.56.0`:

1. `ShellUpdater.install` drains only the daemon (`POST /shutdown` with `intent: "pre-update-drain"`) while keeping session holders alive across app updates (`agents-plugin-tool/desktop/electron/daemon-endpoint.cjs:282-290`, `shell-updater.cjs:307-366`). On first `0.56.0` boot, `ws-mcp daemon-start` emits no structured cutover reason (`cmd/ws-mcp/proxy.go:645-649`) and Electron's `daemon-starter.cjs:58-86` discards `msg.error`, collapsing cutover refusals into generic `START_FAILED` / `REPLACEMENT_FAILED` states with no user prompt.
2. In the staged runtime-update path (`RuntimeManager.applyPending`, `runtime-manager.cjs:535-546`), any attempted refusal calls `_quarantineDir` on the staged `0.56.0` package, excluding a valid staged `0.56.0` package from automatic retry via quarantine (not permanently invalidating the binary; `agents-plugin-tool/desktop/electron/runtime-manager.cjs#L484-L495`, `#L535-L546`) because a prior-minor holder happened to be active during the swap.

Settled direction (Owner whiteboard `(6299)=a` and `(6309)=a`): add a structured first-crossing cutover refusal signal, show a native confirmation modal **only** when active prior-minor holders block the first `0.56.0` crossing, execute an Owner-first `/shutdown/all` + opt-in `--cutover-stop-holders` fallback on **Yes**, safely fall back to an eligible `0.55.x` LKG daemon (or quit cleanly) on **No**, and exempt `cutover-holders-active` refusals from `applyPending` quarantine while keeping Go's fail-closed `preflightHolderCutover` and forward-only `daemon-minor-floor` invariants intact.

## Decisions

- Supersedes 261217-feat-adapter-shard-routing-core-holder-cutover only for the explicitly consented, proof-gated pre-floor stop path approved by (6299)=a and (6309)=a; default read-only preflight, durable consumption before destructive retirement/Ack, complete locked re-preflight, and the forward-only floor remain binding.

- Lead clarification of `(6309)` (2026-12-21): the legacy non-modal classification, proof-gated external Ack, and checked fullStop outcomes below are confirmed technical consequences of `(6299)=a`, `(6309)=a`, Rows 62–63 and the never-fabricate-acknowledgements invariant.

- **Compatibility tier: T0 (additive relative to the already-settled `0.56.0` T3 boundary in Rows 62–63).**
  - `ws-mcp daemon-start` stdout JSON result (`agents-plugin-tool/cmd/ws-mcp/proxy.go:645-649`) adds an optional `"reason"` string field (`"cutover_holders_active"` or `"cutover_records_unresolved"`). Existing callers (including `0.55.x` `daemon-starter.cjs`) ignore unknown JSON keys and preserve existing `"error"` handling.
  - `--cutover-stop-holders` is an opt-in boolean CLI flag (default `false`) on `ws-mcp daemon-start` and `ws-mcp dashboard`, never implied by environment variables; standalone CLI and plugin launcher invocations without the flag retain the fail-closed read-only preflight default.
  - Changing Electron files under `agents-plugin-tool/desktop/electron/` automatically changes `shellRevision` (`desktop/scripts/shell-revision.cjs:9-56`), so `0.55.x` Desktop clients receive `0.56.0` via Full Shell Update (`update-feed.cjs:342-347`) and enter the first-boot modal flow cleanly.
  - Preserves all Row 62–63 T3 invariants: `daemon-minor-floor = 0.56` is written only after full `preflightHolderCutover` passes, rollback below `0.56` remains forbidden after floor commit, and unresolved records/hosted-exec acknowledgements are never fabricated.

- **Zero-modal guarantee on clean and subsequent boots (Owner `(6299)=a`, `(6309)=a`).**
  - The native confirmation modal fires **only** when a first-crossing cutover refusal returns the typed reason `cutover_holders_active` (candidate >= `0.56`, floor < `0.56`, and live/reserved/unacked prior-minor holder children exist).
  - Compatible restarts, post-crossing boots (`daemon-minor-floor >= 0.56`), and first crossings where all prior-minor holders are already idle (empty or exited+acked) pass preflight with zero modal.
  - Headless/test runs without an injected confirmation callback (`confirmCutoverStopHolders == null`) treat the prompt as **No** without blocking.

- **Typed Go refusal sentinels and deterministic starter classification (Owner `(6309)=a`).**
  - Introduce exported sentinels in `agents-plugin-tool/internal/wsdashboard`:
    - `ErrCutoverHoldersActive`: wraps only active Go holder child states (`pending`, `running`, `cleanup_pending`, `reserved`, and `exited && !acked` in `holderhub/preflight.go:281-297`), preserved via `%w` through `holder_cutover.go` and `holder_cutover_start.go`.
    - `ErrCutoverRecordsUnresolved`: distinct non-modal sentinel wrapping record-only legacy Python holder remains (`wsholder/preflight.go:30-91`), unresolved durable records (`holder_cutover_records.go`), or hosted-exec preflight rows (`execjob/hosted_preflight.go`), and never wrapped as `ErrCutoverHoldersActive`.
  - Starter JSON result contract (`cmd/ws-mcp/proxy.go:640-665`):
    ```json
    {
      "outcome": "unavailable",
      "port": 0,
      "pid": 0,
      "version": "0.56.0",
      "error": "<existing guided error text>",
      "reason": "cutover_holders_active" | "cutover_records_unresolved"
    }
    ```
    (`"reason"` omitted when empty/non-cutover).
  - Observed baseline: `agents-plugin-tool/cmd/ws-mcp/proxy.go#L640-L649` reads `port`, `pid`, and `version` from `ReadEndpoint(dir)`, adds `error` on failure, and has no `reason` field. It does not currently guarantee zero port/PID or candidate version on refusal. The JSON above is the intended target, not current behavior. The serving output path writes this result at `#L650-L653`; the non-serving error path calls `fatal` before JSON output at `#L657-L661`.
  - Detached-successor absence path guarantee (`wsdashboard/ensure.go:299-305`, `holder_cutover_start.go:105-119`): when serve mode does not capture an in-process successor error on a first-crossing refusal, run a failure-path classification-only holder census (same Discover/List inventory) so the starter deterministically classifies `ErrCutoverHoldersActive` (or `ErrCutoverRecordsUnresolved`) on both macOS and Windows without parsing successor stderr.
  - Electron refusal codes (`desktop/electron/daemon-connect.cjs`):
    - `REFUSAL_CODES` / `ConnectionError.code`: `'cutover-holders-active'` (triggers modal) and `'cutover-records-unresolved'` (triggers non-looping informational error, never re-opens the modal).
    - `daemon-starter.cjs:58-86` captures `msg.reason` on the finish result; `daemon-launch.cjs` and `daemon-lifecycle.cjs` forward `launch.reason`; `daemon-connect.cjs` branches on `launch.reason === 'cutover_holders_active'` / `'cutover_records_unresolved'` in both absence (`:165-172`) and daemon-alive (`:161`) branches instead of silently calling `fallBack` or collapsing into `REPLACEMENT_FAILED`.

- **Modal "Yes" path: Owner-first `/shutdown/all`, then `--cutover-stop-holders` fallback with OS-proven-dead record cleanup (Owner `(6309)=a`).**
  - **Step 1 (Owner-first graceful settlement):**
    1. If a `0.55.x` daemon is already running (alive branch), call `RuntimeManager.fullStop()` (`POST /shutdown/all` + `waitStopped`) so the `0.55.x` owner stops all holders, consumes exits, and durably settles records and hosted-exec rows, then retry `0.56.0` launch once.
    2. If no daemon is running (post-`preDrainDaemon` Full Shell Update absence branch) and an eligible `0.55.x` LKG daemon exists (`lkg.cjs` `Floor.admits`), explicitly start/reopen that `0.55.x` LKG daemon via a dedicated `RuntimeManager` / `daemon-connect.cjs` LKG helper (without causing a `0.56.0` failure loop), wait for it to settle, issue `fullStop()` (`POST /shutdown/all` + `waitStopped`), and then retry `0.56.0` launch.
  - Check the returned `RuntimeManager.fullStop()` outcome (`runtime-manager.cjs:312-332`): retry `0.56.0` only after confirmed `kind: stopped` and `exited: true`. If a successor is reported, revalidate the durable floor and current endpoint before acting. On unsupported, incomplete, unknown/error, not-connected, or stopped-but-not-exited outcomes, abort automatic cutover and show a non-looping informational refusal; never invoke the flag fallback from those outcomes.
  - **Step 2 (Opt-in `--cutover-stop-holders` fallback):**
    1. If no eligible `0.55.x` LKG exists (e.g., user previously ran only CLI/plugin `0.55.x`) or if the retry after a confirmed `stopped + exited` Step 1 still reports `cutover-holders-active`, retry `0.56.0` launch once with `--cutover-stop-holders` passed via `daemon-launch.cjs` (`cutoverStopHolders: true`).
    2. Plumb `--cutover-stop-holders` identically to `--below-floor`: `cmd/ws-mcp/proxy.go` → `wsdashboard.EnsureOptions.CutoverStopHolders` → `ensureDaemonArgs` → `cmd/ws-mcp/dashboard.go` → `wsdashboard.DaemonOptions.CutoverStopHolders`.
    3. When `CutoverStopHolders` is set during a first crossing, preliminary starter-side refusal (`ensure.go:238-244`) defers to the successor so one lock-protected routine owns stopping under `dashboard.lock` in `startDaemonWithHooks` (`daemon_start.go:120-127`): run `stopPriorMinorHolders(ctx, opts.Dir)`, then re-run full `preflightHolderCutover` fail-closed before `updateFloor`.
    4. `stopPriorMinorHolders` scans live+legacy roots × core/pty/shard namespaces (`holderhub/preflight.go:44-57`) under a bounded timeout:
       - Reclaims **only** holder record files whose process is OS-proven dead (`Dead == true`, `wsholdergo/discovery.go:180-189`); never unlinks live or indeterminate records blindly.
       - For live holders, permit whole-holder `Client.Shutdown` or any other destructive retirement only after existing durable owner/consumer proof covers every affected exit; protect newly produced exits with non-retiring child stop and normal existing-owner consumption before permitting retirement. If proof or safe ordering cannot be established, preserve the holder and recoverable RAM results and return `ErrCutoverRecordsUnresolved` without destructive retirement. Once safe, prefer whole-holder `Client.Shutdown` (5s TERM→KILL grace per child and tenant retirement), `Client.Ack` for exited-unacked children only when existing durable owner/consumer proof establishes that the exit was already durably consumed (persistence-before-Ack precedent: `holderhub/events.go:1030-1045`; `wsholdergo/server.go:554-567` alone checks only exited state), and Attach-displace + `Client.Stop` only where needed, waiting boundedly until records unlink.
       - Legacy Python holder remains (`wsholder/preflight.go:30-91`) establish only filesystem-record presence, not verified live child activity, and have no verified external stop RPC from Go: return non-modal `ErrCutoverRecordsUnresolved` without stopping or fabricating shutdown.
    5. If existing durable owner/consumer consumption proof is absent, do not Ack an exited-unacked child merely to clear `Remaining`; return `ErrCutoverRecordsUnresolved` so the original owner can settle it. No new reconciliation consumer is authorized.
    6. If post-stop re-preflight fails on durable records or hosted-exec rows, return `ErrCutoverRecordsUnresolved` (`reason: "cutover_records_unresolved"`), leave `daemon-minor-floor` untouched, and show a non-looping informational notice guiding the user to finish/close the original `0.55.x` owner. Never fabricate acknowledgements.

- **Modal "No" path: LKG fallback or clean quit, zero side effects (Owner `(6309)=a`).**
  - Leave `daemon-minor-floor` (< `0.56`) and all live `0.55.x` holders untouched.
  - Alive branch: keep attached to the running `0.55.x` daemon.
  - Absence branch: if an eligible `0.55.x` LKG exists (`Floor.admits`), explicitly fall back to and launch that `0.55.x` LKG daemon (using the existing `fallBack` / `reopen` + `launchKept` path) so the user can continue working and the `0.55.x` owner can settle/reclaim normally; otherwise quit `0.56.0` cleanly (`quitNow` / `app.exit(0)`). Never start `0.56.0` past a refused preflight.

- **Native dialog injection, reveal-before-show, and copy (Owner `(6309)=a`).**
  - Inject `options.confirmCutoverStopHolders` (async `() => Promise<boolean>`, default `null` → `false`) into `RuntimeManager` (and wire from `main.cjs`).
  - Follow `desktop/electron/close.cjs:211-239` precedent: reveal and focus a hidden/tray window before showing `dialog.showMessageBox` (with `buttons: ['Cancel', 'Stop Sessions & Upgrade']` or equivalent `[No, Yes]`, `defaultId: 0`, `cancelId: 0`, error catch → `false`, deduplicated once per connect attempt via existing connect dedup).
  - Use inline English dialog strings consistent with `desktop/electron/close.cjs:18-30` and `shell-updater.cjs:419-449` (no Electron main i18n catalog exists). Copy must state clearly that active `0.55.x` sessions/holders must stop before `0.56.0` can start, that choosing No keeps them running (falling back to `0.55.x` if available or quitting), and must not claim crossing is guaranteed if unresolved durable records remain.

- **`applyPending` quarantine exemption (Owner `(6309)=a`).**
  - In `desktop/electron/runtime-manager.cjs:535-546`, when staged runtime replacement fails with `refusalCode === 'cutover-holders-active'`, skip `_quarantineDir`, keep the staged `0.56.0` pending directory intact (`finish(false, failure.message, true)`; `agents-plugin-tool/desktop/electron/runtime-manager.cjs#L507-L513`), and route into the same confirmation modal (`Yes` retries staged candidate via Owner-first stop / `--cutover-stop-holders`; `No` rolls back to running/LKG without quarantining the pending directory).

- **Standalone CLI / plugin launcher behavior.**
  - Without `--cutover-stop-holders`, `ws-mcp daemon-start` keeps fail-closed read-only preflight and appends an actionable suffix to `ErrCutoverHoldersActive` errors (`holder_cutover_start.go:93-99`): `"; or re-run with --cutover-stop-holders to stop prior-minor holders first"`.
  - No `agents-plugin-wsflow/bin/ws-mcp-launcher.py` changes are required; default launcher behavior remains refuse + actionable message.

- **Rejected alternatives:**
  - *Option B (`(6309)`): simple external holder stop only, without Owner-first `/shutdown/all` or LKG fallback on No.* Rejected because active turns leave unresolved records/hosted-exec rows that external holder stop cannot legally settle, and clicking No after `preDrainDaemon` would leave desktop users with no running daemon even when a valid `0.55.x` LKG exists.
  - *Option C (`(6309)`): defer confirmation modal and holder stop, shipping only fail-closed refusal + `applyPending` non-quarantine.* Rejected per Owner `(6299)=a` and `(6309)=a`.
  - *Stderr substring parsing in Electron or env-var activation of `--cutover-stop-holders`.* Rejected because detached-successor stderr is platform/serve-mode dependent and env vars risk unintended holder termination from CLI/plugin callers.
  - *Treating record-only legacy remains as verified active children, retiring a holder or acknowledging merely to clear `Remaining` without durable consumption proof, or invoking flag fallback after failed/uncertain Owner-first shutdown.* Rejected by the lead clarification of `(6309)` as inconsistent with the active-only modal and fail-closed durable-consumption/floor invariants.
  - *Fabricating record acknowledgements, bypassing preflight on "No", or allowing post-floor rollback.* Rejected — violates Rows 62–63 forward-only T3 invariants.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- Binding manuals (read before editing matching paths):
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`, Rows 62–63)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`, Rule 6 max 3 resident `ws-mcp` processes at steady state; no leaked/orphaned holders after cutover)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`, unified 1m/3m test wait criteria — `wstestutil.Wait*`, no raw `time.Sleep`/unjustified timers, OS/CI parity guards)
  - `ai-docs/manuals/ws-mcp.md` (holder cutover & Full Quit runbook)
- Destructive retirement (including physical-holder `Client.Shutdown`) and external Ack must follow existing durable owner/consumer proof of completed consumption for every affected exit; preserve recoverable RAM results when proof is absent. Physical Shutdown may retire despite unacked exits (`wsholdergo/server.go:651,694-705`), so it cannot precede this proof gate; `exited` or `Remaining` alone is insufficient. Missing proof returns non-modal `ErrCutoverRecordsUnresolved`; no new reconciliation consumer is authorized.
- Go test seams: inject cutover stop-routine hooks via `holder_cutover_start.go:15-45` hook struct rather than process globals.
- Never claim OS reboot alone clears cutover: dead holder `.json` records still fail preflight on authentication unless reclaimed by the `0.55.x` owner or OS-proven-dead (`Dead == true`) cleanup during `--cutover-stop-holders`.
- Owner-first recovery checks fullStop results before retry: only stopped+exited permits retry; successor presence requires floor/endpoint revalidation, and non-success/uncertain outcomes end the attempt without flag fallback.
- Record-only legacy Python evidence never triggers the active-holder modal or external stop; refuse non-modally as unresolved.
- Bounded recovery: respect existing connect dedup (`runtime-manager.cjs:161-179`, `main.cjs:547-550`) and recovery burst cap (`runtime-manager.cjs:244-257`) so neither "No" nor `cutover-records-unresolved` can loop modals.
- Never run `scripts/dev.py rerun daemon` or live-source swaps inside `ws/exec.locked`; route heavy Go/Desktop builds and test suites through `ws/exec.locked`.

## Prior Decisions

- Supersedes 261217-feat-adapter-shard-routing-core-holder-cutover only for the explicitly consented, proof-gated pre-floor stop path approved by (6299)=a and (6309)=a; default read-only preflight, durable consumption before destructive retirement/Ack, complete locked re-preflight, and the forward-only floor remain binding.
- 375036e76043 (2026-12-19, commit): "T3 0.55 -> 0.56 compatibility boundary" — bearing: constrains
- 261217-feat-adapter-shard-routing-core-holder-cutover (ticket): "First crossing candidate >=0.56 with absent/<0.56 floor runs read-only preliminary preflight before both Ensure replacement paths" — bearing: constrains
- 261202-feat-ws-holder-pipe-consumers-go-core-cutover (ticket): "The lead approved T0 request-stop and delayed-reservation alias extensions" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names Go startup and Electron lifecycle files under agents-plugin-tool/ |
| scope.surface | public-interface | daemon-start JSON reason and opt-in daemon-start/dashboard CLI flag |
| scope.new_public_symbol | yes | Proposed ErrCutoverHoldersActive and ErrCutoverRecordsUnresolved; bounded search of cmd/ws-mcp, internal/wsdashboard and desktop/electron found neither reason nor flag implemented |
| scope.new_type_contract | yes | EnsureOptions.CutoverStopHolders, DaemonOptions.CutoverStopHolders, optional reason and confirmation callback |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/holder_cutover_start_test.go; agents-plugin-tool/desktop/test/daemon-connect.test.cjs and runtime-manager.test.cjs |
| complexity.reuse_points | confirmed | holderCutoverStartHooks; fullStop; fallBack/reopen/launchKept; close.cjs reveal/confirm |
| complexity.side_effect_risk | high | Affirmative consent terminates live holders and may advance a forward-only floor |
| risk.correctness | high | Detached startup classification, legacy record-only non-modal refusal, proof-gated destructive retirement and durable acknowledgements, checked fullStop outcomes and floor advancement must remain ordered |
| risk.fit | high | First-crossing modal spans alive/absence, LKG and staged-runtime paths |
| risk.test | high | Real holder retirement and packaged macOS/Windows dialog behavior require isolated lifecycle coverage |
| risk.security_or_contract | high | Destructive opt-in CLI path and OS death proof must preserve authenticated control and T3 floor invariants |

## Phases

### Phase 1: Structured cutover refusal, Owner-first + `--cutover-stop-holders` stop path, native Electron modal, and `applyPending` quarantine exemption

Deliver the complete Go + Electron first-crossing cutover confirmation flow and regression coverage as one cohesive vertical slice:

1. **Go typed sentinels, starter JSON `reason`, and CLI flag plumbing:**
   - Add `ErrCutoverHoldersActive` and `ErrCutoverRecordsUnresolved` in `agents-plugin-tool/internal/wsdashboard` and wrap the corresponding preflight legs (`holderhub/preflight.go`, `wsholder/preflight.go`, `holder_cutover_records.go`, `execjob/hosted_preflight.go`) through `holder_cutover.go` / `holder_cutover_start.go` with `%w`.
   - Append the actionable `--cutover-stop-holders` CLI hint suffix to `ErrCutoverHoldersActive` messages in `holder_cutover_start.go`.
   - Emit optional `"reason": "cutover_holders_active" | "cutover_records_unresolved"` on the `daemon-start` JSON output in `cmd/ws-mcp/proxy.go`, and add failure-path classification-only holder census on detached-successor absence refusals (`ensure.go`, `holder_cutover_start.go`).
   - Plumb `--cutover-stop-holders` (`proxy.go` → `EnsureOptions.CutoverStopHolders` → `ensureDaemonArgs` → `dashboard.go` → `DaemonOptions.CutoverStopHolders`), deferring preliminary refusal when set.
2. **Go lock-protected `stopPriorMinorHolders` routine (`daemon_start.go` / `holder_cutover_start.go`):**
   - Under `dashboard.lock` on first crossing with `CutoverStopHolders == true`, stop live prior-minor Go holders across live+legacy × core/pty/shard namespaces (using non-retiring child stops and normal existing-owner consumption where needed before retirement; both whole-holder `Client.Shutdown`/destructive retirement and `Client.Ack` require existing durable owner/consumer consumption proof for all affected exits, including newly stopped children; absent proof preserve the live holder/recoverable results and return `ErrCutoverRecordsUnresolved`; then bounded wait for record unlink), reclaim **only** OS-proven-dead (`Dead == true`) records, classify record-only legacy Python remains as non-modal `ErrCutoverRecordsUnresolved`, and re-run full `preflightHolderCutover` fail-closed before `updateFloor`.
   - Add unit/integration hook seams in `holder_cutover_start.go` and never fabricate record/exec acknowledgements.
3. **Electron starter/connect plumbing, Owner-first stop + LKG fallback, native modal, and `applyPending` exemption:**
   - Capture `msg.reason` in `daemon-starter.cjs` and forward through `daemon-launch.cjs` (adding `--cutover-stop-holders` when requested) and `daemon-lifecycle.cjs`.
   - Branch in `daemon-connect.cjs` on `cutover_holders_active` and `cutover_records_unresolved` in both absence and alive paths (`REFUSAL_CODES` / `ConnectionError.code`), and expose a targeted LKG reopen/fallback helper for explicit Owner-first stop and "No" fallback without triggering `0.56.0` error loops.
   - Wire `options.confirmCutoverStopHolders` in `runtime-manager.cjs` and `main.cjs` (reveal+focus hidden/tray window per `close.cjs:211-239`, `[No, Yes]` with `defaultId: 0, cancelId: 0`, null → `false` in tests/headless):
     - **Yes**: Owner-first `fullStop()` on running `0.55.x` daemon or reopened eligible `0.55.x` LKG → check `fullStop()` and retry `0.56.0` only after `stopped + exited`; revalidate floor/endpoint on a successor; abort with a non-looping informational refusal on unsupported/incomplete/unknown/error/stopped-but-not-exited; fallback once to `--cutover-stop-holders` only if no eligible LKG exists or holders remain after a successful-stop retry → on `cutover-records-unresolved`, show non-looping informational notice.
     - **No**: leave floor/holders untouched; stay on running `0.55.x` daemon, else launch eligible `0.55.x` LKG, else `quitNow`.
   - Exempt `cutover-holders-active` from `_quarantineDir` in `runtime-manager.cjs:applyPending`, keeping the pending dir intact and routing through the same confirmation modal.
4. **Verification:**
   - Go tests (`agents-plugin-tool`, via `ws/exec.locked`):
     - `ErrCutoverHoldersActive` classification on both preliminary (daemon-alive) and locked/detached-successor (absence) paths; JSON `"reason": "cutover_holders_active"` emission; no-flag default leaves holders and `daemon-minor-floor` untouched and includes the CLI hint suffix.
     - `stopPriorMinorHolders` with real holder fixture: running child stopped without premature retirement → existing owner/consumer durably consumes exit and establishes proof → legitimate Ack and proof-gated holder retirement/record unlink → re-preflight passes → `daemon-minor-floor = 0.56` written; OS-proven-dead (`Dead == true`) record reclaimed while live/indeterminate records are not blindly deleted.
     - Record-only legacy Python remains are non-modal `ErrCutoverRecordsUnresolved`. External Ack is allowed only after existing durable owner/consumer consumption proof; a physical holder with memory-only unacked exits must refuse without Shutdown/destructive retirement, Ack, result loss or floor change; prove results remain recoverable. Add the same refusal coverage when a running child produces a new exit during stopping. Shutdown success, record unlink, and final preflight are never substitutes for consumption proof. Unresolved durable records / hosted-exec after holder stop still fail closed with `ErrCutoverRecordsUnresolved` (`reason: "cutover_records_unresolved"`) and never write `daemon-minor-floor = 0.56`.
     - Zero-modal / non-crossing invariance: once floor >= `0.56` or holders are idle, preflight passes with no stop/refusal.
     - Unified wait criteria & static guards (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`) pass cleanly.
   - Desktop/Electron tests (`agents-plugin-tool/desktop`, `npm test` via `ws/exec.locked`):
     - `daemon-starter.cjs` / `daemon-launch.cjs` `reason` passthrough and `--cutover-stop-holders` argv plumbing.
     - `daemon-connect.cjs` / `runtime-manager.cjs` branching for `cutover-holders-active` and `cutover-records-unresolved` across alive and absence paths with injected `confirmCutoverStopHolders` (`true`, `false`, `null`/headless).
     - Yes path: Owner-first `fullStop()` on running `0.55.x` daemon, Owner-first reopen LKG + `fullStop()` when absent + LKG present, fallback to `--cutover-stop-holders` only when no eligible LKG exists or still active after a confirmed stopped+exited retry, and non-looping informational stop on `cutover-records-unresolved`. Assert that unsupported, incomplete, unknown/error, and stopped-but-not-exited fullStop outcomes never trigger cutover retry or flag fallback; successor outcomes revalidate floor/endpoint before acting.
     - No path: LKG fallback when eligible LKG exists, clean quit when no LKG exists, floor/holders untouched.
     - `applyPending` skips `_quarantineDir` on `cutover-holders-active`, keeps pending dir, and routes through the modal.
     - `main.cjs` dialog wiring reveals hidden/tray window before `showMessageBox` and deduplicates per connect attempt.

### Result (3c5e0cb474) - 2026-12-21

- Implemented structured active-holder and unresolved-record refusals on both starter paths, including detached classification, zeroed endpoint identity and opt-in CLI forwarding. Default first-crossing preflight remains read-only. Compatible restarts skip cutover.
- The opt-in path holds `dashboard.lock`, rechecks death and record identity under the existing generation locks, stops only orphaned running children without retiring their holder, and requires an observed original-owner Ack for each exit before retirement. The starter never issues Ack. Missing proof preserves recoverable results and refuses the crossing. Full preflight still precedes floor advancement. Stateless discovery reuses guarded cleanup without constructing a spawn-capable manager.
- Desktop confirms once, defaults to Cancel and keeps pending updates on refusal. It verifies the 0.55.x owner, checks full-stop and exit before retry, and bounds the flag fallback. A reopened owner must match a `started` result by PID, port and version, plus the saved executable digest. This protects a same-version daemon that wins a concurrent reconnect.
- Offline focused `go test -race -count=1` passed 229 tests and subtests across `cmd/ws-mcp`, `internal/{wsdashboard,holderhub,wsholder,wsholdergo,execjob,wstestutil,frontendcontract}`, including both process guards, both wait ratchets and Windows static guards. One Windows-only CLI test skipped. The process audit found zero leaked direct children. Desktop `npm test` passed 841 tests using local lockfile-matched dependencies. Five native Windows tests and one opt-in Chromium test skipped. Package assets and `git diff --check` passed. Zero warnings. No live daemon or native Desktop cutover was exercised.
- Full independent review covered `222321e1f6..3c5e0cb474`, including the repair to bind reopened-owner consent. All four large reviewers returned clean final receipts with no escalation. One minor test limitation remains in `holder_cutover_stop_test.go`. Immediate cancellation can precede the stop routine's orphan claim in the Hub-owned case, although the test separately exercises the protocol ownership check.
