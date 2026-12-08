import test from "node:test";
import assert from "node:assert/strict";
import type { UcmdCardRenderer } from "./command-modal-render.ts";
import type { UcmdItem } from "./command-modal-adapters.ts";
import { setupModalHarness, jsonResp, setupDeferredResetEnv } from "./command-modal-helpers.test.ts";

function setup() {
  const env = setupModalHarness({ fetchImpl: async () => jsonResp({}, 404) });
  env.api.open();
  return env;
}

test("hybrid typing coalesces, composition gates, arrows flush and unchanged matches retain nodes", t => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const env = setup();
  // Inspect all created children to count writes without depending on result text.
  let writes = 0;
  for (const node of env.doc.body.querySelectorAll("*")) {
    const original = node.replaceChildren.bind(node);
    node.replaceChildren = (...children) => { writes++; original(...children); };
  }
  for (const text of ["s", "se", "set", "settings"]) env.typeText(text);
  assert.equal(writes, 0);
  t.mock.timers.tick(180);
  t.mock.timers.tick(1);
  assert(writes > 0);
  writes = 0;
  let lowerCalls = 0;
  const originalLower = String.prototype.toLocaleLowerCase;
  const lowerSpy = t.mock.method(String.prototype, "toLocaleLowerCase", function(this: string) {
    lowerCalls++;
    return originalLower.call(this);
  });
  env.typeText("settings");
  t.mock.timers.tick(181);
  t.mock.timers.tick(1);
  assert.equal(writes, 0);
  assert(lowerCalls <= 2, "warm search normalizes only the query, reusing candidate fields");
  lowerSpy.mock.restore();
  env.getInput().dispatchEvent({ type: "compositionstart" });
  env.typeText("theme");
  t.mock.timers.tick(1000);
  assert.equal(writes, 0);
  env.getInput().dispatchEvent({ type: "compositionend" });
  t.mock.timers.tick(181);
  t.mock.timers.tick(1);
  assert(writes > 0);
  writes = 0;
  env.typeText("settings");
  env.pressKey("ArrowDown");
  assert(writes > 0, "arrow flushes pending search before selection");
  writes = 0;
  env.typeText("cancel on close");
  env.api.close();
  const closedWrites = writes;
  t.mock.timers.tick(1000);
  assert.equal(writes, closedWrites, "no search writes after close cleanup");
});

test("draft writes debounce and flush on close, pagehide and submit; closing cancels search", t => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const env = setup();
  env.typeText("draft one");
  env.typeText("draft two");
  assert.equal(env.storageMap.size, 0);
  env.api.close();
  assert([...env.storageMap.values()].some(v => v.includes("draft two")));
  const before = JSON.stringify([...env.storageMap]);
  t.mock.timers.tick(1000);
  assert.equal(JSON.stringify([...env.storageMap]), before);
  env.api.open();
  env.typeText("debounced draft");
  t.mock.timers.tick(249);
  assert(![...env.storageMap.values()].some(v => v.includes("debounced draft")));
  t.mock.timers.tick(1);
  assert([...env.storageMap.values()].some(v => v.includes("debounced draft")));
  env.typeText("pagehide draft");
  env.doc.documentElement.dispatchEvent({ type: "pagehide" });
  assert([...env.storageMap.values()].some(v => v.includes("pagehide draft")));
  env.typeText("submit draft");
  env.submitInput();
  assert([...env.storageMap.values()].some(v => v.includes("submit draft")));
  env.api.close();
});


for (const submit of ["key", "composer"] as const) {
  test(`prefix ${submit} activation flushes current query and never invokes stale action`, t => {
    t.mock.timers.enable({ apis: ["setTimeout"] });
    const env = setup();
    let themes = 0;
    env.win.WsShellHost = { toggleTheme: () => { themes++; } };
    env.typeText(">theme");
    env.pressKey("ArrowDown");
    env.typeText(">zzzznomatch");
    if (submit === "key") env.pressKey("Enter");
    else env.submitInput();
    assert.equal(themes, 0);
    assert.equal(env.api.isOpen(), true, "stale action must not close modal");
    env.typeText(">theme");
    if (submit === "key") env.pressKey("Enter");
    else env.submitInput();
    assert.equal(themes, 1, "current matching action activates without waiting");
    assert.equal(env.api.isOpen(), false);
  });
}

