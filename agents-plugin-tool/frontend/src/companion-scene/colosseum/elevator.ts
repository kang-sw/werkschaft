import type { Three, Vector3, Shape } from "../three-types.ts";
import type { EngineApi, Frame } from "../types.ts";
import type { Part } from "../geom.ts";
import { elevatorShaders } from "./elevator-shaders.ts";

const R = 1.3;      // glass radius (front half-disc)
const BACK = 1.05;  // back wall plane, cabin-local z
const CEIL = 2.42;  // ceiling underside
const TOP = 37.0;   // column top
const HEAD = 36.9;  // machine-room underside (cable anchor)
const BEAM = 3.625; // ring-beam pitch
const P = { PAINT: 0, STEEL: 1, TRIM: 2, LED: 3, GRATE: 4, DECK: 5, CWT: 6, BEACON: 7, DOOR: 8, BUTTON: 9, CONCRETE: 10 };

const LEVEL_NAMES = ['ARENA', 'SECONDO ORDINE', 'TERRAZZA'];

function dShape(THREE: Three, r: number, back: number) {
  const s = new THREE.Shape();
  s.moveTo(r, 0);
  s.absarc(0, 0, r, 0, Math.PI, false);
  s.lineTo(-r, -back);
  s.lineTo(r, -back);
  s.lineTo(r, 0);
  return s;
}

function rod(THREE: Three, a: Vector3, b: Vector3, r: number, part: number, segs = 8) {
  const d = new THREE.Vector3().subVectors(b, a);
  const L = d.length();
  const q = new THREE.Quaternion().setFromUnitVectors(new THREE.Vector3(0, 1, 0), d.normalize());
  const m = new THREE.Matrix4().compose(a.clone().add(b).multiplyScalar(0.5), q, new THREE.Vector3(1, 1, 1));
  return { geo: new THREE.CylinderGeometry(r, r, L, segs, 1, false), matrix: m, part };
}

