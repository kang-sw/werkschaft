import { interpretClipStep, validateClipV2 } from "../companion-clip-v2/validate.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import { insertKeyframe } from "./timeline-ops.ts";
import { groupTimeline } from "./timeline.ts";
import { stepOptions } from "./ast.ts";

const TARGETED_CHANNEL_OPS = new Set(["ik", "ik_off", "prop", "expr", "bone", "blend", "blend_off"]);
export const stepChannel = (step: readonly unknown[]) =>
  `${String(step[0])}:${TARGETED_CHANNEL_OPS.has(String(step[0])) ? String(step[1]) : ""}`;

// Retain names the interpreter does not consume, including future enum literals.
function retainedOptions(step: readonly unknown[]): Record<string, unknown> {
  const raw = stepOptions(step)?.value ?? {};
  const interpreted = interpretClipStep(step)?.options ?? {};
  return Object.fromEntries(Object.entries(raw).filter(([name]) => !Object.hasOwn(interpreted, name)));
}

export function writeCues(base: ClipV2Document, cues: readonly (readonly unknown[])[], time: number): ClipV2Document {
  if (!Number.isFinite(time)) throw new Error("Cue time must be finite");
  time = Math.max(0, Math.min(600, Math.floor(time * 1000) / 1000));
  // Patch existing steps in-place within the target timestamp group (including split/implicit-0 blocks).
  if (!groupTimeline(base).some(group => group.atS === time)) return insertKeyframe(base, time, cues);

  // Merge only authored bone keys. Keep every other pose value (including expression ASTs).
  const next = structuredClone(base);
  let scanAt = 0, insertionAnchor = -1;
  const indices: number[] = [];
  next.steps.forEach((step, i) => {
    if (step[0] === "at" && typeof step[1] === "number") scanAt = step[1];
    if (scanAt === time) {
      insertionAnchor = i;
      if (step[0] !== "at") indices.push(i);
    }
  });
  const pending: unknown[][] = [];
  for (const cue of cues) {
    const bones = cue[0] === "bone" ? { [String(cue[1])]: cue.slice(2, 5) }
      : cue[0] === "pose" ? cue[1] as Record<string, unknown> : null;
    if (bones) {
      const cueOptions = cue[cue[0] === "bone" ? 5 : 2] ?? { dur: 0 };
      // A pose shares timing across all its bones. Merge only when options match;
      // otherwise retain untouched timing and emit a separate targeted bone cue.
      const poseIndex = indices.findLast(i => next.steps[i]![0] === "pose"
        && JSON.stringify(next.steps[i]![2]) === JSON.stringify(cueOptions));
      for (const [bone, value] of Object.entries(bones)) {
        const retained: Record<string, unknown> = Object.create(null);
        for (const i of indices) {
          const prior = next.steps[i]!;
          if ((prior[0] === "bone" && prior[1] === bone) ||
              (prior[0] === "pose" && Object.hasOwn(prior[1] as object, bone))) {
            Object.assign(retained, retainedOptions(prior));
          }
        }
        for (const i of indices) {
          const step = next.steps[i]!;
          if (step[0] === "pose") delete (step[1] as Record<string, unknown>)[bone];
          if (step[0] === "bone" && step[1] === bone) next.steps[i] = [];
        }
        if (poseIndex !== undefined && !Object.keys(retained).length) {
          (next.steps[poseIndex]![1] as Record<string, unknown>)[bone] = structuredClone(value);
        } else pending.push(["bone", bone, ...value as unknown[], { ...structuredClone(retained), ...structuredClone(cueOptions) as object }]);
      }
    } else {
      const matches = interpretClipStep(cue)
        ? indices.filter(i => next.steps[i]!.length && interpretClipStep(next.steps[i]) && stepChannel(next.steps[i]!) === stepChannel(cue)) : [];
      if (matches.length) {
        const retained = Object.assign(Object.create(null) as Record<string, unknown>, ...matches.map(i => retainedOptions(next.steps[i]!)));
        const replacement = structuredClone([...cue]);
        if (Object.keys(retained).length) {
          const opts = stepOptions(replacement);
          const merged = { ...structuredClone(retained), ...opts?.value };
          if (opts) replacement[opts.index] = merged; else replacement.push(merged);
        }
        next.steps[matches[0]!] = replacement;
        for (const i of matches.slice(1)) next.steps[i] = [];
      } else pending.push(structuredClone([...cue]));
    }
  }
  next.steps.splice(insertionAnchor + 1, 0, ...pending);
  next.steps = next.steps.filter(step => step.length && (step[0] !== "pose" || Object.keys(step[1] as object).length));
  return validateClipV2(JSON.stringify(next), base.key).document;
}
