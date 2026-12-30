# Werkschaft desktop shell

Werkschaft uses the Electron shell for 0.55+: `electron/main.cjs` owns the
main process, `electron/preload.cjs` exposes the sandboxed bridge and frozen
`window.__wsDesktopCaps`, and focused modules provide daemon lifecycle,
updates, browser cards and native capabilities. Build, test and release
entry points use Electron; the Rust native speech addon supplies voice support.

When upgrading from Tauri, **unsent drafts and browser-local UI state do not
transfer**. Send or save drafts before updating. Runtime, daemon, session and
ticket data are retained. Tauri's WebView2/WKWebView browser profiles remain
untouched for rollback; Electron stores Chromium session data in the separate
`electron` directory under `userData`.

Werkschaft opens the dashboard at its verified `http://127.0.0.1:<port>/`
origin. It discovers the endpoint under `WS_CACHE_HOME` or the default ws
cache root and starts the bundled daemon when needed. A newer SemVer version
replaces an older daemon, including across minors. **Connection → Replace
daemon (same core)** also allows an equal-core swap. **Connection → Retry**
(`Cmd+R` on macOS, `Ctrl+R` on Windows) repeats discovery and connection.
Update and restart plugins on the previous minor after a cross-minor swap.

Desktop startup and hosted sessions on macOS and Windows require no Python
installation (optional Python extensions, standalone CLI plugins, and
contributor scripts remain separate). Windows prefers an independent daemon
process and retries inside the containing Windows job if the OS reports access
denied for breakaway. A job-lifetime daemon ends when its containing job is
torn down.

Werkschaft has two lifetimes: the app, and the background (the daemon and
every session it runs). The window's close button hides the app to the tray
without asking about drafts. In the tray menu, **Close Werkschaft** (also the
app menu's or the system's quit) exits the app and keeps the background
running. **Quit Werkschaft and Stop the Background…** stops every session and
exec job, then the daemon. It asks first when any are running, with their
count.
Both exits ask first when a draft may not be saved. A full quit that cannot
stop everything says what remains and keeps the app open. So does one against
an older daemon without the full stop, which stops nothing. When another
client starts a new background right after, the app reports it. Left-clicking
the tray icon shows the window on Windows and opens the menu on macOS.

The main window notifies through the OS, also while hidden in the tray, for
blocking execution approval waits and explicit agent `call_user` alerts
(both normal and alarm urgency). Routine turn-end and board-question updates
use rail indicators without OS notifications or fallback toasts. Other windows
stay silent. Approval notifications use a browser notification or dashboard
toast when native delivery fails. Agent alerts retain their dedicated alert
delivery and click navigation.

For development, set `WERKSCHAFT_DAEMON_ROOT` to an absolute path to a prepared
candidate directory before launching Electron. It has the same layout as the
bundled input and needs the current daemon starter. A development candidate
may differ from its runtime contract by patch version. The override belongs
to the Electron launch environment.

## Build and run

Use Node 24 or later. `npm ci` installs the pinned `electron` package; it has
no install script, so download its binary once with
`node node_modules/electron/install.js` (`npm start` would also fetch it on
first run; packaging does not). `npm start` runs the shell from the checkout.
`npm test` runs every desktop test offline, with no Electron binary.
`node scripts/smoke-electron.cjs [--daemon-root DIR | --app Werkschaft.app]`
launches the real app under a temporary HOME and `WS_CACHE_HOME` and checks
that it reaches the recovery page (no daemon package) or the dashboard.

For a packaged build, first build a daemon for the target platform
with the current generated inventory embedded and matching version metadata.
Its version core must equal `plugin_version` in
`agents-plugin-wsflow/runtime.json` (read it from the checkout for each build).
For example, from the repository root on macOS arm64:

```sh
cd agents-plugin-tool
version="$(python3 -c 'import json; print(json.load(open("../agents-plugin-wsflow/runtime.json"))["plugin_version"] + "-dev")')"
node frontend/build.mjs --install
python3 scripts/generate-package-assets.py
go build -trimpath -ldflags "-s -w -X main.version=$version" -o /tmp/ws-mcp-darwin-arm64 ./cmd/ws-mcp
python3 scripts/write-runtime-metadata.py /tmp/ws-mcp-darwin-arm64 --version "$version"
node desktop/scripts/assemble-daemon-input.cjs --binary /tmp/ws-mcp-darwin-arm64 --out /tmp/werkschaft-daemon-input --platform darwin
cd desktop
npm ci --no-audit --no-fund
node node_modules/electron/install.js
WERKSCHAFT_DAEMON_INPUT=/tmp/werkschaft-daemon-input npm run build:package
```

