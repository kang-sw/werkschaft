---
title: "Windows NSIS 3단계 무실패 덮어쓰기(rename-aside) 및 잔여 파일 기동 스위프 구현"
related:
  261221-bug-desktop-canary-update-feed-and-cutover-409-observability: sibling fix in v0.56.0-canary.3 Windows 11 bundle (independent; no file conflict)
  261109-research-windows-code-signing-signpath: separate Authenticode signing track (unsigned binaries invite V3 handle locks)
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
  1. **Layer 1 — Post-kill settle + per-top-level-entry `.old-<tag>` rename-aside with bounded retry and extraction-failure rollback**: Keep `$INSTDIR` itself in place (preserving shortcuts and `InstallDirRegKey`), wait briefly after `CloseRunningApp` for AV handles to settle, move existing top-level install entries (executable, DLLs, `resources\`, `locales\`, `uninstall.exe`, etc.) into a unique sibling backup directory `.old-<tag>` inside `$INSTDIR` with bounded retry/backoff, and restore those moved entries from `.old-<tag>` before aborting if extraction, `resources\bundle-type` write, or `WriteUninstaller` fails.
  2. **Layer 2 — Three-tier deferred cleanup inside NSIS**: Attempt best-effort `RMDir /r` of the current `.old-<tag>` directory on install success, register `/REBOOTOK` deletion (`Delete /REBOOTOK` / `RMDir /r /REBOOTOK`) for any still-locked remnants, and sweep stale `$INSTDIR\*.old-*` directories at the start of the next `Install` run and during `Uninstall` before `RMDir "$INSTDIR"`.
  3. **Layer 3 — App-startup best-effort leftover sweep**: On Windows NSIS installs, run a non-blocking fire-and-forget sweep at Electron startup to clean both stale `.old-*` entries under `dirname(process.execPath)` and stale `%TEMP%\Werkschaft-*-updater-*` directories.
- `(6374)=a` (confirmed 2026-12-21): Include this fix in the `v0.56.0-canary.3` Windows 11 bundle alongside sibling ticket `261221-bug-desktop-canary-update-feed-and-cutover-409-observability` as an independent parallel unit.
- Rejected: NSIS-only minimal scope omitting the app-startup `.old-*` and `%TEMP%` updater sweep (`(6373)=b`) — corporate Windows PCs often go days or weeks without rebooting, so `/REBOOTOK` alone lets `.old-*` and updater temp folders accumulate across updates.
- Rejected: Renaming the entire `$INSTDIR` directory atomically — on Windows NTFS any single open handle inside `$INSTDIR` fails the directory rename, and keeping `$INSTDIR` stable preserves desktop/Start Menu shortcuts and `InstallDirRegKey`.

## Constraints

- **Daemon exclusion and no tree-kill**: Preserve the contract in `agents-plugin-tool/desktop/installer/bridge.nsi` (`CloseRunningApp`, `APP_PROCESS_FUNCTIONS`) and `agents-plugin-tool/desktop/test/bridge-nsh.test.cjs`: NSIS must never kill `ws-mcp` daemon processes and must never use `taskkill /T`. Running daemons execute from `userData\daemon-stages`, not `$INSTDIR\resources`.
- **NSIS filesystem boundary**: Preserve the never-touch-user-data/temp contract in `bridge.nsi` and `bridge-nsh.test.cjs`: NSIS code must never touch `$TEMP`, `$APPDATA`, `$PROFILE`, or `daemon-stages`, and every `Delete`/`RMDir` in `bridge.nsi` must stay scoped to `$INSTDIR` or shortcut paths. `%TEMP%\Werkschaft-*-updater-*` cleanup therefore belongs exclusively in the Electron startup sweep, never in NSIS.
- **Standard NSIS 3.10 plugin-free toolchain**: `.github/workflows/werkschaft-tauri-build.yml` installs plain NSIS 3.10 with no external plugins. Use only NSIS core instructions (`FindFirst`, `FindNext`, `FindClose`, `Rename`, `Delete /REBOOTOK`, `RMDir /r /REBOOTOK`, `Sleep`, `IfErrors`, `ClearErrors`) and already-bundled standard plugins/includes (`System::Call`, `nsExec`, `MUI2`, `FileFunc`, `LogicLib`). Note that NSIS file instructions do not accept wildcards; enumerate with `FindFirst`/`FindNext`/`FindClose`.
- **Passive/silent updater flow and relaunch continuity**: Preserve `/P /UPDATE /R /ARGS` argument parsing (`bridge.nsi` `.onInit` / `SplitArguments`, `update-install.cjs` `nsisParameters`, `bridge-nsh.test.cjs` head-flag pins), `SetAutoClose`, silent/passive suppression of interactive dialogs, exact abort error surfacing, and single-instance lock acquisition (`main.cjs`) on `/R` relaunch.
- **Startup sweep isolation and guards**: Keep the sweep in a dedicated pure injected module (for example `agents-plugin-tool/desktop/electron/startup-sweep.cjs`, with no direct `electron` import — inject `fs`, `tmpdir`, `execPath`, `log`, `platform`) invoked fire-and-forget via `optional()` inside `main.cjs` `start()` (never at module load, because `main-harness.cjs` vm-loads `main.cjs` on Windows, and never inside `ShellUpdater.start()`, which early-returns when `updatePubkey` is empty). Guard install-dir `.old-*` sweeping strictly on `platform === 'win32'`, basename matching `werkschaft-desktop.exe` (`identity.WINDOWS_EXE`), and `<dirname(execPath)>\resources\bundle-type === 'nsis'` (avoiding spawning `reg.exe` during startup) so dev (`electron.exe`), portable, MSI, and arbitrary folders are never modified. Match only the exact `.old-<tag>` naming pattern emitted by `bridge.nsi` and strict `%TEMP%\Werkschaft-<version>-updater-*` directory names (supporting semver and prerelease/canary suffixes such as `0.56.0-canary.2`). Leave locked/in-use entries untouched and never throw out of the sweep.
- **Compatibility tier: T0**: Local Windows installer and Electron startup cleanup only; zero changes to MCP tools, `/mcp` hello, HTTP endpoints, shared stores, tracker events, or manifests.
- **Out of scope**: Windows Authenticode signing (`261109-research-windows-code-signing-signpath`), WiX MSI installer (`werkschaft.wxs`), macOS/Linux updaters.
- **Manuals**: Follow `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/performance.md` (no blocking cold-start file I/O), and `ai-docs/manuals/testing.md` (no fixed sleeps/timeouts in tests).

## Prior Art

- macOS `.old-<tag>` backup, swap, restore-on-failure, and best-effort delete pattern in `agents-plugin-tool/desktop/electron/update-install.cjs` (`installMac`).
- Windows-safe rename-aside-then-rm GC keeping locked stages whole in `agents-plugin-tool/desktop/electron/lkg.cjs` (`collect`).
- Non-blocking fire-and-forget startup scheduling via `optional()` in `agents-plugin-tool/desktop/electron/main.cjs` (`start`).
- Standard NSIS `System::Call` usage already compiled in CI in `agents-plugin-tool/desktop/installer/bridge.nsi` (`SetLnkAppUserModelId`).

## Phases

### Phase 1: Harden bridge.nsi with 3-layer rename-aside overwrite and add Windows startup leftover sweep

1. **NSIS Install section (`agents-plugin-tool/desktop/installer/bridge.nsi`)**:
   - After `CloseRunningApp` confirms no `werkschaft-desktop.exe` processes remain, add a bounded post-kill AV handle-settle wait before filesystem mutation.
   - At the start of install, best-effort sweep any stale `$INSTDIR\*.old-*` directories left by prior runs (using `FindFirst`/`FindNext`/`FindClose` + `RMDir /r` with `/REBOOTOK` fallback for still-locked items).
   - Construct a unique backup directory name `.old-<tag>` under `$INSTDIR` (e.g. using `System::Call 'kernel32::GetTickCount()'` / deterministic unique tag matching a clear regex shared with the startup sweep) and create `$INSTDIR\.old-<tag>`.
   - Enumerate existing top-level entries in `$INSTDIR` (skipping `.`, `..`, and `.old-*` backup directories) and rename each entry into `$INSTDIR\.old-<tag>\<entry>` with bounded retry/backoff on transient sharing violations. If a top-level move still cannot complete after retries, restore already-moved entries from `$INSTDIR\.old-<tag>` back to `$INSTDIR` and abort cleanly with an explicit error message (respecting silent/passive mode).
   - Extract the new payload (`File /r`), write `resources\bundle-type` = `nsis`, and run `WriteUninstaller` (retrying transiently locked writes if needed). On any error during extraction, marker write, or uninstaller creation, remove partial new entries and restore the prior entries from `$INSTDIR\.old-<tag>` back into `$INSTDIR` before aborting.
   - After install succeeds (end of `Install` section / `.onInstSuccess`), run best-effort `RMDir /r "$INSTDIR\.old-<tag>"`; if the backup directory still exists (e.g. AV holding a handle), recursively mark remaining files/dirs inside `$INSTDIR\.old-<tag>` with `Delete /REBOOTOK` and `RMDir /r /REBOOTOK` as the reboot safety net.
2. **NSIS Uninstall section (`agents-plugin-tool/desktop/installer/bridge.nsi`)**:
   - Before `RMDir "$INSTDIR"`, enumerate `$INSTDIR\*.old-*` and remove them best-effort with `/REBOOTOK` fallback so uninstall does not leave `$INSTDIR` stranded when runtime `.old-*` leftovers exist.
3. **Electron Windows startup leftover sweep (`agents-plugin-tool/desktop/electron/startup-sweep.cjs`, `agents-plugin-tool/desktop/electron/main.cjs`)**:
   - Add a pure injected module (`startup-sweep.cjs`) that schedules/runs a non-blocking, error-isolated Windows-only sweep after startup:
     - When `platform === 'win32'`, `basename(execPath)` matches `werkschaft-desktop.exe` (case-insensitive on Windows), and `<dirname(execPath)>\resources\bundle-type` trims to `nsis`: enumerate `dirname(execPath)` and remove matching `.old-<tag>` leftovers using Windows-safe best-effort removal (rename-aside/rm or per-entry rm that leaves in-use/locked entries intact without error).
     - On `platform === 'win32'` (for packaged/NSIS or Windows desktop runs, strictly directory-only): enumerate `tmpdir` and best-effort remove stale `Werkschaft-<version>-updater-*` directories (matching both release and prerelease/canary versions, leaving any locked/active installer directory intact).
   - Wire `startup-sweep.cjs` via `optional()` in `main.cjs` `start()` alongside the non-awaited tail startup hooks (`createMainWindow` / `updater.start()`), logging any sweep counts/errors through the existing shell logger without blocking window creation or daemon connection.
4. **Tests & verification (`agents-plugin-tool/desktop/test/bridge-nsh.test.cjs`, new `startup-sweep.test.cjs`, `main.test.cjs` / `main-harness.cjs`)**:
   - Update `bridge-nsh.test.cjs` to preserve the `$TEMP`/`$APPDATA`/`$PROFILE`/`daemon-stages` ban, `/P /UPDATE /R` flag pins, and no-tree-kill checks while allowing `$INSTDIR`-scoped `.old-*` sweep commands and adding static assertions covering: post-kill settle, `.old-*` rename-aside with retry, extraction-failure rollback, `/REBOOTOK` fallback, next-install `.old-*` sweep, and uninstall `.old-*` sweep.
   - Add comprehensive unit tests for `startup-sweep.cjs` covering: non-`win32` no-op, dev (`electron.exe`)/portable/MSI/missing-marker guard no-op for install-dir sweep, matching vs non-matching `.old-*` names (unrelated files/folders untouched), matching vs non-matching `%TEMP%\Werkschaft-*-updater-*` directories (including `-canary.N` versions, ignoring regular files or unrelated dirs), locked-entry EBUSY/EPERM resilience, and error isolation.
   - Verify `main.cjs` wiring via `main-harness.cjs` / `main.test.cjs` so existing tests keep passing and startup-sweep invocation is exercised.
   - Run `npm test` in `agents-plugin-tool/desktop`, and compile `bridge.nsi` with `makensis` when available on the host (or verify via packaging test).
