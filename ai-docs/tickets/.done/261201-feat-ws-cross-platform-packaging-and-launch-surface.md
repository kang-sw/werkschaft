---
title: "크로스플랫폼 데스크톱 패키징·런타임 업데이트 분리 및 GUI 앱 OSS 공개"
blocked-by: 261201-feat-ws-electron-055-cutover
related:
  261201-feat-ws-electron-055-cutover: prerequisite Electron reconciliation
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 1f8838e994131482
sage-review-completeness-reviewed: 1f8838e994131482
completed: 2026-12-02
---

# Cross-Platform Desktop Packaging, Runtime Updater Split and GUI App OSS Launch

## Background

After the prerequisite lands, ship one Werkschaft GUI desktop identity on
Windows x64, macOS arm64 and Linux x64. The owner-confirmed packaging,
updater-split, and GUI-only launch decisions ((31)=a, (32)=a, (33)=a, (35)=a,
(36)=a, (39)=a, (40), and (41)=a, itemized below) are settled; this ticket
captures implementation authority for v0.55.0.

At origin/track/electron b9c6ec10d, desktop/scripts/package.cjs:63-66 only
accepts darwin-arm64 and win32-x64. desktop/electron/update-feed.cjs:28-37
selects app/NSIS/MSI; update-install.cjs:44-71 has no portable/AppImage marker.
RuntimeManager already exists in desktop/electron/runtime-manager.cjs (pending 261201-feat-ws-electron-055-cutover).
Paths here are under agents-plugin-tool/ unless repository-relative otherwise.

The public site currently exposes older installation choices and v0.53.2
data in site/release-data.js. Inspect site/index.html, download.js,
release-data.js and i18n.js together, plus scripts/build-werkschaft-release-data.mjs
and .github/workflows/pages.yml, so generated data cannot restore stale links.

## Decisions

