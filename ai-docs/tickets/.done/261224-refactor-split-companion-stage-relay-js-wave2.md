---
title: Wave 2 컴패니언 스테이지·레이아웃·시그널·릴레이 JS 4종 기계적 분할
blocked-by:
  - 261224-refactor-split-dashboard-cards-tracker-rem-wave2
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-refactor-split-dashboard-cards-tracker-rem-wave2: prerequisite
  261210-feat-electron-ctrl-r-card-routing: "excludes dashboard-companion-messenger-control.js until 261210 lands/rebases (per 261127:79)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 3bb1f64c5afbc8b3
sage-review-completeness-reviewed: 3bb1f64c5afbc8b3
completed: 2026-12-24
---

# Wave 2 Mechanical Split: Companion Stage, Layout, Signals & Relay JS (`stage`, `stage-layout`, `stage-signals`, `relay`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), four unblocked oversized first-party Companion runtime scripts in `agents-plugin-tool/internal/wsdashboard/assets/` exceed `35 KiB` (`35,840 B`) at baseline `HEAD` (`6a3d4c70c880`), are all LF-only (0 CR bytes), are exclusively single-axis `""`-joined bundles (`pages_script_map.go:42-57,197-200`, `script_bundles.go:163,178` join `companionScriptFiles` with `""`; 0 filename literals for these 4 files in `companion_rig_studio.go`, `script_bundles.go`, or `frame_assets.go`), and split cleanly at top-level function boundaries inside their enclosing wrapper/fragment:

1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage.js` (`55,826 B`, `1,296` lines, 0 CR bytes; IIFE `(function (C) { ... })(window.WsCompanion);` in `companionScriptFiles` at `pages.go:298`, joined with `""`; `allowlist.tsv:64` `raf`/`debt` `mount.schedule` at `L1073..1095`, `:65` `raf`/`debt` `mount.schedule.S.idleTimer` at `L1083..1094`, `:191` `scroll-listener`/`debt` `mount.bindScrollMotion` at `L602..614`).
   - Because `55,826 B` exceeds `2 * 30,720 B` at balanced boundaries and all three `allowlist.tsv` sites span `L602..1095`, a **3-way verbatim split** placing the middle allowlist-bearing slice in `dashboard-companion-stage.js` keeps every file strictly `<= 30,720 B` with **zero `allowlist.tsv` edits**:
     - `dashboard-companion-stage-init.js` (`L1..601`, `25,345 B`; IIFE open through `scheduleRailSync`)
     - `dashboard-companion-stage.js` (`L602..1096`, `21,115 B`; `mount.bindScrollMotion` `L602..614`, visibility/render/animate, `mount.schedule` `L1073..1095`, `mount.schedule.S.idleTimer` `L1083..1094`)
     - `dashboard-companion-stage-lifecycle.js` (`L1097..1296`, `9,366 B`; `stopAway` through IIFE close)
2. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage-layout.js` (`45,364 B`, `962` lines, 0 CR bytes; IIFE `(function (C) { ... })(window.WsCompanion);` in `companionScriptFiles` at `pages.go:292`, joined with `""`; `allowlist.tsv:190` `scroll-listener`/`debt` `create.bindLayout` at `L658..686`).
   - Naming Part 1 as the leading sibling keeps `create.bindLayout` in `dashboard-companion-stage-layout.js` with **zero `allowlist.tsv` edits**:
     - `dashboard-companion-stage-layout-helpers.js` (`L1..372`, `16,978 B`; IIFE open through `resetBay`)
     - `dashboard-companion-stage-layout.js` (`L373..962`, `28,386 B`; `readLayout` through `create.bindLayout` and IIFE close)
3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage-signals.js` (`41,670 B`, `970` lines, 0 CR bytes; IIFE `(function (C) { ... })(window.WsCompanion);` in `companionScriptFiles` at `pages.go:290`, joined with `""`; 0 `allowlist.tsv` rows).
   - 2-way verbatim split at `L479/L480`:
     - `dashboard-companion-stage-signals.js` (`L1..479`, `20,821 B`)
     - `dashboard-companion-stage-signals-state.js` (`L480..970`, `20,849 B`, starting at `function phoneState`)
4. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-relay.js` (`45,148 B`, `928` lines, 0 CR bytes; bare fragment in `dashboardScriptFiles` at `pages.go:187`, joined with `""`; `allowlist.tsv:189` `scroll-listener`/`adapter` `startCompanionRelay` at `L315`).
   - 2-way verbatim split at `L510/L511` keeps `startCompanionRelay` (`L315`) in `dashboard-companion-relay.js` with **zero `allowlist.tsv` edits**:
     - `dashboard-companion-relay.js` (`L1..510`, `25,905 B`)
     - `dashboard-companion-relay-state.js` (`L511..928`, `19,243 B`, starting at `function done`)

