import { button, el, holdButton, icon, tr } from './api.ts';
import type { Challenge, Drawer, Runtime } from './api.ts';
import type { NoticePrefs, NoticeState } from './notifications.ts';
import type { DockHost, DockMenuItem } from '../lib/global-docking-contract.ts';

export type ExtHost = Pick<DockHost, 'mode' | 'body'>;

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

export interface ServiceState { status: string; auth: string; challenge: Challenge | undefined; online: boolean }
// A runtime that cannot be read again may be out of date. The drawer list
// knows the service then, and it is what the top handle shows.
export function serviceState(drawer: Drawer, runtime: Runtime | null, unreadable: boolean): ServiceState {
  const now = unreadable ? null : runtime, challenge = runtime?.active_challenge;
  const status = now?.status ?? drawer.plugin_status, auth = now?.auth_state ?? drawer.auth_state;
  return { status, auth, challenge, online: !challenge && serviceOnline(status, auth) };
}

// The gallery card around a docked view has a title bar with icon, name and
// actions. A host without one keeps the header inside the view.
export function cardBar(host: ExtHost | null): HTMLElement | null {
  if (host?.mode !== 'global') return null;
  return host.body.closest('.bc-in')?.querySelector<HTMLElement>('.bc-hd .bc-acts') ?? null;
}

function noticeLabel(state: NoticeState): string {
  return state === 'on' ? tr("js.extchat.notices_on") : state === 'muted' ? tr("js.extchat.notices_muted") : tr("js.extchat.notices_off");
}

// What the header and its menus show right now.
export interface HeaderState {
  drawer: Drawer; service: ServiceState; issue: string;
  // The workspaces to choose from. Empty when there is no choice.
  workspace: string; choices: Runtime['workspaces'];
  notices: NoticePrefs | undefined;
  docked: boolean; dockable: boolean;
  // The card's title bar, if it has one, and whether the card's own menu lists menuItems().
  bar: HTMLElement | null; cardMenu: boolean;
}

// Where the header reads that state, and what its controls do.
export interface HeaderPort {
  state(): HeaderState;
  active(): boolean;
  // A Dock or Float ended, so whatever waited for it can be drawn.
  moved(): void;
  selectWorkspace(workspace: string): void;
  sync(): void;
  rename(): void;
  inspect(): void;
  authenticate(challenge: Challenge): void;
  dock(): Promise<unknown>;
  float(): Promise<unknown>;
  close(): void;
  remove(): void;
}

// The title and controls of one target, inside its view or in its card's bar.
export class ControllerHeader {
  readonly root: HTMLElement; readonly port: HeaderPort; readonly host = el('header', 'ec-header');
  // The header controls while a card's own title bar carries them.
  readonly chrome = el('span', 'ec-dock-chrome');
  signature = '';
  // A Dock or Float is in flight. Its focused button must stay in place.
  moving = false;
  // The move replaced its focused button, leaving focus on nothing.
  stranded = false;

  constructor(root: HTMLElement, port: HeaderPort) {
    this.root = root; this.port = port;
    // A press here must not start dragging the card.
    this.chrome.addEventListener('pointerdown', e => { e.stopPropagation(); });
  }