- (31)=a, (32)=a: Windows folder-ZIP portable artifact is
  Werkschaft-win32-x64-portable.zip with bundle-type=portable. On shell updates,
  use a detached in-place swapper after the running app releases files.
  Default data remains shared using `desktop/electron/identity.cjs` paths:
  `%USERPROFILE%\.cache\ws@...` and `%LOCALAPPDATA%\dev.werkschaft.desktop`
  (matching Tauri's `app_local_data_dir` identity, never Roaming `%APPDATA%`).
  Opt-in `portable-data/` enables full self-contained state; honor `WS_CACHE_HOME`.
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
  release. The update feed separately exposes `shellRevision` (omitting
  `shellVersion` per `(47)`). Existing users with unchanged `shellRevision`
  download zero Electron shell payloads, fetching only `ws-mcp-runtime` via
  RuntimeManager. When `shellRevision` differs, route installation by
  bundle-type: nsis, msi, portable, app or appimage. Protect runtime selection
  with `--shell-api` negotiation. Do not equate release tag changes with
  `shellRevision` changes.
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
- (45) [technical, auto-confirmed]: Presence of an existing `portable-data/`
  directory adjacent to the portable executable (`werkschaft-desktop.exe`)
  activates self-contained portable mode (routing both Electron `userData` and
  default ws cache under `portable-data/`). An explicit `WS_CACHE_HOME`
  environment variable always takes precedence over `portable-data/` for the
  ws cache root. Rejected: auto-creating `portable-data/` on first run (breaks
  shared-default behavior) or letting `portable-data/` override explicit
  `WS_CACHE_HOME` (breaks isolated test/CI runs and user overrides).
- (46) [technical, auto-confirmed]: Run native Electron builds, unit tests, and
  launch smoke locally on the active development host OS (e.g., macOS arm64 or
  Windows x64), and verify all three target OSes (Windows x64, macOS arm64,
  Linux x64) through the CI workflow matrix (native build, packaging,
  artifact-contract/signature verification, and headless/native launch smoke)
  before closing Phase 2. Rejected: requiring a single developer workstation to
  execute all three native OSes locally prior to CI.
- (47) [technical, confirmed]: `shellRevision` is a deterministic 16-char
  lowercase hex `sha256` content fingerprint computed over the sorted manifest
  of all shell-only source inputs under `agents-plugin-tool/desktop/` —
  explicitly including `desktop/package.json`, `desktop/package-lock.json` and
  its pinned Electron version, and `desktop/native/speech/` (plus an optional
  explicit salt file for intentional forced shell refreshes), while excluding
  bundled daemon/runtime staging and build outputs. Embed it at build time in
  packaged `package.json` as `werkschaft.shellRevision` and publish it
  additively at the top level of `werkschaft-tauri-update.json` alongside legacy
  `version` (kept equal to the release tag for 0.54 Tauri and prior-version
  updater compatibility). Compare by equality
  (`feed.shellRevision !== installed.shellRevision`) after channel/SemVer
  eligibility selects the target release: matching `shellRevision` downloads
  zero shell archives and delegates to `RuntimeManager`, while any differing
  `shellRevision` (including `stable-return` rollbacks) downloads the matching
  `bundle-type` shell payload. Omit `shellVersion` — expose only `shellRevision`
  alongside legacy `version` to avoid redundant/ambiguous dual version metadata.
  Rejected: hashing the final shell archive (changes on every release because
  fresh `ws-mcp` is bundled inside, defeating zero-download runtime-only
  updates), a manual monotonic integer counter (risks silent missed shell
  updates when shell code changes without a manual bump), and exposing a
  separate `shellVersion` field alongside `version` and `shellRevision`.
- Mandatory upgrade-continuity invariant (owner directive `(48)=a`, 2026-12-01):
  Upgrading from any prior shipped `0.51.x–0.54.x` Tauri build using
  `werkschaft-tauri-update.json` or any prior 0.55+ Electron build to 0.55+
  Electron must remain seamless and unbroken end-to-end, and installing/
  launching over pre-existing `userData`/profile/cache directories from earlier
  `0.50.x` pre-`efb1935f9` legacy Electron installs (whose old
  `Werkschaft-desktop-SHA256SUMS` asset was already retired on `develop` in
  `efb1935f9`) or Tauri installs must never wedge. Legacy
  `werkschaft-tauri-update.json` fields (`version`, platform bundle/installer
  entries, signatures) stay readable by `0.51.x–0.54.x` updaters, upgrade
  handoff/install/launch succeeds cleanly, and runtime/daemon/session/ticket
  data remains intact.

### Compatibility verdict

T0 for additive feed fields and artifact/marker additions against both the
prerequisite Electron reader and installed 0.54 Tauri updaters, provided legacy
version/platform/signature fields remain intact. Evidence at b9c6ec10d:
desktop/electron/update-feed.cjs:153-158,327-342 reads selected platform and
version properties without rewriting the manifest; update-install.cjs:51-71
reads markers, returning no updater for unknown layouts rather than writing
state. Evidence at develop: agents-plugin-tool/desktop/src/updates/feed.rs:72-81
resolves only `darwin-aarch64`, `windows-x86_64-nsis`, and `windows-x86_64-msi`,
and lines 312-313 require `manifest["version"]` to equal the release version.
New `linux`, `portable`, and `appimage` entries must be published under their
own distinct platform keys and never placed under those legacy keys. Thus an
older shell may continue its old release-version shell-download behavior; zero
shell downloads is the new reader's contract. New reopen sees the published
fields and retained install data, with no reconstruction needed. Do not replace
the old feed contract with shellRevision-only data.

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

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)

The prerequisite must land first. Uphold the mandatory upgrade-continuity
invariant `(48)=a`: upgrading from any prior shipped `0.51.x–0.54.x` Tauri
build (`werkschaft-tauri-update.json` updater line) or any prior 0.55+ Electron
build to 0.55+ Electron, and installing/launching over pre-existing `userData`/
profile/cache directories from earlier `0.50.x` pre-`efb1935f9` legacy Electron
installs (whose `Werkschaft-desktop-SHA256SUMS` asset was already retired on
`develop` in `efb1935f9`), must remain unbroken end-to-end (legacy
`werkschaft-tauri-update.json` fields/platform entries/signatures remain
readable by `0.51.x–0.54.x` updaters, upgrade handoff/install/launch never
wedges on pre-existing `userData`/Tauri profiles/cache directories, and
runtime/daemon/session/ticket data stays intact). Follow
release-compatibility.md and all matching path-scoped manuals from AGENTS.md,
including performance.md storage types/file-operation budget,
shipped-surface-boundary.md, frontend-typescript.md for generated frontend
paths, and wsflow-mirroring.md for package changes. Retain signature/checksum
verification, last-known-good fallback and rollback behavior. Keep secrets
outside published artifacts. Code-signing status and updater integrity
signatures are distinct facts.

