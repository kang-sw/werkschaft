import { TIMELINE_RANGE_MAX_SPLITS } from "./timeline-range.ts";
import { mountStudioBackdrop } from "./backdrop.ts";
import type { StudioBridge } from "./bridge.ts";
import { captureSequence } from "./sequence-capture.ts";
import type { SequenceRequest, SequenceEvaluator, SequenceResult, SequenceView } from "./sequence-capture.ts";
import type { QuadCaptureResult } from "./quad-capture.ts";
import { traceStepCount } from "./skeletal-trace-render.ts";
import type { StudioCaptureMetadata } from "./studio-context-chip.ts";
import { studioText } from "./inspector.ts";
import { STUDIO_PREVIEW_MAX_AGE_MS } from "./preview.ts";
import { getStudioPopoverLayer } from "./popover.ts";
import { mountStudioMarkup } from "./markup-controller.ts";

export type StudioTraceMode = "off" | "key" | "full";
export const STUDIO_CAPTURE_TRACE_STORAGE_KEY = "ws.companion.rig_studio.capture.trace.v1";

function resolveCaptureStorage(doc: Document): Pick<Storage, "getItem" | "setItem"> | undefined {
  try {
    const storage = (doc.defaultView as { localStorage?: unknown } | null | undefined)?.localStorage
      ?? (typeof window !== "undefined" ? window.localStorage : undefined);
    if (storage && typeof (storage as Storage).getItem === "function" && typeof (storage as Storage).setItem === "function") {
      return storage as Pick<Storage, "getItem" | "setItem">;
    }
  } catch {
    // Storage access may throw in opaque-origin frames or restricted environments.
  }
  return undefined;
}

export function readCaptureTraceMode(doc: Document = document): StudioTraceMode {
  try {
    const raw = resolveCaptureStorage(doc)?.getItem(STUDIO_CAPTURE_TRACE_STORAGE_KEY);
    return raw === "key" || raw === "full" ? raw : "off";
  } catch {
    return "off";
  }
}

export function writeCaptureTraceMode(mode: StudioTraceMode, doc: Document = document): boolean {
  try {
    const storage = resolveCaptureStorage(doc);
    if (!storage) return false;
    storage.setItem(STUDIO_CAPTURE_TRACE_STORAGE_KEY, mode);
    return true;
  } catch {
    return false;
  }
}

export const CAPTURE_TEXT = {
  with_props: "js.companion.rig_studio.capture.with_props",
  avatar_only: "js.companion.rig_studio.capture.avatar_only",
  no_props: "js.companion.rig_studio.capture.no_props",
  current: "js.companion.rig_studio.capture.current",
  front: "js.companion.rig_studio.capture.front",
  side: "js.companion.rig_studio.capture.side",
  top: "js.companion.rig_studio.capture.top",
  preview: "js.companion.rig_studio.capture.preview",
  download: "js.companion.rig_studio.capture.download",
  open_chat: "js.companion.rig_studio.capture.open_chat",
  close: "js.companion.rig_studio.capture.close",
  unavailable: "js.companion.rig_studio.capture.unavailable",
  failed: "js.companion.rig_studio.capture.failed",
} as const;

