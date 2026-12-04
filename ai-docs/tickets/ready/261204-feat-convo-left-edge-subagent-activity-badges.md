---
title: "대화창 좌단 엣지 서브에이전트 스폰·메시지 활동 배지 표시"
related:
  261204-feat-unified-card-dashboard-and-gallery-scroll-conversation: interaction with draggable card layout for conversation
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 73f4279af1d6e6c6
sage-review-completeness-reviewed: 73f4279af1d6e6c6
---

# Conversation Left-Edge Subagent Spawn and Message Activity Badges

## Background

When a lead agent spawns subagents (`agent.spawn`, `agent.spawn_playbook`, `agent.spawn_batch`) or exchanges mailbox messages (`mailbox.send` / incoming wakeup/receipts), those events currently appear inline inside the conversation stream (`#convo`), consuming vertical scroll height and making it harder to scan agent activity at a glance without scrolling.

The owner proposed placing compact **rounded-square agent badges** (consistent with the existing top `#agisland` agent badges) paired with small action icons **half-straddling the left edge** of the conversation panel (`#convo`) — without increasing the vertical scroll height of the conversation stream — to represent:
1. New subagent spawned
2. Message sent to an agent
3. Message received from an agent

Because a turn can fan out to many workers or exchange bursty mail, the design must also handle high-density cases (e.g., horizontal overlapping card stacks, message stacks, superscript count badges, and collapsed vs expanded states) and edge clipping next to `#rail` / adjacent panes.

## Decisions

