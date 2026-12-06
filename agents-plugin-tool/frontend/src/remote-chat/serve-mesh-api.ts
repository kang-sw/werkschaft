import type { AccountRequest } from "./adapters-account.ts";

export interface MeshStatusPeer { host_id: string; host_label: string; sessions: number }
export interface MeshStatusBreaker {
  pair_id: string; local_session_label: string; peer_host_label: string; peer_session_label: string; until: string;
}
export interface MeshRosterWarning { host_id: string; host_label: string; seq: number; reason: "unavailable" | "hash_mismatch" }
export interface MeshStatus {
  available: boolean; mesh_enabled: boolean; paused: boolean; pause_seq: number; paused_by: string;
  connection_state: "disconnected" | "connecting" | "connected" | "error";
  peers: MeshStatusPeer[]; breakers: MeshStatusBreaker[]; roster_warnings: MeshRosterWarning[];
}
/** Shares LocalRemoteAPI's fetch headers, abort handling and RemoteRequestError codes. */
export class ServeMeshAPI {
  private readonly request: AccountRequest;
  constructor(request: AccountRequest) { this.request = request; }
  getMeshStatus(signal?: AbortSignal): Promise<MeshStatus> { return this.request("serve/mesh", "GET", undefined, signal); }
  setMeshEnabled(enabled: boolean, signal?: AbortSignal): Promise<MeshStatus> {
    return this.request("serve/mesh/enabled", "POST", { enabled }, signal);
  }
  setMeshPaused(paused: boolean, signal?: AbortSignal): Promise<MeshStatus> {
    return this.request("serve/mesh/pause", "POST", { paused }, signal);
  }
  resetMeshBreakers(pairId?: string, signal?: AbortSignal): Promise<MeshStatus> {
    return this.request("serve/mesh/breakers/reset", "POST", pairId === undefined ? {} : { pair_id: pairId }, signal);
  }
}
