---
title: "desktop/electron 대형 CJS 파일 2종(cutover-process·i18n) 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 2 Batch 1A parallel lane 6 (desktop/electron CJS)"
  261210-feat-electron-ctrl-r-card-routing: "Coordination only: touches excluded desktop/electron/main.cjs"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 4e353170caca7f2c
sage-review-completeness-reviewed: 4e353170caca7f2c
completed: 2026-12-24
---

# Split Oversized `desktop/electron` CJS Files (`cutover-process.cjs`, `i18n.cjs`) `<= 30 KiB`

## Background

Two clean production CommonJS modules under `agents-plugin-tool/desktop/electron/` exceed the repository's `40 KiB` soft size limit (`agents-plugin-tool/internal/mcp/git_merge_size.go`) on `develop @ 86b6c5b7a072` (byte-identical on current `HEAD c2cf60f4e060`, LF-only):

- `agents-plugin-tool/desktop/electron/cutover-process.cjs` (`53,415 B`, `1,122` lines)
- `agents-plugin-tool/desktop/electron/i18n.cjs` (`45,337 B` UTF-8, `439` lines)

Under Owner decisions `(6927)=a` and `(6928)=a` (umbrella `261127-refactor-split-oversized-multi-responsibility-files`), Wave 2 Batch 1A parallel lane 6 splits both files mechanically into 6 cohesive sibling CommonJS modules, each `<= 30 KiB` (`<= 30,720 B`), keeping exact `module.exports` facades so `desktop/electron/main.cjs` (`47,114 B`, `1,140` lines; excluded due to live `ready/` ticket `261210-feat-electron-ctrl-r-card-routing`) and all other callers/tests require zero edits.

## Decisions

- **Pure mechanical zero-behavior-change CommonJS facade split (`T0 transparent`):** Preserve every exported symbol, return object shape, error message, locale fallback, and runtime behavior verbatim. `agents-plugin-tool/desktop/scripts/package-app.cjs:15` packages the entire `electron/` directory (`APP_DIRS = ['electron', 'ui', 'icons']`), and `desktop/test/main-harness.cjs:160,168,170` lists `'./i18n.cjs'` in its real-module allow set (`L160`) and dispatches through real Node `requireFromMain` (`L168,170`), so sibling `./*.cjs` helper modules work natively with zero edits to `main.cjs`, `runtime-manager*.cjs`, `main-harness.cjs`, or packaging scripts.
- **`(6966)` (auto-confirmed technical) Exact 6-file acyclic split layout** (baseline line ranges and UTF-8 byte counts verified on `develop @ 86b6c5b7a072` / `HEAD c2cf60f4e060`; keeps every resulting file comfortably `<= 23 KiB` with zero circular requires and zero detached docblocks):
  1. `agents-plugin-tool/desktop/electron/cutover-process.cjs` (`53,415 B`, `1,122 L`) -> 3 acyclic files `<= 30,720 B` (`parsers` -> `tools` -> `cutover-process.cjs`):
     - `desktop/electron/cutover-process-parsers.cjs` (`L42–377` + `L739–768`, `15,774 B` / `15.40 KiB` + CJS wrapper `~16.2 KiB`): constants + docblock (`DAEMON_IMAGE_BASENAMES` `L50`..`FAILURE_KINDS`), pure probe/listener parsers (`normalizeSnapshot`..`parseWindowsListenerStatus`), and outcome builders (`safeKind` `L739`, `safeCategoryOf`, `failureOutcome` `L751`, `stoppedOutcome` `L764`).
     - `desktop/electron/cutover-process-tools.cjs` (`L378–679`, `15,950 B` / `15.58 KiB` + CJS wrapper `~16.6 KiB`): Windows listener docblock + script builders (`windowsListenerScript` `L387`, `WINDOWS_SCRIPT`), process execution helpers (`defaultExecFile` `L462`, `canonicalImagePath`), and `createCutoverProcessTools` (`L481`..`L679`).
     - `desktop/electron/cutover-process.cjs` (`L1–41` + `L680–738` + `L769–1122`, `21,691 B` / `21.18 KiB` + `require` destructuring `~22.4 KiB`): module docblock/imports, `queryListenerStatus`, `captureCutoverOwnerProof`, `L770–781` docblock + `stopPriorDaemonDirect` (`L782`), plus the exact 25-symbol `module.exports` re-export facade (`L1113–1122`: `DAEMON_IMAGE_BASENAMES`, `DEFAULT_EXIT_WAIT_MS`, `WINDOWS_SCRIPT`, `windowsListenerScript`, `WINDOWS_TERMINATE_WAIT_MS`, `WINDOWS_EXEC_TIMEOUT_MS`, `WINDOWS_TERMINATE_EXEC_TIMEOUT_MS`, `normalizeSnapshot`, `snapshotMatches`, `parsePsStartToken`, `parseLsofTxt`, `parseWindowsProbeJson`, `parseWindowsListenerPids`, `parseLsofListenerPid`, `parseLsofListenerPids`, `parseSsListenerPid`, `parseSsListenerPids`, `parseLsofListenerStatus`, `parseSsListenerStatus`, `parseWindowsListenerRows`, `parseWindowsListenerStatus`, `normalizeListenerStatus`, `createCutoverProcessTools`, `captureCutoverOwnerProof`, `stopPriorDaemonDirect`).
  2. `agents-plugin-tool/desktop/electron/i18n.cjs` (`45,337 B` UTF-8, `439 L`) -> 3 files `<= 30,720 B`:
     - `desktop/electron/i18n-en.cjs` (`L8–193`, `18,143 B` / `17.72 KiB` + CJS wrapper `~18.3 KiB`): `en` message catalog.
     - `desktop/electron/i18n-ko.cjs` (`L194–379`, `22,562 B` / `22.03 KiB` + CJS wrapper `~22.7 KiB`): `ko` message catalog.
     - `desktop/electron/i18n.cjs` (`L1–7` + `L380–439`, `4,632 B` / `4.52 KiB`): `const messages = { en: require('./i18n-en.cjs'), ko: require('./i18n-ko.cjs') };`, `resolveLocale` (`L382`), `translate` (`L388`), `DAEMON_REASON_KEYS` (`L401`), `DAEMON_REASON_PLAIN_KEYS` (`L425`), `localizeDaemonReason` (`L433`), and exact `module.exports` (`L439`: `{ resolveLocale, translate, messages, localizeDaemonReason }`).
