// ShaderPack v1 engine host contract.
//
// One engine instance per slot host and WebGL2 context. Both slot hosts (the
// Left companion stage and the Right gallery GroundAdapter) drive it through
// this interface; the engine stays fetch-free and receives pack bytes only
// through setShaderPack(source | null).

import type { SkyEnvironmentFrame } from "../scenery/types.ts";
import type { CameraFrame, CameraUniforms } from "./camera.ts";
import type { PackLayer, ShaderPackSource } from "./contract-types.ts";
import type { ShaderPackSkyBinding, StageLighting } from "./frame-data.ts";
import type { SlotId } from "./manifest-types.ts";
import type { PackQuality } from "./targets.ts";

/** Governor level; budgets per level live in targets.ts (TARGET_BUDGET_BYTES). */
export type QualityLevel = PackQuality;
/** Numeric `uQuality` / `quality` identifier value per level. */
export const QUALITY_VALUE: Readonly<Record<QualityLevel, number>> = { low: 0, balanced: 1, high: 2 };

/**
 * Per-frame host input. Hosts reuse one object; the engine never retains it.
 * Offscreen passes always render whole targets. Passes targeting "screen" use
 * viewport (0, 0, width, height) and scissor (0, y, width, rows), so the scene
 * stays fixed while the host's clip changes. The gallery passes y = 0,
 * rows = height.
 */
export interface ShaderPackHostFrame {
  /** Backing-pixel canvas size and device pixel ratio. */
  width: number;
  height: number;
  dpr: number;
  y: number;
  rows: number;
  /** Host clock in seconds (0 under reduced motion on the Left). */
  time: number;
  timeOfDay: number;
  season: number;
  /** Stage projection vec4; the gallery passes [0, 0, 0, 0]. */
  projection: readonly number[];
  /** Lighting used when no sky environment exists (Left: palette(timeOfDay)). */
  fallbackLighting: StageLighting;
  /** Scroll, pointer, and window inputs; the engine adds dt, time, width, height. */
  camera: Omit<CameraFrame, "dtSeconds" | "timeSeconds" | "width" | "height">;
}

/** What a host sky adapter needs to draw into the engine's bound target. */
export interface ShaderPackSkyView {
  frame: ShaderPackHostFrame;
  camera: CameraUniforms;
  environment: SkyEnvironmentFrame;
}

export interface ShaderPackSkySpec {
  /** null when the pack declares no ws-sky (ws-precip alone still needs the weather core). */
  sky: { profile: "rail-compact" | "full"; layers: "ground" | "cirrus" } | null;
  precip: boolean;
}

/**
 * Host sky core adapter. Left: wraps createStageSky (selected by its
 * profile-keyed entry, not skyProfileKey(preset)) plus createStagePrecip.
 * Right: wraps the gallery host's createSkyBase instance.
 * The engine owns no sky resources; the adapter's targets are accounted by
 * sky-profile.ts, not the pack budget.
 */
export interface ShaderPackSkyHost {
  /** null spec releases the sky selection. Idempotent for an unchanged spec. */
  select(spec: ShaderPackSkySpec | null): void;
  /** Advances bakes and returns the environment, or null before the sky is ready. */
  update(time: number): SkyEnvironmentFrame | null;
  binding(): ShaderPackSkyBinding | null;
  /** ws-sky with draw: true. Draws the backdrop into the bound framebuffer. */
  drawBackdrop(view: ShaderPackSkyView): void;
  /** ws-precip. Returns true when particles were drawn. */
  drawPrecipitation(view: ShaderPackSkyView, options: {
    depth: boolean; camera: readonly [number, number, number]; lens: readonly [number, number, number];
  }): boolean;
  /** The `precipActive` identifier: the ws-precip slot has live particles. */
  precipitationActive(): boolean;
  /** The `skyBusy` identifier: the sky core is animating or rebaking. */
  busy(): boolean;
  /** Context lost or restored: rebuilds or releases the host-owned sky resources. */
  onContextLost?(): void;
  onContextRestored?(): void;
}

export interface ShaderPackEngineOptions {
  slot: SlotId;
  sky?: ShaderPackSkyHost | null;
  /** Initial governor level; default "balanced". */
  quality?: QualityLevel;
  /** Millisecond clock for lifecycle, cooldowns, and the wall-clock watchdog fallback. */
  now?: () => number;
  /** Test hook: extra milliseconds added to each measured frame (injected slow frames). */
  frameCostHook?: () => number;
}

export interface ShaderPackIssue {
  /** Pack file and 1-based line for GLSL errors; absent for pack-level failures. */
  file?: string;
  line?: number;
  pass?: string;
  code: "validation" | "include" | "compile" | "link" | "budget" | "texture" | "context";
  message: string;
}

export type ShaderPackLoadOutcome =
  | { ok: true; id: string; layer: PackLayer; rev: string }
  /** The previous revision (if any) stays bound and drawing. */
  | { ok: false; id: string; layer: PackLayer; rev: string; issues: ShaderPackIssue[] }
  /** A newer setShaderPack call replaced this one before it committed. */
  | { ok: false; superseded: true };

export type ShaderPackEngineEvent =
  /** The scenery proxy cleared quarantine on Reload after the selected pack was removed. */
  | { type: "reload-no-source" }
  | { type: "committed"; id: string; layer: PackLayer; rev: string }
  | { type: "error"; id: string; layer: PackLayer; rev: string; issues: ShaderPackIssue[] }
  | { type: "quarantine"; id: string; layer: PackLayer; rev: string; reason: "slow-frames" | "context-loss" }
  | { type: "quality"; level: QualityLevel };

/** Deterministic capture pose (`__wsShaderPackPose`). */
export interface ShaderPackPose {
  /** Camera source value (screens or progress, after clamp). */
  elevation: number;
  emergeAge?: number;
  plungeAge?: number;
  /** Holds the engine clock at this many seconds until releasePose(). */
  time?: number;
}

export interface ShaderPackStats {
  id: string | null;
  layer: PackLayer | null;
  rev: string | null;
  quality: QualityLevel;
  /** Viewport-relative target scale chosen by the budget planner. */
  scale: "full" | "half" | "quarter" | null;
  bytes: number;
  frames: number;
  /** Counters for the last rendered frame. */
  passesRun: number;
  drawCalls: number;
  simPasses: number;
  waterUploads: number;
  lastFrameMs: number;
  pending: boolean;
  quarantined: boolean;
  issues: readonly ShaderPackIssue[];
}

export interface ShaderPackEngine {
  /**
   * Starts a transactional load (compile via KHR_parallel_shader_compile when
   * available, polled on render). Resolves once committed, failed, or
   * superseded. null unloads and resolves immediately.
   */
  setShaderPack(source: ShaderPackSource | null): Promise<ShaderPackLoadOutcome>;
  /** Draws one frame; returns false when nothing is bound or the pack is quarantined. */
  render(frame: ShaderPackHostFrame): boolean;
  /** Pack cadence decision; null without a bound pack. A pending load reports active. */
  cadence(): { active: boolean; fps: number } | null;
  pose(pose: ShaderPackPose): void;
  releasePose(): void;
  onContextLost(): void;
  onContextRestored(): void;
  stats(): ShaderPackStats;
  subscribe(listener: (event: ShaderPackEngineEvent) => void): () => void;
  /** Reload banner: clears the in-memory quarantine and rebuilds the bound revision. */
  clearQuarantine(): void;
  dispose(): void;
}
