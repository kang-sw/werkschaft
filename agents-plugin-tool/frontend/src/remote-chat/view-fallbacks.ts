/**
 * Phase 1 fallbacks for <ws:view> constructs whose renderers (Mermaid,
 * Vega-Lite charts, KaTeX) are not loaded inside the sandboxed remote-chat
 * frame.
 *
 * Runs on the host before the source is embedded into the frame document:
 * - `<v:mermaid ...>SRC</v:mermaid>` becomes a collapsed `<details>` card
 *   (title + fallback badge, a one-line note, and the escaped source);
 * - `<v:chart ...>JSON</v:chart>` (or self-closing `<v:chart/>`) becomes a
 *   collapsed `<details>` card with the chart note and escaped Vega-Lite spec;
 * - `<v:term ... formula="F" ...>` (paired or self-closing) becomes its label,
 *   an inline `<code>` pill with the raw formula, and a fallback badge.
 * Everything emitted is plain markup the ws-view compiler and sanitizer keep
 * (details/summary/p/pre/code/span, v:badge, the `wsv-muted` class).
 *
 * The scan is linear: it walks `<` positions with indexOf, skips whole tags
 * with ws-view's quote-aware scanTagEnd (so `<v:mermaid` or `<v:chart` inside
 * an attribute value is never matched), and stops rewriting at the first
 * unterminated tag, leaving the remaining text unchanged.
 */
import { dedent, parseTagAttrs, scanTagEnd } from "../ws-view/dsl.ts";

interface FallbackStrings {
  diagram: string;
  chart: string;
  badge: string;
  note: string;
  chartNote: string;
  formula: string;
}

const STRINGS: Record<"en" | "ko", FallbackStrings> = {
  en: {
    diagram: "Diagram",
    chart: "Chart",
    badge: "Fallback",
    note: "Diagram renderer arrives later; showing the source.",
    chartNote: "Chart renderer is unavailable here; showing the Vega-Lite spec.",
    formula: "formula",
  },
  ko: {
    diagram: "다이어그램",
    chart: "차트",
    badge: "폴백",
    note: "다이어그램 렌더러는 후속 단계에서 제공됩니다. 지금은 소스를 보여줘요.",
    chartNote: "여기서는 차트 렌더러를 사용할 수 없어 Vega-Lite 스펙을 보여줘요.",
    formula: "수식 폴백",
  },
};

function escapeHtml(text: string): string {
  return text.replace(/[&<>"']/g, (ch) => ch === "&" ? "&amp;" : ch === "<" ? "&lt;" : ch === ">" ? "&gt;" : ch === '"' ? "&quot;" : "&#39;");
}

function isNameChar(code: number): boolean {
  return (code >= 97 && code <= 122) || (code >= 65 && code <= 90) || (code >= 48 && code <= 57) || code === 58 || code === 45 || code === 95;
}

/** Lowercased tag name starting at `at` (just past `<`), or "" when none. */
function tagNameAt(src: string, at: number): string {
  const first = src.charCodeAt(at);
  if (!((first >= 97 && first <= 122) || (first >= 65 && first <= 90))) return "";
  let end = at + 1;
  while (end < src.length && isNameChar(src.charCodeAt(end))) end++;
  return src.slice(at, end).toLowerCase();
}

/** Start/end of the first `</name\s*>` at or after `from`, case-insensitive; null when absent. */
function findClose(src: string, name: string, from: number): { start: number; end: number } | null {
  let i = from;
  while ((i = src.indexOf("</", i)) !== -1) {
    const nameEnd = i + 2 + name.length;
    if (src.slice(i + 2, nameEnd).toLowerCase() === name) {
      let j = nameEnd;
      while (j < src.length && /\s/.test(src.charAt(j))) j++;
      if (src.charAt(j) === ">") return { start: i, end: j + 1 };
    }
    i += 2;
  }
  return null;
}

function fallbackCard(rawAttrs: string, body: string, defaultTitle: string, note: string, badge: string, allowLabel = false): string {
  const attrs = parseTagAttrs(rawAttrs);
  const title = (attrs.title || (allowLabel ? attrs.label : "") || "").trim() || defaultTitle;
  return "<details><summary><span>" + escapeHtml(title) + "</span> <v:badge tone=\"purple\">" + badge + "</v:badge></summary>" +
    "<p class=\"wsv-muted\">" + note + "</p><pre><code>" + escapeHtml(dedent(body)) + "</code></pre></details>";
}

function formulaPill(attrs: Record<string, string>, s: FallbackStrings): string {
  const label = (attrs.label || attrs.title || "").trim();
  return (label ? "<span>" + escapeHtml(label) + "</span> " : "") +
    "<code>" + escapeHtml(attrs.formula || "") + "</code> <v:badge tone=\"purple\">" + s.formula + "</v:badge>";
}

/** Rewrites Mermaid, Vega-Lite charts, and formula terms to their Phase 1 fallbacks; other text is unchanged. */
export function applyViewFallbacks(source: string, lang: string): string {
  const s = /^ko(?:$|[-_])/i.test(lang) ? STRINGS.ko : STRINGS.en;
  let out = "";
  let pos = 0;
  let i = 0;
  // Once a close tag is known to be absent, later searches would rescan to the end.
  let mermaidClosable = true;
  let chartClosable = true;
  let termClosable = true;
  while ((i = source.indexOf("<", i)) !== -1) {
    if (source.startsWith("<!--", i)) {
      const close = source.indexOf("-->", i + 4);
      if (close < 0) break;
      i = close + 3;
      continue;
    }
    const name = tagNameAt(source, i + 1);
    if (!name) { i++; continue; }
    const attrStart = i + 1 + name.length;
    const end = scanTagEnd(source, attrStart);
    if (end < 0) break;
    const rawAttrs = source.slice(attrStart, end);
    const selfClosing = /\/\s*$/.test(rawAttrs);
    if (name === "v:mermaid" && !selfClosing && mermaidClosable) {
      const close = findClose(source, name, end + 1);
      if (!close) { mermaidClosable = false; i = end + 1; continue; }
      out += source.slice(pos, i) + fallbackCard(rawAttrs, source.slice(end + 1, close.start), s.diagram, s.note, s.badge, true);
      pos = i = close.end;
      continue;
    }
    if (name === "v:chart") {
      if (selfClosing) {
        out += source.slice(pos, i) + fallbackCard(rawAttrs.replace(/\/\s*$/, ""), "", s.chart, s.chartNote, s.badge);
        pos = i = end + 1;
        continue;
      }
      if (chartClosable) {
        const close = findClose(source, name, end + 1);
        if (!close) { chartClosable = false; i = end + 1; continue; }
        out += source.slice(pos, i) + fallbackCard(rawAttrs, source.slice(end + 1, close.start), s.chart, s.chartNote, s.badge);
        pos = i = close.end;
        continue;
      }
    }
    if (name === "v:term") {
      const attrs = parseTagAttrs(selfClosing ? rawAttrs.replace(/\/\s*$/, "") : rawAttrs);
      if (Object.prototype.hasOwnProperty.call(attrs, "formula")) {
        if (selfClosing) {
          out += source.slice(pos, i) + formulaPill(attrs, s);
          pos = i = end + 1;
          continue;
        }
        const close = termClosable ? findClose(source, name, end + 1) : null;
        if (close) {
          out += source.slice(pos, i) + formulaPill(attrs, s);
          pos = i = close.end;
          continue;
        }
        termClosable = false;
      }
    }
    i = end + 1;
  }
  return pos === 0 ? source : out + source.slice(pos);
}
