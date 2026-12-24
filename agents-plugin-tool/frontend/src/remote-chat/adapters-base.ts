import { parseOptionalAttachments } from "./attachments-model.ts";
import { validateTransferEnvelope } from "./adapters-attachments.ts";
import { validateRoomHostEnvelope } from "./room-wire.ts";
import { validateRelayURL } from "./crypto.ts";
import { parseMeshNotice } from "./mesh-notice.ts";
import type {
  BindingMode, CFDeployStatus, DeviceEnvelope, HostEnvelope, HostRecord,
  SessionDirectoryEntry,
} from "./types.ts";

export type AdapterState = "connecting" | "connected" | "reconnecting" | "disconnected";
export type AdapterEvent =
  | (HostEnvelope & { fromFlush?: boolean; relaySeq?: number })
  | { type: "accepted"; envelopeId: string }
  | { type: "flush_complete"; headSeq: number }
  | { type: "gap_detected"; earliestSeq: number }
  | { type: "state"; state: AdapterState; error?: string }
  | { type: "revoked" }
  | { type: "error"; envelopeId?: string; code: string; message?: string }
  | ({ type: "cf_deploy_progress" } & CFDeployStatus);

export interface HostAdapter {
  readonly hostRecord?: HostRecord;
  readonly hostId: string;
  readonly isLocal: boolean;
  readonly tracksRelayAccept?: boolean;
  readonly connectionState?: AdapterState;
  connect(): void;
  disconnect(): void;
  reconnectNow?(): void;
  send(envelope: DeviceEnvelope, onEnvelope?: (id: string) => void): Promise<void>;
  /** Fulfillment means the event is durable. A rejection prevents its ACK. */
  subscribe(listener: (event: AdapterEvent) => Promise<void> | void): () => void;
  ownConversation(convId: string): void;
  ack(convId: string, seq: number): Promise<void>;
  setSessionBinding?(sessionId: string, mode: BindingMode): Promise<SessionDirectoryEntry>;
}

export interface AdapterSocket {
  readonly readyState: number;
  onopen: ((event: Event) => void) | null;
  onmessage: ((event: MessageEvent) => void) | null;
  onclose: ((event: CloseEvent) => void) | null;
  onerror: ((event: Event) => void) | null;
  send(data: string): void;
  close(code?: number, reason?: string): void;
}
export type SocketFactory = (url: string, protocols?: string[]) => AdapterSocket;
export interface AdapterTimers {
  setTimeout(callback: () => void, delay: number): unknown;
  clearTimeout(timer: unknown): void;
}
export const browserTimers: AdapterTimers = {
  setTimeout: (callback, delay) => globalThis.setTimeout(callback, delay),
  clearTimeout: (timer) => globalThis.clearTimeout(timer as number),
};
export interface AdapterOptions {
  socketFactory?: SocketFactory;
  timers?: AdapterTimers;
  heartbeatMs?: number;
  retryInitialMs?: number;
  retryMaxMs?: number;
}
const hostTypes = new Set(["directory_snapshot", "directory_delta", "reply", "receipt", "turn_status", "system_notice", "room_sync_manifest", "room_sync_event", "transfer_approval_request", "transfer_approval_status"]);

