import type { ToggleView } from "../session-hire-model.ts";
import { layoutSchedulerFor } from "./layout-scheduler.ts";
import { curlGrantAllowed, curlSlotsFrom, mount, permissionCount } from "./session-controls-panel.ts";
import { remoteProfiles } from "./session-controls.ts";
import type { ControlKey, ControlPlugin, ControlsPanel, CurlSlot, CurlSlotsStatus, PanelOptions, PanelState, PrepareMode, PrepareState, RemoteProfile, RestartKey, WorkflowMode, WorkflowPatch, WorkflowPosture } from "./session-controls.ts";

interface Agent {
  id: string;
  backend: string;
  status: string;
  lead?: boolean;
  can_control?: boolean;
  is_child?: boolean;
  parent?: unknown;
  parent_id?: string;
  companion_role?: string;
  process?: boolean;
  safe_stop?: boolean;
  permission_level?: string;
  compacting?: boolean;
  approvals?: unknown[];
  holding?: boolean;
  background_tasks?: number;
  background?: number;
  monitors?: number;
  action_needed?: string;
  whiteboard_only?: boolean;
  whiteboard_only_rev?: number;
  user_message_pre_router?: boolean;
  user_message_pre_router_rev?: number;
  whiteboard_sidecar?: boolean;
  whiteboard_sidecar_busy?: boolean;
  workflow_mode_effective?: WorkflowMode;
  workflow_mode_workspace?: WorkflowMode;
  workflow_mode_plain_folder?: boolean;
  workflow_mode_session_override?: boolean;
  workflow_prefer_subagent?: WorkflowPosture;
  workflow_prefer_subagent_workspace?: WorkflowPosture;
  workflow_prefer_subagent_session_override?: boolean;
  dashboard_control_access?: boolean;
  dashboard_control_access_effective?: boolean;
  conv_history_access?: boolean;
  conv_history_access_effective?: boolean;
  computer_use_access?: boolean;
  computer_use_access_effective?: boolean;
  computer_use_remote_access?: boolean;
  computer_use_remote_profile?: string;
  computer_use_remote_access_effective?: boolean;
  curl_slot_grants?: string[];
  ext_chat_access?: string[];
  ext_chat_access_effective?: string[];
}

interface Support {
  harness: string;
  available?: boolean;
  workflow_mode?: boolean;
  workflow_prefer_subagent?: boolean;
  lead?: boolean;
  dashboard_control?: boolean;
  computer_use_access?: boolean;
  computer_use_remote_access?: boolean;
  computer_use_remote_profiles?: unknown;
  curl_slots?: boolean;
  whiteboard_sidecar?: boolean;
  user_message_pre_router?: boolean;
}

interface WorkflowResult {
  ok: boolean;
  workflow_mode?: { status: "queued"; to_mode: WorkflowMode } | { status: "already_applied"; mode: WorkflowMode };
  workflow_prefer_subagent?: WorkflowPosture;
}

function isMode(value: unknown): value is WorkflowMode {
  return value === "wsflow" || value === "vanilla";
}

function isPosture(value: unknown): value is WorkflowPosture {
  return value === "on" || value === "off";
}

interface LiveWindow extends Window {
  WsSessionControls?: { ownerFor: typeof ownerFor };
  WsSessionHireModel?: { toggleView(meta: unknown): ToggleView };
}

interface Hooks {
  id: string;
  tr: PanelOptions["tr"];
  refresh(): void;
  saved(st: Agent): void;
  warn(message: string): void;
  blocked(): boolean;
  needsHold(): boolean;
  markHold(on: boolean): void;
  hidden(): boolean;
}

type ModeInfo = { on: boolean; rev: number };
type PreRouterInfo = ModeInfo;
type BoardInfo = ModeInfo & { preRouter?: PreRouterInfo };
type WriteKey = ControlKey | "stop";
const settings = {
  dashboardControl: "dashboard_control_access", convHistory: "conv_history_access",
  extChat: "ext_chat_access", computerUse: "computer_use_access", computerUseRemote: "computer_use_remote_access",
  whiteboardSidecar: "whiteboard_sidecar",
  curlSlotGrants: "curl_slot_grants",
} as const;

function ids(values?: string[]) {
  return [...new Set((Array.isArray(values) ? values : []).filter(id => typeof id === "string").map(id => id.trim()).filter(Boolean))].sort();
}

// Session config and HTTP auth grants require an owner-controlled top-level lead.
function controllableLead(st?: Agent) {
  return !!st?.lead && !st.is_child && !st.parent && !st.parent_id && !!st.can_control && !st.companion_role
    && st.status !== "closed" && st.status !== "handed_off";
}

// The shell normally owns both surfaces. An embedded composer without the
// bridge can only use the same-origin shell's rail, never the frame's markup.
function settingsWorktree(id: string) {
  let doc = document;
  if (window.parent !== window) {
    try {
      doc = window.parent.document;
      if (doc.documentElement.dataset.mode !== "shell") return;
    } catch { return; }
  }
  const rail = doc.body.querySelector("#rail");
  if (!rail || !id) return;
  for (const gear of rail.querySelectorAll('.r-config-gear[data-scope-entry="session"]')) {
    if (gear.getAttribute("data-settings-target") === id) {
      return gear.getAttribute("data-settings-worktree")?.trim() || undefined;
    }
  }
}

interface PrepareBinding {
  worktree: string;
  read: AbortController;
  state?: PrepareState;
  warning?: string;
}

interface ConfigSnapshot {
  scope?: string;
  target?: string;
  context?: { session: string; worktree: string };
  entries: ConfigEntry[];
}

interface ConfigEntry {
  key: string;
  value: unknown;
  source_scope: string;
  source_inherited?: boolean;
  editable?: boolean;
}

