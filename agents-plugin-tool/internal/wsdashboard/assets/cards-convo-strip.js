  // User dots own only #conv-user-dots. The right group belongs to the host.
  var cvStrip = null, cvDots = null, cvMain = null, cvDotEls = Object.create(null), cvWheel = null;
  var cvAdd = null, cvAddPop = null, cvLaunch = null, cvHint = null, cvHintText = "", cvHintTimer = 0;
  // One hover preview per strip element: the controller has no detach, so a
  // remount over the same strip reuses it (its describe reads the live state).
  var cvPrev = null, cvPrevStrip = null;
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
      if (at.nextSibling !== b) right.insertBefore(b, at.nextSibling);
      at = b;
    });
    Object.keys(cvMirror).forEach(function (k) {
      if (seen[k]) return;
      if (cvMirror[k].parentNode) cvMirror[k].parentNode.removeChild(cvMirror[k]);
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
  // The strip's slots: one column, WsGallery.stripOrder (the conversation's
  // tabs, then the board side's); two columns, the conversation's tabs.
  function cvSlots() {
    return cvUnifiedOn() && galEl ? G.stripOrder({ cv: cv, gal: gal, globalCount: globalCount() }) : cv.tabs.map(function (t) { return { zone: "convo", id: t.id }; });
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
    if (s.zone === "convo") return s.id === G.CV_MAIN ? cvMain : cvDotEls[s.id] && cvDotEls[s.id].firstChild;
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
  function cvStepAll(dir) {
    var slots = cvSlots(), i = cvSlotOf(slots, null), j = Math.max(0, Math.min(slots.length - 1, i + dir));
    if (i >= 0 && j !== i) cvGo(slots[j], dir);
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
    var tabs = cv.tabs.slice(1), idx = tabs.length, own = d.unit.convo ? G.cvTabOf(cv, refOf(d.unit)) : null;
    var lineX = rectOf(cvDots.parentNode).left + 4;
    for (var i = 0; i < tabs.length; i++) {
      var w = cvDotEls[tabs[i].id], r = rectOf(w);
      if (!r) continue;
      if (!d.tab && x >= r.left + r.width / 4 && x < r.right - r.width / 4) {
        if (tabs[i].id === own) return null;
        var refs = G.leaves(tabs[i].root);
        return { convo: true, tab: tabs[i].id, target: refs[refs.length - 1], zone: "bottom", light: w.firstChild };
      }
      if (x < r.left + r.width / 2) { idx = i; lineX = r.left - 2; break; }
      lineX = r.right + 2;
    }
    var line = Math.max(sys.right + 4, lineX) - sr.left, from = d.tab ? G.cvTabIndex(cv, d.tab) - 1 : -1;
    if (d.tab) return idx === from || idx === from + 1 ? null : { convo: "move", idx: idx > from ? idx - 1 : idx, line: line };
    var oi = own ? G.cvTabIndex(cv, own) - 1 : -1, alone = oi >= 0 && G.leaves(tabs[oi].root).length === 1;
    if (alone && (idx === oi || idx === oi + 1)) return null;
    return { convo: true, idx: alone && oi < idx ? idx - 1 : idx, line: line };
  }
  var cvLine = null;
  function cvDropLine(px) {
    if (typeof px !== "number" || !cvStrip) { if (cvLine) cvLine.style.display = ""; return; }
    if (!cvLine) { cvLine = mk("span", "conv-tab-drop-line"); cvLine.setAttribute("aria-hidden", "true"); }
    if (cvLine.parentNode !== cvStrip) cvStrip.appendChild(cvLine);
    cvLine.style.left = px + "px";
    cvLine.style.display = "block";
  }
  // cvCloseDot: a tab holding cards that ask before closing (running terminals:
  // confirm, then the daemon's close) confirms them sequentially so single-slot
  // wsConfirm never drops the second prompt; cancelling stops, and non-asking
  // leaves stay for the next ×.
  function cvCloseDot(id, opener) {
    var i = cv ? G.cvTabIndex(cv, id) : -1, refs = i < 1 ? [] : G.leaves(cv.tabs[i].root);
    var ask = cards.filter(function (c) { return c.k.closing && refs.indexOf(refOf(c)) >= 0; });
    if (!ask.length) { cvClose(id); return; }
    var stopped = false;
    ask.reduce(function (chain, c) {
      return chain.then(function () {
        if (stopped || c.disposed) return;
        return Promise.resolve(c.k.closing(c, opener)).then(function (go) {
          if (go === false) { stopped = true; return; }
          if (go !== "pending" && !c.disposed) c.close();
        });
      });
    }, Promise.resolve());
  }
  // cvDescribe is the strip preview's text for a dot: its own label and icon
  // for the fixed dots, a user tab's cards (chips when it is split).
  function cvDescribe(dot) {
    if (!cv || !dot) return null;
    var use = dot.querySelector("use"), href = use ? use.getAttribute("href") : "";
    if (dot === cvAdd) return cvAddPop && !cvAddPop.hidden ? null : { iconHref: "#l-plus", iconState: "card", title: dot.getAttribute("aria-label") || "", sub: wsT("js.cvgal.add.sub") };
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
  function cvStripKey(e) {
    var target = e.target;
    if (!target || !target.closest || target.isContentEditable || target.closest("input, textarea, select, [contenteditable]")) return;
    var b = target.closest("button[data-tab-id], button[data-cv-right]");
    var right = cvRight();
    if (!b || !(b === cvMain || cvDots.contains(b) || (right && right.contains(b)))) return;
    var slots = cvSlots(), i = cvSlotOf(slots, b), last = slots.length - 1, next;
    if (i < 0) return;
    if (e.key === "ArrowLeft") next = Math.max(0, i - 1);
    else if (e.key === "ArrowRight") next = Math.min(last, i + 1);
    else if (e.key === "Home") next = 0;
    else if (e.key === "End") next = last;
    else return;
    e.preventDefault();
    cvGo(slots[next], next < i ? -1 : 1);
    var dot = cvDotOf(slots[next]);
    if (dot) dot.focus({ preventScroll: true });
  }
  function cvHintReset() { cvHintTimer = 0; if (!cvHint) return; cvHint.removeAttribute("data-step"); cvHint.textContent = cvHintText; }
  function cvStripWheel(e) {
    if (!cv || !cvWheel || (cvAddPop && !cvAddPop.hidden)) return;
    e.preventDefault();
    if (cvPrev) cvPrev.hide();
    var dir = cvWheel.wheel({ dy: Math.abs(e.deltaX || 0) > Math.abs(e.deltaY || 0) ? e.deltaX : e.deltaY, deltaMode: e.deltaMode, now: clock() });
    if (!dir) return;
    cvStepAll(dir);
    // The hint names the step briefly, then reads as the wheel hint again.
    if (!cvHint) return;
    cvHint.setAttribute("data-step", dir < 0 ? "left" : "right");
    cvHint.textContent = wsT(dir < 0 ? "js.cvgal.wheel.prev" : "js.cvgal.wheel.next");
    clearTimeout(cvHintTimer);
    cvHintTimer = setTimeout(cvHintReset, 380);
  }
  function cvMainClick() { cvActivate(G.CV_MAIN); }
  // The + popover: the board launcher's session kinds, each docking its new
  // card into a new tab of this gallery (cvDock with no tab), then showing it.
  function cvAddOpen(open, refocus) {
    if (!cvAddPop || cvAddPop.hidden === !open) return;
    cvAddPop.hidden = !open;
    cvAdd.setAttribute("aria-expanded", String(open));
    if (open) { if (cvPrev) cvPrev.hide(); cvLaunch.reset(); cvLaunch.refresh(); cvLaunch.focus(); }
    else if (refocus) cvAdd.focus();
  }
  function cvAddClick(e) { e.stopPropagation(); cvAddOpen(cvAddPop.hidden, false); }
  function cvAddOutside(e) {
    if (cvAddPop && !cvAddPop.hidden && !cvAddPop.contains(e.target) && !cvAdd.contains(e.target)) cvAddOpen(false, false);
  }
  function cvAddKey(e) { if (e.key === "Escape" && !e.defaultPrevented && cvAddPop && !cvAddPop.hidden) { e.preventDefault(); cvAddOpen(false, true); } }
  function cvBindAdd() {
    cvAdd = cvRoot.querySelector('[id="conv-tab-add"]');
    if (!cvAdd || !window.WsGalLaunch) { cvAdd = null; return; }
    cvAddPop = mk("div", "conv-add-pop");
    cvAddPop.id = "conv-add-pop"; cvAddPop.hidden = true;
    cvAddPop.setAttribute("role", "dialog"); cvAddPop.setAttribute("aria-label", wsT("js.cvgal.add.menu"));
    cvAdd.setAttribute("aria-controls", cvAddPop.id);
    cvRoot.appendChild(cvAddPop);
    cvLaunch = window.WsGalLaunch.attach({
      host: cvAddPop, idPrefix: "conv-launch", t: wsT, icon: licon, tools: window.WsGalLaunch.TOOLS,
      pin: function (c) { if (c && cards.indexOf(c) >= 0 && cvDock(c)) cvAddOpen(false, false); },
      toast: toastWarn
    });
    cvAdd.addEventListener("click", cvAddClick);
    doc.addEventListener("pointerdown", cvAddOutside, true);
    doc.addEventListener("keydown", cvAddKey);
  }
  function cvBindStrip() {
    cvStrip = cvRoot.querySelector('[id="conv-strip"]');
    cvDots = cvRoot.querySelector('[id="conv-user-dots"]');
    cvMain = cvRoot.querySelector('[id="conv-sys-group"] button[data-tab-id="main"]');
    cvHint = cvRoot.querySelector('[id="conv-wheel-hint"]');
    cvHintText = cvHint ? cvHint.textContent : "";
    cvWheel = new G.RailWheel();
    cvMain.addEventListener("click", cvMainClick);
    if (cvRight()) cvRight().addEventListener("click", cvMirrorClick);
    cvStrip.addEventListener("keydown", cvStripKey);
    cvStrip.addEventListener("wheel", cvStripWheel, { passive: false });
    cvBindAdd();
    if (window.WsGalPreview && window.WsGalPreview.createController && cvPrevStrip !== cvStrip) {
      cvPrev = window.WsGalPreview.createController();
      cvPrev.attach({ railEl: cvStrip, dotsEl: cvStrip, t: wsT, placement: "below", describe: cvDescribe });
      cvPrevStrip = cvStrip;
      // The preview names the fixed dots; a native title would double it.
      Array.prototype.forEach.call(cvStrip.querySelectorAll(".gal-dot[title]"), function (b) { b.removeAttribute("title"); });
    }
  }
  function cvUnbindStrip() {
    if (cvStrip) {
      cvStrip.removeEventListener("keydown", cvStripKey);
      cvStrip.removeEventListener("wheel", cvStripWheel);
      cvMain.removeEventListener("click", cvMainClick);
      if (cvRight()) cvRight().removeEventListener("click", cvMirrorClick);
      [cvLine].concat(Object.keys(cvDotEls).map(function (id) { return cvDotEls[id]; }), Object.keys(cvMirror).map(function (k) { return cvMirror[k]; })).forEach(function (n) {
        if (n && n.parentNode) n.parentNode.removeChild(n);
      });
    }
    if (cvAdd) {
      cvAdd.removeEventListener("click", cvAddClick);
      cvAdd.setAttribute("aria-expanded", "false"); cvAdd.removeAttribute("aria-controls");
      doc.removeEventListener("pointerdown", cvAddOutside, true);
      doc.removeEventListener("keydown", cvAddKey);
      cvLaunch.destroy();
      if (cvAddPop.parentNode) cvAddPop.parentNode.removeChild(cvAddPop);
    }
    if (cvPrev) cvPrev.hide();
    clearTimeout(cvHintTimer); cvHintReset();
    cvStrip = cvDots = cvMain = cvWheel = cvAdd = cvAddPop = cvLaunch = cvHint = cvLine = null; cvDotEls = Object.create(null); cvMirror = Object.create(null);
  }
