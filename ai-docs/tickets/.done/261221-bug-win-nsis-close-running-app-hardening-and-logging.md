---
title: Windows NSIS 설치 프로그램 앱 종료(CloseRunningApp) 보강·실패 진단 로그 및 실종료 테스트 추가
related:
  261221-bug-win-nsis-infallible-rename-aside-install: follow-up hardening CloseRunningApp and adding unstubbed real-kill Win11 native coverage
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 5ee5e995d2602ff2
sage-review-completeness-reviewed: 5ee5e995d2602ff2
completed: 2026-12-21
---

# Windows NSIS Installer App-Close (CloseRunningApp) Hardening, Failure Diagnostic Logging, and Real-Kill Tests

## Background

1. During live Windows 11 testing of `v0.56.0-canary.3` Setup.exe over a running `v0.56.0-canary.2`, the new rename-aside overwrite engine succeeded with zero `.old-*` / lock leftovers, but the installer's pre-install app-close step surfaced a close-failure dialog.
2. A source audit of `agents-plugin-tool/desktop/installer/bridge.nsi:260-320` (`APP_PROCESS_FUNCTIONS` / `AppRunning` / `CloseRunningApp`) and `desktop/test/bridge-native.cjs` exposed four concrete defects:
   - **Discarded `taskkill` diagnostics (`:299-300`):** `nsExec::Exec '"$SYSDIR\taskkill.exe" /F /IM ${MAINBINARYNAME}'` followed by an unchecked `Pop $R8` discards the exit code without capturing command output (agents-plugin-tool/desktop/installer/bridge.nsi#L299-L300), making access-denied, antivirus interference, or spawn failures completely invisible post hoc.
   - **Short ~5s kill loop against a multi-process Electron app (`:298-307`):** `CloseRunningApp` retries only 5 times x `Sleep 1000` (~5s) using image-name-only `tasklist`; lingering same-image Electron children (crashpad-handler, GPU, renderer, utility) or corporate antivirus handle scans exceeding 5s exhaust the loop and immediately hard-abort Setup (`:308-314`) with no Retry option.
   - **Fail-open `AppRunning` detection (`:267-274`):** every result other than exit code 0, including command errors, maps to `$R9=0` (not running); the pipeline exposes the final `find.exe` status rather than independently checking `tasklist.exe`, allowing detection failures to proceed as not-running (agents-plugin-tool/desktop/installer/bridge.nsi#L267-L274); additionally `ExecToStack` pops 2 items without sentinel draining.
   - **Zero automated test coverage of the real kill path:** `desktop/test/bridge-native.cjs:14,96-98,138-140` stubs out `AppRunning` and `taskkill` completely for all variants, so this native harness does not exercise the real close path (agents-plugin-tool/desktop/test/bridge-native.cjs#L94-L98, #L138-L140; bounded search for CloseRunningApp|taskkill|real-kill under agents-plugin-tool/desktop/test found only the native harness and its two static test files).

## Decisions

- **`(6406)=a` — Harden `bridge.nsi` `CloseRunningApp` in `v0.56.0-canary.4` and add real Windows 11 multi-process kill coverage:**
  - **Self-contained scope:** modify ONLY `agents-plugin-tool/desktop/installer/bridge.nsi` and the three installer test files (`desktop/test/bridge-native.cjs`, `desktop/test/bridge-nsh.test.cjs`, `desktop/test/bridge-transaction.test.cjs`). Leave `package-win.cjs`, `update-install.cjs`, `shell-updater.cjs`, and `identity.cjs` untouched.
  - **Preserve daemon-survival and passive/silent contracts:** NEVER use `/T` on `taskkill` (a running daemon may be a child of the shell and MUST survive updates); NEVER show interactive dialogs in `/P` passive or `/S` silent mode (preserve `DetailPrint` + `SetErrorLevel 2` + `Quit` for the `/P /UPDATE /R` in-app updater contract); keep `RequestExecutionLevel user`.
  - **`CloseRunningApp` / `AppRunning` hardening in `bridge.nsi`:**
    1. Wrap `!define MAINBINARYNAME "werkschaft-desktop.exe"` (`:50`) in `!ifndef MAINBINARYNAME ... !endif` (production builds without `/DMAINBINARYNAME` stay byte-identical; every reference in `bridge.nsi` is already macro-driven at `:50,246,267,299,377,1274`).
    2. Switch `taskkill /F /IM ${MAINBINARYNAME}` from `nsExec::Exec` to `nsExec::ExecToStack` with sentinel stack draining (`Push "__WS_SENTINEL__"`, pop the exit code and output, drain to the sentinel), saving the last `taskkill` exit code and output into dedicated `Var`s BEFORE calling `AppRunning` (which clobbers `$R7-$R9`). Apply the same `ClearErrors` + sentinel pattern in `AppRunning`.
    3. Make `AppRunning` fail-closed: on `${Errors}` or sentinel underflow, return a distinct unknown state (`$R9=2`) treated as still-running during grace and as failure (never "not running") on kill-loop exhaustion.
    4. Extend the kill-and-settle loop from 5 x `Sleep 1000` to 20 x `Sleep 1000` (~20-25s wall clock), keeping the 20 x `Sleep 500` initial grace wait unchanged.
    5. In interactive mode (not `${Silent}` and `$PassiveMode <> 1`), use a bounded `MB_RETRYCANCEL` retry flow (keeping single-`MessageBox` discipline) so the user can retry without restarting Setup from scratch, while `IDCANCEL` preserves `Abort "${PRODUCTNAME} is still running."`.
    6. On close failure, write a best-effort bounded diagnostic log (`$TEMP\werkschaft-install-close.log`, overwrite mode `w`, image name, mode, attempt counts, last `taskkill` exit code + output truncated to <= 1024 chars, last `AppRunning` exit/output; zero secrets; errors ignored so logging never alters the install outcome).
  - **Real Windows 11 multi-process native kill test (`real-kill` variant):**
    1. In `desktop/test/bridge-native.cjs`, add a `real-kill` variant to `VARIANTS` that splices `/DMAINBINARYNAME=werkschaft-close-test-<pid>.exe` right before the script path in `compileVariant` (without modifying `package-win.cjs`), keeps the LaunchApp/shortcut/WriteReg stubs, and leaves `AppRunning` and `taskkill` **100% real and unstubbed**. Update the existing stub regexes (`:96-98`) for the non-`real-kill` variants to match the hardened `AppRunning`/`taskkill` syntax.
    2. Add a native scenario spawning a pid-unique multi-process dummy tree outside `installRoot` (a copied `node.exe` named `werkschaft-close-test-<pid>.exe` spawning a child from the same `process.execPath` so both share the exact test image name) PLUS a different-image sibling (`werkschaft-close-daemon-<pid>.exe`), running `real-kill` with `/P`, and asserting exit 0, `expectNewInstall`, BOTH test-image processes terminated, AND the different-image daemon sibling STILL ALIVE (proving `/IM` scoping and no-`/T` daemon survival end-to-end). Also cover `un.CloseRunningApp` via uninstall `/S` against a re-spawned dummy tree.
    3. Update `desktop/test/bridge-nsh.test.cjs` static assertions for the new `ExecToStack`, `!ifndef MAINBINARYNAME`, the 20-attempt bound, `MB_RETRYCANCEL`, fail-closed `ClearErrors`/`${Errors}`, sentinel drain, and the `$TEMP` diagnostic log, while keeping the no-`/T`, `Sleep 500`, `Sleep 1000`, single `MessageBox`, and passive 3-line `DetailPrint`/`SetErrorLevel`/`Quit` pins.
    4. Update `desktop/test/bridge-transaction.test.cjs` isolation loop (`:87-102`) to exempt ONLY the `real-kill` variant from the `nsExec`/`taskkill`/`tasklist` absence check, while preserving all other isolation assertions.
  - **Compatibility Tier Verdict: T0 transparent** (installer-internal hardening; the `/P /UPDATE /R` contract with `update-install.cjs` and the production binary name `werkschaft-desktop.exe` are unchanged; no cross-version daemon/MCP/store surface is touched).

- (6421) Announced (auto-confirmed from fact-populator gap): The newer owner-confirmed (6406)=a diagnostic requirement supersedes the related completed ticket's blanket no-`$TEMP` prohibition only for overwrite-mode `$TEMP\werkschaft-install-close.log`. Retain all other filesystem boundaries; update the blanket assertion in `bridge-nsh.test.cjs` to enforce this exact exception. Citation: (6406)=a hardening item 6 versus `261221-bug-win-nsis-infallible-rename-aside-install` Constraints (NSIS filesystem boundary).
- (6422) Announced (auto-confirmed from fact-populator gap): Apply the real-kill-only process-command exception to BOTH the native harness isolation guard (`bridge-native.cjs`, currently lines 138-140) and `bridge-transaction.test.cjs`; all other variants retain the exclusion. Citation: (6406)=a explicitly requires real unstubbed AppRunning/taskkill in that variant, which the current native guard would reject.
- (6423) Technical (auto-confirmed from fact-populator gap): Establish tasklist execution success independently before accepting any no-match result; command/spawn/error/timeout or malformed detection results return unknown (`$R9=2`). Independent command-status validation over interpreting only the trailing find status prevents upstream failure being mistaken for a stopped app. Rejected: retaining the existing tasklist-to-find pipeline as the sole success signal.

- (6424) Announced (auto-confirmed from autonomous design issue): Apply the exact diagnostic-log TEMP exception to the additional mutation-boundary assertions in `bridge-transaction.test.cjs` (currently lines 234-255), preserving every other filesystem boundary. Citation: confirmed (6406)=a item 6 and (6421); the existing transaction assertions otherwise reject the approved write.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- Reference manuals: `ai-docs/manuals/testing.md`, `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/desktop-canary.md`.
- Scope is confined to `agents-plugin-tool/desktop/installer/bridge.nsi` and `agents-plugin-tool/desktop/test/{bridge-native.cjs,bridge-nsh.test.cjs,bridge-transaction.test.cjs}`; do NOT modify `package-win.cjs`, `update-install.cjs`, or `shell-updater.cjs`.
- NEVER use `/T` on `taskkill`: a running daemon may be a child of the shell and MUST survive updates.
- NEVER show interactive dialogs in `/P` passive or `/S` silent mode; preserve `DetailPrint` + `SetErrorLevel 2` + `Quit` for the `/P /UPDATE /R` in-app updater contract, and keep `RequestExecutionLevel user`.
- The native test MUST NEVER target `werkschaft-desktop.exe` directly (it must use a pid-unique `/DMAINBINARYNAME`), so running the tests on a machine with a live Werkschaft Desktop never kills the developer's app.
- The interactive `MB_RETRYCANCEL` UX cannot be driven by unattended `/P`/`/S` native tests: interactive retry is covered by static assertions in `bridge-nsh.test.cjs`, while unstubbed detection + multi-process kill + daemon survival + uninstall close must be natively verified on Windows 11 (the current harness stubs the process path: agents-plugin-tool/desktop/test/bridge-native.cjs#L94-L98).

## Prior Decisions

- 261221-bug-win-nsis-infallible-rename-aside-install (2026-12-21, commit): "Native Windows 11 (6382) verification on ThinkPad (MakeNSIS v3.10): npm test 897 pass / 0 fail" — bearing: supports
- 52051d520ea0 (2026-12-21, commit): "Changed only the CreateFileW flag from 33554560 (0x02000080) to 2097280 (0x00200080)" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Four scoped files: agents-plugin-tool/desktop/installer/bridge.nsi and agents-plugin-tool/desktop/test/{bridge-native.cjs,bridge-nsh.test.cjs,bridge-transaction.test.cjs}. |
| scope.surface | internal | Installer APP_PROCESS_FUNCTIONS and native fixture harness; updater invocation preserved. |
| scope.new_public_symbol | no | No exported product symbol is planned; MAINBINARYNAME override is fixture compilation support. |
| scope.new_type_contract | no | R9 unknown state and diagnostic Vars are installer-internal; no shared signature or persisted protocol changes. |
| scope.test_surface | existing | The three named desktop/test files already exist; bridge-native.cjs#L45 has five existing variants. |
| complexity.reuse_points | confirmed | APP_PROCESS_FUNCTIONS generates installer and uninstaller functions (bridge.nsi#L265-L320); compileVariant reuses win.nsisArgs (bridge-native.cjs#L333-L340). |
| complexity.side_effect_risk | high | Real taskkill terminates processes; fixed TEMP log writes occur on failure. |
| risk.correctness | high | Detection errors must never permit live-app mutation; stack and retry control flow affect install and uninstall. |
| risk.fit | moderate | Confirmed four-file scope must reconcile existing TEMP and harness-isolation assertions. |
| risk.test | high | Unstubbed Windows process tests are new scenarios; interactive retry remains statically covered only. |
| risk.security_or_contract | moderate | Daemon survival, unique test image targeting, bounded diagnostics and passive/silent exit behavior must hold. |

## Phases

### Phase 1: Harden CloseRunningApp/AppRunning, add failure diagnostics, and add unstubbed real-kill Windows 11 coverage

Harden `AppRunning` and `CloseRunningApp` in `bridge.nsi` per `## Decisions` (the `!ifndef MAINBINARYNAME` guard, the `ExecToStack` + sentinel-drain capture with saved last-`taskkill` diagnostics, the fail-closed `$R9=2` unknown state, the 20 x `Sleep 1000` kill loop with the unchanged 20 x `Sleep 500` grace wait, the bounded interactive `MB_RETRYCANCEL` retry flow, and the best-effort bounded `$TEMP\werkschaft-install-close.log` on failure), and add the unstubbed `real-kill` multi-process native scenario (test-image parent + child killed, different-image daemon sibling alive, uninstall `/S` close covered) with the matching static and isolation updates in `bridge-nsh.test.cjs` and `bridge-transaction.test.cjs`, all inside the self-contained scope above. Apply (6421)-(6424): narrow the TEMP assertions in both static test files to the diagnostic-log exception, update both native and transaction isolation guards, and retire the unchecked pipeline-only detection in favor of independently validated tasklist status.

### Result (df4a1e19ca) - 2026-12-21

The first review covered `df4a1e19ca`. Windows acceptance passed after two repairs, at `43449f2102a3a8d3c80be6f13e92eb8fff92f070`.

The installer and uninstaller now accept absence only after a successful CSV query matches a validated, localized no-match response. The shared close routine drains command results to a sentinel, preserves the last kill diagnostics, and blocks mutation on unresolved detection errors. After the grace period it allows 20 image-only attempts per batch. Interactive users can authorize one more batch through the shared Retry/Cancel prompt. Passive and silent runs preserve exit 2 on failure without prompts. Failure logging overwrites only `$TEMP\werkschaft-install-close.log` and cannot change the outcome. The production image and `/P /UPDATE /R` contract remain unchanged (T0).

The first Windows run passed 15 of 16 scenarios. Node's inherited descriptors let direct process commands bypass the NSIS capture pipes, and the fixture parent's Windows job killed its descendants on exit. Commit `7c518541e8` detached both fixture grandchildren while keeping their lifetime under harness socket control. Commit `43449f2102` applied `/OEM` and one system `cmd.exe /D /S /C` invocation per command to capture localized output and preserve each exit code. Only the `real-kill` fixture runs those commands, with a PID-specific test image.

#### Acceptance on the repaired candidate

All commands ran from `agents-plugin-tool/desktop`.

- On macOS arm64 with Node v25.9.0, `node --check` passed for all three changed JavaScript files. The two focused test files passed 44/44. The locked `npm test` run exited 0 in 7.67 s with 965 passed, 0 failed and 6 skipped out of 971 (five Windows-only tests and the opt-in Chromium test). The copied-Node smoke test confirmed both descendants survived parent exit and all three processes exited during cleanup in each run. These checks emitted zero warnings.
- The lead verified the exact repaired commit on the Korean Windows 11 ThinkPad, `ki608@192.168.33.6` in `C:\Users\ki608\ws-pre-ci-devenv`, using MakeNSIS v3.10. The checkout was clean before and after, with `PRE_DUMMY_PROCS=[]` and `POST_DUMMY_PROCS=[]`.
- `node test/bridge-native.cjs` exited 0 in 88.56 s with 16 passed, 0 failed, 0 skipped and 0 MakeNSIS warnings. Both `real-kill` phases (passive `/P` install and silent `/S` uninstall with a fresh tree) terminated both target processes, left the different-image daemon alive and leaked no command output to stdout or stderr.
- Windows `npm test` exited 0 in 29.69 s with 952 passed, 0 failed and 19 skipped out of 971. Skips covered unset `WS_PLAYWRIGHT_MODULE`, privileged symlink creation and POSIX/macOS/Linux-only tests.
- Windows `node scripts/package.cjs --bundles nsis` with `WERKSCHAFT_EVALUATION=1` and staged `ws-mcp-windows-amd64.exe` 0.56.0 (`43449f2102a3`) exited 0 in 215.48 s with 0 MakeNSIS warnings. The output `Werkschaft-win32-x64-setup.exe` was 147,442,203 bytes with an MZ header and 30.0% compression.

#### Review and coverage

Full R2 review recorded four clean, authenticated, read-only `:large` receipts for `3f348677229e06570d790f8a4ed321ebe1d3d6a1..43449f2102a3a8d3c80be6f13e92eb8fff92f070`.

| Lens | Reviewer |
| --- | --- |
| Correctness | `mutilatorvagabondthirstyentertain` |
| Fit | `hulkbrokendarnrobe` |
| Test | `reverbembodymutinydelegator` |
| Performance | `relishspearheadnastilyunscented` |

No Critical or Important findings remained. Interactive Retry/Cancel has static coverage. The remaining minor test gap concerns malformed command frames. Static checks and an earlier ad hoc simulation covered them, but the native harness has no committed fault-injection cases for these frames.

## Verification

- `npm test` in `agents-plugin-tool/desktop` (all static `bridge-nsh.test.cjs` and `bridge-transaction.test.cjs` assertions pass on macOS/Linux/Windows).
- Verify negative detection cases (spawn/command failure, malformed or missing stack results, and tasklist failure with no matching output) remain unknown and cannot reach install/uninstall mutation; keep other variants isolated and test that only the exact diagnostic TEMP path is allowed.
- Native Windows 11 MakeNSIS execution of `bridge-native.cjs` (including the new `real-kill` multi-process + daemon-survival + uninstall scenarios) verified on a Windows 11 host with MakeNSIS v3.x (0 warnings, all scenarios pass).
