import { add, scale, sub } from "../companion-clip-v2/math.ts";
import type { Quat, Vec3 } from "../companion-clip-v2/math.ts";
import { swing, unit } from "./ik-geometry.ts";
import { FINGERS } from "./fk-baseline.ts";
import type { Finger, Side } from "./fk-baseline.ts";
import type { LimbHandle, LimbHandleId, LimbState, LimbTransactionController } from "./limb-transaction.ts";
import {
  DRAG_THRESHOLD_PX, beginDrag, dragLock, dragPosition, extensionHandle, limbDisclosure, palmCrossbar, palmRoll,
  palmStem, palmTilt, screenRingDrag, ringAngle, ringMode, rollAxis, ringBasis, swivelBasis, unwrapAngle, worldPerPixel,
} from "./limb-handle-math.ts";
import type { DragLock, DragSession, Ray, SwivelBasis } from "./limb-handle-math.ts";
import { studioText } from "./inspector.ts";

interface V3 {
  x: number; y: number; z: number;
  set(x: number, y: number, z: number): V3; copy(v: V3): V3; fromArray(a: readonly number[]): V3;
  applyMatrix4(m: unknown): V3;
}
interface Obj3D {
  name: string; visible: boolean; renderOrder: number; userData: Record<string, unknown>;
  position: V3; quaternion: { fromArray(a: readonly number[]): unknown }; scale: { setScalar(s: number): unknown; x: number };
  add(...o: Obj3D[]): unknown; remove(...o: Obj3D[]): unknown; updateMatrixWorld(force?: boolean): void;
  getWorldPosition(out: V3): V3;
  geometry?: { setFromPoints(points: V3[]): unknown };
  computeLineDistances?(): unknown;
}
type Ctor<T> = new (...args: number[]) => T;
export interface LimbThree {
  Group: new () => Obj3D;
  Mesh: new (geometry: unknown, material: unknown) => Obj3D;
  Line: new (geometry: unknown, material: unknown) => Obj3D;
  BufferGeometry: new () => { setFromPoints(points: V3[]): unknown };
  SphereGeometry: Ctor<unknown>; OctahedronGeometry: Ctor<unknown>; TorusGeometry: Ctor<unknown>;
  MeshBasicMaterial: new (options: Record<string, unknown>) => unknown;
  LineBasicMaterial: new (options: Record<string, unknown>) => unknown;
  LineDashedMaterial: new (options: Record<string, unknown>) => unknown;
  Vector3: new (x?: number, y?: number, z?: number) => V3;
}
export interface LimbCamera {
  matrixWorldInverse: unknown; isOrthographicCamera?: boolean; fov?: number; zoom?: number; top?: number; bottom?: number;
  getWorldDirection(out: V3): V3; updateMatrixWorld?(force?: boolean): void;
}
export interface LimbRaycaster {
  ray: { origin: V3; direction: V3 };
  intersectObjects(objects: Obj3D[], recursive: boolean): { object: Obj3D }[];
}
export type LimbPart = "dot" | "wrist" | "elbow" | "swivel" | "tilt" | "roll" | "tip";
export interface LimbPick { readonly id: LimbHandleId; readonly part: LimbPart; readonly side: Side }
export interface LimbViewportOptions {
  THREE: Partial<LimbThree>;
  group: Obj3D;
  disposables: unknown[];
  limbs(): LimbTransactionController | undefined;
  visible(): boolean;
  requestRender(): void;
  /** Viewport element that hosts the drag status chip. */
  host?(): HTMLElement | null | undefined;
}
export type LimbViewport = NonNullable<ReturnType<typeof createLimbViewport>>;
export type DirectHandleKind = LimbPart | "object";

// Screen-constant sizes in CSS px (diameters, ring radius, handlebar stem length).
const PX = { dot: 11, wrist: 16, elbow: 16, swivel: 30, palm: 40, tip: 10 } as const;
const COLORS = { left: 0x5fd0e0, right: 0xff8a80, pole: 0xffd479, palm: 0xb7a5f5 } as const;
const REQUIRED = ["Group", "Mesh", "Line", "BufferGeometry", "SphereGeometry", "OctahedronGeometry", "TorusGeometry",
  "MeshBasicMaterial", "LineBasicMaterial", "LineDashedMaterial", "Vector3"] as const;
