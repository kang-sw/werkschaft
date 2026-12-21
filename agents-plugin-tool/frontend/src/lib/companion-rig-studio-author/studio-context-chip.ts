import type { StudioContextPayload } from "./context.ts";
import type { CompanionStudioLayeredEvent } from "./layered-replay-events.ts";
import { studioText } from "./inspector.ts";

export interface StudioCaptureMetadata {
  mode?: "single" | "sequence";
  view?: string;
  frame_count?: number;
  frame_times_s?: number[];
  note?: string;
  layered?: boolean;
  layered_events?: CompanionStudioLayeredEvent[];
  layered_events_truncated?: boolean;
  capture_id: string;
  filename: string;
  attachment_url?: string;
  captured_at?: string;
  clip_key: string;
  playhead_s: number;
  hide_props: boolean;
  focus_source: string;
  width?: number;
  height?: number;
}
export const CONTEXT_TEXT = {
  title: "js.companion.rig_studio.context.title",
  clip: "js.companion.rig_studio.context.clip",
  playhead: "js.companion.rig_studio.context.playhead",
  selection: "js.companion.rig_studio.context.selection",
  locks: "js.companion.rig_studio.context.locks",
  draft: "js.companion.rig_studio.context.draft",
  auto_key: "js.companion.rig_studio.context.auto_key",
  camera: "js.companion.rig_studio.context.camera",
  capture: "js.companion.rig_studio.context.capture",
  clean: "js.companion.rig_studio.context.clean",
  dirty: "js.companion.rig_studio.context.dirty",
  on: "js.companion.rig_studio.context.on",
  off: "js.companion.rig_studio.context.off",
  none: "js.companion.rig_studio.context.none",
} as const;

export function studioContextSummary(context: StudioContextPayload | undefined, capture?: StudioCaptureMetadata) {
  const text = (key: keyof typeof CONTEXT_TEXT) => studioText(CONTEXT_TEXT[key]);
  return {
    clip: context?.clip_key || text("none"),
    playhead: (context?.playhead_s ?? 0).toFixed(2) + "s",
    selection: [context?.selected_bone, context?.selected_prop, context?.selected_key_id].filter(Boolean).join(" · ") || text("none"),
    locks: String(context?.locked_keyframes?.length ?? 0),
    draft: text(context?.draft_pose?.dirty ? "dirty" : "clean"),
    auto_key: text(context?.draft_pose?.auto_key ? "on" : "off"),
    camera: context?.camera?.preset || text("none"),
    capture: capture ? [capture.filename, capture.clip_key, capture.playhead_s.toFixed(2) + "s",
      capture.width && capture.height ? capture.width + "×" + capture.height : "",
      capture.hide_props ? studioText("js.companion.rig_studio.capture.no_props") : "",
      capture.focus_source, capture.captured_at].filter(Boolean).join(" · ") : text("none"),
  };
}

/** A small ambient readout; it owns no capture, keyframe lock, or send action. */
export function mountStudioContextChip(read: () => StudioContextPayload | undefined, doc: Document = document) {
  const button = doc.getElementById("studioAmbient"), popover = doc.getElementById("studioContextPopover");
  let capture: StudioCaptureMetadata | undefined;
  if (!button || !popover) return { sync() {}, captured(_value: StudioCaptureMetadata) {}, reset() {} };
  // The template owns the monochrome icon; only the label text is localized here.
  const label = button.querySelector?.<HTMLElement>(".rsa-context-label");
  if (label) label.textContent = studioText(CONTEXT_TEXT.title); else button.textContent = studioText(CONTEXT_TEXT.title);
  button.setAttribute("aria-controls", popover.id);
  button.setAttribute("aria-expanded", "false");
  popover.hidden = true;
  const fields = new Map<string, HTMLElement>();
  for (const key of ["clip", "playhead", "selection", "locks", "draft", "auto_key", "camera", "capture"] as const) {
    const row = doc.createElement("div"), label = doc.createElement("dt"), value = doc.createElement("dd");
    row.className = "rsa-context-row"; label.textContent = studioText(CONTEXT_TEXT[key]);
    value.dataset.contextField = key; row.append(label, value); popover.append(row); fields.set(key, value);
  }
  function sync() {
    const context = read();
    const summary = studioContextSummary(context, capture);
    for (const [key, value] of Object.entries(summary)) {
      const field = fields.get(key)!;
      if (field.textContent !== value) field.textContent = value;
    }
    button!.dataset.dirty = String(!!context?.draft_pose?.dirty);
  }
  function close() { popover!.hidden = true; button!.setAttribute("aria-expanded", "false"); }
  button.addEventListener("click", () => {
    sync(); popover.hidden = !popover.hidden; button.setAttribute("aria-expanded", String(!popover.hidden));
  });
  doc.addEventListener("keydown", event => {
    if (event.key === "Escape" && !popover.hidden) {
      event.preventDefault(); event.stopPropagation(); close(); button.focus();
    }
  }, true);
  doc.addEventListener("click", event => {
    if (event.target instanceof Node && !button.contains(event.target) && !popover.contains(event.target)) close();
  });
  return { sync, captured(value: StudioCaptureMetadata) { capture = { ...value }; sync(); }, reset() { capture = undefined; close(); sync(); } };
}
