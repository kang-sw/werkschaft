---
title: "Electron 0.55 전환 및 develop 기반 브랜치 통합"
related:
  261201-feat-ws-cross-platform-packaging-and-launch-surface: dependent packaging and public launch surface
  261121-feat-werkschaft-tauri-shell-return: superseded Tauri adoption ((43)/whiteboard (47)=a)
  261122-feat-werkschaft-tray-notifications-full-quit: Phase 4 re-targeted to packaged Electron after cutover ((42)/whiteboard (46)=a)
  261127-feat-ws-plugin-marketplace-python-ipc: follow-up target redirection from retired desktop/src/python.rs to desktop/electron/identity.cjs
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 657c1fb53e3c379a
sage-review-completeness-reviewed: 657c1fb53e3c379a
completed: 2026-12-01
---

# Electron 0.55 Cutover and track/electron Reconciliation

## Background

The owner settled the v0.55.0 Electron desktop cutover (whiteboard `(47)=a`,
2026-12-01), superseding Tauri adoption. v0.54.2 has shipped (the v0.54.2 tag
exists), ending the 0.54.x Tauri freeze. Electron becomes the active desktop
shell for 0.55+. Reconcile the Electron work onto the unified 0.55 develop line
before implementing cross-platform packaging.

Evidence snapshot (2026-12-01):
- develop: 16f133f0fa6ebabef1f741f4e8c0eea729899e4c.
- origin/track/electron: b9c6ec10dd54f4a4ecd47fd112a29e4bd6b7a135.
- Merge base: 78c13beed26790ad251f9dd2b058e723599ee2a2.
- git diff --stat develop...origin/track/electron: 241 files changed,
  28,127 insertions, 27,036 deletions.
- Direct endpoint comparison (develop to origin/track/electron): 2,229 files
  changed, 82,460 insertions, 221,200 deletions. This includes develop-only
  changes and is not a patch to apply wholesale.

The complete Electron-only commit sequence from git log
develop..origin/track/electron, oldest first:
1. 1c53561bf: minisign-verified runtime fetch.
2. e17c28b48: __wsDesktopCaps helper and runtime-update notice.
3. dceacb0ed: thin Electron shell (E1).
4. e1b021645: packaging, bridge NSIS/MSI, runtime manifest (E2).
5. ca21deb37: napi-rs native speech addon and Electron CI cutover.
6. 6bdf4e745: real Electron launch smoke and packaging fixes.
7. b9c6ec10d: pure-JS BLAKE2b, SemVer precedence and review hardening.

## Decisions

- Reconcile onto develop; preserve all post-base develop behavior. Do not
  replace develop with the old track tree. Merge/cherry-pick mechanics are an
  implementation choice; the resulting behavior and history must be reviewable.
- (43) [policy, owner-confirmed as whiteboard (47)=a, 2026-12-01]: Electron is
  the active 0.55+ build, release and dev-rebuild shell, retiring Tauri from
  those active paths while retaining legacy updater compatibility for installed
  users. `supersedes 261121-feat-werkschaft-tauri-shell-return (1aace4c5e,
  (2140)=b) and 261122-feat-werkschaft-tray-notifications-full-quit ((2093)=a):
  owner-confirmed v0.55 Electron cutover and T3 daemon minor-boundary
  authorization (whiteboard (47)=a, 2026-12-01).` A historical filename is not
  an active Tauri dependency: the Electron branch deliberately retains
  .github/workflows/werkschaft-tauri-build.yml and
  werkschaft-tauri-update.json for existing callers. Rejected: keeping Tauri
  active and pausing/re-scoping this cutover.
- (42) [policy, owner-confirmed as whiteboard (46)=a, 2026-12-01]: Re-target
  `ready/261122-feat-werkschaft-tray-notifications-full-quit` Phase 4 to
  packaged Electron verification (superseding `(2093)=a` in `261122` once this
  cutover lands, verifying Electron tray, full-quit `/shutdown/all`, and
  `notify.cjs` parity against `261122` Phases 1–3 on packaged macOS and Windows
  builds). The lead updates `261122` Phase 4 (and `261127` Phase 1's retired
  `python.rs` target) upon cutover merge so subsequent workers never execute
  against retired Tauri targets. Rejected: dropping `261122` Phase 4 outright,
  or blocking cutover to verify the retired Tauri shell.