function isPrepareMode(value: unknown): value is PrepareMode {
  return value === "off" || value === "shadow" || value === "warn" || value === "enforce";
}

function prepareState(entry?: ConfigEntry): PrepareState | undefined {
  if (entry?.key !== "prepare.mode" || !isPrepareMode(entry.value) || entry.editable === false
      || !["session", "project", "global", "builtin"].includes(entry.source_scope)
      || (entry.source_inherited !== undefined && typeof entry.source_inherited !== "boolean")) return;
  return { mode: entry.value, overridden: entry.source_scope === "session" && entry.source_inherited !== true };
}

function configError(text: string) {
  try {
    const message = JSON.parse(text)?.error?.message;
    if (typeof message === "string") return message.trim();
  } catch { /* A non-JSON error uses the translated fallback. */ }
}

function pending(st: Agent): RestartKey[] {
  if (!st.process) return [];
  const result: RestartKey[] = [];
  for (const key of ["dashboardControl", "convHistory", "computerUse", "computerUseRemote"] as const) {
    const field = settings[key];
    if (!!st[field] !== !!st[`${field}_effective`]) result.push(key);
  }
  if (ids(st.ext_chat_access).join("\0") !== ids(st.ext_chat_access_effective).join("\0")) result.push("extChat");
  return result;
}

async function request<T>(path: string, signal: AbortSignal, body?: object) {
  try {
    const response = await fetch(path, {
      signal, credentials: "same-origin", cache: "no-store",
      ...(body ? { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) } : {}),
    });
    const text = await response.text();
    const data = response.ok && text ? JSON.parse(text) as T : null;
    return { status: response.status, data, error: response.ok ? "" : text.trim() };
  } catch {
    return { status: 0, data: null, error: "" };
  }
}

interface Listener {
  tr: Hooks["tr"];
  draw(): void;
  saved(st: Agent): void;
  warn(message: string): void;
  markHold(on: boolean): void;
  blocked(): boolean;
  needsHold(): boolean;
  refresh(): void;
}

// Keep the registry and its async continuations in the shell's realm. A frame
// only contributes a listener for its current session. The only thing kept
// after the last unsubscribe is two small {on, rev} pairs (whiteboard and
// pre-router, confirmed server state, positive revisions only) per recently
// released session, capped at MEMORY_CAP: no agent snapshot, no listeners. A
// rebuilt owner (session reset then boot) seeds from it, so it never restarts
// at revision 0 and accepts a stale rev-0 page echo.
const owners = new Map<string, LiveOwner>();
const MEMORY_CAP = 32;
type Memory = { board?: ModeInfo; pre?: PreRouterInfo };
const memory = new Map<string, Memory>();

function remember(id: string, mem: Memory) {
  memory.delete(id);
  if (!mem.board && !mem.pre) return;
  memory.set(id, mem);
  while (memory.size > MEMORY_CAP) memory.delete(memory.keys().next().value as string);
}

export function ownerFor(id: string): LiveOwner {
  try {
    const parent = (window.parent as LiveWindow)?.WsSessionControls;
    if (window.parent !== window && parent?.ownerFor) return parent.ownerFor(id);
  } catch { /* A cross-origin embed owns its own controls. */ }
  let owner = owners.get(id);
  if (!owner) {
    owner = new LiveOwner(id);
    const mem = memory.get(id);
    if (mem) {
      memory.delete(id);
      owner.seed(mem);
    }
    owners.set(id, owner);
  }
  return owner;
}

class LiveOwner {
  private id: string;
  private listeners = new Set<Listener>();
  private lifetime = new AbortController();
  private agent?: Agent;
  private reads = 0;
  private applied = 0;
  private setting?: object;
  private choices?: Support[];
  private discovery?: AbortController;
  private catalog?: AbortController;
  private legacyComputer = false;
  private probedComputer = false;
  // The profile picked while the remote grant is off. It grants nothing.
  private remotePick = "";
  private plugins: ControlPlugin[] = [];
  private curlSlots?: CurlSlot[];
  private curlSlotsStatus: CurlSlotsStatus = "idle";
  private slotRead?: AbortController;
  private slotSeq = 0;
  private openPanels = 0;
  private prepareBinding?: PrepareBinding;
  private prepareWriting = false;
  private hire?: ToggleView;
  private hireRead = 0;
  private hiringPending = false;
  private notice = "";
  private lastPage?: boolean;
  private confirmed = false;
  private revision = 0;
  private boardSeq = 0;
  private confirmedSeq = 0;
  private inFlight = 0;
  private preRouterLastPage?: boolean;
  private preRouterConfirmed = false;
  private preRouterRevision = 0;
  private preRouterSeq = 0;
  private preRouterConfirmedSeq = 0;
  private preRouterInFlight = 0;
  on = false;
  preRouterOn = false;
  preRouterUnsupported = false;

  constructor(id: string) {
    this.id = id;
  }

