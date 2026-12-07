import { resolveInitialTab } from "./pack-sync.ts";
import { BACKDROP_ORDER, studioBackdrop } from "./backdrop.ts";
import type { BackgroundId } from "./backdrop.ts";
import { isSnapFps } from "./frame-snap.ts";
import type { SnapFps } from "./frame-snap.ts";

export const STUDIO_LAYOUT_KEY = "ws.rig-studio.layout.v1";
export interface StudioLayout {
  version: 1;
  chatWidth: number;
  chatCollapsed: boolean;
  inspectorOpen: boolean;
  drawerExpanded: boolean;
  activeTab: "timeline" | "calibration" | "sm";
  explorerOpen: boolean;
  pipVisible: boolean;
  pipCollapsed: boolean;
  grid: boolean;
  jointDots: boolean;
  quadView?: boolean;
  laneScope?: "all" | "active";
  compact?: boolean;
  snapFps?: SnapFps;
  onionCount?: 1 | 2;
  onionStride?: 1 | 3 | 6;
  background: BackgroundId;
}
type StoragePort = Pick<Storage, "getItem" | "setItem">;
export function clampChatWidth(value: number, viewport: number): number {
  const max = Math.max(0, Math.min(480, Number.isFinite(viewport) ? viewport - 64 : 480));
  return Math.min(max, Math.max(Math.min(280, max), Number.isFinite(value) ? value : 344));
}
export function validateLayout(value: unknown, viewport: number): StudioLayout | undefined {
  if (!value || typeof value !== "object" || Array.isArray(value)) return;
  const v = value as Record<string, unknown>;
  const booleans = ["chatCollapsed", "inspectorOpen", "drawerExpanded", "explorerOpen", "pipVisible", "pipCollapsed", "grid", "jointDots"];
  if (v.version !== 1 || typeof v.chatWidth !== "number" || !Number.isFinite(v.chatWidth)
    || booleans.some(key => typeof v[key] !== "boolean")
    || (v.quadView !== undefined && typeof v.quadView !== "boolean")
    || (v.laneScope !== undefined && v.laneScope !== "all" && v.laneScope !== "active")
    || (v.compact !== undefined && typeof v.compact !== "boolean")
    || (v.snapFps !== undefined && !isSnapFps(v.snapFps))
    || (v.onionCount !== undefined && v.onionCount !== 1 && v.onionCount !== 2)
    || (v.onionStride !== undefined && v.onionStride !== 1 && v.onionStride !== 3 && v.onionStride !== 6)
    || typeof v.activeTab !== "string" || !["timeline", "calibration", "sm"].includes(v.activeTab)
    || !BACKDROP_ORDER.includes(v.background as BackgroundId)) return;
  return { version: 1, chatWidth: clampChatWidth(v.chatWidth, viewport),
    chatCollapsed: v.chatCollapsed, inspectorOpen: v.inspectorOpen, drawerExpanded: v.drawerExpanded,
    explorerOpen: v.explorerOpen, pipVisible: v.pipVisible, pipCollapsed: v.pipCollapsed,
    grid: v.grid, jointDots: v.jointDots, quadView: v.quadView ?? false,
    laneScope: v.laneScope ?? "all", compact: v.compact ?? false, snapFps: v.snapFps ?? 0,
    onionCount: v.onionCount ?? 1, onionStride: v.onionStride ?? 6,
    activeTab: v.activeTab, background: v.background } as StudioLayout;
}
export function readLayout(storage: () => StoragePort, viewport: number): StudioLayout | undefined {
  try { return validateLayout(JSON.parse(storage().getItem(STUDIO_LAYOUT_KEY) ?? "null"), viewport); } catch { return; }
}
export function saveLayout(storage: () => StoragePort, layout: StudioLayout): void {
  try { storage().setItem(STUDIO_LAYOUT_KEY, JSON.stringify(layout)); } catch { /* Browser storage is optional. */ }
}

