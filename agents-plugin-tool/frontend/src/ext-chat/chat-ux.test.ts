import { test } from 'node:test';
import assert from 'node:assert/strict';
import type { Attachment, ChatAPI, Conversation, Limits, Message, SendPayload, User } from './api.ts';
import { attachmentNode } from './attachments.ts';
import { ChatView, Composer } from './chat-view.ts';
import type { RoomPane } from './chat-view.ts';
import { NoticePrefs } from './notifications.ts';

// Typing, scrolling, bubbles, switches, members and attachments of one chat.
// The DOM models scroll geometry and events; nothing here has a real layout.
type Handler = (event: Event) => void;
class Node {
  children: Node[] = []; parent: Node | null = null; dataset: Record<string, string> = {}; attributes = new Map<string, string>(); style: Record<string, string> = {};
  className = ''; text = ''; value = ''; title = ''; src = ''; href = ''; target = ''; rel = ''; download = ''; hidden = false; disabled = false; scrollTop = 0; scrollHeight = 500; clientHeight = 100;
  onclick: (() => void) | null = null; onerror: (() => void) | null = null; listeners = new Map<string, Handler[]>(); readonly tag: string;
  classList = { add: (...names: string[]): void => { this.className = [...new Set([...this.className.split(' ').filter(Boolean), ...names])].join(' '); } };
  constructor(tag: string, text = '') { this.tag = tag; this.text = text; }
  get isConnected(): boolean { let n: Node = this; while (n.parent) n = n.parent; return n === body; }
  get parentElement(): Node | null { return this.parent; }
  get firstElementChild(): Node | null { return this.children[0] || null; }
  get childElementCount(): number { return this.children.length; }
  get nextElementSibling(): Node | null { return this.parent?.children[this.parent.children.indexOf(this) + 1] || null; }
  get textContent(): string { return this.text + this.children.map(n => n.textContent).join(''); }
  set textContent(text: string) { this.replaceChildren(); this.text = text; }
  all(): Node[] { return [this, ...this.children.flatMap(n => n.all())]; }
  contains(node: Node | null): boolean { for (let n = node; n; n = n.parent) if (n === this) return true; return false; }
  detach(): void { if (!this.parent) return; this.parent.children.splice(this.parent.children.indexOf(this), 1); this.parent = null; }
  insertBefore(n: Node, before: Node | null): void { n.detach(); n.parent = this; const at = before ? this.children.indexOf(before) : -1; if (at < 0) this.children.push(n); else this.children.splice(at, 0, n); }
  append(...nodes: Node[]): void { for (const n of nodes) this.insertBefore(n, null); }
  prepend(...nodes: Node[]): void { for (const n of nodes.reverse()) this.insertBefore(n, this.children[0] || null); }
  replaceChildren(...nodes: Node[]): void { for (const n of [...this.children]) n.detach(); this.text = ''; this.append(...nodes); }
  replaceWith(n: Node): void { const p = this.parent!, at = this.nextElementSibling; this.detach(); p.insertBefore(n, at); }
  remove(): void { this.detach(); }
  setAttribute(k: string, v: string): void { this.attributes.set(k, v); }
  getAttribute(k: string): string | null { return this.attributes.get(k) ?? null; }
  removeAttribute(k: string): void { this.attributes.delete(k); }
  querySelector(): null { return null; }
  querySelectorAll(tag: string): Node[] { return this.all().filter(n => n !== this && n.tag === tag); }
  closest(): null { return null; }
  getBoundingClientRect(): object { return { top: 0, bottom: 0, left: 0, right: 0 }; }
  focus(): void { dom.activeElement = this; }
  addEventListener(type: string, run: Handler): void { this.listeners.set(type, [...this.listeners.get(type) || [], run]); }
  dispatchEvent(event: Event): boolean { (this as unknown as Record<string, Handler | undefined>)['on' + event.type]?.(event); for (const run of this.listeners.get(event.type) || []) run(event); return true; }
}
const body = new Node('body');
const dom = { body, activeElement: body as Node | null, hidden: false, createElement: (tag: string) => new Node(tag), createElementNS: (_: string, tag: string) => new Node(tag), createTextNode: (text: string) => new Node('text', text) };
const win = { wsT: (k: string) => k, setTimeout: () => 1, clearTimeout: () => {}, WsHoldConfirm: { attach: () => {} } };
for (const [name, value] of Object.entries({ document: dom, window: win, HTMLElement: Node, getComputedStyle: () => ({ overflow: 'visible' }) })) Object.defineProperty(globalThis, name, { value, configurable: true });
const boxes = new Map<unknown, () => void>();
Object.defineProperty(globalThis, 'ResizeObserver', { value: class { run: () => void; constructor(run: () => void) { this.run = run; } observe(target: unknown): void { boxes.set(target, this.run); } disconnect(): void { for (const [target, run] of boxes) if (run === this.run) boxes.delete(target); } }, configurable: true });
const live = new Set<string>(); let urls = 0;
URL.createObjectURL = () => { const url = 'blob:' + ++urls; live.add(url); return url; }; URL.revokeObjectURL = url => { live.delete(url); };

