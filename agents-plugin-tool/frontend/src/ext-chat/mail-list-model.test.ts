import { test } from 'node:test';
import assert from 'node:assert/strict';
import { ApiError } from './api.ts';
import type { ChatAPI } from './api.ts';
import { AcknowledgedReads, actionBatch, allows, breakpoint, copyMailState, defaultOpen, detailCap, detailReads, effectiveLayout, forwardSeed, MailListing, newMailState, pageSize, readCap, refreshPage, replySeed, rowCap, rowDensity, trailCap } from './mail-list-model.ts';
import type { MailFolder, MailMessage, MailSummary } from './mail-list-model.ts';

Object.defineProperty(globalThis, 'window', { value: { wsT: (key: string, ...args: unknown[]) => [key, ...args].join(' ') }, configurable: true });

const folder = (id: string, extra: Partial<MailFolder> = {}): MailFolder => ({ folder_ext_id: id, folder_role: id, name: id, total_count: 9, unread_count: 3, draft_count: 0, agent_read_opt_in: false, mail: true, mail_triage: true, mail_folders: true, ...extra });
const thread = (id: string, extra: Partial<MailSummary> = {}): MailSummary => ({ thread_id: id, message_count: 1, unread_count: 0, total_size_bytes: 10, has_attachments: false, is_starred: false, server_state: 'live', latest_ext_msg_id: id + '-last', latest_sent_at: '2026-12-01T00:00:00Z', subject: id, ...extra });
const mail = (id: string, extra: Partial<MailMessage> = {}): MailMessage => ({ ext_msg_id: id, folder_ext_id: 'inbox', folder_role: 'inbox', thread_root_id: 't', sent_at: '2026-12-01T00:00:00Z', sender_email: 'ann@example.com', subject: 'Plan', text_md: 'body', has_attachments: false, size_bytes: 10, is_starred: false, is_unread: false, server_state: 'live', ...extra });
const tick = (): Promise<void> => new Promise(resolve => setImmediate(resolve));

interface Call { path: string; params: URLSearchParams; body: Record<string, unknown> | undefined; signal: AbortSignal | undefined }
type Answer = (call: Call) => unknown;
function fixture(answer: Answer, state = newMailState()) {
  const calls: Call[] = [], told: string[] = [];
  const api = { call: async (path: string, _method = 'GET', body?: Record<string, unknown>, signal?: AbortSignal): Promise<unknown> => {
    const url = new URL('http://t' + path), call = { path: url.pathname, params: url.searchParams, body, signal }; calls.push(call); return answer(call);
  } } as unknown as ChatAPI;
  return { calls, told, listing: new MailListing(api, 'p', 'w', state, () => { /* Nothing renders here. */ }, (source, error) => { told.push(source + ': ' + (error ?? 'ok')); }), of: (path: string): Call[] => calls.filter(c => c.path === path) };
}
const folders = { folders: [folder('inbox'), folder('trash')] };

test('row and card breakpoints meet the agreed widths, and side by side returns when there is room', () => {
  assert.deepEqual([719, 720, 1279, 1280].map(breakpoint), ['compact', 'medium', 'medium', 'wide']);
  assert.deepEqual([719, 720, 959, 960].map(rowDensity), ['compact', 'medium', 'medium', 'wide']);
  assert.deepEqual((['compact', 'medium', 'wide'] as const).map(at => effectiveLayout('split-right', at)), ['split-bottom', 'split-bottom', 'split-right']);
  assert.equal(newMailState().layout, 'split-right', 'side by side is the default');
  assert.equal(effectiveLayout('list-only', 'wide'), 'list-only'); assert.equal(effectiveLayout('split-bottom', 'wide'), 'split-bottom');
});

test('an action needs its capability and is off once the server refused it', () => {
  assert(allows(folder('inbox'), 'delete')); assert(!allows(undefined, 'delete')); assert(!allows(folder('inbox', { mail_triage: false }), 'star'));
  assert(!allows(folder('inbox', { unsupported_actions: { 'mail/spam': true } }), 'spam')); assert(allows(folder('inbox', { unsupported_actions: { 'mail/spam': true } }), 'move'));
  assert(!allows(folder('inbox', { mail_folders: false }), 'folder-empty')); assert(allows(folder('inbox', { mail_triage: false }), 'folder-create'));
  assert(!allows(folder('inbox'), 'move', new Set(['move'] as const)));
});

