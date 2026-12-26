import assert from "node:assert/strict";
import { test } from "node:test";
import { createUpdatesClient, type FetchLike } from "./updates-api.ts";
import { parsePlan, type HarnessUpdate } from "./updates-model.ts";

function nth<T>(a: readonly T[], i: number): T {
  const v = a[i];
  assert.ok(v !== undefined, "missing item " + i);
  return v;
}

interface Call { url: string; method: string; body: string | undefined; contentType: string | undefined }

function recorder(answers: Array<{ status: number; body: unknown }>): { fetch: FetchLike; calls: Call[] } {
  const calls: Call[] = [];
  const fetch: FetchLike = async (url, init) => {
    const headers = (init.headers || {}) as Record<string, string>;
    calls.push({ url, method: String(init.method), body: init.body === undefined ? undefined : String(init.body), contentType: headers["Content-Type"] });
    const a = answers.shift() || { status: 500, body: { ok: false, error: { code: "internal_error" } } };
    return { status: a.status, text: async () => (typeof a.body === "string" ? a.body : JSON.stringify(a.body)) };
  };
  return { fetch, calls };
}

const h: HarnessUpdate = {
  name: "codex", label: "Codex", available: true, current: "1", latest: "2", updateAvailable: true, remoteCheck: "ok",
  channel: "npm", canAutoUpdate: true, cmd: "", binaryPath: "C:/codex.exe", sessions: [],
};
const payload = { ok: true, data: { checked_at: 1, platform: "windows", harnesses: [{ name: "codex", update_available: true }] } };

test("status is a GET; check and update post exactly {}", async () => {
  const r = recorder([{ status: 200, body: payload }, { status: 200, body: payload }, { status: 200, body: { ok: true, data: { harness: { name: "codex", current: "2" } } } }]);
  const c = createUpdatesClient(r.fetch);
  assert.equal((await c.status()).ok, true);
  assert.equal((await c.check()).ok, true);
  const up = await c.update("codex");
  assert.equal(up.ok, true);
  if (up.ok) assert.equal(up.data.current, "2");
  assert.deepEqual(r.calls.map(x => [x.method, x.url, x.body, x.contentType]), [
    ["GET", "/api/updates", undefined, undefined],
    ["POST", "/api/updates/check", "{}", "application/json"],
    ["POST", "/api/harness/codex/update", "{}", "application/json"],
  ]);
});

test("stop sends the dry run, then exactly the confirmed processes (explicit [])", async () => {
  const r = recorder([
    { status: 200, body: { ok: true, data: { sessions: [{ id: "s", title: "T", kind: "hosted" }], external_processes: [] } } },
    { status: 200, body: { ok: true, data: { stopped: 1 } } },
  ]);
  const c = createUpdatesClient(r.fetch);
  const plan = await c.plan(h);
  assert.equal(plan.ok, true);
  if (!plan.ok) return;
  const stopped = await c.stop(plan.data);
  assert.deepEqual(stopped, { ok: true, data: { stopped: 1 } });
  assert.deepEqual(r.calls.map(x => x.body), ["{\"dry_run\":true}", "{\"confirmed_processes\":[]}"]);
  assert.ok(r.calls.every(x => x.url === "/api/harness/codex/stop" && x.method === "POST" && x.contentType === "application/json"));
});

test("harness names are path-escaped and errors never retry", async () => {
  const r = recorder([{ status: 409, body: { ok: false, error: { code: "binary_locked", message: "", details: { pids: [9] } } } }]);
  const c = createUpdatesClient(r.fetch);
  const res = await c.stop(parsePlan({ external_processes: [{ pid: 9, birth: "b" }] }, { ...h, name: "a/b" }));
  assert.equal(res.ok, false);
  if (!res.ok) assert.equal(res.error.code, "binary_locked");
  assert.equal(r.calls.length, 1);
  assert.equal(nth(r.calls, 0).url, "/api/harness/a%2Fb/stop");
  assert.equal(nth(r.calls, 0).body, "{\"confirmed_processes\":[{\"pid\":9,\"birth\":\"b\"}]}");
});

test("a network failure or malformed payload is an error, not a throw", async () => {
  const c = createUpdatesClient(async () => { throw new Error("offline"); });
  const res = await c.status();
  assert.equal(res.ok, false);
  if (!res.ok) assert.equal(res.error.code, "network");
  const bad = createUpdatesClient(recorder([{ status: 200, body: { ok: true, data: { harnesses: "x" } } }]).fetch);
  const parsed = await bad.check();
  assert.equal(parsed.ok, false);
  if (!parsed.ok) assert.equal(parsed.error.code, "invalid_payload");
});
