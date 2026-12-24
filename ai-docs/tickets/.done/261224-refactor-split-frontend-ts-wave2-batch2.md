---
title: "frontend/src Wave 2 2차 대형 TypeScript 파일 3종(window-camera·user-alert·ephemeral-audit) 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 2 Batch 1B parallel lane 5 (frontend/src TS)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: afaee6a3cecd9265
sage-review-completeness-reviewed: afaee6a3cecd9265
completed: 2026-12-24
---

# Split Wave 2 Batch 2 Oversized `frontend/src` TypeScript Files (`lib/window-camera.ts`, `user-alert.ts`, `ephemeral-audit.ts`) `<= 30 KiB`

## Background

Three clean production TypeScript files under `agents-plugin-tool/frontend/src/` exceed the repository's `40 KiB` soft / `35 KiB` target size threshold (`agents-plugin-tool/internal/mcp/git_merge_size.go`) with zero `.gitattributes` overrides and minimal contract allowlist churn on `develop @ 77abec7f93b8`:

- `agents-plugin-tool/frontend/src/lib/window-camera.ts` (`47,203 B`, `1,075` lines)
- `agents-plugin-tool/frontend/src/user-alert.ts` (`44,380 B`, `1,266` lines; top-level bundle entry)
- `agents-plugin-tool/frontend/src/ephemeral-audit.ts` (`43,920 B`, `1,400` lines; top-level bundle entry)

Under Owner decisions `(6927)=a` and `(6928)=a` (umbrella `261127-refactor-split-oversized-multi-responsibility-files`), Wave 2 Batch 1B parallel lane 5 splits these 3 TypeScript modules mechanically into 7 cohesive modules each `<= 30 KiB` (`<= 30,720 B`), preserving all re-exported public surfaces, emitted bundle inventory, and runtime behavior.

`agents-plugin-tool/frontend/src/ext-chat/chat-view.ts` (`44,216 B`, `495` lines) is deferred out of this ticket due to active overlap with `261224-feat-ext-chat-ui-polish-and-mail-docked-header` (active Office ticket, not yet on this branch). `agents-plugin-tool/frontend/src/lib/claude-import-picker.ts` (`48,653 B`, `1,416` lines, single `45,077 B` `mount()` closure at `L146..1416`) is also intentionally deferred to a later batch. This ticket is 100% disjoint from Wave 2 Batch 1A `261224-refactor-split-frontend-ts-wave2-batch1` (not yet landed on this branch; parallel Batch 1A covering `command-modal.ts`, `overview-agents.ts`, `ws-view/compiler.ts`, `scenery/ground-meadow-terrain.ts`).

## Decisions

- `(6927)=a` (Owner, 2026-12-24): Execute Bucket A production-first mechanical split in 2 waves (Wave 1 `>= 60 KiB`, Wave 2 `35–60 KiB`); keep Bucket B test files out of scope and do not raise `.gitattributes` size limits.
- `(6928)=a` (Owner, 2026-12-24): Group splits into small 3–5 file parallel child tickets per disjoint lane under `261127-refactor-split-oversized-multi-responsibility-files`.
- **Compatibility tier: T0 (transparent).** Pure TypeScript module decomposition preserving identical bundled `.mjs` entrypoints, exports, DOM behavior, and runtime semantics.
- **Explicit exclusion (`ext-chat/chat-view.ts`):** `agents-plugin-tool/frontend/src/ext-chat/chat-view.ts` is deferred out of this ticket due to active overlap with `261224-feat-ext-chat-ui-polish-and-mail-docked-header` (leave untouched here and revisit in a follow-up Wave 2 split after that work lands).

## Constraints

- **Implementation Conventions (required reading before editing):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/)
- **Top-level bundle entrypoint invariant (`agents-plugin-tool/frontend/build.mjs:79-85`):** `entryPoints()` compiles every top-level non-`.test.ts`/non-`.d.ts` file in `frontend/src/*.ts` into `internal/wsdashboard/assets/generated/<name>.mjs` (non-recursive `readdirSync`). All new helper modules extracted from `user-alert.ts` and `ephemeral-audit.ts` **must** be placed in subdirectories (`frontend/src/lib/`), never at top-level `frontend/src/`, so zero extra `.mjs` entrypoints are emitted.
- Pure mechanical module decomposition only — zero behavioral, UI, scheduling, or styling changes.
- Every modified and newly created TypeScript file must be `<= 30,720 B` (`<= 30 KiB`) on disk and use LF line endings only.
- Keep every leading doc comment attached to the declaration it documents.
- Preserve all public exports from `lib/window-camera.ts`, `user-alert.ts`, and `ephemeral-audit.ts` via re-exports so external callers and unit tests require zero import-path churn.
- **`allowlist.tsv` discipline:**
  - `lib/window-camera.ts`: keep `mountShellCamera` (`allowlist.tsv:18`, `mountShellCamera.chromeHide`) in `lib/window-camera.ts`; update only the single row at `internal/frontendcontract/testdata/allowlist.tsv:19` (`openFrozenOverlay.schedule`) to `frontend/src/lib/window-camera-overlay.ts` (keeping zero net new debt rows).
  - `user-alert.ts` and `ephemeral-audit.ts`: 0 allowlist rows.
