import { PersonMenu } from './mail-person-menu.ts';
import type { PersonHost } from './mail-person-menu.ts';
import { blobURL, button, el, icon, query, tr } from './api.ts';
import type { Attachment } from './api.ts';
import { copyText } from './clipboard.ts';
import type { ComposeMode } from './mail-draft-dock.ts';
import { byteText } from './mail-archive-trim.ts';
import { CopyFeedback, exportMessageHTML, exportThreadHTML } from './mail-export-html.ts';
import { MailHTMLFrame } from './mail-html-frame.ts';
import { check, flag, iconButton, setData, setText, show } from './mail-list-dom.ts';
import { fullDate, listDate, localCopy, senderName } from './mail-list-model.ts';
import type { MailMessage } from './mail-list-model.ts';
import { KeyedList } from './state.ts';
import { renderBody, safeURL, unescapeText } from './wsext-render.ts';
import type { RenderContext } from './wsext-render.ts';

export type ReplyKind = 'reply' | 'reply-all' | 'forward';
/** What a shown thread asks of the view around it. */
export interface ReaderHost extends PersonHost {
  readonly plugin: string; readonly workspace: string; readonly ctx: RenderContext; readonly canCompose: boolean;
  toggle(thread: string, message: string): void; collapse(thread: string): void; compose(kind: ReplyKind, thread: string, message: string, mode?: ComposeMode): void;
  star(message: MailMessage, on: boolean): void; canStar(): boolean; retry(thread: string): void;
  /** Reports when the body comes near the screen and when it is on it. */
  watch(card: MessageCard): void; unwatch(card: MessageCard): void;
}

/** Address of an archived or adapter-held attachment, or null when it has none. */
export function attachmentURL(a: Attachment, plugin: string, workspace: string, message: string): string | null {
  if (a.external_link || !a.sha256 && !a.ext_ref) return a.url ? safeURL(a.url) : null;
  if (a.sha256) return '/api/ext/chat/mail/archive/blobs/' + encodeURIComponent(a.sha256) + query({ plugin_id: plugin, workspace_ext_id: workspace, ext_msg_id: message, download: 1 });
  return blobURL(plugin, a.ext_ref, 'full', true);
}
export function localBadge(): HTMLElement { const n = el('span', 'em-mini-chip em-local-copy', tr("js.extchat.mail_local_copy")); n.title = tr("js.extchat.mail_local_copy_hint"); return n; }

const initials = (name: string): string => name.trim().split(/\s+/).map(part => Array.from(part)[0] || '').slice(0, 2).join('').toUpperCase();

/** One message: a bar while closed, header and body while open. */
export class MessageCard {
  readonly host = el('div', 'em-msg-thread-item'); readonly body = el('div', 'em-msg-card-body'); readonly thread: string; readonly open: boolean; message: MailMessage; near = false; seen = false;
  readonly frame: MailHTMLFrame | null = null; private active = false; private readonly card: HTMLElement; private readonly badge = localBadge(); private readonly star: HTMLInputElement; private readonly view: ReaderHost; private readonly replies: HTMLButtonElement[] = []; private readonly people: PersonMenu[] = []; private copyFeedback: CopyFeedback | null = null;

  constructor(view: ReaderHost, thread: string, message: MailMessage, open: boolean, depth: number) {
    this.view = view; this.thread = thread; this.message = message; this.open = open; this.card = el('article', 'em-msg-card ' + (open ? 'expanded' : 'collapsed'));
    this.host.dataset.message = message.ext_msg_id; this.host.dataset.depth = String(depth); this.host.append(this.card); this.star = check(tr("js.extchat.mail_star"), on => this.view.star(this.message, on), 'em-star-input');
    if (open) {
      this.frame = message.body_html_sanitized
        ? new MailHTMLFrame(message.body_html_sanitized, message.blocked_images || [], { plugin: this.view.plugin, workspace: this.view.workspace, ext_msg_id: message.ext_msg_id, attachments: message.attachments })
        : null;
      this.buildOpen(); this.view.watch(this);
    } else this.buildClosed();
    this.sync(message);
  }