- (44) [policy, owner-confirmed as whiteboard (48)=a, 2026-12-01]: Do not
  migrate dashboard browser-profile storage (`localStorage`/IndexedDB unsent
  drafts and browser-local UI state) when moving from 0.54 Tauri to 0.55
  Electron. Retain Tauri's WebView2/WKWebView browser profile untouched on disk
  for rollback (Electron keeps Chromium `sessionData` in
  `join(userData, 'electron')` per `desktop/electron/identity.cjs`) and
  document/warn users in release notes (and update prompt where feasible) that
  unsent drafts and browser-local UI state do not transfer across the
  Tauri-to-Electron shell switch (mirroring `261121` `(2066)=a`/`(2069)=b`;
  overall compatibility ceiling remains T3). Rejected: cross-engine
  WebView2/WKWebView-to-Chromium storage migration, or silently dropping without
  warning.
- Mandatory upgrade-continuity invariant (owner directive `(48)=a`, 2026-12-01):
  Upgrading from any prior shipped Tauri release (`0.51.x–0.54.x` using
  `werkschaft-tauri-update.json` for `darwin-aarch64`, `windows-x86_64-nsis`,
  `windows-x86_64-msi`) to 0.55 Electron must remain seamless and unbroken
  end-to-end, and installing/launching over pre-existing `userData`/profile/
  cache directories from earlier `0.50.x` pre-`efb1935f9` legacy Electron
  installs (whose old `Werkschaft-desktop-SHA256SUMS` feed asset was already
  retired on `develop` in `efb1935f9`) or Tauri installs must never wedge.
  Legacy `werkschaft-tauri-update.json` fields (`version`, platform bundle/
  installer entries, signatures) stay readable by `0.51.x–0.54.x` updaters,
  upgrade handoff/install/launch succeeds cleanly, and runtime/daemon/session/
  ticket data remains intact.
- Compatibility verdict: T3 overall for the 0.54-to-0.55 daemon connection
  boundary, explicitly authorized by the owner (whiteboard `(47)=a`,
  2026-12-01). At develop 16f133f0f,
  agents-plugin-tool/internal/wsdashboard/proxy.go:259-262, 281-284 reads
  protocol/minor and refuses mismatches before handler access. No shared-store
  write occurs in that refusal; reopening data cannot restore an old connection.
  Recovery requires a matching updated plugin and session. Browser-profile
  non-migration under `(44)/(48)=a` keeps Tauri's WebView2/WKWebView profile
  untouched on disk so reinstalling 0.54 Tauri reopens it intact.
- Shell transport continuity itself is T0 when the existing signed feed and
  assets remain usable: at b9c6ec10d,
  agents-plugin-tool/desktop/electron/update-feed.cjs:28-37 retains app/NSIS/MSI
  asset selection; update-install.cjs:29-71 reads legacy MSI registry/NSIS
  layouts and bundle markers without rewriting them. shell-updater.cjs:287-295
  applies app swaps or Windows installers. At develop 16f133f0f,
  desktop/src/updates/feed.rs:312-313 requires the release manifest version.
  Preserve that version binding, signatures and old feed URL. Reopening the
  new shell reads the retained install identity; no unknown-field recovery is
  claimed. The highest affected tier remains T3, not a T2 migration claim.
- Package and updater expansion belongs to the dependent ticket.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)

Preserve develop-only work including daemon replacement fixes 375e4edb6,
6d3088250 and 33fa9a42f; canary bootstrap c40fb698c; companion persona/LAN
changes 1a4e77b72, 6b234b455, 9c278e0e7 and subsequent companion UI/Brain work;
wsflow unification a63339e3a, release authority fd21e6e5c, legacy package
resolution 23a328e07 and installer-state preservation 6a0eb74f9.
16f133f0f promotes the unified 0.55 line to develop. Preserve the complete
develop side, not merely this representative list. Re-run
git log origin/track/electron..develop and inspect conflicting behavior.

