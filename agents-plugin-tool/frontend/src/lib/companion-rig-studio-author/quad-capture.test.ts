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

import { resolveBackdrop } from "./backdrop.ts";
test("quad retains transparent avatar sheet and composites the selected radial backdrop", async () => {
  const f = fixture(), background = resolveBackdrop("light");
  const result = await captureQuad(f.input, { ...options, document: f.doc, background, foreground: true });
  assert.equal(result.foreground?.width, 1024); assert.equal(result.foreground?.height, 1024);
  assert.deepEqual(f.gradients[0], background.stops);
  assert.equal(result.captions?.length, 5); f.restored();
});
