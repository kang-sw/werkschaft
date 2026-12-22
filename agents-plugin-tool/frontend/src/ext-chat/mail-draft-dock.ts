import { button, el, holdButton, icon, tr } from './api.ts';
import { byteText } from './mail-archive-trim.ts';
import { draftPrompt, hostedSession, prefillSession } from './mail-draft-handoff.ts';
import type { DraftScope } from './mail-draft-handoff.ts';
import type { DraftEntry, MailDraftAttachment, MailDraftSeed, MailDraftStore } from './mail-draft-store.ts';
import { draftFields, lineDiff, recipientChanges, recipientFields, sameField } from './mail-draft-text.ts';
import type { DraftField } from './mail-draft-text.ts';
import type { MailFolder } from './mail-list-model.ts';
import { KeyedList } from './state.ts';

export type ComposeMode = 'human' | 'handoff' | 'ai';
type Input = HTMLInputElement | HTMLTextAreaElement;
interface TabNode { main: HTMLButtonElement; origin: HTMLElement; label: HTMLElement; dot: HTMLElement; close: HTMLButtonElement }
interface Notice { text: string; alert: boolean; action?: { label: string; run(): void } }

const diffLineCap = 400, previewCap = 2000, instructionCap = 2000;
const show = (node: HTMLElement, visible: boolean): void => { if (node.hidden === visible) node.hidden = !visible; };
const setText = (node: HTMLElement, text: string): void => { if (node.textContent !== text) node.textContent = text; };
const setTitle = (node: HTMLElement, text: string): void => { if (node.title !== text) node.title = text; };
const setAttr = (node: HTMLElement, name: string, value: string): void => { if (node.getAttribute(name) !== value) node.setAttribute(name, value); };
/** Rebuilds a block only when what it shows changed, so focus inside it survives. */
function rebuild(node: HTMLElement, signature: string, build: () => Element[]): void { if (node.dataset.signature === signature) return; node.dataset.signature = signature; node.replaceChildren(...build()); }
const fieldLabel = (field: DraftField): string => field === 'to' ? tr("js.extchat.to") : field === 'cc' ? tr("js.extchat.cc") : field === 'bcc' ? tr("js.extchat.bcc") : field === 'subject' ? tr("js.extchat.subject") : tr("js.extchat.mail_draft_body");
const draftLabel = (e: DraftEntry): string => e.text('subject').trim() || e.text('to').trim() || tr("js.extchat.mail_draft_untitled");
const originMark = (e: DraftEntry): string => e.summary.origin === 'ai' ? '✦' : '✎';

/**
 * Draft tab strip and the composer panel above it. It starts inactive. The
 * store keeps every draft, so disposing the dock loses nothing.
 *
 * CSS hooks: .em-draft-area (host) holds .em-draft-notice, .em-draft-dock-scrim,
 * .em-draft-composer-panel, .em-draft-menu and .em-draft-dock. The panel and
 * menu sit above .em-draft-dock, which must keep its height and position.
 * Tab: .em-draft-tab(.active) > .em-draft-tab-main > .em-draft-tab-origin(.ai),
 * .em-draft-tab-label, .em-draft-tab-dot; then .em-draft-tab-close.
 */
export class MailDraftDock {
  readonly host = el('div', 'em-draft-area');
  private readonly store: MailDraftStore; private readonly onSent: () => void; private readonly canSend: boolean; private readonly unsubscribe: () => void;
  private active = false; private disposed = false; private expanded = false; private selected = ''; private wanted = ''; private menu: '' | 'tabs' | 'drafts' = '';
  private notice: Notice | null = null; private composing: Input | null = null; private shown = ''; private bccFor = ''; private readonly creatingSeeds = new Set<string>();
  private focusField: DraftField | 'auto' | '' = ''; private folders: readonly MailFolder[] = [];

  private readonly noticeBar = el('div', 'em-draft-notice'); private readonly noticeText = el('span', 'em-draft-notice-text'); private readonly noticeAction = button('', () => { const action = this.notice?.action; this.say(null); action?.run(); }, 'ec-button em-draft-notice-action');
  private readonly scrim = el('div', 'em-draft-dock-scrim'); private readonly panel = el('section', 'em-draft-composer-panel'); private readonly menuHost = el('div', 'em-draft-menu'); private readonly strip = el('footer', 'em-draft-dock');
  private readonly menuTitle = el('div', 'em-draft-menu-title'); private readonly menuRows = el('div', 'em-draft-menu-rows'); private readonly menuEmpty = el('p', 'ec-empty'); private readonly menuList = new KeyedList<DraftEntry>(this.menuRows);
  private readonly tabsHost = el('div', 'em-draft-tabs-scroll'); private readonly tabs = new KeyedList<DraftEntry>(this.tabsHost); private readonly tabNodes = new Map<string, TabNode>();
  private readonly overflow = button('', () => this.toggleMenu('tabs'), 'em-draft-overflow-btn'); private readonly toggle = button('', () => this.expand(!this.expanded), 'em-ibtn em-draft-expand-btn');
  private observer: IntersectionObserver | null = null; private readonly observed = new Set<Element>(); private readonly clipped = new Set<Element>();

