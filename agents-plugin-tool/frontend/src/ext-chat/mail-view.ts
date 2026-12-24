import type { PersonField } from './mail-person-menu.ts';
import { button, el, tr } from './api.ts';
import type { ChatAPI } from './api.ts';
import { coveringDetailOpen } from './detail-panel.ts';
import { MailArchiveTrim } from './mail-archive-trim.ts';
import { MailDraftDock } from './mail-draft-dock.ts';
import type { ComposeMode } from './mail-draft-dock.ts';
import type { MailDraftStore } from './mail-draft-store.ts';
import { FolderSidebar } from './mail-folders.ts';
import type { FolderHost } from './mail-folders.ts';
import { setData, setText, show } from './mail-list-dom.ts';
import { breakpoint, copyMailState, defaultOpen, effectiveLayout, filtered, forwardSeed, localCopy, MailListing, newMailState, noFilters, replySeed, rowDensity } from './mail-list-model.ts';
import type { Breakpoint, MailAction, MailFilters, MailFolder, MailLayout, MailMessage, MailSort, MailSource, MailState, MailSummary } from './mail-list-model.ts';
import { MailToolbar } from './mail-list-toolbar.ts';
import type { ToolbarHost } from './mail-list-toolbar.ts';
import { ListPane } from './mail-list.ts';
import type { ListHost } from './mail-list.ts';
import { mailRailState } from './mail-rail-shortcuts.ts';
import type { MailRailHost, MailRailState } from './mail-rail-shortcuts.ts';
import { ReaderPane } from './mail-reader.ts';
import type { MessageCard, ReaderPaneHost, ReplyKind } from './mail-reader.ts';
import { detailOccludes } from './state.ts';
import type { RenderContext } from './wsext-render.ts';

export interface MailViewOptions { api: ChatAPI; plugin: string; workspace: string; ctx: RenderContext; store: MailDraftStore; canSend: boolean; state?: MailState;
  onSearchAll?(text: string): void;
  /** What `rail` says really changed. Redrawing the same thing reports nothing. */
  onRail?(): void;
  /** Every finished read of the folders or the rows: why it failed, or null. Dismissing the notice or closing the view reports nothing. */
  onSync?(source: MailSource, error: string | null): void }
const readDelay = 120, nearMargin = '600px 0px';

/**
 * Mail tab: folders, thread list, reader and draft dock. It starts inactive
 * and does nothing until setActive(true). capture() is all a later view needs
 * to look the same; drafts live in the store the controller owns.
 *
 * CSS hooks: .em-shell[data-bp][data-row-density] holds .em-mail-sidebar,
 * .em-mail-main > .em-mail-workspace[data-layout] and .em-draft-area.
 */
export class MailView implements ListHost, ReaderPaneHost, FolderHost, ToolbarHost, MailRailHost {
  readonly host = el('div', 'em-shell'); readonly options: MailViewOptions; readonly listing: MailListing; readonly dock: MailDraftDock; readonly selected = new Set<string>(); suspended = true; disposed = false; busy = false;
  readonly plugin: string; readonly workspace: string; readonly ctx: RenderContext; readonly canCompose: boolean;
  readonly toolbar: MailToolbar; readonly sidebar: FolderSidebar; readonly list: ListPane; readonly reader: ReaderPane; readonly archive: MailArchiveTrim;
  private readonly workspaceHost = el('div', 'em-mail-workspace'); private readonly notice = el('div', 'em-mail-notice'); private readonly noticeText = el('span'); private noticeFor = '';
  private at: Breakpoint = 'wide'; private density: Breakpoint = 'wide'; private size: ResizeObserver | null = null; private refreshing = 0; private again = false; private turn = 0; private pending: { list: number; reader: number } | null;
  private readonly cards = new Map<Element, MessageCard>(); private readonly near = new Map<Element, IntersectionObserver>(); private seen: IntersectionObserver | null = null; private nearList: IntersectionObserver | null = null; private nearReader: IntersectionObserver | null = null;
  /** What the rail outside this view offers instead of the folder pane. Null while the pane is on screen. */
  rail: MailRailState | null = null; private railSeen = 'null';
  // Messages the user marked unread, and ones whose read was refused, are left alone while open.
  private readonly held = new Set<string>(); private readTimer = 0; private reading = false;

