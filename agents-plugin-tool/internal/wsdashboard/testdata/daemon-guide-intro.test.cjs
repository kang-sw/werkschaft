"use strict";
// Behavior tests for the guide start title card (dashboard-daemon-guide-intro.js)
// and the static contracts of the sibling modules. The guide core is replaced by
// a small stub: a fake chip, a layer, and a fake animation clock, so single-fire,
// the title-only chip, and clean cancellation are deterministic. The live
// browser test (daemon-guide-intro.browser.cjs) drives the real overlay.
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");
const { readAssetSource } = require("./asset-source.cjs");

const assets = path.join(__dirname, "..", "assets");
const read = (n) => fs.readFileSync(path.join(assets, n), "utf8");

class El {
  constructor(tag) {
    this.tagName = String(tag).toUpperCase();
    this.children = [];
    this.attrs = {};
    this.style = {};
    this.className = "";
    this.textContent = "";
    this.parentNode = null;
    this.anims = [];
    this.removed = false;
  }
  appendChild(c) { c.parentNode = this; this.children.push(c); return c; }
  remove() {
    this.removed = true;
    if (this.parentNode) this.parentNode.children = this.parentNode.children.filter((c) => c !== this);
    this.parentNode = null;
  }
  setAttribute(k, v) { this.attrs[k] = String(v); }
  getAttribute(k) { return this.attrs[k]; }
  removeAttribute(k) { delete this.attrs[k]; }
  getBoundingClientRect() { return { left: 400, top: 300, width: 300, height: 80 }; }
  animate(frames, opts) {
    const a = { frames, opts, cancelled: false, cancel() { this.cancelled = true; } };
    this.anims.push(a);
    return a;
  }
  find(cls) {
    for (const c of this.children) {
      if (c.className.split(" ").includes(cls)) return c;
      const d = c.find(cls);
      if (d) return d;
    }
    return null;
  }
}

function clock() {
  let now = 0, seq = 0;
  const timers = new Map();
  return {
    setTimeout(fn, ms) { const id = ++seq; timers.set(id, { at: now + ms, fn }); return id; },
    clearTimeout(id) { timers.delete(id); },
    advance(ms) {
      const to = now + ms;
      for (;;) {
        const due = [...timers.entries()].filter(([, t]) => t.at <= to).sort((a, b) => a[1].at - b[1].at)[0];
        if (!due) break;
        timers.delete(due[0]);
        now = Math.max(now, due[1].at);
        due[1].fn();
      }
      now = to;
    },
    pending: () => timers.size
  };
}

function rig(opts) {
  opts = opts || {};
  const clk = clock();
  const layer = new El("div");
  const chip = new El("div");
  chip.className = "dg-chip";
  let hasChip = true;
  const placed = [];
  const hooks = {};
  const I = {
    chip: () => (hasChip ? chip : null),
    ensureLayer: () => layer,
    placeLayer: () => {}
  };
  const G = {
    hooks, internals: I,
    layout: { placeChip: () => { placed.push(1); return hasChip ? { x: 40, y: 10, w: 160, h: 30 } : null; } }
  };
  const doc = { createElement: (t) => new El(t) };
  const ctx = {
    shell: true, daemonBridgeEnabled: true, doc,
    window: { WsDaemonGuide: G, matchMedia: () => ({ matches: !!opts.reduced }) },
    setTimeout: clk.setTimeout, clearTimeout: clk.clearTimeout
  };
  vm.runInNewContext(read("dashboard-daemon-guide-intro.js"), ctx, { filename: "dashboard-daemon-guide-intro.js" });
  const push = (live, info) => hooks.monitor({ live, info });
  return { clk, layer, chip, G, push, placed, dropChip: () => { hasChip = false; } };
}

const card = (r) => r.layer.find("dg-intro");
const T = (title, subtitle) => ({ title, subtitle: subtitle || "" });

