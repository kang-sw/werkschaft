import type { Attachment } from './api.ts';

/** Remote image the server replaced with an inert placeholder. */
export interface BlockedImage { id: string; original_url: string; alt?: string }

/** Message ownership parameters required by same-origin mail archive routes. */
export interface MailArchiveOwner {
  readonly plugin: string;
  readonly workspace: string;
  readonly ext_msg_id: string;
}

export interface Raster { mime: string; width: number; height: number }

export interface PlacedCIDImage extends Raster {
  readonly src: string;
  limit: number;
}

// Document-wide ceilings shared by every open message (remote + CID), except images (distinct URLs per message) and per-image caps.
export const remoteImageLimits = { loads: 4, images: 64, placements: 256, imageBytes: 5 << 20, totalBytes: 16 << 20, imagePixels: 16_000_000, totalPixels: 32_000_000, deadlineMs: 20_000 } as const;
export const remoteImageProxyPrefix = '/api/ext/chat/mail/archive/remote-images/';
export const archiveBlobPrefix = '/api/ext/chat/mail/archive/blobs/';

const rasterMimes = new Set(['image/png', 'image/jpeg', 'image/gif', 'image/webp', 'image/avif']);
const sha256Pattern = /^[0-9a-f]{64}$/i;
const cidTokenPattern = /^[A-Za-z0-9._%+\-@=]{1,256}$/;
const remoteImageIDPattern = /^[A-Za-z0-9._-]{1,128}$/;

/** Declared Content-Type essence, kept only when it is an allowed raster type. */
export function declaredRasterMime(contentType: string | null): string {
  if (!contentType) return '';
  const essence = contentType.split(';')[0]!.trim().toLowerCase();
  return rasterMimes.has(essence) ? essence : '';
}

export function hasValidOwner(owner: Partial<MailArchiveOwner> | undefined): owner is MailArchiveOwner {
  return !!owner
    && typeof owner.plugin === 'string' && owner.plugin.trim() !== ''
    && typeof owner.workspace === 'string' && owner.workspace.trim() !== ''
    && typeof owner.ext_msg_id === 'string' && owner.ext_msg_id.trim() !== '';
}

function ownerQueryString(owner: MailArchiveOwner): string {
  const params = new URLSearchParams();
  params.set('plugin_id', owner.plugin);
  params.set('workspace_ext_id', owner.workspace);
  params.set('ext_msg_id', owner.ext_msg_id);
  return params.toString();
}

/** Relative same-origin URL for an owned message's proxied remote image, or '' when invalid. */
export function remoteImageProxyURL(owner: Partial<MailArchiveOwner> | undefined, imageId: string): string {
  if (!hasValidOwner(owner) || !imageId || imageId === '.' || imageId === '..' || !remoteImageIDPattern.test(imageId)) return '';
  return remoteImageProxyPrefix + encodeURIComponent(imageId) + '?' + ownerQueryString(owner);
}

/** Relative same-origin URL for an owned message's archived attachment blob, or '' when invalid. */
export function archiveBlobURL(owner: Partial<MailArchiveOwner> | undefined, sha256: string): string {
  const normalized = typeof sha256 === 'string' ? sha256.trim().toLowerCase() : '';
  if (!hasValidOwner(owner) || !sha256Pattern.test(normalized)) return '';
  return archiveBlobPrefix + normalized + '?' + ownerQueryString(owner);
}

/** Local deduplication key for repeated blocked_images entries (never sent over the network). */
export function blockedImageGroupKey(entry: BlockedImage): string {
  const raw = typeof entry.original_url === 'string' ? entry.original_url.trim() : '';
  if (raw) {
    const slashed = raw.replace(/\\/g, '/');
    const withScheme = slashed.startsWith('//') ? 'https:' + slashed : slashed;
    try {
      const parsed = new URL(withScheme);
      if (parsed.protocol === 'http:' || parsed.protocol === 'https:') {
        parsed.hash = '';
        return 'u:' + parsed.href;
      }
    } catch { /* fall back to raw string */ }
    return 'r:' + raw;
  }
  return 'i:' + entry.id;
}

/** Normalizes an attachment content_id matching archive ingest rules (1..256 ASCII token). */
export function normalizeCIDToken(raw: string | undefined): string {
  if (typeof raw !== 'string') return '';
  let s = raw.trim();
  let strippedPrefix = false, strippedBrackets = false;
  for (;;) {
    if (!strippedBrackets && s.length >= 2 && s.startsWith('<') && s.endsWith('>')) {
      s = s.slice(1, -1).trim(); strippedBrackets = true; continue;
    }
    if (!strippedPrefix && /^cid:/i.test(s)) {
      s = s.slice(4).trim(); strippedPrefix = true; continue;
    }
    break;
  }
  return cidTokenPattern.test(s) ? s : '';
}

