import type { Three, Scene, Object3D, PerspectiveCamera, Renderer, RenderTarget, TargetOptions, Vec3Tuple, Vector3, Vector4 } from "./three-types.ts";
import type { SceneViewMeta } from "./views.ts";
import type { SharedUniforms } from "./glsl.ts";
import type { TodPreset, TodPresets, SceneLightingSnapshot } from "./tod.ts";
import type { ParticleStyle } from "./particles.ts";
import type { WindowMode } from "../companion-stage/window-geometry.ts";

export type Quality = "low" | "balanced" | "high";
export type Tod = "auto" | "day" | "golden" | "blue";
export type SceneId = "colosseum" | "moraine";
export interface SceneSize { w: number; h: number; pr: number; W: number; H: number }
export interface ShadowSpec { center: Vector3; radius: number; range: number; bias: number }
export interface Frame {
  dt: number; time: number; scroll: number; view: string; idle: boolean; reducedMotion: boolean;
  quality: Quality; camera: PerspectiveCamera; sunDir: Vector3; preset: TodPreset;
}
export interface BeforeRender extends Frame { renderer: Renderer; engineApi: EngineApi }
export interface InteriorLight { parent: Object3D; local: Vec3Tuple; color: Vec3Tuple; intensity?: number }

// Scene factories own every scene resource, including allocations before await.
// Abort must dispose partially built resources; a stale returned instance is also disposed.
export interface CameraPose { yaw: number; pitch: number; fov: number }
export interface SceneInstance {
  views?: readonly SceneViewMeta[];
  pose?: CameraPose;
  setView?(id: string): boolean | void;
  exclude?(): Vector4 | null;
  id: SceneId;
  scene: Scene;
  anchor: Object3D;
  dock: { dist: number; height: number; fov: number };
  far: number;
  // Reference aspect of the authored framing. When set and the pane is narrower,
  // the camera uses a bottom-anchored shift-lens projection instead of widening fov.
  shiftRefAspect?: number;
  tod?: TodPresets;
  hazeBase?: number;
  sky?: ReturnType<typeof import("./sky.ts").createSky>;
  fx?: ParticleStyle;
  cascades?: readonly ShadowSpec[];
  interiorLight?: InteriorLight;
  sunVisibility?(headWorld: Vector3, sunDir: Vector3): number;
  update?(frame: Frame): void;
  // Called before the main pass; restore target, clipping, camera layers and uniforms.
  // Use engineApi.reflectionSize and createRenderTarget/releaseRenderTarget for water.
  beforeRender?(frame: BeforeRender): void;
  resize?(size: Readonly<SceneSize>, quality: Quality): void;
  dispose(): void;
}
export interface SceneContext { THREE: Three; engineApi: EngineApi; signal: AbortSignal; quality: Quality; view?: string }
export interface SceneModule { createScene(ctx: SceneContext): Promise<SceneInstance> }
export interface EngineApi {
  glsl: typeof import("./glsl.ts");
  geom: typeof import("./geom.ts");
  sky: typeof import("./sky.ts");
  particles: typeof import("./particles.ts");
  tod: typeof import("./tod.ts");
  shared: SharedUniforms;
  renderer: Renderer;
  size: Readonly<SceneSize>;
  post: PostSettings;
  readonly quality: Quality;
  readonly hdr: boolean;
  reflectionSize(width: number, height: number, quality?: Quality): { width: number; height: number } | null;
  createRenderTarget(width: number, height: number, options?: TargetOptions): RenderTarget;
  releaseRenderTarget(target: RenderTarget): void;
  renderTo(target: RenderTarget | null, scene: Scene, camera: PerspectiveCamera, clear?: boolean): void;
  createResources: typeof import("./resources.ts").createResources;
  sceneResources: typeof import("./resources.ts").sceneResources;
  disposeObject: typeof import("./resources.ts").disposeObject;
  yieldBuild: typeof import("./resources.ts").yieldBuild;
}
export interface PostSettings {
  exposure: number; bloom: number; threshold: number; rays: number; streak: number; ghost: number; stylize: number;
  vignette: number; grain: number; sat: number; ca: number; fade: number; contrast: number;
  rayColor: number[]; gradeShadow: number[]; gradeHigh: number[]; gradeGain: number[];
  sunUV: number[]; sunVis: number;
}
export interface Options {
  bay: HTMLElement; canvas: HTMLCanvasElement; fallback(enabled: boolean): void;
  isIdle(): boolean; activity(): void; THREE: Three;
  loadScene(id: SceneId): Promise<SceneModule>;
  onLighting?(snapshot: SceneLightingSnapshot | null): void;
}
export interface Initial { scene: SceneId; tod: Tod; quality: Quality; view?: string; mode?: WindowMode }
export interface DebugState {
  scene: SceneId | null; ready: boolean; quality: Quality; tod: Tod; todBlend: number; view: string; scroll: number;
  fps: number; frames: number; shadowRenders: number; renderTargets: number;
  geometries: number; textures: number; programs: number; drawCalls: number; contextLost: boolean;
}
export interface Handle {
  bind(list: HTMLElement | null): void; refresh(force?: boolean): void; wake(): void;
  setPreset(scene: SceneId): void; setOptions(options: Partial<Pick<Initial, "tod" | "quality" | "view" | "mode">>): void;
  dispose(): void; debugState(): DebugState;
}
