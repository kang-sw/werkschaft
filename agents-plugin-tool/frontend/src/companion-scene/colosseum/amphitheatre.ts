import type { Three, Scene, Mesh, Material, BufferGeometry, Vec3Tuple } from "../three-types.ts";
import type { EngineApi } from "../types.ts";
import type { Part, Arch } from "../geom.ts";
import { masonryShaders } from "./masonry-shaders.ts";

export async function createAmphitheatre(THREE: Three, engineApi: EngineApi, scene: Scene, signal: AbortSignal) {
  const { shared } = engineApi;
  const { mergeParts, boxPart, xform, arcadeShape, extrudeWall, archBand, halfColumn, clamp, createNoise2D, fbm } = engineApi.geom;
  const { mulberry32 } = engineApi.sky;
  const { makeWorldMaterial, attachDepth } = engineApi.glsl;
  const { MASONRY_VERT, MASONRY_FRAG } = masonryShaders(engineApi.glsl);
  const A = 94, B = 78, NB = 80, INTACT = 9999;
  function makeEllipse() {
    const P = (t: number, d: number) => {
      const c = Math.cos(t), s = Math.sin(t);
      let nx = B * c, nz = A * s; const l = Math.hypot(nx, nz); nx /= l; nz /= l;
      return { x: A * c - nx * d, z: B * s - nz * d, nx, nz };
    };
    const NS = 8192; const t0 = Math.PI / 2; const cum = new Float64Array(NS + 1);
    let prev = P(t0, 0);
    for (let i = 1; i <= NS; i++) {
      const p = P(t0 + (i / NS) * Math.PI * 2, 0);
      cum[i] = cum[i - 1]! + Math.hypot(p.x - prev.x, p.z - prev.z); prev = p;
    }
    const total = cum[NS]!;
    const tAt = (s: number) => {
      s = ((s % total) + total) % total;
      let lo = 0, hi = NS;
      while (hi - lo > 1) { const m = (lo + hi) >> 1; if (cum[m]! <= s) lo = m; else hi = m; }
      const f = (s - cum[lo]!) / Math.max(cum[hi]! - cum[lo]!, 1e-9);
      return t0 + ((lo + f) / NS) * Math.PI * 2;
    };
    const T = [];
    for (let k = 0; k <= NB; k++) T.push(tAt(((k - 0.5) * total) / NB));
    return { P, T, total };
  }

  // ---------------------------------------------------------------- protos
  function entab(THREE: Three, Wx: number, y0: number, archH: number, friezeH: number, cornH: number, parts: Part[]) {
    parts.push(boxPart(THREE, Wx + 0.06, archH, 0.75, 0, y0 + archH / 2, 0.1, 1, 0.8));
    parts.push(boxPart(THREE, Wx, friezeH, 0.6, 0, y0 + archH + friezeH / 2, 0.04, 1));
    const c0 = y0 + archH + friezeH;
    parts.push(boxPart(THREE, Wx + 0.1, cornH * 0.3, 0.9, 0, c0 + cornH * 0.15, 0.2, 1, 0.85));
    parts.push(boxPart(THREE, Wx + 0.16, cornH * 0.7, 1.15, 0, c0 + cornH * 0.65, 0.32, 1));
  }
  function archDress(THREE: Three, W: number, aw: number, sp: number, parts: Part[], proud = 0.14) {
    const pw = (W - aw) / 2 + 0.13;
    parts.push(boxPart(THREE, pw, 0.32, proud, aw / 2 + pw / 2, sp, proud / 2, 1));
    parts.push(boxPart(THREE, pw, 0.32, proud, -(aw / 2 + pw / 2), sp, proud / 2, 1));
    parts.push({ geo: archBand(THREE, aw / 2, aw / 2 + 0.34, proud, 18), matrix: xform(THREE, { y: sp }), part: 1 });
    parts.push(boxPart(THREE, 0.48, 0.72, proud + 0.06, 0, sp + aw / 2 + 0.2, (proud + 0.06) / 2, 1));
  }
  function protoR0S1(THREE: Three, W: number) {
    const T = 2.4, H = 10.5, aw = 4.2, sp = 4.9, Wx = W + 0.26, hx = W / 2;
    const parts: Part[] = [{ geo: extrudeWall(THREE, arcadeShape(THREE, Wx, H, { y0: 0, w: aw, spring: sp }), T, 18), part: 0 }];
    parts.push({ geo: halfColumn(THREE, 0.46, 7.6, 18), matrix: xform(THREE, { x: hx, y: 1.0 + 3.8 }), part: 1 });
    parts.push(boxPart(THREE, 1.2, 1.0, 0.78, hx, 0.5, 0.2, 1, 0.8));
    parts.push(boxPart(THREE, 1.12, 0.22, 0.66, hx, 8.71, 0.2, 1));
    parts.push(boxPart(THREE, 1.22, 0.26, 0.72, hx, 8.95, 0.22, 1));
    archDress(THREE, W, aw, sp, parts);
    entab(THREE, Wx, 9.08, 0.6, 0.48, 0.94, parts);
    return { geo: mergeParts(THREE, parts), arch: [aw / 2, sp, T], H };
  }
  function protoR0Upper(THREE: Three, W: number, { H, sp, colH, capH, archH, friezeH, cornH }: Record<"H" | "sp" | "colH" | "capH" | "archH" | "friezeH" | "cornH", number>) {
    const T = 2.4, aw = 4.2, Wx = W + 0.26, hx = W / 2, base = 1.15;
    const parts: Part[] = [{ geo: extrudeWall(THREE, arcadeShape(THREE, Wx, H, null, [{ w: aw, y0: base, spring: sp }]), T, 18), part: 0 }];
    parts.push(boxPart(THREE, Wx, base, 0.55, 0, base / 2, 0.12, 1, 0.9));
    parts.push(boxPart(THREE, Wx + 0.04, 0.16, 0.72, 0, base + 0.02, 0.2, 1));
    parts.push(boxPart(THREE, 1.18, base, 0.82, hx, base / 2, 0.32, 1, 0.9));
    parts.push(boxPart(THREE, 1.05, 0.25, 0.72, hx, base + 0.125, 0.25, 1));
    parts.push({ geo: halfColumn(THREE, 0.42, colH, 18), matrix: xform(THREE, { x: hx, y: base + 0.25 + colH / 2 }), part: 1 });
    const c0 = base + 0.25 + colH;
    parts.push(boxPart(THREE, 1.0, capH * 0.7, 0.62, hx, c0 + capH * 0.35, 0.22, 1));
    parts.push(boxPart(THREE, 1.2, capH * 0.3, 0.72, hx, c0 + capH * 0.85, 0.24, 1));
    archDress(THREE, W, aw, sp, parts);
    entab(THREE, Wx, c0 + capH, archH, friezeH, cornH, parts);
    return { geo: mergeParts(THREE, parts), arch: [aw / 2, sp, T], H };
  }
  function protoAttic(THREE: Three, W: number, windowed: boolean) {
    const T = 2.4, H = 14.6, Wx = W + 0.26, hx = W / 2;
    const holes: Arch[] = windowed ? [{ rect: true, spring: 0, w: 1.5, y0: 4.6, y1: 7.0 }] : [];
    const parts: Part[] = [{ geo: extrudeWall(THREE, arcadeShape(THREE, Wx, H, null, holes), T, 4), part: 0 }];
    parts.push(boxPart(THREE, Wx, 1.3, 0.48, 0, 0.65, 0.1, 1, 0.9));
    parts.push(boxPart(THREE, 0.95, 11.1, 0.3, hx, 1.3 + 5.55, 0.15, 1));
    parts.push(boxPart(THREE, 1.15, 0.4, 0.42, hx, 1.5, 0.2, 1));
    parts.push(boxPart(THREE, 1.15, 0.6, 0.44, hx, 12.7, 0.2, 1));
    if (windowed) parts.push(boxPart(THREE, 2.0, 0.22, 0.3, 0, 4.5, 0.12, 1));
    for (const cx of [-W * 0.3, 0, W * 0.3]) parts.push(boxPart(THREE, 0.42, 0.55, 0.55, cx, 10.9, 0.27, 1, 0.85));
    parts.push(boxPart(THREE, Wx, 0.5, 0.6, 0, 13.25, 0.06, 1));
    parts.push(boxPart(THREE, Wx + 0.14, 1.1, 1.12, 0, 14.05, 0.3, 1));
    return { geo: mergeParts(THREE, parts), arch: [0, 0, T], H };
  }
  function protoRing(THREE: Three, W: number, { T, H, ground = null, holes = [], part = 0, pilaster = false, band = 0, string = null, aw = 0 }: { T: number; H: number; ground?: Arch | null; holes?: Arch[]; part?: number; pilaster?: boolean; band?: number; string?: number | null; aw?: number }) {
    const Wx = W + 0.2;
    const parts: Part[] = [{ geo: extrudeWall(THREE, arcadeShape(THREE, Wx, H, ground, holes), T, 14), part }];
    if (pilaster) parts.push(boxPart(THREE, 0.75, H - band - 0.6, 0.2, W / 2, 0.6 + (H - band - 0.6) / 2, 0.1, part === 2 ? 1 : 1));
    if (band > 0) parts.push(boxPart(THREE, Wx + 0.06, band, 0.5, 0, H - band / 2, 0.1, 1, 0.9));
    if (string) parts.push(boxPart(THREE, Wx + 0.04, 0.35, 0.3, 0, string, 0.08, 1));
    if (ground && aw) archDress(THREE, W, ground.w, ground.spring, parts, 0.1);
    return { geo: mergeParts(THREE, parts), arch: ground ? [ground.w / 2, ground.spring, T] : (holes[0] && !holes[0].rect ? [holes[0].w / 2, holes[0].spring, T] : [0, 0, T]), H };
  }
  function radialShape(THREE: Three, Lr: number) {
    const s = new THREE.Shape();
    const g = { cx: 9.2, w: 3.0, spring: 4.0 }; const a = g.w / 2;
    s.moveTo(0, 0); s.lineTo(g.cx - a, 0); s.lineTo(g.cx - a, g.spring);
    s.absarc(g.cx, g.spring, a, Math.PI, 0, true);
    s.lineTo(g.cx + a, 0); s.lineTo(Lr, 0); s.lineTo(Lr, 4.0); s.lineTo(0, 30); s.lineTo(0, 0);
    for (const u of [{ cx: 18.7, w: 2.4, y0: 0.35, sp: 3.2 }, { cx: 28.6, w: 1.8, y0: 0.35, sp: 2.3 }, { cx: 9.2, w: 2.4, y0: 11.0, sp: 12.8 }, { cx: 18.7, w: 2.0, y0: 8.6, sp: 10.2 }, { cx: 3.6, w: 1.6, y0: 16.5, sp: 18.0 }]) {
      const h = new THREE.Path(); const b = u.w / 2;
      h.moveTo(u.cx - b, u.y0); h.lineTo(u.cx + b, u.y0); h.lineTo(u.cx + b, u.sp);
      h.absarc(u.cx, u.sp, b, 0, Math.PI, false); h.lineTo(u.cx - b, u.y0);
      s.holes.push(h);
    }
    return s;
  }

  // ---------------------------------------------------------------- builder


  const E = makeEllipse();
  const { P, T } = E;
  const noise = createNoise2D(1771);
  const rng = mulberry32(80);
  const n1 = (x: number, z: number, f = 0.03) => clamp(fbm(noise, x * f, z * f, 3) * 1.5, -1, 1);


  function masonryMaterial(arch: number[], y0: number, worldUV = 0, bayDefault = [INTACT, 0, 0.37, 0]) {
    const uniforms = {
      ...shared,
      uArch: { value: new THREE.Vector4(arch[0]!, arch[1]!, arch[2]!, y0) },
      uBayDefault: { value: new THREE.Vector4(...bayDefault) },
      uWorldUV: { value: worldUV },
    };
    const m = makeWorldMaterial(THREE, { uniforms, vertexShader: MASONRY_VERT, fragmentShader: MASONRY_FRAG, side: THREE.DoubleSide });

    return m;
  }
  function addMesh(mesh: Mesh, depthMat: Material | null) {
    attachDepth(mesh, depthMat);
    mesh.frustumCulled = false;
    scene.add(mesh);
    return mesh;
  }

  // ---- ruin profiles (world clip height at a bay boundary)
  const zOut = (k: number) => P(T[k]!, 0).z;
  const ptAt = (k: number, d: number) => P(T[k]!, d);
  const slotBay = (k: number) => k === 79 || k === 0 || k === 1;
  const clipFns = {
    R0: (k: number) => { const z = zOut(k); if (z < 6) return INTACT; const p = ptAt(k, 0); return 0.5 + 1.6 * (0.5 + 0.5 * n1(p.x, p.z, 0.2)); },
    R1: (k: number) => { const z = zOut(k); if (z < 14) return INTACT; const p = ptAt(k, 6.9); return 22.3 + 2.6 * n1(p.x, p.z, 0.05); },
    R2: (k: number) => { const p = ptAt(k, 12.5); const v = 26 + 4.6 * n1(p.x + 50, p.z, 0.04); return v > 30 ? INTACT : v; },
    R3: (k: number) => { const p = ptAt(k, 19); return 20.2 + 5.5 * n1(p.x - 80, p.z + 20, 0.05); },
    R4: (k: number) => { const p = ptAt(k, 28); return 14.2 + 5.0 * n1(p.x + 10, p.z - 70, 0.06); },
    R5: (k: number) => { const p = ptAt(k, 38); return 9.0 + 3.2 * n1(p.x + 33, p.z + 9, 0.07); },
    RAD: (k: number) => { if (k === 79 || k === 2) return INTACT; const p = ptAt(k, 25); return 21 + 9.5 * n1(p.x - 7, p.z + 41, 0.045); },
  };

  // ---- ring instancing
  const _x = new THREE.Vector3(); const _y = new THREE.Vector3(0, 1, 0); const _z = new THREE.Vector3(); const _s = new THREE.Vector3();
  function bayMatrix(k: number, d: number, y0: number, W: number) {
    const p0 = P(T[k]!, d), p1 = P(T[k + 1]!, d);
    const cx = p1.x - p0.x, cz = p1.z - p0.z; const L = Math.hypot(cx, cz);
    _x.set(-cx / L, 0, -cz / L); _z.set(cz / L, 0, -cx / L);
    const m = new THREE.Matrix4().makeBasis(_x, _y, _z);
    m.scale(_s.set(L / W, 1, 1));
    m.setPosition((p0.x + p1.x) / 2, y0, (p0.z + p1.z) / 2);
    return m;
  }
  function ringWidth(d: number) { return (E.total - 2 * Math.PI * d) / NB; }
  function instanceRing({ proto, d, y0, W, clip, skip, lamp = 0, filter }: { proto: { geo: BufferGeometry; arch: number[]; H: number }; d: number; y0: number; W: number; clip?: (k: number) => number; skip?: (k: number) => boolean; lamp?: number; filter?: (k: number) => boolean }) {
    const mats = []; const bays = [];
    for (let k = 0; k < NB; k++) {
      if (skip && skip(k)) continue;
      if (filter && !filter(k)) continue;
      let c0 = clip ? clip(k) : INTACT; let c1 = clip ? clip((k + 1) % NB) : INTACT;
      const top = y0 + proto.H;
      if (c0 >= INTACT && c1 >= INTACT) { bays.push(INTACT, 0); } else {
        if (c0 >= INTACT) c0 = top + 4; if (c1 >= INTACT) c1 = top + 4;
        if (Math.max(c0, c1) < y0 + 0.3) continue;
        if (Math.min(c0, c1) > top + 2) bays.push(INTACT, 0);
        else bays.push((c0 + c1) / 2, (c0 - c1) / W);
      }
      bays.push(rng() * 40, lamp);
      mats.push(bayMatrix(k, d, y0, W));
    }
    if (!mats.length) return null;
    const geo = proto.geo.clone();
    geo.setAttribute('aBay', new THREE.InstancedBufferAttribute(new Float32Array(bays), 4));
    const { mat, depthMat } = masonryMaterial(proto.arch, y0);
    const mesh = new THREE.InstancedMesh(geo, mat, mats.length);
    mats.forEach((m, i) => mesh.setMatrixAt(i, m));
    mesh.instanceMatrix.needsUpdate = true;
    return addMesh(mesh, depthMat);
  }

  // Outer ring R0 (4 storeys)
  const W0 = ringWidth(0);
  const s1 = protoR0S1(THREE, W0);
  const s2 = protoR0Upper(THREE, W0, { H: 11.8, sp: 5.3, colH: 7.0, capH: 0.4, archH: 0.6, friezeH: 1.4, cornH: 1.0 });
  const s3 = protoR0Upper(THREE, W0, { H: 11.6, sp: 5.2, colH: 6.7, capH: 0.8, archH: 0.55, friezeH: 1.2, cornH: 0.95 });
  const atA = protoAttic(THREE, W0, true); const atB = protoAttic(THREE, W0, false);
  instanceRing({ proto: s1, d: 0, y0: 0, W: W0, clip: clipFns.R0, lamp: 1 });
  instanceRing({ proto: s2, d: 0, y0: 10.5, W: W0, clip: clipFns.R0, lamp: 1 });
  instanceRing({ proto: s3, d: 0, y0: 22.3, W: W0, clip: clipFns.R0, lamp: 1 });
  instanceRing({ proto: atA, d: 0, y0: 33.9, W: W0, clip: clipFns.R0, filter: (k: number) => k % 2 === 0 });
  instanceRing({ proto: atB, d: 0, y0: 33.9, W: W0, clip: clipFns.R0, filter: (k: number) => k % 2 === 1 });

  await engineApi.yieldBuild(signal);

  // R1, R2: inner travertine arcades
  const W1 = ringWidth(6.9);
  instanceRing({ proto: protoRing(THREE, W1, { T: 2.0, H: 10.5, ground: { y0: 0, w: 3.9, spring: 4.6 }, pilaster: true, band: 1.3, aw: 1 }), d: 6.9, y0: 0, W: W1, clip: clipFns.R1, lamp: 1 });
  instanceRing({ proto: protoRing(THREE, W1, { T: 2.0, H: 11.8, holes: [{ w: 3.8, y0: 0.9, spring: 5.2 }], pilaster: true, band: 1.2 }), d: 6.9, y0: 10.5, W: W1, clip: clipFns.R1, lamp: 1 });
  instanceRing({ proto: protoRing(THREE, W1, { T: 2.0, H: 11.6, holes: [{ w: 3.6, y0: 0.9, spring: 5.0 }], pilaster: true, band: 1.1 }), d: 6.9, y0: 22.3, W: W1, clip: clipFns.R1 });
  const W2 = ringWidth(12.5);
  instanceRing({ proto: protoRing(THREE, W2, { T: 1.8, H: 10.5, ground: { y0: 0, w: 3.4, spring: 4.2 }, band: 0.6 }), d: 12.5, y0: 0, W: W2, clip: clipFns.R2 });
  instanceRing({ proto: protoRing(THREE, W2, { T: 1.8, H: 11.8, holes: [{ w: 3.2, y0: 0.4, spring: 5.0 }], band: 0.6 }), d: 12.5, y0: 10.5, W: W2, clip: clipFns.R2 });
  instanceRing({ proto: protoRing(THREE, W2, { T: 1.8, H: 7.7, holes: [{ w: 2.6, y0: 0.5, spring: 3.8 }], band: 0.5 }), d: 12.5, y0: 22.3, W: W2, clip: clipFns.R2 });
  // R3-R5: brick-faced radial-cavea rings (open slot for the elevator)
  const W3 = ringWidth(19), W4 = ringWidth(28), W5 = ringWidth(38);
  instanceRing({ proto: protoRing(THREE, W3, { T: 1.6, H: 25.5, ground: { y0: 0, w: 3.0, spring: 4.0 }, holes: [{ w: 2.4, y0: 10.5, spring: 13 }, { w: 1.5, y0: 18.5, spring: 20.3 }], part: 2, string: 9.9 }), d: 19, y0: 0, W: W3, clip: clipFns.R3, skip: slotBay });
  instanceRing({ proto: protoRing(THREE, W4, { T: 1.3, H: 19, ground: { y0: 0, w: 2.8, spring: 3.6 }, holes: [{ w: 2.2, y0: 9.6, spring: 11.6 }], part: 2, string: 9.0 }), d: 28, y0: 0, W: W4, clip: clipFns.R4, skip: slotBay });
  instanceRing({ proto: protoRing(THREE, W5, { T: 1.1, H: 12, ground: { y0: 0, w: 2.4, spring: 3.0 }, holes: [{ w: 1.6, y0: 7.0, spring: 8.6 }], part: 2 }), d: 38, y0: 0, W: W5, clip: clipFns.R5, skip: slotBay });
  // Podium (arena wall) with marble cap + veneer, and a buried hypogeum ring.
  const WP = ringWidth(49.5);
  {
    const Wx = WP + 0.12, Tp = 1.0;
    const parts: Part[] = [{ geo: extrudeWall(THREE, arcadeShape(THREE, Wx, 10, null, [{ rect: true, spring: 0, w: 1.1, y0: 0.3, y1: 2.5 }]), Tp, 2), part: 2 }];
    parts.push(boxPart(THREE, Wx + 0.04, 0.32, 1.5, 0, 10.16, -0.45, 3));
    parts.push(boxPart(THREE, Wx + 0.02, 4.1, 0.08, 0, 7.95, -Tp - 0.04, 3));
    instanceRing({ proto: { geo: mergeParts(THREE, parts), arch: [0, 0, Tp], H: 10 }, d: 49.5, y0: -6, W: WP });
  }
  {
    const WH = ringWidth(53.5);
    const geo = mergeParts(THREE, [{ geo: extrudeWall(THREE, arcadeShape(THREE, WH + 0.12, 5.4, null, [{ w: 1.3, y0: 0.3, spring: 1.8 }]), 0.9, 8), part: 6 }]);
    const mesh = instanceRing({ proto: { geo, arch: [0, 0, 0.9], H: 5.4 }, d: 53.5, y0: -6, W: WH });
    if (mesh) { const a = mesh.geometry.attributes.aBay!; for (let i = 0; i < a.count; i++) a.setX(i, -999); a.needsUpdate = true; }
  }

  // Radial walls with raked tops + corridor arches.
  {
    const Lr = 49.5 - 14.3, Tr = 1.2;
    const g = extrudeWall(THREE, radialShape(THREE, Lr), Tr, 12);
    const geo = mergeParts(THREE, [{ geo: g, part: 2 }]);
    const mats = []; const bays = [];
    for (let k = 0; k < NB; k++) {
      if (k === 0 || k === 1) continue;
      const p = P(T[k]!, 14.3);
      _x.set(-p.nx, 0, -p.nz); _z.set(p.nz, 0, -p.nx);
      const m = new THREE.Matrix4().makeBasis(_x, _y, _z);
      m.setPosition(p.x + _z.x * Tr / 2, 0, p.z + _z.z * Tr / 2);
      const c = clipFns.RAD(k);
      bays.push(c, c >= INTACT ? 0 : -0.25, rng() * 40, 0);
      mats.push(m);
    }
    geo.setAttribute('aBay', new THREE.InstancedBufferAttribute(new Float32Array(bays), 4));
    const { mat, depthMat } = masonryMaterial([0, 0, Tr], 0);
    const mesh = new THREE.InstancedMesh(geo, mat, mats.length);
    mats.forEach((m, i) => mesh.setMatrixAt(i, m));
    addMesh(mesh, depthMat);
  }

  // Terminal brick buttresses where the outer ring breaks off.
  {
    const parts: Part[] = [];
    for (let k = 0; k < NB; k++) {
      const a = clipFns.R0(k) >= INTACT, b = clipFns.R0((k + 1) % NB) >= INTACT;
      if (a === b) continue;
      const kk = a ? k : (k + 1) % NB;               // last intact boundary
      const dir = a ? 1 : -1;                         // towards the ruined side in bay-index space
      const p = P(T[kk]!, 0); const q = P(T[(kk + dir + NB) % NB]!, 0);
      const tx = q.x - p.x, tz = q.z - p.z; const tl = Math.hypot(tx, tz);
      const xa = new THREE.Vector3(tx / tl, 0, tz / tl); const ya = new THREE.Vector3(0, 1, 0);
      const za = new THREE.Vector3().crossVectors(xa, ya);
      const inward = new THREE.Vector3(-p.nx, 0, -p.nz);
      const s = new THREE.Shape(); s.moveTo(0, 0); s.lineTo(11.5, 0); s.lineTo(9.5, 6); s.lineTo(4.5, 26); s.lineTo(1.2, 46); s.lineTo(0, 47.5); s.lineTo(0, 0);
      const g = new THREE.ExtrudeGeometry(s, { depth: 9.4, bevelEnabled: false, curveSegments: 2 });
      if (za.dot(inward) < 0) g.translate(0, 0, -9.4);
      const m = new THREE.Matrix4().makeBasis(xa, ya, za); m.setPosition(p.x - xa.x * 0.6, 0, p.z - xa.z * 0.6);
      parts.push({ geo: g, matrix: m, part: 2, ao: 0.95 });
    }
    if (parts.length) { const { mat, depthMat } = masonryMaterial([0, 0, 0], 0, 1); addMesh(new THREE.Mesh(mergeParts(THREE, parts), mat), depthMat); }
  }

  await engineApi.yieldBuild(signal);

  // Gallery floors between R0 and R2 where the walls survive.
  {
    const pos: number[] = []; const nor: number[] = [];
    const quad = (a: Vec3Tuple, b: Vec3Tuple, c: Vec3Tuple, d: Vec3Tuple, ny: number) => { for (const v of (ny > 0 ? [a, b, c, a, c, d] : [a, c, b, a, d, c])) { pos.push(v[0], v[1], v[2]); nor.push(0, ny, 0); } };
    for (const y of [10.5, 22.3]) {
      for (let k = 0; k < NB; k++) {
        const r0a = clipFns.R0(k), r0b = clipFns.R0((k + 1) % NB), r1a = clipFns.R1(k), r1b = clipFns.R1((k + 1) % NB);
        if (Math.min(r0a, r0b, r1a, r1b) < y + 1.5) continue;
        const a0 = P(T[k]!, 2.3), a1 = P(T[k + 1]!, 2.3), b0 = P(T[k]!, 12.6), b1 = P(T[k + 1]!, 12.6);
        const v = (p: { x: number; z: number }, yy: number): Vec3Tuple => [p.x, yy, p.z];
        quad(v(a0, y), v(b0, y), v(b1, y), v(a1, y), 1);
        quad(v(a0, y - 0.55), v(b0, y - 0.55), v(b1, y - 0.55), v(a1, y - 0.55), -1);
      }
    }
    const g = new THREE.BufferGeometry();
    g.setAttribute('position', new THREE.BufferAttribute(new Float32Array(pos), 3));
    g.setAttribute('normal', new THREE.BufferAttribute(new Float32Array(nor), 3));
    const geo = mergeParts(THREE, [{ geo: g, part: 0, ao: 0.9 }]);
    const { mat, depthMat } = masonryMaterial([0, 0, 0], 0, 1);
    addMesh(new THREE.Mesh(geo, mat), depthMat);
  }

  // Seating sweeps over the cavea rake: restored marble sector + ruined sector.
  {
    const pos: number[] = []; const nor: number[] = []; const partA: number[] = [];
    const pushTri = (a: Vec3Tuple, b: Vec3Tuple, c: Vec3Tuple, n: Vec3Tuple, part: number) => { for (const v of [a, b, c]) { pos.push(v[0], v[1], v[2]); nor.push(n[0], n[1], n[2]); partA.push(part); } };
    const sectors = [{ t0: 3.7, t1: 4.2, part: 3, ruined: false }, { t0: 4.6, t1: 5.6, part: 7, ruined: true }];
    for (const sc of sectors) {
      const segs = Math.round((sc.t1 - sc.t0) * 52);
      for (let i = 0; i < segs; i++) {
        const ta = sc.t0 + ((sc.t1 - sc.t0) * i) / segs, tb = sc.t0 + ((sc.t1 - sc.t0) * (i + 1)) / segs;
        const pm = P((ta + tb) / 2, 30);
        const lim = sc.ruined ? 6 + Math.floor(40 * (0.5 + 0.5 * n1(pm.x, pm.z, 0.06))) : 44;
        for (let j = 0; j < 44; j++) {
          if (j > lim) break;
          if (sc.ruined && noise(pm.x * 0.3 + j * 0.7, pm.z * 0.3) > 0.55) continue;
          const dF = 49.5 - 0.8 * j, dB = dF - 0.8;
          const yT = 4.6 + 0.58 * j, yB = yT - 0.58;
          const fa = P(ta, dF), fb = P(tb, dF), ba = P(ta, dB), bb = P(tb, dB);
          pushTri([fa.x, yT, fa.z], [bb.x, yT, bb.z], [fb.x, yT, fb.z], [0, 1, 0], sc.part);
          pushTri([fa.x, yT, fa.z], [ba.x, yT, ba.z], [bb.x, yT, bb.z], [0, 1, 0], sc.part);
          const nx = -(fa.nx + fb.nx) / 2, nz = -(fa.nz + fb.nz) / 2;
          pushTri([fa.x, yB, fa.z], [fb.x, yB, fb.z], [fb.x, yT, fb.z], [nx, 0, nz], sc.part);
          pushTri([fa.x, yB, fa.z], [fb.x, yT, fb.z], [fa.x, yT, fa.z], [nx, 0, nz], sc.part);
        }
      }
    }
    const g = new THREE.BufferGeometry();
    g.setAttribute('position', new THREE.BufferAttribute(new Float32Array(pos), 3));
    g.setAttribute('normal', new THREE.BufferAttribute(new Float32Array(nor), 3));
    g.setAttribute('aPart', new THREE.BufferAttribute(new Float32Array(partA), 1));
    g.setAttribute('aAO', new THREE.BufferAttribute(new Float32Array(new Array(partA.length).fill(1)), 1));
    const { mat, depthMat } = masonryMaterial([0, 0, 0], 0, 1);
    addMesh(new THREE.Mesh(g, mat), depthMat);
  }

  await engineApi.yieldBuild(signal);

  // Arena: pit floor, plank deck over the east half, timber edge, hypogeum.
  {
    const ring: [number, number][] = []; for (let i = 0; i < 256; i++) { const p = P((i / 256) * Math.PI * 2, 50.4); ring.push([p.x, p.z]); }
    const clipX = (pts: [number, number][], x0: number) => {
      const out: [number, number][] = [];
      for (let i = 0; i < pts.length; i++) {
        const a = pts[i]!, b = pts[(i + 1) % pts.length]!; const ia = a[0] >= x0, ib = b[0] >= x0;
        if (ia) out.push(a);
        if (ia !== ib) { const f = (x0 - a[0]) / (b[0] - a[0]); out.push([x0, a[1] + (b[1] - a[1]) * f]); }
      }
      return out;
    };
    const shapeGeo = (pts: [number, number][], y: number) => {
      const s = new THREE.Shape(pts.map(([x, z]) => new THREE.Vector2(x, -z)));
      const g = new THREE.ShapeGeometry(s, 1); g.rotateX(-Math.PI / 2); g.translate(0, y, 0); return g;
    };
    const parts: Part[] = [{ geo: shapeGeo(ring, -6), part: 5 }, { geo: shapeGeo(clipX(ring, 3.5), 0), part: 4 }];
    const zMax = 27.3;
    parts.push(boxPart(THREE, 0.35, 0.5, zMax * 2, 3.68, -0.25, 0, 4, 0.8));
    for (let z = -24; z <= 24; z += 3) parts.push(boxPart(THREE, 0.3, 5.75, 0.3, 3.8, -3.1, z, 4, 0.7));
    for (let z = -21; z <= 21; z += 3) {
      if (Math.abs(z) < 2) continue;
      const xm = 39.0 * Math.sqrt(Math.max(0, 1 - (z / 23.6) ** 2)); if (xm < 4) continue;
      const L = xm * 2; const holes = [];
      for (let x = -L / 2 + 2.2; x < L / 2 - 1.8; x += 3.2) holes.push({ w: 1.5, y0: 0.3, spring: 1.9, cx: x });
      parts.push({ geo: extrudeWall(THREE, arcadeShape(THREE, L, 5.4, null, holes), 0.8, 6), matrix: xform(THREE, { y: -6, z: z + 0.4 }), part: 6 });
    }
    // Deck / pit stay intact; hypogeum walls get world-noise ruin clipping.
    const nDeck = 20;
    const hyp = masonryMaterial([0, 0, 0], 0, 1, [-999, 0, 0.21, 0]);
    const intact = masonryMaterial([0, 0, 0], 0, 1);
    addMesh(new THREE.Mesh(mergeParts(THREE, parts.slice(0, nDeck)), intact.mat), intact.depthMat);
    addMesh(new THREE.Mesh(mergeParts(THREE, parts.slice(nDeck)), hyp.mat), hyp.depthMat);
  }


  return { P, noise, rng, addMesh, masonryMaterial };
}
