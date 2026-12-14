/**
 * Splits one agent chat message into the ordered parts the remote-chat
 * timeline renders: prose bubbles (Markdown text) and sandboxed <ws:view>
 * frames. The wire and stored message stay one plain UTF-8 string; splitting
 * is display-only, so an older client shows the raw tags as text.
 *
 * Contract (mirrors internal/wswhiteboard/reply_split.go SplitReplySegments):
 * - A line whose trimmed content is exactly `<ws:split/>` ends the current
 *   prose part, unless it sits inside a fenced code block (``` or ~~~, any
 *   fence length >= 3, closed by a same-char fence at least as long) or inside
 *   a <ws:view> block. Split tags inside inline code spans are text.
 * - A <ws:view ...> block opens on a line that starts at column 0 with
 *   `<ws:view` followed by whitespace, `>` or `/`, outside fenced code, and
 *   runs through the first later line containing `</ws:view>` (the same line
 *   when it already closes there). Its exact source, from `<ws:view` through
 *   `</ws:view>`, becomes one `view` part. An unterminated block stays prose.
 * - Prose parts are trimmed of leading/trailing blank lines; empty prose parts
 *   are dropped. A message with no split tag and no view block yields exactly
 *   one prose part holding the original text unchanged.
 * - Human messages are never split by callers; this function is pure.
 */
export type MessagePart =
  | { kind: "prose"; text: string }
  | { kind: "view"; source: string };

export function splitMessageParts(text: string): MessagePart[] {
  if (!text.trim()) return [];
  if (!text.includes(SPLIT_TAG) && !text.toLowerCase().includes("<ws:view")) {
    return [{ kind: "prose", text }];
  }

  const parts: MessagePart[] = [];
  let fenceChar = "";
  let fenceLen = 0;
  let fenceIndent = 0;
  let from = 0;
  let codeEnd = 0;
  let listIndents: number[] = [];
  let changed = false;
  const backticks = new BacktickClosers();

  for (let pos = 0; pos < text.length;) {
    const nl = text.indexOf("\n", pos);
    const end = nl < 0 ? text.length : nl;
    const line = text.slice(pos, end);

    if (fenceLen > 0) {
      const { body, inside } = removeMarkdownIndent(line, 0, fenceIndent);
      if (inside || isBlankLine(line)) {
        if (isFenceClose(body, fenceChar, fenceLen)) fenceLen = 0;
        pos = end + 1;
        continue;
      }
      // A fenced block closes when its enclosing list item ends.
      fenceLen = 0;
    }

    if (pos >= codeEnd) {
      if (VIEW_OPEN_RE.test(text.slice(pos, Math.min(text.length, pos + 10)))) {
        const close = findViewClose(text, pos + 8);
        if (!close) {
          // Unterminated <ws:view> stays prose and shields subsequent <ws:split/> tags.
          break;
        }
        appendProse(parts, text.slice(from, pos));
        parts.push({ kind: "view", source: text.slice(pos, close.end) });
        from = close.end;
        changed = true;
        listIndents = [];
        backticks.reset();
        const closeNl = text.indexOf("\n", close.end);
        const closeLineEnd = closeNl < 0 ? text.length : closeNl;
        codeEnd = scanInlineBackticks(text, Math.max(close.end, codeEnd), closeLineEnd, backticks);
        pos = closeLineEnd + 1;
        continue;
      }

      const listLine = replyListLine(line, listIndents);
      listIndents = listLine.indents;
      const fence = parseFenceOpen(listLine.body);
      if (fence) {
        fenceChar = fence.ch;
        fenceLen = fence.len;
        fenceIndent = listLine.indent;
      } else if (isReplySplitLine(line)) {
        appendProse(parts, text.slice(from, pos));
        from = end + 1;
        listIndents = [];
        backticks.reset();
        changed = true;
        pos = end + 1;
        continue;
      }
    }

    if (fenceLen === 0 && from <= pos) {
      codeEnd = scanInlineBackticks(text, Math.max(pos, codeEnd), end, backticks);
    }
    pos = end + 1;
  }

  if (!changed) return [{ kind: "prose", text }];
  if (from < text.length) appendProse(parts, text.slice(from));
  return parts;
}

const SPLIT_TAG = "<ws:split/>";
const VIEW_OPEN_RE = /^<ws:view(?=[\s>/])/i;
const VIEW_CLOSE_RE = /<\/ws:view\s*>/gi;
const ASCII_PUNCT = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~";

