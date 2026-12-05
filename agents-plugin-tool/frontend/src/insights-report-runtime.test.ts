import test from "node:test";
import assert from "node:assert/strict";
import { applyReportVariant, copyReportText } from "./insights-report-runtime.ts";

test("variants patch only marked nodes without frame scheduling", () => {
  const nodes = [{ hidden: false }, { hidden: false }];
  const root = { querySelectorAll: (selector: string) => {
    assert.equal(selector, '[data-variant="full-only"]'); return nodes;
  } } as unknown as Pick<Document, "querySelectorAll">;
  applyReportVariant(root, "shareable");
  assert.deepEqual(nodes.map(n => n.hidden), [true, true]);
  applyReportVariant(root, "full");
  assert.deepEqual(nodes.map(n => n.hidden), [false, false]);
});
test("copy succeeds only after clipboard resolves", async () => {
  let written = "";
  assert.equal(await copyReportText("text", async text => { written = text; }, () => assert.fail("selection")), "copied");
  assert.equal(written, "text");
});
test("absent or refused clipboard selects text for manual copy", async () => {
  let selected = 0;
  for (const write of [undefined, async () => { throw new Error("denied"); }]) {
    assert.equal(await copyReportText("text", write, () => { selected++; }), "manual");
  }
  assert.equal(selected, 2);
});
