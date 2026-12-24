import { query } from './api.ts';
import type { ChatAPI, Conversation, LiveEvent, Message, MessagePage } from './api.ts';
import { say } from './local-text.ts';
import { unescapeText } from './wsext-render.ts';

// Desktop notifications for incoming chat messages. Everything here is
// browser-local: preferences and the delivered ring live in localStorage and
// follow the browser profile, never the daemon.
export const noticePrefsKey = 'ws.extchat.notifications', noticeRingKey = 'ws.extchat.notified';
export const noticeTagPrefix = 'ws-extchat:';
const ringTTL = 30 * 60_000, ringCap = 200, roomCap = 500, freshFor = 10 * 60_000, roomsTTL = 60_000, tagLimit = 300;

export interface NoticeTarget { plugin: string; workspace: string; room: string }
export type NoticeState = 'off' | 'on' | 'muted';
interface Prefs { enabled: boolean; muted: boolean; rooms: Record<string, boolean> }
type Store = Pick<Storage, 'getItem' | 'setItem'>;
interface NativeBridge {
  notify(title: string, body: string, tag: string, options?: { urgency?: string }): boolean | Promise<boolean>;
  onClick?(run: (payload: { tag?: string }) => void): (() => void) | void;
}
interface BrowserNotice { onclick: ((event: Event) => void) | null; close(): void }
interface BrowserNotices { permission: string; requestPermission(): Promise<string>; new (title: string, options?: { body?: string; tag?: string }): BrowserNotice }

export const roomKey = (t: NoticeTarget): string => [t.plugin, t.workspace, t.room].join('::');
export function noticeTag(t: NoticeTarget, message: string): string { return noticeTagPrefix + [t.plugin, t.workspace, t.room, message].map(encodeURIComponent).join(':'); }
export function parseNoticeTag(tag: unknown): NoticeTarget | null {
  if (typeof tag !== 'string' || !tag.startsWith(noticeTagPrefix)) return null;
  const parts = tag.slice(noticeTagPrefix.length).split(':'); if (parts.length < 3) return null;
  try { const [plugin = '', workspace = '', room = ''] = parts.map(decodeURIComponent); return plugin && room ? { plugin, workspace, room } : null; } catch { return null; }
}

function browserStore(): Store | null { try { return typeof localStorage === 'undefined' ? null : localStorage; } catch { return null; } }
function record(value: unknown): Record<string, unknown> { return value && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : {}; }

// The bridge and the toast belong to the top page. A dashboard inside the shell
// is a same-origin frame of it.
function fromFrames<T>(name: string, fits: (value: unknown) => boolean = Boolean): T | null {
  for (const read of [() => window, () => window.parent, () => window.top]) {
    try { const value = (read() as unknown as Record<string, unknown> | null)?.[name]; if (fits(value)) return value as T; } catch { /* Another origin's frame. */ }
  }
  return null;
}
// A secondary Werkschaft window shows no notices, as its main window does.
// Read when needed: the shell may mark the window after this script loads.
const secondary = (): boolean => fromFrames('werkschaftSecondary', value => value === true) === true;
const nativeBridge = (): NativeBridge | null => { const bridge = fromFrames<NativeBridge>('werkschaftNotify'); return typeof bridge?.notify === 'function' ? bridge : null; };
const browserNotices = (): BrowserNotices | null => (globalThis as unknown as { Notification?: BrowserNotices }).Notification ?? null;
const toast = (text: string): void => { fromFrames<{ show?(text: string): void }>('WsToast')?.show?.(text); };

// On, muted for every chat, or off. Off is the default: only a click turns
// notifications on, because the browser asks for permission inside it.
export class NoticePrefs {
  readonly store: Store | null; readonly watchers = new Set<() => void>(); value: Prefs;
  constructor(store: Store | null = browserStore()) { this.store = store; this.value = this.read({ enabled: false, muted: false, rooms: {} }); }
  read(fallback: Prefs): Prefs {
    try {
      const text = this.store?.getItem(noticePrefsKey); if (!text) return fallback;
      const saved = record(JSON.parse(text)), rooms: Record<string, boolean> = {};
      for (const [key, muted] of Object.entries(record(saved.rooms))) if (typeof muted === 'boolean') rooms[key] = muted;
      return { enabled: saved.enabled === true, muted: saved.muted === true, rooms };
    } catch { return fallback; }
  }
  // Reads again first: another tab may have changed a different room.
  change(edit: (value: Prefs) => void): void {
    const value = this.read(this.value); edit(value); this.value = value;
    const keys = Object.keys(value.rooms); for (const key of keys.slice(0, Math.max(0, keys.length - roomCap))) delete value.rooms[key];
    try { this.store?.setItem(noticePrefsKey, JSON.stringify(value)); } catch { /* This tab still follows the change. */ }
    this.announce();
  }
  announce(): void { for (const run of [...this.watchers]) run(); }
  changedElsewhere(key: string | null): void { if (key !== null && key !== noticePrefsKey) return; this.value = this.read(key === null ? { enabled: false, muted: false, rooms: {} } : this.value); this.announce(); }
  subscribe(run: () => void): () => void { this.watchers.add(run); return () => { this.watchers.delete(run); }; }

