import { test } from 'node:test';
import assert from 'node:assert/strict';
import type { ChatAPI, Message } from './api.ts';
import { excerpt, SearchView, searchTokens } from './search-view.ts';
import type { SearchDomain, SearchHit, SearchOptions } from './search-view.ts';

// No HTML parser: assigning markup throws instead of passing by accident.
class Node {
  children: Node[] = []; parent: Node | null = null; attributes = new Map<string, string>(); className = ''; text = ''; value = ''; title = ''; type = ''; dateTime = ''; placeholder = ''; hidden = false; disabled = false; checked = false; scrollTop = 0;
  onclick: (() => void) | null = null; oninput: (() => void) | null = null; onsubmit: ((event: object) => void) | null = null; readonly tag: string;
  constructor(tag: string, text = '') { this.tag = tag; this.text = text; }
  get isConnected(): boolean { return true; }
  get firstElementChild(): Node | null { return this.children[0] || null; }
  get childElementCount(): number { return this.children.length; }
  get nextElementSibling(): Node | null { return this.parent?.children[this.parent.children.indexOf(this) + 1] || null; }
  get textContent(): string { return this.text + this.children.map(n => n.textContent).join(''); }
  set textContent(text: string) { this.replaceChildren(); this.text = text; }
  set innerHTML(_: string) { throw new Error('unsafe HTML'); }
  all(): Node[] { return [this, ...this.children.flatMap(n => n.all())]; }
  remove(): void { if (this.parent) this.parent.children.splice(this.parent.children.indexOf(this), 1); this.parent = null; }
  insertBefore(n: Node, before: Node | null): void { n.remove(); n.parent = this; const at = before ? this.children.indexOf(before) : -1; if (at < 0) this.children.push(n); else this.children.splice(at, 0, n); }
  append(...nodes: Node[]): void { for (const n of nodes) this.insertBefore(n, null); }
  replaceChildren(...nodes: Node[]): void { for (const n of [...this.children]) n.remove(); this.text = ''; this.append(...nodes); }
  replaceWith(n: Node): void { const p = this.parent!, next = this.nextElementSibling; this.remove(); p.insertBefore(n, next); }
  setAttribute(k: string, v: string): void { this.attributes.set(k, v); }
  focus(): void { focused = this; }
}
let focused: Node | null = null;
for (const [name, value] of Object.entries({
  document: { createElement: (tag: string) => new Node(tag), createElementNS: (_: string, tag: string) => new Node(tag), createTextNode: (text: string) => new Node('text', text) },
  window: { wsT: (key: string, ...args: unknown[]) => [key.replace('js.extchat.', ''), ...args].join(' ') },
})) Object.defineProperty(globalThis, name, { value, configurable: true });

const at = Date.UTC(2020, 4, 6, 12);
const hit = (id: string, extra: Partial<SearchHit> = {}): SearchHit => ({ plugin_id: 'p', workspace_ext_id: 'w', conversation_ext_id: 'inbox', ext_msg_id: id, ts_ms: at, sender_ext_id: 'ann@example.com', sender_display_name: 'Ann', plain_fallback: 'body', deleted_at_ms: 0, ...extra } as SearchHit);
const drain = async (): Promise<void> => { for (let i = 0; i < 4; i++) await new Promise<void>(resolve => setImmediate(resolve)); };
const named = (root: Node, name: string): Node[] => root.all().filter(n => n.className.split(' ').includes(name));
const one = (root: Node, name: string): Node => { const hits = named(root, name); assert.equal(hits.length, 1, name); return hits[0]!; };

