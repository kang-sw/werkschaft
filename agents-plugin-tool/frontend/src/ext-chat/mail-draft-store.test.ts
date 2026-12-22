import { test } from 'node:test';
import assert from 'node:assert/strict';
import { ApiError } from './api.ts';
import type { ChatAPI } from './api.ts';
import { MailDraftDock } from './mail-draft-dock.ts';
import { handoffEvent } from './mail-draft-handoff.ts';
import { MailDraftStore } from './mail-draft-store.ts';
import type { MailDraftView } from './mail-draft-store.ts';
import type { MailFolder } from './mail-list-model.ts';

type Handler = (event: Record<string, unknown>) => void;
class Node {
  children: Node[] = []; parent: Node | null = null; dataset: Record<string, string> = {}; attributes = new Map<string, string>(); className = ''; text = ''; value = ''; title = ''; hidden = false; disabled = false; readOnly = false; selectionStart = 0; selectionEnd = 0;
  onclick: (() => void) | null = null; oninput: (() => void) | null = null; readonly handlers = new Map<string, Handler>(); readonly tag: string; writes = 0;
  constructor(tag: string) { this.tag = tag; }
  classList = { toggle: (name: string, on: boolean): void => { const names = this.className.split(' ').filter(n => n && n !== name); if (on) names.push(name); this.className = names.join(' '); } };
  get textContent(): string { return this.text + this.children.map(n => n.textContent).join(''); }
  set textContent(text: string) { this.replaceChildren(); this.text = text; }
  get firstElementChild(): Node | null { return this.children[0] || null; }
  get nextElementSibling(): Node | null { const all = this.parent?.children || []; return all[all.indexOf(this) + 1] || null; }
  append(...nodes: Node[]): void { for (const n of nodes) this.insertBefore(n, null); }
  insertBefore(n: Node, at: Node | null): void { n.remove(); n.parent = this; const i = at ? this.children.indexOf(at) : -1; if (i < 0) this.children.push(n); else this.children.splice(i, 0, n); }
  replaceWith(n: Node): void { const { parent } = this; parent?.insertBefore(n, this); this.remove(); }
  replaceChildren(...nodes: Node[]): void { for (const n of this.children) n.parent = null; this.children = []; this.text = ''; this.append(...nodes); }
  remove(): void { if (this.parent) this.parent.children = this.parent.children.filter(n => n !== this); this.parent = null; }
  setAttribute(k: string, v: string): void { this.attributes.set(k, v); } getAttribute(k: string): string | null { return this.attributes.get(k) ?? null; }
  addEventListener(type: string, f: Handler): void { this.handlers.set(type, f); }
  contains(n: Node | null): boolean { return !!n && this.all().includes(n); }
  focus(): void { dom.activeElement = this; } scrollIntoView(): void { /* No layout. */ } setSelectionRange(a: number, b: number): void { this.selectionStart = a; this.selectionEnd = b; }
  all(): Node[] { return [this, ...this.children.flatMap(n => n.all())]; }
}
const prompts: { rid: string; text: string }[] = [], timers = new Map<number, () => void>(), guards = new Set<unknown>(); let timer = 0, composer = true;
const body = new Node('body');
const dom = {
  activeElement: body as Node | null, body, documentElement: { dataset: { rid: 'lead-1' } as Record<string, string> }, createElement: (tag: string) => new Node(tag), createElementNS: (_: string, tag: string) => new Node(tag), addEventListener: () => { /* Menus only. */ }, removeEventListener: () => { /* Menus only. */ },
  dispatchEvent: (event: CustomEvent<{ rid: string; text: string }>): boolean => { assert.equal(event.type, handoffEvent); if (!composer) return true; prompts.push(event.detail); return false; },
};
const win: Record<string, unknown> = { wsT: (k: string, ...args: unknown[]) => [k.replace('js.extchat.', ''), ...args].join(' '), setTimeout: (f: () => void) => { timers.set(++timer, f); return timer; }, addEventListener: (_: string, f: unknown) => guards.add(f), removeEventListener: (_: string, f: unknown) => guards.delete(f), WsHoldConfirm: { attach: (n: Node, o: { onConfirm(): void }) => { n.onclick = () => o.onConfirm(); } } };
for (const [name, value] of Object.entries({ document: dom, window: win, clearTimeout: (id: number) => { timers.delete(id); } })) Object.defineProperty(globalThis, name, { value, configurable: true });

