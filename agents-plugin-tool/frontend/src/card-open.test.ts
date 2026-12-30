import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createCardOpen, parseCardOpen, HELD_LIMIT, SEEN_LIMIT } from './card-open.ts';

// page is a session page: its card APIs record each call.
function page(mounted = true) {
  const calls: unknown[][] = [];
  const state = { mounted, fail: '' };
  const cards = createCardOpen(() => ({
    WsCards: { bound: () => state.mounted },
    WsPreview: { open: (path, options) => {
      if (path === state.fail) throw new Error('cannot open');
      calls.push(['preview', path, options]);
      return null;
    } },
    WsFiles: { open: (location, options) => { calls.push(['explorer', location, options]); return null; } },
  }));
  return { ...cards, calls, state, paths: () => calls.map((call) => call[1]) };
}
const preview = (id: string, path = `${id}.txt`, more = {}) => ({ request_id: id, kind: 'preview', path, focus: true, ...more });

test('a preview opens as a kept, quiet card with its line and focus', () => {
  const p = page();
  p.receive('s', preview('1', 'sub/a.txt', { line: 7, focus: false }), false);
  p.receive('s', preview('2', 'b.txt'), false);
  assert.deepEqual(p.calls, [
    ['preview', 'sub/a.txt', { keep: true, quiet: true, show: false, line: 7 }],
    ['preview', 'b.txt', { keep: true, quiet: true, show: true }],
  ]);
});

test('an explorer reuses the card at its folder; an empty dir is the session root', () => {
  const p = page();
  p.receive('s', { request_id: '1', kind: 'explorer', dir: '', focus: true }, false);
  p.receive('s', { request_id: '2', kind: 'explorer', dir: 'sub/deep', focus: false }, false);
  assert.deepEqual(p.calls, [
    ['explorer', { dir: '' }, { reuse: true, show: true }],
    ['explorer', { dir: 'sub/deep' }, { reuse: true, show: false }],
  ]);
});

test('a request ID counts once, in a bounded memory', () => {
  const p = page();
  p.receive('s', preview('1'), false);
  p.receive('s', preview('1'), false);
  assert.equal(p.calls.length, 1);
  for (let n = 2; n <= SEEN_LIMIT; n++) p.receive('s', preview(String(n)), false);
  p.receive('s', preview('1'), false);
  assert.equal(p.calls.length, SEEN_LIMIT, 'the first ID is still remembered at the limit');
  p.receive('s', preview('new'), false);
  p.receive('s', preview('1'), false);
  assert.equal(p.calls.length, SEEN_LIMIT + 2, 'the oldest ID is forgotten past the limit');
});

test('requests wait for the card framework and then open once, in order', () => {
  const p = page(false);
  p.receive('s', preview('1'), false);
  p.receive('s', preview('2'), false);
  p.receive('s', preview('1'), false);
  p.flush('s', false);
  assert.deepEqual(p.calls, []);
  p.state.mounted = true;
  p.flush('s', false);
  p.flush('s', false);
  assert.deepEqual(p.paths(), ['1.txt', '2.txt']);
});

test('a waiting request opens only in its own session', () => {
  const p = page(false);
  p.receive('a', preview('1'), false);
  p.state.mounted = true;
  p.receive('b', preview('2'), false);
  assert.deepEqual(p.paths(), ['2.txt']);
  p.flush('a', false);
  assert.deepEqual(p.paths(), ['2.txt', '1.txt']);
});

test('nothing opens while the page waits to reload for new assets', () => {
  const p = page();
  p.receive('s', preview('1'), true);
  p.flush('s', true);
  assert.deepEqual(p.calls, []);
  p.flush('s', false);
  assert.deepEqual(p.paths(), ['1.txt']);
});

test('the waiting list is bounded and keeps the newest', () => {
  const p = page(false);
  for (let n = 0; n <= HELD_LIMIT; n++) p.receive('s', preview(String(n)), false);
  p.state.mounted = true;
  p.flush('s', false);
  assert.equal(p.calls.length, HELD_LIMIT);
  assert.equal(p.paths()[0], '1.txt');
});