- **Rejected alternatives:**
  - Splitting `cutover-process.cjs` into only 2 files (`L50–461` + `L739–781` = `21,806 B` vs remaining `31,609 B`) was rejected because the remaining `cutover-process.cjs` exceeds the `30,720 B` hard constraint by `889 B` before `require` wrapper overhead; extracting `cutover-process-tools.cjs` keeps all 3 files `<= 22.5 KiB` with a clean acyclic dependency graph.
  - Editing `desktop/electron/main.cjs` (`47,114 B`, `1,140 L`) or splitting it alongside these files was rejected because `main.cjs` is touched by live `ready/` ticket `261210-feat-electron-ctrl-r-card-routing`.
  - Loading JSON locale files via `fs.readFileSync` was rejected in favor of `.cjs` modules so `require('./i18n-en.cjs')` matches the existing CommonJS module loader and works identically under Node tests and Electron packaging.

## Constraints

- `T0 transparent`: preserve all 25 exported names of `cutover-process.cjs` and all 4 exported names (`resolveLocale`, `translate`, `messages`, `localizeDaemonReason`) of `i18n.cjs` with identical behavior.
- Every resulting `.cjs` file (`cutover-process.cjs`, `cutover-process-parsers.cjs`, `cutover-process-tools.cjs`, `i18n.cjs`, `i18n-en.cjs`, `i18n-ko.cjs`) must measure `<= 30,720 B` (`30 KiB` UTF-8 bytes) with LF line endings.
- Zero edits to `desktop/electron/main.cjs`, `desktop/test/main-harness.cjs`, Go code, `allowlist.tsv`, or `.gitattributes`.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

## Prior Decisions

