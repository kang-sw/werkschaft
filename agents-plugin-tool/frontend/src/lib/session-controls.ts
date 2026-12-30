// The renderer is shared by two live views and an isolated creation draft.
// A live owner retains values, never a surface's DOM or an unmounted listener.
export interface Selections {
  whiteboardOnly: boolean;
  whiteboardSidecar: boolean;
  userMessagePreRouter: boolean;
  dashboardControl: boolean;
  convHistory: boolean;
  extChat: readonly string[];
  // Local desktop control (computer_use_access).
  computerUse: boolean;
  // Remote desktop control (computer_use_remote_access) over one SSH profile.
  computerUseRemote: boolean;
  // Explicit HTTP auth slot IDs belong to one lead and are never saved as defaults.
  curlSlotGrants?: readonly string[];
  hiring: boolean;
}

// Non-secret display metadata of one configured SSH profile; os may be empty.
export interface RemoteProfile {
  name: string;
  host: string;
  os?: string;
}

// Keeps only well-formed {name, host, os} entries, first name wins. Any other
// member the answer carries is dropped, never displayed. The name is the exact
// wire value the daemon matches.
export function remoteProfiles(list: unknown): RemoteProfile[] {
  const out: RemoteProfile[] = [];
  if (!Array.isArray(list)) return out;
  for (const item of list) {
    const name = typeof item?.name === "string" && item.name.trim() ? item.name : "";
    if (!name || out.some(p => p.name === name)) continue;
    const os = typeof item.os === "string" ? item.os.trim() : "";
    out.push({ name, host: typeof item.host === "string" ? item.host.trim() : "", ...(os ? { os } : {}) });
  }
  return out;
}

export type ControlKey = keyof Selections;
export type RestartKey = Exclude<ControlKey, "whiteboardOnly" | "whiteboardSidecar" | "userMessagePreRouter" | "curlSlotGrants" | "hiring">;

// Owner-visible metadata of one HTTP auth slot (GET /api/http-auth/slots).
// The view never carries secret material.
export interface CurlSlot {
  id: string;
  slot: string;
  alias?: string;
  target_url: string;
  visibility: string;
  auth_method: string;
  allow_http_plaintext?: boolean;
  git_host?: string;
  linked_provider?: string;
}

export type CurlSlotsStatus = "idle" | "loading" | "ready" | "error";

export interface ControlPlugin {
  plugin_id: string;
  display_name?: string;
  status?: string;
}

export type PrepareMode = "off" | "shadow" | "warn" | "enforce";

export interface PrepareState {
  mode: PrepareMode;
  // A session source may belong to an ancestor. Only the selected session can reset.
  overridden: boolean;
  pending?: boolean;
  changed?: boolean;
}

export type WorkflowMode = "wsflow" | "vanilla";
export type WorkflowPosture = "on" | "off";

// Empty clears this session's override. Leave the other field untouched.
export type WorkflowPatch =
  | { workflow_mode: WorkflowMode | ""; workflow_prefer_subagent?: never }
  | { workflow_prefer_subagent: WorkflowPosture | ""; workflow_mode?: never };

export interface PanelState extends Selections {
  capable: boolean;
  sidecarSupported: boolean;
  sidecarBusy: boolean;
  preRouterSupported: boolean;
  preRouterRevision?: number;
  // Present only for an eligible live session with a valid config snapshot.
  prepare?: PrepareState;
  workflowModeSupported?: boolean;
  workflowModeEffective?: WorkflowMode;
  workflowModeWorkspace?: WorkflowMode;
  workflowModePlainFolder?: boolean;
  workflowModeSessionOverride?: boolean;
  workflowPreferSubagentSupported?: boolean;
  workflowPreferSubagent?: WorkflowPosture;
  workflowPreferSubagentWorkspace?: WorkflowPosture;
  workflowPreferSubagentSessionOverride?: boolean;
  dashboardSupported: boolean;
  computerSupported: boolean;
  // The daemon advertises the remote grant. A stale live grant without it
  // stays visible and revocable.
  computerRemoteSupported?: boolean;
  computerRemoteProfiles?: readonly RemoteProfile[];
  // The bound profile while the remote grant is on, else the pending choice.
  computerRemoteProfile?: string;
  curlSlotsSupported: boolean;
  curlSlots?: readonly CurlSlot[];
  curlSlotsStatus?: CurlSlotsStatus;
  plugins: readonly ControlPlugin[];
  hiringDisabled: boolean;
  hiringReason?: string;
  // Revision changes invalidate an active hold even after a flip back.
  revision?: number;
  pending?: readonly RestartKey[];
  readOnly?: boolean;
  busy: boolean;
  // Live same-origin LAN viewers may toggle whiteboardOnly without the
  // privileged host-control grant; drafts omit it and use busy.
  boardBusy?: boolean;
  safeStop?: boolean;
  notice?: string;
}

export interface PanelOptions {
  surface: "composer" | "rail" | "new";
  tr: (key: string, ...args: unknown[]) => string;
  change: (key: ControlKey, value: boolean | readonly string[]) => void;
  // Picks the SSH profile for remote desktop control. Never grants by itself.
  profile?: (name: string) => void;
  workflow?: (patch: WorkflowPatch) => void;
  // Empty resets the selected session and sends no value on the wire.
  prepare?: (mode: PrepareMode | "") => void;
  stop?: (key: RestartKey, held: boolean) => void;
  close: () => void;
  resize?: () => void;
  /** Open Settings → HTTP Auth Store; the panel falls back to wsOpenSettings or a new tab. */
  openStore?: () => void;
}

export interface ControlsPanel {
  update(state: PanelState): void;
  back(): boolean;
  focus(): void;
  destroy(): void;
}
