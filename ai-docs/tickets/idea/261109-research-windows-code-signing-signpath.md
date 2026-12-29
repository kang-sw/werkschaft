---
title: "ws-mcp · Werkschaft 릴리스 바이너리용 Windows 코드 서명 (SignPath OSS 우선 · Certum Cloud 예비)"
---

# Windows code signing for ws-mcp and Werkschaft release binaries (SignPath OSS Primary, Certum Cloud Fallback)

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

## Historical SignPath Foundation fit (2026-11-09)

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
acceptance is at its discretion. At that review, the repository had 1 star, 0 forks
and a single maintainer, so rejection is plausible. VERSIONINFO and signing
integration also apply to a paid certificate; the SignPath-specific README policy and team-role requirements remain backup-only
preparation.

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
- **Code audit (2026-12-29):** `VERSIONINFO` is already stamped on `ws-mcp-windows-{amd64,arm64}.exe` (`scripts/build-release-assets.sh` + `desktop/scripts/windows-version-info.cjs` via `resedit`), `werkschaft-desktop.exe` (`desktop/scripts/package-win.cjs`), and NSIS `setup.exe` (`desktop/installer/bridge.nsi`, though `CompanyName` is lowercase `werkschaft` and `InternalName`/`OriginalFilename` are omitted). Public Code Signing Policy already exists in `SECURITY.md:73-97`, `README.md:203-225`, `site/index.html:228-238`, and `site/i18n.js`. Desktop packaging now uses Electron custom scripts (`desktop/scripts/package.cjs`) rather than Tauri. Remaining gaps: no Authenticode CI hook/secrets, `werkschaft-speech.node` lacks `VERSIONINFO`, and NSIS `uninstall.exe` lacks `!uninstfinalize`.
- **Critical signing-order correction (2026-12-29):** `write-runtime-metadata.py` writes a sidecar `<binary>.metadata.json` holding `binary_sha256` (checked by `ws-mcp-launcher.py:244-262` and `desktop/scripts/daemon-selection.cjs:109`), NOT appended binary data. Authenticode signing MUST run **after** `VERSIONINFO` stamping and **before** `write-runtime-metadata.py` and `SHA256SUMS`.

### Confirmed Decisions
- Historical decision (2026-11-09): try SignPath Foundation first after the
  0.48.12 hotfix. Superseded by the settled Certum Cloud decision below.
- **Settled on 2026-12-29 (`(10454)=a`):** Switch primary Windows code signing route to **SignPath Foundation (free OSS)** and hold Certum Cloud payment (retaining Certum Cloud / SimplySign RSA as the paid fallback). Prepare shared Windows PE metadata, opt-in CI signing hooks, and public Code Signing Policy prerequisites in `261229-feat-windows-signpath-signing-prerequisites` while growing GitHub stars and community adoption prior to SignPath application.
- Historical decision (2026-11-30, `(1839)->(1841)=a`, superseded as primary by `(10454)=a`): Certum Cloud / SimplySign (RSA) retained as fallback if needed before SignPath approval.
- Separate unsigned upstream `pi.exe` v1.5.2 from initial signing scope;
  document its SAC caveat and track upstream signing requests. Re-signing or a
  signed Node/JS fallback is deferred to a separate follow-up.

### Proposals
- Historical proposal: prepare a README signing policy, VERSIONINFO, and an
  abstract signing step before applying to SignPath. Only VERSIONINFO and
  signing integration are needed for the selected Certum route.
- Historical paid fallbacks included Azure Trusted Signing and cloud-HSM
  certificates (DigiCert KeyLocker / SSL.com eSigner). Azure eligibility is
  resolved below; these are not the selected purchase path.

### Open Questions
- Does V3's ASD reputation actually trust a binary signed by SignPath
  Foundation, or by any OV certificate, enough to stop blocking it? This can
  only be checked empirically, after a signed release.
- Do the staged daemon copies keep the signature? They are byte copies, so
  they should, but this is not checked.
- Signing scope is resolved by the inventory below, with upstream `pi.exe`
  explicitly deferred; validate signatures on every packaged first-party copy.
- If the SignPath backup is pursued, is the plugin install path's mention of Python launcher downloads "data
  transfer to unspecified systems"? It downloads only from this repository's
  GitHub releases.
- If the SignPath backup is pursued, who fills the Reviewer and Approver roles in a single-maintainer project?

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
Every first-party executable and installer in the shipped Windows chain must
carry an Authenticode signature chaining to a Microsoft-trusted root plus an
RFC 3161 timestamp (upstream `pi.exe` is deferred):
- Outer NSIS `Werkschaft-win32-x64-setup.exe` (including its embedded
  uninstaller) and `Werkschaft-win32-x64.msi`
