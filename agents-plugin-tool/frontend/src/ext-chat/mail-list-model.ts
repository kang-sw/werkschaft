import { ApiError, query, tr } from './api.ts';
import type { Attachment, ChatAPI, MailMeta } from './api.ts';
import type { MailDraftSeed } from './mail-draft-store.ts';
import type { BlockedImage } from './mail-html-frame.ts';
import { unescapeText } from './wsext-render.ts';

export interface MailFolder {
  folder_ext_id: string; folder_role?: string; name: string; parent_ext_id?: string; total_count: number; unread_count: number; draft_count: number; agent_read_opt_in: boolean;
  mail?: boolean; mail_triage?: boolean; mail_folders?: boolean; mail_html?: boolean; sync_backfill?: boolean; unsupported_actions?: Record<string, boolean>;
}
/** Counts cover only the messages matching the current filters. */
export interface MailSummary {
  thread_id: string; message_count: number; unread_count: number; total_size_bytes: number; has_attachments: boolean; is_starred: boolean; server_state: string;
  latest_ext_msg_id: string; latest_sent_at?: string; subject?: string; sender_name?: string; sender_email?: string; sender_ext_id?: string;
}
export interface MailMessage {
  ext_msg_id: string; folder_ext_id: string; folder_role?: string; thread_root_id: string; in_reply_to?: string; sent_at: string; sender_ext_id?: string; sender_name?: string; sender_email?: string;
  subject?: string; recipients?: string[]; text_md?: string; plain_fallback?: string; body_html_sanitized?: string; blocked_images?: BlockedImage[]; mail_meta?: MailMeta; attachments?: Attachment[];
  has_attachments: boolean; size_bytes: number; is_starred: boolean; is_unread: boolean; server_state: string;
}
/** Text filters match a part of the value. A participant is the sender or anyone in To or Cc, never in Bcc. */
export interface MailFilters { query: string; sender: string; to: string; cc: string; participant: string; subject: string; server_state: 'all' | 'live' | 'deleted_on_server'; unread_only: boolean; has_attachment: boolean; starred_only: boolean; ai_allowed_only: boolean }
export interface MailSort { by: 'date' | 'size'; dir: 'asc' | 'desc' }
export type MailLayout = 'list-only' | 'split-bottom' | 'split-right';
export type Breakpoint = 'compact' | 'medium' | 'wide';
export type MailAction = 'mark-read' | 'star' | 'move' | 'delete' | 'spam' | 'folder-create' | 'folder-empty';
/** Where a page starts. The server only pages onward, so the way back needs the starts that were passed. */
export interface PageMark { cursor: string; size: number }
interface LoadedPage extends PageMark { first: string }
/** What a rebuilt view needs to look the same. Mail text and drafts are never part of it. */
export interface MailState {
  folder: string; expanded: string[]; open: Record<string, string[]>; active: string; layout: MailLayout; sidebarCollapsed: boolean;
  filters: MailFilters; sort: MailSort; head: string; trail: PageMark[]; count: number; listTop: number; readerTop: number; reads: AcknowledgedReads;
}

export const pageSize = 50, refreshPage = 200, rowCap = 600, trailCap = 400, detailCap = 12, detailReads = 4, actionBatch = 200, readCap = 500;

interface ThreadReads { folder: string; thread: string; ids: Set<string>; row: string; stale: number }
interface FolderReads { cursor: number; unread: number; pending: number }
/**
 * Reads that a folder without mail_triage acknowledged. The server keeps only
 * one position per folder for them and the archive goes on reporting the mails
 * as unread, so they are remembered here for as long as the document lives. An
 * entry goes once the archive agrees; the oldest go when there are too many.
 */