- Do not modify `ext-chat/chat-view.ts`, `.gitattributes`, `pages.go`, or test files unless required by a verified build check (none expected).

## Affected Files

- `agents-plugin-tool/frontend/src/lib/window-camera.ts` -> `lib/window-camera.ts` + `lib/window-camera-overlay.ts`
- `agents-plugin-tool/frontend/src/user-alert.ts` -> `user-alert.ts` + `lib/user-alert-controller.ts`
- `agents-plugin-tool/frontend/src/ephemeral-audit.ts` -> `ephemeral-audit.ts` + `lib/ephemeral-audit-popup.ts` + `lib/ephemeral-audit-dom.ts` (or `lib/ephemeral-audit-fetch.ts`)
- `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` (1-row path update at line `19` for `openFrozenOverlay.schedule`)
- Local rebuilt bundles under `agents-plugin-tool/internal/wsdashboard/assets/generated/` (git-ignored at `.gitignore:30`; rebuilt via `npm run --prefix agents-plugin-tool/frontend build` to verify zero new `.mjs` entry files and clean bundling)

## Prior Decisions

- a744f794 (2026-12-24, commit): "Verification passed: frontend typecheck; all 26 ws-view/runtime.test.ts cases (zero skips); focused TestFrontendSourceContract and TestJSTestwaitRatchet; git diff --check." — bearing: supports
- 4f8c9b6b (2026-12-23, commit): "Skipped restoreFocus() in openFrozenOverlay when reason === 'applied' so shCamReview can focus the pinned session iframe" — bearing: constrains
- 5c919688 (2026-12-17, commit): "The shell voice field owns eligibility, push-to-talk and disposal. Its popup exposes active recording state so the early camera Escape handler can cancel dictation before dismissing the dialog." — bearing: constrains
- a8037aad (2026-12-12, commit): "Constraint: frozen UI/postMessage interfaces and frontend/src/lib/window-camera.ts untouched; fix is shell/frame glue only." — bearing: supports
- c5df65a2 (2026-12-12, commit): "Use a pure TypeScript display projection compiled as ESM and a synchronous classic bridge so first render does not race an import." — bearing: supports
- 76c8e398 (2026-12-04, commit): "Fixes Important code-review-lite finding (3001e525-01-findings.md) on agents-plugin-tool/frontend/src/user-alert.ts:709 where non-atomic localStorage/BroadcastChannel claim checks" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Three frontend/src TypeScript files split into 7 files (2 + 2 + 3) plus 1-row allowlist.tsv#L19 path update. |
| scope.surface | internal | frontend/build.mjs#L79-L85 top-level entrypoints and all existing TS module exports are preserved via re-exports. |
| scope.new_public_symbol | no | Existing exports from lib/window-camera.ts, user-alert.ts, and ephemeral-audit.ts remain unchanged. |
| scope.new_type_contract | no | Internal helper modules only; no external API, wire, DOM, or generated bundle contract changes. |
| scope.test_surface | existing | Existing frontend TS unit tests (window-camera, user-alert, ephemeral-audit-logic), frontendcontract, wsdashboard, and wstestutil suites. |
| complexity.reuse_points | confirmed | Existing build.mjs non-recursive top-level entrypoint discovery (#L79-L85) and frontend package.json verify script. |
| complexity.side_effect_risk | moderate | ephemeral-audit.ts extracted slices live inside mount(host) (#L106-L1400) sharing live DOM/timer closure state; window-camera-overlay.ts and window-camera.ts share a deferred function-body live binding. |
| risk.correctness | moderate | Extracting closure-coupled regions from ephemeral-audit.ts mount(host), controller helpers from user-alert.ts, and overlay live bindings from window-camera.ts requires exact state and binding preservation. |
| risk.fit | low | Extracted src/lib/*.ts helper modules match existing frontend/src/lib layout and esbuild transitive bundling without creating new top-level entrypoints. |
| risk.test | moderate | Existing TS unit tests, frontendcontract allowlist checks, and wsdashboard asset route tests cover exports and guards; full browser specs are separate from unit runs. |
| risk.security_or_contract | moderate | Top-level entrypoint inventory (build.mjs#L79-L85), allowlist.tsv#L18-L19 debt ceiling, and user-alert cross-tab claim serialization must remain invariant. |

## Phases

### Phase 1: Mechanically split the 3 `frontend/src` TypeScript files `<= 30 KiB` and rebuild bundles

1. **`lib/window-camera.ts` (`47,203 B`, `1,075` lines):**
   - Cut at the existing section banner `L490` (`// --- shell overlay ---`): retain `L1..489` (`22,404 B`, including `mountShellCamera` at `L163` and `allowlist.tsv:18`) in `lib/window-camera.ts`.
   - Extract `L490..1075` (`24,799 B`, overlay types + `openFrozenOverlay` at `L532` with its 3-line leading doc comment `L529-531`, importing `newCaptureId` / shared types from `window-camera.ts` and sibling modules) into `lib/window-camera-overlay.ts` and re-export from `lib/window-camera.ts`. (Note: `newCaptureId` is invoked inside the `openFrozenOverlay` function body at `L890` rather than at module evaluation time, so the mutual import / re-export is safe under ES live bindings; verify with `build.mjs`, `typecheck`, and `window-camera` tests.)
   - Update `internal/frontendcontract/testdata/allowlist.tsv:19` path to `frontend/src/lib/window-camera-overlay.ts`.
2. **`user-alert.ts` (`44,380 B`, `1,266` lines):**
   - Extract `createUserAlertController` (`L310..1028`, `24,947 B`; controller-only private helpers `defaultTabId`..`writeJsonRecord` live at `L230..309` and may be imported or moved alongside if both files stay `<= 30,720 B`) into `src/lib/user-alert-controller.ts` (subdirectory!).
   - Retain `L1..309` (`10,573 B`) + `L1029..1266` (`8,860 B`, combined `19,433 B`) in `src/user-alert.ts`, re-exporting `createUserAlertController`.
3. **`ephemeral-audit.ts` (`43,920 B`, `1,400` lines):**
   - All three candidate extracted sections live inside the single `mount(host)` closure (`L106..1400`) and access shared closure state (`L107..131`) and module helpers (`L77..104`, `L374..647`); pass explicit state/context parameters to the extracted functions.
   - Extract `// --- Audit Window Rendering ---` (`L648..1072`, `14,516 B`) into `src/lib/ephemeral-audit-popup.ts` (subdirectory!).
   - Also extract either the DOM builders (`L133..272`, `4,702 B` -> `src/lib/ephemeral-audit-dom.ts`, leaving `24,702 B` raw) or fetch logic (`L1073..1207`, `3,875 B` -> `src/lib/ephemeral-audit-fetch.ts`, leaving `25,529 B` raw) into `src/lib/` so `src/ephemeral-audit.ts` retains comfortable headroom (`<= 27 KiB`) after import/export glue instead of sitting near `29.4 KiB`.
4. Rebuild frontend bundles via `npm run --prefix agents-plugin-tool/frontend build` (and `node agents-plugin-tool/frontend/build.mjs --check`) and confirm the `.mjs` filename inventory under `agents-plugin-tool/internal/wsdashboard/assets/generated/` (git-ignored at `.gitignore:30`) gains zero new entrypoints.

### Result (94de4dcf2ccb) - 2026-12-24

- **Landed (`94de4dcf2ccb`):**
  - `agents-plugin-tool/frontend/src/lib/window-camera.ts` (`22,050 B`, LF) + `agents-plugin-tool/frontend/src/lib/window-camera-overlay.ts` (`25,693 B`, LF): retained `mountShellCamera` (`allowlist.tsv:18`) in `window-camera.ts`, extracted shell overlay types and `openFrozenOverlay` (`allowlist.tsv:19`) into `lib/window-camera-overlay.ts` with deferred function-body ES live bindings for `newCaptureId`/`CAPTURE_IMAGE_MAX_BYTES` and preserved re-exports.
  - `agents-plugin-tool/frontend/src/user-alert.ts` (`16,899 B`, LF) + `agents-plugin-tool/frontend/src/lib/user-alert-controller.ts` (`28,393 B`, LF): extracted `createUserAlertController` and controller-only private helpers (`defaultTabId`..`writeJsonRecord`) into `lib/user-alert-controller.ts` and preserved all public re-exports from `user-alert.ts`.
  - `agents-plugin-tool/frontend/src/ephemeral-audit.ts` (`18,109 B`, LF) + `agents-plugin-tool/frontend/src/lib/ephemeral-audit-dom.ts` (`14,071 B`, LF) + `agents-plugin-tool/frontend/src/lib/ephemeral-audit-popup.ts` (`15,981 B`, LF): extracted pure DOM builders/row patchers into `lib/ephemeral-audit-dom.ts` and audit popup rendering/placement into `lib/ephemeral-audit-popup.ts` using live getter/setter accessors (`AuditPopupContext`) over all `mount(host)` closure state.
  - `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv:19`: relocated `openFrozenOverlay.schedule` to `frontend/src/lib/window-camera-overlay.ts` (zero net new debt rows; line 18 unchanged).
  - Left `ext-chat/chat-view.ts`, `.gitattributes`, `pages.go`, and test files untouched.
- **Verification:**
  - Byte-size & LF check: all 7 TS files `<= 30,720 B` (max `28,393 B`) and `0` CRLF; `git diff --check` clean.
  - Frontend build & entrypoint inventory: `npm run --prefix agents-plugin-tool/frontend build` + `node agents-plugin-tool/frontend/build.mjs --check` passed; `generated/*.mjs` inventory identical before/after (`99` bundles, zero new entrypoints).
  - `npm run --prefix agents-plugin-tool/frontend typecheck`: pass.
  - Targeted TS unit tests (`window-camera`, `window-camera-shell`, `user-alert`, `user-alert-address`, `user-alert-render`, `ephemeral-audit-logic`): 99 pass, 0 fail, 1 skipped (env-gated `WS_PLAYWRIGHT_MODULE` browser acceptance in `user-alert-render.test.ts`).
  - `npm run --prefix agents-plugin-tool/frontend verify`: pass (`test` 5198/5201 pass 3 skipped; `test:node` 2500/2503 + 57/57 + 1/1 pass; `contract` pass).
  - Go tests: `go test -count=1 ./internal/frontendcontract` pass; `go test -count=1 ./internal/wsdashboard -run 'TestGeneratedAssetEmbedSmoke|TestEphemeralAuditAssetRoute|TestUserAlert|TestEphemeralCalls'` pass; `go test -count=1 ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'` pass.
- **Review:** Full 4-lens `:large` read-only review (`correctness`, `fit`, `test`, `performance`) over `211a1722c53e5723920ac3db22d01f139d691933..94de4dcf2ccb79ec2461d56c6eca02b76190d0a2` — all 4 clean with authenticated receipts recorded.

## Verification

1. Byte-size & LF check on all 7 modified/created `.ts` files: every file `<= 30,720 B` (`wc -c`) and zero CRLF bytes.
2. Frontend build, typecheck, and unit/contract checks (using `ws/exec.locked` for full `build`/`verify` per `policy.exec-locked-discipline`):
   - Capture the `agents-plugin-tool/internal/wsdashboard/assets/generated/*.mjs` filename list before and after `npm run --prefix agents-plugin-tool/frontend build` and confirm identical entrypoint inventory (zero extra `.mjs` files) plus `node agents-plugin-tool/frontend/build.mjs --check`.
   - `npm run --prefix agents-plugin-tool/frontend typecheck`
   - Targeted TS unit tests: `node --test agents-plugin-tool/frontend/src/lib/window-camera.test.ts agents-plugin-tool/frontend/src/lib/window-camera-shell.test.ts agents-plugin-tool/frontend/src/user-alert.test.ts agents-plugin-tool/frontend/src/lib/user-alert-address.test.ts agents-plugin-tool/frontend/src/lib/user-alert-render.test.ts agents-plugin-tool/frontend/src/lib/ephemeral-audit-logic.test.ts`
   - Full frontend verify: `npm run --prefix agents-plugin-tool/frontend verify` (runs `typecheck`, `test`, `test:node`, and `contract`).
3. Run Go contract & asset verification (from `agents-plugin-tool/`):
   - `(cd agents-plugin-tool && go test -count=1 ./internal/frontendcontract)`
   - `(cd agents-plugin-tool && go test -count=1 ./internal/wsdashboard -run 'TestGeneratedAssetEmbedSmoke|TestEphemeralAuditAssetRoute|TestUserAlert|TestEphemeralCalls')`
   - `(cd agents-plugin-tool && go test -count=1 ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards')`
