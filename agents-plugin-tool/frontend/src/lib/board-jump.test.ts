import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";

// dashboard-frames.js ships as ordered fragments (pages.go dashboardScriptFiles);
// their "" concatenation is the logical source the tests below slice.
function framesSource(): string {
  return ["dashboard-frames.js", "dashboard-frames-nav.js", "dashboard-frames-remount.js"]
    .map(f => readFileSync(new URL(`../../../internal/wsdashboard/assets/${f}`, import.meta.url), "utf8"))
    .join("");
}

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
  const text = framesSource();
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
  const text = framesSource();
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
  const text = framesSource();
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
    const text = framesSource();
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

function viewSource(): string {
  return ["stream-view.js", "stream-view-owner.js"]
    .map(f => readFileSync(new URL(`../../../internal/wswhiteboard/assets/${f}`, import.meta.url), "utf8"))
    .join("");
}

function galleryJumpFixture() {
  const calls: unknown[] = [];
  const noop = () => {};
  const pane = {
    wbScrollOwner: true, classList: { contains: (name: string) => name === "gal-pbody" },
    style: {}, addEventListener: noop, scrollTop: 0, clientHeight: 100, scrollHeight: 400,
    getBoundingClientRect: () => ({ top: 10 }),
    scrollTo: ({ top }: { top: number }) => calls.push(top),
  };
  const item = { parentElement: pane, isConnected: true, getBoundingClientRect: () => ({ top: 80 - pane.scrollTop, height: 20 }) };
  const win = {
    document: {}, innerHeight: 800, getComputedStyle: () => ({}),
    addEventListener: noop, setTimeout: noop, clearTimeout: noop,
    requestAnimationFrame: noop, cancelAnimationFrame: noop,
    WsPanelFreeze: { clearSavedOffset: (el: unknown) => calls.push(el) },
  };
  const kit = runInNewContext(viewSource() + "\nviewKit(win)", { win });
  return { kit, pane, item, calls };
}

test("jump and place clear the resolved pane's saved offset once before landing", () => {
  const { kit, pane, item, calls } = galleryJumpFixture();
  kit.jump(item, { top: 0 });
  kit.place(item, { offset: 20 });
  assert.deepEqual(calls, [pane, 0, pane, 50]);
});

test("only instant gallery jumps correct a reset with unchanged target geometry", () => {
  for (const behavior of ["instant", "smooth"]) {
    const { kit, pane, item, calls } = galleryJumpFixture();
    // scrollTo records the destination but leaves scrollTop at zero, as
    // after a skip reset or before the first smooth scroll frame.
    const follow = kit.jump(item, { centerVisible: true, behavior });
    follow.apply();
    assert.deepEqual(calls, behavior === "instant" ? [pane, 30, 30] : [pane, 30]);
  }
});

for (const optionalHelpers of [false, true]) {
  test(`stub hydration lands the clicked item with optional helpers ${optionalHelpers ? "present" : "absent"}`, async () => {
    const frames = framesSource();
    const boardJump = frames.slice(frames.indexOf("  function boardJump("), frames.indexOf("  function captureBoardHistory("));
    const navigation = ["stream-navigation.js", "stream-navigation-init.js"]
      .map(f => readFileSync(new URL(`../../../internal/wswhiteboard/assets/${f}`, import.meta.url), "utf8"))
      .join("");
    const view = viewSource();
    // Execute shipped navigate -> jump -> land, with geometry/services supplied
    // by this stub. Replacing these functions with forwarding mocks would miss
    // the card-vs-item regression this test is meant to detect.
    function extract(text: string, name: string, indent: string) {
      const start = text.indexOf(`${indent}function ${name}(`);
      assert.ok(start >= 0, name);
      return text.slice(start, text.indexOf(`\n${indent}}`, start) + indent.length + 2);
    }
    const card = { id: "topic-aa", querySelector: () => null, closest: () => null };
    const item = { id: "item-9", tagName: "DIV", parentNode: null,
      classList: { contains: () => false }, closest: (selector: string) => selector === '.topic' ? card : null,
      matches: () => false, getBoundingClientRect: () => ({ top: 540, height: 30, bottom: 570 }) };
    const col = { id: "bcol", scrollTop: 300, clientTop: 0, clientHeight: 800, scrollHeight: 4000,
      getBoundingClientRect: () => ({ top: 20, bottom: 820 }) };
    let hydrated = false, waits = 0, reclaimed = 0;
    let release!: (n: number) => void;
    const gate = new Promise<number>(resolve => { release = resolve; });
    const landed: unknown[] = [], selected: unknown[] = [];
    const viewport = viewportStub();
    const anchor = { owner: () => card, select: (n: unknown) => { selected.push(n); }, free: () => true,
      land: (n: unknown) => { landed.push(n); return true; } };
    const history = { loadTarget: () => null };
    const context = {
      window: { wbHistory: history, WsBoardAnchor: anchor },
      win: { WsBoardAnchor: anchor }, doc: { body: { classList: { contains: () => false } } },
      document: { getElementById: () => null },
      grid: false, $: () => hydrated ? item : null, boardBoxes: () => [{}], inBoard: () => true,
      BoardViewport: viewport.BoardViewport, boardQ: () => [],
      boardStubWait: (attempt: {stubPending?: number}) => {
        waits++; attempt.stubPending = 1; return gate;
      },
      sessions: new Map(), scrollerOf: () => col, viewport: () => ({top:20,bottom:820}),
      keep: () => ({}), getComputedStyle: () => ({position:'static'}),
      ...(optionalHelpers ? { virtualHydrateForTarget: () => {}, virtualHydrateLazyTopics: () => false,
        virtualReclaim: () => { reclaimed++; } } : {}),
    };
    runInNewContext(boardJump + '\n' +
      ['resolveTarget', 'navigate'].map(n => extract(navigation,n,'  ')).join('\n') + '\n' +
      ['centeredTop', 'jump'].map(n => extract(view,n,'    ')).join('\n') +
      ';var kit={jump:jump};window.wbHistory.navigate=navigate;boardJump("item-9");', context);
    assert.equal(waits,1,'missing item waits for stub hydration');
    assert.deepEqual(landed,[],'no card-top fallback while stub is pending');
    hydrated = true; release(1);
    for (let i=0;i<10;i++) await Promise.resolve();
    assert.deepEqual(selected,[card],'navigation selects owning card');
    assert.deepEqual(landed,[item],'shipped jump hands exact item to anchor.land');
    assert.equal(reclaimed,optionalHelpers ? 1 : 0,'typeof-guarded reclaim after async retry');
    assert.deepEqual(viewport.commits,viewport.tokens,'both attempts commit their own batch');
    assert.equal(viewport.tokens.length,2);
  });
}