export function object(value: unknown): Record<string, unknown> {
  if (!value || typeof value !== "object" || Array.isArray(value)) throw new Error("Invalid remote frame");
  return value as Record<string, unknown>;
}
export function sequence(value: unknown): number {
  if (typeof value !== "number" || !Number.isSafeInteger(value) || value < 0) throw new Error("Invalid remote sequence");
  return value;
}
function stringFields(frame: Record<string, unknown>, fields: readonly string[]): void {
  if (fields.some((field) => typeof frame[field] !== "string")) throw new Error("Invalid host envelope fields");
}
function member(value: unknown, allowed: readonly string[]): boolean {
  return typeof value === "string" && allowed.includes(value);
}
function optionalCounts(record: Record<string, unknown>, message: string): void {
  for (const key of ["subagent_count", "background_task_count"] as const) {
    const value = record[key];
    if (value !== undefined && (typeof value !== "number" || !Number.isSafeInteger(value) || value < 0)) {
      throw new Error(message);
    }
  }
}
function directoryEntries(value: unknown): void {
  if (!Array.isArray(value)) throw new Error("Invalid directory entries");
  for (const item of value) {
    const entry = object(item);
    stringFields(entry, ["session_reply_id", "session_label", "dir_name", "branch_name", "harness", "status", "updated_at"]);
    for (const key of ["workspace_key", "workspace_name", "worktree_key"]) {
      if (entry[key] !== undefined && typeof entry[key] !== "string") throw new Error("Invalid directory metadata");
    }
    for (const key of ["is_root", "is_plain_folder"]) {
      if (entry[key] !== undefined && typeof entry[key] !== "boolean") throw new Error("Invalid directory metadata");
    }
    optionalCounts(entry, "Invalid directory metadata");
    if (typeof entry.hosted !== "boolean"
      || !member(entry.binding_mode, ["unbound", "local_only", "remote_bound"])
      || !member(entry.delivery_mode, ["auto-wake", "manual-poll", "stopped", "ineligible"])
      || !member(entry.turn_state, ["idle", "busy", "stopped"])) {
      throw new Error("Invalid directory entry");
    }
  }
}
export function hostEnvelope(value: unknown): HostEnvelope {
  const frame = object(value);
  if (frame.v !== 1 || typeof frame.type !== "string" || !hostTypes.has(frame.type) || typeof frame.ts !== "string") {
    throw new Error("Invalid host envelope");
  }
  if (frame.type === "transfer_approval_request" || frame.type === "transfer_approval_status") {
    validateTransferEnvelope(frame);
    return frame as unknown as HostEnvelope;
  }
  if (frame.type === "reply" || frame.type === "room_sync_event") parseOptionalAttachments(frame);
  if ((frame.type === "directory_snapshot" || frame.type === "directory_delta")
    && frame.attachments !== undefined && typeof frame.attachments !== "boolean") throw new Error("Invalid attachment capability");
  if (frame.type === "room_sync_manifest" || frame.type === "room_sync_event") {
    validateRoomHostEnvelope(frame);
    return frame as unknown as HostEnvelope;
  }
  if ((frame.type === "directory_snapshot" || frame.type === "directory_delta")
    && frame.daemon_room_fanout !== undefined && typeof frame.daemon_room_fanout !== "boolean") throw new Error("Invalid room capability");
  if (frame.type === "directory_snapshot") {
    directoryEntries(frame.entries);
  } else if (frame.type === "directory_delta") {
    directoryEntries(frame.upsert);
    if (!Array.isArray(frame.remove) || frame.remove.some((id) => typeof id !== "string")) throw new Error("Invalid directory removals");
    if (frame.mesh_notice !== undefined) {
      const notice = (frame.upsert as unknown[]).length === 0 && frame.remove.length === 0 ? parseMeshNotice(frame.mesh_notice) : undefined;
      if (notice) frame.mesh_notice = notice;
      else delete frame.mesh_notice;
    }
  } else {
    // Global turn events deliberately carry an empty conv_id.
    stringFields(frame, ["event_id", "conv_id", "session_reply_id"]);
    switch (frame.type) {
      case "reply":
        stringFields(frame, ["handle", "text"]);
        break;
      case "receipt":
        stringFields(frame, ["orig_event_id", "reason"]);
        if (!member(frame.status, ["delivered_to_mailbox", "consumed_by_cli", "rejected"])) throw new Error("Invalid receipt status");
        break;
      case "turn_status":
        if (!member(frame.status, ["turn_busy", "turn_idle", "turn_ended_no_reply"])) throw new Error("Invalid turn status");
        optionalCounts(frame, "Invalid turn status");
        break;
      case "system_notice":
        stringFields(frame, ["text"]);
        break;
    }
  }
  if (frame.seq !== undefined) sequence(frame.seq);
  return frame as unknown as HostEnvelope;
}
function relayBase(raw: string, websocket: boolean): URL {
  const url = new URL(validateRelayURL(raw));
  url.protocol = websocket
    ? (url.protocol === "https:" || url.protocol === "wss:" ? "wss:" : "ws:")
    : (url.protocol === "https:" || url.protocol === "wss:" ? "https:" : "http:");
  url.pathname = url.pathname.replace(/\/$/, "");
  return url;
}
export function relayEndpoint(raw: string, path: string, websocket = false): URL {
  const url = relayBase(raw, websocket);
  url.pathname = url.pathname.replace(/\/+$/, "") + path;
  return url;
}

