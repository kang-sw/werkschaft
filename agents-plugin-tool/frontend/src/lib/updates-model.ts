// Pure model of the unified Updates popover: wire parsing for the daemon's
// /api/updates* and /api/harness/{name}/* answers, the header count, the
// Desktop Shell row decision from the Electron updater bridge state, the
// harness row decision, and the stop-plan binding that keeps a confirmation
// tied to the exact plan the user saw. No DOM, no globals: the controller and
// the view feed it plain values, so node:test covers every branch.

export interface UpdateSession {
  id: string;
  title: string;
  kind: string;
}

export interface HarnessUpdate {
  name: string;
  label: string;
  available: boolean;
  current: string;
  latest: string;
  updateAvailable: boolean;
  remoteCheck: string;
  channel: string;
  canAutoUpdate: boolean;
  cmd: string;
  binaryPath: string;
  sessions: UpdateSession[];
}

export interface UpdatesPayload {
  checkedAt: number;
  checkError: string;
  remoteCheckEnabled: boolean;
  platform: string;
  harnesses: HarnessUpdate[];
}

export interface ExternalProcess {
  pid: number;
  birth: string;
  imagePath: string;
}

/** A dry-run stop plan, bound to the harness identity it was computed for. */
export interface StopPlan {
  name: string;
  binaryPath: string;
  latest: string;
  sessions: UpdateSession[];
  external: ExternalProcess[];
}

export interface ApiFailure {
  status: number;
  code: string;
  message: string;
  details: Record<string, unknown>;
}

export type ApiResult<T> = { ok: true; data: T } | { ok: false; error: ApiFailure };

const str = (v: unknown): string => (typeof v === "string" ? v : "");
const num = (v: unknown): number => (typeof v === "number" && Number.isFinite(v) ? v : 0);
const obj = (v: unknown): Record<string, unknown> =>
  v && typeof v === "object" && !Array.isArray(v) ? (v as Record<string, unknown>) : {};
const arr = (v: unknown): unknown[] => (Array.isArray(v) ? v : []);

function parseSessions(v: unknown): UpdateSession[] {
  return arr(v).map(obj).map(s => ({ id: str(s.id), title: str(s.title), kind: str(s.kind) }))
    .filter(s => s.id !== "" || s.title !== "");
}

export function parseHarness(v: unknown): HarnessUpdate | null {
  const h = obj(v);
  const name = str(h.name);
  if (!name) return null;
  return {
    name,
    label: str(h.label) || name,
    available: h.available === true,
    current: str(h.current),
    latest: str(h.latest),
    updateAvailable: h.update_available === true,
    remoteCheck: str(h.remote_check),
    channel: str(h.channel),
    canAutoUpdate: h.can_auto_update === true,
    cmd: str(h.cmd),
    binaryPath: str(h.binary_path),
    sessions: parseSessions(h.sessions),
  };
}

export function parsePayload(v: unknown): UpdatesPayload | null {
  const d = obj(v);
  if (!Array.isArray(d.harnesses)) return null;
  return {
    checkedAt: num(d.checked_at),
    checkError: str(d.check_error),
    remoteCheckEnabled: d.remote_check_enabled === true,
    platform: str(d.platform),
    harnesses: arr(d.harnesses).map(parseHarness).filter((h): h is HarnessUpdate => h !== null),
  };
}

/** The plan answer of a `{"dry_run": true}` stop, bound to `h`. */
export function parsePlan(v: unknown, h: HarnessUpdate): StopPlan {
  const d = obj(v);
  const external = arr(d.external_processes).map(obj)
    .map(p => ({ pid: num(p.pid), birth: str(p.birth), imagePath: str(p.image_path) }))
    .filter(p => Number.isInteger(p.pid) && p.pid > 0 && p.birth !== "");
  return { name: h.name, binaryPath: h.binaryPath, latest: h.latest, sessions: parseSessions(d.sessions), external };
}

/** Decode an HTTP answer into the `{ok, data}` / `{ok: false, error}` envelope. */
export function parseEnvelope(status: number, body: string): ApiResult<unknown> {
  let parsed: unknown = null;
  try { parsed = body ? JSON.parse(body) : null; } catch { parsed = null; }
  const env = obj(parsed);
  if (status >= 200 && status < 300 && env.ok === true) return { ok: true, data: env.data };
  const e = obj(env.error);
  return { ok: false, error: { status, code: str(e.code) || (status ? "http_" + status : "network"), message: str(e.message), details: obj(e.details) } };
}

