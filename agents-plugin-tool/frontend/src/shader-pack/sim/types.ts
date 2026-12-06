import type { SignalBank } from "../signals.ts";
import type { BreachPose, BreachSavedState } from "./lens-water-state.ts";
import type { LensWaterSnapshot } from "./lens-water-sim.ts";

export interface SimStepInput {
  camY: number;
  dtSeconds: number;
  timeSeconds: number;
  width: number;
  height: number;
  hold: boolean;
}
export interface SimSnapshot {
  id: "lens-water-v3";
  breach: BreachSavedState;
  water: LensWaterSnapshot;
  emergeAge: number;
  plungeAge: number;
  poseKey: string;
}
export interface SimPreset {
  readonly id: "lens-water-v3";
  /** Reused counters for the latest step; setup/resize work is excluded. */
  readonly frameCounters?: { drawCalls: number; waterUploads: number };
  /** Allocate on mount/resize before step. Dimensions are backing pixels. */
  ensure(width: number, height: number): void;
  step(input: SimStepInput): void;
  publish(bank: SignalBank): void;
  readonly uniforms: Record<"uBreach" | "uBreachT" | "uWater" | "uWaterTex", Float32Array>;
  outputTexture(name: "field" | "trail"): WebGLTexture | null;
  isActive(): boolean;
  pose(input: BreachPose): void;
  advanceTo(age: number, seed: number, aspect: number, lineY: number, amp?: number): void;
  snapshot(): SimSnapshot;
  restore(snapshot: SimSnapshot): void;
  onContextLost(): void;
  /** Rebuilds at the most recently ensured dimensions and restamps wet history. */
  onContextRestored(gl?: WebGL2RenderingContext): void;
  estimateBytes(width: number, height: number): number;
  dispose(): void;
}