  sync(message: MailMessage): void {
    this.message = message; flag(this.card, 'unread', message.is_unread); show(this.badge, localCopy(message));
    if (this.star.checked !== message.is_starred) this.star.checked = message.is_starred;
    const locked = !this.view.canStar() || localCopy(message); if (this.star.disabled !== locked) this.star.disabled = locked;
  }

  /** The answer buttons in the heading. They go when the action bar below already answers this very message. */
  setReplies(on: boolean): void { for (const b of this.replies) show(b, on); }
  /** The frame loads only near the screen, and never in a hidden view. */
  setActive(active: boolean): void { this.active = active; if (!active) { this.copyFeedback?.clear(); for (const person of this.people) person.close(); } this.frame?.setActive(active && this.near); }
  setNear(near: boolean): void { this.near = near; this.frame?.setActive(this.active && near); }
  dispose(): void { this.copyFeedback?.dispose(); for (const person of this.people) person.dispose(); this.view.unwatch(this); this.frame?.dispose(); }

  private toggleButton(node: HTMLButtonElement): HTMLButtonElement { node.dataset.toggleMsg = this.message.ext_msg_id; node.setAttribute('aria-expanded', String(this.open)); return node; }

  private buildClosed(): void {
    const m = this.message, name = senderName(m), bar = this.toggleButton(button('', () => this.view.toggle(this.thread, this.message.ext_msg_id), 'em-msg-collapsed-bar')), time = el('time', 'em-msg-col-time', listDate(m.sent_at));
    time.dateTime = m.sent_at; bar.append(this.avatar(name), el('span', 'em-msg-col-sender', name), el('span', 'em-msg-col-snippet', unescapeText(m.plain_fallback || m.text_md || '').replace(/\s+/g, ' ').trim().slice(0, 200)), this.badge);
    if (m.attachments?.length) { const chip = el('span', 'em-mini-chip', String(m.attachments.length)); chip.prepend(icon('paperclip')); bar.append(chip); }
    bar.append(time, icon('chevron-down')); this.card.append(bar);
  }

  private avatar(name: string): HTMLElement { const n = el('span', 'em-avatar-dot' + (this.message.folder_role === 'sent' ? ' self' : ''), initials(name)); n.setAttribute('aria-hidden', 'true'); return n; }

  private buildOpen(): void {
    const m = this.message, name = senderName(m), head = el('header', 'em-msg-card-head'), main = el('div', 'em-msg-head-main'), block = el('div', 'em-msg-sender-block'), line = el('div', 'em-msg-sender-line'), right = el('div', 'em-msg-head-right'), time = el('time', 'em-msg-head-time', fullDate(m.sent_at));
    const to = m.mail_meta?.to || m.recipients || [], cc = m.mail_meta?.cc || [], bcc = m.mail_meta?.bcc || [], details = el('dl', 'em-msg-rcpt-details'), extra = to.length + cc.length - 1;
    const from = m.sender_email && m.sender_email !== name ? name + ' <' + m.sender_email + '>' : name;
    line.append(this.person(from, 'em-msg-sender-name'), this.badge);
    const summary = button((extra > 0 ? tr("js.extchat.mail_to_others", to[0] || cc[0] || '', extra) : tr("js.extchat.to") + ': ' + (to[0] || cc[0] || '–')), () => { show(details, !!details.hidden); summary.setAttribute('aria-expanded', String(!details.hidden)); }, 'em-msg-rcpt-summary');
    summary.append(icon('chevron-down')); summary.setAttribute('aria-expanded', 'false'); details.hidden = true;
    for (const [key, values] of [[tr("js.extchat.from"), [from]], [tr("js.extchat.to"), to], [tr("js.extchat.cc"), cc]] as const) if (values.length) {
      const row = el('dd', 'em-person-list'); row.append(...values.slice(0, 12).map(value => this.person(value)));
      // A large recipient list stays text beyond the first chips, even when disclosed.
      if (values.length > 12) {
        const rest = el('span', 'em-person-rest'); rest.hidden = true;
        const more = button(tr("js.extchat.more") + ' (' + (values.length - 12) + ')', () => { rest.textContent = values.slice(12).join(', '); rest.hidden = false; more.hidden = true; }, 'em-link-btn');
        row.append(more, rest);
      }
      details.append(el('dt', '', key), row);
    }
    for (const [key, value] of [[tr("js.extchat.bcc"), bcc.join(', ')], [tr("js.extchat.mail_sent_at"), fullDate(m.sent_at)]] as const) if (value) details.append(el('dt', '', key), el('dd', '', value));
    time.dateTime = m.sent_at; block.append(line, summary); right.append(time, this.star);
    if (this.view.canCompose) for (const [kind, glyph, text] of [['reply', 'reply', tr("js.extchat.reply")], ['reply-all', 'reply-all', tr("js.extchat.mail_reply_all")], ['forward', 'forward', tr("js.extchat.mail_forward")]] as const) this.replies.push(iconButton(glyph, text, () => this.view.compose(kind, this.thread, this.message.ext_msg_id), 'em-msg-' + kind));
    const copyLabel = tr("js.extchat.mail_copy_html"), copyStatus = el('span', 'em-copy-status');
    const copyBtn = iconButton('copy', copyLabel, () => { void this.copyFeedback?.trigger(() => exportMessageHTML(this.message), copyText); }, 'em-msg-copy-html');
    this.copyFeedback = new CopyFeedback({ status: copyStatus, button: copyBtn, copiedLabel: tr("js.extchat.mail_copied"), failedLabel: tr("js.extchat.mail_copy_failed"), idleLabel: copyLabel, active: () => this.active && this.host.isConnected });
    right.append(...this.replies, copyBtn, copyStatus);
    right.append(this.toggleButton(iconButton('chevron-up', tr("js.extchat.mail_collapse"), () => this.view.toggle(this.thread, this.message.ext_msg_id), 'em-msg-collapse')));
    main.append(this.avatar(name), block, right); head.append(main, details);
    this.body.append(this.frame ? this.frame.host : renderBody(m.text_md || m.plain_fallback || '', '', this.view.ctx));
    if (m.attachments?.length) this.body.append(this.attachments(m.attachments)); this.card.append(head, this.body);
  }