  constructor(options: MailViewOptions) {
    this.options = options; const { api, plugin, workspace } = options; this.plugin = plugin; this.workspace = workspace; this.ctx = options.ctx; this.canCompose = options.canSend;
    const state = options.state ? copyMailState(options.state) : newMailState(); this.pending = options.state ? { list: state.listTop, reader: state.readerTop } : null;
    this.listing = new MailListing(api, plugin, workspace, state, () => this.render(), (source, error) => options.onSync?.(source, error)); this.toolbar = new MailToolbar(this); this.sidebar = new FolderSidebar(this, () => { this.sidebar.open = false; this.render(); this.toolbar.sidebarButton.focus(); }); this.list = new ListPane(this); this.reader = new ReaderPane(this);
    this.dock = new MailDraftDock(options.store, options.canSend, () => this.refresh()); this.archive = new MailArchiveTrim(api, plugin, workspace, () => this.refresh());
    const body = el('div', 'em-mail-body'), main = el('div', 'em-mail-main'); this.notice.setAttribute('role', 'status'); this.notice.hidden = true; this.notice.append(this.noticeText, button(tr("js.extchat.close"), () => this.say(''), 'em-ibtn em-mail-notice-close'));
    this.workspaceHost.append(this.list.host, this.reader.host); main.append(this.toolbar.host, this.notice, this.archive.host, this.workspaceHost); body.append(this.sidebar.scrim, this.sidebar.host, main); this.host.append(body, this.dock.host);
    // Closing the composer or a drawer can uncover a body without moving it.
    this.host.addEventListener('click', () => this.settle());
  }

  get searchAll(): ((text: string) => void) | undefined { return this.options.onSearchAll; }
  searchPerson(field: PersonField, value: string): void { this.filter({ sender: '', to: '', cc: '', participant: '', query: '', subject: '', [field]: value }); }

  get state(): MailState { return this.listing.state; }
  get layoutNow(): MailLayout { return effectiveLayout(this.state.layout, this.at); }

  // ---- Controller contract ----

  setActive(active: boolean): void {
    if (this.disposed || active !== this.suspended) return;
    if (!active) { this.saveScroll(); this.pending = { list: this.state.listTop, reader: this.state.readerTop }; this.suspended = true; this.turn++; this.refreshing = 0; this.again = false; this.listing.stop(); this.toolbar.closeMenus(); }
    this.suspended = !active;
    if (active) {
      // Breakpoints are for the whole panel, rail included, so the drawer root is measured. A view mounted outside one measures itself.
      const panel = this.host.closest<HTMLElement>('[data-detail-mode]') ?? this.host;
      if (typeof ResizeObserver === 'function') { this.size = new ResizeObserver(entries => { const width = entries.at(-1)?.contentRect.width; if (width) this.resize(width); }); this.size.observe(panel); } else this.resize(panel.getBoundingClientRect().width);
      this.held.clear(); if (typeof IntersectionObserver === 'function') this.seen = new IntersectionObserver(entries => { for (const e of entries) { const card = this.cards.get(e.target); if (card) card.seen = e.isIntersecting; } this.settle(); });
      for (const card of this.cards.values()) this.observe(card);
    } else { this.size?.disconnect(); this.size = null; this.seen?.disconnect(); this.seen = null; for (const observer of new Set(this.near.values())) observer.disconnect(); this.near.clear(); this.nearList = this.nearReader = null; window.clearTimeout(this.readTimer); this.readTimer = 0; }
    this.list.setActive(active); this.reader.setActive(active); this.archive.setActive(active); this.dock.setActive(active);
    if (active) { this.render(); this.refresh(); }
  }

  /** Reads folders, rows and opened threads again. Calls during a refresh share one more. */
  refresh(): void {
    if (this.suspended) return; if (this.refreshing) { this.again = true; return; }
    const turn = this.refreshing = ++this.turn; void this.listing.refresh().finally(() => { if (turn !== this.refreshing) return; this.refreshing = 0; if (this.again) { this.again = false; this.refresh(); } });
  }
  refreshDrafts(): void { this.dock.refresh(); }
  onDraftEvent(kind: string, payload: Record<string, unknown>): void { this.dock.onEvent(kind, payload); }
  capture(): MailState { if (!this.suspended) this.saveScroll(); return copyMailState(this.state); }
  dispose(): void {
    if (this.disposed) return;
    this.setActive(false); this.disposed = true; this.listing.dispose(); this.list.dispose(); this.reader.dispose(); this.archive.dispose(); this.dock.dispose(); this.cards.clear(); this.host.remove();
  }
  private saveScroll(): void { this.state.listTop = this.pending?.list ?? this.list.scroll.scrollTop; this.state.readerTop = this.pending?.reader ?? this.reader.scroll.scrollTop; }

