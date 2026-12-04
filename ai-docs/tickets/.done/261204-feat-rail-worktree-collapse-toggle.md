---
title: "세션 레일 브랜치(워크트리) 거터 접기 토글 및 접힘 상태 롤업"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 85b3f3655017e3a9
sage-review-design-reviewed: 85b3f3655017e3a9
completed: 2026-12-04
---

# Rail worktree header gutter collapse toggle with collapsed status roll-up

## Background

The dashboard's left session rail groups sessions under each repository
worktree heading (`.rwt` > `.wthd`, then `.rsessions`). Workspaces collapse
through their bar (`.rws.col`, persisted in `ws.dashboard.railcol`) and
parents collapse their children (`.rs.kcol`, persisted in
`ws.dashboard.railkids`), but a single worktree cannot be folded: a busy
repository with several worktrees forces the whole workspace open or shut.

The owner wants a per-worktree collapse toggle in the heading's left gutter,
plus a roll-up on the collapsed heading strong enough that folded sessions are
not forgotten ("접힌 세션이 시각적으로 좀 더 강해야 안 까먹고 펼쳐볼 듯해요").

Approved visual reference: `ai-docs/assets/mockups/261204/rail-worktree-collapse-toggle/`
(`index.html`, `styles.css`, `app.js`; commit `7abc62c104`). The adopted
combination is the mockup's **Option D** (tonal gutter capsule) together with
its **Option B** collapsed status roll-up. Option C (tree-line sync) and
Option A (bare chevron + count) are not adopted. The mockup's idle-hidden
`.wthd-acts` cluster is a mockup simplification; the live heading's own
controls stay as they are (see Decisions).

## Decisions

- **Visual style (owner decision 2193=d).** Option D + Option B roll-up:
  - Gutter toggle `.wthd-tog`: a `<button type="button">` placed absolutely
    inside `.wthd`'s existing 28px left padding (`left: 7px`, `18x18`, the
    chevron icon at 12px, rotated `-90deg` while collapsed), so the branch
    icon stays at `x=28px` with zero horizontal layout shift.
  - Visibility: expanded and idle → `opacity: 0`; expanded and
    `.wthd:hover` / toggle `:focus-visible` / `.wthd:focus-within` → revealed
    as a ghost chevron; `@media (hover: none)` → faint but visible, matching
    the existing touch fallback for the heading's hover controls in
    `dashboard-rail.css` (`.rail .radd, ... .rpwt { opacity: .5; }`).
    Collapsed → always visible (`opacity: 1`) as a filled tonal capsule
    (primary-tinted pill, primary chevron pointing right), with a subtle
    recessed tonal fill on the collapsed `.wthd` row, so a folded worktree is
    distinct from both expanded rows and `.rwt.empty` rows.
  - Collapsed roll-up (shown only while collapsed, gone when expanded): a
    compact cluster on the heading's right side — hidden session count, an
    amber attention dot when any hidden row needs attention, and a running /
    subagent indicator when any hidden row is working (mockup `app.js`
    `rollupHtml`: count, then run dot only when there is no attention dot and
    no subagent total, then attention dot, then subagent total).
  - When the viewed session (`.rs.cur`) is inside a collapsed worktree, the
    `.wthd` inherits the `.rs.cur` active treatment: the 2.5px left primary
    bar and the soft primary tint (`color-mix(in srgb, var(--wb-primary) 13%, transparent)`).
  - On `.wthd:hover` / `:focus-within` the roll-up yields to the heading's
    hover controls so labels and controls never collide inside the 280px
    rail.
  - Rejected: (a) bare quiet chevron with count only — too subtle when
    folded, hidden active/waiting sessions easy to miss; (b) quiet chevron +
    roll-up without the tonal capsule and row tint — folded row not
    immediately distinct from empty rows; (c) tonal capsule without the
    status roll-up — loses hidden `.cur` / attention / running state.
