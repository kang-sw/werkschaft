---
title: "frontend/src Wave 2 Batch 2B 대형 TypeScript 파일 3종 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 2 Batch 2B parallel lane (frontend/src TS batch 4)"
  261224-refactor-split-frontend-ts-wave1: "predecessor Wave 1 frontend/src TS split pattern"
  261224-refactor-split-frontend-ts-wave2-batch1: "disjoint sibling files in frontend/src"
  261224-refactor-split-frontend-ts-wave2-batch3: "disjoint sibling files in frontend/src"
  261224-feat-ext-chat-ui-polish-and-mail-docked-header: "active overlap causing deferral of global-docking.ts (unmerged Office branch)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 43849f0de128b487
sage-review-completeness-reviewed: 43849f0de128b487
completed: 2026-12-24
---

# Split Wave 2 Oversized `frontend/src` TypeScript Files (`companion-state-machine/host.ts`, `rail-virtual-groups.ts`, `companion-rig-studio-author/capture-controller.ts`) `<= 30 KiB`

## Background

Three clean production TypeScript source files under `agents-plugin-tool/frontend/src/` exceed the repository's `35 KiB` (`> 35,840 B`) Wave 2 split threshold (`agents-plugin-tool/internal/mcp/git_merge_size.go` soft ceiling `40 KiB`, target `<= 30 KiB` = `<= 30,720 B`) on `develop @ d593496c5a29` (byte-identical on branch HEAD `dcec3e9856bf`, all verified LF-only with zero `\r` bytes and zero `allowlist.tsv` rows across all 3 files):

- `agents-plugin-tool/frontend/src/lib/companion-state-machine/host.ts` (`40,432 B`, `1,042` lines)
- `agents-plugin-tool/frontend/src/rail-virtual-groups.ts` (`39,548 B`, `1,149` lines, top-level ESM entrypoint)
- `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/capture-controller.ts` (`37,374 B`, `623` lines)

Under Owner decisions `(6927)=a` and `(6928)=a` (umbrella `261127-refactor-split-oversized-multi-responsibility-files`), this ticket splits all 3 files mechanically into 6 cohesive TypeScript modules, each `<= 30 KiB` (`<= 30,720 B`), with zero behavior change, zero Go source edits, and zero `allowlist.tsv` edits.

## Decisions

