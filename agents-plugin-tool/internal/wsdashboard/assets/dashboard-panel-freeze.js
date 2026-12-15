  // --- panel freeze -----------------------------------------------------------
  // WsPanelFreeze pauses DOM projection into a docked or gallery panel the
  // user cannot see. Stream ingestion and stores never pause; a panel-body
  // writer asks defer(el, key, fn) and, while the panel is frozen, leaves its
  // latest fn per key in the panel's dirty map instead of writing. On thaw the
  // map flushes once in a write phase (each fn once, errors isolated), then
  // the panel's onThaw callbacks run. Residency is untouched: a frozen panel
  // keeps its "docked" lease, its DOM, its frames and its scroll offset.
  //
  // Hosts: a gallery pane (.gal-pane, which holds each docked topic or card),
  // a global page (.gal-global-page), and the Workpanel system page
  // (.gal-sys-wppage). A host is away while one shared
  // IntersectionObserver reports it out of view, its gallery page is not
  // active (data-active), its conversation page is off (data-cv-off, outside
  // compact), or an ancestor is [hidden]; a hidden tab freezes too. It stays
  // awake while it holds focus, a maximized node, an open popover, or a
  // protection lease (the board's virtualIsItemExempt flags, docked aside:
  // every panel is docked). Away and not awake is frozen (data-wb-frozen, for
  // tests and the stylesheet); away and leased is marked data-wb-protected so
  // the stylesheet never skips its body.
  //
  // Scheduling: the observers and listeners only record intent; a read phase
  // captures each live body's scrollTop, and a write phase applies state,
  // flushes and restores a scroll offset only if a skip reset it to 0.
  (function (win) {
    if (win.WsPanelFreeze) return;
    var fdoc = win.document;
    var HOST = ".gal-pane, .gal-global-page, .gal-sys-wppage";
    var ATTRS = ["data-active", "data-cv-off", "hidden", "data-max", "data-has-panel-max"];
    var OWNER = { name: "panel-freeze" }, READ_JOB = { owner: OWNER, key: "read" }, WRITE_JOB = { owner: OWNER, key: "write" };
    var hosts = new Map(), boxes = [], io = null, mo = null;
    var dirtyHosts = new Set(), pinnedHosts = new Set(), selHosts = new Set(), compHost = null;
    var epoch = 0, readQueued = false, writeQueued = false, hiddenTab = false, held = 0, scrollFixes = [];
    var needDiscover = true, dirtyAll = false;
    var totals = { deferred: 0, flushed: 0, discovers: 0, passes: 0 };

    function hostOf(el) {
      var n = el && el.nodeType === 1 ? el : el && el.parentNode;
      return n && n.closest ? n.closest(HOST) : null;
    }
    function childWith(n, cls) {
      var kids = n ? n.children || [] : [];
      for (var i = 0; i < kids.length; i++) if (kids[i].classList && kids[i].classList.contains(cls)) return kids[i];
      return null;
    }
    // cardOf is the docked unit a host holds: a topic or a card.
    function cardOf(host) { return childWith(host, "bcard") || childWith(host, "topic"); }
    // bodyOf is the unit's scroller: a docked topic's .gal-pbody, a card's .bc-body.
    function bodyOf(host) {
      var card = cardOf(host);
      if (!card) return null;
      return card.classList.contains("bcard") ? childWith(childWith(card, "bc-in"), "bc-body") : childWith(card, "gal-pbody");
    }
    function track(host, deferSchedule) {
      var rec = hosts.get(host);
      if (rec) return rec;
      rec = { seen: null, frozen: false, dark: null, keep: false, wake: false, pin: -1, forced: false, restore: false, top: null, dirty: new Map(), thaw: [] };
      hosts.set(host, rec);
      dirtyHosts.add(host);
      if (io) io.observe(host);
      // A newly seen host is evaluated without starting a new epoch, so a
      // forced thaw elsewhere keeps its hold through this pass.
      if (!deferSchedule) schedule(false);
      return rec;
    }
    function drop(host, rec) {
      if (io) io.unobserve(host);
      if (rec.keep) { held--; rec.keep = false; }
      hosts.delete(host);
      dirtyHosts.delete(host);
      pinnedHosts.delete(host);
      selHosts.delete(host);
      if (compHost === host) compHost = null;
      rec.dirty.clear();
      rec.thaw = [];
    }
    // attach watches the galleries' state attributes once each exists;
    // discover() runs only on initial pass, box attach, boot, or structural changes.
    function attach() {
      if (!mo || !fdoc.getElementById) return;
      [fdoc.getElementById("bgal"), fdoc.getElementById("conv-pages")].forEach(function (box) {
        if (!box || boxes.indexOf(box) >= 0) return;
        boxes.push(box);
        needDiscover = true;
        mo.observe(box, { attributes: true, subtree: true, attributeFilter: ATTRS });
      });
    }
    function discover() {
      totals.discovers++;
      boxes.forEach(function (box) {
        if (!box.isConnected) return;
        var list = box.querySelectorAll(HOST);
        for (var i = 0; i < list.length; i++) if (!hosts.has(list[i])) track(list[i], true);
      });
    }
    function relevant(t) {
      if (!t || !t.classList) return false;
      if (boxes.indexOf(t) >= 0) return true;
      var c = t.classList;
      if (c.contains("gal-page") || c.contains("conv-page-panel") || c.contains("gal-pane") || c.contains("gal-split") || c.contains("gal-viewport")) return true;
      var p = t.parentNode;
      return !!(p && p.classList && (p.classList.contains("gal-pane") || p.classList.contains("gal-global-page") || p.classList.contains("gal-sys-wppage")));
    }

    // --- state ----------------------------------------------------------------
    function away(host, rec) {
      if (rec.seen === false) return true;
      var page = host.closest(".gal-page");
      if (page && !page.hasAttribute("data-active")) return true;
      var root = fdoc.documentElement;
      if (host.closest("[data-cv-off]") && !(root && root.getAttribute("data-compact") === "1")) return true;
      return !!host.closest("[hidden]");
    }
    function focusWithin(host) {
      var a = fdoc.activeElement;
      return !!(a && a !== fdoc.body && a !== host && host.contains(a));
    }
    function maximized(host) {
      return host.hasAttribute("data-max") || host.hasAttribute("data-has-panel-max") || !!host.querySelector("[data-max], [data-has-panel-max]");
    }
    function popoverOpen(host) {
      if (host.querySelector('[aria-haspopup][aria-expanded="true"], .wb-treply[data-treply-open="1"], dialog[open], .tpop:not([hidden]), .bpc-pop:not([hidden])')) return true;
      try { return !!host.querySelector(":popover-open"); } catch (e) { return false; }
    }
    // leased reuses the board's protection predicate (virtualIsItemExempt over
    // the virtualDescribeFlags vocabulary). "docked" is dropped: every panel
    // holds it, and it is residency, not a reason to keep projecting. A card
    // is described by the same flags, read from its own subtree.
    function leased(host) {
      var card = cardOf(host);
      if (!card) return false;
      var d;
      if (card.matches("section.topic[data-topic]") && typeof virtualDescribeFlags === "function") d = Object.assign({}, virtualDescribeFlags(card));
      else {
        d = {
          isTopic: true, overviewLive: !!card.closest("[data-overview-live], .overview-preview-stage"),
          maximized: maximized(host), hasTerminal: !!card.querySelector(".xterm, .tm-host"), hasActiveEdit: focusWithin(host),
          hasSelection: (typeof virtualHasHeldFrame === "function" && virtualHasHeldFrame(card)) || (typeof virtualHasSelection === "function" && virtualHasSelection(card))
        };
      }
      d.docked = false;
      var exempt = typeof virtualIsItemExempt === "function" ? virtualIsItemExempt(d, card)
        : !!(d.overviewLive || d.maximized || d.hasTerminal || d.hasActiveEdit || d.hasSelection);
      return exempt || (typeof virtualHasAskItem === "function" ? virtualHasAskItem(card) : !!card.querySelector(".wb-asks"));
    }
    function keepAwake(host) { return focusWithin(host) || maximized(host) || popoverOpen(host) || leased(host); }
    function frozenRec(host, rec) {
      if (rec.frozen) return true;
      if (!hiddenTab) return false;
      if (rec.dark === false && rec.pin === epoch) return false;
      return (rec.dark = !keepAwake(host));
    }
    function mark(el, name, on) {
      if (on === el.hasAttribute(name)) return;
      if (on) el.setAttribute(name, ""); else el.removeAttribute(name);
    }

    // --- passes ---------------------------------------------------------------
    // schedule queues one read pass then one write pass. A natural trigger
    // (observer, attribute, focus, visibility) starts a new epoch, which ends
    // a forced thaw's hold.
    function schedule(natural) {
      if (natural) {
        epoch++;
        pinnedHosts.forEach(function (h) {
          var rec = hosts.get(h);
          if (!rec || rec.pin !== epoch) { pinnedHosts.delete(h); if (rec) dirtyHosts.add(h); }
        });
      }
      if (readQueued) return;
      readQueued = true;
      wsReadPhase(readPass, READ_JOB);
    }
    function readPass() {
      readQueued = false;
      var fixes = [];
      var list = dirtyAll ? hosts : dirtyHosts;
      list.forEach(function (v, k) {
        var host = dirtyAll ? k : v;
        var rec = dirtyAll ? v : hosts.get(host);
        if (!rec) return;
        var body = host.isConnected ? bodyOf(host) : null;
        if (!body) return;
        if (rec.restore) {
          // A skipped scroller may come back at 0; any other offset is the
          // user's or a reveal's, never overwritten.
          if (rec.top > 0 && body.scrollTop === 0) fixes.push({ el: body, top: rec.top });
          rec.restore = false;
        } else if (!rec.frozen) rec.top = body.scrollTop;
      });
      scrollFixes = fixes;
      if (!writeQueued) { writeQueued = true; wsWritePhase(writePass, WRITE_JOB); }
    }
    function flushRec(host, rec) {
      var fns = [];
      rec.dirty.forEach(function (fn) { fns.push(fn); });
      rec.dirty.clear();
      fns.forEach(function (fn) {
        totals.flushed++;
        try { fn(); } catch (e) { if (win.console) win.console.error(e); }
      });
      rec.thaw.slice().forEach(function (fn) {
        try { fn(host); } catch (e) { if (win.console) win.console.error(e); }
      });
      if (rec.top > 0) { rec.restore = true; dirtyHosts.add(host); schedule(false); }
    }
    function writePass() {
      writeQueued = false;
      totals.passes++;
      var fixes = scrollFixes;
      scrollFixes = [];
      fixes.forEach(function (f) { if (f.el.isConnected) f.el.scrollTop = f.top; });
      attach();
      if (needDiscover) { needDiscover = false; discover(); }
      var list = dirtyAll ? Array.from(hosts.keys()) : Array.from(dirtyHosts);
      dirtyAll = false;
      dirtyHosts.clear();
      var thawed = [];
      var sel = win.getSelection && win.getSelection();
      var selA = sel && !sel.isCollapsed ? hostOf(sel.anchorNode) : null;
      var selF = sel && !sel.isCollapsed ? hostOf(sel.focusNode) : null;
      list.forEach(function (host) {
        var rec = hosts.get(host);
        if (!rec) return;
        if (!host.isConnected) { drop(host, rec); return; }
        var wasForced = rec.forced;
        rec.forced = false;
        var off = away(host, rec), lease = off && leased(host);
        var keep = off && (lease || focusWithin(host) || maximized(host) || popoverOpen(host));
        if (keep !== rec.keep) { held += keep ? 1 : -1; rec.keep = keep; }
        if (host === selA || host === selF) selHosts.add(host);
        else selHosts.delete(host);
        var next = off && !keep && rec.pin !== epoch;
        if (rec.pin !== epoch) pinnedHosts.delete(host);
        mark(host, "data-wb-protected", lease);
        if (next !== rec.frozen) {
          rec.frozen = next;
          mark(host, "data-wb-frozen", next);
          if (!next) thawed.push([host, rec]);
        } else if (!next && (wasForced || (!hiddenTab && (rec.wake || rec.dirty.size)))) {
          if (wasForced) mark(host, "data-wb-frozen", false);
          thawed.push([host, rec]);
        } else if (next && wasForced) {
          mark(host, "data-wb-frozen", true);
        }
        rec.wake = false;
      });
      thawed.forEach(function (t) { flushRec(t[0], t[1]); });
    }

    // --- triggers -------------------------------------------------------------
    if (win.IntersectionObserver) {
      io = new win.IntersectionObserver(function (entries) {
        var hit = false;
        entries.forEach(function (e) {
          var rec = hosts.get(e.target);
          if (rec) { rec.seen = !!e.isIntersecting; dirtyHosts.add(e.target); hit = true; }
        });
        if (hit) schedule(true);
      }, { rootMargin: "200px 0px" });
    }
    if (win.MutationObserver) {
      mo = new win.MutationObserver(function (records) {
        var hit = false;
        for (var i = 0; i < records.length; i++) {
          var r = records[i], t = r.target;
          if (!relevant(t)) continue;
          if (r.type === "childList") { needDiscover = true; hit = true; continue; }
          var h = hostOf(t);
          if (h) { if (hosts.has(h)) dirtyHosts.add(h); hit = true; continue; }
          hosts.forEach(function (_, host) {
            if (t === host || (t.contains && t.contains(host))) dirtyHosts.add(host);
          });
          hit = true;
        }
        if (hit) schedule(true);
      });
    }
    function onSelectionChange() {
      if (!held && !selHosts.size) return;
      var sel = win.getSelection && win.getSelection();
      var aHost = sel ? hostOf(sel.anchorNode) : null;
      var fHost = sel ? hostOf(sel.focusNode) : null;
      var act = fdoc.activeElement, actHost = hostOf(act);
      var hit = false;
      selHosts.forEach(function (sh) {
        if ((sh !== aHost && sh !== fHost) || (sel && sel.isCollapsed)) {
          dirtyHosts.add(sh);
          selHosts.delete(sh);
          hit = true;
        }
      });
      [aHost, fHost].forEach(function (h) {
        if (!h || !hosts.has(h)) return;
        var rec = hosts.get(h);
        if (act && (/^(INPUT|TEXTAREA)$/.test(act.tagName) || act.isContentEditable) && actHost === h && rec && !rec.frozen && (!sel || sel.isCollapsed)) return;
        if (sel && !sel.isCollapsed) selHosts.add(h);
        dirtyHosts.add(h);
        hit = true;
      });
      if (!sel && actHost && hosts.has(actHost)) {
        var arec = hosts.get(actHost);
        if (!(act && (/^(INPUT|TEXTAREA)$/.test(act.tagName) || act.isContentEditable) && arec && !arec.frozen)) {
          dirtyHosts.add(actHost);
          hit = true;
        }
      }
      if (hit) schedule(true);
    }
    if (fdoc.addEventListener) {
      fdoc.addEventListener("focusin", function (e) {
        var host = hostOf(e.target), rec = host && hosts.get(host);
        if (rec && frozenRec(host, rec)) thaw(host, "focus");
        else if (host) { dirtyHosts.add(host); schedule(true); }
      });
      fdoc.addEventListener("focusout", function (e) {
        var host = hostOf(e.target);
        if (host) { dirtyHosts.add(host); schedule(true); }
      });
      fdoc.addEventListener("selectionchange", onSelectionChange);
      fdoc.addEventListener("compositionstart", function (e) {
        var h = hostOf(e && e.target);
        compHost = h && hosts.has(h) ? h : null;
      });
      fdoc.addEventListener("compositionend", function (e) {
        var h = hostOf(e && e.target) || compHost;
        compHost = null;
        if (h && hosts.has(h)) { dirtyHosts.add(h); schedule(true); }
      });
      fdoc.addEventListener("visibilitychange", function () {
        hiddenTab = !!fdoc.hidden;
        hosts.forEach(function (rec) { rec.wake = !hiddenTab && rec.dark === true; rec.dark = null; });
        if (!hiddenTab) { dirtyAll = true; schedule(true); }
      });
    }
    if (typeof onSessionBoot === "function") onSessionBoot(function () { attach(); needDiscover = true; dirtyAll = true; schedule(true); });
    // A new session's panels never take the old session's deferred writes.
    if (typeof onSessionReset === "function") onSessionReset(function () { hosts.forEach(function (rec) { rec.dirty.clear(); }); });

    // --- API ------------------------------------------------------------------
    function panelOf(el) {
      var host = hostOf(el);
      if (host) { attach(); track(host); }
      return host;
    }
    function frozen(el) {
      var host = panelOf(el);
      return !!host && frozenRec(host, hosts.get(host));
    }
    function defer(el, key, fn) {
      var host = panelOf(el);
      if (!host || typeof fn !== "function") return false;
      var rec = hosts.get(host);
      if (!frozenRec(host, rec)) return false;
      rec.dirty.set(key, fn);
      totals.deferred++;
      return true;
    }
    // thaw forces a panel unfrozen now (a reload or focus must not wait for
    // the observers); it stays unfrozen until the next natural trigger, and
    // its dirty map flushes in the next write phase.
    function thaw(el, reason) {
      var host = panelOf(el);
      if (!host) return false;
      var rec = hosts.get(host), was = frozenRec(host, rec);
      rec.frozen = false;
      rec.dark = false;
      rec.pin = epoch;
      rec.forced = true;
      rec.reason = reason || "";
      dirtyHosts.add(host);
      pinnedHosts.add(host);
      schedule(false);
      return was;
    }
    function onThaw(el, fn) {
      var host = panelOf(el);
      if (!host || typeof fn !== "function") return function () {};
      var rec = hosts.get(host);
      rec.thaw.push(fn);
      return function () { var i = rec.thaw.indexOf(fn); if (i >= 0) rec.thaw.splice(i, 1); };
    }
    function stats() {
      var n = 0;
      hosts.forEach(function (rec) { if (rec.frozen || (hiddenTab && rec.dark)) n++; });
      return { observed: hosts.size, frozen: n, deferred: totals.deferred, flushed: totals.flushed, discovers: totals.discovers, passes: totals.passes };
    }
    win.WsPanelFreeze = { panelOf: panelOf, frozen: frozen, defer: defer, thaw: thaw, onThaw: onThaw, stats: stats };
    attach();
    schedule(true);
  })(window);
