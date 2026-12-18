import type { ChartBlockSpec, MermaidBlockSpec, PreprocessResult, ViewBeatSpec, ViewNodeSpec, ViewSceneSpec, ViewState } from "./types.ts";

function decodeEntities(value: string): string {
  const named: Record<string, string> = { amp: "&", lt: "<", gt: ">", quot: '"', apos: "'" };
  return value.replace(/&(?:amp|lt|gt|quot|apos|#\d+|#x[\da-f]+);/gi, (entity) => {
    const key = entity.slice(1, -1);
    if (key[0] !== "#") return named[key.toLowerCase()] ?? entity;
    const code = key[1]?.toLowerCase() === "x" ? parseInt(key.slice(2), 16) : parseInt(key.slice(1), 10);
    return code > 0 && code <= 0x10ffff && !(code >= 0xd800 && code <= 0xdfff) ? String.fromCodePoint(code) : "\ufffd";
  });
}


export function stripQuotes(s: string): string {
  if ((s.startsWith('"') && s.endsWith('"')) || (s.startsWith("'") && s.endsWith("'"))) return s.slice(1, -1);
  return s;
}

export function parseStateSpec(spec: string | null | undefined): ViewState {
  var out: ViewState = Object.create(null);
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

function atomStateKey(atom: string): string {
  var s = atom.trim();
  if (!s) return "";
  var m = /^(?:!empty|not-empty)\s+([a-zA-Z0-9_.-]+)$/.exec(s) || /^([a-zA-Z0-9_.-]+)\s+(?:!empty|not-empty)$/.exec(s);
  if (m) return m[1]!;
  m = /^empty\s+([a-zA-Z0-9_.-]+)$/.exec(s) || /^([a-zA-Z0-9_.-]+)\s+empty$/.exec(s);
  if (m) return m[1]!;
  m = /^([a-zA-Z0-9_.-]+)\s+in\s+(.+)$/.exec(s);
  if (m) return m[1]!;
  m = /^([a-zA-Z0-9_.-]+)\s*(==|!=)\s*(.*)$/.exec(s);
  if (m) return m[1]!;
  if (s.charAt(0) === "!") return s.slice(1).trim();
  return s;
}

export function exprReferencesStateKey(expr: string | null | undefined, key: string): boolean {
  if (!expr || !key) return false;
  var orParts = String(expr).split("||");
  for (var i = 0; i < orParts.length; i++) {
    var andParts = orParts[i]!.split("&&");
    for (var j = 0; j < andParts.length; j++) {
      if (atomStateKey(andParts[j]!) === key) return true;
    }
  }
  return false;
}

export function evalAtom(atom: string, state: ViewState): boolean {
  var s = atom.trim();
  if (!s) return false;
  var m = /^(?:!empty|not-empty)\s+([a-zA-Z0-9_.-]+)$/.exec(s) || /^([a-zA-Z0-9_.-]+)\s+(?:!empty|not-empty)$/.exec(s);
  if (m) return String(state[m[1]!] == null ? "" : state[m[1]!]).trim().length > 0;
  m = /^empty\s+([a-zA-Z0-9_.-]+)$/.exec(s) || /^([a-zA-Z0-9_.-]+)\s+empty$/.exec(s);
  if (m) return String(state[m[1]!] == null ? "" : state[m[1]!]).trim().length === 0;
  m = /^([a-zA-Z0-9_.-]+)\s+in\s+(.+)$/.exec(s);
  if (m) {
    var cur = String(state[m[1]!] == null ? "" : state[m[1]!]);
    return m[2]!.split(",").map(function (x) { return stripQuotes(x.trim()); }).indexOf(cur) !== -1;
  }
  m = /^([a-zA-Z0-9_.-]+)\s*(==|!=)\s*(.*)$/.exec(s);
  if (m) {
    var lhs = String(state[m[1]!] == null ? "" : state[m[1]!]);
    var rhs = stripQuotes(m[3]!.trim());
    return m[2]! === "==" ? lhs === rhs : lhs !== rhs;
  }
  if (s.charAt(0) === "!") return !String(state[s.slice(1).trim()] || "").trim();
  return String(state[s] == null ? "" : state[s]).trim().length > 0;
}

export function evalExpr(expr: string | null | undefined, state: ViewState): boolean {
  if (!expr) return true;
  var orParts = String(expr).split("||");
  for (var i = 0; i < orParts.length; i++) {
    var andParts = orParts[i]!.split("&&");
    var ok = true;
    for (var j = 0; j < andParts.length; j++) {
      if (!evalAtom(andParts[j]!, state)) { ok = false; break; }
    }
    if (ok) return true;
  }
  return false;
}

export function extractPrimaryKey(expr: string | null | undefined): string {
  var m = /(?:!empty\s+|not-empty\s+|empty\s+|!)?([a-zA-Z0-9_.-]+)/.exec(String(expr || "").trim());
  return m ? m[1]! : "";
}

export function dedent(text: string | null | undefined): string {
  var lines = String(text || "").replace(/\r\n?/g, "\n").split("\n");
  while (lines.length && !lines[0]!.trim()) lines.shift();
  while (lines.length && !lines[lines.length - 1]!.trim()) lines.pop();
  var minIndent = Infinity;
  lines.forEach(function (l) {
    if (!l.trim()) return;
    var m = /^(\s*)/.exec(l);
    if (m && m[1]!.length < minIndent) minIndent = m[1]!.length;
  });
  if (!isFinite(minIndent)) minIndent = 0;
  return lines.map(function (l) { return l.slice(minIndent); }).join("\n");
}

export function parseTagAttrs(attrStr: string | null | undefined): Record<string, string> {
  var attrs: Record<string, string> = {};
  var re = /([a-zA-Z0-9_:-]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>/]+)))?/g;
  var m;
  while ((m = re.exec(attrStr || "")) !== null) {
    var val = m[2] !== undefined ? m[2] : (m[3] !== undefined ? m[3] : (m[4] !== undefined ? m[4] : "true"));
    if (typeof document !== "undefined") {
      var decoder = document.createElement("textarea");
      decoder.innerHTML = val.replace(/</g, "&lt;");
      attrs[m[1]!.toLowerCase()] = decoder.value;
    } else {
      attrs[m[1]!.toLowerCase()] = decodeEntities(val);
    }
  }
  return attrs;
}

