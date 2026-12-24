---
title: "Desktop Electron runtime-manager.cjs 30KiB 이하 기계적 파일 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 1 parallel lane 5a (desktop/electron CJS)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: c7a8a736af1a5af5
sage-review-design-reviewed: c7a8a736af1a5af5
completed: 2026-12-24
---

# Split Desktop Electron runtime-manager.cjs Into 5 Modules Under 30 KiB

## Background

`agents-plugin-tool/desktop/electron/runtime-manager.cjs` (`85,529 B` / `1,693 L`) exceeds the 80 KiB hard size limit and combines constants/helpers, cutover orchestration, connection recovery/watch/full-stop flows, auto-update/rollback logic, and the `RuntimeManager` class shell in one CommonJS module.

Under Owner decisions `(6927)=a`, `(6928)=a`, and the 2026-12-24 04:34 KST overnight autonomy directive (Wave 1 parallel lane 5a of `261127-refactor-split-oversized-multi-responsibility-files`), split this file mechanically into 5 cohesive sibling `.cjs` modules under `agents-plugin-tool/desktop/electron/`, each `<= 30 KiB` (`30,720 B`), with zero behavior change.

## Decisions

- **Compatibility tier: `T0 transparent`.** Pure mechanical zero-behavior-change CommonJS split. `agents-plugin-tool/desktop/scripts/package-app.cjs:15,61-64` stages all of `APP_DIRS = ['electron', 'ui', 'icons']` plus transitive `requireClosure()`, so sibling `.cjs` files inside `desktop/electron/` loaded via relative `require('./...')` are packaged automatically without manifest edits.
- **Exact 5-file split plan** (all slices `<= 24.5 KiB` before module headers; line ranges and byte counts reflect the pre-split source as evidence):
  1. `runtime-manager-helpers.cjs` (`L1–238`, `11,468 B`): constants (`WATCH_MS`, `RECOVERY_WINDOW_MS`, `RECOVERY_BURST`, `QUARANTINE_CAP`, `WAIT_STOPPED_MS`, `SUCCESSOR_GRACE_MS`, `STOPPED_BUT_RUNNING`, `CUTOVER_MINOR`, `POST_FLOOR_RETAIN_MESSAGE`) and pure validation/version/notice/rescue-plan helpers (`safeFullStopKind`..`fullStopMessage`), the closed sets/predicate at `L36–51`, and `rfc3339`/`minorChanged` at `L236–237`.
  2. `runtime-manager-cutover.cjs` (`L473–910`, `23,673 B`): `_cutoverFlow` extracted as a standalone helper accepting manager context/callbacks.
  3. `runtime-manager-recovery.cjs` (`L911–1385`, `24,020 B`): connection finish/fail/recovery/watch/IPC (`_finish`..`runningSessions`) and full-stop / remote-lock rescue / daemon stop methods (`fullStop`..`_cutoverFullStop`).
  4. `runtime-manager-updates.cjs` (`L1386–1693`, `15,070 B` pre-split; the class closing brace at `L1692` and `module.exports` at `L1693` stay in `runtime-manager.cjs`): auto-fetch, update check, quarantine, apply, verify, and rollback (`runtimeUpdateState`..`_rollback`).
  5. `runtime-manager.cjs` (`L239–472`, `11,298 B` + original `L1692–1693` + delegation/re-exports): `RuntimeManager` class shell (`constructor`, `resolvedLocale`, `t`, `pinned`, `info`, `failure`, `startupProgress`, `_setStartupProgress`, `quarantine`, `bundledProtocol`, `_lifecycle`, `connect`, `_daemonRecoverRunner`, `_runDaemonRecover`, `forceQuitAll`, `_cutoverState`, `_connectWithCutover`) delegating to the extracted modules and keeping the exact `module.exports = { RuntimeManager, notice, fullStopMessage, WATCH_MS, QUARANTINE_CAP, POST_FLOOR_RETAIN_MESSAGE }` contract.
