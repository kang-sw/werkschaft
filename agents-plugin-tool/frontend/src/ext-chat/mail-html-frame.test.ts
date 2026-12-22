import { test } from 'node:test';
import assert from 'node:assert/strict';
import { MailHTMLFrame, authoredColors, declaredRasterMime, imageBudget, mailFrameDocument, mailSizer, rasterInfo, remoteImageLimits, remoteImageURL } from './mail-html-frame.ts';
import type { BlockedImage } from './mail-html-frame.ts';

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
const idle = (): void => assert.deepEqual([imageBudget.loads, imageBudget.bytes, imageBudget.pixels], [0, 0, 0]);
const mounted = (view: MailHTMLFrame): Node | undefined => named(node(view.host), 'em-html-frame');
const press = (view: MailHTMLFrame, name: string): void => named(node(view.host), name)!.onclick!();
const state = (view: MailHTMLFrame): string | undefined => named(node(view.host), 'em-html-banner')!.dataset.state;

test('remote image URLs accept only external http(s) hosts', () => {
  const origin = 'https://desk.example';
  assert.equal(remoteImageURL('https://cdn.example/a.png#x', origin), 'https://cdn.example/a.png');
  assert.equal(remoteImageURL('//cdn.example/a.png', origin), 'https://cdn.example/a.png');
  for (const raw of ['', 'a.png', '/a.png', 'javascript:alert(1)', 'data:image/png;base64,AA', 'file:///etc/passwd', 'blob:https://x/1', 'https://u:p@cdn.example/a', 'https://desk.example/api', 'http://localhost:7000/', 'http://a.localhost/', 'http://127.0.0.1/', 'http://127.1/', 'http://2130706433/', 'http://0.0.0.0/', 'http://[::1]/', 'http://[::ffff:127.0.0.1]/', 'http://localhost./'])
    assert.equal(remoteImageURL(raw, origin), '', raw);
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
  const calls = network(), view = new MailHTMLFrame(markup(2), blocked(2));
  press(view, 'em-html-images'); assert.equal(calls.length, 0); assert.equal(mounted(view), undefined);
  view.setActive(true); await tick(); assert.equal(calls.length, 0);
  const frame = mounted(view)!; assert.equal(frame.getAttribute('sandbox'), 'allow-popups allow-popups-to-escape-sandbox'); assert(!frame.srcdoc.includes(' src="'));
  assert.equal(named(node(new MailHTMLFrame('<p>x</p>', []).host), 'em-html-banner')!.hidden, true); view.dispose();
});

test('opt-in loads without credentials, bounds concurrency and keeps failures inert', async () => {
  const calls = network(), view = new MailHTMLFrame(markup(6), blocked(6)); view.setActive(true); const first = mounted(view);
  press(view, 'em-html-images'); await tick(); assert.equal(calls.length, remoteImageLimits.loads); assert.equal(state(view), 'loading');
  for (const { init } of calls) { assert.equal(init.credentials, 'omit'); assert.equal(init.mode, 'cors'); assert.equal(init.redirect, 'error'); assert.equal(init.referrerPolicy, 'no-referrer'); }
  calls[0]!.fail(); calls[1]!.answer(Buffer.from('<svg/>') as Uint8Array<ArrayBuffer>); calls[2]!.answer(png(20_000, 20_000)); calls[3]!.answer(png(1, 1, remoteImageLimits.imageBytes));
  while (calls.length < 6) await tick();
  calls[4]!.answer(); calls[5]!.answer(png(1, 1), 404); while (state(view) === 'loading') await tick();
  assert.equal(state(view), 'partial'); assert.notEqual(mounted(view), first);
  assert.equal(mounted(view)!.srcdoc.split(' src="data:image/png;base64,').length, 2); assert(named(node(view.host), 'em-html-banner-text')!.textContent.endsWith('mail_images_failed 5 6'));
  assert.equal(imageBudget.pixels, 200); press(view, 'em-html-images'); idle(); assert(!mounted(view)!.srcdoc.includes(' src="')); view.dispose();
});

test('hiding aborts loads and releases images, and showing again restores the choice', async () => {
  const calls = network(), view = new MailHTMLFrame(markup(6), blocked(6)); view.setActive(true); press(view, 'em-html-images'); await tick();
  view.setActive(false); assert(calls.every(c => c.init.signal!.aborted)); await tick(); await tick(); idle(); assert.equal(calls.length, 4); assert.equal(mounted(view), undefined);
  view.setActive(true); await tick(); assert.equal(calls.length, 8); view.dispose(); await tick(); await tick(); idle();
  view.setActive(true); assert.equal(node(view.host).children.length, 0); assert.equal(calls.length, 8);
});

test('declared type must match the bytes and undecodable bytes stay inert', async () => {
  const calls = network(), view = new MailHTMLFrame(markup(5), blocked(5)); view.setActive(true); press(view, 'em-html-images'); await tick();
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
  const calls = network(), view = new MailHTMLFrame(markup(2), blocked(2)); view.setActive(true); press(view, 'em-html-images'); await tick();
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
