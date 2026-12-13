// Shared classic fragment: also concatenated inside the dashboard IIFE.
// Per-document DOM residency ledger: aggregates connected DOM nodes, detached
// transition/template nodes, byte-counted caches, mounted doc-frames, and
// reasoned protection leases across board, whiteboard history, conversation,
// probes, and frames.
var wsResidencyLedgerInstance = (function (win) {
  if (win.wsResidencyLedger && win.wsResidencyLedger.version === 1) return win.wsResidencyLedger;

  // Named runtime ceilings (Decision 3748). Sized above typical fresh-session
  // residency (~16-19k connected nodes, 5-6 frames) so normal views see zero
  // behavioral change while long-lived tabs plateau instead of growing unbounded.
  var DEFAULT_LIMITS = {
    connectedNodes: 24000,
    detachedNodes: 0,
    transitionNodes: 2000,
    cacheBytes: 8 * 1024 * 1024,
    frames: 12,
    whiteboardRows: 80,
    convoEntries: 150
  };

  var PROTECTION_REASONS = [
    "focus-ime",
    "selection",
    "open-ask",
    "terminal",
    "docked",
    "nav-transaction",
    "palette",
    "maximized",
    "overview-live",
    "pinned",
    "viewport"
  ];

  // Shared owner identifiers coordinated with the visibility-lifecycle
  // activity-lease registry (Decision 3763).
  var SHARED_OWNERS = {
    openAsk: "open-ask",
    docked: "docked",
    terminal: "terminal"
  };

  var SURFACES = ["board", "whiteboard", "conversation", "probes", "other"];

  var limits = copyLimits(DEFAULT_LIMITS);
  var surfaceTotals = { board: 0, whiteboard: 0, conversation: 0, probes: 0, other: 0 };
  var surfaceItems = {
    board: new Map(),
    whiteboard: new Map(),
    conversation: new Map(),
    probes: new Map(),
    other: new Map()
  };
  var mountedFrames = new Set();
  var mountedFramesOverride = null;

  var transitions = new Map();
  var transitionTotal = 0;
  var templates = new Map();
  var templateTotal = 0;

  var leases = new Map();
  var ownerLeases = new Map();
  var leaseSeq = 0;
  // Incremental protected totals: per owner the max lease nodes/frames, summed
  // across owners. Exhaustion checks read these in O(1) on every mutation;
  // snapshot() still walks every lease for its detailed breakdown.
  var ownerProtected = new Map();
  var protectedNodesTotal = 0, protectedFramesTotal = 0;
  var notifySuspended = 0;

  // Droppable caches always keep at least this share of cacheBytes, so a
  // large never-dropped cache cannot starve them down to empty.
  var DROPPABLE_RESERVE_FRACTION = 0.25;

  var caches = new Map();
  var cacheSeq = 0;

  var disposeListeners = new Set();
  var exhaustionListeners = new Set();
  var lastExhaustionKey = "";

  function copyLimits(src) {
    return {
      connectedNodes: src.connectedNodes,
      detachedNodes: src.detachedNodes,
      transitionNodes: src.transitionNodes,
      cacheBytes: src.cacheBytes,
      frames: src.frames,
      whiteboardRows: src.whiteboardRows,
      convoEntries: src.convoEntries
    };
  }

  function normSurface(surface) {
    return surfaceItems[surface] ? surface : "other";
  }

  function normCount(n) {
    var v = Number(n);
    if (!isFinite(v) || v <= 0) return 0;
    return Math.floor(v);
  }

  // Honest iterative DOM node count, including <template>.content and
  // DocumentFragment descendants so detached renderer nodes are never hidden.
  function countDomNodes(root) {
    if (!root) return 0;
    if (typeof root === "number") return normCount(root);
    var total = 0;
    var stack = Array.isArray(root) ? root.slice() : [root];
    while (stack.length) {
      var n = stack.pop();
      if (!n) continue;
      if (n.nodeType !== 11) total++;
      if (n.content && n.content !== n) stack.push(n.content);
      var list = n.childNodes && n.childNodes.length ? n.childNodes
        : (n.children && n.children.length ? n.children : null);
      if (list) {
        for (var i = list.length - 1; i >= 0; i--) stack.push(list[i]);
      }
    }
    return total;
  }

  function estimateBytes(val) {
    if (val === null || val === undefined) return 0;
    if (typeof val === "string") return val.length * 2;
    if (typeof val === "number" || typeof val === "boolean") return 8;
    if (Array.isArray(val)) {
      var arrBytes = 64;
      for (var i = 0; i < val.length; i++) arrBytes += estimateBytes(val[i]);
      return arrBytes;
    }
    if (typeof val === "object") {
      var objBytes = 64;
      var keys = Object.keys(val);
      for (var k = 0; k < keys.length; k++) {
        objBytes += keys[k].length * 2 + estimateBytes(val[keys[k]]);
      }
      return objBytes;
    }
    return 0;
  }

  function connectedTotal() {
    return surfaceTotals.board + surfaceTotals.whiteboard + surfaceTotals.conversation + surfaceTotals.probes + surfaceTotals.other;
  }

  function frameMountedCount() {
    return mountedFramesOverride !== null ? mountedFramesOverride : mountedFrames.size;
  }

  function computeProtectedStats() {
    var ownerMax = new Map();
    var byReason = Object.create(null);
    var bySurface = Object.create(null);
    var list = [];

    leases.forEach(function (l) {
      var o = ownerMax.get(l.owner);
      if (!o) {
        o = { nodes: 0, frames: 0, surfaces: Object.create(null) };
        ownerMax.set(l.owner, o);
      }
      if (l.nodes > o.nodes) o.nodes = l.nodes;
      if (l.frames > o.frames) o.frames = l.frames;

      var os = o.surfaces[l.surface];
      if (!os) os = o.surfaces[l.surface] = { nodes: 0, frames: 0 };
      if (l.nodes > os.nodes) os.nodes = l.nodes;
      if (l.frames > os.frames) os.frames = l.frames;

      var r = byReason[l.reason];
      if (!r) r = byReason[l.reason] = { leases: 0, nodes: 0, frames: 0 };
      r.leases++;
      r.nodes += l.nodes;
      r.frames += l.frames;

      var s = bySurface[l.surface];
      if (!s) s = bySurface[l.surface] = { leases: 0, owners: 0, nodes: 0, frames: 0 };
      s.leases++;

      list.push({
        id: l.id,
        owner: l.owner,
        surface: l.surface,
        reason: l.reason,
        nodes: l.nodes,
        frames: l.frames,
        persistent: l.persistent,
        meta: l.meta || null
      });
    });

    var totalNodes = 0, totalFrames = 0;
    ownerMax.forEach(function (o) {
      totalNodes += o.nodes;
      totalFrames += o.frames;
      var sKeys = Object.keys(o.surfaces);
      for (var i = 0; i < sKeys.length; i++) {
        var sk = sKeys[i];
        var s = bySurface[sk];
        if (s) {
          s.owners++;
          s.nodes += o.surfaces[sk].nodes;
          s.frames += o.surfaces[sk].frames;
        }
      }
    });

    return {
      leaseCount: leases.size,
      nodes: totalNodes,
      frames: totalFrames,
      byReason: byReason,
      bySurface: bySurface,
      leases: list
    };
  }

  function recomputeOwnerProtection(owner) {
    var prev = ownerProtected.get(owner);
    var nodes = 0, frames = 0;
    var set = ownerLeases.get(owner);
    if (set) {
      set.forEach(function (id) {
        var l = leases.get(id);
        if (!l) return;
        if (l.nodes > nodes) nodes = l.nodes;
        if (l.frames > frames) frames = l.frames;
      });
    }
    protectedNodesTotal += nodes - (prev ? prev.nodes : 0);
    protectedFramesTotal += frames - (prev ? prev.frames : 0);
    if (set && set.size) ownerProtected.set(owner, { nodes: nodes, frames: frames });
    else ownerProtected.delete(owner);
  }

  function protectedTotals() {
    return { nodes: protectedNodesTotal, frames: protectedFramesTotal };
  }

  function computeExhaustion(prot) {
    var conn = connectedTotal();
    var fMounted = frameMountedCount();
    var p = prot || protectedTotals();
    var connectedFull = conn >= limits.connectedNodes;
    var protectedNodesFull = p.nodes >= limits.connectedNodes;
    var protectedFramesFull = p.frames >= limits.frames;
    var framesFull = protectedFramesFull || fMounted >= limits.frames;
    var autoExpandPaused = protectedNodesFull || connectedFull;
    return {
      connected: connectedFull,
      protectedNodes: protectedNodesFull,
      frames: framesFull,
      protectedFrames: protectedFramesFull,
      any: autoExpandPaused || framesFull,
      autoExpandPaused: autoExpandPaused
    };
  }

  function notifyExhaustionIfChanged() {
    if (notifySuspended || !exhaustionListeners.size) return;
    var ex = computeExhaustion();
    var key = (ex.connected ? "1" : "0") + (ex.protectedNodes ? "1" : "0") + (ex.frames ? "1" : "0") + (ex.protectedFrames ? "1" : "0");
    if (key === lastExhaustionKey) return;
    lastExhaustionKey = key;
    exhaustionListeners.forEach(function (fn) {
      try { fn(ex); } catch (e) {}
    });
  }

  function setSurfaceNodes(surface, count) {
    var s = normSurface(surface);
    surfaceItems[s].clear();
    surfaceTotals[s] = normCount(count);
    notifyExhaustionIfChanged();
    return surfaceTotals[s];
  }

  function setSurfaceItemNodes(surface, itemKey, count) {
    var s = normSurface(surface);
    var key = String(itemKey);
    var map = surfaceItems[s];
    var prev = map.has(key) ? map.get(key) : 0;
    var next = normCount(count);
    if (next === 0) {
      if (map.has(key)) {
        map.delete(key);
        surfaceTotals[s] = Math.max(0, surfaceTotals[s] - prev);
      }
    } else {
      map.set(key, next);
      surfaceTotals[s] = Math.max(0, surfaceTotals[s] - prev + next);
    }
    notifyExhaustionIfChanged();
    return surfaceTotals[s];
  }

  function deleteSurfaceItemNodes(surface, itemKey) {
    return setSurfaceItemNodes(surface, itemKey, 0);
  }

  function surfaceItemNodes(surface, itemKey) {
    var map = surfaceItems[normSurface(surface)], key = String(itemKey);
    return map.has(key) ? map.get(key) : 0;
  }

  function setFrameMounted(frameKey, mounted) {
    mountedFramesOverride = null;
    var key = String(frameKey);
    if (mounted) mountedFrames.add(key);
    else mountedFrames.delete(key);
    notifyExhaustionIfChanged();
    return mountedFrames.size;
  }

  function setFramesMounted(count) {
    mountedFrames.clear();
    mountedFramesOverride = normCount(count);
    notifyExhaustionIfChanged();
    return mountedFramesOverride;
  }

  function beginTransition(key, nodesOrRoots) {
    var k = String(key);
    var prev = transitions.has(k) ? transitions.get(k) : 0;
    var next = countDomNodes(nodesOrRoots);
    if (next <= 0) {
      if (transitions.has(k)) {
        transitions.delete(k);
        transitionTotal = Math.max(0, transitionTotal - prev);
      }
    } else {
      transitions.set(k, next);
      transitionTotal = Math.max(0, transitionTotal - prev + next);
    }
    return next;
  }

  function endTransition(key) {
    var k = String(key);
    if (!transitions.has(k)) return 0;
    var prev = transitions.get(k);
    transitions.delete(k);
    transitionTotal = Math.max(0, transitionTotal - prev);
    return prev;
  }

  function clearTransitions() {
    transitions.clear();
    transitionTotal = 0;
  }

  function setTemplateNodes(key, nodesOrRoots) {
    var k = String(key);
    var prev = templates.has(k) ? templates.get(k) : 0;
    var next = countDomNodes(nodesOrRoots);
    if (next <= 0) {
      if (templates.has(k)) {
        templates.delete(k);
        templateTotal = Math.max(0, templateTotal - prev);
      }
    } else {
      templates.set(k, next);
      templateTotal = Math.max(0, templateTotal - prev + next);
    }
    return next;
  }

  function clearTemplateNodes(key) {
    if (key === undefined) {
      templates.clear();
      templateTotal = 0;
      return;
    }
    setTemplateNodes(key, 0);
  }

  function removeLeaseInternal(id) {
    var l = leases.get(id);
    if (!l) return false;
    leases.delete(id);
    var set = ownerLeases.get(l.owner);
    if (set) {
      set.delete(id);
      if (!set.size) ownerLeases.delete(l.owner);
    }
    recomputeOwnerProtection(l.owner);
    return true;
  }

  function acquireLease(spec) {
    if (!spec || !spec.owner || !spec.reason) {
      return { id: "", owner: "", surface: "other", reason: "", active: function () { return false; }, update: function () { return this; }, release: function () { return false; } };
    }
    var owner = String(spec.owner);
    var surface = String(spec.surface || "other");
    var reason = String(spec.reason);
    var id = spec.id ? String(spec.id) : ("lease:" + (++leaseSeq));
    var existing = leases.get(id);
    if (existing) {
      if (existing.owner !== owner) {
        removeLeaseInternal(id);
        existing = null;
      } else {
        existing.surface = surface;
        existing.reason = reason;
        if (spec.nodes !== undefined) existing.nodes = normCount(spec.nodes);
        if (spec.frames !== undefined) existing.frames = normCount(spec.frames);
        if (spec.persistent !== undefined) existing.persistent = !!spec.persistent;
        if (spec.meta !== undefined) existing.meta = spec.meta || null;
      }
    }
    if (!existing) {
      var rec = {
        id: id,
        owner: owner,
        surface: surface,
        reason: reason,
        nodes: normCount(spec.nodes),
        frames: normCount(spec.frames),
        persistent: !!spec.persistent,
        meta: spec.meta || null
      };
      leases.set(id, rec);
      var set = ownerLeases.get(owner);
      if (!set) {
        set = new Set();
        ownerLeases.set(owner, set);
      }
      set.add(id);
    }
    recomputeOwnerProtection(owner);
    notifyExhaustionIfChanged();
    var handle = {
      id: id,
      owner: owner,
      surface: surface,
      reason: reason,
      active: function () { return leases.has(id); },
      update: function (patch) {
        var cur = leases.get(id);
        if (!cur || !patch) return handle;
        if (patch.nodes !== undefined) cur.nodes = normCount(patch.nodes);
        if (patch.frames !== undefined) cur.frames = normCount(patch.frames);
        if (patch.reason !== undefined) cur.reason = String(patch.reason);
        if (patch.surface !== undefined) cur.surface = String(patch.surface);
        if (patch.meta !== undefined) cur.meta = patch.meta || null;
        recomputeOwnerProtection(cur.owner);
        notifyExhaustionIfChanged();
        return handle;
      },
      release: function () {
        var ok = removeLeaseInternal(id);
        if (ok) notifyExhaustionIfChanged();
        return ok;
      }
    };
    return handle;
  }

  function releaseLease(id) {
    var ok = removeLeaseInternal(String(id));
    if (ok) notifyExhaustionIfChanged();
    return ok;
  }

  function releaseOwner(owner) {
    var key = String(owner);
    var set = ownerLeases.get(key);
    if (!set || !set.size) return 0;
    var ids = Array.from(set);
    for (var i = 0; i < ids.length; i++) removeLeaseInternal(ids[i]);
    notifyExhaustionIfChanged();
    return ids.length;
  }

  function releaseSurface(surface) {
    var s = String(surface);
    var toDrop = [];
    leases.forEach(function (l, id) {
      if (l.surface === s) toDrop.push(id);
    });
    for (var i = 0; i < toDrop.length; i++) removeLeaseInternal(toDrop[i]);
    if (toDrop.length) notifyExhaustionIfChanged();
    return toDrop.length;
  }

  // Reconcile the exact set of leases for (owner, surface) using deterministic
  // ids `<surface>:<owner>:<reason>` so callers never accumulate duplicates.
  function syncOwnerLeases(owner, surface, specs) {
    var o = String(owner);
    var s = String(surface || "other");
    var prefix = s + ":" + o + ":";
    var wanted = Object.create(null);
    var list = Array.isArray(specs) ? specs : [];
    // One exhaustion check for the whole reconcile, not one per lease.
    notifySuspended++;
    try {
    for (var i = 0; i < list.length; i++) {
      var item = list[i];
      if (!item) continue;
      var reason = typeof item === "string" ? item : String(item.reason || "");
      if (!reason) continue;
      var id = prefix + reason;
      wanted[id] = true;
      acquireLease({
        id: id,
        owner: o,
        surface: s,
        reason: reason,
        nodes: typeof item === "object" ? item.nodes : 0,
        frames: typeof item === "object" ? item.frames : 0,
        persistent: typeof item === "object" ? !!item.persistent : false,
        meta: typeof item === "object" ? item.meta : null
      });
    }
    var set = ownerLeases.get(o);
    if (set) {
      var existing = Array.from(set);
      for (var j = 0; j < existing.length; j++) {
        var eid = existing[j];
        if (eid.indexOf(prefix) === 0 && !wanted[eid]) {
          removeLeaseInternal(eid);
        }
      }
    }
    } finally {
      notifySuspended--;
    }
    notifyExhaustionIfChanged();
  }

  function hasLease(owner, reason) {
    var set = ownerLeases.get(String(owner));
    if (!set || !set.size) return false;
    if (!reason) return true;
    var found = false;
    set.forEach(function (id) {
      var l = leases.get(id);
      if (l && l.reason === reason) found = true;
    });
    return found;
  }

  function hasReason(reason) {
    var found = false;
    leases.forEach(function (l) {
      if (l.reason === reason) found = true;
    });
    return found;
  }

  function leasesFor(owner) {
    var out = [];
    if (owner === undefined) {
      leases.forEach(function (l) {
        out.push({ id: l.id, owner: l.owner, surface: l.surface, reason: l.reason, nodes: l.nodes, frames: l.frames, persistent: l.persistent, meta: l.meta || null });
      });
      return out;
    }
    var set = ownerLeases.get(String(owner));
    if (!set) return out;
    set.forEach(function (id) {
      var l = leases.get(id);
      if (l) out.push({ id: l.id, owner: l.owner, surface: l.surface, reason: l.reason, nodes: l.nodes, frames: l.frames, persistent: l.persistent, meta: l.meta || null });
    });
    return out;
  }

  function onDisposeOwner(fn) {
    if (typeof fn !== "function") return function () {};
    disposeListeners.add(fn);
    return function () { disposeListeners.delete(fn); };
  }

  function disposeOwner(owner) {
    var key = String(owner);
    var released = releaseOwner(key);
    disposeListeners.forEach(function (fn) {
      try { fn(key); } catch (e) {}
    });
    return released;
  }

  function onExhaustionChange(fn) {
    if (typeof fn !== "function") return function () {};
    exhaustionListeners.add(fn);
    return function () { exhaustionListeners.delete(fn); };
  }

  function cacheBytesByClass(droppable) {
    var total = 0;
    caches.forEach(function (c) { if (c.droppable === droppable) total += c.bytes; });
    return total;
  }

  // Droppable caches share cacheBytes minus what never-dropped caches hold,
  // but never less than a fixed reserve of cacheBytes.
  function droppableBudget() {
    var reserve = Math.floor(limits.cacheBytes * DROPPABLE_RESERVE_FRACTION);
    return Math.max(limits.cacheBytes - cacheBytesByClass(false), reserve);
  }

  function trimDroppableCaches(preferCache, insertedKey) {
    // First enforce individual cache cap if set.
    if (preferCache && preferCache.droppable && preferCache.maxBytes > 0) {
      trimOneCache(preferCache, preferCache.maxBytes);
    }
    // Then enforce the droppable budget across droppable caches.
    var guard = 0;
    while (guard < 10000) {
      var droppable = cacheBytesByClass(true);
      if (droppable <= droppableBudget()) break;
      guard++;
      // The entry just inserted is dropped only when droppable bytes alone
      // overflow cacheBytes, never because never-dropped caches grew.
      var skip = insertedKey !== undefined && droppable <= limits.cacheBytes ? insertedKey : undefined;
      var droppedAny = false;
      // Prefer dropping from the cache that just grew, then other droppable caches.
      if (preferCache && preferCache.droppable && dropOldestFromCache(preferCache, skip)) {
        continue;
      }
      caches.forEach(function (c) {
        if (droppedAny || c === preferCache || !c.droppable) return;
        if (dropOldestFromCache(c)) droppedAny = true;
      });
      if (!droppedAny) break;
    }
  }

  function trimOneCache(c, cap) {
    var guard = 0;
    while (c.bytes > cap && guard < 10000) {
      guard++;
      if (!dropOldestFromCache(c)) break;
    }
  }

  function dropOldestFromCache(c, skipKey) {
    var iter = c.map.entries();
    var step;
    while (!(step = iter.next()).done) {
      var k = step.value[0];
      var rec = step.value[1];
      if (rec.pinned) continue;
      if (skipKey !== undefined && k === skipKey) continue;
      if (c.isProtected && c.isProtected(k, rec.value)) continue;
      if (rec.owner && hasLease(rec.owner)) continue;
      c.map.delete(k);
      c.bytes = Math.max(0, c.bytes - rec.bytes);
      if (c.onDrop) {
        try { c.onDrop(k, rec.value); } catch (e) {}
      }
      return true;
    }
    return false;
  }

  function createByteCache(surface, opts) {
    opts = opts || {};
    var id = opts.name ? String(opts.name) : ("cache:" + (++cacheSeq));
    var existing = caches.get(id);
    if (existing) {
      if (opts.droppable !== undefined) existing.droppable = opts.droppable !== false;
      if (opts.maxBytes !== undefined) existing.maxBytes = normCount(opts.maxBytes);
      if (typeof opts.isProtected === "function") existing.isProtected = opts.isProtected;
      if (typeof opts.onDrop === "function") existing.onDrop = opts.onDrop;
      return existing.api;
    }
    var state = {
      id: id,
      surface: normSurface(surface),
      droppable: opts.droppable !== false,
      maxBytes: opts.maxBytes ? normCount(opts.maxBytes) : 0,
      preserveOnReset: !!opts.preserveOnReset,
      isProtected: typeof opts.isProtected === "function" ? opts.isProtected : null,
      onDrop: typeof opts.onDrop === "function" ? opts.onDrop : null,
      map: new Map(),
      bytes: 0,
      api: null
    };
    var cacheApi = {
      name: id,
      surface: state.surface,
      get: function (key) {
        var k = String(key);
        var rec = state.map.get(k);
        if (!rec) return undefined;
        // Refresh LRU position.
        state.map.delete(k);
        state.map.set(k, rec);
        return rec.value;
      },
      peek: function (key) {
        var rec = state.map.get(String(key));
        return rec ? rec.value : undefined;
      },
      has: function (key) {
        return state.map.has(String(key));
      },
      set: function (key, value, setOpts) {
        var k = String(key);
        setOpts = setOpts || {};
        var prev = state.map.get(k);
        if (prev) {
          state.map.delete(k);
          state.bytes = Math.max(0, state.bytes - prev.bytes);
        }
        var b = setOpts.bytes !== undefined ? normCount(setOpts.bytes) : estimateBytes(value);
        var rec = {
          value: value,
          bytes: b,
          owner: setOpts.owner ? String(setOpts.owner) : "",
          pinned: !!setOpts.pinned
        };
        state.map.set(k, rec);
        state.bytes += b;
        trimDroppableCaches(state, k);
        return b;
      },
      delete: function (key) {
        var k = String(key);
        var prev = state.map.get(k);
        if (!prev) return false;
        state.map.delete(k);
        state.bytes = Math.max(0, state.bytes - prev.bytes);
        return true;
      },
      clear: function () {
        state.map.clear();
        state.bytes = 0;
      },
      bytes: function () { return state.bytes; },
      size: function () { return state.map.size; },
      keys: function () { return Array.from(state.map.keys()); },
      droppable: function () { return state.droppable; },
      setDroppable: function (flag) {
        state.droppable = !!flag;
        if (state.droppable) trimDroppableCaches(state);
      },
      destroy: function () {
        state.map.clear();
        state.bytes = 0;
        caches.delete(id);
      }
    };
    state.api = cacheApi;
    caches.set(id, state);
    return cacheApi;
  }

  function isProtectedExhausted(surface) {
    var prot = protectedTotals();
    if (surface === "frames") return prot.frames >= limits.frames;
    return prot.nodes >= limits.connectedNodes;
  }

  function canAutoExpand(surface, estimatedNodes, estimatedFrames) {
    var prot = protectedTotals();
    var estNodes = normCount(estimatedNodes);
    var estFrames = normCount(estimatedFrames);
    if (surface === "frames") {
      if (prot.frames >= limits.frames) return false;
      if (frameMountedCount() + (estFrames || 1) > limits.frames) return false;
      if (prot.nodes >= limits.connectedNodes) return false;
      if (connectedTotal() + estNodes > limits.connectedNodes) return false;
      return true;
    }
    if (prot.nodes >= limits.connectedNodes) return false;
    if (connectedTotal() + estNodes > limits.connectedNodes) return false;
    return true;
  }

  function configure(partial) {
    if (!partial || typeof partial !== "object") return copyLimits(limits);
    var keys = Object.keys(DEFAULT_LIMITS);
    for (var i = 0; i < keys.length; i++) {
      var k = keys[i];
      if (partial[k] !== undefined) {
        var v = Number(partial[k]);
        if (isFinite(v) && v >= 0) limits[k] = Math.floor(v);
      }
    }
    trimDroppableCaches(null);
    notifyExhaustionIfChanged();
    return copyLimits(limits);
  }

  function resetLimits() {
    limits = copyLimits(DEFAULT_LIMITS);
    notifyExhaustionIfChanged();
    return copyLimits(limits);
  }

  function resetSession() {
    for (var i = 0; i < SURFACES.length; i++) {
      surfaceTotals[SURFACES[i]] = 0;
      surfaceItems[SURFACES[i]].clear();
    }
    mountedFrames.clear();
    mountedFramesOverride = null;
    clearTransitions();
    clearTemplateNodes();

    var dropLeases = [];
    leases.forEach(function (l, id) {
      if (!l.persistent) dropLeases.push(id);
    });
    for (var j = 0; j < dropLeases.length; j++) removeLeaseInternal(dropLeases[j]);

    caches.forEach(function (c) {
      if (!c.preserveOnReset) {
        c.map.clear();
        c.bytes = 0;
      }
    });
    notifyExhaustionIfChanged();
  }

  function snapshot(opts) {
    opts = opts || {};
    var prot = computeProtectedStats();
    var ex = computeExhaustion(prot);
    var cacheBySurface = { total: 0, board: 0, whiteboard: 0, conversation: 0, other: 0 }, nonDroppableBytes = 0;
    var entriesBySurface = { total: 0, board: 0, whiteboard: 0, conversation: 0, other: 0 };
    caches.forEach(function (c) {
      var s = cacheBySurface[c.surface] !== undefined ? c.surface : "other";
      cacheBySurface[s] += c.bytes;
      cacheBySurface.total += c.bytes;
      entriesBySurface[s] += c.map.size;
      entriesBySurface.total += c.map.size;
      if (!c.droppable) nonDroppableBytes += c.bytes;
    });
    var transByKey = Object.create(null);
    transitions.forEach(function (cnt, k) { transByKey[k] = cnt; });
    var tmplByKey = Object.create(null);
    templates.forEach(function (cnt, k) { tmplByKey[k] = cnt; });

    var docNodes = null;
    if (opts.measureDocument && win.document && win.document.documentElement) {
      docNodes = countDomNodes(win.document.documentElement);
    }
    return {
      version: 1,
      limits: copyLimits(limits),
      connectedNodes: {
        total: connectedTotal(),
        board: surfaceTotals.board,
        whiteboard: surfaceTotals.whiteboard,
        conversation: surfaceTotals.conversation,
        probes: surfaceTotals.probes,
        other: surfaceTotals.other,
        document: docNodes
      },
      detachedNodes: {
        total: transitionTotal + templateTotal,
        transitions: transitionTotal,
        templates: templateTotal,
        byTransition: transByKey,
        byTemplate: tmplByKey
      },
      cachedBytes: {
        total: cacheBySurface.total,
        board: cacheBySurface.board,
        whiteboard: cacheBySurface.whiteboard,
        conversation: cacheBySurface.conversation,
        other: cacheBySurface.other,
        nonDroppable: nonDroppableBytes,
        entries: entriesBySurface
      },
      protectedResidency: prot,
      frames: {
        mounted: frameMountedCount(),
        protected: prot.frames,
        limit: limits.frames
      },
      exhaustion: ex
    };
  }

  var api = {
    version: 1,
    DEFAULT_LIMITS: copyLimits(DEFAULT_LIMITS),
    PROTECTION_REASONS: PROTECTION_REASONS.slice(),
    SHARED_OWNERS: SHARED_OWNERS,
    limits: function () { return copyLimits(limits); },
    configure: configure,
    resetLimits: resetLimits,
    countDomNodes: countDomNodes,
    estimateBytes: estimateBytes,
    setSurfaceNodes: setSurfaceNodes,
    setSurfaceItemNodes: setSurfaceItemNodes,
    deleteSurfaceItemNodes: deleteSurfaceItemNodes,
    surfaceItemNodes: surfaceItemNodes,
    setFrameMounted: setFrameMounted,
    setFramesMounted: setFramesMounted,
    beginTransition: beginTransition,
    endTransition: endTransition,
    clearTransitions: clearTransitions,
    setTemplateNodes: setTemplateNodes,
    clearTemplateNodes: clearTemplateNodes,
    acquireLease: acquireLease,
    releaseLease: releaseLease,
    releaseOwner: releaseOwner,
    releaseSurface: releaseSurface,
    syncOwnerLeases: syncOwnerLeases,
    hasLease: hasLease,
    hasReason: hasReason,
    leasesFor: leasesFor,
    onDisposeOwner: onDisposeOwner,
    disposeOwner: disposeOwner,
    onExhaustionChange: onExhaustionChange,
    createByteCache: createByteCache,
    isProtectedExhausted: isProtectedExhausted,
    canAutoExpand: canAutoExpand,
    exhaustionState: function () { return computeExhaustion(); },
    resetSession: resetSession,
    snapshot: snapshot
  };
  win.wsResidencyLedger = api;
  return api;
})(window);

var wsResidencyLedger = wsResidencyLedgerInstance;
function rlReset() {
  wsResidencyLedgerInstance.resetSession();
}
if (typeof onSessionReset === "function") onSessionReset(rlReset);
window.wsResidencyLedger = wsResidencyLedgerInstance;
