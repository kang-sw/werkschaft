import { button, el, tr } from './api.ts';
import type { Attachment } from './api.ts';
import {
  archiveBlobPrefix, archiveBlobURL, blockedImageGroupKey, buildCIDIndex, decodeCIDToken, declaredRasterMime,
  hasValidOwner, imageBudget, loadSameOriginImage, normalizeCIDToken, rasterInfo, remoteImageLimits,
  remoteImageProxyPrefix, remoteImageProxyURL, resolveCID,
} from './mail-images.ts';
import type { BlockedImage, CIDIndex, LoadedImage, MailArchiveOwner, PlacedCIDImage, Raster } from './mail-images.ts';

export type { BlockedImage, CIDIndex, LoadedImage, MailArchiveOwner, PlacedCIDImage, Raster };
export {
  archiveBlobPrefix, archiveBlobURL, buildCIDIndex, decodeCIDToken, declaredRasterMime,
  imageBudget, normalizeCIDToken, rasterInfo, remoteImageLimits, remoteImageProxyPrefix,
  remoteImageProxyURL, resolveCID,
};

/** Optional archive ownership and attachment metadata supplied by the mail reader. */
export interface MailFrameOptions {
  readonly plugin?: string;
  readonly workspace?: string;
  readonly ext_msg_id?: string;
  readonly attachments?: readonly Attachment[];
}

export const mailFrameSandbox = 'allow-popups allow-popups-to-escape-sandbox';
export const mailFrameCSP = "default-src 'none'; style-src 'unsafe-inline'; img-src blob: data:";

const maxStageHeight = 8000, maxSizerNodes = 4000;
const validDataImage = /^data:image\/(?:png|gif|jpeg|webp|avif);base64,[A-Za-z0-9+/=]+$/;

const frameCSS = (dark: boolean): string => {
  const [card, ink, link, wash] = dark ? ['#1e2024', '#e7e7e4', '#7aa2ff', '#2b2d32'] : ['#ffffff', '#1b1d21', '#2b62d9', '#e9e8e3'];
  return 'html{color-scheme:' + (dark ? 'dark' : 'light') + '}html,body{margin:0;background:' + card + '}'
    + '.em-doc{display:flow-root;padding:12px 14px;color:' + ink + ';font:13.5px/1.65 system-ui,-apple-system,"Segoe UI",Roboto,"Noto Sans KR",sans-serif;overflow-wrap:anywhere}'
    + '.em-doc a{color:' + link + '}.em-doc table{max-width:100%}.em-doc pre{white-space:pre-wrap}.em-doc img,.em-doc .em-img{max-width:100%;height:auto}.em-doc .em-img{display:inline-block}'
    + '.em-doc img[data-blocked-image-id]:not([src]){background:' + wash + '}';
};

