import type { GizmoSlot } from "./gizmo.ts";
import type { SelectionController, StudioSelection, TransformMode } from "./selection-controller.ts";
import { studioText } from "./inspector.ts";

/** Whether the selected ik cue offers a pole handle, and why it cannot be moved. */
export interface StripPole { readonly available: boolean; readonly reason?: string }

export interface ContextStripOptions {
  /** Current playhead seconds (S.state.playTime). */
  time(): number;
  pole(selection: StudioSelection): StripPole;
  /** Re-pose after a selection change, the same path gizmoSelect uses. */
  repose(): void;
}

/** Identity text: opcode:target for cues (target omitted when empty), bone:<name> for FK bones. */
export function stripIdentity(selection: StudioSelection): string {
  if (selection.kind === "calibration") return studioText("js.companion.rig_studio.strip.calibration");
  if (selection.kind === "bone") return "bone:" + selection.bone;
  if (selection.kind === "cue" && selection.cueKey) {
    const { opcode, target } = selection.cueKey;
    return target ? opcode + ":" + target : opcode;
  }
  return studioText("js.companion.rig_studio.strip.none");
}

/** Mounts the viewport HUD strip. Everything shown derives from the controller
 * snapshot plus the playhead; the strip owns no selection state. Returns null
 * when the markup is absent. */
export function mountContextStrip(controller: SelectionController, options: ContextStripOptions, doc: Document = document) {
  const root = doc.getElementById?.("studioContextStrip");
  if (!root) return null;
  const byId = (id: string) => doc.getElementById(id);
  const identity = byId("stripIdentity"), slotGroup = byId("stripSlot"), xformGroup = byId("stripXform"), pill = byId("stripEditTarget"), hint = byId("stripHint");
  const slotButtons = Array.from(slotGroup?.querySelectorAll<HTMLButtonElement>("[data-strip-slot]") ?? []);
  const modeButtons = Array.from(xformGroup?.querySelectorAll<HTMLButtonElement>("[data-strip-mode]") ?? []);
  const pressed = (button: HTMLElement, on: boolean) => {
    button.setAttribute("aria-pressed", String(on)); button.classList.toggle("rs-on", on);
  };
  const describe = (button: HTMLElement, reason: string) => {
    button.title = reason; reason ? button.setAttribute("aria-description", reason) : button.removeAttribute("aria-description");
  };

  function sync(): void {
    const selection = controller.get();
    const isCue = selection.kind === "cue" && !!selection.cueKey;
    if (identity) identity.textContent = stripIdentity(selection);
    if (xformGroup) xformGroup.hidden = selection.kind === "none";
    const pole = isCue && selection.cueKey!.opcode === "ik" ? options.pole(selection) : { available: false };
    if (slotGroup) slotGroup.hidden = !pole.available;
    for (const button of slotButtons) {
      const slot: GizmoSlot = button.dataset.stripSlot === "pole" ? "pole" : "target";
      pressed(button, slot === selection.slot);
      describe(button, slot === "pole" && pole.reason ? studioText(pole.reason) : "");
    }
    for (const button of modeButtons) {
      const mode: TransformMode = button.dataset.stripMode === "translate" ? "translate" : "rotate";
      const reason = mode === "translate" ? selection.capability.translateReason : selection.capability.rotateReason;
      pressed(button, mode === selection.transformMode);
      button.disabled = !selection.capability[mode];
      describe(button, button.disabled && reason ? studioText(reason) : "");
    }
    if (hint) {
      const trReason = selection.capability.translateReason;
      const exprTarget = isCue && trReason === "js.companion.rig_studio.strip.reason.target_expression";
      const lockedBoth = isCue && !selection.capability.translate && !selection.capability.rotate &&
        !!trReason && trReason !== "js.companion.rig_studio.strip.reason.clip_readonly";
      const hintText = exprTarget ? studioText("js.companion.rig_studio.strip.hint.expression")
        : lockedBoth ? studioText(trReason!) : "";
      hint.hidden = !hintText;
      hint.textContent = hintText;
    }
    if (pill) {
      pill.hidden = !isCue;
      if (isCue) {
        const playhead = selection.editTarget === "playhead";
        const at = (playhead ? options.time() : selection.cueKey!.atS).toFixed(2);
        pill.textContent = playhead ? studioText("js.companion.rig_studio.strip.new_key_at", at) : studioText("js.companion.rig_studio.strip.source_at", at);
        pressed(pill, playhead);
        pill.title = studioText(playhead ? "js.companion.rig_studio.strip.keyat_on" : "js.companion.rig_studio.strip.keyat_off");
        pill.setAttribute("aria-description", pill.title);
      }
    }
  }

  for (const button of slotButtons) button.addEventListener("click", () => {
    controller.setSlot(button.dataset.stripSlot === "pole" ? "pole" : "target"); options.repose();
  });
  for (const button of modeButtons) button.addEventListener("click", () => {
    controller.setTransformMode(button.dataset.stripMode === "translate" ? "translate" : "rotate"); options.repose();
  });
  pill?.addEventListener("click", () => { controller.toggleEditTarget(); });
  // Pointer activation hands focus back to the viewport so W/E/K/C/Escape keep working;
  // keyboard activation (detail 0) keeps focus for Tab navigation.
  for (const button of [...slotButtons, ...modeButtons, ...(pill ? [pill] : [])]) {
    button.addEventListener("click", event => { if (event.detail > 0) button.blur(); });
  }
  controller.subscribe(sync);
  sync();
  return { sync };
}