function findViewClose(text: string, from: number): { start: number; end: number } | undefined {
  VIEW_CLOSE_RE.lastIndex = from;
  const match = VIEW_CLOSE_RE.exec(text);
  if (!match) return undefined;
  return { start: match.index, end: match.index + match[0].length };
}

function isBlankLine(line: string): boolean {
  for (let i = 0; i < line.length; i++) {
    const ch = line[i]!;
    if (ch !== " " && ch !== "\t" && ch !== "\r") return false;
  }
  return true;
}

function trimRightSpaces(line: string): string {
  let end = line.length;
  while (end > 0) {
    const ch = line[end - 1]!;
    if (ch !== " " && ch !== "\t" && ch !== "\r") break;
    end--;
  }
  return line.slice(0, end);
}

function isReplySplitLine(line: string): boolean {
  let start = 0;
  while (start < 3 && start < line.length && line[start] === " ") start++;
  return trimRightSpaces(line.slice(start)) === SPLIT_TAG;
}

function appendProse(parts: MessagePart[], raw: string): void {
  let text = raw.replace(/[\r\n]+$/, "");
  while (text.length > 0) {
    const nl = text.indexOf("\n");
    const first = nl < 0 ? text : text.slice(0, nl);
    if (first.trim() !== "") break;
    if (nl < 0) { text = ""; break; }
    text = text.slice(nl + 1);
  }
  while (text.length > 0) {
    const nl = text.lastIndexOf("\n");
    const last = nl < 0 ? text : text.slice(nl + 1);
    if (last.trim() !== "") {
      parts.push({ kind: "prose", text });
      return;
    }
    if (nl < 0) return;
    text = text.slice(0, nl).replace(/[\r\n]+$/, "");
  }
}

function indentWidth(line: string, column: number): { width: number; leading: number } {
  let width = 0;
  let i = 0;
  while (i < line.length) {
    const ch = line[i]!;
    if (ch === " ") {
      width++;
      i++;
    } else if (ch === "\t") {
      const tab = 4 - ((column + width) % 4);
      width += tab;
      i++;
    } else {
      break;
    }
  }
  return { width, leading: i };
}

function removeMarkdownIndent(line: string, column: number, width: number): { body: string; inside: boolean } {
  let consumed = 0;
  let i = 0;
  while (i < line.length && consumed < width) {
    const ch = line[i]!;
    if (ch === " ") {
      consumed++;
      i++;
    } else if (ch === "\t") {
      const tab = 4 - ((column + consumed) % 4);
      if (consumed + tab > width) {
        const padding = consumed + tab - width;
        return { body: " ".repeat(padding) + line.slice(i + 1), inside: true };
      }
      consumed += tab;
      i++;
    } else {
      break;
    }
  }
  if (consumed < width) return { body: line, inside: false };
  return { body: line.slice(i), inside: true };
}

function parseFenceOpen(line: string): { ch: string; len: number } | undefined {
  let i = 0;
  while (i < line.length && i < 3 && line[i] === " ") i++;
  if (i >= line.length) return undefined;
  const ch = line[i]!;
  if (ch !== "`" && ch !== "~") return undefined;
  let j = i;
  while (j < line.length && line[j] === ch) j++;
  const len = j - i;
  if (len < 3) return undefined;
  const info = line.slice(j).trim();
  if (ch === "`" && info.includes("`")) return undefined;
  return { ch, len };
}

function isFenceClose(line: string, ch: string, minLen: number): boolean {
  let i = 0;
  while (i < line.length && i < 3 && line[i] === " ") i++;
  let j = i;
  while (j < line.length && line[j] === ch) j++;
  if (j - i < minLen) return false;
  return isBlankLine(line.slice(j));
}

function listItemContent(line: string, column: number): { body: string; indent: number } {
  const { width, leading } = indentWidth(line, column);
  if (width > 3 || leading === line.length) return { body: line, indent: 0 };
  let end = leading;
  const marker = line[end]!;
  if (marker === "-" || marker === "+" || marker === "*") {
    end++;
  } else {
    while (end < line.length && line[end]! >= "0" && line[end]! <= "9") end++;
    if (end === leading || end - leading > 9 || end === line.length) return { body: line, indent: 0 };
    if (line[end] !== "." && line[end] !== ")") return { body: line, indent: 0 };
    end++;
  }
  const rest = line.slice(end);
  const markerColumn = width + end - leading;
  if (isBlankLine(rest)) return { body: "", indent: markerColumn + 1 };
  let { width: padding } = indentWidth(rest, column + markerColumn);
  if (padding === 0) return { body: line, indent: 0 };
  if (padding > 4) padding = 1;
  const { body } = removeMarkdownIndent(rest, column + markerColumn, padding);
  return { body, indent: markerColumn + padding };
}

