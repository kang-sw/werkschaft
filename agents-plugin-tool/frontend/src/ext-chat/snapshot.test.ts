import { test } from 'node:test';
import assert from 'node:assert/strict';
import { ApiError } from './api.ts';
import type { ChatAPI, Conversation, Message, SendPayload } from './api.ts';
import { ChatView } from './chat-view.ts';
import type { RoomOptions, RoomPane } from './chat-view.ts';
import { MailView } from './mail-view.ts';
import { captureView, restoreView } from './snapshot.ts';

// Small DOM modelling connection, focus loss and scroll loss on detach,
// as in view-lifecycle.test.ts. Timers only run when a test asks.
type Handler = (event: Event) => void;
class Node {
  children: Node[] = []; parent: Node | null = null; dataset: Record<string, string> = {}; attributes = new Map<string, string>(); style: Record<string, string> = {};
  className = ''; text = ''; value = ''; hidden = false; disabled = false; checked = false; top = 0; scrollHeight = 500; box = { top: 0, bottom: 100, left: 0, right: 100 }; onclick: (() => void) | null = null;
  listeners = new Map<string, Handler[]>(); readonly tag: string;
  classList = { add: (...names: string[]): void => { this.className = [...new Set([...this.className.split(' ').filter(Boolean), ...names])].join(' '); } };
  constructor(tag: string, text = '') { this.tag = tag; this.text = text; }
  get isConnected(): boolean { let n: Node = this; while (n.parent) n = n.parent; return n === body; }
  get parentElement(): Node | null { return this.parent; }
  get firstElementChild(): Node | null { return this.children[0] || null; }
  get childElementCount(): number { return this.children.length; }
  get nextElementSibling(): Node | null { return this.parent?.children[this.parent.children.indexOf(this) + 1] || null; }
  get textContent(): string { return this.text + this.children.map(n => n.textContent).join(''); }
  set textContent(text: string) { this.replaceChildren(); this.text = text; }
  get scrollTop(): number { return this.isConnected ? this.top : 0; }
  set scrollTop(value: number) { if (this.isConnected) this.top = value; }
  contains(node: Node | null): boolean { for (let n = node; n; n = n.parent) if (n === this) return true; return false; }
  all(): Node[] { return [this, ...this.children.flatMap(n => n.all())]; }
  detach(): void {
    if (!this.parent) return; const focused = this.contains(dom.activeElement);
    this.parent.children.splice(this.parent.children.indexOf(this), 1); this.parent = null;
    if (focused) dom.activeElement = body; for (const n of this.all()) n.top = 0;
  }
  insertBefore(n: Node, before: Node | null): void { n.detach(); n.parent = this; const at = before ? this.children.indexOf(before) : -1; if (at < 0) this.children.push(n); else this.children.splice(at, 0, n); }
  append(...nodes: Node[]): void { for (const n of nodes) this.insertBefore(n, null); }
  prepend(...nodes: Node[]): void { for (const n of nodes.reverse()) this.insertBefore(n, this.children[0] || null); }
  replaceChildren(...nodes: Node[]): void { for (const n of [...this.children]) n.detach(); this.text = ''; this.append(...nodes); }
  replaceWith(n: Node): void { const p = this.parent!, at = p.children[p.children.indexOf(this) + 1] || null; this.detach(); p.insertBefore(n, at); }
  remove(): void { this.detach(); }
  setAttribute(k: string, v: string): void { this.attributes.set(k, v); }
  querySelector(): null { return null; }
  querySelectorAll(tag: string): Node[] { return this.all().filter(n => n !== this && n.tag === tag); }
  closest(selector: string): Node | null { for (let n: Node | null = this; n; n = n.parent) if (selector === '[data-detail-mode]' && n.dataset.detailMode) return n; return null; }
  getBoundingClientRect(): object { return this.box; }
  focus(): void { if (this.isConnected) dom.activeElement = this; }
  dispatchEvent(event: Event): boolean { const own = (this as unknown as Record<string, Handler | undefined>)['on' + event.type]; own?.(event); for (let n: Node | null = this; n; n = n.parent) { for (const h of n.listeners.get(event.type) || []) h(event); if (!event.bubbles) break; } return true; }
}
const body = new Node('body');
const dom = { body, activeElement: body as Node | null, hidden: false, createElement: (tag: string) => new Node(tag), createElementNS: (_: string, tag: string) => new Node(tag), createTextNode: (text: string) => new Node('text', text), querySelector: () => null };
const timers = new Map<number, () => void>(); let timerID = 0;
const runTimers = (): void => { for (const [id, run] of [...timers]) { timers.delete(id); run(); } };
const win = { wsT: (k: string) => k, setTimeout: (run: () => void) => { timers.set(++timerID, run); return timerID; }, clearTimeout: (id: number) => { timers.delete(id); }, WsHoldConfirm: { attach: (n: Node, o: { onConfirm(): void }) => { n.onclick = () => o.onConfirm(); } } };
const getComputedStyle = (): object => ({ overflow: 'visible' });
for (const [name, value] of Object.entries({ document: dom, window: win, HTMLElement: Node, getComputedStyle })) Object.defineProperty(globalThis, name, { value, configurable: true });