test('an unsupported answer turns only that action off', async () => {
  const f = fixture(({ path }) => { if (path === '/mail/folders') return folders; if (path.startsWith('/mail/actions/')) throw new ApiError({ error: 'mail_action_unsupported', message: 'no' }); return {}; });
  await f.listing.loadFolders(); assert(f.listing.allows('spam'));
  await assert.rejects(f.listing.triage('spam', ['m'], { is_spam: true })); assert(!f.listing.allows('spam')); assert(f.listing.allows('delete'));
});

test('filters and sorting reach the server as real parameters and defaults are left out', async () => {
  const f = fixture(({ path }) => path === '/mail/folders' ? folders : { threads: [thread('a')] });
  await f.listing.refresh();
  assert.equal(f.of('/mail/threads')[0]!.params.toString(), 'plugin_id=p&workspace_id=w&folder_ext_id=inbox&sort_by=date&sort_dir=desc&limit=50');
  await f.listing.show(s => { s.filters = { query: 'q', sender: 'ann', to: 'bob', cc: 'cy', participant: 'dee', subject: 'plan', server_state: 'deleted_on_server', unread_only: true, has_attachment: true, starred_only: true, ai_allowed_only: true }; s.sort = { by: 'size', dir: 'asc' }; });
  const sent = Object.fromEntries(f.of('/mail/threads')[1]!.params);
  assert.deepEqual(sent, { plugin_id: 'p', workspace_id: 'w', folder_ext_id: 'inbox', query: 'q', sender: 'ann', to: 'bob', cc: 'cy', participant: 'dee', subject: 'plan', server_state: 'deleted_on_server', unread_only: 'true', has_attachment: 'true', starred_only: 'true', ai_allowed_only: 'true', sort_by: 'size', sort_dir: 'asc', limit: '50' });
});

// A folder that pages like the archive: a cursor names the last row passed and
// is only good for reading on. Rows keep their order when others come or go.
function archive(size: number, state = newMailState()) {
  const box = { keys: Array.from({ length: size }, (_, i) => i), most: 0 };
  const f = fixture(({ path, params }) => {
    if (path === '/mail/folders') return folders; if (path !== '/mail/threads') return { messages: [mail(path.split('/').at(-1)! + '-last')] };
    const cursor = params.get('cursor'), limit = Number(params.get('limit')), after = box.keys.filter(key => !cursor || key > Number(cursor)), page = after.slice(0, limit); box.most = Math.max(box.most, limit);
    return { threads: page.map(key => thread('t' + key)), next_cursor: after.length > limit ? String(page.at(-1)) : '' };
  }, state);
  const { listing } = f, shown = (): number[] => listing.threads.map(t => Number(t.thread_id.slice(1)));
  /** The rows shown are a gapless part of the folder in its order, and never more than the cap. */
  const whole = (): void => { const rows = shown(), at = box.keys.indexOf(rows[0]!); assert.deepEqual(rows, box.keys.slice(at, at + rows.length)); assert(rows.length <= rowCap); };
  const onward = async (rows: number): Promise<void> => { while (shown().at(-1)! < rows - 1) { await listing.load(true); whole(); } };
  return { ...f, box, shown, whole, onward };
}

test('paging joins overlapping pages without repeats', async () => {
  const f = fixture(({ path, params }) => {
    if (path === '/mail/folders') return folders;
    const from = Number(params.get('cursor') || 0), size = Number(params.get('limit'));
    // Each page repeats the last row of the one before, as a list that moved would.
    return { threads: Array.from({ length: size }, (_, i) => thread('t' + (Math.max(0, from - 1) + i))), next_cursor: String(Math.max(0, from - 1) + size) };
  });
  await f.listing.refresh(); assert.equal(f.listing.threads.length, pageSize);
  for (let i = 0; i < 20; i++) { await f.listing.load(true); assert.equal(new Set(f.listing.threads.map(t => t.thread_id)).size, f.listing.threads.length); assert(f.listing.threads.length <= rowCap); }
  assert.equal(f.of('/mail/threads').length, 21, 'one request for each page');
});

