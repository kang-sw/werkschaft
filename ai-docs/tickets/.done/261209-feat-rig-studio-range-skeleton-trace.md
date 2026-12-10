---
title: "Rig Studio 타임라인 S 구간 지정 · N등분 스켈레톤 트레이스 채팅 붙여넣기"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 85d26d1ce3817c0d
completed: 2026-12-10
---

# Rig Studio Timeline `S` Range Marker and N-Split Skeletal Trace Paste-to-Chat

## Background

When iterating on companion animation clips in Rig Studio with the embedded agent chat (`#studioChat`), the user often needs to point at a specific motion sub-range on the timeline and show the agent how the skeleton moves across that span. Today, Rig Studio already provides:

- Interactive timeline scrubbing and playhead readout (`dashboard-companion-rig-studio-timeline.js`, `dashboard-companion-rig-studio.js`, `authoring-timeline.ts`).
- `C` shortcut inserting a single-timestamp mention `[t NN.NNs]` via `studio-insert-text` (`timeline-mention.ts`).
- Multi-frame composite PNG capture with `skeletal_trace` overlays (ghosts, ribbons, bones, joints, reversal indicators, timestamps, and legend) in `sequence-capture.ts` and `skeletal-trace-render.ts`.
- PNG upload and `#studioChat` composer staging via `attach-ref` `postMessage` in `capture-controller.ts` and `dashboard-composer-images.js`.

However, there is no keyboard-driven way on the timeline to mark an arbitrary `[startSec, endSec]` range, split it into `N` equal sub-intervals (`1`–`9`), capture a skeletal trace over those sub-intervals, and paste the composite image + range citation straight into `#studioChat`.

## Decisions

- **(2651)=a — Sub-interval skeletal trace composite contact sheet (`front_side`):** Pressing a digit `1`–`9` with a confirmed `[startSec, endSec]` range partitions `[startSec, endSec]` into `N` equal sub-intervals `[t_i, t_{i+1}]` (`i = 0 .. N-1`, where `t_i = startSec + (endSec - startSec) * i / N`). For each sub-interval, render a skeletal trace tile (ghosts, ribbons, bones, joints, reversal markers, and per-tile interval time label) using `front_side` (front + side) framing, and composite all `N` sub-interval tiles into **one `image/png` contact sheet** with header metadata and trace legend (`N = 1` produces a single-interval skeletal trace over `[startSec, endSec]`).
  - *Rejected:* `(b)` capturing `N+1` discrete boundary poses without sub-interval trace grouping; `(c)` uploading and attaching `N` separate PNG files into the composer.
- **(2652)=a — Pair image attachment with range mention text in `#studioChat`:** On capture completion, upload the composite PNG once via the existing `capture-controller.ts` path, stage it in `#studioChat` via `attach-ref` `postMessage` (staging only — never auto-dispatching a chat turn), **and** insert a range mention `[t <start>s~<end>s (<N>분할)]` (formatted to 2 decimal places, e.g. `[t 1.20s~1.91s (3분할)]`) into the composer via the existing `studio-insert-text` message (`focus: false` or keeping composer ready for user follow-up typing).
  - *Rejected:* `(b)` attaching the image only without inserting range text.
- **Keyboard & range-selection interaction (technical defaults, settled):**
  - Plain `S` (`KeyS` without `Ctrl`/`Meta`/`Alt` modifiers, ignored when focus is inside an editable input/textarea/select/contenteditable):
    - When idle (no active start marker): sets `startSec = currentPlayheadSec`; timeline renders a visible start marker pin and live shaded preview span between `startSec` and the moving playhead.
    - When start marker is pending (no confirmed end): sets `endSec = currentPlayheadSec`, normalizes `[min(a, b), max(a, b)]` if marked in reverse order, and enters the confirmed-range state (showing start/end pins, shaded span, and subtle `1–9` capture hint). If `|endSec - startSec| < 1e-4` (zero-width range), keep the start marker active and display a non-blocking hint instead of confirming a degenerate range.
    - When a range is already confirmed: resets and starts a fresh `startSec = currentPlayheadSec` marker.
  - `Esc`: clears any pending start marker or confirmed range (without blocking higher-priority modal/dialog escape handlers).
  - Plain digits `1`–`9` (`Digit1`–`Digit9` without modifiers, outside editable inputs): active **only** while a non-empty `[startSec, endSec]` range is confirmed; triggers the `N`-sub-interval skeletal trace capture and stages image + `[t <start>s~<end>s (<N>분할)]` text into `#studioChat`. While no range is confirmed, `1`–`9` is a no-op.
  - Existing `Cmd/Ctrl+S` save shortcut, `Space` playback, `C` single-point mention, and viewport shortcuts (`F`, `H`, `T`, `,`, `.`) remain unchanged.
  - Range state clears automatically when switching to a different clip so stale timestamps from a prior clip cannot be captured.
