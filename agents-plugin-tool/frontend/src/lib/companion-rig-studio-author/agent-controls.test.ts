import assert from "node:assert/strict";
import { test } from "node:test";
import { createStudioAgentControls, deriveStudioAgentDisplay, parseStudioAgentState, requestStudioAgent, studioAgentVisibility } from "./agent-controls.ts";
import type { StudioAgentState, StudioAgentView } from "./agent-controls.ts";

const state = (overrides: Partial<StudioAgentState> = {}): StudioAgentState => ({
  rid: "s1", status: "idle", process: true, running: false, canControl: true, safeStop: true, ...overrides,
});
const wire = (overrides: Record<string, unknown> = {}) => ({ id: "s1", status: "idle", process: true, can_control: true, safe_stop: true, ...overrides });
function deferred<T>() { let resolve!: (value: T) => void; const promise = new Promise<T>(done => { resolve = done; }); return { promise, resolve }; }
function fixture(canHydrate?: () => boolean) {
  let view!: StudioAgentView, closed = 0, editable = true, mounted = true;
  const timers = new Map<() => void, number>(), errors: unknown[] = [], posted: unknown[][] = [], requests: { url: string; body?: object }[] = [];
  let request: (url: string, body?: object) => Promise<unknown> = async url => wire({ process: !url.endsWith("/stop") });
  const controls = createStudioAgentControls({
    canHydrate, editable: () => editable, origin: "http://studio.test",
    frameWindow: () => mounted ? { postMessage: (...args: unknown[]) => { posted.push(args); } } : null,
    request: async (url, body) => { requests.push({ url, body }); return request(url, body); },
    schedule(ms, fn) { timers.set(fn, ms); return () => { timers.delete(fn); }; },
    render: next => { view = next; }, closed: () => { closed++; }, error: error => errors.push(error),
    failure: "action failed", timeout: "interrupt timed out",
  });
  controls.reset("s1");
  return {
    controls, errors, posted, requests, timers,
    get view() { return view; }, get closed() { return closed; },
    request(fn: typeof request) { request = fn; }, editable(value: boolean) { editable = value; }, mounted(value: boolean) { mounted = value; },
    fire(ms: number) { for (const [fn, duration] of [...timers]) if (duration === ms) { timers.delete(fn); fn(); } },
    live(overrides: Record<string, unknown> = {}) { controls.compact({ wsCompanionCompact: "agent-state", ...state(), ...overrides }); },
  };
}

test("state parsing, display precedence, and legacy studio-state fallback", () => {
  assert.equal(parseStudioAgentState(null), null);
  assert.equal(parseStudioAgentState([]), null);
  assert.deepEqual(parseStudioAgentState(wire()), state());
  assert.deepEqual(parseStudioAgentState({ ...state(), wsCompanionCompact: "agent-state" }, "", true), state());
  assert.equal(parseStudioAgentState(wire({ id: undefined, status: "running" }), "fallback")?.running, true);
  assert.equal(deriveStudioAgentDisplay(null, true), "connecting");
  assert.equal(deriveStudioAgentDisplay(null, true, true), "running");
  assert.equal(deriveStudioAgentDisplay(null, true, false), "idle");
  for (const [value, expected] of [
    [state({ running: true }), "running"], [state(), "idle"], [state({ process: false }), "stopped"],
    [state({ status: "closed", running: true }), "closed"], [state({ status: "handed_off", running: true }), "handed-off"],
  ] as const) assert.equal(deriveStudioAgentDisplay(value, true, true), expected);
  assert.equal(deriveStudioAgentDisplay(state(), false), "fork");
});

test("authority gating permits LAN interrupt and hides terminal, fork, and unbound controls", () => {
  const running = state({ running: true });
  assert.deepEqual(studioAgentVisibility(running, true, "s1"), { showInterrupt: true, showStop: true, stopDisabled: false, showClose: true, disabled: false, armed: false });
  const lan = studioAgentVisibility({ ...running, canControl: false }, true, "s1");
  assert.equal(lan.showInterrupt, true); assert.equal(lan.showStop, false); assert.equal(lan.showClose, false);
  for (const [s, editable, rid] of [[state({ status: "closed", running: true }), true, "s1"], [state({ status: "handed_off" }), true, "s1"], [running, false, "s1"], [running, true, ""], [null, true, "s1"]] as const) {
    const v = studioAgentVisibility(s, editable, rid);
    assert.equal(v.showInterrupt || v.showStop || v.showClose, false);
  }
});

