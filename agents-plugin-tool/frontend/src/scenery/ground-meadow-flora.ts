import { DEG, TAU, clamp, lerp, smoothstep, mulberry32, createNoise2D, fbm2D } from './math-utils.ts';
import { MEADOW_EXTENT, length2, uploadSurface } from './ground-meadow-terrain.ts';
import type { AlpineHeightfield } from './ground-meadow-terrain.ts';
import type { Vec3 } from './types.ts';

// ---------------------------------------------------------------------------
// Beach stones
// ---------------------------------------------------------------------------
export const STONE_COUNT = 1900;

// Rounded cobbles share the terrain layout and program. The occlusion channel
// carries 2 * tone, so a value of two or more marks a stone.
export function buildShoreStones(gl: WebGL2RenderingContext, hf: AlpineHeightfield, count = STONE_COUNT) {
  const rng = mulberry32(7717);
  const pos: number[] = [], nor: number[] = [], ao: number[] = [], idx: number[] = [];
  const cell = 0.5, grid = new Map<number, { x: number; z: number; r: number }[]>();
  const key = (i: number, j: number) => (i + 512) * 4096 + j + 512;
  let placed = 0;
  for (let attempt = 0; attempt < count * 26 && placed < count; attempt++) {
    // Large cobbles first; smaller ones settle into the gaps they leave.
    const size = lerp(0.215, 0.052, Math.pow(placed / count, 0.42)) * (0.80 + 0.4 * rng());
    const z = -4 - 23 * Math.pow(rng(), 1.5);
    const x = (rng() * 2 - 1) * (2.4 + 0.92 * -z);
    const d = hf.shoreDistance(x, z);
    if (d < -5.5 || d < -1 && rng() < 0.30 - 0.11 * d) continue;
    const gi = Math.floor(x / cell), gj = Math.floor(z / cell);
    let clear = true;
    for (let i = gi - 1; clear && i <= gi + 1; i++) for (let j = gj - 1; j <= gj + 1; j++) {
      if (grid.get(key(i, j))?.some(s => length2(s.x - x, s.z - z) < (s.r + size) * 0.80)) { clear = false; break; }
    }
    if (!clear) continue;
    const bucket = grid.get(key(gi, gj));
    if (bucket) bucket.push({ x, z, r: size }); else grid.set(key(gi, gj), [{ x, z, r: size }]);
    placed++;

    const near = length2(x, z) < 6 + 26 * size;
    const segs = near ? 11 : 7, rings = near ? [0.62, 1.12, 1.66] : [0.80, 1.62];
    const long = size * (1.02 + 0.34 * rng()), wide = size * (0.80 + 0.16 * rng()), tall = size * (0.50 + 0.26 * rng());
    const yaw = rng() * TAU, cy = Math.cos(yaw), sy = Math.sin(yaw), tone = 2 * Math.floor(rng() * 61 + 1);
    const lean = (rng() - 0.5) * 0.36, bump = rng() * TAU;
    const ground = hf.normalAt(x, z, 0.3), y0 = hf.H(x, z) + tall * 0.18;
    const base = pos.length / 3;
    const vertex = (polar: number, turn: number) => {
      // A low lobe breaks the perfect ellipsoid without creasing it.
      const lobe = 1 + 0.09 * Math.sin(2 * turn + bump) * Math.sin(polar) + 0.05 * Math.sin(3 * turn - bump);
      const u = Math.sin(polar) * Math.cos(turn), w = Math.sin(polar) * Math.sin(turn), v = Math.cos(polar);
      const lx = u * long * lobe, lz = w * wide * lobe, ly = v * tall + lean * lx * 0.5;
      const px = lx * cy - lz * sy, pz = lx * sy + lz * cy;
      pos.push(x + px, y0 + ly - (ground[0] * px + ground[2] * pz) / ground[1], z + pz);
      const nx = u / long, nz = w / wide, ny = v / tall;
      const l = Math.hypot(nx, ny, nz);
      nor.push((nx * cy - nz * sy) / l, ny / l, (nx * sy + nz * cy) / l);
      ao.push(tone + lerp(0.97, 0.26, smoothstep(0.72, 1.62, polar)));
    };
    vertex(0, 0);
    for (const ring of rings) for (let s = 0; s < segs; s++) vertex(ring, (s / segs) * TAU);
    for (let s = 0; s < segs; s++) {
      const t = (s + 1) % segs;
      idx.push(base, base + 1 + t, base + 1 + s);
      for (let q = 1; q < rings.length; q++) {
        const a = base + 1 + (q - 1) * segs, b = a + segs;
        idx.push(a + s, a + t, b + s, a + t, b + t, b + s);
      }
    }
  }
  return { ...uploadSurface(gl, new Float32Array(pos), new Float32Array(nor), new Float32Array(ao), new Uint32Array(idx)), placed };
}

