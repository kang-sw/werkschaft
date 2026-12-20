import { TIMELINE_RANGE_MAX_SPLITS } from "./timeline-range.ts";
import { paintBackdrop, resolveBackdrop } from "./backdrop.ts";
import { createCaptureTarget, readCaptureTile, captureQuad, captureFocus, captureCameras, saveCaptureState } from "./quad-capture.ts";
import type { CaptureStateRestore, QuadCaptureInputs, QuadCaptureOptions, QuadCaptureResult } from "./quad-capture.ts";
import { drawTraceTile, planTraceRun, traceTileLabel } from "./skeletal-trace-render.ts";

export type SequenceView = "quad" | "front_side" | "current" | "front" | "side" | "top";
export type CaptureOverlay = "none" | "skeletal_trace";
export type TraceBones = "key" | "full";
export interface SequenceRequest { frames?: number; startSec?: number; endSec?: number; timesSec?: number[]; view?: SequenceView;
  overlay?: CaptureOverlay; traceSteps?: number; traceBones?: TraceBones }
export interface SequenceTiming extends SequenceRequest { durationSec: number; loop?: boolean; loopEndSec?: number | null }
export interface SequenceResult extends QuadCaptureResult {
  mode: "single" | "sequence"; view: SequenceView; frameCount: number; frameTimesS: number[]; note?: string;
  /** Present only when the skeletal_trace overlay was actually rendered. */
  overlay?: "skeletal_trace";
}
export interface SequenceEvaluator {
  durationSec: number; loop?: boolean; loopEndSec?: number | null;
  evaluate(time: number): void;
  begin(): () => void;
}
/** Layered-replay-only awaitable sampling seam. `sample(t)` advances the
 * replay to exactly `t` (including zero/duplicate timestamps, which must
 * not advance replay time) and resolves once the pose, spawns, and clip /
 * sticker readiness for that tile are rendered. When present it replaces
 * evaluator seeking while reusing the same framing/tile/restore pipeline;
 * the synchronous evaluator path is otherwise unchanged. `signal`, when
 * supplied, bounds the whole replay capture: it is checked before and
 * after every sample (so no tile renders after an abort) and races the
 * final PNG encode. The renderer's capture state is restored in
 * `finally` before this promise settles in every outcome, so a caller
 * that awaits the promise (rather than racing it) can safely resume
 * live rendering only after restoration has happened. */
