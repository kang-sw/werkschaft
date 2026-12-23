import { test } from 'node:test';
import type { TestContext } from 'node:test';
import assert from 'node:assert/strict';
import { waitUntil } from '../../../internal/wstestutil/js/testwait.mjs';
import { MailHTMLFrame, archiveBlobURL, authoredColors, buildCIDIndex, declaredRasterMime, decodeCIDToken, imageBudget, mailFrameDocument, mailSizer, normalizeCIDToken, rasterInfo, remoteImageLimits, remoteImageProxyURL, resolveCID } from './mail-html-frame.ts';
import type { BlockedImage, MailFrameOptions } from './mail-html-frame.ts';
import type { Attachment } from './api.ts';

class Style {
  [key: string]: unknown; readonly set = new Map<string, string>();
  setProperty(k: string, v: string): void { this.set.set(k, v); }
  getPropertyValue(k: string): string { return this.set.get(k) || ''; }
}
let lastTemplateHTML = '';
let decodeCalls = 0;
class Node {
  children: Node[] = []; parent: Node | null = null; dataset: Record<string, string> = {}; attributes = new Map<string, string>(); style = new Style();
  className = ''; text = ''; hidden = false; srcdoc = ''; markup = ''; content: Node | null = null; shadow: Node | null = null; onclick: (() => void) | null = null; readonly tag: string; readonly nodeType: number;
  constructor(tag: string, text = '') { this.tag = tag; this.text = text; this.nodeType = tag === '#text' ? 3 : 1; if (tag === 'template') this.content = new Node('#fragment'); }
  get innerHTML(): string { return this.markup; }
  set innerHTML(value: string) { this.markup = value; if (this.tag === 'template') lastTemplateHTML = value; }
  get localName(): string { return this.tag; }
  get lastChild(): Node | null { return this.children.at(-1) || null; }
  get previousSibling(): Node | null { return this.parent?.children[this.parent.children.indexOf(this) - 1] || null; }
  get textContent(): string { return this.text + this.children.map(n => n.textContent).join(''); }
  set textContent(text: string) { this.replaceChildren(); this.text = text; }
  append(...nodes: Node[]): void { for (const n of nodes) { n.remove(); n.parent = this; this.children.push(n); } }
  replaceChildren(...nodes: Node[]): void { for (const n of this.children) n.parent = null; this.children = []; this.text = ''; this.append(...nodes); }
  remove(): void { if (this.parent) this.parent.children = this.parent.children.filter(n => n !== this); this.parent = null; }
  setAttribute(k: string, v: string): void { this.attributes.set(k, v); }
  getAttribute(k: string): string | null { return this.attributes.get(k) ?? null; }
  attachShadow(): Node { return this.shadow = new Node('#shadow'); }
  all(): Node[] { return [this, ...this.children.flatMap(n => n.all())]; }
}
const dom = { documentElement: { dataset: {} as Record<string, string> }, createElement: (tag: string) => new Node(tag), createTextNode: (text: string) => new Node('#text', text) };
const install = (values: Record<string, unknown>): void => { for (const [name, value] of Object.entries(values)) Object.defineProperty(globalThis, name, { value, configurable: true, writable: true }); };
// Fake platform decoder: mirrors the createImageBitmap contract (resolve with the
// decoded size, reject undecodable bytes). The 0xEE sentinel marks corrupt payloads;
// real header-only fixtures above carry no such byte.
install({ document: dom, window: { wsT: (k: string, ...args: unknown[]) => [k, ...args].join(' ') }, location: { origin: 'http://127.0.0.1:7000' }, createImageBitmap: async (blob: Blob) => {
  decodeCalls++;
  const bytes = new Uint8Array(await blob.arrayBuffer()), info = rasterInfo(bytes);
  if (!info || bytes.includes(0xee)) throw new TypeError('decode failed');
  return { width: info.width, height: info.height, close: () => {} };
} });

