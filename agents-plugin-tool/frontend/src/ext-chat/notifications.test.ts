import { test } from 'node:test';
import assert from 'node:assert/strict';
import type { ChatAPI, Conversation, LiveEvent, Message } from './api.ts';
import { ChatNotifier, NoticePrefs, NoticeRing, noticePrefsKey, noticeTag, noticeText, parseNoticeTag } from './notifications.ts';
import type { NoticeTarget } from './notifications.ts';

type Shown = { title: string; body: string; tag: string };
interface Page { wsT(key: string): string; werkschaftSecondary?: boolean; WsToast?: { show(text: string): void }; werkschaftNotify?: { notify(title: string, body: string, tag: string): boolean; onClick(run: (payload: { tag?: string }) => void): () => void }; focus(): void; setTimeout(run: () => void): number; focused: number }
const page: Page = { wsT: key => key, focused: 0, focus() { this.focused++; }, setTimeout(run) { queueMicrotask(run); return 1; } };
Object.defineProperty(globalThis, 'window', { value: page, configurable: true });

const memory = () => { const values = new Map<string, string>(); return { values, getItem: (key: string) => values.get(key) ?? null, setItem: (key: string, value: string) => { values.set(key, value); } }; };
const target: NoticeTarget = { plugin: 'p', workspace: 'w', room: 'r' };
const message = (id: string, extra: Partial<Message> = {}): Message => ({ ext_msg_id: id, delivery_state: 'committed', ts_ms: Date.now(), sender_ext_id: 'alice', sender_display_name: 'Alice', text_md: 'hi', plain_fallback: 'hi', deleted_at_ms: 0, ...extra } as Message);
const room = (extra: Partial<Conversation> = {}): Conversation => ({ conversation_ext_id: 'r', kind: 'dm', display_name: 'Alice', ...extra } as Conversation);

function desktop(accepts = true) {
  const shown: Shown[] = [], clicks = new Set<(payload: { tag?: string }) => void>();
  page.werkschaftNotify = { notify: (title, body, tag) => { if (accepts) shown.push({ title, body, tag }); return accepts; }, onClick: run => { clicks.add(run); return () => { clicks.delete(run); }; } };
  return { shown, click: (tag?: string) => { for (const run of clicks) run({ tag }); }, clicks };
}
function tab(store = memory()) {
  const state = { latest: message('m1') as Message | undefined, room: room(), viewing: false, read: 0, reads: 0, opened: [] as NoticeTarget[] };
  const api = { plugin: (id: string) => '/' + id, room: (_: string, id: string) => '/room/' + id, call: async () => { state.reads++; return { messages: state.latest ? [state.latest] : [], local_last_read_ts_ms: state.read }; } } as unknown as ChatAPI;
  const prefs = new NoticePrefs(store), notifier = new ChatNotifier(api, { serves: () => true, viewing: () => state.viewing, room: () => state.room, open: t => { state.opened.push(t); }, foremost: () => true }, prefs, new NoticeRing(store));
  const arrive = async (next?: Message): Promise<void> => {
    if (next) state.latest = next;
    notifier.handle({ plugin_id: 'p', payload: { workspace_ext_id: 'w', conversation_ext_id: 'r' } } as unknown as LiveEvent);
    while (notifier.working) await notifier.working;
  };
  return { state, prefs, notifier, arrive, store };
}

test('off by default, one click turns on, the next mutes every chat, and neither state reads messages', async () => {
  const { shown } = desktop(), t = tab();
  assert.equal(t.prefs.state(), 'off'); await t.arrive(); assert.deepEqual([shown.length, t.state.reads], [0, 0]);
  await t.prefs.toggle(); assert.equal(t.prefs.state(), 'on'); await t.arrive(); assert.deepEqual(shown.map(n => [n.title, n.body]), [['Alice', 'hi']]);
  await t.prefs.toggle(); assert.equal(t.prefs.state(), 'muted'); const before = t.state.reads; await t.arrive(message('m2')); assert.deepEqual([shown.length, t.state.reads], [1, before]);
  await t.prefs.toggle(); assert.equal(t.prefs.state(), 'on'); await t.arrive(message('m3')); assert.equal(shown.length, 2);
  t.prefs.disable(); assert.equal(t.prefs.state(), 'off');
});

