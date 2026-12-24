import { test } from 'node:test';
import type { TestContext } from 'node:test';
import assert from 'node:assert/strict';
import { createGlobalDocking } from '../global-docking.ts';
import type { GlobalDockingBridge } from '../global-docking.ts';
import type { DockKind } from '../lib/global-docking-contract.ts';
import { ChatAPI, userDirectory } from './api.ts';
import type { Conversation, Drawer, Message, Plugin } from './api.ts';
import { ChatView } from './chat-view.ts';
import { MailView } from './mail-view.ts';
import type { RoomPane } from './chat-view.ts';
import type { ExtDockHub } from './hub.ts';
import type { TargetController } from './controller.ts';

// The hub runs against the production docking core. Only the gallery around
// that core, the network, layout and the DOM are stand-ins.

type Listener = { type: string; run(event: Event): void; signal?: AbortSignal };
class Emitter {
  listeners: Listener[] = [];
  addEventListener(type: string, run: (event: Event) => void, options?: boolean | AddEventListenerOptions): void {
    const signal = typeof options === 'object' ? options.signal : undefined; this.listeners.push({ type, run, ...(signal ? { signal } : {}) });
    signal?.addEventListener('abort', () => this.removeEventListener(type, run));
  }
  removeEventListener(type: string, run: (event: Event) => void): void { this.listeners = this.listeners.filter(l => l.type !== type || l.run !== run); }
  emit(type: string, detail: object = {}): void {
    const event = { type, preventDefault() {}, stopImmediatePropagation() {}, ...detail } as unknown as Event;
    for (const l of [...this.listeners]) if (l.type === type) l.run(event);
  }
}

