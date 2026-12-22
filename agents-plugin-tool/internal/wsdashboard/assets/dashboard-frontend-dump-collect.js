/* Frontend dump collector: reads the shell document and every cached session iframe into plain JSON
   sections plus scrubbed DOM text. Every section is isolated by guard() so one failing probe (a
   cross-origin iframe, a throwing getter) records its error and never aborts the dump. Reads only;
   nothing here mutates the page. Redaction is applied to every emitted string (toJson / scrubHtml). */
var WsDumpCollect = (function () {
  "use strict";
  // Query/fragment/text parameter names: substring families first, then exact short names (a bare
  // "state" or "otp" substring would also hit "estate" or "footprint").
  var NAMEPART = "[^=&#\\s\"'<>]*(?:token|secret|passw|auth|cookie|bearer|credential|signature|ticket|session[-_.]?key|(?:api|access)[-_]?key|code_challenge|(?:user|device)_?code|verifier)[^=&#\\s\"'<>]*";
  var QUERY = new RegExp("(^|[\\s?&;#])(" + NAMEPART + "|code|key|session|link|sig|state|otp|private)=([^&#\\s\"'<>]+)", "gi");
  var BEARER = /Bearer\s+[A-Za-z0-9._~+/=-]+/gi;
  var JWT = /\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]*/g;
  var HEX = /[0-9a-fA-F]{32,}/g;
  // `token: abc`, `password=x`, `{"api_key": "v"}`: key, separator, then a bare or quoted value.
  var KEYVAL = /(\b[\w.-]*(?:token|password|passwd|secret|authorization|session[-_]?key|api[-_]?key)[\w-]*["']?\s*[:=]\s*)("[^"]*"|'[^']*'|(?:(?:Bearer|Basic|Digest)\s+)?[^\s,;&}"')]+)/gi;
  var ATTR = /(\s[\w:-]*(?:token|secret|passw|cookie|credential|bearer|auth|api[-_]?key|session[-_]?link|signature)[\w:-]*\s*=\s*)("[^"]*"|'[^']*')/gi;
  var DATA_URI = /data:[a-z0-9.+\/-]+(?:;[a-z0-9=.+-]+)*,[^"')\s]{256,}/gi;
  var INLINE_CODE = /(<(script|style)\b(?:"[^"]*"|'[^']*'|[^>"'])*>)([\s\S]*?)(<\/\2\s*>)/gi;
  var INPUT_TAG = /<input\b(?:"[^"]*"|'[^']*'|[^>"'])*>/gi;
  var INPUT_VALUE = /\svalue\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)/gi;
  var INPUT_NAME = /\s(?:name|id)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))/gi;
  var SENS_KEY = /auth|token|secret|cookie|passw|bearer|credential|session[-_. ]?(?:link|key)|(?:api|access|private)[-_. ]?key|signature|ticket|code_challenge|(?:user|device)_?code|verifier|(?:^|[-_. ])(?:state|otp|private)(?:$|[-_. ])/i;
  var DOM_MAX = 8000000;
  var STYLE_PROPS = ["display", "position", "visibility", "opacity", "overflow", "overflowX", "overflowY", "zIndex", "transform", "width", "height", "pointerEvents", "contentVisibility", "backgroundColor", "color", "fontSize", "fontFamily", "animationPlayState", "flex", "gridTemplateColumns", "inset"];
  var KEY_SELECTORS = ["#rail", "#railbtn", "#frames", "#gear", "#gmenu", "#r-board", "#convo", "#composer", ".ws-companion", "#rail-companion-slot", "#r-head", ".wb-topic"];

  function clip(s, n) { s = String(s); return s.length > n ? s.slice(0, n) + "…(+" + (s.length - n) + ")" : s; }
  function errStr(e) { try { return clip(e && e.name ? e.name + ": " + e.message : e, 600); } catch (x) { return "error"; } }
  function rd(n) { return typeof n === "number" ? Math.round(n * 10) / 10 : n; }
  function scrub(s) {
    if (typeof s !== "string" || !s) return s;
    return s.replace(QUERY, "$1$2=[redacted]").replace(BEARER, "Bearer [redacted]").replace(KEYVAL, function (m, head, val) {
      var q = val.charAt(0);
      return head + (q === '"' || q === "'" ? q + "[redacted]" + q : "[redacted]");
    }).replace(JWT, "[jwt]").replace(HEX, "[hex]");
  }
  // stripInputValue drops the value attribute of password inputs and of inputs named like a secret.
  function stripInputValue(tag) {
    var sensitive = /\stype\s*=\s*["']?\s*password\b/i.test(tag);
    tag.replace(INPUT_NAME, function (m, a, b, c) { if (SENS_KEY.test(a || b || c || "")) sensitive = true; return m; });
    return sensitive ? tag.replace(INPUT_VALUE, "") : tag;
  }
  // scrubHtml drops inline script/style bodies (placeholder keeps the tag and its attributes), unwanted
  // bulky or secret payloads (data URIs, secret attributes, sensitive input values), caps the size,
  // then scrubs text.
  function scrubHtml(s) {
    s = String(s).replace(INLINE_CODE, function (m, open, tag, body, close) {
      return body ? open + "/* [inline " + body.length + " chars] */" + close : m;
    });
    s = s.replace(DATA_URI, function (m) { return "data:[omitted " + m.length + " chars]"; }).replace(ATTR, '$1"[redacted]"').replace(INPUT_TAG, stripInputValue);
    if (s.length > DOM_MAX) s = s.slice(0, DOM_MAX) + "\n<!-- truncated: " + (s.length - DOM_MAX) + " chars omitted -->";
    return scrub(s);
  }
  function toJson(v) { return JSON.stringify(v, function (k, x) { return typeof x === "string" ? scrub(x) : x; }, 1); }
  // redactValue masks a storage value: the whole value under a sensitive key, sensitive members of a
  // JSON value otherwise, and token-shaped substrings of plain text.
  function redactJsonTree(v, depth) {
    if (depth > 6 || v === null || typeof v !== "object") return v;
    var out = Array.isArray(v) ? [] : {};
    Object.keys(v).forEach(function (k) { out[k] = SENS_KEY.test(k) ? "[redacted]" : redactJsonTree(v[k], depth + 1); });
    return out;
  }
  function redactValue(key, val) {
    var s = String(val);
    if (SENS_KEY.test(key)) return "[redacted len=" + s.length + "]";
    var c = s.charAt(0);
    if (c === "{" || c === "[") { try { s = JSON.stringify(redactJsonTree(JSON.parse(s), 0)); } catch (e) { /* plain text */ } }
    return clip(scrub(s), 2000);
  }
  function guard(ctx, name, fn) {
    try { return fn(); } catch (e) { var m = errStr(e); ctx.errors.push({ section: name, error: m }); return { error: m }; }
  }
  function attempt(fn, fallback) { try { return fn(); } catch (e) { return fallback; } }
  function tick() { return new Promise(function (r) { setTimeout(r, 0); }); }

  function rect(el) {
    if (!el || typeof el.getBoundingClientRect !== "function") return null;
    var r = el.getBoundingClientRect();
    return { x: rd(r.x), y: rd(r.y), w: rd(r.width), h: rd(r.height) };
  }
  function attrs(el) {
    var out = {}, a = el && el.attributes;
    if (!a) return out;
    for (var i = 0; i < a.length && i < 60; i++) out[a[i].name] = SENS_KEY.test(a[i].name) ? "[redacted]" : clip(scrub(a[i].value), 300);
    return out;
  }
  function styleOf(win, el) {
    var cs = win.getComputedStyle(el), out = {};
    STYLE_PROPS.forEach(function (p) { out[p] = cs[p]; });
    return out;
  }
  function describe(win, el) {
    if (!el) return { found: false };
    var o = { found: true, tag: el.tagName ? el.tagName.toLowerCase() : "", attrs: attrs(el), rect: rect(el), childCount: el.childElementCount };
    try { o.style = styleOf(win, el); } catch (e) { o.styleError = errStr(e); }
    try { o.scroll = { top: el.scrollTop, height: el.scrollHeight, clientHeight: el.clientHeight, left: el.scrollLeft, width: el.scrollWidth, clientWidth: el.clientWidth }; } catch (e) { /* detached */ }
    return o;
  }
  function brief(el) {
    if (!el || !el.tagName) return null;
    return el.tagName.toLowerCase() + (el.id ? "#" + el.id : "") + (typeof el.className === "string" && el.className ? "." + el.className.trim().split(/\s+/).slice(0, 3).join(".") : "");
  }
  function mediaFlag(win, q) { try { return win.matchMedia(q).matches; } catch (e) { return null; } }

  function envInfo(win) {
    var n = win.navigator || {}, s = win.screen || {}, ctx = { errors: [] }, out = {};
    out.userAgent = n.userAgent; out.platform = n.platform; out.language = n.language; out.languages = n.languages && Array.prototype.slice.call(n.languages);
    out.hardwareConcurrency = n.hardwareConcurrency; out.deviceMemory = n.deviceMemory; out.onLine = n.onLine; out.cookieEnabled = n.cookieEnabled;
    out.userAgentData = guard(ctx, "uaData", function () { return n.userAgentData ? { mobile: n.userAgentData.mobile, platform: n.userAgentData.platform, brands: n.userAgentData.brands } : null; });
    out.screen = { w: s.width, h: s.height, availW: s.availWidth, availH: s.availHeight, colorDepth: s.colorDepth, orientation: s.orientation && s.orientation.type };
    out.devicePixelRatio = win.devicePixelRatio;
    out.timezone = guard(ctx, "tz", function () { return { offsetMin: new Date().getTimezoneOffset(), name: Intl.DateTimeFormat().resolvedOptions().timeZone }; });
    out.media = { dark: mediaFlag(win, "(prefers-color-scheme: dark)"), reducedMotion: mediaFlag(win, "(prefers-reduced-motion: reduce)"), coarse: mediaFlag(win, "(pointer: coarse)") };
    out.isSecureContext = win.isSecureContext; out.crossOriginIsolated = win.crossOriginIsolated;
    out.desktop = guard(ctx, "desktop", function () { return win.werkschaftDesktop ? { present: true, keys: Object.keys(win.werkschaftDesktop) } : { present: false }; });
    out.memory = guard(ctx, "memory", function () { var m = win.performance && win.performance.memory; return m ? { usedJSHeapSize: m.usedJSHeapSize, totalJSHeapSize: m.totalJSHeapSize, jsHeapSizeLimit: m.jsHeapSizeLimit } : null; });
    out.version = guard(ctx, "version", function () { var v = win.document.querySelector(".settings-version"); return v ? clip(v.textContent.trim(), 80) : null; });
    return out;
  }
  function docInfo(win) {
    var d = win.document, de = d.documentElement, ctx = { errors: [] }, o = {};
    o.location = scrub(String(win.location.href)); o.readyState = d.readyState; o.visibilityState = d.visibilityState; o.hidden = d.hidden;
    o.hasFocus = guard(ctx, "focus", function () { return d.hasFocus(); });
    o.title = clip(d.title, 200); o.lang = de.lang; o.dir = de.dir; o.compatMode = d.compatMode; o.referrer = scrub(d.referrer || "");
    o.activeElement = brief(d.activeElement);
    o.documentElement = { attrs: attrs(de), dataset: guard(ctx, "dataset", function () { var r = {}; Object.keys(de.dataset).slice(0, 60).forEach(function (k) { r[k] = SENS_KEY.test(k) ? "[redacted]" : clip(scrub(de.dataset[k]), 200); }); return r; }), className: de.className };
    o.body = d.body ? { className: d.body.className, attrs: attrs(d.body), childCount: d.body.childElementCount, rect: rect(d.body) } : null;
    o.viewport = { innerWidth: win.innerWidth, innerHeight: win.innerHeight, outerWidth: win.outerWidth, outerHeight: win.outerHeight, scrollX: win.scrollX, scrollY: win.scrollY, devicePixelRatio: win.devicePixelRatio };
    o.visualViewport = win.visualViewport ? { w: rd(win.visualViewport.width), h: rd(win.visualViewport.height), offsetLeft: rd(win.visualViewport.offsetLeft), offsetTop: rd(win.visualViewport.offsetTop), scale: win.visualViewport.scale } : null;
    return o;
  }
  function keyElements(win) {
    var d = win.document, out = {};
    KEY_SELECTORS.forEach(function (sel) {
      try {
        var el = d.querySelector(sel), d0 = describe(win, el);
        d0.matches = d.querySelectorAll(sel).length;
        out[sel] = d0;
      } catch (e) { out[sel] = { error: errStr(e) }; }
    });
    return out;
  }
  function counts(win) {
    var d = win.document, c = { elements: d.getElementsByTagName("*").length };
    ["iframe", "canvas", "img", "svg", "video", "details", "button", "textarea", "input", "[data-key]", ".wb-topic", "[hidden]"].forEach(function (s) { c[s] = d.querySelectorAll(s).length; });
    return c;
  }
  function docFrames(win) {
    return Array.prototype.slice.call(win.document.querySelectorAll("iframe"), 0, 40).map(function (f) {
      return { attrs: attrs(f), rect: rect(f), sandbox: f.getAttribute("sandbox"), readable: (function () { try { return !!f.contentDocument; } catch (e) { return false; } })() };
    });
  }
  function canvases(win) {
    var log = win.WsFrontendLog;
    return Array.prototype.slice.call(win.document.querySelectorAll("canvas"), 0, 20).map(function (c) {
      return { id: c.id, className: typeof c.className === "string" ? c.className : "", w: c.width, h: c.height, rect: rect(c), context: log && log.contextOf ? log.contextOf(c) : null };
    });
  }
  function animations(win) {
    var all = win.document.getAnimations ? win.document.getAnimations() : [], by = {}, items = [];
    all.forEach(function (a, i) {
      by[a.playState] = (by[a.playState] || 0) + 1;
      if (i < 25) items.push({ kind: a.constructor && a.constructor.name, name: a.animationName || a.transitionProperty || a.id || "", state: a.playState, target: brief(a.effect && a.effect.target) });
    });
    return { total: all.length, byState: by, items: items };
  }
  function fonts(win) {
    var f = win.document.fonts;
    if (!f) return null;
    var list = [];
    f.forEach(function (ff) { if (list.length < 40) list.push({ family: ff.family, weight: ff.weight, style: ff.style, status: ff.status }); });
    return { status: f.status, size: f.size, faces: list };
  }
  function streamInfo(win) { return typeof win.WsStreamState === "function" ? win.WsStreamState() : null; }

  function docSnapshot(win, withEnv) {
    var ctx = { errors: [] }, o = {};
    o.doc = guard(ctx, "doc", function () { return docInfo(win); });
    o.keyElements = guard(ctx, "keyElements", function () { return keyElements(win); });
    o.counts = guard(ctx, "counts", function () { return counts(win); });
    o.docFrames = guard(ctx, "docFrames", function () { return docFrames(win); });
    o.canvases = guard(ctx, "canvases", function () { return canvases(win); });
    o.animations = guard(ctx, "animations", function () { return animations(win); });
    o.fonts = guard(ctx, "fonts", function () { return fonts(win); });
    o.stream = guard(ctx, "stream", function () { return streamInfo(win); });
    if (withEnv) o.env = guard(ctx, "env", function () { return envInfo(win); });
    o.errors = ctx.errors;
    return o;
  }

  // ---- performance ----
  function entryList(win, type, cap) {
    return win.performance.getEntriesByType(type).slice(0, cap);
  }
  function perfOf(win) {
    var p = win.performance, ctx = { errors: [] }, o = { timeOrigin: p.timeOrigin, now: rd(p.now()) };
    o.navigation = guard(ctx, "navigation", function () {
      return entryList(win, "navigation", 4).map(function (e) {
        return { name: scrub(e.name), type: e.type, startTime: rd(e.startTime), duration: rd(e.duration), responseStatus: e.responseStatus, domInteractive: rd(e.domInteractive), domContentLoadedEventEnd: rd(e.domContentLoadedEventEnd), loadEventEnd: rd(e.loadEventEnd), transferSize: e.transferSize, nextHopProtocol: e.nextHopProtocol, redirectCount: e.redirectCount };
      });
    });
    o.paint = guard(ctx, "paint", function () { return entryList(win, "paint", 8).map(function (e) { return { name: e.name, startTime: rd(e.startTime) }; }); });
    o.longtasks = guard(ctx, "longtasks", function () { return entryList(win, "longtask", 100).map(function (e) { return { startTime: rd(e.startTime), duration: rd(e.duration) }; }); });
    o.resources = guard(ctx, "resources", function () {
      var all = p.getEntriesByType("resource"), failed = 0, list = all.slice(0, 800).map(function (e) {
        var suspect = e.responseStatus >= 400 || (e.responseStatus === 0 && e.transferSize === 0 && e.decodedBodySize === 0);
        if (suspect) failed++;
        return { name: scrub(e.name), type: e.initiatorType, start: rd(e.startTime), dur: rd(e.duration), status: e.responseStatus, transfer: e.transferSize, encoded: e.encodedBodySize, decoded: e.decodedBodySize, proto: e.nextHopProtocol, blocking: e.renderBlockingStatus, suspect: suspect };
      });
      return { total: all.length, listed: list.length, suspectCount: failed, entries: list };
    });
    o.memory = guard(ctx, "memory", function () { var m = p.memory; return m ? { usedJSHeapSize: m.usedJSHeapSize, totalJSHeapSize: m.totalJSHeapSize, jsHeapSizeLimit: m.jsHeapSizeLimit } : null; });
    o.jank = guard(ctx, "jank", function () { return win.WsJank && typeof win.WsJank.formatJSON === "function" ? JSON.parse(win.WsJank.formatJSON()) : null; });
    o.errors = ctx.errors;
    return o;
  }

  // ---- styles & assets ----
  function assetsOf(win) {
    var d = win.document, ctx = { errors: [] }, o = {};
    o.scripts = guard(ctx, "scripts", function () {
      return Array.prototype.slice.call(d.scripts, 0, 200).map(function (s) {
        return s.src ? { src: scrub(s.src), async: s.async, defer: s.defer, type: s.type || "" } : { inlineLength: (s.text || "").length, type: s.type || "" };
      });
    });
    o.stylesheets = guard(ctx, "stylesheets", function () {
      return Array.prototype.slice.call(d.styleSheets, 0, 200).map(function (ss) {
        var e = { href: ss.href ? scrub(ss.href) : null, owner: brief(ss.ownerNode), disabled: ss.disabled, media: ss.media && ss.media.mediaText };
        try { e.rules = ss.cssRules.length; } catch (x) { e.rules = null; e.rulesError = errStr(x); }
        if (!ss.href && ss.ownerNode && ss.ownerNode.textContent != null) e.inlineLength = ss.ownerNode.textContent.length;
        return e;
      });
    });
    o.adoptedStyleSheets = guard(ctx, "adopted", function () { return d.adoptedStyleSheets ? d.adoptedStyleSheets.length : 0; });
    o.links = guard(ctx, "links", function () {
      return Array.prototype.slice.call(d.querySelectorAll("link[rel]"), 0, 100).map(function (l) { return { rel: l.rel, href: scrub(l.href), as: l.getAttribute("as"), media: l.media }; });
    });
    o.rootVars = guard(ctx, "rootVars", function () {
      var names = {}, cs = win.getComputedStyle(d.documentElement), out = {}, n = 0;
      Array.prototype.forEach.call(d.styleSheets, function (ss) {
        var rules; try { rules = ss.cssRules; } catch (x) { return; }
        Array.prototype.forEach.call(rules, function (r) {
          if (!r.selectorText || r.selectorText.indexOf(":root") < 0 || !r.style) return;
          for (var i = 0; i < r.style.length; i++) if (r.style[i].indexOf("--") === 0) names[r.style[i]] = 1;
        });
      });
      Object.keys(names).sort().forEach(function (k) { if (n++ < 600) out[k] = clip(cs.getPropertyValue(k).trim(), 120); });
      return { count: Object.keys(names).length, values: out };
    });
    o.errors = ctx.errors;
    return o;
  }

  // ---- storage ----
  function storageOf(win) {
    var ctx = { errors: [] }, o = {};
    ["localStorage", "sessionStorage"].forEach(function (kind) {
      o[kind] = guard(ctx, kind, function () {
        var st = win[kind], items = {}, bytes = 0;
        for (var i = 0; i < st.length && i < 400; i++) {
          var k = st.key(i), v = st.getItem(k) || "";
          bytes += k.length + v.length;
          items[scrub(k)] = { length: v.length, value: redactValue(k, v) };
        }
        return { count: st.length, bytes: bytes, items: items };
      });
    });
    o.cookies = guard(ctx, "cookies", function () {
      var raw = win.document.cookie || "";
      return { note: "names only; httpOnly cookies are invisible to scripts", names: raw ? raw.split(/;\s*/).map(function (c) { return c.split("=")[0]; }) : [] };
    });
    o.errors = ctx.errors;
    return o;
  }

  function health(win, timeoutMs) {
    if (typeof win.fetch !== "function") return Promise.resolve({ skipped: "no fetch" });
    var ac = typeof win.AbortController === "function" ? new win.AbortController() : null, t0 = Date.now();
    var timer = ac ? setTimeout(function () { ac.abort(); }, timeoutMs) : null;
    return win.fetch("/health", { cache: "no-store", credentials: "same-origin", signal: ac ? ac.signal : undefined }).then(function (r) {
      return r.text().then(function (txt) { return { ok: r.ok, status: r.status, ms: Date.now() - t0, body: clip(txt, 2000) }; });
    }).catch(function (e) { return { ok: false, ms: Date.now() - t0, error: errStr(e) }; }).then(function (res) { if (timer) clearTimeout(timer); return res; });
  }

  function safeName(s) { return String(s || "x").replace(/[^A-Za-z0-9_-]/g, "").slice(0, 40) || "x"; }
  function ringOf(win) {
    var log = win.WsFrontendLog;
    return log && typeof log.snapshot === "function" ? log.snapshot() : { missing: true, note: "capture script not installed in this window" };
  }
  // Companion dump snapshot: a strict whitelist built field by field from the
  // legacy status/diagnostics probes plus the stage, rig (vrm debugState),
  // conductor and history sections. Nothing is traversed generically:
  // authored or dynamic strings (pack ids, poses, clip keys and layer ids,
  // reasons, fault messages, spawn entries, mixer fault signatures) keep
  // only a fixed "[redacted]" presence marker, enum fields keep only closed
  // internal codes, and numbers keep only finite values (counts must be
  // safe non-negative integers; unavailable or non-finite times and ages
  // serialize as null). Arrays are length-checked and capped before any
  // element is read, and every probe is isolated so a throwing getter
  // yields the fixed {error: "unavailable"} marker with no raw error text.
  // The finished companion snapshot is held strictly below 10000 bytes as
  // pretty-printed by toJson at the summary nesting level, by deterministic
  // reduction (shorten history, then layers, then drop the new sections).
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
  var HISTORY_ACTIONS = { static: 1, fallback: 1, handoff: 1, arm: 1, fire: 1, cancel: 1, retry: 1, reset: 1, interrupt: 1 };
  // Legacy lastFault kinds are fixed internal strings emitted by the state
  // machine; anything else is treated as dynamic text and marked. The
  // retry form is a closed set of literals, not a pattern: scheduleRecovery
  // increments the count from 1 through RECOVERY_DELAYS_MS.length (4)
  // before warnFault formats "retry <count>/<length>".
  var LASTFAULT_KINDS = { "static fallback": 1, "static fallback, retry 1/4": 1, "static fallback, retry 2/4": 1, "static fallback, retry 3/4": 1, "static fallback, retry 4/4": 1, "static fallback, recovery exhausted": 1, "fallback to the default conductor": 1, "pack script replaced by the default conductor": 1 };
  // Length guard for untrusted enum strings: the longest closed code above
  // is 45 chars, so anything longer is rejected before enum lookup or copy
  // and never reaches hasOwnProperty as an oversized/injected key.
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
        return isObj(e) ? {
          atMs: ageOrNull(e.atMs),
          kind: enumOrMarker(e.kind, HISTORY_KINDS),
          target: enumOrMarker(e.target, HISTORY_TARGETS),
          reason: enumOrMarker(e.reason, HISTORY_REASONS),
          recoverable: bool(e.recoverable),
          recoveryCount: count(e.recoveryCount),
          action: enumOrMarker(e.action, HISTORY_ACTIONS)
        } : null;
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
  function ringErrors(snap) {
    var n = 0;
    (snap && snap.entries || []).forEach(function (e) { if (e.kind !== "lifecycle" && e.kind !== "console.warn") n++; });
    return n;
  }

  // collectAll gathers the whole dump and returns {files:[{name,data}], summary}. opts.healthMs bounds
  // the optional /health probe (0 disables it); opts.now overrides the clock for tests.
  function collectAll(win, opts) {
    opts = opts || {};
    var ctx = { errors: [] }, files = [], started = Date.now(), now = opts.now ? opts.now() : new Date();
    var state = guard(ctx, "shellState", function () {
      if (typeof win.WsShellState !== "function") return null;
      var s = win.WsShellState();
      return { s: s, info: function (e) { return e && { rid: e.rid, path: e.path, loaded: e.loaded, ready: e.ready, settingsSent: e.settingsSent, shownSent: e.shownSent, title: e.title, dim: e.dim, y: e.y, pincol: e.pincol, hasHead: e.hasHead }; } };
    });
    var cache = state && state.s ? { cacheLimit: state.s.cacheLimit, rid: state.s.rid, lruOldestFirst: state.s.order.map(state.info), on: state.info(state.s.on), want: state.info(state.s.want), leaving: state.info(state.s.leaving) } : null;
    var frames = [], shellDoc = null, perf = { frames: [] }, assets = { frames: [] }, logs = { frames: [] };
    function entryFor(el) { var hit = state && state.s && state.s.order.filter(function (e) { return e && e.el === el; })[0]; return hit || null; }
    return tick().then(function () {
      shellDoc = docSnapshot(win, true);
      perf.shell = guard(ctx, "perf.shell", function () { return perfOf(win); });
      assets.shell = guard(ctx, "assets.shell", function () { return assetsOf(win); });
      logs.shell = guard(ctx, "console.shell", function () { return ringOf(win); });
      var html = guard(ctx, "dom.shell", function () { return scrubHtml(win.document.documentElement.outerHTML); });
      files.push({ name: "dom/shell.html", data: typeof html === "string" ? html : "<!-- shell DOM unavailable: " + html.error + " -->" });
      return tick();
    }).then(function () {
      var list = guard(ctx, "frames.list", function () { return Array.prototype.slice.call(win.document.querySelectorAll("#frames iframe")); });
      if (!Array.isArray(list)) list = [];
      var chain = Promise.resolve();
      list.forEach(function (el, idx) {
        chain = chain.then(function () {
          var ent = entryFor(el), fo = { index: idx, rid: ent && ent.rid || "", attrs: attrs(el), rect: rect(el), active: /(^|\s)on(\s|$)/.test(el.className || ""), cache: ent ? state.info(ent) : null };
          try { fo.style = styleOf(win, el); } catch (e) { fo.styleError = errStr(e); }
          var fw = null;
          try { fw = el.contentWindow; void fw.document.readyState; } catch (e) { fo.innerError = errStr(e); fw = null; }
          var fctx = { errors: [] }, rid = safeName(fo.rid || (/\/s\/([^/?#]+)/.exec(el.getAttribute("src") || "") || [])[1]);
          if (fw) {
            fo.inner = guard(fctx, "frame." + idx + ".inner", function () { return docSnapshot(fw, false); });
            perf.frames.push({ index: idx, rid: rid, data: guard(fctx, "frame." + idx + ".perf", function () { return perfOf(fw); }) });
            assets.frames.push({ index: idx, rid: rid, data: guard(fctx, "frame." + idx + ".assets", function () { return assetsOf(fw); }) });
            logs.frames.push({ index: idx, rid: rid, data: guard(fctx, "frame." + idx + ".console", function () { return ringOf(fw); }) });
            var h = guard(fctx, "frame." + idx + ".dom", function () { return scrubHtml(fw.document.documentElement.outerHTML); });
            if (typeof h === "string") files.push({ name: "dom/frame-" + idx + "-" + rid + ".html", data: h });
            else fo.domError = h.error;
          }
          fo.errors = fctx.errors;
          fctx.errors.forEach(function (e) { ctx.errors.push(e); });
          frames.push(fo);
          return tick();
        });
      });
      return chain;
    }).then(function () {
      return opts.healthMs === 0 ? { skipped: "disabled" } : health(win, opts.healthMs || 800);
    }).then(function (hl) {
      var shellRing = logs.shell, frameErrCount = 0;
      logs.frames.forEach(function (f) { frameErrCount += ringErrors(f.data); });
      var summary = {
        schema: "werkschaft.frontend-dump.v1", generatedAt: now.toISOString(), elapsedMs: Date.now() - started,
        url: attempt(function () { return scrub(String(win.location.href)); }, ""), title: attempt(function () { return clip(win.document.title, 200); }, ""), version: shellDoc && shellDoc.env && shellDoc.env.version,
        env: shellDoc && shellDoc.env, health: hl,
        counts: { frames: frames.length, framesInspected: perf.frames.length, shellRingErrors: ringErrors(shellRing), frameRingErrors: frameErrCount, domFiles: files.length },
        shellRing: shellRing && { total: shellRing.total, dropped: shellRing.dropped, cap: shellRing.cap },
        companion: companionOf(win, ctx),
        failedSections: ctx.errors.concat(shellDoc ? shellDoc.errors : []),
        notes: ["DOM files contain page content as rendered; token/auth values are scrubbed.", "Cookie values are never dumped; names only (storage.json)."]
      };
      var shellPart = shellDoc && { doc: shellDoc.doc, keyElements: shellDoc.keyElements, counts: shellDoc.counts, docFrames: shellDoc.docFrames, canvases: shellDoc.canvases, animations: shellDoc.animations, fonts: shellDoc.fonts, stream: shellDoc.stream };
      var out = [
        { name: "summary.json", data: toJson(summary) },
        { name: "console.json", data: toJson(logs) },
        { name: "frames.json", data: toJson({ shell: shellPart, cache: cache, frames: frames }) },
        { name: "performance.json", data: toJson(perf) },
        { name: "styles-and-assets.json", data: toJson(assets) },
        { name: "storage.json", data: toJson(guard(ctx, "storage", function () { return storageOf(win); })) }
      ];
      summary.files = out.map(function (f) { return f.name; }).concat(files.map(function (f) { return f.name; }));
      out[0].data = toJson(summary);
      return { files: out.concat(files), summary: summary };
    });
  }

  return { collectAll: collectAll, companionOf: companionOf, scrub: scrub, scrubHtml: scrubHtml, redactValue: redactValue, storageOf: storageOf, docSnapshot: docSnapshot, perfOf: perfOf, assetsOf: assetsOf, toJson: toJson, errStr: errStr };
})();
if (typeof window !== "undefined") window.WsDumpCollect = WsDumpCollect;
