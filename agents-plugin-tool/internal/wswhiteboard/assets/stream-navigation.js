// History target navigation, snapshot restore, initialization, and folding.
  // An unopened stub is a location, never a landing. Keep the synchronous
  // path for real elements, including already expanded members.
  function targetIn(root, id) {
    return find(root, id) || (/^(e|item-)/.test(id) ? stubTarget(root, id) : null);
  }
  // opts.quiet (a re:#pN chip) materializes and flashes the target card
  // without unfolding it; every other landing opens the target panel.
  function materialize(root, id, beforeGeometry, opts) {
    var node = targetIn(root, id);
    if (node) { if (beforeGeometry) beforeGeometry(node); return node; }
    var cached = null, tok = null;
    root.querySelectorAll('.wb-history-spacer').forEach(function (n) {
      if (!cached) spState(n).t.some(function (t) { var r = rowRecords.get(t); return r && r.ids.indexOf(id) >= 0 && (cached = n, tok = t); });
    });
    if (cached) {
      var host = cached.closest('.wb-history');
      if (beforeGeometry) beforeGeometry(host);
      restoreTokens(host, cached, function (t) { return t === tok; }); admitted(host, true);
      node = targetIn(host, id);
      if (node) return node;
    }
    var deferred = deferredTemplates(root, false).find(function (t) {
      return !!targetIn(t.content, id) || gaps(t.content).some(function (g) { return !!targetIn(payload(g), id); });
    });
    if (deferred) {
      var fragment = deferred.content.cloneNode(true), topic = fragment.querySelector('.topic');
      deferred.parentElement.insertBefore(fragment, deferred);
      if (beforeGeometry) beforeGeometry(topic);
      deferred.remove(); init(topic); admitted(topic);
      return materialize(root, id, beforeGeometry, opts);
    }
    var gap = gaps(root).find(function (g) { return !!targetIn(payload(g), id); });
    if (!gap) return null;
    var h = gap.closest('.wb-history');
    if (beforeGeometry) beforeGeometry(h);
    init(h);
    var target = targetIn(payload(gap), id), row = target.closest('.timeline-row');
    if (!isStub(target)) openTarget(target, opts);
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
    return targetIn(h, id);
  }
  function openTarget(node, opts) {
    var quiet = !!(opts && opts.quiet);
    for (var p = node; p; p = p.parentElement) if (p.tagName === 'DETAILS') setPanelOpen(p, true);
    // A target inside a folded panel's body needs that panel open too.
    var body = !quiet && node.closest('.entry-panel > .entry-body');
    if (body) setPanelOpen(body.parentElement, true);
    // A folded system event hides behind its fold's system toggle.
    var fold = node.closest('.wb-lfold');
    if (fold && window.wbFold && !node.closest('.wb-entry.agent')) window.wbFold.sys(fold, true);
    if (!quiet && node.matches('.wb-entry.panel')) setPanelOpen(node.querySelector('.entry-panel'), true);
  }
  // Keep the row mounted through the read. A successful transport alone
  // cannot confirm an item or an entry, especially after a topic replacement.
  function expandTarget(seek, fold, id, live) {
    var topic = fold.closest('.topic'), binding = topic && foldBinding(topic);
    seekHold(seek, fold);
    function current() {
      return live() && fold.isConnected && topic && fold.closest('.topic') === topic && foldBinding(topic) === binding;
    }
    return expandFold(fold, current, true).then(function (ok) {
      return ok && current() ? find(fold, id) : null;
    });
  }
  function loadTarget(root, id, beforeGeometry, fetched, opts) {
    if (!valid(id)) return null;
    var scope = root || document, node = materialize(scope, id, beforeGeometry, opts);
    // Dashboard callers try both names in the same turn. Avoid a whole
    // topic read for the check alias of an exact settled item in a stub.
    var item = id.replace(/^check-/, 'item-');
    if (!node && item !== id) node = materialize(scope, item, beforeGeometry, opts);
    if (node && !node.matches('details.system-run[data-stub="1"]')) return landTarget(node, opts);
    if (scope.isConnected === false) return null;
    if (!node && (fetched || !(lazyIn(scope) || deferredPending(scope).length))) return null;
    var list = targets.get(id) || [];
    if (list.some(function (t) { return t.root === scope; })) return null;
    var t = { root: scope, epoch: historyEpoch, failures: fetchFailures }, board = rangeBoard();
    function live() { return board === rangeBoard() && scope.isConnected !== false; }
    function release() {
      seekHold(t, null);
      seeks.delete(t);
      var rest = (targets.get(id) || []).filter(function (x) { return x !== t; });
      if (rest.length) targets.set(id, rest); else targets.delete(id);
    }
    function resolve(target) {
      if (!target || !live()) return null;
      if (!isStub(target)) return t.claimed ? true : landTarget(target, opts);
      seeks.add(t);
      return expandTarget(t, target, item, live).then(function (member) {
        if (!member) { t.unknown = true; return null; }
        return resume(scope, function () {
          if (!live() || !member.isConnected || find(target, item) !== member) return null;
          return t.claimed ? true : landTarget(member, opts);
        }, true);
      });
    }
    // A concurrent page can install the requested stub while the target
    // lookup is outstanding. Re-check even when hydration filled nothing.
    t.promise = (node ? resolve(node) : hydrateTarget(scope, id).then(function () {
      if (!live()) return null;
      return resume(scope, function () {
        if (!live()) return null;
        var target = materialize(scope, id, beforeGeometry, opts);
        return resolve(target || (item !== id && materialize(scope, item, beforeGeometry, opts)));
      });
    })).finally(release);
    targets.set(id, list.concat([t]));
    return null;
  }
  // Disclose, flash and scroll to a mounted target.
  function landTarget(node, opts) {
    openTarget(node, opts);
    var panel = node.matches('.wb-entry.panel') ? node.querySelector('.entry-panel') : node.matches('.entry-panel') ? node : null;
    if (panel && !(opts && opts.quiet)) { setPanelOpen(panel, true); if (panelState) panelState.opened(panel); }
    var mark = panel || node;
    mark.classList.toggle('flash', false); void mark.offsetWidth; mark.classList.toggle('flash', true);
    navigate(node, opts);
    return node;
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
    // A topic hidden by the board state filter has no layout or anchor slot
    // yet; callers reveal the topic first and navigate once it is visible.
    var filteredTopic = node.closest && node.closest('.topic');
    if (filteredTopic && filteredTopic.hasAttribute && filteredTopic.hasAttribute('data-state-filtered')) return node;
    var bottom = options && options.alignBottom === true && node.matches("section.topic[data-topic]");
    if (bottom) {
      // Overview keeps its live attribute through the return to the deck.
      // Only the mounted preview owns its scroll and bypasses activation.
      var preview = node.matches(".overview-preview-stage > section.topic[data-overview-live]");
      var inner = preview || node.hasAttribute("data-max") ? node : node.querySelector(":scope > .gal-pbody");
      if (inner) {
        if (inner !== node && window.WsCards && window.WsCards.activate) window.WsCards.activate(node);
        kit.jump(node, { alignBottom: true, scroller: inner, behavior: "instant" });
        return node;
      }
    }
    // On the dashboard a topic may stand on a docked gallery page that is
    // not shown: that page shows first. A docked topic scrolls in its
    // pane's body (.gal-pbody) under a head that does not stick.
    if (window.WsCards && window.WsCards.activate) window.WsCards.activate(node);
    var anchor = window.WsBoardAnchor, card = anchor && anchor.owner && anchor.owner(node);
    if (card) {
      var smooth = !!(options && options.behavior === "smooth") && !(window.matchMedia && matchMedia("(prefers-reduced-motion: reduce)").matches);
      // Snap the deck synchronously before inner measurement so viewport()
      // sees the owning panel on screen.
      var select = { smooth: node === card && smooth };
      if (options && options.keep) select.keep = true;
      if (bottom && node === card) select.alignBottom = true;
      anchor.select(card, select);
      if (node === card) return node;
    }
    if (bottom && !card) {
      kit.jump(node, { alignBottom: true, scroller: document.scrollingElement || document.documentElement, behavior: "instant" });
      return node;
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
  // Keep both system toggles in one keyed value so carried() can merge
  // snapshots even when a second swap interrupts the first restore.
  function foldState(fold) {
    var key = fold.getAttribute('data-key');
    if (!fold.matches('.system-run')) return [key, isPanelOpen(fold)];
    var span = foldBounds(fold);
    return [key || (span && 'system:e' + span.first), {
      first: span && span.first, last: span && span.last, stub: isStub(fold),
      open: fold.open, show: fold.classList.contains('wb-show-sys')
    }];
  }
  function restoreSystems(h, folds) {
    // A cut can split one saved range across several folds. A merge can
    // cover several saved ranges, whose insertion order may reflect swaps.
    var ranges = Array.from(folds.values()).filter(function (v) { return v && v.first; })
      .sort(function (a, b) { return a.first - b.first; });
    var changed = false;
    h.querySelectorAll('details.system-run').forEach(function (fold) {
      var state = folds.get(fold.getAttribute('data-key')), span = foldBounds(fold);
      if (span) {
        var oldest = ranges.find(function (r) { return r.first <= span.last && span.first <= r.last; });
        if (oldest && (!state || !state.first || oldest.first < state.first)) state = oldest;
      }
      if (typeof state === 'boolean') { setPanelOpen(fold, state); return; }
      if (!state) return;
      if (window.wbFold && fold.matches('.wb-lfold')) window.wbFold.sys(fold, state.show);
      if (state.open && isStub(fold) && !rangeFlights.has(fold)) {
        var size = fold.children.length;
        var restored = restoreFold(fold);
        if (fold.children.length !== size) changed = true;
        if (!restored) expandFold(fold);
      }
      setPanelOpen(fold, state.open);
    });
    return changed;
  }
  // A virtual topic can lose both its segment and every cached row. Keep
  // only admitted event IDs across that loss, scoped to the board session.
  var unfolded = new Map();
  function rememberEntries(h, ids) {
    if (!bounded()) return;
    var key = topicKeyOf(h), board = rangeBoard(), record = unfolded.get(key);
    if (!key) return;
    if (!record || record.board !== board) {
      record = { board: board, ids: new Set() };
      unfolded.set(key, record);
    }
    ids.forEach(function (id) { if (/^e[1-9][0-9]*$/.test(id)) record.ids.add(id); });
    return record.ids;
  }
  function rememberSnapshot(h, saved) {
    var ids = (saved.entries || []).concat(saved.loaded || []);
    (saved.evicted || []).forEach(function (row) { ids.push.apply(ids, row.entries || [row.key]); });
    return saved.board ? rememberEntries(h, ids) : new Set(ids);
  }
  function restoreUnfolded(h) {
    if (!bounded()) return;
    var key = topicKeyOf(h), record = unfolded.get(key), rec = rollingHosts.get(h);
    if (!record || !record.ids.size || record.board !== rangeBoard()) return;
    // An explicit segment/swap restore in this turn has richer state. Only
    // fall back to the ID set if the topic reappeared without a snapshot.
    function current() {
      return rollingHosts.get(h) === rec && !rec.restored && h.isConnected &&
        topicKeyOf(h) === key && record.board === rangeBoard();
    }
    // Park only the host's membership marker. An explicit click can force
    // its own action while hidden without flushing this automatic restore.
    if (pagePaused()) {
      rec.pendingUnfold = record;
      resumeHistories.add(h);
      return;
    }
    var job = { owner: h._wbRollingOwner, key: 'restore-unfolded' };
    window.wsReadPhase(function () {
      if (!current() || !h.querySelector('.history-gap')) return;
      if (pagePaused()) {
        window.wsWritePhase(function () { if (current()) restoreUnfolded(h); }, job);
        return;
      }
      var saved = { key: key, board: record.board };
      rec.unfold = {};
      historyWrite(h, rec.unfold, job, current, function () {
        if (restoreRows(h, saved)) admitted(h);
        if (h.querySelector('.history-gap[data-lazy]')) rangeRestore(h, saved);
      });
    }, job);
  }
  function capture(root) {
    return histories(root).map(function (h) {
      var key = topicKeyOf(h), live = h.querySelector && h.querySelector('.history-live');
      var reserved = live && live.getAttribute ? (parseFloat(live.getAttribute('data-wb-reserved-h')) || 0) : 0;
      var pendingLazy = !!(h._wbFillPending || unfilled.has(key) || (h.querySelector && h.querySelector('.history-gap[data-lazy]')));
      if (reserved > 0) recordLastHeight(h, Math.max(reserved, lastHeights.get(key) || 0));
      else if (!pendingLazy && h._wbHistoryHeight > 0) recordLastHeight(h, h._wbHistoryHeight);
      var seen = kit.seen(h.closest('.topic') || h), rows = Array.from(h.querySelectorAll('.timeline-row'));
      var saved = carried({ key: h.getAttribute('data-history'), shown: !!(seen && seen.visible),
        panels: panelState ? panelState.capture(h) : [],
        rows: rows.map(function (n) { return n.getAttribute('data-row'); }),
        order: rowKeys(h),
        evicted: spacerRecords(h).map(function (r) {
          return { key: r.key, cache: r.cache, height: r.height, loaded: r.loaded, entries: r.entries.slice() };
        }),
        // A deferred board patch can keep a focused fold's shell after
        // pruning its members. Its row still counts the admitted entries.
        entryCount: rows.reduce(function (sum, row) { return sum + (+row.getAttribute('data-count') || 0); }, 0),
        entries: rows.flatMap(rowEntryIDs),
        loaded: rows.filter(function (n) { return loadedRows.has(n); }).map(function (n) { return n.getAttribute('data-row'); }),
        pending: (h._wbHistoryPending || []).map(function (p) {
          var list = p.gap && payload(p.gap).children, next = list && (p.direction === 'up' ? list[list.length - 1] : list[0]);
          var before = p.fallback && payload(p.fallback).children, edge = before && before[before.length - 1];
          return { row: p.row && p.row.getAttribute('data-row'), next: next && next.getAttribute('data-row'), before: edge && edge.getAttribute('data-row'), direction: p.direction, height: p.height, loaded: !!p.loaded };
        }),
        folds: Array.from(h.querySelectorAll('details[data-key], details.system-run, div.entry-panel[data-key]'), foldState) }, h);
      if (bounded()) {
        saved.board = rangeBoard();
        rememberSnapshot(h, saved);
      }
      return saved;
    });
  }
  // Restore membership before a host's DOM morph, without binding, mounting
  // frames or reading layout. A former anchor may now live in an inert gap.
  function prepare(root, snapshot) {
    (snapshot || []).forEach(function (saved) {
      var h = histories(root).find(function (n) { return n.getAttribute('data-history') === saved.key; });
      if (h && (!saved.board || saved.board === rangeBoard())) restoreRows(h, saved);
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
        if (restoreTokens(h, row, function (t) { var r = rowRecords.get(t); return !!r && (wanted.has(r.key) || r.entries.some(function (id) { return entries.has(id); })); }, batch).length) changed = true;
        return;
      }
      var record = evicted.get(row.getAttribute('data-row'));
      if (record) { makeSpacer(h, row, record.height, record, batch); changed = true; }
    });
    // Durable membership can reopen inert payloads, but must never
    // materialize a live spacer just because its events are remembered.
    var members = bounded() && rememberSnapshot(h, saved);
    gaps(h).forEach(function (gap) {
      Array.from(payload(gap).children).forEach(function (row) {
        var record = evicted.get(row.getAttribute('data-row'));
        if (!record && !wanted.has(row.getAttribute('data-row')) && !rowEntryIDs(row).some(function (id) { return entries.has(id) || members && members.has(id); })) return;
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
    if (live && evicted.size) {
      var covered = members && new Set(evictedEntries(h));
      var at = new Map(), present = new Set(), kids = [], missing = [];
      (saved.order || []).forEach(function (k, i) { at.set(k, i); });
      rollingRows(h).forEach(function (n) {
        var first = -1, keys = isSpacer(n) ? spState(n).t.map(function (t) { var r = rowRecords.get(t); return r && r.key; }) : [n.getAttribute('data-row')];
        if (covered && !isSpacer(n)) rowEntryIDs(n).forEach(function (id) { covered.add(id); });
        keys.forEach(function (k) { if (k == null) return; present.add(k); if (first < 0 && at.has(k)) first = at.get(k); });
        kids.push({ node: n, at: first });
      });
      evicted.forEach(function (savedRow, key) {
        var record = rowRecords.get(savedRow.cache);
        if (present.has(key) || !record || !rowHTML.has(record.cache)) return;
        if (covered) {
          if (record.entries.some(function (id) { return covered.has(id); })) return;
          record.entries.forEach(function (id) { covered.add(id); });
        }
        missing.push({ token: record.cache, at: at.has(key) ? at.get(key) : -1 });
      });
      // Prepending a page in front of an older cached island would
      // reverse their order. Rebuild an incomplete run from its range.
      if (covered && missing.length) {
        for (var id of members) if (!covered.has(id)) { missing = []; break; }
      }
      missing.forEach(function (m) { rowRecords.get(m.token).owner = h._wbRollingOwner; });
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
  function restoreDisclosures(h, saved) {
    var folds = new Map(saved.folds || []);
    var changed = restoreSystems(h, folds);
    h.querySelectorAll('details[data-key], div.entry-panel[data-key]').forEach(function (d) {
      if (d.matches('.system-run')) return;
      var key = d.getAttribute('data-key');
      if (folds.has(key) && isPanelOpen(d) !== folds.get(key)) setPanelOpen(d, folds.get(key));
    });
    var disc = window.wbHistory && window.wbHistory.disclosure;
    if (disc) h.querySelectorAll('details[data-key], div.entry-panel[data-key]').forEach(function (d) {
      var dk = disc.keyOf(d);
      var dv = dk ? disc.get(dk) : undefined;
      if (typeof dv !== 'boolean') return;
      if (dv && d.matches('.system-run') && isStub(d) && !rangeFlights.has(d)) {
        var size = d.children.length;
        var restored = restoreFold(d);
        if (d.children.length !== size) changed = true;
        if (!restored) expandFold(d);
      }
      if (isPanelOpen(d) !== dv) setPanelOpen(d, dv);
    });
    // Latest pN identity wins over obsolete latest-version entry keys.
    if (panelState) h.querySelectorAll('.entry-panel[data-key]').forEach(panelState.restore);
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
      if (saved.board && saved.board !== rangeBoard()) return;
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
      rollingHosts.get(h).restored = true;
      if (panelState) panelState.snapshot(h, saved);
      resolved.push({ h: h, saved: saved });
    });
    // Resolve and own every scroller before capturing any reading anchor.
    var snap = kit.snapshot ? kit.snapshot() : null, scrollers = new Set();
    resolved.forEach(function (item) {
      // The board owns the insertion of its serialized segments. They
      // already contain the captured rows and need no nested anchor read.
      if (item.h._wbCachedHeightPending) return;
      item.scroller = snap && snap.scroller ? snap.scroller(item.h) : kit.keep(item.h, { capture: false }).scroller;
      if (item.scroller) scrollers.add(item.scroller);
    });
    if (kit.own && scrollers.size) kit.own(Array.from(scrollers));
    resolved.forEach(function (item) {
      if (item.h._wbCachedHeightPending) return;
      item.kept = kit.keep(item.h, item.scroller ? { scroller: item.scroller } : undefined);
    });
    resolved.forEach(function (item) {
      var h = item.h, saved = item.saved, changed = restoreRows(h, saved);
      if (h.querySelector('.history-gap[data-lazy]')) {
        if (bounded()) rangeRestore(h, saved);
        else {
          var present = new Set(rowKeys(h));
          var keys = (saved.shown ? saved.rows : saved.loaded) || [];
          if (keys.concat((saved.evicted || []).map(function (r) { return r.key; })).some(function (k) { return !present.has(k); })) rehydrate(root, saved);
        }
      }
      if (restoreDisclosures(h, saved)) changed = true;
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
        h._wbHistoryPending.push(op);
        if (h._wbCachedHeightPending) resume(h);
        else items.push({ h: h, op: op });
      });
    });
    if (initialOps) Array.prototype.push.apply(initialOps, items);
    else progressBatch(items);
    resolved.forEach(function (item) { if (item.kept) item.kept.apply(); });
  }
  // Whole rows through the bottom WINDOW_PX, including the crossing row.
  function fill(h) { fillBatch([h]); }
  // fillLater watches a topic via the shared 800px visibility band: on reveal
  // it mounts a reserved-height spinner placeholder strictly inside
  // section.topic (.wb-history), hydrates lazy gaps over sliced tasks, and
  // fills the bottom WINDOW_PX before clearing the placeholder.
  function fillLater(h, measureOnly) {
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
      if (measureOnly && !h._wbHistoryFilling) { queueRolling(h); return; }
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