- **(2660) Capture request reuses the existing `frames` + `startSec`/`endSec` shape:** the range capture calls `captureSequence` with `frames: N`, `startSec`, `endSec`, `view: "front_side"`, and `overlay: "skeletal_trace"`; `resolveTraceIntervals` (`skeletal-trace.ts`) already partitions `[startSec, endSec]` into `N` equal trace intervals from `N + 1` boundaries for `frames > 1`. For `N = 1`, extend that branch to also take `frames === 1` when both `startSec` and `endSec` are given, so the single tile traces `[startSec, endSec]` instead of the playhead-lookback single path. The MCP path is unaffected: `createCaptureCommandGuard` and `ValidateCompanionStudioCaptureOptions` both reject `frames < 2`.
  - *Rejected:* a new `intervals: Array<{ startSec; endSec }>` / `subIntervals` request field — a parallel request shape for intervals the existing resolver already produces, against the no-duplicate-pipelines constraint.
- **(2661) `front_side` 7–9 tiles are local to the range capture; MCP caps stay at 6:** `computeSequenceLayout` caps `front_side` at 6 frames, mirrored by `createCaptureCommandGuard` (`capture-controller.ts`) and Go `companionStudioCapturePairFrames` (`companion_studio_capture_options.go`, "keep aligned"). Add a local-only cap override (e.g. a `maxFrames` option) that only the range capture passes, allowing `front_side` up to 9; lay out 7–9 tiles as 3 columns x 3 rows (3072 x 1488 px). The `studio.capture` MCP schema, command guard, and Go validator are unchanged. The upload endpoint already accepts `frame_count` <= 12 and PNG dimensions <= 4096 (`companion_studio_capture.go`), so no backend change is needed.
  - *Rejected:* raising the shared `front_side` cap to 9 — widens the `studio.capture` contract and breaks the frontend/Go alignment for a local-only need. 2 columns x 5 rows (2048 x 2448 px) for 7–9 tiles — more pixels and a tall sheet for the same content.
- **(2662) Chat-unavailable and upload-failure fallback mirrors the existing manual capture and `C` paths:** when `studioChatAvailable(doc, replyId)` is false, show the capture through `showCapturePreview` (download) and copy the range mention to the clipboard with a toast, as `createTimelineMentionHandler` does for `C`. On upload failure, report through the capture controller's `error` callback and fall back to the preview; insert the range mention into `#studioChat` only after `attach-ref` has been posted, so text and image stay paired.
- **(2663) Entry point and trace bones:** expose the range capture as a new method on the `mountStudioCapture` return value, running through its existing `serial` queue and `stageAttachment` (no second upload path). A trigger arriving while the controller's `pending > 0` is dropped (per the re-entrancy constraint), not queued. Trace bones follow the capture toolbar's trace mode (`key` / `full`), falling back to `key` when the toggle is `off`.
  - *Rejected:* always forcing `key` bones — ignores the user's existing trace-bones preference.
- **Compatibility tier: T0.** Pure client-side Rig Studio UI + capture composition reusing existing upload, `attach-ref`, and `studio-insert-text` contracts. No MCP tool, wire schema, persisted clip schema, or backend storage change.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- **Implementation Conventions (read before editing):**
  - `ai-docs/manuals/frontend-typescript.md` — author new/updated TypeScript modules under `agents-plugin-tool/frontend/src/` and rebuild generated bundles under `agents-plugin-tool/internal/wsdashboard/assets/generated/`.
  - `ai-docs/manuals/dashboard-style.md` — style timeline markers, preview highlight, and confirmed-range visual cues with Werkschaft's borderless tonal tokens (no harsh borders or unstyled raw overlays).
  - `ai-docs/manuals/live-ui-workflow.md` — follow the FE-first live-source verification loop and rebuild generated bundles locally from TS sources; generated bundles are git-ignored and must not be committed (`.gitignore#L30-L31`; `ai-docs/manuals/frontend-typescript.md`).
  - `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`.