function fixture(options?: SearchOptions, caps: string[] = ['search_remote']) {
  const net = { pages: [] as { hits: SearchHit[]; next_cursor?: string }[], fail: '', hold: false }, calls: { params: URLSearchParams; signal: AbortSignal }[] = [], held: (() => void)[] = [], opened: Message[] = [], domains: (SearchDomain | undefined)[] = [];
  const api = { call: async (path: string, _method: string, _body: unknown, signal: AbortSignal): Promise<unknown> => {
    calls.push({ params: new URL('http://t' + path).searchParams, signal }); if (net.hold) await new Promise<void>(resolve => held.push(resolve));
    if (net.fail) throw new Error(net.fail); return structuredClone(net.pages.shift() || { hits: [] });
  } } as unknown as ChatAPI;
  const view = new SearchView(api, 'p', 'w', new Set(caps), (m, domain) => { opened.push(m); domains.push(domain); }, options), root = view.host as unknown as Node, input = root.all().find(n => n.tag === 'input')!;
  const find = async (text: string): Promise<void> => { input.value = text; input.oninput!(); one(root, 'ec-search-form').onsubmit!({ preventDefault: () => {} }); await drain(); };
  return { view, root, input, net, calls, held, opened, domains, find, cards: (): Node[] => named(root, 'ec-search-hit') };
}

test('a search stays in the domain of its drawer on every page', async () => {
  for (const domain of ['mail', 'chat'] as const) {
    const f = fixture({ domain }); f.net.pages = [{ hits: [hit('a')], next_cursor: 'c1' }, { hits: [hit('b')] }]; await f.find('plan');
    f.root.all().find(n => n.tag === 'button' && n.textContent === 'more')!.onclick!(); await drain();
    assert.deepEqual(f.calls.map(c => [c.params.get('domain'), c.params.get('q'), c.params.get('cursor')]), [[domain, 'plan', null], [domain, 'plan', 'c1']]);
    assert.equal(f.cards().length, 2); assert.equal(one(f.root, 'ec-search-footer').hidden, true); assert.equal(one(f.root, 'ec-search-count').textContent, 'mail_all_shown 2'); assert.equal(one(f.root, 'ec-search-scope').textContent, domain);
  }
  const f = fixture(); await f.find('plan'); assert.equal(f.calls[0]!.params.has('domain'), false); assert.equal(one(f.root, 'ec-search-scope').hidden, true);
});

test('a mail hit is a card with subject, date, sender and a short text', async () => {
  const f = fixture({ domain: 'mail' }), body = 'Hello\r\n\r\n  there,\u00a0the   plan &amp; more\n' + 'signature '.repeat(200);
  f.net.pages = [{ hits: [hit('a', { snippet: body, mail_meta: { subject: 'Release plan', to: [] }, attachments: [{ ext_ref: 'r', filename: 'x', mime: '', size_bytes: 1 }] })] }]; await f.find('plan');
  const [card] = f.cards(); assert(card); assert.equal(card.tag, 'button'); assert.equal(card.type, 'button');
  assert.equal(one(card, 'ec-hit-title').textContent, 'Release plan'); assert.equal(one(card, 'ec-hit-sender').textContent, 'Ann'); assert.equal(one(card, 'ec-hit-pill').textContent, '1');
  const time = one(card, 'ec-hit-time'); assert.equal(time.dateTime, new Date(at).toISOString()); assert.match(time.textContent, /2020/);
  const text = one(card, 'ec-hit-snippet').textContent; assert(text.startsWith('Hello there, the plan & more signature')); assert(text.length <= 282 && text.endsWith('…'));
  card.onclick!(); assert.deepEqual(f.opened.map(m => m.ext_msg_id), ['a']);
});

test('missing parts of a hit are left out or named by what is known', async () => {
  const f = fixture({ domain: 'mail' });
  f.net.pages = [{ hits: [hit('remote', { ts_ms: 0 }), hit('blank', { mail_meta: { subject: '', to: [] } }), hit('nobody', { sender_display_name: '', sender_ext_id: '', plain_fallback: '' }), hit('kept', { mail_meta: { subject: 'S', to: [] }, deleted_at_ms: 5 })] }]; await f.find('x');
  const [remote, blank, nobody, kept] = f.cards();
  assert.equal(one(remote!, 'ec-hit-title').textContent, 'Ann'); assert.equal(named(remote!, 'ec-hit-meta').length, 0, 'the sender is said once'); assert.equal(named(remote!, 'ec-hit-time').length, 0);
  assert.equal(one(blank!, 'ec-hit-title').textContent, 'no_subject'); assert.equal(one(blank!, 'ec-hit-sender').textContent, 'Ann');
  assert.equal(one(nobody!, 'ec-hit-title').textContent, 'no_subject'); assert.equal(named(nobody!, 'ec-hit-snippet').length, 0);
  assert.equal(one(kept!, 'ec-hit-pill').textContent, 'mail_local_copy');
  const chat = fixture({ domain: 'chat' }); chat.net.pages = [{ hits: [hit('c')] }]; await chat.find('body'); assert.equal(one(chat.cards()[0]!, 'ec-hit-title').textContent, 'Ann');
});

