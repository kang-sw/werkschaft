import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { test } from "node:test";
import { runInNewContext } from "node:vm";
import * as convMotionCore from "./conv-motion/classic-api.ts";

const { readAssetSource } = createRequire(import.meta.url)(
  "../../internal/wsdashboard/testdata/asset-source.cjs",
) as { readAssetSource(pkg: string, name: string): string };

function asset(file: string) {
  return readAssetSource("wsdashboard", "dashboard" + file);
}

test("flat stream consumes server Sumi tiers and structured group identity", () => {
  const template = asset(".tmpl");
  assert.match(template, /data-sumi="{{if .IsSummary}}tool{{else}}{{.Sumi}}{{end}}"/);
  assert.match(template, /data-sumi="wsdo"/);
  assert.match(template, /data-do-group="{{.DoID}}"/);
  assert.doesNotMatch(asset("-conversation.js"), /convCallTier|auDoChildren/);
  assert.doesNotMatch(template, /define "turnsummary"|data-conv-turn-drawer/);
});

test("failed whiteboard and spawn rows use ordinary failure chrome", () => {
  const css = asset("-audit-rows.css");
  const block = (selector: string) => {
    const start = css.indexOf(selector);
    assert.ok(start >= 0, `${selector} is missing`);
    const open = css.indexOf("{", start);
    const close = css.indexOf("}", open);
    assert.ok(open >= 0 && close > open, `${selector} has no rule body`);
    return css.slice(open + 1, close);
  };
  for (const sumi of ["wb", "spawn"]) {
    const selector = `.au-calls > li > .au-call-details > summary.au-row.au-fail[data-sumi="${sumi}"]`;
    const rule = block(selector);
    for (const declaration of [
      /height: var\(--sumi-height, 22px\);/,
      /padding-block: 0;/,
      /margin-block: 0;/,
      /border-radius: 6px;/,
      /background: transparent;/,
      /opacity: \.95;/,
      /--sumi-tool: var\(--wb-fail\);/,
    ]) assert.match(rule, declaration);
    assert.match(block(`${selector} .au-tool`), /font: 600 11px\/1\.3 var\(--wb-mono\);/);
    assert.match(block(`${selector} .au-tool`), /color: var\(--wb-fail\);/);
    assert.match(block(`${selector} .au-mk`), /color: var\(--wb-fail\);/);
    assert.match(block(`${selector}:is(:hover, :focus-visible, .au-cur, .au-sel)`), /background: var\(--wb-muted\);/);
    assert.match(block(`.au-calls > li > .au-call-details[open] > summary.au-row.au-fail[data-sumi="${sumi}"]`), /background: var\(--wb-muted\);/);
  }
});

function scene() {
  const frames = new Set<number>();
  const arcs: number[] = [], labels: string[] = [];
  let brushes = 0, reads = 0, x = 278, following = true, glides = 0;
  const noop = () => {};
  const gradient = () => ({ addColorStop: noop });
  const ctx = {
    createLinearGradient() { brushes++; return gradient(); },
    createRadialGradient: gradient, arc(cx: number) { arcs.push(cx); },
    fillText(text: string) { labels.push(text); },
    setTransform: noop, clearRect: noop, save: noop, restore: noop, translate: noop, rotate: noop,
    beginPath: noop, closePath: noop, moveTo: noop, lineTo: noop, rect: noop, scale: noop,
    stroke: noop, fill: noop, ellipse: noop,
  };
  // The adapter drives the engine through the WsConvMotionCore bridge, which
  // the dashboard loads before it; here the bridge is the TS module itself.
  const motion = runInNewContext(asset("-conv-motion.js") + "\nWsConvMotion", {
    WsConvMotionCore: convMotionCore,
    ConvoScroll: { following: () => following, glideToBottom: () => glides++, finishGlide: noop },
  });
  const canvas = { getContext: () => ctx, getBoundingClientRect: () => ({ left: 0, top: 0, width: 360, height: 480 }) };
  const engine = motion.createEngine({
    canvas, convoVisible: true, enabled: true,
    requestAnimationFrame() { frames.add(1); return 1; },
    cancelAnimationFrame(id: number) { frames.delete(id); },
  });
  const badge = {
    classList: { add: noop, remove: noop }, textContent: "+246",
    getBoundingClientRect() { reads++; return { left: x, top: 170, width: 40, height: 20 }; },
  };
  function arrive(kind: string, id: string, animate = true) {
    const row = {
      isConnected: true, querySelector: () => badge, querySelectorAll: () => [],
      matches: () => true, hasAttribute: () => false,
      getAttribute: (k: string) => k === "data-sumi" ? kind : k === "data-call" ? id : null,
      getBoundingClientRect: () => ({ left: 10, top: 150, width: 320, height: 60 }),
    };
    engine.syncEntries([row], animate);
  }
  return { engine, frames, arcs, labels, arrive, move() { x = 212; engine.relayout(); },
    reading() { following = false; }, counts: () => ({ brushes, reads, glides }) };
}

