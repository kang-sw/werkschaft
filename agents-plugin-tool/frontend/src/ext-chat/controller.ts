import { unescapeText } from './wsext-render.ts';
import { button, el, field, holdButton, icon, query, report, tr } from './api.ts';
import type { Challenge, ChatAPI, Conversation, Drawer, LiveEvent, Plugin, Runtime } from './api.ts';
import { tabs } from './capabilities.ts';
import type { Tab } from './capabilities.ts';
import { detailMode, eventWork } from './state.ts';
import { rail } from './rail.ts';
import { ChatView } from './chat-view.ts';
import type { RoomPane } from './chat-view.ts';
import { MailView } from './mail-view.ts';
import { MailDraftStore } from './mail-draft-store.ts';
import type { MailSource, MailState } from './mail-list-model.ts';
import { ContactsOrgView, profile } from './contacts-org-view.ts';
import { SearchView } from './search-view.ts';
import { accentSelect } from './popover-add.ts';
import type { NoticePrefs, NoticeState, NoticeTarget } from './notifications.ts';
import { captureView, restoreView } from './snapshot.ts';
import type { ViewSnapshot } from './snapshot.ts';
import type { DockHandle, DockHost, DockKind, DockMenuItem } from '../lib/global-docking-contract.ts';
import type { RenderContext } from './wsext-render.ts';

type View = ChatView | MailView | ContactsOrgView | SearchView;
export type ExtHost = Pick<DockHost, 'mode' | 'body'>;

// Below this width Chat shows either the room list or the timeline.
export const narrowChatWidth = 540;
// Clean views of other workspaces and tabs kept per target. Drafts never count.
export const cleanSnapshotCap = 4;

const statusKeys: Record<string, string> = {
  connected: "js.extchat.online", syncing: "js.extchat.connecting", rate_limited: "js.extchat.offline",
  reauth_required: "js.extchat.reauth", running: "js.extchat.online", ready: "js.extchat.online",
  authenticated: "js.extchat.online", stopped: "js.extchat.stopped", error: "js.extchat.offline",
  failed: "js.extchat.offline", starting: "js.extchat.connecting", needs_auth: "js.extchat.reauth",
  pending: "js.extchat.reauth", unauthenticated: "js.extchat.reauth",
};
const statusKey = (status: string, auth: string): string => {
  const down = ['stopped', 'error', 'rate_limited', 'starting'].includes(status);
  return statusKeys[down ? status : auth] || statusKeys[status] || "js.extchat.online";
};
export function statusLabel(status: string, auth: string): string { return tr(statusKey(status, auth)); }
export function serviceOnline(status: string, auth: string): boolean { return statusKey(status, auth) === "js.extchat.online"; }
export function syncIssueName(): string { return tr("js.extchat.sync_issue"); }
export function errorText(e: unknown): string { return e instanceof Error && e.message || String(e); }

// The reads that keep a drawer current. Each failure lasts until the same one
// works again. 'load' covers the runtime, the rooms and a requested sync.
export type SyncSource = 'load' | 'drawers' | MailSource;

// What one target needs from its document hub.
export interface ControllerHub {
  readonly api: ChatAPI;
  readonly pageVisible: boolean;
  readonly notices?: NoticePrefs;
  plugins(): readonly Plugin[];
  missing(id: string): boolean;
  canDock(id: string): boolean;
  // The gallery lists a docked view's menuItems() in the card's own menu.
  readonly cardMenu: boolean;
  // Why one source, or any of them, cannot be read. Empty while all can.
  syncIssue(id: string, source?: SyncSource): string;
  setSyncIssue(id: string, source: SyncSource, text: string): void;
  reload(): Promise<void>;
  close(controller: TargetController): void;
  dock(controller: TargetController): Promise<unknown>;
  float(controller: TargetController): Promise<unknown>;
  remove(controller: TargetController): Promise<void>;
  resized(controller: TargetController): void;
  releaseDirectory(plugin: string, workspace: string, except: TargetController): void;
}

