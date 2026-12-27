import { curlGrantAllowed, curlSlotsFrom } from "./session-controls-panel.ts";
import { remoteProfiles } from "./session-controls.ts";
import type { ControlKey, ControlPlugin, CurlSlot, PanelState, RemoteProfile, Selections } from "./session-controls.ts";

export interface Harness {
  lead?: boolean;
  available?: boolean;
  whiteboard_sidecar?: boolean;
  user_message_pre_router?: boolean;
  workflow_mode?: boolean;
  workflow_prefer_subagent?: boolean;
  computer_use_access?: boolean;
  computer_use_remote_access?: boolean;
  computer_use_remote_profiles?: unknown;
  curl_access?: boolean;
  dashboard_control?: boolean;
  approval_capabilities?: object;
}

interface Tier {
  name: string;
  bundle?: string;
  tier_bundle_tier?: string;
}

export type PreferSubagent = "on" | "off";

// Client-only ws.dashboard.newSession fields the draft reads. A saved false
// is an explicit uncheck only together with whiteboardSidecarExplicit.
// A marker without a boolean choice is unset.
export interface SavedDraft {
  whiteboardOnly?: boolean;
  whiteboardSidecar?: boolean;
  whiteboardSidecarExplicit?: boolean;
  userMessagePreRouter?: boolean;
}

export interface DraftState extends PanelState {
  workflowPreferSubagentSupported: boolean;
  // Displayed delegation posture: the workspace default until touched.
  workflowPreferSubagent: PreferSubagent;
}

// Launch metadata beyond the shared panel selections. A missing
// whiteboardSidecarExplicit is treated as explicit so that hand-built
// selections can never bypass a capability refusal.
export interface DraftSelections extends Selections {
  // The bound SSH profile; set only while computerUseRemote is on.
  computerUseRemoteProfile?: string;
  whiteboardSidecarExplicit?: boolean;
  sidecarSupported?: boolean;
  workflowPreferSubagent?: PreferSubagent;
}

export function support(h?: Harness | null) {
  const lead = h?.lead === true && h.available === true;
  const computerRemoteSupported = lead && h.computer_use_remote_access === true;
  return {
    dashboardSupported: lead && h.dashboard_control === true,
    computerSupported: lead && h.computer_use_access === true,
    computerRemoteSupported,
    computerRemoteProfiles: computerRemoteSupported ? remoteProfiles(h.computer_use_remote_profiles) : [] as RemoteProfile[],
    curlSupported: lead && h.curl_access === true,
    sidecarSupported: lead && h.whiteboard_sidecar === true,
    preRouterSupported: lead && h.user_message_pre_router === true,
    workflowModeSupported: lead && h.workflow_mode === true,
    workflowPreferSubagentSupported: lead && h.workflow_prefer_subagent === true,
  };
}

function frozenSnapshot(s: DraftSelections & { needsCheck: boolean }) {
  return Object.freeze({
    ...s, extChat: Object.freeze([...s.extChat]),
    curlSlotGrants: Object.freeze(s.curlAccess ? [...(s.curlSlotGrants ?? [])].sort() : []),
  });
}

export type DraftSnapshot = ReturnType<typeof frozenSnapshot>;

// The explicit saved sidecar choice, or undefined when the default applies.
function savedSidecarChoice(saved: SavedDraft): boolean | undefined {
  return saved.whiteboardSidecarExplicit === true && typeof saved.whiteboardSidecar === "boolean"
    ? saved.whiteboardSidecar : undefined;
}

// Rebinds a launch snapshot to the harness answer of its preflight. A
// default-derived sidecar check the harness no longer supports is dropped
// (never a loss); sidecarSupported follows the answer so the saved choice is
// carried forward instead of overwritten.
export function settle(s: DraftSnapshot, h: Harness | null | undefined): DraftSnapshot {
  const sidecarSupported = support(h).sidecarSupported;
  const explicit = s.whiteboardSidecarExplicit !== false;
  return frozenSnapshot({
    ...s, sidecarSupported,
    whiteboardSidecar: s.whiteboardSidecar && s.whiteboardOnly && (explicit || sidecarSupported),
  });
}

