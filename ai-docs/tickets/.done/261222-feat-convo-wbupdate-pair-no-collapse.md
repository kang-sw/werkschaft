---
title: "대화창 화이트보드 페어 패널 미리보기 접기·펴기 제거 및 헤더 이동 통일"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 6fcce1dd7cb8b25b
sage-review-completeness-reviewed: 6fcce1dd7cb8b25b
completed: 2026-12-22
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
`max-height: calc(4 * 1.45em + 12px)`), with paired padding overridden to `8px 12px` by
`dashboard-conv-turns.css#L416` (the shared max-height remains unchanged).
The paired reply band keeps its `wbupdate-reply-jump`; paired replies have
no `re:` chip, while standalone replies retain theirs
(`conversation_reply_pair_test.go#L47-L71`, `#L84-L106`).

## Decisions

- `(6501)` (policy, confirmed `a`): Remove the collapse/expand toggle and
  right-side chevron from conversation-pane reply-paired panel preview cards
  (`wbupdate-pair`), keeping the preview body permanently expanded with its
  existing 4-line clip. Clicking the paired header bar navigates directly to
  that panel on the Whiteboard (consistent with unpaired panel preview
  headers), while keeping the paired reply-band `wbupdate-reply-jump` link
  and standalone-reply `re:` chips unchanged. Paired replies continue to have
  no `re:` chip (`dashboard-wbupdate.tmpl:1-5`;
  `conversation_reply_pair_test.go:47-71,84-106`). Lead correction clarified
  the original Owner question only chose header navigation versus an inert
  header; the earlier chip wording was a transcription slip. Rejected:
  `(6501)=b` (making the paired header inert on click), and introducing a new
  paired `re:` chip (out of scope).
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

- `(6527)` (announced, confirmed `ok`): Confirmed `(6501)`/`(6507)`
  supersede the prior conversation collapse contract in `20f81650f8`
  (`261209-feat-wb-reply-panel-pairing`, Result lines 222-224): replace
  conversation-preview folding with direct panel navigation, preserving the
  existing four-line clip, paired `wbupdate-reply-jump`, and standalone
  `re:` chips. Citation: the prior Result and commit chose the header button
  and collapsible preview; confirmed `(6501)`/`(6507)` replace that behavior.
  Rejected: retaining conversation-preview folding under the prior contract.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Manuals that govern this change, per `AGENTS.md` Implementation Conventions:
  `ai-docs/manuals/frontend-authoring.md`,
  `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/testing.md`,
  `ai-docs/manuals/release-compatibility.md`, and
  `ai-docs/manuals/shipped-surface-boundary.md`.
- Zero changes to `internal/wswhiteboard`: the Whiteboard view does not reuse
  `wbupdate` markup, so the board side of the jump target is untouched.
- Preserve the 4-line `.wbupdate-panel-body` preview clip and the paired
  reply-band `wbupdate-reply-jump`; preserve `re:` chips on standalone replies
  (`conversation_reply_pair_test.go#L47-L71`, `#L84-L106`;
  `dashboard-wbupdate.tmpl:13`).
- Preserve the no-`<details>` invariant for `wbupdate-pair` cards: the
  header stays a static `<div>`, never a `<button>` or `<details>` element.
- Conversation-pane UI/markup only: no MCP, store, or wire-format change
  (see `(6506)`).

## Prior Decisions

- 261209-feat-wb-reply-panel-pairing (2026-12-09, Result (9fb36dec6)): "Further replies and pins to panels outside the card get a .wbupdate-rechip (data-wb-quiet)." — bearing: constrains chip preservation; its conversation collapse contract in 20f81650f8 (Result lines 222-224) is superseded by (6527), while the remaining pairing contract stays intact
- 261218-bug-whiteboard-edit-hold-nav-freeze-and-pressed-option-conflict (2026-12-18, commit): "Compatibility Tier T0" — bearing: supports
- 261127-refactor-split-oversized-multi-responsibility-files (2026-11-29, commit): "Verified SHA-256 byte-for-byte identical concatenation for both assembled dashboard.css and dashboard.js fragments" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names six dashboard asset/test files. |
| scope.surface | internal | Dashboard conversation markup and delegated navigation; no MCP/store/wire change under (6506). |
| scope.new_public_symbol | no | Remove pairToggleClick and reuse effectJumpClick; no new exported symbol. |
| scope.new_type_contract | no | No Go type/signature or persisted format change planned. |
| scope.test_surface | existing | conversation_reply_pair_test.go; testdata/whiteboard-reply-pair-browser.cjs; TestWhiteboardReplyPairBrowser. |
| complexity.reuse_points | confirmed | dashboard-conv-navigation.js#L237-L252 handles static header clicks via existing data-wb-element. |
| complexity.side_effect_risk | moderate | Delegated click behavior changes from preview folding to board navigation. |
| risk.correctness | moderate | Preserve nearest panel target, reply jump, and preview visibility while deleting toggle state. |
| risk.fit | moderate | Preserve paired reply jump links and standalone re: chips under corrected (6501); paired replies keep no chip. |
| risk.test | moderate | Existing browser script asserts button/Space folding and must replace it with panel-ID navigation assertions. |
| risk.security_or_contract | low | Planned UI-only removal reuses existing navigation guards and adds no API, store, or wire surface under (6506). |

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
  `loadTarget` spy to the paired panel ID (`p2`, non-quiet), not the
  entry ID `ids.v1` (`conversation_presentation.go#L259-L265`;
  `whiteboard-reply-pair-browser.cjs#L69`,
  `whiteboard_effects_browser_test.go#L437-L444`).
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