export class AcknowledgedReads {
  private readonly folders = new Map<string, FolderReads>(); private readonly threads = new Map<string, ThreadReads>(); private size = 0;
  private key(folder: string, thread: string): string { return JSON.stringify([folder, thread]); }
  /** The newest position the server accepted, or 0. */
  cursor(folder: string): number { return this.folders.get(folder)?.cursor || 0; }
  get(folder: string, thread: string): ThreadReads | undefined { return this.threads.get(this.key(folder, thread)); }
  of(folder: string): ThreadReads[] { return [...this.threads.values()].filter(t => t.folder === folder); }
  add(folder: string, thread: string, ids: readonly string[], cursor: number, unread: number): void {
    const at = this.folders.get(folder) || { cursor: 0, unread, pending: 0 }, key = this.key(folder, thread), entry = this.threads.get(key) || { folder, thread, ids: new Set<string>(), row: '', stale: 0 };
    at.cursor = Math.max(at.cursor, cursor); this.folders.set(folder, at); entry.row = ''; this.threads.delete(key); this.threads.set(key, entry);
    for (const id of ids) if (!entry.ids.has(id)) { entry.ids.add(id); at.pending++; this.size++; }
    for (const old of this.threads.values()) { if (this.size <= readCap) break; for (const id of [...old.ids]) { if (this.size <= readCap) break; this.drop(old, id); } }
  }
  drop(entry: ThreadReads, id: string): void {
    if (!entry.ids.delete(id)) return;
    entry.row = ''; this.size--; this.folders.get(entry.folder)!.pending--; if (!entry.ids.size) this.threads.delete(this.key(entry.folder, entry.thread));
  }
  release(folder: string, ids: readonly string[]): void { if (this.size) for (const entry of this.of(folder)) for (const id of ids) this.drop(entry, id); }
  /** Forgets what the archive no longer reports as unread. */
  confirm(folder: string, thread: string, messages: readonly MailMessage[]): void {
    const entry = this.get(folder, thread); if (!entry) return;
    const unread = new Set(messages.filter(m => m.is_unread).map(m => m.ext_msg_id)); for (const id of [...entry.ids]) if (!unread.has(id)) this.drop(entry, id);
  }
  /** A count that fell may already leave out some of these reads. */
  fell(f: MailFolder): boolean { const at = this.folders.get(f.folder_ext_id); return !!at?.pending && f.unread_count < at.unread; }
  counted(f: MailFolder): void { const at = this.folders.get(f.folder_ext_id); if (at) at.unread = f.unread_count; }
  shown(f: MailFolder): MailFolder { const pending = this.folders.get(f.folder_ext_id)?.pending; return pending ? { ...f, unread_count: Math.max(0, f.unread_count - pending) } : f; }
}

export const noFilters = (): MailFilters => ({ query: '', sender: '', to: '', cc: '', participant: '', subject: '', server_state: 'all', unread_only: false, has_attachment: false, starred_only: false, ai_allowed_only: false });
export const newMailState = (): MailState => ({ folder: '', expanded: [], open: {}, active: '', layout: 'split-right', sidebarCollapsed: false, filters: noFilters(), sort: { by: 'date', dir: 'desc' }, head: '', trail: [], count: 0, listTop: 0, readerTop: 0, reads: new AcknowledgedReads() });
/** A copy for another view. The reads stay shared, so one acknowledged after its view was closed still counts. */
export function copyMailState({ reads, ...state }: MailState): MailState { return { ...structuredClone(state), reads }; }
export const breakpoint = (width: number): Breakpoint => width < 720 ? 'compact' : width < 1280 ? 'medium' : 'wide';
export const rowDensity = (width: number): Breakpoint => width < 720 ? 'compact' : width < 960 ? 'medium' : 'wide';
/** Side by side needs a wide card. The preference itself is kept for when there is room again. */
export const effectiveLayout = (preferred: MailLayout, at: Breakpoint): MailLayout => preferred === 'split-right' && at !== 'wide' ? 'split-bottom' : preferred;
export const localCopy = (row: { server_state: string }): boolean => row.server_state === 'deleted_on_server';
export const filtered = (f: MailFilters): boolean => JSON.stringify(f) !== JSON.stringify(noFilters());

const methods: Record<MailAction, string> = { 'mark-read': 'mail/mark_read', star: 'mail/star', move: 'mail/move', delete: 'mail/delete', spam: 'mail/spam', 'folder-create': 'mail/folder_create', 'folder-empty': 'mail/folder_empty' };
export function allows(folder: MailFolder | undefined, action: MailAction, denied: ReadonlySet<MailAction> = new Set()): boolean {
  if (!folder || denied.has(action) || folder.unsupported_actions?.[methods[action]]) return false;
  return action.startsWith('folder-') ? !!folder.mail_folders : !!folder.mail_triage;
}

