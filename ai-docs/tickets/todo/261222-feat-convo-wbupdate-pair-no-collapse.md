---
title: "대화창 화이트보드 페어 패널 미리보기 접기·펴기 제거 및 헤더 이동 통일"
---

# Remove wbupdate-pair collapse toggle and unify paired header click to board jump

## Background

In the conversation pane, a reply-paired panel preview card (`wbupdate-pair`)
currently renders its header bar as a `<button>` only when a preview exists,
so the header toggles the preview body instead of navigating:

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-wbupdate.tmpl:7`
  renders `<button type="button" class="wbupdate-row wbupdate-panel
  wbupdate-pair-bar" aria-expanded="true">` when `.PreviewHTML` is set, and a
  static `<div class="wbupdate-row wbupdate-panel wbupdate-pair-bar">` when it
  is not. The preview-only branch also adds `data-open` to the outer
  `.wbupdate-pair` div and, via `wbupdatepairbar` at line 6, a right-side
  `.wbupdate-pair-chev` chevron.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-navigation.js:254-266`
  handles that button in `pairToggleClick`, flipping `aria-expanded` and the
  `data-open` attribute.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-turns.css:408-415`
  hides the preview body and rotates the chevron under
  `.wbupdate-pair:not([data-open])`.

Unpaired panel preview headers have no such toggle: their row is a static
`<div>` carrying `data-wb-element`, and a click jumps to the panel on the
Whiteboard through the existing `effectJumpClick` handler
(`dashboard-conv-navigation.js:237-252`). The paired header should behave the
same way. Verified at authoring time: `effectJumpClick` returns early for
`button` targets (line 244, `t.closest("a, summary, button, input, textarea,
select")`), but once the paired header is a static `<div>` that guard no
longer fires, and `t.closest("[data-wb-element]")` (line 248) resolves the
outer `.wbupdate-pair` div, which already carries
`data-wb-element="{{.Target}}"` when `and .Target .Pair.TopicTarget`
(`dashboard-wbupdate.tmpl:7`). No new jump listener is needed for the header
click to reach `effectJumpTo` with that id.

The preview body itself stays: it is clipped to four lines by the shared
`.wbupdate-panel-body` rule
(`agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.css:332`,
`max-height: calc(4 * 1.45em + 12px)`), and the reply band below the header
keeps its `wbupdate-reply-jump` / `re:` chip controls.

## Decisions

- `(6501)` (policy, confirmed `a`): Remove the collapse/expand toggle and
  right-side chevron from conversation-pane reply-paired panel preview cards
  (`wbupdate-pair`), keeping the preview body permanently expanded with its
  existing 4-line clip. Clicking the paired header bar navigates directly to
  that panel on the Whiteboard (consistent with unpaired panel preview
  headers), while keeping the reply-band jump link (`wbupdate-reply-jump` /
  `re:` chip). Rejected: `(6501)=b` (making the paired header inert on click).
- `(6502)` (policy, confirmed `a`): Target `v0.56.1` (land on `develop` after
  the `v0.56.0` cut; does not block `v0.56.0`).
- `(6506)` (announced, confirmed `ok`): T0 compatibility (conversation-pane
  UI/markup only; no MCP, store, or wire-format change) and standalone `todo/`
  ticket placement under `261222-feat-convo-wbupdate-pair-no-collapse`
  (v0.56.1 scope). Citation: `AGENTS.md` Compatibility Tiers (T0 transparent)
  & `ai-docs/manuals/release-compatibility.md`; standalone ticket required by
  `AGENTS.md` Surgical-only Delegation Gate (`>2` files, observable behavior
  change + contract test updates).
- `(6507)` (technical, confirmed `ok`): Render `wbupdate-pair-bar` as a
  static non-button `<div>` without `aria-expanded`, `data-open`, or
  `.wbupdate-pair-chev`; delete `pairToggleClick` and the `:not([data-open])`
  hide/chevron CSS rules; wire/allow existing `effectJumpClick` to jump to
  the panel on paired header click; update Go and Playwright reply-pair
  contract tests. Matching the existing unpaired/no-preview static `<div>`
  structure and reusing `effectJumpClick` eliminates dead toggle state and
  keeps paired and unpaired card headers behaviorally identical. Rejected:
  keeping a disabled button, and adding a separate JS jump listener.

## Constraints

- Manuals that govern this change, per `AGENTS.md` Implementation Conventions:
  `ai-docs/manuals/frontend-authoring.md`,
  `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/testing.md`,
  `ai-docs/manuals/release-compatibility.md`, and
  `ai-docs/manuals/shipped-surface-boundary.md`.
- Zero changes to `internal/wswhiteboard`: the Whiteboard view does not reuse
  `wbupdate` markup, so the board side of the jump target is untouched.
