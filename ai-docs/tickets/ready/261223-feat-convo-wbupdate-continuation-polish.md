---
title: 대화창 화이트보드 카드 생략 안내 문구 제거 및 이어붙임 여백·그림자 정리
related:
  261222-feat-convo-wbupdate-adjacent-same-topic-continuation: landed adjacent same-topic continuation contract this polish refines (landed @ 801c3e1b8a5b, .done/)
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: e566d6d852ad314f
sage-review-design-reviewed: e566d6d852ad314f
---

# Conversation Whiteboard Card Omission-Notice Removal and Continuation Seam Polish

## Background

Adjacent same-topic whiteboard cards in the conversation feed were stitched
into visual continuations by
`261222-feat-convo-wbupdate-adjacent-same-topic-continuation` (landed @
`801c3e1b8a5b`, `.done/`). Two polish issues remain on the resulting cards:

- Every whiteboard card whose effects were truncated still renders an
  omission notice (`entry.whiteboard.truncated` — "이 저장된 기록에서 일부 변경 사항이나 값이 생략되었습니다." /
  "Some changes or values were omitted from this saved projection.";
  `agents-plugin-tool/internal/wsi18n/tables/{ko,en}.json#L228`), including cards
  that are not part of a continuation seam. The notice adds noise to a card
  whose recap already conveys what changed.
- Continuation seams still carry the full non-seam row padding and paint a
  horizontal drop-shadow line across the joined boundary, so a stitched run
  reads as stacked cards rather than one continuous block.

This ticket removes the omission notice everywhere on conversation
whiteboard cards and tightens continuation seams (row padding and outer
shadow clipping) so joined cards keep the normal 5px row rhythm. The
unavailable-effects fallback (`entry.whiteboard.unavailable`) is a distinct,
error-signalling path and is not part of this polish.

Facts below are source-verified against `origin/develop @ 6789f0e30dc2`.

## Decisions

All decisions in this section are owner-confirmed: `(6687)=a` on
2026-12-23 12:33 KST and `(6689)=ok` on 2026-12-23 12:55 KST. The implementation choices and release-order clarification (6770) are confirmed; there is no open decision queue.

### (6687)=a [policy] — Remove the omission notice everywhere on conversation whiteboard cards

Confirmed by the Owner on 2026-12-23 12:33 KST. Remove the omission notice
(`entry.whiteboard.truncated`) everywhere on conversation whiteboard cards —
not only on continuation seams — while keeping `entry.whiteboard.unavailable`
and `.wbeffect-note` error fallback rendering completely intact. The
unavailable fallback signals a card that could not be rendered at all; the
truncation notice does not, and its removal must not weaken that signal.

Rejected alternatives:

- `(6687)` option b — hiding `entry.whiteboard.truncated` only on
  continuation seams: rejected because the notice is noise on every
  whiteboard card, not just at seams; seam-only hiding leaves the same
  wording on standalone cards.
- Hiding `.wbeffect-note` via CSS: rejected because `.wbeffect-note` is
  shared with the `entry.whiteboard.unavailable` fallback; suppressing the
  class would hide the error fallback as well.

### (6689)=ok [announced] — Standalone placement, T0 transparent, verified technical defaults

Confirmed by the Owner on 2026-12-23 12:55 KST.

- **Ticket placement:** standalone `feat` ticket
  (`261223-feat-convo-wbupdate-continuation-polish`), 1 bounded phase,
  queued on `develop` (`v0.56.2`) strictly behind P0 `v0.56.1` emergency
  hotfix.
- **Compatibility Tier: T0 transparent** — display-only
  template/CSS/unused-i18n cleanup. `RingEntry.Truncated` JSON field in
  `agents-plugin-tool/internal/wslive/ring.go#L82-L84` and producer
  `agents-plugin-tool/internal/wslive/whiteboard_effects.go#L57-L86` remain untouched for ring
  backward compatibility; zero stored-shape or API change.
