---
title: "ws-mcp 릴리스 바이너리용 Windows 코드 서명 (SignPath Foundation)"
---

# Windows code signing for ws-mcp release binaries (SignPath Foundation)

## Background

On a company-managed Windows machine, AhnLab V3 Internet Security 9.0 blocks
the ws-mcp runtime on every release. The alert reads "detected the execution
of a file based on cloud reputation and behavior" for
`C:\Users\...\ws-mcp-0.48.11-163a2172ec96.exe` (the runtime the launcher
downloads and runs), and the alerts pile up, one per `ws-mcp serve` start
(seen as "1 / 7"). If the user accepts the default "block once", that
session's MCP server does not start. Downstream Windows users with
reputation-based AV will see the same thing.

Why it recurs: each release ships a new unsigned binary with a new hash, so
reputation starts from zero every time. Behavior heuristics add to this: the
Python launcher downloads an exe and runs it; the daemon copies itself into a
cache directory and starts detached (breakaway from job); it listens on
loopback and runs many child processes. A company-managed V3 may not let the
user add path exceptions, so a client-side workaround is not reliable.

## SignPath Foundation fit

Source: <https://signpath.org/terms>. The page is marked draft; it was read
on 2026-11-09.

Already met:
- OSI-approved license: the repository is public under Apache-2.0, with no
  proprietary components.
- The binaries are already released, are built from our own source, and are
  built by GitHub Actions (`.github/workflows/ws-mcp-release.yml`). SignPath
  calls these "verifiable builds".
- Every release must be approved by hand. The `lead-ship` publish
  confirmation already does this.

Work needed before applying:
- A "Code signing policy" section on the project home page (README). It names
  the team roles (Authors, Reviewers, Approvers) and gives privacy
  information.
- A Windows VERSIONINFO resource in the exe: product name = project name, and
  product version = the release version, enforced on every build. The Go build
  does not set these today; a tool such as goversioninfo/rsrc would add them.
- A SignPath signing step in `ws-mcp-release.yml`. It must sign the exe before
  assets are uploaded, while the windows-smoke job still runs the signed
  binary.
- MFA for every team member on both GitHub and SignPath.
- Possibly install/uninstall instructions and a notice of system changes:
  `install.sh` patches Claude settings, and the daemon stages copies under the
  cache root.

Risk: for executables, SignPath requires "a certain verifiable reputation", and
acceptance is at its discretion. The repository currently has 1 star, 0 forks
and a single maintainer, so rejection is plausible. Every prep item above also
applies to a paid certificate, so the work is not wasted if SignPath
declines.

One upside if accepted: the signer shown would be SignPath Foundation, whose
certificate already carries reputation from many OSS projects. That may help
with reputation-based AV more than a fresh personal certificate would. This is
unverified for V3 in particular.

## Outcome Ledger

### Verified Findings
- V3 blocks `ws-mcp-0.48.11-163a2172ec96.exe` by "cloud reputation and
  behavior", once per `ws-mcp serve` start, on a company-managed Windows
  machine. Evidence: the user's screenshot in the 2026-11-09 session.
- The repository is public and licensed Apache-2.0 (`gh repo view`).
- SignPath Foundation's conditions are as listed above (signpath.org/terms,
  draft, read 2026-11-09).

### Confirmed Decisions
- Pursue Windows code signing for the ws-mcp release binaries, trying the
  SignPath Foundation free OSS program first. The user confirmed this on
  2026-11-09, to start after the 0.48.12 hotfix ship.

### Proposals
- Order the work so it can be reused: the README code signing policy,
  VERSIONINFO embedding, and a signing step in the release workflow with an
  abstract signer. Then apply to SignPath.
- Fallback if SignPath declines: a paid certificate, either Azure Trusted
  Signing (low monthly cost, though identity-validation eligibility for a
  Korean individual is unverified) or an OV certificate held in a cloud HSM
  (DigiCert KeyLocker, SSL.com eSigner). Since 2023, private keys must live in
  a hardware or cloud HSM.

### Open Questions
- Does V3's ASD reputation actually trust a binary signed by SignPath
  Foundation, or by any OV certificate, enough to stop blocking it? This can
  only be checked empirically, after a signed release.
- Do the staged daemon copies keep the signature? They are byte copies, so
  they should, but this is not checked.
- Which binaries need signing: only the Windows runtime exe, or also the
  launcher-related artifacts?
- Is the plugin install path's mention of Python launcher downloads "data
  transfer to unspecified systems"? It downloads only from this repository's
  GitHub releases.
