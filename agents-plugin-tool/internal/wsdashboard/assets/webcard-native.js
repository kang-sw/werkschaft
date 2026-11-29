(function () {
  // The web card's isolated browser (window.WsWebNative), the desktop app's
  // answer for a page that is not on this machine: the card's body is the
  // place of a native child webview (desktop/src/browser.rs) with a profile
  // of its own, never the dashboard's logins. webcard.js routes a card here
  // when its URL is http(s) off this machine and the app's bridge is there;
  // the native side decides what a child may open (https and http to public
  // hosts only), so this module only routes and places.
  //
  // The bridge is the top page's (dashboard-native-browser.js, WsNativeBrowser):
  // a card's frame reaches it on window.top, and it adds the frame elements'
  // offsets. This module hands it the card body's box in this frame's own
  // viewport, cut to what shows, and null whenever the card is not in view
  // or something of this page stands over it:
  //   - the card's gallery page is out of view (inert, translated away), or
  //     the card is folded, scrolled or clipped out (clipping parents cut the
  //     box; nothing left hides the child);
  //   - a modal, a popover, or a drag overlay of this page is up, or a
  //     floating element (a toast, a menu, a tooltip, a non-modal dialog)
  //     overlaps the box: a native child stands over any of them;
  //   - the session frame is hidden (the shell's hide hook calls frameHidden),
  //     or the window is (document.hidden).
  // A child is made only once its box shows, so cards that were restored out
  // of view hold none of the native side's three children. One the native
  // side closed for staying out of view too long ("idle") opens again, at the
  // address it had reached, when the box shows.
  var doc = document, root = doc.documentElement;
  var LOOPBACK = /^(localhost|127\.0\.0\.1|\[::1\])$/i;
  var MODAL = "dialog[open], [aria-modal=\"true\"], [role=\"alertdialog\"], .gal-overlay";
  var FLOATS = ".wstoasts > *, [role=\"menu\"], [role=\"listbox\"], [role=\"tooltip\"], [role=\"dialog\"]";
  // The refusals about the link itself, not about a local or private place.
  var LINK_CODES = { invalid: 1, scheme: 1, credentials: 1, no_host: 1, too_long: 1 };
  var seq = 0, live = [], hiddenFrame = false, raf = 0, wired = false;

  function top() {
    try { return window.top.WsNativeBrowser || null; } catch (e) { return null; }
  }
  function ready() { var t = top(); return !!(t && t.ready()); }
  function onReady(fn) { var t = top(); if (t) t.onReady(fn); }
  function mk(tag, cls, text) {
    var e = doc.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }

  // external tells whether href is an http(s) page off this machine: the
  // pages the isolated browser shows. A loopback host stays the proxy's.
  function external(href) {
    var u;
    try { u = new URL(String(href)); } catch (e) { return false; }
    return (u.protocol === "http:" || u.protocol === "https:") && !LOOPBACK.test(u.hostname);
  }

  // clip returns the part of box ({left, top, right, bottom}) inside every
  // clip box, as {x, y, w, h}, or null when nothing of it is left.
  function clip(box, clips) {
    var l = box.left, t = box.top, r = box.right, b = box.bottom;
    clips.forEach(function (c) {
      l = Math.max(l, c.left); t = Math.max(t, c.top); r = Math.min(r, c.right); b = Math.min(b, c.bottom);
    });
    return r - l >= 1 && b - t >= 1 ? { x: l, y: t, w: r - l, h: b - t } : null;
  }
  // clipsOf lists what cuts an element off: each ancestor that clips its
  // overflow, and the viewport.
  function clipsOf(el) {
    var out = [];
    for (var n = el.parentElement; n && n !== root; n = n.parentElement) {
      var s = window.getComputedStyle(n);
      if (/auto|scroll|hidden|clip/.test(s.overflowX + " " + s.overflowY)) out.push(n.getBoundingClientRect());
    }
    out.push({ left: 0, top: 0, right: window.innerWidth, bottom: window.innerHeight });
    return out;
  }
  // rendered tells whether el takes part in the page: not hidden, laid out,
  // visible and not transparent.
  function rendered(el) {
    if (el.hidden || !el.getClientRects().length) return false;
    var s = window.getComputedStyle(el);
    return s.visibility !== "hidden" && s.display !== "none" && s.opacity !== "0";
  }
  // covered tells whether el, the card's body, is out of reach: off its
  // gallery page, or under a modal, a popover, or a drag.
  function covered(el) {
    if (el.closest("[inert]") || root.hasAttribute("data-gal-away") || root.hasAttribute("data-lifted")) return true;
    if (window.WsCards && typeof window.WsCards.dragging === "function" && window.WsCards.dragging()) return true;
    return Array.prototype.some.call(doc.querySelectorAll(MODAL), rendered);
  }
  // floated tells whether a floating element of this page overlaps box ({x,
  // y, w, h}), other than one that holds el, the card's body.
  function floated(box, el) {
    return Array.prototype.some.call(doc.querySelectorAll(FLOATS), function (f) {
      if (!rendered(f) || (el && f.contains(el))) return false;
      var r = f.getBoundingClientRect();
      return r.right > r.left && r.bottom > r.top && r.left < box.x + box.w && r.right > box.x && r.top < box.y + box.h && r.bottom > box.y;
    });
  }
  // measure is the box of el to hand over, or null to keep the child away.
  function measure(el) {
    if (hiddenFrame || doc.hidden || !el.getClientRects().length || covered(el)) return null;
    var box = clip(el.getBoundingClientRect(), clipsOf(el));
    return box && !floated(box, el) ? box : null;
  }

  function loop() {
    if (raf || hiddenFrame || !live.length) return;
    raf = requestAnimationFrame(function () {
      raf = 0;
      live.slice().forEach(function (c) { c.sync(); });
      loop();
    });
  }
  function syncAll() { live.slice().forEach(function (c) { c.sync(); }); }
  // A frame that unloads takes its children with it.
  function leave() {
    var t = top();
    live = [];
    unwire();
    if (t) t.release(window);
  }
  // The listeners run only while a card holds a native view: wire on the
  // first, unwire when the last goes.
  function wire() {
    if (wired) return;
    wired = true;
    doc.addEventListener("scroll", syncAll, true);
    window.addEventListener("resize", syncAll);
    window.addEventListener("pagehide", leave);
  }
  function unwire() {
    if (!wired) return;
    wired = false;
    doc.removeEventListener("scroll", syncAll, true);
    window.removeEventListener("resize", syncAll);
    window.removeEventListener("pagehide", leave);
  }
  // frameHidden is the shell's word that this frame is hidden or shown.
  function frameHidden(hidden) {
    hiddenFrame = !!hidden;
    live.slice().forEach(function (c) { c.sync(); });
    loop();
  }

  // attach binds a native child to slot, the element whose box it covers;
  // cb takes the child's events ({event: "state" | "blocked" | "error" |
  // "closed", ...}). It returns null without the bridge.
  function attach(slot, cb) {
    var t = top();
    if (!t || !t.ready()) return null;
    // c.id changes with every child: a late word of a closed one is not
    // taken for the new one's.
    var c = { id: "", alive: false, open: false, hold: false, url: "", confirmed: false }, ro = null;
    function unlive() {
      var i = live.indexOf(c);
      if (i >= 0) live.splice(i, 1);
      if (!live.length) unwire();
    }
    function handler(ev) {
      if (ev.event === "state") {
        c.confirmed = true;
        // A child closed for idleness opens again where the page had got to.
        if (typeof ev.url === "string" && external(ev.url)) c.url = ev.url;
      }
      // Evicted for another card's sake: stay closed until asked. Idle: the
      // box was out of view, so open again whenever it shows.
      if (ev.event === "closed") { c.open = false; if (ev.reason === "evicted") c.hold = true; }
      // An error before the first state is the child that never came up.
      if (ev.event === "error" && !c.confirmed) { c.open = false; c.hold = true; }
      cb(ev);
    }
    c.sync = function () {
      if (!c.alive) return;
      var box = measure(slot);
      if (!c.open) {
        if (!box || c.hold) return;
        c.id = "c" + (++seq);
        c.confirmed = false;
        c.open = t.open(window, c.id, c.url, box, handler);
        c.hold = !c.open;
        return;
      }
      t.place(window, c.id, box);
    };
    // start shows url: the child moves to it, or is made once the card shows.
    c.start = function (url) {
      c.url = url;
      c.hold = false;
      if (!c.alive) {
        c.alive = true;
        live.push(c);
        wire();
        if (typeof ResizeObserver === "function") { ro = new ResizeObserver(function () { c.sync(); }); ro.observe(slot); }
      }
      if (c.open) t.navigate(window, c.id, url);
      else c.sync();
      loop();
    };
    c.opened = function () { return c.open; };
    c.back = function () { if (c.open) t.goBack(window, c.id); };
    c.forward = function () { if (c.open) t.goForward(window, c.id); };
    c.reload = function () { if (c.open) t.reload(window, c.id); };
    c.close = function () {
      if (c.open) t.close(window, c.id);
      c.open = c.alive = false;
      if (ro) { ro.disconnect(); ro = null; }
      unlive();
    };
    return c;
  }

  // view is the card's isolated-browser chrome and state: the mode badge,
  // Back and Forward beside the address bar, and the slot the child covers.
  // o: row (the bar's row), bar (its input), body (the card's body), note(text),
  // saved(url) (the card's record follows the page), paint().
  function view(o) {
    var v = { url: "", on: false, c: null };
    var chrome = mk("span", "wc-native");
    var badge = mk("span", "wc-mode", wsT("js.web.native.badge"));
    var back = step("chevron-left", wsT("js.web.native.back"), function () { if (v.c) v.c.back(); });
    var fwd = step("chevron-right", wsT("js.web.native.forward"), function () { if (v.c) v.c.forward(); });
    var slot = mk("div", "wc-native-slot");
    var timer = 0;
    chrome.hidden = slot.hidden = true;
    [badge, back, fwd].forEach(function (n) { chrome.appendChild(n); });
    o.row.insertBefore(chrome, o.bar);
    o.body.appendChild(slot);
    function step(icon, title, run) {
      var b = mk("button", "ibtn");
      b.type = "button";
      b.innerHTML = window.WsCards.icon(icon);
      b.title = title;
      b.setAttribute("aria-label", title);
      b.disabled = true;
      b.addEventListener("click", run);
      return b;
    }
    function say(text, ms) {
      clearTimeout(timer);
      o.note(text);
      if (text && ms) timer = setTimeout(function () { o.note(""); }, ms);
    }
    function failed(code) {
      if (code === "needs_macos_14") return wsT("js.web.native.old");
      if (code === "create_failed" || code === "profile_unavailable") return wsT("js.web.native.fail");
      return wsT("js.web.native.refused");
    }
    function taken(ev) {
      if (ev.event === "state") {
        if (typeof ev.url === "string" && ev.url) {
          if (ev.url !== v.url && external(ev.url)) o.saved(ev.url);
          v.url = ev.url;
        }
        back.disabled = ev.canGoBack !== true;
        fwd.disabled = ev.canGoForward !== true;
        badge.title = typeof ev.title === "string" ? ev.title : "";
        o.paint();
      } else if (ev.event === "blocked") say(wsT(LINK_CODES[ev.code] ? "js.web.native.blocked_link" : "js.web.native.blocked"), 6000);
      else if (ev.event === "error") say(failed(ev.code));
      // An idle close is the native side's housekeeping: nothing to tell.
      else if (ev.event === "closed" && ev.reason === "evicted") say(wsT("js.web.native.evicted"));
    }
    // show puts the card on url in the isolated browser (the one child it
    // holds moves there), or says what to do without the bridge.
    v.show = function (url) {
      v.on = true;
      v.url = url;
      chrome.hidden = !ready();
      if (!ready()) {
        slot.hidden = true;
        say(wsT("js.web.native.plain"));
        if (!v.waiting) {
          v.waiting = true;
          onReady(function () { v.waiting = false; if (v.on && !v.c) v.show(v.url); });
        }
        return;
      }
      slot.hidden = false;
      say("");
      if (!v.c) v.c = attach(slot, taken);
      if (v.c) v.c.start(url);
      o.paint();
    };
    v.live = function () { return !!(v.c && v.c.opened()); };
    v.reload = function () { if (v.c) { say(""); v.c.reload(); } };
    v.stop = function () {
      v.on = false;
      clearTimeout(timer);
      if (v.c) v.c.close();
      v.c = null;
      chrome.hidden = slot.hidden = true;
    };
    return v;
  }

  window.WsWebNative = { external: external, ready: ready, attach: attach, view: view, frameHidden: frameHidden, clip: clip, measure: measure, covered: covered, floated: floated };
})();
