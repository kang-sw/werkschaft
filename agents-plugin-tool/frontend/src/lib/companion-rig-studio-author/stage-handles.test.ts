import assert from "node:assert/strict";
import { test } from "node:test";
import * as engine from "../../companion-clip-v2.ts";
import { eulerXYZ, IDENTITY } from "../companion-clip-v2/math.ts";
import type { Quat, Vec3 } from "../companion-clip-v2/math.ts";
import { bindGizmo } from "./gizmo.ts";
import { createStudioStageAuthoring } from "./stage.ts";
import type { StudioAsset } from "./asset.ts";

function mesh() {
  let position = [0, 0, 0], rotation = [...IDENTITY];
  return { visible: false,
    position: { fromArray(v: readonly number[]) { position = [...v]; }, toArray: () => [...position] },
    quaternion: { fromArray(v: readonly number[]) { rotation = [...v]; }, toArray: () => [...rotation] }
  };
}

async function fixture(step: unknown[]) {
  const raw = {
    schema: "ws-companion-clip/v2", key: "stage", dur: 2, steps: [["at", 0], step]
  };
  assert.doesNotThrow(() => engine.validateClipV2(JSON.stringify(raw)));
  const closure = await engine.loadClipClosure("stage", async () => JSON.stringify(raw));
  const document = closure.clips.get("stage")!.document as StudioAsset["document"];
  const asset: StudioAsset = { engine, document, program: engine.compileClosure(closure), duration: 2, loop: null };
  const target = mesh(), pole = mesh();
  const transform = { object: null as ReturnType<typeof mesh> | null, mode: "", space: "",
    attach(m: ReturnType<typeof mesh>) { this.object = m; }, detach() { this.object = null; },
    setMode(mode: string) { this.mode = mode; }, setSpace(space: string) { this.space = space; }
  };
  const tether: { pole: Vec3 | undefined; effector?: string }[] = [];
  const author = createStudioStageAuthoring({ mesh: target, poleMesh: pole, transform,
    poleTether: (pole, effector) => tether.push({ pole, effector }), asset: () => asset, active() {},
    getFrame: () => ({ total: 1, host: { anchor: () => ({ position: [0, 1, 0], rotation: IDENTITY }) } })
  });
  return { author, asset, target, pole, transform, tether, step };
}

test("rotate view uses sampled world orientation and emits absolute rotation despite readonly translation", async () => {
  for (const step of [
    ["prop", "phone", ["world", ["lerp", ["rel", "hips", 1, 1, 3], ["rel", "hips", 1, 1, 3], 0.5]], { rot: [10, 20, 30] }],
    ["ik", "hand_l", ["lerp", ["rel", "hips", 1, 1, 3], ["rel", "hips", 1, 1, 3], 0.5], { rot: [10, 20, 30] }]
  ]) {
    const f = await fixture(step), binding = bindGizmo(f.asset.document, 1);
    assert.equal(binding.mode, "readonly");
    f.author.set(binding, step, { transformMode: "rotate", space: "world", editable: true });
    assert.equal(f.transform.object, f.target);
    assert.equal(f.transform.mode, "rotate");
    assert.equal(f.transform.space, "world");
    assert.deepEqual(f.target.quaternion.toArray(), eulerXYZ([10, 20, 30]));
    assert.deepEqual(f.author.basis(binding)?.orientation, eulerXYZ([10, 20, 30]));
    // Drag start captures the oriented frame once; live mesh rotation must not change it.
    const atStart: Quat = eulerXYZ([45, 0, 0]);
    f.target.quaternion.fromArray(atStart);
    f.author.drag(true);
    const desired = eulerXYZ([0, 75, 0]);
    f.target.quaternion.fromArray(desired);
    assert.deepEqual(f.author.edit(), { kind: "rotation", rotation: desired });
    assert.deepEqual(f.author.basis(binding)?.orientation, atStart);
    f.author.drag(false);
    f.author.set(binding, step, { transformMode: "rotate", space: "local", editable: false });
    assert.equal(f.transform.object, null);
    assert.equal(f.author.edit(), undefined);
    f.author.set(binding, step);
    assert.equal(f.transform.object, null, "omitted view preserves readonly translation behavior");
  }
});

test("pole slot attaches the second handle, samples both points, and measures its own drag delta", async () => {
  const f = await fixture(["ik", "hand_r", ["rel", "hips", 1, 1, 3], { pole: ["rel", "hips", 4, 4, 6], rot: [0, 30, 0] }]);
  const binding = bindGizmo(f.asset.document, 1, "pole");
  f.author.set(binding, f.step);
  assert.equal(f.target.visible, true);
  assert.equal(f.pole.visible, true);
  assert.equal(f.transform.object, f.pole);
  assert.deepEqual(f.target.position.toArray(), [1, 2, 3]);
  assert.deepEqual(f.pole.position.toArray(), [4, 5, 6]);
  assert.deepEqual(f.tether.at(-1), { pole: [4, 5, 6], effector: "hand_r" });
  assert.deepEqual(f.author.basis(binding)?.orientation, eulerXYZ([0, 30, 0]));
  f.author.drag(true);
  f.target.position.fromArray([100, 100, 100]);
  f.pole.position.fromArray([5, 7, 9]);
  assert.deepEqual(f.author.edit(), { kind: "world-delta", delta: [1, 2, 3] });
  f.author.drag(false);
  f.author.set(null);
  assert.equal(f.target.visible, false);
  assert.equal(f.pole.visible, false);
  assert.equal(f.transform.object, null);
  assert.equal(f.tether.at(-1)?.pole, undefined);
});

test("pole visibility follows the sampled channel and absent orientation is identity", async () => {
  for (const step of [["ik", "hand_r", ["rel", "hips", 1, 1, 3]], ["look", ["rel", "hips", 1, 1, 3]], ["prop", "phone", ["world", ["lerp", ["rel", "hips", 1, 1, 3], ["rel", "hips", 1, 1, 3], 0.5]]]]) {
    const f = await fixture(step), binding = bindGizmo(f.asset.document, 1);
    f.author.set(binding, step);
    assert.equal(f.pole.visible, false);
    assert.equal(f.tether.at(-1)?.pole, undefined);
    assert.deepEqual(f.author.basis(binding)?.orientation, IDENTITY);
  }
});
