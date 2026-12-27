// Same-origin client for the daemon's local-only update routes. Bodies are
// fixed shapes: `{}` for check and update, `{"dry_run": true}` for a stop
// plan, `{"confirmed_processes": [...]}` (an explicit [] when empty) for the
// confirming stop. Nothing here retries; every mutation is one request per
// explicit click.

import { confirmBody, parseEnvelope, parsePayload, parsePlan, type ApiResult, type HarnessUpdate, type StopPlan, type UpdatesPayload, parseHarness } from "./updates-model.ts";

export interface FetchReply { status: number; text(): Promise<string> }
export type FetchLike = (input: string, init: RequestInit) => Promise<FetchReply>;

export interface UpdatesClient {
  status(): Promise<ApiResult<UpdatesPayload>>;
  check(): Promise<ApiResult<UpdatesPayload>>;
  plan(h: HarnessUpdate): Promise<ApiResult<StopPlan>>;
  stop(plan: StopPlan): Promise<ApiResult<{ stopped: number }>>;
  update(name: string): Promise<ApiResult<HarnessUpdate>>;
}

const harnessPath = (name: string, op: "stop" | "update"): string => "/api/harness/" + encodeURIComponent(name) + "/" + op;

export function createUpdatesClient(fetchImpl: FetchLike): UpdatesClient {
  async function send(path: string, body: unknown | undefined): Promise<ApiResult<unknown>> {
    const init: RequestInit = body === undefined
      ? { method: "GET", credentials: "same-origin", cache: "no-store", headers: { Accept: "application/json" } }
      : { method: "POST", credentials: "same-origin", cache: "no-store", headers: { Accept: "application/json", "Content-Type": "application/json" }, body: JSON.stringify(body) };
    let reply: FetchReply;
    try { reply = await fetchImpl(path, init); } catch (err) {
      return { ok: false, error: { status: 0, code: "network", message: err instanceof Error ? err.message : String(err), details: {} } };
    }
    let text = "";
    try { text = await reply.text(); } catch { text = ""; }
    return parseEnvelope(reply.status, text);
  }
  const payload = (r: ApiResult<unknown>): ApiResult<UpdatesPayload> => {
    if (!r.ok) return r;
    const p = parsePayload(r.data);
    return p ? { ok: true, data: p } : { ok: false, error: { status: 200, code: "invalid_payload", message: "", details: {} } };
  };
  return {
    async status() { return payload(await send("/api/updates", undefined)); },
    async check() { return payload(await send("/api/updates/check", {})); },
    async plan(h) {
      const r = await send(harnessPath(h.name, "stop"), { dry_run: true });
      return r.ok ? { ok: true, data: parsePlan(r.data, h) } : r;
    },
    async stop(plan) {
      const r = await send(harnessPath(plan.name, "stop"), confirmBody(plan));
      if (!r.ok) return r;
      const d = r.data as { stopped?: unknown } | null;
      return { ok: true, data: { stopped: d && typeof d.stopped === "number" ? d.stopped : 0 } };
    },
    async update(name) {
      const r = await send(harnessPath(name, "update"), {});
      if (!r.ok) return r;
      const h = parseHarness((r.data as { harness?: unknown } | null)?.harness);
      return h ? { ok: true, data: h } : { ok: false, error: { status: 200, code: "invalid_payload", message: "", details: {} } };
    },
  };
}