  /** Shows one message in its folder. False when the archive has no such message there. */
  async reveal(folder: string, thread: string, message: string): Promise<boolean> {
    const { listing, state } = this;
    if (!listing.folders.length) await listing.loadFolders(); if (this.disposed || !listing.folders.some(f => f.folder_ext_id === folder)) return false;
    this.pending = null; if (state.folder !== folder || filtered(state.filters) || !listing.loaded && !listing.loading) { this.selected.clear(); await listing.show(s => { s.folder = folder; s.filters = noFilters(); }); }
    // A hit names its message for certain, its thread only when the mail says so.
    for (const id of new Set([thread, message])) {
      if (!id) continue; await listing.read(id); const messages = listing.details.get(id); if (this.disposed || state.folder !== folder) return false;
      if (!messages?.some(m => m.ext_msg_id === message)) continue;
      listing.pin(id, messages); state.open[id] = [...new Set([...defaultOpen(messages), message])]; state.active = id; if (!state.expanded.includes(id)) state.expanded.push(id); this.render();
      const card = [...this.cards.values()].find(c => c.thread === id && c.message.ext_msg_id === message); if (card && !this.suspended) { card.host.tabIndex = -1; card.host.scrollIntoView({ block: 'center' }); card.host.focus({ preventScroll: true }); }
      return true;
    }
    return false;
  }

  // ---- Rendering ----

  private resize(width: number): void {
    if (this.suspended || width <= 0) return;
    const at = breakpoint(width), density = rowDensity(width); if (at === this.at && density === this.density && this.host.dataset.bp) return;
    if (at !== this.at) this.sidebar.open = false; this.at = at; this.density = density; this.render();
  }
  private render(): void {
    if (this.suspended || this.disposed) return;
    const { listing, state } = this, { folder } = listing, layout = this.layoutNow, wide = this.at === 'wide', aiAllowed = !!folder?.agent_read_opt_in;
    listing.inline = layout === 'list-only';
    for (const id of listing.opened()) { const messages = listing.details.get(id); if (messages?.length) state.open[id] ??= defaultOpen(messages); }
    if (listing.loaded && this.selected.size) { const listed = new Set(listing.threads.map(t => t.thread_id)); for (const id of [...this.selected]) if (!listed.has(id)) this.selected.delete(id); }
    setData(this.host, 'bp', this.at); setData(this.host, 'rowDensity', this.density); setData(this.workspaceHost, 'layout', layout); this.archive.setFolder(state.folder); this.dock.setFolders(listing.folders);
    this.sidebar.update(wide); this.toolbar.update(this.at, wide ? !state.sidebarCollapsed : this.sidebar.open); this.list.update({ layout, density: this.density, aiAllowed });
    const active = layout === 'list-only' ? '' : state.active, messages = listing.details.get(active); show(this.reader.host, layout !== 'list-only');
    this.reader.update(active, messages, state.open[active] || [], listing.detailErrors.get(active) || '', { subject: listing.thread(active)?.subject || messages?.at(-1)?.subject || '', folder: folder?.name || '', aiAllowed });
    const problem = this.noticeFor || listing.error; show(this.notice, !!problem); setText(this.noticeText, problem);
    if (this.pending && listing.loaded && (layout === 'list-only' ? state.expanded : active ? [active] : []).every(id => listing.details.has(id) || listing.detailErrors.has(id))) { const { list, reader } = this.pending; this.pending = null; this.list.scroll.scrollTop = list; this.reader.scroll.scrollTop = reader; }
    this.syncRail(wide ? state.sidebarCollapsed : !this.sidebar.open); this.settle();
  }
  private syncRail(paneHidden: boolean): void {
    const rail = paneHidden ? mailRailState(this.listing) : null, seen = JSON.stringify(rail); if (seen === this.railSeen) return;
    this.rail = rail; this.railSeen = seen; this.options.onRail?.();
  }
  private say(text: string): void { this.noticeFor = text; if (!text) this.listing.dismiss(); this.render(); }

