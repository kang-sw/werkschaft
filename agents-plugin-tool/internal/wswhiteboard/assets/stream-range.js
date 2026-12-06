  // Bounded history reads: lazy-gap pages (stream-navigation.js calls
  // rangeLoad first), automatic fill/restore pages, tail= and entry= reads.
  /* An owner's explicit load on a lazy gap reads one raw page of the topic
     through the host's window.wbHistoryRange(query) instead of hydrating the
     whole topic: ▲ asks before=<data-before> and inserts at the gap's newer
     edge, ▼ asks after=<data-after> and inserts at its older edge. The gap
     keeps its renderable data-count (minus inserted entries), never the
     server's raw remaining. Pages fold system runs per page, so a run cut at
     a page seam arrives as its own fold; folds this gap admitted merge back
     at the seam, leaving the eager gap rows. SSR rows and other gaps' rows
     never merge: the server never folds across a gap edge. A response
     applies only to the same gap node, attributes, session, board
     incarnation and image stamp it was asked for; anything else drops it,
     and the next click asks again. Range rows are not auto-folded
     (loadedRows): a lazy gap has no payload to fold them back into. */
  var rangeOwner = new WeakMap(), rangeBusy = new WeakSet(), ranging = new Map(), RANGE_PAGE = 50;
  function rangeCursor(gap, name) {
    var v = gap.getAttribute(name);
    return /^(?:0|[1-9][0-9]*)$/.test(v || '') ? +v : -1;
  }
  function rangeIdentity(gap) {
    var root = document.documentElement;
    return [historyEpoch, root.getAttribute('data-rid'), root.getAttribute('data-board-incarnation'), imageStamp,
      gap.getAttribute('data-after'), gap.getAttribute('data-before'), gap.getAttribute('data-count')].join('\n');
  }
  // A host that answers bounded reads (window.wbHistoryRange) also answers
  // tail= and entry=; without it every flow keeps its whole-topic shape.
  function bounded() { return typeof window.wbHistoryRange === 'function'; }
  // One bounded read per (session epoch, query) in flight; failures and a
  // 404 from a source without the mode resolve null.
  function rangeRead(query) {
    var key = historyEpoch + '\n' + query;
    if (!ranging.has(key)) {
      var call;
      try { call = Promise.resolve(window.wbHistoryRange(query)); } catch (e) { call = Promise.reject(e); }
      ranging.set(key, call.then(function (res) { ranging.delete(key); return res || null; }, function () { ranging.delete(key); return null; }));
    }
    return ranging.get(key);
  }
  function rangeLoad(h, gap, direction) { return rangePage(h, gap, direction === 'up', RANGE_PAGE); }
  // rangePage asks one page next to gap; settle runs in the same geometry
  // frame after the answer applied (or was dropped), never after a reset.
  function rangePage(h, gap, up, limit, settle) {
    var topic = h.closest('.topic'), name = topic && topic.getAttribute('data-topic');
    var after = rangeCursor(gap, 'data-after'), before = rangeCursor(gap, 'data-before');
    if (!bounded() || !name || after < 0 || before <= after) return false;
    if (rangeBusy.has(gap)) return true;
    var state = rangeIdentity(gap), epoch = historyEpoch;
    var query = 'name=' + encodeURIComponent(name) + (up ? '&before=' + before : '&after=' + after) + '&limit=' + limit;
    rangeBusy.add(gap);
    gap.setAttribute('data-loading', '1');
    function done() { rangeBusy.delete(gap); gap.removeAttribute('data-loading'); }
    rangeRead(query).then(function (res) {
      if (epoch !== historyEpoch) return null;
      return resume(h, function () {
        if (res) rangeApply(h, gap, up, name, state, res);
        done();
        if (settle) settle();
      });
    }).then(done, done);
    return true;
  }
  /* Bounded automatic hydration. Nothing a page load or session switch
     starts without a click asks a topic's whole history:
     - the bottom-window fill measures the served rows first and, when it
       reaches a lazy gap uncovered, asks one before= page of RANGE_PAGE rows,
       once per history binding (rangeFill); a gap still lazy afterwards
       stays the ▲ affordance;
     - a restore asks one before= page sized to the entries the reader had
       but the new render left behind its newest lazy gap, clamped to
       [RANGE_PAGE, 200] (rangeRestore); rows past the cap stay behind it;
     - deferred closed topics ask tail= sections (tailNames), never kept in
       the host history cache, which holds whole-topic answers only;
     - an earlier panel version asks its own body by entry= (entryLoad).
     A failed or 404 answer leaves the lazy node as it was: no flow falls
     back to a whole-topic read. Restored range rows, like ▲ rows, are not
     auto-folded. */
  function rangeAuto(h, gap, limit, after) {
    if (rangeBusy.has(gap) || !rangePage(h, gap, true, limit, function () {
      if (after) after();
      h._wbFillPending = false;
      clearPlaceholder(h, false);
      h._wbHistoryFilling = true;
      resume(h);
    })) return false;
    h._wbRangeAuto = true;
    h._wbFillPending = true;
    mountPlaceholder(h);
    return true;
  }
  function rangeFill(h, gap) {
    if (rangeBusy.has(gap) || !h._wbRangeAuto && rangeAuto(h, gap, RANGE_PAGE)) return;
    h._wbHistoryFilling = false;
    if (!h._wbHistoryPending.length) { h._wbFillPending = false; clearPlaceholder(h, false); }
  }
  function rangeRestore(root, saved) {
    var h = bounded() && histories(root || document).find(function (n) { return n.getAttribute('data-history') === saved.key; });
    if (!h) return false;
    var list = h.querySelectorAll('.history-live > .history-gap[data-lazy]'), gap = list[list.length - 1];
    // A page's limit counts entries, so the reader's missing rows are counted
    // in entries (a folded run is one row of many).
    var sel = saved.shown ? '.wb-entry' : '.timeline-row', at = saved.shown ? 'id' : 'data-row';
    var present = new Set(Array.from(h.querySelectorAll(sel)).map(function (n) { return n.getAttribute(at); }));
    var missing = ((saved.shown ? saved.entries : saved.loaded) || []).filter(function (k) { return k && !present.has(k); }).length;
    if (!gap || !missing) return true;
    unfilled.set(saved.key, saved);
    var clear = function () { if (unfilled.get(saved.key) === saved) unfilled.delete(saved.key); };
    // The answer's rows take the reader's folds and panel state; the reader's
    // rows past the cap stay behind the gap (no second page).
    if (!rangeAuto(h, gap, Math.min(200, Math.max(RANGE_PAGE, missing)), function () {
      clear();
      restore(h.closest('section.topic') || root, [Object.assign({}, saved, { rows: [], loaded: [], pending: [] })]);
    })) clear();
    return true;
  }
  // tailNames mirrors fetchNames for tail= sections: names asked within one
  // task share a request of at most 256 names, a name in flight joins it.
  var tailBatch = null, tailInFlight = new Map();
  function tailNames(names) {
    var list = Array.from(new Set((names || []).filter(Boolean))), missing = new Set(list), waits = new Set();
    list.forEach(function (name) {
      var flight = tailInFlight.get(name);
      if (!flight) {
        if (!tailBatch) tailBatch = tailStart();
        tailBatch.names.push(name);
        flight = tailBatch.promise;
        tailInFlight.set(name, flight);
      }
      waits.add(flight);
    });
    var promise = Promise.all(Array.from(waits)).then(function (all) {
      var seen = new Set();
      return [].concat.apply([], all).filter(function (t) { return t && missing.has(t.name) && !seen.has(t.name) && seen.add(t.name); });
    });
    return { promise: promise, missing: missing };
  }
  function tailStart() {
    var batch = { names: [] };
    batch.promise = Promise.resolve().then(function () {
      if (tailBatch === batch) tailBatch = null;
      var queries = [];
      for (var i = 0; i < batch.names.length; i += 256) queries.push(batch.names.slice(i, i + 256).map(function (n) { return 'name=' + encodeURIComponent(n); }).join('&') + '&tail=' + RANGE_PAGE);
      return Promise.all(queries.map(function (q) { return fetchTopics(q, true); }));
    }).then(function (all) {
      batch.names.forEach(function (n) { if (tailInFlight.get(n) === batch.promise) tailInFlight.delete(n); });
      return [].concat.apply([], all);
    });
    return batch;
  }
  function autoNames(names) { return bounded() ? tailNames(names) : fetchNames(names); }
  // A deferred template a tail= answer filled is no longer data-lazy, but
  // its section still holds lazy gaps and bodies a complete answer fills.
  function deferredPending(root, name) {
    return deferredTemplates(root, false, name).filter(function (t) { return lazy(t) || lazyIn(t.content); });
  }
  // entryLoad fills one lazy earlier-panel body from its entry= answer, with
  // the activation a hydrated topic gets (admitted). It drops the answer when
  // the node left, stopped being lazy, or the board incarnation moved.
  function entryLoad(body) {
    var art = body.closest('article[data-entry]'), id = art && art.getAttribute('data-entry');
    var topic = body.closest('section.topic'), name = topic && topic.getAttribute('data-topic');
    if (!bounded() || !id || !name) return false;
    if (rangeBusy.has(body)) return true;
    var root = document.documentElement, inc = root.getAttribute('data-board-incarnation'), epoch = historyEpoch;
    rangeBusy.add(body);
    body.setAttribute('data-loading', '1');
    function done() { rangeBusy.delete(body); body.removeAttribute('data-loading'); }
    rangeRead('name=' + encodeURIComponent(name) + '&entry=' + encodeURIComponent(id)).then(function (res) {
      if (epoch !== historyEpoch || !res) return null;
      var h = body.closest('.wb-history') || topic;
      return resume(h, function () {
        var live = root.getAttribute('data-board-incarnation');
        if (!body.isConnected || !lazy(body) || live !== inc || live !== null && res.incarnation !== live ||
          res.topic !== name || res.entry !== id || typeof res.body_html !== 'string') return;
        body.innerHTML = res.body_html;
        body.removeAttribute('data-lazy');
        admitted(h);
      });
    }).then(done, done);
    return true;
  }
  function rangeReset() { tailBatch = null; tailInFlight.clear(); ranging.clear(); }
  // unfilled holds, by history key, the snapshot a rehydrate is still
  // fetching for: a capture taken meanwhile (another update) merges it, so
  // rows the reader had loaded survive a second swap before the fill.
  var unfilled = new Map();
  function rehydrate(root, saved) {
    if (rangeRestore(root, saved)) return;
    var scope = root || document, epoch = historyEpoch;
    unfilled.set(saved.key, saved);
    var clearUnfilled = function () { if (unfilled.get(saved.key) === saved) unfilled.delete(saved.key); };
    var liveH = histories(scope).find(function (n) { return n.getAttribute('data-history') === saved.key; });
    var target = (liveH && liveH.closest && liveH.closest('section.topic')) || (!liveH && deferredTemplates(scope, true, saved.key)[0]) || scope;
    if (liveH) { liveH._wbFillPending = true; mountPlaceholder(liveH); }
    function afterHydrate(fn) {
      if (epoch !== historyEpoch) { clearUnfilled(); return; }
      return resume(liveH || scope, fn);
    }
    autoNames([saved.key]).promise.then(function (topics) {
      if (epoch !== historyEpoch || scope.isConnected === false || (liveH && liveH.isConnected === false) || (target && target.isConnected === false)) { clearUnfilled(); return; }
      enqueueHydrate(target, topics).then(function (filled) {
        return afterHydrate(function () {
          if (epoch !== historyEpoch || scope.isConnected === false || (liveH && liveH.isConnected === false) || (target && target.isConnected === false)) { clearUnfilled(); return; }
          var kept = liveH && liveH.isConnected !== false ? kit.keep(liveH) : null;
          // The first restore already ran this snapshot's pending loads.
          if (filled) restore(scope, [Object.assign({}, saved, { pending: [] })]);
          clearUnfilled();
          // Fetch failures resolve as an empty response; release this attempt's
          // overlay so the still-lazy topic can be retried on reveal.
          if (!filled && liveH && liveH.querySelector('.history-gap[data-lazy]')) {
            liveH._wbFillPending = false;
            clearPlaceholder(liveH, !!kept);
          }
          if (liveH && !liveH._wbHistoryPending.length && !liveH._wbHistoryFilling) { liveH._wbFillPending = false; clearPlaceholder(liveH, !!kept); }
          if (kept) kept.apply();
        });
      }, function () {
        return afterHydrate(function () {
          clearUnfilled();
          if (liveH) { liveH._wbFillPending = false; clearPlaceholder(liveH, false); }
        });
      });
    }, function () {
      return afterHydrate(function () {
        clearUnfilled();
        if (liveH) { liveH._wbFillPending = false; clearPlaceholder(liveH, false); }
      });
    });
  }
  function rangeSystem(row) {
    var kids = row && row.matches && row.matches('.timeline-row') ? Array.from(row.children) : [], i = 0;
    while (i < kids.length && kids[i].matches('.owner-input')) i++;
    return i === kids.length - 1 && kids[i].matches('details.system-run') ? kids[i] : null;
  }
  // Merge two adjacent system rows a (older) and b (newer) this gap admitted,
  // as the server's appendTimelineRow does: b must carry no owner input. The
  // node already on the page survives (its fold keeps its open state).
  function rangeMerge(gap, a, b, keepNewer) {
    if (!a || !b || rangeOwner.get(a) !== gap || rangeOwner.get(b) !== gap) return;
    var fa = rangeSystem(a), fb = rangeSystem(b);
    if (!fa || !fb || b.firstElementChild !== fb) return;
    var keep = keepNewer ? b : a, fold = keepNewer ? fb : fa, open = fa.open || fb.open;
    var count = (+a.getAttribute('data-count') || 1) + (+b.getAttribute('data-count') || 1);
    var from = a.getAttribute('data-from') || '', to = b.getAttribute('data-to') || '';
    var moved = Array.from((keepNewer ? fa : fb).children).filter(function (n) { return n.tagName !== 'SUMMARY'; });
    if (keepNewer) {
      var first = fb.querySelector(':scope > summary').nextSibling;
      moved.forEach(function (n) { fb.insertBefore(n, first); });
      Array.from(a.children).filter(function (n) { return n.matches('.owner-input'); }).forEach(function (n) { b.insertBefore(n, fb); });
      ['data-row', 'data-from'].forEach(function (k) { b.setAttribute(k, a.getAttribute(k) || ''); });
      ['data-key', 'data-history-anchor'].forEach(function (k) { fb.setAttribute(k, fa.getAttribute(k) || ''); });
    } else {
      moved.forEach(function (n) { fa.appendChild(n); });
      a.setAttribute('data-to', to);
    }
    keep.setAttribute('data-count', count);
    if (fold.open !== open) fold.open = open;
    var label = fold.querySelector(':scope > summary .lbl'), range = from === to ? from : from + '–' + to;
    var n = fold.querySelectorAll(':scope > .wb-entry').length;
    if (label) label.textContent = window.wsT ? window.wsT('js.wb.stream.system', n, range) : n + ' · ' + range;
    (keepNewer ? a : b).remove();
  }
  // rangeRows keeps the rows strictly between a gap's cursors that history h
  // holds no part of (a row or any of its entries).
  function rangeRows(h, list, after, before) {
    var present = new Set();
    h.querySelectorAll('.timeline-row[data-row], .wb-entry[data-entry]').forEach(function (n) {
      present.add(n.getAttribute(n.matches('.timeline-row') ? 'data-row' : 'data-entry'));
    });
    return list.filter(function (row) {
      var key = row.getAttribute('data-row') || '', m = /^e([1-9][0-9]*)$/.exec(key);
      if (!row.matches('.timeline-row') || !(m ? +m[1] > after && +m[1] < before : after === 0 && key)) return false;
      return !present.has(key) && !Array.from(row.querySelectorAll('.wb-entry[data-entry]')).some(function (e) { return present.has(e.getAttribute('data-entry')); });
    });
  }
  // A page narrows its gap, so the gap no longer matches the complete
  // render's (fillRoots); a complete answer still fills it, by its cursors:
  // the complete gaps' rows between them the history does not hold.
  function rangeFillGap(gap, fullGaps) {
    var after = rangeCursor(gap, 'data-after'), before = rangeCursor(gap, 'data-before'), held = payload(gap);
    if (after < 0 || before <= after || !held) return 0;
    var rows = [];
    fullGaps.forEach(function (f) { if (payload(f)) rows = rows.concat(Array.from(payload(f).children)); });
    rows = rangeRows(gap.closest('.wb-history') || gap.parentElement, rows, after, before);
    if (!rows.length) return 0;
    rows.forEach(function (row) { held.appendChild(row); });
    gap.removeAttribute('data-lazy');
    return 1;
  }
  function rangeApply(h, gap, up, name, state, res) {
    var root = document.documentElement, live = root.getAttribute('data-board-incarnation');
    if (!gap.isConnected || gap.closest('.wb-history') !== h || !lazy(gap) || rangeIdentity(gap) !== state) return;
    if (res.topic !== name || live !== null && res.incarnation !== live) return;
    var after = rangeCursor(gap, 'data-after'), before = rangeCursor(gap, 'data-before');
    var tpl = document.createElement('template');
    tpl.innerHTML = typeof res.rows_html === 'string' ? res.rows_html : '';
    var rows = rangeRows(h, Array.from(tpl.content.children), after, before);
    var added = rows.reduce(function (sum, row) { return sum + (+row.getAttribute('data-count') || 1); }, 0);
    // Hold the first row the reader saw (the gap when no row shows) in place.
    var inspect = kit.keep(h, { capture: false }), parent = gap.parentElement;
    var anchor = Array.from(parent.children).find(function (n) { return n.matches('.timeline-row') && inspect.visible(n); }) ||
      (inspect.visible(gap) ? gap : null);
    var pin = anchor ? kit.pin(anchor) : null, kept = kit.keep(h), top = anchor && anchor.getBoundingClientRect().top;
    var seam = up ? gap.nextElementSibling : gap.previousElementSibling;
    rows.forEach(function (row) {
      rangeOwner.set(row, gap);
      parent.insertBefore(row, up ? seam : gap);
    });
    if (rows.length) rangeMerge(gap, up ? rows[rows.length - 1] : seam, up ? seam : rows[0], up);
    var first = res.first_seq, last = res.last_seq, count = (+gap.getAttribute('data-count') || 0) - added;
    if (typeof first !== 'number' || typeof last !== 'number' || !(res.remaining > 0) || (up ? first <= after : last >= before) || count <= 0) {
      var older = gap.previousElementSibling, newer = gap.nextElementSibling;
      gap.remove();
      rangeMerge(gap, older, newer, false);
    } else {
      gap.setAttribute(up ? 'data-before' : 'data-after', up ? first : last);
      gap.setAttribute('data-count', count);
      if (rows.length) gap.setAttribute(up ? 'data-to' : 'data-from', '');
      var from = gap.getAttribute('data-from') || '', to = gap.getAttribute('data-to') || '';
      gap.querySelector('.gap-label').textContent = window.wsT ? window.wsT('js.wb.timeline.gap', count) : '⋯ ' + count;
      gap.querySelector('.gap-range').textContent = !from || !to ? '' : from === to ? from : from + '–' + to;
      syncGapAttrs(gap);
    }
    if (rows.length) admitted(h);
    kept.apply();
    if (pin) pin.apply();
    if (anchor) rangeHold(anchor, top);
  }
  // Whatever keep/pin left: the board's center anchor holds its reading
  // entry (none at the top) and a board-only page scrolls the document, not
  // the #bcol keep and pin address. Scroll the element that does scroll by
  // the anchor's residual move, through the board's own writer when it owns it.
  function rangeHold(anchor, top) {
    var d = anchor.isConnected ? anchor.getBoundingClientRect().top - top : 0, doc = document.scrollingElement || document.documentElement, s;
    if (!(Math.abs(d) >= 0.5)) return;
    for (s = anchor.parentElement; s && s !== doc; s = s.parentElement)
      if (s.scrollHeight > s.clientHeight && /auto|scroll|overlay/.test(getComputedStyle(s).overflowY)) break;
    s = s || doc;
    var b = window.WsBoardScroll;
    if (b && b.owns && b.owns(s) && b.set) b.set(s.scrollTop + d, 'geometry', { force: true });
    else s.scrollTop += d;
  }