**Explicit exclusions (verified on HEAD `6a3d4c70c880` per `261127` Wave 2 contract):**
- `dashboard-companion-messenger-control.js` (`39,580 B`, `898` lines, 0 CR) is explicitly excluded and deferred behind live `ready/` ticket `261210-feat-electron-ctrl-r-card-routing` per `261127-refactor-split-oversized-multi-responsibility-files.md:79`.
- `companion/default-pack/state-machine.js` (`61,355 B`, `1,649` lines, 0 CR) is excluded as a flat single-file pack contract (`companionStateMachineCap = 64 << 10`).
- Pre-bundled `companion-rig-studio-runtime.mjs` and `companion-vrm-runtime.mjs` are excluded as minified bundles.

**Order, embed, contract & guard invariants to preserve:**
- `pages.go:29` (`//go:embed ... assets/dashboard-*.js ...`) automatically embeds all 5 new `assets/dashboard-companion-*.js` files without editing `//go:embed`.
- `internal/frontendcontract/source.go` parses each served classic-script bundle as one assembled `Unit` and maps AST nodes back to each fragment's `part.file`, so verbatim `""`-joined splits preserve exact `allowlist.tsv` site ownership (`:64-65`, `:189-191`) with zero allowlist edits (matching Wave 1 `261224-refactor-split-dashboard-virtual-and-companion-assets`).
- `asset_source_test.go:46` pins `dashboardScriptFiles` order and `:54` pins `companionScriptFiles` order.
- `companion_director_test.go:191-194` pins the 4-file `companionScriptFiles` prefix before builtins (`wb/layout-phase.js`, `wb/residency-ledger.js`, `wb/activity-lease.js`, `dashboard-companion-builtins.js`).
- `companion_rig_studio_test.go:58-61` forbids `rig-studio`/`rig_studio` files from leaking into `companionScriptFiles`.
- `jank_sourcemap_test.go:15-60` (`:24-35`) validates `len(sm.Files) == len(dashboardScriptFiles)` and exact index/order mapping dynamically against `dashboardScriptFiles` (no static filename pin needed for `dashboard-companion-relay-state.js`).
- `frontend-companion-messenger-host.test.js:447-455` asserts `dashboard-companion-messenger-host.js` appears before `dashboard-companion-stage.js` in `companionScriptFiles`; `frontend-companion-scenery-lifecycle.test.js:18-24` reads `companionScriptFiles` live from `pages.go` and asserts `dashboard-companion-stage.js` is present (both stay satisfied when `stage-init.js`, `stage.js`, `stage-lifecycle.js` sit at `stage.js`'s slot after `messenger-host.js`).
- `internal/wsagent/harness_name_scan_test.go:294-318` (`TestCommonCodeHasNoHarnessNameBranch`): 0 hits — all 5 new filenames (`dashboard-companion-stage-init.js`, `dashboard-companion-stage-lifecycle.js`, `dashboard-companion-stage-layout-helpers.js`, `dashboard-companion-stage-signals-state.js`, `dashboard-companion-relay-state.js`) contain zero harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`).

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Pure mechanical verbatim intra-bundle JS split; assembled `dashboard.js` and `companion.js` bytes, runtime behavior, signals, layout, stage animation, and relay contracts remain byte-for-byte identical.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split `dashboard-companion-stage.js` (3-way) and `dashboard-companion-stage-layout.js`, `dashboard-companion-stage-signals.js`, `dashboard-companion-relay.js` (2-way each) verbatim into `9` LF-only output `.js` files total, each strictly `<= 30,720 B` (`30 KiB`), concatenated with `""`.
- **`(7130)` (auto-confirmed technical) Zero-allowlist-churn verbatim seams & exhaustive literal + dynamic-stem reader migration:**
  - Keep all 5 `allowlist.tsv` rows (`:64-65`, `:189-191`) in their original filenames by placing the allowlist-bearing slice in the original filename (`dashboard-companion-stage.js` `L602..1096` `21,115 B`, `dashboard-companion-stage-layout.js` `L373..962` `28,386 B`, `dashboard-companion-relay.js` `L1..510` `25,905 B`), mirroring Wave 1 `dashboard-board-virtual.js` (`35ba0ded44be`), over the draft's `L483`/`L964` stage cut and part-1-named layout cut (which would have forced editing `allowlist.tsv:64-65,190-191`).
  - Register all 4 ordered fragment lists in `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs:39` `fragments` map (automatically serving existing `readAssetSource` call sites in `frontend-rail-row-signals.test.js:13`, `testdata/companion-alert-away.test.cjs:17,450,453`, `testdata/session-reentry-burst.test.cjs:200`, plus the `readAssetSource`-backed loops in `frontend-companion-unread-pop.test.js` and `frontend-companion-vrm-cadence.test.js:149`) and migrate **every** raw `fs.readFileSync` literal reader AND **every** raw dynamic stem-loop (`dashboard-companion-${name}.js`) test/support reader loading `stage`, `stage-layout`, `stage-signals`, or `relay` across `internal/wsdashboard/`, `frontend/src/lib/companion-state-machine/`, and `scripts/test-companion-remote-browser.mjs` to `readAssetSource("wsdashboard", ...)` (or ordered fragment join in ESM `.mjs`/`.ts`).
  - *Rejected:* Moving allowlist-pinned functions into new filenames (unnecessary `allowlist.tsv` churn); wrapping bare-fragment `dashboard-companion-relay.js` or single-axis `""`-joined IIFE slices into synthetic standalone IIFEs (breaks verbatim `cmp` parity and alters shared closure scope).
- **Exclusion of `dashboard-companion-messenger-control.js` (`261127:79`):** Defer `dashboard-companion-messenger-control.js` behind live `ready/` ticket `261210-feat-electron-ctrl-r-card-routing` rather than creating a merge conflict on `261210`.
- **Serialized behind P1 (`cards-tracker-rem-wave2`):** Blocked by `261224-refactor-split-dashboard-cards-tracker-rem-wave2` so `pages.go`, `asset_source_test.go`, and `testdata/asset-source.cjs` edits serialize cleanly without conflicts.
- **Rejected:** Splitting `dashboard-companion-messenger-control.js` ahead of `261210`; modifying `companion/default-pack/state-machine.js` or pre-bundled `.mjs` runtimes; editing `allowlist.tsv`, `companion_rig_studio.go`, `script_bundles.go`, `frame_assets.go`, `pages_script_map.go`, or `.gitattributes`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Strict behavioral equivalence (`T0`): verbatim mechanical split only — zero logic, DOM, event, or timing changes; `cat <ordered parts>` must match pre-split HEAD bytes (`cmp` exit 0) for all 4 files.
- Every modified and created `.js` file (all 9 files) must be strictly `<= 30,720 B` (`30 KiB`) and LF-only (0 CR bytes).
- Keep all 5 `allowlist.tsv` entries (`:64-65`, `:189-191`) accurate with **zero `allowlist.tsv` edits** (verify `go test -count=1 ./internal/frontendcontract`).
- New fragment filenames (`dashboard-companion-stage-init.js`, `dashboard-companion-stage-lifecycle.js`, `dashboard-companion-stage-layout-helpers.js`, `dashboard-companion-stage-signals-state.js`, `dashboard-companion-relay-state.js`) contain zero harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`); verify `TestCommonCodeHasNoHarnessNameBranch`.
- Do not modify `dashboard-companion-messenger-control.js`, `companion_rig_studio.go`, `script_bundles.go`, `frame_assets.go`, `pages_script_map.go`, `companion/default-pack/state-machine.js`, `companion-*-runtime.mjs`, `allowlist.tsv`, or `.gitattributes`.
- Cited line numbers reflect baseline `6a3d4c70c880`; rebase onto `develop` after `261224-refactor-split-dashboard-cards-tracker-rem-wave2` lands and locate insertion points in `pages.go`, `asset_source_test.go`, and `testdata/asset-source.cjs` by filename/symbol rather than fixed line numbers.

