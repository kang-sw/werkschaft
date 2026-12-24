import { button, el, field, holdButton, icon, tr } from './api.ts';
import { check, flag, iconButton, label, Menu, setAttr, setText, show } from './mail-list-dom.ts';
import { effectiveLayout, localCopy, noFilters } from './mail-list-model.ts';
import type { Breakpoint, MailFilters, MailLayout, MailListing, MailSort, MailSummary } from './mail-list-model.ts';
import type { ReplyKind } from './mail-reader.ts';

export interface ToolbarHost {
  readonly listing: MailListing; readonly selected: ReadonlySet<string>; readonly canCompose: boolean; readonly busy: boolean;
  targets(): MailSummary[]; selectAll(on: boolean): void; toggleSidebar(): void; allowFolderAI(on: boolean): void; filter(change: Partial<MailFilters>): void; layout(layout: MailLayout): void; sort(by: MailSort['by'], dir?: MailSort['dir']): void; collapseAll(): void; reload(): void; openArchive(): void; showDrafts(): void; replyTo(kind: ReplyKind): void;
  remove(permanent: boolean): void; read(unread: boolean): void; spam(on: boolean): void; star(on: boolean): void; move(folder: string): void;
}

const sortModes = (): [MailSort['by'], MailSort['dir'], string][] => [
  ['date', 'desc', tr("js.extchat.mail_sort_date_desc")],
  ['date', 'asc', tr("js.extchat.mail_sort_date_asc")],
  ['size', 'desc', tr("js.extchat.mail_sort_size_desc")],
  ['size', 'asc', tr("js.extchat.mail_sort_size_asc")],
];

/** The style keeps room for the name not shown. Opening a mail would otherwise wrap the toolbar and move the list. */
const swapText = (node: HTMLElement, first: boolean, a: string, b: string): void => { setText(node, first ? a : b); setAttr(node, 'data-other', first ? b : a); };

/** Folder heading, search, message actions, the order of the list and the layout switch. */
export class MailToolbar {
  readonly host = el('div', 'em-mail-chrome-card'); readonly sidebarButton: HTMLButtonElement;
  private readonly view: ToolbarHost; private readonly title = el('span', 'em-folder-title'); private readonly unread = el('strong'); private readonly total = el('span'); private readonly ai = el('label', 'em-ai-status-pill'); private readonly aiBox: HTMLInputElement; private readonly aiText = el('span');
  private readonly search = el('input', 'em-search-input'); private readonly clear: HTMLButtonElement; private readonly advanced: Menu; private readonly inputs = { sender: el('input'), to: el('input'), cc: el('input'), subject: el('input'), server_state: el('select'), has_attachment: el('input'), unread_only: el('input'), starred_only: el('input'), ai_allowed_only: el('input') };
  private readonly all: HTMLInputElement; private readonly remove: HTMLButtonElement; private readonly purge: HTMLButtonElement; private readonly readButton: HTMLButtonElement; private readonly spamButton: HTMLButtonElement; private readonly star: HTMLButtonElement; private readonly replies: HTMLButtonElement[] = []; private readonly replyGroup = el('div', 'em-tb-group em-tb-reply-group'); private readonly moveMenu: Menu; private readonly moreMenu: Menu;
  private readonly sortMenu: Menu; private readonly sortText = el('span', 'em-sort-now'); private readonly sortItems: { by: MailSort['by']; dir: MailSort['dir']; text: string; node: HTMLButtonElement }[];
  private readonly collapse: HTMLButtonElement; private readonly refresh: HTMLButtonElement; private readonly layouts = new Map<MailLayout, HTMLButtonElement>(); private readonly filters = el('div', 'em-active-filter-bar'); private filterSignature = '';