Because Tauri is retired from active 0.55+ builds, preserving daemon replacement
fixes 33fa9a42f and 6d3088250 (merged in 375e4edb6) requires porting their
shell-side Rust behaviors (`desktop/src/daemon.rs`, `daemon_package.rs`,
`endpoint.rs`, `updates.rs`) into the matching Electron modules
(`desktop/electron/daemon-lifecycle.cjs`, `daemon-version.cjs`,
`daemon-package.cjs`, `daemon-endpoint.cjs`, `shell-updater.cjs`), not merely
leaving the retired Rust files intact.

Retiring `desktop/src/python.rs` moves the Windows `pythonAvailable` stub
(`if (platform === 'win32') return Promise.resolve(true)`) targeted by ready
ticket `261127-feat-ws-plugin-marketplace-python-ipc` Phase 1 into
`agents-plugin-tool/desktop/electron/identity.cjs`. Keep the Windows Python
detection change itself scoped to `261127`; the lead updates `261127` Phase 1
(alongside `261122` Phase 4 per `(42)`) upon cutover merge.

Uphold the mandatory upgrade-continuity invariant `(48)=a`: upgrading from any
prior shipped `0.51.x–0.54.x` Tauri build (`werkschaft-tauri-update.json`
updater line) to 0.55 Electron, or installing/launching over pre-existing
`userData`/profile/cache directories from earlier `0.50.x` pre-`efb1935f9`
legacy Electron installs (whose `Werkschaft-desktop-SHA256SUMS` asset was
already retired on `develop` in `efb1935f9`), must remain unbroken end-to-end
(legacy `werkschaft-tauri-update.json` fields/platform entries/signatures
remain readable by `0.51.x–0.54.x` updaters, upgrade handoff/install/launch
never wedges on pre-existing `userData`/Tauri profiles/cache directories,
Tauri's WebView2/WKWebView profile stays untouched on disk for rollback, and
runtime/daemon/session/ticket data remains intact).

Before edits read matching AGENTS.md Implementation Conventions manuals:
shipped-surface-boundary.md, release-compatibility.md, performance.md,
wsflow-mirroring.md, skill-authoring.md and frontend-typescript.md when
their declared paths match. Shipped behavior must work downstream.
Choose persisted storage types before adding data and count file operations
per action under performance.md.

## Prior Decisions

- 261121-feat-werkschaft-tauri-shell-return (2026-11-22, Result 1aace4c5e): "The owner adopted the Tauri shell ((2140)=b)... Retirement or deletion of agents-plugin-tool/desktop-electron/, and removal of shipped functionality, require a separate owner decision." — bearing: superseded by (43)/whiteboard (47)=a (2026-12-01)
- 261122-feat-werkschaft-tray-notifications-full-quit (2026-11-22, Decisions): "(2093)=a: Implement this feature for Tauri only; Electron is slated for retirement and is not updated." — bearing: superseded by (42)/whiteboard (46)=a and (43)/whiteboard (47)=a (2026-12-01)
- 16f133f0f (2026-12-01, commit): "Owner approved (2024)=a to promote track/0.55 into develop now that v0.54.2 has shipped independently from frozen release/0.54.2." — bearing: supports
- a63339e3a (2026-12-01, commit): "Owner (1860)=a and (1897)=a isolate 0.55 minor-line package unification on track/0.55 before batch promotion to develop." — bearing: constrains
- 0f2d5752d (2026-12-01, commit): "Keep develop's per-entry cancel journal and prepareCancelLeave/leave architecture. Its cold-boot initialization, reset/boot gate, row/epoch checks, draftReady rejection handling, and durable bounded l" — bearing: constrains
- 89deb6f77 (2026-11-24, commit): "A durable process has no launcher PID. Only a token-resolved in-daemon binding can satisfy the proxy with a zero PID." — bearing: constrains
- 70d1487bf (2026-11-21, commit): "Reuse the Electron Settings status contract through a main-frame-only platform bridge. The dashboard can mount its controls when the bridge arrives and the renderer has zero Tauri IPC permissions." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/desktop/, agents-plugin-tool/internal/wsruntimeupdate/, .github/workflows/, scripts/dev.py |
| scope.surface | cross-module | Electron capability bridge, daemon runtime fetch, release feeds and installed updater contracts |
| scope.new_public_symbol | yes | __wsDesktopCaps helper imported by e17c28b48 from the Electron track |
| scope.new_type_contract | yes | signed runtime manifest and shell capability bridge introduced by the seven track commits |
| scope.test_surface | existing | b9c6ec10d: agents-plugin-tool/cmd/ws-mcp/runtime_fetch_test.go, internal/wsruntimeupdate/fetch_test.go, desktop/test/ and native/speech/src/tests.rs |
| complexity.reuse_points | confirmed | Read b9c6ec10d desktop/electron/update-feed.cjs, update-install.cjs and shell-updater.cjs; preserve updater dispatch |
| complexity.side_effect_risk | high | Installer execution, app replacement, signed runtime download and daemon replacement cross process boundaries |
| risk.correctness | high | Seven divergent commits must retain all develop changes and installed updater compatibility |
| risk.fit | high | Downstream shell cutover spans packaging, daemon, native speech and release workflows |
| risk.test | high | Native Windows/macOS launch, speech and legacy installer upgrade require supported host verification |
| risk.security_or_contract | high | Signature verification, native capability bridge and T3 daemon minor boundary |

