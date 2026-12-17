// Shared Blob-worker and OffscreenCanvas helpers for main-thread renderers that
// move their frame loop into a DedicatedWorker.
//
// The worker script ships inside the importing bundle as text (build.mjs
// `worker-source:` imports) and starts from a blob: URL as a classic Worker, so
// no extra HTTP route or CSP source is involved. The blob: URL stays alive for
// the worker's whole lifetime and is revoked only by terminate().
//
// Self-contained on purpose: no renderer imports, so any surface can adopt it.

/** Window-like globals the helpers read; a real Window satisfies it. */
export interface OffscreenWorkerHost {
  Worker?: { new (url: string, options?: WorkerOptions): Worker };
  Blob?: { new (parts: BlobPart[], options?: BlobPropertyBag): Blob };
  URL?: { createObjectURL?(blob: Blob): string; revokeObjectURL?(url: string): void };
  OffscreenCanvas?: unknown;
  HTMLCanvasElement?: { prototype?: { transferControlToOffscreen?: unknown } };
}

export interface BlobWorkerHandle {
  readonly worker: Worker;
  /** The blob: URL the worker started from; revoked by terminate(). */
  readonly url: string;
  /** True once terminate() ran. */
  readonly terminated: boolean;
  /** Stops the worker and revokes its blob: URL. Idempotent. */
  terminate(): void;
}

/** Starts a classic Worker from `source`; null when any step throws. */
export function startBlobWorker(win: OffscreenWorkerHost | Window, source: string, name: string): BlobWorkerHandle | null {
  const host = win as OffscreenWorkerHost;
  let url = "";
  try {
    const WorkerCtor = host.Worker, BlobCtor = host.Blob, urls = host.URL;
    if (typeof WorkerCtor !== "function" || typeof BlobCtor !== "function" || typeof urls?.createObjectURL !== "function") return null;
    url = urls.createObjectURL(new BlobCtor([source], { type: "text/javascript" }));
    const worker = new WorkerCtor(url, { type: "classic", name });
    const blobUrl = url;
    let terminated = false;
    return {
      worker,
      url: blobUrl,
      get terminated() { return terminated; },
      terminate() {
        if (terminated) return;
        terminated = true;
        try { worker.terminate(); } finally { revoke(host, blobUrl); }
      },
    };
  } catch {
    // The worker never started, so nothing else can still be loading the URL.
    if (url) revoke(host, url);
    return null;
  }
}

function revoke(host: OffscreenWorkerHost, url: string): void {
  try { host.URL?.revokeObjectURL?.(url); } catch { /* A torn-down window can refuse revocation. */ }
}

/** True when `win` can start a Blob worker and hand it a canvas. */
export function supportsOffscreenTransfer(win: OffscreenWorkerHost | Window | null | undefined): boolean {
  try {
    const host = win as OffscreenWorkerHost | null | undefined;
    return !!host && typeof host.Worker === "function" && typeof host.Blob === "function" &&
      typeof host.URL?.createObjectURL === "function" && typeof host.OffscreenCanvas === "function" &&
      typeof host.HTMLCanvasElement?.prototype?.transferControlToOffscreen === "function";
  } catch {
    return false; // cross-origin or torn-down window access throws
  }
}

/** Transfers control of `canvas` to an OffscreenCanvas; null (canvas untouched) when the transfer throws. */
export function transferCanvas(canvas: HTMLCanvasElement): OffscreenCanvas | null {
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
