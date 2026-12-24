import { unescapeText } from './wsext-render.ts';
import { el, holdButton, query, tr } from './api.ts';
import type { Conversation, Drawer, LiveEvent, Runtime } from './api.ts';
import { tabs } from './capabilities.ts';
import type { Tab } from './capabilities.ts';
import { detailMode, eventWork } from './state.ts';
import { rail } from './rail.ts';
import { ChatView } from './chat-view.ts';
import type { RoomPane } from './chat-view.ts';
import type { ControllerHub } from './controller-contract.ts';
import { authenticate, inspectCapabilities, renameDrawer } from './controller-dialogs.ts';
import { EphemeralLines } from './controller-ephemeral.ts';
import { cardBar, ControllerHeader, serviceState } from './controller-header.ts';
import type { ExtHost, HeaderState, ServiceState } from './controller-header.ts';
import { revealMessage } from './controller-messages.ts';
import { ViewResidency } from './controller-residency.ts';
import { MailRailShortcuts } from './mail-rail-shortcuts.ts';
import { MailView } from './mail-view.ts';
import { MailDraftStore } from './mail-draft-store.ts';
import type { MailState } from './mail-list-model.ts';
import { ContactsOrgView, profile } from './contacts-org-view.ts';
import { SearchView } from './search-view.ts';
import type { NoticeTarget } from './notifications.ts';
import { captureView, restoreView } from './snapshot.ts';
import type { DockHandle, DockKind, DockMenuItem } from '../lib/global-docking-contract.ts';
import type { RenderContext } from './wsext-render.ts';

export type { ControllerHub, SyncSource } from './controller-contract.ts';
export { serviceOnline, statusLabel, syncIssueName } from './controller-header.ts';
export type { ExtHost } from './controller-header.ts';
export { cleanSnapshotCap } from './controller-residency.ts';

type View = ChatView | MailView | ContactsOrgView | SearchView;

// Below this width Chat shows either the room list or the timeline.
export const narrowChatWidth = 540;

export function errorText(e: unknown): string { return e instanceof Error && e.message || String(e); }

const roomView = (view: View | undefined): view is ChatView => view instanceof ChatView;
const noNeeds = () => ({ runtime: false, rooms: false, messages: false, proposals: false, drafts: false });

// One controller per drawer_id owns its root, runtime, views and drafts,
// whichever host shows it. Hosts move the same root. While no host shows it,
// its views collapse into memory-only snapshots.
export class TargetController implements DockHandle {
  readonly root = el('section', 'tk-dr-sheet ec-sheet');
  readonly main = el('div', 'ec-main'); readonly head: ControllerHeader;
  readonly viewSlot = el('div', 'ec-view-slot'); readonly error = el('div', 'ec-error');
  readonly hub: ControllerHub; readonly id: string; readonly kind: DockKind;
  readonly views = new Map<Tab, View>(); readonly residency: ViewResidency;
  drawer: Drawer; runtime: Runtime | null = null; workspace: string; tab: Tab; caps = new Set<string>(); rooms: Conversation[] = [];
  host: ExtHost | null = null; leased = false; granted = false; active = false; loaded = false; running = false; disposed = false;
  width = 0; signature = ''; navSignature = '';
  // Every async result checks the epoch: it changes when the views it was for go away.
  epoch = 0; generation = 0; roomGeneration = 0; loading = false; roomRead: Promise<void> = Promise.resolve();
  // A direct message the server opened, waiting for a list that has it and for this view to be shown.
  opening = '';
  // The last action that failed, until a load works. Failed reads are sync issues of the hub.
  problem = '';
  needs = noNeeds(); size: ResizeObserver | null = null;
  // One element for the life of the controller: the rail around it is rebuilt.
  readonly shortcuts = new MailRailShortcuts();
  readonly ephemeral = new EphemeralLines(() => this.active, () => this.currentRoom());

