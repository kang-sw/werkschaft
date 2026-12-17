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

function advance<T>(steps: Generator<string, T, void>, tasks: InitTasks) {
  const start = performance.now();
  const result = steps.next();
  tasks.onStage?.({ name: result.done ? 'initialization finalize' : result.value, ms: performance.now() - start });
  return result;
}
export function runInitSync<T>(steps: Generator<string, T, void>, tasks: InitTasks = {}): T {
  try {
    for (;;) {
      if (tasks.cancelled?.()) throw new InitCancelled();
      const result = advance(steps, tasks);
      if (result.done) return result.value;
    }
  } finally { steps.return(undefined as T); }
}
export async function runInitAsync<T>(steps: Generator<string, T, void>, tasks: InitTasks = {}): Promise<T> {
  try {
    for (;;) {
      await (tasks.yieldTask ?? yieldInitTask)();
      if (tasks.cancelled?.()) throw new InitCancelled();
      const resumed = tasks.waitUntilResumed?.();
      if (resumed) {
        await resumed;
        if (tasks.cancelled?.()) throw new InitCancelled();
        // Resume through a fresh task, then recheck a possible quick suspension.
        continue;
      }
      const result = advance(steps, tasks);
      if (result.done) return result.value;
    }
  } finally { steps.return(undefined as T); }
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
        const result = Reflect.apply(value, target, args);
        const remove = pairs[String(key)];
        if (remove && result) deletes.set(result, () => Reflect.apply(Reflect.get(target, remove), target, [result]));
        if (String(key).startsWith('delete') && args[0]) deletes.delete(args[0] as object);
        return result;
      });
      return methods.get(key);
    },
  });
  return {
    gl,
    release() { deletes.clear(); },
    dispose() { for (const remove of [...deletes.values()].reverse()) remove(); deletes.clear(); },
  };
}
