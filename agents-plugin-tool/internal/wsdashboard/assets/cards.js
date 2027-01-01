(function () {
  // The board card framework (window.WsCards): cards the page itself puts in
  // the board column, among the board's topics. The framework owns what
  // every card kind shares: the header's pin, fold, raise, maximize, and close
  // buttons, the body's base height and its drag handle, the maximize sheet
  // with Escape (which also draws a topic or a topic's panel large), where
  // a card stands in the board flow, and the record of
  // all of that in browser storage. A kind supplies the header's content,
  // its own header actions, the body, the folded content, and its
  // lifecycle, and never places or sizes a card itself.
  //
  // A kind registers before the page mounts the framework:
  //
  //   WsCards.register(name, {
  //     base: 260,            // the body's base height in px, or a function
  //                           // of the card that returns it (optional)
  //     open(card) {},        // build card.body, call card.title(...)
  //     closing(card, opener) {}, // the close button was pressed: false
  //                           // (or a promise for false) keeps the card,
  //                           // and the kind may close it later
  //                           // (optional)
  //     removed(card) {},     // the user closed the card, before close and
  //                           // even if it never opened; page teardown
  //                           // does not call it (optional)
  //     close(card) {},       // the card is going away (optional)
  //     folded(card) {},      // a node shown under a folded header, or null (optional)
  //     sized(card) {},       // the body's size changed (optional)
  //     pinned(card) {},      // the card was pinned or unpinned (optional)
  //   })
  //
  // and works through the card it is handed: card.data (the kind's own
  // record, kept in storage: plain JSON), card.body, card.title, card.actions,
  // card.save, card.bump, card.show, card.fold, card.close, card.pinned, and
  // card.paint (draws the view state again: a kind whose base height
  // changed calls it).
  //
  // The board's topics take part in the same placement as the cards. A
  // topic is the board's own node (the whiteboard's section, never rebuilt
  // here); the framework adds a pin button to its title bar, and a topic is
  // pinned, unpinned, and dragged like a card. Only a topic pinned or moved
  // by hand has a record.
  //
  // Placement is one rule for cards and topics. Pinned (docked) ones stand
  // in the paged docking gallery (#bgal, built here): a sequence of pages,
  // each a split tree of panes (the model, page order and which page shows
  // are WsGallery's, gallery.js), with a trailing empty page (+) and a dot
  // rail. In the wide view the page shows it as a column beside the board;
  // in the narrow view the Main Board is Page 0 of the same rail and the
  // gallery overlays the board's column (opt.mode, opt.layout). A unit's
  // pinned is its flat pin order (WsGallery.ordinals), 0 when not docked.
  // An unpinned card enters at the head of the unpinned flow when it opens
  // (bump counts as an open); after that it only moves down, as a topic
  // created or reopened after the card opened stands above it. A card's open
  // time is kept with its view state, so a reload puts it back where it stood
  // among the topics. Topics otherwise keep the board's own order. Dragging a
  // header moves a card or a topic: onto a rail dot it docks (+: a new
  // page; a page's dot: below what that page holds; the narrow view's home
  // dot: undocks), onto a pane of the page shown it docks at that pane's
  // zone (an edge splits the pane; the center, offered to a docked pane
  // only, swaps the two), into the board's open flow a docked one undocks as
  // its unpin button does, wherever it is dropped, and one already in the
  // flow stays put. WsCards.move stands a card or a topic between two
  // neighbours (a time between theirs). A topic so moved by
  // hand keeps that time through ordinary updates, until the topic itself
  // closes, reopens, gets its first durable entry or leaves the board; a closed
  // topic stands only in the closed section or the gallery. A docked topic
  // keeps its pane when it updates or closes, and the page keeps its last
  // node when the board stops serving it (past the closed-topic cap); after
  // a reload such a topic is fetched through the closed route (opt.closed),
  // and one the store no longer holds leaves the gallery.
  //
  // A card's node is never moved by a board update: the board morph weaves
  // the cards into the nodes it wants (weave) and settles the board around
  // them (settle), so a frame or a video in a card keeps running. Only the
  // card the user docks, undocks, or reopens moves, and where the browser
  // has Element.moveBefore even that move keeps the card's state. Switching
  // pages moves nothing: inactive pages stay mounted, translated out of the
  // gallery's clipped viewport.
  var doc = document, G = window.WsGallery;
  var BASE = 260, MIN = 72, STEP = 24, PINW_MIN = 280, BOARDW_MIN = 400, CONVW_MIN = 320, SPLITB_MIN = 360;
  var BGAL_W_KEY = "ws.dashboard.bgal.w";
  var BGAL_W_DEF = 540, BGAL_W_MIN = 350;
  // A press drags past SLOP px; a touch drags after holding HOLD ms (the
  // session rail's drag thresholds), and EDGE px from a list's edge scrolls it.
  var SLOP = 5, HOLD = 380, EDGE = 28;
  var kinds = {}, cards = [], topics = {}, board = null, opt = null, maxed = null, scrim = null, seq = 0;
  // gal is the gallery's model (WsGallery), lay the layout the page shows
  // it in (WsGallery.layout; null before mount). galEl is the gallery's
  // element: a width handle, the dot rail (railEl, its dots in dotsEl) and
  // the clipped viewport (viewEl) holding one slide per user page (pageEls by
  // page id), the + page (plusEl), and fixed system pages (sysPageEls by id);
  // panes (paneEls by reference) and splits (splitEls by page id and path,
  // their dividers divEls) are kept so a unit's node keeps its pane. bgalW is
  // the gallery's global stored width (>= 350px, --bgal-w), convow the
  // conversation's beside the board (0: the stylesheet's).
  var gal = null, lay = null, galEl = null, railEl = null, dotsEl = null, viewEl = null, plusEl = null;
  var launchUI = null;
  // openN counts the cards opened (a card keeps its number); openTick is the
  // token of the synchronous run that opened the latest one (see WsCards.fresh).
  var openN = 0, openTick = null;
  var sepEl = null, sysGroupEl = null, sysPageEls = {}, galListeners = [];
  var pageEls = {}, paneEls = {}, splitEls = {}, divEls = {}, dotEls = {}, dotWrapEls = {}, boardRailNav = null, rg = null, railMoved = false, resizeBound = false;
  var bgalW = BGAL_W_DEF, bgalRaf = 0, convow = 0, convoWanted = 0, convoFreeze = 0, edgeDragging = false, pendingSyncPrefs = false;
  var toolbar = null, overviewOn = false;
  var stateFilter = "open", stateUI = null;
  var toolbarFit = { width: 0, actsWidth: 0, contentSig: "", probing: false, modes: ["", "compact", "dropdown", "tight"] };
  var filterValues = ["all", "asks", "open", "researching", "discussing", "waiting", "implementing", "awaiting-confirmation", "closed", "cards", "tickets"];
  var metaFilterValues = ["all", "asks", "open", "closed", "cards", "tickets"];
  var pipelineFilterValues = ["researching", "discussing", "waiting", "implementing", "awaiting-confirmation"];

  function licon(name) { return '<svg class="li" aria-hidden="true"><use href="#l-' + name + '"/></svg>'; }
  function mk(tag, cls, text) {
    var e = doc.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }
  function ibtn(cls, icon, title) {
    var b = mk("button", "ibtn" + (cls ? " " + cls : ""));
    b.type = "button";
    b.innerHTML = licon(icon);
    b.title = title;
    b.setAttribute("aria-label", title);
    return b;
  }
  function isCard(n) { return !!n && n.nodeType === 1 && n.hasAttribute("data-card"); }
  // The toolbar is infrastructure, not a card, flow peer, or storage record.
  function fixedNode(n) { return isCard(n) || (!!toolbar && n === toolbar); }