const node = (value: unknown): Node => value as Node;
const tick = (): Promise<void> => new Promise(resolve => setImmediate(resolve));
const named = (root: Node, name: string): Node[] => root.all().filter(n => n.className.split(' ').includes(name));
const message = (id: string, ts: number, extra: Partial<Message> = {}): Message => ({ ext_msg_id: id, client_msg_id: '', delivery_state: 'committed', ts_ms: ts, sort_key: String(ts).padStart(20, '0'), sender_ext_id: 'alice', text_md: id, plain_fallback: id, ext_tags_json: '', deleted_at_ms: 0, conversation_ext_id: 'a', ...extra } as Message);
const room = (id: string, extra: Partial<Conversation> = {}): Conversation => ({ conversation_ext_id: id, kind: 'group', display_name: id, topic: '', local_last_read_ts_ms: 0, local_last_read_ext_msg_id: '', unread_count: 0, ...extra } as Conversation);
const folder = (id: string, role = ''): Conversation => room(id, { kind: 'mail_folder', folder_role: role });

interface Call { path: string }
function fixture(rows: Record<string, Message[]> = {}) {
  const calls: Call[] = [], held: { path: string; release(value?: unknown): void }[] = [];
  const state = { hold: '', send: async (p: SendPayload): Promise<{ message: Message }> => ({ message: message('server-' + p.client_msg_id, 90, { client_msg_id: p.client_msg_id, conversation_ext_id: p.conversation_ext_id }) }), conversations: [] as Conversation[] };
  const api = {
    plugin: (id: string) => '/' + id, room: (_: string, id: string) => '/room/' + id,
    send: (_: string, p: SendPayload) => state.send(p),
    call: async (path: string, _method = 'GET', _body?: unknown, _signal?: AbortSignal): Promise<unknown> => {
      calls.push({ path });
      const answer = (): unknown => path.includes('/messages') ? { messages: rows[/room\/([^/]+)/.exec(path)![1]!] || [], has_more_older: false } : path.includes('/conversations') ? { conversations: state.conversations } : {};
      if (state.hold && path.includes(state.hold)) return new Promise(resolve => held.push({ path, release: value => resolve(value ?? answer()) }));
      return answer();
    },
  } as unknown as ChatAPI;
  const count = (part: string): number => calls.filter(c => c.path.includes(part)).length;
  const options = (caps: string[] = ['send', 'threads', 'quoted_replies', 'attachments_out']): Omit<RoomOptions, 'room'> => ({ api, plugin: 'p', workspace: 'w', caps: new Set(caps), limits: {}, ctx: { plugin: 'p', mention: () => {}, channel: () => {}, quote: () => {} } });
  const sheet = new Node('div'); sheet.dataset.detailMode = 'overlay'; body.replaceChildren(sheet); dom.activeElement = body; dom.hidden = false; timers.clear();
  return { api, calls, held, state, count, options, sheet };
}
async function chatView(f: ReturnType<typeof fixture>, rooms: Conversation[]) {
  const view = new ChatView(f.options()); f.sheet.append(node(view.host)); view.update(rooms); await tick(); return view;
}
const draft = (pane: RoomPane, text: string): void => { pane.composer.text.value = text; };
const submit = (pane: RoomPane): void => { node(pane.composer.sendButton).onclick!(); };
const fakeFile = (name: string): File => ({ name, size: 3, type: 'text/plain', lastModified: 1 }) as File;