- **Technical defaults** (all source-verified against
  `origin/develop @ 6789f0e30dc2`):

  1. Remove
     `{{if .Truncated}}<p class="wbeffect-note">{{t "entry.whiteboard.truncated"}}</p>{{end}}`
     at `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:549`
     AND delete the unused `entry.whiteboard.truncated` key from all 11
     locale tables
     (`agents-plugin-tool/internal/wsi18n/tables/{de,en,es,fr,it,ja,ko,pt-BR,ru,zh-Hans,zh-Hant}.json:228`)
     so `TestEveryEnglishKeyIsUsed`,
     `TestOtherTablesHoldOnlyEnglishKeysAndNames`, and
     `TestOtherTablesHoldEveryEnglishKey` pass cleanly without allowlist
     hacks; keep `entry.whiteboard.unavailable` (line 229 in all 11 tables,
     first branch of `dashboard.tmpl:549`) and
     `.wbeffect-note`/`.wbeffect-fallback` (`dashboard-layout.css:56-57`)
     completely intact.
  2. Continuation seam padding
     (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.css:561-566`,
     beating `:root[data-compact="1"] .wbupdate-rows` at
     `dashboard-compact.css:346-348` via selector specificity): predecessor
     `.wbupdate[data-wb-cont-next="1"] > .wbupdate-topic:last-of-type > .wbupdate-rows`
     gets `padding-bottom: 0`, and successor
     `.wbupdate[data-wb-cont="1"] > .wbupdate-topic:first-of-type > .wbupdate-rows`
     gets `padding-top: 5px` (matching flex `gap: 5px` at
     `dashboard-conversation.css:312` in BOTH normal and compact modes,
     turning seam spacing from 19px normal / 14px compact into seamless 5px
     row rhythm).
  3. Seam-only outer shadow clipping: preserve outer card shadows along
     top/left/right/bottom exterior edges while eliminating the horizontal
     drop-shadow line painted across joined seams via
     `clip-path: inset(...)` on seam-facing `.wbupdate-topic` elements
     (`inset(-12px -12px 0 -12px)` for bottom-seam `:last-of-type`,
     `inset(0 -12px -12px -12px)` for top-seam `:first-of-type`, and
     `inset(0 -12px 0 -12px)` for a single-topic middle card matching both
     `[data-wb-cont="1"][data-wb-cont-next="1"] > .wbupdate-topic:first-of-type:last-of-type`);
     verify shadow clipping across light/dark themes and normal/compact
     modes in the browser test (if browser verification reveals any
     Chromium/Electron quirk with `clip-path` + `box-shadow`, fall back to
     directional shadow tokens preserving outer shadow and document why).
  4. Tests & verification: update
     `TestWhiteboardEffectsPanelRecapOnlyAndStable`
     (`agents-plugin-tool/internal/wsdashboard/whiteboard_effects_test.go:28-40`)
     to assert `Truncated=true` does NOT render the omission notice while
     preserving recap rendering; keep `entry.whiteboard.unavailable` tests
     (`whiteboard_effects_test.go:64-83`,
     `testdata/whiteboard-effects-browser.cjs:180`) passing and add coverage
     confirming unavailable cards break continuation cleanly; extend
     `agents-plugin-tool/internal/wsdashboard/testdata/conversation-continuation.browser.cjs`
     (fixture runs light/dark x normal/compact) to assert computed seam
     `.wbupdate-rows` padding (`0px` bottom / `5px` top), seam
     `clip-path`/shadow handling on 2-card and 3-card (middle single-topic)
     runs, and absence of `.wbeffect-note` for truncated continuation runs.
     That synthetic-fixture assertion is supplemental only: real rendered
     notice-removal proof belongs to the Go template test per (6771).
     Follow fast-verification-first FE policy
     (`go test ./internal/wsi18n ./internal/wsdashboard`, targeted
     `-tags browser -run TestConversationWhiteboardContinuationBrowser` via `exec.locked` with the configured remote build profile).

### (6770) [policy] — Release and execution queue priority only

Confirmed by the lead on 2026-12-23 under Owner decisions (6686)=a and
(6689)=ok: P0 `261223-bug-v056-cutover-deadend-trap-elimination` takes
release and execution queue priority; it is not an implementation landing
prerequisite. The minimal v0.56.1 emergency release branches from v0.56.0
(`6f8590f735d2`), not develop; this UI polish targets v0.56.2 on develop.

Rejected: a hard blocked-by edge to the P0 hotfix. Landing on develop cannot
affect its separate v0.56.1 release branch; conversation CSS/template polish
has no code/API/file dependency on cutover/holder internals; and the hotfix
is on a parallel promotion branch rather than origin/develop. A hard edge
would create an artificial prerequisite, contrary to the queue-priority-only
convention used by sibling v0.56.2 tickets
`261223-bug-agy-lead-prerouter-ceiling-and-diagnostics`,
`261223-feat-window-camera-instant-attach`, and
`261223-feat-hud-card-last-wakeup-timestamp`.

### (6771) [technical] — Prove template notice removal with rendered Go output

Auto-confirmed from the design reviewer autonomous synthetic-fixture issue:
use `TestWhiteboardEffectsPanelRecapOnlyAndStable` to prove that real template
output with `Truncated=true` omits the notice while retaining recap content.
The hand-written HTML in `conversation-continuation.browser.cjs:13,58` cannot
prove a change to `dashboard.tmpl`; retain browser checks for seam geometry,
clipping, and the truncated-run fixture contract.

Rejected: treating absence of `.wbeffect-note` in synthetic browser cards as
evidence that the template no longer emits the notice.

## Constraints

- Release target: v0.56.2 on develop. P0 v0.56.1 hotfix
  `261223-bug-v056-cutover-deadend-trap-elimination` has release and execution
  queue priority only, not a blocked-by implementation landing gate (6770).
  Its emergency release branches from v0.56.0 (`6f8590f735d2`).

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)

Matching `AGENTS.md` `### Implementation Conventions` manuals for this
ticket's paths:

- `ai-docs/manuals/shipped-surface-boundary.md` — dashboard templates/CSS
  ship to downstream projects; emitted strings and markup are shipped
  surface.
- `ai-docs/manuals/release-compatibility.md` — T0 display-only change; no
  cross-version surface moves (see Decisions `(6689)=ok`).
- `ai-docs/manuals/performance.md` — append-only ring storage; no
  buffering/coalescing or write-time changes; CSS-only seam work.
- `ai-docs/manuals/testing.md` — unified wait criteria for any
  new/modified tests (Go positive waits via `wstestutil.Wait*`; browser
  tests via condition-based waits and inherited harness defaults).
- `ai-docs/manuals/dashboard-style.md` — tonal surface tokens; no ad-hoc
  colors/radius for the seam shadow work.
- `ai-docs/manuals/frontend-authoring.md` — bounded residency and
  read/write phase discipline for dashboard assets.
- `ai-docs/manuals/live-ui-workflow.md` — FE-first live-source workflow
  for dashboard UI changes.

Related prior ticket:
`261222-feat-convo-wbupdate-adjacent-same-topic-continuation` (landed @
`801c3e1b8a5b`, `.done/`) — its continuation flags
(`data-wb-cont` / `data-wb-cont-next`), 1-entry=1-DOM-node invariant, and
same-update-only `wbupdate-pair` contract are preserved intact; this ticket
only removes the omission notice and polishes seam padding/shadows.

Hard invariants:

- `entry.whiteboard.unavailable` rendering and `.wbeffect-note` /
  `.wbeffect-fallback` error fallback stay completely intact.
- `RingEntry.Truncated` (`agents-plugin-tool/internal/wslive/ring.go#L82-L84`) and its producer
  (`agents-plugin-tool/internal/wslive/whiteboard_effects.go#L57-L86`) stay untouched.
- No ring-format, stored-shape, wire/MCP-schema, or whiteboard-transaction
  changes; no new pairing or coalescing behavior.

## Prior Art

- Prior continuation ticket
  `261222-feat-convo-wbupdate-adjacent-same-topic-continuation`: Go
  presentation flags `data-wb-cont` / `data-wb-cont-next` rendered in
  `dashboard.tmpl` and stitched by `dashboard-conversation.css` /
  `dashboard-compact.css`; its browser fixture
  `testdata/conversation-continuation.browser.cjs` (light/dark x
  normal/compact) is the seam-verification harness this ticket extends.
- `TestWhiteboardEffectsPanelRecapOnlyAndStable`
  (`whiteboard_effects_test.go:28-40`) and the unavailable-fallback tests
  (`whiteboard_effects_test.go:64-83`,
  `testdata/whiteboard-effects-browser.cjs:180`) pin the recap and
  unavailable rendering that must survive the notice removal.

## Prior Decisions

- 261222-feat-convo-wbupdate-adjacent-same-topic-continuation (2026-12-22, commit): "T0 presentation-only under owner decisions 6578/6579/6583/6584/6591/6604/6605/6606: immutable ring records and same-update reply pairing stay intact; clocks remain original hidden metadata." — bearing: constrains
- 0ecfe7771a5f (2026-12-23, commit): "Updated the stale exact HTML assertion to include the intentional data-wb-init=1 barrier already emitted by dashboard.tmpl and covered by continuation tests." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1: dashboard.tmpl, dashboard-conversation.css, 11 locale tables and existing tests |
| scope.surface | internal | Dashboard presentation and locale cleanup; no MCP or ring contract change |
| scope.new_public_symbol | no | Phase 1 introduces no exported symbol |
| scope.new_type_contract | no | Existing data-wb-cont and data-wb-cont-next retained; RingEntry.Truncated preserved |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/whiteboard_effects_test.go; testdata/conversation-continuation.browser.cjs |
| complexity.reuse_points | confirmed | dashboard-conversation.css#L561-L566 seam flags and existing browser theme/layout fixture |
| complexity.side_effect_risk | moderate | Seam geometry and clipping affect continuation layout and anchor stability |
| risk.correctness | moderate | Must preserve unavailable fallback while deleting shared diagnostics notice branch |
| risk.fit | moderate | Existing selectors fit the seam changes; browser must validate clip-path with shadow tokens |
| risk.test | moderate | Computed padding and clipping need light/dark and compact/normal browser checks |
| risk.security_or_contract | low | Phase 1 preserves escaped unavailable fallback and ring/wire shapes; presentation-only edits |

## Phases

### Phase 1: Remove omission notice and polish continuation seams

Remove the `entry.whiteboard.truncated` notice from conversation whiteboard
cards per confirmed decision `(6687)=a`, delete the now-unused i18n key
from all 11 locale tables, and polish continuation seams — predecessor /
successor `.wbupdate-rows` padding and seam-only outer shadow clipping per
the technical defaults in Decisions `(6689)=ok`. Preserve
`entry.whiteboard.unavailable` fallback rendering and the prior
continuation contract intact.

Verification boundary: `go test ./internal/wsi18n ./internal/wsdashboard`
plus targeted `-tags browser -run TestConversationWhiteboardContinuationBrowser` via `exec.locked` with the configured remote build profile
(from `agents-plugin-tool/`), covering truncated-recap rendering, unavailable
fallback, seam padding, and seam shadow clipping in light/dark x
normal/compact modes. The Go rendered-output test proves notice removal;
the hand-written browser cards prove seam geometry/clipping, not template
notice removal (6771).

Deferred scope: no ring/producer changes, no change to the
same-update-only `wbupdate-pair` contract, no CSS suppression of
`.wbeffect-note`, and no new pairing or coalescing behavior.
