import { clamp, lerp, smoothstep, DEG, mulberry32 } from './math-utils.ts';
import { hashSeed, weatherSalt } from './sky-presets.ts';
import { MAX_HEROES, MAX_LOBES } from './sky-shaders.ts';
import type { ConcreteSkyArchetypeId, Vec4 } from './types.ts';

type Random = () => number;
type Lobe = [number, number, number, number];
interface HeroSpec {
  t: Lobe[];
  az: number;
  dist: number;
  sx?: number;
  sy?: number;
  amp: number;
  veil?: boolean;
  mirror?: boolean;
  density?: number;
  anvil?: { y: number; r: number; half: number };
}
export interface SeededComposition {
  heroA: Float32Array;
  heroB: Float32Array;
  heroC: Float32Array;
  lobes: Float32Array;
  heroAz: number[];
  heroCount: number;
  veil: Vec4;
  veilY: number;
}

// Procedural hero cloud lobe builders in km: [lateral, altitude, depth, radius] (authored for 1.2 km base).
function rngRange(rng: Random, a: number, b: number): number {
  return a + (b - a) * rng();
}

function makeAnvilMonolithLobes(rng: Random): Lobe[] {
  const lean = rngRange(rng, -0.55, 0.55);
  const spread = rngRange(rng, 0.88, 1.22);
  const topH = rngRange(rng, 6.8, 8.1);
  const lobes: Lobe[] = [
    [0.0, 2.05, 0.0, rngRange(rng, 2.15, 2.55)],
    [-2.15 * spread, 1.92, rngRange(rng, -0.5, 0.6), rngRange(rng, 1.55, 1.88)],
    [2.20 * spread, 1.96, rngRange(rng, -0.6, 0.5), rngRange(rng, 1.55, 1.92)],
    [rngRange(rng, 0.4, 1.1), 2.25, rngRange(rng, 1.1, 1.7), rngRange(rng, 1.4, 1.7)],
    [rngRange(rng, -1.2, -0.5), 2.15, rngRange(rng, -1.7, -1.0), rngRange(rng, 1.35, 1.65)],
    [lean * 0.4, 3.65, rngRange(rng, -0.3, 0.4), rngRange(rng, 1.78, 2.15)],
    [1.85 * spread + lean * 0.3, 3.45, rngRange(rng, -0.3, 0.6), rngRange(rng, 1.25, 1.55)],
    [-1.80 * spread + lean * 0.3, 3.35, rngRange(rng, -0.4, 0.4), rngRange(rng, 1.20, 1.48)],
    [lean * 0.75, 5.15, rngRange(rng, -0.2, 0.35), rngRange(rng, 1.50, 1.85)],
    [lean * 0.9 - 1.25 * spread, 5.45, rngRange(rng, -0.2, 0.5), rngRange(rng, 1.02, 1.28)],
    [lean * 0.9 + 1.18 * spread, 5.55, rngRange(rng, -0.3, 0.4), rngRange(rng, 1.00, 1.25)],
    [lean * 1.15, topH - 1.05, rngRange(rng, -0.2, 0.3), rngRange(rng, 1.18, 1.45)],
    [lean * 1.25 - 0.95, topH - 0.45, rngRange(rng, -0.2, 0.3), rngRange(rng, 0.88, 1.08)],
    [lean * 1.25 + 0.88, topH - 0.38, rngRange(rng, -0.2, 0.3), rngRange(rng, 0.85, 1.05)],
    [lean * 1.35, topH, rngRange(rng, -0.1, 0.4), rngRange(rng, 0.78, 0.98)],
  ];
  return lobes;
}