test('a card that fails to open does not stop the next one', (t) => {
  const log = t.mock.method(console, 'error', () => {});
  const p = page(false);
  p.state.fail = 'bad.txt';
  p.receive('s', preview('1', 'bad.txt'), false);
  p.receive('s', preview('2'), false);
  p.state.mounted = true;
  p.flush('s', false);
  assert.deepEqual(p.paths(), ['2.txt']);
  assert.equal(log.mock.callCount(), 1);
});

test('a malformed event is ignored and does not use up its request ID', () => {
  const p = page();
  const good = preview('1', 'a.txt', { line: 3 });
  const explorer = { request_id: '1', kind: 'explorer', dir: 'sub', focus: true };
  for (const bad of [
    undefined, null, 'card', 7, [], {},
    { ...good, request_id: '' }, { ...good, request_id: 1 },
    { ...good, kind: 'url' }, { ...good, kind: undefined },
    { ...good, path: '' }, { ...good, path: 7 }, { ...good, path: undefined },
    { ...good, path: '/etc/passwd' }, { ...good, path: 'a/../../b' },
    { ...good, line: 0 }, { ...good, line: -1 }, { ...good, line: 1.5 }, { ...good, line: '3' }, { ...good, line: null },
    { ...good, focus: undefined }, { ...good, focus: 'false' },
    { ...explorer, dir: undefined }, { ...explorer, dir: '/etc' }, { ...explorer, dir: '..' },
  ]) {
    assert.equal(parseCardOpen(bad), null, JSON.stringify(bad));
    p.receive('s', bad, false);
  }
  assert.deepEqual(p.calls, []);
  p.receive('s', good, false);
  assert.equal(p.calls.length, 1);
  assert.ok(parseCardOpen({ ...good, path: 'a..b/..c' }), 'dots inside a name are no parent folder');
});

const confirm = (id = 'boot-1', focus = false) => ({ request_id: id, kind: 'confirm', focus });

test('confirmation events accept only the path-free schema and a bounded opaque ID', () => {
  assert.deepEqual(parseCardOpen(confirm()), { id: 'boot-1', kind: 'confirm', focus: false });
  assert.deepEqual(parseCardOpen(confirm('a_b-C', true)), { id: 'a_b-C', kind: 'confirm', focus: true });
  for (const raw of [
    { ...confirm(), path: '/private/file' }, { ...confirm(), dir: '/private' },
    { ...confirm(), line: 1 }, { ...confirm(), expires_at: 'later' },
    confirm('../id'), confirm('with space'), confirm('a'.repeat(129)), confirm(''),
    { ...confirm(), focus: 0 }, { ...confirm(), focus: undefined },
    { ...confirm(), request_id: 4 }, { ...confirm(), kind: 'approval' },
  ]) assert.equal(parseCardOpen(raw), null, JSON.stringify(raw));
});

// This small DOM seam drives the trusted-gesture branch directly. Real browser
// event trust and daemon bridge traversal are covered by the separate browser lane.
class ConfirmNode {
  tagName: string;
  className = '';
  textContent = '';
  type = '';
  disabled = false;
  hidden = false;
  parent?: ConfirmNode;
  children: ConfirmNode[] = [];
  attrs = new Map<string, string>();
  listeners = new Map<string, Set<(event: { isTrusted: boolean }) => void>>();
  constructor(tag: string) { this.tagName = tag; }
  get isConnected(): boolean { return this.tagName === 'body' || !!this.parent?.isConnected; }
  setAttribute(key: string, value: string) { this.attrs.set(key, value); }
  append(...children: ConfirmNode[]) { for (const child of children) { child.parent = this; this.children.push(child); } }
  remove() {
    if (this.parent) this.parent.children = this.parent.children.filter(child => child !== this);
    this.parent = undefined;
  }
  addEventListener(type: string, listener: (event: { isTrusted: boolean }) => void, options?: { signal?: AbortSignal }) {
    if (options?.signal?.aborted) return;
    const listeners = this.listeners.get(type) ?? new Set();
    listeners.add(listener);
    this.listeners.set(type, listeners);
    options?.signal?.addEventListener('abort', () => listeners.delete(listener), { once: true });
  }
  fire(type: string, trusted = false) {
    for (const listener of this.listeners.get(type) ?? []) listener({ isTrusted: trusted });
  }
  find(className: string): ConfirmNode[] {
    return [...(this.className === className ? [this] : []), ...this.children.flatMap(child => child.find(className))];
  }
}

