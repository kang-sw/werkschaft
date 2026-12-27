import assert from "node:assert/strict";
import test from "node:test";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import vm from "node:vm";
import * as mod from "./computer-use.ts";
import type { ComputerUseState } from "./computer-use.ts";

const tr = (key: string, ...args: unknown[]) => key + (args.length ? ":" + args.join("|") : "");
class El {
  ownerDocument: Doc;
  children: El[] = [];
  dataset: Record<string, string> = {};
  attrs: Record<string, string> = {};
  events: Record<string, (() => void)[]> = {};
  className = ""; textContent = ""; hidden = false; disabled = false; title = ""; type = "";
  constructor(doc: Doc) { this.ownerDocument = doc; }
  append(...nodes: El[]) { this.children.push(...nodes); }
  setAttribute(k: string, v: string) { this.attrs[k] = v; }
  addEventListener(k: string, fn: () => void) { (this.events[k] ||= []).push(fn); }
  click() { if (!this.disabled) this.events.click?.forEach(fn => fn()); }
  host() { return this as unknown as HTMLElement; }
  find(key: string): El {
    if (key in this.dataset) return this;
    for (const child of this.children) { try { return child.find(key); } catch { /* next */ } }
    throw new Error(key);
  }
}
class Doc { createElement(_tag: string) { return new El(this); } }
function deferred() {
  let resolve!: () => void;
  const promise = new Promise<void>(r => { resolve = r; });
  return { promise, resolve };
}
test("command awaits settings success before committing trailing text; no duplicates", async () => {
  const gate = deferred(), events: string[] = [];
  const invoke = mod.createComputerUseCommand({
    target: () => ({ id: "lead", lead: true }),
    enable: async () => { events.push("settings"); await gate.promise; events.push("enabled"); },
    current: () => true, commit: text => events.push(text), warn: assert.fail, tr,
  });
  const pending = invoke("  capture screen  ");
  await invoke("duplicate");
  assert.deepEqual(events, ["settings"]);
  gate.resolve(); await pending;
  assert.deepEqual(events, ["settings", "enabled", "capture screen"]);
});
test("command failure preserves draft, and changed session cannot commit", async () => {
  const warnings: string[] = [];
  let committed = false;
  const options = {
    target: () => ({ id: "lead", lead: true }), enable: async () => { throw new Error("denied"); },
    current: () => true, commit: () => { committed = true; }, warn: (s: string) => warnings.push(s), tr,
  };
  await mod.createComputerUseCommand(options)("draft");
  assert.equal(committed, false); assert.match(warnings[0]!, /denied/);
  await mod.createComputerUseCommand({ ...options, enable: async () => {}, current: () => false })("draft");
  assert.equal(committed, false);
});
test("all parent representations refuse command before settings", async () => {
  for (const parent of [{ is_child: true }, { parent_id: "p" }, { parent: { id: "p" } }]) {
    let settings = 0, warning = "";
    await mod.createComputerUseCommand({
      target: () => ({ id: "child", lead: true, ...parent }),
      enable: async () => { settings++; }, current: () => true, commit: assert.fail,
      warn: s => { warning = s; }, tr,
    })("text");
    assert.equal(settings, 0); assert.match(warning, /lead_only/);
  }
});
test("read-only menu remains settable, shows unavailable; child hides and refuses", () => {
  const host = new Doc().createElement("div");
  let state: ComputerUseState = { id: "lead", lead: true, permission_level: "read-only" };
  const posts: boolean[] = [];
  const menu = mod.mountComputerUseToggle({
    host: host.host(), state: () => state, busy: () => false, post: enabled => posts.push(enabled), tr,
  });
  const toggle = host.find("computerUseToggle");
  assert.equal(toggle.disabled, false);
  assert.equal(host.find("computerUseUnavailable").hidden, false);
  toggle.click(); assert.deepEqual(posts, [true]);
  state.computer_use_access = true; menu.sync();
  assert.equal(toggle.attrs["aria-checked"], "true");
  state = { ...state, is_child: true }; menu.sync(); toggle.click();
  assert.equal(host.find("computerUseSection").hidden, true);
  assert.deepEqual(posts, [true]);
});
test("status preserves local override precedence over managed install result", async () => {
  const host = new Doc().createElement("div");
  let calls = 0;
  const panel = mod.mountComputerUseSettings({
    host: host.host(), override: () => "C:/approved/gotto-hando.exe", tr,
    request: async () => { calls++; return { path: "cache/binary", version: "0.2.1", available: true }; },
  });
  await panel.ready;
  const box = host.find("computerUseStatus");
  assert.match(box.children[0]!.textContent, /js.computer_use.override/);
  assert.equal(box.children[1]!.hidden, true);
  assert.equal(box.children[2]!.textContent, "C:/approved/gotto-hando.exe");
  assert.equal(box.children[4]!.disabled, true);
  box.children[4]!.click(); assert.equal(calls, 1);
});
test("status install awaits result, displays errors and supports retry", async () => {
  const host = new Doc().createElement("div"), installed = deferred();
  const calls: boolean[] = [];
  const panel = mod.mountComputerUseSettings({
    host: host.host(), override: () => "", tr, request: async install => {
      calls.push(install);
      if (install) { await installed.promise; return { available: false, error: "digest mismatch" }; }
      return { available: true, version: "0.2.1", path: "cache/binary" };
    },
  });
  await panel.ready;
  const box = host.find("computerUseStatus");
  assert.equal(box.children[1]!.textContent, "js.computer_use.version:0.2.1");
  box.children[4]!.click();
  assert.equal(box.children[4]!.disabled, true);
  installed.resolve(); await Promise.resolve(); await Promise.resolve();
  assert.equal(box.children[3]!.textContent, "digest mismatch");
  assert.equal(box.children[4]!.disabled, false);
  await panel.refresh(); assert.equal(box.children[3]!.hidden, true);
  assert.deepEqual(calls, [false, true, false]);
});
test("HTTP status/install endpoints preserve backend diagnostics", async () => {
  const calls: unknown[] = [];
  const fake = (async (url: unknown, init: unknown) => {
    calls.push([url, init]); return new Response(JSON.stringify({ version: "0.2.1", available: true }));
  }) as typeof fetch;
  await mod.requestComputerUse(false, fake); await mod.requestComputerUse(true, fake);
  assert.equal((calls[0] as unknown[])[0], "/api/computer-use");
  assert.equal((calls[1] as unknown[])[0], "/api/computer-use/install");
  await assert.rejects(mod.requestComputerUse(true, (async () =>
    new Response(JSON.stringify({ error: "blocked" }), { status: 409 })) as typeof fetch), /blocked/);
});

