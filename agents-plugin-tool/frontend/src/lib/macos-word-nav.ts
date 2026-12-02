// Windows-style Ctrl+Arrow / Ctrl+Backspace / Ctrl+Delete word navigation for
// text inputs on macOS. Always active on macOS, a no-op elsewhere. A capture
// listener on the document sees events before capsules.js (div.wsc-editor)
// stops propagation in its bubble-phase handlers. Password inputs are left to
// the browser: their word structure must not steer the caret or deletions.

// Built as a classic script (window.WsMacWordNav) that the mention bundle
// carries ahead of the capsule editor; build.mjs installs it on the document.

interface PlatformNav {
  platform?: string;
  userAgentData?: { platform?: string };
}

interface InstallOptions {
  isMac?: boolean;
}

type EditableField = HTMLInputElement | HTMLTextAreaElement;
type ModifiableSelection = Selection & { modify(alter: string, direction: string, granularity: string): void };

const TEXT_TYPES: Record<string, number> = { text: 1, search: 1, url: 1, tel: 1 };
const WORD = /[\p{L}\p{M}\p{N}_]/u;
const SPACE = /\s/;

export function isMac(nav?: PlatformNav | null): boolean {
  const n = nav || (typeof navigator !== "undefined" ? (navigator as PlatformNav) : null);
  if (!n) return false;
  const p = (n.userAgentData && n.userAgentData.platform) || n.platform || "";
  return /^(Mac|iPhone|iPad|iPod)/i.test(p);
}

function cls(ch: string | undefined): number {
  const c = ch as string;
  return SPACE.test(c) ? 0 : WORD.test(c) ? 1 : 2;
}

// True when UTF-16 index i falls between the high and low halves of a pair.
function splitsPair(text: string, i: number): boolean {
  if (i <= 0 || i >= text.length) return false;
  const hi = text.charCodeAt(i - 1);
  const lo = text.charCodeAt(i);
  return hi >= 0xd800 && hi <= 0xdbff && lo >= 0xdc00 && lo <= 0xdfff;
}

// Range edges widened to whole code points: a start moves back, an end moves forward.
function pairStart(text: string, i: number): number {
  return splitsPair(text, i) ? i - 1 : i;
}
function pairEnd(text: string, i: number): number {
  return splitsPair(text, i) ? i + 1 : i;
}

// Backward: skip whitespace, then one run of the same class. A caret inside a
// pair moves to the pair end first, so the whole code point is consumed.
export function wordLeft(text: string, at: number): number {
  let i = at;
  if (splitsPair(text, i)) i++;
  const chars = Array.from(text.slice(0, i));
  let k = chars.length;
  while (k > 0 && cls(chars[k - 1]) === 0) k--;
  if (k > 0) {
    const c = cls(chars[k - 1]);
    while (k > 0 && cls(chars[k - 1]) === c) k--;
  }
  return chars.slice(0, k).join("").length;
}

// Forward: skip one run of the same class, then trailing whitespace. A caret
// inside a pair moves to the pair start first, for the same reason.
export function wordRight(text: string, at: number): number {
  let i = at;
  if (splitsPair(text, i)) i--;
  const chars = Array.from(text.slice(i));
  const n = chars.length;
  let k = 0;
  if (k < n && cls(chars[k]) !== 0) {
    const c = cls(chars[k]);
    while (k < n && cls(chars[k]) === c) k++;
  }
  while (k < n && cls(chars[k]) === 0) k++;
  return i + chars.slice(0, k).join("").length;
}

function editableKind(t: EventTarget | null): "" | "field" | "rich" {
  const el = t as (EditableField & HTMLElement) | null;
  if (!el || el.nodeType !== 1 || el.disabled || el.readOnly) return "";
  const name = el.nodeName;
  if (name === "TEXTAREA") return "field";
  if (name === "INPUT") return TEXT_TYPES[(el.getAttribute("type") || "text").toLowerCase()] ? "field" : "";
  if (el.isContentEditable && el.getAttribute("contenteditable") !== "false") return "rich";
  return "";
}