class FakeNode extends Emitter {
  children: FakeNode[] = []; parent: FakeNode | null = null; dataset: Record<string, string> = {}; attributes = new Map<string, string>();
  // Every node whose attributes, children or text were written.
  static writes: FakeNode[] = [];
  className = ''; id = ''; text = ''; value = ''; hidden = false; off = false; inert = false; scroll = 0; scrollHeight = 500; width = 780;
  onclick: (() => void) | null = null; onclose: (() => void) | null = null; readonly tag: string; readonly nodeType = 1;
  readonly style = { display: '', values: new Map<string, string>(), setProperty(name: string, value: string): void { this.values.set(name, value); } };
  readonly classList = {
    add: (...names: string[]): void => { this.className = [...new Set([...this.className.split(' ').filter(Boolean), ...names])].join(' '); },
    remove: (...names: string[]): void => { this.className = this.className.split(' ').filter(name => !names.includes(name)).join(' '); },
    toggle: (name: string, on: boolean): void => { if (on) this.classList.add(name); else this.classList.remove(name); },
  };
  constructor(tag: string, text = '') { super(); this.tag = tag; this.text = text; }
  // Chromium moves focus off a control that becomes disabled.
  get disabled(): boolean { return this.off; }
  set disabled(off: boolean) { this.off = off; if (off) this.blur(); }
  get ownerDocument(): FakeDocument { return doc; }
  get isConnected(): boolean { let n: FakeNode = this; while (n.parent) n = n.parent; return n === html; }
  get parentElement(): FakeNode | null { return this.parent; }
  get parentNode(): FakeNode | null { return this.parent; }
  get childNodes(): FakeNode[] { return this.children; }
  get firstElementChild(): FakeNode | null { return this.children[0] ?? null; }
  get lastElementChild(): FakeNode | null { return this.children.at(-1) ?? null; }
  get childElementCount(): number { return this.children.length; }
  get nextElementSibling(): FakeNode | null { return this.parent?.children[this.parent.children.indexOf(this) + 1] ?? null; }
  get textContent(): string { return this.text + this.children.map(n => n.textContent).join(''); }
  set textContent(text: string) { this.replaceChildren(); if (text) FakeNode.writes.push(this); this.text = text; }
  // A detached element has no scroll offset, and detaching resets it.
  get scrollTop(): number { return this.isConnected ? this.scroll : 0; }
  set scrollTop(top: number) { if (this.isConnected) this.scroll = top; }
  all(): FakeNode[] { return [this, ...this.children.flatMap(n => n.all())]; }
  contains(node: FakeNode | null): boolean { for (let n = node; n; n = n.parent) if (n === this) return true; return false; }
  detach(): void {
    if (!this.parent) return;
    FakeNode.writes.push(this.parent); if (this.contains(doc.activeElement)) doc.activeElement = body;
    this.parent.children.splice(this.parent.children.indexOf(this), 1); this.parent = null; for (const n of this.all()) n.scroll = 0;
  }
  insertBefore(node: FakeNode, before: FakeNode | null): void {
    FakeNode.writes.push(this); node.detach(); node.parent = this; const at = before ? this.children.indexOf(before) : -1;
    if (at < 0) this.children.push(node); else this.children.splice(at, 0, node);
  }
  append(...nodes: FakeNode[]): void { for (const node of nodes) this.insertBefore(node, null); }
  appendChild(node: FakeNode): FakeNode { this.append(node); return node; }
  prepend(...nodes: FakeNode[]): void { for (const node of nodes.reverse()) this.insertBefore(node, this.children[0] ?? null); }
  replaceChildren(...nodes: FakeNode[]): void { for (const node of [...this.children]) node.detach(); this.text = ''; this.append(...nodes); }
  replaceWith(node: FakeNode): void { const { parent } = this, next = this.nextElementSibling; this.detach(); parent!.insertBefore(node, next); }
  remove(): void { this.detach(); }
  setAttribute(name: string, value: string): void { FakeNode.writes.push(this); this.attributes.set(name, value); }
  getAttribute(name: string): string | null { return this.attributes.get(name) ?? null; }
  hasAttribute(name: string): boolean { return this.attributes.has(name); }
  removeAttribute(name: string): void { this.attributes.delete(name); }
  matches(selector: string): boolean {
    return selector.split(',').some(part => {
      const last = part.trim().split(/[\s>]+/).at(-1)!, tag = /^[a-z]+/.exec(last)?.[0];
      if (tag && tag !== this.tag) return false;
      return [...last.matchAll(/([#.])([\w-]+)|\[([\w-]+)(?:=([^\]]+))?\]/g)].every(([, mark, name, attribute, value]) => {
        if (mark === '#') return this.id === name;
        if (mark === '.') return this.className.split(' ').includes(name!);
        const key = attribute!.replace(/^data-/, '').replace(/-([a-z])/g, (_, c: string) => c.toUpperCase());
        const actual = attribute!.startsWith('data-') ? this.dataset[key] : this.attributes.get(attribute!) ?? (this as unknown as Record<string, string | undefined>)[attribute!];
        return value === undefined ? actual !== undefined : actual === value.replace(/^["']|["']$/g, '');
      });
    });
  }
  closest(selector: string): FakeNode | null { for (let n: FakeNode | null = this; n; n = n.parent) if (n.matches(selector)) return n; return null; }
  querySelectorAll(selector: string): FakeNode[] { return this.all().filter(n => n !== this && n.matches(selector)); }
  querySelector(selector: string): FakeNode | null { return this.querySelectorAll(selector)[0] ?? null; }
  getBoundingClientRect(): object { return { top: 0, bottom: 100, left: 0, right: this.width, width: this.width, height: 100 }; }
  getClientRects(): object[] { return this.isConnected && !this.hidden ? [{}] : []; }
  focus(): void { if (this.isConnected) doc.activeElement = this; }
  showPopover(): void { /* Browser top layer. */ }
  hidePopover(): void { /* Browser top layer. */ }
  scrollIntoView(): void { /* No layout. */ }
  setSelectionRange(): void { /* No text selection. */ }
  blur(): void { if (doc.activeElement === this) doc.activeElement = body; }
  showModal(): void { this.setAttribute('open', ''); }
  close(): void { this.removeAttribute('open'); this.onclose?.(); }
  dispatchEvent(event: Event): boolean {
    (this as unknown as Record<string, ((event: Event) => void) | undefined>)['on' + event.type]?.(event);
    for (let n: FakeNode | null = this; n; n = event.bubbles ? n.parent : null) for (const l of [...n.listeners]) if (l.type === event.type) l.run(event);
    return true;
  }
}

const html = new FakeNode('html'), body = new FakeNode('body'); html.append(body);
class FakeDocument extends Emitter {
  readonly documentElement = html; readonly body = body; activeElement: FakeNode = body; hidden = false;
  hasFocus(): boolean { return true; }
  createElement(tag: string): FakeNode { return new FakeNode(tag); }
  createElementNS(_: string, tag: string): FakeNode { return new FakeNode(tag); }
  createTextNode(text: string): FakeNode { return new FakeNode('text', text); }
  getElementById(id: string): FakeNode | null { return html.all().find(n => n.id === id) ?? null; }
  querySelector(selector: string): FakeNode | null { return html.querySelector(selector); }
  querySelectorAll(selector: string): FakeNode[] { return html.querySelectorAll(selector); }
  dispatchEvent(event: Event): boolean { this.emit(event.type, { detail: (event as CustomEvent).detail }); return true; }
}
const doc = new FakeDocument();

const timers = new Map<number, () => void>(); let timerID = 0;
class FakeWindow extends Emitter {
  readonly document = doc; readonly crypto = crypto; readonly innerHeight = 900; readonly console = console;
  readonly wsT = (key: string): string => key;
  readonly WsHoldConfirm = { attach: (n: FakeNode, o: { onConfirm(): void }): void => { n.onclick = () => o.onConfirm(); } };
  WsCards: unknown; WsGalLaunch: unknown; WsExtChat?: { close(): void }; ExtDockHub?: { hasUnsavedDrafts(): boolean };
  get top(): this { return this; }
  setTimeout(run: () => void): number { timers.set(++timerID, run); return timerID; }
  clearTimeout(id: number): void { timers.delete(id); }
}
const win = new FakeWindow();

class FakeResizeObserver {
  static live = new Set<FakeResizeObserver>();
  readonly targets = new Set<FakeNode>(); readonly report: (entries: object[]) => void;
  constructor(report: (entries: object[]) => void) { this.report = report; }
  observe(node: FakeNode): void { this.targets.add(node); FakeResizeObserver.live.add(this); }
  disconnect(): void { this.targets.clear(); FakeResizeObserver.live.delete(this); }
}
const observed = (node: FakeNode): boolean => [...FakeResizeObserver.live].some(o => o.targets.has(node));
const measure = (node: FakeNode, width: number): void => {
  node.width = width; for (const o of [...FakeResizeObserver.live]) if (o.targets.has(node)) o.report([{ target: node, contentRect: { width } }]);
};

class FakeEventSource extends Emitter {
  static all: FakeEventSource[] = [];
  closed = false; onopen: (() => void) | null = null;
  constructor() { super(); FakeEventSource.all.push(this); }
  close(): void { this.closed = true; }
  send(kind: string, payload: Record<string, unknown> = {}, plugin = 'p'): void { this.emit(kind, { data: JSON.stringify({ plugin_id: plugin, payload }) }); }
}

const storage = new Map<string, string>();
for (const [name, value] of Object.entries({
  document: doc, window: win, HTMLElement: FakeNode, Element: FakeNode, Node: FakeNode, ResizeObserver: FakeResizeObserver, EventSource: FakeEventSource, CSS: { escape: (text: string) => text },
  localStorage: { getItem: (key: string) => storage.get(key) ?? null, setItem: (key: string, value: string) => { storage.set(key, value); } },
})) Object.defineProperty(globalThis, name, { value, configurable: true });
const { dormantCap, ExtDockHub: Hub } = await import('./hub.ts');
const { ensureMailIcon } = await import('./docking.ts');

const node = (value: unknown): FakeNode => value as FakeNode;
const drain = async (): Promise<void> => { for (let i = 0; i < 8; i++) await new Promise<void>(resolve => setImmediate(resolve)); };
const press = (n: FakeNode | null): void => { assert(n, 'missing control'); assert(!n.disabled); doc.emit('click', { target: n }); n.onclick!(); };

const drawer = (id: string, extra: Partial<Drawer> = {}): Drawer => ({ drawer_id: id, plugin_id: 'p', domain: 'chat', workspace_ext_id: 'w', label: id, accent: 'blue', hidden: false, plugin_status: 'running', auth_state: 'connected', unread_count: 0, unread_mention_count: 0, workspace_removed: false, ...extra });
const plugin = (extra: Partial<Plugin> = {}): Plugin => ({ plugin_id: 'p', name: 'P', domains: ['chat', 'mail'], capabilities: ['chat', 'mail', 'dm', 'send', 'user_directory'], capabilities_known: true, limits: {}, status: 'running', enabled: true, ...extra });
const room = (id: string, extra: Partial<Conversation> = {}): Conversation => ({ conversation_ext_id: id, kind: 'dm', display_name: id, topic: '', local_last_read_ts_ms: 0, local_last_read_ext_msg_id: '', unread_count: 0, ...extra } as Conversation);
const message = (id: string, ts: number): Message => ({ ext_msg_id: id, client_msg_id: '', delivery_state: 'committed', ts_ms: ts, sort_key: String(ts).padStart(20, '0'), sender_ext_id: 'alice', text_md: id, plain_fallback: id, ext_tags_json: '', deleted_at_ms: 0, conversation_ext_id: 'a' } as Message);

type Panel = Parameters<GlobalDockingBridge['apply']>[0]['panels'][number];
type Mutation = Parameters<GlobalDockingBridge['post']>[0];

// A real gallery card has a title bar above its body.
function card(shell: FakeNode): FakeNode {
  const [inner, bar, name, kind, acts, close] = ['div', 'div', 'span', 'span', 'span', 'button'].map(tag => new FakeNode(tag)) as [FakeNode, FakeNode, FakeNode, FakeNode, FakeNode, FakeNode];
  inner.className = 'bc-in'; bar.className = 'bc-hd'; kind.className = 'bc-kind'; acts.className = 'bc-acts'; close.className = 'ibtn';
  acts.append(close); bar.append(name, kind, acts); inner.append(bar, shell); return inner;
}

// The gallery around the core: page shells, a catalog and the page picker.
function gallery(saved: Panel[], titled = false) {
  const shells = new Map<string, FakeNode>(), pickers = new Map<string, { label: string; kind: string }>(), writes: Mutation[] = [], kinds: string[] = [], icons: string[] = [];
  const state = { active: null as string | null, panels: [] as Panel[], rev: -1, writable: true, gate: Promise.resolve() };
  let server = structuredClone(saved), rev = 0;
  win.WsGalLaunch = { register: (entry: { id: string; label: string; kind: string }) => { pickers.set(entry.id, entry); }, unregister: (id: string) => { pickers.delete(id); } };
  const drop = (id: string): void => { shells.get(id)?.remove(); shells.delete(id); if (state.active === id) state.active = null; };
  const apply: GlobalDockingBridge['apply'] = snapshot => {
    if (snapshot.rev < state.rev || dock.intercept(snapshot)) return;
    state.rev = snapshot.rev; state.panels = structuredClone([...snapshot.panels, ...dock.retain(snapshot.panels)]);
    for (const id of [...shells.keys()]) if (!state.panels.some(p => p.id === id)) drop(id);
    for (const { id } of state.panels) if (!shells.has(id)) { const shell = new FakeNode('section'); shells.set(id, shell); body.append(titled ? card(shell) : shell); }
    dock.reconcile();
  };
  const dock = createGlobalDocking(win as unknown as Window, {
    rev: () => state.rev, panels: () => state.panels, body: id => (shells.get(id) ?? null) as unknown as HTMLElement | null,
    placeholder(id) { shells.get(id)!.replaceChildren(new FakeNode('unavailable')); }, apply,
    async post(payload) {
      const change = structuredClone(payload); writes.push(change); await state.gate; let panel: Panel | undefined;
      if (change.action === 'add') { panel = { id: change.id!, kind: change.kind, data: change.data, ...(change.title ? { title: change.title } : {}) }; server.push(panel); }
      else if (change.action === 'remove') server = server.filter(p => p.id !== change.id);
      return { rev: ++rev, panels: structuredClone(server), ok: true, writable: true, ...(panel ? { panel } : {}) };
    },
    read: async () => ({ rev, panels: structuredClone(server) }),
    dismiss(id) { state.panels = state.panels.filter(p => p.id !== id); drop(id); dock.reconcile(); },
    show(id) { if (!shells.has(id)) return false; state.active = id; return true; },
    ready: async () => true, allowed: () => true, writable: () => state.writable, active: () => state.active, epoch: () => 1,
  });
  win.WsCards = { ...dock, gallery: () => dock, registerGlobalKind: (kind: DockKind, adapter: Parameters<typeof dock.registerGlobalKind>[1]) => { kinds.push(kind); icons.push(adapter.icon ?? ''); return dock.registerGlobalKind(kind, adapter); } };
  apply({ rev: 0, panels: structuredClone(saved) });
  return { dock, shells, pickers, writes, kinds, icons, state, saved: () => structuredClone(server), activate: (id: string | null) => { state.active = id; dock.syncVisibility(); } };
}

interface Options { drawers?: Drawer[]; plugins?: Plugin[]; rooms?: Conversation[]; saved?: Panel[]; standalone?: boolean; titled?: boolean; oldGallery?: boolean }
async function fixture(t: TestContext, options: Options = {}) {
  body.replaceChildren(); doc.listeners = []; win.listeners = []; doc.hidden = false; doc.activeElement = body; html.attributes.clear();
  timers.clear(); storage.clear(); FakeEventSource.all = []; FakeResizeObserver.live.clear(); win.WsCards = win.WsGalLaunch = undefined;
  const handles = new FakeNode('div'), add = new FakeNode('button'); handles.id = 'tkhandles'; add.id = 'tkadd'; handles.append(add); body.append(handles);
  const cards = options.standalone ? null : gallery(options.saved ?? [], options.titled);
  // Assets from before the card menu took items from a docked view.
  if (options.oldGallery) delete (win.WsCards as { refreshGlobalMenu?: unknown }).refreshGlobalMenu;
  const net = {
    drawers: options.drawers ?? [drawer('d1')], plugins: options.plugins ?? [plugin()], rooms: options.rooms ?? [room('a'), room('b')],
    workspaces: [{ workspace_ext_id: 'w', display_name: 'W' }], messages: { a: [message('one', 10)] } as Record<string, Message[]>, limits: {} as object,
    service: { status: 'running', auth_state: 'connected' }, hits: [] as Message[], calls: [] as string[], hold: '', held: [] as { path: string; release(): void }[], fail: '', unread: 0,
  };
  const drafts = new Map<string, Record<string, unknown>>();
  const answerMail = (method: string, path: string, body: unknown): unknown => {
    const url = new URL('http://t' + path), [, , area = '', id = '', action = ''] = url.pathname.split('/'), input = typeof body === 'string' ? JSON.parse(body) as Record<string, unknown> : {};
    if (area === 'folders') return { folders: [{ folder_ext_id: 'inbox', folder_role: 'inbox', name: 'Inbox', total_count: 1, unread_count: net.unread, draft_count: 0, agent_read_opt_in: false, mail: true, mail_triage: true }] };
    const mail = { ext_msg_id: 'm1', folder_ext_id: 'inbox', thread_root_id: 't1', sent_at: '2026-12-01T00:00:00Z', sender_name: 'Ann', sender_email: 'ann@example.com', subject: 'Plan', text_md: 'hello', has_attachments: false, size_bytes: 1, is_starred: false, is_unread: false, server_state: 'live' };
    if (area === 'threads') return id ? { messages: id === 't1' ? [mail] : [] } : { threads: [{ thread_id: 't1', message_count: 1, unread_count: 0, total_size_bytes: 1, has_attachments: false, is_starred: false, server_state: 'live', latest_ext_msg_id: 'm1', latest_sent_at: mail.sent_at, subject: 'Plan', sender_name: 'Ann' }] };
    if (area !== 'drafts') return {};
    if (!id && method === 'GET') return { drafts: [...drafts.values()] };
    if (action === 'send') { drafts.delete(id); return {}; }
    const old = drafts.get(id) ?? { draft_id: 'd' + (drafts.size + 1), revision: 0, origin: 'human', tab_open: true, has_notice_dot: false, to: [], cc: [], bcc: [], subject: '', body: '', attachments: [], ai_edited: false, has_pending_ai: false, updated_at: '' };
    if (method === 'GET') return { draft: old };
    const draft = { ...old, ...input, revision: Number(old.revision) + 1 }; drafts.set(String(old.draft_id), draft); return { draft };
  };
  const answer = (method: string, path: string, body: unknown): unknown => {
    if (method === 'DELETE') { const id = path.split('/').at(-1); net.drawers = net.drawers.filter(d => d.drawer_id !== id); return {}; }
    if (method === 'POST' && path.endsWith('/messages')) {
      const conv = /conversations\/([^/]+)\/messages$/.exec(path)![1]!;
      const payload = body instanceof FormData ? String(body.get('payload')) : String(body);
      const sent = { ...message('sent', 99), conversation_ext_id: conv, client_msg_id: (JSON.parse(payload) as { client_msg_id: string }).client_msg_id };
      (net.messages[conv] ??= []).push(sent); return { message: sent };
    }
    if (path.includes('/users?')) return { users: [{ ext_user_id: 'ann', display_name: 'Ann', email: 'ann@example.com' }] };
    if (path.startsWith('/mail/')) return answerMail(method, path, body);
    if (path.startsWith('/search?')) return { hits: net.hits };
    if (path.endsWith('/open-dm')) { net.rooms = [...net.rooms, room('new-dm')]; return { conversation: { conv_id: 'new-dm' } }; }
    if (path.endsWith('/drawers')) return { drawers: net.drawers, available_plugins: net.plugins };
    if (path.endsWith('/workspaces')) return { workspaces: net.workspaces, capabilities: net.plugins[0]?.capabilities ?? [], limits: net.limits, ...net.service };
    if (path.includes('/conversations?')) return { conversations: net.rooms };
    const messages = /conversations\/([^/]+)\/messages/.exec(path); if (messages) return { messages: net.messages[messages[1]!] ?? [], has_more_older: false };
    return {};
  };
  const api = new ChatAPI((async (input: string, init: RequestInit) => {
    const path = input.replace('/api/ext/chat', ''), method = init.method ?? 'GET'; net.calls.push(method + ' ' + path);
    if (net.fail && path.includes(net.fail)) throw new Error('offline');
    const value = structuredClone(answer(method, path, init.body));
    if (net.hold && path.includes(net.hold)) await new Promise<void>(release => { net.held.push({ path, release }); });
    return { ok: true, status: 200, json: async () => value };
  }) as unknown as typeof fetch);
  const hub: ExtDockHub = new Hub(handles as unknown as HTMLElement, api);
  t.after(() => { hub.dispose(); cards?.dock.dispose(); });
  await drain();
  const count = (part: string): number => net.calls.filter(call => call.includes(part)).length;
  const handle = (id: string): FakeNode | null => handles.all().find(n => n.dataset.extChatDrawer === id) ?? null;
  const layout = async (controller: TargetController, width = 780): Promise<void> => { measure(node(controller.root), width); await drain(); };
  const open = async (id: string, width = 780): Promise<TargetController> => {
    press(handle(id)); await drain(); const controller = hub.controllers.get(id)!; await layout(controller, width); return controller;
  };
  const chat = (controller: TargetController): RoomPane => { const view = controller.views.get('chat'); assert(view instanceof ChatView && view.pane); return view.pane; };
  const type = (controller: TargetController, text: string): void => { chat(controller).composer.text.value = text; };
  const draft = (controller: TargetController): string => chat(controller).composer.text.value;
  const events = FakeEventSource.all[0]!, sheet = doc.getElementById('ecdrawer')!;
  // What a top handle says about its drawer: the class of its dot and the title.
  const dot = (id: string): string[] => { const n = handle(id)!.querySelector('.ec-dot')!; return [n.className, (n as unknown as { title: string }).title]; };
  return { dot, hub, cards: cards!, net, count, handle, layout, open, chat, type, draft, events, sheet };
}

test('kinds register once and targets follow the services that can open them', async t => {
  const f = await fixture(t, { drawers: [drawer('d1'), drawer('m1', { domain: 'mail' }), drawer('off', { plugin_status: 'stopped' }), drawer('auth', { auth_state: 'reauth_required' }), drawer('gone', { workspace_removed: true }), drawer('odd', { plugin_id: 'other' })] });
  assert.deepEqual(f.cards.kinds, ['ext-chat', 'ext-mail']);
  assert.deepEqual([...f.cards.pickers.values()].map(p => [p.kind, p.label]), [['ext-chat', 'd1'], ['ext-mail', 'm1']]);
  assert.equal(FakeEventSource.all.length, 1); assert.equal(body.querySelectorAll('#ecdrawer').length, 1);
  assert.equal(body.querySelectorAll('.ec-handle').length, 6, 'every drawer keeps its top handle');

  f.net.drawers = [drawer('d1', { plugin_status: 'starting' }), drawer('off')]; f.events.send('plugin.status'); await drain();
  assert.deepEqual([...f.hub.docking!.targets.keys()], ['d1', 'off'], 'a restart in progress keeps its registration');
  assert.deepEqual(f.cards.kinds, ['ext-chat', 'ext-mail']); assert.equal(FakeEventSource.all.length, 1);
});

test('one root moves between the drawer and a card with its draft and scroll', async t => {
  const f = await fixture(t), c = await f.open('d1'), root = node(c.root);
  assert(f.sheet.hasAttribute('open')); assert(f.sheet.contains(root)); assert.equal(f.count('/a/messages') > 0, true);
  assert.deepEqual([root.dataset.host, root.dataset.width, root.dataset.detailMode, root.dataset.drawerId], ['drawer', '780', 'overlay', 'd1']);
  f.type(c, 'keep me'); const timeline = node(f.chat(c).timeline); timeline.scrollTop = 120;

  press(root.querySelector('.ec-dock')); await drain(); const [panel] = f.cards.saved(); assert(panel);
  assert.deepEqual([panel.kind, panel.data], ['ext-chat', { drawer_id: 'd1' }]);
  assert.equal(f.cards.shells.get(panel.id)!.children[0], root); assert(!f.sheet.hasAttribute('open')); assert.equal(f.sheet.querySelector('.ec-float-host'), null);
  await f.layout(c, 1200);
  assert.deepEqual([root.dataset.host, root.dataset.width, root.dataset.detailMode], ['global', '1200', 'split']);
  assert.equal(f.draft(c), 'keep me'); assert.equal(timeline.scrollTop, 120);
  assert.equal(root.querySelector('.ec-close'), null); assert.equal(root.querySelector('.ec-dock'), null);

  press(root.querySelector('.ec-float')); await drain(); await f.layout(c);
  assert(f.sheet.contains(root)); assert.deepEqual(f.cards.saved(), []); assert.equal(f.sheet.dataset.detailMode, 'overlay');
  assert.equal(f.draft(c), 'keep me'); assert.equal(timeline.scrollTop, 120); assert.equal(f.hub.controllers.get('d1'), c);
});

test('a card title bar carries the docked controls and gives every one back', async t => {
  const f = await fixture(t, { titled: true, drawers: [drawer('d1'), drawer('m1', { domain: 'mail' })] });
  for (const id of ['d1', 'm1']) {
    const c = await f.open(id), root = node(c.root); assert.equal(root.dataset.chrome, undefined); assert(root.querySelector('.ec-title'));
    for (let round = 0; round < 2; round++) {
      press(root.querySelector('.ec-dock')); await drain(); const bar = root.closest('.bc-in')!.querySelector('.bc-hd')!;
      assert.equal(root.dataset.chrome, 'card'); assert.equal(bar.querySelectorAll('.ec-dock-chrome').length, 1);
      assert.equal(root.querySelector('.ec-overflow'), null, 'the controls exist once'); assert.deepEqual(bar.querySelector('.ec-dock-chrome')!.children.map(n => n.className), ['ec-live', 'ec-button ec-float'], 'the card menu has the rest');
      press(bar.querySelector('.ec-float')); await drain();
      assert.equal(bar.querySelector('.ec-dock-chrome'), null); assert.equal(bar.querySelector('.bc-acts')!.children.length, 1); assert.equal(root.dataset.chrome, undefined); assert(root.querySelector('.ec-overflow'));
      assert.equal(root.querySelectorAll('.ec-bell').length, id === 'd1' ? 1 : 0, 'only chat has notifications');
    }
    f.hub.close(); await drain();
  }
});

test('a pending sign-in replaces the quiet dot with a button', async t => {
  const f = await fixture(t), c = await f.open('d1'), root = node(c.root); assert(root.querySelector('.ec-live')); assert.equal(root.querySelector('.ec-status'), null);
  c.runtime = { ...c.runtime!, auth_state: 'needs_auth', active_challenge: { challenge_id: 'x' } } as typeof c.runtime; c.renderHeader();
  assert.equal(root.querySelector('.ec-live'), null); const pill = root.querySelector('.ec-status'); assert(pill && !pill.disabled); assert.equal(pill.textContent, 'js.extchat.reauth');
});

test('a mail that cannot sync turns the quiet dot amber until it can', async t => {
  const f = await fixture(t, { titled: true, drawers: [drawer('m1', { domain: 'mail', workspace_ext_id: '' })] }); f.net.workspaces.push({ workspace_ext_id: 'x', display_name: 'X' });
  const c = await f.open('m1'), root = node(c.root); let bar = root;
  const healthy = (why: string): void => { assert(bar.querySelector('.ec-live'), why); assert.equal(bar.querySelector('.ec-status'), null, why); };
  const amber = (why: string): FakeNode => { assert.equal(bar.querySelector('.ec-live'), null, why); const hits = bar.querySelectorAll('.ec-sync-issue'); assert.equal(hits.length, 1, why); return hits[0]!; };
  const breakSync = async (): Promise<void> => { f.net.fail = '/mail/threads'; c.mail()!.refresh(); await drain(); };
  for (const place of ['drawer', 'card']) {
    if (place === 'card') { press(root.querySelector('.ec-dock')); await drain(); await f.layout(c); assert(!c.mail()!.suspended); bar = root.closest('.bc-in')!.querySelector('.bc-hd')!; assert.equal(root.dataset.chrome, 'card'); }
    healthy(place + ' starts healthy'); await breakSync(); const issue = amber(place + ' shows the failure');
    assert((issue as unknown as { title: string }).title.startsWith('offline'), 'the reason is one hover away'); assert(issue.getAttribute('aria-label')!.includes('offline')); assert.equal(root.querySelector('.em-mail-notice')!.hidden, false);
    f.net.fail = ''; press(issue); await drain(); healthy(place + ' recovers on retry'); assert.equal(root.querySelector('.em-mail-notice')!.hidden, true);
    await breakSync(); press(root.querySelector('.em-mail-notice-close')); await drain(); amber(place + ' dismissed the notice only'); assert.equal(root.querySelector('.em-mail-notice')!.hidden, true);
    await breakSync(); amber(place + ' fails again'); assert.equal(root.querySelector('.em-mail-notice')!.hidden, false);
    c.selectWorkspace('x'); await drain(); amber(place + ' cannot read another account either'); f.net.fail = ''; c.selectWorkspace('w'); await drain(); healthy(place + ' is read afresh');
  }
  await breakSync(); amber('before floating'); press(bar.querySelector('.ec-float')); await drain();
  assert.equal(bar.querySelector('.ec-sync-issue'), null, 'nothing stays in the card'); assert.equal(root.querySelectorAll('.ec-sync-issue').length, 1);
});

test('a stopped plugin or a pending sign-in outranks a mail that cannot sync', async t => {
  const f = await fixture(t, { drawers: [drawer('m1', { domain: 'mail' })] }), c = await f.open('m1'), root = node(c.root), healthy = c.runtime!;
  f.net.fail = '/mail/threads'; c.mail()!.refresh(); await drain(); assert(root.querySelector('.ec-sync-issue')); assert.deepEqual(f.dot('m1'), ['ec-dot warn', 'js.extchat.sync_issue: offline']);
  for (const state of [{ auth_state: 'needs_auth', active_challenge: { challenge_id: 'x' } }, { status: 'stopped' }, { auth_state: 'reauth_required' }]) {
    c.runtime = { ...healthy, ...state } as typeof c.runtime; c.renderHeader();
    assert.equal(root.querySelector('.ec-sync-issue'), null, JSON.stringify(state)); assert(root.querySelector('.ec-status')); assert.equal(root.querySelector('.ec-live'), null);
  }
  c.runtime = healthy; c.renderHeader(); assert(root.querySelector('.ec-sync-issue'));
  for (const [state, look] of [[{ plugin_status: 'stopped' }, 'ec-dot off'], [{ plugin_status: 'error' }, 'ec-dot off'], [{ plugin_status: 'rate_limited' }, 'ec-dot off'], [{ auth_state: 'reauth_required' }, 'ec-dot off'], [{ plugin_status: 'starting' }, 'ec-dot']] as const) {
    f.hub.applyDrawers([drawer('m1', { domain: 'mail', ...state })]); const [shown, title] = f.dot('m1'); assert.equal(shown, look, JSON.stringify(state)); assert(!title!.startsWith('js.extchat.sync_issue'));
  }
  f.hub.applyDrawers(f.net.drawers); assert.equal(f.dot('m1')[0], 'ec-dot warn', 'and it is still there afterwards');
});

const pills = (f: { hub: ExtDockHub }, c: TargetController): number => node(c.root).querySelectorAll('.ec-sync-issue').length + c.chrome.querySelectorAll('.ec-sync-issue').length;
const wide = 'ec-dot warn', offline = 'js.extchat.sync_issue: offline';

test('a failed read shows in the status and on the handle until the same read works', async t => {
  const f = await fixture(t), c = await f.open('d1');
  const fails: [string, string, () => Promise<unknown>][] = [
    ['the runtime', '/workspaces', async () => { f.events.send('plugin.status'); await drain(); }],
    ['the rooms', '/conversations?', async () => { f.events.send('conversation.updated', { workspace_id: 'w' }); await drain(); }],
    ['a requested sync', '/sync-now', () => c.sync()],
    ['the drawers', '/drawers', () => f.hub.reload()],
  ];
  for (const [why, path, run] of fails) {
    assert.equal(pills(f, c), 0, why); assert.deepEqual(f.dot('d1'), ['ec-dot', 'js.extchat.online'], why);
    f.net.fail = path; await run(); await drain();
    assert.equal(pills(f, c), 1, why); assert.deepEqual(f.dot('d1'), [wide, offline], why); assert.equal(c.error.textContent, '', why + ' is not said twice');
    f.net.fail = ''; press(node(c.root).querySelector('.ec-sync-issue')); await drain();
    assert.equal(pills(f, c), 0, why + ' works again'); assert.deepEqual(f.dot('d1'), ['ec-dot', 'js.extchat.online'], why);
  }
});

test('a sync issue is spelled out only while the service is not online', async t => {
  const f = await fixture(t), c = await f.open('d1'); f.net.drawers = [drawer('d1', { plugin_status: 'starting' })]; f.net.fail = '/workspaces';
  f.events.send('plugin.status'); await drain(); assert.equal(c.error.textContent, 'offline'); assert.equal(pills(f, c), 0); assert.equal(f.dot('d1')[0], 'ec-dot');
  f.net.drawers = [drawer('d1')]; await f.hub.reload(); assert.equal(c.error.textContent, '', 'the status takes it over'); assert.equal(pills(f, c), 1); assert.equal(f.dot('d1')[0], wide);
});

test('a failed action stays spelled out until a load works', async t => {
  const f = await fixture(t, { plugins: [plugin({ capabilities: ['chat', 'dm', 'send', 'user_directory', 'open_dm'] })] }), c = await f.open('d1');
  f.net.fail = '/open-dm'; await c.openDM(['alice']); assert.equal(c.error.textContent, 'offline'); assert.equal(pills(f, c), 0); assert.equal(f.dot('d1')[0], 'ec-dot');
  f.net.fail = '/workspaces'; f.events.send('plugin.status'); await drain(); assert.equal(c.error.textContent, 'offline'); assert.equal(pills(f, c), 1);
  f.net.fail = ''; f.events.send('plugin.status'); await drain(); assert.equal(c.error.textContent, ''); assert.equal(pills(f, c), 0);
});

test('a sync issue outlives closing and the controller, and ends with the next load', async t => {
  const ids = Array.from({ length: dormantCap + 2 }, (_, i) => 'd' + i), f = await fixture(t, { drawers: ids.map(id => drawer(id)) }), first = await f.open('d0');
  f.net.fail = '/workspaces'; f.events.send('plugin.status'); await drain(); f.hub.close(); await drain(); assert(!first.active); assert.deepEqual(f.dot('d0'), [wide, offline], 'closed');
  f.net.fail = ''; for (const id of ids.slice(1)) await f.open(id); f.hub.close(); await drain();
  assert(!f.hub.controllers.has('d0')); assert(first.disposed); assert.deepEqual(f.dot('d0'), [wide, offline], 'trimmed'); for (const id of ids.slice(1)) assert.equal(f.dot(id)[0], 'ec-dot', id);
  f.net.hold = '/workspaces'; const again = await f.open('d0'); assert.notEqual(again, first); assert.deepEqual(f.dot('d0'), [wide, offline], 'still being read');
  f.net.hold = ''; for (const held of f.net.held.splice(0)) held.release(); await drain(); assert.equal(f.dot('d0')[0], 'ec-dot'); assert.equal(pills(f, again), 0); assert.equal(f.hub.issues.size, 0);
});

test('one read that works says nothing about another that does not', async t => {
  const f = await fixture(t, { drawers: [drawer('m1', { domain: 'mail' })] }), c = await f.open('m1'), known = (): string[] => [...f.hub.issues.get('m1')?.keys() ?? []].sort();
  const mail = async (fail: string): Promise<void> => { f.net.fail = fail; c.mail()!.refresh(); await drain(); };
  await mail('/mail/threads'); assert.deepEqual(known(), ['list']); f.net.fail = '/drawers'; await f.hub.reload(); assert.deepEqual(known(), ['drawers', 'list']);
  f.net.fail = '/mail/'; await c.load(); await drain(); assert(!known().includes('load')); assert(known().includes('list')); assert(known().includes('drawers'));
  await mail('/mail/folders'); assert(known().includes('folders')); assert(!known().includes('list'), 'the rows were read'); assert(known().includes('drawers'));
  await mail(''); assert.deepEqual(known(), ['drawers']); assert.equal(pills(f, c), 1);
  f.net.fail = '/workspaces'; await f.hub.reload(); assert.deepEqual(known(), []); c.needs.runtime = true; await c.flush(); assert.deepEqual(known(), ['load']);
  f.net.fail = '/mail/threads'; await c.load(); await drain(); c.mail()!.refresh(); await drain(); assert.deepEqual(known(), ['list']);
  f.hub.close(); await drain(); assert.deepEqual(known(), ['list']); f.hub.dispose(); assert.equal(f.hub.issues.size, 0);
});

test('after a failed load a change of rooms loads everything once and never spins', async t => {
  const f = await fixture(t), c = await f.open('d1'), reads = (): number => f.count('/workspaces'), change = async (): Promise<void> => { f.events.send('conversation.updated', { workspace_id: 'w' }); await drain(); };
  let before = reads(); await change(); assert.equal(reads(), before, 'rooms alone are enough while all is well');
  f.net.fail = '/workspaces'; f.events.send('plugin.status'); await drain(); assert.equal(reads(), before + 1, 'no retry on its own'); assert(!Object.values(c.needs).some(Boolean));
  await change(); assert.equal(reads(), before + 2); assert.equal(pills(f, c), 1); before = reads();
  f.net.fail = ''; await change(); assert.equal(reads(), before + 1); assert.equal(pills(f, c), 0); await change(); assert.equal(reads(), before + 1);
});

test('a sync issue goes with its drawer, but not while a draft keeps that', async t => {
  const f = await fixture(t), c = await f.open('d1'); f.type(c, 'orphan'); f.net.fail = '/workspaces'; f.events.send('plugin.status'); await drain(); assert.equal(f.hub.issues.size, 1);
  f.net.drawers = []; f.net.fail = ''; f.events.send('drawer.changed'); await drain(); assert(f.hub.lost.has('d1')); assert.equal(f.hub.issues.size, 1); assert.equal(f.dot('d1')[0], 'ec-dot off');
  c.discard(); await f.hub.reload(); assert.equal(f.handle('d1'), null); assert.equal(f.hub.issues.size, 0);
  f.hub.setSyncIssue('d1', 'load', 'late'); assert.equal(f.hub.issues.size, 0, 'a late answer keeps nothing for it');
});

const panelOf = (f: { cards: ReturnType<typeof gallery> }, c: TargetController): string => f.cards.saved().find(p => (p.data as { drawer_id: string }).drawer_id === c.id)!.id;
const barOf = (c: TargetController): FakeNode => node(c.root).closest('.bc-in')!.querySelector('.bc-hd')!;

test('the card menu lists what the drawer menu does, with the workspaces and the bell', async t => {
  const page = win as unknown as { werkschaftNotify?: object }; page.werkschaftNotify = { notify: () => true, onClick: () => {} }; t.after(() => { delete page.werkschaftNotify; });
  const f = await fixture(t, { titled: true, drawers: [drawer('d1', { workspace_ext_id: '' }), drawer('m1', { domain: 'mail' })] }); f.net.workspaces.push({ workspace_ext_id: 'x', display_name: 'X' });
  const items = (c: TargetController) => f.cards.dock.menuItems(panelOf(f, c)), acts = (c: TargetController): string[] => items(c).map(i => i.act), pick = (c: TargetController, act: string): void => items(c).find(i => i.act === act)!.run();
  const c = await f.open('d1'), root = node(c.root), own = (): string[] => root.querySelector('.ec-menu')!.children.map(n => n.textContent);
  assert.deepEqual(own(), ['rename', 'refresh', 'capabilities', 'remove_drawer'].map(key => 'js.extchat.' + key)); assert(root.querySelector('.ec-workspace')); assert(root.querySelector('.ec-bell'));
  press(root.querySelector('.ec-dock')); await drain(); await f.layout(c);
  assert.deepEqual(acts(c), ['workspace:w', 'workspace:x', 'rename', 'refresh', 'capabilities', 'notices', 'remove-drawer']);
  for (const gone of ['.ec-overflow', '.ec-workspace', '.ec-bell']) assert.equal(root.closest('.bc-in')!.querySelector(gone), null, gone);
  assert.deepEqual(items(c).slice(0, 3).map(i => [i.label, i.checked]), [['W', true], ['X', false], ['js.extchat.rename', undefined]]);
  pick(c, 'workspace:x'); await drain(); assert.equal(c.workspace, 'x'); assert.deepEqual(items(c).slice(0, 2).map(i => i.checked), [false, true]);
  const { sync } = c; let synced = 0; c.sync = () => { synced++; return sync.call(c); }; pick(c, 'refresh'); await drain(); assert.equal(synced, 1);
  const before = items(c).find(i => i.act === 'notices')!.label; pick(c, 'notices'); await drain(); assert.equal(f.hub.notices.state(), 'on'); assert(acts(c).includes('notices-off')); assert.notEqual(items(c).find(i => i.act === 'notices')!.label, before);
  pick(c, 'notices-off'); await drain(); assert.equal(f.hub.notices.state(), 'off'); assert(!acts(c).includes('notices-off'));
  const m = await f.open('m1'); press(node(m.root).querySelector('.ec-dock')); await drain(); assert.deepEqual(acts(m), ['rename', 'refresh', 'capabilities', 'remove-drawer'], 'a pinned mail has no choice and no bell');
  const last = items(m).at(-1)!; assert.deepEqual([last.cls, last.hold], ['danger', true]); assert(items(m).slice(0, -1).every(i => !i.hold)); last.run(); await drain(); assert.equal(f.count('DELETE /drawers/m1'), 1); assert.equal(f.cards.saved().length, 1);
});

test('a card without that menu keeps every control within reach', async t => {
  for (const options of [{ titled: true, oldGallery: true }, { titled: false }, { titled: false, oldGallery: true }]) {
    const f = await fixture(t, { ...options, drawers: [drawer('d1', { workspace_ext_id: '' })] }), c = await f.open('d1'); f.net.workspaces.push({ workspace_ext_id: 'x', display_name: 'X' }); await c.load();
    press(node(c.root).querySelector('.ec-dock')); await drain(); const at = options.titled ? c.chrome as unknown as FakeNode : node(c.root); assert.equal(node(c.root).dataset.host, 'global');
    for (const control of ['.ec-workspace', '.ec-live', '.ec-bell', '.ec-overflow', '.ec-float']) assert.equal(at.querySelectorAll(control).length, 1, control + JSON.stringify(options));
    f.hub.dispose();
  }
});

test('the card menu works before the view has loaded and while its service offers nothing', async t => {
  const f = await fixture(t, { titled: true, saved: [{ id: 'gp-1', kind: 'ext-chat', data: { drawer_id: 'd1' } }] }), acts = (): string[] => f.cards.dock.menuItems('gp-1').map(i => i.act);
  const c = f.hub.controllers.get('d1')!; assert(!c.loaded); for (const act of ['rename', 'refresh', 'remove-drawer']) assert(acts().includes(act), act);
  f.net.workspaces = []; f.cards.activate('gp-1'); await drain(); await f.layout(c); assert.equal(c.views.size, 0); assert(node(c.root).textContent.includes('js.extchat.workspace_removed'));
  for (const act of ['rename', 'refresh', 'remove-drawer']) assert(acts().includes(act), act); assert(barOf(c).querySelector('.ec-float'));
});

test('nothing of a view stays in the title bar of a card it left', async t => {
  const f = await fixture(t, { titled: true }), c = await f.open('d1'), root = node(c.root), dock = async (): Promise<[string, FakeNode]> => { press(root.querySelector('.ec-dock')); await drain(); return [panelOf(f, c), barOf(c)]; };
  const clean = (id: string, bar: FakeNode, why: string): void => { assert.equal(bar.querySelector('.ec-dock-chrome'), null, why); assert.deepEqual(f.cards.dock.menuItems(id), [], why); assert.equal(root.dataset.chrome, undefined, why); };
  let [id, bar] = await dock(); assert(bar.querySelector('.ec-dock-chrome')); assert(f.cards.dock.menuItems(id).length); press(bar.querySelector('.ec-float')); await drain(); await f.layout(c); clean(id, bar, 'undocked');
  const attach = c.attach.bind(c); let refused: FakeNode | undefined, refusedID = '';
  c.attach = host => { attach(host); if (host.mode === 'global') { refused = barOf(c); refusedID = panelOf(f, c); assert(refused.querySelector('.ec-dock-chrome')); throw new Error('failed after moving'); } };
  assert.equal(await f.cards.dock.dockGlobal({ kind: 'ext-chat', data: { drawer_id: 'd1' } }), false); await drain(); c.attach = attach; assert(refusedID); clean(refusedID, refused!, 'rolled back'); assert(f.sheet.contains(root)); assert(root.querySelector('.ec-overflow'));
  [id, bar] = await dock(); f.net.drawers = [drawer('d1', { plugin_status: 'stopped' })]; f.events.send('plugin.status'); await drain(); assert(bar.isConnected, 'the card stays'); clean(id, bar, 'asleep');
  f.net.drawers = [drawer('d1')]; f.events.send('plugin.status'); await drain(); await f.layout(c); assert(bar.querySelector('.ec-dock-chrome')); assert(f.cards.dock.menuItems(id).length);
  f.hub.dispose(); clean(id, bar, 'disposed');
});

test('a Float waiting for its turn keeps the pressed button and its focus', async t => {
  const f = await fixture(t, { titled: true, drawers: [drawer('d1'), drawer('d2')] }), c = await f.open('d1'); press(node(c.root).querySelector('.ec-dock')); await drain(); await f.layout(c);
  const other = await f.open('d2'), bar = barOf(c), button = bar.querySelector('.ec-float')!; let open!: () => void; f.cards.state.gate = new Promise(resolve => { open = resolve; });
  void other.hub.dock(other); await drain(); button.focus(); press(button); await drain(); assert(c.moving); assert.equal(node(c.root).dataset.host, 'global');
  f.net.drawers = [drawer('d1', { label: 'renamed' }), drawer('d2')]; f.net.fail = '/workspaces'; f.events.send('plugin.status'); await drain();
  assert.equal(f.dot('d1')[0], wide); assert.equal(bar.querySelector('.ec-float'), button); assert.equal(doc.activeElement, button);
  open(); await drain(); assert.equal(node(c.root).dataset.host, 'drawer'); assert.equal(bar.querySelector('.ec-dock-chrome'), null); await f.layout(c); assert.equal(pills(f, c), 1, 'what changed meanwhile shows afterwards');
});

test('the mail card has an envelope even when the page was built without one', async t => {
  await fixture(t, { standalone: true }); assert.equal(doc.getElementById('l-mail'), null, 'nothing to dock, nothing to draw');
  const f = await fixture(t); assert.deepEqual(f.cards.kinds.map((kind, i) => [kind, f.cards.icons[i]]), [['ext-chat', 'panel-left'], ['ext-mail', 'mail']]);
  const symbol = doc.getElementById('l-mail')!; assert.equal(symbol.tag, 'symbol'); assert.equal(symbol.getAttribute('viewBox'), '0 0 24 24'); assert.deepEqual(symbol.children.map(n => n.tag), ['path', 'rect']); assert.equal(symbol.parent!.tag, 'svg');
  const page = doc as unknown as Document, before = body.all().length; ensureMailIcon(page); assert.equal(body.all().length, before, 'an icon that is there is left alone');
  symbol.parent!.detach(); const sprite = new FakeNode('svg'), sibling = new FakeNode('symbol'); sibling.id = 'l-file-text'; sprite.append(sibling); body.append(sprite);
  ensureMailIcon(page); ensureMailIcon(page); assert.deepEqual(sprite.children.map(n => n.id), ['l-file-text', 'l-mail']);
});

test('a hidden page notifies, a room on screen does not, and a click opens the chat', async t => {
  const shown: { title: string; body: string; tag: string }[] = []; let click: (payload: { tag?: string }) => void = () => {};
  const bridge = { notify: (title: string, text: string, tag: string) => { shown.push({ title, body: text, tag }); return true; }, onClick: (run: typeof click) => { click = run; } };
  const page = win as unknown as { werkschaftNotify?: typeof bridge; focus?(): void }; page.werkschaftNotify = bridge; page.focus = () => {}; t.after(() => { delete page.werkschaftNotify; });
  const f = await fixture(t), arrive = async (conv: string, id: string): Promise<void> => {
    f.net.messages[conv] = [{ ...message(id, Date.now()), conversation_ext_id: conv, sender_display_name: 'Alice' }];
    f.events.send('message.upsert', { workspace_ext_id: 'w', conversation_ext_id: conv }); while (f.hub.notifier.working) await f.hub.notifier.working;
  };
  await arrive('b', 'early'); assert.equal(shown.length, 0, 'notifications start off');
  await f.hub.notices.toggle(); const c = await f.open('d1'); assert.equal(f.chat(c).options.room.conversation_ext_id, 'a');
  await arrive('a', 'watched'); assert.equal(shown.length, 0, 'the open room is already on screen');
  doc.hidden = true; await arrive('a', 'away'); assert.deepEqual(shown.map(n => [n.title, n.body]), [['Alice', 'away']]);
  doc.hidden = false; await arrive('b', 'elsewhere'); assert.equal(shown.length, 2);
  click({ tag: 'ws-call-user:1' }); await drain(); assert.equal(f.chat(c).options.room.conversation_ext_id, 'a');
  f.hub.close(); await drain(); click({ tag: shown[1]!.tag }); await drain(); await f.layout(c);
  assert(f.sheet.hasAttribute('open')); assert.equal(f.chat(c).options.room.conversation_ext_id, 'b');
});

test('a refused move puts the live view back in its drawer', async t => {
  const f = await fixture(t), c = await f.open('d1'); f.type(c, 'draft'); f.cards.state.writable = false;
  assert.equal(await f.cards.dock.dockGlobal({ kind: 'ext-chat', data: { drawer_id: 'd1' } }), false);
  f.cards.state.writable = true; const attach = c.attach.bind(c); let failed = false;
  c.attach = host => { attach(host); if (host.mode === 'global' && !failed) { failed = true; throw new Error('failed after moving'); } };
  assert.equal(await f.cards.dock.dockGlobal({ kind: 'ext-chat', data: { drawer_id: 'd1' } }), false); await drain();
  assert(failed); assert(f.sheet.contains(node(c.root))); assert(f.sheet.hasAttribute('open')); assert.equal(f.hub.floating, c);
  assert(c.active, 'the rolled back view is live again'); assert.equal(f.draft(c), 'draft'); assert.deepEqual(f.cards.saved(), []);
});

test('closing is synchronous, leaves no stale view in the sheet, and reopening restores it', async t => {
  const f = await fixture(t), c = await f.open('d1'); f.chat(c); (c.views.get('chat') as ChatView).pick('b'); await drain(); f.type(c, 'later');
  win.WsExtChat!.close();
  assert(!f.sheet.hasAttribute('open')); assert.equal(f.hub.floating, null); assert.equal(body.querySelector('.ec-nav'), null); assert.equal(body.querySelector('.ec-composer'), null);
  assert.equal(f.handle('d1')!.getAttribute('aria-expanded'), 'false');
  await drain(); assert.equal(f.sheet.querySelector('.ec-sheet'), null); assert(f.hub.hasUnsavedDrafts()); assert(win.ExtDockHub!.hasUnsavedDrafts());
  assert.equal(await f.open('d1'), c); assert.equal(f.chat(c).options.room.conversation_ext_id, 'b'); assert.equal(f.draft(c), 'later');
  assert.deepEqual([...storage.keys()].filter(key => key !== 'ws.extchat.drawerWidth'), [], 'drafts never reach browser storage');
});

test('reopening before the core has let go of the drawer keeps it live', async t => {
  const f = await fixture(t), c = await f.open('d1'); f.type(c, 'fast');
  f.hub.close(); f.hub.openOrFocus('d1'); await drain(); await f.layout(c);
  assert(c.active, 'the view resumes'); assert(f.sheet.hasAttribute('open')); assert.equal(f.draft(c), 'fast'); assert.equal(f.sheet.querySelectorAll('.ec-sheet').length, 1);
  // The opposite race: a drawer closed while it is still opening stays closed.
  f.hub.close(); await drain(); f.hub.openOrFocus('d1'); f.hub.close(); await drain();
  assert.equal(f.hub.floating, null); assert(!f.sheet.hasAttribute('open')); assert.equal(f.sheet.querySelector('.ec-nav'), null);
});

test('opening another drawer replaces the floating one and keeps both drafts', async t => {
  const f = await fixture(t, { drawers: [drawer('d1'), drawer('d2')] }), a = await f.open('d1'); f.type(a, 'first');
  const b = await f.open('d2'); f.type(b, 'second');
  assert.equal(f.hub.floating, b); assert.equal(f.sheet.querySelectorAll('.ec-sheet').length, 1);
  await f.open('d1'); assert.equal(f.draft(a), 'first'); assert(b.hasUnsavedDrafts());
});

test('a docked draft survives its service going away and coming back', async t => {
  const saved = [{ id: 'gp-1', kind: 'ext-chat', data: { drawer_id: 'd1' } }], f = await fixture(t, { saved });
  f.cards.activate('gp-1'); await drain(); const c = f.hub.controllers.get('d1')!; await f.layout(c); f.type(c, 'unsent');
  f.net.drawers = [drawer('d1', { plugin_status: 'stopped' })]; f.events.send('plugin.status'); await drain();
  assert.equal(f.cards.shells.get('gp-1')!.children[0]!.tag, 'unavailable'); assert.equal(f.cards.pickers.size, 0); assert(f.hub.hasUnsavedDrafts());
  // The handle still explains what happened, and offers removal.
  f.net.plugins = [plugin({ capabilities_known: false, capabilities: [] })]; f.events.send('plugin.status'); await drain();
  await f.open('d1'); assert(f.sheet.textContent.includes('js.extchat.unknown_until_started')); assert(f.sheet.textContent.includes('js.extchat.remove_drawer'));
  assert(f.hub.hasUnsavedDrafts()); f.hub.close(); await drain();

  f.net.plugins = [plugin()]; f.net.drawers = [drawer('d1')]; f.events.send('plugin.status'); await drain(); await f.layout(c);
  assert.equal(f.cards.shells.get('gp-1')!.children[0], node(c.root)); assert.equal(f.draft(c), 'unsent'); assert.deepEqual(f.cards.saved(), saved);
});

test('a drawer missing from the server keeps its handle while it holds a draft', async t => {
  const f = await fixture(t), c = await f.open('d1'); f.type(c, 'orphan');
  f.net.drawers = []; f.events.send('drawer.changed'); await drain();
  assert(!f.sheet.hasAttribute('open')); assert(f.handle('d1')); assert.equal(f.cards.pickers.size, 0);
  await f.open('d1'); assert(f.sheet.textContent.includes('js.extchat.unavailable')); f.hub.close(); await drain();
  f.net.drawers = [drawer('d1')]; f.events.send('drawer.changed'); await drain(); await f.open('d1'); assert.equal(f.draft(c), 'orphan');
  f.type(c, ''); f.net.drawers = []; f.events.send('drawer.changed'); await drain();
  assert.equal(f.handle('d1'), null); assert.equal(f.hub.controllers.size, 0);
});

test('removal discards the draft, the card and the handle together', async t => {
  const f = await fixture(t), c = await f.open('d1'); f.type(c, 'bye'); press(node(c.root).querySelector('.ec-dock')); await drain();
  assert.equal(f.cards.saved().length, 1); press(node(c.root).querySelector('.danger')); await drain();
  assert.equal(f.count('DELETE /drawers/d1'), 1); assert.deepEqual(f.cards.saved(), []); assert.equal(f.handle('d1'), null);
  assert(!f.hub.hasUnsavedDrafts()); assert.equal(f.hub.controllers.size, 0); assert(c.disposed);
});

test('a hidden page does no work and catches up once', async t => {
  const f = await fixture(t), c = await f.open('d1');
  const hide = [
    [() => { doc.hidden = true; doc.emit('visibilitychange'); }, () => { doc.hidden = false; doc.emit('visibilitychange'); }],
    [() => { html.setAttribute('data-animation-paused', ''); doc.emit('ws-page-visibility'); }, () => { html.removeAttribute('data-animation-paused'); doc.emit('ws-page-visibility'); }],
  ] as const;
  for (const [suspend, resume] of hide) {
    suspend(); assert(!c.active); assert(!observed(node(c.root)), 'layout observation stops'); const before = f.net.calls.length;
    for (let i = 0; i < 5; i++) f.events.send('message.upsert', { conversation_ext_id: 'a' });
    f.events.send('ephemeral', { kind: 'typing', conv_id: 'a', workspace_id: 'w', expires_at: '2999-01-01T00:00:00Z' }); await drain();
    assert.equal(f.net.calls.length, before); assert.equal(FakeEventSource.all.length, 1);
    resume(); await drain(); measure(node(c.root), 780); await drain();
    const caughtUp = f.net.calls.slice(before); assert(c.active);
    assert.equal(caughtUp.filter(call => call === 'GET /drawers').length, 1); assert.equal(caughtUp.filter(call => call.includes('/a/messages')).length, 1, caughtUp.join('\n'));
  }
});

test('a card on another page stays idle until it is shown', async t => {
  const f = await fixture(t, { drawers: [drawer('d1'), drawer('d2')], saved: ['d1', 'd2'].map(id => ({ id: 'gp-' + id, kind: 'ext-chat', data: { drawer_id: id } })) });
  f.cards.activate('gp-d1'); await drain(); const a = f.hub.controllers.get('d1')!, b = f.hub.controllers.get('d2')!; await f.layout(a);
  assert(a.active); assert(!b.active); assert(!b.loaded); assert(!observed(node(b.root)));
  f.cards.activate('gp-d2'); await drain(); await f.layout(b); assert(!a.active); assert(b.active);
  const before = f.net.calls.length; f.events.send('message.upsert', { conversation_ext_id: 'a' }); await drain();
  assert.equal(f.net.calls.slice(before).filter(call => call.includes('/a/messages')).length, 1, 'only the shown card reads');
});

test('a narrow chat reads no timeline until one is opened', async t => {
  const f = await fixture(t), c = await f.open('d1', 480), view = c.views.get('chat') as ChatView;
  assert(view.narrow); assert.equal(f.count('/messages'), 0); assert.equal(f.count('mark-read'), 0);
  view.pick('a'); await drain(); assert(f.count('/a/messages') > 0);
  await f.layout(c, 540); assert(!view.narrow); await f.layout(c, 539); assert(view.narrow);
});

test('mail opens wide enough for three panes', async t => {
  const f = await fixture(t, { drawers: [drawer('m1', { domain: 'mail' })], rooms: [room('in', { kind: 'mail_folder', folder_role: 'inbox' })] });
  await f.open('m1'); measure(f.sheet, 1920); const width = (): number => parseInt(f.sheet.style.values.get('--ec-drawer-w')!, 10);
  assert.equal(width(), 780); f.hub.floatingSheet.apply(1500, true); assert.equal(width(), 1500);
});

test('mail takes its breakpoints from the drawer root, not the shell beside the rail', async t => {
  const f = await fixture(t, { drawers: [drawer('m1', { domain: 'mail' })] }), c = await f.open('m1'), root = node(c.root), host = node(c.mail()!.host);
  assert(observed(root)); assert(!observed(host));
  await f.layout(c, 1280); assert.equal(host.dataset.bp, 'wide'); await f.layout(c, 1279); assert.equal(host.dataset.bp, 'medium');
});

test('mail shortcuts fill the rail only while mail is current and its folder pane is hidden', async t => {
  const f = await fixture(t, { drawers: [drawer('m1', { domain: 'mail', workspace_ext_id: '' })] }); f.net.workspaces.push({ workspace_ext_id: 'x', display_name: 'X' });
  const c = await f.open('m1'); await f.layout(c); const root = node(c.root), nav = (): FakeNode => root.querySelector('.ec-rail')!, slot = node(c.shortcuts.nodes[1]), keys = (): unknown[] => { assert.equal(slot.parent, nav(), 'the slot is in the rail'); assert.equal(root.querySelectorAll('.ec-rail-mail-shortcuts').length, 1); return slot.hidden ? [] : slot.children.map(n => n.dataset.shortcut); };
  const all = ['starred', 'unread', undefined, 'folder:inbox'], toggle = (): void => press(root.querySelector('.em-sidebar-toggle'));
  assert.deepEqual(keys(), all, 'a closed drawer on a medium panel'); toggle(); assert.deepEqual(keys(), []); toggle(); assert.deepEqual(keys(), all);
  await f.layout(c, 1300); assert.deepEqual(keys(), [], 'a wide panel shows the pane'); toggle(); assert.deepEqual(keys(), all); toggle(); assert.deepEqual(keys(), []); await f.layout(c);
  // Another tab replaces the rail around the slot and empties it. Nothing comes back until mail does.
  const old = nav(); c.showTab('search'); assert.notEqual(nav(), old); assert.deepEqual(keys(), []); assert.equal(slot.children.length, 0);
  f.net.unread = 4; f.events.send('chat.message', { workspace_ext_id: 'w' }); await drain(); assert.deepEqual(keys(), []);
  c.showTab('mail'); await f.layout(c); assert.deepEqual(keys(), all); assert.equal(slot.querySelector('.ec-rail-badge')!.textContent, '4');
  c.selectWorkspace('x'); assert.deepEqual(keys(), [], 'the folders of the other workspace are gone at once'); await drain(); await f.layout(c); assert.deepEqual(keys(), all); assert.equal(root.querySelectorAll('.ec-rail-mail-shortcuts').length, 1);
  c.mail()!.filter({ starred_only: true }); await drain(); assert.equal(slot.children[0]!.getAttribute('aria-pressed'), 'true');
  c.discard(); assert(slot.hidden); assert.equal(slot.children.length, 0);
});

test('new unread mail patches one shortcut and nothing else of the rail', async t => {
  const f = await fixture(t, { drawers: [drawer('m1', { domain: 'mail' })] }), c = await f.open('m1'); await f.layout(c); const nav = node(c.root).querySelector('.ec-rail')!, slot = node(c.shortcuts.nodes[1]), inbox = slot.children.at(-1)!, before = nav.all();
  inbox.focus(); slot.scrollTop = 30; FakeNode.writes = []; f.net.unread = 120; c.mail()!.refresh(); await drain();
  const badge = inbox.querySelector('.ec-rail-badge')!; assert.equal(badge.textContent, '99+'); assert(!badge.hidden);
  assert.equal(node(c.root).querySelector('.ec-rail'), nav); assert.deepEqual(nav.all().map((n, i) => n === before[i]), before.map(() => true)); assert.deepEqual([...new Set(FakeNode.writes.filter(n => nav.contains(n)))], [badge, inbox]);
  assert.equal(doc.activeElement, inbox); assert.equal(slot.scrollTop, 30);
  // Mail state never touches the tabs, and a card that is not shown is not written to.
  press(slot.children[0]!); await drain(); assert.equal(node(c.root).querySelector('.ec-rail'), nav); assert.equal(c.mail()!.state.filters.starred_only, true);
  f.hub.close(); await drain(); f.net.unread = 1; FakeNode.writes = []; c.mail()?.refresh(); await drain(); assert(!FakeNode.writes.some(n => nav.contains(n)));
});

test('pages without a gallery still open, keep and close drawers', async t => {
  const f = await fixture(t, { standalone: true }), c = await f.open('d1');
  assert.equal(f.hub.docking, null); assert(c.active); assert(f.sheet.hasAttribute('open')); assert.equal(node(c.root).querySelector('.ec-dock'), null); f.type(c, 'solo');
  press(node(c.root).querySelector('.ec-close')); assert.equal(f.sheet.querySelector('.ec-sheet'), null); assert.equal(f.sheet.querySelector('.ec-float-host'), null);
  await f.open('d1'); assert.equal(f.draft(c), 'solo');
});

test('switching workspaces keeps each draft and releases only its own directory', async t => {
  const f = await fixture(t, { drawers: [drawer('d1', { workspace_ext_id: '' }), drawer('d2', { workspace_ext_id: 'w' })] });
  f.net.workspaces.push({ workspace_ext_id: 'x', display_name: 'X' }); const c = await f.open('d1'); f.type(c, 'in w');
  const known = (id: string, ws: string, plugin = 'p'): boolean => userDirectory(plugin, ws).has(id), user = { ext_user_id: 'u', display_name: 'U' };
  userDirectory('p', 'w').set('u', user); userDirectory('other', 'w').set('u', user);
  const select = node(c.root).querySelector('select') as FakeNode & { onchange(): void }; select.value = 'x'; select.onchange(); await drain();
  assert(!known('u', 'w')); assert(known('u', 'w', 'other'), 'unrelated directories survive'); assert.equal(f.draft(c), ''); assert(c.hasUnsavedDrafts());
  c.selectWorkspace('w'); await drain(); assert.equal(f.draft(c), 'in w');

  // A second target on the same workspace still uses the directory.
  press(node(c.root).querySelector('.ec-dock')); await drain(); await f.open('d2'); userDirectory('p', 'w').set('u', user);
  f.hub.close(); await drain(); assert(known('u', 'w')); assert(known('u', 'w', 'other'));
});

test('a changed limit rebuilds the views without losing the draft', async t => {
  const f = await fixture(t), c = await f.open('d1'), view = c.views.get('chat'); f.type(c, 'limits');
  f.net.limits = { max_text_bytes: 10 }; f.events.send('plugin.status'); await drain();
  assert.notEqual(c.views.get('chat'), view); assert.equal(f.draft(c), 'limits'); assert(node(c.root).contains(node(c.views.get('chat')!.host)));
  // A failed revalidation keeps the usable view on screen.
  f.net.fail = '/workspaces'; f.events.send('plugin.status'); await drain(); assert.equal(f.draft(c), 'limits'); assert(node(c.root).querySelector('.ec-sync-issue')); assert.equal(c.error.textContent, '');
});

test('stale answers never reach a newer view', async t => {
  const f = await fixture(t, { drawers: [drawer('d1')] }); f.net.hold = '/workspaces';
  const c = await f.open('d1'); assert.equal(f.net.held.length, 1); f.hub.close(); await drain(); f.net.held.shift()!.release(); await drain();
  assert(!c.loaded); assert.equal(c.views.size, 0); assert.equal(body.querySelector('.ec-nav'), null);
  f.net.hold = '/drawers'; f.net.drawers = [drawer('d1'), drawer('old')]; const first = f.hub.reload(); await drain(); f.net.drawers = [drawer('d1'), drawer('new')]; const second = f.hub.reload(); await drain();
  f.net.held[1]!.release(); await drain(); assert(f.handle('new')); f.net.held[0]!.release(); await Promise.all([first, second]);
  assert(f.handle('new')); assert.equal(f.handle('old'), null);
});

const dmPlugin = (): Plugin => plugin({ capabilities: ['chat', 'dm', 'send', 'user_directory', 'open_dm'] });
const selected = (c: TargetController): string => (c.views.get('chat') as ChatView).selected;

for (const order of [[0, 1], [1, 0]]) test('an opened direct message survives overlapping room reads answered in order ' + order.join(), async t => {
  const f = await fixture(t, { plugins: [dmPlugin()] }), c = await f.open('d1'); c.showTab('contacts'); await drain();
  f.net.hold = '/conversations?'; void c.openDM(['alice']); await drain();
  f.events.send('conversation.updated', { workspace_id: 'w' }); await drain(); assert.equal(f.net.held.length, 2, 'the event read supersedes the first');
  f.net.held[order[0]!]!.release(); await drain();
  assert.equal(selected(c), order[0] ? 'new-dm' : 'a', 'a superseded list never selects a room'); assert.equal(c.tab, order[0] ? 'chat' : 'contacts');
  f.net.held[order[1]!]!.release(); await drain();
  assert.equal(c.tab, 'chat'); assert.equal(selected(c), 'new-dm'); assert.equal(c.opening, ''); assert.equal(f.count('/b/messages'), 0);
});

test('a failed superseded room read does not fail the direct message', async t => {
  const f = await fixture(t, { plugins: [dmPlugin()] }), c = await f.open('d1'), read = c.readRooms.bind(c); let fail!: (error: Error) => void, first = true;
  c.readRooms = () => { const run = read(); if (!first) return run; first = false; return new Promise((_, reject) => { fail = reject; }); };
  void c.openDM(['alice']); await drain(); f.net.hold = '/conversations?'; void c.loadRooms(); await drain();
  fail(new Error('late')); await drain(); assert.equal(c.error.textContent, ''); assert.equal(selected(c), 'a');
  f.net.held[0]!.release(); await drain(); assert.equal(selected(c), 'new-dm');
});

test('a direct message opened while hidden waits for the view to be shown', async t => {
  const f = await fixture(t, { plugins: [dmPlugin()] }), c = await f.open('d1');
  for (const hold of ['/open-dm', '/conversations?']) {
    (c.views.get('chat') as ChatView).pick('a'); await drain(); f.net.hold = hold; f.net.held = []; void c.openDM(['alice']); await drain();
    doc.hidden = true; doc.emit('visibilitychange'); FakeNode.writes = []; const before = f.net.calls.length;
    f.net.hold = ''; f.net.held[0]!.release(); await drain();
    assert.equal(f.net.calls.length, before); assert.equal(selected(c), 'a'); assert(!FakeNode.writes.some(n => node(c.root).contains(n)), 'hidden results leave the DOM alone');
    doc.hidden = false; doc.emit('visibilitychange'); await f.layout(c); assert.equal(selected(c), 'new-dm');
  }
});

for (const order of [['/workspaces', '/conversations?'], ['/conversations?', '/workspaces']]) for (const event of [false, true]) test(`a notice from another workspace opens its room when ${order[0]} answers first${event ? ' and an event arrives meanwhile' : ''}`, async t => {
  const f = await fixture(t, { drawers: [drawer('d1', { workspace_ext_id: '' })] }); f.net.workspaces.push({ workspace_ext_id: 'x', display_name: 'X' });
  const c = await f.open('d1'); assert.equal(c.workspace, 'w'); assert.equal(selected(c), 'a');
  f.net.hold = '/plugins/'; f.hub.open({ plugin: c.drawer.plugin_id, workspace: 'x', room: 'b' }); await drain();
  if (event) { f.events.send('conversation.updated', { workspace_id: 'x' }); await drain(); assert(f.net.held.some(h => h.path.includes('/conversations?')), 'the event reads the rooms before the workspace is loaded'); }
  const first = f.net.held.filter(h => h.path.includes(order[0]!)); f.net.held = f.net.held.filter(h => !first.includes(h)); f.net.hold = '';
  for (const held of first) held.release(); await drain(); for (const held of f.net.held.splice(0)) held.release(); await drain();
  assert.equal(c.workspace, 'x'); assert.equal(selected(c), 'b'); assert.equal(c.opening, '');
});

test('a direct message opened before a workspace switch is dropped', async t => {
  const f = await fixture(t, { plugins: [dmPlugin()], drawers: [drawer('d1', { workspace_ext_id: '' })] }); f.net.workspaces.push({ workspace_ext_id: 'x', display_name: 'X' });
  const c = await f.open('d1'); f.net.hold = '/conversations?'; void c.openDM(['alice']); await drain(); f.net.hold = '';
  c.selectWorkspace('x'); await drain(); f.net.held[0]!.release(); await drain(); assert.equal(c.workspace, 'x'); assert.equal(selected(c), 'a'); assert.equal(c.opening, '');
});

test('Dock and Float keep focus through the pending write and ignore a second press', async t => {
  const f = await fixture(t), c = await f.open('d1'), root = node(c.root);
  for (const [name, host] of [['dock', 'global'], ['float', 'drawer']] as const) {
    let open!: () => void; f.cards.state.gate = new Promise(resolve => { open = resolve; }); const before = f.cards.writes.length;
    const button = root.querySelector('.ec-' + name)!; button.focus(); press(button); press(button); await drain();
    assert.equal(f.cards.writes.length, before + 1);
    if (name === 'dock') {
      assert.equal(doc.activeElement, button); assert.equal(button.getAttribute('aria-disabled'), 'true');
      // A label change during the write must not replace the focused button.
      f.net.drawers = [drawer('d1', { label: 'renamed' })]; f.events.send('drawer.changed'); await drain(); assert.equal(doc.activeElement, button);
    }
    open(); await drain(); assert.equal(root.dataset.host, host); assert.equal(doc.activeElement, root, name + ' returns lost focus to the view'); await f.layout(c);
    assert.equal(root.querySelector('.ec-title')!.textContent, 'renamed');
  }
});

test('focus lost by a Dock returns once its card becomes active, unless the user moved it', async t => {
  for (const moved of [false, true]) {
    const f = await fixture(t), c = await f.open('d1'), root = node(c.root), grant = c.setGranted.bind(c); let late: (() => void) | undefined;
    c.setGranted = granted => { if (granted) late = () => grant(true); else grant(false); };
    const button = root.querySelector('.ec-dock')!, other = new FakeNode('button'); body.append(other); button.focus(); press(button); await drain();
    assert.equal(root.dataset.host, 'global'); assert(!c.active); assert.equal(doc.activeElement, body);
    if (moved) other.focus(); assert(late); late(); assert.equal(doc.activeElement, moved ? other : root); other.remove(); f.hub.dispose();
  }
});

test('a pending Dock never takes focus from a field the user moved to', async t => {
  const f = await fixture(t), c = await f.open('d1'), button = node(c.root).querySelector('.ec-dock')!, text = node(f.chat(c).composer.text);
  let open!: () => void; f.cards.state.gate = new Promise(resolve => { open = resolve; });
  button.focus(); press(button); await drain(); text.focus(); open(); await drain();
  assert.equal(doc.activeElement, text); assert.equal(node(c.root).dataset.host, 'drawer'); assert.equal(button.getAttribute('aria-disabled'), null);
});

test('a hidden card is not written to until it is shown', async t => {
  const f = await fixture(t, { drawers: [drawer('d1'), drawer('d2')], saved: ['d1', 'd2'].map(id => ({ id: 'gp-' + id, kind: 'ext-chat', data: { drawer_id: id } })) });
  f.cards.activate('gp-d1'); await drain(); const c = f.hub.controllers.get('d1')!, root = node(c.root); await f.layout(c);
  const written = (): FakeNode[] => FakeNode.writes.filter(n => root.contains(n));
  f.cards.activate('gp-d2'); await drain(); FakeNode.writes = [];
  f.net.drawers = [drawer('d1', { label: 'renamed', unread_count: 3 }), drawer('d2')];
  for (const kind of ['message.upsert', 'drawer.changed', 'plugin.status']) { f.events.send(kind, { conversation_ext_id: 'a' }); await drain(); }
  assert.deepEqual(written(), []);
  f.cards.activate('gp-d1'); await f.layout(c); assert.equal(root.getAttribute('aria-label'), 'renamed'); assert.equal(root.querySelector('.ec-title')!.textContent, 'renamed');
  FakeNode.writes = []; c.update({ ...c.drawer }); assert.deepEqual(written(), [], 'an unchanged drawer writes nothing');
});

test('dormant targets are bounded but drafts never count against the bound', async t => {
  const ids = Array.from({ length: dormantCap + 4 }, (_, i) => 'd' + i), f = await fixture(t, { drawers: ids.map(id => drawer(id)) });
  const kept = await f.open('d0'); f.type(kept, 'oldest'); for (const id of ids.slice(1)) await f.open(id); f.hub.close(); await drain();
  assert.equal(f.hub.controllers.size, dormantCap + 1); assert.equal(f.hub.controllers.get('d0'), kept); assert(!f.hub.controllers.has('d1'));
  await f.open('d0'); assert.equal(f.draft(kept), 'oldest');
});

test('a send that finishes after closing is no longer a draft', async t => {
  const f = await fixture(t), c = await f.open('d1'), pane = f.chat(c); pane.composer.text.value = 'sending'; f.net.hold = '/a/messages';
  node(pane.composer.sendButton).onclick!(); await drain(); assert.equal(f.count('POST /plugins/p/conversations/a/messages'), 1);
  f.hub.close(); await drain(); assert(f.hub.hasUnsavedDrafts(), 'an undelivered send blocks leaving');
  f.net.hold = ''; for (const held of f.net.held.splice(0)) held.release(); await drain(); assert(!f.hub.hasUnsavedDrafts());

  // Reopened while the send is still in flight: the stored message settles it.
  await f.open('d1'); const again = f.chat(c); again.composer.text.value = 'again'; f.net.hold = '/a/messages';
  node(again.composer.sendButton).onclick!(); await drain(); f.hub.close(); await drain(); f.net.hold = '';
  await f.open('d1'); for (const held of f.net.held) held.release(); f.events.send('message.upsert', { conversation_ext_id: 'a' }); await drain();
  assert(!f.hub.hasUnsavedDrafts()); assert.equal(f.draft(c), ''); assert.equal(f.count('POST /plugins/p/conversations/a/messages'), 2);
});


test('mail drafts outlive the view, block leaving until the server has them and are sent once', async t => {
  const f = await fixture(t, { drawers: [drawer('m1', { domain: 'mail' })] }), c = await f.open('m1'), mail = (): MailView => c.mail()!;
  assert.equal(mail().state.folder, 'inbox'); await mail().dock.compose({ to: ['bob@example.com'], subject: 'Hi' }); await drain();
  const store = c.drafts('w'), id = [...store.entries.keys()][0]!; assert(!f.hub.hasUnsavedDrafts(), 'a saved draft does not block');
  f.net.hold = '/mail/drafts/'; store.edit(id, 'body', 'typed'); f.hub.close(); await drain();
  assert(f.hub.hasUnsavedDrafts(), 'an unsaved draft blocks leaving'); assert(win.ExtDockHub!.hasUnsavedDrafts());
  f.net.hold = ''; for (const held of f.net.held.splice(0)) held.release(); await drain(); assert(!f.hub.hasUnsavedDrafts(), 'closing saved it');
  await f.open('m1'); assert.equal(c.drafts('w'), store); assert.equal(store.get(id)!.text('body'), 'typed');

  // Closed and reopened while the send is still out: it settles without a second one.
  f.net.hold = '/send'; void store.send(id); await drain(); f.hub.close(); await drain(); assert(f.hub.hasUnsavedDrafts());
  await f.open('m1'); assert.equal(store.get(id)!.busy, 'send'); f.net.hold = ''; for (const held of f.net.held.splice(0)) held.release(); await drain();
  assert(!f.hub.hasUnsavedDrafts()); assert.equal(store.get(id), undefined); assert.equal(f.count('POST /mail/drafts/' + id + '/send'), 1);
});

test('draft events reach only the mail of their workspace and never reload the drawers', async t => {
  const f = await fixture(t, { drawers: [drawer('m1', { domain: 'mail' }), drawer('d1')], saved: ['m1', 'd1'].map(id => ({ id: 'gp-' + id, kind: id === 'm1' ? 'ext-mail' : 'ext-chat', data: { drawer_id: id } })) });
  f.cards.activate('gp-m1'); await drain(); const c = f.hub.controllers.get('m1')!; await f.layout(c); const drawers = f.count('GET /drawers'), listed = (): number => f.count('GET /mail/drafts?'); let before = listed();
  const event = { plugin_id: 'p', workspace_ext_id: 'w', draft_id: 'd9', revision: 1, origin: 'human' };
  f.events.send('mail.draft.created', event); await drain(); assert.equal(listed(), before + 1); before = listed();
  f.events.send('mail.draft.updated', { ...event, workspace_ext_id: 'other' }); f.events.send('mail.draft.updated', { ...event, plugin_id: 'q' }, 'q'); await drain(); assert.equal(listed(), before);
  f.events.send('mail.draft.updated', { refetch: true }); await drain(); assert.equal(listed(), before + 1); assert.equal(f.count('GET /drawers'), drawers);

  // A hidden view does not read; showing it does. A new connection reads again.
  f.cards.activate('gp-d1'); await drain(); before = listed(); f.events.send('mail.draft.updated', { ...event, revision: 5 }); await drain(); assert.equal(listed(), before);
  f.cards.activate('gp-m1'); await f.layout(c); assert(listed() > before); before = listed(); f.events.onopen!(); await drain(); f.events.onopen!(); await drain(); assert(listed() > before);
});

test('mail remembers its look per workspace, bounds clean ones and forgets all when discarded', async t => {
  const f = await fixture(t, { drawers: [drawer('m1', { domain: 'mail', workspace_ext_id: '' })] }); for (let i = 0; i < 8; i++) f.net.workspaces.push({ workspace_ext_id: 'x' + i, display_name: 'X' });
  const c = await f.open('m1'); c.mail()!.layout('list-only'); c.mail()!.pick('t1'); await drain(); await c.mail()!.dock.compose(); await drain(); const dirty = c.drafts('w'), id = [...dirty.entries.keys()][0]!; f.net.fail = '/mail/drafts/'; dirty.edit(id, 'body', 'unsent');
  c.selectWorkspace('x0'); await drain(); assert.equal(c.mail()!.state.layout, 'split-right'); assert(f.hub.hasUnsavedDrafts());
  c.selectWorkspace('w'); await drain(); assert.equal(c.mail()!.state.layout, 'list-only'); assert.deepEqual(c.mail()!.state.expanded, ['t1']);
  for (let i = 0; i < 8; i++) { c.selectWorkspace('x' + i); await drain(); }
  assert.equal(c.draftStores.get('w'), dirty, 'unsaved work is never dropped'); assert(c.draftStores.size <= 6); assert(!c.draftStores.has('x0')); assert(c.mailStates.size <= 4);
  c.discard(); assert.equal(c.draftStores.size, 0); assert.equal(c.mailStates.size, 0); assert(!c.hasUnsavedDrafts());
});

test('a mail search hit opens its thread and says when it cannot', async t => {
  const f = await fixture(t, { drawers: [drawer('m1', { domain: 'mail' })] }), c = await f.open('m1'), hit = { conversation_ext_id: 'inbox', thread_root_id: 't1', ext_msg_id: 'm1' };
  await c.revealMail(c.mail()!, hit); assert.equal(c.mail()!.state.active, 't1'); assert.equal(node(c.error).textContent, '');
  await c.revealMail(c.mail()!, { ...hit, ext_msg_id: 'gone' }); assert.equal(node(c.error).textContent, 'js.extchat.message_not_loaded');
});

test('a search from a mail drawer asks for mail and opens it even without its envelope', async t => {
  const f = await fixture(t, { drawers: [drawer('m1', { domain: 'mail' }), drawer('d1')] }), hit = { ...message('m1', 10), conversation_ext_id: 'inbox', thread_root_id: 't1' };
  for (const [id, domain, tab] of [['m1', 'mail', 'mail'], ['d1', 'chat', 'chat']] as const) {
    const c = await f.open(id); f.net.hits = [hit]; c.showTab('search'); const pane = node(c.views.get('search')!.host);
    pane.querySelector('input')!.value = 'plan'; pane.querySelector('.ec-search-form')!.dispatchEvent(new Event('submit')); await drain();
    assert.equal(f.count('/search?q=plan&domain=' + domain + '&'), 1); press(pane.querySelector('.ec-search-hit')); await drain(); assert.equal(c.tab, tab);
    if (tab === 'mail') { assert.equal(c.mail()!.state.active, 't1'); assert.equal(node(c.error).textContent, ''); }
  }
});

test('Contacts and the mail reader both search all mail through their drawer', async t => {
  const f = await fixture(t, { drawers: [drawer('d1'), drawer('m1', { domain: 'mail' })] }), asked = (): number => f.count('/search?q=ann%40example.com&domain=mail&');
  const chat = await f.open('d1'); chat.showTab('contacts'); await drain();
  press(node(chat.views.get('contacts')!.host).querySelectorAll('button').find(n => n.textContent === 'Ann')!); await drain();
  press(node(chat.root).querySelector('.ec-contact-mail-search')); await drain(); assert.equal(chat.tab, 'search'); assert.equal(asked(), 1);

  const mail = await f.open('m1'); await mail.revealMail(mail.mail()!, { conversation_ext_id: 'inbox', thread_root_id: 't1', ext_msg_id: 'm1' });
  const menu = node(mail.mail()!.host).querySelector('.em-person-menu')!; Object.assign(menu, { open: true }); menu.dispatchEvent(new Event('toggle'));
  press(menu.querySelectorAll('.em-pop-item').find(n => n.textContent === 'js.extchat.mail_person_everywhere')!); await drain();
  assert.equal(mail.tab, 'search'); assert.equal(asked(), 2);
});

test('Escape closes a visible detail before the drawer', async t => {
  const f = await fixture(t), c = await f.open('d1'), hidden = new FakeNode('button'), detail = new FakeNode('button'); let closed = 0;
  for (const b of [detail, hidden]) { b.className = 'ec-detail-close'; b.onclick = () => { closed++; b.remove(); }; node(c.root).append(b); (b as FakeNode & { click(): void }).click = () => b.onclick!(); }
  hidden.hidden = true; const escape = (): void => doc.emit('keydown', { key: 'Escape', target: body });
  escape(); assert.equal(closed, 1); assert.equal(detail.parent, null); assert(f.sheet.hasAttribute('open'));
  escape(); assert.equal(closed, 1, 'a hidden detail is not a target'); assert(!f.sheet.hasAttribute('open'));
});

test('another drawer opening closes this one, and its own announcement does not', async t => {
  const f = await fixture(t), seen: unknown[] = []; doc.addEventListener('ws:drawer-open', e => { seen.push((e as CustomEvent).detail); });
  await f.open('d1'); assert.deepEqual(seen, [{ extChat: true }]); assert(f.hub.floating);
  doc.emit('tk:drawer-open', { detail: {} }); assert.equal(f.hub.floating, null);
});

test('disposal releases every owner and ignores answers still in flight', async t => {
  const f = await fixture(t, { drawers: [drawer('d1'), drawer('d2')] }), a = await f.open('d1'); f.type(a, 'draft'); press(node(a.root).querySelector('.ec-dock')); await drain(); await f.layout(a);
  const b = await f.open('d2'); f.net.hold = '/drawers'; f.events.send('drawer.changed'); await drain(); assert(f.net.held.length > 0);
  win.emit('pagehide', { persisted: true }); assert(f.events.closed); win.emit('pageshow', { persisted: true }); assert.equal(FakeEventSource.all.length, 2); assert.equal(f.hub.controllers.size, 2);
  win.emit('pagehide', { persisted: false }); for (const held of f.net.held) held.release(); await drain();
  assert(a.disposed && b.disposed); assert.equal(f.hub.controllers.size, 0); assert(FakeEventSource.all.every(source => source.closed)); assert.equal(FakeResizeObserver.live.size, 0);
  assert.equal(f.cards.pickers.size, 0); assert.equal(f.cards.saved().length, 1, 'the saved card stays for the next page'); assert.equal(win.WsExtChat, undefined); assert.equal(win.ExtDockHub, undefined);
  for (const selector of ['#ecdrawer', '.ec-handle', '.ec-popover', '.ec-sheet']) assert.equal(body.querySelector(selector), null, selector);
  assert(!win.listeners.some(l => l.type === 'beforeunload')); assert.deepEqual(doc.listeners, []); assert.equal(timers.size, 0);
});