## Affected Files

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage-init.js` (add), `dashboard-companion-stage.js` (modify), `dashboard-companion-stage-lifecycle.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage-layout-helpers.js` (add), `dashboard-companion-stage-layout.js` (modify)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage-signals.js` (modify), `dashboard-companion-stage-signals-state.js` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-relay.js` (modify), `dashboard-companion-relay-state.js` (add)
- `agents-plugin-tool/internal/wsdashboard/pages.go` (`companionScriptFiles` at `:290,292,298` and `dashboardScriptFiles` at `:187`)
- `agents-plugin-tool/internal/wsdashboard/asset_source_test.go` (`dashboardScriptFiles` at `:46` and `companionScriptFiles` at `:54`)
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`fragments` entries at `:39` for all 4 logical filenames)
- Direct literal & dynamic-stem Node test/support readers under `agents-plugin-tool/internal/wsdashboard/` (29 files with raw `fs.readFileSync` sites to migrate to `readAssetSource("wsdashboard", ...)`):
  - `frontend-companion.test.js` (`:9-10,327,524-525,1210`)
  - `frontend-companion-brain-phase.test.js` (`:11-13,89,452,654,1093`)
  - `frontend-companion-brain-signals.test.js` (`:11,54,78,85,96,112`)
  - `frontend-companion-brain-watermark.test.js` (`:166`)
  - `frontend-companion-cues.test.js` (`:9-10`)
  - `frontend-companion-input-wiring.test.js` (`:199-200,897`)
  - `frontend-companion-messenger.test.js` (`:156-157`)
  - `frontend-companion-messenger-host.test.js` (`:63,335,607`; keep `:447-455` `pages.go` order test intact)
  - `frontend-companion-messenger-presence.test.js` (`:138`)
  - `frontend-companion-narrow-entry.test.js` (`:82-83`)
  - `frontend-companion-relay-overlay.test.js` (`:12,24-25,175`)
  - `frontend-companion-sources.test.js` (`:604-605`)
  - `frontend-companion-studio.test.js` (`:22-23`)
  - `frontend-companion-unread-pop.test.js` (`:63,209,212` — raw `assets()` helper backed by `fs.readFileSync`)
  - `frontend-companion-vrm-cadence.test.js` (`:8,79` raw `fs.readFileSync`; `:149` dynamic loop already backed by `readAssetSource`)
  - `frontend-companion-vrm-clip.test.js` (`:23-29,678,1065`)
  - `frontend-companion-vrm-speech.test.js` (`:21-27`)
  - `frontend-companion-window-modes.test.js` (`:166-167,177-178,471`)
  - `frontend-harness-switch.test.js` (`:602` — relay is currently raw `fs.readFileSync`)
  - `frontend-viewport-first-switch.test.js` (`:343,374,399`)
  - `testdata/companion-dogfood-fixes.test.cjs` (`:10-14`)
  - `testdata/companion-head-anchor.test.cjs` (`:18-24,454`)
  - `testdata/companion-motion-pose-feedback.test.cjs` (`:19-20,33,69,388`)
  - `testdata/companion-phone-typing-ik.test.cjs` (`:16,30,142`)
  - `testdata/companion-visibility-lifecycle.test.cjs` (`:135-136`)
  - `testdata/companion-vrm-test-support.cjs` (`:17-18`)
  - `testdata/conv-extra-motion.test.cjs` (`:997`)
  - `testdata/conv-turn-summary.test.cjs` (`:14`)
  - `testdata/desktop-caps.test.cjs` (`:378`)
  - (Verified already using `readAssetSource` — served transparently once `asset-source.cjs:39` is updated: `frontend-rail-row-signals.test.js:13`, `testdata/companion-alert-away.test.cjs:17,450,453`, `testdata/session-reentry-burst.test.cjs:200`, and `frontend-companion-scenery-lifecycle.test.js:18-24` live `pages.go` reader.)
- Direct TS & script readers (4 files):
  - `agents-plugin-tool/frontend/src/lib/companion-state-machine/live-classic-producers.test.ts` (`:9-11,260`)
  - `agents-plugin-tool/frontend/src/lib/companion-state-machine/stage-integration.test.ts` (`:139`)
  - `agents-plugin-tool/frontend/src/lib/companion-state-machine/stage-cue-integration.test.ts` (dynamic `stage-signals` stem reader)
  - `agents-plugin-tool/scripts/test-companion-remote-browser.mjs` (`:34` — ESM `createRequire(import.meta.url)` to `readAssetSource("wsdashboard", "dashboard-companion-stage.js")`)

## Prior Decisions

- `261127-refactor-split-oversized-multi-responsibility-files` (2026-12-24, Decisions): "`(6927)=a` Bucket A production-first 2-wave split (Wave 2 `35–60 KiB`, target `<= 30,720 B`, T0 transparent); `(6928)=a` serialized `pages.go` / `asset_source_test.go` slots; `:79` excludes `dashboard-companion-messenger-control.js` behind `261210`." — bearing: constrains
- `261224-refactor-split-dashboard-virtual-and-companion-assets` (2026-12-24, Result): "Verbatim `""`-joined fragment splits keeping allowlist-pinned functions in the original filename (`dashboard-board-virtual.js`) preserve byte parity (`cmp` exit 0) with zero `allowlist.tsv` edits and migrate both literal and dynamic-stem test readers." — bearing: supports
- `bc8a725a3eba` (2026-12-22, commit): "Added `WsCompanion.stateMachine.recoverySnapshot()` and stage section on mounted stage `debugState` in `dashboard-companion-stage.js` (runtime diagnostics only)." — bearing: constrains
- `36d1ae6ee474` (2026-12-14, commit): "Retained `#r-head` selector in `sessionInactive()` inside `dashboard-companion-relay.js` before checking `data-compacting=\"1\"` and `.phase.compacting` for relay fixture compatibility." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 4 companion JS assets split into 9 verbatim fragments plus pages.go, asset_source_test.go, testdata/asset-source.cjs, 29 Node test files, 3 frontend TS tests, and 1 browser script |
| scope.surface | cross-module | Touches internal/wsdashboard assets and tests, frontend/src/lib/companion-state-machine tests, scripts/test-companion-remote-browser.mjs, and internal/frontendcontract allowlist ownership |
| scope.new_public_symbol | no | Assembled dashboard.js and companion.js bytes and WsCompanion APIs are byte-for-byte identical |
| scope.new_type_contract | no | Zero wire, DOM, store, schema, or manifest contract changes |
| scope.test_surface | existing | Updates existing asset_source_test.go, testdata/asset-source.cjs, and literal plus dynamic-stem JS/TS/script test readers |
| complexity.reuse_points | confirmed | Reuses Wave 1 verbatim middle-file naming pattern (261224-refactor-split-dashboard-virtual-and-companion-assets, 35ba0ded44be), pages.go#L29 assets/dashboard-*.js embed, and testdata/asset-source.cjs#L39 fragments map |
| complexity.side_effect_risk | moderate | High direct and dynamic-stem reader fan-out across 33 JS/TS/script test files plus shared pages.go and asset_source_test.go serialization |
| risk.correctness | moderate | Exact verbatim "" concatenation across 9 fragments and preserving allowlist.tsv:64-65,189-191 symbol ownership inside original filenames |
| risk.fit | low | Follows established Wave 1 and Wave 2 single-axis ""-joined fragment convention serialized behind cards-tracker-rem-wave2 |
| risk.test | moderate | 29 Node tests, 3 frontend TS tests, and 1 ESM script construct or directly read these 4 filenames including dynamic dashboard-companion-${name}.js loops that break on truncated fragments |
| risk.security_or_contract | moderate | Preserves allowlist.tsv:64-65,189-191 untouched, companionScriptFiles prefix and rig-studio isolation guards, jank_sourcemap_test.go order parity, messenger-host-before-stage order, and zero harness-token filenames |

