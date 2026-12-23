import type { DockAdapter, DockHost, DockSpec, GlobalDocking } from '../lib/global-docking-contract.ts';
import type { Drawer, Plugin } from './api.ts';
import type { TargetController } from './controller.ts';

export type DrawerHost = Extract<DockHost, { mode: 'drawer' }>;

// The domain a drawer was created for names its card. Tabs that come and go
// with capabilities never do, so one drawer cannot own two cards.
export function dockSpec(drawer: Drawer): DockSpec {
  return { kind: drawer.domain === 'mail' ? 'ext-mail' : 'ext-chat', title: drawer.label || drawer.plugin_id, data: { drawer_id: drawer.drawer_id } };
}

export type Availability = 'ready' | 'pending' | 'unavailable';
// A pending service keeps whatever registration it has: a restart that only
// passes through "starting" does not take a docked card down.
export function availability(drawer: Drawer, plugins: readonly Plugin[]): Availability {
  const plugin = plugins.find(p => p.plugin_id === drawer.plugin_id);
  if (drawer.workspace_removed || ['stopped', 'error', 'failed'].includes(drawer.plugin_status)) return 'unavailable';
  if (['reauth_required', 'needs_auth', 'unauthenticated'].includes(drawer.auth_state) || drawer.plugin_status === 'reauth_required') return 'unavailable';
  if (drawer.plugin_status === 'starting') return 'pending';
  return plugin?.capabilities_known && plugin.capabilities.includes(drawer.domain) ? 'ready' : 'unavailable';
}

// The gallery's docking surface, or null on pages without a gallery.
export function findDocking(win: Window): GlobalDocking | null {
  const cards = (win as Window & { WsCards?: Partial<GlobalDocking> & { gallery?(): unknown } }).WsCards;
  return cards?.registerGlobalKind && cards.registerGlobalTarget && cards.focusOrCreateGlobal && cards.gallery?.() ? cards as GlobalDocking : null;
}

export interface AdapterHub {
  drawerHost(): DrawerHost | null;
  adopt(target: DockSpec): TargetController;
  hosted(controller: TargetController, host: DockHost): void;
  unhosted(controller: TargetController): void;
  focused(controller: TargetController): void;
  mayClose(controller: TargetController): boolean;
}

// The core owns placement, persistence and rollback. The controller and its
// root are the live handle it moves.
export function dockAdapter(hub: AdapterHub, icon: string): DockAdapter<TargetController> {
  return {
    icon,
    drawer: () => hub.drawerHost(),
    mount(host, target) { const controller = hub.adopt(target); hub.hosted(controller, host); return controller; },
    detach(controller, source) {
      controller.setLease(false); // Saves scroll while the root is still in the document.
      return controller.root.parentElement === source.body ? controller : false;
    },
    attach(controller, destination) { hub.hosted(controller, destination); },
    focus(controller) { hub.focused(controller); },
    // Work starts only with the lease from resume(), after shown().
    shown() {},
    hidden(controller) { controller.setGranted(false); },
    resume(controller) { controller.setGranted(true); return () => controller.setGranted(false); },
    closing: controller => hub.mayClose(controller),
    unmount(controller) { hub.unhosted(controller); },
  };
}

// Both kinds register once per document, targets as they come and go.
export class DockTargets {
  readonly cards: GlobalDocking; readonly kinds = new Set<string>();
  readonly targets = new Map<string, { spec: DockSpec; release(): void }>();
  constructor(cards: GlobalDocking, hub: AdapterHub) {
    this.cards = cards;
    // Names from the dashboard's vendored icons, which have no chat or mail glyph.
    if (cards.registerGlobalKind('ext-chat', dockAdapter(hub, 'panel-left'))) this.kinds.add('ext-chat');
    if (cards.registerGlobalKind('ext-mail', dockAdapter(hub, 'file-text'))) this.kinds.add('ext-mail');
  }
  has(id: string): boolean { return this.targets.has(id); }
  // Registering can mount a saved card before this returns.
  register(drawer: Drawer): boolean {
    const spec = dockSpec(drawer); if (this.has(drawer.drawer_id) || !this.kinds.has(spec.kind)) return false;
    const release = this.cards.registerGlobalTarget(spec); if (!release) return false;
    this.targets.set(drawer.drawer_id, { spec, release }); return true;
  }
  // The core destroys the target's view, if any, before this returns.
  release(id: string): void { const target = this.targets.get(id); if (target) { this.targets.delete(id); target.release(); } }
  dispose(): void { for (const id of [...this.targets.keys()]) this.release(id); }
}
