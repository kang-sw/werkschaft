(function () {
  // Installed in both documents. Each owns the measurements in its viewport.
  var doc = document, root = doc.documentElement;
  var MODAL = 'dialog:modal, [aria-modal="true"], [role="alertdialog"]';
  // The shell bridge reports a single dim to the shell. Here only the owning
  // document can distinguish the sheet above .bc-scrim from cards below it.
  var DIM = ".tk-iwin-back, .gwin-back, .wbv, .wsv-fullscreen, .bc-scrim, .d-tm-back, .au-scrim, .ssu-back.open";
  var FLOATS = '.wstoasts > *, [role="menu"], [role="listbox"], [role="tooltip"], [role="dialog"]';
  var LAYERS = '[aria-modal="true"], [role="alertdialog"], ' + DIM + ", " + FLOATS +
    ", dialog[open], [popover], .rpop, .lmenu, .lmenu-tooltip, .wcam-layer, .tk-drawer, .tk-dr-clip, #ec-add-popover," +
    " .bgpop, .xpeek, .bpc-pop, .icapsule-pop, .gal-overlay, .gal-pop, .rail, .rscrim, .rc-scrim, .rc-drawer, .d-hire-scrim";
  function rendered(el) {
    if (el.hidden || !el.getClientRects().length) return false;
    var s = window.getComputedStyle(el);
    return s.visibility !== "hidden" && s.visibility !== "collapse" && s.display !== "none" && s.opacity !== "0";
  }
  function overlaps(r, f) {
    return f.right > f.left && f.bottom > f.top && f.left < r.x + r.w && f.right > r.x && f.top < r.y + r.h && f.bottom > r.y;
  }
  function covers(layers, r, within) {
    var sheet = within && within.closest("[data-max]");
    return layers.some(function (el) {
      if ((within && el.contains(within)) || !rendered(el)) return false;
      if (el.matches(MODAL)) return true;
      if (el.matches(DIM)) return !(sheet && el.matches(".bc-scrim"));
      if (!overlaps(r, el.getBoundingClientRect())) return false;
      // A sheet is fixed at --z-modal. Ignore ordinary page floats below
      // it, but keep its own menus and popovers in the browser's top layer.
      if (sheet && !sheet.contains(el) && !el.matches(":popover-open")) {
        var panel = within.closest(".bc-in") || sheet;
        if ((Number(window.getComputedStyle(el).zIndex) || 0) < Number(window.getComputedStyle(panel).zIndex)) return false;
      }
      return true;
    });
  }

  // Cache matching nodes across scroll and resize. Only membership changes
  // invalidate the selector scan. A class removal must wake us even when
  // the element does not match any more.
  function watch(client) {
    var job = { owner: client, key: "geometry" }, stopped = false;
    var layers = null, targets = new Set(), checkMotion = true;
    var resize = new ResizeObserver(schedule);
    function schedule() {
      if (!stopped) window.wsReadPhase(read, job);
    }
    function read() {
      if (stopped) return;
      if (!layers) layers = Array.from(doc.querySelectorAll(LAYERS));
      // Build one deduplicated snapshot for the observer diff. Ancestors
      // matter even if the slot size stays fixed (gallery slides, clipping).
      var nodes = [];
      client.anchors().concat(layers).forEach(function (el) {
        for (var n = el; n; n = n.parentElement) nodes.push(n);
      });
      var next = new Set(nodes), moving = false;
      next.forEach(function (el) {
        // A detach can swallow end events. Check actual motion on attachment
        // and motion events, then only while a finite effect is running.
        if (moving || (!checkMotion && targets.has(el))) return;
        moving = el.getAnimations().some(function (a) {
          if (a.playState !== "running" || a.pending || a.playbackRate === 0) return false;
          // A rising .xpeek can first measure transparent. Recheck it as it
          // moves, without following infinite indicators like .spin.
          return a.transitionProperty || (a.animationName && a.effect && Number.isFinite(a.effect.getComputedTiming().endTime));
        });
      });
      checkMotion = moving;
      var apply = client.read(layers);
      window.wsWritePhase(function () {
        if (stopped) return;
        targets.forEach(function (el) { if (!next.has(el)) resize.unobserve(el); });
        next.forEach(function (el) { if (!targets.has(el)) resize.observe(el); });
        targets = next;
        apply();
        if (moving) schedule();
      }, job);
    }
    function affected(el) {
      return el === root || targets.has(el) || el.matches(LAYERS);
    }
    function containsLayer(n) {
      return n.nodeType === 1 && (n.matches(LAYERS) || n.querySelector(LAYERS));
    }
    var mutations = new MutationObserver(function (records) {
      if (stopped) return;
      var dirty = false;
      for (var i = 0; i < records.length; i++) {
        var rec = records[i], el = rec.target;
        if (rec.type === "childList") {
          // A decoded still is absolutely positioned inside the slot. Its
          // insertion/removal cannot move any anchor or introduce a layer.
          if (el.matches(".wc-native-slot")) continue;
          if (targets.has(el)) dirty = true;
          if (Array.prototype.some.call(rec.addedNodes, containsLayer) ||
              Array.prototype.some.call(rec.removedNodes, containsLayer) || el.matches(".wstoasts")) {
            layers = null;
            dirty = true;
          }
        } else if (affected(el)) {
          dirty = true;
          if (rec.attributeName !== "style" && rec.attributeName !== "hidden" &&
              (el.matches(LAYERS) || (layers && layers.indexOf(el) >= 0))) layers = null;
        }
      }
      if (dirty) schedule();
    });
    mutations.observe(root, { childList: true, attributes: true, subtree: true, attributeFilter: [
      "class", "style", "hidden", "inert", "role", "open", "aria-modal", "popover", "data-fpopover", "data-fdim",
      "data-lifted", "data-max", "data-board-max", "data-file-preview", "data-overview", "data-bdrag", "data-size",
      "data-active", "data-gal-away", "data-gal-pull", "data-rail-collapsed", "data-docked", "data-pincol",
      "data-gal", "data-tab", "data-overview-preview", "data-stage-fill", "data-fscrolled", "data-mode"
    ] });
    function motion(event) {
      if (!affected(event.target)) return;
      checkMotion = true;
      schedule();
    }
    function scroll(target) { if (target === doc || targets.has(target)) schedule(); }
    var events = ["transitionrun", "transitionstart", "transitionend", "transitioncancel",
      "animationstart", "animationend", "animationcancel", "toggle"];
    events.forEach(function (name) { doc.addEventListener(name, motion, true); });
    window.wsDashboardScroll.add(scroll);
    window.addEventListener("resize", schedule);
    return {
      schedule: schedule,
      stop: function () {
        stopped = true;
        window.wsLayoutScheduler.cancelOwner(client);
        resize.disconnect();
        mutations.disconnect();
        events.forEach(function (name) { doc.removeEventListener(name, motion, true); });
        window.wsDashboardScroll.delete(scroll);
        window.removeEventListener("resize", schedule);
      }
    };
  }
  window.WsNativeGeometry = { watch: watch, covers: covers };
  if (window !== window.top) return;

  // Only the top page owns the native bridge. It translates frame boxes
  // and combines owner cover with top-page cover before sending to main.
  var entries = new Map(), frames = new WeakMap(), nframe = 0, listening = false;
  var geometry = null, visWatch = false;
  var LEGACY_MODAL = 'dialog[open], [aria-modal="true"], [role="alertdialog"], .gal-overlay';
  // Older preloads can relay the new host's declaration but strip the key
  // from open. The v2 preload ships all methods together.
  function v2() {
    var b = bridge();
    return window.WsDesktopCaps.has("browser.v2") && !!b && typeof b.setCover === "function";
  }

  function bridge() { return window.wsDaemonNativeBrowser || null; }
  function frame(win) {
    var f = frames.get(win);
    if (!f) { f = { n: ++nframe, hidden: false }; frames.set(win, f); }
    return f;
  }
  // modal tells whether something of this page stands over every frame.
  function modal() {
    if (root.hasAttribute("data-fpopover") || root.hasAttribute("data-fdim") || root.classList.contains("rail-open")) return true;
    return Array.prototype.some.call(doc.querySelectorAll(LEGACY_MODAL), rendered);
  }
  // floated tells whether a floating element of this page overlaps r ({x, y,
  // w, h} in this window), other than one that holds the frame itself.
  function floated(r, within) {
    return Array.prototype.some.call(doc.querySelectorAll(FLOATS), function (el) {
      if (!rendered(el) || (within && el.contains(within))) return false;
      var f = el.getBoundingClientRect();
      return overlaps(r, f);
    });
  }

  // translate maps box ({x, y, w, h} in the innermost frame's viewport) up
  // through chain (the frame elements' measures, innermost first: {left,
  // top, width, height, clientLeft, clientTop, offsetWidth, offsetHeight})
  // to this window, then keeps what lies inside view ({w, h}). It returns
  // the box in whole px, or null when nothing of it is left.
  function translate(chain, box, view) {
    return project(chain, box, view).bounds;
  }
  function project(chain, box, view) {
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
    if (!(r > l && b > t)) return { bounds: null };
    // Undo the iframe offsets and scales for the image in the owner
    // document. Window clipping can trim an already clipped slot again.
    return {
      bounds: { x: l, y: t, w: r - l, h: b - t },
      // CSS units per top-page pixel and the window edges in the owner.
      viewport: { dx: box.w / w, dy: box.h / h,
        left: box.x - x * box.w / w, right: box.x + (view.w - x) * box.w / w,
        top: box.y - y * box.h / h, bottom: box.y + (view.h - y) * box.h / h },
      local: { x: box.x + (l - x) * box.w / w, y: box.y + (t - y) * box.h / h,
        w: (r - l) * box.w / w, h: (b - t) * box.h / h }
    };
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
  function place(e, layers) {
    if (!e.box || frame(e.win).hidden || !shown() || (!e.cardKey && modal())) return null;
    var chain;
    try { chain = chainOf(e.win); } catch (x) { return null; }
    var placement = chain && project(chain, e.box, { w: window.innerWidth, h: window.innerHeight });
    var r = placement && placement.bounds;
    if (!r || (!e.cardKey && floated(r, chain.outer))) return null;
    placement.covered = !!e.cardKey && (e.covered || covers(layers, r, chain.outer));
    return placement;
  }
  function key(r) { return r ? r.x + "," + r.y + "," + r.w + "," + r.h : ""; }

  // A cover leaves the child logically visible. On a true hide, leave the
  // old cover in place until the next bounds and cover precede the show.
  function apply(e, placement) {
    var b = bridge();
    if (!b || e.gone) return;
    var r = placement && placement.bounds, k = key(r), was = e.sent;
    var covered = !!(placement && placement.covered);
    e.sent = k;
    if (e.cardKey && e.placed) e.placed(placement && placement.local, placement && placement.viewport);
    if (e.pending) {
      e.pending = false;
      e.sentCover = covered;
      var bounds = r || { x: 0, y: 0, w: 0, h: 0 };
      var sent = e.cardKey ? b.open(e.gid, e.url, bounds, !!r, e.cardKey, covered) : b.open(e.gid, e.url, bounds, !!r);
      if (!sent) {
        shut(e);
        e.cb({ id: e.id, event: "error", code: "create_failed" });
      }
    } else if (r) {
      if (was !== k) b.setBounds(e.gid, r);
      if (e.cardKey && covered !== e.sentCover) {
        e.sentCover = covered;
        b.setCover(e.gid, covered);
      }
      if (!was) b.setVisible(e.gid, true);
    } else if (was) b.setVisible(e.gid, false);
  }
  var relay = {
    anchors: function () {
      var elements = [];
      entries.forEach(function (e) {
        if (!frame(e.win).hidden && e.win !== window && e.win.frameElement) elements.push(e.win.frameElement);
      });
      return elements;
    },
    read: function (layers) {
      var placements = Array.from(entries.values(), function (e) {
        return { child: e, box: e.box, place: place(e, layers) };
      });
      return function () {
        placements.forEach(function (p) {
          if (p.child.box === p.box && !frame(p.child.win).hidden && shown()) apply(p.child, p.place);
        });
      };
    }
  };
  function reapply() {
    var visible = shown(), active = false;
    entries.forEach(function (e) {
      if (visible && !frame(e.win).hidden && e.box) active = true;
      else apply(e, null);
    });
    if (active) {
      if (!geometry) geometry = watch(relay);
      geometry.schedule();
    } else if (geometry) {
      geometry.stop();
      geometry = null;
    }
  }
  function leave() { Array.from(entries.values()).forEach(shut); }

  function route(s) {
    var e = entries.get(s.id);
    if (!e) return;
    if (s.event === "closed") { e.gone = true; entries.delete(s.id); }
    // The click in a native view never bubbles into another document.
    // Dismiss its peers without forwarding any page or selection metadata.
    if (e.cardKey && (s.event === "focus" || s.event === "focus-address" || s.event === "context-menu")) {
      entries.forEach(function (other) {
        if (other === e || !other.cardKey || other.pending) return;
        try { other.cb({ id: other.id, event: "focus" }); } catch (x) { /* unloading */ }
      });
    }
    var out = Object.assign({}, s, { id: e.id });
    try { e.cb(out); } catch (x) { /* the card's own failure */ }
    if (e.gone) unwatch();
  }
  function listen() {
    if (!listening) { listening = true; bridge().onState(route); }
    if (visWatch) return;
    visWatch = true;
    doc.addEventListener("visibilitychange", reapply);
    doc.addEventListener("ws-page-visibility", reapply);
    window.addEventListener("pagehide", leave);
  }
  function unwatch() {
    reapply();
    if (entries.size || !visWatch) return;
    visWatch = false;
    doc.removeEventListener("visibilitychange", reapply);
    doc.removeEventListener("ws-page-visibility", reapply);
    window.removeEventListener("pagehide", leave);
  }
  function entry(win, id) { return entries.get("f" + frame(win).n + "-" + id) || null; }
  function keyed(win, id) {
    var e = entry(win, id);
    return e && e.cardKey && !e.pending && v2() && bridge() ? e : null;
  }
  function shut(e) {
    if (e.gone) return;
    e.gone = true;
    entries.delete(e.gid);
    var b = bridge();
    if (e.cardKey && e.placed) {
      try { e.placed(null); } catch (x) { /* unloading */ }
    }
    if (b && !e.pending) b.close(e.gid);
    unwatch();
  }

  window.WsNativeBrowser = {
    ready: function () { return !!bridge(); },
    // onReady runs fn once the app's bridge is there: the app injects it
    // after the page has loaded, so a restored card meets it late.
    onReady: function (fn) {
      if (bridge()) fn();
      else doc.addEventListener("ws-daemon-native-browser-ready", function () { fn(); }, { once: true });
    },
    v2: v2,
    // Accept the intent now. The top document reads the iframe chain in
    // its own phase, so a failed bridge send is reported through cb.
    open: function (win, id, url, box, cb, cardKey, covered, placed) {
      if (!bridge()) return false;
      var gid = "f" + frame(win).n + "-" + id;
      var e = { gid: gid, win: win, id: id, cb: cb, box: box || null, sent: "", gone: false,
        url: url, pending: true, cardKey: cardKey && v2() ? cardKey : null, covered: !!covered, placed: placed };
      entries.set(gid, e);
      listen();
      reapply();
      return !e.gone;
    },
    place: function (win, id, box, covered) {
      var e = entry(win, id);
      if (!e) return;
      e.box = box || null;
      e.covered = !!covered;
      reapply();
    },
    navigate: function (win, id, url) {
      var e = entry(win, id);
      if (e && e.pending) e.url = url;
      else if (e && bridge()) bridge().navigate(e.gid, url);
    },
    goBack: function (win, id) { var e = entry(win, id); if (e && bridge()) bridge().goBack(e.gid); },
    goForward: function (win, id) { var e = entry(win, id); if (e && bridge()) bridge().goForward(e.gid); },
    reload: function (win, id) { var e = entry(win, id); if (e && bridge()) bridge().reload(e.gid); },
    stop: function (win, id) {
      var e = keyed(win, id);
      if (e) bridge().stop(e.gid);
    },
    hardReload: function (win, id) {
      var e = keyed(win, id);
      if (e) bridge().hardReload(e.gid);
    },
    edit: function (win, id, action) {
      var e = keyed(win, id);
      if (e) bridge().edit(e.gid, action);
    },
    openExternal: function (win, id, url) {
      var e = keyed(win, id);
      if (e) bridge().openExternal(e.gid, url);
    },
    snapshotReady: function (win, id, gen) {
      var e = keyed(win, id);
      if (e && e.sent) bridge().snapshotReady(e.gid, gen);
    },
    setPageZoom: function (win, id, percent) {
      var e = keyed(win, id);
      if (e) bridge().setPageZoom(e.gid, percent);
    },
    resetPageZoom: function (win, id) {
      var e = keyed(win, id);
      if (e) bridge().resetPageZoom(e.gid);
    },
    discard: function (cardKey) {
      if (cardKey && v2() && bridge()) bridge().discard(cardKey);
    },
    close: function (win, id) { var e = entry(win, id); if (e) shut(e); },
    // release closes every child of win: its page unloads, or the shell
    // drops the frame.
    release: function (win) {
      Array.from(entries.values()).filter(function (e) { return e.win === win; }).forEach(shut);
      // A reload can reuse the WindowProxy and restart its local c1 sequence.
      var state = frames.get(win);
      if (state) state.n = ++nframe;
    },
    // frameShown tells whether the shell shows win: a frame it hides takes
    // its children out of sight until it shows it again.
    frameShown: function (win, shown) {
      frame(win).hidden = !shown;
      reapply();
    },
    // revive places every child again: the native shell's visibility nudge
    // (dashboard.js), which no page event announces.
    revive: reapply,
    translate: translate,
    count: function () { return entries.size; }
  };
})();