// Deletes [a, b). A true return from execCommand alone can be a no-op in some
// browsers, so the value must actually change before the fallback is skipped.
function replaceRange(el: EditableField, a: number, b: number): void {
  el.setSelectionRange(a, b);
  const before = el.value;
  let ok = false;
  try {
    ok = document.execCommand("delete", false);
  } catch {
    ok = false;
  }
  if (!ok || el.value === before) {
    el.setRangeText("", a, b, "end");
    el.dispatchEvent(new Event("input", { bubbles: true }));
  }
}

function handleField(e: KeyboardEvent, el: EditableField): boolean {
  const key = e.key;
  let s = el.selectionStart;
  let f = el.selectionEnd;
  const text = el.value;
  if (s == null || f == null) return false;
  // A range edge inside a surrogate pair widens outward, so no edit or selection splits a pair.
  if (s !== f) {
    s = pairStart(text, s);
    f = pairEnd(text, f);
  }
  if (key === "Backspace" || key === "Delete") {
    e.preventDefault();
    if (s === f) {
      if (key === "Backspace") {
        f = pairEnd(text, f);
        s = wordLeft(text, f);
      } else {
        s = pairStart(text, s);
        f = wordRight(text, s);
      }
    }
    if (s !== f) replaceRange(el, s, f);
    return true;
  }
  e.preventDefault();
  const left = key === "ArrowLeft";
  if (!e.shiftKey) {
    const at = left ? wordLeft(text, s) : wordRight(text, f);
    el.setSelectionRange(at, at, "none");
    return true;
  }
  let backward = el.selectionDirection === "backward";
  let active = backward ? s : f;
  let anchor = backward ? f : s;
  if (s === f) {
    backward = left;
    active = anchor = left ? pairEnd(text, s) : pairStart(text, s);
  }
  active = left ? wordLeft(text, active) : wordRight(text, active);
  el.setSelectionRange(Math.min(anchor, active), Math.max(anchor, active), active < anchor ? "backward" : "forward");
  return true;
}

function handleRich(e: KeyboardEvent, el: HTMLElement): boolean {
  const sel = window.getSelection() as ModifiableSelection | null;
  if (!sel || !sel.rangeCount || typeof sel.modify !== "function" || !el.contains(sel.anchorNode)) return false;
  const key = e.key;
  const dir = key === "ArrowLeft" || key === "Backspace" ? "backward" : "forward";
  e.preventDefault();
  if (key === "Backspace" || key === "Delete") {
    if (sel.isCollapsed) sel.modify("extend", dir, "word");
    if (sel.isCollapsed) return true;
    let ok = false;
    try {
      ok = document.execCommand("delete", false);
    } catch {
      ok = false;
    }
    if (!ok) {
      sel.deleteFromDocument();
      el.dispatchEvent(new Event("input", { bubbles: true }));
    }
    return true;
  }
  sel.modify(e.shiftKey ? "extend" : "move", dir, "word");
  return true;
}

export function onKeyDown(e: KeyboardEvent): void {
  if (!e.ctrlKey || e.metaKey || e.altKey || e.isComposing || e.keyCode === 229 || e.defaultPrevented) return;
  const k = e.key;
  if (k !== "ArrowLeft" && k !== "ArrowRight" && k !== "Backspace" && k !== "Delete") return;
  if ((k === "Backspace" || k === "Delete") && e.shiftKey) return;
  const kind = editableKind(e.target);
  if (kind === "field") handleField(e, e.target as EditableField);
  else if (kind === "rich") handleRich(e, e.target as HTMLElement);
}

// install(doc, opts): opts.isMac overrides detection for deterministic tests.
export function install(doc: Pick<Document, "addEventListener">, opts?: InstallOptions): boolean {
  const mac = opts && typeof opts.isMac === "boolean" ? opts.isMac : isMac();
  if (!mac) return false;
  doc.addEventListener("keydown", onKeyDown as EventListener, true);
  return true;
}