test('chat remount restores active room, drafts, files, quote, scrolls, closed thread and failed attempt', async () => {
  const rows = { a: [message('a1', 10)], b: [message('b-root', 20, { conversation_ext_id: 'b' })] };
  const f = fixture(rows), view = await chatView(f, [room('a'), room('b')]);
  view.pick('b'); await tick();
  const paneB = view.pane!;
  // Failed attempt first: submission clears the composer into the registry.
  f.state.send = async () => { throw new ApiError({ message: 'down', retry_after_ms: 60000 }); };
  draft(paneB, 'boom'); submit(paneB); await tick();
  assert.equal(paneB.attempts.size, 1); assert.equal(paneB.composer.text.value, '');
  // Closed retained thread holding a draft.
  paneB.openThread('b-root'); await tick(); const thread = paneB.threadPane!;
  draft(thread, 'thread draft'); node(thread.timeline).scrollTop = 21; paneB.closeThread();
  assert.equal(paneB.threads.get('b-root'), thread);
  // Active draft with a file and a quote, plus scrolls.
  const file = fakeFile('notes.txt');
  paneB.composer.files = [file]; paneB.composer.updateFiles();
  paneB.composer.quote(rows.b[0]!); draft(paneB, 'draft b');
  node(paneB.timeline).scrollTop = 77; node(view.sidebar).scrollTop = 33;
  // Inactive room draft and scroll (captured into ScrollMemory on suspend).
  view.pick('a'); await tick(); const paneA = view.pane!;
  draft(paneA, 'draft a'); node(paneA.timeline).scrollTop = 55;
  view.pick('b');
  const snap = captureView(view);
  assert.equal(snap.dirty, true); assert.equal(snap.selectedRoom, 'b');
  const attemptID = [...paneB.attempts.keys()][0]!;
  view.dispose();

  const view2 = new ChatView(f.options()); f.sheet.replaceChildren(node(view2.host));
  view2.update([room('a'), room('b')]); await tick();
  const aMessages = f.count('/room/a/messages');
  restoreView(view2, snap); await tick();
  assert.equal(f.count('/room/a/messages'), aMessages, 'restoring the inactive room loads nothing');
  assert.equal(view2.selected, 'b'); assert.equal(view2.pane!.composer.text.value, 'draft b');
  assert.equal(view2.pane!.composer.files[0], file, 'file reference is carried, not copied');
  assert.equal(view2.pane!.composer.reply, 'b-root'); assert.equal(node(view2.pane!.composer.context).hidden, false);
  assert.equal(node(view2.pane!.timeline).scrollTop, 77);
  assert.equal(node(view2.sidebar).scrollTop, 33);
  const restoredA = view2.panes.get('a')!;
  assert.equal(restoredA.composer.text.value, 'draft a'); assert.equal(restoredA.suspended, true);
  const restoredThread = view2.pane!.threads.get('b-root')!;
  assert.equal(restoredThread.composer.text.value, 'thread draft'); assert.equal(restoredThread.suspended, true);
  assert.equal([...view2.retainedPanes()].length, 3, 'room a, room b and its closed thread are retained');
  // Failed attempt survives with its retry horizon and reconciles on ACK.
  const restoredB = view2.pane!;
  assert.equal(restoredB.attempts.get(attemptID)!.payload.text_md, 'boom');
  const retry = named(node(restoredB.host), 'ec-retry')[0]!;
  assert.equal(retry.disabled, true, 'retry horizon is preserved');
  restoredB.attempts.get(attemptID)!.retryAt = 0;
  f.state.send = async p => ({ message: message('acked', 95, { client_msg_id: p.client_msg_id, conversation_ext_id: p.conversation_ext_id }) });
  retry.onclick!(); await tick();
  assert.equal(restoredB.attempts.size, 0); assert.equal(restoredB.rows.some(m => m.ext_msg_id === 'acked'), true);
  // The inactive room kept its scroll for when it is shown again.
  view2.pick('a'); await tick();
  assert.equal(node(restoredA.timeline).scrollTop, 55);
});