export function listDate(iso: string | undefined, compact = false, now = new Date()): string {
  const at = new Date(iso || ''); if (Number.isNaN(at.getTime())) return '';
  if (at.toDateString() === now.toDateString()) return at.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });
  return at.toLocaleDateString(undefined, at.getFullYear() === now.getFullYear() ? { month: compact ? 'numeric' : '2-digit', day: compact ? 'numeric' : '2-digit' } : { year: compact ? '2-digit' : 'numeric', month: '2-digit', day: '2-digit' });
}
export function fullDate(iso: string): string { const at = new Date(iso); return Number.isNaN(at.getTime()) ? '' : at.toLocaleString(); }
export const senderName = (m: { sender_name?: string; sender_email?: string; sender_ext_id?: string }): string => m.sender_name || m.sender_email || m.sender_ext_id || '';

// ---- Seeds for new drafts ----

const address = (value: string): string => (/<([^<>]+)>\s*$/.exec(value)?.[1] || value).trim().toLowerCase();
function unique(values: readonly string[], seen: Set<string>): string[] { return values.filter(v => { const key = address(v); if (!key || seen.has(key)) return false; seen.add(key); return true; }); }
const prefixed = (prefix: string, subject: string): string => new RegExp('^\\s*' + prefix + '\\s*:', 'i').test(subject) ? subject : prefix + ': ' + subject;
function quoted(m: MailMessage): string {
  const text = unescapeText(m.text_md || m.plain_fallback || '').replace(/\r\n?/g, '\n').trimEnd();
  return '\n\n' + tr("js.extchat.mail_quote_header", fullDate(m.sent_at), senderName(m)) + '\n' + text.split('\n').map(line => '> ' + line).join('\n');
}
/** Reply to one message. Own addresses are left out of a reply to all as far as they are known. */
export function replySeed(m: MailMessage, threadID: string, all: boolean, own: ReadonlySet<string> = new Set()): MailDraftSeed {
  const sent = m.folder_role === 'sent', from = m.sender_email || m.sender_ext_id || '', seen = new Set<string>(), to = unique(sent ? m.mail_meta?.to || [] : [from], seen);
  if (all) { for (const mine of own) seen.add(mine); to.push(...unique(sent ? [] : m.mail_meta?.to || [], seen)); }
  return {
    source_conversation_ext_id: m.folder_ext_id, reply_thread_id: threadID, in_reply_to: m.ext_msg_id,
    to, ...(all ? { cc: unique(m.mail_meta?.cc || [], seen) } : {}), subject: prefixed('Re', m.subject || ''), body: quoted(m),
  };
}
export function forwardSeed(m: MailMessage): MailDraftSeed { return { source_conversation_ext_id: m.folder_ext_id, subject: prefixed('Fwd', m.subject || ''), body: quoted(m) }; }

/** Short threads open completely. Longer ones open their last two messages and whatever is unread. */
export function defaultOpen(messages: readonly MailMessage[]): string[] {
  return messages.filter((m, i) => messages.length <= 2 || i >= messages.length - 2 || m.is_unread).map(m => m.ext_msg_id);
}

async function pool<T>(items: readonly T[], limit: number, run: (item: T) => Promise<void>): Promise<void> {
  let next = 0; const worker = async (): Promise<void> => { while (next < items.length) await run(items[next++]!); };
  await Promise.all(Array.from({ length: Math.min(limit, items.length) }, worker));
}
const message = (error: unknown): string => error instanceof Error ? error.message : String(error);
function summarize(id: string, messages: readonly MailMessage[]): MailSummary {
  const last = messages.at(-1)!;
  return {
    thread_id: id, message_count: messages.length, unread_count: messages.filter(m => m.is_unread).length, total_size_bytes: messages.reduce((n, m) => n + m.size_bytes, 0), has_attachments: messages.some(m => m.has_attachments), is_starred: messages.some(m => m.is_starred),
    server_state: messages.every(localCopy) ? last.server_state : 'live', latest_ext_msg_id: last.ext_msg_id, latest_sent_at: last.sent_at, subject: last.subject, sender_name: last.sender_name, sender_email: last.sender_email, sender_ext_id: last.sender_ext_id,
  };
}
const aborted = (error: unknown): boolean => error instanceof Error && error.name === 'AbortError';