## Phases

### Phase 1: Reconcile Electron and activate the 0.55 shell

Bring the seven Electron commits onto current develop while retaining all
develop-only changes. Inspect agents-plugin-tool/desktop/ (Electron CJS,
native/speech, installer and scripts on the track; Rust Tauri shell on
develop), agents-plugin-tool/internal/wsruntimeupdate/ and
agents-plugin-tool/cmd/ws-mcp/runtime_fetch.go from the track
(agents-plugin-tool/cmd/ws-mcp/runtime_fetch.go at b9c6ec10d). Preserve daemon selection,
canary, companion, wsflow manifests, launcher and installer contracts.

Port develop's Tauri-shell daemon replacement fixes from 33fa9a42f and
6d3088250 (merged in 375e4edb6) into the Electron shell (`daemon-lifecycle.cjs`,
`daemon-version.cjs`, `daemon-package.cjs`, `daemon-endpoint.cjs`,
`shell-updater.cjs`): version-guarded pre-update daemon shutdown (query live
`/health` with bounded 2s timeout and skip `POST /shutdown` when the running
daemon is strictly newer under SemVer 2.0), preserving source binary `mtime`
across staging/keep so reopen retains `build_time`, SemVer 2.0 patch/prerelease
and equal-version `build_time` replacement parity with equal-content keep
suppression, aligned startup/shutdown wait budgets (`--start-wait 45s`, starter
timeout `140s`), and retrying replacement of a late-starting older daemon.

Update active build/release/rebuild entry points: .github/workflows/
werkschaft-tauri-build.yml, ws-mcp-ci.yml, ws-mcp-release.yml, ws-canary.yml
and pages.yml; desktop/package.json and scripts/package.cjs; tooling scripts
including scripts/dev.py and agents-plugin-tool/scripts/build-release-assets.sh.
Inspect actual rebuild delegation before changing it; do not infer behavior
from filenames. Retain compatible legacy feed/artifact names or update all
consumers without breaking installed updater URLs. Uphold the upgrade-continuity
invariant `(48)=a` so upgrading from any prior shipped `0.51.x–0.54.x` Tauri
build (or installing/launching over pre-existing `userData`/profile/cache
directories from earlier `0.50.x` pre-`efb1935f9` desktop installs) to 0.55
Electron never breaks or wedges, preserves runtime/daemon/session/ticket data,
leaves Tauri's WebView2/WKWebView browser profile untouched on disk for
rollback, and documents/warns about unsent drafts and browser-local UI state
per `(44)/(48)=a`. Confirm `desktop/electron/notify.cjs`
retains `261122` Phases 1–3 parity (`Showing` tag-while-shown, code-point/
surrogate safety, duplicate-free browser fallback) so `261122` Phase 4 can
re-target packaged Electron verification after cutover per `(42)/(46)=a`.