- Inner `werkschaft-desktop.exe`
- Bundled `daemon/ws-mcp.exe` and standalone `ws-mcp-windows-*.exe`

Strict pipeline ordering is mandatory because Authenticode mutates PE and MSI bytes:
1. **[Corrected 2026-12-29]** Run `VERSIONINFO` stamping (`windows-version-info.cjs`) **before** Authenticode signing, and run `write-runtime-metadata.py` **after** Authenticode signing `ws-mcp-windows-*.exe` (`.metadata.json` is a sidecar containing `binary_sha256` checked by `ws-mcp-launcher.py` and `desktop/scripts/daemon-selection.cjs`, so signing after metadata generation makes the hash stale).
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

## Settled Decisions (2026-11-30)

The former ticket queue item (1750) collided with an unrelated conversation ID
(1750). It was superseded/remapped in conversation to (1839), (1840), and
(1841). The resolved choices are recorded here; no open decision items remain.
This research ticket stays in `idea/`; the guide does not imply implementation
has been completed or the ticket promoted.

- **(1839) -> (1841)=a: Certum Open Source / Individual Cloud Code Signing
  (SimplySign, RSA)** is selected for the Korean individual publisher.
  Planning estimates: approximately $30-40/year OSS or $70-100/year Individual;
  confirm current checkout price, taxes, and eligibility before paying.