const node = (n: unknown): Node => n as Node;
const tick = (): Promise<void> => new Promise(resolve => setImmediate(resolve));
const named = (root: Node, name: string): Node | undefined => root.all().find(n => n.className.split(' ').includes(name));
const png = (width: number, height: number, extra = 0): Uint8Array<ArrayBuffer> => { const b = new Uint8Array(24 + extra), v = new DataView(b.buffer); v.setUint32(0, 0x89504e47); v.setUint32(4, 0x0d0a1a0a); b.set([73, 72, 68, 82], 12); v.setUint32(16, width); v.setUint32(20, height); return b; };
const corruptPng = (): Uint8Array<ArrayBuffer> => { const b = png(20, 10, 4); b[24] = 0xee; return b; };
const box = (type: string, payload: Uint8Array): Uint8Array<ArrayBuffer> => { const b = new Uint8Array(8 + payload.length), v = new DataView(b.buffer); v.setUint32(0, b.length); b.set([...type].map(c => c.charCodeAt(0)), 4); b.set(payload, 8); return b; };
const avif = (width: number, height: number, brand = 'avif'): Uint8Array<ArrayBuffer> => {
  const u32 = (n: number): Uint8Array => { const b = new Uint8Array(4); new DataView(b.buffer).setUint32(0, n); return b; };
  const text = (s: string): Uint8Array => Uint8Array.from([...s].map(c => c.charCodeAt(0)));
  const ftyp = box('ftyp', new Uint8Array([...text(brand), ...u32(0), ...text('mif1'), ...text('miaf')]));
  const ispe = box('ispe', new Uint8Array([...u32(0), ...u32(width), ...u32(height)]));
  const meta = box('meta', new Uint8Array([...u32(0), ...box('iprp', box('ipco', ispe))]));
  const all = new Uint8Array(ftyp.length + meta.length); all.set(ftyp); all.set(meta, ftyp.length); return all;
};
const owner = { plugin: 'p', workspace: 'w', ext_msg_id: 'm1' };
const blocked = (n: number): BlockedImage[] => Array.from({ length: n }, (_, i) => ({ id: 'img-' + (i + 1), original_url: 'https://cdn.example/' + (i + 1) + '.png' }));
const markup = (n: number): string => blocked(n).map(b => '<img data-blocked-src="' + b.original_url + '" data-blocked-image-id="' + b.id + '">').join('');
interface Held { url: string; init: RequestInit; answer(body?: BodyInit, status?: number, contentType?: string | null, contentLength?: string): void; fail(): void }
function network(): Held[] {
  const calls: Held[] = [];
  install({ fetch: (url: string, init: RequestInit) => new Promise((resolve, reject) => {
    init.signal!.addEventListener('abort', () => reject(init.signal!.reason), { once: true });
    calls.push({ url, init, answer: (body = png(20, 10), status = 200, contentType, contentLength) => {
      const headers = new Headers();
      const declared = contentType === undefined ? (rasterInfo(body as Uint8Array)?.mime ?? 'application/octet-stream') : contentType;
      if (declared) headers.set('content-type', declared);
      if (contentLength !== undefined) headers.set('content-length', contentLength);
      resolve(new Response(body, { status, headers }));
    }, fail: () => reject(new TypeError('CORS')) });
  }) });
  return calls;
}
const used = (): { loads: number; bytes: number; pixels: number; placements: number } => ({ loads: imageBudget.loads, bytes: imageBudget.bytes, pixels: imageBudget.pixels, placements: imageBudget.placements });
const idle = (): void => assert.deepEqual(used(), { loads: 0, bytes: 0, pixels: 0, placements: 0 });
const mounted = (view: MailHTMLFrame): Node | undefined => named(node(view.host), 'em-html-frame');
const press = (view: MailHTMLFrame, name: string): void => named(node(view.host), name)!.onclick!();
const state = (view: MailHTMLFrame): string | undefined => named(node(view.host), 'em-html-banner')!.dataset.state;

test('remote image proxy URLs stay relative same-origin and require owner plus safe id', () => {
  const url = remoteImageProxyURL(owner, 'img-1');
  assert.equal(url, '/api/ext/chat/mail/archive/remote-images/img-1?plugin_id=p&workspace_ext_id=w&ext_msg_id=m1');
  const parsed = new URL(url, 'http://127.0.0.1:7000');
  assert.equal(parsed.pathname, '/api/ext/chat/mail/archive/remote-images/img-1');
  assert.deepEqual([...parsed.searchParams.entries()], [['plugin_id', 'p'], ['workspace_ext_id', 'w'], ['ext_msg_id', 'm1']]);
  for (const badOwner of [undefined, { plugin: '', workspace: 'w', ext_msg_id: 'm1' }, { plugin: 'p', workspace: ' ', ext_msg_id: 'm1' }, { plugin: 'p', workspace: 'w', ext_msg_id: '' }])
    assert.equal(remoteImageProxyURL(badOwner, 'img-1'), '');
  for (const badId of ['', '.', '..', '../blobs/abc', 'a/b', 'https://cdn.example/a.png', '//cdn.example/a.png', 'img-1?url=https://x'])
    assert.equal(remoteImageProxyURL(owner, badId), '', badId);
});