- **No duplicate capture/upload pipelines:** reuse `sequence-capture.ts` / `skeletal-trace-render.ts` / `capture-controller.ts` / `timeline-mention.ts` messaging contracts rather than introducing a parallel capture or composer protocol.
- **Re-entrancy & concurrency guard:** ignore overlapping `1`–`9` capture triggers while a capture is already in progress, showing a brief non-blocking progress indicator until staging completes or fails.
- **Zero-impact on non-Studio views:** keep shortcuts strictly scoped to Rig Studio (and disabled when typing in `#studioChat` or any inspector input).

## Prior Art

- `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/sequence-capture.ts` — composite contact-sheet PNG renderer supporting `startSec`, `endSec`, `timesSec`, `front_side`, and `skeletal_trace`.
- `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/skeletal-trace-render.ts` — ghost/ribbon/bone/joint/reversal trace renderer and legend drawing.
- `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/capture-controller.ts` — single PNG upload + `attach-ref` `postMessage` staging to `#studioChat`.
- `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/timeline-mention.ts` — `C` shortcut sending `studio-insert-text` to `#studioChat`.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-timeline.js` & `dashboard-companion-rig-studio.js` — timeline DOM, playhead scrubbing, and global `Cmd/Ctrl+S` / `Space` keyboard handler.

## Prior Decisions

- 261206-feat-rig-studio-skeletal-trace-capture (2026-12-06, Result (504f43784)): "pure functions for interval planning (`frames` N+1 boundaries, `times_sec` with fallback lookback, single)" — bearing: supports
- 535621712f (2026-12-06, commit): "result.overlay and the upload overlay form field are set only when the trace actually rendered." — bearing: constrains
- c005f01df (2026-12-06, commit): "The frontend substring skeletal_trace skipped suppresses the generic overlay-not-rendered note; preserve that uploaded note even through legacy multi-frame fallback." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/sequence-capture.ts, capture-controller.ts, timeline-mention.ts; agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-timeline.js |
| scope.surface | cross-module | Studio keyboard/timeline, capture renderer and compact composer cooperate through existing messages |
| scope.new_public_symbol | no | T0 decision reuses upload, attach-ref and studio-insert-text; no new external API |
| scope.new_type_contract | yes | Internal only: range-state helper type and a local `front_side` cap override on the capture/layout options (2661); the capture request reuses `frames` + `startSec`/`endSec` (2660) |
| scope.test_surface | existing | agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/sequence-capture.test.ts, capture-controller.test.ts, timeline-mention.test.ts; new range-helper tests also planned |
| complexity.reuse_points | confirmed | Read captureSequence, planTraceRun, resolveTraceIntervals, uploadStudioCapture, createTimelineMentionHandler and composer message receiver in named source files |
| complexity.side_effect_risk | moderate | Capture seeks the evaluator and uses WebGL state; sequence-capture.ts#L79-L123 restores workspace/renderer in finally |
| risk.correctness | high | N=1 currently uses playhead lookback; front_side layout caps frames at 6, while this plan requires N=1..9 (sequence-capture.ts#L22-L29; agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/skeletal-trace.ts#L8-L29) |
| risk.fit | moderate | New shortcuts must coexist with modal/editable/repeat guards and classic timeline rendering |
| risk.test | high | Range transitions, renderer restoration, asynchronous upload and cross-frame staging require coverage across TS and browser integration |
| risk.security_or_contract | moderate | Preserve existing same-origin parent checks and attachment validation; agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-images.js#L455-L487 |

## Phases

### Phase 1: Timeline `S` Range Selection, N-Sub-Interval Skeletal Trace Capture, and `#studioChat` Staging

Implement the end-to-end Rig Studio timeline range-marker and `1`–`9` sub-interval skeletal trace paste-to-chat workflow:

1. **Timeline range state & visual overlay:**
   - Add a small pure state helper (unit-testable in isolation) managing `idle` -> `start-marked(startSec)` -> `range-confirmed(startSec, endSec)` transitions, reverse-order normalization, zero-width guard (`|endSec - startSec| < 1e-4`), `Esc` clearing, clip-change reset, and `N`-sub-interval partitioning (`N = 1..9` -> `N` contiguous `[t_i, t_{i+1}]` intervals clamped to clip duration).
   - Render start/end marker pins and shaded range span (live preview while `start-marked`, settled range highlight + subtle `1–9` affordance while `range-confirmed`) on the Rig Studio timeline using dashboard tonal tokens.
