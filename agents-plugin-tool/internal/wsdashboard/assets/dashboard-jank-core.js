/* Latency Log: passive >=400ms UI LoAF/longtask & Layer C span ring buffer, plus an
   on-demand snapshot of the daemon's >=400ms short dashboard HTTP ring (Server tab). */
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
  var activeTab = "ui"; // "ui" | "server"

  // Daemon-global server latency snapshot. Requested only on modal open and on
  // explicit Refresh/Clear in the Server tab; zero polling, timers or SSE while
  // closed. serverSeq invalidates stale responses (newer request or close).
  var LATENCY_LOG_PATH = "/api/self/latency-log";
  var SERVER_THRESHOLD_MS = 400;
  var SERVER_CAP = 10;
  var serverState = notFetchedServerState();
  var serverLoading = false;
  var serverSeq = 0;
  var serverAbort = null;
  var serverFetchedMs = 0;
  var serverDirty = true;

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
    if (typeof entry.lineCodes !== "string") return null;
    // Each line-start delta is [0-9a-z]*[A-Z]: base-36 quotient, base-26 final digit.
    var index = [0], pos = 0, q = 0, hasDigits = false, codes = entry.lineCodes;
    for (var i = 0; i < codes.length; i++) {
      var c = codes.charCodeAt(i);
      if (c >= 65 && c <= 90) { pos += q * 26 + (c - 65); index.push(pos); q = 0; hasDigits = false; }
      else if (c >= 48 && c <= 57) { q = q * 36 + (c - 48); hasDigits = true; }
      else if (c >= 97 && c <= 122) { q = q * 36 + (c - 87); hasDigits = true; }
      else return null; // malformed: degrade to approx-fallback
    }
    if (hasDigits) return null; // unterminated delta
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