  // ---- List and reader ----

  pick(id: string): void {
    const { state, listing } = this, inline = this.layoutNow === 'list-only'; if (inline && state.expanded.includes(id)) { this.collapse(id); return; }
    if (inline) state.expanded.push(id); else if (state.active !== id) this.reader.scroll.scrollTop = 0;
    state.active = id; for (const m of listing.details.get(id) || []) this.held.delete(m.ext_msg_id); this.render(); void listing.read(id);
  }
  collapse(id: string): void { const { state } = this; state.expanded = state.expanded.filter(open => open !== id); if (state.active === id) state.active = state.expanded.at(-1) || ''; this.render(); this.list.reveal(id); }
  collapseAll(): void { this.state.expanded = []; this.state.active = ''; this.render(); }
  toggle(thread: string, message: string): void { const open = this.state.open[thread] || []; this.held.delete(message); this.state.open[thread] = open.includes(message) ? open.filter(id => id !== message) : [...open, message]; this.render(); }
  expandAll(thread: string, open: boolean): void { const ids = (this.listing.details.get(thread) || []).map(m => m.ext_msg_id); this.state.open[thread] = open ? ids : ids.slice(-1); this.render(); }
  retry(thread: string): void { void this.listing.read(thread); }
  private neighbourOf(step: -1 | 1): string { const rows = this.listing.threads, at = rows.findIndex(t => t.thread_id === this.state.active); return at < 0 ? '' : rows[at + step]?.thread_id || ''; }
  hasNeighbour(step: -1 | 1): boolean { return !!this.neighbourOf(step); }
  neighbour(step: -1 | 1): void { const id = this.neighbourOf(step); if (id) { this.pick(id); this.list.reveal(id); } }
  select(id: string, on: boolean): void { if (on) this.selected.add(id); else this.selected.delete(id); this.render(); }
  selectAll(on: boolean): void { this.selected.clear(); if (on) for (const t of this.listing.threads) this.selected.add(t.thread_id); this.render(); }
  private restart(): void { this.selected.clear(); this.pending = null; }
  page(way: -1 | 1, auto = false): void { if (!auto || !this.keeps(way)) void (way > 0 ? this.listing.load(true) : this.listing.back()); }
  // Selected mails and selected text leave the list only when the user asks for the page.
  keeps(way: -1 | 1): boolean { const leaving = this.listing.leaving(way); if (!leaving.length) return false; const quoted = this.list.quoted(); return leaving.some(id => id === quoted || this.selected.has(id)); }
  toStart(): void { this.pending = null; void this.listing.restart().then(() => { if (!this.disposed && !this.state.head) this.list.scroll.scrollTop = 0; }); }
  /** Without a direction the same column turns around and another one starts at its largest. */
  sort(by: MailSort['by'], dir?: MailSort['dir']): void {
    const now = this.state.sort; if (dir && now.by === by && now.dir === dir) return;
    this.restart(); void this.listing.show(s => { s.sort = { by, dir: dir ?? (now.by === by && now.dir === 'desc' ? 'asc' : 'desc') }; });
  }
  filter(change: Partial<MailFilters>): void { this.restart(); void this.listing.show(s => { s.filters = { ...s.filters, ...change }; }); }
  clearFilters(): void { this.filter(noFilters()); }
  // The thread being read stays open on both sides of the switch.
  layout(layout: MailLayout): void {
    const { state } = this; state.layout = layout;
    if (this.layoutNow !== 'list-only') state.active ||= state.expanded.at(-1) || ''; else if (state.active && !state.expanded.includes(state.active)) state.expanded.push(state.active);
    this.render(); if (!this.suspended) void this.listing.readOpened();
  }
  toggleSidebar(): void { if (this.at === 'wide') this.state.sidebarCollapsed = !this.state.sidebarCollapsed; else this.sidebar.open = !this.sidebar.open; this.render(); }
  reload(): void { this.noticeFor = ''; this.held.clear(); this.refresh(); }
  openArchive(): void { this.archive.open(); }

  // ---- Folders and drafts ----

