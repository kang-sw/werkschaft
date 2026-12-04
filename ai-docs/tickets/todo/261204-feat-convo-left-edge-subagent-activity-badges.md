---
title: "대화창 좌단 엣지 서브에이전트 스폰·메시지 활동 배지 표시"
related:
  261204-feat-unified-card-dashboard-and-gallery-scroll-conversation: interaction with draggable card layout for conversation
---

# Conversation Left-Edge Subagent Spawn and Message Activity Badges

## Background

When a lead agent spawns subagents (`agent.spawn`, `agent.spawn_playbook`, `agent.spawn_batch`) or exchanges mailbox messages (`mailbox.send` / incoming wakeup/receipts), those events currently appear inline inside the conversation stream (`#convo`), consuming vertical scroll height and making it harder to scan agent activity at a glance without scrolling.

The owner proposed placing compact **rounded-square agent badges** (consistent with the existing top `#agisland` agent badges) paired with small action icons **half-straddling the left edge** of the conversation panel (`#convo`) — without increasing the vertical scroll height of the conversation stream — to represent:
1. New subagent spawned
2. Message sent to an agent
3. Message received from an agent

Because a turn can fan out to many workers or exchange bursty mail, the design must also handle high-density cases (e.g., horizontal overlapping card stacks, message stacks, superscript count badges, and collapsed vs expanded states) and edge clipping next to `#rail` / adjacent panes.

## Grounded Codebase Surface

*(Starting points to verify and expand at `ready/` fact-population.)*

- `agents-plugin-tool/internal/wsdashboard/assets/`: conversation rendering (`#convo`), top agent badge strip (`#agisland`), `dashboard-layout.css` (grid columns, `#rail` adjacency, and `#convo` `overflow-y: auto` behavior affecting horizontal edge overhang).
- Agent spawn & mailbox delivery event models powering `#convo` tool-call rows, `#agisland`, and child wakeup/mail receipts.
- Related: `261204-feat-unified-card-dashboard-and-gallery-scroll-conversation` (if `#convo` becomes a draggable/splittable card).

## Constraints

- **Visual design first:** Propose `/lead-mockup` before `ready/` promotion so half-straddling left-edge badge geometry, action icons, overlapping card stacks, and superscript count badges are visually verified before implementation.
- **Zero vertical scroll height inflation:** Edge badges must never add vertical lines, margins, or extra row height to `#convo` message/turn layout.
- **Visual consistency:** Agent rounded-square identity badges must match the existing top `#agisland` badge language and follow `ai-docs/manuals/dashboard-style.md` (borderless tonal surfaces, elevation, spacing).
- **Compatibility:** Client-only dashboard rendering changes remain **T0** per `ai-docs/manuals/release-compatibility.md`.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `ai-docs/assets/mockups/`)

## Phases

*(Tentative — pending `/lead-mockup` and settlement of `## Open Decision Queue` items `(2101)`–`(2105)` before `ready/` promotion.)*

### Phase 1: Left-Edge Agent Activity Badges, Action Icons, and Stack Collapse

**Goal:** Render half-straddling rounded-square agent badges and spawn/send/receive action icons along the left edge of `#convo` with zero vertical scroll growth and clean burst-stack collapsing.

**Tentative Scope:**
1. Implement the settled gutter/overlay rendering mechanism (`(2101)`) so badges half-straddle `#convo`'s left edge cleanly without clipping under `overflow-y: auto` or colliding with `#rail`.
2. Map spawn (`agent.spawn` / `agent.spawn_playbook` / `agent.spawn_batch`), outbound mail (`mailbox.send`), and inbound wakeup/receipt events onto left-edge badges anchored to their turn/row, applying the settled coexistence rule (`(2104)`).
3. Implement collapsed horizontal card/message stacks with superscript count badges (`(2102)`), interactive hover/click behavior (`(2103)`), and narrow/card-layout fallbacks (`(2105)`).

**Verification:**
- Node/Playwright visual and DOM tests verifying: (a) zero change to `#convo` `scrollHeight` / turn spacing when badges are present, (b) unclipped rendering of half-straddling badges during vertical scrolling, (c) burst collapse/stack superscript badges for `spawn_batch` and heavy mail turns, and (d) click/hover popover or navigation per `(2103)` and narrow-viewport fallback per `(2105)`.

## Open Decision Queue

Last ID: (2105)

- (2101) [open] [policy] Edge overflow and clipping mechanism for half-straddling badges on `#convo`'s left edge.
  - a) **(Recommended)** Reserve a narrow transparent left gutter padding/inset inside the `#convo` panel wrapper (`position: relative` non-scrolling outer shell with a scroll-synced/sticky overlay rail, or inner left padding inside `#convo` so badges sit visually on the panel border without triggering CSS `overflow-y: auto` -> `overflow-x: auto` clipping) and clear `#rail`.
  - b) Floating portal overlay layered above `#convo` positioned via scroll/resize observers (avoids altering `#convo` internal padding, requires scroll-sync frame updates).
  - c) Inset badges fully inside `#convo` left margin rather than half-straddling the panel border.
- (2102) [open] [policy] Fan-out and burst density collapsing when a turn spawns many agents or exchanges heavy mail.
  - a) **(Recommended)** Show up to 2–3 distinct badges before collapsing into a **horizontal overlapping card/message stack** with a small **superscript numeric badge** (`+N` or total count) and compact per-action indicator (spawn / send / recv).
  - b) Group strictly into one collapsed cluster per turn (single stacked badge with total count superscript).
  - c) Group by action type (up to 3 tracks: spawn stack, send stack, recv stack) rather than by agent.
- (2103) [open] [policy] Hover and click interaction on an individual badge or collapsed stack.
  - a) **(Recommended)** Hover shows a compact tooltip/popover preview (agent name, role, action type, message/prompt snippet); clicking a single-agent badge jumps to/opens that agent's child view or `#agisland` selection, while clicking a collapsed stack expands the horizontal stack or opens a mini-list popover.
  - b) Click always opens an inline summary popover first (with links to jump to the agent or scroll to the inline row).
  - c) Hover-only summary + click scrolls the conversation to the corresponding inline tool/mail row.
- (2104) [open] [policy] Coexistence with existing inline tool-call and mail receipt rows inside `#convo`.
  - a) **(Recommended)** Keep existing inline tool-call and mail receipt rows unchanged in the conversation stream as the detailed audit trail, using left-edge badges as a zero-height visual index/summary.
  - b) Auto-compact/collapse inline spawn and mail rows when left-edge badges are rendered (with expand-on-click).
  - c) Hide redundant inline mail receipt chrome and move it exclusively to the left-edge badge popover.
- (2105) [open] [policy] Behavior on narrow/mobile viewports and when `#convo` becomes a draggable card (`261204-feat-unified-card-dashboard-and-gallery-scroll-conversation`).
  - a) **(Recommended)** On narrow viewports (`< 768px` or tight gutter), tuck badges slightly inward (flush-left inside `#convo` border) so nothing clips off-screen; when `#convo` is a draggable card, attach the badge track to the conversation card container itself so it moves/clips cleanly with card splits.
  - b) Hide left-edge badges entirely below a minimum viewport/card width breakpoint.
  - c) Render badges as a compact horizontal pill strip at the turn header when horizontal edge space is constrained.
