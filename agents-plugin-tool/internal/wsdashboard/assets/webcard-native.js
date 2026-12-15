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
  //   - the card's gallery page, or the Main Board under a docked page, is
  //     inert, or the card is folded, scrolled or clipped out (clipping
  //     parents cut the box; nothing left hides the child), or not visible
  //     (the file preview hides the board and the gallery by visibility);
  //   - a modal, a popover, a drag overlay or another card's sheet
  //     ([data-max] over .bc-scrim) is up, or a floating element (a toast, a
  //     menu, a tooltip, a non-modal dialog) overlaps the box: a native child
  //     stands over any of them. A card that is itself maximized is fixed over
  //     the page, so what holds it clips nothing;
  //   - the session frame is hidden (the shell's hide hook calls frameHidden),
  //     or the window is: the top page's wsTopVisible (dashboard.js), which
  //     sees past a stale document.hidden after a macOS Space switch.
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
  var seq = 0, live = [], hiddenFrame = false, raf = 0, rafGen = 0, wired = false;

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
  // maxed tells whether n is a maximized sheet (cards-sheet.js): fixed over
  // the page, out of its board column's and gallery's clips.
  function maxed(n) { return !!(n.hasAttribute && n.hasAttribute("data-max")); }
  // clipsOf lists what cuts an element off: each ancestor that clips its
  // overflow, up to a maximized sheet that holds it, and the viewport.
  function clipsOf(el) {
    var out = [];
    for (var n = el.parentElement; n && n !== root; n = n.parentElement) {
      var s = window.getComputedStyle(n);
      if (/auto|scroll|hidden|clip/.test(s.overflowX + " " + s.overflowY)) out.push(n.getBoundingClientRect());
      if (maxed(n)) break;
    }
    out.push({ left: 0, top: 0, right: window.innerWidth, bottom: window.innerHeight });
    return out;
  }
  // sheeted tells whether another card's sheet stands over el: a sheet is up
  // (data-board-max, or its scrim shows) and none holds el.
  function sheeted(el) {
    if (!root.hasAttribute("data-board-max") && !doc.querySelector("body > .bc-scrim:not([hidden])")) return false;
    for (var n = el; n && n !== root; n = n.parentElement) if (maxed(n)) return false;
    return true;
  }
  // shown tells whether the window is on screen: the top page's corrected
  // state where it has one, else this document's own.
  function shown() {
    try { var t = window.top; if (t && typeof t.wsTopVisible === "function") return t.wsTopVisible() === true; } catch (e) { /* cross-origin top */ }
    return !doc.hidden;
  }
  // rendered tells whether el takes part in the page: not hidden, laid out,
  // visible and not transparent.
  function rendered(el) {
    if (el.hidden || !el.getClientRects().length) return false;
    var s = window.getComputedStyle(el);
    return s.visibility !== "hidden" && s.display !== "none" && s.opacity !== "0";
  }
  // covered tells whether el, the card's body, is out of reach: off its
  // gallery page or on the Main Board a docked page stands over (both inert;
  // data-gal-away alone says nothing of a docked card, which stays in view),
  // or under a modal, another card's sheet, a popover, or a drag.
  function covered(el) {
    if (el.closest("[inert]") || root.hasAttribute("data-lifted") || sheeted(el)) return true;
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
    if (hiddenFrame || !shown() || !el.getClientRects().length) return null;
    var vis = window.getComputedStyle(el).visibility;
    if (vis === "hidden" || vis === "collapse" || covered(el)) return null;
    var box = clip(el.getBoundingClientRect(), clipsOf(el));
    return box && !floated(box, el) ? box : null;
  }

  function cancelRaf() {
    rafGen++;
    if (raf && typeof cancelAnimationFrame === "function") cancelAnimationFrame(raf);
    raf = 0;
  }
  function loop() {
    if (raf || hiddenFrame || !live.length) return;
    var gen = ++rafGen;
    raf = requestAnimationFrame(function () {
      if (gen !== rafGen) return;
      raf = 0;
      live.slice().forEach(function (c) { c.sync(); });
      loop();
    });
  }
  function syncAll() { live.slice().forEach(function (c) { c.sync(); }); }
  // revive places every child again and restarts the loop: the page's
  // visibility changed (visibilitychange, ws-page-visibility) or the native
  // shell nudged it after a Space switch (dashboard.js), when a frame
  // WKWebView held back may have left the loop's frame pending.
  function revive() {
    cancelRaf();
    syncAll();
    loop();
  }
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
    doc.addEventListener("visibilitychange", revive);
    doc.addEventListener("ws-page-visibility", revive);
    window.addEventListener("resize", syncAll);
    window.addEventListener("pagehide", leave);
  }
  function unwire() {
    cancelRaf();
    if (!wired) return;
    wired = false;
    doc.removeEventListener("scroll", syncAll, true);
    doc.removeEventListener("visibilitychange", revive);
    doc.removeEventListener("ws-page-visibility", revive);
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
    var c = { id: "", alive: false, open: false, hold: false, crashed: false, url: "", confirmed: false }, ro = null, placing = false;
    function unlive() {
      var i = live.indexOf(c);
      if (i >= 0) live.splice(i, 1);
      if (!live.length) unwire();
    }
    function enlist() {
      if (live.indexOf(c) < 0) live.push(c);
      placing = true;
      wire();
      if (!ro && typeof ResizeObserver === "function") {
        var obs = new ResizeObserver(function () {
          if (placing && ro === obs) c.sync();
        });
        ro = obs;
        obs.observe(slot);
      }
    }
    // Retire active placement and observation while keeping the controller
    // alive so explicit start() or reload() can reopen the card.
    function park() {
      placing = false;
      if (ro) { ro.disconnect(); ro = null; }
      unlive();
    }
    function handler(ev) {
      if (!ev || (ev.id && ev.id !== c.id)) return;
      if (c.crashed && ev.event !== "closed") return;
      if (ev.event === "state") {
        c.confirmed = true;
        // A child closed for idleness opens again where the page had got to.
        if (typeof ev.url === "string" && external(ev.url)) c.url = ev.url;
      }
      // Evicted for another card's sake, or after a renderer crash: stay closed
      // until asked. Idle on a healthy card: open again whenever it shows.
      if (ev.event === "closed") {
        c.open = false;
        c.id = "";
        if (ev.reason === "evicted" || c.crashed) c.hold = true;
        if (c.crashed && c.hold) park();
      }
      if (ev.event === "error") {
        if (ev.code === "renderer-crashed") {
          c.crashed = true;
          c.hold = true;
          if (!c.open) park();
        } else if (!c.confirmed) {
          // An error before the first state is the child that never came up.
          c.open = false;
          c.hold = true;
        }
      }
      cb(ev);
    }
    c.sync = function () {
      if (!c.alive || !placing || (!c.open && c.hold)) return;
      var box = measure(slot);
      if (!c.open) {
        if (!box) return;
        c.id = "c" + (++seq);
        c.confirmed = false;
        c.open = t.open(window, c.id, c.url, box, handler);
        if (!c.open) c.id = "";
        c.hold = !c.open;
        return;
      }
      t.place(window, c.id, box);
    };
    // start shows url: the child moves to it, or is made once the card shows.
    c.start = function (url) {
      c.url = url;
      c.hold = false;
      c.crashed = false;
      if (!c.open) c.id = "";
      c.alive = true;
      enlist();
      if (c.open) t.navigate(window, c.id, url);
      else c.sync();
      loop();
    };
    c.opened = function () { return c.open; };
    c.back = function () { if (c.open && !c.crashed) t.goBack(window, c.id); };
    c.forward = function () { if (c.open && !c.crashed) t.goForward(window, c.id); };
    c.reload = function () {
      if (!c.alive) return;
      c.hold = false;
      c.crashed = false;
      if (c.open) { enlist(); t.reload(window, c.id); return; }
      c.id = "";
      if (c.url) { enlist(); c.sync(); loop(); }
    };
    c.close = function () {
      if (c.open) t.close(window, c.id);
      c.open = c.alive = false;
      c.id = "";
      park();
    };
    return c;
  }

  // view is the card's isolated-browser chrome and state: the mode badge,
  // Back and Forward beside the address bar, and the slot the child covers.
  // o: row (the bar's row), bar (its input), body (the card's body), note(text),
  // saved(url) (the card's record follows the page), paint().
  function view(o) {
    var v = { url: "", on: false, crashed: false, c: null };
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
      if (code === "renderer-crashed") return wsT("js.web.native.crashed");
      if (code === "needs_macos_14") return wsT("js.web.native.old");
      if (code === "create_failed" || code === "profile_unavailable") return wsT("js.web.native.fail");
      return wsT("js.web.native.refused");
    }
    function taken(ev) {
      if (ev.event === "state") {
        v.crashed = false;
        if (typeof ev.url === "string" && ev.url) {
          if (ev.url !== v.url && external(ev.url)) o.saved(ev.url);
          v.url = ev.url;
        }
        back.disabled = ev.canGoBack !== true;
        fwd.disabled = ev.canGoForward !== true;
        badge.title = typeof ev.title === "string" ? ev.title : "";
        o.paint();
      } else if (ev.event === "blocked") {
        if (!v.crashed) say(wsT(LINK_CODES[ev.code] ? "js.web.native.blocked_link" : "js.web.native.blocked"), 6000);
      } else if (ev.event === "error") {
        if (ev.code === "renderer-crashed") {
          v.crashed = true;
          back.disabled = true;
          fwd.disabled = true;
          say(failed(ev.code));
        } else if (!v.crashed) {
          say(failed(ev.code));
        }
      // An idle close is the native side's housekeeping: nothing to tell.
      } else if (ev.event === "closed" && ev.reason === "evicted" && !v.crashed) say(wsT("js.web.native.evicted"));
    }
    // show puts the card on url in the isolated browser (the one child it
    // holds moves there), or says what to do without the bridge.
    v.show = function (url) {
      v.on = true;
      v.crashed = false;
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
    v.reload = function () { if (v.c) { v.crashed = false; say(""); v.c.reload(); } };
    v.stop = function () {
      v.on = false;
      v.crashed = false;
      clearTimeout(timer);
      if (v.c) v.c.close();
      v.c = null;
      chrome.hidden = slot.hidden = true;
    };
    return v;
  }

  window.WsWebNative = { external: external, ready: ready, attach: attach, view: view, frameHidden: frameHidden, revive: revive, clip: clip, measure: measure, covered: covered, floated: floated };
})();
