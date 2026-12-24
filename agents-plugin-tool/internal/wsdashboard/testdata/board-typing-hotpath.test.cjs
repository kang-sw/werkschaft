"use strict";
const test = require("node:test"), assert = require("node:assert/strict");
const fs = require("node:fs"), path = require("node:path"), vm = require("node:vm");
const { readAssetSource } = require("./asset-source.cjs");
const source = name => readAssetSource("wswhiteboard", name);

test("pill skips prose input and nonempty edits but tracks answer transitions", () => {
  const src = source("pill.js"), notes = new Map(), handlers = new Map();
  let subscriber, redraws = 0, notifications = 0;
  const host = {addEventListener(k, fn) {handlers.set(k, fn);}};
  const ctx = {window: {WsBoardNotes: {
    subscribe(fn) {subscriber = fn; return () => {};}, has(k) {return !!notes.get(k);}
  }}, items: [{getAttribute: () => "1"}], noted: () => false,
    redrawSoon: () => redraws++, notifyBulkHold: () => notifications++,
    host, redraw() {}, onHostClick() {}};
  vm.createContext(ctx);
  vm.runInContext(src.slice(src.indexOf("  var notePresence ="), src.indexOf("  function unlisten(")), ctx);
  ctx.listen(host);
  for (let i = 0; i < 30; i++) {
    subscriber({key: "topic:alpha"});
    handlers.get("input")({target: {matches: () => false}});
  }
  assert.equal(redraws, 0); assert.equal(notifications, 0);
  notes.set("item:1", "draft");
  for (let i = 0; i < 30; i++) subscriber({key: "item:1"});
  assert.equal(redraws, 1);
  notes.delete("item:1"); subscriber({key: "item:1"});
  assert.equal(redraws, 2);
  handlers.get("input")({target: {matches: () => true}});
  assert.equal(redraws, 3); assert.equal(notifications, 3);
});

test("reply typing patches dirty topic and retains other answers in board order", () => {
  const src = source("form.js"), aTopic = {}, bTopic = {}, doc = {};
  const row = id => ({getAttribute: () => id, querySelector: () => null,
    hasAttribute: () => false, classList: {contains: () => false}});
  const a = row("1"), b = row("2"), notes = new Map([[a, "A"], [b, "B"]]);
  const ta = {style: {}, closest: () => ({hasAttribute: () => false})};
  let scans = 0, rendered;
  const ctx = {window: {WsBoardNotes: {topics: () => []}, wbAnswers: {
    block(items) {rendered = items; return items.map(x => x.note).join(",");}
  }}, doc, ta, hint: {}, replyEls() {}, itemNote: r => notes.get(r),
    grow() {}, syncAll() {}, cancelAnimationFrame() {},
    q(sel, scope) {
      if (!scope || scope === doc) {scans++; return sel.startsWith("label") ? [] : [a, b];}
      return scope === aTopic ? [a] : [b];
    }};
  vm.createContext(ctx);
  vm.runInContext(src.slice(src.indexOf("  function buildReply(scope)"), src.indexOf("  // Copy:")), ctx);
  ctx.buildReply(null);
  const initial = scans;
  notes.set(a, "edited");
  for (let i = 0; i < 30; i++) ctx.buildReply(aTopic);
  assert.equal(scans, initial); assert.equal(ta.value, "edited,B");
  assert.deepEqual(Array.from(rendered, x => x.id), ["1", "2"]);
  ctx.window.wbReplyItems = null;
  ctx.buildReply(bTopic);
  assert.ok(scans > initial, "mount invalidation refreshes all rows before incremental work");
});
