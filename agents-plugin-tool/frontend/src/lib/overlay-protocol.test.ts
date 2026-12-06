import { test } from "node:test";
import assert from "node:assert/strict";
import { OverlayRouter, descriptor, type Descriptor, type Packet } from "./overlay-protocol.ts";
function fixture(parent: object | null = {}) {
  const sent: Array<{ to: object; m: Packet }> = [], timers = new Set<() => void>(), shown: Descriptor[] = [];
  let closes = 0, closePresentation: (() => void) | undefined;
  const r = new OverlayRouter({
    parent, origin: "https://app.test", base: "https://app.test/session",
    send(to, m) { sent.push({ to, m }); },
    delay(fn) { timers.add(fn); return fn; }, clear(timer) { timers.delete(timer as () => void); },
    present(d, _, closed) { shown.push(d); closePresentation = closed; return { close() { closes++; }, replace(d) { shown.push(d); } }; },
    expand() { return { close() { closes++; } }; },
  });
  return { r, parent, sent, timers, shown, closes: () => closes, close: () => closePresentation?.(),
    fire() { for (const fn of [...timers]) fn(); },
    reply(action: Packet["action"], id = sent[0]!.m.id) { r.receive(parent, "https://app.test", { wsOverlay: true, v: 1, id, action }); } };
}
const image: Descriptor = { kind: "image", src: "https://app.test/a.png" };
test("acceptance stops fallback without claiming opened; terminal opened and closed restore ownership", () => {
  const f = fixture(); let opened = 0, closed = 0;
  f.r.request(image, { opened() { opened++; }, closed() { closed++; } });
  f.reply("accepted"); f.fire(); assert.equal(opened, 0); assert.equal(f.shown.length, 0);
  f.reply("opened"); assert.equal(opened, 1);
  f.reply("closed"); assert.equal(closed, 1);
});
test("no acceptance falls back once and cancels the late ancestor; explicit rejection also falls back", () => {
  for (const reject of [false, true]) {
    const f = fixture(); f.r.request(image);
    if (reject) f.reply("rejected"); else f.fire();
    assert.equal(f.shown.length, 1); f.reply("opened"); f.fire(); assert.equal(f.shown.length, 1);
    if (!reject) assert.equal(f.sent[1]!.m.action, "cancel");
  }
});
test("unknown/stale source, wrong origin and opaque-origin packets cannot open privileged descriptors", () => {
  const f = fixture(null), child = {};
  const m = { wsOverlay: true, v: 1, id: "test:1", action: "open", descriptor: image };
  f.r.receive(child, "https://app.test", m);
  f.r.children.add(child); f.r.receive(child, "null", m); f.r.receive(child, "https://evil.test", m);
  assert.equal(f.shown.length, 0);
  f.r.unregister(child); f.r.receive(child, "https://app.test", m); assert.equal(f.shown.length, 0);
});
test("L1 -> intermediate -> Top returns accepted before presentation and close traverses both hops", () => {
  const leaf = fixture(), middle = fixture(), top = fixture(null);
  middle.r.children.add(leaf); top.r.children.add(middle);
  let closed = 0;
  leaf.r.request(image, { closed() { closed++; } });
  middle.r.receive(leaf, "https://app.test", leaf.sent[0]!.m);
  assert.equal(middle.sent[0]!.m.action, "accepted");
  leaf.r.receive(leaf.parent, "https://app.test", middle.sent[0]!.m);
  top.r.receive(middle, "https://app.test", middle.sent[1]!.m);
  for (const x of top.sent) middle.r.receive(middle.parent, "https://app.test", x.m);
  for (const x of middle.sent.slice(2)) leaf.r.receive(leaf.parent, "https://app.test", x.m);
  assert.equal(top.shown.length, 1); assert.equal(middle.shown.length, 0); assert.equal(leaf.shown.length, 0);
  top.close();
  middle.r.receive(middle.parent, "https://app.test", top.sent.at(-1)!.m);
  leaf.r.receive(leaf.parent, "https://app.test", middle.sent.at(-1)!.m);
  assert.equal(closed, 1);
});
test("cancel and unregister release presentation; source replacement stays in the same owner", () => {
  const f = fixture(null);
  const h = f.r.request(image); h.replace({ kind: "svg", svg: "<svg/>" });
  assert.equal(f.shown.length, 2); h.close(); h.close(); assert.equal(f.closes(), 1);
  const child = {}; f.r.children.add(child);
  f.r.receive(child, "https://app.test", { wsOverlay: true, v: 1, id: "child:1", action: "open", descriptor: image });
  f.r.unregister(child); assert.equal(f.closes(), 2); assert.equal(f.sent.at(-1)!.m.action, "closed");
});
test("linked image descriptors preserve a distinct original and discard executable links", () => {
  const safe = descriptor({ ...image, href: "https://app.test/original.png" }, "https://app.test");
  assert.equal(safe?.kind === "image" && safe.href, "https://app.test/original.png");
  const unsafe = descriptor({ ...image, href: "javascript:alert(1)" }, "https://app.test");
  assert.equal(unsafe?.kind === "image" && unsafe.href, undefined);
});
test("bounded descriptors reject executable image schemes and oversized or malformed documents", () => {
  assert.equal(descriptor({ kind: "image", src: "javascript:alert(1)" }, "https://app.test"), null);
  assert.equal(descriptor({ kind: "image", src: "data:text/html,hi" }, "https://app.test"), null);
  assert.equal(descriptor({ kind: "diagram", srcdoc: "x", docKey: "a", snapshot: { diagramIndex: -1 } }, "https://app.test"), null);
  assert.deepEqual(descriptor({ kind: "frame-expand", html: "ignored" }, "https://app.test"), { kind: "frame-expand" });
});
