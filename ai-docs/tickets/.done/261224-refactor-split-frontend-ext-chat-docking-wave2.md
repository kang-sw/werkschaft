---
title: Wave 2 프론트엔드 ext-chat·글로벌 도킹 TS 2종 기계적 분할 (chat-view·global-docking)
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-feat-ext-chat-ui-polish-and-mail-docked-header: "prerequisite already merged & .done/ @ b6aa00844d11; ext-chat/controller.ts deferred to Office (7043)=a"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 43cef1cae7ba4656
sage-review-completeness-reviewed: 43cef1cae7ba4656
completed: 2026-12-24
---

# Wave 2 Mechanical Split: Frontend Ext-Chat & Global Docking TS (`chat-view.ts`, `global-docking.ts`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), after `261224-feat-ext-chat-ui-polish-and-mail-docked-header` merged on `develop @ b6aa00844d11` (status `.done/`, and Office Main confirmed `확장`'s queued `(7043)=a` Mail UI live-source overhaul touches ONLY `ext-chat/controller.ts`, leaving `chat-view.ts` and `global-docking.ts` untouched), two remaining unblocked Frontend TypeScript production files exceed `35 KiB` (`35,840 B`) and are LF-only (`0` CR bytes):

1. `agents-plugin-tool/frontend/src/ext-chat/chat-view.ts` (`46,699 B`, `523` lines, LF-only `0` CR, SHA-256 `25cbc07f5c8c79de1019b362091714d58ec9e20ac74488fcd86f5951bf5b809d`; `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv:177` `RoomPane.constructor` and `:234` `RoomPane.constructor.this.timeline.onscroll`).
   - Public exports: `Composer` and `type SubmittedValues` re-exports (`:16-17`), `Attempt` (`:33`), `RowPlace` (`:46`), `RoomOptions` (`:47`), `RoomPane` (`:48`, constructor `:68-91`, `this.timeline.onscroll` `:78`), `cleanPaneCap` (`:391`), `PaneView` (`:392`), `ChatPane` (`:441`), `ChatView` (`:442`).
   - Byte anatomy: imports/re-exports `:1-18` (`1,266 B`), preamble helpers/interfaces `:19-47` (`2,673 B`), `RoomPane` `:48-388` (`31,751 B`), `cleanPaneCap`+`PaneView` `:389-440` (`3,538 B`), `ChatPane`+`ChatView` `:441-523` (`7,471 B`).
   - Why pure top-level 2-way cut fails both size and acyclicity: extracting `PaneView`+`ChatView` (`:389-523`, `11,009 B`) still leaves `RoomPane` alone at `31,751 B` (`> 30,720 B`), AND moving `ChatView` (which calls `new RoomPane(...)` at `:518`) or `PaneView<P extends RoomPane>` (`:392`) into a sibling while re-exporting them from `chat-view.ts` would create a circular import with `RoomPane` (which must remain in `chat-view.ts` for `allowlist.tsv:177,234`).
   - Clean acyclic cut: keep `RoomPane` (with `RoomPane.constructor` and `this.timeline.onscroll` intact), `PaneView`, and `ChatView` in `chat-view.ts`, and extract stateless DOM/formatting/projection helpers (`chat-view-render.ts`) and message pagination/backfill/delivery helpers (`chat-view-io.ts`) into leaf sibling modules under `agents-plugin-tool/frontend/src/ext-chat/` (1-way DAG `chat-view.ts -> {chat-view-render.ts, chat-view-io.ts}`; zero cycles).
   - `frontend/build.mjs:79-85` scans ONLY top-level `frontend/src/*.ts` (`ext-chat-drawer.ts` bundles `ext-chat/*` into git-ignored `ext-chat-drawer.mjs`), so new siblings under `frontend/src/ext-chat/` emit zero extra bundles (zero filename delta vs pre-edit baseline; `99/99` on current HEAD).
   - Direct importers (7 files): `frontend/src/ext-chat/{controller.ts,snapshot.ts,hub.test.ts,core.test.ts,view-lifecycle.test.ts,snapshot.test.ts,chat-ux.test.ts}` (browser bundle coverage: `internal/wsdashboard/chat_view_browser_test.go:24,84` / `testdata/chat-view.browser.cjs`, gated by `//go:build browser`).
