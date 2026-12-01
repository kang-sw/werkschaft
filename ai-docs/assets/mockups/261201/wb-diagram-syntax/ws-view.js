/* ==========================================================================
   ws-view.js — Reactive Runtime & Mermaid Bridge for <ws:view> Whiteboard DSL
   Parses real <ws:view> + <v:...> templates from <script type="text/ws-view">
   blocks and mounts live interactive DOM with Mermaid 11.17.2 integration.
   ========================================================================== */
(function (global) {
  "use strict";

  var doc = document;
  var rootEl = doc.documentElement;
  var mmdSeq = 0;
  var activeViews = [];

  // ---- 1. Color & Mermaid Editorial Semantic Config (from mermaid-init.js) --

  var FALLBACK = {
    dark: {
      bg: "#141518", fg: "#e7e7e4", card: "#1e2024", muted: "#2b2d32", mutedFg: "#a2a6ad",
      primary: "#7aa2ff", primaryFg: "#0c1424", now: "#243457", onNow: "#d3defb",
      ok: "#6cc39a", fail: "#f0797e", warn: "#e0a36c", hot: "#fb923c", technical: "#26385e",
      announced: "#1f4433", onAnnounced: "#c6ead6", phThink: "#3d2f6b", onPhThink: "#ddd3fb"
    },
    light: {
      bg: "#f3f3f0", fg: "#1b1d21", card: "#ffffff", muted: "#e9e8e3", mutedFg: "#5f646b",
      primary: "#2b62d9", primaryFg: "#ffffff", now: "#2b62d9", onNow: "#ffffff",
      ok: "#1d7348", fail: "#c0262d", warn: "#c27a00", hot: "#d95d16", technical: "#2457c5",
      announced: "#1d7348", onAnnounced: "#ffffff", phThink: "#6a4fc4", onPhThink: "#ffffff"
    }
  };

  function parseColor(s) {
    var h = /^#([0-9a-f]{6})$/i.exec(String(s || "").trim());
    if (h) {
      return [
        parseInt(h[1].slice(0, 2), 16),
        parseInt(h[1].slice(2, 4), 16),
        parseInt(h[1].slice(4, 6), 16),
        1
      ];
    }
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
    var a = parseColor(fg);
    var b = parseColor(bg);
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
    var tone = dark ? "dark" : "light";
    var fb = FALLBACK[tone];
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
      bg: c("--wb-bg", "bg"),
      fg: c("--wb-fg", "fg"),
      card: c("--wb-card", "card"),
      muted: c("--wb-muted", "muted"),
      mutedFg: c("--wb-muted-fg", "mutedFg"),
      primary: c("--wb-primary", "primary"),
      primaryFg: c("--wb-primary-fg", "primaryFg"),
      now: c("--wb-now", "now"),
      onNow: c("--wb-on-now", "onNow"),
      ok: c("--wb-ok", "ok"),
      fail: c("--wb-fail", "fail"),
      warn: c("--wb-warn", "warn"),
      hot: c("--wb-hot", "hot"),
      technical: c("--wb-technical", "technical"),
      announced: c("--wb-announced", "announced"),
      onAnnounced: c("--wb-on-announced", "onAnnounced"),
      phThink: c("--wb-ph-think", "phThink"),
      onPhThink: c("--wb-on-ph-think", "onPhThink")
    };
    doc.body.removeChild(probe);
    return p;
  }

  function buildMermaidConfig(dark, p, font) {
    var container = dark ? "#15171c" : mix(p.bg, p.card, 0.68);
    var clusterBase = p.card;
    var nodeBg = dark ? "#23262c" : p.muted;
    var line = alpha(p.fg, dark ? 0.12 : 0.16);
    var lineStrong = alpha(p.fg, dark ? 0.12 : 0.28);
    var divider = mix(p.fg, nodeBg, dark ? 0.16 : 0.14);

    var cluster = mix(p.primary, clusterBase, dark ? 0.08 : 0.05);
    var actor = mix(p.primary, nodeBg, dark ? 0.20 : 0.14);
    var classBorder = mix(p.primary, container, dark ? 0.34 : 0.28);
    var noteBg = dark ? mix(p.warn, "#23201b", 0.15) : mix(p.warn, "#fcfaf4", 0.14);
    var noteBorder = mix(p.warn, container, dark ? 0.52 : 0.55);
    var decBg = mix(p.warn, nodeBg, dark ? 0.14 : 0.12);
    var decBorder = mix(p.warn, container, 0.45);
    var dbBg = mix(p.technical, nodeBg, dark ? 0.35 : 0.10);
    var dbBorder = mix(p.primary, container, dark ? 0.42 : 0.38);
    var actBg = mix(p.primary, container, dark ? 0.25 : 0.18);
    var loopBg = mix(p.phThink, nodeBg, dark ? 0.34 : 0.14);
    var loopBorder = mix(p.phThink, container, dark ? 0.72 : 0.50);
    var edge = mix(p.fg, p.mutedFg, 0.30);
    var edgeLabelBg = container;
    var clusterBorder = classBorder;
    var headText = dark ? p.onNow : p.primary;
    var edgeLabelBorder = mix(p.primary, container, dark ? 0.28 : 0.24);
    var actorBorder = mix(p.primary, container, dark ? 0.52 : 0.48);
    var actorLine = mix(p.primary, p.mutedFg, 0.35);
    var loopStroke = mix(p.phThink, p.mutedFg, dark ? 0.65 : 0.45);
    var stateDiv = mix(p.primary, p.mutedFg, 0.42);

    var nr = ':not(.statediagram-note):not([id*="classId-"]):not([id*="entity-"])';
    var css = [
      ".flowchart-link,.edgePath .path,.relation,.transition,.relationshipLine,.messageLine0,.messageLine1{stroke:" + edge + " !important;stroke-width:1.45px;}",
      ".messageLine1,.edge-pattern-dashed,.dashed-line{stroke-dasharray:5 4 !important;}",
      'marker.flowchart-v2 .arrowMarkerPath,.arrowheadPath,[id$="-barbEnd"] path,[id$="-arrowhead"] path,[id$="-filled-head"] path,[id$="-solidTopArrowHead"] path,[id$="-solidBottomArrowHead"] path{fill:' + edge + " !important;stroke:" + edge + " !important;}",
      ".edgeLabel,.edgeLabel p,.edgeLabel span,.labelBkg,.relationshipLabelBox{background:" + edgeLabelBg + " !important;background-color:" + edgeLabelBg + " !important;color:" + p.fg + " !important;opacity:1 !important;}",
      ".edgeLabel .labelBkg:not(:has(> .edgeLabel:empty)){padding:2px 7px !important;border-radius:999px !important;border:1px solid " + edgeLabelBorder + " !important;}",
      'g.edgeLabel:has(> .label > foreignObject[width="0"]),.edgeLabel .labelBkg:has(> .edgeLabel:empty),.edgeLabel foreignObject[width="0"],.edgeLabel foreignObject[height="0"]{display:none !important;padding:0 !important;border:0 !important;background:transparent !important;}',
      ".edgeLabel,.edgeLabel p,.edgeLabel span{font-size:11.5px !important;line-height:1.35 !important;color:" + p.fg + " !important;fill:" + p.fg + " !important;}",
      ".edgeLabel rect,.relationshipLabelBox rect,.labelBox+rect{fill:" + edgeLabelBg + " !important;opacity:1 !important;}",
      ".node" + nr + " rect.label-container,.node" + nr + " circle.label-container,.node" + nr + " ellipse.label-container{fill:" + nodeBg + ";stroke:" + lineStrong + ";stroke-width:1px;}",
      ".node" + nr + " rect.basic{rx:9px;ry:9px;}",
      '.node:not([id*="classId-"]):not([id*="entity-"]) polygon.label-container:not([points^="0,0 "]){fill:' + decBg + ";stroke:" + decBorder + ";stroke-width:1px;}",
      ".node" + nr + " path.label-container{fill:" + dbBg + ";stroke:" + dbBorder + ";stroke-width:1px;}",
      ".node.store rect,.node.store polygon,.node.store circle,.node.store ellipse,.node.store path{fill:" + p.now + " !important;}",
      ".node .label,.nodeLabel,.node .label text{color:" + p.fg + ";fill:" + p.fg + ";font-size:12.5px;}",
      ".node.store .label,.node.store .nodeLabel{color:" + p.onNow + " !important;fill:" + p.onNow + " !important;}",
      ".cluster rect{fill:" + cluster + " !important;stroke:" + clusterBorder + " !important;stroke-width:1px !important;rx:11px;ry:11px;}",
      ".cluster-label .nodeLabel,.cluster-label text,.cluster-label span,.cluster-label p{color:" + p.primary + " !important;fill:" + p.primary + " !important;font-size:12px !important;font-weight:600 !important;}",
      ".statediagram-state rect.basic{fill:" + nodeBg + ";stroke:" + lineStrong + ";stroke-width:1px;rx:9px;ry:9px;}",
      ".statediagram-cluster rect.outer{fill:" + cluster + " !important;stroke:" + clusterBorder + " !important;stroke-width:1px !important;rx:11px;ry:11px;}",
      ".statediagram-cluster rect.inner{fill:" + cluster + " !important;stroke:" + divider + " !important;stroke-width:0.8px !important;}",
      ".statediagram-cluster-alt rect.divider{fill:" + cluster + " !important;stroke:" + stateDiv + " !important;stroke-width:1px !important;stroke-dasharray:6 4 !important;}",
      ".node circle.state-start{fill:" + p.ok + " !important;stroke:" + container + " !important;stroke-width:2px !important;}",
      ".node circle.state-end{fill:" + p.hot + " !important;stroke:" + container + " !important;stroke-width:2px !important;}",
      ".end-state-inner{fill:" + p.hot + " !important;stroke:none !important;}",
      '[id*="-state-"][id*="_end-"] .outer-path path:nth-child(1){fill:' + container + " !important;stroke:none !important;}",
      '[id*="-state-"][id*="_end-"] .outer-path path:nth-child(2){fill:none !important;stroke:' + p.hot + " !important;stroke-width:1.6px !important;}",
      '[id*="-state-"][id*="_end-"] .outer-path path:nth-child(3){fill:' + p.hot + " !important;stroke:none !important;}",
      ".node.statediagram-note .outer-path path:first-child,.statediagram-note rect{fill:" + noteBg + " !important;stroke:none !important;}",
      ".node.statediagram-note .outer-path path:nth-child(2){fill:none !important;stroke:" + noteBorder + " !important;stroke-width:1px !important;}",
      "rect.actor{fill:" + actor + ";stroke:" + actorBorder + ";stroke-width:1.35px;rx:9px;ry:9px;}",
      "text.actor,text.actor>tspan{fill:" + headText + " !important;font-weight:600 !important;font-size:12.5px !important;}",
      "line.actor-line{stroke:" + actorLine + " !important;stroke-width:1px !important;stroke-dasharray:4 4 !important;}",
      ".activation0,.activation1,.activation2{fill:" + actBg + " !important;stroke:" + p.primary + " !important;stroke-width:1px !important;}",
      ".loopLine{stroke:" + loopStroke + " !important;stroke-width:1.15px !important;stroke-dasharray:4 3 !important;fill:none !important;}",
      "polygon.labelBox{fill:" + loopBg + " !important;stroke:" + loopBorder + " !important;stroke-width:1px !important;}",
      "text.labelText,text.labelText>tspan{fill:" + p.fg + " !important;font-weight:600 !important;font-size:11.5px !important;}",
      "text.loopText,text.loopText>tspan{fill:" + p.mutedFg + " !important;font-size:11.5px !important;font-weight:500 !important;}",
      "text.messageText{fill:" + p.fg + " !important;font-size:12px !important;}",
      "rect.note{fill:" + noteBg + " !important;stroke:" + noteBorder + " !important;stroke-width:1px !important;rx:6px;ry:6px;}",
      "text.noteText,text.noteText>tspan{fill:" + p.fg + " !important;font-size:11.5px !important;}",
      ".sequenceNumber{fill:" + p.primaryFg + " !important;font-weight:600 !important;font-size:10.5px !important;}"
    ].join("");

    return {
      startOnLoad: false,
      securityLevel: "strict",
      theme: "base",
      darkMode: dark,
      fontFamily: font,
      suppressErrorRendering: true,
      flowchart: { htmlLabels: true, curve: "basis", nodeSpacing: 34, rankSpacing: 36, padding: 13 },
      sequence: { mirrorActors: false, useMaxWidth: true, actorMargin: 44, boxMargin: 8, noteMargin: 10, messageMargin: 36 },
      themeVariables: {
        darkMode: dark,
        background: container,
        fontFamily: font,
        fontSize: "13px",
        primaryColor: nodeBg, primaryTextColor: p.fg, primaryBorderColor: lineStrong,
        secondaryColor: actBg, secondaryTextColor: p.fg, secondaryBorderColor: p.primary,
        tertiaryColor: cluster, tertiaryTextColor: p.fg, tertiaryBorderColor: clusterBorder,
        mainBkg: nodeBg, nodeBkg: nodeBg, nodeBorder: lineStrong, nodeTextColor: p.fg, textColor: p.fg, titleColor: p.fg,
        clusterBkg: cluster, clusterBorder: clusterBorder,
        lineColor: edge, edgeLabelBackground: edgeLabelBg,
        actorBkg: actor, actorBorder: actorBorder, actorTextColor: headText, actorLineColor: actorLine,
        signalColor: edge, signalTextColor: p.fg,
        activationBkgColor: actBg, activationBorderColor: p.primary,
        labelBoxBkgColor: loopBg, labelBoxBorderColor: loopBorder, labelTextColor: p.fg, loopTextColor: p.mutedFg,
        noteBkgColor: noteBg, noteBorderColor: noteBorder, noteTextColor: p.fg,
        sequenceNumberColor: p.primaryFg,
        gridColor: line
      },
      themeCSS: css
    };
  }

  // Serialized Mermaid render queue (mermaid.initialize is global)
  var mmdQueue = Promise.resolve();
  function enqueueMermaid(fn) {
    mmdQueue = mmdQueue.then(fn, fn);
    return mmdQueue;
  }

  // ---- 2. Expression & State Helpers ---------------------------------------

  function parseStateSpec(spec) {
    var out = {};
    if (!spec) return out;
    String(spec).split(";").forEach(function (pair) {
      var trimmed = pair.trim();
      if (!trimmed) return;
      var eq = trimmed.indexOf("=");
      if (eq < 0) {
        out[trimmed] = "";
      } else {
        out[trimmed.slice(0, eq).trim()] = stripQuotes(trimmed.slice(eq + 1).trim());
      }
    });
    return out;
  }

  function stripQuotes(s) {
    if ((s.startsWith('"') && s.endsWith('"')) || (s.startsWith("'") && s.endsWith("'"))) {
      return s.slice(1, -1);
    }
    return s;
  }

  function evalAtom(atom, state) {
    var s = atom.trim();
    if (!s) return false;

    // !empty key  |  key !empty
    var m = /^!empty\s+([a-zA-Z0-9_.-]+)$/.exec(s) || /^([a-zA-Z0-9_.-]+)\s+!empty$/.exec(s);
    if (m) return String(state[m[1]] == null ? "" : state[m[1]]).trim().length > 0;

    // empty key  |  key empty
    m = /^empty\s+([a-zA-Z0-9_.-]+)$/.exec(s) || /^([a-zA-Z0-9_.-]+)\s+empty$/.exec(s);
    if (m) return String(state[m[1]] == null ? "" : state[m[1]]).trim().length === 0;

    // key in a,b,c
    m = /^([a-zA-Z0-9_.-]+)\s+in\s+(.+)$/.exec(s);
    if (m) {
      var cur = String(state[m[1]] == null ? "" : state[m[1]]);
      var items = m[2].split(",").map(function (x) { return stripQuotes(x.trim()); });
      return items.indexOf(cur) !== -1;
    }

    // key == val  |  key != val
    m = /^([a-zA-Z0-9_.-]+)\s*(==|!=)\s*(.*)$/.exec(s);
    if (m) {
      var lhs = String(state[m[1]] == null ? "" : state[m[1]]);
      var rhs = stripQuotes(m[3].trim());
      return m[2] === "==" ? lhs === rhs : lhs !== rhs;
    }

    // !key
    if (s.charAt(0) === "!") {
      var k = s.slice(1).trim();
      return !String(state[k] == null ? "" : state[k]).trim();
    }

    // truthy key
    return String(state[s] == null ? "" : state[s]).trim().length > 0;
  }

  function evalExpr(expr, state) {
    if (!expr) return true;
    var orParts = String(expr).split("||");
    for (var i = 0; i < orParts.length; i++) {
      var andParts = orParts[i].split("&&");
      var allTrue = true;
      for (var j = 0; j < andParts.length; j++) {
        if (!evalAtom(andParts[j], state)) {
          allTrue = false;
          break;
        }
      }
      if (allTrue) return true;
    }
    return false;
  }

  function extractPrimaryKey(expr) {
    if (!expr) return "";
    var m = /(?:!empty\s+|empty\s+|!)?([a-zA-Z0-9_.-]+)/.exec(String(expr).trim());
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
      attrs[m[1].toLowerCase()] = val;
    }
    return attrs;
  }

  function expandSelfClosing(html) {
    return html.replace(/<((?:ws|v):[a-z][a-z0-9-]*)(\b[^>]*?)\/>/gi, "<$1$2></$1>");
  }

  // ---- 3. DSL Preprocessor (<v:mermaid> extraction + HTML5 parsing) --------

  function preprocessDsl(rawDsl) {
    var mmdBlocks = [];
    var replaced = String(rawDsl || "").replace(
      /<v:mermaid(\b[^>]*)>([\s\S]*?)<\/v:mermaid>/gi,
      function (_, attrStr, body) {
        var idx = mmdBlocks.length;
        var binds = [];
        var slots = [];

        // Extract <v:slot ...>...</v:slot> first (may contain nested <v:*>)
        var withoutSlots = body.replace(
          /<v:slot(\b[^>]*)>([\s\S]*?)<\/v:slot>/gi,
          function (__s, sAttr, sBody) {
            var a = parseTagAttrs(sAttr);
            slots.push({
              key: a["for"] || a.key || "",
              w: parseInt(a.w || "196", 10) || 196,
              h: parseInt(a.h || "78", 10) || 78,
              html: sBody
            });
            return "";
          }
        );

        // Extract <v:bind ... /> or <v:bind ...></v:bind>
        var rawSrc = withoutSlots.replace(
          /<v:bind(\b[^>]*?)(?:\/>|><\/v:bind>)/gi,
          function (__b, bAttr) {
            var a = parseTagAttrs(bAttr);
            binds.push({
              node: a.node || "",
              wsSet: a["ws-set"] || "",
              wsToggle: a["ws-toggle"] || "",
              wsStep: a["ws-step"] || "",
              tip: a.tip || "",
              highlightWhen: a["highlight-when"] || ""
            });
            return "";
          }
        );

        mmdBlocks.push({
          attrs: parseTagAttrs(attrStr),
          source: dedent(rawSrc),
          binds: binds,
          slots: slots
        });
        return '<v:mermaid' + attrStr + ' data-wsv-mmd-idx="' + idx + '"></v:mermaid>';
      }
    );

    return {
      html: expandSelfClosing(replaced),
      mmdBlocks: mmdBlocks
    };
  }

  // ---- 4. Mermaid Slot Sizing & Node Matching ------------------------------

  function escapeRegExp(s) {
    return String(s).replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  }

  function prepareMermaidSource(source, slots) {
    var out = source;
    var padX = 56; // Mermaid 11 flowchart rect adds ~2*padding + label margin horizontally
    var padY = 26; // Vertical padding around htmlLabel foreignObject
    var slotNodeIds = {};

    slots.forEach(function (slot) {
      if (!slot.key) return;
      var innerW = Math.max(48, slot.w - padX);
      var innerH = Math.max(24, slot.h - padY);
      var marker =
        "<span data-wsv-slot='" + slot.key +
        "' style='display:inline-block;width:" + innerW + "px;height:" + innerH + "px;'></span>";

      // Capture logical node ID if written as NodeId["slot:key"] or NodeId[slot:key]
      var idRe = new RegExp(
        '([A-Za-z0-9_.-]+)\\s*(?:\\[|\\(|\\{)+"?' + 'slot:' + escapeRegExp(slot.key) + '"?(?:\\]|\\)|\\})+'
      );
      var idMatch = idRe.exec(out);
      if (idMatch) slotNodeIds[slot.key] = idMatch[1];

      var quotedRe = new RegExp('"slot:' + escapeRegExp(slot.key) + '"', "g");
      if (quotedRe.test(out)) {
        out = out.replace(quotedRe, '"' + marker + '"');
      } else {
        var bareRe = new RegExp("slot:" + escapeRegExp(slot.key), "g");
        out = out.replace(bareRe, '"' + marker + '"');
      }
    });

    return { source: out, slotNodeIds: slotNodeIds };
  }

  function findSvgNodesById(svg, logicalId) {
    if (!svg || !logicalId) return [];
    var hits = [];
    var esc = escapeRegExp(logicalId);

    // 1. Direct data-id match (Mermaid 11 flowchart & stateDiagram-v2)
    Array.prototype.forEach.call(svg.querySelectorAll("[data-id]"), function (el) {
      if (el.getAttribute("data-id") === logicalId && hits.indexOf(el) === -1) {
        hits.push(el);
      }
    });
    if (hits.length) return hits;

    // 2. ID prefix patterns: flowchart-<ID>-<n>, state-<ID>-<n>, classId-<ID>-<n>, entity-<ID>-<n>
    var idRe = new RegExp("(?:^|-)(?:flowchart|state|classId|entity)-" + esc + "(?:-\\d+)?$");
    Array.prototype.forEach.call(svg.querySelectorAll("g[id]"), function (g) {
      if (idRe.test(g.id) && hits.indexOf(g) === -1) {
        hits.push(g);
      }
    });
    if (hits.length) return hits;

    // 3. Sequence diagram actors (rect.actor[name=...] or text.actor matching logicalId)
    Array.prototype.forEach.call(svg.querySelectorAll('rect.actor[name]'), function (rect) {
      if (rect.getAttribute("name") === logicalId) {
        var parentG = rect.closest("g") || rect;
        if (hits.indexOf(parentG) === -1) hits.push(parentG);
      }
    });
    if (hits.length) return hits;

    Array.prototype.forEach.call(svg.querySelectorAll("text.actor"), function (t) {
      if ((t.textContent || "").trim() === logicalId) {
        var g = t.closest("g");
        if (g && hits.indexOf(g) === -1) hits.push(g);
      }
    });
    return hits;
  }

  function findSlotHostNode(svg, slotKey, fallbackNodeId) {
    if (!svg) return null;
    var marker = svg.querySelector('[data-wsv-slot="' + slotKey + '"]');
    if (marker) {
      var g = marker.closest("g.node") || marker.closest("g[id]");
      if (g) return g;
    }
    if (fallbackNodeId) {
      var nodes = findSvgNodesById(svg, fallbackNodeId);
      if (nodes.length) return nodes[0];
    }
    return null;
  }

  // ---- 5. Static SVG Zoom Modal (self-contained in window) -----------------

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
            '<button type="button" class="wsv-zoom-btn" data-zoom="out" title="축소">−</button>' +
            '<span class="wsv-zoom-btn" data-zoom="pct" style="cursor:default">100%</span>' +
            '<button type="button" class="wsv-zoom-btn" data-zoom="in" title="확대">+</button>' +
            '<button type="button" class="wsv-zoom-btn" data-zoom="reset" title="원래 크기">맞춤</button>' +
            '<button type="button" class="wsv-zoom-btn" data-zoom="close" title="닫기 (Esc)">✕ 닫기</button>' +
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

    function close() {
      overlay.hidden = true;
      zoomState.scaler.innerHTML = "";
    }

    overlay.addEventListener("click", function (ev) {
      if (ev.target === overlay) {
        close();
        return;
      }
      var btn = ev.target.closest("[data-zoom]");
      if (!btn) return;
      var act = btn.getAttribute("data-zoom");
      if (act === "close") close();
      else if (act === "in") { zoomState.scale = Math.min(2.4, +(zoomState.scale + 0.2).toFixed(2)); applyScale(); }
      else if (act === "out") { zoomState.scale = Math.max(0.5, +(zoomState.scale - 0.2).toFixed(2)); applyScale(); }
      else if (act === "reset") { zoomState.scale = 1; applyScale(); }
    });

    doc.addEventListener("keydown", function (ev) {
      if (ev.key === "Escape" && !overlay.hidden) close();
    });

    zoomState.applyScale = applyScale;
    return zoomState;
  }

  function openZoomPreview(stageEl, captionText) {
    var z = ensureZoomOverlay();
    z.title.textContent = captionText || "다이어그램 정적 확대 미리보기";
    var rect = stageEl.getBoundingClientRect();
    var clone = stageEl.cloneNode(true);
    // Keep exact stage geometry so SVG + slotted cards scale together cleanly
    clone.style.pointerEvents = "none";
    if (rect.width > 0) {
      clone.style.width = Math.round(rect.width) + "px";
      clone.style.minWidth = Math.round(rect.width) + "px";
    }
    z.scaler.innerHTML = "";
    z.scaler.appendChild(clone);
    z.scale = 1.15;
    z.applyScale();
    z.overlay.hidden = false;
  }

  // ---- 6. View Instance Compiler & Reactive Store --------------------------

  function createView(rawDsl, mountTarget) {
    var prep = preprocessDsl(rawDsl);
    var parser = new DOMParser();
    var parsed = parser.parseFromString(prep.html, "text/html");
    var srcRoot = parsed.body.querySelector("ws\\:view") || parsed.body.firstElementChild;
    if (!srcRoot) return null;

    var state = parseStateSpec(srcRoot.getAttribute("state"));
    var stepRanges = {};
    var watchers = [];
    var popovers = [];
    var mermaidControllers = [];
    var cleanups = [];

    var viewEl = doc.createElement("div");
    viewEl.className = "wsv-view";
    if (srcRoot.getAttribute("class")) viewEl.className += " " + srcRoot.getAttribute("class");

    // ---- state mutation API ----
    function applyAction(el) {
      var changed = false;
      var wsSet = el.getAttribute("data-ws-set");
      var wsToggle = el.getAttribute("data-ws-toggle");
      var wsStep = el.getAttribute("data-ws-step");

      if (wsSet) {
        var pairs = parseStateSpec(wsSet);
        Object.keys(pairs).forEach(function (k) {
          if (state[k] !== pairs[k]) {
            state[k] = pairs[k];
            changed = true;
          }
        });
      }

      if (wsToggle) {
        var t = wsToggle.trim();
        var eq = t.indexOf("=");
        if (eq < 0) {
          state[t] = state[t] ? "" : "true";
          changed = true;
        } else {
          var tk = t.slice(0, eq).trim();
          var tv = stripQuotes(t.slice(eq + 1).trim());
          state[tk] = state[tk] === tv ? "" : tv;
          changed = true;
        }
      }

      if (wsStep) {
        var sm = /^([a-zA-Z0-9_.-]+)\s*:\s*([+-]?\d+)$/.exec(wsStep.trim());
        if (sm) {
          var sk = sm[1];
          var delta = parseInt(sm[2], 10);
          var cur = parseInt(state[sk] || "1", 10);
          if (isNaN(cur)) cur = 1;
          var range = stepRanges[sk] || { min: 1, max: 99 };
          var next = Math.max(range.min, Math.min(range.max, cur + delta));
          if (String(next) !== String(state[sk])) {
            state[sk] = String(next);
            changed = true;
          }
        }
      }

      if (changed) sync();
    }

    function bindInteractiveAttrs(srcEl, outEl) {
      var wsSet = srcEl.getAttribute("ws-set");
      var wsToggle = srcEl.getAttribute("ws-toggle");
      var wsStep = srcEl.getAttribute("ws-step");
      var activeWhen = srcEl.getAttribute("active-when");

      if (wsSet) outEl.setAttribute("data-ws-set", wsSet);
      if (wsToggle) outEl.setAttribute("data-ws-toggle", wsToggle);
      if (wsStep) outEl.setAttribute("data-ws-step", wsStep);
      if (activeWhen) outEl.setAttribute("data-ws-active-when", activeWhen);

      var hasAction = !!(wsSet || wsToggle || wsStep);
      if (hasAction) {
        if (outEl.tagName !== "BUTTON") {
          outEl.setAttribute("role", "button");
          outEl.setAttribute("tabindex", "0");
          outEl.addEventListener("keydown", function (ev) {
            if (ev.key === "Enter" || ev.key === " ") {
              ev.preventDefault();
              applyAction(outEl);
            }
          });
        }
        outEl.addEventListener("click", function (ev) {
          ev.stopPropagation();
          applyAction(outEl);
        });
      }

      // Auto-sync [data-ws-active]
      if (activeWhen || wsSet || wsToggle) {
        watchers.push(function () {
          var isAct = false;
          if (activeWhen) {
            isAct = evalExpr(activeWhen, state);
          } else if (wsToggle) {
            var t = wsToggle.trim();
            var eq = t.indexOf("=");
            if (eq < 0) isAct = !!state[t];
            else isAct = state[t.slice(0, eq).trim()] === stripQuotes(t.slice(eq + 1).trim());
          } else if (wsSet) {
            var pairs = parseStateSpec(wsSet);
            var keys = Object.keys(pairs);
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

    function toneClass(tone) {
      var valid = ["default", "blue", "amber", "green", "purple", "red", "muted"];
      var t = (tone || "default").toLowerCase();
      return "wsv-tone-" + (valid.indexOf(t) !== -1 ? t : "default");
    }

    // ---- Popover auto-flip & clamp positioning ----
    function findClipBounds() {
      var frame = viewEl.closest(".wsv-panel-frame") || viewEl.closest(".doc-body") || viewEl;
      var fr = frame.getBoundingClientRect();
      return {
        left: Math.max(0, fr.left),
        top: Math.max(0, fr.top),
        right: Math.min(global.innerWidth, fr.right),
        bottom: Math.min(global.innerHeight, fr.bottom)
      };
    }

    function positionPopover(entry) {
      var pop = entry.el;
      if (pop.hidden) return;
      var anchor = entry.anchorEl;
      if (!anchor || !anchor.isConnected) {
        // Resolve trigger referencing same key
        var key = entry.stateKey;
        if (key) {
          anchor = viewEl.querySelector('[data-ws-toggle^="' + key + '="], [data-ws-toggle="' + key + '"], [data-ws-set*="' + key + '="]');
        }
      }
      if (!anchor || (anchor.offsetWidth === 0 && anchor.offsetHeight === 0)) {
        pop.setAttribute("data-ws-open", "false");
        pop.hidden = true;
        return;
      }

      var vr = viewEl.getBoundingClientRect();
      var ar = anchor.getBoundingClientRect();
      var bound = findClipBounds();
      var gap = 6;
      var margin = 8;

      var popW = pop.offsetWidth || 240;
      var popH = pop.offsetHeight || 120;

      var spaceBelow = bound.bottom - ar.bottom - gap - margin;
      var spaceAbove = ar.top - bound.top - gap - margin;

      var placement = "bottom";
      var topVp = ar.bottom + gap;
      var maxH = Math.max(110, Math.min(320, spaceBelow));

      if (spaceBelow < popH && spaceAbove > spaceBelow) {
        placement = "top";
        maxH = Math.max(110, Math.min(320, spaceAbove));
        var effH = Math.min(popH, maxH);
        topVp = Math.max(bound.top + margin, ar.top - gap - effH);
      } else if (spaceBelow < popH) {
        topVp = Math.max(bound.top + margin, bound.bottom - margin - Math.min(popH, maxH));
      }

      var prefLeft = entry.align === "right" ? (ar.right - popW) : ar.left;
      var maxLeft = Math.max(bound.left + margin, bound.right - margin - popW);
      var leftVp = Math.min(Math.max(prefLeft, bound.left + margin), maxLeft);

      pop.setAttribute("data-placement", placement);
      pop.style.left = Math.round(leftVp - vr.left) + "px";
      pop.style.top = Math.round(topVp - vr.top) + "px";
      pop.style.maxHeight = Math.round(maxH) + "px";
    }

    // ---- Recursive node compiler ----
    function compileChildren(srcParent, destParent) {
      var prevOut = null;
      Array.prototype.forEach.call(srcParent.childNodes, function (child) {
        if (child.nodeType === 3) {
          if (child.textContent && child.textContent.trim()) {
            destParent.appendChild(doc.createTextNode(child.textContent));
          } else if (child.textContent && destParent.childNodes.length) {
            destParent.appendChild(doc.createTextNode(" "));
          }
          return;
        }
        if (child.nodeType !== 1) return;
        var built = compileElement(child, prevOut);
        if (built) {
          if (!built.__wsvPortaled) {
            destParent.appendChild(built);
            prevOut = built;
          }
        }
      });
    }

    function compileElement(el, prevSibling) {
      var tag = el.tagName.toLowerCase();

      // <v:split cols="3:2|1:1|2:3|2:1|1:2">
      if (tag === "v:split") {
        var d = doc.createElement("div");
        var cols = (el.getAttribute("cols") || "1:1").replace(":", "-");
        d.className = "wsv-split wsv-split-" + cols;
        compileChildren(el, d);
        return d;
      }

      // <v:grid cols="2|3|4">
      if (tag === "v:grid") {
        var g = doc.createElement("div");
        var gc = el.getAttribute("cols") || "2";
        g.className = "wsv-grid wsv-grid-" + gc;
        compileChildren(el, g);
        return g;
      }

      // <v:stack> / <v:row>
      if (tag === "v:stack" || tag === "v:row") {
        var box = doc.createElement("div");
        box.className = tag === "v:stack" ? "wsv-stack" : "wsv-row";
        var align = el.getAttribute("align");
        if (align === "between") box.className += " wsv-row-between";
        if (align === "end") box.className += " wsv-row-end";
        compileChildren(el, box);
        return box;
      }

      // <v:tabs state="..."> + <v:tab value="..." label="...">
      if (tag === "v:tabs") {
        var stateKey = el.getAttribute("state") || "tab";
        var wrap = doc.createElement("div");
        wrap.className = "wsv-tabs-wrap";
        var bar = doc.createElement("div");
        bar.className = "wsv-tabs";
        bar.setAttribute("role", "tablist");
        wrap.appendChild(bar);

        var tabEls = Array.prototype.filter.call(el.children, function (c) {
          return c.tagName.toLowerCase() === "v:tab";
        });

        tabEls.forEach(function (tabSrc, idx) {
          var val = tabSrc.getAttribute("value") || String(idx);
          var label = tabSrc.getAttribute("label") || val;
          if (state[stateKey] === undefined && idx === 0) state[stateKey] = val;

          var btn = doc.createElement("button");
          btn.type = "button";
          btn.className = "wsv-tab";
          btn.setAttribute("role", "tab");
          btn.textContent = label;

          var extraSet = tabSrc.getAttribute("ws-set");
          btn.addEventListener("click", function () {
            state[stateKey] = val;
            if (extraSet) {
              var extra = parseStateSpec(extraSet);
              Object.keys(extra).forEach(function (k) { state[k] = extra[k]; });
            }
            sync();
          });
          bar.appendChild(btn);

          // Optional inline tab panel content
          var panel = null;
          if (tabSrc.innerHTML.trim()) {
            panel = doc.createElement("div");
            panel.className = "wsv-tab-panel";
            panel.setAttribute("role", "tabpanel");
            compileChildren(tabSrc, panel);
            wrap.appendChild(panel);
          }

          watchers.push(function () {
            var active = String(state[stateKey] || "") === val;
            btn.setAttribute("data-ws-active", active ? "true" : "false");
            btn.setAttribute("aria-selected", active ? "true" : "false");
            if (panel) {
              var wasHidden = panel.hidden;
              panel.hidden = !active;
              if (active && wasHidden) requestAnimationFrame(realignAllMermaid);
            }
          });
        });

        return wrap;
      }

      // <v:stepper state="..." min="1" max="4" labels="a,b,c,d">
      if (tag === "v:stepper") {
        var stKey = el.getAttribute("state") || "step";
        var minV = parseInt(el.getAttribute("min") || "1", 10);
        var maxV = parseInt(el.getAttribute("max") || "4", 10);
        var labels = (el.getAttribute("labels") || "").split(",").map(function (x) { return x.trim(); });
        stepRanges[stKey] = { min: minV, max: maxV };
        if (state[stKey] === undefined) state[stKey] = String(minV);

        var barEl = doc.createElement("div");
        barEl.className = "wsv-stepper";

        var prevBtn = doc.createElement("button");
        prevBtn.type = "button";
        prevBtn.className = "wsv-step-btn";
        prevBtn.textContent = "← 이전";
        prevBtn.addEventListener("click", function () {
          var cur = parseInt(state[stKey] || String(minV), 10);
          if (cur > minV) {
            state[stKey] = String(cur - 1);
            sync();
          }
        });

        var pills = doc.createElement("div");
        pills.className = "wsv-step-pills";
        var pillNodes = [];
        for (var n = minV; n <= maxV; n++) {
          (function (stepNum) {
            var pill = doc.createElement("button");
            pill.type = "button";
            pill.className = "wsv-step-pill";
            var numSpan = doc.createElement("span");
            numSpan.className = "wsv-step-pill-num";
            numSpan.textContent = String(stepNum);
            pill.appendChild(numSpan);
            var lbl = labels[stepNum - minV];
            if (lbl) {
              var lblSpan = doc.createElement("span");
              lblSpan.textContent = lbl;
              pill.appendChild(lblSpan);
            }
            pill.addEventListener("click", function () {
              state[stKey] = String(stepNum);
              sync();
            });
            pills.appendChild(pill);
            pillNodes.push({ num: stepNum, el: pill });
          })(n);
        }

        var navRight = doc.createElement("div");
        navRight.className = "wsv-stepper-nav";
        var countSpan = doc.createElement("span");
        countSpan.className = "wsv-step-count";

        var nextBtn = doc.createElement("button");
        nextBtn.type = "button";
        nextBtn.className = "wsv-step-btn";
        nextBtn.textContent = "다음 →";
        nextBtn.addEventListener("click", function () {
          var cur = parseInt(state[stKey] || String(minV), 10);
          if (cur < maxV) {
            state[stKey] = String(cur + 1);
            sync();
          }
        });

        navRight.appendChild(countSpan);
        navRight.appendChild(nextBtn);
        barEl.appendChild(prevBtn);
        barEl.appendChild(pills);
        barEl.appendChild(navRight);

        watchers.push(function () {
          var cur = parseInt(state[stKey] || String(minV), 10);
          if (isNaN(cur)) cur = minV;
          prevBtn.disabled = cur <= minV;
          nextBtn.disabled = cur >= maxV;
          countSpan.textContent = cur + " / " + maxV;
          pillNodes.forEach(function (pn) {
            pn.el.setAttribute("data-ws-active", pn.num === cur ? "true" : "false");
            pn.el.setAttribute("data-ws-done", pn.num < cur ? "true" : "false");
          });
        });

        return barEl;
      }

      // <v:card title="..." subtitle?="..." badge?="..." tone="...">
      if (tag === "v:card") {
        var card = doc.createElement("div");
        var tone = el.getAttribute("tone") || "default";
        card.className = "wsv-card " + toneClass(tone);
        if (bindInteractiveAttrs(el, card)) {
          card.classList.add("wsv-interactive");
        }

        var title = el.getAttribute("title");
        var subtitle = el.getAttribute("subtitle");
        var badge = el.getAttribute("badge");
        var badgeTone = el.getAttribute("badge-tone") || tone;

        if (title || subtitle || badge) {
          var head = doc.createElement("div");
          head.className = "wsv-card-head";
          var titles = doc.createElement("div");
          titles.className = "wsv-card-titles";
          if (title) {
            var h = doc.createElement("div");
            h.className = "wsv-card-title";
            h.textContent = title;
            titles.appendChild(h);
          }
          if (subtitle) {
            var sub = doc.createElement("div");
            sub.className = "wsv-card-sub";
            sub.textContent = subtitle;
            titles.appendChild(sub);
          }
          head.appendChild(titles);
          if (badge) {
            var b = doc.createElement("span");
            b.className = "wsv-badge " + toneClass(badgeTone);
            b.textContent = badge;
            head.appendChild(b);
          }
          card.appendChild(head);
        }

        var body = doc.createElement("div");
        body.className = "wsv-card-body";
        compileChildren(el, body);
        if (body.childNodes.length) card.appendChild(body);
        return card;
      }

      // <v:callout title?="..." tone="...">
      if (tag === "v:callout") {
        var co = doc.createElement("div");
        co.className = "wsv-callout " + toneClass(el.getAttribute("tone") || "blue");
        var ct = el.getAttribute("title");
        if (ct) {
          var cth = doc.createElement("div");
          cth.className = "wsv-callout-title";
          cth.textContent = ct;
          co.appendChild(cth);
        }
        var cbody = doc.createElement("div");
        compileChildren(el, cbody);
        co.appendChild(cbody);
        return co;
      }

      // <v:badge tone="..." dot?="true">
      if (tag === "v:badge") {
        var bd = doc.createElement("span");
        bd.className = "wsv-badge " + toneClass(el.getAttribute("tone") || "default");
        if (el.getAttribute("dot") === "true" || el.hasAttribute("dot")) {
          var dot = doc.createElement("span");
          dot.className = "wsv-badge-dot";
          bd.appendChild(dot);
        }
        compileChildren(el, bd);
        bindInteractiveAttrs(el, bd);
        return bd;
      }

      // <v:kv k="..." v="..." mono?="true" tone?="...">
      if (tag === "v:kv") {
        var row = doc.createElement("div");
        row.className = "wsv-kv";
        var kEl = doc.createElement("span");
        kEl.className = "wsv-kv-k";
        kEl.textContent = el.getAttribute("k") || el.getAttribute("label") || "";
        var vEl = doc.createElement("span");
        vEl.className = "wsv-kv-v";
        if (el.getAttribute("mono") === "true" || el.hasAttribute("mono")) vEl.classList.add("wsv-mono");
        if (el.getAttribute("tone")) vEl.classList.add(toneClass(el.getAttribute("tone")));
        var vAttr = el.getAttribute("v") || el.getAttribute("value");
        if (vAttr !== null && vAttr !== undefined && vAttr !== "") {
          vEl.textContent = vAttr;
        } else {
          compileChildren(el, vEl);
        }
        row.appendChild(kEl);
        row.appendChild(vEl);
        return row;
      }

      // <v:trigger ws-set?="..." ws-toggle?="..." ws-step?="..." variant?="...">
      if (tag === "v:trigger") {
        var trig = doc.createElement("button");
        trig.type = "button";
        var variant = el.getAttribute("variant") || "subtle";
        trig.className = "wsv-trigger wsv-var-" + variant;
        compileChildren(el, trig);
        bindInteractiveAttrs(el, trig);
        return trig;
      }

      // <v:when expr="...">
      if (tag === "v:when") {
        var expr = el.getAttribute("expr") || "";
        var w = doc.createElement("div");
        w.className = "wsv-when";
        compileChildren(el, w);
        watchers.push(function () {
          var show = evalExpr(expr, state);
          var wasHidden = w.hidden;
          w.hidden = !show;
          if (show && wasHidden) {
            requestAnimationFrame(realignAllMermaid);
          }
        });
        return w;
      }

      // <v:popover when="..." title?="..." align?="left|right">
      if (tag === "v:popover") {
        var popExpr = el.getAttribute("when") || "";
        var popKey = extractPrimaryKey(popExpr);
        var pop = doc.createElement("div");
        pop.className = "wsv-popover";
        pop.hidden = true;
        pop.setAttribute("role", "dialog");

        var popTitle = el.getAttribute("title");
        if (popTitle) {
          var pHead = doc.createElement("div");
          pHead.className = "wsv-popover-head";
          var pT = doc.createElement("span");
          pT.className = "wsv-popover-title";
          pT.textContent = popTitle;
          var pX = doc.createElement("button");
          pX.type = "button";
          pX.className = "wsv-popover-close";
          pX.setAttribute("aria-label", "닫기");
          pX.textContent = "×";
          pX.addEventListener("click", function (ev) {
            ev.stopPropagation();
            if (popKey) {
              state[popKey] = "";
              sync();
            }
          });
          pHead.appendChild(pT);
          pHead.appendChild(pX);
          pop.appendChild(pHead);
        }

        var pBody = doc.createElement("div");
        pBody.className = "wsv-popover-body";
        compileChildren(el, pBody);
        pop.appendChild(pBody);

        pop.addEventListener("click", function (ev) { ev.stopPropagation(); });

        var entry = {
          el: pop,
          expr: popExpr,
          stateKey: popKey,
          anchorEl: prevSibling,
          align: el.getAttribute("align") || "left"
        };
        popovers.push(entry);
        viewEl.appendChild(pop);

        watchers.push(function () {
          var open = evalExpr(popExpr, state);
          if (open) {
            pop.hidden = false;
            positionPopover(entry);
            requestAnimationFrame(function () {
              positionPopover(entry);
              pop.setAttribute("data-ws-open", "true");
            });
          } else {
            pop.setAttribute("data-ws-open", "false");
            pop.hidden = true;
          }
        });

        pop.__wsvPortaled = true;
        return pop;
      }

      // <v:drawer when="..." title?="...">
      if (tag === "v:drawer") {
        var drExpr = el.getAttribute("when") || "";
        var dr = doc.createElement("div");
        dr.className = "wsv-drawer";
        dr.setAttribute("data-ws-open", "false");

        var clip = doc.createElement("div");
        clip.className = "wsv-drawer-clip";
        var inner = doc.createElement("div");
        inner.className = "wsv-drawer-inner";

        var drTitle = el.getAttribute("title");
        if (drTitle) {
          var dh = doc.createElement("div");
          dh.className = "wsv-drawer-head";
          var dt = doc.createElement("span");
          dt.className = "wsv-drawer-title";
          dt.textContent = drTitle;
          dh.appendChild(dt);
          inner.appendChild(dh);
        }

        compileChildren(el, inner);
        clip.appendChild(inner);
        dr.appendChild(clip);

        watchers.push(function () {
          var open = evalExpr(drExpr, state);
          dr.setAttribute("data-ws-open", open ? "true" : "false");
          dr.setAttribute("aria-hidden", open ? "false" : "true");
        });
        return dr;
      }

      // <v:story cols="3:2|1:1|2:3|2:1|1:2" height="520">
      //   <v:stage>...</v:stage>
      //   <v:beat set="step=1" title="..." badge?="..." tone?="...">...</v:beat>
      // </v:story>
      if (tag === "v:story") {
        return buildStoryWidget(el);
      }

      // <v:mermaid>
      if (tag === "v:mermaid") {
        var idx = parseInt(el.getAttribute("data-wsv-mmd-idx"), 10);
        var spec = prep.mmdBlocks[idx];
        if (!spec) return null;
        return buildMermaidWidget(spec);
      }

      // Pass-through standard safe HTML elements (<p>, <code>, <pre>, <ul>, <li>, <strong>, <div>, <span>)
      var clone = doc.createElement(el.tagName.toLowerCase());
      Array.prototype.forEach.call(el.attributes, function (a) {
        if (!/^on/i.test(a.name)) clone.setAttribute(a.name, a.value);
      });
      compileChildren(el, clone);
      bindInteractiveAttrs(el, clone);
      return clone;
    }

    // ---- 7. Mermaid Widget Controller (Render + Bind + Slot Overlay) -------

    function buildMermaidWidget(spec) {
      var wrap = doc.createElement("div");
      wrap.className = "wsv-mmd-wrap";

      var caption = doc.createElement("div");
      caption.className = "wsv-mmd-caption";
      if (spec.attrs.caption) caption.textContent = spec.attrs.caption;
      wrap.appendChild(caption);

      var zoomBtn = doc.createElement("button");
      zoomBtn.type = "button";
      zoomBtn.className = "wsv-mmd-zoom-btn";
      zoomBtn.title = "다이어그램 정적 확대 미리보기";
      zoomBtn.textContent = "⤢ 확대";
      wrap.appendChild(zoomBtn);

      var viewport = doc.createElement("div");
      viewport.className = "wsv-mmd-viewport";
      var stage = doc.createElement("div");
      stage.className = "wsv-mmd-stage";
      var svgHost = doc.createElement("div");
      svgHost.className = "wsv-mmd-svg";
      var slotLayer = doc.createElement("div");
      slotLayer.className = "wsv-slot-layer";

      stage.appendChild(svgHost);
      stage.appendChild(slotLayer);
      viewport.appendChild(stage);
      wrap.appendChild(viewport);

      var tipEl = doc.createElement("div");
      tipEl.className = "wsv-tip";
      tipEl.hidden = true;
      wrap.appendChild(tipEl);

      // Compile <v:slot> contents ONCE so state bindings & DOM stay live across theme re-renders!
      var slotEntries = spec.slots.map(function (s) {
        var item = doc.createElement("div");
        item.className = "wsv-slot-item";
        item.setAttribute("data-wsv-slot-key", s.key);
        var slotParsed = new DOMParser().parseFromString(expandSelfClosing(s.html), "text/html");
        compileChildren(slotParsed.body, item);
        slotLayer.appendChild(item);
        return {
          spec: s,
          el: item,
          hostNode: null
        };
      });

      var prepared = prepareMermaidSource(spec.source, spec.slots);
      var boundNodes = []; // [{ bind, els: [Element], slotEntry }]

      zoomBtn.addEventListener("click", function () {
        openZoomPreview(stage, spec.attrs.caption || "다이어그램 확대 보기");
      });

      function showTip(text, targetEl) {
        if (!text) return;
        tipEl.textContent = text;
        tipEl.hidden = false;
        var wr = wrap.getBoundingClientRect();
        var tr = targetEl.getBoundingClientRect();
        var tipW = tipEl.offsetWidth || 160;
        var tipH = tipEl.offsetHeight || 28;
        var left = tr.left - wr.left + (tr.width - tipW) / 2;
        left = Math.max(8, Math.min(wr.width - tipW - 8, left));
        var top = tr.top - wr.top - tipH - 8;
        if (top < 6) top = tr.bottom - wr.top + 8;
        tipEl.style.left = Math.round(left) + "px";
        tipEl.style.top = Math.round(top) + "px";
        tipEl.setAttribute("data-ws-open", "true");
      }

      function hideTip() {
        tipEl.setAttribute("data-ws-open", "false");
        tipEl.hidden = true;
      }

      function applyHighlights() {
        var hasHighlightRule = spec.binds.some(function (b) { return !!b.highlightWhen; });
        if (!hasHighlightRule) return;

        var anyMatch = false;
        var evalMap = boundNodes.map(function (bn) {
          var matched = bn.bind.highlightWhen ? evalExpr(bn.bind.highlightWhen, state) : false;
          if (matched) anyMatch = true;
          return { bn: bn, matched: matched };
        });

        evalMap.forEach(function (item) {
          item.bn.els.forEach(function (nodeEl) {
            nodeEl.classList.toggle("wsv-node-active", item.matched);
            nodeEl.classList.toggle("wsv-node-dim", anyMatch && !item.matched);
          });
          if (item.bn.slotEntry) {
            item.bn.slotEntry.el.classList.toggle("wsv-slot-active", item.matched);
            item.bn.slotEntry.el.classList.toggle("wsv-slot-dim", anyMatch && !item.matched);
            var innerCard = item.bn.slotEntry.el.querySelector(".wsv-card");
            if (innerCard) {
              innerCard.setAttribute("data-ws-active", item.matched ? "true" : "false");
            }
          }
        });
      }

      function alignSlots() {
        var svg = svgHost.querySelector("svg");
        if (!svg || !slotEntries.length) return;
        var stageRect = slotLayer.getBoundingClientRect();
        if (stageRect.width < 10) return;

        var svgRect = svg.getBoundingClientRect();
        var vb = svg.viewBox && svg.viewBox.baseVal;
        var sx = vb && vb.width > 0 ? svgRect.width / vb.width : 1;
        var sy = vb && vb.height > 0 ? svgRect.height / vb.height : 1;

        slotEntries.forEach(function (entry) {
          var host = entry.hostNode;
          if (!host || !host.isConnected) return;
          var shape = host.querySelector("rect.label-container, rect.basic, polygon.label-container, path.label-container") || host;
          var r = shape.getBoundingClientRect();
          if (r.width < 4 || r.height < 4) return;

          entry.el.style.left = (r.left - stageRect.left) + "px";
          entry.el.style.top = (r.top - stageRect.top) + "px";
          if (sx < 0.94) {
            entry.el.style.width = (r.width / sx) + "px";
            entry.el.style.height = (r.height / sy) + "px";
            entry.el.style.transformOrigin = "0 0";
            entry.el.style.transform = "scale(" + sx + "," + sy + ")";
          } else {
            entry.el.style.width = r.width + "px";
            entry.el.style.height = r.height + "px";
            entry.el.style.transform = "";
          }
        });
      }

      function attachBindings() {
        boundNodes = [];
        var svg = svgHost.querySelector("svg");
        if (!svg) return;

        // Protect slot-card legibility on narrow panes: keep minimum 0.74x scale
        // and let .wsv-mmd-viewport scroll smoothly rather than shrinking cards unreadable.
        if (slotEntries.length) {
          var vb = svg.viewBox && svg.viewBox.baseVal;
          if (vb && vb.width > 0) {
            svg.style.minWidth = Math.round(vb.width * 0.74) + "px";
          }
        }

        // 1. Locate & hide slot host nodes
        var slotByNode = new Map();
        slotEntries.forEach(function (entry) {
          var host = findSlotHostNode(svg, entry.spec.key, prepared.slotNodeIds[entry.spec.key]);
          entry.hostNode = host;
          if (host) {
            host.classList.add("wsv-slot-host");
            slotByNode.set(host, entry);
          }
        });

        // 2. Bind <v:bind> handlers & tips
        spec.binds.forEach(function (bind) {
          var els = findSvgNodesById(svg, bind.node);
          if (!els.length) return;
          var matchedSlot = null;

          els.forEach(function (nodeEl) {
            if (slotByNode.has(nodeEl)) {
              matchedSlot = slotByNode.get(nodeEl);
              // Bind hover tip onto the visible slot element too
              if (bind.tip && !matchedSlot.el.__wsvTipBound) {
                matchedSlot.el.__wsvTipBound = true;
                matchedSlot.el.addEventListener("mouseenter", function () { showTip(bind.tip, matchedSlot.el); });
                matchedSlot.el.addEventListener("mouseleave", hideTip);
              }
              return;
            }

            nodeEl.classList.add("wsv-mmd-bound");
            if (bind.wsSet || bind.wsToggle || bind.wsStep) {
              nodeEl.setAttribute("tabindex", "0");
              nodeEl.setAttribute("role", "button");
              var runBind = function (ev) {
                ev.stopPropagation();
                var proxy = doc.createElement("span");
                if (bind.wsSet) proxy.setAttribute("data-ws-set", bind.wsSet);
                if (bind.wsToggle) proxy.setAttribute("data-ws-toggle", bind.wsToggle);
                if (bind.wsStep) proxy.setAttribute("data-ws-step", bind.wsStep);
                applyAction(proxy);
              };
              nodeEl.addEventListener("click", runBind);
              nodeEl.addEventListener("keydown", function (ev) {
                if (ev.key === "Enter" || ev.key === " ") {
                  ev.preventDefault();
                  runBind(ev);
                }
              });
            }

            if (bind.tip) {
              nodeEl.addEventListener("mouseenter", function () { showTip(bind.tip, nodeEl); });
              nodeEl.addEventListener("mouseleave", hideTip);
              nodeEl.addEventListener("focus", function () { showTip(bind.tip, nodeEl); });
              nodeEl.addEventListener("blur", hideTip);
            }
          });

          boundNodes.push({ bind: bind, els: els, slotEntry: matchedSlot });
        });

        applyHighlights();
        alignSlots();
        requestAnimationFrame(alignSlots);
      }

      function renderDiagram() {
        var mm = global.mermaid;
        if (!mm) {
          svgHost.innerHTML = '<div class="wsv-mmd-err"><div class="wsv-mmd-err-title">Mermaid 런타임 없음</div><pre>' +
            prepared.source.replace(/</g, "&lt;") + "</pre></div>";
          return Promise.resolve();
        }
        return enqueueMermaid(function () {
          var dark = isDarkTheme();
          var palette = resolvePalette(dark);
          var font = getComputedStyle(doc.body).fontFamily || "system-ui, sans-serif";
          mm.initialize(buildMermaidConfig(dark, palette, font));
          var id = "wsvm" + (++mmdSeq);
          return Promise.resolve()
            .then(function () { return mm.render(id, prepared.source); })
            .then(function (res) {
              svgHost.innerHTML = res.svg;
              if (res.bindFunctions) res.bindFunctions(svgHost);
              attachBindings();
            }, function (err) {
              var msg = String(err && err.message ? err.message : err || "Mermaid render error");
              svgHost.innerHTML =
                '<div class="wsv-mmd-err"><div class="wsv-mmd-err-title">Mermaid 구문 오류: ' +
                msg.replace(/</g, "&lt;") + "</div><pre>" +
                spec.source.replace(/</g, "&lt;") + "</pre></div>";
            })
            .then(function () {
              var stray = doc.getElementById("d" + id);
              if (stray && stray.parentNode) stray.parentNode.removeChild(stray);
            });
        });
      }

      // Re-align slot overlays on container resize or tab reveal
      if (typeof ResizeObserver !== "undefined") {
        var ro = new ResizeObserver(function () { alignSlots(); });
        ro.observe(wrap);
        ro.observe(stage);
      }

      var controller = {
        render: renderDiagram,
        align: alignSlots,
        highlight: applyHighlights
      };
      mermaidControllers.push(controller);
      watchers.push(applyHighlights);

      return wrap;
    }

    // ---- 7b. Sticky Scrollytelling Controller (<v:story>) ------------------

    function buildStoryWidget(srcEl) {
      var cols = (srcEl.getAttribute("cols") || "3:2").replace(":", "-");
      var heightAttr = parseInt(srcEl.getAttribute("height") || "520", 10) || 520;

      var story = doc.createElement("div");
      story.className = "wsv-story";
      story.setAttribute("tabindex", "0");
      story.setAttribute("role", "region");
      story.setAttribute("aria-label", srcEl.getAttribute("label") || "스크롤 스토리");
      story.style.setProperty("--wsv-story-h", heightAttr + "px");

      var grid = doc.createElement("div");
      grid.className = "wsv-story-grid wsv-story-cols-" + cols;
      story.appendChild(grid);

      var stageCol = doc.createElement("div");
      stageCol.className = "wsv-story-stage";
      var stageBody = doc.createElement("div");
      stageBody.className = "wsv-story-stage-body";
      stageCol.appendChild(stageBody);

      var beatsCol = doc.createElement("div");
      beatsCol.className = "wsv-story-beats";

      var stageSrc = null;
      var beatSrcs = [];
      Array.prototype.forEach.call(srcEl.children, function (ch) {
        var ct = ch.tagName.toLowerCase();
        if (ct === "v:stage") stageSrc = ch;
        else if (ct === "v:beat") beatSrcs.push(ch);
      });

      if (stageSrc) compileChildren(stageSrc, stageBody);

      // Build floating bottom HUD pill inside sticky stage
      var hud = doc.createElement("div");
      hud.className = "wsv-story-hud";

      var hudInfo = doc.createElement("div");
      hudInfo.className = "wsv-story-hud-info";
      var hudStep = doc.createElement("span");
      hudStep.className = "wsv-story-hud-step";
      var hudTitle = doc.createElement("span");
      hudTitle.className = "wsv-story-hud-title";
      hudInfo.appendChild(hudStep);
      hudInfo.appendChild(hudTitle);

      var dotsWrap = doc.createElement("div");
      dotsWrap.className = "wsv-story-dots";

      var arrowsWrap = doc.createElement("div");
      arrowsWrap.className = "wsv-story-arrows";
      var upBtn = doc.createElement("button");
      upBtn.type = "button";
      upBtn.className = "wsv-story-arrow";
      upBtn.title = "이전 단계 (↑)";
      upBtn.setAttribute("aria-label", "이전 단계");
      upBtn.textContent = "↑";
      var downBtn = doc.createElement("button");
      downBtn.type = "button";
      downBtn.className = "wsv-story-arrow";
      downBtn.title = "다음 단계 (↓)";
      downBtn.setAttribute("aria-label", "다음 단계");
      downBtn.textContent = "↓";
      arrowsWrap.appendChild(upBtn);
      arrowsWrap.appendChild(downBtn);

      hud.appendChild(hudInfo);
      hud.appendChild(dotsWrap);
      hud.appendChild(arrowsWrap);
      stageCol.appendChild(hud);

      grid.appendChild(stageCol);
      grid.appendChild(beatsCol);

      var suppressScrollUntil = 0;
      var fromScroll = false;
      var lastActiveIdx = -1;
      var reducedMotion = !!(global.matchMedia && global.matchMedia("(prefers-reduced-motion: reduce)").matches);

      var beats = beatSrcs.map(function (bSrc, idx) {
        var setSpec = bSrc.getAttribute("set") || bSrc.getAttribute("ws-set") || "";
        var pairs = parseStateSpec(setSpec);
        var pairKeys = Object.keys(pairs);
        var title = bSrc.getAttribute("title") || ("단계 " + (idx + 1));
        var badge = bSrc.getAttribute("badge") || "";
        var tone = bSrc.getAttribute("tone") || "blue";

        var card = doc.createElement("article");
        card.className = "wsv-beat " + toneClass(tone);
        card.setAttribute("role", "button");
        card.setAttribute("tabindex", "0");
        card.setAttribute("data-wsv-beat-idx", String(idx));

        var head = doc.createElement("div");
        head.className = "wsv-beat-head";
        var titleRow = doc.createElement("div");
        titleRow.className = "wsv-beat-title-row";
        var num = doc.createElement("span");
        num.className = "wsv-beat-num";
        num.textContent = (idx + 1 < 10 ? "0" : "") + (idx + 1);
        var titleEl = doc.createElement("h4");
        titleEl.className = "wsv-beat-title";
        titleEl.textContent = title;
        titleRow.appendChild(num);
        titleRow.appendChild(titleEl);
        head.appendChild(titleRow);

        if (badge) {
          var bEl = doc.createElement("span");
          bEl.className = "wsv-badge " + toneClass(tone);
          bEl.textContent = badge;
          head.appendChild(bEl);
        }
        card.appendChild(head);

        var body = doc.createElement("div");
        body.className = "wsv-beat-body";
        compileChildren(bSrc, body);
        if (body.childNodes.length) card.appendChild(body);
        beatsCol.appendChild(card);

        var dot = doc.createElement("button");
        dot.type = "button";
        dot.className = "wsv-story-dot";
        dot.title = (idx + 1) + ". " + title;
        dot.setAttribute("aria-label", (idx + 1) + "단계: " + title);
        dotsWrap.appendChild(dot);

        function activate(shouldScroll) {
          if (shouldScroll) scrollToBeat(idx);
          var changed = false;
          pairKeys.forEach(function (k) {
            if (String(state[k] || "") !== pairs[k]) {
              state[k] = pairs[k];
              changed = true;
            }
          });
          if (changed) sync();
        }

        card.addEventListener("click", function (ev) {
          if (ev.target.closest("button, a, [data-ws-toggle], [data-ws-set], [data-ws-step]")) return;
          activate(true);
        });
        card.addEventListener("keydown", function (ev) {
          if (ev.key === "Enter" || ev.key === " ") {
            ev.preventDefault();
            activate(true);
          }
        });
        dot.addEventListener("click", function () { activate(true); });

        return {
          idx: idx,
          title: title,
          pairs: pairs,
          pairKeys: pairKeys,
          el: card,
          dot: dot,
          activate: activate
        };
      });

      function currentBeatIndex() {
        for (var i = 0; i < beats.length; i++) {
          var b = beats[i];
          if (b.pairKeys.length && b.pairKeys.every(function (k) { return String(state[k] || "") === b.pairs[k]; })) {
            return i;
          }
        }
        return 0;
      }

      function scrollToBeat(idx) {
        var b = beats[idx];
        if (!b || !story.isConnected) return;
        suppressScrollUntil = performance.now() + 550;
        var sr = story.getBoundingClientRect();
        var br = b.el.getBoundingClientRect();
        var relTop = br.top - sr.top + story.scrollTop;
        var isStacked = sr.width <= 660;
        var anchorOffset = isStacked ? Math.round(sr.height * 0.50) : Math.round(sr.height * 0.30);
        var targetTop = Math.max(0, relTop - anchorOffset);
        if (idx === 0) targetTop = 0;
        story.scrollTo({ top: targetTop, behavior: reducedMotion ? "auto" : "smooth" });
      }

      function stepBy(delta) {
        if (!beats.length) return;
        var cur = currentBeatIndex();
        var next = Math.max(0, Math.min(beats.length - 1, cur + delta));
        if (next !== cur) beats[next].activate(true);
      }

      upBtn.addEventListener("click", function () { stepBy(-1); });
      downBtn.addEventListener("click", function () { stepBy(1); });

      story.addEventListener("keydown", function (ev) {
        if (ev.key === "ArrowDown" || ev.key === "PageDown") {
          var curD = currentBeatIndex();
          if (curD < beats.length - 1) {
            ev.preventDefault();
            stepBy(1);
          }
        } else if (ev.key === "ArrowUp" || ev.key === "PageUp") {
          var curU = currentBeatIndex();
          if (curU > 0) {
            ev.preventDefault();
            stepBy(-1);
          }
        }
      });

      // Scroll-driven focal band detection (IntersectionObserver + rAF fallback)
      function pickClosestBeat() {
        if (!beats.length || performance.now() < suppressScrollUntil) return;
        var sr = story.getBoundingClientRect();
        if (sr.height < 40) return;
        var chosen = 0;
        if (story.scrollTop <= 10) {
          chosen = 0;
        } else if (story.scrollTop + story.clientHeight >= story.scrollHeight - 10) {
          chosen = beats.length - 1;
        } else {
          var focalY = sr.top + sr.height * (sr.width <= 660 ? 0.56 : 0.36);
          var bestDist = Infinity;
          beats.forEach(function (b, i) {
            var r = b.el.getBoundingClientRect();
            var center = r.top + r.height * 0.5;
            var dist = Math.abs(center - focalY);
            if (dist < bestDist) {
              bestDist = dist;
              chosen = i;
            }
          });
        }
        var b = beats[chosen];
        if (!b || !b.pairKeys.length) return;
        var changed = false;
        b.pairKeys.forEach(function (k) {
          if (String(state[k] || "") !== b.pairs[k]) {
            state[k] = b.pairs[k];
            changed = true;
          }
        });
        if (changed) {
          fromScroll = true;
          sync();
          fromScroll = false;
        }
      }

      var scrollRaf = 0;
      story.addEventListener("scroll", function () {
        if (performance.now() < suppressScrollUntil) return;
        if (scrollRaf) return;
        scrollRaf = requestAnimationFrame(function () {
          scrollRaf = 0;
          pickClosestBeat();
        });
      }, { passive: true });

      if (typeof IntersectionObserver !== "undefined") {
        var io = new IntersectionObserver(function (entries) {
          if (performance.now() < suppressScrollUntil) return;
          var anyVisible = entries.some(function (e) { return e.isIntersecting; });
          if (anyVisible) pickClosestBeat();
        }, {
          root: story,
          rootMargin: "-30% 0px -44% 0px",
          threshold: [0.15, 0.5, 0.85]
        });
        beats.forEach(function (b) { io.observe(b.el); });
        cleanups.push(function () { io.disconnect(); });
      }

      // Bidirectional state watcher: updates HUD + active beat + scrolls if state changed externally
      watchers.push(function () {
        if (!beats.length) return;
        var cur = currentBeatIndex();
        hudStep.textContent = "Step " + (cur + 1) + " / " + beats.length;
        hudTitle.textContent = beats[cur].title;
        upBtn.disabled = cur <= 0;
        downBtn.disabled = cur >= beats.length - 1;

        beats.forEach(function (b, i) {
          var isAct = i === cur;
          b.el.setAttribute("data-ws-active", isAct ? "true" : "false");
          b.dot.setAttribute("data-ws-active", isAct ? "true" : "false");
          b.dot.setAttribute("aria-pressed", isAct ? "true" : "false");
        });

        if (lastActiveIdx !== -1 && cur !== lastActiveIdx && !fromScroll && performance.now() >= suppressScrollUntil) {
          scrollToBeat(cur);
        }
        lastActiveIdx = cur;
      });

      return story;
    }

    function realignAllMermaid() {
      mermaidControllers.forEach(function (c) { c.align(); });
    }

    function sync() {
      watchers.forEach(function (fn) { fn(); });
    }

    // Compile root children into viewEl
    compileChildren(srcRoot, viewEl);

    // Mount into target
    mountTarget.innerHTML = "";
    mountTarget.appendChild(viewEl);

    // Initial state sync + Mermaid render
    sync();
    var readyPromise = Promise.all(mermaidControllers.map(function (c) { return c.render(); })).then(function () {
      sync();
      realignAllMermaid();
    });

    // Global ESC & outside-click dismissal for open popovers
    function onDocClick() {
      var closedAny = false;
      popovers.forEach(function (entry) {
        if (!entry.el.hidden && entry.stateKey) {
          state[entry.stateKey] = "";
          closedAny = true;
        }
      });
      if (closedAny) sync();
    }

    function onDocKey(ev) {
      if (ev.key !== "Escape") return;
      var closedAny = false;
      popovers.forEach(function (entry) {
        if (!entry.el.hidden && entry.stateKey) {
          state[entry.stateKey] = "";
          closedAny = true;
        }
      });
      if (closedAny) sync();
    }

    function onWinResize() {
      popovers.forEach(function (entry) {
        if (!entry.el.hidden) positionPopover(entry);
      });
      realignAllMermaid();
    }

    doc.addEventListener("click", onDocClick);
    doc.addEventListener("keydown", onDocKey);
    global.addEventListener("resize", onWinResize);

    var instance = {
      el: viewEl,
      state: state,
      ready: readyPromise,
      sync: sync,
      rerenderMermaid: function () {
        return Promise.all(mermaidControllers.map(function (c) { return c.render(); })).then(function () {
          sync();
          realignAllMermaid();
        });
      },
      destroy: function () {
        doc.removeEventListener("click", onDocClick);
        doc.removeEventListener("keydown", onDocKey);
        global.removeEventListener("resize", onWinResize);
        cleanups.forEach(function (fn) { try { fn(); } catch (e) { /* noop */ } });
        var i = activeViews.indexOf(instance);
        if (i !== -1) activeViews.splice(i, 1);
      }
    };

    activeViews.push(instance);
    return instance;
  }

  // ---- 8. Public API & Theme Observer --------------------------------------

  function refreshTheme() {
    return Promise.all(activeViews.map(function (v) { return v.rerenderMermaid(); }));
  }

  var themeObs = new MutationObserver(function (mutations) {
    for (var i = 0; i < mutations.length; i++) {
      if (mutations[i].attributeName === "data-theme") {
        refreshTheme();
        break;
      }
    }
  });
  themeObs.observe(rootEl, { attributes: true, attributeFilter: ["data-theme"] });

  global.WsView = {
    mount: createView,
    refreshTheme: refreshTheme,
    evalExpr: evalExpr
  };
})(window);