/** The two reads that can fail on their own. */
export type MailSource = 'folders' | 'list';

/**
 * Folders, thread rows and opened threads of one mail workspace. It holds no
 * DOM. Every answer checks the read it belongs to, so a result for an earlier
 * folder, filter or sort never lands in the current list.
 *
 * The rows are a window of at most rowCap over the whole folder. Paging past
 * either end drops whole pages at the other one, together with whatever was
 * open there. state.head is the cursor the window starts after.
 */
export class MailListing {
  readonly state: MailState; folders: MailFolder[] = []; threads: MailSummary[] = []; cursor = ''; loading = false; loaded = false; foldersLoaded = false;
  readonly details = new Map<string, MailMessage[]>(); readonly detailErrors = new Map<string, string>(); readonly denied = new Set<MailAction>(); readonly own = new Set<string>();
  private readonly api: ChatAPI; private readonly plugin: string; private readonly workspace: string; private readonly changed: () => void; private readonly finished: (source: MailSource, error: string | null) => void;
  // Kept apart: folders that load again say nothing about rows that still do not.
  private folderError = ''; private listError = '';
  /** Whether opened threads show inside their rows. Otherwise only the active one is on screen, in the reader. */
  inline = true; paging = false;
  private pages: LoadedPage[] = []; private turning: Promise<void> | null = null; private stops = 0;
  private run: AbortController | null = null; private folderRun = 0; private pinned = ''; private unread = new Map<string, number>(); private readonly reading = new Map<string, AbortController>(); private disposed = false;

  /** finished() gets every read that ran to its end: why it failed, or null. A stopped or superseded read says nothing. */
  constructor(api: ChatAPI, plugin: string, workspace: string, state: MailState, changed: () => void, finished: (source: MailSource, error: string | null) => void = () => {}) { this.api = api; this.plugin = plugin; this.workspace = workspace; this.state = state; this.changed = changed; this.finished = finished; }

  /** Why the folders or the rows could not be read, until they are or the user dismisses it. */
  get error(): string { return this.folderError || this.listError; }
  dismiss(): void { this.folderError = this.listError = ''; }
  get folder(): MailFolder | undefined { return this.folders.find(f => f.folder_ext_id === this.state.folder); }
  thread(id: string): MailSummary | undefined { return this.threads.find(t => t.thread_id === id); }
  /** The row of a thread, or one made from its messages when it is only in the reader. */
  summary(id: string): MailSummary | undefined { const messages = this.details.get(id); return this.thread(id) || (messages?.length ? summarize(id, messages) : undefined); }
  allows(action: MailAction, folder = this.folder): boolean { return allows(folder, action, this.denied); }
  /** Threads whose content is on screen. */
  opened(): string[] { return [...new Set([...(this.inline ? this.state.expanded : []), ...(this.state.active ? [this.state.active] : [])])]; }

  private halt(): void { this.run?.abort(); this.run = this.turning = null; this.loading = this.paging = false; this.folderRun++; for (const run of this.reading.values()) run.abort(); this.reading.clear(); }
  stop(): void { this.stops++; this.halt(); }
  dispose(): void { this.stop(); this.dismiss(); this.disposed = true; this.details.clear(); this.threads = []; this.pages = []; }

  private get scope(): { plugin_id: string; workspace_id: string } { return { plugin_id: this.plugin, workspace_id: this.workspace }; }
  private filterQuery(): Record<string, string | number | boolean | undefined> {
    const f = this.state.filters, on = (value: boolean): true | undefined => value || undefined;
    return { query: f.query, sender: f.sender, to: f.to, cc: f.cc, participant: f.participant, subject: f.subject, server_state: f.server_state === 'all' ? undefined : f.server_state, unread_only: on(f.unread_only), has_attachment: on(f.has_attachment), starred_only: on(f.starred_only), ai_allowed_only: on(f.ai_allowed_only) };
  }

