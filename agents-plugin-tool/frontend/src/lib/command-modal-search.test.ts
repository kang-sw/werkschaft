import test, { type TestContext } from "node:test";
import assert from "node:assert/strict";
import { setImmediate as turn } from "node:timers/promises";
import { deferred, jsonResp, setupModalHarness } from "./command-modal-helpers.test.ts";
import type { UcmdCardRenderer } from "./command-modal-render.ts";
import { boardRowIdentity, type BoardIndexRow, type BoardPaletteBridge, type BoardSearchHit } from "./command-modal-adapters.ts";

function setup(t: TestContext, local: BoardIndexRow[] = [], observer?: unknown) {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const requests: Array<{ url: string; signal: AbortSignal; gate: ReturnType<typeof deferred<Response>> }> = [];
  const urls: string[] = [];
  const picks: Array<{ row: BoardIndexRow; origin: string; open: boolean }> = [];
  const landing = deferred<void>();
  let cancelled = 0;
  const env = setupModalHarness({
    fetchImpl: async (url, init) => {
      urls.push(url);
      if (url.includes("/board/search?")) {
        const gate = deferred<Response>();
        requests.push({ url, signal: init!.signal!, gate });
        return gate.promise; // Deliberately ignores abort, exercising the generation guard.
      }
      if (url.endsWith("/mini-chat")) return jsonResp({ lead_reply_id: "lead-a", active: false, running: false });
      return jsonResp({}, 404);
    },
  });
  const bridge: BoardPaletteBridge = {
    rows: () => local,
    pick: (row, opts) => {
      picks.push({ row, origin: opts.origin, open: env.api.isOpen() });
      return landing.promise;
    },
    cancelNavigation: () => { cancelled++; },
  };
  const renderer: UcmdCardRenderer = {
    renderCard(item, opts) {
      const el = env.doc.createElement("button");
      el.textContent = String(item.title ?? "");
      el.addEventListener("click", ev => opts?.onActivate?.({ ...item, id: "card", line: "" }, ev as Event));
      return { el: el as unknown as HTMLElement };
    },
  };
  if (observer) env.win.IntersectionObserver = observer;
  env.win.WsUcmdCard = renderer;
  env.win.WsBoardPaletteBridge = bridge;
  env.api.open();
  t.after(() => { env.api.close(); landing.resolve(); });
  const all = () => env.doc.body.querySelectorAll("*");
  const rows = () => all().filter(n => n.dataset.cqKey);
  const notice = () => all().find(n => n.classList.contains("cq-notice") && !n.hidden);
  const run = (text: string) => {
    env.typeText(text);
    t.mock.timers.tick(text.startsWith("@") || text.startsWith(":") ? 70 : 180);
    t.mock.timers.tick(1);
    t.mock.timers.tick(110);
  };
  const respond = async (index: number, results: BoardSearchHit[], complete = true) => {
    requests[index]!.gate.resolve(jsonResp({ revision: index + 1, complete, results }));
    // Response.json and its consumers complete as microtasks before this event-loop barrier.
    await turn();
  };
  return { ...env, requests, urls, picks, landing, rows, notice, run, respond, cancelled: () => cancelled };
}
const hit = (n = 1, extra: Partial<BoardSearchHit> = {}): BoardSearchHit => ({
  kind: "board-entry", topic: "cold", entry: `e${n}`, title: `needle ${n}`, hint: "closed history",
  at: 0, score: 1000 - n, ...extra,
});
for (const [input, mode, query] of [["needle", "quick", "needle"], ["@검색", "board", "검색"], [":e7657", "jump", "e7657"]]) {
  test(`${mode} uses the debounced JSON route and never hydrates on open or search`, async t => {
    const env = setup(t);
    assert.equal(env.requests.length, 0);
    env.typeText(input!);
    t.mock.timers.tick(mode === "quick" ? 179 : 69);
    assert.equal(env.requests.length, 0);
    t.mock.timers.tick(1);
    t.mock.timers.tick(1);
    t.mock.timers.tick(108);
    assert.equal(env.requests.length, 0);
    t.mock.timers.tick(2);
    assert.equal(env.requests.length, 1);
    const url = new URL(env.requests[0]!.url, "http://test");
    assert.equal(url.pathname, "/s/lead-a/board/search");
    assert.equal(url.searchParams.get("mode"), mode);
    assert.equal(url.searchParams.get("q"), query);
    await env.respond(0, [hit(7657, { title: "deep body 검색", entryKind: "reply", visibleAfter: 900 })]);
    assert(env.rows().length > 0);
    assert.equal(env.urls.filter(u => /\/board\/topics|\/topic\?/.test(u)).length, 0);
  });
}

