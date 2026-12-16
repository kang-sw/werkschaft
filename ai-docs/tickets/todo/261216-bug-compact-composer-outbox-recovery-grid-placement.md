---
title: "컴팩트 채팅 입력창 전송 대기열·복구 바 행 그리드 배치 수정"
related: [261216-bug-compact-composer-send-button-span-and-layout]
---

# Repair compact composer outbox and recovery row grid placement

## Background

The compact composer can place delivery outbox and recovery rows through the
grid's implicit auto-placement instead of the intended row. This follow-up
isolates the deferred `.d-outbox` / `.d-outbox-recovery` placement fault while
preserving their existing visibility, controls, recovery actions, and delivery
behavior.

The verified source anchors are:

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-compact-composer.css:130-136`
  defines the compact composer grid as `grid-template-columns:
  minmax(0, 1fr) auto` with named areas `"row row" "foot ctx"`, assigns
  `.crow` to `row` and `.cfoot` to `foot`, and gives `.cimgs` / `.cchips` only
  `grid-column: 1 / -1` without an explicit grid row. This is the compact grid
  whose implicit placement must not be allowed to move delivery rows or the
  footer/context regions.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-input.css:129-138`
  defines `.d-outbox`, its `[hidden]` state, `.d-outbox-row`, and the
  `.d-outbox-recovery .d-outbox-row`, `.d-outbox-recovery .d-outbox-text`, and
  `.d-outbox-recovery button` selectors that govern the delivery and recovery
  row contents.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-delivery.js:645-651`
  creates `.d-outbox` and inserts it immediately before `.crow`; lines
  `688-700` create `.d-outbox.d-outbox-recovery`, insert it at the same point,
  and populate `.d-outbox-row` children. These are the DOM insertion paths the
  compact grid rules must accommodate explicitly.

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

## Constraints

The following manuals are the matching `AGENTS.md` Implementation Conventions
rows for the affected asset and tooling paths:

- `ai-docs/manuals/shipped-surface-boundary.md` (declared for
  `agents-plugin-tool/`)
- `ai-docs/manuals/release-compatibility.md` (declared for
  `agents-plugin-tool/internal/`)
- `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- `ai-docs/manuals/dashboard-style.md` (declared for
  `agents-plugin-tool/internal/wsdashboard/assets/`)
- `ai-docs/manuals/frontend-authoring.md` (declared for
  `agents-plugin-tool/frontend/`,
  `agents-plugin-tool/internal/wsdashboard/assets/`)
- `ai-docs/manuals/live-ui-workflow.md` (declared for
  `agents-plugin-tool/frontend/`,
  `agents-plugin-tool/internal/wsdashboard/assets/`)

Read the listed manuals before implementation. Keep the fix limited to
existing compact-composer layout and browser geometry behavior; preserve
delivery/recovery visibility, controls, and interactions. Use condition-based
waits and self-contained browser setup. For verification, inspect
`ws/config.get(key: "exec.lock_profiles")` and use a configured runtime
execution profile when available, or local `ws/exec.locked` when none is
configured; tracked guidance must remain host-neutral and contain no
machine-specific profile name.

## Phases

### Phase 1: Place outbox and recovery rows explicitly in the compact grid

Add explicit `grid-row` and `grid-column` placement for `.d-outbox` and
`.d-outbox-recovery` in the compact composer so their DOM insertion before
`.crow` cannot trigger unintended implicit rows or displace the footer/context
regions. Define the empty/hidden state so an empty delivery container does not
reserve visible geometry, while populated outbox and recovery rows occupy the
intended delivery slot and retain their existing row controls and wrapping.

Extend the focused browser geometry coverage with self-contained,
condition-based waits for both populated and empty states. Assert the delivery
and recovery rectangles occupy the intended compact slot, do not overlap or
push `.crow`, `.cfoot`, `.cimgs`, `.cchips`, or the context region, and that
empty/hidden states collapse without leaving an implicit grid row. Preserve
existing outbox cancellation, recovery actions, and non-compact behavior.