- **Compatibility tier: `T0 transparent`.** Pure mechanical zero-behavior-change TypeScript splits. Under `agents-plugin-tool/frontend/build.mjs:79–85,261–270`, top-level `src/*.ts` files (excluding `*.test.ts`/`*.d.ts`) are discovered and bundled as standalone ESM modules (`rail-virtual-groups.ts` is ESM-only with no classic IIFE build). Helper modules extracted from top-level `src/rail-virtual-groups.ts` **must live in `frontend/src/lib/`** so `build.mjs` emits no extra standalone bundles.
- **Deferred overlap (`global-docking.ts`):** `agents-plugin-tool/frontend/src/global-docking.ts` (`39,201 B`, plus `agents-plugin-tool/frontend/src/lib/global-docking-contract.ts`) is explicitly deferred out of this ticket (lead-directed scope adjustment) due to active overlap with `261224-feat-ext-chat-ui-polish-and-mail-docked-header`.
- **Zero `allowlist.tsv` rows:** None of the 3 files have entries in `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv`.
- **Preserve all public exports via re-exports:** Each original module path must re-export every moved public symbol so existing callers (`companion-state-machine.ts:8,16`, `11` files under `companion-rig-studio-author/` importing `host.ts`, `7` files under `companion-rig-studio-author/` importing `capture-controller.ts` including `timeline-mention.ts:2`, `timeline-range-controller.ts:2,10`, and `workspace.ts:27`, plus all unit/browser tests) require zero import-path edits. (`rail-virtual-groups.ts` has zero exports and is a standalone self-installing ESM entrypoint.)
- **`(7111)` (auto-confirmed technical) Exact 6-file strictly acyclic cohesive split layout** (raw slice sizes verified on `develop @ d593496c5a29` / `HEAD dcec3e9856bf`; each original path sits at the top of a 1-way DAG importing from its extracted lower-layer helper module so zero circular imports occur and every resulting module stays `<= 30,720 B` after adding imports/re-exports/context types):
  1. `agents-plugin-tool/frontend/src/lib/companion-state-machine/host.ts` (`40,432 B`, `1,042 L`) -> 2 files:
     - `frontend/src/lib/companion-state-machine/host-env.ts` (`L1–289`, `13,289 B` / `12.98 KiB`, `0` refs to `L290+`): constants, types, `browserEnv` (JSDoc `L222`, declaration `L223–289`), `isRecord`, and `none`, giving `host.ts` `3,577 B` raw headroom below `30,720 B` (note: splitting only `L1–221` `10,917 B` leaves `L222–1042` at `29,515 B` with only `1,205 B` headroom, so moving `browserEnv` into `host-env.ts` keeps both files comfortably `<= 30,720 B`).
     - `frontend/src/lib/companion-state-machine/host.ts` (`L290–1042`, `27,143 B` / `26.51 KiB` + imports/re-exports from `./host-env.ts`): retains `createSandboxHost` (`L290`) and core sandbox host lifecycle, re-exporting all moved public symbols from `./host-env.ts`.
  2. `agents-plugin-tool/frontend/src/rail-virtual-groups.ts` (`39,548 B`, `1,149 L`, top-level ESM entrypoint, zero exports) -> 2 files:
     - `frontend/src/lib/rail-virtual-groups-dom.ts` (`L1–497` minus the 7 controller-only state vars at `L130,132–137`, `~17.3 KiB`, `0` code refs to `L498+`): types, storage/text helpers, `vrowSignatures` (`L138`), `posting` + `postBusy` + `isPosting()`, and DOM sync/render helpers (`releaseRail`, `syncVirtualRows`, `syncPhysicalEmpty`, etc.).
     - `frontend/src/rail-virtual-groups.ts` (`L498–1149` + its 7 controller-private state vars `viewOn`, `holdDelegate`, `deleteHoldDelegate`, `drag`, `dragClickSuppress`, `initialized`, `pendingSync` + imports from `./lib/rail-virtual-groups-dom.ts`, `~22.6 KiB`): starts at top-level `function railIsVisible(): boolean {` (`L498`) through `init()`, `window.WsRailVirtual`, and the `DOMContentLoaded` bootstrap (`L1149`), eliminating state-bag plumbing while keeping the DAG strictly 1-way (`rail-virtual-groups.ts` -> `lib/rail-virtual-groups-dom.ts`).
  3. `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/capture-controller.ts` (`37,374 B`, `623 L`) -> 2 files:
     - `frontend/src/lib/companion-rig-studio-author/capture-controller-core.ts` (`L1–313`, `19,666 B`, `0` refs to `L314+`): single-frame capture core, constants (`CAPTURE_TEXT`, `LAYERED_CAPTURE_MAX_WAIT_MS`, `SMOKE_LAYERED_TIMES_SEC`), upload/clipboard helpers, command guard, and `showCapturePreview` (`L312`).
     - `frontend/src/lib/companion-rig-studio-author/capture-controller.ts` (`L314–623`, `17,708 B` + imports/re-exports from `./capture-controller-core.ts`): starts at range-capture JSDoc (`L314`) through `StudioRangeCaptureRequest` (`L316`), `StudioRangeCaptureOutcome`, `createStudioCaptureDeadline`, `StudioLayeredCaptureDeps`, and range/layered capture routines (`L623`), re-exporting all moved public symbols from `./capture-controller-core.ts`.
- **Rejected alternatives:**
  - Keeping `frontend/src/global-docking.ts` (`39,201 B`) in this batch was rejected due to active overlap with `261224-feat-ext-chat-ui-polish-and-mail-docked-header` (editing `lib/global-docking-contract.ts` and potentially `global-docking.ts`).
  - Placing `L314–623` into a downstream `capture-controller-range.ts` imported/re-exported by `capture-controller.ts` (`L1–313`) was rejected because `L314–623` depends on 17 helpers/constants from `L1–313` (creating an unnecessary circular re-export); placing `L1–313` in `capture-controller-core.ts` keeps the DAG strictly acyclic.
  - Including `frontend/src/lib/claude-import-picker.ts` (`48,653 B`, `1,416` lines, single `1,270`-line `mount()` closure at `L146–1415` with `25` named nested function declarations) here was deferred to a dedicated ticket.
  - Including `remote-chat/broker.ts`, `companion-rig-studio-author/{workspace,sm-session}.ts`, or `scenery/sky-base.ts` was deferred to a later batch to keep this lane bounded.

