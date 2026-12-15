// Shared fakes for the conv-motion node:test suites: a recording 2D context,
// a canvas that counts getContext calls, and a manual frame/timer scheduler.
import type { ConvMotionContext2D, ConvMotionOutbound } from "./protocol.ts";
import type { ConvMotionScheduler } from "./runner.ts";

export interface RecordingContext {
  ctx: ConvMotionContext2D;
  calls: string[];
  texts: string[];
  transforms: number[][];
}

export function recordingContext(): RecordingContext {
  const calls: string[] = [], texts: string[] = [], transforms: number[][] = [];
  const gradient = { addColorStop() {} };
  const handler: ProxyHandler<Record<string, unknown>> = {
    get(target, key) {
      if (typeof key !== "string") return undefined;
      if (key in target) return target[key];
      return (...args: unknown[]) => {
        calls.push(key);
        if (key === "fillText") texts.push(String(args[0]));
        if (key === "setTransform") transforms.push(args.map(Number));
        if (key === "createRadialGradient" || key === "createLinearGradient") return gradient;
        if (key === "measureText") return { width: 20 };
        return undefined;
      };
    },
    set(target, key, value) {
      if (typeof key === "string") target[key] = value;
      return true;
    },
  };
  const ctx = new Proxy<Record<string, unknown>>({}, handler) as unknown as ConvMotionContext2D;
  return { ctx, calls, texts, transforms };
}

export interface FakeCanvas {
  width: number;
  height: number;
  getContextCalls: number;
  getContext(id: "2d"): ConvMotionContext2D | null;
}

export function fakeCanvas(rec: RecordingContext): FakeCanvas {
  const canvas: FakeCanvas = {
    width: 0,
    height: 0,
    getContextCalls: 0,
    getContext() {
      canvas.getContextCalls++;
      return rec.ctx;
    },
  };
  return canvas;
}

export interface ManualScheduler extends ConvMotionScheduler {
  /** Pending frame callbacks by id. */
  frames: Map<number, (ts: number) => void>;
  /** Pending timers by id with their requested delay. */
  timers: Map<number, { cb: () => void; ms: number }>;
  advance(ms: number): void;
  /** Runs every pending frame callback at the current clock. */
  flushFrames(): number;
  /** Fires every pending timer (advancing the clock to its deadline). */
  flushTimers(): number;
  time: number;
}

export function manualScheduler(): ManualScheduler {
  let nextId = 1;
  const s: ManualScheduler = {
    frames: new Map(),
    timers: new Map(),
    time: 1000,
    requestFrame(cb) {
      const id = nextId++;
      s.frames.set(id, cb);
      return id;
    },
    cancelFrame(id) { s.frames.delete(id); },
    setTimeout(cb, ms) {
      const id = nextId++;
      s.timers.set(id, { cb, ms });
      return id;
    },
    clearTimeout(id) { s.timers.delete(id as number); },
    now() { return s.time; },
    advance(ms) { s.time += ms; },
    flushFrames() {
      const due = [...s.frames.entries()];
      s.frames.clear();
      for (const [, cb] of due) cb(s.time);
      return due.length;
    },
    flushTimers() {
      const due = [...s.timers.entries()];
      s.timers.clear();
      for (const [, t] of due) cb(t);
      return due.length;
      function cb(t: { cb: () => void; ms: number }) {
        s.time += t.ms;
        t.cb();
      }
    },
  };
  return s;
}

export function outbox(): { messages: ConvMotionOutbound[]; push: (m: ConvMotionOutbound) => void; ofType: <T extends ConvMotionOutbound["type"]>(t: T) => Extract<ConvMotionOutbound, { type: T }>[] } {
  const messages: ConvMotionOutbound[] = [];
  return {
    messages,
    push: m => { messages.push(m); },
    ofType: <T extends ConvMotionOutbound["type"]>(t: T) => messages.filter((m): m is Extract<ConvMotionOutbound, { type: T }> => m.type === t),
  };
}
