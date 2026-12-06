import assert from 'node:assert/strict';
import type { CaptureObject, CaptureThree, QuadCaptureInputs, CaptureRenderer } from './quad-capture.ts';

class Vector {
  x: number; y: number; z: number;
  constructor(x = 0, y = 0, z = 0) { this.x = x; this.y = y; this.z = z; }
  clone() { return new Vector(this.x, this.y, this.z); }
  copy(v: Vector) { return this.set(v.x, v.y, v.z); }
  set(x: number, y: number, z: number) { Object.assign(this, { x, y, z }); return this; }
}
export function object(flags: Partial<CaptureObject> = {}, children: CaptureObject[] = []): CaptureObject {
  const node: CaptureObject = { visible: true, traverse(fn) { fn(node); children.forEach(child => child.traverse(fn)); }, updateMatrixWorld() {}, ...flags };
  children.forEach(child => { child.parent = node; });
  return node;
}
export function captureFixture() {
  const skin = object({ isSkinnedMesh: true });
  const prop = object({ isMesh: true }), hiddenProp = object({ isMesh: true, visible: false });
  const helper = object();
  const camera = { position: new Vector(1, 2, 3), up: new Vector(0, 1, 0), fov: 60, aspect: 2,
    clone() { return { ...this, position: this.position.clone(), up: this.up.clone() }; },
    lookAt() {}, updateProjectionMatrix() {}, updateMatrixWorld() {} };
  let hits = [{ distance: 1, point: new Vector(4, 5, 6) }];
  let raycasts = 0;
  let raySubjects: CaptureObject[] = [];
  let throwAt = Infinity, encoded = false, disposed = 0, renders = 0, allocated = 0;
  const labels: string[] = [], rows: number[][] = [];
  const originalTarget = { viewport: { x: 0, y: 0, z: 1, w: 1, set() {} }, dispose() {} };
  const state = { target: originalTarget as unknown, face: 2, level: 3, viewport: [1, 2, 3, 4], scissor: [5, 6, 7, 8], test: true, color: { value: 123 }, alpha: .4 };
  const initial = structuredClone({ ...state, target: null });
  const renderer = {
    autoClear: false, outputColorSpace: "original-srgb", toneMapping: 3,
    getRenderTarget: () => state.target, getActiveCubeFace: () => state.face, getActiveMipmapLevel: () => state.level,
    getViewport: () => Object.fromEntries(['x', 'y', 'z', 'w'].map((k, i) => [k, state.viewport[i]])),
    getScissor: () => Object.fromEntries(['x', 'y', 'z', 'w'].map((k, i) => [k, state.scissor[i]])),
    getScissorTest: () => state.test, getClearColor: () => state.color, getClearAlpha: () => state.alpha,
    setRenderTarget(target: unknown, face = 0, level = 0) { Object.assign(state, { target, face, level }); },
    setViewport(...v: number[]) { state.viewport = v; }, setScissor(...v: number[]) { state.scissor = v; },
    setScissorTest(v: boolean) { state.test = v; }, setClearColor(color: object, alpha: number) { Object.assign(state, { color, alpha }); }, clear() {},
    render() {
      assert.equal(renderer.outputColorSpace, "original-srgb"); assert.equal(renderer.toneMapping, 3);
      const target = state.target as { texture: { colorSpace: string; internalFormat: string }; isXRRenderTarget: boolean };
      assert.equal(target.texture.colorSpace, "srgb"); assert.equal(target.texture.internalFormat, "RGBA8");
      assert.equal(target.isXRRenderTarget, true);
      assert.equal(state.color, 0); assert.equal(state.alpha, 0);
      renders++; assert.equal(prop.visible, false); assert.equal(hiddenProp.visible, false); assert.equal(helper.visible, false); if (renders >= throwAt) throw new Error('render failed'); },
    readRenderTargetPixels(_target: unknown, _x: number, _y: number, w: number, h: number, pixels: Uint8Array) {
      for (let y = 0; y < h; y++) for (let x = 0; x < w; x++) {
        const i = (y * w + x) * 4, a = 128;
        pixels[i] = pixels[i + 1] = pixels[i + 2] = Math.round((y % 256) / 255 * a); pixels[i + 3] = a;
      }
    },
  };
  const THREE = {
    SRGBColorSpace: "srgb",
    Vector2: Vector, Vector3: Vector, Vector4: class {}, Color: class {},
    Box3: class { setFromObject() { return { isEmpty: () => false, getSize: (out: Vector) => out.set(2, 4, 2), getCenter: (out: Vector) => out.set(0, 2, 0) }; } },
    Raycaster: class { setFromCamera(center: Vector, live: unknown) { assert.deepEqual([center.x, center.y], [0, 0]); assert.equal(live, camera); }
      intersectObjects(subjects: CaptureObject[], recursive: boolean) { assert.equal(recursive, false); raycasts++; raySubjects = subjects; return hits; } },
    OrthographicCamera: class { position = new Vector(); up = new Vector(); lookAt() {} updateProjectionMatrix() {} updateMatrixWorld() {} },
    WebGLRenderTarget: class { texture = { colorSpace: "" }; constructor(_w: number, _h: number, options: { samples: number }) { assert.equal(options.samples, 4); allocated++; } viewport = { x: 0, y: 0, z: 0, w: 0, set() {} }; dispose() { disposed++; } },
    MathUtils: { degToRad: (v: number) => v * Math.PI / 180 },
  } as unknown as CaptureThree;
  const input: QuadCaptureInputs = { THREE, renderer: renderer as unknown as CaptureRenderer, camera, scene: object(), model: object({}, [skin]), props: [prop, hiddenProp], helpers: [helper], orbit: { target: new Vector(9, 8, 7) } };
  const restored = () => {
    assert.equal(state.target, originalTarget); assert.deepEqual({ ...state, target: null }, initial);
    assert.equal(renderer.outputColorSpace, "original-srgb"); assert.equal(renderer.toneMapping, 3);
    assert.equal(renderer.autoClear, false); assert.equal(prop.visible, true); assert.equal(hiddenProp.visible, false); assert.equal(helper.visible, true);
    assert.deepEqual(camera.position, new Vector(1, 2, 3)); assert.deepEqual(input.orbit.target, new Vector(9, 8, 7));
  };
  const gradients: [number, string][][] = [];
  const context = { save() {}, restore() {}, translate() {}, scale() {},
    createRadialGradient() { const stops: [number, string][] = []; gradients.push(stops); return { addColorStop(at: number, color: string) { stops.push([at,color]); } }; },
    fillRect() {}, fillText(text: string) { labels.push(text); }, drawImage() {},
    createImageData(w: number, h: number) { return { data: new Uint8ClampedArray(w * h * 4) }; },
    putImageData(image: { data: Uint8ClampedArray }) { rows.push([image.data[0]!, image.data[463 * 512 * 4]!]); } };
  const doc = { createElement() { return { width: 0, height: 0, getContext: () => context,
    toBlob(cb: (blob: Blob) => void, mime: string) { restored(); assert.equal(disposed, 1); assert.equal(mime, 'image/png'); encoded = true; cb(new Blob(['png'], { type: mime })); } }; } } as unknown as Pick<Document, 'createElement'>;
  return { input, prop, skin, doc, gradients, restored, labels, rows, setHits(v: typeof hits) { hits = v; }, fail(at = 1) { throwAt = at; }, get raycasts() { return raycasts; }, get subjects() { return raySubjects; }, get allocated() { return allocated; }, get disposed() { return disposed; }, get encoded() { return encoded; }, get renders() { return renders; } };
}

export { Vector as CaptureVector, object as captureObject };