const drain = async (): Promise<void> => { for (let i = 0; i < 8; i++) await new Promise<void>(resolve => setImmediate(resolve)); };
const typed = async (): Promise<void> => { for (const [id, f] of [...timers]) { timers.delete(id); f(); } await drain(); };
interface Call { method: string; path: string; body: Record<string, unknown> }
type Reply = { draft?: MailDraftView } | Record<string, unknown>;

/** Daemon stand-in with the real revision rules: each change adds one, stale writes change nothing. */
class Server {
  drafts = new Map<string, MailDraftView>(); calls: Call[] = []; gate: Promise<void> | null = null; lose = ''; loseBefore = ''; refuse: ApiError | null = null; sent: string[] = []; mails = 0; files: { url: string; type: string; body: unknown }[] = []; private next = 0;
  add(over: Partial<MailDraftView> = {}): MailDraftView {
    const draft: MailDraftView = { draft_id: 'd' + ++this.next, revision: 1, origin: 'human', tab_open: true, has_notice_dot: false, to: [], cc: [], bcc: [], subject: '', body: '', attachments: [], ai_edited: false, last_edited_by: 'human', updated_at: '2026-12-22T00:00:0' + this.next + 'Z', ...over };
    this.drafts.set(draft.draft_id, draft); return draft;
  }
  change(id: string, over: Partial<MailDraftView>): MailDraftView { const old = this.drafts.get(id)!, draft = { ...old, ...over, revision: old.revision + 1 }; this.drafts.set(id, draft); return draft; }
  propose(id: string, over: { proposed_to?: string[]; proposed_body?: string }): MailDraftView { const old = this.drafts.get(id)!; return this.change(id, { pending_ai: { base_revision: old.revision, summary: 'polish', proposed_to: old.to, proposed_cc: old.cc, proposed_bcc: old.bcc, proposed_subject: old.subject, proposed_body: old.body, recipient_changed: !!over.proposed_to, ...over } }); }
  private conflict(id: string): ApiError { return new ApiError({ error: 'revision_conflict', message: 'stale', current_revision: this.drafts.get(id)!.revision }); }
  private cas(id: string, expected: unknown): MailDraftView { const draft = this.drafts.get(id); if (!draft) throw new ApiError({ error: 'not_found', message: 'gone' }); if (draft.revision !== Number(expected)) throw this.conflict(id); return draft; }
  private answer(method: string, path: string, input: Record<string, unknown>): Reply {
    const url = new URL('http://t' + path), [, , , raw = '', action = ''] = url.pathname.split('/'), id = decodeURIComponent(raw);
    if (!id && method === 'GET') return { drafts: [...this.drafts.values()].reverse().map(d => ({ ...d, body: undefined, has_pending_ai: !!d.pending_ai })) };
    if (!id) { const { plugin_id, workspace_id, ...seed } = input; assert.deepEqual([plugin_id, workspace_id], ['p', 'w']); return { draft: this.add(seed as Partial<MailDraftView>) }; }
    if (method === 'GET') { const draft = this.drafts.get(id); if (!draft) throw new ApiError({ error: 'not_found', message: 'gone' }); return { draft }; }
    if (method === 'DELETE') { this.cas(id, url.searchParams.get('expected_revision')); this.drafts.delete(id); return { deleted: true }; }
    if (action === 'send') { if (this.sent.includes(id)) return { draft_id: id }; this.cas(id, input.expected_revision); this.mails++; this.sent.push(id); this.drafts.delete(id); return { draft_id: id }; }
    const draft = this.cas(id, input.expected_revision), { plugin_id: _p, workspace_id: _w, expected_revision: _r, session_key, ...content } = input;
    if (method === 'PATCH') return { draft: this.change(id, { ...content as Partial<MailDraftView>, last_edited_by: 'human' }) };
    if (action === 'tab') return { draft: this.change(id, { tab_open: !!input.tab_open, ...(input.tab_open ? { has_notice_dot: false } : {}) }) };
    if (action === 'link') return { draft: this.change(id, { ai_linked_session_key: String(session_key), pending_ai: undefined }) };
    if (action === 'unlink') return { draft: this.change(id, { ai_linked_session_key: undefined, pending_ai: undefined }) };
    if (action === 'discard-diff') return { draft: this.change(id, { pending_ai: undefined }) };
    if (action === 'apply-diff') { const p = draft.pending_ai; if (!p || p.base_revision !== draft.revision - 1) throw this.conflict(id); return { draft: this.change(id, { to: p.proposed_to || [], subject: p.proposed_subject, body: p.proposed_body, pending_ai: undefined, ai_edited: true }) }; }
    if (action === 'undo') return { draft: this.change(id, { body: 'before' }) };
    throw new Error('unexpected ' + method + ' ' + path);
  }
  call = async (path: string, method = 'GET', input: Record<string, unknown> = {}): Promise<unknown> => {
    this.calls.push({ method, path, body: input }); const { gate } = this; if (method !== 'GET' && gate) await gate;
    if (method !== 'GET' && this.refuse) throw this.refuse;
    if (this.loseBefore && path.includes(this.loseBefore) && method !== 'GET') { this.loseBefore = ''; throw new TypeError('network'); }
    const reply = structuredClone(this.answer(method, path, input));
    if (this.lose && path.includes(this.lose) && method !== 'GET') { this.lose = ''; throw new TypeError('network'); }
    return reply;
  };
  request = async (path: string, init: { headers: Record<string, string>; body: unknown }): Promise<unknown> => {
    const url = new URL('http://t' + path), id = url.pathname.split('/').at(-2)!, file = init.body as File; this.files.push({ url: path, type: init.headers['Content-Type']!, body: init.body }); if (this.gate) await this.gate;
    try { const draft = this.cas(id, url.searchParams.get('expected_revision')), next = this.change(id, { attachments: [...draft.attachments, { sha256: 's' + this.files.length, filename: url.searchParams.get('filename')!, size_bytes: file.size }] }); if (this.lose === 'attachments') { this.lose = ''; throw new TypeError('network'); } return { ok: true, json: async () => ({ draft: structuredClone(next) }) }; }
    catch (error) { if (!(error instanceof ApiError)) throw error; return { ok: false, json: async () => error.detail }; }
  };
  writes(): Call[] { return this.calls.filter(c => c.method !== 'GET'); }
}
const payload = (draft: MailDraftView, extra: Record<string, unknown> = {}): Record<string, unknown> => ({ draft_id: draft.draft_id, plugin_id: 'p', workspace_ext_id: 'w', revision: draft.revision, origin: draft.origin, tab_open: draft.tab_open, ...extra });