Verify with GOOS=windows go vet ./... from agents-plugin-tool; relevant Go
runtime-fetch and daemon replacement tests; npm test and npm run build:package
from desktop on supported native hosts (including Electron unit/integration
tests covering the ported 33fa9a42f/6d3088250 pre-drain version guard, staged
mtime preservation, SemVer/build_time comparison, wait budgets, late-starting
daemon replacement retry, `notify.cjs` parity, and non-wedging startup over
pre-existing Tauri `userData`/profiles/cache directories); real Electron launch
using desktop/scripts/smoke-electron.cjs; native speech build/tests; and
workflow syntax plus release/canary artifact-contract validation. Exercise
legacy NSIS/MSI/app upgrade entry points from prior installed versions (verifying
legacy `werkschaft-tauri-update.json` readability, clean upgrade handoff, intact
runtime/daemon/session/ticket data, and untouched Tauri browser profile), signed
runtime fetch, runtime fallback and shell capability bridge. Record evidence
that develop fixes survive. Do not implement the dependent ticket's
portable/DMG/AppImage/public launch expansion here.

### Result (3ee77ddf4) - 2026-12-01

Landed the Electron cutover on `impl/develop/oak-twins-cough`, based on
`c4dbfdc98`. Merge `4aa3ab98f` retains both the current develop base and
Electron tip `b9c6ec10d` as ancestors. Dashboard source assembly retains every
existing fragment and its order, adding desktop capabilities and runtime-update
notices; no frontend source was replaced.

Implementation and decisions:

- `043c7a245` ports develop's daemon replacement behavior into active Electron:
  full SemVer/build-time/content selection, 45s start and 140s starter budgets,
  bounded late-winner retry, live 2s health/version-guarded daemon-only pre-drain,
  staged executable mtime retention, notification tag/surrogate parity, and
  pre-existing profile/data sentinels.
- `4d8c7f07c` and `3ee77ddf4` preserve attempted/launched provenance through
  both successful connection returns and failed final identity checks.
  Failed launched updates quarantine and roll back to LKG; pre-launch refusals
  remain pending. Fresh version diagnostics apply only to an attempted
  older-daemon handoff, retaining crash diagnostics. Existing prerelease
  quarantine assertions were not weakened.
- `3cae913485` restores three concrete Windows continuity contracts: WiX reads
  the default registry value before the named InstallDir value (named wins),
  NSIS recreates MainBinaryName metadata, and MSI retains the product Start
  Menu subfolder and its scoped cleanup. Source checks cover all 12 stable
  v0.51.0–v0.54.2 tags and exact tauri-cli-v2.12.4 NSIS/WiX templates; installer
  invocation, feed, executable, UpgradeCode and bundle identities remain intact.
- `4dab69d74` reconciles Electron release/CI/build-slot entry points while
  retaining legacy updater/artifact names, develop CI/canary behavior and
  daemon-only `scripts/dev.py rerun daemon` dispatch. Release documentation
  warns that unsent Tauri drafts/browser-local state do not transfer; old
  WebView2/WKWebView profiles remain untouched for rollback.
- Canonical runtime/plugin/marketplace manifests and daemon version authority
  are unchanged. Verification uses the current 0.54.1-dev daemon contract;
  canonical 0.55.0 stamping belongs exclusively to lead-ship. The previously
  authorized T3 verdict is unchanged; installer parity restoration is T0.
- Executable staging remains a type-5 blob. Source-counted mtime preservation
  adds one stat and one utimes per copied binary; final provenance repairs add
  no I/O. Installer parity adds one registry lookup and one metadata write per
  installation and relocates existing folder cleanup. No Windows antivirus
  syscall trace was available.

Verification (full command outputs read):

- Desktop `npm test`: final exit 0 after `3ee77ddf4` (dot reporter, 505 cases;
  one optional Playwright case skipped). Focused runtime-manager tests: 27/27;
  installer source/mocked contracts: 22/22. `f7d9fda1b` removes an imported
  test's trailing blank line; full-range `git diff --check` passes.
- Fresh Go daemon build, metadata and daemon-input assembly, followed by
  `WERKSCHAFT_DAEMON_INPUT=/tmp/ws-electron-cutover/daemon-final npm run build:package -- --speech-addon native/speech/dist/darwin-arm64/werkschaft-speech.node`:
  passed after the final runtime fix. Packaged runtime-manager bytes equal the
  committed source. `codesign --verify --deep --strict`: passed.
