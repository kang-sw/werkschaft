import { button, el, tr } from './api.ts';

/** Remote image the server replaced with an inert placeholder. */
export interface BlockedImage { id: string; original_url: string; alt?: string }

export const mailFrameSandbox = 'allow-popups allow-popups-to-escape-sandbox';
export const mailFrameCSP = "default-src 'none'; style-src 'unsafe-inline'; img-src blob: data:";

// Document-wide ceilings shared by every open message, except images (distinct URLs per message) and the per-image caps.
export const remoteImageLimits = { loads: 4, images: 64, placements: 256, imageBytes: 5 << 20, totalBytes: 16 << 20, imagePixels: 16_000_000, totalPixels: 32_000_000, deadlineMs: 20_000 } as const;
const maxStageHeight = 8000, maxSizerNodes = 4000;
const rasterMimes = new Set(['image/png', 'image/jpeg', 'image/gif', 'image/webp', 'image/avif']);

/** Declared Content-Type essence, kept only when it is an allowed raster type. */
export function declaredRasterMime(contentType: string | null): string {
  if (!contentType) return '';
  const essence = contentType.split(';')[0]!.trim().toLowerCase();
  return rasterMimes.has(essence) ? essence : '';
}

/** Absolute http(s) URL that may be fetched after opt-in, or '' when refused. */
export function remoteImageURL(raw: string, pageOrigin: string): string {
  if (!/^(?:https?:)?[\\/]{2}/i.test(raw)) return '';
  let url: URL; try { url = new URL(raw, 'https://mail.invalid/'); } catch { return ''; }
  if (!/^https?:$/.test(url.protocol) || url.username || url.password || url.origin === pageOrigin) return '';
  // A message must not reach services listening on the reader's own machine.
  const host = url.hostname.replace(/\.$/, '');
  if (/^(?:127\..*|0\.0\.0\.0|localhost|.*\.localhost|\[::1?\]|\[::ffff:7f.*\])$/i.test(host)) return '';
  url.hash = ''; return url.href;
}

