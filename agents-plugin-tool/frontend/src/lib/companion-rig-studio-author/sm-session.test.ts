import assert from "node:assert/strict";
import { test } from "node:test";
import type { SandboxDiagnostic, SandboxHost, SandboxLoad, SandboxResult, SandboxState } from "../companion-state-machine/host.ts";
import type { BuiltinScenarioTable } from "../companion-state-machine/types.ts";
import { SIM_PRESETS } from "./sm-presets.ts";
import { SMOKE_SEQUENCE } from "./sm-smoke.ts";
import type { ValidationPayload } from "./sm-smoke.ts";
import { createSimSession, REFERENCE_URL, studioCatalog, VALIDATION_URL } from "./sm-session.ts";
import type { SimDeps, SimPack } from "./sm-session.ts";

type Rec = { [key: string]: unknown };
type Request = { url: string; method: string; headers: Rec; body: unknown };

const settle = () => new Promise<void>(resolve => setImmediate(resolve));
async function drain(times = 6) {
  for (let i = 0; i < times; i++) await settle();
}

/** A sandbox host stand-in: load() answers with the state behave(spec) picks. */
class FakeHost implements SandboxHost {
  loads: SandboxLoad[] = [];
  events: unknown[] = [];
  ticks = 0;
  retries = 0;
  disposed = false;
  current: SandboxState = { status: "idle" };
  listeners = new Set<(d: SandboxDiagnostic) => void>();
  log: string[];
  behave: (spec: SandboxLoad) => "active" | "fallback";
  constructor(log: string[], behave: (spec: SandboxLoad) => "active" | "fallback" = () => "active") {
    this.log = log;
    this.behave = behave;
  }
  emit(kind: SandboxDiagnostic["kind"], message: string) {
    const spec = this.loads.at(-1)!;
    for (const listener of this.listeners) listener({ kind, packId: spec.packId, etag: spec.etag, generationId: 1, message, strikes: 1 });
  }
  async load(spec: SandboxLoad) {
    this.loads.push(spec);
    this.log.push("load " + spec.etag);
    if (this.behave(spec) === "fallback") {
      this.current = { status: "fallback", packId: spec.packId, etag: spec.etag, reason: "the state machine did not initialize within 200 ms" };
      this.emit("fallback", "the state machine did not initialize within 200 ms");
    } else {
      this.current = { status: "active", packId: spec.packId, etag: spec.etag, generationId: 1 };
    }
    return this.current;
  }
  result(): SandboxResult {
    return this.current.status === "active"
      ? { intent: { id: "scripted", expression: "happy", durationMs: 500 }, durationMs: 0.5, warnings: [], fallback: false }
      : { intent: null, durationMs: 0, warnings: [], fallback: true };
  }
  async onEvent(event: unknown) {
    this.events.push(event);
    return this.result();
  }
  async tick() {
    this.ticks++;
    return this.result();
  }
  async probe() { return null; }
  async retry() {
    this.retries++;
    return this.load(this.loads.at(-1)!);
  }
  dispose() { this.disposed = true; }
  state() { return this.current; }
  onDiagnostic(listener: (d: SandboxDiagnostic) => void) {
    this.listeners.add(listener);
    return () => { this.listeners.delete(listener); };
  }
  startTicker() { return () => undefined; }
}

const BUILTINS: BuiltinScenarioTable = {
  oops: { on: "session.error", priority: 50, expression: "sad", durationMs: 900 },
};