Use the checkout's current plugin version in both build and metadata, with
the same suffix. The assembler requires a fresh output path. The packaging
entry point validates the full package, binary architecture and embedded
inventory. It then assembles the app from the Electron runtime and verifies
it in `target/electron-darwin-arm64/`:

- `Werkschaft.app` (ad-hoc signed);
- the updater archive `Werkschaft-darwin-arm64.app.tar.gz`, checked by
  `scripts/verify-mac-archive.cjs`.

Remove that directory before rebuilding. Options:

- `--electron-dist <dir>` (or `WERKSCHAFT_ELECTRON_DIST`): an extracted
  Electron release of the pinned version, instead of
  `node_modules/electron/dist`;
- `--speech-addon <file>`: bundles the native speech addon as
  `resources/native/werkschaft-speech.node`.

A local build has no updater key, so it never offers updates.

On Windows x64, from `agents-plugin-tool` in PowerShell:

```powershell
$version = (Get-Content ../agents-plugin-wsflow/runtime.json -Raw | ConvertFrom-Json).plugin_version + "-dev"
node frontend/build.mjs --install
python scripts/generate-package-assets.py
go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$env:TEMP\ws-mcp-windows-amd64.exe" ./cmd/ws-mcp
python scripts/write-runtime-metadata.py "$env:TEMP\ws-mcp-windows-amd64.exe" --version "$version"
node desktop/scripts/assemble-daemon-input.cjs --binary "$env:TEMP\ws-mcp-windows-amd64.exe" --out "$env:TEMP\werkschaft-daemon-input" --platform win32
cd desktop
npm ci --no-audit --no-fund
node node_modules/electron/install.js
$env:WERKSCHAFT_DAEMON_INPUT = "$env:TEMP\werkschaft-daemon-input"
npm run build:package -- --bundles nsis,msi
```

The Windows app is `target/electron-win32-x64/win-unpacked/`, with
`werkschaft-desktop.exe` and `resources\app` and `resources\daemon`. Run it
from there for smoke tests. Add `--bundles nsis` and/or `--bundles msi` to
also build the installers, which need NSIS 3 and WiX Toolset 3. See
[Release packaging](RELEASE.md) for signed installers, the update contract,
and workflow artifacts.

`python scripts/dev.py rerun daemon` from the repository root rebuilds and
replaces only the Go daemon. Use `npm run build:package` in this directory
for the Electron shell.

The packaging checks are `node --test scripts/test-package.cjs` plus
`test/package-*.test.cjs` and `test/bridge-nsh.test.cjs`.

`scripts/build-slot.py --allocated` runs `npm test` and `npm run build:package`
within one 25-minute budget on a POSIX host, retaining process-group cleanup.
Prepare the Electron runtime and `WERKSCHAFT_DAEMON_INPUT` first. Its mocked
process-group regressions run without building the app:

```sh
python3 -m unittest discover -s scripts -p test_build_slot.py -v
```

## Shell boundary

- The endpoint bearer stays native. The app health-checks the recorded daemon,
  requests a machine-authenticated browser cookie, and loads the dashboard
  login gate when cookie setup fails. **Copy Browser Login Link to Clipboard**
  mints a path-scoped link and writes it directly to the system clipboard.
- The app allows its connection page only as a top-level bundled
  document. The preload bridge validates
  the sender and pins dashboard requests to the verified daemon origin. Approved dashboard
  frames stay on the pinned origin or use blank/srcdoc documents. External
  HTTP(S) links open in the system browser from top-level links and popups.
  Other schemes are blocked. External popup requests open in the system browser.
- Downloads are accepted only from the pinned dashboard origin and saved to the
  user's Downloads folder under the server's file name, cleaned to one path
  component and numbered `name (1).ext` rather than overwriting; a native
  notification reports the end. Electron's session download handler owns
  the save destination and completion notification.
- The renderer uses the dashboard's existing draft storage. The native close
  asks the pinned top-level renderer whether it recovered the draft and shows
  the native **Stay / Close** prompt if recovery fails or the renderer is too
  old to answer. Native status and recovery diagnostics contain fixed messages.