const node = (value: unknown): Node => value as Node;
const tick = (): Promise<void> => new Promise(resolve => setImmediate(resolve));
const named = (root: unknown, name: string): Node[] => node(root).all().filter(n => n.className.split(' ').includes(name));
const one = (root: unknown, name: string): Node => { const hits = named(root, name); assert.equal(hits.length, 1, name); return hits[0]!; };
const photo = (root: Node): string => root.all().find(n => n.tag === 'img')?.src ?? '';
const file = (name: string, type = 'text/plain', size = 3): File => ({ name, type, size }) as File;

// What a browser does with one key in a text area.
function press(c: Composer, key: Partial<KeyboardEvent> = {}): { sent: boolean } {
  let stopped = false; const text = node(c.text), event = (type: string, extra: object): Event => ({ type, preventDefault: () => { stopped = true; }, ...extra }) as unknown as Event;
  text.dispatchEvent(event('keydown', { key: 'Enter', keyCode: 13, ...key })); if (stopped) return { sent: true };
  if ((key.key ?? 'Enter') !== 'Enter' || key.ctrlKey || key.metaKey || key.isComposing) return { sent: false };
  text.dispatchEvent(event('beforeinput', { inputType: 'insertLineBreak' })); if (!stopped) type(c, text.value + '\n');
  return { sent: false };
}
function type(c: Composer, value: string): void { c.text.value = value; c.text.dispatchEvent(new Event('input')); }
function paste(c: Composer, text: string, files: File[] = []): boolean {
  let stopped = false; node(c.text).dispatchEvent({ type: 'paste', preventDefault: () => { stopped = true; }, clipboardData: { getData: () => text, files } } as unknown as Event);
  if (!stopped) type(c, c.text.value + text); return stopped;
}
function composer(limits: Limits = {}, mail = false) {
  const sent: { text: string; files: File[] }[] = [];
  const c = new Composer(new Set(['send', 'attachments_out']), limits, async (text, files) => { sent.push({ text, files }); }, mail); return { c, sent };
}

test('Enter sends, Shift+Enter starts a paragraph, and an empty field starts over', async () => {
  const { c, sent } = composer(); assert.equal(c.text.rows, 1);
  press(c); assert.deepEqual([sent.length, c.text.value], [0, ''], 'Enter in an empty field does nothing');
  type(c, 'hello'); press(c); await tick(); assert.deepEqual(sent.map(s => s.text), ['hello']); assert.equal(c.text.value, '');
  type(c, 'one'); press(c, { shiftKey: true }); assert.deepEqual([c.text.value, c.autoMultiline], ['one\n', true]);
  assert(named(c.host, 'ec-send-kbd').length === 1 && named(c.host, 'ec-send-revert').length === 1); assert(one(c.host, 'ec-send').className.includes('is-multiline'));
  type(c, 'one\ntwo'); press(c); assert.equal(c.text.value, 'one\ntwo\n'); assert.equal(sent.length, 1);
  press(c, { ctrlKey: true }); await tick(); assert.equal(sent[1]!.text, 'one\ntwo\n'); assert.equal(c.autoMultiline, false); assert.equal(named(c.host, 'ec-send-revert').length, 0);
  type(c, 'x'); press(c, { shiftKey: true }); type(c, ''); assert.equal(c.autoMultiline, false);
  type(c, 'held'); press(c, { repeat: true }); await tick(); assert.equal(sent.length, 2, 'a held key does not send');
});