export interface StudioCaptureCommand extends SequenceRequest { captureId: string; hideProps: boolean }
/** The SSE stream is pack-scoped. Claim locally before queueing any asynchronous work. */
export function createCaptureCommandGuard() {
  const seen = new Map<string, number>();
  return (raw: string, now: number): StudioCaptureCommand | undefined => {
    let data: Record<string, unknown>;
    try { data = JSON.parse(raw) as Record<string, unknown>; } catch { return; }
    if (!data || typeof data !== "object" || typeof data.capture_id !== "string" ||
      !/^[A-Za-z0-9_-]{1,64}$/.test(data.capture_id) || typeof data.issued_ms !== "number" ||
      !Number.isFinite(data.issued_ms) || Math.abs(now - data.issued_ms) > STUDIO_PREVIEW_MAX_AGE_MS ||
      (data.hide_props !== undefined && typeof data.hide_props !== "boolean")) return;
    const views = ["quad", "front_side", "current", "front", "side", "top"];
    if (data.view !== undefined && !views.includes(String(data.view))) return;
    const multi = data.frames !== undefined || data.times_sec !== undefined;
    const view = (data.view ?? (multi ? "front_side" : "quad")) as SequenceView;
    const cap = view === "quad" ? 4 : view === "front_side" ? 6 : 12;
    const seconds = (v: unknown) => typeof v === "number" && Number.isFinite(v) && v >= 0 && v <= 600;
    if (data.frames !== undefined && (!Number.isInteger(data.frames) || Number(data.frames) < 2 || Number(data.frames) > cap || data.times_sec !== undefined)) return;
    if (data.times_sec !== undefined && (!Array.isArray(data.times_sec) || data.times_sec.length < 2 || data.times_sec.length > cap || !data.times_sec.every(seconds))) return;
    if ([data.start_sec, data.end_sec].some(v => v !== undefined && (!seconds(v) || data.frames === undefined))) return;
    if (data.start_sec !== undefined && data.end_sec !== undefined && Number(data.end_sec) <= Number(data.start_sec)) return;
    for (const [id, issued] of seen) if (Math.abs(now - issued) > STUDIO_PREVIEW_MAX_AGE_MS) seen.delete(id);
    if (seen.has(data.capture_id)) return;
    seen.set(data.capture_id, data.issued_ms);
    // Trace fields degrade instead of dropping: an unknown overlay or bad trace value still captures.
    const trace = data.overlay === "skeletal_trace";
    return { captureId: data.capture_id, hideProps: data.hide_props === true,
      ...(trace ? { overlay: "skeletal_trace" as const, traceSteps: traceStepCount(data.trace_steps), traceBones: data.trace_bones === "full" ? "full" as const : "key" as const } : {}),
      ...(data.view !== undefined ? { view } : {}),
      ...(data.frames !== undefined ? { frames: Number(data.frames) } : {}),
      ...(data.times_sec !== undefined ? { timesSec: data.times_sec as number[] } : {}),
      ...(data.start_sec !== undefined ? { startSec: Number(data.start_sec) } : {}),
      ...(data.end_sec !== undefined ? { endSec: Number(data.end_sec) } : {}) };
  };
}

export function copyStudioText(text: string): void {
  try {
    const writeText = globalThis.navigator?.clipboard?.writeText;
    if (typeof writeText === "function") void writeText.call(globalThis.navigator.clipboard, text).catch(() => {});
  } catch { /* Clipboard access is optional in restricted or insecure contexts. */ }
}

export function postStudioInsertText(frame: HTMLIFrameElement, text: string): void {
  frame.contentWindow!.postMessage({ wsCompanionCompact: "studio-insert-text", text, focus: false }, location.origin);
}

export function studioChatAvailable(doc: Document, replyId: string): HTMLIFrameElement | undefined {
  const frame = doc.getElementById("studioChat") as HTMLIFrameElement | null;
  const status = doc.getElementById("studioAgentStatus")?.dataset.state;
  if (!replyId || !frame || frame.hidden || !frame.getAttribute("src") || !frame.contentWindow ||
    ["connecting", "fork", "closed", "handed-off"].includes(status ?? "") ||
    doc.getElementById("studioApp")?.classList.contains("rsa-chat-collapsed")) return;
  try {
    if (new URL(frame.src, location.origin).origin !== location.origin || !frame.contentDocument?.getElementById("ctext")) return;
  } catch { return; }
  return frame;
}

export async function uploadStudioCapture(result: QuadCaptureResult & Partial<SequenceResult>, packId: string, replyId: string, captureId?: string): Promise<StudioCaptureMetadata> {
  const query = new URLSearchParams({ pack_id: packId, reply_id: replyId,
    hide_props: String(result.hideProps), focus_source: result.focusSource });
  if (captureId) query.set("capture_id", captureId);
  const form = new FormData();
  for (const [key, value] of query) form.set(key, value);
  form.set("image", result.blob, "capture.png");
  form.set("mode", result.mode ?? "single"); form.set("view", result.view ?? "quad");
  form.set("frame_count", String(result.frameCount ?? 1));
  form.set("frame_times_s", JSON.stringify(result.frameTimesS ?? []));
  if (result.note) form.set("note", result.note);
  if (result.overlay === "skeletal_trace") form.set("overlay", "skeletal_trace");
  const response = await fetch("/api/companion/studio/capture?" + query, {
    method: "POST", credentials: "same-origin", body: form,
  });
  if (!response.ok) throw Object.assign(new Error(studioText(CAPTURE_TEXT.failed) + " (" + response.status + ")"), { status: response.status });
  const metadata = await response.json() as StudioCaptureMetadata & { captured?: boolean };
  if (!metadata.captured || !/^[a-f0-9]{16}-[1-9][0-9]*\.png$/.test(metadata.filename)) throw new Error(studioText(CAPTURE_TEXT.failed));
  return metadata;
}

