import { studioNode, studioText } from "./inspector.ts";
import { getStudioPopoverLayer } from "./popover.ts";
import type { StudioPopoverHandle } from "./popover.ts";
import type { DrawerMode, StudioBridge, StudioItem } from "./bridge.ts";

export interface StudioDrawerCallbacks {
  editable: () => boolean;
  current: () => StudioItem | null;
  getSimStatus: () => string;
  setDrawerMode: (mode: DrawerMode) => void;
  updateMetadata: (description: string, expose: boolean) => void;
  applySource: (raw: string) => Promise<void>;
  convertV1: (key: string) => Promise<void>;
  toggleRows: () => void;
  onError: (err: unknown) => void;
}

export interface StudioDrawerHandle {
  sync(): void;
  closePopovers(): void;
  resetDeleteArm(): void;
  setConvertWarnings(warnings: string[], key?: string): void;
  timelineModeFor(item: StudioItem | null): DrawerMode;
}

/** Playback rates offered by the drawer speed menu (#popSpeed). */
export const STUDIO_SPEEDS = [0.25, 0.5, 0.75, 1, 1.25, 1.5, 2] as const;

/** Menu value → playback rate; malformed or zero reads as 1×, the rest clamps to 0.25–2.0. */
export function parseStudioSpeed(raw: unknown): number {
  return Math.min(2, Math.max(0.25, Number(raw) || 1));
}

export function formatStudioSpeed(speed: number): string {
  return speed.toFixed(2).replace(/0$/, "") + "×";
}

/** Visibility of the drawer's ⋯ timeline menu items for the current mode and item. */
export function timelineMenuState(mode: DrawerMode, item: StudioItem | null, editable: boolean, armed: boolean) {
  const v2 = mode === "timeline-v2";
  const clip = v2 && item?.kind === "clip-v2" ? item : null;
  const readOnly = !clip || !!clip.readOnly || !editable;
  return {
    v2,
    readOnly,
    exposed: !!clip?.expose_to_agent,
    exposeLabel: clip?.expose_to_agent ? "js.companion.rig_studio.drawer.make_private" : "js.companion.rig_studio.drawer.make_public",
    remove: !!clip && !readOnly && !clip.stdRef,
    removeLabel: armed ? "js.companion.rig_studio.deck.delete_confirm" : "js.companion.rig_studio.drawer.delete_clip",
    convert: mode === "timeline-v1" && item?.kind === "clip" && editable,
  };
}

