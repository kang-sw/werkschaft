import type { ChatAPI, Plugin } from './api.ts';
import type { TargetController } from './controller.ts';
import type { MailSource } from './mail-list-model.ts';
import type { NoticePrefs } from './notifications.ts';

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
