import assert from "node:assert/strict";
import fs from "node:fs";
import test from "node:test";
import vm from "node:vm";

// Exercise the observer scenario's subscription handshake without a browser.
// Use the real viewKit bookkeeping; only observer delivery and geometry are fake.
const harness = fs.readFileSync(new URL("./board-headless.mjs", import.meta.url), "utf8");
const stream = fs.readFileSync(new URL("../agents-plugin-tool/internal/wswhiteboard/assets/stream.js", import.meta.url), "utf8");
const scenario = harness.slice(harness.indexOf("async function scenarioObserver("), harness.indexOf("// Phase 2 fixtures"));
const kit = stream.slice(stream.indexOf("  function viewKit(win)"), stream.indexOf("  var kit = viewKit(window)"));

test("observer waits for its own visible report despite cached seen visibility", async () => {
  let deliver, scrollTop = 0, firstWait = true, freshVisible = false;
  const node = { getBoundingClientRect: () => ({ bottom: 100 }) };
  const win = {
    document: {},
    IntersectionObserver: class {
      constructor(callback) { deliver = (ratio) => callback([{ target: node, intersectionRatio: ratio, boundingClientRect: {} }]); }
      observe() {}
      unobserve() {}
    },
  };
  win.wbHistory = vm.runInNewContext(`${kit}\nviewKit(window)`, { window: win });
  // The dashboard has already observed the topic before the scenario subscribes.
  win.wbHistory.watch(node);
  deliver(1);
  assert.equal(win.wbHistory.seen(node).visible, true);
  win.__bh = {
    section: () => node,
    scroller: () => scroller,
    viewTop: () => 0,
  };
  const scroller = {
    get scrollTop() { return scrollTop; },
    set scrollTop(value) {
      assert.equal(freshVisible, true, "scrolled before the new subscriber received visibility");
      scrollTop = value;
      deliver(0);
    },
  };
  const page = {
    evaluate: async (fn, arg) => fn(arg),
    waitForFunction: async (fn, arg) => {
      if (firstWait) {
        firstWait = false;
        assert.equal(Boolean(fn(arg)), false, "cached seen() must not satisfy the subscription handshake");
        deliver(1); // A later observer task gives this subscriber its first report.
        freshVisible = true;
      }
      assert.ok(fn(arg));
    },
  };
  const done = new Error("first observer assertion complete");
  const run = vm.runInNewContext(`${scenario}\nscenarioObserver`, {
    window: win,
    openBoard: async () => ({ page, kind: "board" }),
    scrollToMiddle: async () => [{ name: "target", where: "in" }],
    log() {},
    assert: (value, message) => assert.ok(value, message),
    Failure: Error,
    sleep: async () => {},
    // Stop before the unrelated inserted-topic half of the scenario.
    waitQuiet: async () => { throw done; },
  });
  await assert.rejects(run({}), (error) => error === done);
  assert.equal(firstWait, false);
  assert.equal(win.__bh.outs, 1, "repeated zero reports must still produce exactly one onOut");
});

function extractedFunction(name) {
  const source = harness.match(new RegExp(`  function ${name}\\([^]*?\\n  }|^function ${name}\\([^]*?\\n}`, "m"));
  assert.ok(source, `missing harness function ${name}`);
  return vm.runInNewContext(`(${source[0]})`, {
    assert: (value, message) => assert.ok(value, message),
  });
}

test("logical hold order assertion rejects a wrong slot even with unchanged screen y", () => {
  const check = extractedFunction("assertTopicOrder");
  const original = ["a", "b", "t", "u"];
  check(["a", "b", "t", "u"], original);
  assert.throws(() => check(["a", "t", "b", "u"], original), /logical topic order/);
  assert.throws(() => check(["a", "b", "u"], original), /logical topic order/);
});

test("closed fixture order shifts the cap tail into pages and restores it on reopen", () => {
  const order = extractedFunction("closedOrder");
  const inventory = Array.from({ length: 65 }, (_, i) => `C${65 - i}`);
  const closed = Array.from(order(inventory, "T09", true));
  assert.equal(closed.length, 66);
  assert.deepEqual(closed.slice(0, 30), ["T09", ...inventory.slice(0, 29)]);
  assert.equal(closed[30], inventory[29], "former cap tail must become the first paged topic");
  assert.deepEqual(closed.slice(30, 61), inventory.slice(29, 60), "loaded page retains its topics plus the displaced cap tail");
  assert.equal(closed.length - 61, inventory.length - 60, "unloaded remainder is unchanged");
  assert.deepEqual(Array.from(order(closed, "T09", false)), inventory);
  assert.deepEqual(inventory, Array.from({ length: 65 }, (_, i) => `C${65 - i}`), "inventory input is not mutated");
});