test("superseded, closed and switched responses cannot publish, including delayed JSON bodies", async t => {
  const env = setup(t);
  env.run("@old");
  const body = deferred<unknown>();
  env.requests[0]!.gate.resolve({ ok: true, json: () => body.promise } as Response);
  await turn();
  env.run("@current");
  assert(env.requests[0]!.signal.aborted);
  await env.respond(1, [hit(2, { title: "current" })]);
  const keys = env.rows().map(r => r.dataset.cqKey);
  body.resolve({ revision: 1, complete: true, results: [hit(1, { title: "old" })] });
  await turn();
  assert.deepEqual(env.rows().map(r => r.dataset.cqKey), keys);
  env.run("@closing");
  env.api.close();
  assert(env.requests[2]!.signal.aborted);
  await env.respond(2, [hit()]);
  assert.equal(env.rows().length, 0);
  env.api.open();
  env.run("@switching");
  const req = env.requests.at(-1)!;
  env.doc.dispatchEvent({ type: "ws-shell-select" });
  assert(req.signal.aborted, "selection cancels before the shown route changes");
  await env.respond(env.requests.length - 1, [hit(99)]);
  env.setLead("lead-b");
  env.doc.dispatchEvent({ type: "ws-shell-route" });
  assert.equal(env.api.activeLeadRid(), "lead-b");
  env.run("@new lead");
  assert(env.requests.at(-1)!.url.startsWith("/s/lead-b/"));
  await env.respond(env.requests.length - 1, [hit(100)]);
  assert(env.rows().every(r => !r.dataset.cqKey?.endsWith("\ne99")));
  assert(env.cancelled() > 0);
});

for (const input of ["needle", "@needle", ":e"]) {
  test(`${input} retains rows and selected identity on incomplete retry`, async t => {
    const env = setup(t);
    env.run(input);
    await env.respond(0, [hit(1), hit(2)]);
    env.pressKey("ArrowDown");
    const selected = env.rows().find(r => r.classList.contains("is-sel"))!.dataset.cqKey;
    // The notice becomes the retry affordance; the same open query retains its prior results.
    env.typeText(input);
    env.pressKey("ArrowDown");
    t.mock.timers.tick(110);
    await env.respond(1, [], false);
    assert.equal(env.rows().length, 2);
    assert.equal(env.notice()?.textContent, "js.cq.board.updated");
    assert.equal(env.rows().find(r => r.classList.contains("is-sel"))?.dataset.cqKey, selected);
    env.notice()!.click();
    t.mock.timers.tick(110);
    await env.respond(2, [hit(3, { score: 2000 }), hit(1), hit(2)]);
    assert.equal(env.rows().find(r => r.classList.contains("is-sel"))?.dataset.cqKey, selected);
    env.pressKey("Enter");
    assert.equal(env.picks[0]?.row.entry, "e1");
  });
}

for (const input of ["needle", "@needle", ":e"]) {
  test(`${input} keyboard reaches results beyond every former cap and preserves the async pick after close`, async t => {
    const env = setup(t);
    env.run(input);
    await env.respond(0, Array.from({ length: 85 }, (_, n) => hit(n + 1)));
    assert(env.rows().length < 85, "rendering remains windowed");
    if (input === "needle") {
      const more = env.doc.body.querySelectorAll("*").find(n => n.classList.contains("cq-qstrip-more"))!;
      more.click();
      env.pressKey("ArrowDown");
      env.pressKey("Enter");
      assert.equal(env.picks[0]?.row.entry, "e5", "first arrow enters the displayed quick page");
    } else {
      for (let n = 0; n < 9; n++) env.pressKey("PageDown");
      env.pressKey("Enter");
      assert.equal(env.picks[0]?.row.entry, "e85");
    }
    assert.equal(env.picks[0]?.origin, "keyboard");
    assert.equal(env.picks[0]?.open, false, "focus restoration precedes async navigation");
    const before = env.cancelled();
    env.api.close();
    assert.equal(env.cancelled(), before, "closing does not cancel selected navigation");
    env.landing.resolve();
    await turn();
    assert.equal(env.picks.length, 1);
  });
}