/** RFC 2392 single-pass percent-decoding with graceful fallback keeping malformed % literals intact. */
export function decodeCIDToken(raw: string): string {
  return raw.replace(/(?:%[0-9a-fA-F]{2})+/g, seq => {
    try { return decodeURIComponent(seq); } catch {
      return seq.replace(/%([0-7][0-9a-fA-F])/g, (_, hex: string) => String.fromCharCode(parseInt(hex, 16)));
    }
  });
}

interface CIDEntry { readonly sha256: string; readonly mime: string }

export interface CIDIndex {
  readonly exact: ReadonlyMap<string, CIDEntry>;
  readonly lower: ReadonlyMap<string, CIDEntry | 'ambiguous'>;
  readonly distinctRasterBlobs: number;
}

/** Indexes owned archived attachments for CID lookup: first-wins on exact duplicates, unambiguous case fallback only. */
export function buildCIDIndex(attachments: readonly Attachment[] | undefined): CIDIndex {
  const exact = new Map<string, CIDEntry>();
  const lower = new Map<string, CIDEntry | 'ambiguous'>();
  const rasterBlobs = new Set<string>();
  if (!attachments?.length) return { exact, lower, distinctRasterBlobs: 0 };
  for (const att of attachments) {
    if (!att || att.external_link) continue;
    const sha = typeof att.sha256 === 'string' ? att.sha256.trim().toLowerCase() : '';
    if (!sha256Pattern.test(sha)) continue;
    const token = normalizeCIDToken(att.content_id);
    if (!token || exact.has(token)) continue;
    const mime = declaredRasterMime(att.mime || null);
    const entry: CIDEntry = { sha256: sha, mime };
    exact.set(token, entry);
    if (mime) rasterBlobs.add(sha);
    const key = token.toLowerCase();
    const prev = lower.get(key);
    if (!prev) lower.set(key, entry);
    else if (prev !== 'ambiguous' && prev.sha256 !== sha) lower.set(key, 'ambiguous');
    else if (prev !== 'ambiguous' && !prev.mime && mime) lower.set(key, entry);
  }
  return { exact, lower, distinctRasterBlobs: rasterBlobs.size };
}

/** Resolves a raw CID token (after cid:) via RFC 2392 decode, exact match first, safe unambiguous case fallback second. */
export function resolveCID(index: CIDIndex, rawToken: string): string {
  if (!index.exact.size || !rawToken) return '';
  const decoded = decodeCIDToken(rawToken);
  if (!decoded) return '';
  const exactHit = index.exact.get(decoded);
  if (exactHit) return exactHit.mime ? exactHit.sha256 : '';
  const lowerHit = index.lower.get(decoded.toLowerCase());
  return lowerHit && lowerHit !== 'ambiguous' && lowerHit.mime ? lowerHit.sha256 : '';
}

interface Box { type: string; content: number; end: number }
/** Bounded ISOBMFF box walk: every box stays inside its parent, and every parent inside the buffer. */
function* boxes(b: Uint8Array, v: DataView, start: number, end: number): Generator<Box> {
  for (let at = start; at + 8 <= end;) {
    let size = v.getUint32(at), header = 8;
    if (size === 1) {
      if (at + 16 > end || v.getUint32(at + 8) !== 0) return;
      size = v.getUint32(at + 12); header = 16;
    } else if (size === 0) size = end - at;
    if (size < header || at + size > end) return;
    yield { type: String.fromCharCode(b[at + 4]!, b[at + 5]!, b[at + 6]!, b[at + 7]!), content: at + header, end: at + size };
    at += size;
  }
}

/** Static AVIF dimensions from the `meta/iprp/ipco/ispe` property set; other brands (including animated `avis`) are refused. */
function avifRaster(b: Uint8Array, v: DataView): Raster | null {
  const ascii = (at: number, text: string): boolean => [...text].every((c, i) => b[at + i] === c.charCodeAt(0));
  let ftyp: Box | undefined, meta: Box | undefined;
  for (const box of boxes(b, v, 0, b.length)) {
    if (box.type === 'ftyp' && !ftyp) ftyp = box;
    else if (box.type === 'meta' && !meta) meta = box;
    if (ftyp && meta) break;
  }
  if (!ftyp || !meta || meta.content + 4 > meta.end) return null;
  const compatible = (from: number): boolean => { for (let at = from; at + 4 <= ftyp!.end; at += 4) if (ascii(at, 'avif')) return true; return false; };
  if (!(ftyp.end >= ftyp.content + 4 && ascii(ftyp.content, 'avif')) && !compatible(ftyp.content + 8)) return null;
  let width = 0, height = 0;
  for (const child of boxes(b, v, meta.content + 4, meta.end)) {
    if (child.type !== 'iprp') continue;
    for (const prop of boxes(b, v, child.content, child.end)) {
      if (prop.type !== 'ipco') continue;
      for (const item of boxes(b, v, prop.content, prop.end)) {
        if (item.type !== 'ispe' || item.content + 12 > item.end) continue;
        width = Math.max(width, v.getUint32(item.content + 4)); height = Math.max(height, v.getUint32(item.content + 8));
      }
    }
  }
  return width > 0 && height > 0 ? { mime: 'image/avif', width, height } : null;
}

