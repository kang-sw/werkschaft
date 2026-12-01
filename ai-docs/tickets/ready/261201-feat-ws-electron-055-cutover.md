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