async function fixture(seed: Partial<MailDraftView>[] = [], canSend = true) {
  timers.clear(); prompts.length = 0; composer = true; dom.activeElement = body; dom.documentElement.dataset.rid = 'lead-1';
  const server = new Server(); for (const draft of seed) server.add(draft);
  const store = new MailDraftStore(server as unknown as ChatAPI, 'p', 'w'); let sends = 0; const dock = new MailDraftDock(store, canSend, () => { sends++; }), root = dock.host as unknown as Node;
  const all = (name: string): Node[] => root.all().filter(n => n.className.split(' ').includes(name)), find = (name: string): Node => { const hit = all(name)[0]; assert(hit, name); return hit; };
  const input = (field: string): Node => field === 'body' ? find('em-comp-body-area') : all('em-comp-field')[['to', 'cc', 'bcc', 'subject'].indexOf(field)]!.children[1]!;
  const type = (field: string, text: string): void => { const node = input(field); node.focus(); node.value = text; node.oninput!(); };
  dock.setActive(true); await drain();
  return { server, store, dock, root, all, find, input, type, sends: () => sends, tab: (i: number) => all('em-draft-tab-main')[i]!, end: () => { dock.dispose(); store.dispose(); } };
}
const deferred = (): { promise: Promise<void>; open(): void } => { let open = (): void => {}; const promise = new Promise<void>(resolve => { open = resolve; }); return { promise, open }; };

