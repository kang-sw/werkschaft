---
title: "크로스플랫폼 데스크톱 패키징·런타임 업데이트 분리 및 GUI 앱 OSS 공개"
blocked-by: 261201-feat-ws-electron-055-cutover
related:
  261201-feat-ws-electron-055-cutover: prerequisite Electron reconciliation
---

# Cross-Platform Desktop Packaging, Runtime Updater Split and GUI App OSS Launch

## Background

After the prerequisite lands, ship one Werkschaft GUI desktop identity on
Windows x64, macOS arm64 and Linux x64. The owner-confirmed choices
(31)=a–(36)=a, (39)=a, (40), and (41)=a are settled; this ticket captures
implementation authority for v0.55.0.

At origin/track/electron b9c6ec10d, desktop/scripts/package.cjs:63-66 only
accepts darwin-arm64 and win32-x64. desktop/electron/update-feed.cjs:28-37
selects app/NSIS/MSI; update-install.cjs:44-71 has no portable/AppImage marker.
RuntimeManager already exists in desktop/electron/runtime-manager.cjs.
Paths here are under agents-plugin-tool/ unless repository-relative otherwise.

The public site currently exposes older installation choices and v0.53.2
data in site/release-data.js. Inspect site/index.html, download.js,
release-data.js and i18n.js together, plus scripts/build-werkschaft-release-data.mjs
and .github/workflows/pages.yml, so generated data cannot restore stale links.

## Decisions

- (31)=a, (32)=a: Windows folder-ZIP portable artifact is
  Werkschaft-win32-x64-portable.zip with bundle-type=portable. On shell updates,
  use a detached in-place swapper after the running app releases files.
  Default data remains shared: %USERPROFILE%\.cache\ws@... and %APPDATA%.
  Opt-in portable-data/ enables full self-contained state; honor WS_CACHE_HOME.
  Preserve the selected data location during shell swaps. Add Windows PE
  VERSIONINFO metadata to both ws-mcp.exe and the Electron .exe.
- (33)=a: User-facing macOS artifact is Werkschaft-darwin-arm64.dmg.
  Continue publishing .app.tar.gz for the existing in-place updater,
  bundle-type=app. DMG is the first-install download, not the updater payload.
- (40): Linux x64 ships Werkschaft-linux-x64.AppImage with
  bundle-type=appimage and an in-place AppImage swapper. Publish independent
  ws-mcp-runtime-linux-amd64 runtime updates as well. Extend the desktop
  packager and release CI matrix.
- (35)=a, (36)=a: Every release tag uploads fresh shell archives containing the
  latest ws-mcp. New users install current software from a single GitHub Latest
  release. The update feed separately exposes shellRevision/shellVersion.
  Existing users with unchanged shellRevision download zero Electron shell
  payloads, fetching only ws-mcp-runtime via RuntimeManager. When shellRevision
  advances, route installation by bundle-type: nsis, msi, portable, app or
  appimage. Protect runtime selection with --shell-api negotiation.
  Do not equate release tag changes with shellRevision changes.
- (39)=a, (40), (41)=a: Public primary onboarding is GUI-app-only across three
  OSes. Windows setup.exe is primary, portable.zip and .msi secondary; macOS
  .dmg and Linux AppImage are primary for their OSes. Hide Claude plugin,
  install.sh and manual CLI installation from the public front page.
  Move those README paths below primary onboarding rather than deleting
  underlying functionality.
- README.md gains an explicit Code Signing Policy referencing SECURITY.md
  and SignPath Foundation requirements. Clearly disclose unsigned Windows
  SmartScreen and macOS Gatekeeper behavior and provide checksums. Do not claim
  signing approval or signed binaries before evidence exists.
  Add CONTRIBUTING.md, .github/ISSUE_TEMPLATE/ and
  .github/PULL_REQUEST_TEMPLATE.md for the OSS launch.

### Compatibility verdict

T0 for additive feed fields and artifact/marker additions against the
prerequisite Electron reader, provided legacy version/platform/signature
fields remain intact. Evidence at b9c6ec10d:
desktop/electron/update-feed.cjs:153-158,327-342 reads selected platform and
version properties without rewriting the manifest; update-install.cjs:51-71
reads markers, returning no updater for unknown layouts rather than writing
state. Thus an older shell may continue its old release-version shell-download
behavior; zero shell downloads is the new reader's contract. New reopen sees
the published fields and retained install data, with no reconstruction needed.
Do not replace the old feed contract with shellRevision-only data.

