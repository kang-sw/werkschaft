// The renderer is shared by two live views and an isolated creation draft.
// A live owner retains values, never a surface's DOM or an unmounted listener.
export interface Selections {
  whiteboardOnly: boolean;
  whiteboardSidecar: boolean;
  userMessagePreRouter: boolean;
  dashboardControl: boolean;
  convHistory: boolean;
  extChat: readonly string[];
  computerUse: boolean;
  curlAccess: boolean;
  // Explicit-grant HTTP auth slot IDs this session may use while curlAccess
  // is on. Owned per session: never a saved default for another session.
  curlSlotGrants?: readonly string[];
  hiring: boolean;
}

export type ControlKey = keyof Selections;
export type RestartKey = Exclude<ControlKey, "whiteboardOnly" | "whiteboardSidecar" | "userMessagePreRouter" | "curlAccess" | "curlSlotGrants" | "hiring">;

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
  provider_ref?: string;
}

export type CurlSlotsStatus = "idle" | "loading" | "ready" | "error";

export interface ControlPlugin {
  plugin_id: string;
  display_name?: string;
  status?: string;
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
  curlSupported: boolean;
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
  workflow?: (patch: WorkflowPatch) => void;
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
