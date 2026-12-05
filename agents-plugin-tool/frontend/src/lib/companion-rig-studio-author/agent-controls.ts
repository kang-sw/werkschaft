export interface StudioAgentState {
  rid: string;
  status: string;
  process: boolean;
  running: boolean;
  canControl: boolean;
  safeStop: boolean;
}
export type StudioAgentDisplayState = "connecting" | "running" | "idle" | "stopped" | "closed" | "handed-off" | "fork";
export interface StudioAgentVisibility {
  showInterrupt: boolean;
  showStop: boolean;
  stopDisabled: boolean;
  showClose: boolean;
  disabled: boolean;
  armed: boolean;
}
const record = (value: unknown): Record<string, unknown> | null =>
  value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : null;

export function parseStudioAgentState(value: unknown, rid = "", compact = false): StudioAgentState | null {
  const data = record(value);
  if (!data || typeof data.status !== "string") return null;
  return {
    rid: String((compact ? data.rid : data.id) || rid), status: data.status,
    process: data.process === true,
    running: compact ? data.running === true : data.status === "running",
    canControl: (compact ? data.canControl : data.can_control) === true,
    safeStop: (compact ? data.safeStop : data.safe_stop) === true,
  };
}
export const studioAgentGone = (state: StudioAgentState | null): boolean =>
  state?.status === "closed" || state?.status === "handed_off";

