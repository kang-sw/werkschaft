import type { Three, Scene } from "../three-types.ts";
import type { EngineApi } from "../types.ts";
import type { Part } from "../geom.ts";
import type { createAmphitheatre } from "./amphitheatre.ts";
import { createLandmarks } from "./landmarks.ts";
import { masonryShaders } from "./masonry-shaders.ts";

export async function createCityscape(THREE: Three, engineApi: EngineApi, scene: Scene, signal: AbortSignal, world: Awaited<ReturnType<typeof createAmphitheatre>>) {
  const { P, noise, rng, addMesh } = world;
  const { shared } = engineApi;
  const { mergeParts, xform, smoothstep, clamp, fbm, ridged } = engineApi.geom;
  const { mulberry32 } = engineApi.sky;
  const { makeWorldMaterial } = engineApi.glsl;
  const { SIMPLE_VERT, GROUND_FRAG, CITY_VERT, CITY_FRAG, PINE_VERT, PINE_FRAG } = masonryShaders(engineApi.glsl);
  const _y = new THREE.Vector3(0, 1, 0);
  // ---- ground: polar sweep in ellipse-offset coordinates out to the horizon.
  function groundHeight(x: number, z: number) {
    const r = Math.hypot(x, z);
    if (r < 150) return 0;
    let h = 28 * Math.exp(-(((x + 300) ** 2 + (z - 280) ** 2) / (2 * 170 ** 2)));
    h += 22 * Math.exp(-(((x - 320) ** 2 + (z - 330) ** 2) / (2 * 190 ** 2)));
    h += 18 * Math.exp(-(((x - 260) ** 2 + (z + 330) ** 2) / (2 * 170 ** 2)));
    h += fbm(noise, x * 0.0012, z * 0.0012, 4) * 30 * smoothstep(400, 1800, r);
    h += ridged(noise, x * 0.00026 + 3.1, z * 0.00026 - 1.7, 6) * 430 * smoothstep(4300, 7200, r);
    return h * smoothstep(150, 270, r);
  }
  {
    const ds = [49.5, 44, 38, 30, 22, 14, 7, 2, 0, -3, -8, -9.5, -16, -28, -45, -66, -82, -110, -150, -210, -290, -400, -560, -780, -1080, -1500, -2100, -2900, -3800, -4700, -5600, -6600, -7600, -8600];
    const NT = 400; const rows = ds.length;
    const pos = new Float32Array(rows * (NT + 1) * 3); const aS = new Float32Array(rows * (NT + 1));
    for (let i = 0; i < rows; i++) {
      for (let j = 0; j <= NT; j++) {
        const p = P((j / NT) * Math.PI * 2, ds[i]!); const o = i * (NT + 1) + j;
        pos[o * 3] = p.x; pos[o * 3 + 1] = groundHeight(p.x, p.z); pos[o * 3 + 2] = p.z; aS[o] = ds[i]!;
      }
    }
    const idx = [];
    for (let i = 0; i < rows - 1; i++) for (let j = 0; j < NT; j++) {
      const a = i * (NT + 1) + j, b = a + 1, c = a + NT + 1, d = c + 1;
      idx.push(a, c, b, b, c, d);
    }
    const g = new THREE.BufferGeometry();
    g.setAttribute('position', new THREE.BufferAttribute(pos, 3));
    g.setAttribute('aS', new THREE.BufferAttribute(aS, 1));
    g.setIndex(idx); g.computeVertexNormals();
    // Fix winding so normals face up.
    if (g.attributes.normal!.getY(NT + 5) < 0) { const ix = g.index!.array; for (let i = 0; i < ix.length; i += 3) { const t = ix[i + 1]!; ix[i + 1] = ix[i + 2]!; ix[i + 2] = t; } g.computeVertexNormals(); }
    const { mat } = makeWorldMaterial(THREE, { uniforms: shared, vertexShader: SIMPLE_VERT, fragmentShader: GROUND_FRAG, castShadow: false });
    const mesh = new THREE.Mesh(g, mat); mesh.frustumCulled = false; scene.add(mesh);
  }

  await engineApi.yieldBuild(signal);

  // ---- city blocks (Roman ochres, terracotta roofs, shutters, lit windows)
  // first three entries also seed the pine parks; the rest only clear the city
  // (Forum valley NW, Via di San Gregorio avenue SSE of the Arch)
  const parks: [number, number, number][] = [[-300, 280, 230], [320, 330, 210], [260, -330, 190], [0, 0, 250], [-360, -130, 190], [-10, 360, 120], [70, 470, 110]];
  const roadSegs: [number, number, number, number][] = [[-70, -100, -1500, -1750], [-100, 70, -760, 1600], [120, 10, 1800, 640], [60, -110, 520, -1600], [-600, -1000, 900, -1200]];
  const segD = (x: number, z: number, s: [number, number, number, number]) => { const [ax, az, bx, bz] = s; const px = x - ax, pz = z - az, vx = bx - ax, vz = bz - az; const h = clamp((px * vx + pz * vz) / (vx * vx + vz * vz), 0, 1); return Math.hypot(px - vx * h, pz - vz * h); };
  const nearRoad = (x: number, z: number, w: number) => roadSegs.some((s) => segD(x, z, s) < w);
  {
    const box = new THREE.BoxGeometry(1, 1, 1); box.translate(0, 0.5, 0);
    const mats = []; const aB = [];
    let tries = 0;
    while (mats.length < 1500 && tries++ < 20000) {
      const a = rng() * Math.PI * 2; const r = 270 + Math.pow(rng(), 0.8) * 1500;
      const x = Math.cos(a) * r, z = Math.sin(a) * r;
      if (parks.some(([px, pz, pr]) => Math.hypot(x - px, z - pz) < pr)) continue;
      if (nearRoad(x, z, 22)) continue;
      const w = 14 + rng() * 22, dpt = 12 + rng() * 20; const h = 11 + rng() * 15 + (rng() < 0.08 ? 10 : 0);
      const rot = Math.floor(noise(x * 0.002, z * 0.002) * 3) * 0.35 + 0.2;
      const base = groundHeight(x, z) - 1.5;
      const m = new THREE.Matrix4().compose(new THREE.Vector3(x, base, z), new THREE.Quaternion().setFromAxisAngle(_y, rot), new THREE.Vector3(w, h + 1.5, dpt));
      mats.push(m); aB.push(rng(), rng(), rng() < 0.75 ? 1 : 0, h + 1.5);
    }
    box.setAttribute('aB', new THREE.InstancedBufferAttribute(new Float32Array(aB), 4));
    const { mat, depthMat } = makeWorldMaterial(THREE, { uniforms: shared, vertexShader: CITY_VERT, fragmentShader: CITY_FRAG });
    const mesh = new THREE.InstancedMesh(box, mat, mats.length);
    mats.forEach((m, i) => mesh.setMatrixAt(i, m));
    addMesh(mesh, depthMat);
    // A few church domes on drums for the skyline.
    const dome = new THREE.SphereGeometry(1, 20, 10, 0, Math.PI * 2, 0, Math.PI / 2); dome.translate(0, 1.0, 0);
    const drum = new THREE.CylinderGeometry(1, 1, 1, 20, 1); drum.translate(0, 0.5, 0);
    const lant = new THREE.CylinderGeometry(0.16, 0.18, 0.5, 8); lant.translate(0, 2.2, 0);
    const dg = mergeParts(THREE, [{ geo: dome }, { geo: drum }, { geo: lant }]);
    const dMats = []; const dB = [];
    for (const [x, z, s] of ([[-820, -620, 26], [-1350, -300, 40], [700, -900, 22], [-560, 1300, 24], [1200, 260, 20], [-1650, -1200, 30], [980, 1240, 18]] as [number, number, number][])) {
      const base = groundHeight(x, z) + 18;
      dMats.push(new THREE.Matrix4().compose(new THREE.Vector3(x, base, z), new THREE.Quaternion(), new THREE.Vector3(s * 0.5, s * 0.55, s * 0.5)));
      dB.push(0.95, 0.1, 0, s * 0.55 * 2.4);
      const bm = new THREE.Matrix4().compose(new THREE.Vector3(x, base - 22, z), new THREE.Quaternion(), new THREE.Vector3(s * 1.4, 24, s * 1.9));
      mats.push(bm);
    }
    dg.setAttribute('aB', new THREE.InstancedBufferAttribute(new Float32Array(dB), 4));
    const dmesh = new THREE.InstancedMesh(dg, mat, dMats.length);
    dMats.forEach((m, i) => dmesh.setMatrixAt(i, m));
    addMesh(dmesh, depthMat);
  }

  await engineApi.yieldBuild(signal);

  const { extraPines } = createLandmarks(THREE, engineApi, world, groundHeight);
  await engineApi.yieldBuild(signal);

  // ---- umbrella pines (Pinus pinea) in the parks and along the avenues
  {
    const parts: Part[] = [];
    const trunk = new THREE.CylinderGeometry(0.22, 0.38, 11.5, 7, 3, true); trunk.translate(0, 5.75, 0);
    const tm = new THREE.Matrix4().makeRotationZ(0.06);
    parts.push({ geo: trunk, matrix: tm, part: 0, ao: 0.8 });
    const b1 = new THREE.CylinderGeometry(0.12, 0.2, 4.2, 5); b1.translate(0, 2.1, 0);
    parts.push({ geo: b1, matrix: xform(THREE, { x: 0.6, y: 10.2, rz: -0.7 }), part: 0, ao: 0.8 });
    parts.push({ geo: b1, matrix: xform(THREE, { x: 0.4, y: 10.6, rz: 0.6, ry: 1.9 }), part: 0, ao: 0.8 });
    const pr = mulberry32(5);
    const centre = new THREE.Vector3(0.8, 13.3, 0);
    for (let i = 0; i < 9; i++) {
      const g = new THREE.IcosahedronGeometry(1, 2);
      const p = g.attributes.position!;
      for (let v = 0; v < p.count; v++) {
        const x = p.getX(v), y = p.getY(v), z = p.getZ(v);
        const k = 1 + 0.22 * noise(x * 1.7 + i * 3.1, z * 1.7 + y * 1.3);
        p.setXYZ(v, x * k, Math.max(y * k, -0.35), z * k);
      }
      const a = (i / 9) * Math.PI * 2 + pr() * 0.5; const rr = i === 0 ? 0 : 2.6 + pr() * 1.6;
      const s = i === 0 ? 3.4 : 2.4 + pr() * 1.0;
      g.applyMatrix4(xform(THREE, { x: centre.x + Math.cos(a) * rr, y: centre.y + (i === 0 ? 0.6 : pr() * 0.8 - 0.2), z: Math.sin(a) * rr, sx: s, sy: s * 0.5, sz: s }));
      g.computeVertexNormals();
      const nn = g.attributes.normal!; const pp = g.attributes.position!;
      for (let v = 0; v < nn.count; v++) {
        const dx = pp.getX(v) - centre.x, dy = (pp.getY(v) - centre.y) * 2.2, dz = pp.getZ(v);
        const l = Math.hypot(dx, dy, dz) || 1;
        const mx = nn.getX(v) * 0.35 + (dx / l) * 0.65, my = nn.getY(v) * 0.35 + (dy / l) * 0.65, mz = nn.getZ(v) * 0.35 + (dz / l) * 0.65;
        const ml = Math.hypot(mx, my, mz) || 1; nn.setXYZ(v, mx / ml, my / ml, mz / ml);
      }
      parts.push({ geo: g, part: 1, ao: 1 });
    }
    const geo = mergeParts(THREE, parts);
    const mats = [];
    let tries = 0;
    while (mats.length < 270 && tries++ < 8000) {
      let x, z;
      if (mats.length < 190) {
        const [px, pz, prr] = parks[Math.floor(rng() * 3)]!;
        const a = rng() * Math.PI * 2, r = Math.sqrt(rng()) * prr * 0.95; x = px + Math.cos(a) * r; z = pz + Math.sin(a) * r;
      } else {
        const s = roadSegs[Math.floor(rng() * roadSegs.length)]!; const f = 0.08 + rng() * 0.5; const side = rng() < 0.5 ? -1 : 1;
        const vx = s[2] - s[0], vz = s[3] - s[1]; const l = Math.hypot(vx, vz);
        x = s[0] + vx * f + (-vz / l) * 14 * side; z = s[1] + vz * f + (vx / l) * 14 * side;
      }
      if (Math.hypot(x / 1.1, z) < 150) continue;
      const sc = 0.75 + rng() * 0.55;
      mats.push(new THREE.Matrix4().compose(new THREE.Vector3(x, groundHeight(x, z) - 0.2, z), new THREE.Quaternion().setFromAxisAngle(_y, rng() * 6.28), new THREE.Vector3(sc, sc * (0.9 + rng() * 0.25), sc)));
    }
    for (const m of extraPines) mats.push(m);
    const { mat, depthMat } = makeWorldMaterial(THREE, { uniforms: shared, vertexShader: PINE_VERT, fragmentShader: PINE_FRAG });
    const mesh = new THREE.InstancedMesh(geo, mat, mats.length);
    mats.forEach((m, i) => mesh.setMatrixAt(i, m));
    addMesh(mesh, depthMat);
  }

  return { groundHeight };
}