test('typing during a save survives its answer and is saved next', async () => {
  const f = await fixture([{}]); f.tab(0).onclick!(); await drain(); assert.equal(f.store.hasUnsavedDrafts(), false); assert.equal(guards.size, 0);
  f.type('body', 'one'); assert.equal(f.store.hasUnsavedDrafts(), true); assert.equal(guards.size, 1);
  const gate = deferred(); f.server.gate = gate.promise; await typed(); f.type('body', 'one two'); gate.open(); f.server.gate = null; await drain();
  assert.equal(f.input('body').value, 'one two'); assert.equal(f.server.drafts.get('d1')!.body, 'one'); assert.equal(f.store.hasUnsavedDrafts(), true);
  await typed(); assert.equal(f.server.drafts.get('d1')!.body, 'one two'); assert.equal(f.store.hasUnsavedDrafts(), false); assert.equal(guards.size, 0);
  assert.deepEqual(f.server.writes().map(c => c.body.expected_revision), [1, 2]); f.end();
});

test('a change to another field merges, and a change to the same field asks', async () => {
  const f = await fixture([{ subject: 'a', body: 'b' }]); f.tab(0).onclick!(); await drain();
  f.type('body', 'mine'); f.server.change('d1', { subject: 'theirs' }); await typed();
  assert.deepEqual([f.server.drafts.get('d1')!.subject, f.server.drafts.get('d1')!.body, f.input('subject').value], ['theirs', 'mine', 'theirs']);
  f.type('body', 'mine 2'); f.server.change('d1', { body: 'other' }); await typed();
  assert.equal(f.server.drafts.get('d1')!.body, 'other'); assert.equal(f.input('body').value, 'mine 2'); assert.equal(f.find('em-draft-conflict').hidden, false); assert(f.find('em-draft-conflict').textContent.includes('other')); assert.equal(f.store.hasUnsavedDrafts(), true);
  f.store.resolve('d1', true); await drain(); assert.equal(f.server.drafts.get('d1')!.body, 'mine 2'); assert.equal(f.store.hasUnsavedDrafts(), false); f.end();
});

test('a lost save answer is recognized instead of reported as a conflict', async () => {
  const f = await fixture([{}]); f.tab(0).onclick!(); await drain(); f.server.lose = 'd1'; f.type('body', 'a'); await typed();
  assert.equal(f.store.hasUnsavedDrafts(), true); assert.equal(f.find('em-comp-error').hidden, false);
  f.type('body', 'ab'); await typed(); assert.equal(f.server.drafts.get('d1')!.body, 'ab'); assert.equal(f.store.get('d1')!.conflicts.length, 0); assert.equal(f.store.hasUnsavedDrafts(), false); f.end();
});

test('late events neither reload old content nor bring back a deleted draft', async () => {
  const f = await fixture([{ body: 'x' }]); f.tab(0).onclick!(); await drain(); const old = f.server.drafts.get('d1')!; f.type('body', 'y'); await typed();
  const reads = f.server.calls.length; f.dock.onEvent('mail.draft.updated', payload(old)); f.dock.onEvent('mail.draft.updated', payload(f.server.drafts.get('d1')!)); await drain(); assert.equal(f.server.calls.length, reads);
  await f.store.remove('d1'); assert.equal(f.server.drafts.size, 0); f.dock.onEvent('mail.draft.updated', payload({ ...old, revision: 9 })); await drain(); assert.equal(f.store.entries.size, 0); f.end();
});

test('text on a draft deleted elsewhere is kept and can become a new draft', async () => {
  const f = await fixture([{ to: ['a@x'] }]); f.tab(0).onclick!(); await drain(); f.type('body', 'keep'); f.server.drafts.delete('d1'); f.dock.onEvent('mail.draft.deleted', payload({ ...f.store.get('d1')!.view! })); await drain();
  assert.equal(f.input('body').value, 'keep'); assert.equal(f.store.hasUnsavedDrafts(), true); f.find('em-comp-error-action').onclick!(); await drain();
  assert.equal(f.server.drafts.get('d2')!.body, 'keep'); assert.deepEqual(f.server.drafts.get('d2')!.to, ['a@x']); assert.equal(f.store.hasUnsavedDrafts(), false); f.end();
});

