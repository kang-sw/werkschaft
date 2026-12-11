import assert from "node:assert/strict";
import { test } from "node:test";
import { rotate } from "../companion-clip-v2/math.ts";
import type { Quat, Vec3 } from "../companion-clip-v2/math.ts";
import { FINGERS } from "./fk-baseline.ts";
import type { Side } from "./fk-baseline.ts";
import { palmTilt, palmRoll, rollAxis, extensionHandle, worldPerPixel } from "./limb-handle-math.ts";
import type { LimbHandle, LimbHandleId, LimbState, LimbTarget, LimbTransactionController } from "./limb-transaction.ts";
import { createLimbViewport } from "./limb-viewport.ts";
import type { LimbPick, LimbViewportOptions } from "./limb-viewport.ts";

const near = (a: readonly number[], b: readonly number[], eps = 1e-6) =>
  assert.ok(a.every((v, i) => Math.abs(v - b[i]!) < eps), `${JSON.stringify(a)} ≉ ${JSON.stringify(b)}`);

class V3 {
  x: number; y: number; z: number;
  constructor(x = 0, y = 0, z = 0) { this.x = x; this.y = y; this.z = z; }
  set(x: number, y: number, z: number) { this.x = x; this.y = y; this.z = z; return this; }
  copy(v: V3) { return this.set(v.x, v.y, v.z); }
  fromArray(a: readonly number[]) { return this.set(a[0]!, a[1]!, a[2]!); }
  /** Fake view matrix: a camera on +Z at `tz` looking down −Z. */
  applyMatrix4(m: { tz: number }) { this.z -= m.tz; return this; }
}
class Obj {
  name = ""; visible = true; renderOrder = 0; userData: Record<string, unknown> = {};
  parent: Obj | undefined; children: Obj[] = [];
  position = new V3(); rotation: readonly number[] = [0, 0, 0, 1];
  quaternion = { fromArray: (a: readonly number[]) => { this.rotation = [...a]; } };
  scale = { x: 1, setScalar(s: number) { this.x = s; } };
  geometry = { setFromPoints() {} };
  constructor(..._args: unknown[]) {}
  add(...o: Obj[]) { for (const c of o) { c.parent = this; this.children.push(c); } }
  remove(...o: Obj[]) { this.children = this.children.filter(c => !o.includes(c)); }
  updateMatrixWorld() {}
  /** Rotation-free world transform; enough for identity-rotated palm frames. */
  getWorldPosition(out: V3) {
    let p: Vec3 = [this.position.x, this.position.y, this.position.z];
    for (let n = this.parent; n; n = n.parent) p = [n.position.x + n.scale.x * p[0], n.position.y + n.scale.x * p[1], n.position.z + n.scale.x * p[2]];
    return out.set(...p);
  }
  shownChain() { for (let n: Obj | undefined = this; n; n = n.parent) if (!n.visible) return false; return true; }
}
class Thing { constructor(..._args: unknown[]) {} setFromPoints() {} }
const fakeThree = {
  Group: Obj, Mesh: Obj, Line: Obj, BufferGeometry: Thing, SphereGeometry: Thing, OctahedronGeometry: Thing, TorusGeometry: Thing,
  MeshBasicMaterial: Thing, LineBasicMaterial: Thing, LineDashedMaterial: Thing, Vector3: V3,
};

/** Ray picker over point-like meshes: nearest visible mesh within 2 cm of the ray. */
function raycaster(origin: Vec3, direction: Vec3) {
  return {
    ray: { origin: new V3(...origin), direction: new V3(...direction) },
    intersectObjects(objects: Obj[]) {
      return objects.filter(o => o.shownChain()).map(object => {
        const w = object.getWorldPosition(new V3()), rel = [w.x - origin[0], w.y - origin[1], w.z - origin[2]] as Vec3;
        const t = rel[0] * direction[0] + rel[1] * direction[1] + rel[2] * direction[2];
        const off = rel.map((v, i) => v - t * direction[i]!), distance = Math.hypot(...off);
        return { object, distance, t };
      }).filter(h => h.distance < .02).sort((a, b) => a.t - b.t);
    },
  };
}
const front = (p: Vec3) => raycaster([p[0], p[1], 5], [0, 0, -1]);
const above = (p: Vec3) => raycaster([p[0], 5, p[2]], [0, -1, 0]);
const side = (p: Vec3) => raycaster([5, p[1], p[2]], [-1, 0, 0]);
const camera = (forward: Vec3) => ({ matrixWorldInverse: { tz: 5 }, fov: 50, getWorldDirection: (out: V3) => out.set(...forward) });

