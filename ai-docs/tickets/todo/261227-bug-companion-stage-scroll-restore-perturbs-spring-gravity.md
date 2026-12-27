---
title: "레일 목록 교체 후 스크롤 복원 시 컴패니언 스프링 중력이 흔들리는 문제"
related:
  261227-chore-browser-test-stale-expectations-batch-3: discovered and held red as product fault #3 per (8635)
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: its allow-list entry for TestCompanionStageWindowBrowser points here until this lands
---

# Companion stage scroll restore after `#rlist` swap perturbs spring gravity

## Background

During Batch 3 (`261227-chore-browser-test-stale-expectations-batch-3`, `0c030d78e6`), `TestCompanionStageWindowBrowser` remained red on a confirmed product regression (held untouched per `(8635)`):

- After `#rlist` swap restores the prior scroll position, spring gravity receives a spurious perturbation (`kick 0.00488 !== 0` at `agents-plugin-tool/internal/wsdashboard/testdata/companion-stage-window.browser.cjs:229`).
- Commit `66cc86c1d7` changed `bindScrollMotion` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage.js:6-12`) to initialize `scrollTop = 0` and read the actual scroll offset in a deferred `wsReadPhase`, while `onRailScroll` attaches synchronously — so when the restored `scrollTop` fires, `onRailScroll` computes a non-zero delta `savedTop - 0`.

## Open Decision Queue

Last ID: (8746)

- (8745) [open] [announced] Split out as a `todo/` bug ticket `261227-bug-companion-stage-scroll-restore-perturbs-spring-gravity` per `(8635)`. Compatibility tier T0 (dashboard JS only).
- (8746) [open] [technical] Guard `onRailScroll` in `bindScrollMotion` (`assets/dashboard-companion-stage.js:6-12`) so scroll events before the deferred `wsReadPhase` baseline settles (or during `#rlist` swap restoration) sync the baseline without applying a gravity kick, over reverting `66cc86c1d7` to synchronous layout reads — preserves the forced-reflow fix from `66cc86c1d7` while eliminating the spurious `savedTop - 0` kick.

## Constraints

- Compatibility tier T0: page script only.
- Do not reintroduce forced synchronous layout reads prohibited by `ai-docs/manuals/frontend-authoring.md`.
- Do not modify conversation scroll code (frozen by `(2038)=a`).

## Phases

### Phase 1: Baseline scroll motion without spurious kick on `#rlist` swap

- Reproduce `kick 0.00488 !== 0` in `TestCompanionStageWindowBrowser` headless on base.
- Apply `(8746)` in `assets/dashboard-companion-stage.js`.
- Verification: `TestCompanionStageWindowBrowser` headless PASS (0 skip) with `kick === 0` after `#rlist` swap and genuine user scrolls still driving companion scroll motion; `TestJSTestwaitRatchet`, `TestScriptLineStartMetadata`, and `npm run --prefix frontend verify` PASS. Remove the `TestCompanionStageWindowBrowser` entry from `agents-plugin-tool/scripts/browser-allow-list.txt` if present.
