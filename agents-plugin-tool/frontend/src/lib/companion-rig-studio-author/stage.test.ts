import assert from "node:assert/strict";
import { test } from "node:test";
import * as engine from "../../companion-clip-v2.ts";
import { eulerXYZ, IDENTITY } from "../companion-clip-v2/math.ts";
import type { Vec3 } from "../companion-clip-v2/math.ts";
import { bindGizmo } from "./gizmo.ts";
import { createStudioStageAuthoring } from "./stage.ts";
import type { StudioAsset } from "./asset.ts";

async function fixture(step: unknown[]) {
  const raw = JSON.stringify({ schema: "ws-companion-clip/v2", key: "stage", dur: 2, steps: [["at", 0], step] });
  const closure = await engine.loadClipClosure("stage", async () => raw);
  const document = closure.clips.get("stage")!.document;
  assert.equal(document.schema, "ws-companion-clip/v2");
  const asset: StudioAsset = { engine, document: document as StudioAsset["document"], program: engine.compileClosure(closure), duration: 2, loop: null };
  let position: Vec3 = [0, 0, 0], attached = false;
  let quaternion = [...IDENTITY];
  const mesh = { visible: false, quaternion: {
    fromArray(value: readonly number[]) { quaternion = [...value]; }, toArray: () => [...quaternion]
  }, position: {
    fromArray(value: readonly number[]) { position = [...value] as unknown as Vec3; },
    toArray: () => [...position]
  } };
  const rotation = eulerXYZ([0, 0, 90]), relativeRotation = eulerXYZ([0, 90, 0]);
  const anchor = { position: [1, 2, 3] as Vec3, rotation, relativeRotation, relativeScale: 2, surface: [1, 1] as const };
  const author = createStudioStageAuthoring({ mesh, poleMesh: { ...mesh, position: {
    fromArray() {}, toArray: () => [0, 0, 0]
  } }, asset: () => asset, active() {},
    transform: { attach() { attached = true; }, detach() { attached = false; }, setMode() {}, setSpace() {} },
    getFrame: () => ({ total: 17, host: { anchor: () => anchor, base: () => ({ hips: [0, 1, 0], hipsHeightRatio: 2 }) } }) });
  return { author, asset, mesh, anchor, position: () => position, attached: () => attached };
}

test("stage uses actual host first-anchor/socket/hips/relative frames and world identity", async () => {
  for (const [step, kind] of [
    [["ik", "hand_r", ["add", ["uv_of", "phone#screen", 0.2, 0.3], [0, 0, 0]]], "anchor"],
    [["hips", ["pos_of", "hips"]], "hips"],
    [["prop", "phone", ["attach", "palm_l"]], "socket"],
    [["prop", "phone", ["world", ["pos_of", "head"]]], "world"],
    [["look", ["rel", "head", 1, 2, 3]], "relative"],
  ] as const) {
    const f = await fixture([...step]);
    const binding = bindGizmo(f.asset.document, 1);
    f.author.set(binding, step);
    assert.equal(binding.basis.kind, kind);
    assert.equal(f.mesh.visible, true);
    assert.equal(f.attached(), true);
    const basis = f.author.basis(binding)!;
    assert.deepEqual(basis.rotation, kind === "world" ? IDENTITY : kind === "relative" ? f.anchor.relativeRotation : f.anchor.rotation);
    if (kind === "relative") assert.equal(basis.scale, 2);
    const start = f.position();
    f.author.drag(true);
    f.mesh.position.fromArray([start[0] + 0.2, start[1], start[2]]);
    const edit = f.author.edit();
    assert.equal(edit?.kind, "world-delta");
    if (edit?.kind === "world-delta") assert.ok(Math.abs(edit.delta[0] - .2) < 1e-10);
  }
});

test("literal hips markers and deltas use the playback host's rest position and height ratio", async () => {
  const f = await fixture(["hips", [.1, .2, .3]]);
  f.author.set(bindGizmo(f.asset.document, 1), f.asset.document.steps[1]);
  assert.deepEqual(f.position(), [.2, 1.4, .6]);
  f.author.drag(true); f.mesh.position.fromArray([.6, 1.4, .6]);
  const edit = f.author.edit(); assert.equal(edit?.kind, "world-delta");
  if (edit?.kind === "world-delta") assert.ok(Math.abs(edit.delta[0] - .2) < 1e-9);
});

test("stage dir helper round-trips absolute angles from the live eye origin; anchor markers detach", async () => {
  const f = await fixture(["look", ["dir", 25, 15]]);
  f.author.set(bindGizmo(f.asset.document, 1), f.asset.document.steps[1]);
  const direction = f.author.edit();
  assert.equal(direction?.kind, "direction");
  if (direction?.kind === "direction") {
    assert.ok(Math.abs(direction.yaw - 25) < 1e-9);
    assert.ok(Math.abs(direction.pitch - 15) < 1e-9);
  }
  for (const slot of ["target", "pole"] as const) {
    const g = await fixture(slot === "target" ? ["look", ["pos_of", "head"]]
      : ["ik", "hand_l", ["pos_of", "hand_l"], { pole: ["pos_of", "head"] }]);
    g.author.set(bindGizmo(g.asset.document, 1, slot), g.asset.document.steps[1]);
    assert.equal(g.mesh.visible, true);
    assert.equal(g.attached(), false);
    assert.equal(g.author.edit(), undefined);
    g.author.set(null);
    assert.equal(g.author.enabled(), false);
  }
});
