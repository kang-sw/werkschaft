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
  hiring: boolean;
}

export type ControlKey = keyof Selections;
export type RestartKey = Exclude<ControlKey, "whiteboardOnly" | "whiteboardSidecar" | "userMessagePreRouter" | "curlAccess" | "hiring">;

export interface ControlPlugin {
  plugin_id: string;
  display_name?: string;
  status?: string;
}

export interface PanelState extends Selections {
  capable: boolean;
  sidecarSupported: boolean;
  sidecarBusy: boolean;
  preRouterSupported: boolean;
  workflowModeSupported?: boolean;
  preRouterRevision?: number;
  dashboardSupported: boolean;
  computerSupported: boolean;
  curlSupported: boolean;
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
  stop?: (key: RestartKey, held: boolean) => void;
  close: () => void;
  resize?: () => void;
}

export interface ControlsPanel {
  update(state: PanelState): void;
  focus(): void;
  destroy(): void;
}