test("scroll setter evidence retains actual values, stack and native callback provenance", () => {
  let delivery;
  class Element {
    constructor() { this.value = 10; this.id = 'scroller'; }
    get scrollTop() { return this.value; }
    set scrollTop(value) { this.value = Math.min(100, value); }
  }
  const document = { addEventListener() {}, scrollingElement: null };
  const win = {
    document, performance: { now: () => 42 }, addEventListener() {}, WebSocket: class {},
    ResizeObserver: class { constructor(callback) { delivery = callback; } },
  };
  win.top = win;
  const init = harness.slice(harness.indexOf('const INIT = () => {'), harness.indexOf('// IN_PAGE installs'));
  vm.runInNewContext(`${init}\nINIT()`, { window: win, document, Element, performance: { now: () => 7 } });
  const scroller = new Element();
  const callback = vm.runInNewContext('(function topicResized() { scroller.scrollTop = 150; })', { scroller });
  const observer = new win.ResizeObserver(callback);
  delivery([{ target: { tagName: 'SECTION', matches: () => false }, contentRect: { height: 80 }, borderBoxSize: [{ blockSize: 90 }] }], observer);
  const bh = win.__bh, write = bh.writes[0];
  assert.equal(write.from, 10);
  assert.equal(write.requested, 150);
  assert.equal(write.to, 100, 'trace must record actual clamping, not requested value');
  assert.equal(write.scroller, '#scroller');
  assert.equal(write.t, 42);
  assert.match(write.stack, /topicResized/);
  assert.equal(write.callback.name, 'topicResized');
  assert.equal(write.callback.id, bh.callbacks[0].id);
  assert.equal(bh.callbacks[0].callback, 'topicResized');
  assert.equal(bh.callbacks[0].entries[0].height, 80);
  assert.equal(bh.callbacks[0].entries[0].border, 90);
  assert.match(bh.callbacks[0].created, /Error/);
  assert.equal(bh.activeCallback, undefined, 'active provenance must end with the callback');
  assert.doesNotThrow(() => JSON.stringify(bh.writes.map(({ el, ...record }) => record)));
  const liveDocument = { nodeType: 9, scrollingElement: scroller };
  win.document = liveDocument;
  bh.recordScroll({ target: liveDocument, isTrusted: true });
  assert.equal(bh.scrolls[0].scroller, 'document', 'native scroll must use the live document, not initial about:blank');
  assert.equal(bh.scrolls[0].top, 100);
  assert.equal(bh.scrolls[0].t, write.t, 'native deliveries and setters must share the live clock');
});

test("stationary holds isolate only the approved named nudge, not other layout drift", async () => {
  const source = harness.slice(harness.indexOf('async function checkStationary('), harness.indexOf('function assertTopicOrder('));
  const sample = (y, ty, nudge) => ({ t: 0, y: { topic: y }, ty: { topic: ty }, nudge: { topic: nudge } });
  const run = vm.runInNewContext(`${source}\ncheckStationary`, {
    segments: vm.runInNewContext(`(${harness.slice(harness.indexOf('function segments('), harness.indexOf('// assertChanged checks'))})`),
    assert: (value, message) => assert.ok(value, message), log() {}, trace: () => '', console: { error() {} },
  });
  const checks = [];
  const ctx = { args: {}, check: (value, message) => { checks.push({ value, message }); } };
  const page = (drift, nudge) => ({ evaluate: async () => [sample(100, 0, 0), ...Array.from({ length: 8 }, () => sample(97 + drift, -3, nudge))] });
  await run(ctx, page(0, -3), ['topic'], 'approved');
  assert.ok(checks.every((c) => c.value));
  checks.length = 0;
  await run(ctx, page(1.5, -3), ['topic'], 'layout drift');
  assert.ok(checks.some((c) => !c.value && /limit 1px/.test(c.message)));
  checks.length = 0;
  await run(ctx, page(0, 0), ['topic'], 'unapproved translation');
  assert.ok(checks.some((c) => !c.value && /limit 1px/.test(c.message)));
});

test("closed snapshot contract rejects duplication, loss, and cursor drift", () => {
  const check = extractedFunction("assertClosedIdentity");
  const initial = { identities: ["C01", "T09"], pages: 1, cursors: ["60"] };
  check({ ...initial, cursors: ["61"] }, initial, 61);
  assert.throws(() => check({ ...initial, identities: ["C01", "C01", "T09"] }, initial, 60), /duplicate/);
  assert.throws(() => check({ ...initial, identities: ["C01"] }, initial, 60), /lost or gained/);
  assert.throws(() => check(initial, initial, 61), /cursor/);
});