/** Sender colors assume a light page, so such mail keeps one in the dark theme. */
export function authoredColors(html: string): boolean { return /\sbgcolor="|\sstyle="[^"]*\bcolor\s*:/i.test(html); }

/**
 * Sandboxed document. Sanitized HTML has no active remote source; only loaded
 * data: images are injected, once per blocked id and up to each CID's claimed limit.
 * Tags carrying an existing src (e.g. src="cid:..." paired with srcset-derived
 * data-blocked-image-id) keep a single src and preserve CID precedence.
 */
export function mailFrameDocument(
  html: string,
  images: ReadonlyMap<string, { src: string }>,
  dark: boolean,
  cids?: ReadonlyMap<string, { src: string; limit?: number }>,
): string {
  // Sanitized HTML emits double-quoted attributes and escaped text, so <img ...> matches only real image tags.
  let body = html;
  if (images.size || cids?.size) {
    const unplaced = new Map(images);
    const cidLeft = cids?.size ? new Map([...cids].map(([k, v]) => [k, { src: v.src, left: v.limit ?? 1 }])) : null;
    body = html.replace(/<img\b[^>]*>/gi, tag => {
      const attrRe = /\s([a-zA-Z0-9:-]+)="([^"]*)"/g;
      let srcMatch: { start: number; end: number; lead: string; value: string } | null = null;
      let idMatch: { start: number; value: string } | null = null;
      let m: RegExpExecArray | null;
      while ((m = attrRe.exec(tag)) !== null) {
        const name = m[1]!.toLowerCase();
        if (name === 'src' && !srcMatch) srcMatch = { start: m.index, end: m.index + m[0].length, lead: m[0][0]!, value: m[2]! };
        else if (name === 'data-blocked-image-id' && !idMatch) idMatch = { start: m.index, value: m[2]! };
      }
      if (srcMatch) {
        if (cidLeft && /^cid:/i.test(srcMatch.value)) {
          const entry = cidLeft.get(srcMatch.value);
          if (entry && entry.left > 0 && validDataImage.test(entry.src)) {
            entry.left--;
            return tag.slice(0, srcMatch.start) + srcMatch.lead + 'src="' + entry.src + '"' + tag.slice(srcMatch.end);
          }
        }
        return tag;
      }
      if (idMatch) {
        const image = unplaced.get(idMatch.value); unplaced.delete(idMatch.value);
        if (image && validDataImage.test(image.src)) {
          return tag.slice(0, idMatch.start) + ' src="' + image.src + '"' + tag.slice(idMatch.start);
        }
      }
      return tag;
    });
  }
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
export function mailSizer(
  source: Node,
  images: ReadonlyMap<string, Raster>,
  cids?: ReadonlyMap<string, Raster & { limit?: number }>,
): HTMLElement {
  const root = el('div', 'em-doc'), work: { from: Node; to: HTMLElement }[] = []; let nodes = 0;
  const cidLeft = cids?.size ? new Map([...cids].map(([k, v]) => [k, { raster: v, left: v.limit ?? 1 }])) : null;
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
      const src = node.getAttribute('src') || '';
      let size: Raster | null = null;
      if (/^cid:/i.test(src)) {
        const entry = cidLeft?.get(src);
        if (entry && entry.left > 0) { entry.left--; size = entry.raster; }
      } else {
        size = inlineRaster(src) || images.get(node.getAttribute('data-blocked-image-id') || '') || null;
      }
      copy.className = 'em-img';
      if (size) { const width = node.getAttribute('width') || String(size.width); copy.style.setProperty('width', /^\d+$/.test(width) ? width + 'px' : width); copy.style.setProperty('aspect-ratio', size.width + ' / ' + size.height); }
      else copy.append(document.createTextNode(node.getAttribute('alt') || ''));
    } else for (const name of sizerAttributes) { const value = node.getAttribute(name); if (value !== null) copy.setAttribute(name, value); }
    if (node.style) for (const name of sizerStyles) { const value = node.style.getPropertyValue(name); if (value) copy.style.setProperty(name, value); }
    to.append(copy); if (tag !== 'img') push(node, copy);
  }
  return root;
}

interface ScannedHTMLImages {
  readonly cidBySHA: ReadonlyMap<string, readonly string[]>;
  readonly placeableBlocked: readonly BlockedImage[];
}

