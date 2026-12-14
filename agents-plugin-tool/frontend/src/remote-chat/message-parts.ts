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
  // Spine placeholder: the implementation leaf replaces this body.
  return text.trim() ? [{ kind: "prose", text }] : [];
}
