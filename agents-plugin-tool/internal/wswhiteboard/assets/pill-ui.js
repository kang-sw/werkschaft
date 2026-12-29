  // The dashboard owns the document title; report the still-open total to
  // its hook when one is installed. Held items leave the open total.
  function retitle() {
    var n = items.filter(function (el) { return !answered(el) && !held(el); }).length;
    if (window.wbTitleCount) window.wbTitleCount(n);
    notifyBulkHold();
  }

  // Two zero-height sticky wrappers, first and last in the host, carry the
  // pills so showing one never moves the board. A pill is a card-coloured
  // capsule holding the edge's arrow and one button per state, in the order
  // open, held, answered, noted; show() fills their counts and hides an empty
  // one. The buttons are built once, so a redraw never drops a focused one.
  var KINDS = ["open", "held", "ans", "nt"];
  function segLabel(k) {
    return k === "open" ? wsT("js.pill.open")
      : k === "held" ? wsT("js.pill.held")
      : k === "ans" ? wsT("js.pill.answered")
      : wsT("js.pill.noted");
  }
  function segTitle(edge, k) {
    if (edge === "top") {
      return k === "open" ? wsT("js.pill.up")
        : k === "held" ? wsT("js.pill.upheld")
        : k === "ans" ? wsT("js.pill.upanswered")
        : wsT("js.pill.upnoted");
    }
    return k === "open" ? wsT("js.pill.down")
      : k === "held" ? wsT("js.pill.downheld")
      : k === "ans" ? wsT("js.pill.downanswered")
      : wsT("js.pill.downnoted");
  }
  var unread = null, unreadLabel = null, unreadDivider = null, botArrow = null, botHasQuestions = false;
  function wrapper(edge) {
    // Edge modifiers must not share the page header's bare .top class.
    var modifier = edge === "top" ? "wb-oq-top" : "wb-oq-bot";
    var w = host.querySelector(".oq-wrap." + modifier);
    if (!w) {
      w = d.createElement("div");
      w.className = "oq-wrap " + modifier;
      var p = d.createElement("div");
      p.className = "oq-pill";
      p.hidden = true;
      var arr = d.createElement(edge === "top" ? "button" : "span");
      arr.className = "oq-arr";
      if (edge === "top") {
        arr.type = "button";
        arr.title = wsT("js.board.hold.pill.title");
        arr.setAttribute("aria-label", arr.title);
      } else arr.setAttribute("aria-hidden", "true");
      arr.textContent = edge === "top" ? "↑" : "↓";
      if (edge === "top") arr.innerHTML = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 19V5M5 12l7-7 7 7"/></svg>';
      if (edge === "bot") {
        var unreadBtn = d.createElement("button");
        unreadBtn.type = "button";
        unreadBtn.className = "oq-unread";
        unreadBtn.title = wsT("js.convo.jump.bottom");
        unreadBtn.hidden = true;
        var uarr = d.createElement("span");
        uarr.className = "oq-unread-arr";
        uarr.setAttribute("aria-hidden", "true");
        uarr.textContent = "↓";
        unreadLabel = d.createElement("span");
        unreadLabel.className = "oq-unread-label";
        unreadBtn.appendChild(uarr);
        unreadBtn.appendChild(unreadLabel);
        unreadBtn.onclick = function () { if (st.tail) st.tail(); };
        p.appendChild(unreadBtn);
        unreadDivider = d.createElement("span");
        unreadDivider.className = "oq-div";
        unreadDivider.hidden = true;
        unreadDivider.setAttribute("aria-hidden", "true");
        p.appendChild(unreadDivider);
        unread = unreadBtn;
        botArrow = arr;
      }
      p.appendChild(arr);
      if (edge === "top") {
        var updates = d.createElement("button");
        updates.type = "button";
        updates.className = "oq-updates";
        updates.hidden = true;
        updates.title = arr.title;
        p.appendChild(updates);
        var pull = d.createElement("button");
        pull.type = "button";
        pull.className = "oq-pull";
        pull.hidden = true;
        pull.title = wsT("js.board.hold.pull");
        pull.setAttribute("aria-label", pull.title);
        pull.innerHTML = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 4v11M7 11l5 5 5-5M5 20h14"/></svg>';
        p.appendChild(pull);
      }
      KINDS.forEach(function (k) {
        var b = d.createElement("button");
        b.type = "button";
        b.className = "oq-seg " + (k === "held" ? "wb-oq-held" : k);
        b.setAttribute("data-k", k);
        b.hidden = true;
        var label = d.createElement("span");
        label.textContent = segLabel(k);
        var n = d.createElement("span");
        n.className = "n";
        b.appendChild(label);
        b.appendChild(n);
        b.title = segTitle(edge, k);
        p.appendChild(b);
      });
      w.appendChild(p);
      if (edge === "top") host.insertBefore(w, host.firstChild); else host.appendChild(w);
    }
    return w;
  }
  var wraps = { top: wrapper("top"), bot: wrapper("bot") };
  var pills = { top: wraps.top.firstChild, bot: wraps.bot.firstChild };
  var target = { top: {}, bot: {} };

  // The new-arrival segment shares the bottom capsule with the question
  // segments. The viewport publishes a scalar, so a count change updates the
  // segment and capsule visibility without reading layout, then schedules one
  // redraw so the capsule width and segment counts reconcile together.
  function syncUnread() {
    if (!unread) return;
    var on = st.unread > 0;
    if (unread.hidden !== !on) unread.hidden = !on;
    if (on) {
      var label = wsT("js.pill.unread_arrivals", st.unread);
      if (unreadLabel.textContent !== label) unreadLabel.textContent = label;
      var aria = label + " · " + unread.title;
      if (unread.getAttribute("aria-label") !== aria) unread.setAttribute("aria-label", aria);
    }
    var separated = on && botHasQuestions;
    if (unreadDivider.hidden !== !separated) unreadDivider.hidden = !separated;
    if (botArrow && botArrow.hidden !== on) botArrow.hidden = on;
  }
  st.showUnread = function () {
    syncUnread();
    var hide = !botHasQuestions && !(st.unread > 0);
    if (pills.bot.hidden !== hide) pills.bot.hidden = hide;
    redrawSoon();
  };
  st.showUnread();
  function clearUnread() {
    if (unread) unread.onclick = null;
    st.showUnread = null;
    st.unread = 0;
  }

  // The host is the scroll root when it scrolls on its own (the dashboard's
  // board column); otherwise the window scrolls.
  var setupRedraw = null;
  function redrawSoon() { if (setupRedraw) setupRedraw(); }
  var setupCancelled = false;
  st.off = function () {
    setupCancelled = true;
    clearUnread();
    [wraps.top, wraps.bot].forEach(function (w) { if (w.parentNode) w.parentNode.removeChild(w); });
  };
  function setup() {
    if (setupCancelled) return;
  var root = /auto|scroll/.test(getComputedStyle(host).overflowY) ? host : null;
  // Observers only invalidate the display; they are not the pending-item
  // inventory. Their reports can describe layout before a frame height (or
  // a scroll compensation) landed. Mixing that snapshot with current topic
  // rects made static counts depend on observer delivery order.
  var positions = new Set();
  function rebuildPositions() {
    positions.clear();
    items.forEach(function (el) { positions.add(el.closest("section.topic") || el); });
  }
  rebuildPositions();

  // list is ordered top to bottom; the nearest item at the top edge is the
  // last one, at the bottom edge the first. Each segment jumps to the nearest
  // item of its own state: still open, locally held, answered, or answered
  // with a note (noted items are a subset of the answered ones).
  function atTop() { return (root ? root.scrollTop : window.scrollY) <= 4; }
  function show(edge, list, width, home, goal) {
    var p = pills[edge], pending = edge === "top" && st.pending > 0;
    if (edge === "bot") botHasQuestions = list.length > 0;
    var unreadOn = edge === "bot" && st.unread > 0;
    // The top capsule has nothing to offer at the very top with no board
    // update pending (no item above either); a latched change keeps it.
    var hide = edge === "top" ? !pending && !list.length && home : !list.length && !unreadOn;
    var label = pending ? wsT("js.board.hold.pill") + " " + st.pending : "";
    var groups = { open: [], held: [], ans: [], nt: [] };
    list.forEach(function (el) {
      if (answered(el)) {
        groups.ans.push(el);
        if (noted(el)) groups.nt.push(el);
        return;
      }
      if (held(el)) { groups.held.push(el); return; }
      groups.open.push(el);
    });
    target[edge] = {};
    KINDS.forEach(function (k) { var g = groups[k]; if (g.length) target[edge][k] = edge === "top" ? g[g.length - 1] : g[0]; });
    var shape = [hide, label, edge === "bot" && st.unread > 0 ? st.unread : 0, groups.open.length, groups.held.length, groups.ans.length, groups.nt.length].join("|");
    if (shape === p.wbShape) {
      // The invisible copy supplies the new intrinsic width while the real
      // capsule still presents its old width. Both were read before writes.
      if (p.wbMeasure) {
        p.wbMeasure.parentNode.removeChild(p.wbMeasure);
        p.wbMeasure = null;
        p.style.width = "";
        p.style.overflow = "";
        var from = p.wbFrom;
        if (from && goal && Math.round(from) !== Math.round(goal)) {
          // The separate CSS translate keeps the intrinsic box centered.
          // Scale only its painted width so scroll reads see stable layout.
          p.wbGrow = p.animate([{ transform: "scaleX(" + (from / goal) + ")" }, { transform: "scaleX(1)" }],
            { duration: 420, easing: "cubic-bezier(.34,1.56,.64,1)" });
          // Anchor to this paint even when compositor startup takes a frame.
          p.wbGrow.startTime = d.timeline.currentTime;
        }
      }
      return;
    }
    if (p.hidden !== hide) p.hidden = hide;
    if (edge === "bot") syncUnread();
    p.classList.toggle("board-updated", !!pending);
    if (edge === "top") {
      var updates = p.querySelector(".oq-updates");
      if (updates.hidden !== !pending) updates.hidden = !pending;
      if (updates.textContent !== label) updates.textContent = label;
      var pull = p.querySelector(".oq-pull");
      if (pull.hidden !== !pending) pull.hidden = !pending;
    }
    Array.prototype.forEach.call(p.querySelectorAll(".oq-seg"), function (b) {
      var k = b.getAttribute("data-k"), g = groups[k] || [];
      if (b.hidden !== !g.length) b.hidden = !g.length;
      var count = b.querySelector(".n"), text = String(g.length), label = b.title + " (" + g.length + ")";
      if (count.textContent !== text) count.textContent = text;
      if (b.getAttribute("aria-label") !== label) b.setAttribute("aria-label", label);
    });
    // Measure the destination next frame, without flashing it before the
    // grow starts. Only the real capsule holds a width; the hidden copy is
    // intrinsic and cannot receive focus or duplicate accessible controls.
    if (p.wbGrow) { p.wbGrow.cancel(); p.wbGrow = null; }
    if (p.wbMeasure) p.wbMeasure.parentNode.removeChild(p.wbMeasure);
    p.wbMeasure = null;
    p.style.width = "";
    if (p.style.overflow) p.style.overflow = "";
    p.wbShape = shape;
    if (p.animate && width && !hide && !(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches)) {
      var copy = p.cloneNode(true);
      copy.style.visibility = "hidden";
      copy.style.animation = "none";
      copy.style.pointerEvents = "none";
      copy.setAttribute("aria-hidden", "true");
      copy.inert = true;
      wraps[edge].appendChild(copy);
      p.wbMeasure = copy; p.wbFrom = width;
      p.style.width = width + "px";
      p.style.overflow = "clip";
      redrawSoon();
    }
  }
  function pillWidth(p) {
    // A superseding shape starts from the visible size mid-animation.
    return p.wbGrow && p.wbGrow.playState === "running" ? p.getBoundingClientRect().width : p.offsetWidth;
  }
  // Avoid reading every far item's rect: an item in a topic wholly above
  // or below the view takes its side from the topic's rect, read once per
  // update, unless a closed fold hides it. Only an item in a topic crossing
  // the view reads its own rect.
  function update() {
    if (stopped) return;
    var rt = 0, rb = window.innerHeight, boardVisible = true;
    if (root) { var rr = root.getBoundingClientRect(); rt = rr.top; rb = rr.bottom; boardVisible = !!(rr.width || rr.height); }
    var freeInfo = (host.hasAttribute && host.hasAttribute("data-board-free") && window.WsBoardAnchor && window.WsBoardAnchor.windowInfo) ? window.WsBoardAnchor.windowInfo() : null;
    if (freeInfo && !freeInfo.active) freeInfo = null;
    var above = [], below = [], topics = new Map();
    items.forEach(function (el) {
      var topic = el.closest("section.topic");
      if (topic && topic.hasAttribute && topic.hasAttribute("data-wb-offwindow")) {
        if (!boardVisible || topic.hidden || topic.hasAttribute("data-state-filtered") || folded(el, topic)) return;
        if (freeInfo) {
          var idx = freeInfo.indexOf(topic);
          if (idx >= 0 && idx < freeInfo.start) above.push(el);
          else if (idx > freeInfo.end) below.push(el);
        }
        return;
      }
      var tr = topic && topics.get(topic);
      if (topic && !tr) { tr = topic.getBoundingClientRect(); topics.set(topic, tr); }
      if (tr && (tr.bottom <= rt || tr.top >= rb)) {
        if ((tr.width || tr.height) && !folded(el, topic)) (tr.bottom <= rt ? above : below).push(el);
        return;
      }
      var r = el.getBoundingClientRect();
      if (!r.width && !r.height) return; // not rendered, e.g. the board tab is hidden
      if (r.bottom > rt && r.top < rb) return; // currently in view
      (r.top < rt ? above : below).push(el);
    });
    // Read reply clearance before either capsule writes.
    var reply = host.querySelector(".reply"), replyHeight = reply ? reply.offsetHeight : 0;
    // An open-question jump bar (pill-pager.js) stuck at the bottom edge
    // lifts the pill above it. The pager's registry lists the live bars and
    // their stuck state, so a scroll frame reads only stuck bars' rects, not
    // the host's tree.
    var base = replyHeight ? replyHeight + 18 : 10, lift = base;
    var bars = (window.wbAskPager && window.wbAskPager.bars) || [];
    for (var bi = 0; bi < bars.length; bi++) {
      var jb = bars[bi];
      if (jb.stopped || !jb.stuck || !host.contains(jb.bar)) continue;
      var br = jb.bar.getBoundingClientRect();
      if (br.height && br.top < rb && br.bottom > rb - base - 28) lift = Math.max(lift, Math.round(rb - br.top) + 8);
    }
    var bottom = "calc(" + lift + "px + var(--wb-rail-bot, 0px))";
    var topWidth = pillWidth(pills.top), botWidth = pillWidth(pills.bot), home = atTop();
    // Keep subpixel precision here: the scale ratio magnifies rounding on shrink.
    var topGoal = pills.top.wbMeasure ? pills.top.wbMeasure.getBoundingClientRect().width : 0;
    var botGoal = pills.bot.wbMeasure ? pills.bot.wbMeasure.getBoundingClientRect().width : 0;
    // Write phase: sync server-rendered holds (and clear any newly answered),
    // update topic header open/answered/held chips, then update pills.
    window.wsWritePhase(function () {
      if (stopped) return;
      applyHoldDOM();
      syncTopicBars();
      show("top", above, topWidth, home, topGoal);
      show("bot", below, botWidth, home, botGoal);
      retitle();
      if (wraps.bot.style.bottom !== bottom) wraps.bot.style.bottom = bottom;
    });
  }

  // Watch topic positions, not every far control's rendered visibility.
  // Counts always come from the data-backed items and one current layout.
  var io = new IntersectionObserver(redrawSoon, { root: root });
  positions.forEach(function (el) { io.observe(el); });

  // A jump scroll can carry an item past the view without a crossing the
  // observer reports, and a hidden board column changes size without one; a
  // scroll or resize refresh covers both, coalesced to one pending frame.
  function later() { redrawSoon(); }
  var scroller = root || window;
  scroller.addEventListener("scroll", later, { passive: true });
  window.addEventListener("resize", later);
  var ro = window.ResizeObserver ? new ResizeObserver(later) : null;
  if (ro) {
    ro.observe(host);
    // The host's border box need not resize when a mounted body changes
    // its topic's height. Refresh even if no topic crosses an IO threshold.
    positions.forEach(function (el) { ro.observe(el); });
  }

  // A pick, a ticked ack, or a typed note changes an item's draft state; the
  // host-level listeners run after form.js's own control handlers.
  // Typing redraws once a frame at most (redrawSoon): read right after
  // form.js grew the note, every item's rect forced a second layout per
  // keystroke.
  function redraw() { redrawSoon(); }
  var typed = 0;
  function redrawSoon() {
    if (stopped || typed) return;
    var read = function () { typed = 0; if (!stopped) update(); };
    typed = -1; window.wsReadPhase(read);
  }
  function onHostClick(e) {
    var t = e && e.target;
    var topicToggle = t && t.closest ? t.closest(".wb-topic-hold") : null;
    if (topicToggle) {
      e.preventDefault();
      if (topicToggle.disabled) return;
      var topic = topicToggle.closest("section.topic");
      var nextHeld = topicToggle.getAttribute("aria-pressed") !== "true";
      var ids = items.filter(function (el) {
        return el.closest("section.topic") === topic && isTopicAsk(el) && !answered(el) && held(el) !== nextHeld;
      }).map(itemKey);
      topicToggle._wbHoldPending = true;
      topicToggle.disabled = true;
      holdVisibleOpenAsks(ids, { held: nextHeld }).then(function (result) {
        topicToggle._wbHoldPending = false;
        syncTopicBars();
        if (!result.ok && window.WsToast && window.WsToast.show) window.WsToast.show(wsT("js.board.hold_all.error"), { kind: "warn" });
      });
      return;
    }
    var btn = t && t.closest ? t.closest(".wb-hold-toggle") : null;
    if (btn && btn.hasAttribute && btn.hasAttribute("data-wb-hold")) {
      var item = btn.closest(".card.policy, .arow, .ckrow");
      if (item && items.indexOf(item) >= 0) {
        if (e.preventDefault) e.preventDefault();
        toggleHold(item);
        return;
      }
    }
    redraw();
  }
  // Listen on both #bcol and #bgal (docked gallery + Overview Quick Look stage)
  // so hold toggles, picks, notes, and bulk picks inside previewed or docked
  // topics update .tbar chips and Overview placeholders live.
  // Only item draft presence changes ask state. Topic/panel prose and edits
  // within an already nonempty note do not invalidate any ask counts.
  var notePresence = new Map();
  items.forEach(function (el) {
    notePresence.set("item:" + el.getAttribute("data-id"), noted(el));
  });
  var offNotes = window.WsBoardNotes ? window.WsBoardNotes.subscribe(function (ev) {
    var key = ev && ev.key;
    if (key) {
      if (!notePresence.has(key)) return;
      var next = window.WsBoardNotes.has(key);
      if (notePresence.get(key) === next) return;
      notePresence.set(key, next);
    } else {
      notePresence.forEach(function (_, k) { notePresence.set(k, window.WsBoardNotes.has(k)); });
    }
    redrawSoon();
    notifyBulkHold();
  }) : function () {};
  function onAskInput(e) {
    var t = e && e.target;
    if (!t || !t.matches || !t.matches("label.ack > input, label.ck > input")) return;
    redrawSoon();
    notifyBulkHold();
  }
  function listen(target) {
    if (!target || !target.addEventListener) return;
    if (target === host) {
      host.addEventListener("click", onHostClick);
      host.addEventListener("input", onAskInput);
      host.addEventListener("change", redraw);
      host.addEventListener("change", notifyBulkHold);
    } else {
      target.addEventListener("click", onHostClick);
      target.addEventListener("input", onAskInput);
      target.addEventListener("change", redraw);
      target.addEventListener("change", notifyBulkHold);
    }
  }
  function unlisten(target) {
    if (!target || !target.removeEventListener) return;
    if (target === host) {
      host.removeEventListener("click", onHostClick);
      host.removeEventListener("input", onAskInput);
      host.removeEventListener("change", redraw);
      host.removeEventListener("change", notifyBulkHold);
    } else {
      target.removeEventListener("click", onHostClick);
      target.removeEventListener("input", onAskInput);
      target.removeEventListener("change", redraw);
      target.removeEventListener("change", notifyBulkHold);
    }
  }
  var galHost = null;
  function syncGalleryHost() {
    var gal = d.getElementById ? d.getElementById("bgal") : null;
    var next = gal && gal !== host && (!host.contains || !host.contains(gal)) && gal.addEventListener ? gal : null;
    if (next === galHost) return;
    unlisten(galHost);
    galHost = next;
    listen(galHost);
  }
  listen(host);
  syncGalleryHost();
  // The dashboard's sent marks land after its region swaps, including a
  // conversation-only swap that does not re-run this script, so watch the
  // items' class attributes rather than wait for a board swap.
  var mo = window.MutationObserver ? new MutationObserver(redraw) : null;
  if (mo) items.forEach(function (el) { mo.observe(el, { attributes: true, attributeFilter: ["class"] }); });
  retitle();

  function click(edge) {
    function findItem(key) {
      if (!key) return null;
      var direct = d.getElementById && d.getElementById(key);
      if (direct) return direct;
      var list = d.querySelectorAll ? d.querySelectorAll(ASK_SELECTOR) : [];
      for (var i = 0; i < list.length; i++) if (itemKey(list[i]) === key) return list[i];
      return null;
    }
    function jump(id, topic) {
      // A swap can replace both the button and its nearest ask. Retry only
      // the original ID, even if this segment now points at another card.
      var gate = st.beforeNavigate;
      if (gate && !gate(jump.bind(null, id, topic), { topic: topic })) return;
      var el = findItem(id);
      if (el) navigate(el, !!gate);
      else {
        // The row may now be in an inert history gap.
        var history = window.wbHistory;
        if (history && history.loadTarget) history.loadTarget(d, id, window.WsCards && window.WsCards.unfoldTopic, false, gate ? { keep: true } : undefined);
      }
    }
    function navigate(el, gated) {
      var w = window.wbHistory;
      if (w && w.navigate) w.navigate(el, { behavior: "instant", keep: gated });
      else {
        if (window.WsCards && window.WsCards.activate) window.WsCards.activate(el);
        var anchor = window.WsBoardAnchor, card = anchor && anchor.owner && anchor.owner(el);
        if (card) { anchor.select(card, { smooth: false, keep: gated }); if (el === card) return; }
        el.scrollIntoView({ block: "center", behavior: "instant" });
      }
    }
    return function activate(e) {
      if (edge === "top" && e.target.closest && e.target.closest(".oq-pull")) {
        if (st.apply) st.apply();
        return;
      }
      if (edge === "top" && e.target.closest && e.target.closest(".oq-arr, .oq-updates")) {
        if (st.home) st.home();
        else if (window.wbHistory && window.wbHistory.jump) window.wbHistory.jump(pills.top, { top: 0, behavior: "instant" });
        else (root || window).scrollTo({ top: 0, behavior: "instant" });
        return;
      }
      var b = e.target.closest && e.target.closest(".oq-seg");
      var el = b && target[edge][b.getAttribute("data-k")];
      if (!el) return;
      var section = el.closest && el.closest("section.topic[data-topic]");
      // History resolves DOM ids. The displayed answer number is only a
      // fallback for rows without a DOM id.
      var id = el.id || itemKey(el), gate = st.beforeNavigate;
      if (id) jump(id, section && section.getAttribute("data-topic"));
      else {
        var land = function () {
          if (gate && !gate(land, { topic: section && section.getAttribute("data-topic") })) return;
          if (el.isConnected !== false) navigate(el, !!gate);
        };
        land();
      }
    };
  }
  pills.top.onclick = click("top");
  pills.bot.onclick = click("bot");

  setupRedraw = redrawSoon;
  st.update = redrawSoon;
  st.syncTopicBars = syncTopicBars;
  st.isHeld = isHeldExternal;
  st.toggleHold = toggleHold;
  st.visibleOpenAsks = visibleOpenAsks;
  st.holdVisibleOpenAsks = holdVisibleOpenAsks;
  st.holdAllScope = holdAllScope;
  st.holdAllOpen = holdAllOpen;
  st.onBulkHoldState = onBulkHoldState;
  if (window.WsCards && window.WsCards.syncHoldAll) window.WsCards.syncHoldAll();
  var stopped = false;
  st.refresh = function () {
    if (stopped) return;
    if (st.host !== host || host.isConnected === false || st.sessionID !== sessionID) {
      st.off();
      return;
    }
    var nextRoot = /auto|scroll/.test(getComputedStyle(host).overflowY) ? host : null;
    if (nextRoot !== root) {
      scroller.removeEventListener("scroll", later);
      root = nextRoot;
      scroller = root || window;
      scroller.addEventListener("scroll", later, { passive: true });
      if (io) {
        io.disconnect();
        io = new IntersectionObserver(redrawSoon, { root: root });
      }
    }
    items = Array.prototype.slice.call(d.querySelectorAll(ASK_SELECTOR));
    notePresence.clear();
    items.forEach(function (el) { notePresence.set("item:" + el.getAttribute("data-id"), noted(el)); });
    rebuildPositions();
    if (io) {
      io.disconnect();
      positions.forEach(function (el) { io.observe(el); });
    }
    if (ro) {
      ro.disconnect();
      ro.observe(host);
      positions.forEach(function (el) { ro.observe(el); });
    }
    if (mo) {
      mo.disconnect();
      items.forEach(function (el) { mo.observe(el, { attributes: true, attributeFilter: ["class"] }); });
    }
    syncGalleryHost();
    syncTopicBars();
    retitle();
    redrawSoon();
  };
  redrawSoon();
  st.off = function () {
    if (stopped) return;
    stopped = true;
    clearUnread();
    offNotes();
    st.update = st.syncTopicBars = st.isHeld = st.toggleHold = st.visibleOpenAsks = st.holdVisibleOpenAsks = st.holdAllScope = st.holdAllOpen = st.onBulkHoldState = null;
    io.disconnect();
    if (ro) ro.disconnect();
    if (mo) mo.disconnect();
    if (typed > 0) cancelAnimationFrame(typed);
    typed = 0;
    [pills.top, pills.bot].forEach(function (p) {
      if (p.wbGrow) { p.wbGrow.cancel(); p.wbGrow = null; }
      if (p.wbMeasure) p.wbMeasure.parentNode.removeChild(p.wbMeasure);
      p.wbMeasure = null;
      p.style.width = "";
      if (p.style.overflow) p.style.overflow = "";
    });
    [wraps.top, wraps.bot].forEach(function (w) {
      if (w.parentNode) w.parentNode.removeChild(w);
    });
    pills.top.onclick = pills.bot.onclick = null;
    scroller.removeEventListener("scroll", later);
    window.removeEventListener("resize", later);
    if (galHost) {
      unlisten(galHost);
    }
    unlisten(host);
    st.host = null;
    st.sessionID = null;
  };
  }
  window.wsReadPhase(setup);
})();
