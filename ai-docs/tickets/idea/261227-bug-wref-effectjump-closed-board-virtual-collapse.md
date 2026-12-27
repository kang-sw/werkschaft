---
title: "닫힌 보드 wref 클릭 시 effectJump 가상화 접힘으로 항목 포커스 유실"
related:
  261227-chore-browser-test-stale-expectations-batch-4: found this product fault and left TestWrefProductionBrowser red
---

# Closed-board wref click loses item focus because effectJump lets virtualization collapse the topic

## Background

Clicking a wref that targets an item on a closed board lands focus on the topic section instead of the item.

Found while working on `261227-chore-browser-test-stale-expectations-batch-4`, which left the test red per `(8635)`.

- `TestWrefProductionBrowser` (`internal/wsdashboard`) passes all 5 `open/*` sub-cases after `testdata/wref-browser.cjs:92-96` was fixed to open the `details.system-run` folded by `0cbc03abad`.
- It then fails on `closed/board/item-42/click`. After `/s/wrefclosed/closed?from=30` loads, `effectJump` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-navigation-history.js:193-210`) hydrates `section#topic-706c616e` and calls `wbHistory.loadTarget`.
- Root cause: unlike `boardJump` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-frames-nav.js:38-40,113-129`; `1477bdcac9`), `effectJump` has neither a `BoardViewport.beginUpdate` batch nor a `virtualHoldTarget` guard.
- As a result `wbHistory.loadTarget -> materialize -> kept.apply()` (`agents-plugin-tool/internal/wswhiteboard/assets/stream-navigation.js:46`) `-> BoardViewport.commitUpdate -> virtualReconcile -> virtualCollapse` detaches `.topic-stream` (inert) before `find(h, id)` at `:47`.
- Focus therefore lands on `SECTION#topic-706c616e.topic.closed` instead of `div#item-42.srow.wb-hitem`.

Sub-cases after `closed/board/item-42/click` have not run and remain blocked behind this fault.

## Phases

### Phase 1: Keep the jump target mounted in effectJump

`effectJump` must keep the destination topic mounted until history navigation has selected the target, so the closed-board item receives focus. `boardJump` is the existing pattern.

Verification: `TestWrefProductionBrowser` passes by name (`-tags browser`), including the previously unreached sub-cases. Any further product fault they reveal is recorded. Remove the test's entry from `agents-plugin-tool/scripts/browser-allow-list.txt` when it passes.
