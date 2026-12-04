// Pack Switcher Popover (#packMenu), Live Pack Activation (#topLiveBadge),
// .vrm Avatar Import Modal (#vrmModal), and Pre-Flight Export Modal (#exportModal).

import { studioNode, studioText } from "./inspector.ts";
import type { StudioBridge } from "./bridge.ts";

export interface StudioPackModals {
  syncPackMenu(): void;
  openVrmModal(file?: File): void;
  openExportModal(): void;
  closeAll(): void;
}

interface ExportCheckResponse {
  pack_id: string;
  schema?: string;
  ready: boolean;
  model?: { file?: string; bytes?: number; vrm_version?: string; ok?: boolean };
  clips_v2?: { count?: number; keys?: string[]; warnings?: string[] };
  legacy_v1?: { declared_keys?: string[] };
  calibration?: { present?: boolean; props?: string[] };
  state_machine?: { present?: boolean; file?: string; bytes?: number };
  warnings?: string[];
}

function slugifyPackId(name: string): string {
  return name.replace(/\.vrm$/i, "").toLowerCase().replace(/[^a-z0-9_-]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 48) || "avatar";
}

function prettyPackName(name: string): string {
  return name.replace(/\.vrm$/i, "").replace(/[_-]+/g, " ").trim().slice(0, 64) || "Avatar";
}

function formatBytes(n: number | undefined): string {
  const bytes = Number(n) || 0;
  if (bytes >= 1024 * 1024) return (bytes / (1024 * 1024)).toFixed(1) + " MB";
  if (bytes >= 1024) return (bytes / 1024).toFixed(1) + " KB";
  return bytes + " B";
}

