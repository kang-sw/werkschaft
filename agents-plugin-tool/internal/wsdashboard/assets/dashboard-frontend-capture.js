/* Frontend capture: tiny bounded in-memory ring of console warnings/errors, script/resource errors,
   unhandled rejections, CSP violations and page lifecycle events. Loaded first in every page head
   (inline in the shell, an immutable external file in session frames). Also defines window.wsIsLocalViewer
   above the WsFrontendLog early return so early recovery and later scripts share one local-viewer check.
   The manual dump reads snapshots. Early recovery subscribes to deltas and owns all automatic reporting. */
(function () {
  "use strict";
  var w = window;
  if (!w) return;
  if (typeof w.wsIsLocalViewer !== "function") {
    w.wsIsLocalViewer = function (doc) {
      try {
        var d = doc || w.document;
        var r = d && d.documentElement;
        return !!(r && typeof r.hasAttribute === "function" && r.hasAttribute("data-sysopen"));
      } catch (e) { return false; }
    };
  }
  if (w.WsFrontendLog) return;
  var CAP = 500, ARG_MAX = 400, ENTRY_MAX = 1500, STACK_MAX = 800;
  var RES_CAP = 128, RES_SLOW_MS = 200, RES_PATH_MAX = 200;
  var RES_PATH_RE = /^\/s\/\{session\}\/(?:board\/topics|topic|history|fragment)(?:\/|$)/;
  var ring = new Array(CAP), head = 0, count = 0, seq = 0, dropped = 0;
  var resRing = new Array(RES_CAP), resHead = 0, resCount = 0, resTotal = 0, resDropped = 0;
  var startedAt = Date.now(), listeners = new Set();

  function resetRes() { resRing = new Array(RES_CAP); resHead = 0; resCount = 0; resTotal = 0; resDropped = 0; }
  function normalizeResPath(raw) {
    var s = typeof raw === "string" ? raw : "";
    if (!s) return "";
    if (/^(?:data|blob):/i.test(s)) return s.slice(0, s.indexOf(":")).toLowerCase() + ":{omitted}";
    var p = s;
    try {
      if (typeof w.URL === "function") p = new w.URL(s, (w.location && w.location.href) || "http://localhost/").pathname || "/";
      else p = s.replace(/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\/[^/?#]*/, "");
    } catch (e) { p = s.replace(/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\/[^/?#]*/, ""); }
    var q = p.indexOf("?");
    if (q >= 0) p = p.slice(0, q);
    var h = p.indexOf("#");
    if (h >= 0) p = p.slice(0, h);
    if (p.charAt(0) !== "/") p = "/" + p;
    p = p.replace(/\/s\/[^/]+(?=\/|$)/g, "/s/{session}").replace(/[0-9a-fA-F]{32,}/g, "[hex]");
    return p.length > RES_PATH_MAX ? p.slice(0, RES_PATH_MAX) : p;
  }
  function recordResource(e) {
    if (!e || typeof e !== "object" || (e.entryType && e.entryType !== "resource")) return;
    var path = normalizeResPath(e.name);
    var hasStatus = typeof e.responseStatus === "number" && isFinite(e.responseStatus);
    var status = hasStatus ? Math.max(0, Math.floor(e.responseStatus)) : 0;
    var omittedScheme = path === "data:{omitted}" || path === "blob:{omitted}";
    var aborted = !omittedScheme && e.responseStatus === 0 && !(e.transferSize > 0 || e.decodedBodySize > 0 || e.encodedBodySize > 0);
    var dur = typeof e.duration === "number" && isFinite(e.duration) && e.duration >= 0 ? Math.round(e.duration * 10) / 10 : 0;
    if (!RES_PATH_RE.test(path) && status < 400 && !aborted && dur < RES_SLOW_MS) return;
    var origin = 0;
    try {
      var po = w.performance && w.performance.timeOrigin;
      if (typeof po === "number" && isFinite(po) && po > 0) origin = po;
    } catch (x) { /* no performance clock */ }
    var startTime = typeof e.startTime === "number" && isFinite(e.startTime) && e.startTime >= 0 ? e.startTime : 0;
    var transfer = typeof e.transferSize === "number" && isFinite(e.transferSize) && e.transferSize >= 0 ? Math.round(e.transferSize) : 0;
    var initType = typeof e.initiatorType === "string" && /^[A-Za-z0-9_-]+$/.test(e.initiatorType) ? e.initiatorType.slice(0, 32) : "";
    resRing[resHead] = {
      t: Math.round((origin || startedAt) + startTime),
      path: path,
      status: status,
      durationMs: dur,
      transferSize: transfer,
      initiatorType: initType
    };
    resHead = (resHead + 1) % RES_CAP;
    resTotal++;
    if (resCount < RES_CAP) resCount++; else resDropped++;
  }

  function clip(s, n) { s = String(s); return s.length > n ? s.slice(0, n) + "…(+" + (s.length - n) + ")" : s; }
  function tagOf(n) {
    try { return n.nodeName.toLowerCase() + (n.id ? "#" + n.id : "") + (typeof n.className === "string" && n.className ? "." + n.className.trim().split(/\s+/).slice(0, 3).join(".") : ""); } catch (e) { return "node"; }
  }
  // brief(v): bounded structural summary; never walks more than a few dozen values.
  function brief(v, depth) {
    try {
      if (v === null || v === undefined) return String(v);
      var t = typeof v;
      if (t === "string") return clip(v, ARG_MAX);
      if (t === "number" || t === "boolean" || t === "bigint") return String(v);
      if (t === "function") return "[function " + (v.name || "anonymous") + "]";
      if (t === "symbol") return String(v);
      if (v instanceof Error) return clip(v.name + ": " + v.message + (v.stack ? "\n" + clip(v.stack, STACK_MAX) : ""), ARG_MAX + STACK_MAX);
      if (typeof v.nodeType === "number" && v.nodeName) return "<" + tagOf(v) + ">";
      if (depth <= 0) return Array.isArray(v) ? "[Array(" + v.length + ")]" : "[Object]";
      if (Array.isArray(v)) {
        var a = [];
        for (var i = 0; i < v.length && i < 6; i++) a.push(brief(v[i], depth - 1));
        return "[" + a.join(", ") + (v.length > 6 ? ", …" + (v.length - 6) : "") + "]";
      }
      var ks = Object.keys(v), o = [];
      for (var j = 0; j < ks.length && j < 8; j++) o.push(ks[j] + ": " + brief(v[ks[j]], depth - 1));
      return "{" + o.join(", ") + (ks.length > 8 ? ", …" + (ks.length - 8) : "") + "}";
    } catch (e) { return "[unserializable]"; }
  }
  function push(kind, data) {
    var e = data || {};
    e.seq = ++seq;
    e.kind = kind;
    e.t = Date.now();
    try { e.perf = Math.round(w.performance.now()); } catch (x) { /* no performance clock */ }
    ring[head] = e;
    head = (head + 1) % CAP;
    if (count < CAP) count++; else dropped++;
    listeners.forEach(function (fn) {
      try { fn(e); } catch (x) { /* diagnostics cannot break the page */ }
    });
  }
  function targetInfo(t) {
    var src = "";
    try { src = t.currentSrc || t.src || t.href || t.data || ""; } catch (e) { /* detached */ }
    return { tag: clip(tagOf(t), 200), url: clip(src, 600) };
  }

  var rawConsole = {};
  ["error", "warn"].forEach(function (lvl) {
    var c = w.console;
    if (!c || typeof c[lvl] !== "function") return;
    rawConsole[lvl] = c[lvl];
    c[lvl] = function () {
      try {
        var parts = [];
        for (var i = 0; i < arguments.length && i < 6; i++) parts.push(brief(arguments[i], 2));
        push("console." + lvl, { msg: clip(parts.join(" "), ENTRY_MAX) });
      } catch (e) { /* capture never breaks logging */ }
      return rawConsole[lvl].apply(this, arguments);
    };
  });

  w.addEventListener("error", function (ev) {
    try {
      var t = ev && ev.target;
      if (t && t !== w && t.nodeType === 1) { push("resource-error", targetInfo(t)); return; }
      push("error", {
        msg: clip(ev && ev.message || "", ENTRY_MAX), file: clip(ev && ev.filename || "", 300),
        line: ev && ev.lineno || 0, col: ev && ev.colno || 0,
        stack: ev && ev.error && ev.error.stack ? clip(ev.error.stack, STACK_MAX) : ""
      });
    } catch (e) { /* ignore */ }
  }, true);
  w.addEventListener("unhandledrejection", function (ev) {
    try { push("unhandledrejection", { msg: brief(ev && ev.reason, 2) }); } catch (e) { /* ignore */ }
  });
  document.addEventListener("securitypolicyviolation", function (ev) {
    try {
      push("csp", { directive: clip(ev.violatedDirective || "", 200), blocked: clip(ev.blockedURI || "", 300), file: clip(ev.sourceFile || "", 300), line: ev.lineNumber || 0 });
    } catch (e) { /* ignore */ }
  }, true);

  // Canvas contexts are remembered weakly so the dump can ask isContextLost() later; the wrapper
  // only records the first context per canvas and always returns the native result.
  var ctxOf = typeof WeakMap === "function" ? new WeakMap() : null;
  try {
    var proto = w.HTMLCanvasElement && w.HTMLCanvasElement.prototype, nativeGet = proto && proto.getContext;
    if (ctxOf && nativeGet) {
      proto.getContext = function (type) {
        var c = nativeGet.apply(this, arguments);
        try { if (c && !ctxOf.has(this)) ctxOf.set(this, { type: String(type), ctx: c }); } catch (e) { /* ignore */ }
        return c;
      };
    }
  } catch (e) { /* canvas unavailable */ }
  ["webglcontextlost", "webglcontextrestored", "webglcontextcreationerror", "contextlost", "contextrestored"].forEach(function (n) {
    w.addEventListener(n, function (ev) {
      try {
        var canvas = n.indexOf("webgl") !== 0;
        if (canvas && String(ev.target.nodeName).toLowerCase() !== "canvas") return;
        push(canvas ? "canvas" : "webgl", { name: n, target: ev && ev.target ? clip(tagOf(ev.target), 200) : "", info: clip(ev && ev.statusMessage || "", 200) });
      } catch (e) { /* ignore */ }
    }, true);
  });

  function life(name) { try { push("lifecycle", { name: name, vis: document.visibilityState, focus: document.hasFocus() }); } catch (e) { /* ignore */ } }
  ["pageshow", "pagehide", "freeze", "resume", "online", "offline", "load"].forEach(function (n) { w.addEventListener(n, function (ev) { life(ev && ev.persisted ? n + "(persisted)" : n); }, true); });
  document.addEventListener("visibilitychange", function () { life("visibilitychange"); });
  document.addEventListener("DOMContentLoaded", function () { life("DOMContentLoaded"); });
  life("install");

  try {
    if (typeof w.PerformanceObserver === "function") {
      var resObs = new w.PerformanceObserver(function (list) {
        try {
          var entries = list && typeof list.getEntries === "function" ? list.getEntries() : null;
          if (!entries) return;
          for (var i = 0; i < entries.length; i++) recordResource(entries[i]);
        } catch (e) { /* diagnostics cannot break the page */ }
      });
      resObs.observe({ type: "resource", buffered: true });
    }
  } catch (e) { /* resource observer unsupported */ }

  w.WsFrontendLog = {
    cap: CAP,
    subscribe: function (fn) {
      listeners.add(fn);
      return function () { listeners.delete(fn); };
    },
    incident: function (kind, msg, source) {
      if (kind !== "boot" && kind !== "intervention" && kind !== "unclean-exit") return;
      push(kind, { msg: clip(msg, ENTRY_MAX), file: clip(source || "", 512) });
    },
    snapshot: function () {
      var out = [], from = count < CAP ? 0 : head;
      for (var i = 0; i < count; i++) out.push(ring[(from + i) % CAP]);
      return { cap: CAP, installedAt: startedAt, total: seq, dropped: dropped, entries: out };
    },
    resourceSnapshot: function () {
      var out = new Array(resCount), from = resCount < RES_CAP ? 0 : resHead;
      for (var i = 0; i < resCount; i++) out[i] = resRing[(from + i) % RES_CAP];
      return { cap: RES_CAP, total: resTotal, dropped: resDropped, entries: out };
    },
    // contextOf(canvas): {type, lost} for a canvas whose context was created after install, else null.
    contextOf: function (cv) {
      try {
        var r = ctxOf && ctxOf.get(cv);
        if (!r) return null;
        var lost = typeof r.ctx.isContextLost === "function" ? !!r.ctx.isContextLost() : null;
        return { type: r.type, lost: lost };
      } catch (e) { return null; }
    },
    clear: function () { ring = new Array(CAP); head = 0; count = 0; dropped = 0; resetRes(); }
  };
})();