test('raster headers give type and size and refuse everything else', () => {
  assert.deepEqual(rasterInfo(png(640, 480)), { mime: 'image/png', width: 640, height: 480 });
  assert.deepEqual(rasterInfo(Uint8Array.from([71, 73, 70, 56, 57, 97, 5, 0, 7, 0])), { mime: 'image/gif', width: 5, height: 7 });
  assert.deepEqual(rasterInfo(Uint8Array.from([0xff, 0xd8, 0xff, 0xe0, 0, 4, 0, 0, 0xff, 0xc2, 0, 17, 8, 0, 9, 0, 12])), { mime: 'image/jpeg', width: 12, height: 9 });
  const webp = (kind: string, tail: number[]): Uint8Array => { const b = new Uint8Array(30); b.set(Buffer.from('RIFF\0\0\0\0WEBP' + kind)); b.set(tail, 20); return b; };
  assert.deepEqual(rasterInfo(webp('VP8X', [0, 0, 0, 0, 31, 1, 0, 9, 0, 0])), { mime: 'image/webp', width: 288, height: 10 });
  assert.deepEqual(rasterInfo(webp('VP8 ', [0, 0, 0, 0, 0, 0, 40, 0, 30, 0])), { mime: 'image/webp', width: 40, height: 30 });
  assert.equal(rasterInfo(png(0, 10)), null); assert.equal(rasterInfo(Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" onload="x"/>')), null); assert.equal(rasterInfo(new Uint8Array()), null);
  assert.deepEqual(rasterInfo(avif(640, 480)), { mime: 'image/avif', width: 640, height: 480 });
  assert.equal(rasterInfo(avif(640, 480, 'avis')), null);
  assert.equal(rasterInfo(avif(640, 0)), null);
  assert.equal(rasterInfo(avif(640, 480).subarray(0, avif(640, 480).length - 2)), null);
  assert.equal(rasterInfo(box('ftyp', Uint8Array.from([104, 101, 105, 99, 0, 0, 0, 0]))), null);
  assert.equal(declaredRasterMime('image/png'), 'image/png');
  assert.equal(declaredRasterMime('Image/PNG; charset=binary'), 'image/png');
  assert.equal(declaredRasterMime('image/jpeg'), 'image/jpeg');
  assert.equal(declaredRasterMime('image/avif'), 'image/avif');
  for (const ct of [null, '', 'image/svg+xml', 'text/html', 'image/pngx', 'application/octet-stream']) assert.equal(declaredRasterMime(ct), '', String(ct));
});

test('the frame document keeps the strict policy first and activates only loaded data images', () => {
  const data = 'data:image/png;base64,AAAA', html = markup(3) + '<p>data-blocked-image-id=&#34;img-1&#34;</p>';
  const out = mailFrameDocument(html, new Map([['img-1', { src: data }], ['img-2', { src: 'https://cdn.example/2.png' }], ['img-3', { src: data + '" onerror="x' }]]), true);
  assert(out.indexOf('Content-Security-Policy') < out.indexOf('<style>'));
  assert(out.includes("content=\"default-src 'none'; style-src 'unsafe-inline'; img-src blob: data:\""));
  assert.equal(out.split(' src="').length, 2); assert(out.includes(' src="' + data + '" data-blocked-image-id="img-1"')); assert(!out.includes('onerror'));
  const avifDoc = mailFrameDocument(markup(1), new Map([['img-1', { src: 'data:image/avif;base64,AAAA' }]]), true);
  assert(avifDoc.includes(' src="data:image/avif;base64,AAAA"'));
  assert.equal(mailFrameDocument(markup(1) + markup(1), new Map([['img-1', { src: data }]]), true).split(' src="').length, 2);
  assert(authoredColors('<td bgcolor="#fff">')); assert(authoredColors('<p style="margin: 0; color: #333">')); assert(!authoredColors('<p style="margin: 0">color: red</p>'));
});

test('the sizer copies text and layout but never URLs, classes, handlers or visibility', () => {
  const body = new Node('body'), link = new Node('a', ''), script = new Node('script'), image = new Node('img'), cell = new Node('td');
  link.append(new Node('#text', 'open')); for (const k of ['href', 'onclick', 'id', 'class']) link.setAttribute(k, 'x');
  link.style.setProperty('padding-top', '4px'); link.style.setProperty('visibility', 'visible'); link.style.setProperty('background-image', 'url(x)');
  image.setAttribute('src', 'https://cdn.example/x'); image.setAttribute('data-blocked-image-id', 'img-1'); cell.setAttribute('colspan', '2'); body.append(link, script, image, cell);
  const out = node(mailSizer(body as unknown as Element, new Map([['img-1', { mime: 'image/png', width: 20, height: 10 }]]))), [a, img, td] = out.children;
  assert.deepEqual(out.children.map(n => n.tag), ['a', 'span', 'td']); assert.equal(a!.textContent, 'open');
  assert.equal(a!.attributes.size, 0); assert.deepEqual([...a!.style.set], [['padding-top', '4px']]);
  assert.equal(img!.attributes.size, 0); assert.equal(img!.style.set.get('aspect-ratio'), '20 / 10'); assert.equal(td!.getAttribute('colspan'), '2');
});

test('no frame or request exists before activation and opt-in', async () => {
  const calls = network(), view = new MailHTMLFrame(markup(2), blocked(2), owner);
  press(view, 'em-html-images'); assert.equal(calls.length, 0); assert.equal(mounted(view), undefined);
  view.setActive(true); await tick(); assert.equal(calls.length, 0);
  const frame = mounted(view)!; assert.equal(frame.getAttribute('sandbox'), 'allow-popups allow-popups-to-escape-sandbox'); assert(!frame.srcdoc.includes(' src="'));
  assert.equal(named(node(new MailHTMLFrame('<p>x</p>', []).host), 'em-html-banner')!.hidden, true); view.dispose();
});

test('opt-in loads through the same-origin proxy, bounds concurrency and keeps failures inert', async () => {
  const calls = network(), view = new MailHTMLFrame(markup(6), blocked(6), owner); view.setActive(true); const first = mounted(view);
  press(view, 'em-html-images'); await tick(); assert.equal(calls.length, remoteImageLimits.loads); assert.equal(state(view), 'loading');
  for (const { url, init } of calls) {
    assert(url.startsWith('/api/ext/chat/mail/archive/remote-images/img-')); assert(!url.includes('cdn.example'));
    const params = new URL(url, 'http://127.0.0.1:7000').searchParams;
    assert.deepEqual([...params.entries()], [['plugin_id', 'p'], ['workspace_ext_id', 'w'], ['ext_msg_id', 'm1']]);
    assert.equal(init.credentials, 'same-origin'); assert.equal(init.mode, 'same-origin'); assert.equal(init.redirect, 'error'); assert.equal(init.referrerPolicy, 'no-referrer');
  }
  calls[0]!.fail(); calls[1]!.answer(Buffer.from('<svg/>') as Uint8Array<ArrayBuffer>); calls[2]!.answer(png(20_000, 20_000)); calls[3]!.answer(png(1, 1, remoteImageLimits.imageBytes));
  while (calls.length < 6) await tick();
  calls[4]!.answer(); calls[5]!.answer(png(1, 1), 404); while (state(view) === 'loading') await tick();
  assert.equal(state(view), 'partial'); assert.notEqual(mounted(view), first);
  assert.equal(mounted(view)!.srcdoc.split(' src="data:image/png;base64,').length, 2); assert(named(node(view.host), 'em-html-banner-text')!.textContent.endsWith('mail_images_failed 5 6'));
  assert.equal(imageBudget.pixels, 200); press(view, 'em-html-images'); idle(); assert(!mounted(view)!.srcdoc.includes(' src="')); view.dispose();
});

test('hiding aborts loads and releases images, and showing again restores the choice', async () => {
  const calls = network(), view = new MailHTMLFrame(markup(6), blocked(6), owner); view.setActive(true); press(view, 'em-html-images'); await tick();
  view.setActive(false); assert(calls.every(c => c.init.signal!.aborted)); await tick(); await tick(); idle(); assert.equal(calls.length, 4); assert.equal(mounted(view), undefined);
  view.setActive(true); await tick(); assert.equal(calls.length, 8); view.dispose(); await tick(); await tick(); idle();
  view.setActive(true); assert.equal(node(view.host).children.length, 0); assert.equal(calls.length, 8);
});

test('declared type must match the bytes and undecodable bytes stay inert', async () => {
  const calls = network(), view = new MailHTMLFrame(markup(5), blocked(5), owner); view.setActive(true); press(view, 'em-html-images'); await tick();
  assert.equal(calls.length, remoteImageLimits.loads);
  calls[0]!.answer(png(20, 10), 200, 'image/gif');
  calls[1]!.answer(png(20, 10), 200, null);
  calls[2]!.answer(Buffer.from('<svg/>') as Uint8Array<ArrayBuffer>, 200, 'image/svg+xml');
  calls[3]!.answer(corruptPng(), 200, 'image/png');
  while (calls.length < 5) await tick();
  calls[4]!.answer(avif(30, 20), 200, 'image/avif; charset=binary');
  while (state(view) === 'loading') await tick();
  assert.equal(state(view), 'partial');
  const doc = mounted(view)!.srcdoc;
  assert.equal(doc.split(' src="data:image/').length, 2);
  assert(doc.includes('data:image/avif;base64,'));
  assert(!doc.includes('data:image/gif'));
  assert(named(node(view.host), 'em-html-banner-text')!.textContent.endsWith('mail_images_failed 4 5'));
  assert.equal(imageBudget.pixels, 600);
  press(view, 'em-html-images'); idle(); view.dispose();
});

test('oversized AVIF dimensions and claimed length are refused before decode', async () => {
  const calls = network(), view = new MailHTMLFrame(markup(2), blocked(2), owner); view.setActive(true); press(view, 'em-html-images'); await tick();
  const before = decodeCalls;
  calls[0]!.answer(avif(20_000, 20_000), 200, 'image/avif');
  calls[1]!.answer(png(20, 10), 200, 'image/png', String(remoteImageLimits.imageBytes + 1));
  while (state(view) === 'loading') await tick();
  assert.equal(state(view), 'failed');
  assert.equal(decodeCalls, before);
  assert(!mounted(view)!.srcdoc.includes(' src="'));
  press(view, 'em-html-images'); idle(); view.dispose();
});

test('markup is parsed through an inert template without a parent DOMParser', async () => {
  const view = new MailHTMLFrame(markup(1), blocked(1)); view.setActive(true); await tick();
  assert.equal(lastTemplateHTML, markup(1));
  assert(mounted(view));
  view.dispose();
});

const MiB = 1 << 20;
const opened = (images: BlockedImage[]): MailHTMLFrame => {
  const view = new MailHTMLFrame(images.map(b => '<img data-blocked-image-id="' + b.id + '">').join(''), images, owner);
  view.setActive(true); press(view, 'em-html-images'); return view;
};
const repeated = (n: number): BlockedImage[] => blocked(n).map(b => ({ ...b, original_url: 'https://cdn.example/same.png' }));
const shown = (view: MailHTMLFrame): number => mounted(view)!.srcdoc.split(' src="data:image/').length - 1;
const bannerText = (view: MailHTMLFrame): string => named(node(view.host), 'em-html-banner-text')!.textContent;
const settled = (view: MailHTMLFrame): Promise<void> => waitUntil('image loads settle', () => state(view) !== 'loading');

interface HeldDecode { settle(ok?: boolean): void }
function holdDecodes(t: TestContext): HeldDecode[] {
  const original = globalThis.createImageBitmap, held: HeldDecode[] = [];
  t.after(() => install({ createImageBitmap: original }));
  install({ createImageBitmap: async (blob: Blob) => {
    const { width, height } = rasterInfo(new Uint8Array(await blob.arrayBuffer()))!;
    return new Promise((resolve, reject) => { held.push({ settle: (ok = true) => { if (ok) resolve({ width, height, close: () => {} }); else reject(new TypeError('decode failed')); } }); });
  } });
  return held;
}

interface HeldBody { stream: ReadableStream<Uint8Array<ArrayBuffer>>; cancelled: boolean; push(bytes: Uint8Array<ArrayBuffer>): void; close(): void; fail(): void }
function heldBody(): HeldBody {
  let control!: ReadableStreamDefaultController<Uint8Array<ArrayBuffer>>;
  const held: HeldBody = {
    stream: new ReadableStream<Uint8Array<ArrayBuffer>>({ start: c => { control = c; }, cancel: () => { held.cancelled = true; } }), cancelled: false,
    push: bytes => control.enqueue(bytes), close: () => control.close(), fail: () => control.error(new TypeError('network')),
  };
  return held;
}

test('overlapping decodes share one pixel ceiling across frames and hold it until they settle', async t => {
  const calls = network(), decodes = holdDecodes(t), a = opened(blocked(2)), b = opened(blocked(2)), big = png(4000, 4000);
  await waitUntil('four requests', () => calls.length === 4);
  calls[0]!.answer(big); await waitUntil('first decode', () => decodes.length === 1);
  calls[2]!.answer(big); await waitUntil('second decode', () => decodes.length === 2);
  calls[1]!.answer(big); calls[3]!.answer(big); await waitUntil('refused images leave', () => imageBudget.loads === 2);
  const full = { loads: 2, bytes: 48, pixels: 32_000_000, placements: 2 };
  assert.equal(decodes.length, 2); assert.deepEqual(used(), full);
  a.dispose(); await tick(); assert.deepEqual(used(), full);
  decodes[0]!.settle(); await waitUntil('disposed decode releases', () => imageBudget.loads === 1);
  assert.deepEqual(used(), { loads: 1, bytes: 24, pixels: 16_000_000, placements: 1 });
  decodes[1]!.settle(); await settled(b); assert.equal(state(b), 'partial'); assert.equal(shown(b), 1);
  const c = opened(blocked(1)); await waitUntil('new request', () => calls.length === 5);
  calls[4]!.answer(big); await waitUntil('freed pixels are admitted again', () => decodes.length === 3);
  assert.equal(imageBudget.pixels, 32_000_000); decodes[2]!.settle(); await settled(c); assert.equal(state(c), 'shown');
  a.dispose(); b.dispose(); assert.equal(imageBudget.pixels, 16_000_000); c.dispose(); idle();
});

test('held bodies share one byte ceiling across frames and hiding frees their share', async () => {
  const calls = network(), a = opened(blocked(2)), b = opened(blocked(2)), bodies = [heldBody(), heldBody(), heldBody(), heldBody()];
  await waitUntil('four requests', () => calls.length === 4);
  const full = png(10, 10, remoteImageLimits.imageBytes - 24);
  for (const [i, body] of bodies.entries()) calls[i]!.answer(body.stream, 200, 'image/png');
  for (const body of bodies.slice(0, 3)) body.push(full.slice());
  await waitUntil('three full bodies', () => imageBudget.bytes === 15 * MiB);
  bodies[3]!.push(full.slice(0, MiB)); await waitUntil('the ceiling', () => imageBudget.bytes === remoteImageLimits.totalBytes);
  assert.equal(imageBudget.loads, 4);
  bodies[3]!.push(new Uint8Array(1)); await waitUntil('one byte more is refused', () => imageBudget.loads === 3);
  assert.equal(bodies[3]!.cancelled, true); assert.equal(imageBudget.bytes, 15 * MiB);
  a.setActive(false); await waitUntil('hidden bodies release', () => imageBudget.loads === 1);
  assert.deepEqual(bodies.map(body => body.cancelled), [true, true, false, true]); assert.equal(imageBudget.bytes, 5 * MiB);
  const c = opened(blocked(1)); await waitUntil('new request', () => calls.length === 5);
  calls[4]!.answer(full, 200, 'image/png'); await settled(c); assert.equal(state(c), 'shown'); assert.equal(imageBudget.bytes, 10 * MiB);
  bodies[2]!.close(); await settled(b); assert.equal(state(b), 'partial'); assert.equal(shown(b), 1); assert.equal(imageBudget.bytes, 10 * MiB);
  a.dispose(); b.dispose(); c.dispose(); idle();
});

test('stopping releases a finished image that still waits for a held sibling', async () => {
  const stops: ((view: MailHTMLFrame) => void)[] = [view => view.setActive(false), view => view.dispose(), view => press(view, 'em-html-images')];
  for (const stop of stops) {
    const calls = network(), view = opened(blocked(2)); await waitUntil('two requests', () => calls.length === 2);
    calls[0]!.answer(); await waitUntil('the first image finishes', () => imageBudget.loads === 1);
    assert.deepEqual(used(), { loads: 1, bytes: 24, pixels: 200, placements: 2 }); assert.equal(state(view), 'loading');
    stop(view); assert.deepEqual(used(), { loads: 1, bytes: 0, pixels: 0, placements: 1 });
    await waitUntil('the held sibling stops', () => imageBudget.loads === 0); idle(); view.dispose(); view.dispose(); idle();
  }
});

test('a stale decode neither fills nor charges the run that replaced it', async t => {
  const calls = network(), decodes = holdDecodes(t), view = opened(blocked(1)); await waitUntil('request', () => calls.length === 1);
  calls[0]!.answer(); await waitUntil('decode', () => decodes.length === 1);
  view.setActive(false); view.setActive(true); await waitUntil('second request', () => calls.length === 2);
  calls[1]!.answer(png(30, 10)); await waitUntil('second decode', () => decodes.length === 2);
  assert.deepEqual(used(), { loads: 2, bytes: 48, pixels: 500, placements: 2 });
  decodes[0]!.settle(); await waitUntil('the stale decode releases', () => imageBudget.loads === 1);
  assert.deepEqual(used(), { loads: 1, bytes: 24, pixels: 300, placements: 1 }); assert.equal(state(view), 'loading'); assert.equal(shown(view), 0);
  decodes[1]!.settle(); await settled(view); assert.equal(shown(view), 1); assert.deepEqual(used(), { loads: 0, bytes: 24, pixels: 300, placements: 1 });
  view.dispose(); idle();
});

test('every failure returns its whole share once', async t => {
  const encode = globalThis.btoa; t.after(() => install({ btoa: encode }));
  const failures: [string, (call: Held) => void | Promise<void>][] = [
    ['network', call => call.fail()],
    ['body', async call => { const body = heldBody(); call.answer(body.stream, 200, 'image/png'); body.push(png(20, 10)); await waitUntil('first chunk', () => imageBudget.bytes === 24); body.fail(); }],
    ['decode', call => call.answer(corruptPng())],
    ['conversion', call => { install({ btoa: () => { throw new Error('conversion failed'); } }); call.answer(); }],
  ];
  for (const [name, fail] of failures) {
    const calls = network(), view = opened(blocked(1)); await waitUntil('request', () => calls.length === 1);
    await fail(calls[0]!); await settled(view); assert.equal(state(view), 'failed', name); assert.equal(shown(view), 0, name); idle();
    view.setActive(false); view.dispose(); idle();
  }
});

test('a repeated URL is fetched once and every placement pays for its copy', async () => {
  const cases: [string, Uint8Array<ArrayBuffer>, number, number][] = [
    ['pixels', png(4000, 2000), 10, 4], ['bytes', png(10, 10, 3 * MiB - 24), 10, 5], ['placements', png(1, 1), remoteImageLimits.placements + 10, remoteImageLimits.placements],
  ];
  for (const [name, image, total, fit] of cases) {
    const calls = network(), view = opened(repeated(total)), { width, height } = rasterInfo(image)!; await waitUntil('request', () => calls.length === 1);
    calls[0]!.answer(image); await settled(view);
    assert.equal(calls.length, 1, name); assert.equal(shown(view), fit, name); assert.equal(state(view), 'partial', name); assert(bannerText(view).endsWith('mail_images_failed ' + (total - fit) + ' ' + total), name);
    assert.deepEqual(used(), { loads: 0, bytes: fit * image.length, pixels: fit * width * height, placements: fit }, name);
    press(view, 'em-html-images'); idle(); view.dispose(); idle();
  }
});

test('repeats never displace a distinct image of the same message', async () => {
  const other = { id: 'other', original_url: 'https://cdn.example/other.png' }, calls = network(), view = opened([...repeated(10), other]);
  await waitUntil('two requests', () => calls.length === 2);
  calls[0]!.answer(png(4000, 2000)); await waitUntil('the repeated image finishes', () => imageBudget.loads === 1);
  calls[1]!.answer(png(2000, 4000)); await settled(view);
  assert.equal(shown(view), 4); assert.match(mounted(view)!.srcdoc, / src="data:image\/png;base64,[^"]+" data-blocked-image-id="other"/);
  view.dispose(); idle();
});

const shaA = 'a'.repeat(64), shaB = 'b'.repeat(64), shaC = 'c'.repeat(64);
const cidAtt = (content_id: string, sha256: string, extra: Partial<Attachment> = {}): Attachment => ({ ext_ref: '', filename: 'i.png', mime: 'image/png', size_bytes: 24, content_id, sha256, ...extra });
const cidOptions = (attachments: Attachment[]): MailFrameOptions => ({ ...owner, attachments });
const cidMarkup = (...tokens: string[]): string => tokens.map(t => '<img src="cid:' + t + '" alt="">').join('');
const cidFrame = (html: string, attachments: Attachment[], blockedImages: BlockedImage[] = [], options: MailFrameOptions = cidOptions(attachments)): MailHTMLFrame => new MailHTMLFrame(html, blockedImages, options);
const datas = (doc: string): string[] => [...doc.matchAll(/data:image\/png;base64,[^"]+/g)].map(m => m[0]!);

test('CID index is exact-first and first-wins, with unambiguous case fallback only', () => {
  const clash = buildCIDIndex([cidAtt('Logo', shaA), cidAtt('LOGO', shaB)]);
  assert.equal(resolveCID(clash, 'Logo'), shaA); assert.equal(resolveCID(clash, 'LOGO'), shaB); assert.equal(resolveCID(clash, 'logo'), '');
  const same = buildCIDIndex([cidAtt('Logo', shaA), cidAtt('LOGO', shaA), cidAtt('logo', shaA)]);
  assert.equal(resolveCID(same, 'logo'), shaA); assert.equal(resolveCID(same, 'LOGO'), shaA); assert.equal(same.distinctRasterBlobs, 1);
  const dup = buildCIDIndex([cidAtt('Logo', shaA), cidAtt('Logo', shaB)]);
  assert.equal(resolveCID(dup, 'Logo'), shaA); assert.equal(resolveCID(dup, 'logo'), shaA); assert.equal(resolveCID(dup, 'LOGO'), shaA);
  const mixed = buildCIDIndex([
    cidAtt('<cid:Logo@Example.com>', shaA), cidAtt('ext@x', shaB, { external_link: true }), cidAtt('badsha@x', 'not-a-sha'),
    cidAtt('svg@x', shaC, { mime: 'image/svg+xml' }), cidAtt('', shaB), cidAtt('upper@x', shaB.toUpperCase(), { mime: 'IMAGE/PNG' }),
  ]);
  assert.equal(resolveCID(mixed, 'Logo@Example.com'), shaA); assert.equal(resolveCID(mixed, 'logo@example.com'), shaA);
  assert.equal(resolveCID(mixed, 'ext@x'), ''); assert.equal(resolveCID(mixed, 'badsha@x'), ''); assert.equal(resolveCID(mixed, 'svg@x'), '');
  assert.equal(resolveCID(mixed, 'UPPER@X'), shaB); assert.equal(mixed.distinctRasterBlobs, 2);
  assert.equal(normalizeCIDToken(' <CID:Logo@x> '), 'Logo@x'); assert.equal(normalizeCIDToken('logo x'), '');
  assert.equal(normalizeCIDToken('a'.repeat(257)), ''); assert.equal(normalizeCIDToken(undefined), '');
});

test('CID resolution percent-decodes once and keeps malformed percents literal', () => {
  assert.equal(decodeCIDToken('logo%40example.com'), 'logo@example.com'); assert.equal(decodeCIDToken('%41%42'), 'AB');
  assert.equal(decodeCIDToken('a%2540b'), 'a%40b'); assert.equal(decodeCIDToken('100%logo'), '100%logo'); assert.equal(decodeCIDToken('a%2'), 'a%2');
  assert.equal(decodeCIDToken('a%zzb'), 'a%zzb'); assert.equal(decodeCIDToken('a%40b%c'), 'a@b%c'); assert.equal(decodeCIDToken('a%FFb'), 'a%FFb');
  const index = buildCIDIndex([cidAtt('logo@example.com', shaA), cidAtt('a%b@x', shaB), cidAtt('a%40b', shaC)]);
  assert.equal(resolveCID(index, 'logo%40example.com'), shaA); assert.equal(resolveCID(index, 'a%b@x'), shaB);
  assert.equal(resolveCID(index, 'a%2540b'), shaC); assert.equal(resolveCID(index, 'a@b'), '');
});

test('archive blob and remote proxy URLs carry only encoded owner params and a validated id', () => {
  const special = { plugin: 'p&admin=1', workspace: 'w w', ext_msg_id: 'm?x=1' };
  const parsed = new URL(archiveBlobURL(special, shaA.toUpperCase()), 'http://127.0.0.1:7000');
  assert.equal(parsed.pathname, '/api/ext/chat/mail/archive/blobs/' + shaA);
  assert.deepEqual([...parsed.searchParams.entries()], [['plugin_id', 'p&admin=1'], ['workspace_ext_id', 'w w'], ['ext_msg_id', 'm?x=1']]);
  for (const bad of ['', 'abc', shaA + 'g', '../blobs/' + shaA, shaA.slice(1)]) assert.equal(archiveBlobURL(owner, bad), '', bad);
  assert.equal(archiveBlobURL(undefined, shaA), ''); assert.equal(archiveBlobURL({ plugin: 'p', workspace: 'w', ext_msg_id: ' ' }, shaA), '');
  const proxy = new URL(remoteImageProxyURL(special, 'img-1'), 'http://127.0.0.1:7000');
  assert.equal(proxy.pathname, '/api/ext/chat/mail/archive/remote-images/img-1');
  assert.deepEqual([...proxy.searchParams.keys()], ['plugin_id', 'workspace_ext_id', 'ext_msg_id']);
});

test('inline CID images load automatically on activation from the owned blob only', async () => {
  const calls = network(), view = cidFrame(cidMarkup('logo@example.com', 'missing@example.com'), [cidAtt('logo@example.com', shaA)]);
  assert.equal(calls.length, 0); assert.equal(mounted(view), undefined);
  view.setActive(true); await waitUntil('cid blob request', () => calls.length === 1);
  const call = calls[0]!, parsed = new URL(call.url, 'http://127.0.0.1:7000');
  assert.equal(parsed.pathname, '/api/ext/chat/mail/archive/blobs/' + shaA);
  assert.deepEqual([...parsed.searchParams.entries()], [['plugin_id', 'p'], ['workspace_ext_id', 'w'], ['ext_msg_id', 'm1']]);
  assert(!call.url.includes('logo') && !call.url.includes('cid:') && !call.url.includes('cdn.example'));
  assert.equal(call.init.mode, 'same-origin'); assert.equal(call.init.credentials, 'same-origin'); assert.equal(call.init.redirect, 'error');
  call.answer(png(20, 10)); await waitUntil('cid image placed', () => shown(view) === 1);
  const doc = mounted(view)!.srcdoc;
  assert(doc.includes('src="cid:missing@example.com"')); assert(!doc.includes('/api/ext/chat/') && !doc.includes(shaA));
  assert.equal(mounted(view)!.getAttribute('sandbox'), 'allow-popups allow-popups-to-escape-sandbox');
  assert(doc.includes("content=\"default-src 'none'; style-src 'unsafe-inline'; img-src blob: data:\""));
  assert.deepEqual(used(), { loads: 0, bytes: 24, pixels: 200, placements: 1 });
  view.dispose(); idle();
});

test('unknown, non-raster, external-link and non-owned CIDs stay inert without fetching', async () => {
  const owned = cidOptions([cidAtt('logo@x', shaA)]);
  const cases: [string, MailFrameOptions][] = [
    ['unknown', owned],
    ['svg mime', cidOptions([cidAtt('logo@x', shaA, { mime: 'image/svg+xml' })])],
    ['plain mime', cidOptions([cidAtt('logo@x', shaA, { mime: 'text/plain' })])],
    ['external link', cidOptions([cidAtt('logo@x', shaA, { external_link: true, url: 'https://cdn.example/i.png' })])],
    ['bad sha', cidOptions([cidAtt('logo@x', 'nope')])],
    ['no owner', { attachments: [cidAtt('logo@x', shaA)] }],
    ['blank owner', { plugin: '', workspace: 'w', ext_msg_id: 'm1', attachments: [cidAtt('logo@x', shaA)] }],
  ];
  for (const [name, options] of cases) {
    const calls = network(), view = cidFrame(cidMarkup(name === 'unknown' ? 'nope@x' : 'logo@x'), [], [], options);
    view.setActive(true); await tick();
    assert.equal(calls.length, 0, name); assert.equal(shown(view), 0, name); assert(mounted(view)!.srcdoc.includes('src="cid:'), name);
    view.dispose(); idle();
  }
});

test('SVG inline payloads stay inert even when the archive serves them', async () => {
  const calls = network(), svg = Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" onload="x"/>');
  const view = cidFrame(cidMarkup('declared@x', 'sniffed@x'), [cidAtt('declared@x', shaA), cidAtt('sniffed@x', shaB)]);
  view.setActive(true); await waitUntil('two blob requests', () => calls.length === 2);
  calls[0]!.answer(svg, 200, 'image/svg+xml'); calls[1]!.answer(svg, 200, 'image/png');
  await waitUntil('svg loads rejected', () => used().loads === 0 && used().placements === 0);
  assert.equal(shown(view), 0);
  const doc = mounted(view)!.srcdoc;
  assert(doc.includes('cid:declared@x') && doc.includes('cid:sniffed@x') && !doc.includes('<svg'));
  view.dispose(); idle();
});

test('mixed inline and remote images toggle independently, and remote fetches carry only the image id', async () => {
  const calls = network();
  const view = cidFrame(cidMarkup('logo@x') + markup(1), [cidAtt('logo@x', shaA)], [{ id: 'img-1', original_url: 'https://cdn.example/secret.png?sig=SECRET' }]);
  view.setActive(true); await waitUntil('cid blob request', () => calls.length === 1);
  assert(new URL(calls[0]!.url, 'http://127.0.0.1:7000').pathname.startsWith('/api/ext/chat/mail/archive/blobs/'));
  calls[0]!.answer(png(20, 10)); await waitUntil('cid placed', () => shown(view) === 1);
  const cidData = datas(mounted(view)!.srcdoc)[0]!;
  press(view, 'em-html-images'); await waitUntil('remote proxy request', () => calls.length === 2);
  const remote = calls[1]!, parsed = new URL(remote.url, 'http://127.0.0.1:7000');
  assert.equal(parsed.pathname, '/api/ext/chat/mail/archive/remote-images/img-1');
  assert.deepEqual([...parsed.searchParams.entries()], [['plugin_id', 'p'], ['workspace_ext_id', 'w'], ['ext_msg_id', 'm1']]);
  assert(!remote.url.includes('SECRET') && !remote.url.includes('cdn.example')); assert.equal(remote.init.body, undefined); assert.equal(remote.init.headers, undefined);
  remote.answer(png(30, 10)); await waitUntil('remote placed', () => shown(view) === 2);
  const remoteData = datas(mounted(view)!.srcdoc).find(d => d !== cidData)!;
  press(view, 'em-html-images');
  assert.equal(shown(view), 1); assert(mounted(view)!.srcdoc.includes(cidData) && !mounted(view)!.srcdoc.includes(remoteData));
  assert.deepEqual(used(), { loads: 0, bytes: 24, pixels: 200, placements: 1 });
  press(view, 'em-html-images'); await waitUntil('remote refetch', () => calls.length === 3);
  assert.equal(calls.filter(c => c.url.startsWith('/api/ext/chat/mail/archive/blobs/')).length, 1);
  assert(new URL(calls[2]!.url, 'http://127.0.0.1:7000').pathname.startsWith('/api/ext/chat/mail/archive/remote-images/'));
  calls[2]!.answer(png(30, 10)); await waitUntil('remote placed again', () => shown(view) === 2);
  view.dispose(); idle();
});

test('repeated inline placements and same-SHA aliases fetch once and each placement pays', async () => {
  const calls = network(), view = cidFrame(cidMarkup('one@x', 'two@x', 'one@x'), [cidAtt('one@x', shaA), cidAtt('two@x', shaA)]);
  view.setActive(true); await waitUntil('one blob request', () => calls.length === 1);
  calls[0]!.answer(png(20, 10)); await waitUntil('all placements placed', () => shown(view) === 3);
  assert.equal(calls.length, 1); assert.deepEqual(used(), { loads: 0, bytes: 72, pixels: 600, placements: 3 });
  view.dispose(); idle();
});

test('repeated inline placements stop at the shared pixel ceiling', async () => {
  const calls = network(), view = cidFrame(cidMarkup(...Array.from({ length: 10 }, () => 'logo@x')), [cidAtt('logo@x', shaA)]);
  view.setActive(true); await waitUntil('one blob request', () => calls.length === 1);
  calls[0]!.answer(png(4000, 2000)); await waitUntil('placements reach the ceiling', () => shown(view) === 4);
  assert.equal(calls.length, 1); assert.deepEqual(used(), { loads: 0, bytes: 96, pixels: remoteImageLimits.totalPixels, placements: 4 });
  view.dispose(); idle();
});

test('inline and remote images draw on the same document-wide pixel budget', async () => {
  const calls = network(), a = cidFrame(cidMarkup('big@x'), [cidAtt('big@x', shaA)]);
  a.setActive(true); await waitUntil('cid request', () => calls.length === 1);
  calls[0]!.answer(png(4000, 4000)); await waitUntil('cid placed', () => shown(a) === 1);
  const b = opened(blocked(2)); await waitUntil('remote requests', () => calls.length === 3);
  calls[1]!.answer(png(4000, 4000)); await waitUntil('shared pixel ceiling', () => imageBudget.pixels === remoteImageLimits.totalPixels);
  calls[2]!.answer(png(4000, 4000)); await settled(b);
  assert.equal(state(b), 'partial'); assert.equal(shown(b), 1);
  a.dispose(); b.dispose(); idle();
});

test('a stale inline decode neither fills nor charges the CID run that replaced it', async t => {
  const calls = network(), decodes = holdDecodes(t), view = cidFrame(cidMarkup('logo@x'), [cidAtt('logo@x', shaA)]);
  view.setActive(true); await waitUntil('cid request', () => calls.length === 1);
  calls[0]!.answer(png(20, 10)); await waitUntil('cid decode held', () => decodes.length === 1);
  view.setActive(false); view.setActive(true); await waitUntil('replacement cid request', () => calls.length === 2);
  calls[1]!.answer(png(30, 10)); await waitUntil('replacement decode held', () => decodes.length === 2);
  decodes[0]!.settle(); await waitUntil('stale cid decode releases', () => used().loads === 1);
  assert.deepEqual(used(), { loads: 1, bytes: 24, pixels: 300, placements: 1 }); assert.equal(shown(view), 0);
  decodes[1]!.settle(); await waitUntil('replacement cid placed', () => shown(view) === 1);
  assert.deepEqual(used(), { loads: 0, bytes: 24, pixels: 300, placements: 1 });
  view.dispose(); idle();
});

test('disposing during an inline load aborts it and a late decode places nothing', async t => {
  const calls = network(), decodes = holdDecodes(t), view = cidFrame(cidMarkup('logo@x'), [cidAtt('logo@x', shaA)]);
  view.setActive(true); await waitUntil('cid request', () => calls.length === 1);
  calls[0]!.answer(png(20, 10)); await waitUntil('cid decode held', () => decodes.length === 1);
  view.dispose(); assert.equal(node(view.host).children.length, 0);
  decodes[0]!.settle(); await waitUntil('disposed cid load releases', () => used().loads === 0); idle();
  view.setActive(true); assert.equal(calls.length, 1); assert.equal(node(view.host).children.length, 0);
});