  leaveBar(): void { this.chrome.remove(); this.chrome.replaceChildren(); this.signature = ''; delete this.root.dataset.chrome; }
  clear(): void { this.leaveBar(); this.host.replaceChildren(); }
  // For ⋯ in the drawer, and for the card's own menu, which also takes over the
  // workspace choice and the bell.
  menuItems(docked: boolean, { workspace, choices, notices } = this.port.state()): DockMenuItem[] {
    const { port } = this, state = notices?.state(), items: DockMenuItem[] = [];
    if (docked) for (const w of choices) items.push({ act: 'workspace:' + w.workspace_ext_id, label: w.display_name, checked: w.workspace_ext_id === workspace, run: () => port.selectWorkspace(w.workspace_ext_id) });
    items.push({ act: 'rename', label: tr("js.extchat.rename"), run: () => port.rename() }, { act: 'refresh', label: tr("js.extchat.refresh"), run: () => port.sync() },
      { act: 'capabilities', label: tr("js.extchat.capabilities"), run: () => port.inspect() });
    if (docked && notices && state) items.push({ act: 'notices', label: noticeLabel(state), run: () => { void notices.toggle(); } });
    if (notices && state !== 'off') items.push({ act: 'notices-off', label: tr("js.extchat.notices_disable"), run: () => notices.disable() });
    items.push({ act: 'remove-drawer', label: tr("js.extchat.remove_drawer"), cls: 'danger', hold: true, run: () => port.remove() });
    return items;
  }
  render(): void {
    const { port } = this, state = port.state(), { drawer: d, service, issue, workspace, choices, notices, docked, dockable, bar } = state;
    // The card's own menu has the rest.
    const brief = !!bar && state.cardMenu;
    const signature = JSON.stringify([d.label, d.accent, service, issue, docked, dockable, !!bar, brief || [choices, workspace, notices?.state()]]);
    if (signature === this.signature && (!bar || this.chrome.parentElement === bar)) return;
    this.signature = signature;
    const controls: HTMLElement[] = [];
    if (!brief && choices.length) {
      const select = el('select', 'ec-workspace'); select.setAttribute('aria-label', tr("js.extchat.workspace"));
      for (const w of choices) { const option = el('option', '', w.display_name); option.value = w.workspace_ext_id; select.append(option); }
      select.value = workspace; select.onchange = () => port.selectWorkspace(select.value); controls.push(select);
    }
    controls.push(this.statusControl(service, issue));
    if (!brief) { if (notices) controls.push(this.bell(notices)); controls.push(this.overflow(state)); }
    if (docked) controls.push(this.moveButton('float', "js.tk.drawer.float", () => port.float()));
    else if (dockable) controls.push(this.moveButton('dock', "js.tk.drawer.dock", () => port.dock()));
    if (!docked) { const close = button('×', () => port.close(), 'ec-close'); close.title = tr("js.extchat.close"); close.setAttribute('aria-label', close.title); controls.push(close); }
    this.host.replaceChildren(icon(d.domain === 'mail' ? 'mail' : 'messages-square'), el('strong', 'ec-title', d.label || d.plugin_id));
    if (bar) { this.chrome.replaceChildren(...controls); bar.append(this.chrome); this.root.dataset.chrome = 'card'; }
    else { this.host.append(...controls); delete this.root.dataset.chrome; }
  }
  // Healthy is a quiet dot. Anything else says what is wrong, and a pending
  // sign-in can be answered from there. A service that is down explains mail
  // that cannot be read, so its state comes first.
  statusControl({ status, auth, challenge, online }: ServiceState, issue: string): HTMLElement {
    const label = statusLabel(status, auth);
    if (online && issue) {
      const name = syncIssueName(), pill = button(name, () => this.port.sync(), 'ec-status ec-sync-issue');
      pill.title = issue + '\n' + tr("js.extchat.refresh"); pill.setAttribute('aria-label', name + ': ' + pill.title); return pill;
    }
    if (online) { const dot = el('span', 'ec-live'); dot.title = label; dot.setAttribute('role', 'img'); dot.setAttribute('aria-label', label); return dot; }
    const pill = button(label, () => { if (challenge) this.port.authenticate(challenge); }, 'ec-status'); pill.disabled = !challenge; pill.title = challenge ? tr("js.extchat.reauth") : label; return pill;
  }
  overflow(state: HeaderState): HTMLElement {
    const more = el('details', 'ec-overflow'), summary = el('summary', '', '⋯'), menu = el('div', 'ec-menu'); summary.title = tr("js.extchat.more"); summary.setAttribute('aria-label', summary.title);
    for (const { label, hold, run } of this.menuItems(false, state)) { const act = (): void => { more.open = false; run(); }; menu.append(hold ? holdButton(label, act) : button(label, act)); }
    more.append(summary, menu); return more;
  }
  bell(notices: NoticePrefs): HTMLButtonElement {
    const state = notices.state(), b = button('', () => { void notices.toggle(); }, 'ec-icon-button ec-bell');
    b.dataset.state = state; b.append(icon(state === 'on' ? 'bell' : state === 'muted' ? 'bell-off' : 'bell-plus'));
    b.title = noticeLabel(state); b.setAttribute('aria-label', b.title); return b;
  }
  moveButton(name: 'dock' | 'float', key: string, move: () => Promise<unknown>): HTMLButtonElement {
    // Native disabling would blur the button, and the core drops a move whose
    // focus went away.
    const b = button('', () => {
      if (this.moving) return;
      this.moving = true; b.setAttribute('aria-disabled', 'true');
      void move().finally(() => {
        this.moving = false; b.removeAttribute('aria-disabled'); this.port.moved();
        if (!b.isConnected) { this.stranded = true; this.recoverFocus(); }
      });
    }, 'ec-button ec-' + name);
    b.title = tr(key); b.setAttribute('aria-label', b.title); b.append(icon(name)); return b;
  }
  // A docked card can become active only after its move settled. Focus the user
  // has put somewhere else by then stays there.
  recoverFocus(): void {
    if (!this.stranded || !this.port.active()) return;
    this.stranded = false; if (document.activeElement === document.body && document.hasFocus()) this.root.focus({ preventScroll: true });
  }
}
