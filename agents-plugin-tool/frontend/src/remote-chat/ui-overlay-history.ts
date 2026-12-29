export interface OverlayOptions { preserveOnSelect?: boolean; }
interface Overlay { close(): void; preserveOnSelect: boolean; active: boolean; }
interface Turn { id: number; overlay?: Overlay; }
interface Pane { rcView: "chat" | "list"; roomId?: string; }
let mountSequence = 0;

/** One mount owns overlay turns at every mobile width; only phone panes navigate. */
export function createOverlayHistory(win: Window | null, options: {
  enabled: boolean; paneEnabled(): boolean; onPane(roomId?: string): void;
}) {
  let history: History | undefined;
  try { if (options.enabled) history = win?.history; } catch { /* Sandboxed history is optional. */ }
  const owner = `rc-overlay-${Date.now()}-${++mountSequence}`;
  const overlays: Overlay[] = [];
  const turns: Turn[] = [];
  let sequence = 0, destroyed = false, batching = false, reconciling = false, dirty = false;
  let pending: "overlay" | "pane" | "stale" | undefined;
  let requested: Pane | undefined;
  let pane: Pane = { rcView: "list" };
  function state() { try { return history?.state; } catch { return undefined; } }
  function paneOf(value: unknown): Pane {
    const s = value as Partial<Pane> | null;
    return s?.rcView === "chat" && typeof s.roomId === "string" ? { rcView: "chat", roomId: s.roomId } : { rcView: "list" };
  }
  function write(value: object, replace = false) {
    try { if (replace) history?.replaceState(value, ""); else history?.pushState(value, ""); return !!history; }
    catch { return false; }
  }
  function dismiss(overlay: Overlay) {
    if (!overlay.active) return;
    overlay.active = false;
    const index = overlays.indexOf(overlay); if (index >= 0) overlays.splice(index, 1);
    overlay.close();
  }
  function traverse(kind: "overlay" | "pane" | "stale") {
    pending = kind; // Set before back(): small embedded hosts can dispatch synchronously.
    try { history!.back(); }
    catch {
      history = undefined; // A denied traversal cannot be retried against its stale state.
      pending = undefined;
      turns.length = 0;
      if (kind === "pane") options.onPane();
      dirty = true;
    }
  }
  function sync() {
    if (pending || batching || destroyed) return;
    const current = state();
    if (current?.rcOverlay && !turns.some(turn => current.rcOverlay === owner && current.rcTurn === turn.id)) {
      traverse("stale"); return;
    }
    // A retained approval panel must also move above a newly selected chat.
    if (turns.length && (requested || turns.some(turn => !turn.overlay?.active))) { traverse("overlay"); return; }
    if (requested) {
      const next = requested; requested = undefined;
      if (next.rcView === "list") {
        pane = next;
        if (current?.rcView === "chat" && history) { traverse("pane"); return; }
        options.onPane();
      } else {
        pane = next;
        write(next, current?.rcView === "chat");
      }
    }
    if (!turns.length) pane = paneOf(state());
    for (const overlay of overlays) {
      if (turns.some(turn => turn.overlay === overlay)) continue;
      const turn = { id: ++sequence, overlay };
      if (write({ ...pane, rcOverlay: owner, rcTurn: turn.id })) turns.push(turn);
    }
  }
  function reconcile() {
    if (reconciling) { dirty = true; return; }
    reconciling = true;
    try { do { dirty = false; sync(); } while (dirty && !pending && !destroyed); }
    finally { reconciling = false; }
  }
  function popstate(event: PopStateEvent) {
    if (destroyed || !options.enabled) return;
    const value = event.state;
    const index = value?.rcOverlay === owner ? turns.findIndex(turn => turn.id === value.rcTurn) : -1;
    if (pending === "overlay") {
      pending = undefined;
      turns.splice(index + 1);
      reconcile(); return;
    }
    const panePop = pending === "pane", stalePop = pending === "stale"; pending = undefined;
    if (value?.rcOverlay && index < 0) {
      // Forward never resurrects a disposed registration, including a previous mount's.
      // Return to the valid entry, rather than replacing this entry with a duplicate
      // pane that would consume the next Back without returning to the list.
      if (history) traverse("stale");
      return;
    }
    if (stalePop) { reconcile(); return; }
    if (turns.length && index < turns.length - 1) {
      const removed = turns.splice(index + 1);
      batching = true;
      try { for (const turn of removed.reverse()) if (turn.overlay) dismiss(turn.overlay); }
      finally { batching = false; }
      reconcile(); return; // Closing an overlay never changes the pane beneath it.
    }
    if (!panePop && value?.rcOverlay) return;
    pane = paneOf(value);
    if (options.paneEnabled()) options.onPane(pane.roomId);
    reconcile();
  }
  if (options.enabled) win?.addEventListener?.("popstate", popstate);
  return {
    register(close: () => void, settings: OverlayOptions = {}) {
      if (destroyed || !options.enabled) return () => {};
      const overlay: Overlay = { close, preserveOnSelect: !!settings.preserveOnSelect, active: true };
      overlays.push(overlay); reconcile();
      return (navigate = true) => {
        if (!overlay.active || destroyed) return;
        overlay.active = false;
        const index = overlays.indexOf(overlay); if (index >= 0) overlays.splice(index, 1);
        if (!navigate) for (const turn of turns) if (turn.overlay === overlay) turn.overlay = undefined;
        if (navigate) reconcile();
      };
    },
    select(roomId: string) {
      if (destroyed || !options.enabled) return;
      batching = true;
      try { for (const overlay of [...overlays].reverse()) if (!overlay.preserveOnSelect) dismiss(overlay); }
      finally { batching = false; }
      if (options.paneEnabled()) requested = { rcView: "chat", roomId };
      reconcile();
    },
    back() {
      if (destroyed) return;
      const top = overlays.at(-1);
      if (top) { dismiss(top); reconcile(); return; }
      if (!options.enabled || !options.paneEnabled()) { options.onPane(); return; }
      requested = { rcView: "list" }; reconcile();
    },
    destroy() {
      if (destroyed) return; destroyed = true;
      if (options.enabled) win?.removeEventListener?.("popstate", popstate);
      overlays.length = turns.length = 0; requested = pending = undefined;
    },
  };
}
export type OverlayHistory = ReturnType<typeof createOverlayHistory>;
