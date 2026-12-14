interface KeyedState { nodes: Map<string, Node>; versions: Map<string, string>; }
const states = new WeakMap<Node, KeyedState>();

/** A dedicated keyed container retains nodes and skips unchanged record updates. */
export function reconcileKeyedChildren<T, N extends Node>(parent: Node, items: readonly T[], getKey: (item: T) => string,
  createNode: (item: T) => N, updateNode: (node: N, item: T) => void): void {
  let state = states.get(parent);
  if (!state) { state = { nodes: new Map(), versions: new Map() }; states.set(parent, state); }
  const keys = items.map(getKey);
  if (new Set(keys).size !== keys.length) throw new Error("Duplicate DOM key");
  const wanted = new Set(keys);
  for (const [key, node] of state.nodes) {
    if (!wanted.has(key)) { parent.removeChild(node); state.nodes.delete(key); state.versions.delete(key); }
  }
  let cursor = parent.firstChild;
  items.forEach((item, index) => {
    const key = keys[index]!;
    let node = state.nodes.get(key) as N | undefined;
    const version = JSON.stringify(item);
    if (!node) { node = createNode(item); state.nodes.set(key, node); }
    if (state.versions.get(key) !== version) { updateNode(node, item); state.versions.set(key, version); }
    if ((node as Node) !== cursor) parent.insertBefore(node, cursor);
    cursor = node.nextSibling;
  });
}

export function el<K extends keyof HTMLElementTagNameMap>(doc: Document, tag: K, className = "", text = ""): HTMLElementTagNameMap[K] {
  const node = doc.createElement(tag);
  node.className = className;
  if (text) node.textContent = text;
  return node;
}
export function setText(node: Node, value: string): void { if (node.textContent !== value) node.textContent = value; }
export function button(doc: Document, text: string, action: () => void, className = "rc-chip-btn"): HTMLButtonElement {
  const node = el(doc, "button", className, text);
  node.type = "button";
  node.addEventListener("click", action);
  return node;
}
export function field(doc: Document, label: string, multiline = false): HTMLInputElement | HTMLTextAreaElement {
  const node = multiline ? el(doc, "textarea", "rc-input") : el(doc, "input", "rc-input");
  node.setAttribute("aria-label", label);
  node.placeholder = label;
  return node;
}

const MAX_BLOCK_DEPTH = 4;
const MAX_INLINE_DEPTH = 4;
const MAX_LIST_DEPTH = 8;
const MAX_LINK_SCAN = 2048;
const SAFE_LANG_RE = /^[a-z0-9_+-]+$/i;
const WORD_CHAR_RE = /[\p{L}\p{N}]/u;

function isWordChar(ch: string): boolean {
  return ch !== "" && WORD_CHAR_RE.test(ch);
}

function isBlankLine(line: string): boolean {
  for (let i = 0; i < line.length; i++) {
    const ch = line[i]!;
    if (ch !== " " && ch !== "\t") return false;
  }
  return true;
}

function expandLeadingTabs(line: string): string {
  let indent = "";
  let col = 0;
  let i = 0;
  while (i < line.length) {
    const ch = line[i]!;
    if (ch === " ") {
      indent += " ";
      col++;
      i++;
    } else if (ch === "\t") {
      const spaces = 4 - (col % 4);
      indent += " ".repeat(spaces);
      col += spaces;
      i++;
    } else {
      break;
    }
  }
  return i === 0 ? line : indent + line.slice(i);
}

function leadingSpaces(line: string): number {
  let n = 0;
  while (n < line.length && line[n] === " ") n++;
  return n;
}

function removeIndentColumns(line: string, width: number): { body: string; inside: boolean } {
  let col = 0;
  let i = 0;
  while (i < line.length && col < width) {
    const ch = line[i]!;
    if (ch === " ") {
      col++;
      i++;
    } else if (ch === "\t") {
      const tab = 4 - (col % 4);
      if (col + tab > width) {
        return { body: " ".repeat(col + tab - width) + line.slice(i + 1), inside: true };
      }
      col += tab;
      i++;
    } else {
      break;
    }
  }
  return col < width ? { body: line, inside: false } : { body: line.slice(i), inside: true };
}

function isHorizontalRule(line: string): boolean {
  return /^ {0,3}([-*_])(?:[ \t]*\1){2,}[ \t]*$/.test(line);
}

