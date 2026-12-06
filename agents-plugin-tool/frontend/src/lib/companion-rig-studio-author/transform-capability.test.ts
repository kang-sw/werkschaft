import assert from "node:assert/strict";
import { test } from "node:test";
import { validateClipV2 } from "../companion-clip-v2/validate.ts";
import { boneTransformCapability, cueTransformCapability } from "./transform-capability.ts";
function doc(step: unknown[]) {
  return validateClipV2(JSON.stringify({ schema: "ws-companion-clip/v2", key: "caps", dur: 1, steps: [["at",0],step] })).document;
}
test("cue translation and rotation capabilities are independent with localized reasons", () => {
  const captured = cueTransformCapability(doc(["prop","phone",["detach"]]),1,"target",false);
  assert.equal(captured.translate, false); assert.equal(captured.rotate, true);
  assert.ok(captured.translateReason?.endsWith("translate_readonly"));
  const look = cueTransformCapability(doc(["look",["pos_of","head"]]),1,"target",false);
  assert.ok(look.translateReason?.endsWith("anchor_readonly"));
  assert.ok(look.rotateReason?.endsWith("rotate_unsupported"));
  const ik = doc(["ik","hand_r",["rel","hips",0,1,0],{ pole: ["pos_of","head"] }]);
  const pole = cueTransformCapability(ik,1,"pole",false);
  assert.ok(pole.translateReason?.endsWith("anchor_readonly"));
  assert.ok(pole.rotateReason?.endsWith("rotate_pole"));
  assert.deepEqual(cueTransformCapability(ik,1,"target",false), { translate: true, rotate: true });
  const locked = cueTransformCapability(ik,1,"target",true);
  assert.equal(locked.translate, false); assert.equal(locked.rotate, false);
  assert.ok(locked.rotateReason?.endsWith("clip_readonly"));
});
test("FK bones rotate, hips can also translate, read-only overrides both", () => {
  assert.deepEqual(boneTransformCapability("hips",false), { translate: true, rotate: true });
  const head = boneTransformCapability("head",false);
  assert.equal(head.translate,false); assert.equal(head.rotate,true);
  assert.ok(head.translateReason?.endsWith("fk_rotate_only"));
  assert.equal(boneTransformCapability("hips",true).rotate,false);
});