  constructor(view: ToolbarHost) {
    this.view = view; const heading = el('div', 'em-mail-header-row'), group = el('div', 'em-folder-heading-group'), stats = el('span', 'em-folder-stats em-num'), cluster = el('form', 'em-search-cluster'), well = el('div', 'em-search-well'), row = el('div', 'em-mail-toolbar-row');
    this.sidebarButton = iconButton('menu', tr("js.extchat.mail_sidebar_toggle"), () => view.toggleSidebar(), 'em-sidebar-toggle'); stats.append(this.unread, this.total);
    this.aiBox = check(tr("js.extchat.agent_read"), on => view.allowFolderAI(on), 'em-ai-perm-input'); this.ai.append(this.aiBox, this.aiText); group.append(this.sidebarButton, this.title, stats, this.ai);
    this.search.type = 'search'; this.search.autocomplete = 'off'; this.search.placeholder = tr("js.extchat.mail_search"); this.search.setAttribute('aria-label', tr("js.extchat.mail_search")); this.clear = button('×', () => { this.search.value = ''; view.filter({ query: '' }); this.search.focus(); }, 'em-ibtn em-search-clear'); label(this.clear, tr("js.extchat.mail_search_clear"));
    const submit = button(tr("js.extchat.search"), () => { /* The form submits. */ }, 'ec-button em-search-submit'); submit.type = 'submit'; cluster.setAttribute('role', 'search'); cluster.onsubmit = event => { event.preventDefault(); view.filter({ query: this.search.value.trim() }); };
    well.append(icon('search'), this.search, this.clear); this.advanced = new Menu(tr("js.extchat.mail_search_advanced"), 'em-adv-menu', () => this.fillAdvanced()); this.advanced.summary.className += ' em-adv-btn'; this.buildAdvanced(); cluster.append(well, submit); const searching = el('div', 'em-search-area'); searching.append(cluster, this.advanced.host); heading.append(group, searching);

    const act = (name: string, text: string, action: () => void, glyph = ''): HTMLButtonElement => { const b = button(glyph ? '' : text, action, 'em-tb-btn ' + name); if (glyph) b.append(icon(glyph), el('span', '', text)); return b; }, sep = (name = ''): HTMLElement => { const n = el('span', 'em-tb-sep' + name); n.setAttribute('aria-hidden', 'true'); return n; }, pack = (...nodes: Node[]): HTMLElement => { const n = el('div', 'em-tb-group'); n.append(...nodes); return n; };
    row.setAttribute('role', 'toolbar'); row.setAttribute('aria-label', tr("js.extchat.mail_actions")); this.all = check(tr("js.extchat.mail_select_all"), on => view.selectAll(on), 'em-select-all'); const wrap = el('label', 'em-tb-check-wrap'); wrap.append(this.all);
    this.remove = act('em-act-delete danger', tr("js.extchat.mail_delete"), () => view.remove(false)); this.purge = holdButton(tr("js.extchat.mail_delete_forever"), () => view.remove(true)); this.purge.className += ' em-tb-btn em-act-purge';
    this.readButton = act('em-act-read', '', () => view.read(!this.anyUnread())); this.spamButton = act('em-act-spam', '', () => view.spam(!this.inJunk())); this.star = act('em-act-star', '', () => view.star(!this.allStarred()));
    for (const [kind, text] of [['reply', tr("js.extchat.reply")], ['reply-all', tr("js.extchat.mail_reply_all")], ['forward', tr("js.extchat.mail_forward")]] as const) this.replies.push(act('em-act-' + kind, text, () => view.replyTo(kind), kind)); this.replyGroup.append(...this.replies, sep(' em-tb-reply-sep'));
    this.moveMenu = new Menu(tr("js.extchat.mail_move"), 'em-act-move', () => this.fillMove()); this.moveMenu.summary.onclick = event => { if (this.moveMenu.summary.getAttribute('aria-disabled') === 'true') event.preventDefault(); }; this.moreMenu = new Menu(tr("js.extchat.more"), 'em-act-more'); this.moreMenu.body.append(this.moreMenu.item(tr("js.extchat.mail_drafts_saved"), () => view.showDrafts()), this.moreMenu.item(tr("js.extchat.mail_archive"), () => view.openArchive(), 'em-open-archive'));
    this.collapse = button('', () => view.collapseAll(), 'em-tb-collapse-all-pill'); this.refresh = iconButton('refresh', tr("js.extchat.refresh"), () => view.reload(), 'em-tb-refresh'); const seg = el('div', 'em-view-seg'), right = el('div', 'em-tb-right'); seg.setAttribute('role', 'group'); seg.setAttribute('aria-label', tr("js.extchat.mail_layout"));
    for (const [layout, glyph, text] of [['list-only', 'layout-list', tr("js.extchat.mail_layout_list")], ['split-right', 'layout-right', tr("js.extchat.mail_layout_right")], ['split-bottom', 'layout-bottom', tr("js.extchat.mail_layout_bottom")]] as const) { const b = iconButton(glyph, text, () => view.layout(layout)); b.dataset.layout = layout; this.layouts.set(layout, b); seg.append(b); }
    // The list heading sorts too, but a list of cards has none and a narrow one hides the size.
    this.sortMenu = new Menu('', 'em-sort-menu'); this.sortMenu.summary.replaceChildren(icon('sort'), this.sortText);
    this.sortItems = sortModes().map(([by, dir, text]) => ({ by, dir, text, node: this.sortMenu.item(text, () => { this.sortMenu.summary.focus(); view.sort(by, dir); }, 'em-sort-item') })); this.sortMenu.body.append(...this.sortItems.map(item => item.node));
    right.append(this.collapse, this.sortMenu.host, this.refresh, seg); if (!view.canCompose) this.replyGroup.hidden = true;
    row.append(pack(wrap), sep(), pack(this.remove, this.purge, this.readButton, this.spamButton), sep(), this.replyGroup, pack(this.moveMenu.host, this.star, this.moreMenu.host), right); this.filters.hidden = true; this.host.append(heading, row, this.filters);
  }