2. `agents-plugin-tool/frontend/src/global-docking.ts` (`40,292 B`, `906` lines, LF-only `0` CR, SHA-256 `78b3bde73d5ec5ca2fa0de1535effa1fa81ffcb96a4966ec13b083f37b9756e8`; `0` `allowlist.tsv` rows).
   - Public exports: `GlobalDockingBridge` (`:15`), `GlobalDockingController` (`:39`), `createGlobalDocking` (`:157`), plus `Window` augmentation/runtime install (`:59-64`, `:903-906`, setting `window.createGlobalDocking` and `window.installTrackerDocking`). Existing sibling imports in `global-docking.ts`: `./lib/global-docking-contract.ts` (`:1`), `./lib/tracker-docking.ts` (`:2`), `./lib/global-docking-lifecycle.ts` (`:3`), and `./lib/residency-ledger.ts` (`:4`).
   - Byte anatomy: imports/types/interfaces `:1-83` (`3,253 B`), 11 top-level pure helpers `:84-156` (`3,164 B`), `createGlobalDocking` `:157-900` (`33,725 B`), `window` install `:901-906` (`150 B`).
   - Why pure top-level cut at `:156` is insufficient: `createGlobalDocking` (`:157-900`) alone is `33,725 B` (`3,005 B` over `30,720 B`). Extract internal types (`GlobalDockingBridge`, `Panel`, `Snapshot`, `Mutation`, `Picker`, `Adapter`, `Live`, `Mode`, `Target`, `Request`), top-level pure helpers (`:84-156` + `drawerSpec` `:578-584` + `selectCatalogPanels` `:267-274` + `isValidAdapter` `:875-880`), the self-contained per-instance SSE-intercepting write channel (`createDockWriteChannel` from `:418-485`, encapsulating `pending` per instance), and the parameterized host transfer/float/dock ops (`createDockTransferOps` from `:506-703`) into `agents-plugin-tool/frontend/src/lib/global-docking-helpers.ts` (MUST live under `frontend/src/lib/` because `frontend/build.mjs:79-85` treats every top-level `frontend/src/*.ts` as a separate bundle entry; placing helpers under `src/lib/` bundles them cleanly into existing git-ignored `global-docking.mjs` and `global-docking-classic.mjs` at `build.mjs:285-289,624` with zero extra bundles).
   - Direct importers/readers: `frontend/src/ext-chat/hub.test.ts:4-5`, `frontend/src/global-docking.test.ts:7,22`, `internal/wsdashboard/{script_bundles.go:19,24,pages.go:904,global_docking_asset_test.go,global_docking_test.go,global_docking_browser_test.go,tracker_docking_browser_test.go}`.

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Pure acyclic intra-directory / `src/lib/` TypeScript helper extraction with 100% runtime & type export parity on `chat-view.ts` and `global-docking.ts`, exact `99/99` generated bundle filename parity, and zero behavioral or DOM changes.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split both TS files into acyclic `<= 30,720 B` LF-only TS modules without mutating `allowlist.tsv`, `frontend/build.mjs`, `pages.go`, or `.gitattributes`.
- **Zero `blocked-by:`:** Completely disjoint from all 25 active `ready/` tickets (including `261224-refactor-split-frontend-ts-wave2-batch3a` and all `pages.go` Dashboard JS tickets) and from Office `(7043)=a` (`ext-chat/controller.ts` is explicitly untouched).
- **`(7158)` [technical] Concrete byte-budgeted acyclic extraction seams (auto-confirmed per `(6927)=a`, `(6928)=a`, `pref.ticket-settlement-autonomy`):**
  - **`ext-chat/chat-view.ts` (`46,699 B` -> 3 files, all `<= 30,720 B`, 1-way DAG `chat-view.ts -> {chat-view-render.ts, chat-view-io.ts}`):**
    - Retain `RoomPane` (including `RoomPane.constructor` `:68-91` and `this.timeline.onscroll` `:78` verbatim for `allowlist.tsv:177,234`), `cleanPaneCap`, `PaneView`, `ChatPane`, and `ChatView` in `chat-view.ts` (`~27.4 KiB`, `> 3 KiB` headroom under `30,720 B`), using **explicit named re-exports** (never `export *`) for `Attempt`, `RowPlace`, `Composer`, and `type SubmittedValues` so `chat-view.ts` maintains 100% runtime & type export parity with zero circular imports.
    - Extract `agents-plugin-tool/frontend/src/ext-chat/chat-view-render.ts` (`~16–18 KiB`, zero harness tokens): preamble formatting/key/avatar helpers (`dayFormat`/`dayLabel`, `TimelineRow`, `messageRowKey`, `timelineKey`, `Attempt`, `you`, `clock`, `minuteOf`, `roomPicture`, `pictureKey`, `ownMessage`, `RowPlace` from `:19-46`, preserving disjoint `msg:`/`date:`/`unread` key domains per `f6e63e5a` and epoch-minute `minuteOf` per `8db44cc8`), timeline projection builders (`buildTimelineRows`, `computeRowPlaces` from `:222-231`), message/member/pref/room-list DOM builders (`renderMessageRow` `:232-270`, `renderPrefControls` `:146-165`, `openEditDialog`/`openMembersPanel`/`renderMemberRow` `:275-296`, `bindRoomDropZone` `:93-100`, `renderRoomListItem` `:492-508`). Note: `dayFormat` (`:20`) remains a pure UI-language-keyed `Intl.DateTimeFormat` memo with zero cross-instance room state.
    - Extract `agents-plugin-tool/frontend/src/ext-chat/chat-view-io.ts` (`~7–9 KiB`, zero harness tokens): parameterized message history pagination/backfill/anchor-revalidation fetch (`fetchRoomMessages` from `RoomPane.load` `:170-210`) and pending-message factory + send/retry error settlement (`createPendingMessage`, `deliverMessageAttempt` from `RoomPane.submit`/`sendAttempt` `:342-366`), importing only `type { Attempt }` from `./chat-view-render.ts` (strictly acyclic).
  - **`global-docking.ts` (`40,292 B` -> 2 files, both `<= 30,720 B`, 1-way DAG `global-docking.ts -> lib/global-docking-helpers.ts`):**
    - Retain `GlobalDockingController`, `createGlobalDocking`, `declare global { interface Window ... }`, bottom `window` installs (`:903-906`), core instance maps/state (`adapters`, `targets`, `owners`, `deferred`, `availableSlots`, `disposed`, `suspended`, `generation`), `syncVisibility`, `reconcile` (preserving per-reconcile `residencyLedgerFor(win)` lookup at `:389` per `e162a7c7`), `enqueue`, `launch`, `open`, `removeGlobalPanel`, `registerGlobalTarget`, `suspend`, and returned controller methods (`menuChanged(id, moved)` and read-only `menuItems` ordering per `25e21e68`) in `global-docking.ts` (`~22–24 KiB`, `> 6 KiB` headroom under `30,720 B`), with explicit `export type { GlobalDockingBridge } from "./lib/global-docking-helpers.ts"` (never `export *`).
    - Extract `agents-plugin-tool/frontend/src/lib/global-docking-helpers.ts` (`~18–21 KiB`, zero harness tokens, strictly under `frontend/src/lib/`): `GlobalDockingBridge` + internal types (`Panel`, `Snapshot`, `Mutation`, `Picker`, `Adapter`, `Live`, `Mode`, `Target`, `Request` from `:8-83`), all 11 pure top-level helpers (`handles`, `valid`, `identity`, `pair`, `slot`, `newPanelId`, `pickerId`, `cleanup`, `release`, `captureFocus`, `moveRoot` from `:84-156`) plus pure `drawerSpec` (`:578-584`), `selectCatalogPanels` (`:267-274`), and `isValidAdapter` (`:875-880`), per-instance SSE-intercepting write channel factory `createDockWriteChannel(bridge, isDisposed)` (`intercept` + `write` from `:418-485`, encapsulating `pending` per instance with zero module-level mutable state), and parameterized host transfer/float/dock ops `createDockTransferOps(ctx)` (`reveal`, `restoreSource`, `transfer`, `float`, `dock` from `:506-703`).
