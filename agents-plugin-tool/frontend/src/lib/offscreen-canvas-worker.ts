// Shared scaffolding for canvas renderers that move off the main thread into a
// blob: DedicatedWorker owning a transferred OffscreenCanvas.
//
// The worker bootstrap ships as text through the build's `worker-source:`
// import seam (see build.mjs), so starting it needs no network fetch and no
// Content-Security-Policy change: the text becomes a blob: URL and a classic
// Worker runs it. This module owns the parts every such renderer repeats:
//
//   - capability detection (`canTransferToOffscreen`),
//   - starting the worker from source text (`startBlobWorker`) and tearing it
//     down again (terminate plus blob: URL revoke, idempotent),
//   - handing a canvas over (`transferCanvas`), which never throws, and
//   - recovering a usable canvas once a transferred one is stranded
//     (`replaceWithFreshCanvas`): after `transferControlToOffscreen()` the
//     element can never return a main-thread context, so a fallback renderer
//     needs a fresh element in its place.
//
// Callers inject the host (normally `window`) so Node tests can pass the
// double from `offscreen-canvas-worker-testing.ts` instead of a browser.
//
// A caller must not call `getContext()` on a canvas it may still transfer:
// once a context exists, `transferControlToOffscreen()` throws.

/** The slice of a DedicatedWorker this helper and its callers use. */
export interface WorkerPort {
  postMessage(message: unknown, transfer?: Transferable[]): void;
  terminate(): void;
  onmessage: ((event: MessageEvent) => void) | null;
  onerror: ((event: ErrorEvent) => void) | null;
}

/** Globals a host must provide to start blob: workers (normally `window`). */
export interface WorkerHost {
  readonly URL: { createObjectURL(blob: Blob): string; revokeObjectURL(url: string): void };
  readonly Blob: new (parts: BlobPart[], options?: BlobPropertyBag) => Blob;
  readonly Worker?: new (url: string, options?: WorkerOptions) => WorkerPort;
  readonly OffscreenCanvas?: unknown;
}

/** A canvas element as far as transfer and replacement are concerned. */
export interface TransferableCanvas {
  transferControlToOffscreen?: () => OffscreenCanvas;
}

export interface BlobWorkerOptions<Out> {
  /** Worker name shown in DevTools (`new Worker(url, { name })`). */
  readonly name: string;
  /** Called for every message the worker posts while the handle is live. */
  readonly onMessage: (data: Out) => void;
  /**
   * Called once when the worker reports an uncaught error. The handle is
   * already disposed when this runs; the caller decides on a fallback.
   */
  readonly onError?: (reason: string) => void;
}

export interface BlobWorkerHandle<In> {
  readonly worker: WorkerPort;
  /** Posts to the worker; returns false (and drops the message) once disposed. */
  post(message: In, transfer?: Transferable[]): boolean;
  /** Terminates the worker and revokes its blob: URL. Idempotent. */
  dispose(): void;
  isDisposed(): boolean;
}

/**
 * True when `canvas` can be handed to a worker on `host`: the element exposes
 * `transferControlToOffscreen` and the host has both `OffscreenCanvas` and
 * `Worker`. It cannot detect a canvas that already has a context; for that,
 * `transferCanvas` returns null.
 */
export function canTransferToOffscreen(canvas: TransferableCanvas | null | undefined, host: WorkerHost | null | undefined): boolean {
  return !!canvas && typeof canvas.transferControlToOffscreen === "function" &&
    !!host && typeof host.OffscreenCanvas === "function" && typeof host.Worker === "function";
}

/**
 * Starts a classic Worker from bundled source text via a blob: URL. Returns
 * null when the host cannot create the Blob, the URL, or the Worker; nothing
 * is left allocated in that case.
 */
export function startBlobWorker<In, Out>(host: WorkerHost, source: string, options: BlobWorkerOptions<Out>): BlobWorkerHandle<In> | null {
  const WorkerCtor = host.Worker;
  if (typeof WorkerCtor !== "function") return null;
  let url = "";
  let worker: WorkerPort;
  try {
    url = host.URL.createObjectURL(new host.Blob([source], { type: "text/javascript" }));
    worker = new WorkerCtor(url, { type: "classic", name: options.name });
  } catch {
    if (url) host.URL.revokeObjectURL(url);
    return null;
  }
  let disposed = false;
  const dispose = (): void => {
    if (disposed) return;
    disposed = true;
    worker.onmessage = null;
    worker.onerror = null;
    worker.terminate();
    host.URL.revokeObjectURL(url);
  };
  worker.onmessage = event => {
    if (!disposed) options.onMessage(event.data as Out);
  };
  worker.onerror = event => {
    event.preventDefault?.();
    if (disposed) return;
    dispose();
    options.onError?.(event.message || "worker error");
  };
  return {
    worker,
    post(message, transfer) {
      if (disposed) return false;
      if (transfer && transfer.length > 0) worker.postMessage(message, transfer);
      else worker.postMessage(message);
      return true;
    },
    dispose,
    isDisposed: () => disposed,
  };
}

/**
 * Hands `canvas` to an OffscreenCanvas, or returns null when the element
 * cannot transfer (unsupported, already transferred, or it already has a
 * rendering context). Never throws.
 */
export function transferCanvas(canvas: TransferableCanvas): OffscreenCanvas | null {
  if (typeof canvas.transferControlToOffscreen !== "function") return null;
  try {
    return canvas.transferControlToOffscreen();
  } catch {
    return null;
  }
}

/**
 * Replaces `canvas` in the DOM with a fresh element of the same tag carrying
 * the same attributes (id, class, data-*, aria-*, width/height) and returns
 * it. Use it when a transferred canvas is stranded, for example after the
 * worker failed, so a main-thread fallback can call `getContext()`. A detached
 * canvas yields a detached replacement.
 */
export function replaceWithFreshCanvas(canvas: HTMLCanvasElement): HTMLCanvasElement {
  const fresh = canvas.ownerDocument.createElement("canvas");
  for (const attr of Array.from(canvas.attributes)) fresh.setAttribute(attr.name, attr.value);
  canvas.replaceWith(fresh);
  return fresh;
}