export interface Raster { mime: string; width: number; height: number }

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
interface LoadedImage extends Raster { src: string; bytes: number; claim: ImageClaim }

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
class ImageClaim {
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

async function loadRemoteImage(raw: string, signal: AbortSignal): Promise<LoadedImage | null> {
  const origin = location.origin, url = remoteImageURL(raw, origin); if (!url) return null;
  try { await imageBudget.slot(signal); } catch { return null; }
  const claim = new ImageClaim(); let kept = false;
  try {
    if (!claim.take(0, 0, 1)) return null;
    const limited = AbortSignal.any([signal, AbortSignal.timeout(remoteImageLimits.deadlineMs)]);
    // redirect:'error' refuses before any redirect target (e.g. loopback) is requested.
    const response = await fetch(url, { mode: 'cors', credentials: 'omit', redirect: 'error', referrerPolicy: 'no-referrer', signal: limited });
    const declared = declaredRasterMime(response.headers.get('content-type'));
    const length = response.headers.get('content-length');
    const oversized = length !== null && (!/^\d+$/.test(length.trim()) || Number(length) > remoteImageLimits.imageBytes);
    if (!response.ok || !response.body || !declared || oversized || !remoteImageURL(response.url || url, origin)) { void response.body?.cancel().catch(() => {}); return null; }
    const bytes = await readBounded(response.body, claim, limited), info = bytes && rasterInfo(bytes);
    if (!bytes || !info || info.mime !== declared || signal.aborted) return null;
    const pixels = info.width * info.height;
    if (pixels > remoteImageLimits.imagePixels || !claim.take(0, pixels, 0)) return null;
    // A decode cannot be aborted, so its claim and slot stay held until it settles.
    if (!(await decodeRaster(bytes, info)) || signal.aborted) return null;
    const image = { ...info, bytes: bytes.length, src: dataURL(info.mime, bytes), claim }; kept = true; return image;
  } catch { return null; } finally { if (!kept) claim.release(); imageBudget.done(); }
}

const frameCSS = (dark: boolean): string => {
  const [card, ink, link, wash] = dark ? ['#1e2024', '#e7e7e4', '#7aa2ff', '#2b2d32'] : ['#ffffff', '#1b1d21', '#2b62d9', '#e9e8e3'];
  return 'html{color-scheme:' + (dark ? 'dark' : 'light') + '}html,body{margin:0;background:' + card + '}'
    + '.em-doc{display:flow-root;padding:12px 14px;color:' + ink + ';font:13.5px/1.65 system-ui,-apple-system,"Segoe UI",Roboto,"Noto Sans KR",sans-serif;overflow-wrap:anywhere}'
    + '.em-doc a{color:' + link + '}.em-doc table{max-width:100%}.em-doc pre{white-space:pre-wrap}.em-doc img,.em-doc .em-img{max-width:100%;height:auto}.em-doc .em-img{display:inline-block}'
    + '.em-doc img[data-blocked-image-id]:not([src]){background:' + wash + '}';
};

/** Sender colors assume a light page, so such mail keeps one in the dark theme. */
export function authoredColors(html: string): boolean { return /\sbgcolor="|\sstyle="[^"]*\bcolor\s*:/i.test(html); }

/** Sandboxed document. Sanitized HTML has no active remote source; only loaded data: images are added, once per id. */
export function mailFrameDocument(html: string, images: ReadonlyMap<string, { src: string }>, dark: boolean): string {
  // The sanitizer escapes quotes in text and values, so this literal only matches its own attribute.
  const unplaced = new Map(images);
  const body = html.replace(/ data-blocked-image-id="([^"]*)"/g, (all, id: string) => { const image = unplaced.get(id); unplaced.delete(id); return image && /^data:image\/(?:png|gif|jpeg|webp|avif);base64,[A-Za-z0-9+/=]+$/.test(image.src) ? ' src="' + image.src + '"' + all : all; });
  return '<!doctype html><html><head><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="' + mailFrameCSP + '"><meta name="referrer" content="no-referrer"><style>' + frameCSS(dark) + '</style></head><body class="em-doc">' + body + '</body></html>';
}

const sizerTags = new Set('a abbr article b blockquote br caption code col colgroup dd div dl dt em figcaption figure h1 h2 h3 h4 h5 h6 hr i li ol p pre q s section small span strong sub sup table tbody td tfoot th thead tr u ul'.split(' '));
const sizerAttributes = ['align', 'border', 'cellpadding', 'cellspacing', 'colspan', 'height', 'rowspan', 'span', 'valign', 'width'];
// Layout only. visibility is left out because it would show the copy.
const sizerStyles = ['border-bottom-style', 'border-bottom-width', 'border-left-style', 'border-left-width', 'border-right-style', 'border-right-width', 'border-top-style', 'border-top-width', 'clear', 'display', 'float', 'font-family', 'font-size', 'font-style', 'font-weight', 'height', 'letter-spacing', 'line-height', 'margin-bottom', 'margin-left', 'margin-right', 'margin-top', 'max-height', 'max-width', 'min-height', 'min-width', 'overflow-wrap', 'padding-bottom', 'padding-left', 'padding-right', 'padding-top', 'text-indent', 'text-transform', 'vertical-align', 'white-space', 'width', 'word-break'];

function inlineRaster(src: string): Raster | null {
  const at = src.startsWith('data:image/') ? src.indexOf(';base64,') : -1; if (at < 0) return null;
  try { return rasterInfo(Uint8Array.from(atob(src.slice(at + 8, at + 8 + 87_384)), c => c.charCodeAt(0))); } catch { return null; }
}

/**
 * Copies structure, text and layout properties, never URLs, ids, classes or
 * handlers. The frame's opaque origin hides its height from this document, so
 * this invisible copy gives the box its size without scripts in the frame.
 */
export function mailSizer(source: Node, images: ReadonlyMap<string, Raster>): HTMLElement {
  const root = el('div', 'em-doc'), work: { from: Node; to: HTMLElement }[] = []; let nodes = 0;
  const push = (from: Node, to: HTMLElement): void => { for (let n = from.lastChild; n; n = n.previousSibling) work.push({ from: n, to }); };
  push(source, root);
  while (work.length && nodes++ < maxSizerNodes) {
    const { from, to } = work.pop()!;
    if (from.nodeType === 3) { to.append(document.createTextNode(from.textContent || '')); continue; }
    if (from.nodeType !== 1) continue;
    const node = from as HTMLElement, tag = node.localName;
    if (tag !== 'img' && !sizerTags.has(tag)) { push(node, to); continue; }
    const copy = document.createElement(tag === 'img' ? 'span' : tag);
    if (tag === 'img') {
      const size = images.get(node.getAttribute('data-blocked-image-id') || '') || inlineRaster(node.getAttribute('src') || '');
      copy.className = 'em-img';
      if (size) { const width = node.getAttribute('width') || String(size.width); copy.style.setProperty('width', /^\d+$/.test(width) ? width + 'px' : width); copy.style.setProperty('aspect-ratio', size.width + ' / ' + size.height); }
      else copy.append(document.createTextNode(node.getAttribute('alt') || ''));
    } else for (const name of sizerAttributes) { const value = node.getAttribute(name); if (value !== null) copy.setAttribute(name, value); }
    if (node.style) for (const name of sizerStyles) { const value = node.style.getPropertyValue(name); if (value) copy.style.setProperty(name, value); }
    to.append(copy); if (tag !== 'img') push(node, copy);
  }
  return root;
}

type ImageState = 'blocked' | 'loading' | 'shown' | 'failed';

/**
 * One message body. It starts inactive and holds no frame until setActive(true).
 * CSS hooks: .em-html, .em-html-banner[data-state], .em-html-banner-text,
 * .em-html-stage, .em-html-sizer, .em-html-frame.
 */
export class MailHTMLFrame {
  readonly host = el('div', 'em-html');
  private readonly stage = el('div', 'em-html-stage'); private readonly text = el('span', 'em-html-banner-text');
  private readonly banner = el('div', 'em-html-banner'); private readonly toggle: HTMLButtonElement; private readonly retry: HTMLButtonElement;
  // owned also holds finished images that still wait for a sibling.
  private readonly images = new Map<string, LoadedImage>(); private readonly owned = new Set<LoadedImage>(); private readonly html: string; private readonly blocked: readonly BlockedImage[];
  private active = false; private disposed = false; private wanted = false; private state: ImageState = 'blocked'; private height = 0;
  private run: AbortController | null = null; private observer: ResizeObserver | null = null;

  constructor(html: string, blocked: readonly BlockedImage[]) {
    this.html = html; this.blocked = blocked;
    this.toggle = button('', () => { if (this.wanted) this.hideImages(); else void this.showImages(); }, 'ec-button em-html-images');
    this.retry = button(tr("js.extchat.retry"), () => { this.dropImages(); void this.showImages(); }, 'ec-button em-html-retry');
    this.text.setAttribute('role', 'status'); this.banner.append(this.text, this.retry, this.toggle); this.banner.hidden = !blocked.length;
    // The frame overlays its sizer; both are layout invariants, not theming.
    Object.assign(this.stage.style, { position: 'relative', overflow: 'hidden', boxSizing: 'border-box', minHeight: '48px', maxHeight: maxStageHeight + 'px', paddingBottom: '2px' });
    this.host.append(this.banner, this.stage); this.renderBanner();
  }

  setActive(active: boolean): void {
    if (this.disposed || active === this.active) return;
    this.active = active;
    if (!active) { this.suspend(); return; }
    this.render(); this.stage.style.minHeight = '48px';
    if (typeof ResizeObserver === 'function') {
      this.observer = new ResizeObserver(entries => { const size = entries.at(-1)?.borderBoxSize[0]?.blockSize; if (size) this.height = size; });
      this.observer.observe(this.stage, { box: 'border-box' });
    }
    if (this.wanted) void this.showImages();
  }

  dispose(): void {
    if (this.disposed) return;
    this.suspend(); this.disposed = true; this.active = false; this.host.replaceChildren(); this.host.remove();
  }

  // Keeps the box height so releasing an off-screen body does not move the list.
  private suspend(): void {
    this.observer?.disconnect(); this.observer = null; this.dropImages();
    if (this.height) this.stage.style.minHeight = Math.min(this.height, maxStageHeight) + 'px';
    this.stage.replaceChildren(); this.state = 'blocked'; this.renderBanner();
  }

  private dropImages(): void {
    this.run?.abort(); this.run = null;
    for (const image of this.owned) image.claim.release();
    this.owned.clear(); this.images.clear();
  }

  private hideImages(): void {
    const shown = this.images.size > 0; this.wanted = false; this.dropImages(); this.state = 'blocked'; this.renderBanner();
    if (shown && this.active) this.render();
  }

  private async showImages(): Promise<void> {
    if (!this.active || this.run) return;
    const run = this.run = new AbortController(); this.wanted = true; this.state = 'loading'; this.renderBanner();
    const byURL = new Map<string, Set<string>>();
    for (const { id, original_url: url } of this.blocked) {
      const ids = byURL.get(url);
      if (ids) { if (ids.size < remoteImageLimits.placements) ids.add(id); } else if (byURL.size < remoteImageLimits.images) byURL.set(url, new Set([id]));
    }
    const loaded = await Promise.all([...byURL].map(async ([url, ids]) => {
      const image = await loadRemoteImage(url, run.signal); if (!image) return null;
      if (this.run !== run) { image.claim.release(); return null; }
      this.owned.add(image); return { ids, image };
    }));
    if (this.run !== run) return;
    this.run = null;
    // Each load already claimed one placement. Repeats copy the data into the document again, so they
    // pay in full, and only after every distinct image has had its turn.
    for (const item of loaded) if (item) {
      const { ids, image } = item; let first = true;
      for (const id of ids) { if (!first && !image.claim.take(image.bytes, image.width * image.height, 1)) break; first = false; this.images.set(id, image); }
    }
    this.state = this.images.size ? 'shown' : 'failed'; this.renderBanner(); if (this.images.size) this.render();
  }

  private renderBanner(): void {
    const total = this.blocked.length, failed = total - this.images.size, { state } = this;
    this.banner.dataset.state = state === 'shown' && failed ? 'partial' : state;
    const text = state === 'loading' ? tr("js.extchat.mail_images_loading") : state === 'blocked' ? tr("js.extchat.mail_images_blocked", total) : failed ? tr("js.extchat.mail_images_failed", failed, total) : tr("js.extchat.mail_images_shown", total);
    if (this.text.textContent !== text) this.text.textContent = text;
    this.toggle.textContent = state === 'loading' ? tr("js.extchat.cancel") : state === 'blocked' ? tr("js.extchat.mail_images_show") : tr("js.extchat.mail_images_hide");
    this.retry.hidden = !failed || state === 'blocked' || state === 'loading';
  }

  private render(): void {
    const dark = document.documentElement.dataset.theme !== 'light' && !authoredColors(this.html);
    const sizer = el('div', 'em-html-sizer'), style = el('style', '', frameCSS(dark)), frame = el('iframe', 'em-html-frame');
    sizer.setAttribute('aria-hidden', 'true'); sizer.inert = true; Object.assign(sizer.style, { visibility: 'hidden', pointerEvents: 'none' });
    const template = el('template');
    // Template contents stay inert in this document: nothing loads or runs while the sizer copies layout.
    template.innerHTML = this.html;
    sizer.attachShadow({ mode: 'closed' }).append(style, mailSizer(template.content, this.images));
    frame.setAttribute('sandbox', mailFrameSandbox); frame.referrerPolicy = 'no-referrer'; frame.title = tr("js.extchat.mail_body");
    Object.assign(frame.style, { position: 'absolute', inset: '0', width: '100%', height: '100%', border: '0' });
    frame.srcdoc = mailFrameDocument(this.html, this.images, dark); this.stage.replaceChildren(sizer, frame);
  }
}