test('an in-flight send restores as a retryable failed attempt without duplicating the composer draft', async () => {
  const f = fixture({ a: [] }), view = await chatView(f, [room('a')]);
  const pane = view.pane!, file = fakeFile('inflight.txt');
  let releaseSend!: () => void;
  const gate = new Promise<void>(resolve => { releaseSend = resolve; });
  const ok = f.state.send;
  f.state.send = async p => { await gate; return ok(p); };
  pane.composer.files = [file]; pane.composer.updateFiles(); draft(pane, 'inflight'); submit(pane);
  assert.equal(pane.attempts.size, 1); assert.equal(pane.composer.text.disabled, true);
  const snap = captureView(view);
  const id = [...pane.attempts.keys()][0]!;
  assert.equal(snap.panes[0]!.attempts[0]!.inFlight, true);
  assert.equal(snap.panes[0]!.composer.text, '', 'submitted text belongs to the attempt, not a second draft');
  assert.equal(snap.panes[0]!.composer.files.length, 0);
  assert.equal(snap.dirty, true);
  view.dispose();

  const view2 = new ChatView(f.options()); f.sheet.replaceChildren(node(view2.host));
  view2.update([room('a')]);
  restoreView(view2, snap); await tick();
  const restored = view2.pane!;
  assert.equal(restored.composer.text.value, ''); assert.equal(restored.composer.files.length, 0);
  const attempt = restored.attempts.get(id)!;
  assert.equal(attempt.payload.text_md, 'inflight'); assert.equal(attempt.files[0], file); assert.equal(attempt.retryAt <= Date.now(), true);
  const failed = restored.rows.find(m => m.client_msg_id === id)!;
  assert.equal(failed.delivery_state, 'failed');
  const retry = named(node(restored.host), 'ec-retry')[0]!;
  assert.equal(retry.disabled, false, 'unknown outcome is immediately retryable');
  f.state.send = ok; retry.onclick!(); await tick();
  assert.equal(restored.attempts.size, 0, 'ACK with the same client id settles the attempt');
  assert.equal(view2.hasUnsavedDrafts(), false, 'no phantom draft remains after reconciliation');
  releaseSend(); await tick();
});

test('suspended restore performs no network or activation churn; inactive open thread stays dormant', async () => {
  const rows = { a: [message('a1', 10)], b: [message('b1', 20, { conversation_ext_id: 'b' })] };
  const f = fixture(rows), view = await chatView(f, [room('a'), room('b')]);
  view.pick('b'); await tick(); const paneB = view.pane!;
  draft(paneB, 'draft b'); paneB.openThread('b1'); await tick();
  draft(paneB.threadPane!, 'thread draft'); node(paneB.threadPane!.timeline).scrollTop = 21;
  view.pick('a'); await tick();
  const snap = captureView(view); view.dispose();

  const view2 = new ChatView(f.options()); view2.setActive(false);
  f.sheet.replaceChildren(node(view2.host)); view2.update([room('a'), room('b')]);
  const before = f.calls.length;
  restoreView(view2, snap);
  assert.equal(f.calls.length, before, 'restore while suspended issues no requests');
  assert.equal(view2.panes.get('b')!.composer.text.value, 'draft b');
  assert.equal(view2.panes.get('b')!.threadPane!.composer.text.value, 'thread draft');
  assert.equal(view2.panes.get('b')!.suspended, true);
  const bMessages = f.count('/room/b/messages');
  view2.setActive(true); await tick();
  assert.equal(f.count('/room/b/messages'), bMessages, 'the inactive room and its thread load nothing');
  assert.equal(f.count('/room/a/messages') >= 1, true);
  view2.pick('b'); await tick();
  assert.equal(view2.pane!.threadPane!.composer.text.value, 'thread draft');
  assert.equal(node(view2.pane!.threadPane!.timeline).scrollTop, 21);
  assert.equal(node(view2.pane!.threadHost).parent, node(view2.content), 'open thread panel is back in the content slot');
});