const roomView = (view: View | undefined): view is ChatView => view instanceof ChatView;
const noNeeds = () => ({ runtime: false, rooms: false, messages: false, proposals: false, drafts: false });

// One controller per drawer_id owns its root, runtime, views and drafts,
// whichever host shows it. Hosts move the same root. While no host shows it,
// its views collapse into memory-only snapshots.
export class TargetController implements DockHandle {
  readonly root = el('section', 'tk-dr-sheet ec-sheet');
  readonly header = el('header', 'ec-header'); readonly main = el('div', 'ec-main');
  // The header controls while a card's own title bar carries them.
  readonly chrome = el('span', 'ec-dock-chrome');
  readonly viewSlot = el('div', 'ec-view-slot'); readonly error = el('div', 'ec-error');
  readonly hub: ControllerHub; readonly id: string; readonly kind: DockKind;
  readonly views = new Map<Tab, View>(); readonly snapshots = new Map<string, ViewSnapshot>();
  // Mail keeps its drafts and its look by workspace. Both outlive the view.
  readonly draftStores = new Map<string, MailDraftStore>(); readonly mailStates = new Map<string, MailState>();
  drawer: Drawer; runtime: Runtime | null = null; workspace: string; tab: Tab; caps = new Set<string>(); rooms: Conversation[] = [];
  host: ExtHost | null = null; leased = false; granted = false; active = false; loaded = false; running = false; disposed = false;
  width = 0; signature = ''; headerSignature = ''; navSignature = '';
  // Every async result checks the epoch: it changes when the views it was for go away.
  epoch = 0; generation = 0; roomGeneration = 0; loading = false; roomRead: Promise<void> = Promise.resolve();
  // A direct message the server opened, waiting for a list that has it and for this view to be shown.
  opening = '';
  // A Dock or Float is in flight. Its focused button must stay in place.
  moving = false;
  // The move replaced its focused button, leaving focus on nothing.
  stranded = false;
  // The last action that failed, until a load works. Failed reads are sync issues of the hub.
  problem = '';
  needs = noNeeds(); size: ResizeObserver | null = null;
  readonly ephemeral = new Map<string, { text: string; expires: number; room: string }>(); ephemeralTimer = 0;

  constructor(hub: ControllerHub, drawer: Drawer) {
    this.hub = hub; this.drawer = drawer; this.id = drawer.drawer_id;
    // Capability tabs never change the identity a card is saved under.
    this.kind = drawer.domain === 'mail' ? 'ext-mail' : 'ext-chat';
    this.workspace = drawer.workspace_ext_id || ''; this.tab = drawer.domain;
    this.root.dataset.drawerId = this.id; this.root.dataset.detailMode = 'overlay'; this.root.tabIndex = -1;
    this.root.setAttribute('aria-label', drawer.label || tr("js.extchat.client"));
    this.root.addEventListener('ec-detail-closed', () => { this.settle(); });
    // A press here must not start dragging the card.
    this.chrome.addEventListener('pointerdown', e => { e.stopPropagation(); });
    this.root.append(this.header, this.error, this.main);
  }

  hasUnsavedDrafts(): boolean {
    for (const snapshot of this.snapshots.values()) if (snapshot.dirty) return true;
    for (const view of this.views.values()) if (roomView(view) && view.hasUnsavedDrafts()) return true;
    for (const store of this.draftStores.values()) if (store.hasUnsavedDrafts()) return true;
    return false;
  }
  mail(): MailView | null { const view = this.views.get('mail'); return view instanceof MailView ? view : null; }
  settle(): void { this.currentRoom()?.settle(); if (this.tab === 'mail') this.mail()?.settle(); }
  drafts(workspace: string): MailDraftStore {
    const store = this.draftStores.get(workspace) || new MailDraftStore(this.hub.api, this.drawer.plugin_id, workspace);
    this.draftStores.delete(workspace); this.draftStores.set(workspace, store); this.trimDrafts(); return store;
  }
  // Oldest first. A store with work the server has not taken is never dropped.
  trimDrafts(): void {
    const clean = [...this.draftStores].filter(([workspace, store]) => workspace !== this.workspace && !store.hasUnsavedDrafts());
    for (const [workspace, store] of clean.slice(0, Math.max(0, clean.length - cleanSnapshotCap))) { store.dispose(); this.draftStores.delete(workspace); }
  }
  currentRoom(): RoomPane | null { const view = this.views.get(this.tab); return roomView(view) ? view.pane : null; }