T3 for runtime refusal when min_shell_api exceeds --shell-api: at b9c6ec10d,
internal/wsruntimeupdate/manifest.go:11-19,55-75 reads schema/version/API;
fetch.go:194-196 refuses an incompatible runtime; desktop/electron/
runtime-manager.cjs:388-394 passes the shell API into fetch. The incompatible
runtime is not installed by that refusal; reopening cannot make it compatible,
and a shell update is required. The owner authorizes this boundary within
v0.55.0. The prerequisite's daemon minor boundary is also T3. Overall ceiling:
T3, minor release required; preserve readable old data, never T4. This verdict
does not authorize changing shared store schemas. Reconfirm source citations
against the reconciled implementation before release.

## Constraints

The prerequisite must land first. Follow release-compatibility.md and all
matching path-scoped manuals from AGENTS.md, including performance.md storage
types/file-operation budget, shipped-surface-boundary.md, frontend-typescript.md
for generated frontend paths, and wsflow-mirroring.md for package changes.
Retain signature/checksum verification, last-known-good fallback and rollback
behavior. Keep secrets outside published artifacts. Code-signing status and
updater integrity signatures are distinct facts.

## Phases

### Phase 1: Split shell and runtime update selection

Build on the prerequisite's RuntimeManager, update-feed.cjs, shell-updater.cjs,
update-install.cjs and scripts/runtime-manifest.cjs/runtime-archive.cjs.
Add separate shellRevision/shellVersion publication and installed-shell
comparison while preserving legacy feed fields. Rebuild shell archives on
every release even when the shell revision is unchanged. Keep latest-release
first installs current and route existing installs to runtime-only downloads
when their revision matches.

Verify repeated release tags with identical shellRevision cause zero shell
archive requests and download only the signed runtime; changed shellRevision
selects the correct bundle updater. Test --shell-api refusal before install,
signature/checksum failures, restart/apply, fallback and rollback, and legacy
feed consumers. Run desktop npm test, relevant Go runtime-update tests and
GOOS=windows go vet ./... from agents-plugin-tool.

### Phase 2: Package and update all supported desktop formats

Depends on Phase 1. Extend desktop/scripts/package.cjs, package-app.cjs,
package-win.cjs and package-mac.cjs plus installer/ and runtime archive
generation for portable ZIP, DMG and AppImage. These paths are present on the
Electron branch; add Linux support alongside them without assuming a current
Linux packager exists. Update .github/workflows/werkschaft-tauri-build.yml,
ws-mcp-release.yml and ws-canary.yml contracts and release verification.

Verify clean installs and shell updates for Windows NSIS/MSI/portable, macOS
DMG-to-app and .app.tar.gz updates, and Linux AppImage swaps. Cover Windows
locked-file handoff, default shared state and opt-in portable-data/ or
WS_CACHE_HOME, data retention, failed swaps and recovery. Inspect VERSIONINFO
in both Windows executables. Confirm each tag includes fresh bundled ws-mcp,
Linux independent runtime archive/feed, signatures and checksums. Run native
Electron builds/tests and launch smoke on all three OSes, with CI workflow
syntax and artifact-name/matrix checks.

### Phase 3: Publish the GUI desktop onboarding and OSS hygiene

Depends on Phase 2's artifact contract. Refresh repository-root README.md,
SECURITY.md as needed for policy consistency, site/index.html, site/download.js,
site/release-data.js and site/i18n.js and their release-data generator.
Remove stale v0.53.2 hardcoding. Present all three OS GUI downloads and Windows
primary/secondary hierarchy. Remove plugin/install.sh/manual CLI from the
front page and demote these in README. Add Code Signing Policy, unsigned
platform notices, checksum instructions, contribution guidance, issue forms
and PR template without inventing SignPath approval.

Verify localized front-page labels and links resolve to the same Latest
release's real asset names, including secondary Windows choices. Regenerate
release data and confirm no stale version is reintroduced. Review README
onboarding, policy links and OSS templates; inspect the rendered page on
desktop/mobile widths and all supported OS selections. Validate no primary
onboarding routes to Claude plugin, install.sh or manual CLI installation.