test('mail remount restores selected message, metadata, list and reader scrolls, and the inactive folder draft', async () => {
  const rows = { inbox: [message('m1', 10, { conversation_ext_id: 'inbox' }), message('m2', 20, { conversation_ext_id: 'inbox' })], sent: [] };
  const f = fixture(rows), view = new MailView(f.options(['send'])); f.sheet.append(node(view.host));
  view.update([folder('inbox'), folder('sent', 'sent')]); await tick();
  const pane = view.pane!;
  pane.selectedMessage = 'm1'; pane.render();
  pane.composer.metaInputs.get('to')!.value = 'bob@example.com';
  pane.composer.metaInputs.get('subject')!.value = 'Hi';
  pane.composer.metaInputs.get('in_reply_to')!.value = 'm1';
  draft(pane, 'hello');
  node(pane.mailList).scrollTop = 66; node(pane.reader).scrollTop = 44;
  view.pick('sent'); await tick();
  view.pane!.composer.metaInputs.get('subject')!.value = 'sent draft'; draft(view.pane!, 'body');
  view.pick('inbox');
  const snap = captureView(view);
  assert.equal(snap.dirty, true); assert.equal(snap.mail, true); assert.equal(snap.selectedRoom, 'inbox');
  view.dispose();

  const view2 = new MailView(f.options(['send'])); f.sheet.replaceChildren(node(view2.host));
  view2.update([folder('inbox'), folder('sent', 'sent')]);
  const sentMessages = f.count('/room/sent/messages');
  restoreView(view2, snap); await tick(); runTimers(); await tick();
  assert.equal(f.count('/room/sent/messages'), sentMessages, 'restoring the inactive folder loads nothing');
  const restored = view2.pane!;
  assert.equal(restored.selectedMessage, 'm1');
  assert.equal(restored.composer.metaInputs.get('to')!.value, 'bob@example.com');
  assert.equal(restored.composer.metaInputs.get('subject')!.value, 'Hi');
  assert.equal(restored.composer.metaInputs.get('in_reply_to')!.value, 'm1');
  assert.equal(restored.composer.text.value, 'hello');
  assert.equal(node(restored.mailList).scrollTop, 66);
  assert.equal(node(restored.reader).scrollTop, 44);
  assert.equal(view2.panes.get('sent')!.composer.metaInputs.get('subject')!.value, 'sent draft');
  assert.equal(view2.panes.get('sent')!.suspended, true);
});