const HANDLE_TEXT: Record<DirectHandleKind, string> = {
  dot: "js.companion.rig_studio.direct.handle_wrist", wrist: "js.companion.rig_studio.direct.handle_wrist",
  elbow: "js.companion.rig_studio.direct.handle_elbow", swivel: "js.companion.rig_studio.direct.handle_swivel",
  tilt: "js.companion.rig_studio.direct.handle_palm_tilt", roll: "js.companion.rig_studio.direct.handle_palm_roll",
  tip: "js.companion.rig_studio.direct.handle_tip", object: "js.companion.rig_studio.direct.handle_object",
};
const SIDES = ["left", "right"] as const;
const AXIS_NAMES = ["X", "Y", "Z"] as const, PLANE_NAMES = ["YZ", "XZ", "XY"] as const;

export function lockText(lock: DragLock): string {
  if (lock.kind === "free") return studioText("js.companion.rig_studio.direct.lock_free");
  return lock.kind === "axis" ? studioText("js.companion.rig_studio.direct.lock_axis", AXIS_NAMES[lock.axis])
    : studioText("js.companion.rig_studio.direct.lock_plane", PLANE_NAMES[lock.axis]);
}
const lockKey = (lock: DragLock) => lock.kind === "free" ? "free" : lock.kind + "-" + "xyz"[lock.axis];

interface Entry { readonly mesh: Obj3D; readonly side: Side; part: LimbPart; readonly finger?: Finger; px: number }
interface SideView {
  wrist: Entry; elbow: Entry; swivel: Entry; tilt: Entry; rollA: Entry; rollB: Entry;
  tether: Obj3D; palm: Obj3D; tips: Entry[]; tetherFrom: V3; tetherTo: V3;
}
interface Gesture {
  readonly pick: LimbPick; readonly press: Ray; readonly forward: Vec3;
  started: boolean; dead: boolean; id?: LimbHandleId;
  apply?(ray: Ray, lock: DragLock): void;
}

/**
 * Focus-driven direct-manipulation handles for both arms. Every drag goes through the shared
 * limb transaction (begin → move → end), so the preview is the runtime evaluation. Returns
 * undefined when the THREE build lacks a needed constructor; callers keep TransformControls.
 */
