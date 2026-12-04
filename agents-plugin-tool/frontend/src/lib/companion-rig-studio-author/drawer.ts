import { studioNode, studioText } from "./inspector.ts";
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

export function mountStudioDrawer(S: StudioBridge, cb: StudioDrawerCallbacks): StudioDrawerHandle {
  const { state } = S;
  const byId = <T extends HTMLElement = HTMLElement>(id: string) => document.getElementById(id) as T | null;

  const drawer = byId("studioDrawer");
  const drawerTabs = byId("drawerTabs");
  const drawerTransport = byId("drawerTransport");
  const drawerV2Tools = byId("drawerV2Tools");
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
  const v1ConvertWarnBox = byId("v1ConvertWarnBox");
  const v1ConvertWarnings = byId("v1ConvertWarnings");
  const v1ConvertWarnDismiss = byId<HTMLButtonElement>("v1ConvertWarnDismiss");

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
  const btnDrawerExpand = byId<HTMLButtonElement>("btnDrawerExpand");

  let deleteConfirmArmed = false;
  let deleteConfirmTimer = 0;
  let convertWarningsKey = "";

  function timelineModeFor(item: StudioItem | null): DrawerMode {
    return item?.kind === "clip-v2" ? "timeline-v2" : "timeline-v1";
  }

  function closePopovers() {
    if (v2MetaPop) v2MetaPop.hidden = true;
    v2MetaBtn?.setAttribute("aria-expanded", "false");
    if (v2SourcePop) v2SourcePop.hidden = true;
    v2SourceBtn?.setAttribute("aria-expanded", "false");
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

  function positionPopover(anchor: HTMLElement | null, pop: HTMLElement | null) {
    if (!anchor || !pop || typeof anchor.getBoundingClientRect !== "function") return;
    const rect = anchor.getBoundingClientRect();
    const bottom = Math.max(12, (typeof innerHeight === "number" ? innerHeight : 800) - rect.top + 6);
    const viewportWidth = typeof innerWidth === "number" ? innerWidth : 1200;
    const width = pop.offsetWidth || Math.min(pop.classList.contains("rs-popover-wide") ? 440 : 280, viewportWidth * 0.86);
    const left = Math.max(12, Math.min(rect.left, viewportWidth - width - 12));
    pop.style.bottom = bottom + "px";
    pop.style.left = left + "px";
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
    if (drawerV2Tools) drawerV2Tools.hidden = mode !== "timeline-v2";
    if (drawerTrackWrap) drawerTrackWrap.hidden = !isTimeline;
    if (drawerV2Body) drawerV2Body.hidden = mode !== "timeline-v2";
    if (drawerV1Body) drawerV1Body.hidden = mode !== "timeline-v1";
    if (drawerCalBody) drawerCalBody.hidden = mode !== "calibration";
    if (drawerSmBody) drawerSmBody.hidden = mode !== "sm";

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

    if (mode === "timeline-v2" && item?.kind === "clip-v2") {
      const ro = !!item.readOnly || !cb.editable();
      const exposed = !!item.expose_to_agent;
      if (v2ExposeBtn) {
        v2ExposeBtn.disabled = ro;
        v2ExposeBtn.classList.toggle("rs-exposed", exposed);
        v2ExposeBtn.textContent = studioText(exposed ? "js.companion.rig_studio.tag.exposed" : "js.companion.rig_studio.tag.private");
      }
      if (v2DescInp) { v2DescInp.value = item.description ?? ""; v2DescInp.disabled = ro; }
      if (v2ExposeChk) { v2ExposeChk.checked = exposed; v2ExposeChk.disabled = ro; }
      if (v2SourceApply) v2SourceApply.disabled = ro;
      if (v2DeleteBtn) {
        v2DeleteBtn.hidden = ro || !!item.stdRef;
        v2DeleteBtn.textContent = studioText(deleteConfirmArmed ? "js.companion.rig_studio.deck.delete_confirm" : "js.companion.rig_studio.drawer.delete_clip");
      }
    }

    if (mode === "timeline-v1" && item) {
      const canConvert = item.kind === "clip" && cb.editable();
      if (v1FormatBadge) v1FormatBadge.textContent = item.kind === "vrma" ? "vrma" : item.kind === "builtin" ? "builtin" : "v1";
      if (v1NoticeText) {
        v1NoticeText.textContent = studioText(
          item.kind === "vrma" ? "js.companion.rig_studio.vrma_readonly_notice"
            : item.kind === "builtin" ? "js.companion.rig_studio.builtin_readonly_notice"
            : "js.companion.rig_studio.v1_readonly_notice",
        );
      }
      if (btnConvertV1) btnConvertV1.hidden = !canConvert;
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

  btnDrawerExpand?.addEventListener("click", () => {
    if (!drawer) return;
    const next = !drawer.classList.contains("rs-drawer-expanded");
    drawer.classList.toggle("rs-drawer-expanded", next);
    btnDrawerExpand.setAttribute("aria-pressed", String(next));
  });

  btnConvertV1?.addEventListener("click", () => {
    const item = cb.current();
    if (item?.kind === "clip") void cb.convertV1(item.key).catch(cb.onError);
  });

  v1ConvertWarnDismiss?.addEventListener("click", () => {
    setConvertWarnings([]);
  });

  v2ExposeBtn?.addEventListener("click", () => {
    const item = cb.current();
    if (item?.kind === "clip-v2" && !item.readOnly) cb.updateMetadata(item.description ?? "", !item.expose_to_agent);
  });

  v2MetaBtn?.addEventListener("click", ev => {
    ev.stopPropagation();
    const open = v2MetaPop?.hidden !== false;
    closePopovers();
    if (v2MetaPop) {
      v2MetaPop.hidden = !open;
      if (open) positionPopover(v2MetaBtn, v2MetaPop);
    }
    v2MetaBtn.setAttribute("aria-expanded", String(open));
  });

  v2DescInp?.addEventListener("change", () => cb.updateMetadata(v2DescInp.value, !!v2ExposeChk?.checked));
  v2ExposeChk?.addEventListener("change", () => cb.updateMetadata(v2DescInp?.value ?? "", v2ExposeChk.checked));

  v2SourceBtn?.addEventListener("click", ev => {
    ev.stopPropagation();
    const item = cb.current();
    const open = v2SourcePop?.hidden !== false;
    closePopovers();
    if (open && v2SourceArea && item?.clip) v2SourceArea.value = JSON.stringify(item.clip, null, 2);
    if (v2SourcePop) {
      v2SourcePop.hidden = !open;
      if (open) positionPopover(v2SourceBtn, v2SourcePop);
    }
    v2SourceBtn.setAttribute("aria-expanded", String(open));
  });

  v2SourceApply?.addEventListener("click", () => {
    if (v2SourceArea) void cb.applySource(v2SourceArea.value).catch(cb.onError);
  });

  v2RowsToggle?.addEventListener("click", () => cb.toggleRows());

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
    void S.deleteClipFromPack(item).catch(cb.onError);
  });

  document.addEventListener?.("click", ev => {
    const target = ev.target as Node | null;
    if (v2MetaPop && !v2MetaPop.hidden && !v2MetaPop.contains?.(target) && !v2MetaBtn?.contains?.(target)) closePopovers();
    if (v2SourcePop && !v2SourcePop.hidden && !v2SourcePop.contains?.(target) && !v2SourceBtn?.contains?.(target)) closePopovers();
  });

  return { sync, closePopovers, resetDeleteArm, setConvertWarnings, timelineModeFor };
}
