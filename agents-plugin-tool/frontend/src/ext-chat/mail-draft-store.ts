import { ApiError, query, tr } from './api.ts';
import type { ChatAPI } from './api.ts';
import { registerDraftGuard } from './leave-guard.ts';
import { draftFields, parseRecipients, recipientFields, sameField, wireValue } from './mail-draft-text.ts';
import type { DraftField } from './mail-draft-text.ts';

export interface MailDraftAttachment { sha256?: string; filename?: string; mime?: string; size_bytes?: number; external_link?: boolean; url?: string }
export interface MailDraftPending { base_revision: number; summary?: string; proposed_to: string[] | null; proposed_cc: string[] | null; proposed_bcc: string[] | null; proposed_subject: string; proposed_body: string; recipient_changed: boolean }
export interface MailDraftSummary { draft_id: string; revision: number; origin: string; tab_open: boolean; has_notice_dot: boolean; subject: string; has_pending_ai: boolean; updated_at: string }
export interface MailDraftView {
  draft_id: string; revision: number; origin: string; ai_linked_session_key?: string; tab_open: boolean; has_notice_dot: boolean;
  reply_thread_id?: string; in_reply_to?: string; source_conversation_ext_id?: string; to: string[]; cc: string[]; bcc: string[]; subject: string; body: string;
  attachments: MailDraftAttachment[]; pending_ai?: MailDraftPending; ai_edited: boolean; last_edited_by?: string; updated_at: string;
}
export interface MailDraftSeed { source_conversation_ext_id?: string; reply_thread_id?: string; in_reply_to?: string; to?: string[]; cc?: string[]; bcc?: string[]; subject?: string; body?: string }
export interface DraftUpload { readonly key: number; readonly file: File; state: 'waiting' | 'uploading' | 'failed'; error: string; before: number; lost: boolean; run: AbortController | null }
export interface DraftListener { change(): void; sent?(): void }

/** Unsaved text of one field, the server text it was typed over, and sent texts that may have been saved without an answer. */
interface DraftEdit { text: string; base: string; tried: string[]; conflict: boolean }
type Busy = '' | 'apply' | 'discard' | 'undo' | 'link' | 'send' | 'check' | 'delete';

const path = '/mail/drafts', saveMs = 800, listLimit = 200, viewCap = 4, tombstoneCap = 256, triedCap = 8, attempts = 4;
// Answers proving that nothing was sent. Any other failed send may have gone out.
const refused = new Set(['revision_conflict', 'stream_upgrade_required', 'not_found', 'access_denied', 'mail_action_unsupported', 'invalid_params', 'method_not_found', 'auth_expired', 'permission_denied', 'conversation_not_found', 'message_too_long', 'attachment_too_large', 'rate_limited']);
const code = (error: unknown): string => error instanceof ApiError ? String(error.detail.error) : '';
const conflicted = (error: unknown): boolean => code(error) === 'revision_conflict';
function explain(error: unknown): string {
  if (conflicted(error)) return tr("js.extchat.mail_draft_changed");
  if (error instanceof ApiError) return error.message;
  return error instanceof DraftFault ? error.message : tr("js.extchat.mail_draft_offline");
}
class DraftFault extends Error {}

export class DraftEntry {
  readonly id: string; summary: MailDraftSummary; view: MailDraftView | null = null;
  readonly edits = new Map<DraftField, DraftEdit>(); readonly uploads: DraftUpload[] = [];
  busy: Busy = ''; error = ''; gone = false; noticed = false;
  /** Revision of a send whose outcome is not known yet, or 0. */
  sendRevision = 0;
  /** Highest revision announced for this draft. */
  seen = 0; used = 0; touched = 0; queued = 0; work = 0; timer = 0; undoRevision = 0; undoDenied = 0;
  localOpen: boolean | null = null; tail: Promise<unknown> = Promise.resolve(); saving: Promise<void> | null = null; loading: Promise<void> | null = null;
  constructor(summary: MailDraftSummary) { this.id = summary.draft_id; this.summary = summary; }