function harness(options: { scripts?: Map<string, string>; behave?: (spec: SandboxLoad) => "active" | "fallback" } = {}) {
  const log: string[] = [];
  const requests: Request[] = [];
  const hosts: FakeHost[] = [];
  const broadcasts: Rec[] = [];
  const scripts = options.scripts ?? new Map<string, string>();
  let nextRev = 1;
  const deps: SimDeps = {
    async fetch(url, init = {}) {
      const method = init.method ?? "GET";
      const body = typeof init.body === "string" && url === VALIDATION_URL ? JSON.parse(init.body) : init.body;
      requests.push({ url, method, headers: { ...(init.headers as Rec) }, body });
      log.push(method + " " + url);
      if (url === REFERENCE_URL) return new Response("export function onEvent() { return null; }\n", { status: 200 });
      if (url === VALIDATION_URL) return new Response(null, { status: 204 });
      const put = /^\/api\/companion\/packs\/([^/]+)\/state-machine$/.exec(url);
      if (put && method === "PUT") {
        const etag = "r" + nextRev++;
        scripts.set(etag, String(init.body));
        return Response.json({ ok: true, packId: put[1], etag, bytes: String(init.body).length });
      }
      const get = /\/state-machine\?rev=(.+)$/.exec(url);
      if (get) {
        const rev = decodeURIComponent(get[1]!);
        if (rev === "gone") return new Response("superseded", { status: 409 });
        const text = scripts.get(rev);
        return text === undefined ? new Response("no script", { status: 404 }) : new Response(text, { status: 200 });
      }
      return new Response("unexpected", { status: 500 });
    },
    createHost() {
      const host = new FakeHost(log, options.behave);
      hosts.push(host);
      return host;
    },
    broadcast(message) {
      broadcasts.push(message);
      log.push("broadcast " + message.etag);
    },
    now: () => new Date(2026, 5, 3, 12, 0).getTime(),
    builtins: () => BUILTINS,
    catalogOf: (manifest, table) => studioCatalog({ actions: { wave: {} } }, manifest, table),
  };
  return { session: createSimSession(deps), log, requests, hosts, broadcasts, scripts };
}

const scripted = (rev = "r0"): SimPack => ({ id: "fork", rev, manifest: { stateMachine: "state-machine.js", expressionMap: { joy: {} } }, editable: true });
const plain = (rev = "r0"): SimPack => ({ id: "fork", rev, manifest: {}, editable: true });

test("an SSE update hot-swaps to the new etag, smokes it, posts validation, then tells the stage", async () => {
  const h = harness({ scripts: new Map([["r0", "export const v = 0;"], ["r1", "export const v = 1;"]]) });
  await h.session.pack(scripted());
  assert.deepEqual(h.log, ["GET /api/companion/packs/fork/state-machine?rev=r0", "load r0"]);
  const spec = h.hosts[0]!.loads[0]!;
  assert.equal(spec.scriptText, "export const v = 0;");
  assert.deepEqual((spec.ctx as { catalog: unknown }).catalog, { clips: ["wave"], expressions: ["joy", "sad"], gestures: [] });
  assert.equal(h.session.view().hasScript, true);
  h.log.length = 0;

  await h.session.scriptUpdated("r1");
  assert.deepEqual(h.log, ["GET /api/companion/packs/fork/state-machine?rev=r1", "load r1", "POST " + VALIDATION_URL, "broadcast r1"]);
  const host = h.hosts[0]!;
  assert.equal(host.events.length + host.ticks, SMOKE_SEQUENCE.length, "the whole smoke sequence ran on the new script");
  const post = h.requests.find(r => r.url === VALIDATION_URL)!;
  const body = post.body as ValidationPayload;
  assert.equal(post.headers["Content-Type"], "application/json");
  assert.equal(body.packId, "fork");
  assert.equal(body.etag, "r1");
  assert.equal(body.ok, true);
  assert.equal(body.steps.length, SMOKE_SEQUENCE.length);
  assert.deepEqual(body.errors, []);
  assert.deepEqual(h.broadcasts, [{ type: "script", packId: "fork", etag: "r1" }]);
  assert.equal(h.session.view().etag, "r1");
  assert.equal(h.session.view().sequence?.ok, true);

  h.log.length = 0;
  await h.session.scriptUpdated("r1");
  assert.deepEqual(h.log, [], "a revision already loaded is not reloaded");
});

test("a hostile script falls back: the log shows it and validation reports ok:false", async () => {
  const h = harness({ scripts: new Map([["r0", "ok"], ["r1", "while(true){}"]]), behave: spec => spec.scriptText === "ok" ? "active" : "fallback" });
  await h.session.pack(scripted());
  await h.session.scriptUpdated("r1");
  const body = h.requests.find(r => r.url === VALIDATION_URL)!.body as ValidationPayload;
  assert.equal(body.ok, false);
  assert.match(body.errors[0]!, /^init: the state machine did not initialize within 200 ms/);
  const view = h.session.view();
  assert.equal(view.state.status, "fallback");
  assert.ok(view.log.some(entry => entry.kind === "fallback" && entry.key === "js.companion.rig_studio.author.sim.log_fallback"));
  assert.deepEqual(h.broadcasts, [{ type: "script", packId: "fork", etag: "r1" }], "the stage still hot-swaps (and falls back itself)");
  await h.session.retry();
  assert.equal(h.hosts[0]!.retries, 1);
});