  /** Re-reads everything shown and keeps the rows until the new ones are complete. */
  async refresh(): Promise<void> { const { stops } = this; await this.loadFolders(); if (stops === this.stops) await Promise.all([this.load(false), this.readOpened()]); }
  readOpened(): Promise<void> { return pool(this.opened(), detailReads, id => this.read(id)); }

  async loadFolders(): Promise<void> {
    const run = ++this.folderRun;
    try {
      const { folders } = await this.api.call<{ folders?: MailFolder[] }>('/mail/folders' + query(this.scope));
      if (this.disposed || run !== this.folderRun) return;
      const { reads } = this.state, listed = folders || [];
      for (const f of listed) { if (!reads.fell(f) || await this.recheck(f.folder_ext_id, run)) reads.counted(f); if (this.disposed || run !== this.folderRun) return; }
      this.unread = new Map(listed.map(f => [f.folder_ext_id, f.unread_count])); this.folders = listed.map(f => reads.shown(f)); this.foldersLoaded = true; this.folderError = ''; this.finished('folders', null);
      if (!this.folder) this.reset(() => { this.state.folder = (this.folders.find(f => f.folder_role === 'inbox') || this.folders[0])?.folder_ext_id || ''; });
    } catch (error) { if (this.disposed || run !== this.folderRun) return; this.folderError = message(error); this.finished('folders', this.folderError); }
    this.changed();
  }
  /** Asks again for the threads read here. False when an answer is missing. */
  private async recheck(folder: string, run: number): Promise<boolean> {
    let complete = true;
    await pool(this.state.reads.of(folder), detailReads, async ({ thread }) => {
      if (this.disposed || run !== this.folderRun) { complete = false; return; }
      try { this.state.reads.confirm(folder, thread, await this.fetch(thread, false, undefined, folder)); } catch { complete = false; }
    });
    return complete;
  }

  private reset(change: () => void): void {
    this.halt(); change(); Object.assign(this.state, { expanded: [], open: {}, active: '', head: '', trail: [], count: 0, listTop: 0, readerTop: 0 });
    this.threads = []; this.pages = []; this.cursor = this.pinned = this.listError = ''; this.loaded = false; this.details.clear(); this.detailErrors.clear();
  }
  /** Shows another folder, filter or sort from the top. */
  async show(change: (state: MailState) => void): Promise<void> { this.reset(() => change(this.state)); await this.load(false); }

  /** Reads the window again, or one page more after it. */
  async load(more: boolean): Promise<void> {
    if (this.disposed) return;
    // Without folders there are no rows to read, so none that could still fail.
    if (!this.state.folder) { if (this.foldersLoaded) this.finished('list', null); return; }
    if (more) { if (!this.loading && this.cursor) await this.turn(signal => this.onward(signal)); return; }
    // A page being read joins the list first. Cancelling it would let frequent refreshes keep the list from growing.
    const { stops, turning } = this; if (turning) { await turning; if (stops !== this.stops) return; }
    const { head, trail, count } = this.state; await this.track(signal => this.reread(signal, head, trail, Math.max(pageSize, Math.min(rowCap, this.threads.length || count))));
  }
  /** Reads the page before the window. */
  async back(): Promise<void> {
    const mark = this.state.trail.at(-1); if (!mark || this.loading || this.disposed) return;
    await this.turn(async signal => {
      const { state } = this, { rows, next } = await this.fetchPage(mark.cursor, mark.size, signal); if (signal.aborted) return;
      const trail = state.trail.slice(0, -1), known = new Set(this.threads.map(t => t.thread_id));
      // Rows moved since that page was passed: joining it here would repeat or skip some.
      if (!rows.length || next !== state.head || rows.some(t => known.has(t.thread_id))) { await this.reread(signal, mark.cursor, trail, Math.min(rowCap, this.threads.length + mark.size)); return; }
      this.threads = [...rows, ...this.threads]; this.pages = [{ ...mark, first: rows[0]!.thread_id }, ...this.pages]; state.head = mark.cursor; state.trail = trail; this.evict(-1);
    });
  }
  /** Returns to the first page, however far the window went. */
  async restart(): Promise<void> { if (this.state.folder && !this.disposed) await this.track(signal => this.reread(signal, '', [], pageSize)); }

