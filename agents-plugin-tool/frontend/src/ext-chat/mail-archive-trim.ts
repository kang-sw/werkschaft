import { ApiError, button, el, field, holdButton, query, tr } from './api.ts';
import type { ChatAPI } from './api.ts';

interface Backfill { folder_ext_id: string; status: string; fetched_count: number; last_error?: string }
interface Stats { db_path: string; db_size_bytes: number; total_messages: number; deleted_on_server_count: number; blob_count: number; total_blob_bytes: number }
interface Folder { folder_ext_id: string; name: string; sync_backfill: boolean }
interface TrimResult { matched_messages: number; deleted_messages: number; freed_blobs: number; freed_bytes: number; db_size_bytes: number }
export interface TrimRequest { plugin_id: string; workspace_ext_id: string; before_ts?: string; folder_ext_ids?: string[]; deleted_on_server_only?: true; attachments_over_bytes?: number }
export interface TrimSelectors { before: string; folders: readonly string[]; deletedOnly: boolean; attachmentsOnly: boolean; attachmentMB: string }

const archivePath = '/mail/archive', pollMs = 3000;

/**
 * Explicit trim request, or null when nothing valid is selected. An invalid
 * date or attachment size is refused, never dropped: dropping it would widen
 * the selection or turn an attachment trim into message deletion.
 */
export function trimRequest(plugin: string, workspace: string, s: TrimSelectors): TrimRequest | null {
  const request: TrimRequest = { plugin_id: plugin, workspace_ext_id: workspace };
  if (!plugin.trim() || !workspace.trim()) return null;
  if (s.before) {
    const parts = /^(\d{4})-(\d{2})-(\d{2})$/.exec(s.before); if (!parts) return null;
    const [year, month, day] = [Number(parts[1]), Number(parts[2]), Number(parts[3])], date = new Date(year, month - 1, day);
    if (date.getFullYear() !== year || date.getMonth() !== month - 1 || date.getDate() !== day) return null;
    request.before_ts = date.toISOString();
  }
  if (s.folders.length) request.folder_ext_ids = [...s.folders];
  if (s.deletedOnly) request.deleted_on_server_only = true;
  if (s.attachmentsOnly) {
    const bytes = Math.round(Number(s.attachmentMB) * 1048576);
    if (!Number.isSafeInteger(bytes) || bytes < 1) return null;
    request.attachments_over_bytes = bytes;
  }
  return Object.keys(request).length > 2 ? request : null;
}

export function byteText(bytes: number): string {
  const units = ['B', 'KB', 'MB', 'GB', 'TB']; let n = bytes, unit = 0;
  while (n >= 1024 && unit < units.length - 1) { n /= 1024; unit++; }
  return n.toLocaleString(undefined, { maximumFractionDigits: unit ? 1 : 0 }) + ' ' + units[unit];
}
const count = (n: number): string => n.toLocaleString();
const message = (e: unknown): string => e instanceof ApiError ? String(e.detail.reason || e.message) : e instanceof Error ? e.message : String(e);
const setText = (node: HTMLElement, text: string): void => { if (node.textContent !== text) node.textContent = text; };

/**
 * Backfill progress strip and the local archive dialog. It starts inactive.
 * CSS hooks: .em-archive, .em-backfill[data-state], .em-backfill-bar,
 * .em-backfill-text, .em-backfill-toggle, .em-archive-dialog, .em-archive-stats,
 * .em-archive-path, .em-archive-note, .em-trim-form, .em-trim-folders,
 * .em-trim-result, .em-trim-actions.
 */
export class MailArchiveTrim {
  readonly host = el('div', 'em-archive');
  private readonly strip = el('div', 'em-backfill'); private readonly text = el('span', 'em-backfill-text'); private readonly toggle: HTMLButtonElement;
  private readonly api: ChatAPI; private readonly plugin: string; private readonly workspace: string; private readonly onTrim: () => void;
  private folder = ''; private active = false; private disposed = false; private trimming = false; private acting = false;
  private backfill: Backfill | null = null; private poll: AbortController | null = null; private timer = 0;
  private dialog: { node: HTMLDialogElement; run: AbortController; backfill(): void } | null = null;
  private readonly wake = (): void => { if (document.hidden) this.pausePolling(); else void this.refresh(); };