2. **Keyboard shortcut integration:**
   - Wire plain `S`, `Esc`, and `Digit1`–`Digit9` in Rig Studio's keyboard handler, strictly ignoring modifier combinations (`Ctrl`/`Meta`/`Alt`) and editable inputs so `Cmd/Ctrl+S` save and text editing are unaffected. Gate with the shared `canUseStudioShortcut(event, doc)` (`shortcuts.ts`) plus `!event.isComposing`, as the `C` handler does; it already rejects modifiers, key repeat, interactive/editable targets, and open modal overlays, so `Esc` never preempts dialog dismissal. Markup mode owns keys at the capture phase (`markup-controller.ts`), so range shortcuts are inert while it is active.
   - Guard against concurrent capture triggers while an async capture/upload is running (2663).
3. **Sub-interval skeletal trace contact-sheet composition:**
   - Call `captureSequence` with `frames: N`, `startSec`, `endSec`, `view: "front_side"`, `overlay: "skeletal_trace"` (2660), rendering each sub-interval's skeletal trace (`front_side` tiles, ghosts/ribbons/bones/joints/reversal cues, per-tile interval label from `traceTileLabel`) into one composite `image/png` with the existing clip/view header and trace legend.
   - Extend `resolveTraceIntervals` so `frames === 1` with explicit `startSec` and `endSec` traces `[startSec, endSec]` (2660).
   - Add the local-only `front_side` cap override and the 3 x 3 layout for 7–9 tiles in `computeSequenceLayout` (2661); leave the MCP-path caps untouched.
4. **`#studioChat` staging (image + range text):**
   - Upload the single composite PNG through `capture-controller.ts`, post `attach-ref` to `#studioChat` (staging only, no auto-send), and post `studio-insert-text` with `[t <start>s~<end>s (<N>분할)]`.
   - When chat is unavailable or the upload fails, follow the (2662) fallback.
   - Surface clear non-blocking status feedback on capture start, completion, zero-width guard, or upload failure.
5. **Verification:**
   - Unit tests covering the range state machine (`S` x1/x2/x3, reverse ordering, zero-width guard, `Esc`, clip switch, `Cmd/Ctrl+S` non-interference, editable-focus guard, `1`–`9` gating) and `N = 1..9` sub-interval partitioning.
   - Unit tests for `resolveTraceIntervals` (`frames: 1` with `startSec`/`endSec` yields `[startSec, endSec]`; `frames: 1` without them keeps the playhead lookback) and `computeSequenceLayout` (`front_side` 7–9 tiles accepted only with the local override, 3 x 3 layout; 7 without the override still throws), plus an unchanged `createCaptureCommandGuard` rejection of `front_side` `frames: 7`.
   - Unit/integration tests verifying sub-interval skeletal trace capture produces a single `image/png` with `N` sub-interval headers/tiles and triggers exactly one upload, one `attach-ref`, and one `studio-insert-text` with `[t <start>s~<end>s (<N>분할)]` without dispatching a chat turn; the chat-unavailable case shows the preview and copies the mention without upload (2662); a second digit press during a pending capture triggers no second upload (2663).
   - Live check in Rig Studio: an `N = 9` capture uploads successfully (stays under the 8 MiB `companionStudioCaptureMax` limit) and the staged composer shows the image plus range mention.
   - Frontend TypeScript typecheck + production bundle rebuild (generated bundles under `agents-plugin-tool/internal/wsdashboard/assets/generated/` are rebuilt locally and stay git-ignored) and targeted Go asset/dashboard test pass.

### Result (ecaf756) - 2026-12-10

Landed on `impl/develop/tug-oaf-traps` (`f061f14d19..ecaf756`):

- **Range state (de35973):** `companion-rig-studio-author/timeline-range.ts` holds the pure `idle -> start-marked -> range-confirmed` machine.
  - It is scoped by `packId + selectedKey`, so a clip or pack change reads back as idle.
  - Reverse marks are normalized. Spans under `1e-4` stay unconfirmed and report `zero-width`.
  - It also provides duration clamping, the `partitionTimelineRange` 1..9 split, and the `[t <s>s~<e>s (<N>분할)]` formatter.