- **Rejected:** Moving `PaneView`/`ChatView` out of `chat-view.ts` while re-exporting them from `chat-view.ts` (creates a circular import with `RoomPane`, which must stay in `chat-view.ts` for `allowlist.tsv:177,234`); rewriting `RoomPane` into an inheritance hierarchy (`extends` base class); using `export *` re-exports (would risk leaking internal helpers onto public module surfaces); placing `global-docking` helper files at top-level `frontend/src/*.ts` (would emit spurious esbuild bundles via `build.mjs:79-85`); modifying `allowlist.tsv`, `build.mjs`, `controller.ts`, `pages.go`, or `.gitattributes`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Strict behavioral equivalence (`T0`): exact runtime & type export parity on both `frontend/src/ext-chat/chat-view.ts` and `frontend/src/global-docking.ts` (explicit named re-exports only, never `export *`); strictly acyclic module DAG; zero module-level mutable state leaks across `createGlobalDocking()` / `RoomPane` instances.
- Every modified and added `.ts` file must be strictly `<= 30,720 B` (`30 KiB`) and LF-only (`0` CR bytes).
- Keep `RoomPane.constructor` and `RoomPane.constructor.this.timeline.onscroll` in `frontend/src/ext-chat/chat-view.ts` so `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv:177,234` requires ZERO edits.
- Place any extracted `global-docking` helper module(s) strictly under `agents-plugin-tool/frontend/src/lib/` so `frontend/build.mjs:79-85` emits ZERO extra generated bundles (zero filename delta vs pre-edit baseline; `99/99` `.mjs` files in `agents-plugin-tool/internal/wsdashboard/assets/generated/` on current HEAD).
- New filenames must contain zero harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`); verify `TestCommonCodeHasNoHarnessNameBranch`.
- Do NOT touch `frontend/src/ext-chat/controller.ts` (owned by Office `(7043)=a`), `frontend/build.mjs`, `pages.go`, `script_bundles.go`, `allowlist.tsv`, or `.gitattributes`.
- `ext-chat-drawer.mjs`, `global-docking.mjs`, and `global-docking-classic.mjs` are git-ignored under `agents-plugin-tool/internal/wsdashboard/assets/generated/` (only `PLACEHOLDER`, `companion-stage-window.mjs`, and `gallery-scenery.mjs` are tracked); verify `git status` after `frontend build` shows zero unexpected tracked bundle diffs.

## Affected Files

- `agents-plugin-tool/frontend/src/ext-chat/chat-view.ts` (modify)
- `agents-plugin-tool/frontend/src/ext-chat/chat-view-render.ts` (add)
- `agents-plugin-tool/frontend/src/ext-chat/chat-view-io.ts` (add)
- `agents-plugin-tool/frontend/src/global-docking.ts` (modify)
- `agents-plugin-tool/frontend/src/lib/global-docking-helpers.ts` (add)

## Prior Decisions

- `261127-refactor-split-oversized-multi-responsibility-files` (2026-12-24, Decisions): "Owner Wave 2 authorization ((6927)=a, (6928)=a): 2-wave Bucket A production split targeting <= 30 KiB in disjoint parallel child tickets, T0 transparent, zero .gitattributes edits." — bearing: supports
- `45dd181a` (2026-12-24, commit): "Wave 2 Batch 3 TS split kept allowlist-pinned controllers in original modules and placed helper extractions under src/lib/ with zero allowlist.tsv edits." — bearing: supports
- `261224-feat-ext-chat-ui-polish-and-mail-docked-header` (2026-12-24, commit): "RowPlace.timed compares whole epoch minutes (minuteOf) because formatting per loaded row on each render built a new Intl formatter every time." — bearing: constrains
- `f6e63e5a` (2026-12-22, commit): "Keep timeline row keys in disjoint domains (msg:, date:, unread) so arbitrary adapter message ids cannot collide with separator keys; visibleMessage() reads RoomPane node map via messageRowKey." — bearing: constrains
- `25e21e68` (2026-12-24, commit): "DockAdapter.menu extension items precede catalog write checks; bridge learns every arrival, departure, and rollback via menuChanged(id, moved)." — bearing: constrains
- `e162a7c7` (2026-12-17, commit): "Resolve residencyLedgerFor(win) once per reconcile near deferred admission instead of caching at createGlobalDocking construction time." — bearing: constrains
- `261216-feat-ext-chat-mail-hub-multi-instance-docking` (2026-12-16, Decisions): "Extension Chat/Mail docking uses the shared #bgal global docking host contract and document-level hub without altering global_panels.go schema." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 2 existing TS files split into 5 TS modules under agents-plugin-tool/frontend/src/{ext-chat,lib}/ |
| scope.surface | internal | Private module decomposition under ext-chat/ and lib/ (build.mjs#L79-L85); public exports and 99/99 bundle filenames unchanged |
| scope.new_public_symbol | no | All existing runtime/type exports remain on chat-view.ts and global-docking.ts via explicit named re-exports |
| scope.new_type_contract | no | Existing RoomPane, PaneView, ChatView, RoomOptions, GlobalDockingBridge, GlobalDockingController, and createGlobalDocking signatures unchanged |
| scope.test_surface | existing | Existing Node TS suites (196 tests across global-docking.test.ts + 5 ext-chat/*.test.ts), npm run verify, and Go asset/harness tests |
| complexity.reuse_points | confirmed | Follows Wave 2 TS sibling/src-lib extraction idiom (45dd181a, 261224-refactor-split-frontend-ts-wave2-batch3a) and build.mjs#L79-L85 non-recursive entry discovery |
| complexity.side_effect_risk | moderate | Mechanical extraction of stateful DOM/IO helpers in RoomPane (chat-view.ts#L48-L388) and closure-scoped write/transfer ops in createGlobalDocking (global-docking.ts#L157-L900) with zero Go/allowlist edits |
| risk.correctness | moderate | Must preserve allowlist.tsv#L177,L234 scroll bindings, disjoint timeline keys (f6e63e5a), per-reconcile residencyLedgerFor(win) (global-docking.ts#L389), and per-instance SSE pending isolation (global-docking.ts#L420-L485) |
| risk.fit | low | Directly follows Wave 1/Wave 2 TS split pattern and build.mjs#L79-L85,L285-L289 bundling layout |
| risk.test | moderate | Verified by npm run verify (typecheck, test, test:node, contract), targeted node --test (196 tests), Go asset/harness tests, and generate-package-assets.py --check; zero new test files |
| risk.security_or_contract | moderate | Preserves T0 transparent export and 99/99 bundle parity, 0 allowlist.tsv changes, LF-only EOL, and zero harness tokens in new filenames |

## Phases

### Phase 1: Split `chat-view.ts` and `global-docking.ts` into acyclic <= 30 KiB TypeScript modules

1. **Split `agents-plugin-tool/frontend/src/ext-chat/chat-view.ts` (`46,699 B`)** into 3 acyclic `<= 30,720 B` LF-only modules under `agents-plugin-tool/frontend/src/ext-chat/`:
   - Keep `RoomPane` (including `RoomPane.constructor` `:68-91` and `this.timeline.onscroll` `:78` verbatim so `allowlist.tsv:177,234` needs zero edits), `cleanPaneCap`, `PaneView`, `ChatPane`, and `ChatView` in `chat-view.ts` (`<= 30,720 B`), preserving all existing public runtime/type exports (`Composer`, `type SubmittedValues`, `Attempt`, `RowPlace`, `RoomOptions`, `RoomPane`, `cleanPaneCap`, `PaneView`, `ChatPane`, `ChatView`) via explicit named re-exports only (no `export *`).
   - Extract formatting/key/avatar helpers (`dayFormat`/`dayLabel` — keeping `dayFormat` as a pure UI-language-keyed `Intl.DateTimeFormat` memo with zero cross-instance room state, `TimelineRow`, `messageRowKey`, `timelineKey`, `Attempt`, `you`, `clock`, `minuteOf`, `roomPicture`, `pictureKey`, `ownMessage`, `RowPlace`), pure timeline projection (`buildTimelineRows`, `computeRowPlaces`), and stateless DOM/dialog builders (`renderMessageRow`, `renderPrefControls`, `openEditDialog`, `openMembersPanel`, `renderMemberRow`, `bindRoomDropZone`, `renderRoomListItem`) into `agents-plugin-tool/frontend/src/ext-chat/chat-view-render.ts` (`<= 30,720 B`).
   - Extract message pagination/backfill/anchor-revalidation fetch (`fetchRoomMessages`) and pending-message/send-attempt helpers (`createPendingMessage`, `deliverMessageAttempt`) into `agents-plugin-tool/frontend/src/ext-chat/chat-view-io.ts` (`<= 30,720 B`).
   - Verify strictly acyclic 1-way imports (`chat-view.ts -> {chat-view-render.ts, chat-view-io.ts}`; `chat-view-io.ts -> type { Attempt } from chat-view-render.ts` only) and confirm `frontend/src/ext-chat/controller.ts` is untouched.
2. **Split `agents-plugin-tool/frontend/src/global-docking.ts` (`40,292 B`)** into 2 acyclic `<= 30,720 B` LF-only modules:
   - Keep `GlobalDockingController`, `createGlobalDocking`, `declare global { interface Window ... }`, `window.createGlobalDocking` / `window.installTrackerDocking` installs (`:903-906`), core per-instance state maps, `menuChanged(id, moved)` / read-only `menuItems` ordering (`:168-179,889`), `syncVisibility`, `reconcile` (retaining per-reconcile `residencyLedgerFor(win)` lookup at `:389`), `enqueue`, `launch`, `open`, `removeGlobalPanel`, `registerGlobalTarget`, `suspend`, and explicit named type re-export `export type { GlobalDockingBridge } from "./lib/global-docking-helpers.ts"` in `global-docking.ts` (`<= 30,720 B`).
   - Extract `GlobalDockingBridge` + internal types, all 11 pure top-level helpers (`:84-156`) + `drawerSpec` + `selectCatalogPanels` + `isValidAdapter`, the per-instance SSE-intercepting write channel factory `createDockWriteChannel` (`intercept` + `write` from `:418-485`, zero module-level mutable state), and parameterized host transfer/float/dock ops `createDockTransferOps` (`reveal`, `restoreSource`, `transfer`, `float`, `dock` from `:506-703`) into `agents-plugin-tool/frontend/src/lib/global-docking-helpers.ts` (`<= 30,720 B`, strictly under `frontend/src/lib/` so `build.mjs:79-85` emits zero extra bundles).
   - Verify strictly acyclic 1-way imports (`global-docking.ts -> lib/global-docking-helpers.ts -> {lib/global-docking-contract.ts, lib/global-docking-lifecycle.ts}`) and zero module-level mutable state leaks across controller instances.
3. **Verify:**
   - All 5 modified/added `.ts` files are strictly `<= 30,720 B`, LF-only (`0` CR bytes), acyclic, contain zero harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`) in new filenames, preserve exact runtime & type export parity on `chat-view.ts` and `global-docking.ts`, and leave `allowlist.tsv`, `frontend/build.mjs`, `frontend/src/ext-chat/controller.ts`, `pages.go`, `script_bundles.go`, and `.gitattributes` untouched.
   - `npm run --prefix agents-plugin-tool/frontend typecheck`
   - Targeted Node TS tests (196 tests):
     `node --test agents-plugin-tool/frontend/src/global-docking.test.ts agents-plugin-tool/frontend/src/ext-chat/chat-ux.test.ts agents-plugin-tool/frontend/src/ext-chat/core.test.ts agents-plugin-tool/frontend/src/ext-chat/hub.test.ts agents-plugin-tool/frontend/src/ext-chat/snapshot.test.ts agents-plugin-tool/frontend/src/ext-chat/view-lifecycle.test.ts`
   - `npm run --prefix agents-plugin-tool/frontend build` (via `ws/exec.locked`, confirming zero filename delta against pre-edit baseline — `99/99` `.mjs` files in `agents-plugin-tool/internal/wsdashboard/assets/generated/` on current HEAD — and zero unexpected tracked changes in `git status`)
   - `npm run --prefix agents-plugin-tool/frontend verify` (via `ws/exec.locked`, executing `typecheck`, `test`, `test:node`, and `contract` = `TestFrontendSourceContract|TestJSTestwaitRatchet`)
   - `(cd agents-plugin-tool && go test -count=1 -run '^(TestGlobalDocking(OptionalModule|BundlePlacement|DataCompatibility)|TestDashboardAssetSourceAssembly)' ./internal/wsdashboard)`
   - `(cd agents-plugin-tool && go test -count=1 -run '^TestCommonCodeHasNoHarnessNameBranch$' ./internal/wsagent)`
   - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
   - Note: `//go:build browser` suites (`chat_view_browser_test.go`, `global_docking_browser_test.go`, `tracker_docking_browser_test.go`) are intentionally excluded from Phase 1's default verification gate for this T0 mechanical split (opt-in browser lane only).