### Result (0d778f3225) - 2026-12-22

Removed the `wbupdate-pair` collapse/expand toggle and unified paired header
clicks to non-quiet board navigation per `(6501)`/`(6502)`/`(6506)`/`(6507)`/`(6527)`:

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-wbupdate.tmpl`:
  Rendered `.wbupdate-pair-bar` unconditionally as a static `<div>`; dropped the
  `if .PreviewHTML` `<button>` / `aria-expanded="true"` branch, `data-open`,
  and `.wbupdate-pair-chev`; updated the leading comment (lines 1-5).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-navigation.js`:
  Deleted `pairToggleClick` and its click listener; existing `effectJumpClick`
  now resolves the outer `.wbupdate-pair[data-wb-element]` panel ID without
  adding a new listener, `tabindex`, or `<a>`.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-turns.css`:
  Deleted `button.wbupdate-pair-bar`, `.wbupdate-pair-chev`, and
  `:not([data-open])` rules; retargeted cursor, hover, and reduced-motion rules
  to `.wbupdate-pair[data-wb-element] > .wbupdate-pair-bar`; kept the base bar
  rule and updated the comment (line 401).
- `agents-plugin-tool/internal/wsdashboard/conversation_reply_pair_test.go`:
  Updated `TestConversationReplyPairMergesInBothOrders`,
  `TestConversationReplyPairWithoutPreviewUsesStaticBar`, and
  `TestConversationReplyPairAssetsAndBudget` to require the static `<div>` bar
  and forbid `aria-expanded`, ` data-open`, `wbupdate-pair-chev`, `<button`
  inside the pair card, and `pairToggleClick`.
- `agents-plugin-tool/internal/wsdashboard/testdata/whiteboard-reply-pair-browser.cjs`:
  Switched to `div.wbupdate-pair-bar`, replaced fold/Space assertions with
  permanently visible 4-line-clipped preview and non-quiet `p2` header-click
  navigation checks, updated the summary log line, and added a 2-line
  `/api/config/snapshot` route stub matching `overlay-broker.browser.cjs:24`
  because `startIndexedDaemon` leaves `d.config` nil (`config_routes.go:221-223`
  returns HTTP 500 `configUnavailable`). Existing 4 `jstestwait-baseline.tsv`
  rows preserved unchanged.
- `agents-plugin-tool/internal/wsdashboard/whiteboard_effects_browser_test.go`:
  Updated the stale test doc comment (lines 364-366).

Verification:

- `go test ./internal/wsdashboard -run 'TestConversationReplyPair' -count=1` — PASS (2.434s)
- `go test ./internal/frontendcontract -count=1` — PASS (6.122s); `TestJSTestwaitRatchet` re-run after `.cjs` stub — PASS (1.693s)
- `go test ./internal/wstestutil -run '^TestTestwaitRatchet$' -count=1` — PASS (2.555s)
- `go test -tags browser -v -run '^TestWhiteboardReplyPairBrowser$' ./internal/wsdashboard -count=1` — PASS (3.57s; dark and light; screenshots visually checked)
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` — exit 0
- Full 4-lens read-only review (`8fc590c90df9..0d778f3225c0`, clamped `:large` -> `:medium` by worker tier cap, zero escalation signals):
  - `correctness` (`id:congressdupebothhamper`): clean (`/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/38e62ae6-01-findings.md`)
  - `fit` (`id:litigatorblinksaluminumrenewable`): clean (`/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/6b86c4d0-01-findings.md`)
  - `test` (`id:muskinessshoppingepisodeshrewdly`): clean (`/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/25c54847-01-findings.md`)
  - `performance` (`id:palaceagencystainingfreely`): clean (`/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/868d95fa-01-findings.md`)
