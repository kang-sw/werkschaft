/* UI Jank Flight Recorder: passive >=400ms LoAF/longtask & Layer C span ring buffer. */
var WsJank = (function () {
  "use strict";

  var STALL_THRESHOLD_MS = 400;
  var MINOR_LOAF_MIN_MS = 100;
  var CRUMB_CAP = 128;
  var STALL_CAP = 10;
  var STALL_CRUMB_TAIL = 25;
  var TOP_SCRIPTS_CAP = 5;
  var RE_HEX32 = /[0-9a-fA-F]{32,}/g;
  var RE_BEARER = /Bearer\s+[A-Za-z0-9._~+/=-]+/gi;
  var RE_WIN_HOME = /(?:[A-Za-z]:)?[\\/](?:Users|users)[\\/][^\\/\s"'`?#]+/g;
  var RE_NIX_HOME = /\/(?:home|Users)\/[^/\s"'`?#]+/g;
  var RE_BUNDLE_ASSET = /^(?:dashboard-(?:inline-)?[0-9a-f]{8,28}\.(?:js|css)|companion-(?:vrm|rig-studio|stage-window|clip-v2)-[0-9a-f]{24}\.mjs)$/;

  var frameInstanceId = Math.random().toString(36).slice(2, 8);
  var stallSeq = 0;
  // Page kind is stable across same-kind session swaps; timing adds no DOM probes.
  var capturedFrameKind = frameKind();

  // Fixed-size circular buffer for breadcrumbs (zero shifting or DOM reads on hot paths).
  var crumbRing = new Array(CRUMB_CAP);
  var crumbHead = 0;
  var crumbCount = 0;

  // Chronological [oldest .. newest] capped FIFO buffer (window.top or standalone holds 10).
  var stalls = [];
  var localWindowRefs = []; // Parallel local monotonic windows { id, startPerf, endPerf } on active page.

  // Bounded in-memory running summary counters for 100-399ms LoAFs (never evicts stalls[]).
  var minorCount = 0;
  var minorMaxMs = 0;
  var minorTopInvoker = "";
  var MINOR_INVOKER_CAP = 16;
  var MINOR_SAMPLE_CAP = 1024;
  var minorSamples = new Array(MINOR_SAMPLE_CAP);
  var minorSampleHead = 0;
  var minorSampleCount = 0;
  var minorDetails = []; // Last 16 attributed minor frames; separate from the major-stall FIFO.

  var started = false;
  var observerMode = "none"; // "loaf" | "longtask" | "none"
  var observer = null;
  var relayFn = null;
  var minorRelayFn = null;
  var listeners = [];

  var modalEls = null;
  var modalOpen = false;
  var selectedId = "";
  var activeOpts = null;
  var prevFocus = null;

  function nowPerf() {
    if (typeof performance !== "undefined" && typeof performance.now === "function") {
      return performance.now();
    }
    return Date.now();
  }

  function round1(v) {
    return typeof v === "number" && isFinite(v) ? Math.round(v * 10) / 10 : 0;
  }

  function roundMs(v) {
    return typeof v === "number" && isFinite(v) && v >= 0 ? Math.round(v) : 0;
  }

  function clampStr(v, max) {
    if (typeof v !== "string") return "";
    return v.length > max ? v.slice(0, max) : v;
  }

  function t(key, fallback) {
    var args = [];
    for (var i = 2; i < arguments.length; i++) args.push(arguments[i]);
    if (typeof window !== "undefined" && typeof window.wsT === "function") {
      var res = window.wsT.apply(null, [key].concat(args));
      if (res && res !== key) return res;
    }
    if (!fallback) return key;
    return fallback.replace(/\{(\d+)\}/g, function (_, idx) {
      var n = Number(idx);
      return n >= 0 && n < args.length && args[n] !== undefined && args[n] !== null ? String(args[n]) : "";
    });
  }

  function frameKind() {
    if (typeof document !== "undefined" && document.documentElement) {
      var mode = document.documentElement.getAttribute("data-mode");
      if (mode === "shell" || mode === "session" || mode === "worktree" || mode === "index" || mode === "settings") {
        return mode;
      }
    }
    if (typeof location !== "undefined" && typeof location.pathname === "string") {
      var p = location.pathname;
      if (p === "/") return "index";
      if (p === "/shell" || p.indexOf("/shell/") === 0) return "shell";
      if (p === "/settings") return "settings";
      if (p.indexOf("/w/") === 0) return "worktree";
      if (p.indexOf("/s/") === 0) return "session";
    }
    return "unknown";
  }

  function scrubString(raw) {
    if (typeof raw !== "string" || !raw) return "";
    var s = raw
      .replace(RE_BEARER, "Bearer <redacted>")
      .replace(RE_WIN_HOME, "<home>")
      .replace(RE_NIX_HOME, "<home>")
      .replace(RE_HEX32, "<redacted>");
    return clampStr(s, 160);
  }

  function scrubUrlPath(rawUrl) {
    if (typeof rawUrl !== "string" || !rawUrl) return "";
    var noQuery = rawUrl.replace(/[?#].*$/, "");
    var pathOnly = noQuery.replace(/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\/[^/]*/, "");
    // Keep only known content-addressed static filenames; runtime modules need
    // their own identity to distinguish image/shader promises from page code.
    pathOnly = pathOnly.replace(/^\/s\/([^/]+)(?=\/|$)/, function (_, seg) {
      return RE_BUNDLE_ASSET.test(seg) ? "/s/" + seg : "/s/<session>";
    });
    pathOnly = pathOnly.replace(/^\/w\/[^/]+(?=\/|$)/, "/w/<worktree>");
    return scrubString(pathOnly);
  }

  function basename(path) {
    if (!path) return "";
    var i = path.lastIndexOf("/");
    return i >= 0 ? path.slice(i + 1) : path;
  }

  function getSourceMap(win) {
    win = win || (typeof window !== "undefined" ? window : null);
    try { return win && (win.__wsJankMap || win.wsSourceMap) || null; } catch (x) { return null; }
  }

  function localResource(rawUrl) {
    if (typeof rawUrl !== "string") return false;
    var clean = rawUrl.replace(/[?#].*$/, "");
    var origin = typeof location !== "undefined" ? location.origin : "";
    if (origin && clean.indexOf(origin + "/") === 0) clean = clean.slice(origin.length);
    return /^\/s\/dashboard-(?:inline-)?[0-9a-f]{8,28}\.js$/.test(clean);
  }

  function identityHash(v) {
    return typeof v === "string" && /^[0-9a-f]{64}$/.test(v) ? v : "";
  }

  // Constant-time capture only. Retain the script's own map, never infer its
  // realm from a page URL. No DOM probes, source scans or line lookup here.
  function scriptContext(script) {
    var win = null;
    try { win = script.window; } catch (x) {}
    var role = typeof script.windowAttribution === "string" ? script.windowAttribution : "unknown";
    var same = win ? win === window : role === "self";
    var map = win ? getSourceMap(win) : same ? getSourceMap() : null;
    return { sameWindow: same, windowRole: same ? "self" : role,
      map: map, bundleHash: map ? identityHash(map.bundleHash) : "" };
  }

  function retainMap(item, map) {
    if (!map) return item;
    var local = getSourceMap();
    if (map === local || (local && (map.mapId && local.mapId ? map.mapId === local.mapId : map.bundleHash === local.bundleHash && map.frameScriptFile === local.frameScriptFile && map.inlineScriptFile === local.inlineScriptFile && map.termFile === local.termFile && map.webFile === local.webFile && map.selectFile === local.selectFile))) return item;
    // Never retain a foreign realm: a stalled iframe may be evicted next.
    var ref = typeof map.deref === "function" ? map : typeof WeakRef === "function" ? new WeakRef(map) : null;
    if (ref) Object.defineProperty(item, "_sourceMap", { value: ref });
    return item;
  }

  function lineIndex(entry) {
    if (entry._lineStarts) return entry._lineStarts;
    if (Array.isArray(entry.lineStarts)) return entry.lineStarts; // older metadata
    if (typeof entry.lineDeltas !== "string") return null;
    var index = [0], pos = 0;
    if (entry.lineDeltas) entry.lineDeltas.split(",").forEach(function (delta) { pos += parseInt(delta, 36); index.push(pos); });
    Object.defineProperty(entry, "_lineStarts", { value: index });
    return index;
  }

  function binarySearchChar(files, charPos) {
    var lo = 0;
    var hi = files.length - 1;
    while (lo <= hi) {
      var mid = (lo + hi) >> 1;
      var f = files[mid];
      if (charPos < f.startChar) {
        hi = mid - 1;
      } else if (charPos >= f.endChar) {
        lo = mid + 1;
      } else {
        return f;
      }
    }
    return null;
  }

  function binarySearchLine(files, line) {
    var lo = 0;
    var hi = files.length - 1;
    while (lo <= hi) {
      var mid = (lo + hi) >> 1;
      var f = files[mid];
      if (line < f.startLine) {
        hi = mid - 1;
      } else if (line > f.endLine) {
        lo = mid + 1;
      } else {
        return f;
      }
    }
    return null;
  }

  function resolveRangeList(ranges, line, charPos, col, out) {
    if (!Array.isArray(ranges) || ranges.length === 0) return false;
    var entry = null;
    if (line > 0) {
      entry = binarySearchLine(ranges, line);
      if (entry && (charPos < 0 || (charPos >= entry.startChar && charPos < entry.endChar))) {
        var localLine = line - entry.startLine + 1;
        out.mappedFile = entry.file;
        out.localLine = localLine;
        out.loc = entry.file + ":" + localLine + (col ? ":" + col : "");
        if (charPos >= entry.startChar && charPos < entry.endChar) {
          out.charOffset = charPos - entry.startChar;
        }
        return true;
      }
      entry = null;
    }
    if (charPos >= 0) {
      entry = binarySearchChar(ranges, charPos);
      if (entry) {
        var charOffset = charPos - entry.startChar;
        out.mappedFile = entry.file;
        out.charOffset = charOffset;
        var starts = lineIndex(entry);
        if (starts && starts.length) {
          var lo = 0, hi = starts.length;
          while (lo < hi) {
            var mid = (lo + hi) >> 1;
            if (starts[mid] <= charOffset) lo = mid + 1;
            else hi = mid;
          }
          out.localLine = lo;
          out.loc = entry.file + ":" + lo + (col ? ":" + col : "");
        } else {
          // Explicit compatibility fallback for maps emitted before lineStarts.
          var spanChars = Math.max(1, entry.endChar - entry.startChar);
          var spanLines = Math.max(1, entry.endLine - entry.startLine + 1);
          out.approxLine = Math.min(spanLines, Math.max(1, Math.floor((charOffset / spanChars) * spanLines) + 1));
          out.attribution = "approx-fallback";
          out.loc = entry.file + ":~" + out.approxLine + "+" + charOffset;
        }
        return true;
      }
    }
    return false;
  }

  function mapLocation(info, overrideMap) {
    info = info || {};
    var map = overrideMap || getSourceMap();
    var rawUrl = typeof info.url === "string" ? info.url : "";
    var cleanPath = scrubUrlPath(rawUrl);
    var base = basename(cleanPath);
    var charPos = typeof info.charPos === "number" && isFinite(info.charPos) && info.charPos >= 0 ? Math.floor(info.charPos) : -1;
    var line = typeof info.line === "number" && isFinite(info.line) && info.line >= 1 ? Math.floor(info.line) : 0;
    var col = typeof info.col === "number" && isFinite(info.col) && info.col >= 0 ? Math.floor(info.col) : 0;
    var out = { sourceURL: cleanPath, rawCharOffset: charPos, mappedFile: "", charOffset: null,
      approxLine: null, localLine: null, col: col > 0 ? col : null,
      sameWindow: info.sameWindow !== false, windowRole: info.windowRole || "self",
      attribution: info.sameWindow === false ? "unmapped-descendant" : "unmapped-inline",
      loc: line ? base + ":" + line + (col ? ":" + col : "") : (base || (charPos >= 0 ? "char+" + charPos : "")) };
    if (info.mapVerified === false || (info.sameWindow === false && !info.mapVerified)) return out;
    if (info.bundleHash && (!map || info.bundleHash !== map.bundleHash)) return out;
    // Require an exact resource path on this origin. A matching basename on
    // another host/path or an arbitrary document URL proves no bundle identity.
    var resource = rawUrl.replace(/[?#].*$/, "");
    if (/^https?:\/\//.test(resource)) {
      var origin = typeof location !== "undefined" ? location.origin : "";
      if (!origin || resource.indexOf(origin + "/") !== 0) return out;
      resource = resource.slice(origin.length);
    }
    if (!map || resource !== "/s/" + base) return out;
    var ranges = null;
    var exact = "exact-bundle";
    if (base === map.scriptFile) ranges = map.files;
    else if (base === map.inlineScriptFile) { ranges = map.inlineFiles || map.files; exact = "exact-inline-bundle"; }
    else if (base === map.frameScriptFile) ranges = map.frameFiles;
    else if (map.resourceFiles && Object.prototype.hasOwnProperty.call(map.resourceFiles, base)) ranges = map.resourceFiles[base];
    else {
      var file = base === map.termFile ? "terminal.js" : base === map.webFile ? "webview.js" : base === map.selectFile ? "select-all.js" : "";
      if (file && line > 0) { out.mappedFile = file; out.localLine = line; out.loc = file + ":" + line + (col ? ":" + col : ""); out.attribution = "approx-fallback"; }
      return out;
    }
    // Character offsets disambiguate fragments sharing a physical line.
    if (resolveRangeList(ranges, charPos >= 0 ? 0 : line, charPos, col, out) && out.attribution !== "approx-fallback") out.attribution = exact;
    return out;
  }

  function resolveScript(sc) {
    if (typeof sc.rawCharOffset !== "number") return sc; // pre-precision relay
    var retained = sc._sourceMap && sc._sourceMap.deref();
    var map = retained || getSourceMap();
    var loc = mapLocation({ url: sc.sourceURL, charPos: sc.rawCharOffset, line: sc.rawLine,
      col: sc.col, sameWindow: sc.sameWindow, windowRole: sc.windowRole,
      mapVerified: sc._sourceMap && !retained ? false : sc.mapVerified, bundleHash: sc.bundleHash }, map);
    if (sc._sourceMap && !retained) { loc.attribution = "unmapped-descendant"; loc.unmappedReason = "map-collected"; }
    Object.keys(loc).forEach(function (key) { sc[key] = loc[key]; });
    return sc;
  }

  function pushCrumb(rec) {
    crumbRing[crumbHead] = rec;
    crumbHead = (crumbHead + 1) % CRUMB_CAP;
    if (crumbCount < CRUMB_CAP) crumbCount++;
  }

  // Structural element identity only. Never inspect content or geometry.
  function sanitizeTarget(raw) {
    if (!raw || typeof raw !== "object") return null;
    var tag = typeof raw.tagName === "string" ? raw.tagName : raw.tag;
    if (typeof tag !== "string" || !/^[a-z][a-z0-9-]{0,31}$/i.test(tag)) return null;
    var out = { tag: tag.toUpperCase() };
    var id = raw.id, cls = typeof raw.className === "string" ? raw.className : raw["class"];
    if (typeof id === "string" && id) out.id = clampStr(scrubString(id), 64);
    if (typeof cls === "string" && cls) out["class"] = clampStr(scrubString(cls), 96);
    return out;
  }
  function invokerTarget(invoker) {
    if (typeof invoker !== "string") return null;
    // Chrome element event invokers: DIV#ctext.oninput / DIV.wsc-editor.oninput.
    var m = /^([A-Z][A-Z0-9-]{0,31})(?:#([a-zA-Z_][a-zA-Z0-9_:-]{0,63}))?((?:\.[a-zA-Z_][a-zA-Z0-9_-]{0,63})*)\.on[a-z]+$/.exec(invoker);
    if (!m) return null;
    return sanitizeTarget({ tag: m[1], id: m[2], "class": m[3].slice(1).replace(/\./g, " ") });
  }

  // Whitelist-only structural crumb sanitization. Drops any non-whitelisted properties.
  function sanitizeCrumb(kind, meta, startPerf, endPerf, startWall) {
    var rec = {
      ts: round1(startPerf),
      endTs: round1(endPerf),
      wallTs: typeof startWall === "number" ? startWall : Date.now(),
      durMs: round1(Math.max(0, endPerf - startPerf)),
      frameKind: capturedFrameKind,
      kind: scrubString(String(kind || "span")),
      op: ""
    };
    if (typeof meta === "string") {
      rec.op = scrubString(meta);
    } else if (meta && typeof meta === "object") {
      if (typeof meta.op === "string") rec.op = scrubString(meta.op);
      else if (typeof meta.phase === "string") rec.op = scrubString(meta.phase);
      if (typeof meta.phase === "string") rec.phase = scrubString(meta.phase);
      if (typeof meta.event === "string") rec.event = scrubString(meta.event);
      if (typeof meta.region === "string") rec.region = scrubString(meta.region);
      if (typeof meta.bytes === "number" && isFinite(meta.bytes)) rec.bytes = Math.max(0, Math.floor(meta.bytes));
      if (typeof meta.count === "number" && isFinite(meta.count)) rec.count = Math.max(0, Math.floor(meta.count));
      var target = sanitizeTarget(meta.target);
      if (target) rec.target = target;
      copyStageMeta(meta, rec);
    }
    if (!rec.op) rec.op = rec.kind;
    return rec;
  }

  // Structural attribution only; callers supply static reasons and numeric counters.
  function copyStageMeta(meta, rec) {
    ["reason", "site"].forEach(function (key) { if (typeof meta[key] === "string") rec[key] = scrubString(meta[key]); });
    ["slice", "remaining", "generation", "contextCount"].forEach(function (key) {
      if (typeof meta[key] === "number" && isFinite(meta[key])) rec[key] = Math.max(0, Math.floor(meta[key]));
    });
    ["cancelled", "deferred"].forEach(function (key) { if (typeof meta[key] === "boolean") rec[key] = meta[key]; });
  }

  function crumb(kind, meta) {
    if (!started) return;
    var t0 = nowPerf();
    pushCrumb(sanitizeCrumb(kind, meta, t0, t0, Date.now()));
  }

  // One accumulated stage breadcrumb; the enclosing swap owns span stalls.
  // startPerf is the first sample; durMs sums only this stage's active work.
  function stage(kind, meta, startPerf, durMs) {
    if (!started) return;
    pushCrumb(sanitizeCrumb(kind, meta, startPerf, startPerf + durMs));
  }

  function mergeMeta(base, extra) {
    if (!extra || typeof extra !== "object") return base;
    if (typeof base === "string") base = { op: base };
    var out = {};
    var k;
    if (base && typeof base === "object") {
      for (k in base) if (Object.prototype.hasOwnProperty.call(base, k)) out[k] = base[k];
    }
    for (k in extra) if (Object.prototype.hasOwnProperty.call(extra, k)) out[k] = extra[k];
    return out;
  }

  function begin(kind, meta, breadcrumbOnly) {
    if (!started) return null;
    return {
      kind: kind || "span",
      breadcrumbOnly: breadcrumbOnly === true,
      meta: meta || null,
      startPerf: nowPerf(),
      startWall: Date.now()
    };
  }

  function end(tok, extra) {
    if (!tok) return;
    var endPerf = nowPerf();
    var merged = extra ? mergeMeta(tok.meta, extra) : tok.meta;
    var rec = sanitizeCrumb(tok.kind, merged, tok.startPerf, endPerf, tok.startWall);
    pushCrumb(rec);
    if (!tok.breadcrumbOnly && rec.durMs >= STALL_THRESHOLD_MS) {
      recordSpanStall(rec, tok.startPerf, endPerf);
    }
  }

  var noopSpan = Object.freeze({ end: function () {} });
  function span(kind, meta) {
    if (!started) return noopSpan;
    var tok = begin(kind, meta);
    return {
      end: function (extra) {
        end(tok, extra);
      }
    };
  }

  function collectTailCrumbs(startPerf, endPerf) {
    if (crumbCount === 0) return [];
    var all = [];
    var idx = crumbCount < CRUMB_CAP ? 0 : crumbHead;
    for (var i = 0; i < crumbCount; i++) {
      var item = crumbRing[(idx + i) % CRUMB_CAP];
      if (!item) continue;
      // Include crumbs up through the end of the stall (with 2ms tolerance for nested end ordering).
      if (typeof endPerf !== "number" || item.ts <= endPerf + 2) {
        all.push(copyWhitelistedCrumb(item));
      }
    }
    if (all.length > STALL_CRUMB_TAIL) {
      all = all.slice(all.length - STALL_CRUMB_TAIL);
    }
    // Keep any matching inner start/end ordered by ts.
    all.sort(function (a, b) { return a.ts - b.ts; });
    return all;
  }

  function copyWhitelistedCrumb(c) {
    var out = {
      ts: round1(c.ts),
      wallTs: roundMs(c.wallTs),
      durMs: round1(c.durMs),
      frameKind: typeof c.frameKind === "string" ? clampStr(c.frameKind, 24) : "unknown",
      kind: scrubString(c.kind),
      op: scrubString(c.op)
    };
    if (c.phase) out.phase = scrubString(c.phase);
    if (c.event) out.event = scrubString(c.event);
    if (c.region) out.region = scrubString(c.region);
    if (typeof c.bytes === "number" && isFinite(c.bytes)) out.bytes = Math.max(0, Math.floor(c.bytes));
    if (typeof c.count === "number" && isFinite(c.count)) out.count = Math.max(0, Math.floor(c.count));
    var target = sanitizeTarget(c.target);
    if (target) out.target = target;
    copyStageMeta(c, out);
    return out;
  }

  function findOverlappingLocalStallIndex(startPerf, endPerf) {
    // Match against local windows in [oldest..newest] from newest backwards.
    for (var i = localWindowRefs.length - 1; i >= 0; i--) {
      var w = localWindowRefs[i];
      if (Math.min(endPerf, w.endPerf) > Math.max(startPerf, w.startPerf)) {
        for (var j = stalls.length - 1; j >= 0; j--) {
          if (stalls[j].id === w.id) return { stallIdx: j, winIdx: i };
        }
      }
    }
    return null;
  }

  function notify(stall) {
    for (var i = 0; i < listeners.length; i++) {
      try { listeners[i](stalls.length, stall); } catch (x) {}
    }
    if (modalOpen) renderModal();
  }

  function emitRelay(stall) {
    if (typeof relayFn === "function") {
      try { relayFn(cloneStall(stall)); } catch (x) {}
    }
  }

  function pushOrUpsertLocal(stall, startPerf, endPerf) {
    var match = findOverlappingLocalStallIndex(startPerf, endPerf);
    if (match) {
      var existing = stalls[match.stallIdx];
      var merged = mergeStalls(existing, stall);
      stalls[match.stallIdx] = merged;
      var w = localWindowRefs[match.winIdx];
      w.startPerf = Math.min(w.startPerf, startPerf);
      w.endPerf = Math.max(w.endPerf, endPerf);
      notify(merged);
      emitRelay(merged);
      return merged;
    }

    stall.id = frameInstanceId + "-" + (++stallSeq);
    stalls.push(stall);
    localWindowRefs.push({ id: stall.id, startPerf: startPerf, endPerf: endPerf });
    while (stalls.length > STALL_CAP) {
      var dropped = stalls.shift();
      for (var i = localWindowRefs.length - 1; i >= 0; i--) {
        if (localWindowRefs[i].id === dropped.id) {
          localWindowRefs.splice(i, 1);
        }
      }
    }
    notify(stall);
    emitRelay(stall);
    return stall;
  }

  function ingest(rawStall) {
    var clean = sanitizeStall(rawStall);
    if (!clean || clean.durMs < STALL_THRESHOLD_MS) return null;
    if (!clean.id) clean.id = "ext-" + (++stallSeq);

    for (var i = stalls.length - 1; i >= 0; i--) {
      if (stalls[i].id === clean.id) {
        stalls[i] = mergeStalls(stalls[i], clean, true);
        notify(stalls[i]);
        return stalls[i];
      }
    }
    stalls.push(clean);
    while (stalls.length > STALL_CAP) {
      stalls.shift();
    }
    notify(clean);
    return clean;
  }

  function mergeStalls(prev, next, sameIdUpdate) {
    var out = cloneStall(prev);
    var replaceLoaf = next.source === "loaf" && (out.source !== "loaf" || sameIdUpdate || (next.loafDurationMs || next.durMs) >= (out.loafDurationMs || prev.durMs));
    if (next.durMs > out.durMs) out.durMs = next.durMs;
    if (next.wallTs && (!out.wallTs || next.wallTs < out.wallTs)) out.wallTs = next.wallTs;
    if (next.source !== "loaf" && typeof next.blockingMs === "number" && (out.blockingMs === null || next.blockingMs > out.blockingMs)) {
      out.blockingMs = next.blockingMs;
    }
    if (next.source !== "loaf" && typeof next.renderMs === "number" && (out.renderMs === null || next.renderMs > out.renderMs)) {
      out.renderMs = next.renderMs;
    }
    if (replaceLoaf) {
      out.loafDurationMs = next.loafDurationMs || next.durMs;
      out.renderMs = next.renderMs;
      out.blockingMs = next.blockingMs;
      out.renderTailMs = next.renderTailMs;
      out.scriptForcedStyleSumMs = next.scriptForcedStyleSumMs;
      out.allScriptForcedStyleSumMs = next.allScriptForcedStyleSumMs;
      out.capturedScriptCount = next.capturedScriptCount;
      out.totalScriptCount = next.totalScriptCount;
      out.forcedStyleMs = next.forcedStyleMs;
      out.scripts = (next.scripts || []).slice(0, TOP_SCRIPTS_CAP);
    }
    if (typeof next.firstUIEventDeltaMs === "number" && out.firstUIEventDeltaMs === null) {
      out.firstUIEventDeltaMs = next.firstUIEventDeltaMs;
    }
    if (next.source === "loaf" || (out.source === "span" && next.source === "longtask")) {
      out.source = next.source;
    }
    var srcList = Array.isArray(out.sources) ? out.sources.slice() : [out.source];
    var addSrc = Array.isArray(next.sources) ? next.sources : [next.source];
    for (var i = 0; i < addSrc.length; i++) {
      if (addSrc[i] && srcList.indexOf(addSrc[i]) === -1) srcList.push(addSrc[i]);
    }
    out.sources = srcList;
    if (next.trigger && (!out.trigger || next.trigger.durMs >= out.trigger.durMs)) {
      out.trigger = next.trigger;
    }
    if (next.source !== "loaf" && Array.isArray(next.scripts) && next.scripts.length > 0 && (!Array.isArray(out.scripts) || out.scripts.length === 0)) {
      out.scripts = next.scripts.slice(0, TOP_SCRIPTS_CAP);
    }
    if (Array.isArray(next.crumbs) && next.crumbs.length >= (out.crumbs ? out.crumbs.length : 0)) {
      out.crumbs = next.crumbs.slice(0, STALL_CRUMB_TAIL);
    }
    return out;
  }

  function extractScripts(entry) {
    if (!entry || !Array.isArray(entry.scripts) || entry.scripts.length === 0) return [];
    var sorted = entry.scripts.slice().sort(function (a, b) {
      return (b.duration || 0) - (a.duration || 0);
    });
    var list = [];
    for (var i = 0; i < sorted.length && list.length < TOP_SCRIPTS_CAP; i++) {
      var s = sorted[i];
      if (!s) continue;
      var context = scriptContext(s);
      var item = {
        invoker: scrubString(typeof s.invoker === "string" ? s.invoker : ""),
        invokerType: scrubString(typeof s.invokerType === "string" ? s.invokerType : ""),
        sourceURL: scrubUrlPath(typeof s.sourceURL === "string" ? s.sourceURL : ""),
        rawCharOffset: typeof s.sourceCharPosition === "number" ? s.sourceCharPosition : -1,
        rawLine: typeof s.sourceLine === "number" ? s.sourceLine : 0,
        mappedFile: "", charOffset: null, approxLine: null, localLine: null,
        col: typeof s.sourceColumn === "number" ? s.sourceColumn : null, loc: "",
        sameWindow: context.sameWindow, windowRole: context.windowRole,
        mapVerified: !!context.map && localResource(s.sourceURL), bundleHash: context.bundleHash,
        attribution: context.sameWindow ? "unmapped-inline" : "unmapped-descendant",
        fn: scrubString(typeof s.sourceFunctionName === "string" ? s.sourceFunctionName : ""),
        durMs: round1(typeof s.duration === "number" ? s.duration : 0),
        forcedStyleMs: round1(typeof s.forcedStyleAndLayoutDuration === "number" ? s.forcedStyleAndLayoutDuration : 0),
        pauseMs: round1(typeof s.pauseDuration === "number" ? s.pauseDuration : 0),
        windowAttribution: scrubString(typeof s.windowAttribution === "string" ? s.windowAttribution : "")
      };
      list.push(retainMap(item, context.map));
    }
    return list;
  }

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

  function bundleIdentity() {
    var map = getSourceMap();
    return map ? { id: identityHash(map.bundleHash).slice(0,24), inlineId: identityHash(map.inlineHash).slice(0,24), mapId: scrubString(map.mapId || ""),
      hash: identityHash(map.bundleHash), inlineHash: identityHash(map.inlineHash),
      scriptFile: scrubString(map.scriptFile || ""), frameScriptFile: scrubString(map.frameScriptFile || "") } : null;
  }

  function formatJSON() {
    return JSON.stringify({
      schema: "wsdashboard.jank.v1",
      bundle: bundleIdentity(),
      metrics: { forcedStyleMs: "deprecated v1 frame style/layout metric; render tail when styleAndLayoutStart exists", scriptForcedStyleSumMs: "real forced layout across captured top-5 scripts", allScriptForcedStyleSumMs: "real forced layout across all frame scripts" },
      thresholdMs: STALL_THRESHOLD_MS,
      mode: observerMode,
      minorLoaf: getMinorStats(),
      stalls: getStalls().reverse()
    }, null, 2);
  }

  function formatMarkdown() {
    var rev = getStalls().reverse();
    var minor = getMinorStats();
    var minorLine = minor.count100to399 > 0
      ? (minor.count100to399 + " (max " + minor.maxMs100to399 + "ms" + (minor.topInvoker ? (", max invoker: `" + minor.topInvoker + "`") : "") + ")")
      : "0";
    var lines = [
      "## Dashboard UI Stall Report",
      "",
      "- **Captured**: " + rev.length + " (last " + STALL_CAP + ")",
      "- **Threshold**: >=" + STALL_THRESHOLD_MS + "ms",
      "- **100-399ms LoAFs**: " + minorLine,
      "- **Observer mode**: `" + observerMode + "`",
      "- **Bundle / inline / map IDs**: `" + ((bundleIdentity() || {}).id || "unknown") + "` / `" + ((bundleIdentity() || {}).inlineId || "unknown") + "` / `" + ((bundleIdentity() || {}).mapId || "unknown") + "`",
      ""
    ];
    minor.recent.forEach(function (rec) {
      lines.push("### Minor LoAF · " + rec.durMs + "ms");
      rec.crumbs.forEach(function (c) { lines.push("- " + formatCrumbSummary(c)); });
      lines.push("");
    });
    if (rev.length === 0) {
      lines.push("_No UI stalls recorded._");
      return lines.join("\n");
    }
    for (var i = 0; i < rev.length; i++) {
      var s = rev[i];
      var srcLabel = Array.isArray(s.sources) ? s.sources.join("+") : s.source;
      lines.push("### #" + (i + 1) + " · " + s.durMs + "ms (`" + srcLabel + "`, `" + s.frameKind + "` @ " + formatWallTime(s.wallTs) + ")");
      var metrics = [];
      if (s.blockingMs !== null) metrics.push("blocking=" + s.blockingMs + "ms");
      if (s.renderMs !== null) metrics.push("render=" + s.renderMs + "ms");
      if (s.renderTailMs !== null) metrics.push("renderTail=" + s.renderTailMs + "ms");
      if (s.scriptForcedStyleSumMs !== null) metrics.push("capturedTop5ForcedStyleSum=" + s.scriptForcedStyleSumMs + "ms");
      if (s.allScriptForcedStyleSumMs !== null) metrics.push("allScriptsForcedStyleSum=" + s.allScriptForcedStyleSumMs + "ms");
      if (s.renderTailMs === null && s.forcedStyleMs !== null) metrics.push("legacyV1StyleLayout=" + s.forcedStyleMs + "ms");
      if (s.trigger && s.trigger.op) metrics.push("span=`" + s.trigger.op + "` (" + s.trigger.durMs + "ms)");
      if (metrics.length) lines.push("- **Metrics**: " + metrics.join(" · "));
      if (s.scripts && s.scripts.length) {
        lines.push("- **Top scripts**:");
        for (var j = 0; j < s.scripts.length; j++) {
          var sc = s.scripts[j];
          var where = sc.loc || sc.mappedFile || sc.sourceURL || "<unknown>";
          var identity = " [" + (sc.attribution || "legacy-premapped") + ", raw@" + (typeof sc.rawCharOffset === "number" ? sc.rawCharOffset : "?") + ", window=" + sc.windowRole + "]";
          var fn = sc.fn ? (" `" + sc.fn + "`") : "";
          var inv = sc.invoker ? (" [" + sc.invoker + "]") : "";
          lines.push("  - `" + where + "`" + fn + inv + identity + " — **" + sc.durMs + "ms**" +
            (sc.forcedStyleMs > 0 ? (" (style " + sc.forcedStyleMs + "ms)") : "") +
            (sc.pauseMs > 0 ? (" (pause " + sc.pauseMs + "ms)") : ""));
        }
      }
      if (s.crumbs && s.crumbs.length) {
        lines.push("- **Leading breadcrumbs (" + s.crumbs.length + ")**:");
        for (var k = 0; k < s.crumbs.length; k++) {
          lines.push("  - `" + formatWallTime(s.crumbs[k].wallTs) + "` " + formatCrumbSummary(s.crumbs[k]));
        }
      }
      lines.push("");
    }
    return lines.join("\n");
  }

  function el(doc, tag, cls, text) {
    var n = doc.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined && text !== null) n.textContent = text;
    return n;
  }

  function ensureModal() {
    if (modalEls) return modalEls;
    var doc = typeof document !== "undefined" ? document : null;
    if (!doc || !doc.body) return null;

    var scrim = el(doc, "div", "d-jank-scrim");
    scrim.hidden = true;

    var dialog = el(doc, "div", "d-jank-modal");
    dialog.hidden = true;
    dialog.setAttribute("role", "dialog");
    dialog.setAttribute("aria-modal", "true");
    dialog.setAttribute("aria-labelledby", "d-jank-title");
    dialog.tabIndex = -1;

    var head = el(doc, "div", "d-jank-head");
    var headInfo = el(doc, "div", "d-jank-head-info");
    var title = el(doc, "h2", "d-jank-title", t("js.jank.title", "UI stall recorder"));
    title.id = "d-jank-title";
    var sub = el(doc, "p", "d-jank-sub");
    headInfo.appendChild(title);
    headInfo.appendChild(sub);

    var acts = el(doc, "div", "d-jank-acts");
    var copyMdBtn = el(doc, "button", "d-jank-btn", t("js.jank.copy.md", "Copy Markdown"));
    copyMdBtn.type = "button";
    var copyJsonBtn = el(doc, "button", "d-jank-btn d-jank-btn-muted", t("js.jank.copy.json", "Copy JSON"));
    copyJsonBtn.type = "button";
    var clearBtn = el(doc, "button", "d-jank-btn d-jank-btn-danger", t("js.jank.clear", "Clear"));
    clearBtn.type = "button";
    var closeBtn = el(doc, "button", "d-jank-btn d-jank-btn-muted", t("js.jank.close", "Close"));
    closeBtn.type = "button";
    acts.appendChild(copyMdBtn);
    acts.appendChild(copyJsonBtn);
    acts.appendChild(clearBtn);
    acts.appendChild(closeBtn);
    head.appendChild(headInfo);
    head.appendChild(acts);

    var empty = el(doc, "div", "d-jank-empty");
    empty.appendChild(el(doc, "p", "d-jank-empty-title", t("js.jank.empty.title", "No UI stalls >= {0}ms recorded yet", STALL_THRESHOLD_MS)));
    empty.appendChild(el(doc, "p", "d-jank-empty-sub", t("js.jank.empty.body", "Monitoring Long Animation Frames and UI spans passively in memory. Slow interactions will appear here automatically.")));

    var body = el(doc, "div", "d-jank-body");
    var list = el(doc, "div", "d-jank-list");
    list.setAttribute("role", "listbox");
    list.setAttribute("aria-label", t("js.jank.title", "UI stall recorder"));
    var detail = el(doc, "div", "d-jank-detail");
    body.appendChild(list);
    body.appendChild(detail);

    var foot = el(doc, "div", "d-jank-foot");
    var footNote = el(doc, "p", "d-jank-note");
    foot.appendChild(footNote);

    dialog.appendChild(head);
    dialog.appendChild(empty);
    dialog.appendChild(body);
    dialog.appendChild(foot);
    scrim.appendChild(dialog);
    doc.body.appendChild(scrim);

    scrim.addEventListener("click", function (ev) {
      if (ev.target === scrim) closeModal();
    });
    closeBtn.addEventListener("click", closeModal);
    clearBtn.addEventListener("click", function () { clear(); });
    copyMdBtn.addEventListener("click", function () {
      performCopy(formatMarkdown(), t("js.jank.copied.md", "Copied stall report (Markdown)"));
    });
    copyJsonBtn.addEventListener("click", function () {
      performCopy(formatJSON(), t("js.jank.copied.json", "Copied stall log (JSON)"));
    });
    dialog.addEventListener("keydown", function (ev) {
      if (ev.key === "Escape") {
        ev.preventDefault();
        closeModal();
        return;
      }
      if ((ev.key === "ArrowDown" || ev.key === "ArrowUp") && stalls.length > 0) {
        ev.preventDefault();
        var rev = getStalls().reverse();
        var cur = 0;
        for (var i = 0; i < rev.length; i++) {
          if (rev[i].id === selectedId) { cur = i; break; }
        }
        var next = ev.key === "ArrowDown" ? Math.min(rev.length - 1, cur + 1) : Math.max(0, cur - 1);
        selectedId = rev[next].id;
        renderModal();
        var btns = list.querySelectorAll(".d-jank-item");
        if (btns[next] && typeof btns[next].focus === "function") btns[next].focus();
      }
    });

    modalEls = {
      scrim: scrim, dialog: dialog, sub: sub,
      copyMdBtn: copyMdBtn, copyJsonBtn: copyJsonBtn, clearBtn: clearBtn, closeBtn: closeBtn,
      empty: empty, body: body, list: list, detail: detail, footNote: footNote
    };
    return modalEls;
  }

  function performCopy(text, toastMsg) {
    if (activeOpts && typeof activeOpts.copyText === "function") {
      try { activeOpts.copyText(text, true); } catch (x) {}
    } else if (typeof navigator !== "undefined" && navigator.clipboard && typeof navigator.clipboard.writeText === "function") {
      try { navigator.clipboard.writeText(text); } catch (y) {}
    }
    if (typeof window !== "undefined" && window.WsToast && typeof window.WsToast.show === "function") {
      try { window.WsToast.show(toastMsg); } catch (z) {}
    }
  }

  function renderKV(doc, wrap, label, val) {
    var kv = el(doc, "div", "d-jank-kv");
    kv.appendChild(el(doc, "span", "d-jank-k", label));
    kv.appendChild(el(doc, "span", "d-jank-v", val));
    wrap.appendChild(kv);
  }

  function formatMinorSummaryText() {
    if (minorCount <= 0) {
      return t("js.jank.minor.zero", "100–399ms LoAFs: 0");
    }
    var topPart = minorTopInvoker ? (" · " + "max invoker: " + minorTopInvoker) : "";
    return t("js.jank.minor.summary", "100–399ms LoAFs: {0} (max {1}ms{2})", minorCount, minorMaxMs, topPart);
  }

  function syncModalSubtitle(m, stallCount) {
    if (!m || !m.sub) return;
    var base = stallCount === 0
      ? t("js.jank.subtitle.zero", "Passive monitor active · threshold {0}ms · 0 stalls recorded", STALL_THRESHOLD_MS)
      : t("js.jank.subtitle.count", "{0} stalls captured (last {1}) · threshold {2}ms", stallCount, STALL_CAP, STALL_THRESHOLD_MS);
    m.sub.textContent = base + " · " + formatMinorSummaryText();
    var hasAnyExport = stallCount > 0 || minorCount > 0;
    m.copyMdBtn.disabled = !hasAnyExport;
    m.copyJsonBtn.disabled = !hasAnyExport;
    m.clearBtn.disabled = !hasAnyExport;
  }

  function renderModal() {
    var m = modalEls;
    var doc = typeof document !== "undefined" ? document : null;
    if (!m || !doc) return;

    var modeLabel = observerMode === "loaf"
      ? t("js.jank.mode.loaf", "LoAF + spans")
      : t("js.jank.mode.fallback", "Longtask + spans");
    m.footNote.textContent = t("js.jank.note", "In-memory only · metadata scrubbed · {0}", modeLabel);

    var rev = getStalls().reverse();
    syncModalSubtitle(m, rev.length);

    var hasData = rev.length > 0;
    m.empty.hidden = hasData;
    m.body.hidden = !hasData;

    if (!hasData) {
      m.list.textContent = "";
      m.detail.textContent = "";
      return;
    }

    var selected = null;
    for (var i = 0; i < rev.length; i++) {
      if (rev[i].id === selectedId) { selected = rev[i]; break; }
    }
    if (!selected) {
      selected = rev[0];
      selectedId = selected.id;
    }

    m.list.textContent = "";
    for (var idx = 0; idx < rev.length; idx++) {
      (function (st) {
        var btn = el(doc, "button", "d-jank-item");
        btn.type = "button";
        btn.setAttribute("role", "option");
        btn.setAttribute("aria-selected", st.id === selected.id ? "true" : "false");

        var top = el(doc, "div", "d-jank-item-top");
        var durCls = "d-jank-dur " + (st.durMs >= 1000 ? "d-jank-sev-crit" : "d-jank-sev-warn");
        top.appendChild(el(doc, "span", durCls, st.durMs + "ms"));
        top.appendChild(el(doc, "span", "d-jank-time", formatWallTime(st.wallTs)));

        var meta = el(doc, "div", "d-jank-item-meta");
        meta.appendChild(el(doc, "span", "d-jank-tag", st.frameKind));
        var primarySrc = (st.scripts && st.scripts[0] && (st.scripts[0].loc || st.scripts[0].mappedFile || st.scripts[0].fn || st.scripts[0].invoker)) ||
          (st.trigger && st.trigger.op) ||
          (Array.isArray(st.sources) ? st.sources.join("+") : st.source);
        meta.appendChild(el(doc, "span", "d-jank-item-src", primarySrc));

        btn.appendChild(top);
        btn.appendChild(meta);
        var age = el(doc, "time", "d-jank-relative", t("js.relago.now", "just now"));
        age.setAttribute("data-ms", String(st.wallTs));
        age.setAttribute("data-f", "relago");
        age.title = formatWallTime(st.wallTs);
        btn.appendChild(age);
        if (typeof window !== "undefined" && typeof window.wsFmtTimes === "function") {
          window.wsFmtTimes(btn);
        }
        btn.addEventListener("click", function () {
          selectedId = st.id;
          renderModal();
        });
        m.list.appendChild(btn);
      })(rev[idx]);
    }

    m.detail.textContent = "";
    var summary = el(doc, "div", "d-jank-summary");
    renderKV(doc, summary, t("js.jank.col.duration", "Duration"), selected.durMs + "ms");
    renderKV(doc, summary, t("js.jank.col.blocking", "Blocking"), selected.blockingMs !== null ? (selected.blockingMs + "ms") : "—");
    var rsText = (selected.renderMs !== null ? (selected.renderMs + "ms") : "—") + " / " +
      (selected.renderTailMs !== null ? (selected.renderTailMs + "ms") : "—");
    renderKV(doc, summary, t("js.jank.col.render", "Render / Style"), rsText);
    var srcListText = (Array.isArray(selected.sources) ? selected.sources.join("+") : selected.source) + " · " + selected.frameKind;
    renderKV(doc, summary, t("js.jank.col.source", "Capture / Frame"), srcListText);
    m.detail.appendChild(summary);

    var scSec = el(doc, "div", "d-jank-sec");
    scSec.appendChild(el(doc, "h3", "d-jank-sec-h", t("js.jank.sec.scripts", "Top culprit scripts")));
    if (!selected.scripts || selected.scripts.length === 0) {
      scSec.appendChild(el(doc, "p", "d-jank-note", t("js.jank.sec.scripts.empty", "No script timings captured for this stall.")));
    } else {
      var scWrap = el(doc, "div", "d-jank-scripts");
      for (var j = 0; j < selected.scripts.length; j++) {
        var sc = selected.scripts[j];
        var card = el(doc, "div", "d-jank-script");
        var scTop = el(doc, "div", "d-jank-script-top");
        var label = (sc.fn ? (sc.fn + " · ") : "") + (sc.invoker || sc.invokerType || "script");
        scTop.appendChild(el(doc, "span", "d-jank-script-inv", label));
        scTop.appendChild(el(doc, "span", "d-jank-time", sc.durMs + "ms"));
        card.appendChild(scTop);
        if (sc.loc || sc.sourceURL) {
          card.appendChild(el(doc, "div", "d-jank-script-loc", sc.loc || sc.sourceURL));
        }
        var extra = [];
        if (sc.invokerType) extra.push(sc.invokerType);
        if (sc.forcedStyleMs > 0) extra.push("style " + sc.forcedStyleMs + "ms");
        if (sc.pauseMs > 0) extra.push("pause " + sc.pauseMs + "ms");
        if (sc.windowAttribution) extra.push(sc.windowAttribution);
        if (extra.length) card.appendChild(el(doc, "div", "d-jank-script-meta", extra.join(" · ")));
        scWrap.appendChild(card);
      }
      scSec.appendChild(scWrap);
    }
    m.detail.appendChild(scSec);

    var crSec = el(doc, "div", "d-jank-sec");
    var crumbs = selected.crumbs || [];
    crSec.appendChild(el(doc, "h3", "d-jank-sec-h", t("js.jank.sec.crumbs", "Leading breadcrumbs ({0})", crumbs.length)));
    if (crumbs.length === 0) {
      crSec.appendChild(el(doc, "p", "d-jank-note", t("js.jank.sec.crumbs.empty", "No instrumented breadcrumbs recorded right before this stall.")));
    } else {
      var crWrap = el(doc, "div", "d-jank-crumbs");
      for (var k = 0; k < crumbs.length; k++) {
        var row = el(doc, "div", "d-jank-crumb");
        row.appendChild(el(doc, "span", "d-jank-crumb-main", formatCrumbSummary(crumbs[k])));
        row.appendChild(el(doc, "span", "d-jank-crumb-ts", formatWallTime(crumbs[k].wallTs)));
        crWrap.appendChild(row);
      }
      crSec.appendChild(crWrap);
    }
    m.detail.appendChild(crSec);

    var rawDet = el(doc, "details", "d-jank-raw-wrap");
    rawDet.appendChild(el(doc, "summary", "", t("js.jank.sec.raw", "Raw scrubbed JSON")));
    rawDet.appendChild(el(doc, "pre", "d-jank-raw", JSON.stringify(selected, null, 2)));
    m.detail.appendChild(rawDet);
  }

  function openModal(opts) {
    activeOpts = opts || null;
    if (activeOpts && typeof activeOpts.closeMenu === "function") {
      try { activeOpts.closeMenu(); } catch (x) {}
    }
    prevFocus = (opts && opts.triggerEl) || (typeof document !== "undefined" ? document.activeElement : null);
    var m = ensureModal();
    if (!m) return;
    modalOpen = true;
    m.scrim.hidden = false;
    m.dialog.hidden = false;
    renderModal();
    if (typeof m.dialog.focus === "function") m.dialog.focus();
  }

  function closeModal() {
    modalOpen = false;
    if (modalEls) {
      modalEls.scrim.hidden = true;
      modalEls.dialog.hidden = true;
    }
    if (prevFocus && prevFocus.isConnected !== false && typeof prevFocus.focus === "function") {
      try { prevFocus.focus(); } catch (x) {}
    }
    prevFocus = null;
  }

  return {
    THRESHOLD_MS: STALL_THRESHOLD_MS,
    start: start,
    stop: stop,
    crumb: crumb,
    stage: stage,
    now: nowPerf,
    begin: begin,
    end: end,
    span: span,
    ingest: ingest,
    ingestMinor: ingestMinor,
    ingestEntries: ingestEntries,
    setRelay: setRelay,
    setMinorRelay: setMinorRelay,
    onChange: onChange,
    getStalls: getStalls,
    getMinorStats: getMinorStats,
    getCrumbs: getCrumbs,
    clear: clear,
    mapLocation: mapLocation,
    scrubString: scrubString,
    scrubUrlPath: scrubUrlPath,
    formatJSON: formatJSON,
    formatMarkdown: formatMarkdown,
    openModal: openModal,
    closeModal: closeModal,
    mode: function () { return observerMode; },
    count: function () { return stalls.length; }
  };
})();
if (typeof window !== "undefined") window.WsJank = WsJank;
if (typeof globalThis !== "undefined") globalThis.WsJank = WsJank;
if (typeof window !== "undefined" && typeof PerformanceObserver === "function") WsJank.start();