export function createLimbViewport(o: LimbViewportOptions) {
  if (REQUIRED.some(name => typeof o.THREE[name] !== "function")) return;
  const T = o.THREE as LimbThree;
  const root = new T.Group();
  root.name = "ws-rig-studio-limb-handles";
  o.group.add(root);
  const sphere = new T.SphereGeometry(.5, 16, 12), octa = new T.OctahedronGeometry(.5, 0), torus = new T.TorusGeometry(1, .12, 6, 48);
  o.disposables.push(sphere, octa, torus);
  const material = (color: number, opacity = .92) => {
    const m = new T.MeshBasicMaterial({ color, transparent: true, opacity, depthTest: false });
    o.disposables.push(m); return m;
  };
  const line = (color: number, points: Vec3[], dashed = false) => {
    const geometry = new T.BufferGeometry();
    geometry.setFromPoints(points.map(p => new T.Vector3(...p)));
    const mat = dashed ? new T.LineDashedMaterial({ color, transparent: true, opacity: .7, depthTest: false, dashSize: .025, gapSize: .015 })
      : new T.LineBasicMaterial({ color, transparent: true, opacity: .8, depthTest: false });
    o.disposables.push(geometry, mat);
    const l = new T.Line(geometry, mat);
    l.renderOrder = 20;
    return l;
  };
  const entries: Entry[] = [];
  const entry = (parent: Obj3D, geometry: unknown, mat: unknown, side: Side, part: LimbPart, px: number, finger?: Finger): Entry => {
    const mesh = new T.Mesh(geometry, mat);
    mesh.renderOrder = 21;
    mesh.visible = false;
    const e: Entry = { mesh, side, part, px, ...(finger ? { finger } : {}) };
    mesh.userData = { gizmo: "limb", limbEntry: entries.length };
    entries.push(e);
    parent.add(mesh);
    return e;
  };
  const views = {} as Record<Side, SideView>;
  for (const side of ["left", "right"] as const) {
    const sideMat = material(COLORS[side]), poleMat = material(COLORS.pole), palmMat = material(COLORS.palm);
    const palm = new T.Group();
    palm.visible = false;
    palm.add(line(COLORS.palm, [[0, 0, 0], [0, 1, 0]]), line(COLORS.palm, [[0, 1, -.5], [0, 1, .5]]));
    const tilt = entry(palm, sphere, palmMat, side, "tilt", 0), rollA = entry(palm, sphere, palmMat, side, "roll", 0), rollB = entry(palm, sphere, palmMat, side, "roll", 0);
    tilt.mesh.position.set(0, 1, 0); tilt.mesh.scale.setScalar(.28);
    rollA.mesh.position.set(0, 1, -.5); rollB.mesh.position.set(0, 1, .5);
    rollA.mesh.scale.setScalar(.22); rollB.mesh.scale.setScalar(.22);
    const tether = line(COLORS.pole, [[0, 0, 0], [0, 0, 0]], true);
    tether.visible = false;
    root.add(palm, tether);
    views[side] = {
      wrist: entry(root, sphere, sideMat, side, "wrist", PX.wrist),
      elbow: entry(root, octa, poleMat, side, "elbow", PX.elbow),
      swivel: entry(root, torus, material(COLORS.pole, .75), side, "swivel", 0),
      tilt, rollA, rollB, tether, palm, tetherFrom: new T.Vector3(), tetherTo: new T.Vector3(),
      tips: FINGERS.map(finger => entry(root, sphere, sideMat, side, "tip", PX.tip, finger)),
    };
  }
  const scratch = new T.Vector3(), scratchDir = new T.Vector3();
  let cached: LimbState | undefined, dirty = true, shown = false, pickables: Obj3D[] = [];
  let subscribedTo: LimbTransactionController | undefined, unsubscribe: (() => void) | undefined;
  let gesture: Gesture | undefined, override: { mesh: Obj3D; position: Vec3 } | undefined;
  let chip: HTMLElement | undefined, chipKey = "";

  const idOf = (pick: { side: Side; part: LimbPart; finger?: Finger }): LimbHandleId =>
    pick.part === "dot" || pick.part === "wrist" ? `wrist:${pick.side}` : pick.part === "elbow" ? `elbow:${pick.side}`
      : pick.part === "swivel" ? `swivel:${pick.side}` : pick.part === "tip" ? `tip:${pick.side}:${pick.finger!}` : `palm:${pick.side}`;
  const handle = (id: string) => cached?.handles.find(h => h.id === id);
  const safe = <R>(fn: () => R): R | undefined => { try { return fn(); } catch { return undefined; } };

  function subscribe() {
    const limbs = o.limbs();
    if (!limbs || limbs === subscribedTo) return;
    unsubscribe?.();
    subscribedTo = limbs;
    unsubscribe = limbs.subscribe(() => { dirty = true; o.requestRender(); });
  }
  function hideAll() {
    for (const e of entries) e.mesh.visible = false;
    for (const side of ["left", "right"] as const) views[side].palm.visible = views[side].tether.visible = false;
    pickables = [];
  }
  function extension(elbowHandle: LimbHandle, wrist: LimbHandle): Vec3 | undefined {
    const elbow = elbowHandle.elbow, shoulder = elbowHandle.shoulder;
    return elbow && shoulder ? extensionHandle(elbowHandle.position, elbow, shoulder, wrist.position) : undefined;
  }
  function layout(side: Side, arm: "hidden" | "dot" | "full", tips: boolean) {
    const v = views[side], wrist = handle(`wrist:${side}`), elbowHandle = handle(`elbow:${side}`), palmHandle = handle(`palm:${side}`);
    const full = arm === "full" && !!wrist;
    v.wrist.mesh.visible = arm !== "hidden" && !!wrist;
    if (wrist) {
      v.wrist.mesh.position.fromArray(wrist.position);
      v.wrist.px = full ? PX.wrist : PX.dot;
      v.wrist.part = full ? "wrist" : "dot";
    }
    const h = full && elbowHandle ? extension(elbowHandle, wrist!) : undefined;
    v.elbow.mesh.visible = v.tether.visible = v.swivel.mesh.visible = !!h;
    if (h && elbowHandle?.elbow && elbowHandle.shoulder) {
      v.elbow.mesh.position.fromArray(h);
      v.tetherFrom.fromArray(elbowHandle.elbow); v.tetherTo.fromArray(h);
      v.tether.geometry?.setFromPoints([v.tetherFrom, v.tetherTo]);
      v.tether.computeLineDistances?.();
      const basis = swivelBasis(elbowHandle.shoulder, wrist!.position, elbowHandle.elbow);
      v.swivel.mesh.position.fromArray(basis.center);
      v.swivel.mesh.quaternion.fromArray(swing([0, 0, 1], basis.axis));
    }
    v.palm.visible = v.tilt.mesh.visible = v.rollA.mesh.visible = v.rollB.mesh.visible = full && !!palmHandle?.rotation;
    if (v.palm.visible && palmHandle?.rotation) {
      v.palm.position.fromArray(palmHandle.position);
      v.palm.quaternion.fromArray(palmHandle.rotation);
    }
    for (const tip of v.tips) {
      const t = tips ? handle(`tip:${side}:${tip.finger!}`) : undefined;
      tip.mesh.visible = !!t?.available;
      if (t) tip.mesh.position.fromArray(t.position);
    }
  }
  /** Re-sample limb state only when invalidated (pose change or controller notify). */
  function refresh() {
    const visible = !!safe(o.visible);
    if (!visible) { if (shown) { hideAll(); shown = false; o.requestRender(); } return; }
    if (!dirty && shown) return;
    subscribe();
    const limbs = o.limbs();
    if (!limbs) { if (shown) hideAll(); shown = false; return; }
    dirty = false;
    cached = safe(() => limbs.state());
    if (!cached) { hideAll(); shown = false; return; }
    shown = true;
    const disclosure = limbDisclosure(cached, true);
    for (const side of ["left", "right"] as const) layout(side, disclosure[side].arm, disclosure[side].tips);
    if (override) override.mesh.position.fromArray(override.position);
    pickables = entries.filter(e => e.mesh.visible).map(e => e.mesh);
  }
  /** Screen-constant scale for the camera about to render; allocation-free. */
  const wpp = (camera: LimbCamera, p: V3, heightPx: number) =>
    worldPerPixel(camera, -scratch.copy(p).applyMatrix4(camera.matrixWorldInverse).z, heightPx);
  function scaleFor(camera: LimbCamera, heightPx: number) {
    refresh();
    if (!shown) return;
    camera.updateMatrixWorld?.();
    for (const e of entries) {
      if (e.px && e.mesh.visible) e.mesh.scale.setScalar(e.px * wpp(camera, e.mesh.position, heightPx));
    }
    for (const side of SIDES) {
      const v = views[side];
      if (v.swivel.mesh.visible) v.swivel.mesh.scale.setScalar(PX.swivel * wpp(camera, v.swivel.mesh.position, heightPx));
      if (v.palm.visible) v.palm.scale.setScalar(PX.palm * wpp(camera, v.palm.position, heightPx));
    }
  }
  function pick(raycaster: LimbRaycaster): LimbPick | null {
    refresh();
    if (!shown || !pickables.length) return null;
    root.updateMatrixWorld(true);
    const hit = safe(() => raycaster.intersectObjects(pickables, false))?.[0];
    const e = hit && entries[hit.object.userData.limbEntry as number];
    return e ? { id: idOf(e), part: e.part, side: e.side } : null;
  }
  const toArray = (v: V3): Vec3 => [v.x, v.y, v.z];
  const rayOf = (raycaster: LimbRaycaster): Ray => ({ origin: toArray(raycaster.ray.origin), direction: toArray(raycaster.ray.direction) });
  const forwardOf = (camera: LimbCamera): Vec3 => toArray(camera.getWorldDirection(scratchDir));

  function setStatus(kind: DirectHandleKind | null, lock: DragLock = { kind: "free" }, id = "") {
    const key = kind ? kind + "|" + lockKey(lock) + "|" + id : "";
    if (key === chipKey) return;
    chipKey = key;
    const host = safe(() => o.host?.());
    if (!chip && kind && host?.ownerDocument) {
      chip = host.ownerDocument.createElement("div");
      chip.className = "rsa-direct-chip";
      chip.setAttribute("role", "status");
      chip.setAttribute("aria-live", "polite");
      chip.setAttribute("aria-label", studioText("js.companion.rig_studio.direct.status_aria"));
      chip.setAttribute("data-rsa-direct-status", "");
      chip.title = studioText("js.companion.rig_studio.direct.lock_hint");
      host.append(chip);
    }
    if (!chip) return;
    chip.hidden = !kind;
    chip.setAttribute("data-handle", kind ? id || kind : "");
    chip.setAttribute("data-lock", kind ? lockKey(lock) : "");
    if (kind) chip.textContent = studioText("js.companion.rig_studio.direct.drag_status", studioText(HANDLE_TEXT[kind]), lockText(lock));
  }

  function start(g: Gesture): boolean {
    const limbs = o.limbs(), id = g.pick.id, side = g.pick.side;
    const h = handle(id), wrist = handle(`wrist:${side}`);
    if (!limbs || !h || !wrist || !safe(() => limbs.begin(id))) return false;
    g.id = id;
    const mesh = g.pick.part === "elbow" ? views[side].elbow.mesh : g.pick.part === "tip"
      ? views[side].tips.find(t => `tip:${side}:${t.finger!}` === id)?.mesh : views[side].wrist.mesh;
    const point = (anchor: Vec3, target: (position: Vec3) => Vec3) => {
      const session: DragSession = beginDrag(anchor, g.press, g.forward);
      g.apply = (ray, lock) => {
        const position = dragPosition(session, ray, lock);
        if (mesh) override = { mesh, position };
        limbs.move(id, { position: target(position) });
      };
    };
    const ring = (basis: SwivelBasis, apply: (angle: number) => void, radius = 1, toward?: Vec3) => {
      const mode = ringMode(basis, g.press);
      if (mode.plane === "screen") {
        const angle = screenRingDrag(basis, g.press, g.forward, radius, toward);
        g.apply = ray => { const a = angle(ray); if (a !== undefined) apply(a); };
        return;
      }
      let a0 = ringAngle(basis, g.press, g.forward, mode);
      let previous = a0;
      g.apply = ray => {
        const a = ringAngle(basis, ray, g.forward, mode);
        if (a === undefined) return;
        if (a0 === undefined) a0 = previous = a;
        else previous = unwrapAngle(previous!, a);
        apply(previous! - a0);
      };
    };
    const part = g.pick.part;
    if (part === "dot" || part === "wrist" || part === "tip") point(h.position, p => p);
    else if (part === "elbow") {
      const h0 = extension(h, wrist) ?? h.position;
      point(h0, p => add(h.position, sub(p, h0)));
    } else if (part === "swivel") {
      if (!h.elbow || !h.shoulder) return false;
      ring(swivelBasis(h.shoulder, wrist.position, h.elbow), angle => limbs.move(id, { angle }));
    } else {
      const r0: Quat | undefined = h.rotation, palm = views[side].palm, length = palm.scale.x;
      if (!r0) return false;
      const knob = add(h.position, scale(palmStem(r0), length));
      if (part === "tilt") {
        const session = beginDrag(knob, g.press, g.forward);
        g.apply = (ray, lock) => limbs.move(id, { rotation: palmTilt(r0, sub(dragPosition(session, ray, lock), knob), g.forward, length) });
      } else {
        const forearm = rollAxis(h.physicalWrist ?? wrist.position, h.elbow, h.position, palmStem(r0));
        const end = add(knob, scale(palmCrossbar(r0), length * .5));
        const crossbar = scale(palmCrossbar(r0), length * .5);
        // Compare both physical endpoints in the same ray geometry. Mixing a
        // perspective plane hit with an unprojected stem can choose the opposite knob.
        const distanceToPress = (point: Vec3) => {
          const rel = sub(point, g.press.origin), direction = g.press.direction;
          const norm2 = direction.reduce((sum, v) => sum + v * v, 0);
          const t = Math.max(0, rel.reduce((sum, v, i) => sum + v * direction[i]!, 0) / norm2);
          return Math.hypot(...sub(rel, scale(direction, t)));
        };
        const sign = distanceToPress(add(knob, crossbar)) <= distanceToPress(sub(knob, crossbar)) ? 1 : -1;
        const toward = sub(add(knob, scale(crossbar, sign)), h.position);
        ring(ringBasis(h.position, forearm, sub(end, h.position)),
          angle => limbs.move(id, { rotation: palmRoll(r0, forearm, angle) }), length,
          toward);
      }
    }
    return true;
  }

  return {
    /** Pose or visibility may have changed: re-sample once, at the next render or pick. */
    sync() { dirty = true; o.requestRender(); },
    /** Re-sample now (tests, debug). */
    refresh() { dirty = true; refresh(); },
    setRenderCamera: scaleFor,
    pick,
    ray: rayOf,
    forward: forwardOf,
    lock: dragLock,
    beginObject: beginDrag,
    objectTo: dragPosition,
    setStatus,
    /** Record a press on a limb handle; nothing changes until the pointer travels past the threshold. */
    press(p: LimbPick, raycaster: LimbRaycaster, camera: LimbCamera) {
      gesture = { pick: p, press: rayOf(raycaster), forward: forwardOf(camera), started: false, dead: false };
    },
    pressing: () => !!gesture,
    dragging: () => !!gesture?.started && !gesture.dead,
    /** Returns true while a limb press owns the pointer. */
    drag(raycaster: LimbRaycaster, lock: DragLock, movedPx: number): boolean {
      const g = gesture;
      if (!g) return false;
      if (!g.started) {
        if (movedPx < DRAG_THRESHOLD_PX) return true;
        g.started = true;
        g.dead = !safe(() => start(g));
      }
      if (g.dead || !g.apply) return true;
      safe(() => g.apply!(rayOf(raycaster), lock));
      setStatus(g.pick.part, g.pick.part === "swivel" || g.pick.part === "roll" ? { kind: "free" } : lock, g.id);
      o.requestRender();
      return true;
    },
    /** Commit (pointer up) or cancel (Esc/pointercancel); a click without travel focuses the limb. */
    release(commit: boolean) {
      const g = gesture, limbs = o.limbs();
      gesture = undefined; override = undefined;
      setStatus(null);
      if (!g || !limbs) return;
      if (g.started) {
        if (!g.dead) safe(() => limbs.end(commit));
      } else if (commit) {
        safe(() => g.pick.part === "tilt" || g.pick.part === "roll" ? limbs.handFocus(g.pick.side) : limbs.focus(g.pick.side));
      }
      dirty = true;
      o.requestRender();
    },
    debug(project?: (point: Vec3) => { x: number; y: number } | null) {
      return {
        visible: shown, focus: cached?.focus ?? null, handFocus: cached?.handFocus ?? null, fingers: !!cached?.fingers,
        dragging: gesture?.started && !gesture.dead ? gesture.id ?? null : null, status: chipKey || null,
        handles: shown ? entries.filter(e => e.mesh.visible).map(e => {
          e.mesh.updateMatrixWorld(true);
          const world = toArray(e.mesh.getWorldPosition(new T.Vector3()));
          return { id: idOf(e), part: e.part, side: e.side, screen: project?.(world) ?? null };
        }) : [],
      };
    },
    dispose() {
      if (gesture?.started && !gesture.dead) safe(() => o.limbs()?.end(false));
      gesture = undefined;
      unsubscribe?.(); unsubscribe = undefined; subscribedTo = undefined;
      o.group.remove(root);
      chip?.remove(); chip = undefined;
    },
  };
}