export function scanTagEnd(src: string, start: number): number {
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

export function stripNamedAttr(rawAttrs: string, targetLower: string): string {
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

export function expandSelfClosing(html: string): string {
  var src = String(html || ""), out = "", pos = 0;
  var re = /<((?:ws|v):[a-z][a-z0-9-]*)(?=[\s/>])/gi;
  var m;
  while ((m = re.exec(src))) {
    var tagStart = m.index;
    if (tagStart < pos) continue;
    var name = m[1]!;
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

export function escapeRegExp(s: string): string {
  return String(s).replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

export function splitCsv(s: string | null | undefined): string[] {
  if (!s) return [];
  return String(s).split(",").map(function (x) { return x.trim(); }).filter(Boolean);
}

export function extractTermBodies(raw: string, bodies: string[]): string {
  // Keep block definitions out of the inline term until after HTML parsing:
  // a nested <p> would otherwise close its surrounding prose paragraph.
  var src = String(raw || ""), out = "", pos = 0;
  var openRe = /<v:term(?=[\s/>])/gi;
  var closeRe = /<\/v:term\s*>/gi;
  var m;
  while ((m = openRe.exec(src))) {
    var tagStart = m.index;
    if (tagStart < pos) continue;
    var attrStart = tagStart + m[0]!.length;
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

// Literal HTML contexts and never-pushed void tags, mirroring the Go view
// scanner (ws_view.go isLiteralHTMLTag, htmlblock.go voidTags).
var CHART_LITERAL_TAGS = new Set(["code", "pre", "script", "style", "textarea"]);
var CHART_SCAN_VOID_TAGS = new Set(("area base br col embed hr img input link meta source track wbr " +
  "p li dt dd option optgroup tr td th thead tbody tfoot rt rp colgroup caption").split(" "));

interface ChartScanFrame {
  name: string;
  /** Literal tags on the stack up to and including this frame. */
  literal: number;
  /** Inside raw <v:mermaid> diagram source (not a nested node/scene/beat). */
  diagram: boolean;
}

/**
 * Index of the ">" ending a tag whose attributes start at start, or -1 at EOF.
 * Like the HTML tokenizer, quotes only delimit attribute values (after "="), so
 * an apostrophe in an attribute name or prose ("a<b it's") never opens a quote.
 */
function scanHtmlTagEnd(src: string, start: number): number {
  var n = src.length;
  for (var i = start; i < n; i++) {
    var ch = src.charAt(i);
    if (ch === ">") return i;
    if (ch !== "=") continue;
    i++;
    while (i < n && /\s/.test(src.charAt(i))) i++;
    var q = src.charAt(i);
    if (q === '"' || q === "'") {
      var close = src.indexOf(q, i + 1);
      if (close < 0) return -1;
      i = close;
    } else {
      i--;
    }
  }
  return -1;
}

function tagSelfCloses(src: string, attrStart: number, end: number): boolean {
  var j = end - 1;
  while (j >= attrStart && /\s/.test(src.charAt(j))) j--;
  return j >= attrStart && src.charAt(j) === "/";
}

/**
 * Lifts raw <v:chart> JSON bodies out of the markup before any other DSL pass or
 * HTML parsing, so "<", quotes, "</v:" or Mermaid/term tags inside JSON strings
 * are never tokenized. The body ends at the first </v:chart\s*> (no attributes,
 * no "/"). Each chart becomes an empty placeholder carrying data-wsv-chart-idx;
 * forged indices are stripped. Like the Go view scanner, a lexical tag stack
 * keeps <v:chart> inside code/pre/script/style/textarea or raw <v:mermaid>
 * source literal (not extracted). An unclosed chart stops extraction and keeps
 * its markup. The scan is linear: one pass over "<" with amortized stack pops.
 */
export function extractChartBodies(raw: string, blocks: ChartBlockSpec[]): string {
  var src = String(raw || ""), out = "", pos = 0;
  var closeRe = /<\/v:chart\s*>/gi;
  var nameRe = /[A-Za-z][^\s/>]*/y;
  var stack: ChartScanFrame[] = [];
  var onStack = new Map<string, number>();
  var i = src.indexOf("<");
  while (i >= 0) {
    var c = src.charAt(i + 1);
    if (c === "!" || c === "?") {
      // Comments and bogus comments are opaque, as in the HTML tokenizer. (Char
      // checks: this runtime is inlined into HTML, so it never spells the opener.)
      var isComment = c === "!" && src.charAt(i + 2) === "-" && src.charAt(i + 3) === "-";
      var stop = isComment ? src.indexOf("-->", i + 4) : src.indexOf(">", i + 2);
      if (stop < 0) break;
      i = src.indexOf("<", stop + 1);
      continue;
    }
    var isEnd = c === "/";
    nameRe.lastIndex = isEnd ? i + 2 : i + 1;
    var nm = nameRe.exec(src);
    if (!nm) { i = src.indexOf("<", i + 1); continue; }
    var name = nm[0].toLowerCase();
    var attrStart = nameRe.lastIndex;
    var end = scanHtmlTagEnd(src, attrStart);
    if (end < 0) break;
    if (isEnd) {
      if (onStack.get(name)) {
        for (;;) {
          var popped = stack.pop()!;
          onStack.set(popped.name, onStack.get(popped.name)! - 1);
          if (popped.name === name) break;
        }
      }
      i = src.indexOf("<", end + 1);
      continue;
    }
    var top = stack.length ? stack[stack.length - 1]! : null;
    var literal = top !== null && top.literal > 0;
    var diagram = top !== null && top.diagram;
    var rawAttrs = src.slice(attrStart, end);
    if (name === "v:chart" && (literal || diagram)) {
      // Literal/diagram-source charts stay byte-identical, minus any forged index.
      var kept = stripNamedAttr(rawAttrs, "data-wsv-chart-idx");
      if (kept !== rawAttrs) {
        out += src.slice(pos, attrStart) + kept;
        pos = end;
      }
      i = src.indexOf("<", end + 1);
      continue;
    }
    var selfClosing = tagSelfCloses(src, attrStart, end);
    if (name !== "v:chart") {
      if (!selfClosing && !CHART_SCAN_VOID_TAGS.has(name)) {
        stack.push({
          name: name,
          literal: (top ? top.literal : 0) + (CHART_LITERAL_TAGS.has(name) ? 1 : 0),
          diagram: name === "v:mermaid" ? true : (name === "v:node" || name === "v:scene" || name === "v:beat") ? false : diagram
        });
        onStack.set(name, (onStack.get(name) || 0) + 1);
      }
      i = src.indexOf("<", end + 1);
      continue;
    }
    var body = "";
    var next = end + 1;
    if (selfClosing) {
      rawAttrs = rawAttrs.slice(0, rawAttrs.lastIndexOf("/"));
    } else {
      closeRe.lastIndex = end + 1;
      var closeMatch = closeRe.exec(src);
      if (!closeMatch) {
        out += src.slice(pos, i) + "<v:chart" + stripNamedAttr(rawAttrs, "data-wsv-chart-idx") + ">";
        pos = end + 1;
        break;
      }
      body = src.slice(end + 1, closeMatch.index);
      next = closeMatch.index + closeMatch[0].length;
    }
    var cleanAttrs = stripNamedAttr(rawAttrs, "data-wsv-chart-idx");
    var idx = blocks.length;
    blocks.push({ attrs: parseTagAttrs(cleanAttrs), source: body });
    out += src.slice(pos, i) + "<v:chart" + cleanAttrs + ' data-wsv-chart-idx="' + idx + '"></v:chart>';
    pos = next;
    i = src.indexOf("<", pos);
  }
  return pos === 0 ? src : out + src.slice(pos);
}

export function preprocessDsl(rawDsl: string): PreprocessResult {
  var mmdBlocks: MermaidBlockSpec[] = [];
  var chartBlocks: ChartBlockSpec[] = [];
  var replaced = extractChartBodies(String(rawDsl || ""), chartBlocks).replace(
    /<v:mermaid(\b[^>]*)>([\s\S]*?)<\/v:mermaid>/gi,
    function (_: string, attrStr: string, body: string) {
      var idx = mmdBlocks.length;
      var nodes: ViewNodeSpec[] = [];
      var scenes: ViewSceneSpec[] = [];
      var beats: ViewBeatSpec[] = [];
      var raw = body;

      // 1. Extract <v:node ...>...</v:node> and self-closing <v:node ... />
      raw = raw.replace(
        /<v:node(\b[^>]*?)(?:\/>|>([\s\S]*?)<\/v:node>)/gi,
        function (__n: string, nAttr: string, nBody: string | undefined) {
          var a = parseTagAttrs(nAttr);
          var title = a.title || a["for"] || "";
          var summary = a.summary || a.subtitle || "";
          var badge = a.badge || "";
          var detailHtml = (nBody || "").trim();
          var parsedW = parseInt(a.w || "", 10);
          var parsedH = parseInt(a.h || "", 10);
          var explicitW = (parsedW > 0) ? parsedW : 0;
          var explicitH = (parsedH > 0) ? parsedH : 0;
          var w = explicitW > 0 ? Math.max(160, explicitW) : 340;
          var h = Math.max(explicitH, detailHtml ? 140 : (summary ? 74 : 52));
          nodes.push({
            id: a["for"] || a.node || "",
            title: title,
            summary: summary,
            badge: badge,
            tone: a.tone || "default",
            explicitW: explicitW,
            explicitH: explicitH,
            w: w,
            h: h,
            detailHtml: detailHtml
          });
          return "";
        }
      );

      // 2. Extract <v:scene ... /> or <v:scene ...></v:scene>
      raw = raw.replace(
        /<v:scene(\b[^>]*?)(?:\/>|>[\s\S]*?<\/v:scene>)/gi,
        function (__sc: string, scAttr: string) {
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
        function (__bt: string, btAttr: string, btBody: string | undefined) {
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

  var termBodies: string[] = [];
  return {
    html: expandSelfClosing(extractTermBodies(replaced, termBodies)),
    mmdBlocks: mmdBlocks,
    termBodies: termBodies,
    chartBlocks: chartBlocks
  };
}

export function assignSourceLocators(root: Element): Map<Element, string> {
  var map = new Map<Element, string>();
  function walk(node: Element, loc: string) {
    map.set(node, loc);
    var counts: Record<string, number> = Object.create(null);
    for (var c = node.firstElementChild; c; c = c.nextElementSibling) {
      var tag = c.tagName.toLowerCase();
      var idx = counts[tag] || 0;
      counts[tag] = idx + 1;
      walk(c, loc ? (loc + "/" + tag + "[" + idx + "]") : (tag + "[" + idx + "]"));
    }
  }
  walk(root, "");
  return map;
}