/** Single linear pass over <img> tags to resolve CID placements and filter shadowed/orphan blocked ids. */
function scanHTMLImages(html: string, blocked: readonly BlockedImage[], cidIndex: CIDIndex): ScannedHTMLImages {
  const cidBySHA = new Map<string, string[]>();
  const blockedIDs = new Set<string>();
  for (const b of blocked) if (b.id) blockedIDs.add(b.id);
  const maxCIDBlobs = Math.min(cidIndex.distinctRasterBlobs, remoteImageLimits.images);
  if (!blockedIDs.size && !maxCIDBlobs) return { cidBySHA, placeableBlocked: [] };

  const placeableIDs = new Set<string>();
  const imgRe = /<img\b[^>]*>/gi;
  const attrRe = /\s([a-zA-Z0-9:-]+)="([^"]*)"/g;
  let saturatedCIDs = 0;
  let match: RegExpExecArray | null;
  while ((match = imgRe.exec(html)) !== null) {
    let src: string | null = null, blockedId: string | null = null;
    attrRe.lastIndex = 0;
    let attr: RegExpExecArray | null;
    while ((attr = attrRe.exec(match[0])) !== null) {
      const name = attr[1]!.toLowerCase();
      if (name === 'src' && src === null) src = attr[2]!;
      else if (name === 'data-blocked-image-id' && blockedId === null) blockedId = attr[2]!;
    }
    if (src !== null) {
      // An existing src (e.g. cid: or data:) owns this <img>; ignore any srcset-derived data-blocked-image-id.
      if (maxCIDBlobs && /^cid:/i.test(src)) {
        const sha = resolveCID(cidIndex, src.slice(4));
        if (sha) {
          const refs = cidBySHA.get(sha);
          if (refs) {
            if (refs.length < remoteImageLimits.placements) {
              refs.push(src);
              if (refs.length === remoteImageLimits.placements) saturatedCIDs++;
            }
          } else if (cidBySHA.size < remoteImageLimits.images) {
            cidBySHA.set(sha, [src]);
            if (remoteImageLimits.placements <= 1) saturatedCIDs++;
          }
        }
      }
    } else if (blockedId && blockedIDs.has(blockedId)) {
      placeableIDs.add(blockedId);
    }
    if (saturatedCIDs >= maxCIDBlobs && placeableIDs.size === blockedIDs.size) break;
  }

  const seen = new Set<string>();
  const placeableBlocked: BlockedImage[] = [];
  for (const b of blocked) {
    if (!b.id || seen.has(b.id) || !placeableIDs.has(b.id)) continue;
    seen.add(b.id);
    placeableBlocked.push(b);
  }
  return { cidBySHA, placeableBlocked };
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
  // Remote (opt-in) and inline CID (automatic) keep separate ownership, runs, and visibility while sharing document/message caps.
  private readonly remoteImages = new Map<string, LoadedImage>(); private readonly remoteOwned = new Set<LoadedImage>();
  private cidPlaced = new Map<string, PlacedCIDImage>(); private readonly cidOwned = new Set<LoadedImage>();
  private readonly html: string; private readonly blocked: readonly BlockedImage[];
  private readonly owner: MailArchiveOwner | undefined; private readonly cidBySHA: ReadonlyMap<string, readonly string[]>;
  private active = false; private disposed = false; private wanted = false; private state: ImageState = 'blocked'; private height = 0;
  private remoteRun: AbortController | null = null; private cidRun: AbortController | null = null; private cidDone = false;
  private observer: ResizeObserver | null = null;

  constructor(html: string, blocked: readonly BlockedImage[], options?: MailFrameOptions) {
    this.html = html;
    this.owner = hasValidOwner(options) ? { plugin: options.plugin, workspace: options.workspace, ext_msg_id: options.ext_msg_id } : undefined;
    const scanned = scanHTMLImages(html, blocked, buildCIDIndex(options?.attachments));
    this.cidBySHA = scanned.cidBySHA;
    this.blocked = scanned.placeableBlocked;
    this.toggle = button('', () => { if (this.wanted) this.hideImages(); else void this.showImages(); }, 'ec-button em-html-images');
    // Retry keeps already-displayed remote images and their claims intact while retrying only missing items.
    this.retry = button(tr("js.extchat.retry"), () => { void this.showImages(); }, 'ec-button em-html-retry');
    this.text.setAttribute('role', 'status'); this.banner.append(this.text, this.retry, this.toggle); this.banner.hidden = !this.blocked.length;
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
    if (this.cidBySHA.size && this.owner) void this.loadCIDImages();
    if (this.wanted) void this.showImages();
  }

  dispose(): void {
    if (this.disposed) return;
    this.suspend(); this.disposed = true; this.active = false; this.host.replaceChildren(); this.host.remove();
  }

  // Keeps the box height so releasing an off-screen body does not move the list.
  private suspend(): void {
    this.observer?.disconnect(); this.observer = null; this.dropRemoteImages(); this.dropCIDImages();
    if (this.height) this.stage.style.minHeight = Math.min(this.height, maxStageHeight) + 'px';
    this.stage.replaceChildren(); this.state = 'blocked'; this.renderBanner();
  }

  private dropRemoteImages(): void {
    this.remoteRun?.abort(); this.remoteRun = null;
    for (const image of this.remoteOwned) image.claim.release();
    this.remoteOwned.clear(); this.remoteImages.clear();
  }

  private dropCIDImages(): void {
    this.cidRun?.abort(); this.cidRun = null; this.cidDone = false;
    for (const image of this.cidOwned) image.claim.release();
    this.cidOwned.clear(); this.cidPlaced.clear();
  }

  private hideImages(): void {
    const shown = this.remoteImages.size > 0; this.wanted = false; this.dropRemoteImages(); this.state = 'blocked'; this.renderBanner();
    if (shown && this.active) this.render();
  }

  private async loadCIDImages(): Promise<void> {
    if (!this.active || this.cidRun || this.cidDone || !this.cidBySHA.size || !this.owner) return;
    const run = this.cidRun = new AbortController();
    const owner = this.owner;
    const loaded = await Promise.all([...this.cidBySHA].map(async ([sha, refs]) => {
      const url = archiveBlobURL(owner, sha); if (!url) return null;
      const image = await loadSameOriginImage(url, archiveBlobPrefix, run.signal); if (!image) return null;
      if (this.cidRun !== run) { image.claim.release(); return null; }
      this.cidOwned.add(image); return { refs, image };
    }));
    if (this.cidRun !== run) return;
    this.cidRun = null; this.cidDone = true;
    const placed = new Map<string, PlacedCIDImage>();
    const addPlacement = (rawSrc: string, image: LoadedImage): void => {
      const existing = placed.get(rawSrc);
      if (existing) existing.limit++;
      else placed.set(rawSrc, { mime: image.mime, width: image.width, height: image.height, src: image.src, limit: 1 });
    };
    // Pass 1: every distinct CID blob uses its initial load claim before repeats compete for remaining budget.
    for (const item of loaded) if (item && item.refs.length) addPlacement(item.refs[0]!, item.image);
    // Pass 2: repeated placements (including aliases pointing to the same SHA) pay in full.
    for (const item of loaded) if (item && item.refs.length > 1) {
      const { refs, image } = item, pixels = image.width * image.height;
      for (let i = 1; i < refs.length; i++) {
        if (!image.claim.take(image.bytes, pixels, 1)) break;
        addPlacement(refs[i]!, image);
      }
    }
    this.cidPlaced = placed;
    if (placed.size && this.active) this.render();
  }

  private async showImages(): Promise<void> {
    if (!this.active || this.remoteRun || !this.blocked.length) return;
    const run = this.remoteRun = new AbortController(); this.wanted = true; this.state = 'loading'; this.renderBanner();
    const remoteCap = Math.max(0, remoteImageLimits.images - this.cidBySHA.size);
    const byKey = new Map<string, { fetchId: string; ids: Set<string> }>();
    for (const entry of this.blocked) {
      const key = blockedImageGroupKey(entry);
      const group = byKey.get(key);
      if (group) {
        if (group.ids.size < remoteImageLimits.placements) group.ids.add(entry.id);
        if (!group.fetchId && remoteImageProxyURL(this.owner, entry.id)) group.fetchId = entry.id;
      } else if (byKey.size < remoteCap) {
        byKey.set(key, { fetchId: remoteImageProxyURL(this.owner, entry.id) ? entry.id : '', ids: new Set([entry.id]) });
      }
    }
    const toFetch: { fetchId: string; ids: string[] }[] = [];
    const existingGroups: { image: LoadedImage; missing: string[] }[] = [];
    for (const { fetchId, ids } of byKey.values()) {
      const allIds = [...ids];
      const missing = allIds.filter(id => !this.remoteImages.has(id));
      if (!missing.length) continue;
      const already = allIds.map(id => this.remoteImages.get(id)).find(Boolean);
      if (already) existingGroups.push({ image: already, missing });
      else if (fetchId) toFetch.push({ fetchId, ids: missing });
    }
    const owner = this.owner;
    const loaded = await Promise.all(toFetch.map(async ({ fetchId, ids }) => {
      const url = remoteImageProxyURL(owner, fetchId); if (!url) return null;
      const image = await loadSameOriginImage(url, remoteImageProxyPrefix, run.signal); if (!image) return null;
      if (this.remoteRun !== run) { image.claim.release(); return null; }
      this.remoteOwned.add(image); return { ids, image };
    }));
    if (this.remoteRun !== run) return;
    this.remoteRun = null;
    let added = false;
    // Each load already claimed one placement. Repeats copy the data into the document again, so they
    // pay in full, and only after every distinct image has had its turn.
    for (const item of loaded) if (item && item.ids.length) {
      this.remoteImages.set(item.ids[0]!, item.image); added = true;
    }
    for (const item of loaded) if (item && item.ids.length > 1) {
      const { ids, image } = item, pixels = image.width * image.height;
      for (let i = 1; i < ids.length; i++) {
        if (!image.claim.take(image.bytes, pixels, 1)) break;
        this.remoteImages.set(ids[i]!, image); added = true;
      }
    }
    for (const { image, missing } of existingGroups) {
      const pixels = image.width * image.height;
      for (const id of missing) {
        if (!image.claim.take(image.bytes, pixels, 1)) break;
        this.remoteImages.set(id, image); added = true;
      }
    }
    this.state = this.remoteImages.size ? 'shown' : 'failed'; this.renderBanner();
    if (added && this.active) this.render();
  }

  private renderBanner(): void {
    const total = this.blocked.length, failed = total - this.remoteImages.size, { state } = this;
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
    sizer.attachShadow({ mode: 'closed' }).append(style, mailSizer(template.content, this.remoteImages, this.cidPlaced));
    frame.setAttribute('sandbox', mailFrameSandbox); frame.referrerPolicy = 'no-referrer'; frame.title = tr("js.extchat.mail_body");
    Object.assign(frame.style, { position: 'absolute', inset: '0', width: '100%', height: '100%', border: '0' });
    frame.srcdoc = mailFrameDocument(this.html, this.remoteImages, dark, this.cidPlaced); this.stage.replaceChildren(sizer, frame);
  }
}
