import { test } from 'node:test';
import assert from 'node:assert/strict';
import { waitUntil } from '../../../internal/wstestutil/js/testwait.mjs';
import { rasterInfo } from './mail-html-frame.ts';
import { ApiError } from './api.ts';
import type { ChatAPI } from './api.ts';
import { detailPanel } from './detail-panel.ts';
import { MailDraftStore } from './mail-draft-store.ts';
import { pageSize, rowCap } from './mail-list-model.ts';
import type { MailFolder, MailMessage, MailState, MailSummary } from './mail-list-model.ts';
import type { MailView as View } from './mail-view.ts';

// Small DOM with connection, focus loss, scroll loss on detach and layout
// boxes. Timers and observers report only when a test asks.
type Handler = (event: Event) => void;
type StyleLike = Record<string, string> & { setProperty(name: string, value: string): void; getPropertyValue(name: string): string };
const makeStyle = (): StyleLike => { const values = new Map<string, string>(), style = {} as StyleLike; style.setProperty = (name, value) => { values.set(name, value); style[name] = value; }; style.getPropertyValue = name => values.get(name) || style[name] || ''; return style; };
class Node {
  children: Node[] = []; parent: Node | null = null; dataset: Record<string, string> = {}; attributes = new Map<string, string>(); style: StyleLike = makeStyle();
  className = ''; text = ''; value = ''; title = ''; type = ''; href = ''; download = ''; target = ''; dateTime = ''; hidden = false; disabled = false; checked = false; indeterminate = false; open = false; tabIndex = -1; top = 0; box = { top: 0, bottom: 100, left: 0, right: 100 }; content: Node | null = null; shadow: Node | null = null; markup = ''; srcdoc = ''; nodeType: number;
  onclick: ((event: object) => void) | null = null; onchange: (() => void) | null = null; onsubmit: ((event: object) => void) | null = null; revealed = 0; moves = 0;
  listeners = new Map<string, Handler[]>(); readonly tag: string;
  readonly classList = {
    add: (...names: string[]): void => { for (const name of names) this.classList.toggle(name, true); }, remove: (...names: string[]): void => { for (const name of names) this.classList.toggle(name, false); },
    toggle: (name: string, on: boolean): void => { const names = this.className.split(' ').filter(n => n && n !== name); if (on) names.push(name); this.className = names.join(' '); },
  };
  constructor(tag: string, text = '') { this.tag = tag; this.text = text; this.nodeType = tag === '#text' ? 3 : 1; if (tag === 'template') this.content = new Node('#fragment'); }
  get isConnected(): boolean { let n: Node = this; while (n.parent) n = n.parent; return n === body; }
  get parentElement(): Node | null { return this.parent; }
  get firstElementChild(): Node | null { return this.children[0] || null; }
  get lastElementChild(): Node | null { return this.children.at(-1) || null; }
  get childElementCount(): number { return this.children.length; }
  get localName(): string { return this.tag; }
  get lastChild(): Node | null { return this.children.at(-1) || null; }
  get previousSibling(): Node | null { return this.parent?.children[this.parent.children.indexOf(this) - 1] || null; }
  get nextElementSibling(): Node | null { return this.parent?.children[this.parent.children.indexOf(this) + 1] || null; }
  get textContent(): string { return this.text + this.children.map(n => n.textContent).join(''); }
  set textContent(text: string) { this.replaceChildren(); this.text = text; }
  get scrollTop(): number { return this.isConnected ? this.top : 0; }
  set scrollTop(value: number) { if (this.isConnected) this.top = value; }
  contains(node: Node | null): boolean { for (let n = node; n; n = n.parent) if (n === this) return true; return false; }
  all(): Node[] { return [this, ...this.children.flatMap(n => n.all())]; }
  detach(): void { if (!this.parent) return; if (this.contains(dom.activeElement)) dom.activeElement = body; this.parent.children.splice(this.parent.children.indexOf(this), 1); this.parent = null; for (const n of this.all()) n.top = 0; }
  insertBefore(n: Node, before: Node | null): void { n.detach(); n.moves++; n.parent = this; const at = before ? this.children.indexOf(before) : -1; if (at < 0) this.children.push(n); else this.children.splice(at, 0, n); }
  append(...nodes: Node[]): void { for (const n of nodes) this.insertBefore(n, null); }
  prepend(...nodes: Node[]): void { for (const n of nodes.reverse()) this.insertBefore(n, this.children[0] || null); }
  replaceChildren(...nodes: Node[]): void { for (const n of [...this.children]) n.detach(); this.text = ''; this.append(...nodes); }
  replaceWith(n: Node): void { const next = this.nextElementSibling, p = this.parent!; this.detach(); p.insertBefore(n, next === n ? null : next); }
  remove(): void { this.detach(); }
  get innerHTML(): string { return this.markup; }
  set innerHTML(value: string) {
    this.markup = value;
    if (this.tag !== 'template' || !this.content) return;
    const root = this.content; root.replaceChildren(); const stack = [root];
    const re = /<(\/?)([a-zA-Z0-9-]+)((?:\s+[\w-]+="[^"]*")*)\s*(\/)>|([^<]+)/g;
    let m: RegExpExecArray | null;
    while ((m = re.exec(value)) !== null) {
      if (m[5] !== undefined) { if (m[5]) stack.at(-1)!.append(new Node('#text', m[5])); continue; }
      const name = m[2]!.toLowerCase(), node = new Node(name);
      for (const a of m[3]!.matchAll(/([\w-]+)="([^"]*)"/g)) node.setAttribute(a[1]!, a[2]!);
      stack.at(-1)!.append(node);
      if (m[1] === '/') { for (let i = stack.length - 1; i > 0; i--) if (stack[i]!.tag === name) { stack.length = i; break; } }
      else if (m[4] !== '/' && name !== 'img' && name !== 'br') stack.push(node);
    }
  }
  attachShadow(): Node { return (this.shadow ??= new Node('#shadow')); }
  setAttribute(k: string, v: string): void { this.attributes.set(k, v); }
  getAttribute(k: string): string | null { return this.attributes.get(k) ?? null; }
  removeAttribute(k: string): void { this.attributes.delete(k); }
  matches(selector: string): boolean { return selector.startsWith('.') ? this.className.split(' ').includes(selector.slice(1)) : selector === '[data-detail-mode]' ? !!this.dataset.detailMode : this.tag === selector; }
  querySelectorAll(selector: string): Node[] { return this.all().filter(n => n !== this && n.matches(selector)); }
  querySelector(selector: string): Node | null { return this.querySelectorAll(selector)[0] || null; }
  closest(selector: string): Node | null { for (let n: Node | null = this; n; n = n.parent) if (n.matches(selector)) return n; return null; }
  getBoundingClientRect(): object {
    // List rows stack up inside their scroller once a test gives them a height.
    const scroller = rowHeight && this.matches('.em-tree-row-group') ? this.closest('.em-list-scroll') : null, top = scroller ? this.parent!.children.indexOf(this) * rowHeight - scroller.scrollTop : 0, box = scroller ? { ...this.box, top, bottom: top + rowHeight } : this.box;
    return { ...box, width: box.right - box.left, height: box.bottom - box.top };
  }
  showPopover(): void { this.attributes.set('shown', 'true'); }
  hidePopover(): void { this.attributes.delete('shown'); }
  scrollIntoView(): void { this.revealed++; }
  setSelectionRange(): void { /* No text selection. */ }
  focus(): void { if (this.isConnected) dom.activeElement = this; }
  dispatchEvent(event: Event): boolean { for (let n: Node | null = this; n; n = event.bubbles ? n.parent : null) for (const h of n.listeners.get(event.type) || []) h(event); return true; }
  addEventListener(type: string, handler: Handler): void { this.listeners.set(type, [...this.listeners.get(type) || [], handler]); }
  removeEventListener(type: string, handler: Handler): void { this.listeners.set(type, (this.listeners.get(type) || []).filter(h => h !== handler)); }
}
let rowHeight = 0;
const body = new Node('body');
const dom = {
  body, documentElement: new Node('html'), activeElement: body as Node | null, hidden: false, dialog: null as Node | null, selection: null as { isCollapsed: boolean; anchorNode: Node } | null, getSelection: () => dom.selection, createElement: (tag: string) => new Node(tag), createElementNS: (_: string, tag: string) => new Node(tag), createTextNode: (text: string) => new Node('text', text),
  querySelector: (selector: string): Node | null => selector === 'dialog[open]' ? dom.dialog : null, addEventListener: () => { /* Menus only. */ }, removeEventListener: () => { /* Menus only. */ },
};
const timers = new Map<number, () => void>(); let timerID = 0;
const win = { wsT: (key: string, ...args: unknown[]) => [key.replace('js.extchat.', ''), ...args].join(' '), setTimeout: (run: () => void) => { timers.set(++timerID, run); return timerID; }, clearTimeout: (id: number) => { timers.delete(id); }, addEventListener: () => { /* Leave guard. */ }, removeEventListener: () => { /* Leave guard. */ }, WsHoldConfirm: { attach: (n: Node, o: { onConfirm(): void }) => { n.onclick = () => o.onConfirm(); } } };
class FakeResize {
  static live = new Set<FakeResize>(); readonly report: (entries: object[]) => void; readonly targets = new Set<Node>();
  constructor(report: (entries: object[]) => void) { this.report = report; }
  observe(node: Node): void { this.targets.add(node); FakeResize.live.add(this); }
  disconnect(): void { this.targets.clear(); FakeResize.live.delete(this); }
}
class FakeIntersection {
  static live = new Set<FakeIntersection>(); readonly report: (entries: object[]) => void; readonly root: Node | null; readonly targets = new Set<Node>();
  constructor(report: (entries: object[]) => void, options: { root?: Node } = {}) { this.report = report; this.root = options.root || null; }
  observe(node: Node): void { this.targets.add(node); FakeIntersection.live.add(this); }
  unobserve(node: Node): void { this.targets.delete(node); }
  disconnect(): void { this.targets.clear(); FakeIntersection.live.delete(this); }
}
const install = (values: object): void => { for (const [name, value] of Object.entries(values)) Object.defineProperty(globalThis, name, { value, configurable: true, writable: true }); };
install({ document: dom, window: win, HTMLElement: Node, ResizeObserver: FakeResize, clearTimeout: win.clearTimeout, getComputedStyle: (n: Node) => ({ overflow: n.style.overflow || 'visible' }) });
const { MailView } = await import('./mail-view.ts');

const node = (value: unknown): Node => value as Node;
const drain = async (): Promise<void> => { for (let i = 0; i < 8; i++) await new Promise<void>(resolve => setImmediate(resolve)); };
const runTimers = async (): Promise<void> => { for (const [id, run] of [...timers]) { timers.delete(id); run(); } await drain(); };
const measure = (n: Node, width: number): void => { for (const o of [...FakeResize.live]) if (o.targets.has(n)) o.report([{ target: n, contentRect: { width } }]); };
const intersect = (n: Node, on: boolean, only?: Node | null): void => { for (const o of [...FakeIntersection.live]) if (o.targets.has(n) && (only === undefined || o.root === only)) o.report([{ target: n, isIntersecting: on }]); };
const one = (root: Node, name: string): Node => { const hits = root.querySelectorAll('.' + name); assert.equal(hits.length, 1, name); return hits[0]!; };
const press = (n: Node): void => { assert(!n.disabled && !n.hidden, 'control is not usable'); n.onclick!({ target: n, preventDefault: () => { /* Nothing to prevent. */ } }); };
const flip = (n: Node, on: boolean): void => { n.checked = on; n.onchange!(); };

const folder = (id: string, extra: Partial<MailFolder> = {}): MailFolder => ({ folder_ext_id: id, folder_role: id, name: id, total_count: 9, unread_count: 3, draft_count: 0, agent_read_opt_in: false, mail: true, mail_triage: true, mail_folders: true, ...extra });
const mail = (id: string, extra: Partial<MailMessage> = {}): MailMessage => ({ ext_msg_id: id, folder_ext_id: 'inbox', folder_role: 'inbox', thread_root_id: 't', sent_at: '2026-12-01T00:00:00Z', sender_name: 'Ann', sender_email: 'ann@example.com', subject: 'Plan', text_md: 'text of ' + id, has_attachments: false, size_bytes: 10, is_starred: false, is_unread: false, server_state: 'live', ...extra });
interface Call { method: string; path: string; params: URLSearchParams; body: Record<string, unknown> }
interface Threads { [thread: string]: MailMessage[] }

function fixture(threads: Threads, folders: MailFolder[] = [folder('inbox'), folder('trash')], observers = false) {
  install({ IntersectionObserver: observers ? FakeIntersection : undefined }); FakeResize.live.clear(); FakeIntersection.live.clear(); timers.clear(); dom.hidden = false; dom.dialog = dom.selection = null; dom.activeElement = body; rowHeight = 0;
  const calls: Call[] = [], net = { threads, folders, hold: '', held: [] as (() => void)[], refuse: '', drafts: 0 };
  const summary = (id: string, rows: MailMessage[]): MailSummary => { const last = rows.at(-1)!; return { thread_id: id, message_count: rows.length, unread_count: rows.filter(m => m.is_unread).length, total_size_bytes: 10, has_attachments: rows.some(m => m.has_attachments), is_starred: rows.some(m => m.is_starred), server_state: rows.every(m => m.server_state === 'deleted_on_server') ? 'deleted_on_server' : 'live', latest_ext_msg_id: last.ext_msg_id, latest_sent_at: last.sent_at, subject: last.subject, sender_name: last.sender_name, sender_email: last.sender_email }; };
  const answer = ({ method, path, params, body: input }: Call): unknown => {
    if (net.refuse && path.includes(net.refuse)) throw new ApiError({ error: 'mail_action_unsupported', message: 'not here' });
    if (path === '/mail/folders') return { folders: net.folders };
    if (path === '/mail/threads') {
      const from = Number(params.get('cursor') || 0), to = from + Number(params.get('limit')), rows = Object.entries(net.threads).filter(([, mails]) => mails.some(m => m.folder_ext_id === params.get('folder_ext_id')));
      return { threads: rows.slice(from, to).map(([id, mails]) => summary(id, mails)), next_cursor: to < rows.length ? String(to) : '' };
    }
    if (path.startsWith('/mail/threads/')) return { messages: net.threads[decodeURIComponent(path.split('/').at(-1)!)] || [] };
    if (path === '/mail/drafts' && method === 'GET') return { drafts: [] };
    if (path === '/mail/drafts') return { draft: { draft_id: 'd' + ++net.drafts, revision: 1, origin: 'human', tab_open: true, has_notice_dot: false, to: [], cc: [], bcc: [], subject: '', body: '', attachments: [], ai_edited: false, updated_at: '', ...input } };
    return {};
  };
  const api = { room: (_: string, id: string) => '/room/' + id, plugin: (id: string) => '/' + id, call: async (raw: string, method = 'GET', input: Record<string, unknown> = {}): Promise<unknown> => {
    const url = new URL('http://t' + raw), call = { method, path: url.pathname, params: url.searchParams, body: input }; calls.push(call);
    if (net.hold && call.path.includes(net.hold)) await new Promise<void>(resolve => net.held.push(resolve));
    return structuredClone(answer(call));
  } } as unknown as ChatAPI;
  const sheet = new Node('div'); sheet.dataset.detailMode = 'overlay'; body.replaceChildren(sheet);
  const store = new MailDraftStore(api, 'p', 'w');
  const open = async (width = 1400, state?: MailState): Promise<View> => {
    const view = new MailView({ api, plugin: 'p', workspace: 'w', ctx: { plugin: 'p', mention: () => {}, channel: () => {}, quote: () => {} }, store, canSend: true, ...(state ? { state } : {}) });
    sheet.replaceChildren(node(view.host)); view.setActive(true); measure(sheet, width); await drain(); return view;
  };
  const of = (path: string): Call[] => calls.filter(c => c.path === path);
  return { api, calls, net, sheet, store, open, of, reads: (): string[][] => of('/mail/actions/mark-read').map(c => c.body.ext_msg_ids as string[]) };
}
const list = async (f: ReturnType<typeof fixture>, width = 1400): Promise<View> => { const view = await f.open(width); view.layout('list-only'); return view; };
const card = (view: View, id: string): Node => { const hit = node(view.host).all().find(n => n.dataset.message === id); assert(hit, 'missing message ' + id); return hit; };
const seg = (view: View, layout: string): Node => node(view.toolbar.host).all().find(n => n.tag === 'button' && n.dataset.layout === layout)!;

test('the panel width alone picks the layout, and the chosen one returns with the room', async () => {
  const f = fixture({ a: [mail('a1')], b: [mail('b1')] }), view = await f.open(1400), host = node(view.host), workspace = one(host, 'em-mail-workspace'); view.pick('a'); await drain();
  const now = (): unknown[] => [host.dataset.bp, host.dataset.rowDensity, workspace.dataset.layout, node(view.list.rows.get('a')!.row).className.split(' ')[0]];
  assert.deepEqual(now(), ['wide', 'wide', 'split-right', 'em-mail-row-card']);
  measure(f.sheet, 1279); assert.deepEqual(now(), ['medium', 'wide', 'split-bottom', 'em-mail-row-table']); assert(seg(view, 'split-right').hidden); assert.equal(seg(view, 'split-bottom').getAttribute('aria-pressed'), 'true');
  measure(f.sheet, 900); assert.deepEqual(now(), ['medium', 'medium', 'split-bottom', 'em-mail-row-table']);
  measure(f.sheet, 640); assert.deepEqual(now(), ['compact', 'compact', 'split-bottom', 'em-mail-row-table']); assert(!node(view.list.host).hidden && !node(view.reader.host).hidden, 'both panes stay on screen');
  assert.equal(view.state.layout, 'split-right', 'the preference is untouched');
  measure(f.sheet, 1280); assert.deepEqual(now(), ['wide', 'wide', 'split-right', 'em-mail-row-card']); assert.equal(view.reader.body!.thread, 'a');
  measure(f.sheet, 640); view.layout('list-only'); measure(f.sheet, 1400); assert.equal(workspace.dataset.layout, 'list-only'); assert(node(view.reader.host).hidden);
});

test('the breakpoints are for the panel around the view, rail included', async () => {
  const f = fixture({ a: [mail('a1')] }), view = await f.open(1280), host = node(view.host), workspace = one(host, 'em-mail-workspace'); view.pick('a'); await drain();
  const at = (width: number): unknown[] => { measure(f.sheet, width); return [host.dataset.bp, host.dataset.rowDensity, workspace.dataset.layout, seg(view, 'split-right').hidden]; };
  const observer = [...FakeResize.live].find(o => o.targets.has(f.sheet))!; assert(observer); assert(![...FakeResize.live].some(o => o.targets.has(host)));
  assert.deepEqual(at(719), ['compact', 'compact', 'split-bottom', true]); assert.deepEqual(at(720), ['medium', 'medium', 'split-bottom', true]);
  assert.deepEqual(at(959), ['medium', 'medium', 'split-bottom', true]); assert.deepEqual(at(960), ['medium', 'wide', 'split-bottom', true]);
  assert.deepEqual(at(1280), ['wide', 'wide', 'split-right', false]); assert.deepEqual(at(1279), ['medium', 'wide', 'split-bottom', true]); assert.deepEqual(at(1280), ['wide', 'wide', 'split-right', false]);
  // A hidden view ignores a report already on its way, and measures again when shown.
  view.setActive(false); observer.report([{ target: f.sheet, contentRect: { width: 640 } }]); assert.equal(host.dataset.bp, 'wide'); assert(![...FakeResize.live].some(o => o.targets.has(f.sheet)));
  view.setActive(true); assert.deepEqual(at(640), ['compact', 'compact', 'split-bottom', true]); view.dispose();
});

test('a view mounted outside a drawer measures itself', async () => {
  const f = fixture({ a: [mail('a1')] }), first = await f.open(); first.dispose();
  const view = new MailView({ api: first.options.api, plugin: 'p', workspace: 'w', ctx: first.ctx, store: f.store, canSend: true }), host = node(view.host);
  body.replaceChildren(host); view.setActive(true); measure(host, 720); await drain(); assert.equal(host.dataset.bp, 'medium'); view.dispose();
});

test('a narrow sidebar is a drawer that closes itself, a wide one a column that remembers', async () => {
  const f = fixture({ a: [mail('a1')] }), view = await f.open(800), side = node(view.sidebar.host); assert(side.matches('.drawer-closed'));
  press(node(view.toolbar.sidebarButton)); assert(!side.matches('.drawer-closed')); assert(node(view.sidebar.scrim).matches('.open')); node(view.sidebar.scrim).onclick!({}); assert(side.matches('.drawer-closed')); assert.equal(dom.activeElement, node(view.toolbar.sidebarButton));
  measure(f.sheet, 1300); assert(!side.matches('.collapsed') && !side.matches('.drawer-closed')); press(node(view.toolbar.sidebarButton)); assert(side.matches('.collapsed')); assert.equal(view.capture().sidebarCollapsed, true);
});

test('the rail is told what stands in for a hidden folder pane, and only when that changes', async () => {
  const f = fixture({ a: [mail('a1')] }, [folder('trash', { unread_count: 0 }), folder('inbox')]), view = await f.open(1300); let told = 0; view.options.onRail = () => { told++; };
  const toggle = (): void => press(node(view.toolbar.sidebarButton)), unread = (): number | undefined => view.rail?.folders[0]!.unread, starred = (): boolean | undefined => view.rail?.starred, news = (): number => { const n = told; told = 0; return n; };
  assert.equal(view.rail, null, 'a wide column needs no stand-in'); toggle(); assert.equal(news(), 1); assert.deepEqual(view.rail, { folder: 'inbox', starred: false, unread: false, folders: [{ id: 'inbox', role: 'inbox', name: 'inbox', unread: 3 }, { id: 'trash', role: 'trash', name: 'trash', unread: 0 }] });
  // Redraws, other layouts, opened mails and answers without news say nothing.
  measure(f.sheet, 1301); view.layout('list-only'); view.pick('a'); view.refresh(); await drain(); assert.equal(news(), 0);
  f.net.folders = [folder('trash', { unread_count: 0 }), folder('inbox', { unread_count: 2 })]; view.refresh(); await drain(); assert.equal(news(), 1); assert.equal(unread(), 2);
  view.filter({ starred_only: true }); await drain(); assert.equal(news(), 1); assert.equal(starred(), true); view.filter({ query: 'plan' }); await drain(); assert.equal(news(), 0, 'a search is not a shortcut');
  toggle(); assert.equal(news(), 1); assert.equal(view.rail, null); f.net.folders = [folder('inbox', { unread_count: 7 })]; view.refresh(); await drain(); assert.equal(news(), 0, 'nothing to say beside an open pane');
  // Below the wide breakpoint the pane is a drawer: closed first, then opened and closed.
  measure(f.sheet, 900); assert.equal(news(), 1); assert.equal(unread(), 7); measure(f.sheet, 640); assert.equal(news(), 0); toggle(); assert.equal(news(), 1); assert.equal(view.rail, null); node(view.sidebar.scrim).onclick!({}); assert.equal(news(), 1); assert.equal(unread(), 7);
  view.setActive(false); f.net.folders = [folder('inbox', { unread_count: 1 })]; view.refresh(); await drain(); assert.equal(news(), 0, 'a hidden view does nothing'); view.setActive(true); await drain(); assert.equal(news(), 1); assert.equal(unread(), 1); view.dispose();
});

test('a folder picked from outside does what the folder pane does', async () => {
  const folders = [folder('inbox'), folder('drafts', { draft_count: 1 }), folder('trash')], picked = async (pick: (view: View, id: string) => void): Promise<unknown[]> => {
    const f = fixture({ a: [mail('a1')] }, folders), view = await f.open(900), menu = one(node(view.host), 'em-draft-menu'); let got: unknown[] = [];
    for (const id of ['trash', 'drafts', 'drafts']) { pick(view, id); await drain(); got = [...got, view.state.folder, view.rail?.folder, menu.hidden, view.sidebar.open, f.of('/mail/threads').length]; }
    view.dispose(); return got;
  };
  const { MailRailShortcuts } = await import('./mail-rail-shortcuts.ts');
  const pane = await picked((view, id) => { press(node(view.toolbar.sidebarButton)); press(one(node(view.sidebar.host).all().find(n => n.dataset.folder === id)!, 'em-folder-btn')); });
  const rail = await picked((view, id) => { const shortcuts = new MailRailShortcuts(); shortcuts.update(view); press(node(shortcuts.nodes[1]).children.find(n => n.dataset.shortcut === 'folder:' + id)!); });
  assert.deepEqual(rail, pane); assert.equal(rail[5], 'drafts'); assert.equal(rail[7], false, 'the drafts are listed');
});

test('an unread row says so in every layout and density, a read one never', async () => {
  const f = fixture({ a: [mail('a1', { is_unread: true })], b: [mail('b1')] }), view = await f.open(1400), rows = ['a', 'b'].map(id => node(view.list.rows.get(id)!.row));
  for (const [width, layout, kind] of [[1400, 'split-right', 'em-mail-row-card'], [1400, 'list-only', 'em-mail-row-table'], [900, 'list-only', 'em-mail-row-table'], [640, 'list-only', 'em-mail-row-table']] as const) {
    measure(f.sheet, width); view.layout(layout); const at = width + ' ' + layout;
    assert.deepEqual(rows.map(row => [row.matches('.' + kind), row.matches('.unread'), one(row, 'em-compact-unread-dot').hidden, one(row, 'em-col-status').dataset.icon]), [[true, true, false, 'mail'], [true, false, true, 'mail-open']], at);
  }
  assert.equal(one(rows[0]!, 'em-compact-unread-dot').getAttribute('aria-label'), 'mail_unread');
  view.pick('a'); assert(rows[0]!.matches('.unread')); assert.equal(rows[0]!.getAttribute('aria-expanded'), 'true');
});

test('every layout shows the order of the list and offers all four, in step with the heading', async () => {
  const f = fixture({ a: [mail('a1')], b: [mail('b1')] }), view = await f.open(1400), menu = one(node(view.toolbar.host), 'em-sort-menu'), summary = menu.children[0]!, items = menu.querySelectorAll('.em-sort-item'), head = one(node(view.list.host), 'em-list-table-head');
  const asked = (): string[] => { const last = f.of('/mail/threads').at(-1)!.params; return [last.get('sort_by')!, last.get('sort_dir')!]; };
  const pressed = (): number[] => items.flatMap((item, i) => item.getAttribute('aria-pressed') === 'true' ? [i] : []);
  const modes = [['date', 'desc', 'mail_date ▾'], ['date', 'asc', 'mail_date ▴'], ['size', 'desc', 'mail_size ▾'], ['size', 'asc', 'mail_size ▴']] as const; assert.equal(items.length, modes.length);
  for (const [width, layout] of [[1400, 'split-right'], [1400, 'split-bottom'], [1400, 'list-only'], [900, 'split-bottom'], [640, 'split-bottom'], [520, 'list-only']] as const) {
    measure(f.sheet, width); view.layout(layout); const at = width + ' ' + layout; assert.equal(head.hidden, layout === 'split-right', at);
    for (let n = menu as Node | null; n; n = n.parent) assert(!n.hidden, at + ': the control is on screen');
    // The last one first, so that every step is a change.
    for (const i of [3, 2, 1, 0]) {
      const [by, dir, text] = modes[i]!; press(items[i]!); await drain(); const why = at + ' ' + by + ' ' + dir;
      assert.deepEqual(asked(), [by, dir], why); assert.deepEqual(pressed(), [i], why); assert.equal(summary.textContent, text, why); assert(summary.getAttribute('aria-label')!.startsWith('mail_sort_by'), why);
      for (const name of ['date', 'size']) { const b = one(head, 'em-col-' + name); assert.equal(b.matches('.active'), name === by, why); assert.equal(b.dataset.dir, name === by ? dir : '', why); }
    }
  }
  const calls = f.of('/mail/threads').length; press(items[0]!); await drain(); assert.equal(f.of('/mail/threads').length, calls, 'the order already shown is not read again');
  view.layout('list-only'); press(one(head, 'em-col-size')); await drain(); assert.deepEqual(asked(), ['size', 'desc']); assert.deepEqual(pressed(), [2]); assert.equal(summary.textContent, 'mail_size ▾');
  press(one(head, 'em-col-size')); await drain(); assert.deepEqual(asked(), ['size', 'asc']); assert.deepEqual(pressed(), [3]);
});

test('the advanced search keeps its boxes together and its two actions in one row', async () => {
  const f = fixture({ a: [mail('a1')] }), view = await f.open(), menu = one(node(view.toolbar.host), 'em-adv-menu'), form = one(menu, 'em-pop-form'), boxes = one(form, 'em-pop-checks').querySelectorAll('.em-pop-check'), [clear, apply] = one(form, 'em-pop-actions').children;
  assert(menu.children[0]!.matches('.em-adv-btn')); assert.deepEqual(boxes.map(n => n.textContent), ['mail_filter_attachment', 'mail_filter_unread', 'mail_filter_starred', 'mail_filter_ai']); assert.equal(form.querySelectorAll('.em-pop-check').length, 4); assert.equal(form.querySelectorAll('.ec-field').length, 5);
  assert(clear!.matches('.em-pop-clear')); assert(apply!.matches('.primary')); assert.equal(apply!.type, 'submit');
  const [sender] = form.querySelectorAll('input'); sender!.value = ' ann '; boxes[1]!.children[0]!.checked = true; form.onsubmit!({ preventDefault: () => { /* Nothing to prevent. */ } }); await drain();
  const sent = f.of('/mail/threads').at(-1)!.params; assert.equal(sent.get('sender'), 'ann'); assert.equal(sent.get('unread_only'), 'true'); assert(menu.children[0]!.matches('.has-filter'));
  sender!.value = 'left over'; menu.open = true; menu.dispatchEvent(new Event('toggle')); assert.equal(sender!.value, 'ann', 'opening shows the filter in force');
  press(clear!); await drain(); assert.equal(f.of('/mail/threads').at(-1)!.params.get('sender'), null); assert(!menu.open);
});

test('rows carry no buttons, open in place side by side and keep one action bar each', async () => {
  const f = fixture({ a: [mail('a1'), mail('a2')], b: [mail('b1')], c: [mail('c1')] }), view = await list(f);
  press(node(view.list.rows.get('a')!.row)); press(node(view.list.rows.get('b')!.row)); await drain();
  assert.deepEqual(view.state.expanded, ['a', 'b']);
  for (const row of view.list.rows.values()) assert.equal(node(row.row).querySelectorAll('button').length, 0);
  for (const id of ['a', 'b']) one(node(view.list.rows.get(id)!.host), 'em-tree-action-bar'); assert.equal(view.list.rows.get('c')!.body, null);
  assert(node(view.list.rows.get('a')!.host).textContent.includes('text of a2')); assert(!node(view.toolbar.host).querySelector('.em-tb-collapse-all-pill')!.hidden);
  press(one(node(view.list.rows.get('a')!.host), 'em-tree-collapse-link')); assert.deepEqual(view.state.expanded, ['b']);
  view.collapseAll(); assert.deepEqual(view.state.expanded, []); assert.equal(node(view.list.host).querySelectorAll('.em-tree-action-bar').length, 0);
});

test('a mail alone in its row is answered from the action bar only', async () => {
  const f = fixture({ a: [mail('a1')] }), view = await list(f); view.pick('a'); await drain();
  const at = card(view, 'a1'), replies = (n: Node): boolean[] => ['reply', 'reply-all', 'forward'].map(kind => !one(n, 'em-msg-' + kind).hidden);
  assert.deepEqual(replies(at), [false, false, false]); assert(!one(at, 'em-star-input').hidden && !one(at, 'em-msg-collapse').hidden);
  const bar = one(node(view.list.rows.get('a')!.host), 'em-tree-action-bar'); for (const kind of ['reply', 'reply-all', 'forward']) assert(!one(bar, 'em-act-' + kind).hidden);
  // With a second mail the bar answers the last one, so each needs its own buttons again.
  f.net.threads.a = [mail('a1'), mail('a2')]; view.refresh(); await drain(); assert.equal(card(view, 'a1'), at, 'the body is not rebuilt'); assert.deepEqual(replies(at), [true, true, true]); view.toggle('a', 'a2'); assert.deepEqual(replies(card(view, 'a2')), [true, true, true]);
  const g = fixture({ a: [mail('a1')] }), split = await g.open(); split.pick('a'); await drain(); assert.deepEqual(replies(card(split, 'a1')), [true, true, true]);
});

test('the icon that empties a folder keeps its name, says what a hold does and still empties', async () => {
  const f = fixture({ a: [mail('a1')] }), view = await f.open(), empty = one(node(view.host), 'em-empty-btn');
  assert.equal(empty.textContent, 'mail_folder_empty'); assert.equal(empty.title, 'mail_folder_empty · js.hold.hint');
  press(empty); await drain(); assert(f.calls.some(c => c.method === 'POST' && c.path.includes('empty')), 'a confirmed hold empties the folder');
});

test('a linked draft follows the AI permission of its folder', async () => {
  const f = fixture({ a: [mail('a1')] }), view = await f.open(); dom.documentElement.dataset.rid = 'lead-1';
  const seed = { source_conversation_ext_id: 'inbox', ai_linked_session_key: 'lead-1' }; await view.dock.compose(seed); await drain();
  const hint = one(node(view.host), 'em-comp-ai-excluded'); assert(!hint.hidden); assert(hint.textContent.includes('inbox'));
  f.net.folders = [folder('inbox', { agent_read_opt_in: true }), folder('trash')]; view.allowFolderAI(true); await drain(); assert(hint.hidden);
  f.net.folders = [folder('inbox'), folder('trash')]; view.refresh(); await drain(); assert(!hint.hidden); delete dom.documentElement.dataset.rid;
});

test('a refresh leaves row, body and focus in place', async () => {
  const f = fixture({ a: [mail('a1')], b: [mail('b1')] }), view = await list(f); view.pick('a'); await drain();
  const row = node(view.list.rows.get('a')!.row), body = card(view, 'a1'); row.focus(); f.net.threads.a = [mail('a1', { is_starred: true })]; view.refresh(); await drain();
  assert.equal(node(view.list.rows.get('a')!.row), row); assert.equal(card(view, 'a1'), body); assert.equal(dom.activeElement, row); assert(row.querySelector('.em-star-input')!.checked);
});

// A folder of single mails named t0, t1 and so on, each its own thread.
const many = (count: number): Threads => Object.fromEntries(Array.from({ length: count }, (_, i) => ['t' + i, [mail('m' + i)]]));
const ends = (view: View): { top: Node; bottom: Node } => ({ top: one(node(view.list.host), 'em-list-sentinel-top'), bottom: one(node(view.list.host), 'em-list-footer').children[0]! });
const pull = async (view: View, end: Node): Promise<void> => { intersect(end, true, node(view.list.scroll)); await drain(); };
const fill = async (view: View): Promise<void> => { while (view.listing.threads.length < rowCap) await pull(view, ends(view).bottom); };

test('an opened row keeps the very same heading', async () => {
  const f = fixture({ a: [mail('a1', { has_attachments: true }), mail('a2')] }), view = await list(f), row = node(view.list.rows.get('a')!.row);
  const look = (): unknown[] => row.all().slice(1).map(n => [n.tag, n.className, n.text, n.title, n.hidden, [...n.attributes]]), closed = look(); view.pick('a'); await drain();
  assert(row.matches('.is-expanded-head')); assert.deepEqual(look(), closed);
});

test('reaching an end reads one page, however often it is reported', async () => {
  const f = fixture(many(1000), undefined, true), view = await list(f), { bottom, top } = ends(view), pages = (): number => f.of('/mail/threads').length; assert(top.hidden); let before = pages();
  f.net.hold = '/mail/threads'; intersect(bottom, true, node(view.list.scroll)); intersect(bottom, true, node(view.list.scroll)); await drain(); assert.equal(pages(), before + 1);
  f.net.hold = ''; f.net.held.shift()!(); await drain(); assert.equal(pages(), before + 1, 'the next page needs a new report'); assert.equal(view.listing.threads.length, pageSize * 2);
  assert([...FakeIntersection.live].some(o => o.targets.has(bottom)), 'the end is watched again');
  await fill(view); await pull(view, bottom); assert.equal(view.listing.threads[0]!.thread_id, 't50'); assert.equal(view.listing.threads.length, rowCap); assert.equal(view.list.rows.size, rowCap); assert(!top.hidden);
  before = pages(); await pull(view, top); assert.equal(pages(), before + 1); assert.equal(view.listing.threads[0]!.thread_id, 't0'); assert.equal(view.list.rows.size, rowCap); assert(top.hidden);
});

test('rows on screen stay put, unmoved in the document, while others come and go', async () => {
  const f = fixture(many(900), undefined, true), view = await list(f), scroll = node(view.list.scroll), { bottom, top } = ends(view); await fill(view); rowHeight = 30; scroll.scrollTop = 560 * 30 + 7; view.pick('t560'); await drain();
  const row = node(view.list.rows.get('t560')!.host), open = card(view, 'm560'), moves = [row.moves, open.moves], at = (): number => (row.getBoundingClientRect() as { top: number }).top, was = at();
  await pull(view, bottom); assert.equal(scroll.scrollTop, 510 * 30 + 7); assert.equal(at(), was); assert(!view.list.rows.has('t0')); await pull(view, bottom); assert.equal(at(), was);
  await pull(view, top); assert.equal(at(), was); assert.equal(node(view.list.rows.get('t560')!.host), row); assert.equal(card(view, 'm560'), open); assert.deepEqual([row.moves, open.moves], moves, 'moving a row would reload its body');
});

test('focus moves to the list when its row leaves', async () => {
  const f = fixture(many(700), undefined, true), view = await list(f); await fill(view); node(view.list.rows.get('t0')!.row).focus(); await pull(view, ends(view).bottom); assert.equal(dom.activeElement, node(view.list.scroll));
});

test('selected mails and text leave the list only when the user asks for the page', async () => {
  const f = fixture(many(800), undefined, true), view = await list(f), { bottom } = ends(view), footer = node(view.list.host).querySelector('.em-list-footer')!, pages = (): number => f.of('/mail/threads').length; await fill(view);
  view.select('t3', true); let before = pages(); await pull(view, bottom); assert.equal(pages(), before); assert(view.selected.has('t3')); assert(footer.textContent.includes('mail_list_held'));
  press(one(footer, 'em-load-more')); await drain(); assert.equal(pages(), before + 1); assert.equal(view.selected.size, 0); assert(!footer.textContent.includes('mail_list_held'));
  dom.selection = { isCollapsed: false, anchorNode: node(view.list.rows.get('t60')!.row) }; before = pages(); await pull(view, bottom); assert.equal(pages(), before); dom.selection = null; await pull(view, bottom); assert.equal(pages(), before + 1);
});

test('a draft being written outlives the rows it came from', async () => {
  const f = fixture(many(800), undefined, true), view = await list(f); view.pick('t1'); await drain(); view.compose('reply', 't1', 'm1'); await drain();
  const composer = one(node(view.host), 'em-draft-composer-panel'), text = composer.querySelector('textarea')!; text.value = 'half a thought'; await fill(view); await pull(view, ends(view).bottom);
  assert.deepEqual(view.state.expanded, []); assert.equal(one(node(view.host), 'em-draft-composer-panel'), composer); assert(!composer.hidden); assert.equal(composer.querySelector('textarea'), text); assert.equal(text.value, 'half a thought');
});

test('an action keeps its other name for the style, so opening a mail does not resize the toolbar', async () => {
  const f = fixture({ a: [mail('a1')] }), view = await f.open(1400), names = (act: string): string[] => { const b = one(node(view.toolbar.host), 'em-act-' + act); return [b.textContent, b.getAttribute('data-other') || '']; };
  const closed = { read: names('read'), star: names('star') }; assert(closed.read[1] && closed.star[1] && closed.read[0] !== closed.read[1]);
  view.pick('a'); await drain(); assert.deepEqual(names('read'), [...closed.read].reverse()); assert.deepEqual([...names('star')].sort(), [...closed.star].sort());
});

test('the reader and its actions stay with a thread whose row is gone, and the start is one press away', async () => {
  const f = fixture(many(800), undefined, true), view = await f.open(); view.pick('t2'); await drain(); await fill(view); await pull(view, ends(view).bottom); await pull(view, ends(view).bottom);
  assert(!view.list.rows.has('t2')); assert.equal(view.reader.body!.thread, 't2'); assert(node(view.reader.host).textContent.includes('text of m2'));
  press(one(node(view.toolbar.host), 'em-act-star')); await drain(); assert.deepEqual(f.of('/mail/actions/star').map(c => c.body.ext_msg_ids), [['m2']]);
  node(view.list.scroll).scrollTop = 900; press(one(node(view.list.host), 'em-list-start')); await drain(); assert.equal(view.listing.threads[0]!.thread_id, 't0'); assert.equal(node(view.list.scroll).scrollTop, 0); assert.equal(view.listing.threads.length, pageSize); assert(node(view.list.host).querySelector('.em-list-before')!.hidden);
});

test('escaped previews are decoded and subjects stay as sent', async () => {
  const escaped = '&amp; &lt; &gt; &amp;lt;', long = [mail('a1', { text_md: '', plain_fallback: escaped, subject: escaped }), mail('a2', { subject: escaped }), mail('a3', { subject: escaped })];
  const f = fixture({ a: long }), view = await f.open(); view.pick('a'); await drain();
  assert.equal(one(node(view.list.rows.get('a')!.row), 'em-cell-subj-text').textContent, escaped); assert.equal(one(node(view.reader.host), 'em-reader-subject').textContent, escaped);
  assert.equal(one(card(view, 'a1'), 'em-msg-col-snippet').textContent, '& < > &lt;');
});

test('missing capabilities hide the actions and a refusal hides that one', async () => {
  const shown = (view: View): string[] => ['delete', 'read', 'spam', 'move', 'star'].filter(name => !one(node(view.toolbar.host), 'em-act-' + name).hidden);
  const plain = fixture({ a: [mail('a1')] }, [folder('inbox', { mail_triage: false, mail_folders: false })]), quiet = await plain.open(); quiet.pick('a'); await drain();
  assert.deepEqual(shown(quiet), []); assert(card(quiet, 'a1').querySelector('.em-star-input')!.disabled); assert(node(quiet.list.rows.get('a')!.row).querySelector('.em-star-input')!.disabled); assert(one(node(quiet.sidebar.host), 'em-sb-add-btn').hidden);
  const f = fixture({ a: [mail('a1')] }, [folder('inbox', { unsupported_actions: { 'mail/star': true } })]), view = await f.open(); assert.deepEqual(shown(view), ['delete', 'read', 'spam', 'move']);
  assert(one(node(view.toolbar.host), 'em-act-delete').disabled, 'nothing is selected yet'); view.pick('a'); await drain(); f.net.refuse = '/mail/actions/spam'; press(one(node(view.toolbar.host), 'em-act-spam')); await drain();
  assert.deepEqual(shown(view), ['delete', 'read', 'move']); assert.equal(one(node(view.host), 'em-mail-notice').hidden, false);
});

test('actions on the selection name each matching message and permanent deletion needs the trash', async () => {
  const f = fixture({ a: [mail('a1'), mail('a2', { server_state: 'deleted_on_server' }), mail('a3')], b: [mail('b1')], c: [mail('c1', { folder_ext_id: 'trash' })] }), view = await f.open();
  flip(node(view.list.rows.get('a')!.row).querySelector('.em-row-chk')!, true); flip(node(view.list.rows.get('b')!.row).querySelector('.em-row-chk')!, true);
  assert(one(node(view.toolbar.host), 'em-act-purge').hidden); press(one(node(view.toolbar.host), 'em-act-delete')); await drain();
  assert.deepEqual(f.of('/mail/actions/delete').map(c => c.body), [{ plugin_id: 'p', workspace_id: 'w', folder_ext_id: 'inbox', ext_msg_ids: ['a1', 'a3', 'b1'], permanent: false }]); assert.equal(view.selected.size, 0);
  view.pickFolder(f.net.folders[1]!); await drain(); view.pick('c'); await drain(); assert(one(node(view.toolbar.host), 'em-act-delete').hidden); press(one(node(view.toolbar.host), 'em-act-purge')); await drain();
  assert.deepEqual(f.of('/mail/actions/delete')[1]!.body, { plugin_id: 'p', workspace_id: 'w', folder_ext_id: 'trash', ext_msg_ids: ['c1'], permanent: true });
});

test('mails kept only here are marked in the row and on the message, and offer no server action', async () => {
  const f = fixture({ a: [mail('a1', { server_state: 'deleted_on_server' })], b: [mail('b1'), mail('b2', { server_state: 'deleted_on_server' })] }), view = await list(f); view.pick('a'); view.pick('b'); await drain();
  const badge = (n: Node): boolean => n.querySelectorAll('.em-local-copy').some(b => { for (let at: Node | null = b; at && at !== n; at = at.parent) if (at.hidden) return false; return true; });
  assert(badge(node(view.list.rows.get('a')!.row))); assert(!badge(node(view.list.rows.get('b')!.row))); assert(badge(card(view, 'a1'))); assert(!badge(card(view, 'b1'))); assert(badge(card(view, 'b2')));
  assert(card(view, 'a1').querySelector('.em-star-input')!.disabled); view.selectAll(false); view.state.active = 'a'; view.select('a', true); assert(one(node(view.toolbar.host), 'em-act-delete').disabled);
});

test('attachments link to the archive, the service or an outside address', async () => {
  const base = { mime: '', size_bytes: 3 }, attachments = [{ ...base, ext_ref: '', filename: 'kept.pdf', sha256: 'abc' }, { ...base, ext_ref: 'r/1', filename: 'live.txt' }, { ...base, ext_ref: '', filename: 'cloud', external_link: true, url: 'https://files.example.com/x' }, { ...base, ext_ref: '', filename: 'bad', external_link: true, url: 'javascript:alert(1)' }];
  const f = fixture({ a: [mail('a1', { attachments, has_attachments: true })] }), view = await f.open(); view.pick('a'); await drain();
  const chips = card(view, 'a1').querySelectorAll('.em-attach-chip'); assert.deepEqual(chips.map(c => c.tag), ['a', 'a', 'a', 'span']);
  const kept = new URL('http://t' + chips[0]!.href); assert.equal(kept.pathname, '/api/ext/chat/mail/archive/blobs/abc'); assert.deepEqual(Object.fromEntries(kept.searchParams), { plugin_id: 'p', workspace_ext_id: 'w', ext_msg_id: 'a1', download: '1' });
  assert(chips[1]!.href.startsWith('/api/ext/chat/')); assert.equal(chips[2]!.href, 'https://files.example.com/x'); assert.equal(chips[2]!.target, '_blank'); assert(chips[2]!.matches('.external')); assert.equal(chips[3]!.href, '');
});

test('only a body that is on screen and uncovered is read', async () => {
  const f = fixture({ a: [mail('a1', { is_unread: true })] }), view = await f.open(); view.pick('a'); await drain(); timers.clear();
  const at = card(view, 'a1').querySelector('.em-msg-card-body')!, shown = at.box, none = async (why: string): Promise<void> => { await view.markVisible(); assert.deepEqual(f.reads(), [], why); };
  at.box = { ...shown, top: 200, bottom: 300 }; await none('scrolled out'); at.box = { ...shown, bottom: 0 }; await none('not laid out'); at.box = shown;
  const cover = detailPanel(f.sheet as unknown as HTMLElement, 'cover'); await none('covered by a detail'); cover.close();
  dom.dialog = new Node('dialog'); await none('covered by a dialog'); dom.dialog = null; dom.hidden = true; await none('hidden page'); dom.hidden = false;
  await view.dock.compose(); await drain(); await none('covered by the composer'); node(view.host).querySelector('.em-draft-composer-panel')!.hidden = true;
  measure(f.sheet, 800); view.toggleSidebar(); await none('covered by the folder drawer'); view.toggleSidebar();
  view.setActive(false); await none('suspended'); view.setActive(true); await drain(); await view.markVisible(); assert.deepEqual(f.reads()[0], ['a1']);
  assert.equal(view.listing.details.get('a')![0]!.is_unread, false);
});

test('a body scrolled out sideways stays unread until it is reached', async () => {
  const f = fixture({ a: [mail('a1', { is_unread: true })] }), view = await f.open(); view.pick('a'); await drain(); timers.clear();
  const host = node(view.host), at = card(view, 'a1').querySelector('.em-msg-card-body')!, reader = node(view.reader.scroll), move = (left: number): void => { for (const n of [reader, at]) n.box = { top: 0, bottom: 100, left, right: left + 80 }; };
  const none = async (why: string): Promise<void> => { await view.markVisible(); assert.deepEqual(f.reads(), [], why); }; host.style.overflow = 'auto hidden'; host.box = { top: 0, bottom: 100, left: 0, right: 60 }; reader.style.overflow = 'auto';
  move(60); await none('past the right edge'); move(-80); await none('past the left edge'); host.style.overflow = 'visible'; host.box = { top: 0, bottom: 100, left: 0, right: 0 }; move(100); await none('outside the card itself');
  move(20); at.box = { top: 0, bottom: 100, left: 100, right: 180 }; await none('outside the reader'); move(20); await view.markVisible(); assert.deepEqual(f.reads(), [['a1']], 'a box that does not clip hides nothing');
});

test('observers decide what is near and seen, and a hidden view observes nothing', async () => {
  const f = fixture({ a: [mail('a1', { is_unread: true })] }, undefined, true), view = await f.open(); view.pick('a'); await drain(); await runTimers(); assert.deepEqual(f.reads(), [], 'nothing was reported on screen');
  const at = card(view, 'a1').querySelector('.em-msg-card-body')!; assert([...FakeIntersection.live].some(o => o.root === node(view.reader.scroll) && o.targets.has(at)));
  intersect(at, true); await runTimers(); assert.deepEqual(f.reads(), [['a1']]);
  view.setActive(false); assert.equal(FakeIntersection.live.size, 0); assert.equal(FakeResize.live.size, 0); assert.equal(timers.size, 0); view.setActive(true); await drain();
  view.layout('list-only'); await drain(); const inline = card(view, 'a1').querySelector('.em-msg-card-body')!; assert([...FakeIntersection.live].some(o => o.root === node(view.list.scroll) && o.targets.has(inline)), 'bodies in the list follow its scrolling');
});

test('a mail marked unread stays so while open, until it is opened again', async () => {
  const f = fixture({ a: [mail('a1')] }), view = await f.open(); view.pick('a'); await drain(); await runTimers(); press(one(node(view.toolbar.host), 'em-act-read')); f.net.threads.a = [mail('a1', { is_unread: true })]; await drain();
  assert.deepEqual(f.of('/mail/actions/mark-read').map(c => c.body.unread), [true]); await runTimers(); await view.markVisible(); assert.equal(f.reads().length, 1);
  view.toggle('a', 'a1'); view.toggle('a', 'a1'); await view.markVisible(); assert.deepEqual(f.of('/mail/actions/mark-read').map(c => c.body.unread), [true, false]);
});

test('without triage the older read position moves forward and then rests', async () => {
  const f = fixture({ a: [mail('a1', { is_unread: true }), mail('a2', { is_unread: true, sent_at: '2026-12-02T00:00:00Z' })] }, [folder('inbox', { mail_triage: false })]), view = await f.open(); view.pick('a'); await drain(); await runTimers();
  assert.deepEqual(f.of('/room/inbox/mark-read').map(c => c.body), [{ workspace_id: 'w', up_to_ext_msg_id: 'a2', up_to_ts_ms: Date.parse('2026-12-02T00:00:00Z') }]); assert.equal(f.reads().length, 0);
  // The server still calls it unread: nothing newer can be reported, so nothing repeats and the mail stays read here.
  view.refresh(); await drain(); for (let i = 0; i < 4; i++) await runTimers(); assert.equal(f.of('/room/inbox/mark-read').length, 1); assert.equal(timers.size, 0, 'no timer keeps coming back');
  assert.deepEqual(unreadIn(view, 'a'), [false, false, false]); assert.equal(view.listing.folder!.unread_count, 1, 'two of the three are read');
});

const unreadIn = (view: View, id: string): boolean[] => [node(view.list.rows.get(id)!.row).matches('.unread'), ...view.listing.details.get(id)!.map(m => m.is_unread)];
const older = [folder('inbox', { mail_triage: false }), folder('trash', { mail_triage: false })];

test('without triage a read outlives another folder and a rebuilt view, and only there', async () => {
  const f = fixture({ a: [mail('a1', { is_unread: true })], b: [mail('b1', { is_unread: true, sent_at: '2026-12-03T00:00:00Z' })], z: [mail('a1', { is_unread: true, folder_ext_id: 'trash' })] }, older), first = await f.open(); first.pick('a'); await drain(); await runTimers();
  const posts = (): number => f.of('/room/inbox/mark-read').length; assert.equal(posts(), 1); assert(node(first.list.rows.get('b')!.row).matches('.unread'), 'an unopened mail is not read');
  first.pickFolder(older[1]!); await drain(); await runTimers(); assert(node(first.list.rows.get('z')!.row).matches('.unread'), 'the same message id in another folder is another mail');
  first.pickFolder(older[0]!); await drain(); assert(!node(first.list.rows.get('a')!.row).matches('.unread')); first.pick('a'); await drain(); await runTimers(); assert.deepEqual(unreadIn(first, 'a'), [false, false]);
  first.setActive(false); const saved = first.capture(); first.dispose(); const second = await f.open(1400, saved); for (let i = 0; i < 4; i++) await runTimers();
  assert.deepEqual(unreadIn(second, 'a'), [false, false]); assert(node(second.list.rows.get('b')!.row).matches('.unread')); assert.equal(second.listing.folder!.unread_count, 2); assert.equal(posts(), 1, 'nothing is reported twice');
});

test('without triage an older mail is covered once it is seen, and a mail without a date never is', async () => {
  const f = fixture({ a: [mail('a1', { is_unread: true, sent_at: '2026-12-05T00:00:00Z' })], b: [mail('b1', { is_unread: true })], c: [mail('c1', { is_unread: true })], d: [mail('d1', { is_unread: true, sent_at: '' })] }, older), view = await f.open(); view.pick('a'); await drain(); await runTimers();
  assert(node(view.list.rows.get('b')!.row).matches('.unread'), 'the position alone reads nothing'); view.pick('b'); await drain(); await runTimers(); assert.deepEqual(unreadIn(view, 'b'), [false, false]);
  view.pick('d'); await drain(); await runTimers(); view.refresh(); await drain(); await runTimers(); assert.deepEqual(unreadIn(view, 'd'), [true, true]); assert(node(view.list.rows.get('c')!.row).matches('.unread'));
  assert.deepEqual(f.of('/room/inbox/mark-read').map(c => c.body.up_to_ext_msg_id), ['a1']);
});

test('without triage a refused read shows nothing as read', async () => {
  const f = fixture({ a: [mail('a1', { is_unread: true })] }, older), view = await f.open(); f.net.refuse = '/mark-read'; view.pick('a'); await drain(); await runTimers(); view.refresh(); await drain(); await runTimers();
  assert.equal(f.of('/room/inbox/mark-read').length, 1); assert.deepEqual(unreadIn(view, 'a'), [true, true]); assert.equal(view.listing.folder!.unread_count, 3);
});

test('without triage a read acknowledged after its view closed counts in the next one', async () => {
  const f = fixture({ a: [mail('a1', { is_unread: true })] }, older), first = await f.open(); first.pick('a'); await drain(); f.net.hold = '/room/inbox/mark-read'; await runTimers(); first.setActive(false); const saved = first.capture(); first.dispose();
  f.net.hold = ''; for (const go of f.net.held.splice(0)) go(); await drain(); const second = await f.open(1400, saved); for (let i = 0; i < 4; i++) await runTimers();
  assert.deepEqual(unreadIn(second, 'a'), [false, false]); assert.equal(f.of('/room/inbox/mark-read').length, 1);
});

test('a refused read is not repeated while the mail stays open', async () => {
  const f = fixture({ a: [mail('a1', { is_unread: true })] }), view = await f.open(); f.net.hold = '/mail/actions/mark-read'; view.pick('a'); await drain(); await runTimers(); assert.equal(f.reads().length, 1);
  f.net.refuse = '/mark-read'; f.net.hold = ''; for (const go of f.net.held.splice(0)) go(); await drain(); for (let i = 0; i < 4; i++) await runTimers();
  assert.equal(f.reads().length, 1); assert.equal(f.of('/room/inbox/mark-read').length, 1, 'the older way is tried once'); assert.equal(timers.size, 0);
});

test('a rebuilt view returns to its folder, layout, opened messages and scroll only after rows arrive', async () => {
  const threads = { a: [mail('a1'), mail('a2'), mail('a3')], b: [mail('b1')] }, f = fixture(threads), first = await list(f); first.pick('a'); first.pick('b'); await drain(); first.toggle('a', 'a1'); node(first.list.scroll).scrollTop = 66; first.sort('date'); await drain();
  first.pick('a'); first.pick('b'); await drain(); first.toggle('a', 'a1'); node(first.list.scroll).scrollTop = 66; first.setActive(false); const saved = first.capture(); first.dispose(); assert.equal(saved.listTop, 66); assert.equal(JSON.stringify(saved).includes('text of'), false, 'no mail text is kept');
  f.net.hold = '/mail/'; const second = await f.open(1400, saved); assert.equal(second.state.sort.dir, 'asc'); assert.equal(node(second.list.scroll).scrollTop, 0); assert.equal(second.capture().listTop, 66, 'leaving before the rows arrive loses nothing');
  f.net.hold = ''; for (let i = 0; i < 3; i++) { for (const go of f.net.held.splice(0)) go(); await drain(); }
  assert.equal(node(second.list.scroll).scrollTop, 66); assert.deepEqual(second.state.expanded, ['a', 'b']); assert.equal(second.layoutNow, 'list-only'); assert(card(second, 'a1').querySelector('.em-msg-card')!.matches('.expanded'));
  assert.notEqual(second.state, saved); node(second.list.scroll).scrollTop = 12; second.setActive(false); second.setActive(true); await drain(); assert.equal(node(second.list.scroll).scrollTop, 12);
});

test('an inactive view reads and draws nothing, and late answers change nothing', async () => {
  const f = fixture({ a: [mail('a1')] }), view = await f.open(); f.net.hold = '/mail/threads'; f.net.threads.late = [mail('late')]; view.refresh(); await drain(); view.setActive(false); const before = f.calls.length;
  view.refresh(); view.refreshDrafts(); view.settle(); await view.markVisible(); for (const go of f.net.held.splice(0)) go(); await drain(); assert.equal(f.calls.length, before); assert(!view.list.rows.has('late')); assert.equal(timers.size, 0);
  f.net.hold = ''; view.setActive(true); await drain(); assert(view.list.rows.has('late'));
  view.dispose(); view.dispose(); view.setActive(true); view.refresh(); await drain(); assert.equal(FakeResize.live.size, 0); assert.equal(f.store.hasUnsavedDrafts(), false);
});

test('drafts live in the store, so rebuilding the view keeps typed text and its guard', async () => {
  const f = fixture({ a: [mail('a1')] }), view = await f.open(); await view.dock.compose(); await drain(); const [entry] = [...f.store.entries.values()]; f.net.hold = '/mail/drafts/'; f.store.edit(entry!.id, 'subject', 'unsent words'); assert(f.store.hasUnsavedDrafts());
  const saved = view.capture(); view.dispose(); assert(f.store.hasUnsavedDrafts(), 'the view does not own the draft'); await f.open(1400, saved); assert.equal(f.store.get(entry!.id)!.text('subject'), 'unsent words'); assert(f.store.hasUnsavedDrafts());
});

test('answers carry the message, thread and folder they belong to', async () => {
  const f = fixture({ a: [mail('a1', { mail_meta: { subject: '', to: ['me@example.com'], cc: ['cy@example.com'] } }), mail('a2')] }), view = await f.open(); view.pick('a'); await drain();
  press(card(view, 'a1').querySelector('.em-msg-reply-all')!); await drain(); const sent = f.calls.find(c => c.method === 'POST' && c.path === '/mail/drafts')!.body;
  assert.deepEqual([sent.source_conversation_ext_id, sent.reply_thread_id, sent.in_reply_to, sent.to, sent.cc], ['inbox', 'a', 'a1', ['ann@example.com', 'me@example.com'], ['cy@example.com']]);
  press(one(one(node(view.reader.host), 'em-tree-action-bar'), 'em-act-forward')); await drain(); const forward = f.calls.filter(c => c.method === 'POST' && c.path === '/mail/drafts')[1]!.body; assert.equal(forward.in_reply_to, undefined); assert.equal(forward.subject, 'Fwd: Plan'); assert(String(forward.body).includes('> text of a2'));
});

test('a search hit opens its message even when its row was never loaded', async () => {
  const f = fixture({ a: [mail('a1')], root: [mail('r1', { folder_ext_id: 'trash' }), mail('r2', { folder_ext_id: 'trash' }), mail('r3', { folder_ext_id: 'trash' }), mail('r4', { folder_ext_id: 'trash' })] }), view = await list(f);
  assert.equal(await view.reveal('trash', 'root', 'r1'), true); assert.equal(view.state.folder, 'trash'); assert.deepEqual(view.state.expanded, ['root']); assert(card(view, 'r1').querySelector('.em-msg-card')!.matches('.expanded')); assert.equal(card(view, 'r1').revealed, 1);
  assert.equal(await view.reveal('trash', 'root', 'gone'), false); assert.equal(await view.reveal('nowhere', 'root', 'r1'), false);
});

test('a hit shown before the first load finished leaves a complete list', async () => {
  const f = fixture({ a: [mail('a1')], b: [mail('b1')] }); f.net.hold = '/mail/folders'; const view = await f.open(), found = view.reveal('inbox', 'b', 'b1'); f.net.hold = ''; for (const go of f.net.held.splice(0)) go(); await drain();
  assert.equal(await found, true); assert.deepEqual([...view.list.rows.keys()].sort(), ['a', 'b']); assert.equal(view.reader.body!.thread, 'b');
});

test('the mail reader resolves an escaped inline CID through its own archived blob', async t => {
  const sha = 'a'.repeat(64), msgId = 'a1&injected=1';
  const pngBytes = (() => { const b = new Uint8Array(24), v = new DataView(b.buffer); v.setUint32(0, 0x89504e47); v.setUint32(4, 0x0d0a1a0a); b.set([73, 72, 68, 82], 12); v.setUint32(16, 20); v.setUint32(20, 10); return b; })();
  const urls: string[] = [], origFetch = globalThis.fetch, origBitmap = globalThis.createImageBitmap;
  t.after(() => install({ fetch: origFetch, createImageBitmap: origBitmap }));
  install({
    fetch: async (url: string) => { urls.push(String(url)); return new Response(pngBytes, { headers: { 'content-type': 'image/png' } }); },
    createImageBitmap: async (blob: Blob) => { const info = rasterInfo(new Uint8Array(await blob.arrayBuffer()))!; return { width: info.width, height: info.height, close: () => {} }; },
  });
  const message = mail(msgId, {
    body_html_sanitized: '<p>Hi</p><img src="cid:logo%40example.com" alt="Logo">', blocked_images: [], has_attachments: true,
    attachments: [{ ext_ref: '', filename: 'logo.png', mime: 'image/png', size_bytes: 24, sha256: sha.toUpperCase(), content_id: 'logo@example.com' }],
  });
  const f = fixture({ a: [message] }), view = await f.open();
  assert.deepEqual(urls, [], 'nothing loads before the reader shows the message');
  view.pick('a');
  const frame = (): Node | undefined => node(view.host).all().find(n => n.dataset.message === msgId)?.querySelector('.em-html-frame') ?? undefined;
  await waitUntil('reader cid blob request', () => urls.length === 1);
  const parsed = new URL(String(urls[0]), 'http://t');
  assert.equal(parsed.pathname, '/api/ext/chat/mail/archive/blobs/' + sha);
  assert.deepEqual([...parsed.searchParams.entries()], [['plugin_id', 'p'], ['workspace_ext_id', 'w'], ['ext_msg_id', msgId]]);
  assert(!String(urls[0]).includes('logo') && !String(urls[0]).includes('cid:'));
  await waitUntil('reader cid placed', () => frame()?.srcdoc.includes('data:image/png;base64,') ?? false);
  const doc = frame()!.srcdoc;
  assert(doc.includes('<p>Hi</p>')); assert(!doc.includes('cid:logo')); assert(!doc.includes('/api/ext/chat/mail/archive/blobs/'));
  assert.equal(frame()!.getAttribute('sandbox'), 'allow-popups allow-popups-to-escape-sandbox');
  view.dispose();
});

test('a view reports each read on its own and nothing for a dismissal or its end', async () => {
  const f = fixture({ a: [mail('a1')] }), told: string[] = [];
  const view = new MailView({ api: f.api, plugin: 'p', workspace: 'w', ctx: { plugin: 'p', mention: () => {}, channel: () => {}, quote: () => {} }, store: f.store, canSend: true, onSync: (source, error) => { told.push(source + ': ' + (error ?? 'ok')); } });
  f.sheet.replaceChildren(node(view.host)); view.setActive(true); measure(f.sheet, 1400); await drain(); assert.deepEqual([...new Set(told.splice(0))].sort(), ['folders: ok', 'list: ok']);
  const refresh = async (refuse: string): Promise<string[]> => { f.net.refuse = refuse; view.refresh(); await drain(); return told.splice(0); }, notice = one(node(view.host), 'em-mail-notice');
  assert.deepEqual(await refresh('/mail/threads'), ['folders: ok', 'list: not here'], 'folders that load do not clear the rows'); assert(!notice.hidden);
  assert.deepEqual(await refresh(''), ['folders: ok', 'list: ok']); assert(notice.hidden);
  assert.deepEqual(await refresh('/mail/folders'), ['folders: not here', 'list: ok']); assert(!notice.hidden);
  press(one(node(view.host), 'em-mail-notice-close')); assert.deepEqual(told, []); assert(notice.hidden);
  await refresh('/mail/folders'); assert(!notice.hidden, 'a new failure shows it again'); view.dispose(); view.dispose(); assert.deepEqual(told, []);
});

test('person chips parse addresses, build actions only on open and leave list senders alone', async () => {
  const { parsePerson } = await import('./mail-person-menu.ts');
  assert.deepEqual(parsePerson('"Ann Smith" <ann@example.com>'), { name: 'Ann Smith', address: 'ann@example.com' });
  assert.deepEqual(parsePerson('ann@example.com'), { name: '', address: 'ann@example.com' });
  assert.deepEqual(parsePerson('Ann Smith'), { name: 'Ann Smith', address: '' });
  const f = fixture({ a: [mail('a1', { mail_meta: { subject: 'Plan', to: ['Bob <bob@example.com>', ...Array.from({ length: 400 }, (_, i) => 'p' + i + '@example.com')], cc: ['Cee'], bcc: ['Secret <secret@example.com>'] } })] }), view = await list(f);
  view.pick('a'); await drain(); const root = card(view, 'a1'), menus = root.querySelectorAll('.em-person-menu');
  assert.equal(menus.length, 15); assert(menus.every(m => one(m, 'em-popover').childElementCount === 0));
  assert.equal(node(view.list.rows.get('a')!.row).querySelectorAll('.em-person-menu').length, 0);
  assert(root.textContent.includes('Secret <secret@example.com>'));
  const sender = menus[0]!, open = (menu: Node): void => { menu.open = true; menu.dispatchEvent(new Event('toggle')); };
  open(sender); const actions = one(sender, 'em-popover').children;
  assert.deepEqual(actions.map(n => n.textContent), ['mail_person_sender', 'mail_person_to', 'mail_person_cc', 'mail_person_any', 'mail_person_copy']);
  for (const [i, field] of (['sender', 'to', 'cc', 'participant'] as const).entries()) {
    view.state.filters = { ...view.state.filters, sender: 'old', to: 'old', cc: 'old', participant: 'old', query: 'old', subject: 'old', unread_only: true, starred_only: true, has_attachment: true, ai_allowed_only: true, server_state: 'live' };
    open(sender); press(one(sender, 'em-popover').children[i]!); await drain();
    const filters = view.state.filters;
    for (const key of ['sender', 'to', 'cc', 'participant', 'query', 'subject'] as const) assert.equal(filters[key], key === field ? 'ann@example.com' : '');
    assert.deepEqual([filters.unread_only, filters.starred_only, filters.has_attachment, filters.ai_allowed_only, filters.server_state], [true, true, true, true, 'live']);
  }
  const cc = menus.at(-1)!; open(cc); assert.equal(one(cc, 'em-popover').children.length, 4); press(one(cc, 'em-popover').children[2]!); await drain(); assert.equal(view.state.filters.cc, 'Cee');
  const rest = one(root, 'em-person-rest'); press(rest.previousSibling!); assert(rest.textContent.includes('p399@example.com')); assert.equal(root.querySelectorAll('.em-person-menu').length, 15);
  view.dispose();
});

test('person pills remove only their own field; Advanced Search fills To/Cc and clears an invisible participant', async () => {
  const f = fixture({ a: [mail('a1')] }), view = await f.open(), toolbar = node(view.toolbar.host);
  view.filter({ sender: 'Ann', to: 'Bob', cc: 'Cee', participant: 'Dee', query: 'plan' }); await drain();
  let pills = toolbar.querySelectorAll('.em-filter-remove'); assert.equal(pills.length, 4);
  assert(pills.every(n => n.getAttribute('aria-label')?.startsWith('mail_filter_remove')));
  assert(pills.at(-1)!.parent!.textContent.startsWith('mail_related: Dee'));
  for (const field of ['sender', 'to', 'cc', 'participant'] as const) {
    const remove = toolbar.querySelectorAll('.em-filter-remove')[0]!; press(remove); await drain(); assert.equal(view.state.filters[field], ''); assert.equal(view.state.filters.query, 'plan');
  }
  view.filter({ to: 'Bob', cc: 'Cee', participant: 'hidden' }); await drain();
  const menu = one(toolbar, 'em-adv-menu'); menu.open = true; menu.dispatchEvent(new Event('toggle'));
  const form = one(menu, 'em-pop-form'), inputs = form.all().filter(n => n.tag === 'input' && n.type === 'text');
  assert.deepEqual(inputs.map(n => n.value), ['', 'Bob', 'Cee', '']); inputs[1]!.value = 'New To'; inputs[2]!.value = 'New Cc';
  form.onsubmit!({ preventDefault() {} }); await drain(); assert.equal(view.state.filters.to, 'New To'); assert.equal(view.state.filters.cc, 'New Cc'); assert.equal(view.state.filters.participant, '');
  press(one(form, 'em-pop-clear')); await drain(); assert.equal(view.state.filters.to, ''); assert.equal(view.state.filters.cc, ''); view.dispose();
});

test('person all-folders action and address copying report confirmed success and failure', async () => {
  const { PersonMenu } = await import('./mail-person-menu.ts');
  timers.clear();
  const searches: string[] = [], copied: string[] = [];
  install({ navigator: { clipboard: { writeText: async (text: string) => { copied.push(text); } } } });
  const menu = new PersonMenu('Ann <ann@example.com>', { searchPerson() {}, searchAll: text => searches.push(text) }), host = node(menu.host), root = node(menu.root); body.replaceChildren(root);
  const open = (): void => { host.open = true; host.dispatchEvent(new Event('toggle')); };
  const feedback = one(root, 'em-person-feedback'); assert(!host.contains(feedback), 'a closed menu would hide its copy result');
  assert.equal(feedback.getAttribute('role'), 'status');
  open(); press(one(host, 'em-popover').children[4]!); assert.deepEqual(searches, ['ann@example.com']);
  open(); press(one(host, 'em-popover').children[5]!); await drain();
  assert.deepEqual(copied, ['ann@example.com']); assert.equal(feedback.textContent, 'mail_copied'); assert.equal(feedback.dataset.copyState, 'ok'); assert.equal(timers.size, 1);
  await runTimers(); assert.equal(feedback.textContent, ''); assert.equal(feedback.dataset.copyState, undefined); assert.equal(timers.size, 0);
  install({ navigator: { clipboard: { writeText: async () => { throw new Error('denied'); } } }, HTMLInputElement: Node, HTMLTextAreaElement: Node });
  open(); press(one(host, 'em-popover').children[5]!); await drain();
  assert.equal(feedback.textContent, 'mail_copy_failed'); assert.equal(feedback.dataset.copyState, 'error'); assert.equal(timers.size, 1);
  menu.dispose(); assert.equal(feedback.textContent, ''); assert.equal(timers.size, 0);
});

test('Copy HTML stays available without compose or answer buttons, and Copy thread HTML exports collapsed messages in both readers', async () => {
  let copied: string[] = [], failNative = false, execResult = false;
  install({
    navigator: { clipboard: { writeText: async (text: string) => { if (failNative) throw new Error('denied'); copied.push(text); } } },
    HTMLInputElement: Node, HTMLTextAreaElement: Node,
    document: { ...dom, execCommand: () => execResult },
  });
  const m1 = mail('m1', { sent_at: '2026-12-01T00:00:00Z', subject: 'First', body_html_sanitized: '<p>One</p>' });
  const m2 = mail('m2', { sent_at: '2026-12-02T00:00:00Z', subject: 'Second', plain_fallback: 'Two & <raw>' });
  const f = fixture({ solo: [m1], duo: [m2, m1] });
  const view = new MailView({ api: f.api, plugin: 'p', workspace: 'w', ctx: { plugin: 'p', mention: () => {}, channel: () => {}, quote: () => {} }, store: f.store, canSend: false });
  f.sheet.replaceChildren(node(view.host)); view.setActive(true); measure(f.sheet, 1400); await drain();

  // Single message in inline mode (canSend: false): Copy HTML visible, Copy thread HTML hidden.
  view.layout('list-only'); view.pick('solo'); await drain();
  const soloCard = card(view, 'm1'), soloCopy = one(soloCard, 'em-msg-copy-html'), soloStatus = one(soloCard, 'em-copy-status');
  assert(!soloCopy.hidden); assert.equal(soloStatus.getAttribute('role'), 'status');
  assert(one(node(view.list.rows.get('solo')!.host), 'em-copy-thread-html').hidden);
  press(soloCopy); await drain();
  assert.equal(copied.length, 1); assert.ok(copied[0]!.includes('<p>One</p>'));
  assert.equal(soloStatus.textContent, 'mail_copied'); assert.equal(soloCopy.dataset.copyState, 'ok');
  await runTimers(); assert.equal(soloStatus.textContent, ''); assert.equal(soloCopy.dataset.copyState, undefined);

  // Two-message thread in inline mode: includes collapsed m2 and sorts chronologically.
  view.pick('duo'); await drain();
  const inlineThreadBtn = one(node(view.list.rows.get('duo')!.host), 'em-copy-thread-html');
  assert(!inlineThreadBtn.hidden);
  copied = []; press(inlineThreadBtn); await drain();
  assert.equal(copied.length, 1);
  assert.ok(copied[0]!.startsWith('<section data-mail-thread-export="werkschaft">'));
  assert.ok(copied[0]!.indexOf('<h1>First</h1>') < copied[0]!.indexOf('<h1>Second</h1>'));
  assert.ok(copied[0]!.includes('<pre>Two &amp; &lt;raw&gt;</pre>'));

  // Split reader heading shows Copy thread HTML for >= 2 messages and clears feedback on hide/dispose.
  view.layout('split-right'); await drain();
  const readerBtn = one(node(view.reader.host), 'em-copy-thread-html'), readerStatus = one(node(view.reader.host).querySelector('.em-reader-top-bar')!, 'em-copy-status');
  assert(!readerBtn.hidden);
  failNative = true; execResult = false;
  press(readerBtn); await drain();
  assert.equal(readerStatus.textContent, 'mail_copy_failed'); assert.equal(readerBtn.dataset.copyState, 'error');
  assert(timers.size >= 1);
  view.setActive(false);
  assert.equal(readerStatus.textContent, ''); assert.equal(readerBtn.dataset.copyState, undefined); assert.equal(timers.size, 0);
  view.dispose();
  install({ document: dom });
});

test('Contacts profiles gate Mail search and prefer email with a display-name fallback', async () => {
  const { profile } = await import('./contacts-org-view.ts');
  for (const caps of [[], ['mail']]) for (const email of ['', 'ann@example.com']) {
    body.replaceChildren(); const parent = new Node('section'); body.append(parent); const searches: string[] = [];
    const api = { plugin: () => '/p', call: async () => ({ users: [{ ext_user_id: 'ann', display_name: 'Ann', email }] }) } as unknown as ChatAPI;
    profile(api, 'p', 'w', 'ann', new Set(caps), () => {}, parent as unknown as HTMLElement, text => searches.push(text)); await drain();
    const buttons = parent.querySelectorAll('.ec-contact-mail-search'); assert.equal(buttons.length, caps.length);
    if (buttons.length) { press(buttons[0]!); assert.deepEqual(searches, [email || 'Ann']); }
  }
});

test('an ext-chat controller routes Contacts and reader Mail searches and hits without mail metadata to Mail', async () => {
  const { TargetController } = await import('./controller.ts');
  const { SearchView } = await import('./search-view.ts');
  const f = fixture({ a: [mail('a1')] }), mailView = await f.open(), calls: URLSearchParams[] = [], tabs: string[] = [], revealed: string[] = [];
  const api = { call: async (path: string) => { calls.push(new URL('http://t' + path).searchParams); return { hits: [{ ext_msg_id: 'remote', conversation_ext_id: 'inbox', sender_display_name: 'Ann', plain_fallback: 'body', ts_ms: 0 }] }; } } as unknown as ChatAPI;
  const target = {
    hub: { api }, workspace: 'w', caps: new Set(['mail']), drawer: { plugin_id: 'p' }, kind: 'ext-chat', tab: 'chat',
    views: new Map<string, unknown>([['mail', mailView]]),
    showTab(tab: string) { this.tab = tab; tabs.push(tab); },
    revealMail(_view: View, m: { ext_msg_id: string }) { revealed.push(m.ext_msg_id); },
    jump() {},
  };
  const controller = target as unknown as InstanceType<typeof TargetController>;
  const search = TargetController.prototype.createView.call(controller, 'search') as InstanceType<typeof SearchView>;
  TargetController.prototype.searchMail.call(controller, 'ann@example.com'); await drain();
  assert.deepEqual(tabs, ['search']); assert.equal(calls[0]!.get('domain'), 'mail');
  press(one(node(search.host), 'ec-search-hit')); assert.equal(target.tab, 'mail'); assert.deepEqual(revealed, ['remote']);
  const input = node(search.host).all().find(n => n.tag === 'input')!; input.value = 'normal';
  one(node(search.host), 'ec-search-form').onsubmit!({ preventDefault() {} }); await drain();
  assert.equal(calls.at(-1)!.get('domain'), 'chat'); search.dispose(); mailView.dispose();
});