## Prior Decisions

- 70c3305fb (2026-12-01, commit): "Capture owner-confirmed packaging and launch decisions with source-backed compatibility boundaries; defer implementation and promotion." — bearing: supports
- 16f133f0f (2026-12-01, commit): "Owner approved (2024)=a to promote track/0.55 into develop now that v0.54.2 has shipped independently from frozen release/0.54.2." — bearing: constrains
- efb1935f9 (2026-11-25, commit): "preserve assembler CLI, payload filenames, platform metadata, digests and version-bound signatures." — bearing: constrains
- 64fd7ebf6 (2026-11-21, commit): "Staging under the desktop crate also covers runners with TEMP on a different drive. Bundle destinations and the release workflow are unaffected." — bearing: constrains
- 1afd11840 (2026-11-21, commit): "Reuse the existing package validator and staging copy, check native architecture and embedded inventory" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/desktop/, site/, README.md, .github/workflows/ |
| scope.surface | public-interface | Published update feeds, bundle markers, artifacts and GUI onboarding change. |
| scope.new_public_symbol | yes | `shellRevision` top-level feed field (`werkschaft.shellRevision` in packaged `package.json`); `portable` and `appimage` marker values. |
| scope.new_type_contract | yes | Shell revision selection and bundle-type dispatch extend the updater contract. |
| scope.test_surface | existing | b9c6ec10d: agents-plugin-tool/desktop/test/update-feed.test.cjs, runtime-manager.test.cjs, package-win.test.cjs; prerequisite not landed. |
| complexity.reuse_points | confirmed | Read RuntimeManager, update-feed.cjs and update-install.cjs at b9c6ec10d; site/download.js consumes release-data.js. |
| complexity.side_effect_risk | high | Detached executable swaps and runtime installation must retain user data and rollback state. |
| risk.correctness | high | Revision comparison must prevent shell downloads while preserving legacy feed integrity and fallback. |
| risk.fit | high | Three native bundle formats extend an unlanded Electron baseline and release/site contracts. |
| risk.test | high | Native install, locked-file swap and launch acceptance are required on three OSes. |
| risk.security_or_contract | high | Signed runtime/feed verification, API refusal and installer identity cross version boundaries. |

## Phases

### Phase 1: Split shell and runtime update selection

Build on the prerequisite's RuntimeManager, update-feed.cjs, shell-updater.cjs,
update-install.cjs and desktop/scripts/runtime-manifest.cjs/runtime-archive.cjs
(b9c6ec10d: agents-plugin-tool/desktop/scripts/runtime-manifest.cjs,
agents-plugin-tool/desktop/scripts/runtime-archive.cjs; pending 261201-feat-ws-electron-055-cutover).
Implement the `(47)` `shellRevision` contract: compute the deterministic 16-char
sha256 fingerprint over all shell-only source inputs under
`agents-plugin-tool/desktop/` (explicitly including `desktop/package.json`,
`desktop/package-lock.json`/pinned Electron version, and `desktop/native/speech/`
plus optional explicit salt file, while excluding bundled daemon/runtime staging
and build outputs), embed it in packaged `package.json` as
`werkschaft.shellRevision`, publish it additively at the top level of
`werkschaft-tauri-update.json` (omitting `shellVersion` and keeping legacy
`version`, platform entries, and signatures intact for 0.54 Tauri and
prior-version updaters), and compare by equality
(`feed.shellRevision !== installed.shellRevision`) after channel/SemVer
eligibility selects a target release. Rebuild shell archives on every release
even when `shellRevision` is unchanged. Keep latest-release first installs
current and route existing installs to runtime-only downloads when their
`shellRevision` matches.

