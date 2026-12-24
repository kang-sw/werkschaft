import { TIMELINE_RANGE_MAX_SPLITS } from "./timeline-range.ts";
import { mountStudioBackdrop } from "./backdrop.ts";
import type { StudioBridge } from "./bridge.ts";
import { captureSequence } from "./sequence-capture.ts";
import type { SequenceRequest, SequenceEvaluator } from "./sequence-capture.ts";
import type { QuadCaptureResult } from "./quad-capture.ts";
import type { StudioCaptureMetadata } from "./studio-context-chip.ts";
import { studioText } from "./inspector.ts";
import { getStudioPopoverLayer } from "./popover.ts";
import { mountStudioMarkup } from "./markup-controller.ts";
import { captureLayeredReplay } from "./layered-replay-capture.ts";
import type { LayeredReplayResult } from "./layered-replay-capture.ts";
import type { SimSession } from "./sm-session.ts";
import type { StudioMixerDriver } from "./sm-stage-driver.ts";
import {
  CAPTURE_TEXT,
  LAYERED_CAPTURE_MAX_WAIT_MS,
  SMOKE_LAYERED_TIMES_SEC,
  copyStudioText,
  createCaptureCommandGuard,
  layeredFailureNote,
  postStudioInsertText,
  readCaptureTraceMode,
  showCapturePreview,
  studioChatAvailable,
  uploadStudioCapture,
  uploadStudioLayeredFailure,
  writeCaptureTraceMode,
  type StudioCaptureCommand,
  type StudioCaptureUploadResult,
  type StudioLayeredCaptureCommand,
  type StudioTraceMode,
} from "./capture-controller-core.ts";
export {
  CAPTURE_TEXT,
  LAYERED_CAPTURE_MAX_WAIT_MS,
  SMOKE_LAYERED_TIMES_SEC,
  STUDIO_CAPTURE_TRACE_STORAGE_KEY,
  copyStudioText,
  createCaptureCommandGuard,
  layeredFailureNote,
  postStudioInsertText,
  readCaptureTraceMode,
  showCapturePreview,
  studioChatAvailable,
  uploadStudioCapture,
  uploadStudioLayeredFailure,
  writeCaptureTraceMode,
} from "./capture-controller-core.ts";
export type {
  StudioCaptureCommand,
  StudioCapturePreviewResult,
  StudioCaptureUploadResult,
  StudioLayeredCaptureCommand,
  StudioLayeredFailureResult,
  StudioTraceMode,
} from "./capture-controller-core.ts";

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
