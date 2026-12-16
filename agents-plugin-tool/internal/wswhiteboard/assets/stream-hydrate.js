// Resumable history admission and topic hydration, inside the stream IIFE.
  // Exhaustion removes the shell while its last admitted row may await height.
  // Fold/merge removals still cancel the operation.
  function historyOpLive(h, op) {
    if (!op.done && (h._wbHistoryPending || []).indexOf(op) >= 0 &&
        op.gap && ((op.gap.isConnected && op.gap.parentElement) ||
          (op.gap._wbHistoryExhausted && op.row && op.row.isConnected && h.contains(op.row)))) return true;
    op.done = true;
    h._wbHistoryPending = (h._wbHistoryPending || []).filter(function (p) { return p !== op; });
    if (op.pin) { op.pin.end(); op.pin = null; }
    op.row = null;
    return false;
  }
  function continueHistoryFill(items) {
    // An owner watchdog must never pull automatic work into a hidden task.
    var automatic = items.filter(function (item) { return !ownerLoad(item.op); });
    if (automatic.length) scheduleSlice(function () { progressBatch(automatic); }, { label: 'wb-history:fill-loaded' });
    var epoch = historyEpoch, pending = items.filter(function (item) { return ownerLoad(item.op); });
    if (!pending.length) return;
    function run() {
      if (!pending || epoch !== historyEpoch) return;
      var list = pending; pending = null;
      progressBatch(list);
    }
    // Race the visible slice against the existing owner-input watchdog.
    // Only one wins; a parked frame cannot strand an explicit navigation.
    if (pagePaused()) { Promise.resolve().then(run); return; }
    var handle = scheduleSlice(run, { label: 'wb-history:fill-loaded' });
    window.setTimeout(function () { if (pending) { cancelSlice(handle); run(); } }, 0);
  }
  function fillBatch(list) {
    var plans = [], rows = [], items = [], resumeFolds = false;
    // Closed heights are lower bounds: the expanded cut cannot lie above
    // the last row discovered here. Cache hits need no disclosure writes.
    (list || []).forEach(function (h) {
      if (h._wbHistoryPending.length || !autoHistory()) return;
      if (!measureAvailable()) { h._wbHistoryFilling = true; resume(h); return; }
      var live = h.querySelector('.history-live');
      if (!live) return;
      if (!topicVisible(h, initialSnap)) {
        h._wbHistoryFilling = true;
        fillLater(h);
        return;
      }
      var kids = Array.from(live.children), heights = new Map(), lower = 0;
      // A slow closed probe can consume a whole frame. Keep just this fill's
      // lower bounds across yields so even a long plain tail makes progress.
      var bounds = h._wbFillBounds || new WeakMap();
      h._wbFillBounds = null;
      for (var j = kids.length - 1; j >= 0 && lower < WINDOW_PX; j--) {
        var row = kids[j];
        if (row.matches('.history-gap')) break;
        if (!row.matches('.timeline-row')) continue;
        var k = row._wbFoldKey = foldKey(row), c = row._wbFullH;
        var exact = !k || foldFresh(c, k);
        var height, prior = bounds.get(row);
        if (k && exact) height = c.h;
        else if (foldFresh(prior, k)) {
          height = prior.h;
          if (k) resumeFolds = true;
        } else {
          // Finish interrupted disclosures before probing another closed
          // tail. Otherwise a slow discovery pass can starve expansion.
          if (resumeFolds || !beginMeasure()) break;
          height = readyHeight(row);
          if (height !== null) bounds.set(row, { k: k, e: foldEpoch, h: height });
        }
        if (exact || height === null) heights.set(row, height);
        else {
          if (rows.length >= MEASURE_BUDGET) break;
          rows.push({ row: row, heights: heights });
        }
        if (height === null) break;
        lower += height;
      }
      plans.push({ h: h, kids: kids, heights: heights, bounds: bounds });
    });
    var measured = [];
    try {
      foldOpen(rows.map(function (item) { return item.row; }), measured, false);
      for (var i = 0; i < rows.length && beginMeasure(); i++) {
        var item = rows[i];
        item.heights.set(item.row, fullHeight(item.row));
      }
    } finally { foldShut(measured); }
    plans.forEach(function (plan) {
      var h = plan.h, kids = plan.kids, heights = plan.heights, acc = 0;
      for (var i = kids.length - 1; i >= 0; i--) {
        var n = kids[i];
        if (n.matches('.history-gap')) {
          if (acc >= WINDOW_PX) break;
          // The window resumes past lazy history once its topic, near the
          // view, has fetched it (a bounded host: one range page, rangeFill).
          if (lazy(n)) { if (bounded()) { rangeFill(h, n); return; } fillLater(h); break; }
          var op = { gap: n, direction: 'up', fallback: null, height: acc, row: null };
          h._wbHistoryPending.push(op);
          items.push({ h: h, op: op });
          return;
        }
        if (n.matches('.timeline-row')) {
          if (!heights.has(n)) {
            h._wbFillBounds = plan.bounds;
            h._wbHistoryFilling = true;
            resume(h);
            return;
          }
          var height = heights.get(n);
          if (height === null) {
            // Frame sizing still resumes on resize, but fetched content is readable.
            // Keep the reservation until that sizing pass can preserve the anchor.
            if (!h._wbHistoryPending.length && !h.querySelector('.history-gap[data-lazy]')) {
              h._wbFillPending = false;
              clearPlaceholder(h, false, true);
            }
            return;
          }
          acc += height;
          if (acc >= WINDOW_PX) break;
        }
      }
      h._wbHistoryFilling = false;
      if (acc > 0 && !h.querySelector('.history-gap[data-lazy]')) recordLastHeight(h, Math.max(h._wbHistoryHeight || 0, acc));
      if (!h._wbHistoryPending.length && !h.querySelector('.history-gap[data-lazy]')) {
        h._wbFillPending = false;
        clearPlaceholder(h, false);
      }
    });
    if (initialOps) Array.prototype.push.apply(initialOps, items);
    else progressBatch(items);
  }
  // Each active slice moves at most 32 child nodes. Discovery and the single
  // topic parse stay separate from live admission/geometry.
  function drainHydrateWork(work, budget) {
    work.left = budget;
    while (work.length && work.left > 0) {
      work.left--;
      var more = work[0]();
      if (Array.isArray(more)) work.splice.apply(work, [0, 1].concat(more));
      else if (more === false) break;
      else work.shift();
    }
    return !work.length;
  }
  function hydrateMove(work, src, dst, finish, valid) {
    var staging = document.createElement('template').content;
    return function () {
      if (!valid()) return true;
      while (src.firstChild && work.left > 0) {
        staging.appendChild(src.firstChild); work.left--;
      }
      if (src.firstChild) return false;
      dst.appendChild(staging);
      finish();
      return true;
    };
  }
  // Reconciled ranges use the same cursor/ownership rules as rangeFillGap,
  // but keep their payload inert until every bounded transfer has finished.
  function hydrateRangeGap(work, gap, full, valid) {
    var state = rangeIdentity(gap), staging = document.createElement('template').content, rows, index = 0;
    return function () {
      if (!valid() || rangeIdentity(gap) !== state) return true;
      var held = payload(gap), h = gap.closest('.wb-history') || gap.parentElement;
      if (!held || !h) return true;
      if (!rows) {
        var after = rangeCursor(gap, 'data-after'), before = rangeCursor(gap, 'data-before');
        if (after < 0 || before <= after && !(after === 0 && before === 0)) return true;
        var result = rangeRows(h, rangeSource(full, h), after, before);
        rows = result.rows;
        if (!rows) rangeWarn(h, gap, result.reason);
        if (!rows || !rows.length) return true;
      }
      while (index < rows.length && work.left > 0) {
        var row = rows[index++];
        rangeOwner.set(row, gap); staging.appendChild(row); work.left--;
      }
      if (index < rows.length) return false;
      var older = gap.previousElementSibling, newer = gap.nextElementSibling;
      var kept = h.isConnected !== false && [older, newer].some(function (n) { return n && rangeOwner.get(n) === gap; }) ? kit.keep(h) : null;
      if (rangeMerge(gap, rows[rows.length - 1], newer, true)) rows.pop();
      if (rows.length && rangeMerge(gap, older, rows[0], false)) rows.shift();
      held.appendChild(staging);
      gap.removeAttribute('data-lazy');
      if (rows.length) refresh(gap);
      else { gap.remove(); rangeMerge(gap, older, newer, false); }
      if (kept) kept.apply();
      work.filled = (work.filled || 0) + 1;
      return true;
    };
  }
  function fillRoots(roots, full, work, validRoot) {
    var own = !work;
    work = work || [];
    var before = work.filled || 0, tasks = [], lazyGaps = [], lazyBodies = [];
    function attached(n) {
      // A retained virtual body is detached intentionally; its owner job
      // validates the live root and the current detached-root membership.
      return (!validRoot || validRoot(n)) && (roots || []).some(function (r) { return r && (r === n || r.contains(n)); });
    }
    (roots || []).forEach(function (r) {
      if (!r || r.nodeType !== 1) return;
      if (r.matches && r.matches('.history-gap[data-lazy]')) lazyGaps.push(r);
      else if (r.querySelectorAll) lazyGaps = lazyGaps.concat(Array.from(r.querySelectorAll('.history-gap[data-lazy]')));
      if (r.matches && r.matches('.entry-body[data-lazy]')) lazyBodies.push(r);
      else if (r.querySelectorAll) lazyBodies = lazyBodies.concat(Array.from(r.querySelectorAll('.entry-body[data-lazy]')));
    });
    var fullGaps = Array.from(full.querySelectorAll('.history-gap'));
    var same = lazyGaps.length === fullGaps.length && lazyGaps.every(function (g, i) {
      return !lazy(fullGaps[i]) && ['data-count', 'data-from', 'data-to'].every(function (a) { return g.getAttribute(a) === fullGaps[i].getAttribute(a); });
    });
    if (same) lazyGaps.forEach(function (g, i) {
      var held = payload(g), rows = payload(fullGaps[i]), state = rangeIdentity(g);
      if (!held || !rows) return;
      tasks.push(hydrateMove(work, rows, held, function () {
        g.removeAttribute('data-lazy'); work.filled = (work.filled || 0) + 1;
      }, function () { return attached(g) && lazy(g) && rangeIdentity(g) === state; }));
    });
    else if (!fullGaps.some(lazy)) lazyGaps.forEach(function (g) {
      tasks.push(hydrateRangeGap(work, g, full, function () { return attached(g) && lazy(g); }));
    });
    if (lazyBodies.length) {
      var entries = Array.from(full.querySelectorAll('.wb-entry[data-entry]'));
      lazyBodies.forEach(function (body) {
        var entry = body.closest && body.closest('.wb-entry'), id = entry && entry.getAttribute('data-entry');
        var match = id && named(entries, 'data-entry', id)[0], src = match && match.querySelector('.entry-panel > .entry-body');
        if (!src || lazy(src)) return;
        tasks.push(hydrateMove(work, src, body, function () {
          body.removeAttribute('data-lazy'); work.filled = (work.filled || 0) + 1;
        }, function () { return attached(body) && lazy(body); }));
      });
    }
    if (!own) return tasks;
    work.push.apply(work, tasks);
    drainHydrateWork(work, Infinity);
    return (work.filled || 0) - before;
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
    if (deferredPending(root, name).length) return true;
    var detached = getDetachedRoots && getDetachedRoots(name);
    return !!(detached && detached.some(lazyIn));
  }
  function hydrateOne(root, t, getDetachedRoots, work) {
    if (!t || typeof t.name !== 'string' || typeof t.html !== 'string') return 0;
    if (!topicNeedsHydrate(root, t.name, getDetachedRoots)) return 0;
    var own = !work;
    work = work || [];
    var sections = root.querySelectorAll ? named(root.querySelectorAll('section.topic[data-topic]'), 'data-topic', t.name) : [];
    if (root.matches && root.matches('section.topic') && root.getAttribute('data-topic') === t.name) sections.unshift(root);
    sections = sections.filter(function (s) { return lazyIn(s) && !(getDetachedRoots && s.hasAttribute('data-wb-virtual')); });
    var detached = getDetachedRoots && getDetachedRoots(t.name);
    var hasDetached = !!(detached && detached.some(lazyIn));
    var parsed = document.createElement('template');
    parsed.innerHTML = t.html;
    var full = parsed.content.querySelector('section.topic');
    if (!full) return 0;
    deferredPending(root, t.name).forEach(function (slot) {
      work.push(function () {
        if (slot.isConnected === false) return;
        if (!lazy(slot)) return fillRoots([slot.content.querySelector('section.topic')], full.cloneNode(true), work, function () { return slot.isConnected !== false; });
        var imported = document.importNode ? document.importNode(full, true) : full.cloneNode(true);
        slot.content.appendChild(imported);
        slot.removeAttribute('data-lazy');
        work.filled = (work.filled || 0) + 1;
      });
    });
    sections.forEach(function (section, i) {
      work.push(function () {
        if (section.isConnected === false) return;
        var source = i < sections.length - 1 || hasDetached ? full.cloneNode(true) : full;
        var tasks = fillRoots([section], source, work, function () { return section.isConnected !== false; }), before = work.filled || 0;
        tasks.push(function () { if ((work.filled || 0) > before && section.isConnected !== false) histories(section).forEach(admitted); });
        return tasks;
      });
    });
    if (hasDetached) work.push(function () {
      var current = getDetachedRoots(t.name) || [];
      return fillRoots(detached.filter(function (r) { return current.indexOf(r) >= 0; }), full, work, function (n) {
        return (getDetachedRoots(t.name) || []).some(function (r) { return detached.indexOf(r) >= 0 && (r === n || r.contains(n)); });
      });
    });
    if (own) drainHydrateWork(work, Infinity);
    return work.filled || 0;
  }
  function hydrateWith(root, topics, getDetachedRoots) {
    var filled = 0;
    (topics || []).forEach(function (t) { filled += hydrateOne(root, t, getDetachedRoots); });
    return filled;
  }
  var hydrateQueue = [], hydrateScheduled = '', hydrateSliceHandle = null;
  function advanceHydrate(job) {
    if (job.epoch !== historyEpoch || !job.root || job.root.isConnected === false) {
      if (job.onDone) job.onDone(0, true);
      return true;
    }
    // A superseded palette seek stops between slices. Parts already filled
    // are complete, so they still get their activation.
    if (job.current && !job.current()) {
      if (job.work && job.work.filled) histories(job.root).forEach(admitted);
      if (job.onDone) job.onDone(job.work && job.work.filled || 0, true);
      return true;
    }
    if (!job.work) {
      job.work = [];
      hydrateOne(job.root, job.topic, job.getDetachedRoots, job.work);
    }
    if (!drainHydrateWork(job.work, 32)) return false;
    if (job.onDone) job.onDone(job.work.filled || 0, false);
    return true;
  }
  function runHydrateSlice() {
    hydrateScheduled = '';
    hydrateSliceHandle = null;
    var job = hydrateQueue[0];
    if (job && advanceHydrate(job)) hydrateQueue.shift();
    if (hydrateQueue.length) {
      hydrateScheduled = 'slice';
      hydrateSliceHandle = scheduleSlice(runHydrateSlice, { label: 'wb-history:hydrate' });
    }
  }
  function enqueueHydrate(root, topics, getDetachedRoots, onEachDone, opt) {
    var list = (topics || []).filter(function (t) { return t && typeof t.name === 'string' && typeof t.html === 'string'; });
    if (!list.length) return Promise.resolve(0);
    var epoch = historyEpoch, remaining = list.length, total = 0;
    // Owner work owns a task chain, independent of the paused automatic queue.
    // Start in a microtask; large topics yield tasks even without frame delivery.
    if (opt && opt.immediate) return new Promise(function (resolve) {
      var index = 0, job = null;
      function run() {
        if (!job) job = { root: root, topic: list[index], getDetachedRoots: getDetachedRoots, epoch: epoch, current: opt.current,
          onDone: function (n, cancelled) { total += n; if (onEachDone) onEachDone(list[index], n, cancelled); } };
        var jank = window.WsJank, tok = jank ? jank.begin('slice', { op: 'wb-history:hydrate', site: 'owner' }, true) : null, done;
        try { done = advanceHydrate(job); } finally { if (tok) jank.end(tok); }
        if (done) { job = null; index++; }
        if (index === list.length) { resolve(total); return; }
        if (epoch !== historyEpoch) Promise.resolve().then(run);
        else window.setTimeout(run, 0);
      }
      Promise.resolve().then(run);
    });
    return new Promise(function (resolve) {
      list.forEach(function (t) {
        hydrateQueue.push({
          epoch: epoch, root: root, topic: t, getDetachedRoots: getDetachedRoots,
          onDone: function (n, cancelled) {
            total += n;
            if (onEachDone) onEachDone(t, n, cancelled);
            if (--remaining === 0) resolve(total);
          }
        });
      });
      if (!hydrateScheduled) {
        hydrateScheduled = 'slice';
        hydrateSliceHandle = scheduleSlice(runHydrateSlice, { label: 'wb-history:hydrate' });
      }
    });
  }
  function hydrateTopic(section, opt) { return hydrateSections([section], opt); }
