import type { SkyTier, SkyQualityProfileId, SkyLayerName } from './sky-profile.ts';
import type { ShaderPackSource } from '../shader-pack/contract-types.ts';
import type { ShaderPackEngineEvent, ShaderPackLoadOutcome } from '../shader-pack/engine-types.ts';

export type WeatherModeId = 'clear' | 'partly_cloudy' | 'overcast' | 'fog' | 'rain' | 'thunderstorm' | 'snow';
export type SeasonId = 'spring' | 'summer' | 'autumn' | 'winter';
export type TodId = 'dawn' | 'day' | 'golden' | 'blue';
export type SkyStyleId = 'realistic' | 'dramatic' | 'painterly';
export type ConcreteSkyArchetypeId = 'close_overhang' | 'mid_sky_towers' | 'mega_anvil' | 'cumulus_street' | 'billowing_wall' | 'sky_sea_deck' | 'flanking_drama' | 'high_cirrus_scattered' | 'alpine_lenticular';
export type SkyArchetypeId = 'auto' | ConcreteSkyArchetypeId;
export type QualityId = 'lite' | 'balanced' | 'high';
export type MorphTickMode = 'slow' | 'normal' | 'off';
export type PrecipType = 0 | 1 | 2;
export type Vec3 = [number, number, number];
export type Vec4 = [number, number, number, number];
export type RgbTuple = [number, number, number];

export interface SkyPalette {
  zenith: RgbTuple;
  mid: RgbTuple;
  horizon: RgbTuple;
  hazeColor: RgbTuple;
  cloudSun: RgbTuple;
  ambTop: RgbTuple;
  ambBottom: RgbTuple;
  bounce: RgbTuple;
  sunColor: RgbTuple;
  sunGlow: RgbTuple;
  ambientSky: RgbTuple;
  sunDisk: number;
  exposure: number;
  fogDensity: number;
}

export interface WeatherStatePayload {
  wmoCode?: number;
  weather?: WeatherModeId;
  season?: SeasonId;
  tod?: TodId;
  sunriseHour?: number;
  sunsetHour?: number;
  utcOffsetMin?: number;
  style?: SkyStyleId;
  instantStyle?: boolean;
  seed?: number;
  archetype?: SkyArchetypeId;
  visibilityKm?: number;
  precipitationIntensity?: number;
  precipIntensity?: number;
  precipType?: PrecipType;
  wetness?: number;
  snowCover?: number;
  overcast?: number;
  fogBoost?: number;
  sunElevationDeg?: number;
  sunAzimuthDeg?: number;
  windSpeed?: number;
  windAngleDeg?: number;
  coverage?: number;
  cloudBaseM?: number;
  haze?: number;
}

export interface RuntimeBlendFrame {
  palette: SkyPalette;
  sunElevationDeg: number;
  sunAzimuthDeg: number;
  nightFactor: number;
  exposure: number;
  starAmt: number;
  fogDensity: number;
  seasonTintRgb: [number, number, number];
  seasonNumId: number;
  baseSnow: number;
  cloudBaseDeltaM: number;
  windSpeedDelta: number;
  evolutionRateScale: number;
  todLabel: TodId;
  seasonLabel: SeasonId;
}

export interface SkyCameraParams {
  eye: Vec3;
  yaw?: number;
  pitch?: number;
  fovYDeg?: number;
  width?: number;
  height?: number;
  near?: number;
  far?: number;
}

export interface SkyCameraState {
  eye: Vec3;
  forward: Vec3;
  right: Vec3;
  up: Vec3;
  yaw: number;
  pitch: number;
  fovY: number;
  aspect: number;
  near: number;
  far: number;
  tanHalfY: number;
  tanHalfX: number;
  width: number;
  height: number;
  proj: Float32Array;
  view: Float32Array;
  viewProj: Float32Array;
}

export interface EnvironmentState {
  time: number;
  dt: number;
  preset: string;
  weather: WeatherModeId;
  season: SeasonId;
  tod: TodId;
  style: SkyStyleId;
  seed: number;
  archetype: SkyArchetypeId;
  resolvedArchetype: ConcreteSkyArchetypeId;
  styleWeights: Vec3;
  sunDir: Vec3;
  sunColor: RgbTuple;
  moonDir: Vec3;
  moonColor: RgbTuple;
  keyDir: Vec3;
  keyCol: RgbTuple;
  mid: RgbTuple;
  sunGlow: RgbTuple;
  starAmt: number;
  profileId: SkyQualityProfileId;
  enabledLayers: readonly SkyLayerName[];
  ambientColor: RgbTuple;
  fogColor: RgbTuple;
  fogDensity: number;
  zenith: RgbTuple;
  horizon: RgbTuple;
  haze: number;
  exposure: number;
  windVec: [number, number];
  windSpeed: number;
  windAngleDeg: number;
  coverage: number;
  cloudBaseM: number;
  cloudsEnabled: boolean;
  precipEnabled: boolean;
  wetness: number;
  snowCover: number;
  rainIntensity: number;
  precipType: PrecipType;
  precipIntensity: number;
  overcast: number;
  fogBoost: number;
  nightFactor: number;
  visibilityKm: number;
  lightning: number;
  seasonTint: RgbTuple;
}

