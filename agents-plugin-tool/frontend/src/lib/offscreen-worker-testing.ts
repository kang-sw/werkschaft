// Node test double for offscreen-worker.ts: an OffscreenWorkerHost whose Worker,
// Blob, URL and OffscreenCanvas are in-memory fakes that record every call.
// Tests drive the worker side with `emit` / `fail` and inspect what the main
// thread posted, which URLs were created and revoked, and whether the worker
// was terminated. Not used at runtime.

import type { OffscreenWorkerHost } from "./offscreen-worker.ts";

export interface FakeWorker {
  postMessage(message: unknown, transfer?: Transferable[]): void;
  terminate(): void;
  onmessage: ((event: MessageEvent) => void) | null;
  onerror: ((event: ErrorEvent) => void) | null;
  readonly url: string;
  readonly options: WorkerOptions | undefined;
  /** Every postMessage as [message, transfer list]. */
  readonly posted: Array<{ message: unknown; transfer: Transferable[] }>;
  terminated: boolean;
  terminateCalls: number;
  /** Delivers `data` to the main thread as if the worker posted it. */
  emit(data: unknown): void;
  /** Raises an uncaught worker error with `message`. */
  fail(message: string): void;
}

export interface FakeOffscreenCanvas {
  readonly fake: "offscreen";
  width: number;
  height: number;
}

export interface FakeCanvas {
  width: number;
  height: number;
  transferred: boolean;
  /** Set to simulate a canvas whose context was already taken. */
  hasContext: boolean;
  transferControlToOffscreen(): OffscreenCanvas;
}

export interface FakeWorkerHostOptions {
  /** Omit Worker from the host (unsupported environment). */
  readonly noWorker?: boolean;
  /** Omit OffscreenCanvas from the host (unsupported environment). */
  readonly noOffscreen?: boolean;
  /** Make the Worker constructor throw (e.g. CSP refusal). */
  readonly workerThrows?: boolean;
  /** Reject a transfer list after the sender has already transferred its canvas. */
  readonly transferPostThrows?: boolean;
  readonly terminateThrows?: boolean;
}

export interface FakeWorkerHost extends OffscreenWorkerHost {
  readonly workers: FakeWorker[];
  readonly created: string[];
  readonly revoked: string[];
  readonly blobs: Array<{ parts: BlobPart[]; type: string | undefined }>;
  /** The most recently started worker; throws when none was started. */
  lastWorker(): FakeWorker;
}

export function createFakeWorkerHost(options: FakeWorkerHostOptions = {}): FakeWorkerHost {
  const workers: FakeWorker[] = [];
  const created: string[] = [];
  const revoked: string[] = [];
  const blobs: Array<{ parts: BlobPart[]; type: string | undefined }> = [];
  let seq = 0;

  class FakeBlob {
    constructor(parts: BlobPart[], opts?: BlobPropertyBag) {
      blobs.push({ parts, type: opts?.type });
    }
  }

  class Worker implements FakeWorker {
    readonly url: string;
    readonly options: WorkerOptions | undefined;
    readonly posted: Array<{ message: unknown; transfer: Transferable[] }> = [];
    terminated = false;
    terminateCalls = 0;
    onmessage: ((event: MessageEvent) => void) | null = null;
    onerror: ((event: ErrorEvent) => void) | null = null;
    constructor(url: string, opts?: WorkerOptions) {
      if (options.workerThrows) throw new Error("worker refused");
      this.url = url;
      this.options = opts;
      workers.push(this);
    }
    postMessage(message: unknown, transfer?: Transferable[]): void {
      if (options.transferPostThrows && transfer?.length) {
        throw new DOMException("Transfer list rejected", "DataCloneError");
      }
      this.posted.push({ message, transfer: transfer ?? [] });
    }
    terminate(): void {
      this.terminateCalls++;
      this.terminated = true;
      if (options.terminateThrows) throw new Error("terminate failed");
    }
    emit(data: unknown): void {
      this.onmessage?.({ data } as MessageEvent);
    }
    fail(message: string): void {
      this.onerror?.({ message, preventDefault() {} } as ErrorEvent);
    }
  }

  class OffscreenCanvasFake {}

  return {
    URL: {
      createObjectURL(): string {
        const url = `blob:fake/${++seq}`;
        created.push(url);
        return url;
      },
      revokeObjectURL(url: string): void {
        revoked.push(url);
      },
    },
    Blob: FakeBlob as unknown as OffscreenWorkerHost["Blob"],
    Worker: options.noWorker ? undefined : Worker as unknown as OffscreenWorkerHost["Worker"],
    HTMLCanvasElement: { prototype: { transferControlToOffscreen() {} } },
    OffscreenCanvas: options.noOffscreen ? undefined : OffscreenCanvasFake,
    workers,
    created,
    revoked,
    blobs,
    lastWorker() {
      const w = workers[workers.length - 1];
      if (!w) throw new Error("no worker started");
      return w;
    },
  };
}

/** A canvas stand-in whose transferControlToOffscreen follows browser rules. */
export function createFakeCanvas(width = 300, height = 150): FakeCanvas {
  return {
    width,
    height,
    transferred: false,
    hasContext: false,
    transferControlToOffscreen(): OffscreenCanvas {
      if (this.transferred || this.hasContext) throw new Error("InvalidStateError");
      this.transferred = true;
      const off: FakeOffscreenCanvas = { fake: "offscreen", width: this.width, height: this.height };
      return off as unknown as OffscreenCanvas;
    },
  };
}