test('matches are marked as text, whatever the mail or the query holds', async () => {
  const f = fixture({ domain: 'mail' }), row = hit('a', { snippet: '&lt;img src=x onerror=alert(1)&gt; A+B a+b (c) 회의록', mail_meta: { subject: '<b>a+b</b>', to: [] } }), marks = (): string[] => f.cards()[0]!.all().filter(n => n.tag === 'mark').map(n => n.textContent);
  f.net.pages = [{ hits: [row] }, { hits: [row] }]; await f.find('a+b "(c" 회의'); assert.deepEqual(marks(), ['a+b', 'A+B', 'a+b', '(c', '회의']);
  assert.equal(one(f.cards()[0]!, 'ec-hit-snippet').textContent, '<img src=x onerror=alert(1)> A+B a+b (c) 회의록'); assert.equal(f.cards()[0]!.all().some(n => ['img', 'b'].includes(n.tag)), false);
  await f.find('onerror'); assert.deepEqual(marks(), ['onerror'], 'a kept hit shows the new words');
});

test('an excerpt keeps the match in view and never cuts a character', () => {
  const text = excerpt('intro '.repeat(100) + 'needle ' + 'tail '.repeat(100), searchTokens('needle')); assert(text.startsWith('…intro')); assert(text.indexOf('needle') < 60); assert(text.endsWith('…'));
  assert.equal(excerpt('😀'.repeat(300), []).replaceAll('😀', ''), '…'); assert.equal(excerpt('a' + '😀'.repeat(300), []).replaceAll('😀', ''), 'a…'); assert.deepEqual(searchTokens('  a "abc" A '), ['abc', 'a']);
});

test('the pane tells what it waits for, found or could not do', async () => {
  const f = fixture({ domain: 'mail' }), state = one(f.root, 'ec-search-state'), error = one(f.root, 'ec-error'), clear = one(f.root, 'ec-search-clear'), count = one(f.root, 'ec-search-count'), results = one(f.root, 'ec-scroll');
  assert.equal(state.hidden, false); assert.match(state.textContent, /search_hint_mail/); assert.equal(clear.hidden, true); await f.find('  '); assert.equal(f.calls.length, 0); assert.equal(focused, f.input);
  f.net.hold = true; await f.find('none'); assert.equal(count.textContent, 'mail_loading'); assert.equal(results.attributes.get('aria-busy'), 'true'); assert.equal(state.hidden, true); f.net.hold = false; f.held.shift()!(); await drain();
  assert.equal(state.hidden, false); assert.equal(state.textContent, 'no_results“none”'); assert.equal(count.textContent, ''); assert.equal(error.textContent, '');
  f.net.fail = 'offline'; await f.find('again'); assert.equal(error.textContent, 'offline'); assert.equal(state.hidden, true); assert.equal(results.attributes.get('aria-busy'), 'false');
  f.net.fail = ''; f.net.pages = [{ hits: [hit('a')], next_cursor: 'c' }]; await f.find('again'); assert.equal(error.textContent, ''); assert.equal(count.textContent, 'mail_shown 1'); assert.equal(one(f.root, 'ec-search-footer').hidden, false);
  assert.equal(clear.hidden, false); clear.onclick!(); assert.equal(f.input.value, ''); assert.equal(clear.hidden, true); assert.equal(f.cards().length, 1, 'the hits stay until the next search');
});

