  // User dots own only #conv-user-dots. The right group belongs to the host.
  var cvStrip = null, cvDots = null, cvMain = null, cvDotEls = Object.create(null), cvNav = null;
  var cvAdd = null, cvPlus = null, cvLaunch = null, cvHint = null, cvHintText = "", cvHintTimer = 0;
  var cvPrev = null;
  var CV_KIND = { terminal: "js.cvgal.kind.terminal", explorer: "js.cvgal.kind.explorer", web: "js.cvgal.kind.web" };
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
    var seen = Object.create(null);
    cv.tabs.slice(1).forEach(function (tab, i) {
      var wrap = cvDotEls[tab.id];
      if (!wrap) {
        wrap = cvDotEls[tab.id] = mk("span", "conv-dot-wrap");
        var dot = mk("button", "gal-dot page"), close = ibtn("conv-dot-close", "x", wsT("js.card.close"));
        dot.type = "button"; dot.setAttribute("role", "tab"); dot.setAttribute("data-tab-id", tab.id);
        dot.addEventListener("click", function () { cvReveal(tab.id); });
        dot.addEventListener("pointerdown", function (e) { cvDotPress(e, dot, tab.id); });
        close.addEventListener("click", function (e) { e.stopPropagation(); if (cvPrev) cvPrev.hide(); cvCloseDot(tab.id, close); });
        wrap.appendChild(dot); wrap.appendChild(close);
      }
      seen[tab.id] = true;
      var b = wrap.firstChild, refs = G.leaves(tab.root), on = !board && tab.id === cv.active;
      var sig = refs.map(function (r) { var icon = pageIcon(r); return icon.href + "/" + icon.state; }).join(" ");
      if (b.getAttribute("data-icon") !== sig) { b.setAttribute("data-icon", sig); pageCapsule(b, refs); }
      b.classList.toggle("active", on);
      b.setAttribute("aria-selected", String(on)); b.tabIndex = on ? 0 : -1;
      b.setAttribute("aria-label", refs.map(refName).join(", "));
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
    var seen = Object.create(null), at = home, pos = galEl ? curPos() : -1;
    home.setAttribute("data-pos", "-1");
    [home].concat(cvUnifiedOn() && galEl ? G.stripOrder({ cv: cv, gal: gal, globalCount: globalCount() }) : []).forEach(function (s) {
      if (s === home) { cvMirrorState(home, board && pos < 0); return; }
      var k = s.zone === "board" && s.pos >= 0 ? dotKey(s.pos) : "", src = dotEls[k];
      if (!src) return;
      var b = cvMirror[k] || (cvMirror[k] = mk("button"));
      if (!b.hasAttribute("data-cv-right")) b.addEventListener("pointerdown", function (e) { cvMirrorPress(e, b); });
      var closable = !src.hasAttribute("data-sys");
      if (closable && !b._cvWrap) {
        var wrap = b._cvWrap = mk("span", "conv-dot-wrap"), close = b._cvClose = ibtn("conv-dot-close", "x", wsT("js.card.close"));
        wrap.appendChild(b); wrap.appendChild(close);
        close.addEventListener("click", function (e) {
          e.stopPropagation(); if (cvPrev) cvPrev.hide();
          var id = b.getAttribute("data-global"), p = +b.getAttribute("data-pos");
          if (id) { if (globalWritable) removeGlobalPanel(globalById(id)); }
          else if (gal.pages[p]) closeBoardPageDot(gal.pages[p].id, close);
        });
      }
      if (b._cvClose) b._cvClose.hidden = src.hasAttribute("data-global") && !globalWritable;
      seen[k] = true;
      b.type = "button"; b.setAttribute("role", "tab");
      b.className = src.className;
      b.classList.remove("on", "drop", "spring");
      if (b.innerHTML !== src.innerHTML) b.innerHTML = src.innerHTML;
      ["data-pos", "data-sys", "data-global", "data-kind", "data-count", "aria-label"].forEach(function (a) {
        if (src.hasAttribute(a)) b.setAttribute(a, src.getAttribute(a)); else b.removeAttribute(a);
      });
      b.setAttribute("data-cv-right", src.hasAttribute("data-sys") ? "sys" : src.hasAttribute("data-global") ? "global" : "page");
      if (+b.getAttribute("data-count") > 1) b.setAttribute("data-multi", "1"); else b.removeAttribute("data-multi");
      cvMirrorState(b, board && s.pos === pos);
      var holder = b._cvWrap || b;
      if (at.nextSibling !== holder) right.insertBefore(holder, at.nextSibling);
      at = holder;
    });
    Object.keys(cvMirror).forEach(function (k) {
      if (seen[k]) return;
      var n = cvMirror[k]._cvWrap || cvMirror[k];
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
  // Both galleries share the same sequential confirmation and remainder close.
  function cvCloseDot(id, opener) {
    var i = cv ? G.cvTabIndex(cv, id) : -1, refs = i < 1 ? [] : G.leaves(cv.tabs[i].root);
    if (i < 1) return;
    closePageWithConfirm(refs, opener, function () { cvClose(id); }, cvCloseRefs);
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
  function cvHintReset() { cvHintTimer = 0; if (!cvHint) return; cvHint.removeAttribute("data-step"); cvHint.textContent = cvHintText; }
  function cvHintStep(dir) {
    if (!cvHint) return;
    cvHint.setAttribute("data-step", dir < 0 ? "left" : "right");
    cvHint.textContent = wsT(dir < 0 ? "js.cvgal.wheel.prev" : "js.cvgal.wheel.next");
    clearTimeout(cvHintTimer);
    cvHintTimer = setTimeout(cvHintReset, 380);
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
    cvHint = cvRoot.querySelector('[id="conv-wheel-hint"]');
    cvHintText = cvHint ? cvHint.textContent : "";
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
      canReveal: function () { return !!cv && !(dg && dg.on); },
      onWheelStep: cvHintStep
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
      Object.keys(cvDotEls).map(function (id) { return cvDotEls[id]; }).concat(Object.keys(cvMirror).map(function (k) { return cvMirror[k]._cvWrap || cvMirror[k]; })).forEach(function (n) {
        if (n && n.parentNode) n.parentNode.removeChild(n);
      });
    }
    if (cvAdd) {
      cvAdd.removeEventListener("click", cvAddClick);
      cvAdd.removeAttribute("aria-controls");
    }
    if (cvLaunch) { cvLaunch.reset(); cvLaunch.destroy(); }
    if (cvPlus && cvPlus.parentNode) cvPlus.parentNode.removeChild(cvPlus);
    clearTimeout(cvHintTimer); cvHintReset();
    cvStrip = cvDots = cvMain = cvNav = cvAdd = cvPlus = cvLaunch = cvHint = cvPrev = null;
    cvDotEls = Object.create(null); cvMirror = Object.create(null);
  }
