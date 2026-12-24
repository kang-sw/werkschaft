import type { SequenceRequest, SequenceResult, SequenceView } from "./sequence-capture.ts";
import type { QuadCaptureResult } from "./quad-capture.ts";
import { traceStepCount } from "./skeletal-trace-render.ts";
import type { StudioCaptureMetadata } from "./studio-context-chip.ts";
import { studioText } from "./inspector.ts";
import { STUDIO_PREVIEW_MAX_AGE_MS } from "./preview.ts";
import type { LayeredReplayInputEvent } from "./layered-replay-capture.ts";
import type { CompanionStudioLayeredEvent } from "./layered-replay-events.ts";

export type StudioTraceMode = "off" | "key" | "full";
export const STUDIO_CAPTURE_TRACE_STORAGE_KEY = "ws.companion.rig_studio.capture.trace.v1";
export const LAYERED_CAPTURE_MAX_WAIT_MS = 30_000;
export const SMOKE_LAYERED_TIMES_SEC = [0, 1.15, 2.3, 3.45] as const;
const LAYERED_INPUT_MAX_EVENTS = 64, LAYERED_INPUT_MAX_KIND_RUNES = 64;
const LAYERED_INPUT_MAX_BYTES = 64 * 1024, LAYERED_ERROR_MAX_BYTES = 1024;
const utf8Encoder = new TextEncoder();
const byteLength = (text: string) => utf8Encoder.encode(text).length;
const isRecord = (value: unknown): value is Record<string, unknown> => !!value && typeof value === "object" && !Array.isArray(value);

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
  layered_preview: "js.companion.rig_studio.capture.layered_preview",
  layered_events: "js.companion.rig_studio.capture.layered_events",
  layered_copy: "js.companion.rig_studio.capture.layered_copy",
  layered_truncated: "js.companion.rig_studio.capture.layered_truncated",
  layered_unacknowledged: "js.companion.rig_studio.capture.layered_unacknowledged",
  layered_unavailable: "js.companion.rig_studio.capture.layered_unavailable",
} as const;

export interface StudioCaptureCommand extends SequenceRequest { captureId: string; hideProps: boolean;
  layered?: boolean; layeredEvents?: LayeredReplayInputEvent[]; layeredPreset?: "smoke";
  layeredDurationSec?: number; deadlineMs?: number }