const picker = readFileSync(new URL("../../internal/wsdashboard/assets/dashboard-composer-pickers.js", import.meta.url), "utf8");
function composer(initial: string, child = false) {
  const finished = deferred();
  const context = vm.createContext({
    finished: finished.promise,
    rid: "lead", hostedPage: true, composerInputEpoch: 1,
    root: { hasAttribute: (key: string) => key === "data-sysopen" || child && key === "data-child" },
    lead: { st: { id: "lead", lead: true, is_child: child } },
    ctext: { value: initial }, cmdSel: null,
    wsT: tr, mod, requests: [] as unknown[], sends: [] as unknown[], warnings: [] as string[],
    railPost: undefined, leadDraw: () => {}, grow: () => {}, clearMentions: () => {}, saveDraft: () => { finished.resolve(); },
    leadErr: (status: number, text: string) => String(status) + text,
    sendText: () => context.ctext.value, clearCommand: () => { context.cmdSel = null; },
    noteWarn: (s: string) => { context.warnings.push(s); finished.resolve(); },
    sendMessageNow: (opts: { computerUsePlain: boolean }) => {
      assert.equal(opts.computerUsePlain, true); context.sends.push(context.ctext.value);
    },
  });
  vm.runInContext(picker.slice(picker.indexOf("  function composerCanComputerUse()"), picker.indexOf("  var composerSleepBusy"))
    .replace('import("/computer-use.mjs")', "Promise.resolve(mod)") +
    ";function intercept() { return composerComputerUseIntercept(null, {}); }", context);
  return context;
}
test("legacy composer strips local command only after successful settings; bare sends no turn", async () => {
  for (const text of ["/computer-use take a screenshot", "/computer-use"]) {
    const ctx = composer(text), called = deferred();
    let respond!: (status: number, value: object, text: string) => void;
    ctx.railPost = (path: string, body: unknown, callback: typeof respond) => {
      ctx.requests.push([path, body]); respond = callback; called.resolve();
    };
    assert.equal(ctx.intercept(), true); await called.promise;
    assert.equal(ctx.ctext.value, text); assert.equal(ctx.sends.length, 0);
    assert.equal(ctx.requests[0][0], "/agents/lead/settings");
    assert.equal(ctx.requests[0][1].computer_use_access, true);
    respond(200, { id: "lead", lead: true, computer_use_access: true }, "");
    await ctx.finished;
    assert.equal(ctx.ctext.value, text.endsWith("screenshot") ? "take a screenshot" : "");
    assert.deepEqual(Array.from(ctx.sends), text.endsWith("screenshot") ? ["take a screenshot"] : []);
  }
});
test("legacy composer retains input on failure and refuses child without request", async () => {
  const ctx = composer("/computer-use keep draft"), called = deferred();
  ctx.railPost = (_p: string, _b: unknown, callback: (status: number, value: object, text: string) => void) => {
    callback(403, {}, "denied"); called.resolve();
  };
  ctx.intercept(); await called.promise; await ctx.finished;
  assert.equal(ctx.ctext.value, "/computer-use keep draft"); assert.equal(ctx.sends.length, 0);
  assert.equal(ctx.warnings.length, 1);
  const child = composer("/computer-use nope", true);
  child.railPost = assert.fail;
  assert.equal(child.intercept(), true);
  assert.equal(child.warnings[0], "js.computer_use.lead_only");
  assert.equal(child.sends.length, 0);
});
test("picker hides reserved local command from children even if harness advertises it", () => {
  for (const child of [true, false]) {
    const ctx = composer("", child);
    ctx.hostCommandList = () => [{ name: "computer-use" }, { name: "normal" }];
    ctx.composerCanAlarm = () => false; ctx.composerCanSleep = () => false;
    vm.runInContext(picker.slice(picker.indexOf("  function commandList()"), picker.indexOf("  function composerCanComputerUse()")), ctx);
    assert.equal(ctx.commandList().some((c: {name: string}) => c.name === "computer-use"), !child);
  }
});