test("state-machine-error lands in the simulator log; a superseded revision is skipped", async () => {
  const h = harness({ scripts: new Map([["r0", "ok"]]) });
  await h.session.pack(scripted());
  h.session.scriptError("state-machine.js: export default is not allowed");
  const entry = h.session.view().log.at(-1)!;
  assert.equal(entry.kind, "error");
  assert.equal(entry.key, "js.companion.rig_studio.author.sim.log_script_error");
  assert.deepEqual(entry.args, ["state-machine.js: export default is not allowed"]);
  h.log.length = 0;
  await h.session.scriptUpdated("gone");
  assert.deepEqual(h.log, ["GET /api/companion/packs/fork/state-machine?rev=gone"], "409: no load, no smoke, no broadcast");
  assert.equal(h.session.view().log.at(-1)!.key, "js.companion.rig_studio.author.sim.log_superseded");
});

test("Start from built-in PUTs the reference with If-Match and the script content type, then hot-swaps to it", async () => {
  const h = harness();
  await h.session.pack(plain("r0"));
  assert.deepEqual(h.log, [], "a pack whose manifest names no script runs the built-in engine without a fetch");
  assert.equal(h.session.view().hasScript, false);
  assert.equal(h.hosts.length, 0, "no sandbox for a script-less pack");

  await h.session.startFromBuiltin();
  await drain();
  const put = h.requests.find(r => r.method === "PUT")!;
  assert.equal(put.url, "/api/companion/packs/fork/state-machine");
  assert.equal(put.headers["If-Match"], "\"r0\"");
  assert.equal(put.headers["Content-Type"], "application/javascript");
  assert.equal(put.body, "export function onEvent() { return null; }\n");
  assert.deepEqual(h.log, [
    "GET " + REFERENCE_URL, "PUT /api/companion/packs/fork/state-machine",
    "GET /api/companion/packs/fork/state-machine?rev=r1", "load r1", "POST " + VALIDATION_URL, "broadcast r1",
  ]);
  assert.equal(h.session.view().hasScript, true);
  h.log.length = 0;
  await h.session.scriptUpdated("r1");
  assert.deepEqual(h.log, [], "the SSE echo of the PUT does not reload it a second time");
});

test("a script-less pack answers presets with the built-in engine; custom JSON rejections are explained", async () => {
  const h = harness();
  await h.session.pack(plain());
  const error = SIM_PRESETS.find(preset => preset.id === "error")!;
  await h.session.preset(error);
  const view = h.session.view();
  assert.equal(view.last?.source, "error");
  assert.equal(view.last?.intent?.id, "oops");
  assert.equal(view.last?.fallback, false);
  assert.equal((view.ctx.lead as { phase: string }).phase, "error", "the preset patched ctx");

  const night = SIM_PRESETS.find(preset => preset.id === "night")!;
  await h.session.preset(night);
  assert.equal(h.session.view().ctx.ui.timeOfDay, "night");

  await h.session.custom("{\"kind\":\"lead:dance\"}");
  assert.deepEqual(h.session.view().rejection, { key: "js.companion.rig_studio.author.sim.reject_kind", args: ["lead:dance"] });
  await h.session.custom("{\"kind\":\"lead:error\",\"payload\":{\"failures\":2,\"extra\":1}}");
  assert.equal(h.session.view().rejection, null);
  assert.equal(h.session.view().last?.source, "lead:error");
  assert.ok(h.session.view().log.some(entry => entry.key === "js.companion.rig_studio.author.sim.log_stripped" && entry.args[0] === "extra"));

  const report = await h.session.sequence();
  assert.equal(report?.ok, true, "the built-in engine passes the smoke sequence");
  assert.equal(report?.rows.length, SMOKE_SEQUENCE.length);
});

test("switching packs discards the old host and drops late results", async () => {
  const h = harness({ scripts: new Map([["r0", "ok"]]) });
  await h.session.pack(scripted());
  const first = h.hosts[0]!;
  await h.session.pack(null);
  assert.equal(first.disposed, true);
  assert.equal(h.session.view().pack, null);
  await h.session.scriptUpdated("r9");
  assert.equal(h.requests.filter(r => r.url.includes("r9")).length, 0, "no pack, no reload");
});