## Constraints

- `T0 transparent`: zero runtime, virtual-rail layout, companion sandbox host, or capture-controller behavior changes.
- Every resulting TypeScript file (all 6 files) must measure `<= 30,720 B` (`30 KiB`) and remain LF-only (zero `\r` bytes).
- Zero Go source edits, zero `frontend/build.mjs` edits, zero `.gitattributes` edits, and zero `internal/frontendcontract/testdata/allowlist.tsv` edits.
- New helper modules for top-level entrypoints (`rail-virtual-groups.ts`) must reside under `agents-plugin-tool/frontend/src/lib/`.
- Rebuild generated frontend assets (`npm run --prefix agents-plugin-tool/frontend build` via `ws/exec.locked`). `internal/wsdashboard/assets/generated/*` is gitignored (`.gitignore:30–31`, except tracked `PLACEHOLDER`, `companion-stage-window.mjs`, and `gallery-scenery.mjs`); confirm no new top-level `generated/*.mjs` filenames are emitted.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)

## Prior Decisions

- `261224-refactor-split-dashboard-virtual-and-companion-assets` (2026-12-24, commit): "Kept virtualMarkExemptDirty in dashboard-board-virtual.js (allowlist.tsv:152) with zero edits to allowlist.tsv or .gitattributes." — bearing: supports
- `753f00fb` (2026-12-23, commit): "Relaxed constants per (6751): INIT_TIMEOUT_MS 200->1500 now transient, HARD_STALL_MS 250->1000, SELF_BUDGET_MS 5->15, CALL_TIMEOUT_MS 50->150, STRIKE_LIMIT 3->5." — bearing: constrains
- `261223-feat-companion-recovery-policy-relaxation-and-subreasons` (2026-12-23, Decisions): "(6751)=a: Relax companion host timeout/strike constants and thread closed HostFallbackReason codes through SandboxDiagnostic/SandboxState." — bearing: constrains
- `261221-feat-virtual-group-delete-one-second-hold` (2026-12-22, commit): "Owner decision (6453)=a: both empty and non-empty virtual groups require a 1000ms radial hold and then immediately POST op delete with confirm true and no secondary wsConfirm modal." — bearing: constrains
- `50c1faac` (2026-12-21, commit): "Governing constraints: preserve solo studio.capture preview behavior 100%, keep changes to a small scoped .rsa-capture-layered CSS adjustment and layered-only alt/download metadata." — bearing: constrains
- `261218-feat-rail-virtual-groups-view` (2026-12-18, commit): "Owner settled all 17 decisions ((5859)-(5861), (5869)-(5872), (5951)-(5960)) plus 3 auto-confirmed technical items ((5984)-(5986)); Compatibility Tier T0 (virtual_groups.sqlite)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 3 existing TS files split into 6 TS modules plus generated bundle rebuild |
| scope.surface | internal | Private module decomposition preserving all public exports (`host.ts`, `capture-controller.ts`), ESM entrypoint (`rail-virtual-groups.ts`), and bundle filenames |
| scope.new_public_symbol | no | All moved symbols are re-exported on original paths (`lib/companion-state-machine/host.ts`, `lib/companion-rig-studio-author/capture-controller.ts`); `rail-virtual-groups.ts` has zero exports |
| scope.new_type_contract | no | Existing TS interfaces (`SandboxHost`, `SandboxHostOptions`, `StudioRangeCaptureRequest`, `StudioLayeredCaptureDeps`) remain unchanged |
| scope.test_surface | existing | Verified via existing TS/Node suites (`host.test.ts`, `update-host.test.ts`, `rail-virtual-groups-model.test.ts`, `companion-rig-studio-author/*.test.ts`) and wsdashboard/frontendcontract Go tests |
| complexity.reuse_points | confirmed | Follows existing `frontend/src/lib/` helper pattern (`lib/rail-virtual-groups-model.ts`) and landed Wave 1 split `261224-refactor-split-frontend-ts-wave1` |
| complexity.side_effect_risk | moderate | Mechanical split across 3 frontend modules plus bundle regeneration; zero Go, `allowlist.tsv`, or `.gitattributes` changes |
| risk.correctness | moderate | Lower-layer helper extraction and `posting`/`isPosting()` access in `rail-virtual-groups.ts`, sandbox watchdog timing/re-exports in `host.ts`, and capture deadline/preview exports in `capture-controller.ts` must preserve exact runtime semantics |
| risk.fit | low | Directly mirrors Wave 1 / Batch 1A TS split conventions (`261224-refactor-split-frontend-ts-wave1`, `261224-refactor-split-frontend-ts-wave2-batch1`) and `build.mjs:79-85` entrypoint layout |
| risk.test | moderate | Full `npm run verify` (`typecheck`, `test`, `test:node`, `TestFrontendSourceContract`, `TestJSTestwaitRatchet`), wsdashboard asset/route tests, and `generate-package-assets.py --check` |
| risk.security_or_contract | moderate | Preserves sandboxed iframe host isolation (`host-env.ts` `browserEnv`), `build.mjs:79-85` entrypoint set, zero `allowlist.tsv` rows, and `T0 transparent` bundle contract |