test('mail in-flight capture suppresses only exact submitted fields at the origin composer, preserving fresh edits and unrelated drafts', async () => {
  const rows = {
    inbox: [message('m1', 10, { conversation_ext_id: 'inbox' }), message('m2', 20, { conversation_ext_id: 'inbox', sender_ext_id: 'erin@example.com', mail_meta: { subject: 'Fresh subject', to: [] } })],
    sent: [], archive: [],
  };
  const f = fixture(rows), view = new MailView(f.options(['send', 'quoted_replies', 'attachments_out'])); f.sheet.append(node(view.host));
  view.update([folder('inbox'), folder('sent', 'sent'), folder('archive')]); await tick();
  view.pick('archive'); await tick();
  draft(view.pane!, 'archive draft'); view.pane!.composer.metaInputs.get('subject')!.value = 'archive subject';
  view.pick('inbox'); await tick();
  const inbox = view.pane!, file = fakeFile('inflight.txt');
  inbox.composer.metaInputs.get('to')!.value = 'bob@example.com';
  inbox.composer.metaInputs.get('cc')!.value = 'carol@example.com';
  inbox.composer.metaInputs.get('subject')!.value = 'Hi';
  inbox.composer.metaInputs.get('bcc')!.value = 'dan@example.com';
  inbox.composer.metaInputs.get('in_reply_to')!.value = 'm1';
  inbox.composer.files = [file]; inbox.composer.updateFiles(); draft(inbox, 'hello sent');
  let releaseSend!: () => void;
  const gate = new Promise<void>(resolve => { releaseSend = resolve; });
  const ok = f.state.send;
  f.state.send = async p => { await gate; return ok(p); };
  submit(inbox); await tick();
  const sentPane = view.panes.get('sent')!;
  assert.equal(view.selected, 'sent', 'the send is routed through Sent');
  assert.equal(sentPane.attempts.size, 1);
  assert.equal(inbox.composer.text.disabled, true, 'origin composer stays disabled while pending');
  assert.equal(inbox.composer.text.value, 'hello sent');
  // Fresh edits started from the origin while the send is in flight.
  inbox.composer.quote(rows.inbox[0]!);
  inbox.composer.mailReply(rows.inbox[1]!);
  const snap = captureView(view);
  const inboxSnap = snap.panes.find(p => p.roomId === 'inbox')!;
  assert.equal(inboxSnap.composer.text, '', 'submitted text belongs to the Sent attempt');
  assert.equal(inboxSnap.composer.files.length, 0);
  assert.equal(inboxSnap.composer.meta['cc'], ''); assert.equal(inboxSnap.composer.meta['bcc'], '');
  assert.equal(inboxSnap.composer.meta['subject'], 'Fresh subject', 'fresh metadata edit is preserved');
  assert.equal(inboxSnap.composer.meta['to'], 'erin@example.com');
  assert.equal(inboxSnap.composer.meta['in_reply_to'], 'm2');
  assert.equal(inboxSnap.composer.reply, 'm1', 'fresh quote is preserved');
  assert.equal(inboxSnap.composer.replyText, 'm1');
  assert.equal(inboxSnap.dirty, true, 'only because of the fresh edits');
  const sentSnap = snap.panes.find(p => p.roomId === 'sent')!;
  assert.equal(sentSnap.attempts.length, 1); assert.equal(sentSnap.attempts[0]!.inFlight, true);
  assert.equal(sentSnap.attempts[0]!.payload.text_md, 'hello sent');
  assert.equal(sentSnap.attempts[0]!.payload.mail_meta!.subject, 'Hi');
  assert.deepEqual(sentSnap.attempts[0]!.payload.mail_meta!.to, ['bob@example.com']);
  assert.equal(sentSnap.attempts[0]!.files[0], file);
  const archiveSnap = snap.panes.find(p => p.roomId === 'archive')!;
  assert.equal(archiveSnap.composer.text, 'archive draft', 'unrelated draft is untouched');
  assert.equal(archiveSnap.composer.meta['subject'], 'archive subject');
  releaseSend(); await tick(); await tick();
  assert.equal(inbox.composer.text.value, ''); assert.equal(inbox.composer.files.length, 0);
  assert.equal(inbox.composer.metaInputs.get('cc')!.value, ''); assert.equal(inbox.composer.metaInputs.get('bcc')!.value, '');
  assert.equal(inbox.composer.metaInputs.get('subject')!.value, 'Fresh subject', 'ACK does not erase the fresh edit');
  assert.equal(inbox.composer.reply, 'm1');
  assert.equal(sentPane.attempts.size, 0);
  view.dispose();

  const view2 = new MailView(f.options(['send', 'quoted_replies', 'attachments_out'])); f.sheet.replaceChildren(node(view2.host));
  view2.update([folder('inbox'), folder('sent', 'sent'), folder('archive')]);
  restoreView(view2, snap); await tick();
  const restoredInbox = view2.panes.get('inbox')!;
  assert.equal(restoredInbox.composer.text.value, ''); assert.equal(restoredInbox.composer.files.length, 0);
  assert.equal(restoredInbox.composer.metaInputs.get('subject')!.value, 'Fresh subject');
  assert.equal(restoredInbox.composer.metaInputs.get('cc')!.value, '');
  assert.equal(restoredInbox.composer.reply, 'm1');
  assert.equal(view2.panes.get('archive')!.composer.text.value, 'archive draft');
  const restoredSent = view2.panes.get('sent')!;
  assert.equal(restoredSent.attempts.size, 1, 'the in-flight attempt is restored once, on Sent');
  const attempt = [...restoredSent.attempts.values()][0]!; attempt.retryAt = 0;
  await restoredSent.sendAttempt(attempt); await tick();
  assert.equal(restoredSent.attempts.size, 0);
  assert.equal(restoredInbox.composer.text.value, '');
  assert.equal(restoredInbox.composer.metaInputs.get('subject')!.value, 'Fresh subject');
});

