import { LAYERS, SHADOW_EXTENT_M, SHADOW_TEX_SIZE, NOISE_SIZE } from './sky-shaders-contract.ts';
import type { SkyLayer } from './sky-shaders-contract.ts';

const DEG = Math.PI / 180;
export const TARGETS_PER_UNIT = 3; // A, B, S render targets per active layer/shadow unit
const BYTES_PER_RGBA8 = 4;

export type SkyTier = 1 | 2;

export type SkyQualityProfileId = 'full' | 'rail-compact';
export type CloudLayerName = 'cirrus' | 'hero' | 'bank' | 'near';
export type SkyLayerName = CloudLayerName | 'shadow';

export const ALL_SKY_LAYERS: readonly SkyLayerName[] = [
  'cirrus',
  'hero',
  'bank',
  'near',
  'shadow',
] as const;

export const GROUND_ENABLED_LAYERS: readonly SkyLayerName[] = ALL_SKY_LAYERS;
export const ABOVE_CLOUD_SEA_ENABLED_LAYERS: readonly SkyLayerName[] = ['cirrus'] as const;

export interface SkyQualityProfile {
  readonly id: SkyQualityProfileId;
  readonly tier: SkyTier;
  readonly ambientTilesPerSec: { readonly slow: number; readonly normal: number };
  readonly layers: readonly SkyLayer[];
  readonly shadowSize: number;
  readonly shadowExtentM: number;
  readonly noiseSize: number;
  readonly burstTiles: number;
  readonly maxFadesPerFrame: number;
  readonly precipCount: number;
  readonly maxDpr: number;
  readonly maxBackingPixels: number;
}

export interface SkyVramBreakdown {
  readonly layerBytes: readonly [number, number, number, number];
  readonly shadowBytes: number;
  readonly noiseBytes: number;
  readonly atmosphereBytes: number;
  readonly totalBytes: number;
  readonly totalMiB: number;
}

export interface ResolvedSkyProfile extends SkyQualityProfile {
  readonly enabledLayers: readonly SkyLayerName[];
  readonly enabledMask: readonly [boolean, boolean, boolean, boolean, boolean];
  readonly vram: SkyVramBreakdown;
}

function cloneLayer(layer: SkyLayer, scale = 1): SkyLayer {
  const w = Math.max(64, Math.round(layer.w * scale));
  const h = Math.max(32, Math.round(layer.h * scale));
  const texelRad = scale === 1 ? layer.texelRad : Number((layer.texelRad / scale).toFixed(7));
  return {
    name: layer.name,
    w,
    h,
    periodDeg: layer.periodDeg,
    el: [layer.el[0], layer.el[1]],
    sweep: layer.sweep,
    phaseGain: layer.phaseGain,
    texelRad,
    period: layer.periodDeg * DEG,
  };
}

/** The rail looks one way, about 55 degrees wide, so its atlases cover only a forward
 *  window that follows the cloud drift. Fewer texels then land about 1.4x denser per axis,
 *  shaped per layer so they stay square on screen. */
const RAIL_WINDOW_DEG = 150;
const RAIL_ATLAS: Record<string, [number, number]> = {cirrus: [256, 192], hero: [640, 320], bank: [640, 320], near: [640, 320]};
function railLayer(layer: SkyLayer): SkyLayer {
  const [w, h] = RAIL_ATLAS[layer.name]!, period = RAIL_WINDOW_DEG * DEG;
  return {...cloneLayer(layer), w, h, periodDeg: RAIL_WINDOW_DEG, period, texelRad: Number((period / w).toFixed(7))};
}

export const FULL_SKY_PROFILE: SkyQualityProfile = {
  id: 'full',
  tier: 1,
  ambientTilesPerSec: {slow: 100, normal: 120},
  layers: LAYERS.map(layer => cloneLayer(layer, 1)),
  shadowSize: SHADOW_TEX_SIZE,
  shadowExtentM: SHADOW_EXTENT_M,
  noiseSize: NOISE_SIZE,
  burstTiles: 4,
  maxFadesPerFrame: 5,
  precipCount: 2800,
  maxDpr: 1.25,
  maxBackingPixels: 2_100_000,
};

export const FULL_SKY_PROFILE_2X: SkyQualityProfile = {
  ...FULL_SKY_PROFILE,
  tier: 2,
  ambientTilesPerSec: {slow: 224, normal: 272},
  burstTiles: 9,
  layers: LAYERS.map((layer, i) => cloneLayer(layer, i === 1 || i === 2 ? 2 : 1)),
  maxDpr: 1.5,
  maxBackingPixels: 4_000_000,
};

export const RAIL_COMPACT_SKY_PROFILE: SkyQualityProfile = {
  id: 'rail-compact',
  tier: 1,
  // Slower wind/phase-driven ambient morph: 6-7 tiles/s cap, batched into
  // coalesced strips instead of the old continuous 25/30 tiles/s treadmill.
  ambientTilesPerSec: {slow: 6, normal: 7},
  layers: LAYERS.map(railLayer),
  shadowSize: Math.max(64, Math.round(SHADOW_TEX_SIZE * 0.5)),
  shadowExtentM: SHADOW_EXTENT_M,
  noiseSize: Math.max(16, Math.round(NOISE_SIZE * 0.5)),
  burstTiles: 2,
  maxFadesPerFrame: 5,
  precipCount: 900,
  maxDpr: 1.25,
  maxBackingPixels: 450_000,
};

export const SKY_QUALITY_PROFILES: Record<SkyQualityProfileId, SkyQualityProfile> = {
  full: FULL_SKY_PROFILE,
  'rail-compact': RAIL_COMPACT_SKY_PROFILE,
};