/** Reads existing UI state; restores through controls so rendering state stays authoritative. */
export function mountStudioLayout(doc: Document = document, bootTab?: string) {
  const view = doc.defaultView;
  if (!view) return { restoreTab() {} };
  const storage = () => view.localStorage;
  const saved = readLayout(storage, view.innerWidth);
  const el = (id: string) => doc.getElementById(id);
  const app = el("studioApp"), drawer = el("studioDrawer");
  const explorer = el("studioExplorer") as HTMLDetailsElement | null;
  const backdrop = studioBackdrop(doc);
  const checked = (id: string) => el(id)?.getAttribute("aria-checked") === "true";
  const pressed = (id: string) => el(id)?.getAttribute("aria-pressed") === "true";
  const expanded = (id: string) => el(id)?.getAttribute("aria-expanded") !== "false";
  const toggle = (id: string, current: boolean, desired: boolean) => { if (current !== desired) el(id)?.click(); };
  if (saved) {
    app?.style.setProperty("--chat-w", saved.chatWidth + "px");
    toggle("studioChatToggle", !app?.classList.contains("rsa-chat-collapsed"), !saved.chatCollapsed);
    toggle("btnInspectorToggle", expanded("btnInspectorToggle"), saved.inspectorOpen);
    toggle("btnDrawerExpand", !!drawer?.classList.contains("rs-drawer-expanded"), saved.drawerExpanded);
    if (explorer) explorer.open = saved.explorerOpen;
    toggle("btnGridToggle", checked("btnGridToggle"), saved.grid);
    toggle("btnJointDots", checked("btnJointDots"), saved.jointDots);
    toggle("btnQuadView", pressed("btnQuadView"), !!saved.quadView);
    toggle("btnLaneScope", pressed("btnLaneScope"), saved.laneScope === "active");
    toggle("btnCompact", pressed("btnCompact"), !!saved.compact);
    el("w2Snap" + (saved.snapFps ?? 0))?.click();
    toggle("btnPipVisible", !el("pipCard")?.hidden, saved.pipVisible);
    toggle("btnPipToggle", expanded("btnPipToggle"), !saved.pipCollapsed);
    backdrop.set(saved.background);
  }
  if (drawer) {
    drawer.dataset.onionCount = String(saved?.onionCount ?? 1);
    drawer.dataset.onionStride = String(saved?.onionStride ?? 6);
  }
  // Model loading may delay pack/tab hydration indefinitely. Early chrome saves
  // and pagehide must retain the saved tab until hydration or an explicit choice.
  // Use the same server-normalized query token and fragment parser as pack().
  const initialTab = resolveInitialTab(bootTab, new URL(view.location.href).hash);
  const explicitTab = initialTab === "timeline" || initialTab === "calibration" || initialTab === "sm" ? initialTab : undefined;
  let pendingTab = explicitTab ?? saved?.activeTab;
  let tabRestored = false;
  let last = "";
  const persist = () => {
    const mode = drawer?.dataset.drawerMode;
    const layout: StudioLayout = {
      version: 1, chatWidth: clampChatWidth(parseFloat(app?.style.getPropertyValue("--chat-w") || "344"), view.innerWidth),
      chatCollapsed: !!app?.classList.contains("rsa-chat-collapsed"),
      inspectorOpen: expanded("btnInspectorToggle"),
      drawerExpanded: !!drawer?.classList.contains("rs-drawer-expanded"),
      activeTab: pendingTab ?? (mode === "sm" || mode === "calibration" ? mode : "timeline"),
      explorerOpen: !!explorer?.open, pipVisible: !el("pipCard")?.hidden,
      pipCollapsed: !expanded("btnPipToggle"), grid: checked("btnGridToggle"),
      jointDots: checked("btnJointDots"), quadView: pressed("btnQuadView"), background: backdrop.id(),
      laneScope: pressed("btnLaneScope") ? "active" : "all", compact: pressed("btnCompact"),
      snapFps: isSnapFps(Number(el("w2Snap")?.dataset.fps)) ? Number(el("w2Snap")?.dataset.fps) as SnapFps : 0,
      onionCount: drawer?.dataset.onionCount === "2" ? 2 : 1,
      onionStride: drawer?.dataset.onionStride === "1" ? 1 : drawer?.dataset.onionStride === "3" ? 3 : 6,
    };
    const json = JSON.stringify(layout);
    if (json !== last) { last = json; saveLayout(storage, layout); }
  };
  // Observe only chrome attributes, never animated stage or authoring content.
  const observer = view.MutationObserver ? new view.MutationObserver(persist) : undefined;
  for (const id of ["studioApp", "studioDrawer", "btnInspectorToggle", "studioExplorer", "pipCard", "btnPipToggle", "btnGridToggle", "btnJointDots", "btnQuadView", "btnLaneScope", "btnCompact", "w2Snap"]) {
    const node = el(id);
    if (node) observer?.observe(node, { attributes: true, attributeFilter: ["class", "style", "hidden", "open", "aria-expanded", "aria-checked", "aria-pressed", "data-drawer-mode", "data-fps", "data-onion-count", "data-onion-stride"] });
  }
  el("drawerTabs")?.addEventListener("click", event => {
    const tab = (event.target as HTMLElement).closest?.<HTMLElement>("[data-drawer-tab]")?.dataset.drawerTab;
    if (tab !== "timeline" && tab !== "calibration" && tab !== "sm") return;
    pendingTab = undefined;
    tabRestored = true;
    persist();
  });
  backdrop.subscribe(persist);
  explorer?.addEventListener("toggle", persist);
  view.addEventListener?.("pagehide", persist);
  view.addEventListener?.("resize", () => {
    const width = parseFloat(app?.style.getPropertyValue("--chat-w") || "344");
    app?.style.setProperty("--chat-w", clampChatWidth(width, view.innerWidth) + "px");
  });
  return { restoreTab() {
    if (tabRestored) return;
    tabRestored = true;
    if (saved && !explicitTab) doc.querySelector<HTMLElement>('[data-drawer-tab="' + saved.activeTab + '"]')?.click();
    pendingTab = undefined;
    persist();
  } };
}
