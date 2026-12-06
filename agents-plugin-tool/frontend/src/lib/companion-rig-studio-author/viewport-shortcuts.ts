import type { StudioBridge } from "./bridge.ts";
import type { SelectionController } from "./selection-controller.ts";
import { canUseStudioShortcut, studioOverlayOpen } from "./shortcuts.ts";
import { cameraPresetView } from "./camera-presets.ts";
import { studioText } from "./inspector.ts";

interface ViewportActions {
  seek(at: number): void;
  previous(): void;
  next(): void;
  pose(): void;
}

export function mountViewportShortcuts(S: StudioBridge, controller: SelectionController, actions: ViewportActions, doc: Document = document) {
  const onKey = (event: KeyboardEvent) => {
    if (event.isComposing) return;
    if (event.code === "Escape") {
      if (event.defaultPrevented || studioOverlayOpen(doc)) return;
      const target = event.target as HTMLElement | null;
      if (target?.closest?.("input, textarea, select, [contenteditable]")) return;
      if (controller.get().kind === "none") return;
      S.stage?.selectAuthorBone?.(null);
      controller.clear(true);
      S.author?.clearPreviewCue?.();
      actions.pose();
      S.evaluateCurrentPose?.();
    } else {
      if (!canUseStudioShortcut(event, doc)) return;
      if (event.code === "Comma" || event.code === "Period") {
        const forward = event.code === "Period";
        if (event.shiftKey) { if (forward) actions.next(); else actions.previous(); }
        else actions.seek(Math.max(0, Math.min(S.getSelectedItem()?.v2Asset?.duration ?? 0,
          S.state.playTime + (forward ? 1 : -1) / 30)));
      } else if (event.code === "KeyF") {
        if (!S.stage?.focusSelection?.()) {
          const rect = doc.getElementById("vp")?.getBoundingClientRect();
          const bottom = doc.getElementById("studioViewportToolbar")?.getBoundingClientRect().bottom ?? 0;
          S.stage?.setCameraView?.(cameraPresetView("full", S.stage.getHumanoidFramingPoints?.(),
            rect ? rect.width / Math.max(1, rect.height) : 1, 26,
            rect ? Math.max(0, bottom - rect.top + 8) / Math.max(1, rect.height) : 0));
        }
      } else if (event.code === "KeyH") {
        S.stage?.setHelpersVisible?.(!S.stage.isHelpersVisible?.());
      } else if (event.code === "KeyT") {
        // Translate axes are replaced by direct drag; T brings the TransformControls arrows back.
        if (!S.stage?.setTransformAxesVisible) return;
        const on = !S.stage.isTransformAxesVisible?.();
        S.stage.setTransformAxesVisible(on);
        S.showToast(studioText(on ? "js.companion.rig_studio.direct.axes_shown" : "js.companion.rig_studio.direct.axes_hidden"));
      } else return;
    }
    event.preventDefault();
  };
  doc.addEventListener?.("keydown", onKey);
  return () => doc.removeEventListener?.("keydown", onKey);
}