  constructor(api: ChatAPI, plugin: string, workspace: string, onTrim: () => void) {
    this.api = api; this.plugin = plugin; this.workspace = workspace; this.onTrim = onTrim;
    this.toggle = button('', () => { void this.control(this.backfill?.status === 'running' ? 'pause' : 'resume'); }, 'ec-button em-backfill-toggle');
    this.strip.append(el('span', 'em-backfill-bar'), this.text, this.toggle); this.strip.hidden = true; this.host.append(this.strip);
  }

  setFolder(id: string): void {
    if (this.disposed || id === this.folder) return;
    this.pausePolling(); this.folder = id; this.acting = false; this.show(null); void this.refresh();
  }

  setActive(active: boolean): void {
    if (this.disposed || active === this.active) return;
    this.active = active;
    if (active) { document.addEventListener('visibilitychange', this.wake); void this.refresh(); }
    else { document.removeEventListener('visibilitychange', this.wake); this.pausePolling(); this.close(); }
  }

  dispose(): void { if (this.disposed) return; this.setActive(false); this.disposed = true; this.host.replaceChildren(); this.host.remove(); }

  private pausePolling(): void { clearTimeout(this.timer); this.timer = 0; this.poll?.abort(); this.poll = null; }

  private async refresh(): Promise<void> {
    if (!this.active || !this.folder || document.hidden || this.poll || this.acting) return;
    clearTimeout(this.timer); this.timer = 0;
    const poll = this.poll = new AbortController(); let state: Backfill | null = null;
    try { state = await this.api.call<Backfill>(archivePath + '/backfill' + query({ plugin_id: this.plugin, workspace_ext_id: this.workspace, folder_ext_id: this.folder }), 'GET', undefined, poll.signal); }
    // An answered error means there is nothing to show; a failed request keeps the last state.
    catch (e) { if (!(e instanceof ApiError)) state = this.backfill; }
    if (this.poll !== poll) return;
    this.poll = null; this.show(state); this.schedule();
  }

  // Only a running backfill is polled; every other state changes by user action.
  private schedule(): void { if (this.active && !document.hidden && this.backfill?.status === 'running') this.timer = window.setTimeout(() => { void this.refresh(); }, pollMs); }

  private async control(action: 'start' | 'pause' | 'resume'): Promise<void> {
    const { folder } = this; if (!this.active || !folder || this.acting) return;
    this.pausePolling(); this.acting = true; this.show(this.backfill); let error = '';
    try { this.backfill = await this.api.call<Backfill>(archivePath + '/backfill/' + action, 'POST', { plugin_id: this.plugin, workspace_ext_id: this.workspace, folder_ext_id: folder }); }
    catch (e) { error = message(e); }
    if (this.disposed || folder !== this.folder) return;
    this.acting = false; this.show(this.backfill);
    if (!error) { this.schedule(); return; }
    await this.refresh(); if (folder === this.folder && !this.strip.hidden) this.toggle.title = error;
  }

  private show(state: Backfill | null): void {
    this.backfill = state; const status = state?.status || '', visible = status === 'running' || status === 'paused' || status === 'error';
    this.strip.hidden = !visible; this.strip.dataset.state = status; this.toggle.disabled = this.acting;
    if (state && visible) {
      const saved = count(state.fetched_count);
      setText(this.text, status === 'running' ? tr("js.extchat.mail_backfill_running", saved) : status === 'paused' ? tr("js.extchat.mail_backfill_paused", saved) : tr("js.extchat.mail_backfill_error", saved));
      this.text.title = state.last_error || ''; this.toggle.title = '';
      setText(this.toggle, status === 'running' ? tr("js.extchat.mail_backfill_pause") : status === 'paused' ? tr("js.extchat.mail_backfill_resume") : tr("js.extchat.retry"));
    }
    this.dialog?.backfill();
  }

