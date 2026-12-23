---
title: "dashboard-locks-view.js(82.7 KiB) 모듈 분할 리팩터링 (size_hard_limit 해소)"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 1 umbrella tracker"
  261217-bug-locks-idle-telemetry-status-and-hello-identity: "preceding Locks fix (12ff38650a5a) that pushed dashboard-locks-view.js to 82.7 KiB"
  261218-chore-locks-remote-telemetry-live-copy-i18n: "sibling i18n-only copy update (now in .done/)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: e8be1de85e2da864
sage-review-design-reviewed: e8be1de85e2da864
completed: 2026-12-24
---

# Split `dashboard-locks-view.js` Below the Asset Size Guard Limit

## Background

`agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js` is a tracked classic-JS dashboard source fragment currently measuring 84,648 bytes (82.66 KiB, 1,534 lines). This exceeds the repository's default 80 KiB `size_hard_limit` enforced by `agents-plugin-tool/internal/mcp/git_merge_size.go` (40 KiB soft / 80 KiB hard), so future feature or bug-fix edits to the Locks view hit the merge size guard unless the file is decomposed.

Owner decided via Home Discuss WB `(5833)=a` to track this as a module-split refactoring ticket rather than adding a `.gitattributes` size override or ignoring the warning. Under `(6927)=a`, `(6928)=a`, and the Owner's 2026-12-24 04:34 KST overnight autonomy directive, this ticket is Wave 1 serial assets slot 1.

## Decisions

- **Decompose `dashboard-locks-view.js` into 3 cohesive classic-JS fragments (`(5833)=a`, `(6927)=a`, `(6928)=a`):** Split the monolithic view file along existing logical responsibilities following the dashboard fragment assembly pattern already used in `agents-plugin-tool/internal/wsdashboard/pages.go` (composer, ticketmap, rail, audit fragments) rather than exempting the file in `.gitattributes`.
  - Rejected: Adding `ws-size-guard-bytes=100K` to `.gitattributes` (`(5833)=c`), ignoring the excess (`(5833)=b`), or permanently silencing warnings (`(5833)=d`).
- **Behavior-preserving internal refactor (`T0 transparent`):** Preserve all runtime DOM structure, CSS classes, i18n keys, shared classic-script globals (`lk`, `lkT`, `lkEl`, `window.WsLockPool`, `window.WsHoldConfirm`), and inline `<script>` assembly contract (`assets/dashboard.tmpl`). No wire, store, API, or manifest changes.
- **Settled split filenames and exact line-range boundaries** (authorized under `(5833)=a`, `(6927)=a`, `(6928)=a`, and Owner 2026-12-24 04:34 KST overnight autonomy; all 3 resulting files `< 35 KiB` / `< 35,840 B`, zero own IIFE, 2-space indented, concatenated verbatim inside the shared `dashboard.js` classic IIFE in `pages.go:152-153` and `asset_source_test.go:46` right after `dashboard-locks.js` and before `dashboard-ephemeral.js`):
  1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js` (`L1–482`, `23,702 B` / `23.15 KiB`): constants (`LK_ICO`..`lkBtn`), `lkBuild`, view gestures (`// --- view gestures`..`// --- end view gestures`), `lkRender`..`lkRenderTimeline`. Keeping `lkFlingFrame`, `lkFlingStart`, `lkSchedule`, and `lkBuild` in `dashboard-locks-view.js` preserves all 4 `internal/frontendcontract/testdata/allowlist.tsv:82-84,205` rows with zero `allowlist.tsv` edits.
  2. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-telemetry.js` (`L484–896`, `25,667 B` / `25.07 KiB`; `L483` is blank): telemetry readouts (`// --- telemetry readouts`..`// --- end telemetry readouts`), graph (`lkGraphBuild`, `lkGraphPatch`), host/slot rows (`lkHostGroup`..`lkSlotRows`), plus `lkBarEvents` and `lkOrigin` (kept in Fragment 2 so Fragment 3 retains comfortable `< 35 KiB` headroom).
  3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-timeline.js` (`L897–1534`, `35,278 B` / `34.45 KiB`): pure helpers (`// --- lk view pure helpers`..`// --- end lk view pure helpers`, incl. elastic helpers), tree/bar/badge/span/queue/tooltip/detail renderers (`lkTreeEl`..`lkRenderDetail`).