// A turn boundary drains completed fetch/json promise chains without timers.
const confirmationTurn = () => new Promise<void>(resolve => setImmediate(resolve));
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>(done => { resolve = done; });
  return { promise, resolve };
}

function confirmationPage(t: import('node:test').TestContext) {
  const body = new ConfirmNode('body');
  const doc = new ConfirmNode('document') as ConfirmNode & { body: ConfirmNode; createElement(tag: string): ConfirmNode };
  doc.body = body;
  doc.createElement = tag => new ConfirmNode(tag);
  const requests: { url: string; options: RequestInit }[] = [];
  const opens: unknown[][] = [], warnings: string[] = [];
  const timers = new Map<number, () => void>();
  let sequence = 0;
  let now = Date.parse('2026-01-02T03:04:05Z');
  const state = { mounted: true, active: 's' };
  const target = (id = 'boot-1', more = {}) => ({
    request_id: id, resolved_path: '/private/<target>.txt', target_kind: 'file', line: 7,
    expires_at: new Date(now + 60_000).toISOString(), ...more,
  });
  let reply: (url: string, options: RequestInit) => Promise<Response> = async url =>
    new Response(JSON.stringify(target(new URL(url, 'http://fixture').searchParams.get('request_id') ?? 'boot-1')));
  t.mock.method(globalThis, 'fetch', async (input: string | URL | Request, options: RequestInit = {}) => {
    requests.push({ url: String(input), options });
    return reply(String(input), options);
  });
  t.mock.method(Date, 'now', () => now);
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window');
  Object.defineProperty(globalThis, 'window', { configurable: true, value: {
    setTimeout: (callback: () => void) => { const id = ++sequence; timers.set(id, callback); return id; },
  } });
  t.mock.method(globalThis, 'clearTimeout', ((id: number) => { timers.delete(id); }) as typeof clearTimeout);
  t.after(() => {
    cards.reset();
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow);
    else Reflect.deleteProperty(globalThis, 'window');
  });
  const opened = new ConfirmNode('article');
  const cards = createCardOpen(() => ({
    document: doc as unknown as Document, wsT: key => key,
    WsToast: { show: text => { warnings.push(text); } },
    WsCards: { bound: () => state.mounted },
    WsPreview: { open: (path, options) => { opens.push(['preview', path, options]); return { el: opened as unknown as HTMLElement }; } },
    WsFiles: { open: (location, options) => { opens.push(['explorer', location, options]); return { el: opened as unknown as HTMLElement }; } },
  }));
  cards.flush('s', false, session => session === state.active);
  return {
    ...cards, body, doc, requests, opens, warnings, timers, state, target, opened,
    reply(fn: typeof reply) { reply = fn; },
    advance(ms: number) { now += ms; for (const [id, callback] of [...timers]) { timers.delete(id); callback(); } },
    buttons: () => body.find('ws-card-confirm')[0]?.children.filter(child => child.tagName === 'button') ?? [],
  };
}

test('confirmations wait for session, assets and card mount, then fetch once without opening content', async t => {
  const p = confirmationPage(t);
  p.state.mounted = false;
  p.receive('s', confirm(), false);
  p.receive('s', confirm(), false);
  p.state.mounted = true;
  p.flush('other', false);
  p.flush('s', true);
  assert.equal(p.requests.length, 0);
  p.flush('s', false);
  await confirmationTurn();
  p.receive('s', confirm(), false);
  await confirmationTurn();
  assert.equal(p.requests.length, 1);
  assert.deepEqual(p.opens, []);
  assert.equal(p.body.find('ws-card-confirm').length, 1);
  for (const request of p.requests) {
    assert.equal(request.options.mode, 'same-origin');
    assert.equal(request.options.credentials, 'same-origin');
    assert.equal(request.options.redirect, 'error');
    assert.equal(request.options.cache, 'no-store');
  }
  const root = p.body.find('ws-card-confirm')[0]!;
  assert.equal(root.attrs.get('data-ws-dom-exclude'), '1');
  assert.equal(p.body.find('ws-card-confirm-stack')[0]!.attrs.get('data-ws-dom-exclude'), '1');
  assert.equal(root.children.find(child => child.tagName === 'code')?.textContent, '/private/<target>.txt');
  for (const button of p.buttons()) {
    assert.equal(button.attrs.get('data-ws-dom-exclude'), '1');
    button.fire('click');
  }
  await confirmationTurn();
  assert.equal(p.requests.length, 1, 'synthetic decisions made no POST');
});