export type SkyEnvironmentFrame = Readonly<EnvironmentState>;

/** Read-only sky services used by ground renderers. */
export interface SkyBaseGroundView {
  getEnvironmentState(): EnvironmentState;
  getEnvironmentFrame(): SkyEnvironmentFrame;
  bindSamplers(gl: WebGL2RenderingContext, program: WebGLProgram, firstUnit?: number, prevTextureUnit?: number): void;
}
export type SkyEnvState = SkyBaseGroundView;

export interface GroundLayerToggles {
  terrain?: boolean;
  grass?: boolean;
  ribbons?: boolean;
  lake?: boolean;
  birds?: boolean;
}
export interface GroundRenderStats {
  drawCalls: number;
  grassInstances: number;
  heroInstances?: number;
  ribbonInstances?: number;
}
export interface GroundCameraDefaults {
  eye: Vec3;
  yaw: number;
  pitch: number;
  fovYDeg: number;
}
export interface SeasonPhase {
  from: SeasonId;
  to: SeasonId;
  t: number;
}

export interface GroundFrameInput {
  /** Continuous calendar blend, pinned to an anchor by a seasonal preset. */
  seasonPhase?: SeasonPhase;
  dt: number;
  elapsed: number;
  width: number;
  height: number;
  /** Raw target, normalized 0..1 with a bottom-left origin. */
  pointerX: number;
  pointerY: number;
  pointerActive: boolean;
  dragging: boolean;
  reducedMotion: boolean;
}
export interface GroundAdapter {
  id: string;
  label?: string;
  getCameraDefaults(): GroundCameraDefaults;
  setQuality(quality: QualityId): void;
  getGrassCount(): number;
  render(camera: SkyCameraState, skyBase: SkyBaseGroundView, layers?: GroundLayerToggles): GroundRenderStats;
  renderFrame?(camera: SkyCameraState, skyBase: SkyBaseGroundView, input?: GroundFrameInput): GroundRenderStats;
  resize?(width: number, height: number): void;
  update?(timeSec: number, dt: number, env: EnvironmentState): void;
  onContextLost?(): void;
  onContextRestored?(gl: WebGL2RenderingContext): void;
  dispose(): void;
}
export type GroundAdapterFactory = (gl: WebGL2RenderingContext) => GroundAdapter;

export interface SceneryPresentation {
  width?: number;
  height?: number;
  visible: boolean;
  theme?: string | null;
  dragging?: boolean;
  paused?: boolean;
}
export interface SceneryInitStage {
  name: string;
  ms: number;
}
export interface SceneryInitStats {
  ready: boolean;
  failed: boolean;
  contextLost: boolean;
  parallelCompile: boolean;
  taskCount: number;
  maxTaskMs: number;
  totalInitMs: number;
  stages: SceneryInitStage[];
  /** Set when the requested ground id is unknown and the default ground was mounted instead. */
  groundFallback?: { requested: string; resolved: string };
}
export interface SceneryHostStats {
  tier?: SkyTier;
  transitioning?: boolean;
  frames: number;
  fpsMode: number;
  idle: boolean;
  seed: number;
  archetype: string;
  width: number;
  height: number;
  pack: { id: string; layer: ShaderPackSource['layer']; rev: string } | null;
}
export interface SceneryMountOptions {
  isIdle?: () => boolean;
  idleAfterMs?: number;
  host: HTMLElement;
  t?: (key: string) => string;
  reduced?: boolean;
  onFallback?: (reason: string) => void;
  groundId?: string;
  shaderPack?: ShaderPackSource | null;
  externalPresentation?: boolean;
  asyncInit?: boolean;
  yieldTask?: () => Promise<void>;
  onReady?: (stats: SceneryInitStats) => void;
  onContextLost?: () => void;
  onContextRestored?: (stats: SceneryInitStats) => void;
  onInitStage?: (stage: string, ms: number) => void;
}
export interface SceneryHostHandle {
  setShaderPack(source: ShaderPackSource | null): Promise<ShaderPackLoadOutcome | null>;
  onShaderPackEvent(listener: (event: ShaderPackEngineEvent) => void): () => void;
  clearQuarantine(): void;
  setPresentation(state: SceneryPresentation): void;
  /** Redraw a resized, visible paused scene once without advancing the animation. */
  repaintStill(): void;
  setPointer(nx: number | null, ny: number | null): void;
  getInitStats(): SceneryInitStats;
  getStats(): SceneryHostStats;
  isReady(): boolean;
  isContextLost(): boolean;
  setActive(active: boolean): void;
  reseed(): number;
  applyWeatherState(payload: WeatherStatePayload | null): void;
  dispose(): void;
}

export type MountOptions = SceneryMountOptions;
export type SceneryHandle = SceneryHostHandle;