  private turn(work: (signal: AbortSignal) => Promise<void>): Promise<void> {
    const turning = this.track(work, true).finally(() => { if (this.turning === turning) this.turning = null; }); this.turning = turning; return turning;
  }
  private async track(work: (signal: AbortSignal) => Promise<void>, paging = false): Promise<void> {
    this.run?.abort(); const run = this.run = new AbortController(); this.loading = true; this.paging = paging; this.changed();
    try { await work(run.signal); if (this.run !== run) return; this.loaded = true; this.listError = ''; this.state.count = this.threads.length; this.finished('list', null); }
    catch (error) { if (this.run !== run || aborted(error)) return; this.listError = message(error); this.finished('list', this.listError); }
    this.run = null; this.loading = this.paging = false; this.changed();
  }
  private async fetchPage(cursor: string, limit: number, signal: AbortSignal): Promise<{ rows: MailSummary[]; next: string }> {
    const { folder, sort } = this.state, page = await this.api.call<{ threads?: MailSummary[]; next_cursor?: string }>('/mail/threads' + query({ ...this.scope, folder_ext_id: folder, ...this.filterQuery(), sort_by: sort.by, sort_dir: sort.dir, limit, cursor }), 'GET', undefined, signal);
    return { rows: await this.withReads(folder, page.threads || [], signal), next: page.next_cursor || '' };
  }
  /** Rows without the reads that the archive still counts. Only a thread that changed and holds other mails too needs a look inside. */
  private async withReads(folder: string, rows: readonly MailSummary[], signal: AbortSignal): Promise<MailSummary[]> {
    const { reads, filters } = this.state, out = [...rows], all = !filtered(filters), known = [...rows.entries()].filter(([, t]) => reads.get(folder, t.thread_id));
    await pool(known, detailReads, async ([i, t]) => {
      const entry = reads.get(folder, t.thread_id); if (!entry || signal.aborted) return;
      if (!t.unread_count) { if (all) reads.confirm(folder, t.thread_id, []); return; }
      let stale = 0; const row = JSON.stringify([filters, t.message_count, t.unread_count, t.latest_ext_msg_id]);
      if (t.message_count === 1) stale = entry.ids.has(t.latest_ext_msg_id) ? 1 : 0;
      else if (entry.row === row) ({ stale } = entry);
      else {
        try {
          const messages = await this.fetch(t.thread_id, true, signal, folder); stale = messages.filter(m => m.is_unread && entry.ids.has(m.ext_msg_id)).length;
          if (all) reads.confirm(folder, t.thread_id, messages); entry.row = row; entry.stale = stale;
        } catch { return; }
      }
      if (stale) out[i] = { ...t, unread_count: Math.max(0, t.unread_count - stale) };
    });
    return out;
  }

  private async onward(signal: AbortSignal): Promise<void> {
    const { cursor } = this, { rows, next } = await this.fetchPage(cursor, pageSize, signal); if (signal.aborted) return;
    const got = new Map(rows.map(t => [t.thread_id, t])), known = new Set(this.threads.map(t => t.thread_id)), fresh = [...got.values()].filter(t => !known.has(t.thread_id));
    this.threads = [...this.threads.map(t => got.get(t.thread_id) || t), ...fresh]; if (fresh.length) this.pages = [...this.pages, { cursor, size: rows.length, first: fresh[0]!.thread_id }];
    // A cursor that brings nothing new must not be followed forever.
    this.cursor = next === cursor || !fresh.length ? '' : next; this.evict(1);
  }

