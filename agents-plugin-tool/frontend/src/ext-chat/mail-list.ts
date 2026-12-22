import { button, el, icon, tr } from './api.ts';
import { byteText } from './mail-archive-trim.ts';
import { check, flag, setAttr, setData, setIcon, setText, setTitle, show } from './mail-list-dom.ts';
import { filtered, listDate, localCopy, senderName } from './mail-list-model.ts';
import type { Breakpoint, MailLayout, MailListing, MailSort, MailSummary } from './mail-list-model.ts';
import { JumpPill, localBadge, ThreadBody } from './mail-reader.ts';
import type { ReaderHost } from './mail-reader.ts';
import { KeyedList } from './state.ts';

export interface ListHost extends ReaderHost {
  readonly listing: MailListing; readonly selected: ReadonlySet<string>;
  pick(thread: string): void; select(thread: string, on: boolean): void; starThread(thread: string, on: boolean): void; canStar(): boolean; sort(by: MailSort['by']): void; more(): void; clearFilters(): void;
}
export interface RowLook { layout: MailLayout; density: Breakpoint; aiAllowed: boolean }

/**
 * One thread row. The same cells serve the closed row and the sticky heading
 * over an expanded body, and neither has action buttons. The node lives as
 * long as its thread is listed, so focus survives every refresh.
 */
class RowView {
  readonly host = el('div', 'em-tree-row-group'); readonly row = el('div', 'em-mail-row-table'); body: ThreadBody | null = null; private readonly inner = el('div', 'em-tree-row-inner');
  private readonly chk: HTMLInputElement; private readonly star: HTMLInputElement; private readonly status = el('span', 'em-col-status'); private readonly att = el('span', 'em-col-att'); private readonly dot = el('span', 'em-compact-unread-dot'); private readonly sender = el('span', 'em-cell-sender-name'); private readonly count = el('span', 'em-thread-cnt em-num');
  private readonly badges = el('div', 'em-cell-badges'); private readonly subject = el('span', 'em-cell-subj-text'); private readonly compactAtt = el('span', 'em-compact-att-ico'); private readonly date = el('time'); private readonly size = el('div', 'em-size-cell em-col-size'); private readonly id: string; private readonly view: ListHost;

  constructor(view: ListHost, id: string) {
    this.view = view; this.id = id; this.host.dataset.thread = id;
    this.chk = check(tr("js.extchat.mail_select"), on => view.select(id, on), 'em-row-chk'); this.star = check(tr("js.extchat.mail_star"), on => view.starThread(id, on), 'em-star-input');
    const chk = el('label', 'em-col-chk'), star = el('label', 'em-col-star'), sender = el('div', 'em-cell-sender em-col-sender'), subject = el('div', 'em-cell-subject em-col-subject'), flow = el('div', 'em-cell-subj-flow'), date = el('div', 'em-date-cell em-col-date');
    chk.append(this.chk); star.append(this.star); this.dot.setAttribute('aria-hidden', 'true'); sender.append(this.dot, this.sender, this.count); this.badges.append(localBadge()); flow.append(this.subject); subject.append(this.badges, flow); this.compactAtt.append(icon('paperclip')); date.append(this.compactAtt, this.date);
    this.row.tabIndex = 0; this.row.setAttribute('role', 'button'); this.row.append(chk, star, this.status, this.att, sender, subject, date, this.size); this.inner.append(this.row); this.host.append(this.inner);
    this.row.onclick = event => { if (!(event.target as HTMLElement).closest('label')) view.pick(id); };
    this.row.onkeydown = event => { if (event.target === this.row && (event.key === 'Enter' || event.key === ' ')) { event.preventDefault(); view.pick(id); } };
  }