Verify deterministic `shellRevision` invariance when only `ws-mcp` changes and
fingerprint change when shell-only sources — including an Electron version bump
in `package.json`/`package-lock.json`, a `native/speech/` change, or an explicit
salt — change; verify repeated release tags with identical `shellRevision` cause
zero shell archive requests and download only the signed runtime; verify
differing `shellRevision` (including `stable-return` rollbacks) selects the
correct `bundle-type` updater. Test `--shell-api` refusal before install,
signature/checksum failures, restart/apply, fallback and rollback, legacy feed
consumers (0.54 Tauri and pre-`shellRevision` Electron), and seamless
non-wedging upgrades from prior shipped desktop versions preserving
runtime/daemon/session/ticket data per `(48)=a`. Run desktop npm test,
relevant Go runtime-update tests and GOOS=windows go vet ./... from
agents-plugin-tool.

### Result (8d3831ec9) - 2026-12-02

- Implemented in 3e813fd8a, integrated through 8d3831ec9: deterministic
  16-character shellRevision over sorted shell inputs, including pinned
  Electron/lock/native speech and optional salt, with release-version stamps
  normalized and bundled runtime/build outputs excluded. Packaged metadata and
  feeds carry the additive revision; legacy version/platform/signature fields
  remain intact and shellVersion is omitted.
- Eligible equal-revision updates discard cached shell stages and select the
  exact signed runtime tag/channel through RuntimeManager. Missing revisions
  retain legacy shell selection; differing revisions retain bundle dispatch.
  Stable-return preserves incumbent lifecycle refusal and retryable pending
  state. API/target refusal cannot report a false successful apply.
- Compatibility reconfirmed by independent source/history review: T0 against
  v0.54.2:agents-plugin-tool/desktop/src/updates/feed.rs:64-87,323 and current
  desktop/electron/update-feed.cjs:31-37,333-335. The authorized existing T3
  min_shell_api boundary remains in internal/wsruntimeupdate/manifest.go:55-76,
  fetch.go:194-203 and desktop/electron/runtime-manager.cjs:391-443. No shared
  store schema changed; canonical manifest authority remains 0.54.1, with
  release stamping reserved for /lead-ship.
- Verification: focused updater suite 154/154; final integrated desktop npm
  test 555 passed, zero failures, two expected skips (557 total). Signed
  ShellUpdater/RuntimeManager integration exercised two successive tags, two
  runtime archive downloads, zero shell payload GETs and both applies, using
  real signed generators/verifiers with the native subprocess boundary
  injected. Signature/checksum, legacy selection, LKG/quarantine/rollback,
  dismissed pending and shell-API refusal regressions passed.
- Native Go verification from agents-plugin-tool passed with WS_MCP_NAMESPACE
  unset: go test -count=1 ./internal/wsruntimeupdate; go test -count=1
  ./cmd/ws-mcp -run 'Test(RuntimeFetch|HostedRuntimeUsageListsFetch)'; and
  GOOS=windows go vet ./... (no diagnostics). Full command outputs were read
  by the verification delegate.
- Performance: equality checks perform zero filesystem operations; startup
  package-config reads decreased from two to one. The Phase 1 source-hash
  measurement fixture at 3e813fd8a performed 86 source reads, 12 existence
  checks and seven directory reads, without writes. Native Windows/Linux
  runtime execution was unavailable; Phase 2 records the authorized host
  substitution and acceptance limits.

### Phase 2: Package and update all supported desktop formats

Depends on Phase 1. Extend desktop/scripts/package.cjs, package-app.cjs,
package-win.cjs and package-mac.cjs plus installer/ and runtime archive
generation for portable ZIP, DMG and AppImage. These paths are present on the
Electron branch; add Linux support alongside them without assuming a current
Linux packager exists. Promote `desktop/electron/identity.cjs`'s Linux XDG
user-data path (`$XDG_DATA_HOME/dev.werkschaft.desktop` /
`~/.local/share/dev.werkschaft.desktop`) from development-only to a supported
release path, and degrade unsupported Linux native speech (`speech.v1`) and any
unavailable Linux tray integration cleanly through `__wsDesktopCaps` rather
than failing startup. Update .github/workflows/werkschaft-tauri-build.yml,
ws-mcp-release.yml and ws-canary.yml contracts and release verification.