### Result (be0b5a620f) - 2026-12-24

- **What landed (T0 transparent pure 5-file TS split, zero `allowlist.tsv` / `build.mjs` / `controller.ts` / `pages.go` / `script_bundles.go` / `.gitattributes` edits):**
  - Initial split commit `a1cf05ecce43c418942fe1bcbc7717567514a624`:
    - `agents-plugin-tool/frontend/src/ext-chat/chat-view.ts` (`46,699 B` -> `30,550 B`, LF-only `0` CR) retaining `RoomPane` (including `RoomPane.constructor` and `this.timeline.onscroll` verbatim for `allowlist.tsv:177,234`), `cleanPaneCap`, `PaneView`, `ChatPane`, `ChatView`, and explicit named re-exports (`Composer`, `type SubmittedValues`, `type Attempt`, `type RowPlace`).
    - `agents-plugin-tool/frontend/src/ext-chat/chat-view-render.ts` (`18,993 B`, `0` CR): `dayFormat`/`dayLabel`, `TimelineRow`, `messageRowKey`, `timelineKey`, `Attempt`, `you`, `clock`, `minuteOf`, `roomPicture`, `pictureKey`, `ownMessage`, `RowPlace`, `buildTimelineRows`, `computeRowPlaces`, `bindRoomDropZone`, `renderPrefControls`, `renderMessageRow` (lazy `getAttempt`), `openEditDialog`, `renderMemberRow`, `openMembersPanel`, `renderRoomListItem`, `syncMuteButton`, `updateTimelineList`, `findVisibleMessage`, `initChatSidebar`, `shedPaneDom`.
    - `agents-plugin-tool/frontend/src/ext-chat/chat-view-io.ts` (`7,201 B`, `0` CR): `fetchRoomMessages`, `createPendingMessage`, `deliverMessageAttempt`, `buildSendPayload`, `mutateRoomMessage`, `markRoomRead`.
    - `agents-plugin-tool/frontend/src/global-docking.ts` (`40,292 B` -> `22,916 B`, `0` CR) retaining `GlobalDockingController`, `createGlobalDocking`, `declare global`, `window` installs, per-reconcile `residencyLedgerFor(win)`, `menuChanged`/`menuItems` ordering, and explicit `export type { GlobalDockingBridge }`.
    - `agents-plugin-tool/frontend/src/lib/global-docking-helpers.ts` (`20,383 B`, `0` CR, under `frontend/src/lib/`): `GlobalDockingBridge` + internal types, all 11 pure top-level helpers + `drawerSpec` + `selectCatalogPanels` + `isValidAdapter`, per-instance `createDockWriteChannel`, and parameterized `createDockTransferOps`.
  - Round 1 repair commit `be0b5a620f4bf5f51126e376b76272e2c384f0fe`: passed `onBackfill(cursor, exhausted)` into `fetchRoomMessages` (called immediately after `/backfill` resolves, before `isCurrent()` and follow-up `/messages`) and removed the unconditional post-await `backfillCursor`/`backfillExhausted` writeback in `RoomPane.load` (`chat-view.ts` `30,562 B` / `0` CR, `chat-view-io.ts` `7,116 B` / `0` CR).
