import { ChatAPI, button, el, eventNames, icon, releaseUserDirectory, tr } from './api.ts';
import type { Conversation, Drawer, LiveEvent, Plugin } from './api.ts';
import { drawerAccent } from './capabilities.ts';
import { KeyedList } from './state.ts';
import { AddPopover } from './popover-add.ts';
import type { HostBridge } from './popover-add.ts';
import { errorText, serviceOnline, statusLabel, syncIssueName, TargetController } from './controller.ts';
import type { ControllerHub, SyncSource } from './controller.ts';
import { availability, dockSpec, DockTargets, findDocking } from './docking.ts';
import type { AdapterHub, DrawerHost } from './docking.ts';
import { registerDraftGuard } from './leave-guard.ts';
import { ChatNotifier, NoticePrefs } from './notifications.ts';
import type { NoticeHost, NoticeTarget } from './notifications.ts';
import type { DockHost, DockSpec } from '../lib/global-docking-contract.ts';

export type ExtWindow = Window & { WsExtChatHost?: HostBridge; WsExtChat?: { close(): void }; wsTopVisible?: () => boolean };
const win = window as ExtWindow;

// Unhosted targets without drafts kept for a quick return. Drafts never count.
export const dormantCap = 8;
const widthKey = 'ws.extchat.drawerWidth', defaultWidth = 780, chatMaxWidth = 1180, mailMaxWidth = 1600;

// The one floating sheet. Its observers run only while it is open.
class FloatingSheet {
  readonly sheet = el('section', 'tk tk-drawer ec-drawer'); readonly clip = el('div', 'tk-dr-clip'); readonly handle = el('div', 'ec-resize-handle');
  readonly fit: ResizeObserver; preferred = defaultWidth; width = defaultWidth; max = chatMaxWidth; stage = Infinity; opened = false;
  constructor(signal: AbortSignal) {
    this.sheet.id = 'ecdrawer'; this.sheet.dataset.detailMode = 'overlay'; this.sheet.setAttribute('aria-label', tr("js.extchat.client"));
    const inner = el('div', 'tk-dr-in'); this.clip.append(this.handle); inner.append(this.clip); this.sheet.append(inner); document.body.append(this.sheet);
    try { const saved = Number(localStorage.getItem(widthKey)); if (saved > 0 && Number.isFinite(saved)) this.preferred = saved; } catch { /* Storage can be blocked. */ }
    this.resizable(); this.apply(this.preferred);
    this.fit = new ResizeObserver(entries => {
      for (const entry of entries) if (entry.target === this.sheet && entry.contentRect.width > 0) { this.stage = entry.contentRect.width; this.apply(this.preferred); }
      this.geometry();
    });
    window.addEventListener('resize', () => { if (this.opened) this.geometry(); }, { signal });
  }
  apply(width: number, persist = false): void {
    this.width = Math.max(480, Math.min(width, this.max, this.stage - 260));
    this.sheet.style.setProperty('--ec-drawer-w', this.width + 'px'); this.handle.setAttribute('aria-valuenow', String(this.width));
    if (!persist) return;
    this.preferred = this.width; try { localStorage.setItem(widthKey, String(this.width)); } catch { /* Storage can be blocked. */ }
  }
  resizable(): void {
    const { handle } = this; let startX = 0, startWidth = 0, pointer: number | null = null;
    handle.setAttribute('role', 'separator'); handle.setAttribute('aria-orientation', 'vertical'); handle.setAttribute('aria-label', tr("js.extchat.client")); handle.tabIndex = 0;
    handle.onpointerdown = e => { if (e.button !== 0) return; pointer = e.pointerId; startX = e.clientX; startWidth = this.clip.getBoundingClientRect().width; handle.setPointerCapture(e.pointerId); e.preventDefault(); };
    handle.onpointermove = e => { if (pointer === e.pointerId) this.apply(startWidth + startX - e.clientX); };
    handle.onpointerup = e => { if (pointer !== e.pointerId) return; this.apply(this.width, true); pointer = null; handle.releasePointerCapture(e.pointerId); };
    handle.onpointercancel = () => { pointer = null; this.apply(this.preferred); }; handle.ondblclick = () => this.apply(defaultWidth, true);
    handle.onkeydown = e => {
      if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') { e.preventDefault(); this.apply(this.width + (e.key === 'ArrowLeft' ? 20 : -20), true); }
      if (e.key === 'Home') this.apply(defaultWidth, true);
    };
  }
  geometry(): void {
    const bottom = Math.max(0, document.querySelector('.dwrap > .top')?.getBoundingClientRect().bottom || 0);
    this.sheet.style.setProperty('--tkh', Math.max(0, win.WsExtChatHost?.height() ?? window.innerHeight - bottom) + 'px');
    this.sheet.style.setProperty('--tktop', bottom + 'px');
  }
  host(): DrawerHost {
    const body = el('div', 'ec-float-host'); this.clip.insertBefore(body, this.handle);
    return { mode: 'drawer', body, release: () => body.remove() };
  }
  open(controller: TargetController): void {
    this.max = controller.kind === 'ext-mail' ? mailMaxWidth : chatMaxWidth; this.sheet.dataset.detailMode = controller.root.dataset.detailMode!;
    this.sheet.setAttribute('open', ''); this.sheet.classList.add('open'); this.apply(this.preferred); this.geometry();
    if (this.opened) return;
    this.opened = true; this.fit.observe(this.sheet);
    for (const node of [document.querySelector('.dwrap > .top'), document.getElementById('composer')]) if (node) this.fit.observe(node);
  }
  close(): void { this.opened = false; this.fit.disconnect(); this.sheet.removeAttribute('open'); this.sheet.classList.remove('open'); }
  dispose(): void { this.close(); this.sheet.remove(); }
}