test("quick arrows can traverse all matches beyond the compact strip", async t => {
  const env = setup(t);
  env.run("needle");
  await env.respond(0, Array.from({ length: 85 }, (_, n) => hit(n + 1)));
  for (let n = 0; n < 85; n++) env.pressKey("ArrowDown");
  env.pressKey("Enter");
  assert.equal(env.picks[0]?.row.entry, "e85");
});

test("pending prefix Enter selects the eventual settled item, with keyboard origin and its seek anchor", async t => {
  const env = setup(t);
  env.run(":900");
  env.pressKey("Enter");
  assert.equal(env.picks.length, 0);
  const target = hit(7657, { kind: "board-item", id: "900", settled: true, visibleAfter: 800 });
  await env.respond(0, [target]);
  assert.deepEqual(env.picks[0], { row: target, origin: "keyboard", open: false });
});

for (const input of ["needle", "@needle"]) {
  test(`${input} pointer pick preserves exact historical identity and click origin`, async t => {
    const env = setup(t);
    env.run(input);
    const target = hit(7657, { panel: "p12", entryKind: "panel" });
    await env.respond(0, [target]);
    env.rows()[0]!.dispatchEvent({ type: "click", detail: 1 });
    assert.deepEqual(env.picks[0], { row: target, origin: "click", open: false });
    assert.equal(env.api.isOpen(), false);
  });
}

test("plain Enter sends chat even when daemon quick matches exist", async t => {
  const env = setup(t);
  env.run("needle");
  await env.respond(0, [hit()]);
  env.pressKey("Enter");
  await turn();
  assert.equal(env.picks.length, 0);
  assert(env.urls.some(u => u.endsWith("/mini-chat/ensure")));
});

for (const prefix of ["?", ">", "#", "/", '"', "!"]) {
  test(`prefix ${prefix} stays independent and cancels board search`, async t => {
    const env = setup(t);
    env.run("@needle");
    env.typeText(prefix + "needle");
    assert(env.requests[0]!.signal.aborted);
    t.mock.timers.tick(180);
    t.mock.timers.tick(1);
    t.mock.timers.tick(110);
    await turn();
    await env.respond(0, [hit()]);
    assert.equal(env.requests.length, 1);
    assert(env.rows().every(r => !r.dataset.cqKey?.startsWith("board-")));
  });
}

for (const input of ["needle", "@needle"]) {
  test(`${input} merges private drafts with daemon hits before rendering and preserves local navigation identity`, async t => {
    const draft: BoardIndexRow = { kind: "board-answer", topic: "cold", id: "7", entry: "e10", title: "needle private draft", at: 20 };
    const env = setup(t, [draft, { kind: "board-entry", topic: "cold", entry: "e11", title: "needle private note" }]);
    env.run(input);
    assert.equal(env.rows().length, 2, "drafts render while the daemon is pending");
    env.pressKey("ArrowDown");
    const selected = env.rows().find(r => r.classList.contains("is-sel"))!.dataset.cqKey;
    await env.respond(0, [
      hit(50, { kind: "board-topic", title: "needle daemon topic", score: 1 }),
      hit(9, { kind: "board-answer", id: "7", title: "needle persisted answer", score: 1 }),
    ]);
    assert.equal(env.rows().length, 3, "the draft and persisted answer share one identity");
    assert.equal(env.rows().find(r => r.classList.contains("is-sel"))?.dataset.cqKey, selected,
      "daemon insertion preserves selection identity rather than its old index");
    assert(env.rows().some(r => r.textContent.endsWith("needle private draft")));
    assert(!env.rows().some(r => r.textContent.endsWith("needle persisted answer")));
    assert(env.requests.every(r => !r.url.includes("private")), "draft text is never uploaded as search candidates");
    env.pressKey("Enter");
    assert.equal(env.picks[0]?.row.entry, "e11", "the selected private note keeps its exact local anchor");
  });
}