- `b9bc66a5` (2026-12-23, commit): "ordinary Full Quit now bounds one graceful /shutdown/all attempt through the injected timers (FULL_STOP_BOUND_MS=180s, above the 150s transport bound)." — bearing: constrains
- `e8695936` (2026-12-22, commit): "Why an exact-match presentation map in i18n.cjs: the known English reasons produced by daemon-connect ... copy/sink wiring only (T0)." — bearing: constrains
- `261222-feat-v056-desktop-nsis-i18n-prose-and-release-notes` (2026-12-22, Decisions): "Implement a lightweight `desktop/electron/i18n.cjs` using `app.getLocale()` with zero external dependencies and ko/en localization." — bearing: constrains
- `e432a8fa` (2026-12-21, commit): "Verification run before commit: node --check electron/cutover-process.cjs test/cutover-process.test.cjs test/cutover-process-production.test.cjs (pass); fake OS only, no live process/listener." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 2 existing Desktop CJS modules split into 6 sibling CJS modules under `agents-plugin-tool/desktop/electron/` |
| scope.surface | internal | Internal module decomposition preserving exact 25-export facade (`cutover-process.cjs:1113-1122`) and 4-export facade (`i18n.cjs:439`) |
| scope.new_public_symbol | no | Zero new public API exports on `cutover-process.cjs` or `i18n.cjs`; sibling helpers are internal to `desktop/electron/` |
| scope.new_type_contract | no | Preserves exact return object shapes, error/outcome contracts, and locale dictionary keys |
| scope.test_surface | existing | Verified via existing desktop Node suites (`cutover-process.test.cjs` 28 tests, `cutover-process-production.test.cjs` 19 tests, `i18n.test.cjs` 14 tests, plus full `desktop npm test`) |
| complexity.reuse_points | confirmed | Follows landed Wave 1 `desktop/electron/runtime-manager-*.cjs` facade pattern (`261224-refactor-split-desktop-runtime-manager`) and `package-app.cjs:15` directory packaging |
| complexity.side_effect_risk | moderate | Touches Desktop cutover process verification/termination and i18n loading modules; zero changes to `main.cjs`, `main-harness.cjs`, Go code, or packaging |
| risk.correctness | moderate | Acyclic `parsers` -> `tools` -> `cutover-process.cjs` require wiring and exact 25-symbol + 4-symbol CJS facade parity must remain fail-closed |
| risk.fit | low | Directly mirrors Wave 1 `261224-refactor-split-desktop-runtime-manager` and `APP_DIRS = ['electron', 'ui', 'icons']` (`package-app.cjs:15`) |
| risk.test | moderate | Runs targeted cutover/i18n suites (61 tests) plus full `(cd agents-plugin-tool/desktop && npm test)` via `ws/exec.locked` |
| risk.security_or_contract | moderate | Preserves fail-closed OS PID/listener/image-hash cutover safety invariants and `T0 transparent` Desktop module exports |

## Phases

### Phase 1: Split `cutover-process.cjs` and `i18n.cjs` Into 6 Cohesive CJS Files `<= 30 KiB`

Extract `cutover-process-parsers.cjs`, `cutover-process-tools.cjs`, `i18n-en.cjs`, and `i18n-ko.cjs` under `agents-plugin-tool/desktop/electron/`, keep exact `module.exports` facades in `cutover-process.cjs` and `i18n.cjs`, and verify the full desktop unit test suite passes without modifying `main.cjs` or any caller.

Out of scope: `desktop/electron/main.cjs`, Electron UI/behavior changes, installer scripts (`bridge.nsi`), and `.gitattributes`.

Verification:
1. `(cd agents-plugin-tool/desktop && node --check electron/cutover-process.cjs electron/cutover-process-parsers.cjs electron/cutover-process-tools.cjs electron/i18n.cjs electron/i18n-en.cjs electron/i18n-ko.cjs && node --test test/cutover-process.test.cjs test/cutover-process-production.test.cjs test/i18n.test.cjs)`
2. `(cd agents-plugin-tool/desktop && npm test)` (run via `ws/exec.locked`)
3. Confirm `git diff -- agents-plugin-tool/desktop/electron/main.cjs agents-plugin-tool/desktop/test/main-harness.cjs agents-plugin-tool/internal agents-plugin-tool/cmd agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv .gitattributes` is empty, `wc -c <= 30,720` with LF-only EOL (`! grep -l $'\r' agents-plugin-tool/desktop/electron/{cutover-process,cutover-process-parsers,cutover-process-tools,i18n,i18n-en,i18n-ko}.cjs`), and exact `module.exports` key parity (`node -e "const c=require('./agents-plugin-tool/desktop/electron/cutover-process.cjs'),i=require('./agents-plugin-tool/desktop/electron/i18n.cjs'); console.log(Object.keys(c).length, Object.keys(i).join(','));"` -> `25` and `resolveLocale,translate,messages,localizeDaemonReason`).