  get revision(): number { return Math.max(this.view?.revision || 0, this.summary.revision); }
  get open(): boolean { return this.localOpen ?? this.summary.tab_open; }
  get pending(): boolean { return this.view && this.view.revision >= this.summary.revision ? !!this.view.pending_ai : this.summary.has_pending_ai; }
  get conflicts(): DraftField[] { return draftFields.filter(f => this.edits.get(f)?.conflict); }
  get dirty(): boolean { return this.edits.size > 0 || this.uploads.length > 0 || this.work > 0 || this.sendRevision > 0; }
  saved(field: DraftField): string { return this.view ? savedText(this.view, field) : field === 'subject' ? this.summary.subject : ''; }
  text(field: DraftField): string { return this.edits.get(field)?.text ?? this.saved(field); }
  /** The backend applies a suggestion only to the exact revision it was made for. */
  get diffFresh(): boolean { return !!this.view?.pending_ai && !this.edits.size && this.view.pending_ai.base_revision === this.view.revision - 1; }
  get undoable(): boolean {
    const { view } = this; if (!view || this.edits.size || view.pending_ai || this.undoDenied === view.revision) return false;
    return this.undoRevision === view.revision || view.last_edited_by === 'ai' && view.ai_edited;
  }
  get sendable(): boolean {
    if (!this.view || this.gone || this.busy) return false;
    return this.sendRevision > 0 || !this.uploads.length && !this.conflicts.length && recipientFields.some(f => parseRecipients(this.text(f)).length > 0);
  }
}

function savedText(view: MailDraftView, field: DraftField): string { const value = view[field] as string | string[] | null; return Array.isArray(value) ? value.join(', ') : value || ''; }
function summaryOf(view: MailDraftView): MailDraftSummary {
  return { draft_id: view.draft_id, revision: view.revision, origin: view.origin, tab_open: view.tab_open, has_notice_dot: view.has_notice_dot, subject: view.subject, has_pending_ai: !!view.pending_ai, updated_at: view.updated_at };
}
const sameRef = (a: MailDraftAttachment, b: MailDraftAttachment): boolean => a.sha256 === b.sha256 && a.filename === b.filename && a.url === b.url;

/**
 * Drafts of one mail workspace. It holds no DOM and outlives any dock showing
 * it. Requests for one draft run one at a time against its last revision, and
 * text typed since the last save is never replaced by a server answer: when
 * the same field changed on the server too, both versions stay until the user
 * picks one with resolve().
 *
 * dispose() starts the outstanding saves and keeps guarding the page until
 * they settle. Text that cannot be saved by then is lost, so a caller checks
 * hasUnsavedDrafts() first.
 */
export class MailDraftStore {
  readonly plugin: string; readonly workspace: string; readonly entries = new Map<string, DraftEntry>();
  error = ''; loaded = false; creating = 0;
  private readonly api: ChatAPI; private readonly listeners = new Set<DraftListener>(); private readonly tombstones = new Set<string>();
  private listing: Promise<void> | null = null; private again = false; private clock = 0; private release: (() => void) | null = null; private disposed = false;

  constructor(api: ChatAPI, plugin: string, workspace: string) { this.api = api; this.plugin = plugin; this.workspace = workspace; }

  subscribe(listener: DraftListener): () => void { this.listeners.add(listener); return () => { this.listeners.delete(listener); }; }
  get(id: string): DraftEntry | undefined { return this.entries.get(id); }
  /** Whether the draft was deleted or sent, so a late event cannot bring it back. */
  buried(id: string): boolean { return this.tombstones.has(id); }

  /** Only work the server has not acknowledged. A saved draft alone never counts. */
  hasUnsavedDrafts(): boolean { return this.creating > 0 || [...this.entries.values()].some(e => e.dirty); }

  dispose(): void {
    if (this.disposed) return;
    this.flush(); this.disposed = true; this.listeners.clear();
    void this.drain();
  }

  private async drain(): Promise<void> {
    while ([...this.entries.values()].some(e => e.queued)) await Promise.all([...this.entries.values()].map(e => e.tail));
    this.entries.clear(); this.syncGuard();
  }