- Preserve the 4-line `.wbupdate-panel-body` preview clip and the reply-band
  jump controls (`wbupdate-reply-jump` and the `re:` chip in
  `wbupdatereply`, `dashboard-wbupdate.tmpl:13`).
- Preserve the no-`<details>` invariant for `wbupdate-pair` cards: the
  header stays a static `<div>`, never a `<button>` or `<details>` element.
- Conversation-pane UI/markup only: no MCP, store, or wire-format change
  (see `(6506)`).

## Phases

### Phase 1: Remove wbupdate-pair collapse toggle, unify header click to board jump, and update tests

Implement the behavior settled in `(6501)` using the mechanism settled in
`(6507)`. Touch only these files:

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-wbupdate.tmpl`
  — Render the paired header unconditionally as
  `<div class="wbupdate-row wbupdate-panel wbupdate-pair-bar">`, dropping the
  `if .PreviewHTML` `<button>` / `aria-expanded="true"` branch, the
  `data-open` attribute on `.wbupdate-pair`, and the
  `.wbupdate-pair-chev` span from `wbupdatepairbar` (line 6). Keep the outer
  `.wbupdate-pair` `data-wb-element` attribute, the reply band, and the
  `.wbupdate-pair-body` preview block unchanged in order.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-navigation.js`
  — Delete `pairToggleClick` (lines 254-266) and its
  `doc.addEventListener("click", pairToggleClick)` registration. Do not add a
  separate header-jump listener: with the header as a static `<div>`,
  `effectJumpClick` (lines 237-252) already resolves
  `t.closest("[data-wb-element]")` to the outer `.wbupdate-pair` div and
  jumps to `{{.Target}}`; its `button` early-return (line 244) no longer
  intercepts the header click.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-turns.css`
  — Delete `.wbupdate-pair-chev` rules (lines 408-409), the
  `.wbupdate-pair:not([data-open]) .wbupdate-pair-chev` rotation (line 410),
  the `.wbupdate-pair-bar:hover .wbupdate-pair-chev` rule (line 411), the
  `.wbupdate-pair:not([data-open]) > .wbupdate-pair-body` hide rule
  (line 415), and the button-only bar selectors (lines 404-406, 419),
  retargeting any needed hover affordance to the static bar. Preserve the
  base `.wbupdate-pair > .wbupdate-pair-bar` rule (line 403).
- `agents-plugin-tool/internal/wsdashboard/conversation_reply_pair_test.go`
  — Update `TestConversationReplyPairMergesInBothOrders` (line 32) to expect
  the static `<div>` header with no `aria-expanded`, no ` data-open`, and no
  `wbupdate-pair-chev`, while still requiring `data-wb-element="p1"`, the
  `wbupdate-reply-jump` link, and bar → band → body order; update
  `TestConversationReplyPairAssetsAndBudget` (line 190) to drop the
  `:not([data-open])` CSS and `button.wbupdate-pair-bar` JS expectations and
  assert `pairToggleClick` / `wbupdate-pair-chev` are gone.
- `agents-plugin-tool/internal/wsdashboard/testdata/whiteboard-reply-pair-browser.cjs`
  — Change the bar selector (line 61) from `button.wbupdate-pair-bar` to the
  static-div form, remove the collapse/expand and Space-toggle assertions
  (lines 98-119), and replace them with: preview body always visible and
  still clipped to four lines, and a header click navigating via the
  `loadTarget` spy to the paired panel entry (`ids.v1`, non-quiet).
- `agents-plugin-tool/internal/wsdashboard/whiteboard_effects_browser_test.go`
  — No fixture change expected; the browser test entry point is
  `TestWhiteboardReplyPairBrowser` (line 367), which runs the `.cjs` script
  above.

Obsolete code to retire: `pairToggleClick`, `.wbupdate-pair-chev`, and the
`:not([data-open])` hide/chevron CSS rules.

Verification:

- From `agents-plugin-tool/`: `go test ./internal/wsdashboard -run
  'TestConversationReplyPair' -count=1` passes, including the updated
  merge/asset contract tests.
- From `agents-plugin-tool/`: `go test ./internal/frontendcontract -count=1`
  passes.
- From `agents-plugin-tool/`: `go test -tags browser -run
  '^TestWhiteboardReplyPairBrowser$' ./internal/wsdashboard -count=1`
  passes, confirming in Chromium that the paired preview stays expanded,
  the header click jumps to the paired panel, and the reply-band jump
  controls still work. Do not run the unfiltered browser suite for this
  phase.
- Rendered pair HTML contains no `<button ... wbupdate-pair-bar>`, no
  `aria-expanded`, no `data-open`, and no `wbupdate-pair-chev`, and the
  preview body remains present and clipped.