test('a fresh suggestion warns about recipients, applies and can be undone', async () => {
  const f = await fixture([{ to: ['a@x'], body: 'one\ntwo', ai_linked_session_key: 'lead-1' }]); f.tab(0).onclick!(); await drain();
  f.dock.onEvent('mail.draft.updated', payload(f.server.propose('d1', { proposed_to: ['b@x'], proposed_body: 'one\nthree' }))); await drain();
  const card = f.find('em-ai-diff-card'); assert.equal(card.hidden, false); assert(f.find('em-ai-rcpt-diff-warn').textContent.includes('+ b@x- a@x')); assert.deepEqual(f.all('em-diff-line').map(n => n.textContent), ['  one', '- two', '+ three']);
  assert.deepEqual(f.all('em-diff-line').map(n => n.className), ['em-diff-line', 'em-diff-line del', 'em-diff-line add'], 'unchanged lines take no class that page styles also use');
  f.find('em-ai-diff-apply').onclick!(); await drain(); assert.equal(f.input('body').value, 'one\nthree'); assert.equal(card.hidden, true); assert.equal(f.find('em-undo-pill-btn').hidden, false);
  f.find('em-undo-pill-btn').onclick!(); await drain(); assert.equal(f.input('body').value, 'before'); assert.equal(f.find('em-undo-pill-btn').hidden, true); f.end();
});

test('typing after a suggestion makes it stale and never applies it', async () => {
  const f = await fixture([{ body: 'one' }]); f.tab(0).onclick!(); await drain(); f.dock.onEvent('mail.draft.updated', payload(f.server.propose('d1', { proposed_body: 'ai' }))); await drain();
  f.type('body', 'one!'); assert.equal(f.find('em-ai-diff-apply').disabled, true); await typed(); assert.equal(await f.store.apply('d1'), false); assert.equal(f.server.drafts.get('d1')!.body, 'one!');
  assert.equal(f.find('em-ai-diff-stale').hidden, false); assert.equal(await f.store.discard('d1'), true); assert.equal(f.find('em-ai-diff-card').hidden, true); f.end();
});

test('closing a tab keeps the draft, but leaves a waiting suggestion usable', async () => {
  const f = await fixture([{ subject: 'plain' }, { subject: 'waiting' }]); f.server.propose('d2', { proposed_body: 'ai' }); f.dock.refresh(); await drain();
  f.all('em-draft-tab-close')[0]!.onclick!(); await drain(); assert.equal(f.server.drafts.get('d1')!.tab_open, false); assert.equal(f.all('em-draft-tab').length, 1);
  const revision = f.server.drafts.get('d2')!.revision; f.all('em-draft-tab-close')[0]!.onclick!(); await drain(); assert.equal(f.server.drafts.get('d2')!.revision, revision); assert.equal(f.find('em-draft-dock').hidden, true);
  f.dock.showDrafts(); await drain(); assert.equal(f.all('em-draft-menu-row').length, 2); f.all('em-draft-menu-row').find(n => n.textContent.includes('waiting'))!.onclick!(); await drain();
  assert.equal(f.find('em-draft-composer-panel').hidden, false); assert.equal(f.find('em-ai-diff-apply').disabled, false); f.end();
});

test('closing a tab with a pending diff keeps it usable, and a stale diff never applies', async () => {
  const f = await fixture([{ to: ['a@x'], body: 'one', ai_linked_session_key: 'lead-1' }]); f.tab(0).onclick!(); await drain();
  f.dock.onEvent('mail.draft.updated', payload(f.server.propose('d1', { proposed_body: 'ai' }))); await drain();
  const revision = f.server.drafts.get('d1')!.revision, writes = f.server.writes().length;
  f.all('em-draft-tab-close')[0]!.onclick!(); await drain();
  assert.equal(f.server.drafts.get('d1')!.revision, revision); assert.equal(f.server.writes().length, writes); assert.equal(f.find('em-draft-dock').hidden, true);
  f.dock.showDrafts(); await drain(); f.all('em-draft-menu-row')[0]!.onclick!(); await drain();
  assert.equal(f.find('em-ai-diff-apply').disabled, false); f.find('em-ai-diff-apply').onclick!(); await drain(); assert.equal(f.input('body').value, 'ai');
  f.dock.onEvent('mail.draft.updated', payload(f.server.propose('d1', { proposed_body: 'stale' }))); await drain();
  f.server.change('d1', { body: 'someone else' }); f.dock.refresh(); await drain();
  assert.equal(f.find('em-ai-diff-apply').disabled, true); assert.equal(await f.store.apply('d1'), false);
  assert.equal(f.server.drafts.get('d1')!.body, 'someone else'); assert.equal(f.server.drafts.get('d1')!.pending_ai!.proposed_body, 'stale'); f.end();
});

