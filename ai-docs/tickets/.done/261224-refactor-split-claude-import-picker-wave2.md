---
title: Wave 2 프론트엔드 TS claude-import-picker.ts 기계적 파일 분할
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-refactor-split-frontend-ts-wave2-batch2: sibling
  261224-refactor-split-frontend-ts-wave2-batch3a: sibling
  261224-refactor-split-wsdashboard-go-wave2-batch2: disjoint (sole editor of harness_name_scan_test.go)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 091753a984ca882f
sage-review-completeness-reviewed: 091753a984ca882f
completed: 2026-12-24
---

# Wave 2 Mechanical Split: Frontend TS Dedicated (`lib/claude-import-picker.ts`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), `agents-plugin-tool/frontend/src/lib/claude-import-picker.ts` (`48,653 B`, `1,416` lines, LF-only via `.gitattributes:9` `* text=auto eol=lf`, 0 CR bytes, 0 rows in `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv`) was intentionally deferred out of Wave 2 Batch 1B (pending `261224-refactor-split-frontend-ts-wave2-batch2`) and isolated from Wave 2 Batch 3A (`261224-refactor-split-frontend-ts-wave2-batch3a`) into a dedicated single-file ticket because:

1. Almost the entire module sits inside one `mount()` closure (`L146..1416`, `45,077 B`) sharing mutable `state: PickerState` (`L182..207`), `t` translator (`L156`), `fetchFn` (`L157..165`), 14 closure handles (`previousFocus` `L209`, `listAbort` `L210`, `previewAbort` `L211`, `pollAbort` `L212`, `pollTimer` `L213`, `pollScheduled` `L214`, `listSeq` `L215`, `previewSeq` `L216`, `pollSeq` `L217`, `submissionSeq` `L218`, `pollStopped` `L219`, `pollDelayMs` `L220`, `renderedSteps` `L221`, `searchDebouncer` `L223`), and 65 `const ... = el(...)` DOM element refs created across `L230..480` (`11,734 B`).
2. A single contiguous extraction of `L496..1024` (`clearPollTimer` at `L496` through `clearManualSelection` closing at `L1023`, with `L1024` blank separator, `19,043 B`) leaves `29,610 B` (`L1..495` `18,484 B` + `L1025..1416` `11,126 B`) in `claude-import-picker.ts` — tight against the `30,720 B` cap (`1,110 B` headroom), so extracting pre-`mount()` `L1..145` (`3,576 B`: imports, public/private types, `MOUNTED_FLAG`, `STEP_I18N_KEY`, and pure helpers `makeTranslator`, `el`, `clearNode`, `isAbortError`, `isFocusable`) into a sibling helper/types file provides comfortable headroom while keeping `2–3` clean files all well under `30,720 B`.
3. `agents-plugin-tool/internal/wsagent/harness_name_scan_test.go` (`L115,116,120`) pins Go-side references (`internal/wsdashboard/claude_import_picker_asset.go` and `internal/wsdashboard/page_routes.go`). Because `scanHarnessNames` (`L577..611`) and `harnessAliases` (`L358..428`) only scan the 4 Go roots (`L266..271`) and skip non-`.go` files (`L379..380`, `L588..590`), adding `agents-plugin-tool/frontend/src/lib/claude-import-picker-*.ts` does **not** trigger `TestCommonCodeHasNoHarnessNameBranch` (`L614`) and requires **zero edits** to `harness_name_scan_test.go`, keeping this ticket 100% file-disjoint from `ready/` ticket `261224-refactor-split-wsdashboard-go-wave2-batch2`.

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Internal TypeScript module decomposition only; `frontend/src/claude-import-picker.ts` (7-line `135 B` entrypoint), generated bundle output (`internal/wsdashboard/assets/generated/claude-import-picker.mjs`, git-ignored per `.gitignore:30-31`), DOM structure, IPC/API requests, and runtime behavior remain unchanged.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split `agents-plugin-tool/frontend/src/lib/claude-import-picker.ts` into `2–3` sibling TypeScript modules under `agents-plugin-tool/frontend/src/lib/` (keeping `claude-import-picker.ts` as the public entry module), each strictly `<= 30,720 B` (`30 KiB`) with LF line endings preserved and zero behavioral change.
- **Typed `RenderCtx` / DOM-ref context bag:** Pass the shared mutable `state`, `doc`, `timers`, `nowFn`, translator `t`, `fetchFn`, abort/timer/sequence accessor refs for the 13 handles touched inside `L496..1023` (`listAbort`, `previewAbort`, `pollAbort`, `pollTimer`, `pollScheduled`, `listSeq`, `previewSeq`, `pollSeq`, `submissionSeq`, `pollStopped`, `pollDelayMs`, `renderedSteps`, `searchDebouncer`; `previousFocus` at `L209` stays local to `mount()` because `L496..1023` does not access it), and the DOM element refs used by `L496..1023` through a strongly-typed internal context object (`RenderCtx` or equivalent) rather than module-level globals, so multiple `mount()` instances in unit/browser tests remain strictly isolated.
- **Comfortable byte headroom:** Extract `L496..1024` (`clearPollTimer` `L496`..`clearManualSelection` `L1023`, `19,043 B`) into a sibling helper (e.g., `claude-import-picker-render.ts` or `claude-import-picker-view.ts`). If the `RenderCtx` interface and imports push `claude-import-picker.ts` close to or over `30,720 B`, also extract `L1..145` (`3,576 B`: types, constants, and pure helpers `makeTranslator`, `el`, `clearNode`, `isAbortError`, `isFocusable`) into `claude-import-picker-types.ts` (or `-helpers.ts`), re-exporting all public exports (`CLAUDE_IMPORT_OPEN_EVENT`, `ClaudeImportMountOptions`, `ClaudeImportPickerHandle`, `mount`) from `claude-import-picker.ts`.
- **Harness-name scan hygiene (no edits needed):** Verified `agents-plugin-tool/internal/wsagent/harness_name_scan_test.go` (`L266..271`, `L379..380`, `L588..590`) scans Go files only; do not modify `harness_name_scan_test.go`, and run `go test -count=1 -run '^TestCommonCodeHasNoHarnessNameBranch$' ./internal/wsagent` as a regression check.
- **Rejected:** Storing `mount()` closure state in module-scoped `let` variables (breaks multi-mount test isolation); placing new files directly in `frontend/src/` root (would register unwanted esbuild entrypoints via `build.mjs:79-85`); modifying `harness_name_scan_test.go`, `frontend/src/ext-chat/*`, or `pages.go`.