  state(): NoticeState { return !this.value.enabled ? 'off' : this.value.muted ? 'muted' : 'on'; }
  // One click: off turns on, on mutes everything, muted sounds again.
  async toggle(): Promise<void> {
    if (this.state() !== 'off') { this.change(v => { v.muted = !v.muted; }); return; }
    if (await this.permitted()) this.change(v => { v.enabled = true; v.muted = false; });
  }
  disable(): void { this.change(v => { v.enabled = false; }); }
  async permitted(): Promise<boolean> {
    if (nativeBridge()) return true;
    const api = browserNotices(); if (!api) { toast(say('이 브라우저는 알림을 지원하지 않습니다', 'This browser does not support notifications')); return false; }
    let { permission } = api; if (permission === 'default') try { permission = await api.requestPermission(); } catch { permission = 'denied'; }
    if (permission !== 'granted') toast(say('브라우저 설정에서 알림이 차단되어 있습니다', 'Notifications are blocked in the browser settings'));
    return permission === 'granted';
  }
  // A choice made here wins over the service's own mute, in both directions.
  roomMuted(target: NoticeTarget, upstream = false): boolean { return this.value.rooms[roomKey(target)] ?? upstream; }
  toggleRoom(target: NoticeTarget, upstream = false): void { const next = !this.roomMuted(target, upstream), key = roomKey(target); this.change(v => { delete v.rooms[key]; v.rooms[key] = next; }); }
}

// One message notifies once per browser profile, however many tabs and frames
// receive its event, and not again after a reload.
export class NoticeRing {
  readonly store: Store | null; readonly local = new Set<string>();
  constructor(store: Store | null = browserStore()) { this.store = store; }
  async claim(id: string): Promise<boolean> {
    if (this.local.has(id)) return false;
    this.local.add(id); while (this.local.size > ringCap) this.local.delete(this.local.values().next().value!);
    const locks = typeof navigator === 'undefined' ? undefined : navigator.locks;
    if (!locks || !this.store) return this.take(id);
    try { return await locks.request('ws-extchat-notified', () => this.take(id)); } catch { return this.take(id); }
  }
  take(id: string): boolean {
    if (!this.store) return true;
    try {
      const now = Date.now(), saved: unknown = JSON.parse(this.store.getItem(noticeRingKey) || '[]');
      const rows = (Array.isArray(saved) ? saved : []).filter((row): row is [string, number] => Array.isArray(row) && typeof row[0] === 'string' && typeof row[1] === 'number' && now - row[1] < ringTTL);
      if (rows.some(row => row[0] === id)) return false;
      this.store.setItem(noticeRingKey, JSON.stringify([...rows, [id, now]].slice(-ringCap)));
    } catch { /* Without storage only this tab can tell. */ }
    return true;
  }
}

export function noticeText(m: Message, room: Conversation | undefined): { title: string; body: string } {
  const sender = m.sender_display_name || m.sender_ext_id, name = room?.display_name || '';
  const title = room && room.kind !== 'dm' && name && name !== sender ? sender + ' · ' + name : sender || name;
  let body = unescapeText(m.plain_fallback || m.text_md || '').replace(/\s+/g, ' ').trim();
  const files = m.attachments || [];
  if (!body && files.length) body = (files[0]!.mime?.startsWith('image/') ? say('사진', 'Photo') : say('파일', 'File')) + ' · ' + files[0]!.filename + (files.length > 1 ? ' +' + (files.length - 1) : '');
  const letters = Array.from(body); return { title: title.slice(0, 200), body: letters.length > 160 ? letters.slice(0, 159).join('') + '…' : body };
}

export interface NoticeHost {
  // Whether a chat drawer can show this workspace. Mail drawers never notify.
  serves(target: NoticeTarget): boolean;
  viewing(target: NoticeTarget): boolean;
  room(target: NoticeTarget): Conversation | undefined;
  open(target: NoticeTarget): void;
  // False in a paused frame of the shell. The frame on screen goes first.
  foremost(): boolean;
}
export class ChatNotifier {
  readonly api: ChatAPI; readonly host: NoticeHost; readonly prefs: NoticePrefs; readonly ring: NoticeRing;
  readonly queue = new Map<string, NoticeTarget>(); readonly lists = new Map<string, { at: number; rooms: Conversation[] }>();
  readonly shown = new Map<string, NoticeTarget>(); working: Promise<void> | null = null; disposed = false; release: () => void = () => {};
  constructor(api: ChatAPI, host: NoticeHost, prefs = new NoticePrefs(), ring = new NoticeRing()) {
    this.api = api; this.host = host; this.prefs = prefs; this.ring = ring;
    const off = nativeBridge()?.onClick?.(payload => { if (!secondary() && this.host.foremost()) this.clicked(payload?.tag); }); if (typeof off === 'function') this.release = off;
  }
  dispose(): void { this.disposed = true; this.queue.clear(); this.release(); this.prefs.watchers.clear(); }