- Who fills the Reviewer and Approver roles in a single-maintainer project?

### Rejected Alternatives
- Relying on per-machine V3 path exceptions: a company-managed V3 may not
  allow them, and downstream users would each have to configure them.

## Clean Windows 11 Smart App Control & Tauri Addendum (2026-11-30)

### Clean Windows 11 Field Report (2026-11-30)
- Installing Werkschaft on a clean Windows 11 PC hits a **Smart App Control (SAC)**
  hard block.
- Unlike SmartScreen, SAC Enforcement mode offers no **"More info -> Run anyway"**
  override, and turning SAC Off is permanent until an OS reset or reinstall.

### Verified Signing Inventory (2026-11-30)
All shipped Windows binaries and installers are currently unsigned:
- `Werkschaft-win32-x64-setup.exe` (NSIS + embedded uninstaller),
  `Werkschaft-win32-x64.msi` (WiX), and inner `werkschaft-desktop.exe`: unsigned.
  `agents-plugin-tool/desktop/scripts/package.cjs:155` runs
  `tauri build --ci --no-sign`; only Tauri Minisign updater `.sig` files are
  generated, which SAC does not recognize.
- `ws-mcp-windows-amd64.exe` / `ws-mcp-windows-arm64.exe` and bundled
  `daemon/ws-mcp.exe`: cross-compiled unsigned on `ubuntu-latest`
  (`agents-plugin-tool/scripts/build-release-assets.sh:39-47`), with no
  `VERSIONINFO` resource.
- No Authenticode, SignPath, or Azure Trusted Signing secrets or `signtool`
  steps exist in `.github/workflows/ws-mcp-release.yml`,
  `.github/workflows/ws-canary.yml`, or `.github/workflows/werkschaft-tauri-build.yml`.

### Required Signing Scope & Build-Pipeline Byte-Mutation Ordering
Every executable and installer in the shipped Windows chain must carry a
Microsoft Trusted Root CA Authenticode signature plus an RFC 3161 timestamp:
- Outer NSIS `Werkschaft-win32-x64-setup.exe` (including its embedded
  uninstaller) and `Werkschaft-win32-x64.msi`
- Inner `werkschaft-desktop.exe`
- Bundled `daemon/ws-mcp.exe` and standalone `ws-mcp-windows-*.exe`

Strict pipeline ordering is mandatory because Authenticode mutates PE and MSI bytes:
1. Run `write-runtime-metadata.py` **before** Authenticode signing
   `ws-mcp-windows-*.exe` (appending metadata after signing invalidates
   Authenticode).
2. Authenticode-sign `ws-mcp-windows-*.exe` **before** generating `SHA256SUMS`
   and **before** `assemble-daemon-input.cjs` hashes the bundled daemon.
3. Authenticode-sign `werkschaft-desktop.exe`, NSIS `setup.exe` (and its
   embedded uninstaller), and `.msi` **before** running `tauri signer sign`
   (Minisign `.sig`), `platform.json`, and `werkschaft-tauri-update.json`.

### Upstream `pi.exe` Finding (Verified 2026-11-30)
- A separate clean-Windows bug (`archive entry "pi.exe" is outside expected "pi"/ top-level directory`
  in `internal/wspiruntime/archive.go`) was fixed and merged on `develop`
  (`8676e17cf`).
- Direct PE32+ inspection of pinned upstream `earendil-works/pi` `v1.5.2`
  `pi-windows-x64.zip` and `pi-windows-arm64.zip` confirmed `pi.exe` is
  **Authenticode-unsigned** (`DataDirectory[4]` Certificate Table `offset=0x0, size=0`).
- Even after Werkschaft and `ws-mcp.exe` are signed, clean Windows 11 SAC may
  still block launching upstream `pi.exe` for `pi-rpc` unless upstream signs it
  or we provide a signed/Node fallback.

## Open Decision Queue

- (1750) [policy] Choose the Windows Authenticode signing path for shipped
  Windows binaries and installers:
  - (a) Azure Trusted Signing (~$9.99/mo, Microsoft Trusted Root direct,
    immediate SAC/SmartScreen trust; verify Korean individual/org
    identity-validation eligibility) [Recommended]
  - (b) SignPath Foundation (free OSS; requires README code signing policy,
    `VERSIONINFO`, and MFA; carries review lead time and small-repo rejection
    risk)
  - (c) Cloud-HSM OV/EV certificate (e.g., SSL.com eSigner)
  - (d) Defer code signing and document a workaround only

Last ID: (1751)