const paused = (): boolean => !!document.documentElement?.hasAttribute('data-animation-paused');
// Focus in the shell around this frame still counts as looking at the page.
function windowFocused(): boolean {
  if (document.hidden || paused()) return false; if (document.hasFocus()) return true;
  try { return !!window.top && window.top !== window && window.top.document.hasFocus(); } catch { return false; }
}

// One hub per document: drawer discovery, the event stream, the top handles
// and the floating sheet. Placement and saved cards belong to the gallery.
export class ExtDockHub implements ControllerHub, AdapterHub, NoticeHost {
  readonly api: ChatAPI; readonly handles: HTMLElement; readonly keyed = new KeyedList<Drawer>(el('span', 'ec-handles'));
  readonly floatingSheet: FloatingSheet; readonly add: AddPopover; readonly docking: DockTargets | null;
  readonly controllers = new Map<string, TargetController>(); readonly drawers = new Map<string, Drawer>();
  // Drawers gone from the server that still hold drafts. Their handles stay.
  readonly lost = new Map<string, Drawer>();
  // What each drawer last failed to read. It outlives the controller and ends with the drawer.
  readonly issues = new Map<string, Map<SyncSource, string>>();
  available: Plugin[] = []; source: EventSource | null = null; pageVisible = true; disposed = false;
  floating: TargetController | null = null;
  // The drawer last asked to float. Closing withdraws a request still in flight.
  wanted = '';
  readonly locals = new Map<TargetController, DrawerHost>();
  listing: Promise<void> = Promise.resolve(); listGeneration = 0; needsList = false; queued = false; flushing = false;
  readonly notices = new NoticePrefs(); readonly notifier: ChatNotifier;
  readonly releaseGuard: () => void; readonly events = new AbortController();