test("delegated interrupt settles on result (including pending), error, and non-running state, with no idle timers", async () => {
  const f = fixture(); f.live({ running: true });
  for (const result of [{ ok: true }, { ok: true, pending: true }, { ok: false, error: "rejected" }]) {
    await f.controls.action("interrupt");
    assert.deepEqual(f.posted.at(-1), [{ wsCompanionCompact: "interrupt" }, "http://studio.test"]);
    assert.equal(f.view.disabled, true); assert.equal(f.timers.size, 1);
    f.controls.compact({ wsCompanionCompact: "interrupt-result", rid: "wrong", ok: true });
    f.controls.compact({ wsCompanionCompact: "interrupt-result", ok: true });
    assert.equal(f.view.disabled, true);
    f.controls.compact({ wsCompanionCompact: "interrupt-result", rid: "s1", ...result });
    assert.equal(f.view.disabled, false); assert.equal(f.timers.size, 0);
  }
  assert.deepEqual(f.errors, ["rejected"]);
  await f.controls.action("interrupt"); f.live({ running: false });
  assert.equal(f.view.disabled, false); assert.equal(f.timers.size, 0);
  assert.equal(f.requests.length, 0, "mounted composer owns interrupt and draft restoration");
});

test("interrupt timeout is bounded to an active request and reset cancels it", async () => {
  const f = fixture(); f.live({ running: true });
  await f.controls.action("interrupt"); f.fire(15000);
  assert.equal(f.view.disabled, false); assert.deepEqual(f.errors, ["interrupt timed out"]);
  assert.equal(f.requests.at(-1)?.url, "/agents/s1");
  await f.controls.hydrate(); f.live({ running: true });
  await f.controls.action("interrupt"); f.controls.reset();
  assert.equal(f.timers.size, 0); assert.equal(f.view.disabled, false);
});

test("unmounted interrupt uses the existing POST fallback and ignores returned envelopes", async () => {
  const f = fixture(); f.mounted(false); f.live({ running: true });
  const pending = deferred<object>();
  f.request(async url => url.endsWith("/interrupt") ? pending.promise : wire());
  const first = f.controls.action("interrupt");
  assert.equal(f.view.disabled, true);
  await f.controls.action("interrupt");
  assert.equal(f.requests.length, 1);
  pending.resolve({ returned: ["<ws:user>held</ws:user>"] });
  await first;
  assert.deepEqual(f.requests, [{ url: "/agents/s1/interrupt", body: {} }, { url: "/agents/s1", body: undefined }]);
  assert.equal(f.posted.length, 0); assert.equal(f.view.disabled, false); assert.equal(f.timers.size, 0);
});

test("Stop immediately adopts returned state without tearing down chat", async () => {
  const f = fixture(); await f.controls.hydrate();
  await f.controls.action("stop");
  assert.deepEqual(f.requests.at(-1), { url: "/agents/s1/stop", body: {} });
  assert.equal(f.view.display, "stopped"); assert.equal(f.closed, 0); assert.equal(f.view.showClose, true);
  f.controls.studioState(true); assert.equal(f.view.display, "stopped");
});

test("Close arms for 3.5 seconds, disarms on blur/reset/gone, and posts only after confirmation", async () => {
  const f = fixture(); await f.controls.hydrate();
  await f.controls.action("close"); assert.equal(f.view.armed, true); assert.deepEqual([...f.timers.values()], [3500]);
  assert.equal(f.requests.length, 1);
  f.controls.resetCloseArm(); assert.equal(f.view.armed, false); assert.equal(f.timers.size, 0);
  await f.controls.action("close"); f.fire(3500); assert.equal(f.view.armed, false);
  await f.controls.action("close"); f.controls.reset("s1"); assert.equal(f.view.armed, false);
  await f.controls.hydrate(); await f.controls.action("close"); f.live({ status: "handed_off" });
  assert.equal(f.view.armed, false); assert.equal(f.timers.size, 0);
  f.controls.reset("s1"); await f.controls.hydrate();
  await f.controls.action("close"); await f.controls.action("close");
  assert.deepEqual(f.requests.at(-1), { url: "/agents/s1/close", body: {} });
  assert.equal(f.closed, 1); assert.equal(f.view.display, "closed");
  assert.equal(f.view.showInterrupt || f.view.showStop || f.view.showClose, false);
  f.controls.studioState(true); assert.equal(f.view.display, "closed");
  assert.equal(f.timers.size, 0);
});

