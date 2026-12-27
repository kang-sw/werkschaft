import type { Rect } from "../preview-region-capture.ts";
import { compositeStrokesOnCanvas } from "./capture-annotation.ts";
import type { Stroke } from "./capture-annotation.ts";
import { windowCaptureBlock } from "./capture-serialization.ts";
import type { CameraCopyRequest, CameraCopyResult, CaptureContext, CopyMode } from "./window-capture-contract.ts";
import { CAPTURE_IMAGE_MAX_BYTES } from "./window-camera.ts";
import type { Translate } from "./window-camera.ts";

// Review-stage clipboard copy: the shell hands the overlay a bridge only when
// the Desktop host declares capture.clipboard.v1 and exposes copy().
export type CopyBridge = {
  write(payload: CameraCopyRequest): Promise<CameraCopyResult>;
  // Cmd on macOS, Ctrl elsewhere, matching the host's review-stage chords.
  mac: boolean;
};
export type CopyShot = { image: Blob; rect: Rect; context: CaptureContext };

// encodeCrop renders crop c of the decoded frozen image as a PNG with every
// settled annotation stroke composited, for both Apply and copy.
export async function encodeCrop(doc: Document, img: CanvasImageSource, c: Rect, strokes: readonly Stroke[]): Promise<Blob | null> {
  const cv = doc.createElement("canvas");
  cv.width = c.width;
  cv.height = c.height;
  const ctx = cv.getContext("2d");
  if (!ctx) return null;
  ctx.drawImage(img, c.x, c.y, c.width, c.height, 0, 0, c.width, c.height);
  if (strokes.length > 0) compositeStrokesOnCanvas(ctx, strokes, c, { width: c.width, height: c.height });
  const image = await new Promise<Blob | null>((resolve) => cv.toBlob(resolve, "image/png"));
  return image && image.type === "image/png" && image.size ? image : null;
}

export function copyShortcut(mac: boolean, mode: CopyMode): string {
  if (mac) return mode === "bundle" ? "⌘C" : "⌘⇧C";
  return mode === "bundle" ? "Ctrl+C" : "Ctrl+Shift+C";
}

// copyKeyMode mirrors the host chord: a logical Latin "c" first, the physical
// KeyC for non-Latin layouts; no Alt, no autorepeat, no IME composition.
export function copyKeyMode(e: KeyboardEvent, mac: boolean): CopyMode | null {
  if (e.isComposing || e.keyCode === 229 || e.repeat || e.altKey) return null;
  const latin = typeof e.key === "string" && /^[a-z]$/i.test(e.key);
  if (latin ? e.key.toLowerCase() !== "c" : e.code !== "KeyC") return null;
  if (mac ? !e.metaKey || e.ctrlKey : !e.ctrlKey || e.metaKey) return null;
  return e.shiftKey ? "image-only" : "bundle";
}

function editable(el: unknown): boolean {
  if (!el || typeof el !== "object") return false;
  const tag = String((el as Element).tagName || "").toUpperCase();
  return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || (el as HTMLElement).isContentEditable === true;
}

// copyKeyBlocked leaves the chord to text editing and an existing selection.
export function copyKeyBlocked(doc: Document, e: Event): boolean {
  if (editable(e.target) || editable(doc.activeElement)) return true;
  const sel = typeof doc.getSelection === "function" ? doc.getSelection() : null;
  return !!sel && !sel.isCollapsed;
}

export function copyButton(doc: Document, t: Translate, mode: CopyMode, mac: boolean): HTMLButtonElement {
  const keys = copyShortcut(mac, mode);
  const b = doc.createElement("button");
  b.type = "button";
  b.className = "wcam-copy";
  b.disabled = true;
  b.setAttribute("data-copy", mode);
  b.setAttribute("aria-keyshortcuts", (mac ? "Meta+" : "Control+") + (mode === "bundle" ? "C" : "Shift+C"));
  b.title = mode === "bundle" ? t("js.camera.copy.bundle.title", keys) : t("js.camera.copy.image.title", keys);
  const lbl = doc.createElement("span");
  lbl.className = "wcam-copy-lbl";
  lbl.textContent = mode === "bundle" ? t("js.camera.copy.bundle") : t("js.camera.copy.image");
  const kbd = doc.createElement("kbd");
  kbd.className = "wcam-copy-kbd";
  kbd.setAttribute("aria-hidden", "true");
  kbd.textContent = keys;
  b.append(lbl, kbd);
  return b;
}

export function copyDoneKey(mode: CopyMode): string {
  return mode === "bundle" ? "js.camera.copy.done" : "js.camera.copy.done.image";
}

// copyCapture writes one shot: the PNG and, in bundle mode, its slot-1
// window capture block (note always empty at capture time). Image-only omits
// the text key entirely. Resolves null on success or the failure message key.
export async function copyCapture(bridge: CopyBridge, mode: CopyMode, shot: CopyShot): Promise<string | null> {
  if (shot.image.size > CAPTURE_IMAGE_MAX_BYTES) return "js.camera.copy.toolarge";
  let text: string | undefined;
  if (mode === "bundle") {
    text = windowCaptureBlock({
      card: "window", rect: shot.rect, image: 1, raster: "ok", lineage: null, lineageState: "none", note: "", context: shot.context,
    });
    if (!text) return "js.camera.copy.failed";
  }
  let res: CameraCopyResult;
  try {
    const png = new Uint8Array(await shot.image.arrayBuffer());
    res = await bridge.write(text === undefined ? { png } : { png, text });
  } catch {
    return "js.camera.copy.failed";
  }
  if (res && res.ok === true) return null;
  return res && res.ok === false && res.code === "too-large" ? "js.camera.copy.toolarge" : "js.camera.copy.failed";
}
