import test from "node:test";
import assert from "node:assert/strict";
import { applyReportVariant, copyReportText, mountReport } from "./insights-report-runtime.ts";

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


test("variant messages require an embedded report and its parent sender", () => {
  for (const embedded of [false, true]) {
    const node = { hidden: false };
    let receive: (event: MessageEvent<unknown>) => void = () => assert.fail("listener absent");
    const doc = {
      body: { dataset: {} },
      querySelector: () => null,
      querySelectorAll: (selector: string) => selector === '[data-variant="full-only"]' ? [node] : [],
    } as unknown as Document;
    const parent = {} as Window;
    const win = {
      parent,
      addEventListener: (_: string, listener: typeof receive) => { receive = listener; },
    } as unknown as Window;
    if (!embedded) Object.assign(win, { parent: win });
    mountReport(doc, win);
    const send = (source: Window) => receive({
      source, data: { type: "insights-variant", variant: "shareable" },
    } as MessageEvent<unknown>);
    send({} as Window);
    assert.equal(node.hidden, false, "unrelated sender ignored");
    send(win.parent);
    assert.equal(node.hidden, embedded, "standalone ignores even self; embedded accepts parent");
    if (embedded) {
      receive({ source: win.parent, data: { type: "insights-variant", variant: "full" } } as MessageEvent<unknown>);
      assert.equal(node.hidden, false);
    }
  }
});
