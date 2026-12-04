import assert from "node:assert/strict";
import { test } from "node:test";
import { applyCameraTransform, cameraTransform, cleanPreviewRasterHints, settleCamera } from "./camera-render.ts";

test("render offsets snap to device pixels without rounding logical zoom", () => {
  for (const [dpr, x, y] of [[1, 10, -4], [1.25, 10.4, -4], [1.5, 10, -4], [2, 10, -4.5]]) {
    assert.equal(cameraTransform(10.17, -4.26, 1.234567, dpr!), `translate(${x}px, ${y}px) scale(1.234567)`);
  }
  assert.equal(cameraTransform(0.5, 0.5, 1, 0), "translate(1px, 1px) scale(1)");
});

function element(children: HTMLElement[] = []) {
  const classes = new Set(["wsv-cam-anim", "node-active"]);
  const hints = new Set(["will-change", "fill"]);
  const el = {
    classList: { remove: (name: string) => classes.delete(name) },
    style: { removeProperty: (name: string) => hints.delete(name) },
    getAnimations: () => [],
    querySelectorAll: () => children
  } as unknown as HTMLElement;
  return { el, classes, hints };
}

test("preview cleanup removes copied layer hints throughout SVG and preserves highlighting", () => {
  const svg = element(), world = element([svg.el]);
  cleanPreviewRasterHints(world.el);
  for (const node of [world, svg]) {
    assert.equal(node.hints.has("will-change"), false);
    assert.equal(node.classes.has("wsv-cam-anim"), false);
    assert.equal(node.classes.has("node-active"), true);
    assert.equal(node.hints.has("fill"), true);
  }
});

test("settle releases only the camera transform transition and preserves geometry", () => {
  const world = element(), child = element();
  settleCamera(world.el, child.el, "transform");
  settleCamera(world.el, world.el, "opacity");
  assert.equal(world.classes.has("wsv-cam-anim"), true);
  settleCamera(world.el, world.el, "transform");
  assert.equal(world.classes.has("wsv-cam-anim"), false);
  assert.equal(world.classes.has("node-active"), true);
  assert.doesNotMatch(cameraTransform(1, 2, 2.4, 2), /3d/);
});


test("obsolete cancellation preserves a replacement transition", () => {
  const world = element();
  world.el.getAnimations = () => [{ transitionProperty: "transform", playState: "running" } as unknown as Animation];
  settleCamera(world.el, world.el, "transform");
  assert.equal(world.classes.has("wsv-cam-anim"), true);
  world.el.getAnimations = () => [];
  settleCamera(world.el, world.el, "transform");
  assert.equal(world.classes.has("wsv-cam-anim"), false);
});

test("fractional DPR no-op releases eligibility without waiting for an event", () => {
  const world = element();
  const transform = cameraTransform(10.1, 20.1, 1, 1.25);
  world.el.style.transform = transform;
  applyCameraTransform(world.el, cameraTransform(10.2, 20.2, 1, 1.25), true);
  assert.equal(world.classes.has("wsv-cam-anim"), false);
});
