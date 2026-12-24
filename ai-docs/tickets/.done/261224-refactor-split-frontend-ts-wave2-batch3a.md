---
title: Wave 2 프론트엔드 TS 4종 기계적 파일 분할 (remote-chat/broker·studio workspace/sm-session·scenery/sky-base)
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-refactor-split-frontend-ts-wave2-batch1: sibling
  261224-refactor-split-frontend-ts-wave2-batch2: sibling
  261224-refactor-split-claude-import-picker-wave2: sibling (excluded)
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: eb0aeb8b9257b757
sage-review-design-reviewed: eb0aeb8b9257b757
completed: 2026-12-24
---

# Wave 2 Mechanical Split: Frontend TS Batch 3A (broker, studio workspace/sm-session, sky-base)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), four remaining oversized first-party TypeScript modules under `agents-plugin-tool/frontend/src/` exceed `35 KiB` (`35,840 B`) and are completely disjoint from Wave 1, all `ready/` tickets on this branch (including `261224-refactor-split-frontend-ts-wave2-batch1`), and parallel unmerged branches (pending `261224-refactor-split-frontend-ts-wave2-batch2` and pending `261224-feat-ext-chat-ui-polish-and-mail-docked-header`, which leaves `frontend/src/remote-chat/*` untouched):

1. `agents-plugin-tool/frontend/src/remote-chat/broker.ts` (`40,418 B`, `816` lines, LF-only via `.gitattributes:9` `* text=auto eol=lf`, 0 CR bytes) — `export class RemoteChatBroker` (`L81..816`), already delegates to sibling helpers `broker-members.ts` (`prepareConversationMembers` context bag at `L4..9`), `broker-messages.ts` (`BrokerMessages` with `HumanMessageContext` at `L7..27`), and `broker-push.ts` (direct-parameter helpers at `L7..46`).
2. `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/workspace.ts` (`40,537 B`, `793` lines, LF-only, 0 CR bytes) — `mountStudioWorkspace(S, api): StudioWorkspace` closure (`L53..793`), already delegates to `createWorkspaceLimbs(...)` (`workspace.ts:226`, defined in `workspace-limbs.ts:8-9` with a narrow lifecycle bag `{ begin, end, activeCue }`).
3. `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/sm-session.ts` (`39,738 B`, `943` lines, LF-only, 0 CR bytes) — top-level constants, exported types, `layered-replay-session.ts` re-exports (`L114..115`), `studioCatalog` (`L159`), and `builtinSimEngine` (`L173`) across `L1..209` (`10,908 B`), followed by `export function createSimSession(deps: SimDeps): SimSession` (`L210..943`, `28,830 B`).
4. `agents-plugin-tool/frontend/src/scenery/sky-base.ts` (`37,365 B`, `931` lines, LF-only, 0 CR bytes) — `createSkyBase` (`L25`) / `createSkyBaseAsync` (`L29`) wrapping internal `assembleSkyBase` (`L25..931`), already built on getter-bag delegation (`createSkyBakeSetup` at `L470`, `bakeStage` at `L472..477`, `liveFrame` at `L479..485`, `warmPreview` at `L487..495`, `differs` at `L523..534`, `supersedes` at `L537..544`).