## Phases

### Phase 1: Mechanically split the 4 Companion Stage, Layout, Signals & Relay JS files into <= 30 KiB fragments

Before editing any file (after rebasing onto `261224-refactor-split-dashboard-cards-tracker-rem-wave2`), capture `PRE_SPLIT_SHA=$(git rev-parse HEAD)` for verbatim byte-parity and untouched-path checks in `## Verification`.

1. **Split the 4 JS files verbatim into `9` `<= 30,720 B` LF-only files per `(7130)` (all 5 `allowlist.tsv` rows stay in original filenames):**
   - `dashboard-companion-stage.js` (`55,826 B`, `1,296` L):
     - `dashboard-companion-stage-init.js`: `L1..601` (`25,345 B`; IIFE open through `scheduleRailSync`)
     - `dashboard-companion-stage.js`: `L602..1096` (`21,115 B`; `function bindScrollMotion` `L602..614` `:191`, `mount.schedule` `L1073..1095` `:64`, `mount.schedule.S.idleTimer` `L1083..1094` `:65`)
     - `dashboard-companion-stage-lifecycle.js`: `L1097..1296` (`9,366 B`; `const stopAway = ...` through IIFE close)
   - `dashboard-companion-stage-layout.js` (`45,364 B`, `962` L):
     - `dashboard-companion-stage-layout-helpers.js`: `L1..372` (`16,978 B`; IIFE open through `resetBay`)
     - `dashboard-companion-stage-layout.js`: `L373..962` (`28,386 B`; `function readLayout` through `create.bindLayout` `L658..686` `:190` and IIFE close)
   - `dashboard-companion-stage-signals.js` (`41,670 B`, `970` L):
     - `dashboard-companion-stage-signals.js`: `L1..479` (`20,821 B`)
     - `dashboard-companion-stage-signals-state.js`: `L480..970` (`20,849 B`; starts at `function phoneState`)
   - `dashboard-companion-relay.js` (`45,148 B`, `928` L):
     - `dashboard-companion-relay.js`: `L1..510` (`25,905 B`; retains `startCompanionRelay` `L315` `:189`)
     - `dashboard-companion-relay-state.js`: `L511..928` (`19,243 B`; starts at `function done`)
