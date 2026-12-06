import { canUseStudioShortcut } from "./shortcuts.ts";
import type { StudioBridge } from "./bridge.ts";
import { cameraPresetView } from "./camera-presets.ts";
import type { CameraPreset } from "./camera-presets.ts";
import { studioText } from "./inspector.ts";
import { getStudioPopoverLayer } from "./popover.ts";
import { createTimelineMentionHandler } from "./timeline-mention.ts";

export type PoseAction = "reset" | "mirror" | "copy" | "paste";
export interface StudioToolbarCallbacks {
  transform?: (mode: "rotate" | "translate", space: "local" | "world") => void;
  pose?: (action: PoseAction) => void;
  key?: () => void;
  quadCapture?: () => void;
}

/** Single-row viewport toolbar: camera/pose/view popovers through the shared layer,
 * the inline transform segment, and the local/world toggle. */
export function mountStudioToolbar(S: StudioBridge, callbacks: StudioToolbarCallbacks = {}, doc: Document = document) {
  const root = doc.getElementById("studioViewportToolbar");
  if (!root) return;
  const byId = (id: string) => doc.getElementById(id);
  const popover = (anchorId: string, panelId: string, align: "start" | "end" = "start") => {
    const anchor = byId(anchorId), panel = byId(panelId);
    return anchor && panel ? getStudioPopoverLayer(doc).register({ anchor, panel, align }) : null;
  };
  const cameraMenu = popover("btnCamMenu", "popCamera");
  const poseMenu = popover("btnPoseMenu", "popPose");
  popover("btnViewMenu", "popView");
  const cameras = doc.querySelectorAll<HTMLButtonElement>("[data-cam-preset]");
  const modes = root.querySelectorAll<HTMLButtonElement>("[data-xform-mode]");
  const spaceButton = byId("btnXformSpace");
  const grid = byId("btnGridToggle"), dots = byId("btnJointDots");
  const camLabel = byId("camMenuLabel"), camDefault = camLabel?.textContent ?? "";
  let mode: "rotate" | "translate" = "rotate", space: "local" | "world" = "local";
  const press = (button: HTMLElement, on: boolean) => {
    button.setAttribute("aria-pressed", String(on)); button.classList.toggle("rs-on", on);
  };
  const setSwitch = (button: HTMLElement, on: boolean) => {
    button.setAttribute("aria-checked", String(on)); button.classList.toggle("rs-on", on);
  };
  const syncTransform = () => {
    modes.forEach(button => press(button, button.dataset.xformMode === mode));
    if (spaceButton) {
      spaceButton.dataset.xformSpace = space;
      // Literal keys keep the wsi18n usage scan able to see both labels.
      spaceButton.textContent = space === "world" ? studioText("js.companion.rig_studio.toolbar.world") : studioText("js.companion.rig_studio.toolbar.local");
    }
    callbacks.transform?.(mode, space);
  };
  const reserved = () => S.showToast(studioText("js.companion.rig_studio.toolbar.reserved"));
  cameras.forEach(button => button.addEventListener("click", () => {
    const rect = byId("vp")?.getBoundingClientRect();
    // Frame below the toolbar; hidden popover controls no longer affect the inset.
    const bottom = root.getBoundingClientRect?.().bottom ?? 0;
    const aspect = rect ? rect.width / Math.max(1, rect.height) : 1;
    const inset = rect ? Math.max(0, bottom - rect.top + 8) / Math.max(1, rect.height) : 0;
    S.stage?.setCameraView?.(cameraPresetView(button.dataset.camPreset as CameraPreset, S.stage.getHumanoidFramingPoints?.(), aspect, 26, inset));
    cameras.forEach(other => press(other, other === button));
    if (camLabel) camLabel.textContent = button.textContent ?? camDefault;
    cameraMenu?.close();
  }));
  byId("btnCamReset")?.addEventListener("click", () => {
    cameras.forEach(button => press(button, false));
    if (camLabel) camLabel.textContent = camDefault;
    cameraMenu?.close();
  });
  grid?.addEventListener("click", () => {
    const on = !(S.stage?.isGridVisible?.() ?? grid.getAttribute("aria-checked") === "true");
    S.stage?.setGridVisible?.(on); setSwitch(grid, on);
  });
  if (dots) setSwitch(dots, S.stage?.isJointDotsVisible?.() ?? false);
  dots?.addEventListener("click", () => {
    const on = dots.getAttribute("aria-checked") !== "true";
    S.stage?.setJointDotsVisible?.(on); setSwitch(dots, on);
  });
  mountPipSwitch(doc, setSwitch);
  modes.forEach(button => button.addEventListener("click", () => {
    mode = button.dataset.xformMode === "translate" ? "translate" : "rotate"; syncTransform();
  }));
  spaceButton?.addEventListener("click", () => { space = space === "local" ? "world" : "local"; syncTransform(); });
  const poseButtons: [string, PoseAction][] = [["btnPoseReset", "reset"], ["btnPoseMirror", "mirror"], ["btnPoseCopy", "copy"], ["btnPosePaste", "paste"]];
  poseButtons.forEach(([id, action]) => byId(id)?.addEventListener("click", () => {
    poseMenu?.close();
    if (callbacks.pose) callbacks.pose(action); else reserved();
  }));
  if (callbacks.quadCapture) byId("btnQuadCapture")?.addEventListener("click", callbacks.quadCapture);
  // Do not intercept typing in the editor, chat, or browser shortcuts.
  const timelineMention = createTimelineMentionHandler(S, doc);
  doc.addEventListener("keydown", event => {
    timelineMention(event);
    if (!canUseStudioShortcut(event, doc)) return;
    const key = event.key.toLowerCase();
    if (key === "k" && callbacks.key) { event.preventDefault(); callbacks.key(); return; }
    if (key !== "e" && key !== "w") return;
    event.preventDefault(); mode = key === "w" ? "translate" : "rotate"; syncTransform();
  });
  syncTransform();
}

/** PiP visibility reflects the existing card: hiding first collapses it through the
 * classic toggle so the stage stops rendering the inset, and showing re-expands it. */
function mountPipSwitch(doc: Document, setSwitch: (button: HTMLElement, on: boolean) => void) {
  const button = doc.getElementById("btnPipVisible"), card = doc.getElementById("pipCard"), toggle = doc.getElementById("btnPipToggle");
  if (!button || !card) return;
  setSwitch(button, !card.hidden);
  button.addEventListener("click", () => {
    const on = button.getAttribute("aria-checked") !== "true";
    const expanded = toggle?.getAttribute("aria-expanded") !== "false";
    if (!on && expanded) toggle?.click?.();
    card.hidden = !on;
    if (on && !expanded) toggle?.click?.();
    setSwitch(button, on);
  });
}
