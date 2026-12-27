---
title: "컴팩트 채팅 입력창 전송 대기열·복구 바 행 그리드 배치 수정"
related: [261216-bug-compact-composer-send-button-span-and-layout]
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a2d7b8f7febb14b2
sage-review-completeness-reviewed: a2d7b8f7febb14b2
promoted: 2026-12-26
completed: 2026-12-26
---

# Repair compact composer outbox and recovery row grid placement

## Background

The compact composer places delivery outbox and recovery rows through the
grid's implicit auto-placement instead of the intended row. This follow-up
isolates the deferred `.d-outbox` / `.d-outbox-recovery` placement fault while
preserving their existing visibility, controls, recovery actions, and delivery
behavior.

The verified source anchors (current `develop`) are:

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-compact-composer.css#L122-L144`
  defines the compact iframe composer grid as `grid-template-columns:
  minmax(0, 1fr) auto` with `grid-template-areas: var(--cc-images,)
  var(--cc-chips,) "row row" "foot ctx"`. Lines `139-140` allocate the
  `images` / `chips` tracks only while `.cimgs` / `.cchips` are non-empty
  (`:has(> .cimgs:not(:empty))`), lines `141-144` assign `.cimgs`, `.cchips`,
  `.crow`, and `.cfoot` to named areas, and `:149` assigns
  `[data-region="ctx"]` to `ctx`. No rule in this file names `.d-outbox` or
  `.d-outbox-recovery` (search `d-outbox` under
  `agents-plugin-tool/internal/wsdashboard/assets/*.css` returns only
  `dashboard-composer-input.css`, `dashboard-compact-delivery.css` theme colors,
  and `dashboard-status.css` spinner size).
