(function (global) {
  "use strict";

  var doc = document;
  var rootEl = doc.documentElement;
  var mmdSeq = 0;
  var activeViews = [];

  var VIEW_I18N = {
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
    var pinned = rootEl.getAttribute("data-theme");
    if (pinned) return pinned === "dark";
    return !!(global.matchMedia && global.matchMedia("(prefers-color-scheme: dark)").matches);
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

  function expandSelfClosing(html) {
    return html.replace(/<((?:ws|v):[a-z][a-z0-9-]*)(\b[^>]*?)\/>/gi, "<$1$2></$1>");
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

    return {
      html: expandSelfClosing(replaced),
      mmdBlocks: mmdBlocks
    };
  }

  var DANGEROUS_TAGS = new Set("script iframe object embed style link form base meta template".split(" "));
  var SAFE_TAGS = new Set("a abbr b blockquote br button caption code col colgroup dd del details div dl dt em figcaption figure h1 h2 h3 h4 h5 h6 hr i img kbd li mark ol p pre s samp small span strong sub summary sup table tbody td th thead time tr u ul var".split(" "));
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
    var cleanups = [];

    var viewEl = doc.createElement("div");
    viewEl.className = "wsv-view";

    function toneClass(tone) {
      var valid = ["default", "blue", "amber", "green", "purple", "red", "muted"];
      var t = (tone || "default").toLowerCase();
      return "wsv-tone-" + (valid.indexOf(t) !== -1 ? t : "default");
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
      var frag = new DOMParser().parseFromString(expandSelfClosing(htmlStr || ""), "text/html");
      compileChildren(frag.body, destEl);
    }

    function compileElement(el, prevSibling) {
      var tag = el.tagName.toLowerCase();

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
      var svgTag = ["svg", "path", "circle", "rect", "line", "polyline"].indexOf(tag) !== -1;
      if (!SAFE_TAGS.has(tag) && !(svgTag && inChip)) {
        var fragment = doc.createDocumentFragment();
        compileChildren(el, fragment);
        return fragment;
      }
      var clone = svgTag ? doc.createElementNS("http://www.w3.org/2000/svg", tag) : doc.createElement(tag);
      Array.prototype.forEach.call(el.attributes, function (a) {
        var key = a.name.toLowerCase(), value = a.value;
        if (/^on/.test(key) || key === "style" || key === "srcdoc") return;
        if (key === "data-wb-nav" || key === "data-wb-topic" || key === "data-kind" || key === "data-missing") {
          if (chip) clone.setAttribute(key, value);
          return;
        }
        if (key === "href" || key === "src") {
          if (safeURL(value) && (key !== "href" || value.charAt(0) !== "#" || !el.classList.contains("wbref") || chip)) clone.setAttribute(key, value);
          return;
        }
        if (key === "class") {
          var classes = value.split(/\s+/).filter(function (c) {
            if (/^(?:wbref(?:-ico|-lbl)?|is-paired|is-inline)$/.test(c)) return !!inChip;
            return /^(?:wsv-mono|wsv-muted)$/.test(c);
          });
          if (classes.length) clone.setAttribute("class", classes.join(" "));
          return;
        }
        if (/^(?:title|alt|width|height|colspan|rowspan|scope|start|reversed|open|type|disabled|aria-[a-z-]+)$/.test(key) ||
            (chip && /^(?:role|tabindex)$/.test(key)) ||
            (svgTag && inChip && /^(?:viewbox|d|cx|cy|r|x|y|x1|x2|y1|y2|rx|ry|points|fill|stroke|stroke-width)$/.test(key))) {
          clone.setAttribute(key === "viewbox" ? "viewBox" : key, value);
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

      // Top-right quiet corner toolbar: conditional reset pill (only when panned) + explicit zoom modal
      var camBar = doc.createElement("div");
      camBar.className = "wsv-cam-bar";
      camBar.innerHTML =
        '<button type="button" class="wsv-cam-btn" data-cam="reset" hidden title="초기 위치로 복귀">초기 위치</button>' +
        '<button type="button" class="wsv-cam-btn" data-cam="zoom" title="정적 확대 보기">⤢ 확대</button>';
      main.appendChild(camBar);
      var resetBtn = camBar.querySelector('[data-cam="reset"]');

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
      var camMode = "100"; // "100" (default crisp 1:1) | "fit" (bird's-eye overview)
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
        var vx = Math.max(0, Math.min(worldSize.w, -cam.tx));
        var vy = Math.max(0, Math.min(worldSize.h, -cam.ty));
        var vwClamped = Math.max(16, Math.min(worldSize.w - vx, vw));
        var vhClamped = Math.max(16, Math.min(worldSize.h - vy, vh));
        mmVpRect.setAttribute("x", vx.toFixed(1));
        mmVpRect.setAttribute("y", vy.toFixed(1));
        mmVpRect.setAttribute("width", vwClamped.toFixed(1));
        mmVpRect.setAttribute("height", vhClamped.toFixed(1));
      }

      function rebuildMinimap() {
        var SVG_NS = "http://www.w3.org/2000/svg";
        var vw = viewport.clientWidth, vh = viewport.clientHeight;
        var pad = computePadding();
        overflows = camMode === "100" && (
          (worldSize.w > vw - pad.x * 2 + 4) ||
          (worldSize.h > vh - pad.top - pad.bottom + 4)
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
        if (camMode === "100") {
          var clamped = clampPan(cam.tx, cam.ty);
          cam.tx = clamped.tx;
          cam.ty = clamped.ty;
          cam.k = 1;
          world.classList.toggle("wsv-cam-anim", !!(animate && !reducedMotion));
          world.style.transform = "translate3d(" + cam.tx.toFixed(1) + "px, " + cam.ty.toFixed(1) + "px, 0)";
          resetBtn.hidden = !(overflows && manuallyPanned);
          updateMinimapViewport();
        } else {
          world.classList.toggle("wsv-cam-anim", !!(animate && !reducedMotion));
          world.style.transform = "translate3d(" + cam.tx.toFixed(1) + "px, " + cam.ty.toFixed(1) + "px, 0) scale(" + cam.k.toFixed(4) + ")";
          resetBtn.hidden = true;
        }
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
      viewport.addEventListener("pointerdown", function (ev) {
        if (ev.button !== 0 || ev.target.closest(".wsv-tile, .wsv-native-target, button, .wbref")) return;
        focusShell();
        if (!overflows || camMode !== "100") {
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
        cam.tx = viewport.clientWidth / 2 - wx;
        cam.ty = viewport.clientHeight / 2 - wy;
        applyCam(animate);
      }
      minimapEl.addEventListener("pointerdown", function (ev) {
        if (ev.button !== 0) return;
        ev.stopPropagation();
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
          var focused = getFocusedIds();
          if (focused.length) focusCameraOn(focused, true);
          else fitAll(true);
        } else if (act === "zoom") {
          openZoomPreview(world, worldSize.w, worldSize.h, spec.attrs.title || "다이어그램 정적 확대");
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
        if (!ev.defaultPrevented && shell.contains(doc.activeElement) && !(zoomState.overlay && !zoomState.overlay.hidden) && ev.key === "Escape" && activeNodeId && !hasBeats) {
          activeNodeId = "";
          refreshFocusState(true);
        }
      }
      doc.addEventListener("keydown", onEsc);
      cleanups.push(function () { doc.removeEventListener("keydown", onEsc); });

      mermaidControllers.push({ render: renderDiagram });
      return shell;
    }

    function sync() {
      watchers.forEach(function (fn) { fn(); });
    }

    compileChildren(srcRoot, viewEl);
    mountTarget.innerHTML = "";
    mountTarget.appendChild(viewEl);
    sync();

    var readyPromise = Promise.all(mermaidControllers.map(function (c) { return c.render(); })).then(function () { sync(); });

    function onDocClick() {
      var closed = false;
      popovers.forEach(function (e) { if (!e.el.hidden && e.stateKey) { state[e.stateKey] = ""; closed = true; } });
      if (closed) sync();
    }
    function onDocKey(ev) {
      if (ev.key !== "Escape") return;
      var closed = false;
      popovers.forEach(function (e) { if (!e.el.hidden && e.stateKey) { state[e.stateKey] = ""; closed = true; } });
      if (closed) sync();
    }
    doc.addEventListener("click", onDocClick);
    doc.addEventListener("keydown", onDocKey);

    var instance = {
      el: viewEl,
      state: state,
      ready: readyPromise,
      sync: sync,
      rerenderMermaid: function () { return Promise.all(mermaidControllers.map(function (c) { return c.render(); })).then(sync); },
      destroy: function () {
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

  new MutationObserver(function (muts) {
    for (var i = 0; i < muts.length; i++) {
      if (muts[i].attributeName === "data-theme") { refreshTheme(); break; }
    }
  }).observe(rootEl, { attributes: true, attributeFilter: ["data-theme"] });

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
    evalExpr: evalExpr
  };
})(window);
