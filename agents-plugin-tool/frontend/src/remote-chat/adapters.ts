import { parseOptionalAttachments } from "./attachments-model.ts";
import { attachmentWirePayload, validateTransferEnvelope } from "./adapters-attachments.ts";
import { parseHostJSON, roomTrafficWireSeed, validateRoomHostEnvelope } from "./room-wire.ts";
import {
  decodeBase64URL, deriveDirectionalKeys, encodeBase64URL,
  encodeWsAuthProtocol, normalizeWireEnvelopeId,
  openEnvelope, parsePairURI, sealEnvelope, validateRelayURL,
} from "./crypto.ts";
import type { DirectionalKeys } from "./crypto.ts";
import { buildAccountPairingClientBlob, openAccountPairingHostReply } from "./account-grant.ts";
import { movedHost } from "./account-relay-move.ts";
import { AccountService } from "./account-service.ts";
import { IndexedDBStore } from "./storage.ts";
import { LocalAccountAPI } from "./adapters-account.ts";
import { ServeMeshAPI } from "./serve-mesh-api.ts";
import { parseMeshNotice } from "./mesh-notice.ts";
import type { PairingScopeInput } from "./adapters-account.ts";
import type {
  BindingMode, CFDeployStatus, DeviceEnvelope, HostEnvelope, HostRecord,
  PairCreateResult, PairedDeviceView, ServeConfigInput, ServeHealthResult,
  ServeStatusView, SessionDirectoryEntry,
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
const browserTimers: AdapterTimers = {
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
const decoder = new TextDecoder("utf-8", { fatal: true });
const hostTypes = new Set(["directory_snapshot", "directory_delta", "reply", "receipt", "turn_status", "system_notice", "room_sync_manifest", "room_sync_event", "transfer_approval_request", "transfer_approval_status"]);

function object(value: unknown): Record<string, unknown> {
  if (!value || typeof value !== "object" || Array.isArray(value)) throw new Error("Invalid remote frame");
  return value as Record<string, unknown>;
}
function sequence(value: unknown): number {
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
function hostEnvelope(value: unknown): HostEnvelope {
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
function relayEndpoint(raw: string, path: string, websocket = false): URL {
  const url = relayBase(raw, websocket);
  url.pathname = url.pathname.replace(/\/+$/, "") + path;
  return url;
}

/** One receive chain spans reconnects so async persistence cannot be overtaken. */
abstract class SocketHostAdapter implements HostAdapter {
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

export interface LocalAdapterOptions extends AdapterOptions {
  baseURL?: string;
  fetch?: typeof globalThis.fetch;
}

export class LocalDaemonHostAdapter extends SocketHostAdapter {
  readonly hostId: string;
  readonly isLocal = true;
  readonly api: LocalRemoteAPI;
  private readonly baseURL: string;
  private readonly owned = new Set<string>();

  constructor(hostId: string, options: LocalAdapterOptions = {}) {
    super(options);
    this.hostId = hostId;
    this.baseURL = options.baseURL ?? globalThis.location?.origin ?? "http://127.0.0.1";
    this.api = new LocalRemoteAPI({ baseURL: this.baseURL, fetch: options.fetch });
  }
  protected override endpoint(): { url: string } {
    const url = new URL("/api/remote/local/ws", this.baseURL);
    url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
    return { url: url.href };
  }
  protected override ping(): string { return '{"type":"ping"}'; }
  protected override pong(): string { return '{"type":"pong"}'; }
  protected override isPong(raw: string): boolean {
    try { return object(JSON.parse(raw)).type === "pong"; } catch { return false; }
  }
  protected override isPing(raw: string): boolean {
    try { return object(JSON.parse(raw)).type === "ping"; } catch { return false; }
  }
  protected override onOpen(): void {
    for (const convId of this.owned) this.write({ type: "claim", conv_id: convId });
  }
  ownConversation(convId: string): void {
    if (!convId || this.owned.has(convId)) return;
    this.owned.add(convId);
    if (this.socket?.readyState === 1) this.write({ type: "claim", conv_id: convId });
  }
  async send(envelope: DeviceEnvelope, onEnvelope?: (id: string) => void): Promise<void> {
    if (envelope.type !== "message") throw new Error("Local transport requires a message");
    this.ownConversation(envelope.conv_id);
    this.write(envelope);
  }
  async setSessionBinding(sessionId: string, mode: BindingMode): Promise<SessionDirectoryEntry> {
    return (await this.api.setSessionBinding(sessionId, mode)).entry;
  }
  async ack(convId: string, seq: number): Promise<void> {
    sequence(seq);
    if (!this.owned.has(convId) || seq === 0) return;
    this.write({ type: "ack", conv_id: convId, up_to_seq: seq });
  }
  protected override async receive(raw: string, socket: AdapterSocket): Promise<void> {
    const frame = object(parseHostJSON(raw));
    if (frame.type === "cf_deploy_progress") {
      await this.emit(frame as unknown as AdapterEvent);
      return;
    }
    if (frame.type === "error") {
      await this.emit({ type: "error", code: typeof frame.code === "string" ? frame.code : "invalid_frame" });
      return;
    }
    const envelope = hostEnvelope(frame);
    await this.emit(envelope);
    if ("conv_id" in envelope && "seq" in envelope && envelope.seq && this.owned.has(envelope.conv_id)) {
      if (this.socket === socket) await this.ack(envelope.conv_id, envelope.seq);
    }
  }
}

export interface RemoteAdapterOptions extends AdapterOptions {
  /** Called only after all event persistence listeners fulfill. */
  persistHost?: (host: HostRecord, expected: HostRecord, current: () => boolean) => Promise<void | boolean>;
  now?: () => string;
}

export class RemoteRelayHostAdapter extends SocketHostAdapter {
  readonly hostId: string;
  readonly isLocal = false;
  readonly tracksRelayAccept = true;
  private host: HostRecord;
  private readonly remoteOptions: RemoteAdapterOptions;
  private keys: Promise<DirectionalKeys> | undefined;
  private readonly flushing = new WeakSet<AdapterSocket>();

  constructor(host: HostRecord, options: RemoteAdapterOptions = {}) {
    super(options);
    this.host = { ...host };
    this.hostId = host.host_id;
    this.remoteOptions = options;
    this.revoked = host.status === "revoked";
    sequence(host.last_seq);
  }
  get hostRecord(): HostRecord { return { ...this.host }; }
  private credentials(): { slot: string; token: string; privateKey: string; publicKey: string } {
    const h = this.host;
    if (h.is_local || h.status !== "paired" || !h.slot_id || !h.slot_token || !h.device_private_key || !h.host_public_key) {
      throw new Error("Host requires pairing");
    }
    return { slot: h.slot_id, token: h.slot_token, privateKey: h.device_private_key, publicKey: h.host_public_key };
  }
  private directionalKeys(): Promise<DirectionalKeys> {
    const c = this.credentials();
    this.keys ??= deriveDirectionalKeys(decodeBase64URL(c.privateKey, 32), decodeBase64URL(c.publicKey, 32), this.hostId, c.slot);
    return this.keys;
  }
  protected override endpoint(): { url: string; protocols: string[] } {
    const c = this.credentials();
    const url = relayEndpoint(this.host.relay_url, `/v1/hosts/${encodeURIComponent(this.hostId)}/ws/device`, true);
    url.searchParams.set("slot", c.slot);
    url.searchParams.set("after_seq", String(this.host.last_seq));
    return { url: url.href, protocols: ["ws-remote-relay.v1", encodeWsAuthProtocol(c.token)] };
  }
  protected override onOpen(socket: AdapterSocket): void {
    this.flushing.add(socket);
    void this.send({ v: 1, type: "device_capabilities", features: ["room_sync", "attachments"] }).catch(() => {
      if (this.socket === socket) this.reconnectNow();
    });
  }
  protected override ping(): string { return "ping"; }
  protected override pong(): string { return "pong"; }
  ownConversation(_convId: string): void {}
  async send(envelope: DeviceEnvelope, onEnvelope?: (id: string) => void): Promise<void> {
    const socket = this.socket;
    if (!socket || socket.readyState !== 1 || this.stopped) throw new Error("Host is disconnected");
    const c = this.credentials();
    const keys = await this.directionalKeys();
    // A group event may target several sessions on one slot. Relay dedupe is
    // slot-scoped, so preserve stable message/room identities in wire IDs.
    const seed = envelope.type === "message"
      ? JSON.stringify([envelope.event_id, envelope.session_reply_id])
      : envelope.type === "room_control" || envelope.type === "room_manifest_upsert"
        ? roomTrafficWireSeed(envelope)
        : crypto.randomUUID();
    const id = await normalizeWireEnvelopeId(seed);
    const ciphertext = sealEnvelope(keys.d2h, this.hostId, c.slot, "d2h", id, attachmentWirePayload(envelope));
    onEnvelope?.(id);
    this.write({ type: "send", envelope_id: id, ciphertext }, socket);
  }
  async ack(_convId: string, seq: number): Promise<void> {
    sequence(seq);
    if (seq > this.host.last_seq) throw new Error("Cannot acknowledge an unpersisted sequence");
    if (seq > 0) this.write({ type: "ack", up_to_seq: seq });
  }
  protected override async receive(raw: string, socket: AdapterSocket): Promise<void> {
    const frame = object(JSON.parse(raw));
    switch (frame.type) {
      case "envelope": {
        const seq = sequence(frame.seq);
        if (seq === 0 || typeof frame.envelope_id !== "string" || typeof frame.ciphertext !== "string") throw new Error("Invalid relay envelope");
        if (seq <= this.host.last_seq) {
          if (this.socket === socket) await this.ack("", this.host.last_seq);
          return;
        }
        const c = this.credentials();
        const keys = await this.directionalKeys();
        if (this.stopped || this.socket !== socket) return;
        const bytes = openEnvelope(keys.h2d, this.hostId, c.slot, "h2d", frame.envelope_id, frame.ciphertext);
        const envelope = hostEnvelope(parseHostJSON(decoder.decode(bytes)));
        await this.emit({ ...envelope, fromFlush: this.flushing.has(socket), relaySeq: seq });
        if (this.stopped || this.socket !== socket) return;
        const moved = movedHost(this.host, envelope);
        const capability = envelope.type === "directory_snapshot" ? { attachments: envelope.attachments ?? false }
          : envelope.type === "directory_delta" && envelope.attachments !== undefined ? { attachments: envelope.attachments } : {};
        const next = { ...(moved ?? this.host), ...capability, last_seq: moved ? 0 : seq, updated_at: this.remoteOptions.now?.() ?? new Date().toISOString() };
        const generation = this.generation;
        if (await this.remoteOptions.persistHost?.(next, this.host, () => !this.stopped && this.socket === socket && generation === this.generation) === false) return;
        if (this.stopped || generation !== this.generation) return;
        // A committed cursor or relay move survives a transient socket drop.
        this.host = next;
        if (moved) {
          if (this.socket === socket) this.write({ type: "ack", up_to_seq: seq }, socket);
          this.reconnectNow();
        } else if (this.socket === socket) await this.ack("", seq);
        return;
      }
      case "flush_complete":
        await this.emit({ type: "flush_complete", headSeq: sequence(frame.head_seq) });
        this.flushing.delete(socket);
        return;
      case "gap_detected":
        if (this.host.last_seq > 0 && sequence(frame.earliest_seq) > this.host.last_seq + 1)
          await this.emit({ type: "gap_detected", earliestSeq: sequence(frame.earliest_seq) });
        return;
      case "accepted":
        if (typeof frame.envelope_id === "string" && frame.envelope_id) {
          await this.emit({ type: "accepted", envelopeId: frame.envelope_id });
        }
        return;
      case "error":
        await this.emit({ type: "error", envelopeId: typeof frame.envelope_id === "string" ? frame.envelope_id : undefined, code: typeof frame.code === "string" ? frame.code : "relay_error" });
        return;
      default: throw new Error("Unsupported relay frame");
    }
  }
  protected override async onRevoked(): Promise<void | boolean> {
    const next: HostRecord = { ...this.host, status: "revoked", updated_at: this.remoteOptions.now?.() ?? new Date().toISOString() };
    const generation = this.generation, expected = this.host;
    this.host = next;
    if (await this.remoteOptions.persistHost?.(next, expected, () => generation === this.generation) === false) return false;
  }
}

/** Local API responses retain the daemon's snake_case wire contract. */
export class LocalRemoteAPI {
  private readonly baseURL: string;
  private readonly fetcher: typeof globalThis.fetch;
  readonly account: LocalAccountAPI;
  readonly mesh: ServeMeshAPI;
  constructor(options: Pick<LocalAdapterOptions, "baseURL" | "fetch"> = {}) {
    this.baseURL = options.baseURL ?? globalThis.location?.origin ?? "http://127.0.0.1";
    this.fetcher = options.fetch ?? globalThis.fetch.bind(globalThis);
    this.account = new LocalAccountAPI((path, method, body, signal) => this.request(path, method, body, signal));
    this.mesh = new ServeMeshAPI((path, method, body, signal) => this.request(path, method, body, signal));
  }
  private async request<T>(path: string, method = "GET", body?: unknown, signal?: AbortSignal): Promise<T> {
    return requestJSON<T>(this.fetcher, new URL("/api/remote/" + path, this.baseURL), {
      method, credentials: "same-origin", cache: "no-store", signal,
      ...(body === undefined ? {} : { headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }),
    }, true);
  }
  listSessions(signal?: AbortSignal): Promise<{ entries: SessionDirectoryEntry[] }> { return this.request("sessions", "GET", undefined, signal); }
  setSessionBinding(id: string, binding_mode: BindingMode, signal?: AbortSignal): Promise<{ entry: SessionDirectoryEntry }> {
    return this.request(`sessions/${encodeURIComponent(id)}/binding`, "PUT", { binding_mode }, signal);
  }
  serveStatus(signal?: AbortSignal): Promise<ServeStatusView> { return this.request("serve/status", "GET", undefined, signal); }
  updatePWAOrigin(pwa_origin: string, signal?: AbortSignal): Promise<ServeStatusView> {
    return this.request("serve/pwa-origin", "PUT", { pwa_origin }, signal);
  }
  configureServe(input: ServeConfigInput, signal?: AbortSignal): Promise<ServeStatusView> { return this.request("serve/config", "PUT", input, signal); }
  checkHealth(relay_url: string, host_token = "", signal?: AbortSignal): Promise<ServeHealthResult> {
    return this.request("serve/health", "POST", { relay_url, host_token }, signal);
  }
  startCFDeploy(account_id = "", signal?: AbortSignal): Promise<Pick<CFDeployStatus, "job_id" | "state">> {
    return this.request("serve/cf-deploy/start", "POST", { account_id }, signal);
  }
  verifyPendingCFDeploy(signal?: AbortSignal): Promise<{ job_id: string; state: string }> {
    return this.request("serve/cf-deploy/verify", "POST", {}, signal);
  }
  disconnectRemote(signal?: AbortSignal): Promise<ServeStatusView> {
    return this.request("serve/disconnect", "POST", {}, signal);
  }
  teardownCFWorker(accountId?: string, signal?: AbortSignal): Promise<ServeStatusView> {
    return this.request("serve/cf-deploy/teardown", "POST", accountId ? { account_id: accountId } : {}, signal);
  }
  cfDeployStatus(signal?: AbortSignal): Promise<CFDeployStatus> { return this.request("serve/cf-deploy/status", "GET", undefined, signal); }
  cancelCFDeploy(signal?: AbortSignal): Promise<{ cancelled: boolean }> { return this.request("serve/cf-deploy/cancel", "POST", {}, signal); }
  createPairing(signal?: AbortSignal, options: PairingScopeInput | Record<string, never> = {}): Promise<PairCreateResult> { return this.request("pair/create", "POST", options, signal); }
  listDevices(signal?: AbortSignal): Promise<{ devices: PairedDeviceView[] }> { return this.request("devices", "GET", undefined, signal); }
  revokeDevice(id: string, signal?: AbortSignal): Promise<{ revoked: boolean }> { return this.request(`devices/${encodeURIComponent(id)}`, "DELETE", undefined, signal); }
}

export interface RemoteRequestErrorDetail {
  readonly serverMessage?: string;
  readonly accounts?: { id: string; name: string }[];
}

export class RemoteRequestError extends Error {
  readonly status: number;
  readonly code: string;
  readonly serverMessage?: string;
  readonly accounts?: { id: string; name: string }[];
  constructor(status: number, code: string, detail?: RemoteRequestErrorDetail) {
    // Relay diagnostics may reflect credentials. Never copy their text into errors.
    super(`Remote request failed (HTTP ${status})`);
    this.name = "RemoteRequestError";
    this.status = status;
    this.code = /^[a-z][a-z0-9_]{0,63}$/.test(code) ? code : "request_failed";
    if (detail?.serverMessage) this.serverMessage = detail.serverMessage;
    if (detail?.accounts?.length) this.accounts = detail.accounts;
  }
}
async function requestJSON<T>(fetcher: typeof globalThis.fetch, url: URL, init: RequestInit, trustedLocal = false): Promise<T> {
  const response = await fetcher(url.href, init);
  const value: unknown = await response.json();
  if (!response.ok) {
    const error = object(value).error;
    const errorObj = error && typeof error === "object" && !Array.isArray(error) ? error as Record<string, unknown> : undefined;
    const rawCode = typeof error === "string" ? error : (typeof errorObj?.code === "string" ? errorObj.code : "request_failed");
    let detail: RemoteRequestErrorDetail | undefined;
    if (trustedLocal && errorObj) {
      const serverMessage = typeof errorObj.message === "string" ? errorObj.message.replace(/\s+/g, " ").trim().slice(0, 240) : "";
      const rawAccounts = rawCode === "multiple_accounts_select"
        && errorObj.detail && typeof errorObj.detail === "object" && !Array.isArray(errorObj.detail)
        ? (errorObj.detail as Record<string, unknown>).accounts : undefined;
      const accounts = Array.isArray(rawAccounts)
        ? rawAccounts
          .filter((item): item is { id: string; name: string } =>
            Boolean(item) && typeof item === "object" && !Array.isArray(item)
            && typeof (item as Record<string, unknown>).id === "string" && ((item as Record<string, unknown>).id as string).trim() !== ""
            && typeof (item as Record<string, unknown>).name === "string")
          .map((item) => ({ id: item.id, name: item.name }))
        : undefined;
      if (serverMessage || accounts?.length) {
        detail = { ...(serverMessage ? { serverMessage } : {}), ...(accounts?.length ? { accounts } : {}) };
      }
    }
    throw new RemoteRequestError(response.status, rawCode, detail);
  }
  return value as T;
}

export interface RedeemPairingOptions {
  deviceLabel: string;
  accountService?: AccountService;
  deviceKind?: "pwa" | "desktop";
  fetch?: typeof globalThis.fetch;
  signal?: AbortSignal;
  timers?: AdapterTimers;
  timeoutMs?: number;
  pollIntervalMs?: number;
  now?: () => string;
}

/** Browser CORS flow: redeem once, poll with the redeem ticket in Authorization. */
export async function redeemPairingURI(uri: string, options: RedeemPairingOptions): Promise<HostRecord> {
  const pair = parsePairURI(uri);
  const accounts = options.accountService ?? new AccountService({ hosts: new IndexedDBStore(), fetch: options.fetch });
  const identity = await accounts.identity();
  const device = { privateKey: decodeBase64URL(identity.x25519_private_key, 32), publicKey: decodeBase64URL(identity.x25519_public_key, 32) };
  const deviceEd = decodeBase64URL(identity.ed25519_public_key, 32);
  const nonce = encodeBase64URL(crypto.getRandomValues(new Uint8Array(16)));
  const timers = options.timers ?? browserTimers;
  const controller = new AbortController();
  const abort = () => controller.abort(options.signal?.reason);
  options.signal?.addEventListener("abort", abort, { once: true });
  if (options.signal?.aborted) abort();
  const timeout = timers.setTimeout(() => controller.abort(new DOMException("Pairing timed out", "TimeoutError")), Math.min(300000, Math.max(1, options.timeoutMs ?? 300000)));
  const fetcher = options.fetch ?? globalThis.fetch.bind(globalThis);
  try {
    controller.signal.throwIfAborted();
    const client_blob = await buildAccountPairingClientBlob(pair.hostPublicKey, pair.hostID, pair.pairingCode, {
      deviceEd25519PublicKey: deviceEd, devicePublicKey: device.publicKey, deviceLabel: options.deviceLabel, deviceKind: options.deviceKind ?? "pwa", nonce,
    });
    controller.signal.throwIfAborted();
    const base = `/v1/hosts/${encodeURIComponent(pair.hostID)}/pair/`;
    const request = <T>(url: URL, init: RequestInit) => requestJSON<T>(fetcher, url, {
      ...init, mode: "cors", credentials: "omit", cache: "no-store", signal: controller.signal,
    }, false);
    const redeemed = await request<{ status: string; redeem_ticket: string }>(relayEndpoint(pair.relayURL, base + "redeem"), {
      method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ pairing_code: pair.pairingCode, client_blob }),
    });
    if (redeemed.status !== "pending" || typeof redeemed.redeem_ticket !== "string" || !redeemed.redeem_ticket) throw new Error("Invalid pairing redemption");
    for (;;) {
      controller.signal.throwIfAborted();
      const url = relayEndpoint(pair.relayURL, base + "status");
      url.searchParams.set("code", pair.pairingCode);
      const status = await request<{ status: string; slot_id?: string; host_reply_blob?: string }>(url, {
        method: "GET", headers: { Authorization: "Bearer " + redeemed.redeem_ticket },
      });
      controller.signal.throwIfAborted();
      if (status.status === "approved") {
        if (typeof status.host_reply_blob !== "string") throw new Error("Invalid pairing approval");
        const reply = await openAccountPairingHostReply(device.privateKey, pair.hostPublicKey, pair.hostID, pair.pairingCode, nonce, status.host_reply_blob, deviceEd);
        if (status.slot_id !== reply.slotID) throw new Error("Pairing slot mismatch");
        controller.signal.throwIfAborted();
        const now = options.now?.() ?? new Date().toISOString();
        let account_id: string | undefined;
        if (reply.account) {
          try { account_id = await accounts.acceptPairing(reply.account, controller.signal); }
          catch { /* An unverified account must never discard host-scoped credentials. */ }
        }
        return {
          ...(account_id ? { account_id } : {}),
          host_id: reply.hostID, host_name: reply.hostName, relay_url: pair.relayURL,
          host_public_key: encodeBase64URL(pair.hostPublicKey), device_private_key: encodeBase64URL(device.privateKey),
          device_public_key: encodeBase64URL(device.publicKey), slot_id: reply.slotID, slot_token: reply.slotToken,
          last_seq: 0, status: "paired", is_local: false, updated_at: now, paired_at: now,
        };
      }
      if (status.status !== "pending") throw new Error(status.status === "rejected" ? "Pairing rejected" : "Invalid pairing status");
      await abortableDelay(timers, Math.max(1, options.pollIntervalMs ?? 1000), controller.signal);
    }
  } finally {
    timers.clearTimeout(timeout);
    options.signal?.removeEventListener("abort", abort);
  }
}

function abortableDelay(timers: AdapterTimers, delay: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    const abort = () => { timers.clearTimeout(timer); reject(signal.reason); };
    signal.throwIfAborted();
    const timer = timers.setTimeout(() => { signal.removeEventListener("abort", abort); resolve(); }, delay);
    signal.addEventListener("abort", abort, { once: true });
  });
}