// Keep both bends on the lead blade and seedheads. A single bend on each
// shorter leaf brings the clump down to eleven triangles.
export function buildBladeTemplate(gl: WebGL2RenderingContext, bladeCount: number) {
  const verts = [];
  const subs = [];
  const indices = [];
  const tall = [[0, 0], [0.34, 0.08], [0.68, 0.24]] as const;
  const short = [[0, 0], [0.58, 0.18]] as const;
  const subAngles = bladeCount === 3 ? [0.0, 1.05, 2.15] : [0.0];
  const subHeights = bladeCount === 3 ? [1.0, 0.86, 0.72] : [1.0];
  const subOffsets = bladeCount === 3 ? [-0.6, 0.55, 0.05] : [0.0];
  const bendSigns = bladeCount === 3 ? [1.0, -0.82, 0.65] : [1.0];

  for (let b = 0; b < bladeCount; b++) {
    const baseV = verts.length / 4;
    const subYaw = subAngles[b]!;
    const subH = subHeights[b]!;
    const subOff = subOffsets[b]!;
    const bendSign = bendSigns[b]!;
    for (const [height, bend] of b === 0 ? tall : short) {
      const i = verts.length / 4;
      // Width depends only on the template row. Bake the taper once.
      const plume = 1.5 * Math.sin(clamp((height - 0.62) / 0.38, 0, 1) * Math.PI);
      const taper = bladeCount === 1
        ? lerp(1 - 0.65 * height, plume, smoothstep(0.62, 0.72, height))
        : (1 - height) ** 0.74;
      verts.push(-0.5 * taper, height, bend * bendSign, subYaw, 0.5 * taper, height, bend * bendSign, subYaw);
      subs.push(subH, subOff, subH, subOff);
      if (i > baseV) indices.push(i - 2, i - 1, i, i - 1, i + 1, i);
    }
    const tip = verts.length / 4;
    verts.push(0, 1, 0.44 * bendSign, subYaw);
    subs.push(subH, subOff);
    indices.push(tip - 2, tip - 1, tip);
  }

  const vboVert = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboVert);
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(verts), gl.STATIC_DRAW);

  const vboSub = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboSub);
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(subs), gl.STATIC_DRAW);

  const ibo = gl.createBuffer();
  gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, ibo);
  gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, new Uint16Array(indices), gl.STATIC_DRAW);

  return { vboVert, vboSub, ibo, indexCount: indices.length };
}

