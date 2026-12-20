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
import { captureLayeredReplay } from "./layered-replay-capture.ts";
import type { LayeredReplayInputEvent, LayeredReplayResult } from "./layered-replay-capture.ts";
import type { CompanionStudioLayeredEvent } from "./layered-replay-events.ts";
import type { SimSession } from "./sm-session.ts";
import type { StudioMixerDriver } from "./sm-stage-driver.ts";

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

/** Timeline range capture: `splits` equal sub-intervals of [startSec, endSec] traced as one
 * front_side skeletal_trace contact sheet; `mention` is the composer citation staged with it. */
export interface StudioRangeCaptureRequest { startSec: number; endSec: number; splits: number; mention: string }
/** staged: uploaded, attach-ref then studio-insert-text posted to #studioChat.
 * preview: chat unavailable or upload failed; preview dialog shown and mention copied to the clipboard.
 * failed: capture threw (reported through the controller's error callback).
 * cancelled: pack/reply changed mid-capture; nothing staged or shown. */
export type StudioRangeCaptureOutcome = "staged" | "preview" | "failed" | "cancelled";

interface StudioCaptureDeadline { signal: AbortSignal; expired(): boolean; check(): void; await<T>(promise: Promise<T>): Promise<T>; dispose(): void }
function layeredDeadlineError(): Error { const error = new Error("layered replay deadline exceeded"); error.name = "AbortError"; return error; }
function createStudioCaptureDeadline(deadlineMs: number, now: () => number): StudioCaptureDeadline {
  const controller = new AbortController();
  const remaining = () => deadlineMs - now();
  const timer = setTimeout(() => controller.abort(), Math.max(0, Math.min(LAYERED_CAPTURE_MAX_WAIT_MS, remaining())));
  const expired = () => controller.signal.aborted || remaining() <= 0;
  return {
    signal: controller.signal, expired,
    check() { if (expired()) throw layeredDeadlineError(); },
    await<T>(promise: Promise<T>) {
      if (expired()) { promise.catch(() => {}); return Promise.reject(layeredDeadlineError()); }
      return new Promise<T>((resolve, reject) => {
        let settled = false;
        const finish = (fn: () => void) => { if (settled) return; settled = true; controller.signal.removeEventListener("abort", onAbort); fn(); };
        const onAbort = () => finish(() => reject(layeredDeadlineError()));
        controller.signal.addEventListener("abort", onAbort, { once: true });
        promise.then(value => finish(() => resolve(value)), error => finish(() => reject(error)));
      });
    },
    dispose() { clearTimeout(timer); controller.abort(); },
  };
}

export interface StudioLayeredCaptureDeps {
  session: SimSession;
  mixerDriver: StudioMixerDriver;
  capture?: typeof captureLayeredReplay;
  now?: () => number;
}

