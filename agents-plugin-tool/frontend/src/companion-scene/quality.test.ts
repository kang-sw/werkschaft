import assert from "node:assert/strict";
import test from "node:test";
import { QUALITY, pixelRatio, reflectionSize, createShadowInvalidator, backingScissor, createReflectionGate } from "./quality.ts";

test("quality budgets bound DPR, bloom, shadows and half-resolution reflections", () => {
  for (const [q,dpr,bloom,cascades,cap] of [
    ["low",1,0,[512],0],["balanced",1.25,3,[1024,512],512],["high",2,6,[2048,1024],1024],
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
test("balanced trims MSAA and reflection cadence while high keeps full fidelity", () => {
  assert.deepEqual([QUALITY.balanced.msaa,QUALITY.balanced.reflectionEvery],[2,3]);
  assert.deepEqual([QUALITY.high.msaa,QUALITY.high.reflectionEvery,QUALITY.high.dpr,QUALITY.high.bloom],[4,1,2,6]);
});
test("backingScissor converts the visible top-left slice to bottom-left backing rows", () => {
  assert.equal(backingScissor(null,1.25,300,400),null);
  assert.equal(backingScissor({x:0,y:0,w:240,h:320},1.25,300,400),null,"full coverage draws everything");
  // Bay 240x320 CSS at pr 1.25 => 300x400; the top 100 CSS px scrolled off.
  assert.deepEqual(backingScissor({x:0,y:100,w:240,h:220},1.25,300,400),{empty:false,x:0,bottom:0,w:300,h:275});
  // Bottom 100 CSS px clipped: GL origin keeps the clipped part at the top of the buffer.
  assert.deepEqual(backingScissor({x:0,y:0,w:240,h:220},1.25,300,400),{empty:false,x:0,bottom:125,w:300,h:275});
  // The margin widens the slice but never past the buffer.
  assert.deepEqual(backingScissor({x:0,y:0,w:240,h:220},1.25,300,400,32),{empty:false,x:0,bottom:85,w:300,h:315});
  assert.equal(backingScissor({x:0,y:50,w:240,h:0},1.25,300,400)?.empty,true,"zero rows skip the draw");
});
test("backingScissor at fractional DPR 1.25 rounds outward on partially scrolled-off top and bottom edges", () => {
  // Top edge cut at a fractional row: floor keeps the partial row (125.375 -> 125).
  assert.deepEqual(backingScissor({x:0,y:100.3,w:240,h:219.7},1.25,300,400),{empty:false,x:0,bottom:0,w:300,h:275});
  // Bottom edge cut: ceil keeps the partial row (274.625 -> 275), GL origin counts from the buffer bottom.
  assert.deepEqual(backingScissor({x:0,y:0,w:240,h:219.7},1.25,300,400),{empty:false,x:0,bottom:125,w:300,h:275});
  // Both edges cut, with and without the 64px overscan (80 backing px, clamped to the buffer).
  assert.deepEqual(backingScissor({x:0,y:10.3,w:240,h:200.2},1.25,300,400),{empty:false,x:0,bottom:136,w:300,h:252});
  assert.deepEqual(backingScissor({x:0,y:10.3,w:240,h:200.2},1.25,300,400,64),{empty:false,x:0,bottom:56,w:300,h:344});
});
test("reflection gate refreshes every Nth draw and immediately on movement", () => {
  const gate=createReflectionGate();
  assert.deepEqual([false,false,false,false,false,false,false].map(() => gate.shouldRender(3,false)),[true,false,false,true,false,false,true]);
  assert.equal(gate.shouldRender(3,true),true,"movement refreshes at once");
  assert.equal(gate.shouldRender(3,false),false);
  assert.deepEqual([1,2,3].map(() => gate.shouldRender(1,false)),[true,true,true],"high refreshes every draw");
  gate.reset(); assert.equal(gate.shouldRender(3,false),true,"reset forces the next refresh");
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
