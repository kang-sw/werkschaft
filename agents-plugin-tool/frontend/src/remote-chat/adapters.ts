import { attachmentWirePayload } from "./adapters-attachments.ts";
import { parseHostJSON, roomTrafficWireSeed } from "./room-wire.ts";
import {
  decodeBase64URL, deriveDirectionalKeys, encodeBase64URL,
  encodeWsAuthProtocol, normalizeWireEnvelopeId,
  openEnvelope, parsePairURI, sealEnvelope,
} from "./crypto.ts";
import type { DirectionalKeys } from "./crypto.ts";
import { buildAccountPairingClientBlob, openAccountPairingHostReply } from "./account-grant.ts";
import { movedHost } from "./account-relay-move.ts";
import { AccountService } from "./account-service.ts";
import { IndexedDBStore } from "./storage.ts";
import { LocalAccountAPI } from "./adapters-account.ts";
import { ServeMeshAPI } from "./serve-mesh-api.ts";
import type { PairingScopeInput } from "./adapters-account.ts";
import type {
  BindingMode, CFDeployStatus, DeviceEnvelope, HostRecord,
  PairCreateResult, PairedDeviceView, ServeConfigInput, ServeHealthResult,
  ServeStatusView, SessionDirectoryEntry,
} from "./types.ts";
import {
  SocketHostAdapter, browserTimers, hostEnvelope, object, relayEndpoint, sequence,
} from "./adapters-base.ts";
import type {
  AdapterEvent, AdapterOptions, AdapterSocket, AdapterState, AdapterTimers,
  HostAdapter, SocketFactory,
} from "./adapters-base.ts";

export type {
  AdapterEvent, AdapterOptions, AdapterSocket, AdapterState, AdapterTimers,
  HostAdapter, SocketFactory,
};

const decoder = new TextDecoder("utf-8", { fatal: true });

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