  /** Saves every draft's typed text now instead of after the typing pause. */
  flush(): void { for (const e of this.entries.values()) this.autosave(e); }

  // ---- Reading ----

  refresh(): Promise<void> {
    if (this.disposed) return Promise.resolve();
    if (this.listing) { this.again = true; return this.listing; }
    this.listing = this.list().finally(() => { this.listing = null; this.emit(); });
    return this.listing;
  }

  private async list(): Promise<void> {
    do {
      this.again = false; const mark = ++this.clock;
      try {
        const { drafts } = await this.api.call<{ drafts: MailDraftSummary[] }>(path + query({ ...this.scope, limit: listLimit }));
        if (this.disposed) return;
        const listed = new Set<string>();
        // Newest first on the wire, so new tabs join the strip oldest first.
        for (const row of [...drafts].reverse()) { if (this.tombstones.has(row.draft_id)) continue; listed.add(row.draft_id); this.summarize(row); }
        if (drafts.length < listLimit) for (const e of [...this.entries.values()]) if (!listed.has(e.id) && e.touched < mark && !e.queued && !e.gone) this.vanish(e);
        this.error = ''; this.loaded = true;
      } catch (error) { this.error = explain(error); return; }
    } while (this.again);
    for (const e of this.entries.values()) { if (!e.queued) this.settle(e); this.autosave(e); }
  }

  private summarize(row: MailDraftSummary): void {
    const e = this.entries.get(row.draft_id);
    if (!e) this.entries.set(row.draft_id, new DraftEntry(row));
    else if (row.revision > e.revision) { e.summary = row; e.noticed = false; e.seen = Math.max(e.seen, row.revision); }
  }

  /** Loads the content. Only recently used drafts keep theirs in memory. */
  load(id: string): Promise<void> {
    const e = this.entries.get(id); if (!e || e.gone || this.disposed) return Promise.resolve();
    e.used = ++this.clock;
    return e.loading ??= this.reload(e).then(() => { this.trim(); }, error => { if (this.entries.has(id)) e.error = e.sendRevision ? tr("js.extchat.mail_send_unknown") : explain(error); }).finally(() => { e.loading = null; this.emit(); });
  }

  private async reload(e: DraftEntry): Promise<void> {
    for (let n = 0; n < attempts; n++) {
      try {
        const { draft } = await this.api.call<{ draft: MailDraftView }>(path + '/' + encodeURIComponent(e.id) + query(this.scope));
        this.absorb(e, draft); if (draft.revision >= e.seen) break;
      } catch (error) { if (code(error) === 'not_found') this.vanish(e); throw error; }
    }
    e.seen = e.revision;
  }

  private trim(): void {
    const held = [...this.entries.values()].filter(e => e.view && !e.dirty && !e.queued).sort((a, b) => b.used - a.used);
    for (const e of held.slice(viewCap)) e.view = null;
  }

  event(kind: string, payload: Record<string, unknown>): void {
    if (this.disposed || !kind.startsWith('mail.draft.')) return;
    if (payload.refetch) { void this.refresh(); return; }
    if (payload.plugin_id && payload.plugin_id !== this.plugin || payload.workspace_ext_id && payload.workspace_ext_id !== this.workspace) return;
    const id = String(payload.draft_id || ''), revision = Number(payload.revision) || 0, e = this.entries.get(id);
    if (!id) return;
    if (kind === 'mail.draft.deleted') { if (e) this.vanish(e); else this.bury(id); this.emit(); return; }
    if (this.tombstones.has(id) || e && revision <= Math.max(e.revision, e.seen)) return;
    if (!e) { void this.refresh(); return; }
    // The answer of a running request may already carry this revision.
    e.seen = revision; if (!e.queued) this.settle(e);
  }

  private settle(e: DraftEntry): void {
    if (this.disposed || e.gone || e.seen <= e.revision && (!e.view || e.view.revision >= e.summary.revision)) return;
    if (e.view) void this.load(e.id); else if (e.seen > e.revision) void this.refresh();
  }