function arm(s: Side): LimbHandle[] {
  const k = s === "left" ? 1 : -1, x = (v: number) => k * v, base = { side: s, owner: "transient" as const, suspended: false, available: true };
  const shoulder: Vec3 = [x(.2), 1.4, 0], elbow: Vec3 = [x(.45), 1.4, -.05], wrist: Vec3 = [x(.7), 1.4, 0];
  return [
    { ...base, id: `wrist:${s}`, kind: "wrist", position: wrist },
    { ...base, id: `elbow:${s}`, kind: "elbow", position: [x(.45), 1.4, -.4], elbow, shoulder },
    { ...base, id: `swivel:${s}`, kind: "swivel", position: elbow, elbow, shoulder },
    { ...base, id: `palm:${s}`, kind: "palm", physicalWrist: wrist, position: wrist, rotation: [0, 0, 0, 1], elbow: [x(.45), 1.4, 0] },
    ...FINGERS.map((finger, i): LimbHandle => ({ ...base, id: `tip:${s}:${finger}`, kind: "fingertip", finger, position: [x(.8), 1.2 + i * .05, 0] })),
  ];
}
function fakeLimbs(owner: "transient" | "cue" = "transient", offset = false) {
  const calls: unknown[][] = [], listeners = new Set<() => void>();
  let focus: Side | null = null, handFocus: Side | null = null, fingers = false;
  const notify = () => { for (const l of listeners) l(); };
  const limbs: LimbTransactionController = {
    state: (): LimbState => ({ focus, handFocus, fingers, autoClavicle: false, autoClavicleApplicable: false,
      handles: [...arm("left"), ...arm("right")].map(h => ({ ...h, position: offset && h.kind === "palm" ? [h.position[0], h.position[1] + .1, h.position[2] + .1] as Vec3 : h.position, owner })), suspendedBones: new Set() }),
    focus(s) { calls.push(["focus", s]); focus = s; notify(); },
    handFocus(s) { calls.push(["handFocus", s]); handFocus = s; notify(); },
    setFingers(on) { fingers = on; notify(); },
    setAutoClavicle() {},
    subscribe(l) { listeners.add(l); return () => listeners.delete(l); },
    begin(id: LimbHandleId) { calls.push(["begin", id]); return true; },
    move(id: LimbHandleId, target: LimbTarget) { calls.push(["move", id, target]); },
    end(commit) { calls.push(["end", commit]); },
    commitAsIKCue: () => false,
  };
  return { limbs, calls, set(f: Side | null, h: Side | null, on: boolean) { focus = f; handFocus = h; fingers = on; notify(); } };
}
function fakeHost() {
  const attrs: Record<string, string> = {};
  const chip = { className: "", hidden: false, title: "", textContent: "", attrs, setAttribute(k: string, v: string) { attrs[k] = v; }, remove() {} };
  return { chip, host: { ownerDocument: { createElement: () => chip }, append() {} } };
}
function setup(threeOverride: Partial<typeof fakeThree> = {}, owner: "transient" | "cue" = "transient", offset = false) {
  const fake = fakeLimbs(owner, offset), group = new Obj(), dom = fakeHost();
  const options = {
    THREE: { ...fakeThree, ...threeOverride }, group, disposables: [], limbs: () => fake.limbs, visible: () => true,
    requestRender() {}, host: () => dom.host,
  } as unknown as LimbViewportOptions;
  return { ...fake, view: createLimbViewport(options), dom, group };
}
const moves = (calls: unknown[][]) => calls.filter(c => c[0] === "move").map(c => c[2] as LimbTarget);
const pickOf = (id: LimbHandleId, part: LimbPick["part"], s: Side): LimbPick => ({ id, part, side: s });

test("a THREE build missing a handle constructor yields no limb layer", () => {
  assert.equal(setup({ TorusGeometry: undefined as never }).view, undefined);
  assert.ok(setup().view);
});