test('every row of a folder far beyond the cap can be reached, down and back up again', async () => {
  const f = archive(1730), { listing } = f, { state } = listing, seen = new Set<number>(); await listing.refresh();
  for (;;) { for (const key of f.shown()) seen.add(key); f.whole(); if (!listing.cursor) break; const before = f.shown().at(-1)!; await listing.load(true); assert.equal(f.shown().at(-1), Math.min(1729, before + pageSize)); }
  assert.equal(seen.size, 1730); assert.equal(f.shown().at(-1), 1729); assert(state.head); assert.equal(state.count, f.shown().length); assert.equal(f.of('/mail/threads').length, Math.ceil(1730 / pageSize));
  const end = f.calls.length; await listing.load(true); assert.equal(f.calls.length, end, 'the end asks for nothing more');
  seen.clear(); while (state.trail.length) { for (const key of f.shown()) seen.add(key); await listing.back(); f.whole(); } for (const key of f.shown()) seen.add(key);
  assert.equal(seen.size, 1730); assert.equal(f.shown()[0], 0); assert.equal(state.head, ''); const top = f.calls.length; await listing.back(); assert.equal(f.calls.length, top, 'nor does the top');
  await listing.load(true); f.whole(); assert.equal(f.shown().at(-1), rowCap + pageSize - 1, 'the way down goes on from the rows shown');
});

test('a refresh deep in a folder keeps the window, and so does a rebuilt list', async () => {
  const f = archive(1500); await f.listing.refresh(); await f.onward(1000); const before = f.shown(); await f.listing.refresh();
  assert.deepEqual(f.shown(), before); assert(f.box.most <= refreshPage); assert.equal(f.listing.threads.length, rowCap);
  const again = archive(1500, copyMailState(f.listing.state)); await again.listing.refresh(); assert.deepEqual(again.shown(), before);
  await again.listing.back(); again.whole(); assert.equal(again.shown()[0], before[0]! - pageSize); await again.onward(1500); assert.equal(again.shown().at(-1), 1499);
});

test('rows that came or went above the window neither repeat nor go missing on the way back', async () => {
  for (const change of [(keys: number[]) => [...keys, 120.5, 340.5].sort((a, b) => a - b), (keys: number[]) => keys.filter(key => key < 100 || key >= 130), (keys: number[]) => keys.filter(key => key >= 400)]) {
    const f = archive(1200); await f.listing.refresh(); await f.onward(1200); f.box.keys = change(f.box.keys);
    while (f.listing.state.trail.length) { const first = f.shown()[0]!; await f.listing.back(); f.whole(); assert(f.shown()[0]! <= first); }
    assert.equal(f.shown()[0], f.box.keys[0]); assert.equal(f.listing.state.head, '');
  }
});

test('restarting, sorting and filtering begin at the top and forget the way back', async () => {
  const f = archive(1200); await f.listing.refresh();
  for (const begin of [() => f.listing.restart(), () => f.listing.show(s => { s.sort = { by: 'size', dir: 'asc' }; }), () => f.listing.show(s => { s.filters.query = 'q'; })]) {
    await f.onward(900); assert(f.listing.state.trail.length); const before = f.of('/mail/threads').length; await begin();
    assert.equal(f.of('/mail/threads').length, before + 1); assert.equal(f.of('/mail/threads').at(-1)!.params.get('cursor'), null); assert.deepEqual(f.shown(), f.box.keys.slice(0, pageSize)); assert.deepEqual([f.listing.state.head, f.listing.state.trail], ['', []]);
  }
});

test('a list whose rows are all gone begins again at the top', async () => {
  const f = archive(1200); await f.listing.refresh(); await f.onward(1200); f.box.keys = f.box.keys.slice(0, 80); await f.listing.refresh();
  assert.deepEqual(f.shown(), f.box.keys.slice(0, pageSize)); assert.deepEqual([f.listing.state.head, f.listing.state.trail], ['', []]);
});

test('asking twice for a page reads it once', async () => {
  const f = archive(1200); await f.listing.refresh(); const count = (): number => f.of('/mail/threads').length; let before = count();
  await Promise.all([f.listing.load(true), f.listing.load(true), f.listing.back()]); assert.equal(count(), before + 1); await f.onward(900);
  before = count(); await Promise.all([f.listing.back(), f.listing.back(), f.listing.load(true)]); assert.equal(count(), before + 1); f.whole();
});