test('trusted approval opens only the response target with outside options, line and focus:false', async t => {
  const p = confirmationPage(t);
  const response = deferred<Response>();
  p.receive('s', confirm(), false);
  await confirmationTurn();
  p.reply(async () => response.promise);
  const [approve, dismiss] = p.buttons();
  assert.ok(approve && dismiss);
  approve.fire('click', true);
  approve.fire('click', true);
  dismiss.fire('click', true);
  assert.equal(p.requests.length, 2, 'in-flight decision is single-use');
  assert.ok(approve.disabled && dismiss.disabled);
  assert.equal(p.requests[1]!.url, '/api/card-open/confirm/approve');
  assert.equal(p.requests[1]!.options.method, 'POST');
  assert.deepEqual(JSON.parse(String(p.requests[1]!.options.body)), { request_id: 'boot-1' });
  assert.deepEqual(p.opens, []);
  response.resolve(new Response(JSON.stringify(p.target())));
  await confirmationTurn();
  assert.deepEqual(p.opens, [['preview', '/private/<target>.txt', { out: true, keep: true, quiet: true, show: false, line: 7 }]]);
  assert.equal(p.opened.attrs.get('data-ws-dom-exclude'), '1');
  assert.equal(p.body.children.length, 0);
  assert.equal(p.timers.size, 0);
  p.receive('s', confirm(), false);
  await confirmationTurn();
  assert.equal(p.requests.length, 2, 'completed decision cannot replay');
});

test('trusted directory approval lands in the owner Explorer and dismissal opens nothing', async t => {
  const p = confirmationPage(t);
  const directory = p.target('dir-1', { resolved_path: '/private/folder', target_kind: 'dir', line: undefined });
  p.reply(async () => new Response(JSON.stringify(directory)));
  p.receive('s', confirm('dir-1', true), false);
  await confirmationTurn();
  p.buttons()[0]!.fire('click', true);
  await confirmationTurn();
  assert.deepEqual(p.opens, [['explorer', { root: '/private/folder', dir: '' }, { reuse: true, show: true }]]);
  p.reply(async url => url.endsWith('/dismiss') ? new Response(null, { status: 204 }) : new Response(JSON.stringify(p.target('dismiss-1'))));
  p.receive('s', confirm('dismiss-1'), false);
  await confirmationTurn();
  p.buttons()[1]!.fire('click', true);
  await confirmationTurn();
  assert.equal(p.requests.at(-1)?.url, '/api/card-open/confirm/dismiss');
  assert.equal(p.opens.length, 1);
  assert.equal(p.body.children.length, 0);
});

test('malformed private metadata never renders or consumes its ID', async t => {
  const p = confirmationPage(t);
  for (const bad of [
    null, [], {}, { ...p.target(), request_id: 'different' },
    p.target('boot-1', { resolved_path: 'relative' }), p.target('boot-1', { resolved_path: '//server/share' }),
    p.target('boot-1', { resolved_path: '/private/file\0' }), p.target('boot-1', { resolved_path: '/' + 'x'.repeat(8192) }),
    p.target('boot-1', { target_kind: 'url' }), p.target('boot-1', { line: 0 }),
    p.target('boot-1', { line: 1.5 }), p.target('boot-1', { target_kind: 'dir' }),
    p.target('boot-1', { expires_at: 'never' }),
  ]) {
    p.reply(async () => new Response(JSON.stringify(bad)));
    p.receive('s', confirm(), false);
    await confirmationTurn();
    assert.equal(p.body.children.length, 0, JSON.stringify(bad));
    assert.equal(p.opens.length, 0);
    assert.equal(p.warnings.at(-1), 'js.card.confirm.failed');
  }
  p.reply(async () => new Response(JSON.stringify(p.target())));
  p.receive('s', confirm(), false);
  await confirmationTurn();
  assert.equal(p.buttons().length, 2, 'failed metadata remains retryable');
});

