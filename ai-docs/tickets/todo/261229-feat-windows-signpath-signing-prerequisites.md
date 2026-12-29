---
title: "Windows 코드 서명(SignPath 무료 OSS) 사전 요건·CI 서명 훅·PE 메타데이터 정비"
related:
  261109-research-windows-code-signing-signpath: research origin and updated Outcome Ledger ((10454)=a)
---

# Windows Code Signing Prerequisites (SignPath Foundation OSS Primary)

## Background

Clean Windows 11 Smart App Control (SAC) and reputation-based AV (AhnLab V3) block unsigned Werkschaft and `ws-mcp` Windows binaries on every release because each build produces a new unsigned hash. On 2026-12-29 (`(10454)=a`), the Owner shifted the primary signing route to **SignPath Foundation (free open-source code signing)** while holding Certum Cloud payment as a fallback, and requested ticketing the shared prerequisites now while growing GitHub stars and community adoption ahead of submitting the SignPath application.

A read-only code audit on 2026-12-29 found that much of the groundwork noted as missing in `261109-research-windows-code-signing-signpath` is already implemented:
- `VERSIONINFO` is already stamped on `ws-mcp-windows-{amd64,arm64}.exe` (`agents-plugin-tool/scripts/build-release-assets.sh` + `desktop/scripts/windows-version-info.cjs` via `resedit`), `werkschaft-desktop.exe` (`desktop/scripts/package-win.cjs`), and NSIS `setup.exe` (`desktop/installer/bridge.nsi`).
- A public Code Signing Policy already exists in `SECURITY.md`, `README.md`, `site/index.html`, and `site/i18n.js`.

However, four concrete gaps remain before the repository is signing-ready:
1. **No Authenticode signing seam in GitHub Actions or desktop packaging scripts** (`.github/workflows/ws-mcp-release.yml`, `.github/workflows/werkschaft-tauri-build.yml`, `agents-plugin-tool/desktop/scripts/package.cjs` / `package-win.cjs`).
2. **Broken signing-order rule in prior research (`261109`):** `write-runtime-metadata.py` generates a sidecar `<binary>.metadata.json` containing `binary_sha256` (verified by `agents-plugin-wsflow/bin/ws-mcp-launcher.py` and `agents-plugin-tool/desktop/scripts/daemon-selection.cjs`). Signing *after* metadata generation invalidates `binary_sha256` and breaks daemon selection; signing MUST happen between `VERSIONINFO` stamping and `.metadata.json` / `SHA256SUMS` generation.
3. **Remaining Windows PE metadata / coverage gaps:** `bridge.nsi` uses lowercase `CompanyName` (`werkschaft` vs `Werkschaft`) and omits `InternalName`/`OriginalFilename`; NSIS `uninstall.exe` (`WriteUninstaller`) has no `!uninstfinalize` hook; first-party native addon `werkschaft-speech.node` has no `VERSIONINFO` stamp and is absent from the signing inventory.
4. **Public Code Signing Policy & release doc alignment:** `SECURITY.md`, `README.md`, `site/`, and `agents-plugin-tool/desktop/RELEASE.md` need verification against SignPath Foundation's exact attribution wording, pre-approval disclaimer, artifact inventory, and submission readiness checklist.

## Open Decision Queue

Last ID: (10460)

- `(10457) [open] [policy]` Include first-party `werkschaft-speech.node` and NSIS `uninstall.exe` (`!uninstfinalize`) in Windows `VERSIONINFO` and Authenticode signing scope?
  - Context: `ws-mcp.exe`, `werkschaft-desktop.exe`, and NSIS `setup.exe` already carry `VERSIONINFO`, whereas first-party native addon `werkschaft-speech.node` lacks `VERSIONINFO` and NSIS `uninstall.exe` (`WriteUninstaller`) has no `!uninstfinalize` hook.
  - Options:
    - `a)` (Recommended) Include both `werkschaft-speech.node` (`VERSIONINFO` + signing) and NSIS `uninstall.exe` (`!uninstfinalize` signing hook) in the first-party Authenticode scope alongside `ws-mcp.exe`, `werkschaft-desktop.exe`, `setup.exe`, and `.msi`.
    - `b)` Include NSIS `uninstall.exe` (`!uninstfinalize`) only; keep `werkschaft-speech.node` unsigned for now and document its exclusion in `SECURITY.md`.
    - `c)` Keep only the 4 core executables/installers (`ws-mcp.exe`, `werkschaft-desktop.exe`, `setup.exe`, `.msi`) and defer both `uninstall.exe` and `werkschaft-speech.node`.

- `(10458) [open] [technical]` Wire SignPath signing via official `signpath/github-action-submit-signing-request@v3` behind an explicit opt-in CI gate (graceful no-op when SignPath secrets/vars are unset) over an ad-hoc shell wrapper or self-hosted signing script - SignPath OSS mandates GitHub-hosted runners and native `actions/upload-artifact` provenance, while an opt-in gate keeps current unsigned releases and `ws-canary.yml`'s exact 35-asset publish check unaffected until approval.

- `(10459) [open] [announced]` Enforce corrected byte-mutation order (`go build -> VERSIONINFO -> Authenticode sign -> write-runtime-metadata.py -> SHA256SUMS -> runtime-manifest pack & desktop assemble -> inner desktop exe/addon sign -> NSIS/MSI/portable -> outer installer sign -> Werkschaft-SHA256SUMS -> Minisign .sig`) - cited code constraint: `write-runtime-metadata.py` writes sidecar `binary_sha256` verified by `ws-mcp-launcher.py` and `desktop/scripts/daemon-selection.cjs`, so signing after metadata generation corrupts the hash.