test('a pasted paragraph waits for Ctrl+Enter until Enter is asked back', async () => {
  const { c, sent } = composer(); paste(c, 'one line\n'); assert.equal(c.autoMultiline, false);
  type(c, ''); paste(c, 'a\nb'); assert.equal(c.autoMultiline, true); press(c); assert.equal(sent.length, 0);
  one(c.host, 'ec-send-revert').onclick!(); assert.equal(c.autoMultiline, false); type(c, 'a\nb\nc'); assert.equal(c.autoMultiline, false, 'typing on keeps the choice');
  press(c); await tick(); assert.deepEqual(sent.map(s => s.text), ['a\nb\nc']);
});

test('an Enter that confirms a composition neither sends nor breaks the line', async () => {
  const { c, sent } = composer(), text = node(c.text), fire = (name: string, extra: object = {}): boolean => { let stopped = false; text.dispatchEvent({ type: name, preventDefault: () => { stopped = true; }, ...extra } as unknown as Event); return stopped; };
  type(c, '한글'); press(c, { isComposing: true }); press(c, { keyCode: 229 }); assert.deepEqual([sent.length, c.text.value], [0, '한글']);
  fire('compositionstart'); press(c); assert.equal(sent.length, 0); assert.equal(fire('beforeinput', { inputType: 'insertParagraph' }), true); fire('compositionend');
  assert.equal(fire('beforeinput', { inputType: 'insertText' }), false); press(c); await tick(); assert.deepEqual(sent.map(s => s.text), ['한글']);
});

test('a mail draft keeps plain Enter and never switches modes', async () => {
  const { c, sent } = composer({}, true); assert.equal(c.text.rows, 2); type(c, 'dear'); press(c); assert.equal(c.text.value, 'dear\n'); press(c, { shiftKey: true });
  assert.deepEqual([c.autoMultiline, sent.length], [false, 0]); press(c, { metaKey: true }); await tick(); assert.equal(sent.length, 1);
});

test('the counter needs a limit and some text', () => {
  const free = composer().c; type(free, 'hello'); assert.deepEqual([free.counter.hidden, free.counter.textContent], [true, '']);
  const { c } = composer({ max_text_bytes: 4 }); assert.equal(c.counter.hidden, true); type(c, '가'); assert.deepEqual([c.counter.hidden, c.counter.dataset.over], [false, undefined]);
  type(c, '가나'); assert.equal(c.counter.dataset.over, '1'); assert.equal(c.sendButton.disabled, true);
});

test('pasted pictures become chips whose object URLs end with them', async () => {
  live.clear(); const { c, sent } = composer(); assert.equal(paste(c, '', [file('a.png', 'image/png', 2048)]), true); paste(c, '', [file('b.txt')]);
  assert.deepEqual(named(c.host, 'ec-file-name').map(n => n.textContent), ['a.png', 'b.txt']); assert.equal(named(c.host, 'ec-file-thumb').length, 1); assert.equal(live.size, 1);
  assert.equal(paste(c, 'table', [file('table.png', 'image/png')]), false, 'copied text wins over its own picture'); assert.equal(c.files.length, 2); type(c, '');
  named(c.host, 'ec-file-remove')[0]!.onclick!(); assert.equal(live.size, 0); assert.deepEqual(c.files.map(f => f.name), ['b.txt']);
  c.addFiles([file('c.png', 'image/png')]); assert.equal(live.size, 1); press(c); await tick(); assert.deepEqual(sent.map(s => s.files.map(f => f.name)), [['b.txt', 'c.png']]); assert.deepEqual([live.size, c.filesRow.hidden], [0, true]);
  c.addFiles([file('d.png', 'image/png')]); c.release(); assert.equal(live.size, 0);
});