export function showCapturePreview(result: QuadCaptureResult, doc: Document = document) {
  const text = (key: keyof typeof CAPTURE_TEXT) => studioText(CAPTURE_TEXT[key]);
  const dialog = doc.createElement("dialog"); dialog.id = "studioCapturePreview"; dialog.className = "rsa-capture-preview";
  const header = doc.createElement("header"), title = doc.createElement("h2"), close = doc.createElement("button");
  title.textContent = text("preview"); close.textContent = "×"; close.type = "button"; close.setAttribute("aria-label", text("close"));
  const notice = doc.createElement("p"); notice.textContent = text("open_chat");
  const image = doc.createElement("img"), download = doc.createElement("a");
  const url = URL.createObjectURL(result.blob);
  image.src = url; image.alt = text("preview"); image.width = result.width; image.height = result.height;
  download.id = "studioCaptureDownload"; download.href = url; download.download = result.hideProps ? "studio-4-view-no-props.png" : "studio-4-view.png";
  download.textContent = text("download"); header.append(title, close); dialog.append(header, notice, image, download);
  let disposed = false;
  const dispose = () => { if (!disposed) { disposed = true; URL.revokeObjectURL(url); dialog.remove(); } };
  close.addEventListener("click", () => dialog.close());
  dialog.addEventListener("close", dispose);
  dialog.addEventListener("cancel", () => { dialog.close(); });
  doc.body.append(dialog); dialog.showModal();
  return { dialog, dispose };
}

/** Timeline range capture: `splits` equal sub-intervals of [startSec, endSec] traced as one
 * front_side skeletal_trace contact sheet; `mention` is the composer citation staged with it. */
export interface StudioRangeCaptureRequest { startSec: number; endSec: number; splits: number; mention: string }
/** staged: uploaded, attach-ref then studio-insert-text posted to #studioChat.
 * preview: chat unavailable or upload failed; preview dialog shown and mention copied to the clipboard.
 * failed: capture threw (reported through the controller's error callback).
 * cancelled: pack/reply changed mid-capture; nothing staged or shown. */
export type StudioRangeCaptureOutcome = "staged" | "preview" | "failed" | "cancelled";

