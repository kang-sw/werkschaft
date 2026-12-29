import { decodeBase64URL, openBlob, sealedSize, sha256Hex } from "./blob-crypto.ts";
import { sanitizeAttachmentName, sniffRaster, validateDescriptors } from "./attachments-model.ts";
import { blobEndpoint, readBlobResponse } from "./attachments-relay.ts";
import { AttachmentURLCache } from "./attachments-cache.ts";
import type { AttachmentDiskCache } from "./attachments-disk.ts";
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
  key: string;
  hostId: string;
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
  /** Owned by this mount; closed with the viewer. Only sealed bytes are stored. */
  diskCache?: AttachmentDiskCache;
}
/** A mount owns one viewer. Release every card/lightbox lease; destroy on unmount. */
export class AttachmentViewer {
  private readonly options: ViewerOptions;
  private readonly cache: AttachmentURLCache;
  private readonly entries = new Map<string, Entry>();
  // Includes purged leased entries until release, so destroy can revoke them too.
  private readonly active = new Set<Entry>();
  // Sequential decryption bounds temporary ciphertext + plaintext allocations.
  private tail: Promise<unknown> = Promise.resolve();
  private closed = false;
  constructor(options: ViewerOptions) {
    this.options = options; this.cache = new AttachmentURLCache(options.maxCount, options.maxBytes);
  }
  resolve(descriptor: AttachmentDescriptor, message: Pick<ChatMessage, "host_id">): AttachmentLease {
    if (this.closed) {
      const state: AttachmentViewState = { type: "unavailable" };
      return { state, ready: Promise.resolve(state), subscribe: () => () => {}, release() {} };
    }
    const d = structuredClone(descriptor), hostId = message.host_id ?? "";
    // Bind cached bytes to all integrity/display inputs, not just an opaque id.
    const key = JSON.stringify([hostId, d]);
    let entry = this.entries.get(key);
    if (!entry) {
      entry = { key, hostId, state: { type: "loading" }, ready: Promise.resolve({ type: "loading" }), refs: 0, listeners: new Set(), controller: new AbortController() };
      const current = entry;
      const operation = this.tail.then(async () => {
        const state = this.stopped(current) ? { type: "unavailable" } as const : await this.load(d, current);
        // A purge may have happened inside any awaited storage/network/hash step.
        const result = this.stopped(current) ? { type: "unavailable" } as const : state;
        this.publish(current, result);
        return result;
      });
      current.ready = operation;
      this.tail = operation.catch(() => {});
      this.entries.set(key, current); this.active.add(current);
    }
    const current = entry;
    current.refs++; this.cache.pin(current);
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
        listeners.clear();
        if (--current.refs === 0) {
          if (this.stopped(current) || (current.state.type !== "image" && current.state.type !== "file")) {
            current.controller.abort(); this.forget(current); this.cache.delete(current);
          } else this.cache.release(current);
        }
      },
    };
  }
  private stopped(entry: Entry): boolean { return this.closed || entry.controller.signal.aborted; }
  private forget(entry: Entry): void {
    if (this.entries.get(entry.key) === entry) this.entries.delete(entry.key);
    this.active.delete(entry);
  }
  private publish(entry: Entry, state: AttachmentViewState): void {
    entry.state = state;
    for (const listener of entry.listeners) { try { listener(state); } catch { /* A view cannot interrupt cleanup. */ } }
  }
  private async storage<T>(action: () => Promise<T>): Promise<T | undefined> {
    try { return await action(); } catch { return; /* Storage must not block relay viewing. */ }
  }
  private async verify(sealed: Uint8Array, descriptor: AttachmentDescriptor): Promise<Uint8Array> {
    const plaintext = openBlob(sealed, { cek: decodeBase64URL(descriptor.cek, 32), nonce: decodeBase64URL(descriptor.nonce, 24) }, descriptor.size);
    if (await sha256Hex(plaintext) !== descriptor.sha256) throw new Error("attachment_integrity");
    return plaintext;
  }
  private async load(descriptor: AttachmentDescriptor, entry: Entry): Promise<AttachmentViewState> {
    try { validateDescriptors([descriptor]); } catch { return { type: "rejected" }; }
    try {
      const host = await this.options.host(entry.hostId);
      if (!host || this.stopped(entry)) return { type: "unavailable" };
      const { url, headers } = blobEndpoint(host, descriptor.blob_id);
      const disk = this.options.diskCache;
      const slot = disk ? await this.storage(() => disk.lookup(entry.hostId, descriptor.blob_id)) : undefined;
      if (this.stopped(entry)) return { type: "unavailable" };
      let plaintext: Uint8Array | undefined;
      if (slot?.sealed !== undefined) {
        try { plaintext = await this.verify(new Uint8Array(slot.sealed), descriptor); }
        catch {
          if (this.stopped(entry)) return { type: "unavailable" };
          await this.storage(() => slot.corrupt());
        }
      }
      if (this.stopped(entry)) return { type: "unavailable" };
      if (!plaintext) {
        const response = await (this.options.fetch ?? globalThis.fetch)(url, {
          headers, signal: entry.controller.signal, credentials: "omit", cache: "no-store", redirect: "error",
        });
        if (this.stopped(entry)) { await response.body?.cancel(); return { type: "unavailable" }; }
        if (!response.ok) { await response.body?.cancel(); return { type: response.status === 404 ? "expired" : "unavailable" }; }
        let sealed: Uint8Array;
        try { sealed = await readBlobResponse(response, sealedSize(descriptor.size)); }
        catch (error) { return { type: error instanceof Error && error.message === "attachment_integrity" ? "rejected" : "unavailable" }; }
        if (this.stopped(entry)) return { type: "unavailable" };
        try { plaintext = await this.verify(sealed, descriptor); }
        catch { return { type: this.stopped(entry) ? "unavailable" : "rejected" }; }
        if (this.stopped(entry)) return { type: "unavailable" };
        // The slot was acquired before fetch, fencing writes across purge/re-pair.
        // Copy only the exact sealed range, never a descriptor or plaintext.
        if (slot) await this.storage(() => slot.put(new Uint8Array(sealed).buffer));
      }
      if (this.stopped(entry)) return { type: "unavailable" };
      const raster = sniffRaster(plaintext);
      const inline = descriptor.kind === "image" && raster;
      const blob = new Blob([new Uint8Array(plaintext)], { type: inline ? raster : "application/octet-stream" });
      // Entry identity prevents a purged lease from deleting its replacement.
      const objectURL = this.cache.put(entry, blob, () => {
        this.forget(entry); this.publish(entry, { type: "unavailable" });
      });
      return inline ? { type: "image", objectURL } : { type: "file", objectURL, name: sanitizeAttachmentName(descriptor.name) };
    } catch { return { type: "unavailable" }; }
  }
  /** Serve's local host has no disk ciphertext; invalidate just its memory. */
  purgeHostMemory(hostId: string): void {
    for (const entry of this.active) {
      if (entry.hostId !== hostId) continue;
      entry.controller.abort();
      if (this.entries.get(entry.key) === entry) this.entries.delete(entry.key);
      if (entry.refs === 0) { this.forget(entry); this.cache.delete(entry); }
    }
  }
  /** The disk cache's synchronous fence runs before this method returns. */
  async purgeHost(hostId: string): Promise<void> {
    this.purgeHostMemory(hostId);
    const disk = this.options.diskCache;
    if (disk) await this.storage(() => disk.purgeHost(hostId));
  }
  destroy(): void {
    if (this.closed) return;
    this.closed = true;
    for (const entry of this.active) { entry.controller.abort(); this.publish(entry, { type: "unavailable" }); entry.listeners.clear(); }
    this.cache.destroy(); this.entries.clear(); this.active.clear();
    try { this.options.diskCache?.close(); } catch { /* A failed close cannot interrupt teardown. */ }
  }
}
