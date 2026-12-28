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
interface (`127.0.0.1`) only, and the desktop app talks to that local daemon.

- No telemetry, analytics, crash reporting, or usage tracking.
- No Werkschaft cloud service, account, or hosted relay. Your code, tickets,
  and conversations stay in your repositories and local state directories.
- Credentials for AI hosts stay with those hosts' own CLIs (for example the
  Claude Code and Codex logins you already have), the OS keychain, or
  owner-only local files.

This program will not transfer any information to other networked systems
unless specifically requested by the user or the person installing or
operating it. Network traffic happens only when you:

- run an AI harness you configured (Claude Code, Codex, and so on); that
  traffic goes from the harness to its own provider under that provider's
  terms;
- enable an optional external service, such as speech-to-text or web search;
- check for or download updates, which contacts GitHub Releases for this
  repository;
- open the Dashboard Home **Intro** view: the daemon proxies and caches the
  public manifest, poster images, and VTT caption files from
  `https://kang-sw.github.io/werkschaft/` (same-origin, no cookies or auth
  headers forwarded), and the browser streams the selected MP4 directly from
  GitHub Releases when you click Play; ordinary setup steps make no Intro
  requests, and external links open only when you click them.

## Code Signing Policy

### Windows

Windows installers and portable builds are currently **unsigned**. Windows
SmartScreen may warn on first launch. Verify the SHA-256 digest before running
a download (see [Verifying downloads](#verifying-downloads)).

Enrollment in the SignPath Foundation OSS program is pending; signing approval
has not been confirmed. The intended service is free code signing provided by
[SignPath.io](https://about.signpath.io), with a certificate from the
[SignPath Foundation](https://signpath.org), subject to its
[official requirements](https://signpath.org/terms).

The planned signing roles are:

| Role | Members |
|---|---|
| Committers and Reviewers | [@kang-sw](https://github.com/kang-sw) |
| Approvers | [@kang-sw](https://github.com/kang-sw) |

If enrollment is approved, stable release builds from the workflows below will
be submitted for manual approval by the Approver. Canary builds will remain
outside that signing process. SignPath manages the signing keys; the program
requires MFA for participating repository and signing accounts.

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

- Official releases are built only in GitHub Actions, never on a developer
  machine. Stable releases are built from `v*` tags on `main` by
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
- The desktop release contract publishes `Werkschaft-SHA256SUMS` for the six
  payloads (DMG, macOS updater archive, Windows setup/MSI/portable, Linux
  AppImage), their six signatures, and the feed. Latest `v0.54.2` predates this
  complete set and has no `Werkschaft-SHA256SUMS`; its published per-asset
  digests remain available on GitHub.
- Native `ws-mcp` binaries use `SHA256SUMS`. Independent runtime update
  archives, manifest, signature and checksum list form a separate inventory.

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
