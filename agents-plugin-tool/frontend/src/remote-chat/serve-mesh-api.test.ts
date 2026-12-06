import assert from "node:assert/strict";
import test from "node:test";
import { LocalRemoteAPI, RemoteRequestError } from "./adapters.ts";
import type { MeshStatus } from "./serve-mesh-api.ts";

const status: MeshStatus = { available: true, mesh_enabled: false, paused: true, pause_seq: 3, paused_by: "Phone", connection_state: "connected",
  peers: [{ host_id: "host-two", host_label: "Office", sessions: 2 }],
  breakers: [{ pair_id: "pair", local_session_label: "Local", peer_host_label: "Office", peer_session_label: "Remote", until: "2026-12-06T12:00:00Z" }],
  roster_warnings: [{ host_id: "host-two", host_label: "Office", seq: 4, reason: "unavailable" }] };
test("Serve mesh client reuses local request settings and exact route/body shapes", async () => {
  const controller = new AbortController(), calls: { path: string; method?: string; body: unknown }[] = [];
  const api = new LocalRemoteAPI({ baseURL: "http://localhost:29417/some-path", fetch: async (input, init = {}) => {
    const url = new URL(String(input));
    assert.equal(url.origin, "http://localhost:29417");
    assert.equal(init.credentials, "same-origin"); assert.equal(init.cache, "no-store"); assert.equal(init.signal, controller.signal);
    assert.equal(new Headers(init.headers).get("Content-Type"), init.method === "POST" ? "application/json" : null);
    calls.push({ path: url.pathname, method: init.method, body: init.body === undefined ? undefined : JSON.parse(String(init.body)) });
    return Response.json(status);
  } });
  const signal = controller.signal;
  for (const result of [await api.mesh.getMeshStatus(signal), await api.mesh.setMeshEnabled(true, signal), await api.mesh.setMeshEnabled(false, signal),
    await api.mesh.setMeshPaused(true, signal), await api.mesh.setMeshPaused(false, signal),
    await api.mesh.resetMeshBreakers(undefined, signal), await api.mesh.resetMeshBreakers("pair", signal)]) assert.deepEqual(result, status);
  assert.deepEqual(calls, [
    { path: "/api/remote/serve/mesh", method: "GET", body: undefined },
    { path: "/api/remote/serve/mesh/enabled", method: "POST", body: { enabled: true } },
    { path: "/api/remote/serve/mesh/enabled", method: "POST", body: { enabled: false } },
    { path: "/api/remote/serve/mesh/pause", method: "POST", body: { paused: true } },
    { path: "/api/remote/serve/mesh/pause", method: "POST", body: { paused: false } },
    { path: "/api/remote/serve/mesh/breakers/reset", method: "POST", body: {} },
    { path: "/api/remote/serve/mesh/breakers/reset", method: "POST", body: { pair_id: "pair" } },
  ]);
});
for (const [http, code] of [[409, "not_member"], [403, "not_approver"], [409, "stale_pause"], [502, "relay_unavailable"], [503, "bridge_unavailable"]] as const) {
  test("Serve mesh typed error: " + code, async () => {
    for (const error of [code, { code, message: "diagnostic" }]) {
      const api = new LocalRemoteAPI({ fetch: async () => Response.json({ error }, { status: http }) });
      for (const request of [() => api.mesh.getMeshStatus(), () => api.mesh.setMeshEnabled(true), () => api.mesh.setMeshPaused(false), () => api.mesh.resetMeshBreakers()]) {
        await assert.rejects(request(), e => e instanceof RemoteRequestError && e.code === code && e.status === http);
      }
    }
  });
}