export function buildGrassInstances(gl: WebGL2RenderingContext, hf: AlpineHeightfield, totalCount: number, mainTpl: BladeTemplate, accentTpl: BladeTemplate) {
  const accentCount = Math.max(120, Math.round(totalCount * 0.05));
  const mainCount = totalCount - accentCount;
  const rng = mulberry32(8191);
  const patches = createNoise2D(3371);

  function fillBatch(count: number) {
    const posData = new Float32Array(count * 4);
    const metaData = new Float32Array(count * 4);

    let placed = 0;
    // Stratify front to back for early depth rejection. Each stratum searches
    // the view first, then the bank beyond its edge, for ground above the beach.
    for (let i = 0; i < count; ++i) {
      const uR = (i + rng()) / count;
      const r = 5.6 + 102.4 * uR / (1 + 9 * (1 - uR));
      for (let tries = 0; tries < 12; tries++) {
        const az = (rng() * 2 - 1) * (tries < 6 ? 47 : 88) * DEG;
        const x = r * Math.sin(az);
        const z = -r * Math.cos(az);
        const patch = fbm2D(patches, x * 0.55, z * 0.55, 2);
        const d = hf.shoreDistance(x, z);
        if (d < 2.5 - 1.9 * patch) continue;
        const y = hf.H(x, z);
        const n = hf.normalAt(x, z, 0.5);
        if (n[1]! < 0.70) continue;

        const seed = rng();
        const yaw = rng() * TAU;
        const hScale = (0.24 + rng() * 0.30) * (0.72 + 0.5 * smoothstep(1.6, 5.5, d)) * (1 + 0.30 * smoothstep(13, 42, r));
        const o = placed * 4;
        posData[o] = x;
        posData[o + 1] = y;
        posData[o + 2] = z;
        posData[o + 3] = seed;
        metaData[o] = n[0]!;
        metaData[o + 1] = n[2]!;
        metaData[o + 2] = yaw;
        metaData[o + 3] = hScale;
        placed++;
        break;
      }
    }
    return { posData, metaData, count: placed };
  }

  function makeInstVao(tpl: BladeTemplate, batch: { posData: Float32Array; metaData: Float32Array; count: number }) {
    const vao = gl.createVertexArray();
    gl.bindVertexArray(vao);
    gl.bindBuffer(gl.ARRAY_BUFFER, tpl.vboVert);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 4, gl.FLOAT, false, 0, 0);
    gl.bindBuffer(gl.ARRAY_BUFFER, tpl.vboSub);
    gl.enableVertexAttribArray(1);
    gl.vertexAttribPointer(1, 2, gl.FLOAT, false, 0, 0);

    const vboPos = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, vboPos);
    gl.bufferData(gl.ARRAY_BUFFER, batch.posData, gl.STATIC_DRAW);
    gl.enableVertexAttribArray(2);
    gl.vertexAttribPointer(2, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(2, 1);

    const vboMeta = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, vboMeta);
    gl.bufferData(gl.ARRAY_BUFFER, batch.metaData, gl.STATIC_DRAW);
    gl.enableVertexAttribArray(3);
    gl.vertexAttribPointer(3, 4, gl.FLOAT, false, 0, 0);
    gl.vertexAttribDivisor(3, 1);

    gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, tpl.ibo);
    gl.bindVertexArray(null);
    return { vao, count: batch.count, indexCount: tpl.indexCount, buffers: [vboPos, vboMeta] };
  }

  const mainBatch = fillBatch(mainCount);
  const accentBatch = fillBatch(accentCount);
  return {
    main: makeInstVao(mainTpl, mainBatch),
    accent: makeInstVao(accentTpl, accentBatch),
    totalInstances: mainBatch.count + accentBatch.count,
  };
}

