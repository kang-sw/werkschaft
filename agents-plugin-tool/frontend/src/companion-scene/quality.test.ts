import assert from "node:assert/strict";
import test from "node:test";
import { QUALITY, pixelRatio, reflectionSize, createShadowInvalidator } from "./quality.ts";

test("quality budgets bound DPR, bloom, shadows and half-resolution reflections", () => {
  for (const [q,dpr,bloom,cascades,cap] of [
    ["low",1,0,[512],0],["balanced",1.5,4,[1024,512],512],["high",2,6,[2048,1024],1024],
  ] as const) {
    assert.equal(pixelRatio(4,q),dpr); assert.equal(QUALITY[q].bloom,bloom); assert.deepEqual(QUALITY[q].cascades,cascades);
    assert.equal(pixelRatio(NaN,q),1); assert.equal(pixelRatio(0.75,q),0.75);
    for (const [w,h] of [[480,560],[8000,6000],[1,1],[NaN,Infinity]]) {
      const r = reflectionSize(w!,h!,q);
      if (!cap) assert.equal(r,null);
      else { assert.ok(r); assert.ok(r.width <= cap && r.height <= cap); assert.ok(r.width >= 1 && r.height >= 1); }
    }
  }
  assert.deepEqual(reflectionSize(480,560,"balanced"),{width:240,height:280});
});
test("static shadow invalidation uses last rendered sun, two degrees, and horizon crossings", () => {
  const gate = createShadowInvalidator(), r = Math.PI / 180;
  const sun = (angle: number) => ({ x: Math.sin(angle*r), y: Math.cos(angle*r), z: 0 });
  assert.equal(gate.shouldRender(sun(0)),true,"mount");
  for (let i = 0; i < 1000; i++) assert.equal(gate.shouldRender(sun(0)),false,"steady tick");
  assert.equal(gate.shouldRender(sun(1.999)),false);
  assert.equal(gate.shouldRender(sun(2)),true);
  assert.equal(gate.shouldRender(sun(3.99)),false,"relative to last render");
  assert.equal(gate.shouldRender(sun(4.001)),true);
  for (const reason of ["tod change","quality change","context restore"]) {
    gate.invalidate(); assert.equal(gate.shouldRender(sun(4.001)),true,reason);
    assert.equal(gate.shouldRender(sun(4.001)),false);
  }
  const horizon = createShadowInvalidator();
  assert.equal(horizon.shouldRender({x:1,y:0.02001,z:0}),true);
  assert.equal(horizon.shouldRender({x:1,y:0.02,z:0}),false,"at horizon: no draws");
  assert.equal(horizon.shouldRender({x:1,y:0.02001,z:0}),true,"tiny upward crossing");
  assert.equal(horizon.shouldRender({x:1,y:-0.1,z:0}),false);
  horizon.invalidate(); assert.equal(horizon.shouldRender({x:1,y:-0.1,z:0}),false);
});