test('one chat can be muted here, and a local choice wins over the service in both directions', async () => {
  const { shown } = desktop(), t = tab(); await t.prefs.toggle();
  t.prefs.toggleRoom(target); assert.equal(t.prefs.roomMuted(target), true); await t.arrive(); assert.deepEqual([shown.length, t.state.reads], [0, 0]);
  assert.equal(t.prefs.roomMuted({ ...target, room: 'other' }), false);
  t.prefs.toggleRoom(target); await t.arrive(); assert.equal(shown.length, 1);
  const upstream = tab(); await upstream.prefs.toggle(); upstream.state.room = room({ is_muted: true }); await upstream.arrive(message('u1')); assert.equal(shown.length, 1);
  upstream.prefs.toggleRoom(target, true); await upstream.arrive(message('u2')); assert.equal(shown.length, 2);
});

test('own, deleted, old, read and system messages stay quiet, and so does the room on screen', async () => {
  const { shown } = desktop(), t = tab(); await t.prefs.toggle();
  for (const extra of [{ sender_is_self: true }, { deleted_at_ms: 1 }, { ts_ms: Date.now() - 3_600_000 }, { sender_ext_id: 'system' }, { delivery_state: 'sending' }]) await t.arrive(message('quiet' + JSON.stringify(Object.keys(extra)), extra));
  assert.equal(shown.length, 0);
  const elsewhere = message('elsewhere'); t.state.read = elsewhere.ts_ms; await t.arrive(elsewhere); assert.equal(shown.length, 0, 'read in another place'); t.state.read = 0;
  t.state.viewing = true; await t.arrive(message('seen')); assert.equal(shown.length, 0);
  t.state.viewing = false; await t.arrive(); assert.equal(shown.length, 0, 'an edit of a message already seen stays quiet');
  await t.arrive(message('new')); assert.equal(shown.length, 1);
});

test('one message notifies once across tabs, repeated events and a reload', async () => {
  const { shown } = desktop(), store = memory(), first = tab(store); await first.prefs.toggle(); const second = tab(store);
  await Promise.all([first.arrive(), second.arrive()]); await first.arrive(); assert.equal(shown.length, 1);
  await tab(store).arrive(); assert.equal(shown.length, 1);
});

test('a preference changed in another tab applies here, and broken or missing storage does not', async () => {
  desktop(); const store = memory(), here = new NoticePrefs(store), there = new NoticePrefs(store); let told = 0; here.subscribe(() => { told++; });
  await there.toggle(); assert.equal(here.state(), 'off'); here.changedElsewhere('unrelated'); assert.equal(told, 0);
  here.changedElsewhere(noticePrefsKey); assert.deepEqual([here.state(), told], ['on', 1]);
  there.toggleRoom({ ...target, room: 'x' }); here.toggleRoom(target); assert.equal(new NoticePrefs(store).roomMuted({ ...target, room: 'x' }), true, 'one tab does not undo another');
  store.setItem(noticePrefsKey, '{broken'); assert.equal(new NoticePrefs(store).state(), 'off');
  const refused = { getItem: () => { throw new Error('denied'); }, setItem: () => { throw new Error('denied'); } }, prefs = new NoticePrefs(refused); await prefs.toggle(); assert.equal(prefs.state(), 'on');
});

test('a click opens only its own chat and leaves the tags of other features alone', async () => {
  const d = desktop(), t = tab(); await t.prefs.toggle(); await t.arrive(); page.focused = 0;
  d.click('ws-call-user:123'); d.click(); d.click('ws-extchat:'); assert.deepEqual([t.state.opened, page.focused], [[], 0]);
  d.click(d.shown[0]!.tag); assert.deepEqual([t.state.opened, page.focused], [[target], 1]);
  const odd = { plugin: 'p:1', workspace: '', room: 'a::b/한' }; assert.deepEqual(parseNoticeTag(noticeTag(odd, 'm')), odd);
  t.notifier.dispose(); assert.equal(d.clicks.size, 0);
});