  /** Takes a server version. `sent` holds the texts this answer acknowledges. */
  private absorb(e: DraftEntry, view: MailDraftView, sent?: ReadonlyMap<DraftField, string>): void {
    if (this.entries.get(e.id) !== e || e.view && view.revision < e.view.revision) return;
    e.view = view; e.touched = ++this.clock;
    if (view.revision >= e.summary.revision) e.summary = summaryOf(view);
    for (const [field, edit] of e.edits) {
      const server = savedText(view, field), mine = sent?.get(field);
      if (mine === undefined ? sameField(field, server, edit.text) : mine === edit.text) { e.edits.delete(field); continue; }
      if (mine !== undefined) edit.tried = [];
      if (mine !== undefined || sameField(field, server, edit.base) || edit.tried.some(text => sameField(field, server, text))) { edit.base = server; edit.conflict = false; }
      else edit.conflict = true;
    }
  }

  private bury(id: string): void { this.tombstones.add(id); if (this.tombstones.size > tombstoneCap) for (const oldest of this.tombstones) { this.tombstones.delete(oldest); break; } }

  private drop(e: DraftEntry): void { clearTimeout(e.timer); this.bury(e.id); if (this.entries.get(e.id) === e) this.entries.delete(e.id); }

  /** The server no longer has this draft. Unsaved work on it stays visible.
   *
   * While a send outcome is uncertain the disappearance proves nothing on
   * its own: the draft may have been settled by that send, or deleted
   * elsewhere. It must never trigger another send — the entry, its lock and
   * the leave guard stay until a human checks (checkSend) or unlocks.
   */
  private vanish(e: DraftEntry): void {
    if (this.entries.get(e.id) !== e || e.gone) return;
    // Its own answer settles a running send.
    if (e.busy === 'send') { this.bury(e.id); return; }
    if (e.sendRevision) {
      clearTimeout(e.timer); e.timer = 0;
      if (!e.busy) e.error = tr("js.extchat.mail_send_unknown");
      return;
    }
    this.bury(e.id);
    if ((e.edits.size || e.uploads.length) && e.busy !== 'delete') { e.gone = true; clearTimeout(e.timer); } else this.drop(e);
  }

  // ---- Typing and saving ----

  edit(id: string, field: DraftField, text: string): void {
    const e = this.entries.get(id); if (!e?.view || this.disposed) return;
    const edit = e.edits.get(field);
    if (!edit) { if (text === e.saved(field)) return; e.edits.set(field, { text, base: e.saved(field), tried: [], conflict: false }); }
    else if (text === edit.base && !edit.tried.length && !edit.conflict) e.edits.delete(field);
    else edit.text = text;
    clearTimeout(e.timer); e.timer = 0;
    if (e.edits.size && !e.gone) e.timer = window.setTimeout(() => { e.timer = 0; this.autosave(e); }, saveMs);
    this.emit();
  }

  private autosave(e: DraftEntry): void {
    clearTimeout(e.timer); e.timer = 0;
    if (this.disposed || this.entries.get(e.id) !== e || e.saving || e.gone || e.sendRevision || ![...e.edits.values()].some(edit => !edit.conflict)) return;
    e.saving = this.run(e, true, () => { e.saving = null; return this.push(e); });
    e.saving.catch(() => { /* push() keeps the text and records the error. */ }); this.emit();
  }

  save(id: string): void { const e = this.entries.get(id); if (e) this.autosave(e); }

  /** Settles a field changed on both sides: keep the typed text, or take the server's. */
  resolve(id: string, keepMine: boolean): void {
    const e = this.entries.get(id); if (!e) return;
    for (const field of e.conflicts) {
      const edit = e.edits.get(field)!;
      if (keepMine) { edit.base = e.saved(field); edit.tried = []; edit.conflict = false; } else e.edits.delete(field);
    }
    e.error = ''; this.autosave(e); this.emit();
  }