  private readonly origin = el('span', 'em-comp-origin-ico'); private readonly summary = el('span', 'em-comp-summary-text');
  private readonly excluded = el('span', 'em-mini-chip em-ai-excluded em-comp-ai-excluded');
  private readonly privacy = button('', () => { void this.togglePrivacy(); }, 'em-privacy-toggle-pill'); private readonly undoButton = button(tr("js.extchat.mail_draft_undo"), () => { void this.store.undo(this.selected); }, 'em-undo-pill-btn'); private readonly saved = el('span', 'em-comp-saved-hint');
  private readonly problem = el('div', 'em-comp-error'); private readonly problemText = el('span'); private readonly problemAction = button('', () => this.recover(), 'ec-button em-comp-error-action'); private readonly unlockButton = button(tr("js.extchat.mail_send_unlock"), () => this.store.unlock(this.selected), 'ec-button em-comp-unlock');
  private readonly conflict = el('div', 'em-draft-conflict'); private readonly inputs = new Map<DraftField, Input>(); private readonly rows = new Map<DraftField, HTMLElement>();
  private readonly banner = el('div', 'em-ai-filled-banner'); private readonly bannerUndo = button(tr("js.extchat.mail_draft_undo"), () => { void this.store.undo(this.selected); }, 'ec-button em-ai-filled-undo');
  private readonly coauthor = el('div', 'em-ai-coauthor-bar'); private readonly locked = el('div', 'em-ai-coauthor-locked'); private readonly lockedText = el('span'); private readonly enable = button(tr("js.extchat.mail_draft_link"), () => { void this.linkHere(); }, 'ec-button em-ai-coauthor-enable');
  private readonly ask = el('div', 'em-ai-ask'); private readonly askInput = el('input', 'em-ai-prompt-input'); private readonly askButtons: HTMLButtonElement[] = [];
  private readonly diff = el('div', 'em-ai-diff-card'); private readonly attachments = el('div', 'em-comp-attach-row'); private readonly picker = el('input', 'em-comp-file-input');
  private readonly attach = button(tr("js.extchat.attach"), () => this.picker.click(), 'ec-button em-comp-attach-btn'); private readonly bccButton = button(tr("js.extchat.bcc"), () => this.toggleBcc(), 'ec-button em-comp-bcc-btn');
  private readonly remove: HTMLButtonElement; private readonly saveButton = button(tr("js.extchat.save"), () => this.store.save(this.selected), 'ec-button em-comp-save-btn'); private readonly sendButton = button(tr("js.extchat.send"), () => { if (this.canSend) void this.store.send(this.selected); }, 'ec-button primary em-comp-send-btn');

  private readonly dismissMenu = (event: Event): void => { const at = event.target as Node; if (!this.menuHost.contains(at) && !this.overflow.contains(at)) this.closeMenu(); };

  constructor(store: MailDraftStore, canSend: boolean, onSent: () => void) {
    this.store = store; this.canSend = canSend; this.onSent = onSent;
    this.remove = holdButton(tr("js.extchat.mail_draft_delete"), () => { void this.store.remove(this.selected); }); this.remove.className += ' em-comp-delete-btn';
    this.buildStrip(); this.buildPanel(); this.buildMenu();
    this.noticeBar.append(this.noticeText, this.noticeAction, button(tr("js.extchat.close"), () => this.say(null), 'em-ibtn em-draft-notice-close'));
    this.host.append(this.noticeBar, this.scrim, this.panel, this.menuHost, this.strip);
    for (const node of [this.noticeBar, this.scrim, this.panel, this.menuHost, this.strip]) node.hidden = true;
    this.scrim.onclick = () => this.expand(false);
    this.unsubscribe = store.subscribe({ change: () => this.render(), sent: () => this.onSent() });
  }

  // ---- Controller contract ----

  setActive(active: boolean): void {
    if (this.disposed || active === this.active) return;
    this.active = active;
    if (active) { void this.store.refresh(); this.render(); return; }
    this.store.flush(); this.composing = null; this.closeMenu(); this.unobserve();
  }

  refresh(): void { if (this.active) void this.store.refresh(); }

  /** Folders as last read. They only decide whether a linked draft says that its folder is closed to AI. */
  setFolders(folders: readonly MailFolder[]): void { if (this.disposed || folders === this.folders) return; this.folders = folders; this.render(); }