/** One receive chain spans reconnects so async persistence cannot be overtaken. */
export abstract class SocketHostAdapter implements HostAdapter {
  abstract readonly hostId: string;
  abstract readonly isLocal: boolean;
  protected socket: AdapterSocket | undefined;
  protected stopped = true;
  protected revoked = false;
  protected readonly timers: AdapterTimers;
  protected readonly options: AdapterOptions;
  private readonly listeners = new Set<(event: AdapterEvent) => Promise<void> | void>();
  private receiving: Promise<void> = Promise.resolve();
  protected generation = 0;
  private reconnectTimer: unknown;
  private probeTimer: unknown;
  connectionState: AdapterState = "disconnected";
  private heartbeatTimer: unknown;
  private awaitingPong = false;
  private retryDelay: number;
  private readonly retryInitial: number;
  private readonly retryMax: number;
  private readonly heartbeatMs: number;
  private readonly socketFactory: SocketFactory;

  constructor(options: AdapterOptions) {
    this.options = options;
    this.timers = options.timers ?? browserTimers;
    this.socketFactory = options.socketFactory ?? ((url, protocols) => new WebSocket(url, protocols));
    this.retryInitial = Math.max(1, options.retryInitialMs ?? 1000);
    this.retryMax = Math.max(this.retryInitial, options.retryMaxMs ?? 30000);
    this.retryDelay = this.retryInitial;
    this.heartbeatMs = Math.min(25000, Math.max(1, options.heartbeatMs ?? 20000));
  }

  subscribe(listener: (event: AdapterEvent) => Promise<void> | void): () => void {
    this.listeners.add(listener);
    return () => { this.listeners.delete(listener); };
  }
  protected async emit(event: AdapterEvent): Promise<void> {
    // Invoke every listener even if one rejects, then join all writes before ACK.
    const results = await Promise.allSettled([...this.listeners].map(async (listener) => listener(event)));
    const failure = results.find((result) => result.status === "rejected");
    if (failure?.status === "rejected") throw failure.reason;
  }
  private notify(event: AdapterEvent): void {
    if (event.type === "state") this.connectionState = event.state;
    void this.emit(event).catch(() => { /* State observers cannot acknowledge data. */ });
  }
  connect(): void {
    if (!this.stopped || this.revoked) return;
    this.stopped = false;
    this.retryDelay = this.retryInitial;
    this.open(false);
  }
  disconnect(): void {
    this.generation++;
    this.stopped = true;
    this.teardownSocket();
  }
  private teardownSocket(): void {
    this.clearTimers();
    const socket = this.socket;
    this.socket = undefined;
    socket?.close(1000);
    this.notify({ type: "state", state: "disconnected" });
  }
  reconnectNow(): void {
    if (this.revoked || this.stopped) return;
    this.teardownSocket();
    this.retryDelay = this.retryInitial;
    this.open(false);
  }
  probeOrReconnect(): void {
    if (this.revoked || this.probeTimer !== undefined) return;
    const socket = this.socket;
    if (!socket || socket.readyState !== 1 || this.stopped) { this.reconnectNow(); return; }
    this.stopHeartbeat();
    this.awaitingPong = true;
    this.probeTimer = this.timers.setTimeout(() => {
      this.probeTimer = undefined;
      if (this.socket === socket) this.reconnectNow();
    }, 2500);
    try { socket.send(this.ping()); } catch { this.reconnectNow(); }
  }
  protected abstract endpoint(): { url: string; protocols?: string[] };
  protected abstract receive(raw: string, socket: AdapterSocket): Promise<void>;
  protected onOpen(_socket: AdapterSocket): void {}
  protected abstract ping(): string;
  protected abstract pong(): string;
  protected isPong(raw: string): boolean { return raw === this.pong(); }
  protected isPing(raw: string): boolean { return raw === this.ping(); }
  protected async onRevoked(): Promise<void | boolean> {}