  constructor(handles: HTMLElement, api = new ChatAPI()) {
    this.api = api; this.handles = handles; const { signal } = this.events;
    this.handles.insertBefore(this.keyed.host, document.getElementById('tkadd'));
    this.floatingSheet = new FloatingSheet(signal); this.pageVisible = this.readPageVisible();
    this.releaseGuard = registerDraftGuard(window, () => this.hasUnsavedDrafts());
    this.add = new AddPopover(api, () => this.available, d => { void this.reload().then(() => this.openOrFocus(d.drawer_id)); }, () => win.WsExtChatHost);
    this.ensureAdd();
    const cards = findDocking(window); this.docking = cards && new DockTargets(cards, this);
    this.notifier = new ChatNotifier(api, this, this.notices);
    this.notices.subscribe(() => { for (const controller of this.controllers.values()) controller.noticesChanged(); });
    this.listen(signal); win.WsExtChat = { close: () => this.close() };
    void this.reload(); this.connect();
  }
  listen(signal: AbortSignal): void {
    document.addEventListener('click', e => {
      const target = e.target instanceof Element ? e.target : null, add = target?.closest('#tkadd');
      if (add) { e.preventDefault(); e.stopImmediatePropagation(); this.add.toggle(add as HTMLElement); return; }
      if (!target?.closest('#ec-add-popover')) this.add.close();
      // The gallery's own picker may be docking the floating drawer.
      if (this.floating && !target?.closest('#ecdrawer,#tkhandles,.ec-dialog,[data-launch],.gal-plus,.gal-dot.empty') && !document.querySelector('dialog.ec-dialog[open]')) this.closeFloating();
    }, { capture: true, signal });
    document.addEventListener('keydown', e => {
      if (e.key !== 'Escape' || document.querySelector('dialog[open]')) return;
      const target = e.target instanceof Node ? e.target : null;
      const docked = [...this.controllers.values()].find(c => c !== this.floating && c.host && target && c.root.contains(target));
      if ((docked || this.floating)?.closeDetail()) { e.preventDefault(); return; }
      this.close();
    }, { signal });
    for (const name of ['tk:drawer-open', 'ws:drawer-open']) document.addEventListener(name, e => { if ((e as CustomEvent).detail?.extChat !== true) this.closeFloating(); }, { signal });
    const visibility = (): void => this.syncPage();
    document.addEventListener('visibilitychange', visibility, { signal }); document.addEventListener('ws-page-visibility', visibility, { signal });
    window.addEventListener('storage', e => { this.notices.changedElsewhere(e.key); }, { signal });
    window.addEventListener('pagehide', e => { if (e.persisted) this.disconnect(); else this.dispose(); }, { signal });
    window.addEventListener('pageshow', e => { if (e.persisted && !this.source) this.connect(); }, { signal });
  }
  dispose(): void {
    if (this.disposed) return;
    this.disposed = true; this.wanted = ''; this.disconnect(); this.events.abort(); this.listGeneration++; this.notifier.dispose();
    this.docking?.dispose();
    for (const controller of this.controllers.values()) controller.dispose();
    this.controllers.clear(); this.lost.clear(); this.issues.clear(); this.locals.clear(); this.floating = null;
    this.floatingSheet.dispose(); this.add.host.remove(); this.keyed.host.remove(); delete win.WsExtChat; this.releaseGuard();
  }
  // Covers floating, docked, hidden and unhosted targets alike.
  hasUnsavedDrafts(): boolean { for (const controller of this.controllers.values()) if (controller.hasUnsavedDrafts()) return true; return false; }