test("a late Stop reply cannot resurrect a live terminal state", async () => {
  const f = fixture(); await f.controls.hydrate();
  const pending = deferred<unknown>(); f.request(() => pending.promise);
  const stop = f.controls.action("stop"); f.live({ status: "closed" });
  pending.resolve(wire({ process: false })); await stop;
  assert.equal(f.view.display, "closed");
  assert.equal(f.view.showClose, false);
});

test("404/409 errors re-sync; a missing agent closes cleanly while other errors preserve the chat", async () => {
  for (const status of [404, 409, 500]) {
    const f = fixture(); await f.controls.hydrate();
    f.request(async url => {
      if (url.endsWith("/stop") || status === 404) throw Object.assign(new Error("failed"), { status });
      return wire({ status: "handed_off" });
    });
    await f.controls.action("stop");
    assert.equal(f.errors.length, 1); assert.equal(f.view.disabled, false);
    assert.equal(f.requests.length, status === 500 ? 2 : 3);
    assert.equal(f.view.display, status === 404 ? "closed" : status === 409 ? "handed-off" : "idle");
    assert.equal(f.closed, 0);
    if (status === 404) assert.equal(f.view.showInterrupt || f.view.showStop || f.view.showClose, false);
  }
});

test("pack/session reset rejects stale action, hydration, and mismatched compact replies", async () => {
  const f = fixture(); await f.controls.hydrate();
  const pending = deferred<unknown>(); f.request(() => pending.promise);
  await f.controls.action("close"); const close = f.controls.action("close");
  f.controls.reset("s2"); pending.resolve(wire({ status: "closed" })); await close;
  assert.equal(f.closed, 0); assert.equal(f.view.display, "connecting");
  f.live({ rid: "s1", running: true }); assert.equal(f.view.display, "connecting");
  const hydration = deferred<unknown>(); f.request(() => hydration.promise);
  const load = f.controls.hydrate(); f.live({ rid: "s2", status: "idle", process: false });
  hydration.resolve(wire({ id: "s2", status: "running" })); await load;
  assert.equal(f.view.display, "stopped", "older GET cannot overwrite a live state message");
  f.editable(false); f.controls.ready(); assert.equal(f.view.display, "fork");
});

test("agent HTTP helper preserves status for recovery and uses JSON POST with same-origin credentials", async () => {
  const requests: { url: string; options?: RequestInit }[] = [];
  const original = globalThis.fetch;
  try {
    globalThis.fetch = async (url, options) => { requests.push({ url: String(url), options }); return new Response(JSON.stringify({ error: "conflict" }), { status: 409 }); };
    await assert.rejects(requestStudioAgent("/agents/s1/close", {}), { message: "conflict", status: 409 });
    assert.equal(requests[0]?.options?.body, "{}"); assert.equal(requests[0]?.options?.credentials, "same-origin");
    assert.equal(requests[0]?.options?.method, "POST");
  } finally { globalThis.fetch = original; }
});

test("disabled hydration skips initial GET and action error recovery", async () => {
  const f = fixture(() => false);
  await f.controls.hydrate();
  assert.equal(f.requests.length, 0);
  f.live();
  f.request(async () => { throw Object.assign(new Error("missing"), { status: 404 }); });
  await f.controls.action("stop");
  assert.deepEqual(f.requests.map(r => r.url), ["/agents/s1/stop"]);
  assert.equal(f.closed, 0);
});

test("sleeping process retains a disabled Stop and rejects stop requests", async () => {
  const f = fixture(); f.live({ process: false, running: false, status: "idle" });
  assert.equal(f.view.showStop, true); assert.equal(f.view.stopDisabled, true);
  assert.equal(f.view.showClose, true);
  await f.controls.action("stop"); assert.equal(f.requests.length, 0);
});