const message = (id: string, extra: Partial<Message> = {}): Message => { const ts = extra.ts_ms ?? 1000 + Number(/\d+/.exec(id)?.[0] ?? 0); return { ext_msg_id: id, client_msg_id: '', delivery_state: 'committed', ts_ms: ts, sort_key: String(ts).padStart(20, '0'), sender_ext_id: 'alice', text_md: id, plain_fallback: id, ext_tags_json: '', deleted_at_ms: 0, conversation_ext_id: 'a', ...extra } as Message; };
let workspaces = 0;
async function chat(options: { rows?: Message[]; users?: User[]; members?: { ext_user_id: string; role: string }[]; caps?: string[]; room?: Partial<Conversation>; org?: User[] } = {}) {
  const calls: string[] = [], visits: string[] = [], rows = options.rows ?? [message('m1')], state = { prefs: async (): Promise<unknown> => ({}), send: async (p: SendPayload): Promise<{ message: Message }> => ({ message: message('m90', { client_msg_id: p.client_msg_id, sender_ext_id: 'me', sender_is_self: true, ts_ms: Date.now() }) }) };
  const api = { plugin: (id: string) => '/' + id, room: (_: string, id: string) => '/room/' + id, send: (_: string, p: SendPayload) => state.send(p),
    call: async (path: string): Promise<unknown> => {
      calls.push(path); if (path.includes('/prefs')) return state.prefs(); if (path.includes('/messages')) return { messages: rows, has_more_older: false };
      if (path.includes('/members')) return { members: options.members ?? [], users: options.users ?? [] }; if (path.includes('/users')) return { users: options.users ?? [] }; if (path.includes('/org-tree')) return { nodes: [], users: options.org ?? [] }; return {};
    } } as unknown as ChatAPI;
  const store = new Map<string, string>(), notices = new NoticePrefs({ getItem: k => store.get(k) ?? null, setItem: (k, v) => { store.set(k, v); } });
  const view = new ChatView({ api, plugin: 'p', workspace: 'ux' + ++workspaces, caps: new Set(options.caps ?? ['send', 'dm', 'user_directory', 'member_roster', 'attachments_out']), limits: {}, notices, ctx: { plugin: 'p', mention: id => { visits.push(id); }, channel: () => {}, quote: () => {} } });
  notices.subscribe(() => view.noticesChanged());
  const sheet = new Node('div'); body.replaceChildren(sheet); sheet.append(node(view.host));
  const room = { conversation_ext_id: 'a', kind: 'dm', display_name: 'Alice', topic: '', local_last_read_ts_ms: 0, local_last_read_ext_msg_id: '', unread_count: 0, ...options.room } as Conversation;
  view.update([room]); await tick(); await tick(); const pane = view.pane!; return { view, pane, calls, visits, rows, state, notices, timeline: node(pane.timeline) };
}
const reads = (calls: string[], part: string): number => calls.filter(path => path.includes(part)).length;
const say = async (pane: RoomPane, text: string): Promise<void> => { type(pane.composer, text); press(pane.composer); await tick(); };

test('the end stays in view until the reader scrolls up, and sending returns to it', async () => {
  const f = await chat(), t = f.timeline; assert.equal(t.scrollTop, 500, 'a room opens at its end');
  f.rows.push(message('m2')); t.scrollHeight = 700; t.scrollTop = 360; const fromEnd = f.pane.load(); t.clientHeight = 300; await fromEnd; assert.equal(t.scrollTop, 700, 'close to the end counts as the end');
  t.scrollHeight = 900; t.dispatchEvent(new Event('load')); assert.equal(t.scrollTop, 900, 'a late picture keeps the end in view');
  t.scrollTop = 850; boxes.get(t)!(); assert.equal(t.scrollTop, 900, 'so does a panel that narrows the room'); t.dispatchEvent(new Event('scroll'));
  t.scrollTop = 120; t.dispatchEvent(new Event('scroll')); boxes.get(t)!(); assert.equal(t.scrollTop, 120); f.rows.push(message('m3')); t.scrollHeight = 1100; await f.pane.load(); assert.equal(t.scrollTop, 120, 'history stays where it is');
  t.scrollHeight = 1200; t.dispatchEvent(new Event('load')); assert.equal(t.scrollTop, 120);
  await say(f.pane, 'mine'); assert.equal(t.scrollTop, 1200);
  f.view.dispose(); assert.equal(boxes.has(t), false);
});

