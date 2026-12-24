/* Companion diagnostics snapshot helper for WsDumpCollect (lexical var for window-less VM and IIFE joins). */
var WsDumpCollectCompanion = (function () {
  "use strict";
  function create(deps) {
    var toJson = deps.toJson, attempt = deps.attempt;
  // Companion dump snapshot: a strict field-by-field whitelist (status,
  // diagnostics, stage, rig, conductor, history); nothing is traversed
  // generically. Authored/dynamic strings keep only "[redacted]", enums
  // only closed codes, counts safe non-negative integers, and unavailable
  // or non-finite times null. Arrays are capped before any element is
  // read; a throwing probe yields {error: "unavailable"} with no raw text.
  // The snapshot stays strictly below 10000 bytes pretty-printed, by
  // deterministic reduction (shorten history, then layers, drop sections).
  var REDACTED = "[redacted]";
  var COMPANION_BUDGET_BYTES = 10000;
  var HISTORY_MAX = 16;
  var LAYERS_MAX = 16;
  var STATUS_VALUES = { "": 1, none: 1, idle: 1, loading: 1, active: 1, fallback: 1, builtin: 1 };
  var MODE_VALUES = { dormant: 1, static: 1, none: 1, fallback: 1, default: 1, pack: 1, loading: 1 };
  var HOST_VALUES = { idle: 1, loading: 1, active: 1, fallback: 1, error: 1, none: 1 };
  var HISTORY_KINDS = { fault: 1, fallback: 1, timer: 1, visibility: 1, reset: 1 };
  var HISTORY_TARGETS = { primary: 1, default: 1, fallback: 1, static: 1, none: 1 };
  var HISTORY_REASONS = { none: 1, unknown: 1, "host-fallback": 1, "host-strike": 1, "load-failure": 1, "fetch-failure": 1, "execution-failure": 1, "script-requested-fallback": 1, "conductor-requested-fallback": 1, "recovery-window-exhausted": 1 };
  var HISTORY_ACTIONS = { static: 1, fallback: 1, handoff: 1, arm: 1, fire: 1, cancel: 1, retry: 1, reset: 1, interrupt: 1, "auto-wake": 1 };
  // Closed hostReason codes (6754): absent omits the field; else [redacted].
  var HISTORY_HOST_REASONS = { "bridge-timeout": 1, "worker-start-timeout": 1, "init-timeout": 1, "hard-stall": 1, "call-timeout": 1, "self-budget": 1, "handler-throw": 1, "protocol-no-duration": 1, "protocol-error": 1, "invalid-intent": 1, "invalid-mixer-state": 1, "script-oversize": 1, "bridge-hello-failed": 1, "worker-ready-failed": 1 };
  // Legacy lastFault kinds are fixed state-machine strings; anything else
  // is dynamic text and marked. Retry forms are the 1/4..4/4 literals below.
  var LASTFAULT_KINDS = { "static fallback": 1, "static fallback, retry 1/4": 1, "static fallback, retry 2/4": 1, "static fallback, retry 3/4": 1, "static fallback, retry 4/4": 1, "static fallback, recovery exhausted": 1, "fallback to the default conductor": 1, "pack script replaced by the default conductor": 1 };
  // Enum length guard: anything over 64 chars is rejected before lookup/copy.
  var ENUM_STRING_MAX = 64;

  function unavailable() { return { error: "unavailable" }; }
  function isObj(v) { return !!v && typeof v === "object"; }
  function bool(v) { return v === true; }
  function count(v) { return Number.isSafeInteger(v) && v >= 0 ? v : 0; }
  function finiteOrNull(v) { return typeof v === "number" && isFinite(v) ? v : null; }
  function ageOrNull(v) { return typeof v === "number" && isFinite(v) && v >= 0 ? v : null; }
  function authored(v) { if (typeof v === "string") return v.length ? REDACTED : ""; return v == null ? null : REDACTED; }
  function enumOrMarker(v, set) { return typeof v === "string" && v.length <= ENUM_STRING_MAX && Object.prototype.hasOwnProperty.call(set, v) ? v : REDACTED; }
  function lastFaultKind(v) {
    if (typeof v !== "string") return v == null ? null : REDACTED;
    return v.length <= ENUM_STRING_MAX && Object.prototype.hasOwnProperty.call(LASTFAULT_KINDS, v) ? v : REDACTED;
  }
  // Element count to read from an untrusted array, capped before any element
  // is touched; -1 when the value is not an array at all.
  function boundedLength(v, cap) {
    if (!Array.isArray(v)) return -1;
    var n = v.length;
    return typeof n === "number" && isFinite(n) && n > 0 ? Math.min(Math.floor(n), cap) : 0;
  }
  function cleanLayer(raw) {
    var id = raw.id;
    return {
      id: id === "base" ? "base" : authored(id),
      key: authored(raw.key),
      clip: authored(raw.clip),
      duration: finiteOrNull(raw.duration),
      time: finiteOrNull(raw.time),
      loop: bool(raw.loop),
      weight: finiteOrNull(raw.weight),
      speed: finiteOrNull(raw.speed),
      holding: bool(raw.holding),
      fadingOut: bool(raw.fadingOut),
      finished: bool(raw.finished)
    };
  }
  // Serializes layered-mixer lanes: the base lane is the one whose id is
  // explicitly "base" (wherever it sits in the list), never merely the
  // first entry; every other lane is an overlay. Live lane/slot objects
  // are never copied, only the primitive lane fields above.
  function cleanLayers(rawLayers) {
    var out = { layers: [], base: null, overlays: [] }, n = boundedLength(rawLayers, LAYERS_MAX), i;
    if (n < 0) return out;
    for (i = 0; i < n; i++) {
      var entry = attempt(function () { var raw = rawLayers[i]; return isObj(raw) ? cleanLayer(raw) : null; }, null);
      if (!entry) continue;
      out.layers.push(entry);
      if (entry.id === "base" && out.base === null) out.base = entry; else out.overlays.push(entry);
    }
    return out;
  }
  function cleanActiveClip(raw) {
    return {
      duration: finiteOrNull(raw.duration),
      time: finiteOrNull(raw.time),
      loop: bool(raw.loop),
      weight: finiteOrNull(raw.weight),
      holding: bool(raw.holding),
      fadingOut: bool(raw.fadingOut),
      suspended: bool(raw.suspended)
    };
  }
  function cleanMixerFault(raw) {
    if (!isObj(raw)) return null;
    return { atMs: ageOrNull(raw.at) };
  }
  function cleanRig(vrm) {
    var activeClipRaw = vrm.activeClip, layersRaw = vrm.layers, laneInfo;
    if (!Array.isArray(layersRaw) && isObj(activeClipRaw)) layersRaw = activeClipRaw.layers;
    laneInfo = cleanLayers(layersRaw);
    return {
      pose: authored(vrm.pose),
      gesture: authored(vrm.gesture),
      expression: authored(vrm.expression),
      activeClip: isObj(activeClipRaw) ? cleanActiveClip(activeClipRaw) : null,
      layers: laneInfo.layers,
      mixerFault: cleanMixerFault(vrm.mixerFault),
      contextLost: bool(vrm.contextLost),
      paused: bool(vrm.paused),
      framesRendered: count(vrm.framesRendered),
      mixer: {
        schema: isObj(activeClipRaw) && activeClipRaw.schema === "ws-companion-clip/v2" ? "clip-v2" : null,
        isSentinel: typeof vrm.activeSentinel === "string" && vrm.activeSentinel.length > 0,
        base: laneInfo.base,
        overlays: laneInfo.overlays
      }
    };
  }
  function cleanStage(raw) {
    return {
      frameActive: bool(raw.frameActive),
      idleTimerActive: bool(raw.idleTimerActive),
      lastVrmRenderAt: finiteOrNull(raw.lastVrmRenderAt),
      lastVrmRenderAgeMs: ageOrNull(raw.lastVrmRenderAgeMs),
      leaseActive: bool(raw.leaseActive),
      hasMixerState: bool(raw.hasMixerState),
      mixerSeq: count(raw.mixerSeq),
      hasBaseClip: bool(raw.hasBaseClip)
    };
  }
  function cleanStageRig(C) {
    var out = { stage: null, rig: null }, dbg;
    try {
      if (!C || typeof C.debugStage !== "function") return out;
      dbg = C.debugStage();
    } catch (e) { return { stage: unavailable(), rig: unavailable() }; }
    if (!isObj(dbg)) return out;
    out.stage = attempt(function () { var s = dbg.stage; return isObj(s) ? cleanStage(s) : null; }, unavailable());
    out.rig = attempt(function () { var v = dbg.vrm; return isObj(v) ? cleanRig(v) : null; }, unavailable());
    return out;
  }
  function cleanStatus(raw) {
    if (!isObj(raw)) return null;
    return { packId: authored(raw.packId), status: enumOrMarker(raw.status, STATUS_VALUES), reason: authored(raw.reason) };
  }
  function cleanAttachment(raw) {
    if (!isObj(raw)) return null;
    return {
      packId: authored(raw.packId),
      mode: enumOrMarker(raw.mode, MODE_VALUES),
      updateAuthority: bool(raw.updateAuthority),
      recoveryCount: count(raw.recoveryCount),
      recoveryPending: bool(raw.recoveryPending),
      recoveryWindowUsed: count(raw.recoveryWindowUsed),
      recoveryWindowMax: count(raw.recoveryWindowMax),
      autoWakePending: bool(raw.autoWakePending),
      packFailed: bool(raw.packFailed),
      packReason: authored(raw.packReason),
      defaultMode: bool(raw.defaultMode),
      defaultFailed: bool(raw.defaultFailed),
      defaultPermanentFailure: bool(raw.defaultPermanentFailure),
      failureReason: authored(raw.failureReason),
      ready: bool(raw.ready),
      hostStatus: raw.hostStatus == null ? null : enumOrMarker(raw.hostStatus, HOST_VALUES)
    };
  }
  function cleanDiagnostics(raw) {
    if (!isObj(raw)) return null;
    return {
      spawns: attempt(function () { var s = raw.spawns; return isObj(s) ? { intent: count(s.intent), mixer: count(s.mixer), last: s.last == null ? null : REDACTED } : null; }, unavailable()),
      signals: attempt(function () { var s = raw.signals; return isObj(s) ? { droppedMarks: count(s.droppedMarks) } : null; }, unavailable()),
      attachment: attempt(function () { return cleanAttachment(raw.attachment); }, unavailable()),
      lastFault: attempt(function () {
        var f = raw.lastFault;
        return isObj(f) ? { kind: lastFaultKind(f.kind), message: authored(f.message), recoverable: bool(f.recoverable), atMs: ageOrNull(f.atMs) } : null;
      }, unavailable())
    };
  }
  function cleanConductor(raw) {
    if (!isObj(raw)) return null;
    var budget = raw.startupBudgetMs;
    return {
      generationId: count(raw.generationId),
      strikes: count(raw.strikes),
      paused: bool(raw.paused),
      inflight: bool(raw.inflight),
      pendingUpdatesCount: count(raw.pendingUpdatesCount),
      pendingAck: bool(raw.pendingAck),
      lastAckAgeMs: ageOrNull(raw.lastAckAgeMs),
      startupBudgetMs: typeof budget === "number" && isFinite(budget) && budget > 0 ? Math.floor(budget) : null
    };
  }
  function cleanHistory(rawHistory) {
    var n = boundedLength(rawHistory, HISTORY_MAX), out = [], i;
    if (n < 0) return null;
    for (i = 0; i < n; i++) {
      var entry = attempt(function () {
        var e = rawHistory[i];
        if (!isObj(e)) return null;
        var cleaned = {
          atMs: ageOrNull(e.atMs),
          kind: enumOrMarker(e.kind, HISTORY_KINDS),
          target: enumOrMarker(e.target, HISTORY_TARGETS),
          reason: enumOrMarker(e.reason, HISTORY_REASONS),
          recoverable: bool(e.recoverable),
          recoveryCount: count(e.recoveryCount),
          action: enumOrMarker(e.action, HISTORY_ACTIONS)
        };
        if (e.hostReason !== undefined) cleaned.hostReason = enumOrMarker(e.hostReason, HISTORY_HOST_REASONS);
        return cleaned;
      }, null);
      if (entry) out.push(entry);
    }
    return out;
  }
  function cleanRecovery(sm) {
    var rec;
    try {
      if (typeof sm.recoverySnapshot !== "function") return { conductor: null, history: null };
      rec = sm.recoverySnapshot();
    } catch (e) { return { conductor: unavailable(), history: unavailable() }; }
    if (!isObj(rec)) return { conductor: null, history: null };
    return {
      conductor: attempt(function () { return cleanConductor(rec.conductor); }, unavailable()),
      history: attempt(function () { return cleanHistory(rec.history); }, unavailable())
    };
  }
  // Byte size of the companion snapshot exactly as embedded (pretty-printed
  // through toJson one level down, as in the summary). Every emitted string
  // is a fixed marker or closed code, so the string length is the byte
  // length whenever TextEncoder is unavailable.
  function companionByteSize(o) {
    var s = toJson({ companion: o });
    try { return new TextEncoder().encode(s).length; } catch (e) { return s.length; }
  }
  function trimLayers(o, n) {
    if (o.rig && Array.isArray(o.rig.layers)) o.rig.layers = o.rig.layers.slice(0, n);
    if (o.rig && isObj(o.rig.mixer) && Array.isArray(o.rig.mixer.overlays)) o.rig.mixer.overlays = o.rig.mixer.overlays.slice(0, n);
  }
  function enforceCompanionBudget(o) {
    var steps = [
      function (x) { if (Array.isArray(x.history)) x.history = x.history.slice(-8); },
      function (x) { if (Array.isArray(x.history)) x.history = x.history.slice(-4); },
      function (x) { trimLayers(x, 4); },
      function (x) { x.history = []; },
      function (x) { trimLayers(x, 0); },
      function (x) { if (isObj(x.rig)) x.rig.activeClip = null; },
      function (x) { x.rig = null; },
      function (x) { x.history = null; },
      function (x) { x.conductor = null; },
      function (x) { x.stage = null; }
    ], i;
    for (i = 0; i < steps.length && companionByteSize(o) >= COMPANION_BUDGET_BYTES; i++) steps[i](o);
    if (companionByteSize(o) >= COMPANION_BUDGET_BYTES) { o.status = unavailable(); o.diagnostics = unavailable(); o.updateActive = null; }
  }
  // companionOf: the companion state machine snapshot, when that bundle is
  // loaded. A throwing WsCompanion/stateMachine getter records a fixed
  // "companion" entry in ctx.errors (when ctx is given) alongside the
  // marker object, so the dump keeps its failed-section diagnostic without
  // leaking raw error text; this function never throws.
  function companionOf(win, ctx) {
    try {
      var C, sm;
      try { C = win.WsCompanion; sm = C && C.stateMachine; } catch (e) {
        if (ctx && ctx.errors) ctx.errors.push({ section: "companion", error: "unavailable" });
        return unavailable();
      }
      if (!sm) return null;
      var o = {};
      o.status = attempt(function () { return cleanStatus(sm.status()); }, unavailable());
      o.updateActive = attempt(function () { return !!sm.isUpdateActive(); }, null);
      o.diagnostics = attempt(function () { return cleanDiagnostics(sm.diagnostics()); }, unavailable());
      var stageRig = cleanStageRig(C);
      o.stage = stageRig.stage;
      o.rig = stageRig.rig;
      var recovery = cleanRecovery(sm);
      o.conductor = recovery.conductor;
      o.history = recovery.history;
      enforceCompanionBudget(o);
      return o;
    } catch (e) {
      if (ctx && ctx.errors) ctx.errors.push({ section: "companion", error: "unavailable" });
      return unavailable();
    }
  }
    return { companionOf: companionOf };
  }
  return { create: create };
})();
