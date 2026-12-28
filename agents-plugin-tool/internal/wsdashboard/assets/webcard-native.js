(function () {
  // The web card's isolated browser (window.WsWebNative), the desktop app's
  // answer for a page that is not on this machine: the card's body is the
  // place of a native child view with a profile
  // of its own, never the dashboard's logins. webcard.js routes a card here
  // when its URL is http(s) off this machine and the app's bridge is there;
  // the native side decides what a child may open (https and http to public
  // hosts only), so this module only routes and places.
  //
  // The bridge is the top page's (dashboard-native-browser.js, WsNativeBrowser):
  // a card's frame reaches it on window.top, and it adds the frame elements'
  // offsets. This module hands it the card body's box in this frame's own
  // viewport, cut to what shows, and null whenever the card is not in view
  // or, on a legacy shell, something stands over it:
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
  var seq = 0, live = [], hiddenFrame = false, geometry = null, wired = false;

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
  // Inert pages and folded or clipped slots really are hidden. A temporary
  // cover keeps the clipped box, so it never starts the native idle timer.
  function measure(el, keyed) { return placement(el, keyed, {}); }
  function placement(el, keyed, p) {
    if (hiddenFrame || !shown() || el.closest("[inert]") || !el.getClientRects().length) return null;
    var vis = window.getComputedStyle(el).visibility;
    if (vis === "hidden" || vis === "collapse" || (!keyed && covered(el))) return null;
    p.rect = el.getBoundingClientRect();
    var box = clip(p.rect, clipsOf(el));
    return box && (keyed || !floated(box, el)) ? box : null;
  }
  function temporary(layers, el, box) {
    return (root.hasAttribute("data-board-max") && !el.closest("[data-max]")) ||
      (window.WsOverview && window.WsOverview.active()) ||
      window.WsNativeGeometry.covers(layers, box, el);
  }
  var slots = {
    anchors: function () { return live.map(function (c) { return c.slot; }); },
    read: function (layers) {
      var placements = live.map(function (c) {
        var p = { card: c };
        p.box = placement(c.slot, !!c.cardKey, p);
        p.covered = !!(c.cardKey && p.box && temporary(layers, c.slot, p.box));
        return p;
      });
      return function () {
        placements.forEach(function (p) { p.card.place(p.box, p.covered || !!p.card.context, p.rect); });
      };
    }
  };
  function suspend() {
    if (geometry) geometry.stop();
    geometry = null;
  }
  function revive() {
    if (!live.length) return;
    if (hiddenFrame || !shown()) {
      suspend();
      // Never wait for a frame in a hidden document.
      live.slice().forEach(function (c) { c.place(null, false); });
      return;
    }
    if (!geometry) geometry = window.WsNativeGeometry.watch(slots);
    geometry.schedule();
  }
  function leave() {
    var t = top();
    live.forEach(function (c) { c.suspend(); });
    live = [];
    unwire();
    if (t) t.release(window);
  }
  function wire() {
    if (wired) return;
    wired = true;
    doc.addEventListener("visibilitychange", revive);
    doc.addEventListener("ws-page-visibility", revive);
    window.addEventListener("pagehide", leave);
  }
  function unwire() {
    suspend();
    if (!wired) return;
    wired = false;
    doc.removeEventListener("visibilitychange", revive);
    doc.removeEventListener("ws-page-visibility", revive);
    window.removeEventListener("pagehide", leave);
  }
  function frameHidden(hidden) {
    hiddenFrame = !!hidden;
    revive();
  }

  // The camera and covers share the main process's generation sequence.
  // Decode away from the slot so a late or corrupt image cannot replace the
  // last good one. Only a matching reveal/shown pair can retire that still.
  function snapshots(c, t) {
    var gen = 0, reveal = 0, timer = 0, picture = null, pending = null;
    var rect = null, area = null, fitted = "";
    function fit() {
      if (!picture || !rect || !area) return;
      // Percentages are relative to the slot, even during a scaled slide.
      var w = rect.right - rect.left, h = rect.bottom - rect.top;
      var css = "left:" + (area.x - rect.left) * 100 / w + "%;top:" + (area.y - rect.top) * 100 / h +
        "%;width:" + area.w * 100 / w + "%;height:" + area.h * 100 / h + "%";
      if (css !== fitted) picture.style.cssText = fitted = css;
    }
    function drop() {
      if (!picture) return;
      picture.remove();
      picture.removeAttribute("src");
      picture = null;
      fitted = "";
    }
    function cancel() {
      clearTimeout(timer);
      timer = reveal = 0;
      if (!pending) return;
      window.wsLayoutScheduler.cancelOwner(c);
      pending.removeAttribute("src");
      pending = null;
    }
    function clear() { cancel(); drop(); }
    function place(box, slotRect) {
      rect = slotRect;
      area = box;
      if (!box) {
        if (reveal) drop();
        cancel();
      } else fit();
    }
    function decode(url, n) {
      if (!area || hiddenFrame || !shown() || !c.slot.isConnected ||
          typeof url !== "string" || !url.startsWith("data:image/jpeg;base64,")) return;
      var img = pending = mk("img", "wc-snapshot");
      img.alt = "";
      img.draggable = false;
      img.src = url;
      img.decode().then(function () {
        if (pending !== img) return;
        window.wsWritePhase(function () {
          if (pending !== img || gen !== n) return;
          pending = null;
          if (!area || !c.open || !c.alive || c.crashed || !shown() || hiddenFrame || !c.slot.isConnected) {
            img.removeAttribute("src");
            return;
          }
          drop();
          picture = img;
          fit();
          c.slot.appendChild(img);
          t.snapshotReady(window, c.id, n);
        }, { owner: c, key: "snapshot" });
      }, function () {
        if (pending === img) cancel();
      });
    }
    function take(ev) {
      var n = ev.gen;
      if (!Number.isSafeInteger(n) || n < 1) return;
      if (ev.event === "shown") {
        if (n === reveal) clear();
        // A failure may arrive after the last show. A duplicate shown
        // must not dismiss the new failure panel.
        return n > gen;
      }
      if (n <= gen) return;
      gen = n;
      cancel();
      if (ev.event === "snapshot-cleared") drop();
      else if (ev.event === "snapshot") decode(ev.dataUrl, n);
      else if (picture && !area) drop();
      else if (picture) {
        reveal = n;
        timer = setTimeout(function () { if (reveal === n) clear(); }, 1000);
      }
      return true;
    }
    return { place: place, clear: clear, take: take };
  }

  // attach binds a native child to slot, the element whose box it covers;
  // cb takes the child's events ({event: "state" | "blocked" | "error" |
  // "closed", ...}). It returns null without the bridge.
  function attach(slot, cb) {
    var t = top();
    if (!t || !t.ready()) return null;
    // c.id changes with every child: a late word of a closed one is not
    // taken for the new one's.
    // The key belongs to the controller across idle/LRU reopens. A new
    // document in the same WindowProxy must never inherit a previous key.
    var c = { id: "", slot: slot, cardKey: t.v2 && t.v2() ? window.crypto.randomUUID() : null,
      alive: false, open: false, hold: false, crashed: false, url: "", confirmed: false };
    var still = c.cardKey && snapshots(c, t);
    var slotRect;
    function placed(box, viewport) {
      still.place(box, slotRect);
      c.area = box;
      c.viewport = viewport;
      c.visible = !!box;
      if (!box && c.zoom) c.zoom.suspend();
      if (c.controls) c.controls.place(box);
    }
    c.suspend = function () {
      if (still) still.clear();
      if (c.zoom) c.zoom.enable(false);
      if (c.controls) c.controls.suspend();
    };
    function enlist() {
      if (live.indexOf(c) < 0) live.push(c);
      wire();
      revive();
    }
    function park() {
      var i = live.indexOf(c);
      if (i < 0) return;
      live.splice(i, 1);
      if (!live.length) unwire();
      else revive();
    }
    function handler(ev) {
      if (!c.alive || !ev || (ev.id && ev.id !== c.id)) return;
      if (ev.event === "snapshot" || ev.event === "snapshot-cleared" || ev.event === "reveal" || ev.event === "shown") {
        if (still && c.open && !c.crashed && still.take(ev) && c.controls) {
          if (ev.event === "snapshot-cleared") c.controls.dismiss();
          if (ev.event === "reveal" || ev.event === "shown") c.controls.recovered();
        }
        return;
      }
      if (c.crashed && ev.event !== "closed") return;
      if (ev.event === "state") {
        if (still && ev.url && ev.url !== c.url) still.clear();
        c.confirmed = true;
        c.retired = false;
        // A child closed for idleness opens again where the page had got to.
        if (typeof ev.url === "string" && external(ev.url)) c.url = ev.url;
      }
      // Evicted for another card's sake, or after a renderer crash: stay closed
      // until asked. Idle on a healthy card: open again whenever it shows.
      if (ev.event === "closed") {
        c.suspend();
        c.open = false;
        c.retired = ev.reason === "idle" || ev.reason === "evicted";
        c.id = "";
        if (ev.reason === "evicted" || c.crashed) c.hold = true;
        if (c.hold) park();
        else revive();
      }
      if (ev.event === "error") {
        if (ev.code === "renderer-crashed") {
          c.suspend();
          c.crashed = true;
          c.hold = true;
          if (!c.open) park();
        } else if (!c.confirmed) {
          // An error before the first state is the child that never came up.
          c.suspend();
          c.open = false;
          c.hold = true;
          park();
        }
      }
      cb(ev);
    }
    c.place = function (box, covered, rect) {
      if (!c.alive || (!c.open && c.hold)) return;
      if (still) {
        // Only the relay knows the final clip. Never stretch an existing
        // still to the owner's wider box between the two scheduler passes.
        slotRect = rect;
        if (!box) placed(null);
      }
      if (!c.open) {
        if (!box) return;
        c.id = "c" + (++seq);
        c.confirmed = false;
        c.open = c.cardKey ? t.open(window, c.id, c.url, box, handler, c.cardKey, covered, placed) :
          t.open(window, c.id, c.url, box, handler);
        if (!c.open) { c.id = ""; park(); }
        c.hold = !c.open;
        return;
      }
      if (c.cardKey) t.place(window, c.id, box, covered);
      else t.place(window, c.id, box);
    };
    // start shows url: the child moves to it, or is made once the card shows.
    c.start = function (url) {
      if (still) still.clear();
      if (c.controls) c.controls.dismiss();
      c.url = url;
      c.hold = false;
      c.crashed = false;
      if (!c.open) c.id = "";
      c.alive = true;
      enlist();
      if (c.open) t.navigate(window, c.id, url);
    };
    c.opened = function () { return c.open; };
    c.back = function () { if (c.open && !c.crashed) t.goBack(window, c.id); };
    c.forward = function () { if (c.open && !c.crashed) t.goForward(window, c.id); };
    c.stop = function () {
      if (c.cardKey && c.open && !c.crashed) t.stop(window, c.id);
    };
    c.edit = function (action) {
      if (c.cardKey && c.open && !c.crashed) t.edit(window, c.id, action);
    };
    c.openExternal = function (url) {
      if (c.cardKey && c.open && external(url)) t.openExternal(window, c.id, url);
    };
    c.reload = function (hard) {
      if (!c.alive) return;
      c.hold = false;
      c.crashed = false;
      if (c.controls) c.controls.dismiss();
      if (c.open) {
        enlist();
        if (c.cardKey && hard === true) t.hardReload(window, c.id);
        else t.reload(window, c.id);
        return;
      }
      c.id = "";
      if (c.url) enlist();
    };
    c.setPageZoom = function (percent) {
      if (c.cardKey && c.open && !c.crashed) t.setPageZoom(window, c.id, percent);
    };
    c.resetPageZoom = function () {
      if (c.cardKey && c.open && !c.crashed) t.resetPageZoom(window, c.id);
    };
    c.close = function (terminal) {
      c.suspend();
      if (c.open) t.close(window, c.id);
      // A live close already drops the key in main. An evicted child or
      // pending reopen may have only a retired entry, with no live id.
      if (terminal !== false && c.alive && c.cardKey && c.retired) t.discard(c.cardKey);
      c.open = c.alive = false;
      c.id = "";
      park();
    };
    return c;
  }

  // Mirrors browser-msg.cjs PAGE_ZOOM. The board's mockup zoom has a
  // different ladder and changes the size of the document itself.
  var PAGE_ZOOM = [25, 33, 50, 67, 75, 80, 90, 100, 110, 125, 150, 175, 200, 250, 300, 400, 500];
  function zoomControls(o, c) {
    var ui = mk("div", "wc-zoom"), level = 100, timer = 0;
    var title = wsT("js.web.native.zoom"), resetTitle = wsT("js.web.native.zoom_reset_title");
    var chip = button("wc-zoom-chip", "", resetTitle, c.resetPageZoom);
    var more = button("ibtn wc-more", "⋯", wsT("js.web.native.more"), toggle);
    var menu = mk("div", "wc-overflow");
    var row = mk("div", "wc-zoom-stepper");
    var out = button("ibtn d-zoom-btn wc-zoom-out", "−", wsT("js.web.native.zoom_out"), function () { change(-1); });
    var value = mk("span", "wc-zoom-value", "100%");
    var plus = button("ibtn d-zoom-btn wc-zoom-in", "", wsT("js.web.native.zoom_in"), function () { change(1); });
    plus.innerHTML = window.WsCards.icon("plus");
    var reset = button("wc-zoom-reset", wsT("js.web.native.zoom_reset"), resetTitle, c.resetPageZoom);
    var flash = mk("span", "wc-zoom-badge");
    menu.hidden = chip.hidden = flash.hidden = true;
    more.disabled = true;
    more.setAttribute("aria-haspopup", "dialog");
    more.setAttribute("aria-expanded", "false");
    menu.setAttribute("role", "dialog");
    menu.setAttribute("aria-label", more.title);
    row.setAttribute("role", "group");
    row.setAttribute("aria-label", title);
    value.setAttribute("aria-live", "polite");
    flash.setAttribute("aria-hidden", "true");
    [out, value, plus, reset].forEach(function (n) { row.appendChild(n); });
    menu.appendChild(row);
    [chip, more, menu, flash].forEach(function (n) { ui.appendChild(n); });
    o.row.insertBefore(ui, o.bar.nextSibling);

    function button(cls, text, label, run) {
      var b = mk("button", cls, text);
      b.type = "button";
      b.title = label;
      b.setAttribute("aria-label", label);
      b.addEventListener("click", run);
      return b;
    }
    function change(dir) {
      var next = PAGE_ZOOM[PAGE_ZOOM.indexOf(level) + dir];
      if (next) c.setPageZoom(next);
    }
    function outside(e) { if (!ui.contains(e.target)) dismiss(); }
    function escape(e) {
      if (e.key !== "Escape" || e.isComposing) return;
      e.preventDefault();
      e.stopPropagation();
      dismiss();
      more.focus({ preventScroll: true });
    }
    function dismiss() {
      if (menu.hidden) return;
      menu.hidden = true;
      more.setAttribute("aria-expanded", "false");
      doc.removeEventListener("pointerdown", outside, true);
      doc.removeEventListener("focusin", outside, true);
      doc.removeEventListener("keydown", escape, true);
      window.removeEventListener("blur", dismiss);
    }
    function toggle() {
      if (!menu.hidden) { dismiss(); return; }
      menu.hidden = false;
      more.setAttribute("aria-expanded", "true");
      doc.addEventListener("pointerdown", outside, true);
      doc.addEventListener("focusin", outside, true);
      doc.addEventListener("keydown", escape, true);
      window.addEventListener("blur", dismiss);
      (out.disabled ? plus : out).focus({ preventScroll: true });
    }
    function suspend() {
      dismiss();
      clearTimeout(timer);
      if (!flash.hidden) flash.hidden = true;
    }
    function enable(on) {
      if (more.disabled !== !on) more.disabled = chip.disabled = !on;
      if (!on) suspend();
    }
    function update(percent) {
      if (more.disabled) enable(true);
      var index = PAGE_ZOOM.indexOf(percent);
      if (index < 0 || level === percent) return;
      level = percent;
      if (doc.activeElement === chip && percent === 100) more.focus({ preventScroll: true });
      if ((doc.activeElement === plus && index === PAGE_ZOOM.length - 1) || (doc.activeElement === out && index === 0)) {
        reset.focus({ preventScroll: true });
      }
      out.disabled = index === 0;
      plus.disabled = index === PAGE_ZOOM.length - 1;
      value.textContent = chip.textContent = percent + "%";
      chip.hidden = percent === 100;
      chip.setAttribute("aria-label", title + " " + chip.textContent + ", " + resetTitle);
      if (!c.visible || hiddenFrame || !shown()) return;
      clearTimeout(timer);
      flash.textContent = chip.textContent;
      flash.hidden = false;
      timer = setTimeout(function () { flash.hidden = true; }, 1200);
    }
    return { ui: ui, menu: menu, more: more, chip: chip, dismiss: dismiss,
      suspend: suspend, enable: enable, update: update };
  }

  function actionButton(name, label, run) {
    var b = mk("button", "wc-" + name, label);
    b.type = "button";
    b.addEventListener("click", run);
    return b;
  }

  // Measure both rows independently. Count the actual button widths even
  // when their parent is already overflowing. Remember the last width of
  // each folded item so that unfolding never needs a visible trial layout.
  function toolbar(o, c, badge, back, fwd, status) {
    var a = o.actions, zoom = c.zoom, job = { owner: {}, key: "toolbar" };
    var direct = a.reload.parentElement === o.row;
    var acts = !direct && a.reload.parentElement, head = acts && acts.parentElement;
    var observer = new ResizeObserver(schedule), active = false;
    var widths = new Map(), extras = [a.att, a.pick, a.tab].filter(Boolean);
    var barItems = [badge, fwd, back];
    if (direct) barItems = extras.concat(barItems, a.reload);
    var headItems = extras.concat(a.reload);
    function width(el) {
      var r = el.getBoundingClientRect();
      return r.width || r.right - r.left || 0;
    }
    function cost(el) {
      if (!el.hidden) widths.set(el, width(el));
      return widths.get(el) || 0;
    }
    function px(value) { return parseFloat(value) || 0; }
    function budget(row) {
      var style = window.getComputedStyle(row);
      return width(row) - px(style.paddingLeft) - px(style.paddingRight);
    }
    function gap(row) { return px(window.getComputedStyle(row).columnGap); }
    function fit(items, available, space, clearance) {
      // The very first layout can already be narrow. Measure every item
      // before hiding any of them, including those below the cutoff.
      var costs = items.map(cost), keep = items.length;
      // Lower priority folds first. Unfold only with half a button's
      // clearance, so small resizes either way cannot chatter.
      for (var i = items.length - 1; i >= 0; i--) {
        var item = items[i];
        available -= costs[i] + space(item);
        if (available < (item.hidden ? clearance : 0)) break;
        keep = i;
      }
      return keep;
    }
    function fold(items, count) {
      items.forEach(function (item, i) {
        var hide = i < count;
        if (item.hidden === hide) return;
        if (hide && doc.activeElement === item) zoom.more.focus({ preventScroll: true });
        item.hidden = hide;
      });
    }
    function read() {
      if (!active) return;
      var rowGap = gap(o.row), navGap = gap(status.parentElement);
      var moreWidth = width(zoom.more);
      var bar = budget(o.row) - width(status) - moreWidth - 2 * rowGap;
      var font = px(window.getComputedStyle(o.bar).fontSize) || 12;
      bar -= font * 10 + (zoom.chip.hidden ? 0 : width(zoom.chip));
      var barCount = fit(barItems, bar, function (item) { return item.parentElement === o.row ? rowGap : navGap; }, moreWidth / 2);
      var headCount = 0;
      if (head) {
        var headGap = gap(head), actionGap = gap(acts);
        var room = budget(head) - (px(window.getComputedStyle(head).fontSize) || font) * 8;
        Array.prototype.forEach.call(head.children, function (node) {
          if (node === acts || node.hidden || !node.getClientRects().length) return;
          room -= headGap;
          if (!node.matches(".bc-nm, .bc-sub")) room -= width(node);
        });
        headCount = fit(headItems, room + actionGap, function () { return actionGap; }, moreWidth / 2);
      }
      window.wsWritePhase(function () {
        if (!active) return;
        fold(barItems, barCount);
        if (head) fold(headItems, headCount);
        sync();
      }, job);
    }
    function schedule() { if (active) window.wsReadPhase(read, job); }
    function start() {
      if (active) return;
      active = true;
      [o.row, status.parentElement, zoom.chip, zoom.more].forEach(function (el) { observer.observe(el); });
      if (head) {
        observer.observe(head);
        Array.prototype.forEach.call(head.children, function (el) { observer.observe(el); });
      }
      schedule();
    }
    function suspend() {
      active = false;
      observer.disconnect();
      window.wsLayoutScheduler.cancelOwner(job.owner);
    }
    function row(name, label, target) {
      var b = actionButton(name, label, function () {
        zoom.dismiss();
        target.click();
      });
      zoom.menu.appendChild(b);
      return b;
    }
    var previous = row("back", back.title, back);
    var next = row("forward", fwd.title, fwd);
    var refresh = row("reload", a.reload.title, a.reload);
    var hard = actionButton("hard-reload", wsT("js.web.native.hard_reload"), function () {
      zoom.dismiss();
      c.reload(true);
    });
    zoom.menu.appendChild(hard);
    var system = row("system", wsT("js.web.native.system"), a.tab);
    // Pick and console attach remain unavailable on isolated pages.
    var pick = a.pick && row("pick", wsT("js.web.pick"), a.pick);
    var att = a.att && row("att", wsT("js.web.attach"), a.att);
    function sync() {
      [[back, previous], [fwd, next], [a.reload, refresh], [a.pick, pick], [a.att, att]].forEach(function (pair) {
        var source = pair[0], item = pair[1];
        if (!source) return;
        if (doc.activeElement === item && (!source.hidden || source.disabled)) zoom.more.focus({ preventScroll: true });
        if (item.hidden === source.hidden) item.hidden = !source.hidden;
        if (item.disabled !== source.disabled) item.disabled = source.disabled;
      });
      if (refresh.textContent !== a.reload.title) refresh.textContent = a.reload.title;
      if (system.disabled !== a.tab.disabled) system.disabled = a.tab.disabled;
    }
    function restore() {
      suspend();
      fold(barItems, 0);
      if (head) fold(headItems, 0);
    }
    sync();
    return { start: start, suspend: suspend, restore: restore, sync: sync, refresh: refresh };
  }

  // Native mouse coordinates start at the final, clipped child origin.
  // The portal lives in the owner viewport, above even a maximized sheet.
  function contextMenu(c, say) {
    var job = { owner: {}, key: "context" }, menu, cursor, items;
    function outside(e) { if (menu && !menu.contains(e.target)) dismiss(); }
    function scroll(target) { if (target === doc || target.contains(c.slot)) dismiss(); }
    function key(e) {
      if (e.isComposing || !menu) return;
      var i = items.indexOf(doc.activeElement);
      if (e.key === "Escape") {
        dismiss();
        c.edit("focus");
      } else if (e.key === "ArrowDown" || e.key === "ArrowUp" || e.key === "Home" || e.key === "End") {
        if (e.key === "Home") i = 0;
        else if (e.key === "End") i = items.length - 1;
        else i = (i + items.length + (e.key === "ArrowUp" ? -1 : 1)) % items.length;
        items[i].focus();
      } else return;
      e.preventDefault();
      e.stopPropagation();
    }
    function listen(on) {
      var method = on ? "addEventListener" : "removeEventListener";
      doc[method]("pointerdown", outside, true);
      doc[method]("focusin", outside, true);
      doc[method]("keydown", key, true);
      window[method]("blur", dismiss);
      if (window !== window.top) window.top.document[method]("pointerdown", outside, true);
      if (on) window.wsDashboardScroll.add(scroll);
      else window.wsDashboardScroll.delete(scroll);
    }
    function dismiss() {
      if (!menu) return;
      listen(false);
      window.wsLayoutScheduler.cancelOwner(job.owner);
      menu.remove();
      menu = cursor = items = null;
      c.context = false;
      if (c.visible && geometry) geometry.schedule();
    }
    function position() {
      if (!menu || !c.area) return;
      var node = menu;
      window.wsReadPhase(function () {
        if (node !== menu || !c.area) return;
        var r = node.getBoundingClientRect(), v = c.viewport;
        var left = Math.max(0, v.left) + 4, top = Math.max(0, v.top) + 4;
        var right = Math.min(window.innerWidth, v.right) - 4, bottom = Math.min(window.innerHeight, v.bottom) - 4;
        var x = c.area.x + cursor.x * v.dx, y = c.area.y + cursor.y * v.dy;
        var css = "max-width:" + Math.max(0, right - left) + "px;max-height:" + Math.max(0, bottom - top) +
          "px;left:" + Math.max(left, Math.min(x, right - (r.right - r.left))) +
          "px;top:" + Math.max(top, Math.min(y, bottom - (r.bottom - r.top))) + "px";
        window.wsWritePhase(function () {
          if (node !== menu || css === cursor.css) return;
          cursor.css = css;
          node.style.cssText = css;
          if (!cursor.focused) {
            cursor.focused = true;
            items[0].focus({ preventScroll: true });
          }
        }, job);
      }, job);
    }
    function show(ev) {
      if (!c.visible || !Number.isFinite(ev.x) || !Number.isFinite(ev.y)) return;
      dismiss();
      var node = menu = mk("div", "wc-context");
      menu.setAttribute("role", "menu");
      menu.setAttribute("aria-label", wsT("js.web.native.menu"));
      menu.style.cssText = "visibility:hidden;left:0;top:0";
      cursor = { x: ev.x, y: ev.y };
      items = [];
      function add(name, label, run, disabled) {
        var b = actionButton(name, label, function () {
          if (menu !== node || b.disabled) return;
          dismiss();
          run();
        });
        b.setAttribute("role", "menuitem");
        b.disabled = !!disabled;
        if (!disabled) items.push(b);
        menu.appendChild(b);
      }
      function copy(url) {
        function failed() { if (c.alive && c.open && c.visible) say(wsT("js.web.native.copy_failed"), 6000); }
        if (!window.navigator.clipboard) { failed(); return; }
        window.navigator.clipboard.writeText(url).catch(failed);
      }
      add("back", wsT("js.web.native.back"), c.back, !ev.canGoBack);
      add("forward", wsT("js.web.native.forward"), c.forward, !ev.canGoForward);
      add("reload", wsT("js.web.reload"), c.reload);
      add("copy", wsT("js.web.native.copy"), function () { c.edit("copy"); }, !ev.selectionText);
      add("cut", wsT("js.web.native.cut"), function () { c.edit("cut"); }, !ev.selectionText || !ev.isEditable);
      add("paste", wsT("js.web.native.paste"), function () { c.edit("paste"); }, !ev.isEditable);
      // Main supplies guarded URLs and checks again on both open routes.
      if (external(ev.linkUrl)) {
        add("copy-link", wsT("js.web.native.copy_link"), function () { copy(ev.linkUrl); });
        add("open-link", wsT("js.web.native.open_link"), function () { c.start(ev.linkUrl); });
        add("open-link-system", wsT("js.web.native.open_link_system"), function () { c.openExternal(ev.linkUrl); });
      }
      add("copy-page", wsT("js.web.native.copy_page"), function () { copy(ev.pageUrl); }, !external(ev.pageUrl));
      doc.body.appendChild(menu);
      listen(true);
      // Keep this view covered even when clamping puts the entire menu
      // outside its box. Replacements share a single geometry pass.
      c.context = true;
      revive();
      position();
    }
    return { show: show, dismiss: dismiss, position: position };
  }

  function browserControls(o, v, badge, back, fwd, say, cancelNotice) {
    var c = v.c, zoom = c.zoom, a = o.actions, context = contextMenu(c, say);
    var panel = null, failedURL = "", retry, status = mk("span", "wc-status");
    var spinner = mk("span", "spin");
    status.innerHTML = window.WsCards.icon("globe");
    badge.parentElement.insertBefore(status, badge);
    var bar = a && toolbar(o, c, badge, back, fwd, status);
    var label = "";
    function hard(e) {
      if (v.loading || panel || !c.open) return;
      e.preventDefault();
      e.stopPropagation();
      c.reload(true);
    }
    if (a) {
      a.reload.addEventListener("contextmenu", hard);
      bar.refresh.addEventListener("contextmenu", hard);
    }
    function paint(loading) {
      v.loading = loading;
      var title = loading ? wsT("js.web.native.stop") : panel ? wsT("js.web.native.retry") : wsT("js.web.reload");
      if (title !== label) {
        label = title;
        indicate();
        status.title = loading ? wsT("js.web.native.loading") : badge.textContent;
        if (a) {
          a.reload.title = title;
          a.reload.setAttribute("aria-label", title);
          a.reload.innerHTML = window.WsCards.icon(loading ? "x" : "refresh-cw");
        }
      }
      if (panel && retry.disabled !== loading) retry.disabled = loading;
      if (a) a.tab.disabled = !c.open || !!(panel && !failedURL);
      if (bar) bar.sync();
    }
    function dismiss() {
      context.dismiss();
      zoom.dismiss();
    }
    function failure(ev) {
      dismiss();
      if (panel) panel.remove();
      panel = mk("div", "wc-failure");
      panel.setAttribute("role", "alert");
      panel.appendChild(mk("strong", "", wsT("js.web.native.load_failed")));
      panel.appendChild(mk("span", "", wsT("js.web.native.load_help")));
      var detail = typeof ev.description === "string" ? ev.description.trim() : "";
      if (Number.isInteger(ev.code) && ev.code) detail += (detail ? " " : "") + "(" + ev.code + ")";
      if (detail) panel.appendChild(mk("code", "", detail));
      failedURL = external(ev.url) ? ev.url : "";
      retry = actionButton("retry", wsT("js.web.native.retry"), v.reload);
      var system = actionButton("system", wsT("js.web.native.system"), v.system);
      system.disabled = !failedURL;
      panel.appendChild(retry);
      panel.appendChild(system);
      c.slot.appendChild(panel);
      paint(false);
    }
    function recovered() {
      if (!panel) return;
      panel.remove();
      panel = retry = null;
      failedURL = "";
      paint(v.loading);
    }
    function indicate() {
      var on = !!(v.loading && c.visible);
      if (status.getAttribute("data-loading") === String(on)) return;
      status.setAttribute("data-loading", String(on));
      if (on) status.appendChild(spinner);
      else spinner.remove();
    }
    function place(box) {
      indicate();
      if (!box) {
        cancelNotice();
        context.dismiss();
        if (bar) bar.suspend();
      } else {
        context.position();
        if (bar && !c.crashed) bar.start();
      }
    }
    function suspend() {
      cancelNotice();
      dismiss();
      recovered();
      paint(false);
      if (bar) bar.restore();
    }
    function dispose() {
      status.remove();
      if (a) {
        a.reload.removeEventListener("contextmenu", hard);
        bar.refresh.removeEventListener("contextmenu", hard);
      }
    }
    function state(ev, changed) {
      if ((ev.loading && !v.loading) || changed) dismiss();
      paint(ev.loading === true);
      if (bar && c.visible) bar.start();
    }
    function take(ev) {
      if (ev.event === "load-failed") failure(ev);
      if (ev.event === "context-menu") {
        zoom.dismiss();
        context.show(ev);
      }
      if (ev.event === "focus" || ev.event === "focus-address") dismiss();
      if (ev.event === "focus-address" && c.visible) {
        o.bar.focus({ preventScroll: true });
        o.bar.select();
      }
    }
    paint(false);
    return { place: place, suspend: suspend, dispose: dispose, dismiss: dismiss, recovered: recovered,
      state: state, take: take, system: function () { c.openExternal(panel ? failedURL : v.url); } };
  }

  // view is the card's isolated-browser chrome and state: the mode badge,
  // Back and Forward beside the address bar, and the slot the child covers.
  // o: row (the bar's row), bar (its input), body (the card's body), note(text),
  // saved(url) (the card's record follows the page), paint().
  function view(o) {
    var v = { url: "", on: false, crashed: false, loading: false, c: null };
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
    function cancelNotice() {
      if (!timer) return;
      clearTimeout(timer);
      timer = 0;
      o.note("");
    }
    function say(text, ms) {
      clearTimeout(timer);
      timer = 0;
      if (ms && v.c && v.c.cardKey && !v.c.visible) text = "";
      o.note(text);
      if (text && ms) timer = setTimeout(function () { timer = 0; o.note(""); }, ms);
    }
    function failed(code) {
      if (code === "renderer-crashed") return wsT("js.web.native.crashed");
      if (code === "needs_macos_14") return wsT("js.web.native.old");
      if (code === "create_failed" || code === "profile_unavailable") return wsT("js.web.native.fail");
      return wsT("js.web.native.refused");
    }
    function taken(ev) {
      var controls = v.c.controls;
      if (controls) controls.take(ev);
      if (controls && ev.event === "closed") o.paint();
      if (ev.event === "state") {
        v.crashed = false;
        var changed = ev.url && ev.url !== v.url;
        if (v.c.zoom) v.c.zoom.update(ev.zoomPercent);
        if (typeof ev.url === "string" && ev.url && (!controls || external(ev.url))) {
          if (ev.url !== v.url && external(ev.url)) o.saved(ev.url);
          v.url = ev.url;
        }
        back.disabled = ev.canGoBack !== true;
        fwd.disabled = ev.canGoForward !== true;
        badge.title = typeof ev.title === "string" ? ev.title : "";
        o.paint();
        if (controls) controls.state(ev, changed);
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
      if (v.c && v.c.cardKey && !v.c.zoom) {
        v.c.zoom = zoomControls(o, v.c);
        v.c.controls = browserControls(o, v, badge, back, fwd, say, cancelNotice);
      }
      if (v.c) v.c.start(url);
      o.paint();
    };
    v.live = function () { return !!(v.c && v.c.opened()); };
    v.system = function () { if (v.c && v.c.controls) v.c.controls.system(); };
    v.reload = function () { if (v.c) { v.crashed = false; say(""); v.c.reload(); } };
    v.stop = function (terminal) {
      v.on = false;
      v.crashed = false;
      clearTimeout(timer);
      if (v.c) {
        v.c.close(terminal);
        if (v.c.controls) v.c.controls.dispose();
        if (v.c.zoom) v.c.zoom.ui.remove();
      }
      v.c = null;
      chrome.hidden = slot.hidden = true;
    };
    return v;
  }

  window.WsWebNative = { external: external, ready: ready, attach: attach, view: view, frameHidden: frameHidden, revive: revive, clip: clip, measure: measure, covered: covered, floated: floated };
})();
