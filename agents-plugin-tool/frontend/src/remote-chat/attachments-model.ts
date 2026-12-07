import { decodeBase64URL, encodeBase64URL, MaxAttachments, MaxPlaintext } from "./blob-crypto.ts";
import type { AttachmentDescriptor } from "./attachments-types.ts";

const encoder = new TextEncoder();
const mimePattern = /^[a-z0-9][a-z0-9.+-]{0,63}\/[a-z0-9][a-z0-9.+-]{0,63}$/;
export const rasterMimes = new Set(["image/png", "image/jpeg", "image/gif", "image/webp"]);

export function sanitizeAttachmentName(raw: string): string {
  const trim = (text: string) => text.replace(/^[\u0009-\u000d \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]+|[\u0009-\u000d \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]+$/g, "");
  const clean = trim(raw.split(/[\\/]/).at(-1)!.replace(/[\u0000-\u001f\u007f-\u009f\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/g, ""));
  let name = "", length = 0;
  for (const char of clean) {
    const size = encoder.encode(char).length;
    if (length + size > 255) break;
    name += char; length += size;
  }
  return trim(name) || "attachment";
}
export function sanitizedMime(raw: string): string {
  const mime = raw.toLowerCase().trim();
  return mimePattern.test(mime) ? mime : "application/octet-stream";
}
/** Content, never the filename or declared MIME, grants inline raster rendering. */
export function sniffRaster(bytes: Uint8Array): string | undefined {
  const starts = (...magic: number[]) => magic.every((v, i) => bytes[i] === v);
  if (starts(137, 80, 78, 71, 13, 10, 26, 10)) return "image/png";
  if (starts(255, 216, 255)) return "image/jpeg";
  const ascii = (a: number, b: number) => String.fromCharCode(...bytes.subarray(a, b));
  if (ascii(0, 6) === "GIF87a" || ascii(0, 6) === "GIF89a") return "image/gif";
  if (bytes.length >= 12 && ascii(0, 4) === "RIFF" && ascii(8, 12) === "WEBP") return "image/webp";
  return undefined;
}
export interface AttachmentValidationError {
  code: "too_many" | "too_large" | "invalid_size";
  index?: number;
  name?: string;
  limit: number;
}
export function validateAttachments(files: readonly Pick<File, "size" | "name">[]): AttachmentValidationError[] {
  const errors: AttachmentValidationError[] = [];
  if (files.length > MaxAttachments) errors.push({ code: "too_many", limit: MaxAttachments });
  files.forEach((file, index) => {
    if (!Number.isSafeInteger(file.size) || file.size < 0) errors.push({ code: "invalid_size", index, name: sanitizeAttachmentName(file.name), limit: MaxPlaintext });
    else if (file.size > MaxPlaintext) errors.push({ code: "too_large", index, name: sanitizeAttachmentName(file.name), limit: MaxPlaintext });
  });
  return errors;
}
export function record(value: unknown): Record<string, unknown> {
  if (!value || typeof value !== "object" || Array.isArray(value)) throw new Error("Invalid attachment envelope");
  return value as Record<string, unknown>;
}
export function exact(value: unknown, required: string[], optional: string[] = []): Record<string, unknown> {
  const obj = record(value);
  if (required.some(k => !Object.hasOwn(obj, k)) || Object.keys(obj).some(k => !required.includes(k) && !optional.includes(k))) throw new Error("Invalid attachment envelope");
  return obj;
}
export function validText(value: unknown, min = 0, max = Infinity): value is string {
  return typeof value === "string" && new TextDecoder().decode(encoder.encode(value)) === value
    && encoder.encode(value).length >= min && encoder.encode(value).length <= max;
}
export function validTimestamp(value: unknown): boolean {
  return typeof value === "string" && /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?Z$/.test(value)
    && Number.isFinite(Date.parse(value)) && new Date(value).toISOString().slice(0, 19) === value.slice(0, 19);
}
export function validThumb(value: unknown): boolean {
  if (typeof value !== "string" || value.length > 4096 || !/^(?:[A-Za-z0-9+/]{4})*(?:[A-Za-z0-9+/]{2}==|[A-Za-z0-9+/]{3}=)?$/.test(value)) return false;
  try {
    const raw = atob(value);
    if (btoa(raw) !== value || raw.length > 3072 || raw.length < 4) return false;
    const bytes = Uint8Array.from(raw, c => c.charCodeAt(0));
    if (sniffRaster(bytes) !== "image/jpeg") return false;
    // Bound JPEG dimensions without decoding untrusted thumbnail pixels.
    let i = 2;
    while (i + 4 <= bytes.length) {
      if (bytes[i++] !== 255) return false;
      const marker = bytes[i++]!;
      const length = bytes[i]! * 256 + bytes[i + 1]!;
      if (length < 2 || i + length > bytes.length) return false;
      if ([192, 193, 194].includes(marker)) {
        const h = bytes[i + 3]! * 256 + bytes[i + 4]!, w = bytes[i + 5]! * 256 + bytes[i + 6]!;
        return length >= 8 && h > 0 && w > 0 && h <= 160 && w <= 160;
      }
      i += length;
    }
  } catch { /* Malformed base64 is never a preview. */ }
  return false;
}
export function validAttachmentMetadata(value: unknown): boolean {
  const d = record(value);
  return typeof d.attach_id === "string" && /^[0-9a-f]{16}$/.test(d.attach_id)
    && typeof d.sha256 === "string" && /^[0-9a-f]{64}$/.test(d.sha256)
    && validText(d.name, 1, 255) && sanitizeAttachmentName(d.name) === d.name
    && typeof d.mime === "string" && mimePattern.test(d.mime)
    && typeof d.size === "number" && Number.isSafeInteger(d.size) && d.size >= 0 && d.size <= MaxPlaintext
    && (d.kind === "image" ? rasterMimes.has(d.mime) : d.kind === "file" && !rasterMimes.has(d.mime))
    && (d.thumb_b64 === undefined || d.kind === "image" && validThumb(d.thumb_b64));
}
export function validateDescriptors(value: unknown): asserts value is AttachmentDescriptor[] {
  if (!Array.isArray(value) || value.length < 1 || value.length > MaxAttachments) throw new Error("Invalid attachments");
  const ids = new Set<string>(), blobs = new Set<string>();
  for (const item of value) {
    const d = exact(item, ["attach_id", "blob_id", "cek", "nonce", "sha256", "mime", "name", "size", "kind"], ["thumb_b64"]);
    if (!validAttachmentMetadata(d) || typeof d.blob_id !== "string" || !/^[0-9a-f]{32}$/.test(d.blob_id)
      || typeof d.cek !== "string" || typeof d.nonce !== "string"
      || encodeBase64URL(decodeBase64URL(d.cek, 32)) !== d.cek || encodeBase64URL(decodeBase64URL(d.nonce, 24)) !== d.nonce
      || ids.has(String(d.attach_id)) || blobs.has(d.blob_id)) throw new Error("Invalid attachments");
    ids.add(String(d.attach_id)); blobs.add(d.blob_id);
  }
}
/** Invalid file metadata must never discard the accompanying readable text. */
export function parseOptionalAttachments(frame: Record<string, unknown>): void {
  if (!Object.hasOwn(frame, "attachments")) return;
  try { validateDescriptors(frame.attachments); } catch { delete frame.attachments; }
}
