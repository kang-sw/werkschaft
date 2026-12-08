import assert from "node:assert/strict";
import test from "node:test";
import { installZoomGuard } from "./ui-zoom-guard.ts";
import { lightboxGestures } from "./ui-lightbox-gestures.ts";

function fire(node: EventTarget, type: string, props: object = {}) {
  const e = Object.assign(new Event(type, { cancelable: true }), props);
  node.dispatchEvent(e); return e;
}
test("shell blocks Safari gestures and ctrl wheel, exempts stage, and disposes", () => {
  const doc = new EventTarget();
  const stop = installZoomGuard(doc as Document);
  for (const type of ["gesturestart", "gesturechange", "gestureend", "wheel"]) {
    assert.equal(fire(doc, type, { ctrlKey: true }).defaultPrevented, true);
    const e = new Event(type, { cancelable: true });
    Object.defineProperty(e, "target", { value: { closest: () => ({}) } });
    doc.dispatchEvent(e); assert.equal(e.defaultPrevented, false);
  }
  assert.equal(fire(doc, "wheel", { ctrlKey: false }).defaultPrevented, false);
  stop(); assert.equal(fire(doc, "gesturestart").defaultPrevented, false);
});
function fixture(nativeWidth = 0, nativeHeight = 0, fitWidth = 200, fitHeight = 200) {
  const captured = new Set<number>();
  const implicit = new Set<number>();
  const stage = Object.assign(new EventTarget(), {
    clientWidth: 200, clientHeight: 200,
    getBoundingClientRect: () => ({ left: 0, top: 0, width: 200, height: 200 }),
    setPointerCapture: (id: number) => {
      captured.add(id);
      if (implicit.delete(id)) {
        const lost = Object.assign(new Event("lostpointercapture"), { pointerId: id });
        Object.defineProperty(lost, "target", { value: img });
        stage.dispatchEvent(lost);
      }
    },
    hasPointerCapture: (id: number) => captured.has(id),
    releasePointerCapture: (id: number) => { captured.delete(id); },
  });
  const img = Object.assign(new EventTarget(), { hidden: false, offsetWidth: fitWidth, offsetHeight: fitHeight, naturalWidth: nativeWidth, naturalHeight: nativeHeight, style: { transform: "" } });
  let actual = false;
  const g = lightboxGestures(stage as unknown as HTMLElement, img as unknown as HTMLImageElement, v => { actual = v; });
  const pointer = (type: string, id: number, x: number, y = 100) => fire(stage, type, { pointerId: id, clientX: x, clientY: y, button: 0 });
  let closed = 0, clickTarget: EventTarget = stage;
  stage.addEventListener("click", e => { if (e.target === stage) closed++; });
  function dispatch(type: string, target: EventTarget, time: number, pointerType = "mouse", x = 100) {
    // Model bubbling and capture retargeting, including the generated click target.
    if (type === "pointerdown" && pointerType === "touch" && target === img) implicit.add(1);
    const retargeted = captured.has(1) ? stage : target;
    if (type === "pointerup") clickTarget = retargeted;
    if (type === "click") target = clickTarget;
    else target = retargeted;
    const e = Object.assign(new Event(type, { cancelable: true }), {
      pointerId: 1, pointerType, button: 0, clientX: x, clientY: 100, detail: 1,
    });
    Object.defineProperties(e, { target: { value: target }, timeStamp: { value: time } });
    if (type === "click" && target === img) img.dispatchEvent(e);
    stage.dispatchEvent(e);
    return e;
  }
  return { stage, img, g, pointer, dispatch, captured, closed: () => closed, actual: () => actual };
}
test("pinch uses midpoint, pans with remaining finger, clamps and resets", () => {
  const f = fixture();
  f.pointer("pointerdown", 1, 50); f.pointer("pointerdown", 2, 150);
  f.pointer("pointermove", 2, 250);
  assert.match(f.img.style.transform, /scale\(2\)/); assert.equal(f.actual(), true);
  f.pointer("pointerup", 2, 250); f.pointer("pointermove", 1, 30);
  assert.match(f.img.style.transform, /translate\(30px, 0px\)/);
  f.pointer("pointerup", 1, 30);
  assert.equal(fire(f.stage, "click").defaultPrevented, true);
  f.g.reset(); assert.equal(f.img.style.transform, "translate(0px, 0px) scale(1)");
  f.g.toggle(); assert.equal(f.actual(), true); f.g.toggle(); assert.equal(f.actual(), false);
  f.g.destroy(); fire(f.stage, "wheel", { deltaY: -100, deltaMode: 0, clientX: 100, clientY: 100 });
  assert.equal(f.img.style.transform, "translate(0px, 0px) scale(1)");
});
test("wheel zoom stays under cursor and clamps 1–5", () => {
  const f = fixture();
  const wheel = (deltaY: number) => fire(f.stage, "wheel", { deltaY, deltaMode: 0, ctrlKey: true, clientX: 150, clientY: 100 });
  assert.equal(wheel(-1000).defaultPrevented, true);
  assert.equal(f.img.style.transform, "translate(-200px, 0px) scale(5)");
  wheel(1000); assert.equal(f.img.style.transform, "translate(0px, 0px) scale(1)");
});


