import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createCaptureCommandGuard, uploadStudioCapture, studioChatAvailable, showCapturePreview } from './capture-controller.ts';
import { STUDIO_PREVIEW_MAX_AGE_MS } from './preview.ts';
const result = { blob: new Blob(['raw PNG'], { type: 'image/png' }), width: 1024, height: 1024, hideProps: true, focusSource: 'raycast' as const };
test('guard validates freshness, malformed commands, defaults and capture ID dedupe before async work', () => {
  const guard = createCaptureCommandGuard(), now = 1000000;
  const raw = (extra: object = {}) => JSON.stringify({ capture_id: 'valid_1', issued_ms: now, ...extra });
  for (const invalid of ['{', 'null', '[]', raw({ capture_id: '' }), raw({ capture_id: 'a/b' }), raw({ capture_id: 'a'.repeat(65) }), raw({ issued_ms: '1' }), raw({ hide_props: 'true' }), raw({ issued_ms: now - STUDIO_PREVIEW_MAX_AGE_MS - 1 }), raw({ issued_ms: now + STUDIO_PREVIEW_MAX_AGE_MS + 1 })]) assert.equal(guard(invalid, now), undefined);
  assert.deepEqual(guard(raw(), now), { captureId: 'valid_1', hideProps: false });
  assert.equal(guard(raw({ hide_props: true }), now), undefined);
  assert.deepEqual(guard(raw({ capture_id: 'second', hide_props: true }), now), { captureId: 'second', hideProps: true });
  assert.ok(guard(raw({ issued_ms: now + STUDIO_PREVIEW_MAX_AGE_MS + 1 }), now + STUDIO_PREVIEW_MAX_AGE_MS + 1));
});
test('upload sends exact raw PNG query contract and manual upload omits capture_id', async t => {
  const metadata = { captured: true, filename: '0123456789abcdef-1.png', attachment_url: '/attachment' };
  const requests: { url: string; init: RequestInit }[] = [];
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => { requests.push({ url, init }); return { ok: true, json: async () => metadata }; });
  assert.deepEqual(await uploadStudioCapture(result, 'pack & id', 'id:reply', 'capture_1'), metadata);
  await uploadStudioCapture(result, 'pack & id', 'id:reply');
  for (const [index, request] of requests.entries()) {
    const url = new URL(request.url, 'https://studio.test');
    assert.equal(url.pathname, '/api/companion/studio/capture');
    assert.deepEqual(Object.fromEntries(url.searchParams), { pack_id: 'pack & id', reply_id: 'id:reply', hide_props: 'true', focus_source: 'raycast', ...(index === 0 ? { capture_id: 'capture_1' } : {}) });
    assert.deepEqual(request.init, { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'image/png' }, body: result.blob });
  }
});
test('upload rejects HTTP failures and malformed server metadata', async t => {
  t.mock.method(globalThis, 'fetch', async () => ({ ok: false, status: 409 }));
  await assert.rejects(uploadStudioCapture(result, 'p', 'r'), { status: 409 });
  t.mock.restoreAll();
  t.mock.method(globalThis, 'fetch', async () => ({ ok: true, json: async () => ({ captured: true, filename: '../bad.png' }) }));
  await assert.rejects(uploadStudioCapture(result, 'p', 'r'));
});
class Element extends EventTarget {
  tag: string; children: Element[] = []; id = ''; className = ''; textContent = ''; type = ''; src = ''; href = ''; download = ''; alt = ''; width = 0; height = 0; removed = false; opened = false;
  constructor(tag: string) { super(); this.tag = tag; }
  append(...elements: Element[]) { this.children.push(...elements); }
  setAttribute() {}
  showModal() { this.opened = true; }
  close() { this.dispatchEvent(new Event('close')); }
  remove() { this.removed = true; }
}
test('preview opens dialog with PNG download and revokes its URL once on close, cancel or dispose', t => {
  const revoked: string[] = [];
  t.mock.method(URL, 'createObjectURL', (blob: Blob) => { assert.equal(blob, result.blob); return 'blob:capture'; });
  t.mock.method(URL, 'revokeObjectURL', (url: string) => revoked.push(url));
  for (const action of ['close', 'cancel', 'dispose']) {
    const body = new Element('body');
    const doc = { body, createElement: (tag: string) => new Element(tag) } as unknown as Document;
    const preview = showCapturePreview({ ...result, hideProps: action !== 'dispose' }, doc);
    const dialog = body.children[0]!;
    assert.equal(dialog.opened, true);
    const image = dialog.children.find(child => child.tag === 'img')!;
    const link = dialog.children.find(child => child.tag === 'a')!;
    assert.equal(image.src, 'blob:capture'); assert.equal(image.width, 1024);
    assert.equal(link.href, image.src); assert.equal(link.download, action === 'dispose' ? 'studio-4-view.png' : 'studio-4-view-no-props.png');
    if (action === 'close') dialog.children[0]!.children[1]!.dispatchEvent(new Event('click'));
    else if (action === 'cancel') dialog.dispatchEvent(new Event('cancel'));
    else preview.dispose();
    preview.dispose(); assert.equal(dialog.removed, true);
  }
  assert.deepEqual(revoked, ['blob:capture', 'blob:capture', 'blob:capture']);
});
test('chat requires live same-origin frame, composer, reply and expanded running UI', t => {
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'location');
  Object.defineProperty(globalThis, 'location', { configurable: true, value: { origin: 'https://studio.test' } });
  t.after(() => { if (previous) Object.defineProperty(globalThis, 'location', previous); else Reflect.deleteProperty(globalThis, 'location'); });
  let status = 'running', collapsed = false, composer = true;
  const frame = { hidden: false, src: 'https://studio.test/chat', contentWindow: {}, getAttribute: () => frame.src, contentDocument: { getElementById: () => composer ? {} : null } };
  const doc = { getElementById: (id: string) => id === 'studioChat' ? frame : id === 'studioAgentStatus' ? { dataset: { state: status } } : { classList: { contains: () => collapsed } } } as unknown as Document;
  assert.equal(studioChatAvailable(doc, 'reply'), frame);
  assert.equal(studioChatAvailable(doc, ''), undefined);
  for (const state of ['connecting', 'fork', 'stopped', 'closed', 'handed-off']) { status = state; assert.equal(studioChatAvailable(doc, 'reply'), undefined); }
  status = 'running'; collapsed = true; assert.equal(studioChatAvailable(doc, 'reply'), undefined);
  collapsed = false; composer = false; assert.equal(studioChatAvailable(doc, 'reply'), undefined);
  composer = true; frame.hidden = true; assert.equal(studioChatAvailable(doc, 'reply'), undefined);
  frame.hidden = false; frame.src = 'https://other.test/chat'; assert.equal(studioChatAvailable(doc, 'reply'), undefined);
});