  /** Draft events. While inactive only the wish to open a tab is kept: activation reloads the list. */
  onEvent(kind: string, payload: Record<string, unknown>): void {
    if (this.disposed) return;
    if (kind === 'mail.draft.created' && payload.origin === 'ai' && payload.focus_mode === 'requested' && payload.plugin_id === this.store.plugin && payload.workspace_ext_id === this.store.workspace) this.wanted = String(payload.draft_id || '');
    if (!this.active) return;
    this.store.event(kind, payload); this.render();
  }

  dispose(): void {
    if (this.disposed) return;
    this.setActive(false); this.store.flush(); this.disposed = true; this.unsubscribe(); this.host.replaceChildren(); this.host.remove();
  }

  showDrafts(): void { if (this.disposed) return; if (this.menu !== 'drafts') this.toggleMenu('drafts'); this.refresh(); }

  /** Opens a new private draft. 'handoff' and 'ai' also link it to this page's session and prepare a prompt there. */
  async compose(seed: MailDraftSeed = {}, mode: ComposeMode = 'human'): Promise<void> {
    if (this.disposed) return;
    const session = hostedSession(), key = JSON.stringify([seed, mode]);
    if (mode !== 'human' && !session) { this.say({ text: tr("js.extchat.mail_draft_no_session"), alert: true }); return; }
    // A second click while the first is still being answered means the same draft.
    if (this.creatingSeeds.has(key)) return;
    this.creatingSeeds.add(key); this.say(null);
    let id = '';
    try { id = await this.store.create(seed); }
    catch (error) { this.say({ text: error instanceof Error ? error.message : String(error), alert: true, action: { label: tr("js.extchat.retry"), run: () => { void this.compose(seed, mode); } } }); }
    finally { this.creatingSeeds.delete(key); }
    if (!id || this.disposed) return;
    this.select(id, 'auto');
    if (mode !== 'human' && await this.store.link(id, session)) this.prompt(id, session, mode === 'ai' ? tr("js.extchat.mail_prompt_reply") : tr("js.extchat.mail_prompt_handoff"));
  }

  // ---- Construction ----

  private buildStrip(): void {
    const row = el('div', 'em-draft-tab-strip'), actions = el('div', 'em-draft-strip-actions'), add = button('', () => { void this.compose(); }, 'em-ibtn em-draft-new-btn'), label = tr("js.extchat.mail_draft_new");
    this.strip.setAttribute('aria-label', tr("js.extchat.mail_drafts")); this.tabsHost.setAttribute('role', 'tablist'); this.tabsHost.setAttribute('aria-label', tr("js.extchat.mail_drafts_open"));
    add.append(icon('plus')); add.title = label; add.setAttribute('aria-label', label); this.overflow.hidden = true; this.overflow.setAttribute('aria-haspopup', 'true');
    actions.append(add, this.toggle); row.append(this.tabsHost, this.overflow, actions); this.strip.append(row);
  }

  private buildMenu(): void {
    this.menuHost.setAttribute('role', 'dialog'); this.menuHost.append(this.menuTitle, this.menuRows, this.menuEmpty);
    this.menuHost.onkeydown = event => { if (event.key === 'Escape') { event.stopPropagation(); this.closeMenu(); } };
  }

  private buildPanel(): void {
    const bar = el('div', 'em-comp-status-bar'), title = el('div', 'em-comp-title-summary'), form = el('div', 'em-composer-form'), foot = el('div', 'em-composer-foot'), minimize = button('', () => this.expand(false), 'em-ibtn em-comp-minimize-btn'), minimizeLabel = tr("js.extchat.mail_draft_minimize");
    this.panel.setAttribute('aria-label', tr("js.extchat.mail_draft_composer")); minimize.append(icon('chevron-down')); minimize.title = minimizeLabel; minimize.setAttribute('aria-label', minimizeLabel); this.origin.setAttribute('aria-hidden', 'true'); this.saved.setAttribute('role', 'status');
    title.append(this.origin, this.summary); bar.append(title, this.privacy, this.excluded, this.undoButton, this.saved, minimize);
    this.problem.setAttribute('role', 'alert'); this.problem.append(this.problemText, this.problemAction, this.unlockButton); this.conflict.setAttribute('role', 'alert');
    for (const field of draftFields) {
      if (field === 'body') { const area = el('textarea', 'em-comp-body-area'); area.setAttribute('aria-label', fieldLabel(field)); this.rows.set(field, area); this.wire(field, area); continue; }
      const input = el('input'), row = el('label', 'em-comp-field'); input.type = 'text'; input.autocomplete = 'off';
      row.append(el('span', 'em-comp-field-label', fieldLabel(field)), input); this.rows.set(field, row); this.wire(field, input); form.append(row);
    }
    this.banner.append(el('span', '', tr("js.extchat.mail_draft_ai_filled")), this.bannerUndo); this.buildCoauthor();
    this.picker.type = 'file'; this.picker.multiple = true; this.picker.hidden = true; this.picker.onchange = () => { const files = [...this.picker.files || []]; this.picker.value = ''; if (files.length && this.shown) this.store.upload(this.shown, files); };
    form.append(this.banner, this.coauthor, this.conflict, this.diff, this.attachments, this.inputs.get('body')!);
    foot.append(this.attach, this.picker, this.bccButton, this.remove, el('span', 'em-spacer'), this.saveButton, this.sendButton); this.sendButton.hidden = !this.canSend;
    this.panel.append(bar, this.problem, form, foot);
  }