## Constraints

- Every resulting fragment under `agents-plugin-tool/internal/wsdashboard/assets/` must stay `< 35 KiB` (`< 35,840 B`, comfortably below the 40 KiB soft / 80 KiB hard limits in `agents-plugin-tool/internal/mcp/git_merge_size.go`).
- Do not add a `.gitattributes` size-guard override for `dashboard-locks-view.js` or its split fragments.
- Do not wrap fragments in a separate IIFE; preserve 2-space indentation and verbatim concatenation inside the shared `dashboard.js` classic IIFE.
- Keep `internal/frontendcontract/testdata/allowlist.tsv:82-84,205` untouched and passing under `npm run contract`.
- Maintain fragment load order in `agents-plugin-tool/internal/wsdashboard/pages.go:152-153` and `agents-plugin-tool/internal/wsdashboard/asset_source_test.go:46`, and update direct source-loading tests to load the split fragments in the same order.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/frontend/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/frontend/)

## Prior Art

- Multi-fragment classic-JS assembly in `agents-plugin-tool/internal/wsdashboard/pages.go` (composer, ticketmap, rail, locks model/view, and audit fragments) verified by `agents-plugin-tool/internal/wsdashboard/asset_source_test.go`.
- Existing natural section boundaries inside `dashboard-locks-view.js`:
  - Shell/modal construction, view gestures, and render orchestration (`L1–482`)
  - Telemetry readouts, SVG telemetry graph, host/slot rows, `lkBarEvents`, and `lkOrigin` (`L484–896`; `L483` blank)
  - Pure view helpers (incl. elastic helpers), tree/bar/badge/span/queue/tooltip/detail renderers (`L897–1534`)

## Prior Decisions

- 261218-chore-locks-remote-telemetry-live-copy-i18n (2026-12-18, Decisions): "**Update all 11 locale values for `js.lk.tele.jobs.only` (`(5832)=a`):** Replace the stale `"Collected during jobs only"` wording in `agents-plugin-tool/internal/wsi18n/tables/{de,en,es,fr,it,ja,ko,pt" — bearing: constrains
- e35e070f10fd (2026-12-17, commit): "The generated module is optional in a no-Node checkout. Keep the existing connected, online and disconnected labels in that fallback without duplicating aggregation logic." — bearing: constrains
- 028cbba1e720 (2026-12-17, commit): "Repair 73577254d3 per lead contract: keep only the TS poolConnection helper authoritative and return {state,details}." — bearing: constrains
- 73577254d3c8 (2026-12-17, commit): "Implements (5470)=a and (5471)=a in pure TypeScript (poolConnection + order-independent status/retired aggregation in groupLockView) while keeping queue_verified_live, poolMetric, and slot layout inde" — bearing: constrains
- 261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui (2026-12-07, commit): "The modal is split into dashboard-locks.js (model, timer, actions) and dashboard-locks-view.js (DOM). Classic fragments share one IIFE scope, so hoisted declarations cross files and each file stays un" — bearing: constrains
- 261218-chore-locks-remote-telemetry-live-copy-i18n (2026-12-18, commit): "Docs-only branch (2 ticket files, +132 lines; 261218-chore-locks-remote-telemetry-live-copy-i18n promoted via ticket-handler with Sage design+completeness pass, auto-confirmed (5851), tickets.verify O" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js |
| scope.surface | cross-module | agents-plugin-tool/internal/wsdashboard/pages.go#L100-L165; agents-plugin-tool/internal/wsdashboard/asset_source_test.go#L46-L46 |
| scope.new_public_symbol | no | Decisions: preserve existing exported and unexported symbols |
| scope.new_type_contract | no | Decisions: preserve existing JSON, type, wire, store, and runtime contracts |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/testdata/locks-helpers.test.cjs#L12-L12; agents-plugin-tool/frontend/src/lock-view-elastic.test.ts#L65-L135 |
| complexity.reuse_points | confirmed | agents-plugin-tool/internal/wsdashboard/pages.go#L100-L165; agents-plugin-tool/internal/wsdashboard/asset_source_test.go#L46-L46 |
| complexity.side_effect_risk | moderate | Classic-script shared scope, ordered concatenation, and direct source loaders declarations move; agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js |
| risk.correctness | moderate | Verbatim split requires complete declarations, attached comments, imports or fragment order; agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js |
| risk.fit | low | Owner-confirmed (6927)=a and (6928)=a; umbrella 261127 Decisions; this ticket Decisions and Phase 1 enumerate mappings |
| risk.test | moderate | Phase 1 lists existing regression commands; behavior suites are not run during ticket preparation; agents-plugin-tool/internal/wsdashboard/testdata/locks-helpers.test.cjs#L12-L12; agents-plugin-tool/frontend/src/lock-view-elastic.test.ts#L65-L135 |
| risk.security_or_contract | moderate | Preserve all existing contracts for Classic-script shared scope, ordered concatenation, and direct source loaders; agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js |