test('threads that left the list are closed and never read again', async () => {
  const f = archive(1200), { listing } = f, { state } = listing; await listing.refresh(); state.expanded = ['t1', 't3']; state.active = 't3'; state.open = { t1: ['t1-last'], t3: ['t3-last'] }; await listing.readOpened(); assert.equal(listing.details.size, 2);
  await f.onward(rowCap); assert.deepEqual(listing.leaving(1), f.box.keys.slice(0, pageSize).map(key => 't' + key)); assert.deepEqual(state.expanded, ['t1', 't3']); state.expanded.push('t599'); state.active = 't599'; await listing.readOpened();
  await listing.load(true); assert.deepEqual([state.expanded, state.active, Object.keys(state.open), [...listing.details.keys()]], [['t599'], 't599', [], ['t599']]);
  const before = f.calls.length; await listing.refresh(); assert.deepEqual(f.calls.slice(before).map(c => c.path).filter(path => path.startsWith('/mail/threads/')), ['/mail/threads/t599']);
  while (state.trail.length) await listing.back(); await listing.restart(); assert.deepEqual([state.expanded, state.active, listing.details.size], [[], '', 0]);
});

test('the reader keeps its thread after the row left the list', async () => {
  const f = archive(1200); f.listing.inline = false; await f.listing.refresh(); f.listing.state.active = 't2'; f.listing.state.expanded = ['t1']; await f.listing.read('t2'); await f.onward(900);
  assert.equal(f.listing.thread('t2'), undefined); assert.equal(f.listing.state.active, 't2'); assert.deepEqual(f.listing.state.expanded, []); assert.equal(f.listing.summary('t2')!.latest_ext_msg_id, 't2-last'); assert.deepEqual(await f.listing.actionIDs(['t2']), ['t2-last']);
  await f.listing.refresh(); assert.equal(f.listing.state.active, 't2'); f.whole();
});

test('a refresh lets the page being read join first', async () => {
  const held: (() => void)[] = []; let hold = false;
  const f = fixture(async ({ path, params }) => {
    if (path === '/mail/folders') return folders; if (hold) await new Promise<void>(resolve => held.push(resolve));
    const from = Number(params.get('cursor') || 0), size = Number(params.get('limit')); return { threads: Array.from({ length: size }, (_, i) => thread('t' + (from + i))), next_cursor: String(from + size) };
  });
  await f.listing.refresh(); hold = true; const page = f.listing.load(true), refresh = f.listing.refresh(); await tick(); assert.equal(f.of('/mail/threads').length, 2); assert(!f.of('/mail/threads')[1]!.signal!.aborted);
  hold = false; held.shift()!(); await page; await refresh; assert.equal(f.listing.threads.length, pageSize * 2); assert.equal(f.of('/mail/threads').length, 3);
});

test('stopping during the folder read asks for nothing more', async () => {
  let go = (): void => { /* Set by the folder read. */ };
  const f = fixture(({ path }) => path === '/mail/folders' ? new Promise(resolve => { go = () => resolve(folders); }) : { threads: [thread('a')] }); const refresh = f.listing.refresh(); f.listing.stop(); go(); await refresh;
  assert.deepEqual(f.calls.map(c => c.path), ['/mail/folders']);
});

test('the way back has a bounded length and the top stays reachable beyond it', async () => {
  const state = newMailState(); state.folder = 'inbox'; state.head = '20000'; state.count = rowCap; state.trail = Array.from({ length: trailCap }, (_, i) => ({ cursor: String(i), size: 1 }));
  const f = archive(21000, state); await f.listing.refresh(); assert.equal(f.shown()[0], 20001); await f.listing.load(true);
  assert.equal(state.trail.length, trailCap); assert.deepEqual([state.trail[0]!.cursor, state.trail.at(-1)!.cursor], ['1', '20000']); await f.listing.restart(); assert.equal(f.shown()[0], 0);
});

test('a cursor that brings nothing new ends the list', async () => {
  const f = fixture(({ path }) => path === '/mail/folders' ? folders : { threads: [thread('a')], next_cursor: 'same' });
  await f.listing.refresh(); assert.equal(f.listing.cursor, ''); assert.equal(f.listing.threads.length, 1); assert(f.of('/mail/threads').length <= 3);
});