All four modules have **0 rows** in `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` (`267` lines), live in non-entrypoint subdirectories (`agents-plugin-tool/frontend/build.mjs:79-85` uses non-recursive `fs.readdirSync(srcDir, { withFileTypes: true })` to build direct `frontend/src/*.ts` entrypoints only, emitting into git-ignored `agents-plugin-tool/internal/wsdashboard/assets/generated/*` per `.gitignore:30-31`), require **0 `pages.go` / `script_bundles.go` changes**, and have **0 external bundle-contract changes**. `frontend/src/lib/claude-import-picker.ts` (`48,653 B`) is intentionally isolated into a dedicated sibling ticket (`261224-refactor-split-claude-import-picker-wave2`) due to its single `45,077 B` `mount()` closure.

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Internal TypeScript module decomposition only; all public exports, esbuild output bundles, DOM/runtime behavior, and external contracts remain semantically identical.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split each of the 4 production TypeScript source files into 2 cohesive sibling modules (`8` output `.ts` files total), each strictly `<= 30,720 B` (`30 KiB`) with LF line endings preserved and zero behavioral change.
- **Zero-churn re-exports & existing delegation idioms (`(7050)` auto-confirmed technical seam refinements):**
  - `remote-chat/broker.ts`: extract the heavy private bodies (`receiveEvent` `L399..531`, wave/forwarding engine `L566..744`, `handleRailDrop` body, and optionally `publishRoom` `L361..390`) into a sibling helper (e.g., `broker-receive.ts` or `broker-publish.ts`) using the same narrow host/store/emit context bag established by `broker-members.ts:4-9` and `broker-messages.ts:7-27`. Keep thin delegating public method stubs and the three synchronous pre-enqueue gates (`receive` arrival-credential snapshot at `L391` per `77d85638`, `setForwardingStopped` stop-gate at `L682`, `setMuted` mute-gate at `L713`) on `RemoteChatBroker`, and preserve all public exports (`sanitizeAttribution`, `BrokerClock`, `BrokerOptions`, `BrokerChange`, `ConversationView`, `RemoteChatBroker`) from `broker.ts` so all 35 unique importing files (41 import occurrences: 9 non-test + 25 test under `remote-chat/` plus `frontend/src/remote-chat.ts:8,16`) need zero import changes.
  - `lib/companion-rig-studio-author/workspace.ts`: extract `L311..793` (starting at `function inspector()`, `16,977 B + 23,560 B`) or `L428..793` (starting at `function buildPayload(item: StudioItem)`, `21,520 B + 19,017 B`) into a sibling helper (e.g., `workspace-authoring.ts` or `workspace-pack.ts`) via a typed `WorkspaceCtx` context bag extending the narrow lifecycle-bag delegation pattern of `workspace-limbs.ts:8-9`; preserve `mountStudioWorkspace` export from `workspace.ts` so all 3 unique importers (`frontend/src/companion-rig-studio-author.ts:14`, `pack-sync.test.ts:9`, `workspace-fixture.test.ts:5`) need zero import changes.
  - `lib/companion-rig-studio-author/sm-session.ts`: extract top-level `L1..209` (`10,908 B`: constants `L33..38`, exported types `L40..117`, `layered-replay-session.ts` re-exports `L114..115`, `studioCatalog` `L159`, `builtinSimEngine` `L173`) **plus** the stateless `packURL` / `fetchScript` helper pair (`L532..558`, `1,164 B`, parameterized by `deps.fetch`, touching 0 of the 35 closure-scoped `let` bindings; optionally additional pure stateless helpers if extra headroom is desired) into `sm-session-catalog.ts`, and use **explicit named re-exports** (never `export *`, which would leak internal symbols `errorText`/`responseError`/`IDLE_PLAYBACK`/`Rec`) in `sm-session.ts` so `sm-session.ts` retains its file header comment and stays comfortably `<= 30,720 B` (`~29.9 KiB` with `packURL`/`fetchScript` moved) without refactoring any of its 35 closure-scoped `let` declarations; all 13 unique importers (19 import occurrences across 6 non-test + 6 test files in `companion-rig-studio-author/` and `companion-state-machine/stage-integration.test.ts:9`) need zero import changes.
  - `scenery/sky-base.ts`: extract the bake/fade/tier/`stepBake` block (`L470..748`, `11,426 B`: `createSkyBakeSetup` wiring, `bakeStage`, `liveFrame`, `warmPreview`, `differs`, `supersedes`, fades/ease/`stepBake`) into `sky-base-bake.ts` using the existing getter-bag interface while keeping `L1..469` + `L749..931` (`25,939 B`, including `createSkyDraw`, `moonLighting` at `L773`, and `targetEnvironment` at `L799`) in `sky-base.ts` so synchronous init-time `applyWeatherState()` at `L417` (`-> targetEnvironment() -> moonLighting()`) remains hoist-safe (alternatively, only move `L749..931` if the helper is instantiated before `L417`); preserve `createSkyBase` (`L25`) and `createSkyBaseAsync` (`L29`) exports from `sky-base.ts` so all 8 unique importers (4 non-test + 4 test) need zero import changes.
