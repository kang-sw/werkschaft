  // User dots own only #conv-user-dots. The right group belongs to the host.
  var cvStrip = null, cvDots = null, cvMain = null, cvDotEls = Object.create(null), cvWheel = null;
  var cvAdd = null, cvAddPop = null, cvLaunch = null, cvHint = null, cvHintText = "", cvHintTimer = 0;
  // One hover preview per strip element: the controller has no detach, so a
  // remount over the same strip reuses it (its describe reads the live state).
  var cvPrev = null, cvPrevStrip = null;
  var CV_KIND = { terminal: "js.cvgal.kind.terminal", explorer: "js.cvgal.kind.explorer", web: "js.cvgal.kind.web" };
  function cvPaintStrip() {
    if (!cvStrip || !cv) return;
    cvMain.classList.toggle("active", cv.active === G.CV_MAIN);
    cvMain.setAttribute("aria-selected", String(cv.active === G.CV_MAIN));
    cvMain.tabIndex = cv.active === G.CV_MAIN ? 0 : -1;
    var seen = Object.create(null);
    cv.tabs.slice(1).forEach(function (tab, i) {
      var wrap = cvDotEls[tab.id];
      if (!wrap) {
        wrap = cvDotEls[tab.id] = mk("span", "conv-dot-wrap");
        var dot = mk("button", "gal-dot page"), close = ibtn("conv-dot-close", "x", wsT("js.card.close"));
        dot.type = "button"; dot.setAttribute("role", "tab"); dot.setAttribute("data-tab-id", tab.id);
        dot.addEventListener("click", function () { cvActivate(tab.id); });
        close.addEventListener("click", function (e) { e.stopPropagation(); if (cvPrev) cvPrev.hide(); cvCloseDot(tab.id, close); });
        wrap.appendChild(dot); wrap.appendChild(close);
      }
      seen[tab.id] = true;
      var b = wrap.firstChild, refs = G.leaves(tab.root), on = tab.id === cv.active;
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
  }
  // cvCloseDot: a tab holding a card that asks before it closes (a running
  // terminal: confirm, then the daemon's close) closes that card as its own
  // close button does; the tab's other leaves stay for the next ×.
  function cvCloseDot(id, opener) {
    var i = cv ? G.cvTabIndex(cv, id) : -1, refs = i < 1 ? [] : G.leaves(cv.tabs[i].root);
    var ask = cards.filter(function (c) { return c.k.closing && refs.indexOf(refOf(c)) >= 0; });
    if (!ask.length) { cvClose(id); return; }
    ask.forEach(function (c) {
      Promise.resolve(c.k.closing(c, opener)).then(function (go) { if (go !== false && !c.disposed) c.close(); });
    });
  }
  // cvDescribe is the strip preview's text for a dot: its own label and icon
  // for the fixed dots, a user tab's cards (chips when it is split).
  function cvDescribe(dot) {
    if (!cv || !dot) return null;
    var use = dot.querySelector("use"), href = use ? use.getAttribute("href") : "";
    if (dot === cvAdd) return cvAddPop && !cvAddPop.hidden ? null : { iconHref: "#l-plus", iconState: "card", title: dot.getAttribute("aria-label") || "", sub: wsT("js.cvgal.add.sub") };
    var id = dot.getAttribute("data-tab-id");
    if (id === G.CV_MAIN) return { iconHref: href, iconState: "plain", title: dot.getAttribute("aria-label") || "", sub: wsT("js.cvgal.main.sub") };
    var i = id ? G.cvTabIndex(cv, id) : -1;
    if (i < 1) return dot.hasAttribute("data-cv-right") ? { iconHref: href, iconState: "plain", title: dot.getAttribute("aria-label") || "" } : null;
    var refs = G.leaves(cv.tabs[i].root), first = cards.filter(function (c) { return refOf(c) === refs[0]; })[0];
    var chips = refs.map(function (r) { var icon = pageIcon(r); return { iconHref: icon.href, iconState: icon.state, title: refName(r) }; });
    return { iconHref: chips[0].iconHref, iconState: chips[0].iconState, title: refs.length > 1 ? chips.map(function (c) { return c.title; }).join(" + ") : chips[0].title,
      sub: refs.length > 1 ? wsT("js.cvgal.split") : first && CV_KIND[first.kind] ? wsT(CV_KIND[first.kind]) : "", chips: chips };
  }
  function cvStripKey(e) {
    var target = e.target;
    if (!target || !target.closest || target.isContentEditable || target.closest("input, textarea, select, [contenteditable]")) return;
    var b = target.closest('button[data-tab-id]');
    if (!b || !(b === cvMain || cvDots.contains(b))) return;
    var id = b.getAttribute("data-tab-id"), i = G.cvTabIndex(cv, id), next;
    if (e.key === "ArrowLeft") next = Math.max(0, i - 1);
    else if (e.key === "ArrowRight") next = Math.min(cv.tabs.length - 1, i + 1);
    else if (e.key === "Home") next = 0;
    else if (e.key === "End") next = cv.tabs.length - 1;
    else return;
    e.preventDefault();
    cvActivate(cv.tabs[next].id);
    var dot = next === 0 ? cvMain : cvDotEls[cv.tabs[next].id].firstChild;
    dot.focus({ preventScroll: true });
  }
  function cvHintReset() { cvHintTimer = 0; if (!cvHint) return; cvHint.removeAttribute("data-step"); cvHint.textContent = cvHintText; }
  function cvStripWheel(e) {
    if (!cv || !cvWheel || (cvAddPop && !cvAddPop.hidden)) return;
    e.preventDefault();
    if (cvPrev) cvPrev.hide();
    var dir = cvWheel.wheel({ dy: Math.abs(e.deltaX || 0) > Math.abs(e.deltaY || 0) ? e.deltaX : e.deltaY, deltaMode: e.deltaMode, now: clock() });
    if (!dir) return;
    cvStep(dir);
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
      Object.keys(cvDotEls).forEach(function (id) { var n = cvDotEls[id]; if (n.parentNode) n.parentNode.removeChild(n); });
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
    cvStrip = cvDots = cvMain = cvWheel = cvAdd = cvAddPop = cvLaunch = cvHint = null; cvDotEls = Object.create(null);
  }
