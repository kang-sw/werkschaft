# Security Policy

This document covers the Werkschaft repository
([`kang-sw/werkschaft`](https://github.com/kang-sw/werkschaft)): the `ws`
and `wsflow` plugins, the native `ws-mcp` runtime, and the Werkschaft desktop
app.

## Supported Versions

Werkschaft is pre-1.0 and ships on a rolling basis. Security fixes land on
the newest minor line and go out as a new patch release; older lines are not
patched. Upgrade to the latest release to receive fixes.

| Version | Supported |
|---|---|
| `0.53.x` | Yes (active) |
| `< 0.53` | No |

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
  repository.

## Code Signing Policy

### Windows

Free code signing on Windows is provided by [SignPath.io](https://about.signpath.io),
using a certificate from the [SignPath Foundation](https://signpath.org).

**Status:** enrollment in the SignPath Foundation OSS program is in progress.
Until it completes, Windows installers are published unsigned and Windows
SmartScreen may warn on first launch. Verify the SHA-256 digest (see
[Verifying downloads](#verifying-downloads)) before running an installer.

Once enrolled, only stable release builds produced by the release workflows
below are submitted for signing. Canary prereleases are not code-signed.

Team roles:

| Role | Members |
|---|---|
| Committers and Reviewers | [@kang-sw](https://github.com/kang-sw) |
| Approvers | [@kang-sw](https://github.com/kang-sw) |

Every signing request is approved manually by an Approver. Signing keys are
held exclusively in SignPath-managed hardware security modules (HSMs) and
never reside on developer machines, and all maintainer accounts involved in
the release and signing process require multi-factor authentication (MFA).

### macOS

macOS builds are distributed **unsigned and not notarized** (no Apple
Developer ID yet). After verifying the download, extract the app into
`/Applications` and clear the quarantine attribute:

```sh
xattr -dr com.apple.quarantine /Applications/Werkschaft.app
```

Alternatively, open the app once and allow it under **System Settings →
Privacy & Security → Open Anyway**. A Homebrew Cask is planned but not yet
published.

### Linux

Linux receives the native `ws-mcp` runtime binaries (`ws-mcp-linux-amd64`,
`ws-mcp-linux-arm64`) on GitHub Releases. They are not code-signed; verify
them with `SHA256SUMS`.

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
- Each release publishes `SHA256SUMS` for the native `ws-mcp` binaries. The
  desktop app's update feed (`werkschaft-tauri-update.json`) records the
  SHA-256 of each desktop asset, and every desktop asset carries a Tauri
  updater signature (`.sig`) that the in-app updater verifies before
  installing.

### Verifying downloads

Download `SHA256SUMS` from the same release as the binary, then:

```sh
# Linux
sha256sum -c --ignore-missing SHA256SUMS
# macOS
shasum -a 256 -c --ignore-missing SHA256SUMS
```

For desktop assets, compute the digest and compare it with the SHA-256 shown
next to the asset on the GitHub release page (also listed in
`werkschaft-tauri-update.json`):

```sh
shasum -a 256 Werkschaft-darwin-arm64.app.tar.gz          # macOS
```

```powershell
Get-FileHash .\Werkschaft-win32-x64-setup.exe -Algorithm SHA256   # Windows
```