export interface SequenceReplay {
  durationSec: number;
  sample(t: number): Promise<void>;
  signal?: AbortSignal;
}
export function computeSequenceLayout(view: SequenceView, frameCount: number, maxFrames?: number) {
  const cap = view === "quad" ? 4 : view === "front_side" ? Math.min(TIMELINE_RANGE_MAX_SPLITS, Math.max(6, maxFrames ?? 6)) : 12;
  if (!Number.isInteger(frameCount) || frameCount < 1 || frameCount > cap) throw new Error("Invalid sequence frame count");
  if (frameCount === 1) return { width: 1024, height: view === "quad" ? 1024 : 528, cols: 1, rows: 1, blockWidth: 1024, blockHeight: 480, tileWidth: view === "front_side" || view === "quad" ? 512 : 1024 };
  const cols = view === "quad" ? 2 : view === "front_side" ? (frameCount <= 3 ? 1 : frameCount <= 6 ? 2 : 3) : frameCount <= 4 ? 2 : frameCount <= 6 ? 3 : 4;
  const rows = Math.ceil(frameCount / cols), blockWidth = view === "quad" || view === "front_side" ? 1024 : 512;
  const blockHeight = view === "quad" ? 960 : 480;
  return { width: cols * blockWidth, height: 48 + rows * blockHeight, cols, rows, blockWidth, blockHeight, tileWidth: 512 };
}
export function resolveSequenceTimes(options: SequenceTiming) {
  const D = Math.max(0, options.durationSec), E = Math.min(D, options.loopEndSec ?? D);
  const pre = Math.max(0, E - .001);
  let clamped = false, adjusted = false;
  const clamp = (t: number) => { const value = Math.max(0, Math.min(D, t)); if (value !== t) clamped = true; return value; };
  const wrap = (t: number) => { if (options.loop && t >= E) { adjusted = true; return pre; } return t; };
  let times: number[];
  if (options.timesSec) times = options.timesSec.map(t => wrap(clamp(t)));
  else {
    let lo = clamp(options.startSec ?? 0), hi = Math.max(lo, clamp(options.endSec ?? D));
    if (options.loop) {
      if (lo > pre || hi > pre) adjusted = true;
      lo = Math.min(lo, pre); hi = Math.min(hi, pre);
    }
    const count = options.frames ?? 1;
    times = Array.from({ length: count }, (_, i) => lo + (hi - lo) * (count === 1 ? 0 : i / (count - 1)));
  }
  return { times, frameTimesS: times.map(t => Math.round(t * 1000) / 1000),
    note: [clamped ? "timestamps clamped to clip duration" : "", adjusted ? "loop-end samples adjusted to pre-wrap pose" : ""].filter(Boolean).join("; ") || undefined };
}
export async function captureSequence(input: QuadCaptureInputs, options: QuadCaptureOptions & SequenceRequest & { packId?: string; evaluator?: SequenceEvaluator; replay?: SequenceReplay; maxFrames?: number; signal?: AbortSignal }): Promise<SequenceResult> {
  const requested = options.frames ?? options.timesSec?.length ?? 1;
  const view = options.view ?? (requested > 1 ? "front_side" : "quad");
  const count = requested > 1 && (options.evaluator || options.replay) ? requested : 1;
  const { renderer, scene } = input;
  // Set once saveCaptureState runs; until then evaluation has no enrolled
  // inventory to reconcile against (the quad path enrolls after sampling).
  let reconcileProps: (() => void) | undefined;
  const evaluate = (t: number) => {
    options.evaluator!.evaluate(t); input.model.updateMatrixWorld(true); scene.updateMatrixWorld(true);
    // Evaluators may create props lazily (coffee) and update clip-owned
    // prop/helper visibility while applying a pose: enroll newly
    // discovered objects at their discovered visibility, then re-hide.
    if (reconcileProps) reconcileProps();
    // No enrolled inventory yet: only re-hide helpers here. Hiding props
    // before enrollment would record the capture-hidden state instead of
    // the discovered one; the sequence reconcile above and the quad
    // post-sample reconcile own prop hiding + restoration.
    else for (const object of input.helpers) object.visible = false;
  };
  // Replay sampling is awaitable: unbind any capture render target before
  // yielding so the shared live rAF can never render into it while the
  // replay worker/readiness awaits are pending, then apply the same
  // matrix/prop reconciliation the synchronous evaluator uses. Called for
  // every tile including duplicates; the replay itself owns zero-advance
  // semantics for repeated timestamps.
  const replaySignal = options.replay?.signal ?? options.signal;
  const throwIfReplayAborted = () => {
    if (replaySignal?.aborted) { const e = new Error("layered replay aborted"); e.name = "AbortError"; throw e; }
  };
  const evaluateReplay = async (t: number) => {
    throwIfReplayAborted();
    renderer.setRenderTarget(null);
    await options.replay!.sample(t);
    // An abort that landed while the sample awaited must not render:
    // the caller's await of this promise rejects only after the
    // restore in `finally` below has run.
    throwIfReplayAborted();
    input.model.updateMatrixWorld(true); scene.updateMatrixWorld(true);
    if (reconcileProps) reconcileProps();
    else for (const object of input.helpers) object.visible = false;
  };
  const traced = !options.replay && options.overlay === "skeletal_trace" ? planTraceRun(input, options, evaluate) : undefined;
  const trace = typeof traced === "object" ? traced : undefined;
  const timing = trace ? { times: trace.plan.intervals.map(i => i.end), frameTimesS: trace.plan.frameTimesS, note: trace.plan.note }
    : count > 1 ? resolveSequenceTimes(options.evaluator ? { ...options, ...options.evaluator } : { ...options, durationSec: options.replay!.durationSec })
    : options.replay ? resolveSequenceTimes({ ...options, durationSec: options.replay.durationSec })
    : { times: [options.playheadS ?? 0], frameTimesS: [Math.round((options.playheadS ?? 0) * 1000) / 1000], note: undefined };
  const metadata = { mode: count > 1 ? "sequence" as const : "single" as const, view, frameCount: count, frameTimesS: timing.frameTimesS,
    note: [requested > 1 && !options.evaluator && !options.replay ? "no evaluable clip selected; captured the current pose" : timing.note,
      typeof traced === "string" ? traced : undefined].filter(Boolean).join("; ") || undefined,
    ...(trace ? { overlay: "skeletal_trace" as const } : {}) };
  if (count === 1 && view === "quad" && !options.replay) return { ...await captureQuad(input, options, trace), ...metadata };
  const layout = computeSequenceLayout(view, count, options.maxFrames), tile = layout.tileWidth, height = 456;
  const doc = options.document ?? document;
  const canvas = doc.createElement("canvas"); canvas.width = layout.width; canvas.height = layout.height;
  const scratch = doc.createElement("canvas"); scratch.width = tile; scratch.height = height;
  const ctx = canvas.getContext("2d"), pixelCtx = scratch.getContext("2d");
  if (!ctx || !pixelCtx) throw new Error("2D capture canvas unavailable");
  let restoreWorkspace: (() => void) | undefined, restoreRenderer: CaptureStateRestore | undefined;
  let target: InstanceType<QuadCaptureInputs["THREE"]["WebGLRenderTarget"]> | undefined;
  let focusSource: QuadCaptureResult["focusSource"] = "fallback";
  try {
    // A trace always seeks (even single-frame), so it always runs inside begin()/restore.
    // Replay always samples its first tile before framing (captureFocus /
    // captureCameras below), even for a single tile.
    const seeks = count > 1 || !!trace || !!options.replay;
    if (seeks && options.evaluator) restoreWorkspace = options.evaluator.begin();
    restoreRenderer = saveCaptureState(input, !!options.hideProps);
    reconcileProps = () => restoreRenderer!.reconcileProps();
    if (options.replay) await evaluateReplay(timing.times[0]!);
    else if (seeks) evaluate(timing.times[0]!);
    const focus = input.quadCameras ? null : captureFocus(input); focusSource = focus?.source ?? "fallback";
    const cameras = captureCameras(input, focus, tile, height);
    const angles = view === "quad" ? [0, 1, 2, 3] : view === "front_side" ? [1, 2] : [view === "front" ? 1 : view === "side" ? 2 : view === "top" ? 3 : 0];
    target = createCaptureTarget(input, tile, height);
    const pixels = new Uint8Array(tile * height * 4), image = pixelCtx.createImageData(tile, height);
    const background = options.background ?? resolveBackdrop("dark");
    paintBackdrop(ctx, canvas.width, canvas.height, background);
    ctx.fillStyle = background.ink; ctx.font = "600 18px system-ui";
    ctx.fillText([options.packId, options.clipKey, view, count + " frames", ...(trace ? ["skeletal_trace", trace.steps + " steps"] : []),
      "hide_props=" + !!options.hideProps].filter(Boolean).join(" · "), 16, 29, canvas.width - 32);
    renderer.autoClear = true; renderer.setScissorTest(false);
    for (let frame = 0; frame < count; frame++) {
      // Sub-steps end at the tile's t_k, so the ghost render below shows the evaluated end pose.
      const samples = trace?.sample(frame);
      if (trace) reconcileProps?.();
      if (!trace && frame > 0) {
        if (options.replay) await evaluateReplay(timing.times[frame]!);
        else evaluate(timing.times[frame]!);
      }
      const bx = frame % layout.cols * layout.blockWidth, by = 48 + Math.floor(frame / layout.cols) * layout.blockHeight;
      for (const [angle, index] of angles.entries()) {
        target.viewport.set(0, 0, tile, height); renderer.setRenderTarget(target);
        renderer.setClearColor(0, 0); renderer.clear();
        if (index === 0 && !input.quadCameras) {
          const aspect = input.camera.aspect ?? tile / height;
          const w = Math.min(tile, height * aspect), h = Math.min(height, tile / aspect);
          target.viewport.set((tile - w) / 2, (height - h) / 2, w, h); renderer.setRenderTarget(target);
        }
        renderer.render(scene, cameras[index]!);
        readCaptureTile(renderer, target, tile, height, pixels, image, pixelCtx);
        const x = bx + (view === "quad" ? angle % 2 : angle) * tile;
        const y = by + (view === "quad" ? Math.floor(angle / 2) * 480 : 0);
        ctx.fillStyle = background.ink; ctx.font = "500 14px system-ui";
        ctx.fillText(samples ? traceTileLabel(frame, samples.interval, options.labels[index]!)
          : "#" + String(frame + 1).padStart(2, "0") + " t=" + timing.frameTimesS[frame]!.toFixed(2) + "s · " + options.labels[index], x + 12, y + 17);
        if (samples) drawTraceTile(ctx, { image: scratch, x, y: y + 24, width: tile, height, index, aspect: input.quadCameras ? tile / height : input.camera.aspect, camera: cameras[index]!, light: background.ink === "#1b1d22", samples });
        else ctx.drawImage(scratch, x, y + 24);
      }
    }
  } finally {
    try { target?.dispose(); } finally {
      try { restoreRenderer?.(); } finally { restoreWorkspace?.(); }
    }
  }
  // The renderer state is already restored by the `finally` above;
  // bound only the encode wait itself against the replay signal.
  throwIfReplayAborted();
  const blob = await new Promise<Blob>((resolve, reject) => {
    let settled = false;
    const finish = (fn: () => void) => {
      if (settled) return;
      settled = true;
      try { replaySignal?.removeEventListener?.("abort", onAbort); } catch { /* fake signals */ }
      fn();
    };
    const onAbort = () => finish(() => { const e = new Error("layered replay aborted"); e.name = "AbortError"; reject(e); });
    if (replaySignal?.aborted) { onAbort(); return; }
    try { replaySignal?.addEventListener?.("abort", onAbort, { once: true }); } catch { /* flag-only signal */ }
    try {
      canvas.toBlob(value => finish(() => value ? resolve(value) : reject(new Error("PNG encoding failed"))), "image/png");
    } catch (e) { finish(() => reject(e)); }
  });
  return { blob, width: canvas.width, height: canvas.height, hideProps: !!options.hideProps, focusSource, ...metadata };
}