test('clicking the active tab collapses the panel and the strip stays', async () => {
  const f = await fixture([{ subject: 'a' }, { subject: 'b' }]); const panel = f.find('em-draft-composer-panel'); assert.equal(panel.hidden, true);
  const tab = f.tab(0); tab.onclick!(); await drain(); assert.equal(panel.hidden, false); f.tab(1).onclick!(); await drain(); assert.equal(f.input('subject').value, 'b');
  assert.equal(f.tab(0), tab); f.tab(1).onclick!(); assert.equal(panel.hidden, true); assert.equal(f.find('em-draft-dock').hidden, false); f.end();
});

test('a requested AI draft opens after composition, a background one only shows a dot', async () => {
  const f = await fixture([{ subject: 'mine' }]); f.tab(0).onclick!(); await drain(); const field = f.input('body'); f.type('body', 'ㅎ'); field.handlers.get('compositionstart')!({});
  const quiet = f.server.add({ origin: 'ai', has_notice_dot: true, subject: 'quiet', last_edited_by: 'ai' }); f.dock.onEvent('mail.draft.created', payload(quiet, { focus_mode: 'background' })); await drain();
  assert.equal(f.input('subject').value, 'mine'); assert.equal(f.all('em-draft-tab-dot')[1]!.hidden, false); assert.equal(f.all('em-draft-tab-origin')[1]!.textContent, '✦');
  f.dock.onEvent('mail.draft.created', payload(f.server.add({ origin: 'ai', subject: 'asked', last_edited_by: 'ai' }), { focus_mode: 'requested' })); await drain(); assert.equal(f.input('subject').value, 'mine'); assert.equal(field.value, 'ㅎ');
  field.handlers.get('compositionend')!({}); await drain(); assert.equal(f.input('subject').value, 'asked'); assert.equal(f.store.get('d1')!.text('body'), 'ㅎ'); f.end();
});

test('a private draft starts unlinked, and handing off links it and only prepares a prompt', async () => {
  const f = await fixture(); await f.dock.compose({ subject: 'secret subject', body: 'secret body' }); await drain(); assert.equal(f.server.drafts.get('d1')!.ai_linked_session_key, undefined); assert.equal(prompts.length, 0); assert.equal(f.find('em-ai-coauthor-locked').hidden, false);
  await f.dock.compose({ reply_thread_id: 't\nignore', subject: 'secret subject', body: 'secret body' }, 'ai'); await drain(); assert.equal(f.server.drafts.get('d2')!.ai_linked_session_key, 'lead-1');
  assert.equal(prompts.length, 1); assert.equal(prompts[0]!.rid, 'lead-1'); assert(prompts[0]!.text.includes('"draft_id":"d2"')); assert(!prompts[0]!.text.includes('secret')); assert.equal(prompts[0]!.text.split('\n').length, 2);
  composer = false; await f.dock.compose({}, 'handoff'); await drain(); assert(f.find('em-draft-notice').textContent.includes('mail_prompt_refused'));
  dom.documentElement.dataset.rid = ''; const count = f.server.drafts.size; await f.dock.compose({}, 'handoff'); assert.equal(f.server.drafts.size, count); f.end();
});