test('an own message is on its own side from the first frame', async () => {
  const f = await chat(); let deliver = (): void => {}; const send = f.state.send; f.state.send = p => new Promise(resolve => { deliver = () => { void send(p).then(resolve); }; });
  await say(f.pane, 'mine'); assert.equal(f.pane.rows.at(-1)!.sender_is_self, true); let own = one(f.timeline, 'ec-msg-self'); assert.equal(one(own, 'ec-sender').textContent, 'js.extchat.you'); assert.equal(one(own, 'ec-bubble').textContent, 'mine');
  deliver(); await tick(); await tick(); own = one(f.timeline, 'ec-msg-self'); assert.equal(own.dataset.message, 'm90');
});

test('a run shows its sender once and a time once a minute', async () => {
  const at = new Date(2026, 11, 8, 12).getTime(), f = await chat({ rows: [message('m1', { ts_ms: at }), message('m2', { ts_ms: at + 1000 }), message('m3', { ts_ms: at + 61_000 })] }), rows = named(f.timeline, 'ec-message');
  assert.deepEqual(rows.map(r => named(r, 'ec-initial').length), [1, 0, 0]); assert.deepEqual(rows.map(r => one(r, 'ec-message-time').className.includes('quiet')), [true, false, false]);
});

test('rendering unchanged rows again formats no times', async t => {
  const f = await chat({ rows: [message('m1'), message('m2'), message('m3')] }), format = t.mock.method(Date.prototype, 'toLocaleTimeString');
  f.pane.render(); assert.equal(format.mock.callCount(), 0); assert.equal(named(f.timeline, 'ec-message').length, 3);
});

test('photos come from the directory, asked once for each unknown sender', async () => {
  const f = await chat({ users: [{ ext_user_id: 'alice', display_name: 'Alice', avatar_ext_ref: 'user-photo:alice' }] }), ref = encodeURIComponent('user-photo:alice');
  assert(photo(one(f.timeline, 'ec-message')).includes(ref)); assert(photo(node(f.view.roomRows)).includes(ref)); assert(photo(node(f.pane.header)).includes(ref));
  const before = reads(f.calls, '/users') + reads(f.calls, '/members'); f.rows.push(message('m2')); await f.pane.load(); await tick(); assert.equal(reads(f.calls, '/users') + reads(f.calls, '/members'), before);
  const unknown = await chat(); await unknown.pane.load(); await unknown.pane.load(); await tick(); assert.equal(photo(one(unknown.timeline, 'ec-message')), ''); assert.equal(unknown.calls.filter(path => path.includes('/users') && path.includes('ids=')).length, 1, 'a profile without a photo is not asked for again');
  const direct = await chat({ rows: [message('m1', { sender_avatar_ext_ref: 'user-photo:own' } as Partial<Message>)] }); assert(photo(one(direct.timeline, 'ec-message')).includes('user-photo%3Aown'));
});

test('a list without an open room still finds its photos', async () => {
  const f = await chat({ rows: [], caps: ['send', 'dm', 'user_directory'], users: [{ ext_user_id: 'alice', display_name: 'Alice', avatar_ext_ref: 'user-photo:alice' }] });
  f.view.setNarrow(true); await tick(); await tick(); assert(photo(node(f.view.roomRows)).includes('user-photo%3Aalice'));
});