Verify clean installs, shell updates, and upgrades from prior shipped desktop
versions (`0.51.x–0.54.x` Tauri NSIS/MSI/app, prior 0.55+ Electron builds, and
pre-existing `userData`/profile/cache directories from earlier `0.50.x`
pre-`efb1935f9` desktop installs, ensuring no wedging and intact
runtime/daemon/session/ticket data per `(48)=a`) for Windows NSIS/MSI/portable,
macOS DMG-to-app and .app.tar.gz updates, and Linux AppImage swaps. Cover
Windows locked-file handoff, default shared state
(`%LOCALAPPDATA%\dev.werkschaft.desktop` and `%USERPROFILE%\.cache\ws@...`) and
opt-in `portable-data/` or `WS_CACHE_HOME` precedence per (45), data retention,
failed swaps and recovery. Inspect VERSIONINFO in both Windows executables.
Confirm each tag includes fresh bundled ws-mcp, Linux independent runtime
archive/feed, signatures and checksums. Per (46), run native Electron builds,
tests, and launch smoke locally on the active development host OS and verify
all three OSes (Windows x64, macOS arm64, Linux x64) through the CI workflow
matrix plus workflow syntax and artifact-name/matrix checks before closing
Phase 2.

### Result (8d3831ec9) - 2026-12-02

- Landed portable/AppImage update handoffs and state/capability handling in
  4824484f7; packagers, PE metadata, CI, smoke and release contracts in
  ed28a1569 and 186d4c2aa. The shared NSIS/MSI source tree stays markerless;
  portable ZIP has one Werkschaft/ tree and its own portable marker. Detached
  bounded helpers preserve selected data, retain recovery copies and roll
  back failed swaps. AppImage updates use the actual APPIMAGE path.
- Existing adjacent portable-data activates self-contained state only for
  portable installs; explicit WS_CACHE_HOME retains precedence. Linux XDG
  state is supported, unavailable speech/tray capabilities degrade cleanly,
  and closing without a tray minimizes the accessible window. ZIP extraction
  validates bounds/CRC, file types, traversal and Windows path collisions.
- Every tag builds six desktop payloads (legacy app.tar.gz/setup.exe/MSI plus
  DMG/portable ZIP/AppImage), six signatures, legacy feed and
  Werkschaft-SHA256SUMS: 14 files. DMG is download-only; five updater platform
  keys preserve the three legacy identities. Three independent runtime
  archives plus manifest/signature/checksums total six runtime files; canary
  inventory is 33 assets. Three native OS CI legs perform package, integrity
  and launch checks. resolve-canary-version.py remains untouched.
- Windows VERSIONINFO is stamped before daemon metadata hashing and on the
  Electron build copy; all non-version resources are retained. resedit 3.1.1
  is pinned as a build dependency. Generic runtime metadata writing remains
  unchanged. Authorized on-contact test corrections were isolated in
  6ddc711d4 (inherited dynamic wsflow version assertion) and 2d9f4d42f
  (signing fixture omitted the newly required DMG).
- Verification: helper/state/capability suites 205 passed with one native
  Windows skip; packaging/revision/runtime suite 60/60, affected release/smoke
  7/7 and Mac fixtures 10/10. Python version tests 22/22, desktop Python
  checks 5/5 and 3/3, go test -count=1 ./internal/wsrsrc, four packaging
  workflow YAML parses, bash syntax and diff checks passed. Final full npm
  and Go/vet results are recorded in Phase 1; all outputs were fully read.
- Actual macOS ARM64 evaluation build used fresh bundled ws-mcp, native speech
  and Electron 45.3.2. Signed app.tar.gz and DMG built successfully; DMG
  checksum, mount, bundle/codesign checks and detach passed. Real mounted-DMG
  smoke passed all nine checks, including speech.v1, frozen capabilities,
  legacy profile/cache sentinels, genuine/tampered signatures, process cleanup
  and volume detachment. Standalone archive verification covered 863 entries
  and both payload signatures/digests. Source and actual Mac/Windows manifests
  agreed on shellRevision eca4901ee5fff87a.