function makeTowerLobes(rng: Random): Lobe[] {
  const lean = rngRange(rng, -0.75, 0.75);
  const w = rngRange(rng, 0.85, 1.22);
  const h = rngRange(rng, 0.88, 1.18);
  return [
    [0.0, 1.92, 0.0, rngRange(rng, 1.45, 1.85)],
    [-1.55 * w, 1.88, rngRange(rng, -0.35, 0.4), rngRange(rng, 1.02, 1.28)],
    [1.52 * w, 1.94, rngRange(rng, -0.4, 0.35), rngRange(rng, 1.02, 1.25)],
    [lean * 0.35, 3.18 * h, rngRange(rng, -0.25, 0.3), rngRange(rng, 1.18, 1.46)],
    [lean * 0.5 + 1.05 * w, 2.95 * h, rngRange(rng, -0.2, 0.35), rngRange(rng, 0.82, 1.05)],
    [lean * 0.55 - 0.95 * w, 2.85 * h, rngRange(rng, -0.3, 0.2), rngRange(rng, 0.78, 0.98)],
    [lean * 0.85, 4.35 * h, rngRange(rng, -0.2, 0.25), rngRange(rng, 0.95, 1.18)],
    [lean * 1.15 + rngRange(rng, -0.45, 0.45), 5.30 * h, rngRange(rng, -0.15, 0.25), rngRange(rng, 0.70, 0.90)],
    [lean * 1.30 + rngRange(rng, -0.3, 0.3), 5.95 * h, rngRange(rng, -0.1, 0.2), rngRange(rng, 0.54, 0.72)],
  ];
}

function makeBroadBankLobes(rng: Random): Lobe[] {
  const w = rngRange(rng, 0.95, 1.32);
  const peakShift = rngRange(rng, -1.2, 1.2);
  return [
    [0.0, 1.85, 0.0, rngRange(rng, 1.55, 1.95)],
    [-2.05 * w, 1.78, rngRange(rng, -0.4, 0.45), rngRange(rng, 1.32, 1.65)],
    [2.05 * w, 1.82, rngRange(rng, -0.45, 0.4), rngRange(rng, 1.32, 1.68)],
    [-3.55 * w, 1.68, rngRange(rng, -0.3, 0.5), rngRange(rng, 1.02, 1.32)],
    [3.55 * w, 1.70, rngRange(rng, -0.5, 0.3), rngRange(rng, 1.02, 1.32)],
    [peakShift - 0.85 * w, rngRange(rng, 2.85, 3.45), rngRange(rng, -0.25, 0.35), rngRange(rng, 1.12, 1.42)],
    [peakShift + 1.05 * w, rngRange(rng, 2.75, 3.35), rngRange(rng, -0.3, 0.25), rngRange(rng, 1.08, 1.36)],
    [peakShift, rngRange(rng, 3.55, 4.35), rngRange(rng, -0.2, 0.25), rngRange(rng, 0.88, 1.16)],
  ];
}

function makeCumulusLobes(rng: Random): Lobe[] {
  const w = rngRange(rng, 0.88, 1.25);
  const lean = rngRange(rng, -0.4, 0.4);
  return [
    [0.0, 1.72, 0.0, rngRange(rng, 0.95, 1.22)],
    [-1.02 * w, 1.64, rngRange(rng, -0.25, 0.3), rngRange(rng, 0.72, 0.92)],
    [1.04 * w, 1.68, rngRange(rng, -0.3, 0.25), rngRange(rng, 0.74, 0.95)],
    [lean - 0.38 * w, rngRange(rng, 2.28, 2.68), rngRange(rng, -0.2, 0.2), rngRange(rng, 0.68, 0.86)],
    [lean + 0.44 * w, rngRange(rng, 2.35, 2.78), rngRange(rng, -0.2, 0.2), rngRange(rng, 0.60, 0.78)],
    [lean, rngRange(rng, 2.82, 3.35), rngRange(rng, -0.1, 0.15), rngRange(rng, 0.46, 0.64)],
  ];
}

function makeLenticularLobes(rng: Random, altBaseKm: number): Lobe[] {
  // Subtle compact crown lobes embedded inside the smooth horizontal lenticular ellipsoid (never dangling spheres!).
  const alt = altBaseKm;
  return [
    [0.0, alt + 0.14, 0.0, rngRange(rng, 0.42, 0.56)],
    [rngRange(rng, -0.9, -0.5), alt + 0.04, 0.0, rngRange(rng, 0.34, 0.46)],
    [rngRange(rng, 0.5, 0.9), alt + 0.04, 0.0, rngRange(rng, 0.34, 0.46)],
  ];
}