  private anyUnread(): boolean { return this.view.targets().some(t => t.unread_count > 0); }
  private allStarred(): boolean { const rows = this.view.targets(); return rows.length > 0 && rows.every(t => t.is_starred); }
  private inJunk(): boolean { return this.view.listing.folder?.folder_role === 'junk'; }

  private buildAdvanced(): void {
    const { inputs } = this, form = el('form', 'em-pop-form'), foot = el('div', 'em-pop-actions'), apply = button(tr("js.extchat.mail_filter_apply"), () => { /* The form submits. */ }, 'ec-button primary'); apply.type = 'submit'; inputs.sender.type = inputs.to.type = inputs.cc.type = inputs.subject.type = 'text';
    for (const [value, text] of [['all', tr("js.extchat.mail_state_all")], ['live', tr("js.extchat.mail_state_live")], ['deleted_on_server', tr("js.extchat.mail_local_copy")]] as const) { const option = el('option', '', text); option.value = value; inputs.server_state.append(option); }
    form.append(field(tr("js.extchat.from"), inputs.sender), field(tr("js.extchat.to"), inputs.to), field(tr("js.extchat.cc"), inputs.cc), field(tr("js.extchat.subject"), inputs.subject), field(tr("js.extchat.mail_state"), inputs.server_state));
    const checks = el('div', 'em-pop-checks'); form.append(checks);
    for (const [input, text] of [[inputs.has_attachment, tr("js.extchat.mail_filter_attachment")], [inputs.unread_only, tr("js.extchat.mail_filter_unread")], [inputs.starred_only, tr("js.extchat.mail_filter_starred")], [inputs.ai_allowed_only, tr("js.extchat.mail_filter_ai")]] as const) { input.type = 'checkbox'; const row = el('label', 'em-pop-check'); row.append(input, el('span', '', text)); checks.append(row); }
    foot.append(button(tr("js.extchat.mail_filter_clear"), () => { this.advanced.close(); this.view.filter({ ...noFilters(), query: this.view.listing.state.filters.query }); }, 'ec-button em-pop-clear'), apply); form.append(foot);
    form.onsubmit = event => { event.preventDefault(); this.advanced.close(); this.view.filter({ sender: inputs.sender.value.trim(), to: inputs.to.value.trim(), cc: inputs.cc.value.trim(), participant: '', subject: inputs.subject.value.trim(), server_state: inputs.server_state.value as MailFilters['server_state'], has_attachment: inputs.has_attachment.checked, unread_only: inputs.unread_only.checked, starred_only: inputs.starred_only.checked, ai_allowed_only: inputs.ai_allowed_only.checked }); };
    this.advanced.body.append(form);
  }
  private fillAdvanced(): void { const { inputs } = this, f = this.view.listing.state.filters; inputs.sender.value = f.sender; inputs.to.value = f.to; inputs.cc.value = f.cc; inputs.subject.value = f.subject; inputs.server_state.value = f.server_state; for (const key of ['has_attachment', 'unread_only', 'starred_only', 'ai_allowed_only'] as const) inputs[key].checked = f[key]; }
  private fillMove(): void {
    const { listing } = this.view, rows = listing.folders.filter(f => f.folder_ext_id !== listing.state.folder && f.folder_role !== 'drafts');
    this.moveMenu.body.replaceChildren(...rows.map(f => this.moveMenu.item(f.name, () => this.view.move(f.folder_ext_id), 'em-move-target')), ...(rows.length ? [] : [el('p', 'ec-empty', tr("js.extchat.mail_move_none"))]));
  }