  constructor(hub: ControllerHub, drawer: Drawer) {
    this.hub = hub; this.drawer = drawer; this.id = drawer.drawer_id;
    // Capability tabs never change the identity a card is saved under.
    this.kind = drawer.domain === 'mail' ? 'ext-mail' : 'ext-chat';
    this.workspace = drawer.workspace_ext_id || ''; this.tab = drawer.domain;
    this.root.dataset.drawerId = this.id; this.root.dataset.detailMode = 'overlay'; this.root.tabIndex = -1;
    this.root.setAttribute('aria-label', drawer.label || tr("js.extchat.client"));
    this.root.addEventListener('ec-detail-closed', () => { this.settle(); });
    this.residency = new ViewResidency(workspace => new MailDraftStore(hub.api, this.drawer.plugin_id, workspace), () => this.workspace);
    this.head = new ControllerHeader(this.root, {
      state: () => this.headerState(), active: () => this.active, moved: () => this.syncDrawer(),
      selectWorkspace: workspace => this.selectWorkspace(workspace), sync: () => { void this.sync(); },
      rename: () => renameDrawer(hub.api, this.drawer, () => hub.reload()), inspect: () => inspectCapabilities(this.caps),
      authenticate: challenge => authenticate(hub.api, this.drawer.plugin_id, challenge, async () => { await hub.reload(); this.needs.runtime = true; await this.flush(); }),
      dock: () => hub.dock(this), float: () => hub.float(this), close: () => hub.close(this), remove: () => { void hub.remove(this); },
    });
    this.root.append(this.head.host, this.error, this.main);
  }

  // Owned by the parts above, and still reached through the controller.
  get chrome(): HTMLElement { return this.head.chrome; }
  get moving(): boolean { return this.head.moving; }
  get draftStores(): Map<string, MailDraftStore> { return this.residency.draftStores; }
  get mailStates(): Map<string, MailState> { return this.residency.mailStates; }

  hasUnsavedDrafts(): boolean {
    for (const view of this.views.values()) if (roomView(view) && view.hasUnsavedDrafts()) return true;
    return this.residency.hasUnsavedDrafts();
  }
  mail(): MailView | null { const view = this.views.get('mail'); return view instanceof MailView ? view : null; }
  syncShortcuts(): void { this.shortcuts.update(this.tab === 'mail' ? this.mail() : null); }
  settle(): void { this.currentRoom()?.settle(); if (this.tab === 'mail') this.mail()?.settle(); }
  drafts(workspace: string): MailDraftStore { return this.residency.drafts(workspace); }
  currentRoom(): RoomPane | null { const view = this.views.get(this.tab); return roomView(view) ? view.pane : null; }