  private person(text: string, className = ''): HTMLElement { const menu = new PersonMenu(text, this.view, className); this.people.push(menu); return menu.host; }

  private attachments(rows: readonly Attachment[]): HTMLElement {
    const bar = el('div', 'em-attach-bar'); bar.setAttribute('role', 'group'); bar.setAttribute('aria-label', tr("js.extchat.mail_attachments"));
    for (const a of rows) {
      const url = attachmentURL(a, this.view.plugin, this.view.workspace, this.message.ext_msg_id), external = !!url && !url.startsWith('/'), name = a.filename || a.url || tr("js.extchat.mail_attachment"), chip = el(url ? 'a' : 'span', 'em-attach-chip' + (external ? ' external' : ''));
      if (url) { const link = chip as HTMLAnchorElement; link.href = url; if (external) { link.target = '_blank'; link.rel = 'noopener noreferrer'; } else link.download = a.filename || ''; }
      chip.title = external ? tr("js.extchat.mail_attachment_external") : url ? name : tr("js.extchat.mail_attachment_missing");
      const dot = name.lastIndexOf('.'); chip.append(el('span', 'em-att-ext', external ? '↗' : dot > 0 ? name.slice(dot + 1, dot + 5) : 'file'), el('span', 'em-att-name', name)); if (a.size_bytes) chip.append(el('span', 'em-att-size', byteText(a.size_bytes)));
      bar.append(chip);
    }
    return bar;
  }
}

// Bodies can be large and updates are frequent, so each message is serialized once.
const contents = new WeakMap<MailMessage, string>();
function content(m: MailMessage): string { let text = contents.get(m); if (text === undefined) contents.set(m, text = JSON.stringify({ ...m, is_unread: false, is_starred: false, server_state: '', size_bytes: 0 })); return text; }

/** Shared Copy thread HTML button and transient status for inline and split readers. */
class ThreadCopyControl {
  readonly button: HTMLButtonElement; readonly status = el('span', 'em-copy-status');
  private readonly feedback: CopyFeedback; private messages: readonly MailMessage[] = [];