### Result (4089cbb68c) - 2026-12-24

- **Landed (`4089cbb68c4fcc4abf0144fee43289c6e5cb2dbe`):**
  - Split `agents-plugin-tool/desktop/electron/cutover-process.cjs` (`53,415 B`) into 3 acyclic CommonJS files (`parsers` -> `tools` -> facade):
    - `agents-plugin-tool/desktop/electron/cutover-process-parsers.cjs` (`16,825 B`, LF): constants, pure probe/listener parsers, and outcome builders.
    - `agents-plugin-tool/desktop/electron/cutover-process-tools.cjs` (`16,953 B`, LF): `windowsListenerScript`, `WINDOWS_SCRIPT`, `defaultExecFile`, `canonicalImagePath`, and `createCutoverProcessTools` (split at its actual closing brace `L681`, correcting the approximate `L679`/`L680` line-boundary note in `## Decisions`).
    - `agents-plugin-tool/desktop/electron/cutover-process.cjs` (`22,130 B`, LF): `queryListenerStatus`, `captureCutoverOwnerProof`, `stopPriorDaemonDirect`, and exact 25-key `module.exports` re-export facade.
  - Split `agents-plugin-tool/desktop/electron/i18n.cjs` (`45,337 B`) into 3 CommonJS files:
    - `agents-plugin-tool/desktop/electron/i18n-en.cjs` (`17,856 B`, LF): 184-entry `en` catalog.
    - `agents-plugin-tool/desktop/electron/i18n-ko.cjs` (`22,274 B`, LF): 184-entry `ko` catalog.
    - `agents-plugin-tool/desktop/electron/i18n.cjs` (`4,696 B`, LF): `{ en: require('./i18n-en.cjs'), ko: require('./i18n-ko.cjs') }`, `resolveLocale`, `translate`, `DAEMON_REASON_KEYS`, `DAEMON_REASON_PLAIN_KEYS`, `localizeDaemonReason`, and exact 4-key `module.exports` facade.
  - Zero edits to `desktop/electron/main.cjs`, `desktop/test/main-harness.cjs`, Go code, packaging scripts, `allowlist.tsv`, or `.gitattributes`.
- **Verification:**
  - `node --check` on all 6 `.cjs` files: pass.
  - `wc -c` <= `30,720 B` (`4,696`–`22,274 B`) and `! grep -l $'\r'` (LF-only): pass.
  - Export & catalog parity vs `HEAD`: exact 25-key `cutover-process.cjs` and 4-key `i18n.cjs` (`resolveLocale,translate,messages,localizeDaemonReason`) parity, `deepStrictEqual` `messages.en`/`messages.ko`, acyclic require graph, `package-app.cjs` `appSourceFiles()` inclusion, and strict binding audit confirming all 47 cross-split destructured bindings defined with zero unbound original top-level identifiers inside catch-all `try/catch` blocks: pass.
  - `(cd agents-plugin-tool/desktop && node --test test/cutover-process.test.cjs test/cutover-process-production.test.cjs test/i18n.test.cjs)`: pass (`61/61`: 28 + 19 + 14 top-level `test()` cases).
  - `(cd agents-plugin-tool/desktop && NODE_PATH=/Users/kang-sw/devenv/agents-plugin-tool/desktop/node_modules npm test)` via `ws/exec.locked`: pass (`1148` pass, `0` fail, `6` native-Windows-only skips on macOS; `NODE_PATH` pointed at main checkout's `desktop/node_modules` because pooled worktree lacks `resedit`).
- **Full review (`d593496c5a299abf4e2ef8cb02ce155fc6025019..4089cbb68c4fcc4abf0144fee43289c6e5cb2dbe`):** all 4 independent read-only `:large` lenses (`correctness`, `fit`, `test`, `performance`) cleared clean with recorded receipts (1 optional Minor in `fit`: `LISTENER_VACANT` exported from `cutover-process-parsers.cjs` for symmetry with `LISTENER_UNKNOWN`, left intact).


## Resolution (2026-12-24)

Split cutover-process.cjs and i18n.cjs into 6 <=30KiB CJS modules with exact module.exports parity, 1148/1148 full desktop test pass, and 4/4 clean :large reviews.