2. **Register new fragments in Go (locate by filename/symbol after rebase):**
   - `agents-plugin-tool/internal/wsdashboard/pages.go`:
     - In `dashboardScriptFiles` (`:187`), insert `"dashboard-companion-relay-state.js"` immediately after `"dashboard-companion-relay.js"`.
     - In `companionScriptFiles` (`:290,292,298`), insert `"dashboard-companion-stage-signals-state.js"` after `"dashboard-companion-stage-signals.js"`, `"dashboard-companion-stage-layout-helpers.js"` **before** `"dashboard-companion-stage-layout.js"`, and `"dashboard-companion-stage-init.js"` **before** / `"dashboard-companion-stage-lifecycle.js"` **after** `"dashboard-companion-stage.js"` (keeping `"dashboard-companion-messenger-host.js"` before all `stage` fragments).
     - Leave `pages.go:29` `//go:embed` untouched (`assets/dashboard-*.js` covers all 5 new files).
   - `agents-plugin-tool/internal/wsdashboard/asset_source_test.go`: mirror the exact 5 insertions in `dashboardScriptFiles` (`:46`) and `companionScriptFiles` (`:54`). (`jank_sourcemap_test.go:24-35` derives its expectations dynamically from `dashboardScriptFiles` and needs no edit.)
