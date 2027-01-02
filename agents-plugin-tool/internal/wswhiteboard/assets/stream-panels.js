// Panel fold state, clocks, link menus, and history bindings.
  // Current panel folds follow pN; historical-version folds still use their
  // independent entry keys. The additive browser record is not board data.
  // A record exists only once the reader explicitly folds or unfolds a panel
  // (a fold control or header click, a paired head button): first sight,
  // capture, restore and server-closed defaults never write one, so the
  // server's default (every latest panel of an open topic opens) stands.
  // The v2 key drops the old auto-captured records once: those could not be
  // told from real folds, so earlier folds and read marks reset (8291).
  function panelStateKit(win) {
    var doc = win.document || document, html = doc.documentElement;
    function currentScope() {
      return (html && html.getAttribute && (html.getAttribute('data-rid') || html.getAttribute('data-wb-reply'))) || '';
    }
    function syncExpanded(panel, open) {
      panel.querySelectorAll(':scope > .entry-panel-head, :scope > .entry-panel-tools > .pchev').forEach(function (b) {
        b.setAttribute('aria-expanded', String(!!open));
      });
    }
    // A pointer that lands just beside a header control, off the title text,
    // was aimed at the control: it must not open or scroll the panel.
    function besideTools(e, panel, head) {
      var rects = [];
      panel.querySelectorAll(':scope > .entry-panel-tools > :not(.pchev)').forEach(function (b) {
        var r = b.getBoundingClientRect();
        if (r.width && r.height && getComputedStyle(b).visibility !== 'hidden') rects.push(r);
      });
      if (!rects.length) return false;
      var left = Math.min.apply(null, rects.map(function (r) { return r.left; }));
      var right = Math.max.apply(null, rects.map(function (r) { return r.right; }));
      var top = Math.min.apply(null, rects.map(function (r) { return r.top; }));
      var bottom = Math.max.apply(null, rects.map(function (r) { return r.bottom; }));
      if (e.clientY < top - 12 || e.clientY > bottom + 12) return false;
      var beside = getComputedStyle(head).direction === 'rtl' ?
        e.clientX >= right && e.clientX <= right + 20 : e.clientX <= left && e.clientX >= left - 20;
      if (!beside) return false;
      var recap = head.querySelector('.entry-recap');
      if (!recap) return true;
      // Only the title line under the pointer counts, clipped to the recap box.
      var box = recap.getBoundingClientRect(), range = doc.createRange();
      range.selectNodeContents(recap);
      return !Array.prototype.some.call(range.getClientRects(), function (r) {
        return e.clientX >= Math.max(r.left, box.left) && e.clientX <= Math.min(r.right, box.right) &&
          e.clientY >= Math.max(r.top, box.top) && e.clientY <= Math.min(r.bottom, box.bottom);
      });
    }
    function bindHeader(onIntend) {
      // Header and chevron are native buttons, so Enter and Space arrive here
      // as clicks with detail 0. Every other tool keeps its own behavior.
      function panelHeader(e) {
        var target = e.target;
        if (target && target.nodeType === 3) target = target.parentElement;
        if (!target || !target.closest) return;
        var fold = target.closest('.entry-panel-tools > .pchev');
        var head = fold ? null : target.closest('.entry-panel-head');
        var panel = fold ? fold.parentElement.parentElement : head && head.parentElement;
        if (!panel || !panel.matches('div.entry-panel')) return;
        if (head) {
          var sel = window.getSelection && window.getSelection();
          if (sel && !sel.isCollapsed && head.contains(sel.anchorNode)) { e.preventDefault(); return; }
          if (e.detail > 0 && besideTools(e, panel, head)) { e.preventDefault(); return; }
        }
        e.preventDefault();
        // Maximized panels stay open until d-min restores them; header body clicks scroll to top.
        if (panel.hasAttribute('data-max')) {
          if (!fold) {
            if (typeof panel.scrollTo === 'function') panel.scrollTo({ top: 0, behavior: 'instant' });
            var body = panel.querySelector(':scope > .entry-body');
            if (body && typeof body.scrollTo === 'function') body.scrollTo({ top: 0, behavior: 'instant' });
          }
          return;
        }
        if (panel.classList.contains('msg')) return;
        var open = isPanelOpen(panel);
        // Only .pchev folds; the header body opens a closed panel or scrolls an open one.
        if (fold || !open) {
          var next = !open;
          if (onIntend) onIntend(panel, next);
          setPanelOpen(panel, next);
          return;
        }
        var sel2 = window.getSelection && window.getSelection();
        if (sel2 && !sel2.isCollapsed) return;
        var sc = panel.parentElement;
        while (sc && !/auto|scroll/.test(getComputedStyle(sc).overflowY)) sc = sc.parentElement;
        sc = sc || doc.scrollingElement || doc.documentElement;
        var main = sc === doc.scrollingElement || sc === doc.documentElement;
        var topic = panel.closest('section.topic'), tophead = topic && topic.querySelector(':scope > .tophead');
        var clear = tophead ? (parseFloat(getComputedStyle(tophead).getPropertyValue('--wb-rail-top')) || 0) + tophead.offsetHeight : 0;
        var origin = main ? 0 : sc.getBoundingClientRect().top + (parseFloat(getComputedStyle(sc).paddingTop) || 0);
        // Use the natural article top: the header itself may already be sticky.
        var top = sc.scrollTop + panel.parentElement.getBoundingClientRect().top - origin - clear;
        if (window.WsBoardScroll && window.WsBoardScroll.owns(sc)) window.WsBoardScroll.jump(top, { behavior: 'instant', knownTop: sc.scrollTop, max: sc.scrollHeight - sc.clientHeight });
        else sc.scrollTo({ top: top, behavior: 'instant' });
      }
      doc.addEventListener('click', panelHeader, true);
      doc.addEventListener('toggle', function (e) {
        var p = e.target;
        if (p && p.matches && p.matches('.entry-panel')) syncExpanded(p, isPanelOpen(p));
      }, true);
    }
    if (!currentScope()) { bindHeader(null); return null; }
    var KEY = 'ws.whiteboard.panels.v2', OLD_KEY = 'ws.whiteboard.panels', CAP = 200, records = new Map(), loaded = new Set(), storage = null;
    try {
      storage = win.localStorage;
      if (storage.getItem(OLD_KEY) !== null) storage.removeItem(OLD_KEY);
      var saved = JSON.parse(storage.getItem(KEY) || '[]');
      if (Array.isArray(saved)) saved.forEach(function (r) {
        if (r && typeof r.key === 'string' && /\/p[1-9][0-9]*$/.test(r.key) && typeof r.folded === 'boolean' && /^e[1-9][0-9]*$/.test(r.read || '') && /^e[1-9][0-9]*$/.test(r.seen || '')) {
          records.set(r.key, r); loaded.add(r.key);
        }
      });
    } catch (_) {}
    function put(r) {
      records.delete(r.key); records.set(r.key, r);
      // Open-panel read marks must not evict the existing 200-fold budget.
      var same = Array.from(records.values()).filter(function (v) { return v.folded === r.folded; });
      same.slice(0, Math.max(0, same.length - CAP)).forEach(function (v) { records.delete(v.key); });
      try { if (storage) storage.setItem(KEY, JSON.stringify(Array.from(records.values()))); } catch (_) {}
    }
    function info(panel) {
      if (!panel || !panel.classList.contains('entry-panel')) return null;
      var scope = currentScope();
      if (!scope) return null;
      var article = panel.closest('.wb-entry[data-panel]');
      if (!article || article.classList.contains('historical')) return null;
      var id = article.getAttribute('data-panel'), entry = article.getAttribute('data-entry');
      if (!/^p[1-9][0-9]*$/.test(id || '') || !/^e[1-9][0-9]*$/.test(entry || '')) return null;
      return { panel: panel, article: article, id: id, entry: entry, key: scope + '/' + id };
    }
    function hasRecord(panel) {
      var i = info(panel);
      return !!(i && records.has(i.key));
    }
    // An explicit reader fold (open false) or unfold (open true) is the
    // only writer that may create a record.
    function chose(i, open) {
      var r = records.get(i.key) || { key: i.key, folded: !open, read: i.entry, seen: i.entry };
      r.folded = !open; r.seen = i.entry;
      if (open) r.read = i.entry;
      put(r);
      return r;
    }
    function badge(i, r) {
      var pending = !!r && r.folded && r.read !== i.entry, b = i.panel.querySelector('.wb-panel-updated');
      if (b) b.hidden = !pending;
      i.article.classList.toggle('wb-panel-pending', pending);
    }
    function restorePanel(panel) {
      var i = info(panel);
      if (!i) return false;
      var intent = panel._wbPanelIntent;
      if (intent && intent.entry === i.entry && intent.open === isPanelOpen(panel)) toggle(panel);
      var r = records.get(i.key);
      // No reader choice: the server's open/closed default stands untouched.
      if (!r) { badge(i, null); return true; }
      var changed = r.seen !== i.entry;
      r.seen = i.entry;
      if (!r.folded && r.read !== i.entry) { r.read = i.entry; changed = true; }
      if (isPanelOpen(panel) !== !r.folded) setPanelOpen(panel, !r.folded);
      badge(i, r);
      if (changed) put(r);
      return true;
    }
    function toggle(panel) {
      var i = info(panel);
      if (!i) return false;
      var r = records.get(i.key), intent = panel._wbPanelIntent, open = isPanelOpen(panel);
      // Native toggle is also emitted for programmatic attribute changes
      // (server defaults, morphs, restores). Only a matching explicit intent
      // reaches storage; a navigation open (no user mark) only updates a
      // choice the reader already made, so it acknowledges a pending fold.
      if (!intent || intent.entry !== i.entry || intent.open !== open || (!intent.user && !r)) {
        if (intent && intent.open === open) delete panel._wbPanelIntent;
        badge(i, r); return false;
      }
      delete panel._wbPanelIntent;
      badge(i, chose(i, open));
      return true;
    }
    function opened(panel) {
      var i = info(panel);
      if (!i) return;
      panel._wbPanelIntent = { entry: i.entry, open: true };
      setPanelOpen(panel, true);
      toggle(panel);
    }
    function panels(root) { return Array.from(root.querySelectorAll('.entry-panel[data-key]')).filter(function (p) { return !!info(p); }); }
    // A capture carries the reader's existing choices only; it never turns
    // a panel's current (server or transient) state into a record.
    function capturePanels(root) {
      var out = [];
      panels(root).forEach(function (p) {
        var i = info(p), r = records.get(i.key);
        if (r) out.push({ key: r.key, folded: r.folded, read: r.read, seen: i.entry });
      });
      return out;
    }
    function restoreSnapshot(root, saved) {
      // Entry-key `folds` without `panels` were whole-DOM states, server
      // defaults included: they are not reader choices and are ignored.
      var scope = currentScope();
      if (!scope || !Array.isArray(saved.panels)) return;
      saved.panels.forEach(function (r) {
        if (r && typeof r.key === 'string' && r.key.indexOf(scope + '/') === 0 && !loaded.has(r.key) && typeof r.folded === 'boolean' && /^e[1-9][0-9]*$/.test(r.read || '') && /^e[1-9][0-9]*$/.test(r.seen || '')) put(Object.assign({}, r));
      });
    }

    // An explicit reader fold or open (a fold control or closed-header click).
    // Every panel carries the mark, historical versions too: the host's toggle
    // listener persists only marked toggles. A latest fold is written at once,
    // before any morph can replace the element.
    function intend(panel, open) {
      var i = info(panel), a = panel.closest && panel.closest('.wb-entry[data-entry]');
      panel._wbPanelIntent = { entry: i ? i.entry : a && a.getAttribute('data-entry'), open: open, user: true };
      if (i && !open) chose(i, false);
      if (typeof window !== 'undefined' && window.wbHistory && window.wbHistory.disclosure) {
        var dk = window.wbHistory.disclosure.keyOf(panel);
        if (dk) window.wbHistory.disclosure.set(dk, !!open);
      }
    }
    bindHeader(intend);
    // The dashboard already owns the toggle listener and calls this kit.
    // Standalone pages have no host listener, so bind the same policy here.
    // It sees the panels' synthetic toggles in capture like any native one.
    if (!html.getAttribute('data-rid')) doc.addEventListener('toggle', function (e) {
      var d = e.target;
      if (!d) return;
      var disc = typeof window !== 'undefined' && window.wbHistory && window.wbHistory.disclosure;
      if (d.tagName === 'DETAILS') {
        var prog = d._wbProgToggle;
        if (prog && prog.open === !!d.open) { delete d._wbProgToggle; return; }
        delete d._wbProgToggle;
        if (disc) { var dk = disc.keyOf(d); if (dk) disc.set(dk, !!d.open); }
        return;
      }
      var intent = d._wbPanelIntent;
      toggle(d);
      if (intent && intent.user && intent.open === isPanelOpen(d)) {
        if (d._wbPanelIntent === intent) delete d._wbPanelIntent;
        if (disc) { var pk = disc.keyOf(d); if (pk) disc.set(pk, !!intent.open); }
      }
    }, true);
    return { restore: restorePanel, hasRecord: hasRecord, toggle: toggle, opened: opened, intend: intend, capture: capturePanels, snapshot: restoreSnapshot };
  }
  var kit = viewKit(window);
  var panelState = panelStateKit(window);
  // Tab-scoped session disclosure store (ws.wb.disclosure.v1, LRU CAP=500).
  // Persists explicit reader toggles and viewport-protected demotions across
  // session switches, virtual eviction, range replays, and same-tab reloads.
  function disclosureKit(win) {
    var doc = win.document || document, html = doc.documentElement;
    var KEY = 'ws.wb.disclosure.v1', CAP = 500, map = new Map(), storage = null, lastErr = null, tailKey = null;
    function currentScope() {
      return (html && html.getAttribute && (html.getAttribute('data-rid') || html.getAttribute('data-wb-reply'))) || '';
    }
    try { storage = win.sessionStorage || null; } catch (err) { lastErr = err || true; storage = null; }
    if (storage) {
      try {
        var raw = storage.getItem(KEY);
        if (raw) {
          var parsed = JSON.parse(raw);
          if (Array.isArray(parsed)) {
            parsed.forEach(function (pair) {
              if (Array.isArray(pair) && typeof pair[0] === 'string' && pair[0] && typeof pair[1] === 'boolean') {
                map.delete(pair[0]);
                map.set(pair[0], pair[1]);
                tailKey = pair[0];
              }
            });
            while (map.size > CAP) {
              var oldest = map.keys().next().value;
              map.delete(oldest);
              if (oldest === tailKey) tailKey = null;
            }
          }
        }
      } catch (err) { lastErr = err || true; }
    }
    function persist() {
      if (!storage) return false;
      try {
        storage.setItem(KEY, JSON.stringify(Array.from(map.entries())));
        lastErr = null;
        return true;
      } catch (err) {
        lastErr = err || true;
        return false;
      }
    }
    function keyOf(el) {
      if (!el || !el.getAttribute) return null;
      var scope = currentScope();
      if (!scope) return null;
      var cl = el.classList;
      if (cl && (cl.contains('rended') || cl.contains('d-turn-live') || cl.contains('peer'))) return null;
      var tag = el.tagName;
      if (tag === 'DIV' && cl && cl.contains('entry-panel')) {
        var id = el.getAttribute('id') || '';
        if (/^p[1-9][0-9]*$/.test(id)) return scope + '/panel:' + id;
        var pdk = el.getAttribute('data-key') || '';
        return pdk && pdk.indexOf('history:') !== 0 ? scope + '/' + pdk : null;
      }
      if (tag === 'DETAILS') {
        var dk = el.getAttribute('data-key') || '';
        return dk && dk.indexOf('history:') !== 0 ? scope + '/' + dk : null;
      }
      return null;
    }
    function get(key) {
      return typeof key === 'string' && map.has(key) ? map.get(key) : undefined;
    }
    function has(key) {
      return typeof key === 'string' && map.has(key);
    }
    function set(key, open) {
      if (typeof key !== 'string' || !key) return false;
      var val = !!open;
      if (!lastErr && key === tailKey && map.get(key) === val) return true;
      map.delete(key);
      map.set(key, val);
      tailKey = key;
      while (map.size > CAP) {
        var oldest = map.keys().next().value;
        map.delete(oldest);
        if (oldest === tailKey) tailKey = null;
      }
      persist();
      return true;
    }
    function del(key) {
      if (typeof key !== 'string' || !map.delete(key)) return false;
      if (key === tailKey) tailKey = null;
      persist();
      return true;
    }
    function deleteMany(keys) {
      if (!Array.isArray(keys) || !keys.length) return false;
      var changed = false;
      for (var i = 0; i < keys.length; i++) {
        var k = keys[i];
        if (typeof k === 'string' && map.delete(k)) {
          if (k === tailKey) tailKey = null;
          changed = true;
        }
      }
      if (changed) persist();
      return changed;
    }
    function forgetOne(d) {
      if (!d || d.tagName !== 'DETAILS') return false;
      if (d.classList && d.classList.contains('entry-panel')) return false;
      if (!d.hasAttribute || !d.hasAttribute('data-key')) return false;
      var k = keyOf(d);
      if (!k || !map.delete(k)) return false;
      if (k === tailKey) tailKey = null;
      return true;
    }
    function forget(el) {
      if (!el) return false;
      var changed = forgetOne(el);
      if (el.querySelectorAll) {
        el.querySelectorAll('details[data-key]').forEach(function (d) {
          if (forgetOne(d)) changed = true;
        });
      }
      if (changed) persist();
      return changed;
    }
    function restoreOne(d) {
      if (!d) return;
      if (d.tagName === 'DIV' && d.classList && d.classList.contains('entry-panel')) {
        var ps = typeof panelState !== 'undefined' && panelState;
        if (ps && ps.restore(d) && ps.hasRecord(d)) return;
        var pk = keyOf(d), pv = pk ? get(pk) : undefined;
        if (typeof pv === 'boolean' && isPanelOpen(d) !== pv) setPanelOpen(d, pv);
        return;
      }
      if (d.tagName === 'DETAILS') {
        var dk = keyOf(d), dv = dk ? get(dk) : undefined;
        if (typeof dv === 'boolean' && isPanelOpen(d) !== dv) setPanelOpen(d, dv);
      }
    }
    function restore(el) {
      if (!el) return;
      if (el.tagName === 'DETAILS' || (el.tagName === 'DIV' && el.classList && el.classList.contains('entry-panel'))) restoreOne(el);
      if (el.querySelectorAll) el.querySelectorAll('details[data-key], div.entry-panel[data-key]').forEach(restoreOne);
    }
    if (doc && doc.addEventListener && !(html && html.getAttribute && html.getAttribute('data-rid'))) {
      doc.addEventListener('click', function (e) {
        var t = e && e.target;
        if (t && t.nodeType === 3) t = t.parentElement;
        if (!t || !t.closest) return;
        var sum = t.closest('summary');
        var det = sum && sum.parentElement;
        if (det && det.tagName === 'DETAILS' && det._wbProgToggle) delete det._wbProgToggle;
      }, true);
    }
    return {
      CAP: CAP,
      get lastError() { return lastErr; },
      get: get,
      set: set,
      has: has,
      delete: del,
      deleteMany: deleteMany,
      forget: forget,
      restore: restore,
      keyOf: keyOf
    };
  }
  var disclosure = disclosureKit(window);
  window.wbHistory = { init: init, reset: resetHistory, capture: capture, prepare: prepare, restore: restore, loadTarget: loadTarget, seekPalette: seekPalette, hold: holdRow, release: releaseRow, releasePending: releasePending, target: targetOutcome, navigate: navigate, resolveTarget: resolveTarget, loading: loading, hydrateAll: hydrateAll, hydrateDetached: hydrateDetached, refreshImages: refreshImages,
    evictOffscreen: evictOffscreen, forgetTopic: forgetTopic, evictedEntries: evictedEntries,
    refreshEntries: refreshEntries, retryEntries: retryEntries, deferredEntries: deferredEntries,
    disclosure: disclosure,
    restorePanel: function (p) {
      if (!panelState) return false;
      var handled = panelState.restore(p);
      return !!(handled && panelState.hasRecord(p));
    },
    panelToggle: function (p) { return !!panelState && panelState.toggle(p); },
    loadEntry: function (body) {
      if (!body || !body.matches || !body.matches('.entry-body[data-lazy]')) return false;
      if (entryLoad(body)) return true;
      var topic = body.closest && body.closest('section.topic');
      if (topic) hydrateTopic(topic);
      return false;
    },
    labelFold: function (fold, from, to) { rangeLabel(fold, from, to); },
    watch: kit.watch, unwatch: kit.unwatch, sweep: sweepHistory, seen: kit.seen, keep: kit.keep, pin: kit.pin, pinning: kit.pinning, place: kit.place, keeping: kit.keeping, jump: kit.jump, bands: kit.bands, snapshot: kit.snapshot, rendered: kit.rendered, own: kit.own };
  // Keep the exact local timestamp visible on hover after live updates.
  document.addEventListener('mouseover', function (e) {
    var t = e.target && e.target.closest && e.target.closest('time.entry-at[data-at]');
    if (t && t.getAttribute('data-stamp')) t.title = t.getAttribute('data-stamp');
  });
  // re:#pN scrolls to and flashes the card it answers without unfolding it;
  // the pending chip names a panel that has not been posted and stays inert.
  // A pin may live in another topic (loaded, deferred, gap, lazy, or docked),
  // so delegate to the dashboard's board-wide jumper when present, else search
  // the whole whiteboard document as form.js/pill.js/panel-diff.js do.
  function chipJump(chip) {
    var id = chip.getAttribute('data-jump');
    if (window.wbBoardJump) { window.wbBoardJump(id, { quiet: true }); return; }
    var gate = window.wbPill && window.wbPill.beforeNavigate;
    if (gate && !gate(function () { chipJump(chip); })) return;
    // A dashboard card fold hides the whole topic; reveal it before geometry.
    loadTarget(document, id, window.WsCards && window.WsCards.unfoldTopic, false, { quiet: true, keep: !!gate });
  }
  document.addEventListener('click', function (e) {
    var chip = e.target.closest && e.target.closest('.wb-rechip');
    if (!chip) return;
    e.preventDefault();
    if (!chip.classList.contains('pending') && valid(chip.getAttribute('data-jump'))) chipJump(chip);
  }, true);
  document.addEventListener('click', function (e) {
    var mentionButton = e.target.closest && e.target.closest('button.pfmention');
    if (mentionButton) {
      e.preventDefault(); e.stopPropagation();
      if (window.wbOpenBoardNote) window.wbOpenBoardNote(mentionButton);
    }
  }, true);
  var bind = window.wbBindBoard;
  if (bind) {
    window.wbBindBoard = function (root) { bind(root); init(root); };
    window.wbBindBoard.wbHistoryBound = true;
  }
  init(document);
  refreshImages(document);
  // A fold that focus held back runs once focus leaves (collapse returns at
  // once for cards still in view or with nothing loaded).
  document.addEventListener('focusout', function () {
    window.setTimeout(function () { histories(document).forEach(collapse); }, 0);
  });
})();