  sync(t: MailSummary, look: RowLook, active: boolean): void {
    const { view, id } = this, { listing } = view, inline = look.layout === 'list-only', expanded = inline && listing.state.expanded.includes(id), unread = t.unread_count > 0, copy = localCopy(t), name = senderName(t), subject = t.subject || tr("js.extchat.no_subject"), at = t.latest_sent_at || '';
    const kind = look.layout === 'split-right' ? 'em-mail-row-card' : 'em-mail-row-table', cls = kind + (unread ? ' unread' : '') + (expanded ? ' is-expanded-head' : '') + (!inline && active ? ' selected' : '') + (copy ? ' local-copy' : '');
    if (this.row.className !== cls) this.row.className = cls;
    flag(this.inner, 'em-tree-expanded-card', expanded); if (inline) setAttr(this.row, 'aria-expanded', String(expanded)); else if (this.row.getAttribute('aria-expanded') !== null) this.row.removeAttribute('aria-expanded'); setAttr(this.row, 'aria-pressed', String(!inline && active));
    const checked = view.selected.has(id); if (this.chk.checked !== checked) this.chk.checked = checked; if (this.star.checked !== t.is_starred) this.star.checked = t.is_starred; const locked = copy || !view.canStar(); if (this.star.disabled !== locked) this.star.disabled = locked;
    setIcon(this.status, expanded ? 'chevron-up' : unread ? 'mail' : 'mail-open'); setTitle(this.status, expanded ? tr("js.extchat.mail_collapse") : unread ? tr("js.extchat.mail_unread") : tr("js.extchat.mail_read"));
    setIcon(this.att, t.has_attachments ? 'paperclip' : ''); setTitle(this.att, t.has_attachments ? tr("js.extchat.mail_attachments") : ''); show(this.compactAtt, t.has_attachments); show(this.dot, unread);
    setText(this.sender, name); setTitle(this.sender, t.sender_email || name); show(this.count, t.message_count > 1); setText(this.count, String(t.message_count)); show(this.badges, copy); setText(this.subject, subject); setTitle(this.subject, subject);
    setText(this.date, listDate(at, look.density === 'compact')); if (this.date.dateTime !== at) this.date.dateTime = at; setText(this.size, byteText(t.total_size_bytes || 0));
    if (!expanded) { this.close(); return; }
    if (!this.body) { this.body = new ThreadBody(view, id, true); this.body.setActive(true); this.inner.append(this.body.host); }
    this.body.update(listing.details.get(id), listing.state.open[id] || [], listing.detailErrors.get(id) || '', look.aiAllowed);
  }
  close(): void { this.body?.dispose(); this.body = null; }
}

/** The thread list with its sort heading, footer and automatic paging. */
export class ListPane {
  readonly host = el('section', 'em-list-pane'); readonly scroll = el('div', 'em-list-scroll'); readonly rows = new Map<string, RowView>(); readonly jump = new JumpPill(this.scroll, tr("js.extchat.mail_jump_next"));
  private readonly view: ListHost; private readonly head = el('div', 'em-list-table-head'); private readonly sorts = new Map<MailSort['by'], HTMLButtonElement>(); private readonly rowsHost = el('div', 'em-list-rows'); private readonly list = new KeyedList<MailSummary>(this.rowsHost);
  private readonly empty = el('div', 'em-empty-state'); private readonly emptyText = el('strong'); private readonly emptyClear: HTMLButtonElement; private readonly footer = el('div', 'em-list-footer'); private readonly status = el('span', 'em-num'); private readonly moreButton: HTMLButtonElement; private readonly sentinel = el('div', 'em-list-sentinel');
  private observer: IntersectionObserver | null = null; private reached = false; private active = false;

