import type { Tab } from './capabilities.ts';
import type { ChatView } from './chat-view.ts';
import type { MailDraftStore } from './mail-draft-store.ts';
import type { MailState } from './mail-list-model.ts';
import type { ViewSnapshot } from './snapshot.ts';

// Clean views of other workspaces and tabs kept per target. Drafts never count.
export const cleanSnapshotCap = 4;

const snapshotKey = (workspace: string, tab: Tab): string => JSON.stringify([workspace, tab]);

// What one target keeps in memory for views that are not on screen.
export class ViewResidency {
  readonly snapshots = new Map<string, ViewSnapshot>();
  // Mail keeps its drafts and its look by workspace. Both outlive the view.
  readonly draftStores = new Map<string, MailDraftStore>(); readonly mailStates = new Map<string, MailState>();
  readonly openStore: (workspace: string) => MailDraftStore; readonly current: () => string;
  // current() names the workspace on screen, whose store is never trimmed.
  constructor(openStore: (workspace: string) => MailDraftStore, current: () => string) { this.openStore = openStore; this.current = current; }

  hasUnsavedDrafts(): boolean {
    for (const snapshot of this.snapshots.values()) if (snapshot.dirty) return true;
    for (const store of this.draftStores.values()) if (store.hasUnsavedDrafts()) return true;
    return false;
  }
  drafts(workspace: string): MailDraftStore {
    const store = this.draftStores.get(workspace) || this.openStore(workspace);
    this.draftStores.delete(workspace); this.draftStores.set(workspace, store); this.trimDrafts(); return store;
  }
  // Oldest first. A store with work the server has not taken is never dropped.
  trimDrafts(): void {
    const clean = [...this.draftStores].filter(([workspace, store]) => workspace !== this.current() && !store.hasUnsavedDrafts());
    for (const [workspace, store] of clean.slice(0, Math.max(0, clean.length - cleanSnapshotCap))) { store.dispose(); this.draftStores.delete(workspace); }
  }
  snapshot(workspace: string, tab: Tab): ViewSnapshot | undefined { return this.snapshots.get(snapshotKey(workspace, tab)); }
  dropSnapshot(workspace: string, tab: Tab): void { this.snapshots.delete(snapshotKey(workspace, tab)); }
  keepSnapshot(workspace: string, tab: Tab, snapshot: ViewSnapshot): void {
    const key = snapshotKey(workspace, tab); this.snapshots.delete(key); this.snapshots.set(key, snapshot);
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
  settle(clientID: string, live: readonly ChatView[]): void {
    for (const snapshot of this.snapshots.values()) {
      for (const pane of snapshot.panes) {
        const parts = [pane, ...pane.threads, ...(pane.openThread ? [pane.openThread] : [])];
        for (const part of parts) part.attempts = part.attempts.filter(a => a.payload.client_msg_id !== clientID);
        pane.dirty = parts.some(part => part.composer.dirty || part.attempts.length > 0);
      }
      snapshot.dirty = snapshot.panes.some(pane => pane.dirty);
    }
    for (const view of live) {
      for (const pane of [...view.retainedPanes()]) {
        if (!pane.attempts.delete(clientID)) continue;
        pane.rows = pane.rows.filter(m => m.client_msg_id !== clientID || m.delivery_state === 'committed');
        pane.render(); pane.options.settled?.();
      }
    }
  }
  // Each store starts its last saves and guards the page until they settle.
  discardDrafts(): void { for (const store of this.draftStores.values()) store.dispose(); this.draftStores.clear(); }
  discard(): void { this.snapshots.clear(); this.mailStates.clear(); this.discardDrafts(); }
}