- `(10460) [open] [announced]` Ticket placement: standalone `todo/` ticket `261229-feat-windows-signpath-signing-prerequisites` paired with updating `idea/261109-research-windows-code-signing-signpath.md` - cited Owner decision `(10454)=a` to prepare shared prerequisites while holding Certum Cloud payment.

## Decisions

- **`(10454)=a` (2026-12-29):** Switch primary Windows code signing route to **SignPath Foundation (free OSS)** and hold Certum Cloud payment (retaining Certum Cloud / SimplySign as fallback). Prepare shared Windows PE metadata, CI signing hooks, and public Code Signing Policy prerequisites now while growing GitHub stars and community adoption prior to SignPath submission.
- **`(1840)=a` (2026-11-30, retained):** Upstream `pi.exe` stays outside initial first-party Authenticode signing scope; document the SAC caveat and do not re-sign third-party upstream binaries without license/redistribution review.

## Constraints

- **Compatibility tier:** T0 transparent (opt-in CI signing seam and PE metadata cleanup; no MCP tool, wire, or on-disk store schema change; unsigned release and canary flows remain identical when signing is unconfigured).
- **SignPath OSS provenance:** All CI build jobs feeding SignPath MUST run on GitHub-hosted runners (never self-hosted); canary builds (`.github/workflows/ws-canary.yml`) stay unsigned and MUST preserve the exact 35-asset publish guard (`ws-canary.yml:497`).
- **Pre-approval honesty:** `SECURITY.md`, `README.md`, and `site/` MUST NOT claim shipped binaries are already signed by SignPath Foundation before approval and live signed releases; pair the required SignPath attribution sentence (`"Free code signing provided by SignPath.io, certificate by SignPath Foundation"`) with an explicit pre-approval / pending status disclaimer.
- **No upstream re-signing:** Upstream `pi.exe` and upstream Electron DLLs remain outside first-party signing scope.
- **Binding manuals to consult before editing:** `ai-docs/manuals/desktop-canary.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/testing.md`, and `ai-docs/manuals/shipped-surface-boundary.md` (if any shipped text changes).

## Phases

### Phase 1: Windows PE metadata hygiene, opt-in SignPath CI signing seam, and public policy sync

1. **NSIS & PE metadata cleanup:**
   - Normalize `agents-plugin-tool/desktop/installer/bridge.nsi` `VERSIONINFO` (`CompanyName` `"Werkschaft"` to match `ws-mcp.exe` and `werkschaft-desktop.exe`, and add `InternalName` / `OriginalFilename`).
   - Apply the settled `(10457)` scope for `werkschaft-speech.node` `VERSIONINFO` stamping/signing and NSIS `uninstall.exe` (`!uninstfinalize` hook).
2. **Opt-in Authenticode CI signing seam with verified byte-mutation order:**
   - Refactor the release pipeline boundary across `agents-plugin-tool/scripts/build-release-assets.sh`, `.github/workflows/ws-mcp-release.yml`, `.github/workflows/werkschaft-tauri-build.yml`, and `agents-plugin-tool/desktop/scripts/package.cjs` / `package-win.cjs` so an opt-in Authenticode signing step (configured for `signpath/github-action-submit-signing-request@v3` when `(10458)` is confirmed) sits strictly **between** `VERSIONINFO` stamping and `.metadata.json` / `SHA256SUMS` generation for `ws-mcp-windows-*.exe`, and strictly **before** NSIS/MSI/portable packaging (for inner binaries) and Minisign `.sig` / `Werkschaft-SHA256SUMS` generation (for outer installers).
   - Ensure that when SignPath secrets/configuration are absent, all release and canary workflows run cleanly as a no-op with an explicit notice and zero artifact-count regressions (`ws-canary.yml` 35-asset guard preserved).
3. **Public Code Signing Policy & application readiness sync:**
   - Audit and synchronize `SECURITY.md`, `README.md`, `site/index.html`, `site/i18n.js`, and `agents-plugin-tool/desktop/RELEASE.md` against SignPath Foundation's policy requirements: exact attribution sentence paired with honest pre-approval status disclaimer, exact signed/excluded artifact list matching `(10457)` and `(1840)=a`, GitHub-hosted runner provenance, `@kang-sw` solo-maintainer role + MFA + manual-approval disclosure, and a SignPath submission checklist in `desktop/RELEASE.md`.
4. **Deferred / out of scope for Phase 1:**
   - Submitting the SignPath Foundation application, provisioning live `SIGNPATH_API_TOKEN` / `SIGNPATH_ORGANIZATION_ID` secrets, purchasing Certum Cloud, or running clean Windows 11 SAC / AhnLab V3 acceptance on live signed binaries (deferred until SignPath approval after star/community growth).
5. **Verification boundary:**
   - Automated unit/integration tests covering the signing-order pipeline seam (simulating PE byte mutation between `VERSIONINFO` and `.metadata.json` / `SHA256SUMS` regeneration, confirming `binary_sha256` and `daemon-selection.cjs` hash verification stay in sync).
   - Workflow YAML validation and verification that unsigned mode preserves existing asset names/counts (including `ws-canary.yml` 35-asset check) and `VERSIONINFO` assertions.