test('permissions are switches that show their state, and members come last', async () => {
  const f = await chat({ room: { agent_read_opt_in: true } }), header = node(f.pane.header), switches = named(header, 'ec-switch'), [read, approve] = switches as [Node, Node];
  assert.deepEqual(switches.map(n => [n.getAttribute('role'), n.getAttribute('aria-checked')]), [['switch', 'true'], ['switch', 'false']]);
  const order = header.children.map(n => n.className.split(' ').at(-1)); assert(order.indexOf('ec-room-prefs') > 0); assert.equal(order.at(-1), 'ec-room-members');
  let settle = (_ok: boolean): void => {}; f.state.prefs = () => new Promise((resolve, reject) => { settle = ok => { if (ok) resolve({}); else reject(new Error('offline')); }; });
  approve.onclick!(); approve.onclick!(); assert.deepEqual([approve.getAttribute('aria-checked'), approve.getAttribute('aria-busy'), reads(f.calls, '/prefs')], ['true', 'true', 1]);
  settle(true); await tick(); assert.deepEqual([approve.getAttribute('aria-checked'), approve.getAttribute('aria-busy'), f.pane.options.room.allow_approval_mode], ['true', null, true]);
  read.onclick!(); assert.equal(read.getAttribute('aria-checked'), 'false'); settle(false); await tick(); assert.equal(read.getAttribute('aria-checked'), 'true', 'a failed save shows the real state');
});

test('one chat is muted from its header and marked in the list', async () => {
  const f = await chat(), mute = one(f.pane.header, 'ec-room-mute'); assert.equal(mute.getAttribute('aria-pressed'), 'false'); assert.equal(named(f.view.roomRows, 'ec-mark-bell-off').length, 0);
  mute.onclick!(); assert.equal(mute.getAttribute('aria-pressed'), 'true'); assert.equal(named(f.view.roomRows, 'ec-mark-bell-off').length, 1);
});

test('member rows show a photo, a role worth naming and one tidy detail line', async () => {
  const users: User[] = [{ ext_user_id: 'me', display_name: 'Kim', department: 'R&D', title: 'Lead', is_self: true, avatar_ext_ref: 'user-photo:me' }, { ext_user_id: 'bob', display_name: 'Bob' }];
  const f = await chat({ users, members: [{ ext_user_id: 'me', role: 'admin' }, { ext_user_id: 'bob', role: 'member' }] }); one(f.pane.header, 'ec-room-members').onclick!(); await tick();
  const [me, bob] = named(body, 'ec-member-row') as [Node, Node]; assert.equal(one(body, 'ec-count').textContent, '2');
  assert(photo(me).includes('user-photo%3Ame')); assert.equal(me.all().find(n => n.tag === 'strong')!.textContent, 'js.extchat.you'); assert.equal(one(me, 'ec-member-detail').textContent, 'R&D · Lead'); assert.equal(named(me, 'ec-role').length, 1);
  assert.equal(named(bob, 'ec-role').length, 0); assert.equal(named(bob, 'ec-member-detail').length, 0); bob.onclick!(); assert.deepEqual(f.visits, ['bob']);
});

test('dropping files highlights the room and fills the composer, dropping text does not', async () => {
  const f = await chat(), host = node(f.pane.host), fire = (type: string, types: string[], files: File[] = []): boolean => { let taken = false; host.dispatchEvent({ type, preventDefault: () => { taken = true; }, stopPropagation: () => {}, dataTransfer: { types, files } } as unknown as Event); return taken; };
  assert.equal(fire('dragenter', ['text/plain']), false); assert.equal(host.dataset.dropping, undefined);
  fire('dragenter', ['Files']); fire('dragenter', ['Files']); fire('dragleave', ['Files']); assert(host.dataset.dropping, 'moving over a child keeps the highlight'); fire('dragleave', ['Files']); assert.equal(host.dataset.dropping, undefined);
  fire('dragenter', ['Files']); assert.equal(fire('drop', ['Files'], [file('a.txt')]), true); assert.equal(host.dataset.dropping, undefined); assert.deepEqual(f.pane.composer.files.map(x => x.name), ['a.txt']);
});