test('each finished read tells how it went, and one that was stopped or replaced tells nothing', async () => {
  let refuse = '', gate: Promise<void> | undefined, open = (): void => { /* Set below. */ }; const said = (): string[] => f.told.splice(0);
  const f = fixture(async ({ path }) => { const no = !!refuse && path.startsWith(refuse); await gate; if (no) throw new Error('no ' + path); return path === '/mail/folders' ? folders : { threads: [thread('a')] }; });
  await f.listing.refresh(); assert.deepEqual(said(), ['folders: ok', 'list: ok']);
  refuse = '/mail/threads'; await f.listing.refresh(); assert.deepEqual(said(), ['folders: ok', 'list: no /mail/threads']);
  refuse = '/mail/folders'; await f.listing.refresh(); assert.deepEqual(said(), ['folders: no /mail/folders', 'list: ok']);
  f.listing.dismiss(); assert.equal(f.listing.error, ''); assert.deepEqual(said(), []);
  for (const leave of [() => f.listing.stop(), () => f.listing.dispose()]) {
    refuse = '/mail/threads'; gate = new Promise(resolve => { open = resolve; }); const read = f.listing.load(false); await tick(); leave(); open(); await read; assert.deepEqual(said(), []); gate = undefined;
  }
});
test('an account without folders has no rows that could fail', async () => {
  const f = fixture(() => ({ folders: [] })); await f.listing.refresh(); assert.deepEqual(f.told, ['folders: ok', 'list: ok']); assert.deepEqual(f.of('/mail/threads'), []);
});
test('an answer for the folder left behind never lands in the new one', async () => {
  const held: { id: string; go(): void }[] = [];
  const f = fixture(({ path, params }) => path === '/mail/folders' ? folders : new Promise(resolve => { const id = params.get('folder_ext_id')!; held.push({ id, go: () => resolve({ threads: [thread(id + '-row')] }) }); }));
  const first = f.listing.refresh(); await tick(); const second = f.listing.show(s => { s.folder = 'trash'; }); await tick();
  assert(f.of('/mail/threads')[0]!.signal!.aborted); held.find(h => h.id === 'trash')!.go(); await second; held.find(h => h.id === 'inbox')!.go(); await first;
  assert.deepEqual(f.listing.threads.map(t => t.thread_id), ['trash-row']);
});

test('opened threads load a few at a time and only a bounded number stays in memory', async () => {
  const state = newMailState(); state.folder = 'inbox'; state.expanded = Array.from({ length: 9 }, (_, i) => 'open' + i);
  let running = 0, most = 0;
  const f = fixture(async ({ path }) => {
    if (path === '/mail/folders') return folders; if (path === '/mail/threads') return { threads: state.expanded.map(id => thread(id)) };
    most = Math.max(most, ++running); await tick(); running--; return { messages: [mail(path)] };
  }, state);
  await f.listing.refresh(); assert.equal(f.listing.details.size, 9); assert(most <= detailReads); assert(most > 1);
  state.expanded = ['open0']; for (let i = 0; i < detailCap + 5; i++) await f.listing.read('extra' + i);
  assert.equal(f.listing.details.size, detailCap + 1); assert(f.listing.details.has('open0'), 'a thread on screen is never dropped'); assert(!f.listing.details.has('extra0'));
});

test('actions on several rows name every matching live message, a few reads at a time', async () => {
  let running = 0, most = 0; const rows = [thread('one'), ...Array.from({ length: 8 }, (_, i) => thread('many' + i, { message_count: 3 })), thread('copy', { server_state: 'deleted_on_server' })];
  const f = fixture(async ({ path, params }) => {
    if (path === '/mail/folders') return folders; if (path === '/mail/threads') return { threads: rows };
    if (path.startsWith('/mail/actions/')) return {};
    assert.equal(params.get('query'), 'q', 'the filters narrow the thread as they narrowed the row');
    const id = path.split('/').at(-1)!; most = Math.max(most, ++running); await tick(); running--; return { messages: [mail(id + '-1'), mail(id + '-2', { server_state: 'deleted_on_server' }), mail(id + '-3')] };
  });
  await f.listing.loadFolders(); await f.listing.show(s => { s.filters.query = 'q'; }); const before = f.calls.length;
  assert.deepEqual(await f.listing.actionIDs(['one', 'copy']), ['one-last']); assert.equal(f.calls.length, before, 'a single message needs no extra read, a local copy no action');
  const ids = await f.listing.actionIDs(rows.map(t => t.thread_id)); assert.equal(ids.length, 17); assert.deepEqual(ids.slice(0, 3), ['one-last', 'many0-1', 'many0-3']); assert(most <= detailReads);
});