  // --- visibility and events -----------------------------------------------------
  readPageVisible(): boolean {
    if (paused()) return false;
    return !document.hidden || !!win.wsTopVisible?.();
  }
  syncPage(): void {
    const visible = this.readPageVisible(); if (visible === this.pageVisible) return;
    this.pageVisible = visible; for (const controller of this.controllers.values()) controller.syncActive();
    if (visible) this.schedule();
  }
  connect(): void {
    if (this.disposed || this.source) return;
    const source = this.source = new EventSource('/api/ext/chat/events');
    source.onopen = () => { this.needsList = true; for (const controller of this.controllers.values()) controller.invalidate(); this.schedule(); };
    for (const kind of eventNames) source.addEventListener(kind, e => {
      let event: LiveEvent; try { event = JSON.parse((e as MessageEvent).data) as LiveEvent; } catch { return; }
      if (!event || typeof event.plugin_id !== 'string' || !event.payload || typeof event.payload !== 'object') return;
      // A hidden page has to notify too, so this does not wait for the flush.
      if (kind === 'message.upsert') this.notifier.handle(event);
      if (kind === 'ephemeral') { for (const controller of this.controllers.values()) controller.onEphemeral(event); return; }
      // Drafts save while the user types and never change the drawer list.
      if (kind.startsWith('mail.draft.')) { for (const controller of this.controllers.values()) controller.onDraft(kind, event); return; }
      this.needsList = true; for (const controller of this.controllers.values()) controller.invalidate(kind, event);
      this.schedule();
    });
  }
  disconnect(): void { this.source?.close(); this.source = null; }
  schedule(): void { if (this.queued || this.flushing || this.disposed || !this.pageVisible) return; this.queued = true; queueMicrotask(() => { void this.flush(); }); }
  // A hidden page only records what changed. It catches up once when shown.
  async flush(): Promise<void> {
    this.queued = false; if (this.disposed || !this.pageVisible) return;
    this.flushing = true;
    try {
      if (this.needsList) { this.needsList = false; await this.reload(); }
      await Promise.all([...this.controllers.values()].map(controller => controller.flush()));
    } finally {
      this.flushing = false;
      if (this.needsList || [...this.controllers.values()].some(c => c.running && c.loaded && Object.values(c.needs).some(Boolean))) this.schedule();
    }
  }

  // --- notifications ---------------------------------------------------------------
  noticeDrawer(t: NoticeTarget): Drawer | undefined {
    const rows = [...this.drawers.values()].filter(d => d.domain === 'chat' && d.plugin_id === t.plugin && (!d.workspace_ext_id || d.workspace_ext_id === t.workspace));
    const open = (d: Drawer): boolean => !!this.controllers.get(d.drawer_id)?.host;
    return rows.find(d => open(d) && d.workspace_ext_id) || rows.find(open) || rows.find(d => d.workspace_ext_id) || rows[0];
  }
  serves(target: NoticeTarget): boolean { return !!this.noticeDrawer(target); }
  viewing(target: NoticeTarget): boolean { return windowFocused() && [...this.controllers.values()].some(c => c.showing(target)); }
  room(t: NoticeTarget): Conversation | undefined {
    for (const c of this.controllers.values()) if (c.drawer.plugin_id === t.plugin && c.workspace === t.workspace) { const room = c.rooms.find(r => r.conversation_ext_id === t.room); if (room) return room; }
    return undefined;
  }
  foremost(): boolean { return !paused(); }
  open(target: NoticeTarget): void {
    const drawer = this.noticeDrawer(target); if (!drawer || this.disposed) return;
    this.openOrFocus(drawer.drawer_id); this.controllers.get(drawer.drawer_id)?.openRoom(target);
  }