  constructor(view: ListHost) {
    this.view = view; this.host.setAttribute('aria-label', tr("js.extchat.mail_list")); const cell = (name: string, text = ''): HTMLElement => el('span', name, text);
    const sort = (by: MailSort['by'], text: string, name: string): HTMLButtonElement => { const b = button(text, () => view.sort(by), 'em-sort-btn right ' + name); this.sorts.set(by, b); return b; };
    this.head.append(cell('em-col-chk'), cell('em-col-star'), cell('em-col-status'), cell('em-col-att'), cell('em-col-sender', tr("js.extchat.from")), cell('em-col-subject', tr("js.extchat.subject")), sort('date', tr("js.extchat.mail_date"), 'em-col-date'), sort('size', tr("js.extchat.mail_size"), 'em-col-size'));
    this.emptyClear = button(tr("js.extchat.mail_filter_clear"), () => view.clearFilters(), 'ec-button em-empty-clear'); this.empty.append(icon('mail'), this.emptyText, this.emptyClear); this.moreButton = button(tr("js.extchat.mail_load_more"), () => view.more(), 'ec-button em-load-more');
    this.status.setAttribute('role', 'status'); this.sentinel.setAttribute('aria-hidden', 'true'); this.footer.append(this.sentinel, this.moreButton, this.status); this.scroll.append(this.rowsHost, this.empty, this.footer); this.host.append(this.head, this.scroll, this.jump.host);
  }

  update(look: RowLook): void {
    const { listing } = this.view, { threads, state } = listing;
    show(this.head, look.layout !== 'split-right');
    for (const [by, b] of this.sorts) { const on = state.sort.by === by; flag(b, 'active', on); setData(b, 'dir', on ? state.sort.dir : ''); setTitle(b, tr("js.extchat.mail_sort_by", by === 'date' ? tr("js.extchat.mail_date") : tr("js.extchat.mail_size"))); setAttr(b, 'aria-pressed', String(on)); }
    this.list.update(threads, t => t.thread_id, t => { const row = new RowView(this.view, t.thread_id); this.rows.set(t.thread_id, row); return row.host; }, () => '');
    for (const [id, row] of this.rows) if (!this.list.nodes.has(id)) { row.close(); this.rows.delete(id); }
    for (const t of threads) this.rows.get(t.thread_id)!.sync(t, look, t.thread_id === state.active);
    const none = listing.loaded && !threads.length || listing.foldersLoaded && !state.folder; show(this.empty, none); setText(this.emptyText, filtered(state.filters) ? tr("js.extchat.no_results") : tr("js.extchat.mail_none")); show(this.emptyClear, filtered(state.filters));
    const more = !!listing.cursor && !listing.full; show(this.moreButton, more && !listing.loading); show(this.sentinel, more); show(this.footer, !none);
    setText(this.status, listing.loading && !threads.length || !listing.loaded && !listing.error ? tr("js.extchat.mail_loading") : listing.cursor && listing.full ? tr("js.extchat.mail_list_capped", threads.length) : more ? tr("js.extchat.mail_shown", threads.length) : threads.length ? tr("js.extchat.mail_all_shown", threads.length) : '');
    if (!this.active) return;
    this.jump.track(new Map(look.layout === 'list-only' ? [...this.rows.values()].flatMap(row => row.body ? [[row.host, row.body.end] as const] : []) : []));
    // A short page leaves the sentinel in view, where no further crossing is reported.
    if (this.reached && more && !listing.loading && !listing.error) this.view.more();
  }

  /** Puts focus and the row itself back in view after a tall body closed. */
  reveal(id: string): void { this.rows.get(id)?.host.scrollIntoView({ block: 'nearest' }); }

  setActive(active: boolean): void {
    this.active = active; for (const row of this.rows.values()) row.body?.setActive(active);
    if (!active) { this.observer?.disconnect(); this.observer = null; this.reached = false; this.jump.stop(); return; }
    if (typeof IntersectionObserver !== 'function') return;
    this.observer = new IntersectionObserver(entries => { this.reached = !!entries.at(-1)?.isIntersecting; if (this.reached && !this.view.listing.error) this.view.more(); }, { root: this.scroll, rootMargin: '240px' }); this.observer.observe(this.sentinel);
  }
  dispose(): void { this.setActive(false); for (const row of this.rows.values()) row.close(); this.rows.clear(); this.host.remove(); }
}
