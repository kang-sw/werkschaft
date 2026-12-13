"use strict";
const { test } = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const path = require("node:path");
const { El, harness, parse } = require("./conv-live-harness.cjs");
// The shared fixture stores element children only; these tests change attributes.
Object.defineProperties(El.prototype, {
  childNodes: { get() { return this.children; } },
  nodeName: { get() { return this.tagName; } },
  firstChild: { get() { return this.firstElementChild; } },
  nextSibling: { get() { return this.nextElementSibling; } },
});
const held = status => `<div class="clive"><div class="msg user held" data-entry="queued"><div class="mh" title="${status}"></div><div class="bub"><span class="thumb"><img src="/image" alt="photo"></img></span></div></div><div class="sentdata"></div></div>`;
test("held-only live ticks preserve mounted images and patch metadata", () => {
  const h = harness({});
  h.swapLive(held("queued"));
  const root = h.convlive.querySelector(".clive");
  const bubble = root.querySelector(".held"), img = bubble.querySelector("img");
  let removes = 0;
  const remove = root.removeChild;
  root.removeChild = function (node) { removes++; return remove.call(this, node); };
  for (let i = 0; i < 20; i++) h.swapLive(held(i < 10 ? "queued" : "steer"));
  assert.equal(root.querySelector(".held"), bubble);
  assert.equal(bubble.querySelector("img"), img);
  assert.equal(bubble.querySelector(".mh").getAttribute("title"), "steer");
  assert.equal(removes, 0);
  h.swapLive('<div class="clive"><div class="sentdata"></div></div>');
  assert.equal(root.querySelector(".held"), null);
});
test("unchanged renderImgs keeps chip and image identity with zero clears", () => {
  const cimgs = new El("div");
  const box = { window: {}, boardPopup: null, $: () => cimgs, doc: { createElement: tag => new El(tag) }, ctext: { value: "" },
    cimgs, imgs: [{n: 1, url: "/image", name: "photo"}], boardNotes: () => [], imgHomes: () => [-1], boardQ: () => [], bselections: [], mpend: null, mimgs: null, wsT: () => "image" };
  vm.createContext(box);
  const source = fs.readFileSync(path.join(__dirname, "../assets/dashboard-composer-images.js"), "utf8");
  const start = source.indexOf("  var imgRenderSignature"), end = source.indexOf("  function followImgs()");
  assert.ok(start >= 0 && end > start, "renderImgs production source markers exist");
  vm.runInContext(source.slice(start, end), box);
  box.renderImgs();
  const chip = cimgs.firstElementChild, img = chip.querySelector("img");
  let clears = 0;
  Object.defineProperty(cimgs, "textContent", { set() { clears++; } });
  for (let i = 0; i < 20; i++) box.renderImgs();
  assert.equal(cimgs.firstElementChild, chip);
  assert.equal(chip.querySelector("img"), img);
  assert.equal(clears, 0);
});

test("held images survive reply and tool ticks and optimistic handoff", () => {
  const h = harness({});
  const snapshot = tail => held("queued").replace('<div class="sentdata">', tail + '<div class="sentdata">');
  h.swapLive(snapshot(""));
  const bubble = h.convlive.querySelector(".held"), img = bubble.querySelector("img");
  const pending = { el: bubble };
  h.sandbox.outbox = [pending];
  let drops = 0;
  h.sandbox.outboxDrop = m => { assert.equal(m.el, null); drops++; h.sandbox.outbox = []; };
  h.swapLive('<div class="clive"><div class="sentdata"></div></div>');
  assert.equal(bubble.parentNode, h.convlive.querySelector(".clive"));
  assert.equal(drops, 0);
  const reply = '<div class="msg" data-live-seg="0" data-live-start="100"><div class="bub" data-live-h="same"></div></div>';
  for (const tail of [reply, reply, '<span class="tool-status"></span>', reply.replace('100', '101')]) {
    h.swapLive(snapshot(tail));
    assert.equal(h.convlive.querySelector(".held"), bubble);
    assert.equal(bubble.querySelector("img"), img);
  }
  assert.equal(drops, 1);
  h.swapLive(snapshot(reply).replace('<span class="thumb">', '<i class="prose"></i><span class="thumb">'));
  assert.equal(bubble.querySelector("img"), img, "inserting prose preserves the following image");
  const extra = parse('<span class="text"></span>')[0];
  bubble.querySelector(".bub").insertBefore(extra, bubble.querySelector(".thumb"));
  h.swapLive(snapshot(reply));
  assert.equal(bubble.querySelector("img"), img, "unchanged image stays mounted when adjacent prose is removed");
});