  // --- host and activity -----------------------------------------------------
  attach(host: ExtHost): void {
    this.setLease(false); if (this.host?.body !== host.body) this.head.leaveBar();
    this.host = host; this.root.dataset.host = host.mode === 'global' ? 'global' : 'drawer';
    const { body } = host;
    if (this.root.parentElement !== body) {
      if (body.moveBefore && body.isConnected && this.root.isConnected) body.moveBefore(this.root, null);
      else body.append(this.root);
    }
    this.renderHeader();
  }
  setLease(leased: boolean): void { this.leased = leased; this.syncActive(); }
  // The core resumes a view once. Closing the sheet suspends it early, so
  // reopening before the core lets go has to know the grant still stands.
  setGranted(granted: boolean): void { this.granted = granted; this.setLease(granted); }
  syncActive(): void {
    const active = !this.disposed && this.leased && !!this.host && this.hub.pageVisible;
    if (active === this.active) return;
    this.active = active;
    if (active) { this.syncDrawer(); this.head.recoverFocus(); this.observe(); } else this.suspend();
  }
  // The first size arrives with the first layout, so Chat knows whether its
  // timeline is on screen before it loads or reads anything.
  observe(): void {
    if (typeof ResizeObserver !== 'function') { this.resize(this.root.getBoundingClientRect().width); return; }
    this.size = new ResizeObserver(entries => { for (const entry of entries) this.resize(entry.contentRect.width); });
    this.size.observe(this.root);
  }
  resize(width: number): void {
    if (!this.active || width <= 0) return;
    if (width !== this.width) {
      this.width = width; this.root.dataset.width = String(Math.round(width));
      const mode = detailMode(width), split = mode === 'split' && this.root.dataset.detailMode !== mode;
      this.root.dataset.detailMode = mode;
      const chat = this.views.get('chat'); if (chat instanceof ChatView) chat.setNarrow(width < narrowChatWidth);
      if (split) this.settle();
      this.hub.resized(this);
    }
    if (!this.running) { this.running = true; this.resume(); }
  }
  resume(): void {
    if (!this.loaded) { void this.start(); return; }
    const view = this.views.get(this.tab);
    view?.setActive(true); this.ephemeral.render();
    // Reactivation already reloads the selected room and its proposals.
    if (roomView(view) || view instanceof MailView) this.needs.messages = this.needs.proposals = this.needs.drafts = false;
    void this.flush();
  }
  suspend(): void {
    this.running = this.head.stranded = false; this.size?.disconnect(); this.size = null; this.ephemeral.stop();
    this.views.get(this.tab)?.setActive(false);
    if (this.loading) { this.generation++; this.loading = false; this.needs.runtime = true; }
  }
  async start(): Promise<void> {
    const epoch = this.epoch; await this.load();
    if (epoch !== this.epoch || !this.active || !this.loaded || !this.views.size) return;
    if (this.opening) await this.flush();
    if (epoch === this.epoch && this.active) void this.sync();
  }
  // Leaves the host's DOM empty and keeps drafts, selection and scroll in memory.
  sleep(): void {
    this.setLease(false);
    const focused = document.activeElement; // Blurring first ends an IME composition cleanly.
    if (focused instanceof HTMLElement && this.root.contains(focused)) focused.blur();
    this.retireViews(); this.epoch++; this.generation++; this.loaded = false; this.loading = false; this.signature = this.opening = '';
    this.runtime = null; this.rooms = []; this.needs = noNeeds(); this.width = 0; this.navSignature = '';
    this.problem = this.error.textContent = ''; this.head.clear(); this.main.replaceChildren();
  }
  retireViews(): void {
    for (const [tab, view] of this.views) {
      view.setActive(false);
      if (roomView(view) && !this.disposed) this.residency.keepSnapshot(view.options.workspace, tab, captureView(view));
      if (view instanceof MailView && !this.disposed) this.residency.keepMail(view.options.workspace, view.capture());
      view.dispose();
    }
    this.views.clear(); this.syncShortcuts(); this.viewSlot.replaceChildren(); this.ephemeral.clear();
  }
  discard(): void { this.setLease(false); for (const view of this.views.values()) view.dispose(); this.views.clear(); this.syncShortcuts(); this.residency.discard(); this.viewSlot.replaceChildren(); }
  dispose(): void {
    if (this.disposed) return;
    this.setLease(false); this.disposed = true; this.epoch++; this.generation++;
    this.discard(); this.ephemeral.clear(); this.head.leaveBar(); this.root.remove(); this.host = null;
  }
  focus(): void { if (!this.root.contains(document.activeElement)) this.root.focus({ preventScroll: true }); }
  // Escape closes the last detail that is on screen, not one behind the other Chat pane.
  closeDetail(): boolean {
    const shown = [...this.root.querySelectorAll<HTMLButtonElement>('.ec-detail-close')].filter(b => b.getClientRects().length > 0);
    const last = shown.at(-1); last?.click(); return !!last;
  }