test("without focus both limbs are single dots; a click on a dot focuses that limb", () => {
  const { view, calls } = setup();
  view!.refresh();
  assert.deepEqual(view!.debug().handles.map(h => h.id).sort(), ["wrist:left", "wrist:right"]);
  const p = view!.pick(front([.7, 1.4, 0]));
  assert.deepEqual(p, { id: "wrist:left", part: "dot", side: "left" });
  view!.press(p!, front([.7, 1.4, 0]), camera([0, 0, -1]));
  assert.equal(view!.drag(front([.701, 1.4, 0]), view!.lock(null, false), 2), true, "a sub-threshold press still owns the pointer");
  view!.release(true);
  assert.deepEqual(calls, [["focus", "left"]], "no transaction for a click");
  view!.refresh();
  const parts = view!.debug().handles.map(h => `${h.id}/${h.part}`).sort();
  assert.deepEqual(parts, ["elbow:left/elbow", "palm:left/roll", "palm:left/roll", "palm:left/tilt", "swivel:left/swivel", "wrist:left/wrist", "wrist:right/dot"]);
});

test("fingertips appear only with hand focus on the focused arm and fingers on", () => {
  const { view, set } = setup();
  set("left", null, true);
  view!.refresh();
  assert.equal(view!.debug().handles.filter(h => h.part === "wrist").length, 1);
  assert.equal(view!.debug().handles.filter(h => h.part === "tip").length, 0);
  set("left", "right", true);
  view!.refresh();
  assert.equal(view!.debug().handles.filter(h => h.part === "tip").length, 0);
  set("left", "left", true);
  view!.refresh();
  assert.deepEqual(view!.debug().handles.filter(h => h.part === "tip").map(h => h.id), FINGERS.map(f => `tip:left:${f}`));
  assert.deepEqual(view!.pick(front([.8, 1.25, 0])), { id: "tip:left:index", part: "tip", side: "left" });
});

test("wrist drag is a camera-plane transaction honoring held axis locks, with a status chip", () => {
  const { view, calls, set, dom } = setup();
  set("left", null, false);
  const p = view!.pick(front([.7, 1.4, 0]))!;
  assert.equal(p.part, "wrist");
  view!.press(p, front([.7, 1.4, 0]), camera([0, 0, -1]));
  view!.drag(front([.75, 1.45, 0]), view!.lock(null, false), 8);
  view!.drag(front([.75, 1.45, 0]), view!.lock("x", false), 9);
  assert.equal(dom.chip.attrs["data-lock"], "axis-x");
  assert.equal(dom.chip.attrs["data-handle"], "wrist:left");
  assert.equal(dom.chip.hidden, false);
  view!.release(true);
  assert.deepEqual(calls[0], ["begin", "wrist:left"]);
  const [free, locked] = moves(calls);
  near(free!.position!, [.75, 1.45, 0]);
  near(locked!.position!, [.75, 1.4, 0]);
  assert.deepEqual(calls.at(-1), ["end", true]);
  assert.equal(dom.chip.hidden, true);
});

test("the extension handle moves the pole by the dragged delta from its displaced anchor", () => {
  const { view, calls, set } = setup();
  set("left", null, false);
  const h = extensionHandle([.45, 1.4, -.4], [.45, 1.4, -.05], [.2, 1.4, 0], [.7, 1.4, 0]);
  const p = view!.pick(above(h))!;
  assert.deepEqual(p, { id: "elbow:left", part: "elbow", side: "left" });
  view!.press(p, above(h), camera([0, -1, 0]));
  view!.drag(above([h[0] + .1, 0, h[2] - .05]), view!.lock(null, false), 10);
  view!.release(false);
  near(moves(calls)[0]!.position!, [.55, 1.4, -.45]);
  assert.deepEqual(calls.at(-1), ["end", false], "cancel rolls the transaction back");
});

test("the swivel ring sends the swept angle, accumulating past ±π", () => {
  const { view, calls, set } = setup();
  set("left", null, false);
  view!.refresh();
  view!.press(pickOf("swivel:left", "swivel", "left"), side([.45, 1.4, -.15]), camera([-1, 0, 0]));
  view!.drag(side([.45, 1.5, -.05]), view!.lock(null, false), 10);
  view!.drag(side([.45, 1.4, .05]), view!.lock(null, false), 10);
  view!.drag(side([.45, 1.3, -.05]), view!.lock(null, false), 10);
  view!.release(true);
  const angles = moves(calls).map(m => m.angle!);
  near(angles, [Math.PI / 2, Math.PI, 3 * Math.PI / 2]);
});

