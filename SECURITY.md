# Security Policy

This document covers the Werkschaft repository
([`kang-sw/werkschaft`](https://github.com/kang-sw/werkschaft)): the `wsflow`
plugin and legacy `ws` installations, the native `ws-mcp` runtime, and the
Werkschaft desktop app.

## Supported Versions

Werkschaft is pre-1.0 and ships on a rolling basis. Security fixes land on
the newest minor line and go out as a new patch release; older lines are not
patched. Upgrade to the latest release to receive fixes.

| Version | Supported |
|---|---|
| Latest stable minor line | Yes |
| Earlier minor lines | No |

Canary prereleases (`vX.Y.Z-canary.N`) are for testing only and receive no
separate security support.

## Reporting a Vulnerability

Report vulnerabilities privately through GitHub Security Advisories:

**<https://github.com/kang-sw/werkschaft/security/advisories/new>**

Do not open a public issue, pull request, or discussion for a suspected
vulnerability. Include the affected version, platform, reproduction steps,
and the impact you observed.

What to expect:

- **Acknowledgement** within 7 days.
- **Initial assessment** (confirmed, needs more information, or not a
  vulnerability) within 14 days.
- **Fix and disclosure:** a patch release as soon as a fix is ready, with a
  target of 90 days from the report. The advisory is published once the fixed
  release is available, and reporters are credited unless they ask not to be.

Please give us a reasonable chance to ship a fix before you disclose the
issue publicly.

## Privacy & Local-First Policy

Werkschaft runs on your machine. The `ws` daemon listens on the loopback
interface (`127.0.0.1`) by default (optional LAN binding on all interfaces is
off unless you explicitly enable it), and the desktop app talks to that local
daemon.

- No telemetry, analytics, crash reporting, or usage tracking.
- No Werkschaft-operated cloud service, account, or hosted relay. Your code,
  tickets, and conversations stay in your repositories and local state
  directories unless you send them to a provider or relay you configure.
- Credentials for AI hosts stay with those hosts' own CLIs (for example the
  Claude Code and Codex logins you already have), the OS keychain, or
  owner-only local files.

Release builds of the desktop app run scheduled background update checks
against GitHub Releases for `kang-sw/werkschaft` (shortly after launch and
every 6 hours) to read public release metadata. Local builds without an
embedded updater public key disable update checks. Beyond those release update
checks, this program does not transfer information to other networked systems
unless specifically requested or enabled by the user or the person installing
or operating it.

- Running an AI harness you configured (Claude Code, Codex, Antigravity, Pi,
  or the built-in Werk harness with your configured provider) sends traffic to
  that provider under its own terms.
- Enabling optional **Remote Chat** (disabled by default) uses a relay you
  configure, either a worker you deploy to your own Cloudflare account or a
  custom WebSocket relay URL you supply. Remote Chat traffic traverses that
  relay under your own account or relay operator's terms.
- Enabling optional LAN listening mode binds the daemon beyond the default
  `127.0.0.1` loopback interface.
- Enabling an optional external service, such as speech-to-text or web search,
  contacts that configured service.
- Manually checking for or downloading updates contacts GitHub Releases for
  `kang-sw/werkschaft`.
- Opening the Dashboard Home **Intro** view proxies and caches the public
  manifest, poster images, and VTT caption files through the daemon from
  `https://kang-sw.github.io/werkschaft/` (same-origin, no cookies or auth
  headers forwarded). The browser streams the selected MP4 directly from
  GitHub Releases when you click Play. Ordinary setup steps make no Intro
  requests, and external links open only when you click them.

## Code Signing Policy

### Windows

SignPath signing has not yet been applied, and current official Windows
downloads (installers, portable builds, and standalone `ws-mcp` binaries) are
**unsigned**.
Free code signing provided by SignPath.io, certificate by SignPath Foundation.

Werkschaft has not yet applied to the SignPath Foundation OSS program, and
signing approval has not been granted. Participation is subject to the
[SignPath Foundation terms](https://signpath.org/terms)
([SignPath.io](https://about.signpath.io),
[SignPath Foundation](https://signpath.org)). Because current downloads are
unsigned, Windows SmartScreen and Windows 11 Smart App Control (SAC) may warn
or block on first launch. Verify the SHA-256 digest before running a download
(see [Verifying downloads](#verifying-downloads)).

The planned signing roles are listed below.

| Role | Members |
|---|---|
| Committers and Reviewers | [@kang-sw](https://github.com/kang-sw) |
| Approvers | [@kang-sw](https://github.com/kang-sw) |

After approval and once production signing is enabled for stable releases,
builds from the GitHub Actions workflows below will run on GitHub-hosted
runners and submit native workflow artifacts through
`signpath/github-action-submit-signing-request@v3` for manual approval by the
Approver. Canary prereleases, pull requests, dry runs, and local builds remain
unsigned outside that signing process. SignPath manages the signing keys. The
SignPath Foundation program requires MFA for participating repository and
signing accounts.

#### Planned Windows signing inventory and exclusions

When enabled after approval, first-party Windows Authenticode signing covers
three submission rounds.

1. Standalone `ws-mcp-windows-amd64.exe` and `ws-mcp-windows-arm64.exe` are
   signed before `.metadata.json` and `SHA256SUMS`. Desktop packages reuse the
   signed `ws-mcp-windows-amd64.exe` unchanged as `resources/daemon/ws-mcp.exe`
   and never re-sign it.
2. Desktop inner binaries (`werkschaft-desktop.exe`, first-party native addon
   `werkschaft-speech.node`, and the extracted NSIS `uninstall.exe` embedded
   into the final NSIS installer) are signed before outer packaging.
3. Outer Windows installers (`Werkschaft-win32-x64-setup.exe` and
   `Werkschaft-win32-x64.msi`) are signed before Minisign updater `.sig`
   files, update feeds, and `Werkschaft-SHA256SUMS`.

Third-party binaries and upstream Electron ownership stay explicitly bounded.

- `werkschaft-desktop.exe` is packaged by copying the pinned upstream Electron
  runtime (`electron.exe`), renaming it, and stamping Werkschaft
  `VERSIONINFO` and icon resources (which removes upstream's Authenticode
  signature). Relabeling does not transfer ownership of upstream Electron
  code. SignPath Foundation approval must confirm eligibility of this
  Electron-derived renamed shell alongside the third-party exclusions below.
- Upstream Electron and Chromium DLLs and supporting libraries are excluded
  from first-party Authenticode signing and shipped unmodified.
- Optional upstream `pi.exe` (for the Pi harness) is excluded from first-party
  Authenticode signing and is not re-signed. Clean Windows 11 Smart App
  Control may still block unsigned upstream `pi.exe` even when first-party
  Werkschaft binaries are signed.

### macOS

macOS builds are **unsigned and not notarized**. Gatekeeper may block first
launch. For a published DMG, verify the digest, open it, and drag Werkschaft
into Applications. If blocked, use **System Settings → Privacy & Security →
Open Anyway** after attempting to open the app. The `.app.tar.gz` archive is
retained as the updater payload; it is separate from the first-install DMG.

### Linux

The Linux x64 GUI format is AppImage. Allow it to execute in file properties
after verifying its digest. Formats missing from Latest are shown as
unavailable on the download page. Native `ws-mcp` binaries for Linux x64 and
ARM64 remain separate downloads with their own `SHA256SUMS`.

### Build integrity

- Official releases are built only on GitHub-hosted GitHub Actions runners
  (never on a developer machine or self-hosted runner). Stable releases are
  built from `v*` tags on `main` by
  [`.github/workflows/ws-mcp-release.yml`](.github/workflows/ws-mcp-release.yml)
  and [`.github/workflows/werkschaft-tauri-build.yml`](.github/workflows/werkschaft-tauri-build.yml).
  Canary prereleases are built from `develop` by
  [`.github/workflows/ws-canary.yml`](.github/workflows/ws-canary.yml) and
  marked as prereleases.
- The workflow definitions are public in this repository, and each release
  links to the tagged commit it was built from.
- Desktop updates verify payload size, SHA-256 and Minisign `.sig` signatures
  before installation. The retained `werkschaft-tauri-update.json` feed serves
  both legacy Tauri and Electron updaters. Platform code signing
  (Windows Authenticode / Apple Developer ID) and updater integrity signatures
  are separate: an updater signature does not remove SmartScreen or
  Gatekeeper warnings.
- Electron desktop releases (`v0.55.0` and later) publish
  `Werkschaft-SHA256SUMS` covering all six payloads (DMG, macOS updater
  archive, Windows setup/MSI/portable, Linux AppImage), their six `.sig`
  signatures, and `werkschaft-tauri-update.json` (13 checksummed entries in
  the 14-file desktop inventory). Earlier legacy `0.54.x` Tauri releases
  predate this complete set and have no `Werkschaft-SHA256SUMS`. Their
  per-asset digests remain available on GitHub Releases.
- Native `ws-mcp` binaries use `SHA256SUMS` (covering the six platform
  binaries and their `.metadata.json` sidecars). Independent runtime update
  archives, `ws-mcp-runtime.json`, `ws-mcp-runtime.json.sig`, and
  `ws-mcp-runtime-SHA256SUMS` form a separate inventory.

### Verifying downloads

Use the asset and digest from the **same release**. The
[download page](https://kang-sw.github.io/werkschaft/install.html) shows published
GUI assets with their GitHub SHA-256 digests and disables missing formats.
Compute the downloaded file's digest and compare all 64 hexadecimal characters:

```powershell
Get-FileHash .\Werkschaft-win32-x64-setup.exe -Algorithm SHA256
```

```sh
shasum -a 256 Werkschaft-darwin-arm64.dmg   # macOS, when published
sha256sum Werkschaft-linux-x64.AppImage     # Linux, when published
```

For MSI or portable ZIP, substitute that file's exact name and compare its own
digest. When a release includes `Werkschaft-SHA256SUMS`, download it from that
same release and compare the entry for your file. On Linux you can check locally
present files with:

```sh
sha256sum --check --ignore-missing Werkschaft-SHA256SUMS
```

For native CLI binaries, use the separate `SHA256SUMS` and the same comparison
procedure. A matching hash detects corruption; its trust depends on obtaining
the checksum from the official release. In-app updates additionally verify
Minisign signatures with the bundled public key.
