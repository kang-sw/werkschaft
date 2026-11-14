---
title: "Dashboard board: hold a topic the user is reading in place when the server reorders it"
related:
  261113-feat-ws-whiteboard-topic-history-load-more: "reuses this ticket's Phase 1 visibility and keep-in-place helpers (decision 8); this ticket is its prerequisite"
  261112-feat-ws-whiteboard-topic-tickets-sticky-head: "co-edits topic markup and board motion assets"
  261113-feat-ws-dashboard-iframe-shell: "moves session pages into a shell document; the board scroller stays in the session page; its hidden-frame message feeds pageHidden() (decision 9)"
  261113-feat-ws-whiteboard-board-frontend-performance: "its Phase 2 consumes the decision 8 helper contract (watch with wider margins, seen)"
  261114-feat-ws-dashboard-board-toolbar-overview: "its overview mode defers hold releases (its Decision 13); the badge's (c) triggers honour that gate, and the badge is hidden in overview"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: ab9ce1a54df687d8
sage-review-design-reviewed: ab9ce1a54df687d8
---

# Dashboard board: hold a topic the user is reading in place when the server reorders it

## Background

Owner feedback on board jumps (2026-11-13); MAIN's draft (board topic
`board-reorder-hold`); UX critique and spec (UX lead, read against develop
14aabe4b5); owner answers on MAIN's board: (515)=b, (516)=ok, (517)=ok,
(518)=ok, (525)=b (MAIN board IDs; (525) here is MAIN's indicator item, not
the EXEC release-gate item renumbered to (526)).

The server orders open topics by last update (`wswhiteboard/view.go#L690-L699`:
sort by `UpdatedMs`, then activity, then bump rank), so an update moves its topic to the head of the board, and a close moves it
to the closed section. `swap()` (dashboard.js) morphs the board
(`morphBoard` -> `WsCards.weave`/`settle`) and plays a 200 ms grow + FLIP
slide. Then `restoreScroll()` writes back the old absolute `scrollTop`. So:

- a topic the user is reading jumps away from under them, and
- a topic rising from above or below the viewport past it shifts every
  visible topic by its height, because nothing anchors the view.

Previous policy (owner (629)=a, via MAIN, 2026-11-14; superseded at the
top by Decision 11): never move the
cards the user is looking at. Reorder off-screen and compensate the scroll
position automatically, including at the top. Decisions 2, 4, 5 and 7 below
apply this policy; it overrides the mockups' at-top behaviour. It supersedes
(618)-(621), (623), (624) and the former Blocked option (i); option (ii) is
the direction, applied everywhere. (622), (630) and (631) are approved
technical details. (621)/(632) are dropped: new topics always land at the
head, above the view, so no hidden insertion hold for new topics is needed.

Approved visual reference: mockup v2, archived at
`ai-docs/tickets/assets/261113-feat-ws-dashboard-board-reorder-hold/reorder-hold-mockup-v2.html`.
Approved badge reference (owner (572)=ok, (590)=ok, 2026-11-14): back-to-top
badge mockup v2, archived at
`ai-docs/tickets/assets/261113-feat-ws-dashboard-board-reorder-hold/board-totop-badge-mockup-v2.html`.

## Decisions

1. **Hold = a client placement override inside cards.js.** A held topic is
   placed by its pre-update time (`hold.at` = the `data-at` it had before the
   update) in `order()`, the same way a hand-moved topic (`topicRec.at/.bar`)
   is placed. It is not a pass after `morphBoard`. So `settleMoves`,
   `frameGrafts`, `boardSpots`, `slideBoard` and the cards (fixed nodes,
   flow-placed by `at`) all see the held order with no double move. Hold
   records live in their own map: they are not `topicRec` fields and are
   never written by `persist()`. A reload drops them.
2. **Hold starts when a swap change would move a visible card**
   (revised 2026-11-14 by owner (629)=a, (622)/(630)/(631)=ok).
   - T is in the board column (`#bcol`), not pinned. Pinned topics never
     move (`boardSpots` paged) and never hold.
   - A visible open T rising to ANY destination holds, including a
     destination in view. A visible T closing holds too (515=b). The old
     destination-in-view exemption is removed.
   - An insertion into or removal from the visible region between visible
     cards, below the keep anchor, holds if it would shift visible cards.
     Changes above the anchor never hold: a head insertion or a topic
     rising from off-screen to the head applies with compensation
     (decision 4). New topics always land at the head; no hidden insertion
     hold is needed for them ((621)/(632) dropped).
   - Not a move (technical, consequence of (629)/(630)): a card's own
     height change in place (an in-place content update, a closing topic
     taking its folded rendering per decision 6, a frame reporting its
     height) shifts the cards below it and is accepted, as today; the keep
     anchor (decision 4) holds the cards above it. A topic the board no
     longer serves (deleted, or past the closed-topic cap) leaves at once,
     as decision 3 says: there is nothing left to hold.
   - The visible region starts below the sticky toolbar and sticky heads
     (the board's sticky header), and is clipped by the scroller. Any
     partial intersection counts as visible. A card covered only by the
     sticky header counts as off-screen; the old 48 px threshold is gone.
     Read rects synchronously at swap time, in the same pre-morph layout
     read as `boardSpots` (`dashboard.js#L508`). A still or reduced-motion
     swap skips `boardSpots`, so it reads the rects itself. Do not use the
     observer's last report for hold start: it can be one frame stale.
     The shared observer remains the source for release (decisions 5, 8).
   - The destination is T's computed slot in the server order after weave,
     below the pin list and any card `order()` places above T, not the
     region top. Use the next NON-moving node after that slot as its
     landmark; another topic rising in the same swap is not a stable
     landmark. Track the cards around the destination slot that the move
     would shift as well as T for release (a).
   - The page counts as viewing the board: the board column is shown
     (`visible(bcol)`) and no card is maximized. Otherwise nothing holds,
     and every move applies at once with compensation (decision 4).
3. **A re-update of a held topic keeps the hold.** `hold.at` keeps the
   original pre-update time (T does not creep). The topic's content updates
   in place. A held-closing topic that reopens drops its close hold and is
   evaluated again as a rise candidate. A held topic the board no longer
   serves (deleted, or past the closed-topic cap) drops its hold. A hand
   move lapses on the topic's own update today (`claim`). A hand-moved topic
   that updates while in view becomes a hold candidate, with its hand place
   as its old place.
4. **Scroll compensation on every board swap and every observer-driven hold
   release ((a), (b)), continuous until layout settles ((516)=ok).**
   (revised 2026-11-14 by owner (629)=a, (622)/(630)/(631)=ok).
   Release (c) is the exception (decision 5).
   - Keep applies everywhere, including `scrollTop <= 4`. At the top, a
     topic landing at the head goes above the viewport; the keep session
     scrolls down by its height without moving the visible cards on screen.
     The board is then no longer at the top and the badge shows its pending
     form. There is no pinned-to-top exception.
   - Anchor: the topmost visible held topic, else the topmost visible topic
     or card the swap does not move. Never a moving node. Its offset from
     the scroller's top is measured before the swap, in layout terms (rect
     minus any running transform). `boardSpots` reads mid-transform rects on
     purpose for FLIP, so it is the wrong input here.
   - After the swap, and on every layout change of the board's sections
     (a ResizeObserver session), `scrollTop` is adjusted so the anchor keeps
     its offset. Sources: `growTopic`'s 200 ms height animation, body frames
     reporting their height late (`wbGrow`, `frameReveal` up to
     `frameRevealMs` = 1.5 s, plus load time), and restored disclosures and
     history pages (`wbHistory.restore`, `dashboard.js#L554-L555`).
   - The session ends when no layout change has come for 500 ms (hard cap
     5 s), or at the first user scroll. A user scroll is a `scrollTop` that
     differs from the last one the compensation writer wrote; the session
     then stops writing.
   - Momentum guard: a `scrollTop` write during trackpad or inertial
     scrolling cancels the momentum. So a board swap is deferred while the
     board scroller is scrolling (a scroll event within about 120 ms), the
     same way `editing()` and a card drag defer it, and lands once scrolling
     is quiet; its compensation then runs at once. The guard covers every
     path that starts or restarts a keep session, not only swaps: an
     observer-driven hold release (`releaseBoardHolds()`) and a late frame
     height on a `wbKeep` frame also wait until scrolling is quiet, and a
     late frame height never restarts a session that a user scroll ended.
     So no compensation write happens while the scroller is scrolling. Rejected: queueing a
     correction during momentum and rebasing it on the user's new position
     (more state, and the content shift would still show mid-scroll).
   - Single compensation writer is the approved Phase 4 target, not an
     already-landed property. Performance Phase 2 (`3bb39c07f`) added
     `topicResized` for band-caused above-view changes; it skips an active
     keep, whose shared helper still writes its own anchor correction
     (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.js#L3920-L3931`;
     `agents-plugin-tool/internal/wswhiteboard/assets/stream.js#L514-L519`).
     Phase 4 reconciles these existing paths so compensation requests use
     the single `topicResized` writer, including keep-helper requests.
     Preserve the helper/scroller contract below; no additional writer is
     authorized.
   - **The scroller is the board's nearest scroller, not always `#bcol`.**
     `.bcol` scrolls (`overflow: auto`) only on Adapter pages (mode `live`:
     `dashboard.css#L763`, with the split and wide overrides at
     `#L780-L799`). A session page without an adapter has no `#tabbar`
     (`dashboard.tmpl#L16`), renders `.dgrid.board` as a plain block
     (`dashboard.css#L886`), and scrolls the document. A pinned topic in the
     pinned column scrolls in `.bpcol > .bpins` (`#bpins`,
     `dashboard.css#L1494`). The helper resolves the anchor node's nearest
     scroller: `#bcol` when it scrolls, `#bpins` for a node in the pinned
     column, else `document.scrollingElement`. Board-swap compensation
     anchors in the board column, so it runs on `#bcol` or the document.
     Pins never move ((447)), so a board swap leaves `#bpins` to
     `restoreScroll` unless another keep session owns it (for example a
     topic-history load-more in a pinned topic).
   - Whichever scroller a session uses takes `overflow-anchor: none` (`#bcol`
     and `#bpins` in CSS; for the document scroller the helper sets it on
     the root element while a session runs and clears it at session end,
     so the standalone whiteboard page and the rest of the document keep
     native anchoring outside sessions), so Chromium's native
     anchoring does not compensate a second time. `restoreScroll()`
     (`dashboard.js#L182`, called at `#L553`, fed by `scrollState()` at
     `#L176-L181`) skips whichever scroller a keep session owns at that
     moment. That can be `#bcol`, `#bpins`, or `document.scrollingElement`.
     Every other pane keeps its absolute restore. Rejected: hard-coding
     `#bcol`. The document-scrolled board would keep the absolute restore
     and fight the session.
   - **One session per scroller.** A keep call on a scroller that already
     has a running session does not start a second session. That covers a
     swap, a hold release, and a topic-history load-more or
     collapse. It re-anchors the running session instead: the call's node
     and offset, measured at call time in layout terms, replace the anchor.
     The call's observed nodes join the session's ResizeObserver. The
     500 ms quiescence window and the 5 s cap restart from that call. Only
     the session requests compensation through `topicResized` on its
     scroller. Record those writes so they do not count as user scrolls;
     external changes follow the user-scroll and momentum rules above.
     Rejected: one session per call, where two sessions on one scroller
     would each take the other's writes for a user scroll and cancel, or
     would compensate the same change twice.
   - Decided: manual compensation over native `overflow-anchor`, because
     WebKit support is uncertain and the late frame heights need the same
     path anyway.
