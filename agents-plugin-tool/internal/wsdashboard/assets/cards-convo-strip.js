  // User dots own only #conv-user-dots. The right group belongs to the host.
  var cvStrip = null, cvDots = null, cvMain = null, cvDotEls = Object.create(null), cvWheel = null;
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
        var dot = mk("button", "gal-dot"), close = ibtn("conv-dot-close", "x", wsT("js.card.close"));
        dot.type = "button"; dot.setAttribute("role", "tab"); dot.setAttribute("data-tab-id", tab.id);
        dot.addEventListener("click", function () { cvActivate(tab.id); });
        close.addEventListener("click", function (e) { e.stopPropagation(); cvClose(tab.id); });
        wrap.appendChild(dot); wrap.appendChild(close);
      }
      seen[tab.id] = true;
      var b = wrap.firstChild, refs = G.leaves(tab.root), icon = pageIcon(refs[0]), on = tab.id === cv.active;
      var sig = icon.href + "/" + icon.state;
      if (b.getAttribute("data-icon") !== sig) {
        b.setAttribute("data-icon", sig);
        b.innerHTML = '<svg class="gal-dot-icon ' + icon.state + '" aria-hidden="true"><use href="' + icon.href + '"/></svg>';
      }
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
  function cvStripWheel(e) {
    if (!cv || !cvWheel) return;
    e.preventDefault();
    var dir = cvWheel.wheel({ dy: Math.abs(e.deltaX || 0) > Math.abs(e.deltaY || 0) ? e.deltaX : e.deltaY, deltaMode: e.deltaMode, now: clock() });
    if (dir) cvStep(dir);
  }
  function cvMainClick() { cvActivate(G.CV_MAIN); }
  function cvBindStrip() {
    cvStrip = cvRoot.querySelector('[id="conv-strip"]');
    cvDots = cvRoot.querySelector('[id="conv-user-dots"]');
    cvMain = cvRoot.querySelector('[id="conv-sys-group"] button[data-tab-id="main"]');
    cvWheel = new G.RailWheel();
    cvMain.addEventListener("click", cvMainClick);
    cvStrip.addEventListener("keydown", cvStripKey);
    cvStrip.addEventListener("wheel", cvStripWheel, { passive: false });
  }
  function cvUnbindStrip() {
    if (cvStrip) {
      cvStrip.removeEventListener("keydown", cvStripKey);
      cvStrip.removeEventListener("wheel", cvStripWheel);
      cvMain.removeEventListener("click", cvMainClick);
      Object.keys(cvDotEls).forEach(function (id) { var n = cvDotEls[id]; if (n.parentNode) n.parentNode.removeChild(n); });
    }
    cvStrip = cvDots = cvMain = cvWheel = null; cvDotEls = Object.create(null);
  }
