  function recordLoafEntry(entry) {
    var dur = typeof entry.duration === "number" ? entry.duration : 0;
    if (dur < STALL_THRESHOLD_MS) return;

    var startPerf = typeof entry.startTime === "number" ? entry.startTime : nowPerf();
    var endPerf = startPerf + dur;
    var perfNow = nowPerf();
    var wallTs = Math.round(Date.now() - Math.max(0, perfNow - startPerf));

    var renderMs = null;
    if (typeof entry.renderStart === "number" && entry.renderStart > 0 && endPerf >= entry.renderStart) {
      renderMs = round1(endPerf - entry.renderStart);
    }
    var renderTailMs = null;
    if (typeof entry.styleAndLayoutStart === "number" && entry.styleAndLayoutStart > 0 && endPerf >= entry.styleAndLayoutStart) {
      renderTailMs = round1(endPerf - entry.styleAndLayoutStart);
    }
    var allForced = 0;
    if (Array.isArray(entry.scripts)) for (var i = 0; i < entry.scripts.length; i++) allForced += Number(entry.scripts[i] && entry.scripts[i].forcedStyleAndLayoutDuration) || 0;
    var scripts = extractScripts(entry);
    var scriptForcedStyleSumMs = round1(scripts.reduce(function (sum, sc) { return sum + sc.forcedStyleMs; }, 0));

    var firstUIEventDeltaMs = null;
    if (typeof entry.firstUIEventTimestamp === "number" && entry.firstUIEventTimestamp > 0 && startPerf >= entry.firstUIEventTimestamp) {
      firstUIEventDeltaMs = round1(startPerf - entry.firstUIEventTimestamp);
    }

    var stall = {
      id: "",
      wallTs: wallTs,
      frameKind: capturedFrameKind,
      source: "loaf",
      sources: ["loaf"],
      durMs: round1(dur),
      blockingMs: typeof entry.blockingDuration === "number" ? round1(entry.blockingDuration) : null,
      renderMs: renderMs,
      forcedStyleMs: renderTailMs !== null ? renderTailMs : allForced > 0 ? round1(allForced) : null, // deprecated v1 metric, preserved for older readers
      loafDurationMs: round1(dur),
      allScriptForcedStyleSumMs: round1(allForced),
      capturedScriptCount: scripts.length, totalScriptCount: Array.isArray(entry.scripts) ? entry.scripts.length : 0,
      renderTailMs: renderTailMs,
      scriptForcedStyleSumMs: scriptForcedStyleSumMs,
      firstUIEventDeltaMs: firstUIEventDeltaMs,
      trigger: null,
      scripts: scripts,
      crumbs: collectTailCrumbs(startPerf, endPerf)
    };
    pushOrUpsertLocal(stall, startPerf, endPerf);
  }

  function recordLongTaskEntry(entry) {
    var dur = typeof entry.duration === "number" ? entry.duration : 0;
    if (dur < STALL_THRESHOLD_MS) return;

    var startPerf = typeof entry.startTime === "number" ? entry.startTime : nowPerf();
    var endPerf = startPerf + dur;
    var perfNow = nowPerf();
    var wallTs = Math.round(Date.now() - Math.max(0, perfNow - startPerf));
    var containerKind = "";
    if (Array.isArray(entry.attribution) && entry.attribution.length > 0 && entry.attribution[0]) {
      containerKind = scrubString(entry.attribution[0].name || entry.attribution[0].containerType || "");
    }

    var stall = {
      id: "",
      wallTs: wallTs,
      frameKind: capturedFrameKind,
      source: "longtask",
      sources: ["longtask"],
      durMs: round1(dur),
      blockingMs: round1(Math.max(0, dur - 50)),
      renderMs: null,
      forcedStyleMs: null,
      firstUIEventDeltaMs: null,
      trigger: containerKind ? { kind: "longtask", op: containerKind, durMs: round1(dur) } : null,
      scripts: [],
      crumbs: collectTailCrumbs(startPerf, endPerf)
    };
    pushOrUpsertLocal(stall, startPerf, endPerf);
  }

  function recordSpanStall(crumbRec, startPerf, endPerf) {
    var stall = {
      id: "",
      wallTs: crumbRec.wallTs,
      frameKind: crumbRec.frameKind,
      source: "span",
      sources: ["span"],
      durMs: crumbRec.durMs,
      blockingMs: null,
      renderMs: null,
      forcedStyleMs: null,
      firstUIEventDeltaMs: null,
      trigger: {
        kind: crumbRec.kind,
        op: crumbRec.op,
        durMs: crumbRec.durMs
      },
      scripts: [],
      crumbs: collectTailCrumbs(startPerf, endPerf)
    };
    pushOrUpsertLocal(stall, startPerf, endPerf);
  }

  function extractMinorTop(entry) {
    if (!entry || !Array.isArray(entry.scripts) || entry.scripts.length === 0) return { label: "", forcedMs: 0 };
    var best = null;
    var bestDur = -1;
    for (var i = 0; i < entry.scripts.length; i++) {
      var s = entry.scripts[i];
      if (!s) continue;
      var d = typeof s.duration === "number" && isFinite(s.duration) ? s.duration : 0;
      if (!best || d > bestDur) {
        best = s;
        bestDur = d;
      }
    }
    if (!best) return { label: "", forcedMs: 0 };
    var inv = scrubString(typeof best.invoker === "string" ? best.invoker : "");
    var fn = scrubString(typeof best.sourceFunctionName === "string" ? best.sourceFunctionName : "");
    var label = "";
    if (inv && fn && inv.indexOf(fn) === -1) label = inv + " (" + fn + ")";
    else label = inv || fn;
    if (!label && typeof best.sourceURL === "string" && best.sourceURL) {
      label = basename(scrubUrlPath(best.sourceURL));
    }
    return { label: label ? clampStr(label, 96) : "", target: invokerTarget(best.invoker), forcedMs: Number(best.forcedStyleAndLayoutDuration) || 0 };
  }

  function applyMinorLoaf(durMs, topInvoker, forcedMs) {
    var dur = round1(Number(durMs));
    if (!isFinite(dur) || dur < MINOR_LOAF_MIN_MS || dur >= STALL_THRESHOLD_MS) return null;
    var label = typeof topInvoker === "string" ? clampStr(scrubString(topInvoker), 96) : "";
    label = label || "<unknown>";
    minorCount += 1;
    if (dur >= minorMaxMs) {
      minorMaxMs = dur;
      minorTopInvoker = label;
    }
    minorSamples[minorSampleHead] = { invoker: label, durMs: dur, forcedStyleMs: round1(Number(forcedMs)) };
    minorSampleHead = (minorSampleHead + 1) % MINOR_SAMPLE_CAP;
    if (minorSampleCount < MINOR_SAMPLE_CAP) minorSampleCount++;
    return { durMs: dur, topInvoker: label, forcedStyleMs: round1(Number(forcedMs)) };
  }

  function recordMinorLoaf(entry) {
    var top = extractMinorTop(entry);
    var rec = applyMinorLoaf(entry.duration, top.label, top.forcedMs);
    if (!rec) return;
    var endPerf = (typeof entry.startTime === "number" ? entry.startTime : nowPerf()) + entry.duration;
    rec.crumbs = collectTailCrumbs(entry.startTime, endPerf).filter(function (c) { return c.ts + c.durMs >= entry.startTime; });
    rec.target = top.target || null;
    retainMinorDetails(rec);
    if (minorRelayFn) {
      try { minorRelayFn(rec); } catch (x) {}
    }
    if (modalOpen && modalEls) syncModalSubtitle(modalEls, stalls.length);
  }

  function retainMinorDetails(rec) {
    var target = sanitizeTarget(rec.target);
    if ((!rec.crumbs || !rec.crumbs.length) && !target) return;
    var detail = { durMs: rec.durMs, topInvoker: rec.topInvoker, forcedStyleMs: rec.forcedStyleMs,
      crumbs: (rec.crumbs || []).slice(-STALL_CRUMB_TAIL).filter(function (c) { return c && typeof c === "object"; }).map(copyWhitelistedCrumb) };
    if (target) detail.target = target;
    minorDetails.push(detail);
    if (minorDetails.length > 16) minorDetails.shift();
  }

  function ingestMinor(raw) {
    if (!raw || typeof raw !== "object") return false;
    var rec = applyMinorLoaf(raw.durMs, raw.topInvoker, raw.forcedStyleMs);
    if (!rec) return false;
    rec.target = sanitizeTarget(raw.target);
    rec.crumbs = Array.isArray(raw.crumbs) ? raw.crumbs : [];
    retainMinorDetails(rec);
    if (modalOpen && modalEls) syncModalSubtitle(modalEls, stalls.length);
    return true;
  }

  function ingestEntries(entries) {
    if (!Array.isArray(entries)) return;
    for (var i = 0; i < entries.length; i++) {
      var e = entries[i];
      if (!e || typeof e.duration !== "number") continue;
      if (e.entryType === "long-animation-frame") {
        if (e.duration >= STALL_THRESHOLD_MS) recordLoafEntry(e);
        else if (e.duration >= MINOR_LOAF_MIN_MS) recordMinorLoaf(e);
      } else if (e.entryType === "longtask") {
        if (e.duration >= STALL_THRESHOLD_MS) recordLongTaskEntry(e);
      }
    }
  }

  function sanitizeStall(s, resolve) {
    if (!s || typeof s !== "object") return null;
    var durMs = round1(Number(s.durMs));
    if (!isFinite(durMs) || durMs < STALL_THRESHOLD_MS) return null;

    var out = {
      id: typeof s.id === "string" ? clampStr(scrubString(s.id), 48) : "",
      wallTs: roundMs(s.wallTs),
      frameKind: typeof s.frameKind === "string" ? clampStr(scrubString(s.frameKind), 24) : "unknown",
      source: (s.source === "loaf" || s.source === "longtask" || s.source === "span") ? s.source : "span",
      sources: [],
      durMs: durMs,
      blockingMs: typeof s.blockingMs === "number" && isFinite(s.blockingMs) ? round1(s.blockingMs) : null,
      renderMs: typeof s.renderMs === "number" && isFinite(s.renderMs) ? round1(s.renderMs) : null,
      forcedStyleMs: typeof s.forcedStyleMs === "number" && isFinite(s.forcedStyleMs) ? round1(s.forcedStyleMs) : null,
      loafDurationMs: s.source === "loaf" ? round1(Number(s.loafDurationMs) || durMs) : null,
      allScriptForcedStyleSumMs: typeof s.allScriptForcedStyleSumMs === "number" && isFinite(s.allScriptForcedStyleSumMs) ? round1(s.allScriptForcedStyleSumMs) : null,
      capturedScriptCount: typeof s.capturedScriptCount === "number" ? Math.max(0, Math.floor(s.capturedScriptCount)) : null,
      totalScriptCount: typeof s.totalScriptCount === "number" ? Math.max(0, Math.floor(s.totalScriptCount)) : null,
      renderTailMs: typeof s.renderTailMs === "number" && isFinite(s.renderTailMs) ? round1(s.renderTailMs) : null,
      scriptForcedStyleSumMs: typeof s.scriptForcedStyleSumMs === "number" && isFinite(s.scriptForcedStyleSumMs) ? round1(s.scriptForcedStyleSumMs) : null,
      firstUIEventDeltaMs: typeof s.firstUIEventDeltaMs === "number" && isFinite(s.firstUIEventDeltaMs) ? round1(s.firstUIEventDeltaMs) : null,
      trigger: null,
      scripts: [],
      crumbs: []
    };

    if (Array.isArray(s.sources)) {
      for (var k = 0; k < s.sources.length && out.sources.length < 4; k++) {
        if (s.sources[k] === "loaf" || s.sources[k] === "longtask" || s.sources[k] === "span") {
          out.sources.push(s.sources[k]);
        }
      }
    }
    if (out.sources.length === 0) out.sources.push(out.source);

    if (s.trigger && typeof s.trigger === "object") {
      out.trigger = {
        kind: scrubString(String(s.trigger.kind || "")),
        op: scrubString(String(s.trigger.op || "")),
        durMs: round1(Number(s.trigger.durMs) || 0)
      };
    }

    if (Array.isArray(s.scripts)) {
      for (var i = 0; i < s.scripts.length && out.scripts.length < TOP_SCRIPTS_CAP; i++) {
        var sc = s.scripts[i];
        if (!sc || typeof sc !== "object") continue;
        var copy = {
          invoker: scrubString(String(sc.invoker || "")),
          invokerType: scrubString(String(sc.invokerType || "")),
          sourceURL: scrubUrlPath(String(sc.sourceURL || "")),
          rawCharOffset: typeof sc.rawCharOffset === "number" ? sc.rawCharOffset : undefined,
          rawLine: typeof sc.rawLine === "number" ? sc.rawLine : 0,
          sameWindow: sc.sameWindow === true, windowRole: scrubString(sc.windowRole || "unknown"),
          mapVerified: sc.mapVerified === true, bundleHash: identityHash(sc.bundleHash),
          attribution: typeof sc.rawCharOffset === "number" ? scrubString(sc.attribution || "unmapped-inline") : "approx-fallback",
          unmappedReason: scrubString(sc.unmappedReason || (typeof sc.rawCharOffset !== "number" ? "legacy-premapped" : "")),
          mappedFile: scrubString(String(sc.mappedFile || "")),
          charOffset: typeof sc.charOffset === "number" && isFinite(sc.charOffset) ? Math.floor(sc.charOffset) : null,
          approxLine: typeof sc.approxLine === "number" && isFinite(sc.approxLine) ? Math.floor(sc.approxLine) : null,
          localLine: typeof sc.localLine === "number" && isFinite(sc.localLine) ? Math.floor(sc.localLine) : null,
          col: typeof sc.col === "number" && isFinite(sc.col) ? Math.floor(sc.col) : null,
          loc: scrubString(String(sc.loc || "")),
          fn: scrubString(String(sc.fn || "")),
          durMs: round1(Number(sc.durMs) || 0),
          forcedStyleMs: round1(Number(sc.forcedStyleMs) || 0),
          pauseMs: round1(Number(sc.pauseMs) || 0),
          windowAttribution: scrubString(String(sc.windowAttribution || ""))
        };
        retainMap(copy, sc._sourceMap);
        out.scripts.push(resolve ? resolveScript(copy) : copy);
      }
    }

    if (Array.isArray(s.crumbs)) {
      var tail = s.crumbs.slice(-STALL_CRUMB_TAIL);
      for (var j = 0; j < tail.length; j++) {
        if (tail[j] && typeof tail[j] === "object") {
          out.crumbs.push(copyWhitelistedCrumb(tail[j]));
        }
      }
    }
    return out;
  }

  function cloneStall(s, resolve) {
    return sanitizeStall(s, resolve === true);
  }

  function getStalls() {
    var out = [];
    for (var i = 0; i < stalls.length; i++) out.push(cloneStall(stalls[i], true));
    return out;
  }

  function getCrumbs() {
    var out = [];
    var idx = crumbCount < CRUMB_CAP ? 0 : crumbHead;
    for (var i = 0; i < crumbCount; i++) {
      var item = crumbRing[(idx + i) % CRUMB_CAP];
      if (item) out.push(copyWhitelistedCrumb(item));
    }
    return out;
  }

  function getMinorStats() {
    // Exact counts over a bounded recent window; aggregate/sort only on export.
    var byInvoker = Object.create(null);
    for (var i = 0; i < minorSampleCount; i++) {
      var sample = minorSamples[i];
      var bucket = byInvoker[sample.invoker];
      if (!bucket) bucket = byInvoker[sample.invoker] = { invoker: sample.invoker, count: 0, totalMs: 0, maxMs: 0, maxForcedStyleMs: 0 };
      bucket.count++;
      bucket.totalMs += sample.durMs;
      bucket.maxMs = Math.max(bucket.maxMs, sample.durMs);
      bucket.maxForcedStyleMs = Math.max(bucket.maxForcedStyleMs, sample.forcedStyleMs);
    }
    var invokers = Object.keys(byInvoker).map(function (key) { return byInvoker[key]; })
      .sort(function (a, b) { return b.count - a.count || b.totalMs - a.totalMs; });
    var other = { invoker: "<other>", count: 0, totalMs: 0, maxMs: 0, maxForcedStyleMs: 0 };
    for (var j = MINOR_INVOKER_CAP; j < invokers.length; j++) {
      var v = invokers[j]; other.count += v.count; other.totalMs += v.totalMs;
      other.maxMs = Math.max(other.maxMs, v.maxMs); other.maxForcedStyleMs = Math.max(other.maxForcedStyleMs, v.maxForcedStyleMs);
    }
    invokers = invokers.slice(0, MINOR_INVOKER_CAP);
    if (other.count) invokers.push(other);
    invokers.forEach(function (v) { v.totalMs = round1(v.totalMs); });
    return { count100to399: minorCount, maxMs100to399: minorMaxMs,
      topInvoker: minorTopInvoker, // compatibility alias for maxInvoker
      count: minorCount, maxMs: minorMaxMs, maxInvoker: minorTopInvoker,
      invokerWindowCount: minorSampleCount, invokerWindowCapacity: MINOR_SAMPLE_CAP,
      invokerSamplesDropped: minorCount - minorSampleCount,
      invokerPolicy: "top-16-plus-other; recent window; one dominant invoker per frame; durations are frame durations; maxForcedStyleMs is dominant-script forced layout",
      invokers: invokers, recent: minorDetails.map(function (rec) {
        var detail = { durMs: rec.durMs, topInvoker: rec.topInvoker, forcedStyleMs: rec.forcedStyleMs, crumbs: rec.crumbs.map(copyWhitelistedCrumb) };
        if (rec.target) detail.target = sanitizeTarget(rec.target);
        return detail;
      }) };
  }

  function clear() {
    stalls = [];
    localWindowRefs = [];
    minorCount = 0;
    minorMaxMs = 0;
    minorTopInvoker = "";
    minorSamples = new Array(MINOR_SAMPLE_CAP);
    minorSampleHead = 0;
    minorSampleCount = 0;
    minorDetails = [];
    crumbRing = new Array(CRUMB_CAP);
    crumbHead = 0;
    crumbCount = 0;
    selectedId = "";
    notify(null);
  }

  function setRelay(fn) {
    relayFn = typeof fn === "function" ? fn : null;
    if (relayFn && stalls.length > 0) {
      for (var i = 0; i < stalls.length; i++) emitRelay(stalls[i]);
    }
  }

  function setMinorRelay(fn) {
    minorRelayFn = typeof fn === "function" ? fn : null;
  }

  function onChange(fn) {
    if (typeof fn === "function" && listeners.indexOf(fn) === -1) {
      listeners.push(fn);
    }
  }

  function start() {
    if (started) return observerMode;
    started = true;
    if (typeof PerformanceObserver !== "function") return observerMode;
    var supported = PerformanceObserver.supportedEntryTypes;
    var hasLoaf = Array.isArray(supported) && supported.indexOf("long-animation-frame") !== -1;
    var hasLongTask = !Array.isArray(supported) || supported.indexOf("longtask") !== -1;

    if (hasLoaf) {
      try {
        observer = new PerformanceObserver(function (list) {
          if (list && typeof list.getEntries === "function") ingestEntries(list.getEntries());
        });
        observer.observe({ type: "long-animation-frame", buffered: false });
        observerMode = "loaf";
        return observerMode;
      } catch (x) {
        observer = null;
      }
    }

    if (hasLongTask) {
      try {
        observer = new PerformanceObserver(function (list) {
          if (list && typeof list.getEntries === "function") ingestEntries(list.getEntries());
        });
        try {
          observer.observe({ type: "longtask", buffered: false });
        } catch (y) {
          observer.observe({ entryTypes: ["longtask"] });
        }
        observerMode = "longtask";
      } catch (z) {
        observer = null;
        observerMode = "none";
      }
    }
    return observerMode;
  }

  function stop() {
    if (observer && typeof observer.disconnect === "function") {
      try { observer.disconnect(); } catch (x) {}
    }
    observer = null;
    started = false;
    observerMode = "none";
  }

  // ---- Server tab: on-demand daemon latency snapshot (T0: 404 = unsupported) ----

  function notFetchedServerState() {
    return { status: "not_fetched", thresholdMs: SERVER_THRESHOLD_MS, capacity: SERVER_CAP, entries: [] };
  }

  function serverErrorState(httpStatus, message) {
    var code = typeof httpStatus === "number" && isFinite(httpStatus) ? Math.max(0, Math.floor(httpStatus)) : 0;
    var msg = clampStr(scrubString(typeof message === "string" ? message : ""), 120);
    if (!msg) msg = code ? "HTTP " + code : "network error";
    return { status: "error", httpStatus: code, message: msg, entries: [] };
  }

  // Whitelist-only copy of one server entry (sanitized again as defense in depth).
  function optionalServerNumber(value, round) {
    if (typeof value !== "number" || !isFinite(value) || value < 0) return null;
    return round ? Math.round(value * 100) / 100 : value;
  }

  function sanitizeServerPhases(raw) {
    if (!raw || typeof raw !== "object" || Array.isArray(raw)) return null;
    var proto = Object.getPrototypeOf(raw);
    if (proto !== Object.prototype && proto !== null) return null;
    var out = {};
    var names = Object.keys(raw);
    for (var i = 0; i < names.length && Object.keys(out).length < 32; i++) {
      var name = scrubString(names[i]);
      if (!name || name.length > 32 ||
        name === "__proto__" || name === "constructor" ||
        !/^[!#$%&'*+\-.^_`|~0-9A-Za-z]+$/.test(name)) continue;
      var value = optionalServerNumber(raw[names[i]], true);
      if (value === null) continue;
      Object.defineProperty(out, name, { value: value, enumerable: true, configurable: true, writable: true });
    }
    return Object.keys(out).length ? out : null;
  }

  function sanitizeServerEntry(e) {
    if (!e || typeof e !== "object") return null;
    var method = typeof e.method === "string" ? e.method.toUpperCase() : "";
    var out = {
      route: scrubString(typeof e.route === "string" ? e.route : ""),
      method: /^[A-Z]{1,10}$/.test(method) ? method : "",
      status: typeof e.status === "number" && isFinite(e.status) ? Math.max(0, Math.floor(e.status)) : 0,
      durationMs: roundMs(e.duration_ms),
      completedAt: typeof e.completed_at === "string" ? clampStr(scrubString(e.completed_at), 40) : "",
      completedAtMs: roundMs(e.completed_at_ms)
    };
    if (typeof e.session_label === "string" && e.session_label) out.sessionLabel = clampStr(scrubString(e.session_label), 96);
    var fields = [
      ["queue_wait_ms", "queueWaitMs", true],
      ["attempts", "attempts", false],
      ["segments_visited", "segmentsVisited", false],
      ["archives_opened", "archivesOpened", false],
      ["bytes_inflated", "bytesInflated", false]
    ];
    for (var i = 0; i < fields.length; i++) {
      var value = optionalServerNumber(e[fields[i][0]], fields[i][2]);
      if (value !== null) out[fields[i][1]] = value;
    }
    var phases = sanitizeServerPhases(e.phases);
    if (phases) out.phases = phases;
    return out;
  }

  function parseServerSnapshot(body) {
    body = body && typeof body === "object" ? body : {};
    var threshold = typeof body.threshold_ms === "number" && isFinite(body.threshold_ms) && body.threshold_ms > 0 ? Math.round(body.threshold_ms) : SERVER_THRESHOLD_MS;
    var capacity = typeof body.capacity === "number" && isFinite(body.capacity) && body.capacity > 0 ? Math.min(100, Math.floor(body.capacity)) : SERVER_CAP;
    var raw = Array.isArray(body.entries) ? body.entries : [];
    var entries = [];
    for (var i = 0; i < raw.length && entries.length < capacity; i++) {
      var item = sanitizeServerEntry(raw[i]);
      if (item) entries.push(item);
    }
    serverFetchedMs = Date.now();
    return { status: "ok", thresholdMs: threshold, capacity: capacity, fetchedAt: new Date(serverFetchedMs).toISOString(), entries: entries };
  }

  // Exported copy of the last settled server state; never triggers a request.
  function getServerLatency() {
    return JSON.parse(JSON.stringify(serverState));
  }

  function cancelServerRequest() {
    serverSeq++;
    var ctl = serverAbort;
    serverAbort = null;
    if (ctl && typeof ctl.abort === "function") {
      try { ctl.abort(); } catch (x) {}
    }
    if (serverLoading) {
      serverLoading = false;
      serverDirty = true;
    }
  }

  function settleServer(seq, state) {
    if (seq !== serverSeq) return;
    serverAbort = null;
    serverLoading = false;
    serverState = state;
    serverDirty = true;
    if (modalOpen) renderModal();
  }

  // One request at a time: a newer request or closing the modal aborts the
  // previous one and its late response is ignored. DELETE refreshes on success.
  function serverRequest(method) {
    cancelServerRequest();
    var seq = serverSeq;
    serverLoading = true;
    serverDirty = true;
    if (modalOpen) renderModal();
    if (typeof fetch !== "function") {
      settleServer(seq, serverErrorState(0, "fetch unavailable"));
      return;
    }
    var ctl = typeof AbortController === "function" ? new AbortController() : null;
    serverAbort = ctl;
    var init = { method: method, credentials: "same-origin", cache: "no-store", headers: { Accept: "application/json" } };
    if (ctl) init.signal = ctl.signal;
    var req;
    try { req = fetch(LATENCY_LOG_PATH, init); } catch (x) { req = Promise.reject(x); }
    Promise.resolve(req).then(function (res) {
      if (seq !== serverSeq) return null;
      var code = res && typeof res.status === "number" ? res.status : 0;
      if (code === 404) return settleServer(seq, { status: "unsupported", httpStatus: 404, entries: [] });
      if (!res || !res.ok) return settleServer(seq, serverErrorState(code, res && res.statusText));
      if (method === "DELETE") return serverRequest("GET");
      return res.json().then(function (body) {
        settleServer(seq, parseServerSnapshot(body));
      }, function () {
        settleServer(seq, serverErrorState(code, "invalid response"));
      });
    }).catch(function (err) {
      if (seq !== serverSeq) return;
      settleServer(seq, serverErrorState(0, err && err.name === "AbortError" ? "aborted" : "network error"));
    });
  }

  function refreshServer() {
    if (modalOpen) serverRequest("GET");
  }

  function clearServer() {
    if (modalOpen) serverRequest("DELETE");
  }

  function formatWallTime(ms) {
    if (!ms) return "--:--:--";
    try {
      var d = new Date(ms);
      var hh = String(d.getHours()).padStart(2, "0");
      var mm = String(d.getMinutes()).padStart(2, "0");
      var ss = String(d.getSeconds()).padStart(2, "0");
      var mmm = String(d.getMilliseconds()).padStart(3, "0");
      return hh + ":" + mm + ":" + ss + "." + mmm;
    } catch (x) {
      return String(ms);
    }
  }

  function formatCrumbSummary(c) {
    var parts = [c.op || c.kind];
    if (c.phase && c.phase !== c.op) parts.push("phase=" + c.phase);
    if (c.event) parts.push("ev=" + c.event);
    if (c.region) parts.push("reg=" + c.region);
    if (c.target) parts.push("target=" + c.target.tag + (c.target.id ? "#" + c.target.id : "") + (c.target["class"] ? "." + c.target["class"].replace(/\s+/g, ".") : ""));
    if (typeof c.bytes === "number") parts.push(c.bytes + "B");
    if (typeof c.count === "number") parts.push("n=" + c.count);
    ["reason", "site", "slice", "remaining", "generation", "contextCount", "cancelled", "deferred"].forEach(function (key) {
      if (c[key] !== undefined) parts.push(key + "=" + c[key]);
    });
    if (c.durMs > 0) parts.push(c.durMs + "ms");
    return "[" + c.frameKind + "] " + parts.join(" ");
  }