  constructor() {
    const text = tr("js.extchat.mail_copy_thread_html");
    this.button = button('', () => { void this.feedback.trigger(() => exportThreadHTML(this.messages), copyText); }, 'em-tb-btn em-copy-thread-html');
    this.button.append(icon('copy'), el('span', '', text)); this.button.title = text; this.button.setAttribute('aria-label', text);
    this.feedback = new CopyFeedback({ status: this.status, button: this.button, copiedLabel: tr("js.extchat.mail_copied"), failedLabel: tr("js.extchat.mail_copy_failed"), idleLabel: text, active: () => this.button.isConnected });
    this.button.hidden = true; this.status.hidden = true;
  }

  update(messages: readonly MailMessage[], visible: boolean): void {
    this.messages = messages; show(this.button, visible); show(this.status, visible);
    if (!visible) this.feedback.clear();
  }
  clear(): void { this.feedback.clear(); }
  dispose(): void { this.feedback.dispose(); }
}

/** Messages of one thread with a single action bar, inside a row or in the reader pane. */
export class ThreadBody {
  readonly host = el('div', 'em-tree-indented-body'); readonly end = el('div', 'em-thread-end'); readonly cards = new Map<string, MessageCard>(); readonly thread: string;
  private readonly rows = el('div', 'em-msg-list'); private readonly list = new KeyedList<MailMessage>(this.rows); private readonly bar = el('div', 'em-tree-action-bar'); private readonly note = el('div', 'em-thread-note'); private readonly noteText = el('span');
  private readonly view: ReaderHost; private readonly inline: boolean; private readonly copyThread: ThreadCopyControl | null; private active = false; private last = ''; private readonly aiNote = el('span', 'em-mini-chip em-ai-excluded', tr("js.extchat.mail_ai_excluded"));

  constructor(view: ReaderHost, thread: string, inline: boolean) {
    this.view = view; this.thread = thread; this.inline = inline; this.copyThread = inline ? new ThreadCopyControl() : null; this.host.dataset.thread = thread; this.end.setAttribute('aria-hidden', 'true');
    this.note.append(this.noteText, button(tr("js.extchat.retry"), () => view.retry(thread), 'ec-button em-thread-retry')); this.note.setAttribute('role', 'status');
    this.bar.setAttribute('role', 'group'); this.bar.setAttribute('aria-label', tr("js.extchat.mail_thread_actions"));
    const act = (name: string, text: string, kind: ReplyKind): HTMLButtonElement => { const b = button('', () => view.compose(kind, thread, this.last), 'em-tb-btn em-act-' + kind); b.append(icon(name), el('span', '', text)); return b; };
    if (view.canCompose) {
      this.bar.append(act('reply', tr("js.extchat.reply"), 'reply'), act('reply-all', tr("js.extchat.mail_reply_all"), 'reply-all'), act('forward', tr("js.extchat.mail_forward"), 'forward'));
      if (inline) this.bar.append(el('span', 'em-tb-sep'), ...assistButtons(view, thread, () => this.last), this.aiNote);
    }
    if (this.copyThread) this.bar.append(this.copyThread.button, this.copyThread.status);
    if (inline) this.bar.append(button(tr("js.extchat.mail_collapse"), () => view.collapse(thread), 'em-link-btn em-tree-collapse-link'));
    this.host.append(this.note, this.rows, this.bar, this.end);
  }

  update(messages: readonly MailMessage[] | undefined, open: readonly string[], error: string, aiAllowed: boolean): void {
    const rows = messages || [], shown = new Set(open), depth = new Map<string, number>(); this.last = rows.at(-1)?.ext_msg_id || ''; show(this.aiNote, !aiAllowed);
    for (const m of rows) { const parent = m.in_reply_to ? depth.get(m.in_reply_to) : undefined; depth.set(m.ext_msg_id, parent === undefined ? 0 : Math.min(2, parent + 1)); }
    show(this.note, !!error || !rows.length); setText(this.noteText, error || (messages ? tr("js.extchat.mail_thread_gone") : tr("js.extchat.mail_loading"))); setData(this.note, 'state', error ? 'error' : messages ? 'gone' : 'loading'); show(this.note.lastElementChild as HTMLElement, !!error || !!messages);
    show(this.bar, rows.length > 0); this.copyThread?.update(rows, rows.length >= 2);
    this.list.update(rows, m => m.ext_msg_id, m => {
      this.cards.get(m.ext_msg_id)?.dispose(); const card = new MessageCard(this.view, this.thread, m, shown.has(m.ext_msg_id), depth.get(m.ext_msg_id) || 0); this.cards.set(m.ext_msg_id, card); card.setActive(this.active); return card.host;
      // Read, star and server state change in place: rebuilding would reload the body.
    }, m => [Number(shown.has(m.ext_msg_id)), depth.get(m.ext_msg_id), content(m)].join(' '));
    for (const [id, card] of this.cards) if (!this.list.nodes.has(id)) { card.dispose(); this.cards.delete(id); }
    const alone = this.inline && rows.length === 1;
    for (const m of rows) { const card = this.cards.get(m.ext_msg_id)!; card.sync(m); card.setReplies(!alone); }
  }