  pickFolder(folder: MailFolder): void { this.sidebar.open = false; if (folder.folder_role === 'drafts') this.showDrafts(); if (folder.folder_ext_id === this.state.folder) { this.render(); return; } this.restart(); this.held.clear(); void this.listing.show(s => { s.folder = folder.folder_ext_id; }); }
  async allowAI(folder: MailFolder, on: boolean): Promise<void> { const { api } = this.options; await api.call(api.room(this.plugin, folder.folder_ext_id) + '/prefs', 'PATCH', { workspace_id: this.workspace, agent_read_opt_in: on }); await this.listing.loadFolders(); }
  allowFolderAI(on: boolean): void { const { folder } = this.listing; if (folder) this.allowAI(folder, on).catch(error => this.fail(error)); }
  async emptyFolder(folder: MailFolder): Promise<void> { await this.listing.act('folder-empty', { folder_ext_id: folder.folder_ext_id }); this.refresh(); }
  async createFolder(name: string): Promise<void> { await this.listing.act('folder-create', { name }); await this.listing.loadFolders(); }
  showDrafts(): void { this.sidebar.open = false; this.render(); this.dock.showDrafts(); }
  compose(kind?: ReplyKind, thread = '', message = '', mode: ComposeMode = 'human'): void { if (kind) void this.answer(kind, thread, message, mode); else { this.sidebar.open = false; this.render(); void this.dock.compose({ source_conversation_ext_id: this.state.folder }); } }
  replyTo(kind: ReplyKind): void { const [t] = this.targets(); if (t) void this.answer(kind, t.thread_id, '', 'human'); }
  private async answer(kind: ReplyKind, thread: string, message: string, mode: ComposeMode): Promise<void> {
    const { listing } = this; if (!listing.details.has(thread)) await listing.read(thread); if (this.disposed) return;
    const messages = listing.details.get(thread) || [], m = messages.find(row => row.ext_msg_id === message) || messages.at(-1); if (!m) { this.say(listing.detailErrors.get(thread) || tr("js.extchat.mail_thread_gone")); return; }
    // A forward starts without files, which must not go unnoticed.
    if (kind === 'forward' && m.attachments?.length) this.say(tr("js.extchat.mail_forward_no_files"));
    await this.dock.compose(kind === 'forward' ? forwardSeed(m) : replySeed(m, thread, kind === 'reply-all', listing.own), mode);
  }

  // ---- Message actions ----

  // The thread in the reader can be acted on even when its row is no longer loaded.
  targets(): MailSummary[] { const { listing, selected } = this; if (selected.size) return listing.threads.filter(t => selected.has(t.thread_id)); const t = listing.summary(this.state.active); return t ? [t] : []; }
  private fail(error: unknown): void { this.say(error instanceof Error ? error.message : String(error)); }
  private async act(action: MailAction, extra: Record<string, unknown>, threads: readonly string[], leaves = false): Promise<void> {
    if (this.busy || !threads.length) return;
    const { listing, state } = this, { folder } = state; this.busy = true; this.noticeFor = ''; this.render();
    try {
      const ids = await listing.actionIDs(threads); if (!ids.length) { if (folder === state.folder) this.noticeFor = tr("js.extchat.mail_action_none"); return; }
      if (extra.unread === true) for (const id of ids) this.held.add(id);
      await listing.triage(action, ids, extra, folder); if (extra.unread === false) listing.markRead(new Set(ids));
      if (folder === state.folder && leaves) { this.selected.clear(); state.expanded = state.expanded.filter(id => !threads.includes(id)); if (threads.includes(state.active)) state.active = ''; }
    } catch (error) { this.noticeFor = error instanceof Error ? error.message : String(error); }
    finally { this.busy = false; this.render(); this.refresh(); }
  }
  private get ids(): string[] { return this.targets().map(t => t.thread_id); }
  remove(permanent: boolean): void { void this.act('delete', { permanent }, this.ids, true); }
  read(unread: boolean): void { void this.act('mark-read', { unread }, this.ids); }
  spam(on: boolean): void { void this.act('spam', { is_spam: on }, this.ids, true); }
  move(folder: string): void { void this.act('move', { target_folder_ext_id: folder }, this.ids, true); }
  canStar(): boolean { return this.listing.allows('star'); }
  starThread(thread: string, on: boolean): void { void this.act('star', { starred: on }, [thread]); }
  star(target: boolean | MailMessage, on = false): void {
    if (typeof target === 'boolean') { void this.act('star', { starred: target }, this.ids); return; }
    this.listing.triage('star', [target.ext_msg_id], { starred: on }).catch(error => this.fail(error)).finally(() => this.refresh());
  }