  private async push(e: DraftEntry): Promise<void> {
    for (let n = 0; ; n++) {
      if (e.gone || this.entries.get(e.id) !== e) return;
      const sent = new Map<DraftField, string>(), patch: Record<string, unknown> = {};
      for (const [field, edit] of e.edits) if (!edit.conflict) { sent.set(field, edit.text); patch[field] = wireValue(field, edit.text); }
      if (!sent.size) return;
      for (const [field, text] of sent) { const edit = e.edits.get(field)!; edit.tried = [...edit.tried, text].slice(-triedCap); }
      try {
        const { draft } = await this.api.call<{ draft: MailDraftView }>(path + '/' + encodeURIComponent(e.id), 'PATCH', { ...this.scope, expected_revision: e.view!.revision, ...patch });
        e.error = ''; this.absorb(e, draft, sent); return;
      } catch (error) {
        // A refused save changed nothing. One without an answer may have been stored.
        if (error instanceof ApiError) for (const field of sent.keys()) e.edits.get(field)?.tried.pop();
        if (code(error) === 'not_found') this.vanish(e);
        try { if (!conflicted(error) || n >= attempts - 1) throw error; await this.reload(e); }
        catch (failure) { e.error = explain(failure); throw failure; }
      }
    }
  }

  // ---- Queue ----

  private get scope(): { plugin_id: string; workspace_id: string } { return { plugin_id: this.plugin, workspace_id: this.workspace }; }

  private run<T>(e: DraftEntry, guarded: boolean, op: () => Promise<T>): Promise<T> {
    e.queued++; if (guarded) e.work++;
    const result = e.tail.then(async () => {
      try { return await op(); }
      finally { e.queued--; if (guarded) e.work--; if (!e.queued && this.entries.get(e.id) === e) this.settle(e); this.emit(); }
    });
    e.tail = result.catch(() => { /* Reported by the caller. */ }); return result;
  }

  private async perform(id: string, busy: Busy, op: (e: DraftEntry) => Promise<void>): Promise<boolean> {
    const e = this.entries.get(id); if (!e || e.gone || e.busy || this.disposed) return false;
    clearTimeout(e.timer); e.timer = 0; e.busy = busy; e.error = '';
    const result = this.run(e, busy !== 'link', async () => { try { await op(e); return true; } catch (error) { e.error = explain(error); return false; } finally { e.busy = ''; } });
    this.emit(); const done = await result;
    // A deletion reported while the send was still running counts once the send is settled.
    if (this.buried(id) && !e.sendRevision && !e.gone) { this.vanish(e); this.emit(); }
    this.autosave(e); return done;
  }

  /** `blind` changes do not depend on the content, so they retry on any newer revision. */
  private async act(e: DraftEntry, action: string, extra: Record<string, unknown>, blind: boolean): Promise<void> {
    let revision = blind ? e.revision : e.view?.revision ?? e.revision;
    for (let n = 0; ; n++) {
      try {
        const { draft } = await this.api.call<{ draft: MailDraftView }>(path + '/' + encodeURIComponent(e.id) + '/' + action, 'POST', { ...this.scope, expected_revision: revision, ...extra });
        this.absorb(e, draft); this.trim(); return;
      } catch (error) {
        const current = error instanceof ApiError ? Number(error.detail.current_revision) || 0 : 0;
        if (blind && conflicted(error) && current > 0 && n < attempts - 1) { revision = current; continue; }
        if (code(error) === 'not_found') this.vanish(e); else e.seen = Math.max(e.seen, e.revision + 1);
        throw error;
      }
    }
  }

  // ---- Actions ----

  async create(seed: MailDraftSeed): Promise<string> {
    if (this.disposed) throw new DraftFault(tr("js.extchat.mail_draft_offline"));
    this.creating++; this.emit();
    try {
      const { draft } = await this.api.call<{ draft: MailDraftView }>(path, 'POST', { ...this.scope, ...seed, tab_open: true });
      let e = this.entries.get(draft.draft_id); if (!e) { e = new DraftEntry(summaryOf(draft)); this.entries.set(e.id, e); }
      e.used = ++this.clock; this.absorb(e, draft); this.trim(); return e.id;
    } catch (error) { throw new DraftFault(explain(error)); }
    finally { this.creating--; this.emit(); }
  }