  private wire(field: DraftField, input: Input): void {
    this.inputs.set(field, input); input.oninput = () => { if (this.shown) this.store.edit(this.shown, field, input.value); };
    input.addEventListener('compositionstart', () => { this.composing = input; });
    input.addEventListener('compositionend', () => { this.composing = null; this.render(); });
  }

  private buildCoauthor(): void {
    const chips = el('div', 'em-ai-prompt-chips'), row = el('form', 'em-ai-prompt-row'), submit = button(tr("js.extchat.mail_ask"), () => { /* The form submits. */ }, 'ec-button em-ai-prompt-submit'), label = tr("js.extchat.mail_ask_label");
    chips.append(el('span', 'em-ai-prompt-label', '✦ ' + label));
    for (const text of [tr("js.extchat.mail_ask_polish"), tr("js.extchat.mail_ask_schedule"), tr("js.extchat.mail_ask_bullets")]) { const chip = button(text, () => { void this.request(text); }, 'em-ai-prompt-chip'); this.askButtons.push(chip); chips.append(chip); }
    this.askInput.type = 'text'; this.askInput.autocomplete = 'off'; this.askInput.maxLength = instructionCap; this.askInput.placeholder = tr("js.extchat.mail_ask_placeholder"); this.askInput.setAttribute('aria-label', label); submit.type = 'submit'; this.askButtons.push(submit);
    row.onsubmit = event => { event.preventDefault(); const text = this.askInput.value.trim(); if (text) void this.request(text); };
    row.append(this.askInput, submit); this.ask.append(chips, row); this.locked.append(this.lockedText, this.enable); this.coauthor.append(this.locked, this.ask);
  }

  // ---- Interaction ----

  private say(notice: Notice | null): void { this.notice = notice; this.render(); }

  private open(): DraftEntry[] { return [...this.store.entries.values()].filter(e => e.open || e.gone); }

  private select(id: string, focus: DraftField | 'auto' | '' = ''): void {
    this.closeMenu(); if (this.selected !== id) { this.selected = id; this.askInput.value = ''; }
    this.expanded = true; this.focusField = focus; this.store.activate(id); this.render();
    if (this.active) this.tabs.nodes.get(id)?.node.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  }

  private expand(expanded: boolean): void {
    if (expanded) { const open = this.open(), id = open.some(e => e.id === this.selected) ? this.selected : open.at(-1)?.id; if (id) this.select(id); return; }
    // The panel is about to be hidden, so focus inside it moves to the button that reopens it.
    const inside = this.panel.contains(document.activeElement); this.expanded = false; this.store.save(this.selected); this.render(); if (inside) this.toggle.focus();
  }

  private toggleMenu(kind: 'tabs' | 'drafts'): void {
    if (this.menu === kind) { this.closeMenu(); return; }
    if (!this.menu) document.addEventListener('pointerdown', this.dismissMenu, true);
    this.menu = kind; this.render();
  }

  private closeMenu(): void {
    if (!this.menu) return;
    document.removeEventListener('pointerdown', this.dismissMenu, true);
    const inside = this.menuHost.contains(document.activeElement); this.menu = ''; show(this.menuHost, false); this.render(); if (inside && !this.strip.hidden) this.toggle.focus();
  }

  private toggleBcc(): void { this.bccFor = this.bccFor === this.selected ? '' : this.selected; this.render(); if (this.bccFor) this.inputs.get('bcc')!.focus(); }

  private async linkHere(): Promise<void> {
    const session = hostedSession(); if (!session) { this.say({ text: tr("js.extchat.mail_draft_no_session"), alert: true }); return; }
    await this.store.link(this.selected, session);
  }

  private async togglePrivacy(): Promise<void> { if (this.store.get(this.selected)?.view?.ai_linked_session_key) await this.store.unlink(this.selected); else await this.linkHere(); }

  private async request(instruction: string): Promise<void> {
    const id = this.selected, session = hostedSession(), e = this.store.get(id); if (!e?.view || e.busy || !session || e.view.ai_linked_session_key !== session) return;
    if (await this.store.persist(id)) this.prompt(id, session, tr("js.extchat.mail_prompt_edit", instruction.slice(0, instructionCap)));
  }

