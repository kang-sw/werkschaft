(function (global) {
  "use strict";

  var doc = document;
  var rootEl = doc.documentElement;
  var mmdSeq = 0;
  var activeViews = [];

  var VIEW_I18N = {
    "js.wb.view.cam.exit_fullscreen": "Exit fullscreen",
    "js.wb.view.cam.expand": "Expand",
    "js.wb.view.cam.fit": "Fit",
    "js.wb.view.cam.fit_title": "Fit diagram",
    "js.wb.view.cam.fullscreen": "Fullscreen",
    "js.wb.view.cam.reset": "Reset",
    "js.wb.view.cam.reset_title": "Reset position",
    "js.wb.view.cam.zoomin": "Zoom in",
    "js.wb.view.cam.zoomout": "Zoom out",
    "js.wb.view.deep.prefix": "Details",
    "js.wb.view.depth.badge.collapsed": "🔒 Core locked",
    "js.wb.view.depth.badge.expanded": "🔒 Full detail",
    "js.wb.view.depth.badge.free": "Selective",
    "js.wb.view.depth.count": "{0}/{1} open",
    "js.wb.view.depth.deep": "Full detail",
    "js.wb.view.depth.intuition": "Core only",
    "js.wb.view.depth.label": "Reading depth",
    "js.wb.view.depth.standard": "Selective",
    "js.wb.view.term.close": "Close",
    "js.wb.view.term.dialog": "Term details",
    "js.wb.view.term.hint.hover": "Click to pin · Hover card to keep open",
    "js.wb.view.term.hint.pinned": "Click chip again or press Esc to unpin",
    "js.wb.view.term.pinned": "Pinned"
  };

  function viewT(key) {
    var args = Array.prototype.slice.call(arguments, 1);
    if (typeof global.wsT === "function") {
      var resolved = global.wsT.apply(global, [key].concat(args));
      if (resolved && resolved !== key) return resolved;
    }
    var tpl = Object.prototype.hasOwnProperty.call(VIEW_I18N, key) ? VIEW_I18N[key] : key;
    return tpl.replace(/\{(\d+)\}/g, function (m, idx) {
      var n = parseInt(idx, 10);
      return n >= 0 && n < args.length ? String(args[n]) : m;
    });
  }


  var FALLBACK = {
    dark: {
      bg: "#121418", fg: "#e7e7e4", card: "#1e2024", muted: "#23262c", mutedFg: "#a2a6ad",
      primary: "#7aa2ff", primaryFg: "#0c1424", now: "#243457", onNow: "#d3defb",
      ok: "#6cc39a", fail: "#f0797e", warn: "#e0a36c", hot: "#fb923c", technical: "#26385e",
      announced: "#1f4433", onAnnounced: "#c6ead6", phThink: "#3d2f6b", onPhThink: "#ddd3fb"
    },
    light: {
      bg: "#f4f4f1", fg: "#1b1d21", card: "#ffffff", muted: "#e9e8e3", mutedFg: "#5f646b",
      primary: "#2b62d9", primaryFg: "#ffffff", now: "#2b62d9", onNow: "#ffffff",
      ok: "#1d7348", fail: "#c0262d", warn: "#c27a00", hot: "#d95d16", technical: "#2457c5",
      announced: "#1d7348", onAnnounced: "#ffffff", phThink: "#6a4fc4", onPhThink: "#ffffff"
    }
  };

  function parseColor(s) {
    var h = /^#([0-9a-f]{6})$/i.exec(String(s || "").trim());
    if (h) return [parseInt(h[1].slice(0, 2), 16), parseInt(h[1].slice(2, 4), 16), parseInt(h[1].slice(4, 6), 16), 1];
    var n = String(s || "").match(/-?[\d.]+(?:e-?\d+)?%?/g);
    if (!n || n.length < 3) return null;
    var v = n.map(function (x) { return x.slice(-1) === "%" ? parseFloat(x) / 100 : parseFloat(x); });
    if (/^color\(/i.test(s)) v = [v[0] * 255, v[1] * 255, v[2] * 255, v.length > 3 ? v[3] : 1];
    else if (v.length < 4) v.push(1);
    return v;
  }

  function toHex(v) {
    return "#" + [0, 1, 2].map(function (i) {
      var x = Math.max(0, Math.min(255, Math.round(v[i])));
      return (x < 16 ? "0" : "") + x.toString(16);
    }).join("");
  }

  function mix(fg, bg, w) {
    var a = parseColor(fg), b = parseColor(bg);
    if (!a || !b) return fg;
    return toHex([0, 1, 2].map(function (i) { return a[i] * w + b[i] * (1 - w); }));
  }

  function alpha(c, a) {
    var v = parseColor(c);
    if (!v) return c;
    return "rgba(" + Math.round(v[0]) + ", " + Math.round(v[1]) + ", " + Math.round(v[2]) + ", " + a + ")";
  }

  function isDarkTheme() {
    return rootEl.getAttribute("data-theme") !== "light";
  }

  function resolvePalette(dark) {
    var fb = FALLBACK[dark ? "dark" : "light"];
    var probe = doc.createElement("span");
    probe.style.display = "none";
    doc.body.appendChild(probe);
    var rootStyle = getComputedStyle(rootEl);
    function c(name, key) {
      if (!rootStyle.getPropertyValue(name).trim()) return fb[key];
      probe.style.color = "var(" + name + ")";
      var val = parseColor(getComputedStyle(probe).color);
      return val ? toHex(val) : fb[key];
    }
    var p = {
      bg: c("--wb-bg", "bg"), fg: c("--wb-fg", "fg"), card: c("--wb-card", "card"),
      muted: c("--wb-muted", "muted"), mutedFg: c("--wb-muted-fg", "mutedFg"),
      primary: c("--wb-primary", "primary"), primaryFg: c("--wb-primary-fg", "primaryFg"),
      now: c("--wb-now", "now"), onNow: c("--wb-on-now", "onNow"),
      ok: c("--wb-ok", "ok"), fail: c("--wb-fail", "fail"), warn: c("--wb-warn", "warn"), hot: c("--wb-hot", "hot"),
      technical: c("--wb-technical", "technical"), announced: c("--wb-announced", "announced"),
      onAnnounced: c("--wb-on-announced", "onAnnounced"), phThink: c("--wb-ph-think", "phThink"),
      onPhThink: c("--wb-on-ph-think", "onPhThink")
    };
    doc.body.removeChild(probe);
    return p;
  }

  function buildMermaidConfig(dark, p, font) {
    var container = dark ? "#121418" : "#f4f4f1";
    var nodeBg = dark ? "#21242b" : "#ffffff";
    var lineStrong = alpha(p.fg, dark ? 0.14 : 0.22);
    var edge = dark ? "#687082" : mix(p.fg, p.mutedFg, 0.25);
    var edgeLabelBg = dark ? "#1a1d24" : "#ffffff";
    var edgeLabelBorder = dark ? "rgba(255,255,255,0.09)" : "rgba(27,29,33,0.12)";
    var cluster = mix(p.primary, dark ? "#181b22" : "#ffffff", dark ? 0.06 : 0.04);
    var clusterBorder = mix(p.primary, container, dark ? 0.26 : 0.24);

    var css = [
      ".flowchart-link,.edgePath .path,.relation,.transition{stroke:" + edge + ";stroke-width:1.45px;}",
      'marker.flowchart-v2 .arrowMarkerPath,.arrowheadPath{fill:' + edge + ";stroke:" + edge + ";}",
      ".edgeLabel,.edgeLabel p,.edgeLabel span,.labelBkg{background:" + edgeLabelBg + " !important;background-color:" + edgeLabelBg + " !important;color:" + p.mutedFg + " !important;opacity:1 !important;}",
      ".edgeLabel .labelBkg:not(:has(> .edgeLabel:empty)){padding:2px 8px !important;border-radius:999px !important;border:1px solid " + edgeLabelBorder + " !important;}",
      'g.edgeLabel:has(> .label > foreignObject[width="0"]),.edgeLabel .labelBkg:has(> .edgeLabel:empty),.edgeLabel foreignObject[width="0"],.edgeLabel foreignObject[height="0"]{display:none !important;padding:0 !important;border:0 !important;background:transparent !important;}',
      ".edgeLabel,.edgeLabel p,.edgeLabel span{font-size:11px !important;font-weight:600 !important;line-height:1.3 !important;}",
      ".edgeLabel rect{fill:" + edgeLabelBg + " !important;opacity:1 !important;}",
      ".node rect.label-container,.node circle.label-container,.node ellipse.label-container{fill:" + nodeBg + ";stroke:" + lineStrong + ";stroke-width:1px;}",
      ".node rect.basic{rx:10px;ry:10px;}",
      ".node .label,.nodeLabel{color:" + p.fg + ";fill:" + p.fg + ";font-size:12.5px;}",
      ".cluster rect{fill:" + cluster + " !important;stroke:" + clusterBorder + " !important;stroke-width:1px !important;rx:12px;ry:12px;}",
      ".cluster-label .nodeLabel{color:" + p.primary + " !important;font-size:11.5px !important;font-weight:650 !important;}"
    ].join("");

    return {
      startOnLoad: false,
      securityLevel: "strict",
      theme: "base",
      darkMode: dark,
      fontFamily: font,
      suppressErrorRendering: true,
      flowchart: { htmlLabels: true, curve: "basis", nodeSpacing: 46, rankSpacing: 64, padding: 14 },
      themeVariables: {
        darkMode: dark,
        background: container,
        fontFamily: font,
        fontSize: "13px",
        primaryColor: nodeBg, primaryTextColor: p.fg, primaryBorderColor: lineStrong,
        lineColor: edge, edgeLabelBackground: edgeLabelBg,
        clusterBkg: cluster, clusterBorder: clusterBorder
      },
      themeCSS: css
    };
  }

  // Mermaid initialize is global: static fences and interactive views share
  // one evaluation-time queue, including hidden frames and theme redraws.
  if (global.mermaid) global.mermaid.startOnLoad = false;
  var sharedMermaid = global.__wbMermaid || (global.__wbMermaid = {});
  if (!sharedMermaid.lock) sharedMermaid.lock = Promise.resolve();
  if (!sharedMermaid.enqueue) sharedMermaid.enqueue = function (fn) {
    var next = sharedMermaid.lock.then(fn, fn);
    sharedMermaid.lock = next.catch(function () {});
    return next;
  };
  function enqueueMermaid(fn) { return sharedMermaid.enqueue(fn); }


  function stripQuotes(s) {
    if ((s.startsWith('"') && s.endsWith('"')) || (s.startsWith("'") && s.endsWith("'"))) return s.slice(1, -1);
    return s;
  }

  function parseStateSpec(spec) {
    var out = Object.create(null);
    if (!spec) return out;
    String(spec).split(";").forEach(function (pair) {
      var trimmed = pair.trim();
      if (!trimmed) return;
      var eq = trimmed.indexOf("=");
      if (eq < 0) out[trimmed] = "";
      else out[trimmed.slice(0, eq).trim()] = stripQuotes(trimmed.slice(eq + 1).trim());
    });
    return out;
  }

  function evalAtom(atom, state) {
    var s = atom.trim();
    if (!s) return false;
    var m = /^(?:!empty|not-empty)\s+([a-zA-Z0-9_.-]+)$/.exec(s) || /^([a-zA-Z0-9_.-]+)\s+(?:!empty|not-empty)$/.exec(s);
    if (m) return String(state[m[1]] == null ? "" : state[m[1]]).trim().length > 0;
    m = /^empty\s+([a-zA-Z0-9_.-]+)$/.exec(s) || /^([a-zA-Z0-9_.-]+)\s+empty$/.exec(s);
    if (m) return String(state[m[1]] == null ? "" : state[m[1]]).trim().length === 0;
    m = /^([a-zA-Z0-9_.-]+)\s+in\s+(.+)$/.exec(s);
    if (m) {
      var cur = String(state[m[1]] == null ? "" : state[m[1]]);
      return m[2].split(",").map(function (x) { return stripQuotes(x.trim()); }).indexOf(cur) !== -1;
    }
    m = /^([a-zA-Z0-9_.-]+)\s*(==|!=)\s*(.*)$/.exec(s);
    if (m) {
      var lhs = String(state[m[1]] == null ? "" : state[m[1]]);
      var rhs = stripQuotes(m[3].trim());
      return m[2] === "==" ? lhs === rhs : lhs !== rhs;
    }
    if (s.charAt(0) === "!") return !String(state[s.slice(1).trim()] || "").trim();
    return String(state[s] == null ? "" : state[s]).trim().length > 0;
  }

  function evalExpr(expr, state) {
    if (!expr) return true;
    var orParts = String(expr).split("||");
    for (var i = 0; i < orParts.length; i++) {
      var andParts = orParts[i].split("&&");
      var ok = true;
      for (var j = 0; j < andParts.length; j++) {
        if (!evalAtom(andParts[j], state)) { ok = false; break; }
      }
      if (ok) return true;
    }
    return false;
  }

  function extractPrimaryKey(expr) {
    var m = /(?:!empty\s+|not-empty\s+|empty\s+|!)?([a-zA-Z0-9_.-]+)/.exec(String(expr || "").trim());
    return m ? m[1] : "";
  }

  function dedent(text) {
    var lines = String(text || "").replace(/\r\n?/g, "\n").split("\n");
    while (lines.length && !lines[0].trim()) lines.shift();
    while (lines.length && !lines[lines.length - 1].trim()) lines.pop();
    var minIndent = Infinity;
    lines.forEach(function (l) {
      if (!l.trim()) return;
      var m = /^(\s*)/.exec(l);
      if (m && m[1].length < minIndent) minIndent = m[1].length;
    });
    if (!isFinite(minIndent)) minIndent = 0;
    return lines.map(function (l) { return l.slice(minIndent); }).join("\n");
  }

  function parseTagAttrs(attrStr) {
    var attrs = {};
    var re = /([a-zA-Z0-9_:-]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>/]+)))?/g;
    var m;
    while ((m = re.exec(attrStr || "")) !== null) {
      var val = m[2] !== undefined ? m[2] : (m[3] !== undefined ? m[3] : (m[4] !== undefined ? m[4] : "true"));
      var decoder = doc.createElement("textarea");
      decoder.innerHTML = val.replace(/</g, "&lt;");
      attrs[m[1].toLowerCase()] = decoder.value;
    }
    return attrs;
  }

  function scanTagEnd(src, start) {
    var quote = "";
    for (var i = start; i < src.length; i++) {
      var ch = src.charAt(i);
      if (quote) {
        if (ch === quote) quote = "";
      } else if (ch === '"' || ch === "'") {
        quote = ch;
      } else if (ch === ">") {
        return i;
      }
    }
    return -1;
  }

  function stripNamedAttr(rawAttrs, targetLower) {
    var out = "", i = 0, n = rawAttrs.length;
    while (i < n) {
      var wsStart = i;
      while (i < n && /\s/.test(rawAttrs.charAt(i))) i++;
      if (i >= n) { out += rawAttrs.slice(wsStart); break; }
      var nameStart = i;
      while (i < n && !/[\s=/>]/.test(rawAttrs.charAt(i))) i++;
      if (i === nameStart) { out += rawAttrs.slice(wsStart, i + 1); i++; continue; }
      var attrName = rawAttrs.slice(nameStart, i).toLowerCase();
      var afterName = i;
      while (i < n && /\s/.test(rawAttrs.charAt(i))) i++;
      if (i < n && rawAttrs.charAt(i) === "=") {
        i++;
        while (i < n && /\s/.test(rawAttrs.charAt(i))) i++;
        if (i < n && (rawAttrs.charAt(i) === '"' || rawAttrs.charAt(i) === "'")) {
          var q = rawAttrs.charAt(i++);
          while (i < n && rawAttrs.charAt(i) !== q) i++;
          if (i < n) i++;
        } else {
          while (i < n && !/[\s/>]/.test(rawAttrs.charAt(i))) i++;
        }
      } else {
        i = afterName;
      }
      if (attrName !== targetLower) out += rawAttrs.slice(wsStart, i);
    }
    return out;
  }

  function expandSelfClosing(html) {
    var src = String(html || ""), out = "", pos = 0;
    var re = /<((?:ws|v):[a-z][a-z0-9-]*)(?=[\s/>])/gi;
    var m;
    while ((m = re.exec(src))) {
      var tagStart = m.index;
      if (tagStart < pos) continue;
      var name = m[1];
      var attrStart = tagStart + 1 + name.length;
      var end = scanTagEnd(src, attrStart);
      if (end < 0) break;
      var rawAttrs = src.slice(attrStart, end);
      var slash = rawAttrs.replace(/\s+$/, "");
      if (slash.length && slash.charAt(slash.length - 1) === "/") {
        out += src.slice(pos, tagStart) + "<" + name + slash.slice(0, -1) + "></" + name + ">";
        pos = end + 1;
      }
      re.lastIndex = end + 1;
    }
    return pos === 0 ? src : out + src.slice(pos);
  }

  function escapeRegExp(s) {
    return String(s).replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  }

  function splitCsv(s) {
    if (!s) return [];
    return String(s).split(",").map(function (x) { return x.trim(); }).filter(Boolean);
  }

  function visualLen(s) {
    var n = 0;
    for (var i = 0; i < (s || "").length; i++) {
      n += s.charCodeAt(i) > 255 ? 1.55 : 0.95;
    }
    return n;
  }

  function extractTermBodies(raw, bodies) {
    // Keep block definitions out of the inline term until after HTML parsing:
    // a nested <p> would otherwise close its surrounding prose paragraph.
    var src = String(raw || ""), out = "", pos = 0;
    var openRe = /<v:term(?=[\s/>])/gi;
    var closeRe = /<\/v:term\s*>/gi;
    var m;
    while ((m = openRe.exec(src))) {
      var tagStart = m.index;
      if (tagStart < pos) continue;
      var attrStart = tagStart + m[0].length;
      var end = scanTagEnd(src, attrStart);
      if (end < 0) break;
      var rawAttrs = src.slice(attrStart, end);
      var trimmed = rawAttrs.replace(/\s+$/, "");
      if (trimmed.length && trimmed.charAt(trimmed.length - 1) === "/") {
        var cleanSelf = stripNamedAttr(trimmed.slice(0, -1), "data-wsv-term-idx");
        out += src.slice(pos, tagStart) + "<v:term" + cleanSelf + "/>";
        pos = end + 1;
        openRe.lastIndex = pos;
        continue;
      }
      closeRe.lastIndex = end + 1;
      var closeMatch = closeRe.exec(src);
      if (!closeMatch) {
        var cleanUnclosed = stripNamedAttr(rawAttrs, "data-wsv-term-idx");
        out += src.slice(pos, tagStart) + "<v:term" + cleanUnclosed + ">";
        pos = end + 1;
        openRe.lastIndex = pos;
        continue;
      }
      var idx = bodies.length;
      bodies.push(src.slice(end + 1, closeMatch.index));
      var cleanAttrs = stripNamedAttr(rawAttrs, "data-wsv-term-idx");
      out += src.slice(pos, tagStart) + '<v:term' + cleanAttrs + ' data-wsv-term-idx="' + idx + '"></v:term>';
      pos = closeMatch.index + closeMatch[0].length;
      openRe.lastIndex = pos;
    }
    return pos === 0 ? src : out + src.slice(pos);
  }

  function preprocessDsl(rawDsl) {
    var mmdBlocks = [];
    var replaced = String(rawDsl || "").replace(
      /<v:mermaid(\b[^>]*)>([\s\S]*?)<\/v:mermaid>/gi,
      function (_, attrStr, body) {
        var idx = mmdBlocks.length;
        var nodes = [];
        var scenes = [];
        var beats = [];
        var raw = body;

        // 1. Extract <v:node ...>...</v:node> and self-closing <v:node ... />
        raw = raw.replace(
          /<v:node(\b[^>]*?)(?:\/>|>([\s\S]*?)<\/v:node>)/gi,
          function (__n, nAttr, nBody) {
            var a = parseTagAttrs(nAttr);
            var title = a.title || a["for"] || "";
            var summary = a.summary || a.subtitle || "";
            var badge = a.badge || "";
            var estW = Math.round(Math.max(
              visualLen(title) * 8.2 + (badge ? visualLen(badge) * 6.5 + 34 : 26) + 22,
              visualLen(summary) * 6.8 + 30
            ));
            var w = parseInt(a.w || "", 10) || Math.min(238, Math.max(174, estW));
            var h = parseInt(a.h || "", 10) || (summary ? 64 : 46);
            nodes.push({
              id: a["for"] || a.node || "",
              title: title,
              summary: summary,
              badge: badge,
              tone: a.tone || "default",
              w: w,
              h: h,
              detailHtml: (nBody || "").trim()
            });
            return "";
          }
        );

        // 2. Extract <v:scene ... /> or <v:scene ...></v:scene>
        raw = raw.replace(
          /<v:scene(\b[^>]*?)(?:\/>|>[\s\S]*?<\/v:scene>)/gi,
          function (__sc, scAttr) {
            var a = parseTagAttrs(scAttr);
            scenes.push({
              label: a.label || "보기",
              focus: splitCsv(a.focus)
            });
            return "";
          }
        );

        // 3. Extract <v:beat ...>...</v:beat>
        raw = raw.replace(
          /<v:beat(\b[^>]*?)(?:\/>|>([\s\S]*?)<\/v:beat>)/gi,
          function (__bt, btAttr, btBody) {
            var a = parseTagAttrs(btAttr);
            beats.push({
              focus: splitCsv(a.focus),
              title: a.title || "",
              badge: a.badge || "",
              tone: a.tone || "blue",
              bodyHtml: (btBody || "").trim()
            });
            return "";
          }
        );

        mmdBlocks.push({
          attrs: parseTagAttrs(attrStr),
          source: dedent(raw),
          nodes: nodes,
          scenes: scenes,
          beats: beats
        });
        return '<v:mermaid' + attrStr + ' data-wsv-mmd-idx="' + idx + '"></v:mermaid>';
      }
    );

    var termBodies = [];
    return {
      html: expandSelfClosing(extractTermBodies(replaced, termBodies)),
      mmdBlocks: mmdBlocks,
      termBodies: termBodies
    };
  }

  var DANGEROUS_TAGS = new Set("script iframe object embed style link form base meta template foreignobject".split(" "));
  var SAFE_TAGS = new Set("a abbr b blockquote br button caption code col colgroup dd del details div dl dt em figcaption figure h1 h2 h3 h4 h5 h6 hr i img kbd li mark ol p pre s samp small span strong sub summary sup table tbody td th thead time tr u ul var".split(" "));
  var SVG_SAFE_TAGS = new Set("svg g path circle ellipse rect line polyline polygon text tspan defs marker".split(" "));
  var SVG_SAFE_ATTRS = /^(?:viewbox|width|height|d|cx|cy|r|rx|ry|x|y|x1|x2|y1|y2|dx|dy|points|fill|fill-opacity|stroke|stroke-width|stroke-dasharray|stroke-linecap|stroke-linejoin|stroke-opacity|opacity|font-size|font-family|font-weight|text-anchor|transform|aria-hidden|role)$/;
  var TONE_ALIASES = { danger: "red", accent: "blue", ok: "green", warn: "amber" };
  var VALID_TONES = { default: true, blue: true, amber: true, green: true, purple: true, red: true, muted: true };
  var EMBED_BLOCK_TAGS = new Set("v:deep v:mermaid v:compare v:split v:grid v:figure v:callout v:card v:tabs v:steps v:stack v:row v:drawer v:when v:metric".split(" "));
  var HOVER_OPEN_MS = 100;
  var HOVER_CLOSE_MS = 200;
  var TERM_NARROW_PX = 360;
  var currentViewportTop = (typeof global.__wbViewportTop === "number" && isFinite(global.__wbViewportTop)) ? global.__wbViewportTop : null;

  function normalizeTone(tone, fallback) {
    var t = String(tone || "").trim().toLowerCase();
    if (Object.prototype.hasOwnProperty.call(TONE_ALIASES, t)) t = TONE_ALIASES[t];
    if (VALID_TONES[t]) return t;
    return fallback || "default";
  }
  function safeURL(value) {
    var normalized = String(value).replace(/[\u0000-\u0020\u007f-\u009f]/g, "");
    var scheme = /^([a-z][a-z0-9+.-]*):/i.exec(normalized);
    return !scheme || /^(?:https?|mailto|tel)$/i.test(scheme[1]);
  }
  function validChip(el) {
    if (!el || !el.classList || !el.classList.contains("wbref") || !/^(A|SPAN)$/.test(el.tagName)) return false;
    if (!/^(?:q|p|topic|e)$/.test(el.getAttribute("data-kind") || "")) return false;
    if (el.children.length !== 2 || !el.children[0].matches("span.wbref-ico") || !el.children[1].matches("span.wbref-lbl")) return false;
    if (!el.children[0].querySelector("svg") || el.children[1].querySelector("*")) return false;
    if (el.tagName === "SPAN") return el.getAttribute("data-missing") === "true" && !el.hasAttribute("href");
    return /^#(?:item-[1-9]\d*|p[1-9]\d*|topic-(?:[a-f0-9]{2})+|e[1-9]\d*)$/.test(el.getAttribute("href") || "") &&
      el.getAttribute("data-wb-nav") === (el.getAttribute("href") || "").slice(1) && /^topic-(?:[a-f0-9]{2})+$/.test(el.getAttribute("data-wb-topic") || "");
  }
  function isChipEvent(ev) { return !!(ev.target && ev.target.closest && ev.target.closest(".wbref")); }
  function diagramType(source) {
    var header = String(source).replace(/^\s*%%[^\n]*(?:\n|$)/gm, "").trim();
    return (header.match(/^([\w-]+)/) || ["", ""])[1].toLowerCase();
  }
  function isFlowDiagram(source) { return /^(?:flowchart|graph)$/.test(diagramType(source)); }
  function declaredFlowIds(source) {
    var ids = new Set();
    if (!isFlowDiagram(source)) return ids;
    // Consume endpoint/edge pairs. Scanning every word around a dash mistakes
    // Mermaid's text edge labels for declarations and fabricates stray nodes.
    function node(text) {
      var id = /^[\p{L}\p{N}_]+(?:-(?![-.>])[\p{L}\p{N}_]+)*/u.exec(text);
      if (!id) return null;
      var at = id[0].length;
      while (/\s/.test(text.charAt(at)) && at < text.length) at++;
      var opens = { "[": "]", "(": ")", "{": "}" }, stack = [], quote = "";
      if (opens[text.charAt(at)]) {
        stack.push(opens[text.charAt(at++)]);
        while (at < text.length && stack.length) {
          var ch = text.charAt(at++);
          if (quote) {
            if (ch === "\\") at++;
            else if (ch === quote) quote = "";
          } else if (ch === '"' || ch === "'") quote = ch;
          else if (opens[ch]) stack.push(opens[ch]);
          else if (ch === stack[stack.length - 1]) stack.pop();
        }
      }
      var cls = /^:::[\w-]+/.exec(text.slice(at));
      if (cls) at += cls[0].length;
      return { id: id[0], length: at };
    }
    function edge(text) {
      var simple = /^(?:<?(?:-{2,}[>ox]|={2,}>|-\.-[>]?|[-=]{3,})|[ox]-{2,}[>ox]?)/.exec(text);
      var labeled = simple || /^(?:--(?![-=>ox])[\s\S]*?--[>ox]?|==(?![=>])[\s\S]*?==>?|-\.(?!-)[\s\S]*?\.->?)/.exec(text);
      if (!labeled) return 0;
      var at = labeled[0].length, pipe = /^\s*\|[^|]*\|/.exec(text.slice(at));
      return at + (pipe ? pipe[0].length : 0);
    }
    String(source).split("\n").forEach(function (line) {
      line = line.replace(/%%.*$/, "").trim();
      line = line.replace(/^(?:flowchart|graph)\s+(?:TB|TD|BT|RL|LR)\b/i, "").trim();
      if (/^(?:click|style|classDef|class|linkStyle|direction|end)\b/i.test(line)) return;
      var sub = /^subgraph\s+([^\s\[;]+)/i.exec(line);
      if (sub) { ids.add(sub[1]); return; }
      while (line) {
        line = line.replace(/^\s*;\s*/, "").trim();
        var n = node(line);
        if (!n) break;
        ids.add(n.id);
        line = line.slice(n.length).trim();
        if (line.charAt(0) === "&") line = line.slice(1).trim();
        else if (line.charAt(0) !== ";") {
          var length = edge(line);
          if (!length) break;
          line = line.slice(length).trim();
        }
      }
    });
    return ids;
  }

  function prepareMermaidSource(source, nodes) {
    if (!isFlowDiagram(source)) return source;
    var out = source;
    var padX = 56;
    var padY = 26;
    var extraDefs = [];

    nodes.forEach(function (n) {
      if (!n.id || !declaredFlowIds(source).has(n.id)) return;
      var innerW = Math.max(48, n.w - padX);
      var innerH = Math.max(20, n.h - padY);
      var marker = "<span data-wsv-node='" + n.id + "' style='display:inline-block;width:" + innerW + "px;height:" + innerH + "px;'></span>";
      // Append clean node definition override so Mermaid Dagre reserves exact tile geometry
      extraDefs.push("  " + n.id + '["' + marker + '"]');
    });

    if (extraDefs.length) {
      out = out + "\n" + extraDefs.join("\n");
    }
    return out;
  }

  // These adapters preserve Mermaid's native notation and authored IDs.
  function findNodeHost(svg, nodeId, type) {
    if (!svg || !nodeId) return null;
    var all = svg.querySelectorAll("[id], [data-id], rect[name]");
    for (var i = 0; i < all.length; i++) {
      var el = all[i], id = el.id || "", data = el.getAttribute("data-id"), name = el.getAttribute("name");
      // The vendored build scopes IDs with the current render ID. Strip only
      // that known prefix, so authored IDs cannot match unrelated suffixes.
      if (svg.id && id.indexOf(svg.id + "-") === 0) id = id.slice(svg.id.length + 1);
      if (/^(?:flowchart|graph)$/.test(type) && el.matches("g.node, g.cluster") &&
          (data === nodeId || new RegExp("^flowchart-" + escapeRegExp(nodeId) + "-\\d+$").test(id) || id === nodeId)) return el;
      if (type === "statediagram-v2" && el.tagName.toLowerCase() === "g" &&
          new RegExp("^(?:state-)?" + escapeRegExp(nodeId) + "(?:-\\d+)?$").test(id)) return el;
      if (type === "classdiagram" && el.tagName.toLowerCase() === "g" &&
          new RegExp("^classId-" + escapeRegExp(nodeId) + "-\\d+$").test(id)) return el;
      if (type === "erdiagram" && el.tagName.toLowerCase() === "g" &&
          new RegExp("^entity-" + escapeRegExp(nodeId) + "(?:-\\d+)?$").test(id)) return el;
      if (type === "sequencediagram" && name === nodeId && el.matches("rect.actor")) return el;
      if (type === "gantt" && id === nodeId && el.matches("rect.task")) return el;
    }
    return null;
  }

  function parseEdgeEndpoints(dataId, knownIds) {
    // Mermaid 11 emits data-id="L_<FROM>_<TO>_<idx>"
    var m = /^L_(.+)_\d+$/.exec(String(dataId || ""));
    if (!m) return null;
    var body = m[1];
    // Match against known node IDs (longest first) for unambiguous underscore handling
    var sorted = knownIds.slice().sort(function (a, b) { return b.length - a.length; });
    for (var i = 0; i < sorted.length; i++) {
      var from = sorted[i];
      if (body.indexOf(from + "_") === 0) {
        var rest = body.slice(from.length + 1);
        if (knownIds.indexOf(rest) !== -1) return { from: from, to: rest };
      }
    }
    var parts = body.split("_");
    if (parts.length === 2) return { from: parts[0], to: parts[1] };
    return null;
  }


  var zoomState = { overlay: null, scaler: null, label: null, title: null, scale: 1 };

  function ensureZoomOverlay() {
    if (zoomState.overlay) return zoomState;
    var overlay = doc.createElement("div");
    overlay.className = "wsv-zoom-overlay";
    overlay.hidden = true;
    overlay.setAttribute("role", "dialog");
    overlay.setAttribute("aria-modal", "true");
    overlay.innerHTML =
      '<div class="wsv-zoom-dialog">' +
        '<div class="wsv-zoom-bar">' +
          '<span class="wsv-zoom-title">다이어그램 확대 보기</span>' +
          '<div class="wsv-zoom-controls">' +
            '<button type="button" class="wsv-zoom-btn" data-zoom="out">−</button>' +
            '<span class="wsv-zoom-btn" data-zoom="pct" style="cursor:default">100%</span>' +
            '<button type="button" class="wsv-zoom-btn" data-zoom="in">+</button>' +
            '<button type="button" class="wsv-zoom-btn" data-zoom="reset">맞춤</button>' +
            '<button type="button" class="wsv-zoom-btn" data-zoom="close">✕ 닫기</button>' +
          "</div>" +
        "</div>" +
        '<div class="wsv-zoom-canvas"><div class="wsv-zoom-scaler"></div></div>' +
      "</div>";
    doc.body.appendChild(overlay);
    zoomState.overlay = overlay;
    zoomState.scaler = overlay.querySelector(".wsv-zoom-scaler");
    zoomState.label = overlay.querySelector('[data-zoom="pct"]');
    zoomState.title = overlay.querySelector(".wsv-zoom-title");

    function applyScale() {
      zoomState.scaler.style.transform = "scale(" + zoomState.scale + ")";
      zoomState.label.textContent = Math.round(zoomState.scale * 100) + "%";
    }
    function close() { overlay.hidden = true; zoomState.scaler.innerHTML = ""; }

    overlay.addEventListener("click", function (ev) {
      if (ev.target === overlay) { close(); return; }
      var btn = ev.target.closest("[data-zoom]");
      if (!btn) return;
      var act = btn.getAttribute("data-zoom");
      if (act === "close") close();
      else if (act === "in") { zoomState.scale = Math.min(2.4, +(zoomState.scale + 0.2).toFixed(2)); applyScale(); }
      else if (act === "out") { zoomState.scale = Math.max(0.5, +(zoomState.scale - 0.2).toFixed(2)); applyScale(); }
      else if (act === "reset") { zoomState.scale = 1; applyScale(); }
    });
    doc.addEventListener("keydown", function (ev) { if (ev.key === "Escape" && !overlay.hidden) close(); });
    zoomState.applyScale = applyScale;
    return zoomState;
  }

  function openZoomPreview(worldEl, w, h, titleText) {
    var z = ensureZoomOverlay();
    z.title.textContent = titleText || "2D 다이어그램 정적 확대 보기";
    var clone = worldEl.cloneNode(true);
    clone.style.position = "relative";
    clone.style.transform = "none";
    clone.style.pointerEvents = "none";
    clone.style.width = Math.round(w) + "px";
    clone.style.height = Math.round(h) + "px";
    z.scaler.innerHTML = "";
    z.scaler.appendChild(clone);
    z.scale = 1.1;
    z.applyScale();
    z.overlay.hidden = false;
  }


  function createView(rawDsl, mountTarget) {
    var prep = preprocessDsl(rawDsl);
    var parsed = new DOMParser().parseFromString(prep.html, "text/html");
    var srcRoot = parsed.body.querySelector("ws\\:view") || parsed.body.firstElementChild;
    if (!srcRoot) return null;

    var state = parseStateSpec(srcRoot.getAttribute("state"));
    var watchers = [];
    var popovers = [];
    var mermaidControllers = [];
    var articleControllers = [];
    var articleStack = [];
    var stepStack = [];
    var svgContextDepth = 0;
    var hasTerms = false;
    var cleanups = [];

    var viewEl = doc.createElement("div");
    viewEl.className = "wsv-view";

    function toneClass(tone, fallback) {
      return "wsv-tone-" + normalizeTone(tone, fallback || "default");
    }

    function hydrateViewMath(target) {
      if (global.WsMath && typeof global.WsMath.render === "function") {
        global.WsMath.render(target || viewEl);
      }
    }

    // ---- Shared <v:term> Hover/Pin Popover & Narrow Inline Card Controller ----
    var termPopoverEl = null;
    var termHoverOpenTimer = null;
    var termHoverCloseTimer = null;
    var termState = { anchorEl: null, pinned: false };

    function clearTermTimers() {
      if (termHoverOpenTimer) { global.clearTimeout(termHoverOpenTimer); termHoverOpenTimer = null; }
      if (termHoverCloseTimer) { global.clearTimeout(termHoverCloseTimer); termHoverCloseTimer = null; }
    }

    function isTermNarrow() {
      var w = viewEl.clientWidth || (viewEl.getBoundingClientRect ? viewEl.getBoundingClientRect().width : 0);
      return w > 0 && w <= TERM_NARROW_PX;
    }

    function buildTermCardContent(termData, pinned, isInline) {
      var frag = doc.createDocumentFragment();
      var head = doc.createElement("div");
      head.className = "wsv-term-pop-head";

      var titleRow = doc.createElement("span");
      titleRow.className = "wsv-term-pop-title-row";
      var dot = doc.createElement("i");
      dot.className = "wsv-term-pop-dot";
      dot.setAttribute("aria-hidden", "true");
      var titleEl = doc.createElement("span");
      titleEl.className = "wsv-term-pop-title";
      titleEl.textContent = termData.title;
      titleRow.appendChild(dot);
      titleRow.appendChild(titleEl);
      if (termData.tag) {
        var tagEl = doc.createElement("span");
        tagEl.className = "wsv-term-pop-tag";
        tagEl.textContent = termData.tag;
        titleRow.appendChild(tagEl);
      }
      head.appendChild(titleRow);

      var actions = doc.createElement("div");
      actions.className = "wsv-term-pop-actions";
      if (pinned && !isInline) {
        var pinPill = doc.createElement("span");
        pinPill.className = "wsv-term-pin-pill";
        pinPill.textContent = viewT("js.wb.view.term.pinned");
        actions.appendChild(pinPill);
      }
      var closeBtn = doc.createElement("button");
      closeBtn.type = "button";
      closeBtn.className = "wsv-term-pop-close";
      closeBtn.setAttribute("data-term-close", "true");
      closeBtn.textContent = viewT("js.wb.view.term.close");
      actions.appendChild(closeBtn);
      head.appendChild(actions);
      frag.appendChild(head);

      if (termData.formula) {
        var mathEl = doc.createElement("div");
        mathEl.className = "wsv-math-compact ws-math ws-math-block";
        mathEl.setAttribute("data-ws-math", "block");
        mathEl.textContent = termData.formula;
        frag.appendChild(mathEl);
      }

      var bodyClone = termData.bodyTemplate.cloneNode(true);
      var miniSvg = bodyClone.querySelector("svg");
      if (miniSvg) {
        var svgParent = miniSvg.parentNode;
        svgParent.removeChild(miniSvg);
        if (svgParent && svgParent !== bodyClone && svgParent.tagName === "P" && !svgParent.textContent.trim() && !svgParent.children.length && svgParent.parentNode) {
          svgParent.parentNode.removeChild(svgParent);
        }
        var grid = doc.createElement("div");
        grid.className = "wsv-term-pop-grid";
        var defBox = doc.createElement("div");
        defBox.className = "wsv-term-pop-def";
        while (bodyClone.firstChild) defBox.appendChild(bodyClone.firstChild);
        var svgWrap = doc.createElement("div");
        svgWrap.className = "wsv-term-mini-svg";
        svgWrap.appendChild(miniSvg);
        grid.appendChild(defBox);
        grid.appendChild(svgWrap);
        frag.appendChild(grid);
      } else if (bodyClone.childNodes.length) {
        var defOnly = doc.createElement("div");
        defOnly.className = "wsv-term-pop-def";
        while (bodyClone.firstChild) defOnly.appendChild(bodyClone.firstChild);
        frag.appendChild(defOnly);
      }

      if (!isInline) {
        var hint = doc.createElement("div");
        hint.className = "wsv-term-pop-hint";
        hint.textContent = pinned ? viewT("js.wb.view.term.hint.pinned") : viewT("js.wb.view.term.hint.hover");
        frag.appendChild(hint);
      }
      return frag;
    }

    function closeTermPopover() {
      clearTermTimers();
      termState.anchorEl = null;
      termState.pinned = false;
      Array.prototype.forEach.call(viewEl.querySelectorAll(".wsv-term-chip"), function (c) {
        c.setAttribute("data-open", "false");
        c.setAttribute("data-pinned", "false");
        c.setAttribute("aria-expanded", "false");
      });
      Array.prototype.forEach.call(viewEl.querySelectorAll(".wsv-term-inline-card"), function (card) {
        if (card.parentNode) card.parentNode.removeChild(card);
      });
      if (termPopoverEl) {
        termPopoverEl.setAttribute("data-visible", "false");
        termPopoverEl.hidden = true;
      }
    }

    function positionTermPopover(chipEl) {
      if (!termPopoverEl || termPopoverEl.hidden || !chipEl) return;
      var hostRect = viewEl.getBoundingClientRect();
      var chipRect = chipEl.getBoundingClientRect();
      var hostW = viewEl.clientWidth || hostRect.width || 370;
      var popW = Math.min(370, Math.max(240, hostW - 16));
      termPopoverEl.style.width = Math.round(popW) + "px";

      var left = chipRect.left - hostRect.left + chipRect.width / 2 - popW / 2;
      left = Math.max(4, Math.min(Math.max(4, hostW - popW - 4), left));

      var popH = termPopoverEl.offsetHeight || 120;
      var top = chipRect.bottom - hostRect.top + 6;
      var vpBottom = Math.min(hostRect.bottom, global.innerHeight || hostRect.bottom);
      if ((chipRect.bottom + 6 + popH > vpBottom) && (chipRect.top - hostRect.top > popH + 10)) {
        top = chipRect.top - hostRect.top - popH - 6;
      }
      termPopoverEl.style.left = Math.round(left) + "px";
      termPopoverEl.style.top = Math.round(Math.max(4, top)) + "px";
    }

    function openTermForChip(chipEl, pinned) {
      var termData = chipEl && chipEl.__wsvTermData;
      if (!termData) return;
      clearTermTimers();
      termState.anchorEl = chipEl;
      termState.pinned = !!pinned;

      Array.prototype.forEach.call(viewEl.querySelectorAll(".wsv-term-chip"), function (c) {
        var match = c === chipEl;
        c.setAttribute("data-open", match ? "true" : "false");
        c.setAttribute("data-pinned", match && termState.pinned ? "true" : "false");
        c.setAttribute("aria-expanded", match ? "true" : "false");
      });
      Array.prototype.forEach.call(viewEl.querySelectorAll(".wsv-term-inline-card"), function (card) {
        if (card.parentNode) card.parentNode.removeChild(card);
      });

      if (isTermNarrow()) {
        if (termPopoverEl) {
          termPopoverEl.setAttribute("data-visible", "false");
          termPopoverEl.hidden = true;
        }
        var inlineCard = doc.createElement("div");
        inlineCard.className = "wsv-term-inline-card " + toneClass(termData.tone, "blue");
        inlineCard.setAttribute("role", "region");
        inlineCard.setAttribute("aria-label", termData.title || viewT("js.wb.view.term.dialog"));
        inlineCard.appendChild(buildTermCardContent(termData, true, true));

        var liHost = chipEl.closest && chipEl.closest("li");
        if (liHost) {
          liHost.appendChild(inlineCard);
        } else {
          var pHost = chipEl.closest && chipEl.closest("p");
          if (pHost && pHost.parentNode) {
            pHost.parentNode.insertBefore(inlineCard, pHost.nextSibling);
          } else {
            var blkHost = (chipEl.closest && chipEl.closest(".wsv-beat-block, .wsv-beat-prose-box")) || chipEl.parentElement;
            if (blkHost) blkHost.appendChild(inlineCard);
          }
        }
        hydrateViewMath(inlineCard);
        return;
      }

      if (!termPopoverEl) return;
      termPopoverEl.className = "wsv-term-popover " + toneClass(termData.tone, "blue");
      termPopoverEl.innerHTML = "";
      termPopoverEl.appendChild(buildTermCardContent(termData, termState.pinned, false));
      termPopoverEl.setAttribute("data-visible", "false");
      termPopoverEl.hidden = false;
      hydrateViewMath(termPopoverEl);
      positionTermPopover(chipEl);

      requestAnimationFrame(function () {
        if (termPopoverEl && !termPopoverEl.hidden && termState.anchorEl === chipEl) {
          positionTermPopover(chipEl);
          termPopoverEl.setAttribute("data-visible", "true");
        }
      });
    }

    function scheduleTermHoverClose() {
      if (termState.pinned) return;
      if (termHoverOpenTimer) { global.clearTimeout(termHoverOpenTimer); termHoverOpenTimer = null; }
      if (termHoverCloseTimer) global.clearTimeout(termHoverCloseTimer);
      termHoverCloseTimer = global.setTimeout(function () {
        termHoverCloseTimer = null;
        if (!termState.pinned) closeTermPopover();
      }, HOVER_CLOSE_MS);
    }

    function attachTermInteractions() {
      if (!hasTerms || termPopoverEl) return;
      termPopoverEl = doc.createElement("div");
      termPopoverEl.className = "wsv-term-popover";
      termPopoverEl.setAttribute("role", "dialog");
      termPopoverEl.setAttribute("aria-label", viewT("js.wb.view.term.dialog"));
      termPopoverEl.hidden = true;
      viewEl.appendChild(termPopoverEl);

      termPopoverEl.addEventListener("mouseenter", function () {
        if (termHoverCloseTimer) { global.clearTimeout(termHoverCloseTimer); termHoverCloseTimer = null; }
      });
      termPopoverEl.addEventListener("mouseleave", function () {
        scheduleTermHoverClose();
      });
      termPopoverEl.addEventListener("click", function (ev) {
        if (ev.target && ev.target.closest && ev.target.closest("[data-term-close]")) {
          ev.stopPropagation();
          closeTermPopover();
          return;
        }
        ev.stopPropagation();
      });

      viewEl.addEventListener("mouseover", function (ev) {
        if (isTermNarrow()) return;
        var chip = ev.target && ev.target.closest && ev.target.closest(".wsv-term-chip");
        if (!chip || !viewEl.contains(chip)) return;
        if (termHoverCloseTimer) { global.clearTimeout(termHoverCloseTimer); termHoverCloseTimer = null; }
        if (termState.pinned && termState.anchorEl !== chip) return;
        if (termState.anchorEl === chip) return;
        if (termHoverOpenTimer) global.clearTimeout(termHoverOpenTimer);
        termHoverOpenTimer = global.setTimeout(function () {
          termHoverOpenTimer = null;
          if (chip.isConnected && !isTermNarrow()) openTermForChip(chip, false);
        }, HOVER_OPEN_MS);
      });

      viewEl.addEventListener("mouseout", function (ev) {
        if (isTermNarrow()) return;
        var chip = ev.target && ev.target.closest && ev.target.closest(".wsv-term-chip");
        if (!chip || !viewEl.contains(chip)) return;
        var toEl = ev.relatedTarget;
        if (toEl && (chip.contains(toEl) || (termPopoverEl && termPopoverEl.contains(toEl)))) return;
        scheduleTermHoverClose();
      });

      viewEl.addEventListener("click", function (ev) {
        if (ev.target && ev.target.closest && ev.target.closest("[data-term-close]")) {
          ev.stopPropagation();
          closeTermPopover();
          return;
        }
        var chip = ev.target && ev.target.closest && ev.target.closest(".wsv-term-chip");
        if (!chip || !viewEl.contains(chip)) return;
        ev.stopPropagation();
        clearTermTimers();
        var sameChip = termState.anchorEl === chip;
        if (isTermNarrow()) {
          if (sameChip) closeTermPopover();
          else openTermForChip(chip, true);
          return;
        }
        if (sameChip && termState.pinned) {
          closeTermPopover();
        } else {
          openTermForChip(chip, true);
        }
      });

      if (typeof ResizeObserver !== "undefined") {
        var lastNarrow = isTermNarrow();
        var termRo = new ResizeObserver(function () {
          var nowNarrow = isTermNarrow();
          if (termState.anchorEl) {
            if (nowNarrow !== lastNarrow) closeTermPopover();
            else if (!nowNarrow && termPopoverEl && !termPopoverEl.hidden) positionTermPopover(termState.anchorEl);
          }
          lastNarrow = nowNarrow;
        });
        termRo.observe(viewEl);
        cleanups.push(function () { termRo.disconnect(); });
      }
      cleanups.push(clearTermTimers);
    }

    function applyAction(el) {
      var changed = false;
      var wsSet = el.getAttribute("data-ws-set");
      var wsToggle = el.getAttribute("data-ws-toggle");
      if (wsSet) {
        var pairs = parseStateSpec(wsSet);
        Object.keys(pairs).forEach(function (k) {
          if (state[k] !== pairs[k]) { state[k] = pairs[k]; changed = true; }
        });
      }
      if (wsToggle) {
        var t = wsToggle.trim();
        var eq = t.indexOf("=");
        if (eq < 0) { state[t] = state[t] ? "" : "true"; changed = true; }
        else {
          var tk = t.slice(0, eq).trim(), tv = stripQuotes(t.slice(eq + 1).trim());
          state[tk] = state[tk] === tv ? "" : tv;
          changed = true;
        }
      }
      if (changed) sync();
    }

    function bindInteractiveAttrs(srcEl, outEl) {
      var wsSet = srcEl.getAttribute("ws-set");
      var wsToggle = srcEl.getAttribute("ws-toggle");
      var activeWhen = srcEl.getAttribute("active-when");
      if (wsSet) outEl.setAttribute("data-ws-set", wsSet);
      if (wsToggle) outEl.setAttribute("data-ws-toggle", wsToggle);

      var hasAction = !!(wsSet || wsToggle);
      if (hasAction) {
        if (outEl.tagName !== "BUTTON") {
          outEl.setAttribute("role", "button");
          outEl.setAttribute("tabindex", "0");
          outEl.addEventListener("keydown", function (ev) {
            if (isChipEvent(ev)) return;
            if (ev.key === "Enter" || ev.key === " ") { ev.preventDefault(); applyAction(outEl); }
          });
        }
        outEl.addEventListener("click", function (ev) { if (isChipEvent(ev)) return; ev.stopPropagation(); applyAction(outEl); });
      }
      if (activeWhen || wsSet || wsToggle) {
        watchers.push(function () {
          var isAct = false;
          if (activeWhen) isAct = evalExpr(activeWhen, state);
          else if (wsToggle) {
            var t = wsToggle.trim(), eq = t.indexOf("=");
            isAct = eq < 0 ? !!state[t] : state[t.slice(0, eq).trim()] === stripQuotes(t.slice(eq + 1).trim());
          } else if (wsSet) {
            var pairs = parseStateSpec(wsSet), keys = Object.keys(pairs);
            isAct = keys.length > 0 && keys.every(function (k) { return String(state[k] || "") === pairs[k]; });
          }
          outEl.setAttribute("data-ws-active", isAct ? "true" : "false");
          if (outEl.tagName === "BUTTON" || outEl.getAttribute("role") === "button") {
            outEl.setAttribute("aria-pressed", isAct ? "true" : "false");
          }
        });
      }
      return hasAction;
    }

    function positionPopover(entry) {
      var pop = entry.el;
      if (pop.hidden) return;
      var anchor = entry.anchorEl;
      if (!anchor || (anchor.offsetWidth === 0 && anchor.offsetHeight === 0)) {
        pop.setAttribute("data-ws-open", "false");
        pop.hidden = true;
        return;
      }
      var frame = viewEl.closest(".wsv-panel-frame") || viewEl;
      var fr = frame.getBoundingClientRect();
      var bound = {
        left: Math.max(0, fr.left), top: Math.max(0, fr.top),
        right: Math.min(global.innerWidth, fr.right), bottom: Math.min(global.innerHeight, fr.bottom)
      };
      var vr = viewEl.getBoundingClientRect(), ar = anchor.getBoundingClientRect();
      var gap = 6, margin = 8;
      var popW = pop.offsetWidth || 240, popH = pop.offsetHeight || 120;
      var spaceBelow = bound.bottom - ar.bottom - gap - margin;
      var spaceAbove = ar.top - bound.top - gap - margin;
      var placement = "bottom", topVp = ar.bottom + gap;
      var maxH = Math.max(110, Math.min(320, spaceBelow));
      if (spaceBelow < popH && spaceAbove > spaceBelow) {
        placement = "top";
        maxH = Math.max(110, Math.min(320, spaceAbove));
        topVp = Math.max(bound.top + margin, ar.top - gap - Math.min(popH, maxH));
      }
      var prefLeft = entry.align === "right" ? (ar.right - popW) : ar.left;
      var maxLeft = Math.max(bound.left + margin, bound.right - margin - popW);
      var leftVp = Math.min(Math.max(prefLeft, bound.left + margin), maxLeft);
      pop.setAttribute("data-placement", placement);
      pop.style.left = Math.round(leftVp - vr.left) + "px";
      pop.style.top = Math.round(topVp - vr.top) + "px";
      pop.style.maxHeight = Math.round(maxH) + "px";
    }

    function compileChildren(srcParent, destParent) {
      var prevOut = null;
      Array.prototype.forEach.call(srcParent.childNodes, function (child) {
        if (child.nodeType === 3) {
          if (child.textContent && child.textContent.trim()) destParent.appendChild(doc.createTextNode(child.textContent));
          else if (child.textContent && destParent.childNodes.length) destParent.appendChild(doc.createTextNode(" "));
          return;
        }
        if (child.nodeType !== 1) return;
        var built = compileElement(child, prevOut);
        if (built && !built.__wsvPortaled) { destParent.appendChild(built); prevOut = built; }
      });
    }

    function compileHtmlFragment(htmlStr, destEl) {
      var protectedHtml = extractTermBodies(htmlStr, prep.termBodies);
      var frag = new DOMParser().parseFromString(expandSelfClosing(protectedHtml), "text/html");
      compileChildren(frag.body, destEl);
    }

    function nextElementSkippingWs(nodes, startIdx) {
      for (var j = startIdx; j < nodes.length; j++) {
        var n = nodes[j];
        if (n.nodeType === 3) {
          if (n.textContent && n.textContent.trim()) return -1;
          continue;
        }
        if (n.nodeType === 1) return j;
      }
      return -1;
    }

    function compileEditorialChildren(srcParent, destParent, useProseBox) {
      var nodes = Array.prototype.slice.call(srcParent.childNodes);
      var proseBox = null;
      var prevOut = null;

      function targetProse() {
        if (!useProseBox) return destParent;
        if (!proseBox) {
          proseBox = doc.createElement("div");
          proseBox.className = "wsv-beat-prose-box";
          destParent.appendChild(proseBox);
        }
        return proseBox;
      }

      for (var i = 0; i < nodes.length; i++) {
        var child = nodes[i];
        if (child.nodeType === 3) {
          if (child.textContent && child.textContent.trim()) {
            targetProse().appendChild(doc.createTextNode(child.textContent));
          }
          continue;
        }
        if (child.nodeType !== 1) continue;
        var childTag = child.tagName.toLowerCase();

        if (childTag === "v:lead") {
          var leadEl = compileElement(child, prevOut);
          var nextIdx = nextElementSkippingWs(nodes, i + 1);
          if (nextIdx !== -1) {
            var nextTag = nodes[nextIdx].tagName.toLowerCase();
            if (nextTag === "ul" || nextTag === "ol") {
              var listEl = compileElement(nodes[nextIdx], leadEl);
              if (listEl && listEl.tagName === "UL") listEl.classList.add("wsv-scannable-list");
              var blk = doc.createElement("div");
              blk.className = "wsv-beat-block";
              if (leadEl && !leadEl.__wsvPortaled) blk.appendChild(leadEl);
              if (listEl && !listEl.__wsvPortaled) blk.appendChild(listEl);
              targetProse().appendChild(blk);
              prevOut = blk;
              i = nextIdx;
              continue;
            }
          }
          if (leadEl && !leadEl.__wsvPortaled) {
            targetProse().appendChild(leadEl);
            prevOut = leadEl;
          }
          continue;
        }

        if (useProseBox && EMBED_BLOCK_TAGS.has(childTag)) {
          proseBox = null;
          var embedEl = compileElement(child, prevOut);
          if (embedEl && !embedEl.__wsvPortaled) {
            destParent.appendChild(embedEl);
            prevOut = embedEl;
          }
          continue;
        }

        var built = compileElement(child, prevOut);
        if (built && !built.__wsvPortaled) {
          if (built.tagName === "UL") built.classList.add("wsv-scannable-list");
          var host = useProseBox ? targetProse() : destParent;
          host.appendChild(built);
          prevOut = built;
        }
      }
    }

    function compileElement(el, prevSibling) {
      var tag = el.tagName.toLowerCase();

      if (tag === "v:article") {
        var art = doc.createElement("article");
        art.className = "wsv-art-root";
        art.setAttribute("data-depth", "standard");

        var bar = doc.createElement("div");
        bar.className = "wsv-depth-sticky";
        bar.setAttribute("role", "region");
        bar.setAttribute("aria-label", viewT("js.wb.view.depth.label"));
        bar.hidden = true;

        var barLeft = doc.createElement("div");
        barLeft.className = "wsv-depth-sticky-left";
        var badgeEl = doc.createElement("span");
        badgeEl.className = "wsv-depth-lock-badge";
        badgeEl.setAttribute("data-locked", "free");
        badgeEl.textContent = viewT("js.wb.view.depth.badge.free");
        var countEl = doc.createElement("span");
        countEl.className = "wsv-depth-count";
        barLeft.appendChild(badgeEl);
        barLeft.appendChild(countEl);
        bar.appendChild(barLeft);

        var seg = doc.createElement("div");
        seg.className = "wsv-depth-seg";
        seg.setAttribute("role", "group");
        seg.setAttribute("aria-label", viewT("js.wb.view.depth.label"));
        var segDefs = [
          { mode: "intuition", key: "js.wb.view.depth.intuition" },
          { mode: "standard", key: "js.wb.view.depth.standard" },
          { mode: "deep", key: "js.wb.view.depth.deep" }
        ];
        var segBtns = segDefs.map(function (def) {
          var b = doc.createElement("button");
          b.type = "button";
          b.className = "wsv-depth-btn";
          b.setAttribute("data-depth", def.mode);
          var act = def.mode === "standard";
          b.setAttribute("data-active", act ? "true" : "false");
          b.setAttribute("aria-pressed", act ? "true" : "false");
          b.textContent = viewT(def.key);
          seg.appendChild(b);
          return b;
        });
        bar.appendChild(seg);
        art.appendChild(bar);

        var eyebrow = el.getAttribute("eyebrow");
        var artTitle = el.getAttribute("title");
        var subtitle = el.getAttribute("subtitle");
        if (eyebrow || artTitle || subtitle) {
          var header = doc.createElement("header");
          header.className = "wsv-art-header";
          if (eyebrow) {
            var eb = doc.createElement("span");
            eb.className = "wsv-art-eyebrow";
            eb.textContent = eyebrow;
            header.appendChild(eb);
          }
          if (artTitle) {
            var h1 = doc.createElement("h1");
            h1.className = "wsv-art-h1";
            h1.textContent = artTitle;
            header.appendChild(h1);
          }
          if (subtitle) {
            var sub = doc.createElement("p");
            sub.className = "wsv-art-subtitle";
            sub.textContent = subtitle;
            header.appendChild(sub);
          }
          art.appendChild(header);
        }

        var artCtx = {
          root: art,
          bar: bar,
          rails: [],
          mode: "standard",
          stuckDy: 0,
          depthLockDisabled: el.getAttribute("depth-lock") === "false"
        };

        function docTop(node) {
          var y = 0;
          for (var cur = node; cur; cur = cur.offsetParent) {
            y += cur.offsetTop || 0;
            if (cur !== node) y += cur.clientTop || 0;
          }
          return y;
        }

        function updateSticky(vpTop) {
          if (bar.hidden || !art.isConnected) return;
          if (vpTop === null || vpTop === undefined || rootEl.hasAttribute("data-wb-max")) {
            artCtx.stuckDy = 0;
            bar.style.transform = "";
            bar.removeAttribute("data-stuck");
            return;
          }
          var barRect = bar.getBoundingClientRect();
          var artRect = art.getBoundingClientRect();
          if (!barRect.height && !artRect.height) return;
          // Use layout offsets instead of getBoundingClientRect() + window.scrollY
          // so a transient inner scrollTop (e.g. from opening/closing an inline
          // card before the host resizes the iframe) never skews barNaturalTop.
          var barNaturalTop = docTop(bar);
          var artBottom = docTop(art) + (artRect.height || art.offsetHeight || 0);
          var barH = bar.offsetHeight || barRect.height || 0;
          var maxTop = Math.max(barNaturalTop, artBottom - barH);
          var targetTop = Math.max(barNaturalTop, Math.min(vpTop, maxTop));
          var dy = Math.max(0, Math.round(targetTop - barNaturalTop));
          if (dy !== artCtx.stuckDy) {
            artCtx.stuckDy = dy;
            bar.style.transform = dy > 0 ? "translateY(" + dy + "px)" : "";
            bar.setAttribute("data-stuck", dy > 0 ? "true" : "false");
          }
        }
        artCtx.updateSticky = updateSticky;

        function syncDepthUi() {
          var openCount = 0;
          artCtx.rails.forEach(function (r) { if (r.open) openCount++; });
          if (artCtx.mode === "intuition") {
            badgeEl.textContent = viewT("js.wb.view.depth.badge.collapsed");
            badgeEl.setAttribute("data-locked", "collapsed");
          } else if (artCtx.mode === "deep") {
            badgeEl.textContent = viewT("js.wb.view.depth.badge.expanded");
            badgeEl.setAttribute("data-locked", "expanded");
          } else {
            badgeEl.textContent = viewT("js.wb.view.depth.badge.free");
            badgeEl.setAttribute("data-locked", "free");
          }
          countEl.textContent = viewT("js.wb.view.depth.count", openCount, artCtx.rails.length);
          segBtns.forEach(function (btn) {
            var active = btn.getAttribute("data-depth") === artCtx.mode;
            btn.setAttribute("data-active", active ? "true" : "false");
            btn.setAttribute("aria-pressed", active ? "true" : "false");
          });
          art.setAttribute("data-depth", artCtx.mode);
          artCtx.rails.forEach(function (r) {
            r.el.setAttribute("data-open", r.open ? "true" : "false");
            r.trigger.setAttribute("aria-expanded", r.open ? "true" : "false");
            if (r.open) hydrateViewMath(r.el);
          });
          updateSticky(currentViewportTop);
        }

        function applyGlobalDepth(mode) {
          artCtx.mode = mode;
          if (mode === "intuition") {
            artCtx.rails.forEach(function (r) { r.open = false; });
          } else if (mode === "deep") {
            artCtx.rails.forEach(function (r) { r.open = true; });
          } else {
            var anyOpen = artCtx.rails.some(function (r) { return r.open; });
            var allOpen = artCtx.rails.every(function (r) { return r.open; });
            if (!anyOpen || allOpen) {
              var hasInitial = artCtx.rails.some(function (r) { return r.initialOpen; });
              artCtx.rails.forEach(function (r, idx) {
                r.open = hasInitial ? r.initialOpen : (idx === 0);
              });
            }
          }
          syncDepthUi();
        }

        artCtx.toggleRail = function (railEntry) {
          railEntry.open = !railEntry.open;
          var count = artCtx.rails.filter(function (r) { return r.open; }).length;
          if (count === 0) artCtx.mode = "intuition";
          else if (count === artCtx.rails.length) artCtx.mode = "deep";
          else artCtx.mode = "standard";
          syncDepthUi();
        };

        segBtns.forEach(function (btn) {
          btn.addEventListener("click", function () {
            applyGlobalDepth(btn.getAttribute("data-depth"));
          });
        });

        var beatsStack = doc.createElement("div");
        beatsStack.className = "wsv-beats-stack";
        articleStack.push(artCtx);
        compileEditorialChildren(el, beatsStack, false);
        articleStack.pop();
        art.appendChild(beatsStack);

        if (artCtx.rails.length > 0 && !artCtx.depthLockDisabled) {
          bar.hidden = false;
          syncDepthUi();
          articleControllers.push(artCtx);
          if (typeof ResizeObserver !== "undefined") {
            var artRo = new ResizeObserver(function () { updateSticky(currentViewportTop); });
            artRo.observe(art);
            cleanups.push(function () { artRo.disconnect(); });
          }
        }
        return art;
      }

      if (tag === "v:beat") {
        var sec = doc.createElement("section");
        sec.className = "wsv-beat-section";
        var beatId = el.getAttribute("id");
        if (beatId && /^[a-zA-Z0-9_-]+$/.test(beatId)) sec.id = beatId;
        var bNum = el.getAttribute("num");
        var bTitle = el.getAttribute("title");
        if (bNum || bTitle) {
          var bHead = doc.createElement("div");
          bHead.className = "wsv-beat-head";
          if (bNum) {
            var nEl = doc.createElement("span");
            nEl.className = "wsv-beat-num";
            nEl.textContent = bNum;
            bHead.appendChild(nEl);
          }
          if (bTitle) {
            var tEl = doc.createElement("h2");
            tEl.className = "wsv-beat-title";
            tEl.textContent = bTitle;
            bHead.appendChild(tEl);
          }
          sec.appendChild(bHead);
        }
        compileEditorialChildren(el, sec, true);
        return sec;
      }

      if (tag === "v:lead") {
        var leadP = doc.createElement("p");
        leadP.className = "wsv-beat-lead";
        var tmpLead = doc.createElement("div");
        compileChildren(el, tmpLead);
        var leadChildren = Array.prototype.slice.call(tmpLead.childNodes);
        var meaningful = leadChildren.filter(function (n) {
          return n.nodeType !== 3 || (n.textContent && n.textContent.trim());
        });
        if (meaningful.length === 1 && meaningful[0].nodeType === 1 && meaningful[0].tagName === "P") {
          while (meaningful[0].firstChild) leadP.appendChild(meaningful[0].firstChild);
        } else {
          var pIdx = 0;
          leadChildren.forEach(function (n) {
            if (n.nodeType === 1 && n.tagName === "P") {
              if (pIdx > 0) leadP.appendChild(doc.createElement("br"));
              while (n.firstChild) leadP.appendChild(n.firstChild);
              pIdx++;
            } else {
              leadP.appendChild(n);
            }
          });
        }
        return leadP;
      }

      if (tag === "v:steps") {
        var stepsEl = doc.createElement("div");
        stepsEl.className = "wsv-steps wsv-beats-stack";
        stepStack.push({ count: 0 });
        compileChildren(el, stepsEl);
        stepStack.pop();
        return stepsEl;
      }

      if (tag === "v:step") {
        var stepCtx = stepStack.length ? stepStack[stepStack.length - 1] : null;
        if (stepCtx) stepCtx.count++;
        var sNum = el.getAttribute("num");
        if (!sNum && stepCtx) {
          sNum = stepCtx.count < 10 ? "0" + stepCtx.count : String(stepCtx.count);
        }
        var sTone = normalizeTone(el.getAttribute("tone"), "blue");
        var stepSec = doc.createElement("section");
        stepSec.className = "wsv-step wsv-beat-section " + toneClass(sTone, "blue");
        var stepId = el.getAttribute("id");
        if (stepId && /^[a-zA-Z0-9_-]+$/.test(stepId)) stepSec.id = stepId;
        var sTitle = el.getAttribute("title");
        if (sNum || sTitle) {
          var sHead = doc.createElement("div");
          sHead.className = "wsv-beat-head";
          if (sNum) {
            var snEl = doc.createElement("span");
            snEl.className = "wsv-beat-num";
            snEl.textContent = sNum;
            sHead.appendChild(snEl);
          }
          if (sTitle) {
            var stEl = doc.createElement("h2");
            stEl.className = "wsv-beat-title";
            stEl.textContent = sTitle;
            sHead.appendChild(stEl);
          }
          stepSec.appendChild(sHead);
        }
        compileEditorialChildren(el, stepSec, true);
        return stepSec;
      }

      if (tag === "v:em") {
        var emTone = normalizeTone(el.getAttribute("tone"), "blue");
        if (emTone === "default") emTone = "blue";
        var emSpan = doc.createElement("span");
        emSpan.className = "wsv-em wsv-em-" + emTone;
        compileChildren(el, emSpan);
        return emSpan;
      }

      if (tag === "v:term") {
        hasTerms = true;
        if (viewEl.isConnected && !termPopoverEl) attachTermInteractions();
        var termTone = normalizeTone(el.getAttribute("tone"), "blue");
        var label = el.getAttribute("label") || el.getAttribute("title") || "";
        var termTitle = el.getAttribute("title") || label;
        var termTag = el.getAttribute("tag") || "";
        var termFormula = el.getAttribute("formula") || "";

        var bodyTemplate = doc.createElement("div");
        svgContextDepth++;
        var termIdx = parseInt(el.getAttribute("data-wsv-term-idx"), 10);
        if (Object.prototype.hasOwnProperty.call(prep.termBodies, termIdx)) {
          compileHtmlFragment(prep.termBodies[termIdx], bodyTemplate);
        } else {
          compileChildren(el, bodyTemplate);
        }
        svgContextDepth--;

        var chipBtn = doc.createElement("button");
        chipBtn.type = "button";
        chipBtn.className = "wsv-term-chip " + toneClass(termTone, "blue");
        chipBtn.setAttribute("aria-haspopup", "dialog");
        chipBtn.setAttribute("aria-expanded", "false");
        chipBtn.setAttribute("data-open", "false");
        chipBtn.setAttribute("data-pinned", "false");

        var chipDot = doc.createElement("i");
        chipDot.className = "wsv-term-chip-dot";
        chipDot.setAttribute("aria-hidden", "true");
        var chipLbl = doc.createElement("span");
        chipLbl.textContent = label || termTitle;
        chipBtn.appendChild(chipDot);
        chipBtn.appendChild(chipLbl);

        chipBtn.__wsvTermData = {
          tone: termTone,
          title: termTitle,
          tag: termTag,
          formula: termFormula,
          bodyTemplate: bodyTemplate
        };
        return chipBtn;
      }

      if (tag === "v:deep") {
        var deepTone = normalizeTone(el.getAttribute("tone"), "blue");
        var initOpen = el.hasAttribute("open") && el.getAttribute("open") !== "false";
        var rail = doc.createElement("div");
        rail.className = "wsv-deep-rail " + toneClass(deepTone, "blue");
        rail.setAttribute("data-open", initOpen ? "true" : "false");

        var trigBtn = doc.createElement("button");
        trigBtn.type = "button";
        trigBtn.className = "wsv-deep-trigger";
        trigBtn.setAttribute("aria-expanded", initOpen ? "true" : "false");

        var trigLeft = doc.createElement("span");
        trigLeft.className = "wsv-deep-trigger-left";
        var caret = doc.createElement("span");
        caret.className = "wsv-deep-caret";
        caret.setAttribute("aria-hidden", "true");
        caret.textContent = "▸";
        var lblSpan = doc.createElement("span");
        lblSpan.className = "wsv-deep-label";
        var prefix = viewT("js.wb.view.deep.prefix");
        var rawSum = (el.getAttribute("summary") || "").trim();
        lblSpan.textContent = !rawSum ? prefix : (rawSum.indexOf(prefix) === 0 ? rawSum : prefix + ": " + rawSum);
        trigLeft.appendChild(caret);
        trigLeft.appendChild(lblSpan);
        trigBtn.appendChild(trigLeft);

        var deepBadge = el.getAttribute("badge");
        if (deepBadge) {
          var dbSpan = doc.createElement("span");
          dbSpan.className = "wsv-deep-badge";
          dbSpan.textContent = deepBadge;
          trigBtn.appendChild(dbSpan);
        }
        rail.appendChild(trigBtn);

        var deepPanel = doc.createElement("div");
        deepPanel.className = "wsv-deep-panel";
        var deepClip = doc.createElement("div");
        deepClip.className = "wsv-deep-clip";
        var deepBody = doc.createElement("div");
        deepBody.className = "wsv-deep-body";
        compileChildren(el, deepBody);
        deepClip.appendChild(deepBody);
        deepPanel.appendChild(deepClip);
        rail.appendChild(deepPanel);

        var activeArt = articleStack.length ? articleStack[articleStack.length - 1] : null;
        if (activeArt) {
          var railEntry = { el: rail, trigger: trigBtn, open: initOpen, initialOpen: initOpen };
          activeArt.rails.push(railEntry);
          trigBtn.addEventListener("click", function () {
            activeArt.toggleRail(railEntry);
          });
        } else {
          var standaloneOpen = initOpen;
          trigBtn.addEventListener("click", function () {
            standaloneOpen = !standaloneOpen;
            rail.setAttribute("data-open", standaloneOpen ? "true" : "false");
            trigBtn.setAttribute("aria-expanded", standaloneOpen ? "true" : "false");
            if (standaloneOpen) hydrateViewMath(rail);
          });
        }
        return rail;
      }

      if (tag === "v:compare") {
        var cmp = doc.createElement("div");
        var cmpCols = (el.getAttribute("cols") || "1:1").trim();
        cmp.className = "wsv-compare-grid";
        if (cmpCols && cmpCols !== "1:1" && /^[1-9]:[1-9]$/.test(cmpCols)) {
          cmp.className += " wsv-compare-" + cmpCols.replace(":", "-");
        }
        compileChildren(el, cmp);
        return cmp;
      }

      if (tag === "v:figure") {
        var figTone = normalizeTone(el.getAttribute("tone"), "default");
        var fig = doc.createElement("figure");
        fig.className = "wsv-figure " + toneClass(figTone, "default");
        var figTitle = el.getAttribute("title");
        if (figTitle) {
          var fHead = doc.createElement("div");
          fHead.className = "wsv-figure-head";
          var fTitle = doc.createElement("div");
          fTitle.className = "wsv-figure-title";
          fTitle.textContent = figTitle;
          fHead.appendChild(fTitle);
          fig.appendChild(fHead);
        }
        var fBody = doc.createElement("div");
        fBody.className = "wsv-figure-body";
        svgContextDepth++;
        compileChildren(el, fBody);
        svgContextDepth--;
        fig.appendChild(fBody);
        var figCaption = el.getAttribute("caption");
        if (figCaption) {
          var fCap = doc.createElement("figcaption");
          fCap.className = "wsv-figure-caption";
          fCap.textContent = figCaption;
          fig.appendChild(fCap);
        }
        return fig;
      }

      if (tag === "v:metric") {
        var metTone = normalizeTone(el.getAttribute("tone"), "muted");
        var met = doc.createElement("div");
        met.className = "wsv-metric " + toneClass(metTone, "muted");
        var metLabel = el.getAttribute("label");
        if (metLabel) {
          var ml = doc.createElement("div");
          ml.className = "wsv-metric-label";
          ml.textContent = metLabel;
          met.appendChild(ml);
        }
        var valRow = doc.createElement("div");
        valRow.className = "wsv-metric-val-row";
        var valEl = doc.createElement("span");
        valEl.className = "wsv-metric-value";
        var metVal = el.getAttribute("value");
        if (metVal !== null) valEl.textContent = metVal;
        else compileChildren(el, valEl);
        valRow.appendChild(valEl);
        var metUnit = el.getAttribute("unit");
        if (metUnit) {
          var mu = doc.createElement("span");
          mu.className = "wsv-metric-unit";
          mu.textContent = metUnit;
          valRow.appendChild(mu);
        }
        var metDelta = el.getAttribute("delta");
        if (metDelta) {
          var md = doc.createElement("span");
          md.className = "wsv-metric-delta";
          md.textContent = metDelta;
          valRow.appendChild(md);
        }
        met.appendChild(valRow);
        return met;
      }

      if (tag === "v:split") {
        var d = doc.createElement("div");
        d.className = "wsv-split wsv-split-" + (el.getAttribute("cols") || "1:1").replace(":", "-");
        compileChildren(el, d);
        return d;
      }
      if (tag === "v:grid") {
        var g = doc.createElement("div");
        g.className = "wsv-grid wsv-grid-" + (el.getAttribute("cols") || "2");
        compileChildren(el, g);
        return g;
      }
      if (tag === "v:stack" || tag === "v:row") {
        var box = doc.createElement("div");
        box.className = tag === "v:stack" ? "wsv-stack" : "wsv-row";
        var align = el.getAttribute("align");
        if (align === "between") box.className += " wsv-row-between";
        if (align === "end") box.className += " wsv-row-end";
        compileChildren(el, box);
        return box;
      }
      if (tag === "v:tabs") {
        var sk = el.getAttribute("state") || "tab";
        var wrap = doc.createElement("div");
        wrap.className = "wsv-tabs-wrap";
        var bar = doc.createElement("div");
        bar.className = "wsv-tabs";
        bar.setAttribute("role", "tablist");
        wrap.appendChild(bar);
        Array.prototype.filter.call(el.children, function (c) { return c.tagName.toLowerCase() === "v:tab"; }).forEach(function (tabSrc, idx) {
          var val = tabSrc.getAttribute("value") || String(idx);
          if (state[sk] === undefined && idx === 0) state[sk] = val;
          var btn = doc.createElement("button");
          btn.type = "button"; btn.className = "wsv-tab"; btn.setAttribute("role", "tab");
          btn.textContent = tabSrc.getAttribute("label") || val;
          btn.addEventListener("click", function () { state[sk] = val; sync(); });
          bar.appendChild(btn);
          var panel = null;
          if (tabSrc.innerHTML.trim()) {
            panel = doc.createElement("div");
            panel.className = "wsv-tab-panel";
            compileChildren(tabSrc, panel);
            wrap.appendChild(panel);
          }
          watchers.push(function () {
            var active = String(state[sk] || "") === val;
            btn.setAttribute("data-ws-active", active ? "true" : "false");
            btn.setAttribute("aria-selected", active ? "true" : "false");
            if (panel) panel.hidden = !active;
          });
        });
        return wrap;
      }
      if (tag === "v:card") {
        var card = doc.createElement("div");
        var tone = el.getAttribute("tone") || "default";
        card.className = "wsv-card " + toneClass(tone);
        if (bindInteractiveAttrs(el, card)) card.classList.add("wsv-interactive");
        var title = el.getAttribute("title"), subtitle = el.getAttribute("subtitle"), badge = el.getAttribute("badge");
        if (title || subtitle || badge) {
          var head = doc.createElement("div"); head.className = "wsv-card-head";
          var titles = doc.createElement("div"); titles.className = "wsv-card-titles";
          if (title) { var h = doc.createElement("div"); h.className = "wsv-card-title"; h.textContent = title; titles.appendChild(h); }
          if (subtitle) { var sub = doc.createElement("div"); sub.className = "wsv-card-sub"; sub.textContent = subtitle; titles.appendChild(sub); }
          head.appendChild(titles);
          if (badge) { var b = doc.createElement("span"); b.className = "wsv-badge " + toneClass(el.getAttribute("badge-tone") || tone); b.textContent = badge; head.appendChild(b); }
          card.appendChild(head);
        }
        var body = doc.createElement("div"); body.className = "wsv-card-body";
        compileChildren(el, body);
        if (body.childNodes.length) card.appendChild(body);
        return card;
      }
      if (tag === "v:callout") {
        var co = doc.createElement("div");
        co.className = "wsv-callout " + toneClass(el.getAttribute("tone") || "blue");
        if (el.getAttribute("title")) { var cth = doc.createElement("div"); cth.className = "wsv-callout-title"; cth.textContent = el.getAttribute("title"); co.appendChild(cth); }
        var cbody = doc.createElement("div"); compileChildren(el, cbody); co.appendChild(cbody);
        return co;
      }
      if (tag === "v:badge") {
        var bd = doc.createElement("span");
        bd.className = "wsv-badge " + toneClass(el.getAttribute("tone") || "default");
        if (el.getAttribute("dot") === "true" || el.hasAttribute("dot")) { var dot = doc.createElement("span"); dot.className = "wsv-badge-dot"; bd.appendChild(dot); }
        compileChildren(el, bd);
        bindInteractiveAttrs(el, bd);
        return bd;
      }
      if (tag === "v:kv") {
        var row = doc.createElement("div"); row.className = "wsv-kv";
        var kEl = doc.createElement("span"); kEl.className = "wsv-kv-k"; kEl.textContent = el.getAttribute("k") || el.getAttribute("label") || "";
        var vEl = doc.createElement("span"); vEl.className = "wsv-kv-v";
        if (el.getAttribute("mono") === "true" || el.hasAttribute("mono")) vEl.classList.add("wsv-mono");
        if (el.getAttribute("tone")) vEl.classList.add(toneClass(el.getAttribute("tone")));
        var vAttr = el.getAttribute("v") || el.getAttribute("value");
        if (vAttr) vEl.textContent = vAttr; else compileChildren(el, vEl);
        row.appendChild(kEl); row.appendChild(vEl);
        return row;
      }
      if (tag === "v:trigger") {
        var trig = doc.createElement("button"); trig.type = "button";
        trig.className = "wsv-trigger wsv-var-" + (el.getAttribute("variant") || "subtle");
        compileChildren(el, trig);
        bindInteractiveAttrs(el, trig);
        return trig;
      }
      if (tag === "v:when") {
        var expr = el.getAttribute("expr") || "";
        var w = doc.createElement("div"); w.className = "wsv-when";
        compileChildren(el, w);
        watchers.push(function () { w.hidden = !evalExpr(expr, state); });
        return w;
      }
      if (tag === "v:popover") {
        var popExpr = el.getAttribute("when") || "", popKey = extractPrimaryKey(popExpr);
        var pop = doc.createElement("div"); pop.className = "wsv-popover"; pop.hidden = true; pop.setAttribute("role", "dialog");
        if (el.getAttribute("title")) {
          var pHead = doc.createElement("div"); pHead.className = "wsv-popover-head";
          var pT = doc.createElement("span"); pT.className = "wsv-popover-title"; pT.textContent = el.getAttribute("title");
          var pX = doc.createElement("button"); pX.type = "button"; pX.className = "wsv-popover-close"; pX.textContent = "×";
          pX.addEventListener("click", function (ev) { ev.stopPropagation(); if (popKey) { state[popKey] = ""; sync(); } });
          pHead.appendChild(pT); pHead.appendChild(pX); pop.appendChild(pHead);
        }
        var pBody = doc.createElement("div"); pBody.className = "wsv-popover-body"; compileChildren(el, pBody); pop.appendChild(pBody);
        pop.addEventListener("click", function (ev) { ev.stopPropagation(); });
        var entry = { el: pop, expr: popExpr, stateKey: popKey, anchorEl: prevSibling, align: el.getAttribute("align") || "left" };
        popovers.push(entry); viewEl.appendChild(pop);
        watchers.push(function () {
          if (evalExpr(popExpr, state)) {
            pop.hidden = false; positionPopover(entry);
            requestAnimationFrame(function () { positionPopover(entry); pop.setAttribute("data-ws-open", "true"); });
          } else { pop.setAttribute("data-ws-open", "false"); pop.hidden = true; }
        });
        pop.__wsvPortaled = true;
        return pop;
      }
      if (tag === "v:drawer") {
        var drExpr = el.getAttribute("when") || "";
        var dr = doc.createElement("div"); dr.className = "wsv-drawer"; dr.setAttribute("data-ws-open", "false");
        var clip = doc.createElement("div"); clip.className = "wsv-drawer-clip";
        var inner = doc.createElement("div"); inner.className = "wsv-drawer-inner";
        if (el.getAttribute("title")) { var dt = doc.createElement("div"); dt.className = "wsv-drawer-title"; dt.textContent = el.getAttribute("title"); inner.appendChild(dt); }
        compileChildren(el, inner); clip.appendChild(inner); dr.appendChild(clip);
        watchers.push(function () { dr.setAttribute("data-ws-open", evalExpr(drExpr, state) ? "true" : "false"); });
        return dr;
      }
      if (tag === "v:mermaid") {
        var idx = parseInt(el.getAttribute("data-wsv-mmd-idx"), 10);
        return prep.mmdBlocks[idx] ? buildInteractiveCanvas(prep.mmdBlocks[idx]) : null;
      }

      if (DANGEROUS_TAGS.has(tag)) return null;
      var chip = validChip(el);
      var inChip = chip || validChip(el.closest(".wbref"));
      var svgAllowed = inChip || svgContextDepth > 0;
      var svgTag = SVG_SAFE_TAGS.has(tag);
      var mathMode = el.getAttribute("data-ws-math");
      var isMathEl = (tag === "span" || tag === "div") && el.classList && el.classList.contains("ws-math") && (mathMode === "inline" || mathMode === "block");
      if (!SAFE_TAGS.has(tag) && !(svgTag && svgAllowed)) {
        var fragment = doc.createDocumentFragment();
        compileChildren(el, fragment);
        return fragment;
      }
      var clone = svgTag ? doc.createElementNS("http://www.w3.org/2000/svg", tag) : doc.createElement(tag);
      Array.prototype.forEach.call(el.attributes, function (a) {
        var key = a.name.toLowerCase(), value = a.value;
        if (/^on/.test(key) || key === "style" || key === "srcdoc") return;
        if (key === "data-ws-math") {
          if (isMathEl) clone.setAttribute("data-ws-math", value);
          return;
        }
        if (key === "data-wb-nav" || key === "data-wb-topic" || key === "data-kind" || key === "data-missing") {
          if (chip) clone.setAttribute(key, value);
          return;
        }
        if (key === "href" || key === "src") {
          if (svgTag) return;
          if (safeURL(value) && (key !== "href" || value.charAt(0) !== "#" || !el.classList.contains("wbref") || chip)) clone.setAttribute(key, value);
          return;
        }
        if (key === "class") {
          var classes = value.split(/\s+/).filter(function (c) {
            if (/^(?:wbref(?:-ico|-lbl)?|is-paired|is-inline)$/.test(c)) return !!inChip;
            if (/^ws-math(?:-(?:inline|block))?$/.test(c)) return !!isMathEl;
            return /^(?:wsv-mono|wsv-muted)$/.test(c);
          });
          if (classes.length) clone.setAttribute("class", classes.join(" "));
          return;
        }
        if (svgTag && svgAllowed) {
          if (SVG_SAFE_ATTRS.test(key)) {
            clone.setAttribute(key === "viewbox" ? "viewBox" : key, value);
          }
          return;
        }
        if (/^(?:title|alt|width|height|colspan|rowspan|scope|start|reversed|open|type|disabled|aria-[a-z-]+)$/.test(key) ||
            (chip && /^(?:role|tabindex)$/.test(key))) {
          clone.setAttribute(key, value);
        }
      });
      if (tag === "a") clone.setAttribute("rel", "noopener noreferrer");
      compileChildren(el, clone);
      bindInteractiveAttrs(el, clone);
      return clone;
    }

    // ---- 5. 3-Plane Interactive 2D Canvas (<v:mermaid> + <v:node>/<v:scene>/<v:beat>) --

    function buildInteractiveCanvas(spec) {
      var type = diagramType(spec.source), flow = isFlowDiagram(spec.source);
      var declared = declaredFlowIds(spec.source), nativeTargets = Object.create(null), warnedIds = new Set();
      var targetIds = Array.from(new Set(spec.nodes.map(function (n) { return n.id; }).concat.apply(spec.nodes.map(function (n) { return n.id; }), spec.scenes.concat(spec.beats).map(function (x) { return x.focus; }))));
      var hasBeats = spec.beats.length > 0;
      var hasDetailNodes = spec.nodes.some(function (n) { return !!n.detailHtml; });
      var canvasH = parseInt(spec.attrs.height || (hasBeats ? "540" : "430"), 10) || 430;
      var reducedMotion = !!(global.matchMedia && global.matchMedia("(prefers-reduced-motion: reduce)").matches);

      var shell = doc.createElement("div");
      shell.className = "wsv-canvas-shell";
      shell.setAttribute("tabindex", "0");
      shell.setAttribute("role", "region");
      shell.setAttribute("aria-label", spec.attrs.title || "인터랙티브 2D 다이어그램");
      if (hasBeats) shell.classList.add("wsv-has-beats");
      else if (hasDetailNodes) shell.classList.add("wsv-has-detail");
      shell.style.setProperty("--wsv-canvas-h", canvasH + "px");

      function focusShell() {
        try { shell.focus({ preventScroll: true }); } catch (e) { /* noop */ }
      }

      var main = doc.createElement("div");
      main.className = "wsv-canvas-main";
      shell.appendChild(main);

      // Top-left floating frosted Scene Lens Bar
      var sceneBar = doc.createElement("div");
      sceneBar.className = "wsv-scene-bar";
      main.appendChild(sceneBar);

      // The host opens a fresh live document for fullscreen; the local static
      // preview remains the fallback for standalone documents and older hosts.
      function camButton(act, extraClass, text, title, ariaLabel) {
        var btn = doc.createElement("button");
        btn.type = "button";
        btn.className = extraClass ? ("wsv-cam-btn " + extraClass) : "wsv-cam-btn";
        btn.setAttribute("data-cam", act);
        btn.textContent = text;
        btn.title = title;
        if (ariaLabel) btn.setAttribute("aria-label", ariaLabel);
        return btn;
      }
      var camBar = doc.createElement("div");
      camBar.className = "wsv-cam-bar";
      var resetTitle = viewT("js.wb.view.cam.reset_title");
      var resetBtn = camButton("reset", "", viewT("js.wb.view.cam.reset"), resetTitle, resetTitle);
      resetBtn.hidden = true;
      var zoomOutLabel = viewT("js.wb.view.cam.zoomout");
      var fitTitle = viewT("js.wb.view.cam.fit_title");
      var zoomInLabel = viewT("js.wb.view.cam.zoomin");
      var fullscreenTitle = viewT("js.wb.view.cam.fullscreen");
      camBar.appendChild(resetBtn);
      camBar.appendChild(camButton("out", "wsv-focus-control", "−", zoomOutLabel, zoomOutLabel));
      camBar.appendChild(camButton("fit", "wsv-focus-control", viewT("js.wb.view.cam.fit"), fitTitle, fitTitle));
      camBar.appendChild(camButton("in", "wsv-focus-control", "+", zoomInLabel, zoomInLabel));
      camBar.appendChild(camButton("zoom", "", "⤢ " + viewT("js.wb.view.cam.expand"), fullscreenTitle, fullscreenTitle));
      main.appendChild(camBar);

      // Plane 0 Viewport & Transform World (always 100% crisp native scale, k = 1)
      var viewport = doc.createElement("div");
      viewport.className = "wsv-cam-viewport";
      var world = doc.createElement("div");
      world.className = "wsv-cam-world";
      var svgHost = doc.createElement("div");
      svgHost.className = "wsv-mmd-svg";
      var slotLayer = doc.createElement("div");
      slotLayer.className = "wsv-slot-layer";
      world.appendChild(svgHost);
      world.appendChild(slotLayer);
      viewport.appendChild(world);
      main.appendChild(viewport);

      // Conditional Bottom-Right Frosted-Glass Minimap (visible ONLY when diagram overflows viewport)
      var minimapEl = doc.createElement("div");
      minimapEl.className = "wsv-minimap";
      minimapEl.hidden = true;
      minimapEl.setAttribute("role", "region");
      minimapEl.setAttribute("aria-label", "다이어그램 미니맵 (클릭/드래그하여 이동)");
      main.appendChild(minimapEl);

      // Plane 2 Floating Frosted-Glass Detail Popover (narrow mode)
      var glassPop = doc.createElement("div");
      glassPop.className = "wsv-glass-popover";
      glassPop.hidden = true;
      glassPop.addEventListener("click", function (ev) { ev.stopPropagation(); });
      main.appendChild(glassPop);

      // Wide mode Docked Detail Side Sheet (when <v:node> has detail and no <v:beat>)
      var sideSheet = null;
      if (!hasBeats && hasDetailNodes) {
        sideSheet = doc.createElement("aside");
        sideSheet.className = "wsv-side-sheet";
        shell.appendChild(sideSheet);
      }

      // ---- 100%-Scale / Fit Overview 2D Camera & Conditional Minimap State ----
      var cam = { tx: 0, ty: 0, k: 1 };
      var camMode = "100"; // "100" (crisp 1:1) | "fit" (overview) | "zoom" (focused scale)
      var worldSize = { w: 600, h: 240 };
      var nodeBoxMap = {}; // id -> { x, y, w, h } in world coordinates
      var tileMap = {};    // id -> { spec, itemEl, tileEl, hostG }
      var edges = [];      // [{ path, from, to }]
      var hoveredNodeId = "";
      var manuallyPanned = false;
      var overflows = false;
      var mmVpRect = null;
      var mmNodeRects = {};

      // Canvas interaction state
      var activeSceneIdx = spec.scenes.length ? 0 : -1;
      var activeNodeId = (!hasBeats && spec.attrs.active) ? spec.attrs.active : "";
      var activeBeatIdx = hasBeats ? 0 : -1;
      var focusedMode = false;

      function computePadding() {
        var topPad = spec.scenes.length ? 54 : 38;
        // Reserve bottom space for unified bottom-center < [Fit/100%] > dock
        var botPad = 56;
        return { x: 24, top: topPad, bottom: botPad };
      }

      function clampPan(tx, ty) {
        var vw = viewport.clientWidth, vh = viewport.clientHeight;
        var pad = computePadding();
        var availW = vw - pad.x * 2;
        var availH = vh - pad.top - pad.bottom;

        var cx, cy;
        if (worldSize.w <= availW) {
          cx = (vw - worldSize.w) / 2;
        } else {
          var minTx = vw - pad.x - worldSize.w;
          var maxTx = pad.x;
          cx = Math.max(minTx, Math.min(maxTx, tx));
        }

        if (worldSize.h <= availH) {
          var narrowGlassOpen = !hasBeats && !!activeNodeId && shell.clientWidth < 860;
          if (narrowGlassOpen) {
            cy = Math.max(pad.top - 56, Math.min(pad.top + availH - worldSize.h, ty));
          } else {
            cy = pad.top + (availH - worldSize.h) / 2;
          }
        } else {
          var minTy = vh - pad.bottom - worldSize.h;
          var maxTy = pad.top;
          cy = Math.max(minTy, Math.min(maxTy, ty));
        }
        return { tx: cx, ty: cy };
      }

      function updateMinimapViewport() {
        if (!mmVpRect || minimapEl.hidden) return;
        var vw = viewport.clientWidth, vh = viewport.clientHeight;
        var k = camMode === "100" ? 1 : cam.k;
        // The minimap is in world coordinates; camera offsets and viewport
        // extents are in screen pixels until divided by the current scale.
        var vx = Math.max(0, Math.min(worldSize.w, -cam.tx / k));
        var vy = Math.max(0, Math.min(worldSize.h, -cam.ty / k));
        var right = Math.max(vx, Math.min(worldSize.w, (vw - cam.tx) / k));
        var bottom = Math.max(vy, Math.min(worldSize.h, (vh - cam.ty) / k));
        mmVpRect.setAttribute("x", vx.toFixed(1));
        mmVpRect.setAttribute("y", vy.toFixed(1));
        mmVpRect.setAttribute("width", (right - vx).toFixed(1));
        mmVpRect.setAttribute("height", (bottom - vy).toFixed(1));
      }

      function rebuildMinimap() {
        var SVG_NS = "http://www.w3.org/2000/svg";
        var vw = viewport.clientWidth, vh = viewport.clientHeight;
        var pad = computePadding();
        var k = camMode === "100" ? 1 : cam.k;
        overflows = camMode !== "fit" && (
          (worldSize.w * k > vw - pad.x * 2 + 4) ||
          (worldSize.h * k > vh - pad.top - pad.bottom + 4)
        );
        viewport.classList.toggle("wsv-pannable", overflows);
        minimapEl.hidden = !overflows;
        if (!overflows) {
          manuallyPanned = false;
          resetBtn.hidden = true;
          return;
        }

        var svg = doc.createElementNS(SVG_NS, "svg");
        svg.setAttribute("viewBox", "-10 -10 " + (worldSize.w + 20) + " " + (worldSize.h + 20));
        svg.setAttribute("preserveAspectRatio", "xMidYMid meet");

        edges.forEach(function (e) {
          var a = nodeBoxMap[e.from], b = nodeBoxMap[e.to];
          if (!a || !b) return;
          var line = doc.createElementNS(SVG_NS, "line");
          line.setAttribute("class", "wsv-mm-edge");
          line.setAttribute("x1", (a.x + a.w / 2).toFixed(1));
          line.setAttribute("y1", (a.y + a.h / 2).toFixed(1));
          line.setAttribute("x2", (b.x + b.w / 2).toFixed(1));
          line.setAttribute("y2", (b.y + b.h / 2).toFixed(1));
          svg.appendChild(line);
        });

        mmNodeRects = {};
        Object.keys(nodeBoxMap).forEach(function (id) {
          var b = nodeBoxMap[id];
          var r = doc.createElementNS(SVG_NS, "rect");
          r.setAttribute("class", "wsv-mm-node");
          r.setAttribute("x", b.x.toFixed(1));
          r.setAttribute("y", b.y.toFixed(1));
          r.setAttribute("width", b.w.toFixed(1));
          r.setAttribute("height", b.h.toFixed(1));
          svg.appendChild(r);
          mmNodeRects[id] = r;
        });

        mmVpRect = doc.createElementNS(SVG_NS, "rect");
        mmVpRect.setAttribute("class", "wsv-mm-vp");
        svg.appendChild(mmVpRect);

        minimapEl.innerHTML = "";
        minimapEl.appendChild(svg);
        syncMinimapActiveNodes();
        updateMinimapViewport();
      }

      function syncMinimapActiveNodes() {
        var focused = getFocusedIds();
        Object.keys(mmNodeRects).forEach(function (id) {
          mmNodeRects[id].classList.toggle("wsv-mm-active", focused.indexOf(id) !== -1);
        });
      }

      function applyCam(animate) {
        if (camMode === "zoom") {
          var pad = computePadding(), vw = viewport.clientWidth, vh = viewport.clientHeight;
          var zw = worldSize.w * cam.k, zh = worldSize.h * cam.k;
          cam.tx = zw <= vw - pad.x * 2 ? (vw - zw) / 2 : Math.max(vw - pad.x - zw, Math.min(pad.x, cam.tx));
          cam.ty = zh <= vh - pad.top - pad.bottom ? pad.top + (vh - pad.top - pad.bottom - zh) / 2 : Math.max(vh - pad.bottom - zh, Math.min(pad.top, cam.ty));
        }
        if (camMode === "100") {
          var clamped = clampPan(cam.tx, cam.ty);
          cam.tx = clamped.tx;
          cam.ty = clamped.ty;
          cam.k = 1;
          world.classList.toggle("wsv-cam-anim", !!(animate && !reducedMotion));
          world.style.transform = "translate3d(" + cam.tx.toFixed(1) + "px, " + cam.ty.toFixed(1) + "px, 0)";
          resetBtn.hidden = !(overflows && manuallyPanned);
        } else {
          world.classList.toggle("wsv-cam-anim", !!(animate && !reducedMotion));
          world.style.transform = "translate3d(" + cam.tx.toFixed(1) + "px, " + cam.ty.toFixed(1) + "px, 0) scale(" + cam.k.toFixed(4) + ")";
          resetBtn.hidden = true;
        }
        updateMinimapViewport();
        if (activeNodeId && !hasBeats) positionGlassPopover();
      }

      function applyFitOverview(animate) {
        var vw = viewport.clientWidth, vh = viewport.clientHeight;
        if (vw < 40 || vh < 40 || worldSize.w < 10 || worldSize.h < 10) return;
        var pad = computePadding();
        var availW = Math.max(80, vw - pad.x * 2);
        var availH = Math.max(80, vh - pad.top - pad.bottom);
        var k = Math.min(1, Math.max(0.28, Math.min(availW / worldSize.w, availH / worldSize.h)));
        cam.k = k;
        cam.tx = (vw - worldSize.w * k) / 2;
        var narrowGlassOpen = !hasBeats && !!activeNodeId && shell.clientWidth < 860;
        if (narrowGlassOpen) {
          cam.ty = pad.top + 8;
        } else {
          cam.ty = pad.top + (availH - worldSize.h * k) / 2;
        }
        manuallyPanned = false;
        applyCam(animate);
      }

      function fitAll(animate) {
        if (camMode === "zoom") { applyCam(animate); return; }
        if (camMode === "fit") {
          applyFitOverview(animate);
          return;
        }
        var vw = viewport.clientWidth, vh = viewport.clientHeight;
        if (vw < 40 || vh < 40) return;
        var pad = computePadding();
        manuallyPanned = false;
        cam.tx = (worldSize.w <= vw - pad.x * 2) ? (vw - worldSize.w) / 2 : pad.x;
        cam.ty = pad.top + Math.max(0, (vh - pad.top - pad.bottom - worldSize.h) / 2);
        applyCam(animate);
      }

      function focusCameraOn(ids, animate) {
        if (camMode === "zoom") { applyCam(animate); return; }
        if (camMode === "fit") {
          // Keep bird's-eye overview calm and steady when stepping in Fit mode
          applyFitOverview(animate);
          return;
        }
        var vw = viewport.clientWidth, vh = viewport.clientHeight;
        if (vw < 40 || vh < 40) return;
        if (!ids || !ids.length) { fitAll(animate); return; }
        var minX = Infinity, minY = Infinity, maxX = -Infinity, maxY = -Infinity, found = 0;
        ids.forEach(function (id) {
          var b = nodeBoxMap[id];
          if (!b) return;
          found++;
          if (b.x < minX) minX = b.x;
          if (b.y < minY) minY = b.y;
          if (b.x + b.w > maxX) maxX = b.x + b.w;
          if (b.y + b.h > maxY) maxY = b.y + b.h;
        });
        if (!found) { fitAll(animate); return; }
        var pad = computePadding();
        var cx = (minX + maxX) / 2;
        var cy = (minY + maxY) / 2;
        var availH = vh - pad.top - pad.bottom;
        manuallyPanned = false;
        cam.tx = vw / 2 - cx;
        var narrowGlassOpen = !hasBeats && !!activeNodeId && shell.clientWidth < 860;
        if (narrowGlassOpen) {
          cam.ty = pad.top + 8 - minY;
        } else {
          cam.ty = pad.top + availH / 2 - cy;
        }
        applyCam(animate);
      }

      var dockFitBtn = null, dockPrevBtn = null, dockNextBtn = null, dockCountEl = null;

      function syncDockControls() {
        if (!dockFitBtn) return;
        var isFit = camMode === "fit";
        dockFitBtn.setAttribute("aria-pressed", isFit ? "true" : "false");
        dockFitBtn.setAttribute("data-mode", camMode);
        dockFitBtn.title = isFit ? "100% 원본 크기로 전환 (F)" : "전체 조감(Fit)으로 전환 (F)";
        var lbl = dockFitBtn.querySelector(".wsv-dock-fit-lbl");
        if (lbl) lbl.textContent = isFit ? "Fit" : "100%";

        if (hasBeats) {
          dockCountEl.textContent = (activeBeatIdx + 1) + " / " + beatItems.length;
          dockPrevBtn.disabled = activeBeatIdx <= 0;
          dockNextBtn.disabled = activeBeatIdx >= beatItems.length - 1;
        } else if (spec.nodes.length) {
          var nIdx = spec.nodes.findIndex(function (n) { return n.id === activeNodeId; });
          dockCountEl.textContent = (nIdx >= 0 ? (nIdx + 1) : "–") + " / " + spec.nodes.length;
          dockPrevBtn.disabled = false;
          dockNextBtn.disabled = false;
        }
      }

      function setCamMode(nextMode, animate) {
        var m = nextMode === "fit" ? "fit" : "100";
        if (camMode === m) return;
        camMode = m;
        rebuildMinimap();
        syncDockControls();
        if (camMode === "fit") {
          applyFitOverview(animate);
        } else {
          var focused = getFocusedIds();
          if (focused.length) focusCameraOn(focused, animate);
          else fitAll(animate);
        }
      }

      // ---- Gentle Drag-Panning ONLY when diagram overflows at 100% (ZERO wheel interception!) ----
      var drag = null;
      // Keep native selection and drag separate from canvas navigation.
      viewport.addEventListener("selectstart", function (ev) { ev.preventDefault(); });
      viewport.addEventListener("dragstart", function (ev) { ev.preventDefault(); });
      viewport.addEventListener("mousedown", function (ev) {
        if (ev.button !== 0 || ev.target.closest(".wsv-tile, .wsv-native-target, button, .wbref")) return;
        focusShell();
        ev.preventDefault();
      });
      viewport.addEventListener("pointerdown", function (ev) {
        if (ev.button !== 0 || ev.target.closest(".wsv-tile, .wsv-native-target, button, .wbref")) return;
        focusShell();
        if ((!overflows || camMode !== "100") && !(focusedMode && camMode === "zoom")) {
          if (activeNodeId && !hasBeats && shell.clientWidth < 860) {
            activeNodeId = "";
            refreshFocusState(false);
          }
          return;
        }
        drag = { sx: ev.clientX, sy: ev.clientY, tx: cam.tx, ty: cam.ty, moved: false };
        viewport.classList.add("wsv-panning");
        viewport.setPointerCapture(ev.pointerId);
      });
      viewport.addEventListener("pointermove", function (ev) {
        if (!drag) return;
        var dx = ev.clientX - drag.sx, dy = ev.clientY - drag.sy;
        if (Math.abs(dx) > 3 || Math.abs(dy) > 3) {
          drag.moved = true;
          manuallyPanned = true;
        }
        cam.tx = drag.tx + dx;
        cam.ty = drag.ty + dy;
        applyCam(false);
      });
      function endDrag(ev) {
        if (!drag) return;
        var wasMoved = drag.moved;
        drag = null;
        viewport.classList.remove("wsv-panning");
        try { viewport.releasePointerCapture(ev.pointerId); } catch (e) { /* noop */ }
        if (!wasMoved && activeNodeId && !hasBeats && shell.clientWidth < 860) {
          activeNodeId = "";
          refreshFocusState(false);
        }
      }
      viewport.addEventListener("pointerup", endDrag);
      viewport.addEventListener("pointercancel", endDrag);

      function zoomCamera(factor, x, y) {
        var k = Math.max(.1, Math.min(8, cam.k * factor)), ratio = k / cam.k;
        cam.tx = x - (x - cam.tx) * ratio;
        cam.ty = y - (y - cam.ty) * ratio;
        cam.k = k;
        camMode = "zoom";
        rebuildMinimap();
        syncDockControls();
        applyCam(false);
      }
      viewport.addEventListener("wheel", function (ev) {
        if (!focusedMode) return;
        ev.preventDefault();
        var rect = viewport.getBoundingClientRect();
        var dy = ev.deltaY * (ev.deltaMode === 1 ? 16 : ev.deltaMode === 2 ? viewport.clientHeight : 1);
        zoomCamera(Math.exp(-dy * .002), ev.clientX - rect.left, ev.clientY - rect.top);
      }, { passive: false });

      // ---- Interactive Minimap Click / Drag Panning ----
      var mmDrag = false;
      function panFromMinimapEvent(ev, animate) {
        var svg = minimapEl.querySelector("svg");
        if (!svg) return;
        var r = svg.getBoundingClientRect();
        if (r.width < 10 || r.height < 10) return;
        var vbW = worldSize.w + 20, vbH = worldSize.h + 20;
        var scale = Math.min(r.width / vbW, r.height / vbH);
        var offX = (r.width - vbW * scale) / 2;
        var offY = (r.height - vbH * scale) / 2;
        var wx = ((ev.clientX - r.left) - offX) / scale - 10;
        var wy = ((ev.clientY - r.top) - offY) / scale - 10;
        manuallyPanned = true;
        cam.tx = viewport.clientWidth / 2 - wx * cam.k;
        cam.ty = viewport.clientHeight / 2 - wy * cam.k;
        applyCam(animate);
      }
      minimapEl.addEventListener("pointerdown", function (ev) {
        if (ev.button !== 0) return;
        ev.stopPropagation();
        ev.preventDefault();
        mmDrag = true;
        minimapEl.setPointerCapture(ev.pointerId);
        panFromMinimapEvent(ev, true);
      });
      minimapEl.addEventListener("pointermove", function (ev) {
        if (!mmDrag) return;
        panFromMinimapEvent(ev, false);
      });
      function endMmDrag(ev) {
        if (!mmDrag) return;
        mmDrag = false;
        try { minimapEl.releasePointerCapture(ev.pointerId); } catch (e) { /* noop */ }
      }
      minimapEl.addEventListener("pointerup", endMmDrag);
      minimapEl.addEventListener("pointercancel", endMmDrag);

      camBar.addEventListener("click", function (ev) {
        var btn = ev.target.closest("[data-cam]");
        if (!btn) return;
        var act = btn.getAttribute("data-cam");
        if (act === "reset") {
          if (focusedMode) { camMode = "100"; rebuildMinimap(); syncDockControls(); fitAll(true); return; }
          var focused = getFocusedIds();
          if (focused.length) focusCameraOn(focused, true);
          else fitAll(true);
        } else if (act === "zoom") {
          var fallback = function () { openZoomPreview(world, worldSize.w, worldSize.h, spec.attrs.title || "다이어그램 정적 확대"); };
          if (global.parent && global.parent !== global && typeof global.wbDocExpandDiagram === "function") {
            global.wbDocExpandDiagram({
              diagramIndex: Array.prototype.indexOf.call(doc.querySelectorAll(".wsv-canvas-shell"), shell),
              state: Object.assign(Object.create(null), state), activeNodeId: activeNodeId,
              activeSceneIndex: activeSceneIdx, activeBeatIndex: activeBeatIdx, title: spec.attrs.title || ""
            }, fallback);
          } else fallback();
        } else if (act === "fit") {
          setCamMode("fit", true);
        } else if (act === "in" || act === "out") {
          zoomCamera(act === "in" ? 1.25 : .8, viewport.clientWidth / 2, viewport.clientHeight / 2);
        }
      });

      // ---- Scene Lens Bar (<v:scene>) ----
      var sceneBtns = spec.scenes.map(function (sc, idx) {
        var btn = doc.createElement("button");
        btn.type = "button";
        btn.className = "wsv-scene-btn";
        btn.textContent = sc.label;
        btn.addEventListener("click", function () {
          activeSceneIdx = idx;
          if (sc.focus.length === 0) activeNodeId = "";
          else if (activeNodeId && sc.focus.indexOf(activeNodeId) === -1) activeNodeId = "";
          refreshFocusState(true);
        });
        sceneBar.appendChild(btn);
        return btn;
      });

      // ---- Detail Panel Renderer (Shared by Narrow Frosted Popover & Wide Docked Sheet) ----
      var detailNodes = spec.nodes.filter(function (n) { return !!n.detailHtml; });

      function buildDetailDom(nodeSpec) {
        var card = doc.createElement("div");
        card.className = "wsv-detail-card " + toneClass(nodeSpec.tone);

        var head = doc.createElement("div");
        head.className = "wsv-detail-head";
        var titles = doc.createElement("div");
        titles.className = "wsv-detail-titles";
        var tRow = doc.createElement("div");
        tRow.className = "wsv-detail-title";
        var dot = doc.createElement("span"); dot.className = "wsv-tile-dot";
        tRow.appendChild(dot);
        var tSpan = doc.createElement("span"); tSpan.textContent = nodeSpec.title;
        tRow.appendChild(tSpan);
        if (nodeSpec.badge) {
          var bSpan = doc.createElement("span"); bSpan.className = "wsv-tile-badge"; bSpan.textContent = nodeSpec.badge;
          tRow.appendChild(bSpan);
        }
        titles.appendChild(tRow);
        if (nodeSpec.summary) {
          var sub = doc.createElement("div"); sub.className = "wsv-detail-sub"; sub.textContent = nodeSpec.summary;
          titles.appendChild(sub);
        }
        var closeBtn = doc.createElement("button");
        closeBtn.type = "button"; closeBtn.className = "wsv-popover-close"; closeBtn.setAttribute("aria-label", "닫기"); closeBtn.textContent = "×";
        closeBtn.addEventListener("click", function (ev) {
          ev.stopPropagation();
          activeNodeId = "";
          refreshFocusState(true);
        });
        head.appendChild(titles);
        head.appendChild(closeBtn);
        card.appendChild(head);

        var body = doc.createElement("div");
        body.className = "wsv-detail-body";
        compileHtmlFragment(nodeSpec.detailHtml, body);
        card.appendChild(body);

        if (detailNodes.length > 1) {
          var curIdx = detailNodes.findIndex(function (n) { return n.id === nodeSpec.id; });
          var foot = doc.createElement("div");
          foot.className = "wsv-detail-foot";
          var prevBtn = doc.createElement("button");
          prevBtn.type = "button"; prevBtn.className = "wsv-detail-nav-btn"; prevBtn.textContent = "← 이전 노드";
          var idxLbl = doc.createElement("span");
          idxLbl.className = "wsv-detail-idx"; idxLbl.textContent = (curIdx + 1) + " / " + detailNodes.length;
          var nextBtn = doc.createElement("button");
          nextBtn.type = "button"; nextBtn.className = "wsv-detail-nav-btn"; nextBtn.textContent = "다음 노드 →";
          prevBtn.addEventListener("click", function (ev) {
            ev.stopPropagation();
            var prev = detailNodes[(curIdx - 1 + detailNodes.length) % detailNodes.length];
            activeNodeId = prev.id;
            refreshFocusState(true);
          });
          nextBtn.addEventListener("click", function (ev) {
            ev.stopPropagation();
            var next = detailNodes[(curIdx + 1) % detailNodes.length];
            activeNodeId = next.id;
            refreshFocusState(true);
          });
          foot.appendChild(prevBtn); foot.appendChild(idxLbl); foot.appendChild(nextBtn);
          card.appendChild(foot);
        }

        return card;
      }

      function positionGlassPopover() {
        if (glassPop.hidden || !activeNodeId) return;
        // Read one geometry snapshot, then write the final position.
        var b = nodeBoxMap[activeNodeId];
        var mw = main.clientWidth, mh = main.clientHeight;
        var pw = glassPop.offsetWidth || 300, ph = glassPop.offsetHeight || 160;
        var mmw = minimapEl.hidden ? 0 : minimapEl.offsetWidth;
        var mmh = minimapEl.hidden ? 0 : minimapEl.offsetHeight;
        if (mw < 40 || mh < 40) return;
        var gap = 10, pad = 12;
        var nx = b ? cam.tx + b.x * cam.k : mw / 2;
        var ny = b ? cam.ty + b.y * cam.k : 0;
        var nw = b ? b.w * cam.k : 0, nh = b ? b.h * cam.k : 0;
        var left = Math.max(pad, Math.min(mw - pw - pad, nx + (nw - pw) / 2));
        // Prefer side clearance so the detail stays below its active tile.
        var besideMinimap = mw - pad - mmw - gap - pw;
        if (mmw && besideMinimap >= pad) left = Math.min(left, besideMinimap);
        var bottom = mh - 56; // dock clearance
        if (mmw && left + pw > mw - pad - mmw && left < mw - pad) {
          bottom = Math.min(bottom, mh - 12 - mmh - gap);
        }
        var top = b ? ny + nh + gap : bottom - ph;
        if (top + ph > bottom) {
          var above = ny - ph - gap;
          top = b && above >= 52 ? above : bottom - ph;
        }
        glassPop.style.left = Math.round(left) + "px";
        glassPop.style.top = Math.round(Math.max(52, top)) + "px";
      }

      var detailCache = Object.create(null), mountedDetailId = "";
      function renderDetailViews() {
        if (hasBeats || !hasDetailNodes) return;
        var found = detailNodes.find(function (n) { return n.id === activeNodeId; });
        var wasOpen = shell.getAttribute("data-detail-open") === "true";
        if (!found) {
          shell.setAttribute("data-detail-open", "false");
          glassPop.setAttribute("data-ws-open", "false");
          glassPop.hidden = true;
          if (sideSheet && mountedDetailId) sideSheet.replaceChildren();
          mountedDetailId = "";
          if (wasOpen) requestAnimationFrame(function () { fitAll(true); });
          return;
        }

        shell.setAttribute("data-detail-open", "true");
        // Keep one pair per authored node: local focus updates neither rebuild
        // unaffected content nor accumulate watchers for detached fragments.
        if (mountedDetailId !== found.id) {
          var cached = detailCache[found.id];
          if (!cached) cached = detailCache[found.id] = { pop: buildDetailDom(found), sheet: sideSheet ? buildDetailDom(found) : null };
          glassPop.replaceChildren(cached.pop);
          if (sideSheet) sideSheet.replaceChildren(cached.sheet);
          mountedDetailId = found.id;
        }
        glassPop.hidden = false;
        requestAnimationFrame(function () {
          positionGlassPopover();
          glassPop.setAttribute("data-ws-open", "true");
        });
      }

      // ---- Unified Bottom-Center Frosted-Glass Control Dock: < [count/dots · Fit/100%] > ----
      var navDock = doc.createElement("div");
      navDock.className = "wsv-nav-dock";
      navDock.setAttribute("role", "toolbar");
      navDock.setAttribute("aria-label", "다이어그램 탐색 및 보기 제어");
      navDock.innerHTML =
        '<button type="button" class="wsv-dock-btn" data-dock="prev" aria-label="이전" title="이전 (←)">' +
          '<svg viewBox="0 0 16 16"><path d="M10 3.5 5.5 8 10 12.5"/></svg>' +
        "</button>" +
        '<span class="wsv-dock-count"></span>' +
        '<span class="wsv-story-dots" hidden></span>' +
        '<span class="wsv-dock-sep"></span>' +
        '<button type="button" class="wsv-dock-fit" data-dock="fit" aria-pressed="false" data-mode="100" title="전체 조감(Fit)으로 전환 (F)">' +
          '<svg viewBox="0 0 16 16"><path d="M2.5 6V3.5A1 1 0 0 1 3.5 2.5H6M10 2.5h2.5a1 1 0 0 1 1 1V6M13.5 10v2.5a1 1 0 0 1-1 1H10M6 13.5H3.5a1 1 0 0 1-1-1V10"/></svg>' +
          '<span class="wsv-dock-fit-lbl">100%</span>' +
        "</button>" +
        '<button type="button" class="wsv-dock-btn" data-dock="next" aria-label="다음" title="다음 (→)">' +
          '<svg viewBox="0 0 16 16"><path d="M6 3.5 10.5 8 6 12.5"/></svg>' +
        "</button>";
      main.appendChild(navDock);

      dockPrevBtn = navDock.querySelector('[data-dock="prev"]');
      dockNextBtn = navDock.querySelector('[data-dock="next"]');
      dockFitBtn = navDock.querySelector('[data-dock="fit"]');
      dockCountEl = navDock.querySelector(".wsv-dock-count");
      var dotsWrap = navDock.querySelector(".wsv-story-dots");

      function stepNavigation(delta) {
        if (hasBeats) {
          var nextBeat = Math.max(0, Math.min(beatItems.length - 1, activeBeatIdx + delta));
          if (nextBeat !== activeBeatIdx) selectBeat(nextBeat, true);
          return;
        }
        if (!spec.nodes.length) return;
        var curIdx = spec.nodes.findIndex(function (n) { return n.id === activeNodeId; });
        var targetIdx;
        if (curIdx < 0) targetIdx = delta > 0 ? 0 : spec.nodes.length - 1;
        else targetIdx = (curIdx + delta + spec.nodes.length) % spec.nodes.length;
        activeNodeId = spec.nodes[targetIdx].id;
        refreshFocusState(true);
      }

      dockPrevBtn.addEventListener("click", function (ev) { ev.stopPropagation(); stepNavigation(-1); });
      dockNextBtn.addEventListener("click", function (ev) { ev.stopPropagation(); stepNavigation(1); });
      dockFitBtn.addEventListener("click", function (ev) {
        ev.stopPropagation();
        setCamMode(camMode === "fit" ? "100" : "fit", true);
      });

      // ---- Integrated <v:beat> 2D Camera Scrollytelling ----
      var beatRail = null, beatItems = [];
      var suppressScrollUntil = 0;

      if (hasBeats) {
        dotsWrap.hidden = false;

        beatRail = doc.createElement("div");
        beatRail.className = "wsv-beat-rail";
        beatRail.setAttribute("tabindex", "0");
        shell.appendChild(beatRail);

        beatItems = spec.beats.map(function (b, idx) {
          var card = doc.createElement("article");
          card.className = "wsv-beat " + toneClass(b.tone);
          card.setAttribute("role", "button");
          card.setAttribute("tabindex", "0");

          var head = doc.createElement("div"); head.className = "wsv-beat-head";
          var titleEl = doc.createElement("h4"); titleEl.className = "wsv-beat-title"; titleEl.textContent = b.title;
          head.appendChild(titleEl);
          if (b.badge) {
            var badgeEl = doc.createElement("span"); badgeEl.className = "wsv-badge " + toneClass(b.tone); badgeEl.textContent = b.badge;
            head.appendChild(badgeEl);
          }
          card.appendChild(head);

          var body = doc.createElement("div"); body.className = "wsv-beat-body";
          compileHtmlFragment(b.bodyHtml, body);
          if (body.childNodes.length) card.appendChild(body);
          beatRail.appendChild(card);

          var dot = doc.createElement("button");
          dot.type = "button"; dot.className = "wsv-story-dot"; dot.title = b.title;
          dotsWrap.appendChild(dot);

          function go(ev) { if (ev && isChipEvent(ev)) return; selectBeat(idx, true); }
          card.addEventListener("click", go);
          card.addEventListener("keydown", function (ev) { if (isChipEvent(ev)) return; if (ev.key === "Enter" || ev.key === " ") { ev.preventDefault(); go(); } });
          dot.addEventListener("click", function (ev) { ev.stopPropagation(); go(); });

          return { spec: b, el: card, dot: dot };
        });

        function pickBeatFromScroll() {
          if (performance.now() < suppressScrollUntil || !beatItems.length) return;
          var rr = beatRail.getBoundingClientRect();
          if (rr.height < 40) return;
          var chosen = 0;
          if (beatRail.scrollTop <= 8) chosen = 0;
          else if (beatRail.scrollTop + beatRail.clientHeight >= beatRail.scrollHeight - 8) chosen = beatItems.length - 1;
          else {
            var focalY = rr.top + rr.height * 0.34;
            var best = Infinity;
            beatItems.forEach(function (bi, i) {
              var r = bi.el.getBoundingClientRect();
              var dist = Math.abs((r.top + r.height * 0.5) - focalY);
              if (dist < best) { best = dist; chosen = i; }
            });
          }
          if (chosen !== activeBeatIdx) {
            activeBeatIdx = chosen;
            refreshFocusState(true);
          }
        }

        var rafScroll = 0;
        beatRail.addEventListener("scroll", function () {
          if (performance.now() < suppressScrollUntil || rafScroll) return;
          rafScroll = requestAnimationFrame(function () { rafScroll = 0; pickBeatFromScroll(); });
        }, { passive: true });
      }

      // Keyboard navigation when focused inside canvas, detail popover/sheet, dock, or beat rail
      shell.addEventListener("keydown", function (ev) {
        if (ev.defaultPrevented || isChipEvent(ev) || zoomState.overlay && !zoomState.overlay.hidden) return;
        var t = ev.target;
        if (t && (t.isContentEditable || t.closest("input, textarea, select, [contenteditable], [aria-modal=true]"))) return;
        if (ev.metaKey || ev.ctrlKey || ev.altKey) return;

        if (ev.key === "ArrowRight") {
          ev.preventDefault();
          stepNavigation(1);
        } else if (ev.key === "ArrowLeft") {
          ev.preventDefault();
          stepNavigation(-1);
        } else if (hasBeats && ev.key === "ArrowDown" && activeBeatIdx < beatItems.length - 1) {
          ev.preventDefault();
          selectBeat(activeBeatIdx + 1, true);
        } else if (hasBeats && ev.key === "ArrowUp" && activeBeatIdx > 0) {
          ev.preventDefault();
          selectBeat(activeBeatIdx - 1, true);
        } else if ((ev.key === "f" || ev.key === "F") && !t.closest("pre, code")) {
          ev.preventDefault();
          setCamMode(camMode === "fit" ? "100" : "fit", true);
        }
      });

      function selectBeat(idx, scrollRail) {
        activeBeatIdx = Math.max(0, Math.min(beatItems.length - 1, idx));
        if (scrollRail && beatRail && beatItems[activeBeatIdx]) {
          suppressScrollUntil = performance.now() + 520;
          var bi = beatItems[activeBeatIdx];
          var rr = beatRail.getBoundingClientRect(), br = bi.el.getBoundingClientRect();
          var target = Math.max(0, (br.top - rr.top + beatRail.scrollTop) - Math.round(rr.height * 0.24));
          if (activeBeatIdx === 0) target = 0;
          beatRail.scrollTo({ top: target, behavior: reducedMotion ? "auto" : "smooth" });
        }
        refreshFocusState(true);
      }

      // ---- Unified Focus, Edge Flow Animation & Camera Framing ----
      function authoredFocusIds() {
        if (hasBeats && beatItems[activeBeatIdx]) return beatItems[activeBeatIdx].spec.focus;
        if (activeNodeId) return [activeNodeId];
        if (activeSceneIdx >= 0 && spec.scenes[activeSceneIdx]) return spec.scenes[activeSceneIdx].focus;
        return [];
      }

      function getFocusedIds() {
        return authoredFocusIds().filter(function (id) { return !!nodeBoxMap[id]; });
      }

      function updateEdgeClasses() {
        var focused = getFocusedIds();
        var hasFocus = focused.length > 0;
        edges.forEach(function (e) {
          var isHover = !!(hoveredNodeId && (e.from === hoveredNodeId || e.to === hoveredNodeId));
          var isActive = false;
          if (focused.length === 1) isActive = (e.from === focused[0] || e.to === focused[0]);
          else if (focused.length > 1) isActive = (focused.indexOf(e.from) !== -1 && focused.indexOf(e.to) !== -1);
          e.path.classList.toggle("wsv-edge-active", isActive);
          e.path.classList.toggle("wsv-edge-hover", !isActive && isHover);
          e.path.classList.toggle("wsv-edge-dim", hasFocus && !isActive && !isHover);
        });
      }

      function refreshFocusState(moveCamera) {
        var focused = getFocusedIds();
        var hasFocus = focused.length > 0;

        // Scene bar state
        sceneBtns.forEach(function (btn, i) {
          btn.setAttribute("data-ws-active", (!activeNodeId && i === activeSceneIdx) ? "true" : "false");
        });

        // Tile active & 0.60 dim states
        Object.keys(tileMap).forEach(function (id) {
          var entry = tileMap[id];
          var isAct = focused.indexOf(id) !== -1;
          entry.tileEl.setAttribute("data-ws-active", isAct ? "true" : "false");
          entry.itemEl.classList.toggle("wsv-slot-dim", hasFocus && !isAct);
        });

        Object.keys(nativeTargets).forEach(function (id) {
          var entry = nativeTargets[id], active = focused.indexOf(id) !== -1;
          entry.el.classList.toggle("wsv-node-active", active);
          entry.el.classList.toggle("wsv-node-dim", hasFocus && !active);
          if (entry.active === active) return;
          entry.active = active;
          entry.shapes.forEach(function (shape) {
            if (active) {
              shape.el.style.setProperty("stroke", "var(--wb-primary)", "important");
              shape.el.style.setProperty("stroke-width", "1.5px", "important");
              if (shape.fillable) shape.el.style.setProperty("fill", "color-mix(in srgb, var(--wb-primary) 14%, var(--wb-card))", "important");
            } else {
              ["stroke", "stroke-width", "fill"].forEach(function (key, i) {
                if (shape.values[i]) shape.el.style.setProperty(key, shape.values[i], shape.priority[i]);
                else shape.el.style.removeProperty(key);
              });
            }
          });
        });

        // Story beats & unified dock sync
        if (hasBeats && beatItems.length) {
          beatItems.forEach(function (bi, i) {
            bi.el.setAttribute("data-ws-active", i === activeBeatIdx ? "true" : "false");
            bi.dot.setAttribute("data-ws-active", i === activeBeatIdx ? "true" : "false");
          });
        }
        syncDockControls();

        updateEdgeClasses();
        syncMinimapActiveNodes();
        renderDetailViews();

        if (moveCamera) {
          if (camMode === "fit") applyFitOverview(true);
          else if (focused.length) focusCameraOn(focused, true);
          else fitAll(true);
        }
      }

      // ---- Build Machined Plane 1 Tiles ONCE ----
      spec.nodes.forEach(function (n) {
        if (!flow || !declared.has(n.id)) return;
        var item = doc.createElement("div");
        item.className = "wsv-slot-item";
        var tile = doc.createElement("button");
        tile.type = "button";
        tile.className = "wsv-tile " + toneClass(n.tone);

        var top = doc.createElement("div"); top.className = "wsv-tile-top";
        var tRow = doc.createElement("div"); tRow.className = "wsv-tile-title-row";
        var dot = doc.createElement("span"); dot.className = "wsv-tile-dot";
        var titleSpan = doc.createElement("span"); titleSpan.className = "wsv-tile-title"; titleSpan.textContent = n.title;
        tRow.appendChild(dot); tRow.appendChild(titleSpan);
        top.appendChild(tRow);

        var right = doc.createElement("div"); right.className = "wsv-tile-right";
        if (n.badge) {
          var badgeSpan = doc.createElement("span"); badgeSpan.className = "wsv-tile-badge"; badgeSpan.textContent = n.badge;
          right.appendChild(badgeSpan);
        }
        if (n.detailHtml) {
          var cue = doc.createElement("span"); cue.className = "wsv-tile-cue"; cue.textContent = "↗";
          right.appendChild(cue);
        }
        top.appendChild(right);
        tile.appendChild(top);

        if (n.summary) {
          var sum = doc.createElement("div"); sum.className = "wsv-tile-summary"; sum.textContent = n.summary;
          tile.appendChild(sum);
        }

        tile.addEventListener("mouseenter", function () { hoveredNodeId = n.id; updateEdgeClasses(); });
        tile.addEventListener("mouseleave", function () { hoveredNodeId = ""; updateEdgeClasses(); });
        tile.addEventListener("click", function (ev) {
          ev.stopPropagation();
          if (hasBeats) {
            // Jump to the beat focusing this node
            var beatMatch = beatItems.findIndex(function (bi) { return bi.spec.focus.indexOf(n.id) !== -1; });
            if (beatMatch !== -1) selectBeat(beatMatch, true);
          } else {
            activeNodeId = (activeNodeId === n.id) ? "" : n.id;
            refreshFocusState(true);
          }
        });

        item.appendChild(tile);
        slotLayer.appendChild(item);
        tileMap[n.id] = { spec: n, itemEl: item, tileEl: tile, hostG: null };
      });

      var preparedSrc = prepareMermaidSource(spec.source, spec.nodes);
      var knownNodeIds = Array.from(declared);
      var hasValidRender = false;
      var renderPending = false;
      var isRendering = false;
      var degenerateRetries = 0;

      // Hide tile overlay until a non-degenerate Mermaid layout positions every node
      slotLayer.style.visibility = "hidden";

      function hasUsableLayout() {
        if (!viewport.isConnected) return false;
        if (doc.visibilityState === "hidden") return false;
        if (global.innerWidth < 32 || global.innerHeight < 32) return false;
        var vr = viewport.getBoundingClientRect();
        return vr.width >= 32 && vr.height >= 32;
      }

      function isDegenerateLayout() {
        if (!flow || Object.keys(tileMap).length <= 1) return false;
        var ids = Object.keys(nodeBoxMap);
        if (ids.length < Object.keys(tileMap).length) return true;
        if (worldSize.w < 120 || worldSize.h < 40) return true;
        for (var i = 0; i < ids.length; i++) {
          var a = nodeBoxMap[ids[i]];
          var ax = a.x + a.w / 2, ay = a.y + a.h / 2;
          for (var j = i + 1; j < ids.length; j++) {
            var b = nodeBoxMap[ids[j]];
            var bx = b.x + b.w / 2, by = b.y + b.h / 2;
            if (Math.abs(ax - bx) < 14 && Math.abs(ay - by) < 14) return true;
            var ox = Math.max(0, Math.min(a.x + a.w, b.x + b.w) - Math.max(a.x, b.x));
            var oy = Math.max(0, Math.min(a.y + a.h, b.y + b.h) - Math.max(a.y, b.y));
            var minArea = Math.min(a.w * a.h, b.w * b.h);
            if (minArea > 0 && (ox * oy) / minArea > 0.35) return true;
          }
        }
        return false;
      }

      function mountSvgGeometry() {
        var svg = svgHost.querySelector("svg");
        if (!svg) return false;
        if (!hasUsableLayout()) return false;

        var vb = svg.viewBox && svg.viewBox.baseVal;
        var w = (vb && vb.width > 0) ? vb.width : (svg.getBoundingClientRect().width || 0);
        var h = (vb && vb.height > 0) ? vb.height : (svg.getBoundingClientRect().height || 0);
        if (w < 40 || h < 20) return false;
        worldSize.w = w;
        worldSize.h = h;

        // Lock SVG at exact 1:1 natural user-unit pixels inside .wsv-cam-world
        svg.style.width = w + "px";
        svg.style.height = h + "px";
        svg.style.maxWidth = "none";
        world.style.width = w + "px";
        world.style.height = h + "px";

        // Reset camera temporarily to identity to measure exact 1:1 SVG node bounding boxes
        var prevT = world.style.transform;
        world.classList.remove("wsv-cam-anim");
        world.style.transform = "none";
        var wr = world.getBoundingClientRect();

        nodeBoxMap = Object.create(null);
        nativeTargets = Object.create(null);
        targetIds.forEach(function (id) {
          var hostG = findNodeHost(svg, id, type), entry = tileMap[id];
          if (!hostG) {
            if (!warnedIds.has(id)) { warnedIds.add(id); console.warn("ws:view unresolved target: " + id); }
            return;
          }
          var shape = hostG.querySelector("rect.label-container, rect.basic, polygon.label-container") || hostG;
          var r = shape.getBoundingClientRect();
          if (r.width <= 0 || r.height <= 0) return;
          var box = { x: r.left - wr.left, y: r.top - wr.top, w: r.width, h: r.height };
          nodeBoxMap[id] = box;
          if (flow && entry) {
            entry.hostG = hostG;
            hostG.classList.add("wsv-slot-host");
            entry.itemEl.style.left = box.x + "px";
            entry.itemEl.style.top = box.y + "px";
            entry.itemEl.style.width = box.w + "px";
            entry.itemEl.style.height = box.h + "px";
          } else if (!flow) {
            hostG.classList.add("wsv-native-target");
            hostG.setAttribute("data-wsv-target", id);
            hostG.setAttribute("tabindex", "0");
            hostG.setAttribute("role", "button");
            hostG.setAttribute("aria-label", id);
            function activate(ev) {
              if (isChipEvent(ev)) return;
              ev.stopPropagation();
              if (hasBeats) {
                var idx = beatItems.findIndex(function (bi) { return bi.spec.focus.indexOf(id) !== -1; });
                if (idx >= 0) selectBeat(idx, true);
              } else { activeNodeId = activeNodeId === id ? "" : id; refreshFocusState(true); }
            }
            hostG.addEventListener("click", activate);
            hostG.addEventListener("keydown", function (ev) { if (ev.key === "Enter" || ev.key === " ") { ev.preventDefault(); activate(ev); } });
            var shapes = hostG.matches("rect, polygon, path, circle, ellipse") ? [hostG] : Array.from(hostG.querySelectorAll("rect, polygon, path, circle, ellipse"));
            nativeTargets[id] = { el: hostG, active: false, shapes: shapes.map(function (el) {
              return { el: el, fillable: getComputedStyle(el).fill !== "none",
                values: ["stroke", "stroke-width", "fill"].map(function (key) { return el.style.getPropertyValue(key); }),
                priority: ["stroke", "stroke-width", "fill"].map(function (key) { return el.style.getPropertyPriority(key); }) };
            }) };
          }
        });

        world.style.transform = prevT;

        if (isDegenerateLayout()) {
          slotLayer.style.visibility = "hidden";
          return false;
        }

        // Parse Mermaid 11 flowchart edges for animated flow & hover highlight
        edges = [];
        Array.prototype.forEach.call(svg.querySelectorAll('path[data-edge="true"], path.flowchart-link'), function (p) {
          var ep = parseEdgeEndpoints(p.getAttribute("data-id") || p.id, knownNodeIds);
          if (ep) edges.push({ path: p, from: ep.from, to: ep.to });
        });

        slotLayer.style.visibility = "";
        hasValidRender = true;
        degenerateRetries = 0;

        rebuildMinimap();
        refreshFocusState(false);
        var initFocus = getFocusedIds();
        if (camMode === "fit") applyFitOverview(false);
        else if (initFocus.length) focusCameraOn(initFocus, false);
        else fitAll(false);
        return true;
      }

      function renderDiagram() {
        var mm = global.mermaid;
        if (!mm) {
          svgHost.innerHTML = '<div class="wsv-mmd-err"><div class="wsv-mmd-err-title">Mermaid 런타임 없음</div></div>';
          return Promise.resolve();
        }
        // Defer Mermaid rendering while iframe/panel is hidden or 0x0:
        // Mermaid htmlLabels measure as 0x0 when Chromium has no layout box, causing Dagre to stack all nodes at (0,0).
        if (!hasUsableLayout()) {
          renderPending = true;
          slotLayer.style.visibility = "hidden";
          return Promise.resolve();
        }
        if (isRendering) {
          renderPending = true;
          return Promise.resolve();
        }
        isRendering = true;
        renderPending = false;

        return enqueueMermaid(function () {
          if (!hasUsableLayout()) {
            isRendering = false;
            renderPending = true;
            return;
          }
          var dark = isDarkTheme();
          var palette = resolvePalette(dark);
          var font = getComputedStyle(doc.body).fontFamily || "system-ui, sans-serif";
          mm.initialize(flow ? buildMermaidConfig(dark, palette, font) : sharedMermaid.config("card"));
          var id = "wsvm" + (++mmdSeq);
          return Promise.resolve()
            .then(function () { return mm.render(id, preparedSrc); })
            .then(function (res) {
              svgHost.innerHTML = res.svg;
              if (res.bindFunctions) res.bindFunctions(svgHost);
              var ok = mountSvgGeometry();
              if (!ok && degenerateRetries < 3) {
                degenerateRetries++;
                renderPending = true;
                setTimeout(function () {
                  if (renderPending && hasUsableLayout()) renderDiagram();
                }, 90 * degenerateRetries);
              }
            }, function (err) {
              var msg = String(err && err.message ? err.message : err || "Mermaid render error");
              var key = doc.querySelector('meta[name="wb-doc-key"]');
              if (key && global.parent !== global) global.parent.postMessage({
                wbDoc: "mermaid-error", docKey: key.content, error: msg.split("\n")[0].slice(0, 240)
              }, "*");
              svgHost.innerHTML = '<div class="wsv-mmd-err"><div class="wsv-mmd-err-title">Mermaid 구문 오류: ' +
                msg.replace(/</g, "&lt;") + "</div><pre>" + spec.source.replace(/</g, "&lt;") + "</pre></div>";
            })
            .then(function () {
              isRendering = false;
              var stray = doc.getElementById("d" + id);
              if (stray && stray.parentNode) stray.parentNode.removeChild(stray);
              if (renderPending && hasUsableLayout() && degenerateRetries < 3) {
                renderDiagram();
              }
            });
        });
      }

      var intersectsViewport = true;
      function syncMotion() {
        shell.toggleAttribute("data-wsv-paused", !intersectsViewport || !hasUsableLayout());
      }
      function onLayoutRevealOrResize() {
        syncMotion();
        var cw = viewport.clientWidth, ch = viewport.clientHeight;
        if (cw < 32 || ch < 32 || !hasUsableLayout()) return;
        if ((!hasValidRender || renderPending) && degenerateRetries < 3) {
          lastW = cw;
          lastH = ch;
          renderDiagram();
          return;
        }
        if (Math.abs(cw - lastW) > 6 || Math.abs(ch - lastH) > 6) {
          lastW = cw;
          lastH = ch;
          rebuildMinimap();
          var curFocus = getFocusedIds();
          if (camMode === "fit") applyFitOverview(true);
          else if (curFocus.length) focusCameraOn(curFocus, true);
          else fitAll(true);
          positionGlassPopover();
        }
      }

      var lastW = 0, lastH = 0;

      // Live ResizeObserver: handles 0 -> >0 reveal (collapsed panel/iframe) AND narrow <-> wide switches
      if (typeof ResizeObserver !== "undefined") {
        var ro = new ResizeObserver(onLayoutRevealOrResize);
        ro.observe(viewport);
        cleanups.push(function () { ro.disconnect(); });
      }

      // IntersectionObserver & visibility/window resize safety nets for display:none / 0x0 iframe reveals
      if (typeof IntersectionObserver !== "undefined") {
        var ioVis = new IntersectionObserver(function (entries) {
          intersectsViewport = entries.some(function (e) { return e.isIntersecting; });
          syncMotion();
          if (intersectsViewport) onLayoutRevealOrResize();
        }, { threshold: 0.01 });
        ioVis.observe(viewport);
        cleanups.push(function () { ioVis.disconnect(); });
      }

      function onVisOrWinResize() { onLayoutRevealOrResize(); }
      global.addEventListener("resize", onVisOrWinResize);
      doc.addEventListener("visibilitychange", onVisOrWinResize);
      cleanups.push(function () {
        global.removeEventListener("resize", onVisOrWinResize);
        doc.removeEventListener("visibilitychange", onVisOrWinResize);
      });

      if (doc.fonts && doc.fonts.ready) {
        doc.fonts.ready.then(function () {
          if (!hasValidRender && hasUsableLayout()) renderDiagram();
          else if (hasValidRender && hasUsableLayout() && isDegenerateLayout() && degenerateRetries < 3) {
            hasValidRender = false;
            renderDiagram();
          }
        });
      }

      // ESC dismisses floating detail popover
      function onEsc(ev) {
        if (termState.anchorEl || popovers.some(function (p) { return !p.el.hidden; })) return;
        if (!ev.defaultPrevented && shell.contains(doc.activeElement) && !(zoomState.overlay && !zoomState.overlay.hidden) && ev.key === "Escape" && activeNodeId && !hasBeats) {
          ev.preventDefault();
          activeNodeId = "";
          refreshFocusState(true);
        }
      }
      doc.addEventListener("keydown", onEsc);
      cleanups.push(function () { doc.removeEventListener("keydown", onEsc); });

      mermaidControllers.push({ el: shell, render: renderDiagram, focus: function (snapshot) {
        focusedMode = true;
        activeNodeId = typeof snapshot.activeNodeId === "string" ? snapshot.activeNodeId : "";
        activeSceneIdx = Number.isInteger(snapshot.activeSceneIndex) && spec.scenes[snapshot.activeSceneIndex] ? snapshot.activeSceneIndex : (spec.scenes.length ? 0 : -1);
        activeBeatIdx = Number.isInteger(snapshot.activeBeatIndex) && spec.beats[snapshot.activeBeatIndex] ? snapshot.activeBeatIndex : (hasBeats ? 0 : -1);
        var expand = camBar.querySelector('[data-cam="zoom"]');
        expand.textContent = "⤡";
        expand.title = viewT("js.wb.view.cam.exit_fullscreen");
        expand.setAttribute("aria-label", expand.title);
        camMode = "fit";
        refreshFocusState(false);
        rebuildMinimap();
        fitAll(false);
        focusShell();
        return renderDiagram();
      } });
      return shell;
    }

    function sync() {
      watchers.forEach(function (fn) { fn(); });
    }

    compileChildren(srcRoot, viewEl);
    attachTermInteractions();
    mountTarget.innerHTML = "";
    mountTarget.appendChild(viewEl);
    hydrateViewMath(viewEl);
    sync();

    function applyViewViewportTop(top) {
      articleControllers.forEach(function (artCtx) { artCtx.updateSticky(top); });
    }
    if (currentViewportTop !== null && articleControllers.length) {
      applyViewViewportTop(currentViewportTop);
    }

    var readyPromise = Promise.all(mermaidControllers.map(function (c) { return c.render(); })).then(function () {
      sync();
      if (currentViewportTop !== null && articleControllers.length) applyViewViewportTop(currentViewportTop);
    });

    function onDocClick(ev) {
      var closed = false;
      popovers.forEach(function (e) { if (!e.el.hidden && e.stateKey) { state[e.stateKey] = ""; closed = true; } });
      if (closed) sync();
      if (termState.anchorEl) {
        var t = ev && ev.target;
        var insideTerm = t && t.closest && (t.closest(".wsv-term-chip") || t.closest(".wsv-term-popover") || t.closest(".wsv-term-inline-card"));
        if (!insideTerm) closeTermPopover();
      }
    }
    function onDocKey(ev) {
      if (ev.key !== "Escape") return;
      var closed = false;
      popovers.forEach(function (e) { if (!e.el.hidden && e.stateKey) { state[e.stateKey] = ""; closed = true; } });
      if (closed) { ev.preventDefault(); sync(); }
      if (termState.anchorEl) { ev.preventDefault(); closeTermPopover(); }
    }
    doc.addEventListener("click", onDocClick);
    doc.addEventListener("keydown", onDocKey);

    var instance = {
      el: viewEl,
      state: state,
      diagrams: mermaidControllers,
      ready: readyPromise,
      sync: sync,
      setViewportTop: applyViewViewportTop,
      rerenderMermaid: function () { return Promise.all(mermaidControllers.map(function (c) { return c.render(); })).then(sync); },
      destroy: function () {
        closeTermPopover();
        doc.removeEventListener("click", onDocClick);
        doc.removeEventListener("keydown", onDocKey);
        cleanups.forEach(function (fn) { try { fn(); } catch (e) { /* noop */ } });
        var i = activeViews.indexOf(instance);
        if (i !== -1) activeViews.splice(i, 1);
      }
    };
    activeViews.push(instance);
    return instance;
  }


  function refreshTheme() {
    return Promise.all(activeViews.map(function (v) { return v.rerenderMermaid(); }));
  }

  function setViewportTop(top) {
    currentViewportTop = (typeof top === "number" && isFinite(top)) ? top : null;
    activeViews.forEach(function (v) {
      if (v && typeof v.setViewportTop === "function") v.setViewportTop(currentViewportTop);
    });
  }

  function focusDiagram(snapshot) {
    if (!snapshot || !Number.isInteger(snapshot.diagramIndex) || snapshot.diagramIndex < 0) return Promise.resolve(false);
    var shell = doc.querySelectorAll(".wsv-canvas-shell")[snapshot.diagramIndex];
    var view = activeViews.find(function (v) { return v.diagrams.some(function (c) { return c.el === shell; }); });
    if (!view) return Promise.resolve(false);
    var controller = view.diagrams.find(function (c) { return c.el === shell; });
    var origShellParent = shell.parentNode, origShellNext = shell.nextSibling;
    var origViewParent = view.el.parentNode, origViewNext = view.el.nextSibling;
    // Moving DOM within this fresh document preserves its listeners and view
    // bindings. The original host iframe remains mounted and untouched.
    view.el.appendChild(shell);
    shell.classList.add("wsv-focused-diagram");
    view.el.classList.add("wsv-focus-root");
    doc.body.appendChild(view.el);
    rootEl.classList.add("wsv-focused");
    if (snapshot.state && typeof snapshot.state === "object" && !Array.isArray(snapshot.state)) {
      Object.keys(snapshot.state).forEach(function (key) {
        view.state[key] = snapshot.state[key];
      });
      view.sync();
    }
    return Promise.resolve(view.ready).then(function () {
      return controller.focus(snapshot);
    }).then(function () {
      view.sync();
      return true;
    }).then(null, function () {
      rootEl.classList.remove("wsv-focused");
      view.el.classList.remove("wsv-focus-root");
      shell.classList.remove("wsv-focused-diagram");
      if (origShellParent && origShellParent.insertBefore) {
        origShellParent.insertBefore(shell, (origShellNext && origShellNext.parentNode === origShellParent) ? origShellNext : null);
      }
      if (origViewParent && origViewParent.insertBefore) {
        origViewParent.insertBefore(view.el, (origViewNext && origViewNext.parentNode === origViewParent) ? origViewNext : null);
      }
      return false;
    });
  }

  new MutationObserver(function (muts) {
    var themeChanged = false;
    var maxChanged = false;
    for (var i = 0; i < muts.length; i++) {
      if (muts[i].attributeName === "data-theme") themeChanged = true;
      else if (muts[i].attributeName === "data-wb-max") maxChanged = true;
    }
    if (themeChanged) refreshTheme();
    if (maxChanged) setViewportTop(rootEl.hasAttribute("data-wb-max") ? null : currentViewportTop);
  }).observe(rootEl, { attributes: true, attributeFilter: ["data-theme", "data-wb-max"] });

  Array.prototype.forEach.call(doc.querySelectorAll('script[type="text/ws-view"][data-wsv-escape]'), function (source) {
    var target = doc.createElement("div");
    target.className = "wsv-mount";
    source.parentNode.insertBefore(target, source.nextSibling);
    var escape = source.getAttribute("data-wsv-escape");
    createView(source.textContent.split(escape).join("<"), target);
  });

  global.WsView = {
    mount: createView,
    refreshTheme: refreshTheme,
    setViewportTop: setViewportTop,
    focusDiagram: focusDiagram,
    evalExpr: evalExpr
  };
})(window);