/** Type and dimensions from the file header, so oversized images are refused before any decode. */
export function rasterInfo(b: Uint8Array): Raster | null {
  const v = new DataView(b.buffer, b.byteOffset, b.byteLength), ascii = (at: number, text: string): boolean => [...text].every((c, i) => b[at + i] === c.charCodeAt(0));
  const found = (mime: string, width: number, height: number): Raster | null => width > 0 && height > 0 ? { mime, width, height } : null;
  if (b.length >= 24 && v.getUint32(0) === 0x89504e47 && ascii(12, 'IHDR')) return found('image/png', v.getUint32(16), v.getUint32(20));
  if (b.length >= 10 && ascii(0, 'GIF8')) return found('image/gif', v.getUint16(6, true), v.getUint16(8, true));
  if (b.length >= 30 && ascii(0, 'RIFF') && ascii(8, 'WEBP')) {
    if (ascii(12, 'VP8 ')) return found('image/webp', v.getUint16(26, true) & 0x3fff, v.getUint16(28, true) & 0x3fff);
    if (ascii(12, 'VP8L')) { const bits = v.getUint32(21, true); return found('image/webp', (bits & 0x3fff) + 1, (bits >>> 14 & 0x3fff) + 1); }
    if (ascii(12, 'VP8X')) return found('image/webp', (v.getUint32(24, true) & 0xffffff) + 1, (v.getUint32(26, true) >>> 8) + 1);
    return null;
  }
  if (b.length >= 4 && v.getUint16(0) === 0xffd8) {
    for (let at = 2; at + 9 <= b.length;) {
      if (b[at] !== 0xff) return null;
      const marker = b[at + 1]!;
      if (marker === 0xff) { at++; continue; }
      if (marker >= 0xc0 && marker <= 0xcf && marker !== 0xc4 && marker !== 0xc8 && marker !== 0xcc) return found('image/jpeg', v.getUint16(at + 7), v.getUint16(at + 5));
      const size = v.getUint16(at + 2); if (size < 2) return null; at += 2 + size;
    }
  }
  return avifRaster(b, v);
}

/** Whoever holds a loaded image owns its claim and releases it. */
export interface LoadedImage extends Raster { src: string; bytes: number; claim: ImageClaim }

class ImageBudget {
  loads = 0; bytes = 0; pixels = 0; placements = 0; private readonly waiting = new Set<() => void>();
  async slot(signal: AbortSignal): Promise<void> {
    signal.throwIfAborted();
    if (this.loads < remoteImageLimits.loads) { this.loads++; return; }
    await new Promise<void>((resolve, reject) => {
      const grant = (): void => { signal.removeEventListener('abort', stop); resolve(); };
      const stop = (): void => { this.waiting.delete(grant); reject(signal.reason); };
      this.waiting.add(grant); signal.addEventListener('abort', stop, { once: true });
    });
  }
  // The slot passes straight to the next waiter, so the count never overshoots.
  done(): void { const next = this.waiting.values().next().value; if (next) { this.waiting.delete(next); next(); } else this.loads--; }
}
export const imageBudget = new ImageBudget();

/** One image's share of the budget, from its first chunk through loading and display. */
export class ImageClaim {
  private bytes = 0; private pixels = 0; private placements = 0;
  /** Takes the whole amount or nothing. */
  take(bytes: number, pixels: number, placements: number): boolean {
    if (imageBudget.bytes + bytes > remoteImageLimits.totalBytes || imageBudget.pixels + pixels > remoteImageLimits.totalPixels || imageBudget.placements + placements > remoteImageLimits.placements) return false;
    imageBudget.bytes += bytes; imageBudget.pixels += pixels; imageBudget.placements += placements;
    this.bytes += bytes; this.pixels += pixels; this.placements += placements; return true;
  }
  /** Repeating this is harmless. */
  release(): void {
    imageBudget.bytes -= this.bytes; imageBudget.pixels -= this.pixels; imageBudget.placements -= this.placements;
    this.bytes = this.pixels = this.placements = 0;
  }
}

