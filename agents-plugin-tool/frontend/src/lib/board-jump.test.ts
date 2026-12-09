import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";

// boardJump keeps its destination mounted through a BoardViewport batch:
// beginUpdate("board-jump") before the jump and commitUpdate in a finally,
// so every exit -- success, a retry return, or an aborted jump -- commits
// the very batch it opened. The stub records reasons and tokens so the
// sandboxes can assert that balance.
function viewportStub() {
  const reasons: unknown[] = [];
  const tokens: { id: number; reason: unknown }[] = [];
  const commits: unknown[] = [];
  return {
    reasons, tokens, commits,
    BoardViewport: {
      beginUpdate(reason: unknown) {
        const token = { id: tokens.length + 1, reason };
        reasons.push(reason);
        tokens.push(token);
        return token;
      },
      commitUpdate(token: unknown) { commits.push(token); },
    },
  };
}

test("board jump loads successive closed pages and retries the quiet target", async () => {
  const text = readFileSync(new URL("../../../internal/wsdashboard/assets/dashboard-frames.js", import.meta.url), "utf8");
  const source = text.slice(text.indexOf("  function boardJump("), text.indexOf("  function captureBoardHistory("));
  let pages = 0, navigated = 0;
  const target = { id: "e9", tagName: "DIV", parentNode: null,
    closest: () => null, classList: { contains: () => false } };
  const options: unknown[] = [];
  const viewport = viewportStub();
  const context = {
    window: { wbHistory: { loadTarget: (_b: unknown, _id: string, _u: unknown, _f: boolean, opts: unknown) => {
      options.push(opts); return pages === 2 ? target : null;
    }, navigate: () => { navigated++; } } },
    doc: { body: { classList: { contains: () => false } } },
    grid: false, $: () => null, boardBoxes: () => [{}],
    boardQ: () => pages < 2 ? [{ disabled: false }] : [],
    loadClosed: async () => { pages++; return true; },
    inBoard: () => true,
    BoardViewport: viewport.BoardViewport,
  };
  runInNewContext(source + '; boardJump("e9", {quiet:true});', context);
  for (let i = 0; i < 10; i++) await Promise.resolve();
  assert.equal(pages, 2);
  assert.equal(navigated, 0, "history loader owns navigation");
  assert(options.every(o => (o as {quiet: boolean}).quiet));
  // One batch per attempt -- the initial jump plus two closed-page retries --
  // each committed with its own token by the finally.
  assert.deepEqual(viewport.reasons, ["board-jump", "board-jump", "board-jump"]);
  assert.equal(viewport.commits.length, viewport.tokens.length, "every beginUpdate commits exactly once");
  assert.deepEqual(viewport.commits, viewport.tokens, "commitUpdate receives its own beginUpdate batch");
});

test("unknown board targets stop after closed loading fails", async () => {
  const text = readFileSync(new URL("../../../internal/wsdashboard/assets/dashboard-frames.js", import.meta.url), "utf8");
  const source = text.slice(text.indexOf("  function boardJump("), text.indexOf("  function captureBoardHistory("));
  let attempts = 0;
  const viewport = viewportStub();
  runInNewContext(source + '; boardJump("e9", {quiet:true});', {
    window: {}, doc: {body: {classList: {contains: () => false}}}, grid: false,
    $: () => null, boardQ: () => [{disabled: false}],
    loadClosed: async () => { attempts++; return false; },
    BoardViewport: viewport.BoardViewport,
  });
  for (let i = 0; i < 10; i++) await Promise.resolve();
  assert.equal(attempts, 1);
  // The aborted jump still balances: the early return runs the finally,
  // committing the batch the failed attempt opened.
  assert.deepEqual(viewport.reasons, ["board-jump"]);
  assert.equal(viewport.commits.length, viewport.tokens.length, "every beginUpdate commits exactly once");
  assert.deepEqual(viewport.commits, viewport.tokens, "commitUpdate receives its own beginUpdate batch");
});
test("missing anchors stop at ten archive pages", async () => {
  const text = readFileSync(new URL("../../../internal/wsdashboard/assets/dashboard-frames.js", import.meta.url), "utf8");
  const source = text.slice(text.indexOf("  function boardJump("), text.indexOf("  function captureBoardHistory("));
  let pages = 0;
  runInNewContext(source + '; boardJump("e999");', {
    window: {}, doc: { body: { classList: { contains: () => false } } }, grid: false,
    $: () => null, boardQ: () => [{ disabled: false }],
    loadClosed: async () => { pages++; return true; }, BoardViewport: viewportStub().BoardViewport,
  });
  for (let i = 0; i < 40; i++) await Promise.resolve();
  assert.equal(pages, 10);
});

for (const cancel of ['boardJump("topic-aa")', 'cancelBoardJump()']) {
  test(`pending jump is cancelled by ${cancel}`, async () => {
    const text = readFileSync(new URL("../../../internal/wsdashboard/assets/dashboard-frames.js", import.meta.url), "utf8");
    const source = text.slice(text.indexOf("  function boardJump("), text.indexOf("  function captureBoardHistory("));
    let finish!: (value: boolean) => void;
    let pages = 0;
    let signal: AbortSignal | undefined;
    const context = {
      AbortController, window: {}, doc: { body: { classList: { contains: () => false } } }, grid: false,
      $: () => null, boardQ: () => [{ disabled: false }],
      loadClosed: (_btn: unknown, attempt: {controller: AbortController}) => {
        pages++; signal = attempt.controller.signal;
        return new Promise<boolean>(resolve => { finish = resolve; });
      }, BoardViewport: viewportStub().BoardViewport,
    };
    runInNewContext(source + '; boardJump("e999"); ' + cancel, context);
    assert.equal(signal?.aborted, true);
    finish(true);
    for (let i = 0; i < 10; i++) await Promise.resolve();
    assert.equal(pages, 1, "stale result must not retry or navigate");
  });
}