  /** Prepares a prompt naming the draft. The user still sends it, and the mail text stays out of it. */
  private prompt(id: string, session: string, instruction: string): void {
    const view = this.store.get(id)?.view; if (!view || this.disposed) return;
    const scope: DraftScope = { plugin_id: this.store.plugin, workspace_id: this.store.workspace, draft_id: id, source_conversation_ext_id: view.source_conversation_ext_id, reply_thread_id: view.reply_thread_id, in_reply_to: view.in_reply_to };
    // The page may have moved to another session since the draft was linked.
    if (prefillSession(session, draftPrompt(instruction, scope))) { this.askInput.value = ''; this.say({ text: tr("js.extchat.mail_prompt_ready"), alert: false }); }
    else this.say({ text: tr("js.extchat.mail_prompt_refused"), alert: true });
  }

  private recover(): void {
    const e = this.store.get(this.selected); if (!e) return;
    if (e.gone) void this.store.recreate(e.id).then(id => { if (id && !this.disposed) this.select(id); });
    else if (e.sendRevision) void this.store.checkSend(e.id);
    else if (e.edits.size) this.store.save(e.id);
    else { e.error = ''; void this.store.load(e.id); }
  }

  // ---- Rendering ----

  private render(): void {
    if (this.disposed || !this.active) return;
    if (this.wanted && this.store.buried(this.wanted)) this.wanted = '';
    // Switching drafts would cancel an unfinished composition, so a requested draft waits for it.
    if (this.wanted && !this.composing && this.store.get(this.wanted)) {
      const id = this.wanted, at = document.activeElement; this.wanted = '';
      this.select(id, !at || at === document.body || this.host.contains(at) ? 'body' : ''); return;
    }
    const open = this.open();
    if (!open.some(e => e.id === this.selected)) { this.selected = open.at(-1)?.id || ''; if (!this.selected) this.expanded = false; else if (this.expanded) this.store.activate(this.selected); }
    const e = this.store.get(this.selected), expanded = this.expanded && !!e;
    this.renderNotice(); this.renderTabs(open, expanded); this.renderMenu(open);
    show(this.scrim, expanded); show(this.panel, expanded);
    if (!e || !expanded) { this.shown = ''; return; }
    if (!e.view && !e.loading && !e.error) void this.store.load(e.id);
    this.renderPanel(e);
  }

  private renderNotice(): void {
    const { notice } = this, text = notice?.text || (this.open().length || this.menu ? '' : this.store.error); show(this.noticeBar, !!text); if (!text) return;
    setAttr(this.noticeBar, 'role', notice && !notice.alert ? 'status' : 'alert'); setText(this.noticeText, text); show(this.noticeAction, !!notice?.action); setText(this.noticeAction, notice?.action?.label || '');
  }

  private renderTabs(open: readonly DraftEntry[], expanded: boolean): void {
    show(this.strip, open.length > 0);
    this.tabs.update(open, e => e.id, e => this.buildTab(e.id), () => '');
    for (const id of [...this.tabNodes.keys()]) if (!this.tabs.nodes.has(id)) this.tabNodes.delete(id);
    for (const e of open) {
      const node = this.tabNodes.get(e.id)!, tab = this.tabs.nodes.get(e.id)!.node, active = expanded && e.id === this.selected, label = draftLabel(e), ai = e.summary.origin === 'ai';
      const kind = ai ? tr("js.extchat.mail_draft_by_ai") : tr("js.extchat.mail_draft_by_human"), dot = e.pending ? tr("js.extchat.mail_draft_has_diff") : e.summary.has_notice_dot && !e.noticed && !active ? tr("js.extchat.mail_draft_unseen") : '';
      tab.classList.toggle('active', active); tab.classList.toggle('unsaved', e.dirty); setAttr(node.main, 'aria-selected', String(active));
      setText(node.origin, originMark(e)); node.origin.classList.toggle('ai', ai); setText(node.label, label); setTitle(node.main, label + ' · ' + kind + (active ? ' · ' + tr("js.extchat.mail_draft_minimize") : ''));
      show(node.dot, !!dot); setTitle(node.dot, dot); setAttr(node.dot, 'aria-label', dot); node.close.disabled = e.sendRevision > 0 || e.busy === 'send';
    }
    const label = expanded ? tr("js.extchat.mail_draft_minimize") : tr("js.extchat.mail_draft_expand"); setTitle(this.toggle, label); setAttr(this.toggle, 'aria-label', label); setAttr(this.toggle, 'aria-expanded', String(expanded));
    rebuild(this.toggle, String(expanded), () => [icon(expanded ? 'chevron-down' : 'chevron-up')]);
    this.observe(); setText(this.overflow, tr("js.extchat.mail_draft_tabs", open.length));
  }