test('without the desktop bridge a click asks the browser once and its notice opens the chat', async () => {
  const made: { title: string; tag?: string; onclick: (() => void) | null }[] = []; let asked = 0;
  class Browser { static permission = 'default'; static async requestPermission() { asked++; Browser.permission = 'granted'; return 'granted'; } onclick: (() => void) | null = null; title: string; tag?: string; constructor(title: string, options?: { tag?: string }) { this.title = title; this.tag = options?.tag; made.push(this); } close() {} }
  Object.defineProperty(globalThis, 'Notification', { value: Browser, configurable: true }); delete page.werkschaftNotify;
  try {
    const t = tab(); assert.equal(asked, 0); await t.prefs.toggle(); assert.deepEqual([asked, t.prefs.state()], [1, 'on']);
    await t.arrive(); assert.equal(made.length, 1); made[0]!.onclick!(); assert.deepEqual(t.state.opened, [target]);
    desktop(false); await t.arrive(message('m2')); assert.equal(made.length, 2, 'a refusing bridge falls back to the browser');
    delete page.werkschaftNotify; Browser.permission = 'denied'; const blocked = tab(); await blocked.prefs.toggle(); assert.equal(blocked.prefs.state(), 'off');
  } finally { delete (globalThis as { Notification?: unknown }).Notification; }
});

test('delivery uses the shell first, falls back to the browser once, and stays silent in a secondary window', async () => {
  const made: string[] = [];
  class Browser { static permission = 'granted'; static async requestPermission() { return Browser.permission; } onclick: (() => void) | null = null; constructor(title: string) { made.push(title); } close() {} }
  Object.defineProperty(globalThis, 'Notification', { value: Browser, configurable: true });
  try {
    const native = desktop(), t = tab(); await t.prefs.toggle();
    await t.arrive(); assert.deepEqual([native.shown.length, made.length], [1, 0], 'never both');
    Browser.permission = 'denied'; await t.arrive(message('m2')); assert.deepEqual([native.shown.length, made.length], [2, 0], 'browser permission does not block the shell');
    const off = tab(); await off.prefs.toggle(); assert.equal(off.prefs.state(), 'on');
    Browser.permission = 'granted'; page.werkschaftNotify = { notify: () => { throw new Error('gone'); }, onClick: () => () => {} };
    await t.arrive(message('m3')); assert.equal(made.length, 1, 'a failing shell falls back');

    const main = desktop(); page.werkschaftSecondary = true;
    await t.arrive(message('m4')); assert.deepEqual([main.shown.length, made.length], [0, 1]);
    delete page.werkschaftNotify; await t.arrive(message('m5')); assert.equal(made.length, 1, 'the browser does not stand in there');
    delete page.werkschaftSecondary; const other = desktop();
    await tab(t.store as ReturnType<typeof memory>).arrive(message('m4')); assert.equal(other.shown.length, 1, 'the main window still shows it');
    page.werkschaftSecondary = true; t.state.viewing = true; await t.arrive(message('m6'));
    delete page.werkschaftSecondary; await tab(t.store as ReturnType<typeof memory>).arrive(message('m6')); assert.equal(other.shown.length, 1, 'read in the secondary window');
  } finally { delete page.werkschaftSecondary; delete (globalThis as { Notification?: unknown }).Notification; }
});

test('without the shell a denied permission leaves notifications off and says so', async () => {
  const said: string[] = [];
  Object.defineProperty(globalThis, 'Notification', { value: class { static permission = 'denied'; }, configurable: true });
  delete page.werkschaftNotify; page.WsToast = { show: text => { said.push(text); } };
  try { const t = tab(); await t.prefs.toggle(); assert.deepEqual([t.prefs.state(), said.length], ['off', 1]); }
  finally { delete page.WsToast; delete (globalThis as { Notification?: unknown }).Notification; }
});

test('a notice names the sender and the group, and an attachment stands in for missing text', () => {
  assert.deepEqual(noticeText(message('m', { plain_fallback: 'a &lt;b&gt;\n c' }), room()), { title: 'Alice', body: 'a <b> c' });
  assert.equal(noticeText(message('m'), room({ kind: 'channel_public', display_name: 'Team' })).title, 'Alice · Team');
  const files = noticeText(message('m', { text_md: '', plain_fallback: '', attachments: [{ filename: 'a.png', mime: 'image/png' }, { filename: 'b.txt', mime: 'text/plain' }] as Message['attachments'] }), room());
  assert.deepEqual(files.body, 'js.extchat.photo · a.png +1'); assert.equal(Array.from(noticeText(message('m', { plain_fallback: '가'.repeat(500) }), room()).body).length, 160);
});