5. **Release** (517, batched)
   (revised 2026-11-14 by owner (629)=a, (622)/(630)/(631)=ok):
   - (a) Every card involved is fully off-screen: T and the cards around its
     destination slot that the move would shift. Use the existing observer
     path, with visibility below the sticky header (decisions 2, 8), and
     recheck all involved cards before applying. A partially visible card
     prevents release. The move and any frame reload happen out of sight.
   - (b) The destination coming into view releases nothing. Only when all
     involved cards are off-screen can the change apply, so this is (a).
   - (c) The back-to-top badge is clicked: every hold releases in one settle
     with the slide. This is the only explicit release-all. A hand scroll
     to the top does NOT release holds: it clears N and flashes counted
     topics in view (decision 7), leaving pending holds to (a). The click
     starts no compensation session. It is gated by `pageHidden()` and by
     the release-deferral predicate that
     `261114-feat-ws-dashboard-board-toolbar-overview` Decision 13 hooks in
     for overview, so it cannot release while overview is shown. On
     browsers without `Element.moveBefore`, a released T's body frame
     reloads; this is accepted for an explicit click. T's frame height is
     restored through `setFrameHeights` so the reload does not collapse it.
   - The click's scroll target is the board top (revised with decision 7).
     The click ends any running keep session first, then releases, then scrolls the scroller to `top: 0` (smooth; instant under reduced
     motion). At `top: 0` nothing above the viewport can grow, so a released
     frame's late height change needs no compensation and no keep session
     is started. Until the to-top scroll lands, board keep sessions are
     suppressed: a late frame height on a `wbKeep` frame
     (`boardKept() || boardKeep(b)`, `dashboard.js:3454`) and a swap
     arriving mid-scroll (`boardKeep(el)`, `dashboard.js:534`) start none,
     since a compensating `scrollTop` write cancels a running smooth scroll.
     When the scroll ends (or after a guard of about 1.5 s, as the mockup's
     `back()` does), `scrollTop` is set to 0 if it is not there. Rejected: the pre-revision
     `wbHistory.keep(topmost T, { offset: <just below the pill> })` target,
     which the v2 badge replaced with "go to the top".
   - (a) and (b) need observer reports from a rendered page. While the page
     counts as hidden (decision 9), observer reports do not release. On
     show, the first fresh report decides.
   - Every hold that meets a condition at the same moment releases in ONE
     settle with ONE compensation session; release (c) starts none
     (below).
   - Releases (a) and (b) keep the selection, `:focus-within` and `:hover`
     deferrals for involved cards, as well as the `pageHidden()` and
     overview gates. They retry when the deferral ends (`selectionchange`,
     `focusout`, `pointerleave`, page show or overview exit), and release
     only if every involved card is still fully off-screen. A badge click
     (c) does not wait for selection, focus or hover.
   - A closing hold releases into the closed section on the same rules.