  private open(reconnecting: boolean): void {
    if (this.stopped || this.revoked) return;
    this.reconnectTimer = undefined;
    this.notify({ type: "state", state: reconnecting ? "reconnecting" : "connecting" });
    try {
      const { url, protocols } = this.endpoint();
      const socket = this.socketFactory(url, protocols);
      this.socket = socket;
      socket.onopen = () => {
        if (this.socket !== socket || this.stopped) return;
        this.awaitingPong = false;
        try { this.onOpen(socket); } catch { this.fail(socket); return; }
        this.notify({ type: "state", state: "connected" });
        this.heartbeat(socket);
      };
      socket.onmessage = (event) => {
        if (this.socket !== socket || this.stopped) return;
        if (typeof event.data !== "string") { this.fail(socket); return; }
        const raw = event.data;
        if (this.isPong(raw)) {
          this.awaitingPong = false;
          if (this.probeTimer !== undefined) {
            this.timers.clearTimeout(this.probeTimer); this.probeTimer = undefined;
            this.heartbeat(socket);
          }
          return;
        }
        if (this.isPing(raw)) { socket.send(this.pong()); return; }
        this.receiving = this.receiving.then(async () => {
          if (this.socket !== socket || this.stopped) return;
          await this.receive(raw, socket);
          // A successfully persisted frame proves this connection recovered.
          this.retryDelay = this.retryInitial;
        }).catch(() => { this.fail(socket); });
      };
      socket.onerror = () => { this.fail(socket); };
      socket.onclose = (event) => {
        if (this.socket !== socket) return;
        this.socket = undefined;
        this.stopHeartbeat();
        if (event.code === 4001) {
          this.revoked = true;
          this.stopped = true;
          this.clearTimers();
          const generation = this.generation;
          this.receiving = this.receiving.then(async () => {
            if (generation !== this.generation) return;
            let applied: void | boolean = undefined;
            try { applied = await this.onRevoked(); }
            finally { if (applied !== false && generation === this.generation) await this.emit({ type: "revoked" }); }
          }).catch(() => { this.notify({ type: "state", state: "disconnected", error: "revocation_persistence_failed" }); });
        } else {
          this.scheduleReconnect();
        }
      };
    } catch {
      this.socket = undefined;
      this.scheduleReconnect();
    }
  }
  private scheduleReconnect(): void {
    if (this.stopped || this.revoked || this.reconnectTimer !== undefined) return;
    this.notify({ type: "state", state: "reconnecting" });
    const delay = this.retryDelay;
    this.retryDelay = Math.min(this.retryMax, delay * 2);
    this.reconnectTimer = this.timers.setTimeout(() => this.open(true), delay);
  }
  private stopHeartbeat(): void {
    if (this.probeTimer !== undefined) this.timers.clearTimeout(this.probeTimer);
    this.probeTimer = undefined;
    if (this.heartbeatTimer !== undefined) this.timers.clearTimeout(this.heartbeatTimer);
    this.heartbeatTimer = undefined;
  }
  private clearTimers(): void {
    this.stopHeartbeat();
    if (this.reconnectTimer !== undefined) this.timers.clearTimeout(this.reconnectTimer);
    this.reconnectTimer = undefined;
  }
  private heartbeat(socket: AdapterSocket): void {
    this.stopHeartbeat();
    this.heartbeatTimer = this.timers.setTimeout(() => {
      if (this.socket !== socket || this.stopped) return;
      if (this.awaitingPong) { this.fail(socket); return; }
      try {
        socket.send(this.ping());
        this.awaitingPong = true;
        this.heartbeat(socket);
      } catch { this.fail(socket); }
    }, this.heartbeatMs);
  }
  protected fail(socket: AdapterSocket): void {
    if (this.socket !== socket) return;
    this.socket = undefined;
    this.stopHeartbeat();
    socket.close(1011, "Remote connection interrupted");
    this.scheduleReconnect();
  }
  protected write(value: unknown, socket = this.socket): void {
    if (!socket || socket !== this.socket || socket.readyState !== 1 || this.stopped) throw new Error("Host is disconnected");
    socket.send(typeof value === "string" ? value : JSON.stringify(value));
  }
  abstract send(envelope: DeviceEnvelope, onEnvelope?: (id: string) => void): Promise<void>;
  abstract ownConversation(convId: string): void;
  abstract ack(convId: string, seq: number): Promise<void>;
}