- **Verification on final code HEAD `be0b5a620f4bf5f51126e376b76272e2c384f0fe`:**
  - All 5 `.ts` files `<= 30,720 B` (`chat-view.ts` `30,562 B`, `chat-view-render.ts` `18,993 B`, `chat-view-io.ts` `7,116 B`, `global-docking.ts` `22,916 B`, `lib/global-docking-helpers.ts` `20,383 B`), `CR=0`, zero harness tokens in new filenames, zero `export *`, strictly acyclic DAG, 100% export parity against base `ecbc90af7f54572fdc8aa5b71af06d447e0d0fc6`.
  - `npm run --prefix agents-plugin-tool/frontend typecheck`: pass (exit 0, via `verify` and standalone pre-repair).
  - Targeted `node --test` (196 tests across `global-docking.test.ts` + 5 `ext-chat/*.test.ts`): `196/196` pass.
  - `npm run --prefix agents-plugin-tool/frontend build && npm run --prefix agents-plugin-tool/frontend verify` (via non-exclusive `ws/exec.locked`, `exec_ripcord-savor-gyration`): pass (exit 0; `99/99` `.mjs` bundles unchanged; `npm test` `5264/5267` pass, `3` skipped, `0` fail; `test:node` `2500/2503` pass + `57/57` + `1/1`; `contract` `TestFrontendSourceContract|TestJSTestwaitRatchet` ok `6.191s`).
  - Targeted Go/asset checks (unchanged Go/package assets since `a1cf05ecce43`): `TestGlobalDocking(OptionalModule|BundlePlacement|DataCompatibility)|TestDashboardAssetSourceAssembly` ok `3.971s`, `TestCommonCodeHasNoHarnessNameBranch` ok `2.935s`, `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` exit 0.
