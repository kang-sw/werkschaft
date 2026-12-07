import { encodeBase64URL, newBlobID, newBlobKey, sealBlob, sha256Hex } from "./blob-crypto.ts";
import { sanitizedMime, sanitizeAttachmentName, sniffRaster, validateAttachments, validThumb } from "./attachments-model.ts";
import type { AttachmentValidationError } from "./attachments-model.ts";
import { blobEndpoint, relayIdentity, retryDelay } from "./attachments-relay.ts";
import type { AttachmentDescriptor, ChatMessage, ConversationRecord, HostRecord } from "./types.ts";

export class AttachmentInputError extends Error {
  readonly errors: AttachmentValidationError[];
  constructor(errors: AttachmentValidationError[]) { super("attachment_validation"); this.errors = errors; }
}
export interface PreparedAttachments {
  descriptors: AttachmentDescriptor[];
  /** Host/relay membership that received the ciphertext; checked again at send. */
  targets: string[];
}
interface UploadContext {
  host(id: string): HostRecord | undefined;
  conversation(id: string): ConversationRecord | undefined;
  send(id: string, text: string, attachments: AttachmentDescriptor[]): Promise<ChatMessage>;
  fetch?: typeof globalThis.fetch;
  delay?: (ms: number, signal?: AbortSignal) => Promise<void>;
}
async function thumbnail(bytes: Uint8Array, mime: string): Promise<string | undefined> {
  if (!globalThis.createImageBitmap) return;
  let image: ImageBitmap | undefined;
  try {
    image = await createImageBitmap(new Blob([new Uint8Array(bytes)], { type: mime }));
    const scale = Math.min(1, 160 / Math.max(image.width, image.height));
    const width = Math.max(1, Math.round(image.width * scale)), height = Math.max(1, Math.round(image.height * scale));
    let encode: (quality: number) => Promise<Blob | null>;
    if (typeof OffscreenCanvas !== "undefined") {
      const canvas = new OffscreenCanvas(width, height), ctx = canvas.getContext("2d");
      if (!ctx) return;
      ctx.drawImage(image, 0, 0, width, height);
      encode = quality => canvas.convertToBlob({ type: "image/jpeg", quality });
    } else if (typeof document !== "undefined") {
      const canvas = document.createElement("canvas"); canvas.width = width; canvas.height = height;
      const ctx = canvas.getContext("2d"); if (!ctx) return;
      ctx.drawImage(image, 0, 0, width, height);
      encode = quality => new Promise(resolve => canvas.toBlob(resolve, "image/jpeg", quality));
    } else return;
    for (const quality of [0.65, 0.35, 0.1]) {
      const blob = await encode(quality);
      if (!blob || blob.size > 3072) continue;
      const b64 = btoa(String.fromCharCode(...new Uint8Array(await blob.arrayBuffer())));
      if (validThumb(b64)) return b64;
    }
  } catch { /* Optional previews never prevent an upload. */ }
  finally { image?.close(); }
  return;
}

/** Composer API: validate before allocating; prepare uploads one file at a time. */
export class AttachmentUploads {
  private readonly context: UploadContext;
  private tail: Promise<unknown> = Promise.resolve();
  constructor(context: UploadContext) { this.context = context; }
  validate = validateAttachments;

