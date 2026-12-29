// Resumable history admission, topic hydration, and palette seeks, inside the stream IIFE.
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
  // Read the visible tail once. Only an interrupted scan carries heights
  // to the next frame, so a slow row cannot starve the rest of the window.
  function readFillRows(h, live) {
    var kids = Array.from(live.children), plan = { h: h, kids: kids, pixels: 0 };
    var heights = h._wbFillBounds || new WeakMap();
    h._wbFillBounds = null;
    for (var j = kids.length - 1; j >= 0 && plan.pixels < WINDOW_PX; j--) {
      var row = kids[j];
      if (row.matches('.history-gap')) { plan.gap = row; break; }
      if (isSpacer(row)) { plan.pixels += spState(row).h; continue; }
      if (!row.matches('.timeline-row')) continue;
      var height = heights.get(row);
      if (height === undefined) {
        if (!beginMeasure()) { plan.interrupted = heights; break; }
        height = readyHeight(row);
        if (height === null) { plan.waiting = true; break; }
        heights.set(row, height);
      }
      plan.pixels += height;
    }
    return plan;
  }
  function clearPlaceholder(h, inKeep, keepReserved) {
    if (!h) return;
    var live = h.querySelector && h.querySelector('.history-live');
    var ph = h.querySelector && h.querySelector('[data-wb-history-placeholder]');
    var hadReserved = !!(live && (live.hasAttribute('data-wb-reserved-h') || (live.style && live.style.minHeight)));
    if (!ph && !hadReserved && !(h.hasAttribute && h.hasAttribute('data-loading'))) return;
    function capture() {
      if (inKeep || !hadReserved || h.isConnected === false) return null;
      var topic = h.closest && h.closest('section.topic');
      var seen = kit.seen && kit.seen(topic || h, '0px');
      return (seen ? seen.visible : topicVisible(h)) ? kit.keep(h) : null;
    }
    function remove() {
      if (ph) {
        if (ph.remove) ph.remove();
        else if (ph.parentNode) ph.parentNode.removeChild(ph);
      }
      if (live && hadReserved && !keepReserved) {
        if (live.style) live.style.minHeight = '';
        if (live.removeAttribute) live.removeAttribute('data-wb-reserved-h');
      }
      if (h.removeAttribute) h.removeAttribute('data-loading');
    }
    var rec = rollingHosts.get(h);
    if (rec) rec.clear = null;
    if (!inKeep && rec && rec.deferred && h.isConnected !== false) {
      // The range continuation runs after insertion. Capture on the next
      // clean pass and close the board batch in that pass's write.
      var job = rec.clear = { owner: h._wbRollingOwner, key: 'placeholder' };
      window.wsReadPhase(function () {
        if (rec.clear !== job || h.isConnected === false) return;
        var kept = rec.placeholderKeep = rec.skipped ? null : capture();
        window.wsWritePhase(function () {
          rec.placeholderKeep = null;
          if (rec.clear !== job || h.isConnected === false) {
            if (kept) kept.end();
            return;
          }
          rec.clear = null;
          remove();
          if (!kept) return;
          var board = window.WsBoardScroll;
          if (!kept.measure || board && board.owns(kept.scroller)) { kept.apply(); return; }
          // Standalone keeps also measure the resulting reading offset.
          rec.placeholderKeep = kept;
          window.wsReadPhase(function () {
            if (rollingHosts.get(h) !== rec) return;
            rec.placeholderKeep = null;
            var write = kept.measure();
            if (write) window.wsWritePhase(write, job);
          }, job);
        }, job);
      }, job);
      return;
    }
    var kept = capture();
    remove();
    if (kept) kept.apply();
  }
  function readRollingFill(h, live, rec) {
    var frame = document.timeline && document.timeline.currentTime;
    if (frame != null && frame !== measureFrame) { measureStart = null; measureSpent = 0; }
    rec.plan = readFillRows(h, live);
    if (!resumeHistories.has(h)) window.wsWritePhase(function () {
      if (rollingHosts.get(h) === rec && h.isConnected !== false && h._wbHistoryFilling) resume(h);
    }, { owner: h._wbRollingOwner, key: 'fill-resume' });
  }
  function fillBatch(list) {
    var plans = [], items = [];
    (list || []).forEach(function (h) {
      var rec = rollingHosts.get(h), plan, live;
      if (h._wbHistoryPending.length || !autoHistory()) {
        if (rec) rec.plan = null;
        return;
      }
      if (rec && rec.deferred) {
        plan = rec.plan;
        rec.plan = null;
        if (!plan) return;
        live = h.querySelector('.history-live');
        if (!live || live.children.length !== plan.kids.length ||
            plan.kids.some(function (n, i) { return n !== live.children[i]; })) {
          resume(h);
          return;
        }
        plans.push(plan);
        return;
      }
      if (!measureAvailable()) { h._wbHistoryFilling = true; resume(h); return; }
      live = h.querySelector('.history-live');
      if (!live) return;
      if (!topicVisible(h, initialSnap)) {
        h._wbHistoryFilling = true;
        fillLater(h);
        return;
      }
      plans.push(readFillRows(h, live));
    });
    plans.forEach(function (plan) {
      var h = plan.h, gap = plan.gap, acc = plan.pixels;
      if (plan.interrupted) {
        h._wbFillBounds = plan.interrupted;
        h._wbHistoryFilling = true;
        resume(h);
        return;
      }
      if (plan.waiting) {
        // Frame sizing resumes on resize. Keep the reservation until that
        // sizing pass can preserve the anchor.
        if (!h._wbHistoryPending.length && !h.querySelector('.history-gap[data-lazy]')) {
          h._wbFillPending = false;
          clearPlaceholder(h, false, true);
        }
        return;
      }
      if (gap) {
        if (!lazy(gap)) {
          var op = { gap: gap, direction: 'up', fallback: null, height: acc, row: null };
          h._wbHistoryPending.push(op);
          items.push({ h: h, op: op });
          return;
        }
        if (bounded()) { rangeFill(h, gap); return; }
        fillLater(h);
      }
      h._wbRangeLeft = 0;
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
        ownRangeRow(row, gap); staging.appendChild(row); work.left--;
      }
      if (index < rows.length) return false;
      var older = gap.previousElementSibling, newer = gap.nextElementSibling;
      var kept = h.isConnected !== false && [older, newer].some(function (n) { return ownsRangeRow(gap, n); }) ? kit.keep(h) : null;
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
  /* seekPalette lands one board search hit inside its mounted topic section
     and resolves the landed element, or null when the target is unavailable
     or the pick went stale. Order: what the page already holds, an optional
     resolveAnchor lookup for a missing draft target, one bounded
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
  function seekLand(node, keep) {
    var panel = seekPanel(node);
    if (panel && !isPanelOpen(panel) && seekLazyBody(node)) panel._wbSeekOpen = true;
    if (panel && panel !== node && !node.matches('.wb-entry.panel')) {
      setPanelOpen(panel, true);
      if (panelState) panelState.opened(panel);
    }
    return landTarget(node, { keep: keep });
  }
  function seekPalette(owner, row, options) {
    options = options || {};
    var epoch = historyEpoch, signal = options.signal, seek = { row: null }, waited = false;
    var ids = seekIds(row), at, targetID, board = rangeBoard();
    var topic = owner && owner.getAttribute('data-topic'), revision = owner && owner.getAttribute('data-th');
    function live() {
      return epoch === historyEpoch && !(signal && signal.aborted) && (!options.current || !!options.current()) &&
        !!owner && owner.isConnected !== false && board === rangeBoard() && owner.getAttribute('data-th') === revision &&
        owner.getAttribute('data-topic') === topic && (!row || !row.topic || row.topic === topic);
    }
    function locate() {
      var node = null;
      ids.some(function (id) {
        targetID = id;
        node = materialize(owner, id, null, { quiet: true });
        return !!node;
      });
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
    if (row && (row.kind === 'board-topic' || row.kind === 'board-body')) return Promise.resolve(landTarget(owner, { keep: options.keep }));
    if (!ids.length) return Promise.resolve(null);
    seeks.add(seek);
    if (signal) signal.addEventListener('abort', release);
    return Promise.resolve().then(function () {
      var node = live() ? locate() : null;
      if (node || !options.resolveAnchor || !live()) return node;
      waited = true;
      return options.resolveAnchor(row, signal).then(function (hit) {
        if (!hit || !live()) return null;
        row = hit;
        ids = seekIds(row);
        return live() ? locate() : null;
      });
    }).then(function (node) {
      at = /^e([1-9][0-9]*)$/.exec(row.entry || '');
      if (node || !at || !live()) return node;
      waited = true;
      return seekRange(owner, +at[1], row.visibleAfter, ids, live, locate, true);
    }).then(function (node) {
      // An unanchored item that is not settled is open, never in history.
      if (node || options.origin !== 'click' || !(at || row.settled === true) || !live() || !lazyIn(owner)) return node;
      waited = true;
      return hydrateTopic(owner, { immediate: true, current: live }).then(function () { return settle(locate); });
    }).then(function (node) {
      // Expand only after locating the final seam, including a stub
      // already mounted or restored from a spacer. A failed expansion
      // keeps its retry affordance and never triggers a full topic read.
      if (node && live() && isStub(node)) {
        waited = true;
        return expandTarget(seek, node, targetID, live);
      }
      var body = node && live() && seekLazyBody(node), read = body && entryRead(body, live);
      if (read) waited = true;
      return read ? read.then(function () { return node.isConnected ? node : settle(locate); }) : node;
    }).then(function (node) {
      return node ? settle(function () {
        return node.isConnected && !isStub(node) && !node.closest('[data-wb-held]') && node.closest('.topic') === owner ? seekLand(node, options.keep) : null;
      }) : null;
    }).then(function (node) { release(); return node || null; }, function (e) {
      release();
      console.warn('Palette seek failed', e);
      return null;
    });
  }