  // --- discovery -------------------------------------------------------------------
  plugins(): readonly Plugin[] { return this.available; }
  missing(id: string): boolean { return !this.drawers.has(id); }
  // Overlapping reads settle together on the newest answer.
  reload(): Promise<void> {
    const run: Promise<void> = this.fetchDrawers(++this.listGeneration).then(() => this.listing === run ? undefined : this.listing);
    this.listing = run; return run;
  }
  async fetchDrawers(generation: number): Promise<void> {
    try {
      const result = await this.api.call<{ drawers: Drawer[]; available_plugins: Plugin[] }>('/drawers');
      if (this.disposed || generation !== this.listGeneration) return;
      for (const [id, known] of this.issues) if (known.delete('drawers') && !known.size) this.issues.delete(id);
      this.available = result.available_plugins || []; this.applyDrawers(result.drawers || []);
    } catch (e) {
      if (this.disposed || generation !== this.listGeneration) return;
      for (const controller of [...this.controllers.values()]) if (controller.host) this.setSyncIssue(controller.id, 'drawers', errorText(e));
    }
  }
  syncIssue(id: string, source?: SyncSource): string {
    const known = this.issues.get(id); return (source ? known?.get(source) : known && [...new Set(known.values())].join('\n')) || '';
  }
  setSyncIssue(id: string, source: SyncSource, text: string): void {
    const known = this.issues.get(id) ?? new Map<SyncSource, string>();
    if (this.disposed || (known.get(source) ?? '') === text || this.missing(id) && !this.lost.has(id)) return;
    if (text) known.set(source, text); else known.delete(source);
    if (known.size) this.issues.set(id, known); else this.issues.delete(id);
    this.controllers.get(id)?.syncDrawer(); this.renderHandles();
  }
  applyDrawers(rows: readonly Drawer[]): void {
    this.drawers.clear(); for (const drawer of rows) { this.drawers.set(drawer.drawer_id, drawer); this.lost.delete(drawer.drawer_id); }
    // Releasing one below trims, which must already know every drawer that is lost.
    for (const controller of this.controllers.values()) if (!this.drawers.has(controller.id)) this.lost.set(controller.id, controller.drawer);
    for (const controller of [...this.controllers.values()]) {
      const drawer = this.drawers.get(controller.id);
      if (drawer) { controller.update(drawer); continue; }
      if (this.floating === controller) this.closeFloating();
      this.docking?.release(controller.id);
    }
    for (const drawer of rows) this.syncTarget(drawer);
    for (const id of [...(this.docking?.targets.keys() ?? [])]) if (!this.drawers.has(id)) this.docking!.release(id);
    this.trim(); this.renderHandles(); this.ensureAdd();
  }
  syncTarget(drawer: Drawer): void {
    const id = drawer.drawer_id, { docking } = this, state = availability(drawer, this.available), controller = this.controllers.get(id); if (!docking || state === 'pending') return;
    const target = docking.targets.get(id);
    if (state === 'unavailable') {
      if (!target) return;
      const floating = !!controller && this.floating === controller;
      docking.release(id); // Synchronously ends the core's view. The sheet keeps showing why.
      if (floating) this.openLocal(id);
      return;
    }
    if (target) {
      // The picker label is fixed at registration. Refresh it while nothing is mounted.
      if (target.spec.title === dockSpec(drawer).title || controller?.host) return;
      docking.release(id);
    }
    if (docking.register(drawer) && this.floating?.id === id && this.locals.has(this.floating)) void docking.cards.focusOrCreateGlobal(dockSpec(drawer), 'drawer');
    this.controllers.get(id)?.syncDrawer();
  }
  canDock(id: string): boolean { return !!this.docking?.has(id); }
  get cardMenu(): boolean { return !!this.docking?.cards.refreshGlobalMenu; }
  ensure(id: string): TargetController | null {
    const drawer = this.drawers.get(id) || this.lost.get(id); if (!drawer || this.disposed) return null;
    let controller = this.controllers.get(id);
    if (!controller) controller = new TargetController(this, drawer);
    this.controllers.delete(id); this.controllers.set(id, controller); return controller;
  }
  // Oldest first: unhosted targets without drafts beyond the cap, and any
  // drawer the server no longer has once its drafts are settled.
  trim(): void {
    const idle = [...this.controllers.values()].filter(c => !c.host && !c.hasUnsavedDrafts());
    const gone = idle.filter(c => !this.drawers.has(c.id)), kept = idle.filter(c => this.drawers.has(c.id));
    for (const controller of [...gone, ...kept.slice(0, Math.max(0, kept.length - dormantCap))]) { controller.dispose(); this.controllers.delete(controller.id); }
    for (const id of [...this.lost.keys()]) if (!this.controllers.has(id)) this.lost.delete(id);
    for (const id of [...this.issues.keys()]) if (this.missing(id) && !this.lost.has(id)) this.issues.delete(id);
  }
  releaseDirectory(plugin: string, workspace: string, except: TargetController): void {
    for (const c of this.controllers.values()) if (c !== except && c.host && c.drawer.plugin_id === plugin && c.workspace === workspace) return;
    releaseUserDirectory(plugin, workspace);
  }