// Builds 100% opaque organic mounded 6-peak grass-tuft cluster ribbon (18 triangles, zero discard).
// Ends taper softly to zero height with deep serrated valleys so instances look like lush meadow hummocks, NEVER boxy bars!
export function buildMeadowRibbonTemplate(gl: WebGL2RenderingContext) {
  const segs = 6;
  const verts = [];
  const indices = [];
  const peakRaw = [0.67, 0.95, 0.84, 1.08, 0.89, 0.62];
  const valleyRaw = [0.00, 0.18, 0.24, 0.30, 0.22, 0.18, 0.00];

  // Bottom row (indices 0..segs)
  for (let i = 0; i <= segs; i++) {
    const u = i / segs;
    const x = u - 0.5;
    const arch = (1 - 4 * x * x) * 0.24;
    verts.push(x, 0.0, arch, u);
  }
  // Mid deeply-serrated valley row with soft dome taper to 0 at left/right edges
  for (let i = 0; i <= segs; i++) {
    const u = i / segs;
    const x = u - 0.5;
    const env = Math.sin(u * Math.PI);
    const arch = (1 - 4 * x * x) * 0.30;
    verts.push(x, valleyRaw[i]! * Math.pow(env, 0.45), arch, u);
  }
  // Irregular pointed grass-blade cluster peaks rising from the mounded crown
  const peakBase = 2 * (segs + 1);
  for (let i = 0; i < segs; i++) {
    const u = (i + 0.5 + (i % 2 === 0 ? -0.10 : 0.10)) / segs;
    const x = u - 0.5;
    const env = Math.pow(Math.sin(u * Math.PI), 0.35);
    const arch = (1 - 4 * x * x) * 0.40;
    verts.push(x, peakRaw[i]! * env, arch, u);
  }

  for (let i = 0; i < segs; i++) {
    const b0 = i, b1 = i + 1;
    const m0 = segs + 1 + i, m1 = segs + 1 + i + 1;
    const p = peakBase + i;
    indices.push(b0, b1, m0, b1, m1, m0);
    indices.push(m0, m1, p);
  }

  const vboVert = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboVert);
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(verts), gl.STATIC_DRAW);

  const ibo = gl.createBuffer();
  gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, ibo);
  gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, new Uint16Array(indices), gl.STATIC_DRAW);

  return { vboVert, ibo, indexCount: indices.length };
}

// A spruce is a stack of drooping tiers, two triangles each. The lower skirts
// stand nearer to the camera, so every tier overlaps the crown below it.
// aVert.w carries the tier index plus 0.9 at the branch tips.
export function buildSpruceTemplate(gl: WebGL2RenderingContext, tiers = 11) {
  const verts: number[] = [], indices: number[] = [];
  const rng = mulberry32(611);
  for (let i = 0; i < tiers; i++) {
    const t = i / tiers, gap = 1 / tiers;
    const y = 0.035 + 0.93 * Math.pow(t, 0.94);
    const w = 0.5 * Math.pow(1 - t, 0.82) + 0.018;
    const b = verts.length / 4;
    const droop = gap * (0.30 + 0.25 * rng());
    verts.push(
      0, Math.min(1, y + gap * (i === tiers - 1 ? 1.35 : 2.1)), 0.02, i,
      -w * (0.86 + 0.28 * rng()), y - droop * rng(), 0.10 * w, i + 0.9,
      (rng() - 0.5) * 0.3 * w, y + gap * 0.24, 0.62 * w, i + 0.36,
      w * (0.86 + 0.28 * rng()), y - droop * rng(), 0.10 * w, i + 0.9,
    );
    indices.push(b, b + 1, b + 2, b, b + 2, b + 3);
  }
  return uploadTemplate(gl, verts, indices);
}

function uploadTemplate(gl: WebGL2RenderingContext, verts: number[], indices: number[]) {
  const vboVert = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboVert);
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(verts), gl.STATIC_DRAW);
  const ibo = gl.createBuffer();
  gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, ibo);
  gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, new Uint16Array(indices), gl.STATIC_DRAW);
  return { vboVert, ibo, indexCount: indices.length };
}

export type RibbonTemplate = ReturnType<typeof uploadTemplate>;

// Mean height of a full crown at a range, the same law as canopyRows.
const canopyHeight = (r: number) => 0.52 * Math.cbrt(r) * 2.2;