const attachment = (extra: Partial<Attachment>): Attachment => ({ ext_ref: 'f:1', filename: 'a.png', mime: 'image/png', size_bytes: 2048, ...extra }) as Attachment;
test('pictures show inline and fall back to a file, and unsafe links stay text', () => {
  const holder = new Node('div');
  holder.append(node(attachmentNode('p', attachment({ thumb_ext_ref: 'f:t' })))); const img = one(holder, 'ec-image-thumb'); assert(img.src.includes('f%3At') && img.src.includes('purpose=thumbnail'));
  img.onerror!(); assert(img.src.includes('f%3A1') && img.src.includes('purpose=full'), 'a missing thumbnail tries the picture'); img.onerror!(); assert.equal(named(holder, 'ec-image-card').length, 0); const card = one(holder, 'ec-file-card'); assert(card.href.includes('download=1')); assert.equal(card.download, 'a.png');
  assert.equal(named(attachmentNode('p', attachment({ mime: 'image/svg+xml', thumb_ext_ref: 'f:t' })), 'ec-image-card').length, 0, 'an SVG is a document');
  const link = node(attachmentNode('p', attachment({ mime: 'text/html', external_link: true, url: 'https://example.com/a' } as Partial<Attachment>))); assert.deepEqual([link.tag, link.target, link.rel], ['a', '_blank', 'noopener noreferrer']);
  assert.equal(node(attachmentNode('p', attachment({ mime: 'text/html', external_link: true, url: 'javascript:alert(1)' } as Partial<Attachment>))).tag, 'span');
});

const person = (id: string, name: string, extra: Partial<User> = {}): User => ({ ext_user_id: id, display_name: name, avatar_ext_ref: 'user-photo:' + id, ...extra });
const self = person('me', 'Kim', { is_self: true });
const pair = ['send', 'dm', 'mpim', 'org_tree'];
// The photo of the one room, in the list and in its header. Empty is the group icon.
const faces = (f: { view: ChatView; pane: RoomPane }): string[] => [node(f.view.roomRows), one(f.pane.header, 'ec-room-identity')].map(root => named(root, 'ec-initial').length ? decodeURIComponent(/ext_ref=([^&]*)/.exec(photo(root))?.[1] ?? 'initials') : '');

test('a one-to-one chat reported as a group shows its peer, read once per workspace', async () => {
  const f = await chat({ rows: [], caps: pair, org: [self, person('bob', 'Bob')], room: { kind: 'mpim', display_name: 'Bob', member_count: 0 } });
  assert.deepEqual(faces(f), ['user-photo:bob', 'user-photo:bob']);
  f.view.update([...f.view.source]); await f.pane.load(); await tick(); assert.equal(reads(f.calls, '/org-tree'), 1); assert(!f.calls.some(path => path.includes('refresh')));
});

test('without an organization the directory is listed once, then asked by name once', async () => {
  const f = await chat({ rows: [], caps: ['send', 'dm', 'mpim', 'user_directory'], users: [self, person('bob', 'Bob')], room: { kind: 'mpim', display_name: 'Bob' } });
  assert.deepEqual(faces(f), ['user-photo:bob', 'user-photo:bob']); assert.equal(reads(f.calls, '/users'), 1);
  f.view.update([...f.view.source, { ...f.view.source[0]!, conversation_ext_id: 'b', display_name: 'Nobody' }]); await tick(); await tick(); f.view.update([...f.view.source]); await tick(); await tick();
  assert.equal(reads(f.calls, 'q=Nobody'), 1); assert.equal(reads(f.calls, '/users'), 2);
});