  private async reread(signal: AbortSignal, head: string, trail: PageMark[], wanted: number): Promise<void> {
    const { state } = this, rows = new Map<string, MailSummary>(), pages: LoadedPage[] = []; let cursor = head;
    do {
      const page = await this.fetchPage(cursor, Math.min(refreshPage, Math.max(pageSize, wanted - rows.size)), signal); if (signal.aborted) return;
      const first = page.rows.find(t => !rows.has(t.thread_id))?.thread_id; for (const t of page.rows) rows.set(t.thread_id, t);
      if (first !== undefined) pages.push({ cursor, size: page.rows.length, first });
      cursor = page.next === cursor || first === undefined ? '' : page.next;
    } while (cursor && rows.size < wanted && rows.size + pageSize <= rowCap);
    // Nothing is left after the window's start, so the list begins again at the top.
    if (!rows.size && head) { await this.reread(signal, '', [], pageSize); return; }
    const list = [...rows.values()];
    // Reading a mail takes it out of an unread list. It stays while it is open.
    // So does a thread opened from a search hit that lies beyond the loaded rows.
    if (head === state.head) { const opened = this.opened(); this.threads.forEach((t, i) => { if ((state.filters.unread_only || t.thread_id === this.pinned) && opened.includes(t.thread_id) && !rows.has(t.thread_id)) list.splice(Math.min(i, list.length), 0, t); }); }
    const listed = new Set(list.map(t => t.thread_id)), gone = [...this.threads.map(t => t.thread_id), ...state.expanded, state.active].filter(id => id && !listed.has(id));
    this.threads = list; this.pages = pages; this.cursor = cursor; state.head = head; state.trail = trail; this.forget(gone);
  }

  /** Whole pages at the far end that have to go so that this many more rows fit. */
  private excess(way: -1 | 1, extra: number): { pages: number; rows: MailSummary[] } {
    const { threads, pages } = this; let count = 0, rows: MailSummary[] = [];
    while (threads.length + extra - rows.length > rowCap && count < pages.length - 1) {
      const { first } = pages[way > 0 ? count + 1 : pages.length - count - 1]!, edge = threads.findIndex(t => t.thread_id === first); if (edge < 0) break;
      count++; rows = way > 0 ? threads.slice(0, edge) : threads.slice(edge);
    }
    return { pages: count, rows };
  }
  /** Threads that the next page in this direction would push out of the list. */
  leaving(way: -1 | 1): string[] { return this.excess(way, way > 0 ? pageSize : this.state.trail.at(-1)?.size || 0).rows.map(t => t.thread_id); }
  private evict(way: -1 | 1): void {
    const { state } = this, { pages, rows } = this.excess(way, 0); if (!pages) return;
    if (way > 0) { state.trail = [...state.trail, ...this.pages.slice(0, pages).map(({ cursor, size }) => ({ cursor, size }))].slice(-trailCap); this.pages = this.pages.slice(pages); state.head = this.pages[0]!.cursor; this.threads = this.threads.slice(rows.length); }
    else { this.cursor = this.pages.at(-pages)!.cursor; this.pages = this.pages.slice(0, -pages); this.threads = this.threads.slice(0, -rows.length); }
    this.forget(rows.map(t => t.thread_id));
  }
  /** Closes threads whose rows left the list. The reader keeps its thread, which is on screen without a row. */
  private forget(ids: readonly string[]): void {
    const { state } = this, gone = new Set(ids); if (!this.inline) gone.delete(state.active); if (!gone.size) return;
    state.expanded = state.expanded.filter(id => !gone.has(id)); if (gone.has(state.active)) state.active = state.expanded.at(-1) || '';
    for (const id of gone) { this.reading.get(id)?.abort(); this.reading.delete(id); this.details.delete(id); this.detailErrors.delete(id); delete state.open[id]; }
  }

  /** Lists a thread found elsewhere even when its page was not loaded. */
  pin(id: string, messages: readonly MailMessage[]): void {
    if (!messages.length || this.thread(id)) return;
    this.pinned = id; this.threads = [summarize(id, messages), ...this.threads];
  }

  /** Reads the whole thread, so filters never hide part of a conversation. */
  async read(id: string): Promise<void> {
    if (!id || this.disposed) return;
    this.reading.get(id)?.abort(); const run = new AbortController(); this.reading.set(id, run);
    try {
      const { folder, reads } = this.state, answer = await this.fetch(id, false, run.signal); if (this.reading.get(id) !== run) return;
      reads.confirm(folder, id, answer); const known = reads.get(folder, id)?.ids, messages = known ? answer.map(m => known.has(m.ext_msg_id) ? { ...m, is_unread: false } : m) : answer;
      this.details.delete(id); this.details.set(id, messages); this.detailErrors.delete(id);
      for (const m of messages) if (m.folder_role === 'sent' && m.sender_email) this.own.add(address(m.sender_email));
      const { state } = this, shown = new Set([...state.expanded, state.active]), spare = [...this.details.keys()].filter(key => !shown.has(key)); for (const key of spare.slice(0, Math.max(0, spare.length - detailCap))) this.details.delete(key);
      // Which messages are open is remembered only as long as the thread itself.
      for (const key of Object.keys(state.open)) if (!shown.has(key) && !this.details.has(key)) delete state.open[key];
    } catch (error) { if (this.reading.get(id) !== run || aborted(error)) return; this.detailErrors.set(id, message(error)); }
    this.reading.delete(id); this.changed();
  }

