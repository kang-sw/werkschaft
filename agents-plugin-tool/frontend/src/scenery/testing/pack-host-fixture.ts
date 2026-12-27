import { recordingSkyGL } from '../../shader-pack/testing/sky-gl.ts';
import { createGroundRegistry } from '../ground-registry.ts';
import type { createSkyBase } from '../sky-base.ts';
import type { GroundAdapter, SkyCameraState } from '../types.ts';

class Element extends EventTarget {
  tagName = 'CANVAS'; width = 320; height = 180;
  ownerDocument!: Document;
  attrs = new Map<string, string>();
  setAttribute(k: string, v: string) { this.attrs.set(k, v); }
  getAttribute(k: string) { return this.attrs.get(k) ?? null; }
  hasAttribute(k: string) { return this.attrs.has(k); }
  querySelector() { return null; }
  remove() {}
}
export function packHostFixture() {
  const r = recordingSkyGL(), canvas = new Element(), root = new Element();
  const doc = Object.assign(new EventTarget(), { hidden: false, documentElement: root,
    defaultView: Object.assign(new EventTarget(), { devicePixelRatio: 1 }) });
  canvas.ownerDocument = doc as unknown as Document;
  let sky!: ReturnType<typeof createSkyBase>, camera!: SkyCameraState, serial = 0, disposed = 0;
  const frames = new Map<number, FrameRequestCallback>(), order: string[] = [];
  const record = (name: string) => { order.push(name); r.calls.push({ name, args: [] }); };
  const ground: GroundAdapter = {
    id: 'pasture', getCameraDefaults: () => ({ eye: [0, 2, 0], yaw: 0, pitch: 0, fovYDeg: 50 }),
    setQuality() {}, getGrassCount: () => 0,
    resize() { record('resize'); }, update() { record('update'); },
    render(c, s) { camera = c; sky = s as typeof sky; record('ground'); return { drawCalls: 0, grassInstances: 0 }; },
    dispose() { disposed++; },
  };
  const gl = new Proxy(r.gl, { get(target, key) { return key === 'canvas' ? canvas : Reflect.get(target, key); } });
  const options = { host: canvas as unknown as HTMLElement, externalPresentation: true,
    registry: createGroundRegistry({ pasture: () => ground }), glFactory: () => gl,
    raf(fn: FrameRequestCallback) { frames.set(++serial, fn); return serial; },
    cancelRaf(id: number) { frames.delete(id); }, now: () => new Date(2024, 6, 15, 12) };
  return { r, gl, canvas, doc, options, frames, order, ground, record,
    get sky() { return sky; }, get camera() { return camera; }, get disposed() { return disposed; },
    frame(time: number) { const next = [...frames.values()]; frames.clear(); for (const fn of next) fn(time); },
  };
}