for (const ok of [true, false]) {
  test(`typing during reset is ${ok ? "discarded on success" : "retained on failure"}`, async t => {
    t.mock.timers.enable({ apis: ["setTimeout"] });
    const { env, gate } = setupDeferredResetEnv({ miniReplyId: "mini-1" });
    const settle = async () => { for (let i = 0; i < 20; i++) await Promise.resolve(); };
    env.api.open();
    await settle();
    env.getResetBtn().click();
    env.typeText("typing during reset");
    gate.reset().resolve(jsonResp(ok
      ? { lead_reply_id: "lead-a", mini_reply_id: "", active: false, running: false }
      : { error: "reset failed" }, ok ? 200 : 500));
    await settle();
    assert.equal(env.getInput().value, ok ? "" : "typing during reset");
    t.mock.timers.tick(1000);
    assert.equal(env.storageMap.get("ws.command_modal.draft.lead-a"), ok ? undefined : "typing during reset");
    env.api.close();
    assert.equal(env.storageMap.get("ws.command_modal.draft.lead-a"), ok ? undefined : "typing during reset");
    env.api.open();
    assert.equal(env.getInput().value, ok ? "" : "typing during reset");
    env.api.close();
  });
}


function captureCards(env: ReturnType<typeof setup>) {
  const cards: Array<{ item: Record<string, unknown>; opts: Parameters<UcmdCardRenderer["renderCard"]>[1] }> = [];
  const renderer: UcmdCardRenderer = {
    renderCard(item, opts) {
      cards.push({ item, opts });
      return { el: env.doc.createElement("button") as unknown as HTMLElement };
    },
  };
  env.win.WsUcmdCard = renderer;
  return cards;
}

test("retained hybrid pointer card reconciles its identity with the current query", t => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const env = setup();
  const cards = captureCards(env);
  let themes = 0;
  env.win.WsShellHost = { toggleTheme: () => { themes++; } };
  env.typeText("theme");
  env.pressKey("ArrowDown");
  const retained = cards.findLast(c => c.item.title === "js.cq.action.theme")!;
  assert(retained);
  env.typeText("#needle");
  retained.opts?.onActivate?.({} as UcmdItem);
  assert.equal(themes, 0, "pending remote prefix cannot activate a retained hybrid card");
  env.typeText("zzzznomatch");
  retained.opts?.onActivate?.({} as UcmdItem);
  retained.opts?.onAction?.("go", {} as UcmdItem);
  assert.equal(themes, 0);
  assert.equal(env.api.isOpen(), true);
  env.typeText("theme");
  env.pressKey("ArrowDown");
  const current = cards.findLast(c => c.item.title === "js.cq.action.theme")!;
  current.opts?.onActivate?.({} as UcmdItem);
  assert.equal(themes, 1, "current quick card still activates");
});

for (const action of ["activate", "run", "ask", "edit"]) {
  test(`retained command pointer ${action} cannot bypass current-query reconciliation`, t => {
    t.mock.timers.enable({ apis: ["setTimeout"] });
    const env = setup();
    const cards = captureCards(env);
    const command = { id: "deploy", label: "Deploy", line: "deploy" };
    const invoked: string[] = [];
    env.win.WsUcmdBridge = {
      list: () => [command],
      run: () => invoked.push("run"),
      ask: () => invoked.push("ask"),
      edit: () => invoked.push("edit"),
    };
    env.api.open();
    env.typeText(">deploy");
    env.pressKey("ArrowDown");
    const retained = cards.findLast(c => c.item.code === "deploy")!;
    assert(retained);
    env.typeText(">zzzznomatch");
    const click = (card: typeof retained) => action === "activate"
      ? card.opts?.onActivate?.(command)
      : card.opts?.onAction?.(action, command);
    click(retained);
    assert.deepEqual(invoked, []);
    assert.equal(env.api.isOpen(), true);
    env.typeText(">deploy");
    env.pressKey("ArrowDown");
    click(cards.findLast(c => c.item.code === "deploy")!);
    assert.deepEqual(invoked, [action === "activate" ? "run" : action]);
    assert.equal(env.api.isOpen(), false);
  });
}
