import { test } from 'node:test';
import assert from 'node:assert/strict';
import { ApiError } from './api.ts';
import type { ChatAPI } from './api.ts';
import { MailArchiveTrim, byteText, trimRequest } from './mail-archive-trim.ts';
import type { TrimSelectors } from './mail-archive-trim.ts';

class Node {
  children: Node[] = []; parent: Node | null = null; dataset: Record<string, string> = {}; attributes = new Map<string, string>(); className = ''; text = ''; value = ''; title = ''; hidden = false; disabled = false; checked = false;
  onclick: (() => void) | null = null; oninput: (() => void) | null = null; onclose: (() => void) | null = null; readonly tag: string;
  constructor(tag: string) { this.tag = tag; }
  get textContent(): string { return this.text + this.children.map(n => n.textContent).join(''); }
  set textContent(text: string) { this.replaceChildren(); this.text = text; }
  append(...nodes: (Node | string)[]): void { for (const n of nodes) { if (typeof n === 'string') { this.text += n; continue; } n.remove(); n.parent = this; this.children.push(n); } }
  replaceChildren(...nodes: Node[]): void { this.children = []; this.text = ''; this.append(...nodes); }
  remove(): void { if (this.parent) this.parent.children = this.parent.children.filter(n => n !== this); this.parent = null; }
  setAttribute(k: string, v: string): void { this.attributes.set(k, v); }
  showModal(): void { /* The fake has no top layer. */ }
  close(): void { this.onclose?.(); }
  all(): Node[] { return [this, ...this.children.flatMap(n => n.all())]; }
}
const listeners = new Set<() => void>(), timers = new Map<number, () => void>(); let timer = 0;
const dom = { hidden: false, createElement: (tag: string) => new Node(tag), addEventListener: (_: string, f: () => void) => listeners.add(f), removeEventListener: (_: string, f: () => void) => listeners.delete(f) };
const win = { wsT: (k: string, ...args: unknown[]) => [k, ...args].join(' '), setTimeout: (f: () => void) => { timers.set(++timer, f); return timer; }, WsHoldConfirm: { attach: (n: Node, o: { onConfirm(): void }) => { n.onclick = () => o.onConfirm(); } } };
for (const [name, value] of Object.entries({ document: dom, window: win, clearTimeout: (id: number) => { timers.delete(id); } })) Object.defineProperty(globalThis, name, { value, configurable: true });

const tick = (): Promise<void> => new Promise(resolve => setImmediate(resolve));
const empty: TrimSelectors = { before: '', folders: [], deletedOnly: false, attachmentsOnly: false, attachmentMB: '10' };
interface Call { path: string; body?: Record<string, unknown>; signal?: AbortSignal }
function fixture() {
  const calls: Call[] = [], state = { status: 'running', matched: 3, trims: 0, stats: null as Error | null, trim: null as Promise<void> | null, refuse: null as Error | null };
  const api = { call: async (path: string, _method = 'GET', body?: Record<string, unknown>, signal?: AbortSignal): Promise<unknown> => {
    calls.push({ path, body, signal });
    if (path.endsWith('/stats')) { if (state.stats) throw state.stats; return { db_path: '/a/mail.db', db_size_bytes: 2048, total_messages: 5, deleted_on_server_count: 1, blob_count: 2, total_blob_bytes: 10 }; }
    if (path.startsWith('/mail/folders')) return { folders: [{ folder_ext_id: 'inbox', name: 'Inbox', sync_backfill: true }] };
    if (path.endsWith('/trim')) { if (!body!.dry_run) { await state.trim; if (state.refuse) throw state.refuse; } return { matched_messages: state.matched, deleted_messages: 0, freed_blobs: 1, freed_bytes: 1024, db_size_bytes: 1 }; }
    if (path.endsWith('/pause')) state.status = 'paused'; if (path.endsWith('/start') || path.endsWith('/resume')) state.status = 'running';
    if (!state.status) throw new ApiError({ error: 'not_found', message: 'none' });
    return { folder_ext_id: 'inbox', status: state.status, fetched_count: 7 };
  } } as unknown as ChatAPI;
  timers.clear(); dom.hidden = false;
  const view = new MailArchiveTrim(api, 'p', 'w', () => { state.trims++; }), root = view.host as unknown as Node;
  const find = (name: string): Node => { const hit = root.all().find(n => n.className.split(' ').includes(name)); assert(hit, name); return hit; };
  const button = (text: string): Node => { const hit = root.all().find(n => n.tag === 'button' && n.textContent === 'js.extchat.' + text); assert(hit, text); return hit; };
  const check = (label: string): void => { const input = root.all().find(n => n.tag === 'label' && n.textContent.includes(label))!.all().find(n => n.tag === 'input')!; input.checked = !input.checked; find('em-trim-form').oninput!(); };
  return { calls, state, view, root, find, button, check, trims: () => calls.filter(c => c.path.endsWith('/trim')) };
}

test('trim requests refuse empty or invalid selections instead of widening them', () => {
  const make = (s: Partial<TrimSelectors>) => trimRequest('p', 'w', { ...empty, ...s });
  assert.equal(make({}), null); assert.equal(trimRequest('', 'w', { ...empty, deletedOnly: true }), null); assert.equal(trimRequest('p', ' ', { ...empty, deletedOnly: true }), null);
  for (const attachmentMB of ['', '0', '-1', 'x', '1e400']) assert.equal(make({ deletedOnly: true, attachmentsOnly: true, attachmentMB }), null, attachmentMB);
  for (const before of ['invalid', '2026-02-30', '2026-1-1']) assert.equal(make({ deletedOnly: true, before }), null, before);
  assert.deepEqual(make({ folders: ['a '], deletedOnly: true }), { plugin_id: 'p', workspace_ext_id: 'w', folder_ext_ids: ['a '], deleted_on_server_only: true });
  assert.equal(make({ before: '2026-12-01' })!.before_ts, new Date(2026, 11, 1).toISOString()); assert.equal(make({ attachmentsOnly: true, attachmentMB: '1.5' })!.attachments_over_bytes, 1572864);
  assert.equal(byteText(0), '0 B'); assert(byteText(1536).endsWith(' KB')); assert(byteText(3 * 1024 ** 3).endsWith(' GB'));
});

