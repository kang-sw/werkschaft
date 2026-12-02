import assert from "node:assert/strict";
import { test } from "node:test";

import * as nav from "./macos-word-nav.ts";

// The module reads window, document and Event as globals at call time; each
// load() installs a fresh fake set, as a new page would see. The stubs below
// model only the members the module touches and cross into its DOM-typed API
// through the as* helpers.
type ExecCall = [string, unknown];
type Mods = { [key: string]: boolean | number | undefined };
interface FakeNode {
  nodeType: number; nodeName: string;
  value: string; selectionStart: number; selectionEnd: number; selectionDirection: string;
  disabled: boolean; readOnly: boolean; isContentEditable: boolean; events: string[];
  getAttribute(name?: string): string | null;
  setSelectionRange(a: number, b: number, d?: string): void;
  setRangeText(t: string, a: number, b: number): void;
  contains(n: unknown): boolean;
  dispatchEvent(e: { type: string }): void;
}
type NodeInit = Partial<FakeNode>;
interface FakeSelection {
  rangeCount: number; anchorNode: string; isCollapsed: boolean;
  modify?(alter: string, direction: string, granularity: string): void;
  deleteFromDocument(): void;
}
interface FakeDoc {
  listeners: [string, unknown, boolean][];
  addEventListener(t: string, fn: unknown, cap: boolean): void;
  execCommand(name: string, ui: boolean, val?: unknown): boolean;
  execOk: boolean;
  apply: ((name: string, val?: unknown) => boolean) | null;
  sel?: FakeSelection;
}
interface FakeKey {
  key: string; ctrlKey: boolean; metaKey: boolean; altKey: boolean; shiftKey: boolean;
  isComposing: boolean; keyCode: number; defaultPrevented: boolean; target: FakeNode; prevented: boolean;
  preventDefault(): void;
}
interface Loaded { nav: typeof nav; doc: FakeDoc; calls: ExecCall[] }

const asDoc = (d: FakeDoc) => d as unknown as Pick<Document, "addEventListener">;
const asKey = (e: FakeKey) => e as unknown as KeyboardEvent;

function load(platform: string): Loaded {
  const calls: ExecCall[] = [];
  const doc: FakeDoc = {
    listeners: [],
    addEventListener(t, fn, cap) { this.listeners.push([t, fn, cap]); },
    execCommand(name, _ui, val) { calls.push([name, val]); return doc.execOk && doc.apply ? doc.apply(name, val) : doc.execOk; },
    execOk: true,
    apply: null,
  };
  const win = {
    document: doc,
    navigator: { platform },
    getSelection: () => doc.sel,
    Event: class { type: string; constructor(type: string) { this.type = type; } },
  };
  const g = globalThis as unknown as Record<string, unknown>;
  g.window = win;
  g.document = doc;
  g.Event = win.Event;
  Object.defineProperty(g, "navigator", { value: win.navigator, configurable: true, writable: true });
  nav.install(asDoc(doc));
  return { nav, doc, calls };
}

function field(value: string, s: number, f: number, dir?: string, extra?: NodeInit): FakeNode {
  const el: FakeNode = Object.assign({
    nodeType: 1, nodeName: "TEXTAREA", value, selectionStart: s, selectionEnd: f, selectionDirection: dir || "none",
    disabled: false, readOnly: false, isContentEditable: false, events: [] as string[],
    getAttribute() { return null; },
    setSelectionRange(this: FakeNode, a: number, b: number, d?: string) { this.selectionStart = a; this.selectionEnd = b; this.selectionDirection = d || "none"; },
    setRangeText(this: FakeNode, t: string, a: number, b: number) { this.value = this.value.slice(0, a) + t + this.value.slice(b); this.selectionStart = this.selectionEnd = a + t.length; },
    contains: () => false,
    dispatchEvent(this: FakeNode, e: { type: string }) { this.events.push(e.type); },
  }, extra);
  return el;
}
function key(target: FakeNode, k: string, mods?: Mods): FakeKey {
  return Object.assign({ key: k, ctrlKey: true, metaKey: false, altKey: false, shiftKey: false, isComposing: false, keyCode: 0, defaultPrevented: false, target,
    prevented: false, preventDefault(this: FakeKey) { this.prevented = true; } }, mods);
}
function run(_h: Loaded, el: FakeNode, k: string, mods?: Mods): FakeKey { const e = key(el, k, mods); nav.onKeyDown(asKey(e)); return e; }