test('a shared name, several names or three members stay a group', async () => {
  const org = [self, person('bob', 'Bob'), person('sam1', 'Sam'), person('sam2', 'Sam'), person('odd', 'Bob, Sam')];
  for (const room of [{ display_name: 'Sam' }, { display_name: 'Bob, Sam' }, { display_name: 'Bob', member_count: 3 }]) assert.deepEqual(faces(await chat({ rows: [], caps: pair, org, room: { kind: 'mpim', ...room } })), ['', ''], JSON.stringify(room));
  const busy = await chat({ rows: [message('m1', { sender_ext_id: 'sam1' }), message('m2', { sender_ext_id: 'bob' })], caps: pair, org, room: { kind: 'mpim', display_name: 'Bob' } }); assert.deepEqual(faces(busy), ['', ''], 'two others spoke');
  const lunch = await chat({ rows: [message('m1', { sender_ext_id: 'bob' })], caps: pair, org, room: { kind: 'mpim', display_name: 'Lunch' } }); assert.deepEqual(faces(lunch), ['', ''], 'one speaker is not yet a room of two');
  const direct = await chat({ rows: [], caps: pair, org, room: { display_name: 'Sam' } }); assert.deepEqual(faces(direct), ['initials', 'initials']);
});

test('a roster settles who a room is with when its name does not', async () => {
  const members = [{ ext_user_id: 'me', role: 'member' }, { ext_user_id: 'sam2', role: 'member' }], users = [self, person('sam1', 'Sam'), person('sam2', 'Sam')], caps = [...pair, 'member_roster'];
  const f = await chat({ rows: [], caps, org: users, users, members, room: { kind: 'mpim', display_name: 'Sam' } }); await tick();
  assert.deepEqual(faces(f), ['user-photo:sam2', 'user-photo:sam2']); await f.pane.load(); await tick(); assert.equal(reads(f.calls, '/members'), 1);
  const group = await chat({ rows: [], caps, users, members: [...members, { ext_user_id: 'sam1', role: 'member' }], room: { kind: 'mpim', display_name: 'Lunch' } }); await tick(); assert.deepEqual(faces(group), ['', '']);
});

test('a chat with oneself shows the own photo, an unanswered one does not', async () => {
  const org = [self, person('bob', 'Bob')], own = message('m1', { sender_ext_id: 'me', sender_is_self: true });
  for (const display_name of ['나와의 대화', 'Kim']) assert.deepEqual(faces(await chat({ rows: [own], caps: pair, org, room: { display_name } })), ['user-photo:me', 'user-photo:me'], display_name);
  assert.deepEqual(faces(await chat({ rows: [own], caps: pair, org, room: { display_name: 'Stranger' } })), ['initials', 'initials']);
  const alone = await chat({ rows: [own], caps: [...pair, 'member_roster'], org, users: [self], members: [{ ext_user_id: 'me', role: 'member' }], room: { display_name: 'Memo' } }); await tick(); assert.deepEqual(faces(alone), ['user-photo:me', 'user-photo:me']);
});

test('the list names the user the way the timeline does', async () => {
  const text = async (last_message_sender_name: string): Promise<string> => one((await chat({ rows: [], caps: pair, org: [self], room: { kind: 'mpim', display_name: 'Lunch', last_message_preview: 'hi', last_message_sender_name } })).view.roomRows, 'ec-room-preview').textContent;
  assert.equal(await text('Kim'), 'js.extchat.you: hi'); assert.equal(await text('Bob'), 'Bob: hi');
});

test('an adapter that cannot hand files over gets a plain card and no request', async () => {
  const picture = attachment({ thumb_ext_ref: 'f:t' }), rows = [message('m1', { attachments: [picture] })];
  const closed = await chat({ rows, caps: ['send', 'dm'] }), card = one(closed.timeline, 'is-unavailable');
  assert.equal(card.tag, 'span'); assert(card.title.includes('js.extchat.download_unsupported')); assert(one(card, 'ec-muted').textContent.endsWith('js.extchat.download_unavailable'));
  assert.equal(closed.timeline.all().filter(n => n.tag === 'a' || n.src?.includes('/blobs/')).length, 0);
  const open = await chat({ rows, caps: ['send', 'dm', 'attachments_in'] }); one(open.timeline, 'ec-image-card'); assert.equal(named(open.timeline, 'is-unavailable').length, 0);
  assert.equal(node(attachmentNode('p', attachment({ mime: 'text/html', external_link: true, url: 'https://example.com/a' } as Partial<Attachment>), false)).tag, 'a', 'an external link needs no adapter');
});
