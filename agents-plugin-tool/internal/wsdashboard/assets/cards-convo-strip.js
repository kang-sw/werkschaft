  // User dots own only #conv-user-dots. The right group belongs to the host.
  var cvStrip = null, cvDots = null, cvMain = null, cvDotEls = Object.create(null), cvNav = null;
  var cvAdd = null, cvPlus = null, cvLaunch = null;
  var cvPrev = null;
  var CV_KIND = { terminal: "js.cvgal.kind.terminal", explorer: "js.cvgal.kind.explorer", web: "js.cvgal.kind.web" };
  var unheldPillBound = false;
  function topicHasUnheldAsks(sec) {
    if (!sec || (sec.classList && sec.classList.contains("closed"))) return false;
    var chip = sec.querySelector ? sec.querySelector('[data-tbar-ask="open"][data-status-count]') : null;
    if (!chip || chip.hidden || (chip.hasAttribute && chip.hasAttribute("hidden"))) return false;
    var n = parseInt(chip.getAttribute("data-status-count"), 10);
    return !isNaN(n) && n > 0;
  }
  function collectUnheldAsks() {
    var topicMap = Object.create(null);
    var boardOn = false;
    var seen = [];
    function scanNode(sec) {
      if (!sec || seen.indexOf(sec) >= 0) return;
      seen.push(sec);
      if (topicHasUnheldAsks(sec)) {
        boardOn = true;
        var name = sec.getAttribute("data-topic");
        if (name) topicMap[name] = true;
      }
    }
    [board, galEl, cvPages].forEach(function (box) {
      if (!box || !box.querySelectorAll) return;
      Array.prototype.forEach.call(box.querySelectorAll("section.topic[data-topic]"), scanNode);
    });
    if (topics) {
      Object.keys(topics).forEach(function (k) {
        if (topics[k] && topics[k].el) scanNode(topics[k].el);
      });
    }
    return { board: boardOn, topics: topicMap };
  }
  function pageHasUnheldAsks(refs, topicMap) {
    if (!refs || !refs.length || !topicMap) return false;
    return refs.some(function (r) {
      return typeof r === "string" && r.indexOf("t:") === 0 && !!topicMap[r.slice(2)];
    });
  }
  function applyUnheldDotState(el, on, baseLabel, opts) {
    if (!el || !el.classList) return;
    var next = !!on;
    if (el.classList.contains("has-unheld-asks") !== next) {
      el.classList.toggle("has-unheld-asks", next);
    }
    var base = baseLabel !== undefined && baseLabel !== null ? String(baseLabel) : el.__wsUnheldBase;
    if (base === undefined || base === null) {
      base = el.getAttribute("aria-label") || "";
    }
    el.__wsUnheldBase = base;
    if (!base) return;
    var suffix = wsT("js.board.dial.asks") || "Open asks";
    var wantLabel = next ? base + " \u00b7 " + suffix : base;
    if (el.getAttribute("aria-label") !== wantLabel) {
      el.setAttribute("aria-label", wantLabel);
    }
    var useTitle = opts && opts.title !== undefined ? opts.title : (el.hasAttribute && el.hasAttribute("title"));
    if (useTitle && !window.WsGalPreview) {
      if (el.title !== wantLabel) el.title = wantLabel;
    }
  }
  function bindUnheldPill() {
    if (unheldPillBound) return;
    var p = typeof window !== "undefined" && window.wbPill;
    if (!p || !p.onBulkHoldState) return;
    unheldPillBound = true;
    p.onBulkHoldState(syncUnheldAsks);
  }
  function syncUnheldAsks() {
    var state = collectUnheldAsks();
    if (dotEls && dotEls.main) {
      applyUnheldDotState(dotEls.main, state.board, undefined, { title: !window.WsGalPreview });
    }
    if (gal && gal.pages && dotEls) {
      gal.pages.forEach(function (page) {
        var b = page && dotEls[page.id];
        if (!b || !b.classList || !b.classList.contains("page")) return;
        applyUnheldDotState(b, pageHasUnheldAsks(G.leaves(page.root), state.topics), undefined, { title: !window.WsGalPreview });
      });
    }
    if (cv && cv.tabs && cvDotEls) {
      cv.tabs.forEach(function (tab) {
        if (!tab || tab.id === G.CV_MAIN) return;
        var wrap = cvDotEls[tab.id];
        var b = wrap && wrap.firstChild;
        if (!b || !b.classList || !b.classList.contains("page")) return;
        applyUnheldDotState(b, pageHasUnheldAsks(G.leaves(tab.root), state.topics));
      });
    }
    var right = cvRight();
    var boardBtn = right && right.querySelector ? right.querySelector('[data-cv-right="board"]') : null;
    if (boardBtn) applyUnheldDotState(boardBtn, state.board);
    if (right && right.querySelectorAll && gal && gal.pages) {
      Array.prototype.forEach.call(right.querySelectorAll('[data-cv-right="page"]'), function (b) {
        var pos = parseInt(b.getAttribute("data-pos"), 10);
        var page = !isNaN(pos) && pos >= 0 ? gal.pages[pos] : null;
        var on = page ? pageHasUnheldAsks(G.leaves(page.root), state.topics) : false;
        var src = page && dotEls && dotEls[page.id];
        applyUnheldDotState(b, on, src ? src.__wsUnheldBase : undefined);
      });
    }
  }
  // One column (#grid[data-cv-unified]) the strip also selects the board
  // side (#grid[data-tab="board"]): its dots then read as unselected.
  function cvUnifiedOn() { var g = cvRoot && cvRoot.parentNode; return !!(g && g.hasAttribute && g.hasAttribute("data-cv-unified")); }
  function cvBoardOn() { return cvUnifiedOn() && cvRoot.parentNode.getAttribute("data-tab") === "board"; }
  function cvRight() { return cvRoot && cvRoot.querySelector('[id="conv-right-group"]'); }
  function cvPaintStrip() {
    if (!cvStrip || !cv) return;
    var board = cvBoardOn(), mainOn = !board && cv.active === G.CV_MAIN;
    cvMain.classList.toggle("active", mainOn);
    cvMain.setAttribute("aria-selected", String(mainOn));
    cvMain.tabIndex = mainOn ? 0 : -1;
    if (cvAdd) {
      var plusOn = !board && cv.active === G.PLUS;
      cvAdd.classList.toggle("active", plusOn);
      cvAdd.setAttribute("aria-selected", String(plusOn)); cvAdd.tabIndex = plusOn ? 0 : -1;
    }
    var unheld = collectUnheldAsks();
    var seen = Object.create(null);
    cv.tabs.slice(1).forEach(function (tab, i) {
      var wrap = cvDotEls[tab.id];
      if (!wrap) {
        wrap = cvDotEls[tab.id] = mk("span", "conv-dot-wrap");
        var dot = mk("button", "gal-dot page");
        dot.type = "button"; dot.setAttribute("role", "tab"); dot.setAttribute("data-tab-id", tab.id);
        dot.addEventListener("click", function () { cvReveal(tab.id); });
        dot.addEventListener("pointerdown", function (e) { cvDotPress(e, dot, tab.id); });
        wrap.appendChild(dot);
      }
      seen[tab.id] = true;
      var b = wrap.firstChild, refs = G.leaves(tab.root), on = !board && tab.id === cv.active;
      var sig = refs.map(function (r) { var icon = pageIcon(r); return icon.href + "/" + icon.state; }).join(" ");
      if (b.getAttribute("data-icon") !== sig) { b.setAttribute("data-icon", sig); pageCapsule(b, refs); }
      b.classList.toggle("active", on);
      b.setAttribute("aria-selected", String(on)); b.tabIndex = on ? 0 : -1;
      applyUnheldDotState(b, pageHasUnheldAsks(refs, unheld.topics), refs.map(refName).join(", "));
      if (refs.length > 1) b.setAttribute("data-multi", "1"); else b.removeAttribute("data-multi");
      if (cvDots.children[i] !== wrap) cvDots.insertBefore(wrap, cvDots.children[i] || null);
    });
    Object.keys(cvDotEls).forEach(function (id) {
      if (seen[id]) return;
      var n = cvDotEls[id]; if (n.parentNode) n.parentNode.removeChild(n); delete cvDotEls[id];
    });
    cvPaintMirror(board);
    if (cvPrev) cvPrev.sync();
    var slots = cvSlots(), active = cvSlotOf(slots, null);
    if (cvNav && active >= 0) cvNav.reveal(cvDotOf(slots[active]));
  }
  // A user dot drags its tab by its first card (dragFrom): along the strip
  // the tab moves, elsewhere that card leaves for where it lands.
  function cvDotPress(e, dot, id) {
    var i = cv ? G.cvTabIndex(cv, id) : -1, ref = i > 0 ? G.leaves(cv.tabs[i].root)[0] : "";
    var u = ref.slice(0, 2) === "t:" ? topics[ref.slice(2)] : cards.filter(function (c) { return refOf(c) === ref; })[0];
    if (u && u.el) dragFrom(e, u.el, dot, u, id);
  }
  // cvPaintMirror: one column, the host's right group (after its board dot,
  // the rail's Main Board) mirrors the gallery rail's pages, Global Pinned
  // Panels and system pages in WsGallery.stripOrder; its dots copy the
  // rail's (icons and states) and read as selected for the page the board
  // side shows. Two columns, it holds the board dot alone.
  var cvMirror = Object.create(null);
  function cvPaintMirror(board) {
    var right = cvRight(), home = right && right.querySelector('[data-cv-right="board"]');
    if (!home || !cv) return;
    var seen = Object.create(null), at = home, pos = galEl ? curPos() : -1, unheld = collectUnheldAsks();
    home.setAttribute("data-pos", "-1");
    [home].concat(cvUnifiedOn() && galEl ? G.stripOrder({ cv: cv, gal: gal, globalCount: globalCount() }) : []).forEach(function (s) {
      if (s === home) { cvMirrorState(home, board && pos < 0); applyUnheldDotState(home, unheld.board); return; }
      var k = s.zone === "board" && s.pos >= 0 ? dotKey(s.pos) : "", src = dotEls[k];
      if (!src) return;
      var b = cvMirror[k] || (cvMirror[k] = mk("button"));
      if (!b.hasAttribute("data-cv-right")) b.addEventListener("pointerdown", function (e) { cvMirrorPress(e, b); });
      seen[k] = true;
      b.type = "button"; b.setAttribute("role", "tab");
      var rightKind = src.hasAttribute("data-sys") ? "sys" : src.hasAttribute("data-global") ? "global" : "page";
      var page = rightKind === "page" && gal && gal.pages ? gal.pages[s.pos] : null;
      var hasUnheld = page ? pageHasUnheldAsks(G.leaves(page.root), unheld.topics) : false;
      var clsParts = String(src.className || "").split(/\s+/).filter(function (c) {
        return c && c !== "on" && c !== "drop" && c !== "spring" && c !== "has-unheld-asks";
      });
      if (hasUnheld) clsParts.push("has-unheld-asks");
      var wantCls = clsParts.join(" ");
      if (b.className !== wantCls) b.className = wantCls;
      if (b.innerHTML !== src.innerHTML) b.innerHTML = src.innerHTML;
      ["data-pos", "data-sys", "data-global", "data-kind", "data-count", "aria-label"].forEach(function (a) {
        if (src.hasAttribute(a)) {
          var sv = src.getAttribute(a);
          if (b.getAttribute(a) !== sv) b.setAttribute(a, sv);
        } else if (b.hasAttribute(a)) {
          b.removeAttribute(a);
        }
      });
      if (rightKind === "page") {
        if (src.__wsUnheldBase) b.__wsUnheldBase = src.__wsUnheldBase;
        applyUnheldDotState(b, hasUnheld, src.__wsUnheldBase);
      }
      b.setAttribute("data-cv-right", rightKind);
      if (+b.getAttribute("data-count") > 1) b.setAttribute("data-multi", "1"); else b.removeAttribute("data-multi");
      cvMirrorState(b, board && s.pos === pos);
      var holder = b;
      if (at.nextSibling !== holder) right.insertBefore(holder, at.nextSibling);
      at = holder;
    });
    Object.keys(cvMirror).forEach(function (k) {
      if (seen[k]) return;
      var n = cvMirror[k];
      if (n.parentNode) n.parentNode.removeChild(n);
      delete cvMirror[k];
    });
  }
  function cvMirrorState(b, on) {
    b.classList.toggle("active", on);
    b.setAttribute("aria-selected", String(on));
    b.tabIndex = on ? 0 : -1;
  }
  // cvMirrorAt is the right group's dot at (x, y) as the rail's dotAt reads
  // a rail dot (a drop there acts as on the rail), or null.
  function cvMirrorAt(x, y) {
    var right = cvRight(), hit = null;
    if (!right || right.hidden) return null;
    Array.prototype.some.call(right.querySelectorAll("[data-pos]"), function (b) {
      if (inside(rectOf(b), x, y)) hit = { pos: +b.getAttribute("data-pos"), el: b, mirror: true };
      return !!hit;
    });
    return hit;
  }
  function cvMirrorClick(e) {
    var right = cvRight(), b = e.target.closest && e.target.closest("[data-cv-right][data-pos]");
    if (b && right && right.contains(b)) cvGo({ zone: "board", pos: +b.getAttribute("data-pos") }, 0);
  }
  function cvMirrorPress(e, b) {
    var id = b.getAttribute("data-global"), pos = +b.getAttribute("data-pos");
    if (id) globalDotPress(e, b, id);
    else if (b.getAttribute("data-cv-right") === "page" && gal.pages[pos]) boardDotPress(e, b, gal.pages[pos].id);
  }
  // The strip's slots: one column, WsGallery.stripOrder (the conversation's
  // tabs, then the board side's); two columns, the conversation's tabs.
  function cvSlots() {
    if (!cv) return [];
    var slots = cvUnifiedOn() && galEl ? G.stripOrder({ cv: cv, gal: gal, globalCount: globalCount() }) : cv.tabs.map(function (t) { return { zone: "convo", id: t.id }; });
    slots.splice(cv.tabs.length, 0, { zone: "convo", id: G.PLUS });
    return slots;
  }
  // cvSlotOf is dot's slot, or (no dot) the one the strip shows now.
  function cvSlotOf(slots, dot) {
    var id = dot ? dot.getAttribute("data-tab-id") : cvBoardOn() ? null : cv.active;
    var pos = dot ? +dot.getAttribute("data-pos") : id ? NaN : curPos();
    for (var i = 0; i < slots.length; i++) if (id ? slots[i].id === id : slots[i].pos === pos) return i;
    // The board side on +, no slot, steps from its Main Board.
    return id ? -1 : slots.map(function (s) { return s.pos; }).indexOf(-1);
  }
  function cvDotOf(s) {
    if (s.zone === "convo") return s.id === G.CV_MAIN ? cvMain : s.id === G.PLUS ? cvAdd : cvDotEls[s.id] && cvDotEls[s.id].firstChild;
    var right = cvRight();
    return s.pos < 0 ? (right && right.querySelector('[data-cv-right="board"]')) : cvMirror[dotKey(s.pos)];
  }
  // cvGo shows slot s: a conversation tab, or a board side's position (the
  // host shows that side, opt.convo.show).
  function cvGo(s, dir) {
    if (s.zone === "convo") cvReveal(s.id);
    else {
      show(s.pos, dir);
      if (opt.convo.show) opt.convo.show("board");
    }
    cvPaintStrip();
  }
  // cvStripDrop reads a drop at x on the strip (cvDropAt): the fixed group
  // refused, the host's right group left to the rail's own reading
  // (undefined), the middle of a user dot docking below that tab's last
  // pane, else a new tab (a dragged dot: its tab moves) between the user
  // dots, its place drawn as .conv-tab-drop-line (line, px in the strip).
  function cvStripDrop(x, d) {
    var right = rectOf(cvRight()), sys = rectOf(cvMain.parentNode), sr = rectOf(cvStrip);
    if (right && x >= right.left && x < right.right) return undefined;
    if (x < sys.right) return { refuse: true };
    var addRect = rectOf(cvAdd);
    if (addRect && x >= addRect.left && x < addRect.right) return { convo: true, idx: cv.tabs.length - 1, light: cvAdd };
    var tabs = cv.tabs.slice(1), idx = tabs.length, own = d.unit.convo ? G.cvTabOf(cv, refOf(d.unit)) : null;
    var from = d.tab ? G.cvTabIndex(cv, d.tab) - 1 : -1;
    var lineX = rectOf(cvDots.parentNode).left + 4;
    for (var i = 0; i < tabs.length; i++) {
      var w = cvDotEls[tabs[i].id], r = rectOf(w);
      if (!r) continue;
      if (!d.tab && x >= r.left + r.width / 4 && x < r.right - r.width / 4) {
        if (tabs[i].id === own) return null;
        var refs = G.leaves(tabs[i].root);
        return { convo: true, tab: tabs[i].id, target: refs[refs.length - 1], zone: "bottom", light: w.firstChild };
      }
      var mid = r.left + r.width / 2;
      var before = d.tab ? (i < from ? x <= mid + 1 : i > from ? x < mid - 1 : x < mid) : x < mid;
      if (before) { idx = i; lineX = r.left - 2; break; }
      lineX = r.right + 2;
    }
    var line = Math.max(sys.right + 4, lineX) - sr.left;
    if (d.tab) return idx === from || idx === from + 1 ? null : { convo: "move", idx: idx > from ? idx - 1 : idx, line: line };
    var oi = own ? G.cvTabIndex(cv, own) - 1 : -1, alone = oi >= 0 && G.leaves(tabs[oi].root).length === 1;
    if (alone && (idx === oi || idx === oi + 1)) return null;
    return { convo: true, idx: alone && oi < idx ? idx - 1 : idx, line: line };
  }
  function cvDropLine(px) {
    if (cvNav) cvNav.setDropLine(px);
  }
  // cvDescribe is the strip preview's text for a dot: its own label and icon
  // for the fixed dots, a user tab's cards (chips when it is split).
  function cvDescribe(dot) {
    if (!cv || !dot) return null;
    var use = dot.querySelector("use"), href = use ? use.getAttribute("href") : "";
    if (dot === cvAdd) return { iconHref: "#l-plus", iconState: "card", title: dot.getAttribute("aria-label") || "", sub: wsT("js.cvgal.add.sub") };
    var id = dot.getAttribute("data-tab-id");
    if (id === G.CV_MAIN) return { iconHref: href, iconState: "plain", title: dot.getAttribute("aria-label") || "", sub: wsT("js.cvgal.main.sub") };
    var i = id ? G.cvTabIndex(cv, id) : -1, right = dot.getAttribute("data-cv-right"), p = +dot.getAttribute("data-pos");
    var sm = right === "sys" && SYS_META[dot.getAttribute("data-sys")];
    if (sm) return { title: sm.title, sub: sm.sub };
    if (right === "global") {
      var gp = globalById(dot.getAttribute("data-global"));
      return gp && { iconHref: "#l-" + globalIconName(gp.kind), iconState: "card", title: globalPanelTitle(gp), sub: globalPanelSub(gp) };
    }
    var refs = right === "page" && gal.pages[p] ? G.leaves(gal.pages[p].root) : i > 0 ? G.leaves(cv.tabs[i].root) : null;
    if (!refs) return right ? { iconHref: href, iconState: "plain", title: dot.getAttribute("aria-label") || "" } : null;
    var first = cards.filter(function (c) { return refOf(c) === refs[0]; })[0];
    var chips = refs.map(function (r) { var icon = pageIcon(r); return { iconHref: icon.href, iconState: icon.state, title: refName(r) }; });
    return { iconHref: chips[0].iconHref, iconState: chips[0].iconState, title: refs.length > 1 ? chips.map(function (c) { return c.title; }).join(" + ") : chips[0].title,
      sub: refs.length > 1 ? wsT("js.cvgal.split") : first && CV_KIND[first.kind] ? wsT(CV_KIND[first.kind]) : "", chips: chips };
  }
  function cvMainClick() { cvReveal(G.CV_MAIN); }
  function cvAddClick() { cvReveal(G.PLUS); }
  function cvBindAdd() {
    cvAdd = cvRoot.querySelector('[id="conv-tab-add"]');
    if (!cvAdd) return;
    cvAdd.removeAttribute("aria-haspopup"); cvAdd.removeAttribute("aria-expanded");
    cvAdd.setAttribute("role", "tab"); cvAdd.setAttribute("data-tab-id", G.PLUS);
    cvAdd.setAttribute("aria-controls", "conv-plus");
    var scroll = cvRoot.querySelector('[id="conv-tabs-scroll"]');
    if (scroll) scroll.insertBefore(cvAdd, cvRight());
    cvPlus = mk("div", "conv-page-panel gal-plus", wsT("js.pins.drop"));
    cvPlus.id = "conv-plus"; cvPlus.setAttribute("data-cv-tab", G.PLUS);
    cvPlus.setAttribute("role", "tabpanel");
    cvPlus.setAttribute("aria-label", wsT("js.cvgal.add.menu"));
    cvPlus.setAttribute("data-cv-off", "");
    cvPages.appendChild(cvPlus);
    if (window.WsGalLaunch) cvLaunch = window.WsGalLaunch.attach(buildLaunchOptions({
      host: cvPlus, idPrefix: "conv-launch",
      pin: function (c) { if (c && cards.indexOf(c) >= 0) cvDock(c); }
    }));
    cvAdd.addEventListener("click", cvAddClick);
  }
  function cvBindStrip() {
    cvStrip = cvRoot.querySelector('[id="conv-strip"]');
    cvDots = cvRoot.querySelector('[id="conv-user-dots"]');
    cvMain = cvRoot.querySelector('[id="conv-sys-group"] button[data-tab-id="main"]');
    cvMain.addEventListener("click", cvMainClick);
    if (cvRight()) cvRight().addEventListener("click", cvMirrorClick);
    cvBindAdd();
    cvNav = createStripNav({
      axis: "horizontal", railEl: cvStrip,
      scrollEl: cvRoot.querySelector('[id="conv-tabs-scroll"]'),
      lineClass: "conv-tab-drop-line",
      getSlots: cvSlots,
      getActiveIndex: function (slots) { return cvSlotOf(slots, null); },
      getDotIndex: cvSlotOf, getDotEl: cvDotOf,
      matchDot: function (target) {
        var b = target.closest("button[data-tab-id], button[data-cv-right]");
        return b && cvStrip.contains(b) ? b : null;
      },
      onActivate: cvGo,
      onEnter: function (dot) { var slots = cvSlots(), i = cvSlotOf(slots, dot); if (i >= 0) cvGo(slots[i], 0); },
      hidePreview: function () { if (cvPrev) cvPrev.hide(); },
      isBlocked: function () { return !cv || overviewOn || !!(dg && dg.on); },
      isWheelBlocked: function () { return !cv || overviewOn; },
      canReveal: function () { return !!cv && !(dg && dg.on); }
    });
    cvNav.bind();
    if (window.WsGalPreview && window.WsGalPreview.createController) {
      cvPrev = window.WsGalPreview.createController();
      cvPrev.attach({
        railEl: cvStrip, dotsEl: cvStrip, t: wsT, placement: "below", describe: cvDescribe,
        isOverview: function () { return overviewOn; }, isDragging: function () { return !!(dg && dg.on); }
      });
      // Preview labels replace native titles on fixed dots.
      Array.prototype.forEach.call(cvStrip.querySelectorAll(".gal-dot[title]"), function (b) { b.removeAttribute("title"); });
    }
  }
  function cvUnbindStrip() {
    if (cvNav) cvNav.unbind();
    if (cvPrev) cvPrev.detach();
    if (cvStrip) {
      cvMain.removeEventListener("click", cvMainClick);
      if (cvRight()) cvRight().removeEventListener("click", cvMirrorClick);
      Object.keys(cvDotEls).map(function (id) { return cvDotEls[id]; }).concat(Object.keys(cvMirror).map(function (k) { return cvMirror[k]; })).forEach(function (n) {
        if (n && n.parentNode) n.parentNode.removeChild(n);
      });
    }
    if (cvAdd) {
      cvAdd.removeEventListener("click", cvAddClick);
      cvAdd.removeAttribute("aria-controls");
    }
    if (cvLaunch) { cvLaunch.reset(); cvLaunch.destroy(); }
    if (cvPlus && cvPlus.parentNode) cvPlus.parentNode.removeChild(cvPlus);
    cvStrip = cvDots = cvMain = cvNav = cvAdd = cvPlus = cvLaunch = cvPrev = null;
    cvDotEls = Object.create(null); cvMirror = Object.create(null);
  }
