"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const src = fs.readFileSync(path.join(__dirname, "assets", "macos-word-nav.js"), "utf8");

function load(platform) {
  const calls = [];
  const win = {};
  const doc = {
    listeners: [],
    addEventListener(t, fn, cap) { this.listeners.push([t, fn, cap]); },
    execCommand(name, _ui, val) { calls.push([name, val]); return doc.execOk !== false && doc.apply ? doc.apply(name, val) : doc.execOk !== false; },
    execOk: true,
  };
  win.document = doc;
  win.navigator = { platform };
  win.getSelection = () => doc.sel;
  win.Event = class { constructor(type) { this.type = type; } };
  const ctx = vm.createContext({ window: win, document: doc, navigator: win.navigator, Event: win.Event, Array });
  vm.runInContext(src, ctx);
  return { nav: win.WsMacWordNav, doc, calls, win };
}

function field(value, s, f, dir, extra) {
  const el = Object.assign({
    nodeType: 1, nodeName: "TEXTAREA", value, selectionStart: s, selectionEnd: f, selectionDirection: dir || "none",
    disabled: false, readOnly: false, events: [],
    getAttribute() { return null; },
    setSelectionRange(a, b, d) { this.selectionStart = a; this.selectionEnd = b; this.selectionDirection = d || "none"; },
    setRangeText(t, a, b) { this.value = this.value.slice(0, a) + t + this.value.slice(b); this.selectionStart = this.selectionEnd = a + t.length; },
    dispatchEvent(e) { this.events.push(e.type); },
  }, extra);
  return el;
}
function key(target, k, mods) {
  return Object.assign({ key: k, ctrlKey: true, metaKey: false, altKey: false, shiftKey: false, isComposing: false, keyCode: 0, defaultPrevented: false, target,
    prevented: false, preventDefault() { this.prevented = true; } }, mods);
}
function run(h, el, k, mods) { const e = key(el, k, mods); h.nav.onKeyDown(e); return e; }

test("install is a no-op off macOS and registers a capture listener on macOS", () => {
  assert.equal(load("Win32").doc.listeners.length, 0);
  assert.equal(load("Linux x86_64").doc.listeners.length, 0);
  const mac = load("MacIntel");
  assert.equal(mac.doc.listeners.length, 1);
  assert.deepEqual([mac.doc.listeners[0][0], mac.doc.listeners[0][2]], ["keydown", true]);
  const forced = load("Win32");
  assert.equal(forced.nav.install(forced.doc, { isMac: true }), true);
  assert.equal(forced.nav.install(forced.doc, { isMac: false }), false);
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

test("textarea ctrl+backspace/delete use insertText and fall back to setRangeText", () => {
  const h = load("MacIntel");
  h.doc.apply = (name, val) => { assert.equal(name, "insertText"); assert.equal(val, ""); return true; };
  let el = field("foo bar baz", 7, 7);
  run(h, el, "Backspace");
  assert.deepEqual([el.selectionStart, el.selectionEnd], [4, 7]);
  assert.deepEqual(h.calls[0], ["insertText", ""]);
  el = field("한글 텍스트\nnext", 0, 0);
  run(h, el, "Delete");
  assert.deepEqual([el.selectionStart, el.selectionEnd], [0, 3]);
  el = field("a.b", 3, 3);
  run(h, el, "Backspace");
  assert.deepEqual([el.selectionStart, el.selectionEnd], [2, 3]);
  el = field("abcdef", 1, 4);
  run(h, el, "Backspace");
  assert.deepEqual([el.selectionStart, el.selectionEnd], [1, 4]);
  h.doc.execOk = false; h.doc.apply = null;
  el = field("foo bar baz", 7, 7);
  run(h, el, "Backspace");
  assert.equal(el.value, "foo  baz");
  assert.ok(el.events.includes("input"));
  el = field("foo bar baz", 4, 4);
  run(h, el, "Delete");
  assert.equal(el.value, "foo baz".replace("baz", "baz").slice(0, 4) + "baz");
  el = field("foo bar", 4, 4);
  run(h, el, "Delete", { shiftKey: true });
  assert.equal(el.value, "foo bar");
});

test("exclusions: modifiers, other keys, composing, readonly, disabled, input types", () => {
  const h = load("MacIntel");
  const cases = [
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
    ...["checkbox", "radio", "button", "submit", "range", "number", "date", "color", "file", "hidden", "email"].map((t) =>
      field("foo bar", 7, 7, "none", { nodeName: "INPUT", getAttribute: () => t })),
    { nodeType: 1, nodeName: "DIV", isContentEditable: false, getAttribute: () => null },
  ];
  for (const el of blocked) assert.equal(run(h, el, "ArrowLeft").prevented, false);
  const text = field("foo bar", 7, 7, "none", { nodeName: "INPUT", getAttribute: () => "search" });
  assert.equal(run(h, text, "ArrowLeft").prevented, true);
  assert.equal(text.selectionStart, 4);
});

test("contenteditable uses Selection.modify and execCommand delete", () => {
  const h = load("MacIntel");
  const mods = [];
  const sel = { rangeCount: 1, anchorNode: "n", isCollapsed: true,
    modify(a, d, g) { mods.push([a, d, g]); if (a === "extend") this.isCollapsed = false; },
    deleteFromDocument() { mods.push("del"); } };
  h.doc.sel = sel;
  const el = { nodeType: 1, nodeName: "DIV", isContentEditable: true, getAttribute: () => "true", contains: () => true, dispatchEvent() {} };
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
  const noModify = Object.assign({}, sel, { modify: undefined });
  h.doc.sel = noModify;
  assert.equal(run(h, el, "ArrowLeft").prevented, false);
});