- **Review (full, clamped `:large` -> `:medium` under worker tier cap; R2 receipts over `ecbc90af7f54572fdc8aa5b71af06d447e0d0fc6..be0b5a620f4bf5f51126e376b76272e2c384f0fe`):**
  - Round 1: `code-review-fit` clean (2 minor), `code-review-performance` clean (1 minor + escalation), `code-review-correctness` non-clean (1 Important: `backfillCursor`/`backfillExhausted` commit timing + escalation), `code-review-test` non-clean (1 Important: same + escalation). Fixed in `be0b5a620f4bf5f51126e376b76272e2c384f0fe`.
  - Round 2 (all 4 fresh `read-only` receipts `clean`): `code-review-correctness` (`f8e3052d-01-findings.md`), `code-review-fit` (`bc010554-01-findings.md`, 2 minor), `code-review-performance` (`668ca048-01-findings.md`), `code-review-test` (`25a378eb-01-findings.md`, 5 minor). All 4 emitted `escalation:` lines relayed verbatim in the worker terminal report (`escalated_lenses: correctness, performance`).
- **Omitted:** `//go:build browser` suites (`chat_view_browser_test.go`, `global_docking_browser_test.go`, `tracker_docking_browser_test.go`) excluded per Phase 1 plan (opt-in browser lane only). Reviewer lenses clamped `:large` -> `:medium` (worker runs on Gemini Helium High = `medium` tier).


## Resolution (2026-12-24)

completed Wave 2 mechanical T0 5-file TS split of chat-view.ts and global-docking.ts (a1cf05ecce43) + onBackfill timing repair (be0b5a620f4b), verified by frontend build/verify (99/99 bundles) and 4/4 clean Round 2 read-only review receipts (medium-clamped; escalation relayed)