export function buildSeededComposition(seed: number, resolvedArch: ConcreteSkyArchetypeId, baseM: number, coverage: number, preset: { veil: number }): SeededComposition {
  const rng = mulberry32(hashSeed(seed, weatherSalt(resolvedArch) ^ 0x243f6a88));
  const cov = clamp(coverage, 0, 1);
  const coalesce = smoothstep(0.42, 0.96, cov);
  const lowSparse = smoothstep(0.08, 0.36, cov);
  const side = rng() < 0.5 ? -1 : 1;
  const specs: HeroSpec[] = [];

  if (resolvedArch === 'close_overhang') {
    specs.push({
      t: makeAnvilMonolithLobes(rng), az: rngRange(rng, -22, 22),
      dist: rngRange(rng, 9500, 14500), sx: 0.9, sy: 0.9,
      amp: rngRange(rng, 780, 960), veil: true,
      anvil: { y: rngRange(rng, 7.6, 8.3), r: rngRange(rng, 4.8, 6.2), half: 0.9 },
    });
    for (let i = 0; i < 2; i++) {
      specs.push({
        t: i === 0 ? makeTowerLobes(rng) : makeBroadBankLobes(rng),
        az: (i === 0 ? side : -side) * rngRange(rng, 42, 78),
        dist: rngRange(rng, 18000, 36000), sx: rngRange(rng, 0.9, 1.3),
        sy: rngRange(rng, 0.8, 1.1), amp: 520,
      });
    }
  } else if (resolvedArch === 'mid_sky_towers') {
    for (let i = 0; i < 5; i++) {
      // Detached compact towers: lift the entire lobe set above the condensation base.
      const lift = rngRange(rng, 2.2, 2.8);
      const t: Lobe[] = makeCumulusLobes(rng).map(([x, y, z, r]) =>
        [x * 0.65, lift + y * 0.65, z * 0.65, r * 0.65]);
      specs.push({
        t, az: -64 + i * 32 + rngRange(rng, -8, 8),
        dist: i === 2 ? rngRange(rng, 7500, 8500) : rngRange(rng, 9500, 16000),
        sx: 1, sy: 1, amp: rngRange(rng, 360, 500),
      });
    }
  } else if (resolvedArch === 'mega_anvil') {
    // Colossal sculptural cumulonimbus monolith placed across the central valley arc + volumetric anvil.
    const mainAz = rngRange(rng, -24, 24);
    const mainDist = rngRange(rng, 11500, 25500);
    const anvilY = rngRange(rng, 8.0, 9.4);
    specs.push({
      t: makeAnvilMonolithLobes(rng),
      az: mainAz,
      dist: mainDist,
      sx: rngRange(rng, 1.18, 1.46),
      sy: rngRange(rng, 1.02, 1.35),
      amp: rngRange(rng, 880, 1080),
      veil: true,
      anvil: cov >= 0.28
        ? { y: anvilY, r: rngRange(rng, 6.8, 9.4), half: rngRange(rng, 1.15, 1.48) }
        : undefined,
    });
    const oppSign = mainAz >= 0 ? -1 : 1;
    specs.push({
      t: makeTowerLobes(rng),
      az: oppSign * rngRange(rng, 34, 62),
      dist: rngRange(rng, 22000, 35000),
      sx: rngRange(rng, 1.05, 1.38),
      sy: rngRange(rng, 0.85, 1.08),
      amp: rngRange(rng, 580, 740),
    });
    specs.push({
      t: makeBroadBankLobes(rng),
      az: -oppSign * rngRange(rng, 44, 76),
      dist: rngRange(rng, 26000, 42000),
      sx: rngRange(rng, 1.25, 1.60),
      sy: rngRange(rng, 0.78, 1.02),
      amp: rngRange(rng, 460, 620),
    });
    specs.push({
      t: makeCumulusLobes(rng),
      az: oppSign * rngRange(rng, 68, 92),
      dist: rngRange(rng, 28000, 44000),
      sx: rngRange(rng, 1.25, 1.55),
      sy: rngRange(rng, 0.82, 1.02),
      amp: 440,
    });
  } else if (resolvedArch === 'cumulus_street') {
    // Diagonal receding avenue of graduated cumulus marching from foreground flank across center to far peaks!
    const count = cov < 0.24 ? 4 : 6;
    const azStart = side * rngRange(rng, 40, 56);
    const azEnd = -side * rngRange(rng, 32, 52);
    for (let i = 0; i < count; i++) {
      const f = count > 1 ? i / (count - 1) : 0.5;
      const az = lerp(azStart, azEnd, f) + rngRange(rng, -5.5, 5.5);
      const dist = lerp(9000, 44000, Math.pow(f, 0.92)) + rngRange(rng, -1500, 1500);
      const isLead = i === 1 || i === 2;
      specs.push({
        t: isLead ? makeTowerLobes(rng) : makeCumulusLobes(rng),
        az,
        dist: clamp(dist, 7500, 48000),
        sx: rngRange(rng, 1.08, 1.48) * lerp(1.18, 0.94, f),
        sy: rngRange(rng, 0.88, 1.15) * lerp(1.06, 0.86, f),
        amp: isLead ? rngRange(rng, 560, 740) : rngRange(rng, 400, 540),
        veil: i === 2 && rng() < 0.45,
      });
    }
    specs.push({
      t: makeCumulusLobes(rng),
      az: side * rngRange(rng, 72, 92),
      dist: rngRange(rng, 22000, 34000),
      sx: rngRange(rng, 1.25, 1.55),
      sy: rngRange(rng, 0.82, 1.0),
      amp: 460,
    });
  } else if (resolvedArch === 'billowing_wall') {
    // Interlocking panoramic rampart of sweeping cloud walls & towering turrets spanning center + flanks.
    const slots = [-66, -38, -11, 16, 44, 72];
    const tallSlot = 1 + Math.floor(rng() * 4);
    for (let i = 0; i < slots.length; i++) {
      const az = slots[i]! + rngRange(rng, -8, 8);
      const isTall = i === tallSlot || (i === (tallSlot + 2) % slots.length && rng() < 0.6);
      const dist = isTall ? rngRange(rng, 10000, 26000) : rngRange(rng, 15000, 33000);
      specs.push({
        t: isTall ? makeTowerLobes(rng) : makeBroadBankLobes(rng),
        az,
        dist,
        sx: isTall ? rngRange(rng, 1.24, 1.56) : rngRange(rng, 1.38, 1.78),
        sy: isTall ? rngRange(rng, 1.02, 1.28) : rngRange(rng, 0.84, 1.12),
        amp: isTall ? rngRange(rng, 760, 960) : rngRange(rng, 520, 680),
        veil: i === tallSlot,
      });
    }
  } else if (resolvedArch === 'sky_sea_deck') {
    // Broad flat-bottomed interlocking stratocumulus / cumulus continents filling the entire panorama.
    const slots = [-74, -44, -14, 14, 46, 76];
    for (let i = 0; i < slots.length; i++) {
      const az = slots[i]! + rngRange(rng, -9, 9);
      const dist = rngRange(rng, 14500, 34000);
      specs.push({
        t: i % 2 === 0 ? makeBroadBankLobes(rng) : makeCumulusLobes(rng),
        az,
        dist,
        sx: rngRange(rng, 1.58, 2.15),
        sy: rngRange(rng, 0.68, 0.96),
        amp: rngRange(rng, 480, 660),
      });
    }
  } else if (resolvedArch === 'flanking_drama') {
    // Strongly asymmetric one-sided powerhouse (never symmetric twins!): massive tower on `side`, vast open azure opposite.
    const mainAz = side * rngRange(rng, 16, 36);
    specs.push({
      t: makeAnvilMonolithLobes(rng),
      az: mainAz,
      dist: rngRange(rng, 10500, 23500),
      sx: rngRange(rng, 1.12, 1.42),
      sy: rngRange(rng, 1.02, 1.32),
      amp: rngRange(rng, 840, 1040),
      veil: true,
      anvil: (cov >= 0.30 && rng() < 0.60)
        ? { y: rngRange(rng, 8.0, 9.3), r: rngRange(rng, 6.4, 8.8), half: rngRange(rng, 1.1, 1.38) }
        : undefined,
    });
    specs.push({
      t: makeTowerLobes(rng),
      az: side * rngRange(rng, 50, 74),
      dist: rngRange(rng, 21000, 32000),
      sx: rngRange(rng, 1.05, 1.34),
      sy: rngRange(rng, 0.88, 1.12),
      amp: rngRange(rng, 580, 740),
    });
    // Opposite half stays dramatically open with only a low, very distant mountain-rim cloud bank.
    specs.push({
      t: makeBroadBankLobes(rng),
      az: -side * rngRange(rng, 42, 72),
      dist: rngRange(rng, 36000, 48000),
      sx: rngRange(rng, 1.35, 1.72),
      sy: rngRange(rng, 0.56, 0.74),
      amp: 420,
    });
    specs.push({
      t: makeCumulusLobes(rng),
      az: -side * rngRange(rng, 12, 34),
      dist: rngRange(rng, 38000, 48000),
      sx: rngRange(rng, 1.15, 1.45),
      sy: rngRange(rng, 0.58, 0.76),
      amp: 380,
    });
  } else if (resolvedArch === 'high_cirrus_scattered') {
    // Open airy azure sky with boosted high cirrus and a few compact low distant cumulus.
    const count = cov < 0.30 ? 3 : 4;
    const baseAz = rngRange(rng, -55, -22);
    for (let i = 0; i < count; i++) {
      specs.push({
        t: makeCumulusLobes(rng),
        az: baseAz + i * rngRange(rng, 30, 44) + rngRange(rng, -8, 8),
        dist: rngRange(rng, 26000, 46000),
        sx: rngRange(rng, 1.05, 1.48),
        sy: rngRange(rng, 0.62, 0.88),
        amp: rngRange(rng, 360, 480),
      });
    }
  } else {
    // alpine_lenticular: sleek wind-sculpted high-altitude alpine wave/lens saucers hovering over the snow peaks!
    const slots = [rngRange(rng, -48, -28), rngRange(rng, -12, 14), rngRange(rng, 26, 52), rngRange(rng, -80, -58)];
    for (let i = 0; i < slots.length; i++) {
      const altKm = rngRange(rng, 3.6, 6.2);
      const rKm = rngRange(rng, 4.6, 7.6);
      specs.push({
        t: makeLenticularLobes(rng, altKm),
        az: slots[i]!,
        dist: rngRange(rng, 10000, 34000),
        sx: 1.0,
        sy: 1.0,
        amp: rngRange(rng, 240, 340),
        anvil: { y: altKm, r: rKm, half: rngRange(rng, 0.46, 0.72) },
      });
    }
    specs.push({
      t: makeCumulusLobes(rng),
      az: rngRange(rng, 60, 86),
      dist: rngRange(rng, 34000, 46000),
      sx: rngRange(rng, 1.2, 1.5),
      sy: 0.72,
      amp: 400,
    });
  }

  // Coverage-responsive central bridging: when coverage rises above 0.55, add 1-2 sweeping mid-sky cloud banks
  // so high coverage truly fills the sky wall-to-wall instead of leaving gaps!
  if (cov > 0.55) {
    const bridgeCount = cov > 0.80 ? 2 : 1;
    for (let b = 0; b < bridgeCount && specs.length < MAX_HEROES; b++) {
      const bAz = (b === 0 ? rngRange(rng, -18, 18) : side * rngRange(rng, 22, 46));
      specs.push({
        t: makeBroadBankLobes(rng),
        az: bAz,
        dist: rngRange(rng, 14500, 23500),
        sx: rngRange(rng, 1.55, 2.05),
        sy: rngRange(rng, 0.92, 1.18),
        amp: rngRange(rng, 580, 760),
      });
    }
  }

  // At very low coverage (< 0.24), trim to the first 3 primary clouds so clear days stay crisp & airy.
  const activeSpecs = cov < 0.24 ? specs.slice(0, Math.min(3, specs.length)) : specs;

  const heroA = new Float32Array(MAX_HEROES * 4);
  const heroB = new Float32Array(MAX_HEROES * 4);
  const heroC = new Float32Array(MAX_HEROES * 4);
  const lobes = new Float32Array(MAX_LOBES * 4);
  const heroAz: number[] = [];
  const veil: Vec4 = [0, 0, 1, 0];
  let veilY = 9800;
  let heroCount = 0, lobeCount = 0;

  const breadthGain = lerp(0.76, 1.0, lowSparse) * lerp(1.0, 1.46, coalesce);
  const heightGain = lerp(0.84, 1.0, lowSparse) * lerp(1.0, 1.16, coalesce);
  const radiusGain = lerp(0.82, 1.0, lowSparse) * lerp(1.0, 1.28, coalesce);

  for (const h of activeSpecs) {
    if (heroCount >= MAX_HEROES || lobeCount + h.t.length > MAX_LOBES) break;
    const az = h.az * DEG;
    const fwd: [number, number] = [Math.sin(az), -Math.cos(az)];
    const right: [number, number] = [Math.cos(az), Math.sin(az)];
    const sx = (h.sx ?? 1) * breadthGain;
    const sy = (h.sy ?? 1) * heightGain;
    const sr = ((sx + sy) * 0.5) * radiusGain / Math.max(0.5, (breadthGain + heightGain) * 0.5);
    const first = lobeCount;
    let bound = 0, top = baseM;
    for (const [lat0, alt, depth, r0] of h.t) {
      const lat = (h.mirror ? -lat0 : lat0) * 1000 * sx;
      const dep = depth * 1000 * sx;
      const r = r0 * 1000 * sr;
      const y = baseM + (alt - 1.2) * 1000 * sy;
      const x = right[0] * lat - fwd[0] * dep;
      const z = right[1] * lat - fwd[1] * dep;
      lobes.set([x, y, z, r], lobeCount * 4);
      lobeCount++;
      bound = Math.max(bound, Math.hypot(x, z) + r);
      top = Math.max(top, y + r);
    }
    const push = h.amp * 0.47 + 250;
    let anvil: Vec4 = [0, 1, 1, 0];
    if (h.anvil) {
      const ay = baseM + (h.anvil.y - 1.2) * 1000 * lerp(1.0, 1.08, coalesce);
      const ar = h.anvil.r * 1000 * lerp(1.0, 1.22, coalesce);
      const ah = h.anvil.half * 1000;
      anvil = [ay, ar, ah, 1];
      bound = Math.max(bound, ar);
      top = Math.max(top, ay + ah);
    }
    // Keep the full padded bound outside the 240-degree periodic self-overlap zone.
    // Shrink horizontal geometry instead of moving close heroes back to the horizon.
    // The extra margin survives Float32 packing of centers and bounds.
    const maxBound = h.dist / 1.251;
    if (bound + push > maxBound) {
      const scale = Math.max(0, (maxBound - push) / bound);
      for (let i = first; i < lobeCount; i++) {
        lobes[i * 4]! *= scale;
        lobes[i * 4 + 2]! *= scale;
        lobes[i * 4 + 3]! *= scale;
      }
      anvil[1] *= scale;
      bound *= scale;
    }
    if (resolvedArch === 'mid_sky_towers') {
      // Detached clouds retain an absolute floor even when the condensation base is low.
      // Measure after coverage gains and wrap clamping, which both change lobe radii.
      let bottom = Infinity;
      for (let i = first; i < lobeCount; i++) {
        bottom = Math.min(bottom, lobes[i * 4 + 1]! - lobes[i * 4 + 3]!);
      }
      const lift = Math.max(0, 2800 - bottom);
      for (let i = first; i < lobeCount; i++) lobes[i * 4 + 1]! += lift;
      top += lift;
    }
    const cx = fwd[0] * h.dist, cz = fwd[1] * h.dist;
    heroA.set([cx, cz, top + push, bound + push], heroCount * 4);
    heroB.set([first, h.t.length, h.amp, h.density ?? 1], heroCount * 4);
    heroC.set(anvil, heroCount * 4);
    heroAz.push(Math.atan2(cx, -cz));
    if (h.veil && preset.veil > 0 && veil[3] === 0) {
      veil[0] = cx; veil[1] = cz; veil[2] = bound * 1.9; veil[3] = preset.veil;
      veilY = top + 900;
    }
    heroCount++;
  }
  return { heroA, heroB, heroC, lobes, heroAz, heroCount, veil, veilY };
}
