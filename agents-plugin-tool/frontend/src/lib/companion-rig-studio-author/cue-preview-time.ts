import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import { stepOptions } from "./ast.ts";

export interface CueStepTiming {
  readonly atS: number;
  readonly durS: number;
  readonly activeEndS: number;
}

function cueChannels(step: readonly unknown[]): string[] {
  const op = step[0];
  if (op === "hips" || op === "look") return [op];
  if (op === "pose" && step[1] && typeof step[1] === "object" && !Array.isArray(step[1])) {
    return Object.keys(step[1] as Record<string, unknown>).map(name => `bone:${name}`);
  }
  if ((op === "ik" || op === "prop" || op === "bone" || op === "expr") && typeof step[1] === "string") {
    return [`${op}:${step[1]}`];
  }
  return [];
}

/** Timing window of one ClipV2 step, capping activeEndS before same-channel overwrites or loop wraps. */
export function cueStepTiming(document: ClipV2Document, stepIndex: number): CueStepTiming | null {
  const step = document.steps[stepIndex];
  if (!step || step[0] === "at" || step[0] === "mark") return null;
  let atS = 0;
  for (let i = 0; i <= stepIndex && i < document.steps.length; i++) {
    const cur = document.steps[i]!;
    if (cur[0] === "at" && typeof cur[1] === "number" && Number.isFinite(cur[1])) atS = Math.max(0, cur[1]);
  }
  const rawDur = stepOptions(step)?.value.dur;
  const durS = typeof rawDur === "number" && Number.isFinite(rawDur) && rawDur > 0 ? rawDur : 0;
  if (durS <= 0) return { atS, durS: 0, activeEndS: atS };
  let upper = atS + durS;
  const channels = new Set(cueChannels(step));
  if (channels.size > 0) {
    let scanAt = atS;
    for (let i = stepIndex + 1; i < document.steps.length; i++) {
      const next = document.steps[i]!;
      if (next[0] === "at" && typeof next[1] === "number" && Number.isFinite(next[1])) {
        scanAt = Math.max(0, next[1]);
        continue;
      }
      if (scanAt > atS && cueChannels(next).some(ch => channels.has(ch))) {
        upper = Math.min(upper, Math.max(atS, scanAt - 0.001));
        break;
      }
    }
  }
  if (Array.isArray(document.loop) && document.loop.length === 2 &&
      typeof document.loop[1] === "number" && Number.isFinite(document.loop[1])) {
    const loopEnd = document.loop[1];
    if (atS < loopEnd && upper >= loopEnd) upper = Math.min(upper, Math.max(atS, loopEnd - 0.001));
  }
  return { atS, durS, activeEndS: Math.max(atS, Math.round(upper * 1000) / 1000) };
}

/** Preview at activeEndS while selecting or dragging a dur>0 cue before its transition ends, avoiding u=0 invisibility. */
export function resolveCuePreviewTime(
  document: ClipV2Document | null | undefined,
  stepIndex: number,
  playTime: number,
  fallbackTotal: number,
  active: boolean,
): number {
  if (!active || !document || stepIndex < 0) return fallbackTotal;
  const timing = cueStepTiming(document, stepIndex);
  if (!timing || timing.durS <= 0) return fallbackTotal;
  return playTime < timing.activeEndS - 1e-6 ? timing.activeEndS : fallbackTotal;
}

/** Tracks cue-end preview state cleanly outside workspace.ts. */
export function createCuePreviewState() {
  let active = false, fallbackStep = -1;
  return {
    clear() { active = false; fallbackStep = -1; },
    activate(stepIndex = -1) { active = true; if (stepIndex >= 0) fallbackStep = stepIndex; else if (stepIndex === -1) fallbackStep = -1; },
    seek(stepIndex = -1, previewCue = false) { active = previewCue; fallbackStep = stepIndex; },
    stepNeedsEval(doc: ClipV2Document | null | undefined, stepIndex: number, playTime: number): boolean {
      const timing = doc ? cueStepTiming(doc, stepIndex) : null;
      return !!timing && timing.durS > 0 && playTime < timing.activeEndS - 1e-6;
    },
    time(doc: ClipV2Document | null | undefined, selectedCueStep: number, playTime: number, total: number, playing: boolean, dragging: boolean): number {
      if (playing) return total;
      const stepIndex = selectedCueStep >= 0 ? selectedCueStep : fallbackStep;
      return resolveCuePreviewTime(doc, stepIndex, playTime, total, active || dragging);
    },
  };
}
