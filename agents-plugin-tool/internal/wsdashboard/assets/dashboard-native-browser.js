(function () {
  // WsNativeBrowser is the top page's end of the desktop app's isolated
  // browser (desktop/src/browser.rs). Only the top page has the native
  // bridge (window.wsDaemonNativeBrowser, injected by the app into the
  // dashboard's top frame alone), and a web card lives in a session frame
  // inside it, so the card's frame calls this relay on window.top.
  //
  // A native child is a window of its own laid over the page, which no
  // z-index lowers, so the relay keeps each one where its card's body is and
  // takes it away whenever something of the page would stand over it:
  //   - the frame hands over the card body's box in its own viewport
  //     (webcard-native.js already took it out when the card is not in
  //     view); the relay adds the frame elements' offsets up to this top
  //     window, clips it to this window, and rounds it;
  //   - a popover of the shell (data-fpopover), a modal backdrop
  //     (data-fdim), the rail overlay, an open dialog, an aria-modal or
  //     alertdialog element hide every child while they show, wherever they
  //     are; a floating element (a toast, a menu, a listbox, a tooltip, a
  //     non-modal dialog) hides it only while it overlaps the child's box;
  //   - a frame that is not shown (the shell switched sessions, or has it
  //     staged: hidden, not yet revealed) hides its children, and a frame the
  //     shell drops (past the session cache) or that unloads closes them
  //     (release), so none outlives its card;
  //   - a hidden window hides every child: wsTopVisible (dashboard.js), which
  //     sees past a stale document.hidden after a macOS Space switch, and a
  //     visibility change or the native shell's nudge (revive) places them
  //     all again.
  // Ids are the frame's own, made global here by a per-frame prefix; the
  // native side holds at most three children and closes the least recently
  // used one (the card is told).
  if (window !== window.top) return;
  var doc = document, root = doc.documentElement;
  var entries = new Map(), frames = new WeakMap(), nframe = 0, listening = false;
  var MODAL = "dialog[open], [aria-modal=\"true\"], [role=\"alertdialog\"], .gal-overlay";
  var FLOATS = ".wstoasts > *, [role=\"menu\"], [role=\"listbox\"], [role=\"tooltip\"], [role=\"dialog\"]";
  var rootWatch = null, subtreeWatch = null, visWatch = false;

  function bridge() { return window.wsDaemonNativeBrowser || null; }
  function frame(win) {
    var f = frames.get(win);
    if (!f) { f = { n: ++nframe, hidden: false }; frames.set(win, f); }
    return f;
  }
  // rendered tells whether el takes part in the page: not hidden, laid out,
  // visible and not transparent.
  function rendered(el) {
    if (el.hidden || !el.getClientRects().length) return false;
    var s = window.getComputedStyle(el);
    return s.visibility !== "hidden" && s.display !== "none" && s.opacity !== "0";
  }
  // modal tells whether something of this page stands over every frame.
  function modal() {
    if (root.hasAttribute("data-fpopover") || root.hasAttribute("data-fdim") || root.classList.contains("rail-open")) return true;
    return Array.prototype.some.call(doc.querySelectorAll(MODAL), rendered);
  }
  // floated tells whether a floating element of this page overlaps r ({x, y,
  // w, h} in this window), other than one that holds the frame itself.
  function floated(r, within) {
    return Array.prototype.some.call(doc.querySelectorAll(FLOATS), function (el) {
      if (!rendered(el) || (within && el.contains(within))) return false;
      var f = el.getBoundingClientRect();
      return f.right > f.left && f.bottom > f.top && f.left < r.x + r.w && f.right > r.x && f.top < r.y + r.h && f.bottom > r.y;
    });
  }

  // translate maps box ({x, y, w, h} in the innermost frame's viewport) up
  // through chain (the frame elements' measures, innermost first: {left,
  // top, width, height, clientLeft, clientTop, offsetWidth, offsetHeight})
  // to this window, then keeps what lies inside view ({w, h}). It returns
  // the box in whole px, or null when nothing of it is left.
  function translate(chain, box, view) {
    var x = box.x, y = box.y, w = box.w, h = box.h;
    for (var i = 0; i < chain.length; i++) {
      var c = chain[i];
      var sx = c.offsetWidth ? c.width / c.offsetWidth : 1, sy = c.offsetHeight ? c.height / c.offsetHeight : 1;
      x = c.left + (c.clientLeft + x) * sx;
      y = c.top + (c.clientTop + y) * sy;
      w *= sx; h *= sy;
    }
    var l = Math.max(0, x), t = Math.max(0, y), r = Math.min(view.w, x + w), b = Math.min(view.h, y + h);
    l = Math.round(l); t = Math.round(t); r = Math.round(r); b = Math.round(b);
    return r - l >= 1 && b - t >= 1 ? { x: l, y: t, w: r - l, h: b - t } : null;
  }
  // chainOf measures the frame elements from win up to this window, or
  // returns null when one of them is not on screen (an iframe the shell has
  // staged is visibility:hidden until it reveals it). chain.outer is the
  // outermost frame element.
  function chainOf(win) {
    var out = [];
    for (var cur = win; cur !== window; cur = cur.parent) {
      var fe = cur.frameElement;
      if (!fe || !rendered(fe)) return null;
      var r = fe.getBoundingClientRect();
      out.push({ left: r.left, top: r.top, width: r.width, height: r.height, clientLeft: fe.clientLeft, clientTop: fe.clientTop, offsetWidth: fe.offsetWidth, offsetHeight: fe.offsetHeight });
      out.outer = fe;
    }
    return out;
  }
  // shown tells whether the window is on screen: dashboard.js's corrected
  // state where it is loaded, else the document's own.
  function shown() {
    return typeof window.wsTopVisible === "function" ? window.wsTopVisible() === true : !doc.hidden;
  }
  // place is where an entry's child stands now, or null to hide it.
  function place(e) {
    if (!e.box || frame(e.win).hidden || !shown() || modal()) return null;
    var chain, r;
    try { chain = chainOf(e.win); } catch (x) { return null; }
    r = chain && translate(chain, e.box, { w: window.innerWidth, h: window.innerHeight });
    return r && !floated(r, chain.outer) ? r : null;
  }
  function key(r) { return r ? r.x + "," + r.y + "," + r.w + "," + r.h : ""; }

  // apply sends what changed since the last time: a new box before the
  // child shows (so it never flashes at its old place), the hide when it
  // goes away.
  function apply(e) {
    var b = bridge();
    if (!b || e.gone) return;
    var r = place(e), k = key(r);
    if (k === e.sent) return;
    var was = e.sent;
    e.sent = k;
    if (r) {
      b.setBounds(e.gid, r);
      if (!was) b.setVisible(e.gid, true);
    } else b.setVisible(e.gid, false);
  }
  function reapply() { entries.forEach(apply); }

  function route(s) {
    var e = entries.get(s.id);
    if (!e) return;
    if (s.event === "closed") { e.gone = true; entries.delete(s.id); }
    var out = Object.assign({}, s, { id: e.id });
    try { e.cb(out); } catch (x) { /* the card's own failure */ }
    if (!entries.size) unwatch();
  }
  // The page's visibility events are listened to while a child exists, as
  // the observers are.
  function watch() {
    if (!bridge()) return;
    if (!listening) { listening = true; bridge().onState(route); }
    if (!visWatch) {
      visWatch = true;
      doc.addEventListener("visibilitychange", reapply);
      doc.addEventListener("ws-page-visibility", reapply);
    }
    if (rootWatch || typeof MutationObserver !== "function") return;
    rootWatch = new MutationObserver(reapply);
    rootWatch.observe(root, { attributes: true, attributeFilter: ["data-fpopover", "data-fdim", "class"] });
    subtreeWatch = new MutationObserver(reapply);
    subtreeWatch.observe(root, { attributes: true, subtree: true, attributeFilter: ["open", "aria-modal", "hidden"] });
  }
  function unwatch() {
    if (rootWatch) { rootWatch.disconnect(); rootWatch = null; }
    if (subtreeWatch) { subtreeWatch.disconnect(); subtreeWatch = null; }
    if (visWatch) {
      visWatch = false;
      doc.removeEventListener("visibilitychange", reapply);
      doc.removeEventListener("ws-page-visibility", reapply);
    }
  }
  function entry(win, id) { return entries.get("f" + frame(win).n + "-" + id) || null; }
  function shut(e) {
    if (e.gone) return;
    e.gone = true;
    entries.delete(e.gid);
    var b = bridge();
    if (b) b.close(e.gid);
    if (!entries.size) unwatch();
  }

  window.WsNativeBrowser = {
    ready: function () { return !!bridge(); },
    // onReady runs fn once the app's bridge is there: the app injects it
    // after the page has loaded, so a restored card meets it late.
    onReady: function (fn) {
      if (bridge()) fn();
      else doc.addEventListener("ws-daemon-native-browser-ready", function () { fn(); }, { once: true });
    },
    // open makes the child for the page url at box (the card's body in win's
    // viewport; hidden while box is null). cb takes {id, event, ...} for the
    // child's state, blocked URLs, errors and its closing.
    open: function (win, id, url, box, cb) {
      var b = bridge();
      if (!b) return false;
      var gid = "f" + frame(win).n + "-" + id;
      var e = { gid: gid, win: win, id: id, cb: cb, box: box || null, sent: "", gone: false };
      var r = place(e);
      entries.set(gid, e);
      watch();
      e.sent = key(r);
      var sent = b.open(gid, url, r || { x: 0, y: 0, w: 0, h: 0 }, !!r);
      if (!sent) shut(e);
      return sent;
    },
    place: function (win, id, box) {
      var e = entry(win, id);
      if (!e) return;
      e.box = box || null;
      apply(e);
    },
    navigate: function (win, id, url) { var e = entry(win, id); if (e && bridge()) bridge().navigate(e.gid, url); },
    goBack: function (win, id) { var e = entry(win, id); if (e && bridge()) bridge().goBack(e.gid); },
    goForward: function (win, id) { var e = entry(win, id); if (e && bridge()) bridge().goForward(e.gid); },
    reload: function (win, id) { var e = entry(win, id); if (e && bridge()) bridge().reload(e.gid); },
    close: function (win, id) { var e = entry(win, id); if (e) shut(e); },
    // release closes every child of win: its page unloads, or the shell
    // drops the frame.
    release: function (win) {
      Array.from(entries.values()).filter(function (e) { return e.win === win; }).forEach(shut);
    },
    // frameShown tells whether the shell shows win: a frame it hides takes
    // its children out of sight until it shows it again.
    frameShown: function (win, shown) {
      frame(win).hidden = !shown;
      entries.forEach(function (e) { if (e.win === win) apply(e); });
    },
    // revive places every child again: the native shell's visibility nudge
    // (dashboard.js), which no page event announces.
    revive: reapply,
    translate: translate,
    count: function () { return entries.size; }
  };
})();