test("braided arrival follows the badge in one read per layout, lands once, then stops", () => {
  const h = scene();
  h.arrive("wsdo", "old", false);
  h.arrive("wsdo", "old");
  assert.equal(h.frames.size, 0);
  h.arrive("wsdo", "new");
  h.arrive("wsdo", "new");
  h.engine.stepFrame(.14);
  assert.deepEqual(h.counts(), { brushes: 3, reads: 1, glides: 0 });
  h.move();
  h.engine.stepFrame(.2);
  h.engine.stepFrame(.14);
  assert.ok(h.arcs.includes(232));
  assert.equal(h.counts().reads, 2);
  assert.deepEqual(h.labels, ["+246"]);
  h.engine.stepFrame(1.5);
  assert.equal(h.frames.size, 0);
  assert.equal(h.engine.getState().canvasHidden, true);
});

test("all tiers paint once, only messages glide, and motion gates discard queued work", () => {
  const h = scene();
  for (const kind of ["wb", "lead", "user", "recv", "send", "spawn", "tool"]) h.arrive(kind, kind);
  h.engine.stepFrame(.12);
  assert.equal(h.counts().brushes, 7);
  assert.equal(h.counts().glides, 2);
  h.engine.stepFrame(.50);
  h.engine.setReducedMotion(true);
  assert.equal(h.frames.size, 0);
  assert.equal(h.engine.getState().arrivals.length, 0);
  h.arrive("tool", "off");
  h.engine.setReducedMotion(false);
  h.arrive("tool", "off");
  assert.equal(h.frames.size, 0);
  h.arrive("tool", "first");
  h.engine.setEnabled(false);
  assert.equal(h.frames.size, 0);
  h.engine.setEnabled(true);
  h.reading();
  h.arrive("lead", "reading");
  assert.equal(h.frames.size, 0);
  assert.equal(h.counts().glides, 2);
});

test("follow glides monotonically, stops at the new bottom, and yields to a reader", () => {
  const { createHarness } = createRequire(import.meta.url)("../../internal/wsdashboard/testdata/convo-scroll-harness.cjs");
  const h = createHarness();
  h.settleAll();
  const start = h.top;
  h.stream(140);
  h.cs.glideToBottom();
  h.frame();
  assert.ok(h.top > start && h.top < h.max);
  for (let i = 0; i < 20; i++) {
    const before = h.top;
    h.frame();
    assert.ok(h.top >= before && h.top <= h.max);
  }
  assert.equal(h.gap, 0);
  assert.equal(h.mode, "follow");
  assert.equal(h.L.raf.length, 0);
  h.stream(100);
  h.cs.glideToBottom();
  h.frames(3);
  h.wheel(-80);
  const reading = h.top;
  h.settleAll();
  assert.equal(h.mode, "reading");
  assert.equal(h.top, reading);
});

test("live segment revisions and the matching settled copy share one reveal", () => {
  const h = scene();
  const { parse } = createRequire(import.meta.url)("../../internal/wsdashboard/testdata/conv-live-harness.cjs");
  const [live] = parse('<div class="msg fromlead" data-live-seg="0" data-live-start="20"><div data-live-h="partial"></div></div>');
  const [settled] = parse('<div class="msg fromlead" data-entry="r20" data-reply-seg="0" data-reply-h="final"></div>');
  h.engine.syncEntries([live], true);
  live.firstElementChild.setAttribute("data-live-h", "final");
  h.engine.syncEntries([live], true);
  h.engine.syncEntries([settled], true);
  assert.equal(h.counts().glides, 1);
  const [next] = parse('<div class="msg fromlead" data-entry="r21" data-reply-seg="0" data-reply-h="final"></div>');
  h.engine.syncEntries([next], true);
  assert.equal(h.counts().glides, 2);
});