function replyListLine(line: string, indents: number[]): { body: string; indent: number; indents: number[] } {
  if (isBlankLine(line)) return { body: line, indent: 0, indents };
  const { width } = indentWidth(line, 0);
  const next = [...indents];
  while (next.length > 0 && width < next[next.length - 1]!) next.pop();
  let column = 0;
  let cur = line;
  if (next.length > 0) {
    column = next[next.length - 1]!;
    cur = removeMarkdownIndent(cur, 0, column).body;
  }
  while (true) {
    const item = listItemContent(cur, column);
    if (item.indent === 0) return { body: cur, indent: column, indents: next };
    column += item.indent;
    next.push(column);
    cur = item.body;
  }
}

function isATXHeading(line: string): boolean {
  let i = 0;
  while (i < 3 && i < line.length && line[i] === " ") i++;
  let n = 0;
  while (i + n < line.length && line[i + n] === "#") n++;
  if (n < 1 || n > 6) return false;
  const nextPos = i + n;
  return nextPos === line.length || line[nextPos] === " " || line[nextPos] === "\t" || line[nextPos] === "\r";
}

function isSetextUnderline(line: string): boolean {
  let i = 0;
  while (i < 3 && i < line.length && line[i] === " ") i++;
  const trimmed = trimRightSpaces(line.slice(i));
  if (!trimmed) return false;
  const ch = trimmed[0]!;
  if (ch !== "-" && ch !== "=") return false;
  for (let k = 1; k < trimmed.length; k++) {
    if (trimmed[k] !== ch) return false;
  }
  return true;
}

function startsCodeFence(line: string): boolean {
  let column = 0;
  let cur = line;
  while (true) {
    if (parseFenceOpen(cur)) return true;
    const item = listItemContent(cur, column);
    if (item.indent === 0) return false;
    cur = item.body;
    column += item.indent;
  }
}

class BacktickClosers {
  private end = 0;
  private lineStart = 0;
  private runs: Map<number, number[]> | undefined;

  reset(): void {
    this.end = 0;
    this.lineStart = 0;
    this.runs = undefined;
  }

  find(s: string, start: number, count: number): number | undefined {
    if (!this.runs || start >= this.end) {
      if (start > this.lineStart) {
        const nl = s.lastIndexOf("\n", start - 1);
        if (nl >= this.lineStart) this.lineStart = nl + 1;
      }
      const heading = isATXHeading(s.slice(this.lineStart, start));
      this.end = s.length;
      this.runs = new Map();
      for (let i = start; i < s.length;) {
        const ch = s[i]!;
        if (ch === "\n") {
          const nextNl = s.indexOf("\n", i + 1);
          const nextLine = nextNl < 0 ? s.slice(i + 1) : s.slice(i + 1, nextNl);
          if (heading || isATXHeading(nextLine) || isSetextUnderline(nextLine) ||
              isBlankLine(nextLine) || startsCodeFence(nextLine)) {
            this.end = i + 1;
            break;
          }
          i++;
        } else if (ch === "`") {
          let j = i + 1;
          while (j < s.length && s[j] === "`") j++;
          const len = j - i;
          let list = this.runs.get(len);
          if (!list) { list = []; this.runs.set(len, list); }
          list.push(i);
          i = j;
        } else {
          i++;
        }
      }
    }
    const runs = this.runs.get(count);
    if (!runs || runs.length === 0) return undefined;
    let idx = 0;
    while (idx < runs.length && runs[idx]! < start) idx++;
    if (idx > 0) runs.splice(0, idx);
    if (runs.length === 0) return undefined;
    return runs[0]! + count;
  }
}

function scanInlineBackticks(text: string, from: number, end: number, backticks: BacktickClosers): number {
  let codeEnd = from;
  for (let i = from; i < end;) {
    const ch = text[i]!;
    if (ch === "\\") {
      if (i + 1 < end && ASCII_PUNCT.includes(text[i + 1]!)) i++;
      i++;
    } else if (ch === "`") {
      const start = i;
      while (i < end && text[i] === "`") i++;
      const close = backticks.find(text, i, i - start);
      if (close !== undefined) {
        codeEnd = close;
        i = close;
      }
    } else {
      i++;
    }
  }
  return codeEnd;
}
