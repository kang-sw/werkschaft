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

test("closed snapshot contract rejects duplication, loss, and cursor drift", () => {
  const check = extractedFunction("assertClosedIdentity");
  const initial = { identities: ["C01", "T09"], pages: 1, cursors: ["60"] };
  check({ ...initial, cursors: ["61"] }, initial, 61);
  assert.throws(() => check({ ...initial, identities: ["C01", "C01", "T09"] }, initial, 60), /duplicate/);
  assert.throws(() => check({ ...initial, identities: ["C01"] }, initial, 60), /lost or gained/);
  assert.throws(() => check(initial, initial, 61), /cursor/);
});