// --- requests -------------------------------------------------------------

/** The confirming stop body: exactly the external incarnations of the plan shown (an explicit [] when none). */
export function confirmBody(plan: StopPlan): { confirmed_processes: Array<{ pid: number; birth: string }> } {
  return { confirmed_processes: plan.external.map(p => ({ pid: p.pid, birth: p.birth })) };
}

/**
 * A plan stays confirmable only while the harness it was computed for is
 * unchanged: same name and binary, same target version, still updatable.
 * Anything else (rescan moved the binary, a newer latest, the update landed
 * elsewhere) discards it so a stale plan never authorizes a different target.
 */
export function planMatches(plan: StopPlan | null, h: HarnessUpdate | undefined): plan is StopPlan {
  return !!plan && !!h && plan.name === h.name && plan.binaryPath === h.binaryPath && plan.latest === h.latest && h.updateAvailable;
}

// --- header count -----------------------------------------------------------

export interface DesktopPhase {
  phase: string;
  version: string;
  action: string;
  skipped: boolean;
}

export function parsePhase(v: unknown): DesktopPhase | null {
  const p = obj(v);
  if (typeof p.phase !== "string") return null;
  return { phase: p.phase, version: str(p.version), action: str(p.action), skipped: p.skipped === true };
}

/** A stable update on offer or staged counts; a manual canary / stable-return selection does not. */
export function desktopCounts(p: DesktopPhase | null): boolean {
  return !!p && (p.phase === "available" || p.phase === "ready") && p.action === "";
}

export function updateCount(payload: UpdatesPayload | null, desktop: DesktopPhase | null): number {
  const harness = payload ? payload.harnesses.filter(h => h.available && h.updateAvailable).length : 0;
  return harness + (desktopCounts(desktop) ? 1 : 0);
}

// --- relative check time ----------------------------------------------------

export interface Label { key: string; args: Array<string | number> }

export function checkedLabel(now: number, checkedAt: number): Label {
  if (!checkedAt) return { key: "js.updates.checked.never", args: [] };
  const min = Math.max(0, Math.floor((now - checkedAt) / 60000));
  if (min < 1) return { key: "js.updates.checked.now", args: [] };
  if (min < 60) return { key: "js.updates.checked.min", args: [min] };
  const hours = Math.floor(min / 60);
  if (hours < 24) return { key: "js.updates.checked.hour", args: [hours] };
  return { key: "js.updates.checked.day", args: [Math.floor(hours / 24)] };
}

export const STALE_AFTER_MS = 60 * 60 * 1000;

/** The visibility refresh fires only when the last fetch is older than 1h. */
export function fetchIsStale(now: number, lastFetchAt: number): boolean {
  return !lastFetchAt || now - lastFetchAt > STALE_AFTER_MS;
}

// --- Desktop Shell row --------------------------------------------------------

export interface DesktopCaps {
  canary: boolean;
  stable: boolean;
}

export interface DesktopFacts {
  phase: DesktopPhase | null;
  /** Last bridge status state (downloading marks the bar). */
  state: string;
  /** Running version from update.channel(), "" when unknown. */
  running: string;
  runningCanary: boolean;
  caps: DesktopCaps;
  /** The canary disclosure is open (a local click toggled it). */
  canaryOpen: boolean;
}

export type DesktopPrimary =
  | { kind: "unchecked" }
  | { kind: "latest" }
  | { kind: "offer"; version: string; downloading: boolean; skipped: boolean }
  | { kind: "ready"; version: string };

export type DesktopSelection =
  | { kind: "none" }
  | { kind: "canary-confirm" }
  | { kind: "canary-offer"; version: string; downloading: boolean }
  | { kind: "canary-ready"; version: string }
  | { kind: "stable-offer"; version: string; downloading: boolean }
  | { kind: "stable-ready"; version: string };

export interface DesktopView {
  primary: DesktopPrimary;
  selection: DesktopSelection;
  canaryLink: boolean;
  stableReturn: boolean;
}

