import { escapeRegExp } from "./dsl.ts";
import type { ViewNodeSpec } from "./types.ts";

export function diagramType(source: string): string {
  var header = String(source).replace(/^\s*%%[^\n]*(?:\n|$)/gm, "").trim();
  return (header.match(/^([\w-]+)/) || ["", ""])[1]!.toLowerCase();
}
export function isFlowDiagram(source: string): boolean { return /^(?:flowchart|graph)$/.test(diagramType(source)); }
export function declaredFlowIds(source: string): Set<string> {
  var ids = new Set<string>();
  if (!isFlowDiagram(source)) return ids;
  // Consume endpoint/edge pairs. Scanning every word around a dash mistakes
  // Mermaid's text edge labels for declarations and fabricates stray nodes.
  function node(text: string) {
    var id = /^[\p{L}\p{N}_]+(?:-(?![-.>])[\p{L}\p{N}_]+)*/u.exec(text);
    if (!id) return null;
    var at = id[0].length;
    while (/\s/.test(text.charAt(at)) && at < text.length) at++;
    var opens: Record<string, string> = { "[": "]", "(": ")", "{": "}" }, stack: string[] = [], quote = "";
    if (opens[text.charAt(at)]) {
      stack.push(opens[text.charAt(at++)]!);
      while (at < text.length && stack.length) {
        var ch = text.charAt(at++);
        if (quote) {
          if (ch === "\\") at++;
          else if (ch === quote) quote = "";
        } else if (ch === '"' || ch === "'") quote = ch;
        else if (opens[ch]) stack.push(opens[ch]!);
        else if (ch === stack[stack.length - 1]) stack.pop();
      }
    }
    var cls = /^:::[\w-]+/.exec(text.slice(at));
    if (cls) at += cls[0].length;
    return { id: id[0], length: at };
  }
  function edge(text: string) {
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
    if (sub) { ids.add(sub[1]!); return; }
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

export function prepareMermaidSource(source: string, nodes: readonly Pick<ViewNodeSpec, "id" | "w" | "h">[]): string {
  if (!isFlowDiagram(source)) return source;
  var out = source;
  // Calibrated against vendored Mermaid 11 with flowchart.padding = 14:
  // Mermaid wraps foreignObject with 4*padding (56px) horizontally and 2*padding (28px) vertically.
  var padX = 56;
  var padY = 28;
  var declared = declaredFlowIds(source);
  var extraDefs: string[] = [];

  nodes.forEach(function (n) {
    if (!n.id || !declared.has(n.id)) return;
    var innerW = Math.max(48, Math.ceil(n.w - padX));
    var innerH = Math.max(20, Math.ceil(n.h - padY));
    var marker = "<span data-wsv-node='" + n.id + "' style='display:block;width:" + innerW + "px;height:" + innerH + "px;'></span>";
    // Append clean node definition override so Mermaid Dagre reserves exact tile geometry
    extraDefs.push("  " + n.id + '["' + marker + '"]');
  });

  if (extraDefs.length) {
    out = out + "\n" + extraDefs.join("\n");
  }
  return out;
}

// These adapters preserve Mermaid's native notation and authored IDs.
export function findNodeHost(svg: Element | null, nodeId: string, type: string): Element | null {
  if (!svg || !nodeId) return null;
  var all = svg.querySelectorAll("[id], [data-id], rect[name]");
  for (var i = 0; i < all.length; i++) {
    var el = all[i]!, id = el.id || "", data = el.getAttribute("data-id"), name = el.getAttribute("name");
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

export function parseEdgeEndpoints(dataId: string | null | undefined, knownIds: readonly string[]): { from: string; to: string } | null {
  // Mermaid 11 emits data-id="L_<FROM>_<TO>_<idx>"
  var m = /^L_(.+)_\d+$/.exec(String(dataId || ""));
  if (!m) return null;
  var body = m[1]!;
  // Match against known node IDs (longest first) for unambiguous underscore handling
  var sorted = knownIds.slice().sort(function (a, b) { return b.length - a.length; });
  for (var i = 0; i < sorted.length; i++) {
    var from = sorted[i]!;
    if (body.indexOf(from + "_") === 0) {
      var rest = body.slice(from.length + 1);
      if (knownIds.indexOf(rest) !== -1) return { from: from, to: rest };
    }
  }
  var parts = body.split("_");
  if (parts.length === 2) return { from: parts[0]!, to: parts[1]! };
  return null;
}


