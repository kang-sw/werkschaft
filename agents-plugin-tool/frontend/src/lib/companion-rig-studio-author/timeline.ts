import type { ClipV2Document } from "../companion-clip-v2/validate.ts";

export interface TimelineCue {
  readonly stepIndex: number;
  readonly cueIndex: number;
  readonly opcode: string;
}
export interface TimelineGroup {
  readonly atS: number;
  readonly atStepIndices: readonly number[];
  readonly marks: readonly { readonly name: string; readonly stepIndex: number }[];
  readonly cues: readonly TimelineCue[];
}

/** Marks and cues attach to the latest at (implicit 0 before the first at). */
export function groupTimeline(document: ClipV2Document): readonly TimelineGroup[] {
  const groups: { atS: number; atStepIndices: number[]; marks: { name: string; stepIndex: number }[]; cues: TimelineCue[] }[] = [];
  let atS = 0;
  let cueIndex = 0;
  document.steps.forEach((step, stepIndex) => {
    if (step[0] === "at") atS = step[1] as number;
    let group = groups.at(-1);
    if (!group || group.atS !== atS) {
      group = { atS, atStepIndices: [], marks: [], cues: [] };
      groups.push(group);
    }
    if (step[0] === "at") group.atStepIndices.push(stepIndex);
    else if (step[0] === "mark") group.marks.push(Object.freeze({ name: step[1] as string, stepIndex }));
    else group.cues.push(Object.freeze({ stepIndex, cueIndex: cueIndex++, opcode: step[0] as string }));
  });
  return Object.freeze(groups.map(group => Object.freeze({
    ...group, atStepIndices: Object.freeze(group.atStepIndices),
    marks: Object.freeze(group.marks), cues: Object.freeze(group.cues),
  })));
}

/** Inspector selection only: playback's long-lived track state belongs to the engine. */
export function selectTimelineGroup(groups: readonly TimelineGroup[], atS: number): TimelineGroup | undefined {
  if (!Number.isFinite(atS) || atS < 0) throw new Error("Timeline time must be finite and non-negative");
  let selected: TimelineGroup | undefined;
  for (const group of groups) {
    if (group.atS > atS) break;
    selected = group;
  }
  return selected;
}