- **No tree-line collapse sync (owner decision 2194=b).** Only the header
  gutter toggle collapses a worktree. Rejected: Option C's `.rsessions`
  vertical guide-line (`x=33px`) hover/click collapse sync — accidental
  collapse clicks near session row left edges and extra scope.
- **Workflow (owner decision 2195=a).** Track A `ready/` ticket with Sage
  review, using the committed mockup above as the visual reference.
- **Persistence: browser-local `stringSet`.** The collapsed worktrees are a
  `WsRail` `stringSet` of worktree paths (`.rwt` `data-g`) under the new
  localStorage key `ws.dashboard.railwtcol`, exposed from `WsRail.state` next
  to `collapsed`, `kids`, and `ended`. Technical: matches the existing
  `ws.dashboard.railcol` / `ws.dashboard.railkids` per-browser fold state
  over a daemon-stored layout - fold state is per-viewer presentation, not
  shared layout; the daemon's rail layout route is not touched. Stale paths of
  removed worktrees stay in the set, the same accepted behavior as
  `railcol`.
- **Collapsed marker class `wtcol`.** `.rwt.wtcol` marks a collapsed
  worktree, applied by `WsRail.marks` from the stored set together with the
  toggle's `aria-expanded`. Technical: `wtcol` over reusing `col` - `col`
  already means a collapsed workspace (`.rws.col`, `railRevealExpand`), and a
  distinct, grep-unique token keeps the two folds independent; over the
  mockup's `is-collapsed` - the live rail names its fold states `col` /
  `kcol`.
- **Which worktrees get a toggle.** The toggle is rendered server-side in the
  admitted-worktree heading only when the worktree has at least one live
  (unfolded) session row (`.Sessions` non-empty). Empty worktrees
  (`.rwt.empty`: no live, ended, or archived session), worktrees holding only
  ended/archived rows (their `.rended` lists never show, so nothing would
  fold), pending worktrees (`.rwt.d-pend`), rejected worktrees (`.rrej`), and
  plain-folder workspaces (no `.rwt`) get none. Technical: a toggle that
  folds nothing is noise; pending/rejected rows already sit in their own
  admission sections. A stored `wtcol` path whose worktree no longer renders
  a toggle (its live rows all ended) is not applied (no class, no roll-up).