test('backfill is polled only while active, visible and running', async () => {
  const f = fixture(); f.view.setFolder('inbox'); await tick(); assert.equal(f.calls.length, 0);
  f.view.setActive(true); await tick(); assert.equal(f.find('em-backfill').hidden, false); assert.equal(timers.size, 1);
  dom.hidden = true; for (const wake of listeners) wake(); assert.equal(timers.size, 0);
  dom.hidden = false; for (const wake of listeners) wake(); await tick(); assert.equal(timers.size, 1);
  f.find('em-backfill-toggle').onclick!(); await tick(); assert.deepEqual(f.calls.at(-1)!.body, { plugin_id: 'p', workspace_ext_id: 'w', folder_ext_id: 'inbox' });
  assert.equal(f.find('em-backfill').dataset.state, 'paused'); assert.equal(timers.size, 0);
  f.find('em-backfill-toggle').onclick!(); await tick(); assert.equal(timers.size, 1);
  f.view.setActive(false); assert.equal(timers.size, 0); assert.equal(listeners.size, 0);
  f.state.status = 'completed'; f.view.setActive(true); await tick(); assert.equal(f.find('em-backfill').hidden, true); assert.equal(timers.size, 0); f.view.dispose(); assert.equal(listeners.size, 0);
});

test('a folder switch discards the previous folder answer', async () => {
  const f = fixture(); f.view.setFolder('inbox'); f.view.setActive(true); f.view.setFolder('');
  await tick(); assert(f.calls[0]!.signal!.aborted); assert.equal(f.find('em-backfill').hidden, true); assert.equal(timers.size, 0); f.view.dispose();
});

test('a trim runs only the exact previewed selection', async () => {
  const f = fixture(); f.view.open(); assert.equal(f.root.children.length, 1);
  f.view.setActive(true); f.view.open(); f.view.open(); assert.equal(f.root.children.length, 2); assert.equal(f.find('em-trim-form').disabled, true); await tick();
  assert(f.calls.some(c => c.path === '/mail/folders?plugin_id=p&workspace_id=w')); assert.equal(f.find('em-archive-path').textContent, '/a/mail.db');
  const run = f.button('mail_trim_run'), preview = f.button('mail_trim_preview'); assert.deepEqual([preview.disabled, run.disabled], [true, true]);
  f.check('mail_trim_deleted_only'); assert.deepEqual([preview.disabled, run.disabled], [false, true]); run.onclick!(); await tick(); assert.equal(f.trims().length, 0);
  preview.onclick!(); await tick(); assert.equal(f.trims()[0]!.body!.dry_run, true); assert.equal(run.disabled, false);
  f.check('Inbox'); assert.equal(run.disabled, true); run.onclick!(); await tick(); assert.equal(f.trims().length, 1);
  preview.onclick!(); await tick(); run.onclick!(); run.onclick!(); await tick();
  assert.deepEqual(f.trims().slice(1).map(c => c.body), [true, false].map(dry_run => ({ plugin_id: 'p', workspace_ext_id: 'w', folder_ext_ids: ['inbox'], deleted_on_server_only: true, dry_run })));
  assert.equal(f.state.trims, 1); assert.equal(run.disabled, true);
  f.state.matched = 0; preview.onclick!(); await tick(); assert.equal(run.disabled, true); f.view.dispose();
});

test('closing the dialog keeps a running trim and reports it, and refusals do not refresh', async () => {
  const f = fixture(); let release = (): void => {}; f.state.trim = new Promise(resolve => { release = resolve; });
  const arm = async (): Promise<void> => { f.view.open(); await tick(); f.check('mail_trim_deleted_only'); f.button('mail_trim_preview').onclick!(); await tick(); f.button('mail_trim_run').onclick!(); };
  f.view.setActive(true); await arm(); f.view.setActive(false); assert.equal(f.root.children.length, 1); assert.equal(f.trims().at(-1)!.signal, undefined);
  release(); await tick(); assert.equal(f.state.trims, 1);
  f.state.refuse = new ApiError({ error: 'failed', message: 'refused' }); f.view.setActive(true); await arm(); await tick(); assert.equal(f.state.trims, 1); assert.equal(f.find('ec-error').textContent, 'refused');
  f.view.dispose();
});

test('an unavailable archive keeps trimming disabled and offers no action', async () => {
  const f = fixture(); f.state.status = ''; f.state.stats = new ApiError({ error: 'unavailable', message: 'mail archive unavailable', reason: 'disk is read-only' });
  f.view.setFolder('inbox'); f.view.setActive(true); f.view.open(); await tick(); assert.equal(f.find('ec-error').textContent, 'disk is read-only');
  assert.equal(f.find('em-trim-form').disabled, true); f.check('mail_trim_deleted_only'); assert.equal(f.button('mail_trim_preview').disabled, true);
  f.find('em-backfill-start').onclick!(); await tick(); assert.equal(f.find('em-backfill').hidden, false); assert.equal(f.find('em-backfill-start').hidden, true); f.view.dispose();
});