  private async fetch(id: string, matching: boolean, signal?: AbortSignal, folder = this.state.folder): Promise<MailMessage[]> {
    const { messages } = await this.api.call<{ messages?: MailMessage[] }>('/mail/threads/' + encodeURIComponent(id) + query({ ...this.scope, folder_ext_id: folder, ...(matching ? this.filterQuery() : {}) }), 'GET', undefined, signal);
    return messages || [];
  }

  /** Messages an action on these rows covers. Copies kept only here have nothing left to act on. */
  async actionIDs(ids: readonly string[]): Promise<string[]> {
    const { folder } = this.state, found = new Map<string, string[]>(), rows = ids.map(id => this.summary(id));
    await pool(rows, detailReads, async t => {
      if (!t || localCopy(t)) return;
      found.set(t.thread_id, t.message_count <= 1 ? [t.latest_ext_msg_id] : (await this.fetch(t.thread_id, true)).filter(m => !localCopy(m)).map(m => m.ext_msg_id));
    });
    // The answers belong to the folder the user acted in.
    if (this.disposed || folder !== this.state.folder) return [];
    return [...new Set(ids.flatMap(id => found.get(id) || []))].filter(Boolean);
  }

  async act(action: MailAction, body: Record<string, unknown>): Promise<{ folder_ext_id?: string }> {
    try { return await this.api.call<{ folder_ext_id?: string }>('/mail/actions/' + action, 'POST', { ...this.scope, ...body }) || {}; }
    catch (error) { if (error instanceof ApiError && error.detail.error === 'mail_action_unsupported') { this.denied.add(action); this.changed(); } throw error; }
  }
  /** One action on many messages, sent in bounded parts for the folder it was started in. */
  async triage(action: MailAction, ids: readonly string[], extra: Record<string, unknown>, folder = this.state.folder): Promise<void> {
    for (let at = 0; at < ids.length; at += actionBatch) {
      const part = ids.slice(at, at + actionBatch); await this.act(action, { folder_ext_id: folder, ext_msg_ids: part, ...extra });
      // The archive itself keeps this state, so nothing older may cover it.
      if (action === 'mark-read') this.state.reads.release(folder, part);
    }
  }

  /** Keeps reads that the folder's position covers, wherever the user went since. */
  acknowledge(folder: string, mails: readonly { thread: string; id: string }[], cursor: number): void {
    if (!mails.length) return;
    const threads = new Map<string, string[]>(); for (const { thread, id } of mails) threads.set(thread, [...threads.get(thread) || [], id]);
    for (const [thread, ids] of threads) this.state.reads.add(folder, thread, ids, cursor, this.unread.get(folder) || 0);
    if (!this.disposed && folder === this.state.folder) this.markRead(new Set(mails.map(m => m.id)));
  }

  /** Shows an acknowledged read state at once. The next refresh confirms it. */
  markRead(ids: ReadonlySet<string>): void {
    let total = 0;
    for (const [id, messages] of this.details) {
      let count = 0; const next = messages.map(m => { if (!m.is_unread || !ids.has(m.ext_msg_id)) return m; count++; return { ...m, is_unread: false }; });
      if (!count) continue;
      total += count; this.details.set(id, next); this.threads = this.threads.map(t => t.thread_id === id ? { ...t, unread_count: Math.max(0, t.unread_count - count) } : t);
    }
    if (total) this.folders = this.folders.map(f => f.folder_ext_id === this.state.folder ? { ...f, unread_count: Math.max(0, f.unread_count - total) } : f);
    this.changed();
  }
}
