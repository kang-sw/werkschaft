import { test } from 'node:test';
import assert from 'node:assert/strict';
import { captureFocus, captureSubjects, captureQuad } from './quad-capture.ts';
import type { CaptureObject, CaptureThree, QuadCaptureInputs, CaptureRenderer } from './quad-capture.ts';

class Vector {
  x: number; y: number; z: number;
  constructor(x = 0, y = 0, z = 0) { this.x = x; this.y = y; this.z = z; }
  clone() { return new Vector(this.x, this.y, this.z); }
  copy(v: Vector) { return this.set(v.x, v.y, v.z); }
  set(x: number, y: number, z: number) { Object.assign(this, { x, y, z }); return this; }
}
function object(flags: Partial<CaptureObject> = {}, children: CaptureObject[] = []): CaptureObject {
  const node: CaptureObject = { visible: true, traverse(fn) { fn(node); children.forEach(child => child.traverse(fn)); }, updateMatrixWorld() {}, ...flags };
  children.forEach(child => { child.parent = node; });
  return node;
}
function fixture() {
  const skin = object({ isSkinnedMesh: true });
  const prop = object({ isMesh: true }), hiddenProp = object({ isMesh: true, visible: false });
  const helper = object();
  const camera = { position: new Vector(1, 2, 3), up: new Vector(0, 1, 0), fov: 60, aspect: 2,
    clone() { return { ...this, position: this.position.clone(), up: this.up.clone() }; },
    lookAt() {}, updateProjectionMatrix() {}, updateMatrixWorld() {} };
  let hits = [{ distance: 1, point: new Vector(4, 5, 6) }];
  let raySubjects: CaptureObject[] = [];
  let throwRender = false, encoded = false, disposed = 0, renders = 0;
  const labels: string[] = [], rows: number[][] = [];
  const originalTarget = { viewport: { x: 0, y: 0, z: 1, w: 1, set() {} }, dispose() {} };
  const state = { target: originalTarget as unknown, face: 2, level: 3, viewport: [1, 2, 3, 4], scissor: [5, 6, 7, 8], test: true, color: { value: 123 }, alpha: .4 };
  const initial = structuredClone({ ...state, target: null });
  const renderer = {
    autoClear: false,
    getRenderTarget: () => state.target, getActiveCubeFace: () => state.face, getActiveMipmapLevel: () => state.level,
    getViewport: () => Object.fromEntries(['x', 'y', 'z', 'w'].map((k, i) => [k, state.viewport[i]])),
    getScissor: () => Object.fromEntries(['x', 'y', 'z', 'w'].map((k, i) => [k, state.scissor[i]])),
    getScissorTest: () => state.test, getClearColor: () => state.color, getClearAlpha: () => state.alpha,
    setRenderTarget(target: unknown, face = 0, level = 0) { Object.assign(state, { target, face, level }); },
    setViewport(...v: number[]) { state.viewport = v; }, setScissor(...v: number[]) { state.scissor = v; },
    setScissorTest(v: boolean) { state.test = v; }, setClearColor(color: object, alpha: number) { Object.assign(state, { color, alpha }); }, clear() {},
    render() { renders++; assert.equal(prop.visible, false); assert.equal(hiddenProp.visible, false); assert.equal(helper.visible, false); if (throwRender) throw new Error('render failed'); },
    readRenderTargetPixels(_target: unknown, _x: number, _y: number, w: number, h: number, pixels: Uint8Array) {
      for (let y = 0; y < h; y++) pixels.fill(y % 256, y * w * 4, (y + 1) * w * 4);
    },
  };
  const THREE = {
    Vector2: Vector, Vector3: Vector, Vector4: class {}, Color: class {},
    Box3: class { setFromObject() { return { isEmpty: () => false, getSize: (out: Vector) => out.set(2, 4, 2), getCenter: (out: Vector) => out.set(0, 2, 0) }; } },
    Raycaster: class { setFromCamera(center: Vector, live: unknown) { assert.deepEqual([center.x, center.y], [0, 0]); assert.equal(live, camera); }
      intersectObjects(subjects: CaptureObject[], recursive: boolean) { assert.equal(recursive, false); raySubjects = subjects; return hits; } },
    OrthographicCamera: class { position = new Vector(); up = new Vector(); lookAt() {} updateProjectionMatrix() {} updateMatrixWorld() {} },
    WebGLRenderTarget: class { viewport = { x: 0, y: 0, z: 0, w: 0, set() {} }; dispose() { disposed++; } },
    MathUtils: { degToRad: (v: number) => v * Math.PI / 180 },
  } as unknown as CaptureThree;
  const input: QuadCaptureInputs = { THREE, renderer: renderer as unknown as CaptureRenderer, camera, scene: object(), model: object({}, [skin]), props: [prop, hiddenProp], helpers: [helper], orbit: { target: new Vector(9, 8, 7) } };
  const restored = () => {
    assert.equal(state.target, originalTarget); assert.deepEqual({ ...state, target: null }, initial);
    assert.equal(renderer.autoClear, false); assert.equal(prop.visible, true); assert.equal(hiddenProp.visible, false); assert.equal(helper.visible, true);
    assert.deepEqual(camera.position, new Vector(1, 2, 3)); assert.deepEqual(input.orbit.target, new Vector(9, 8, 7));
  };
  const context = { fillRect() {}, fillText(text: string) { labels.push(text); }, drawImage() {},
    createImageData(w: number, h: number) { return { data: new Uint8ClampedArray(w * h * 4) }; },
    putImageData(image: { data: Uint8ClampedArray }) { rows.push([image.data[0]!, image.data[463 * 512 * 4]!]); } };
  const doc = { createElement() { return { width: 0, height: 0, getContext: () => context,
    toBlob(cb: (blob: Blob) => void, mime: string) { restored(); assert.equal(disposed, 1); assert.equal(mime, 'image/png'); encoded = true; cb(new Blob(['png'], { type: mime })); } }; } } as unknown as Pick<Document, 'createElement'>;
  return { input, prop, skin, doc, restored, labels, rows, setHits(v: typeof hits) { hits = v; }, fail() { throwRender = true; }, get subjects() { return raySubjects; }, get disposed() { return disposed; }, get encoded() { return encoded; }, get renders() { return renders; } };
}
const options = { hideProps: true, labels: ['Current', 'Front', 'Side', 'Top', 'No Props'] as const };
test('subject allowlist excludes helpers, proxies, invisible ancestors and non-skinned model meshes', () => {
  const f = fixture();
  const rejected = [object({ isMesh: true }), object({ isSkinnedMesh: true, isGridHelper: true }), object({ isSkinnedMesh: true, userData: { boneHitProxy: true } }), object({ isSkinnedMesh: true, userData: { studioHitProxy: true } }), object({ isSkinnedMesh: true, material: { opacity: 0 } })];
  const hidden = object({ visible: false }, [object({ isSkinnedMesh: true })]);
  f.input.model = object({}, [f.skin, ...rejected, hidden]);
  assert.deepEqual(captureSubjects(f.input), [f.skin, f.prop]);
});
test('center ray uses live camera and nearest hit with frustum extent clamped at both limits', () => {
  const f = fixture();
  assert.deepEqual(captureFocus(f.input).point, new Vector(4, 5, 6));
  assert.ok(Math.abs(captureFocus(f.input).halfHeight - Math.tan(Math.PI / 6)) < 1e-10);
  f.setHits([{ distance: .001, point: new Vector() }, { distance: 100, point: new Vector(99) }]);
  assert.equal(captureFocus(f.input).halfHeight, .15);
  f.setHits([{ distance: 100, point: new Vector() }]);
  assert.equal(captureFocus(f.input).halfHeight, 2 * 1.15);
  f.setHits([]); assert.deepEqual(captureFocus(f.input).point, f.input.orbit.target);
  f.input.orbit = undefined as unknown as QuadCaptureInputs['orbit'];
  assert.deepEqual(captureFocus(f.input).point, new Vector(0, 2, 0));
});
test('capture hides props for focus and rendering, flips rows, restores state before PNG encoding', async () => {
  const f = fixture(); const result = await captureQuad(f.input, { ...options, document: f.doc });
  assert.deepEqual(f.subjects, [f.skin]); assert.equal(f.renders, 4); assert.equal(f.encoded, true);
  assert.deepEqual(f.rows, Array.from({ length: 4 }, () => [463 % 256, 0]));
  assert.ok(f.labels[0]!.includes('No Props')); assert.equal(result.hideProps, true); assert.equal(result.blob.type, 'image/png');
  f.restored();
});
test('render errors restore exact visibility and renderer state, dispose target and never encode', async () => {
  const f = fixture(); f.fail();
  await assert.rejects(captureQuad(f.input, { ...options, document: f.doc }), /render failed/);
  f.restored(); assert.equal(f.disposed, 1); assert.equal(f.encoded, false);
});
