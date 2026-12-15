// Scenery DedicatedWorker entry. Bundled as a classic IIFE string through the
// build's `worker-source:` import (see scenery-mount.ts) and started from a
// blob: URL, so it needs no route and no CSP change. All logic lives in
// scenery-worker-runtime.ts; this file only binds the worker global.
import { createSceneryWorkerRuntime } from './scenery-worker-runtime.ts';
import type { SceneryWorkerFrames } from './scenery-worker-runtime.ts';
import type { SceneryWorkerCommand, SceneryWorkerReply } from './worker-protocol.ts';

interface WorkerGlobal {
  postMessage(message: SceneryWorkerReply): void;
  addEventListener(type: 'message', fn: (event: MessageEvent<SceneryWorkerCommand>) => void): void;
  close(): void;
  setTimeout(callback: () => void, delay: number): number;
  clearTimeout(id: number): void;
  performance: { now(): number };
}

// The worker's own animation-frame loop: the designated off-main-thread render
// adapter. It never runs on the page's main thread.
function sceneryWorkerFrames(): SceneryWorkerFrames | null {
  if (typeof requestAnimationFrame !== 'function' || typeof cancelAnimationFrame !== 'function') return null;
  return {
    request: callback => requestAnimationFrame(callback),
    cancel: id => cancelAnimationFrame(id),
  };
}

const scope = globalThis as unknown as WorkerGlobal;
const runtime = createSceneryWorkerRuntime({
  post: reply => scope.postMessage(reply),
  close: () => scope.close(),
  frames: sceneryWorkerFrames(),
  setTimeout: (callback, delay) => scope.setTimeout(callback, delay),
  clearTimeout: id => scope.clearTimeout(id),
  now: () => scope.performance.now(),
});
scope.addEventListener('message', event => runtime.receive(event.data));
