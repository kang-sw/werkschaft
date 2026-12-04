// Pane ① Left AI Asset Deck: v2 clips, legacy v1 clips (+ inline Convert),
// Pack Calibration & State Machine system entries, Roadmap slots, +New v2 Clip
// inline creation, Explorer metadata summary, and bottom .vrm drop zone.

import { studioButton, studioNode, studioText } from "./inspector.ts";
import type { DrawerMode, StudioBridge, StudioItem } from "./bridge.ts";

export interface DeckActions {
  selectClip(key: string): Promise<void>;
  setDrawerMode(mode: DrawerMode): void;
  convertV1(key: string): Promise<void>;
  createNewV2(key: string): Promise<void>;
  openVrmModal(file?: File): void;
  getSimStatus(): string;
  onError(error: unknown): void;
}

export interface StudioDeck {
  render(): void;
  flashItem(key: string): void;
  closeNewForm(): void;
}

const KEY_RE = /^[a-z][a-z0-9_-]{0,47}$/;

function suggestKey(items: Map<string, StudioItem>): string {
  for (let i = 1; i < 999; i++) {
    const candidate = "custom_" + i;
    if (!items.has(candidate)) return candidate;
  }
  return "custom_clip";
}

function isVrmFile(file: File | undefined): file is File {
  return !!file && /\.vrm$/i.test(file.name);
}