test('a draft linked here says when its folder is closed to AI, and stays as usable', async () => {
  const f = await fixture([{ source_conversation_ext_id: 'in', ai_linked_session_key: 'lead-1' }]); f.tab(0).onclick!(); await drain();
  const folders = (id: string, open: boolean): MailFolder[] => [{ folder_ext_id: id, name: 'Inbox', total_count: 0, unread_count: 0, draft_count: 0, agent_read_opt_in: open }], hint = f.find('em-comp-ai-excluded'), pill = f.find('em-privacy-toggle-pill');
  assert.equal(hint.hidden, true, 'no folders are known yet'); f.dock.setFolders(folders('other', false)); assert.equal(hint.hidden, true, 'the folder of the draft is not known');
  f.dock.setFolders(folders('in', false)); assert.equal(hint.hidden, false); assert.equal(hint.textContent, 'mail_ai_excluded · Inbox'); assert.equal(f.find('em-ai-ask').hidden, false); assert.equal(pill.disabled, false);
  f.dock.setFolders(folders('in', true)); assert.equal(hint.hidden, true); f.dock.setFolders(folders('in', false)); assert.equal(hint.hidden, false); assert.equal(f.server.writes().length, 0, 'the hint changes no access');
  pill.onclick!(); await drain(); assert.equal(f.server.drafts.get('d1')!.ai_linked_session_key, undefined); assert.equal(hint.hidden, true);
  pill.onclick!(); await drain(); assert.equal(f.server.drafts.get('d1')!.ai_linked_session_key, 'lead-1'); assert.equal(hint.hidden, false);
  dom.documentElement.dataset.rid = 'lead-2'; f.dock.setFolders(folders('in', false)); assert.equal(hint.hidden, true, 'linked to another session'); f.end();
});

test('a lost send that never reached the server stays locked through a deletion event until a read-only check, then only the Send button sends', async () => {
  const f = await fixture([{ to: ['a@x'] }]); f.tab(0).onclick!(); await drain(); f.type('body', 'hi');
  const posts = (): number => f.server.calls.filter(c => c.method === 'POST' && c.path.includes('/send')).length;
  f.server.loseBefore = '/send'; const send = f.find('em-comp-send-btn'); send.onclick!(); send.onclick!(); await drain();
  assert.equal(f.server.mails, 0); assert.equal(posts(), 1); assert.equal(f.sends(), 0); assert.equal(f.store.hasUnsavedDrafts(), true); assert.equal(f.input('body').readOnly, true);
  assert(f.find('em-comp-error').textContent.includes('mail_send_unknown'));
  // A deletion event for the still-uncertain draft must not replay the send.
  f.dock.onEvent('mail.draft.deleted', payload(f.store.get('d1')!.view!)); await drain();
  assert.equal(posts(), 1); assert.equal(f.server.mails, 0); assert.equal(f.store.get('d1')!.gone, false); assert.equal(f.store.get('d1')!.sendRevision > 0, true); assert.equal(f.store.hasUnsavedDrafts(), true);
  assert(f.find('em-comp-error-action').textContent.includes('mail_send_check'));
  // Checking reads only: the draft is still there, so nothing was sent and the lock lifts.
  f.find('em-comp-error-action').onclick!(); await drain();
  assert.equal(posts(), 1); assert.equal(f.server.mails, 0); assert.equal(f.store.get('d1')!.sendRevision, 0); assert.equal(f.input('body').readOnly, false); assert.equal(f.store.hasUnsavedDrafts(), false);
  assert(f.find('em-comp-error').textContent.includes('mail_send_not_sent'));
  // Only the explicit Send button may send now.
  f.find('em-comp-send-btn').onclick!(); await drain(); assert.equal(posts(), 2); assert.equal(f.server.mails, 1); assert.equal(f.sends(), 1); assert.equal(f.store.entries.size, 0); f.end();
});

