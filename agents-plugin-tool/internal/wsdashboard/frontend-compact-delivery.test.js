const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");
const { readAssetSource } = require("./testdata/asset-source.cjs");
const read = name => fs.readFileSync(path.join(__dirname, "assets", name), "utf8");

test("delivery rules stay compact, preset scoped, and use only inline masks", () => {
  const css = read("dashboard-compact-delivery.css").replace(/\/\*[\s\S]*?\*\//g, "");
  const rules = css.split("}").map(s => s.trim()).filter(Boolean);
  assert.ok(rules.length > 5);
  for (const rule of rules) {
    for (const selector of rule.split("{")[0].split(",")) {
      assert.match(selector.trim(), /^:root\[data-compact="1"\]\[data-cm-theme="(?:default|butter|skyline|channel|mint|forest)"\]/);
      assert.match(selector, / (?:\.msg\.user(?:[.: ]|$)|\.d-outbox-row(?:[.: ]|$))/);
    }
  }
  for (const url of css.matchAll(/url\(([^)]+)\)/g)) assert.match(url[1], /^"data:image\/svg\+xml,/);
  for (const value of css.matchAll(/var\(--ws-cm-dl-(?:unread|read)([^)]*)\)/g)) assert.equal(value[1], ', ""');
  assert.doesNotMatch(css, /animation|transition|@import/);
  assert.ok(Buffer.byteLength(css) < 40960);
});

test("compact boot escapes CSS strings and writes exactly two labels; other frames write none", () => {
  const src = readAssetSource("wsdashboard", "dashboard-shell-bridge.js");
  const fragment = src.slice(src.indexOf("  // Locale changes reload"), src.indexOf("  // shFrameInit wires"));
  assert.ok(fragment.includes('wsT("js.cm.delivery.read")'));
  for (const compact of [true, false]) {
    const writes = [];
    const values = { "js.cm.delivery.unread": '안 읽음"\\\n\0\t', "js.cm.delivery.read": "읽음" };
    vm.runInNewContext(fragment, { compact, wsT: key => values[key],
      root: { style: { setProperty: (key, value) => writes.push([key, value]) } } });
    assert.deepEqual(writes, compact ? [
      ["--ws-cm-dl-unread", '"안 읽음\\"\\\\"'],
      ["--ws-cm-dl-read", '"읽음"']
    ] : []);
  }
});