- **Rejected:** Refactoring `createSimSession`'s 35 mutable closure `let` declarations into a state object when moving `L1..209` plus stateless `packURL`/`fetchScript` (`L532..558`) already achieves `<= 30,720 B` cleanly with zero behavioral risk; using `export * from "./sm-session-catalog.ts"` in `sm-session.ts` (would leak internal helpers onto the public module surface); instantiating an extracted `targetEnvironment`/`moonLighting` helper after `L417` in `sky-base.ts` (would break synchronous init-time `applyWeatherState()`); modifying `frontend/build.mjs` entrypoints or touching `frontend/src/ext-chat/*`, `frontend/src/global-docking.ts`, or `frontend/src/lib/claude-import-picker.ts`.

## Constraints

- Strict behavioral equivalence: mechanical split only — no logic tweaks, no bug fixes, no API/export renames, no CSS/HTML changes.
- Every split output `.ts` file must be strictly `<= 30,720 B` (`30 KiB`) and LF-only (no CRLF introduced).
- Preserve all public exports from each original module (`broker.ts`, `workspace.ts`, `sm-session.ts`, `sky-base.ts`) so existing importers and tests compile unmodified.
- Do not place new helper files directly under `frontend/src/` root (keep each helper in its source subdirectory so `frontend/build.mjs:79-85` non-recursive entrypoint discovery does not emit unintended bundles).
- Do not modify `agents-plugin-tool/internal/wsdashboard/pages.go`, `agents-plugin-tool/internal/wsdashboard/script_bundles.go`, `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv`, `frontend/src/ext-chat/*`, `frontend/src/global-docking.ts`, `frontend/src/lib/claude-import-picker.ts`, or `.gitattributes`.
- Rebuild generated frontend bundles (`npm run --prefix agents-plugin-tool/frontend build`) into git-ignored `agents-plugin-tool/internal/wsdashboard/assets/generated/` without adding new top-level `generated/*.mjs` filenames or altering tracked files outside the 4 modified + 4 added `.ts` files (verify clean `git status` after frontend build).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/)

## Affected Files

- `agents-plugin-tool/frontend/src/remote-chat/broker.ts` (modify) + new sibling `agents-plugin-tool/frontend/src/remote-chat/broker-*.ts` (add)
- `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/workspace.ts` (modify) + new sibling `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/workspace-*.ts` (add)
- `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/sm-session.ts` (modify) + new sibling `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/sm-session-catalog.ts` (add)
- `agents-plugin-tool/frontend/src/scenery/sky-base.ts` (modify) + new sibling `agents-plugin-tool/frontend/src/scenery/sky-base-bake.ts` (add)

## Prior Decisions

