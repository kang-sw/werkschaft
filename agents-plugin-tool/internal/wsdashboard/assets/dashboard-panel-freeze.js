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
    var ATTRS = ["data-active", "data-cv-off", "hidden", "data-max", "data-has-panel-max",
      "data-open-asks", "data-overview-live", "data-treply-open", "data-no", "aria-expanded", "aria-pressed", "open"];
    var PROTECTION = ".wb-asks, .tm-host, .xterm, iframe.doc-frame, [data-max], [data-has-panel-max], .wb-treply[data-treply-open=\"1\"], " +
      "[aria-haspopup][aria-expanded=\"true\"], dialog[open], .tpop, .bpc-pop, textarea, input, [data-no], .opt[aria-pressed=\"true\"]";
    var OWNER = { name: "panel-freeze" }, READ_JOB = { owner: OWNER, key: "read" }, WRITE_JOB = { owner: OWNER, key: "write" };
    var hosts = new Map(), boxes = [], io = null, mo = null;
    var byContainer = new WeakMap(), undocked = [], offsets = new WeakMap();
    var dirtyHosts = new Set(), pinnedHosts = new Set(), selHosts = new Set(), compHost = null;
    var epoch = 0, readQueued = false, writeQueued = false, hiddenTab = !!fdoc.hidden, held = 0, scrollFixes = [];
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
    // Index each host under its split, page and gallery ancestors. A removed
    // subtree can be empty by delivery time, so keep its old membership until
    // all records in the batch have been collected.
    function unindex(host, rec) {
      rec.groups.forEach(function (group) { group.delete(host); });
      rec.groups.length = 0;
    }
    function index(host, rec) {
      unindex(host, rec);
      for (var n = host; n && n.nodeType === 1; n = n.parentNode) {
        var group = byContainer.get(n);
        if (!group) byContainer.set(n, group = new Set());
        group.add(host);
        rec.groups.push(group);
        if (boxes.indexOf(n) >= 0) break;
      }
    }
    function track(host, deferSchedule) {
      var rec = hosts.get(host);
      if (rec) return rec;
      rec = { seen: null, frozen: false, dark: null, keep: false, wake: false, pin: -1, forced: false, groups: [], dirty: new Map(), thaw: [] };
      hosts.set(host, rec);
      index(host, rec);
      dirtyHosts.add(host);
      if (io) io.observe(host);
      // A newly seen host is evaluated without starting a new epoch, so a
      // forced thaw elsewhere keeps its hold through this pass.
      if (!deferSchedule) schedule(false);
      return rec;
    }
    function drop(host, rec) {
      unindex(host, rec);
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
    // Only initial attachment and session boot need a full discovery.
    function attach() {
      if (!mo || !fdoc.getElementById) return;
      var gal = fdoc.getElementById("bgal"), conv = fdoc.getElementById("conv-pages");
      [gal, conv].forEach(function (box) {
        if (!box || boxes.indexOf(box) >= 0) return;
        boxes.push(box);
        needDiscover = true;
        if (box === gal) {
          mo.observe(box, { attributes: true, attributeFilter: ["hidden"] });
          var vp = childWith(box, "gal-viewport");
          if (vp) mo.observe(vp, { attributes: true, childList: true, subtree: true, attributeFilter: ATTRS });
        } else {
          mo.observe(box, { attributes: true, childList: true, subtree: true, attributeFilter: ATTRS });
        }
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
      // The committed state gates projection until the write phase can
      // remove the skip and flush. Hidden documents may not get that frame.
      if (!hiddenTab) return rec.frozen;
      if (rec.dark === false && rec.pin === epoch) return false;
      return (rec.dark = !keepAwake(host));
    }
    function mark(el, name, on) {
      if (on === el.hasAttribute(name)) return;
      if (on) el.setAttribute(name, ""); else el.removeAttribute(name);
    }

    // Dropping data-active lets Chromium skip the body and zero scrollTop
    // before readPass. Keep just the departing page's live scrollers rendered
    // until that mutation's writePass replaces this mark with the real lease.
    function beforeHide(page) {
      var group = byContainer.get(page);
      if (group) group.forEach(function (host) {
        if (!hosts.get(host).frozen && bodyOf(host)) mark(host, "data-wb-protected", true);
      });
    }

    // An explicit jump owns even a zero offset. A skip restore may already
    // be queued between the read and write phases.
    function clearSavedOffset(el) {
      if (!el) return;
      offsets.delete(el);
      for (var i = scrollFixes.length - 1; i >= 0; i--) {
        if (scrollFixes[i].el === el) scrollFixes.splice(i, 1);
      }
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
      if (readQueued || hiddenTab) return;
      readQueued = true;
      wsReadPhase(readPass, READ_JOB);
    }
    function readPass() {
      readQueued = false;
      if (hiddenTab || (!needDiscover && !hosts.size && !undocked.length)) return;
      var fixes = [];
      var list = dirtyAll ? hosts : dirtyHosts;
      list.forEach(function (v, k) {
        var host = dirtyAll ? k : v;
        var rec = dirtyAll ? v : hosts.get(host);
        if (!rec || rec.frozen || rec.forced || !host.isConnected) return;
        var body = bodyOf(host);
        if (!body) return;
        // The offset follows the scroller across a move. Only restore a
        // skipped body's zero, never overwrite a reveal's nonzero offset.
        var top = body.scrollTop, saved = offsets.get(body);
        if (saved && top === 0) fixes.push({ el: body, top: saved });
        else if (top > 0) offsets.set(body, top);
      });
      scrollFixes = fixes;
      if (!writeQueued) { writeQueued = true; wsWritePhase(writePass, WRITE_JOB); }
    }
    function transfer(host, job) {
      var map = track(host, true).dirty, prev = map.get(job.key);
      if (!prev || prev.order < job.order) map.set(job.key, job);
    }
    function runJob(job) {
      if (!job.el.isConnected) return;
      // A previously undocked unit can be docked again before this write.
      var host = hostOf(job.el), rec = hosts.get(host);
      if (rec && rec.frozen) { transfer(host, job); return; }
      var fn = job.fn;
      totals.flushed++;
      try { fn(); } catch (e) { if (win.console) win.console.error(e); }
    }
    function flushRec(host, rec) {
      var jobs = Array.from(rec.dirty.values());
      rec.dirty.clear();
      jobs.forEach(runJob);
      rec.thaw.slice().forEach(function (fn) {
        try { fn(host); } catch (e) { if (win.console) win.console.error(e); }
      });
    }
    function writePass() {
      writeQueued = false;
      if (hiddenTab) return;
      totals.passes++;
      attach();
      if (needDiscover) { needDiscover = false; discover(); }
      var fixes = scrollFixes;
      scrollFixes = [];
      fixes.forEach(function (f) { if (f.el.isConnected) f.el.scrollTop = f.top; });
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
        mark(host, "data-wb-frozen", next);
        if (!next) {
          var body = bodyOf(host), thawing = rec.frozen || wasForced;
          if (thawing && offsets.has(body)) { dirtyHosts.add(host); schedule(false); }
          else if (body) offsets.delete(body);
          if (thawing || rec.wake || rec.dirty.size) thawed.push([host, rec]);
        }
        rec.frozen = next;
        rec.wake = false;
      });
      thawed.forEach(function (t) { flushRec(t[0], t[1]); });
      undocked.splice(0).forEach(runJob);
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
    // Stop at panel boundaries. A split can arrive populated or be filled
    // in place. Neither case calls for searching existing pages or bodies.
    function added(n, moved) {
      if (n.nodeType !== 1 || !n.isConnected) return;
      if (n.matches(HOST)) { moved.add(n); return; }
      if (n.matches(".gal-rail, .gal-sys-page, .gal-plus")) return;
      for (var i = 0; i < n.children.length; i++) added(n.children[i], moved);
    }
    function protectionChanged(nodes) {
      for (var i = 0; i < nodes.length; i++) {
        var n = nodes[i];
        if (n.nodeType === 1 && (n.matches(PROTECTION) || (n.children.length && n.querySelector(PROTECTION)))) return true;
      }
      return false;
    }
    function mutations(records) {
      var moved = new Set(), changed = new Set(), removed = new Set();
      function touch(h) { changed.add(h); }
      function move(h) { moved.add(h); }
      records.forEach(function (r) {
        var t = r.target, group = byContainer.get(t);
        if (r.type === "attributes") {
          if (group && group.size) { group.forEach(touch); return; }
          if (r.attributeName === "hidden" && !t.matches(".tpop, .bpc-pop")) return;
          if (r.attributeName === "aria-expanded" && !t.hasAttribute("aria-haspopup")) return;
          if (r.attributeName === "aria-pressed" && !t.matches(".opt[data-opt]")) return;
          if (r.attributeName === "open" && !t.matches("dialog")) return;
          if (r.attributeName === "data-active" || r.attributeName === "data-cv-off") return;
          var owner = hostOf(t);
          if (owner) touch(owner);
          return;
        }
        if (t.closest(".tm-host, .xterm, .gal-rail")) return;
        var h = hostOf(t);
        if (h) {
          if (r.removedNodes.length) removed.add(h);
          if (t === h || protectionChanged(r.addedNodes) || protectionChanged(r.removedNodes)) touch(h);
          return;
        }
        if (t.closest(".gal-sys-page, .gal-plus")) return;
        r.removedNodes.forEach(function (n) {
          var old = byContainer.get(n);
          if (old) old.forEach(move);
        });
        r.addedNodes.forEach(function (n) { added(n, moved); });
      });
      moved.forEach(function (h) {
        var rec = hosts.get(h);
        if (rec) {
          removed.add(h);
          if (h.isConnected) index(h, rec);
        }
        if (h.isConnected) touch(h);
      });
      // Resolve moves against the final tree before releasing any old host.
      // Collect first so a swap cannot overwrite the other pane's same key.
      var jobs = [];
      removed.forEach(function (h) {
        var rec = hosts.get(h);
        if (!rec) return;
        rec.dirty.forEach(function (job, key) {
          var dest = job.el.isConnected && hostOf(job.el);
          if (dest === h) return;
          rec.dirty.delete(key);
          if (dest) { jobs.push({ host: dest, job: job }); touch(dest); }
          else if (job.el.isConnected) undocked.push(job);
        });
        if (!h.isConnected) drop(h, rec);
      });
      jobs.forEach(function (entry) { transfer(entry.host, entry.job); });
      changed.forEach(function (h) {
        if (!h.isConnected) return;
        track(h, true);
        dirtyHosts.add(h);
      });
      if (changed.size || undocked.length) schedule(true);
    }
    if (win.MutationObserver) mo = new win.MutationObserver(mutations);
    function onSelectionChange() {
      var sel = win.getSelection && win.getSelection();
      if (!held && !selHosts.size && (!sel || sel.isCollapsed)) return;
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
    if (typeof onSessionReset === "function") onSessionReset(function () {
      if (mo) mo.disconnect();
      boxes.length = 0;
      hosts.forEach(function (rec, host) { drop(host, rec); });
      dirtyHosts.clear();
      dirtyAll = needDiscover = false;
      scrollFixes = [];
      undocked.length = 0;
      offsets = new WeakMap();
    });

    // --- API ------------------------------------------------------------------
    function panelOf(el) {
      var host = hostOf(el);
      if (!host || !host.isConnected) return null;
      attach();
      track(host);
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
      rec.dirty.set(key, { key: key, el: el, fn: fn, order: ++totals.deferred });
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
    win.WsPanelFreeze = { panelOf: panelOf, frozen: frozen, defer: defer, thaw: thaw, onThaw: onThaw,
      beforeHide: beforeHide, clearSavedOffset: clearSavedOffset, stats: stats };
    attach();
    schedule(true);
  })(window);
