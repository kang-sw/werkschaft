---
title: "접힌 그룹의 보관된 세션에서 설정을 열면 작업 공간이 빠지는 문제"
blocked-by: 261227-chore-browser-test-stale-expectations-and-fixtures#phase1
related:
  261227-chore-browser-test-stale-expectations-and-fixtures: Phase 1 wires seedPostCutoverFloor on TestSettingsGearScopeBrowser and leaves case 8 red under its tests-only rule (8635) for this fix
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: its allow-list needs this stem until the repair lands
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 9567331226b7d615
sage-review-completeness-reviewed: 9567331226b7d615
promoted: 2026-12-27
completed: 2026-12-27
---

# Settings gear loses the workspace for an archived session in a folded rail group

## Background

`TestSettingsGearScopeBrowser` (`settings_gear_scope_browser_test.go:20`,
`testdata/settings-gear-scope.browser.cjs:112-115`), case 8 ("global gear in an archived
session"), wants the settings page with `worktree=w1` and gets `scope=global` with an empty
worktree. The other cases pass.

Cause, originally reported by the worker of the related chore at `ca9d7ff29a` and verified
against HEAD `fcbe5ecaed`:

1. Since `7b2f4e3e88` (2026-12-11, `fix(rail): retain cold hover and fold sources as strings`),
   `hoverStrip` (`assets/rail-sources.js:24-39`) removes every `.rended` fold container from the
   DOM and keeps its rows as string records (`{ cls: "rended", kind, keys, rows, ... }`) in the
   private `hoverSources` `WeakMap` keyed by each `.rsessions` container (`hoverRows` at `:56-65`
   reads both live DOM rows and `hoverSources` entries; canonical row inputs are also maintained
   via `WsRail.rowInputFull`/`rowInputPatch` in `dashboard-stream-connect.js:284-286,343`).
2. `shSettingsView` (`assets/dashboard-shell-host.js:126-143`) builds `ws.sessions` strictly via
   `q(".rs[data-rid]", ws)` (`:136`) on the live DOM.
3. Because `archivedone` (`settings_gear_scope_browser_test.go:108-110`) sits inside the folded
   `.rended[data-k="arch"]` group stripped from the DOM, `shSettingsView` omits it from
   `ws.sessions`, so `window.WsShell.settingsView` (`assets/shell.js:350-374`) finds no matching
   session and returns an empty workspace — directly contradicting the `settingsView` contract
   comment (`assets/shell.js:355-357`: *"An archived session keeps only its project and worktree,
   since the backend rejects a session context without a live session"*).

The probe showed the fold `arch:1` and no `.rs` row for the archived session in the DOM.

Paths are under `agents-plugin-tool/internal/wsdashboard/`.

## Decisions

- (8700) `shSettingsView` finds the session through the rail's own source of rows, which also
  covers folded rows, and not through the DOM alone. Settled by the lead as a technical item
  under the standing low-risk autonomy.
  Rejected: render folded rows again, because `7b2f4e3e88` removed them to keep the page small.
  Rejected: change the expectation of case 8, because the missing workspace is what the user sees.
- Compatibility tier: **T0** against `v0.56.2` (browser-local rail lookup and tests only; no
  server markup, HTTP, MCP, or persistent store changes).

## Constraints

- Do not put folded rows back into the DOM, and do not unfold a group to find a session.
- Do not change the assertion of case 8 (`testdata/settings-gear-scope.browser.cjs:112-115`).
- Place any new fold-row lookup helper in `assets/rail-sources.js` (`15,596 B <= 30,720 B` Wave 2
  ceiling, LF-only) rather than growing legacy-sized `assets/dashboard-shell-host.js`
  (`40,799 B`).
- New/modified test waits must be condition-based (`ai-docs/manuals/testing.md`); use headless
  Playwright only on the Home Mac.
- Expected compatibility tier: T0 (page behavior only).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)

## Prior Decisions

- 7b2f4e3e88 (2026-12-11, commit): "Replace detached DOM retention with owner-scoped string records and keyed fold slots. Cold readers and keyed deltas use those records without parsing." — bearing: constrains
- eda7339f99 (2026-11-29, commit): "dashboard-shell-host.js: shSettingsView collects the rail model from the DOM (.rws/.rwt/.rs[data-rid], gear datasets); shGearHref is the single gear->URL path." — bearing: supports
- 172c7e9b73 (2026-12-23, commit): "Preserved existing invariants: did not alter shSettingsView/settingsMerge on Settings workflow.mode 4-scope UI." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | assets/rail-sources.js, assets/dashboard-shell-host.js, optional unit test in internal/wsdashboard/ |
| scope.surface | internal | client-side rail-to-settings context lookup only; no HTTP, MCP, or store changes |
| scope.new_public_symbol | no | internal window.WsRail helper in assets/rail-sources.js only |
| scope.new_type_contract | no | T0 browser UI lookup fix only |
| scope.test_surface | existing | settings_gear_scope_browser_test.go:20, testdata/settings-gear-scope.browser.cjs:112-115, TestRailLayoutShadowColdFold, TestRailLayoutShadowColdFolderMembership, TestRailLayoutFoldGroupMembers, TestRailWorktreeFoldMarkup, frontend-rail-layout.test.js, TestBoardJSONGoldenParity, TestCSSClassesDoNotCollideAcrossModules, TestScriptLineStartMetadata |
| complexity.reuse_points | confirmed | hoverSources and hoverRows in assets/rail-sources.js:7,56-65; shSettingsView in assets/dashboard-shell-host.js:126-143; WsShell.settingsView in assets/shell.js:350-374 |
| complexity.side_effect_risk | low | reading folded session IDs from owner-scoped hoverSources across every .rsessions under .rws (with empty worktree for plain-folder workspaces outside .rwt and live: false) preserves 7b2f4e3e88 memory savings without parsing DOM |
| risk.correctness | low | exact cause verified in rail-sources.js:24-39, dashboard-shell-host.js:126-143, and shell.js:350-374 |
| risk.fit | low | matches existing foldedLabels pattern in rail-sources.js:18-23 and keeps dashboard-shell-host.js edit minimal |
| risk.test | low | TestSettingsGearScopeBrowser case 8 already asserts the exact expected behavior; prerequisite seedPostCutoverFloor is in blocked-by 261227-chore-browser-test-stale-expectations-and-fixtures#phase1 |
| risk.security_or_contract | low | T0; browser-local settings context resolution only |

## Phases

### Phase 1: Find folded sessions when the settings page opens

- Expose a cold-safe session lookup on `window.WsRail` (`assets/rail-sources.js`) that reads
  `hoverSources` `.rended` keys across every `.rsessions` under each `.rws` (matching
  `hoverRows`, so plain-folder workspaces rendered by `dashboard.tmpl:641` outside any `.rwt`
  are covered as well as repository worktrees) without parsing or inserting DOM nodes. Use it
  from `shSettingsView` (`assets/dashboard-shell-host.js:126-143`) as in `(8700)` to populate
  the session entries expected by `window.WsShell.settingsView` (`assets/shell.js:350-374`):
  session `rid` (from the stored `.rended` keys, matching `s.rid`), `worktree` (from the enclosing `.rwt`'s gear
  or `""` when there is no enclosing `.rwt`), and `live: false` (folded `.rended` rows are
  never live: the template omits the session gear on archived rows and `InSessionList()` keeps
  every live row out of the ended fold, so do not parse row HTML to determine liveness).
- Check other callers that query `.rs` rows only from the live DOM (`assets/shell.js:480`
  `railActiveWorkspace`, `assets/dashboard-shell-host.js:808`, `assets/dashboard-actions.js:181`,
  `assets/dashboard-http-auth-requests.js:441`, `assets/dashboard-session-hire.js:48`,
  `assets/dashboard-lead-permissions.js:86,118`, `assets/dashboard-companion-alert.js:70`,
  `assets/dashboard-companion-stage-signals-state.js:256`,
  `assets/dashboard-rail-popover-actions.js:310`, `assets/dashboard-settings-rows.js:565`) and
  list what was checked. Repair a place in this ticket only if it shows the same fault and the
  change is as small; name the others in the Result.
- Verification:
  - Prerequisite: start on a base that includes
    `261227-chore-browser-test-stale-expectations-and-fixtures#phase1` (which adds
    `seedPostCutoverFloor` to `TestSettingsGearScopeBrowser`).
  - From `agents-plugin-tool/`: run
    `go test -tags browser -run '^TestSettingsGearScopeBrowser$' ./internal/wsdashboard`
    with `WS_PLAYWRIGHT_MODULE` and `PLAYWRIGHT_BROWSERS_PATH` set (explicit `--- PASS`, no
    silent skips) — all cases green without changing case 8.
  - From `agents-plugin-tool/`: run the rail fold & parity suite
    `WS_REQUIRE_FRONTEND_BUILD=1 go test -count=1 -run '^(TestRailLayoutShadowColdFold|TestRailLayoutShadowColdFolderMembership|TestRailLayoutFoldGroupMembers|TestRailWorktreeFoldMarkup|TestBoardJSONGoldenParity|TestCSSClassesDoNotCollideAcrossModules|TestScriptLineStartMetadata)$' ./internal/wsdashboard`
    and from repo root run
    `node --test agents-plugin-tool/internal/wsdashboard/frontend-rail-layout.test.js`.
  - If the browser lane's allow-list
    (`261226-feat-browser-playwright-sweep-lane-and-skip-visibility`) has landed before close,
    remove `TestSettingsGearScopeBrowser`'s entry (otherwise note that in the Result).

### Result (9d6b47fb9c) - 2026-12-27

`window.WsRail.foldedSessions` (`assets/rail-sources.js`, 16,128 B) reads the stored `.rended`
keys under a rail workspace, and `shSettingsView` adds them as `live: false` sessions with the
enclosing `.rwt` worktree (`""` for a plain folder). No folded row is rendered or parsed, and
case 8 is unchanged.

Verification on `9d6b47fb9c`:
- `TestSettingsGearScopeBrowser` (browser tag): PASS, not skipped.
- The seven rail fold and parity tests named in Phase 1, with `WS_REQUIRE_FRONTEND_BUILD=1`: PASS.
- `node --test` on `frontend-rail-row-signals.test.js` (with a new `foldedSessions` case) and
  `frontend-rail-layout.test.js`: 35/35.
- `go test -count=1 ./internal/frontendcontract`: ok.

Review: full (correctness, fit, test, performance; medium tier) over `d4cb6bd25f..9d6b47fb9c`,
all clean. Minor, not changed: `folderOf` in `dashboard-shell-host.js` would read better as
`worktreeOf`; `foldedSessions` repeats the fold traversal of `hoverRows`; the unit fixture has one
rows box and no integration assertion covers the plain-folder empty worktree.

Other live-DOM `.rs` lookups, checked by reading only (not reproduced, none changed):
- `assets/shell.js` `railActiveWorkspace`: looks like the same kind of fault. A session viewed from
  a folded group has no `.cur` or `data-active` row, so the lookup falls back to a selected
  worktree header or the first workspace. Its callers are settings and onboarding pages. It needs
  the viewed session id, so it is not the same small change.
- `assets/dashboard-shell-host.js` companion label: with no header name and a folded row, the label
  falls back to the raw session id.
- `dashboard-actions.js` (label head), `dashboard-http-auth-requests.js`,
  `dashboard-session-hire.js`, `dashboard-lead-permissions.js`, `dashboard-companion-alert.js`,
  `dashboard-companion-stage-signals-state.js`, `dashboard-rail-popover-actions.js`,
  `dashboard-settings-rows.js`: they act on live or materialized rows, or already handle a missing
  row.

The browser lane allow-list (`261226-feat-browser-playwright-sweep-lane-and-skip-visibility`) had
not landed, so there was no `TestSettingsGearScopeBrowser` entry to remove. That ticket should not
list it.
