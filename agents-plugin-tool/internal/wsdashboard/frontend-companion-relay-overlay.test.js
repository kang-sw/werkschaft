const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const asset = name => fs.readFileSync(path.join(__dirname, "assets", name), "utf8");

// companionOverlaySelector is a local of startCompanionRelay; evaluate its
// declaration line alone so the test reads the shipped value, not a copy.
function overlaySelector() {
  const line = asset("dashboard-companion-relay.js").split("\n").find(l => l.includes("var companionOverlaySelector ="));
  assert.ok(line, "companionOverlaySelector declaration exists");
  const ctx = vm.createContext({});
  vm.runInContext(line.trim() + "\nthis.out = companionOverlaySelector;", ctx);
  return ctx.out;
}

const EXPECTED = ["ws-companion-hit", "ws-companion-dock", "ws-companion-resize", "ws-companion-crown-resize", "ws-companion-gear", "ws-companion-menu"];

test("companionOverlaySelector lists exactly the stage overlay classes, each created by the stage", () => {
  const parts = overlaySelector().split(",").map(s => s.trim());
  assert.deepEqual(parts, EXPECTED.map(c => "." + c));
  const stage = asset("dashboard-companion-stage.js");
  for (const cls of EXPECTED) assert.ok(stage.includes(cls), cls + " is created by dashboard-companion-stage.js");
});

test("the overlay selector matches ancestors through closest and ignores unrelated nodes", () => {
  const classes = overlaySelector().split(",").map(s => s.trim().slice(1));
  const node = (cls, parent = null) => ({
    cls, parent,
    closest(selector) {
      const want = selector.split(",").map(s => s.trim().slice(1));
      for (let n = this; n; n = n.parent) if (want.includes(n.cls)) return n;
      return null;
    }
  });
  for (const cls of classes) {
    const hit = node(cls, node("x"));
    assert.equal(hit.closest(overlaySelector()), hit, cls + " matches itself");
    assert.equal(node("child", hit).closest(overlaySelector()), hit, cls + " matches through a descendant");
  }
  assert.equal(node("bgal", node("x")).closest(overlaySelector()), null, "right-column nodes are not overlay");
});