test('a large action is sent in bounded parts for the folder it began in', async () => {
  const f = fixture(({ path }) => path === '/mail/folders' ? folders : {}); await f.listing.loadFolders();
  await f.listing.triage('move', Array.from({ length: actionBatch * 2 + 1 }, (_, i) => 'm' + i), { target_folder_ext_id: 'trash' }, 'inbox');
  const sent = f.of('/mail/actions/move').map(c => c.body!); assert.deepEqual(sent.map(b => (b.ext_msg_ids as string[]).length), [actionBatch, actionBatch, 1]);
  assert.deepEqual({ ...sent[2], ext_msg_ids: undefined }, { plugin_id: 'p', workspace_id: 'w', folder_ext_id: 'inbox', ext_msg_ids: undefined, target_folder_ext_id: 'trash' });
});

test('an acknowledged read shows at once in the message, its row and its folder', async () => {
  const f = fixture(({ path }) => path === '/mail/folders' ? folders : path === '/mail/threads' ? { threads: [thread('t', { message_count: 2, unread_count: 2 })] } : { messages: [mail('a', { is_unread: true }), mail('b', { is_unread: true })] });
  await f.listing.refresh(); await f.listing.read('t'); f.listing.markRead(new Set(['a', 'elsewhere']));
  assert.deepEqual(f.listing.details.get('t')!.map(m => m.is_unread), [false, true]); assert.equal(f.listing.thread('t')!.unread_count, 1); assert.equal(f.listing.folder!.unread_count, 2);
});

/** An archive that goes on reporting mails as unread until a test changes them. */
function olderServer(mails: Record<string, MailMessage[]>, state = newMailState()) {
  const count = (rows: MailMessage[]): number => rows.filter(m => m.is_unread).length, server = { mails, folder: 0 };
  const f = fixture(({ path }) => path === '/mail/folders' ? { folders: [folder('inbox', { mail_triage: false, unread_count: count(Object.values(server.mails).flat()) + server.folder })] }
    : path === '/mail/threads' ? { threads: Object.entries(server.mails).map(([id, rows]) => thread(id, { message_count: rows.length, unread_count: count(rows), latest_ext_msg_id: rows.at(-1)!.ext_msg_id })) }
    : path.startsWith('/mail/threads/') ? { messages: server.mails[path.split('/').at(-1)!] || [] } : {}, state);
  return { ...f, server, shown: (id: string): number[] => [f.listing.thread(id)!.unread_count, f.listing.folder!.unread_count] };
}
const fresh = (id: string): MailMessage => mail(id, { is_unread: true });

test('a read the archive ignores is taken out once, and a new mail in its thread still counts', async () => {
  const f = olderServer({ t: [fresh('a'), fresh('b')], u: [fresh('c')] }); await f.listing.refresh(); await f.listing.read('t'); f.listing.acknowledge('inbox', [{ thread: 't', id: 'a' }, { thread: 't', id: 'b' }], 5); assert.deepEqual(f.shown('t'), [0, 1]);
  await f.listing.refresh(); assert.deepEqual(f.shown('t'), [0, 1]); const looks = f.of('/mail/threads/t').length; await f.listing.refresh(); await f.listing.refresh(); assert.equal(f.of('/mail/threads/t').length, looks, 'an unchanged row needs no look inside');
  f.server.mails.t = [fresh('a'), fresh('b'), fresh('n')]; await f.listing.refresh(); assert.deepEqual(f.shown('t'), [1, 2]); assert.deepEqual(f.shown('u'), [1, 2]);
  await f.listing.read('t'); assert.deepEqual(f.listing.details.get('t')!.map(m => m.is_unread), [false, false, true]);
});

test('a read the archive takes over is not subtracted again', async () => {
  const f = olderServer({ t: [fresh('a'), fresh('b')], u: [fresh('c')] }); await f.listing.refresh(); f.listing.acknowledge('inbox', [{ thread: 't', id: 'a' }], 5); await f.listing.refresh(); assert.deepEqual(f.shown('t'), [1, 2]);
  f.server.mails.t = [mail('a'), fresh('b')]; await f.listing.refresh(); assert.deepEqual(f.shown('t'), [1, 2]); assert.equal(f.listing.state.reads.of('inbox').length, 0);
  f.server.mails.t = [fresh('a'), fresh('b')]; await f.listing.refresh(); assert.deepEqual(f.shown('t'), [2, 3], 'unread again elsewhere is unread here');
});

