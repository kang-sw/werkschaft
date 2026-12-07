import { decodeBase64URL, openBlob, sealedSize, sha256Hex } from "./blob-crypto.ts";
import { sanitizeAttachmentName, sniffRaster, validateDescriptors } from "./attachments-model.ts";
import { blobEndpoint, readBlobResponse } from "./attachments-relay.ts";
import { AttachmentURLCache } from "./attachments-cache.ts";
import type { AttachmentDescriptor, ChatMessage, HostRecord } from "./types.ts";

export type AttachmentViewState =
  | { type: "loading" }
  | { type: "image"; objectURL: string }
  | { type: "file"; objectURL: string; name: string }
  | { type: "expired" }
  | { type: "rejected" }
  | { type: "unavailable" };
export interface AttachmentLease {
  readonly state: AttachmentViewState;
  readonly ready: Promise<AttachmentViewState>;
  subscribe(listener: (state: AttachmentViewState) => void): () => void;
  release(): void;
}
interface Entry {
  state: AttachmentViewState;
  ready: Promise<AttachmentViewState>;
  listeners: Set<(state: AttachmentViewState) => void>;
  refs: number;
  controller: AbortController;
}
interface ViewerOptions {
  host(id: string): HostRecord | undefined | Promise<HostRecord | undefined>;
  fetch?: typeof globalThis.fetch;
  maxCount?: number;
  maxBytes?: number;
}
/** A mount owns one viewer. Release every card/lightbox lease; destroy on unmount. */
export class AttachmentViewer {
  private readonly options: ViewerOptions;
  private readonly cache: AttachmentURLCache;
  private readonly entries = new Map<string, Entry>();
  // Sequential decryption bounds temporary ciphertext + plaintext allocations.
  private tail: Promise<unknown> = Promise.resolve();
  private closed = false;
  constructor(options: ViewerOptions) {
    this.options = options; this.cache = new AttachmentURLCache(options.maxCount, options.maxBytes);
  }
  resolve(descriptor: AttachmentDescriptor, message: Pick<ChatMessage, "host_id">): AttachmentLease {
    const d = structuredClone(descriptor), hostId = message.host_id ?? "";
    // Bind cached bytes to all integrity/display inputs, not just an opaque id.
    const key = JSON.stringify([hostId, d]);
    let entry = this.entries.get(key);
    if (!entry) {
      entry = { state: { type: "loading" }, ready: Promise.resolve({ type: "loading" }), refs: 0, listeners: new Set(), controller: new AbortController() };
      const current = entry;
      const operation = this.tail.then(async () => {
        if (this.closed || current.controller.signal.aborted) { this.publish(current, { type: "unavailable" }); return current.state; }
        const state = await this.load(key, d, hostId, current);
        if (!current.controller.signal.aborted) this.publish(current, state);
        return state;
      });
      current.ready = operation;
      this.tail = operation.catch(() => {});
      this.entries.set(key, current);
    }
    const current = entry;
    current.refs++; this.cache.touch(key);
    let released = false;
    const listeners = new Set<(state: AttachmentViewState) => void>();
    return {
      get state() { return current.state; },
      ready: current.ready,
      subscribe: listener => {
        if (released) return () => {};
        listeners.add(listener); current.listeners.add(listener);
        return () => { listeners.delete(listener); current.listeners.delete(listener); };
      },
      release: () => {
        if (released) return;
        released = true;
        for (const listener of listeners) current.listeners.delete(listener);
        if (--current.refs === 0) {
          current.controller.abort();
          if (this.entries.get(key) === current) { this.cache.delete(key); this.entries.delete(key); }
        }
      },
    };
  }
  private publish(entry: Entry, state: AttachmentViewState): void {
    entry.state = state;
    for (const listener of entry.listeners) { try { listener(state); } catch { /* A view cannot interrupt cleanup. */ } }
  }
  private async load(key: string, descriptor: AttachmentDescriptor, hostId: string, entry: Entry): Promise<AttachmentViewState> {
    try { validateDescriptors([descriptor]); } catch { return { type: "rejected" }; }
    try {
      const host = await this.options.host(hostId);
      if (!host) return { type: "unavailable" };
      const { url, headers } = blobEndpoint(host, descriptor.blob_id);
      const response = await (this.options.fetch ?? globalThis.fetch)(url, {
        headers, signal: entry.controller.signal, credentials: "omit", cache: "no-store", redirect: "error",
      });
      if (!response.ok) { await response.body?.cancel(); return { type: response.status === 404 ? "expired" : "unavailable" }; }
      let plaintext: Uint8Array;
      try {
        let sealed: Uint8Array;
        try { sealed = await readBlobResponse(response, sealedSize(descriptor.size)); }
        catch (error) { return { type: error instanceof Error && error.message === "attachment_integrity" ? "rejected" : "unavailable" }; }
        plaintext = openBlob(sealed, { cek: decodeBase64URL(descriptor.cek, 32), nonce: decodeBase64URL(descriptor.nonce, 24) }, descriptor.size);
        if (await sha256Hex(plaintext) !== descriptor.sha256) return { type: "rejected" };
      } catch (error) {
        if (entry.controller.signal.aborted) return { type: "unavailable" };
        return { type: "rejected" };
      }
      if (this.closed || entry.controller.signal.aborted) return { type: "unavailable" };
      const raster = sniffRaster(plaintext);
      const inline = descriptor.kind === "image" && raster;
      const blob = new Blob([new Uint8Array(plaintext)], { type: inline ? raster : "application/octet-stream" });
      const objectURL = this.cache.put(key, blob, () => {
        this.publish(entry, { type: "unavailable" });
        if (this.entries.get(key) === entry) this.entries.delete(key);
      });
      if (!objectURL) return { type: "unavailable" };
      return inline ? { type: "image", objectURL } : { type: "file", objectURL, name: sanitizeAttachmentName(descriptor.name) };
    } catch { return { type: "unavailable" }; }
  }
  destroy(): void {
    this.closed = true;
    for (const entry of this.entries.values()) { entry.controller.abort(); this.publish(entry, { type: "unavailable" }); entry.listeners.clear(); }
    this.cache.destroy(); this.entries.clear();
  }
}