  canUpload(conversation: ConversationRecord): boolean {
    return conversation.members.length > 0 && conversation.members.every(m => {
      const h = this.context.host(m.host_id);
      return h?.attachments === true && !h.is_local && h.status === "paired" && !!h.relay_url && !!h.slot_id && !!h.slot_token;
    });
  }
  private hosts(room: ConversationRecord): HostRecord[] {
    if (!this.canUpload(room)) throw new Error("attachment_unavailable");
    return [...new Set(room.members.map(m => m.host_id))].map(id => this.context.host(id)!);
  }
  private targets(room: ConversationRecord): string[] {
    return this.hosts(room).map(h => JSON.stringify([h.host_id, relayIdentity(h)])).sort();
  }
  prepare(conversation: ConversationRecord, files: readonly File[], signal?: AbortSignal): Promise<PreparedAttachments> {
    const errors = this.validate(files);
    if (errors.length) return Promise.reject(new AttachmentInputError(errors));
    const room = structuredClone(conversation), selected = [...files];
    const operation = this.tail.then(() => this.upload(room, selected, signal));
    this.tail = operation.catch(() => {});
    return operation;
  }
  private async upload(room: ConversationRecord, files: readonly File[], signal?: AbortSignal): Promise<PreparedAttachments> {
    signal?.throwIfAborted();
    const hosts = this.hosts(room), targets = this.targets(room);
    const relays = [...new Map(hosts.map(h => [relayIdentity(h), h])).values()];
    const descriptors: AttachmentDescriptor[] = [];
    for (const file of files) {
      signal?.throwIfAborted();
      const bytes = new Uint8Array(await file.arrayBuffer());
      if (bytes.length !== file.size) throw new Error("attachment_validation");
      const raster = sniffRaster(bytes), mime = raster ?? sanitizedMime(file.type);
      const key = newBlobKey(), blob_id = newBlobID();
      const descriptor: AttachmentDescriptor = {
        attach_id: newBlobID().slice(0, 16), blob_id, cek: encodeBase64URL(key.cek), nonce: encodeBase64URL(key.nonce),
        sha256: await sha256Hex(bytes), mime: raster ? mime : (mime.startsWith("image/") && ["image/png", "image/jpeg", "image/gif", "image/webp"].includes(mime) ? "application/octet-stream" : mime),
        name: sanitizeAttachmentName(file.name), size: bytes.length, kind: raster ? "image" : "file",
      };
      if (raster) {
        const thumb = await thumbnail(bytes, raster);
        if (thumb) descriptor.thumb_b64 = thumb;
      }
      signal?.throwIfAborted();
      const ciphertext = sealBlob(bytes, key);
      for (const host of relays) await this.put(host, blob_id, ciphertext, signal);
      descriptors.push(descriptor);
    }
    return { descriptors, targets };
  }
  private async put(host: HostRecord, id: string, bytes: Uint8Array, signal?: AbortSignal): Promise<void> {
    const { url, headers } = blobEndpoint(host, id);
    const fetcher = this.context.fetch ?? globalThis.fetch;
    for (let attempt = 0; attempt < 3; attempt++) {
      signal?.throwIfAborted();
      let response: Response;
      try {
        // Fetch supplies Content-Length for the fixed-size body. Browsers forbid
        // setting that header explicitly; no plaintext metadata joins headers.
        response = await fetcher(url, { method: "PUT", headers, body: new Uint8Array(bytes), signal, credentials: "omit", cache: "no-store", redirect: "error" });
      } catch (error) {
        if (signal?.aborted || attempt === 2) throw error;
        await (this.context.delay ?? retryDelay)(250 * 2 ** attempt, signal); continue;
      }
      await response.body?.cancel();
      if (response.ok || response.status === 409 && attempt > 0) return;
      if (attempt === 2 || response.status !== 429 && response.status < 500 || response.status === 501) throw new Error("attachment_upload_" + response.status);
      await (this.context.delay ?? retryDelay)(250 * 2 ** attempt, signal);
    }
  }
  async send(convId: string, text: string, prepared: PreparedAttachments, signal?: AbortSignal): Promise<ChatMessage> {
    signal?.throwIfAborted();
    const room = this.context.conversation(convId);
    if (!room || JSON.stringify(this.targets(room)) !== JSON.stringify(prepared.targets)) throw new Error("attachment_targets_changed");
    // Descriptors, never bytes, join the broker's existing atomic message path.
    return this.context.send(convId, text, structuredClone(prepared.descriptors));
  }
}
