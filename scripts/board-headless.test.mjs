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
