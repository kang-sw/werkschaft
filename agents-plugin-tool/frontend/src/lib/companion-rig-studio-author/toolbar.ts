import { canUseStudioShortcut } from "./shortcuts.ts";
import type { StudioBridge } from "./bridge.ts";
import { cameraPresetView } from "./camera-presets.ts";
import type { CameraPreset } from "./camera-presets.ts";
import { studioText } from "./inspector.ts";

export type PoseAction = "reset" | "mirror" | "copy" | "paste";
export interface StudioToolbarCallbacks {
  transform?: (mode: "rotate" | "translate", space: "local" | "world") => void;
  pose?: (action: PoseAction) => void;
  key?: () => void;
  quadCapture?: () => void;
}

export function mountStudioToolbar(S: StudioBridge, callbacks: StudioToolbarCallbacks = {}, doc: Document = document) {
  const root = doc.getElementById("studioViewportToolbar");
  if (!root) return;
  const cameras = root.querySelectorAll<HTMLButtonElement>("[data-cam-preset]");
  const modes = root.querySelectorAll<HTMLButtonElement>("[data-xform-mode]");
  const spaces = root.querySelectorAll<HTMLButtonElement>("[data-xform-space]");
  const grid = doc.getElementById("btnGridToggle");
  let mode: "rotate" | "translate" = "rotate", space: "local" | "world" = "local";
  const press = (button: HTMLElement, on: boolean) => {
    button.setAttribute("aria-pressed", String(on)); button.classList.toggle("rs-on", on);
  };
  const syncTransform = () => {
    modes.forEach(button => press(button, button.dataset.xformMode === mode));
    spaces.forEach(button => press(button, button.dataset.xformSpace === space));
    callbacks.transform?.(mode, space);
  };
  const reserved = () => S.showToast(studioText("js.companion.rig_studio.toolbar.reserved"));
  cameras.forEach(button => button.addEventListener("click", () => {
    const vp = doc.getElementById("vp");
    const rect = vp?.getBoundingClientRect();
    const bottom = Math.max(root.getBoundingClientRect().bottom, doc.getElementById("segProp")?.getBoundingClientRect().bottom ?? 0);
    const aspect = rect ? rect.width / Math.max(1, rect.height) : 1;
    const inset = rect ? (bottom - rect.top + 8) / Math.max(1, rect.height) : 0;
    S.stage?.setCameraView?.(cameraPresetView(button.dataset.camPreset as CameraPreset, S.stage.getHumanoidFramingPoints?.(), aspect, 26, inset));
    cameras.forEach(other => press(other, other === button));
  }));
  doc.getElementById("btnCamReset")?.addEventListener("click", () => cameras.forEach(button => press(button, false)));
  grid?.addEventListener("click", () => {
    const on = !(S.stage?.isGridVisible?.() ?? grid.getAttribute("aria-pressed") === "true");
    S.stage?.setGridVisible?.(on); press(grid, on);
  });
  modes.forEach(button => button.addEventListener("click", () => {
    mode = button.dataset.xformMode === "translate" ? "translate" : "rotate"; syncTransform();
  }));
  spaces.forEach(button => button.addEventListener("click", () => {
    space = button.dataset.xformSpace === "world" ? "world" : "local"; syncTransform();
  }));
  const poseButtons: [string, PoseAction][] = [["btnPoseReset", "reset"], ["btnPoseMirror", "mirror"], ["btnPoseCopy", "copy"], ["btnPosePaste", "paste"]];
  poseButtons.forEach(([id, action]) => doc.getElementById(id)?.addEventListener("click", () => callbacks.pose ? callbacks.pose(action) : reserved()));
  doc.getElementById("btnQuadCapture")?.addEventListener("click", () => callbacks.quadCapture ? callbacks.quadCapture() : reserved());
  // Do not intercept typing in the editor, chat, or browser shortcuts.
  doc.addEventListener("keydown", event => {
    if (!canUseStudioShortcut(event, doc)) return;
    const key = event.key.toLowerCase();
    if (key === "k" && callbacks.key) { event.preventDefault(); callbacks.key(); return; }
    if (key !== "e" && key !== "w") return;
    event.preventDefault(); mode = key === "w" ? "translate" : "rotate"; syncTransform();
  });
  syncTransform();
}