- Because every template cell is owned by a named item, an unplaced
  `.d-outbox` sibling is auto-placed into an implicit row after `foot ctx`,
  spanning only the first column. The comment at `:137-138` and commit
  `93e8483d45` ("Conditional preview tracks preserve the empty card gap and
  existing auto-placement for outbox and recovery") record that this
  auto-placement was deliberately left for this ticket.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-input.css#L129-L139`
  defines `.d-outbox` (flex column), `.d-outbox[hidden] { display: none; }`,
  `.d-outbox-row--routing-hidden`, `.d-outbox-row`, and the
  `.d-outbox-recovery .d-outbox-row` / `.d-outbox-text` / `button` selectors
  that govern the delivery and recovery row contents.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-delivery.js#L186-L201`
  (`outboxShowRows`) lazily creates `.d-outbox` and inserts it immediately
  before `.crow`; `outboxRowsRefresh` sets `hidden` whenever no child row is
  visible (all rows removed or `d-outbox-row--routing-hidden`).
  `#L264-L276` (`showRecoveredDeliveries`) lazily creates
  `.d-outbox.d-outbox-recovery` at the same insertion point and sets `hidden`
  when no paused delivery remains. Both containers persist once created, so
  the empty state is `[hidden]`, not removal.
- The existing compact geometry harness is `previews()` in
  `agents-plugin-tool/internal/wsdashboard/testdata/composer-attach.browser.cjs#L117-L141`
  (called at `:221` for compact cards), driven by `TestComposerAttachBrowser`
  (`agents-plugin-tool/internal/wsdashboard/composer_attach_browser_test.go#L18`).
  It injects `.cimgs` / `.cchips` content and asserts stacked slot tops,
  input top, and card height restoration on the empty state; it never
  populates `.d-outbox` or `.d-outbox-recovery`.

## Decisions / Context

- **(5293)=a — Owner confirmed:** This repair was deferred from Phase 1 of
  `261216-bug-compact-composer-send-button-span-and-layout`. That phase remains
  bounded to compact send-button geometry and image/chip preview repair; this
  ticket owns the deferred `.d-outbox` / `.d-outbox-recovery` compact grid
  placement and its populated/empty geometry acceptance.
- **Rejected (5293)b:** Adding outbox/recovery placement and populated/empty
  geometry acceptance to the parent repair would broaden its bounded Phase 1
  slice. No protocol, persistent-data, or cross-version schema change is
  authorized by this ticket.
- **(8600) [technical] — auto-confirmed:** Place the delivery containers with
  conditional named template areas that extend the existing
  `--cc-images` / `--cc-chips` pattern (an area track is allocated only while
  the matching container is present and not `[hidden]`), each spanning both
  columns.
  - Rejected: numeric `grid-row` / `grid-column` placement — the row index of
    the delivery slot varies with which optional preview tracks are allocated,
    so fixed line numbers would collide with `images` / `chips` / `row`.
- **(8601) [technical] — auto-confirmed:** Template order is `images`,
  `chips`, `recovery`, `outbox`, then `row` / `foot ctx`: delivery rows sit
  below previews and directly above the input row, matching the non-compact
  DOM insertion before `.crow`, with recovery (restored at page load, created
  first on the page-load restore path) above live outbox rows. The order is
  deterministic regardless of DOM order: when a send creates `.d-outbox`
  before a later pause creates `.d-outbox-recovery`, both are inserted before
  `.crow` (`dashboard-composer-delivery.js#L192`, `#L273`) so DOM order is
  outbox then recovery, and the template still places recovery above outbox.
  - Rejected: following per-session creation order — CSS template areas
    cannot depend on runtime insertion order without new JS, which this
    CSS-only repair does not add.
- **(8602) [technical] — auto-confirmed:** The new track gates use the
  `[hidden]` attribute form (no `:empty`, sibling `+`/`~`, or `:root`/`body`
  compound directly before `:has(`), so they add no violation to the static
  `:has()` gate in `agents-plugin-tool/internal/wsdashboard/frontend-idle.test.js#L240-L294`
  (`ai-docs/manuals/performance.md`). That gate already fails on `develop`
  with 8 pre-existing violations (2026-12-26 run), including
  `dashboard-compact-composer.css` `:has(> .cimgs:not(:empty))` and
  `:has(> .cchips:not(:empty))`; repairing those needs JS-maintained
  attributes and stays out of scope per (5293)=a.
  - Rejected: copying the existing `:not(:empty)` preview gate — it is a
    forbidden form under that gate, and the delivery containers already
    expose `hidden` as their empty state.

## Prior Decisions

- 93e8483d45 (2026-12-16, commit): "Conditional preview tracks preserve the empty card gap and existing auto-placement for outbox and recovery. The 24px badge rail requires 13px of clearance even under theme padding overrides." — bearing: supports
  - supersedes 93e8483d45 (outbox/recovery auto-placement): deferred to this ticket by (5293)=a.
- 261216-bug-compact-composer-send-button-span-and-layout (2026-12-16, Decisions): "(5293)=a — Owner confirmed: Defer .d-outbox / .d-outbox-recovery compact grid placement to 261216-bug-compact-composer-outbox-recovery-grid-placement; Phase 1 remains bounded to the (5030)=a" — bearing: supports
- a49802ea4f (2026-12-25, commit): "Clear lives in outboxUnrow (covers all unrow paths), at top of settle() before the current() check (detached outbox cannot orphan a card), and a sweep from outboxShowRows/showRecoveredDeliveries." — bearing: constrains
- 59c3ff61d1 (2026-12-25, commit): "Review R1 repair: reset()/dispose() dropped provisional cards without telling the composer, leaving the row hidden until settle (up to 305s)." — bearing: constrains
- 0fcecf1553 (2026-11-21, commit): "Commit the delivery attempt before POST and keep unknown attempts visible for an explicit resend or discard. Later queued sends and active composer edits keep their own state." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/dashboard-compact-composer.css and agents-plugin-tool/internal/wsdashboard/testdata/composer-attach.browser.cjs; regenerated package assets as produced by scripts/generate-package-assets.py |
| scope.surface | internal | compact-scoped CSS rules under :root[data-compact="1"] .composer only; no JS, Go, protocol, or store change |
| scope.new_public_symbol | no | none; new CSS custom properties stay private to dashboard-compact-composer.css |
| scope.new_type_contract | no | none |
| scope.test_surface | existing | previews() in testdata/composer-attach.browser.cjs#L117-L141 run by TestComposerAttachBrowser in composer_attach_browser_test.go#L18 |
| complexity.reuse_points | confirmed | conditional area pattern dashboard-compact-composer.css#L137-L142; previews() and checkFooter() harness composer-attach.browser.cjs#L88-L141 |
| complexity.side_effect_risk | moderate | the shared grid-template-areas rule drives crow, cfoot, ctx, cimgs, cchips placement for every compact theme; a wrong :has condition can add an empty track gap or displace the footer |
| risk.correctness | moderate | grid auto-placement and hidden-state track allocation interact with routing-hidden rows and lazily created persistent containers in dashboard-composer-delivery.js#L186-L201 and #L264-L276 |
| risk.fit | low | extends the existing --cc-images and --cc-chips conditional-area pattern in the same rule block |
| risk.test | moderate | fixture must inject outbox and recovery DOM itself; the real delivery and recovery code paths are not exercised by previews(); the static :has() gate in frontend-idle.test.js already fails on develop with 8 pre-existing violations, so its pass condition is no new violation |
| risk.security_or_contract | low | T0 CSS-only dashboard asset change; no MCP, hello, store, event, or manifest surface |

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)