test("palm handlebar: the knob tilts and the crossbar rolls the hand rotation", () => {
  const { view, calls, set } = setup();
  set("left", null, false);
  view!.refresh();
  const tilt = view!.pick(side([.7, 2.4, 0]))!;
  assert.deepEqual(tilt, { id: "palm:left", part: "tilt", side: "left" });
  view!.press(tilt, front([.7, 2.4, 0]), camera([0, 0, -1]));
  view!.drag(front([1.7, 1.4, 0]), view!.lock(null, false), 10);
  view!.release(true);
  near(moves(calls)[0]!.rotation!, palmTilt([0, 0, 0, 1], [1, -1, 0], [0, 0, -1], 1));

  calls.length = 0;
  const roll = view!.pick(side([.7, 2.4, .5]))!;
  assert.deepEqual(roll, { id: "palm:left", part: "roll", side: "left" });
  view!.press(roll, side([.7, 2.4, .5]), camera([-1, 0, 0]));
  const theta = .6, c = Math.cos(theta), s = Math.sin(theta);
  view!.drag(side([.7, 1.4 + c - .5 * s, s + .5 * c]), view!.lock(null, false), 10);
  view!.release(true);
  near(rotate([0, 1, 0], moves(calls)[0]!.rotation as Quat), [0, c, s]);
  assert.deepEqual(calls[0], ["begin", "palm:left"]);
});

test("clicking the palm handlebar without travel sets hand focus", () => {
  const { view, calls, set } = setup();
  set("left", null, false);
  view!.press(pickOf("palm:left", "tilt", "left"), front([.7, 2.4, 0]), camera([0, 0, -1]));
  view!.release(true);
  assert.deepEqual(calls, [["handFocus", "left"]]);
});

test("handles are screen-constant for the camera about to render", () => {
  const { view, set, group } = setup();
  set("left", null, false);
  const cam = camera([0, 0, -1]);
  view!.setRenderCamera(cam as never, 600);
  const meshes = group.children[0]!.children.filter(o => o.userData.gizmo === "limb" && o.visible);
  const at = (x: number, y: number, z: number) => meshes.find(o => o.position.x === x && o.position.y === y && o.position.z === z);
  near([at(.7, 1.4, 0)!.scale.x], [16 * worldPerPixel(cam, 5, 600)], 1e-12);
  near([at(-.7, 1.4, 0)!.scale.x], [11 * worldPerPixel(cam, 5, 600)], 1e-12);
  near([at(.45, 1.4, -.05)!.scale.x], [30 * worldPerPixel(cam, 5.05, 600)], 1e-12);
  view!.setRenderCamera(cam as never, 300);
  near([at(.7, 1.4, 0)!.scale.x], [16 * worldPerPixel(cam, 5, 300)], 1e-12);
});

for (const owner of ["transient", "cue"] as const) for (const hand of ["left", "right"] as const) {
  test("head-on viewport trackball returns to press: " + hand + owner, () => {
    const { view, calls, set } = setup({}, owner);
    set(hand, hand, false);
    view!.refresh();
    const x = hand === "left" ? .7 : -.7;
    const press = side([x, 2.4, 0]);
    view!.press(pickOf(`palm:${hand}`, "tilt", hand), press, camera([-1, 0, 0]));
    for (const p of [[x, 2.4, .2], [x, 2.6, 0], [x, 2.4, 0]] as Vec3[]) view!.drag(side(p), view!.lock(null, false), 10);
    const rotations = moves(calls).map(m => m.rotation!);
    near(rotations[0]!, palmTilt([0, 0, 0, 1], [0, 0, .2], [-1, 0, 0], 1));
    near(rotations[1]!, palmTilt([0, 0, 0, 1], [0, .2, 0], [-1, 0, 0], 1));
    assert.deepEqual(rotations[2], [0, 0, 0, 1]);
    for (let i = 0; i <= 400; i++) view!.drag(side([x, 2.4 - i / 100, 0]), view!.lock(null, false), 10);
    const crossing = moves(calls).slice(3).map(m => m.rotation!);
    for (let i = 1; i < crossing.length; i++) {
      const q = crossing[i]!, previous = crossing[i - 1]!;
      const cosine = Math.min(1, Math.abs(q.reduce((sum, v, j) => sum + v * previous[j]!, 0)));
      assert.ok(2 * Math.acos(cosine) <= .010001);
      assert.ok(q[3] >= -1e-12, "trackball sweep stays at most pi");
    }
  });
  for (const part of ["roll", "swivel"] as const) test("undefined ring press defers reference: " + hand + part + owner, () => {
    const { view, calls, set } = setup({}, owner);
    set(hand, hand, false);
    view!.refresh();
    const x = (hand === "left" ? 1 : -1) * (part === "roll" ? .7 : .45);
    const z = part === "roll" ? 0 : -.05;
    const id = `${part === "roll" ? "palm" : "swivel"}:${hand}` as LimbHandleId;
    view!.press(pickOf(id, part, hand), side([x, 1.4, z]), camera([-1, 0, 0]));
    view!.drag(side([x, 1.5, z]), view!.lock(null, false), 10);
    view!.drag(side([x, 1.5, z + .1]), view!.lock(null, false), 10);
    const targets = moves(calls);
    if (part === "roll") near(targets[0]!.rotation!, [0, 0, 0, 1]);
    else assert.equal(targets[0]!.angle, 0);
    if (part === "roll") near(targets[1]!.rotation!, palmRoll([0, 0, 0, 1], [hand === "left" ? 1 : -1, 0, 0], hand === "left" ? Math.PI / 4 : -Math.PI / 4));
    else near([targets[1]!.angle!], [hand === "left" ? Math.PI / 4 : -Math.PI / 4]);
    assert.equal(targets.length, 2);
  });
}

