---
title: "접힌 그룹의 보관된 세션에서 설정을 열면 작업 공간이 빠지는 문제"
related:
  261227-chore-browser-test-stale-expectations-and-fixtures: found it; TestSettingsGearScopeBrowser case 8 stays red there under (8635)
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: its allow-list needs this stem until the repair lands
---

# Settings gear loses the workspace for an archived session in a folded rail group

## Background

`TestSettingsGearScopeBrowser`, case 8 ("global gear in an archived session"), wants the settings
page with `worktree=w1` and gets `scope=global` with an empty worktree. The other cases pass.

Cause, as reported by the worker of the related chore at `ca9d7ff29a`:

1. Since `7b2f4e3e88` the rows of a folded rail group are kept as strings outside the DOM
   (`assets/rail-sources.js`).
2. `shSettingsView` (`assets/dashboard-shell-host.js`) looks for the session only among the
   `.rs` rows in the DOM.
3. An archived session inside a folded group therefore looks like a session that is not listed,
   and the settings page opens without its workspace. This contradicts the comment on
   `settingsView` in `assets/shell.js`.

The probe showed the fold `arch:1` and no `.rs` row for the archived session in the DOM.

Paths are under `agents-plugin-tool/internal/wsdashboard/`.

## Decisions

- (8700) `shSettingsView` finds the session through the rail's own source of rows, which also
  covers folded rows, and not through the DOM alone. Settled by the lead as a technical item
  under the standing low-risk autonomy.
  Rejected: render folded rows again, because `7b2f4e3e88` removed them to keep the page small.
  Rejected: change the expectation of case 8, because the missing workspace is what the user sees.

## Constraints

- Do not put folded rows back into the DOM, and do not unfold a group to find a session.
- Do not change the assertion of case 8.
- Expected compatibility tier: T0 (page behavior only).

## Phases

### Phase 1: Find folded sessions when the settings page opens

- Change the lookup as in (8700).
- Look for other code that reads a session only from the `.rs` rows in the DOM and list what was
  checked. Repair a place in this ticket only if it shows the same fault and the change is as
  small; name the others in the Result.
- Verification: `TestSettingsGearScopeBrowser` headless is green in all cases without a change to
  case 8. The rail fold tests, `TestBoardJSONGoldenParity`,
  `TestCSSClassesDoNotCollideAcrossModules` and `TestScriptLineStartMetadata` with
  `WS_REQUIRE_FRONTEND_BUILD=1` pass.
