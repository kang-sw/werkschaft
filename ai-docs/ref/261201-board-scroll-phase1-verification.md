# Board scroll controller Phase 1 verification — 2026-12-02

Ticket: 261201-feat-ws-board-single-scroll-controller.
Branch: impl/develop/stuck-brick-grape. Implementation base: a6b8773d5.
Fixture repair commit: f0dcdd50891e10bee05c7fccfb719c45fb1fc8d1.
Implementation commit: 637a00b8152529922d0ba4ce310bd017784f9125.

Phase 1 unifies outer writes, input arbitration, lifecycle ownership and the
shared history bridge. Phase 2 orchestration and resilient late reading anchors
are pending. The ticket plan remains unchanged in ready/.

## Verification commands

Commands ran in agents-plugin-tool/ except root Git/ticket audits.

- node frontend/build.mjs --install — exit 0.
- python3 scripts/generate-package-assets.py — exit 0.
- env -u WS_PLAYWRIGHT_MODULE node --test internal/wsdashboard/*.test.js —
  exit 0; 852 passed, 0 failed, 0 skipped.
- env -u WS_PLAYWRIGHT_MODULE node --test internal/wsdashboard/testdata/*.test.cjs —
  exit 0; 1,345 tests, 1,327 passed, 0 failed, 18 existing skips.
- env -u WS_PLAYWRIGHT_MODULE go test ./internal/wsdashboard -run 'TestBoard(Anchor|ScrollStability|FreeCanvas|Virtualize|DialAndPreview)Contracts|TestBoardScrollControllerContracts' -count=1 —
  exit 0; both new sibling suites execute through the new Go wrapper.
- go test -count=1 ./internal/wswhiteboard/... ./internal/wstestutil/... —
  exit 0; both packages passed, without short mode.
- env -u WS_PLAYWRIGHT_MODULE go test ./internal/wswhiteboard -run TestViewKit -count=1 —
  exit 0 after the final shared bridge changes.
- go test -count=1 ./internal/wstestutil/... — exit 0; AST timer ratchet passed.
- GOOS=windows go vet ./... — exit 0.
- WS_PLAYWRIGHT_MODULE=/Users/kang-sw/.npm/_npx/e41f203b7505f1fb/node_modules/playwright go test ./internal/wsdashboard -run '^TestBoardScrollStabilityBrowser$' -count=1 —
  exit 0; required Chromium acceptance executed.
- WS_PLAYWRIGHT_MODULE=/Users/kang-sw/.npm/_npx/e41f203b7505f1fb/node_modules/playwright node --test internal/wsdashboard/testdata/board-scroll-stability.browser.cjs —
  exit 0; 6 passed, 0 failed, 0 skipped.
- git diff --check — clean.
- ws/tickets.verify({paths:["ai-docs/tickets/ready/261201-feat-ws-board-single-scroll-controller.md"]}) — OK true; no findings, warnings or advisories.

The CJS glob's existing skips are separate from the required board browser
acceptance. Playwright **1.60.0** used Chromium **148.0.7778.96**.
Browser cases cover resize/reveal restoration; wheel + forceFull mutation
with >150ms/<280ms pauses with/without scrollend; and **390x844 mobile**
and **1440x900 production split-column** matrices. Each layout exercises
cold/warm lifecycle/history ownership and legacy adoption; sheet capture/restore,
dock reparent/undock restoration, Overview entry/exit, the actual drag-edge
helper, and inner viewKit navigation. The fixture supplies DOM reparenting and
unrelated application-service adapters; it runs shipped controller, free-canvas,
scheduler, bootSession, history init, viewKit and restoration/navigation helpers.
Setter/scrollTo logs check momentum and drag/geometry isolation. Page errors fail.

New manual-clock/source suites: **29 passed**, 0 skipped. They instrument
free-canvas, non-free anchor/tail, toolbar/sheet/title/frame/find, history
keep/pin/jump/cancel and actual outer writes. They cover both rebase signs,
calm immediate settlement, duplicate idle, stale/session handles, coalesced/
delayed/clamped attribution, genuine input/smooth interruption, keyboard/inner
filtering, pointer id zero and dock-origin/held-edge drag recovery.
Native listeners read geometry zero times. Ordinary free scroll frames sample
outer top once and card heights zero times.

## Existing-suite repairs

Untouched-base archive runs reproduced initial failures: JS 20, CJS 5.
The implementation initially introduced three CJS regressions; those were fixed.
Commit f0dcdd508 repairs inherited fixtures' missing appendChild/module-scope
dependencies and matches current exact HUD selectors/idle-background semantics.
Performance budgets remain unchanged. Thirty empty voice-source lines were
removed to satisfy its unchanged <1,019-line contract. Oversized fixtures retain
nonpositive byte growth.

## Per-action cost comparison

Command on base and implementation:
env -u WS_PLAYWRIGHT_MODULE node --test internal/wsdashboard/testdata/board-anchor.test.cjs internal/wsdashboard/testdata/session-swap-layout.test.cjs

The base archive used absolute test paths beneath
/tmp/board-scroll-base/agents-plugin-tool. Both runs passed **41/41**, no skips.
Shipped-source fixture counters match before/after:

| Action | Outer rect/top reads | Other/current rect reads | Keep/render inspections | DOM ops |
| --- | --- | --- | --- | --- |
| Non-current topic update | 0 / 0 | 0 / 0 | 1 / 1 | 13 |
| Three non-current frame heights in one batch | 0 / 0 | 0 / 0 | 0 / 0 | 3 |
| Current topic update (staged) | 1 / 0 | 0 / 2 | 1 / 3 | 3 |
| Current-card frame height | 0 / 0 | 0 / 0 | 1 / 1 | 0 |

The three-height batch schedules one rAF. Cold/warm boot retains one forced
layout flush and contiguous reads. Existing contracts retain one sampled outer
top and zero card offsetHeight reads per ordinary scroll frame, zero cold
collapse top reads, read-before-write collapse, rAF scrollend and no idle frame
loop. New-owner manual clocks show zero scheduled frames/timers after clean
quiet settlement. Controller actions add **0 file operations and 0 process
spawns**. State, ledgers and handles remain in memory.

## Independent audit and boundaries

Two independent read-only code-review-lite audits ran. The first found eight
important issues, all corrected with regression coverage before the next audit.
The second identified three remaining important gaps: hidden/reveal and Overview
resumption, grown bounds/superseded smooth targets, and non-free pin observers
missing growth above the reference. All three are corrected and tested. A strict
final diff audit checked every Phase 1 contract, writer inventory, test wrapper,
byte/LF/CSS/timer budget and T0 boundary after acceptance passed.

Resume uses the existing read/reveal/size paths. On Overview exit, the runway
returns before cards become absolute, preventing transient native clamping;
this path adds one conditional runway style write and no geometry probe.
Navigation refreshes bounds in its read phase, cancels a replaced smooth jump
at a no-op offset and retires its old pin/alignment. Non-free pin RO watches
scroller children, the reference parent and the reference. Extra regressions
cover foreign pointer releases and preserve the current anchor-align handle.
The six Chromium cases include hidden mobile boot and Overview exit without
an artificial selection. Native handlers still perform zero geometry reads.
Window keyboard capture and inner-only find navigation follow the ticket's
explicit keyboard/inner-isolation contracts. No Phase 2 orchestration was added.

T0: asset/test behavior only. No protocol, tool/argument, shared store/schema,
config/manifest, tracker event, route, stream envelope or frame postMessage
shape changed. Existing anchor/cache persistence keys remain. Standalone
whiteboard behavior is covered by the shared viewKit Go tests.

## Byte/LF/CSS audit

UTF-8 bytes against a6b8773d5. Every new/modified non-exempt source/test file is
<40,960 B; inherited oversized files have <=0 net growth. All touched files have
zero CR bytes. No CSS file changed; zero :has( selectors were added. No Go test
adds raw time.Sleep. Ticket/receipt sizes are checked separately at commit.

| File | Before B | After B | Delta B |
| --- | ---: | ---: | ---: |
| agents-plugin-tool/internal/wsdashboard/assets/cards-drag.js | 19,168 | 19,337 | +169 |
| agents-plugin-tool/internal/wsdashboard/assets/cards-mount.js | 22,999 | 23,187 | +188 |
| agents-plugin-tool/internal/wsdashboard/assets/cards-sheet.js | 13,661 | 13,870 | +209 |
| agents-plugin-tool/internal/wsdashboard/assets/cards-toolbar.js | 41,298 | 39,872 | -1,426 |
| agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-anchor.js | 28,631 | 29,665 | +1,034 |
| agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-free-canvas.js | 28,161 | 30,258 | +2,097 |
| agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-gesture.js | 2,284 | 18,405 | +16,121 |
| agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-reveal.js | 4,352 | 4,492 | +140 |
| agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-scroll.js | 21,303 | 22,104 | +801 |
| agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js | 37,216 | 37,290 | +74 |
| agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames.js | 39,542 | 39,880 | +338 |
| agents-plugin-tool/internal/wsdashboard/assets/dashboard-lifecycle.js | 16,056 | 16,135 | +79 |
| agents-plugin-tool/internal/wsdashboard/assets/dashboard-voice.js | 40,643 | 40,613 | -30 |
| agents-plugin-tool/internal/wsdashboard/board_snap_deck_test.go | 2,062 | 2,252 | +190 |
| agents-plugin-tool/internal/wsdashboard/frontend-companion-sources.test.js | 37,118 | 37,177 | +59 |
| agents-plugin-tool/internal/wsdashboard/frontend-companion-vrm.test.js | 141,650 | 141,634 | -16 |
| agents-plugin-tool/internal/wsdashboard/frontend-idle.test.js | 22,860 | 22,909 | +49 |
| agents-plugin-tool/internal/wsdashboard/frontend-interaction.test.js | 25,894 | 25,903 | +9 |
| agents-plugin-tool/internal/wsdashboard/frontend-perf-1642.test.js | 32,347 | 32,356 | +9 |
| agents-plugin-tool/internal/wsdashboard/frontend-perf-switch-scroll.test.js | 51,765 | 51,757 | -8 |
| agents-plugin-tool/internal/wsdashboard/frontend-settings-gear-scope.test.js | 16,509 | 16,601 | +92 |
| agents-plugin-tool/internal/wsdashboard/testdata/board-navigation.test.cjs | 16,489 | 16,516 | +27 |
| agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-controller.test.cjs | 0 | 12,443 | +12,443 |
| agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-ownership.test.cjs | 0 | 13,143 | +13,143 |
| agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-stability.browser.cjs | 8,291 | 18,877 | +10,586 |
| agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-stability.test.cjs | 17,874 | 18,059 | +185 |
| agents-plugin-tool/internal/wsdashboard/testdata/session-cache-frames.test.cjs | 5,124 | 5,160 | +36 |
| agents-plugin-tool/internal/wsdashboard/testdata/session-switch-stale-hud.test.cjs | 43,609 | 43,583 | -26 |
| agents-plugin-tool/internal/wsdashboard/testdata/shell-post-layout.test.cjs | 9,850 | 9,921 | +71 |
| agents-plugin-tool/internal/wswhiteboard/assets/card-find.js | 21,249 | 21,998 | +749 |
| agents-plugin-tool/internal/wswhiteboard/assets/stream-view.js | 35,955 | 38,848 | +2,893 |
| agents-plugin-tool/internal/wswhiteboard/view_kit_test.go | 24,644 | 24,605 | -39 |

Ticket: 40,518 B (39,037 B before; +1,481 B appended Result only).
Receipt: 11062 B. The original ticket is byte-identical after removing
the appended Phase 1 Result; Phase 2 and both phase plans are unchanged.