- **Capture side (de031f5, 4549210):**
  - `computeSequenceLayout` takes a local `maxFrames` override, clamped to 6..9. `front_side` 7–9 tiles use a 3 x 3 grid at 3072 x 1488. MCP caps and `createCaptureCommandGuard` stay at 6.
  - `resolveTraceIntervals` traces `[startSec, endSec]` for `frames === 1` when both bounds are given.
  - `capture-controller.ts` `range()` drops requests while a capture is pending or markup is active. Otherwise it captures one `front_side` `skeletal_trace` sheet and uploads it once. It posts `attach-ref`, then `studio-insert-text` (`focus: false`, no chat turn) to the same frame.
  - When chat is unavailable or the upload fails, it shows the preview and copies the mention to the clipboard.
  - The capture is cancelled if the pack, reply target, or selected clip changes while it runs (review fix).
- **UI (d4c9034, e12fad5):** `timeline-range-controller.ts` handles plain `S`, `Esc`, and `Digit1`–`9`.
  - Gated by `canUseStudioShortcut` plus `!isComposing`; Shift is ignored.
  - Range overlays sit outside the nodes that are rebuilt with `replaceChildren()`: in `#track` before `#lane` (classic) and in `#w2Area` before `#w2Playhead` (wave2).
  - The listener is registered before viewport shortcuts, so one `Esc` clears the range before bone or cue selection.
  - The classic `updateTimelineTimeReadout` is the single sync point (`S.author.syncTimelineRange`). Idle syncs write nothing to the DOM.
  - Busy is shown as a static dim plus the capturing label, with no infinite animation. Five `js.companion.rig_studio.range.*` keys are added in all 11 locales.
- **Live acceptance (5b10ef5, ecaf756):** the Chromium script `companion-rig-studio-phase3.browser.cjs` drives the real daemon upload and composer. The Cmd/Ctrl+S checks run with Save temporarily disabled, so they no longer save the modified test fixture.

Verification (local Home Mac; the w5090 test host is not reachable from here and was skipped):

- **Frontend:** `tsc -p tsconfig.json && tsc -p tsconfig.test.json` passed. `node --test "src/**/*.test.ts"`: 2898 pass, 0 fail, 3 skip, 0 warnings. `node build.mjs`: 52 bundles, 0 warnings.
- **`go vet ./internal/wsdashboard/ ./internal/wsi18n/`:** passed.
- **`go test -race -count=1 -timeout 30m ./internal/wsdashboard/`:** everything passes except `TestSessionStampFoldsContactLapseFromMemory` and `TestCommandModalFileOpBudget`. This includes `TestCSSInfiniteAnimationBudget` and the classic node suites.
  - The two failures are unrelated to this diff, which has no Go changes. The first fails intermittently; the second is missing `generated/inventory.json` in this worktree.
  - Under `-race` the package needs more than the default 10m timeout.
- **`go test -race ./internal/wsi18n/`:** fails on keys outside this ticket (`js.tiers.playbook.wsflow-guide.description`, unused `js.notif.*` and `js.onboarding.workflow.whiteboard.*`, roles 31 vs 30). The range keys pass.
- **`TestCompanionRigStudio4PaneBrowser`:**
  - `PASS range trace N=3: 1024 x 1488 PNG 1353681 bytes`.
  - `PASS range trace N=9: 3072 x 1488 PNG 3146579 bytes` (under 8 MiB), with exactly one upload despite a second `9` pressed while the capture was pending, and the image placed before the mention.
  - `PASS range reset` (Escape, idle digit, Cmd/Ctrl+S, clip switch).
  - The suite still fails later at `companion-rig-studio-4pane.browser.cjs:416` (the `other.unknown` action acknowledgement). Earlier runs never reached this step, so it may or may not have failed before. The acknowledgement code (`host-actions.ts`, `dashboard-conv-actions.js`) is not touched by this ticket.
- **Review (lite):** the correctness review had one Important finding, the clip switch during capture prep, fixed in 4549210. The performance review was clean. Screenshots of both overlays (dark and light) and the 9-tile sheet were checked visually.


## Resolution (2026-12-10)

Timeline S range marker, Esc clear, and 1-9 sub-interval skeletal trace contact sheet staged into #studioChat landed on impl/develop/tug-oaf-traps (f061f14d19..ecaf756).