export function mountStudioDrawer(S: StudioBridge, cb: StudioDrawerCallbacks): StudioDrawerHandle {
  const { state } = S;
  const byId = <T extends HTMLElement = HTMLElement>(id: string) => document.getElementById(id) as T | null;

  const drawer = byId("studioDrawer");
  const drawerTabs = byId("drawerTabs");
  const drawerTransport = byId("drawerTransport");
  const drawerTrackWrap = byId("drawerTrackWrap");
  const drawerV2Body = byId("drawerV2Body");
  const drawerV1Body = byId("drawerV1Body");
  const drawerCalBody = byId("drawerCalBody");
  const drawerSmBody = byId("drawerSmBody");
  const vpFocusName = byId("vpFocusName");
  const vpFocusBadge = byId("vpFocusBadge");
  const v1FormatBadge = byId("v1FormatBadge");
  const v1NoticeText = byId("v1NoticeText");
  const btnConvertV1 = byId<HTMLButtonElement>("btnConvertV1");
  const btnMenuConvertV1 = byId<HTMLButtonElement>("btnMenuConvertV1");
  const v1ConvertWarnBox = byId("v1ConvertWarnBox");
  const v1ConvertWarnings = byId("v1ConvertWarnings");
  const v1ConvertWarnDismiss = byId<HTMLButtonElement>("v1ConvertWarnDismiss");

  const btnSpeed = byId<HTMLButtonElement>("btnSpeed");
  const speedLabel = byId("speedLabel");
  const popSpeed = byId("popSpeed");
  const btnDrawerMore = byId<HTMLButtonElement>("btnDrawerMore");
  const popTimelineMore = byId("popTimelineMore");
  const v2ExposeBtn = byId<HTMLButtonElement>("v2ExposeBtn");
  const v2MetaBtn = byId<HTMLButtonElement>("v2MetaBtn");
  const v2MetaPop = byId("v2MetaPop");
  const v2DescInp = byId<HTMLInputElement>("v2DescInp");
  const v2ExposeChk = byId<HTMLInputElement>("v2ExposeChk");
  const v2SourceBtn = byId<HTMLButtonElement>("v2SourceBtn");
  const v2SourcePop = byId("v2SourcePop");
  const v2SourceArea = byId<HTMLTextAreaElement>("v2SourceArea");
  const v2SourceApply = byId<HTMLButtonElement>("v2SourceApply");
  const v2RowsToggle = byId<HTMLButtonElement>("v2RowsToggle");
  const v2DeleteBtn = byId<HTMLButtonElement>("v2DeleteBtn");
  const v2DeleteDiv = byId("v2DeleteDiv");
  const btnDrawerExpand = byId<HTMLButtonElement>("btnDrawerExpand");

  let deleteConfirmArmed = false;
  let deleteConfirmTimer = 0;
  let convertWarningsKey = "";

  // Speed and ⋯ open from their buttons; metadata and JSON source open from ⋯ items and
  // anchor to the ⋯ button, so all four go through the one shared layer.
  const register = (anchor: HTMLElement | null, panel: HTMLElement | null, opts: { align?: "start" | "end"; trigger?: boolean; onOpen?(): void; onClose?(): void } = {}) =>
    anchor && panel ? getStudioPopoverLayer(document).register({ anchor, panel, ...opts }) : null;
  const speedMenu = register(btnSpeed, popSpeed);
  const moreMenu = register(btnDrawerMore, popTimelineMore, { align: "end", onClose: () => { if (deleteConfirmArmed) { resetDeleteArm(); sync(); } } });
  const metaPop = register(btnDrawerMore, v2MetaPop, { align: "end", trigger: false });
  const sourcePop = register(btnDrawerMore, v2SourcePop, {
    align: "end", trigger: false,
    onOpen() { const item = cb.current(); if (v2SourceArea && item?.clip) v2SourceArea.value = JSON.stringify(item.clip, null, 2); },
  });
  const popovers = [speedMenu, moreMenu, metaPop, sourcePop].filter((handle): handle is StudioPopoverHandle => !!handle);

  function timelineModeFor(item: StudioItem | null): DrawerMode {
    return item?.kind === "clip-v2" ? "timeline-v2" : "timeline-v1";
  }

  function closePopovers() {
    for (const handle of popovers) handle.close();
  }

  function resetDeleteArm() {
    deleteConfirmArmed = false;
    clearTimeout(deleteConfirmTimer);
  }

  function setConvertWarnings(warnings: string[], key?: string) {
    const list = warnings.filter(Boolean);
    convertWarningsKey = list.length ? (key ?? state.selectedKey) : "";
    if (v1ConvertWarnBox) v1ConvertWarnBox.hidden = list.length === 0;
    if (!v1ConvertWarnings) return;
    v1ConvertWarnings.hidden = list.length === 0;
    v1ConvertWarnings.replaceChildren(...list.map(w => studioNode("li", "", w)));
  }

  function syncSpeed() {
    const speed = parseStudioSpeed(state.speed ?? 1);
    if (speedLabel) speedLabel.textContent = formatStudioSpeed(speed);
    popSpeed?.querySelectorAll?.<HTMLElement>("[data-speed]").forEach(item =>
      item.setAttribute("aria-checked", String(parseStudioSpeed(item.dataset.speed) === speed)));
  }

  function sync() {
    const item = cb.current();
    if (convertWarningsKey && state.selectedKey !== convertWarningsKey) {
      setConvertWarnings([]);
    }
    const mode: DrawerMode = state.drawerMode || timelineModeFor(item);
    state.drawerMode = mode;
    if (drawer) drawer.dataset.drawerMode = mode;
    const activeTab = mode === "calibration" ? "calibration" : mode === "sm" ? "sm" : "timeline";
    if (drawerTabs?.querySelectorAll) {
      for (const btn of drawerTabs.querySelectorAll<HTMLButtonElement>("button[data-drawer-tab]")) {
        const on = btn.dataset.drawerTab === activeTab;
        btn.classList.toggle("rs-on", on);
        btn.setAttribute("aria-selected", String(on));
      }
    }
    const isTimeline = mode === "timeline-v2" || mode === "timeline-v1";
    if (drawerTransport) drawerTransport.hidden = !isTimeline;
    if (drawerTrackWrap) drawerTrackWrap.hidden = !isTimeline;
    if (drawerV2Body) drawerV2Body.hidden = mode !== "timeline-v2";
    if (drawerV1Body) drawerV1Body.hidden = mode !== "timeline-v1";
    if (drawerCalBody) drawerCalBody.hidden = mode !== "calibration";
    if (drawerSmBody) drawerSmBody.hidden = mode !== "sm";
    if (!isTimeline) speedMenu?.close();
    syncSpeed();

    if (vpFocusName && vpFocusBadge) {
      if (mode === "calibration") {
        vpFocusName.textContent = studioText("js.companion.rig_studio.deck.calibration");
        vpFocusBadge.textContent = state.calibrationTarget || "props";
        vpFocusBadge.className = "rs-fmt rs-fmt-cal";
      } else if (mode === "sm") {
        vpFocusName.textContent = studioText("js.companion.rig_studio.deck.state_machine");
        vpFocusBadge.textContent = cb.getSimStatus() || "sm";
        vpFocusBadge.className = "rs-fmt rs-fmt-sm";
      } else if (item) {
        vpFocusName.textContent = item.key;
        const isV2 = item.kind === "clip-v2";
        vpFocusBadge.textContent = isV2 ? (item.isSentinel ? "sentinel" : "clip/v2") : (item.kind === "vrma" ? "vrma" : "v1");
        vpFocusBadge.className = "rs-fmt " + (isV2 ? "rs-fmt-v2" : "rs-fmt-v1");
      } else {
        vpFocusName.textContent = "—";
        vpFocusBadge.textContent = "clip/v2";
        vpFocusBadge.className = "rs-fmt rs-fmt-v2";
      }
    }

    // v2-only items vanish outside timeline-v2 and disable when read-only.
    const menu = timelineMenuState(mode, item, cb.editable(), deleteConfirmArmed);
    for (const el of [v2ExposeBtn, v2MetaBtn, v2SourceBtn, v2RowsToggle]) if (el) el.hidden = !menu.v2;
    if (!menu.v2) { metaPop?.close(); sourcePop?.close(); }
    if (v2ExposeBtn) {
      v2ExposeBtn.disabled = menu.readOnly;
      v2ExposeBtn.classList.toggle("rs-exposed", menu.exposed);
      v2ExposeBtn.textContent = studioText(menu.exposeLabel);
    }
    if (v2DeleteBtn) {
      v2DeleteBtn.hidden = !menu.remove;
      v2DeleteBtn.textContent = studioText(menu.removeLabel);
    }
    if (v2DeleteDiv) v2DeleteDiv.hidden = !menu.remove;
    if (btnMenuConvertV1) btnMenuConvertV1.hidden = !menu.convert;
    if (mode === "timeline-v2" && item?.kind === "clip-v2") {
      if (v2DescInp) { v2DescInp.value = item.description ?? ""; v2DescInp.disabled = menu.readOnly; }
      if (v2ExposeChk) { v2ExposeChk.checked = menu.exposed; v2ExposeChk.disabled = menu.readOnly; }
      if (v2SourceApply) v2SourceApply.disabled = menu.readOnly;
    }

    if (mode === "timeline-v1" && item) {
      if (v1FormatBadge) v1FormatBadge.textContent = item.kind === "vrma" ? "vrma" : item.kind === "builtin" ? "builtin" : "v1";
      if (v1NoticeText) {
        v1NoticeText.textContent = studioText(
          item.kind === "vrma" ? "js.companion.rig_studio.vrma_readonly_notice"
            : item.kind === "builtin" ? "js.companion.rig_studio.builtin_readonly_notice"
            : "js.companion.rig_studio.v1_readonly_notice",
        );
      }
      if (btnConvertV1) btnConvertV1.hidden = !menu.convert;
    }
  }

  drawerTabs?.addEventListener("click", ev => {
    const btn = (ev.target as HTMLElement).closest?.<HTMLButtonElement>("button[data-drawer-tab]");
    const tab = btn?.dataset.drawerTab;
    if (!tab) return;
    if (tab === "calibration") cb.setDrawerMode("calibration");
    else if (tab === "sm") cb.setDrawerMode("sm");
    else cb.setDrawerMode(timelineModeFor(cb.current()));
  });

  popSpeed?.addEventListener("click", ev => {
    const item = (ev.target as HTMLElement).closest?.<HTMLElement>("[data-speed]");
    if (!item) return;
    state.speed = parseStudioSpeed(item.dataset.speed);
    syncSpeed();
    speedMenu?.close();
  });

  btnDrawerExpand?.addEventListener("click", () => {
    moreMenu?.close();
    if (!drawer) return;
    const next = !drawer.classList.contains("rs-drawer-expanded");
    drawer.classList.toggle("rs-drawer-expanded", next);
    btnDrawerExpand.setAttribute("aria-checked", String(next));
  });

  const convert = () => {
    const item = cb.current();
    if (item?.kind === "clip") void cb.convertV1(item.key).catch(cb.onError);
  };
  btnConvertV1?.addEventListener("click", convert);
  btnMenuConvertV1?.addEventListener("click", () => { moreMenu?.close(); convert(); });

  v1ConvertWarnDismiss?.addEventListener("click", () => {
    setConvertWarnings([]);
  });

  v2ExposeBtn?.addEventListener("click", () => {
    moreMenu?.close();
    const item = cb.current();
    if (item?.kind === "clip-v2" && !item.readOnly) cb.updateMetadata(item.description ?? "", !item.expose_to_agent);
  });

  v2MetaBtn?.addEventListener("click", () => metaPop?.open());
  v2DescInp?.addEventListener("change", () => cb.updateMetadata(v2DescInp.value, !!v2ExposeChk?.checked));
  v2ExposeChk?.addEventListener("change", () => cb.updateMetadata(v2DescInp?.value ?? "", v2ExposeChk.checked));

  v2SourceBtn?.addEventListener("click", () => sourcePop?.open());
  v2SourceApply?.addEventListener("click", () => {
    if (v2SourceArea) void cb.applySource(v2SourceArea.value).catch(cb.onError);
  });

  v2RowsToggle?.addEventListener("click", () => { moreMenu?.close(); cb.toggleRows(); });

  // Two-step delete: the first click arms and keeps the menu open; closing the menu disarms.
  v2DeleteBtn?.addEventListener("click", () => {
    const item = cb.current();
    if (!item || item.readOnly || !S.deleteClipFromPack) return;
    if (!deleteConfirmArmed) {
      deleteConfirmArmed = true;
      clearTimeout(deleteConfirmTimer);
      deleteConfirmTimer = window.setTimeout(() => { deleteConfirmArmed = false; sync(); }, 3500);
      sync();
      return;
    }
    resetDeleteArm();
    moreMenu?.close();
    void S.deleteClipFromPack(item).catch(cb.onError);
  });

  syncSpeed();
  return { sync, closePopovers, resetDeleteArm, setConvertWarnings, timelineModeFor };
}