  private close(): void { const { dialog } = this; if (!dialog) return; this.dialog = null; dialog.run.abort(); dialog.node.close(); dialog.node.remove(); }

  open(): void {
    if (this.disposed || !this.active || this.dialog) return;
    const node = el('dialog', 'ec-dialog em-archive-dialog'), run = new AbortController(), title = el('h3', '', tr("js.extchat.mail_archive"));
    const stats = el('dl', 'em-archive-stats'), error = el('div', 'ec-error'), form = el('fieldset', 'em-trim-form'), folders = el('div', 'em-trim-folders'), result = el('p', 'em-trim-result');
    const before = el('input'), deleted = el('input'), attachments = el('input'), size = el('input'), boxes = new Map<string, HTMLInputElement>();
    before.type = 'date'; deleted.type = attachments.type = 'checkbox'; size.type = 'number'; size.min = '0.1'; size.step = 'any'; size.value = '10'; size.disabled = true;
    error.setAttribute('role', 'alert'); result.setAttribute('role', 'status'); node.setAttribute('aria-label', title.textContent || ''); form.disabled = true;
    let previewed: { key: string; request: TrimRequest; matched: number } | null = null, previewRun: AbortController | null = null, known: Folder[] = [], ready = false;
    const live = (): boolean => this.dialog?.node === node;
    const selected = (): TrimRequest | null => trimRequest(this.plugin, this.workspace, { before: before.validity?.badInput ? 'invalid' : before.value, folders: [...boxes].filter(([, box]) => box.checked).map(([id]) => id), deletedOnly: deleted.checked, attachmentsOnly: attachments.checked, attachmentMB: size.value });
    const sync = (): void => {
      const locked = !ready || this.trimming; form.disabled = locked; size.disabled = !attachments.checked; preview.disabled = locked || !!previewRun || !selected();
      trim.disabled = locked || !previewed?.matched || JSON.stringify(selected()) !== previewed.key;
    };
    const changed = (): void => { previewRun?.abort(); previewRun = null; previewed = null; setText(result, ''); setText(error, ''); sync(); };
    const loadStats = async (): Promise<void> => {
      try {
        const s = await this.api.call<Stats>(archivePath + '/stats', 'GET', undefined, run.signal); if (!live()) return;
        const path = el('code', 'em-archive-path', s.db_path); path.title = s.db_path;
        const row = (label: string, value: string | HTMLElement): void => { const dd = el('dd'); dd.append(value); stats.append(el('dt', '', label), dd); };
        stats.replaceChildren(); row(tr("js.extchat.mail_archive_path"), path); row(tr("js.extchat.mail_archive_size"), byteText(s.db_size_bytes));
        row(tr("js.extchat.messages"), tr("js.extchat.mail_archive_messages", count(s.total_messages), count(s.deleted_on_server_count)));
        row(tr("js.extchat.mail_archive_attachments"), tr("js.extchat.mail_archive_files", count(s.blob_count), byteText(s.total_blob_bytes))); ready = true;
      } catch (e) { if (!live()) return; ready = false; setText(error, message(e)); }
      sync();
    };
    const loadFolders = async (): Promise<void> => {
      try {
        const answer = await this.api.call<{ folders: Folder[] }>('/mail/folders' + query({ plugin_id: this.plugin, workspace_id: this.workspace }), 'GET', undefined, run.signal); if (!live()) return;
        known = answer.folders;
        for (const folder of known) { const box = el('input'), label = el('label', 'em-trim-folder'); box.type = 'checkbox'; label.append(box, el('span', '', folder.name)); boxes.set(folder.folder_ext_id, box); folders.append(label); }
        backfill();
      } catch (e) { if (live()) setText(error, message(e)); }
    };
    const runPreview = async (): Promise<void> => {
      const request = selected(); if (!request || previewRun || this.trimming) return;
      changed(); const current = previewRun = new AbortController(); sync();
      try {
        const r = await this.api.call<TrimResult>(archivePath + '/trim', 'POST', { ...request, dry_run: true }, current.signal); if (!live() || previewRun !== current) return;
        previewed = { key: JSON.stringify(request), request, matched: r.matched_messages };
        setText(result, !r.matched_messages ? tr("js.extchat.mail_trim_none") : request.attachments_over_bytes ? tr("js.extchat.mail_trim_preview_attachments", count(r.matched_messages), byteText(r.freed_bytes)) : tr("js.extchat.mail_trim_preview_messages", count(r.matched_messages), byteText(r.freed_bytes)));
      } catch (e) { if (live() && previewRun === current) setText(error, message(e)); }
      if (previewRun === current) { previewRun = null; sync(); }
    };
    // Runs exactly the previewed request, and is not cancelled by closing the dialog.
    const runTrim = async (): Promise<void> => {
      if (this.trimming || !live() || !previewed?.matched || JSON.stringify(selected()) !== previewed.key) return;
      const { request } = previewed; previewed = null; this.trimming = true; setText(error, ''); setText(result, tr("js.extchat.mail_trim_running")); sync();
      let done: TrimResult | null = null, failure: unknown;
      try { done = await this.api.call<TrimResult>(archivePath + '/trim', 'POST', { ...request, dry_run: false }); } catch (e) { failure = e; }
      this.trimming = false; if (this.disposed) return;
      if (live()) {
        setText(result, done ? tr("js.extchat.mail_trim_done", count(done.matched_messages), byteText(done.freed_bytes)) : ''); if (!done) setText(error, message(failure));
        sync(); void loadStats();
      } else this.dialog?.backfill();
      // A lost answer may still have trimmed, so the list refreshes unless the daemon refused.
      if (done || !(failure instanceof ApiError)) this.onTrim();
    };
    const preview = button(tr("js.extchat.mail_trim_preview"), () => { void runPreview(); }, 'ec-button em-trim-preview'), trim = holdButton(tr("js.extchat.mail_trim_run"), () => { void runTrim(); });
    const start = button(tr("js.extchat.mail_backfill_start"), () => { void this.control('start'); }, 'ec-button em-backfill-start');
    const backfill = (): void => {
      const status = this.backfill?.status || 'idle';
      start.hidden = status !== 'idle' || !known.some(f => f.folder_ext_id === this.folder && f.sync_backfill); start.disabled = this.acting; sync();
    };
    const legend = el('legend', '', tr("js.extchat.mail_trim")), folderField = el('div', 'em-trim-folder-field'), actions = el('div', 'em-trim-actions');
    folderField.setAttribute('role', 'group'); folderField.setAttribute('aria-label', tr("js.extchat.mail_trim_folders")); folderField.append(el('span', '', tr("js.extchat.mail_trim_folders")), folders);
    form.append(legend, el('p', 'em-archive-note', tr("js.extchat.mail_trim_note")), field(tr("js.extchat.mail_trim_before"), before), folderField, field(tr("js.extchat.mail_trim_deleted_only"), deleted), field(tr("js.extchat.mail_trim_attachments_only"), attachments), field(tr("js.extchat.mail_trim_attachment_size"), size));
    form.oninput = changed;
    actions.append(preview, trim, button(tr("js.extchat.close"), () => this.close()));
    node.append(title, stats, el('p', 'em-archive-note', tr("js.extchat.mail_archive_path_note", 'dashboard.ext_mail_archive_db_path')), start, form, result, error, actions);
    node.onclose = () => { if (live()) this.close(); };
    run.signal.addEventListener('abort', () => previewRun?.abort(), { once: true });
    this.dialog = { node, run, backfill }; this.host.append(node); backfill(); node.showModal();
    void loadStats(); void loadFolders();
  }
}
