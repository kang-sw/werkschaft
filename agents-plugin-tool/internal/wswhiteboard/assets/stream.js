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
      return !f.classList.contains('mockup-frame') && !parseFloat(f.style.height);
    })) return null;
    var height = row.getBoundingClientRect().height;
    if (height > 0) return height;
    // A laid-out row whose content is all hidden (display:none inside) still
    // has a box: it is ready at zero height and must not block the window.
    // Only a row with no box (a host not laid out yet) waits for a resize.
    return row.getClientRects && row.getClientRects().length ? 0 : null;
  }
  // Session-scoped slice state (helpers live in stream-navigation.js).
  var historyEpoch = 0, sliceHandles = new Set(), pausedSlices = [], activeWatches = new Set();
  var lastHeights = new Map(), initialOps = null, initialSnap = null;
  var resumeHistories = new Set(), resumeActions = [], resumeFrame = false, resumeEpoch = 0, resumeRafId = 0;
  // Initial histories share rounds: only revealed topics take rows, one round
  // forces at most one layout, and initial WINDOW_PX fills yield between
  // rounds over session-scoped slices. Exact whole-row windows, explicit user
  // loads, and unknown-height waits remain unchanged.
  // Hydration promises and visibility observers only enqueue work. Geometry
  // resumes in a later frame, sharing the round across all revealed histories.
  // Action promises settle on reset too, so a navigation waiter cannot hang.
  function resume(h, action) {
    var result;
    if (action) result = new Promise(function (resolve, reject) { resumeActions.push({ h: h, run: action, resolve: resolve, reject: reject }); });
    else if (h) resumeHistories.add(h);
    if (resumeFrame || pagePaused()) return result;
    resumeFrame = true;
    resumeEpoch = historyEpoch;
    var epoch = resumeEpoch;
    resumeRafId = window.requestAnimationFrame(function () {
      if (epoch !== historyEpoch) return;
      resumeRafId = 0;
      resumeFrame = false;
      if (pagePaused()) return;
      var list = Array.from(resumeHistories).filter(function (h) { return h.isConnected !== false; });
      var actions = resumeActions.splice(0);
      resumeHistories.clear();
      actions.forEach(function (item) {
        try { item.resolve(item.h.isConnected === false ? null : item.run()); }
        catch (e) { item.reject(e); }
      });
      initialOps = [];
      initialSnap = kit.snapshot ? kit.snapshot() : null;
      list.forEach(function (h) {
        h._wbHistoryPending.slice().forEach(function (op) { progress(h, op); });
        if (h._wbHistoryFilling) fill(h);
      });
      var pending = initialOps; initialOps = null; initialSnap = null;
      progressBatch(pending);
      list.forEach(function (h) {
        if (!h._wbHistoryPending.length && !h._wbHistoryFilling && !h.querySelector('.history-gap[data-lazy]')) {
          h._wbFillPending = false;
          clearPlaceholder(h, false);
        }
      });
    });
    return result;
  }
  function progress(h, op) {
    if (initialOps) { initialOps.push({ h: h, op: op }); return; }
    progressBatch([{ h: h, op: op }]);
  }
  function progressBatch(items) {
    items = (items || []).filter(function (item) { return item && item.h && item.op && !item.op.busy && !item.op.done && item.h.isConnected !== false; });
    if (!items.length) return;
    var needsSnap = items.some(function (item) { return !item.op.loaded; });
    var snap = needsSnap && kit.snapshot ? kit.snapshot() : null;
    var runnable = [];
    items.forEach(function (item) {
      if (!item.op.loaded && !topicVisible(item.h, snap)) {
        item.h._wbHistoryPending = item.h._wbHistoryPending.filter(function (p) { return p !== item.op; });
        item.h._wbHistoryFilling = true;
        fillLater(item.h);
        return;
      }
      runnable.push(item);
    });
    if (!runnable.length) return;
    // Own scrollers together before any keep() reads so overflow-anchor writes
    // never interleave with reading-line measurements.
    var scrollers = new Set();
    runnable.forEach(function (item) {
      item.scroller = snap && snap.scroller ? snap.scroller(item.h) : kit.keep(item.h, { capture: false }).scroller;
      if (item.scroller) scrollers.add(item.scroller);
    });
    if (kit.own && scrollers.size) kit.own(Array.from(scrollers));
    runnable.forEach(function (item) {
      item.op.busy = true;
      item.kept = kit.keep(item.h, item.scroller ? { scroller: item.scroller } : undefined);
      item.touched = new Set(); item.changed = false; item.addedHeight = 0;
    });
    var nextSlice = [];
    try {
      var active = runnable.slice();
      while (active.length) {
        active.forEach(function (item) {
          var op = item.op, rows = item.rows = [], pending = op.row;
          if (pending) rows.push(pending);
          while (rows.length < 32 && op.height < WINDOW_PX) {
            var row = take(op.gap, op.direction);
            if (!row) break;
            rows.push(row); item.touched.add(op.gap);
          }
          item.pending = pending;
        });
        // One read phase for the entire revealed batch: at most one layout per round.
        active.forEach(function (item) { item.heights = item.rows.map(readyHeight); });
        active = active.filter(function (item) {
          var op = item.op, used = 0, waiting = false;
          while (used < item.rows.length && op.height < WINDOW_PX) {
            var row = item.rows[used], height = item.heights[used++];
            if (row !== item.pending) { item.changed = true; if (op.loaded) loadedRows.add(row); }
            op.row = height === null ? row : null;
            if (height === null) { waiting = true; break; }
            op.height += height;
            item.addedHeight += height;
          }
          // Undo speculative admission in reverse take order.
          var held = op.gap && payload(op.gap);
          for (var i = item.rows.length - 1; i >= used; i--) {
            if (op.direction === 'up') held.appendChild(item.rows[i]);
            else held.insertBefore(item.rows[i], held.children[0] || null);
          }
          if (waiting) return false;
          var hasMore = !!(held && held.children.length);
          if (op.height < WINDOW_PX && hasMore) {
            if (op.loaded) return true;
            nextSlice.push({ h: item.h, op: op });
            return false;
          }
          if (op.height < WINDOW_PX && op.fallback) {
            op.gap = op.fallback; op.fallback = null; op.direction = 'up';
            if (op.loaded) return true;
            nextSlice.push({ h: item.h, op: op });
            return false;
          }
          op.done = true;
          item.h._wbHistoryPending = item.h._wbHistoryPending.filter(function (p) { return p !== op; });
          if (!op.loaded || item.h._wbHistoryFilling) {
            if (op.height >= WINDOW_PX) {
              item.h._wbHistoryFilling = false;
            } else if (item.h._wbHistoryFilling) {
              var moreGaps = item.h.querySelectorAll && Array.from(item.h.querySelectorAll('.history-gap')).some(function (g) { return g !== op.gap; });
              if (moreGaps) resume(item.h);
              else item.h._wbHistoryFilling = false;
            }
          }
          return false;
        });
      }
    } finally {
      runnable.forEach(function (item) { item.touched.forEach(refresh); });
      runnable.forEach(function (item) {
        if (item.changed && item.addedHeight > 0) {
          item.h._wbHistoryHeight = (item.h._wbHistoryHeight || 0) + item.addedHeight;
          recordLastHeight(item.h, Math.max(item.h._wbHistoryHeight, item.op.height || 0));
        }
        if (item.op.done && !item.h._wbHistoryPending.length && !item.h._wbHistoryFilling) {
          item.h._wbFillPending = false;
          clearPlaceholder(item.h, true);
        }
        if (item.changed) admitted(item.h);
        item.op.busy = false;
      });
      runnable.forEach(function (item) { item.kept.apply(); });
      runnable.forEach(function (item) { if (item.changed && item.op.pin) item.op.pin.apply(); });
      if (nextSlice.length) {
        var queued = nextSlice.slice();
        scheduleSlice(function () { progressBatch(queued); });
      }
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
  // (page-stream.css), cleared when its own hydration slice lands or fails.
  function loadingParts(section) {
    var gaps = Array.from(section.querySelectorAll('.history-gap[data-lazy]'));
    gaps.forEach(function (gap) {
      var info = gap.querySelector('.gap-info');
      if (!info || info.querySelector('.ws-spin-blocks')) return;
      var sp = document.createElement('span');
      sp.className = 'ws-spin-blocks';
      sp.setAttribute('aria-hidden', 'true');
      for (var i = 0; i < 3; i++) sp.appendChild(document.createElement('i'));
      info.appendChild(sp);
    });
    return gaps.concat(Array.from(section.querySelectorAll('.entry-body[data-lazy]')));
  }
  function hydrateSections(sections) {
    sections = sections.filter(function (s) { return s && lazyIn(s); });
    if (!sections.length) return Promise.resolve(0);
    var epoch = historyEpoch;
    var nameOf = function (s) { return s.getAttribute('data-topic') || ''; };
    var req = fetchNames(sections.map(nameOf)), bySection = new Map();
    sections.forEach(function (s) {
      var parts = req.missing.has(nameOf(s)) ? loadingParts(s) : [];
      parts.forEach(function (n) { n.setAttribute('data-loading', '1'); });
      if (req.missing.has(nameOf(s)) && s.querySelector && s.querySelector('.history-gap[data-lazy]')) {
        histories(s).forEach(mountPlaceholder);
      }
      bySection.set(s, parts);
    });
    function finishSection(s, keepPlaceholder) {
      var parts = bySection.get(s) || [];
      parts.forEach(function (n) { n.removeAttribute('data-loading'); });
      if (!keepPlaceholder) {
        histories(s).forEach(function (h) {
          if (!h._wbFillPending) clearPlaceholder(h, false);
        });
      }
    }
    function clearAll() { sections.forEach(function (s) { finishSection(s, false); }); }
    return req.promise.then(function (topics) {
      if (epoch !== historyEpoch) { clearAll(); return 0; }
      var byName = new Map();
      (topics || []).forEach(function (t) { if (t && typeof t.name === 'string') byName.set(t.name, t); });
      var jobs = [];
      sections.forEach(function (s) {
        if (s.isConnected === false) { finishSection(s, false); return; }
        var t = byName.get(nameOf(s));
        if (!t) { finishSection(s, false); return; }
        jobs.push({ section: s, topic: t });
      });
      if (!jobs.length) return 0;
      var total = 0, remaining = jobs.length;
      return new Promise(function (resolve) {
        jobs.forEach(function (entry) {
          enqueueHydrate(entry.section, [entry.topic], null, function (_t, n, cancelled) {
            total += n;
            var hold = !cancelled && n > 0 && histories(entry.section).some(function (h) { return !!h._wbFillPending; });
            finishSection(entry.section, hold);
            if (--remaining === 0) resolve(total);
          });
        });
      });
    }, function (e) { clearAll(); throw e; });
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
  function deferredTemplates(root, lazyOnly, name) {
    if (!root) return [];
    var sel = lazyOnly ? 'template[data-history-topic][data-lazy]' : 'template[data-history-topic]';
    var list = root.querySelectorAll ? Array.from(root.querySelectorAll(sel)) : [];
    if (root.matches && root.matches(sel)) list.unshift(root);
    return name ? named(list, 'data-history-topic', name) : list;
  }
  function topicNeedsHydrate(root, name, getDetachedRoots) {
    if (!root || root.isConnected === false || !name) return false;
    var sections = root.querySelectorAll ? named(root.querySelectorAll('section.topic[data-topic]'), 'data-topic', name) : [];
    if (root.matches && root.matches('section.topic') && root.getAttribute('data-topic') === name) sections.unshift(root);
    sections = sections.filter(function (s) { return lazyIn(s) && !(getDetachedRoots && s.hasAttribute('data-wb-virtual')); });
    if (sections.length) return true;
    if (deferredTemplates(root, true, name).length) return true;
    var detached = getDetachedRoots && getDetachedRoots(name);
    return !!(detached && detached.some(lazyIn));
  }
  function hydrateOne(root, t, getDetachedRoots) {
    if (!t || typeof t.name !== 'string' || typeof t.html !== 'string') return 0;
    if (!root || root.isConnected === false) return 0;
    var sections = root.querySelectorAll ? named(root.querySelectorAll('section.topic[data-topic]'), 'data-topic', t.name) : [];
    if (root.matches && root.matches('section.topic') && root.getAttribute('data-topic') === t.name) sections.unshift(root);
    sections = sections.filter(function (s) { return lazyIn(s) && !(getDetachedRoots && s.hasAttribute('data-wb-virtual')); });
    var detached = getDetachedRoots && getDetachedRoots(t.name);
    var hasDetached = !!(detached && detached.some(lazyIn));
    var deferred = deferredTemplates(root, true, t.name);
    if (!sections.length && !deferred.length && !hasDetached) return 0;
    var parsed = document.createElement('template');
    parsed.innerHTML = t.html;
    var full = parsed.content.querySelector('section.topic');
    if (!full) return 0;
    var filled = 0;
    deferred.forEach(function (slot) {
      var imported = document.importNode ? document.importNode(full, true) : full.cloneNode(true);
      slot.content.appendChild(imported);
      slot.removeAttribute('data-lazy');
      filled++;
    });
    sections.forEach(function (section, i) {
      var source = i < sections.length - 1 || hasDetached ? full.cloneNode(true) : full;
      var n = fillTopic(section, source);
      if (!n) return;
      histories(section).forEach(admitted);
      filled += n;
    });
    if (hasDetached) filled += fillRoots(detached, full);
    return filled;
  }
  function hydrateWith(root, topics, getDetachedRoots) {
    var filled = 0;
    (topics || []).forEach(function (t) { filled += hydrateOne(root, t, getDetachedRoots); });
    return filled;
  }
  // Shared topic-parse queue: spreads hydrateWith template parses over
  // session-scoped slices with at most one full-topic parse per slice.
  var hydrateQueue = [], hydrateScheduled = '', hydrateSliceHandle = null;
  function runHydrateSlice() {
    hydrateScheduled = '';
    hydrateSliceHandle = null;
    while (hydrateQueue.length) {
      var job = hydrateQueue.shift();
      if (job.epoch !== historyEpoch) {
        if (job.onDone) job.onDone(0, true);
        continue;
      }
      if (!topicNeedsHydrate(job.root, job.topic && job.topic.name, job.getDetachedRoots)) {
        if (job.onDone) job.onDone(0, false);
        continue;
      }
      var n = hydrateOne(job.root, job.topic, job.getDetachedRoots);
      if (job.onDone) job.onDone(n, false);
      break;
    }
    if (hydrateQueue.length) {
      hydrateScheduled = 'slice';
      hydrateSliceHandle = scheduleSlice(runHydrateSlice);
    }
  }
  function enqueueHydrate(root, topics, getDetachedRoots, onEachDone) {
    var list = (topics || []).filter(function (t) { return t && typeof t.name === 'string' && typeof t.html === 'string'; });
    if (!list.length) return Promise.resolve(0);
    var epoch = historyEpoch, remaining = list.length, total = 0;
    return new Promise(function (resolve) {
      list.forEach(function (t) {
        hydrateQueue.push({
          epoch: epoch,
          root: root,
          topic: t,
          getDetachedRoots: getDetachedRoots,
          onDone: function (n, cancelled) {
            total += n;
            if (onEachDone) onEachDone(t, n, cancelled);
            if (--remaining === 0) resolve(total);
          }
        });
      });
      if (!hydrateScheduled) {
        hydrateScheduled = 'slice';
        hydrateSliceHandle = scheduleSlice(runHydrateSlice);
      }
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
    var epoch = historyEpoch;
    return fetchTopics('target=' + encodeURIComponent(id)).then(function (topics) {
      if (epoch !== historyEpoch || root.isConnected === false) return 0;
      return enqueueHydrate(root, topics);
    });
  }
  // hydrateAll fills every lazy topic under root in one fetch (the command
  // palette's complete entry search), parsing at most one topic per slice.
  function hydrateAll(root, getDetachedRoots) {
    root = root || document;
    var epoch = historyEpoch, names = new Set();
    Array.from(root.querySelectorAll('section.topic[data-topic]')).forEach(function (t) { if (lazyIn(t)) names.add(t.getAttribute('data-topic')); });
    deferredTemplates(root, true).forEach(function (t) { names.add(t.getAttribute('data-history-topic')); });
    if (!names.size) return Promise.resolve(0);
    return fetchNames(Array.from(names)).promise.then(function (topics) {
      if (epoch !== historyEpoch) return 0;
      return enqueueHydrate(root, topics, getDetachedRoots);
    });
  }
  // hydrateDetached fetches lazy history for detached topic roots (such as
  // virtualized offscreen topics) through the shared fetchTopics pipeline
  // (deduplicated, image-revision checked, retry-safe). When navigation has
  // reattached a topic to the live DOM before the reply arrives, it routes the
  // reply through live hydrateWith admission (panel state, control binding,
  // frame mounting); otherwise it fills matching detached roots via fillRoots.
  function hydrateDetached(getRoots, names) {
    var epoch = historyEpoch, list = Array.from(new Set((names || []).filter(Boolean)));
    if (!list.length) return Promise.resolve(0);
    return fetchNames(list).promise.then(function (topics) {
      if (epoch !== historyEpoch) return 0;
      return enqueueHydrate(document, topics, getRoots);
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
    fetchNames([saved.key]).promise.then(function (topics) {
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
    if (!d || d.tagName !== 'DETAILS' || !d.open) return;
    if (Array.from(d.children || []).some(function (n) { return n.matches && n.matches('.entry-body[data-lazy]'); })) hydrateTopic(d.closest('section.topic'));
    var deferred = deferredTemplates(d, true);
    if (deferred.length) {
      var sum = Array.from(d.children || []).find(function (n) { return n.tagName === 'SUMMARY'; });
      [sum, d].forEach(function (host) {
        if (host && host._wbDeferredWatch) { dropWatch(host._wbDeferredWatch); host._wbDeferredWatch = null; }
        if (host && host._wbDeferredTpls) host._wbDeferredTpls.clear();
      });
      var seen = kit.seen && ((sum && (kit.seen(sum, '800px') || kit.seen(sum))) || kit.seen(d, '800px') || kit.seen(d));
      if (!seen || seen.visible) hydrateDeferredTpls(deferred, d);
      else watchDeferred(d);
    }
  }, true);
