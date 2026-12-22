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
export interface MailFilters { query: string; sender: string; subject: string; server_state: 'all' | 'live' | 'deleted_on_server'; unread_only: boolean; has_attachment: boolean; starred_only: boolean; ai_allowed_only: boolean }
export interface MailSort { by: 'date' | 'size'; dir: 'asc' | 'desc' }
export type MailLayout = 'list-only' | 'split-bottom' | 'split-right';
export type Breakpoint = 'compact' | 'medium' | 'wide';
export type MailAction = 'mark-read' | 'star' | 'move' | 'delete' | 'spam' | 'folder-create' | 'folder-empty';
/** What a rebuilt view needs to look the same. Mail text and drafts are never part of it. */
export interface MailState {
  folder: string; expanded: string[]; open: Record<string, string[]>; active: string; layout: MailLayout; sidebarCollapsed: boolean;
  filters: MailFilters; sort: MailSort; count: number; listTop: number; readerTop: number;
}

export const pageSize = 50, refreshPage = 200, rowCap = 600, detailCap = 12, detailReads = 4, actionBatch = 200;

export const noFilters = (): MailFilters => ({ query: '', sender: '', subject: '', server_state: 'all', unread_only: false, has_attachment: false, starred_only: false, ai_allowed_only: false });
export const newMailState = (): MailState => ({ folder: '', expanded: [], open: {}, active: '', layout: 'split-right', sidebarCollapsed: false, filters: noFilters(), sort: { by: 'date', dir: 'desc' }, count: 0, listTop: 0, readerTop: 0 });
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
const aborted = (error: unknown): boolean => error instanceof Error && error.name === 'AbortError';

/**
 * Folders, thread rows and opened threads of one mail workspace. It holds no
 * DOM. Every answer checks the read it belongs to, so a result for an earlier
 * folder, filter or sort never lands in the current list.
 */
export class MailListing {
  readonly state: MailState; folders: MailFolder[] = []; threads: MailSummary[] = []; cursor = ''; error = ''; loading = false; loaded = false; foldersLoaded = false;
  readonly details = new Map<string, MailMessage[]>(); readonly detailErrors = new Map<string, string>(); readonly denied = new Set<MailAction>(); readonly own = new Set<string>();
  private readonly api: ChatAPI; private readonly plugin: string; private readonly workspace: string; private readonly changed: () => void;
  private run: AbortController | null = null; private folderRun = 0; private pinned = ''; private readonly reading = new Map<string, AbortController>(); private disposed = false;

  constructor(api: ChatAPI, plugin: string, workspace: string, state: MailState, changed: () => void) { this.api = api; this.plugin = plugin; this.workspace = workspace; this.state = state; this.changed = changed; }

  get folder(): MailFolder | undefined { return this.folders.find(f => f.folder_ext_id === this.state.folder); }
  get full(): boolean { return this.threads.length >= rowCap; }
  thread(id: string): MailSummary | undefined { return this.threads.find(t => t.thread_id === id); }
  allows(action: MailAction, folder = this.folder): boolean { return allows(folder, action, this.denied); }
  /** Threads whose content is on screen or was opened last. */
  opened(): string[] { return [...new Set([...this.state.expanded, ...(this.state.active ? [this.state.active] : [])])]; }

  stop(): void { this.run?.abort(); this.run = null; this.loading = false; this.folderRun++; for (const run of this.reading.values()) run.abort(); this.reading.clear(); }
  dispose(): void { this.stop(); this.disposed = true; this.details.clear(); this.threads = []; }

  private get scope(): { plugin_id: string; workspace_id: string } { return { plugin_id: this.plugin, workspace_id: this.workspace }; }
  private filterQuery(): Record<string, string | number | boolean | undefined> {
    const f = this.state.filters, on = (value: boolean): true | undefined => value || undefined;
    return { query: f.query, sender: f.sender, subject: f.subject, server_state: f.server_state === 'all' ? undefined : f.server_state, unread_only: on(f.unread_only), has_attachment: on(f.has_attachment), starred_only: on(f.starred_only), ai_allowed_only: on(f.ai_allowed_only) };
  }

  /** Re-reads everything shown and keeps the rows until the new ones are complete. */
  async refresh(): Promise<void> { await this.loadFolders(); await Promise.all([this.load(false), pool(this.opened(), detailReads, id => this.read(id))]); }

  async loadFolders(): Promise<void> {
    const run = ++this.folderRun;
    try {
      const { folders } = await this.api.call<{ folders?: MailFolder[] }>('/mail/folders' + query(this.scope));
      if (this.disposed || run !== this.folderRun) return;
      this.folders = folders || []; this.foldersLoaded = true; this.error = '';
      if (!this.folder) this.reset(() => { this.state.folder = (this.folders.find(f => f.folder_role === 'inbox') || this.folders[0])?.folder_ext_id || ''; });
    } catch (error) { if (this.disposed || run !== this.folderRun) return; this.error = message(error); }
    this.changed();
  }

