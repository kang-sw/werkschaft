import type { Cue } from "./compile.ts";
import { anchorName } from "./value.ts";
import { anchorOwner } from "./validate.ts";
export { anchorOwner } from "./validate.ts";

export interface StageInput {
  cue: Cue;
  previous?: Cue;
  name: string;
  mirrorIK?: boolean;
  omitPalm?: boolean;
}

export interface StageNode<T> {
  key: string;
  items: T[];
  required: Set<string>;
  stage: 0 | 1 | 2;
}

// Anchors a staged cue reads. ik_off fades from the previous ik, so it reads that
// cue's anchors even though it declares none of its own.
export function stageAnchors(item: StageInput): Cue["anchors"] {
  const { cue, previous } = item;
  const reader = cue.kind === "ik_off" ? (previous?.kind === "ik" ? previous : undefined) : cue;
  const anchors = reader?.anchors ?? [];
  // Compiled palm refs share identity with their entries in anchors; other
  // options retain their own refs even when they read the same anchor name.
  return item.omitPalm && reader?.kind === "ik" && reader.palmAnchors?.length
    ? anchors.filter(anchor => !reader.palmAnchors!.includes(anchor)) : anchors;
}

class StageCycleError extends Error {}

// Cross-source combinations can cycle even when each compiled clip is acyclic.
// Retry only after a cycle; the ordinary frame retains one planning pass.
export function planRuntimeStages<T extends StageInput>(inputs: readonly T[]) {
  try {
    return planStages(inputs);
  } catch (error) {
    if (!(error instanceof StageCycleError)) throw error;
    let dropped = false;
    const fallback = inputs.map(item => {
      const reader = item.cue.kind === "ik_off" ? item.previous : item.cue;
      if (reader?.kind !== "ik" || !reader.palmAnchors?.length) return item;
      dropped = true;
      return { ...item, omitPalm: true };
    });
    if (!dropped) throw error;
    return planStages(fallback);
  }
}

export function planStages<T extends StageInput>(inputs: readonly T[]): {
  node: StageNode<T>;
  handoffs: readonly StageNode<T>[];
}[] {
  const nodes = new Map<string, StageNode<T>>();
  for (const item of inputs) {
    const cue = item.cue;
    if (cue.kind !== "ik" && cue.kind !== "ik_off" && cue.kind !== "prop") continue;
    const key = `${cue.kind === "prop" ? "prop" : "ik"}:${item.name}`;
    let node = nodes.get(key);
    if (!node) {
      node = { key, items: [], required: new Set(), stage: key === "ik:head" ? 1 : 0 };
      nodes.set(key, node);
    }
    node.items.push(item);
    for (const anchor of stageAnchors(item)) {
      const owner = anchorOwner(anchorName(anchor, item.mirrorIK));
      if (owner !== key) node.required.add(owner);
      if (owner === "ik:head" && key !== owner) node.stage = 2;
    }
  }
  if (nodes.size > 8) throw new Error("clip frame exceeds 8 active IK/prop nodes");
  for (let pass = 0; pass < nodes.size; ++pass) {
    for (const node of nodes.values()) {
      if (node.stage === 0 && [...node.required].some(key => nodes.get(key)?.stage === 2)) node.stage = 2;
    }
  }
  const pending = new Set(nodes.keys());
  const ordered: { node: StageNode<T>; handoffs: StageNode<T>[] }[] = [];
  for (const stage of [0, 1, 2]) {
    const tasks = [...nodes.values()].filter(node => node.stage === stage);
    while (tasks.length) {
      let index = tasks.findIndex(node => [...node.required].every(key => !pending.has(key)));
      let handoffs: StageNode<T>[] = [];
      if (index < 0) {
        index = tasks.findIndex(node => {
          if (!node.key.startsWith("ik:") || node.stage === 1) return false;
          const blocked = [...node.required].filter(key => pending.has(key));
          const eligible = blocked.flatMap(key => tasks.filter(task => task.key === key
            && task.required.has(node.key)
            && task.items.some(({ cue, previous }) => cue.kind === "prop"
              && cue.placement.kind === "attach" && anchorOwner(cue.placement.socket) === node.key
              && (cue.duration > 0 || node.items.every(item => item.cue.kind === "ik_off")) && previous?.kind === "prop"
              && !previous.anchors.some(anchor => anchorOwner(anchor.name) === node.key))));
          if (!eligible.length || eligible.length !== blocked.length) return false;
          handoffs = eligible;
          return true;
        });
        if (index < 0) throw new StageCycleError(`cyclic IK/prop anchors at ${tasks[0]!.key}`);
      }
      const [node] = tasks.splice(index, 1);
      ordered.push({ node: node!, handoffs });
      pending.delete(node!.key);
    }
  }
  return ordered;
}

export function validateStageTracks(tracks: ReadonlyMap<string, readonly Cue[]>): void {
  const changes = [...tracks.values()].flatMap(track => track.flatMap((cue, index) => {
    if (cue.kind !== "ik" && cue.kind !== "ik_off" && cue.kind !== "prop") return [];
    const name = cue.kind === "prop" ? cue.name : cue.effector;
    const key = `${cue.kind === "prop" ? "prop" : "ik"}:${name}`;
    return [{ tick: cue.tick, key, input: { cue, name, previous: track[index - 1] } }];
  })).sort((a, b) => a.tick - b.tick);
  const active = new Map<string, StageInput>();
  for (let i = 0; i < changes.length; ++i) {
    const { tick, key, input } = changes[i]!;
    active.set(key, input);
    if (changes[i + 1]?.tick === tick) continue;
    const live = [...active.values()].filter(({ cue }) => cue.kind !== "ik_off" || tick < cue.tick + cue.duration);
    const plan = planStages(live);
    // Invariant: an ik/ik_off reading a prop anchor never runs before that prop unless a pinned handoff covers it.
    const seen = new Set<string>();
    for (const { node, handoffs } of plan) {
      if (node.key.startsWith("ik:")) {
        for (const need of node.required) {
          if (need.startsWith("prop:") && plan.some(p => p.node.key === need) && !seen.has(need) && !handoffs.some(h => h.key === need)) {
            throw new Error(`${node.key} reads ${need} before it is staged`);
          }
        }
      }
      seen.add(node.key);
    }
  }
}