## Phases

### Phase 1: Split `dashboard-locks-view.js` Into 3 Cohesive Fragments and Update Loaders

Decompose `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js` verbatim into the 3 settled classic-JS fragments (`dashboard-locks-view.js`, `dashboard-locks-telemetry.js`, `dashboard-locks-timeline.js`) preserving identical runtime behavior and zero functional regressions:

- **Fragments (exact cut points):**
  1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js` (`L1–482`, `23,702 B` / `23.15 KiB`)
  2. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-telemetry.js` (`L484–896`, `25,667 B` / `25.07 KiB`; `L483` blank)
  3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-timeline.js` (`L897–1534`, `35,278 B` / `34.45 KiB`)
- **Loader, comment, and test updates:**
  - `agents-plugin-tool/internal/wsdashboard/pages.go:152-153` and `agents-plugin-tool/internal/wsdashboard/asset_source_test.go:46`: replace `"dashboard-locks-view.js"` with `"dashboard-locks-view.js", "dashboard-locks-telemetry.js", "dashboard-locks-timeline.js"`.
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks.js:18`: update comment referencing `dashboard-locks-view.js` to list the 3-fragment split.
  - `agents-plugin-tool/internal/wsdashboard/testdata/locks-helpers.test.cjs` (`L12` and all `viewSrc` consumers incl. `L1149`, `L2079`): load and concatenate the 3 fragments in `pages.go` order into `viewSrc` (note `L1144-1145` requires `assets/generated/lock-pool-classic.mjs` from `npm run build`).
  - `agents-plugin-tool/frontend/src/lock-view-elastic.test.ts` (`L65-66`, `L132`): read elastic/badge blocks from `dashboard-locks-timeline.js` (or concatenated helper) and fix the cross-fragment assertion at `L132` (`lkIsElasticSlot`/`lkSlotCapText` call sites in Fragment 2 + `lkIsElasticTier` call site in Fragment 3; all three definitions remain in Fragment 3) to read the concatenated fragments or respective files.
  - `agents-plugin-tool/frontend/src/lock-view-wheel.test.ts:23`: verify it stays green against `dashboard-locks-view.js` (`// --- view gestures`..`// --- end view gestures` remain in Fragment 1).
  - Verify `internal/frontendcontract/testdata/allowlist.tsv:82-84,205` remains unchanged and clean under `npm run contract`.