- **Caller stability:** Preserving `module.exports` and all `RuntimeManager` prototype/method names keeps `main.cjs:918`, all 7 `desktop/test/*.test.cjs` suites, `desktop/test/main-harness.cjs:127`, and `desktop/test/acceptance/frontend-recovery.electron.cjs:50` working with zero changes (including `require.cache` mocks and instance tests).
- **Rejected alternative:** Splitting methods into a subdirectory under `desktop/electron/` or altering the public export surface was rejected because relative `require('./...')` siblings stay directly inside `desktop/electron/` with zero packaging or caller churn.

## Constraints

- **Compatibility:** `T0 transparent`; preserve exact `module.exports` object keys and every `RuntimeManager` prototype/method name and behavior.
- **Authority record:** Commit `5be2c6455fff` records `(6927)=a` as production-first Wave 1 at >= 60 KiB and `(6928)=a` as keeping the tracker in todo while decomposing work into bounded package lanes. This ticket restates its complete five-file mechanical scope; no other behavior change is authorized.
- **Packaging:** Use relative `require('./...')` inside `desktop/electron/` only; do not introduce new package dependencies or edit packaging manifests.
- **Repository hygiene:** Do not edit `.gitattributes`; do not alter test mocks or acceptance harnesses unless strictly needed for module resolution (expected: zero test edits). Preserve existing entry-module `require.cache` mock/reset behavior and ensure extracted helpers observe the same dependency mocks; changing cache seams is not an accepted test adaptation.
- **Required manuals** (read before editing covered paths):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- c54a1b646fb1f05ffb6022da5e34152f196e2b35 (2026-12-23, commit): "daemon-recover --action=cutover first tries the regular locked path unchanged. Only positive contention (bounded lock wait expired with parent context alive" — bearing: constrains
- 70d4644f55cb76efbab9e47b98528c00fbc1ab7d (2026-12-23, commit): "_cutoverFullStop now compares the expected daemon version and the effective floor (local read upgraded only by floorWithEvidence" — bearing: constrains
- 347698e954013db29c98426303d57bbc1cba987d (2026-12-22, commit): "preserve 1-step cutover and NSIS rename-aside mechanics (T0), destructive 0/0 and updater ask 1/0 Enter defaults" — bearing: constrains
- 5cb06acdfe054d6155c0b547a258e92e84976e12 (2026-12-21, commit): "re-read daemon-minor-floor before generic quarantine/rollback, never launch below floor" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Five sibling runtime-manager*.cjs files under desktop/electron. |
| scope.surface | internal | desktop/electron/main.cjs#L918-L920; runtime-manager.cjs#L1693 retains exact exports. |
| scope.new_public_symbol | no | runtime-manager.cjs#L1693 preserves RuntimeManager, notice, fullStopMessage, WATCH_MS, QUARANTINE_CAP and POST_FLOOR_RETAIN_MESSAGE. |
| scope.new_type_contract | no | No schema, IPC, HTTP or stored-format additions; existing class and exports retained. |
| scope.test_surface | existing | Seven existing runtime-manager consumers under desktop/test; test/package-app.test.cjs; no new test files planned. |
| complexity.reuse_points | confirmed | desktop/scripts/package-app.cjs#L15-L64 stages electron siblings and requireClosure. |
| complexity.side_effect_risk | moderate | runtime-manager.cjs#L473-L1691 orchestrates cutover, rescue, daemon stop and update rollback. |
| risk.correctness | moderate | runtime-manager.cjs#L239-L1693 uses this-bound methods and shared validation helpers. |
| risk.fit | low | Existing relative CJS sibling convention and package-app.cjs#L61-L64 cover the target files. |
| risk.test | low | desktop/package.json#L9 runs runtime/cutover/recovery/update and packaging unit suites; acceptance separately scoped. |
| risk.security_or_contract | moderate | runtime-manager.cjs#L53-L235 validates owner proofs/rescue plans; class and export contracts must remain exact. |

## Phases

### Phase 1: Split desktop/electron/runtime-manager.cjs into 5 modules <= 30 KiB

Extract `runtime-manager-helpers.cjs`, `runtime-manager-cutover.cjs`, `runtime-manager-recovery.cjs`, and `runtime-manager-updates.cjs` from `agents-plugin-tool/desktop/electron/runtime-manager.cjs`, wire the `RuntimeManager` class shell to delegate to the extracted helpers while preserving method names and `this` binding, and keep the exact `module.exports` contract intact.

