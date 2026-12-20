import { test } from 'node:test';
import assert from 'node:assert/strict';
import { captureFocus, captureSubjects, captureQuad } from './quad-capture.ts';
import { captureFixture as fixture, captureObject as object, CaptureVector as Vector } from './capture-fixture.test.ts';
import type { QuadCaptureInputs } from './quad-capture.ts';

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
  assert.deepEqual(f.rows, Array.from({ length: 4 }, () => [207, 0]));
  assert.ok(f.labels[0]!.includes('No Props')); assert.equal(result.hideProps, true); assert.equal(result.blob.type, 'image/png');
  f.restored();
});
test('render errors restore exact visibility and renderer state, dispose target and never encode', async () => {
  const f = fixture(); f.fail();
  await assert.rejects(captureQuad(f.input, { ...options, document: f.doc }), /render failed/);
  f.restored(); assert.equal(f.disposed, 1); assert.equal(f.encoded, false);
});
for (const fail of [false, true]) test('quad capture hides pre-existing coffee and badge, restores on success and failure: failure=' + fail, async () => {
  const f = fixture(); if (fail) f.fail(2);
  const coffee = object({ isMesh: true }), badge = object({ isMesh: true });
  const inventory = [...f.input.props, badge, coffee];
  f.input.props = inventory; f.input.getProps = () => inventory;
  const seen: boolean[][] = [], render = f.input.renderer.render.bind(f.input.renderer);
  f.input.renderer.render = (scene, camera) => { seen.push([coffee.visible, badge.visible]); render(scene, camera); };
  const promise = captureQuad(f.input, { ...options, document: f.doc });
  if (fail) await assert.rejects(promise, /render failed/); else await promise;
  assert.ok(seen.length && seen.every(([coffeeVisible, badgeVisible]) => !coffeeVisible && !badgeVisible));
  assert.equal(coffee.visible, true); assert.equal(badge.visible, true); f.restored();
});
test('quad capture leaves pre-existing coffee visible when hideProps is false', async () => {
  const f = fixture(); const coffee = object({ isMesh: true });
  const inventory = [...f.input.props, coffee];
  f.input.props = inventory; f.input.getProps = () => inventory;
  let renders = 0; f.input.renderer.render = () => { renders++; assert.equal(coffee.visible, true); };
  await captureQuad(f.input, { ...options, hideProps: false, document: f.doc });
  assert.equal(renders, 4); assert.equal(coffee.visible, true);
});

import { resolveBackdrop } from "./backdrop.ts";
test("quad retains transparent avatar sheet and composites the selected radial backdrop", async () => {
  const f = fixture(), background = resolveBackdrop("light");
  const result = await captureQuad(f.input, { ...options, document: f.doc, background, foreground: true });
  assert.equal(result.foreground?.width, 1024); assert.equal(result.foreground?.height, 1024);
  assert.deepEqual(f.gradients[0], background.stops);
  assert.equal(result.captions?.length, 5); f.restored();
});

import { captureCameras } from "./quad-capture.ts";
import { captureSequence } from "./sequence-capture.ts";
for (const foreground of [false, true]) for (const frames of [1, 2]) test("live cameras bypass raycast and retain framing: " + JSON.stringify({ foreground, frames }), async () => {
  const f = fixture();
  const keys = ["perspective", "front", "right", "top"] as const;
  const live = Object.fromEntries(keys.map((key, i) => [key, Object.assign(f.input.camera.clone(), {
    position: new Vector(i + 3, i + 4, i + 5), top: 3, bottom: -1, left: -4, right: 6,
    zoom: 1.7, near: .05, far: 60, fov: 39,
  })])) as NonNullable<QuadCaptureInputs["quadCameras"]>;
  f.input.quadCameras = live;
  const original = keys.map(key => ({ ...live[key] }));
  const seen: import("./quad-capture.ts").CaptureCamera[] = [];
  const render = f.input.renderer.render;
  f.input.renderer.render = (scene, camera) => { seen.push(camera); render(scene, camera); };
  const result = await captureSequence(f.input, { ...options, document: f.doc, foreground,
    frames, view: "quad", evaluator: { durationSec: 2, begin: () => () => {}, evaluate() {} } });
  assert.equal(f.raycasts, 0); assert.equal(seen.length, frames * 4);
  for (const [i, camera] of seen.entries()) {
    const source = live[keys[i % 4]!]!;
    assert.notEqual(camera, source); assert.deepEqual(camera.position, source.position);
    assert.deepEqual(camera.up, source.up);
    for (const field of ["near", "far", "zoom", "fov"] as const) assert.equal(camera[field], source[field]);
    if (i % 4 === 0) assert.equal(camera.aspect, 512 / (frames === 1 ? 464 : 456));
    else {
      assert.equal(camera.top, 3); assert.equal(camera.bottom, -1);
      assert.equal((camera.left! + camera.right!) / 2, 1);
      assert.equal(camera.right! - camera.left!, 4 * 512 / (frames === 1 ? 464 : 456));
    }
  }
  keys.forEach((key, i) => assert.deepEqual(live[key], original[i]));
  if (foreground && frames === 1) assert.ok(result.foreground);
  f.restored();
});
test("null and omitted live snapshots retain identical automatic camera framing", () => {
  const f = fixture(), focus = captureFocus(f.input);
  const omitted = captureCameras(f.input, focus, 512, 464);
  f.input.quadCameras = null;
  assert.deepEqual(captureCameras(f.input, focus, 512, 464), omitted);
});
