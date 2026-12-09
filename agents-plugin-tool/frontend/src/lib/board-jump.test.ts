import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";

test("board jump loads successive closed pages and retries the quiet target", async () => {
  const text = readFileSync(new URL("../../../internal/wsdashboard/assets/dashboard-frames.js", import.meta.url), "utf8");
  const source = text.slice(text.indexOf("  function boardJump("), text.indexOf("  function captureBoardHistory("));
  let pages = 0, navigated = 0;
  const target = { id: "e9", tagName: "DIV", parentNode: null,
    closest: () => null, classList: { contains: () => false } };
  const options: unknown[] = [];
  const context = {
    window: { wbHistory: { loadTarget: (_b: unknown, _id: string, _u: unknown, _f: boolean, opts: unknown) => {
      options.push(opts); return pages === 2 ? target : null;
    }, navigate: () => { navigated++; } } },
    doc: { body: { classList: { contains: () => false } } },
    grid: false, $: () => null, boardBoxes: () => [{}],
    boardQ: () => pages < 2 ? [{ disabled: false }] : [],
    loadClosed: async () => { pages++; return true; },
    inBoard: () => true,
  };
  runInNewContext(source + '; boardJump("e9", {quiet:true});', context);
  for (let i = 0; i < 10; i++) await Promise.resolve();
  assert.equal(pages, 2);
  assert.equal(navigated, 0, "history loader owns navigation");
  assert(options.every(o => (o as {quiet: boolean}).quiet));
});

test("unknown board targets stop after closed loading fails", async () => {
  const text = readFileSync(new URL("../../../internal/wsdashboard/assets/dashboard-frames.js", import.meta.url), "utf8");
  const source = text.slice(text.indexOf("  function boardJump("), text.indexOf("  function captureBoardHistory("));
  let attempts = 0;
  runInNewContext(source + '; boardJump("e9", {quiet:true});', {
    window: {}, doc: {body: {classList: {contains: () => false}}}, grid: false,
    $: () => null, boardQ: () => [{disabled: false}],
    loadClosed: async () => { attempts++; return false; },
  });
  for (let i = 0; i < 10; i++) await Promise.resolve();
  assert.equal(attempts, 1);
});