  // --- data --------------------------------------------------------------------
  update(drawer: Drawer): void {
    this.drawer = drawer; this.syncDrawer();
  }
  // Hidden views catch up when shown. During a move the header has to wait:
  // replacing the focused button would cancel the move.
  syncDrawer(): void {
    if (!this.active) return;
    this.renderError(); if (this.moving) return;
    const label = this.drawer.label || tr("js.extchat.client");
    if (this.root.getAttribute('aria-label') !== label) this.root.setAttribute('aria-label', label);
    this.renderHeader();
  }
  noticesChanged(): void { this.syncDrawer(); for (const view of this.views.values()) if (view instanceof ChatView) view.noticesChanged(); }
  // The room is on screen right now, not merely selected behind another tab.
  showing(target: NoticeTarget): boolean {
    const view = this.views.get('chat');
    return this.active && this.tab === 'chat' && this.drawer.plugin_id === target.plugin && this.workspace === target.workspace &&
      view instanceof ChatView && view.paneVisible() && view.pane?.options.room.conversation_ext_id === target.room;
  }
  // From a notification. The room waits until this view is shown and loaded.
  openRoom(target: NoticeTarget): void {
    const switching = this.loaded && this.workspace !== target.workspace;
    if (switching) this.selectWorkspace(target.workspace); else this.workspace = target.workspace;
    // A switch opens the room itself once the new workspace is loaded.
    this.opening = target.room; if (!switching) void this.flush();
  }
  invalidate(kind?: string, event?: LiveEvent): void {
    if (!this.host) return;
    if (!kind || !event) { this.needs = { runtime: true, rooms: true, messages: true, proposals: true, drafts: true }; return; }
    // Mail shows counts for every folder, so an event for any of them matters.
    const room = this.tab === 'mail' ? String(event.payload.conversation_ext_id ?? event.payload.conv_id ?? '') : this.currentRoom()?.options.room.conversation_ext_id || '';
    const work = eventWork(kind, event, { plugin: this.drawer.plugin_id, workspace: this.workspace, room });
    this.needs.runtime ||= work.runtime; this.needs.rooms ||= work.rooms; this.needs.messages ||= work.messages; this.needs.proposals ||= work.proposals;
  }
  async flush(): Promise<void> {
    if (!this.active || !this.running || !this.loaded) return;
    const { runtime, rooms, messages, proposals, drafts } = this.needs, before = this.views.get(this.tab), { opening } = this; this.needs = noNeeds();
    // Rooms alone cannot tell that a failed load works again.
    const full = runtime || rooms && !!this.hub.syncIssue(this.id, 'load');
    try {
      if (full) await this.load();
      // Only a list requested after the message was opened is sure to have it.
      if (opening || (rooms && !full)) await this.loadRooms();
      if (opening && opening === this.opening && this.active && this.running) { this.showOpened(); return; }
      const view = this.views.get(this.tab);
      if (!this.active || view !== before) return;
      if (view instanceof MailView) { if (runtime || rooms || messages) view.refresh(); if (drafts) view.refreshDrafts(); return; }
      if (!roomView(view)) return;
      if (messages) view.refresh(); else if (proposals) void view.pane?.proposals();
    } catch (e) { if (opening) { this.opening = ''; this.setProblem(errorText(e)); } else this.hub.setSyncIssue(this.id, 'load', errorText(e)); }
  }
  // Without a mail view nothing is lost: showing one reads the drafts again.
  onDraft(kind: string, event: LiveEvent): void {
    const p = event.payload, workspace = p.workspace_ext_id ?? p.workspace_id;
    if (event.plugin_id && event.plugin_id !== this.drawer.plugin_id || !p.refetch && workspace !== this.workspace) return;
    this.mail()?.onDraftEvent(kind, p);
  }
  reason(runtime: Runtime): string {
    const { drawer } = this, plugin = this.hub.plugins().find(p => p.plugin_id === drawer.plugin_id);
    if (drawer.workspace_removed || (drawer.workspace_ext_id && !runtime.workspaces.some(w => w.workspace_ext_id === drawer.workspace_ext_id))) return "js.extchat.workspace_removed";
    if (!plugin?.capabilities_known) return "js.extchat.unknown_until_started";
    if (!this.caps.has(drawer.domain)) return "js.extchat.unsupported";
    return runtime.workspaces.length ? '' : "js.extchat.no_workspaces";
  }
  showUnavailable(key: string): void {
    this.retireViews(); this.signature = this.navSignature = ''; if (!this.moving) this.renderHeader();
    const note = el('div', 'ec-empty');
    note.append(el('p', '', tr(key)), holdButton(tr("js.extchat.remove_drawer"), () => { void this.hub.remove(this); }));
    this.main.replaceChildren(note);
  }
  async load(): Promise<void> {
    const gen = ++this.generation, { api } = this.hub, { drawer } = this; this.loading = true;
    try {
      if (this.hub.missing(this.id)) { this.loaded = true; this.showUnavailable("js.extchat.unavailable"); return; }
      const runtime = await api.call<Runtime>(api.plugin(drawer.plugin_id) + '/workspaces');
      if (gen !== this.generation) return;
      runtime.workspaces ||= []; this.runtime = runtime; this.caps = new Set(runtime.capabilities || []); this.setProblem('');
      if (!drawer.workspace_ext_id && !runtime.workspaces.some(w => w.workspace_ext_id === this.workspace)) this.workspace = runtime.workspaces[0]?.workspace_ext_id || '';
      const reason = this.reason(runtime);
      if (reason) { this.loaded = true; this.hub.setSyncIssue(this.id, 'load', ''); this.showUnavailable(reason); return; }
      this.syncDrawer();
      const signature = JSON.stringify([this.workspace, [...this.caps].sort(), runtime.limits]);
      if (signature !== this.signature) { this.retireViews(); this.signature = signature; }
      if (!tabs(this.caps).includes(this.tab)) this.tab = tabs(this.caps)[0]!;
      await this.loadRooms(); if (gen !== this.generation) return;
      this.loaded = true; this.hub.setSyncIssue(this.id, 'load', ''); this.showTab(this.tab);
    } catch (e) {
      if (gen !== this.generation) return;
      // A failed revalidation keeps views that are already usable.
      this.loaded = true; this.hub.setSyncIssue(this.id, 'load', errorText(e)); if (!this.views.size) this.showUnavailable("js.extchat.unavailable");
    } finally { if (gen === this.generation) this.loading = false; }
  }
  // Overlapping reads settle together on the newest list, so whoever waits
  // here never continues with rooms older than its own request.
  async loadRooms(): Promise<void> {
    const { epoch } = this; let read = this.readRooms(); this.roomRead = read;
    for (;;) {
      try { await read; } catch (e) { if (epoch === this.epoch && read === this.roomRead) throw e; }
      if (epoch !== this.epoch || read === this.roomRead) return;
      read = this.roomRead;
    }
  }
  async readRooms(): Promise<void> {
    const { api } = this.hub, { epoch, workspace } = this, gen = ++this.roomGeneration;
    const result = await api.call<{ conversations: Conversation[] }>(api.plugin(this.drawer.plugin_id) + '/conversations' + query({ workspace_id: workspace }));
    if (epoch !== this.epoch || workspace !== this.workspace || gen !== this.roomGeneration) return;
    // Hidden while reading: leave the DOM alone and read again when shown.
    if (!this.active) { this.needs.rooms = true; return; }
    this.rooms = result.conversations || [];
    for (const view of this.views.values()) if (roomView(view)) view.update(this.rooms);
  }
  async sync(): Promise<void> {
    const { api } = this.hub, { epoch } = this;
    try {
      await api.call(api.plugin(this.drawer.plugin_id) + '/sync-now', 'POST', { workspace_id: this.workspace });
      if (epoch !== this.epoch) return;
      await this.hub.reload(); if (epoch !== this.epoch) return;
      this.needs.runtime = this.needs.messages = true; await this.flush();
    } catch (e) { if (epoch === this.epoch) this.hub.setSyncIssue(this.id, 'load', errorText(e)); }
  }
  selectWorkspace(workspace: string): void {
    if (workspace === this.workspace) return;
    this.retireViews(); this.hub.releaseDirectory(this.drawer.plugin_id, this.workspace, this);
    this.epoch++; this.workspace = workspace; this.signature = this.opening = ''; void this.start();
  }