test('mail cross-folder failure leaves the Sent attempt owning the submitted values, not a second origin draft', async () => {
  const f = fixture({ inbox: [], sent: [] }), view = new MailView(f.options(['send', 'attachments_out'])); f.sheet.append(node(view.host));
  view.update([folder('inbox'), folder('sent', 'sent')]); await tick();
  const inbox = view.pane!, file = fakeFile('failed.txt'), ok = f.state.send;
  inbox.composer.metaInputs.get('to')!.value = 'bob@example.com';
  inbox.composer.metaInputs.get('subject')!.value = 'Hi';
  inbox.composer.files = [file]; inbox.composer.updateFiles(); draft(inbox, 'will fail');
  f.state.send = async () => { throw new ApiError({ message: 'down', retry_after_ms: 60000 }); };
  submit(inbox); await tick(); await tick();
  const sentPane = view.panes.get('sent')!;
  assert.equal(sentPane.attempts.size, 1);
  assert.equal(inbox.composer.text.value, '', 'settled failure clears the origin into the attempt');
  assert.equal(inbox.composer.files.length, 0);
  assert.equal(inbox.composer.metaInputs.get('to')!.value, '');
  assert.equal(inbox.composer.metaInputs.get('subject')!.value, '');
  assert.equal(view.hasUnsavedDrafts(), true, 'the failed attempt still blocks leaving');
  const id = [...sentPane.attempts.keys()][0]!;
  const snap = captureView(view); view.dispose();
  const inboxSnap = snap.panes.find(p => p.roomId === 'inbox')!;
  assert.equal(inboxSnap.composer.text, ''); assert.equal(inboxSnap.composer.dirty, false);
  assert.equal(inboxSnap.composer.meta['to'], ''); assert.equal(inboxSnap.composer.meta['subject'], '');
  const sentSnap = snap.panes.find(p => p.roomId === 'sent')!;
  assert.equal(sentSnap.attempts.length, 1);
  assert.equal(sentSnap.attempts[0]!.payload.client_msg_id, id);
  assert.equal(sentSnap.attempts[0]!.payload.text_md, 'will fail');
  assert.equal(sentSnap.attempts[0]!.inFlight, false);

  const view2 = new MailView(f.options(['send', 'attachments_out'])); f.sheet.replaceChildren(node(view2.host));
  view2.update([folder('inbox'), folder('sent', 'sent')]);
  restoreView(view2, snap); await tick();
  const restoredInbox = view2.panes.get('inbox')!, restoredSent = view2.panes.get('sent')!;
  assert.equal(restoredInbox.composer.text.value, ''); assert.equal(restoredInbox.composer.files.length, 0);
  assert.equal(restoredInbox.composer.metaInputs.get('subject')!.value, '');
  assert.equal(restoredSent.attempts.size, 1);
  assert.equal(view2.hasUnsavedDrafts(), true);
  f.state.send = ok;
  const attempt = restoredSent.attempts.get(id)!; attempt.retryAt = 0;
  await restoredSent.sendAttempt(attempt); await tick();
  assert.equal(restoredSent.attempts.size, 0);
  assert.equal(view2.hasUnsavedDrafts(), false, 'retry ACK leaves neither attempt nor resurrected draft');
});

test('a hidden mail reply target alone is not dirty and restores without phantom dirty', async () => {
  const f = fixture({ inbox: [] }), view = new MailView(f.options(['send'])); f.sheet.append(node(view.host));
  view.update([folder('inbox')]); await tick();
  view.pane!.composer.metaInputs.get('in_reply_to')!.value = 'm1';
  const snap = captureView(view);
  assert.equal(snap.dirty, false);
  view.dispose();
  const view2 = new MailView(f.options(['send'])); f.sheet.replaceChildren(node(view2.host));
  view2.update([folder('inbox')]); restoreView(view2, snap); await tick();
  assert.equal(view2.pane!.composer.metaInputs.get('in_reply_to')!.value, 'm1');
  assert.equal(view2.hasUnsavedDrafts(), false);
});