  subscribe(listener: Listener) {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
      if (!this.listeners.size) {
        this.lifetime.abort();
        this.discovery?.abort();
        this.catalog?.abort();
        this.slotRead?.abort();
        owners.delete(this.id);
        remember(this.id, {
          board: this.revision > 0 ? { on: this.confirmed, rev: this.revision } : undefined,
          pre: this.preRouterRevision > 0 ? { on: this.preRouterConfirmed, rev: this.preRouterRevision } : undefined,
        });
      }
    };
  }

  // Restore the last confirmed versioned state of a released owner. The page
  // markers follow it so an unversioned echo cannot override it.
  seed(mem: Memory) {
    if (mem.board) {
      this.revision = mem.board.rev;
      this.confirmed = this.on = this.lastPage = mem.board.on;
    }
    if (mem.pre) {
      this.preRouterRevision = mem.pre.rev;
      this.preRouterConfirmed = this.preRouterOn = this.preRouterLastPage = mem.pre.on;
    }
  }

  // Confirmed versioned state (never the optimistic value).
  info(): BoardInfo {
    return {
      on: this.confirmed, rev: this.revision,
      preRouter: { on: this.preRouterConfirmed, rev: this.preRouterRevision },
    };
  }

  private draw() {
    for (const listener of this.listeners) listener.draw();
  }

  private tr(key: string, ...args: unknown[]) {
    return this.listeners.values().next().value?.tr(key, ...args) ?? "";
  }

  private error(message: string) {
    this.notice = message;
    this.listeners.values().next().value?.warn(message);
  }

  // A changed revision cancels holds even on a flip back to the same value.
  // Unversioned page echoes track the last *page* value, independently of
  // the POST answer. Otherwise repeated stale markup would undo a local save.
  private confirm(on: boolean, rev = 0, seq = 0) {
    if (rev > 0) {
      if (rev <= this.revision) return false;
      this.revision = rev;
    } else if (this.revision || (seq && seq < this.confirmedSeq)) return false;
    this.confirmed = on;
    if (seq) this.confirmedSeq = seq;
    if (!this.inFlight) this.on = on;
    return true;
  }

  // The pre-router has its own revision and request sequence so a whiteboard
  // read or toggle never suppresses or rolls back a pre-router change.
  private confirmPreRouter(on: boolean, rev = 0, seq = 0) {
    if (rev > 0) {
      if (rev <= this.preRouterRevision) return false;
      this.preRouterRevision = rev;
    } else if (this.preRouterRevision || (seq && seq < this.preRouterConfirmedSeq)) return false;
    this.preRouterConfirmed = on;
    if (seq) this.preRouterConfirmedSeq = seq;
    if (!this.preRouterInFlight) this.preRouterOn = on;
    return true;
  }

  page(info: BoardInfo) {
    let changed = false;
    if (typeof info.on === "boolean" && (info.rev || info.on !== this.lastPage)) {
      this.lastPage = info.on;
      if (this.confirm(info.on, info.rev)) changed = true;
    }
    const pre = info.preRouter;
    if (pre && (pre.rev || pre.on !== this.preRouterLastPage)) {
      this.preRouterLastPage = pre.on;
      if (this.confirmPreRouter(pre.on, pre.rev)) changed = true;
    }
    if (changed) this.draw();
  }

  private async board(on: boolean) {
    const seq = ++this.boardSeq;
    this.inFlight++;
    this.on = on;
    this.notice = "";
    this.draw();
    const reply = await request<Agent>("/s/" + encodeURIComponent(this.id) + "/whiteboard-only",
      this.lifetime.signal, { whiteboard_only: on });
    if (this.lifetime.signal.aborted) return;
    this.inFlight--;
    if (typeof reply.data?.whiteboard_only === "boolean") {
      this.confirm(reply.data.whiteboard_only, reply.data.whiteboard_only_rev, seq);
    } else if (seq === this.boardSeq) this.error(reply.error || this.tr("js.post.unreachable"));
    if (!this.inFlight || seq === this.boardSeq) this.on = this.confirmed;
    this.draw();
  }

  private async preRouter(on: boolean) {
    const seq = ++this.preRouterSeq;
    this.preRouterInFlight++;
    this.preRouterOn = on;
    this.notice = "";
    this.draw();
    const reply = await request<Agent>("/s/" + encodeURIComponent(this.id) + "/pre-router",
      this.lifetime.signal, { user_message_pre_router: on });
    if (this.lifetime.signal.aborted) return;
    this.preRouterInFlight--;
    if (typeof reply.data?.user_message_pre_router === "boolean") {
      if (seq === this.preRouterSeq) this.preRouterUnsupported = false;
      this.confirmPreRouter(reply.data.user_message_pre_router, reply.data.user_message_pre_router_rev, seq);
    } else {
      if (reply.status === 404 && seq === this.preRouterSeq) this.preRouterUnsupported = true;
      if (seq === this.preRouterSeq) this.error(reply.error || this.tr("js.post.unreachable"));
    }
    if (!this.preRouterInFlight || seq === this.preRouterSeq) this.preRouterOn = this.preRouterConfirmed;
    this.draw();
  }

  // A GET can race another document's GET or a settings write. Reconcile
  // whiteboard revisions independently, even when the rest has gone stale.
  beginRead() {
    const ticket = ++this.reads;
    return (st: Agent | null) => {
      if (this.lifetime.signal.aborted || (st && st.id !== this.id)) return;
      if (ticket < this.applied) {
        let changed = false;
        if (st?.whiteboard_only_rev && this.confirm(!!st.whiteboard_only, st.whiteboard_only_rev)) changed = true;
        if (st?.user_message_pre_router_rev
            && this.confirmPreRouter(!!st.user_message_pre_router, st.user_message_pre_router_rev)) changed = true;
        if (changed) this.draw();
        // The older reader still needs a snapshot to draw its own menu or approvals.
        return this.agent ?? null;
      }
      this.applied = ticket;
      this.accept(st, true);
      return st;
    };
  }

  accept(st: Agent | null, read = false) {
    if (this.lifetime.signal.aborted || (st && st.id !== this.id)) return;
    if (!read) this.applied = ++this.reads;
    if (st && (st.whiteboard_only_rev || (this.lastPage === undefined && !this.inFlight))) {
      this.confirm(!!st.whiteboard_only, st.whiteboard_only_rev);
    }
    if (st && (st.user_message_pre_router_rev
        || (this.preRouterLastPage === undefined && !this.preRouterInFlight))) {
      this.confirmPreRouter(!!st.user_message_pre_router, st.user_message_pre_router_rev);
    }
    // Keep a JSON snapshot in this realm so nested approval objects cannot
    // retain an unloaded frame. Optimistic settings overlay independent reads.
    if (st && !(st instanceof Object)) st = structuredClone(st);
    // The board-work bit is only projected by the individual GET.
    this.agent = st ? { ...st, whiteboard_sidecar_busy: read ? st.whiteboard_sidecar_busy : this.agent?.whiteboard_sidecar_busy } : undefined;
    if (st?.lead && !st.is_child && st.can_control && !this.hireRead) void this.hiring();
    this.syncPrepare();
    this.syncSlots();
    this.probeComputer();
    this.draw();
  }

  panelOpen(open: boolean) {
    this.openPanels += open ? 1 : -1;
    this.syncPrepare(open);
  }

  // A binding is one open's read generation, even after a missing entry or
  // failed request. Agent polls can supply late eligibility or a changed gear
  // without retrying the same snapshot on every sync.
  syncPrepare(reload = false) {
    const worktree = this.openPanels && controllableLead(this.agent) ? settingsWorktree(this.id) : undefined;
    if (!reload && this.prepareBinding?.worktree === worktree) return;
    const previous = this.prepareBinding;
    if (previous?.warning === this.notice) this.notice = "";
    previous?.read.abort();
    this.prepareBinding = undefined;
    // A gear can disappear on a redraw of just one surface. Retire the
    // old controls on its peer too, even if the next read returns 404.
    if (!reload && this.openPanels && (previous?.state || previous?.warning)) this.draw();
    // A reopened panel must read after the old write settles.
    if (!worktree || this.prepareWriting) return;
    const binding: PrepareBinding = { worktree, read: new AbortController() };
    this.prepareBinding = binding;
    const query = new URLSearchParams({ scope: "session", target: this.id, worktree, session: this.id });
    void request<ConfigSnapshot>("/api/config/snapshot?" + query, binding.read.signal).then(({ status, data }) => {
      if (binding.read.signal.aborted) return;
      this.syncPrepare();
      if (this.prepareBinding !== binding || status === 404) return;
      if (Array.isArray(data?.entries) && (data.scope === undefined || data.scope === "session")
          && (data.target === undefined || data.target === this.id)
          && (data.context === undefined || (data.context?.session === this.id && data.context.worktree === worktree))) {
        const entry = data.entries.find(e => e?.key === "prepare.mode");
        if (!entry) return;
        binding.state = prepareState(entry);
      }
      if (!binding.state) this.prepareError(binding, this.tr("js.controls.prepare.read_error"));
      this.draw();
    });
  }

  private prepareError(binding: PrepareBinding, message: string) {
    binding.warning = message;
    this.error(message);
  }

  prepare(mode: PrepareMode | "") {
    if (this.lifetime.signal.aborted || this.prepareWriting) return;
    const binding = this.prepareBinding;
    const previous = binding?.state;
    if (!binding || !previous || this.view(this.tr.bind(this)).busy
        || (mode === "" ? !previous.overridden : !isPrepareMode(mode) || mode === previous.mode)) return;
    this.syncPrepare();
    if (this.prepareBinding !== binding) return;

    // Reset can reveal an ancestor session. Keep the selection until the
    // server returns that effective value, and roll back a refused set.
    this.prepareWriting = true;
    this.notice = "";
    binding.warning = undefined;
    binding.state = { ...previous, mode: mode || previous.mode, overridden: true, pending: true };
    this.draw();
    const path = mode ? "/api/config/set" : "/api/config/reset";
    void request<{ entry: ConfigEntry }>(path, this.lifetime.signal, {
      scope: "session", target: this.id, context: { session: this.id, worktree: binding.worktree },
      key: "prepare.mode", ...(mode ? { value: mode } : {}),
    }).then(({ data, error }) => {
      if (this.lifetime.signal.aborted) return;
      this.prepareWriting = false;
      this.syncPrepare();
      if (this.prepareBinding !== binding) return;
      const saved = prepareState(data?.entry);
      binding.state = saved ? { ...saved, changed: true } : previous;
      if (!saved) this.prepareError(binding, configError(error) || this.tr("js.controls.prepare.write_error"));
      this.draw();
    });
  }

  private slotsSupported() {
    return controllableLead(this.agent) && this.choices?.find(h => h.harness === this.agent?.backend)?.curl_slots === true;
  }

  private syncSlots() {
    if (!this.slotsSupported()) this.dropSlots();
    else if (this.discovery && this.curlSlotsStatus === "idle") this.loadSlots();
  }

  // A lost permission forgets the slot list at once; held grants stay server
  // state and are never rewritten from here.
  private dropSlots() {
    this.slotRead?.abort();
    this.slotRead = undefined;
    ++this.slotSeq;
    this.curlSlots = undefined;
    this.curlSlotsStatus = "idle";
  }

  // The latest read wins; the previous list stays visible while it reloads.
  private loadSlots() {
    if (!this.slotsSupported()) return this.dropSlots();
    this.slotRead?.abort();
    const read = this.slotRead = new AbortController();
    const seq = ++this.slotSeq;
    if (!this.curlSlots) this.curlSlotsStatus = "loading";
    void request<unknown>("/api/http-auth/slots", read.signal).then(({ data }) => {
      if (read.signal.aborted || seq !== this.slotSeq || this.lifetime.signal.aborted) return;
      this.slotRead = undefined;
      this.curlSlots = curlSlotsFrom(data);
      this.curlSlotsStatus = this.curlSlots ? "ready" : "error";
      this.draw();
    });
  }

  private async hiring() {
    const model = (window as LiveWindow).WsSessionHireModel;
    if (!model || this.hiringPending) return;
    this.hiringPending = true;
    const ticket = ++this.hireRead;
    const { data } = await request("/s/" + encodeURIComponent(this.id) + "/hiring", this.lifetime.signal);
    if (ticket !== this.hireRead || this.lifetime.signal.aborted) return;
    this.hiringPending = false;
    this.hire = data ? model.toggleView(data) : undefined;
    this.draw();
  }

  // The rail already reads this catalog for its native permission controls.
  // The composer can also open independently, including in a session frame.
  support(list?: Support[]) {
    this.catalog?.abort();
    this.choices = list?.filter(h => h?.lead === true).map(h => ({
      harness: h.harness, available: h.available, whiteboard_sidecar: h.whiteboard_sidecar,
      workflow_mode: h.workflow_mode, workflow_prefer_subagent: h.workflow_prefer_subagent,
      user_message_pre_router: h.user_message_pre_router,
      dashboard_control: h.dashboard_control, computer_use_access: h.computer_use_access,
      curl_slots: h.curl_slots,
      // Remote fields exist only for a daemon that advertises the grant.
      ...(h.computer_use_remote_access === true
        ? { computer_use_remote_access: true, computer_use_remote_profiles: remoteProfiles(h.computer_use_remote_profiles) } : {}),
    }));
    this.legacyComputer = this.probedComputer = false;
    this.syncSlots();
    this.probeComputer();
    this.draw();
  }

  private probeComputer() {
    // Older daemons shipped the permission module before the flag existed.
    // Probe only for a missing flag. An explicit false is authoritative.
    if (this.probedComputer || !this.choices?.some(h => h.harness === this.agent?.backend
        && h.computer_use_access === undefined)) return;
    this.probedComputer = true;
    const choices = this.choices;
    const path = "/computer-use.mjs";
    void import(path).then(mod => {
      if (this.lifetime.signal.aborted || this.choices !== choices || !mod?.mountComputerUseToggle) return;
      this.legacyComputer = true;
      this.draw();
    }, () => {});
  }

  discover(load = true, rail = false) {
    this.discovery?.abort();
    if (!load || !rail) this.support();
    this.plugins = [];
    this.draw();
    if (!load) return;
    const { signal } = this.discovery = new AbortController();
    if (this.agent?.can_control) void this.hiring();
    void request<{ plugins: ControlPlugin[] }>("/api/ext/chat/plugins", signal).then(({ data }) => {
      if (signal.aborted) return;
      if (Array.isArray(data?.plugins)) this.plugins = data.plugins.filter(p => typeof p?.plugin_id === "string");
      this.draw();
    });
    if (rail) {
      this.loadSlots();
      return;
    }
    const catalog = this.catalog = new AbortController();
    void request<{ harnesses: Support[] }>("/support/choices", catalog.signal).then(({ data }) => {
      if (!catalog.signal.aborted && Array.isArray(data?.harnesses)) this.support(data.harnesses);
    });
  }

  view(tr: Hooks["tr"]): PanelState {
    const st = this.agent;
    const eligible = !!st?.lead && !st.is_child && !st.parent && !st.parent_id
      && st.status !== "closed" && st.status !== "handed_off";
    const h = this.choices?.find(h => h.harness === st?.backend);
    const computerEvidence = this.legacyComputer || typeof st?.computer_use_access === "boolean"
      || typeof st?.computer_use_access_effective === "boolean";
    const listeners = [...this.listeners];
    const remoteSupported = h?.computer_use_remote_access === true;
    const offered = remoteSupported ? h.computer_use_remote_profiles as RemoteProfile[] : [];
    const remoteOn = !!st?.computer_use_remote_access;
    // A live grant shows its bound profile, even one that disappeared. Off,
    // the pick stands only while offered; a sole profile is preselected.
    const remoteProfile = remoteOn ? st?.computer_use_remote_profile || ""
      : offered.some(p => p.name === this.remotePick) ? this.remotePick
      : offered.length === 1 ? offered[0]?.name ?? "" : "";
    const boardBusy = !eligible || !!this.setting || listeners.some(l => l.blocked());
    const busy = boardBusy || !st?.can_control;
    // Older daemons advertise creation support but lack the live projection.
    const workflow = eligible && !st.companion_role && h?.available === true;
    return {
      capable: !st || (eligible && !st.companion_role),
      prepare: this.prepareBinding?.state,
      whiteboardOnly: this.on, revision: this.revision,
      userMessagePreRouter: this.preRouterOn,
      preRouterRevision: this.preRouterRevision,
      workflowModeSupported: workflow && h.workflow_mode === true
        && isMode(st.workflow_mode_effective) && isMode(st.workflow_mode_workspace),
      workflowModeEffective: st?.workflow_mode_effective,
      workflowModeWorkspace: st?.workflow_mode_workspace,
      workflowModePlainFolder: st?.workflow_mode_plain_folder === true,
      workflowModeSessionOverride: st?.workflow_mode_session_override === true,
      workflowPreferSubagentSupported: workflow && h.workflow_prefer_subagent === true
        && isPosture(st.workflow_prefer_subagent) && isPosture(st.workflow_prefer_subagent_workspace),
      workflowPreferSubagent: st?.workflow_prefer_subagent,
      workflowPreferSubagentWorkspace: st?.workflow_prefer_subagent_workspace,
      workflowPreferSubagentSessionOverride: st?.workflow_prefer_subagent_session_override === true,
      preRouterSupported: !!h?.user_message_pre_router && !this.preRouterUnsupported && eligible,
      whiteboardSidecar: !!st?.whiteboard_sidecar, sidecarSupported: !!h?.whiteboard_sidecar,
      sidecarBusy: !!this.inFlight || !st || st.status !== "idle" || !!st.compacting || !!st.holding
        || !!st.approvals?.length || !!st.action_needed || !!st.background_tasks || !!st.background
        || !!st.monitors || !!st.whiteboard_sidecar_busy,
      dashboardSupported: !!h?.dashboard_control, dashboardControl: !!st?.dashboard_control_access,
      computerSupported: h?.computer_use_access ?? (!!h && computerEvidence),
      computerUse: !!st?.computer_use_access, readOnly: st?.permission_level === "read-only",
      computerRemoteSupported: remoteSupported, computerRemoteProfiles: offered,
      computerUseRemote: remoteOn, computerRemoteProfile: remoteProfile,
      curlSlotsSupported: this.slotsSupported(), curlSlotGrants: ids(st?.curl_slot_grants),
      curlSlots: this.curlSlots ?? [], curlSlotsStatus: this.curlSlotsStatus,
      convHistory: !!st?.conv_history_access, extChat: ids(st?.ext_chat_access), plugins: this.plugins,
      hiring: !!this.hire?.checked, hiringDisabled: !this.hire || this.hire.disabled,
      hiringReason: this.hire?.reasonKey ? tr(this.hire.reasonKey) : "",
      safeStop: !!st?.safe_stop && !listeners.some(l => l.needsHold()),
      pending: st ? pending(st) : [], busy, boardBusy,
      notice: this.notice || (st && !st.can_control ? tr("js.lead.controls.host") : ""),
      ...this.setting,
    };
  }

  change(key: ControlKey, value: boolean | readonly string[], tr: Hooks["tr"]) {
    const s = this.view(tr);
    if (key === "whiteboardOnly") {
      if ((s.boardBusy ?? s.busy) || !s.capable || value === this.on) return;
      void this.board(!!value);
      return;
    }
    if (key === "userMessagePreRouter") {
      if (s.busy || !s.capable || !s.preRouterSupported || typeof value !== "boolean"
          || value === this.preRouterOn) return;
      void this.preRouter(value);
      return;
    }
    if (s.busy) return;
    if (key === "computerUseRemote") {
      if (typeof value !== "boolean" || value === s.computerUseRemote) return;
      // Off clears the bound profile server-side and stays available for a
      // stale grant; on always sends the pair for an offered profile.
      if (!value) void this.write(key, false, { computer_use_remote_access: false });
      else this.bindRemote(s, s.computerRemoteProfile || "");
      return;
    }
    if ((key === "whiteboardSidecar" && (!s.capable || !s.sidecarSupported || !s.whiteboardOnly || s.sidecarBusy))
      || (key === "computerUse" && !s.computerSupported) || (key === "dashboardControl" && !s.dashboardSupported)
      || (key === "curlSlotGrants" && (typeof value === "boolean" || !s.curlSlotsSupported || !curlGrantAllowed(s, value)))
      || (key === "hiring" && s.hiringDisabled)) return;
    void this.write(key, typeof value === "boolean" ? value : [...value]);
  }

  // Off, a pick only selects; on, it rebinds the grant in one write.
  pickProfile(name: string, tr: Hooks["tr"]) {
    const s = this.view(tr);
    if (s.busy || name === s.computerRemoteProfile) return;
    if (s.computerUseRemote) {
      this.bindRemote(s, name);
    } else if (s.computerRemoteSupported && s.computerRemoteProfiles?.some(p => p.name === name)) {
      this.remotePick = name;
      this.draw();
    }
  }

  private bindRemote(s: PanelState, profile: string) {
    if (!s.computerRemoteSupported || !s.computerRemoteProfiles?.some(p => p.name === profile)) return;
    this.remotePick = profile;
    void this.write("computerUseRemote", true,
      { computer_use_remote_access: true, computer_use_remote_profile: profile }, { computerRemoteProfile: profile });
  }

  async workflow(patch: WorkflowPatch, tr: Hooks["tr"]) {
    const s = this.view(tr);
    if (s.busy || !s.capable || this.lifetime.signal.aborted) return;
    const { workflow_mode: mode, workflow_prefer_subagent: posture } = patch;
    if (mode !== undefined) {
      if (!s.workflowModeSupported || posture !== undefined || mode === s.workflowModeEffective
          || (mode === "wsflow" && s.workflowModePlainFolder)
          || (mode === "" ? !s.workflowModeSessionOverride : !isMode(mode))) return;
    } else if (!s.workflowPreferSubagentSupported || posture === s.workflowPreferSubagent
        || (posture === "" ? !s.workflowPreferSubagentSessionOverride : !isPosture(posture))) return;

    // A reset can reveal an inherited override, so wait for the effective value.
    this.setting = {};
    this.notice = "";
    this.draw();
    const path = "/agents/" + encodeURIComponent(this.id) + "/workflow-settings";
    const { status, data, error } = await request<WorkflowResult>(path, this.lifetime.signal, patch);
    if (this.lifetime.signal.aborted) return;
    this.setting = undefined;
    const result = data?.workflow_mode;
    const effective = result?.status === "queued" ? result.to_mode : result?.mode;
    const prefer = data?.workflow_prefer_subagent;
    if (data?.ok && (mode !== undefined ? isMode(effective) : isPosture(prefer))) {
      // Keep unrelated changes from intervening polls. accept() also retires
      // outstanding reads so they cannot revert the acknowledged change.
      if (this.agent) {
        const updated = mode !== undefined
          ? { ...this.agent, workflow_mode_effective: effective, workflow_mode_session_override: mode !== "" }
          : { ...this.agent, workflow_prefer_subagent: prefer, workflow_prefer_subagent_session_override: posture !== "" };
        this.accept(updated);
        for (const listener of this.listeners) listener.saved(updated);
      }
    } else {
      this.error(status === 409 && error === "conversation_busy" ? this.tr("js.workflow_mode.banner.conflict_busy")
        : error || (status ? "HTTP " + status : this.tr("js.post.unreachable")));
      this.draw();
    }
    this.listeners.values().next().value?.refresh();
  }
  stop(key: RestartKey, held: boolean, tr: Hooks["tr"]) {
    const s = this.view(tr);
    if (s.busy || !s.pending?.includes(key) || (!held && !s.safeStop)) return;
    void this.write("stop", held);
  }

  private async write(key: Exclude<WriteKey, "whiteboardOnly" | "userMessagePreRouter">, value: boolean | readonly string[],
    wire?: object, overlay?: Partial<PanelState>) {
    const id = encodeURIComponent(this.id);
    const path = key === "hiring" ? "/s/" + id + "/hiring"
      : "/agents/" + id + (key === "stop" ? "/stop" : key === "dashboardControl" ? "/settings/dashboard-control" : "/settings");
    const body = wire ?? (key === "hiring" ? { enabled: value }
      : key === "stop" ? (value ? {} : { safe_only: true }) : { [settings[key]]: value });
    if (key === "hiring") {
      ++this.hireRead;
      this.hiringPending = true;
    }
    this.setting = key === "stop" ? {} : { [key]: value, ...overlay };
    this.notice = "";
    this.draw();
    const { status, data, error } = await request<Agent>(path, this.lifetime.signal, body);
    if (this.lifetime.signal.aborted) return;
    this.setting = undefined;
    if (key === "hiring") this.hiringPending = false;
    if (key === "hiring" && data) {
      this.hire = (window as LiveWindow).WsSessionHireModel?.toggleView(data);
    } else if (data?.id === this.id) {
      if (key === "stop") for (const listener of this.listeners) listener.markHold(false);
      this.accept(data);
      for (const listener of this.listeners) listener.saved(data);
    } else {
      const unsafe = key === "stop" && !value && status === 409;
      if (unsafe) for (const listener of this.listeners) listener.markHold(true);
      const refused = key === "dashboardControl" && (status === 404 || status === 405);
      this.error(unsafe ? this.tr("js.hold.hint") : refused ? this.tr("js.dc.refused", status)
        : error || (status ? "HTTP " + status : this.tr("js.post.unreachable")));
      // A refused remote bind usually means the profile left the config:
      // re-read support so the stale choice drops instead of being retried.
      if (refused || (key === "computerUseRemote" && status === 400)) this.discover();
      if (key === "hiring") void this.hiring();
      // A refused grant usually means the slot list changed underneath.
      if (key === "curlSlotGrants") this.loadSlots();
    }
    this.draw();
    if (key !== "hiring") this.listeners.values().next().value?.refresh();
  }
}

