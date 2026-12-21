---
title: "Windows NSIS 3단계 무실패 덮어쓰기(rename-aside) 및 잔여 파일 기동 스위프 구현"
related:
  261221-bug-desktop-canary-update-feed-and-cutover-409-observability: sibling fix in v0.56.0-canary.3 Windows 11 bundle (independent; no file conflict)
  261109-research-windows-code-signing-signpath: separate Authenticode signing track (unsigned binaries invite V3 handle locks)
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: da0c122fed95613c
sage-review-design-reviewed: da0c122fed95613c
completed: 2026-12-21
---

# Windows NSIS 3-Layer Infallible Rename-Aside Overwrite and Startup Leftover Sweep

## Background

During native Windows 11 acceptance testing of `v0.56.0-canary.2` installed over a running `0.55.9` Werkschaft Desktop (`%LOCALAPPDATA%\Werkschaft`), the hand-rolled NSIS installer (`agents-plugin-tool/desktop/installer/bridge.nsi`) closed the running application and immediately attempted an in-place `RMDir /r` + `File /r` overwrite. Under corporate antivirus real-time scanning (AhnLab V3 scanning unsigned Windows executables), `werkschaft-desktop.exe` remained briefly locked right after `taskkill`, causing repeated NSIS write-failure assertion modals until Retry was clicked repeatedly.

Inspection of `agents-plugin-tool/desktop/installer/bridge.nsi` and `agents-plugin-tool/desktop/electron/update-install.cjs` confirmed four structural gaps:

1. No post-kill AV handle-settle wait before touching install-directory files, and no bounded write/rename retry.
2. No per-entry rename-aside backup (`.old-<tag>`) and no rollback if extraction (`SetCompressor /SOLID lzma` `File /r`), `resources\bundle-type` write, or `WriteUninstaller` fails mid-way.
3. No `/REBOOTOK` fallback, no next-install sweep of prior `.old-*` directories, and no uninstall sweep (`UNINSTALL_LIST` from `package-win.cjs` is a build-time top-level snapshot, so runtime `.old-*` residue causes non-recursive `RMDir "$INSTDIR"` to silently leave `$INSTDIR` behind).
4. `update-install.cjs` creates `%TEMP%\Werkschaft-<version>-updater-*` directories on every Windows update attempt and nothing ever deletes them.

## Decisions

