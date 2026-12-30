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
      // Only an admitted automatic page spends a restored binding's fill.
      // Unused requests belong to the current live fill, never its snapshot.
      h._wbRangeLeft = 0;
      h._wbRangeAuto = !!h._wbRangeSettled && h._wbRangeSettled === rangeBinding(h);
      if (!h._wbRangeAuto) h._wbRangeSettled = null;
      h._wbHistoryPending = [];
      trackRolling(h);
      restoreUnfolded(h);
      // Kept before any load can exhaust and remove the last gap, so a fold
      // always has a shell to return rows into.
      gaps(h).forEach(syncGapAttrs);
      var first = h.querySelector('.history-live > .history-gap');
      h._wbGapShell = first ? shell(first) : null;
      // A serialized open disclosure may have toggled while still inert.
      h.querySelectorAll('details.wb-lfold[data-stub="1"][open]').forEach(function (fold) { expandFold(fold); });
      fresh.push(h);
    });
    // Cold binding owns its scrollers synchronously. A restored segment or
    // scheduler insertion first needs a laid-out column in the rolling read.
    var paused = pagePaused();
    var snap = fresh.length && !paused && kit.snapshot ? kit.snapshot() : null;
    var visibleFresh = fresh.filter(function (h) {
      var live = h.querySelector('.history-live');
      h._wbMeasureLive = !!(paused || h._wbCachedHeightPending || window.wsLayoutScheduler.phase() ||
        live && live.checkVisibility && !live.checkVisibility({ contentVisibilityAuto: true }));
      return !h._wbMeasureLive && topicVisible(h, snap);
    });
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
    fresh.forEach(function (h) {
      // The rolling read still refreshes the live height. A complete
      // segment or admitted page has no automatic window left to fill.
      if (h._wbCachedHeightPending && (!h._wbGapShell || h._wbRangeAuto)) {
        h._wbHistoryFilling = h._wbFillPending = false;
        return;
      }
      h._wbHistoryFilling = true;
      if (h._wbMeasureLive || topicVisible(h, snap)) resume(h);
      else fillLater(h);
    });
    kept.forEach(function (k) { k.apply(); });
    if (typeof watchDeferred === 'function') watchDeferred(root || document);
    window.wsWritePhase(rollingSweep, { owner: 'history-residency', key: 'sweep' });
    fresh.forEach(function (h) {
      // Input stays local to the node, including when that same node reconnects.
      if (h._wbHistoryListeners) return;
      h._wbHistoryListeners = true;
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
    });
    fresh.forEach(function (h) {
      if (typeof ResizeObserver !== 'undefined') {
        var observer = new ResizeObserver(function () {
          if (h._wbHistoryObserver !== observer) return;
          if (h.isConnected === false) { releasePending(h); return; }
          // Discard only unfinished geometry. A resize never re-cuts a
          // settled window or starts another automatic fill.
          h._wbFillBounds = null;
          var rec = rollingHosts.get(h);
          if (rec) rec.plan = null;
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
    h._wbFoldWatch = trackWatch(kit.watch(topic, {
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
    resumeHistories.forEach(function (h) {
      var rec = rollingHosts.get(h);
      if (rec && rec.pendingUnfold) {
        var record = rec.pendingUnfold;
        rec.pendingUnfold = null;
        if (!rec.restored && h.isConnected && unfolded.get(topicKeyOf(h)) === record) restoreUnfolded(h);
      }
      resume(h);
    });
    if (resumeActions.length) resume();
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
    if (batch.palette || rowProtection(row, batch.sel).length) return null;
    var key = row.getAttribute('data-row'), token = 'history-row:' + (++rollingSequence);
    // An in-flight panel read belongs to the live row only.
    if (h._wbFlights && h._wbFlights.size) row.querySelectorAll('.entry-body[data-loading]').forEach(function (body) {
      var flight = rangeFlights.get(body);
      if (flight) flight.cancel();
    });
    var fold = rangeSystem(row), stub = isStub(fold);
    if (stub) cancelFold(fold);
    window.wbLatestLog?.cancel?.(row);
    // The non-droppable row store only needs the shell and eager children.
    // Expanded parts are recoverable from the droppable cache or their URLs.
    var entries = Array.from(row.querySelectorAll('[data-entry]')).map(function (n) { return n.getAttribute('data-entry'); });
    var ids = Array.from(row.querySelectorAll('[id]')).map(function (n) { return n.id; });
    if (stub) {
      entries = stubIDs(fold);
      ids = Array.from(new Set(ids.concat(entries, stubIDs(fold, 'data-items'))));
      foldMembers(fold).forEach(function (m) { if (m.part) m.nodes.forEach(function (n) { n.remove(); }); });
    }
    var html = row.outerHTML;
    if (typeof html !== 'string') return null;
    rowHTML.set(token, html, { owner: 'history-topic:' + topicKeyOf(h), bytes: html.length * 2 });
    var record = { key: key, cache: token, topic: topicKeyOf(h), height: height, owner: h._wbRollingOwner,
      loaded: saved ? !!saved.loaded : loadedRows.has(row), attrs: {},
      entries: entries, ids: ids };
    ['data-cursor', 'data-from', 'data-to', 'data-count'].forEach(function (attr) {
      if (row.hasAttribute(attr)) record.attrs[attr] = row.getAttribute(attr);
    });
    rememberEntries(h, entries);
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
        var fold = rangeSystem(node);
        if (isStub(fold) && fold.open && !restoreFold(fold)) expandFold(fold);
      });
      if (keep) { s.t = keep; s.h = Math.max(0, s.h - goneH); s.n -= goneN; batch.sp.add(sp); } else sp.remove();
    }
    if (own) flushBatch(batch);
    return rows;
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
    var rec = rollingHosts.get(h);
    if (rec) rec.clear = null;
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
  function resetHistory() {
    resetRolling();
    releasePending(document);
    historyEpoch++;
    unfolded.clear();
    heldRows.clear();
    Array.from(sliceHandles).forEach(cancelSlice);
    sliceHandles.clear();
    pausedSlices.length = 0;
    cancelSlice(hydrateSliceHandle);
    hydrateSliceHandle = null;
    hydrateScheduled = '';
    var pendingHydrates = hydrateQueue.splice(0);
    pendingHydrates.forEach(function (job) { if (job.onDone) job.onDone(0, true); });
    Array.from(activeWatches).forEach(function (handle) {
      // A deferred template can use the persistent board as its watch host.
      var host = handle.node;
      if (host && host._wbDeferredWatch === handle) {
        host._wbDeferredWatch = null;
        host._wbDeferredTpls.clear();
      }
      dropWatch(handle);
    });
    activeWatches.clear();
    if (kit.dispose) kit.dispose();
    if (resumeRafId && typeof window.cancelAnimationFrame === 'function') window.cancelAnimationFrame(resumeRafId);
    resumeRafId = 0;
    resumeHistories.clear();
    resumeActions.splice(0).forEach(function (item) { item.resolve(null); });
    resumeFrame = false;
    lastHeights.clear();
    unfilled.clear();
    seeks.forEach(function (seek) { seek.row = null; });
    seeks.clear();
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