  /** Saves the kept text of a draft deleted elsewhere as a new draft. Its attachments went with it. */
  async recreate(id: string): Promise<string> {
    const e = this.entries.get(id); if (!e?.gone || !e.view || e.busy) return '';
    const { source_conversation_ext_id, reply_thread_id, in_reply_to } = e.view; e.busy = 'link'; e.error = '';
    try {
      const created = await this.create({ source_conversation_ext_id, reply_thread_id, in_reply_to, to: parseRecipients(e.text('to')), cc: parseRecipients(e.text('cc')), bcc: parseRecipients(e.text('bcc')), subject: e.text('subject'), body: e.text('body') });
      this.drop(e); return created;
    } catch (error) { e.error = explain(error); return ''; }
    finally { e.busy = ''; this.emit(); }
  }

  async setOpen(id: string, open: boolean): Promise<void> {
    const e = this.entries.get(id); if (!e) return;
    if (e.gone) { if (!open) { this.drop(e); this.emit(); } return; }
    this.autosave(e); const settled = e.open === open;
    if (settled && !(open && e.summary.has_notice_dot && !e.undoable) || e.pending) {
      // Any change makes a waiting suggestion unusable, so its tab state stays on this page.
      if (!settled) { e.localOpen = open; this.emit(); }
      return;
    }
    e.localOpen = open; this.emit();
    try { await this.run(e, false, () => this.act(e, 'tab', { tab_open: open }, true)); } catch (error) { e.error = explain(error); }
    if (e.localOpen === open) e.localOpen = null;
    this.emit();
  }

  activate(id: string): void {
    const e = this.entries.get(id); if (!e || e.gone) return;
    e.noticed = true; if (!e.view || e.view.revision < e.summary.revision) void this.load(id); else e.used = ++this.clock;
    void this.setOpen(id, true);
  }

  link(id: string, session: string): Promise<boolean> { return this.perform(id, 'link', async e => { await this.push(e); await this.act(e, 'link', { session_key: session }, true); }); }
  unlink(id: string): Promise<boolean> { return this.perform(id, 'link', e => this.act(e, 'unlink', {}, true)); }

  /** Makes the typed text visible to the linked session. */
  persist(id: string): Promise<boolean> { return this.perform(id, 'link', async e => { await this.push(e); if (e.edits.size) throw new DraftFault(tr("js.extchat.mail_draft_conflict")); }); }

  apply(id: string): Promise<boolean> {
    const shown = this.entries.get(id)?.view?.pending_ai?.base_revision;
    return this.perform(id, 'apply', async e => {
      await this.push(e);
      if (!e.diffFresh || e.view?.pending_ai?.base_revision !== shown) throw new DraftFault(tr("js.extchat.mail_diff_stale"));
      await this.act(e, 'apply-diff', {}, false); e.undoRevision = e.view?.revision || 0;
    });
  }

  discard(id: string): Promise<boolean> {
    const shown = this.entries.get(id)?.view?.pending_ai?.base_revision;
    return this.perform(id, 'discard', async e => {
      for (let n = 0; e.view?.pending_ai?.base_revision === shown; n++) {
        try { await this.act(e, 'discard-diff', {}, false); return; }
        catch (error) { if (!conflicted(error) || n >= attempts - 1) throw error; await this.reload(e); }
      }
    });
  }

  undo(id: string): Promise<boolean> {
    return this.perform(id, 'undo', async e => {
      if (!e.undoable) throw new DraftFault(tr("js.extchat.mail_draft_changed"));
      const revision = e.view!.revision;
      try { await this.act(e, 'undo', {}, false); } catch (error) { if (error instanceof ApiError) e.undoDenied = revision; throw error; }
    });
  }

