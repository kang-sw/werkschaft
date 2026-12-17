  // --- board card virtualization & body store --------------------------------
  // Near/mounted membership is owned solely by BoardViewport (dashboard-board-gesture.js).
  // The selected-card store follows the shown session; BoardViewport rebinds it on bind().
  function anchorStoreKey() { return "ws.dashboard.board-card." + location.pathname + location.search.replace(/&anchor=[^&]*/, ""); }
  var ANCHOR_STORE = anchorStoreKey();
  var ANCHOR_BOT = 6;
  var anchorSized = { w: 0, h: 0, bar: 0, reply: 0, padTop: 0, inset: 0, bounded: false };
  var anchorCache = null, anchorUserScroll = 0;

  var VIRTUAL_NEAR_DEFAULT = 2, virtualNearSlots = VIRTUAL_NEAR_DEFAULT;
  var virtualEvictedMeta = new Map();
  var virtualStore = new Map(), virtualExemptSet = new Set(), virtualExemptDirty = new Set(), virtualHydrating = null;
  var virtualStats = { describes: 0, prunes: 0, fullReconciles: 0, deltaReconciles: 0, slotVisits: 0, frameIndexes: 0 };
  // Only the live ask stack protects bodies; historical answer rows do not.
  var VIRTUAL_ASK_SEL = '.wb-asks';
  var VIRTUAL_KEEP_ATTRS = {
    "data-wb-virtual": true, "data-wb-offwindow": true, "data-current": true, "data-anchor-cap": true,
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
      virtualMarkExemptDirty(virtualFindTopic(k));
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
  // Remember just the selection endpoints and the editor losing its caret.
  // selectionchange targets the document, including on release.
  var virtualSelectionKeys = new Set(), virtualLastEditor = null;
  function virtualSelectionChanged() {
    var sel = window.getSelection && window.getSelection(), touched = virtualSelectionKeys;
    virtualSelectionKeys = new Set();
    if (virtualLastEditor !== null) { touched.add(virtualLastEditor); virtualLastEditor = null; }
    virtualSelectionLive = !!(sel && !sel.isCollapsed);
    if (virtualSelectionLive) [sel.anchorNode, sel.focusNode].forEach(function (el) {
      var n = virtualTopicOf(el);
      if (n) { touched.add(topicKey(n)); virtualSelectionKeys.add(topicKey(n)); }
    });
    touched.forEach(function (k) {
      var st = virtualCountStamp.get(k);
      if (st) virtualMarkExemptDirty(st.ref.deref());
    });
  }
  if (doc.addEventListener) {
    doc.addEventListener("compositionstart", function (e) { virtualComposing = new WeakRef(e.target); virtualMarkExemptDirty(e.target); });
    doc.addEventListener("compositionend", function (e) { virtualComposing = null; virtualMarkExemptDirty(e.target); });
    ["focusin", "focusout", "input", "change", "selectionchange"].forEach(function (type) {
      doc.addEventListener(type, function (e) {
        if ((type === "input" || type === "selectionchange") && virtualTypingInLeased(e)) {
          // Skipped churn still invalidates the cache; the next probe re-reads.
          if (type === "selectionchange") virtualSelectionLive = true;
          return;
        }
        if (type === "selectionchange") { virtualSelectionChanged(); return; }
        var n = virtualTopicOf(e.target);
        if (n && type === "focusout") virtualLastEditor = topicKey(n);
        if (n) virtualMarkExemptDirty(n);
      });
    });
  }

  // Focus moves (focusin/focusout) and composition boundaries still refresh;
  // only caret/input churn inside an already focus-ime leased topic is skipped.
  function virtualTypingInLeased(e) {
    var act = doc.activeElement;
    if (!act || !(/^(INPUT|TEXTAREA)$/.test(act.tagName) || act.isContentEditable)) return false;
    var s = act.closest ? act.closest("section.topic[data-topic]") : null;
    if (!s || !virtualEditLeased.has(s)) return false;
    var t = e && e.target;
    return e.type !== "input" || !!(t && t.nodeType === 1 && s.contains(t));
  }
  function virtualMarkExemptDirty(n) {
    var s = virtualTopicOf(n);
    if (!s) return;
    if (virtualExemptSet.has(s)) virtualExemptDirty.add(s);
    var k = s.getAttribute("data-topic"), st = virtualCountStamp.get(k);
    if (st && st.ref.deref() === s && !virtualCountDirty.has(k)) {
      virtualCountDirty.add(k);
      virtualQueueCounts();
    }
  }
  function virtualIsItemExempt(it, node) {
    return !it || !it.isTopic || (node && node === virtualHydrating) || !!(it.docked || it.overviewLive || it.maximized || it.hasTerminal || it.hasActiveEdit || it.hasSelection || it.held);
  }
  function virtualHasActiveEdit(s) {
    if (!s) return false;
    if (virtualComposing && s.contains(virtualComposing.deref())) return true;
    var act = doc.activeElement;
    if (act && act !== s && s.contains && s.contains(act)) {
      var h = s.querySelector && s.querySelector(":scope > .tophead");
      if (!h || !h.contains(act) || /^(INPUT|TEXTAREA|SELECT)$/.test(act.tagName) || act.isContentEditable) return true;
    }
    if (!s.querySelectorAll) return false;
    var topic = s.getAttribute("data-topic"), popup = window.BoardPopupComposer && window.BoardPopupComposer.shared();
    if (popup && popup.isOpen() && popup.currentTarget().topic === topic) return true;
    if (window.WsTopicReply && window.WsTopicReply.isOpen() && window.WsTopicReply.activeTopic() === topic) return true;
    if (s.querySelector('.wb-treply[data-treply-open="1"], .wb-csr-conflict')) return true;
    var notes = window.WsBoardNotes, i;
    if (notes && (notes.has("topic:" + topic) || notes.entries("panel:").some(function (entry) { return entry.topic === topic && entry.text.trim(); }) || notes.entries("item:").some(function (entry) {
      return entry.text.trim() && (entry.topic === topic || !!s.querySelector('[data-id="' + vpEsc(entry.id) + '"]'));
    }))) return true;
    var fs = s.querySelectorAll("textarea, input[type='text'], input[type='search'], input:not([type])");
    for (i = 0; i < fs.length; i++) if (!(fs[i].closest && fs[i].closest(".tophead")) && fs[i].value && String(fs[i].value).trim()) return true;
    return !!s.querySelector('.opt[data-opt][aria-pressed="true"], label.ack > input:checked, label.ck > input:checked, [data-no]');
  }
  function virtualHasHeldFrame(s) {
    if (!s || !s.querySelectorAll) return false;
    var fs = s.querySelectorAll("iframe.doc-frame");
    for (var i = 0; i < fs.length; i++) {
      var f = fs[i];
      if (f.wbNext || f.wbOut || (window.WsBoardSelection && window.WsBoardSelection.frameActive(f)) || f === doc.activeElement || (typeof mpend !== "undefined" && mpend && mpend.frame === f)) return true;
    }
    return false;
  }
  // Pure exemption flags: no counting and no ledger writes (cache-pressure path).
  function virtualDescribeFlags(n) {
    virtualStats.describes++;
    var k = topicKey(n);
    if (k === null) return { key: anchorId(n), isTopic: false };
    return {
      key: "t:" + k, isTopic: true, collapsed: n.hasAttribute("data-wb-virtual"), held: virtualTargets.has(k),
      docked: virtualDocked(n), overviewLive: virtualOverview(n),
      maximized: !!(n.hasAttribute("data-max") || n.hasAttribute("data-has-panel-max") || (n.querySelector && n.querySelector("[data-max]"))),
      hasTerminal: !!(n.querySelector && n.querySelector(".xterm, .tm-host")),
      hasActiveEdit: virtualHasActiveEdit(n), hasSelection: virtualHasHeldFrame(n) || virtualHasSelection(n)
    };
  }
  function virtualTopicOf(n) {
    if (!n) return null;
    var el = n.nodeType === 1 ? n : n.parentNode;
    if (el && el.closest) return el.closest("section.topic[data-topic]");
    for (; el && el.nodeType === 1; el = el.parentNode) {
      if (el.hasAttribute && el.hasAttribute("data-topic") && el.classList && el.classList.contains && el.classList.contains("topic")) return el;
    }
    return null;
  }
  // Only board and closed-page children are canvas slots. Clip a range to
  // those sibling runs, skipping card bodies and unrelated pages entirely.
  function virtualRangeCards(range, selected) {
    var board = region("board"), start = range.startContainer, end = range.endContainer;
    if (!board || !range.intersectsNode(board)) return;
    function boundary(box, node, offset, after) {
      if (node === box) return box.childNodes[offset] || null;
      if (!box.contains(node)) return after ? null : box.firstChild;
      while (node.parentNode !== box) node = node.parentNode;
      return after ? node.nextSibling : node;
    }
    function collect(box) {
      var stop = boundary(box, end, range.endOffset, true);
      for (var n = boundary(box, start, range.startOffset, false); n && n !== stop; n = n.nextSibling) {
        if (n.nodeType !== 1) continue;
        if (n.classList.contains("closed-page")) collect(n);
        else if (n.hasAttribute("data-topic")) selected.add(n);
      }
    }
    collect(board);
  }
  // Pre-loop snapshot for applyFree: resolves selection, active element,
  // composing, and held-frame topics once before iterating over cards.
  function virtualExemptSnapshot() {
    var sel = virtualLiveSelection();
    var selTopic = sel ? virtualTopicOf(sel.anchorNode) : null;
    var selFocusTopic = sel ? virtualTopicOf(sel.focusNode) : null;
    var selected = new Set();
    if (selTopic) selected.add(selTopic);
    if (selFocusTopic) selected.add(selFocusTopic);
    if (sel) {
      var count = sel.rangeCount;
      if (count > 1 || !selTopic || selTopic !== selFocusTopic) {
        for (var i = 0; i < count; i++) {
          var range = sel.getRangeAt(i);
          if (!range.collapsed) virtualRangeCards(range, selected);
        }
      }
    }
    if (window.WsBoardSelection) window.WsBoardSelection.collectFrameTopics(selected);
    var act = doc && doc.activeElement, editTopic = null;
    if (act) {
      var actTopic = virtualTopicOf(act);
      if (actTopic && act !== actTopic) {
        var h = actTopic.querySelector && actTopic.querySelector(":scope > .tophead");
        if (!h || !h.contains(act) || /^(INPUT|TEXTAREA|SELECT|IFRAME)$/.test(act.tagName) || act.isContentEditable) editTopic = actTopic;
      }
    }
    var compTopic = virtualTopicOf(virtualComposing && virtualComposing.deref());
    var heldTopic = typeof mpend !== "undefined" && mpend && mpend.frame ? virtualTopicOf(mpend.frame) : null;
    var popup = window.BoardPopupComposer && window.BoardPopupComposer.shared ? window.BoardPopupComposer.shared() : null;
    var popupKey = popup && popup.isOpen && popup.isOpen() ? popup.currentTarget().topic : null;
    var replyKey = window.WsTopicReply && window.WsTopicReply.isOpen && window.WsTopicReply.isOpen() ? window.WsTopicReply.activeTopic() : null;
    return {
      selTopic: selTopic || selFocusTopic,
      editTopic: editTopic || compTopic || heldTopic,
      isParked: function (card) {
        if (!card || (card.hasAttribute && card.hasAttribute("data-overview-placeholder"))) return false;
        if (!card.hasAttribute || !card.hasAttribute("data-topic")) return true;
        if (card === virtualHydrating || virtualExemptSet.has(card)) return true;
        if (selected.has(card) || card === editTopic || card === compTopic || card === heldTopic) return true;
        if (popupKey || replyKey) {
          var k = topicKey(card);
          if (k === popupKey || k === replyKey) return true;
        }
        if (card.hasAttribute("data-overview-live") || card.hasAttribute("data-max") || card.hasAttribute("data-has-panel-max")) return true;
        if (card.parentNode && card.parentNode.classList && card.parentNode.classList.contains && card.parentNode.classList.contains("overview-preview-stage")) return true;
        if (window.WsCards && window.WsCards.isDocked && window.WsCards.isDocked(card)) return true;
        if (!card.hasAttribute("data-wb-virtual") && card.querySelector && card.querySelector(".xterm, .tm-host")) return true;
        return false;
      }
    };
  }
  function virtualDescribeNode(n) {
    var d = virtualDescribeFlags(n);
    if (d.isTopic) virtualSyncLeases(n, d);
    return d;
  }
  function virtualCaptureOpen(s) {
    if (!s || !s.querySelectorAll) return [];
    // A paired reply card is a div.entry-panel; the board's disclosure helper reads it.
    var h = s.querySelector(":scope > .tophead"), out = [], ls = s.querySelectorAll("details, div.entry-panel[data-key]");
    for (var i = 0; i < ls.length; i++) {
      var d = ls[i];
      if (!h || !h.contains(d)) out.push({ key: d.getAttribute("data-key") || "", id: d.id || "", idx: out.length, open: d.tagName === "DETAILS" ? !!d.open : wbPanelApi().isOpen(d) });
    }
    return out;
  }
  function virtualRestoreOpen(s, saved, o) {
    if (!s || !saved || !saved.length || !s.querySelectorAll) return;
    var st = !!(o && o.stashed), h = s.querySelector(":scope > .tophead"), byK = Object.create(null), byI = Object.create(null), byX = Object.create(null);
    saved.forEach(function (x) { if (x.key) byK[x.key] = x.open; else if (x.id) byI[x.id] = x.open; else byX[x.idx] = x.open; });
    var ls = s.querySelectorAll("details, div.entry-panel[data-key]"), bi = 0;
    for (var i = 0; i < ls.length; i++) {
      var d = ls[i]; if (h && h.contains(d)) continue;
      if (st && d.classList && (d.classList.contains("entry-panel") || d.classList.contains("system-run"))) { bi++; continue; }
      var k = d.getAttribute("data-key") || "", id = d.id || "", v = null;
      if (k && k in byK) v = !!byK[k]; else if (id && id in byI) v = !!byI[id]; else if (!st && !k && !id && bi in byX) v = !!byX[bi];
      if (v !== null) { if (d.tagName === "DETAILS") d.open = v; else wbPanelApi().setOpen(d, v); }
      bi++;
    }
  }
  function virtualHasAskItem(n) {
    return !!(n && n.nodeType === 1 && ((n.getAttribute && n.getAttribute("data-open-asks") === "true") || (n.matches && n.matches(VIRTUAL_ASK_SEL)) || (n.querySelector && n.querySelector(VIRTUAL_ASK_SEL))));
  }
  // Map insertion order is recency: collapse, stream stash and fetched stub install.
  // Protected and in-use bodies have a separate allowance from the idle LRU.
  var VIRTUAL_IDLE_BODIES = 20;
  function virtualStorePut(k, rec) {
    virtualStore.delete(k); virtualStore.set(k, rec);
    virtualReclaim(k);
  }
  function virtualJumpPending() {
    return !!(typeof boardJump === "function" && boardJump.attempt && boardJump.attempt.stubPending);
  }
  function virtualReclaim(inserted) {
    // Keep demand-loaded bodies findable through the synchronous jump retry.
    if (virtualStore.size <= VIRTUAL_IDLE_BODIES || virtualJumpPending()) return;
    var eligible = [];
    for (var pair of virtualStore) {
      var key = pair[0], r = pair[1], sec = virtualFindTopic(key);
      if (virtualLanding("t:" + key)) continue;
      var roots = (r.children || []).concat(r.stashed ? [r.stashed] : []);
      if (!sec || !sec.hasAttribute("data-wb-virtual") || virtualIsNearNode(sec) ||
          (typeof stubState !== "undefined" && stubState && (stubState.want.has(key) || stubState.mount.indexOf(sec) >= 0)) || virtualIsItemExempt(virtualDescribeFlags(sec), sec) || virtualHasAskItem(sec) ||
          roots.some(function (n) { return virtualHasAskItem(n) || (n.nodeType === 1 && (virtualHasActiveEdit(n) || virtualHasHeldFrame(n) || !!n.querySelector(".xterm, .tm-host, [data-max]"))); })) continue;
      eligible.push({ key: key, rec: r, sec: sec });
    }
    var excess = eligible.length - VIRTUAL_IDLE_BODIES;
    for (var candidate of eligible) {
      if (excess <= 0) break;
      if (candidate.key === inserted) continue;
      var key = candidate.key, r = candidate.rec, sec = candidate.sec;
      excess--;
      virtualEvict(key); boardBodyCache.delete(key);
      if (typeof boardJsonForget === "function") boardJsonForget(key);
    }
  }
  function virtualInstallStub(k, node, opts) {
    var liveSec = virtualFindTopic(k);
    if ((opts && opts.generation !== undefined && virtualGeneration() !== opts.generation) ||
        (opts && opts.revision && liveSec && liveSec.getAttribute("data-th") !== opts.revision)) return false;
    var html = opts && typeof opts.html === "string" ? opts.html : node && node.outerHTML;
    if (typeof html !== "string") return false;
    virtualDrainTransition(k);
    var meta = virtualEvictedMeta.get(k);
    virtualEvictedMeta.delete(k);
    var rec = virtualScalarMeta(k, [node], Object.assign({ scrollTop: 0, history: null, answers: null, frameH: null, openDetails: null }, meta || {}), node);
    rec.hasStashed = true;
    virtualStorePut(k, rec);
    boardBodyCache.set(k, { html: html, isFullSection: true, revision: rec.revision, generation: rec.generation }, { owner: "topic:" + k });
    // An oversized body may be evicted by its own insertion. Leave it
    // demand-only so flow settlement cannot fetch the same revision forever.
    var dropped = virtualEvictedMeta.get(k);
    if (dropped && dropped.excluded) dropped.oversized = rec.revision;
    if (opts && opts.transitionNode && boardBodyCache.has(k)) {
      var transitionNode = opts.transitionNode;
      virtualTransitionNodes.set(k, transitionNode);
      if (boardLedger) boardLedger.beginTransition("board:stub:" + k, transitionNode);
      // Hydrate may be skipped or paused; the parsed node is only a same-frame
      // shortcut, so the next write phase drains it either way.
      if (typeof wsWritePhase === "function") wsWritePhase(function () {
        if (virtualTransitionNodes.get(k) === transitionNode) virtualDrainTransition(k);
      }, { owner: "board-virtual", key: "transition-drain:" + k });
    }
    return true;
  }
  function virtualCaptureForCollapse(s, cold, preTop) {
    return {
      scrollTop: !cold && typeof preTop === "number" ? preTop : 0, // runs in PUBLISH: no layout read
      history: window.wbHistory && window.wbHistory.capture ? window.wbHistory.capture(s) : null,
      answers: typeof readAnswers === "function" ? readAnswers(s) : null,
      frameH: typeof frameHeights === "function" ? frameHeights(s) : null,
      openDetails: virtualCaptureOpen(s)
    };
  }
  function virtualCollapse(s, preDesc, o) {
    if (!s || s.nodeType !== 1 || !s.hasAttribute("data-topic") || s.hasAttribute("data-wb-virtual")) return false;
    var desc = preDesc || virtualDescribeFlags(s);
    if (virtualIsItemExempt(desc, s)) return false;
    var h = s.querySelector && s.querySelector(":scope > .tophead"), k = topicKey(s);
    if (!h || k === null) return false;
    var snap = o && o.snapshot ? o.snapshot : virtualCaptureForCollapse(s, !!(o && o.cold), o && o.preScrollTop);
    if (typeof doc.createElement !== "function") return false;
    window.wbLatestLog?.cancel?.(s);
    if (typeof unmountFrames === "function") unmountFrames(s);
    // Cold excluded bodies have no recency yet. Beyond the idle allowance
    // go straight to the demand stub, without serializing, indexing or
    // scanning the entire cache once per discarded body.
    var discard = o && o.excluded && virtualStore.size >= VIRTUAL_IDLE_BODIES && !virtualJumpPending();
    var raw = vpSlice.call(s.childNodes || []), ch = [], segments = [], kept = 0;
    for (var i = 0; i < raw.length; i++) {
      var n = raw[i];
      if (n === h || virtualHasAskItem(n) || (n.nodeType === 1 && (virtualHasActiveEdit(n) || virtualHasSelection(n)))) { kept++; continue; }
      ch.push(n);
      if (discard) continue;
      var html = n.nodeType === 3 ? String(n.textContent || "").replace(/&/g, "&amp;").replace(/</g, "&lt;") :
        n.nodeType === 8 ? "<!--" + String(n.data || "") + "-->" : null;
      if (html === null && (n.nodeType !== 1 || !("outerHTML" in n))) return false;
      segments.push({ html: html, beforeKeptIndex: kept });
    }
    if (!ch.length) return false;
    var rec = virtualScalarMeta(k, discard ? [] : ch, snap, s);
    if (o && o.excluded) rec.excluded = true;
    // A rolling write may have preceded the first board admission.
    var hosts = s.querySelectorAll(".wb-history"), ranges = [];
    for (var i = 0; i < ch.length; i++) {
      s.removeChild(ch[i]);
      if (window.wbHistory && typeof window.wbHistory.releasePending === "function") window.wbHistory.releasePending(ch[i]);
      // Serialize only after the detached history dropped its transient loading UI.
      if (!discard && segments[i].html === null) segments[i].html = ch[i].outerHTML;
    }
    for (var host of hosts) {
      if (s.contains(host)) continue;
      // Admission belongs exclusively to these segments. Recovery metadata
      // also survives pressure, fresh stubs and stream stashes, so cannot own it.
      if (!discard && host._wbRangeSettled) ranges.push([host.getAttribute("data-history"), host._wbRangeSettled]);
      if (!boardLedger || !host._wbRollingOwner) continue;
      if (o && o.excluded) o.excluded.sweep = true;
      if (boardLedger.surfaceItemNodes("whiteboard", host._wbRollingOwner))
        boardLedger.deleteSurfaceItemNodes("whiteboard", host._wbRollingOwner);
    }
    vpInvVirtual(k);
    virtualHoldHeight(s);
    if (typeof boardJsonForget === "function") boardJsonForget(k);
    s.setAttribute("data-wb-virtual", "1");
    virtualSyncLeases(s, desc);
    if (discard) {
      virtualStore.delete(k); boardBodyCache.delete(k);
      rec.hash = rec.revision;
      virtualEvictedMeta.set(k, rec);
      s.setAttribute("data-wb-stub", "1");
      if (Array.isArray(rec.history) && rec.history.some(function (h) { return h.evicted && h.evicted.length; })) virtualForgetHistory(k);
    } else {
      virtualEvictedMeta.delete(k);
      virtualStorePut(k, rec);
      boardBodyCache.set(k, { segments: segments, ranges: ranges, isFullSection: false, revision: rec.revision, generation: rec.generation }, { owner: "topic:" + k });
    }
    s.removeAttribute("data-wb-pending-frame");
    if (s.getAttribute("data-wb-offwindow") === "parked") BoardViewportDOM.hide(s, false);
    return true;
  }
  // A dehydrated card keeps its exact measured border-box height (the model's,
  // no layout read) until it hydrates, so mounting it collapsed moves nothing.
  function virtualHoldHeight(s) {
    var m = BoardViewport.model(), i = m.indexByKey.get(anchorId(s)), h = i === undefined || !m.measured[i] ? 0 : m.heights[i];
    s.style.boxSizing = h > 0 ? "border-box" : "";
    s.style.minHeight = h > 0 ? h + "px" : "";
  }
  function virtualHasPendingFrame(s) {
    if (!s || !s.querySelectorAll || (s.getAttribute && s.getAttribute("data-size") === "fold")) return false;
    var tdoc = null;
    for (var c = s.firstElementChild; c; c = c.nextElementSibling) {
      if (c.classList && c.classList.contains("tdoc") && !c.hidden) { tdoc = c; break; }
    }
    if (!tdoc || !tdoc.querySelectorAll) return false;
    var fs = tdoc.querySelectorAll(".doc-frame[data-srcdoc]");
    for (var i = 0; i < fs.length; i++) {
      var f = fs[i];
      if (f.classList && (f.classList.contains("doc-frame-next") || f.classList.contains("mockup-frame"))) continue;
      if (!f.style || !f.style.height) return true;
    }
    return false;
  }
  function virtualSyncPendingFrame(s) {
    if (!s || !s.removeAttribute) return;
    if (virtualHasPendingFrame(s)) {
      virtualHoldHeight(s);
      s.setAttribute("data-wb-pending-frame", "1");
    } else {
      s.removeAttribute("data-wb-pending-frame");
      s.style.boxSizing = s.style.minHeight = "";
    }
  }
  function virtualSyncAttrs(live, inc) {
    var keep = ["overview-here", "flash", "wb-stuck"].filter(function (c) { return live.classList && live.classList.contains(c); });
    live.className = inc.className;
    keep.forEach(function (c) { if (live.classList) live.classList.add(c); });
    vpSlice.call(live.attributes || []).forEach(function (a) { if (a.name !== "class" && !VIRTUAL_KEEP_ATTRS[a.name] && !inc.hasAttribute(a.name)) live.removeAttribute(a.name); });
    vpSlice.call(inc.attributes || []).forEach(function (a) { if (a.name !== "class" && !VIRTUAL_KEEP_ATTRS[a.name] && live.getAttribute(a.name) !== a.value) live.setAttribute(a.name, a.value); });
  }
  function virtualExcluded(s) { return s.hidden || s.hasAttribute("data-state-filtered"); }
  function virtualIsNearNode(s, slots) {
    if (!s) return true;
    if (virtualExcluded(s)) return false;
    var tight = typeof slots === "number";
    if (BoardViewport.free()) return BoardViewport.isNear(s, tight ? slots : undefined) || (!tight && virtualIsItemExempt(virtualDescribeFlags(s)));
    var list = typeof anchorCards === "function" ? anchorCards() : [];
    var idx = anchorCache && anchorCache.indexByNode ? anchorCache.indexByNode.get(s) : list.indexOf(s);
    if (idx === undefined || idx < 0) return true;
    var cur = typeof anchorCurrent === "function" ? (anchorCurrent() || list[0] || null) : (list[0] || null);
    var ci = cur ? (anchorCache && anchorCache.indexByNode ? anchorCache.indexByNode.get(cur) : list.indexOf(cur)) : 0;
    if (ci === undefined || ci < 0) ci = 0;
    if (Math.abs(idx - ci) <= (tight ? Math.max(0, slots) : virtualNearSlots)) return true;
    return !tight && !!anchorSized.bounded && virtualIsItemExempt(virtualDescribeFlags(s));
  }
  // The JSON patcher has proved every non-header branch unchanged. Preserve
  // serialized history (including expanded ranges) and the live placeholder.
  function virtualStashHeader(live, inc) {
    var k = topicKey(live), prior = live.getAttribute("data-th"), revision = inc.getAttribute("data-th");
    var rec = virtualStore.get(k) || virtualEvictedMeta.get(k), cached = boardBodyCache.get(k);
    var head = live.querySelector(":scope > .tophead"), incoming = inc.querySelector(":scope > .tophead");
    if (!head || !incoming || !prior || !revision || k === null || k !== topicKey(inc) ||
        !live.hasAttribute("data-wb-virtual") ||
        (rec && (rec.revision !== prior || rec.generation !== virtualGeneration())) ||
        (cached && (!rec || cached.revision !== prior || cached.generation !== rec.generation))) return false;
    virtualDrainTransition(k);
    if (rec) {
      rec.revision = revision;
      if (rec.hash === prior) rec.hash = revision;
      if (rec.oversized === prior) rec.oversized = revision;
    }
    if (cached) {
      var body = Object.assign({}, cached, { revision: revision });
      // A full-section stash also serves offscreen search. Refresh its
      // canonical string without parsing or materializing a detached body.
      if (body.isFullSection) body.html = boardJsonCtrl.assembleTopic(k);
      // The history epoch, route and incarnation still own admission. Only
      // advance the exact old topic suffix on ranges in these same segments.
      if (body.ranges) body.ranges = body.ranges.map(function (pair) {
        var binding = pair[1];
        return typeof binding === "string" && binding.endsWith("\n" + prior) ?
          [pair[0], binding.slice(0, -prior.length) + revision] : pair;
      });
      boardBodyCache.set(k, body, { owner: "topic:" + k });
    }
    // Carry only server attributes. Height, filter state and rail offsets
    // belong to the live placeholder and must survive this write.
    ["style", "hidden", "data-wb-stub", "data-wb-fold-owner"].forEach(function (name) {
      if (live.hasAttribute(name)) inc.setAttribute(name, live.getAttribute(name));
    });
    virtualSyncAttrs(live, inc);
    if (head.hasAttribute("style")) incoming.setAttribute("style", head.getAttribute("style"));
    virtualSyncAttrs(head, incoming);
    head.replaceChildren.apply(head, vpSlice.call(incoming.childNodes));
    if (window.WsCards) window.WsCards.decorate(live);
    vpBindSec(head);
    fmtTimes(head);
    vpInvVirtual(k);
    return true;
  }
  function virtualStashUpdate(live, inc, headerOnly) {
    if (headerOnly) return virtualStashHeader(live, inc);
    if (!inc || typeof inc.outerHTML !== "string") return false;
    if (!live || !inc || !live.hasAttribute("data-wb-virtual") || !anchorSized.bounded || virtualIsNearNode(live)) return false;
    var k = topicKey(live); if (k === null) return false;
    virtualDrainTransition(k);
    var closed = !!(live.classList && !live.classList.contains("closed") && inc.classList && inc.classList.contains("closed"));
    var rec = virtualStore.get(k) || virtualEvictedMeta.get(k) || { children: null, scrollTop: 0, history: null, answers: null, frameH: null, openDetails: null, stashed: null };
    if (closed) {
      if (typeof forgetOpen === "function") {
        forgetOpen(live); forgetOpen(inc);
        if (rec.stashed) forgetOpen(rec.stashed);
        if (rec.children) rec.children.forEach(function (c) { if (c && c.nodeType === 1) forgetOpen(c); });
      }
      rec.openDetails = null;
    }
    var oldH = live.querySelector && live.querySelector(":scope > .tophead"), ans = oldH && typeof readAnswers === "function" ? readAnswers(oldH) : null;
    virtualSyncAttrs(live, inc);
    var newH = inc.querySelector && inc.querySelector(":scope > .tophead");
    if (oldH && newH) {
      live.replaceChild(newH.cloneNode(true), oldH);
      if (ans && Object.keys(ans).length) {
        if (typeof writeAnswers === "function") writeAnswers(live, ans);
        if (typeof bindCapsuleNotes === "function") bindCapsuleNotes(live);
      }
    }
    var curH = live.querySelector && live.querySelector(":scope > .tophead");
    vpSlice.call(live.childNodes || []).forEach(function (c) { if (c !== curH) live.removeChild(c); });
    vpSlice.call(inc.childNodes || []).forEach(function (c) { if (c !== newH && virtualHasAskItem(c)) live.appendChild(c.cloneNode(true)); });
    vpBindSec(live);
    if (typeof fmtTimes === "function") fmtTimes(live);
    rec = virtualScalarMeta(k, [inc], rec, inc); rec.hasStashed = true;
    virtualEvictedMeta.delete(k); live.removeAttribute("data-wb-stub");
    virtualRefreshTopic(live);
    virtualStorePut(k, rec);
    boardBodyCache.set(k, { html: inc.outerHTML, isFullSection: true, revision: rec.revision, generation: rec.generation }, { owner: "topic:" + k });
    vpInvVirtual(k);
    return true;
  }
  function virtualTakeCollapsed(k) {
    if (k === null || k === undefined) return null;
    var rec = virtualStore.get(k) || null;
    virtualDrainTransition(k);
    virtualStore.delete(k); boardBodyCache.delete(k); virtualReleaseCounts(k); vpInvVirtual(k);
    return rec;
  }
  function virtualDropCollapsed(k) {
    if (k === null || k === undefined) return;
    virtualDrainTransition(k); virtualStore.delete(k); boardBodyCache.delete(k); virtualEvictedMeta.delete(k);
    virtualReleaseCounts(k); virtualForgetHistory(k); vpInvVirtual(k);
  }
  function boardResidencyPaused(sec, paused) {
    var gen = virtualGeneration();
    function apply() {
      if (gen !== virtualGeneration() || sec.isConnected === false || !sec.hasAttribute("data-wb-virtual")) return;
      var btn = sec.querySelector(".wb-residency-load");
      if (!paused) {
        sec.removeAttribute("data-wb-residency-paused");
        if (btn) { btn.parentNode.removeChild(btn); virtualRefreshTopic(sec); }
        return;
      }
      if (!boardLedger || boardLedger.canAutoExpand("board")) return;
      sec.setAttribute("data-wb-residency-paused", "1");
      if (btn) return;
      btn = doc.createElement("button"); btn.type = "button"; btn.className = "wb-residency-load";
      btn.textContent = "Load topic"; btn.setAttribute("aria-label", "Load topic");
      btn.addEventListener("click", function () {
        function load() { virtualHydrate(sec, { immediate: true, manual: true }); }
        if (typeof wsWritePhase === "function") wsWritePhase(load); else load();
      });
      sec.appendChild(btn);
      virtualRefreshTopic(sec);
    }
    if (typeof wsWritePhase === "function") wsWritePhase(apply); else apply();
  }
  var virtualResetting = false, virtualWasPaused = !!(boardLedger && !boardLedger.canAutoExpand("board"));
  if (boardLedger) boardLedger.onExhaustionChange(function () {
    var paused = !boardLedger.canAutoExpand("board"), resumeNeeded = virtualWasPaused && !paused;
    virtualWasPaused = paused;
    if (!resumeNeeded || virtualResetting) return;
    var gen = virtualGeneration();
    function resume() {
      if (gen !== virtualGeneration()) return;
      var keys = new Set(Array.from(virtualStore.keys()).concat(Array.from(virtualEvictedMeta.keys())));
      keys.forEach(function (k) { var sec = virtualFindTopic(k); if (sec) boardResidencyPaused(sec, false); });
      if (typeof boardStubs === "function") boardStubs().forEach(function (sec) { boardResidencyPaused(sec, false); });
      virtualReconcile({ full: true });
      if (typeof boardStubSchedule === "function") boardStubSchedule(0);
    }
    if (typeof wsWritePhase === "function") wsWritePhase(resume); else resume();
  });
  function virtualHydratePost(secs, o) {
    var list = Array.isArray(secs) ? secs : (secs ? [secs] : []);
    if (!list.length) return;
    var immAll = !!(o && o.immediate), immSet = o && o.immediateSet;
    var deferred = !!(o && o.deferred);
    var queueRich = function (s, k) {
      var run = function () {
        if (s && s.isConnected === false) return;
        if (typeof mermaid === "function") mermaid([s]);
        if (typeof math === "function") math([s]);
      };
      if (deferred && typeof wsWritePhase === "function") wsWritePhase(run, { owner: "board-virtual", key: "rich:" + (k !== null ? k : "") });
      else run();
    };
    for (var i = 0; i < list.length; i++) {
      var s = list[i];
      virtualPostPending.delete(s);
      if (!s || (deferred && s.isConnected === false)) continue;
      var imm = immAll || !!(immSet && immSet.has(s)), k = topicKey(s);
      if (typeof watchBoard === "function") watchBoard(s);
      if (typeof bandBoard === "function") bandBoard(s);
      if (imm && typeof mountFrames === "function") mountFrames(s);
      else if (typeof mountFramesPaced === "function") mountFramesPaced(s);
      if (typeof fmtTimes === "function") fmtTimes(s);
      if (window.WsCards && window.WsCards.decorate) window.WsCards.decorate(s);
      virtualRefreshTopic(s);
      queueRich(s, k);
    }
    if (window.wbRail && window.wbRail.refresh) window.wbRail.refresh();
  }
  function virtualHydrate(s, o) {
    if (typeof s === "string") s = virtualFindTopic(s);
    if (!s || !s.hasAttribute || !s.hasAttribute("data-wb-virtual")) return false;
    var k = topicKey(s);
    // A filter can change between the viewport plan and a paced mount.
    // Explicit loads (including navigation and manual recovery) still win.
    if (o && (o.fromReconcile || o.deferPost) && virtualExcluded(s) && !o.manual &&
        !(o.deferPost && (o.immediate || (typeof stubState !== "undefined" && stubState && stubState.want.has(k))))) return false;
    var rec = k !== null ? virtualStore.get(k) : null;
    // In flow mode even the first visible card can be automatic on unfilter.
    var flow = o && o.fromReconcile && !o.manual && rec && rec.excluded && !BoardViewport.bounded();
    if (o && o.fromReconcile && !o.manual && (flow || !o.immediate) && boardLedger && !boardLedger.canAutoExpand("board") &&
        !s.hasAttribute("data-overview-live") && !virtualIsItemExempt(virtualDescribeFlags(s), s)) {
      boardResidencyPaused(s, true); return false;
    }
    var cached = boardBodyCache.get(k);
    var stale = rec && rec.generation !== undefined && rec.generation !== virtualGeneration() ||
      cached && cached.revision && s.getAttribute("data-th") && cached.revision !== s.getAttribute("data-th");
    if (stale || !cached && !(rec && (rec.children || rec.stashed))) {
      if (rec) virtualEvict(k);
      boardBodyCache.delete(k);
      s.setAttribute("data-wb-stub", "1");
      if (!flow && !virtualTargets.has(k) && typeof boardStubWant === "function") boardStubWant(s, { manual: !!(o && o.manual), immediate: !!(o && o.immediate) });
      return false;
    }
    var upd = !(o && o.fromReconcile) && !s.hasAttribute("data-overview-live") && !BoardScroll.applying() ? BoardScroll.beginUpdate("hydrate") : null;
    var prevHydrating = virtualHydrating;
    virtualHydrating = s;
    try {
      var rec = k !== null ? virtualStore.get(k) : null;
      s.removeAttribute("data-wb-virtual");
      s.removeAttribute("data-wb-residency-paused");
      var loadButton = s.querySelector(".wb-residency-load");
      if (loadButton && loadButton.parentNode) loadButton.parentNode.removeChild(loadButton);
      if (k !== null) { virtualStore.delete(k); vpInvVirtual(k); }
      if (!virtualIsNearNode(s)) virtualExemptSet.add(s);
      if (!rec) { s.removeAttribute("data-wb-pending-frame"); s.style.boxSizing = s.style.minHeight = ""; return false; }
      var imm = !!(o && o.immediate), h = s.querySelector && s.querySelector(":scope > .tophead");
      if (cached) {
        var tpl = doc.createElement("template"), transition = "board:hydrate:" + k;
        try {
          if (cached.isFullSection) {
            var full = virtualTransitionNodes.get(k);
            if (!full) { tpl.innerHTML = cached.html; full = tpl.content.firstElementChild; }
            if (boardLedger) boardLedger.beginTransition(transition, full);
            var sh = full && full.querySelector(":scope > .tophead");
            var asks = vpSlice.call(s.childNodes || []).filter(function (c) { return c !== h && virtualHasAskItem(c); });
            vpSlice.call(s.childNodes || []).forEach(function (c) { if (c !== h && asks.indexOf(c) < 0) s.removeChild(c); });
            vpSlice.call(full && full.childNodes || []).forEach(function (c) {
              if (c !== sh) s.appendChild(virtualHasAskItem(c) && asks.length ? asks.shift() : c);
            });
          } else {
            var keptNodes = vpSlice.call(s.childNodes || []);
            var ranges = cached.ranges && cached.ranges.length && cached.revision && cached.revision === s.getAttribute("data-th")
              ? new Map(cached.ranges) : null;
            cached.segments.forEach(function (seg) {
              tpl.innerHTML = seg.html;
              if (boardLedger) boardLedger.beginTransition(transition, tpl);
              tpl.content.querySelectorAll(".wb-history").forEach(function (host) {
                // Only serialized segments defer height sampling. A fresh stub still binds cold.
                host._wbCachedHeightPending = true;
                if (ranges) host._wbRangeSettled = ranges.get(host.getAttribute("data-history"));
              });
              vpSlice.call(tpl.content.childNodes || []).forEach(function (n) { s.insertBefore(n, keptNodes[seg.beforeKeptIndex] || null); });
            });
          }
        } finally { virtualDrainTransition(k); if (boardLedger) boardLedger.endTransition(transition); }
        boardBodyCache.delete(k);
        virtualRestoreOpen(s, rec.openDetails || rec.disclosureState, { stashed: !!cached.isFullSection });
        if (window.wbHistory) { window.wbHistory.init(s); if (rec.history) window.wbHistory.restore(s, rec.history); }
        if (rec.answers && typeof writeAnswers === "function") writeAnswers(s, rec.answers);
        if (rec.frameH && typeof setFrameHeights === "function") setFrameHeights(s, rec.frameH);
        vpBindSec(s);
        if (typeof indexFrames === "function") indexFrames(s);
        if (typeof sweepOutImgs === "function") sweepOutImgs(s);
        if (typeof bindCapsuleNotes === "function") bindCapsuleNotes(s);
        if (typeof restoreOpen === "function") restoreOpen(s);
        if (typeof applySent === "function") applySent(true, s);
        s.removeAttribute("data-wb-stub");
      } else if (rec.stashed) {
        vpSlice.call(s.childNodes || []).forEach(function (c) { if (c !== h) s.removeChild(c); });
        var sh = rec.stashed.querySelector && rec.stashed.querySelector(":scope > .tophead");
        vpSlice.call(rec.stashed.childNodes || []).forEach(function (c) { if (c !== sh) s.appendChild(c); });
        if (window.wbHistory) { window.wbHistory.init(s); if (rec.history) window.wbHistory.restore(s, rec.history); }
        virtualRestoreOpen(s, rec.openDetails, { stashed: true });
        if (typeof restoreOpen === "function") restoreOpen(s);
        if (typeof sweepOutImgs === "function") sweepOutImgs(s);
        if (rec.frameH && typeof setFrameHeights === "function") setFrameHeights(s, rec.frameH);
        if (rec.answers && typeof writeAnswers === "function") writeAnswers(s, rec.answers);
        if (typeof indexFrames === "function") indexFrames(s);
        vpBindSec(s);
        if (typeof bindCapsuleNotes === "function") bindCapsuleNotes(s);
        if (typeof applySent === "function") applySent(true, s);
      } else if (rec.children) {
        for (var i = 0; i < rec.children.length; i++) s.appendChild(rec.children[i]);
        virtualRestoreOpen(s, rec.openDetails);
        if (typeof indexFrames === "function") indexFrames(s);
        vpBindSec(s);
      }
      // Stub settlement can reconcile inside the batch. Count only after decoration at commit.
      if (o && o.deferPost) virtualPostPending.add(s);
      else virtualHydratePost([s], { immediate: imm });
      virtualSyncPendingFrame(s);
      if (rec.scrollTop) s.scrollTop = rec.scrollTop;
      if (typeof stubState !== "undefined" && stubState) {
        stubState.want.delete(k);
        if (stubState.manual) stubState.manual.delete(k);
        if (stubState.wantImmediate) stubState.wantImmediate.delete(k);
      }
      if (typeof boardJsonAdopt === "function") boardJsonAdopt(s);
      if (upd) BoardScroll.applyGeometryDelta("hydrate");
      return true;
    } finally { try { if (upd) BoardScroll.commitUpdate(upd); } finally { virtualHydrating = prevHydrating; } }
  }
  function virtualNodeContainsId(n, id) {
    if (!n || (n.nodeType !== 1 && n.nodeType !== 11)) return false;
    if (n.nodeType === 1 && n.id === id) return true;
    if (n.querySelector && n.querySelector("#" + vpEsc(id))) return true;
    var ts = n.querySelectorAll ? n.querySelectorAll("template") : [];
    for (var i = 0; i < ts.length; i++) if (ts[i].content && virtualNodeContainsId(ts[i].content, id)) return true;
    return false;
  }
  function virtualFindTopic(k) {
    if (k === null || k === undefined) return null;
    var b = typeof region === "function" ? region("board") : null;
    var hit = b && b.querySelector ? b.querySelector('section.topic[data-topic="' + vpEsc(k) + '"]') : null;
    if (hit) return hit;
    var pv = doc.querySelector ? doc.querySelector('.overview-preview-stage > section.topic[data-topic="' + vpEsc(k) + '"]') : null;
    if (pv) return pv;
    var anc = typeof anchorNode === "function" ? anchorNode("t:" + k) : null;
    return anc && !anc.hasAttribute("data-overview-placeholder") ? anc : null;
  }
  function virtualHydrateForTarget(id) {
    if (!id) return false;
    var live = $(id);
    if (live) return live.hasAttribute && live.hasAttribute("data-wb-virtual") ? virtualHydrate(live, { immediate: true }) : false;
    var found = null;
    virtualStore.forEach(function (r, k) {
      if (found !== null) return;
      if (r.ids && r.ids[id]) { found = k; return; }
      if (r.stashed && virtualNodeContainsId(r.stashed, id)) { found = k; return; }
      if (r.children) for (var i = 0; i < r.children.length; i++) if (virtualNodeContainsId(r.children[i], id)) { found = k; return; }
    });
    var s = found !== null ? virtualFindTopic(found) : null;
    return s ? virtualHydrate(s, { immediate: true }) : false;
  }
  function virtualSearchRoots(t) {
    var k = typeof t === "string" ? t : topicKey(t), r = k !== null && k !== undefined ? virtualStore.get(k) : null;
    if (!r) return [];
    var cached = boardBodyCache.get(k);
    if (!cached) return [];
    var tpl = doc.createElement("template");
    tpl.innerHTML = cached.isFullSection ? cached.html : cached.segments.map(function (seg) { return seg.html; }).join("");
    return vpSlice.call(tpl.content.childNodes || []);
  }
  function virtualDrainSteps(steps) {
    var next;
    do { next = steps.next(); } while (!next.done);
    return next.value;
  }
  function virtualExternalTopics() {
    var topics = new Set();
    function add(n) { if (n && n.isConnected !== false && topicKey(n) !== null) topics.add(n); }
    if (window.WsCards && window.WsCards.docked) window.WsCards.docked().forEach(add);
    if (doc.querySelectorAll) doc.querySelectorAll(".overview-preview-stage > section.topic[data-topic]").forEach(add);
    if (window.WsOverview && window.WsOverview.previewNode) add(window.WsOverview.previewNode());
    return topics;
  }
  // Membership is independent of admission: a live owner keeps its key on
  // every prune, but only a new section or a change of owner needs a scan.
  // Already queued mutations stay on the bounded count queue.
  function virtualAdmit(n) {
    if (!boardLedger || n.isConnected === false || virtualPostPending.has(n)) return;
    var k = topicKey(n);
    if (k !== null && !virtualCountCurrent(n, k, virtualCountStamp.get(k))) virtualDescribeNode(n);
  }
  function* virtualAdmitExcluded() {
    if (!boardLedger || !anchorCache) return;
    var pending = typeof stubState !== "undefined" && stubState, mounts = pending && new Set(pending.mount);
    var batch = { sweep: false };
    for (var n of anchorCache.excluded) {
      yield;
      if (n.isConnected === false || virtualPostPending.has(n) || !virtualExcluded(n)) continue;
      var k = topicKey(n), st = virtualCountStamp.get(k);
      if (k === null || virtualCountCurrent(n, k, st)) continue;
      var d = virtualDescribeFlags(n);
      // Existing bodies can have an outstanding count or a pending stream
      // publication. Only collapse a new, unprotected section on admission.
      if ((!st || st.ref.deref() !== n) && !d.collapsed && !virtualLanding(d.key) && !virtualHasAskItem(n) &&
          !(pending && (pending.want.has(k) || mounts.has(n))) &&
          virtualCollapse(n, d, { cold: true, excluded: batch })) continue;
      virtualSyncLeases(n, d);
    }
    // Cancel detached hosts' pending rolling reads together. Otherwise
    // each disconnected read independently schedules a document sweep.
    if (batch.sweep && window.wbHistory && window.wbHistory.sweep) window.wbHistory.sweep();
  }
  function virtualPrune(pKeys) { return virtualDrainSteps(virtualPruneSteps(pKeys)); }
  function* virtualPruneSteps(pKeys) {
    virtualStats.prunes++; anchorCache = null;
    virtualExemptSet.forEach(function (n) { if (!n || !n.isConnected) virtualExemptSet.delete(n); });
    virtualExemptDirty.forEach(function (n) { if (!n || !n.isConnected || !virtualExemptSet.has(n)) virtualExemptDirty.delete(n); });
    var p = new Set(pKeys instanceof Set || Array.isArray(pKeys) ? pKeys : []);
    if (!(pKeys instanceof Set) && !Array.isArray(pKeys)) {
      var b = typeof region === "function" ? region("board") : null;
      var list = typeof anchorCards === "function" ? anchorCards(true) : [];
      var topics = b && b.querySelectorAll ? b.querySelectorAll("section.topic[data-topic]") : list;
      for (var t of topics) {
        var key = topicKey(t);
        if (key !== null) { p.add(key); virtualAdmit(t); }
        yield;
      }
      list.forEach(function (t) { var k = topicKey(t); if (k !== null) p.add(k); });
    }
    for (var t of virtualExternalTopics()) {
      p.add(topicKey(t));
      virtualAdmit(t);
      yield;
    }
    var pruned = 0;
    var keys = Array.from(virtualStore.keys());
    for (var k of keys) { if (!p.has(k)) { virtualDropCollapsed(k); pruned++; } yield; }
    for (var k of Array.from(virtualEvictedMeta.keys())) { if (!p.has(k)) virtualEvictedMeta.delete(k); yield; }
    for (var k of Array.from(virtualCountStamp.keys())) { if (!p.has(k)) virtualReleaseCounts(k); yield; }
    return pruned;
  }
  function virtualBatchCollapse(nodes, cold) { return virtualDrainSteps(virtualBatchCollapseSteps(nodes, cold)); }
  function* virtualBatchCollapseSteps(nodes, cold) {
    var plan = [], i, chg = false;
    for (i = 0; i < nodes.length; i++) {
      yield;
      var n = nodes[i];
      if (n.isConnected === false) continue;
      // A manual load can be the only fill while paused. Let it publish
      // before a bounded reconcile can collapse its off-window body again.
      if (virtualPostPending.has(n) && boardLedger && !boardLedger.canAutoExpand("board")) continue;
      var d = virtualDescribeFlags(n);
      if (!d.isTopic) { virtualExemptSet.delete(n); continue; }
      if (virtualIsItemExempt(d, n)) {
        if (boardLedger) virtualSyncLeases(n, d);
        if (!d.held && !d.docked && !d.overviewLive && !d.maximized && !d.hasTerminal && window.wbHistory && typeof window.wbHistory.evictOffscreen === "function") window.wbHistory.evictOffscreen(n, { offscreenTopic: true, force: true });
        virtualExemptSet.add(n);
        if (n.getAttribute && n.getAttribute("data-wb-offwindow") === "hidden" && typeof BoardViewportDOM !== "undefined" && BoardViewportDOM.hide) BoardViewportDOM.hide(n, true);
        if (d.collapsed) plan.push({ n: n, hyd: true });
        continue;
      }
      virtualExemptSet.delete(n);
      if (virtualHasAskItem(n) && window.wbHistory && typeof window.wbHistory.evictOffscreen === "function") window.wbHistory.evictOffscreen(n, { offscreenTopic: true, force: true });
      if (d.collapsed) virtualSyncLeases(n, d);
      else plan.push({ n: n, d: d, snap: virtualCaptureForCollapse(n, !!cold) });
    }
    for (i = 0; i < plan.length; i++) {
      yield;
      var p = plan[i];
      if (p.n.isConnected === false) continue;
      if (p.hyd) { if (virtualHydrate(p.n, { immediate: false, fromReconcile: true })) chg = true; }
      else if (virtualCollapse(p.n, p.d, { snapshot: p.snap })) chg = true;
      else if (boardLedger) virtualDescribeNode(p.n);
    }
    return chg;
  }
  function virtualReconcileNear(n, cur, delta) {
    if (!n || n.isConnected === false || !n.hasAttribute || !n.hasAttribute("data-topic")) return false;
    if (n.hasAttribute("data-wb-virtual") && virtualHydrate(n, { immediate: n === cur, fromReconcile: true })) return true;
    if (boardLedger) {
      var k = topicKey(n);
      if (!delta || !virtualCountCurrent(n, k, virtualCountStamp.get(k))) virtualDescribeNode(n);
    }
    return false;
  }
  // Flow has no mounted set. Ask the loader once after accounting for
  // visible topics. Settlement returns here after each automatic batch.
  function* virtualAdmitFlow(list, hidden) {
    var load = false;
    for (var n of list) {
      yield;
      var k = topicKey(n);
      if (k === null || n.isConnected === false) continue;
      var meta = virtualEvictedMeta.get(k);
      if (!hidden && meta && meta.excluded && !virtualExcluded(n)) {
        if (boardLedger.canAutoExpand("board")) load = true;
        else if (!n.hasAttribute("data-wb-residency-paused")) boardResidencyPaused(n, true);
      }
      virtualDescribeNode(n);
    }
    if (load && typeof boardStubFlow === "function") boardStubFlow();
  }
  // Stub settlement resumes a full pass only while its frame budget and
  // generation hold; ordinary callers retain their synchronous path.
  function* virtualFullReconcileSteps(o) {
    if (typeof dialScrubbing !== "undefined" && dialScrubbing && !o.force) return false;
    var bnd = BoardViewport.bounded();
    var list = typeof anchorCards === "function" ? anchorCards(true) : [];
    var cur = typeof anchorCurrent === "function" ? (anchorCurrent() || list[0] || null) : (list[0] || null), chg = false;
    yield* virtualAdmitExcluded();
    if (!bnd) {
      virtualExemptSet.clear(); virtualExemptDirty.clear();
      var hid = typeof boardRevealHidden === "function" && boardRevealHidden();
      var excluded = new Set(anchorCache && anchorCache.excluded);
      for (var k of Array.from(virtualStore.keys())) {
        yield;
        var s = virtualFindTopic(k);
        if (s && !excluded.has(s) && (!hid || virtualIsNearNode(s)) && virtualHydrate(s, { immediate: s === cur, fromReconcile: true })) chg = true;
      }
      if (boardLedger) yield* virtualAdmitFlow(list, hid);
      yield* virtualPruneSteps();
      return chg;
    }
    var near = o.nearSet || (BoardViewport.free() ? BoardViewport.mountedSet() : null);
    if (!near) {
      near = new Set();
      for (var nd of list) { yield; if (virtualIsNearNode(nd)) near.add(nd); }
    }
    virtualStats.fullReconciles++; virtualExemptSet = new Set(); virtualExemptDirty = new Set();
    var off = [];
    for (var nd of list) {
      yield;
      virtualStats.slotVisits++;
      if (!nd || !nd.hasAttribute || !nd.hasAttribute("data-topic")) continue;
      if (near.has(nd)) { if (virtualReconcileNear(nd, cur)) chg = true; }
      else off.push(nd);
    }
    if (off.length && (yield* virtualBatchCollapseSteps(off, !!o.cold))) chg = true;
    yield;
    var lp = doc.querySelector && doc.querySelector(".overview-preview-stage > section.topic[data-wb-virtual]");
    if (lp && virtualHydrate(lp, { immediate: true, fromReconcile: true })) chg = true;
    if (o.prune) yield* virtualPruneSteps();
    else if (boardLedger) for (var n of virtualExternalTopics()) { yield; virtualAdmit(n); }
    return chg;
  }
  // Applies body hydration/collapse strictly from BoardViewport's mounted set.
  function virtualReconcile(o) {
    if (o && o.full) {
      var steps = virtualFullReconcileSteps(o);
      return o.resumable ? steps : virtualDrainSteps(steps);
    }
    if (typeof dialScrubbing !== "undefined" && dialScrubbing && !(o && o.force)) return false;
    var bnd = BoardViewport.bounded();
    var list = typeof anchorCards === "function" ? anchorCards() : [];
    var cur = typeof anchorCurrent === "function" ? (anchorCurrent() || list[0] || null) : (list[0] || null), chg = false;
    if (boardLedger && !(o && o.leaving)) virtualDrainSteps(virtualAdmitExcluded());
    if (!bnd) {
      virtualExemptSet.clear(); virtualExemptDirty.clear();
      var hid = typeof boardRevealHidden === "function" && boardRevealHidden();
      var excluded = new Set(anchorCache && anchorCache.excluded);
      Array.from(virtualStore.keys()).forEach(function (k) { var s = virtualFindTopic(k); if (s && !excluded.has(s) && (!hid || virtualIsNearNode(s)) && virtualHydrate(s, { immediate: s === cur, fromReconcile: true })) chg = true; });
      if (boardLedger && !(o && o.leaving)) {
        virtualDrainSteps(virtualAdmitFlow(list, hid));
        virtualExternalTopics().forEach(virtualAdmit);
      }
      return chg;
    }
    var near = (o && o.nearSet) || (BoardViewport.free() ? BoardViewport.mountedSet() : null);
    if (!near) { near = new Set(); for (var ni = 0; ni < list.length; ni++) if (virtualIsNearNode(list[ni])) near.add(list[ni]); }
    var leaving = o && o.leaving, cold = !!(o && o.cold);
    if (leaving) {
      virtualStats.deltaReconciles++;
      near.forEach(function (en) {
        virtualStats.slotVisits++; virtualExemptSet.delete(en); virtualExemptDirty.delete(en);
        if (virtualReconcileNear(en, cur, true)) chg = true;
      });
      var cands = [];
      leaving.forEach(function (ln) { virtualStats.slotVisits++; if (ln && ln.isConnected && !near.has(ln) && !ln.hasAttribute("data-wb-virtual")) cands.push(ln); });
      Array.from(virtualExemptDirty).forEach(function (ex) {
        virtualExemptDirty.delete(ex);
        if (!ex || !ex.isConnected || near.has(ex)) { virtualExemptSet.delete(ex); return; }
        if (virtualExemptSet.has(ex) && cands.indexOf(ex) < 0) cands.push(ex);
      });
      if (cands.length && virtualBatchCollapse(cands, cold)) chg = true;
    } else {
      virtualStats.fullReconciles++; virtualExemptSet = new Set(); virtualExemptDirty = new Set();
      var off = [];
      for (var i = 0; i < list.length; i++) {
        var nd = list[i]; virtualStats.slotVisits++;
        if (!nd || !nd.hasAttribute || !nd.hasAttribute("data-topic")) continue;
        if (near.has(nd)) { if (virtualReconcileNear(nd, cur)) chg = true; }
        else off.push(nd);
      }
      if (off.length && virtualBatchCollapse(off, cold)) chg = true;
    }
    var lp = doc.querySelector && doc.querySelector(".overview-preview-stage > section.topic[data-wb-virtual]");
    if (lp && virtualHydrate(lp, { immediate: true, fromReconcile: true })) chg = true;
    if (o && o.prune) virtualPrune();
    else if (!leaving && boardLedger) virtualExternalTopics().forEach(virtualAdmit);
    return chg;
  }
  function virtualReset() {
    anchorCache = null; anchorUserScroll = 0;
    anchorLast = anchorCap0 = anchorCapR0 = anchorCap1 = anchorLastNode = null; anchorBotNodes = [];
    virtualTargets = new Map();
    Array.from(virtualTransitionNodes.keys()).forEach(virtualDrainTransition);
    virtualComposing = null; virtualSelectionKeys.clear(); virtualLastEditor = null; virtualSelectionLive = null; virtualCountQueued = virtualHasRemovals = false;
    if (virtualCountObserver) virtualCountObserver.disconnect();
    if (window.wsLayoutScheduler) window.wsLayoutScheduler.cancelOwner("board-counts");
    virtualPostPending = new WeakSet(); virtualEditLeased = new WeakSet();
    virtualResetting = true;
    try {
      virtualCountStamp.forEach(function (_, k) { virtualReleaseCounts(k); });
      boardBodyCache.clear();
    } finally { virtualResetting = false; }
    virtualStore = new Map(); virtualEvictedMeta.clear(); virtualExemptSet = new Set(); virtualExemptDirty = new Set();
  }
  window.WsBoardVirtual = {
    nearSlots: function (n) { if (typeof n === "number" && n >= 0) { virtualNearSlots = Math.floor(n); virtualReconcile({ full: true }); } return virtualNearSlots; },
    isExempt: virtualIsItemExempt, isNear: virtualIsNearNode, hydrate: virtualHydrate, hydrateForTarget: virtualHydrateForTarget,
    collapse: virtualCollapse, reconcile: virtualReconcile, markExemptDirty: virtualMarkExemptDirty, prune: virtualPrune,
    holdTarget: virtualHoldTarget, searchRoots: virtualSearchRoots, detachedNodes: virtualSearchRoots,
    stats: function () { return Object.assign({}, virtualStats); },
    resetStats: function () { virtualStats.describes = virtualStats.prunes = virtualStats.fullReconciles = virtualStats.deltaReconciles = virtualStats.slotVisits = virtualStats.frameIndexes = 0; },
    hasStashed: function (k) { var r = virtualStore.get(k); return !!(r && (r.hasStashed || r.stashed)); },
    collapsedCount: function () { return virtualStore.size; }
  };