## Phases

### Phase 1: Mechanical split of 3 `frontend/src` TypeScript modules

Split the 3 TypeScript files along the strictly acyclic seams in `## Decisions`, moving lower-layer DOM helpers (`L1–497` + `vrowSignatures` + `postBusy`/`isPosting()`) from `rail-virtual-groups.ts` into `lib/rail-virtual-groups-dom.ts` while retaining the `L498–1149` controller and its 7 private state variables in `rail-virtual-groups.ts`, and preserving all public exports via re-exports on the original module paths (`host.ts`, `capture-controller.ts`).

Out of scope: `frontend/src/global-docking.ts` and `frontend/src/lib/global-docking-contract.ts` (deferred due to overlap with `261224-feat-ext-chat-ui-polish-and-mail-docked-header`), `lib/claude-import-picker.ts`, other `frontend/src/**/*.ts` files, runtime/UI behavior changes, Go source files, `frontend/build.mjs`, `internal/frontendcontract/testdata/allowlist.tsv`, and `.gitattributes`.

Verification:
1. All 6 resulting `.ts` files measure `<= 30,720 B` (`wc -c`) and contain zero CR (`\r`) bytes.
2. `git diff --stat` confirms zero edits to Go source files (`*.go`), `agents-plugin-tool/frontend/build.mjs`, `.gitattributes`, and `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` (only the 6 intended TS modules).
3. Record pre-build `ls agents-plugin-tool/internal/wsdashboard/assets/generated/*.mjs | sort`, run `npm run --prefix agents-plugin-tool/frontend build` (via `ws/exec.locked`), and verify the post-build filename list is identical (zero new top-level `generated/*.mjs` entry bundles).
4. `npm run --prefix agents-plugin-tool/frontend typecheck` (runs both `tsconfig.json` and `tsconfig.test.json`).
5. Targeted unit tests covering all 3 modules (Node `>=24` native TypeScript execution): `(cd agents-plugin-tool/frontend && node --test "src/lib/companion-state-machine/host.test.ts" "src/lib/companion-state-machine/update-host.test.ts" "src/lib/rail-virtual-groups-model.test.ts" "src/lib/companion-rig-studio-author/capture-controller.test.ts" "src/lib/companion-rig-studio-author/layered-capture-controller.test.ts" "src/lib/companion-rig-studio-author/skeletal-trace-capture.test.ts" "src/lib/companion-rig-studio-author/timeline-range-controller.test.ts" "src/lib/companion-rig-studio-author/sm-playback.test.ts" "src/lib/companion-rig-studio-author/sm-session.test.ts" "src/lib/companion-rig-studio-author/sm-smoke.test.ts")`.
6. `npm run --prefix agents-plugin-tool/frontend verify` (via `ws/exec.locked`; runs `typecheck`, full `test`, `test:node`, and `contract` = `TestFrontendSourceContract|TestJSTestwaitRatchet`).
7. `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestCompanionStateMachine|TestRailVirtualGroups' ./internal/wsdashboard)`.
8. `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`.

### Result (7b9c309d0f) - 2026-12-24

Mechanically split all three oversized `frontend/src` TypeScript modules into six acyclic LF-only modules, each `<= 30,720 B` with exact export parity and zero edits to Go sources, `frontend/build.mjs`, `.gitattributes`, or `allowlist.tsv` (T0 transparent):

