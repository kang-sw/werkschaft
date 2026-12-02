import type { Cue } from "./compile.ts";
import { anchorName } from "./value.ts";
import { isHumanoidBone } from "./validate.ts";

export interface StageInput {
  cue: Cue;
  previous?: Cue;
  name: string;
  mirrorIK?: boolean;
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
  return cue.kind === "ik_off" ? (previous?.kind === "ik" ? previous.anchors : []) : cue.anchors;
}

export function anchorOwner(anchor: string): string {
  const id = anchor.split("#", 1)[0]!;
  const alias = /^(?:palm|hand|shoulder)_([lr])$/.exec(id);
  if (alias) return `ik:hand_${alias[1]}`;
  const arm = isHumanoidBone(id) && /^(left|right)(?:Shoulder|UpperArm|LowerArm|Hand|Thumb|Index|Middle|Ring|Little)/.exec(id);
  if (arm) return arm[1] === "left" ? "ik:hand_l" : "ik:hand_r";
  return id === "head" || id === "neck" ? "ik:head" : `prop:${id}`;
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
        if (index < 0) throw new Error(`cyclic IK/prop anchors at ${tasks[0]!.key}`);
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