for (const hand of ["left", "right"] as const) for (const part of ["roll", "swivel"] as const) {
  for (const initial of [.08, .02]) test("ring projection remains fixed across grazing threshold " + hand + part + initial, () => {
    const { view, calls, set } = setup();
    set(hand, hand, false); view!.refresh();
    const x = (hand === "left" ? 1 : -1) * (part === "roll" ? .7 : .45);
    const z = part === "roll" ? 0 : -.05;
    const ray = (cos: number) => raycaster([x, 1.6, z + .1], [cos, 0, -Math.sqrt(1 - cos * cos)]);
    const id = `${part === "roll" ? "palm" : "swivel"}:${hand}` as LimbHandleId;
    view!.press(pickOf(id, part, hand), ray(initial), camera([0, 0, -1]));
    for (let i = 0; i <= 60; i++) view!.drag(ray(initial === .08 ? .08 - i * .001 : .02 + i * .001), view!.lock(null, false), 10);
    const targets = moves(calls);
    assert.equal(targets.length, 61);
    for (let i = 1; i < targets.length; i++) {
      if (part === "swivel") assert.ok(Math.abs(targets[i]!.angle! - targets[i - 1]!.angle!) < .01);
      else near(targets[i]!.rotation!, targets[i - 1]!.rotation!, .01);
    }
  });
  test("locked ring projection holds through exact grazing incidence " + hand + part, () => {
    const { view, calls, set } = setup();
    set(hand, hand, false); view!.refresh();
    const x = (hand === "left" ? 1 : -1) * (part === "roll" ? .7 : .45);
    const z = part === "roll" ? 0 : -.05;
    // The origin sits off the ring plane, so rays past grazing would hit it from the far side.
    const ray = (cos: number) => raycaster([x * 1.4, 1.6, z + .1], [cos, 0, -Math.sqrt(1 - cos * cos)]);
    const id = `${part === "roll" ? "palm" : "swivel"}:${hand}` as LimbHandleId;
    const start = hand === "left" ? .3 : -.3;
    view!.press(pickOf(id, part, hand), ray(start), camera([0, 0, -1]));
    // Sweep through ray.axis = 0 (cos ~ 0 for swivel, ~ +-.196 for the tilted roll axis) and back,
    // so both crossing directions are chained in one gesture.
    const step = Math.sign(start) * .0005;
    const sweep = [...Array.from({ length: 1201 }, (_, i) => start - i * step), ...Array.from({ length: 1200 }, (_, i) => -start + (i + 1) * step)];
    for (const cos of sweep) view!.drag(ray(cos), view!.lock(null, false), 10);
    const targets = moves(calls);
    assert.ok(targets.length > 20 && targets.length < sweep.length, "rays past grazing are held, not projected through infinity");
    for (let i = 1; i < targets.length; i++) {
      if (part === "swivel") assert.ok(Math.abs(targets[i]!.angle! - targets[i - 1]!.angle!) < .1, String(i));
      else near(targets[i]!.rotation!, targets[i - 1]!.rotation!, .1);
    }
  });
}

