---
title: "Electron 0.55 전환 및 develop 기반 브랜치 통합"
related:
  261201-feat-ws-cross-platform-packaging-and-launch-surface: dependent packaging and public launch surface
---

# Electron 0.55 Cutover and track/electron Reconciliation

## Background

The owner has settled the v0.55.0 desktop direction. v0.54.2 has shipped
(the v0.54.2 tag exists), ending the 0.54.x Tauri freeze. Electron becomes the
active desktop shell for 0.55+. Reconcile the Electron work onto the unified
0.55 develop line before implementing cross-platform packaging.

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
- Electron is the active 0.55+ build, release and dev-rebuild shell. Retire
  Tauri from those active paths, retaining legacy updater compatibility where
  needed for installed users. A historical filename is not an active Tauri
  dependency: the Electron branch deliberately retains
  .github/workflows/werkschaft-tauri-build.yml and
  werkschaft-tauri-update.json for existing callers.
- Compatibility verdict: T3 overall for the 0.54-to-0.55 daemon connection
  boundary, explicitly authorized by the owner's v0.55 cutover instruction.
  At develop 16f133f0f, agents-plugin-tool/internal/wsdashboard/proxy.go:259-262,
  281-284 reads protocol/minor and refuses mismatches before handler access.
  No shared-store write occurs in that refusal; reopening data cannot restore
  an old connection. Recovery requires a matching updated plugin and session.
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

Preserve develop-only work including daemon replacement fixes 375e4edb6,
6d3088250 and 33fa9a42f; canary bootstrap c40fb698c; companion persona/LAN
changes 1a4e77b72, 6b234b455, 9c278e0e7 and subsequent companion UI/Brain work;
wsflow unification a63339e3a, release authority fd21e6e5c, legacy package
resolution 23a328e07 and installer-state preservation 6a0eb74f9.
16f133f0f promotes the unified 0.55 line to develop. Preserve the complete
develop side, not merely this representative list. Re-run
git log origin/track/electron..develop and inspect conflicting behavior.

Before edits read matching AGENTS.md Implementation Conventions manuals:
shipped-surface-boundary.md, release-compatibility.md, performance.md,
wsflow-mirroring.md, skill-authoring.md and frontend-typescript.md when
their declared paths match. Shipped behavior must work downstream.
Choose persisted storage types before adding data and count file operations
per action under performance.md.

## Phases

### Phase 1: Reconcile Electron and activate the 0.55 shell

Bring the seven Electron commits onto current develop while retaining all
develop-only changes. Inspect agents-plugin-tool/desktop/ (Electron CJS,
native/speech, installer and scripts on the track; Rust Tauri shell on
develop), agents-plugin-tool/internal/wsruntimeupdate/ and
cmd/ws-mcp/runtime_fetch.go from the track. Preserve daemon selection,
canary, companion, wsflow manifests, launcher and installer contracts.

Update active build/release/rebuild entry points: .github/workflows/
werkschaft-tauri-build.yml, ws-mcp-ci.yml, ws-mcp-release.yml, ws-canary.yml
and pages.yml; desktop/package.json and scripts/package.cjs; tooling scripts
including scripts/dev.py and agents-plugin-tool/scripts/build-release-assets.sh.
Inspect actual rebuild delegation before changing it; do not infer behavior
from filenames. Retain compatible legacy feed/artifact names or update all
consumers without breaking installed updater URLs.

Verify with GOOS=windows go vet ./... from agents-plugin-tool; relevant Go
runtime-fetch and daemon replacement tests; npm test and npm run build:package
from desktop on supported native hosts; real Electron launch using
desktop/scripts/smoke-electron.cjs; native speech build/tests; and workflow
syntax plus release/canary artifact-contract validation. Exercise legacy
NSIS/MSI/app upgrade entry points, signed runtime fetch, runtime fallback and
shell capability bridge. Record evidence that develop fixes survive.
Do not implement the dependent ticket's portable/DMG/AppImage/public launch
expansion here.