test('stale or moved metadata diagnoses and forgets the card; transient errors allow replay', async t => {
  const p = confirmationPage(t);
  for (const [status, diagnostic] of [[409, 'moved'], [410, 'expired'], [403, 'failed'], [500, 'failed']] as const) {
    const id = 'status-' + status;
    p.reply(async () => new Response('', { status }));
    p.receive('s', confirm(id), false);
    await confirmationTurn();
    assert.equal(p.warnings.at(-1), 'js.card.confirm.' + diagnostic);
    assert.equal(p.body.children.length, 0);
    const count = p.requests.length;
    p.receive('s', confirm(id), false);
    await confirmationTurn();
    assert.equal(p.requests.length, count + (diagnostic === 'failed' ? 1 : 0));
  }
});

test('changed approval metadata never opens and removes the pending decision', async t => {
  const p = confirmationPage(t);
  for (const [index, change] of [
    { resolved_path: '/private/other.txt' }, { target_kind: 'dir', line: undefined }, { line: 8 },
  ].entries()) {
    const id = 'changed-' + index;
    p.reply(async url => new Response(JSON.stringify(p.target(id, url.endsWith('/approve') ? change : {}))));
    p.receive('s', confirm(id), false);
    await confirmationTurn();
    p.buttons()[0]!.fire('click', true);
    await confirmationTurn();
    assert.deepEqual(p.opens, []);
    assert.equal(p.warnings.at(-1), 'js.card.confirm.moved');
    assert.equal(p.body.children.length, 0);
  }
});

test('reset aborts metadata and decisions, clears held confirmations, and permits pending replay', async t => {
  const p = confirmationPage(t);
  const metadata = deferred<Response>();
  p.reply(async () => metadata.promise);
  p.receive('s', confirm(), false);
  const signal = p.requests[0]!.options.signal;
  p.reset();
  assert.equal(signal?.aborted, true);
  metadata.resolve(new Response(JSON.stringify(p.target())));
  await confirmationTurn();
  assert.equal(p.body.children.length, 0);
  p.reply(async () => new Response(JSON.stringify(p.target())));
  p.receive('s', confirm(), false);
  await confirmationTurn();
  const approval = deferred<Response>();
  p.reply(async () => approval.promise);
  p.buttons()[0]!.fire('click', true);
  p.reset();
  approval.resolve(new Response(JSON.stringify(p.target())));
  await confirmationTurn();
  assert.equal(p.requests.at(-1)?.options.signal?.aborted, true);
  assert.deepEqual(p.opens, []);
  assert.equal(p.body.children.length, 0);
  p.state.mounted = false;
  p.receive('s', confirm('held'), false);
  p.reset();
  p.state.mounted = true;
  const count = p.requests.length;
  p.flush('s', false);
  assert.equal(p.requests.length, count, 'reset removed held confirmations');
});

test('session changes, unmounts and detached prompts cannot approve stale requests', async t => {
  const p = confirmationPage(t);
  for (const reason of ['session', 'unmount', 'detached']) {
    p.state.active = 's'; p.state.mounted = true;
    p.receive('s', confirm(reason), false);
    await confirmationTurn();
    const button = p.buttons()[0]!;
    if (reason === 'session') p.state.active = 'other';
    if (reason === 'unmount') p.state.mounted = false;
    if (reason === 'detached') p.body.find('ws-card-confirm')[0]!.remove();
    const count = p.requests.length;
    button.fire('click', true);
    await confirmationTurn();
    assert.equal(p.requests.length, count);
    assert.deepEqual(p.opens, []);
    p.reset();
  }
});

