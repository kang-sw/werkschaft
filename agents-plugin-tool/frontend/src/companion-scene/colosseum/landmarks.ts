import type { Three, Matrix4 } from "../three-types.ts";
import type { EngineApi } from "../types.ts";
import type { Part } from "../geom.ts";
import type { createAmphitheatre } from "./amphitheatre.ts";
import { masonryShaders } from "./masonry-shaders.ts";

export function createLandmarks(THREE: Three, engineApi: EngineApi,
  world: Awaited<ReturnType<typeof createAmphitheatre>>, groundHeight: (x: number, z: number) => number) {
  const { noise, rng, addMesh, masonryMaterial } = world;
  const { shared } = engineApi;
  const { mergeParts, boxPart, xform, extrudeWall, archBand } = engineApi.geom;
  const { mulberry32 } = engineApi.sky;
  const { makeWorldMaterial } = engineApi.glsl;
  const { PINE_VERT, PINE_FRAG } = masonryShaders(engineApi.glsl);
  const _y = new THREE.Vector3(0, 1, 0);
  // ---- landmarks: Arch of Constantine, Temple of Venus & Roma, Forum
  // fragments, Arch of Titus, cypress rows and pine avenues. Plain meshes on
  // the masonry shader in world-UV mode (no ruin clipping; ruins are modelled
  // as broken heights directly).
  const extraPines: Matrix4[] = []; const cypressPts: [number, number, number][] = [];
  const plain = masonryMaterial([0, 0, 0], 0, 1);
  const fwdOf = (psi: number): [number, number] => [Math.sin(psi * Math.PI / 180), -Math.cos(psi * Math.PI / 180)];
  // place a local-space part list so local +z faces view-yaw `face` (deg)
  function placeLandmark(parts: Part[], x: number, z: number, face: number, lift = 0) {
    const mesh = new THREE.Mesh(mergeParts(THREE, parts), plain.mat);
    mesh.position.set(x, groundHeight(x, z) - lift, z);
    mesh.rotation.y = Math.PI - face * Math.PI / 180;
    return addMesh(mesh, plain.depthMat);
  }
  const col = (r: number, h: number, x: number, y0: number, z: number, part = 3, segs = 14) => ({ geo: new THREE.CylinderGeometry(r * 0.9, r, h, segs), matrix: xform(THREE, { x, y: y0 + h / 2, z }), part });
  // Arch of Constantine: W 25.9, D 7.4, H 21; three passages; four columns
  // per face on pedestals, statues on the ressauts, inscription attic.
  const ARCH = { x: -125, z: 118, face: -30 };
  {
    const W = 25.9, Hb = 15.4, Dp = 7.4;
    const s = new THREE.Shape();
    s.moveTo(-W / 2, 0);
    for (const o of [{ cx: -8.28, w: 3.36, sp: 5.72 }, { cx: 0, w: 6.5, sp: 8.2 }, { cx: 8.28, w: 3.36, sp: 5.72 }]) {
      const a = o.w / 2; s.lineTo(o.cx - a, 0); s.lineTo(o.cx - a, o.sp); s.absarc(o.cx, o.sp, a, Math.PI, 0, true); s.lineTo(o.cx + a, 0);
    }
    s.lineTo(W / 2, 0); s.lineTo(W / 2, Hb); s.lineTo(-W / 2, Hb); s.lineTo(-W / 2, 0);
    const body = extrudeWall(THREE, s, Dp, 20); body.translate(0, 0, Dp / 2);
    const parts: Part[] = [{ geo: body, part: 0 }];
    parts.push(boxPart(THREE, W + 0.7, 0.55, Dp + 0.9, 0, Hb - 0.25, 0, 1));
    parts.push(boxPart(THREE, W - 0.3, 5.3, Dp - 0.4, 0, Hb + 2.65, 0, 0));
    parts.push(boxPart(THREE, W + 0.2, 0.42, Dp + 0.1, 0, Hb + 5.5, 0, 1));
    parts.push(boxPart(THREE, W + 0.5, 0.6, Dp + 0.6, 0, 0.3, 0, 1));
    for (const fz of [-1, 1]) {
      const zc = fz * (Dp / 2 + 0.65);
      for (const cx of [-11.45, -4.93, 4.93, 11.45]) {
        parts.push(boxPart(THREE, 1.9, 3.4, 1.3, cx, 1.7, zc, 1));
        parts.push(col(0.45, 8.2, cx, 3.4, zc, 3));
        parts.push(boxPart(THREE, 1.2, 1.0, 1.2, cx, 12.1, zc, 1));
        parts.push(boxPart(THREE, 1.9, 2.8, 1.5, cx, 14.0, fz * (Dp / 2 + 0.6), 1));
        parts.push(col(0.42, 3.0, cx, Hb + 0.1, fz * (Dp / 2 + 0.55), 3, 10));
        parts.push({ geo: new THREE.SphereGeometry(0.32, 10, 8), matrix: xform(THREE, { x: cx, y: Hb + 3.45, z: fz * (Dp / 2 + 0.55) }), part: 3 });
      }
      parts.push(boxPart(THREE, 11, 3.9, 0.16, 0, Hb + 2.85, fz * (Dp / 2 - 0.12), 3));
      for (const cx of [-8.28, 8.28]) {
        parts.push(boxPart(THREE, 3.1, 3.4, 0.14, cx, Hb + 2.7, fz * (Dp / 2 - 0.13), 1));
        parts.push({ geo: new THREE.CylinderGeometry(1.2, 1.2, 0.18, 24), matrix: xform(THREE, { x: cx, y: 9.3, z: fz * (Dp / 2 + 0.05), rx: Math.PI / 2 }), part: 3 });
        parts.push(boxPart(THREE, 5.2, 0.35, 0.3, cx, 7.85, fz * (Dp / 2 + 0.1), 1));
      }
      parts.push(boxPart(THREE, 1.3, 1.1, 0.35, 0, 11.0, fz * (Dp / 2 + 0.12), 1)); // keystone
    }
    placeLandmark(parts, ARCH.x, ARCH.z, ARCH.face, 0.3);
    // Via di San Gregorio: umbrella pines + cypresses running SSE behind the arch
    const [fx, fzz] = fwdOf(ARCH.face + 180); const px = -fzz, pz = fx;
    for (let d = 38; d < 470; d += 21) for (const sd of [-1, 1]) {
      const j = (rng() - 0.5) * 4;
      const x = ARCH.x + fx * (d + j) + px * sd * (15 + rng() * 3), z = ARCH.z + fzz * (d + j) + pz * sd * (15 + rng() * 3);
      const sc = 0.85 + rng() * 0.35;
      extraPines.push(new THREE.Matrix4().compose(new THREE.Vector3(x, groundHeight(x, z) - 0.2, z), new THREE.Quaternion().setFromAxisAngle(_y, rng() * 6.28), new THREE.Vector3(sc, sc * (0.92 + rng() * 0.2), sc)));
    }
    for (let d = 16; d < 120; d += 8.5) for (const sd of [-1, 1]) cypressPts.push([ARCH.x + fx * d + px * sd * 9, ARCH.z + fzz * d + pz * sd * 9, 0.9 + rng() * 0.3]);
    // a few pines flanking the arch on the Colosseum side
    for (const [ox, oz] of ([[-28, -14], [24, -20], [-40, 6], [36, -2]] as const)) {
      const x = ARCH.x + ox, z = ARCH.z + oz;
      extraPines.push(new THREE.Matrix4().compose(new THREE.Vector3(x, groundHeight(x, z) - 0.2, z), new THREE.Quaternion().setFromAxisAngle(_y, rng() * 6.28), new THREE.Vector3(1.05, 1.1, 1.05)));
    }
  }
  // Temple of Venus & Roma: podium, peripteral column stubs, twin brick apses.
  const TEMPLE = { x: -168, z: -96, face: 120 };
  {
    const parts: Part[] = [boxPart(THREE, 50, 3.0, 96, 0, 1.5, 0, 0), boxPart(THREE, 53, 0.5, 99, 0, 0.25, 0, 1)];
    const r2 = mulberry32(41);
    for (const sx of [-1, 1]) for (let k = 0; k < 15; k++) {
      const zc = -42 + k * 6, h = r2() < 0.3 ? 13.5 : 1.2 + r2() * 7.5;
      parts.push(col(0.85, h, sx * 22, 3.0, zc, 3, 16));
      if (h > 13) parts.push(boxPart(THREE, 2.2, 0.9, 2.2, sx * 22, 3 + h + 0.45, zc, 1));
    }
    for (let k = 0; k < 8; k++) { const h = r2() < 0.35 ? 13.5 : 1 + r2() * 6; parts.push(col(0.85, h, -21 + k * 6, 3.0, -46, 3, 16)); parts.push(col(0.85, h * 0.7, -21 + k * 6, 3.0, 46, 3, 16)); }
    // cella long walls (broken courses) and the two back-to-back apses
    for (const sx of [-1, 1]) for (let k = 0; k < 8; k++) { const h = 4 + r2() * 12; parts.push(boxPart(THREE, 2.4, h, 8.2, sx * 12.5, 3 + h / 2, -30 + k * 8.4, 2)); }
    for (const fz of [-1, 1]) {
      const ap = archBand(THREE, 8.2, 10.4, 19, 18); ap.rotateX(-Math.PI / 2);
      parts.push({ geo: ap, matrix: xform(THREE, { y: 3, z: fz * 11, ry: fz > 0 ? 0 : Math.PI }), part: 2 });
      const vault = new THREE.SphereGeometry(10.4, 18, 8, 0, Math.PI, 0, Math.PI / 2);
      parts.push({ geo: vault, matrix: xform(THREE, { y: 22, z: fz * 11, ry: fz > 0 ? Math.PI : 0, sy: 0.55 }), part: 2 });
    }
    placeLandmark(parts, TEMPLE.x, TEMPLE.z, TEMPLE.face, 0);
    // Via Sacra cypresses from the temple toward the Forum
    for (let k = 0; k < 18; k++) for (const sd of [-1, 1]) cypressPts.push([-205 - k * 10.5 + sd * 5, -112 - k * 3.4 + sd * 9, 0.95 + rng() * 0.3]);
  }
  // Forum valley: temple colonnade fragments with entablatures, Arch of Titus.
  {
    const groups = [
      { x: -330, z: -150, face: 110, n: 8, sp: 4.6, h: 11.5, r: 0.72, ent: true },
      { x: -372, z: -112, face: 95, n: 3, sp: 4.2, h: 12.5, r: 0.75, ent: true },
      { x: -300, z: -188, face: 130, n: 6, sp: 5.0, h: 9.5, r: 0.65, ent: false },
      { x: -405, z: -170, face: 80, n: 10, sp: 4.0, h: 8, r: 0.6, ent: false },
    ];
    const r3 = mulberry32(7);
    for (const g of groups) {
      const parts: Part[] = [boxPart(THREE, g.n * g.sp + 4, 3.2, 12, 0, 1.6, 0, 0)];
      for (let i = 0; i < g.n; i++) {
        const h = g.ent ? g.h : g.h * (0.35 + 0.65 * r3());
        parts.push(col(g.r, h, -((g.n - 1) * g.sp) / 2 + i * g.sp, 3.2, 3.5, 3, 14));
        parts.push(boxPart(THREE, g.r * 2.5, 0.7, g.r * 2.5, -((g.n - 1) * g.sp) / 2 + i * g.sp, 3.2 + h + 0.35, 3.5, 1));
      }
      if (g.ent) parts.push(boxPart(THREE, g.n * g.sp + 0.6, 2.6, 2.4, 0, 3.2 + g.h + 2.0, 3.5, 1));
      placeLandmark(parts, g.x, g.z, g.face, 0.5);
    }
    // Arch of Titus (single bay) on the Via Sacra
    const s = new THREE.Shape(); const W = 13.5, H = 15.4;
    s.moveTo(-W / 2, 0); s.lineTo(-2.7, 0); s.lineTo(-2.7, 6.4); s.absarc(0, 6.4, 2.7, Math.PI, 0, true); s.lineTo(2.7, 0); s.lineTo(W / 2, 0); s.lineTo(W / 2, H); s.lineTo(-W / 2, H); s.lineTo(-W / 2, 0);
    const b = extrudeWall(THREE, s, 4.8, 18); b.translate(0, 0, 2.4);
    const parts: Part[] = [{ geo: b, part: 0 }, boxPart(THREE, W + 0.6, 0.5, 5.6, 0, 10.6, 0, 1), boxPart(THREE, W + 0.4, 0.4, 5.4, 0, H + 0.2, 0, 1)];
    for (const fz of [-1, 1]) for (const cx of [-4.4, 4.4]) parts.push(col(0.4, 7.2, cx, 2.6, fz * 2.75, 3, 12));
    placeLandmark(parts, -262, -128, -70, 0.3);
  }
  // cypresses (Cupressus sempervirens): tall flame canopies on the pine shader
  {
    const parts: Part[] = [];
    const trunk = new THREE.CylinderGeometry(0.12, 0.2, 2.4, 6, 1, true); trunk.translate(0, 1.2, 0);
    parts.push({ geo: trunk, part: 0, ao: 0.8 });
    const g = new THREE.IcosahedronGeometry(1, 3);
    const p = g.attributes.position!;
    for (let v = 0; v < p.count; v++) {
      const x = p.getX(v), y = p.getY(v), z = p.getZ(v);
      const k = 1 + 0.12 * noise(x * 3.1 + y * 2.0, z * 3.1 - y * 1.7);
      const taper = y > 0 ? 1 - 0.55 * y * y : 1 - 0.25 * y * y;
      p.setXYZ(v, x * k * taper, y, z * k * taper);
    }
    g.applyMatrix4(xform(THREE, { y: 7.2, sx: 1.25, sy: 6.2, sz: 1.25 }));
    g.computeVertexNormals();
    const nn = g.attributes.normal!; const pp = g.attributes.position!;
    for (let v = 0; v < nn.count; v++) {
      const dx = pp.getX(v), dz = pp.getZ(v), dy = (pp.getY(v) - 7.2) * 0.12;
      const l = Math.hypot(dx, dy, dz) || 1;
      const mx = nn.getX(v) * 0.4 + (dx / l) * 0.6, my = nn.getY(v) * 0.4 + (dy / l) * 0.6, mz = nn.getZ(v) * 0.4 + (dz / l) * 0.6;
      const ml = Math.hypot(mx, my, mz) || 1; nn.setXYZ(v, mx / ml, my / ml, mz / ml);
    }
    parts.push({ geo: g, part: 1, ao: 1 });
    const geo = mergeParts(THREE, parts);
    const { mat, depthMat } = makeWorldMaterial(THREE, { uniforms: shared, vertexShader: PINE_VERT, fragmentShader: PINE_FRAG });
    const mesh = new THREE.InstancedMesh(geo, mat, cypressPts.length);
    cypressPts.forEach(([x, z, s], i) => mesh.setMatrixAt(i, new THREE.Matrix4().compose(new THREE.Vector3(x, groundHeight(x, z) - 0.2, z), new THREE.Quaternion().setFromAxisAngle(_y, i * 2.4), new THREE.Vector3(s, s * (0.9 + (i % 5) * 0.06), s))));
    addMesh(mesh, depthMat);
  }

  return { extraPines };
}