// The ws.dashboard.newSession sidecar fields after a launch. Only a launch
// with Whiteboard ON and a supported sidecar writes its value; a forced-off
// launch carries the stored value and a valid marker forward unchanged, and
// an explicit stored choice is never replaced by a default-derived one.
export function sidecarSettings(stored: SavedDraft | null | undefined, s: DraftSelections) {
  const prior: SavedDraft = stored && typeof stored === "object" ? stored : {};
  const priorExplicit = savedSidecarChoice(prior) !== undefined;
  const out: { whiteboardSidecar?: boolean; whiteboardSidecarExplicit?: true } = {};
  const explicit = s.whiteboardSidecarExplicit === true;
  if (s.whiteboardOnly && s.sidecarSupported === true && (explicit || !priorExplicit)) {
    out.whiteboardSidecar = s.whiteboardSidecar === true;
    if (explicit) out.whiteboardSidecarExplicit = true;
    return out;
  }
  if (typeof prior.whiteboardSidecar === "boolean") out.whiteboardSidecar = prior.whiteboardSidecar;
  if (priorExplicit) out.whiteboardSidecarExplicit = true;
  return out;
}

// Never reuse a live owner. Only mode preferences can seed a new draft.
export function createDraft(saved: SavedDraft) {
  const whiteboardOnly = saved.whiteboardOnly !== false;
  // Explicit sidecar choice: undefined means the default applies.
  let sidecarChoice = savedSidecarChoice(saved);
  // A saved explicit check stands for a check the user already made, so the
  // first confirmed answer that cannot honor it reports the loss once.
  let seededCheck = sidecarChoice === true;
  let preferDefault: PreferSubagent = "on";
  let preferTouched = false;
  // The sidecar default is applied only once capability is known, never here.
  const state: DraftState = {
    whiteboardOnly, whiteboardSidecar: false,
    userMessagePreRouter: saved.userMessagePreRouter === true,
    dashboardControl: false, convHistory: false, computerUse: false, computerUseRemote: false,
    computerRemoteProfile: "", curlAccess: false, extChat: [], hiring: false,
    // Slot grants start empty for every draft and are never saved as defaults.
    curlSlotGrants: [], curlSlots: [], curlSlotsStatus: "idle",
    capable: true, sidecarBusy: false, hiringDisabled: true, busy: true, plugins: [], ...support(),
    workflowPreferSubagent: preferDefault,
  };
  let discovery: AbortController | undefined;
  let slotRead: AbortController | undefined;

  function sidecarEligible() {
    return state.whiteboardOnly && state.sidecarSupported;
  }
  function sidecarExplicit() {
    return sidecarChoice !== undefined;
  }

  function change(key: ControlKey, value: boolean | readonly string[]) {
    if (state.busy || key === "hiring") return;
    if (key === "extChat") {
      if (typeof value !== "boolean") state.extChat = [...value];
      return;
    }
    if (key === "curlSlotGrants") {
      if (typeof value !== "boolean" && state.curlSupported && state.curlAccess && curlGrantAllowed(state, value)) {
        state.curlSlotGrants = [...new Set(value)].sort();
      }
      return;
    }
    if (typeof value !== "boolean") return;
    // A sidecar toggle counts as explicit only while the switch is actionable.
    if (key === "whiteboardSidecar" && !sidecarEligible()) return;
    if (value && ((key === "userMessagePreRouter" && !state.preRouterSupported)
        || (key === "dashboardControl" && !state.dashboardSupported)
        || (key === "computerUse" && !state.computerSupported)
        || (key === "computerUseRemote" && !remoteOffered(state.computerRemoteProfile))
        || (key === "curlAccess" && !state.curlSupported))) return;
    if (key === "whiteboardSidecar") sidecarChoice = value;
    const wasWhiteboard = state.whiteboardOnly;
    state[key] = value;
    if (!state.whiteboardOnly) state.whiteboardSidecar = false;
    else if (key === "whiteboardOnly" && !wasWhiteboard && state.sidecarSupported) state.whiteboardSidecar = sidecarChoice ?? true;
  }

  // A profile is granted only by turning the remote switch on with it.
  function remoteOffered(name?: string) {
    return !!name && !!state.computerRemoteSupported && !!state.computerRemoteProfiles?.some(p => p.name === name);
  }

  // Selects the SSH profile. It never turns the remote grant on.
  function pickProfile(name: string) {
    if (state.busy || !remoteOffered(name)) return;
    state.computerRemoteProfile = name;
  }

  function toggleWorkflowPreferSubagent() {
    if (state.busy || !state.workflowPreferSubagentSupported) return;
    preferTouched = true;
    state.workflowPreferSubagent = state.workflowPreferSubagent === "on" ? "off" : "on";
  }

  // The workspace-effective non-session value; absent means builtin on. A
  // touched toggle keeps its explicit value.
  function setWorkflowPreferSubagentDefault(value?: unknown) {
    preferDefault = value === "off" ? "off" : "on";
    if (!preferTouched) state.workflowPreferSubagent = preferDefault;
  }

  // Unknown support during a reconnect disables the switches without losing
  // intent. Report a confirmed loss before the next launch can proceed.
  function update(h: Harness | null | undefined, busy: boolean, readOnly: boolean) {
    Object.assign(state, support(h), { busy, readOnly });
    if (busy || h === undefined) return false;
    // A default-derived sidecar check is cleared silently, never a loss.
    const seeded = seededCheck;
    seededCheck = false;
    const removed = (sidecarExplicit() && !state.sidecarSupported && (state.whiteboardSidecar || (seeded && state.whiteboardOnly)))
      || (state.userMessagePreRouter && !state.preRouterSupported)
      || (state.dashboardControl && !state.dashboardSupported)
      || (state.computerUse && !state.computerSupported)
      || (state.computerUseRemote && !remoteOffered(state.computerRemoteProfile))
      || (state.curlAccess && !state.curlSupported)
      || (preferTouched && !state.workflowPreferSubagentSupported);
    if (!sidecarEligible()) state.whiteboardSidecar = false;
    else if (!state.whiteboardSidecar && sidecarChoice !== false) state.whiteboardSidecar = true;
    state.userMessagePreRouter &&= state.preRouterSupported;
    state.dashboardControl &&= state.dashboardSupported;
    state.computerUse &&= state.computerSupported;
    // A vanished or unsupported profile turns the grant off and clears the
    // choice; it never moves to another profile.
    if (!remoteOffered(state.computerRemoteProfile)) {
      state.computerUseRemote = false;
      state.computerRemoteProfile = "";
    }
    const offered = state.computerRemoteProfiles ?? [];
    if (!state.computerRemoteProfile && !removed && offered.length === 1) state.computerRemoteProfile = offered[0]?.name ?? "";
    state.curlAccess &&= state.curlSupported;
    if (!state.curlAccess) state.curlSlotGrants = [];
    if (!state.workflowPreferSubagentSupported) {
      preferTouched = false;
      state.workflowPreferSubagent = preferDefault;
    }
    return removed;
  }

  // A default-derived sidecar check never blocks Claude Import.
  function importBlocked() {
    return (state.whiteboardSidecar && sidecarExplicit()) || preferTouched
      || state.userMessagePreRouter || state.computerUse || state.computerUseRemote || state.curlAccess || state.extChat.length > 0;
  }

  function snapshot(): DraftSnapshot {
    return frozenSnapshot({
      needsCheck: importBlocked() || state.whiteboardSidecar || state.dashboardControl || state.convHistory,
      whiteboardOnly: state.whiteboardOnly, whiteboardSidecar: state.whiteboardSidecar,
      whiteboardSidecarExplicit: sidecarExplicit(), sidecarSupported: state.sidecarSupported,
      userMessagePreRouter: state.userMessagePreRouter,
      dashboardControl: state.dashboardControl, convHistory: state.convHistory,
      computerUse: state.computerUse, curlAccess: state.curlAccess, extChat: state.extChat, hiring: false,
      computerUseRemote: state.computerUseRemote,
      computerUseRemoteProfile: state.computerUseRemote ? state.computerRemoteProfile : undefined,
      curlSlotGrants: state.curlSlotGrants,
      workflowPreferSubagent: preferTouched ? state.workflowPreferSubagent : undefined,
    });
  }

  // Plugins and HTTP auth slots are rediscovered together so a launch
  // verifies every grant against one fresh answer.
  async function discover() {
    const [plugins, slots] = await Promise.all([discoverPlugins(), discoverSlots()]);
    return plugins && slots;
  }

  async function discoverPlugins() {
    discovery?.abort();
    discovery = new AbortController();
    const { signal } = discovery;
    let plugins: ControlPlugin[] = [];
    try {
      const response = await fetch("/api/ext/chat/plugins", { credentials: "same-origin", cache: "no-store", signal });
      const data = response.ok ? await response.json() as { plugins?: ControlPlugin[] } : null;
      if (Array.isArray(data?.plugins)) {
        plugins = data.plugins.filter(p => typeof p?.plugin_id === "string" && p.plugin_id.trim());
      }
    } catch { /* Missing discovery cannot authorize any plugin. */ }
    if (signal.aborted) return false;
    state.plugins = plugins;
    return true;
  }

  // The owner slot list the draft offers. A failed read keeps no list, so no
  // grant can be added or launched until a later read succeeds.
  async function discoverSlots() {
    slotRead?.abort();
    slotRead = new AbortController();
    const { signal } = slotRead;
    if (state.curlSlotsStatus !== "ready") state.curlSlotsStatus = "loading";
    let slots: CurlSlot[] | undefined;
    try {
      const response = await fetch("/api/http-auth/slots", { credentials: "same-origin", cache: "no-store", signal });
      slots = response.ok ? curlSlotsFrom(await response.json()) : undefined;
    } catch { /* Missing discovery cannot authorize any slot. */ }
    if (signal.aborted) return false;
    state.curlSlots = slots ?? [];
    state.curlSlotsStatus = slots ? "ready" : "error";
    return true;
  }

  // A default-derived sidecar the answer no longer supports is not a refusal;
  // settle() drops it before the launch is posted.
  function validate(s: DraftSelections, h: Harness, tiers: Tier[] | undefined, label: string, tier?: Tier, workflowMode?: string) {
    const caps = support(h);
    const prefer = s.workflowPreferSubagent;
    if ((s.whiteboardSidecar && (!s.whiteboardOnly || (!caps.sidecarSupported && s.whiteboardSidecarExplicit !== false)))
        || (s.userMessagePreRouter && !caps.preRouterSupported)
        || (s.computerUse && !caps.computerSupported)
        || (s.computerUseRemote && !caps.computerRemoteProfiles.some(p => p.name === s.computerUseRemoteProfile))
        || (!s.computerUseRemote && s.computerUseRemoteProfile !== undefined)
        || (s.curlAccess && !caps.curlSupported)
        || (s.dashboardControl && !caps.dashboardSupported)
        || (!!workflowMode && !caps.workflowModeSupported)
        || (prefer !== undefined && ((prefer !== "on" && prefer !== "off") || !caps.workflowPreferSubagentSupported))
        || s.extChat.some(id => !state.plugins.some(p => p.plugin_id.trim() === id))
        || ((s.curlSlotGrants?.length ?? 0) > 0 && (!s.curlAccess || state.curlSlotsStatus !== "ready"
          || s.curlSlotGrants!.some(id => !state.curlSlots?.some(x => x.id === id && x.visibility === "explicit-grant"))))) {
      return "js.controls.changed";
    }
    return metadataError(h, tiers, label, tier);
  }

  return {
    state, change, pickProfile, update, snapshot, discover, importBlocked, validate,
    toggleWorkflowPreferSubagent, setWorkflowPreferSubagentDefault, settle, sidecarSettings,
    destroy: () => {
      discovery?.abort();
      slotRead?.abort();
    },
  };
}

// The strict decoder gained labels and bundle provenance with the catalog's
// approval_capabilities object. Old catalogs already offered concrete tiers,
// so a tier name alone is insufficient evidence for either wire field.
function metadataError(h: Harness, tiers: Tier[] | undefined, label: string, tier?: Tier) {
  const modern = (!!h.approval_capabilities && typeof h.approval_capabilities === "object")
    || h.whiteboard_sidecar === true || h.computer_use_access === true || h.computer_use_remote_access === true
    || h.curl_access === true;
  const offered = tier && Array.isArray(tiers) ? tiers.find(t => t.name === tier.name) : undefined;
  if (label && !modern && !offered?.bundle) return "js.controls.label_unsupported";
  if (tier?.bundle && offered?.bundle !== tier.bundle) return "js.controls.changed";
  if (tier?.tier_bundle_tier && offered?.tier_bundle_tier !== tier.tier_bundle_tier) return "js.controls.changed";
  return "";
}