3. **Register in `testdata/asset-source.cjs:39` & migrate all direct + dynamic-stem test readers:**
   - Add 4 ordered fragment entries to `fragments` in `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs:39`:
     - `"dashboard-companion-stage.js": ["dashboard-companion-stage-init.js", "dashboard-companion-stage.js", "dashboard-companion-stage-lifecycle.js"]`
     - `"dashboard-companion-stage-layout.js": ["dashboard-companion-stage-layout-helpers.js", "dashboard-companion-stage-layout.js"]`
     - `"dashboard-companion-stage-signals.js": ["dashboard-companion-stage-signals.js", "dashboard-companion-stage-signals-state.js"]`
     - `"dashboard-companion-relay.js": ["dashboard-companion-relay.js", "dashboard-companion-relay-state.js"]`
   - Migrate all 29 raw Node test/support readers (28 `.test.js`/`.test.cjs` files plus shared support helper `testdata/companion-vrm-test-support.cjs` listed in `## Affected Files`) to `readAssetSource("wsdashboard", ...)`.
   - Migrate the 3 frontend TS readers (`live-classic-producers.test.ts`, `stage-integration.test.ts`, `stage-cue-integration.test.ts`) via `createRequire(import.meta.url)` to `readAssetSource("wsdashboard", ...)` and update `scripts/test-companion-remote-browser.mjs:34` to load the assembled `dashboard-companion-stage.js` via `readAssetSource`.

### Result (c6d48ecd) - 2026-12-24

