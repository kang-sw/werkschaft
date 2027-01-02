// Interleaved history admission, lazy hydration, and image refresh.
/* Interleaved topic history. Payloads stay inert in gaps until owner input;
   admitted whole rows survive swaps; offscreen rows roll into scalar HTML
   caches behind height-preserving spacers, independently of gap controls. */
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
    if (!node || node.closest('[data-wb-held]')) return null;
    if (id[0] === 'e') return node.matches('.wb-entry[data-entry="' + id + '"], .wb-pair-reply[data-entry="' + id + '"]') ? node : null;
    if (id[0] === 'p') return node.matches('.entry-panel') && node.closest('.wb-entry[data-panel="' + id + '"]') ? node : null;
    return node.closest('.topic') || root.nodeType === 11 ? node : null;
  }
  // Cursors are board-wide. Use the server's ordered membership, never the
  // distance between endpoints. Extra ask lines share their primary event.
  function stubIDs(fold, attr) { return (fold.getAttribute(attr || 'data-entries') || '').split(' ').filter(Boolean); }
  function isStub(fold) { return fold && fold.getAttribute('data-stub') === '1'; }
  function primaryIDs(nodes) {
    return Array.from(nodes, function (n) { return n.getAttribute('data-entry') || n.id; })
      .filter(function (id) { return id && !/^ask:/.test(id); });
  }
  function rowEntryIDs(row) {
    var fold = rangeSystem(row);
    return isStub(fold) ? stubIDs(fold) : primaryIDs(row.querySelectorAll('.wb-entry'));
  }
  function foldBounds(fold) {
    var ids = isStub(fold) ? stubIDs(fold) : primaryIDs(rangeEntries(fold));
    ids = ids.filter(function (id) { return /^e[1-9][0-9]*$/.test(id); });
    return ids.length ? { first: +ids[0].slice(1), last: +ids[ids.length - 1].slice(1) } : null;
  }
  function stubTarget(root, id) {
    if (!valid(id)) return null;
    return Array.from(root.querySelectorAll('details.system-run[data-stub="1"]')).find(function (fold) {
      return !fold.closest('[data-wb-held]') && stubIDs(fold, id[0] === 'e' ? 'data-entries' : 'data-items').includes(id);
    }) || null;
  }
  // Every panel is a div.entry-panel: data-open, the body's hidden flag, and
  // aria-expanded on the header and chevron buttons move together. Its
  // synthetic toggle is queued like a native one, so every capture listener
  // (lazy body, panel state, frames, rail) sees one settled change.
  // Other keyed folds (runs, thread folds) are still native <details>.
  function isPanelOpen(p) { return !!p && (p.tagName === 'DETAILS' ? p.open : p.hasAttribute('data-open')); }
  function setPanelOpen(p, open) {
    if (!p) return;
    open = !!open;
    if (p.tagName === 'DETAILS') { if (p.open !== open) { p._wbProgToggle = { open: open }; p.open = open; } return; }
    var body = p.querySelector(':scope > .entry-body');
    if (!body || p.hasAttribute('data-open') === open) return;
    p.toggleAttribute('data-open', open);
    p.querySelectorAll(':scope > .entry-panel-head, :scope > .entry-panel-tools > .pchev').forEach(function (b) {
      b.setAttribute('aria-expanded', open ? 'true' : 'false');
    });
    body.hidden = !open;
    if (p._wbToggleQueued) return;
    p._wbToggleQueued = true;
    window.setTimeout(function () { p._wbToggleQueued = false; p.dispatchEvent(new Event('toggle')); }, 0);
  }
  window.wbPanel = { isOpen: isPanelOpen, setOpen: setPanelOpen };
  var WINDOW_PX = 1000;
  // There is no exact-row HTML recovery route. Bounded history pages may
  // regroup events, so these strings must survive cache pressure until their
  // owning topic is replaced. Nothing in this cache holds a DOM node.
  var rowLedger = window.wsResidencyLedger;
  var rowHTML = rowLedger ? rowLedger.createByteCache('whiteboard', { name: 'whiteboard-row-html', droppable: false }) : new Map();
  var rowRecords = new Map(), rollingHosts = new Map(), rollingSequence = 0, composingRow = null;
  var rollingAnchors = new Map(), liveOwners = new Set();
  var historyNotifications = new Map();
  var ROLL_MARGIN = 200;
  function autoHistory() { return !rowLedger || rowLedger.canAutoExpand('whiteboard'); }
  function rollingRows(h) {
    var live = h.querySelector('.history-live');
    return live ? Array.from(live.children).filter(function (n) { return n.matches('.timeline-row, .wb-history-spacer'); }) : [];
  }
  function rowOwner(h, key) { return h._wbRollingOwner + ':' + key; }
  // The palette is one global flag: a pass reads it once, not once per row.
  function paletteOpen() { return !!(rowLedger && rowLedger.hasReason('palette')); }
  // Selection getters can force a layout in Chromium, so a write phase
  // classifies rows against the snapshot its read phase took.
  function selectionSnapshot() {
    var sel = window.getSelection && window.getSelection();
    if (!sel || sel.isCollapsed) return { collapsed: true, ranges: [] };
    var ranges = [];
    for (var i = 0; i < sel.rangeCount; i++) {
      try { ranges.push(sel.getRangeAt(i)); } catch (_) {}
    }
    return { collapsed: false, anchor: sel.anchorNode, focus: sel.focusNode, ranges: ranges };
  }
  function rowProtection(row, snap) {
    var reasons = [], active = document.activeElement, sel = snap || selectionSnapshot();
    var focus = active && row.contains(active) || composingRow && row.contains(composingRow);
    var selected = !sel.collapsed && ((sel.anchor && row.contains(sel.anchor)) || (sel.focus && row.contains(sel.focus)));
    if (!selected && !sel.collapsed) {
      selected = sel.ranges.some(function (r) { try { return r.intersectsNode(row); } catch (_) { return false; } });
    }
    var draft = Array.from(row.querySelectorAll('input, textarea, select, [contenteditable]')).some(function (n) {
      if (n.matches('input[type="checkbox"], input[type="radio"]')) return n.checked !== n.defaultChecked;
      if (n.tagName === 'SELECT') return Array.from(n.options).some(function (o) { return o.selected !== o.defaultSelected; });
      if (n.matches('[contenteditable]')) return n.getAttribute('contenteditable') !== 'false';
      return n.value !== undefined && n.value !== (n.defaultValue || '');
    });
    if (focus || draft) reasons.push('focus-ime');
    if (selected) reasons.push('selection');
    if (row.querySelector('.wb-asks, .card.ask:not(.done):not(.answered), .card[data-kind="ask"]:not(.done):not(.answered), [data-status="open"], [data-ask-open]')) reasons.push('open-ask');
    if (row.querySelector('.xterm, .tm-host')) reasons.push('terminal');
    var host = row.closest('.wb-history');
    if (foldProtected(row) || seekProtected(row) || host && (host._wbHistoryPending || []).some(function (op) { return op.row === row; })) reasons.push('nav-transaction');
    return reasons;
  }
  // A row's leases re-sync only when its reasons or node count changed.
  function leaseSync(rec, row, e, reasons) {
    var sig = reasons.join(',');
    if (sig) rec.leased.add(row); else rec.leased.delete(row);
    if (e.sig === sig && (!sig || e.leasedAt === e.count)) return;
    rowLedger.syncOwnerLeases(e.owner, 'whiteboard', reasons.map(function (reason) { return { reason: reason, nodes: e.count }; }));
    e.sig = sig; e.leasedAt = e.count;
  }
  // Gap payloads only lose rows from an edge (take) or gain a fetched page,
  // so their count is reused while their size and edge rows are unchanged.
  var gapCounts = new WeakMap();
  function gapPayloadNodes(gap) {
    var content = payload(gap);
    if (!content) return 0;
    var kids = content.childNodes, first = kids[0] || null, last = kids[kids.length - 1] || null, hit = gapCounts.get(content);
    if (hit && hit.length === kids.length && hit.first === first && hit.last === last) return hit.count;
    var count = rowLedger.countDomNodes(content);
    gapCounts.set(content, { length: kids.length, first: first, last: last, count: count });
    return count;
  }
  // Reconcile a host's mounted rows after a write. Only new, dirtied or
  // (after foreign content changes) all rows are counted and classified;
  // leases sync for the rows this pass classified. Watches move only when
  // membership did.
  function rollingAccount(h, memo, sel) {
    var rec = rollingHosts.get(h), live = h.querySelector('.history-live');
    if (!rec || !live) return;
    var kids = [], seen = new Set(), nodes = 0, tpl = 0, all = rec.recount, moved = false;
    memo = memo || new Map(); rec.recount = false;
    Array.from(live.children).forEach(function (n) {
      if (n.matches('.history-gap')) { if (rowLedger) tpl += gapPayloadNodes(n); return; }
      var spacer = isSpacer(n);
      if (!spacer && !n.matches('.timeline-row')) return;
      kids.push(n); moved = moved || !rec.watches.has(n);
      if (spacer) { nodes++; return; }
      var e = rec.rows.get(n);
      seen.add(n);
      if (!e) {
        rec.rows.set(n, e = { owner: rowOwner(h, n.getAttribute('data-row')), sig: '' });
        if (bounded()) rememberEntries(h, rowEntryIDs(n));
      }
      if (rowLedger && (e.count === undefined || all || rec.dirty.has(n))) {
        e.count = rowLedger.countDomNodes(n);
        if (!memo.has(n)) memo.set(n, rowProtection(n, sel));
      }
      nodes += e.count || 0;
    });
    rec.dirty.clear();
    rec.rows.forEach(function (e, n) {
      if (seen.has(n)) return;
      if (rowLedger) rowLedger.disposeOwner(e.owner);
      rec.rows.delete(n); rec.leased.delete(n); moved = true;
    });
    if (rowLedger) {
      memo.forEach(function (reasons, n) { var e = seen.has(n) && rec.rows.get(n); if (e) leaseSync(rec, n, e, reasons); });
      if (nodes !== rec.nodes) rowLedger.setSurfaceItemNodes('whiteboard', h._wbRollingOwner, rec.nodes = nodes);
      if (tpl !== rec.tpl) rowLedger.setTemplateNodes(h._wbRollingOwner, rec.tpl = tpl);
    }
    rec.held = rec.leased.size > 0;
    if (moved || rec.watches.size !== kids.length || rec.skipped && rec.watches.size) rollingWatch(h, kids);
  }
  // A focus, input, selection or composition change only moves protection.
  function rollingLeases(h, memo) {
    var rec = rollingHosts.get(h);
    if (!rowLedger || !rec) return;
    memo.forEach(function (reasons, row) { var e = rec.rows.get(row); if (e && row.isConnected) leaseSync(rec, row, e, reasons); });
    rec.held = rec.leased.size > 0;
  }
  function rollingWatch(h, kids) {
    var rec = rollingHosts.get(h), present = new Set(kids);
    rec.watches.forEach(function (handle, node) {
      if (rec.skipped || !present.has(node)) { dropWatch(handle); rec.watches.delete(node); }
    });
    if (rec.skipped) return;
    kids.forEach(function (node) {
      if (rec.watches.has(node)) return;
      rec.watches.set(node, trackWatch(kit.watch(node, { margin: isSpacer(node) ? ROLL_MARGIN + 'px' : '0px', onChange: function (report) {
        queueRolling(h);
        if (rec.refresh && report.visible && !isSpacer(node)) queueEntryRefresh(h, rec);
      } })));
    });
  }
  function rollingView(h) {
    var snap = kit.snapshot(), scroller = snap.scroller(h), main = scroller === (document.scrollingElement || document.documentElement);
    var box = main ? { top: 0, bottom: window.innerHeight } : scroller.getBoundingClientRect();
    // Intersect every scroll clip, including the outer viewport. A card's
    // own scroller may extend well past its column's visible clip.
    var top = Math.max(0, box.top), bottom = Math.min(window.innerHeight, box.bottom);
    for (var p = scroller.parentElement; p && p !== document.documentElement; p = p.parentElement) {
      var style = window.getComputedStyle(p);
      if (/auto|scroll|hidden|clip/.test(style.overflowY || '')) {
        var r = p.getBoundingClientRect(); top = Math.max(top, r.top); bottom = Math.min(bottom, r.bottom);
      }
    }
    return { scroller: scroller, top: top, bottom: bottom, anchor: (top + bottom) / 2 };
  }
  // A spacer's tokens within ROLL_MARGIN of the view, positioned from its
  // rect by cumulative record heights from the edge facing the view.
  function nearTokens(sp, view, seq) {
    var r = sp.getBoundingClientRect(), lo = view.top - ROLL_MARGIN, hi = view.bottom + ROLL_MARGIN;
    if (r.bottom < lo || r.top > hi) return;
    var t = spState(sp).t, list = [], up = r.top < lo && r.bottom <= hi, i = up ? t.length - 1 : 0, y = up ? r.bottom : r.top;
    for (; up ? i >= 0 && y >= lo : i < t.length && y <= hi; up ? i-- : i++) {
      var rec = rowRecords.get(t[i]), size = rec ? rec.height : 0, top = up ? y - size : y, bottom = top + size;
      y = up ? top : bottom;
      if (rec && bottom >= lo && top <= hi) list[up ? 'unshift' : 'push']({ sp: sp, token: t[i], top: top, bottom: bottom });
    }
    list.forEach(function (e) { e.at = seq.length; seq.push(e); });
  }
  function rollingRead(h, opt) {
    if (h.isConnected === false) { window.wsWritePhase(rollingSweep, { owner: 'history-residency', key: 'sweep' }); return; }
    var topic = h.closest('.topic'), rec = rollingHosts.get(h);
    if (!rec) return;
    var paused = pagePaused() && !opt.force, blocked = topicBlocked(topic) && !opt.offscreenTopic;
    if (paused || blocked) {
      if (opt.fill) window.wsWritePhase(function () {
        if (rollingHosts.get(h) !== rec) return;
        if (!h._wbHistoryFilling) return;
        if (blocked) fillLater(h);
        else if (opt.fill) resume(h);
      }, { owner: h._wbRollingOwner, key: 'fill-watch' });
      return;
    }
    var memo = new Map(), touched = rec.touched, epoch = historyEpoch, write = { owner: h._wbRollingOwner, key: 'rolling-write' };
    var sel = selectionSnapshot();
    function prot(row) { var r = memo.get(row); if (!r) memo.set(row, r = rowProtection(row, sel)); return r; }
    // Only rows an event touched, or rows holding a lease (to see a
    // release), are re-checked; every other row keeps its classification.
    rec.touched = new Set();
    touched.forEach(prot);
    var released = false;
    rec.leased.forEach(function (row) { if (row.isConnected === false || !prot(row).length) released = true; });
    if (opt.leaseOnly && !released) {
      // Without a release nothing new can be evicted: no geometry, no recount.
      window.wsWritePhase(function () { if (epoch === historyEpoch && h.isConnected !== false) rollingLeases(h, memo); }, write);
      return;
    }
    var live = h.querySelector('.history-live'), seq = [], near = !opt.force && !opt.offscreenTopic;
    if (opt.fill && !near) rec.waitingFill = true;
    if (near && rec.waitingFill) { opt.fill = true; rec.waitingFill = false; }
    // The topic header can be visible while the history body is display-locked.
    // Keep accounting and protection live, but defer automatic fill,
    // spacer restoration and descendant watches until it renders.
    var wasSkipped = rec.skipped, cap = rowLedger ? rowLedger.limits().whiteboardRows : 80;
    rec.skipped = !!(live && live.checkVisibility && !live.checkVisibility({ contentVisibilityAuto: true }));
    if (rec.skipped) {
      rec.plan = null;
      if (h._wbHistoryFilling) rec.deferred = rec.waitingFill = true;
      // Display locking suspends automatic expansion, never the row cap.
      // Only an eviction needs exact edge heights for its scalar spacers.
      near = false;
    } else if (wasSkipped && h._wbHistoryPending && h._wbHistoryPending.length) {
      window.wsWritePhase(function () {
        if (rollingHosts.get(h) === rec && h._wbHistoryPending.length) resume(h);
      }, { owner: h._wbRollingOwner, key: 'pending-resume' });
    }
    var fill = near && opt.fill && h._wbHistoryFilling && !h._wbHistoryPending.length && autoHistory();
    if (near && live && (h._wbMeasureLive || fill)) {
      if (!topicVisible(h, kit.snapshot())) {
        window.wsWritePhase(function () {
          if (rollingHosts.get(h) !== rec || h.isConnected === false) return;
          if (h._wbHistoryFilling || h._wbMeasureLive) fillLater(h, !h._wbHistoryFilling);
        }, { owner: h._wbRollingOwner, key: 'fill-watch' });
      } else {
        if (h._wbMeasureLive) {
          var rect = live.getBoundingClientRect();
          h._wbHistoryHeight = Math.ceil(rect.height);
          h._wbMeasureLive = h._wbCachedHeightPending = false;
          if (!h.querySelector('.history-gap[data-lazy]')) recordLastHeight(h, h._wbHistoryHeight);
        }
        if (fill) readRollingFill(h, live, rec);
      }
    }
    var view = near ? rollingView(h) : null, palette = paletteOpen();
    Array.from(live ? live.children : []).forEach(function (n) {
      if (n.matches('.timeline-row')) seq.push({ node: n, at: seq.length });
      else if (near && isSpacer(n)) nearTokens(n, view, seq);
    });
    // The pool is every mounted row plus the near spacer tokens. Walk inward
    // from both ends over outside candidates, dropping the farther one until
    // the pool fits the cap: a mounted drop is evicted, a token drop is not
    // restored. Visible items end a walk; protected rows stay and count.
    var count = seq.length, limit = opt.force ? 0 : cap, i = 0, j = seq.length - 1, a = null, b = null, upDone = false, downDone = false;
    var visibleOpen = !rec.skipped && !document.hidden && !(topic && topic.hasAttribute('data-wb-offwindow'));
    var evict = [], dropped = new Map(), restore = new Map();
    function edge(up) {
      while (up ? !upDone && (i < j || i === j && !b) : !downDone && (j > i || i === j && !a)) {
        var e = seq[up ? i : j];
        if (e.node && e.top === undefined) { var r = e.node.getBoundingClientRect(); e.top = r.top; e.bottom = r.bottom; }
        if (!rec.skipped && !opt.offscreenTopic && (up ? e.bottom > view.top : e.top < view.bottom)) { if (up) upDone = true; else downDone = true; return null; }
        if (e.node && visibleOpen && view && view.bottom > view.top && e.bottom > e.top && e.bottom > view.top && e.top < view.bottom &&
            ((e.node.matches && e.node.matches('.entry-panel[data-open]')) || (e.node.querySelector && e.node.querySelector('.entry-panel[data-open]')))) {
          if (up) i++; else j--; continue;
        }
        if (e.node && (palette || prot(e.node).length)) { if (up) i++; else j--; continue; }
        e.distance = Math.max(0, view.anchor - e.bottom, e.top - view.anchor);
        return e;
      }
      return null;
    }
    if (!view && count > limit) view = rollingView(h);
    while (count > limit) {
      a = a || edge(true); b = b || edge(false);
      if (!a && !b) break;
      // On a tie the lower item goes: a stable nearest-first cut keeps the upper.
      var pick = !a || b && b.distance >= a.distance ? b : a;
      if (pick === a) { a = null; i++; } else { b = null; j--; }
      if (pick.node) evict.push(pick); else dropped.set(pick, 1);
      count--;
    }
    if (!opt.force) seq.forEach(function (e) {
      if (e.node || dropped.has(e)) return;
      if (!restore.has(e.sp)) restore.set(e.sp, new Map());
      restore.get(e.sp).set(e.token, e);
    });
    evict.sort(function (x, y) { return y.distance - x.distance || x.at - y.at; });
    window.wsWritePhase(function () {
      if (epoch !== historyEpoch || h.isConnected === false) return;
      var batch = rollBatch(), restored = [], above = [];
      batch.sel = sel;
      restore.forEach(function (want, sp) {
        restoreTokens(h, sp, function (token) { return want.has(token); }, batch, function (row, token) {
          var e = want.get(token);
          restored.push(row);
          if (e.bottom <= view.top) above.push({ row: row, height: e.bottom - e.top });
        });
      });
      evict.forEach(function (e) { if (e.node.isConnected) makeSpacer(h, e.node, e.bottom - e.top, null, batch); });
      flushBatch(batch);
      if (restored.length) {
        // Native anchoring must not duplicate our correction. Only changes
        // entirely above the captured reading line may change scrollTop.
        var correction = holdRollingAnchor(h, view.scroller);
        admitted(h, true);
        window.wsReadPhase(function () {
          if (epoch !== historyEpoch) return;
          var delta = above.reduce(function (sum, entry) { return entry.row.isConnected ? sum + entry.row.getBoundingClientRect().height - entry.height : sum; }, 0);
          correction.state.current = view.scroller.scrollTop;
          correction.state.delta += delta;
          window.wsWritePhase(function () {
            if (epoch !== historyEpoch) return;
            if (correction.state.delta) view.scroller.scrollTop = correction.state.current + correction.state.delta;
            correction.state.delta = 0;
            correction.release();
          }, { owner: h._wbRollingOwner, key: 'anchor-write' });
        }, { owner: h._wbRollingOwner, key: 'anchor-read' });
      }
      rollingAccount(h, memo, sel);
    }, write);
  }
  // opt.lease marks a protection-only trigger; any other request in the same
  // frame upgrades the pass to a full one.
  function queueRolling(h, opt) {
    if (!rollingHosts.has(h)) return;
    var rec = rollingHosts.get(h);
    rec.intent = Object.assign(rec.intent || {}, opt || {});
    if (!(opt && opt.lease)) rec.intent.full = true;
    window.wsReadPhase(function () {
      if (rollingHosts.get(h) !== rec) return;
      var intent = rec.intent; rec.intent = {};
      intent.leaseOnly = !intent.full;
      rollingRead(h, intent);
    }, { owner: h._wbRollingOwner, key: 'rolling-read' });
  }
  function nodeOf(n) { return n && (n.nodeType === 1 ? n : n.parentElement || n.parentNode); }
  function historyHostOf(n) { var el = nodeOf(n); return el && el.closest ? el.closest('.wb-history') : null; }
  function rowOf(n) { var el = nodeOf(n); return el && el.closest ? el.closest('.timeline-row') : null; }
  // Protection events touch the host holding the event target and every host
  // that still holds a protection lease, so a release is noticed. Only the
  // touched rows (target, composition, selection span) are re-checked.
  function queueProtection(target, previous) {
    var hosts = new Set(), sel = target === document && window.getSelection && window.getSelection();
    [target, previous, composingRow, sel && sel.anchorNode, sel && sel.focusNode].forEach(function (n) {
      var h = historyHostOf(n), rec = h && rollingHosts.get(h), row = rec && rowOf(n);
      if (!rec) return;
      hosts.add(h);
      if (row) rec.touched.add(row);
    });
    var ends = sel && !sel.isCollapsed ? [rowOf(sel.anchorNode), rowOf(sel.focusNode)] : [], rec = ends[0] && rollingHosts.get(historyHostOf(ends[0]));
    if (rec && ends[1] && ends[0] !== ends[1] && ends[0].parentElement === ends[1].parentElement) [ends, ends.slice().reverse()].some(function (p) {
      for (var n = p[0], span = []; n; n = n.nextElementSibling) {
        span.push(n);
        if (n === p[1]) { span.forEach(function (r) { if (r.matches('.timeline-row')) rec.touched.add(r); }); return true; }
      }
    });
    rollingHosts.forEach(function (rec, h) { if (rec.held) hosts.add(h); });
    hosts.forEach(function (h) { queueRolling(h, { lease: true }); });
  }
  function holdRollingAnchor(h, scroller) {
    var state = rollingAnchors.get(scroller), rec = rollingHosts.get(h), active = true;
    if (!state) {
      state = { count: 0, delta: 0, previous: scroller.style.overflowAnchor };
      rollingAnchors.set(scroller, state); scroller.style.overflowAnchor = 'none';
    }
    state.count++;
    function release() {
      if (!active) return;
      active = false; rec.anchors.delete(release);
      if (--state.count === 0) { scroller.style.overflowAnchor = state.previous; rollingAnchors.delete(scroller); }
    }
    rec.anchors.add(release);
    return { state: state, release: release };
  }
  function evictOffscreen(root, opt) { histories(root).forEach(function (h) { if (!rollingHosts.has(h)) trackRolling(h); queueRolling(h, opt); }); }
  function trackRolling(h) {
    if (rollingHosts.has(h)) { queueRolling(h); return; }
    h._wbRollingOwner = 'history-host:' + (++rollingSequence);
    liveOwners.add(h._wbRollingOwner);
    // A cached segment can return with new DOM identities at the same
    // revision. Only trust its off-tail rows until the topic first changes.
    var mountedTh = h.closest('.topic')?.getAttribute('data-th');
    if (mountedTh && bounded()) {
      rememberEntries(h, []);
      var record = unfolded.get(topicKeyOf(h));
      if (record && record.initialTh === undefined) record.initialTh = mountedTh;
      if (record && record.initialTh !== mountedTh) mountedTh = null;
    }
    rollingHosts.set(h, { mountedTh: mountedTh, rows: new Map(), leased: new Set(), touched: new Set(),
      dirty: new Set(), watches: new Map(), anchors: new Set(), held: false });
    queueRolling(h);
  }
  // A skipped subtree may render again at exactly its old size, with no resize.
  document.addEventListener('contentvisibilityautostatechange', function (e) {
    if (e.skipped) return;
    histories(e.target).forEach(function (h) {
      var rec = rollingHosts.get(h);
      if (!rec || !rec.skipped) return;
      queueRolling(h);
    });
  }, true);
  function collapsedTopics() {
    return new Set(Array.from(document.querySelectorAll('section.topic[data-wb-virtual]')).map(function (n) { return n.getAttribute('data-topic'); }));
  }
  function collectRowCache(key, bodyDropped) {
    // A board's HTML cache may still contain this topic's spacers. Keeping
    // all of that topic's strings until it expands is deliberately conservative.
    // Once the board drops that body (bodyDropped), its spacers exist nowhere
    // but connected DOM, so only connected spacers keep their strings.
    var collapsed = bodyDropped ? new Set() : collapsedTopics(), connected = new Set();
    document.querySelectorAll('.wb-history-spacer').forEach(function (n) { spState(n).t.forEach(function (t) { connected.add(t); }); });
    rowRecords.forEach(function (record, token) {
      if ((key === undefined || record.topic === key) && !collapsed.has(record.topic) && !connected.has(token)) { rowHTML.delete(token); rowRecords.delete(token); }
    });
  }
  // opts.force: the caller dropped this topic's serialized body, so strings
  // its collapsed spacers referenced can never be restored from it.
  function forgetTopic(key, opts) { collectRowCache(key, key !== undefined && !!(opts && opts.force)); }
  function dropHost(rec, h) {
    rollingHosts.delete(h);
    cancelEntryRefresh(h, rec);
    if (rec.unfold && rec.unfold.held) { pageRelease(rec.unfold.held); rec.unfold.held = null; }
    rec.clear = null;
    if (rec.placeholderKeep) rec.placeholderKeep.end();
    // Both watches observe the topic, which may outlive this history.
    dropWatch(h._wbFoldWatch); dropWatch(h._wbFillWatch);
    h._wbFoldWatch = h._wbFillWatch = null;
    h._wbHistoryBound = h._wbHistoryOut = h._wbRevealed = h._wbCachedHeightPending = false;
    if (h._wbHistoryFoldRetry) window.clearTimeout(h._wbHistoryFoldRetry);
    h._wbHistoryFoldRetry = 0;
    cancelHistoryNotification(h);
    releaseHistory(h);
    rec.watches.forEach(dropWatch);
    rec.anchors.forEach(function (release) { release(); });
    if (h._wbHistoryObserver) h._wbHistoryObserver.disconnect();
    h._wbHistoryObserver = null;
    if (window.wsLayoutScheduler) window.wsLayoutScheduler.cancelOwner(h._wbRollingOwner);
    if (rowLedger) {
      rec.rows.forEach(function (e) { rowLedger.disposeOwner(e.owner); });
      rowLedger.deleteSurfaceItemNodes('whiteboard', h._wbRollingOwner);
      rowLedger.clearTemplateNodes(h._wbRollingOwner);
    }
    liveOwners.delete(h._wbRollingOwner);
  }
  function rollingSweep() {
    rollingHosts.forEach(function (rec, h) { if (h.isConnected === false) dropHost(rec, h); });
    collectRowCache();
  }
  function trackWatch(handle) {
    if (!handle) return handle;
    activeWatches.add(handle);
    return handle;
  }
  function dropWatch(handle) {
    if (!handle) return;
    activeWatches.delete(handle);
    if (kit && kit.unwatch) kit.unwatch(handle);
  }
  function sweepHistory() {
    rollingSweep();
    Array.from(activeWatches).forEach(function (handle) {
      if (!handle || !handle.node || handle.node.isConnected === false) dropWatch(handle);
    });
    if (kit && kit.sweep) kit.sweep();
  }
  function resetRolling() {
    rollingHosts.forEach(dropHost);
    // admitted() can also publish on a topic without a rolling host.
    historyNotifications.forEach(function (_, h) { cancelHistoryNotification(h); });
    rollingHosts.clear(); rowRecords.clear(); rowHTML.clear(); composingRow = null;
    if (window.wsLayoutScheduler) window.wsLayoutScheduler.cancelOwner('history-residency');
  }