  // Called for every message.upsert, on a hidden page too. A burst of events
  // for one room costs one read, and rooms are read one after another.
  handle(event: LiveEvent): void {
    if (this.disposed || this.prefs.state() !== 'on') return;
    const p = event.payload, target: NoticeTarget = { plugin: event.plugin_id, workspace: String(p.workspace_ext_id ?? p.workspace_id ?? ''), room: String(p.conversation_ext_id ?? p.conv_id ?? '') };
    if (p.refetch || !target.plugin || !target.room || !this.host.serves(target)) return;
    this.queue.set(roomKey(target), target);
    this.start();
  }
  start(): void { this.working ??= this.drain().finally(() => { this.working = null; if (this.queue.size && !this.disposed) this.start(); }); }
  async drain(): Promise<void> {
    for (;;) {
      const next = this.queue.entries().next().value; if (!next || this.disposed) return;
      this.queue.delete(next[0]); try { await this.check(next[1]); } catch { /* The next message tries again. */ }
    }
  }
  silent(target: NoticeTarget, room: Conversation | undefined): boolean { return this.disposed || this.prefs.state() !== 'on' || this.prefs.roomMuted(target, !!room?.is_muted); }
  async check(target: NoticeTarget): Promise<void> {
    const { plugin, workspace } = target, room = await this.roomOf(target);
    if (this.silent(target, room) || room?.kind === 'mail_folder') return;
    const page = await this.api.call<MessagePage>(this.api.room(plugin, target.room) + '/messages' + query({ workspace_id: workspace, limit: 1 }));
    const m = page.messages?.at(-1); if (!m || m.delivery_state !== 'committed' || m.sender_is_self || !m.sender_ext_id || m.sender_ext_id === 'system' || m.deleted_at_ms || m.mail_meta) return;
    // An edit, a reaction or a first sync also upserts messages that are old or read.
    if (Date.now() - m.ts_ms > freshFor || (page.local_last_read_ts_ms || 0) >= m.ts_ms) return;
    if (!this.host.foremost()) await new Promise<void>(resolve => { window.setTimeout(resolve, 400); });
    const seen = this.host.viewing(target), id = noticeTag(target, m.ext_msg_id);
    // Unclaimed, so the main window can still show it.
    if (secondary() && !seen) return;
    // A message seen in its room is claimed too, so a later edit stays quiet.
    if (!await this.ring.claim(id) || seen || this.silent(target, room)) return;
    await this.deliver(target, id, noticeText(m, room));
  }
  async roomOf(target: NoticeTarget): Promise<Conversation | undefined> {
    const known = this.host.room(target); if (known) return known;
    const key = JSON.stringify([target.plugin, target.workspace]), saved = this.lists.get(key), find = (rooms: Conversation[]): Conversation | undefined => rooms.find(c => c.conversation_ext_id === target.room);
    if (saved && Date.now() - saved.at < roomsTTL) { const hit = find(saved.rooms); if (hit) return hit; }
    const { conversations } = await this.api.call<{ conversations?: Conversation[] }>(this.api.plugin(target.plugin) + '/conversations' + query({ workspace_id: target.workspace }));
    this.lists.delete(key); this.lists.set(key, { at: Date.now(), rooms: conversations || [] }); while (this.lists.size > 8) this.lists.delete(this.lists.keys().next().value!);
    return find(conversations || []);
  }
  async deliver(target: NoticeTarget, id: string, { title, body }: { title: string; body: string }): Promise<void> {
    // The desktop bridge cuts long tags, so a click may bring back only the start.
    const tag = id.slice(0, tagLimit); this.shown.delete(tag); this.shown.set(tag, target); while (this.shown.size > ringCap) this.shown.delete(this.shown.keys().next().value!);
    try { if (await nativeBridge()?.notify(title, body, tag, { urgency: 'normal' }) === true) return; } catch { /* Fall back to the browser. */ }
    const Browser = browserNotices(); if (Browser?.permission !== 'granted') return;
    try { const notice = new Browser(title, { body, tag }); notice.onclick = () => { notice.close(); this.clicked(tag); }; } catch { /* Some browsers only allow this from a worker. */ }
  }
  // Tags of other features, such as ws-call-user, are not ours to answer.
  clicked(tag: unknown): boolean {
    if (this.disposed || typeof tag !== 'string' || !tag.startsWith(noticeTagPrefix)) return false;
    const target = this.shown.get(tag) || parseNoticeTag(tag); if (!target) return false;
    try { window.focus(); } catch { /* Focus can be refused. */ }
    this.host.open(target); return true;
  }
}