- **(2101) & (2341) Scroll-synced inner left gutter inside `#convo` with pure CSS layout, `position: sticky`, and DOM invariants (confirmed `a` + owner feedback + Lead technical settlement):**
  - Reserve a constant transparent left gutter inside `#convo` (matching the mockup's `44px` wide / `38px` narrow gutter with a vertical hairline guide) and anchor badges inside `#convo`'s scroll container using pure CSS layout + `position: sticky` (zero JS `scroll`-listener coordinate updates, compositor-synced 0-frame lag).
  - **Direct-child `.centries` and non-nested-`<button>` DOM invariants:** Preserve direct-child `.centries` relationships required by `mergeEntries` (`dashboard-conversation.js#L12,L346`), `wbFoldSync`/`wbClusterSync`/`wbMergeSync` (`dashboard-whiteboard-only.js#L129,L278-L282,L393`), and `auRenderedEntries` (`dashboard-audit-rows.js#L35`). Do NOT wrap `[data-entry]` or `.wb-turn-cluster` in a 2-column row wrapper, and do NOT nest a `<button>` inside `<button class="wb-turn-cluster">`.
  - **Gutter bounds, portal popover, and `.d-jump-wrap` clearance:** Constrain badges inside the `#convo` left gutter bounds (no negative-x protrusion that `#convo { overflow: auto }` would clip), render hover/click summary popovers in a `position: fixed` `<body>` portal (avoiding `#convo` overflow clipping), and apply explicit top/left clearance so top-row badges never collide with `.d-jump-wrap` / `.d-jump-btn` (`position: sticky; top: 8px; left: 8px`, `dashboard-conversation.css#L2-L3`).
  - **Baseline clarification for `scrollHeight <= 0px`:** Measure `scrollHeight` delta (`Option B <= 0px` vs Current) at the **same guttered `#convo` width in `whiteboard-only` mode** (confirming badges add zero extra vertical height or spacer rows); adding the left gutter in Normal mode narrows text bubbles slightly and is not claimed to have `<= 0px` prose-wrap delta against an un-guttered `#convo`.
  - *Rejected:* Floating JS `scroll` + `getBoundingClientRect()` + `translateY()` sibling rail (1–2 frame scroll lag observed in mockup); 2-column `.centries` row wrappers (breaks `mergeEntries` / `wbClusterSync` / `auRenderedEntries`); nested interactive `<button>` inside `.wb-turn-cluster`.
- **(2102) Horizontal badge cap, overlapping stack, superscript count, and action indicator (confirmed `a`):**
  - Render up to 2–3 distinct rounded-square agent badges (`.d-edge-badge` matching `#agisland` harness emblems/states) per anchor before collapsing overflow into a horizontal overlapping stack with a superscript count badge (`+N`) and a compact per-action indicator (`spawn`, `send`, `recv`, `fail`).
  - *Rejected:* Single merged cluster per turn hiding individual recent emblems; 3 separate per-action tracks.
- **(2103) & (2342) Hover/focus preview popover, compositor-only `#agisland` HUD sync, and click navigation (confirmed `a` + Lead technical settlement):**
  - Hovering or focusing a left-edge badge cluster displays a `position: fixed` body-portal summary popover (agent name, role, action type, state, prompt/message snippet) and highlights matching active `.hud-node` or `.hud-folded` chips in `#agisland`.
  - Clicking a single-agent badge jumps to/opens that agent in `#agisland` / `#agpop`; clicking a collapsed turn/cluster badge expands the inline `<details>` drawer/cluster or lets the user select an agent from the popover.
  - **Compositor-only pulse & pause-gate compliance (`261123-bug-ws-dashboard-webview-idle-cpu`):** Explicitly diverge from `mockup.css#L556-L599`: NEVER animate `box-shadow` or `background`. Render any static glow on a pseudo-element and animate ONLY `opacity`/`transform`. Gate continuous pulse animations on BOTH `@media (prefers-reduced-motion: reduce)` AND `:root[data-animation-paused]`, without modifying or breaking the verbatim `:root[data-animation-paused] :is(...)` rule pinned by `css_collision_test.go#L303` in `dashboard.css#L337`.
  - *Rejected:* Animating `box-shadow` or `background` (causes main-thread repaint / idle CPU regression); un-gated perpetual CSS animations; mandatory intermediate popover on single-agent click.
- **(2104) & (2326) Option B inline condensation scope (confirmed `b` + `(2326)=a` + approved mockup `c4db4764af`):**
  - Adopt **Option B** strictly scoped to `whiteboard-only` mode (matching approved mockup `c4db4764af`): only compact collapsed `.wb-turn-cluster` and closed non-failed/non-live `.d-turn` summaries (with compact inline indicator strip / safety tag as in the mockup), keeping `<details>` audit drawers expandable on click.
  - Leave **Normal mode** and standalone `.mailline`, `article.mail-block`, and `.wbupdate` rows untouched, preserving `261115-feat-ws-dashboard-conversation-rendering-consolidation` and `(827)=a` fold rules.
  - Adopted visual reference: `ai-docs/assets/mockups/261204/convo-left-edge-option-b/index.html` (`mockup.css`, `app.js`, `prod-styles.css`, committed at `c4db4764af0679c3c36ab26d18c97d79c2397db2` on `impl/develop/mockup-convo-left-edge-option-b`; pending merge to `develop`, inspectable in Git via `c4db4764af0679c3c36ab26d18c97d79c2397db2:ai-docs/assets/mockups/261204/convo-left-edge-option-b/` until merged).
  - *Rejected:* Option A (leaving inline collapsed turn/cluster chrome uncompacted in `whiteboard-only` mode); compacting Normal mode turns or standalone `.mailline` / `article.mail-block` / `.wbupdate` rows; removing inline audit drawers.
- **(2105), (2327), & (2343) Narrow-container `@container` tuck-in, compact messenger suppression, card attachment, and `d-` class prefix (confirmed `a` + `(2327)=a` + Lead technical settlement):**
  - **`(2327)=a` Compact messenger mode (`:root[data-compact="1"]`, ~360px):** Suppress the left-edge gutter and badges completely in compact mode so 100% of the ~360px bubble width and `dashboard-compact.css#L118-L138` padding are preserved untouched.
  - **`(2343)` `@container` breakpoint & `d-` CSS class prefix:** Replace viewport `@media (max-width: 767px)` with a `@container` width query on `#convo` so narrow tuck-in (`38px` gutter) adapts to split/draggable card widths cleanly (`261204-feat-unified-card-dashboard-and-gallery-scroll-conversation`, pending `261204-feat-unified-card-dashboard-and-gallery-scroll-conversation`). Prefix all new production CSS classes with `d-` (e.g., `d-edge-*`, `d-optb-*`) instead of raw `.edge-*`/`.optb-*` to satisfy `TestCSSClassesDoNotCollideAcrossModules` (`css_collision_test.go#L26,L343`).
  - *Rejected:* Viewport-only `@media (max-width: 767px)` (ignores narrow split cards); rendering left-edge gutter inside `:root[data-compact="1"]`; unprefixed `.edge-*` / `.optb-*` CSS classes.
- **(2340) Event-to-agent identity projection contract, exclusions, and degraded fallbacks (Lead technical settlement, T0, 0 extra disk I/O):**
  - **Server-side HTML projection (T0, 0 extra disk I/O):** Permit Go server-side HTML projection in `pageview_conversation.go`, `pageview_peers.go`, `page_format.go`, and `dashboard.tmpl` using ONLY existing in-memory session lookup, live snapshot, and runner child fields (`wslive/snapshot.go#L393-L417`). Add NO new snapshot, ring, registry, wire, or SQLite fields and perform NO new `lookup.snap` disk reads.
  - **Eligible rows & attributes:** Emit optional `data-agent-id`, `data-agent-harness`, `data-agent-role`, and `data-agent-action` attributes on eligible rows: `auditcallrow` / `turnauditcallrow` (`dashboard.tmpl#L512-L515`) for spawn/batch/mailbox tools (`agent.spawn`, `agent.spawn_playbook`, `agent.spawn_batch`, `mailbox.send`) where in-memory runner/snapshot maps call/peer, and `agenthead` / `mailhead` (`dashboard.tmpl#L520-L521`) via existing in-memory peer lookup (`pageview_conversation.go#L101-L118`, `pageview_peers.go#L58-L69,L103-L117`). Include subagent-owned `#apbox` approval cards via `a.agent_id` (`dashboard-leads.js#L112`) when present.
  - **Explicit exclusions:** Exclude `.wbupdate` (lead-only whiteboard update) and lead-owned `#apbox` cards (mockup artifacts with no subagent identity).
  - **Degraded fallbacks:** (1) Pending spawn calls before child address resolves render a generic pending spawn badge/pill without click navigation; (2) ended/reaped agents or `SavedConversation` (`dashboard.tmpl#L64`, which has no `#agisland`/`#agpop`) retain peer/ring identity when available (or show a neutral fallback emblem when purged from lookup) and open a read-only metadata popover instead of jumping to a live child HUD/session.
  - *Rejected:* New persisted/snapshot/ring fields or extra `lookup.snap` reads; attaching synthetic subagent badges to lead-only `.wbupdate` or lead-owned `#apbox` cards; client-only heuristic parsing of raw tool args when in-memory lookup already resolves identity.
- **Compatibility tier: T0 (transparent, additive HTML attributes + client rendering):**
  - Server changes only emit optional `data-agent-*` HTML attributes derived from existing in-memory state with zero schema, wire, ring, snapshot, or disk-store changes. Old binaries ignore/omit the optional attributes and operate without error (T0 per `ai-docs/manuals/release-compatibility.md`).

## Grounded Codebase Surface

- `agents-plugin-tool/internal/wsdashboard/pageview_conversation.go#L101-L118`, `pageview_peers.go#L58-L69,L103-L117`, `page_format.go#L86`, `agents-plugin-tool/internal/wslive/snapshot.go#L393-L417`: in-memory peer/snapshot/agent lookup and `auditCallRows` template formatting for server-side `data-agent-*` projection with zero extra disk I/O.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl#L58-L64,L512-L521`: `#convo`, `#apbox`, `SavedConversation` (`#convo` without `#agisland`), `auditcallrow`, `turnauditcallrow`, `agenthead`, and `mailhead`.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-layout.css`, `dashboard-conversation.css#L2-L3`, `dashboard-conv-turns.css`, `dashboard-compact.css#L118-L138`, `dashboard.css#L337`: `#convo` `overflow: auto`, `.d-jump-wrap` / `.d-jump-btn` (`position: sticky; top: 8px; left: 8px`), `:root[data-compact="1"]` messenger padding, and pinned `:root[data-animation-paused]` rule.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-hud.js`, `dashboard-agpanel.css`: `#agisland`, `.hud-node`, `.hud-folded`, `#agpop` agent tree rendering and harness badge styling.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.js#L12,L346`, `dashboard-whiteboard-only.js#L129,L278-L282,L393`, `dashboard-audit-rows.js#L35`, `dashboard-leads.js#L112`: direct-child `.centries` DOM contracts (`mergeEntries`, `wbFoldSync`/`wbClusterSync`/`wbMergeSync`, `auRenderedEntries`) and subagent `#apbox` `a.agent_id` badge path.
- `agents-plugin-tool/internal/wsdashboard/css_collision_test.go#L26,L303,L343`: `d-` module class prefix enforcement (`TestCSSClassesDoNotCollideAcrossModules`) and verbatim pause selector check.
- Related: `261204-feat-unified-card-dashboard-and-gallery-scroll-conversation` (card container layout for `#convo` in `ready/`), `261115-feat-ws-dashboard-conversation-rendering-consolidation` (`(827)=a` fold rules), `261123-bug-ws-dashboard-webview-idle-cpu` (compositor-only animations + `:root[data-animation-paused]`).

## Constraints

- **Approved visual reference & verification:** Follow the owner-approved Option B mockup at `ai-docs/assets/mockups/261204/convo-left-edge-option-b/index.html` (`c4db4764af0679c3c36ab26d18c97d79c2397db2` on `impl/develop/mockup-convo-left-edge-option-b`; inspectable via `git show` until merged), incorporating the owner's mandatory CSS sticky correction and the intentional production divergences in `(2341)`–`(2343)` (`d-` prefixes, `@container` query, compositor-only pulse, `.wbupdate`/lead-`#apbox` exclusion). Verification MUST compare live rendered captures (wide and narrow container widths, dark/light themes, normal and whiteboard-only modes) side by side against this reference.
- **Pure CSS layout + `position: sticky` inside `#convo`:** Left-edge badges MUST be anchored inside `#convo` using pure CSS layout + `position: sticky` with zero JS `scroll`-listener coordinate updates, zero negative-x clipping, `position: fixed` body-portal popovers, and explicit clearance around `.d-jump-wrap` / `.d-jump-btn` (`dashboard-conversation.css#L2-L3`).
- **DOM & CSS module invariants:** Preserve direct-child `.centries` ordering/sibling invariants (`mergeEntries`, `wbFoldSync`, `wbClusterSync`, `wbMergeSync`, `auRenderedEntries`) and non-nested `<button>` semantics on `.wb-turn-cluster`. Prefix all new CSS classes with `d-` (`css_collision_test.go#L26,L343`) and keep `dashboard.css#L337` verbatim (`css_collision_test.go#L303`).
- **Compact & Normal mode preservation:** Suppress the left-edge gutter and badges completely in `:root[data-compact="1"]` (`(2327)=a`, preserving `dashboard-compact.css#L118-L138`), and restrict Option B inline condensation strictly to `whiteboard-only` collapsed `.wb-turn-cluster` and closed non-failed/non-live `.d-turn` summaries (`(2326)=a`, preserving Normal mode, `.mailline`, `article.mail-block`, and `.wbupdate`).
- **Zero vertical scroll height inflation (guttered `whiteboard-only` baseline):** In `whiteboard-only` mode at the same guttered `#convo` width, Option B left-edge badges must add `<= 0px` vertical `scrollHeight` delta vs Current (no spacer rows or extra line breaks).
- **Compositor-only animation & pause gates:** Never animate `box-shadow` or `background` (diverge from `mockup.css#L556-L599`); animate only `opacity`/`transform` on pseudo-elements and gate continuous pulse animations on both `@media (prefers-reduced-motion: reduce)` and `:root[data-animation-paused]`.
- **Compatibility (T0, 0 extra disk I/O):** Server-side HTML `data-agent-*` projection uses only existing in-memory lookup/snapshot/runner fields (`pageview_conversation.go`, `pageview_peers.go`, `wslive/snapshot.go#L393-L417`), with zero new snapshot/ring/wire/SQLite fields and zero extra `lookup.snap` disk reads.
- **11-locale parity:** Any new user-facing labels, tooltips, or aria-labels introduced in dashboard templates/JS must be localized across all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` tables.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-typescript.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)

## Prior Decisions

- 261204-feat-unified-card-dashboard-and-gallery-scroll-conversation (2026-12-04, Decisions): "Keeping navigation at the top preserves full horizontal reading width for `#convo` and avoids colliding with the left session `#rail` or future left-edge subagent activity badges" — bearing: constrains
- 261115-feat-ws-dashboard-conversation-rendering-consolidation (2026-11-15, Decisions): "A whiteboard update containing exactly one topic and log lines only uses the one-line folded form. Any panel, item or multiple topics requires the full update card." — bearing: constrains
- 261123-bug-ws-dashboard-webview-idle-cpu (2026-11-23, Background): "Frame production is the dominant cost: animating a registered custom property (`--hba`, `--hud-spin-a`) inside a `conic-gradient` re-rasterizes every frame on the main thread, and perpetual `steps()`/opacity animations keep both renderers committing frames" — bearing: constrains
- 13dd4631 (2026-12-04, commit): "no prerequisite blocked-by dependencies; soft related coordination noted" — bearing: constrains
- bbe367e1 (2026-11-26, commit): "Disabled browser scroll anchoring on .convo (live + history) and guarded programmatic scrollTop writes" — bearing: constrains
- 261107-feat-ws-dashboard-conversation-history (2026-11-07, Result): "a new message appended while scrolled up left `scrollTop` unchanged;" — bearing: constrains
- 961c8e3b (2026-11-15, commit): "Concatenate contiguous JavaScript source fragments without separators into the original single IIFE, preserving declaration hoisting, early return, shared state, handler ordering and initialization." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | pageview_conversation.go, pageview_peers.go, page_format.go, dashboard.tmpl, CSS/JS under agents-plugin-tool/internal/wsdashboard/assets/, wsi18n tables |
| scope.surface | cross-module | wslive/snapshot.go, wsdashboard Go HTML renderers, browser conversation/HUD/whiteboard-only JS/CSS, and 11 wsi18n tables |
| scope.new_public_symbol | no | no new exported Go API or MCP symbol; internal template projection and optional data-agent-* DOM attributes only |
| scope.new_type_contract | no | no new snapshot, ring, wire, registry, or SQLite fields; uses existing in-memory lookup/snapshot/runner fields |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/conversation_tools_test.go, whiteboard_only_client_test.go, conversation_scroll_browser_test.go, css_collision_test.go, frontend-audit-rows.test.js |
| complexity.reuse_points | confirmed | read pageview_conversation.go, pageview_peers.go, page_format.go, dashboard-hud.js, dashboard-audit-rows.js, dashboard-whiteboard-only.js, dashboard-leads.js |
| complexity.side_effect_risk | high | gutter layout, server projection and Option B condensation interact with streaming scroll, .centries invariants, live approvals and whiteboard-only folding |
| risk.correctness | high | pure CSS sticky placement, .centries direct-child invariants, degraded fallbacks and zero scrollHeight inflation in guttered whiteboard-only mode |
| risk.fit | high | cross-cutting ownership across Go renderers, audit rows, whiteboard clusters, HUD, css_collision_test.go rules and unlanded card-shell sibling |
| risk.test | high | source checks cannot establish compositor lag, @container tuck-in, portal clipping, :root[data-compact="1"] preservation or scrollHeight invariants |
| risk.security_or_contract | moderate | prompt/message snippets enter fixed portal popovers and approval navigation must preserve controls; zero new wire/store fields or disk reads |

## Phases

### Phase 1: Left-Edge Agent Activity Badges, Pure CSS Sticky Gutter, and Option B Compaction

**Goal:** Project in-memory subagent identity attributes onto eligible `#convo` rows with zero extra disk I/O, render left-edge rounded-square agent badges inside `#convo` via pure CSS layout + `position: sticky` (zero JS scroll lag, zero vertical height inflation, `.centries` direct-child safe), apply `whiteboard-only` Option B turn/cluster condensation with click-to-expand drawers, and integrate compositor-only `#agisland` sync, `@container` narrow tuck-in, and `:root[data-compact="1"]` suppression.

**Scope:**
1. **In-memory `data-agent-*` HTML projection (`(2340)`):**
   - Project optional `data-agent-id`, `data-agent-harness`, `data-agent-role`, and `data-agent-action` attributes in `pageview_conversation.go`, `pageview_peers.go`, `page_format.go`, and `dashboard.tmpl#L512-L521` (`auditcallrow`, `turnauditcallrow`, `agenthead`, `mailhead`) using ONLY existing in-memory session lookup, live snapshot, and runner child fields (`wslive/snapshot.go#L393-L417`; 0 new stored/wire fields, 0 extra `lookup.snap` disk reads).
   - Attach identity on subagent-owned `#apbox` cards via `a.agent_id` (`dashboard-leads.js#L112`), while explicitly excluding `.wbupdate` and lead-owned `#apbox` cards.
   - Implement degraded fallbacks: generic non-navigating pending spawn badge before child address resolves, and read-only metadata popover (retaining peer/ring identity or neutral emblem) for ended/reaped agents and `SavedConversation` (`dashboard.tmpl#L64`).
2. **Pure CSS sticky left gutter, `@container` tuck-in, and DOM invariants (`(2101)`, `(2105)`, `(2327)`, `(2341)`, `(2343)`):**
   - Reserve `#convo`'s inner left gutter (`44px` default, tucked inward to `38px` via `@container` width query on `#convo` rather than viewport `@media`), suppress the gutter and badges completely under `:root[data-compact="1"]` (`dashboard-compact.css#L118-L138`), clear `.d-jump-wrap` / `.d-jump-btn` (`dashboard-conversation.css#L2-L3`), and constrain badges inside gutter bounds so `#convo { overflow: auto }` never clips them.
   - Anchor badge clusters inside `#convo` using pure CSS layout + `position: sticky` (zero JS `scroll`-listener positioning) while preserving direct-child `.centries` invariants (`mergeEntries`, `wbFoldSync`/`wbClusterSync`/`wbMergeSync`, `auRenderedEntries`) and non-nested `<button>` semantics on `.wb-turn-cluster`.
   - Prefix all new CSS classes with `d-` (`d-edge-*`, `d-optb-*`) to satisfy `TestCSSClassesDoNotCollideAcrossModules` (`css_collision_test.go#L26,L343`).
3. **Activity stacks and `whiteboard-only` Option B condensation (`(2102)`, `(2104)`, `(2326)`):**
   - Render up to 2–3 distinct `.d-edge-badge` emblems before collapsing overflow into an overlapping horizontal stack with `+N` superscript count and dominant action indicator (`spawn` / `send` / `recv` / `fail`).
   - Apply Option B inline condensation strictly in `whiteboard-only` mode on collapsed `.wb-turn-cluster` and closed non-failed/non-live `.d-turn` summaries (`.d-optb-*`, keeping `<details>` audit drawers expandable on click), leaving Normal mode, `.mailline`, `article.mail-block`, and `.wbupdate` untouched (`261115-feat-ws-dashboard-conversation-rendering-consolidation`, `(827)=a`).
4. **Fixed-portal popover, compositor-only `#agisland` sync, and localization (`(2103)`, `(2342)`):**
   - Render hover/focus event-ordered summary popovers in a `position: fixed` `<body>` portal with single-agent click navigation to `#agisland` / `#agpop` (or read-only fallback when no live child HUD exists) and cluster/turn click expansion.
   - Highlight matching `.hud-node` / `.hud-folded` chips using static pseudo-element glow + `opacity`/`transform`-only animation (never animating `box-shadow` or `background`), gated on `@media (prefers-reduced-motion: reduce)` and `:root[data-animation-paused]` while keeping `dashboard.css#L337` verbatim (`css_collision_test.go#L303`).
   - Localize any new user-facing labels, tooltips, and aria-labels across all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` tables.

**Verification:**
- Unit & Go tests (from `agents-plugin-tool/`, whose module is declared in `agents-plugin-tool/go.mod`): `go test ./internal/wsdashboard/... ./internal/wsi18n/...`, verifying `data-agent-*` HTML projection with 0 extra `lookup.snap` disk reads, `.wbupdate`/lead-`#apbox` exclusion, `TestCSSClassesDoNotCollideAcrossModules` (`d-` prefix + verbatim `dashboard.css#L337`), and 11-locale parity.
- Node/DOM/Playwright browser tests verifying: (a) pure CSS `position: sticky` anchoring inside `#convo` with zero JS `scroll` listeners and `scrollHeight` delta `<= 0px` (Option B vs Current at the same guttered `#convo` width in `whiteboard-only` mode), (b) direct-child `.centries` invariants (`mergeEntries`, `wbClusterSync`, `wbMergeSync`, `auRenderedEntries`) and non-nested `<button>` inside `.wb-turn-cluster`, (c) `@container` narrow tuck-in, `:root[data-compact="1"]` complete gutter/badge suppression, and `.d-jump-btn` non-collision, (d) Option B condensation strictly scoped to `whiteboard-only` collapsed `.wb-turn-cluster` / closed non-failed/non-live `.d-turn` (Normal mode, `.mailline`, `article.mail-block`, `.wbupdate` untouched), (e) 2–3 emblem cap + `+N` stack + action icons + degraded pending/ended/`SavedConversation` fallbacks, and (f) fixed body-portal popover + compositor-only (`opacity`/`transform`) `#agisland` sync respecting `prefers-reduced-motion` and `:root[data-animation-paused]`.
- Side-by-side visual capture comparison of live renders (wide and narrow container widths, dark/light themes, normal and whiteboard-only modes) against `ai-docs/assets/mockups/261204/convo-left-edge-option-b/index.html` (`c4db4764af0679c3c36ab26d18c97d79c2397db2`).