export function deriveStudioAgentDisplay(state: StudioAgentState | null, editable: boolean, legacyBusy: boolean | null = null): StudioAgentDisplayState {
  if (!editable) return "fork";
  if (state?.status === "closed") return "closed";
  if (state?.status === "handed_off") return "handed-off";
  if (state?.running) return "running";
  if (state?.process) return "idle";
  if (state?.status === "idle") return "stopped";
  // Older compact frames send only studio-state. Never let that fallback
  // overwrite an authoritative stopped/closed/handed-off process state.
  if (!state && legacyBusy !== null) return legacyBusy ? "running" : "idle";
  return "connecting";
}
export function studioAgentVisibility(state: StudioAgentState | null, editable: boolean, rid: string, busy = false, armed = false): StudioAgentVisibility {
  const active = editable && !!rid && !!state && !studioAgentGone(state);
  return {
    showInterrupt: active && !!state?.running,
    showStop: active && !!state?.canControl,
    stopDisabled: busy || !state?.process,
    showClose: active && !!state?.canControl,
    disabled: busy, armed,
  };
}
export interface StudioAgentView extends StudioAgentVisibility { display: StudioAgentDisplayState; legacy: boolean }
interface StudioAgentDeps {
  canHydrate?: () => boolean;
  editable(): boolean;
  frameWindow(): Pick<Window, "postMessage"> | null;
  origin: string;
  request(url: string, body?: object): Promise<unknown>;
  schedule(ms: number, fn: () => void): () => void;
  render(view: StudioAgentView): void;
  closed(): void;
  error(error: unknown): void;
  failure: string;
  timeout: string;
}
export function createStudioAgentControls(deps: StudioAgentDeps) {
  let rid = "", epoch = 0, revision = 0, state: StudioAgentState | null = null;
  let legacyBusy: boolean | null = null, busy: "interrupt" | "stop" | "close" | null = null, armed = false;
  let cancelArm: (() => void) | undefined, cancelRequest: (() => void) | undefined;
  const visibility = () => studioAgentVisibility(state, deps.editable(), rid, busy !== null, armed);
  const render = () => deps.render({ ...visibility(), display: deriveStudioAgentDisplay(state, deps.editable(), legacyBusy), legacy: !state && legacyBusy !== null });
  function resetCloseArm() {
    cancelArm?.(); cancelArm = undefined; armed = false; render();
  }
  function settle() {
    cancelRequest?.(); cancelRequest = undefined; busy = null;
  }
  function reset(nextRid = "") {
    epoch++; revision++; settle();
    cancelArm?.(); cancelArm = undefined; armed = false;
    rid = nextRid; state = null; legacyBusy = null; render();
  }
  function apply(next: StudioAgentState | null) {
    if (!next || !rid || (next.rid && next.rid !== rid)) return;
    if (studioAgentGone(state) && !studioAgentGone(next)) return;
    state = next; revision++;
    if (studioAgentGone(next)) {
      cancelArm?.(); cancelArm = undefined; armed = false; settle();
    } else if (busy === "interrupt" && !next.running) settle();
    render();
  }
  function markClosed() {
    const closedRid = rid;
    reset();
    state = { rid: closedRid, status: "closed", process: false, running: false, canControl: false, safeStop: false };
    deps.closed(); render();
  }
  async function hydrate() {
    if (!rid || !deps.editable() || deps.canHydrate?.() === false) return;
    const current = rid, gen = epoch, rev = revision;
    try {
      const value = await deps.request("/agents/" + encodeURIComponent(current));
      if (gen === epoch && current === rid && rev === revision) apply(parseStudioAgentState(value, current));
    } catch (error) {
      if (gen !== epoch || current !== rid || rev !== revision) return;
      if (record(error)?.status === 404) apply({ rid: current, status: "closed", process: false, running: false, canControl: false, safeStop: false });
      else deps.error(error);
    }
  }
  async function action(kind: "interrupt" | "stop" | "close") {
    const v = visibility();
    if (v.disabled || (kind === "stop" && v.stopDisabled) || !(kind === "interrupt" ? v.showInterrupt : kind === "stop" ? v.showStop : v.showClose)) return;
    if (kind === "close" && !armed) {
      armed = true; cancelArm = deps.schedule(3500, resetCloseArm); render(); return;
    }
    resetCloseArm();
    const current = rid, gen = epoch;
    busy = kind; render();
    if (kind === "interrupt") {
      const frame = deps.frameWindow();
      if (frame) {
        // A timer exists only while waiting for this delegated request.
        cancelRequest = deps.schedule(15000, () => {
          cancelRequest = undefined;
          if (gen !== epoch || current !== rid || busy !== "interrupt") return;
          settle(); deps.error(deps.timeout); render();
          void hydrate();
        });
        try { frame.postMessage({ wsCompanionCompact: "interrupt" }, deps.origin); }
        catch (error) { settle(); deps.error(error); render(); }
        return;
      }
      // No mounted composer exists to restore into; returned strings are
      // intentionally unused (they are model envelopes, not composer drafts).
    }
    try {
      const value = await deps.request("/agents/" + encodeURIComponent(current) + "/" + kind, {});
      if (gen !== epoch || current !== rid) return;
      if (kind === "close") markClosed();
      else if (kind === "interrupt") await hydrate();
      else apply(parseStudioAgentState(value, current));
    } catch (error) {
      if (gen !== epoch || current !== rid) return;
      deps.error(error);
      if (record(error)?.status === 404 || record(error)?.status === 409) await hydrate();
    } finally {
      if (gen === epoch && current === rid) { settle(); render(); }
    }
  }
  function compact(value: unknown) {
    const data = record(value);
    if (!data || !rid || !deps.editable() || (data.rid && data.rid !== rid)) return;
    if (data.wsCompanionCompact === "agent-state") apply(parseStudioAgentState(data, rid, true));
    else if (data.wsCompanionCompact === "interrupt-result" && data.rid === rid && busy === "interrupt") {
      settle();
      if (data.ok !== true) deps.error(data.error || deps.failure);
      render();
    }
  }
  return {
    reset, hydrate, action, compact, resetCloseArm,
    studioState(isBusy: boolean) { legacyBusy = isBusy; render(); },
    ready() { legacyBusy ??= false; render(); },
  };
}

export async function requestStudioAgent(url: string, body?: object): Promise<unknown> {
  const response = await fetch(url, {
    credentials: "same-origin", cache: "no-store",
    ...(body ? { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) } : {}),
  });
  const data: unknown = await response.json().catch(() => ({}));
  if (!response.ok) throw Object.assign(new Error(String(record(data)?.error || response.statusText)), { status: response.status });
  return data;
}