test('pending prompts are bounded to 16 and expiry releases listeners, timers and DOM', async t => {
  const p = confirmationPage(t);
  for (let n = 0; n < 17; n++) p.receive('s', confirm('pending-' + n), false);
  await confirmationTurn();
  assert.equal(p.body.find('ws-card-confirm').length, 16);
  assert.equal(p.requests[0]!.options.signal?.aborted, true);
  assert.equal(p.timers.size, 16);
  p.doc.hidden = true;
  p.doc.fire('visibilitychange');
  assert.equal(p.timers.size, 0, 'hidden document releases expiry timers');
  p.advance(60_000);
  p.doc.hidden = false;
  p.doc.fire('visibilitychange');
  assert.equal(p.body.children.length, 0);
  assert.equal(p.timers.size, 0);
  assert.equal(p.doc.listeners.get('visibilitychange')?.size, 0);
  assert.equal(p.warnings.filter(warning => warning === 'js.card.confirm.expired').length, 16);
  assert.deepEqual(p.opens, []);
});

test('metadata and approval completing after a session switch cannot reveal or open stale targets', async t => {
  const p = confirmationPage(t);
  for (const stage of ['metadata', 'approve']) {
    p.state.active = 's';
    const id = 'switch-' + stage;
    const response = deferred<Response>();
    p.reply(async url => stage === 'metadata' || url.endsWith('/approve')
      ? response.promise : new Response(JSON.stringify(p.target(id))));
    p.receive('s', confirm(id), false);
    if (stage === 'approve') {
      await confirmationTurn();
      p.buttons()[0]!.fire('click', true);
    }
    p.state.active = 'other';
    response.resolve(new Response(JSON.stringify(p.target(id))));
    await confirmationTurn();
    assert.equal(p.body.children.length, 0);
    assert.deepEqual(p.opens, []);
    assert.equal(p.requests.at(-1)?.options.signal?.aborted, true);
  }
});

test('expired prompts refuse trusted clicks and approval refusals show diagnostics', async t => {
  const p = confirmationPage(t);
  p.receive('s', confirm('expires-before-click'), false);
  await confirmationTurn();
  const button = p.buttons()[0]!;
  p.doc.hidden = true;
  p.doc.fire('visibilitychange');
  p.advance(60_000);
  const count = p.requests.length;
  button.fire('click', true);
  await confirmationTurn();
  assert.equal(p.requests.length, count);
  assert.equal(p.warnings.at(-1), 'js.card.confirm.expired');
  p.doc.hidden = false;
  for (const [status, diagnostic] of [[409, 'moved'], [410, 'expired'], [500, 'failed']] as const) {
    const id = 'approve-status-' + status;
    p.reply(async url => url.endsWith('/approve') ? new Response('', { status }) : new Response(JSON.stringify(p.target(id))));
    p.receive('s', confirm(id), false);
    await confirmationTurn();
    p.buttons()[0]!.fire('click', true);
    await confirmationTurn();
    assert.equal(p.body.children.length, 0);
    assert.equal(p.warnings.at(-1), 'js.card.confirm.' + diagnostic);
    assert.deepEqual(p.opens, []);
  }
});

test('network and malformed JSON failures are path-free and remain retryable', async t => {
  const p = confirmationPage(t);
  for (const stage of ['metadata', 'approve']) {
    for (const failure of ['network', 'json']) {
      const id = stage + '-' + failure;
      p.reply(async url => {
        if (stage === 'approve' && !url.endsWith('/approve')) return new Response(JSON.stringify(p.target(id)));
        if (failure === 'network') throw new Error('/private/must-not-be-reported');
        return new Response('not json');
      });
      p.receive('s', confirm(id), false);
      await confirmationTurn();
      if (stage === 'approve') { p.buttons()[0]!.fire('click', true); await confirmationTurn(); }
      assert.equal(p.warnings.at(-1), 'js.card.confirm.failed');
      assert.equal(p.body.children.length, 0);
      assert.deepEqual(p.opens, []);
      p.reply(async () => new Response(JSON.stringify(p.target(id))));
      p.receive('s', confirm(id), false);
      await confirmationTurn();
      assert.equal(p.buttons().length, 2);
      p.reset();
    }
  }
});