/** Shared manual/SSE transport. Capture and attachment staging never dispatch a chat turn. */
export function mountStudioCapture(S: StudioBridge, options: {
  replyId(): string;
  prepare(): Promise<void>;
  evaluator?(): SequenceEvaluator | undefined;
  captured(metadata: StudioCaptureMetadata): void;
  error(error: unknown): void;
}, doc: Document = document) {
  const backdrop = mountStudioBackdrop(doc);
  const guard = createCaptureCommandGuard();
  const main = doc.getElementById("btnQuadCapture") as HTMLButtonElement | null;
  const caret = doc.getElementById("btnQuadCaptureMenu");
  const menu = doc.getElementById("studioCaptureMenu");
  // The shared popover layer escapes the clipped viewport and owns dismissal.
  const popover = caret && menu ? getStudioPopoverLayer(doc).register({ anchor: caret, panel: menu, align: "end" }) : null;
  const hideMenu = () => popover?.close();
  let work: Promise<void> = Promise.resolve();
  let markupActive = false, pending = 0;
  let traceMode: StudioTraceMode = readCaptureTraceMode(doc);
  const markupButton = doc.getElementById("btnStudioMarkup") as HTMLButtonElement | null;
  const traceGroup = doc.getElementById("segCaptureTrace");
  const traceButtons: HTMLButtonElement[] = traceGroup
    ? (typeof traceGroup.querySelectorAll === "function"
      ? Array.from(traceGroup.querySelectorAll<HTMLButtonElement>("[data-capture-trace]"))
      : Array.from(traceGroup.children ?? []).filter((el): el is HTMLButtonElement =>
        Boolean((el as HTMLElement).dataset?.captureTrace)))
    : [];
  const syncTraceButtons = () => {
    for (const button of traceButtons) {
      const active = button.dataset?.captureTrace === traceMode;
      button.classList?.toggle?.("rs-on", active);
      button.setAttribute?.("aria-pressed", String(active));
      button.disabled = markupActive || pending > 0;
    }
  };
  const syncButtons = () => {
    for (const button of [main, markupButton, caret, doc.getElementById("btnStudioBackdrop"), doc.getElementById("btnQuadCaptureWithProps"), doc.getElementById("btnQuadCaptureNoProps"), ...traceButtons]) {
      if (button) (button as HTMLButtonElement).disabled = markupActive || pending > 0;
    }
  };
  const serial = <T>(run: () => Promise<T>): Promise<T> => {
    pending++; syncButtons();
    const task = work.then(run, run);
    work = task.then(() => {}, () => {});
    return task.finally(() => { pending--; syncButtons(); });
  };
  const captureLabels = () => [CAPTURE_TEXT.current, CAPTURE_TEXT.front, CAPTURE_TEXT.side, CAPTURE_TEXT.top, CAPTURE_TEXT.no_props].map(key => studioText(key)) as [string, string, string, string, string];
  const stageAttachment = async (result: QuadCaptureResult & Partial<SequenceResult>, packId: string, replyId: string, valid: () => boolean, captureId?: string, inserted?: (frame: HTMLIFrameElement) => void) => {
    const metadata = await uploadStudioCapture(result, packId, replyId, captureId);
    if (!valid()) return false;
    options.captured(metadata);
    if (captureId) return true;
    const frame = studioChatAvailable(doc, replyId);
    const views = (result.mode ?? "single") === "single" && (result.view ?? "quad") === "quad" ? captureLabels().slice(0, 4) : undefined;
    if (frame) {
      const message = { wsCompanionCompact: "attach-ref", filename: metadata.filename, url: metadata.attachment_url, views };
      if (inserted) {
        // A visible composer can still refuse a full attachment queue.
        const accepted = await new Promise<boolean>(resolve => {
          const channel = new MessageChannel();
          const finish = (value: boolean) => {
            clearTimeout(timer); channel.port1.close(); channel.port2.close(); resolve(value);
          };
          const timer = setTimeout(() => finish(false), 3000);
          channel.port1.onmessage = event => finish(event.data === true);
          try { frame.contentWindow!.postMessage(message, location.origin, [channel.port2]); }
          catch { finish(false); }
        });
        if (!accepted || !valid()) return false;
        inserted(frame);
      } else frame.contentWindow!.postMessage(message, location.origin);
      return frame;
    }
    return false;
  };
  const markup = mountStudioMarkup({
    backdrop,
    active(on) { markupActive = on; hideMenu(); syncButtons(); },
    error: options.error,
    freeze() {
      const packId = S.state.packInfo?.id, replyId = options.replyId();
      const valid = () => !!packId && S.state.packInfo?.id === packId && options.replyId() === replyId;
      if (doc.getElementById("studioApp")?.classList.contains("rsa-chat-collapsed")) doc.getElementById("studioChatToggle")?.click();
      return serial(async () => {
        if (!valid() || !packId) return;
        await options.prepare(); if (!valid()) return;
        // Forward the complete stage snapshot, including live quad cameras.
        const input = S.stage?.getCaptureInputs?.();
        if (!input) throw new Error(studioText(CAPTURE_TEXT.unavailable));
        const result = await captureSequence(input, { evaluator: options.evaluator?.(), packId, hideProps: false, document: doc,
          background: backdrop.get(), foreground: true,
          clipKey: S.getSelectedItem()?.clip?.key, playheadS: S.state.playTime, labels: captureLabels() });
        if (!valid()) return;
        return { result, valid, attach: (marked: QuadCaptureResult) => serial(async () => {
          if (!valid()) return;
          if (!studioChatAvailable(doc, replyId)) { showCapturePreview(marked, doc); return; }
          const staged = await stageAttachment(marked, packId, replyId, valid);
          if (valid() && !staged) showCapturePreview(marked, doc);
        }) };
      });
    },
  }, doc);
  const enqueue = (command?: StudioCaptureCommand) => {
    const packId = S.state.packInfo?.id, replyId = options.replyId();
    const manual = !command?.captureId;
    const hideProps = command?.hideProps ?? false;
    const valid = () => S.state.packInfo?.id === packId && options.replyId() === replyId;
    const run = async () => {
      if (!packId || !valid()) return;
      try {
        await options.prepare();
        if (!valid()) return;
        // Forward the complete stage snapshot, including live quad cameras.
        const input = S.stage?.getCaptureInputs?.();
        if (!input) throw new Error(studioText(CAPTURE_TEXT.unavailable));
        const labels = captureLabels();
        const result = await captureSequence(input, { ...command, evaluator: options.evaluator?.(), packId, hideProps, document: doc, background: backdrop.get(), clipKey: S.getSelectedItem()?.clip?.key,
          playheadS: S.state.playTime, labels });
        if (!valid()) return;
        if (!manual || studioChatAvailable(doc, replyId)) {
          try {
            const staged = await stageAttachment(result, packId, replyId, valid, command?.captureId);
            if (!valid() || !manual || staged) return;
          } catch (error) {
            if (!manual) {
              // A different connected tab may have claimed this broadcast first.
              if (error && typeof error === "object" && "status" in error && error.status === 409) return;
              throw error;
            }
            options.error(error);
          }
        }
        if (manual) showCapturePreview(result, doc);
      } catch (error) { options.error(error); }
    };
    return serial(run);
  };
  const busy = () => markupActive || pending > 0;
  const range = (request: StudioRangeCaptureRequest): Promise<StudioRangeCaptureOutcome> | undefined => {
    if (busy() || !Number.isInteger(request.splits) || request.splits < 1 || request.splits > TIMELINE_RANGE_MAX_SPLITS ||
      !Number.isFinite(request.startSec) || !Number.isFinite(request.endSec) || request.endSec <= request.startSec) return;
    const packId = S.state.packInfo?.id, replyId = options.replyId();
    const selectedKey = S.state.selectedKey;
    const valid = () => S.state.packInfo?.id === packId && options.replyId() === replyId && S.state.selectedKey === selectedKey;
    return serial(async (): Promise<StudioRangeCaptureOutcome> => {
      if (!packId || !valid()) return "cancelled";
      try {
        await options.prepare();
        if (!valid()) return "cancelled";
        const input = S.stage?.getCaptureInputs?.();
        if (!input) throw new Error(studioText(CAPTURE_TEXT.unavailable));
        const result = await captureSequence(input, { frames: request.splits, startSec: request.startSec, endSec: request.endSec,
          view: "front_side", overlay: "skeletal_trace", traceBones: traceMode === "full" ? "full" : "key", maxFrames: TIMELINE_RANGE_MAX_SPLITS,
          evaluator: options.evaluator?.(), packId, hideProps: false, document: doc, background: backdrop.get(),
          clipKey: S.getSelectedItem()?.clip?.key, playheadS: S.state.playTime, labels: captureLabels() });
        if (!valid()) return "cancelled";
        if (studioChatAvailable(doc, replyId)) {
          try {
            const frame = await stageAttachment(result, packId, replyId, valid, undefined, frame => postStudioInsertText(frame, request.mention));
            if (!valid()) return "cancelled";
            if (frame) return "staged";
          } catch (error) { if (!valid()) return "cancelled"; options.error(error); }
        }
        showCapturePreview(result, doc);
        copyStudioText(request.mention);
        return "preview";
      } catch (error) { if (!valid()) return "cancelled"; options.error(error); return "failed"; }
    });
  };
  const traceOptions = (): Pick<SequenceRequest, "overlay" | "traceBones"> =>
    traceMode === "off" ? {} : { overlay: "skeletal_trace", traceBones: traceMode };
  const manual = (hideProps = false) => { hideMenu(); if (markupActive) return Promise.resolve(); return enqueue({ captureId: "", hideProps, ...traceOptions() }); };
  main?.addEventListener("click", () => { void manual(); });
  doc.getElementById("btnQuadCaptureWithProps")?.addEventListener("click", () => { void manual(); });
  doc.getElementById("btnQuadCaptureNoProps")?.addEventListener("click", () => { void manual(true); });
  for (const button of traceButtons) {
    button.addEventListener("click", () => {
      const value = button.dataset?.captureTrace;
      if (value !== "off" && value !== "key" && value !== "full") return;
      traceMode = value;
      writeCaptureTraceMode(traceMode, doc);
      syncTraceButtons();
    });
  }
  syncTraceButtons();
  return {
    listen(events: EventSource, valid: () => boolean) {
      events.addEventListener("studio-capture", event => {
        if (!valid()) return;
        const command = guard((event as MessageEvent<string>).data, Date.now());
        if (command) void enqueue(command);
      });
    },
    manual,
    busy,
    range,
    traceMode: () => traceMode,
    markup,
  };
}