## Constraints

- Strict behavioral equivalence: mechanical split only — no UX changes, no polling/abort timing tweaks, no `submissionSeq` fencing changes, no API changes, no new i18n keys.
- Every resulting `.ts` file must be strictly `<= 30,720 B` (`30 KiB`) and LF-only (0 CR bytes).
- Preserve all public exports (`CLAUDE_IMPORT_OPEN_EVENT`, `ClaudeImportMountOptions`, `ClaudeImportPickerHandle`, `mount`) from `agents-plugin-tool/frontend/src/lib/claude-import-picker.ts` so `frontend/src/claude-import-picker.ts:1`, `lib/claude-import-picker.test.ts:3-6`, `internal/wsdashboard/claude_import_picker_browser_test.go` (`TestClaudeImportPickerBrowser`), and `internal/wsdashboard/generated_assets_test.go` (`TestClaudeImportPickerModuleDevRoot`, `TestClaudeImportPickerAssetRoute`) pass without breaking contracts.
- Keep all new helper files inside `agents-plugin-tool/frontend/src/lib/` (never directly under `frontend/src/`).
- Preserve per-`mount()` instance isolation for mutable handles (`previousFocus`, `listAbort`, `previewAbort`, `pollAbort`, `pollTimer`, `pollScheduled`, `listSeq`, `previewSeq`, `pollSeq`, `submissionSeq`, `pollStopped`, `pollDelayMs`, `renderedSteps`, `searchDebouncer`, DOM refs).
- Do not modify `agents-plugin-tool/internal/wsagent/harness_name_scan_test.go`, `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv`, `agents-plugin-tool/internal/wsdashboard/pages.go`, `.gitattributes`, or unrelated frontend files.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/)