test('a newer search, hiding and disposal drop the answer on its way', async () => {
  const f = fixture({ domain: 'mail' }); f.net.hold = true; f.net.pages = [{ hits: [hit('new')] }, { hits: [hit('old')] }]; await f.find('old'); await f.find('new'); assert.equal(f.calls[0]!.signal.aborted, true);
  f.held[1]!(); await drain(); f.held[0]!(); await drain(); assert.deepEqual(f.cards().map(n => one(n, 'ec-hit-title').textContent).length, 1); f.cards()[0]!.onclick!(); assert.equal(f.opened[0]!.ext_msg_id, 'new');
  await f.find('hidden'); f.view.setActive(false); assert.equal(f.calls[2]!.signal.aborted, true); f.net.hold = false; f.net.pages = [{ hits: [] }]; f.view.setActive(true); await drain(); assert.equal(f.calls[3]!.params.get('q'), 'hidden'); assert.equal(f.calls[3]!.params.get('domain'), 'mail');
  f.net.hold = true; await f.find('late'); f.view.dispose(); assert.equal(f.calls[4]!.signal.aborted, true); f.net.pages = [{ hits: [hit('late')] }]; f.held.at(-1)!(); await drain(); assert.equal(f.cards().length, 0);
});

test('a remote hit is titled by the subject the service sent, with or without an envelope', async () => {
  const f = fixture({ domain: 'mail' });
  f.net.pages = [{ hits: [hit('bare', { mail_subject: 'Bare' }), hit('partial', { mail_subject: 'Partial', mail_meta: { subject: '', to: [] } })] }]; await f.find('plan');
  assert.deepEqual(f.cards().map(n => one(n, 'ec-hit-title').textContent), ['Bare', 'Partial']);
});

test('the prompt follows the domain and remote search follows its capability', () => {
  const mail = fixture({ domain: 'mail' }), local = fixture({ domain: 'mail' }, []), chat = fixture({ domain: 'chat' }), boxes = (root: Node): Node => root.all().filter(n => n.tag === 'input')[1]!;
  assert.equal(mail.input.placeholder, 'search_ph_mail'); assert.equal(chat.input.placeholder, 'search_ph_chat'); assert.match(one(chat.root, 'ec-search-state').textContent, /search_hint_chat/); assert.equal(fixture().input.placeholder, 'search');
  assert.deepEqual([boxes(mail.root).disabled, boxes(mail.root).hidden, boxes(local.root).disabled, boxes(local.root).hidden], [false, false, true, true]); assert.equal(one(local.root, 'ec-search-remote').textContent, 'local');
});

test('a Mail override owns its pages and suspended resume; the next form search restores Chat', async () => {
  const f = fixture({ domain: 'chat' });
  f.net.pages = [{ hits: [hit('remote', { deleted_at_ms: 1 })], next_cursor: 'next' }];
  await f.view.search('ann@example.com', 'mail');
  assert.equal(f.calls[0]!.params.get('domain'), 'mail');
  assert.equal(f.input.placeholder, 'search_ph_chat', 'the box still searches chat when submitted');
  assert.equal(one(f.root, 'ec-search-scope').textContent, 'mail');
  assert.equal(one(f.cards()[0]!, 'ec-hit-pill').textContent, 'mail_local_copy');
  f.cards()[0]!.onclick!(); assert.deepEqual(f.domains, ['mail']);
  f.net.hold = true; f.root.all().find(n => n.tag === 'button' && n.textContent === 'more')!.onclick!();
  f.view.setActive(false); assert.equal(f.calls[1]!.signal.aborted, true);
  f.net.hold = false; f.net.pages = [{ hits: [hit('page')] }]; f.view.setActive(true); await drain();
  assert.equal(f.calls[2]!.params.get('domain'), 'mail'); assert.equal(f.calls[2]!.params.get('cursor'), 'next');
  f.net.pages = [{ hits: [] }]; await f.find('ordinary');
  assert.equal(f.calls[3]!.params.get('domain'), 'chat'); assert.equal(f.input.placeholder, 'search_ph_chat');
  assert.equal(one(f.root, 'ec-search-scope').textContent, 'chat');
  f.held.shift()!(); await drain(); assert.equal(f.cards().length, 0); f.view.dispose();
});

test('a prefilled override queued while hidden resumes without doing hidden work', async () => {
  const f = fixture({ domain: 'chat' }); f.view.setActive(false);
  await f.view.search('Ann', 'mail'); assert.equal(f.calls.length, 0);
  f.view.setActive(true); await drain(); assert.equal(f.calls[0]!.params.get('domain'), 'mail');
  assert.equal(one(f.root, 'ec-search-state').textContent, 'no_results“Ann”'); f.view.dispose();
});
