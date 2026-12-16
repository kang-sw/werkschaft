// History target navigation, snapshot restore, initialization, and folding.
  // opts.quiet (a re:#pN chip) materializes and flashes the target card
  // without unfolding it; every other landing opens the target panel.
  function materialize(root, id, beforeGeometry, opts) {
    var node = find(root, id);
    if (node) { if (beforeGeometry) beforeGeometry(node); return node; }
    var cached = null, tok = null;
    root.querySelectorAll('.wb-history-spacer').forEach(function (n) {
      if (!cached) spState(n).t.some(function (t) { var r = rowRecords.get(t); return r && r.ids.indexOf(id) >= 0 && (cached = n, tok = t); });
    });
    if (cached) {
      var host = cached.closest('.wb-history');
      if (beforeGeometry) beforeGeometry(host);
      restoreTokens(host, cached, function (t) { return t === tok; }); admitted(host, true);
      node = find(host, id);
      if (node) return node;
    }
    var deferred = deferredTemplates(root, false).find(function (t) {
      return !!find(t.content, id) || gaps(t.content).some(function (g) { return !!find(payload(g), id); });
    });
    if (deferred) {
      var fragment = deferred.content.cloneNode(true), topic = fragment.querySelector('.topic');
      deferred.parentElement.insertBefore(fragment, deferred);
      if (beforeGeometry) beforeGeometry(topic);
      deferred.remove(); init(topic); admitted(topic);
      return materialize(root, id, beforeGeometry, opts);
    }
    var gap = gaps(root).find(function (g) { return !!find(payload(g), id); });
    if (!gap) return null;
    var h = gap.closest('.wb-history');
    if (beforeGeometry) beforeGeometry(h);
    init(h);
    var target = find(payload(gap), id), row = target.closest('.timeline-row');
    openTarget(target, opts);
    if (!row) return null;
    var kept = kit.keep(h);
    var prefix = split(gap, row);
    // A bottom-window fill may be waiting for an offscreen frame's height
    // in this same gap. Navigation must admit its known target immediately;
    // the pending window still owns the remaining rows and resumes normally.
    if (h._wbHistoryPending.some(function (p) { return p.gap === gap || p.fallback === gap; })) {
      take(gap, 'down'); loadedRows.add(row); refresh(gap);
      h._wbHistoryOut = false;
      admitted(h);
    } else load(h, gap, 'down', prefix);
    kept.apply();
    return find(h, id);
  }
  function openTarget(node, opts) {
    var quiet = !!(opts && opts.quiet);
    for (var p = node; p; p = p.parentElement) if (p.tagName === 'DETAILS' && !(quiet && p.matches('.entry-panel'))) p.open = true;
    // A folded system event hides behind its fold's system toggle.
    var fold = node.closest('.wb-lfold');
    if (fold && window.wbFold && !node.closest('.wb-entry.agent')) window.wbFold.sys(fold, true);
    if (!quiet && node.matches('.wb-entry.panel')) setPanelOpen(node.querySelector('.entry-panel'), true);
  }
  function loadTarget(root, id, beforeGeometry, fetched, opts) {
    if (!valid(id)) return null;
    var node = materialize(root || document, id, beforeGeometry, opts);
    if (!node) {
      // A target in history the page has not fetched yet resolves once its
      // topic arrives; this call returns null, as for an unknown target.
      var list = targets.get(id) || [], scope = root || document;
      if (!fetched && (lazyIn(scope) || deferredPending(scope).length) && !list.some(function (t) { return t.root === scope; })) {
        var t = { root: scope, epoch: historyEpoch, failures: fetchFailures };
        var epoch = historyEpoch;
        t.promise = hydrateTarget(scope, id).then(function () {
          if (epoch !== historyEpoch) return null;
          return resume(scope, function () {
            var rest = (targets.get(id) || []).filter(function (x) { return x !== t; });
            if (rest.length) targets.set(id, rest); else targets.delete(id);
            if (scope.isConnected === false) return null;
            // A concurrent prefetch may already have filled every placeholder.
            // Resolve the actual target, not this response's fill count; a fill
            // of some other content likewise does not prove the target exists.
            return t.claimed ? (materialize(scope, id, beforeGeometry, opts) ? true : null) : loadTarget(scope, id, beforeGeometry, true, opts);
          });
        });
        targets.set(id, list.concat([t]));
      }
      return null;
    }
    return landTarget(node, opts);
  }
  // Disclose, flash and scroll to a mounted target.
  function landTarget(node, opts) {
    openTarget(node, opts);
    var panel = node.matches('.wb-entry.panel') ? node.querySelector('.entry-panel') : node.matches('.entry-panel') ? node : null;
    if (panel && !(opts && opts.quiet)) { setPanelOpen(panel, true); if (panelState) panelState.opened(panel); }
    var mark = panel || node;
    mark.classList.toggle('flash', false); void mark.offsetWidth; mark.classList.toggle('flash', true);
    navigate(node);
    return node;
  }
  /* seekPalette lands one board search hit inside its mounted topic section
     and resolves the landed element, or null when the target is unavailable
     or the pick went stale. Order: what the page already holds, one bounded
     page cut into the lazy gap holding row.entry (seekRange), then, only for
     a historical target (anchored by an entry, or row.settled) an explicit
     click still cannot mount, the owning topic's whole history; a lazy panel
     body takes one entry= read. options.current and options.signal are asked
     before every install, so a superseded seek writes nothing. The caller
     owns mounting, pinning and unfolding the topic, focus, and the
     unavailable notice. */
  var seeks = new Set();
  function seekProtected(row) {
    var held = false;
    seeks.forEach(function (s) { if (s.row === row) held = true; });
    return held;
  }
  // Protect exactly the target's row from rolling eviction (null releases).
  function seekHold(seek, node) {
    var last = seek.row, row = seek.row = node ? rowOf(node) : null;
    if (last !== row) [last, row].forEach(function (r) {
      var h = historyHostOf(r), rec = h && rollingHosts.get(h);
      if (rec) { rec.touched.add(r); queueRolling(h, { lease: true }); }
    });
  }
  // Ids to try, best first. A panel hit names pN, which a newer version may
  // have taken since the search; its entry is the version the search saw.
  function seekIds(row) {
    var kind = row && row.kind, item = kind === 'board-item' || kind === 'board-answer';
    return (item ? ['item-' + row.id, 'check-' + row.id] : kind === 'board-panel' ? [row.panel, row.entry] : kind === 'board-entry' ? [row.entry] : []).filter(valid);
  }
  function seekPanel(node) { return node.matches('.wb-entry.panel') ? node.querySelector('.entry-panel') : node.closest('.entry-panel'); }
  function seekLazyBody(node) {
    var panel = seekPanel(node);
    return panel && Array.from(panel.children).find(function (n) { return n.matches('.entry-body[data-lazy]'); }) || null;
  }
  function seekLand(node) {
    var panel = seekPanel(node);
    if (panel && !isPanelOpen(panel) && seekLazyBody(node)) panel._wbSeekOpen = true;
    if (panel && panel !== node && !node.matches('.wb-entry.panel')) {
      setPanelOpen(panel, true);
      if (panelState) panelState.opened(panel);
    }
    return landTarget(node);
  }
  function seekPalette(owner, row, options) {
    options = options || {};
    var epoch = historyEpoch, signal = options.signal, seek = { row: null }, waited = false;
    var ids = seekIds(row), at = /^e([1-9][0-9]*)$/.exec(row && row.entry || '');
    function live() {
      return epoch === historyEpoch && !(signal && signal.aborted) && (!options.current || !!options.current()) && !!owner && owner.isConnected !== false;
    }
    function locate() {
      var node = null;
      ids.some(function (id) { return node = materialize(owner, id, null, { quiet: true }); });
      if (node) seekHold(seek, node);
      return node;
    }
    // Geometry after a read belongs to the shared frame round (resume).
    function settle(fn) {
      function run() { return live() ? fn() : null; }
      return waited ? resume(owner, run, true) : run();
    }
    function release() {
      if (signal) signal.removeEventListener('abort', release);
      seekHold(seek, null);
      seeks.delete(seek);
    }
    if (!live()) return Promise.resolve(null);
    if (row && (row.kind === 'board-topic' || row.kind === 'board-body')) return Promise.resolve(landTarget(owner));
    if (!ids.length) return Promise.resolve(null);
    seeks.add(seek);
    if (signal) signal.addEventListener('abort', release);
    return Promise.resolve().then(function () {
      var node = live() ? locate() : null;
      if (node || !at || !live()) return node;
      waited = true;
      return seekRange(owner, +at[1], row.visibleAfter, ids, live, locate, true);
    }).then(function (node) {
      // An unanchored item that is not settled is open, never in history.
      if (node || options.origin !== 'click' || !(at || row.settled === true) || !live() || !lazyIn(owner)) return node;
      waited = true;
      return hydrateTopic(owner, { immediate: true, current: live }).then(function () { return settle(locate); });
    }).then(function (node) {
      var body = node && live() && seekLazyBody(node), read = body && entryRead(body, live);
      if (read) waited = true;
      return read ? read.then(function () { return node.isConnected ? node : settle(locate); }) : node;
    }).then(function (node) {
      return node ? settle(function () { return node.isConnected ? seekLand(node) : null; }) : null;
    }).then(function (node) { release(); return node || null; }, function (e) {
      release();
      console.warn('Palette seek failed', e);
      return null;
    });
  }
  function resolveTarget(node) {
    if (typeof node === 'string') {
      var id = node.replace(/^#/, ''), alternate = id.replace(/^(item|check)-/, function (prefix) { return prefix === 'item-' ? 'check-' : 'item-'; });
      node = document.getElementById(id) || (alternate !== id && document.getElementById(alternate));
    }
    return node || null;
  }
  function navigate(node, options) {
    node = resolveTarget(node);
    if (!node) return null;
    // On the dashboard a topic may stand on a docked gallery page that is
    // not shown: that page shows first. A docked topic scrolls in its
    // pane's body (.gal-pbody) under a head that does not stick.
    if (window.WsCards && window.WsCards.activate) window.WsCards.activate(node);
    var anchor = window.WsBoardAnchor, card = anchor && anchor.owner && anchor.owner(node);
    if (card) {
      var smooth = !!(options && options.behavior === "smooth") && !(window.matchMedia && matchMedia("(prefers-reduced-motion: reduce)").matches);
      if (node === card) {
        anchor.select(card, { smooth: smooth });
        return node;
      }
      // Snap the deck synchronously before inner measurement so viewport()
      // sees the owning panel on screen.
      anchor.select(card, { smooth: false });
    }
    function clearance() {
      var topic = node.closest('.topic'), head = topic && topic.querySelector('.tophead'), offset = 0;
      var style = head && window.getComputedStyle(head);
      var sticky = style && style.position === 'sticky';
      if (sticky) offset = (parseFloat(style.top) || 0) + head.offsetHeight;
      var host = topic && (topic.closest('.gal-pane') || topic.closest('#bcol') || topic.closest('.wrap'));
      var wrap = host && host.querySelector('.oq-wrap.wb-oq-top'), pill = wrap && wrap.querySelector('.oq-pill');
      // The top pill hides only at the scroller's home with nothing above,
      // so its slot counts while hidden too: a landing that reveals it must
      // not move the destination (its CSS height reads while hidden).
      var pillH = pill ? pill.offsetHeight || parseFloat(window.getComputedStyle(pill).height) || 0 : 0;
      if (pillH) {
        var pillTop = parseFloat(window.getComputedStyle(wrap).top) || 0;
        offset = Math.max(offset + (sticky ? 10 + pillH : 0), pillTop + pillH);
      }
      return offset;
    }
    kit.jump(node, { centerVisible: true, alignTop: !!(options && options.alignTop) || node.matches('article.wb-entry.panel, .entry-panel, [data-panel]'), clearance: clearance, behavior: options && options.behavior || "instant" });
    return node;
  }
  function capture(root) {
    return histories(root).map(function (h) {
      var key = topicKeyOf(h), live = h.querySelector && h.querySelector('.history-live');
      var reserved = live && live.getAttribute ? (parseFloat(live.getAttribute('data-wb-reserved-h')) || 0) : 0;
      var pendingLazy = !!(h._wbFillPending || unfilled.has(key) || (h.querySelector && h.querySelector('.history-gap[data-lazy]')));
      if (reserved > 0) recordLastHeight(h, Math.max(reserved, lastHeights.get(key) || 0));
      else if (!pendingLazy && h._wbHistoryHeight > 0) recordLastHeight(h, h._wbHistoryHeight);
      var seen = kit.seen(h.closest('.topic') || h), rows = Array.from(h.querySelectorAll('.timeline-row'));
      return carried({ key: h.getAttribute('data-history'), shown: !!(seen && seen.visible),
        panels: panelState ? panelState.capture(h) : [],
        rows: rows.map(function (n) { return n.getAttribute('data-row'); }),
        order: rowKeys(h),
        evicted: spacerRecords(h).map(function (r) {
          return { key: r.key, cache: r.cache, height: r.height, loaded: r.loaded };
        }),
        entries: Array.from(h.querySelectorAll('.wb-entry')).map(function (n) { return n.id; }),
        systems: Array.from(h.querySelectorAll('.system-run .wb-entry')).map(function (n) { var f = n.closest('.system-run'); return [n.id, (f.open ? 1 : 0) | (f.classList && f.classList.contains('wb-show-sys') ? 2 : 0)]; }),
        loaded: rows.filter(function (n) { return loadedRows.has(n); }).map(function (n) { return n.getAttribute('data-row'); }),
        pending: (h._wbHistoryPending || []).map(function (p) {
          var list = p.gap && payload(p.gap).children, next = list && (p.direction === 'up' ? list[list.length - 1] : list[0]);
          var before = p.fallback && payload(p.fallback).children, edge = before && before[before.length - 1];
          return { row: p.row && p.row.getAttribute('data-row'), next: next && next.getAttribute('data-row'), before: edge && edge.getAttribute('data-row'), direction: p.direction, height: p.height, loaded: !!p.loaded };
        }),
        folds: Array.from(h.querySelectorAll('details[data-key], div.entry-panel[data-key]')).map(function (d) { return [d.getAttribute('data-key'), isPanelOpen(d)]; }) }, h);
    });
  }
  // Restore membership before a host's DOM morph, without binding, mounting
  // frames or reading layout. A former anchor may now live in an inert gap.
  function prepare(root, snapshot) {
    (snapshot || []).forEach(function (saved) {
      var h = histories(root).find(function (n) { return n.getAttribute('data-history') === saved.key; });
      if (h) restoreRows(h, saved);
    });
  }
  function restoreRows(h, saved) {
    var wanted = new Set(saved.rows || []), entries = new Set(saved.entries || []), changed = false;
    var evicted = new Map((saved.evicted || []).map(function (r) { return [r.key, r]; }));
    // A freshly rendered copy is authoritative. Serialize it directly while
    // restoring evicted membership; never resurrect it as a mounted row.
    var batch = rollBatch();
    rollingRows(h).forEach(function (row) {
      if (isSpacer(row)) {
        if (restoreTokens(h, row, function (t) { var r = rowRecords.get(t); return !!r && wanted.has(r.key); }, batch).length) changed = true;
        return;
      }
      var record = evicted.get(row.getAttribute('data-row'));
      if (record) { makeSpacer(h, row, record.height, record, batch); changed = true; }
    });
    gaps(h).forEach(function (gap) {
      Array.from(payload(gap).children).forEach(function (row) {
        var record = evicted.get(row.getAttribute('data-row'));
        if (!record && !wanted.has(row.getAttribute('data-row')) && !Array.from(row.querySelectorAll('.wb-entry')).some(function (n) { return entries.has(n.id); })) return;
        split(gap, row);
        take(gap, 'down'); changed = true;
        if (record) makeSpacer(h, row, record.height, record, batch);
        refresh(gap);
      });
    });
    // Lazy renders intentionally omit old rows. Their already cached evicted
    // membership needs no fetch: put range spacers back in captured order.
    // One linear pass: each missing row goes before the first present row
    // (or range) whose captured position follows its own.
    var live = h.querySelector('.history-gap[data-lazy]') && h.querySelector('.history-live');
    if (live) {
      var at = new Map(), present = new Set(), kids = [], missing = [];
      (saved.order || []).forEach(function (k, i) { at.set(k, i); });
      rollingRows(h).forEach(function (n) {
        var first = -1, keys = isSpacer(n) ? spState(n).t.map(function (t) { var r = rowRecords.get(t); return r && r.key; }) : [n.getAttribute('data-row')];
        keys.forEach(function (k) { if (k == null) return; present.add(k); if (first < 0 && at.has(k)) first = at.get(k); });
        kids.push({ node: n, at: first });
      });
      evicted.forEach(function (savedRow, key) {
        var record = rowRecords.get(savedRow.cache);
        if (present.has(key) || !record || !rowHTML.has(record.cache)) return;
        record.owner = h._wbRollingOwner;
        missing.push({ token: record.cache, at: at.has(key) ? at.get(key) : -1 });
      });
      missing.sort(function (a, b) { return a.at - b.at; });
      for (var m = 0, j = 0; m < missing.length;) {
        while (j < kids.length && kids[j].at <= missing[m].at) j++;
        var ref = j < kids.length ? kids[j].node : null, group = [];
        while (m < missing.length && (j >= kids.length || missing[m].at < kids[j].at)) group.push(missing[m++].token);
        spPlace(live, ref, ref ? ref.previousElementSibling : live.lastElementChild, ref, group, batch); changed = true;
      }
    }
    flushBatch(batch);
    return changed;
  }
  function restore(root, snapshot) {
    // Materialize exact previously admitted rows without granting another
    // 1000px window on each update. Evicted membership remains scalar.
    init(root);
    // A swap restores a board-wide capture into each changed subtree. Index
    // that subtree once; missing keys must not rescan it for every topic.
    var byKey = new Map(), templates = new Map();
    function index(list) {
      list.forEach(function (h) {
        var key = h.getAttribute('data-history');
        if (!byKey.has(key)) byKey.set(key, h);
      });
    }
    index(histories(root));
    deferredTemplates(root || document, false).forEach(function (tpl) {
      var key = tpl.getAttribute('data-history-topic');
      if (!templates.has(key)) templates.set(key, []);
      templates.get(key).push(tpl);
    });
    var resolved = [], items = [];
    (snapshot || []).forEach(function (saved) {
      var h = byKey.get(saved.key);
      if (!h) {
        var slots = templates.get(saved.key) || [], deferred = slots[0];
        if (deferred && lazy(deferred)) { rehydrate(root, saved); return; }
        if (deferred) {
          var fragment = deferred.content.cloneNode(true), topic = fragment.querySelector('.topic');
          deferred.parentElement.insertBefore(fragment, deferred); deferred.remove(); init(topic); admitted(topic);
          slots.shift();
          var added = histories(topic);
          index(added);
          h = added[0];
        }
      }
      if (!h) return;
      if (panelState) panelState.snapshot(h, saved);
      resolved.push({ h: h, saved: saved });
    });
    // Resolve and own every scroller before capturing any reading anchor.
    var snap = kit.snapshot ? kit.snapshot() : null, scrollers = new Set();
    resolved.forEach(function (item) {
      item.scroller = snap && snap.scroller ? snap.scroller(item.h) : kit.keep(item.h, { capture: false }).scroller;
      if (item.scroller) scrollers.add(item.scroller);
    });
    if (kit.own && scrollers.size) kit.own(Array.from(scrollers));
    resolved.forEach(function (item) {
      item.kept = kit.keep(item.h, item.scroller ? { scroller: item.scroller } : undefined);
    });
    resolved.forEach(function (item) {
      var h = item.h, saved = item.saved, changed = restoreRows(h, saved);
      // Rows a new lazy render left out come back with the topic's complete
      // history when the reader had loaded them, or saw the topic: a new
      // batch must not fold away the rows just read.
      var present = new Set(rowKeys(h));
      if (h.querySelector('.history-gap[data-lazy]') && (saved.shown ? saved.rows || [] : saved.loaded || []).concat((saved.evicted || []).map(function (r) { return r.key; })).some(function (k) { return !present.has(k); })) rehydrate(root, saved);
      var folds = new Map(saved.folds || []);
      h.querySelectorAll('details[data-key], div.entry-panel[data-key]').forEach(function (d) {
        var key = d.getAttribute('data-key');
        if (folds.has(key) && isPanelOpen(d) !== folds.get(key)) setPanelOpen(d, folds.get(key));
      });
      // Latest pN identity wins over obsolete latest-version entry keys.
      if (panelState) h.querySelectorAll('.entry-panel[data-key]').forEach(panelState.restore);
      var systems = new Map(saved.systems || []);
      h.querySelectorAll('.system-run').forEach(function (fold) {
        var entry = Array.from(fold.querySelectorAll('.wb-entry')).find(function (n) { return systems.has(n.id); });
        if (!entry) return;
        var v = systems.get(entry.id);
        fold.open = !!(v & 1);
        if (window.wbFold && fold.matches('.wb-lfold')) window.wbFold.sys(fold, !!(v & 2));
      });
      if (changed) admitted(h);
      // Owner-loaded rows stay foldable across a swap; rows the initial
      // window admitted again (the new card's own fill) included.
      var loaded = new Set(saved.loaded || []);
      if (loaded.size) h.querySelectorAll('.history-live > .timeline-row').forEach(function (n) {
        if (!n.hasAttribute('data-wb-held') && loaded.has(n.getAttribute('data-row'))) loadedRows.add(n);
      });
      (saved.pending || []).forEach(function (p) {
        if (!valid(p.row)) return;
        var row = h.querySelector('[data-row="' + p.row + '"]');
        if (!row) return;
        var gap = gaps(h).find(function (g) { return Array.from(payload(g).children).some(function (n) { return n.getAttribute('data-row') === p.next; }); });
        var fallback = gaps(h).find(function (g) { return Array.from(payload(g).children).some(function (n) { return n.getAttribute('data-row') === p.before; }); });
        var op = { row: row, gap: gap, fallback: fallback, direction: p.direction, height: p.height, loaded: !!p.loaded };
        if (op.loaded && !row.hasAttribute('data-wb-held')) loadedRows.add(row);
        h._wbHistoryPending.push(op); items.push({ h: h, op: op });
      });
    });
    if (initialOps) Array.prototype.push.apply(initialOps, items);
    else progressBatch(items);
    resolved.forEach(function (item) { item.kept.apply(); });
  }
  // The initial view always holds at least the bottom WINDOW_PX of history,
  // cut like the expand button: whole rows from the bottom up, including the
  // row that crosses the line. Server folds mark where a gap may start; only
  // this client-side measure decides how much below it stays visible. Offscreen
  // topics defer via fillLater instead of speculatively inserting rows.
  function fill(h) { fillBatch([h]); }
  // fillLater watches a topic via the shared 800px visibility band: on reveal
  // it mounts a reserved-height spinner placeholder strictly inside
  // section.topic (.wb-history), hydrates lazy gaps over sliced tasks, and
  // fills the bottom WINDOW_PX before clearing the placeholder.
  function fillLater(h) {
    if (h._wbFillWatch) return;
    var topic = h.closest('section.topic') || h;
    var epoch = historyEpoch;
    h._wbFillWatch = trackWatch(kit.watch(topic, { margin: '800px', onChange: function (r) {
      if (!r.visible || !h._wbFillWatch || epoch !== historyEpoch) return;
      if (topicBlocked(topic)) return;
      dropWatch(h._wbFillWatch);
      h._wbFillWatch = null;
      h._wbRevealed = true;
      if (h.isConnected === false) return;
      if (lazyIn(topic) && !bounded()) {
        h._wbFillPending = true;
        hydrateTopic(topic).then(function () {
          if (epoch !== historyEpoch || h.isConnected === false) return;
          // A parse slice has written the payload. Fill and placeholder keep
          // reads belong to the shared frame round, never this continuation.
          if (!h.querySelector('.history-gap[data-lazy]')) {
            h._wbHistoryFilling = true;
            resume(h);
          } else resume(h, function () {
            h._wbFillPending = false;
            clearPlaceholder(h, false);
          });
        }, function () {
          if (epoch !== historyEpoch) return;
          resume(h, function () {
            h._wbFillPending = false;
            clearPlaceholder(h, false);
          });
        });
        return;
      }
      if (!h._wbHistoryPending.length) {
        h._wbHistoryFilling = true;
        resume(h);
      }
    } }));
  }
  // Bottom-reach hydration for deferred template[data-history-topic][data-lazy]:
  // a <template> renders no box, so watch its existing rendered host (never
  // insert a sibling placeholder div directly under #r-board, which would
  // escape BoardViewport free-canvas positioning).
  function deferredHost(tpl) {
    if (!tpl) return null;
    var closedDetails = tpl.closest && tpl.closest('details:not([open])');
    if (closedDetails) {
      var sum = Array.from(closedDetails.children || []).find(function (n) { return n.tagName === 'SUMMARY'; });
      return sum || closedDetails;
    }
    var parent = tpl.parentElement;
    if (!parent) return null;
    for (var prev = tpl.previousElementSibling; prev; prev = prev.previousElementSibling) {
      if (!prev || prev.tagName === 'TEMPLATE') continue;
      if (prev.hasAttribute && prev.hasAttribute('data-wb-history-placeholder')) continue;
      return prev;
    }
    return parent.nodeType === 1 ? parent : null;
  }
  function hydrateDeferredTpls(tpls, fallbackScope) {
    var liveTpls = (tpls || []).filter(function (t) { return t && t.isConnected !== false && lazy(t); });
    if (!liveTpls.length) return Promise.resolve(0);
    var names = Array.from(new Set(liveTpls.map(function (t) { return t.getAttribute('data-history-topic') || ''; }).filter(Boolean)));
    if (!names.length) return Promise.resolve(0);
    var epoch = historyEpoch;
    var container = (fallbackScope && fallbackScope.isConnected !== false) ? fallbackScope : (liveTpls[0].parentElement || document);
    return autoNames(names).promise.then(function (topics) {
      if (epoch !== historyEpoch || container.isConnected === false) return 0;
      return enqueueHydrate(container, topics);
    });
  }
  function watchDeferred(root) {
    var scope = root || document;
    if (!scope) return;
    var list = deferredTemplates(scope, true);
    if (scope.tagName !== 'TEMPLATE' && scope !== document && scope.parentElement && scope.parentElement.nodeType === 1) {
      var sibs = deferredTemplates(scope.parentElement, true);
      if (sibs.length) list = Array.from(new Set(list.concat(sibs)));
    }
    if (!list.length) return;
    var byHost = new Map(), resolved = new Map();
    list.forEach(function (tpl) {
      // Consecutive inert templates share a host; resolve each chain once.
      var prev = tpl.previousElementSibling;
      var host = resolved.has(prev) ? resolved.get(prev) : deferredHost(tpl);
      resolved.set(tpl, host);
      if (!host) return;
      if (!byHost.has(host)) byHost.set(host, []);
      byHost.get(host).push(tpl);
    });
    var epoch = historyEpoch;
    byHost.forEach(function (tpls, host) {
      if (!host._wbDeferredTpls) host._wbDeferredTpls = new Set();
      tpls.forEach(function (tpl) { host._wbDeferredTpls.add(tpl); });
      if (host._wbDeferredWatch) return;
      host._wbDeferredWatch = trackWatch(kit.watch(host, { margin: '800px', onChange: function (r) {
        if (!r.visible || !host._wbDeferredWatch || epoch !== historyEpoch) return;
        if (topicBlocked(host)) return;
        dropWatch(host._wbDeferredWatch);
        host._wbDeferredWatch = null;
        var liveTpls = Array.from(host._wbDeferredTpls || []);
        if (host._wbDeferredTpls) host._wbDeferredTpls.clear();
        var container = (host.contains && liveTpls.every(function (t) { return host.contains(t); })) ? host : (host.parentElement || document);
        hydrateDeferredTpls(liveTpls, container);
      } }));
    });
  }
  function init(root) {
    if (window.wbAgo) window.wbAgo(root || document);
    var fresh = [];
    histories(root).forEach(function (h) {
      if (h._wbHistoryBound) {
        trackRolling(h);
        if (panelState) h.querySelectorAll('.entry-panel[data-key]').forEach(panelState.restore);
        return;
      }
      h._wbHistoryBound = true;
      h._wbHistoryPending = [];
      trackRolling(h);
      // Kept before any load can exhaust and remove the last gap, so a fold
      // always has a shell to return rows into.
      gaps(h).forEach(syncGapAttrs);
      var first = h.querySelector('.history-live > .history-gap');
      h._wbGapShell = first ? shell(first) : null;
      fresh.push(h);
    });
    // The server folds every row except the current state and latest batch;
    // fill() then cuts the visible bottom window client-side. Batch disclosure
    // writes before any result reads and share one capture per scroller.
    var snap = fresh.length && kit.snapshot ? kit.snapshot() : null;
    var visibleFresh = fresh.filter(function (h) { return typeof topicVisible === 'function' ? topicVisible(h, snap) : true; });
    var scrollerFirst = new Map(), kept = new Map();
    visibleFresh.forEach(function (h) {
      var scroller = snap && snap.scroller ? snap.scroller(h) : kit.keep(h, { capture: false }).scroller;
      if (!scrollerFirst.has(scroller)) scrollerFirst.set(scroller, h);
    });
    if (kit.own && scrollerFirst.size) kit.own(Array.from(scrollerFirst.keys()));
    scrollerFirst.forEach(function (h, scroller) { kept.set(scroller, kit.keep(h, scroller ? { scroller: scroller } : undefined)); });
    if (panelState) fresh.forEach(function (h) { h.querySelectorAll('.entry-panel[data-key]').forEach(panelState.restore); });
    visibleFresh.forEach(function (h) {
      h._wbHistoryHeight = Math.ceil(h.querySelector('.history-live').getBoundingClientRect().height);
      if (typeof recordLastHeight === 'function' && !h.querySelector('.history-gap[data-lazy]')) recordLastHeight(h, h._wbHistoryHeight);
    });
    // Binding during a swap must not fill history in the swap's own frame.
    // Offscreen histories can arm their visibility watch without geometry.
    fresh.forEach(function (h) {
      h._wbHistoryFilling = true;
      if (topicVisible(h, snap)) resume(h); else fillLater(h);
    });
    kept.forEach(function (k) { k.apply(); });
    if (typeof watchDeferred === 'function') watchDeferred(root || document);
    window.wsWritePhase(rollingSweep, { owner: 'history-residency', key: 'sweep' });
    fresh.forEach(function (h) {
      var pointerLoad = null;
      h.addEventListener('pointerdown', function (e) {
        pointerLoad = e.target.closest && e.target.closest('[data-load]');
      });
      h.addEventListener('keydown', function () { pointerLoad = null; });
      h.addEventListener('pointercancel', function () { pointerLoad = null; });
      h.addEventListener('focusin', function (e) {
        var node = e.target, live = h.querySelector('.history-live');
        var fromPointer = pointerLoad && (pointerLoad === node || pointerLoad.contains(node));
        pointerLoad = null;
        if (fromPointer) return;
        if (!live.contains(node)) return;
        var r = node.getBoundingClientRect();
        var hit = document.elementFromPoint && document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
        if (hit && hit !== node && !node.contains(hit)) navigate(node);
      });
      h.addEventListener('click', function (e) {
        var button = e.target.closest && e.target.closest('[data-load]');
        if (button) {
          if (button.hidden || button.closest('.wb-history') !== h) return;
        } else {
          var hit = e.target.closest && e.target.closest('.history-gap');
          if (!hit || hit.closest('.wb-history') !== h) return;
          button = gapButtonAt(hit, e.clientY);
          if (!button) return;
        }
        var gap = button.closest('.history-gap'), direction = button.getAttribute('data-load');
        if (lazy(gap)) {
          if (typeof rangeLoad === 'function' && rangeLoad(h, gap, direction)) return;
          gapFallback(h, gap, direction);
          return;
        }
        load(h, gap, direction, null, true);
      });
      if (typeof ResizeObserver !== 'undefined') {
        var observer = new ResizeObserver(function (entries) {
          if (h.isConnected === false) { observer.disconnect(); return; }
          var w = entries && entries.length ? entries[entries.length - 1].contentRect.width : h._wbLiveW;
          if (h._wbLiveW !== undefined && w !== h._wbLiveW) foldEpoch++;
          h._wbLiveW = w;
          queueRolling(h);
          if (!h._wbHistoryPending.length && !h._wbHistoryFilling) return;
          resume(h);
        });
        observer.observe(h.querySelector('.history-live'));
        h._wbHistoryObserver = observer;
      }
      arm(h);
    });
  }
  // Auto-fold: once the whole topic card has left the viewport after an
  // owner load, release unprotected rows into scalar spacers. onOut fires only on
  // a change from partly visible to fully out, so a card a deep link just
  // opened is not folded by the observer's first report.
  var loadedRows = new WeakSet(), FOLD_RETRY_MS = 250;
  function arm(h) {
    var topic = h.closest('.topic');
    if (!topic || !h._wbGapShell) return;
    h._wbHistoryOut = false;
    trackWatch(kit.watch(topic, {
      onChange: function (r) { if (r.visible) h._wbHistoryOut = false; },
      onOut: function () { h._wbHistoryOut = true; collapse(h); }
    }));
  }
  function collapse(h) {
    window.clearTimeout(h._wbHistoryFoldRetry); h._wbHistoryFoldRetry = 0;
    if (!h._wbHistoryOut || !h.isConnected) return;
    var live = h.querySelector('.history-live'), topic = h.closest('.topic'), a = document.activeElement;
    if (!live || !topic || topic.hasAttribute('data-max')) return;
    // Consume this exit: focusout and idle retries must wait for the next one.
    if (foldProtected(topic)) { h._wbHistoryOut = false; return; }
    var rows = Array.from(live.children).filter(function (n) { return loadedRows.has(n); });
    if (!rows.length) return;
    // Focus inside a row the fold would detach, or an answer in progress,
    // keeps the card as it is; focusout retries. The load button the owner
    // clicked keeps focus and does not count.
    if (a && (rows.some(function (n) { return n.contains(a); }) || ((a.tagName === 'INPUT' || a.tagName === 'TEXTAREA') && a.closest('.topic')))) return;
    // An unfinished owner load ends with the fold; a pending initial window
    // owns its gap, so the next exit retries.
    var pending = h._wbHistoryPending.filter(function (p) { return !p.loaded; });
    if (pending.length) return;
    // Wait for the scroller to be idle: no owner scrolling, no navigation
    // jump and no load-above pin (whose settle window must not be ended or
    // fought). Board motion settles first too. keep() then compensates the
    // fold like any other change above the reading line.
    var scroller = kit.keep(h, { capture: false }).scroller;
    var box = topic.closest('#bcol') || topic.closest('.gal-pane') || topic.closest('.wrap') || document.documentElement;
    var motion = box && box.getAnimations && box.getAnimations({ subtree: true }).some(function (m) {
      var n = m.effect && m.effect.target;
      return m.playState === 'running' && n && n.matches && n.matches('.topic, [data-card], iframe.doc-frame');
    });
    if (motion || !kit.idle(scroller)) {
      h._wbHistoryFoldRetry = window.setTimeout(function () { collapse(h); }, FOLD_RETRY_MS);
      return;
    }
    h._wbHistoryPending = pending;
    var kept = kit.keep(h);
    refold(h);
    kept.apply();
  }
  // Refolding releases loaded DOM into the same scalar rolling cache. Existing
  // spacers remain spacers; gap controls retain only their unadmitted payload.
  function refold(h) {
    queueRolling(h, { offscreenTopic: true, force: true });
  }
  // Session-scoped slice scheduler, reveal visibility helpers, inside-topic
  // reserved-height placeholders, and session reset.
  function pagePaused() {
    var html = document && document.documentElement;
    if (html && html.hasAttribute && html.hasAttribute('data-animation-paused')) return true;
    if (document && document.hidden) {
      try {
        var top = window.top;
        if (top && top !== window && typeof top.wsTopVisible === 'function') return !top.wsTopVisible();
      } catch (e) {}
      if (typeof window.wsTopVisible === 'function') return !window.wsTopVisible();
      return true;
    }
    return false;
  }
  function cancelSlice(h) {
    if (!h || h.done) return;
    h.done = true;
    sliceHandles.delete(h);
    if (h.kind === 'ric' && typeof window.cancelIdleCallback === 'function') window.cancelIdleCallback(h.id);
    else if (h.kind === 'mc' && h.ch) {
      h.ch.port1.onmessage = null;
      if (h.ch.port1.close) h.ch.port1.close();
      if (h.ch.port2.close) h.ch.port2.close();
    } else if (h.kind === 'raf' && typeof window.cancelAnimationFrame === 'function') window.cancelAnimationFrame(h.id);
    else if (h.kind === 'to' && typeof window.clearTimeout === 'function') window.clearTimeout(h.id);
  }
  var sliceFrameBusy = false;
  function scheduleSlice(fn, opt) {
    var epoch = historyEpoch, immediate = !!(opt && opt.immediate);
    var label = opt && typeof opt.label === 'string' ? opt.label.slice(0, 96).replace(/[^a-zA-Z0-9:_ .-]/g, '') : '';
    var handle = { done: false, kind: '', id: 0, ch: null };
    var run = function (deadline) {
      if (handle.done) return;
      if (epoch === historyEpoch && typeof window.requestAnimationFrame === 'function' &&
          (sliceFrameBusy || (deadline && !deadline.didTimeout && deadline.timeRemaining() < 3))) {
        handle.kind = 'raf';
        handle.id = window.requestAnimationFrame(function () { run(); });
        return;
      }
      handle.done = true;
      sliceHandles.delete(handle);
      if (epoch !== historyEpoch) return;
      if (!immediate && pagePaused()) { pausedSlices.push({ epoch: epoch, fn: fn, label: label }); return; }
      if (typeof window.requestAnimationFrame === 'function') {
        sliceFrameBusy = true;
        window.requestAnimationFrame(function () { sliceFrameBusy = false; });
      }
      var jank = window.WsJank, tok = label && jank ? jank.begin('slice', { op: label, site: 'scheduleSlice' }, true) : null;
      try { fn(); } finally { if (tok) jank.end(tok); }
    };
    if (!immediate && pagePaused()) { pausedSlices.push({ epoch: epoch, fn: fn, label: label }); return handle; }
    sliceHandles.add(handle);
    if (typeof window.requestIdleCallback === 'function') {
      handle.kind = 'ric';
      handle.id = window.requestIdleCallback(run, { timeout: 50 });
    } else if (typeof MessageChannel === 'function') {
      handle.kind = 'mc';
      var ch = new MessageChannel();
      handle.ch = ch;
      ch.port1.onmessage = function () {
        ch.port1.onmessage = null;
        if (ch.port1.close) ch.port1.close();
        if (ch.port2.close) ch.port2.close();
        run();
      };
      ch.port2.postMessage(0);
    } else if (typeof window.requestAnimationFrame === 'function') {
      handle.kind = 'raf';
      handle.id = window.requestAnimationFrame(run);
    } else if (typeof window.setTimeout === 'function') {
      handle.kind = 'to';
      handle.id = window.setTimeout(run, 0);
    } else {
      sliceHandles.delete(handle);
      Promise.resolve().then(run);
    }
    return handle;
  }
  function flushPausedSlices() {
    if (pagePaused()) return;
    if (resumeHistories.size || resumeActions.length) resume();
    var list = pausedSlices.splice(0);
    list.forEach(function (item) { if (item.epoch === historyEpoch) scheduleSlice(item.fn, { label: item.label }); });
  }
  if (document && document.addEventListener) {
    document.addEventListener('visibilitychange', flushPausedSlices);
    document.addEventListener('ws-page-visibility', flushPausedSlices);
  }
  // Range spacers (the rolling residency pass lives in stream.js).
  // One range spacer stands for adjacent evicted rows. Its token list is
  // self-describing (a board's scalar collapse re-parses it) and cached on
  // the node with its exact height and count sums. Writes within one batch
  // touch each spacer's attributes once.
  function isSpacer(n) { return !!(n && n.matches && n.matches('.wb-history-spacer')); }
  function spState(sp) {
    return sp._wbSpan || (sp._wbSpan = { t: (sp.getAttribute('data-wb-history-cache') || '').split(' ').filter(Boolean),
      h: +sp.getAttribute('data-height') || 0, n: +sp.getAttribute('data-count') || 0 });
  }
  function spAdd(sp, list, front, sum) {
    var s = spState(sp);
    if (!sum) {
      sum = { h: 0, n: 0 };
      list.forEach(function (t) { var r = rowRecords.get(t); sum.h += r ? r.height : 0; sum.n += r && +r.attrs['data-count'] || 1; });
    }
    if (front) s.t = list.concat(s.t); else for (var i = 0; i < list.length; i++) s.t.push(list[i]);
    s.h += sum.h; s.n += sum.n;
  }
  function spNew(tokens) {
    var sp = document.createElement('div');
    sp.className = 'wb-history-spacer'; sp.setAttribute('aria-hidden', 'true');
    sp._wbSpan = { t: [], h: 0, n: 0 }; spAdd(sp, tokens);
    return sp;
  }
  function spWrite(sp) {
    var s = spState(sp), first = rowRecords.get(s.t[0]), last = rowRecords.get(s.t[s.t.length - 1]);
    sp.setAttribute('data-wb-history-cache', s.t.join(' '));
    sp.setAttribute('data-height', String(s.h)); sp.style.height = s.h + 'px';
    sp.setAttribute('data-count', String(s.n));
    if (first) sp.setAttribute('data-row', first.key);
    [['data-cursor', first], ['data-from', first], ['data-to', last]].forEach(function (p) {
      var v = p[1] && p[1].attrs[p[0]];
      if (v != null) sp.setAttribute(p[0], v); else if (p[1]) sp.removeAttribute(p[0]);
    });
  }
  function rollBatch(palette) { return { sp: new Set(), topics: null, palette: palette }; }
  function flushBatch(batch) { batch.sp.forEach(function (sp) { if (sp.parentElement) spWrite(sp); }); }
  // Put tokens at ref, between siblings prev and next. A neighbouring
  // spacer absorbs them; two neighbours join, the smaller list moving.
  function spPlace(parent, ref, prev, next, tokens, batch) {
    var a = isSpacer(prev) ? prev : null, b = isSpacer(next) ? next : null, sp;
    if (a && b) {
      var into = spState(a).t.length >= spState(b).t.length ? a : b, from = into === a ? b : a;
      spAdd(into, tokens, into === b); spAdd(into, spState(from).t, into === b, spState(from));
      from.remove(); sp = into;
    } else if (a || b) { sp = a || b; spAdd(sp, tokens, !a); }
    else parent.insertBefore(sp = spNew(tokens), ref);
    batch.sp.add(sp);
    return sp;
  }
  function spacerRecords(h) {
    var out = [];
    h.querySelectorAll('.wb-history-spacer').forEach(function (sp) {
      spState(sp).t.forEach(function (t) { var r = rowRecords.get(t); if (r) out.push(r); });
    });
    return out;
  }
  // Every row key in order; a range spacer expands to its rows' keys.
  function rowKeys(h) {
    var out = [];
    rollingRows(h).forEach(function (n) {
      if (!isSpacer(n)) out.push(n.getAttribute('data-row'));
      else spState(n).t.forEach(function (t) { var r = rowRecords.get(t); if (r) out.push(r.key); });
    });
    return out;
  }
  function evictedEntries(h) {
    var out = [];
    spacerRecords(h).forEach(function (r) { out.push(r.key); r.entries.forEach(function (e) { out.push(e); }); });
    return out;
  }
  function makeSpacer(h, row, height, saved, batch) {
    var own = !batch;
    batch = batch || rollBatch();
    if (batch.palette === undefined) batch.palette = paletteOpen();
    if (batch.palette || rowProtection(row).length) return null;
    var key = row.getAttribute('data-row'), token = 'history-row:' + (++rollingSequence);
    var html = row.outerHTML;
    if (typeof html !== 'string') return null;
    rowHTML.set(token, html, { owner: 'history-topic:' + topicKeyOf(h), bytes: html.length * 2 });
    var record = { key: key, cache: token, topic: topicKeyOf(h), height: height, owner: h._wbRollingOwner,
      loaded: saved ? !!saved.loaded : loadedRows.has(row), attrs: {},
      entries: Array.from(row.querySelectorAll('[data-entry]')).map(function (n) { return n.getAttribute('data-entry'); }),
      ids: Array.from(row.querySelectorAll('[id]')).map(function (n) { return n.id; }) };
    ['data-cursor', 'data-from', 'data-to', 'data-count'].forEach(function (attr) {
      if (row.hasAttribute(attr)) record.attrs[attr] = row.getAttribute(attr);
    });
    rowRecords.set(token, record);
    var sp = spPlace(row.parentElement, row, row.previousElementSibling, row.nextElementSibling, [token], batch);
    row.remove();
    if (own) flushBatch(batch);
    return sp;
  }
  // Restore a range spacer's picked tokens (pick(token), or all) as rows in
  // place; the rest stay in pieces, the largest keeping the node. Called only
  // by writes; parsing is transient. A string is obsolete once its row is
  // live again, unless another live host owns it or a collapsed body of its
  // topic may still restore it (collapsed topics are read once per batch).
  function restoreTokens(h, sp, pick, batch, onRow) {
    var parent = sp.parentElement, s = spState(sp), own = !batch, pieces = [], run = null, rows = [], goneH = 0, goneN = 0;
    if (!parent) return rows;
    batch = batch || rollBatch();
    s.t.forEach(function (token) {
      var record = rowRecords.get(token), html = record && (!pick || pick(token)) ? rowHTML.get(token) : null, row = null;
      if (typeof html === 'string') { var parsed = document.createElement('template'); parsed.innerHTML = html; row = parsed.content.firstElementChild; }
      if (!row) { if (!run) pieces.push(run = []); run.push(token); return; }
      run = null; pieces.push(row); rows.push(row);
      goneH += record.height; goneN += +record.attrs['data-count'] || 1;
      if (record.loaded) loadedRows.add(row);
      if (onRow) onRow(row, token);
      if (record.owner === h._wbRollingOwner || !liveOwners.has(record.owner)) {
        if (!batch.topics) batch.topics = collapsedTopics();
        if (!batch.topics.has(record.topic)) { rowHTML.delete(token); rowRecords.delete(token); }
      }
    });
    if (rows.length) {
      var keep = null, at = sp, ref = sp.nextElementSibling;
      pieces.forEach(function (p) { if (Array.isArray(p) && (!keep || p.length > keep.length)) keep = p; });
      pieces.forEach(function (p) {
        if (p === keep) { at = ref; return; }
        var node = p;
        if (Array.isArray(p)) { node = spNew(p); goneH += node._wbSpan.h; goneN += node._wbSpan.n; batch.sp.add(node); }
        parent.insertBefore(node, at);
      });
      if (keep) { s.t = keep; s.h = Math.max(0, s.h - goneH); s.n -= goneN; batch.sp.add(sp); } else sp.remove();
    }
    if (own) flushBatch(batch);
    return rows;
  }
  function trackWatch(handle) {
    if (!handle) return handle;
    activeWatches.add(handle);
    return handle;
  }
  function dropWatch(handle) {
    if (!handle) return;
    activeWatches.delete(handle);
    if (kit && kit.unwatch) kit.unwatch(handle);
  }
  function sweepHistory() {
    rollingSweep();
    Array.from(activeWatches).forEach(function (handle) {
      if (!handle || !handle.node || handle.node.isConnected === false) dropWatch(handle);
    });
    if (kit && kit.sweep) kit.sweep();
  }
  function topicKeyOf(h) {
    if (!h || !h.getAttribute) return '';
    var k = h.getAttribute('data-history');
    if (k) return k;
    var topic = h.closest && h.closest('section.topic[data-topic]');
    return topic && topic.getAttribute ? (topic.getAttribute('data-topic') || '') : '';
  }
  function recordLastHeight(h, height) {
    var k = topicKeyOf(h);
    if (k && typeof height === 'number' && isFinite(height) && height > 0) lastHeights.set(k, Math.ceil(height));
  }
  function topicBlocked(topic) {
    if (!topic) return false;
    if (topic.hidden) return true;
    if (topic.hasAttribute && (topic.hasAttribute('data-wb-virtual') || topic.hasAttribute('data-state-filtered'))) return true;
    var off = topic.getAttribute && topic.getAttribute('data-wb-offwindow');
    if (off === 'hidden' || off === 'parked') return true;
    return !!(topic.closest && topic.closest('details:not([open])'));
  }
  function topicVisible(h, snap) {
    if (!h || h.isConnected === false) return false;
    var topic = h.closest && h.closest('section.topic');
    if (topic && topicBlocked(topic)) return false;
    if (h._wbRevealed) return true;
    var target = topic || h;
    var seen = kit.seen && (kit.seen(target, '800px') || kit.seen(target));
    if (seen) return !!seen.visible;
    if (snap && snap.visible) return !!snap.visible(target);
    if (kit.rendered && !kit.rendered(target)) return false;
    return true;
  }
  // Reserved-height spinner placeholder mounts strictly INSIDE section.topic's
  // .wb-history (never as a sibling in #r-board) and clears only once real
  // history rows replace it in the live DOM (never while inert in <template>).
  function mountPlaceholder(h) {
    if (!h || h.isConnected === false) return;
    var topic = h.closest && h.closest('section.topic');
    if (!topic || topic.isConnected === false || topicBlocked(topic)) return;
    var live = h.querySelector && h.querySelector('.history-live');
    if (!live) return;
    var reserved = lastHeights.get(topicKeyOf(h)) || 0;
    if (reserved > 0) {
      live.style.minHeight = reserved + 'px';
      live.setAttribute('data-wb-reserved-h', String(reserved));
    }
    h.setAttribute('data-loading', '1');
    if (!h.querySelector('[data-wb-history-placeholder]')) {
      var ph = document.createElement('div');
      ph.setAttribute('class', 'wb-history-placeholder');
      ph.setAttribute('data-wb-history-placeholder', '1');
      ph.setAttribute('aria-hidden', 'true');
      var sp = document.createElement('span');
      sp.setAttribute('class', 'wb-history-spin');
      sp.setAttribute('aria-hidden', 'true');
      ph.appendChild(sp);
      h.appendChild(ph);
    }
  }
  function clearPlaceholder(h, inKeep, keepReserved) {
    if (!h) return;
    var live = h.querySelector && h.querySelector('.history-live');
    var ph = h.querySelector && h.querySelector('[data-wb-history-placeholder]');
    var hadReserved = !!(live && (live.hasAttribute('data-wb-reserved-h') || (live.style && live.style.minHeight)));
    if (!ph && !hadReserved && !(h.hasAttribute && h.hasAttribute('data-loading'))) return;
    var topic = h.closest && h.closest('section.topic');
    var seen = kit.seen && kit.seen(topic || h, '0px');
    var visible = seen ? seen.visible : topicVisible(h);
    var kept = !inKeep && hadReserved && h.isConnected !== false && visible ? kit.keep(h) : null;
    if (ph) {
      if (ph.remove) ph.remove();
      else if (ph.parentNode) ph.parentNode.removeChild(ph);
    }
    if (live && hadReserved && !keepReserved) {
      if (live.style) live.style.minHeight = '';
      if (live.removeAttribute) live.removeAttribute('data-wb-reserved-h');
    }
    if (h.removeAttribute) h.removeAttribute('data-loading');
    if (kept) kept.apply();
  }
  function resetHistory() {
    resetRolling();
    releasePending(document);
    historyEpoch++;
    heldRows.clear();
    Array.from(sliceHandles).forEach(cancelSlice);
    sliceHandles.clear();
    pausedSlices.length = 0;
    cancelSlice(hydrateSliceHandle);
    hydrateSliceHandle = null;
    hydrateScheduled = '';
    var pendingHydrates = hydrateQueue.splice(0);
    pendingHydrates.forEach(function (job) { if (job.onDone) job.onDone(0, true); });
    Array.from(activeWatches).forEach(dropWatch);
    activeWatches.clear();
    if (resumeRafId && typeof window.cancelAnimationFrame === 'function') window.cancelAnimationFrame(resumeRafId);
    resumeRafId = 0;
    resumeHistories.clear();
    resumeActions.splice(0).forEach(function (item) { item.resolve(null); });
    resumeFrame = false;
    lastHeights.clear();
    unfilled.clear();
    targets.clear();
    fetching.clear();
    namesInFlight.clear();
    nameBatch = null;
    rangeReset();
    imageStamp = null;
    imageRefreshing = null;
    imageRefreshed = null;
    if (imageRetry) { window.clearTimeout(imageRetry); imageRetry = 0; }
  }