test('a folder count that fell is checked against threads that are not listed', async () => {
  const f = olderServer({ u: [fresh('c')] }); f.server.folder = 1; await f.listing.refresh(); f.listing.acknowledge('inbox', [{ thread: 'far', id: 'x' }], 5);
  await f.listing.refresh(); assert.equal(f.listing.folder!.unread_count, 1); f.server.folder = 0; await f.listing.refresh(); assert.equal(f.listing.folder!.unread_count, 1); assert.equal(f.of('/mail/threads/far').length, 1);
});

test('triage takes a mail out of the older reads', async () => {
  const f = olderServer({ t: [fresh('a')] }); await f.listing.refresh(); f.listing.acknowledge('inbox', [{ thread: 't', id: 'a' }], 5); await f.listing.triage('mark-read', ['a'], { unread: true }); await f.listing.refresh(); assert.deepEqual(f.shown('t'), [1, 1]);
});

test('remembered reads are bounded, and the position survives them', () => {
  const reads = new AcknowledgedReads(); for (let i = 0; i < readCap + 5; i++) reads.add('inbox', 't' + i, ['m' + i], i, 0);
  assert.equal(reads.of('inbox').length, readCap); assert.equal(reads.get('inbox', 't4'), undefined); assert(reads.get('inbox', 't5')); assert.equal(reads.shown(folder('inbox', { unread_count: readCap + 5 })).unread_count, 5);
  reads.add('inbox', 'old', ['m'], 3, 0); assert.equal(reads.cursor('inbox'), readCap + 4, 'it only moves forward'); assert.equal(reads.cursor('trash'), 0);
  reads.add('inbox', 'long', Array.from({ length: readCap + 1 }, (_, i) => 'l' + i), 3, 0); assert.equal(reads.of('inbox').length, 1); assert.equal(reads.get('inbox', 'long')!.ids.size, readCap);
});

test('an opened mail stays in an unread list after it was read', async () => {
  let rows = [thread('a'), thread('b'), thread('c')];
  const f = fixture(({ path }) => path === '/mail/folders' ? folders : path === '/mail/threads' ? { threads: rows } : { messages: [mail('m')] });
  await f.listing.loadFolders(); await f.listing.show(s => { s.filters.unread_only = true; }); f.listing.state.active = 'b'; rows = [thread('a'), thread('c')];
  await f.listing.refresh(); assert.deepEqual(f.listing.threads.map(t => t.thread_id), ['a', 'b', 'c']);
  f.listing.state.active = ''; await f.listing.refresh(); assert.deepEqual(f.listing.threads.map(t => t.thread_id), ['a', 'c']);
});

test('replies address the right people once and forwards start without any', () => {
  const m = mail('m', { sender_email: 'ann@example.com', subject: 'RE: Plan', text_md: 'a &lt; b\nc', mail_meta: { subject: '', to: ['Me <me@example.com>', 'bob@example.com'], cc: ['BOB@example.com', 'cy@example.com'] } });
  const reply = replySeed(m, 't', false); assert.deepEqual(reply.to, ['ann@example.com']); assert.equal(reply.cc, undefined); assert.equal(reply.subject, 'RE: Plan'); assert.equal(reply.in_reply_to, 'm'); assert.equal(reply.reply_thread_id, 't'); assert(reply.body!.endsWith('> a < b\n> c'));
  const all = replySeed(m, 't', true, new Set(['me@example.com'])); assert.deepEqual(all.to, ['ann@example.com', 'bob@example.com']); assert.deepEqual(all.cc, ['cy@example.com']);
  const sent = replySeed({ ...m, folder_role: 'sent' }, 't', true, new Set(['ann@example.com'])); assert.deepEqual(sent.to, ['Me <me@example.com>', 'bob@example.com'], 'answering an own mail goes to its receivers');
  const forward = forwardSeed(m); assert.equal(forward.subject, 'Fwd: RE: Plan'); assert.equal(forward.to, undefined); assert.equal(forward.in_reply_to, undefined);
});

test('a long thread opens its end and whatever is unread', () => {
  const rows = ['a', 'b', 'c', 'd'].map(id => mail(id, { is_unread: id === 'a' }));
  assert.deepEqual(defaultOpen(rows), ['a', 'c', 'd']); assert.deepEqual(defaultOpen(rows.slice(1, 3)), ['b', 'c']);
});