- Actual Windows Go/Electron PE copies were stamped and inspected on macOS,
  with metadata generated after stamping. All 50 non-version Electron
  resources were byte-identical, original inputs stayed unchanged, and the
  181,767,161-byte portable ZIP passed production extraction, layout, marker,
  VERSIONINFO and bundled-daemon checks. Supporting helper fixtures measured
  13 portable filesystem calls and four AppImage calls; these are type-5
  staging artifacts, with no interactive polling or Windows AV timing claim.
- Evidence: /tmp/ws-packaging-261201/leaf2b-integration-186d4c2aa contains
  complete logs, verification scripts and native artifacts. Office Windows
  was offline and this host was macOS ARM64: live Windows installer/locked-file
  handoffs and historical-version manual upgrades, Linux AppImage build/launch,
  native CI execution and trusted platform signing were not performed. Real
  PE inputs had no certificate table, so stripping a real Authenticode
  certificate was not exercised. Authorized macOS cross-checks and tested CI
  contracts substitute for those native-only steps; no live acceptance is
  claimed.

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

### Result (8d3831ec9) - 2026-12-02

- Implemented in 8d3831ec9: GUI-only primary onboarding across the three OS
  selectors, Windows setup primary with portable/MSI secondary, macOS DMG and
  Linux AppImage. README retains plugin/CLI functionality below desktop
  onboarding. Generator and frontend consume one Latest snapshot, without
  per-asset older-release fallback or stale v0.53.2 hardcoding; static no-JS
  content points to GitHub Latest instead of duplicating versioned URLs.
- Regenerated observed Latest v0.54.2, published 2026-12-01T13:11:31Z, using
  real asset names/sizes/API digests. That release has setup/MSI but no DMG,
  portable ZIP, AppImage or Werkschaft-SHA256SUMS. Missing choices are disabled
  until published; no future URLs/hashes or CLI/updater primary substitutes
  were fabricated. Native SHA256SUMS is never presented as desktop coverage.
- Added explicit Code Signing Policy and SignPath Foundation requirements
  links, truthful pending/unsigned Windows and unnotarized macOS disclosures,
  checksum guidance, CONTRIBUTING.md, issue forms and a PR template. Platform
  signing and Minisign updater integrity are distinct. Documentation received
  the ws:lead-audit-doc prose audit without changing established policy.
- Verification: node --test scripts/test-werkschaft-release-data.mjs passed
  9/9; regeneration from the observed release and --offline preservation
  passed. PLAYWRIGHT_MODULE=/tmp/ice-pw/node_modules/playwright/index.mjs
  node scripts/verify-werkschaft-site.mjs passed 26 rendered states: actual
  partial and future-complete release fixtures, 1440/390 widths, English and
  Korean, all OS selections, plus missing-data/no-JS. No console errors or
  page overflow occurred. Thirteen JS syntax checks, four YAML parses,
  HTML nesting/unique IDs, added CSS parsing, document links and diff checks
  passed. Live setup/MSI links returned HTTP 200; official SignPath terms
  were inspected. Full outputs were read by the implementation delegate.
- Visual inspection: parent inspected actual-desktop-en-win.png,
  actual-mobile-en-mac.png, actual-mobile-ko-lin.png, complete-fixture desktop
  and mobile Windows captures, and both full front pages under
  /tmp/ws-packaging-261201/site-verification. Labels, hierarchy, disabled
  choices and mobile wrapping were readable. results.json and 28 PNGs retain
  evidence. No approved visual reference was linked, so comparison is n/a.
- Independent code-review-lite by a fresh read-only reviewer covered
  a57c865d5..8d3831ec9 (seven commits, 83 files): clean, no Critical,
  Important or Minor findings. The complete artifact was read at
  /Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5e1c8ca/review-paths/590fce3a-01-findings.md.
  The reviewer independently checked source/tests/history; its read-only
  execution policy prevented rerunning suites. Existing passing verification
  was reused only while covered inputs remained unchanged.
- Remaining release-time limits: new GUI formats/checksum asset are absent
  from the currently published Latest release, native Windows/Linux and
  Actions/Pages execution remain unperformed as recorded above, and platform
  signing approval is unconfirmed. No release stamping, deployment, merge or
  push was performed; the implementation branch is retained for the lead.