  // ---- Reading ----

  watch(card: MessageCard): void { this.cards.set(card.body, card); if (!this.suspended) this.observe(card); }
  unwatch(card: MessageCard): void { this.cards.delete(card.body); this.near.get(card.body)?.unobserve(card.body); this.near.delete(card.body); this.seen?.unobserve(card.body); }
  private observe(card: MessageCard): void {
    if (!this.seen) { card.seen = true; card.setNear(true); return; }
    const make = (root: HTMLElement): IntersectionObserver => new IntersectionObserver(entries => { for (const e of entries) this.cards.get(e.target)?.setNear(e.isIntersecting); }, { root, rootMargin: nearMargin });
    const observer = this.layoutNow === 'list-only' ? this.nearList ??= make(this.list.scroll) : this.nearReader ??= make(this.reader.scroll);
    this.near.set(card.body, observer); observer.observe(card.body); this.seen.observe(card.body);
  }

  /** Marks what the user can actually see as read, a moment after it settled there. */
  settle(): void { if (this.suspended || this.disposed || this.readTimer) return; this.readTimer = window.setTimeout(() => { this.readTimer = 0; void this.markVisible(); }, readDelay); }
  private readable(): boolean {
    if (this.suspended || this.disposed || document.hidden || !this.host.isConnected || this.at !== 'wide' && this.sidebar.open || document.querySelector('dialog[open]')) return false;
    const composer = this.dock.host.querySelector<HTMLElement>('.em-draft-composer-panel'), drawer = this.host.closest<HTMLElement>('[data-detail-mode]');
    return !(composer && !composer.hidden) && !(drawer && detailOccludes(drawer.dataset.detailMode, coveringDetailOpen(drawer)));
  }
  // A card can be scrolled sideways inside another scroller, so the body has
  // to be inside every box that clips it, up to the drawer itself.
  private bodyShown(body: HTMLElement): boolean {
    let { left, top, right, bottom } = body.getBoundingClientRect();
    for (let n = body.parentElement; n && right > left && bottom > top; n = n.parentElement) {
      const root = !!n.dataset.detailMode; if (root || getComputedStyle(n).overflow !== 'visible') { const box = n.getBoundingClientRect(); left = Math.max(left, box.left); top = Math.max(top, box.top); right = Math.min(right, box.right); bottom = Math.min(bottom, box.bottom); }
      if (root) break;
    }
    return right > left && bottom > top;
  }
  async markVisible(): Promise<void> {
    if (this.reading || !this.readable()) return;
    const { listing } = this, triage = listing.allows('mark-read'), rows = [...this.cards.values()].filter(c => c.seen && c.message.is_unread && !this.held.has(c.message.ext_msg_id) && !(triage && localCopy(c.message)) && this.bodyShown(c.body)); if (!rows.length) return;
    let ids = rows.map(c => c.message.ext_msg_id); const { folder } = this.state; this.reading = true;
    try {
      if (triage) { await listing.triage('mark-read', ids, { unread: false }, folder); if (!this.disposed && folder === this.state.folder) listing.markRead(new Set(ids)); }
      else {
        // The older read state is one position per folder and only moves forward. A mail it already covers needs no new one.
        const { api } = this.options, cursor = this.state.reads.cursor(folder), mails = rows.map(c => ({ thread: c.thread, id: c.message.ext_msg_id, at: Date.parse(c.message.sent_at) }));
        for (const m of mails) if (!(m.at > 0)) this.held.add(m.id);
        listing.acknowledge(folder, mails.filter(m => m.at > 0 && m.at <= cursor), cursor);
        const later = mails.filter(m => m.at > cursor); ids = later.map(m => m.id); if (!later.length) return;
        const last = later.reduce((a, b) => b.at > a.at ? b : a); await api.call(api.room(this.plugin, folder) + '/mark-read', 'POST', { workspace_id: this.workspace, up_to_ext_msg_id: last.id, up_to_ts_ms: last.at });
        listing.acknowledge(folder, later, last.at);
      }
    } catch { if (!triage || listing.allows('mark-read')) for (const id of ids) this.held.add(id); }
    finally { this.reading = false; this.settle(); }
  }
}
