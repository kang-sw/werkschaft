# Werkschaft desktop release packaging

The desktop release builds use the macOS arm64 and Windows x64 binaries and
metadata from the `ws-mcp-assets` workflow artifact. Each platform assembles a
wsflow package and validates its version, architecture, manifests, inventory,
and daemon hash without executing the daemon. The validated daemon version
sets the app and updater version. Use the checkout's numeric plugin version
or that version with `-canary.N`.

The shell is Electron. `scripts/package.cjs` builds it from the pinned
`electron` devDependency's prebuilt runtime, without electron-builder or any
other packaging dependency (see [Packaging decisions](#packaging-decisions)).

## Update contract

Installed 0.51.x–0.54.x shells (Tauri) update into the Electron shell through the
same feed, so these names are permanent. Never rename them:

| Target in `werkschaft-tauri-update.json` | Asset with matching `.sig` | Bundle type |
| --- | --- | --- |
| `darwin-aarch64` | `Werkschaft-darwin-arm64.app.tar.gz` | `app` |
| `windows-x86_64-nsis` | `Werkschaft-win32-x64-setup.exe` | `nsis` |
| `windows-x86_64-msi` | `Werkschaft-win32-x64.msi` | `msi` |

- Signatures are Minisign prehashed signatures whose trusted comment binds
  `version:<full version>`, made with `TAURI_SIGNING_PRIVATE_KEY` (the base64
  Tauri key file, or its text, or a path to it) and
  `TAURI_SIGNING_PRIVATE_KEY_PASSWORD`. `scripts/minisign.cjs` signs without
  the Tauri CLI. Existing keys keep working, with or without a password.
- Each platform's output directory is named `tauri-<platform>-<arch>`. It
  holds exactly the assets, their `.sig` files, and `platform.json`, which
  `scripts/release.cjs` combines into the feed.
- The bundle type is the text file `Werkschaft.app/Contents/Resources/bundle-type`
  on macOS and `<install dir>\resources\bundle-type` on Windows.
  `electron/update-install.cjs` `detectBundleType()` reads it to choose the
  updater asset.
- Windows keeps the executable name `werkschaft-desktop.exe`, the Tauri
  install directories, the NSIS uninstall registry key, and the MSI upgrade
  code, so an update replaces the 0.54.x install in place.

Before a Tauri-to-Electron update, tell users: **unsent drafts and
browser-local UI state do not transfer**. Send or save drafts first. Runtime,
daemon, session and ticket data are retained, and Tauri's WebView2/WKWebView
profiles remain untouched for rollback. Electron uses `userData/electron`
for its Chromium session data. The same separation must permit launching over
pre-existing Tauri profiles and older 0.50.x Electron userData/cache directories.

## Actions dry runs

Configure repository variable `WERKSCHAFT_EVAL_UPDATER_PUBLIC_KEY` and secret
`WERKSCHAFT_EVAL_UPDATER_PRIVATE_KEY` with the dedicated evaluation key pair.
Set secret `WERKSCHAFT_EVAL_UPDATER_KEY_PASSWORD` if that key has a password.
These values are the base64-encoded Tauri key contents. Applications built
with `tauri_dry_run` use the evaluation public key and fetch test releases
through `http://127.0.0.1:43137`. Feed JSON and the release API's asset URLs
still use their production GitHub addresses.

From the repository root, dispatch both channels on a remote branch with the
candidate workflow and code. Use `gh run list` to identify the two run IDs.

```sh
ref='<candidate-branch>'
core=$(jq -r '.plugin_version' agents-plugin-wsflow/runtime.json)
canary="$core-canary.1"
gh workflow run ws-mcp-release.yml --repo kang-sw/werkschaft --ref "$ref" -f tauri_dry_run=true -f version="$core"
gh workflow run ws-mcp-release.yml --repo kang-sw/werkschaft --ref "$ref" -f tauri_dry_run=true -f version="$canary"
gh run list --repo kang-sw/werkschaft --workflow ws-mcp-release.yml --branch "$ref" --event workflow_dispatch --limit 10
```

Watch and download each successful run. Load the evaluation public key into
the shell for verification.

```sh
stable_run='<stable-run-id>'
canary_run='<canary-run-id>'
export WERKSCHAFT_UPDATER_PUBLIC_KEY="$(gh variable get WERKSCHAFT_EVAL_UPDATER_PUBLIC_KEY --repo kang-sw/werkschaft --json value --jq .value)"
gh run watch "$stable_run" --repo kang-sw/werkschaft --exit-status
gh run watch "$canary_run" --repo kang-sw/werkschaft --exit-status
gh run download "$stable_run" --repo kang-sw/werkschaft -n werkschaft-tauri-assets -D tauri-stable
gh run download "$canary_run" --repo kang-sw/werkschaft -n werkschaft-tauri-assets -D tauri-canary
node agents-plugin-tool/desktop/scripts/release.cjs --verify --input tauri-stable --version "$core"
node agents-plugin-tool/desktop/scripts/release.cjs --verify --input tauri-canary --version "$canary"
```

Both runs retain `ws-mcp-assets` and the combined `werkschaft-tauri-assets`.
Both channels contain the three packages above, their `.sig` files, and
`werkschaft-tauri-update.json`. `tauri_dry_run=true` vetoes native and
desktop publication, including a dispatch on a tag. Supply an explicit
numeric checkout version or that version with `-canary.N`. The workflow
rejects the default development version.

## Local signed packages

Use Node 24 or later and Python 3. `npm ci` in the desktop directory installs
the pinned `electron` package, which has no install script: run
`node node_modules/electron/install.js` once to download its runtime into
`node_modules/electron/dist`. Without network access, pass an extracted
Electron release of the pinned version with `--electron-dist <dir>` or
`WERKSCHAFT_ELECTRON_DIST`; its `version` file must match.

- macOS arm64 needs the Xcode Command Line Tools (`codesign`, `ditto`,
  `sips`, `iconutil`, and the system `tar`).
- Windows x64 needs NSIS 3 (`makensis`) and WiX Toolset 3 (`candle`,
  `light`). Packaging finds `makensis` through `WERKSCHAFT_MAKENSIS`, then
  `%ProgramFiles(x86)%\NSIS`, then `PATH`. It finds WiX through
  `WERKSCHAFT_WIX_BIN`, then `%WIX%bin` (set by the WiX installer), then
  `PATH`.

From the repository root, assemble the daemon using the binary and adjacent
`.metadata.json` from `ws-mcp-assets`. Supply fresh output directories. Load
`WERKSCHAFT_UPDATER_PUBLIC_KEY`, `TAURI_SIGNING_PRIVATE_KEY`, and, when needed,
`TAURI_SIGNING_PRIVATE_KEY_PASSWORD` through the shell environment. Use the
evaluation pair and `WERKSCHAFT_EVALUATION=1` for loopback test builds. Use
the production pair with `WERKSCHAFT_EVALUATION` unset for production builds.
Packaging refuses a signing key that does not match the public key, and it
checks this before building.

On macOS arm64, put `ws-mcp-darwin-arm64` and its metadata under
`$PWD/ws-mcp-assets` and run the following.

```sh
output=$(mktemp -d)
node agents-plugin-tool/desktop/scripts/assemble-daemon-input.cjs \
  --binary "$PWD/ws-mcp-assets/ws-mcp-darwin-arm64" --out "$output/daemon" --platform darwin --package wsflow
cd agents-plugin-tool/desktop
npm ci --no-audit --no-fund
node node_modules/electron/install.js
WERKSCHAFT_DAEMON_INPUT="$output/daemon" WERKSCHAFT_RELEASE_OUTPUT="$output/tauri-darwin-arm64" \
  node scripts/package.cjs --release [--electron-dist <dir>] [--speech-addon <werkschaft-speech.node>]
```

Ad-hoc signing (`codesign --force --deep --sign -`) with `entitlements.plist`
is the default. Set `WERKSCHAFT_MAC_SIGN_IDENTITY` to sign with a Developer
ID instead. That signature uses the hardened runtime and adds
`com.apple.security.cs.allow-jit`, which V8 needs.

On Windows x64, put `ws-mcp-windows-amd64.exe` and its metadata under
`$PWD\ws-mcp-assets` and run the following from PowerShell.

```powershell
$output = Join-Path $env:TEMP ('werkschaft-release-' + [guid]::NewGuid())
New-Item -ItemType Directory $output | Out-Null
node agents-plugin-tool/desktop/scripts/assemble-daemon-input.cjs --binary "$PWD\ws-mcp-assets\ws-mcp-windows-amd64.exe" --out "$output\daemon" --platform win32 --package wsflow
Set-Location agents-plugin-tool/desktop
npm ci --no-audit --no-fund
node node_modules/electron/install.js
$env:WERKSCHAFT_DAEMON_INPUT = "$output\daemon"
$env:WERKSCHAFT_RELEASE_OUTPUT = "$output\tauri-win32-x64"
node scripts/package.cjs --release
```

Put the two platform output directories under one `tauri-platforms` directory.
With the corresponding public key in `WERKSCHAFT_UPDATER_PUBLIC_KEY`, run
from the repository root.

```sh
version=$(jq -r '.version' tauri-platforms/tauri-darwin-arm64/platform.json)
node agents-plugin-tool/desktop/scripts/release.cjs --input tauri-platforms --output tauri-release --version "$version"
node agents-plugin-tool/desktop/scripts/release.cjs --verify --input tauri-release --version "$version"
```

For canary use the full `X.Y.Z-canary.N` version in both commands. Each feed
entry gives the signed asset's canonical URL, `.sig` contents, lowercase
SHA-256, and byte count. Verification checks those values and the Minisign
signature over the payload and its trusted version comment.

## What packaging verifies

On macOS, packaging checks the assembled app, signs it, and packs the updater
archive with the system `tar`, leaving out xattrs, AppleDouble files and ACLs.
`scripts/verify-mac-archive.cjs` then checks the archive without extracting
it:

- its only top-level entry is `Werkschaft.app/`;
- the archived `Info.plist` names the executable `Werkschaft`, the identifier
  `dev.werkschaft.desktop`, the release version, and both voice usage
  strings, and does not set `LSFileQuarantineEnabled`;
- `Contents/MacOS/Werkschaft` is an executable file;
- `bundle-type` is `app`;
- the app's `package.json` carries the version, the updater public key, and
  the evaluation flag;
- the daemon resources are present;
- the archive is at most 256 MiB, the updater's download limit.

Run it alone with `node scripts/verify-mac-archive.cjs <archive> --version <v>`.
Packaging then extracts the archive with the updater's own extractor, runs
the updater's bundle check, compares every daemon file byte for byte, and
verifies the code signature.

On Windows, packaging checks that `werkschaft-desktop.exe` is an x64 PE
image, that the app's version is right, and that every daemon file matches.
It also checks the installers' file signatures (`MZ` for the NSIS installer,
an OLE compound file for the MSI) and the size limit. On both platforms the
signatures are then checked against the public key, and `platform.json` is
written.

## Packaging decisions

**Assembled by hand, not with electron-builder.** The packaging follows
Electron's documented "rebranding with prebuilt binaries" recipe and adds no
dependency, so `npm ci` stays one pinned package and the tests run offline.
This control matters here because the output must match an existing
contract exactly: the executable names, the archive layout, the installer
behaviour over a Tauri install, and the Tauri signature format.

- macOS: `Electron.app` is copied with `ditto`. The main executable and the
  helper apps are renamed (`Werkschaft Helper (GPU).app`, and so on), and
  their plists are rewritten with identifiers under `dev.werkschaft.desktop`.
  `desktop/Info.plist` is merged in. `default_app.asar` and Electron's icon
  are removed, and `Werkschaft.icns` is generated from `icons/icon.png`.
- The app is a plain directory at `<resources>/app` (no asar). It holds
  `electron/`, `ui/`, `icons/`, the scripts `electron/` requires, and a
  generated `package.json` with `version`, `werkschaft.updatePubkey` (from
  `WERKSCHAFT_UPDATER_PUBLIC_KEY`) and `werkschaft.evaluation`.
  `electron/main.cjs` reads these at startup. A local build without
  `--release` leaves `updatePubkey` empty, which turns updates off.
- The daemon is at `<resources>/daemon`. The optional speech addon
  (`--speech-addon`) is at `<resources>/native/werkschaft-speech.node`.
- Windows: `electron.exe` becomes `werkschaft-desktop.exe`. One assembled
  tree feeds both installers. The bundle-type marker is not part of that
  tree: the NSIS installer writes `nsis` when it installs, and the MSI
  carries a separate `msi` file.
- The Windows executable keeps Electron's icon and version resources,
  because changing them would need rcedit or resedit, and neither is
  available offline. The shortcuts and the uninstall entry use
  `icons/icon.ico`.

**NSIS bridge** (`installer/bridge.nsi`). It honours the updater's
invocation: `/P` (passive), `/S` (silent), `/UPDATE`, `/R` (relaunch after a
passive or silent install), and `/ARGS <args>` (the relaunched command
line). Flags are read only from the part before `/ARGS`. In order, it:

- waits about 10 s for `werkschaft-desktop.exe` to exit, then closes it by
  image name, never with a process-tree kill, so the daemon keeps running;
- installs to `$LOCALAPPDATA\Werkschaft`, or the directory recorded under
  `HKCU\Software\werkschaft\Werkschaft`;
- deletes a leftover `$INSTDIR\daemon` and replaces `resources\` and
  `locales\` whole;
- writes `resources\bundle-type`;
- overwrites the `HKCU` uninstall key
  `...\Uninstall\Werkschaft`;
- creates Start Menu and Desktop shortcuts with the AppUserModelID
  `dev.werkschaft.desktop`. An update does not re-add a Desktop shortcut
  the user removed.

The uninstaller removes only the shipped top-level entries (a list generated
from the packaged tree) plus the shortcuts and its registry keys. It never
removes the user data directory `%LOCALAPPDATA%\dev.werkschaft.desktop`.

**MSI** (`installer/werkschaft.wxs` plus a generated file fragment). It is
per-machine under `Program Files\Werkschaft`, like Tauri's. It uses
`MajorUpgrade` with `AllowDowngrades="yes"`, and its `ProductVersion` is
the numeric core. A canary and its stable share that core, and the
downgrade rule still replaces the product. The main executable's File Id is
`Path`. `AUTOLAUNCHAPP=True LAUNCHAPPARGS="..."` starts the app after the
install. The app inside the MSI, the updater signature, and the feed carry
the full version.
[Tauri's WiX template](https://github.com/tauri-apps/tauri/blob/tauri-cli-v2.12.4/crates/tauri-bundler/src/bundle/windows/msi/main.wxs), [WiX 3 MajorUpgrade reference](https://docs.firegiant.com/wix3/xsd/wix/majorupgrade/)

### Values to pin from the published v0.54.0 artifacts

These values reproduce tauri-bundler's defaults, but nobody has checked
them against the real 0.54.0 installers yet. Before the first Electron
release, confirm each one, change only its single constant if it differs,
and record the check here.

| Value | Where | Current value | How to check 0.54.0 |
| --- | --- | --- | --- |
| NSIS install directory | `bridge.nsi` `TAURI_INSTDIR` | `$LOCALAPPDATA\Werkschaft` | Install the 0.54.0 setup and read `InstallLocation` under `HKCU\...\Uninstall\Werkschaft` |
| NSIS publisher and install-dir key | `bridge.nsi` `MANUFACTURER` | `werkschaft` (`HKCU\Software\werkschaft\Werkschaft`) | Same install; inspect `HKCU\Software` |
| Uninstall entry values | `bridge.nsi` install section | `DisplayName`, `DisplayIcon`, `Publisher`, `UninstallString`, … | Compare with the 0.54.0 key |
| MSI upgrade code | `werkschaft.wxs` `TAURI_MSI_UPGRADE_CODE` | `A3D17C99-345E-536B-B6D0-3AAAAA1FB95E` (UUIDv5 of DNS + `Werkschaft.exe.app.x64`) | Orca or `msiinfo`: the Property table's `UpgradeCode` |
| MSI install directory and shortcuts | `werkschaft.wxs` | `ProgramFiles64Folder\Werkschaft` | Install the 0.54.0 MSI |

## Publication gate

Configure the production updater key pair through the repository's Actions
settings:

| Kind | Name |
| --- | --- |
| Variable | `WERKSCHAFT_UPDATER_PUBLIC_KEY` |
| Secret | `TAURI_SIGNING_PRIVATE_KEY` |
| Optional secret | `TAURI_SIGNING_PRIVATE_KEY_PASSWORD` |

Stable `vX.Y.Z` tags publish native and desktop assets together after the
combined payload is verified. Exact `vX.Y.Z-canary.N` tags add the signed
desktop assets and feed to the native prerelease (`--latest=false`). Other
tags retain native-only behavior. Check the complete workflow and confirm
`releases/latest` resolves to a stable release. Follow the
[release procedure](../../../ai-docs/ship/ws.md) for CI, approval, and tagging.

Updater signatures authenticate update payloads. Apple Developer ID signing
and notarization and Windows Authenticode signing remain deferred.
Gatekeeper or SmartScreen may prompt during native acceptance.

## Native acceptance

Use isolated daemon caches and disposable Windows accounts or VM snapshots.
Download the combined stable and canary dry-run artifacts. Use a canary
with the next patch core for stable-to-canary opt-in and a lower-version
stable return. Prepare that core on a separate evaluation ref with
`agents-plugin-tool/scripts/bump-ws-version.sh <next-patch-core>`, and
dispatch its `tauri_dry_run` with `version=<next-patch-core>-canary.1`.
A same-core canary also exercises the MSI equal-core version replacement.

1. Install the stable NSIS and MSI payloads separately on clean machines.
   Record the OS version. Confirm the first run opens the dashboard, the
   Start Menu shortcut groups with the running window (AppUserModelID), and
   the uninstaller leaves `%LOCALAPPDATA%\dev.werkschaft.desktop`.
2. Run the [evaluation feed](README.md#shell-updates). Confirm a scheduled
   stable check and the ordinary Settings check ignore canaries. Opt in,
   stage and restart into the canary. Confirm the running version and
   **Back to stable**. Pick stable, stage, restart, and confirm stable
   retains the same or newer running daemon. Check a draft saved through the
   restart within Electron.
3. Repeat with missing checksum, bad signature, changed bytes, and an
   interrupted transfer. Confirm refusal and retry against the valid feed.
   Stage an update, select the other channel, quit before downloading, and
   confirm reopen offers no superseded restart. Force an install or swap
   failure and verify retry or reinstall with the retained profile.
4. Bridge from each prior shipped Tauri line (0.51.x–0.54.x): on disposable
   machines, exercise the NSIS, MSI and macOS app handoffs through the
   evaluation feed with an evaluation-signed legacy build.
   - Confirm the Electron shell lands in the same directory, and that only
     one uninstall entry and one set of shortcuts remain.
   - On NSIS, confirm `$INSTDIR\daemon` is gone, `resources\bundle-type`
     reads `nsis`, and a daemon that was running survives the update.
   - On macOS, confirm `Werkschaft.app` is replaced in place and its
     `bundle-type` reads `app`.
   - Confirm runtime, daemon, session and ticket data remain intact and
     Tauri's WebView2/WKWebView profile is unchanged on disk. Confirm unsent
     Tauri drafts and browser-local UI state are absent in Electron, and that
     the release warning was visible before updating.
   - Launch over pre-existing 0.50.x Electron userData/cache directories and
     Tauri profiles; verify startup reaches the dashboard without wedging.
   - Record the values in the pin table above.
   - Record Gatekeeper and SmartScreen prompts on the authorized native
     test hosts.
