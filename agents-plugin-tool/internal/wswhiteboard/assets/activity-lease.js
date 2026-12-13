// Shared classic fragment: also concatenated inside the dashboard IIFE.
// Owns per-document visibility and explicit activity leases (version 1).
var wsActivityLeaseInstance = (function (win) {
  if (win.wsActivityLease && win.wsActivityLease.version === 1) return win.wsActivityLease;

  var now = win.performance && typeof win.performance.now === "function"
    ? function () { return win.performance.now(); }
    : function () { return Date.now(); };

  var nextId = 0;
  var leases = new Map();
  var byOwner = new Map();
  var docActive = readDocActive();

  function reportError(err) {
    if (win.console && typeof win.console.error === "function") {
      win.console.error("Activity lease callback error", err);
    }
  }

  function safeCall(fn, a, b) {
    if (typeof fn !== "function") return;
    try { fn(a, b); } catch (err) { reportError(err); }
  }

  function readDocActive() {
    var d = win.document;
    if (!d) return true;
    var root = d.documentElement;
    if (root && typeof root.hasAttribute === "function" && root.hasAttribute("data-animation-paused")) return false;
    if (d.hidden === true || d.visibilityState === "hidden") {
      try {
        var topWin = win.top;
        if (topWin && topWin !== win) {
          if (typeof topWin.wsTopVisible === "function") return !!topWin.wsTopVisible();
          if (topWin.document && topWin.document.hidden === false) return true;
        }
        if (typeof win.wsTopVisible === "function") return !!win.wsTopVisible();
      } catch (_) { /* cross-origin top falls back to local document state */ }
      return false;
    }
    return true;
  }

  function visibilityState() {
    var d = win.document;
    var root = d && d.documentElement;
    if (!docActive) {
      if (root && typeof root.hasAttribute === "function" && root.hasAttribute("data-animation-paused")) return "paused";
      return "hidden";
    }
    return "visible";
  }

  function clampCount(value) {
    var n = Number(value);
    return Number.isFinite(n) && n > 0 ? Math.floor(n) : 0;
  }

  function evaluateSurface(rec) {
    if (rec.disposed || !rec.surfaceFlag) return false;
    if (!rec.predicate) return true;
    try { return !!rec.predicate(); } catch (err) { reportError(err); return false; }
  }

  function evaluateEffective(rec) {
    if (rec.disposed) return false;
    if (!rec.ignoreDoc && !docActive) return false;
    return evaluateSurface(rec);
  }

  function attachListeners(rec) {
    for (var i = 0; i < rec.listeners.length; i++) {
      var item = rec.listeners[i];
      if (item.removed || item.attached || !item.target || typeof item.target.addEventListener !== "function") continue;
      item.target.addEventListener(item.type, item.fn, item.opts);
      item.attached = true;
    }
  }

  function detachListeners(rec) {
    for (var i = 0; i < rec.listeners.length; i++) {
      var item = rec.listeners[i];
      if (!item.attached) continue;
      item.attached = false;
      if (item.target && typeof item.target.removeEventListener === "function") {
        item.target.removeEventListener(item.type, item.fn, item.opts);
      }
    }
  }

  function attachObservers(rec) {
    for (var i = 0; i < rec.observers.length; i++) {
      var item = rec.observers[i];
      if (item.removed || item.attached || !item.observer || typeof item.observer.observe !== "function") continue;
      if (!item.target) continue;
      if (item.opts !== undefined) item.observer.observe(item.target, item.opts);
      else item.observer.observe(item.target);
      item.attached = true;
    }
  }

  function detachObservers(rec) {
    var seen = new Set();
    for (var i = 0; i < rec.observers.length; i++) {
      var item = rec.observers[i];
      if (!item.attached) continue;
      item.attached = false;
      if (item.observer && !seen.has(item.observer) && typeof item.observer.disconnect === "function") {
        seen.add(item.observer);
        item.observer.disconnect();
      }
    }
  }

  function clearTimers(rec) {
    rec.timeouts.forEach(function (id) {
      if (typeof win.clearTimeout === "function") win.clearTimeout(id);
      else clearTimeout(id);
    });
    rec.timeouts.clear();
    rec.intervals.forEach(function (id) {
      if (typeof win.clearInterval === "function") win.clearInterval(id);
      else clearInterval(id);
    });
    rec.intervals.clear();
  }

  function suspendManaged(rec) {
    clearTimers(rec);
    detachObservers(rec);
    detachListeners(rec);
  }

  function countAttachedListeners(rec) {
    var n = 0;
    for (var i = 0; i < rec.listeners.length; i++) {
      if (!rec.listeners[i].removed && rec.listeners[i].attached) n++;
    }
    return n;
  }

  function countAttachedObservers(rec) {
    var seen = new Set();
    for (var i = 0; i < rec.observers.length; i++) {
      var item = rec.observers[i];
      if (!item.removed && item.attached && item.observer) seen.add(item.observer);
    }
    return seen.size;
  }

  function reconcile(rec, reason) {
    if (rec.disposed) return false;
    var next = evaluateEffective(rec);
    if (next === rec.active) return rec.active;
    var why = reason || "sync";
    if (next) {
      var suspendedMs = rec.suspendedAt > 0 ? Math.max(0, now() - rec.suspendedAt) : 0;
      rec.suspendedAt = 0;
      rec.active = true;
      attachObservers(rec);
      attachListeners(rec);
      var activeMeta = { reason: why, suspendedMs: suspendedMs, lease: rec.handle };
      safeCall(rec.onActive, activeMeta);
      if (!rec.disposed && rec.active) safeCall(rec.onChange, true, activeMeta);
      return rec.active;
    }
    rec.active = false;
    rec.suspendedAt = now();
    suspendManaged(rec);
    if (rec.cancelScheduler && win.wsLayoutScheduler && typeof win.wsLayoutScheduler.cancelOwner === "function") {
      win.wsLayoutScheduler.cancelOwner(rec.owner);
    }
    var suspendMeta = { reason: why, suspendedMs: 0, lease: rec.handle };
    safeCall(rec.onSuspend, suspendMeta);
    if (!rec.disposed && !rec.active) safeCall(rec.onChange, false, suspendMeta);
    return rec.active;
  }

  function disposeLease(rec, reason) {
    if (rec.disposed) return;
    var why = reason || "dispose";
    if (rec.active) {
      rec.active = false;
      rec.suspendedAt = now();
      suspendManaged(rec);
      var suspendMeta = { reason: why, suspendedMs: 0, lease: rec.handle };
      safeCall(rec.onSuspend, suspendMeta);
      safeCall(rec.onChange, false, suspendMeta);
    } else {
      suspendManaged(rec);
    }
    rec.disposed = true;
    rec.listeners.length = 0;
    rec.observers.length = 0;
    rec.manual.raf = 0;
    rec.manual.timers = 0;
    rec.manual.observers = 0;
    rec.manual.listeners = 0;
    leases.delete(rec.id);
    var group = byOwner.get(rec.owner);
    if (group) {
      group.delete(rec);
      if (!group.size) byOwner.delete(rec.owner);
    }
    if (rec.cancelScheduler && win.wsLayoutScheduler && typeof win.wsLayoutScheduler.cancelOwner === "function") {
      win.wsLayoutScheduler.cancelOwner(rec.owner);
    }
    safeCall(rec.onDispose, { reason: why, suspendedMs: 0, lease: rec.handle });
  }

  function register(spec) {
    spec = spec || {};
    var owner = typeof spec.owner === "string" && spec.owner.trim() ? spec.owner.trim() : "anonymous";
    var surface = typeof spec.surface === "string" ? spec.surface : "";
    var releaseCondition = typeof spec.releaseCondition === "string" && spec.releaseCondition.trim()
      ? spec.releaseCondition.trim()
      : "hidden | disposed";
    var hasPredicate = typeof spec.isActive === "function";
    var initialSurfaceFlag = typeof spec.active === "boolean" ? spec.active : hasPredicate;
    var rec = {
      id: "lease-" + (++nextId),
      owner: owner,
      surface: surface,
      releaseCondition: releaseCondition,
      surfaceFlag: initialSurfaceFlag,
      predicate: hasPredicate ? spec.isActive : null,
      ignoreDoc: !!spec.ignoreDocumentVisibility,
      sessionScoped: !!spec.sessionScoped,
      cancelScheduler: !!spec.cancelScheduler,
      active: false,
      disposed: false,
      suspendedAt: 0,
      onActive: typeof spec.onActive === "function" ? spec.onActive : null,
      onSuspend: typeof spec.onSuspend === "function" ? spec.onSuspend : null,
      onChange: typeof spec.onChange === "function" ? spec.onChange : null,
      onDispose: typeof spec.onDispose === "function" ? spec.onDispose : null,
      listeners: [],
      observers: [],
      timeouts: new Map(),
      intervals: new Map(),
      manual: { raf: 0, timers: 0, observers: 0, listeners: 0 },
      handle: null
    };

    var handle = {
      id: rec.id,
      owner: rec.owner,
      surface: rec.surface,
      releaseCondition: rec.releaseCondition,
      isActive: function () { return !rec.disposed && rec.active; },
      isSurfaceActive: function () { return evaluateSurface(rec); },
      isDisposed: function () { return rec.disposed; },
      setActive: function (active, reason) {
        if (rec.disposed) return false;
        rec.surfaceFlag = !!active;
        return reconcile(rec, reason || (rec.surfaceFlag ? "surface-active" : "surface-inactive"));
      },
      sync: function (reason) {
        return reconcile(rec, reason || "sync");
      },
      setResources: function (counts) {
        if (rec.disposed || !counts || typeof counts !== "object") return;
        if (counts.raf !== undefined) rec.manual.raf = clampCount(counts.raf);
        if (counts.timers !== undefined) rec.manual.timers = clampCount(counts.timers);
        if (counts.observers !== undefined) rec.manual.observers = clampCount(counts.observers);
        if (counts.listeners !== undefined) rec.manual.listeners = clampCount(counts.listeners);
      },
      setCount: function (kind, value) {
        if (rec.disposed || !Object.prototype.hasOwnProperty.call(rec.manual, kind)) return;
        rec.manual[kind] = clampCount(value);
      },
      addListener: function (target, type, fn, opts) {
        if (rec.disposed || !target || !type || typeof fn !== "function") return function () {};
        var item = { target: target, type: type, fn: fn, opts: opts, attached: false, removed: false };
        rec.listeners.push(item);
        if (rec.active && typeof target.addEventListener === "function") {
          target.addEventListener(type, fn, opts);
          item.attached = true;
        }
        return function removeListener() {
          if (item.removed) return;
          item.removed = true;
          if (item.attached) {
            item.attached = false;
            if (item.target && typeof item.target.removeEventListener === "function") {
              item.target.removeEventListener(item.type, item.fn, item.opts);
            }
          }
          var idx = rec.listeners.indexOf(item);
          if (idx >= 0) rec.listeners.splice(idx, 1);
        };
      },
      observe: function (observer, target, opts) {
        if (rec.disposed || !observer || !target || typeof observer.observe !== "function") return function () {};
        var item = { observer: observer, target: target, opts: opts, attached: false, removed: false };
        rec.observers.push(item);
        if (rec.active) {
          if (opts !== undefined) observer.observe(target, opts);
          else observer.observe(target);
          item.attached = true;
        }
        return function unobserve() {
          if (item.removed) return;
          item.removed = true;
          var wasAttached = item.attached;
          item.attached = false;
          var idx = rec.observers.indexOf(item);
          if (idx >= 0) rec.observers.splice(idx, 1);
          if (!wasAttached) return;
          if (typeof observer.unobserve === "function") {
            observer.unobserve(target);
            return;
          }
          if (typeof observer.disconnect === "function") {
            observer.disconnect();
            for (var i = 0; i < rec.observers.length; i++) {
              if (rec.observers[i].observer === observer) rec.observers[i].attached = false;
            }
            if (rec.active && !rec.disposed) attachObservers(rec);
          }
        };
      },
      setTimeout: function (fn, delay) {
        if (rec.disposed || !rec.active || typeof fn !== "function") return function () {};
        var tok = {};
        var scheduleFn = typeof win.setTimeout === "function" ? win.setTimeout : setTimeout;
        var clearFn = typeof win.clearTimeout === "function" ? win.clearTimeout : clearTimeout;
        var id = scheduleFn(function () {
          rec.timeouts.delete(tok);
          if (!rec.disposed && rec.active) safeCall(fn);
        }, delay);
        rec.timeouts.set(tok, id);
        return function cancelManagedTimeout() {
          if (!rec.timeouts.has(tok)) return;
          var tid = rec.timeouts.get(tok);
          rec.timeouts.delete(tok);
          clearFn(tid);
        };
      },
      setInterval: function (fn, delay) {
        if (rec.disposed || !rec.active || typeof fn !== "function") return function () {};
        var tok = {};
        var scheduleFn = typeof win.setInterval === "function" ? win.setInterval : setInterval;
        var clearFn = typeof win.clearInterval === "function" ? win.clearInterval : clearInterval;
        var id = scheduleFn(function () {
          if (rec.disposed || !rec.active) {
            if (rec.intervals.has(tok)) {
              clearFn(rec.intervals.get(tok));
              rec.intervals.delete(tok);
            }
            return;
          }
          safeCall(fn);
        }, delay);
        rec.intervals.set(tok, id);
        return function cancelManagedInterval() {
          if (!rec.intervals.has(tok)) return;
          var iid = rec.intervals.get(tok);
          rec.intervals.delete(tok);
          clearFn(iid);
        };
      },
      suspendManaged: function () { suspendManaged(rec); },
      release: function (reason) { disposeLease(rec, reason || "release"); },
      dispose: function (reason) { disposeLease(rec, reason || "dispose"); }
    };

    rec.handle = handle;
    leases.set(rec.id, rec);
    var group = byOwner.get(owner);
    if (!group) { group = new Set(); byOwner.set(owner, group); }
    group.add(rec);

    if (!spec.deferSync) reconcile(rec, "init");
    return handle;
  }

  function releaseOwner(owner, reason) {
    var key = typeof owner === "string" ? owner.trim() : "";
    if (!key) return 0;
    var group = byOwner.get(key);
    var list = group ? Array.from(group) : [];
    for (var i = 0; i < list.length; i++) {
      disposeLease(list[i], reason || "owner-released");
    }
    if (win.wsLayoutScheduler && typeof win.wsLayoutScheduler.cancelOwner === "function") {
      win.wsLayoutScheduler.cancelOwner(key);
    }
    return list.length;
  }

  function setDocumentActive(active, reason) {
    var next = !!active;
    if (next === docActive) return docActive;
    docActive = next;
    var why = reason || (next ? "document-active" : "document-hidden");
    var all = Array.from(leases.values());
    for (var i = 0; i < all.length; i++) {
      reconcile(all[i], why);
    }
    return docActive;
  }

  function syncVisibility(reason) {
    return setDocumentActive(readDocActive(), reason || "visibility");
  }

  function resetSession(reason) {
    var all = Array.from(leases.values());
    for (var i = 0; i < all.length; i++) {
      if (all[i].sessionScoped) disposeLease(all[i], reason || "session-reset");
    }
  }

  function snapshot() {
    var totals = { leases: 0, activeLeases: 0, raf: 0, timers: 0, observers: 0, listeners: 0 };
    var ownersOut = {};
    var ownerNames = Array.from(byOwner.keys()).sort();
    for (var i = 0; i < ownerNames.length; i++) {
      var owner = ownerNames[i];
      var group = byOwner.get(owner);
      if (!group || !group.size) continue;
      var ownerSummary = { leases: 0, activeLeases: 0, raf: 0, timers: 0, observers: 0, listeners: 0, entries: [] };
      group.forEach(function (rec) {
        if (rec.disposed) return;
        var raf = rec.manual.raf;
        var timers = rec.manual.timers + rec.timeouts.size + rec.intervals.size;
        var observers = rec.manual.observers + countAttachedObservers(rec);
        var listeners = rec.manual.listeners + countAttachedListeners(rec);
        var entry = {
          id: rec.id,
          surface: rec.surface,
          releaseCondition: rec.releaseCondition,
          active: rec.active,
          surfaceActive: evaluateSurface(rec),
          ignoreDocumentVisibility: rec.ignoreDoc,
          raf: raf,
          timers: timers,
          observers: observers,
          listeners: listeners
        };
        ownerSummary.entries.push(entry);
        ownerSummary.leases++;
        if (rec.active) ownerSummary.activeLeases++;
        ownerSummary.raf += raf;
        ownerSummary.timers += timers;
        ownerSummary.observers += observers;
        ownerSummary.listeners += listeners;
      });
      if (!ownerSummary.leases) continue;
      ownersOut[owner] = ownerSummary;
      totals.leases += ownerSummary.leases;
      totals.activeLeases += ownerSummary.activeLeases;
      totals.raf += ownerSummary.raf;
      totals.timers += ownerSummary.timers;
      totals.observers += ownerSummary.observers;
      totals.listeners += ownerSummary.listeners;
    }
    return {
      version: 1,
      documentActive: docActive,
      visibilityState: visibilityState(),
      totals: totals,
      owners: ownersOut
    };
  }

  var doc = win.document;
  if (doc && typeof doc.addEventListener === "function") {
    doc.addEventListener("visibilitychange", function () { syncVisibility("visibilitychange"); });
    doc.addEventListener("ws-page-visibility", function () { syncVisibility("ws-page-visibility"); });
  }

  var api = {
    version: 1,
    register: register,
    releaseOwner: releaseOwner,
    setDocumentActive: setDocumentActive,
    isDocumentActive: function () { return docActive; },
    syncVisibility: syncVisibility,
    resetSession: resetSession,
    snapshot: snapshot,
    diagnostics: snapshot
  };
  win.wsActivityLease = api;
  return api;
})(window);

if (typeof onSessionReset === "function") {
  onSessionReset(function () { wsActivityLeaseInstance.resetSession("session-reset"); });
}
window.wsActivityLease = wsActivityLeaseInstance;
