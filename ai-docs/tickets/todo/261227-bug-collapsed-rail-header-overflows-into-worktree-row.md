---
title: "접힌 레일 헤더의 배지가 유휴 상태에서 워크트리 행 영역을 넘치는 문제"
related:
  261227-chore-browser-test-stale-expectations-batch-3: discovered and held red as product fault #2 per (8635)
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: its allow-list entry for TestRailWorktreeFoldBrowser points here until this lands
---

# Collapsed rail header badge overflows `.wthd` worktree row at idle

## Background

During Batch 3 (`261227-chore-browser-test-stale-expectations-batch-3`, `0c030d78e6`), `TestRailWorktreeFoldBrowser` remained red on a confirmed product regression (held untouched per `(8635)`):

- At collapsed idle, `.gs` (`275.11..289.72`) overflows `.wthd` (`8..272`) by `17.7 px`.
- Commit `b3d1078137` removed `display:none` on `.rnew` and `.r-config-gear` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-leads-compact.css:215-219`, causing the action controls to consume width inside the collapsed idle header and push `.gs` outside `.wthd`.

## Open Decision Queue

Last ID: (8744)

- (8743) [open] [announced] Split out as a `todo/` bug ticket `261227-bug-collapsed-rail-header-overflows-into-worktree-row` per `(8635)`. Compatibility tier T0 (dashboard CSS only).
- (8744) [open] [technical] Restore collapsed-idle space accounting (or idle hiding while preserving hover/focus-within access to `.rnew`/`.r-config-gear`) in `assets/dashboard-rail-leads-compact.css:215-219` so `.gs` fits inside `.wthd` without overflowing, over widening `.wthd` or dropping `.gs` — directly addresses the `b3d1078137` regression while preserving the settings-gear discoverability intent from `b3d1078137`.

## Constraints

- Compatibility tier T0: CSS only; preserve settings gear discoverability and `TestSettingsGearScopeBrowser` / `dashboard-style.md` rules.
- Follow `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, and `ai-docs/manuals/testing.md`.

## Phases

### Phase 1: Keep `.gs` within `.wthd` at collapsed idle

- Reproduce the `17.7 px` overflow in `TestRailWorktreeFoldBrowser` headless on base and inspect `b3d1078137` intent so hover/focus access to `.rnew` and `.r-config-gear` does not regress.
- Apply `(8744)` in `dashboard-rail-leads-compact.css`.
- Verification: `TestRailWorktreeFoldBrowser` and `TestSettingsGearScopeBrowser` headless PASS (0 skip); `TestCSSClassesDoNotCollideAcrossModules`, `TestJSTestwaitRatchet`, and `npm run --prefix frontend verify` PASS. Remove the `TestRailWorktreeFoldBrowser` entry from `agents-plugin-tool/scripts/browser-allow-list.txt` if present.
