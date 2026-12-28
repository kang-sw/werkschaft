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
  function hydrateSections(sections, opt) {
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
          }, opt);
        });
      });
    }, function (e) { clearAll(); throw e; });
  }
  function named(list, attr, name) { return Array.from(list).filter(function (n) { return n.getAttribute(attr) === name; }); }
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
    // Palette search is explicit owner input, including cached history.
    histories(root).forEach(function (h) {
      var batch = rollBatch(), changed = 0;
      rollingRows(h).filter(isSpacer).forEach(function (n) { changed += restoreTokens(h, n, null, batch).length; });
      flushBatch(batch);
      rollingAccount(h);
      if (changed) admitted(h, true);
    });
    var epoch = historyEpoch, names = new Set();
    Array.from(root.querySelectorAll('section.topic[data-topic]')).forEach(function (t) { if (lazyIn(t)) names.add(t.getAttribute('data-topic')); });
    deferredPending(root).forEach(function (t) { names.add(t.getAttribute('data-history-topic')); });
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
  function carried(record, h) {
    var prev = unfilled.get(record.key);
    if (!prev || !h.querySelector('.history-gap[data-lazy]')) return record;
    var union = function (a, b) { return Array.from(new Set((a || []).concat(b || []))); };
    var folds = new Map(prev.folds || []);
    (record.folds || []).forEach(function (f) { folds.set(f[0], f[1]); });
    var have = new Set(record.rows || []);
    (record.evicted || []).forEach(function (n) { have.add(n.key); });
    return Object.assign({}, record, { shown: record.shown || prev.shown, rows: union(prev.rows, record.rows), entries: union(prev.entries, record.entries),
      entryCount: Math.max(prev.entryCount || 0, record.entryCount),
      loaded: union(prev.loaded, record.loaded), order: union(prev.order, record.order), evicted: (record.evicted || []).concat((prev.evicted || []).filter(function (r) {
        return !have.has(r.key);
      })), folds: Array.from(folds) });
  }
  document.addEventListener('compositionstart', function (e) { composingRow = e.target; queueProtection(e.target); });
  document.addEventListener('compositionend', function (e) { var was = composingRow; composingRow = null; queueProtection(e && e.target, was); });
  ['focusin', 'focusout', 'selectionchange', 'input', 'change'].forEach(function (type) {
    document.addEventListener(type, function (e) { queueProtection(e && e.target); }, true);
  });
  // A disclosure toggle changes row height and content: a full pass for its host.
  document.addEventListener('toggle', function (e) {
    var h = historyHostOf(e && e.target), rec = h && rollingHosts.get(h), row = rec && rowOf(e.target);
    if (row) rec.dirty.add(row);
    if (h) queueRolling(h);
  }, true);
  window.addEventListener('resize', function () { histories(document).forEach(function (h) { queueRolling(h); }); }, { passive: true });
  if (rowLedger) rowLedger.onExhaustionChange(function () {
    if (!autoHistory()) return;
    histories(document).forEach(function (h) { if (h._wbHistoryFilling || (h._wbHistoryPending || []).length) resume(h); queueRolling(h); });
  });
  // An earlier panel version's body arrives with its topic when its fold
  // opens, by the reader or a restored fold; its frame mounts on arrival
  // (admitted's wbhistoryload).
  document.addEventListener('toggle', function (e) {
    var d = e.target;
    if (!d || !(d.tagName === 'DETAILS' || d.matches && d.matches('div.entry-panel')) || !isPanelOpen(d)) return;
    var body = Array.from(d.children || []).find(function (n) { return n.matches && n.matches('.entry-body[data-lazy]'); });
    // A palette seek opened this panel after settling its own body read; only
    // an eligible click may load the whole topic (seekPalette).
    var sought = d._wbSeekOpen;
    d._wbSeekOpen = false;
    if (body && !entryLoad(body) && !sought) hydrateTopic(d.closest('section.topic'));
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