export function mountPackModals(S: StudioBridge, onError: (error: unknown) => void): StudioPackModals {
  const { state } = S;
  const byId = <T extends HTMLElement = HTMLElement>(id: string) => document.getElementById(id) as T | null;

  const packPill = byId<HTMLButtonElement>("packPill");
  const packMenu = byId("packMenu");
  const packMenuList = byId("packMenuList");
  const btnMenuSetLive = byId<HTMLButtonElement>("btnMenuSetLive");
  const btnMenuImportVrm = byId<HTMLButtonElement>("btnMenuImportVrm");
  const btnMenuExportPack = byId<HTMLButtonElement>("btnMenuExportPack");
  const topLiveBadge = byId<HTMLButtonElement>("topLiveBadge");

  const exportModal = byId("exportModal");
  const exportCheckBody = byId("exportCheckBody");
  const exportZipBtn = byId<HTMLButtonElement>("exportZipBtn");
  const exportModalClose = byId<HTMLButtonElement>("exportModalClose");
  const exportModalCancel = byId<HTMLButtonElement>("exportModalCancel");

  const vrmModal = byId("vrmModal");
  const vrmFileInput = byId<HTMLInputElement>("vrmFileInput");
  const vrmModalDrop = byId("vrmModalDrop");
  const vrmSelectedFile = byId("vrmSelectedFile");
  const vrmPackIdInp = byId<HTMLInputElement>("vrmPackIdInp");
  const vrmPackNameInp = byId<HTMLInputElement>("vrmPackNameInp");
  const vrmModalErr = byId("vrmModalErr");
  const vrmModalClose = byId<HTMLButtonElement>("vrmModalClose");
  const vrmModalCancel = byId<HTMLButtonElement>("vrmModalCancel");
  const vrmModalSubmit = byId<HTMLButtonElement>("vrmModalSubmit");

  let selectedVrmFile: File | null = null;
  let exportCheckGen = 0;

  function setMenuOpen(open: boolean) {
    if (!packMenu) return;
    packMenu.hidden = !open;
    packPill?.setAttribute("aria-expanded", String(open));
    if (open) syncPackMenu();
  }

  function syncPackMenu() {
    if (!packMenuList) return;
    const packs = (state.packs ?? []).filter(p => p.renderer === "vrm" && !p.builtin);
    const curId = state.packInfo?.id || "";
    const liveId = state.activePackId || "";
    const nodes: HTMLElement[] = [];
    for (const p of packs) {
      const btn = studioNode("button", "rs-pack-opt" + (p.id === curId ? " rs-active" : ""));
      btn.type = "button";
      btn.setAttribute("role", "menuitem");
      btn.dataset.packId = p.id;
      const dot = studioNode("span", "rs-live-dot" + (p.id === liveId ? " rs-live-on" : ""));
      const name = studioNode("span", "rs-pack-opt-name", p.name || p.id);
      btn.append(dot, name);
      if (p.id === liveId) {
        btn.append(studioNode("span", "rs-pack-opt-tag rs-pack-opt-live", studioText("js.companion.rig_studio.live_tag")));
      } else if (p.origin?.kind) {
        btn.append(studioNode("span", "rs-pack-opt-tag", p.origin.kind));
      }
      btn.addEventListener("click", () => {
        setMenuOpen(false);
        if (p.id !== curId) void S.loadPackAndBoot(p.id).catch(onError);
      });
      nodes.push(btn);
    }
    if (!nodes.length) nodes.push(studioNode("div", "rs-deck-empty", studioText("js.companion.rig_studio.err.no_vrm_pack")));
    packMenuList.replaceChildren(...nodes);
    if (btnMenuSetLive) btnMenuSetLive.disabled = !curId || curId === liveId;
    if (btnMenuExportPack) btnMenuExportPack.disabled = !curId;
  }

  async function activateLivePack() {
    const pack = state.packInfo;
    if (!pack || state.activePackId === pack.id) return;
    try {
      const resp = await fetch("/api/config/set", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ scope: "global", key: "dashboard.companion_pack", value: pack.id }),
      });
      const data = await resp.json().catch(() => ({})) as Record<string, unknown>;
      if (!resp.ok) throw new Error(String(data.error || "Activation failed (" + resp.status + ")"));
      S.setActivePackId?.(pack.id);
      S.notifyBroadcast?.();
      syncPackMenu();
      S.showToast(studioText("js.companion.rig_studio.toast.live_activated", pack.name || pack.id));
    } catch (error) {
      onError(error);
    }
  }

  // ── .vrm Import Modal ──
  function setVrmError(msg: string) {
    if (!vrmModalErr) return;
    vrmModalErr.hidden = !msg;
    vrmModalErr.textContent = msg;
  }

  function pickVrmFile(file: File | null) {
    setVrmError("");
    if (!file) {
      selectedVrmFile = null;
      if (vrmSelectedFile) vrmSelectedFile.textContent = studioText("js.companion.rig_studio.vrm_modal.drop_prompt");
      if (vrmModalSubmit) vrmModalSubmit.disabled = true;
      return;
    }
    if (!/\.vrm$/i.test(file.name)) {
      selectedVrmFile = null;
      setVrmError(studioText("js.companion.rig_studio.vrm_modal.err_ext"));
      if (vrmModalSubmit) vrmModalSubmit.disabled = true;
      return;
    }
    selectedVrmFile = file;
    if (vrmSelectedFile) vrmSelectedFile.textContent = file.name + " (" + formatBytes(file.size) + ")";
    if (vrmPackIdInp && !vrmPackIdInp.value.trim()) vrmPackIdInp.value = slugifyPackId(file.name);
    if (vrmPackNameInp && !vrmPackNameInp.value.trim()) vrmPackNameInp.value = prettyPackName(file.name);
    if (vrmModalSubmit) vrmModalSubmit.disabled = false;
  }

  function openVrmModal(file?: File) {
    setMenuOpen(false);
    if (!vrmModal) return;
    if (vrmPackIdInp) vrmPackIdInp.value = "";
    if (vrmPackNameInp) vrmPackNameInp.value = "";
    if (vrmFileInput) vrmFileInput.value = "";
    pickVrmFile(file ?? null);
    vrmModal.hidden = false;
  }

  function closeVrmModal() {
    if (vrmModal) vrmModal.hidden = true;
    selectedVrmFile = null;
    setVrmError("");
  }

  async function submitVrmImport() {
    if (!selectedVrmFile || !vrmModalSubmit) return;
    vrmModalSubmit.disabled = true;
    setVrmError("");
    try {
      const form = new FormData();
      form.append("file", selectedVrmFile, selectedVrmFile.name);
      const idVal = vrmPackIdInp?.value.trim() || "";
      const nameVal = vrmPackNameInp?.value.trim() || "";
      if (idVal) form.append("id", idVal);
      if (nameVal) form.append("name", nameVal);
      const resp = await fetch("/api/companion/packs/import-vrm", {
        method: "POST",
        credentials: "same-origin",
        body: form,
      });
      const data = await resp.json().catch(() => ({})) as Record<string, unknown>;
      if (!resp.ok) throw new Error(String(data.error || "Import failed (" + resp.status + ")"));
      const newId = String(data.id || idVal);
      closeVrmModal();
      S.notifyBroadcast?.();
      if (newId) await S.loadPackAndBoot(newId);
      S.showToast(studioText("js.companion.rig_studio.toast.vrm_imported", String(data.name || newId)));
    } catch (error) {
      setVrmError(error instanceof Error ? error.message : String(error));
      vrmModalSubmit.disabled = false;
    }
  }

  // ── Export Pre-Flight Modal ──
  function closeExportModal() {
    if (exportModal) exportModal.hidden = true;
  }

  function checkRow(label: string, value: string, cls = ""): HTMLElement {
    const row = studioNode("div", "rs-check-row");
    row.append(studioNode("span", "rs-check-k", label), studioNode("span", "rs-check-v " + cls, value));
    return row;
  }

  function openExportModal() {
    setMenuOpen(false);
    const pack = state.packInfo;
    if (!exportModal || !exportCheckBody || !pack) return;
    const gen = ++exportCheckGen;
    exportModal.hidden = false;
    if (exportZipBtn) exportZipBtn.disabled = true;
    exportCheckBody.replaceChildren(studioNode("div", "rs-deck-empty", studioText("js.companion.rig_studio.export_modal.checking")));

    void fetch("/api/companion/packs/" + encodeURIComponent(pack.id) + "/export-check", {
      credentials: "same-origin",
      cache: "no-store",
    }).then(async resp => {
      const data = await resp.json().catch(() => ({})) as ExportCheckResponse & { error?: string };
      if (gen !== exportCheckGen) return;
      if (!resp.ok) throw new Error(data.error || "Export check failed (" + resp.status + ")");
      const rows: HTMLElement[] = [];
      const model = data.model;
      rows.push(checkRow(
        studioText("js.companion.rig_studio.export_modal.model"),
        model?.ok ? `${model.file || "model.vrm"} (${model.vrm_version || "vrm"} · ${formatBytes(model.bytes)})` : studioText("js.companion.rig_studio.export_modal.missing"),
        model?.ok ? "rs-check-ok" : "rs-check-err",
      ));
      const v2Count = data.clips_v2?.count ?? 0;
      rows.push(checkRow(
        studioText("js.companion.rig_studio.export_modal.clips_v2"),
        String(v2Count),
        v2Count > 0 ? "rs-check-ok" : "rs-check-warn",
      ));
      const legacyCount = data.legacy_v1?.declared_keys?.length ?? 0;
      rows.push(checkRow(
        studioText("js.companion.rig_studio.export_modal.legacy_v1"),
        legacyCount ? studioText("js.companion.rig_studio.export_modal.legacy_count", legacyCount) : studioText("js.companion.rig_studio.export_modal.clean"),
        legacyCount ? "rs-check-warn" : "rs-check-ok",
      ));
      rows.push(checkRow(
        studioText("js.companion.rig_studio.export_modal.calibration"),
        data.calibration?.present ? `${data.calibration.props?.length ?? 0} props` : studioText("js.companion.rig_studio.export_modal.default"),
        "rs-check-ok",
      ));
      rows.push(checkRow(
        studioText("js.companion.rig_studio.export_modal.state_machine"),
        data.state_machine?.present ? `${data.state_machine.file || "state-machine.js"} (${formatBytes(data.state_machine.bytes)})` : studioText("js.companion.rig_studio.export_modal.builtin"),
        "rs-check-ok",
      ));

      const allWarnings = [...(data.warnings ?? []), ...(data.clips_v2?.warnings ?? [])];
      if (allWarnings.length) {
        const ul = studioNode("ul", "rs-check-list" + (data.ready ? "" : " rs-err"));
        for (const w of allWarnings) ul.append(studioNode("li", "", w));
        rows.push(ul);
      }
      exportCheckBody.replaceChildren(...rows);
      if (exportZipBtn) exportZipBtn.disabled = !data.ready;
    }).catch(error => {
      if (gen !== exportCheckGen) return;
      const err = studioNode("p", "rs-modal-err", error instanceof Error ? error.message : String(error));
      exportCheckBody.replaceChildren(err);
      if (exportZipBtn) exportZipBtn.disabled = true;
    });
  }

  function downloadExportZip() {
    const pack = state.packInfo;
    if (!pack) return;
    const url = "/api/companion/packs/" + encodeURIComponent(pack.id) + "/export.zip";
    const a = studioNode("a");
    a.href = url;
    a.download = pack.id + ".zip";
    a.click?.();
    closeExportModal();
    S.showToast(studioText("js.companion.rig_studio.toast.export_started", pack.id));
  }

  // ── Event Wiring ──
  packPill?.addEventListener("click", ev => {
    ev.stopPropagation();
    setMenuOpen(packMenu?.hidden !== false);
  });
  btnMenuSetLive?.addEventListener("click", () => { setMenuOpen(false); void activateLivePack(); });
  btnMenuImportVrm?.addEventListener("click", () => openVrmModal());
  btnMenuExportPack?.addEventListener("click", () => openExportModal());
  topLiveBadge?.addEventListener("click", () => { void activateLivePack(); });

  exportModalClose?.addEventListener("click", closeExportModal);
  exportModalCancel?.addEventListener("click", closeExportModal);
  exportZipBtn?.addEventListener("click", downloadExportZip);
  exportModal?.addEventListener("click", ev => { if (ev.target === exportModal) closeExportModal(); });

  vrmModalClose?.addEventListener("click", closeVrmModal);
  vrmModalCancel?.addEventListener("click", closeVrmModal);
  vrmModalSubmit?.addEventListener("click", () => { void submitVrmImport(); });
  vrmModal?.addEventListener("click", ev => { if (ev.target === vrmModal) closeVrmModal(); });
  vrmModalDrop?.addEventListener("click", () => vrmFileInput?.click?.());
  vrmModalDrop?.addEventListener("keydown", ev => {
    if (ev.key === "Enter" || ev.key === " ") { ev.preventDefault(); vrmFileInput?.click?.(); }
  });
  vrmModalDrop?.addEventListener("dragover", ev => { ev.preventDefault(); vrmModalDrop.classList.add("rs-dragging"); });
  vrmModalDrop?.addEventListener("dragleave", () => vrmModalDrop.classList.remove("rs-dragging"));
  vrmModalDrop?.addEventListener("drop", ev => {
    ev.preventDefault();
    vrmModalDrop.classList.remove("rs-dragging");
    pickVrmFile((ev as DragEvent).dataTransfer?.files?.[0] ?? null);
  });
  vrmFileInput?.addEventListener("change", () => pickVrmFile(vrmFileInput.files?.[0] ?? null));

  document.addEventListener?.("click", ev => {
    if (packMenu && !packMenu.hidden && !packMenu.contains?.(ev.target as Node) && !packPill?.contains?.(ev.target as Node)) {
      setMenuOpen(false);
    }
  });
  document.addEventListener?.("keydown", ev => {
    if (ev.key === "Escape") {
      setMenuOpen(false);
      closeExportModal();
      closeVrmModal();
    }
  });

  return {
    syncPackMenu,
    openVrmModal,
    openExportModal,
    closeAll() { setMenuOpen(false); closeExportModal(); closeVrmModal(); },
  };
}
