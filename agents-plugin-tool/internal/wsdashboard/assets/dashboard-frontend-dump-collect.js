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
  var TOPICS = "section.topic[data-topic]";
  var KEY_SELECTORS = ["#rail", "#railbtn", "#frames", "#gear", "#gmenu", "#r-board", "#convo", "#composer", ".ws-companion", "#rail-companion-slot", "#r-head", TOPICS];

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
    ["iframe", "canvas", "img", "svg", "video", "details", "button", "textarea", "input", "[data-key]", TOPICS, "[hidden]"].forEach(function (s) { c[s] = d.querySelectorAll(s).length; });
    return c;
  }
  function topicHydration(win) {
    var topics = win.document.querySelectorAll(TOPICS);
    var status = attempt(function () {
      return typeof win.WsBoardStubAvailability === "function" && win.WsBoardStubAvailability(topics);
    }, null);
    if (!status || !Number.isSafeInteger(status.unavailable) || !Array.isArray(status.flags)) status = null;
    var out = { total: topics.length, stub: 0, virtual: 0, paused: 0, pending: 0, unavailable: status ? status.unavailable : "unknown" };
    // Measure only the final sample. A long prefix of ordinary collapsed
    // topics must not crowd a stranded stub out of the report.
    var groups = [[], [], []];
    for (var i = 0; i < topics.length; i++) {
      var el = topics[i], flags = {
        stub: el.hasAttribute("data-wb-stub"), virtual: el.hasAttribute("data-wb-virtual"),
        paused: el.getAttribute("data-wb-residency-paused") === "1",
        pending: el.getAttribute("data-wb-pending-frame") === "1"
      };
      if (flags.stub) out.stub++;
      if (flags.virtual) out.virtual++;
      if (flags.paused) out.paused++;
      if (flags.pending) out.pending++;
      if (status) flags.unavailable = status.flags[i] === true;
      var rank = flags.stub || flags.unavailable ? 0 : flags.virtual || flags.paused || flags.pending ? 1 : 2;
      if (groups[rank].length < 32) groups[rank].push({ el: el, flags: flags });
    }
    out.samples = groups[0].concat(groups[1], groups[2]).slice(0, 32).map(function (sample) {
      var f = sample.flags;
      f.rect = attempt(function () { return rect(sample.el); }, null);
      f.style = attempt(function () { return styleOf(win, sample.el); }, null);
      return f;
    });
    if (status && status.stubMiss && typeof status.stubMiss === "object" && Array.isArray(status.stubMiss.entries)) {
      var sm = status.stubMiss;
      out.stubMiss = {
        cap: typeof sm.cap === "number" && isFinite(sm.cap) ? sm.cap : 0,
        total: typeof sm.total === "number" && isFinite(sm.total) ? sm.total : 0,
        dropped: typeof sm.dropped === "number" && isFinite(sm.dropped) ? sm.dropped : 0,
        entries: sm.entries.slice(0, 64).map(function (e) {
          if (!e || typeof e !== "object") return null;
          return {
            t: typeof e.t === "number" && isFinite(e.t) ? e.t : 0,
            reason: typeof e.reason === "string" ? clip(scrub(e.reason), 40) : "unavailable",
            httpStatus: typeof e.httpStatus === "number" && isFinite(e.httpStatus) ? e.httpStatus : 0,
            hashMatched: !!e.hashMatched,
            retryCount: typeof e.retryCount === "number" && isFinite(e.retryCount) ? e.retryCount : 0,
            failed: !!e.failed
          };
        }).filter(Boolean)
      };
    }
    return out;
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
    o.topic_hydration = attempt(function () { return topicHydration(win); }, null);
    o.docFrames = guard(ctx, "docFrames", function () { return docFrames(win); });
    o.canvases = guard(ctx, "canvases", function () { return canvases(win); });
    o.animations = guard(ctx, "animations", function () { return animations(win); });
    o.fonts = guard(ctx, "fonts", function () { return fonts(win); });
    o.stream = guard(ctx, "stream", function () { return streamInfo(win); });
    o.board = guard(ctx, "board", function () {
      try { return typeof win.WsBoardState === "function" ? win.WsBoardState() : null; }
      catch (_) { throw new Error("Board state unavailable"); }
    });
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
    o.imageRelay = guard(ctx, "imageRelay", function () { return typeof win.WsImageRelayState === "function" ? win.WsImageRelayState() : null; });
    o.jank = guard(ctx, "jank", function () { return win.WsJank && typeof win.WsJank.formatJSON === "function" ? JSON.parse(win.WsJank.formatJSON()) : null; });
    o.resourceRing = guard(ctx, "resourceRing", function () {
      var log = win.WsFrontendLog;
      return log && typeof log.resourceSnapshot === "function" ? log.resourceSnapshot() : null;
    });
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
  function parseServerLatency(body, httpStatus, nowFn) {
    var threshold = typeof body.threshold_ms === "number" && isFinite(body.threshold_ms) && body.threshold_ms > 0 ? Math.round(body.threshold_ms) : 400;
    var capacity = typeof body.capacity === "number" && isFinite(body.capacity) && body.capacity > 0 ? Math.min(100, Math.floor(body.capacity)) : 10;
    var raw = Array.isArray(body.entries) ? body.entries : [], entries = [];
    for (var i = 0; i < raw.length && entries.length < capacity; i++) {
      var e = raw[i];
      if (!e || typeof e !== "object") continue;
      var method = typeof e.method === "string" ? e.method.toUpperCase() : "";
      var item = {
        route: scrub(typeof e.route === "string" ? e.route : ""),
        method: /^[A-Z]{1,10}$/.test(method) ? method : "",
        status: typeof e.status === "number" && isFinite(e.status) ? Math.max(0, Math.floor(e.status)) : 0,
        durationMs: typeof e.duration_ms === "number" && isFinite(e.duration_ms) && e.duration_ms >= 0 ? Math.round(e.duration_ms) : 0,
        completedAt: typeof e.completed_at === "string" ? clip(scrub(e.completed_at), 40) : "",
        completedAtMs: typeof e.completed_at_ms === "number" && isFinite(e.completed_at_ms) && e.completed_at_ms >= 0 ? Math.round(e.completed_at_ms) : 0
      };
      if (typeof e.session_label === "string" && e.session_label) item.sessionLabel = clip(scrub(e.session_label), 96);
      [["queue_wait_ms", "queueWaitMs", true], ["attempts", "attempts", false], ["segments_visited", "segmentsVisited", false], ["archives_opened", "archivesOpened", false], ["bytes_inflated", "bytesInflated", false]].forEach(function (f) {
        var v = e[f[0]];
        if (typeof v === "number" && isFinite(v) && v >= 0) item[f[1]] = f[2] ? Math.round(v * 100) / 100 : v;
      });
      if (e.phases && typeof e.phases === "object" && !Array.isArray(e.phases)) {
        var po = {}, pks = Object.keys(e.phases), pn = 0;
        for (var j = 0; j < pks.length && pn < 32; j++) {
          var k = scrub(pks[j]), pv = e.phases[pks[j]];
          if (!k || k.length > 32 || k === "__proto__" || k === "constructor" || k === "prototype" || !/^[!#$%&'*+\-.^_`|~0-9A-Za-z]+$/.test(k)) continue;
          if (typeof pv === "number" && isFinite(pv) && pv >= 0) {
            Object.defineProperty(po, k, { value: Math.round(pv * 100) / 100, enumerable: true, configurable: true, writable: true });
            pn++;
          }
        }
        if (pn) item.phases = po;
      }
      entries.push(item);
    }
    return { status: "ok", httpStatus: httpStatus, thresholdMs: threshold, capacity: capacity, fetchedAt: (nowFn ? nowFn() : new Date()).toISOString(), entries: entries };
  }
  function fetchServerLatency(win, opts) {
    var ms = opts.serverLatencyMs || 800;
    var ac = typeof win.AbortController === "function" ? new win.AbortController() : null;
    var timer = null, done = false;
    return new Promise(function (resolve) {
      function finish(val) {
        if (done) return;
        done = true;
        if (timer) clearTimeout(timer);
        resolve(val);
      }
      if (ms > 0) {
        timer = setTimeout(function () {
          if (ac) { try { ac.abort(); } catch (x) { /* ignore */ } }
          finish({ status: "timeout", httpStatus: 0, error: "timeout", entries: [] });
        }, ms);
      }
      var req;
      try {
        req = win.fetch("/api/self/latency-log", {
          method: "GET",
          credentials: "same-origin",
          cache: "no-store",
          headers: { Accept: "application/json" },
          signal: ac ? ac.signal : undefined
        });
      } catch (e) {
        finish({ status: "error", httpStatus: 0, error: errStr(e), entries: [] });
        return;
      }
      Promise.resolve(req).then(function (res) {
        if (done) return;
        var code = res && typeof res.status === "number" && isFinite(res.status) ? Math.max(0, Math.floor(res.status)) : 0;
        if (code === 404) { finish({ status: "unsupported", httpStatus: 404, entries: [] }); return; }
        if (code === 403) { finish({ status: "forbidden", httpStatus: 403, error: "forbidden", entries: [] }); return; }
        if (!res || !res.ok) {
          var msg = res && res.statusText ? clip(scrub(String(res.statusText)), 120) : (code ? "HTTP " + code : "error");
          finish({ status: "error", httpStatus: code, error: msg, entries: [] });
          return;
        }
        if (typeof res.json !== "function") { finish({ status: "error", httpStatus: code, error: "invalid response", entries: [] }); return; }
        return Promise.resolve(res.json()).then(function (body) {
          if (done) return;
          if (!body || typeof body !== "object" || Array.isArray(body)) {
            finish({ status: "error", httpStatus: code, error: "invalid response", entries: [] });
            return;
          }
          finish(parseServerLatency(body, code, opts.now));
        }, function () {
          finish({ status: "error", httpStatus: code, error: "invalid response", entries: [] });
        });
      }).catch(function (e) {
        if (e && e.name === "AbortError") finish({ status: "timeout", httpStatus: 0, error: "timeout", entries: [] });
        else finish({ status: "error", httpStatus: 0, error: errStr(e), entries: [] });
      });
    });
  }

  function safeName(s) { return String(s || "x").replace(/[^A-Za-z0-9_-]/g, "").slice(0, 40) || "x"; }
  function ringOf(win) {
    var log = win.WsFrontendLog;
    return log && typeof log.snapshot === "function" ? log.snapshot() : { missing: true, note: "capture script not installed in this window" };
  }
  var companionOf = WsDumpCollectCompanion.create({ toJson: toJson, attempt: attempt }).companionOf;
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
      var healthP = opts.healthMs === 0 ? Promise.resolve({ skipped: "disabled" }) : health(win, opts.healthMs || 800);
      var fetchLat = opts.fetchServerLatency === true || (opts.fetchServerLatency !== false && opts.healthMs !== 0);
      var hasFetch = fetchLat && attempt(function () { return typeof win.fetch === "function"; }, false);
      var latP = hasFetch ? fetchServerLatency(win, opts) : Promise.resolve(null);
      return Promise.all([healthP, latP]);
    }).then(function (pair) {
      var hl = pair[0], serverLat = pair[1];
      if (serverLat && perf.shell && typeof perf.shell === "object") {
        perf.shell.serverLatency = serverLat;
        if (perf.shell.jank && typeof perf.shell.jank === "object") perf.shell.jank.serverLatency = serverLat;
      }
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
      var shellPart = shellDoc && { doc: shellDoc.doc, keyElements: shellDoc.keyElements, counts: shellDoc.counts, topic_hydration: shellDoc.topic_hydration, docFrames: shellDoc.docFrames, canvases: shellDoc.canvases, animations: shellDoc.animations, fonts: shellDoc.fonts, stream: shellDoc.stream, board: shellDoc.board };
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
