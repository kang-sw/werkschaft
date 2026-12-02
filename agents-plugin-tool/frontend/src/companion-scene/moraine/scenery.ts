import type { Three, Scene, Mesh, ShaderMaterial, BufferGeometry, Matrix4 } from "../three-types.ts";
import type { EngineApi } from "../types.ts";
import type { makeTerrain } from "./terrain.ts";
import type { createShaders } from "./shaders.ts";
import { ROCK, EYE } from "./terrain.ts";

function treeTexture(THREE: Three, api: EngineApi) {
  const { mulberry32 } = api.sky;
  const W = 128, Hh = 256;
  const cv = document.createElement('canvas'); cv.width = W; cv.height = Hh;
  const g = cv.getContext('2d');
  if (!g) throw new Error('Canvas2D is unavailable');
  const r = mulberry32(42);
  g.fillStyle = 'rgb(64,48,38)'; g.fillRect(W / 2 - 2, Hh * 0.5, 4, Hh * 0.5);
  const tiers = 30;
  for (let i = 0; i < tiers; i++) {
    const t = i / (tiers - 1);
    const y = Hh * (0.95 - t * 0.9);
    const w = W * 0.47 * Math.pow(1 - t, 0.9) + 2.5;
    for (let b = 0; b < 12; b++) {
      const side = b % 2 ? 1 : -1;
      const len = w * (0.55 + r() * 0.5);
      const x0 = W / 2 + side * r() * 2, y0 = y + (r() - 0.5) * 7;
      const x1 = W / 2 + side * len, y1 = y0 + 3 + r() * 9 * (1 - t);
      const sh = 70 + r() * 70 + t * 50 + (len / w) * 30;
      g.strokeStyle = `rgb(${(sh * 0.5) | 0},${sh | 0},${(sh * 0.62) | 0})`;
      g.lineWidth = 1.5 + r() * 2.5 * (1 - t * 0.7);
      g.beginPath(); g.moveTo(x0, y0); g.quadraticCurveTo((x0 + x1) / 2, y0 - 2, x1, y1); g.stroke();
      for (let q = 0; q < 5; q++) {
        const f = 0.25 + q * 0.17; const px = x0 + (x1 - x0) * f, py = y0 + (y1 - y0) * f * f;
        const s2 = sh * (0.75 + r() * 0.5);
        g.fillStyle = `rgba(${(s2 * 0.5) | 0},${s2 | 0},${(s2 * 0.6) | 0},0.9)`;
        g.beginPath(); g.ellipse(px, py + 1.5, 2.5 + r() * 4 * (1 - t * 0.6), 1.8 + r() * 2, 0, 0, Math.PI * 2); g.fill();
      }
    }
  }
  g.fillStyle = 'rgb(70,140,86)';
  g.beginPath(); g.moveTo(W / 2, 2); g.lineTo(W / 2 + 3, Hh * 0.08); g.lineTo(W / 2 - 3, Hh * 0.08); g.fill();
  const tex = new THREE.CanvasTexture(cv);
  tex.generateMipmaps = true; tex.minFilter = THREE.LinearMipmapLinearFilter; tex.magFilter = THREE.LinearFilter;
  tex.wrapS = tex.wrapT = THREE.ClampToEdgeWrapping; tex.anisotropy = 4;
  return tex;
}
function treeCardGeometry(THREE: Three) {
  const pos = []; const uv = []; const idx = [];
  for (let q = 0; q < 3; q++) {
    const a = (q / 3) * Math.PI; const cx = Math.cos(a) * 0.5, cz = Math.sin(a) * 0.5; const b = q * 4;
    pos.push(-cx, 0, -cz, cx, 0, cz, cx, 1, cz, -cx, 1, -cz);
    uv.push(0, 0, 1, 0, 1, 1, 0, 1);
    idx.push(b, b + 1, b + 2, b, b + 2, b + 3);
  }
  const g = new THREE.BufferGeometry();
  g.setAttribute('position', new THREE.BufferAttribute(new Float32Array(pos), 3));
  g.setAttribute('aUv', new THREE.BufferAttribute(new Float32Array(uv), 2));
  g.setIndex(idx);
  g.computeBoundingSphere();
  return g;
}
function rockProto(THREE: Three, api: EngineApi, seed: number, topCut: number | null = null) {
  const { mulberry32 } = api.sky, { createNoise2D } = api.geom;
  const r = mulberry32(seed); const nz = createNoise2D(seed * 13 + 1);
  const g = new THREE.IcosahedronGeometry(1, 2);
  const p = g.getAttribute("position");
  const planes: [number, number, number, number][] = [];
  for (let i = 0; i < 6; i++) { const t = r() * Math.PI * 2, ph = Math.acos(r() * 2 - 1); planes.push([Math.sin(ph) * Math.cos(t), Math.cos(ph), Math.sin(ph) * Math.sin(t), 0.6 + r() * 0.3]); }
  if (topCut !== null) planes.push([0, 1, 0, topCut]);
  planes.push([0, -1, 0, 0.55]);
  for (let v = 0; v < p.count; v++) {
    let x = p.getX(v), y = p.getY(v), z = p.getZ(v);
    const kk = 1 + 0.16 * nz(x * 1.3 + y * 0.7, z * 1.3 - y * 0.5);
    x *= kk; y *= kk; z *= kk;
    for (const [a, b, c, d] of planes) { const e = x * a + y * b + z * c - d; if (e > 0) { x -= a * e; y -= b * e; z -= c * e; } }
    p.setXYZ(v, x, y, z);
  }
  g.computeVertexNormals();
  return g;
}