for (const clearsFirst of [false, true]) test(`different-hash settlement reveals once (live clears first: ${clearsFirst})`, () => {
  const h = scene();
  const { parse } = createRequire(import.meta.url)("../../internal/wsdashboard/testdata/conv-live-harness.cjs");
  let reveals = 0;
  const row = (html: string) => {
    const [r] = parse(html);
    r.isRoot = true;
    r.animate = () => { reveals++; return { cancel() {} }; };
    return r;
  };
  const live = row('<div class="msg fromlead" data-live-seg="0" data-live-start="30"><div data-live-h="A">A</div></div>');
  h.engine.syncEntries([live], true);
  assert.equal(reveals, 1);
  const glides = h.counts().glides;
  if (clearsFirst) {
    live.isRoot = false;
    h.engine.syncEntries([row('<div></div>')], true);
  }
  const final = row('<div class="msg fromlead" data-entry="r30" data-reply-seg="0" data-reply-h="AB">AB</div>');
  h.engine.syncEntries([final], true);
  assert.equal(reveals, 1);
  assert.equal(h.counts().glides - glides, 0);
  // A stale live-region revision after final delivery cannot re-arm the handoff.
  h.engine.syncEntries([live], true);
  const next = row('<div class="msg fromlead" data-entry="r31" data-reply-seg="0" data-reply-h="AB">AB</div>');
  h.engine.syncEntries([next], true);
  assert.equal(reveals, 2, "next turn standalone reply animates even with the same hash");
  h.engine.destroy();
});

test("split settlement suppresses only previously streamed segments", () => {
  const h = scene();
  const { parse } = createRequire(import.meta.url)("../../internal/wsdashboard/testdata/conv-live-harness.cjs");
  const reveals: string[] = [];
  const [live] = parse('<div class="msg fromlead" data-live-seg="0" data-live-start="40"><div data-live-h="A">A</div></div>');
  live.animate = () => { reveals.push("live"); return { cancel() {} }; };
  h.engine.syncEntries([live], true);
  const [batch] = parse('<div data-entry="r40"><div class="msg fromlead" data-reply-seg="0" data-reply-h="A1">A1</div><div class="msg fromlead" data-reply-seg="1" data-reply-h="B2">B2</div></div>');
  for (const r of batch.children) r.animate = () => { reveals.push(r.getAttribute("data-reply-seg")); return { cancel() {} }; };
  h.engine.syncEntries([batch], true);
  assert.deepEqual(reveals, ["live", "1"]);
  assert.equal(h.counts().glides, 2);
  h.engine.destroy();
});

for (const boot of [false, true]) test(`history seed preserves pending handoff (boot: ${boot})`, () => {
  const h = scene();
  const { parse } = createRequire(import.meta.url)("../../internal/wsdashboard/testdata/conv-live-harness.cjs");
  let reveals = 0;
  const row = (html: string) => {
    const [r] = parse(html);
    r.isRoot = true;
    r.animate = () => { reveals++; return { cancel() {} }; };
    return r;
  };
  const live = row('<div class="msg fromlead" data-live-seg="0" data-live-start="50"><div data-live-h="A">A</div></div>');
  h.engine.syncEntries([live], !boot);
  assert.equal(reveals, boot ? 0 : 1);
  const glides = h.counts().glides;
  const oldUser = row('<div class="msg user" data-entry="old-user">older turn</div>');
  const oldReply = row('<div class="msg fromlead" data-entry="old-reply" data-reply-seg="0" data-reply-h="older">older reply</div>');
  h.engine.syncEntries([oldUser, oldReply, live], false);
  h.engine.syncEntries([row('<div class="msg fromlead" data-entry="r50" data-reply-seg="0" data-reply-h="AB">AB</div>')], true);
  assert.equal(reveals, boot ? 0 : 1);
  assert.equal(h.counts().glides - glides, 0);
  h.engine.syncEntries([row('<div class="msg fromlead" data-entry="r51" data-reply-seg="0" data-reply-h="next">next turn</div>')], true);
  assert.equal(reveals, boot ? 1 : 2);
  assert.equal(h.counts().glides - glides, 1);
  h.engine.destroy();
});