test("a titled monitor plays the title card once, flies to the chip, and leaves nothing behind", () => {
  const r = rig();
  r.push(["m1"], { m1: T("Settings tour", "Let's look around") });
  const c = card(r);
  assert.ok(c, "the card is on screen at once");
  assert.equal(c.find("dg-intro-title").textContent, "Settings tour");
  assert.equal(c.find("dg-intro-sub").textContent, "Let's look around");
  assert.equal(c.attrs.role, "status");
  assert.equal(r.chip.attrs["data-intro"], "1", "the chip waits for the flight");
  assert.equal(r.G.intro.stats().active, true);
  const pop = c.find("dg-intro-card").anims[0];
  assert.equal(pop.opts.duration, 340, "springy pop-in");
  assert.match(pop.opts.easing, /cubic-bezier\(\.34, 1\.56/);
  r.clk.advance(340 + 1050 - 1);
  assert.equal(c.find("dg-intro-card").anims.length, 1, "still holding");
  r.clk.advance(2);
  const fly = c.find("dg-intro-card").anims[1];
  assert.ok(fly, "the flight starts after the hold");
  assert.ok(r.placed.length >= 2, "the flight target is measured from the collision-free slot");
  const to = fly.frames[1].transform;
  assert.match(to, /translate\(-?\d+(\.\d+)?px,-?\d+(\.\d+)?px\) scale\(/);
  r.clk.advance(600);
  assert.equal(card(r), null, "the card is removed after landing");
  assert.equal(r.chip.attrs["data-intro"], undefined, "the chip is revealed");
  assert.ok(r.chip.anims.length >= 1, "the chip plays its settle bounce");
  assert.equal(r.clk.pending(), 0, "no timer survives the intro");
  assert.equal(r.G.intro.stats().active, false);
});

test("the intro is single-fire per monitor id", () => {
  const r = rig();
  r.push(["m1"], { m1: T("Tour") });
  r.clk.advance(3000);
  assert.equal(card(r), null);
  const n = r.layer.children.length;
  r.push(["m1"], { m1: T("Tour") });
  r.push(["m1"], { m1: T("Tour again") });
  assert.equal(card(r), null, "a repeated push or an SSE reconnect is silent");
  assert.equal(r.layer.children.length, n);
  r.push([], {});
  r.push(["m1"], { m1: T("Tour") });
  assert.equal(card(r), null, "an id seen in this tab never replays");
  r.push(["m2"], { m2: T("Other tour") });
  assert.ok(card(r), "a new monitor id plays");
  assert.equal(r.G.intro.stats().seen, 2);
});

test("an untitled monitor shows the legacy chip and no intro", () => {
  const r = rig();
  r.push(["m1"], { m1: T("") });
  assert.equal(card(r), null);
  assert.equal(r.chip.attrs["data-intro"], undefined);
  assert.equal(r.clk.pending(), 0);
  r.push(["m1"], {});
  r.push(["m3"], undefined);
  assert.equal(card(r), null);
});

test("a title with no subtitle builds no subtitle node", () => {
  const r = rig();
  r.push(["m1"], { m1: T("Only a title") });
  assert.equal(card(r).find("dg-intro-sub"), null);
  r.clk.advance(2000);
  assert.equal(card(r), null);
});

test("stop mid-intro cancels timers and animations with zero leaks", () => {
  for (const at of [100, 600, 1500, 1700]) {
    const r = rig();
    r.push(["m1"], { m1: T("Tour", "sub") });
    const c = card(r), inner = c.find("dg-intro-card");
    r.clk.advance(at);
    r.push([], {});
    assert.equal(card(r), null, "stop @" + at + " removes the card");
    assert.equal(c.removed, true);
    assert.ok(inner.anims.every((a) => a.cancelled), "stop @" + at + " cancels every animation");
    assert.equal(r.chip.attrs["data-intro"], undefined);
    assert.equal(r.clk.pending(), 0, "stop @" + at + " leaves no timer");
    assert.equal(r.G.intro.stats().active, false);
    r.clk.advance(5000);
    assert.equal(r.layer.children.length, 0);
  }
});

test("a replacement monitor cancels the running card and plays its own", () => {
  const r = rig();
  r.push(["m1"], { m1: T("First") });
  const first = card(r);
  r.clk.advance(500);
  r.push(["m2"], { m2: T("Second") });
  assert.equal(first.removed, true);
  assert.equal(card(r).find("dg-intro-title").textContent, "Second");
  assert.equal(r.layer.children.length, 1);
  r.clk.advance(3000);
  assert.equal(r.clk.pending(), 0);
  assert.equal(card(r), null);
});

test("a rapid replacement cancels the previous chip's landing bounce", () => {
  const r = rig();
  r.push(["m1"], { m1: T("First") });
  r.clk.advance(340 + 1050 + 600);
  const bounce = r.chip.anims[r.chip.anims.length - 1];
  assert.ok(bounce && !bounce.cancelled, "the landing bounce is running");
  r.push(["m2"], { m2: T("Second") });
  assert.equal(bounce.cancelled, true, "the old bounce cannot fight the new card's data-intro hiding");
  assert.equal(r.chip.attrs["data-intro"], "1");
  r.push([], {});
  r.clk.advance(5000);
  assert.equal(r.clk.pending(), 0);
  assert.equal(r.chip.attrs["data-intro"], undefined);
});

test("reduced motion skips the card; a missing chip or a drop mid-flight cleans up", () => {
  const rm = rig({ reduced: true });
  rm.push(["m1"], { m1: T("Tour", "sub") });
  assert.equal(card(rm), null);
  assert.equal(rm.chip.attrs["data-intro"], undefined, "the compact chip shows at once");
  assert.equal(rm.clk.pending(), 0);
  rm.push(["m1"], { m1: T("Tour") });
  assert.equal(card(rm), null, "reduced motion still marks the id as seen");

  const r = rig();
  r.push(["m1"], { m1: T("Tour") });
  r.clk.advance(340 + 1050 - 1);
  r.dropChip();
  r.clk.advance(2);
  assert.equal(card(r), null, "no chip to land on: the card is dropped, not stranded");
  assert.equal(r.clk.pending(), 0);
});

test("the sibling modules honor the budget, wiring, and motion rules", () => {
  const pages = fs.readFileSync(path.join(__dirname, "..", "pages.go"), "utf8");
  const order = ["dashboard-daemon-guide.js", "dashboard-daemon-guide-layout.js", "dashboard-daemon-guide-intro.js", "dashboard-daemon-guide-steps.js"].map((f) => pages.indexOf('"' + f + '"'));
  assert.ok(order[0] > 0 && order.every((v, i) => i === 0 || v > order[i - 1]), "script order " + order);
  const src = fs.readFileSync(path.join(__dirname, "..", "asset_source_test.go"), "utf8");
  for (const f of ["dashboard-daemon-guide-layout.js", "dashboard-daemon-guide-intro.js"]) assert.ok(src.includes('"' + f + '"'), f + " in the assembly test");
  for (const f of ["dashboard-daemon-guide.js", "dashboard-daemon-guide-layout.js", "dashboard-daemon-guide-intro.js", "dashboard-daemon-guide-steps.js", "dashboard-daemon-guide.css", "dashboard-daemon-guide-steps.css"]) {
    assert.ok(Buffer.byteLength(read(f)) < 40960, f + " exceeds 40,960 bytes");
  }
  const intro = read("dashboard-daemon-guide-intro.js"), layout = read("dashboard-daemon-guide-layout.js");
  assert.ok(!/innerHTML|insertAdjacentHTML/.test(intro + layout), "text only");
  assert.ok(!/setInterval/.test(intro + layout), "no polling loops");
  assert.equal((layout.match(/requestAnimationFrame\(/g) || []).length, 1, "one coalesced frame site");
  const css = read("dashboard-daemon-guide.css");
  assert.ok(!/infinite/.test(css), "finite motion");
  assert.match(css, /prefers-reduced-motion/);
  assert.ok(/\.dg-chip/.test(css) && /\.dg-intro/.test(css));
  const stream = readAssetSource("wsdashboard", "dashboard-stream.js");
  assert.ok(/ws-daemon-guide-monitor/.test(stream));
});

test("the chip shows only the title and keeps the legacy label when untitled", () => {
  const guide = read("dashboard-daemon-guide.js");
  assert.match(guide, /info\[[^\]]+\]\s*=\s*\{\s*title:/, "titles ride along with the live ids");
  assert.match(guide, /DG_TITLE_MAX/);
  assert.match(guide, /js\.dc\.guide\.monitor_stop/, "the legacy label remains the untitled fallback");
  const chipFn = guide.slice(guide.indexOf("function renderChip("), guide.indexOf("function applyMonitor("));
  assert.ok(chipFn.length > 100);
  assert.match(chipFn, /hk\("monitor"/);
  assert.doesNotMatch(chipFn, /subtitle/, "the compact chip never renders the subtitle");
});

test("a local play shows the title card without a chip, fades out, and survives monitor pushes", () => {
  const r = rig();
  r.dropChip();
  assert.equal(r.G.intro.play({ title: "Welcome", subtitle: "A quick look" }), true);
  const c = card(r);
  assert.ok(c, "the card shows without a monitor chip");
  assert.equal(c.find("dg-intro-title").textContent, "Welcome");
  assert.equal(r.G.intro.stats().local, true);
  r.push([], {});
  assert.ok(card(r), "an empty monitor push leaves a local card alone");
  r.clk.advance(340 + 1050 + 260);
  assert.equal(card(r), null, "the card fades out and is removed");
  assert.equal(r.clk.pending(), 0, "no timer survives the local card");
  assert.equal(r.G.intro.play({ title: "" }), false, "an untitled play is a no-op");
  const reduced = rig({ reduced: true });
  assert.equal(reduced.G.intro.play({ title: "Welcome" }), false, "reduced motion skips the card");
  assert.equal(card(reduced), null);
});