export function normalizeEnabledLayers(enabledLayers?: readonly SkyLayerName[]): {
  enabledLayers: readonly SkyLayerName[];
  enabledMask: readonly [boolean, boolean, boolean, boolean, boolean];
} {
  const source = enabledLayers === undefined ? GROUND_ENABLED_LAYERS : enabledLayers;
  const set = new Set<SkyLayerName>(source);
  const canonical: SkyLayerName[] = [];
  const mask: [boolean, boolean, boolean, boolean, boolean] = [false, false, false, false, false];
  for (let i = 0; i < ALL_SKY_LAYERS.length; i++) {
    const name = ALL_SKY_LAYERS[i]!;
    if (set.has(name)) {
      mask[i] = true;
      canonical.push(name);
    }
  }
  return { enabledLayers: canonical, enabledMask: mask };
}

export function estimateNoise3DBytes(noiseSize: number): number {
  let dim = Math.max(1, Math.floor(noiseSize));
  let bytes = 0;
  while (dim >= 1) {
    bytes += dim * dim * dim * BYTES_PER_RGBA8;
    if (dim === 1) break;
    dim = Math.max(1, Math.floor(dim / 2));
  }
  return bytes;
}

export function estimateSkyVramBytes(
  profile: SkyQualityProfileId | SkyQualityProfile,
  enabledLayers?: readonly SkyLayerName[],
  halfFloat: readonly boolean[] = [true, true, false, true],
  airHalfFloat = true,
): SkyVramBreakdown {
  const base = typeof profile === 'string'
    ? (SKY_QUALITY_PROFILES[profile] ?? FULL_SKY_PROFILE)
    : profile;
  const { enabledMask } = normalizeEnabledLayers(enabledLayers);
  const layerBytes: [number, number, number, number] = [0, 0, 0, 0];
  for (let i = 0; i < 4; i++) {
    if (i === 2 || !enabledMask[i]) continue;
    const L = base.layers[i];
    if (!L) continue;
    layerBytes[i] = L.w * L.h * (halfFloat[i] ? 8 : BYTES_PER_RGBA8) * TARGETS_PER_UNIT;
  }
  const shadowBytes = enabledMask[4]
    ? base.shadowSize * base.shadowSize * BYTES_PER_RGBA8 * TARGETS_PER_UNIT
    : 0;
  const noiseBytes = estimateNoise3DBytes(base.noiseSize);
  const atmosphereBytes = (128 * 48 + 32 * 16 + 2 * 192 * 128) * (airHalfFloat ? 8 : 4);
  const totalBytes = atmosphereBytes + 8 /* solid fallbacks */ + layerBytes[0] + layerBytes[1] + layerBytes[2] + layerBytes[3] + shadowBytes + noiseBytes;
  return {
    layerBytes,
    shadowBytes,
    noiseBytes,
    atmosphereBytes,
    totalBytes,
    totalMiB: totalBytes / (1024 * 1024),
  };
}

export function resolveSkyProfile(
  profile?: SkyQualityProfileId | Partial<SkyQualityProfile>,
  tierOrLayers: SkyTier | readonly SkyLayerName[] = 1,
  enabledLayers?: readonly SkyLayerName[],
): ResolvedSkyProfile {
  const tier = typeof tierOrLayers === 'number' ? tierOrLayers : 1;
  if (typeof tierOrLayers !== 'number') enabledLayers = tierOrLayers;
  const baseId: SkyQualityProfileId = typeof profile === 'string'
    ? (profile === 'rail-compact' ? 'rail-compact' : 'full')
    : (profile?.id === 'rail-compact' ? 'rail-compact' : 'full');
  const base = baseId === 'full' && tier === 2 ? FULL_SKY_PROFILE_2X : SKY_QUALITY_PROFILES[baseId];
  const builtin = profile === FULL_SKY_PROFILE || profile === FULL_SKY_PROFILE_2X || profile === RAIL_COMPACT_SKY_PROFILE;
  const overrides = typeof profile === 'object' && profile && !builtin ? profile : undefined;
  const layers: SkyLayer[] = (overrides?.layers ?? base.layers).map(layer => ({
    ...layer,
    el: [layer.el[0], layer.el[1]] as [number, number],
    period: layer.period || layer.periodDeg * DEG,
  }));
  const merged: SkyQualityProfile = {
    id: baseId,
    tier: base.tier,
    ambientTilesPerSec: overrides?.ambientTilesPerSec ?? base.ambientTilesPerSec,
    layers,
    shadowSize: Math.max(32, Math.floor(overrides?.shadowSize ?? base.shadowSize)),
    shadowExtentM: Math.max(500, Number(overrides?.shadowExtentM ?? base.shadowExtentM)),
    noiseSize: Math.max(16, Math.floor(overrides?.noiseSize ?? base.noiseSize)),
    burstTiles: Math.max(1, Math.floor(overrides?.burstTiles ?? base.burstTiles)),
    maxFadesPerFrame: Math.max(1, Math.floor(overrides?.maxFadesPerFrame ?? base.maxFadesPerFrame)),
    precipCount: Math.max(0, Math.floor(overrides?.precipCount ?? base.precipCount)),
    maxDpr: Math.max(0.5, Number(overrides?.maxDpr ?? base.maxDpr)),
    maxBackingPixels: Math.max(64_000, Math.floor(overrides?.maxBackingPixels ?? base.maxBackingPixels)),
  };
  const { enabledLayers: canonicalLayers, enabledMask } = normalizeEnabledLayers(enabledLayers);
  const vram = estimateSkyVramBytes(merged, canonicalLayers);
  return {
    ...merged,
    enabledLayers: canonicalLayers,
    enabledMask,
    vram,
  };
}