6. **Closing hold (515=b).** A visible topic that the server closes takes its
   folded closed rendering (the server's fold, `forgetOpen` as today) and
   stays at its open-flow place: it is placed by `hold.at` (its last open
   time), not at `topicAt` = null. On release it goes where the server
   order puts it.
   - The closed-page reconciliation in `morphBoard` (pinShift, closed-slot,
     `data-closed-next`) runs on the server's order exactly as today. The
     hold is applied later, in weave, and only re-places a node among the
     board's own wanted nodes. It never touches `.closed-page` contents or
     counts.
   - A closing hold counts toward the badge's N like any held or moved
     topic (decision 7, revised) and carries a "closed" tag instead of
     "moved ↑".
7. **Indicator (525=b; v2 badge approved by owner (572)=ok, (590)=ok,
   (573)=a, (574)=b).**
   (revised 2026-11-14 by owner (629)=a, (622)/(630)/(631)=ok).
   - A held rising topic gets a static accent: a left border in the accent
     colour and a small "moved ↑" tag in its `.tbar`.
   - One 3 px upward nudge, 300 ms, plays when the hold starts and on each
     re-update of a held topic. Nothing periodic. Under
     `prefers-reduced-motion`: no nudge, the accent only.
   - **Back-to-top badge** (supersedes the old update-count pill; approved
     reference
     `ai-docs/tickets/assets/261113-feat-ws-dashboard-board-reorder-hold/board-totop-badge-mockup-v2.html`):
     - One badge, centered at the top edge of the board scroller, shown
       whenever the board scroller is scrolled down at all and hidden at the
       top ("at the top" below).
     - Idle form: a symmetric 32x32 round ↑ button, no label; `title` and
       `aria-label` "Back to top" (ko "맨 위로").
     - Pending form, while N >= 1 updates are pending: the accent colours,
       a dot, and the label "Board updated" (ko "보드 업데이트됨"), plus
       " · N" when N >= 2 (unchanged from the approved v2 badge). N counts
       distinct topics changed by board swaps since the last clear: rising
       holds, closing holds, topics moved at once (in or out of view), newly
       created topics, and in-place updates. Count the head update that
       compensation takes above the viewport even if the swap began at
       the top. Clear N on the badge click or a hand scroll to the top;
       N is not the number of holds still pending.
     - This badge is the only indicator/control for pending board changes.
       No apply button and no `js.board.hold.apply` key. The card accents
       and tags remain as specified above. Phase 4 stacks after
       `fix/pill-count-churn`: derive N from data, never from mounted DOM
       nodes, and preserve zero mount churn on a static viewport.
     - Motion while pending: the whole capsule moves with `translateX` only,
       no rotation, decaying -4/+4/-3/+2/-1 px over about 0.9 s, then about
       1.7 s still, looping (the mockup's `ttShake`, 2.6 s). None under
       `prefers-reduced-motion`.
     - Click: release (c) of every hold in one settle (decision 5), then the
       board smooth-scrolls to its top (the toolbar), newest update first;
       every counted topic flashes once (the mockup's `.fresh` ring, about
       0.6 s). Instant scroll and no flash animation under reduced motion.
     - Scrolling back to the top by hand clears N and flashes only the
       counted topics in view. It releases no holds and must not move a
       held visible card. Holds still pending auto-apply under (a) once
       all involved cards are off-screen.
     - "At the top" is `scrollTop <= 4` (the mockup's threshold), so
       sub-pixel or clamp residue from a keep session does not show the
       badge. This is only a badge threshold, never a keep exemption:
       decision 4 applies at the top too, taking a head insertion above
       the view and showing the pending badge after compensation. The
       policy (629) overrides the mockup's no-badge-at-top behaviour and
       its `atTop()` send path. The badge sits at the top edge of the board's
       scroller (the nearest scroller, decision 4); on a document-scrolled board page that
       is the document, and fixed vs sticky placement is the implementer's
       call.
     - The badge is hidden while overview
       (`261114-feat-ws-dashboard-board-toolbar-overview`) is shown.
   - The board scroller keeps `overflow-anchor: none` (already on `.bcol`
     at `dashboard.css:764` since Phase 1's merge): Chrome's scroll
     anchoring double-compensates against decision 4's keep session (UX
     measured a 105 px drift). Phase 4 verifies it is still there.
   - Strings (all rendered by dashboard.js, so `js.` keys through `wsT`, in
     every `internal/wsi18n/tables/*.json`):
     - `js.board.hold.pill` = "Board updated" (ko "보드 업데이트됨"). The
       " · N" suffix is composed in JS from the number, so no plural key is
       needed.
     - `js.board.hold.pill.title` = "Back to top" (ko "맨 위로"): the
       badge's `title` and `aria-label` in both forms.
     - `js.board.hold.moved` = "moved ↑" (the rising tag).
     - `js.board.hold.closed` = "closed" (the closing-hold tag). It gets its
       own key, not a reused server-side "closed" string, so the tag can be
       worded as a transient state.
     The `js.board.` prefix is new. No existing prefix covers the board
     motion, and `js.pins.` is the pinned column's.
   - Rejected (the pre-revision text): a pill shown only while rising holds
     exist with plural update-count keys, and a click that scrolls to
     the topmost destination just below the pill. The owner chose the v2
     badge.
8. **One visibility source and one keep-in-place helper, shared.**
   (revised 2026-11-14 by owner (629)=a, (622)/(630)/(631)=ok).
   - The visibility source is IntersectionObserver with `root: null`.
     It clips by ancestor scrollers, so it works whether `#bcol`, `#bpins`
     or the document scrolls (narrow layouts included). It observes the
     board's topic sections and is re-pointed at the nodes `morphBoard`
     inserts and removes. For board hold start/release and anchor choice,
     account for the sticky toolbar and sticky heads: the visible region
     starts below them, a header-covered card is off-screen, and any
     partial intersection below them is visible. Keep this in the shared
     visibility path rather than adding a second release observer.
   - The anchor session of decision 4 is a helper: keep node N at its
     screen offset in its nearest scroll container until layout settles.
   - `261113-feat-ws-whiteboard-topic-history-load-more` needs both on the
     standalone whiteboard page too: its "collapse once the whole card is
     out of view", and keeping the oldest entry in place on load-more. So
     the two helpers belong in `wswhiteboard/assets/stream.js`, beside
     `wbHistory`, and dashboard.js uses them.
   - **Helper contract** (EXEC lead, technical). These are the names the
     consumers code against: this ticket, the topic-history ticket, and
     `261113-feat-ws-whiteboard-board-frontend-performance` Phase 2 (its
     decisions 9 and 10). They are added to the `window.wbHistory` object
     (`stream.js#L220`):
     - `wbHistory.watch(node, { onChange, onOut, margin })` returns a handle
       `{ node, unwatch() }`. Each call is its own subscription, so several
       consumers can watch one node. `margin` is an IntersectionObserver
       `rootMargin` string (default `"0px"`). The helper keeps one observer
       per distinct margin, all with `root: null`; the performance ticket's
       mount and unmount bands are wider margins on the same helper, not a
       second copy. `onChange(report)` runs on every report, where
       `report = { node, ratio, visible: ratio > 0, rect }` and `rect` is
       the observer entry's `boundingClientRect`. `onOut(report)` runs once
       per transition from `ratio > 0` to `ratio === 0`, that is "fully out
       of view". A node whose first report is already 0 has not left view,
       so `onOut` does not fire for it.
     - `wbHistory.unwatch(handle)` is the same as `handle.unwatch()`.
       `wbHistory.sweep()` drops every subscription whose node is no longer
       connected (one `isConnected` pass, no MutationObserver).
     - `wbHistory.seen(node)` returns the node's last report or `null`. It
       is a synchronous read for rect readers that must not force layout
       (performance decision 10).
     - `wbHistory.keep(node, { offset, observe, onEnd })` returns the
       session handle `{ scroller, apply(), end() }`. It measures `node`
       now, in layout terms (rect minus any running transform), in its
       nearest scroller (decision 4). Call it BEFORE the DOM change it
       compensates. `offset` (px from the scroller's top) overrides the
       measured offset: the session requests compensation through
       `topicResized` to put `node` there (Phase 1's `boardKeepSettle`, `dashboard.js:1078`, uses
       it; decision 5's badge click scrolls to the top without a session). `observe` lists
       extra elements for the session's ResizeObserver; by default the
       session observes the scroller's content. `apply()` corrects
       through the single `topicResized` compensation writer; the caller
       calls it right after its DOM change (swaps already land only when
       scrolling is quiet, decision 4). `end()` ends the session.
       `onEnd(reason)`
       reports `"quiet"`, `"cap"`, `"user"` or `"ended"`. A call on a scroller with a running session
       re-anchors that session and returns its handle (decision 4).
     - `wbHistory.keeping(scroller)` returns the running session on that
       scroller or `null`. `restoreScroll` uses it to skip an owned
       scroller (decision 4).
     Rejected: separate globals per consumer (the performance and
     topic-history tickets would each need to locate them), and handing out
     the raw IntersectionObserver (consumers would each re-derive the
     out-of-view transition).
   - Owner of the helpers (EXEC lead, technical): this ticket's Phase 1
     builds them, and the topic-history ticket declares this ticket a
     prerequisite and reuses them. Rejected: whichever lands first builds
     them (two workers could each build a copy in parallel).
9. **Hidden tab: no special rule.** `hiddenRegions` already defers board
   swaps while the tab is hidden and lands them on `visibilitychange`
   (`dashboard.js#L5511`, `showRegions` at `#L5546-L5555`). The rule in
   decision 2 is evaluated at that swap, so a topic the user was reading
   still holds on return. The deferred focusout swap (`still` = true, no
   motion; `dashboard.js#L462-L471`) applies holds and compensation the
   same way.
   - **Hidden iframe-shell frames count as hidden** (EXEC lead, technical;
     this ticket owns it). `261113-feat-ws-dashboard-iframe-shell` keeps up
     to five session frames in an LRU (its (421)). A hidden frame gets no
     `visibilitychange`; the shell tells it that it is hidden so it lowers
     its update rate (that ticket's Decisions and Phase 2). A frame that is
     not rendered still has `doc.hidden` false. Without a rule it would
     apply swaps, start holds on topics nobody sees, and run compensation
     against a layout with no boxes. Its observer would also report ratio
     0 and fire release (a) out of sight.
   - So one predicate, `pageHidden()` = `doc.hidden` or the shell's
     hidden/low-rate state, replaces the bare `doc.hidden` test that feeds
     `hiddenRegions`. The shell's "shown" message runs `showRegions` as
     `visibilitychange` does. While `pageHidden()` holds, swaps are held,
     no hold starts, no keep session runs, and observer reports release
     nothing (decision 5). On show, the held swap lands and decision 2 is
     evaluated then.
   - The message's shape is the iframe-shell implementer's (recorded in its
     Result). If the shell's hidden message exists when this ticket's
     worker starts, the worker wires it into `pageHidden()`. If not, this
     part is a no-op guarded by the message's presence: `pageHidden()`
     reads `doc.hidden` alone. The worker's Result then carries a Forward
     note to the iframe-shell ticket naming `pageHidden()` and the show
     path as the hook its hidden-frame message sets. Rejected: leaving
     hidden frames to the shell ticket, which does not know about holds or
     keep sessions.
10. **Compatibility tier: T0.** Frontend assets plus new i18n keys only. No
    MCP tool, store shape, tracker event, or manifest change.
11. **Current at-top policy: stable layout plus Apply updates** (owner
    (593)=a, confirmed again in MAIN's owner (694) brief, 2026-11-14).
    Keep the reader's visible layout stable even at `scrollTop <= 4`;
    offer an Apply updates button near the back-to-top badge instead of
    inserting incoming updates automatically. This answer supersedes the
    automatic head-insertion/compensate-down policy in the Background,
    Decision 4's first bullet, Decision 7's no-apply-button/at-top text,
    and their frozen Phase 4 verification premises. It is confirmed
    authority, not an open question. The retained implementation and its
    top-insertion harness still implement the older premise; this policy's
    implementation remains unfinished after the bounded owner (694) round.

## Constraints

- Implementation conventions (AGENTS.md): `agents-plugin-tool/` ->
  `ai-docs/manuals/shipped-surface-boundary.md`;
  `agents-plugin-tool/internal/` ->
  `ai-docs/manuals/release-compatibility.md`.
- Keep `settleMoves` (dashboard.js) and `WsCards.settle` (cards.js) in step:
  the hold enters through `weave`/`order`, which feed both.
- Moving a node reloads its frames where `Element.moveBefore` is missing.
  The hold must add no move other than the release move of T itself (one
  put per released topic). `frameGrafts` behaviour is unchanged.
- No hold state in localStorage or in `persist()`.
- A maximized card stays put (`slideBoard` already skips `data-max`), and
  compensation must not scroll the scroller under the maximize sheet.
- Swap guards stay as they are: an input/textarea focused in the board
  (`editing()`) and a card drag defer the whole swap.
- New UI strings go through `wsT` with entries in every
  `internal/wsi18n/tables/*.json`. Non-English entries are worker
  translations: flag them as unchecked in the result.
- Under reduced motion, the nudge and the release slide are skipped;
  compensation still runs.
- (515)=b overrides the UX/MAIN recommendation (a): closing topics hold too.
  The closed-page reconciliation risk is real; decision 6 confines the hold
  to weave so `.closed-page` contents and counts never change, and Phase 3
  verifies it.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)

## Prior Decisions

- 261112-feat-ws-dashboard-pin-column (2026-11-12, Decisions): "(447) The pinned column scrolls separately from the board column. When a pinned topic or card is updated it keeps its place ... it does not move. Rejected: bumping an updated pin" — bearing: constrains
- 261112-feat-ws-dashboard-pin-column (2026-11-12, Decisions): "(454) Hand moves of unpinned items land only in the open flow ... A hand-moved unpinned topic stores a placement time that overrides its bar time" — bearing: constrains
- 261110-feat-ws-dashboard-file-preview (2026-11-10, commit 13d6c3c7): "Cards are children of the board region, woven among the topics by one placement rule ... The board morph settles around the cards and never moves one" — bearing: constrains
- 0cd850f5 (2026-11-12, commit): "Not fixed (pre-existing, separate): an updated topic that stays open reloads its body frame, which shows blank for ~2 frames" — bearing: constrains
- ef5f0647 (2026-11-13, commit): "Helper ownership set to board-reorder-hold Phase 1 over whichever-lands-first, so two parallel workers cannot each build a copy of the visibility observer and keep-in-place helper." — bearing: supports
- 261113-feat-ws-whiteboard-topic-history-load-more (2026-11-13, Decisions): "Scroll compensation ... through the keep-in-place helper and the visibility observer that `261113-feat-ws-dashboard-board-reorder-hold` Phase 1 builds in `wswhiteboard/assets/" — bearing: supports
- 261113-feat-ws-whiteboard-board-frontend-performance (2026-11-13, Decisions): "Viewport mount/unmount ((532)=a, Phase 2) ... through the visibility observer that `261113-feat-ws-dashboard-board-reorder-hold` Phase 1 builds in `wswhiteboard/assets/stre" — bearing: supports
- 261113-feat-ws-whiteboard-board-frontend-performance (2026-11-14, Result (232f25ded)): "A running keep session compensates by itself. Any other above-view growth stays uncompensated, as before; the keep scenario pins that." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Remaining Phase 4: agents-plugin-tool/internal/wsdashboard/assets/dashboard.js, assets/cards.js, assets/dashboard.css, agents-plugin-tool/internal/wswhiteboard/assets/stream.js, agents-plugin-tool/internal/wsi18n/tables/*.json (11 tables), scripts/board-headless.mjs |
| scope.surface | cross-module | dashboard.js compensation and holds consume the shared window.wbHistory helper in wswhiteboard/assets/stream.js; history and overview also consume that helper |
| scope.new_public_symbol | yes | Phase 4 adds js.board.hold.* i18n keys (Decision 7); wbHistory.watch/unwatch/sweep/seen/keep/keeping already exist at agents-plugin-tool/internal/wswhiteboard/assets/stream.js#L558-L560 |
| scope.new_type_contract | no | Phase 4 explicitly preserves the existing helper/scroller signatures and hold map; no new helper interface is selected; stream.js#L496-L560 |
| scope.test_surface | existing | scripts/board-headless.mjs; agents-plugin-tool/internal/wsdashboard/board_keep_test.go, board_hold_test.go, board_frame_bands_test.go; agents-plugin-tool/internal/wswhiteboard/view_kit_test.go already cover the reused paths |
| complexity.reuse_points | confirmed | Read cards.js#L260-L355 (weave/hold/release), dashboard.js#L3920-L3931 (topicResized), stream.js#L496-L560 (keep/re-anchor/end/keeping), board_keep_test.go and view_kit_test.go |
| complexity.side_effect_risk | high | Reconciles two existing scroll writers used by swaps, late frame heights, history and overview while retaining per-scroller session ownership |
| risk.correctness | high | Active-keep exclusion and direct keep writes currently coexist; user-ended restart failure remains open; placement, release and closed-page counts must remain consistent |
| risk.fit | moderate | Performance Phase 2, iframe shell, history and overview are integrated at 60172600; Phase 4 must preserve their shared keep/scroller contracts and overview release gate |
| risk.test | high | Existing harness has retained FAIL keep and FAIL history-cards; later history checks were unreached, exact callback and parent browser outcomes remain unknown; WebKit unverified |
| risk.security_or_contract | moderate | T0 assets/i18n only (Decision 10), but reconciling dashboard topicResized with shared stream.js keep must preserve the helper/scroller contract for dashboard, history, overview and standalone consumers |

## Phases

### Phase 1: scroll compensation on every board swap

Build both shared helpers of decision 8 on `window.wbHistory` in
`wswhiteboard/assets/stream.js`, under the contract decision 8 names:

- The visibility observer: `wbHistory.watch` / `unwatch` / `sweep` /
  `seen`. `swap()` watches the topic sections `morphBoard` inserts (its
  returned `ins`) and the initial board's sections at load, and calls
  `sweep()` after each morph so the removed sections are unwatched. Phase 1
  wires no consumer of the reports except its tests. Phase 2 consumes them.
- The keep helper: `wbHistory.keep` / `keeping`. It covers the anchor pick,
  the layout-term measure, nearest-scroller resolution, one session per
  scroller with re-anchoring, the ResizeObserver session with quiescence
  end, the cap and user-scroll cancel, and `overflow-anchor: none`
  (decision 4).
- `restoreScroll` skips the scroller a session owns, and every board swap
  runs compensation through `keep` (decision 4). No hold yet. This alone
  fixes "an off-screen topic rising past the viewport shifts what I read".
- `pageHidden()` and, when the iframe-shell message exists, its wiring
  (decision 9).
- The headless harness, committed as `scripts/board-headless.mjs`. It is a
  repo-local developer command beside `scripts/dev.py`, as the performance
  ticket's measurement harness is (its decision 8), and it is not shipped.
  It drives a dev daemon started by `scripts/dev.py rerun daemon`. It
  resolves Playwright from the npx cache, as that harness does, with no
  `package.json` and no Playwright dependency. It is run as
  `node scripts/board-headless.mjs <scenario> --url <page>`, where the page
  is a dashboard session page or the standalone whiteboard page. Each
  scenario asserts and exits non-zero on failure. Later phases of this
  ticket and `261113-feat-ws-whiteboard-topic-history-load-more` add
  scenarios to this file and add no second harness. Rejected: an
  uncommitted throwaway script per phase, which leaves the later phases and
  the topic-history worker nothing to rerun.

Verification:
- node unit tests in the existing style (extract the function from
  dashboard.js or stream.js, run under `runNode`, like
  `board_motion_test.go`) for:
  - the anchor pick (never a moving node, a held topic first);
  - the session end rules (500 ms quiet, 5 s cap, a user scroll);
  - nearest-scroller resolution (`#bcol` when it scrolls, `#bpins`, else
    `document.scrollingElement`);
  - two overlapping keep calls on one scroller. The second re-anchors the
    first session: one session runs, the quiescence window restarts, and
    neither call's writes end the session as a user scroll. A write from
    outside the session still does end it;
  - `restoreScroll` skipping the owned scroller and still restoring the
    others;
  - watch bookkeeping: sections from `ins` are watched, removed sections
    are dropped by `sweep()`, two subscriptions on one node both fire, and
    `onOut` fires on a `ratio > 0` to `0` transition but not on a first
    report of 0.
- `scripts/board-headless.mjs` scenarios:
  - Adapter page (`#bcol` scrolls): scroll to the middle, update an
    off-screen topic above, update one below. The visible topic's screen y
    holds within 1 px through the 200 ms motion and through a body frame
    reporting its height 1 s later. Then a user scroll during a session
    cancels it.
  - The same run on a session page without an adapter, where the document
    scrolls (no `#tabbar`, `.dgrid.board`).
  - Observer: scrolling a topic fully out of view fires `onOut` once on
    both page kinds, and a topic that a swap inserts is watched from that
    swap on.

### Result (0b58bed9a) - 2026-11-14

Landed (14bb9a454, 7bb5b42f8, 20a325460, 0b58bed9a):
- `stream.js` `viewKit(win)` puts `watch` / `unwatch` / `sweep` / `seen` /
  `keep` / `keeping` on `window.wbHistory` under the decision 8 contract.
  `seen(node, margin?)` takes an optional margin (additive): the last report
  of that margin's observer, else the latest of any. Observers use
  `threshold: [0]`, so reports come on enter and leave only.
- Nearest scroller = the first ancestor with `overflow-y` auto/scroll/overlay
  whose content overflows it, else `document.scrollingElement`. That gives
  `#bcol` on adapter pages, `#bpins` in the pinned column, and the document
  otherwise, without naming them in the shared helper. Every session sets
  inline `overflow-anchor: none` on its scroller (the root element for the
  document) and restores it at the end. CSS adds it to `.dgrid.live > .bcol`
  and `.bpcol > .bpins` only, so a non-scrolling board column keeps native
  anchoring for the document.
- `dashboard.js`:
  - `boardKeep` starts the session before the morph on the topmost topic
    or card in view.
  - `boardKeepSettle` picks the anchor after the morph with `boardAnchor`
    (a held entry first, else the first one that is not moving). Moving
    means in `ins`, removed, or re-parented. A different pick re-anchors
    through `keep(node, {offset})` at its offset from before the morph.
    When nothing in view stays, the session ends.
  - `restoreScroll` skips the scroller that `wbHistory.keeping` owns.
  - No compensation runs while a card is maximized or the board column is
    hidden.
- Two fixes found by the harness:
  - `slideBoard(el, before, from)` slides in screen terms while a session
    owns the scroll. Before, held topics still slid by the size of the
    compensation.
  - Frames a swap brings are marked `wbKeep`. Their first height change runs
    through the running board session, or a new `boardKeep` when the
    session has already ended. The 500 ms quiet window had ended before late
    frame reports arrived.
- Board topic sections are watched with no callbacks at load, on morph
  insert, on a fetched closed page, and on cards.js adopt, and swept after
  each morph. Phase 2 adds the consumers.
- `pageHidden()` replaces `doc.hidden` in the `hiddenRegions` feed and in
  `showRegions`. No iframe-shell hidden message exists on this branch, so it
  reads `doc.hidden` alone.
- `scripts/board-headless.mjs` is committed with these scenarios:
  - `keep` and `observer`, each detecting the page kind from `#tabbar`.
  - `serve`, which builds ws-mcp into a temp dir, runs an isolated
    `ws-mcp dashboard --port 0` with `WS_CACHE_HOME` and dev assets, seeds
    an adapter session and a board-only session, and prints both URLs. This
    avoids replacing the shared daemon; the header also names
    `scripts/dev.py rerun daemon`.
  - Board updates are injected client-side through the page's captured
    stream socket, as a faithful reorder of the last board region. A late
    height is posted from inside the frame.

Verification:
- `go test ./internal/wsdashboard/ ./internal/wswhiteboard/` passes. The new
  node cases are `TestViewKitUnderNode` (nearest scroller, layout-term
  measure, 500 ms quiet, 5 s cap, user scroll, two overlapping keeps
  re-anchoring, the document scroller, watch bookkeeping, sweep, per-margin
  observers), `TestBoardKeepUnderNode` (anchor pick, settle, watchBoard
  once, restoreScroll skip), `TestBoardKeepWiring`, and the screen-term case
  in `TestBoardTopicMotion`.
- `node scripts/board-headless.mjs keep|observer --url <page>` passes on the
  adapter page (`#bcol`) and on the board-only page (document).
  - The worst |dy| of the topics in view is 0.45 px through the rise from
    above, the rise from below, and the swapped-in frame growing 300 px 1 s
    later.
  - A user wheel scroll ends the session, and no script writes follow.
  - `onOut` fires once, and an inserted topic is watched.
  - Chromium only; WebKit is not run.
- Lite review: no Critical or Important findings. Two Minors are fixed
  (0b58bed9a). The third, missing node coverage for the layout reads in
  `boardView`/`layoutY` and the clamp branch of `onScroll`, is left to the
  harness.

Forward (261113-feat-ws-dashboard-iframe-shell): the shell's hidden/low-rate
message for a session frame should set the state that `pageHidden()`
(dashboard.js, beside `hiddenRegions`) reads. Its "shown" message should run
`showRegions()` as `visibilitychange` does.

### Phase 2: rise hold, release, batching, guards

Hold map + `order()` override (decisions 1-3, 5). Release (a) consumes the
Phase 1 visibility observer (`wbHistory.watch` with `onOut`; this phase
builds no observer of its own), plus deferral on selection/focus/hover.
Batch release. Viewing-the-board conditions (column shown, no maximize).
The hand-move interplay. Hidden-page behaviour for holds (decision 9).

Verification:
- node tests for the pure parts:
  - the placement with holds: a card above T, pins atop vs the pinned
    column, two topics updated in the same swap, a re-update keeping
    `hold.at`;
  - the start decision table: visible / destination visible / pinned /
    column hidden / maximized / `pageHidden()`;
  - hold lifecycle: a held topic deleted from the board drops its hold;
  - batching: two holds meeting a release condition in one report yield
    one release batch.
- `scripts/board-headless.mjs` scenarios:
  - A visible topic updates -> it stays, its screen y unchanged. Scroll it
    out -> it is at the head when scrolled back, and the visible topic did
    not shift at release.
  - A text selection inside T defers the release until the selection
    clears.
  - Batch release (decision 5): two held topics leave view in one scroll
    and release in ONE settle with ONE keep session. The harness counts
    `WsCards.settle` calls and the sessions `wbHistory.keep` starts.
  - Hidden tab (decision 9): with the tab emulated hidden (`document.hidden`
    overridden plus a `visibilitychange` dispatch, or CDP), an update to
    the topic being read is held in `hiddenRegions`. On show it lands and
    the topic holds.
  - Deferred focusout swap (decision 9): an update arriving while an answer
    input in the board is focused lands on blur with no motion, and still
    holds the visible topic with compensation.

### Result (0520c1301) - 2026-11-14

- **VERIFIED:** Phase 2 lands through `308f6c5ce`, `6369d1ecd`,
  `7f9d99736`, `63ea035ea`, `4d317c875`, `0520c1301`, and `6ae3b64d8`.
  Holds live only in cards.js's separate Map, enter through weave/order,
  retain their original placement on re-update, and lapse when no longer
  served or when explicit hand movement/pinning owns placement. Drop
  boundaries use held placement, not the topic's updated server time.
- **VERIFIED:** Starts use synchronous pre-morph overlap and natural-order
  destination landmarks. Observer reports drive one queued release batch,
  with selection/focus/hover, hidden-page, hidden-column, maximize, edit and
  drag guards. Show discards hidden reports and resubscribes for fresh ones.
  Releases restore frame heights and compensate around non-released readers.
- **VERIFIED:** Retry fixed the broad `[data-max]` guard: the ordinary session
  label carries that attribute as a text limit. The three board guards now
  query `WsCards.maximized()`, which owns card/topic/panel state. Opening a
  sheet also ends a previously running board keep before its layout changes.
- **VERIFIED:** The observer harness now waits on its own subscription's
  visible `onChange`, not globally cached `seen()`. A deterministic Node
  regression preserves the exactly-once `onOut` contract.
- **VERIFIED:** Lite review of `2d46f8c1d..173b13826` reported two Critical
  findings, both fixed in `0520c1301`: release could discard closed pages
  loaded after the last weave, and manual moves used/retained obsolete hold
  placement. `WsCards.closedPage(control, page)` synchronizes the release
  base at loadClosed's replacement boundary; nested pages retain their live
  tree. Node tests cover both findings, including one put per released
  topic. The new `hold-page` browser regression performs the real fetch
  after a hold, with no intervening swap. No re-review under lite allocation.
- **VERIFIED:** Real closed-board markup exposed whitespace between topics.
  `order()` now ignores text/comments as placement boundaries. Browser rise
  tests assert the logical topic order too, so scroll compensation cannot
  mask a hold seated in the wrong slot.

Verification (final tree `6ae3b64d8`):
- **VERIFIED:** `cd agents-plugin-tool && go test ./internal/wsdashboard/
  ./internal/wswhiteboard/ -count=1 -timeout=5m` passes (129.144 s and
  20.679 s). This includes hold placement/start/lifecycle/batching, manual
  movement, visibility/keep, maximize, closed-route and shell-hidden cases.
- **VERIFIED:** `node --test scripts/board-headless.test.mjs` passes 4 tests;
  JS syntax checks and `git diff --check` pass.
- **VERIFIED:** `node scripts/board-headless.mjs <scenario> --url <page>`
  passes for `keep`, `observer`, `hold`, `hold-selection`, `hold-batch`,
  `hold-hidden`, `hold-blur`, `hold-page`, and `hold-maximize` on both
  adapter (`#bcol`) and board-only (document) pages. Final rise/release/
  hidden/blur drift is 0 px; keep's worst drift is 0.45 px through both
  swaps and a frame growing 300 px 1 s later. Releases use one batch,
  one public settle and one new keep session; observer exits fire once.
  Maximizing during a keep ends it, and a subsequent late frame height
  causes no compensation calls or scrollTop writes.
- **VERIFIED:** Only isolated `node scripts/board-headless.mjs serve`
  instances were used; both were stopped. No shared daemon restart,
  replacement, merge or push occurred.
- **VERIFIED omitted:** WebKit, browser card/panel maximize variants and
  browser execution without Element.moveBefore were not run; Node covers
  all maximize kinds and insertBefore placement. Phase 4, including its
  unresolved at-top policy and all indicator/i18n work, remains untouched.

### Phase 3: closing hold

Decision 6. A visible topic closing stays folded in place, then moves to the
closed section once out of view. Reopen while held. Regression run of the
closed-page tests (`board_close_fold_test.go`, `closed_route_test.go`) and
the closed-page reconciliation with pages loaded (closed-more clicked once).

Verification:
- `scripts/board-headless.mjs` with the closed pages expanded: close a
  visible topic -> it folds in place. Scroll it out -> it heads the closed
  section. No topic shows twice or drops out between the capped section and
  the pages, and the `data-closed-next` count is unchanged versus the
  no-hold path.
- Reopen while held (decision 3): a held-closing topic that the server
  reopens drops its close hold, renders open again, and is evaluated as a
  rise candidate: it holds when still in view with its destination out of
  view, otherwise it moves now. A node test covers the decision. A harness
  scenario covers the in-view case.
- Hold lifecycle (decision 3): a node test that a held-closing topic pushed
  past the closed-topic cap by later closes drops its hold, with no
  duplicate and no missing topic between the capped section and the pages.

### Result (0520c1301) - 2026-11-14

- **VERIFIED:** `e8b32ec48` and `0520c1301` implement closing holds through
  the same ephemeral weave placement. A visible closing topic takes the
  server's folded rendering at its last open-flow time, and releases to
  the server closed section. Re-updates (including a held rise closing)
  retain the original time. Reopen lapses the close hold, then evaluates a
  new rise against the current synchronous geometry. Missing/past-cap
  topics lose their hold without changing fetched-page contents or counts.
- **VERIFIED:** Keep settlement re-anchors the running session when a held
  close replaces its section; keeping the first entry record alone had
  left its session pointing at the disconnected predecessor.
- **VERIFIED:** The first closing browser run exposed a separate history
  snapshot overriding forgetOpen: the body folded but topic-stream reopened.
  Morph now resets the closing topic's saved history disclosure fields before
  restoration, while preserving its loaded window/position and other topics.
  The next run exposed the whitespace placement defect recorded in Phase 2.
  Both were diagnosed independently and fixed before the final passing run.
- **VERIFIED:** `173b13826` adds renderer-derived closed fixtures through
  `serve --closed 65`, plus `hold-close` and `hold-reopen`. The scenarios
  click real closed-more once, assert folded rendering and original logical
  slot/screen y, retain topic identities and cursor counts, and compare a
  held close's released result with an independent no-hold close.

Verification (final tree `6ae3b64d8`):
- **VERIFIED:** The full dashboard/whiteboard Go command in Phase 2 passes,
  including `board_close_fold_test.go`, `closed_route_test.go`, new close/
  re-update/reopen decision cases, and past-cap hold eviction. New review
  regressions additionally preserve root/nested pages fetched between weave
  and release, with one put per released topic.
- **VERIFIED:** `node scripts/board-headless.mjs hold-close --url <page>`
  and `hold-reopen --url <page>` pass on both isolated page kinds with
  expanded closed pages. Close/reopen/release drift is 0 px. No duplicate or
  missing topic occurs; data-closed-next is 61 after close (equal to the
  no-hold control), and returns to 60 on reopen. Reopen creates a fresh
  rising hold at the old placement. Each observer release is one settle
  with one new keep session.
- **VERIFIED omitted:** Same browser/platform limitations as Phase 2. No
  Phase 4 work or ticket closure: the existing owner-decision block remains.

### Phase 4: keep everywhere, revised hold start/release, and indicator

Stack after `fix/pill-count-churn`, which counts pending topics from data
and stops mount churn on a static viewport. Do not restore count-from-DOM.

Implementation baseline after merge `60172600` (2026-11-14):

- `dashboard.js` `topicResized` skips active keeps and writes band-size
  compensation (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.js#L3920-L3931`);
  `stream.js`'s keep `apply` independently writes anchor correction
  (`agents-plugin-tool/internal/wswhiteboard/assets/stream.js#L514-L519`). This is the current two-path
  implementation, not evidence that Decision 4's single-writer target has
  landed. The performance ticket's Phase 2 Result records this division.
- The retained `keep` browser run failed after user scroll: `scrollTop`
  changed `2916 -> 3172`, with script writes `28 -> 29`. Phase 4 owns the
  no-user-ended-restart guard. The exact writing callback was not traced;
  unchanged-parent browser outcomes are unknown. Merge record `60172600`
  preserves the failed run, its independent review and evidence locations.
- The retained `history-cards` run failed at its initial exact-640px
  assertion with a 659px clip/max-height. Later paging, anchoring,
  late-height and pinned-column checks were unreached. The assertion and
  entry-boundary snap path are inherited from the incoming parent; the
  precise extra 19px cause is untraced. This separate verification gap
  remains open, without attribution to the concurrent panel-count/history-fit
  correction. Neither failed run is green or closed by the base merge
  (`scripts/board-headless.mjs#L2384-L2391`;
  `agents-plugin-tool/internal/wswhiteboard/assets/stream.js#L28-L71`;
  merge record `60172600`).

- Apply revised Decision 2 to the Phase 2 hold-start code: remove the
  destination-in-view exemption for a visible rise, and hold an insertion
  into or removal from the visible region between visible cards below the
  keep anchor when it would shift them. Keep applies at the top too (629):
  a head insertion goes above the view and compensation keeps the visible
  cards still. No hidden insertion holds for new topics ((621)/(632)
  dropped).
- Auto-apply held changes through the existing release (a) observer path
  only when every involved card is fully off-screen: the held topic and
  the cards around its destination slot that the move would shift. Keep
  selection, focus-within, hover, pageHidden and overview deferrals. A
  hand scroll to the top only clears N and flashes counted topics in view;
  it releases no holds. The badge click alone explicitly releases all.
- Measure visibility below the sticky toolbar and sticky heads, counting
  partially visible cards as visible and header-covered cards as off-screen.
  Defer board swaps, observer-driven hold releases, and late-frame keep
  restarts while the scroller is scrolling (trackpad/inertial momentum; a
  scroll event within about 120 ms) and run them once quiet (decision 4's
  momentum guard); a late frame height never restarts a session a user
  scroll ended.
- Reconcile the current `topicResized` band-compensation path and shared
  keep helper's direct anchor-correction path to implement Decision 4's
  approved single-writer target. Route all compensation requests, including
  keep-helper requests, through `topicResized`; do not assume the current
  active-keep exclusion already supplies this property. Preserve the shared
  helper/scroller contracts and the board scroller's `overflow-anchor: none`.
  No new helper interface or alternative writer mechanism is selected here.
- Fix load-time `watchBoard`: call it after `window.wbForm()`, as
  performance Phase 2's load-time band pass does, instead of leaving the
  initial call a no-op.
- Build Decision 7's accent, "moved ↑"/"closed" tags, one nudge, and the
  back-to-top badge: idle ↑, pending "Board updated · N", capsule sway,
  reduced motion, and the click behaviour (622). The click ends any keep
  session, releases every hold in one settle, scrolls to top 0, flashes,
  and clears N. No apply button or `js.board.hold.apply` key.
- Add `js.board.hold.pill`, `js.board.hold.pill.title`,
  `js.board.hold.moved` and `js.board.hold.closed` in all 11 i18n tables.

Verification:
- `go test ./internal/wsi18n/...` passes. `keys_test.go` checks that every
  table holds every English key.
- Node regressions cover the revised hold-start table, all-involved-cards
  release gate and deferrals, sticky-header visibility, deferred momentum
  correction through one writer, and initial `watchBoard` subscription
  after `window.wbForm()`. Verify that keep-helper corrections and band-size
  corrections use the same writer without duplicate scroll writes, while
  retaining the existing keep session/re-anchoring/scroller contract.
- Re-run the retained `keep` cancellation case on adapter and document
  scrollers: a user-ended session is not restarted by a late frame height,
  and no compensation write follows that cancellation. Record actual
  callback/write evidence rather than closing the failed baseline by
  inference. Report the separate retained history verification gap and any
  unreached checks accurately; this premise correction resolves neither.
- `scripts/board-headless.mjs` cases on adapter and document scrollers:
  - With no update, the badge is hidden at `scrollTop` 0 and shows its idle
    form after scrolling down.
  - At the top, a head insertion keeps visible cards' screen offsets within
    1 px, compensates down by the inserted height, and shows the pending
    badge. Repeat for an off-screen topic rising to the head.
  - A visible topic rising to an in-view destination holds. It auto-applies
    after the user scrolls it and all affected destination cards fully
    off-screen, without shifting the cards still in view.
  - An insertion between visible cards holds rather than shifting them;
    removal below the anchor obeys the same rule. A partial card blocks
    release; a card covered only by the sticky header does not.
  - A hand scroll to the top clears N and flashes counted topics in view
    without moving a held visible card or releasing its hold. It can still
    auto-apply once every involved card is off-screen.
  - An update while scrolled down switches to the pending form. N counts
    distinct changed topics from data: "Board updated" alone at N = 1 and
    "Board updated · 2" at N = 2, independent of mounted nodes.
  - A badge click with two holds releases both in one settle, ends any
    keep session, lands at `scrollTop` 0 with the newest update first,
    flashes the landed topics, and clears N. Late frame heights and swaps
    during the to-top scroll do not start a keep session.
  - A swap, an observer-driven release, and a late frame height arriving
    during continuous scrolling run only after about 120 ms without a
    scroll event, and no compensation write happens while scrolling.
  - A static viewport shows zero mount churn and a stable pending count.
  - With reduced motion emulated, the pending badge and nudge have no
    animation, the click scroll is instant, and compensation still runs.
- Side-by-side LOOK check of result captures against both approved
  references: the badge against
  `ai-docs/tickets/assets/261113-feat-ws-dashboard-board-reorder-hold/board-totop-badge-mockup-v2.html`
  (idle, pending N = 1, pending N >= 2, the sway, the click result), and
  the accent, tags and nudge against
  `ai-docs/tickets/assets/261113-feat-ws-dashboard-board-reorder-hold/reorder-hold-mockup-v2.html`.
  Where the mockup's top behaviour (no badge at the top, its `atTop()` send
  path) differs, (629) wins. For other differences (hover deferral,
  quiescence-ended compensation, slide on release, no reopen / maximize /
  hidden-column cases), the Decisions win.
- `scripts/board-headless.mjs` screenshots at 1440 px and 700 px widths,
  light and dark, with one and two holds and with reduced motion emulated.

## Blocked (2026-11-14)

- **Stop (f): non-convergence.** Phase 4 is incomplete and not accepted.
  Production, harness and tests are frozen at
  `1afb2c1393bc3010b8b7b354b6ed3f8e4d0b561d` on
  `impl/develop/perm-unlit-icon`; this block records status only, not a retry
  or a phase Result. Wait for MAIN's reserved next step; no renewed repair
  authorization has been relayed.
- **VERIFIED browser failure:** after native wheel scrolling ended keep, an
  actual private `topicResized` timer wrote `#bcol` from 4025 to 4004
  (requested 4003.765625; script writes 8 to 9). Keep remained ended; the
  cause of that post-cancellation write and any restart attribution remain
  unproven. Setter stacks and ResizeObserver records are preserved under
  `/tmp/board-p4-sanctuary/adapter/keep-corrected/keep-0-callbacks.json`.
- **Instrumentation did not converge:** the corrected helper run reported
  106.3 ms against its quiet-window assertion. A reused-document clock
  mismatch is **INFERRED**, not established. Undefined-`scrollTop` page-error
  messages were emitted, but their error stacks were **NOT captured**.
- The remaining adapter/document browser matrix, pinned/standalone and
  first-watch/continuous-movement proof, requested product/reference captures
  and visual comparison, and independent lite review are incomplete. The
  retained history-cards 659 px versus exact-640 px failure remains unresolved
  and was not rerun; unchanged-parent browser outcomes remain unknown. No
  Phase 4 safety or timestamp-unblocking claim is made.
- **VERIFIED cleanup:** owned server parent 21454 and daemon 42174 were
  stopped; no owned fixture processes remained, and port 63956 refused
  connections. Evidence index:
  `/tmp/board-p4-sanctuary/index.json`; cleanup record:
  `/tmp/board-p4-sanctuary/cleanup-proof.json`.
- **Consent attribution correction:** the unchanged evidence index's
  `omitted` field says "user accepted stop(f)". That attribution is incorrect:
  the root acknowledged the stop only; no owner acceptance or renewed repair
  approval has been relayed. Preserve the original index as evidence, not as
  authorization. This ticket-only housekeeping does not authorize retries,
  new leaves, diagnosis, integration or runtime activation.

## Blocked after owner 694 one-round verification (2026-11-14)

This is a stopped partial outcome, not a Phase 4 Result, acceptance or renewed
repair authorization. All earlier phase plans and Results remain unchanged.

- **VERIFIED authority:** MAIN relayed owner (694) for one fresh-worker
  diagnosis/fix/test round from clean `dd3e67d5cc0d4ade771cf0ef5ecb6aa7bf65f9d1`
  on `impl/develop/perm-unlit-icon`. This superseded the preceding historical
  Blocked section's execution hold only for that round. The unchanged plan
  is `ai-docs/.plans/2026-11/14-2042-reorder-hold-694-one-round.md`
  (SHA-256 `514514e39f4452df700c3a5b335fd4298e781011c58daeb923f9c5e515de2959`).
- **VERIFIED diagnosis:** native ResizeObserver supplies `(entries, observer)`;
  the directly registered `topicResized(list, request)` mistook that observer
  for an internal request and dereferenced an undefined scroller. Native-shaped
  deterministic delivery reproduced the retained undefined-`scrollTop` error.
  Separately, consuming `wbKeep` before the first-height observer delivery and
  replacing its lifetime object with `true` during mount/unmount lost user
  cancellation ownership. Regressions reproduced both identity losses and a
  cancelled first height escaping through a deferred band write (`1120`
  rather than unchanged `1070`). Evidence: `/tmp/board-p4-694/diagnostic-tests.log`
  and `/tmp/board-p4-694/native-callback-baseline.log`.
- **VERIFIED candidate:** `32a27c0b9d58fd13fcbf9f8268201fa61d836acc` wraps
  native resize delivery, preserves lifetime identity through mount/unmount,
  and passes that lifetime to the pending first-height marker before consuming
  `wbKeep`. It retains one private writer and existing helper signatures.
  Harness evidence uses the live document/clock, retains page-error stacks,
  and grows the frame its cancellation swap actually brought. No threshold
  was relaxed. The candidate and assigned immutable plan are committed.
- **VERIFIED single verification pass:**
  `cd agents-plugin-tool && go test ./internal/wsdashboard/ ./internal/wswhiteboard/
  ./internal/wsi18n/... -count=1 -timeout=5m` returned **exit 1**. Complete
  stdout/stderr was read at `/tmp/board-p4-694/candidate-go-tests.log`:
  dashboard FAIL (231.268 s), whiteboard PASS (75.788 s), i18n PASS (11.352 s).
  The exact dashboard failures are:
  - `TestDevAssetsIDFollowsTheServedFiles` (3.67 s), `assets_id_test.go:104`:
    GET `http://127.0.0.1:64516/s/livesession?frame=1` exceeded its client
    timeout awaiting headers. **INFERRED only:** host contention may have
    contributed; no matched parent run establishes its cause.
  - `TestBoardKeepWiring` (0.00 s), `board_keep_test.go:51`:
    "a swapped-in frame's late height is not compensated". **VERIFIED:**
    the unchanged exact-string assertion requires immediate
    `if (kept) f.wbKeep = false;`; the candidate deliberately inserts lifetime
    transfer at that boundary. The behavioral batch/native/cancellation cases
    did not fail in this run. No stale-test correction or rerun was attempted.
- **VERIFIED other completed checks:**
  `go build -o /tmp/board-p4-694/ws-mcp-candidate ./cmd/ws-mcp` returned exit 0
  (`candidate-build.log`, empty stdout/stderr); `node --test
  scripts/board-headless.test.mjs` passed 6/6 (`candidate-node-tests.log`).
  Syntax checks of both harness files, dashboard.js and stream.js, plus
  `git diff --check`, returned exit 0 (`candidate-syntax.log`). These partial
  passes do not turn the full-suite exit 1 into acceptance.
- **VERIFIED throttle and inventory:** MAIN's 11:51 load throttle prohibits new
  heavy verification until a single explicit slot grant. No browser was
  launched, no follow-on build/test or matched baseline was started after
  the boundary, and there were no child agents at the 11:56:34 UTC snapshot.
  The already-running fixture finished seeding: parent PID 32136 and isolated
  daemon PID 45845 were sleeping at 0.0% CPU, with total CPU times 0.52 s and
  0.88 s; the daemon had no children. Port 65483 and retained temp directory
  `board-headless-JxGGa7` are recorded in `/tmp/board-p4-694/server.log`.
  They were left idle, not stopped, because MAIN explicitly prohibited daemon
  actions; ownership is retained for subsequent authorized cleanup. No owned
  build/test/browser command remained in flight. Independent lite review is
  read-only and pending when this immutable outcome is committed.
- **VERIFIED unfinished:** no browser claim, screenshots or visual comparison
  was produced in this round. All prior browser/matrix/pinned/standalone gaps,
  the retained history-cards exact-640/659 gap, and Decision 11's confirmed
  Apply updates UI remain unfinished. The previous sanctuary artifacts are
  unchanged. No main checkout movement, merge, release, push, installer or
  shared-runtime change occurred. Lead owns integration only after EXEC2's
  explicit (649) merged hash. This failed round stops without another repair.