for (const hand of ["left", "right"] as const) test("roll uses wrist minus elbow with an offset MCP " + hand, () => {
  const { view, calls, set, limbs } = setup({}, "cue", true);
  set(hand, hand, false); view!.refresh();
  const palm = limbs.state().handles.find(h => h.id === `palm:${hand}`)!;
  // Simulate tip:index: the cyan effector target differs from the physical wrist.
  const state = limbs.state;
  limbs.state = () => ({ ...state(), handles: state().handles.map(h => h.kind === "wrist"
    ? { ...h, position: [h.position[0], 2, .5] as Vec3 } : h) });
  view!.refresh();
  const axis = rollAxis(palm.physicalWrist!, palm.elbow, palm.position, [0, 1, 0]);
  const [x, y, z] = palm.position;
  view!.press(pickOf(palm.id, "roll", hand), side([x, y + 1, z]), camera([-1, 0, 0]));
  view!.drag(side([x, y + Math.cos(.3), z + Math.sin(.3)]), view!.lock(null, false), 10);
  near(moves(calls)[0]!.rotation!, palmRoll(palm.rotation!, axis, hand === "left" ? .3 : -.3));
});


for (const hand of ["left", "right"] as const) for (const knob of [-1, 1]) {
  test("screen roll viewport crosses projected pivot continuously " + hand + knob, () => {
    const { view, calls, set, limbs } = setup();
    set(hand, hand, false);
    const theta = Math.atan(2) - .01;
    const rotation = [Math.sin(theta / 2), 0, 0, Math.cos(theta / 2)] as const;
    const original = limbs.state;
    limbs.state = () => ({ ...original(), handles: original().handles.map(h =>
      h.kind === "palm" ? { ...h, rotation } : h) });
    view!.refresh();
    const palm = limbs.state().handles.find(h => h.id === `palm:${hand}`)!;
    const [x, y] = palm.position;
    const offsetY = Math.cos(theta) - knob * .5 * Math.sin(theta);
    const ray = (dy: number) => raycaster([x, y + offsetY + dy, 5], [0, 0, -1]);
    view!.press(pickOf(palm.id, "roll", hand), ray(0), camera([0, 0, -1]));
    view!.drag(ray(0), view!.lock(null, false), 0);
    assert.equal(moves(calls).length, 0, "stationary press stays a click");
    const axis: Vec3 = [hand === "left" ? 1 : -1, 0, 0];
    for (let px = 3; px <= 30; px++) {
      view!.drag(ray(-px * .001), view!.lock(null, false), px);
      near(moves(calls).at(-1)!.rotation!, palmRoll(rotation, axis, (hand === "left" ? 1 : -1) * px * .001));
    }
  });
}


for (const knob of [-1, 1]) test("perspective press preserves endpoint roll direction " + knob, () => {
  const { view, calls, set, limbs } = setup();
  set("left", "left", false);
  const theta = .1;
  const rotation: Quat = [Math.sin(theta / 2), 0, 0, Math.cos(theta / 2)];
  const original = limbs.state;
  limbs.state = () => ({ ...original(), handles: original().handles.map(h =>
    h.id === "palm:left" ? { ...h, position: [0, 0, 0] as Vec3, physicalWrist: [0, 0, 0] as Vec3,
      elbow: [-1, 0, 0] as Vec3, rotation } : h) });
  view!.refresh();
  const endpoint = rotate([0, 1, knob * .5], rotation);
  const y = endpoint[1] * 5 / (5 - endpoint[2]);
  const ray = (dy: number) => {
    const v: Vec3 = [0, y + dy, -5], n = Math.hypot(...v);
    return raycaster([0, 0, 5], v.map(x => x / n) as unknown as Vec3);
  };
  view!.press(pickOf("palm:left", "roll", "left"), ray(0), camera([0, 0, -1]));
  view!.drag(ray(0), view!.lock(null, false), 3);
  near(moves(calls).at(-1)!.rotation!, rotation);
  for (let px = 1; px <= 10; px++) {
    view!.drag(ray(-px * .001), view!.lock(null, false), px + 3);
    near(moves(calls).at(-1)!.rotation!, palmRoll(rotation, [1, 0, 0], knob * px * .001));
  }
});