  setActive(active: boolean): void { this.active = active; if (!active) this.copyThread?.clear(); for (const card of this.cards.values()) card.setActive(active); }
  dispose(): void { this.copyThread?.dispose(); for (const card of this.cards.values()) card.dispose(); this.cards.clear(); this.host.remove(); }
}

function assistButtons(view: ReaderHost, thread: string, last: () => string): HTMLButtonElement[] {
  const handoff = button(tr("js.extchat.mail_handoff"), () => view.compose('reply', thread, last(), 'handoff'), 'em-handoff-btn'), draft = button('✦ ' + tr("js.extchat.mail_ai_draft"), () => view.compose('reply', thread, last(), 'ai'), 'em-ai-draft-cta');
  handoff.title = tr("js.extchat.mail_handoff_hint"); draft.title = tr("js.extchat.mail_ai_draft_hint"); return [handoff, draft];
}

/** Offers the way to the end of a body taller than its scroller. An observer reports it, so nothing listens to scrolling. */
export class JumpPill {
  readonly host: HTMLButtonElement; private readonly scroller: HTMLElement; private starts: IntersectionObserver | null = null; private ends: IntersectionObserver | null = null;
  private readonly parts = new Map<Element, Element>(); private readonly over = new Set<Element>(); private readonly below = new Set<Element>(); private target: Element | null = null;
  constructor(scroller: HTMLElement, text: string) { this.scroller = scroller; this.host = button('↓ ' + text, () => this.target?.scrollIntoView({ block: 'end' }), 'em-jump-pill'); this.host.hidden = true; }

  track(parts: ReadonlyMap<Element, Element>): void {
    if (typeof IntersectionObserver !== 'function') return;
    // Only the part under the upper third counts as the one being read.
    this.starts ??= new IntersectionObserver(entries => { for (const e of entries) if (e.isIntersecting) this.over.add(e.target); else this.over.delete(e.target); this.render(); }, { root: this.scroller, rootMargin: '0px 0px -66% 0px' });
    this.ends ??= new IntersectionObserver(entries => { for (const e of entries) if (!e.isIntersecting && !!e.rootBounds && e.boundingClientRect.top >= e.rootBounds.bottom) this.below.add(e.target); else this.below.delete(e.target); this.render(); }, { root: this.scroller });
    for (const [start, end] of this.parts) if (parts.get(start) !== end) { this.starts.unobserve(start); this.ends.unobserve(end); this.parts.delete(start); this.over.delete(start); this.below.delete(end); }
    for (const [start, end] of parts) if (!this.parts.has(start)) { this.parts.set(start, end); this.starts.observe(start); this.ends.observe(end); }
    this.render();
  }
  stop(): void { this.starts?.disconnect(); this.ends?.disconnect(); this.starts = this.ends = null; this.parts.clear(); this.over.clear(); this.below.clear(); this.render(); }
  private render(): void { this.target = [...this.parts].find(([start, end]) => this.over.has(start) && this.below.has(end))?.[1] || null; show(this.host, !!this.target); }
}

export interface ReaderPaneHost extends ReaderHost { neighbour(step: -1 | 1): void; hasNeighbour(step: -1 | 1): boolean; expandAll(thread: string, open: boolean): void }

