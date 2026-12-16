  // Bounded history reads: lazy-gap pages (stream-navigation.js calls
  // rangeLoad first), automatic fill/restore pages, tail= and entry= reads.
  /* Explicit clicks page bounded history, asking at most twice across
     hidden raw runs (two requests total). Busy clicks keep one last-direction
     intent. Replaced gaps hand off only within the same board/session; image-only changes
     retry once. Automatic pages keep one request and never hydrate a topic.
     Counts remain renderable counts, never the server's raw remaining.
     Page folds merge only with rows this gap admitted, preserving SSR seams.
     Range rows participate in scalar rolling eviction; lazy gaps retain
     cursors rather than payloads to fold those rows back into. */
  var rangeSequence = 0, rangeBusy = new Set(), rangeFlights = new WeakMap(), rangeRefused = new WeakSet();
  // Only a fold admitted by this gap can merge across its next page seam.
  // Scalar identity survives both topic serialization and rolling row HTML,
  // and a spent gap is no longer retained by the rows it admitted.
  function ownRangeRow(row, gap) {
    if (!rangeSystem(row)) return;
    var id = gap.getAttribute('data-wb-range');
    if (!id) gap.setAttribute('data-wb-range', id = String(++rangeSequence));
    row.setAttribute('data-wb-range', id);
  }
  function ownsRangeRow(gap, row) {
    var id = gap.getAttribute('data-wb-range');
    return !!id && !!row && row.getAttribute('data-wb-range') === id;
  }
  var ranging = new Map(), RANGE_PAGE = 50, RANGE_ASKS = 2;
  // A collapse releases removed children immediately. A swap can instead
  // reach the same teardown via the rolling host sweep.
  function releasePending(root) {
    // Collapse also removes whitespace text nodes, which contain no histories.
    if (!root || !root.querySelectorAll) return;
    histories(root).forEach(function (h) {
      var rec = rollingHosts.get(h);
      if (rec && h.isConnected === false) dropHost(rec, h);
      else releaseHistory(h);
    });
  }
  function releaseHistory(h) {
    (h._wbHistoryPending || []).forEach(function (op) {
      op.done = true;
      if (op.pin) { op.pin.end(); op.pin = null; }
      op.row = null;
    });
    h._wbHistoryPending = [];
    h._wbHistoryFilling = h._wbFillPending = false;
    h._wbFillBounds = null;
    resumeHistories.delete(h);
    if (h._wbFlights) h._wbFlights.forEach(function (flight) { flight.cancel(); });
    if (h._wbClearUnfilled) h._wbClearUnfilled();
    if (resumeActions.length) resumeActions = resumeActions.filter(function (item) {
      if (item.h !== h) return true;
      item.resolve(null);
      return false;
    });
    if (!resumeHistories.size && !resumeActions.length && resumeRafId && window.cancelAnimationFrame) {
      window.cancelAnimationFrame(resumeRafId);
      resumeRafId = 0;
      resumeFrame = false;
    }
    clearPlaceholder(h, true);
  }
  function startFlight(h, node, flight) {
    if (h) (h._wbFlights || (h._wbFlights = new Set())).add(flight);
    rangeFlights.set(node, flight);
    rangeBusy.add(node);
    node.setAttribute('data-loading', '1');
  }
  function endFlight(h, node, flight) {
    if (rangeFlights.get(node) !== flight) return false;
    if (h) h._wbFlights.delete(flight);
    rangeFlights.delete(node);
    rangeBusy.delete(node);
    node.removeAttribute('data-loading');
    if (flight.cancelRead) flight.cancelRead();
    if (flight.cancelApply) flight.cancelApply();
    return true;
  }
  // The transport can outlive the host. Its promise retains only a resolver
  // after teardown, and an old response cannot satisfy a replacement binding.
  function flightRead(flight, query, owner) {
    var key = readKey(query, owner), transport = flight.transport = rangeRead(query, owner);
    return new Promise(function (resolve) {
      flight.cancelRead = function () {
        if (ranging.get(key) === transport) ranging.delete(key);
        resolve(null);
      };
      transport.then(resolve);
    });
  }
  function gapButtonAt(gap, y) {
    var buttons = Array.from(gap.querySelectorAll('[data-load]')).filter(function (b) { return !b.hidden; });
    if (buttons.length === 1) return buttons[0];
    if (gap.getAttribute('data-gap-dir') !== 'both' || !buttons.length) return null;
    var nearest = null, distance = Infinity;
    buttons.forEach(function (button) {
      var r = button.getBoundingClientRect(), d = y < r.top ? r.top - y : y > r.bottom ? y - r.bottom : 0;
      if (d < distance) { nearest = button; distance = d; }
    });
    return nearest;
  }
  // Prefer frame geometry, but explicit input must also settle when a webview
  // withholds frames. The timer drains forced actions only, at most once.
  function forceResume(h, action) {
    resumeActions.forEach(function (item) { if (item.h === h && (!action || item.run === action)) item.force = true; });
    if (!pagePaused()) resume();
    var epoch = historyEpoch;
    function drainForced() {
      if (epoch !== historyEpoch) return;
      var actions = resumeActions.filter(function (item) { return item.force; });
      resumeActions = resumeActions.filter(function (item) { return !item.force; });
      actions.forEach(function (item) {
        try { item.resolve(item.run()); } catch (e) { item.reject(e); }
      });
    }
    if (pagePaused()) Promise.resolve().then(drainForced);
    else window.setTimeout(drainForced, 0);
  }
  // The shared explicit fallback also handles item-only 0/0 gaps and refused
  // pages. A complete answer may fill by index when a range cannot be cut.
  function gapFallback(h, gap, direction) {
    var epoch = historyEpoch;
    return hydrateTopic(h.closest('.topic'), { immediate: true }).then(function () {
      if (epoch !== historyEpoch) return;
      return resume(h, function () { if (!lazy(gap) && gap.isConnected) load(h, gap, direction, null, true); }, true);
    });
  }
  function rangeCursor(gap, name) {
    var v = gap.getAttribute(name);
    return /^(?:0|[1-9][0-9]*)$/.test(v || '') ? +v : -1;
  }
  function rangeIdentity(gap, stamp) {
    var root = document.documentElement;
    return [historyEpoch, root.getAttribute('data-rid'), root.getAttribute('data-board-incarnation'), arguments.length > 1 ? stamp : imageStamp,
      gap.getAttribute('data-after'), gap.getAttribute('data-before'), gap.getAttribute('data-count')].join('\n');
  }
  // A host that answers bounded reads (window.wbHistoryRange) also answers
  // tail= and entry=; without it every flow keeps its whole-topic shape.
  function bounded() { return typeof window.wbHistoryRange === 'function'; }
  // One bounded read per board, binding and query. Failures resolve null.
  function readKey(query, owner) { return rangeBoard() + '\n' + (owner || '') + '\n' + query; }
  function rangeRead(query, owner) {
    var key = readKey(query, owner);
    if (!ranging.has(key)) {
      var call;
      try { call = Promise.resolve(window.wbHistoryRange(query)); } catch (e) { call = Promise.reject(e); }
      function finish(res) {
        if (ranging.get(key) === result) ranging.delete(key);
        return res || null;
      }
      var result = call.then(finish, function () { return finish(null); });
      ranging.set(key, result);
    }
    return ranging.get(key);
  }
  function rangeLoad(h, gap, direction) {
    return !rangeRefused.has(gap) && rangePage(h, gap, direction === 'up', RANGE_PAGE, null, true);
  }
  function rangeBoard() {
    var root = document.documentElement;
    return [historyEpoch, root.getAttribute('data-rid'), root.getAttribute('data-board-incarnation')].join('\n');
  }
  function rangeBinding(h) {
    var topic = h.closest('.topic');
    return rangeBoard() + '\n' + (topic && topic.getAttribute('data-th') || '');
  }
  // Keep only the click and its cursors while the original transport drains.
  function deferHandoff(transport, board, key, after, before, up, limit) {
    transport.then(function () {
      if (board === rangeBoard()) rangeHandoff(key, after, before, up, limit);
    });
  }
  // Never reuse a detached answer. Find the same history and re-query an
  // equivalent or containing live gap, preferring exact request cursors.
  function rangeHandoff(key, after, before, up, limit) {
    var h = histories(document).find(function (n) { return n.getAttribute('data-history') === key; });
    if (!h) return;
    var list = Array.from(h.querySelectorAll('.history-gap[data-lazy]'));
    var exact = list.find(function (g) { return rangeCursor(g, 'data-after') === after && rangeCursor(g, 'data-before') === before; });
    var target = exact || list.find(function (g) {
      var a = rangeCursor(g, 'data-after'), b = rangeCursor(g, 'data-before');
      return a >= 0 && (b > a || a === 0 && b === 0) && a <= after && (b || Infinity) >= before;
    });
    if (target && !rangePage(h, target, up, limit, null, true)) gapFallback(h, target, up ? 'up' : 'down');
  }
  function rangePage(h, gap, up, limit, settle, explicit) {
    if (!explicit && !autoHistory()) return false;
    var topic = h.closest('.topic'), name = topic && topic.getAttribute('data-topic');
    var after = rangeCursor(gap, 'data-after'), before = rangeCursor(gap, 'data-before');
    if (!bounded() || !name || after < 0 || before <= after) return false;
    if (rangeBusy.has(gap)) {
      if (explicit) {
        var pending = rangeFlights.get(gap);
        pending.intent = up;
        if (pending.action) forceResume(h, pending.action);
        // The answer may already have queued its layout steps (an automatic
        // resume frame ran the action): input settles those without frames.
        if (pending.force) pending.force();
      }
      return true;
    }
    var flight = { intent: null, action: null }, board = rangeBoard(), key = h.getAttribute('data-history');
    var binding = rangeBinding(h);
    flight.cancel = function () { done(true); };
    startFlight(h, gap, flight);
    function current() { return rangeFlights.get(gap) === flight && board === rangeBoard(); }
    function attached() { return h.isConnected !== false && gap.isConnected && gap.closest('.wb-history') === h; }
    function done(cancelled) {
      if (!endFlight(h, gap, flight)) return;
      var same = board === rangeBoard(), detached = !attached() && !flight.spent;
      var live = !cancelled && same && !detached && h.isConnected !== false;
      if (live && flight.applied) h._wbRangeSettled = binding;
      if (settle) settle(live);
      if (same && detached && (flight.intent !== null || explicit && !flight.applied)) {
        deferHandoff(flight.transport, board, key, after, before, flight.intent !== null ? flight.intent : up, explicit ? limit : RANGE_PAGE);
      } else if (live && flight.intent !== null && gap.isConnected && lazy(gap)) {
        if (!rangeLoad(h, gap, flight.intent ? 'up' : 'down')) gapFallback(h, gap, flight.intent ? 'up' : 'down');
      }
    }
    function ask(left) {
      after = rangeCursor(gap, 'data-after');
      before = rangeCursor(gap, 'data-before');
      flight.applied = false;
      var images = imageStamp, state = rangeIdentity(gap);
      var query = 'name=' + encodeURIComponent(name) + (up ? '&before=' + before : '&after=' + after) + '&limit=' + limit;
      function read(retry) {
        return flightRead(flight, query, h._wbRollingOwner).then(function (res) {
          if (rangeFlights.get(gap) === flight && h.isConnected === false) releasePending(h);
          if (!current() || !attached()) return;
          // rangeRead removes its settled promise before this continuation,
          // so an image retry makes a fresh host call for the same query.
          if (explicit && retry && gap.isConnected && images !== imageStamp && rangeIdentity(gap, images) === state) {
            images = imageStamp; state = rangeIdentity(gap);
            return read(false);
          }
          flight.action = function () {
            if (!current() || !attached()) return;
            if (!explicit && flight.intent === null && !autoHistory()) return;
            // A queued click forces this apply too: it settles without frames.
            var added = res && rangeApply(h, gap, up, name, state, res, explicit, explicit || flight.intent !== null, flight);
            function more(added) {
              // 2 x server raw-scan budget 800 = 1,600 >= 1,000 hidden rows.
              // Longer runs keep the count and advanced cursor for next click.
              if (current() && explicit && added === 0 && left > 1 && attached() && lazy(gap) && res.remaining > 0 &&
                (up ? rangeCursor(gap, 'data-before') < before : rangeCursor(gap, 'data-after') > after)) return ask(left - 1);
            }
            if (added && added.then) return added.then(more);
            return more(added);
          };
          return resume(h, flight.action, explicit || flight.intent !== null);
        });
      }
      return read(true);
    }
    function finish() { done(false); }
    ask(RANGE_ASKS).then(finish, finish);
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
    if (rangeBusy.has(gap) || !rangePage(h, gap, true, limit, function (live) {
      if (after) after(live);
      h._wbFillPending = false;
      clearPlaceholder(h, !live);
      h._wbHistoryFilling = live;
      if (live) resume(h);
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
    if (!rangeAuto(h, gap, Math.min(200, Math.max(RANGE_PAGE, missing)), function (live) {
      clear();
      if (live) restore(h.closest('section.topic') || root, [Object.assign({}, saved, { rows: [], loaded: [], pending: [] })]);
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
  function entryLoad(body) { return !!entryRead(body); }
  // entryRead is that read's promise, or null where none can be asked. valid
  // gates a palette seek's install; a reader's own open of the same body
  // joins the flight and lifts the gate.
  function entryRead(body, valid) {
    var art = body.closest('article[data-entry]'), id = art && art.getAttribute('data-entry');
    var topic = body.closest('section.topic'), name = topic && topic.getAttribute('data-topic');
    if (!bounded() || !id || !name) return null;
    var flight = rangeBusy.has(body) && rangeFlights.get(body);
    if (flight) { flight.gates.push(valid); return flight.done; }
    var root = document.documentElement, board = rangeBoard(), host = body.closest('.wb-history');
    flight = { gates: [valid], done: null, cancel: done };
    startFlight(host, body, flight);
    function done() { endFlight(host, body, flight); }
    function wanted() { return flight.gates.some(function (gate) { return !gate || gate(); }); }
    flight.done = flightRead(flight, 'name=' + encodeURIComponent(name) + '&entry=' + encodeURIComponent(id), host && host._wbRollingOwner).then(function (res) {
      if (board !== rangeBoard() || rangeFlights.get(body) !== flight || !body.isConnected || !res) return null;
      var h = host || topic;
      return resume(h, function () {
        var live = root.getAttribute('data-board-incarnation');
        if (rangeFlights.get(body) !== flight || !wanted() || !body.isConnected || !lazy(body) || board !== rangeBoard() || live !== null && res.incarnation !== live ||
          res.topic !== name || res.entry !== id || typeof res.body_html !== 'string') return;
        body.innerHTML = res.body_html;
        body.removeAttribute('data-lazy');
        admitted(h);
      });
    }).then(done, done);
    return flight.done;
  }
  function rangeReset() {
    rangeBusy.forEach(function (node) { rangeFlights.get(node).cancel(); });
    rangeBusy.clear(); rangeFlights = new WeakMap();
    tailBatch = null; tailInFlight.clear(); ranging.clear();
  }
  // unfilled holds, by history key, the snapshot a rehydrate is still
  // fetching for: a capture taken meanwhile (another update) merges it, so
  // rows the reader had loaded survive a second swap before the fill.
  var unfilled = new Map();
  function rehydrate(root, saved) {
    if (rangeRestore(root, saved)) return;
    var scope = root || document, epoch = historyEpoch;
    unfilled.set(saved.key, saved);
    var liveH = histories(scope).find(function (n) { return n.getAttribute('data-history') === saved.key; });
    function clearUnfilled() {
      if (unfilled.get(saved.key) === saved) unfilled.delete(saved.key);
      if (liveH && liveH._wbClearUnfilled === clearUnfilled) liveH._wbClearUnfilled = null;
    }
    if (liveH) liveH._wbClearUnfilled = clearUnfilled;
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
  function rangeEntries(fold) { return Array.from(fold.children).filter(function (n) { return n.matches('.wb-entry'); }); }
  // The fold's bar, as the server renders it (page-fold.tmpl logrow): the
  // js.wb.fold.count label, then for a Fold Bar B range the last folded
  // log's preview or the empty-log note, and the system toggle.
  function rangeLabel(fold, from, to) {
    var head = Array.from(fold.children).find(function (n) { return n.matches('summary'); }), T = window.wsT;
    var label = head && head.querySelector('.lbl'), range = from === to ? from : from + '–' + to, all = rangeEntries(fold), n = all.length;
    if (label) {
      var first = all[0] && all[0].querySelector('.entry-at[data-at]');
      var lastTime = n && all[n - 1].querySelector('.entry-at[data-at]');
      var stampFrom = first && first.getAttribute('data-stamp') || '';
      var stampTo = lastTime && lastTime.getAttribute('data-stamp') || '';
      var rangeNode = fold.ownerDocument.createElement('span');
      rangeNode.className = 'wb-range-at';
      var fromAt = first && +first.getAttribute('data-at'), toAt = lastTime && +lastTime.getAttribute('data-at');
      if (isFinite(fromAt) && fromAt > 0 && isFinite(toAt) && toAt > 0 && stampFrom && stampTo) {
        rangeNode.setAttribute('data-from-at', first.getAttribute('data-at'));
        rangeNode.setAttribute('data-to-at', lastTime.getAttribute('data-at'));
        if (stampFrom && stampTo) rangeNode.title = stampFrom + ' – ' + (stampFrom.slice(0, 10) === stampTo.slice(0, 10) ? stampTo.slice(11) : stampTo);
        if (T && window.wbAgoText) {
          var now = Date.now(), a = window.wbAgoText(+first.getAttribute('data-at'), now), b = window.wbAgoText(+lastTime.getAttribute('data-at'), now);
          range = a === b ? a : a + '–' + b;
        }
      }
      rangeNode.textContent = range;
      label.textContent = T ? T('js.wb.fold.count', n, '') : n + ' · ';
      label.appendChild(rangeNode);
    }
    if (!fold.matches('.wb-lfold')) return;
    var logs = all.filter(function (e) { return e.matches('.agent'); }), last = logs.length && logs[logs.length - 1].querySelector('.entry-text');
    var pv = head && head.querySelector('.wb-fpv'), tools = Array.from(fold.children).find(function (c) { return c.matches('.wb-ftools'); });
    if (pv) { pv.textContent = last ? rangeText(last) : T ? T('js.wb.fold.empty') : ''; pv.classList.toggle('wb-fpv-none', !last); }
    if (!logs.length || logs.length === n) { if (tools) tools.remove(); return; }
    if (!tools) {
      tools = fold.ownerDocument.createElement('div'); tools.className = 'wb-ftools';
      tools.innerHTML = '<button type="button" class="wb-fsys" aria-expanded="false"></button>';
      fold.insertBefore(tools, all[0]);
    }
    if (window.wbFold) window.wbFold.sys(fold, fold.classList.contains('wb-show-sys'));
  }
  // A log row's preview text, as stream_render.go foldText derives it.
  function rangeText(text) {
    var copy = text.cloneNode(true);
    copy.querySelectorAll('.entry-at, .sep, .ptag, .entry-imported').forEach(function (n) { n.remove(); });
    var s = Array.from((copy.textContent || '').replace(/\s+/g, ' ').trim());
    return s.length > 120 ? s.slice(0, 120).join('') + '…' : s.join('');
  }
  // Merge two adjacent system rows a (older) and b (newer) this gap admitted,
  // as the server's appendTimelineRow does: b must carry no owner input. The
  // node already on the page survives (its fold keeps its open state); the
  // other may be detached. True when merged.
  function rangeMerge(gap, a, b, keepNewer) {
    if (!a || !b || !ownsRangeRow(gap, a) || !ownsRangeRow(gap, b)) return false;
    var fa = rangeSystem(a), fb = rangeSystem(b);
    if (!fa || !fb || b.firstElementChild !== fb) return false;
    var keep = keepNewer ? b : a, fold = keepNewer ? fb : fa, open = fa.open || fb.open;
    if (fold.matches('.wb-lfold') && (fa.classList.contains('wb-show-sys') || fb.classList.contains('wb-show-sys'))) fold.classList.add('wb-show-sys');
    var count = (+a.getAttribute('data-count') || 1) + (+b.getAttribute('data-count') || 1);
    var from = a.getAttribute('data-from') || '', to = b.getAttribute('data-to') || '';
    var moved = rangeEntries(keepNewer ? fa : fb);
    if (keepNewer) {
      var first = rangeEntries(fb)[0] || null;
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
    rangeLabel(fold, from, to);
    (keepNewer ? a : b).remove();
    return true;
  }
  /* rangeRows places, entry by entry, the answer's rows strictly between a
     gap's cursors that history h does not hold: a row whose entries are all
     missing as it is; a system fold that overlaps held entries (a page cut
     the run) as a copy cut at entry boundaries to its missing entries, with
     the server's count, clock range, key and label for that part. A cut
     keeps its older part only as the last row placed and its newer part
     only as the first, the edges a gap's seam merges with. Anything else (a
     row of several entries that is not a fold, a gap in the middle of a
     run) is refused whole: the gap stays as it was. Every entry is placed at
     most once. The result carries rows or a reason for one caller warning. */
  function rangeRows(h, list, after, before) {
    var present = new Set(), out = [], cuts = new Map(), refused = '';
    evictedEntries(h).forEach(function (key) { present.add(key); });
    if (after === 0 && before === 0) before = Infinity;
    h.querySelectorAll('.timeline-row[data-row], .wb-entry[data-entry]').forEach(function (n) {
      present.add(n.getAttribute(n.matches('.timeline-row') ? 'data-row' : 'data-entry'));
    });
    function inside(id) {
      var m = /^e([1-9][0-9]*)$/.exec(id || '');
      return !!m && +m[1] > after && +m[1] < before && !present.has(id);
    }
    list.forEach(function (row) {
      if (refused || !row.matches('.timeline-row')) return;
      var held = heldCopy(row, h);
      if (held) { arriveRow(row, held); return; }
      var key = row.getAttribute('data-row') || '';
      var ids = Array.from(row.querySelectorAll('.wb-entry[data-entry]')).map(function (e) { return e.getAttribute('data-entry'); });
      if (!ids.length) {
        if (/^e[1-9]/.test(key) ? inside(key) : after === 0 && key && !present.has(key)) { present.add(key); out.push(row); }
        return;
      }
      // CreatedRows emits one numeric entry plus ask siblings for the same
      // turn. Their range belongs to that primary entry; distinct numeric
      // entries still go through the fold overlap guard below.
      var primary = ids.filter(function (id) { return /^e[1-9][0-9]*$/.test(id); });
      var asks = primary.length === 1 && inside(primary[0]) &&
        ids.every(function (id) { return id === primary[0] || /^ask:[1-9][0-9]*$/.test(id); });
      if (asks) {
        row.querySelectorAll('.wb-entry[data-entry]').forEach(function (entry) {
          if (present.has(entry.getAttribute('data-entry'))) entry.remove();
        });
      }
      var keep = ids.filter(function (id) { return inside(id) || asks && /^ask:[1-9][0-9]*$/.test(id) && !present.has(id); });
      if (asks) ids = keep.slice();
      if (!keep.length) return;
      if (keep.length < ids.length) {
        var lo = ids.indexOf(keep[0]);
        if (!keep.every(function (id, i) { return ids[lo + i] === id; })) { refused = 'misplaced cut'; return; }
        row = rangeCut(row, ids, lo, lo + keep.length);
        if (!row) { refused = 'non-fold multi-entry overlap'; return; }
        cuts.set(row, (lo > 0 ? 1 : 0) | (lo + keep.length < ids.length ? 2 : 0));
      }
      keep.forEach(function (id) { present.add(id); });
      out.push(row);
    });
    if (!refused && !out.every(function (row, i) {
      var cut = cuts.get(row) || 0;
      return !(cut & 1 && i > 0) && !(cut & 2 && i < out.length - 1);
    })) refused = 'misplaced cut';
    return { rows: refused ? null : out, reason: refused };
  }
  // rangeCut copies fold row to its entries [lo, hi), or null when row is not
  // a system fold of exactly those entries.
  function rangeCut(row, ids, lo, hi) {
    var fold = rangeSystem(row), entries = fold ? rangeEntries(fold) : [];
    if (entries.length !== ids.length || entries.some(function (e, i) { return e.getAttribute('data-entry') !== ids[i]; })) return null;
    function clock(e) { var t = e.querySelector('.entry-at'); return t ? (t.textContent || '').trim() : ''; }
    var from = lo > 0 ? clock(entries[lo]) : row.getAttribute('data-from') || '';
    var to = hi < ids.length ? clock(entries[hi - 1]) : row.getAttribute('data-to') || '';
    var copy = row.cloneNode(true), cf = rangeSystem(copy);
    rangeEntries(cf).forEach(function (e, i) { if (i < lo || i >= hi) e.remove(); });
    if (lo > 0) {
      Array.from(copy.children).filter(function (n) { return n.matches('.owner-input'); }).forEach(function (n) { n.remove(); });
      cf.setAttribute('data-key', 'system:' + ids[lo]);
      cf.setAttribute('data-history-anchor', ids[lo]);
    }
    copy.setAttribute('data-row', ids[lo]);
    copy.setAttribute('data-count', hi - lo);
    copy.setAttribute('data-from', from);
    copy.setAttribute('data-to', to);
    rangeLabel(cf, from, to);
    return copy;
  }
  // The answer's rows, in order: every complete gap's payload and the live
  // rows between them (a lazy render's gap can cover rows a complete render
  // shows live).
  function rangeSource(full, h) {
    var key = h.getAttribute('data-history'), lives = Array.from(full.querySelectorAll('.history-live')), rows = [];
    var mine = lives.filter(function (l) { var w = l.closest('.wb-history'); return w && w.getAttribute('data-history') === key; });
    (mine.length ? mine : lives).forEach(function (live) {
      Array.from(live.children).forEach(function (n) {
        if (!n.matches('.history-gap')) rows.push(n);
        else if (payload(n)) rows = rows.concat(Array.from(payload(n).children));
      });
    });
    return rows;
  }
  /* A page narrows its gap, so the gap no longer matches the complete
     render's (fillRoots); a complete answer still fills it, by its cursors
     (rangeRows). A cut part merges into the neighbouring fold this gap
     admitted, so the run reads as the server's one fold; an SSR or other
     gap's fold stays split at that seam (the server never folds across a
     gap edge). The gap holds the rest, or goes when nothing is left. It is
     marked complete only when every entry of its range the answer holds is
     placed exactly once; otherwise it stays lazy (0). Item-only 0/0 gaps
     span the whole history here, but cannot use the range endpoint. */
  function rangeFillGap(gap, full) {
    var after = rangeCursor(gap, 'data-after'), before = rangeCursor(gap, 'data-before'), held = payload(gap);
    var h = gap.closest('.wb-history') || gap.parentElement;
    if (after < 0 || before <= after && !(after === 0 && before === 0) || !held || !h) return 0;
    var result = rangeRows(h, rangeSource(full, h), after, before), rows = result.rows;
    if (!rows) rangeWarn(h, gap, result.reason);
    if (!rows || !rows.length) return 0;
    var older = gap.previousElementSibling, newer = gap.nextElementSibling;
    var kept = h.isConnected !== false && [older, newer].some(function (n) { return ownsRangeRow(gap, n); }) ? kit.keep(h) : null;
    rows.forEach(function (row) { ownRangeRow(row, gap); });
    if (rangeMerge(gap, rows[rows.length - 1], newer, true)) rows.pop();
    if (rows.length && rangeMerge(gap, older, rows[0], false)) rows.shift();
    rows.forEach(function (row) { held.appendChild(row); });
    gap.removeAttribute('data-lazy');
    if (rows.length) refresh(gap);
    else { gap.remove(); rangeMerge(gap, older, newer, false); }
    if (kept) kept.apply();
    return 1;
  }
  function rangeWarn(h, gap, reason) {
    var topic = h.closest('.topic');
    console.warn('History range refused', topic && topic.getAttribute('data-topic'),
      'after=' + rangeCursor(gap, 'data-after'), 'before=' + rangeCursor(gap, 'data-before'), reason);
  }
  function rangeApply(h, gap, up, name, state, res, explicit, forced, flight) {
    var root = document.documentElement, live = root.getAttribute('data-board-incarnation');
    if (!gap.isConnected || gap.closest('.wb-history') !== h || !lazy(gap) || rangeIdentity(gap) !== state) return;
    if (res.topic !== name || live !== null && res.incarnation !== live || typeof res.rows_html !== 'string') return;
    var after = rangeCursor(gap, 'data-after'), before = rangeCursor(gap, 'data-before');
    var tpl = document.createElement('template');
    tpl.innerHTML = res.rows_html;
    var result = rangeRows(h, Array.from(tpl.content.children), after, before), rows = result.rows;
    if (!rows) {
      rangeWarn(h, gap, result.reason);
      if (explicit) {
        rangeRefused.add(gap);
        function retryable() { if (lazy(gap)) rangeRefused.delete(gap); }
        return gapFallback(h, gap, up ? 'up' : 'down').then(retryable, function (e) { retryable(); throw e; });
      }
      return;
    }
    var added = rows.reduce(function (sum, row) { return sum + (+row.getAttribute('data-count') || 1); }, 0);
    // An answer lands from a fetch continuation, after other writes in the
    // same frame: its anchor and keep reads go through the session's read
    // phase, the row insertion through its write phase and the restore's
    // measurement through the post-write read, whose scroll writes land in
    // the trailing write round, so none of them forces a layout of its own.
    // A forced apply (input, possibly with frames withheld) flushes the
    // queued phases without waiting for a frame; without a scheduler they
    // run in order now.
    function insert() {
      var check = pageInsert(h, gap, up, res, rows, added);
      if (flight) {
        flight.applied = true;
        flight.spent = !gap.isConnected;
      }
      return check;
    }
    var lp = window.wsLayoutScheduler;
    if (!lp || typeof lp.readPhase !== 'function' || typeof lp.postWriteRead !== 'function') {
      var held = pageCapture(h, gap);
      var check = insert();
      var hold = pageSettle(held, h);
      if (hold) hold();
      return check ? rangeCheck(h, gap, up, name, explicit, flight) : added;
    }
    var ran = false, job = flight && { owner: h._wbRollingOwner, key: gap };
    var promise = new Promise(function (resolve) {
      var held;
      function active() { return !flight || rangeFlights.get(gap) === flight; }
      function live() { return active() && gap.isConnected && gap.closest('.wb-history') === h && lazy(gap) && rangeIdentity(gap) === state; }
      // dropHost cancels this owner's scheduled steps. Settle their waiter
      // too, including a pin captured before a concurrent replacement.
      function cancel() {
        ran = true;
        if (held) pageRelease(held);
        held = null;
        resolve(undefined);
      }
      if (flight) flight.cancelApply = cancel;
      lp.readPhase(function () {
        ran = true;
        if (!live()) { lp.writePhase(cancel, job); return; }
        held = pageCapture(h, gap);
        lp.writePhase(function () {
          if (!live()) { cancel(); return; }
          var check = insert();
          lp.postWriteRead(function () {
            if (!active() || h.isConnected === false) { lp.writePhase(cancel, job); return; }
            var hold = pageSettle(held, h);
            // A sought gap counted to zero asks its one-row probe once the
            // page has settled (rangeCheck); the page's flight waits on it.
            function finish() {
              if (!active() || h.isConnected === false) { cancel(); return; }
              if (flight) flight.cancelApply = null;
              try { if (hold) hold(); }
              finally { resolve(check ? rangeCheck(h, gap, up, name, explicit, flight) : added); }
            }
            lp.writePhase(function () {
              // The board's writers run their own measured frame
              // (dashboard-board-gesture.js), never inside a scheduler
              // phase: its settle runs as soon as this flush returns.
              if (held && held.board) Promise.resolve().then(finish);
              else finish();
            }, job);
          }, job);
        }, job);
      }, job);
    });
    if (flight) flight.force = function () { forceFlush(lp, function () { return ran; }); };
    if (forced) forceFlush(lp, function () { return ran; });
    return promise;
  }
  // forceFlush settles queued page steps for input without frames (a
  // webview may withhold them): it flushes now and, while an earlier read
  // spent the scheduler's read budget before the page's own read ran, again
  // from later timer turns, at most RANGE_FLUSHES times and only within the
  // session epoch. Each flush keeps the scheduler's budgets.
  var RANGE_FLUSHES = 8;
  function forceFlush(lp, ran) {
    var epoch = historyEpoch, left = RANGE_FLUSHES;
    (function next() {
      if (ran() || epoch !== historyEpoch) return;
      lp.flush();
      if (!ran() && --left > 0) window.setTimeout(next, 0);
    })();
  }
  // Hold the first row the reader saw (the gap when no row shows) in place.
  // The board's keep is one center-anchor batch that suppresses its frames
  // until it closes, so it is not opened here: held open across the phases
  // it would also span every other writer of the same flush (a swap's or a
  // reading restore's scroll) and close by undoing them. The board batch
  // opens and closes around this page's settle instead (pageSettle).
  function pageCapture(h, gap) {
    var inspect = kit.keep(h, { capture: false }), parent = gap.parentElement, scroller = inspect && inspect.scroller;
    var b = window.WsBoardScroll, board = !!(scroller && b && b.owns && b.owns(scroller));
    var anchor = Array.from(parent.children).find(function (n) { return n.matches('.timeline-row') && inspect.visible(n); }) ||
      (inspect.visible(gap) ? gap : null);
    return {
      inspect: inspect, anchor: anchor, board: board, from: board ? scroller.scrollTop : null,
      pin: anchor ? kit.pin(anchor) : null, kept: board ? null : kit.keep(h), top: anchor && anchor.getBoundingClientRect().top
    };
  }
  function pageRelease(held) {
    if (held.kept && held.kept.end) held.kept.end();
    if (held.pin && held.pin.end) held.pin.end();
  }
  // measureWrite takes a keep or pin handle's measurement and returns the
  // write it owes; a handle without the split applies in the write.
  function measureWrite(handle) {
    if (!handle) return null;
    if (typeof handle.measure === 'function') return handle.measure();
    return typeof handle.apply === 'function' ? function () { handle.apply(); } : null;
  }
  // pageSettle only measures: it returns the page's settle writes (null when
  // nothing is owed). Every hold is an absolute scroll target measured from
  // the post-insertion layout, so the writes of one flush's settles applied
  // in order equal settling one page at a time, the last hold of a shared
  // scroller winning.
  function pageSettle(held, h) {
    var scroller = held.inspect && held.inspect.scroller;
    if (held.board) {
      // Another writer moved the board between capture and settle (a swap
      // restore or a reading-anchor landing): it owns the place now, and a
      // hold measured from the capture would scroll it back.
      if (!scroller || Math.abs(scroller.scrollTop - held.from) > 0.5) { pageRelease(held); return null; }
      // Measured before the board's frame: that frame moves the board by its
      // center anchor's shift and leaves this row off by the rest, so the
      // row's place is the board's scroll plus its whole move now. A row
      // that did not move still holds (the board's current scroll): rows
      // landing between it and the center entry move the center, and the
      // frame follows that entry off this row.
      var hold = held.anchor ? rangeHold(held.anchor, held.top, scroller, true) : null;
      return function () {
        // Unchanged scroll keeps the board's held anchor from its last
        // frame, so closing this batch at once measures exactly this page's
        // growth. A later writer of the same flush owns the place instead.
        if (scroller.isConnected === false || Math.abs(scroller.scrollTop - held.from) > 0.5) { if (hold) hold.cancel(); return; }
        var kept = kit.keep(h);
        if (kept && kept.apply) kept.apply();
        // A landing destination (a reading restore, a jump) owns its offset
        // through later geometry until user motion: the frame above held it,
        // including growth the board had not measured before this capture,
        // and a row hold would drag the board back off the landed entry.
        // Otherwise the row hold settles this page's residual: through the
        // board's writer when #bcol scrolls, else (a board-only page scrolls
        // the document) on the document.
        var b = window.WsBoardScroll;
        if (hold) { if (b && typeof b.destination === 'function' && b.destination()) hold.cancel(); else hold(); }
      };
    }
    var writes = [measureWrite(held.kept), measureWrite(held.pin), held.anchor ? rangeHold(held.anchor, held.top, scroller) : null]
      .filter(Boolean);
    return writes.length ? function () { writes.forEach(function (write) { write(); }); } : null;
  }
  function pageInsert(h, gap, up, res, rows, added) {
    var after = rangeCursor(gap, 'data-after'), before = rangeCursor(gap, 'data-before'), parent = gap.parentElement;
    var seam = up ? gap.nextElementSibling : gap.previousElementSibling;
    rows.forEach(function (row) {
      ownRangeRow(row, gap);
      parent.insertBefore(row, up ? seam : gap);
    });
    if (rows.length) rangeMerge(gap, up ? rows[rows.length - 1] : seam, up ? seam : rows[0], up);
    var first = res.first_seq, last = res.last_seq, count = (+gap.getAttribute('data-count') || 0) - added;
    var spent = typeof first !== 'number' || typeof last !== 'number' || !(res.remaining > 0) || (up ? first <= after : last >= before);
    // A split's counts are an estimate (seekRange): at zero with cursor room
    // left, a one-row read decides whether the gap goes.
    var check = !spent && count <= 0 && gap.hasAttribute('data-wb-sought');
    if (spent || count <= 0 && !check) rangeDrop(gap);
    else {
      gap.setAttribute(up ? 'data-before' : 'data-after', up ? first : last);
      if (rows.length) gap.setAttribute(up ? 'data-to' : 'data-from', '');
      rangeCount(gap, Math.max(1, count));
    }
    if (rows.length) admitted(h);
    return check;
  }
  function rangeDrop(gap) {
    var older = gap.previousElementSibling, newer = gap.nextElementSibling;
    gap.remove();
    rangeMerge(gap, older, newer, false);
  }
  // One row from the gap's own cursor; the page's flight stays busy until it
  // settles. A failed or outdated answer keeps the gap: never lose rows.
  function rangeProbe(name, up, cursor) {
    return 'name=' + encodeURIComponent(name) + (up ? '&before=' : '&after=') + cursor + '&limit=1';
  }
  function rangeCheck(h, gap, up, name, explicit, flight) {
    var state = rangeIdentity(gap);
    var query = rangeProbe(name, up, rangeCursor(gap, up ? 'data-before' : 'data-after'));
    var read = flight ? flightRead(flight, query, h._wbRollingOwner) : rangeRead(query, h._wbRollingOwner);
    function current() { return (!flight || rangeFlights.get(gap) === flight) && gap.isConnected && lazy(gap) && rangeIdentity(gap) === state; }
    return read.then(function (res) {
      if (!current()) return;
      return resume(h, function () {
        if (!current() || rangeMore(gap, up, name, res)) return;
        var kept = kit.keep(h);
        rangeDrop(gap);
        if (flight) flight.spent = true;
        kept.apply();
      }, explicit);
    });
  }
  // Whether a probe leaves anything renderable before gap's far edge. Ending
  // inside the gap without a row means the server's scan budget ran out, so
  // more may follow unless no stored record is left.
  function rangeMore(gap, up, name, res) {
    var live = document.documentElement.getAttribute('data-board-incarnation');
    if (!res || res.topic !== name || live !== null && res.incarnation !== live) return true;
    var edge = up ? res.first_seq : res.last_seq;
    if (typeof edge !== 'number' || (up ? edge <= rangeCursor(gap, 'data-after') : edge >= rangeCursor(gap, 'data-before'))) return false;
    return res.remaining > 0 || /class="timeline-row"/.test(res.rows_html || '');
  }
  function rangeCount(gap, count) {
    gap.setAttribute('data-count', count);
    var from = gap.getAttribute('data-from') || '', to = gap.getAttribute('data-to') || '';
    gap.querySelector('.gap-label').textContent = window.wsT ? window.wsT('js.wb.timeline.gap', count) : '⋯ ' + count;
    var rangeNode = gap.querySelector('.gap-range');
    rangeNode.textContent = !from || !to ? '' : from === to ? from : from + '–' + to;
    if (!from || !to) {
      rangeNode.removeAttribute('data-from-at'); rangeNode.removeAttribute('data-to-at'); rangeNode.removeAttribute('title');
    }
    syncGapAttrs(gap);
  }
  /* A palette seek reads the page ending at its target and cuts it into the
     lazy gap around it: what is older stays in one gap, what is newer in
     another, each with its own exclusive cursors, so both sides page on
     without omission or overlap. remaining counts hidden records, so the
     newer count comes from the hit's visibleAfter less the rows already
     below the gap. That is an estimate once the board moved on: rows that
     arrived since the search make it low, rows the search saw and the page
     has not rendered yet make it high. So a side that counts to zero with
     cursor room left goes only after a one-row read finds it empty, here and
     on later pages (rangeCheck). */
  function seekGap(root, seq) {
    return Array.from(root.querySelectorAll('.history-gap[data-lazy]')).find(function (g) {
      var after = rangeCursor(g, 'data-after');
      return after >= 0 && after < seq && seq < rangeCursor(g, 'data-before');
    }) || null;
  }
  // seekRange resolves locate()'s node once the page is in: one read, plus
  // at most one probe per side.
  function seekRange(owner, seq, visibleAfter, ids, live, locate, retry) {
    var name = owner.getAttribute('data-topic'), gap = bounded() && name ? seekGap(owner, seq) : null;
    if (!gap) return Promise.resolve(null);
    var h = gap.closest('.wb-history'), state = rangeIdentity(gap), more = {};
    function ask(query, act) {
      return rangeRead(query, h._wbRollingOwner).then(function (res) {
        if (!live()) return null;
        return resume(h, function () {
          if (!live()) return null;
          if (gap.isConnected && lazy(gap) && rangeIdentity(gap) === state) return act(res);
          // Another page or an image edit moved the gap: ask the new one once.
          return locate() || (retry ? seekRange(owner, seq, visibleAfter, ids, live, locate, false) : null);
        }, true);
      });
    }
    function place(res) {
      var cut = seekCut(h, gap, seq, visibleAfter, name, ids, res, more);
      var side = !cut ? '' : cut.down && !cut.newer && more.newer === undefined ? 'newer' : cut.up && !cut.older && more.older === undefined ? 'older' : '';
      if (side) return ask(rangeProbe(name, side === 'older', side === 'older' ? cut.first : seq), function (next) {
        more[side] = rangeMore(gap, side === 'older', name, next);
        return place(res);
      });
      if (cut) seekSplit(h, gap, seq, cut);
      return locate();
    }
    return ask('name=' + encodeURIComponent(name) + '&before=' + (seq + 1) + '&limit=' + RANGE_PAGE, place);
  }
  // Renderable rows the history holds below gap. A held row whose
  // authoritative copy still sits in a lazy gap is in that gap's count.
  function seekBelow(h, gap) {
    var sum = 0;
    for (var n = gap.nextElementSibling; n; n = n.nextElementSibling) {
      if (!n.matches('.timeline-row, .wb-history-spacer, .history-gap')) continue;
      var m = n.hasAttribute('data-wb-held') && /^e([1-9][0-9]*)$/.exec(n.getAttribute('data-row') || '');
      if (!m || !seekGap(h, +m[1])) sum += +n.getAttribute('data-count') || 1;
    }
    return sum;
  }
  // The answer's rows and both sides' counts, or null when it does not hold
  // the target or no count can be derived. more holds the probed sides.
  function seekCut(h, gap, seq, visibleAfter, name, ids, res, more) {
    var live = document.documentElement.getAttribute('data-board-incarnation');
    if (!res || res.topic !== name || live !== null && res.incarnation !== live || typeof res.first_seq !== 'number') return null;
    var after = rangeCursor(gap, 'data-after'), before = rangeCursor(gap, 'data-before'), tpl = document.createElement('template');
    tpl.innerHTML = typeof res.rows_html === 'string' ? res.rows_html : '';
    var result = rangeRows(h, Array.from(tpl.content.children), after, before), rows = result.rows;
    if (!rows) { rangeWarn(h, gap, result.reason); return null; }
    if (!rows.some(function (row) { return ids.some(function (id) { return !!row.querySelector('[id="' + id + '"]'); }); })) return null;
    var left = rows.reduce(function (sum, row) { return sum - (+row.getAttribute('data-count') || 1); }, +gap.getAttribute('data-count') || 0);
    var up = res.remaining > 0 && res.first_seq > after + 1, down = seq + 1 < before, newer = down ? Math.max(0, left) : 0;
    if (up && down) {
      if (typeof visibleAfter !== 'number' || !(visibleAfter >= 0)) return null;
      newer = Math.min(newer, Math.max(0, visibleAfter - seekBelow(h, gap)));
    }
    if (more.newer) newer = Math.max(1, newer);
    return { rows: rows, first: res.first_seq, up: up, down: down, newer: newer, older: up ? Math.max(more.older ? 1 : 0, left - newer) : 0 };
  }
  function seekSplit(h, gap, seq, cut) {
    var parent = gap.parentElement, above = gap.previousElementSibling, below = gap.nextElementSibling, rows = cut.rows, kept = kit.keep(h);
    var tail = cut.newer > 0 ? cut.older > 0 ? shell(gap) : gap : null;
    rows.forEach(function (row) { ownRangeRow(row, gap); parent.insertBefore(row, below); });
    rangeRefused.delete(gap);
    if (tail) {
      parent.insertBefore(tail, below);
      tail.setAttribute('data-lazy', '');
      tail.setAttribute('data-after', seq);
      tail.setAttribute('data-from', '');
      tail.querySelector('[data-load="down"]').hidden = false;
      tail.setAttribute('data-wb-sought', '');
      rangeCount(tail, cut.newer);
    }
    if (cut.older > 0) {
      gap.setAttribute('data-before', cut.first);
      gap.setAttribute('data-to', '');
      gap.setAttribute('data-wb-sought', '');
      rangeCount(gap, cut.older);
      // Each seam keeps merging folds with the gap that now pages into it.
      if (tail) {
        if (rows.length > 1) ownRangeRow(rows[rows.length - 1], tail);
        if (ownsRangeRow(gap, below)) ownRangeRow(below, tail);
      }
    } else {
      if (!tail) gap.remove();
      if (rangeMerge(gap, above, rows[0], false)) rows[0] = above;
    }
    if (!tail) rangeMerge(gap, rows[rows.length - 1], below, true);
    admitted(h);
    kept.apply();
  }
  // Whatever keep/pin left: the board's center anchor holds its reading
  // entry (none at the top) and a board-only page scrolls the document, not
  // the #bcol keep and pin address. Scroll the element that does scroll by
  // the anchor's residual move, through the board's own writer when it owns it.
  // rangeHold only measures and returns that move as a write for the caller
  // (null when nothing moves): an absolute target from the measured scroll
  // position. Settles of one flush all read before those writes land, so a
  // later settle of the same scroller, even one whose own anchor stayed,
  // owes its target: the last one wins, as when settling one at a time.
  // board marks a board page's settle: the board's frame runs between this
  // measurement and the write and may move the board by its center
  // anchor's shift, so a board-owned scroller holds even an unmoved row,
  // and its write is an unforced set: the board writes nothing when its
  // frame already put the scroll at the row's place (the center entry
  // moved exactly as far as this row).
  var holdOwed = new Map();
  function rangeHold(anchor, top, scroller, board) {
    var d = anchor.isConnected ? anchor.getBoundingClientRect().top - top : 0, doc = document.scrollingElement || document.documentElement, s;
    if (!(Math.abs(d) >= 0.5) && !holdOwed.size && !board) return null;
    if (scroller && scroller.scrollHeight > scroller.clientHeight) {
      s = scroller;
    } else {
      for (s = anchor.parentElement; s && s !== doc; s = s.parentElement)
        if (s.scrollHeight > s.clientHeight && /auto|scroll|overlay/.test(window.getComputedStyle(s).overflowY)) break;
      s = s || doc;
    }
    var b = window.WsBoardScroll, owner = !!(b && b.owns && b.owns(s) && b.set);
    if (!(Math.abs(d) >= 0.5) && !holdOwed.has(s) && !(board && owner)) return null;
    var to = s.scrollTop + d, mark = {};
    holdOwed.set(s, mark);
    // cancel() drops a hold its caller skips (a landing took the place).
    function cancel() { if (holdOwed.get(s) === mark) holdOwed.delete(s); }
    var write = function () {
      cancel();
      if (owner) b.set(to, 'geometry', { force: !board });
      else s.scrollTop = to;
    };
    write.cancel = cancel;
    return write;
  }