  private buildTab(id: string): HTMLElement {
    const tab = el('div', 'em-draft-tab'), main = button('', () => { if (this.expanded && this.selected === id) this.expand(false); else this.select(id); }, 'em-draft-tab-main'), close = button('×', () => { void this.store.setOpen(id, false); }, 'em-draft-tab-close');
    const origin = el('span', 'em-draft-tab-origin'), label = el('span', 'em-draft-tab-label'), dot = el('span', 'em-draft-tab-dot'), closeLabel = tr("js.extchat.mail_draft_close");
    main.setAttribute('role', 'tab'); origin.setAttribute('aria-hidden', 'true'); dot.setAttribute('role', 'img'); close.title = closeLabel; close.setAttribute('aria-label', closeLabel); tab.dataset.draft = id;
    main.append(origin, label, dot); tab.append(main, close); this.tabNodes.set(id, { main, origin, label, dot, close }); return tab;
  }

  // Tabs cut off by the strip bring up the overflow menu. An observer reports them without a layout read.
  private observe(): void {
    if (typeof IntersectionObserver !== 'function') return;
    this.observer ??= new IntersectionObserver(entries => {
      for (const entry of entries) if (entry.intersectionRatio < 0.98 && this.observed.has(entry.target)) this.clipped.add(entry.target); else this.clipped.delete(entry.target);
      show(this.overflow, this.clipped.size > 0);
    }, { root: this.tabsHost, threshold: [0, 0.98] });
    const nodes = new Set<Element>([...this.tabs.nodes.values()].map(n => n.node));
    for (const node of [...this.observed]) if (!nodes.has(node)) { this.observer.unobserve(node); this.observed.delete(node); this.clipped.delete(node); }
    for (const node of nodes) if (!this.observed.has(node)) { this.observed.add(node); this.observer.observe(node); }
    if (!this.clipped.size) show(this.overflow, false);
  }

  private unobserve(): void { this.observer?.disconnect(); this.observer = null; this.observed.clear(); this.clipped.clear(); }

  private renderMenu(open: readonly DraftEntry[]): void {
    show(this.menuHost, !!this.menu); if (!this.menu) { if (this.menuList.nodes.size) this.menuList.update([], e => e.id, () => el('div')); return; }
    const all = this.menu === 'drafts', rows = all ? [...this.store.entries.values()].sort((a, b) => a.summary.updated_at < b.summary.updated_at ? 1 : -1) : open;
    const title = all ? tr("js.extchat.mail_drafts_saved") : tr("js.extchat.mail_drafts_open"); setText(this.menuTitle, title); setAttr(this.menuHost, 'aria-label', title);
    this.menuList.update(rows, e => e.id, e => {
      const row = button('', () => this.select(e.id), 'em-draft-menu-row' + (e.id === this.selected ? ' active' : '')), at = new Date(e.summary.updated_at);
      row.append(el('span', 'em-draft-tab-origin' + (e.summary.origin === 'ai' ? ' ai' : ''), originMark(e)), el('span', 'em-draft-menu-label', draftLabel(e)));
      if (all && !Number.isNaN(at.getTime())) row.append(el('small', 'em-draft-menu-date', at.toLocaleString()));
      if (all && e.open) row.append(el('small', 'em-draft-menu-open', tr("js.extchat.mail_draft_is_open")));
      if (e.pending || e.summary.has_notice_dot && !e.noticed) row.append(el('span', 'em-draft-tab-dot'));
      return row;
    }, e => JSON.stringify([draftLabel(e), e.summary.updated_at, e.open, e.pending, e.summary.has_notice_dot && !e.noticed, e.id === this.selected, all]));
    show(this.menuEmpty, !rows.length); setText(this.menuEmpty, this.store.error || (this.store.loaded ? tr("js.extchat.mail_drafts_none") : tr("js.extchat.mail_draft_loading")));
  }

