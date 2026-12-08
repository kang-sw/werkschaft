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
function fixture() {
  const stage = Object.assign(new EventTarget(), {
    clientWidth: 200, clientHeight: 200,
    getBoundingClientRect: () => ({ left: 0, top: 0, width: 200, height: 200 }),
    setPointerCapture: () => {},
  });
  const img = Object.assign(new EventTarget(), { hidden: false, offsetWidth: 200, offsetHeight: 200, style: { transform: "" } });
  let actual = false;
  const g = lightboxGestures(stage as unknown as HTMLElement, img as unknown as HTMLImageElement, v => { actual = v; });
  const pointer = (type: string, id: number, x: number, y = 100) => fire(stage, type, { pointerId: id, clientX: x, clientY: y, button: 0 });
  return { stage, img, g, pointer, actual: () => actual };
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


test("touch double tap toggles once and synthetic clicks cannot toggle it again", () => {
  const f = fixture();
  function tap(time: number) {
    fire(f.stage, "pointerdown", { pointerId: 1, pointerType: "touch", button: 0, clientX: 100, clientY: 100 });
    const up = Object.assign(new Event("pointerup"), { pointerId: 1, pointerType: "touch" });
    Object.defineProperties(up, { target: { value: f.img }, timeStamp: { value: time } });
    f.stage.dispatchEvent(up);
    fire(f.img, "click", { detail: 1 });
  }
  tap(100); assert.equal(f.actual(), false);
  tap(250); assert.equal(f.actual(), true);
  tap(1000); tap(1200); assert.equal(f.actual(), false);
});
test("mouse double click sequence toggles once; new viewer begins fitted", () => {
  const f = fixture();
  fire(f.img, "click", { detail: 1 }); fire(f.img, "click", { detail: 2 });
  fire(f.stage, "dblclick"); assert.equal(f.actual(), true);
  f.g.destroy(); assert.equal(f.img.style.transform, "translate(0px, 0px) scale(1)");
  assert.equal(fixture().img.style.transform, "translate(0px, 0px) scale(1)");
});
