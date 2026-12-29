# Werkschaft desktop release packaging

The desktop release builds use the macOS arm64, Windows x64 and Linux x64 binaries and
metadata from the `ws-mcp-assets` workflow artifact. Each platform assembles a
wsflow package and validates its version, architecture, manifests, inventory,
and daemon hash without executing the daemon. The validated daemon version
sets the app and updater version. Use the checkout's numeric plugin version
or that version with `-canary.N`.

The shell is Electron. `scripts/package.cjs` builds it from the pinned
`electron` devDependency's prebuilt runtime. The pinned build-only `resedit`
dependency supplies Windows VERSIONINFO; native tools create installers, DMG
and AppImage (see [Packaging decisions](#packaging-decisions)).

## Update contract

Installed 0.51.x–0.54.x shells (Tauri) update into the Electron shell through the
same feed. Preserve the legacy keys and publish each additional format under
its own key:

| Target in `werkschaft-tauri-update.json` | Asset with matching `.sig` | Bundle type |
| --- | --- | --- |
| `darwin-aarch64` | `Werkschaft-darwin-arm64.app.tar.gz` | `app` |
| `windows-x86_64-nsis` | `Werkschaft-win32-x64-setup.exe` | `nsis` |
| `windows-x86_64-msi` | `Werkschaft-win32-x64.msi` | `msi` |
| `windows-x86_64-portable` | `Werkschaft-win32-x64-portable.zip` | `portable` |
| `linux-x86_64-appimage` | `Werkschaft-linux-x64.AppImage` | `appimage` |

The first-install macOS download is `Werkschaft-darwin-arm64.dmg`, signed with
its own `.sig`. Existing macOS updaters continue using the app archive above.
The combined `werkschaft-tauri-assets` directory contains exactly six payloads,
six signatures, `werkschaft-tauri-update.json`, and `Werkschaft-SHA256SUMS`
(14 files). The checksum file covers all payloads, signatures and the feed,
including the DMG. Verify downloads with `shasum -a 256 -c Werkschaft-SHA256SUMS`
or `sha256sum -c Werkschaft-SHA256SUMS` from that directory.

The feed retains release `version` and the legacy platform URL, signature,
SHA-256 and size fields. Its additive `shellRevision` matches
`werkschaft.shellRevision` embedded in the app: all native legs must agree.
Every release rebuilds the shell with a fresh bundled daemon. Installed shells
whose revision matches the eligible feed fetch only the signed independent
runtime; differing revisions select the format-specific shell updater.

- Signatures are Minisign prehashed signatures whose trusted comment binds
  `version:<full version>`, made with `TAURI_SIGNING_PRIVATE_KEY` (the base64
  Tauri key file, or its text, or a path to it) and
  `TAURI_SIGNING_PRIVATE_KEY_PASSWORD`. `scripts/minisign.cjs` signs without
  the Tauri CLI. Existing keys keep working, with or without a password.
- Each platform's output directory is named `tauri-<platform>-<arch>`. It
  holds exactly the assets, their `.sig` files, and `platform.json`, which
  `scripts/release.cjs` combines into the feed.
- The bundle type is the text file `Werkschaft.app/Contents/Resources/bundle-type`
  on macOS, `<install dir>\resources\bundle-type` on Windows, and
  `<AppDir>/resources/bundle-type` inside the Linux image.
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
Both channels contain the 14-file desktop inventory above and
`ws-mcp-runtime-assets`: three independent runtime archives, the signed
`ws-mcp-runtime.json`/`.sig`, and `ws-mcp-runtime-SHA256SUMS`. Runtime archives
are `ws-mcp-runtime-darwin-arm64.tar.gz`,
`ws-mcp-runtime-windows-amd64.zip`, and `ws-mcp-runtime-linux-amd64.tar.gz`. `tauri_dry_run=true` vetoes native and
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
  `sips`, `iconutil`, `hdiutil`, and the system `tar`).
- Windows x64 needs NSIS 3 (`makensis`) and WiX Toolset 3 (`candle`,
  `light`). Packaging finds `makensis` through `WERKSCHAFT_MAKENSIS`, then
  `%ProgramFiles(x86)%\NSIS`, then `PATH`. It finds WiX through
  `WERKSCHAFT_WIX_BIN`, then `%WIX%bin` (set by the WiX installer), then
  `PATH`.

- Linux x64 needs `appimagetool` and a type-2 x86_64 AppImage runtime.
  Set `WERKSCHAFT_APPIMAGETOOL` and `WERKSCHAFT_APPIMAGE_RUNTIME` to their
  absolute paths. The workflow pins appimagetool 1.9.1 and runtime 20251108,
  verifying their SHA-256 before use; mirror those inputs for offline builds.
  `--runtime-file` keeps the embedded runtime explicit
  ([appimagetool usage](https://github.com/AppImage/appimagetool/tree/1.9.1)).
  CI uses xvfb and extract-and-run mode, which also works without FUSE.

From the repository root, assemble the daemon using the binary and adjacent
`.metadata.json` from `ws-mcp-assets`. Supply fresh output directories. Load
`WERKSCHAFT_UPDATER_PUBLIC_KEY`, `TAURI_SIGNING_PRIVATE_KEY`, and, when needed,
`TAURI_SIGNING_PRIVATE_KEY_PASSWORD` through the shell environment. Use the
evaluation pair and `WERKSCHAFT_EVALUATION=1` for loopback test builds. Use
the production pair with `WERKSCHAFT_EVALUATION` unset for production builds.
Packaging refuses a signing key that does not match the public key. Standard
`--release` builds check both keys before building; enabled staged Windows
SignPath builds (`--release --signpath-stage prepare|package|finish`) validate
`WERKSCHAFT_UPDATER_PUBLIC_KEY` on every stage, refuse private updater key
variables during `prepare` and `package`, and check `TAURI_SIGNING_PRIVATE_KEY`
(and its match against the public key) only at `finish`.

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

On Linux x64, assemble the same way with `--platform linux` and
`ws-mcp-linux-amd64`, then set `WERKSCHAFT_DAEMON_INPUT` and
`WERKSCHAFT_RELEASE_OUTPUT` to fresh absolute directories and run
`node scripts/package.cjs --release`. Linux speech is unavailable and its
capability is omitted; an unavailable tray leaves the window reachable.

The native release build stamps `ws-mcp.exe` before recording its metadata
hash (when SignPath is enabled on a stable tag, Authenticode signing runs
between `VERSIONINFO` stamping and `write-runtime-metadata.py` /
`SHA256SUMS`). When supplying a locally built Windows input, install desktop
build dependencies, run `node desktop/scripts/windows-version-info.cjs <exe>
<version> daemon` from `agents-plugin-tool/`, then run
`python scripts/write-runtime-metadata.py <exe> --version <version>
--source-commit <commit>` with the build's ldflag values. Package assembly
copies the validated executable unchanged without re-signing it. The Electron
desktop executable and optional `werkschaft-speech.node` (`VFT_DLL`) stamps
occur during Windows app assembly. Inspect any of those PEs on any host with
`node desktop/scripts/verify-windows-version.cjs <exe> <version> daemon|desktop|speech`.

Put the three platform output directories under one `tauri-platforms` directory.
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

The DMG is a compressed UDZO volume with `Werkschaft.app` and an Applications
link. Packaging mounts it read-only, checks its layout, signed app and daemon,
then detaches. CI launches the app from that mounted path.

On Windows, packaging checks that `werkschaft-desktop.exe` is an x64
PE32+ image, that `werkschaft-desktop.exe`, `resources/daemon/ws-mcp.exe`, and
(when present) `resources/native/werkschaft-speech.node` (`VFT_DLL`) carry
release VERSIONINFO, that the app's version is right, and that every daemon
file matches the original assembled input byte for byte.
It also checks the installers' file signatures (`MZ` for the NSIS installer,
an OLE compound file for the MSI) and the size limit. Portable ZIP has one
`Werkschaft/` tree, a `portable` marker, a generated
`resources/portable-owned.json` manifest (listing every shipped file
recursively, itself and `resources/bundle-type` included, with no
`uninstall.exe`), and no `portable-data/`; it uses ordinary deflate ZIP and
round-trips through the updater's non-ZIP64 reader and staged ownership check.
Its source is a separate copy, so NSIS/MSI still receive a markerless shared
tree.

Linux staging checks little-endian ELF64 EM_X86_64 binaries, executable modes
and `bundle-type=appimage`. The builder validates the type-2 image header and
extracts its actual squashfs payload for package verification. The updater
replaces the absolute `APPIMAGE` file, using a generated detached helper.

On all three platforms, updater signatures are checked against the public key
before `platform.json` is written. CI launches each published container with
its bundled daemon in isolated state, checks signatures/checksums, and inspects
Windows `FileVersionInfo` resources (`werkschaft-desktop.exe`,
`resources/daemon/ws-mcp.exe`, and `resources/native/werkschaft-speech.node`)
through the native Windows API. When SignPath signing is enabled on a stable
release, CI also verifies Windows Authenticode signatures with
`Get-AuthenticodeSignature` on both runtime binaries (in `windows-smoke` and
again before desktop daemon assembly) and on every returned inner and outer
artifact (copying `.node` to a temporary `.dll` so Windows SIP dispatch can
inspect it).

## Packaging decisions

The packagers assemble the pinned Electron runtime directly to preserve the
executable names, archive layouts, Tauri installer identities and Minisign
format. The build-only `resedit` dependency edits VERSIONINFO in memory while
retaining icons, manifests and other PE resources.

- macOS: `Electron.app` is copied with `ditto`. The main executable and the
  helper apps are renamed (`Werkschaft Helper (GPU).app`, and so on), and
  their plists are rewritten with identifiers under `dev.werkschaft.desktop`.
  `desktop/Info.plist` is merged in. `default_app.asar` and Electron's icon
  are removed, and `Werkschaft.icns` is generated from `icons/icon.png`.
- The app is a plain directory at `<resources>/app` (no asar). It holds
  `electron/`, `ui/`, `icons/`, the scripts `electron/` requires, and a
  generated `package.json` with `version`, `werkschaft.updatePubkey` (from
  `WERKSCHAFT_UPDATER_PUBLIC_KEY`), `werkschaft.evaluation`, and
  `werkschaft.shellRevision`.
  `electron/main.cjs` reads these at startup. A local build without
  `--release` leaves `updatePubkey` empty, which turns updates off.
- The daemon is at `<resources>/daemon`. The optional speech addon
  (`--speech-addon`) is at `<resources>/native/werkschaft-speech.node`.
- Windows: `electron.exe` becomes `werkschaft-desktop.exe`. One assembled
  tree feeds both installers. The bundle-type marker is not part of that
  tree: the NSIS installer writes `nsis` when it installs, and the MSI
  carries a separate `msi` file. When `--speech-addon` is supplied,
  `resources/native/werkschaft-speech.node` is stamped with release
  VERSIONINFO as `VFT_DLL` during Windows app assembly.
- Windows PE text versions include the full release suffix; fixed versions use
  the numeric core with a zero fourth component. Resource editing removes the
  upstream certificate because rebranding changes the signed bytes; relabeling
  does not transfer ownership of upstream Electron code. Release updater
  Minisign signatures authenticate payloads separately from Windows
  Authenticode signing.
- `bridge.nsi` stamps `CompanyName` as `Werkschaft` and sets `InternalName`
  (`Werkschaft-setup`) and `OriginalFilename` (`Werkschaft-win32-x64-setup.exe`),
  while keeping `MANUFACTURER = werkschaft` for `HKCU\Software\werkschaft\Werkschaft`
  and the uninstall registry `Publisher` unchanged so upgrade identity stays
  pinned. Unsigned and local NSIS builds keep `WriteUninstaller`; enabled
  staged SignPath builds require NSIS 3.08+ and use a two-pass compile
  (`/DWS_EXPORT_UNINSTALLER` with `!uninstfinalize` during `prepare`, then
  `/DWS_SIGNED_UNINSTALLER` embedding the signed `uninstall.exe` via `File`
  during `package`).
- Portable defaults use the shared LOCALAPPDATA identity and USERPROFILE cache.
  An existing adjacent `portable-data/` opts into self-contained state; an
  explicit `WS_CACHE_HOME` keeps precedence. Shell swaps retain those locations
  and any unlisted user files in the folder (even inside `resources\` or
  `locales\`). Because the installed copy runs the updater, portable installs
  on `v0.57.1` or earlier require one manual ZIP replacement. Updates swap
  only files listed in `resources/portable-owned.json` via a sibling
  `.Werkschaft.update-<nonce>\` work directory and per-entry `journal.jsonl`,
  preflighting drive roots, writability, Windows PowerShell 5.1 path-length
  limits, mixed `uninstall.exe` folders (retaining portable classification and
  daemon-only checks), manifest validity, data overlap, and incoming collisions
  before daemon drain. Unmarked legacy MSI fallback in `detectBundleType()`
  requires `HKCU\Software\werkschaft\Werkschaft` `InstallDir` to match the
  running executable directory. An attached bootstrap starts `swap.ps1` with a
  two-way ready/commit handshake before exit, aborting with blocker name/PID if
  a non-updater process holds an owned file. Records and `helper.log` persist
  under `userData/portable-updates/<nonce>/`; `previous\` stays until healthy
  boot (pinned daemon connection and ready dashboard) and helper exit confirm
  removal, and unproven/malformed/foreign work folders are kept. Before the
  first move, `helper.log` records recovery steps and the `recover.cmd` path so
  interrupted swaps remain recoverable by rerunning `recover.cmd` without a
  bootable app. Windows portable payload downloads use an 1800-second total
  ceiling alongside the existing 15-second idle watchdog and 15-second JSON
  timeout; all other shell formats keep the 300-second total ceiling.
- Linux uses `$XDG_DATA_HOME/dev.werkschaft.desktop`, falling back to
  `~/.local/share/dev.werkschaft.desktop`. AppImage swaps retain state outside
  the image and restore the previous image on failed handoff.
- Linux `AppRun` probes sandbox availability before launching Chromium: it
  forwards `"$@"` unchanged when `ELECTRON_RUN_AS_NODE` is set or `--no-sandbox`
  was already passed, uses Chromium's SUID sandbox if `chrome-sandbox` is
  root-owned SUID, and otherwise probes unprivileged user namespaces via
  `unshare -Ur true` (with `/proc/sys/kernel/unprivileged_userns_clone` and
  `/proc/sys/kernel/apparmor_restrict_unprivileged_userns` fallback when
  `unshare` is absent). It passes `--disable-setuid-sandbox` when userns is
  permitted and falls back to `--no-sandbox` when restricted (such as Ubuntu
  23.10+/24.04 AppArmor userns confinement or container/seccomp environments).
  CI AppImage smoke runs without `--no-sandbox` to exercise this path.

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
`releases/latest` resolves to a stable release. Follow the [release procedure](../../ai-docs/ship/ws.md) for CI, approval, and
tagging.

Updater Minisign signatures authenticate update payloads separately from
platform code signing. Apple Developer ID signing and notarization remains
deferred, so Gatekeeper may prompt on macOS. Windows Authenticode signing
through SignPath Foundation is wired behind an explicit stable-publish CI opt-in
(currently pre-approval and disabled; see below); canary, PR, dry-run, and
local builds stay unsigned, and SmartScreen or Windows 11 Smart App Control
(SAC) may prompt or block until approved signed releases establish reputation.

### Windows Authenticode signing (SignPath)

Pre-approval: SignPath signing is not yet applied, and current official
Windows downloads are unsigned.
Free code signing provided by SignPath.io, certificate by SignPath Foundation.
See [SECURITY.md](../../SECURITY.md#code-signing-policy) for public policy,
planned roles (`@kang-sw`), and exclusions.

#### Configuration and opt-in gate

Stable-publish production signing is controlled through Actions repository
variables and one repository secret in `.github/workflows/ws-mcp-release.yml`:

| Kind | Name | Contract |
| --- | --- | --- |
| Variable | `SIGNPATH_ENABLED` | Unset, `false`, or `true`. Only `true` enables signing, and only on a stable publish route (`vX.Y.Z` tag push or `workflow_dispatch` with stable `tag`, `tauri_dry_run` false, not canary, not PR, matching `v<plugin_version>` in `agents-plugin-wsflow/runtime.json`). |
| Secret | `SIGNPATH_API_TOKEN` | SignPath API token; passed only to `signpath/github-action-submit-signing-request@v3` when enabled. |
| Variable | `SIGNPATH_ORGANIZATION_ID` | SignPath organization UUID (`xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx`). |
| Variable | `SIGNPATH_PROJECT_SLUG` | SignPath project slug (`^[A-Za-z0-9][A-Za-z0-9._-]*$`). |
| Variable | `SIGNPATH_SIGNING_POLICY_SLUG` | SignPath signing policy slug (`^[A-Za-z0-9][A-Za-z0-9._-]*$`). |
| Variable | `SIGNPATH_ARTIFACT_CONFIGURATION_RUNTIME` | Artifact configuration slug for the runtime ZIP round. |
| Variable | `SIGNPATH_ARTIFACT_CONFIGURATION_INNER` | Artifact configuration slug for the desktop inner ZIP round. |
| Variable | `SIGNPATH_ARTIFACT_CONFIGURATION_OUTER` | Artifact configuration slug for the desktop outer ZIP round. |
| Optional variable | `SIGNPATH_WAIT_SECONDS` | Integer `1`–`600` (default `300`), passed as `wait-for-completion-timeout-in-seconds` per signing request. |

Gate and failure boundaries:

- **Parked valid configuration is allowed when off:** on the stable route, all
  seven credentials/variables (`SIGNPATH_API_TOKEN` plus the six required
  variables) must be either all unset (`0/7`) or all set and valid (`7/7`).
  With `SIGNPATH_ENABLED` unset or `false`, a complete valid configuration stays
  parked and emits a `::notice::` preserving the unsigned release path.
- **Partial or invalid configuration fails closed:** supplying 1–6 of the seven
  items, an invalid UUID or slug, a `SIGNPATH_ENABLED` value other than
  unset/`false`/`true`, a `SIGNPATH_WAIT_SECONDS` outside `1..600`, or
  `SIGNPATH_ENABLED=true` without all seven items fails the job before building.
- **No unsigned fallback once enabled:** rejected approval, timeout, action/API
  error, missing/extra/empty/unchanged returned file (checked by
  `agents-plugin-tool/scripts/signpath-artifacts.cjs` and byte-change guards),
  or a non-`Valid` `Get-AuthenticodeSignature` check fails the job closed.
- **Stable-publish-only forwarding:** `werkschaft-tauri-build.yml` defaults
  `signpath_enabled: false` and never infers enablement from repository
  variables; `ws-mcp-release.yml` forwards SignPath inputs and
  `signpath_api_token` only when `build` resolved `signpath_mode == 'enabled'`.
  `ws-canary.yml`, `-canary.` tags, PRs, and `tauri_dry_run=true` runs always
  keep signing disabled and pass no SignPath credentials, preserving
  `ws-canary.yml`'s exact 35-asset publish guard.

#### Provenance, permissions, and three ZIP-root XML artifact configurations

- **Provenance and permissions:** all signing predecessor jobs run on
  GitHub-hosted runners (`ubuntu-latest`, `windows-latest`), never self-hosted,
  and upload unsigned inputs via native `actions/upload-artifact@v7`
  (`github-artifact-id`). Workflows request `actions: read` and
  `contents: read` on signing/package jobs (`ws-mcp-release.yml` holds
  `contents: write` and `actions: read`). Install the SignPath GitHub App on
  the repository with the permissions required by SignPath's
  [GitHub Trusted Build System documentation](https://docs.signpath.io/trusted-build-systems/github)
  so SignPath can verify workflow provenance and fetch the uploaded GitHub
  Actions ZIP artifacts.
- **Three separate flat ZIP-root XML configurations** (each uploaded ZIP root
  contains only these exact files, enforced by
  `agents-plugin-tool/scripts/signpath-artifacts.cjs`):
  1. **Runtime (`SIGNPATH_ARTIFACT_CONFIGURATION_RUNTIME`,
     `signpath-runtime-<run_id>-<run_attempt>`):**
     `ws-mcp-windows-amd64.exe`, `ws-mcp-windows-arm64.exe`.
     Built by `agents-plugin-tool/scripts/build-release-assets.sh <tag> --prepare-signing`,
     signed in `ws-mcp-release.yml` `build`, then finalized by
     `agents-plugin-tool/scripts/build-release-assets.sh <tag> --finish-signing <dir>`
     which writes `.metadata.json` (`binary_sha256`) and `SHA256SUMS` over the
     signed bytes.
     `resources/daemon/ws-mcp.exe` inside desktop packages consumes the already
     signed `ws-mcp-windows-amd64.exe` unchanged and is never re-signed.
  2. **Inner (`SIGNPATH_ARTIFACT_CONFIGURATION_INNER`,
     `signpath-inner-<run_id>-<run_attempt>`):**
     `werkschaft-desktop.exe`, `werkschaft-speech.node`, `uninstall.exe`.
     Produced on `windows-latest` by
     `node scripts/package.cjs --release --signpath-stage prepare --speech-addon ...`
     (which stamps `werkschaft-desktop.exe` and `werkschaft-speech.node` and
     exports `uninstall.exe` via NSIS `!uninstfinalize`), signed via SignPath,
     verified, and consumed by `--signpath-stage package` to build NSIS (with
     the signed `uninstall.exe` embedded), MSI, and portable ZIP.
  3. **Outer (`SIGNPATH_ARTIFACT_CONFIGURATION_OUTER`,
     `signpath-outer-<run_id>-<run_attempt>`):**
     `Werkschaft-win32-x64-setup.exe`, `Werkschaft-win32-x64.msi`.
     Signed via SignPath after `--signpath-stage package`, verified, then
     handed to `--signpath-stage finish` (the only Windows signing stage that
     accepts `TAURI_SIGNING_PRIVATE_KEY` / password) to produce Minisign `.sig`
     files and `platform.json`, followed by `werkschaft-tauri-update.json` and
     `Werkschaft-SHA256SUMS` in `combine`. The portable ZIP is already built
     from the inner-signed tree and signed daemon during `package` and is not
     submitted to `outer`.
- **Exclusions:** upstream Electron/Chromium DLLs and optional upstream
  `pi.exe` remain outside all three SignPath artifact configurations and are
  not re-signed.

#### Timeouts, step caps, and retry deadline

- **Job timeouts:** `ws-mcp-release.yml` `build` keeps `timeout-minutes: 20`
  (1 signing request); `werkschaft-tauri-build.yml` `package` keeps
  `timeout-minutes: 50` (2 signing requests, inner + outer).
- **Approval wait vs. action wall-clock cap:** `SIGNPATH_WAIT_SECONDS` bounds
  each SignPath approval/signing wait (`1`–`600`s, default `300`s). Each
  `signpath/github-action-submit-signing-request@v3` step also sets
  `timeout-minutes: 11` for total step wall clock including download and action
  retry, separate from SignPath's approval wait timeout.
- **Remaining non-signing budget:** at the maximum `SIGNPATH_WAIT_SECONDS=600`
  (10m × 1 in `build`, 10m × 2 in `package`), the jobs retain **10 minutes**
  (`build`) and **30 minutes** (`package`) before action transport/download
  overhead, or at worst **9 minutes** (`20 − 11`) and **28 minutes**
  (`50 − 2×11`) if every signing step hits its 11-minute cap.
- **Originating-run retry deadline (`1800`s):**
  `agents-plugin-tool/scripts/ci_retry.py` computes an 1800-second deadline
  from the originating workflow run's `run_started_at` (further capped by each
  job's timeout) and applies it to **retries only** (the first attempt of
  `native-smoke`, `tauri-shell`, `electron-smoke`, and `appimage-smoke` still
  runs without that cutoff). Long manual approvals in `build` and `package`
  consume wall-clock time against that 1800-second window and can leave no
  retry budget for downstream smoke steps.

#### Pre-enablement readiness checklist

Complete all items before setting `SIGNPATH_ENABLED=true` for a production
stable tag:

1. **Foundation approval & scope confirmation:** obtain SignPath Foundation
   OSS approval under [signpath.org/terms](https://signpath.org/terms),
   explicitly confirming eligibility of the Electron-derived renamed shell
   (`werkschaft-desktop.exe`) alongside third-party exclusions (relabeling does
   not transfer upstream Electron code ownership). Confirm Approver policy
   (`@kang-sw`) and required MFA setup on participating accounts.
2. **GitHub App & three XML artifact configurations:** install the SignPath
   GitHub App with required permissions and configure three separate ZIP-root
   Artifact Configuration XMLs matching the `runtime`, `inner` (ensuring
   `.node` PE DLL signing is supported), and `outer` layouts above.
3. **Repository secret and variables:** configure `SIGNPATH_API_TOKEN`, the
   six required `SIGNPATH_*` variables, and optional `SIGNPATH_WAIT_SECONDS`
   (`1`–`600`). You may park the complete valid configuration with
   `SIGNPATH_ENABLED=false` while preparing the release.
4. **Verify `shellRevision` differs from the latest unsigned release:**
   `scripts/shell-revision.cjs` hashes shell source files (and optional
   `agents-plugin-tool/desktop/shell-revision.salt`), **not** GitHub Actions
   repository variables. Merely flipping `SIGNPATH_ENABLED` leaves the computed
   `shellRevision` unchanged, which causes existing installed shells whose
   revision matches the new feed to skip the shell update and fetch only the
   runtime (`electron/update-feed.cjs`). Before cutting the first signed stable
   release, confirm `shellRevision` differs from the latest unsigned release;
   if no shell source file changed since that release, create or bump
   `agents-plugin-tool/desktop/shell-revision.salt` per existing practice.
5. **Post-approval verification (after first signed run):** validate the live
   Artifact Configuration XML outputs across all three rounds, measure real
   three-round manual approval latency against the 20m/50m job caps and
   1800-second retry window, evaluate optional test-signing for dry runs, and
   run clean Windows 11 Smart App Control (SAC) and AhnLab V3 acceptance on
   live signed binaries.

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

5. Extract portable ZIP on Windows, launch with shared defaults, then repeat
   with an existing `portable-data/` and an explicit `WS_CACHE_HOME`. Place
   unrelated user files beside the app (including under `resources\` and
   `locales\`) and verify they survive consecutive updates. Update while child
   images hold owned files open; verify blocker name/PID refusal or eventual
   handoff through the ready/commit handshake, retained state, mixed
   `uninstall.exe` folder refusal, healthy-boot backup retention (removing
   `previous\` only after daemon connection, ready dashboard, and helper exit),
   `userData/portable-updates/<nonce>/helper.log` diagnostics, relaunch failure
   notices, `recover.cmd` recovery from a non-bootable partial swap, and the
   versions of both executables.
6. Mount DMG, launch its app, copy to Applications, and exercise an app.tar.gz
   update. On Linux, launch AppImage under xvfb/headless or a desktop session,
   inspect mounted resource paths, and update the original `APPIMAGE` file.
   Confirm XDG state survives successful and failed swaps.
7. Serve two signed release tags with equal `shellRevision`: each must deliver
   a fresh runtime and issue zero shell archive requests. Then change the
   revision, exercise each bundle-type updater and stable return, and confirm
   signature/API refusal and last-known-good recovery keep retained data usable.

Native Windows and Linux live acceptance requires their corresponding hosts
or the workflow matrix. Local fixture tests on another OS establish archive,
resource and handoff contracts; record native results separately.