// A lone surrogate is a UTF-16 unit whose pair partner is missing.
const LONE_SURROGATE = /[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/;
// True when UTF-16 index i falls between the two halves of a surrogate pair.
function splitsPair(text: string, i: number) {
  if (i <= 0 || i >= text.length) return false;
  const hi = text.charCodeAt(i - 1), lo = text.charCodeAt(i);
  return hi >= 0xd800 && hi <= 0xdbff && lo >= 0xdc00 && lo <= 0xdfff;
}

test("install is a no-op off macOS and registers a capture listener on macOS", () => {
  assert.equal(load("Win32").doc.listeners.length, 0);
  assert.equal(load("Linux x86_64").doc.listeners.length, 0);
  const mac = load("MacIntel");
  assert.equal(mac.doc.listeners.length, 1);
  assert.deepEqual(mac.doc.listeners.map(([type, , capture]) => [type, capture]), [["keydown", true]]);
  const forced = load("Win32");
  assert.equal(forced.nav.install(asDoc(forced.doc), { isMac: true }), true);
  assert.equal(forced.nav.install(asDoc(forced.doc), { isMac: false }), false);
  assert.equal(nav.isMac({ platform: "MacIntel" }), true);
  assert.equal(nav.isMac({ userAgentData: { platform: "macOS" }, platform: "Win32" }), true);
  assert.equal(nav.isMac({ platform: "Win32" }), false);
});

test("password inputs keep native word handling", () => {
  const h = load("MacIntel");
  for (const k of ["ArrowLeft", "ArrowRight", "Backspace", "Delete"]) {
    const el = field("foo bar", 7, 7, "none", { nodeName: "INPUT", getAttribute: () => "password" });
    assert.equal(run(h, el, k).prevented, false, k);
    assert.equal(el.value, "foo bar", k);
    assert.deepEqual([el.selectionStart, el.selectionEnd], [7, 7], k);
  }
});

test("word boundaries: ascii, punctuation, whitespace, korean", () => {
  const { nav } = load("MacIntel");
  const t = "foo bar, baz\n  qux";
  assert.equal(nav.wordRight(t, 0), 4);
  assert.equal(nav.wordRight(t, 4), 7);
  assert.equal(nav.wordRight(t, 7), 9);
  assert.equal(nav.wordRight(t, 12), 15);
  assert.equal(nav.wordRight(t, 15), t.length);
  assert.equal(nav.wordLeft(t, t.length), 15);
  assert.equal(nav.wordLeft(t, 15), 9);
  assert.equal(nav.wordLeft(t, 9), 7);
  assert.equal(nav.wordLeft(t, 7), 4);
  const k = "안녕 하세요 abc_1";
  assert.equal(nav.wordRight(k, 0), 3);
  assert.equal(nav.wordRight(k, 3), 7);
  assert.equal(nav.wordLeft(k, k.length), 7);
  assert.equal(nav.wordLeft(k, 7), 3);
});

test("textarea ctrl+arrows and shift selection with direction reversal", () => {
  const h = load("MacIntel");
  let el = field("foo bar baz", 0, 0);
  let e = run(h, el, "ArrowRight");
  assert.ok(e.prevented);
  assert.deepEqual([el.selectionStart, el.selectionEnd], [4, 4]);
  run(h, el, "ArrowLeft");
  assert.deepEqual([el.selectionStart, el.selectionEnd], [0, 0]);
  el = field("foo bar baz", 0, 0);
  run(h, el, "ArrowRight", { shiftKey: true });
  run(h, el, "ArrowRight", { shiftKey: true });
  assert.deepEqual([el.selectionStart, el.selectionEnd, el.selectionDirection], [0, 8, "forward"]);
  run(h, el, "ArrowLeft", { shiftKey: true });
  assert.deepEqual([el.selectionStart, el.selectionEnd, el.selectionDirection], [0, 4, "forward"]);
  el = field("foo bar baz", 11, 11);
  run(h, el, "ArrowLeft", { shiftKey: true });
  assert.deepEqual([el.selectionStart, el.selectionEnd, el.selectionDirection], [8, 11, "backward"]);
  run(h, el, "ArrowLeft", { shiftKey: true });
  run(h, el, "ArrowRight", { shiftKey: true });
  assert.deepEqual([el.selectionStart, el.selectionEnd, el.selectionDirection], [8, 11, "backward"]);
  run(h, el, "ArrowRight", { shiftKey: true });
  assert.deepEqual([el.selectionStart, el.selectionEnd], [11, 11]);
});

test("textarea ctrl+backspace/delete use execCommand delete and fall back to setRangeText", () => {
  const h = load("MacIntel");
  let el = field("", 0, 0);
  // Simulates a browser whose execCommand("delete") removes the selection.
  h.doc.apply = (name: string, val?: unknown) => {
    assert.equal(name, "delete");
    assert.equal(val, undefined);
    el.value = el.value.slice(0, el.selectionStart) + el.value.slice(el.selectionEnd);
    return true;
  };
  el = field("foo bar baz", 7, 7);
  run(h, el, "Backspace");
  assert.deepEqual([el.selectionStart, el.selectionEnd], [4, 7]);
  assert.deepEqual(h.calls[0], ["delete", undefined]);
  assert.equal(el.value, "foo  baz");
  el = field("한글 텍스트\nnext", 0, 0);
  run(h, el, "Delete");
  assert.deepEqual([el.selectionStart, el.selectionEnd], [0, 3]);
  assert.equal(el.value, "텍스트\nnext");
  el = field("a.b", 3, 3);
  run(h, el, "Backspace");
  assert.deepEqual([el.selectionStart, el.selectionEnd], [2, 3]);
  assert.equal(el.value, "a.");
  el = field("abcdef", 1, 4);
  run(h, el, "Backspace");
  assert.equal(el.value, "aef");
  h.doc.execOk = false; h.doc.apply = null;
  el = field("foo bar baz", 7, 7);
  run(h, el, "Backspace");
  assert.equal(el.value, "foo  baz");
  assert.ok(el.events.includes("input"));
  el = field("foo bar baz", 4, 4);
  run(h, el, "Delete");
  assert.equal(el.value, "foo baz");
  el = field("foo bar", 4, 4);
  run(h, el, "Delete", { shiftKey: true });
  assert.equal(el.value, "foo bar");
});

test("execCommand delete reporting success without a value change falls back to setRangeText", () => {
  const h = load("MacIntel");
  h.doc.apply = (name: string) => { assert.equal(name, "delete"); return true; };
  let el = field("foo bar baz", 7, 7);
  run(h, el, "Backspace");
  assert.deepEqual(h.calls, [["delete", undefined]]);
  assert.equal(el.value, "foo  baz");
  assert.deepEqual(el.events, ["input"]);
  // A throwing execCommand leaves the value untouched, so the fallback must run too.
  h.calls.length = 0;
  h.doc.apply = () => { throw new Error("blocked"); };
  el = field("foo bar baz", 7, 7);
  run(h, el, "Backspace");
  assert.equal(el.value, "foo  baz");
  assert.deepEqual(el.events, ["input"]);
});

test("execCommand delete that changes the value is trusted without a fallback", () => {
  const h = load("MacIntel");
  const el = field("foo bar baz", 7, 7);
  h.doc.apply = () => { el.value = "foo  baz"; return true; };
  run(h, el, "Backspace");
  assert.equal(el.value, "foo  baz");
  assert.deepEqual(el.events, []);
});

test("exclusions: modifiers, other keys, composing, readonly, disabled, input types", () => {
  const h = load("MacIntel");
  const cases: [string, Mods][] = [
    ["ArrowLeft", { metaKey: true }], ["ArrowLeft", { altKey: true }], ["ArrowUp", {}], ["ArrowDown", {}],
    ["a", {}], ["e", {}], ["k", {}], ["d", {}], ["h", {}], ["w", {}],
    ["Backspace", { metaKey: true }], ["Backspace", { altKey: true }], ["Backspace", { shiftKey: true }],
    ["ArrowLeft", { isComposing: true }], ["ArrowLeft", { keyCode: 229 }], ["ArrowLeft", { defaultPrevented: true }],
    ["ArrowLeft", { ctrlKey: false }],
  ];
  for (const [k, m] of cases) {
    const el = field("foo bar", 7, 7);
    const e = run(h, el, k, m);
    assert.equal(e.prevented, false, k + JSON.stringify(m));
    assert.deepEqual([el.selectionStart, el.selectionEnd], [7, 7]);
  }
  const blocked = [
    field("foo bar", 7, 7, "none", { readOnly: true }), field("foo bar", 7, 7, "none", { disabled: true }),
    ...["checkbox", "radio", "button", "submit", "range", "number", "date", "color", "file", "hidden", "email"].map((t: string) =>
      field("foo bar", 7, 7, "none", { nodeName: "INPUT", getAttribute: () => t })),
    field("foo bar", 7, 7, "none", { nodeName: "DIV" }),
  ];
  for (const el of blocked) assert.equal(run(h, el, "ArrowLeft").prevented, false);
  const text = field("foo bar", 7, 7, "none", { nodeName: "INPUT", getAttribute: () => "search" });
  assert.equal(run(h, text, "ArrowLeft").prevented, true);
  assert.equal(text.selectionStart, 4);
});

test("contenteditable uses Selection.modify and execCommand delete", () => {
  const h = load("MacIntel");
  const mods: unknown[] = [];
  const sel: FakeSelection = { rangeCount: 1, anchorNode: "n", isCollapsed: true,
    modify(this: FakeSelection, a: string, d: string, g: string) { mods.push([a, d, g]); if (a === "extend") this.isCollapsed = false; },
    deleteFromDocument() { mods.push("del"); } };
  h.doc.sel = sel;
  const el = field("", 0, 0, "none", { nodeName: "DIV", isContentEditable: true, getAttribute: () => "true", contains: () => true });
  run(h, el, "ArrowLeft");
  run(h, el, "ArrowRight", { shiftKey: true });
  assert.deepEqual(mods, [["move", "backward", "word"], ["extend", "forward", "word"]]);
  mods.length = 0; sel.isCollapsed = true;
  run(h, el, "Backspace");
  assert.deepEqual(mods, [["extend", "backward", "word"]]);
  assert.deepEqual(h.calls.pop(), ["delete", undefined]);
  mods.length = 0; sel.isCollapsed = true; h.doc.execOk = false;
  run(h, el, "Delete");
  assert.deepEqual(mods, [["extend", "forward", "word"], "del"]);
  const noModify: FakeSelection = { ...sel, modify: undefined };
  h.doc.sel = noModify;
  assert.equal(run(h, el, "ArrowLeft").prevented, false);
});

test("NFD combining marks stay inside a word run", () => {
  const { nav } = load("MacIntel");
  const t = "café bar"; // "café bar" with a decomposed é
  assert.equal(nav.wordRight(t, 0), 6);
  assert.equal(nav.wordRight(t, 5), 6);
  assert.equal(nav.wordLeft(t, t.length), 6);
  assert.equal(nav.wordLeft(t, 6), 0);
  // Decomposed Hangul jamo are letters (Lo), so they already form one run.
  const jamo = "각 난";
  assert.equal(nav.wordRight(jamo, 0), 4);
  assert.equal(nav.wordLeft(jamo, jamo.length), 4);
  assert.equal(nav.wordLeft(jamo, 4), 0);
});

test("NFD combining marks delete as one word", () => {
  const h = load("MacIntel");
  h.doc.execOk = false; // setRangeText fallback keeps the value observable
  let el = field("café bar", 9, 9);
  run(h, el, "Backspace");
  assert.equal(el.value, "café ");
  el = field("café bar", 6, 6);
  run(h, el, "Backspace");
  assert.equal(el.value, "bar");
  el = field("café bar", 0, 0);
  run(h, el, "Delete");
  assert.equal(el.value, "bar");
});

test("surrogate pairs count as one code point in word runs", () => {
  const { nav } = load("MacIntel");
  const t = "foo 😀 bar"; // "foo 😀 bar"; the emoji spans indices 4 and 5
  assert.equal(nav.wordRight(t, 0), 4);
  assert.equal(nav.wordRight(t, 4), 7);
  assert.equal(nav.wordRight(t, 7), t.length);
  assert.equal(nav.wordLeft(t, t.length), 7);
  assert.equal(nav.wordLeft(t, 7), 4);
  assert.equal(nav.wordLeft(t, 4), 0);
  // U+1D400 (MATHEMATICAL BOLD CAPITAL A) is a letter, so "a𝐀b" is one run.
  const astral = "a𝐀b c";
  assert.equal(nav.wordRight(astral, 0), 5);
  assert.equal(nav.wordLeft(astral, astral.length), 5);
});

test("a caret inside a surrogate pair snaps to a whole-pair boundary", () => {
  const { nav } = load("MacIntel");
  const t = "foo 😀 bar";
  assert.equal(nav.wordRight(t, 5), 7); // forward from the pair start
  assert.equal(nav.wordLeft(t, 5), 4); // backward to just before the emoji
});

test("surrogate pairs: edits and selections never split a pair, even from a mid-pair caret", () => {
  const h = load("MacIntel");
  h.doc.execOk = false; // setRangeText fallback keeps the value observable
  const t = "foo 😀 bar";
  let el = field(t, 7, 7);
  run(h, el, "Backspace");
  assert.equal(el.value, "foo bar");
  el = field(t, 5, 5);
  run(h, el, "Backspace");
  assert.equal(el.value, "foo  bar");
  assert.equal(LONE_SURROGATE.test(el.value), false);
  el = field(t, 5, 5);
  run(h, el, "Delete");
  assert.equal(el.value, "foo bar");
  el = field(t, 5, 5);
  run(h, el, "ArrowRight", { shiftKey: true });
  assert.deepEqual([el.selectionStart, el.selectionEnd, el.selectionDirection], [4, 7, "forward"]);
  el = field(t, 5, 5);
  run(h, el, "ArrowLeft", { shiftKey: true });
  assert.deepEqual([el.selectionStart, el.selectionEnd, el.selectionDirection], [4, 6, "backward"]);
  // A range whose start sits inside a pair widens outward to the pair.
  el = field(t, 5, 7, "forward");
  run(h, el, "ArrowRight", { shiftKey: true });
  assert.deepEqual([el.selectionStart, el.selectionEnd, el.selectionDirection], [4, 10, "forward"]);
  el = field(t, 5, 7, "forward");
  run(h, el, "Backspace");
  assert.equal(el.value, "foo bar");
});

test("every caret offset keeps edits and selections on pair boundaries", () => {
  const h = load("MacIntel");
  h.doc.execOk = false;
  const texts = ["foo 😀 bar", "😀😀x", "a𝐀b c", "x👍🏽 y"];
  const moves: [string, Mods?][] = [["Backspace"], ["Delete"], ["ArrowLeft"], ["ArrowRight"],
    ["ArrowLeft", { shiftKey: true }], ["ArrowRight", { shiftKey: true }]];
  for (const t of texts) {
    for (let i = 0; i <= t.length; i++) {
      for (const [k, m] of moves) {
        const el = field(t, i, i);
        run(h, el, k, m);
        const where = JSON.stringify([t, i, k, m || {}]);
        assert.equal(LONE_SURROGATE.test(el.value), false, where);
        assert.equal(splitsPair(el.value, el.selectionStart), false, where);
        assert.equal(splitsPair(el.value, el.selectionEnd), false, where);
      }
    }
  }
});