function parseFenceOpen(line: string): { ch: string; len: number; info: string } | undefined {
  const m = /^ {0,3}(`{3,}|~{3,})(.*)$/.exec(line);
  if (!m) return undefined;
  const marker = m[1]!;
  const ch = marker[0]!;
  const info = m[2]!.trim();
  if (ch === "`" && info.includes("`")) return undefined;
  return { ch, len: marker.length, info };
}

function isFenceClose(line: string, ch: string, minLen: number): boolean {
  let i = 0;
  while (i < 3 && i < line.length && line[i] === " ") i++;
  let j = i;
  while (j < line.length && line[j] === ch) j++;
  if (j - i < minLen) return false;
  return isBlankLine(line.slice(j));
}

function parseListItem(expanded: string): {
  indent: number;
  ordered: boolean;
  start: number;
  contentIndent: number;
  text: string;
} | undefined {
  const m = /^( *)([-*+]|(\d{1,9})[.)])(?:[ \t]+(.*)|$)$/.exec(expanded);
  if (!m) return undefined;
  const indent = m[1]!.length;
  const marker = m[2]!;
  const ordered = m[3] !== undefined;
  const start = ordered ? Number(m[3]!) : 1;
  const rest = m[4] ?? "";
  const markerEnd = indent + marker.length;
  const restSpaces = expanded.length - markerEnd - rest.length;
  const contentIndent = markerEnd + (rest ? Math.min(restSpaces, 4) : 1);
  return { indent, ordered, start, contentIndent, text: rest };
}

/**
 * Mirrors renderInline's top-level `_`/`__` decision. A failed closing scan
 * runs to the end of the string, so (as renderInline's deadDelims) each
 * delimiter kind scans at most once and the check stays linear.
 */
function hasUnderscoreEmphasis(text: string): boolean {
  const scan = new InlineText(text);
  let deadSingle = false;
  let deadDouble = false;
  for (let i = 0; i < text.length; i++) {
    if (text[i] !== "_") continue;
    const prev = i > 0 ? text[i - 1]! : "";
    if (isWordChar(prev)) continue;
    if (text[i + 1] === "_") {
      if (!deadDouble && i + 2 < text.length && !/\s/.test(text[i + 2]!)) {
        if (findClosingDouble(scan, i + 2, "_") !== undefined) return true;
        deadDouble = true;
      }
      while (i + 1 < text.length && text[i + 1] === "_") i++;
    } else if (!deadSingle && i + 1 < text.length && !/\s/.test(text[i + 1]!)) {
      if (findClosingSingle(scan, i + 1, "_") !== undefined) return true;
      deadSingle = true;
    }
  }
  return false;
}

/** Reports whether a message string requires Markdown rendering rather than plain text. */
export function needsMarkdown(text: string): boolean {
  if (/[\x60*\[\n]/.test(text)) return true;
  if (/^\s*(?:[-*+]|\d+[.)])\s+/.test(text)) return true;
  if (/^\s*#{1,6}(?:\s|$)/.test(text)) return true;
  if (/^\s*>(?:\s|>|$)/.test(text)) return true;
  if (isHorizontalRule(text)) return true;
  if (/^\s*~~~/.test(text)) return true;
  return hasUnderscoreEmphasis(text);
}

let inlineScanSteps = 0;

/**
 * Cumulative characters visited by inline closing-delimiter, code-span and
 * link scans (including backtick-run table builds). Diagnostics only: tests
 * bound its growth to prove inline rendering stays linear.
 */
export function inlineScanStepCount(): number { return inlineScanSteps; }

interface LinkScan { label: string; url: string; end: number }
interface TickRun { len: number; close: number }

/**
 * One string's inline scan state. Linear-scan invariants:
 * - code-span closers come from a backtick-run table built once in O(n): each
 *   run maps to the start of the next run of the same length (or -1), which is
 *   exactly the first closer any scan from that run's end would find, so a
 *   lookup is O(1) and unmatched runs never rescan to the end of the string;
 * - scanLink results are memoized per `[` position, so repeated delimiter
 *   scans passing the same `[` never re-walk its bounded link window;
 * - callers keep a delimiter kind dead after its first failed closing scan
 *   (renderInline's deadDelims, hasUnderscoreEmphasis), because a failed scan
 *   already walked to the end of the string.
 */
class InlineText {
  readonly s: string;
  private ticks: Map<number, TickRun> | null = null;
  private readonly links = new Map<number, LinkScan | null>();
  constructor(s: string) { this.s = s; }

  /** First backtick run of exactly `count` ticks at or after `from`, where `from` ends a run of `count` ticks. */
  closeTicks(from: number, count: number): number | undefined {
    if (!this.ticks) this.ticks = buildTickRuns(this.s);
    const run = this.ticks.get(from);
    if (run && run.len === count) return run.close < 0 ? undefined : run.close;
    return scanClosingTicks(this.s, from, count);
  }

  link(start: number): LinkScan | undefined {
    let found = this.links.get(start);
    if (found === undefined) {
      found = scanLink(this, start) ?? null;
      this.links.set(start, found);
    }
    return found ?? undefined;
  }
}

/** Keys every maximal backtick run by its end index. */
function buildTickRuns(s: string): Map<number, TickRun> {
  const starts: number[] = [];
  const ends: number[] = [];
  for (let i = s.indexOf("`"); i >= 0; i = s.indexOf("`", i)) {
    let j = i + 1;
    while (j < s.length && s[j] === "`") j++;
    starts.push(i);
    ends.push(j);
    i = j;
  }
  inlineScanSteps += s.length;
  const runs = new Map<number, TickRun>();
  const nextByLen = new Map<number, number>();
  for (let r = starts.length - 1; r >= 0; r--) {
    const len = ends[r]! - starts[r]!;
    runs.set(ends[r]!, { len, close: nextByLen.get(len) ?? -1 });
    nextByLen.set(len, starts[r]!);
  }
  return runs;
}

/** Direct scan for callers whose `from` is not a run end (unreachable from current call sites). */
function scanClosingTicks(s: string, from: number, count: number): number | undefined {
  for (let i = from; i < s.length;) {
    if (s[i] !== "`") { i++; continue; }
    let j = i + 1;
    while (j < s.length && s[j] === "`") j++;
    if (j - i === count) { inlineScanSteps += i - from; return i; }
    i = j;
  }
  inlineScanSteps += s.length - from;
  return undefined;
}

function scanLink(text: InlineText, start: number): LinkScan | undefined {
  const s = text.s;
  const limit = Math.min(s.length, start + MAX_LINK_SCAN + 2);
  let bracketDepth = 0;
  let j = start + 1;
  while (j < limit) {
    const ch = s[j]!;
    if (ch === "\n") break;
    if (ch === "`") {
      let tickEnd = j + 1;
      while (tickEnd < s.length && s[tickEnd] === "`") tickEnd++;
      // A run reaching the limit cannot close inside the window.
      const close = tickEnd < limit ? text.closeTicks(tickEnd, tickEnd - j) : undefined;
      if (close !== undefined && close < limit) { j = close + (tickEnd - j); continue; }
      j = tickEnd;
      continue;
    }
    if (ch === "[") {
      if (++bracketDepth > 4) break;
      j++;
      continue;
    }
    if (ch === "]") {
      if (bracketDepth > 0) { bracketDepth--; j++; continue; }
      break;
    }
    j++;
  }
  inlineScanSteps += Math.min(j, limit) - start;
  if (j >= limit || s[j] !== "]" || j === start + 1 || s[j + 1] !== "(") return undefined;
  const label = s.slice(start + 1, j);
  const urlLimit = Math.min(s.length, j + 2 + MAX_LINK_SCAN + 1);
  let parenDepth = 0;
  let k = j + 2;
  let ok = true;
  while (k < urlLimit) {
    const ch = s[k]!;
    if (ch === "\n" || /\s/.test(ch)) { ok = false; break; }
    if (ch === "(") {
      if (++parenDepth > 2) { ok = false; break; }
    } else if (ch === ")") {
      if (parenDepth === 0) break;
      parenDepth--;
    }
    k++;
  }
  inlineScanSteps += k - j;
  if (!ok || k >= urlLimit || s[k] !== ")" || k === j + 2) return undefined;
  return { label, url: s.slice(j + 2, k), end: k + 1 };
}

function skipCodeOrLink(text: InlineText, k: number): number | undefined {
  const s = text.s;
  if (s[k] === "`") {
    let t = k + 1;
    while (t < s.length && s[t] === "`") t++;
    const close = text.closeTicks(t, t - k);
    return close !== undefined ? close + (t - k) : t;
  }
  if (s[k] === "[") {
    const link = text.link(k);
    if (link) return link.end;
  }
  return undefined;
}

function findClosingDouble(text: InlineText, from: number, ch: string): number | undefined {
  const close = scanClosingDouble(text, from, ch);
  inlineScanSteps += (close ?? text.s.length) - from;
  return close;
}

function findClosingSingle(text: InlineText, from: number, ch: string): number | undefined {
  const close = scanClosingSingle(text, from, ch);
  inlineScanSteps += (close ?? text.s.length) - from;
  return close;
}

function scanClosingDouble(text: InlineText, from: number, ch: string): number | undefined {
  const s = text.s;
  let openSingle = false;
  for (let k = from; k < s.length;) {
    const skipped = skipCodeOrLink(text, k);
    if (skipped !== undefined) { k = skipped; continue; }
    if (s[k] !== ch) { k++; continue; }
    let run = 1;
    while (k + run < s.length && s[k + run] === ch) run++;
    if (run >= 2) {
      const canClose = !/\s/.test(s[k - 1]!);
      if (canClose) {
        if (run === 2) {
          if (ch !== "_" || !isWordChar(k + 2 < s.length ? s[k + 2]! : "")) return k;
        } else if (openSingle) {
          if (ch !== "_" || !isWordChar(k + 3 < s.length ? s[k + 3]! : "")) return k + 1;
        } else if (ch !== "_" || !isWordChar(k + 2 < s.length ? s[k + 2]! : "")) {
          return k;
        }
      }
    } else {
      const prev = s[k - 1]!;
      const next = k + 1 < s.length ? s[k + 1]! : "";
      if (openSingle && !/\s/.test(prev) && (ch !== "_" || !isWordChar(next))) {
        openSingle = false;
      } else if (!openSingle && next !== "" && !/\s/.test(next) && (ch !== "_" || !isWordChar(prev))) {
        openSingle = true;
      }
    }
    k += run;
  }
  return undefined;
}

function scanClosingSingle(text: InlineText, from: number, ch: string): number | undefined {
  const s = text.s;
  for (let k = from; k < s.length;) {
    const skipped = skipCodeOrLink(text, k);
    if (skipped !== undefined) { k = skipped; continue; }
    if (s[k] !== ch) { k++; continue; }
    let run = 1;
    while (k + run < s.length && s[k + run] === ch) run++;
    if (run === 2) {
      k += 2;
      continue;
    }
    const idx = k + run - 1;
    if (!/\s/.test(s[idx - 1]!) && (ch !== "_" || !isWordChar(idx + 1 < s.length ? s[idx + 1]! : ""))) {
      return idx;
    }
    k += run;
  }
  return undefined;
}

function renderInline(doc: Document, parent: HTMLElement, value: string, depth: number): void {
  if (!value) return;
  if (depth >= MAX_INLINE_DEPTH) {
    parent.append(doc.createTextNode(value));
    return;
  }
  const text = new InlineText(value);
  const deadDelims = new Set<string>();
  let pos = 0;
  let textStart = 0;
  const flushText = (upTo: number) => {
    if (upTo > textStart) parent.append(doc.createTextNode(value.slice(textStart, upTo)));
  };

  while (pos < value.length) {
    const ch = value[pos]!;
    if (ch === "`") {
      let tickLen = 1;
      while (pos + tickLen < value.length && value[pos + tickLen] === "`") tickLen++;
      const close = text.closeTicks(pos + tickLen, tickLen);
      if (close !== undefined) {
        flushText(pos);
        let codeText = value.slice(pos + tickLen, close);
        if (codeText.length >= 2 && codeText.startsWith(" ") && codeText.endsWith(" ") && /[^ ]/.test(codeText)) {
          codeText = codeText.slice(1, -1);
        }
        parent.append(el(doc, "code", "", codeText));
        pos = close + tickLen;
        textStart = pos;
        continue;
      }
      pos += tickLen;
      continue;
    }

    if (ch === "[") {
      const link = text.link(pos);
      if (link) {
        flushText(pos);
        let url: URL | undefined;
        try { url = new URL(link.url); } catch { /* Unsupported links stay text. */ }
        if (url && (url.protocol === "http:" || url.protocol === "https:")) {
          const a = el(doc, "a");
          a.href = url.href; a.setAttribute("href", url.href);
          a.target = "_blank"; a.setAttribute("target", "_blank");
          a.rel = "noopener noreferrer"; a.setAttribute("rel", "noopener noreferrer");
          renderInline(doc, a, link.label, depth + 1);
          parent.append(a);
        } else {
          parent.append(doc.createTextNode(value.slice(pos, link.end)));
        }
        pos = link.end;
        textStart = pos;
        continue;
      }
      pos++;
      continue;
    }

    if ((ch === "*" || ch === "_") && value[pos + 1] === ch) {
      const delim = ch + ch;
      const prev = pos > 0 ? value[pos - 1]! : "";
      const next = pos + 2 < value.length ? value[pos + 2]! : "";
      if (next !== "" && !/\s/.test(next) && (ch !== "_" || !isWordChar(prev)) && !deadDelims.has(delim)) {
        const close = findClosingDouble(text, pos + 2, ch);
        if (close !== undefined) {
          flushText(pos);
          const strong = el(doc, "strong");
          renderInline(doc, strong, value.slice(pos + 2, close), depth + 1);
          parent.append(strong);
          pos = close + 2;
          textStart = pos;
          continue;
        }
        deadDelims.add(delim);
      }
      pos += 2;
      continue;
    }

    if (ch === "*" || ch === "_") {
      const prev = pos > 0 ? value[pos - 1]! : "";
      const next = pos + 1 < value.length ? value[pos + 1]! : "";
      if (next !== "" && !/\s/.test(next) && (ch !== "_" || !isWordChar(prev)) && !deadDelims.has(ch)) {
        const close = findClosingSingle(text, pos + 1, ch);
        if (close !== undefined) {
          flushText(pos);
          const em = el(doc, "em");
          renderInline(doc, em, value.slice(pos + 1, close), depth + 1);
          parent.append(em);
          pos = close + 1;
          textStart = pos;
          continue;
        }
        deadDelims.add(ch);
      }
      pos++;
      continue;
    }

    pos++;
  }
  flushText(value.length);
}

interface ListLevel {
  indent: number;
  tag: "ul" | "ol";
  listEl: HTMLElement;
  lastLi: HTMLElement | undefined;
  contentIndent: number;
  hasInline: boolean;
}

function createCodeBlock(doc: Document, parent: HTMLElement, info: string): HTMLElement {
  const pre = el(doc, "pre");
  const code = el(doc, "code", SAFE_LANG_RE.test(info) ? `language-${info}` : "");
  pre.append(code);
  parent.append(pre);
  return code;
}

function renderBlocks(doc: Document, parent: HTMLElement, lines: readonly string[], depth: number): void {
  let paragraph: HTMLElement | undefined;
  const listStack: ListLevel[] = [];
  let fence: { ch: string; len: number; code: HTMLElement; indent: number } | undefined;

  for (let i = 0; i < lines.length; i++) {
    const rawLine = lines[i]!;
    if (fence) {
      if (fence.indent > 0) {
        const { body, inside } = removeIndentColumns(rawLine, fence.indent);
        if (inside || isBlankLine(rawLine)) {
          if (isFenceClose(body, fence.ch, fence.len)) fence = undefined;
          else fence.code.append(doc.createTextNode(body + "\n"));
          continue;
        }
        // A fenced block inside a list item closes if an unindented line ends the item.
        fence = undefined;
        listStack.length = 0;
      } else {
        if (isFenceClose(rawLine, fence.ch, fence.len)) fence = undefined;
        else fence.code.append(doc.createTextNode(rawLine + "\n"));
        continue;
      }
    }

    if (isBlankLine(rawLine)) {
      paragraph = undefined;
      continue;
    }

    const expanded = expandLeadingTabs(rawLine);
    const spaces = leadingSpaces(expanded);
    const top = listStack[listStack.length - 1];
    const inListIndent = top !== undefined && spaces >= Math.max(top.indent + 2, 2);

    if (!inListIndent && isHorizontalRule(expanded)) {
      paragraph = undefined;
      listStack.length = 0;
      parent.append(el(doc, "hr"));
      continue;
    }

    if (!inListIndent && depth < MAX_BLOCK_DEPTH && /^ {0,3}>(?:\s|>|$)/.test(rawLine)) {
      paragraph = undefined;
      listStack.length = 0;
      const quoteLines: string[] = [];
      while (i < lines.length && /^ {0,3}>(?:\s|>|$)/.test(lines[i]!)) {
        quoteLines.push(lines[i]!.replace(/^ {0,3}> ?/, ""));
        i++;
      }
      i--;
      const bq = el(doc, "blockquote");
      renderBlocks(doc, bq, quoteLines, depth + 1);
      parent.append(bq);
      continue;
    }

    if (!inListIndent) {
      const openFence = parseFenceOpen(rawLine);
      if (openFence) {
        paragraph = undefined;
        listStack.length = 0;
        fence = { ch: openFence.ch, len: openFence.len, code: createCodeBlock(doc, parent, openFence.info), indent: 0 };
        continue;
      }
    }

    if (!inListIndent) {
      const heading = /^ {0,3}(#{1,6})(?:[ \t]+(.*)|$)$/.exec(expanded);
      if (heading) {
        paragraph = undefined;
        listStack.length = 0;
        // Clamp ##### and ###### to <h4> so headings align with mobile h1..h4 styling.
        const level = Math.min(4, heading[1]!.length) as 1 | 2 | 3 | 4;
        const h = el(doc, `h${level}`);
        const content = (heading[2] ?? "").trim().replace(/(?:^|[ \t]+)#+$/, "").trim();
        if (content) renderInline(doc, h, content, 0);
        parent.append(h);
        continue;
      }
    }

    const item = parseListItem(expanded);
    if (item) {
      paragraph = undefined;
      const tag: "ul" | "ol" = item.ordered ? "ol" : "ul";
      while (listStack.length > 0 && item.indent < listStack[listStack.length - 1]!.indent) {
        listStack.pop();
      }
      const curTop = listStack[listStack.length - 1];
      if (!curTop) {
        const listEl = el(doc, tag);
        if (tag === "ol" && item.start !== 1) listEl.setAttribute("start", String(item.start));
        parent.append(listEl);
        listStack.push({ indent: item.indent, tag, listEl, lastLi: undefined, contentIndent: item.contentIndent, hasInline: false });
      } else if (item.indent >= curTop.indent + 2 && curTop.lastLi && listStack.length < MAX_LIST_DEPTH) {
        const listEl = el(doc, tag);
        if (tag === "ol" && item.start !== 1) listEl.setAttribute("start", String(item.start));
        curTop.lastLi.append(listEl);
        listStack.push({ indent: item.indent, tag, listEl, lastLi: undefined, contentIndent: item.contentIndent, hasInline: false });
      } else if (curTop.tag !== tag) {
        listStack.pop();
        const outer = listStack[listStack.length - 1];
        const listEl = el(doc, tag);
        if (tag === "ol" && item.start !== 1) listEl.setAttribute("start", String(item.start));
        (outer?.lastLi ?? parent).append(listEl);
        listStack.push({ indent: item.indent, tag, listEl, lastLi: undefined, contentIndent: item.contentIndent, hasInline: false });
      }
      const active = listStack[listStack.length - 1]!;
      const li = el(doc, "li");
      if (item.text) renderInline(doc, li, item.text, 0);
      active.listEl.append(li);
      active.lastLi = li;
      active.contentIndent = item.contentIndent;
      active.hasInline = Boolean(item.text);
      continue;
    }

    while (listStack.length > 0 && spaces < Math.max(listStack[listStack.length - 1]!.indent + 2, 2)) {
      listStack.pop();
    }
    const contTop = listStack[listStack.length - 1];
    if (contTop?.lastLi) {
      const stripCols = Math.min(spaces, Math.max(2, contTop.contentIndent));
      const { body } = removeIndentColumns(rawLine, stripCols);
      const nestedFence = parseFenceOpen(body);
      if (nestedFence) {
        fence = {
          ch: nestedFence.ch,
          len: nestedFence.len,
          code: createCodeBlock(doc, contTop.lastLi, nestedFence.info),
          indent: stripCols,
        };
        contTop.hasInline = false;
        continue;
      }
      if (contTop.hasInline) contTop.lastLi.append(doc.createTextNode(" "));
      renderInline(doc, contTop.lastLi, expanded.trim(), 0);
      contTop.hasInline = true;
      continue;
    }

    if (!paragraph) {
      paragraph = el(doc, "p");
      parent.append(paragraph);
    } else {
      paragraph.append(el(doc, "br"));
    }
    renderInline(doc, paragraph, rawLine, 0);
  }
}

/** Bounded block and inline Markdown parsing; raw HTML and unsupported links stay text nodes. */
export function markdown(doc: Document, text: string): HTMLElement {
  const host = el(doc, "div", "rc-markdown");
  renderBlocks(doc, host, text.replace(/\r\n?/g, "\n").split("\n"), 0);
  return host;
}