- **Roll-up computed client-side after attention marks.** The roll-up reads
  the hidden live rows' client-side state, so it is computed in the page's
  `railMarks` after `railAttention.mark` (which adds `.attn`), by a pure
  `WsRail` helper over the rendered region; the `wtcol` class itself is
  applied in `WsRail.marks` so the iframe shell's first paint already folds
  the worktree before paint
  (agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl#L99-L116;
  agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.js#L141-L146). Technical: server-rendering the count would miss
  children and the client-only `.cur` / `.attn` marks.
  - The same pure helper also runs at the end of `WsRail.marks`, so the
    iframe shell's pre-paint call already fills the roll-up from the
    server-rendered `.qdot` / `.hbr` / `.sbn` / `[data-ap]` and the `.cur`
    that `markCurrent` set; only `.attn` arrives with the page's later
    `railMarks` pass. Technical: both call sites over the page call alone -
    a stored-collapsed worktree would otherwise first paint as a capsule
    with an empty roll-up.
  - Roll-up and has-cur visibility are gated in CSS on the marker
    (`.rwt.wtcol`): outside it the roll-up slot is `display: none` and the
    has-cur bar and tint do not apply, whatever the slot holds. Technical:
    CSS gating over relying on the helper to clear the slot - paths such as
    `railRevealExpand` re-run only `WsRail.marks`, and the marker alone must
    decide what shows.
  - Count: the live `.rs` rows the fold hides (top-level rows and their
    `.rkids` children, excluding the hidden `.rended` lists).
  - Attention dot: any hidden row with a `.qdot`, `.attn`, or a pending
    approval (`[data-ap]`). Technical: approvals are the strongest "waiting"
    state; hiding them would defeat the owner's "do not forget folded
    sessions" goal.
  - Running / subagent indicator: any hidden row working (`.hbr`, including
    a parent's `.kidorb`) and the hidden rows' subagent total (`.sbn`), per
    the mockup.
  - Verified selectors: `.hbr` includes `.hbr.kidorb` for child work;
    `.sbn .d-sbn-sub` contains the numeric count prefixed by × (not a
    numeric attribute; `data-digits` is only its digit width). The row
    also renders `.kap` for child approvals separately from its own
    `data-ap` (agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl#L593-L593).
  - Child approvals: the attention test reads `[data-ap]` on every hidden
    row, children in `.rkids` included, and does not read `.kap`.
    Technical: `[data-ap]` on all hidden rows over also reading `.kap` -
    the children whose approvals `.kap` rolls up sit in the parent's
    `.rkids` box inside the same folded `.rsessions`, so their own
    `data-ap` already lights the dot; `.kap` would double-count the same
    approvals.
  - Subagent total: parse the digits of each hidden row's
    `.sbn .d-sbn-sub` text (stripping the `×` prefix); a row with no
    parsable number contributes 0.
- **Roll-up placement yields by swap, not overlay.** While collapsed and not
  hovered/focused, the roll-up sits in normal flow in the right-side cluster
  and the heading's hover-only controls (the ones idle at `opacity: 0`) are
  taken out of flow; on `.wthd:hover` / `:focus-within` the roll-up is taken
  out of flow and those controls return. Always-visible controls (fold
  icons `rficons`, parallel-mode `rpwt`, delete `rdel`, change count `gs`)
  keep their place (agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.css#L81-L125:
  base controls are opacity 0, but heading `rpwt` overrides to .7,
  `rdel` to .6, and enabled `rpwt` to 1; gear is idle 0 but
  `[aria-current="page"]` is 1, with touch .5, in
  agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-popovers.css#L452-L482).
  The heading's settings gear counts as always-visible while it carries
  `aria-current="page"` (it then stays in flow beside the roll-up) and as
  hover-only otherwise. Technical: keep the current-page gear over swapping
  it out - it is the visible "you are on this worktree's settings" signal,
  and hiding it on a collapsed row would drop that state. On `(hover: none)` the hover-only controls stay in flow
  and the roll-up shows beside them (the label ellipsizes). Technical: the
  live heading reserves width for its idle-hidden controls, so swapping the
  roll-up into that slot reuses that width; an absolutely positioned overlay
  was rejected because it would sit on top of clickable, merely invisible
  buttons. The idle-hidden slot is small (`rnew`, only with `CanSpawn`, and
  a non-current gear) and may be absent, so "adds no width" is a goal, not
  an invariant: when the roll-up is wider than the slot, the worktree label
  (`flex: 1 1 0; min-width: 0`) ellipsizes further. The invariant is the
  Playwright check: roll-up and controls never overlap and stay inside the
  heading.
- **Interaction.** The toggle click calls `preventDefault()` and
  `stopPropagation()`, flips the worktree in the stored set, and re-runs
  `railMarks`. It never navigates to `/w/<path>` (`openWorktree` already
  ignores clicks inside `button, a`) and never starts a worktree drag
  (`rdStart` already ignores a press on a `.wthd` button). Keyboard: the
  toggle is a focusable button (Enter/Space toggle it); Enter on the `.wthd`
  itself still opens the worktree page.
- **Conversation reveal expands.** `railRevealExpand` also expands a
  collapsed ancestor `.rwt` (drops it from the stored set and removes
  `wtcol`), as it does for a collapsed workspace and parent. Ordinary
  navigation to a session in a collapsed worktree does not expand it; the
  `.cur` roll-up shows where it is.
- **Compatibility tier T0.** Browser-local dashboard UI and `localStorage`
  only: no MCP tool or argument, no `/mcp` hello, no shared store shape, no
  tracker event, no config/rsrc manifest field changes
  (`ai-docs/manuals/release-compatibility.md`). New i18n keys are additive
  rows in the embedded locale tables. Existing named-set writes touch
  only their own key (agents-plugin-tool/internal/wsdashboard/assets/rail.js#L126-L149);
  older assets ignore the new key and reopening new assets can read its
  retained array through the same helper, supporting T0 preservation.

## Constraints

- `ai-docs/manuals/dashboard-style.md`: borderless tonal surfaces and
  canonical `--wb-*` tokens only (no raw colors, no borders); the mockup's
  `rgba(122, 162, 255, ...)` capsule fill becomes a
  `color-mix(in srgb, var(--wb-primary) N%, transparent)` token mix.
- The touched `assets/rail.js`, `assets/dashboard-rail.js`, and
  `assets/dashboard-rail-interactions.js` are authored classic-script sources;
  edit those files directly. Existing classic fragments are exempt from
  migration (ai-docs/manuals/frontend-typescript.md);
  `rg --files agents-plugin-tool/frontend/src | rg rail` finds only the
  unrelated `ext-chat/rail.ts`.
- `ai-docs/manuals/performance.md`: zero daemon-side change and zero extra
  daemon file I/O; the roll-up walks only the rendered rail region, at its
  two call sites (the end of `WsRail.marks` and the page's `railMarks`
  after `railAttention.mark`), with no extra timers or polling; the helper
  skips worktrees without `.wtcol`, so an expanded rail costs one class
  check per worktree.
- `ai-docs/manuals/testing.md` for any Go test change (event-driven waits, no
  new real-time sleeps).
- `ai-docs/manuals/shipped-surface-boundary.md` is a declared convention
  for all `agents-plugin-tool/` paths; its prompt-text restrictions apply
  when text is emitted to an agent (AGENTS.md Implementation Conventions).
- i18n: every new key (toggle `title`/`aria-label`, roll-up tooltips) lands
  in all 11 tables under `agents-plugin-tool/internal/wsi18n/tables/`
  (de, en, es, fr, it, ja, ko, pt-BR, ru, zh-Hans, zh-Hant) with locale
  parity tests passing. Client lookups use `js.*` keys with `wsT/wsTn`;
  template lookups use `t/tn`. Plurals require `.one` and `.other` entries;
  `keys_test.go` checks used keys, all-English-key parity, placeholders, and
  plural pairs (agents-plugin-tool/internal/wsi18n/keys_test.go#L15-L32,
  agents-plugin-tool/internal/wsi18n/keys_test.go#L212-L338).
- Preserve the heading's existing DOM order contract asserted by
  `testdata/rail-worktree-toggle.test.cjs` (`{{template "rficons" .}}`
  immediately followed by the `rpwt` button) and the `rail_test.go`
  heading-order assertions; the gutter toggle is inserted before the branch
  icon, outside that cluster.
- Out of scope: the `.rsessions` tree-line collapse sync (2194=b), collapsing
  pending/rejected worktrees, plain-folder workspaces, any daemon-side
  layout persistence of worktree folds, "collapse all / expand all".
- Cross-ticket note: ready ticket `261115-feat-ws-session-hire-approval`
  Phase 2 adds a hire chip on the requester's rail row, which this ticket's
  attention test (`.qdot` / `.attn` / `[data-ap]`) does not read. Whichever
  of the two lands second decides whether the hire chip's selector feeds
  the collapsed roll-up's attention dot; this ticket does not wait on it.

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

## Prior Decisions

- 7abc62c10 (2026-12-04, commit): "Created 4-option interactive dark-theme visual mockup (A quiet gutter chevron, B collapsed status roll-up, C tree-line hover/click sync, D tonal gutter capsule)" — bearing: supports
- 076167d6e (2026-12-04, commit): "Moved C1 .sbn out of .hiw into .rl immediately after .rid using Unicode multiplication sign ×" — bearing: constrains
- c3c3a6d81 (2026-12-02, commit): "updated rail_test.go and rail-worktree-toggle.test.cjs to match the .wt-label wrapper and .rficons/rpwt header layout" — bearing: constrains
- 1463e11e2 (2026-12-02, commit): "Reused the existing reserved gear slot and hover/focus/current-page CSS; no layout or idle-visibility rules required adjustment." — bearing: constrains
- 84a04d8d4 (2026-12-02, commit): "Owner requested an always-visible X and branch-first sizing" — bearing: constrains
- a72633e65 (2026-12-02, commit): "Empty icons remain interactive for popovers and drag targets" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/{dashboard.tmpl,rail.js,dashboard-rail.js,dashboard-rail-interactions.js,dashboard-rail.css}; internal/wsi18n/tables/*.json; existing tests |
| scope.surface | internal | Dashboard DOM and browser-local presentation; no MCP or Go API change |
| scope.new_public_symbol | no | none; WsRail helper export stays within dashboard scripts |
| scope.new_type_contract | no | No wire/type signature change specified; additional local set and DOM marks |
| scope.test_surface | existing | internal/wsdashboard/testdata/rail-worktree-toggle.test.cjs, rail_test.go, rail_hover_browser_test.go; internal/wsi18n/keys_test.go |
| complexity.reuse_points | confirmed | Read stringSet/state/marks/markCurrent in assets/rail.js; railMarks/reveal and interaction guards; dashboard.tmpl first-paint R.marks |
| complexity.side_effect_risk | moderate | Fold state intersects reveal, focus, drag and live rail replacement |
| risk.correctness | moderate | Hidden child counting, approval aggregation and numeric ×N parsing require fixtures; assets/rail.js attention.mark is the only located .attn writer; dashboard-board.js#L110-L124 calls railMarks after row merges; the bypass at rail.js#L1262-L1290 updates only hover templates, not .qdot |
| risk.fit | moderate | 18px gutter and right-cluster swap must preserve existing visible controls at narrow widths |
| risk.test | moderate | DOM-order/CSS contracts and browser geometry plus SSE replacement require coverage |
| risk.security_or_contract | moderate | Pending approval visibility and accessible keyboard controls must survive folding |

## Phases

### Phase 1: Worktree gutter toggle, persisted fold, and collapsed roll-up

Implement the Decisions above in the dashboard rail assets:

- `dashboard.tmpl` admitted-worktree heading (`r-rail`, `.rwt` > `.wthd`):
  render the `.wthd-tog` button first inside `.wthd` (before the branch
  icon) when `.Sessions` is non-empty, with `aria-expanded="true"`,
  `aria-controls`-free (the session box has no id), a localized `title` and
  `aria-label`, and the chevron icon; render an empty roll-up container
  slot the client fills.
- `rail.js`: add the `ws.dashboard.railwtcol` `stringSet` to `WsRail.state`;
  in `WsRail.marks` apply/remove `wtcol` and the toggle's `aria-expanded`
  for each `.rwt` with a toggle; add a pure roll-up helper (count,
  attention, working, subagent total, has-cur) that fills each collapsed
  worktree's roll-up slot and the has-cur marker and skips expanded ones
  (CSS gates both on `.wtcol`, so stale content on an expanded row never
  shows and is recomputed on the next collapse); call it at the end of
  `WsRail.marks` too; export what tests need.
- `dashboard-rail.js`: call the roll-up helper in `railMarks` after
  `railAttention.mark`; extend `railRevealExpand` to expand a collapsed
  ancestor `.rwt`.
- `dashboard-rail-interactions.js`: handle `.wthd-tog` clicks (toggle the set,
  `railMarks`, `preventDefault` + `stopPropagation`).
- `dashboard-rail.css`: `.wthd { position: relative }`, the gutter toggle,
  `.rwt.wtcol > .rsessions { display: none }`, the collapsed capsule and row
  tint, the has-cur bar and tint, the roll-up cluster, the hover swap, and
  the `(hover: none)` fallback; tokens only.
- i18n keys in all 11 locale tables.

Verification:

- Node unit tests (targeted `node --test`, `testdata/*.test.cjs`): the
  `railwtcol` set round-trip; `marks` applies `wtcol` / `aria-expanded` from
  the set and skips a worktree without a toggle; the roll-up helper's count,
  attention (`.qdot`, `.attn`, `[data-ap]`), working, subagent total, and
  has-cur on a fixture DOM, and that it recomputes on re-collapse after the
  hidden rows changed;
  `rail-worktree-toggle.test.cjs` still passes.
- Go template tests in `internal/wsdashboard` (`rail_test.go`): the toggle
  renders only for admitted worktrees with live sessions, not for empty,
  ended-only, pending, or rejected worktrees; existing heading-order
  assertions unchanged.
- `internal/wsi18n` locale parity tests pass with the new keys.
- Playwright browser test (dashboard browser suite): follow the isolated
  Go fixture + Node Playwright script pattern in
  `agents-plugin-tool/internal/wsdashboard/rail_hover_browser_test.go` and
  `testdata/rail-hover.browser.cjs`; set `WS_PLAYWRIGHT_MODULE` and
  `PLAYWRIGHT_BROWSERS_PATH` on w5090 (browser tests skip under `-short`).
  At the 280px rail,
  - the branch icon's x is identical with the toggle hidden, revealed, and
    collapsed (zero layout shift);
  - expanded idle toggle `opacity` 0, hover/focus-visible revealed, collapsed
    `opacity` 1;
  - clicking the toggle collapses and expands without navigating to `/w/...`
    and without starting a drag; the fold survives a page reload and a rail
    re-render (SSE swap), checked on the settled state after the page's
    `railMarks` has run;
  - collapsed roll-up shows count / attention dot / working indicator for a
    fixture with hidden attention and working rows, and the has-cur bar when
    the viewed session is hidden; the roll-up disappears on expand, both by
    the toggle and by a conversation reveal;
  - on hover/focus-within of a collapsed heading the roll-up and controls do
    not overlap (bounding boxes disjoint) and stay inside the heading;
  - a conversation reveal of a session in a collapsed worktree expands it.
- Visual comparison: capture the live rail (expanded idle, expanded hovered,
  collapsed plain, collapsed with hidden `.cur` + attention + working) and
  compare side by side against the mockup's Option D and Option B cards in
  `ai-docs/assets/mockups/261204/rail-worktree-collapse-toggle/index.html`;
  record the captures' paths in the Result.
- Runs follow the repo's w5090 policy: Go (`./internal/wsdashboard/...`,
  `./internal/wsi18n/...`) and Playwright through
  `D:/sys_lock.sh remote w5090 parallel-run ...`; only small targeted
  `node --test` runs locally; never local `go test`.

### Result (2864db8) - 2026-12-04

Landed in 6df5386c8..2864db8: `bf474bb`, `a7ee008`, `2864db8`.

What landed:

- **Template:** `dashboard.tmpl` renders the `.wthd-tog` gutter button (chevron, localized `title` / `aria-label`, and `data-label-exp` / `data-label-col`). It also renders an empty `<span class="wt-rollup">` slot right after `.rpwt` and before `.rdel` / `.gs`. Both appear only for admitted worktrees with live sessions, and the existing heading DOM-order assertions are unchanged.
- **`rail.js`:** adds `wtCollapsed` (`ws.dashboard.railwtcol`), `state().wtcol` and `wtRollup`, all exported. `marks` sets `wtcol`, `aria-expanded` and the label, clears a stale `wtcol` / `wtcur` on a `.rwt` without a toggle, and runs `wtRollup` last. `wtRollup` reads direct rows plus `.rkids` children. It shows the count, the attention dot (`.qdot` / `.attn` / `[data-ap]`), and the subagent total with the session robot icon. The working dot shows only when nothing louder does. It sets `wtcur` for a hidden `.cur` and skips rebuilds through a `data-sig` signature.
- **Page scripts:** `dashboard-rail.js` runs `wtRollup` after `railAttention.mark`, and `railRevealExpand` expands a collapsed ancestor worktree. `dashboard-rail-interactions.js` handles `.wthd-tog` clicks.
- **CSS (Options D + B):** the rules live in `dashboard-rail-leads.css`; `dashboard-rail.css` only adds `position: relative`, the radius and the transition to `.wthd`. They cover the gutter toggle, the collapsed tint, the has-cur bar and tint, and the roll-up. The roll-up is ordered ahead of the controls with CSS `order`. On idle hover-capable devices it replaces `.rnew` and a non-current gear, and hover or focus-within swaps them back. The `(hover: none)` fallback is included.
- **i18n:** 8 keys in all 11 tables: `rail.wt.collapse`, `rail.wt.expand`, `js.rail.wt.{attention,working}`, and `js.rail.wt.{hidden,subagents}.{one,other}`.
- **Tests:** `testdata/rail-worktree-fold.test.cjs`, a template-matrix test in `rail_test.go`, and the Chromium acceptance test `rail_worktree_fold_browser_test.go` with `testdata/rail-worktree-fold.browser.cjs`.

Verification:

- `node --test` on the rail-worktree-header, toggle, horizontal-scroll and fold tests: 10/10 pass. Leaf A's earlier run, which also included rail-attention and rail-hold-dot: 9/9 pass.
- On w5090 (`parallel-run`):
  - `go test -run "^TestRailWorktreeFoldBrowser$" ./internal/wsdashboard/`: ok. This covers the 280px rail, zero shift of the branch icon at x=28, toggle opacity 0 / .82 / 1 and focus-visible, click without navigation or drag, the fold surviving reload and SSE swap, the roll-up count, attention, working and subagent indicators, the has-cur bar, disjoint hover boxes, and the conversation-reveal expand.
  - `go test -short -run "^TestRail|Locale|Plural"` on wsdashboard and wsi18n: pass.
  - `GOOS=windows go vet ./internal/wsdashboard/... ./internal/wsi18n/...`: clean.
  - Full `go test -short ./internal/wsdashboard/... ./internal/wsi18n/...` fails only on three failures already on develop, in files this ticket does not touch: `TestBoardTopicSkipKeepsHeadsAndSheets`, `TestSessionOverlayLayerScale`, and `TestEveryUsedKeyIsInTheEnglishTable`. The last one is `js.loading`, used by `overview.js` but missing from `en.json` on develop.
- Visual comparison (captures are gitignored by `ai-docs/assets/mockups/**/*.png` and kept locally under `ai-docs/assets/mockups/261204/rail-worktree-collapse-toggle/captures/`):
  - compared `rail-expanded-idle.png`, `rail-expanded-hover.png`, `rail-collapsed-idle-rollup.png` and `rail-collapsed-hover.png` vs `mockup-opt-d.png`: match.
  - compared `rail-collapsed-idle-rollup.png` and `rail-collapsed-has-cur.png` vs `mockup-opt-b.png`: match.
- `code-review-lite`: clean, with no findings.

Decisions:

- The impl branch was fast-forwarded to develop before any work started (`a4c97c724` to `6df5386c8`, a forward move only), because the route refused a branch that was behind with no commits of its own.
- The new CSS is hosted in `dashboard-rail-leads.css` to keep `dashboard-rail.css` under the 40,960 B budget enforced by `rail-horizontal-scroll.test.cjs`.
- The browser test exposed a stale `wtcur` after expanding a worktree that held `.cur`. `a7ee008` now clears it on expand and covers it in the node test.
- Not exercised: the `(hover: none)` opacity fallback has no touch-emulation browser test; it is covered by static CSS review only.
