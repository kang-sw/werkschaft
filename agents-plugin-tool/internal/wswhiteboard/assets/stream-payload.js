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
    if (!list.length) { gap._wbHistoryExhausted = true; gap.remove(); return; }
    var count = list.reduce(function (sum, row) { return sum + (+row.getAttribute('data-count') || 1); }, 0);
    var from = list[0].getAttribute('data-from') || '', to = list[list.length - 1].getAttribute('data-to') || '';
    gap.setAttribute('data-count', count); gap.setAttribute('data-from', from); gap.setAttribute('data-to', to);
    gap.querySelector('.gap-label').textContent = window.wsT ? window.wsT('js.wb.timeline.gap', count) : '\u22ef ' + count;
    gap.querySelector('.gap-range').textContent = from === to ? from : from + '\u2013' + to;
    var before = Array.from(gap.parentElement.children).slice(0, Array.from(gap.parentElement.children).indexOf(gap));
    gap.querySelector('[data-load="down"]').hidden = !before.some(function (n) { return n.matches('.timeline-row'); });
    syncGapAttrs(gap);
  }
  function cancelHistoryNotification(h) {
    var pending = historyNotifications.get(h);
    if (!pending) return;
    historyNotifications.delete(h);
    window.cancelAnimationFrame(pending.frame);
  }
  // fresh: the caller's own rolling write already counted its rows.
  function admitted(h, fresh) {
    histories(h).forEach(function (host) { var rec = rollingHosts.get(host); if (rec && !fresh) rec.recount = true; queueRolling(host); });
    if (panelState) h.querySelectorAll('.entry-panel[data-key]').forEach(panelState.restore);
    if (window.wbAgo) window.wbAgo(h);
    if (window.wbBindBoard) window.wbBindBoard(h);
    if (!historyNotifications.has(h)) {
      var pending = {};
      historyNotifications.set(h, pending);
      pending.frame = window.requestAnimationFrame(function () {
        if (historyNotifications.get(h) !== pending) return;
        historyNotifications.delete(h);
        if (h.isConnected !== false) h.dispatchEvent(new CustomEvent('wbhistoryload', { bubbles: true, detail: { root: h } }));
      });
    }
  }
  function take(gap, direction) {
    if (!gap) return null;
    var list = payload(gap).children, row = direction === 'up' ? list[list.length - 1] : list[0];
    while (row) {
      var held = heldCopy(row, gap.closest('.wb-history'));
      if (!held) break;
      arriveRow(row, held);
      row = direction === 'up' ? list[list.length - 1] : list[0];
    }
    if (!row) return null;
    gap.parentElement.insertBefore(row, direction === 'up' ? gap.nextElementSibling : gap);
    return row;
  }
  function readyHeight(row) {
    var frames = Array.from(row.querySelectorAll('.entry-panel[open] .doc-frame, .entry-panel[data-open] .doc-frame'));
    if (frames.some(function (f) {
      for (var p = f.parentElement; p && p !== row; p = p.parentElement) if (p.tagName === 'DETAILS' && !p.open || p.hidden) return false;
      return !f.classList.contains('mockup-frame') && !parseFloat(f.style.height);
    })) return null;
    var height = row.getBoundingClientRect().height;
    if (height > 0) return height;
    // A laid-out row whose content is all hidden (display:none inside) still
    // has a box: it is ready at zero height and must not block the window.
    // Only a row with no box (a host not laid out yet) waits for a resize.
    return row.getClientRects && row.getClientRects().length ? 0 : null;
  }
  // A closed log fold counts at its expanded height, so folding never pulls
  // more history into the window. foldOpen (write) opens the batch's closed,
  // unmeasured folds; the caller's one read phase reads fullHeight; foldShut
  // (write) closes them before anything paints. The cache key is each closed
  // fold's identity, membership, and system toggle; the swallowed measuring
  // toggles never reach hydrate, aria, or rail listeners. A width change
  // (window resize, or a history's live column resizing) bumps foldEpoch, so
  // heights cached at another width, even on rows back in a gap, re-measure.

  // Only a live owner request can drain without frames. A restored operation
  // carries loaded membership for refolding, but no longer owns that request.
  function ownerLoad(op) { return op.drainWhilePaused || op.explicit; }
  var MEASURE_BUDGET = 64, MEASURE_MS = 4, measureSpent = 0, measureStart = null, measureFrame = null;
  function measureNow() { return window.performance ? window.performance.now() : Date.now(); }
  function measureAvailable() {
    return !pagePaused() && measureSpent < MEASURE_BUDGET &&
      (measureStart === null || measureNow() - measureStart < MEASURE_MS);
  }
  // Charge actual row reads, including closed lower bounds and pending rows.
  // Speculative insertion and disclosure never guarantee a later read.
  function beginMeasure() {
    if (!measureAvailable()) return false;
    if (measureStart === null) {
      measureStart = measureNow();
      measureFrame = document.timeline && document.timeline.currentTime;
    }
    measureSpent++;
    return true;
  }
  var foldEpoch = 0;
  function foldFresh(c, k) { return !!c && c.k === k && c.e === foldEpoch; }
  function foldKey(row) {
    var k = '';
    row.querySelectorAll('details.wb-lfold:not([open])').forEach(function (f) { k += f.getAttribute('data-key') + '/' + f.childElementCount + f.className + ';'; });
    return k;
  }
  function foldOpen(rows, opened, owner) {
    for (var i = 0; i < rows.length; i++) {
      if (!owner && !measureAvailable()) break;
      var row = rows[i];
      var k = row._wbFoldKey = foldKey(row);
      if (!k || foldFresh(row._wbFullH, k)) continue;
      row.querySelectorAll('details.wb-lfold:not([open])').forEach(function (f) { f._wbMeasure = true; f.open = true; opened.push(f); });
    }
  }
  function foldShut(opened) { opened.forEach(function (f) { f.open = false; }); }
  function fullHeight(row) {
    var k = row._wbFoldKey, c = row._wbFullH;
    if (!k) return readyHeight(row);
    if (foldFresh(c, k)) return c.h;
    var h = readyHeight(row);
    if (h !== null) row._wbFullH = { k: k, h: h, e: foldEpoch };
    return h;
  }
  window.addEventListener('resize', function () { foldEpoch++; }, { passive: true });
  window.addEventListener('toggle', function (e) {
    var f = e.target;
    if (f && f._wbMeasureCopy) { e.stopImmediatePropagation(); return; }
    if (!f || !f._wbMeasure) return;
    if (!f.open) e.stopImmediatePropagation();
    if (f.open || e.newState !== 'open') f._wbMeasure = false;
  }, true);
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
  function resume(h, action, force) {
    if (h && h.isConnected === false) {
      releasePending(h);
      if (!action) return;
      return force ? Promise.resolve().then(action) : Promise.resolve(null);
    }
    var result;
    if (action) result = new Promise(function (resolve, reject) { resumeActions.push({ h: h, run: action, resolve: resolve, reject: reject }); });
    else if (h) {
      var rec = rollingHosts.get(h);
      // Unbounded template reveals keep their single admission round. Board
      // restores and range-backed reveals share the rolling measurement.
      if (rec && (h._wbMeasureLive || rec.skipped || h._wbRevealed && bounded())) rec.deferred = true;
      if (rec && rec.deferred && h._wbHistoryFilling && !h._wbHistoryPending.length && !rec.plan && !pagePaused()) {
        queueRolling(h, { fill: true });
      }
      resumeHistories.add(h);
    }
    if (force && action) { forceResume(h, action); return result; }
    if (resumeFrame || pagePaused()) return result;
    resumeFrame = true;
    resumeEpoch = historyEpoch;
    var epoch = resumeEpoch;
    resumeRafId = window.requestAnimationFrame(function (frame) {
      if (epoch !== historyEpoch) return;
      resumeRafId = 0;
      resumeFrame = false;
      if (pagePaused()) {
        if (resumeActions.some(function (item) { return item.force; })) forceResume();
        return;
      }
      // A restore in an earlier callback of this same frame may already
      // have spent part of the budget. Idle slices share it until renewal.
      if (frame == null || frame !== measureFrame) {
        measureSpent = 0; measureStart = null;
      }
      var list = Array.from(resumeHistories).filter(function (h) {
        if (h.isConnected !== false) return true;
        releasePending(h); return false;
      });
      var actions = resumeActions.splice(0);
      resumeHistories.clear();
      actions.forEach(function (item) {
        if (item.h.isConnected === false) releasePending(item.h);
        try { item.resolve(!item.force && item.h.isConnected === false ? null : item.run()); }
        catch (e) { item.reject(e); }
      });
      initialOps = [];
      initialSnap = kit.snapshot ? kit.snapshot() : null;
      list.forEach(function (h) {
        h._wbHistoryPending.slice().forEach(function (op) { progress(h, op); });
      });
      fillBatch(list.filter(function (h) { return h._wbHistoryFilling; }));
      var pending = initialOps; initialOps = null;
      progressBatch(pending);
      initialSnap = null;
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
    var seen = new Set();
    items = (items || []).filter(function (item) {
      if (!item || !item.h || !item.op || seen.has(item.op)) return false;
      seen.add(item.op);
      if (item.h.isConnected === false) { releasePending(item.h); return false; }
      if (!historyOpLive(item.h, item.op) || item.op.busy) return false;
      var rec = rollingHosts.get(item.h);
      if (rec && rec.skipped && !ownerLoad(item.op)) return false;
      if (!ownerLoad(item.op) && !measureAvailable()) { resume(item.h); return false; }
      return true;
    });
    if (!items.length) return;
    var needsSnap = items.some(function (item) { return !item.op.loaded; });
    var snap = needsSnap && kit.snapshot ? kit.snapshot() : null;
    var runnable = [];
    items.forEach(function (item) {
      if (!item.op.explicit && !item.op.loaded && !item.op.row && !autoHistory()) return;
      if (!item.op.explicit && !item.op.loaded && !topicVisible(item.h, snap)) {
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
      var active = runnable.slice(), rounds = 0;
      while (active.length) {
        rounds++;
        active = active.filter(function (item) { return historyOpLive(item.h, item.op); });
        var slots = MEASURE_BUDGET - measureSpent, measured = [];
        active.forEach(function (item) {
          var op = item.op, rows = item.rows = [], owner = ownerLoad(op);
          item.pending = op.row;
          var limit = owner ? 32 : Math.min(32, slots);
          if (op.row && limit) rows.push(op.row);
          while (rows.length < limit && op.height < WINDOW_PX && (owner || op.loaded || autoHistory())) {
            if (!owner && !measureAvailable()) break;
            var row = take(op.gap, op.direction);
            if (!row) break;
            rows.push(row); item.touched.add(op.gap);
          }
          if (!owner) slots -= rows.length;
          item.deferred = !limit || (!owner && !measureAvailable());
        });
        // Keep one read phase per round. A slow layout may leave only a
        // prefix measured, even after we have opened the entire batch.
        try {
          active.forEach(function (item) { foldOpen(item.rows, measured, ownerLoad(item.op)); });
          active.forEach(function (item) {
            item.heights = [];
            for (var i = 0; i < item.rows.length; i++) {
              if (!ownerLoad(item.op) && !beginMeasure()) { item.deferred = true; break; }
              var row = item.rows[i], height = fullHeight(row);
              item.heights.push(height === null && item.op.explicit ? row.getBoundingClientRect().height || 0 : height);
            }
          });
        } finally { foldShut(measured); }
        active = active.filter(function (item) {
          var op = item.op, used = 0, waiting = false;
          while (used < item.heights.length && op.height < WINDOW_PX) {
            var row = item.rows[used], height = item.heights[used++];
            if (row !== item.pending) { item.changed = true; if (op.loaded) loadedRows.add(row); }
            op.row = height === null ? row : null;
            if (height === null) { waiting = true; break; }
            op.height += height;
            item.addedHeight += height;
          }
          // Undo only this round's speculative takes, never the pending
          // row that was already live when the budget ran out.
          var held = op.gap && payload(op.gap);
          for (var i = item.rows.length - 1; i >= used && item.rows[i] !== item.pending; i--) {
            if (op.direction === 'up') held.appendChild(item.rows[i]);
            else held.insertBefore(item.rows[i], held.children[0] || null);
          }
          if (waiting) return false;
          if (item.deferred && op.height < WINDOW_PX) { resume(item.h); return false; }
          var hasMore = !!(held && held.children.length);
          if (op.height < WINDOW_PX && hasMore) {
            if (op.loaded && rounds < 2) return true;
            nextSlice.push({ h: item.h, op: op });
            return false;
          }
          if (op.height < WINDOW_PX && op.fallback) {
            op.gap = op.fallback; op.fallback = null; op.direction = 'up';
            if (op.loaded && rounds < 2) return true;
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
      runnable.forEach(function (item) { item.touched.forEach(function (gap) { if (gap.isConnected && gap.parentElement) refresh(gap); }); });
      runnable.forEach(function (item) {
        if (item.changed && item.addedHeight > 0) {
          item.h._wbHistoryHeight = (item.h._wbHistoryHeight || 0) + item.addedHeight;
          recordLastHeight(item.h, Math.max(item.h._wbHistoryHeight, item.op.height || 0));
        }
        if (item.op.done && !item.h._wbHistoryPending.length && !item.h._wbHistoryFilling) {
          item.h._wbFillPending = false;
          clearPlaceholder(item.h, true);
        }
        if (item.changed) admitted(item.h, true);
        item.op.busy = false;
      });
      runnable.forEach(function (item) { item.kept.apply(); });
      runnable.forEach(function (item) { if (item.changed && item.op.pin) item.op.pin.apply(); });
      runnable.forEach(function (item) { queueRolling(item.h); });
      if (nextSlice.length) {
        continueHistoryFill(nextSlice.slice());
      }
    }
  }
  function load(h, gap, direction, fallback, pinned) {
    var pending = h._wbHistoryPending.find(function (p) { return p.gap === gap || p.fallback === gap; });
    if (pending) {
      if (pinned && !pending.busy) { pending.explicit = true; progress(h, pending); }
      return;
    }
    // An owner load re-arms the fold: it runs only after the card has been
    // in view since this load and then fully left it.
    h._wbHistoryOut = false;
    var op = { gap: gap, direction: direction, fallback: fallback, height: 0, row: null, loaded: true, drainWhilePaused: true };
    var below = pinned && direction === 'up' && gap.nextElementSibling;
    if (below && below.matches('.timeline-row')) op.pin = kit.pin(below);
    h._wbHistoryPending.push(op);
    progress(h, op);
  }
  // Clone the small control shell, never the potentially huge payload.
  function shell(gap) {
    var copy = gap.cloneNode(false);
    copy.removeAttribute('data-lazy'); copy.removeAttribute('data-loading');
    copy.removeAttribute('data-wb-sought');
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