- `(6373)=a` (confirmed 2026-12-21): Implement the full 3-layer infallible Windows NSIS overwrite and leftover cleanup design rather than an NSIS-only minimal variant:
  1. **Layer 1 — Post-kill settle + per-top-level-entry `.old-<tag>` rename-aside with bounded retry and extraction-failure rollback**: Keep `$INSTDIR` itself in place (preserving shortcuts and `InstallDirRegKey`), wait briefly after `CloseRunningApp` for AV handles to settle, move only explicit installer-owned current/legacy top-level install entries (executable, DLLs, `resources\`, `locales\`, `uninstall.exe`, etc.) into a unique sibling backup directory `.old-<tag>` inside `$INSTDIR` with bounded retry/backoff, and restore those moved entries from `.old-<tag>` before aborting if extraction, `resources\bundle-type` write, or `WriteUninstaller` fails.
  2. **Layer 2 — Three-tier deferred cleanup inside NSIS**: Attempt best-effort `RMDir /r` of the current `.old-<tag>` directory on install success, attempt opportunistic `/REBOOTOK` deletion registration (`Delete /REBOOTOK` / `RMDir /r /REBOOTOK`) for any still-locked remnants, and sweep stale `$INSTDIR\*.old-*` directories at the start of the next `Install` run and during `Uninstall` before `RMDir "$INSTDIR"`.
  3. **Layer 3 — App-startup best-effort leftover sweep**: On Windows NSIS installs, run a non-blocking fire-and-forget sweep at Electron startup to clean both stale `.old-*` entries under `dirname(process.execPath)` and stale `%TEMP%\Werkschaft-*-updater-*` directories.
- `(6374)=a` (confirmed 2026-12-21): Include this fix in the `v0.56.0-canary.3` Windows 11 bundle alongside sibling ticket `261221-bug-desktop-canary-update-feed-and-cutover-409-observability` as an independent parallel unit.
- Rejected: NSIS-only minimal scope omitting the app-startup `.old-*` and `%TEMP%` updater sweep (`(6373)=b`) — corporate Windows PCs often go days or weeks without rebooting, so `/REBOOTOK` alone lets `.old-*` and updater temp folders accumulate across updates.
- Rejected: Renaming the entire `$INSTDIR` directory atomically — on Windows NTFS any single open handle inside `$INSTDIR` fails the directory rename, and keeping `$INSTDIR` stable preserves desktop/Start Menu shortcuts and `InstallDirRegKey`.

- (6375) Technical (auto-confirmed from fact-populator gap): Use `.old-<pid>-<tick>-<counter>` with unsigned decimal Windows process ID / GetTickCount values and a decimal collision counter; all cleanup matchers accept only `^\.old-[0-9]+-[0-9]+-[0-9]+$` directories. Reserve each name with exclusive Win32 CreateDirectory via bundled System::Call and advance the counter on existing-name collisions. This wins over tick-only names because ticks wrap and installers may overlap; never merge into an existing backup.
- (6376) Announced (auto-confirmed from fact-populator gap): Both install-directory and temporary-directory startup cleanup require the same Windows executable and explicit `nsis` marker guard. Citation: confirmed (6373)=a Layer 3 limits startup cleanup to Windows NSIS installs; the broader any-Windows phase wording is corrected to that existing decision.
- (6377) Technical (auto-confirmed from fact-populator gap): Export async `runStartupSweep({ fs, tmpdir, execPath, platform, log })` from `startup-sweep.cjs`, using asynchronous filesystem APIs and returning `{ removed, skipped, failed }` counts. `tmpdir` is a path string; `log` accepts a string. Resolve even on filesystem/logging errors, count failures, and isolate invocation with a non-awaited promise rejection guard in `start()`. Injected asynchronous work wins over Electron imports or synchronous startup I/O because it is testable and cannot delay window creation; no public API is added.

- (6378)=a (confirmed 2026-12-21, lead digest): Temporary updater directories require positive inactivity evidence before deletion. Add ownership/liveness metadata for future updater directories in `update-install.cjs` and corresponding tests. Deliberately preserve unmarked legacy or uncertain directories rather than deleting by age alone; an unavailable or ambiguous liveness check must skip cleanup.
- Rejected: Age-only temporary-folder cleanup ((6378)=b), because age does not establish inactivity and active update safety takes precedence over reclaiming unmarked legacy residue.

- (6379) Technical (auto-confirmed from autonomous design issue): Serialize install and uninstall mutations per canonical install directory, and make every NSIS/startup sweep participate in the same transaction exclusion protocol. Name allocation alone is insufficient. A backup becomes disposable only after a durably recorded successful commit; preserve active, interrupted, failed-restore, and uncertain transactions. Recheck eligibility under exclusion immediately before mutation. Explicit transaction state wins over name-only cleanup because a valid backup name can still hold the only recoverable prior app.
- (6380) Technical (auto-confirmed from autonomous design issue): Stage and validate extraction before moving the installed payload; guard extraction so NSIS modal/fatal File errors cannot bypass restoration of a live installation. If extraction fails fatally, the prior installation is untouched and interrupted staging is retained as uncertain until safe recovery. For failures after replacement begins, restore the prior payload with bounded retries; preserve recoverable backup entries and report their path if restoration is incomplete. Staging plus explicit recovery wins over a following IfErrors-only check, which does not cover fatal extraction paths.
- (6381) Technical (auto-confirmed from autonomous design issue): Persist the detached installer child's process identity before installWindows resolves and ShellUpdater quits its parent. Verify child identity/liveness in later sweeps and preserve missing, reused, or ambiguous identities. Parent lifetime cannot serve as installer lifetime.
- (6382) Technical (auto-confirmed from autonomous completeness issue): Require an actual makensis compilation on the changed installer; use the Windows packaging invocation in `.github/workflows/werkschaft-tauri-build.yml`, step `Build and sign updater artifacts without launching the app` (desktop `node scripts/package.cjs --release`, with that step's declared inputs/environment), when local makensis is unavailable. A source/static packaging test alone is not compile evidence.

- (6373)=a clarification (reconfirmed 2026-12-21, lead digest): Rename-aside, replacement, rollback and cleanup are restricted to explicit current and legacy installer-owned entries: package-win.cjs generated current payload entries, explicit legacy daemon/resources/locales ownership, and uninstall.exe. Unknown user content remains completely untouched. Preserve RequestExecutionLevel user and unelevated per-user installation. /REBOOTOK registration is opportunistic best-effort only; explicitly accept locked uninstall residue when registration fails. Immediate post-install, next-install, uninstall and app-startup sweeps are the primary cleanup paths.
- Rejected: Broader installation-directory ownership and elevation or another mandatory reboot-cleanup mechanism ((6373) reopened option b), because unrelated user content must be preserved and the per-user installer must remain unelevated.

## Constraints

- **Owned payload only and unelevated cleanup**: Apply the reconfirmed (6373) ownership allowlist to every mutation, including partial-payload rollback. All backup/staging cleanup must satisfy (6379) transaction state checks. Never elevate merely to register reboot deletion; report retained locked residue accurately.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Daemon exclusion and no tree-kill**: Preserve the contract in `agents-plugin-tool/desktop/installer/bridge.nsi` (`CloseRunningApp`, `APP_PROCESS_FUNCTIONS`) and `agents-plugin-tool/desktop/test/bridge-nsh.test.cjs`: NSIS must never kill `ws-mcp` daemon processes and must never use `taskkill /T`. Running daemons execute from `userData\daemon-stages`, not `$INSTDIR\resources`.
- **NSIS filesystem boundary**: Preserve the never-touch-user-data/temp contract in `bridge.nsi` and `bridge-nsh.test.cjs`: NSIS code must never touch `$TEMP`, `$APPDATA`, `$PROFILE`, or `daemon-stages`, and every `Delete`/`RMDir` in `bridge.nsi` must stay scoped to `$INSTDIR` or shortcut paths. `%TEMP%\Werkschaft-*-updater-*` cleanup therefore belongs exclusively in the Electron startup sweep, never in NSIS.
- **Standard NSIS 3.10, no external plugins**: `.github/workflows/werkschaft-tauri-build.yml` installs plain NSIS 3.10 with no external plugins. Use only NSIS core instructions (`FindFirst`, `FindNext`, `FindClose`, `Rename`, `Delete /REBOOTOK`, `RMDir /r /REBOOTOK`, `Sleep`, `IfErrors`, `ClearErrors`) and already-bundled standard plugins/includes (`System::Call`, `nsExec`, `MUI2`, `FileFunc`, `LogicLib`); the current script already uses the bundled `nsExec` plugin and `System::Call` (`agents-plugin-tool/desktop/installer/bridge.nsi#L191-L239`, `#L253-L294`). NSIS file instructions accept wildcards; the current extraction is `File /r "${SOURCE_DIR}\*"` (`agents-plugin-tool/desktop/installer/bridge.nsi#L303-L314`), while runtime directory cleanup still needs `FindFirst`/`FindNext`/`FindClose`.
- **Passive/silent updater flow and relaunch continuity**: Preserve `/P /UPDATE /R /ARGS` argument parsing (`bridge.nsi` `.onInit` / `SplitArguments`, `update-install.cjs` `nsisParameters`, `bridge-nsh.test.cjs` head-flag pins), `SetAutoClose`, silent/passive suppression of interactive dialogs, exact abort error surfacing, and single-instance lock acquisition (`main.cjs`) on `/R` relaunch.
- **Startup sweep isolation and guards**: Keep the sweep in a dedicated pure injected module (for example `agents-plugin-tool/desktop/electron/startup-sweep.cjs`, with no direct `electron` import — inject `fs`, `tmpdir`, `execPath`, `log`, `platform`) invoked fire-and-forget via `optional()` inside `main.cjs` `start()` (never at module load, because `main-harness.cjs` vm-loads `main.cjs` through a strict module allowlist on every host platform (`agents-plugin-tool/desktop/test/main-harness.cjs#L129-L144`), and never inside `ShellUpdater.start()`, which early-returns when `updatePubkey` is empty). Guard install-dir `.old-*` sweeping strictly on `platform === 'win32'`, basename matching `werkschaft-desktop.exe` (`identity.WINDOWS_EXE`), and `<dirname(execPath)>\resources\bundle-type === 'nsis'` (avoiding spawning `reg.exe` during startup) so dev (`electron.exe`), portable, MSI, and arbitrary folders are never modified. Match only the exact `.old-<tag>` naming pattern emitted by `bridge.nsi` and strict `%TEMP%\Werkschaft-<version>-updater-*` directory names (supporting semver and prerelease/canary suffixes such as `0.56.0-canary.2`). Leave locked/in-use entries untouched and never throw out of the sweep.
- **Compatibility tier: T0**: Local Windows installer and Electron startup cleanup only; zero changes to MCP tools, `/mcp` hello, HTTP endpoints, shared stores, tracker events, or manifests. (6378) adds ephemeral per-updater ownership metadata only: old versions neither interpret nor manage it, new code preserves unmarked old folders, and app data/daemon stores are unaffected.
- **Out of scope**: Windows Authenticode signing (`261109-research-windows-code-signing-signpath`), WiX MSI installer (`werkschaft.wxs`), macOS/Linux updaters.
- **Manuals**: Follow `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/performance.md` (no blocking cold-start file I/O), and `ai-docs/manuals/testing.md` (no fixed sleeps/timeouts in tests).

## Prior Art

- macOS `.old-<tag>` backup, swap, restore-on-failure, and best-effort delete pattern in `agents-plugin-tool/desktop/electron/update-install.cjs` (`installMac`).
- Windows-safe rename-aside-then-rm GC keeping locked stages whole in `agents-plugin-tool/desktop/electron/lkg.cjs` (`collect`).
- Non-awaited asynchronous startup work in `agents-plugin-tool/desktop/electron/main.cjs` (`start`): `connect(...).then(...)` and `updater.start()` run without `await`, while `optional()` only loads modules with degraded failure (`agents-plugin-tool/desktop/electron/main.cjs#L44-L53`, `#L1016-L1024`).
- Standard NSIS `System::Call` usage already compiled in CI in `agents-plugin-tool/desktop/installer/bridge.nsi` (`SetLnkAppUserModelId`).

## Prior Decisions

- 3cae9134 (2026-12-01, commit): "Restore Tauri template parity rather than inventing install identities" — bearing: supports
- 9b674ac3 (2026-12-13, commit): "Rename-aside preserves running images" — bearing: supports
- 4824484f (2026-12-02, commit): "Bounded serial leaf 2a of 261201-feat-ws-cross-platform-packaging-and-launch-surface on leaf1 3e813fd8a (base a57c865d5), owning state location/update handoffs/Linux degradation only." — bearing: constrains
- 6be5c247 (2026-12-21, commit): "Removed the shared mutable _cutoverStopContext that routed ordinary Full Quit callers into cutover mode and duplicated the authenticated stop/wait logic." — bearing: constrains
- 4e602e21 (2026-12-21, commit): "Governing constraints: additive T0 Electron contract for 261221-feat-056-cutover-modal-and-holder-stop; production Electron files only" — bearing: supports
- debddc93 (2026-12-21, commit): "Governing assignment (ticket 261221-feat-056): Desktop test leaf only, strictly offline/isolated with injected mocks" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/desktop/electron/update-install.cjs and its tests, agents-plugin-tool/desktop/installer/bridge.nsi, agents-plugin-tool/desktop/electron/main.cjs, new agents-plugin-tool/desktop/electron/startup-sweep.cjs, and the cited tests |
| scope.surface | cross-module | Phase 1 spans the NSIS installer, Electron startup wiring, and Windows cleanup tests |
| scope.new_public_symbol | no | (6377) adds only an internal CommonJS export |
| scope.new_type_contract | yes | (6377) specifies internal options and result counts |
| scope.test_surface | new-files | Phase 1 adds agents-plugin-tool/desktop/test/startup-sweep.test.cjs and changes bridge-nsh.test.cjs, main.test.cjs, and main-harness.cjs |
| complexity.reuse_points | confirmed | installMac rename-aside, lkg collect rename-aside cleanup, main optional module loading, and existing CloseRunningApp |
| complexity.side_effect_risk | high | Installer and startup code move or delete files under the install directory and Windows temp directory |
| risk.correctness | high | Locked AV handles, partial extraction, rollback, and restart timing can corrupt an installation |
| risk.fit | moderate | The three layers cross NSIS and Electron, although they reuse existing rename-aside and startup wiring patterns |
| risk.test | high | Native Windows file locks, rollback paths, and packaged NSIS behavior require targeted host verification |
| risk.security_or_contract | moderate | Deletion scopes, daemon exclusion, and no-tree-kill invariants must remain intact without adding a public interface |

## Phases

### Phase 1: Harden bridge.nsi with 3-layer rename-aside overwrite and add Windows startup leftover sweep

1. **NSIS Install section (`agents-plugin-tool/desktop/installer/bridge.nsi`)**:
   - After `CloseRunningApp` confirms no `werkschaft-desktop.exe` processes remain, add a bounded post-kill AV handle-settle wait before filesystem mutation. Retire the existing destructive pre-extraction RMDir/Delete overwrite sequence; replace it with the backup/extract/restore transaction.
   - At the start of install, follow (6379) transaction exclusion and committed-disposable-state checks, preserving active/interrupted/failed-restore/uncertain transactions; best-effort sweep eligible stale `$INSTDIR\*.old-*` directories left by prior runs (using `FindFirst`/`FindNext`/`FindClose` + `RMDir /r` with `/REBOOTOK` fallback for still-locked items).
   - Follow (6375) to reserve a unique backup directory name `.old-<tag>` under `$INSTDIR` (PID, unsigned tick, and collision counter; exclusive directory reservation) and create `$INSTDIR\.old-<tag>`.
   - Before moving or renaming any existing installer-owned entry, follow (6380): stage and validate the new payload extraction, including the `resources\bundle-type` marker and uninstaller staging where applicable, with guarded passive/silent extraction. On fatal staging/extraction failure before replacement begins, leave the prior installation completely untouched and retain interrupted staging as uncertain until safe recovery; abort with an explicit error without invoking post-replacement partial-payload deletion.
   - Only after staging and validation succeed, enumerate the explicit installer-owned current/legacy top-level entries in `$INSTDIR` (generated current payload set, legacy daemon/resources/locales and uninstall.exe), preserving every unknown entry, and rename each owned entry into `$INSTDIR\.old-<tag>\<entry>` with bounded retry/backoff on transient sharing violations. Install the validated staged payload, finalize `resources\bundle-type` = `nsis` and the uninstaller as needed, and retry transiently locked writes within bounded limits.
   - On any failure after replacement/rename-aside begins (including a top-level move, payload installation, marker write, or uninstaller creation), remove only partial new installer-owned entries, leave unknown content untouched, and restore moved prior entries from `$INSTDIR\.old-<tag>` back into `$INSTDIR` with bounded retries. If restoration remains incomplete, preserve the recoverable backup and explicitly report its path before aborting. Respect silent/passive error handling in both failure modes.
   - After a successful transaction is durably marked committed/disposable under (6379) (end of `Install` section / `.onInstSuccess`), run best-effort `RMDir /r "$INSTDIR\.old-<tag>"`; if the backup directory still exists (e.g. AV holding a handle), attempt opportunistic best-effort reboot registration without elevation, and recursively mark remaining owned files/dirs inside `$INSTDIR\.old-<tag>` with `Delete /REBOOTOK` and `RMDir /r /REBOOTOK` as the reboot safety net.
2. **NSIS Uninstall section (`agents-plugin-tool/desktop/installer/bridge.nsi`)**:
   - Follow (6379) exclusion and eligible-state checks before `RMDir "$INSTDIR"`; enumerate `$INSTDIR\*.old-*` and remove them best-effort with `/REBOOTOK` fallback to reduce leftover residue. Preserve RequestExecutionLevel user; reboot registration failure is nonfatal and may leave locked residue after uninstall. Unknown user content must keep the directory intact.
3. **Electron Windows startup leftover sweep (`agents-plugin-tool/desktop/electron/startup-sweep.cjs`, `agents-plugin-tool/desktop/electron/main.cjs`)**:
   - Add a pure injected module (`startup-sweep.cjs`) that schedules/runs a non-blocking, error-isolated Windows-only sweep after startup:
     - When `platform === 'win32'`, `basename(execPath)` matches `werkschaft-desktop.exe` (case-insensitive on Windows), and `<dirname(execPath)>\resources\bundle-type` trims to `nsis`: under (6379) exclusion, enumerate `dirname(execPath)` and remove only committed/disposable matching `.old-<tag>` leftovers using Windows-safe best-effort removal (rename-aside/rm or per-entry rm that leaves in-use/locked entries intact without error).
     - Under the same Windows executable and explicit NSIS-marker guard as the install-directory sweep (strictly directory-only): enumerate `tmpdir` and best-effort remove stale `Werkschaft-<version>-updater-*` directories (matching both release and prerelease/canary versions, requiring positive inactivity evidence per (6378), preserving unmarked legacy/uncertain directories, and leaving any locked/active installer directory intact).
   - Update `update-install.cjs` `installWindows` to establish ownership/liveness metadata for future updater directories before a sweep could consider them eligible. Persist the detached child identity before resolving (6381). Define the complete handoff through detached installer launch and exit so the updater parent exiting is never mistaken for installer completion. Delete only when inactivity is positively established; skip missing, malformed, inaccessible, or ambiguous ownership/liveness information. Preserve unmarked legacy updater directories as confirmed in (6378)=a.
   - Wire `startup-sweep.cjs` via `optional()` in `main.cjs` `start()` alongside the non-awaited tail startup hooks (`createMainWindow` / `updater.start()`), logging any sweep counts/errors through the existing shell logger without blocking window creation or daemon connection.
4. **Tests & verification (`agents-plugin-tool/desktop/test/bridge-nsh.test.cjs`, new `startup-sweep.test.cjs`, `main.test.cjs` / `main-harness.cjs`)**:
   - Update `bridge-nsh.test.cjs` to preserve the `$TEMP`/`$APPDATA`/`$PROFILE`/`daemon-stages` ban, `/P /UPDATE /R` flag pins, and no-tree-kill checks while allowing `$INSTDIR`-scoped `.old-*` sweep commands and adding static assertions covering: post-kill settle, `.old-*` rename-aside with retry, extraction-failure rollback, `/REBOOTOK` fallback, next-install `.old-*` sweep, and uninstall `.old-*` sweep.
   - Add comprehensive unit tests for `startup-sweep.cjs` covering: non-`win32` no-op, dev (`electron.exe`)/portable/MSI/missing-marker guard no-op for install-dir sweep, matching vs non-matching `.old-*` names (unrelated files/folders untouched), matching vs non-matching `%TEMP%\Werkschaft-*-updater-*` directories (including `-canary.N` versions, ignoring regular files or unrelated dirs), locked-entry EBUSY/EPERM resilience, and error isolation. Add deterministic race/interruption tests for all three sweep paths, active backup preservation, interrupted extraction, partial/failed restoration, and commit-only disposal; add mixed-content install/rollback/uninstall tests proving unknown files and directories remain byte-for-byte untouched, explicit legacy-owned entries are retired safely, and unelevated reboot-registration failure leaves locked residue without escalation or false deletion-success reporting; verify passive/silent fatal extraction failures in a native installer harness. Add update-install tests for ownership metadata creation and detached-child handoff, plus sweep tests proving no deletion for active, PID-reused/ambiguous, inaccessible, malformed, or unmarked legacy ownership and deletion only for positively inactive ownership; parent exit alone is not inactivity.
   - Verify `main.cjs` wiring via `main-harness.cjs` / `main.test.cjs` so existing tests keep passing and startup-sweep invocation is exercised.
   - Run `npm test` in `agents-plugin-tool/desktop`, and compile `bridge.nsi` with `makensis`; if unavailable locally, require the actual Windows packaging compilation specified in (6382). Static packaging tests are supplementary only; record omitted native runtime checks distinctly.

### Result (dff5d70e22) - 2026-12-21

The first review candidate staged the entire Windows NSIS payload before moving owned entries. Packaging now generates the ownership list for both NSIS and Electron. Install, uninstall and startup cleanup share a per-installation lock. Rollback preserves recoverable backups, and cleanup requires a commit marker. The asynchronous startup sweep also checks the detached installer's recorded PID and preserves unmarked or uncertain updater directories.

The only review repair, `52051d520e`, corrected the lock file's `CreateFileW` flags to `FILE_FLAG_OPEN_REPARSE_POINT | FILE_ATTRIBUTE_NORMAL` (`0x00200080`) and updated the matching test. All four fresh read-only `:large` R2 receipts were clean for `33f9afe4709e310650b08580457539fc2623a4db..52051d520ea087938d96984dcb392c764f6c375e`. No Critical, Important or Minor findings remain.

| Review | Reviewer reply ID | Receipt time (UTC) |
| --- | --- | --- |
| Correctness | `slipuselesslyclenchesteemed` | 2026-12-21T02:25:34Z |
| Fit | `repugnantriflinguninvitedproximity` | 2026-12-21T02:25:33Z |
| Test | `oughtsubletperishdetract` | 2026-12-21T02:25:36Z |
| Performance | `semifinaldayroomsavormanhood` | 2026-12-21T02:25:26Z |

#### macOS verification

In `agents-plugin-tool/desktop`, `npm test` with Chromium enabled exited 0. Of 916 tests, 911 passed including Chromium, 5 Windows tests skipped and 0 failed. There were 0 warnings. `TestJSTestwaitRatchet`, `node --check` on all 13 changed `.cjs` files and `git diff --check` passed.

#### Native Windows 11 verification (6382)

The lead supplied the ThinkPad Win11 results verified via `id:claviclebobbedgaugingflashbulb`. Host `ki608@192.168.33.6` used `C:\Users\ki608\ws-pre-ci-devenv` at detached HEAD `52051d520ea087938d96984dcb392c764f6c375e`, with Electron `45.3.2` present and `WERKSCHAFT_MAKENSIS=C:\Users\ki608\tools\nsis\nsis-3.10\makensis.exe`. No code changes were needed on Windows.

In `agents-plugin-tool/desktop`, `npm test` exited 0 with 916 tests, 897 passed, 0 failed, 0 cancelled and 19 skipped (26.5s, re-check 27.0s). All five Windows tests skipped on macOS ran and passed.

| Native test | Reported time / re-check |
| --- | --- |
| `native Windows UV_FS_O_EXLOCK interoperates with CreateFile share zero` | 1246.7ms / 1266.0ms |
| `native Windows CreateFile share zero excludes Node EXLOCK until close` | 686.2ms / 680.2ms |
| `native Windows: winner publishes while Electron waits, then loser enters Go without publisher ownership` | 16.6ms / 19.8ms |
| `native Windows helper waits for running exe, retains data, rolls back failed swap and relaunches` | 6405.6ms |
| `native rollback preserves live data during a transient target lock and restores the old install` | 3637.8ms / 3671.7ms |

`node test/bridge-native.cjs` with MakeNSIS v3.10 exited 0 and reported `bridge-native: 15 passed, 0 failed`. The scenarios were `fresh-install`, `mixed-legacy-upgrade`, `obstacle-passive`, `obstacle-silent`, `engine-abort-passive`, `engine-abort-silent`, `rollback-partial-move`, `failed-restore-retention`, `lock-nonempty`, `lock-held`, `lock-held-uninstall`, `committed-sweep-next-install`, `committed-sweep-uninstall`, `committed-locked-next-install` and `committed-locked-uninstall`.

The lead accepted the native NSIS compilation for (6382). `node scripts/package.cjs --bundles nsis` used staged Go `ws-mcp` `0.56.0` at `52051d520ea0`, `WERKSCHAFT_EVALUATION=1` and MakeNSIS v3.10. It exited 0 with zero warnings and compiled `Werkschaft-win32-x64-setup.exe` (147,427,489 bytes, `MZ`, 30.0% compressed from 489,832,773 bytes, Install 4491 / Uninstall 1184 instructions). This exercised the same `buildWin` and `buildNsis` path used for release packaging. The signed `--release` workflow was outside this run.

ThinkPad cleanup confirmed `tmp_exists=False`, `target_exists=False` and a clean repository.