/** The split reader: a heading over the selected thread. */
export class ReaderPane {
  readonly host = el('section', 'em-reader-pane'); readonly scroll = el('div', 'em-reader-scroll'); readonly jump = new JumpPill(this.scroll, tr("js.extchat.mail_jump_latest")); body: ThreadBody | null = null;
  private readonly view: ReaderPaneHost; private readonly top = el('div', 'em-reader-top-bar'); private readonly subject = el('h2', 'em-reader-subject'); private readonly folder = el('span', 'em-reader-chip'); private readonly count = el('span', 'em-reader-chip em-num'); private readonly excluded = el('span', 'em-reader-chip ai-warn', tr("js.extchat.mail_ai_excluded"));
  private readonly badge = localBadge(); private readonly prev: HTMLButtonElement; private readonly next: HTMLButtonElement; private readonly all: HTMLButtonElement; private readonly copyThread = new ThreadCopyControl(); private readonly empty = el('div', 'em-empty-state'); private allOpen = false; private last = ''; private active = false;

  constructor(view: ReaderPaneHost) {
    this.view = view; this.host.setAttribute('aria-label', tr("js.extchat.mail_reader")); this.prev = iconButton('arrow-up', tr("js.extchat.mail_previous"), () => view.neighbour(-1), 'em-reader-prev'); this.next = iconButton('arrow-down', tr("js.extchat.mail_next"), () => view.neighbour(1), 'em-reader-next');
    this.all = button('', () => { if (this.body) view.expandAll(this.body.thread, !this.allOpen); }, 'ec-button em-reader-expand-all');
    const row = el('div', 'em-reader-top-row'), meta = el('div', 'em-reader-meta-row'), actions = el('div', 'em-reader-actions-cluster');
    row.append(this.subject, this.prev, this.next); actions.append(this.all, this.copyThread.button, this.copyThread.status); if (view.canCompose) { const thread = (): string => this.body?.thread || ''; for (const [i, mode] of (['handoff', 'ai'] as const).entries()) { const b = assistButtons(view, '', () => '')[i]!; b.onclick = () => view.compose('reply', thread(), this.last, mode); actions.append(b); } }
    meta.append(this.folder, this.count, this.badge, this.excluded, actions); this.top.append(row, meta); this.empty.append(icon('mail-open'), el('strong', '', tr("js.extchat.mail_pick"))); this.host.append(this.top, this.scroll, this.jump.host);
  }

  update(thread: string, messages: readonly MailMessage[] | undefined, open: readonly string[], error: string, info: { subject: string; folder: string; aiAllowed: boolean }): void {
    if (this.body?.thread !== thread) { this.copyThread.clear(); this.body?.dispose(); this.body = thread ? new ThreadBody(this.view, thread, false) : null; this.body?.setActive(this.active); this.scroll.replaceChildren(this.body ? this.body.host : this.empty); }
    show(this.top, !!thread); if (!this.body) { this.copyThread.update([], false); this.jump.track(new Map()); return; }
    const rows = messages || []; this.last = rows.at(-1)?.ext_msg_id || ''; this.allOpen = rows.length > 0 && rows.every(m => open.includes(m.ext_msg_id));
    setText(this.subject, info.subject || tr("js.extchat.no_subject")); setText(this.folder, info.folder); setText(this.count, tr("js.extchat.mail_message_count", rows.length)); show(this.count, rows.length > 0); show(this.badge, rows.length > 0 && rows.every(localCopy)); show(this.excluded, !info.aiAllowed);
    show(this.all, rows.length > 1); setText(this.all, this.allOpen ? tr("js.extchat.mail_collapse_all") : tr("js.extchat.mail_expand_all"));
    this.copyThread.update(rows, rows.length >= 2);
    for (const [b, step] of [[this.prev, -1], [this.next, 1]] as const) { const off = !this.view.hasNeighbour(step); if (b.disabled !== off) b.disabled = off; }
    this.body.update(messages, open, error, info.aiAllowed); if (this.active) this.jump.track(new Map([[this.body.host, this.body.end]]));
  }
  setActive(active: boolean): void { this.active = active; if (!active) this.copyThread.clear(); this.body?.setActive(active); if (!active) this.jump.stop(); }
  dispose(): void { this.copyThread.dispose(); this.jump.stop(); this.body?.dispose(); this.body = null; this.host.remove(); }
}