  private reset(change: () => void): void {
    this.stop(); change(); Object.assign(this.state, { expanded: [], open: {}, active: '', count: 0, listTop: 0, readerTop: 0 });
    this.threads = []; this.cursor = this.pinned = ''; this.loaded = false; this.details.clear(); this.detailErrors.clear();
  }
  /** Shows another folder, filter or sort from the top. */
  async show(change: (state: MailState) => void): Promise<void> { this.reset(() => change(this.state)); await this.load(false); }

  async load(more: boolean): Promise<void> {
    const { folder } = this.state; if (!folder || this.disposed || more && (this.loading || !this.cursor || this.full)) return;
    this.run?.abort(); const run = this.run = new AbortController(); this.loading = true; this.changed();
    const wanted = more ? this.threads.length + pageSize : Math.max(pageSize, Math.min(rowCap, this.threads.length || this.state.count)), rows = new Map(more ? this.threads.map(t => [t.thread_id, t]) : []);
    let cursor = more ? this.cursor : '';
    try {
      do {
        const page = await this.api.call<{ threads?: MailSummary[]; next_cursor?: string }>('/mail/threads' + query({ ...this.scope, folder_ext_id: folder, ...this.filterQuery(), sort_by: this.state.sort.by, sort_dir: this.state.sort.dir, limit: Math.min(refreshPage, Math.max(pageSize, wanted - rows.size)), cursor }), 'GET', undefined, run.signal);
        if (this.run !== run) return;
        const next = page.next_cursor || '', before = rows.size; for (const t of page.threads || []) rows.set(t.thread_id, t);
        // A cursor that brings nothing new must not be followed forever.
        cursor = next === cursor || rows.size === before ? '' : next;
      } while (cursor && rows.size < wanted);
      const list = [...rows.values()].slice(0, rowCap);
      // Reading a mail takes it out of an unread list. It stays while it is open.
      // So does a thread opened from a search hit that lies beyond the loaded rows.
      if (!more) { const opened = this.opened(); this.threads.forEach((t, i) => { if ((this.state.filters.unread_only || t.thread_id === this.pinned) && opened.includes(t.thread_id) && !rows.has(t.thread_id)) list.splice(Math.min(i, list.length), 0, t); }); }
      this.threads = list; this.cursor = cursor; this.loaded = true; this.error = ''; this.state.count = list.length;
    } catch (error) { if (this.run !== run || aborted(error)) return; this.error = message(error); }
    this.run = null; this.loading = false; this.changed();
  }

  /** Lists a thread found elsewhere even when its page was not loaded. */
  pin(id: string, messages: readonly MailMessage[]): void {
    const last = messages.at(-1); if (!last || this.thread(id)) return;
    this.pinned = id;
    this.threads = [{
      thread_id: id, message_count: messages.length, unread_count: messages.filter(m => m.is_unread).length, total_size_bytes: messages.reduce((n, m) => n + m.size_bytes, 0), has_attachments: messages.some(m => m.has_attachments), is_starred: messages.some(m => m.is_starred),
      server_state: messages.every(localCopy) ? last.server_state : 'live', latest_ext_msg_id: last.ext_msg_id, latest_sent_at: last.sent_at, subject: last.subject, sender_name: last.sender_name, sender_email: last.sender_email, sender_ext_id: last.sender_ext_id,
    }, ...this.threads];
  }

  /** Reads the whole thread, so filters never hide part of a conversation. */
  async read(id: string): Promise<void> {
    if (!id || this.disposed) return;
    this.reading.get(id)?.abort(); const run = new AbortController(); this.reading.set(id, run);
    try {
      const messages = await this.fetch(id, false, run.signal); if (this.reading.get(id) !== run) return;
      this.details.delete(id); this.details.set(id, messages); this.detailErrors.delete(id);
      for (const m of messages) if (m.folder_role === 'sent' && m.sender_email) this.own.add(address(m.sender_email));
      const spare = [...this.details.keys()].filter(key => !this.opened().includes(key)); for (const key of spare.slice(0, Math.max(0, spare.length - detailCap))) this.details.delete(key);
    } catch (error) { if (this.reading.get(id) !== run || aborted(error)) return; this.detailErrors.set(id, message(error)); }
    this.reading.delete(id); this.changed();
  }

  private async fetch(id: string, matching: boolean, signal?: AbortSignal): Promise<MailMessage[]> {
    const { messages } = await this.api.call<{ messages?: MailMessage[] }>('/mail/threads/' + encodeURIComponent(id) + query({ ...this.scope, folder_ext_id: this.state.folder, ...(matching ? this.filterQuery() : {}) }), 'GET', undefined, signal);
    return messages || [];
  }

  /** Messages an action on these rows covers. Copies kept only here have nothing left to act on. */
  async actionIDs(ids: readonly string[]): Promise<string[]> {
    const { folder } = this.state, found = new Map<string, string[]>();
    await pool(ids, detailReads, async id => {
      const t = this.thread(id); if (!t || localCopy(t)) return;
      found.set(id, t.message_count <= 1 ? [t.latest_ext_msg_id] : (await this.fetch(id, true)).filter(m => !localCopy(m)).map(m => m.ext_msg_id));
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
    for (let at = 0; at < ids.length; at += actionBatch) await this.act(action, { folder_ext_id: folder, ext_msg_ids: ids.slice(at, at + actionBatch), ...extra });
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