test("stationary image click toggles without closing; backdrop click closes", () => {
  const f = fixture();
  f.dispatch("pointerdown", f.img, 100);
  assert.equal(f.captured.size, 0);
  f.dispatch("pointerup", f.img, 110); f.dispatch("click", f.img, 110);
  assert.equal(f.actual(), true); assert.equal(f.closed(), 0);
  f.dispatch("pointerdown", f.stage, 200);
  f.dispatch("pointerup", f.stage, 210); f.dispatch("click", f.stage, 210);
  assert.equal(f.closed(), 1);
  f.dispatch("pointerdown", f.stage, 300, "touch");
  f.dispatch("pointerup", f.stage, 310, "touch"); f.dispatch("click", f.stage, 310, "touch");
  assert.equal(f.closed(), 2);
});
test("touch double tap toggles once with realistic capture retargeting", () => {
  const f = fixture();
  function tap(time: number) {
    f.dispatch("pointerdown", f.img, time, "touch");
    f.dispatch("pointerup", f.img, time + 10, "touch");
    f.dispatch("click", f.img, time + 10, "touch");
  }
  tap(100); assert.equal(f.actual(), false);
  tap(250); assert.equal(f.actual(), true);
  tap(1000); tap(1200); assert.equal(f.actual(), false);
  assert.equal(f.closed(), 0);
});
test("captured pan and pinch release on backdrop never close", () => {
  const f = fixture(); f.g.toggle();
  f.dispatch("pointerdown", f.img, 100);
  f.dispatch("pointermove", f.img, 120, "mouse", 130);
  assert.equal(f.captured.has(1), true);
  f.dispatch("pointerup", f.stage, 130); f.dispatch("click", f.stage, 130);
  assert.equal(f.closed(), 0);
  f.dispatch("pointerdown", f.img, 200, "touch");
  f.pointer("pointerdown", 2, 150);
  assert.equal(f.captured.has(1), true);
  f.pointer("pointerup", 2, 150);
  f.dispatch("pointerup", f.stage, 230, "touch"); f.dispatch("click", f.stage, 230, "touch");
  assert.equal(f.closed(), 0);
});
test("original size respects native pixels and extends gesture limits", () => {
  const f = fixture(2400, 1200, 300, 150);
  f.g.toggle(); assert.equal(f.img.style.transform, "translate(0px, 0px) scale(8)");
  f.g.toggle(); assert.equal(f.actual(), false);
  fire(f.stage, "wheel", { deltaY: -10000, deltaMode: 0, clientX: 100, clientY: 100 });
  assert.match(f.img.style.transform, /scale[(]8[)]/);
  f.g.reset(); f.pointer("pointerdown", 1, 50); f.pointer("pointerdown", 2, 150);
  f.pointer("pointermove", 2, 5000); assert.match(f.img.style.transform, /scale[(]8[)]/);
  const small = fixture(200, 150, 200, 150);
  small.g.toggle(); assert.equal(small.img.style.transform, "translate(0px, 0px) scale(1)");
});
test("mouse double click sequence toggles once; new viewer begins fitted", () => {
  const f = fixture();
  fire(f.img, "click", { detail: 1 }); fire(f.img, "click", { detail: 2 });
  fire(f.stage, "dblclick"); assert.equal(f.actual(), true);
  f.g.destroy(); assert.equal(f.img.style.transform, "translate(0px, 0px) scale(1)");
  assert.equal(fixture().img.style.transform, "translate(0px, 0px) scale(1)");
});


test("transferring implicit image capture keeps touch pan and pinch pointers alive", () => {
  const f = fixture(); f.g.toggle();
  f.dispatch("pointerdown", f.img, 100, "touch");
  f.dispatch("pointermove", f.img, 120, "touch", 120);
  f.dispatch("pointermove", f.img, 130, "touch", 140);
  assert.equal(f.img.style.transform, "translate(40px, 0px) scale(2)");
  f.dispatch("pointerup", f.stage, 140, "touch");
  f.g.reset();
  f.dispatch("pointerdown", f.img, 200, "touch", 50);
  f.pointer("pointerdown", 2, 150);
  f.pointer("pointermove", 2, 250);
  assert.match(f.img.style.transform, /scale[(]2[)]/);
  f.dispatch("pointermove", f.stage, 230, "touch", 0);
  assert.match(f.img.style.transform, /scale[(]2.5[)]/);
  f.dispatch("pointercancel", f.stage, 240, "touch");
  f.pointer("pointercancel", 2, 250);
  const final = f.img.style.transform;
  f.dispatch("pointermove", f.stage, 250, "touch", -50);
  assert.equal(f.img.style.transform, final);
});