test('missing rooms: dirty state is orphaned and reachable, clean state is not resurrected', async () => {
  const f = fixture({ a: [], b: [] }), view = await chatView(f, [room('a'), room('b')]);
  view.pick('b'); await tick(); draft(view.pane!, 'in b');
  draft(view.panes.get('a')!, 'keep me');
  const snap = captureView(view); view.dispose();

  const view2 = new ChatView(f.options()); f.sheet.replaceChildren(node(view2.host));
  view2.update([room('b')]); restoreView(view2, snap); await tick();
  assert.equal(view2.selected, 'b');
  assert.equal(view2.panes.get('a')!.composer.text.value, 'keep me', 'dirty departed room stays reachable');
  assert.equal(view2.rooms.some(c => c.conversation_ext_id === 'a' && c.is_archived), true);
  assert.equal(view2.hasUnsavedDrafts(), true);
  draft(view2.panes.get('a')!, ''); view2.update([room('b')]);
  assert.equal(view2.panes.has('a'), false, 'settling the orphan lets the next update drop it');

  const f2 = fixture({ a: [], b: [] }), clean = await chatView(f2, [room('a'), room('b')]);
  clean.pick('b'); await tick(); clean.pick('a');
  const cleanSnap = captureView(clean); clean.dispose();
  const view3 = new ChatView(f2.options()); f2.sheet.replaceChildren(node(view3.host));
  view3.update([room('a')]); restoreView(view3, cleanSnap); await tick();
  assert.equal(view3.panes.has('b'), false, 'clean departed room creates no phantom pane');
  assert.equal(view3.selected, 'a'); assert.equal(view3.hasUnsavedDrafts(), false);
});

test('restore before the first load completes keeps scroll and selected mail across the async boundary', async () => {
  const rows = { inbox: [message('m1', 10, { conversation_ext_id: 'inbox' }), message('m2', 20, { conversation_ext_id: 'inbox' })] };
  const f = fixture(rows), view = new MailView(f.options(['send'])); f.sheet.append(node(view.host));
  view.update([folder('inbox')]); await tick();
  view.pane!.selectedMessage = 'm1'; view.pane!.render();
  node(view.pane!.reader).scrollTop = 44; node(view.pane!.mailList).scrollTop = 66;
  draft(view.pane!, 'later');
  const snap = captureView(view); view.dispose();

  const view2 = new MailView(f.options(['send'])); f.sheet.replaceChildren(node(view2.host));
  f.state.hold = '/messages';
  view2.update([folder('inbox')]);
  restoreView(view2, snap);
  assert.equal(view2.pane!.selectedMessage, 'm1', 'selection is installed before rows arrive');
  f.state.hold = ''; for (const h of [...f.held]) h.release(); f.held.length = 0;
  await tick();
  assert.equal(view2.pane!.selectedMessage, 'm1');
  assert.equal(node(view2.pane!.reader).scrollTop, 44);
  assert.equal(node(view2.pane!.mailList).scrollTop, 66);
  assert.equal(view2.pane!.composer.text.value, 'later');
});

test('narrow chat restores the timeline pane instead of falling back to the room list', async () => {
  const f = fixture({ a: [message('a1', 10)] }), view = await chatView(f, [room('a')]);
  view.setNarrow(true); view.pick('a'); await tick();
  node(view.pane!.timeline).scrollTop = 88;
  const snap = captureView(view); view.dispose();

  const view2 = new ChatView(f.options()); f.sheet.replaceChildren(node(view2.host));
  view2.setNarrow(true); view2.update([room('a')]);
  restoreView(view2, snap); await tick();
  assert.equal(node(view2.host).dataset.chatPane, 'timeline');
  assert.equal(view2.pane!.suspended, false);
  assert.equal(node(view2.pane!.timeline).scrollTop, 88);
  assert.equal(f.count('/room/a/messages') >= 1, true);
});