  // --- placement ---------------------------------------------------------------------
  drawerHost(): DrawerHost | null { return this.disposed ? null : this.floatingSheet.host(); }
  adopt(target: DockSpec): TargetController {
    const controller = target.kind === 'ext-chat' || target.kind === 'ext-mail' ? this.ensure(target.data.drawer_id) : null;
    if (!controller) throw new Error('Unknown extension drawer'); return controller;
  }
  hosted(controller: TargetController, host: DockHost): void {
    if (host.mode === 'drawer' && this.floating && this.floating !== controller) this.park(this.floating);
    const local = this.locals.get(controller);
    controller.attach(host);
    if (local && local.body !== host.body) { this.locals.delete(controller); local.release(); }
    if (host.mode === 'drawer') {
      const opening = this.floating !== controller; this.floating = controller; host.body.hidden = false; this.floatingSheet.open(controller);
      if (opening) for (const name of ['ws:drawer-open', 'tk:drawer-open']) document.dispatchEvent(new CustomEvent(name, { detail: { extChat: true } }));
    } else if (this.floating === controller) { this.floating = null; this.floatingSheet.close(); }
    this.renderHandles();
  }
  unhosted(controller: TargetController): void {
    if (this.floating === controller) { this.floating = null; this.floatingSheet.close(); }
    controller.sleep(); controller.host = null; controller.root.remove(); this.releaseDirectory(controller.drawer.plugin_id, controller.workspace, controller);
    if (!this.disposed) { this.trim(); this.renderHandles(); }
  }
  focused(controller: TargetController): void {
    if (controller.host?.mode === 'global') controller.focus();
    // A picker found a closed drawer whose release is still queued.
    else if (this.floating !== controller) queueMicrotask(() => this.openOrFocus(controller.id));
  }
  // Reopened while its release was queued: the core must keep it.
  mayClose(controller: TargetController): boolean { return controller.host?.mode !== 'drawer' || this.floating !== controller; }
  resized(controller: TargetController): void { if (this.floating === controller) this.floatingSheet.sheet.dataset.detailMode = controller.root.dataset.detailMode!; }
  // Leaves the sheet now. The core gives up its view when its queue allows.
  park(controller: TargetController): void {
    this.floating = null; this.floatingSheet.close(); controller.tab = controller.drawer.domain;
    const local = this.locals.get(controller);
    if (local) { this.locals.delete(controller); this.unhosted(controller); local.release(); return; }
    this.renderHandles();
    controller.sleep(); controller.tab = controller.drawer.domain; if (controller.host) controller.host.body.hidden = true;
    this.releaseDirectory(controller.drawer.plugin_id, controller.workspace, controller);
    void this.docking?.cards.removeGlobalPanel(dockSpec(controller.drawer));
  }
  // Without a gallery, or while the service is unavailable, the hub shows the
  // sheet itself. The core takes the same live view over when it mounts it.
  openLocal(id: string): void {
    const controller = this.ensure(id); if (!controller || controller.host) return;
    const host = this.floatingSheet.host(); this.locals.set(controller, host); this.hosted(controller, host); controller.setLease(true);
  }
  openOrFocus(id: string): void {
    const controller = this.ensure(id); if (!controller) return;
    this.add.close(); this.wanted = id; if (this.floating === controller) return;
    const { docking } = this;
    if (!docking?.has(id)) { this.openLocal(id); return; }
    const host = controller.host;
    if (host?.mode === 'drawer') { this.hosted(controller, { mode: 'drawer', body: host.body, release() {} }); controller.setLease(controller.granted); }
    void docking.cards.focusOrCreateGlobal(dockSpec(controller.drawer), 'drawer').then(ok => {
      if (this.disposed) return;
      if (this.wanted !== id) { if (ok && this.floating?.id === id) this.park(this.floating); }
      else if (!ok && !controller.disposed) this.openLocal(id);
    });
  }
  dock(controller: TargetController): Promise<unknown> { return this.docking ? this.docking.cards.dockGlobal(dockSpec(controller.drawer)) : Promise.resolve(false); }
  float(controller: TargetController): Promise<unknown> { this.wanted = controller.id; return this.docking ? this.docking.cards.floatGlobal(dockSpec(controller.drawer)) : Promise.resolve(false); }
  closeFloating(): void { this.wanted = ''; if (this.floating) this.park(this.floating); }
  // Synchronous: the rail and the shell bridge continue as soon as it returns.
  close(controller?: TargetController): void { if (!controller) this.add.close(); if (!controller || this.floating === controller) this.closeFloating(); }
  // Reached only through a hold-to-confirm control, so drafts go with it.
  async remove(controller: TargetController): Promise<void> {
    const { id, drawer } = controller;
    try {
      if (!this.missing(id)) await this.api.call('/drawers/' + encodeURIComponent(id), 'DELETE');
      controller.discard();
      if (this.floating === controller) this.closeFloating();
      else if (controller.host?.mode === 'global') await this.docking?.cards.removeGlobalPanel(dockSpec(drawer));
      this.releaseDirectory(drawer.plugin_id, controller.workspace, controller); await this.reload();
    } catch (e) { controller.setProblem(errorText(e)); }
  }

