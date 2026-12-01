"use strict";

const { test } = require("node:test");
const assert = require("node:assert/strict");
const { harness, parse } = require("./conv-live-harness.cjs");

const live = (blocks, start = "100", sent = "") => '<div class="conv clive" data-phase="replying">' +
  blocks.map((block, i) =>
    `<div class="msg fromlead streaming${i ? " is-cont" : ""}" data-live-seg="${i}"${i ? "" : ` data-live-start="${start}"`}>` +
    `${i ? "" : '<div class="mh conv-row">Lead</div>'}<div class="bub md" data-live-h="${block}"><p>${block}</p>` +
    (i === blocks.length - 1 ? '<span class="caret"></span>' : "") + "</div></div>"
  ).join("") + '<div class="sentdata" hidden>' + sent + '</div></div>';

function countChildWrites(el, counts) {
  for (const [method, kind] of [
    ["appendChild", "add"], ["insertBefore", "add"], ["removeChild", "remove"], ["replaceChild", "replace"],
  ]) {
    const original = el[method];
    el[method] = function (node, ...args) {
      counts[kind]++;
      return original.call(this, node, ...args);
    };
  }
}

test("live SSE patches preserve earlier segment nodes and move the single caret", () => {
  const h = harness({});
  const clive = () => h.convlive.querySelector(".clive");
  const seg = i => clive().children[i];
  const bub = i => seg(i).querySelector(".bub");
  const assertCaret = i => {
    const carets = clive().querySelectorAll(".caret");
    assert.equal(carets.length, 1);
    assert.equal(carets[0].parentNode, bub(i));
  };
  h.swapLive(live(["first"]));
  const initial = clive(), head = seg(0), header = head.firstElementChild, first = bub(0), paragraph = first.firstElementChild;
  const counts = { add: 0, remove: 0, replace: 0 };
  [initial, head, first].forEach(el => countChildWrites(el, counts));

  h.swapLive(live(["first"]));
  assert.deepEqual(counts, { add: 0, remove: 0, replace: 0 });
  assertCaret(0);

  h.swapLive(live(["first", "second"]));
  assert.deepEqual(counts, { add: 1, remove: 1, replace: 0 }, "append a segment and clear the earlier caret");
  assert.equal(clive(), initial);
  assert.equal(seg(0), head);
  assert.equal(head.firstElementChild, header);
  assert.equal(bub(0), first);
  assert.equal(first.firstElementChild, paragraph);
  assertCaret(1);

  const tail = seg(1), before = bub(1);
  countChildWrites(tail, counts);
  h.swapLive(live(["first", "second-final"]));
  assert.deepEqual(counts, { add: 1, remove: 1, replace: 1 }, "change only the tail body");
  assert.equal(seg(1), tail);
  assert.notEqual(bub(1), before);
  assert.equal(bub(0), first);
  assertCaret(1);

  h.swapLive(live(["first"]));
  assert.deepEqual(counts, { add: 2, remove: 2, replace: 1 }, "remove the tail and return the caret to the earlier body");
  assert.equal(bub(0), first);
  assertCaret(0);

  h.swapLive(live(["first"], "101"));
  assert.notEqual(seg(0), head, "a new reply can reuse segment keys");
  assertCaret(0);

  const sent = clive().lastElementChild;
  h.swapLive(live(["first"], "101", '<i data-id="answer1"></i>'));
  assert.notEqual(clive().lastElementChild, sent, "a changed sent-answer payload is installed");
  assert.equal(clive().lastElementChild.firstElementChild.getAttribute("data-id"), "answer1");
});

test("replay merges one entry and audit records the batch as its source", () => {
  const h = harness({});
  const markup = '<div class="reply-batch" data-entry="002"><div class="msg fromlead"></div><div class="msg fromlead is-cont"></div></div>';
  const [batch] = h.merge(markup);
  assert.equal(batch.children.length, 2);
  assert.equal(h.box.wsKeys["002"], batch);
  assert.deepEqual(Object.keys(h.box.wsKeys), ["002"]);
  assert.equal(h.merge(markup).length, 0);
  assert.equal(h.box.firstElementChild, batch);
  const [row] = h.api.auRenderedEntries(h.box);
  assert.equal(row.key, "002");
  assert.equal(row.source, batch);
});