  update(at: Breakpoint, sidebarShown: boolean): void {
    const { view } = this, { listing } = view, { state, folder, threads } = listing, targets = view.targets(), acting = targets.filter(t => !localCopy(t)), off = !acting.length || view.busy, f = state.filters;
    setText(this.title, folder?.name || tr("js.extchat.mail")); setText(this.unread, String(folder?.unread_count || 0)); setText(this.total, ' / ' + (folder?.total_count || 0)); setAttr(this.sidebarButton, 'aria-expanded', String(sidebarShown));
    show(this.ai, !!folder); if (folder) { const on = folder.agent_read_opt_in; if (this.aiBox.checked !== on) this.aiBox.checked = on; flag(this.ai, 'allowed', on); flag(this.ai, 'excluded', !on); setText(this.aiText, on ? tr("js.extchat.mail_ai_allowed") : tr("js.extchat.mail_ai_excluded")); }
    show(this.clear, !!f.query); if (document.activeElement !== this.search && this.search.value !== f.query) this.search.value = f.query;
    const count = threads.filter(t => view.selected.has(t.thread_id)).length, every = count > 0 && count === threads.length; if (this.all.checked !== every) this.all.checked = every; this.all.indeterminate = count > 0 && !every; this.all.disabled = !threads.length;
    const trash = folder?.folder_role === 'trash', gate = (node: HTMLButtonElement, allowed: boolean): void => { show(node, allowed); if (node.disabled !== off) node.disabled = off; };
    gate(this.remove, !trash && listing.allows('delete')); gate(this.purge, trash && listing.allows('delete')); gate(this.readButton, listing.allows('mark-read')); gate(this.spamButton, listing.allows('spam')); gate(this.star, listing.allows('star'));
    swapText(this.readButton, this.anyUnread() || !targets.length, tr("js.extchat.mail_mark_read"), tr("js.extchat.mail_mark_unread")); setText(this.spamButton, this.inJunk() ? tr("js.extchat.mail_not_spam") : tr("js.extchat.mail_spam")); swapText(this.star, this.allStarred(), tr("js.extchat.mail_unstar"), tr("js.extchat.mail_star"));
    show(this.moveMenu.host, listing.allows('move')); flag(this.moveMenu.host, 'disabled', off); setAttr(this.moveMenu.summary, 'aria-disabled', String(off)); if (off) this.moveMenu.close(); this.moveMenu.summary.tabIndex = off ? -1 : 0; for (const b of this.replies) b.disabled = targets.length !== 1;
    const layout = effectiveLayout(state.layout, at); show(this.collapse, layout === 'list-only' && state.expanded.length >= 2); setText(this.collapse, tr("js.extchat.mail_collapse_open", state.expanded.length)); for (const [name, b] of this.layouts) { show(b, name !== 'split-right' || at === 'wide'); flag(b, 'active', name === layout); setAttr(b, 'aria-pressed', String(name === layout)); }
    const { by, dir } = state.sort; setText(this.sortText, tr(by === 'date' ? "js.extchat.mail_date" : "js.extchat.mail_size") + (dir === 'desc' ? ' ▾' : ' ▴'));
    for (const item of this.sortItems) { const on = item.by === by && item.dir === dir; setAttr(item.node, 'aria-pressed', String(on)); if (on) label(this.sortMenu.summary, tr("js.extchat.mail_sort_by", tr(by === 'date' ? "js.extchat.mail_date" : "js.extchat.mail_size")) + ' · ' + item.text); }
    this.renderFilters(f);
  }

  private renderFilters(f: MailFilters): void {
    const signature = JSON.stringify(f); if (signature === this.filterSignature) return;
    this.filterSignature = signature; const tags = [f.query && tr("js.extchat.search") + ': ' + f.query, f.subject && tr("js.extchat.subject") + ': ' + f.subject, f.server_state === 'live' && tr("js.extchat.mail_state_live"), f.server_state === 'deleted_on_server' && tr("js.extchat.mail_local_copy"), f.unread_only && tr("js.extchat.mail_filter_unread"), f.has_attachment && tr("js.extchat.mail_filter_attachment"), f.starred_only && tr("js.extchat.mail_filter_starred"), f.ai_allowed_only && tr("js.extchat.mail_filter_ai")].filter((tag): tag is string => !!tag);
    const people = ([['sender', tr("js.extchat.from")], ['to', tr("js.extchat.to")], ['cc', tr("js.extchat.cc")], ['participant', tr("js.extchat.mail_related")]] as const).filter(([key]) => !!f[key]).map(([key, title]) => {
      const text = title + ': ' + f[key], pill = el('span', 'em-filter-tag', text), remove = button('×', () => this.view.filter({ [key]: '' }), 'em-filter-remove');
      label(remove, tr("js.extchat.mail_filter_remove", text)); pill.append(remove); return pill;
    });
    flag(this.advanced.summary, 'has-filter', tags.length + people.length > (f.query ? 1 : 0)); show(this.filters, tags.length + people.length > 0); this.filters.replaceChildren(...people, ...tags.map(tag => el('span', 'em-filter-tag', tag)), button(tr("js.extchat.mail_filter_clear"), () => this.view.filter(noFilters()), 'em-link-btn em-clear-filters'));
  }
  closeMenus(): void { this.advanced.close(); this.sortMenu.close(); this.moveMenu.close(); this.moreMenu.close(); }
}