Read the listed manuals before implementation. Keep the fix limited to
existing compact-composer layout and browser geometry behavior; preserve
delivery/recovery visibility, controls, and interactions, and leave
`dashboard-composer-delivery.js` and non-compact rules unchanged. Use
condition-based waits and self-contained browser setup; add no raw sleeps.
For verification, inspect `ws/config.get(key: "exec.lock_profiles")` and use
a configured runtime execution profile when available, or local
`ws/exec.locked` when none is configured; tracked guidance must remain
host-neutral and contain no machine-specific profile name.

Out of scope per (5293)=a and (8602): the pre-existing `frontend-idle.test.js`
`:has()` violations (including the `.cimgs` / `.cchips` `:not(:empty)` gates
in `dashboard-compact-composer.css`); report them as a follow-up rather than
rewriting those rules here.

## Phases

### Phase 1: Place outbox and recovery rows explicitly in the compact grid

Per (8600)/(8601)/(8602), give `.d-outbox:not(.d-outbox-recovery)` and
`.d-outbox-recovery` explicit full-width named areas in the compact composer
grid (`dashboard-compact-composer.css`), allocated only while the respective
container is present and not `[hidden]`. Use separate gates so a visible
recovery container never allocates an empty outbox track (e.g.
`:has(> .d-outbox:not(.d-outbox-recovery):not([hidden]))` and
`:has(> .d-outbox-recovery:not([hidden]))`), so their DOM insertion before `.crow`
can no longer trigger an implicit row after `foot ctx` or displace the
footer/context regions. A hidden or absent delivery container reserves no
track and no grid gap; populated outbox and recovery rows occupy their slot
directly above `.crow` and retain their existing row controls and wrapping.

Extend `previews()` in `testdata/composer-attach.browser.cjs` (compact cards)
with self-contained states that inject populated `.d-outbox` and
`.d-outbox.d-outbox-recovery` containers before `.crow` (alone, together, and
combined with image/chip previews), then hide them again by setting the real
`hidden` attribute (not inline `display`). Insert the outbox container before
the recovery container in DOM order so the assertion proves the CSS template
order rather than DOM order. Assert that the
delivery and recovery rectangles span the card content width, stack in the
(8601) order below previews and above `.crow` without overlapping `.crow`,
`.cfoot`, `.cimgs`, `.cchips`, or `[data-region="ctx"]`, that the footer stays
on the last row, and that hidden/empty states restore the input top and card
height with no implicit grid row. Existing outbox cancellation, recovery
actions, and non-compact behavior stay unchanged.

Verification from `agents-plugin-tool/`: `node frontend/build.mjs --install`,
`npm run --prefix frontend verify`, `python3 scripts/generate-package-assets.py`
then `python3 scripts/generate-package-assets.py --check`, the static `:has()`
gate `node --test --test-name-pattern='high-cost' frontend-idle.test.js` from
`internal/wsdashboard/` (pass condition: no violation beyond the 8 pre-existing
ones recorded in (8602); report the result as-is), and the targeted
geometry regression `go test -tags browser -run '^TestComposerAttachBrowser$'
./internal/wsdashboard`. Run no unfiltered dashboard/whiteboard browser sweep
and no `-race` (no concurrency change).

### Result (ace028a35d) - 2026-12-26

Added conditional `recovery` and `outbox` full-width grid tracks to the compact composer (`dashboard-compact-composer.css`), keyed on `:not([hidden])`, ordered images, chips, recovery, outbox, row. Extended `previews()` in `composer-attach.browser.cjs` with populated and hidden delivery states. `TestComposerAttachBrowser` passes. The frontend-idle `:has()` gate keeps its 8 pre-existing violations and adds none. Lite review over 6f52372caf..ace028a35d came back clean.