  async remove(id: string): Promise<boolean> {
    const e = this.entries.get(id); if (!e) return false;
    if (e.gone) { this.drop(e); this.emit(); return true; }
    const revision = e.view?.revision || e.summary.revision;
    return this.perform(id, 'delete', async () => {
      // An own save that was still running when the user confirmed is not a surprise.
      const expected = e.view && e.view.revision > revision && e.view.last_edited_by === 'human' ? e.view.revision : revision;
      try { await this.api.call(path + '/' + encodeURIComponent(id) + query({ ...this.scope, expected_revision: expected }), 'DELETE'); }
      catch (error) {
        if (code(error) !== 'not_found') { await this.reload(e).catch(() => { /* A missing draft is dropped by reload(). */ }); if (this.entries.get(id) === e) throw error; }
      }
      this.drop(e);
    });
  }

  /**
   * Sends exactly the content shown when the user asked. After an unclear
   * outcome the draft stays locked at that revision. Only a new explicit
   * press of the Send button may ask again (the server answers a repeated
   * revision with the first result instead of a second mail); no event,
   * disappearance, refresh or check ever replays it automatically.
   */
  send(id: string): Promise<boolean> {
    const asked = this.entries.get(id); if (!asked || !asked.sendable) return Promise.resolve(false);
    const content = (e: DraftEntry): string => JSON.stringify([draftFields.map(f => wireValue(f, e.text(f))), e.view?.attachments]), shown = content(asked);
    return this.perform(id, 'send', async e => {
      if (!e.sendRevision) {
        await this.push(e);
        if (!e.view || e.gone || e.edits.size || e.uploads.length || content(e) !== shown) throw new DraftFault(tr("js.extchat.mail_send_changed"));
        e.sendRevision = e.view.revision;
      }
      try { await this.api.call(path + '/' + encodeURIComponent(id) + '/send', 'POST', { ...this.scope, expected_revision: e.sendRevision }); }
      catch (error) {
        if (!refused.has(code(error))) throw new DraftFault(tr("js.extchat.mail_send_unknown"));
        e.sendRevision = 0;
        if (code(error) === 'not_found') { this.bury(id); e.gone = true; throw new DraftFault(tr("js.extchat.mail_send_missing")); }
        if (!conflicted(error)) throw error;
        await this.reload(e).catch(() => { /* The conflict below matters more. */ });
        throw new DraftFault(tr("js.extchat.mail_send_conflict"));
      }
      e.sendRevision = 0; e.edits.clear(); this.drop(e); for (const listener of [...this.listeners]) listener.sent?.();
    });
  }

  /**
   * Human-requested outcome check for an unclear send. Read-only: this never
   * POSTs /send. A draft still present on the server proves the locked
   * revision was not sent, so the lock lifts and the user may edit and press
   * Send again explicitly. A missing draft proves nothing by itself (a sent
   * draft is settled and deleted server-side), so the lock, the uncertainty
   * message and the leave guard stay until the user verifies Sent and
   * unlocks — never offering to recreate a possibly sent mail.
   */
  async checkSend(id: string): Promise<boolean> {
    const asked = this.entries.get(id); if (!asked?.sendRevision || asked.gone || asked.busy || this.disposed) return false;
    return this.perform(id, 'check', async e => {
      try {
        const { draft } = await this.api.call<{ draft: MailDraftView }>(path + '/' + encodeURIComponent(e.id) + query(this.scope));
        this.tombstones.delete(e.id); this.absorb(e, draft);
        e.sendRevision = 0;
        e.error = tr("js.extchat.mail_send_not_sent");
      } catch { e.error = tr("js.extchat.mail_send_unknown"); }
    });
  }

  /**
   * Human resolution of an unclear outcome, after verifying Sent (or its
   * absence) themselves: gives up the lock and allows editing again. A draft
   * that is durably gone then settles away through load(); one still present
   * simply becomes editable.
   */
  unlock(id: string): void { const e = this.entries.get(id); if (!e || e.busy) return; e.sendRevision = 0; e.error = ''; void this.load(id); this.emit(); }

  // ---- Attachments ----

