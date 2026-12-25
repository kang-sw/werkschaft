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
  curlAccess: boolean;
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
  // The daemon advertises the remote grant. A stale live grant without it
  // stays visible and revocable.
  computerRemoteSupported?: boolean;
  computerRemoteProfiles?: readonly RemoteProfile[];
  // The bound profile while the remote grant is on, else the pending choice.
  computerRemoteProfile?: string;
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
  // Picks the SSH profile for remote desktop control. Never grants by itself.
  profile?: (name: string) => void;
  stop?: (key: RestartKey, held: boolean) => void;
  close: () => void;
  resize?: () => void;
}

export interface ControlsPanel {
  update(state: PanelState): void;
  focus(): void;
  destroy(): void;
}