- The View menu provides zoom and release DevTools
  (`Cmd+Option+I` on macOS, `Ctrl+Shift+I` on Windows, or `F12`).
  Starting a second instance restores the original window.
- On Windows the main window uses a bundled title strip for its menus,
  window title and window controls. Its close button hides the app to the
  tray. The strip and dashboard receive their scoped preload bridges; the
  main process owns window actions and validates their sender.

## Shell updates

Signed installations provide the App update controls in Settings. Ordinary
checks look for stable releases. **Update to canary** looks for a newer
canary when clicked. **Back to stable** appears on canary builds and asks
before downloading the current stable build, including a downgrade.
The installed build supplies the channel and version.

The shell checks the artifact size, SHA-256, and version-bound signature
before offering a restart. Restart waits for the dashboard to save its draft.
Use the existing Connection menu for explicit daemon replacement. The
shared daemon lifecycle resumes on shell relaunch under the usual version
ordering.

If download or verification fails, check again from Settings and retry.
If installation fails, reopen Werkschaft and retry the staged update or
reinstall from the release page. Installed Tauri 0.51.x–0.54.x builds use the
retained `werkschaft-tauri-update.json` feed to upgrade to Electron through
the same app/NSIS/MSI handoff. Tauri browser profiles stay untouched, and
browser-local state starts separately in Electron as described above.

Windows portable builds run the updater from the installed copy, so portable
installations on `v0.57.1` or earlier need a one-time manual ZIP replacement
to move to the repaired updater. Later portable updates move only shipped files
listed in `resources/portable-owned.json` into and out of a sibling
`.Werkschaft.update-<nonce>\` folder, leaving `portable-data/` and any other
unlisted user files untouched (including inside `resources\` and `locales\`).
Before stopping the background service, preflight checks reject drive roots,
unwritable or overly long paths, mixed folders containing `uninstall.exe`
(keeping portable classification and daemon-only checks), missing or invalid
ownership manifests, data roots overlapping shipped files, and incoming-name
collisions with unlisted files. An attached PowerShell bootstrap launches the
hidden swap helper and completes a two-way ready/commit handshake before exit;
if the helper cannot start, times out, or another process holds an owned file,
Werkschaft stays open and shows the failure or blocker name/PID with a manual
download link. Persistent attempt/health records and `helper.log` live under
`userData/portable-updates/<nonce>/`; failed or interrupted updates are
reported on relaunch until resolved. The backup folder
`.Werkschaft.update-<nonce>\previous\` (and any unproven, malformed, or foreign
update folder) is retained until the new version confirms a healthy start
(pinned daemon connection and loaded dashboard simultaneously) and the helper
exits. If an interrupted update cannot start, close Werkschaft and run
`recover.cmd` inside the kept `.Werkschaft.update-<nonce>\` folder (exact
paths and steps are written at the top of `helper.log` before the first move);
recovery replays `journal.jsonl` in reverse without overwriting unrecognized
files and can be rerun safely. Downloads keep the 15-second idle watchdog
(reset on each received chunk) and 15-second metadata timeout; Windows portable
ZIP downloads use an 1800-second total payload ceiling, while all other shell
formats keep the 300-second ceiling.

On a disposable smoke host, point the signed evaluation builds at the
downloaded dry-run artifacts with:

```sh
python3 agents-plugin-tool/desktop/scripts/evaluation-feed.py --stable tauri-stable --canary tauri-canary
```

Use `--fault missing-sha`, `--fault bad-signature`, `--fault bad-bytes`,
or `--fault interrupted` for refusal and retry tests. For stable to canary
and lower-stable return in one run, use a canary from an evaluation branch
with the next patch core in the same minor.

Electron dashboard DevTools are enabled in packaged production and evaluation
builds alike. F12 and Ctrl+Shift+I (Cmd+Option+I on macOS) use the application
menu accelerator, including with the Windows hidden titlebar. There is no
second DevTools `before-input-event` handler. The focused secondary window is
inspected when present; main-window child-view or iframe focus targets the main
dashboard. The internal title strip and untrusted browser-card views retain
`devTools: false`; they are utility surfaces rather than dashboard inspectors.
Evaluation metadata still controls updater and release behavior.