export function createElevator(THREE: Three, engineApi: EngineApi) {
  const { shared } = engineApi;
  const { mergeParts, boxPart, xform } = engineApi.geom;
  const { makeWorldMaterial, attachDepth } = engineApi.glsl;
  const { ELEV_VERT, STEEL_FRAG, GLASS_FRAG, CONSOLE_VERT, CONSOLE_FRAG } = elevatorShaders(engineApi.glsl);
  const x = 0, z = 46, levels = [3, 17, 31.5] as const;
  const V = (a: number, b: number, c: number) => new THREE.Vector3(a, b, c);
  const group = new THREE.Group();
  group.name = 'elevator';
  group.position.set(x, 0, z);

  const u = { ...shared, uLevelSel: { value: 0 } };
  const frameM = makeWorldMaterial(THREE, { uniforms: u, vertexShader: ELEV_VERT, fragmentShader: STEEL_FRAG });
  const cabinM = makeWorldMaterial(THREE, { uniforms: u, vertexShader: ELEV_VERT, fragmentShader: STEEL_FRAG, defines: { CABIN: 1 }, side: THREE.DoubleSide, castShadow: false });
  const glassM = makeWorldMaterial(THREE, {
    uniforms: shared, vertexShader: ELEV_VERT, fragmentShader: GLASS_FRAG, side: THREE.DoubleSide,
    transparent: true, depthWrite: false, castShadow: false, extra: { premultipliedAlpha: true },
  });

  // ---------------------------------------------------------------- shaft
  const fp: Part[] = [];
  fp.push(boxPart(THREE, 4.6, 2.5, 4.3, 0, -1.0, 0.0, P.CONCRETE));
  const cols: [number, number][] = [[-1.75, -1.55], [1.75, -1.55], [-1.75, 1.45], [1.75, 1.45]];
  for (const [cx, cz] of cols) {
    fp.push({ geo: new THREE.CylinderGeometry(0.1, 0.1, TOP - 0.25, 14), matrix: xform(THREE, { x: cx, y: (TOP + 0.25) / 2, z: cz }), part: P.PAINT });
    fp.push(boxPart(THREE, 0.42, 0.05, 0.42, cx, 0.275, cz, P.PAINT));
  }
  const beamY = [0.4];
  for (let k = 1; k * BEAM <= TOP - 0.5; k++) beamY.push(k * BEAM);
  for (const by of beamY) {
    for (const sx of [-1.75, 1.75]) fp.push(boxPart(THREE, 0.1, 0.15, 3.0, sx, by, -0.05, P.PAINT));
    fp.push(boxPart(THREE, 3.5, 0.15, 0.1, 0, by, 1.45, P.PAINT));
    // guide-rail and counterweight-rail brackets
    for (const rx of [-0.62, 0.62]) fp.push(boxPart(THREE, 0.05, 0.08, 0.1, rx, by, 1.405, P.TRIM));
    for (const rz of [0.82, 1.18]) fp.push(boxPart(THREE, 0.24, 0.06, 0.04, 1.91, by, rz, P.TRIM));
  }
  for (let k = 0; k < beamY.length - 1; k++) {
    const y0 = beamY[k]! + 0.08, y1 = beamY[k + 1]! - 0.08;
    for (const sx of [-1.75, 1.75]) {
      fp.push(rod(THREE, V(sx, y0, -1.5), V(sx, y1, 1.4), 0.022, P.PAINT, 6));
      fp.push(rod(THREE, V(sx, y0, 1.4), V(sx, y1, -1.5), 0.022, P.PAINT, 6));
    }
  }
  // cabin guide rails (T-section) and counterweight rails
  for (const rx of [-0.62, 0.62]) {
    fp.push(boxPart(THREE, 0.05, TOP - 0.3, 0.09, rx, (TOP + 0.3) / 2, 1.36, P.STEEL));
    fp.push(boxPart(THREE, 0.12, TOP - 0.3, 0.012, rx, (TOP + 0.3) / 2, 1.4, P.STEEL));
  }
  for (const rz of [0.82, 1.18]) fp.push(boxPart(THREE, 0.04, TOP - 0.3, 0.04, 2.02, (TOP + 0.3) / 2, rz, P.STEEL));
  // machine room + aviation beacon
  fp.push(boxPart(THREE, 3.8, 1.3, 3.4, 0, HEAD + 0.65, -0.05, P.PAINT));
  fp.push(boxPart(THREE, 4.1, 0.12, 3.7, 0, HEAD + 1.36, -0.05, P.PAINT));
  for (let i = 0; i < 6; i++) fp.push(boxPart(THREE, 0.42, 0.05, 0.02, -1.25 + i * 0.5, HEAD + 0.85, -1.76, P.TRIM));
  for (let i = 0; i < 6; i++) fp.push(boxPart(THREE, 0.42, 0.05, 0.02, -1.25 + i * 0.5, HEAD + 0.72, -1.76, P.TRIM));
  fp.push({ geo: new THREE.CylinderGeometry(0.05, 0.07, 0.3, 10), matrix: xform(THREE, { x: 1.6, y: HEAD + 1.57, z: -1.5 }), part: P.PAINT });
  fp.push({ geo: new THREE.SphereGeometry(0.11, 14, 10), matrix: xform(THREE, { x: 1.6, y: HEAD + 1.8, z: -1.5 }), part: P.BEACON });
  // landings behind the shaft at every stop
  for (const L of levels) {
    fp.push(boxPart(THREE, 3.3, 0.22, 2.4, 0, L - 0.11, 2.7, P.DECK));
    fp.push(boxPart(THREE, 0.96, 0.04, 0.2, 0, L - 0.02, 1.4, P.STEEL));
    fp.push(boxPart(THREE, 3.0, 0.03, 0.03, 0, L + 0.015, 1.62, P.LED));
    fp.push(boxPart(THREE, 3.32, 0.06, 0.05, 0, L - 0.19, 3.92, P.TRIM));
    for (const sx of [-1.6, 1.6]) {
      for (const pz of [1.7, 2.8, 3.85]) fp.push(rod(THREE, V(sx, L, pz), V(sx, L + 1.05, pz), 0.024, P.STEEL, 8));
      fp.push(rod(THREE, V(sx, L + 1.05, 1.62), V(sx, L + 1.05, 3.9), 0.03, P.STEEL, 10));
      fp.push(rod(THREE, V(sx, L + 0.55, 1.62), V(sx, L + 0.55, 3.9), 0.012, P.STEEL, 6));
      fp.push(rod(THREE, V(sx * 1.09, L - 1.6, 1.45), V(sx, L - 0.22, 3.6), 0.05, P.PAINT, 8));
    }
    // landing gate portal
    for (const px of [-0.55, 0.55]) fp.push(boxPart(THREE, 0.08, 2.3, 0.08, px, L + 1.15, 1.56, P.STEEL));
    fp.push(boxPart(THREE, 1.18, 0.12, 0.08, 0, L + 2.36, 1.56, P.STEEL));
  }
  const frame = new THREE.Mesh(mergeParts(THREE, fp), frameM.mat);
  attachDepth(frame, frameM.depthMat);
  frame.frustumCulled = false;
  group.add(frame);

  // ---------------------------------------------------------------- cabin
  const cabin = new THREE.Group();
  cabin.name = 'cabin';
  group.add(cabin);
  const D = dShape(THREE, R, BACK);
  const cp: Part[] = [];
  const flatD = (shape: Shape, y: number, part: number) => {
    const g = new THREE.ShapeGeometry(shape, 48); g.rotateX(-Math.PI / 2); g.translate(0, y, 0);
    return { geo: g, part };
  };
  const slabD = (shape: Shape, y0: number, depth: number, part: number) => {
    const g = new THREE.ExtrudeGeometry(shape, { depth, bevelEnabled: false, curveSegments: 48, steps: 1 });
    g.rotateX(-Math.PI / 2); g.translate(0, y0, 0);
    return { geo: g, part };
  };
  cp.push(flatD(D, 0.0, P.GRATE));
  cp.push(slabD(D, -0.21, 0.2, P.STEEL));
  cp.push(slabD(dShape(THREE, 0.95, 0.95), -0.66, 0.03, P.PAINT));
  cp.push({ geo: new THREE.CylinderGeometry(R, 0.95, 0.45, 48, 1, true, Math.PI / 2, Math.PI), matrix: xform(THREE, { y: -0.435 }), part: P.STEEL });
  cp.push(boxPart(THREE, 2.3, 0.45, 1.0, 0, -0.435, 0.5, P.PAINT));
  // kick band + top band
  cp.push({ geo: new THREE.CylinderGeometry(R + 0.012, R + 0.012, 0.16, 64, 1, true, Math.PI / 2, Math.PI), matrix: xform(THREE, { y: 0.06 }), part: P.STEEL });
  for (const sx of [-1, 1]) cp.push(boxPart(THREE, 0.024, 0.16, BACK, sx * (R + 0.012), 0.06, BACK / 2, P.STEEL));
  cp.push(slabD(D, CEIL, 0.22, P.STEEL));
  cp.push(slabD(dShape(THREE, R + 0.08, BACK + 0.07), CEIL + 0.22, 0.06, P.PAINT));
  // ceiling LED ring + downlights
  const ring = new THREE.TorusGeometry(1.1, 0.016, 6, 72, Math.PI); ring.rotateX(-Math.PI / 2);
  cp.push({ geo: ring, matrix: xform(THREE, { y: CEIL - 0.015 }), part: P.LED });
  for (const sx of [-1.1, 1.1]) cp.push(rod(THREE, V(sx, CEIL - 0.015, 0), V(sx, CEIL - 0.015, 0.95), 0.016, P.LED, 6));
  for (const [dx, dz] of [[0, -0.55], [0, 0.1], [-0.55, 0.55], [0.55, 0.55]]) {
    const c = new THREE.CircleGeometry(0.065, 18); c.rotateX(Math.PI / 2);
    cp.push({ geo: c, matrix: xform(THREE, { x: dx, y: CEIL - 0.004, z: dz }), part: P.LED });
  }
  // mullions: keep the centre of the front glass clear
  for (const th of [Math.PI / 2, (5 * Math.PI) / 6, (7 * Math.PI) / 6, (3 * Math.PI) / 2]) {
    cp.push({ geo: new THREE.BoxGeometry(0.045, 2.3, 0.07), matrix: xform(THREE, { x: R * Math.sin(th), y: 1.27, z: R * Math.cos(th), ry: th }), part: P.STEEL });
  }
  for (const sx of [-1, 1]) cp.push(boxPart(THREE, 0.06, 2.3, 0.06, sx * R, 1.27, BACK, P.STEEL));
  // handrail
  const rail = new THREE.TorusGeometry(1.17, 0.022, 8, 72, Math.PI); rail.rotateX(-Math.PI / 2);
  cp.push({ geo: rail, matrix: xform(THREE, { y: 1.0 }), part: P.STEEL });
  for (const sx of [-1.17, 1.17]) cp.push(rod(THREE, V(sx, 1.0, 0), V(sx, 1.0, 0.95), 0.022, P.STEEL, 10));
  for (let i = 0; i < 5; i++) {
    const th = Math.PI / 2 + (Math.PI * (i + 0.5)) / 5;
    const s = Math.sin(th), c = Math.cos(th);
    cp.push(rod(THREE, V(1.17 * s, 1.0, 1.17 * c), V(1.295 * s, 1.0, 1.295 * c), 0.011, P.STEEL, 6));
  }
  for (const sx of [-1, 1]) cp.push(rod(THREE, V(sx * 1.17, 1.0, 0.6), V(sx * 1.295, 1.0, 0.6), 0.011, P.STEEL, 6));
  // back wall, doors, console
  cp.push(boxPart(THREE, 2.6, CEIL, 0.06, 0, CEIL / 2, BACK + 0.03, P.STEEL));
  cp.push(boxPart(THREE, 0.96, 2.08, 0.02, 0, 1.06, BACK - 0.008, P.DOOR));
  for (const sx of [-0.505, 0.505]) cp.push(boxPart(THREE, 0.05, 2.12, 0.03, sx, 1.06, BACK - 0.012, P.TRIM));
  cp.push(boxPart(THREE, 1.06, 0.05, 0.03, 0, 2.12, BACK - 0.012, P.TRIM));
  cp.push(boxPart(THREE, 0.28, 0.6, 0.025, -0.88, 1.2, BACK - 0.0125, P.TRIM));
  for (let i = 0; i < 3; i++) {
    cp.push({ geo: new THREE.CylinderGeometry(0.026, 0.026, 0.014, 16), matrix: xform(THREE, { x: -0.88, y: 0.95 + i * 0.085, z: BACK - 0.03, rx: Math.PI / 2 }), part: P.BUTTON });
  }
  // sling, crosshead and guide shoes (outside, behind the back wall)
  for (const sx of [-0.62, 0.62]) {
    cp.push(boxPart(THREE, 0.1, 3.4, 0.1, sx, 1.15, 1.2, P.PAINT));
    for (const sy of [-0.45, 2.75]) cp.push(boxPart(THREE, 0.14, 0.22, 0.12, sx, sy, 1.31, P.TRIM));
  }
  cp.push(boxPart(THREE, 1.5, 0.2, 0.1, 0, 2.9, 1.2, P.PAINT));
  const cabinMesh = new THREE.Mesh(mergeParts(THREE, cp), cabinM.mat);
  cabinMesh.frustumCulled = false;
  cabin.add(cabinMesh);

  // glass: curved front + flat sides
  const gp = [];
  gp.push({ geo: new THREE.CylinderGeometry(R, R, CEIL - 0.12, 72, 1, true, Math.PI / 2, Math.PI), matrix: xform(THREE, { y: 0.12 + (CEIL - 0.12) / 2 }), part: 0 });
  for (const sx of [-1, 1]) {
    gp.push({ geo: new THREE.PlaneGeometry(BACK, CEIL - 0.12), matrix: xform(THREE, { x: sx * R, y: 0.12 + (CEIL - 0.12) / 2, z: BACK / 2, ry: sx * Math.PI / 2 }), part: 0 });
  }
  const glass = new THREE.Mesh(mergeParts(THREE, gp), glassM.mat);
  glass.renderOrder = 2;
  glass.frustumCulled = false;
  cabin.add(glass);

  // console display (CanvasTexture redrawn only when level / direction changes)
  const canvas = document.createElement('canvas');
  canvas.width = 256; canvas.height = 160;
  const context = canvas.getContext('2d');
  if (!context) throw new Error('Cabin console requires Canvas2D');
  const g2 = context;
  const tex = new THREE.CanvasTexture(canvas);
  const consoleMat = new THREE.ShaderMaterial({ uniforms: { uMap: { value: tex }, uNight: shared.uNight }, vertexShader: CONSOLE_VERT, fragmentShader: CONSOLE_FRAG });
  const disp = new THREE.Mesh(new THREE.PlaneGeometry(0.22, 0.1375), consoleMat);
  disp.rotation.y = Math.PI;
  disp.position.set(-0.88, 1.36, BACK - 0.026);
  cabin.add(disp);
  function drawConsole(level: number, dir: number) {
    g2.fillStyle = '#05080c'; g2.fillRect(0, 0, 256, 160);
    g2.fillStyle = '#0c1420'; g2.fillRect(8, 8, 240, 144);
    g2.fillStyle = '#7aa2ff'; g2.font = '600 17px system-ui, sans-serif'; g2.textBaseline = 'top';
    g2.fillText('COLOSSEO · LIFT', 20, 16);
    g2.fillStyle = '#ffd38a'; g2.font = '700 78px system-ui, sans-serif';
    g2.fillText(`L${level + 1}`, 20, 40);
    g2.fillStyle = dir ? '#9fe6c9' : '#3a4a5c';
    g2.beginPath();
    if (dir > 0) { g2.moveTo(200, 52); g2.lineTo(230, 100); g2.lineTo(170, 100); } else if (dir < 0) { g2.moveTo(200, 108); g2.lineTo(230, 60); g2.lineTo(170, 60); } else { g2.arc(200, 80, 12, 0, Math.PI * 2); }
    g2.fill();
    g2.fillStyle = '#a2a6ad'; g2.font = '600 15px system-ui, sans-serif';
    g2.fillText(LEVEL_NAMES[level] || '', 20, 124);
    for (let i = 0; i < 3; i++) { g2.fillStyle = i === level ? '#ffd38a' : '#26303c'; g2.fillRect(176 + i * 22, 128, 16, 8); }
    tex.needsUpdate = true;
  }

  // ---------------------------------------------------------------- moving rigging
  const unitCables = (pts: [number, number][], r: number) => {
    const parts = pts.map(([px, pz]) => rod(THREE, V(px, 0, pz), V(px, 1, pz), r, P.STEEL, 5));
    return new THREE.Mesh(mergeParts(THREE, parts), frameM.mat);
  };
  const cabinCables = unitCables([[-0.24, 1.2], [-0.08, 1.2], [0.08, 1.2], [0.24, 1.2]], 0.012);
  const cwCables = unitCables([[2.02, 0.95], [2.02, 1.05]], 0.011);
  const cw = new THREE.Mesh(mergeParts(THREE, [boxPart(THREE, 0.24, 2.2, 0.3, 0, 0, 0, P.CWT)]), frameM.mat);
  for (const m of [cabinCables, cwCables, cw]) { m.frustumCulled = false; group.add(m); }

  // Avatar anchor: front-left of the cabin, turned to face the cabin eye.
  const anchor = new THREE.Object3D();
  anchor.name = 'companion-anchor';
  anchor.position.set(-0.55, 0, -0.55);
  anchor.rotation.y = 0.58;
  cabin.add(anchor);
  const eyeLocal = new THREE.Vector3(0.15, 1.58, 0.72);

  // CPU twin of the shader's analytic cabin shadow (for avatar / VRM lights).
  const _p = new THREE.Vector3();
  function roofShade(worldPos: Vector3, sunDir: Vector3) {
    if (sunDir.y < 0.015) return 1;
    _p.copy(worldPos); cabin.worldToLocal(_p);
    if (_p.y > 2.4 || _p.y < -0.05) return 1;
    const t = (CEIL - _p.y) / sunDir.y;
    const qx = _p.x + sunDir.x * t, qz = _p.z + sunDir.z * t;
    const inRoof = (qz <= 0 && Math.hypot(qx, qz) < R + 0.06) || (qz > 0 && qz < BACK + 0.05 && Math.abs(qx) < R + 0.06);
    let s = inRoof ? 0 : 1;
    if (s && sunDir.z > 0.01) {
      const tw = (BACK - _p.z) / sunDir.z;
      const hy = _p.y + sunDir.y * tw, hx = _p.x + sunDir.x * tw;
      if (tw > 0 && hy < CEIL && Math.abs(hx) < R) s = 0;
    }
    return s;
  }

  const yMin = levels[0], yMax = levels[levels.length - 1]!;
  function setHeight(y: number) {
    y = Math.min(yMax, Math.max(yMin, y));
    cabin.position.y = y;
    const ct = y + 3.0;
    cabinCables.position.y = ct;
    cabinCables.scale.y = Math.max(0.01, HEAD - ct);
    const cwY = 36.5 - y;
    cw.position.set(2.02, cwY, 1.0);
    const cwTop = cwY + 1.1;
    cwCables.position.y = cwTop;
    cwCables.scale.y = Math.max(0.01, HEAD - cwTop);
  }

  let lastLevel = -1, lastDir = 99;
  // Dwell and trapezoidal acceleration/braking match the panoramic prototype.
  // Integrate simulation time only: a hidden/idle interval never catches up.
  const ride = { y: levels[0] as number, v: 0, target: levels[0] as number, idx: 0, step: 1, dwell: 2.2 };
  function update(frame: Pick<Frame, "dt" | "idle" | "reducedMotion">) {
    if (frame.dt > 0 && !frame.idle && !frame.reducedMotion) {
      const dt = Math.min(frame.dt, 0.1);
      if (Math.abs(ride.target - ride.y) < 0.004 && Math.abs(ride.v) < 0.02) {
        ride.dwell -= dt;
        if (ride.dwell <= 0) {
          let n = ride.idx + ride.step;
          if (n < 0 || n >= levels.length) { ride.step = -ride.step; n = ride.idx + ride.step; }
          ride.idx = n; ride.target = levels[n]!; ride.dwell = 3.4;
        }
      }
      const d = ride.target - ride.y;
      const want = Math.sign(d) * Math.min(2.5, Math.sqrt(2 * 0.9 * Math.abs(d) * 0.9));
      const dv = want - ride.v;
      ride.v += Math.sign(dv) * Math.min(Math.abs(dv), 0.9 * 1.25 * dt);
      ride.y += ride.v * dt;
      if (Math.abs(ride.target - ride.y) < 0.004 && Math.abs(ride.v) < 0.06) { ride.y = ride.target; ride.v = 0; }
      setHeight(ride.y);
    }
    const y = cabin.position.y;
    let li = 0, best = Infinity;
    levels.forEach((L, i) => { const d = Math.abs(L - y); if (d < best) { best = d; li = i; } });
    const dir = best > 0.06 ? Math.sign(ride.v) : 0;
    if (li !== lastLevel || dir !== lastDir) { drawConsole(li, dir); lastLevel = li; lastDir = dir; }
    u.uLevelSel.value = ride.idx;
  }

  setHeight(levels[0]);
  update({ dt: 0, idle: false, reducedMotion: false });
  return { group, cabin, anchor, update, roofShade };
}