- **Out of scope:** Migrating the Locks view to TypeScript, changing Locks UI styling/copy, altering telemetry polling semantics in `dashboard-locks.js`, or adding `.gitattributes` overrides.
- **Verification:**
  1. `npm run --prefix agents-plugin-tool/frontend build`
  2. `npm run --prefix agents-plugin-tool/frontend test`
  3. `npm run --prefix agents-plugin-tool/frontend test:node`
  4. `npm run --prefix agents-plugin-tool/frontend contract`
  5. `(cd agents-plugin-tool && go test -count=1 ./internal/wsdashboard)`
  6. Optional browser lane when Playwright env is available: `(cd agents-plugin-tool && go test -tags browser -count=1 -run "TestFrontendLocksNodeSuite|TestLocksTimelineBrowser" ./internal/wsdashboard)`
  7. Confirm `wc -c` of all 3 fragments `< 35,840 B` (`35 KiB`) and zero `.gitattributes` edits.

### Result (2100ee5c5360) - 2026-12-24

- **What landed (`2100ee5c5360`):**
  - Verbatim 3-fragment classic-JS split of `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js` (`84,648 B` -> `dashboard-locks-view.js` `23,702 B` `L1–482`, `dashboard-locks-telemetry.js` `25,667 B` `L484–896`, `dashboard-locks-timeline.js` `35,278 B` `L897–1534`; all `< 35,840 B`; `frag1 + "\n" + frag2 + frag3 == base`).
  - Registered `dashboard-locks-telemetry.js` and `dashboard-locks-timeline.js` immediately after `dashboard-locks-view.js` in `agents-plugin-tool/internal/wsdashboard/pages.go` and `agents-plugin-tool/internal/wsdashboard/asset_source_test.go`, and updated the modal comment in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks.js`.
  - Updated direct source-loading tests: `agents-plugin-tool/internal/wsdashboard/testdata/locks-helpers.test.cjs` concatenates all 3 fragments in `pages.go` order into `viewSrc`; `agents-plugin-tool/frontend/src/lock-view-elastic.test.ts` reads elastic/badge helpers and `lkTipShow` from `dashboard-locks-timeline.js` and `lkHostGroup` call sites from `dashboard-locks-telemetry.js`.
  - `.gitattributes`, `agents-plugin-tool/frontend/src/lock-view-wheel.test.ts`, and `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` remained untouched.
- **Verification:**
  - Byte counts & fidelity: `23,702 B` / `25,667 B` / `35,278 B` (all `< 35,840 B`); byte-exact reconstruction against `532b975912a7:dashboard-locks-view.js` (`84,648 B`).
  - `npm run --prefix agents-plugin-tool/frontend build` -> exit 0.
  - `npm run --prefix agents-plugin-tool/frontend verify` (`typecheck`, `test`, `test:node` across 176 wsdashboard + 6 wswhiteboard Node suites, and `contract` `TestFrontendSourceContract|TestJSTestwaitRatchet`) -> exit 0 (0 warnings).
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` -> exit 0.
  - `(cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -count=1 -timeout 20m ./internal/wsdashboard)` -> `ok` (`972.8s`).
  - Optional browser lane (`-tags browser`): `TestLocksTimelineBrowserSharedPools` PASS (`26.5s`), `TestFrontendLocksNodeSuite` PASS (`73/73`). `TestLocksTimelineBrowser` passed all Locks modal/timeline assertions through `closeModal` and failed on a pre-existing unrelated Exec HUD assertion (`locks-timeline.browser.cjs:826`, `group: null` because `locks_timeline_browser_test.go:214` seeds `OriginAgent` which `frontend/src/exec-hud-model.ts:303` excludes from the `.xgroup` user strip in favor of `#bgbadge`; out of scope per lead direction).
- **Review:** Full 4-lens uncapped `:large` read-only review over `532b975912a7..2100ee5c5360` (`correctness`, `fit`, `test`, `performance`) all returned clean with receipts recorded and zero escalations.