- `agents-plugin-tool/frontend/src/lib/companion-state-machine/host-env.ts` (`12,337 B`, `259` LF, `0` CR) + `host.ts` (`28,949 B`, `801` LF, `0` CR); all 18 original public exports preserved via re-exports, `isRecord`/`none` kept internal-only, `CallKind`/`Call`/`Current` retained privately in `host.ts`.
- `agents-plugin-tool/frontend/src/lib/rail-virtual-groups-dom.ts` (`16,859 B`, `473` LF, `0` CR) + `rail-virtual-groups.ts` (`23,203 B`, `702` LF, `0` CR); retained the 7 controller-private state vars, `VirtualDrag`, and `DOMContentLoaded` bootstrap in `rail-virtual-groups.ts`, replacing original line 1135 `posting > 0` with `isPosting()` exported from `lib/rail-virtual-groups-dom.ts`.
- `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/capture-controller-core.ts` (`19,105 B`, `303` LF, `0` CR) + `capture-controller.ts` (`19,657 B`, `368` LF, `0` CR); all 24 original public exports preserved via re-exports.

Verification on `7b9c309d0f60681a317050845eb37236e427bced`:
- Sizes & line endings: all 6 `.ts` files `<= 30,720 B` with `0` CR bytes.
- Export parity: exact match (0 added, 0 removed) across all 3 original paths; zero `allowlist.tsv` rows.
- `generated/*.mjs` inventory: identical 99 files pre- and post-`npm run --prefix agents-plugin-tool/frontend build` (2 pre-existing esbuild bundle-size warnings on untouched `gallery-scenery.mjs` and `remote-chat.mjs`).
- `npm run --prefix agents-plugin-tool/frontend typecheck`: exit 0 (`tsconfig.json` and `tsconfig.test.json`).
- Targeted 10-file `node --test`: 176/176 pass, 0 fail, 0 skipped.
- `npm run --prefix agents-plugin-tool/frontend verify` (non-exclusive `ws/exec.locked`): `typecheck` exit 0; `npm test` 5,201 tests (5,198 pass, 0 fail, 3 pre-existing skipped); `npm run test:node` 2,503 tests (2,500 pass, 0 fail, 3 skipped) + 57/57 + 1/1 topic status pass; `npm run contract` (`TestFrontendSourceContract|TestJSTestwaitRatchet`) `ok github.com/kang-sw/devenv/internal/frontendcontract 6.388s`.
- `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestCompanionStateMachine|TestRailVirtualGroups' ./internal/wsdashboard)`: `ok 6.028s`.
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: exit 0.

Review (`full` scope, `303fa1575f05dcaba1a92ca0743c0996a51fa03b..7b9c309d0f60681a317050845eb37236e427bced`, clamped `:large` -> `:medium` by worker tier cap, zero `escalation:` signals):
- `correctness` (`relearnenforcerchapsupswing`): `clean` (2 minor; receipt `2026-12-24T02:33:57Z`).
- `fit` (`rottenmanicuresynergyunclad`): `clean` (4 minor + 1 out-of-diff comment follow-up; receipt `2026-12-24T02:33:56Z`).
- `test` (`untidyunderpaidoverallfasting`): `clean` (2 minor; receipt `2026-12-24T02:34:30Z`).
- `performance` (`aneurismbrittlesqueakspoken`): `clean` (0 remaining; receipt `2026-12-24T02:35:15Z`).
- Non-blocking minor observations retained without modifying reviewed code: unused `StateMachineContext` import and redundant `export type { SandboxUpdateStep, UpdateControllerSnapshot }` in `host-env.ts`, `createSandboxHost` header comment moved into `host-env.ts`, cosmetic extra blank line in `rail-virtual-groups-dom.ts:125`, no dedicated `isPosting()` unit test, `-tags browser` tests omitted per ticket scope, and out-of-diff comment at `rail-virtual-groups-model.ts:2`.

Decisions:
- Kept `CallKind`/`Call`/`Current` private inside `host.ts` and `VirtualDrag` private inside `rail-virtual-groups.ts` so helper modules only export symbols actually consumed across the boundary.
- Exported `isRecord` and `none` from `host-env.ts` solely for `host.ts` consumption without re-exporting them on `host.ts`.