/** Shared manual/SSE transport. Capture and attachment staging never dispatch a chat turn. */
export function mountStudioCapture(S: StudioBridge, options: {
  replyId(): string;
  prepare(): Promise<void>;
  evaluator?(): SequenceEvaluator | undefined;
  captured(metadata: StudioCaptureMetadata): void;
  error(error: unknown): void;
  layered?: StudioLayeredCaptureDeps;
}, doc: Document = document) {
  const backdrop = mountStudioBackdrop(doc);
  const guard = createCaptureCommandGuard();
  const now = options.layered?.now ?? (() => Date.now());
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
    const disabled = markupActive || pending > 0;
    for (const button of [main, markupButton, caret, doc.getElementById("btnStudioBackdrop"), doc.getElementById("btnQuadCaptureWithProps"), doc.getElementById("btnQuadCaptureNoProps"), ...traceButtons]) {
      if (button) (button as HTMLButtonElement).disabled = disabled;
    }
    const layeredButtons = typeof doc.querySelectorAll === "function" ? Array.from(doc.querySelectorAll<HTMLButtonElement>('[data-sim-action="layered-capture"]')) : [];
    for (const button of layeredButtons) button.disabled = disabled || button.dataset.baseDisabled === "true";
  };
  const serial = <T>(run: () => Promise<T>): Promise<T> => {
    pending++; syncButtons();
    const task = work.then(run, run);
    work = task.then(() => {}, () => {});
    return task.finally(() => { pending--; syncButtons(); });
  };
  const captureLabels = () => [CAPTURE_TEXT.current, CAPTURE_TEXT.front, CAPTURE_TEXT.side, CAPTURE_TEXT.top, CAPTURE_TEXT.no_props].map(key => studioText(key)) as [string, string, string, string, string];
  const stageAttachment = async (result: StudioCaptureUploadResult, packId: string, replyId: string, valid: () => boolean, captureId?: string, inserted?: (frame: HTMLIFrameElement) => void, init?: { layered?: boolean; deadline?: StudioCaptureDeadline }) => {
    const metadata = await uploadStudioCapture(result, packId, replyId, captureId, init?.deadline ? { signal: init.deadline.signal } : {});
    if (init?.deadline?.expired()) throw layeredDeadlineError();
    if (init?.layered && metadata.layered !== true) throw new Error(studioText(CAPTURE_TEXT.layered_unacknowledged));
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
  const runLayered = async (command: StudioLayeredCaptureCommand, packId: string, replyId: string, valid: () => boolean, manual: boolean) => {
    const support = options.layered;
    if (!support) { if (valid()) options.error(new Error(studioText(CAPTURE_TEXT.layered_unavailable))); return; }
    const deadline = createStudioCaptureDeadline(command.deadlineMs, now);
    const capture = support.capture ?? captureLayeredReplay;
    try {
      let result: LayeredReplayResult;
      try {
        deadline.check();
        await deadline.await(options.prepare());
        if (!valid()) return;
        deadline.check();
        // Forward the complete stage snapshot, including live quad cameras.
        const input = S.stage?.getCaptureInputs?.();
        if (!input) throw new Error(studioText(CAPTURE_TEXT.unavailable));
        result = await capture(S, support.session, support.mixerDriver, input, {
          packId, hideProps: command.hideProps, document: doc, background: backdrop.get(),
          clipKey: S.getSelectedItem()?.clip?.key, playheadS: S.state.playTime, labels: captureLabels(),
          view: command.view ?? "front_side", timesSec: command.timesSec ?? [...SMOKE_LAYERED_TIMES_SEC],
          layered: true,
          ...(command.layeredEvents !== undefined ? { layered_events: command.layeredEvents } : {}),
          ...(command.layeredPreset ? { layered_preset: command.layeredPreset } : {}),
          ...(command.layeredDurationSec !== undefined ? { layered_duration_sec: command.layeredDurationSec } : {}),
        }, { signal: deadline.signal, deadlineMs: command.deadlineMs, now });
        if (!valid()) return;
        deadline.check();
      } catch (error) {
        const finalError = deadline.expired() ? layeredDeadlineError() : error;
        if (command.captureId && valid() && !deadline.expired()) {
          try { await deadline.await(uploadStudioLayeredFailure(packId, replyId, command.captureId, layeredFailureNote(finalError), { signal: deadline.signal })); }
          catch { /* daemon already has an outcome or the waiter expired; keep the original error */ }
        }
        if (valid()) options.error(finalError);
        return;
      }
      if (!manual || studioChatAvailable(doc, replyId)) {
        try {
          const staged = await deadline.await(stageAttachment(result, packId, replyId, valid, command.captureId || undefined, undefined, { layered: true, deadline }));
          if (!valid() || !manual || staged) return;
        } catch (error) {
          const finalError = deadline.expired() ? layeredDeadlineError() : error;
          if (!manual) {
            // A different connected tab may have claimed this broadcast first.
            if (!deadline.expired() && error && typeof error === "object" && "status" in error && error.status === 409) return;
            if (valid()) options.error(finalError);
            return;
          }
          if (valid()) options.error(finalError);
        }
      }
      if (manual && valid() && !deadline.expired()) showCapturePreview(result, doc);
    } finally { deadline.dispose(); }
  };
  const enqueue = (command?: StudioCaptureCommand) => {
    const packId = S.state.packInfo?.id, replyId = options.replyId();
    const manual = !command?.captureId;
    const hideProps = command?.hideProps ?? false;
    const valid = () => S.state.packInfo?.id === packId && options.replyId() === replyId;
    const run = async () => {
      if (!packId || !valid()) return;
      if (command?.layered) { await runLayered(command as StudioLayeredCaptureCommand, packId, replyId, valid, manual); return; }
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
  const layered = () => {
    if (!options.layered) { options.error(new Error(studioText(CAPTURE_TEXT.layered_unavailable))); return Promise.resolve(); }
    hideMenu();
    if (markupActive) return Promise.resolve();
    const command: StudioLayeredCaptureCommand = { captureId: "", hideProps: false, view: "front_side",
      timesSec: [...SMOKE_LAYERED_TIMES_SEC], layered: true, layeredPreset: "smoke", deadlineMs: now() + LAYERED_CAPTURE_MAX_WAIT_MS };
    return enqueue(command);
  };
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
        const command = guard((event as MessageEvent<string>).data, now());
        if (command) void enqueue(command);
      });
    },
    manual,
    layered,
    busy,
    range,
    traceMode: () => traceMode,
    markup,
  };
}