  private renderPanel(e: DraftEntry): void {
    const { view } = e, session = hostedSession(), linked = view?.ai_linked_session_key || '', here = !!linked && linked === session, frozen = !view || e.sendRevision > 0 || e.busy === 'apply' || e.busy === 'undo' || e.busy === 'send' || e.busy === 'delete', still = frozen || e.gone || !!e.busy;
    setText(this.origin, originMark(e)); this.origin.classList.toggle('ai', e.summary.origin === 'ai');
    const label = draftLabel(e), to = e.text('to').trim(), summary = to && to !== label ? label + ' · ' + to : label; setText(this.summary, summary); setTitle(this.summary, summary);
    this.privacy.classList.toggle('linked', !!linked); this.privacy.classList.toggle('private', !linked); setText(this.privacy, !linked ? '🔒 ' + tr("js.extchat.mail_draft_private") : '🔗 ' + (here ? tr("js.extchat.mail_draft_linked") : tr("js.extchat.mail_draft_linked_other")));
    setTitle(this.privacy, linked ? tr("js.extchat.mail_draft_unlink_hint") : session ? tr("js.extchat.mail_draft_link_hint") : tr("js.extchat.mail_draft_no_session")); this.privacy.disabled = still || !linked && !session;
    // Linking alone does not open the folder: the session is refused until a person allows it there.
    const folder = here ? this.folders.find(f => f.folder_ext_id === view?.source_conversation_ext_id) : undefined, closed = !!folder && !folder.agent_read_opt_in, hint = closed ? tr("js.extchat.mail_ai_excluded") + ' · ' + folder.name : '';
    show(this.excluded, closed); setText(this.excluded, hint); setTitle(this.excluded, hint);
    const filled = view?.last_edited_by === 'ai' && !e.edits.size; show(this.banner, filled); show(this.bannerUndo, e.undoable); show(this.undoButton, e.undoable && !filled); this.undoButton.disabled = this.bannerUndo.disabled = still;
    setText(this.saved, e.busy === 'send' ? tr("js.extchat.sending") : !view ? tr("js.extchat.mail_draft_loading") : e.gone ? '' : e.work > 0 ? tr("js.extchat.mail_draft_saving") : e.dirty ? tr("js.extchat.mail_draft_unsaved") : tr("js.extchat.mail_draft_saved"));
    const problem = e.error || (e.gone ? tr("js.extchat.mail_draft_gone") : ''); show(this.problem, !!problem); setText(this.problemText, problem);
    setText(this.problemAction, e.gone ? tr("js.extchat.mail_draft_recreate") : e.sendRevision ? tr("js.extchat.mail_send_check") : tr("js.extchat.retry")); this.problemAction.disabled = !!e.busy; show(this.unlockButton, e.sendRevision > 0 && !e.busy);
    this.renderConflict(e); this.renderFields(e, frozen);
    show(this.locked, !here); show(this.ask, here); setText(this.lockedText, linked ? tr("js.extchat.mail_draft_linked_other_note") : tr("js.extchat.mail_draft_private_note")); show(this.enable, !!session); this.enable.disabled = still; for (const ask of this.askButtons) ask.disabled = still;
    this.renderDiff(e, still); this.renderAttachments(e, still);
    this.attach.disabled = still; this.saveButton.disabled = still || !e.edits.size; this.remove.disabled = !!e.busy || e.sendRevision > 0; this.sendButton.disabled = !this.canSend || !e.sendable; setAttr(this.bccButton, 'aria-pressed', String(!this.rows.get('bcc')!.hidden));
  }

  private renderFields(e: DraftEntry, frozen: boolean): void {
    const fresh = this.shown !== e.id; if (fresh) { this.shown = e.id; if (this.bccFor !== e.id) this.bccFor = ''; }
    show(this.rows.get('bcc')!, !!e.text('bcc').trim() || this.bccFor === e.id || document.activeElement === this.inputs.get('bcc'));
    for (const [field, input] of this.inputs) {
      if (input.readOnly !== frozen) input.readOnly = frozen;
      const text = e.text(field), focused = document.activeElement === input;
      // Text being composed belongs to the input method until it is committed.
      if (!fresh && (input === this.composing || input.value === text || focused && sameField(field, input.value, text))) continue;
      const start = input.selectionStart ?? 0, end = input.selectionEnd ?? 0; input.value = text;
      if (focused && !fresh) input.setSelectionRange(Math.min(start, text.length), Math.min(end, text.length));
    }
    if (!this.focusField || !e.view) return;
    const field = this.focusField === 'auto' ? !e.text('to').trim() ? 'to' : !e.text('subject').trim() ? 'subject' : 'body' : this.focusField, input = this.inputs.get(field)!; this.focusField = ''; input.focus();
    // A reply is written above the quoted mail.
    if (field === 'body') input.setSelectionRange(0, 0);
  }

  private renderConflict(e: DraftEntry): void {
    const fields = e.gone ? [] : e.conflicts; show(this.conflict, fields.length > 0);
    rebuild(this.conflict, JSON.stringify([e.id, e.busy, fields.map(f => [f, e.saved(f)])]), () => {
      if (!fields.length) return [];
      const actions = el('div', 'em-draft-conflict-actions'), mine = button(tr("js.extchat.mail_conflict_mine"), () => this.store.resolve(e.id, true)), theirs = button(tr("js.extchat.mail_conflict_theirs"), () => this.store.resolve(e.id, false)); mine.disabled = theirs.disabled = !!e.busy; actions.append(mine, theirs);
      return [el('strong', '', tr("js.extchat.mail_draft_conflict")), ...fields.map(f => { const row = el('div', 'em-draft-conflict-field'), text = e.saved(f); row.append(el('span', 'em-comp-field-label', fieldLabel(f)), el('pre', '', text.length > previewCap ? text.slice(0, previewCap) + '…' : text)); return row; }), actions];
    });
  }

