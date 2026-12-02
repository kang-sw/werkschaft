// Interleaved history admission, lazy hydration, and image refresh.
/* Interleaved topic history. Payloads stay inert in gaps until owner input;
   admitted whole rows survive swaps and are never evicted. */
(function () {
  if (window.wbHistory) {
    var previous = window.wbBindBoard;
    if (previous && !previous.wbHistoryBound) {
      window.wbBindBoard = function (root) { previous(root); window.wbHistory.init(root); };
      window.wbBindBoard.wbHistoryBound = true;
    }
    window.wbHistory.init(document);
    return;
  }
  function histories(root) {
    root = root || document;
    var out = Array.from(root.querySelectorAll('.wb-history'));
    if (root.matches && root.matches('.wb-history')) out.unshift(root);
    return out;
  }
  function valid(id) { return /^(?:(?:p|e)[1-9][0-9]*|(?:item|check)-[1-9][0-9]*)$/.test(id || ''); }
  function find(root, id) {
    if (!valid(id)) return null;
    var node = root.querySelector('[id="' + id + '"]');
    if (!node) return null;
    if (id[0] === 'e') return node.matches('.wb-entry[data-entry="' + id + '"]') ? node : null;
    if (id[0] === 'p') return node.matches('.entry-panel') && node.closest('.wb-entry[data-panel="' + id + '"]') ? node : null;
    return node.closest('.topic') || root.nodeType === 11 ? node : null;
  }
  var WINDOW_PX = 1000;
  function payload(gap) {
    var tpl = gap && gap.querySelector && gap.querySelector('template[data-history-gap]');
    return tpl ? tpl.content : null;
  }
  function gaps(root) { return Array.from(root.querySelectorAll('.history-gap')); }
  function syncGapAttrs(gap) {
    if (!gap) return;
    var up = gap.querySelector('[data-load="up"]'), down = gap.querySelector('[data-load="down"]');
    var upShown = !!(up && !up.hidden), downShown = !!(down && !down.hidden);
    gap.setAttribute('data-gap-dir', upShown && downShown ? 'both' : (downShown ? 'down' : 'up'));
    var sep = gap.querySelector('.gap-sep'), range = gap.querySelector('.gap-range');
    if (sep) sep.hidden = !(range && range.textContent);
  }
  function refresh(gap) {
    var list = Array.from(payload(gap).children);
    if (!list.length) { gap.remove(); return; }
    var count = list.reduce(function (sum, row) { return sum + (+row.getAttribute('data-count') || 1); }, 0);
    var from = list[0].getAttribute('data-from') || '', to = list[list.length - 1].getAttribute('data-to') || '';
    gap.setAttribute('data-count', count); gap.setAttribute('data-from', from); gap.setAttribute('data-to', to);
    gap.querySelector('.gap-label').textContent = window.wsT ? window.wsT('js.wb.timeline.gap', count) : '\u22ef ' + count;
    gap.querySelector('.gap-range').textContent = from === to ? from : from + '\u2013' + to;
    var before = Array.from(gap.parentElement.children).slice(0, Array.from(gap.parentElement.children).indexOf(gap));
    gap.querySelector('[data-load="down"]').hidden = !before.some(function (n) { return n.matches('.timeline-row'); });
    syncGapAttrs(gap);
  }
  function admitted(h) {
    if (panelState) h.querySelectorAll('.entry-panel[data-key]').forEach(panelState.restore);
    if (window.wbAgo) window.wbAgo(h);
    if (window.wbBindBoard) window.wbBindBoard(h);
    if (!h._wbHistoryNotify) {
      h._wbHistoryNotify = true;
      window.requestAnimationFrame(function () {
        h._wbHistoryNotify = false;
        if (h.isConnected !== false) h.dispatchEvent(new CustomEvent('wbhistoryload', { bubbles: true, detail: { root: h } }));
      });
    }
  }
  function take(gap, direction) {
    if (!gap) return null;
    var list = payload(gap).children, row = direction === 'up' ? list[list.length - 1] : list[0];
    if (!row) return null;
    gap.parentElement.insertBefore(row, direction === 'up' ? gap.nextElementSibling : gap);
    return row;
  }
  function readyHeight(row) {
    var frames = Array.from(row.querySelectorAll('.entry-panel[open] .doc-frame'));
    if (frames.some(function (f) {
      for (var p = f.parentElement; p && p !== row; p = p.parentElement) if (p.tagName === 'DETAILS' && !p.open) return false;
      return !parseFloat(f.style.height);
    })) return null;
    var height = row.getBoundingClientRect().height;
    if (height > 0) return height;
    // A laid-out row whose content is all hidden (display:none inside) still
    // has a box: it is ready at zero height and must not block the window.
    // Only a row with no box (a host not laid out yet) waits for a resize.
    return row.getClientRects && row.getClientRects().length ? 0 : null;
  }
  // Initial histories share rounds: write every topic's next batch, then
  // read all rows without intervening writes. Surplus stays inert and never
  // binds or mounts frames. Exact whole-row windows and unknown-height waits
  // remain unchanged; 32 tiny rows cost one layout, not 32 layouts.
  var sliceEpoch = 0, sliceRaf = 0, sliceTimer = 0, sliceResetTimer = 0, sliceParseUsed = false, activeSnap = null;
  var hydrateQueue = [], progressQueue = [], sliceWatches = new Set(), retryTimers = new Set(), lastTopicHeights = new Map();
  function isSlicePaused() {
    var root = document.documentElement;
    return !!(document.hidden || (root && root.hasAttribute && root.hasAttribute('data-animation-paused')));
  }
  function watchHandle(w) { if (w) sliceWatches.add(w); return w; }
  function dropWatch(w) { if (!w) return null; sliceWatches.delete(w); if (kit.unwatch) kit.unwatch(w); return null; }
  function clearSliceTimers() {
    if (sliceRaf && window.cancelAnimationFrame) window.cancelAnimationFrame(sliceRaf);
    if (sliceTimer) window.clearTimeout(sliceTimer);
    if (sliceResetTimer) window.clearTimeout(sliceResetTimer);
    retryTimers.forEach(function (id) { window.clearTimeout(id); });
    retryTimers.clear();
    sliceRaf = 0; sliceTimer = 0; sliceResetTimer = 0;
  }
  function topicNode(h) { return (h && h.closest && h.closest('section.topic')) || h; }
  function rememberTopicHeight(h) {
    var topic = topicNode(h), name = topic && topic.getAttribute && topic.getAttribute('data-topic');
    if (name && h._wbHistoryHeight > 0) lastTopicHeights.set(name, h._wbHistoryHeight);
  }
  function topicVisible(h, snap) {
    if (h._wbRevealNear) return true;
    var topic = topicNode(h);
    if (snap && snap.visible) return !!snap.visible(topic);
    var s = kit.seen && kit.seen(topic);
    if (s) return !!s.visible;
    return true;
  }
  function kickSlices() {
    if (isSlicePaused()) return;
    if (sliceRaf || sliceTimer) return;
    if (!hydrateQueue.length && !progressQueue.length) return;
    var epoch = sliceEpoch;
    function scheduleTimer() {
      sliceRaf = 0;
      if (epoch !== sliceEpoch || isSlicePaused()) return;
      if (typeof window.setTimeout === 'function') {
        sliceTimer = window.setTimeout(function () { sliceTimer = 0; runSlice(epoch); }, 0);
      } else {
        runSlice(epoch);
      }
    }
    if (typeof window.requestAnimationFrame === 'function') sliceRaf = window.requestAnimationFrame(scheduleTimer);
    else scheduleTimer();
  }
  function resetSliceFlagLater(epoch) {
    if (sliceResetTimer || !sliceParseUsed) return;
    if (typeof window.setTimeout === 'function') {
      sliceResetTimer = window.setTimeout(function () {
        sliceResetTimer = 0;
        if (epoch === sliceEpoch && !hydrateQueue.length) sliceParseUsed = false;
      }, 0);
    } else {
      sliceParseUsed = false;
    }
  }
  function runSlice(epoch) {
    if (epoch !== sliceEpoch || isSlicePaused()) return;
    sliceParseUsed = false;
    while (hydrateQueue.length) {
      var job = hydrateQueue.shift();
      if (job.epoch !== sliceEpoch || !job.valid()) { job.resolve(0); continue; }
      sliceParseUsed = true;
      try { job.resolve(job.run()); } catch (e) { job.reject(e); }
      if (hydrateQueue.length || progressQueue.length) kickSlices();
      else resetSliceFlagLater(epoch);
      return;
    }
    if (progressQueue.length) {
      var batch = progressQueue.splice(0, progressQueue.length).filter(function (item) {
        return item.epoch === sliceEpoch && item.h.isConnected !== false && !item.op.done && !item.op.busy;
      });
      if (batch.length) progressBatch(batch);
    }
    if (hydrateQueue.length || progressQueue.length) kickSlices();
  }
  function queueProgress(items) {
    items.forEach(function (item) {
      if (progressQueue.some(function (q) { return q.op === item.op; })) return;
      progressQueue.push({ epoch: sliceEpoch, h: item.h, op: item.op });
    });
    if (progressQueue.length) kickSlices();
  }
  function inProgressQueue(h) {
    return progressQueue.some(function (q) { return q.h === h && q.epoch === sliceEpoch; });
  }
  function resetHistory() {
    sliceEpoch++;
    clearSliceTimers();
    sliceParseUsed = false;
    activeSnap = null;
    hydrateQueue.splice(0, hydrateQueue.length).forEach(function (job) {
      try { job.resolve(0); } catch (e) {}
    });
    progressQueue.length = 0;
    Array.from(sliceWatches).forEach(function (w) { if (kit.unwatch) kit.unwatch(w); });
    sliceWatches.clear();
    lastTopicHeights.clear();
    fetching.clear();
    namesInFlight.clear();
    nameBatch = null;
    unfilled.clear();
    targets.clear();
    resumeHistories.clear();
    resumeFrame = false;
  }
  if (document.addEventListener) {
    document.addEventListener('visibilitychange', function () {
      if (!isSlicePaused()) kickSlices();
    });
  }
  if (typeof MutationObserver === 'function' && document.documentElement) {
    new MutationObserver(function () {
      if (!isSlicePaused()) kickSlices();
    }).observe(document.documentElement, { attributes: true, attributeFilter: ['data-animation-paused'] });
  }
  if (window.addEventListener) {
    window.addEventListener('pagehide', resetHistory);
  }
  var initialOps = null, resumeHistories = new Set(), resumeFrame = false;
  function resume(h) {
    resumeHistories.add(h);
    if (resumeFrame) return;
    resumeFrame = true;
    var epoch = sliceEpoch;
    window.requestAnimationFrame(function () {
      resumeFrame = false;
      if (epoch !== sliceEpoch) { resumeHistories.clear(); return; }
      var histories = Array.from(resumeHistories).filter(function (h) { return h.isConnected !== false; });
      resumeHistories.clear();
      initialOps = [];
      histories.forEach(function (h) {
        h._wbHistoryPending.slice().forEach(function (op) { progress(h, op); });
        if (h._wbHistoryFilling) fill(h);
      });
      var pending = initialOps; initialOps = null;
      progressBatch(pending);
    });
  }
  function progress(h, op) {
    if (initialOps) { initialOps.push({ h: h, op: op }); return; }
    progressBatch([{ h: h, op: op }]);
  }
  function progressBatch(items, inheritedSnap) {
    items = items.filter(function (item) { return !item.op.busy && !item.op.done && item.h.isConnected !== false; });
    if (!items.length) return;
    var snap = inheritedSnap;
    if (!snap && kit.snapshot && items.some(function (item) { return !item.op.loaded; })) snap = kit.snapshot();
    var offscreen = [];
    items = items.filter(function (item) {
      if (item.op.loaded || topicVisible(item.h, snap)) return true;
      offscreen.push(item);
      return false;
    });
    offscreen.forEach(function (item) {
      item.h._wbHistoryPending = item.h._wbHistoryPending.filter(function (p) { return p !== item.op; });
      if (item.h._wbHistoryFilling) { item.h._wbHistoryFilling = false; fillLater(item.h); }
    });
    if (!items.length) return;
    items.forEach(function (item) {
      item.op.busy = true; item.kept = kit.keep(item.h);
      item.touched = new Set(); item.changed = false;
    });
    var deferredRounds = [];
    try {
      var active = items.slice();
      while (active.length) {
        active.forEach(function (item) {
          var op = item.op, rows = item.rows = [], pending = op.row;
          if (pending) rows.push(pending);
          while (rows.length < 32 && op.height < WINDOW_PX) {
            var row = take(op.gap, op.direction);
            if (!row) { if (op.gap && !lazy(op.gap)) item.touched.add(op.gap); break; }
            rows.push(row); item.touched.add(op.gap);
          }
          item.pending = pending;
        });
        // One read phase for revealed batch items.
        active.forEach(function (item) { item.heights = item.rows.map(readyHeight); });
        active = active.filter(function (item) {
          var op = item.op, used = 0, waiting = false;
          while (used < item.rows.length && op.height < WINDOW_PX) {
            var row = item.rows[used], height = item.heights[used++];
            if (row !== item.pending) { item.changed = true; if (op.loaded) loadedRows.add(row); }
            op.row = height === null ? row : null;
            if (height === null) { waiting = true; break; }
            op.height += height;
          }
          // Undo speculative admission in reverse take order.
          var held = op.gap && payload(op.gap), hasMore = !!(held && held.children.length);
          for (var i = item.rows.length - 1; i >= used; i--) {
            if (op.direction === 'up') held.appendChild(item.rows[i]);
            else held.insertBefore(item.rows[i], held.children[0] || null);
          }
          if (waiting) return false;
          if (op.height < WINDOW_PX && item.rows.length && (used < item.rows.length || hasMore)) {
            if (!op.loaded) { deferredRounds.push(item); return false; }
            return true;
          }
          if (op.height < WINDOW_PX && op.fallback) {
            op.gap = op.fallback; op.fallback = null; op.direction = 'up';
            if (!op.loaded) { deferredRounds.push(item); return false; }
            return true;
          }
          op.done = true;
          item.h._wbHistoryPending = item.h._wbHistoryPending.filter(function (p) { return p !== op; });
          if (!op.loaded) {
            if (op.height >= WINDOW_PX || !item.h.querySelector('.history-gap')) item.h._wbHistoryFilling = false;
            else if (item.h._wbHistoryFilling) resume(item.h);
          }
          return false;
        });
      }
    } finally {
      items.forEach(function (item) { item.touched.forEach(refresh); });
      items.forEach(function (item) {
        if (item.op.done && item.h._wbHistoryReserved) {
          var live = item.h.querySelector('.history-live');
          if (live) live.style.minHeight = '';
          item.h._wbHistoryReserved = false;
        }
      });
      items.forEach(function (item) { if (item.changed) admitted(item.h); item.op.busy = false; });
      items.forEach(function (item) { item.kept.apply(); });
      items.forEach(function (item) { if (item.changed && item.op.pin) item.op.pin.apply(); });
      items.forEach(function (item) {
        if (item.op.done && !item.op.loaded && !item.h._wbHistoryFilling && item.h._wbFillWatch && !item.h.querySelector('.history-gap[data-lazy]')) {
          item.h._wbFillWatch = dropWatch(item.h._wbFillWatch);
        }
      });
      if (deferredRounds.length) queueProgress(deferredRounds);
    }
  }
  function load(h, gap, direction, fallback, pinned) {
    if (h._wbHistoryPending.some(function (p) { return p.gap === gap || p.fallback === gap; })) return;
    // An owner load re-arms the fold: it runs only after the card has been
    // in view since this load and then fully left it.
    h._wbHistoryOut = false;
    var op = { gap: gap, direction: direction, fallback: fallback, height: 0, row: null, loaded: true };
    var below = pinned && direction === 'up' && gap.nextElementSibling;
    if (below && below.matches('.timeline-row')) op.pin = kit.pin(below);
    h._wbHistoryPending.push(op);
    progress(h, op);
  }
  // Clone the small control shell, never the potentially huge payload.
  function shell(gap) {
    var copy = gap.cloneNode(false);
    copy.removeAttribute('data-lazy'); copy.removeAttribute('data-loading');
    Array.from(gap.children).forEach(function (n) { copy.appendChild(n.cloneNode(!n.matches('template[data-history-gap]'))); });
    return copy;
  }
  // Split only the inert gap containing a known target. The prefix stays
  // inert; loading starts at the target, not at a distant page boundary.
  function split(gap, row) {
    var held = payload(gap), prefix = shell(gap);
    var before = payload(prefix);
    while (held.children[0] && held.children[0] !== row) before.appendChild(held.children[0]);
    if (before.children.length) { gap.parentElement.insertBefore(prefix, gap); refresh(prefix); }
    refresh(gap);
    return before.children.length ? prefix : null;
  }
  // Lazy history. The served dashboard board leaves gap payloads, earlier
  // panel bodies and capped closed topics out, each marked data-lazy: an
  // empty gap template, an empty .entry-body, an empty deferred topic
  // template. Its host defines window.wbHistoryFetch(query), which resolves
  // to the complete sections [{name, html}] of the topics a "name=..." or
  // "target=..." query names. hydrateWith fills the marked parts in place
  // from them, so every synchronous path here runs unchanged on the result;
  // a section rendered from another revision fills only what still matches.
  function lazy(n) { return !!(n && n.hasAttribute && n.hasAttribute('data-lazy')); }
  function lazyIn(root) { return lazy(root) || !!(root.querySelector && root.querySelector('[data-lazy]')); }
  var fetching = new Map(), fetchFailures = 0;
  // now starts the request in this task (a name batch already waited one
  // microtask for its members); otherwise it starts on the next microtask.
  function fetchTopics(query, now) {
    if (typeof window.wbHistoryFetch !== 'function') return Promise.resolve([]);
    if (!fetching.has(query)) {
      var requestedImages = imageStamp, call = function () { return window.wbHistoryFetch(query); }, started;
      if (now) { try { started = Promise.resolve(call()); } catch (e) { started = Promise.reject(e); } } else started = Promise.resolve().then(call);
      fetching.set(query, started.then(function (topics) {
        fetching.delete(query);
        // Any query (target=, repeated name=, or prefetch) can straddle an
        // image edit. Do not let its old response hydrate after that edit.
        if (requestedImages !== imageStamp) return fetchTopics(query);
        return Array.isArray(topics) ? topics : [];
      }, function () { fetching.delete(query); fetchFailures++; return []; }));
    }
    return fetching.get(query);
  }
  // Name fetches batch: every topic asked within one task joins one request
  // (chunked at the route's 512-name cap), a topic already in flight joins
  // its request, and a topic the host's history cache holds at its current
  // section hash (data-th) and image stamp answers from memory without a
  // request. window.wbHistoryCache, when the host defines it, is
  // {get(name, th, stamp) -> html|undefined, put(name, th, stamp, html)}.
  var nameBatch = null, namesInFlight = new Map();
  function historyStamp() {
    var marker = document.querySelector('template[data-history-images]');
    return marker ? marker.getAttribute('data-history-images') || '' : '';
  }
  function topicHashes() {
    var out = new Map();
    Array.from(document.querySelectorAll('section.topic[data-topic]')).forEach(function (s) {
      var name = s.getAttribute('data-topic'), th = s.getAttribute('data-th');
      if (th && !out.has(name)) out.set(name, th);
    });
    return out;
  }
  function startBatch() {
    var batch = { names: [], hashes: new Map() }, stamp = '';
    batch.promise = Promise.resolve().then(function () {
      if (nameBatch === batch) nameBatch = null;
      stamp = window.wbHistoryCache ? historyStamp() : '';
      var queries = [];
      for (var i = 0; i < batch.names.length; i += 256) queries.push(batch.names.slice(i, i + 256).map(function (n) { return 'name=' + encodeURIComponent(n); }).join('&'));
      return Promise.all(queries.map(function (q) { return fetchTopics(q, true); }));
    }).then(function (all) {
      var topics = [].concat.apply([], all), cache = window.wbHistoryCache;
      batch.names.forEach(function (n) { if (namesInFlight.get(n) === batch.promise) namesInFlight.delete(n); });
      if (cache) topics.forEach(function (t) {
        var th = t && batch.hashes.get(t.name);
        if (th && typeof t.html === 'string') cache.put(t.name, th, stamp, t.html);
      });
      return topics;
    });
    return batch;
  }
  // fetchNames returns {promise, missing}: promise resolves to the named
  // topics found (cached or fetched); missing holds the names a request
  // serves, whose lazy parts show as loading.
  function fetchNames(names) {
    var list = Array.from(new Set((names || []).filter(Boolean)));
    var cache = window.wbHistoryCache, hashes = cache && list.length ? topicHashes() : null, stamp = hashes ? historyStamp() : '';
    var hits = [], missing = new Set(), waits = new Set();
    list.forEach(function (name) {
      var th = hashes && hashes.get(name), html = th ? cache.get(name, th, stamp) : undefined;
      if (typeof html === 'string') { hits.push({ name: name, html: html }); return; }
      missing.add(name);
      var flight = namesInFlight.get(name);
      if (!flight) {
        if (!nameBatch) nameBatch = startBatch();
        nameBatch.names.push(name);
        if (th) nameBatch.hashes.set(name, th);
        flight = nameBatch.promise;
        namesInFlight.set(name, flight);
      }
      waits.add(flight);
    });
    var promise = !waits.size ? Promise.resolve(hits) : Promise.all(Array.from(waits)).then(function (all) {
      var out = hits.slice(), seen = new Set();
      [].concat.apply([], all).forEach(function (t) { if (t && missing.has(t.name) && !seen.has(t.name)) { seen.add(t.name); out.push(t); } });
      return out;
    });
    return { promise: promise, missing: missing };
  }
  // A topic's lazy parts carry data-loading while its request is in flight
  // (page-stream.css), cleared when it lands or fails. Only attributes are
  // written; nothing is measured.
  function loadingParts(section) {
    return Array.from(section.querySelectorAll('.history-gap[data-lazy]')).concat(Array.from(section.querySelectorAll('.entry-body[data-lazy]')));
  }
  function hydrateSections(sections) {
    sections = sections.filter(function (s) { return s && lazyIn(s); });
    if (!sections.length) return Promise.resolve(0);
    var epoch = sliceEpoch, nameOf = function (s) { return s.getAttribute('data-topic') || ''; };
    var req = fetchNames(sections.map(nameOf)), marked = [];
    sections.forEach(function (s) {
      if (req.missing.has(nameOf(s))) marked = marked.concat(loadingParts(s));
      var h = s.querySelector && s.querySelector('.wb-history');
      var live = h && h.querySelector('.history-live');
      var reserved = h && (h._wbHistoryHeight || lastTopicHeights.get(nameOf(s)));
      if (live && reserved > 0 && !h._wbHistoryReserved) {
        live.style.minHeight = reserved + 'px';
        h._wbHistoryReserved = true;
      }
    });
    marked.forEach(function (n) { n.setAttribute('data-loading', '1'); });
    function clearLoading(force) {
      marked.forEach(function (n) { n.removeAttribute('data-loading'); });
      var resetList = [], kept = new Map();
      sections.forEach(function (s) {
        var h = s.querySelector && s.querySelector('.wb-history');
        if (!h || !h._wbHistoryReserved || h.isConnected === false) return;
        if (!force && ((h._wbHistoryPending && h._wbHistoryPending.length) || h._wbHistoryFilling)) return;
        resetList.push(h);
        var scroller = kit.keep(h, { capture: false }).scroller;
        if (!kept.has(scroller)) kept.set(scroller, kit.keep(h));
      });
      resetList.forEach(function (h) {
        var live = h.querySelector('.history-live');
        if (live) live.style.minHeight = '';
        h._wbHistoryReserved = false;
      });
      kept.forEach(function (k) { k.apply(); });
    }
    return req.promise.then(function (topics) {
      if (epoch !== sliceEpoch) { clearLoading(true); return 0; }
      return Promise.all(sections.map(function (s) {
        if (s.isConnected === false || epoch !== sliceEpoch) return 0;
        var name = nameOf(s);
        return hydrateWith(s, topics.filter(function (t) { return t && t.name === name; }));
      })).then(function (counts) {
        clearLoading(false);
        return counts.reduce(function (a, b) { return a + b; }, 0);
      }, function (e) { clearLoading(true); throw e; });
    }, function (e) { clearLoading(true); throw e; });
  }
  function named(list, attr, name) { return Array.from(list).filter(function (n) { return n.getAttribute(attr) === name; }); }
  function fillRoots(roots, full) {
    var filled = 0;
    var lazyGaps = [], lazyBodies = [];
    (roots || []).forEach(function (r) {
      if (!r || r.nodeType !== 1) return;
      if (r.matches && r.matches('.history-gap[data-lazy]')) lazyGaps.push(r);
      else if (r.querySelectorAll) lazyGaps = lazyGaps.concat(Array.from(r.querySelectorAll('.history-gap[data-lazy]')));
      if (r.matches && r.matches('.entry-body[data-lazy]')) lazyBodies.push(r);
      else if (r.querySelectorAll) lazyBodies = lazyBodies.concat(Array.from(r.querySelectorAll('.entry-body[data-lazy]')));
    });
    var fullGaps = Array.from(full.querySelectorAll('.history-gap'));
    var same = lazyGaps.length === fullGaps.length && lazyGaps.every(function (g, i) {
      return ['data-count', 'data-from', 'data-to'].every(function (a) { return g.getAttribute(a) === fullGaps[i].getAttribute(a); });
    });
    if (same) lazyGaps.forEach(function (g, i) {
      var held = payload(g), rows = payload(fullGaps[i]);
      if (!held || !rows) return;
      while (rows.firstChild) held.appendChild(rows.firstChild);
      g.removeAttribute('data-lazy');
      filled++;
    });
    if (lazyBodies.length) {
      var entries = Array.from(full.querySelectorAll('.wb-entry[data-entry]'));
      lazyBodies.forEach(function (body) {
        var entry = body.closest && body.closest('.wb-entry'), id = entry && entry.getAttribute('data-entry');
        var match = id && named(entries, 'data-entry', id)[0], src = match && match.querySelector('.entry-panel > .entry-body');
        if (!src || lazy(src)) return;
        while (src.firstChild) body.appendChild(src.firstChild);
        body.removeAttribute('data-lazy');
        filled++;
      });
    }
    return filled;
  }
  function fillTopic(section, full) { return fillRoots([section], full); }
  function collectTargets(root, name, getDetachedRoots) {
    var scope = root || document;
    var skip = function (s) { return lazyIn(s) && !(getDetachedRoots && s.hasAttribute('data-wb-virtual')); };
    var sections = named(scope.querySelectorAll('section.topic[data-topic]'), 'data-topic', name).filter(skip);
    if (scope.matches && scope.matches('section.topic') && scope.getAttribute('data-topic') === name && skip(scope)) sections.unshift(scope);
    var deferred = named(scope.querySelectorAll('template[data-history-topic][data-lazy]'), 'data-history-topic', name);
    var detached = getDetachedRoots && getDetachedRoots(name);
    return { sections: sections, deferred: deferred, getDetachedRoots: getDetachedRoots, hasDetached: !!(detached && detached.some(lazyIn)) };
  }
  function liveTargets(targets, name) {
    var sections = targets.sections.filter(function (s) { return s.isConnected !== false && lazyIn(s); });
    var deferred = targets.deferred.filter(function (slot) { return slot.isConnected !== false && lazy(slot); });
    var detached = targets.getDetachedRoots && targets.getDetachedRoots(name);
    var needDetached = !!(detached && detached.some(lazyIn));
    if (!sections.length && !deferred.length && !needDetached) return null;
    return { sections: sections, deferred: deferred, detached: needDetached ? detached : null };
  }
  function applyTopicTemplate(t, targets, epoch) {
    if (!t || typeof t.name !== 'string' || typeof t.html !== 'string' || epoch !== sliceEpoch) return 0;
    var live = liveTargets(targets, t.name);
    if (!live) return 0;
    var parsed = document.createElement('template');
    parsed.innerHTML = t.html;
    var full = parsed.content.querySelector('section.topic');
    if (!full) return 0;
    var filled = 0, detached = live.detached;
    live.deferred.forEach(function (slot) {
      slot.content.appendChild(document.importNode(full, true));
      slot.removeAttribute('data-lazy');
      filled++;
    });
    if (live.deferred.length) removeDeferredHosts(live.deferred);
    live.sections.forEach(function (section, i) {
      var source = i < live.sections.length - 1 || (detached && detached.length) ? full.cloneNode(true) : full;
      var n = fillTopic(section, source);
      if (!n) return;
      histories(section).forEach(admitted);
      filled += n;
    });
    if (detached) filled += fillRoots(detached, full);
    return filled;
  }
  function hydrateOneTopic(root, t, getDetachedRoots) {
    if (!t || typeof t.name !== 'string' || typeof t.html !== 'string') return Promise.resolve(0);
    var epoch = sliceEpoch, targets = collectTargets(root, t.name, getDetachedRoots);
    if (!targets.sections.length && !targets.deferred.length && !targets.hasDetached) return Promise.resolve(0);
    var valid = function () { return epoch === sliceEpoch && !!liveTargets(targets, t.name); };
    if (!sliceParseUsed && !hydrateQueue.length && !isSlicePaused()) {
      sliceParseUsed = true;
      var count = applyTopicTemplate(t, targets, epoch);
      resetSliceFlagLater(sliceEpoch);
      return Promise.resolve(count);
    }
    return new Promise(function (resolve, reject) {
      hydrateQueue.push({
        epoch: epoch,
        valid: valid,
        run: function () { return applyTopicTemplate(t, targets, epoch); },
        resolve: resolve,
        reject: reject
      });
      kickSlices();
    });
  }
  function hydrateWith(root, topics, getDetachedRoots) {
    var list = (topics || []).filter(function (t) { return t && typeof t.name === 'string' && typeof t.html === 'string'; });
    if (!list.length) return Promise.resolve(0);
    return Promise.all(list.map(function (t) {
      return hydrateOneTopic(root, t, getDetachedRoots);
    })).then(function (counts) {
      return counts.reduce(function (a, b) { return a + b; }, 0);
    });
  }
  function hydrateTopic(section) { return hydrateSections([section]); }
  // targets holds the lazy loadTarget misses in flight by id, one per root
  // asked (a jump tries every board box). loading(id), asked right after
  // loadTarget returned null, is the promise of those loads (true once the
  // target's topic arrived in some root, null otherwise) and hands the
  // landing to the caller, which then runs its own jump again; unasked, a
  // load lands by itself.
  var targets = new Map();
  function loading(id) {
    var list = targets.get(id);
    if (!list) return null;
    list.forEach(function (t) { t.claimed = true; });
    return Promise.all(list.map(function (t) { return t.promise; })).then(function (r) { return r.some(Boolean) || null; });
  }
  function hydrateTarget(root, id) {
    var epoch = sliceEpoch;
    return fetchTopics('target=' + encodeURIComponent(id)).then(function (topics) {
      return epoch !== sliceEpoch || root.isConnected === false ? 0 : hydrateWith(root, topics);
    });
  }
  // hydrateAll fills every lazy topic under root in one fetch (the command
  // palette's complete entry search).
  function hydrateAll(root, getDetachedRoots) {
    root = root || document;
    var epoch = sliceEpoch, names = new Set();
    Array.from(root.querySelectorAll('section.topic[data-topic]')).forEach(function (t) { if (lazyIn(t)) names.add(t.getAttribute('data-topic')); });
    Array.from(root.querySelectorAll('template[data-history-topic][data-lazy]')).forEach(function (t) { names.add(t.getAttribute('data-history-topic')); });
    if (!names.size) return Promise.resolve(0);
    return fetchNames(Array.from(names)).promise.then(function (topics) {
      return epoch !== sliceEpoch ? 0 : hydrateWith(root, topics, getDetachedRoots);
    });
  }
  // hydrateDetached fetches lazy history for detached topic roots (such as
  // virtualized offscreen topics) through the shared fetchTopics pipeline
  // (deduplicated, image-revision checked, retry-safe). When navigation has
  // reattached a topic to the live DOM before the reply arrives, it routes the
  // reply through live hydrateWith admission (panel state, control binding,
  // frame mounting); otherwise it fills matching detached roots via fillRoots.
  function hydrateDetached(getRoots, names) {
    var epoch = sliceEpoch, list = Array.from(new Set((names || []).filter(Boolean)));
    if (!list.length) return Promise.resolve(0);
    return fetchNames(list).promise.then(function (topics) {
      return epoch !== sliceEpoch ? 0 : hydrateWith(document, topics, getRoots);
    });
  }
  // A lazy board's deterministic file-image stamp changes even when its
  // retained topic sections do not. Refresh only hydrated image frames, not
  // history membership or disclosures; unchanged frames keep their identity.
  var imageStamp = null, imageRefreshing = null, imageRefreshed = null, imageRetry = 0;
  // querySelectorAll does not enter template.content. Retained gaps and
  // hydrated deferred topics (including their gaps) need the same refresh
  // as live rows, without materializing or binding their inert contents.
  function retainedImageNodes(root, selector) {
    var nodes = Array.from(root.querySelectorAll(selector));
    root.querySelectorAll('template[data-history-gap], template[data-history-topic]').forEach(function (t) {
      nodes = nodes.concat(retainedImageNodes(t.content, selector));
    });
    return nodes;
  }
  function refreshImageTopics(root) {
    var sections = retainedImageNodes(root, 'section.topic[data-topic]').filter(function (s) { return retainedImageNodes(s, '.doc-frame[data-relay], img[src]').length > 0; });
    var names = Array.from(new Set(sections.map(function (s) { return s.getAttribute('data-topic'); })));
    var queries = [];
    for (var i = 0; i < names.length; i += 256) queries.push(names.slice(i, i + 256).map(function (n) { return 'name=' + encodeURIComponent(n); }).join('&'));
    return Promise.all(queries.map(fetchTopics)).then(function (all) {
      [].concat.apply([], all).forEach(function (t) {
        if (!t || typeof t.name !== 'string' || typeof t.html !== 'string') return;
        var parsed = document.createElement('template'); parsed.innerHTML = t.html;
        var full = parsed.content.querySelector('section.topic');
        if (!full) return;
        var frames = retainedImageNodes(full, '.doc-frame[data-doc-key]'), images = new Map();
        function imagePath(src) { return /^\/s\/[^/?]+\/image\?path=/.test(src || '') ? src.replace(/&v=[0-9a-z.]+$/, '') : ''; }
        retainedImageNodes(full, 'img[src]').forEach(function (img) {
          var src = img.getAttribute('src'), path = imagePath(src);
          if (path) images.set(path, src);
        });
        // Resolve destinations again: a deferred topic may have materialized
        // (or disappeared) while the fetch was in flight. Its inert section
        // has isConnected=false even while its owning template is retained.
        retainedImageNodes(root, 'section.topic[data-topic]').filter(function (s) { return s.getAttribute('data-topic') === t.name; }).forEach(function (s) {
          var changed = false, kept = s.isConnected !== false ? kit.keep(s) : null;
          retainedImageNodes(s, '.doc-frame[data-relay]').forEach(function (old) {
            var fresh = frames.find(function (f) { return f.getAttribute('data-doc-key') === old.getAttribute('data-doc-key'); });
            if (!fresh || fresh.getAttribute('data-srcdoc') === old.getAttribute('data-srcdoc') && fresh.getAttribute('data-relay') === old.getAttribute('data-relay')) return;
            var copy = fresh.cloneNode(true);
            copy.style.height = old.style.height; copy.wbKeep = true;
            old.parentNode.insertBefore(copy, old); old.remove(); changed = true;
          });
          // Item/history images outside body frames keep their node and
          // disclosures; only their file-version URL changes.
          retainedImageNodes(s, 'img[src]').forEach(function (img) {
            var src = img.getAttribute('src'), fresh = images.get(imagePath(src));
            if (fresh && fresh !== src) { img.setAttribute('src', fresh); changed = true; }
          });
          if (changed && kept) admitted(s);
          if (kept) kept.apply();
        });
      });
    });
  }
  function refreshImages(root) {
    root = root || document;
    var marker = root.querySelector('template[data-history-images]'), stamp = marker && marker.getAttribute('data-history-images');
    if (stamp === null || stamp === imageRefreshed) return imageRefreshing || Promise.resolve();
    if (imageStamp === null) { imageStamp = imageRefreshed = stamp; return Promise.resolve(); }
    imageStamp = stamp;
    // Serialize refreshes: if another edit arrives during a fetch, run once
    // more after it settles rather than joining an older name= response.
    if (imageRefreshing) return imageRefreshing;
    function update() {
      var requested = imageStamp, failures = fetchFailures;
      return refreshImageTopics(root).then(function () {
        if (fetchFailures !== failures) {
          if (!imageRetry) imageRetry = window.setTimeout(function () { imageRetry = 0; refreshImages(root); }, 2000);
          return;
        }
        if (imageStamp !== requested) return update();
        imageRefreshed = requested;
      });
    }
    imageRefreshing = update().then(function () { imageRefreshing = null; });
    return imageRefreshing;
  }
  // unfilled holds, by history key, the snapshot a rehydrate is still
  // fetching for: a capture taken meanwhile (another update) merges it, so
  // rows the reader had loaded survive a second swap before the fill.
  var unfilled = new Map();
  function rehydrate(root, saved) {
    var scope = root || document, epoch = sliceEpoch;
    unfilled.set(saved.key, saved);
    fetchNames([saved.key]).promise.then(function (topics) {
      if (unfilled.get(saved.key) === saved) unfilled.delete(saved.key);
      if (epoch !== sliceEpoch || scope.isConnected === false) return;
      // The first restore already ran this snapshot's pending loads.
      Promise.resolve(hydrateWith(scope, topics)).then(function (filled) {
        if (filled && epoch === sliceEpoch && scope.isConnected !== false) restore(scope, [Object.assign({}, saved, { pending: [] })]);
      });
    });
  }
  function carried(record, h) {
    var prev = unfilled.get(record.key);
    if (!prev || !h.querySelector('.history-gap[data-lazy]')) return record;
    var union = function (a, b) { return Array.from(new Set((a || []).concat(b || []))); };
    var folds = new Map(prev.folds || []);
    (record.folds || []).forEach(function (f) { folds.set(f[0], f[1]); });
    return Object.assign({}, record, { shown: record.shown || prev.shown, rows: union(prev.rows, record.rows), entries: union(prev.entries, record.entries),
      loaded: union(prev.loaded, record.loaded), folds: Array.from(folds) });
  }
  // An earlier panel version's body arrives with its topic when its fold
  // opens, by the reader or a restored fold; its frame mounts on arrival
  // (admitted's wbhistoryload).
  document.addEventListener('toggle', function (e) {
    var d = e.target;
    if (!d || d.tagName !== 'DETAILS' || !d.open || !d.querySelector(':scope > .entry-body[data-lazy]')) return;
    hydrateTopic(d.closest('section.topic'));
  }, true);