  // --- rendering ---------------------------------------------------------------
  service(): ServiceState { return serviceState(this.drawer, this.runtime, !!this.hub.syncIssue(this.id, 'load')); }
  setProblem(text: string): void { this.problem = text; this.renderError(); }
  // While the service is up, the amber status alone tells of a sync issue.
  renderError(): void {
    const text = [...new Set([this.problem, this.service().online ? '' : this.hub.syncIssue(this.id)])].filter(Boolean).join('\n');
    if (this.error.textContent !== text) this.error.textContent = text;
  }
  headerState(): HeaderState {
    const { hub, id, drawer, workspace } = this, docked = this.host?.mode === 'global', all = this.runtime?.workspaces || [];
    return {
      drawer, workspace, choices: !drawer.workspace_ext_id && all.length > 1 ? all : [], service: this.service(), issue: hub.syncIssue(id),
      notices: this.kind === 'ext-chat' ? hub.notices : undefined, docked, dockable: !docked && hub.canDock(id), bar: cardBar(this.host), cardMenu: hub.cardMenu,
    };
  }
  menuItems(docked = true): DockMenuItem[] { return this.head.menuItems(docked); }
  renderHeader(): void { if (this.loaded || this.runtime) this.head.render(); }
  showTab(tab: Tab): void {
    if (!this.runtime || !tabs(this.caps).includes(tab)) return;
    const previous = this.views.get(this.tab); this.tab = tab;
    const nav = JSON.stringify([tabs(this.caps), tab]);
    if (nav !== this.navSignature) {
      this.navSignature = nav; const next = rail(this.caps, tab, t => this.showTab(t), this.shortcuts.nodes);
      // Replacing only the rail keeps the attached view's scroll and focus.
      if (this.viewSlot.parentElement === this.main) this.main.firstElementChild!.replaceWith(next); else this.main.replaceChildren(next, this.viewSlot);
    }
    const view = this.views.get(tab) || this.createView(tab);
    if (view !== previous) previous?.setActive(false);
    if (view.host.parentElement !== this.viewSlot) this.viewSlot.replaceChildren(view.host);
    view.setActive(this.active); this.syncShortcuts(); this.settle(); this.ephemeral.render();
  }
  searchMail(text: string): void {
    this.showTab('search'); const search = this.views.get('search'); if (search instanceof SearchView) void search.search(text, 'mail');
  }
  createView(tab: Tab): View {
    const { api } = this.hub, { workspace, caps } = this, plugin = this.drawer.plugin_id;
    const openDM = (ids: string[]): void => { void this.openDM(ids); };
    let view: View;
    if (tab === 'chat' || tab === 'mail') {
      const mailText = (id: string): string => { for (const messages of this.mail()?.listing.details.values() || []) { const hit = messages.find(m => m.ext_msg_id === id); if (hit) return hit.plain_fallback || ''; } return ''; };
      const ctx: RenderContext = {
        plugin, mention: id => profile(api, plugin, workspace, id, caps, openDM, this.viewSlot, text => this.searchMail(text)),
        channel: id => { this.showTab('chat'); const chat = this.views.get('chat'); if (chat instanceof ChatView) chat.pick(id); },
        quote: id => { void this.jump(id); },
        snippet: id => unescapeText(this.currentRoom()?.rows.find(m => m.ext_msg_id === id)?.plain_fallback || mailText(id)),
      };
      if (tab === 'mail') {
        const mail = new MailView({ api, plugin, workspace, ctx, store: this.drafts(workspace), canSend: caps.has('send'), state: this.residency.mailStates.get(workspace), onSearchAll: text => this.searchMail(text), onRail: () => this.syncShortcuts(), onSync: (source, error) => this.hub.setSyncIssue(this.id, source, error || '') });
        this.residency.mailStates.delete(workspace); this.views.set(tab, mail); return mail;
      }
      const options = {
        api, plugin, workspace, caps, limits: this.runtime?.limits || {}, ctx, ...(this.hub.notices ? { notices: this.hub.notices } : {}), selected: () => this.ephemeral.render(),
        sent: (m: { client_msg_id: string }) => { this.residency.settle(m.client_msg_id, [...this.views.values()].filter(roomView)); if (!this.disposed) { this.needs.rooms = true; void this.hub.reload(); void this.flush(); } },
      };
      const rooms = new ChatView(options), saved = this.residency.snapshot(workspace, tab);
      rooms.setNarrow(this.width > 0 && this.width < narrowChatWidth);
      // Rebuild suspended: only the room that ends up on screen may load.
      rooms.setActive(false); rooms.update(this.rooms);
      if (saved) { restoreView(rooms, saved); this.residency.dropSnapshot(workspace, tab); }
      view = rooms;
    } else if (tab === 'search') {
      view = new SearchView(api, plugin, workspace, caps, (m, domain) => {
        this.showTab(domain === 'mail' || this.kind === 'ext-mail' || m.mail_meta ? 'mail' : 'chat'); const target = this.views.get(this.tab);
        if (target instanceof MailView) { void this.revealMail(target, m); return; }
        if (roomView(target)) target.pick(m.conversation_ext_id); void this.jump(m.ext_msg_id);
      }, { domain: this.kind === 'ext-mail' ? 'mail' : 'chat' });
    } else view = new ContactsOrgView(api, plugin, workspace, caps, !caps.has('user_directory'), openDM, text => this.searchMail(text));
    this.views.set(tab, view); return view;
  }
  async revealMail(view: MailView, m: { conversation_ext_id: string; thread_root_id?: string; ext_msg_id: string }): Promise<void> {
    this.setProblem(''); const found = await view.reveal(m.conversation_ext_id, m.thread_root_id || m.ext_msg_id, m.ext_msg_id);
    if (!found && this.active && this.tab === 'mail' && this.views.get('mail') === view) this.setProblem(tr("js.extchat.message_not_loaded"));
  }
  async jump(id: string): Promise<void> {
    const pane = this.currentRoom(); if (!pane) return;
    if (!await revealMessage(pane, id, () => this.active && this.currentRoom() === pane)) this.setProblem(tr("js.extchat.message_not_loaded"));
  }
  async openDM(ids: string[]): Promise<void> {
    if (!this.caps.has('open_dm')) return;
    const { api } = this.hub, { epoch } = this;
    try {
      const result = await api.call<{ conversation: { conv_id: string } }>(api.plugin(this.drawer.plugin_id) + '/conversations/open-dm', 'POST', { workspace_id: this.workspace, ext_user_ids: ids });
      if (epoch !== this.epoch) return;
      this.opening = result.conversation.conv_id; await this.flush();
    } catch (e) { if (epoch === this.epoch) this.setProblem(errorText(e)); }
  }
  // A room the list does not have is never picked: that would select another one.
  showOpened(): void {
    // A load still running has no views yet; start() opens the room after it.
    if (!this.views.size && this.loading) return;
    const id = this.opening; this.opening = ''; if (!this.views.size) return;
    this.showTab('chat'); const chat = this.views.get('chat');
    if (chat instanceof ChatView && chat.rooms.some(c => c.conversation_ext_id === id)) chat.pick(id);
  }
  onEphemeral(event: LiveEvent): void { this.ephemeral.receive(event, { plugin: this.drawer.plugin_id, workspace: this.workspace, caps: this.caps }); }
}
