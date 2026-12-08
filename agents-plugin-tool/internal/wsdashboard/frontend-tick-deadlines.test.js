const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const path = require("node:path");
const source = fs.readFileSync(path.join(__dirname, "assets/dashboard-ticks.js"), "utf8");
function fixture() {
  const c = { Map, Set };
  vm.createContext(c);
  vm.runInContext(source.slice(0, source.indexOf("  var tickTimer")), c);
  return c;
}
test("clock deadlines preserve rounded durations and floor relative boundaries", () => {
  const c = fixture();
  for (const [kind, age, remaining] of [
    ["since", 59900, 600], ["since", 3600100, 59400], ["ago", 3599400, 100],
    ["rel", 3599900, 100], ["rel", 3600100, 3599900],
    ["relago", 86400100, 86399900], ["relago", 30 * 86400000 + 100, 30 * 86400000 - 100],
    ["user", 59900, 100], ["del", -500, 500]
  ]) {
    const t = { getAttribute: () => 1000000000000 };
    const now = 1000000000000 + age;
    c.tickTrack(t, kind, now);
    assert.equal(c.tickSets.times.get(t) - now, remaining, kind + ":" + age);
  }
});
test("ticks query no DOM, coalesce bursts, honor deadlines and prune detached nodes", () => {
  const c = fixture(); let now = 1000, calls = 0;
  Object.assign(c, { Date: { now: () => now }, docHidden: () => false, shHidden: false,
    q: () => { throw new Error("document scan"); }, fmtTime: () => calls++, pace() {} });
  const t = { isConnected: true };
  c.tickSets = { times: new Map([[t, 1500]]), paces: new Set() };
  c.tickTimes(); assert.equal(calls, 0);
  now = 1500; c.tickTimes(); c.tickTimes(); assert.equal(calls, 1);
  t.isConnected = false; now = 2000; c.tickTimes();
  assert.equal(c.tickSets.times.size, 0);
});