test("Copy uses direct bubble indices and resolves folded replies by their original key", async () => {
  const blocks = {
    reply: ["**first**", "second"],
    standalone: ["only"],
    users: ["user one", "user two"],
  };
  const h = harness({}, {
    fetchImpl(url) {
      const key = new URL(url, "https://example.test").searchParams.get("key");
      return Promise.resolve({ ok: key in blocks, json: () => Promise.resolve({ blocks: blocks[key] }) });
    },
  });
  const [reply, users] = parse(
    '<div class="reply-batch" data-entry="reply"><div class="msg fromlead"><div class="msg fromlead"></div></div><div class="msg fromlead is-cont"></div></div>' +
    '<div class="user-batch" data-entry="users"><div class="msg user"><div class="msg user"></div></div><div class="exec-notice"></div><div class="msg user"></div></div>'
  );
  assert.deepEqual(await Promise.all(reply.children.map(h.api.entryText)), blocks.reply);
  assert.equal(await h.api.entryText(users.lastElementChild), blocks.users[1]);

  const [turn] = parse('<details data-entry="turn"><div class="msg fromlead" data-wb-clone-entry="standalone"></div></details>');
  reply.removeAttribute("data-entry");
  reply.setAttribute("data-wb-clone-entry", "reply");
  turn.appendChild(reply);
  assert.deepEqual(await Promise.all(reply.children.map(h.api.entryText)), blocks.reply);
  assert.equal(await h.api.entryText(turn.firstElementChild), blocks.standalone[0]);
});

test("whiteboard-only keeps one hidden replay source and one reversible batch clone", () => {
  const h = harness({});
  const [batch, turn, toggle] = parse(
    '<div class="reply-batch" data-entry="001"><div class="msg fromlead"></div><div class="msg fromlead is-cont"></div></div>' +
    '<details data-entry="002" data-conv-turn="1" data-replies="001"><span data-conv-turn-folded hidden></span><div data-conv-turn-drawer></div></details>' +
    '<button aria-pressed="true"></button>'
  );
  h.box.appendChild(batch);
  h.box.appendChild(turn);
  h.sandbox.$ = id => id === "wbonly" ? toggle : null;
  const mutation = node => [{ addedNodes: [node] }];
  assert.equal(h.api.wbNeedsFoldForMutations(mutation(batch)), true);

  h.api.wbFoldSync();
  assert.equal(batch.hasAttribute("data-wb-folded"), false, "the atomic tail reply stays visible");
  assert.equal(turn.querySelector("[data-conv-turn-drawer]").children.length, 0);
  h.box.appendChild(parse('<div class="wbupdate" data-entry="003"></div>')[0]);
  h.api.wbFoldSync();
  const drawer = turn.querySelector("[data-conv-turn-drawer]");
  const clone = drawer.firstElementChild;
  assert.equal(clone.getAttribute("data-wb-clone-entry"), "001");
  assert.equal(clone.hasAttribute("data-entry"), false);
  assert.equal(clone.children.length, 2);
  assert.equal(batch.getAttribute("data-wb-folded"), "1");
  assert.equal(h.box.firstElementChild, batch);
  assert.equal(h.api.wbNeedsFoldForMutations(mutation(clone)), false);

  h.api.wbFoldSync();
  assert.equal(drawer.firstElementChild, clone);
  assert.equal(drawer.children.length, 1);
  toggle.setAttribute("aria-pressed", "false");
  h.api.wbFoldSync();
  assert.equal(drawer.children.length, 0);
  assert.equal(batch.hasAttribute("data-wb-folded"), false);
});