export function mountStudioDeck(S: StudioBridge, actions: DeckActions): StudioDeck {
  const { state } = S;
  const byId = <T extends HTMLElement = HTMLElement>(id: string) => document.getElementById(id) as T | null;
  const scroll = byId("railScroll") ?? S.ui.railScroll;
  const countPill = byId("deckCountPill");
  const ctxPill = byId("deckCtxPill");
  const btnNew = byId<HTMLButtonElement>("btnNewV2Clip");
  const explorerMeta = byId("studioExplorerMeta");
  const explorerCount = byId("explorerSummaryCount");
  const dropZone = byId("vrmDropZone");

  let creating = false;
  let pendingDeleteKey = "";
  let deleteResetTimer = 0;

  function clearDeleteConfirm() {
    pendingDeleteKey = "";
    if (deleteResetTimer) { clearTimeout(deleteResetTimer); deleteResetTimer = 0; }
  }

  function buildNewForm(): HTMLElement {
    const form = studioNode("div", "rs-deck-sec");
    const inp = studioNode("input", "rs-inp");
    inp.type = "text";
    inp.maxLength = 48;
    inp.value = suggestKey(state.items);
    inp.setAttribute("aria-label", studioText("js.companion.rig_studio.deck.new_v2_placeholder"));
    inp.placeholder = studioText("js.companion.rig_studio.deck.new_v2_placeholder");
    const err = studioNode("div", "rs-deck-empty");
    err.hidden = true;
    const row = studioNode("div", "rs-explorer-actions");
    const submit = studioButton(studioText("js.companion.rig_studio.deck.create"), () => {
      const key = inp.value.trim();
      if (!KEY_RE.test(key)) {
        err.textContent = studioText("js.companion.rig_studio.err.bad_key");
        err.hidden = false;
        return;
      }
      if (state.items.has(key)) {
        err.textContent = studioText("js.companion.rig_studio.deck.key_exists", key);
        err.hidden = false;
        return;
      }
      submit.disabled = true;
      void actions.createNewV2(key).then(() => {
        creating = false;
        render();
      }, error => {
        submit.disabled = false;
        err.textContent = error instanceof Error ? error.message : String(error);
        err.hidden = false;
        actions.onError(error);
      });
    }, "rs-tbtn rs-primary");
    const cancel = studioButton(studioText("js.companion.rig_studio.cancel"), () => {
      creating = false;
      render();
    }, "rs-tbtn");
    inp.addEventListener("keydown", ev => {
      if (ev.key === "Enter") submit.click();
      if (ev.key === "Escape") { creating = false; render(); }
    });
    row.append(submit, cancel);
    form.append(inp, err, row);
    return form;
  }

  function sectionHeader(label: string, count?: number): HTMLElement {
    const h = studioNode("div", "rs-deck-sec-h");
    h.append(studioNode("span", "", label));
    if (count !== undefined) h.append(studioNode("span", "", String(count)));
    return h;
  }

  function renderClipRow(item: StudioItem, authorable: boolean, isV2: boolean): HTMLElement {
    const selected = (state.drawerMode === "timeline-v2" || state.drawerMode === "timeline-v1") && state.selectedKey === item.key;
    const row = studioNode("div", "rs-deck-item" + (selected ? " rs-sel" : ""));
    row.dataset.deckKey = item.key;
    row.setAttribute("role", "button");
    row.tabIndex = 0;

    const body = studioNode("div", "rs-deck-item-body");
    const top = studioNode("div", "rs-deck-item-row");
    const fmtText = isV2 ? (item.isSentinel ? "sentinel" : "clip/v2") : (item.kind === "vrma" ? "vrma" : "v1");
    top.append(
      studioNode("span", "rs-fmt " + (isV2 ? "rs-fmt-v2" : "rs-fmt-v1"), fmtText),
      studioNode("span", "rs-deck-name", item.key),
    );
    if (item.dirty) top.append(studioNode("span", "rs-deck-dirty"));
    body.append(top);

    const subText = item.description || (isV2 && item.expose_to_agent ? studioText("js.companion.rig_studio.tag.exposed") : "");
    if (subText) body.append(studioNode("span", "rs-deck-sub", subText));
    row.append(body);

    const select = () => { void actions.selectClip(item.key).catch(actions.onError); };
    row.addEventListener("click", select);
    row.addEventListener("keydown", ev => {
      if (ev.key === "Enter" || ev.key === " ") { ev.preventDefault(); select(); }
    });

    if (!isV2 && item.kind === "clip" && authorable) {
      const conv = studioButton(studioText("js.companion.rig_studio.convert_v1_short"), () => {}, "rs-deck-act");
      conv.title = studioText("js.companion.rig_studio.convert_v1_btn");
      conv.addEventListener("click", ev => {
        ev.stopPropagation();
        conv.disabled = true;
        void actions.convertV1(item.key).catch(actions.onError).finally(() => { conv.disabled = false; });
      });
      row.append(conv);
    }

    if (isV2 && authorable && !item.readOnly && S.deleteClipFromPack) {
      const armed = pendingDeleteKey === item.key;
      const del = studioButton(armed ? "?" : "×", () => {}, "rs-deck-del");
      del.title = studioText(armed ? "js.companion.rig_studio.deck.delete_confirm" : "js.companion.rig_studio.drawer.delete_clip");
      del.setAttribute("aria-label", del.title);
      del.addEventListener("click", ev => {
        ev.stopPropagation();
        if (pendingDeleteKey !== item.key) {
          clearDeleteConfirm();
          pendingDeleteKey = item.key;
          deleteResetTimer = window.setTimeout(() => { clearDeleteConfirm(); render(); }, 3500);
          render();
          return;
        }
        clearDeleteConfirm();
        void S.deleteClipFromPack!(item).catch(actions.onError);
      });
      row.append(del);
    }
    return row;
  }

  function renderSystemRow(opts: {
    key: string; badge: string; badgeCls: string; title: string; sub: string;
    active: boolean; dirty?: boolean; onClick: () => void;
  }): HTMLElement {
    const btn = studioNode("button", "rs-deck-item" + (opts.active ? " rs-sel" : ""));
    btn.type = "button";
    btn.dataset.deckKey = opts.key;
    const body = studioNode("div", "rs-deck-item-body");
    const top = studioNode("div", "rs-deck-item-row");
    top.append(studioNode("span", "rs-fmt " + opts.badgeCls, opts.badge), studioNode("span", "rs-deck-name", opts.title));
    if (opts.dirty) top.append(studioNode("span", "rs-deck-dirty"));
    body.append(top, studioNode("span", "rs-deck-sub", opts.sub));
    btn.append(body);
    btn.addEventListener("click", opts.onClick);
    return btn;
  }

  function renderRoadmapRow(title: string, sub: string): HTMLElement {
    const row = studioNode("div", "rs-deck-item rs-roadmap");
    row.setAttribute("aria-disabled", "true");
    const body = studioNode("div", "rs-deck-item-body");
    const top = studioNode("div", "rs-deck-item-row");
    top.append(studioNode("span", "rs-fmt rs-fmt-muted", studioText("js.companion.rig_studio.coming_soon")), studioNode("span", "rs-deck-name", title));
    body.append(top, studioNode("span", "rs-deck-sub", sub));
    row.append(body);
    return row;
  }

  function render(): void {
    const authorable = S.isPackAuthorable(state.packInfo).ok;
    if (btnNew) btnNew.disabled = !authorable || !state.packInfo;

    const allPackItems = [...state.items.values()].filter(it => !it.stdRef);
    const v2Clips = allPackItems.filter(it => it.kind === "clip-v2");
    const legacyClips = allPackItems.filter(it => it.kind === "clip" || it.kind === "vrma");
    const sentinels = allPackItems.filter(it => it.isSentinel);
    const exposed = v2Clips.filter(it => it.expose_to_agent);

    if (countPill) countPill.textContent = String(v2Clips.length + legacyClips.length);
    if (ctxPill) {
      const mode = state.drawerMode || "timeline-v2";
      const label = mode === "calibration" ? "props" : mode === "sm" ? "sm" : "";
      ctxPill.hidden = !label;
      ctxPill.textContent = label;
    }
    if (explorerCount) explorerCount.textContent = String(state.boot.stdRefs?.length ?? 0) + " std";
    if (explorerMeta) {
      explorerMeta.textContent = studioText("js.companion.rig_studio.explorer.meta",
        v2Clips.length, exposed.length, sentinels.length);
    }

    const sections: HTMLElement[] = [];
    if (creating && authorable) sections.push(buildNewForm());

    // 1. v2 Clips
    const v2Sec = studioNode("div", "rs-deck-sec");
    v2Sec.append(sectionHeader(studioText("js.companion.rig_studio.deck.v2_section"), v2Clips.length));
    if (v2Clips.length) {
      for (const item of v2Clips) v2Sec.append(renderClipRow(item, authorable, true));
    } else {
      v2Sec.append(studioNode("div", "rs-deck-empty", studioText("js.companion.rig_studio.deck.no_v2")));
    }
    sections.push(v2Sec);

    // 2. Legacy v1 (hidden when empty)
    if (legacyClips.length) {
      const v1Sec = studioNode("div", "rs-deck-sec");
      v1Sec.append(sectionHeader(studioText("js.companion.rig_studio.deck.legacy_section"), legacyClips.length));
      for (const item of legacyClips) v1Sec.append(renderClipRow(item, authorable, false));
      sections.push(v1Sec);
    }

    // 3. Pack Calibration & State Machine
    if (state.packInfo) {
      const sysSec = studioNode("div", "rs-deck-sec");
      sysSec.append(sectionHeader(studioText("js.companion.rig_studio.deck.systems_section")));
      const propCount = Object.keys(state.calibration?.props ?? {}).length;
      sysSec.append(
        renderSystemRow({
          key: "__calibration__",
          badge: "props",
          badgeCls: "rs-fmt-cal",
          title: studioText("js.companion.rig_studio.deck.calibration"),
          sub: studioText("js.companion.rig_studio.deck.calibration_sub", propCount),
          active: state.drawerMode === "calibration",
          dirty: state.calibrationDirty,
          onClick: () => actions.setDrawerMode("calibration"),
        }),
        renderSystemRow({
          key: "__state_machine__",
          badge: actions.getSimStatus() || "sm",
          badgeCls: "rs-fmt-sm",
          title: studioText("js.companion.rig_studio.deck.state_machine"),
          sub: studioText("js.companion.rig_studio.deck.state_machine_sub"),
          active: state.drawerMode === "sm",
          onClick: () => actions.setDrawerMode("sm"),
        }),
      );
      sections.push(sysSec);
    }

    // 4. Quiet Roadmap slots
    const roadSec = studioNode("div", "rs-deck-sec");
    roadSec.append(
      sectionHeader(studioText("js.companion.rig_studio.deck.roadmap_section")),
      renderRoadmapRow(
        studioText("js.companion.rig_studio.deck.roadmap_puppeteer"),
        studioText("js.companion.rig_studio.deck.roadmap_puppeteer_sub"),
      ),
      renderRoadmapRow(
        studioText("js.companion.rig_studio.deck.roadmap_vrma"),
        studioText("js.companion.rig_studio.deck.roadmap_vrma_sub"),
      ),
    );
    sections.push(roadSec);

    scroll?.replaceChildren(...sections);
  }

  function flashItem(key: string): void {
    const el = scroll?.querySelector?.<HTMLElement>(`[data-deck-key="${CSS.escape ? CSS.escape(key) : key}"]`);
    if (!el) return;
    el.classList.remove("rs-flash");
    void el.offsetWidth;
    el.classList.add("rs-flash");
    el.scrollIntoView?.({ block: "nearest" });
    window.setTimeout(() => el.classList.remove("rs-flash"), 1150);
  }

  btnNew?.addEventListener("click", () => {
    if (!S.isPackAuthorable(state.packInfo).ok) return;
    creating = !creating;
    render();
    if (creating) scroll?.querySelector?.<HTMLInputElement>("input.rs-inp")?.focus?.();
  });

  if (dropZone) {
    dropZone.addEventListener("click", () => actions.openVrmModal());
    dropZone.addEventListener("dragover", ev => {
      ev.preventDefault();
      dropZone.classList.add("rs-dragging");
    });
    dropZone.addEventListener("dragleave", () => dropZone.classList.remove("rs-dragging"));
    dropZone.addEventListener("drop", ev => {
      ev.preventDefault();
      dropZone.classList.remove("rs-dragging");
      const file = (ev as DragEvent).dataTransfer?.files?.[0];
      if (isVrmFile(file)) actions.openVrmModal(file);
      else S.showToast(studioText("js.companion.rig_studio.vrm_modal.err_ext"));
    });
  }

  return {
    render,
    flashItem,
    closeNewForm() { if (creating) { creating = false; render(); } },
  };
}