export interface StudioLayeredCaptureCommand extends StudioCaptureCommand { layered: true; deadlineMs: number }
/** The SSE stream is pack-scoped. Claim locally before queueing any asynchronous work. */
export function createCaptureCommandGuard() {
  const seen = new Map<string, { issued: number; layered: boolean }>();
  return (raw: string, now: number): StudioCaptureCommand | undefined => {
    let data: Record<string, unknown>;
    try { data = JSON.parse(raw) as Record<string, unknown>; } catch { return; }
    if (!isRecord(data) || typeof data.capture_id !== "string" ||
      !/^[A-Za-z0-9_-]{1,64}$/.test(data.capture_id) || typeof data.issued_ms !== "number" ||
      !Number.isFinite(data.issued_ms) || (data.hide_props !== undefined && typeof data.hide_props !== "boolean")) return;
    if (data.layered !== undefined && typeof data.layered !== "boolean") return;
    const layered = data.layered === true;
    if (Math.abs(now - data.issued_ms) > (layered ? LAYERED_CAPTURE_MAX_WAIT_MS : STUDIO_PREVIEW_MAX_AGE_MS)) return;
    const views = ["quad", "front_side", "current", "front", "side", "top"];
    if (data.view !== undefined && (typeof data.view !== "string" || !views.includes(data.view))) return;
    const multi = data.frames !== undefined || data.times_sec !== undefined;
    const view = (data.view ?? (multi ? "front_side" : "quad")) as SequenceView;
    const cap = view === "quad" ? 4 : view === "front_side" ? 6 : 12;
    const seconds = (v: unknown) => typeof v === "number" && Number.isFinite(v) && v >= 0 && v <= 600;
    if (data.frames !== undefined && (!Number.isInteger(data.frames) || Number(data.frames) < 2 || Number(data.frames) > cap || data.times_sec !== undefined)) return;
    if (data.times_sec !== undefined && (!Array.isArray(data.times_sec) || data.times_sec.length < 2 || data.times_sec.length > cap || !data.times_sec.every(seconds))) return;
    if ([data.start_sec, data.end_sec].some(v => v !== undefined && (!seconds(v) || data.frames === undefined))) return;
    if (data.start_sec !== undefined && data.end_sec !== undefined && Number(data.end_sec) <= Number(data.start_sec)) return;
    let layeredFields: Pick<StudioLayeredCaptureCommand, "layeredEvents" | "layeredPreset" | "layeredDurationSec" | "deadlineMs"> | undefined;
    if (!layered) {
      if (data.layered_events !== undefined || data.layered_duration_sec !== undefined) return;
      if (data.layered_preset !== undefined && (typeof data.layered_preset !== "string" || data.layered_preset.trim() !== "")) return;
    } else {
      if (data.frames !== undefined || data.start_sec !== undefined || data.end_sec !== undefined) return;
      if (data.overlay !== undefined && data.overlay !== "none" && data.overlay !== "") return;
      if (data.trace_steps !== undefined || data.trace_bones !== undefined) return;
      const times = data.times_sec as number[] | undefined;
      if (!times) return;
      for (let i = 0; i < times.length; i++) {
        const t = times[i]!;
        if (t > 30 || (i > 0 && t < times[i - 1]!)) return;
      }
      let preset: "smoke" | undefined;
      if (data.layered_preset !== undefined) {
        if (typeof data.layered_preset !== "string") return;
        const trimmed = data.layered_preset.trim();
        if (trimmed !== "" && trimmed !== "smoke") return;
        if (trimmed !== "") preset = "smoke";
      }
      let duration: number | undefined;
      if (data.layered_duration_sec !== undefined) {
        if (typeof data.layered_duration_sec !== "number" || !Number.isFinite(data.layered_duration_sec)) return;
        if (data.layered_duration_sec < times[times.length - 1]! || data.layered_duration_sec > 30) return;
        duration = data.layered_duration_sec;
      }
      const horizon = duration ?? times[times.length - 1]!;
      let events: LayeredReplayInputEvent[] | undefined;
      if (data.layered_events !== undefined) {
        if (!Array.isArray(data.layered_events) || data.layered_events.length > LAYERED_INPUT_MAX_EVENTS) return;
        events = [];
        for (const rawEvent of data.layered_events) {
          if (!isRecord(rawEvent)) return;
          for (const key of Object.keys(rawEvent)) if (key !== "at_sec" && key !== "kind" && key !== "payload") return;
          const at = rawEvent.at_sec;
          if (typeof at !== "number" || !Number.isFinite(at) || at < 0 || at > horizon) return;
          if (typeof rawEvent.kind !== "string") return;
          const kind = rawEvent.kind.trim();
          if (!kind || [...kind].length > LAYERED_INPUT_MAX_KIND_RUNES) return;
          if (rawEvent.payload !== undefined && !isRecord(rawEvent.payload)) return;
          events.push({ at_sec: at, kind, ...(rawEvent.payload !== undefined ? { payload: rawEvent.payload } : {}) });
        }
        if (preset !== undefined) return;
        if (byteLength(JSON.stringify(events)) > LAYERED_INPUT_MAX_BYTES) return;
      }
      let deadlineMs = now + LAYERED_CAPTURE_MAX_WAIT_MS;
      if (data.deadline_unix_ms !== undefined) {
        if (typeof data.deadline_unix_ms !== "number" || !Number.isFinite(data.deadline_unix_ms)) return;
        deadlineMs = Math.min(deadlineMs, data.deadline_unix_ms);
      }
      layeredFields = { deadlineMs, ...(events !== undefined ? { layeredEvents: events } : {}),
        ...(preset ? { layeredPreset: preset } : {}), ...(duration !== undefined ? { layeredDurationSec: duration } : {}) };
    }
    for (const [id, entry] of seen) if (Math.abs(now - entry.issued) > (entry.layered ? LAYERED_CAPTURE_MAX_WAIT_MS : STUDIO_PREVIEW_MAX_AGE_MS)) seen.delete(id);
    if (seen.has(data.capture_id)) return;
    seen.set(data.capture_id, { issued: data.issued_ms, layered });
    // Trace fields degrade instead of dropping: an unknown overlay or bad trace value still captures.
    const trace = !layered && data.overlay === "skeletal_trace";
    const command: StudioCaptureCommand = { captureId: data.capture_id, hideProps: data.hide_props === true,
      ...(trace ? { overlay: "skeletal_trace" as const, traceSteps: traceStepCount(data.trace_steps), traceBones: data.trace_bones === "full" ? "full" as const : "key" as const } : {}),
      ...(data.view !== undefined ? { view } : {}),
      ...(data.frames !== undefined ? { frames: Number(data.frames) } : {}),
      ...(data.times_sec !== undefined ? { timesSec: data.times_sec as number[] } : {}),
      ...(data.start_sec !== undefined ? { startSec: Number(data.start_sec) } : {}),
      ...(data.end_sec !== undefined ? { endSec: Number(data.end_sec) } : {}) };
    return layeredFields ? { ...command, layered: true as const, ...layeredFields } : command;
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

export type StudioCaptureUploadResult = QuadCaptureResult & Partial<SequenceResult> & {
  layered?: boolean; layered_events?: CompanionStudioLayeredEvent[]; layered_events_truncated?: boolean;
};
export async function uploadStudioCapture(result: StudioCaptureUploadResult, packId: string, replyId: string, captureId?: string, init: { signal?: AbortSignal } = {}): Promise<StudioCaptureMetadata> {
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
  if (result.layered) {
    form.set("layered", "1");
    form.set("layered_events", JSON.stringify(result.layered_events ?? []));
    if (result.layered_events_truncated === true) form.set("layered_events_truncated", "1");
  }
  const response = await fetch("/api/companion/studio/capture?" + query, {
    method: "POST", credentials: "same-origin", body: form, ...(init.signal ? { signal: init.signal } : {}),
  });
  if (!response.ok) throw Object.assign(new Error(studioText(CAPTURE_TEXT.failed) + " (" + response.status + ")"), { status: response.status });
  const metadata = await response.json() as StudioCaptureMetadata & { captured?: boolean };
  if (!metadata.captured || !/^[a-f0-9]{16}-[1-9][0-9]*\.png$/.test(metadata.filename)) throw new Error(studioText(CAPTURE_TEXT.failed));
  return metadata;
}

function truncateUtf8(text: string, maxBytes: number): string {
  if (byteLength(text) <= maxBytes) return text;
  let out = "", used = 0;
  for (const char of text) {
    const size = byteLength(char);
    if (used + size > maxBytes) break;
    out += char; used += size;
  }
  return out;
}

/** Explicit, bounded failure note for a layered capture POST (<=1024 UTF-8 bytes). */
export function layeredFailureNote(error: unknown): string {
  const raw = typeof error === "string" ? error
    : error && typeof error === "object" && "message" in error && typeof error.message === "string" ? error.message
    : String(error ?? "");
  const note = raw.replace(/[\u0000-\u001f\u007f-\u009f\s]+/g, " ").trim() || studioText(CAPTURE_TEXT.layered_unavailable);
  return truncateUtf8(note, LAYERED_ERROR_MAX_BYTES).trim() || studioText(CAPTURE_TEXT.layered_unavailable);
}

export interface StudioLayeredFailureResult { captured: false; layered?: boolean; capture_id?: string; note?: string }
/** Resolves a bound pending layered waiter with captured:false and no attachment mutation. */
export async function uploadStudioLayeredFailure(packId: string, replyId: string, captureId: string, note: string, init: { signal?: AbortSignal } = {}): Promise<StudioLayeredFailureResult> {
  if (!captureId) throw new Error(studioText(CAPTURE_TEXT.failed));
  const query = new URLSearchParams({ pack_id: packId, reply_id: replyId, capture_id: captureId });
  const form = new FormData();
  for (const [key, value] of query) form.set(key, value);
  form.set("layered", "1");
  form.set("layered_error", layeredFailureNote(note));
  const response = await fetch("/api/companion/studio/capture?" + query, {
    method: "POST", credentials: "same-origin", body: form, ...(init.signal ? { signal: init.signal } : {}),
  });
  if (!response.ok) throw Object.assign(new Error(studioText(CAPTURE_TEXT.failed) + " (" + response.status + ")"), { status: response.status });
  const metadata = await response.json() as StudioLayeredFailureResult;
  if (metadata.captured !== false || metadata.layered !== true) throw new Error(studioText(CAPTURE_TEXT.failed));
  return metadata;
}

export type StudioCapturePreviewResult = QuadCaptureResult & Partial<SequenceResult> & {
  layered?: boolean; layered_events?: CompanionStudioLayeredEvent[]; layered_events_truncated?: boolean;
};
export function showCapturePreview(result: StudioCapturePreviewResult, doc: Document = document) {
  const text = (key: keyof typeof CAPTURE_TEXT) => studioText(CAPTURE_TEXT[key]);
  const dialog = doc.createElement("dialog"); dialog.id = "studioCapturePreview"; dialog.className = "rsa-capture-preview";
  const header = doc.createElement("header"), title = doc.createElement("h2"), close = doc.createElement("button");
  const layered = result.layered === true;
  title.textContent = text(layered ? "layered_preview" : "preview"); close.textContent = "×"; close.type = "button"; close.setAttribute("aria-label", text("close"));
  const notice = doc.createElement("p"); notice.textContent = text("open_chat");
  const image = doc.createElement("img"), download = doc.createElement("a");
  const url = URL.createObjectURL(result.blob);
  const layeredView = (result.view ?? "front_side").replace(/_/g, "-");
  const downloadName = layered ? `studio-layered-${layeredView}${result.hideProps ? "-no-props" : ""}.png`
    : result.hideProps ? "studio-4-view-no-props.png" : "studio-4-view.png";
  image.src = url; image.alt = layered ? title.textContent : text("preview"); image.width = result.width; image.height = result.height;
  download.id = "studioCaptureDownload"; download.href = url; download.download = downloadName;
  download.textContent = text("download"); header.append(title, close); dialog.append(header, notice, image, download);
  if (layered) {
    const section = doc.createElement("section"); section.className = "rsa-capture-layered";
    const details = doc.createElement("details"); details.className = "rsa-capture-layered-details";
    const summary = doc.createElement("summary"); summary.textContent = text("layered_events");
    const jsonText = JSON.stringify(Array.isArray(result.layered_events) ? result.layered_events : [], null, 2);
    const pre = doc.createElement("pre"); pre.className = "rsa-capture-layered-json"; pre.textContent = jsonText;
    details.append(summary, pre);
    const copy = doc.createElement("button"); copy.type = "button"; copy.className = "rsa-capture-layered-copy";
    copy.dataset.captureAction = "copy-layered-json"; copy.textContent = text("layered_copy");
    copy.addEventListener("click", () => copyStudioText(jsonText));
    const actions = doc.createElement("div"); actions.className = "rsa-capture-layered-actions"; actions.append(copy);
    section.append(details, actions); dialog.append(section);
    if (result.layered_events_truncated === true) {
      const truncated = doc.createElement("p"); truncated.className = "rsa-capture-layered-truncated";
      truncated.dataset.captureTruncated = "true"; truncated.textContent = text("layered_truncated"); dialog.append(truncated);
    }
  }
  let disposed = false;
  const dispose = () => { if (!disposed) { disposed = true; URL.revokeObjectURL(url); dialog.remove(); } };
  close.addEventListener("click", () => dialog.close());
  dialog.addEventListener("close", dispose);
  dialog.addEventListener("cancel", () => { dialog.close(); });
  doc.body.append(dialog); dialog.showModal();
  return { dialog, dispose };
}