function bind(hooks: Hooks, summary?: (s: PanelState) => void) {
  const owner = ownerFor(hooks.id);
  const { tr } = hooks;
  let panel: ControlsPanel | undefined;
  let previous: Agent | null | undefined;
  let disposed = false;
  function draw() {
    if (disposed || hooks.hidden()) return;
    const s = owner.view(tr);
    summary?.(s);
    panel?.update(s);
  }
  const unsubscribe = owner.subscribe({
    ...hooks, draw,
    saved(st) {
      previous = st;
      hooks.saved(st);
    },
  });
  function unmount() {
    if (!panel) return;
    panel.destroy();
    panel = undefined;
    owner.panelOpen(false);
  }
  return {
    owner, draw, unmount,
    beginRead() {
      const apply = owner.beginRead();
      return (st: Agent | null) => {
        if (disposed) return;
        const current = apply(st);
        if (current !== undefined) previous = current;
        return current;
      };
    },
    sync(st: Agent | null) {
      if (disposed) return;
      if (previous !== st) {
        previous = st;
        owner.accept(st);
      } else if (panel) owner.syncPrepare();
      draw();
    },
    open(host: HTMLElement, surface: "composer" | "rail", close: () => void, resize?: () => void) {
      if (panel || disposed || hooks.hidden()) return;
      panel = mount(host, {
        surface, tr, close, resize,
        change: (key, value) => owner.change(key, value, tr),
        profile: name => owner.pickProfile(name, tr),
        workflow: patch => { void owner.workflow(patch, tr); },
        prepare: mode => owner.prepare(mode),
        stop: (key, held) => owner.stop(key, held, tr),
      });
      owner.panelOpen(true);
      owner.discover(true, surface === "rail");
    },
    support(load: boolean, rail = false) { if (panel) owner.discover(load, rail); },
    choices(list?: Support[]) { if (!disposed) owner.support(list); },
    back() { return !!panel?.back(); },
    focus() { panel?.focus(); },
    destroy() {
      disposed = true;
      unmount();
      unsubscribe();
    },
  };
}

