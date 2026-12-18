import type { SceneryInitStage } from './types.ts';

export interface ParallelCompile {
  COMPLETION_STATUS_KHR: number;
}
export interface InitTasks {
  /** Close suspended builders synchronously before the owning context is released. */
  signal?: AbortSignal;
  parallelCompile?: ParallelCompile | null;
  yieldTask?: () => Promise<void>;
  cancelled?: () => boolean;
  // Return null while runnable, or an event-driven promise while paused.
  waitUntilResumed?: () => Promise<void> | null;
  onStage?: (stage: SceneryInitStage) => void;
}
export class InitCancelled extends Error {
  constructor() { super('Scenery initialization cancelled'); }
}

// A task boundary lets input and paint run; a resolved promise only yields to microtasks.
export function yieldInitTask(): Promise<void> {
  return new Promise(resolve => {
    if (typeof MessageChannel === 'undefined') { setTimeout(resolve, 0); return; }
    const channel = new MessageChannel();
    channel.port1.onmessage = () => {
      channel.port1.close(); channel.port2.close(); resolve();
    };
    channel.port2.postMessage(null);
  });
}

function recordStage<T>(tasks: InitTasks, start: number, result: IteratorResult<string, T>) {
  tasks.onStage?.({ name: result.done ? 'initialization finalize' : result.value, ms: performance.now() - start });
}
export function runInitSync<T>(steps: Generator<string, T, void>, tasks: InitTasks = {}): T {
  try {
    for (;;) {
      if (tasks.cancelled?.()) throw new InitCancelled();
      const start = performance.now();
      const result = steps.next();
      recordStage(tasks, start, result);
      if (result.done) return result.value;
    }
  } finally { steps.return(undefined as T); }
}
export async function runInitAsync<T>(steps: Generator<string, T, void>, tasks: InitTasks = {}): Promise<T> {
  const { signal } = tasks;
  let advancing = false, closed = false;
  let wake: (() => void) | undefined;
  function close() {
    if (closed) return;
    closed = true;
    steps.return(undefined as T);
  }
  // Dispose GL allocations before the aborting host releases the context.
  // A suspended task or visibility waiter may never settle on its own.
  function abort() {
    // A builder can abort itself. Only a suspended generator accepts return().
    if (advancing) return;
    try { close(); } finally { wake?.(); }
  }
  function wait(pending: Promise<void>) {
    if (!signal) return pending;
    return new Promise<void>((resolve, reject) => {
      wake = resolve;
      pending.then(resolve, reject);
      if (signal.aborted) resolve();
    });
  }
  signal?.addEventListener('abort', abort, { once: true });
  try {
    for (;;) {
      if (signal?.aborted) throw new InitCancelled();
      await wait((tasks.yieldTask ?? yieldInitTask)());
      if (signal?.aborted || tasks.cancelled?.()) throw new InitCancelled();
      const resumed = tasks.waitUntilResumed?.();
      if (resumed) {
        await wait(resumed);
        if (signal?.aborted || tasks.cancelled?.()) throw new InitCancelled();
        // Resume through a fresh task, then recheck a possible quick suspension.
        continue;
      }
      if (signal?.aborted) throw new InitCancelled();
      const start = performance.now();
      advancing = true;
      const result = steps.next();
      advancing = false;
      if (!result.done && signal?.aborted) throw new InitCancelled();
      recordStage(tasks, start, result);
      if (result.done) return result.value;
    }
  } finally {
    signal?.removeEventListener('abort', abort);
    close();
  }
}

// Element bindings belong to their VAO, but ARRAY_BUFFER is context-wide.
export function withInitGeometry<T>(gl: WebGL2RenderingContext, staged: boolean, build: () => T): T {
  if (!staged) return build();
  const vao = gl.getParameter(gl.VERTEX_ARRAY_BINDING);
  const buffer = gl.getParameter(gl.ARRAY_BUFFER_BINDING);
  try {
    return build();
  } finally {
    if (!gl.isContextLost()) {
      gl.bindVertexArray(vao);
      gl.bindBuffer(gl.ARRAY_BUFFER, buffer);
    }
  }
}

// Builders can fail inside a mesh helper, before it returns its buffers.
// Track allocations during initialization so that boundary also cleans up.
export function trackInitResources(context: WebGL2RenderingContext) {
  const deletes = new Map<object, () => void>();
  const pairs: Record<string, string> = {
    createBuffer: 'deleteBuffer', createVertexArray: 'deleteVertexArray',
    createTexture: 'deleteTexture', createFramebuffer: 'deleteFramebuffer',
    createProgram: 'deleteProgram', createShader: 'deleteShader',
  };
  const methods = new Map<PropertyKey, unknown>();
  const gl = new Proxy(context, {
    get(target, key) {
      const value = Reflect.get(target, key, target);
      if (typeof value !== 'function') return value;
      if (!methods.has(key)) methods.set(key, (...args: unknown[]) => {
        // Nested shader and target builders also unwind through this proxy.
        const deleting = String(key).startsWith('delete');
        if (deleting && target.isContextLost()) return;
        const result = Reflect.apply(value, target, args);
        const remove = pairs[String(key)];
        if (remove) {
          if (!result) throw new Error('WebGL allocation failed: ' + String(key));
          deletes.set(result, () => Reflect.apply(Reflect.get(target, remove), target, [result]));
        }
        if (deleting && args[0]) deletes.delete(args[0] as object);
        return result;
      });
      return methods.get(key);
    },
  });
  return {
    gl,
    release() { deletes.clear(); },
    dispose() {
      if (!context.isContextLost()) for (const remove of [...deletes.values()].reverse()) remove();
      deletes.clear();
    },
  };
}