// Places everything that stands along the shore. Instances are sorted into
// tufts and reeds (kinds 0 and 1), spruces (2) and distant conifers (3), so
// three draws share one set of buffers. TERRAIN_FS draws the forest on the
// slopes, so distant trees stand only where they show an outline: along the
// waterline and on the crests, given as x, y, z triples.
export function buildRibbonInstances(gl: WebGL2RenderingContext, hf: AlpineHeightfield, totalCount: number, tpl: RibbonTemplate, spruceTpl: RibbonTemplate, coniferTpl: RibbonTemplate, crests: ArrayLike<number> = []) {
  const rng = mulberry32(4391);
  const patches = createNoise2D(2903);
  const posData = new Float32Array(totalCount * 4);
  const metaData = new Float32Array(totalCount * 4);
  const kindData = new Float32Array(totalCount);
  let placed = 0;

  function place(kind: number, x: number, z: number, y: number, n: Vec3, width: number, height: number) {
    const o = placed * 4;
    posData[o] = x; posData[o + 1] = y; posData[o + 2] = z; posData[o + 3] = rng();
    metaData[o] = n[0]; metaData[o + 1] = n[2]; metaData[o + 2] = width; metaData[o + 3] = height;
    kindData[placed++] = kind;
  }
  // Walk a stretch of the shoreline and step inland from it. The control
  // points spread out with distance, which keeps the density even on screen.
  const { shore } = hf;
  function bank(from: number, to: number, inland: () => number) {
    const s = (from + (to - from) * rng()) * 3, i = Math.floor(s) * 2, j = (i + 2) % shore.length;
    const ax = shore[i]!, az = shore[i + 1]!, dx = shore[j]! - ax, dz = shore[j + 1]! - az;
    const l = Math.hypot(dx, dz), t = s - Math.floor(s), off = inland();
    return [ax + dx * t + dz / l * off, az + dz * t - dx / l * off] as const;
  }
  function fill(target: number, tries: number, next: () => boolean) {
    for (let done = 0, i = 0; done < target && i < target * tries; i++) if (next()) done++;
    return placed;
  }

  // Low tufts carry the grassy bank down to the waterline.
  fill(Math.floor(totalCount * 0.13), 12, () => {
    const [x, z] = bank(3.4, 11, () => 0.5 + 34 * Math.pow(rng(), 1.7));
    const r = Math.hypot(x, z), d = hf.shoreDistance(x, z);
    if (r < 40 || d < 0.4) return false;
    const n = hf.normalAt(x, z, 0.8);
    if (n[1] < 0.6) return false;
    const far = smoothstep(60, 700, r);
    place(0, x, z, hf.H(x, z), n, lerp(1.6, 9, far) * (0.76 + rng() * 0.52), lerp(0.5, 2.6, far) * (0.7 + rng() * 0.6));
    return true;
  });
  // Reeds and sedge stand in the sheltered coves.
  fill(Math.floor(totalCount * 0.07), 30, () => {
    const [x, z] = bank(3, 8.4, () => -2.4 + 5 * rng());
    if (fbm2D(patches, x * 0.03, z * 0.03, 2) < -0.12) return false;
    const y = hf.H(x, z);
    if (y < -0.55 || y > 1.1) return false;
    place(1, x, z, y, hf.normalAt(x, z, 0.8), 1.7 + rng() * 2, 1.1 + rng() * 1.1);
    return true;
  });
  const tufts = placed;

  // Trees gather in stands of different age. Old stands reach the water, young
  // ones keep back from it, and between them the bank lies open.
  const conifer = (kind: number, from: number, to: number, depth: number) => () => {
    const [x, z] = bank(from, to, () => 3 + depth * Math.pow(rng(), 1.7));
    const r = Math.hypot(x, z);
    if (r < 84) return false;
    const far = smoothstep(260, 1100, r), scale = lerp(0.013, 0.0075, far);
    const stand = fbm2D(patches, x * scale, z * scale, 2), clump = fbm2D(patches, x * 0.047 + 7, z * 0.047, 2);
    const d = hf.shoreDistance(x, z), age = stand + 0.45 * clump;
    if (age < -0.22 || d < 3 + 26 * smoothstep(0.12, -0.24, age)) return false;
    const y = hf.H(x, z), n = hf.normalAt(x, z, lerp(1.4, 9, far));
    if (y > 150 || n[1] < 0.6) return false;
    // Saplings line the edge, full crowns stand behind them, and a few old
    // trees rise above the rest.
    const full = lerp(25, canopyHeight(r), far);
    const height = full * lerp(0.42, 1, smoothstep(-0.16, 0.24, age)) * lerp(0.5, 1, smoothstep(2, 24, d))
      * (0.60 + 0.55 * rng()) * (rng() < 0.07 ? 1.42 : 1);
    place(kind, x, z, y, n, height * lerp(0.25, 0.43, rng()), height);
    return true;
  };
  fill(Math.floor(totalCount * 0.21), 24, conifer(2, 4.6, 9.4, 95));
  const spruces = placed - tufts;

  // Every visible crest carries the forest across its outline.
  const points = Math.floor(crests.length / 3), share = (totalCount - placed) * 0.95 / points;
  for (let i = 0; i < points; i++) {
    const x0 = crests[3 * i]!, z0 = crests[3 * i + 2]!, turn = (rng() - 0.5) * 0.0075;
    const x = x0 - z0 * turn, z = z0 + x0 * turn, r = Math.hypot(x, z), y = Math.min(crests[3 * i + 1]!, hf.H(x, z));
    const stand = fbm2D(patches, x * 0.0075, z * 0.0075, 2) + 0.6 * fbm2D(patches, x * 0.031 + 5, z * 0.031, 2);
    if (rng() > 1.5 * share * smoothstep(-0.10, 0.36, stand) || hf.shoreDistance(x, z) < 30) continue;
    const n = hf.normalAt(x, z, 9);
    const height = canopyHeight(r) * lerp(0.32, 1.15, rng() * smoothstep(-0.4, 0.2, stand)) * (1 - 0.55 * smoothstep(170, 330, y));
    place(3, x, z, y, n, height * lerp(0.27, 0.42, rng()), height);
  }
  fill(Math.floor((totalCount - placed) * 0.62), 24, conifer(3, 9, 19.4, 46));
  fill(totalCount - placed, 24, conifer(3, 9, 19.4, 190));

  const upload = (data: Float32Array) => {
    const buffer = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, buffer);
    gl.bufferData(gl.ARRAY_BUFFER, data, gl.STATIC_DRAW);
    return buffer;
  };
  const vboPos = upload(posData.subarray(0, placed * 4));
  const vboMeta = upload(metaData.subarray(0, placed * 4));
  const vboKind = upload(kindData.subarray(0, placed));
  function batch(template: RibbonTemplate, first: number, count: number) {
    const vao = gl.createVertexArray();
    gl.bindVertexArray(vao);
    gl.bindBuffer(gl.ARRAY_BUFFER, template.vboVert);
    gl.enableVertexAttribArray(0);
    gl.vertexAttribPointer(0, 4, gl.FLOAT, false, 0, 0);
    for (const [index, size, buffer] of [[1, 4, vboPos], [2, 4, vboMeta], [3, 1, vboKind]] as const) {
      gl.bindBuffer(gl.ARRAY_BUFFER, buffer);
      gl.enableVertexAttribArray(index);
      gl.vertexAttribPointer(index, size, gl.FLOAT, false, 0, first * size * Float32Array.BYTES_PER_ELEMENT);
      gl.vertexAttribDivisor(index, 1);
    }
    gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, template.ibo);
    gl.bindVertexArray(null);
    return { vao, count, indexCount: template.indexCount };
  }
  return {
    batches: [batch(tpl, 0, tufts), batch(spruceTpl, tufts, spruces), batch(coniferTpl, tufts + spruces, placed - tufts - spruces)],
    count: placed, buffers: [vboPos, vboMeta, vboKind],
    placement: { posData, metaData, kindData, placed },
  };
}