- **Azure Artifact Signing (formerly Trusted Signing)** Public Trust is
  unavailable to Korean individual developers. Microsoft's newer
  [quickstart](https://learn.microsoft.com/en-us/azure/artifact-signing/quickstart)
  includes South Korea for organizations, while individuals remain US/Canada
  only. Its [MSIX signing overview](https://learn.microsoft.com/en-us/windows/msix/package/signing-package-overview)
  states a minimum three-year verifiable tax history for organizations. The
  newer quickstart omits that age rule; this documentation discrepancy does
  not change the Korean individual's ineligibility.
- **SignPath Foundation** remains a viable free OSS backup. Review lead time,
  uncertain acceptance of a small repository, and additional repository policy
  and governance work make it secondary.
- **SSL.com Individual + eSigner** was compared at approximately $250-350/year
  (planning estimate; verify certificate plus service fees). Its official
  [CodeSignTool](https://www.ssl.com/guide/esigner-codesigntool-command-guide/)
  supports CI automation. The estimated $200-300/year premium over Certum is
  not justified here: occasional unofficial SimplySign helper breakage can be
  patched quickly or bypassed by local manual signing.
- **Electron parity confirmed:** an eventual Electron migration retains the
  same Windows Authenticode requirements for Smart App Control and SmartScreen
  on `Werkschaft.exe`, NSIS/Squirrel installer components, and `ws-mcp.exe`.
  The same Certum Cloud certificate is reusable; CI hook wiring changes
  (for example, an `electron-builder` custom `sign` script).
- **(1840)=a: upstream `pi.exe` v1.5.2 is outside initial signing scope.**
  First sign Werkschaft and ws-mcp release binaries to unblock their own
  installation and launch on clean Windows 11 SAC. `pi-rpc` can still be
  blocked by its unsigned `pi.exe`; document that caveat and track upstream
  signing requests. Re-signing upstream binaries requires license and
  redistribution review; that and a signed Node/JS fallback remain separate
  deferred follow-ups. Signing first-party artifacts does not establish that
  the complete `pi-rpc` flow works under SAC.

## Home Setup and GitHub Actions CI Runbook

### Step 1: Purchase and identity verification (Certum)

- [ ] Choose [Certum Open Source Code Signing in the Cloud](https://shop.certum.eu/open-source-code-signing-on-simplysign.html?___store=certum_en)
  with SimplySign and RSA if the public repository meets Certum's OSS criteria:
  public OSS license, visible source, and matching maintainer identity.
  Otherwise choose Standard Code Signing for an Individual, Cloud / SimplySign,
  RSA; confirm Korean individual eligibility with Certum before checkout.
- [ ] Prefer RSA for maximum legacy and Electron tooling compatibility rather
  than ECC. Certum documents RSA-3072 minimum; use the supported RSA-3072/4096
  option offered for the purchased product.
- [ ] Prepare government ID (passport or accepted national ID) and address
  proof. Follow [Certum's required-document instructions](https://support.certum.eu/en/code-signing-required-documents/).
  Budget typically 1-3 business days for KYC as an estimate, not a guaranteed
  issuance deadline; respond to any additional verification requests.
- [ ] Understand trust before release: the standard/OV-style individual cloud
  certificate chains through Certum / Asseco, a public WebTrust-audited CA.
  Authenticode chain validity is distinct from SmartScreen reputation, which
  builds across signed releases; a new certificate does not guarantee warning-free
  launches. Self-signed certificates do not satisfy public trust and can be
  hard-blocked by SAC. Confirm SAC and V3 behavior empirically.
- [ ] Embed consistent VERSIONINFO (`CompanyName`, `FileDescription`,
  `ProductVersion`, `LegalCopyright`) before signing. Use SHA-256 signatures
  and RFC 3161 timestamps, e.g. `http://time.certum.pl` or a supported
  DigiCert/Sectigo endpoint. Metadata supports consistent publisher/product
  identification; timestamps preserve validity after certificate expiry when
  the certificate was valid at signing time, subject to trust/revocation policy.

### Step 2: SimplySign activation: critical TOTP seed backup

- [ ] During SimplySign 2FA enrollment, **save the raw QR code and/or Base32
  TOTP secret BEFORE (or alongside) scanning it into the phone app**. Confirm
  the chosen helper can use this enrollment seed. A generated OTP is not the
  seed. Without the Base32 seed, unattended GitHub Actions cannot generate
  OTP tokens automatically; later rotation/re-enrollment is inconvenient.
- [ ] Store the seed/QR, username, and password in a password manager, never
  in git, logs, screenshots attached to issues, or release artifacts.
- [ ] Complete phone activation and confirm SimplySign Desktop login works.

### Step 3: Local Windows smoke test

- [ ] Install SimplySign Desktop and Windows SDK `signtool.exe`; log in so
  the cloud certificate is exposed to Windows signing tools. `jsign` or
  `osslsigncode` are alternatives only with a compatible cloud-key integration.
- [ ] Build a local `ws-mcp.exe`, embed VERSIONINFO/runtime metadata, then run
  from a Windows SDK developer shell:

```powershell
signtool sign /fd SHA256 /tr http://time.certum.pl /td SHA256 /a ws-mcp.exe
signtool verify /pa /v ws-mcp.exe
```

- [ ] Inspect the expected publisher, valid chain, and timestamp. If several
  certificates are available, select the intended certificate explicitly by
  thumbprint (`/sha1`) rather than relying on `/a` selection. Keep successful
  verification output as setup evidence.

### Step 4: GitHub Actions unattended signing and local fallback

- [ ] Create protected `release` Environment secrets `CERTUM_USERNAME`,
  `CERTUM_PASSWORD`, and `CERTUM_TOTP_SECRET` (the Base32 seed from Step 2).
  Gate signing on authorized release tags and the protected environment;
  keep signing credentials out of pull-request jobs.
- [ ] On a Windows runner, install the SDK and SimplySign integration. Use a
  reviewed, pinned community SimplySign-in-Actions setup or headless
  login/token helper to generate OTPs and establish the cloud-key session.
  This automation flow is unofficial; validate it against the local smoke test
  before relying on unattended releases. Never print credentials or OTPs.
- [ ] Apply VERSIONINFO and runtime metadata first. Sign all shipped first-party
  Windows PE binaries: standalone and bundled `ws-mcp.exe`, launcher/tray/desktop
  executables, and future Electron executables and installer components.
  Sign inner executables and the NSIS uninstaller before packaging them, then
  sign outer NSIS/Squirrel installers and MSI packages via their build hooks.
- [ ] Run `signtool sign /fd SHA256 /tr http://time.certum.pl /td SHA256 /a`
  on each applicable artifact, followed by `signtool verify /pa /v` as a release
  gate; fail publication on signing, timestamp, or verification failure.
  Preserve the byte-mutation ordering above for daemon hashes, updater
  signatures, manifests, and checksums.
- [ ] **Break-glass fallback:** if Certum changes its unofficial login/token
  flow before a hotfix can repair CI, download the release artifacts locally.
  Log in with SimplySign Desktop, sign with `signtool.exe`, and verify every
  signed artifact with `signtool verify /pa /v`. If inner binaries or embedded
  uninstallers are unsigned, rebuild/repackage with signed contents first.
  Regenerate updater signatures and manifests affected by changed bytes,
  generate `SHA256SUMS` **after signing**, and upload/replace the matching
  release assets and checksums together. Re-download and verify the uploaded
  set before announcing the release.

### Step 5: Post-signing verification and release hygiene

- [ ] Compute checksums/manifests on the **signed** binaries, never the
  pre-signing files; generate updater signatures only after Authenticode.
- [ ] Verify downloaded installers, installed desktop binaries, and cached
  daemon copies. Confirm their signatures survive packaging and staging.
- [ ] Test on clean Windows 11 with SAC enabled. Record OS build, SAC mode,
  publisher/signature verification, SmartScreen prompts, and V3 observations
  where available. Record Werkschaft installation/launch separately from
  upstream `pi.exe` / `pi-rpc` launch so the deferred unsigned dependency is
  visible. Keep the upstream signing request linked in follow-up evidence.