Deferred scope: no behavior, IPC, cutover, update, or packaging changes; other oversized files remain in sibling Wave 1 tickets referenced under `261127-refactor-split-oversized-multi-responsibility-files`.

Verification:
- `npm --prefix agents-plugin-tool/desktop test` (runs the package.json globs `test/*.test.cjs`, `scripts/*.test.js`, `scripts/*.test.cjs`, and `scripts/test-*.cjs`, including packaging closure checks; acceptance and Python scripts are separate suites)
- `desktop/test/acceptance/frontend-recovery.electron.cjs` is cited as an import-path/cache-mock consumer. Its live Electron acceptance run is outside this phase; the existing package unit and mock suites above are the required execution boundary.
- Confirm `wc -c <= 30,720 B` on all 5 `agents-plugin-tool/desktop/electron/runtime-manager*.cjs` files:
  - `runtime-manager-helpers.cjs`
  - `runtime-manager-cutover.cjs`
  - `runtime-manager-recovery.cjs`
  - `runtime-manager-updates.cjs`
  - `runtime-manager.cjs`

### Result (02dd323130) - 2026-12-24

Split `agents-plugin-tool/desktop/electron/runtime-manager.cjs` (`85,529 B`) mechanically into 5 sibling CommonJS modules (`T0 transparent`, zero behavior change, zero test or packaging manifest edits):
- `ec0f16fecb` (`refactor(desktop): extract runtime-manager helpers and cutover modules`): extracted `runtime-manager-helpers.cjs` (`11,582 B`) and `runtime-manager-cutover.cjs` (`24,795 B`) with `createHelpers(deps)` / `createCutover(deps)` factories and wired `runtime-manager.cjs`.
- `02dd323130` (`refactor(desktop): extract runtime-manager recovery and updates modules`): extracted `runtime-manager-recovery.cjs` (`26,237 B`, 15 methods in `createRecovery(deps)`) and `runtime-manager-updates.cjs` (`16,934 B`, 16 methods in `createUpdates(deps)`), leaving `runtime-manager.cjs` (`16,464 B`) as a delegating `RuntimeManager` class shell preserving all 49 prototype methods/order, lazy default parameters, entry-module `require.cache` mock propagation, and exact `module.exports` keys/order.

Verification:
- `wc -c agents-plugin-tool/desktop/electron/runtime-manager*.cjs`: `runtime-manager-helpers.cjs` `11,582 B`, `runtime-manager-cutover.cjs` `24,795 B`, `runtime-manager-recovery.cjs` `26,237 B`, `runtime-manager-updates.cjs` `16,934 B`, `runtime-manager.cjs` `16,464 B` (all `<= 30,720 B`).
- `node --check` on all 5 files, exact `module.exports` + 49/49 `RuntimeManager.prototype` parity check vs base `5dfc12d71e`, and `scripts/package-app.cjs` `appSourceFiles()` closure check (all 5 files included): pass.
- `NODE_PATH=/Users/kang-sw/devenv/agents-plugin-tool/desktop/node_modules npm --prefix agents-plugin-tool/desktop test`: `1154` tests, `1148` pass, `0` fail, `6` skipped (native Windows-only skips on macOS).
- Full 4-lens uncapped `:large` code review (`correctness`, `fit`, `test`, `performance`) over `5dfc12d71efe996dcd7044ca9c1f43b16715e935..02dd323130aa1e20a0372d77ea3c758a923a2c84`: all 4 `clean` with independent `ws/review.receipt` records (2 non-blocking Minor style notes in `fit`: eager default spread on factory exports and `cutoverFlow` vs `_cutoverFlow` internal naming).

Decisions:
- Used `create*(deps)` factories in each extracted sibling module fed from `runtime-manager.cjs`'s top-level `require(...)` namespaces (with lazy relative `require(...)` fallbacks) so entry-module `require.cache` mock/reset and mutable namespace overrides propagate cleanly across all 5 files without changing cache seams.