// Radial strips out to the far shore. Depth testing against the terrain cuts
// out the shoreline.
export function buildLakeMesh(gl: WebGL2RenderingContext) {
  const columns = 48, rings = [1.8, 24, 1750];
  const pos: number[] = [], idx: number[] = [];
  for (let j = 0; j <= columns; j++) {
    const azimuth = MEADOW_EXTENT * ((j / columns) * 2 - 1);
    for (const r of rings) pos.push(r * Math.sin(azimuth), -r * Math.cos(azimuth));
    if (j === columns) break;
    for (let i = 0; i < rings.length - 1; i++) {
      const a = j * rings.length + i, b = a + rings.length;
      idx.push(a, b, a + 1, b, b + 1, a + 1);
    }
  }
  const vao = gl.createVertexArray();
  gl.bindVertexArray(vao);
  const vbo = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vbo);
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(pos), gl.STATIC_DRAW);
  gl.enableVertexAttribArray(0);
  gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);
  const ibo = gl.createBuffer();
  gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, ibo);
  gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, new Uint16Array(idx), gl.STATIC_DRAW);
  gl.bindVertexArray(null);
  return { vao, count: idx.length, buffers: [vbo, ibo] };
}

export function buildBirdFlock(gl: WebGL2RenderingContext, count = 28) {
  const verts = new Float32Array([
    0.0, 0.0, 0.34,   -0.52, 0.04, 0.06,   0.0, 0.0, -0.22,
    -0.52, 0.04, 0.06, -1.0, 0.0, -0.18,   -0.46, 0.0, -0.14,
    0.0, 0.0, 0.34,    0.0, 0.0, -0.22,     0.52, 0.04, 0.06,
    0.52, 0.04, 0.06,  0.46, 0.0, -0.14,    1.0, 0.0, -0.18,
  ]);
  const rng = mulberry32(2026);
  const orbitData = new Float32Array(count * 4);
  const paramData = new Float32Array(count * 4);
  for (let i = 0; i < count; i++) {
    const cluster = i < count * 0.6 ? 0 : 1;
    const cx = cluster === 0 ? -55 + (rng() - 0.5) * 140 : 145 + (rng() - 0.5) * 150;
    const cz = cluster === 0 ? -420 + (rng() - 0.5) * 160 : -580 + (rng() - 0.5) * 180;
    const alt = 58 + rng() * 72;
    const rad = 52 + rng() * 95;
    orbitData.set([cx, alt, cz, rad], i * 4);
    const speed = (0.09 + rng() * 0.07) * (cluster === 0 ? 1 : -1);
    const phase = rng() * TAU;
    const flapRate = 6.2 + rng() * 3.4;
    const scale = 1.45 + rng() * 1.15;
    paramData.set([speed, phase, flapRate, scale], i * 4);
  }

  const vao = gl.createVertexArray();
  gl.bindVertexArray(vao);
  const vboMesh = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboMesh);
  gl.bufferData(gl.ARRAY_BUFFER, verts, gl.STATIC_DRAW);
  gl.enableVertexAttribArray(0);
  gl.vertexAttribPointer(0, 3, gl.FLOAT, false, 0, 0);

  const vboOrbit = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboOrbit);
  gl.bufferData(gl.ARRAY_BUFFER, orbitData, gl.STATIC_DRAW);
  gl.enableVertexAttribArray(1);
  gl.vertexAttribPointer(1, 4, gl.FLOAT, false, 0, 0);
  gl.vertexAttribDivisor(1, 1);

  const vboParam = gl.createBuffer();
  gl.bindBuffer(gl.ARRAY_BUFFER, vboParam);
  gl.bufferData(gl.ARRAY_BUFFER, paramData, gl.STATIC_DRAW);
  gl.enableVertexAttribArray(2);
  gl.vertexAttribPointer(2, 4, gl.FLOAT, false, 0, 0);
  gl.vertexAttribDivisor(2, 1);
  gl.bindVertexArray(null);

  return { vao, vertCount: 12, instanceCount: count, buffers: [vboMesh, vboOrbit, vboParam] };
}

export type BladeTemplate = ReturnType<typeof buildBladeTemplate>;