/**
 * The Desktop Shell card: the primary row always tracks the stable build; a
 * manual canary or stable-return selection (phase.action) renders as an
 * inline plan underneath instead of replacing it, and the quiet canary link
 * shows only while no selection or disclosure is open.
 */
export function desktopView(f: DesktopFacts): DesktopView {
  const p = f.phase;
  const downloading = f.state === "downloading";
  let primary: DesktopPrimary = { kind: "unchecked" };
  let selection: DesktopSelection = { kind: "none" };
  if (p && p.phase === "none") primary = { kind: "latest" };
  else if (p && (p.phase === "available" || p.phase === "ready")) {
    if (p.action === "canary") {
      primary = { kind: "latest" };
      selection = p.phase === "ready" ? { kind: "canary-ready", version: p.version } : { kind: "canary-offer", version: p.version, downloading };
    } else if (p.action === "stable-return") {
      primary = { kind: "latest" };
      selection = p.phase === "ready" ? { kind: "stable-ready", version: p.version } : { kind: "stable-offer", version: p.version, downloading };
    } else {
      primary = p.phase === "ready" ? { kind: "ready", version: p.version } : { kind: "offer", version: p.version, downloading, skipped: p.skipped };
    }
  }
  if (selection.kind === "none" && f.canaryOpen && f.caps.canary) selection = { kind: "canary-confirm" };
  // A running canary reads "latest" only against the canary feed; the stable
  // primary then offers the return instead of claiming it is current.
  return {
    primary,
    selection,
    canaryLink: f.caps.canary && selection.kind === "none",
    stableReturn: f.caps.stable && f.runningCanary && selection.kind === "none" && primary.kind !== "ready",
  };
}

// --- harness rows -------------------------------------------------------------

export type HarnessRowKind =
  | "missing"
  | "latest"
  | "unsupported"
  | "disabled"
  | "error"
  | "auto"
  | "manual-windows"
  | "copy"
  | "manual";

/** Up-to-date and unverifiable harnesses render slim; updatable ones get an action. */
export function harnessRowKind(h: HarnessUpdate, platform: string): HarnessRowKind {
  if (!h.available) return "missing";
  if (!h.updateAvailable) {
    if (h.remoteCheck === "unsupported") return "unsupported";
    if (h.remoteCheck === "disabled") return "disabled";
    if (h.remoteCheck === "error") return "error";
    return "latest";
  }
  if (platform === "windows") return h.canAutoUpdate ? "auto" : "manual-windows";
  return h.cmd ? "copy" : "manual";
}

export function isSlim(kind: HarnessRowKind): boolean {
  return kind === "missing" || kind === "latest" || kind === "unsupported" || kind === "disabled" || kind === "error";
}

// --- inline failures ------------------------------------------------------------

export type FailureKind = "locked" | "busy" | "changed" | "manual" | "failed" | "timeout" | "unsupported" | "other";

export interface Failure {
  kind: FailureKind;
  /** The visible detail: exit code, a manual command, or the server message. */
  detail: string;
  /** Captured child output tail for update_failed, already bounded server-side. */
  output: string;
}

export const OUTPUT_TAIL_CHARS = 4000;

export function classifyFailure(e: ApiFailure): Failure {
  const d = e.details;
  switch (e.code) {
    case "binary_locked": return { kind: "locked", detail: "", output: "" };
    case "harness_busy": return { kind: "busy", detail: "", output: "" };
    case "binary_changed": return { kind: "changed", detail: "", output: "" };
    case "manual_update_required": return { kind: "manual", detail: str(d.cmd), output: "" };
    case "unsupported_platform": return { kind: "unsupported", detail: "", output: "" };
    case "update_failed": {
      const out = str(d.output);
      const tail = out.length > OUTPUT_TAIL_CHARS ? out.slice(out.length - OUTPUT_TAIL_CHARS) : out;
      if (d.timed_out === true) return { kind: "timeout", detail: "", output: tail };
      return { kind: "failed", detail: typeof d.exit_code === "number" ? String(d.exit_code) : "", output: tail };
    }
    default: return { kind: "other", detail: e.message || e.code, output: "" };
  }
}

/** binary_locked and update_failed retry only through a fresh dry-run plan; nothing retries on its own. */
export function retryOpensPlan(kind: FailureKind): boolean {
  return kind === "locked" || kind === "failed" || kind === "timeout";
}