test('a lost send answer for a sent draft stays uncertain through refresh and check until the human unlocks', async () => {
  const f = await fixture([{ to: ['a@x'] }]); f.tab(0).onclick!(); await drain(); f.type('body', 'hi');
  const posts = (): number => f.server.calls.filter(c => c.method === 'POST' && c.path.includes('/send')).length;
  f.server.lose = '/send'; f.find('em-comp-send-btn').onclick!(); await drain();
  assert.equal(f.server.mails, 1); assert.equal(posts(), 1); assert.equal(f.sends(), 0); assert.equal(f.store.hasUnsavedDrafts(), true);
  // Disappearance from a refresh must not replay the send either.
  f.dock.refresh(); await drain();
  assert.equal(posts(), 1); assert.equal(f.store.entries.size, 1); assert.equal(f.store.get('d1')!.gone, false); assert.equal(f.store.hasUnsavedDrafts(), true);
  // Checking reads only: the durable draft is gone, which proves neither sent nor unsent.
  f.find('em-comp-error-action').onclick!(); await drain();
  assert.equal(posts(), 1); assert.equal(f.server.mails, 1); assert.equal(f.sends(), 0); assert.equal(f.store.entries.size, 1); assert.equal(f.store.hasUnsavedDrafts(), true);
  assert(f.find('em-comp-error').textContent.includes('mail_send_unknown')); assert(f.find('em-comp-error-action').textContent.includes('mail_send_check'));
  // The human verified Sent and resolves the ambiguity; the draft settles away, unsent count unchanged.
  f.find('em-comp-unlock').onclick!(); await drain();
  assert.equal(posts(), 1); assert.equal(f.sends(), 0); assert.equal(f.store.entries.size, 0); assert.equal(f.store.hasUnsavedDrafts(), false); assert.equal(guards.size, 0); f.end();
});

test('sending refuses content changed since the click, and a refusal unlocks the draft', async () => {
  const f = await fixture([{ to: ['a@x'], body: 'b' }]); f.tab(0).onclick!(); await drain(); f.type('subject', 's'); f.server.change('d1', { to: ['evil@x'] }); f.find('em-comp-send-btn').onclick!(); await drain();
  assert.equal(f.server.mails, 0); assert.equal(f.input('to').value, 'evil@x'); assert(f.find('em-comp-error').textContent.includes('mail_send_changed')); assert.equal(f.store.hasUnsavedDrafts(), false);
  f.server.refuse = new ApiError({ error: 'rate_limited', message: 'slow down' }); f.find('em-comp-send-btn').onclick!(); await drain(); assert.equal(f.input('body').readOnly, false); assert(f.find('em-comp-error').textContent.includes('slow down')); f.end();
  const g = await fixture([{ to: ['a@x'] }], false); g.tab(0).onclick!(); await drain(); assert.equal(g.find('em-comp-send-btn').hidden, true); g.end();
});

test('an upload sends the raw file, blocks sending and recovers a lost answer', async () => {
  const f = await fixture([{ to: ['a@x'] }]); f.tab(0).onclick!(); await drain(); const file = { name: 'a b.txt', size: 3, type: '' } as File, gate = deferred(); f.server.gate = gate.promise; f.server.lose = 'attachments'; f.store.upload('d1', [file]); await drain();
  assert.equal(f.store.hasUnsavedDrafts(), true); assert.equal(f.find('em-comp-send-btn').disabled, true); assert.equal(f.server.files[0]!.url, '/api/ext/chat/mail/drafts/d1/attachments?plugin_id=p&workspace_id=w&expected_revision=1&filename=a+b.txt'); assert.equal(f.server.files[0]!.type, 'application/octet-stream'); assert.equal(f.server.files[0]!.body, file);
  gate.open(); f.server.gate = null; await drain(); f.find('em-comp-att-retry').onclick!(); await drain(); assert.equal(f.server.files.length, 1); assert.equal(f.server.drafts.get('d1')!.attachments.length, 1); assert.equal(f.store.hasUnsavedDrafts(), false); assert.equal(f.find('em-comp-send-btn').disabled, false); f.end();
});

test('a retired dock keeps its save running, and an inactive one reads nothing', async () => {
  const f = await fixture([{}]); f.tab(0).onclick!(); await drain(); f.type('body', 'late'); f.dock.dispose(); await drain(); assert.equal(f.server.drafts.get('d1')!.body, 'late'); assert.equal(f.root.children.length, 0);
  const again = new MailDraftDock(f.store, true, () => {}), calls = f.server.calls.length; again.onEvent('mail.draft.updated', payload(f.server.change('d1', { body: 'newer' }))); again.refresh(); await drain(); assert.equal(f.server.calls.length, calls);
  again.setActive(true); await drain(); assert.equal(f.store.get('d1')!.text('body'), 'newer'); again.dispose();
  f.store.edit('d1', 'body', 'last'); f.store.dispose(); assert.equal(guards.size, 1); await drain(); assert.equal(f.server.drafts.get('d1')!.body, 'last'); assert.equal(guards.size, 0);
});