  private renderDiff(e: DraftEntry, still: boolean): void {
    const view = e.view, pending = e.gone ? undefined : view?.pending_ai, fresh = e.diffFresh; show(this.diff, !!pending);
    rebuild(this.diff, pending && view ? JSON.stringify([e.id, view.revision, pending.base_revision, fresh, still]) : '', () => {
      if (!pending || !view) return [];
      const head = el('div', 'em-ai-diff-head'), lines = el('div', 'em-ai-diff-lines'), out: HTMLElement[] = [head];
      const discard = button(tr("js.extchat.mail_diff_discard"), () => { void this.store.discard(e.id); }, 'ec-button em-ai-diff-discard'), apply = button(tr("js.extchat.mail_diff_apply"), () => { void this.store.apply(e.id); }, 'ec-button primary em-ai-diff-apply'); discard.disabled = still; apply.disabled = still || !fresh;
      head.append(el('strong', '', '✦ ' + tr("js.extchat.mail_diff_title")), el('small', '', (pending.summary || '').slice(0, previewCap)), discard, apply);
      if (!fresh) out.push(el('p', 'em-ai-diff-stale', tr("js.extchat.mail_diff_stale")));
      const changes = recipientFields.map(f => ({ field: f, ...recipientChanges(view[f] || [], pending[`proposed_${f}`] || []) })).filter(c => c.added.length || c.removed.length);
      if (changes.length || pending.recipient_changed) {
        const warning = el('div', 'em-ai-rcpt-diff-warn'); warning.setAttribute('role', 'note'); warning.append(el('strong', '', '⚠ ' + tr("js.extchat.mail_diff_recipients")));
        for (const c of changes) { const row = el('div', 'em-rcpt-diff-line'); row.append(el('strong', '', fieldLabel(c.field)), ...c.added.map(a => el('span', 'em-rcpt-chip-add', '+ ' + a)), ...c.removed.map(a => el('span', 'em-rcpt-chip-del', '- ' + a))); warning.append(row); }
        out.push(warning);
      }
      if (pending.proposed_subject !== view.subject) { const row = el('div', 'em-ai-subject-diff'); row.append(el('strong', '', tr("js.extchat.subject")), el('span', 'em-rcpt-chip-del', '- ' + view.subject), el('span', 'em-rcpt-chip-add', '+ ' + pending.proposed_subject)); out.push(row); }
      const all = lineDiff(view.body, pending.proposed_body); lines.setAttribute('role', 'group'); lines.setAttribute('aria-label', tr("js.extchat.mail_diff_body"));
      for (const line of all.slice(0, diffLineCap)) lines.append(el('div', 'em-diff-line' + (line.kind === 'ctx' ? '' : ' ' + line.kind), (line.kind === 'add' ? '+ ' : line.kind === 'del' ? '- ' : '  ') + line.text));
      if (all.length > diffLineCap) lines.append(el('div', 'em-diff-more', tr("js.extchat.mail_diff_more", all.length - diffLineCap)));
      out.push(lines); return out;
    });
  }

  private renderAttachments(e: DraftEntry, still: boolean): void {
    const refs = e.view?.attachments || []; show(this.attachments, refs.length + e.uploads.length > 0);
    rebuild(this.attachments, JSON.stringify([e.id, still, refs, e.uploads.map(u => [u.key, u.state, u.error])]), () => [
      ...refs.map((ref: MailDraftAttachment) => this.pill(ref.filename || ref.url || '', ref.size_bytes, still, () => this.store.removeAttachment(e.id, ref))),
      ...e.uploads.map(u => {
        const failed = u.state === 'failed', extra = [el('span', 'em-comp-att-state', failed ? u.error : tr("js.extchat.mail_attachment_uploading"))];
        if (failed) extra.push(button(tr("js.extchat.retry"), () => this.store.retryUpload(e.id, u.key), 'em-comp-att-retry'));
        const pill = this.pill(u.file.name, u.file.size, false, () => this.store.dropUpload(e.id, u.key), extra); pill.dataset.state = u.state; return pill;
      }),
    ]);
  }

  private pill(name: string, size: number | undefined, disabled: boolean, drop: () => void, extra: HTMLElement[] = []): HTMLElement {
    const pill = el('span', 'em-comp-att-pill'), remove = button('×', drop, 'em-comp-att-remove'), label = tr("js.extchat.mail_attachment_remove", name); remove.title = label; remove.setAttribute('aria-label', label); remove.disabled = disabled;
    pill.append(icon('paperclip'), el('span', 'em-comp-att-name', name)); if (size) pill.append(el('span', 'em-comp-att-size', byteText(size))); pill.append(...extra, remove); return pill;
  }
}
