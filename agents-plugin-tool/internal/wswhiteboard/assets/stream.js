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
  // Unpaired panels disclose through <details>; a paired card is a div whose
  // header button owns data-open, aria-expanded, and the body's hidden flag.
  // Its synthetic toggle is queued like the native one, so every capture
  // listener (lazy body, panel state, frames, rail) sees one settled change.
  function isPanelOpen(p) { return !!p && (p.tagName === 'DETAILS' ? p.open : p.hasAttribute('data-open')); }
  function setPanelOpen(p, open) {
    if (!p) return;
    open = !!open;
    if (p.tagName === 'DETAILS') { if (p.open !== open) p.open = open; return; }
    var body = p.querySelector(':scope > .entry-body');
    if (!body || p.hasAttribute('data-open') === open) return;
    p.toggleAttribute('data-open', open);
    var head = p.querySelector(':scope > .entry-panel-head');
    if (head) head.setAttribute('aria-expanded', open ? 'true' : 'false');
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
  var rollingAnchors = new Map();
  var ROLL_MARGIN = 200;
  function autoHistory() { return !rowLedger || rowLedger.canAutoExpand('whiteboard'); }
  function rollingRows(h) {
    var live = h.querySelector('.history-live');
    return live ? Array.from(live.children).filter(function (n) { return n.matches('.timeline-row, .wb-history-spacer'); }) : [];
  }
  function rowOwner(h, key) { return h._wbRollingOwner + ':' + key; }
  function rowProtection(row) {
    var reasons = [], active = document.activeElement, sel = window.getSelection && window.getSelection();
    var focus = active && row.contains(active) || composingRow && row.contains(composingRow);
    var selected = sel && !sel.isCollapsed && ((sel.anchorNode && row.contains(sel.anchorNode)) || (sel.focusNode && row.contains(sel.focusNode)));
    if (!selected && sel && !sel.isCollapsed && sel.rangeCount) {
      for (var i = 0; i < sel.rangeCount; i++) {
        try { if (sel.getRangeAt(i).intersectsNode(row)) { selected = true; break; } } catch (_) {}
      }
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
    if (foldProtected(row) || host && (host._wbHistoryPending || []).some(function (op) { return op.row === row; })) reasons.push('nav-transaction');
    if (rowLedger && rowLedger.hasReason('palette')) reasons.push('palette');
    return reasons;
  }
  // Leases are re-synced only when a row's reasons or count changed; the
  // counts and signatures from the last pass live on the host record.
  function rowLeaseSync(h, rec, row, owner, count, reasons) {
    var sig = reasons.join(',');
    if (rec && rec.sigs.get(owner) === sig && (!sig || rec.counts.get(owner) === count)) return;
    rowLedger.syncOwnerLeases(owner, 'whiteboard', reasons.map(function (reason) { return { reason: reason, nodes: count }; }));
    if (rec) rec.sigs.set(owner, sig);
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
  function rollingAccount(h, known) {
    if (!rowLedger) return;
    var rec = rollingHosts.get(h), next = new Set(), nodes = 0, held = false;
    rollingRows(h).forEach(function (row) {
      var owner = rowOwner(h, row.getAttribute('data-row')), count = rowLedger.countDomNodes(row);
      var reasons = row.matches('.timeline-row') ? (known && known.has(row) ? known.get(row) : rowProtection(row)) : [];
      nodes += count; next.add(owner); held = held || reasons.length > 0;
      if (rec) rec.counts.set(owner, count);
      rowLeaseSync(h, rec, row, owner, count, reasons);
    });
    if (rec) {
      rec.owners.forEach(function (owner) {
        if (next.has(owner)) return;
        rowLedger.disposeOwner(owner); rec.sigs.delete(owner); rec.counts.delete(owner);
      });
      rec.owners = next; rec.held = held;
    }
    rowLedger.setSurfaceItemNodes('whiteboard', h._wbRollingOwner, nodes);
    rowLedger.setTemplateNodes(h._wbRollingOwner, gaps(h).reduce(function (sum, gap) { return sum + gapPayloadNodes(gap); }, 0));
  }
  // A focus, input, selection or composition change only moves protection.
  // Re-sync leases with the counts from the last full pass; no recount.
  function rollingLeases(h, reasonsByRow) {
    var rec = rollingHosts.get(h), held = false;
    if (!rowLedger || !rec) return;
    reasonsByRow.forEach(function (reasons, row) {
      if (!row.isConnected) return;
      var owner = rowOwner(h, row.getAttribute('data-row'));
      var count = rec.counts.has(owner) ? rec.counts.get(owner) : rowLedger.countDomNodes(row);
      held = held || reasons.length > 0;
      rowLeaseSync(h, rec, row, owner, count, reasons);
    });
    rec.held = held;
  }
  function rollingWatch(h) {
    var rec = rollingHosts.get(h);
    if (!rec) return;
    var rows = rollingRows(h), present = new Set(rows);
    rec.watches.forEach(function (handle, node) {
      if (!present.has(node)) { dropWatch(handle); rec.watches.delete(node); }
    });
    rows.forEach(function (node) {
      if (rec.watches.has(node)) return;
      rec.watches.set(node, trackWatch(kit.watch(node, { margin: node.matches('.wb-history-spacer') ? ROLL_MARGIN + 'px' : '0px', onChange: function () { queueRolling(h); } })));
    });
  }
  function spacerRecord(spacer) { return rowRecords.get(spacer.getAttribute('data-wb-history-cache')); }
  function evictedEntries(h) {
    var entries = [];
    h.querySelectorAll('.wb-history-spacer').forEach(function (spacer) {
      var record = spacerRecord(spacer);
      if (record) entries = entries.concat([record.key], record.entries);
    });
    return entries;
  }
  function scalarSpacer(record) {
    var spacer = document.createElement('div');
    spacer.className = 'wb-history-spacer';
    spacer.setAttribute('data-row', record.key);
    spacer.setAttribute('data-wb-history-cache', record.cache);
    spacer.setAttribute('data-height', String(record.height));
    spacer.setAttribute('aria-hidden', 'true');
    Object.keys(record.attrs).forEach(function (attr) { spacer.setAttribute(attr, record.attrs[attr]); });
    spacer.style.height = record.height + 'px';
    return spacer;
  }
  function makeSpacer(h, row, height, saved) {
    if (rowProtection(row).length) return null;
    var key = row.getAttribute('data-row'), token = 'history-row:' + (++rollingSequence);
    var html = row.outerHTML;
    if (typeof html !== 'string') return null;
    rowHTML.set(token, html, { owner: 'history-topic:' + topicKeyOf(h), bytes: html.length * 2 });
    var record = { key: key, cache: token, topic: topicKeyOf(h), height: height,
      loaded: saved ? !!saved.loaded : loadedRows.has(row), attrs: {},
      entries: Array.from(row.querySelectorAll('[data-entry]')).map(function (n) { return n.getAttribute('data-entry'); }),
      ids: Array.from(row.querySelectorAll('[id]')).map(function (n) { return n.id; }) };
    ['data-cursor', 'data-from', 'data-to', 'data-count'].forEach(function (attr) {
      if (row.hasAttribute(attr)) record.attrs[attr] = row.getAttribute(attr);
    });
    rowRecords.set(token, record);
    var spacer = scalarSpacer(record);
    row.parentElement.insertBefore(spacer, row);
    if (rowLedger) rowLedger.disposeOwner(rowOwner(h, key));
    row.remove();
    return spacer;
  }
  // Called only by a write transaction. Parsing is transient; the template
  // and its content are never retained by the cache or by a gap payload.
  function restoreSpacer(h, spacer) {
    var record = spacerRecord(spacer), html = record && rowHTML.get(record.cache);
    if (typeof html !== 'string' || !spacer.parentElement) return null;
    var parsed = document.createElement('template'); parsed.innerHTML = html;
    var row = parsed.content.firstElementChild;
    if (!row) return null;
    spacer.parentElement.insertBefore(row, spacer); spacer.remove();
    if (record.loaded) loadedRows.add(row);
    // The string is obsolete once its row is live again, unless another
    // spacer copy or a collapsed body of the same topic may still restore it.
    if (!document.querySelector('.wb-history-spacer[data-wb-history-cache="' + record.cache + '"]') && !collapsedTopics().has(record.topic)) {
      rowHTML.delete(record.cache); rowRecords.delete(record.cache);
    }
    return row;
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
  function rollingRead(h, opt) {
    if (h.isConnected === false) { window.wsWritePhase(rollingSweep); return; }
    var topic = h.closest('.topic');
    if (pagePaused() && !opt.force || topicBlocked(topic) && !opt.offscreenTopic) return;
    var rec = rollingHosts.get(h), reasonsByRow = new Map();
    rollingRows(h).forEach(function (row) { if (row.matches('.timeline-row')) reasonsByRow.set(row, rowProtection(row)); });
    if (opt.leaseOnly && rec) {
      // Without released protection nothing new can be evicted: skip the
      // geometry and the recount, and only move the leases.
      var released = false;
      reasonsByRow.forEach(function (reasons, row) {
        if (!reasons.length && rec.sigs.get(rowOwner(h, row.getAttribute('data-row')))) released = true;
      });
      if (!released) {
        var leaseEpoch = historyEpoch;
        window.wsWritePhase(function () { if (leaseEpoch === historyEpoch && h.isConnected !== false) rollingLeases(h, reasonsByRow); }, { owner: h._wbRollingOwner, key: 'rolling-write' });
        return;
      }
    }
    var view = rollingView(h), cap = rowLedger ? rowLedger.limits().whiteboardRows : 80;
    var rows = rollingRows(h).map(function (row) {
      var rect = row.getBoundingClientRect(), mounted = row.matches('.timeline-row');
      var protectedRow = mounted && ((reasonsByRow.get(row) || []).length > 0 || (h._wbHistoryPending || []).some(function (p) { return p.row === row; }));
      var outside = opt.offscreenTopic || rect.bottom <= view.top || rect.top >= view.bottom;
      return { node: row, rect: rect, mounted: mounted, protected: protectedRow, outside: outside,
        near: !opt.offscreenTopic && rect.bottom >= view.top - ROLL_MARGIN && rect.top <= view.bottom + ROLL_MARGIN,
        distance: Math.max(0, view.anchor - rect.bottom, rect.top - view.anchor) };
    });
    var keep = [], candidates = [];
    rows.forEach(function (item) {
      if (item.protected || !item.outside) keep.push(item);
      else if (item.mounted || item.near) candidates.push(item);
    });
    candidates.sort(function (a, b) { return a.distance - b.distance; });
    if (!opt.force) keep = keep.concat(candidates.slice(0, Math.max(0, cap - keep.length)));
    var evict = rows.filter(function (item) { return item.mounted && item.outside && keep.indexOf(item) < 0; });
    evict.sort(function (a, b) { return b.distance - a.distance; });
    var restore = opt.force ? [] : rows.filter(function (item) { return !item.mounted && item.near && keep.indexOf(item) >= 0; });
    var epoch = historyEpoch;
    window.wsWritePhase(function () {
      if (epoch !== historyEpoch || h.isConnected === false) return;
      evict.forEach(function (item) {
        if (item.node.isConnected && !rowProtection(item.node).length) makeSpacer(h, item.node, item.rect.height);
      });
      var restored = [], above = [];
      restore.forEach(function (item) {
        if (!item.node.isConnected) return;
        var row = restoreSpacer(h, item.node);
        if (row) {
          restored.push(row);
          if (item.rect.bottom <= view.top) above.push({ row: row, height: item.rect.height });
        }
      });
      rollingAccount(h, reasonsByRow);
      rollingWatch(h);
      if (restored.length) {
        // Native anchoring must not duplicate our correction. Only changes
        // entirely above the captured reading line may change scrollTop.
        var correction = holdRollingAnchor(h, view.scroller);
        admitted(h);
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
    }, { owner: h._wbRollingOwner, key: 'rolling-write' });
  }
  // opt.lease marks a protection-only trigger; any other request in the same
  // frame upgrades the pass to a full one.
  function queueRolling(h, opt) {
    if (!rollingHosts.has(h)) return;
    var rec = rollingHosts.get(h);
    rec.intent = Object.assign(rec.intent || {}, opt || {});
    if (!(opt && opt.lease)) rec.intent.full = true;
    window.wsReadPhase(function () {
      var intent = rec.intent; rec.intent = {};
      intent.leaseOnly = !intent.full;
      rollingRead(h, intent);
    }, { owner: h._wbRollingOwner, key: 'rolling-read' });
  }
  function historyHostOf(n) {
    var el = n && (n.nodeType === 1 ? n : n.parentElement || n.parentNode);
    return el && el.closest ? el.closest('.wb-history') : null;
  }
  // Protection events touch the host holding the event target and every host
  // that still holds a protection lease, so a release is noticed.
  function queueProtection(target, previous) {
    var hosts = new Set(), sel = target === document && window.getSelection && window.getSelection();
    [target, previous, composingRow, sel && sel.anchorNode, sel && sel.focusNode].forEach(function (n) {
      var h = historyHostOf(n);
      if (h && rollingHosts.has(h)) hosts.add(h);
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
    var rec = { owners: new Set(), watches: new Map(), anchors: new Set(), sigs: new Map(), counts: new Map(), held: false };
    rollingHosts.set(h, rec);
    queueRolling(h);
  }
  function collapsedTopics() {
    return new Set(Array.from(document.querySelectorAll('section.topic[data-wb-virtual]')).map(function (n) { return n.getAttribute('data-topic'); }));
  }
  function collectRowCache(key, bodyDropped) {
    // A board's HTML cache may still contain this topic's spacers. Keeping
    // all of that topic's strings until it expands is deliberately conservative.
    // Once the board drops that body (bodyDropped), its spacers exist nowhere
    // but connected DOM, so only connected spacers keep their strings.
    var collapsed = bodyDropped ? new Set() : collapsedTopics();
    var connected = new Set(Array.from(document.querySelectorAll('.wb-history-spacer')).map(function (n) { return n.getAttribute('data-wb-history-cache'); }));
    rowRecords.forEach(function (record, token) {
      if ((key === undefined || record.topic === key) && !collapsed.has(record.topic) && !connected.has(token)) { rowHTML.delete(token); rowRecords.delete(token); }
    });
  }
  // opts.force: the caller dropped this topic's serialized body, so strings
  // its collapsed spacers referenced can never be restored from it.
  function forgetTopic(key, opts) { collectRowCache(key, key !== undefined && !!(opts && opts.force)); }
  function rollingSweep() {
    rollingHosts.forEach(function (rec, h) {
      if (h.isConnected !== false) return;
      rec.watches.forEach(dropWatch);
      rec.anchors.forEach(function (release) { release(); });
      if (h._wbHistoryObserver) h._wbHistoryObserver.disconnect();
      if (window.wsLayoutScheduler) window.wsLayoutScheduler.cancelOwner(h._wbRollingOwner);
      if (rowLedger) {
        rec.owners.forEach(function (owner) { rowLedger.disposeOwner(owner); });
        rowLedger.deleteSurfaceItemNodes('whiteboard', h._wbRollingOwner);
        rowLedger.clearTemplateNodes(h._wbRollingOwner);
      }
      rollingHosts.delete(h);
    });
    collectRowCache();
  }
  function resetRolling() {
    rollingHosts.forEach(function (rec, h) {
      rec.watches.forEach(dropWatch);
      rec.anchors.forEach(function (release) { release(); });
      if (h._wbHistoryObserver) h._wbHistoryObserver.disconnect();
      if (window.wsLayoutScheduler) window.wsLayoutScheduler.cancelOwner(h._wbRollingOwner);
      if (rowLedger) {
        rec.owners.forEach(function (owner) { rowLedger.disposeOwner(owner); });
        rowLedger.deleteSurfaceItemNodes('whiteboard', h._wbRollingOwner);
        rowLedger.clearTemplateNodes(h._wbRollingOwner);
      }
    });
    rollingHosts.clear(); rowRecords.clear(); rowHTML.clear(); composingRow = null;
    if (window.wsLayoutScheduler) window.wsLayoutScheduler.cancelOwner('history-residency');
  }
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
  function admitted(h) {
    histories(h).forEach(function (host) { queueRolling(host); });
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
  var MEASURE_BUDGET = 64, measureSpent = 0;
  function measureGrant(want, force) {
    var granted = force ? want : Math.min(want, Math.max(0, MEASURE_BUDGET - measureSpent));
    measureSpent += granted;
    return granted;
  }
  var foldEpoch = 0;
  function foldFresh(c, k) { return !!c && c.k === k && c.e === foldEpoch; }
  function foldKey(row) {
    var k = '';
    row.querySelectorAll('details.wb-lfold:not([open])').forEach(function (f) { k += f.getAttribute('data-key') + '/' + f.childElementCount + f.className + ';'; });
    return k;
  }
  function foldOpen(rows) {
    var opened = [];
    rows.forEach(function (row) {
      var k = row._wbFoldKey = foldKey(row);
      if (!k || foldFresh(row._wbFullH, k)) return;
      row.querySelectorAll('details.wb-lfold:not([open])').forEach(function (f) { f._wbMeasure = true; f.open = true; opened.push(f); });
    });
    return opened;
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
    if (h && h.isConnected === false) releasePending(h);
    var result;
    if (action) result = new Promise(function (resolve, reject) { resumeActions.push({ h: h, run: action, resolve: resolve, reject: reject }); });
    else if (h) resumeHistories.add(h);
    if (force && action) { forceResume(h, action); return result; }
    if (resumeFrame || pagePaused()) return result;
    resumeFrame = true;
    resumeEpoch = historyEpoch;
    var epoch = resumeEpoch;
    resumeRafId = window.requestAnimationFrame(function () {
      if (epoch !== historyEpoch) return;
      resumeRafId = 0;
      resumeFrame = false;
      if (pagePaused()) {
        if (resumeActions.some(function (item) { return item.force; })) forceResume();
        return;
      }
      // Only the shared resume frame renews automatic measurement capacity.
      // Later slices retain this spend and requeue here when it is exhausted.
      measureSpent = 0;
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
      return historyOpLive(item.h, item.op) && !item.op.busy;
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
        active.forEach(function (item) {
          var op = item.op, rows = item.rows = [], pending = op.row;
          var pendingKey = pending && foldKey(pending);
          var pendingCost = pendingKey && !foldFresh(pending._wbFullH, pendingKey) ? 1 : 0;
          var grant = measureGrant(32 - (pending ? 1 : 0) + pendingCost, op.explicit || op.loaded);
          item.deferred = !grant && (!pending || pendingCost);
          if (item.deferred) { resume(item.h); return; }
          if (pending) rows.push(pending);
          var limit = grant - pendingCost + rows.length;
          while (rows.length < limit && op.height < WINDOW_PX && (op.explicit || op.loaded || autoHistory())) {
            var row = take(op.gap, op.direction);
            if (!row) break;
            rows.push(row); item.touched.add(op.gap);
          }
          measureSpent -= grant - (rows.length - (pending ? 1 : 0) + pendingCost);
          item.pending = pending;
        });
        // One read phase for the entire revealed batch: at most one layout per round.
        var measured = foldOpen([].concat.apply([], active.map(function (item) { return item.rows; })));
        try {
          active.forEach(function (item) {
            item.heights = item.rows.map(function (row) {
              var height = fullHeight(row);
              return height === null && item.op.explicit ? row.getBoundingClientRect().height || 0 : height;
            });
          });
        } finally { foldShut(measured); }
        active = active.filter(function (item) {
          if (item.deferred) return false;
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
        if (item.changed) admitted(item.h);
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
      var changed = false;
      rollingRows(h).filter(function (n) { return n.matches('.wb-history-spacer'); }).forEach(function (n) { if (restoreSpacer(h, n)) changed = true; });
      rollingAccount(h);
      if (changed) admitted(h);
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
    return Object.assign({}, record, { shown: record.shown || prev.shown, rows: union(prev.rows, record.rows), entries: union(prev.entries, record.entries),
      loaded: union(prev.loaded, record.loaded), order: union(prev.order, record.order), evicted: (record.evicted || []).concat((prev.evicted || []).filter(function (r) {
        return !(record.evicted || []).some(function (n) { return n.key === r.key; }) && !(record.rows || []).includes(r.key);
      })), folds: Array.from(folds) });
  }
  document.addEventListener('compositionstart', function (e) { composingRow = e.target; queueProtection(e.target); });
  document.addEventListener('compositionend', function (e) { var was = composingRow; composingRow = null; queueProtection(e && e.target, was); });
  ['focusin', 'focusout', 'selectionchange', 'input', 'change'].forEach(function (type) {
    document.addEventListener(type, function (e) { queueProtection(e && e.target); }, true);
  });
  // A disclosure toggle changes row height and content: a full pass for its host.
  document.addEventListener('toggle', function (e) {
    var h = historyHostOf(e && e.target);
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
    if (body && !entryLoad(body)) hydrateTopic(d.closest('section.topic'));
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