## Affected Files

- `agents-plugin-tool/frontend/src/lib/claude-import-picker.ts` (modify)
- `agents-plugin-tool/frontend/src/lib/claude-import-picker-*.ts` (add 1–2 sibling helper/types files)

## Prior Decisions

- `261127-refactor-split-oversized-multi-responsibility-files` (2026-12-24, Decisions): "Owner Wave 2 authorization ((6927)=a, (6928)=a): 2-wave Bucket A production split targeting <= 30 KiB in disjoint parallel child tickets, T0 transparent." — bearing: supports
- `261224-refactor-split-frontend-ts-wave1` (2026-12-24, Result): "Wave 1 TS modules split into sibling modules <= 30,720 B preserving public re-exports and zero new allowlist debt rows." — bearing: supports
- `261224-refactor-split-wsdashboard-go-wave2-batch2` (2026-12-24, Decisions): "Sole Wave 2 ticket editing internal/wsagent/harness_name_scan_test.go; frontend TS picker split stays disjoint by leaving harness_name_scan_test.go untouched." — bearing: constrains
- `4525f642` (2026-12-24, commit): "Sync harness_name_scan_test.go allowlist whenever Go-scanned files add or redistribute harness-name tokens; TS files outside Go scan roots require no allowlist edit." — bearing: supports
- `fdc9515a` (2026-12-13, commit): "Fence both Claude import POST success and failure with a submission sequence invalidated on close/open/new submission so a prior launch cannot adopt a reopened picker." — bearing: constrains
- `261211-feat-claude-native-session-import` (2026-12-13, commit): "Preserve .ci-scrim modal interaction, 480px overflow layout, picker DOM hooks, and server API contracts." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 1 existing TS file (agents-plugin-tool/frontend/src/lib/claude-import-picker.ts) split into 2-3 sibling TS modules under frontend/src/lib/ |
| scope.surface | internal | Private module decomposition inside frontend/src/lib/ (build.mjs#L79-L85); frontend/src/claude-import-picker.ts entrypoint and bundle unchanged |
| scope.new_public_symbol | no | Existing exports (CLAUDE_IMPORT_OPEN_EVENT, ClaudeImportMountOptions, ClaudeImportPickerHandle, mount) preserved on claude-import-picker.ts |
| scope.new_type_contract | no | ClaudeImportMountOptions and ClaudeImportPickerHandle interfaces unchanged; RenderCtx is internal-only |
| scope.test_surface | existing | lib/claude-import-picker.test.ts, generated_assets_test.go (TestClaudeImportPickerModuleDevRoot, TestClaudeImportPickerAssetRoute), claude_import_picker_browser_test.go, harness_name_scan_test.go |
| complexity.reuse_points | confirmed | Follows sibling module pattern (lib/claude-import-picker-model.ts imported at L1-L29) and Wave 1 closure-state context wiring (261224-refactor-split-frontend-ts-wave1) |
| complexity.side_effect_risk | moderate | Extracting L496-L1023 out of single 45,077 B mount() closure requires per-mount mutable ref/DOM context wiring across 14 closure handles and DOM refs |
| risk.correctness | moderate | Must preserve submissionSeq fencing (fdc9515a), abort/poll timer lifecycle (listAbort, previewAbort, pollAbort, pollTimer, pollStopped), and multi-mount instance isolation |
| risk.fit | low | Directly mirrors Wave 1 TS split conventions and build.mjs#L79-L85 non-recursive subdirectory layout; zero edits to harness_name_scan_test.go or allowlist.tsv |
| risk.test | moderate | Verified via npm run verify (typecheck, test, test:node, contract), claude-import-picker.test.ts, generated_assets_test.go, TestCommonCodeHasNoHarnessNameBranch, and optional browser test |
| risk.security_or_contract | moderate | Preserves T0 transparent bundle contract, .ci-modal/.ci-scrim DOM contract, per-mount state isolation, 0 allowlist.tsv rows, and LF-only EOL |

## Phases

### Phase 1: Mechanically split lib/claude-import-picker.ts into <= 30 KiB sibling modules

1. **Design typed per-mount context bag:** Define a typed internal `RenderCtx` (and getter/setter or mutable ref holder for the 13 handles touched by `L496..1023`: `listAbort`, `previewAbort`, `pollAbort`, `pollTimer`, `pollScheduled`, `listSeq`, `previewSeq`, `pollSeq`, `submissionSeq`, `pollStopped`, `pollDelayMs`, `renderedSteps`, `searchDebouncer`, leaving `previousFocus` `L209` local to `mount()`) capturing the closure dependencies (`state: PickerState` `L182..207`, `doc`, `timers`, `nowFn`, `t` `L156`, `fetchFn` `L157..165`) and the DOM element refs (from `L230..480`) shared across `L496..1023` (`clearPollTimer`..`clearManualSelection`), preserving strict per-`mount()` isolation.
2. **Extract sibling module(s):** Move `L496..1023` (`19,043 B`) into `agents-plugin-tool/frontend/src/lib/claude-import-picker-view.ts` (or `-render.ts`) and, as needed for comfortable `< 30,720 B` headroom, move pre-`mount()` `L1..145` (`3,576 B`: types, constants, pure DOM/utility helpers) into `agents-plugin-tool/frontend/src/lib/claude-import-picker-types.ts` (or `-helpers.ts`). Re-export all public exports (`CLAUDE_IMPORT_OPEN_EVENT`, `ClaudeImportMountOptions`, `ClaudeImportPickerHandle`, `mount`) from `claude-import-picker.ts`.
3. **Verify size cap, EOL, typecheck, build, and tests:**
   - Verify every `claude-import-picker*.ts` file under `agents-plugin-tool/frontend/src/lib/` is `<= 30,720 B` (`wc -c`) and LF-only (0 CR bytes across all files; confirm `git ls-files --eol` reports `w/lf` on tracked/staged files).
   - Run `npm run --prefix agents-plugin-tool/frontend build` (via `ws/exec.locked`; writes git-ignored `internal/wsdashboard/assets/generated/claude-import-picker.mjs` without adding new top-level `generated/*.mjs` filenames).
   - Run `npm run --prefix agents-plugin-tool/frontend typecheck` (`tsc -p tsconfig.json && tsc -p tsconfig.test.json`).
   - Run `node --test agents-plugin-tool/frontend/src/lib/claude-import-picker.test.ts`.
   - Run `npm run --prefix agents-plugin-tool/frontend verify` (via `ws/exec.locked`; covers `typecheck`, `test`, `test:node`, `contract`).
   - Run targeted Go regression checks:
     - `(cd agents-plugin-tool && go test -count=1 -run '^TestCommonCodeHasNoHarnessNameBranch$' ./internal/wsagent)`
     - `(cd agents-plugin-tool && go test -count=1 -run '^TestClaudeImportPicker(ModuleDevRoot|AssetRoute)$' ./internal/wsdashboard)`
     - Optional browser lane when Playwright env is available: `(cd agents-plugin-tool && go test -count=1 -tags=browser -run '^TestClaudeImportPickerBrowser$' ./internal/wsdashboard)`
   - Verify `git status` shows only the modified `claude-import-picker.ts` and added `claude-import-picker-*.ts` sibling file(s), and `git diff -- agents-plugin-tool/internal/wsagent/harness_name_scan_test.go agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` is empty.

### Result (35d295f9) - 2026-12-24

- **Code commit:** `35d295f9017cb8c100a04a86a987e36b24842ec0` (base `7b639017d1b481f71c0cf3805e23d523dd808270`, branch `impl/develop/plank-bats-pulp`, T0 transparent mechanical split).
- **Split modules (all `<= 30,720 B`, LF-only, `CR=0`, `i/lf w/lf`, acyclic `model` <- `types` <- `view` <- `picker`):**
  - `agents-plugin-tool/frontend/src/lib/claude-import-picker.ts`: `28,019 B`, `841` lines (`2,701 B` headroom). Keeps public exports (`CLAUDE_IMPORT_OPEN_EVENT`, `ClaudeImportMountOptions`, `ClaudeImportPickerHandle`, `mount`), keeps `previousFocus` and `pollDelayMs` strictly local to `mount()`, and creates a fresh per-`mount()` `PickerRuntime` for the 6 shared handles (`pollAbort`, `pollTimer`, `pollScheduled`, `pollSeq`, `submissionSeq`, `pollStopped`).
  - `agents-plugin-tool/frontend/src/lib/claude-import-picker-types.ts`: `2,780 B`, `107` lines (`27,940 B` headroom). Holds `ModalView`, `PreviewStatus`, `PickerState`, `MOUNTED_FLAG`, `STEP_I18N_KEY`, and pure helpers (`makeTranslator`, `el`, `clearNode`, `isAbortError`, `isFocusable`).
  - `agents-plugin-tool/frontend/src/lib/claude-import-picker-view.ts`: `22,705 B`, `686` lines (`8,015 B` headroom). Holds `PickerRuntime`, `RenderRefs`, `RenderCtx`, `PickerView`, and `createPickerView()`, covering `clearPollTimer`..`clearManualSelection` with `listAbort`, `previewAbort`, `listSeq`, `previewSeq`, and `renderedSteps` closure-local to `createPickerView()` per `mount()`.
- **Guarded files untouched:** Empty diff on `agents-plugin-tool/internal/wsagent/harness_name_scan_test.go`, `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv`, `agents-plugin-tool/internal/wsdashboard/pages.go`, `.gitattributes`, `agents-plugin-tool/frontend/build.mjs`, and `agents-plugin-tool/frontend/src/claude-import-picker.ts`. Generated bundle remains git-ignored `internal/wsdashboard/assets/generated/claude-import-picker.mjs` (`55,168 B`, zero extra top-level bundles).
- **Verification:**
  - `node --test agents-plugin-tool/frontend/src/lib/claude-import-picker.test.ts`: `11/11` pass (`0` fail).
  - `npm run --prefix agents-plugin-tool/frontend build && npm run --prefix agents-plugin-tool/frontend verify` (non-exclusive `ws/exec.locked`): exit `0` (`typecheck` ok; `test` `5,198/5,201` pass, `0` fail, `3` skipped; `test:node` `2,500/2,503` + `57/57` + `1/1` pass, `0` fail; `contract` `ok github.com/kang-sw/devenv/internal/frontendcontract 7.422s`).
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: pass.
  - `(cd agents-plugin-tool && go test -count=1 -run '^TestCommonCodeHasNoHarnessNameBranch$' ./internal/wsagent)`: ok (`3.118s`).
  - `(cd agents-plugin-tool && go test -count=1 -v -run '^TestClaudeImportPicker(ModuleDevRoot|AssetRoute)$' ./internal/wsdashboard)`: ok (`2.769s`, `TestClaudeImportPickerModuleDevRoot` `0.02s`, `TestClaudeImportPickerAssetRoute` `0.58s`).
  - Optional `TestClaudeImportPickerBrowser` omitted (T0 mechanical split with unchanged DOM/CSS/API).
- **Independent 4-lens review (`7b639017d1b481f71c0cf3805e23d523dd808270..35d295f9017cb8c100a04a86a987e36b24842ec0`, clamped to `:medium` by worker tier cap):**
  - `code-review-fit`: `clean` (`shortshamperrubyaide`, `2026-12-24T02:56:57Z`).
  - `code-review-test`: `clean` (`sufferingoutlastdiligentonline`, `2026-12-24T02:57:01Z`, 2 baseline-only Minor gaps).
  - `code-review-correctness`: `clean` (`statepancakelandmasssedate`, `2026-12-24T02:57:07Z`; emitted medium-clamped escalation for `correctness`).
  - `code-review-performance`: `clean` (`fancinesspressdrizzleshale`, `2026-12-24T02:57:08Z`; emitted medium-clamped escalation for `performance`).
  - Escalated lenses relayed verbatim to lead: `correctness, performance`.



## Resolution (2026-12-24)

completed