test("synthetic keyboard click carries keyboard origin on an undated settled answer", async t => {
  const env = setup(t);
  env.run("@needle");
  const { entry: _entry, ...target } = hit(1, { kind: "board-answer", id: "7", settled: true });
  await env.respond(0, [target]);
  env.rows()[0]!.click();
  assert.deepEqual(env.picks[0], { row: target, origin: "keyboard", open: false });
  const before = env.cancelled();
  env.doc.dispatchEvent({ type: "ws-shell-select" });
  assert.equal(env.cancelled(), before + 1, "a closed modal still cancels navigation when its session is left");
});

test("close cancels a not-yet-issued query and a silent DOM session change rebinds before publication", async t => {
  const env = setup(t);
  env.typeText("@needle");
  env.api.close();
  t.mock.timers.tick(1000);
  assert.equal(env.requests.length, 0);
  env.api.open();
  env.run("@needle");
  env.setLead("lead-b");
  await env.respond(0, [hit()]);
  assert.equal(env.api.activeLeadRid(), "lead-b");
  assert.equal(env.rows().length, 0, "a response cannot display the previous lead's hits");
});

for (const input of ["needle", "@needle"]) {
  for (const targetIndex of [0, 1, 2, 3]) {
    test(`${input} preserves duplicate private body target ${targetIndex}`, async t => {
      const rows: BoardIndexRow[] = [
        { kind: "board-body", topic: "cold", panel: "same", title: "needle" },
        { kind: "board-body", topic: "cold", panel: "other", title: "needle" },
        { kind: "board-body", topic: "cold", title: "needle" },
        { kind: "board-body", topic: "cold", entry: "same", title: "needle" },
      ];
      const env = setup(t, rows);
      env.run(input);
      await env.respond(0, []);
      assert.equal(env.rows().length, 4);
      assert.equal(new Set(env.rows().map(r => r.dataset.cqKey)).size, 4);
      const target = rows[targetIndex]!;
      const key = boardRowIdentity(target);
      const row = env.rows().find(r => r.dataset.cqKey === key);
      assert(row, key);
      row.dispatchEvent({ type: "click", detail: 1 });
      assert.deepEqual(env.picks[0], { row: target, origin: "click", open: false });
    });
  }
}

for (const returnToStart of [false, true]) {
  test(`scroll observer reaches later results and returns: ${returnToStart}`, async t => {
    let current: FakeObserver;
    class FakeObserver {
      targets: Element[] = [];
      readonly callback: IntersectionObserverCallback;
      constructor(callback: IntersectionObserverCallback) { this.callback = callback; current = this; }
      observe(target: Element) { this.targets.push(target); }
      disconnect() { this.targets = []; }
      scroll(top: number) {
        assert.equal(this.targets.length, 2);
        this.callback([{
          target: this.targets[0]!, isIntersecting: true,
          rootBounds: { top: 0, height: 800 },
          boundingClientRect: { bottom: top },
        } as IntersectionObserverEntry], this as unknown as IntersectionObserver);
      }
    }
    const env = setup(t, [], FakeObserver);
    env.run("@needle");
    await env.respond(0, Array.from({ length: 85 }, (_, n) => hit(n + 1)));
    assert.equal(env.rows().length, 60);
    assert(!env.rows().some(r => r.dataset.cqKey === boardRowIdentity(hit(85))));
    current!.scroll(-4000);
    assert(env.rows().some(r => r.dataset.cqKey === boardRowIdentity(hit(85))));
    if (returnToStart) {
      current!.scroll(4000);
      assert(env.rows().some(r => r.dataset.cqKey === boardRowIdentity(hit(1))));
    }
    const target = hit(returnToStart ? 1 : 85);
    const row = env.rows().find(r => r.dataset.cqKey === boardRowIdentity(target));
    assert(row);
    row.dispatchEvent({ type: "click", detail: 1 });
    assert.deepEqual(env.picks[0], { row: target, origin: "click", open: false });
  });
}