export function rail(hooks: Hooks, host: HTMLElement, close: () => void, resize: () => void) {
  const live = bind(hooks);
  const events = new AbortController();
  const { signal } = events;
  window.addEventListener("pagehide", close, { signal });
  document.addEventListener("ws-page-visibility", () => { if (hooks.hidden()) close(); }, { signal });
  document.addEventListener("ws-session-reset", close, { signal });
  return {
    beginRead: live.beginRead, choices: live.choices, back: live.back,
    support(load: boolean) {
      live.choices();
      live.support(load, true);
    },
    sync(st: Agent | null) {
      live.sync(st);
      if (st?.lead && !st.is_child && st.can_control && st.status !== "closed" && st.status !== "handed_off") {
        live.open(host, "rail", close, resize);
      } else live.unmount();
    },
    destroy() {
      events.abort();
      live.destroy();
    },
  };
}

export function composer(hooks: Hooks, trigger: HTMLButtonElement, initial: BoardInfo) {
  const { tr } = hooks;
  const doc = trigger.ownerDocument;
  const root = doc.documentElement;
  const badge = trigger.querySelector<HTMLElement>(".d-sc-trigger-count");
  const scheduler = layoutSchedulerFor(window);
  const job = { owner: "session-controls", key: "anchor" };
  let pop: HTMLElement | undefined;
  let events: AbortController | undefined;
  let previous: boolean | undefined;
  const preRouterEligible = trigger.hasAttribute("data-pre-router");
  const live = bind(hooks, s => {
    const on = s.whiteboardOnly;
    if (previous !== on) {
      previous = on;
      root.toggleAttribute("data-wb-only", on);
      trigger.dataset.wbonly = on ? "1" : "0";
      const key = "ws.dashboard.whiteboardFirst." + hooks.id;
      try {
        if (on) localStorage.setItem(key, "on");
        else localStorage.removeItem(key);
      } catch { /* Storage may be unavailable. */ }
    }
    if (preRouterEligible) {
      const preOn = s.userMessagePreRouter ? "1" : "0";
      if (trigger.getAttribute("data-pre-router") !== preOn) trigger.setAttribute("data-pre-router", preOn);
      const preRev = (s.preRouterRevision ?? 0) > 0 ? String(s.preRouterRevision) : null;
      if (preRev) {
        if (trigger.getAttribute("data-pre-router-rev") !== preRev) trigger.setAttribute("data-pre-router-rev", preRev);
      } else if (trigger.hasAttribute("data-pre-router-rev")) {
        trigger.removeAttribute("data-pre-router-rev");
      }
    }
    const count = permissionCount(s);
    const label = count ? tr("js.controls.count", count) : "";
    if (badge && badge.textContent !== label) badge.textContent = label;
    if (badge && badge.hidden !== !count) badge.hidden = !count;
    const title = [tr("js.controls.trigger"), tr("js.controls.whiteboard") + " " + tr(on ? "js.dc.on" : "js.dc.off"), label]
      .filter(Boolean).join(" · ");
    if (trigger.hasAttribute("title")) trigger.removeAttribute("title");
    if (trigger.getAttribute("aria-label") !== title) {
      trigger.setAttribute("aria-label", title);
    }
  });
  live.owner.page(initial);
  live.draw();

  function close(restore = true) {
    if (!pop) return;
    events?.abort();
    scheduler?.cancelOwner(job.owner);
    live.unmount();
    pop.remove();
    pop = undefined;
    trigger.setAttribute("aria-expanded", "false");
    trigger.removeAttribute("aria-controls");
    if (restore && trigger.isConnected) trigger.focus({ preventScroll: true });
  }

  function place() {
    scheduler?.readPhase(() => {
      if (!pop || hooks.hidden()) return;
      const anchor = trigger.getBoundingClientRect();
      const grid = doc.getElementById("grid")?.getBoundingClientRect();
      const gridLeft = grid?.left ?? 0;
      const gridTop = grid?.top ?? 0;
      const ownTopBar = doc.querySelector(".dwrap")?.querySelector(".top")?.getBoundingClientRect();
      const ownTop = ownTopBar && ownTopBar.height > 0 ? ownTopBar.bottom + 8 : 0;
      let parentTop = 0;
      try {
        const frameEl = window.parent !== window ? window.frameElement : null;
        if (frameEl) {
          const frameRect = frameEl.getBoundingClientRect();
          const topBar = window.parent.document?.querySelector(".dwrap")?.querySelector(".top")?.getBoundingClientRect();
          if (topBar && topBar.height > 0) {
            parentTop = topBar.bottom - (frameRect.top + (frameEl.clientTop || 0)) + 8;
          }
        }
      } catch { /* Cross-origin embed cannot inspect parent chrome. */ }
      const stageLeft = gridLeft > 8 ? gridLeft : 8;
      const stageTop = Math.ceil(Math.max(8, gridTop, ownTop, parentTop));
      const availW = Math.max(0, window.innerWidth - stageLeft - 8);
      const maxW = Math.min(600, availW);
      const right = Math.max(8, Math.min(window.innerWidth - stageLeft - maxW, window.innerWidth - anchor.right));
      const bottom = Math.max(8, Math.min(window.innerHeight - (stageTop + 112), window.innerHeight - anchor.top + 8));
      scheduler.writePhase(() => {
        if (!pop) return;
        pop.style.right = right + "px";
        pop.style.maxWidth = maxW + "px";
        pop.style.bottom = bottom + "px";
        pop.style.maxHeight = "calc(100dvh - " + (bottom + stageTop) + "px)";
      }, job);
    }, job);
  }

  function outside(event: Event) {
    const target = event.target;
    if (target instanceof Node && !trigger.contains(target) && !pop?.contains(target)) close(false);
  }

  function toggle() {
    if (pop) return close();
    if (hooks.hidden()) return;
    events = new AbortController();
    const { signal } = events;
    pop = doc.createElement("div");
    pop.className = "d-sc-popover";
    pop.id = "session-controls-popover";
    doc.body.appendChild(pop);
    trigger.setAttribute("aria-expanded", "true");
    trigger.setAttribute("aria-controls", pop.id);
    live.open(pop, "composer", close);
    doc.addEventListener("pointerdown", outside, { capture: true, signal });
    doc.addEventListener("focusin", outside, { signal });
    doc.addEventListener("keydown", e => {
      if (e.key === "Escape" && !e.defaultPrevented) {
        e.preventDefault();
        if (!live.back()) close();
      }
    }, { signal });
    window.addEventListener("resize", place, { signal });
    place();
    live.focus();
    hooks.refresh();
  }

  trigger.addEventListener("click", toggle);
  return {
    sync: live.sync, beginRead: live.beginRead, support: live.support,
    on: () => live.owner.on,
    info: () => live.owner.info(),
    page(info: BoardInfo) { live.owner.page(info); },
    visibility() {
      if (hooks.hidden()) close(false);
      else live.draw();
    },
    destroy() {
      trigger.removeEventListener("click", toggle);
      close(false);
      live.destroy();
    },
  };
}