test("trailing slash and bang prompts bypass local actions when sent as Computer Use text", () => {
  const delivery = createRequire(import.meta.url)("../../internal/wsdashboard/testdata/asset-source.cjs").readAssetSource("wsdashboard", "dashboard-composer-delivery.js");
  const body = delivery.slice(delivery.indexOf("  function sendMessageNow(opts)"), delivery.indexOf('    var win = typeof window', delivery.indexOf("  function sendMessageNow(opts)")));
  for (const prompt of ["/sleep", "/computer-use another", "!echo hello"]) {
    const ctx = vm.createContext({
      ctext: { value: prompt }, restoring: false, draftStore: null,
      commitOpenMention: () => {}, cmdSel: null, outboxInFlight: () => false,
      cexecSend: assert.fail, sendCommand: assert.fail, sendInlineCommand: assert.fail,
      composerWindowSendError: () => "", noteWarn: assert.fail,
      reached: false, window: {}, doc: { getElementById: () => null },
    });
    vm.runInContext(body + "reached = true; }\nsendMessageNow({ computerUsePlain: true });", ctx);
    assert.equal(ctx.reached, true);
  }
});
test("composer Computer Use toggle stays bound to the local bit while a remote grant is on (7579)", () => {
  const host = new Doc().createElement("div");
  // A remote-only grant must not read as local Computer Use, and toggling
  // never touches the remote pair.
  const state = { id: "lead", lead: true, computer_use_access: false,
    computer_use_remote_access: true, computer_use_remote_profile: "wsl-build" } as ComputerUseState;
  const posts: boolean[] = [];
  const menu = mod.mountComputerUseToggle({
    host: host.host(), state: () => state, busy: () => false, post: enabled => posts.push(enabled), tr,
  });
  const toggle = host.find("computerUseToggle");
  assert.equal(toggle.attrs["aria-checked"], "false");
  toggle.click();
  assert.deepEqual(posts, [true], "the composer toggle posts only the local bit");
  state.computer_use_access = true; menu.sync();
  assert.equal(toggle.attrs["aria-checked"], "true");
  toggle.click();
  assert.deepEqual(posts, [true, false]);
});