- `node scripts/smoke-electron.cjs --app target/electron-darwin-arm64/Werkschaft.app --expect-feature speech.v1 --keep-temp`:
  final real Electron 45.3.2 smoke passed; dashboard reached, speech advertised,
  capabilities frozen, genuine signatures accepted and tampered signatures
  rejected, legacyDataIntact true, no fatal logs or leftover processes.
  Evidence: `/private/var/folders/qz/mxbhy9fs5zq_ymx5vr1_ztv80000gn/T/werkschaft-smoke-AmMEe4`.
- `node scripts/runtime-manifest-e2e.cjs --ws-mcp /tmp/ws-electron-cutover/ws-mcp-final`:
  passed again after the final fix: signed install, digest/version binding,
  shell acceptance, present/up-to-date reuse and tampered-signature refusal.
- `go test -count=1 -timeout 20m ./cmd/ws-mcp ./internal/wsruntimeupdate/... ./internal/wsdashboard/... ./internal/wsrsrc`
  with embedded-package/frontend checks enabled: cmd/ws-mcp (193s),
  wsruntimeupdate (3s) and wsrsrc (9s) passed; the broad dashboard suite failed
  only the 11 untouched baseline tests listed below. The printpubkey fixture
  helper also compiled successfully.
- Fresh focused dashboard run covering Desktop, RuntimeUpdate, Voice, Speech,
  ToastStack, TabLabelCount, PagesCarryTheToastStackAndTitleHost,
  DashboardAssetSourceAssembly, GeneratedAsset and RailNavigation: passed
  (2.608s). Separate exact `TestFilesDndClient`: passed (1.165s).
- `GOOS=windows go vet ./...`: passed. `node native/speech/build.cjs`: passed.
  `cargo test --locked --manifest-path native/speech/Cargo.toml --no-default-features`:
  15/15 passed. Python dev/frontend tests: 48 passed; build-slot tests: 5 passed.
  All five affected workflow YAML files parsed. These Go/native/Python/workflow
  inputs were unchanged by the final Electron-only repair, so their passing
  evidence remains applicable.

Independent one-pass code-review-lite covered `c4dbfdc98..f7d9fda1b`.
No Critical finding; its Important identity-recheck provenance finding was
fixed by `3ee77ddf4` with public quarantine/rollback and attach-only regression
tests, then integrated desktop/package/smoke checks passed. No second review
was dispatched, per lite allocation. Complete review artifact:
`/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@c0670dfb/review-paths/6fc306e4-01-findings.md`.

Unresolved baseline verification, explicitly retained under the lead's scope
steer:

- TestImageCapIsPerMessage expects stale "9 images" text; unchanged
  inbox_routes.go correctly returns 413 with "9 attachments".
- TestBoardFrameBands, TestBoardFramesMountLazily, TestBoardFrameHeightsBatch,
  TestBoardFramesMountPaced, TestBoardKeepsUnchangedEntryFrames,
  TestSearchKeyFromDocFrame, TestMockupFrameMountUnmountReuseAndSearch,
  TestRailKeyFromDocFrame and TestBoardEntryFrameBridgeStaysNarrow omit
  conversation-frame helpers or doc globals from their extracted-function VMs.
- TestShellPostLayout omits companionRelayGate from its VM.
- All failing fixtures and relevant frame/conversation/shell/attachment sources
  are byte-identical to `c4dbfdc98`; the frontend diff is empty. Static
  reconstruction of both assembled dashboard scripts confirms all 50 extracted
  functions and the frame message listener are identical. The cutover did not
  regress these inputs. No unrelated dashboard tests were edited or rerun
  against their known failures.
- Review Minor: installWindows reads injected env.SYSTEMROOT while
  registryKeyExists accepts SystemRoot too; real Windows process.env lookup is
  case-insensitive. Left unchanged as a harmless injected-environment discrepancy.

omitted: Native Windows launch/installer execution uses the explicitly authorized
Windows-vet/unit/mocked/source substitute because w5090 is offline. Optional
Playwright coverage was not enabled; real packaged Electron smoke ran.
The lite reviewer did not read every line of native speech, secondary Electron
modules/packaging scripts or Go hash/download/SemVer helpers; its artifact
records the exact sampling limits. No approved visual reference was linked.
Portable/DMG/AppImage/public-launch expansion remains in the dependent ticket;
the lead owns the related 261122/261127 target updates upon merge.