- **Landed commit:** `c6d48ecd00144f69ac888be3d7f7d015bbb6d8ac` on `impl/develop/coil-april-plot` (base `b938ebff47d5163c64c0b875b3af29dddb4624e6`; 45 files changed, +2286 / -2252).
- **Verbatim split (all 9 files `<= 30,720 B`, 0 CR bytes, SHA-256/`cmp` exit 0 vs base):**
  - `dashboard-companion-stage.js` (`55,826 B`, SHA-256 `01c702bbe946a63dc87f0c0565178dfd32cbdd2eeb7c169c87b76a346094b226`): `dashboard-companion-stage-init.js` (`25,345 B`), `dashboard-companion-stage.js` (`21,115 B`), `dashboard-companion-stage-lifecycle.js` (`9,366 B`).
  - `dashboard-companion-stage-layout.js` (`45,364 B`, SHA-256 `595b1fb6e46bfac771cbd61720b93612790c6f311c990a22a82406713574c593`): `dashboard-companion-stage-layout-helpers.js` (`16,978 B`), `dashboard-companion-stage-layout.js` (`28,386 B`).
  - `dashboard-companion-stage-signals.js` (`41,670 B`, SHA-256 `00e4989130c78148d28a16b45f9dc870877342381f2d00ebfdd50db34309dd75`): `dashboard-companion-stage-signals.js` (`20,821 B`), `dashboard-companion-stage-signals-state.js` (`20,849 B`).
  - `dashboard-companion-relay.js` (`45,148 B`, SHA-256 `fa35408fddf8ca9e1f1b9e457eed5d0d0c934eed2f88726da1e49a28fe6e674a`): `dashboard-companion-relay-state.js` (`25,905 B`, `L1..510`) followed by `dashboard-companion-relay.js` (`19,243 B`, `L511..928`).
- **Decision (relay naming divergence):** Diverged from the draft plan for `dashboard-companion-relay.js` because `allowlist.tsv:186` matches the scroll-listener call site `geometryLease.addListener(doc, "scroll", ...)` at original `L880` (not `function startCompanionRelay()` at `L315`, and ticket draft cited `:189`). Placing `L1..510` in `dashboard-companion-relay-state.js` and `L511..928` in `dashboard-companion-relay.js` (registered with `relay-state.js` before `relay.js` in `pages.go:189-190`, `asset_source_test.go:46`, and `testdata/asset-source.cjs:58`) preserves zero `allowlist.tsv` edits.
- **Registration & reader migrations:** Updated `pages.go`, `asset_source_test.go`, and `testdata/asset-source.cjs` in exact original concatenation order, and migrated all 33 readers (29 Node test/support files, 3 frontend TS tests, `scripts/test-companion-remote-browser.mjs`) to `readAssetSource("wsdashboard", ...)`. All untouched/excluded guard files remained unchanged.
- **Verification:**
  - `cmp` exit 0 for all 4 concatenated originals vs base; all 9 fragments `<= 30,720 B` (max `28,386 B`), `0` CR bytes; `git diff --exit-code` clean on untouched guard files.
  - `go vet ./internal/wsdashboard`: PASS.
  - `go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestAssembleDashboardScriptsUTF16SourceMap|TestCompanionDirector|TestCompanionRigStudio|TestScriptBundles' ./internal/wsdashboard`: PASS (`16.531s`).
  - `go test -count=1 ./internal/frontendcontract`: PASS (`6.203s`).
  - `go test -count=1 -run '^TestCommonCodeHasNoHarnessNameBranch$' ./internal/wsagent`: PASS (`2.790s`).
  - `go test -count=1 -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil`: PASS (`4.501s`).
  - `node --check scripts/test-companion-remote-browser.mjs`: PASS.
  - 10 relay Node suites: 187/187 PASS; 20 non-relay migrated Node suites: 215/215 PASS.
  - 3 frontend TS tests: 15/15 PASS; `npm run --prefix frontend typecheck`: PASS.
  - Full `go test -count=1 ./internal/wsdashboard` hit default 10m timeout at `TestRailLayoutRoute` (+2 SSE timing flakes: `TestExecJobsChangedReachesTheRailStream`, `TestRailHistorySeqRegionPreservesKeyedRailRows`); all 3 passed in isolation (`13.768s`).
