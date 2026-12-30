const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const { readAssetSource } = require("./asset-source.cjs");
const en = require("../../wsi18n/tables/en.json");

const dashboard = readAssetSource("wsdashboard", "dashboard.js");
const formatters = dashboard.slice(dashboard.indexOf("  // --- times:"), dashboard.indexOf("  // A usage limit's pace:"));
const stream = dashboard.slice(dashboard.indexOf("  var sseOn ="), dashboard.indexOf("  // openStream opens"));
const stamp = 1700000000000;

function fixture() {
  let now = stamp, intervals = 0;
  const ctx = {
    window: { matchMedia: () => ({ matches: true }) }, extraMotion: false,
    doc: { addEventListener() {} }, docHidden: () => false, shHidden: false,
    Date: class extends Date { static now() { return now; } },
    wsI18n: { lang: "en" }, wsT: (key, value) => en[key].replace("{0}", value),
    q(selector, root) {
      if (selector === ".dwrap > .top #sse") return [];
      assert.ok(root, "clock ticks must not scan the document");
      return root.querySelectorAll(selector);
    },
    setInterval(fn, period) {
      assert.equal(period, 1000);
      assert.equal(++intervals, 1, "all notes share the page clock");
      return intervals;
    }
  };
  vm.runInNewContext(formatters + readAssetSource("wsdashboard", "dashboard-time-format.js")
    + readAssetSource("wsdashboard", "dashboard-ticks.js") + stream, ctx);
  const attrs = { "data-f": "quiet", "data-ms": String(stamp) };
  const note = { isConnected: true, textContent: "", getAttribute: key => attrs[key] };
  const root = { querySelectorAll: selector => selector === "time[data-ms]" ? [note] : [] };
  ctx.fmtTimes(root);
  return {
    ctx, note, root,
    tick(age) { now = stamp + age; ctx.tickTimes(); },
    pulse() { attrs["data-ms"] = String(now); ctx.fmtTimes(root); }
  };
}

test("shared clock shows silence at 30s with motion off, then a pulse resets it", () => {
  const { ctx, note, tick, pulse } = fixture();
  ctx.connected(true);
  tick(29500);
  assert.equal(note.textContent, "");
  tick(30000);
  assert.equal(note.textContent, "· no output for 30s");
  tick(61000);
  assert.equal(note.textContent, "· no output for 1m 1s");
  tick(62000);
  assert.equal(note.textContent, "· no output for 1m 2s");
  pulse();
  assert.equal(note.textContent, "");
  tick(91500);
  assert.equal(note.textContent, "");
  tick(92000);
  assert.equal(note.textContent, "· no output for 30s");
});

test("stream transitions refresh quiet notes immediately without a fragment or time advance", () => {
  const { ctx, note, tick } = fixture();
  tick(40000);
  assert.equal(note.textContent, "");
  ctx.connected(true);
  assert.equal(note.textContent, "· no output for 40s");
  ctx.connected(false);
  assert.equal(note.textContent, "");
  tick(45000);
  assert.equal(note.textContent, "");
  ctx.connected(true);
  assert.equal(note.textContent, "· no output for 45s");
});

test("quiet clocks release detached nodes and untrack retained panels", () => {
  const { ctx, note, root, tick } = fixture();
  ctx.connected(true);
  ctx.window.wsUntrackTimes(root);
  tick(40000);
  assert.equal(ctx.tickSets.times.size, 0);
  assert.equal(note.textContent, "");
  ctx.fmtTimes(root);
  assert.equal(note.textContent, "· no output for 40s");
  note.isConnected = false;
  tick(41000);
  assert.equal(ctx.tickSets.times.size, 0);
  assert.equal(note.textContent, "· no output for 40s");
});