export async function createScenery(THREE: Three, api: EngineApi, scene: Scene, T: ReturnType<typeof makeTerrain>, shaders: ReturnType<typeof createShaders>, signal: AbortSignal) {
  const { H } = T, V3 = THREE.Vector3, shared = api.shared;
  const { mulberry32 } = api.sky, { createNoise2D, fbm, smoothstep: ss } = api.geom;
  const { makeWorldMaterial, attachDepth } = api.glsl;
  const { PROP_VERT, PROP_FRAG, TREE_VERT, TREE_FRAG } = shaders;
  const rng = mulberry32(2024);
  const _y = new V3(0, 1, 0);
  const addMesh = (mesh: Mesh, depthMat: ShaderMaterial | null) => { attachDepth(mesh, depthMat); mesh.frustumCulled = false; scene.add(mesh); return mesh; };
  const mk = (kind: number, side?: number) => makeWorldMaterial(THREE, { uniforms: { ...shared, uKind: { value: kind } }, vertexShader: PROP_VERT, fragmentShader: PROP_FRAG, side });
  const inst = (geo: BufferGeometry, matPair: { mat: ShaderMaterial; depthMat: ShaderMaterial | null }, mats: Matrix4[]) => {
    const m = new THREE.InstancedMesh(geo, matPair.mat, mats.length);
    mats.forEach((x, i) => m.setMatrixAt(i, x));
    m.instanceMatrix.needsUpdate = true;
    return addMesh(m, matPair.depthMat);
  };
  const quatY = (a: number) => new THREE.Quaternion().setFromAxisAngle(_y, a);

  // ---- companion slab + anchor (avatar faces +z; the docked lens looks -z down the lake)
  const AX = 8, AZ = 36;
  let top = -Infinity;
  for (let a = 0; a < 12; a++) for (const rr of [0, 0.8, 1.6]) top = Math.max(top, H(AX + Math.cos(a) * rr * 1.2, AZ + Math.sin(a) * rr));
  const slabTop = top + 0.3;
  const anchor = new THREE.Object3D();
  anchor.position.set(AX, slabTop, AZ);
  scene.add(anchor);
  const rockMat = mk(0);
  {
    const slab = new THREE.Mesh(rockProto(THREE, api, 77, 0.3), rockMat.mat);
    slab.scale.set(2.5, 1.6, 2.1); slab.position.set(AX, slabTop - 0.48, AZ); slab.rotation.y = 0.2;
    addMesh(slab, rockMat.depthMat);
    const lantern = new THREE.Mesh(new THREE.CylinderGeometry(0.09, 0.11, 0.28, 10), mk(5).mat);
    lantern.position.set(-0.85, 0.14, 0.85);
    anchor.add(lantern); lantern.frustumCulled = false;
  }

  // ---- boulders: Rockpile field, shore stones, talus under Babel
  {
    const protos = [rockProto(THREE, api, 11), rockProto(THREE, api, 23), rockProto(THREE, api, 37, 0.45)];
    const sets: Matrix4[][] = [[], [], []];
    const eye = { x: EYE.x, z: EYE.z };
    const place = (x: number, z: number, s: number, sink = 0.25) => {
      const sx = s * (0.9 + rng() * 0.4), sy = s * (0.55 + rng() * 0.35), sz = s * (0.8 + rng() * 0.4);
      const q = quatY(rng() * 6.28).multiply(new THREE.Quaternion().setFromAxisAngle(new V3(1, 0, 0), (rng() - 0.5) * 0.3));
      sets[Math.floor(rng() * 3)]!.push(new THREE.Matrix4().compose(new V3(x, H(x, z) - sy * sink, z), q, new V3(sx, sy, sz)));
    };
    let tries = 0; let n = 0;
    while (n < 340 && tries++ < 6000) {
      const a = rng() * Math.PI * 2, rr = Math.sqrt(rng()) * 1.12;
      const x = ROCK.x + Math.cos(a) * rr * ROCK.rx, z = ROCK.z + Math.sin(a) * rr * ROCK.rz;
      const de = Math.hypot(x - eye.x, z - eye.z);
      if (Math.hypot(x - AX, z - AZ) < 3.4 || de < 4.5) continue;
      if (Math.abs(x - AX) < 2.6 && z < AZ && z > AZ - 11) continue;           // keep the docked lens clear
      if (z < eye.z + 1 && Math.abs(x - eye.x) < (eye.z + 1 - z) * 1.1 + 1.5 && de < 30) continue; // and the outlook's sightline
      place(x, z, (0.45 + 2.2 * Math.pow(rng(), 2.2)) * (0.45 + 0.55 * ss(4, 22, de))); n++;
    }
    // fine rubble between the blocks (small enough to read as texture underfoot)
    tries = 0; n = 0;
    while (n < 420 && tries++ < 6000) {
      const a = rng() * Math.PI * 2, rr = Math.sqrt(rng()) * 1.05;
      const x = ROCK.x + Math.cos(a) * rr * ROCK.rx, z = ROCK.z + Math.sin(a) * rr * ROCK.rz;
      if (Math.hypot(x - AX, z - AZ) < 2.6 || Math.hypot(x - eye.x, z - eye.z) < 1.6) continue;
      if (Math.abs(x - AX) < 1.8 && z < AZ && z > AZ - 11) continue;
      place(x, z, 0.12 + 0.4 * Math.pow(rng(), 1.6), 0.35); n++;
    }
    // dense scatter right around the outlook so the foreground reads as a rock pile, not a slab;
    // stones stay low (<0.4 m) so they sit well under the eye line and never hide the lake
    tries = 0; n = 0;
    while (n < 300 && tries++ < 6000) {
      const a = rng() * Math.PI * 2, r = 2.2 + Math.pow(rng(), 1.4) * 26;
      const x = eye.x + Math.cos(a) * r * 1.2, z = eye.z + Math.sin(a) * r;
      if (H(x, z) < 0.3 || Math.hypot(x - AX, z - AZ) < 2.6) continue;
      if (Math.abs(x - AX) < 1.8 && z < AZ && z > AZ - 11) continue;
      place(x, z, (0.1 + 0.28 * Math.pow(rng(), 1.8)) * (0.7 + 0.3 * ss(3, 14, r)), 0.4); n++;
    }
    tries = 0; n = 0;
    while (n < 170 && tries++ < 8000) {
      const z = -40 - rng() * 900; const side = rng() < 0.5 ? -1 : 1;
      const x = T.shoreX(z, side) + side * (rng() * 14 - 4);
      const h = H(x, z); if (h < -0.6 || h > 6) continue;
      if (Math.abs(z + 150) < 7 && x > T.shoreX(-150, 1) - 26 && x < T.shoreX(-150, 1) + 8) continue; // keep the dock clear
      place(x, z, 0.4 + 1.6 * Math.pow(rng(), 2.5), 0.35); n++;
    }
    for (let i = 0; i < 70; i++) {
      const z = -150 - rng() * 1000; const x = T.shoreX(z, -1) - 6 - rng() * 60;
      if (H(x, z) < 0) continue;
      place(x, z, 2.5 + rng() * 6, 0.3);
    }
    protos.forEach((g, i) => { if (sets[i]!.length) inst(g, rockMat, sets[i]!); });
  }

  await api.yieldBuild(signal);

  // ---- conifers (subalpine fir) with ~17% golden larch, card impostors
  {
    const nzT = createNoise2D(77);
    const mats = [];
    let tries = 0;
    while (mats.length < 4200 && tries++ < 30000) {
      if (tries % 256 === 0) await api.yieldBuild(signal);
      let x, z;
      if (rng() < 0.62) { x = -700 + rng() * 1300; z = -1000 + rng() * 1250; } else { x = -1400 + rng() * 3000; z = -2300 + rng() * 3000; }
      if (fbm(nzT, x * 0.008, z * 0.008, 2) < -0.12) continue;
      const rq = ((x - ROCK.x) / ROCK.rx) ** 2 + ((z - ROCK.z) / ROCK.rz) ** 2;
      if (rq < 1.3) continue;
      const h = H(x, z);
      if (h < 1.8 || h > 300 + 100 * nzT(x * 0.002, z * 0.002)) continue;
      const slope = Math.hypot(H(x + 3, z) - h, H(x, z + 3) - h) / 3;
      if (slope > 0.9) continue;
      const ht = 11 + rng() * 15 + (rng() < 0.1 ? 8 : 0);
      const w = ht * (0.3 + rng() * 0.1);
      mats.push(new THREE.Matrix4().compose(new V3(x, h - 0.6, z), quatY(rng() * 6.28), new V3(w, ht, w)));
    }
    const { mat, depthMat } = makeWorldMaterial(THREE, {
      uniforms: { ...shared, uTex: { value: treeTexture(THREE, api) } },
      vertexShader: TREE_VERT, fragmentShader: TREE_FRAG, side: THREE.DoubleSide, alphaToCoverage: true,
    });
    inst(treeCardGeometry(THREE), { mat, depthMat }, mats);
  }
  await api.yieldBuild(signal);

  // ---- driftwood logjam at the outlet end
  {
    const g = new THREE.CylinderGeometry(1, 1, 1, 8, 1); g.rotateZ(Math.PI / 2);
    const mats = [];
    for (let c = 0; c < 7; c++) {
      let cx = 0, cz = 0; let ok = false;
      for (let t = 0; t < 60 && !ok; t++) { cz = 10 - rng() * 70; cx = T.shoreX(cz, rng() < 0.65 ? 1 : -1) * (0.9 + rng() * 0.1); ok = H(cx, cz) < -0.2 && H(cx, cz) > -3; }
      if (!ok) continue;
      const dir = rng() * Math.PI;
      for (let i = 0; i < 10; i++) {
        const x = cx + (rng() - 0.5) * 14, z = cz + (rng() - 0.5) * 10;
        const r = 0.16 + rng() * 0.18; const len = 5 + rng() * 9;
        const h = H(x, z); const y = h > 0 ? h + r * 0.6 : 0.02 + r * 0.1;
        mats.push(new THREE.Matrix4().compose(new V3(x, y, z), quatY(dir + (rng() - 0.5) * 0.5), new V3(len, r, r)));
      }
    }
    if (mats.length) inst(g, mk(1), mats);
  }

  // ---- lodge cabins, dock and red canoes on the right shore
  {
    const walls = []; const roofs = [];
    const box = new THREE.BoxGeometry(1, 1, 1); box.translate(0, 0.5, 0);
    const prism = new THREE.CylinderGeometry(1, 1, 1, 3, 1); prism.rotateX(-Math.PI / 2);
    for (let i = 0; i < 7; i++) {
      const z = -175 - i * 27 + (rng() - 0.5) * 8;
      const x = T.shoreX(z, 1) + 26 + rng() * 26;
      const w = 6 + rng() * 2.5, l = 8 + rng() * 3, hw = 3.4 + rng() * 0.8;
      let lo = Infinity; for (const [dx, dz] of [[-1, -1], [1, -1], [1, 1], [-1, 1]] as const) lo = Math.min(lo, H(x + dx * w * 0.6, z + dz * l * 0.6));
      const ry = Math.PI / 2 + (rng() - 0.5) * 0.25; const q = quatY(ry);
      walls.push(new THREE.Matrix4().compose(new V3(x, lo - 0.4, z), q, new V3(w, hw + 0.4, l)));
      const rh = 2.4 + rng() * 0.6;
      roofs.push(new THREE.Matrix4().compose(new V3(x, lo + hw + rh * 0.5 / 1.5, z), q, new V3((w / 1.732) * 1.2, rh / 1.5, l * 1.1)));
    }
    inst(box, mk(2), walls);
    inst(prism, mk(3), roofs);
    const zd = -150; const xs = T.shoreX(zd, 1);
    const plank = mk(6);
    const dock = new THREE.Mesh(new THREE.BoxGeometry(1, 1, 1), plank.mat);
    dock.scale.set(24, 0.28, 2.2); dock.position.set(xs - 8, 0.5, zd);
    addMesh(dock, plank.depthMat);
    const posts = [];
    for (let i = 0; i < 7; i++) for (const s of [-1, 1]) posts.push(new THREE.Matrix4().compose(new V3(xs + 3 - i * 3.7, -0.3, zd + s * 1.02), quatY(0), new V3(1, 1, 1)));
    inst(new THREE.CylinderGeometry(0.11, 0.13, 1.8, 7), plank, posts);
    const hull = new THREE.SphereGeometry(1, 16, 8, 0, Math.PI * 2, Math.PI / 2, Math.PI / 2);
    const canoes = [];
    for (let i = 0; i < 6; i++) {
      const side = i % 2 ? 1 : -1;
      canoes.push(new THREE.Matrix4().compose(new V3(xs - 5 - Math.floor(i / 2) * 6.2 + rng(), 0.27, zd + side * (2.1 + rng() * 0.5)), quatY(Math.PI / 2 + (rng() - 0.5) * 0.2), new V3(0.46, 0.34, 2.6)));
    }
    inst(hull, mk(4, THREE.DoubleSide), canoes);
  }

  return anchor;
}