/** Every chunk is claimed before it is kept, so concurrent bodies share one ceiling. */
async function readBounded(body: ReadableStream<Uint8Array>, claim: ImageClaim, signal: AbortSignal): Promise<Uint8Array | null> {
  const reader = body.getReader(), chunks: Uint8Array[] = []; let size = 0;
  const stop = (): void => { void reader.cancel().catch(() => {}); };
  signal.addEventListener('abort', stop, { once: true });
  try {
    for (;;) {
      signal.throwIfAborted();
      const { done, value } = await reader.read(); signal.throwIfAborted(); if (done) break;
      size += value.length; if (size > remoteImageLimits.imageBytes || !claim.take(value.length, 0, 0)) return null;
      chunks.push(value);
    }
  } finally { signal.removeEventListener('abort', stop); stop(); }
  const bytes = new Uint8Array(size); let at = 0; for (const chunk of chunks) { bytes.set(chunk, at); at += chunk.length; } return bytes;
}

function dataURL(mime: string, bytes: Uint8Array): string {
  const step = 24_576, parts = ['data:' + mime + ';base64,']; // A multiple of 3 keeps every piece free of padding.
  for (let at = 0; at < bytes.length; at += step) parts.push(btoa(String.fromCharCode(...bytes.subarray(at, at + step))));
  return parts.join('');
}

/** Platform decode gate: header-valid bytes that do not decode to the claimed size stay unshown. */
async function decodeRaster(bytes: Uint8Array, info: Raster): Promise<boolean> {
  const blob = new Blob([new Uint8Array(bytes)], { type: info.mime });
  if (typeof createImageBitmap === 'function') {
    let bitmap: ImageBitmap | undefined;
    try {
      bitmap = await createImageBitmap(blob);
      return bitmap.width === info.width && bitmap.height === info.height;
    } catch { return false; } finally { bitmap?.close(); }
  }
  if (typeof Image === 'undefined') return false;
  const url = URL.createObjectURL(blob), image = new Image();
  try {
    await new Promise<void>((resolve, reject) => {
      image.onload = () => resolve();
      image.onerror = () => reject(new Error('raster decode failed'));
      image.src = url;
    });
    return image.naturalWidth === info.width && image.naturalHeight === info.height;
  } catch { return false; } finally {
    image.onload = null; image.onerror = null; URL.revokeObjectURL(url);
  }
}

function sameOriginArchiveResponse(responseURL: string, expectedPrefix: string): boolean {
  if (!responseURL) return true;
  const origin = typeof location !== 'undefined' ? location.origin : '';
  if (!origin) return false;
  try {
    const parsed = new URL(responseURL, origin);
    return parsed.origin === origin && parsed.pathname.startsWith(expectedPrefix);
  } catch { return false; }
}

/** Fetches a bounded, decoded raster from a relative same-origin mail archive route. */
export async function loadSameOriginImage(url: string, expectedPrefix: string, signal: AbortSignal): Promise<LoadedImage | null> {
  if (!url || !url.startsWith(expectedPrefix) || url.startsWith('//')) return null;
  try { await imageBudget.slot(signal); } catch { return null; }
  const claim = new ImageClaim(); let kept = false;
  try {
    if (!claim.take(0, 0, 1)) return null;
    const limited = AbortSignal.any([signal, AbortSignal.timeout(remoteImageLimits.deadlineMs)]);
    // Relative same-origin fetch with redirect:'error' keeps dashboard cookies local and blocks cross-origin hops.
    const response = await fetch(url, { method: 'GET', mode: 'same-origin', credentials: 'same-origin', redirect: 'error', referrerPolicy: 'no-referrer', signal: limited });
    const declared = declaredRasterMime(response.headers.get('content-type'));
    const length = response.headers.get('content-length');
    const oversized = length !== null && (!/^\d+$/.test(length.trim()) || Number(length) > remoteImageLimits.imageBytes);
    if (!response.ok || !response.body || !declared || oversized || !sameOriginArchiveResponse(response.url, expectedPrefix)) {
      void response.body?.cancel().catch(() => {});
      return null;
    }
    const bytes = await readBounded(response.body, claim, limited), info = bytes && rasterInfo(bytes);
    if (!bytes || !info || info.mime !== declared || signal.aborted) return null;
    const pixels = info.width * info.height;
    if (pixels > remoteImageLimits.imagePixels || !claim.take(0, pixels, 0)) return null;
    // A decode cannot be aborted, so its claim and slot stay held until it settles.
    if (!(await decodeRaster(bytes, info)) || signal.aborted) return null;
    const image: LoadedImage = { ...info, bytes: bytes.length, src: dataURL(info.mime, bytes), claim }; kept = true; return image;
  } catch { return null; } finally { if (!kept) claim.release(); imageBudget.done(); }
}