  // --- host and activity -----------------------------------------------------
  attach(host: ExtHost): void {
    this.setLease(false); if (this.host?.body !== host.body) this.leaveBar();
    this.host = host; this.root.dataset.host = host.mode === 'global' ? 'global' : 'drawer';
    const { body } = host;
    if (this.root.parentElement !== body) {
      if (body.moveBefore && body.isConnected && this.root.isConnected) body.moveBefore(this.root, null);
      else body.append(this.root);
    }
    this.renderHeader();
  }
  // The gallery card around a docked view has a title bar with icon, name and
  // actions. A host without one keeps the header inside the view.
  cardBar(): HTMLElement | null {
    if (this.host?.mode !== 'global') return null;
    return this.host.body.closest('.bc-in')?.querySelector<HTMLElement>('.bc-hd .bc-acts') ?? null;
  }
  leaveBar(): void { this.chrome.remove(); this.chrome.replaceChildren(); this.headerSignature = ''; delete this.root.dataset.chrome; }
  setLease(leased: boolean): void { this.leased = leased; this.syncActive(); }
  // The core resumes a view once. Closing the sheet suspends it early, so
  // reopening before the core lets go has to know the grant still stands.
  setGranted(granted: boolean): void { this.granted = granted; this.setLease(granted); }
  syncActive(): void {
    const active = !this.disposed && this.leased && !!this.host && this.hub.pageVisible;
    if (active === this.active) return;
    this.active = active;
    if (active) { this.syncDrawer(); this.recoverFocus(); this.observe(); } else this.suspend();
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
    view?.setActive(true); this.renderEphemeral();
    // Reactivation already reloads the selected room and its proposals.
    if (roomView(view) || view instanceof MailView) this.needs.messages = this.needs.proposals = this.needs.drafts = false;
    void this.flush();
  }
  suspend(): void {
    this.running = this.stranded = false; this.size?.disconnect(); this.size = null; window.clearTimeout(this.ephemeralTimer);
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
    this.runtime = null; this.rooms = []; this.needs = noNeeds(); this.width = 0; this.navSignature = this.headerSignature = '';
    this.problem = this.error.textContent = ''; this.leaveBar(); this.header.replaceChildren(); this.main.replaceChildren();
  }
  retireViews(): void {
    for (const [tab, view] of this.views) {
      view.setActive(false);
      if (roomView(view) && !this.disposed) this.keepSnapshot(this.snapshotKey(view.options.workspace, tab), captureView(view));
      if (view instanceof MailView && !this.disposed) this.keepMail(view.options.workspace, view.capture());
      view.dispose();
    }
    this.views.clear(); this.viewSlot.replaceChildren(); this.ephemeral.clear(); window.clearTimeout(this.ephemeralTimer);
  }
  snapshotKey(workspace: string, tab: Tab): string { return JSON.stringify([workspace, tab]); }
  keepSnapshot(key: string, snapshot: ViewSnapshot): void {
    this.snapshots.delete(key); this.snapshots.set(key, snapshot);
    const clean = [...this.snapshots].filter(([, saved]) => !saved.dirty);
    for (const [old] of clean.slice(0, Math.max(0, clean.length - cleanSnapshotCap))) this.snapshots.delete(old);
  }
  keepMail(workspace: string, state: MailState): void {
    this.mailStates.delete(workspace); this.mailStates.set(workspace, state);
    for (const old of [...this.mailStates.keys()].slice(0, Math.max(0, this.mailStates.size - cleanSnapshotCap))) this.mailStates.delete(old);
  }
  // A send can finish after its view was snapshotted. It is no longer a draft.
  // It can also finish after that snapshot was restored into a live view:
  // the restored attempt carries the same client id, so settle it in place
  // too, without waiting for its folder to be shown and load its echo.
  settleSnapshots(clientID: string): void {
    for (const snapshot of this.snapshots.values()) {
      for (const pane of snapshot.panes) {
        const parts = [pane, ...pane.threads, ...(pane.openThread ? [pane.openThread] : [])];
        for (const part of parts) part.attempts = part.attempts.filter(a => a.payload.client_msg_id !== clientID);
        pane.dirty = parts.some(part => part.composer.dirty || part.attempts.length > 0);
      }
      snapshot.dirty = snapshot.panes.some(pane => pane.dirty);
    }
    for (const view of this.views.values()) {
      if (!roomView(view)) continue;
      for (const pane of [...view.retainedPanes()]) {
        if (!pane.attempts.delete(clientID)) continue;
        pane.rows = pane.rows.filter(m => m.client_msg_id !== clientID || m.delivery_state === 'committed');
        pane.render(); pane.options.settled?.();
      }
    }
  }
  discard(): void { this.setLease(false); for (const view of this.views.values()) view.dispose(); this.views.clear(); this.snapshots.clear(); this.mailStates.clear(); this.discardDrafts(); this.viewSlot.replaceChildren(); }
  // Each store starts its last saves and guards the page until they settle.
  discardDrafts(): void { for (const store of this.draftStores.values()) store.dispose(); this.draftStores.clear(); }
  dispose(): void {
    if (this.disposed) return;
    this.setLease(false); this.disposed = true; this.epoch++; this.generation++;
    this.discard(); this.ephemeral.clear(); this.leaveBar(); this.root.remove(); this.host = null;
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
  // A runtime that cannot be read again may be out of date. The drawer list
  // knows the service then, and it is what the top handle shows.
  service(): { status: string; auth: string; challenge: Challenge | undefined; online: boolean } {
    const d = this.drawer, r = this.runtime, now = this.hub.syncIssue(this.id, 'load') ? null : r, challenge = r?.active_challenge;
    const status = now?.status ?? d.plugin_status, auth = now?.auth_state ?? d.auth_state;
    return { status, auth, challenge, online: !challenge && serviceOnline(status, auth) };
  }
  setProblem(text: string): void { this.problem = text; this.renderError(); }
  // While the service is up, the amber status alone tells of a sync issue.
  renderError(): void {
    const text = [...new Set([this.problem, this.service().online ? '' : this.hub.syncIssue(this.id)])].filter(Boolean).join('\n');
    if (this.error.textContent !== text) this.error.textContent = text;
  }
  get notices(): NoticePrefs | undefined { return this.kind === 'ext-chat' ? this.hub.notices : undefined; }
  // The workspaces to choose from. Empty when there is no choice.
  get choices(): Runtime['workspaces'] { const all = this.runtime?.workspaces || []; return !this.drawer.workspace_ext_id && all.length > 1 ? all : []; }
  // For ⋯ in the drawer, and for the card's own menu, which also takes over the
  // workspace choice and the bell.
  menuItems(docked = true): DockMenuItem[] {
    const { notices } = this, state = notices?.state(), items: DockMenuItem[] = [];
    if (docked) for (const w of this.choices) items.push({ act: 'workspace:' + w.workspace_ext_id, label: w.display_name, checked: w.workspace_ext_id === this.workspace, run: () => this.selectWorkspace(w.workspace_ext_id) });
    items.push({ act: 'rename', label: tr("js.extchat.rename"), run: () => this.rename() }, { act: 'refresh', label: tr("js.extchat.refresh"), run: () => { void this.sync(); } },
      { act: 'capabilities', label: tr("js.extchat.capabilities"), run: () => this.inspect() });
    if (docked && notices && state) items.push({ act: 'notices', label: this.noticeLabel(state), run: () => { void notices.toggle(); } });
    if (notices && state !== 'off') items.push({ act: 'notices-off', label: tr("js.extchat.notices_disable"), run: () => notices.disable() });
    items.push({ act: 'remove-drawer', label: tr("js.extchat.remove_drawer"), cls: 'danger', hold: true, run: () => { void this.hub.remove(this); } });
    return items;
  }
  renderHeader(): void {
    const d = this.drawer; if (!this.loaded && !this.runtime) return;
    const docked = this.host?.mode === 'global', dockable = !docked && this.hub.canDock(this.id), bar = this.cardBar(), { notices, choices } = this, service = this.service(), issue = this.hub.syncIssue(this.id);
    // The card's own menu has the rest.
    const brief = !!bar && this.hub.cardMenu;
    const signature = JSON.stringify([d.label, d.accent, service, issue, docked, dockable, !!bar, brief || [choices, this.workspace, notices?.state()]]);
    if (signature === this.headerSignature && (!bar || this.chrome.parentElement === bar)) return;
    this.headerSignature = signature;
    const controls: HTMLElement[] = [];
    if (!brief && choices.length) {
      const select = el('select', 'ec-workspace'); select.setAttribute('aria-label', tr("js.extchat.workspace"));
      for (const w of choices) { const option = el('option', '', w.display_name); option.value = w.workspace_ext_id; select.append(option); }
      select.value = this.workspace; select.onchange = () => this.selectWorkspace(select.value); controls.push(select);
    }
    controls.push(this.statusControl(service, issue));
    if (!brief) { if (notices) controls.push(this.bell(notices)); controls.push(this.overflow()); }
    if (docked) controls.push(this.moveButton('float', "js.tk.drawer.float", () => this.hub.float(this)));
    else if (dockable) controls.push(this.moveButton('dock', "js.tk.drawer.dock", () => this.hub.dock(this)));
    if (!docked) { const close = button('×', () => this.hub.close(this), 'ec-close'); close.title = tr("js.extchat.close"); close.setAttribute('aria-label', close.title); controls.push(close); }
    this.header.replaceChildren(icon(d.domain === 'mail' ? 'mail' : 'messages-square'), el('strong', 'ec-title', d.label || d.plugin_id));
    if (bar) { this.chrome.replaceChildren(...controls); bar.append(this.chrome); this.root.dataset.chrome = 'card'; }
    else { this.header.append(...controls); delete this.root.dataset.chrome; }
  }
  // Healthy is a quiet dot. Anything else says what is wrong, and a pending
  // sign-in can be answered from there. A service that is down explains mail
  // that cannot be read, so its state comes first.
  statusControl({ status, auth, challenge, online }: ReturnType<TargetController['service']>, issue: string): HTMLElement {
    const label = statusLabel(status, auth);
    if (online && issue) {
      const name = syncIssueName(), pill = button(name, () => { void this.sync(); }, 'ec-status ec-sync-issue');
      pill.title = issue + '\n' + tr("js.extchat.refresh"); pill.setAttribute('aria-label', name + ': ' + pill.title); return pill;
    }
    if (online) { const dot = el('span', 'ec-live'); dot.title = label; dot.setAttribute('role', 'img'); dot.setAttribute('aria-label', label); return dot; }
    const pill = button(label, () => this.authenticate(challenge), 'ec-status'); pill.disabled = !challenge; pill.title = challenge ? tr("js.extchat.reauth") : label; return pill;
  }
  overflow(): HTMLElement {
    const more = el('details', 'ec-overflow'), summary = el('summary', '', '⋯'), menu = el('div', 'ec-menu'); summary.title = tr("js.extchat.more"); summary.setAttribute('aria-label', summary.title);
    for (const { label, hold, run } of this.menuItems(false)) { const act = (): void => { more.open = false; run(); }; menu.append(hold ? holdButton(label, act) : button(label, act)); }
    more.append(summary, menu); return more;
  }
  noticeLabel(state: NoticeState): string {
    return state === 'on' ? tr("js.extchat.notices_on") : state === 'muted' ? tr("js.extchat.notices_muted") : tr("js.extchat.notices_off");
  }
  bell(notices: NoticePrefs): HTMLButtonElement {
    const state = notices.state(), b = button('', () => { void notices.toggle(); }, 'ec-icon-button ec-bell');
    b.dataset.state = state; b.append(icon(state === 'on' ? 'bell' : state === 'muted' ? 'bell-off' : 'bell-plus'));
    b.title = this.noticeLabel(state); b.setAttribute('aria-label', b.title); return b;
  }
  moveButton(name: 'dock' | 'float', key: string, move: () => Promise<unknown>): HTMLButtonElement {
    // Native disabling would blur the button, and the core drops a move whose
    // focus went away.
    const b = button('', () => {
      if (this.moving) return;
      this.moving = true; b.setAttribute('aria-disabled', 'true');
      void move().finally(() => {
        this.moving = false; b.removeAttribute('aria-disabled'); this.syncDrawer();
        if (!b.isConnected) { this.stranded = true; this.recoverFocus(); }
      });
    }, 'ec-button ec-' + name);
    b.title = tr(key); b.setAttribute('aria-label', b.title); b.append(icon(name)); return b;
  }
  // A docked card can become active only after its move settled. Focus the user
  // has put somewhere else by then stays there.
  recoverFocus(): void {
    if (!this.stranded || !this.active) return;
    this.stranded = false; if (document.activeElement === document.body && document.hasFocus()) this.focus();
  }
  showTab(tab: Tab): void {
    if (!this.runtime || !tabs(this.caps).includes(tab)) return;
    const previous = this.views.get(this.tab); this.tab = tab;
    const nav = JSON.stringify([tabs(this.caps), tab]);
    if (nav !== this.navSignature) {
      this.navSignature = nav; const next = rail(this.caps, tab, t => this.showTab(t));
      // Replacing only the rail keeps the attached view's scroll and focus.
      if (this.viewSlot.parentElement === this.main) this.main.firstElementChild!.replaceWith(next); else this.main.replaceChildren(next, this.viewSlot);
    }
    const view = this.views.get(tab) || this.createView(tab);
    if (view !== previous) previous?.setActive(false);
    if (view.host.parentElement !== this.viewSlot) this.viewSlot.replaceChildren(view.host);
    view.setActive(this.active); this.settle(); this.renderEphemeral();
  }
  createView(tab: Tab): View {
    const { api } = this.hub, { workspace, caps } = this, plugin = this.drawer.plugin_id;
    const openDM = (ids: string[]): void => { void this.openDM(ids); };
    let view: View;
    if (tab === 'chat' || tab === 'mail') {
      const mailText = (id: string): string => { for (const messages of this.mail()?.listing.details.values() || []) { const hit = messages.find(m => m.ext_msg_id === id); if (hit) return hit.plain_fallback || ''; } return ''; };
      const ctx: RenderContext = {
        plugin, mention: id => profile(api, plugin, workspace, id, caps, openDM, this.viewSlot),
        channel: id => { this.showTab('chat'); const chat = this.views.get('chat'); if (chat instanceof ChatView) chat.pick(id); },
        quote: id => { void this.jump(id); },
        snippet: id => unescapeText(this.currentRoom()?.rows.find(m => m.ext_msg_id === id)?.plain_fallback || mailText(id)),
      };
      if (tab === 'mail') {
        const mail = new MailView({ api, plugin, workspace, ctx, store: this.drafts(workspace), canSend: caps.has('send'), state: this.mailStates.get(workspace), onSync: (source, error) => this.hub.setSyncIssue(this.id, source, error || '') });
        this.mailStates.delete(workspace); this.views.set(tab, mail); return mail;
      }
      const options = {
        api, plugin, workspace, caps, limits: this.runtime?.limits || {}, ctx, ...(this.hub.notices ? { notices: this.hub.notices } : {}), selected: () => this.renderEphemeral(),
        sent: (m: { client_msg_id: string }) => { this.settleSnapshots(m.client_msg_id); if (!this.disposed) { this.needs.rooms = true; void this.hub.reload(); void this.flush(); } },
      };
      const rooms = new ChatView(options), key = this.snapshotKey(workspace, tab), saved = this.snapshots.get(key);
      rooms.setNarrow(this.width > 0 && this.width < narrowChatWidth);
      // Rebuild suspended: only the room that ends up on screen may load.
      rooms.setActive(false); rooms.update(this.rooms);
      if (saved) { restoreView(rooms, saved); this.snapshots.delete(key); }
      view = rooms;
    } else if (tab === 'search') {
      view = new SearchView(api, plugin, workspace, caps, m => {
        this.showTab(this.kind === 'ext-mail' || m.mail_meta ? 'mail' : 'chat'); const target = this.views.get(this.tab);
        if (target instanceof MailView) { void this.revealMail(target, m); return; }
        if (roomView(target)) target.pick(m.conversation_ext_id); void this.jump(m.ext_msg_id);
      }, { domain: this.kind === 'ext-mail' ? 'mail' : 'chat' });
    } else view = new ContactsOrgView(api, plugin, workspace, caps, !caps.has('user_directory'), openDM);
    this.views.set(tab, view); return view;
  }
  async revealMail(view: MailView, m: { conversation_ext_id: string; thread_root_id?: string; ext_msg_id: string }): Promise<void> {
    this.setProblem(''); const found = await view.reveal(m.conversation_ext_id, m.thread_root_id || m.ext_msg_id, m.ext_msg_id);
    if (!found && this.active && this.tab === 'mail' && this.views.get('mail') === view) this.setProblem(tr("js.extchat.message_not_loaded"));
  }
  async jump(id: string): Promise<void> {
    const pane = this.currentRoom(); if (!pane) return;
    const current = (): boolean => this.active && this.currentRoom() === pane;
    for (let i = 0; i < 20 && current() && !pane.rows.some(m => m.ext_msg_id === id) && pane.hasOlder; i++) await pane.load(true);
    if (!current()) return;
    const node = pane.host.querySelector<HTMLElement>('[data-message="' + CSS.escape(id) + '"]');
    if (node) { node.scrollIntoView({ block: 'center' }); node.tabIndex = -1; node.focus({ preventScroll: true }); }
    else this.setProblem(tr("js.extchat.message_not_loaded"));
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
  dialog(...content: Node[]): HTMLDialogElement {
    const dialog = el('dialog', 'ec-dialog'); dialog.append(...content); dialog.onclose = () => dialog.remove();
    document.body.append(dialog); dialog.showModal(); return dialog;
  }
  rename(): void {
    const input = el('input'), accent = accentSelect(this.drawer.accent), error = el('div', 'ec-error'); input.value = this.drawer.label;
    const save = async (): Promise<void> => {
      try { await this.hub.api.call('/drawers/' + encodeURIComponent(this.id), 'PATCH', { label: input.value, accent: accent.value }); await this.hub.reload(); dialog.close(); }
      catch (e) { report(e, error); }
    };
    const dialog = this.dialog(field(tr("js.extchat.label"), input), field(tr("js.extchat.accent"), accent), error,
      button(tr("js.extchat.save"), () => { void save(); }), button(tr("js.extchat.close"), () => dialog.close()));
  }
  inspect(): void {
    const list = el('ul'); for (const cap of [...this.caps].sort()) list.append(el('li', '', cap));
    const dialog = this.dialog(el('h3', '', tr("js.extchat.capabilities")), list, button(tr("js.extchat.close"), () => dialog.close()));
  }
  authenticate(challenge?: Challenge): void {
    if (!challenge) return;
    const { api } = this.hub, extension = '/api/extensions/' + encodeURIComponent(this.drawer.plugin_id);
    const form = el('form'), error = el('div', 'ec-error'), inputs = new Map<string, HTMLInputElement>();
    form.append(el('h3', '', tr("js.extchat.reauth")), el('p', '', challenge.message || ''));
    if (challenge.qr_text) form.append(el('pre', '', challenge.qr_text));
    if (challenge.challenge_asset_blob_id) { const img = el('img', 'ec-image'); img.alt = tr("js.extchat.reauth"); img.src = extension + '/blobs/' + encodeURIComponent(challenge.challenge_asset_blob_id); form.append(img); }
    for (const schema of challenge.fields_schema || []) {
      const input = el('input'); input.type = schema.type === 'password' ? 'password' : 'text'; input.name = schema.key; input.required = !!schema.required;
      input.autocomplete = 'off'; input.placeholder = schema.placeholder || ''; inputs.set(schema.key, input); form.append(field(schema.label || schema.key, input));
    }
    const submit = async (action: string): Promise<void> => {
      try {
        await api.call(extension + '/auth/submit', 'POST', { challenge_id: challenge.challenge_id, action, values: Object.fromEntries([...inputs].map(([k, input]) => [k, input.value])) });
        dialog.close(); await this.hub.reload(); this.needs.runtime = true; await this.flush();
      } catch (e) { report(e, error); }
    };
    form.append(error, button(tr("js.extchat.submit"), () => { if (form.reportValidity()) void submit('submit'); }, 'ec-primary'),
      button(tr("js.extchat.cancel"), () => { void submit('cancel'); }), button(tr("js.extchat.close"), () => dialog.close()));
    form.onsubmit = e => { e.preventDefault(); void submit('submit'); };
    const dialog = this.dialog(form);
  }

  // --- typing, presence and live read cursors ----------------------------------
  onEphemeral(event: LiveEvent): void {
    const p = event.payload, kind = String(p.kind || ''), pane = this.active ? this.currentRoom() : null;
    const keys: Record<string, string> = { typing: "js.extchat.typing", presence: "js.extchat.presence", read_cursor_live: "js.extchat.read_live" };
    const cap = kind === 'typing' ? 'typing' : kind === 'presence' ? 'presence' : 'read_receipts';
    if (!pane || !keys[kind] || !this.caps.has(cap) || this.drawer.plugin_id !== event.plugin_id || p.workspace_id !== this.workspace) return;
    if (p.conv_id !== pane.options.room.conversation_ext_id && !(kind === 'presence' && !p.conv_id)) return;
    const expires = Date.parse(String(p.expires_at)); if (!Number.isFinite(expires) || expires <= Date.now()) return;
    const room = String(p.conv_id || '');
    this.ephemeral.set([room, kind, p.ext_user_id].join(':'), { text: tr(keys[kind]!, String(p.ext_user_id || '')), expires, room }); this.renderEphemeral();
  }
  renderEphemeral(): void {
    window.clearTimeout(this.ephemeralTimer); if (!this.active) return;
    const now = Date.now(); for (const [key, value] of this.ephemeral) if (value.expires <= now) this.ephemeral.delete(key);
    const pane = this.currentRoom(), rows = [...this.ephemeral.values()];
    if (pane) pane.ephemeral.textContent = rows.filter(v => !v.room || v.room === pane.options.room.conversation_ext_id).map(v => v.text).join(' · ');
    if (rows.length) this.ephemeralTimer = window.setTimeout(() => this.renderEphemeral(), Math.max(1, Math.min(...rows.map(v => v.expires)) - now));
  }
}