- **Pre-existing failures (verified on unmodified base `b938ebff47d5163c64c0b875b3af29dddb4624e6`, left untouched):**
  - `frontend-companion.test.js:407,427` (reproduced verbatim against base relay JS; byte-identical SHA-256 input).
  - `frontend-companion-scenery-lifecycle.test.js:89` (`SyntaxError` at `dashboard-companion-state-machine.js:512` because loader evaluates `pages.go` entries individually via `vm.runInContext`; once `state-machine` is fixed, this wave's 3 newly split IIFEs will also require assembled-bundle loading there).
- **Review (`full`, clamped `:large` -> `:medium` to match worker tier; all 4 read-only receipts recorded on `c6d48ecd00144f69ac888be3d7f7d015bbb6d8ac`, zero escalations):**
  - `code-review-correctness:medium`: clean (`2e4e6e44-01-findings.md`).
  - `code-review-fit:medium`: clean with 1 minor off-diff comment drift (`classic-map.ts:28`, `companion_director.go:147`) (`b9e979b2-01-findings.md`).
  - `code-review-test:medium`: clean with 2 minor dead-helper leftovers (`frontend-companion-relay-overlay.test.js:8`, `testdata/companion-head-anchor.test.cjs:10,18`) (`aed16c44-01-findings.md`).
  - `code-review-performance:medium`: clean (`a9fd3504-01-findings.md`).

## Verification

1. **Byte-size, LF-only EOL, verbatim `cmp` parity, and untouched-file guards** against `PRE_SPLIT_SHA=$(git rev-parse HEAD)` captured before editing:
   - Confirm `wc -c <= 30720` and 0 CR bytes (`! grep -l $'\r' ...`) on all 9 `.js` files.
   - Verify `cmp` exits 0 for all 4 originals:
     - `cmp <(git show "$PRE_SPLIT_SHA:agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage.js") <(cat agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage-init.js agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage.js agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage-lifecycle.js)`
     - `cmp <(git show "$PRE_SPLIT_SHA:agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage-layout.js") <(cat agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage-layout-helpers.js agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage-layout.js)`
     - `cmp <(git show "$PRE_SPLIT_SHA:agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage-signals.js") <(cat agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage-signals.js agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage-signals-state.js)`
     - `cmp <(git show "$PRE_SPLIT_SHA:agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-relay.js") <(cat agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-relay.js agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-relay-state.js)`
   - Confirm `git diff --exit-code "$PRE_SPLIT_SHA" -- .gitattributes agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv agents-plugin-tool/internal/wsagent/harness_name_scan_test.go agents-plugin-tool/internal/wsdashboard/companion_rig_studio.go agents-plugin-tool/internal/wsdashboard/script_bundles.go agents-plugin-tool/internal/wsdashboard/frame_assets.go agents-plugin-tool/internal/wsdashboard/pages_script_map.go agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-messenger-control.js agents-plugin-tool/internal/wsdashboard/assets/companion/default-pack/state-machine.js`.
2. **Go suites** (use `ws/exec.locked` for full/multi-package suites per `policy.exec-locked-discipline`):
   - `(cd agents-plugin-tool && go vet ./internal/wsdashboard)`
   - `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestAssembleDashboardScriptsUTF16SourceMap|TestCompanionDirector|TestCompanionRigStudio|TestScriptBundles' ./internal/wsdashboard)` (+ full `go test ./internal/wsdashboard` under `ws/exec.locked`)
   - `(cd agents-plugin-tool && go test -count=1 ./internal/frontendcontract)`
   - `(cd agents-plugin-tool && go test -count=1 -run '^TestCommonCodeHasNoHarnessNameBranch$' ./internal/wsagent)`
   - `(cd agents-plugin-tool && go test -count=1 -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil)`
3. **Node & Frontend TS suites:**
   - Run all migrated Node `.test.js` / `.test.cjs` suites under `agents-plugin-tool/internal/wsdashboard/` (including `frontend-companion-scenery-lifecycle.test.js`, `frontend-rail-row-signals.test.js`, `testdata/companion-alert-away.test.cjs`, `testdata/session-reentry-burst.test.cjs`).
   - Run `(cd agents-plugin-tool/frontend && node --test src/lib/companion-state-machine/live-classic-producers.test.ts src/lib/companion-state-machine/stage-integration.test.ts src/lib/companion-state-machine/stage-cue-integration.test.ts)` and `node --check agents-plugin-tool/scripts/test-companion-remote-browser.mjs`.


## Resolution (2026-12-24)

Split 4 Companion JS files verbatim into 9 <= 30,720 B LF-only fragments (cmp/SHA-256 identical), updated pages.go / asset_source_test.go / testdata/asset-source.cjs, migrated 33 readers, and cleared full 4-lens review (medium-clamped) on c6d48ecd.
