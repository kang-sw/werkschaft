  // --- board card virtualization & body store --------------------------------
  // Near/mounted membership is owned solely by BoardViewport (dashboard-board-gesture.js).
  // The selected-card store follows the shown session; BoardViewport rebinds it on bind().
  function anchorStoreKey() { return "ws.dashboard.board-card." + location.pathname + location.search.replace(/&anchor=[^&]*/, ""); }
  var ANCHOR_STORE = anchorStoreKey();
  var ANCHOR_BOT = 6;
  var anchorSized = { w: 0, h: 0, bar: 0, reply: 0, dock: 0, padTop: 0, inset: 0, bounded: false };
  var anchorCache = null, anchorUserScroll = 0;

  var VIRTUAL_NEAR_DEFAULT = 2, virtualNearSlots = VIRTUAL_NEAR_DEFAULT;
  var virtualEvictedMeta = new Map();
  var virtualStore = new Map(), virtualExemptSet = new Set(), virtualExemptDirty = new Set(), virtualHydrating = null;
  var virtualStats = { describes: 0, prunes: 0, fullReconciles: 0, deltaReconciles: 0, slotVisits: 0, frameIndexes: 0 };
  // Only the live ask stack protects bodies; historical answer rows do not.
  var VIRTUAL_ASK_SEL = '.wb-asks';
  var VIRTUAL_KEEP_ATTRS = {
    "data-wb-stub-failed": true, "data-wb-virtual": true, "data-wb-offwindow": true, "data-current": true, "data-anchor-cap": true,
    "data-anchor-bot": true, "data-anchor-last": true, "data-state-filtered": true,
    "data-size": true, "tabindex": true, "data-overview-live": true, "data-max": true, "data-has-panel-max": true
  };
  var vpSlice = Array.prototype.slice;
  function vpEsc(s) { return window.CSS && window.CSS.escape ? window.CSS.escape(String(s)) : String(s).replace(/["\\]/g, "\\$&"); }
  function vpInvVirtual(k) { if (typeof wbUpdateInvalidateVirtual === "function") wbUpdateInvalidateVirtual(k); }
  function vpBindSec(s) { if (window.wbBindBoard) window.wbBindBoard(s); else if (window.wbForm) window.wbForm(); }

  var boardLedger = window.wsResidencyLedger, virtualComposing = null;
  // Topics held by a pending single-target jump (virtualHoldTarget), by count.
  var virtualTargets = new Map();
  var virtualTransitionNodes = new Map();
  // Topics whose last lease sync held focus-ime: typing inside their focused
  // editor cannot change any topic's lease, so keystrokes skip the rescan.
  var virtualEditLeased = new WeakSet();
  // A stamp belongs to one live section. A replacement can reuse both the
  // topic key and revision, so compare identity without retaining the element.
  var virtualCountStamp = new Map(), virtualCountDirty = new Set(), virtualPostPending = new WeakSet();
  // Keep observer work proportional to records. Only changes that outlive
  // the first count slice need a reservation. A movement has two records,
  // and an inserted control can acquire more children before delivery.
  var virtualGrowth = 0, virtualPending = new Set(), virtualReserved = 0;
  var virtualShrinking = new Set(), virtualHasRemovals = false;
  function virtualGrowthDelta(st, limit, roots) {
    var section = st.ref.deref();
    if (!section || !section.isConnected) return 0;
    // The first edge tells us where each changed root started. Partition
    // the final trees at those same roots so nested changes count once.
    var before = new Map();
    for (var r of st.changes) {
      for (var n of r.removedNodes) if (!before.has(n)) before.set(n, r.target);
      for (var n of r.addedNodes) if (!before.has(n)) before.set(n, null);
    }
    var delta = 0, bound = roots ? limit + st.nodes : limit;
    for (var [root, parent] of before) {
      while (parent && parent !== section) parent = before.has(parent) ? before.get(parent) : parent.parentNode;
      var added = section.contains(root);
      if (added === (parent === section)) continue;
      var size = virtualChangedSize(root, roots || before, bound);
      delta += added ? size : -size;
      if (delta > bound) break;
    }
    return delta;
  }
  // Stop at a proven excess even for a single very wide insertion. Keep
  // only the path to the current child, including template payloads.
  function virtualChangedSize(root, roots, limit) {
    var stack = [{ list: [root], i: 0 }], total = 0;
    while (stack.length && total <= limit) {
      var frame = stack[stack.length - 1];
      if (frame.i === frame.list.length) { stack.pop(); continue; }
      var node = frame.list[frame.i++];
      if (node !== root && roots.has(node)) continue;
      if (node.nodeType !== 11) total++;
      if (node.content && node.content !== node) stack.push({ list: [node.content], i: 0 });
      var children = node.childNodes && node.childNodes.length ? node.childNodes : node.children;
      if (children && children.length) stack.push({ list: children, i: 0 });
    }
    return total;
  }
  function virtualMeasureGrowth() {
    if (!virtualPending.size) { virtualHasRemovals = false; return; }
    var limit = boardLedger.limits().connectedNodes, roots;
    // A moved control may have gained descendants at its destination.
    // Exclude those changes from the source's removal subtotal too.
    if (virtualHasRemovals) {
      roots = new Set();
      for (var k of virtualPending) for (var r of virtualCountStamp.get(k).changes) {
        for (var n of r.addedNodes) roots.add(n);
        for (var n of r.removedNodes) roots.add(n);
      }
      virtualHasRemovals = false;
    }
    for (var k of virtualPending) {
      // An insertion-only tail cannot reopen an already exhausted gate.
      // Leave it queued until the next slice frees reservation space.
      if (!roots && virtualGrowth > limit) break;
      virtualPending.delete(k);
      var st = virtualCountStamp.get(k);
      var delta = virtualGrowthDelta(st, limit, roots);
      st.changes = null;
      st.growth += delta;
      virtualGrowth += delta;
      if (st.growth < 0) virtualShrinking.add(k);
      else virtualShrinking.delete(k);
    }
  }
  // "other" keeps the reservation out of the user-supplied topic namespace.
  function virtualReserveGrowth() {
    var next = Math.max(0, virtualGrowth);
    if (next === virtualReserved) return;
    virtualReserved = next;
    boardLedger.setSurfaceItemNodes("other", "board:pending-growth", next);
  }
  function virtualConsumeChanges(k, st) {
    virtualCountDirty.delete(k);
    if (st) {
      virtualPending.delete(k); virtualShrinking.delete(k);
      st.changes = null;
      virtualGrowth -= st.growth; st.growth = 0; st.structural = st.rolling = false;
    }
  }
  function virtualInvalidateCounts(k) {
    var st = virtualCountStamp.get(k);
    if (st) st.structural = true;
  }
  function virtualReleaseCounts(k) {
    var st = virtualCountStamp.get(k);
    virtualReleaseHistory(st);
    virtualConsumeChanges(k, st);
    virtualCountStamp.delete(k); virtualSelectionKeys.delete(k);
    if (boardLedger) { boardLedger.disposeOwner("topic:" + k); boardLedger.deleteSurfaceItemNodes("board", k); }
    if (virtualReserved || virtualGrowth) virtualReserveGrowth();
  }
  function virtualRollingRow(n) { return n.nodeType === 1 && n.matches(".timeline-row, .wb-history-spacer"); }
  // Only direct exchanges in an already tracked list belong to stream.js.
  // Gaps, controls and changes inside a row are structural, in either order.
  function virtualRollingChange(st, r) {
    if (!st.hosts.length || !r.target.matches || !r.target.matches(".history-live")) return false;
    var host = r.target.closest(".wb-history");
    var item = host && host._wbRollingOwner && st.hosts.find(function (h) {
      return h.owner === host._wbRollingOwner && h.live && h.live.deref() === r.target;
    });
    if (!item || !Array.prototype.every.call(r.addedNodes, virtualRollingRow) ||
        !Array.prototype.every.call(r.removedNodes, virtualRollingRow)) return false;
    if (!item.added) item.added = new Set();
    for (var row of r.removedNodes) {
      item.rows -= item.sizes.get(row) || 0;
      item.sizes.delete(row);
      item.added.delete(row);
    }
    for (var row of r.addedNodes) item.added.add(row);
    return true;
  }
  // Decorations and live controls can change after the board write. Merge
  // undelivered records before an explicit sync can reuse a cached subtotal.
  var virtualCountObserver = boardLedger && window.MutationObserver && new MutationObserver(virtualRecordChanges);
  function virtualRecordChanges(records, counted) {
    var changed = false;
    records.forEach(function (r) {
      if (r.type === "childList" && r.addedNodes.length === 1 && r.removedNodes.length === 1 &&
          r.addedNodes[0].nodeType === 3 && r.removedNodes[0].nodeType === 3) return;
      var n = virtualTopicOf(r.target);
      if (!n || !n.isConnected) return;
      var k = topicKey(n), st = virtualCountStamp.get(k);
      if (!st || st.ref.deref() !== n) return;
      if (r.type === "childList") {
        if (virtualRollingChange(st, r)) st.rolling = true;
        else {
          st.structural = true;
          if (n !== counted) {
            if (!st.changes) { st.changes = []; virtualPending.add(k); }
            if (r.removedNodes.length) virtualHasRemovals = true;
            st.changes.push(r);
          }
        }
      }
      if (!virtualCountDirty.has(k)) { virtualCountDirty.add(k); if (n !== counted) changed = true; }
    });
    if (changed) virtualQueueCounts();
  }
  var virtualCountQueued = false;
  function virtualQueueCounts() {
    if (virtualCountQueued) return;
    virtualCountQueued = true;
    var gen = virtualGeneration();
    wsWritePhase(function () {
      if (gen !== virtualGeneration()) return;
      if (virtualCountObserver) virtualRecordChanges(virtualCountObserver.takeRecords());
      virtualCountQueued = false;
      var budget = 16;
      // Across topics a move is a debit and a credit. Settle the debits
      // first so a transfer never needs a negative ledger reservation.
      if (virtualHasRemovals && virtualCountDirty.size > budget) virtualMeasureGrowth();
      while (virtualCountDirty.size) {
        var k = (virtualShrinking.size ? virtualShrinking : virtualCountDirty).values().next().value;
        var st = virtualCountStamp.get(k), n = st && st.ref.deref();
        if (!n || !n.isConnected || topicKey(n) !== k) virtualReleaseCounts(k);
        else if (virtualPostPending.has(n)) virtualConsumeChanges(k, st);
        else virtualDescribeNode(n);
        if (--budget === 0) break;
      }
      virtualMeasureGrowth();
      virtualReserveGrowth();
      if (virtualCountDirty.size) virtualQueueCounts();
    }, { owner: "board-counts", key: "refresh" });
  }
  function virtualRefreshTopic(n) {
    if (!boardLedger || n.isConnected === false) return;
    var k = topicKey(n);
    if (k === null) return;
    virtualInvalidateCounts(k);
    virtualDescribeNode(n);
  }
  function virtualDrainTransition(k) {
    virtualTransitionNodes.delete(k);
    if (boardLedger) boardLedger.endTransition("board:stub:" + k);
  }
  // A body whose collapsed board record is gone can never restore its history
  // spacers, so its cached whiteboard row strings are released with it.
  function virtualForgetHistory(k) {
    if (window.wbHistory && typeof window.wbHistory.forgetTopic === "function") window.wbHistory.forgetTopic(k, { force: true });
  }
  function scalarHistory(value) {
    try {
      var seen = new Set();
      function scalar(v) {
        if (!v || typeof v !== "object") return typeof v !== "function";
        if (v.nodeType || seen.has(v)) return false;
        seen.add(v);
        var ok = Object.keys(v).every(function (k) { return scalar(v[k]); });
        seen.delete(v); return ok;
      }
      return scalar(value) ? JSON.parse(JSON.stringify(value || null)) : null;
    } catch (_) { return null; }
  }
  function virtualEvict(k) {
    var rec = virtualStore.get(k), sec = virtualFindTopic(k);
    if (rec) virtualEvictedMeta.set(k, Object.assign({}, rec, { history: scalarHistory(rec.history), hash: rec.revision }));
    virtualStore.delete(k);
    virtualDrainTransition(k);
    virtualForgetHistory(k);
    if (sec) sec.setAttribute("data-wb-stub", "1");
    vpInvVirtual(k);
  }
  function virtualCacheProtected(k) {
    var sec = virtualFindTopic(k);
    return virtualTargets.has(k) || (sec && (virtualIsItemExempt(virtualDescribeFlags(sec), sec) || virtualHasAskItem(sec))) ||
      (typeof stubState !== "undefined" && stubState && stubState.want.has(k));
  }
  var boardBodyCache = boardLedger ? boardLedger.createByteCache("board", {
    name: "board-body-html", droppable: true, isProtected: virtualCacheProtected, onDrop: virtualEvict
  }) : new Map();
  function virtualGeneration() { return typeof BoardViewport !== "undefined" && BoardViewport.generation ? BoardViewport.generation() : undefined; }
  function virtualScalarMeta(k, roots, snap, sec) {
    var ids = Object.create(null), count = 0;
    function walk(n) {
      if (!n) return;
      count++;
      if (n.id) ids[n.id] = true;
      vpSlice.call(n.childNodes || []).forEach(walk);
      if (n.content) walk(n.content);
    }
    roots.forEach(walk);
    return Object.assign({}, snap || {}, { key: k, revision: sec.getAttribute("data-th"), generation: virtualGeneration(),
      height: sec.style && sec.style.minHeight || "", cursor: sec.getAttribute("data-cursor"),
      disclosureState: snap && snap.openDetails, draftState: snap && snap.answers,
      history: scalarHistory(snap && snap.history), hasStashed: false, stashed: null, children: null,
      wbUpdateMeta: typeof wbUpdateExtractScalarMeta === "function" ? wbUpdateExtractScalarMeta(roots) : null,
      ids: ids, nodeCount: count, hasAskItem: roots.some(virtualHasAskItem), hasProtectedBody: false });
  }
  // Live Selection reads (isCollapsed/anchorNode) can force a synchronous
  // layout, and this probe runs inside scroll-driven drains. selectionchange
  // keeps virtualSelectionLive current: false skips the read entirely, true
  // re-reads, null (no event yet) reads once. A stale false lasts at most until
  // the queued selectionchange task, and only for a selection the user just made
  // in a mounted, on-screen topic.
  var virtualSelectionLive = null;
  // The live non-collapsed Selection, or null without reading it when cached.
  function virtualLiveSelection() {
    if (virtualSelectionLive === false) return null;
    var sel = window.getSelection && window.getSelection();
    virtualSelectionLive = !!(sel && !sel.isCollapsed);
    return virtualSelectionLive ? sel : null;
  }
  function virtualHasSelection(s, sel = virtualLiveSelection()) {
    if (!sel) return false;
    if ((sel.anchorNode && s.contains(sel.anchorNode)) || (sel.focusNode && s.contains(sel.focusNode))) return true;
    for (var i = 0; i < sel.rangeCount; i++) {
      if (sel.getRangeAt(i).intersectsNode(s)) return true;
    }
    return false;
  }
  // Keep weak host identities even before trackRolling assigns an owner.
  // A host can acquire or change owners without a child-list mutation.
  function virtualHistoryHosts(n) {
    var hosts = n.querySelectorAll ? n.querySelectorAll(".wb-history") : [];
    return Array.from(hosts, function (h) {
      var live = h.querySelector(".history-live");
      return { ref: new WeakRef(h), owner: h._wbRollingOwner, live: live && new WeakRef(live), rows: 0, sizes: new WeakMap() };
    });
  }
  function virtualHistoryCurrent(st) {
    return st.hosts.every(function (h) {
      var host = h.ref.deref();
      return host && host._wbRollingOwner === h.owner && st.ref.deref().contains(host) &&
        (!h.rows || st.rolling || boardLedger.surfaceItemNodes("whiteboard", h.owner));
    });
  }
  function virtualReleaseHistory(st, next) {
    if (!st || !st.hosts.length) return;
    var kept = next && new Set(next.map(function (h) { return h.owner; })), sec = st.ref.deref();
    for (var h of st.hosts) {
      if (!h.owner || (kept && kept.has(h.owner))) continue;
      var host = h.ref.deref();
      // A graft can move this exact host to another connected topic before
      // the former section is pruned. Its stream key follows the host.
      if (host && host._wbRollingOwner === h.owner && host.isConnected && host.parentNode &&
          virtualTopicOf(host) !== sec && doc.body.contains(host)) continue;
      boardLedger.deleteSurfaceItemNodes("whiteboard", h.owner);
    }
  }
  function virtualCountRow(h, row) {
    var size = virtualRetainedNodes(row);
    h.sizes.set(row, size);
    h.rows += size;
  }
  // A filtered stream has a key before it can write. Seed that same key so
  // a first publication with no DOM changes simply replaces the subtotal.
  // A positive entry alone cannot tell us that a direct change was published.
  function virtualSyncHistory(st) {
    st.nodes = st.board;
    for (var h of st.hosts) {
      if (!h.owner) continue;
      if (h.added) {
        var live = h.live.deref();
        for (var row of h.added) {
          if (row.parentNode === live) virtualCountRow(h, row);
        }
        h.added = null;
      }
      st.nodes += h.rows;
      if (boardLedger.surfaceItemNodes("whiteboard", h.owner) !== h.rows)
        boardLedger.setSurfaceItemNodes("whiteboard", h.owner, h.rows);
    }
  }
  // Count retained text and template payloads, excluding the fragment itself.
  // For a structural history count, partition the same walk at direct rows.
  // This also works before the first publication. Gaps stay on the board.
  function virtualRetainedNodes(n, history) {
    var stack = [n], total = 0;
    while (stack.length) {
      var node = stack.pop(), split = history && history.get(node);
      if (node.nodeType !== 11) total++;
      if (node.content && node.content !== node) stack.push(node.content);
      var list = node.childNodes && node.childNodes.length ? node.childNodes : node.children || [];
      for (var i = 0; i < list.length; i++) {
        var child = list[i];
        if (split && virtualRollingRow(child)) virtualCountRow(split, child);
        else stack.push(child);
      }
    }
    return total;
  }
  function virtualDocked(n) {
    return !!(window.WsCards && window.WsCards.isDocked && window.WsCards.isDocked(n));
  }
  function virtualOverview(n) {
    return !!(n.hasAttribute("data-overview-live") || (n.closest && n.closest(".overview-preview-stage")));
  }
  function virtualLanding(key) {
    return typeof key === "string" && key.indexOf("t:") === 0 && virtualTargets.has(key.slice(2)) ||
      typeof boardLandingHoldsKey === "function" && boardLandingHoldsKey(key);
  }
  // virtualHoldTarget keeps topic k's body resident while an async jump loads
  // and lands it, and returns its release. Every other topic stays evictable.
  // The jump owns the load: a held stub never joins the batch loader.
  function virtualHoldTarget(k) {
    var held = virtualTargets, done = false;
    held.set(k, (held.get(k) || 0) + 1);
    virtualMarkExemptDirty(virtualFindTopic(k));
    return function () {
      if (done) return;
      done = true;
      var left = held.get(k) - 1;
      if (left > 0) held.set(k, left); else held.delete(k);
      if (left > 0 || held !== virtualTargets) return;
      var sec = virtualFindTopic(k);
      virtualMarkExemptDirty(sec);
      if (typeof stubAfterHold === "function") stubAfterHold(sec);
      virtualReclaim();
    };
  }
  function virtualCountCurrent(n, k, st) {
    return st && st.ref.deref() === n && (!st.structural || virtualCountDirty.has(k)) && st.rev === n.getAttribute("data-th") &&
      st.collapsed === n.hasAttribute("data-wb-virtual") && st.docked === virtualDocked(n) &&
      st.overviewLive === virtualOverview(n) && st.landing === virtualLanding("t:" + k) &&
      st.open === n.getAttribute("data-open-asks") && virtualHistoryCurrent(st);
  }
  function virtualTopicCounts(n, k, d, ask) {
    var st = virtualCountStamp.get(k), collapsed = n.hasAttribute("data-wb-virtual"), rev = n.getAttribute("data-th");
    var same = st && st.ref.deref() === n;
    if (same && !st.structural && st.rev === rev && st.collapsed === collapsed && st.ask === ask &&
        st.docked === d.docked && st.overviewLive === d.overviewLive && virtualHistoryCurrent(st)) {
      if (st.rolling) virtualSyncHistory(st);
      return st;
    }
    var hosts = virtualHistoryHosts(n);
    virtualReleaseHistory(st, hosts);
    if (!same) {
      virtualConsumeChanges(k, st);
      virtualCountStamp.set(k, st = { ref: new WeakRef(n), growth: 0 });
      if (virtualCountObserver) virtualCountObserver.observe(n, { subtree: true, childList: true, attributeFilter: [
        "data-open-asks", "data-overview-live", "data-max", "data-has-panel-max", "data-treply-open", "aria-pressed", "data-no"
      ] });
    }
    st.rev = rev; st.collapsed = collapsed; st.ask = ask;
    st.hosts = hosts;
    if (hosts.some(function (h) { return h.owner; })) {
      var history = new Map();
      hosts.forEach(function (h) { if (h.owner && h.live) history.set(h.live.deref(), h); });
      st.board = virtualRetainedNodes(n, history);
      virtualSyncHistory(st);
    } else st.nodes = st.board = collapsed ? virtualRetainedNodes(n) : boardLedger.countDomNodes(n);
    return st;
  }
  function virtualSyncLeases(n, d) {
    if (!boardLedger || n.isConnected === false || virtualPostPending.has(n)) return;
    if (virtualCountObserver) virtualRecordChanges(virtualCountObserver.takeRecords(), n);
    var reasons = [], k = topicKey(n), ask = virtualHasAskItem(n);
    // A history subtotal can publish inside virtualTopicCounts. Transfer
    // our share before either publication if it moves away from the limit,
    // otherwise publish the new count first to avoid a false recovery.
    var st = virtualCountStamp.get(k);
    if (st && st.growth && (st.growth < 0) === boardLedger.exhaustionState().connected) {
      virtualGrowth -= st.growth; st.growth = 0;
      virtualReserveGrowth();
    }
    st = virtualTopicCounts(n, k, d, ask);
    virtualConsumeChanges(k, st);
    st.docked = d.docked; st.overviewLive = d.overviewLive; st.landing = virtualLanding(d.key);
    st.open = n.getAttribute("data-open-asks");
    if (d.hasSelection && virtualHasSelection(n)) virtualSelectionKeys.add(k);
    [["docked", d.docked], ["overview-live", d.overviewLive], ["maximized", d.maximized], ["terminal", d.hasTerminal],
      ["focus-ime", d.hasActiveEdit], ["selection", d.hasSelection], ["open-ask", ask],
      ["nav-transaction", st.landing]].forEach(function (r) {
      if (r[1]) reasons.push({ reason: r[0], nodes: st.nodes });
    });
    if (d.hasActiveEdit) virtualEditLeased.add(n); else virtualEditLeased.delete(n);
    boardLedger.syncOwnerLeases("topic:" + k, "board", reasons);
    boardLedger.setSurfaceItemNodes("board", k, st.board);
    if (virtualReserved || virtualGrowth) virtualReserveGrowth();
  }
