import type { ControlKey, ControlPlugin, PanelState, Selections } from "./session-controls.ts";

export interface Harness {
  lead?: boolean;
  available?: boolean;
  whiteboard_sidecar?: boolean;
  user_message_pre_router?: boolean;
  workflow_mode?: boolean;
  computer_use_access?: boolean;
  curl_access?: boolean;
  dashboard_control?: boolean;
  approval_capabilities?: object;
}

interface Tier {
  name: string;
  bundle?: string;
  tier_bundle_tier?: string;
}

export function support(h?: Harness | null) {
  const lead = h?.lead === true && h.available === true;
  return {
    dashboardSupported: lead && h.dashboard_control === true,
    computerSupported: lead && h.computer_use_access === true,
    curlSupported: lead && h.curl_access === true,
    sidecarSupported: lead && h.whiteboard_sidecar === true,
    preRouterSupported: lead && h.user_message_pre_router === true,
    workflowModeSupported: lead && h.workflow_mode === true,
  };
}

// Never reuse a live owner. Only mode preferences can seed a new draft.
export function createDraft(saved: { whiteboardOnly?: boolean; whiteboardSidecar?: boolean; userMessagePreRouter?: boolean }) {
  const whiteboardOnly = saved.whiteboardOnly !== false;
  const state: PanelState = {
    whiteboardOnly, whiteboardSidecar: whiteboardOnly && saved.whiteboardSidecar === true,
    userMessagePreRouter: saved.userMessagePreRouter === true,
    dashboardControl: false, convHistory: false, computerUse: false, curlAccess: false, extChat: [], hiring: false,
    capable: true, sidecarBusy: false, hiringDisabled: true, busy: true, plugins: [], ...support(),
  };
  let discovery: AbortController | undefined;

  function change(key: ControlKey, value: boolean | readonly string[]) {
    if (state.busy || key === "hiring") return;
    if (key === "extChat") {
      if (typeof value !== "boolean") state.extChat = [...value];
      return;
    }
    if (typeof value !== "boolean") return;
    if (value && ((key === "whiteboardSidecar" && (!state.whiteboardOnly || !state.sidecarSupported))
        || (key === "userMessagePreRouter" && !state.preRouterSupported)
        || (key === "dashboardControl" && !state.dashboardSupported)
        || (key === "computerUse" && !state.computerSupported)
        || (key === "curlAccess" && !state.curlSupported))) return;
    state[key] = value;
    if (!state.whiteboardOnly) state.whiteboardSidecar = false;
  }

  // Unknown support during a reconnect disables the switches without losing
  // intent. Report a confirmed loss before the next launch can proceed.
  function update(h: Harness | null | undefined, busy: boolean, readOnly: boolean) {
    Object.assign(state, support(h), { busy, readOnly });
    if (busy || h === undefined) return false;
    const removed = (state.whiteboardSidecar && !state.sidecarSupported)
      || (state.userMessagePreRouter && !state.preRouterSupported)
      || (state.dashboardControl && !state.dashboardSupported)
      || (state.computerUse && !state.computerSupported)
      || (state.curlAccess && !state.curlSupported);
    state.whiteboardSidecar &&= state.sidecarSupported;
    state.userMessagePreRouter &&= state.preRouterSupported;
    state.dashboardControl &&= state.dashboardSupported;
    state.computerUse &&= state.computerSupported;
    state.curlAccess &&= state.curlSupported;
    return removed;
  }

  function importBlocked() {
    return state.whiteboardSidecar || state.userMessagePreRouter || state.computerUse || state.curlAccess || state.extChat.length > 0;
  }

  function snapshot() {
    return Object.freeze({
      needsCheck: importBlocked() || state.dashboardControl || state.convHistory,
      whiteboardOnly: state.whiteboardOnly, whiteboardSidecar: state.whiteboardSidecar,
      userMessagePreRouter: state.userMessagePreRouter,
      dashboardControl: state.dashboardControl, convHistory: state.convHistory,
      computerUse: state.computerUse, curlAccess: state.curlAccess, extChat: Object.freeze([...state.extChat]), hiring: false,
    });
  }

  async function discover() {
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

  function validate(s: Selections, h: Harness, tiers: Tier[] | undefined, label: string, tier?: Tier, workflowMode?: string) {
    const caps = support(h);
    if ((s.whiteboardSidecar && (!s.whiteboardOnly || !caps.sidecarSupported))
        || (s.userMessagePreRouter && !caps.preRouterSupported)
        || (s.computerUse && !caps.computerSupported)
        || (s.curlAccess && !caps.curlSupported)
        || (s.dashboardControl && !caps.dashboardSupported)
        || (!!workflowMode && !caps.workflowModeSupported)
        || s.extChat.some(id => !state.plugins.some(p => p.plugin_id.trim() === id))) {
      return "js.controls.changed";
    }
    return metadataError(h, tiers, label, tier);
  }

  return { state, change, update, snapshot, discover, importBlocked, validate, destroy: () => discovery?.abort() };
}

// The strict decoder gained labels and bundle provenance with the catalog's
// approval_capabilities object. Old catalogs already offered concrete tiers,
// so a tier name alone is insufficient evidence for either wire field.
function metadataError(h: Harness, tiers: Tier[] | undefined, label: string, tier?: Tier) {
  const modern = (!!h.approval_capabilities && typeof h.approval_capabilities === "object")
    || h.whiteboard_sidecar === true || h.computer_use_access === true || h.curl_access === true;
  const offered = tier && Array.isArray(tiers) ? tiers.find(t => t.name === tier.name) : undefined;
  if (label && !modern && !offered?.bundle) return "js.controls.label_unsupported";
  if (tier?.bundle && offered?.bundle !== tier.bundle) return "js.controls.changed";
  if (tier?.tier_bundle_tier && offered?.tier_bundle_tier !== tier.tier_bundle_tier) return "js.controls.changed";
  return "";
}