  // --- top handles --------------------------------------------------------------------
  ensureAdd(): void {
    let add = document.getElementById('tkadd');
    if (!add) { add = button('', () => {}, 'tk-handle tk-add'); add.id = 'tkadd'; add.append(icon('plus')); this.handles.append(add); }
    add.title = tr("js.extchat.add"); add.setAttribute('aria-label', add.title); add.setAttribute('aria-haspopup', 'menu');
  }
  renderHandles(): void {
    const open = (d: Drawer): boolean => this.floating?.id === d.drawer_id, plugin = (d: Drawer): string => this.available.find(p => p.plugin_id === d.plugin_id)?.name || d.plugin_id;
    const rows = [...this.drawers.values()].filter(d => !d.hidden); for (const [id, d] of this.lost) if (this.controllers.get(id)?.hasUnsavedDrafts()) rows.push({ ...d, plugin_status: 'stopped', unread_count: 0, unread_mention_count: 0 });
    this.keyed.update(rows, d => d.drawer_id, d => {
      const b = button('', () => { if (this.floating?.id === d.drawer_id) this.closeFloating(); else this.openOrFocus(d.drawer_id); }, 'tk-handle ec-handle' + (open(d) ? ' open' : ''));
      b.dataset.extChatDrawer = d.drawer_id; b.setAttribute('aria-expanded', String(open(d))); b.setAttribute('aria-controls', 'ecdrawer'); b.style.setProperty('--ec-accent', drawerAccent(d.accent));
      b.title = d.label || plugin(d);
      b.append(icon(d.domain === 'mail' ? 'mail' : 'messages-square'), el('span', 'hl', b.title));
      const off = ['stopped', 'error', 'rate_limited'].includes(d.plugin_status) || d.auth_state === 'reauth_required';
      const issue = !off && serviceOnline(d.plugin_status, d.auth_state) ? this.syncIssue(d.drawer_id) : '';
      const dot = el('span', 'ec-dot' + (off ? ' off' : issue ? ' warn' : '')); dot.title = issue ? syncIssueName() + ': ' + issue : statusLabel(d.plugin_status, d.auth_state); b.append(dot);
      if (d.unread_count || d.unread_mention_count) b.append(el('span', 'tk-badge', d.unread_mention_count ? '@' + d.unread_mention_count : String(d.unread_count)));
      b.append(icon(open(d) ? 'chevron-up' : 'chevron-down')); return b;
    }, d => JSON.stringify([d, open(d), plugin(d), this.syncIssue(d.drawer_id)]));
  }
}