- `261127-refactor-split-oversized-multi-responsibility-files` (2026-12-24, Decisions): "Owner Wave 2 authorization ((6927)=a, (6928)=a): 2-wave Bucket A production split targeting <= 30 KiB in 3-5 file disjoint parallel child tickets, T0 transparent." — bearing: supports
- `261224-refactor-split-frontend-ts-wave1` (2026-12-24, Result): "All 3 target TypeScript modules split into 9 sibling modules <= 30,720 B, preserving public re-exports and verified by frontend build, verify, and contract guards." — bearing: supports
- `261223-feat-companion-and-gallery-7scenery-overhaul` (2026-12-24, Result): "Merged 49 pure-FE companion/scenery files (including sky-base.ts) after Owner visual acceptance; preserve exact WebGL2 sky bake and cloud framing behavior." — bearing: constrains
- `ae4a4463` (2026-12-23, commit): "Mirrored 180-degree atlases double density at the same VRAM; wind-chasing rebakes stay limited to narrower rail profiles; bake time and VRAM must stay at Pass 5 level." — bearing: constrains
- `261221-feat-companion-sm-ephemeral-memory` (2026-12-21, Decisions): "Rig Studio (sm-session.ts, sm-panel.ts) never reads from or writes to the live dashboard daemon memory." — bearing: constrains
- `983145b4` (2026-12-21, commit): "Preserve seeded layered replay RNG and studio capture parity across Rig Studio session modules." — bearing: constrains
- `77d85638` (2026-12-08, commit): "Bind queued remote-chat host events in broker.ts to their originating credentials; check source identity when queued work starts and write conditionally with arrival snapshot." — bearing: constrains
- `261204-feat-pinned-gallery-new-page-3d-terrace-window` (2026-12-05, Result): "Aligned GroundAdapter.render(camera, skyBase, layers?) with read-only SkyBaseGroundView contract across scenery modules." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 4 existing TS files under agents-plugin-tool/frontend/src/ split into 8 sibling TS modules |
| scope.surface | internal | Private module decomposition in non-entrypoint subdirs (build.mjs#L79-L85); public exports and bundle filenames unchanged |
| scope.new_public_symbol | no | All existing exports remain on broker.ts, workspace.ts, sm-session.ts, and sky-base.ts via re-exports |
| scope.new_type_contract | no | Existing public interfaces and factory signatures (RemoteChatBroker, mountStudioWorkspace, createSimSession, createSkyBase) unchanged |
| scope.test_surface | existing | Existing TS/Node suites in remote-chat (79), companion-rig-studio-author (99), companion-state-machine (22), scenery (22), plus generated_assets_test.go |
| complexity.reuse_points | confirmed | Mirrors broker-members.ts#L4-L9, broker-messages.ts#L7-L27, workspace-limbs.ts#L8-L9, sm-session.ts#L114-L115 re-exports, and sky-base.ts#L470-L485 getter-bag delegation |
| complexity.side_effect_risk | moderate | Mechanical split of stateful closures and class methods (broker.ts#L81-L816, workspace.ts#L53-L793, sky-base.ts#L470-L748) with zero Go or allowlist.tsv edits |
| risk.correctness | moderate | Shared closure/class state wiring (broker arrival-credential snapshot at broker.ts#L391, workspace gesture/event state, sky-base liveFrame/bakeStage) must preserve exact runtime semantics |
| risk.fit | low | Directly follows Wave 1 TS split (261224-refactor-split-frontend-ts-wave1) and build.mjs#L79-L85 non-recursive subdirectory bundling |
| risk.test | moderate | Verified via npm run verify (typecheck, test, test:node, contract), targeted node --test suites, and generated_assets_test.go; zero new test files |
| risk.security_or_contract | moderate | Preserves T0 transparent bundle contract, 0 allowlist.tsv debt rows, LF-only EOL, and broker.ts#L391 source-credential binding invariant |

## Phases

### Phase 1: Mechanically split broker, studio workspace/sm-session, and sky-base into <= 30 KiB modules

1. **Split `remote-chat/broker.ts`:** Extract the heavy private helper bodies (`receiveEvent` `L399..531`, wave/forwarding engine `L566..744`, `handleRailDrop` body, and optionally `publishRoom` `L361..390`) into a sibling module in `agents-plugin-tool/frontend/src/remote-chat/` following the narrow host/store/emit context style of `broker-members.ts:4-9` and `broker-messages.ts:7-27`. Keep thin delegating public method stubs and the three synchronous pre-enqueue gates (`receive` arrival-credential snapshot at `L391`, `setForwardingStopped` stop-gate at `L682`, `setMuted` mute-gate at `L713`) on `RemoteChatBroker`, keep all existing exports intact on `broker.ts`, and verify no circular runtime initialization order issues.
2. **Split `lib/companion-rig-studio-author/workspace.ts`:** Extract `L311..793` (`inspector`..) or `L428..793` (`buildPayload`..) into a sibling module in `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/` via an explicit typed `WorkspaceCtx` bag extending the delegation style of `workspace-limbs.ts:8-9`. Keep `mountStudioWorkspace` exported from `workspace.ts`.
3. **Split `lib/companion-rig-studio-author/sm-session.ts`:** Extract `L1..209` (`10,908 B`: constants, exported types, `layered-replay-session.ts` re-exports, `studioCatalog`, `builtinSimEngine`) plus stateless `packURL`/`fetchScript` (`L532..558`, `1,164 B`, parameterized by `deps.fetch`) into `sm-session-catalog.ts`, and re-export all public symbols from `sm-session.ts` via explicit named re-exports (never `export *`). Leave the 35 closure `let` bindings of `createSimSession(deps)` untouched in `sm-session.ts` (`<= 30,720 B`).
4. **Split `scenery/sky-base.ts`:** Extract the bake/fade/tier/`stepBake` block (`L470..748`, `11,426 B`: `createSkyBakeSetup` wiring, `bakeStage`, `liveFrame`, `warmPreview`, `differs`, `supersedes`, fades/ease/`stepBake`) into `sky-base-bake.ts` using the existing getter-bag interface while retaining `L1..469` + `L749..931` (`25,939 B`, including `moonLighting` `L773` and `targetEnvironment` `L799`) in `sky-base.ts` so synchronous init-time `applyWeatherState()` (`L417`) stays hoist-safe. Keep `createSkyBase` and `createSkyBaseAsync` exported from `sky-base.ts`.
5. **Verify size cap, EOL, typecheck, build, and tests:**
   - Verify all 8 resulting `.ts` files are `<= 30,720 B` (`wc -c`) and LF-only (0 CR bytes across all 8 files; confirm `git ls-files --eol` reports `w/lf` on tracked/staged files).
   - Run `npm run --prefix agents-plugin-tool/frontend build` (via `ws/exec.locked`; confirm no new top-level `generated/*.mjs` filenames).
   - Run `npm run --prefix agents-plugin-tool/frontend typecheck` (`tsc -p tsconfig.json && tsc -p tsconfig.test.json`).
   - Run targeted Node tests for the 4 affected areas:
     - `node --test agents-plugin-tool/frontend/src/remote-chat/*.test.ts`
     - `node --test agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/*.test.ts`
     - `node --test agents-plugin-tool/frontend/src/lib/companion-state-machine/stage-integration.test.ts`
     - `node --test agents-plugin-tool/frontend/src/scenery/*.test.ts`
   - Run `npm run --prefix agents-plugin-tool/frontend verify` (via `ws/exec.locked`; executes `typecheck`, `test`, `test:node`, and `contract` = `TestFrontendSourceContract|TestJSTestwaitRatchet`).
   - Run targeted Go generated-asset tests: `(cd agents-plugin-tool && go test -count=1 -run '^Test(GeneratedAssetEmbedSmoke|GeneratedAssetDevRoot|RemoteChatAssetRoute|RemoteChatModuleDevRoot|CompanionStageWindowAssetRoute)$' ./internal/wsdashboard)`.
   - Verify `git status` shows only the 4 modified + 4 added `.ts` files and `git diff -- agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` is empty.

### Result (58992d8f) - 2026-12-24

- **Landed commits (`d793ed11..58992d8f` on `impl/develop/crux-polka-rinse`):**
  - `81d03d3f` — Split `agents-plugin-tool/frontend/src/remote-chat/broker.ts` (`24,727 B`, `CR=0`) + `broker-receive.ts` (`20,086 B`, `CR=0`). Extracted `BrokerReceive` (`receiveEvent`, receipt handling, wave/forwarding engine, `handleRailDrop` body), `BrokerClock`, `BrokerChange`, and `sameMember` using narrow context-bag delegation; kept all three synchronous pre-enqueue gates (`receive` arrival-credential snapshot + `source` check, `setForwardingStopped`, `setMuted`) and exact public export surface on `broker.ts`.
  - `b4436412` — Split `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/workspace.ts` (`26,436 B`, `CR=0`) + `workspace-pack.ts` (`19,364 B`, `CR=0`). Extracted `createWorkspacePack(ctx: WorkspacePackContext)` owning pack/SSE/session lifecycle, host message handlers, and pack mutations; preserved exact `mountStudioWorkspace` export and synchronous initialization/listener order.
  - `35be40a8` — Split `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/sm-session.ts` (`29,943 B`, `CR=0`) + `sm-session-catalog.ts` (`11,322 B`, `CR=0`). Extracted constants, exported types, `layered-replay-session.ts` re-exports, `studioCatalog`, `builtinSimEngine`, internal helpers, and stateless `packURL`/`fetchScript`; preserved all 35 closure-scoped `let` bindings untouched and used explicit named value/type re-exports only (no `export *`).
  - `26d0abac` — Split `agents-plugin-tool/frontend/src/scenery/sky-base.ts` (`26,459 B`, `CR=0`) + `sky-base-bake.ts` (`14,351 B`, `CR=0`). Extracted `createSkyBaseBake(gl, ctx: SkyBaseBakeContext)` covering bake/fade/tier/`stepBake`, `pendingTier`, `frameClock`, and bake stats; retained `targetEnvironment`, `moonLighting`, and hoist-safe init-time `applyWeatherState()` in `sky-base.ts`, preserving exact `createSkyBase`/`createSkyBaseAsync` exports.
  - `58992d8f` — Rebuilt and committed the two already git-tracked generated scenery bundles (`agents-plugin-tool/internal/wsdashboard/assets/generated/companion-stage-window.mjs` `578,737 B` and `gallery-scenery.mjs` `1,134,879 B`, both `CR=0`), matching Wave 2 Batch 1 (`580ed8cc69`) and Batch 3 (`45dd181ae1`) precedent on `develop`. Verified exact mechanical parity: all 14 hunks in `companion-stage-window.mjs`, all 14 main-bundle hunks in `gallery-scenery.mjs`, and all 14 hunks inside `gallery-scenery.mjs`'s embedded `scenery_worker_main_default` reflect exclusively the `sky-base.ts` -> `sky-base-bake.ts` + `sky-base.ts` split, with zero new top-level `generated/*.mjs` filenames and zero changes to `allowlist.tsv`, `.gitattributes`, `build.mjs`, or `*.go`.
- **Verification (all passed, 0 failures, 0 warnings):**
  - Byte cap & EOL check: all 8 split `.ts` files `<= 30,720 B` (max `29,943 B`), `CR=0`, `git ls-files --eol` `i/lf w/lf`, strictly acyclic imports.
  - `npm run --prefix agents-plugin-tool/frontend build` (`ws/exec.locked`): built 99 bundles cleanly in 648ms; zero new `generated/*.mjs` filenames; clean `git status` after committing tracked scenery bundles.
  - `npm run --prefix agents-plugin-tool/frontend verify` (`ws/exec.locked`): `typecheck` (0 errors), `npm test` (5,198/5,201 pass, 0 fail, 3 skipped), `test:node` (2,500/2,503 + 57 + 1 pass, 0 fail, 3 skipped), `contract` (`TestFrontendSourceContract|TestJSTestwaitRatchet`, pass).
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: exit 0.
  - `(cd agents-plugin-tool && WS_REQUIRE_FRONTEND_BUILD=1 go test -count=1 -v -run '^Test(GeneratedAssetEmbedSmoke|GeneratedAssetDevRoot|RemoteChatAssetRoute|RemoteChatModuleDevRoot|CompanionStageWindowAssetRoute)$' ./internal/wsdashboard)`: exit 0 (all 5 tests + 33 subtests passed).
- **Review:** Full 4-lens `:large` pre-merge review (`correctness`, `fit`, `test`, `performance`) completed cleanly across Round 1 (`d793ed11..26d0abac`) and Round 2 delta (`26d0abac..58992d8f`), covering exact range `d793ed115e302090b62a0b137720c2231a25b17d..58992d8f711541f5d9cafe94c14572948ca212e4` with 0 Critical/Important findings, 0 escalation signals, and clean authenticated read-only receipts from all four lenses.
- **Decisions:** Committed rebuilt git-tracked `companion-stage-window.mjs` and `gallery-scenery.mjs` (`58992d8f`) to match Wave 2 Batch 1/3 precedent and keep `git status` clean after `npm run build` rather than leaving stale pre-split tracked bundles in git; left the pre-existing unused `studioText` import at `workspace.ts:39` (Fit Minor optional) untouched to preserve strict mechanical-split scope.