  upload(id: string, files: readonly File[]): void {
    const e = this.entries.get(id); if (!e || e.gone || e.sendRevision || this.disposed) return;
    for (const file of files) { const item: DraftUpload = { key: ++this.clock, file, state: 'waiting', error: '', before: 0, lost: false, run: null }; e.uploads.push(item); this.transfer(e, item); }
    this.emit();
  }

  retryUpload(id: string, key: number): void {
    const e = this.entries.get(id), item = e?.uploads.find(u => u.key === key); if (!e || e.gone || item?.state !== 'failed') return;
    item.state = 'waiting'; item.error = ''; this.transfer(e, item); this.emit();
  }

  dropUpload(id: string, key: number): void {
    const e = this.entries.get(id), index = e ? e.uploads.findIndex(u => u.key === key) : -1; if (!e || index < 0) return;
    const [item] = e.uploads.splice(index, 1); item!.run?.abort(); this.emit();
  }

  private transfer(e: DraftEntry, item: DraftUpload): void {
    void this.run(e, true, async () => {
      if (!e.uploads.includes(item)) return;
      item.state = 'uploading'; const run = item.run = new AbortController(); this.emit();
      try { await this.push(e); await this.sendFile(e, item, run.signal); const at = e.uploads.indexOf(item); if (at >= 0) e.uploads.splice(at, 1); }
      catch (error) { item.state = 'failed'; item.error = explain(error); if (item.lost) e.seen = Math.max(e.seen, e.revision + 1); }
      finally { item.run = null; }
    });
  }

  private async sendFile(e: DraftEntry, item: DraftUpload, signal: AbortSignal): Promise<void> {
    const name = item.file.name.replace(/[\r\n]+/g, ' ') || 'attachment', { request } = this.api;
    const count = (): number => (e.view?.attachments || []).filter(a => a.filename === name && a.size_bytes === item.file.size).length;
    // A lost answer may still have stored the file.
    if (!e.view || item.lost) { await this.reload(e); if (item.lost && count() > item.before) return; }
    for (let n = 0; ; n++) {
      item.before = count(); item.lost = true;
      const response = await request('/api/ext/chat' + path + '/' + encodeURIComponent(e.id) + '/attachments' + query({ ...this.scope, expected_revision: e.view!.revision, filename: name }), { method: 'POST', credentials: 'same-origin', cache: 'no-store', headers: { 'Content-Type': item.file.type || 'application/octet-stream' }, body: item.file, signal });
      const answer = await response.json() as Record<string, unknown>;
      if (response.ok) { item.lost = false; this.absorb(e, answer.draft as MailDraftView); return; }
      const error = new ApiError(answer); item.lost = false;
      if (code(error) === 'not_found') this.vanish(e);
      if (!conflicted(error) || n >= attempts - 1) throw error;
      await this.reload(e);
    }
  }

  removeAttachment(id: string, ref: MailDraftAttachment): void {
    const e = this.entries.get(id); if (!e || e.gone || e.busy || e.sendRevision) return;
    void this.run(e, true, async () => {
      try {
        await this.push(e);
        for (let n = 0; ; n++) {
          const all = e.view?.attachments || [], at = all.findIndex(a => sameRef(a, ref)); if (at < 0) return;
          try {
            const { draft } = await this.api.call<{ draft: MailDraftView }>(path + '/' + encodeURIComponent(id), 'PATCH', { ...this.scope, expected_revision: e.view!.revision, attachments: all.filter((_, i) => i !== at) });
            this.absorb(e, draft); return;
          } catch (error) { if (code(error) === 'not_found') this.vanish(e); if (!conflicted(error) || n >= attempts - 1) throw error; await this.reload(e); }
        }
      } catch (error) { e.error = explain(error); }
    });
    this.emit();
  }

  // ---- Notification ----

  private emit(): void { this.syncGuard(); for (const listener of [...this.listeners]) listener.change(); }

  private syncGuard(): void {
    const dirty = this.hasUnsavedDrafts();
    if (dirty && !this.release) this.release = registerDraftGuard(window, () => this.hasUnsavedDrafts());
    else if (!dirty && this.release) { this.release(); this.release = null; }
  }
}
