import type { SkyTier, SkyQualityProfileId, SkyQualityProfile, SkyLayerName, ResolvedSkyProfile } from './sky-profile.ts';
import type { SkyLayer } from './sky-shaders-contract.ts';
import type { WeatherStatePayload, Vec3, RgbTuple } from './types.ts';
import type { seedOffsetsFor, archetypeTraits } from './sky-presets.ts';
import type { SkyDisplay } from './sky-atmosphere.ts';
export interface SkyOptions extends Omit<WeatherStatePayload, 'seed'> {
  seed?: number | string;
  tier?: SkyTier;
  /** Display-only overrides. Keep cloud generation and sampler bindings shared. */
  display?: { backdropFragment: string; precipVertex: string };
  profile?: SkyQualityProfileId | Partial<SkyQualityProfile>;
  enabledLayers?: readonly SkyLayerName[];
  preset?: string;
  refAltitudeM?: number;
  quality?: string;
  morphTickMode?: string;
  cloudsEnabled?: boolean;
  precipEnabled?: boolean;
}

export interface SkyParams {
  preset:string;
  weather:string;
  season:string;
  tod:string;
  style:string;
  seed:number;
  archetype:string;
  sunElevationDeg:number;
  sunAzimuthDeg:number;
  windSpeed:number;
  windAngleDeg:number;
  coverage:number;
  cloudBaseM:number;
  haze:number;
  overcast:number;
  fogBoost:number;
  wetness:number;
  snowCover:number;
  precipType:number;
  precipIntensity:number;
  visibilityKm:number;
  nightFactor:number;
  refAltitudeM:number;
  quality:string;
  morphTickMode:string;
  cloudsEnabled:boolean;
  precipEnabled:boolean;
}

export interface SkyProgram {
  program:WebGLProgram;
  u:Record<string, WebGLUniformLocation | null>;
}

export interface SkyTarget {
  tex:WebGLTexture;
  fbo:WebGLFramebuffer;
  w:number;
  h:number;
  halfFloat:boolean;
  snapshot?:SkySnapshot;
}

export interface SkySnapshot {
  preset:string;
  weather:string;
  seed:number;
  archetype:string;
  resolvedArchetype:string;
  seedOff:ReturnType<typeof seedOffsetsFor>;
  traits:ReturnType<typeof archetypeTraits>;
  sunW:number[];
  coverage:number;
  base:number;
  quality:string;
  scroll:number;
  bakedPhase:number;
  timestamp:number;
  refAltitude:number;
  light:Vec3;
  atmosphere:Vec3;
  shadowPhases:[number, number];
}

export interface SkyUnit {
  spec?:SkyLayer;
  index:number;
  w:number;
  h:number;
  cols:number;
  rows:number;
  totalTiles:number;
  texelRad:number;
  A:SkyTarget;
  B:SkyTarget;
  S:SkyTarget;
  fade:number;
  fadeDur:number;
  /** refine: the first complete bake that replaces a cold-start preview. */
  stage:{snap:SkySnapshot;q:number[];done:number;burst:boolean;refine:boolean;lead:number} | null;
  snap:SkySnapshot | null;
  pendingPromote:boolean;
  pendingBurst:boolean;
  pendingRefine:boolean;
  burstFade:boolean;
  pendingFadeDur:number;
  pendingSnap:SkySnapshot | null;
}

export interface SkyResources {
  targets:SkyTarget[];
  programs:SkyProgram[];
  units:(SkyUnit | null)[];
  profile:ResolvedSkyProfile;
  noiseSize:number;
  precipCount:number;
  vao:WebGLVertexArrayObject | null;
  noise:WebGLTexture | null;
  precipVao:WebGLVertexArrayObject | null;
  precipQuadBuf:WebGLBuffer | null;
  precipInstBuf:WebGLBuffer | null;
  fallbackLayer:WebGLTexture | null;
  fallbackShadow:WebGLTexture | null;
  transmittance:SkyProgram;
  multiple:SkyProgram;
  skyView:SkyProgram;
  air: {trans:SkyTarget; multi:SkyTarget; view:SkyTarget; staged:SkyTarget};
  hero:SkyProgram;
  puff:SkyProgram;
  cirrus:SkyProgram;
  shadow:SkyProgram;
  backdrop:SkyProgram;
  debug:SkyProgram;
  precip:SkyProgram;
}

export interface SkyDrawContext {
  profile:ResolvedSkyProfile;
  moonDir:Vec3;
  moonColor:RgbTuple;
  precipCount:number;
  /** Eased environment that matches the cloud banks on screen. */
  shown:SkyDisplay;
  effectiveWindSpeed():number;
  ready:boolean;
  contextDirty:boolean;
  res:SkyResources|null;
  disposed:boolean;
  params:SkyParams;
  styleWeights:number[];
  simTime:number;
  windVec:number[];

  lightning:number;
  locCache:WeakMap<WebGLProgram, Record<string, WebGLUniformLocation|null>>;
  resolvedArchetype():string;
  layerShift(i:number):number;
  getDebugInfo():{layerTextures:(WebGLTexture|null)[];shadowTexture:WebGLTexture|null;layerShifts:number[];tileCount:number;tilesDone:number;activeBakeLayer:number};
}
