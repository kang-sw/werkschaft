import type { Cue } from "./compile.ts";
import { anchorName } from "./value.ts";
import type { AnchorReference } from "./value.ts";
import { anchorOwner } from "./validate.ts";
export { anchorOwner } from "./validate.ts";

export interface StageInput {
  cue: Cue;
  previous?: Cue;
  name: string;
  mirrorIK?: boolean;
  omitPalm?: boolean;
  /** Transition fraction at evaluation time (0..1); absent keeps the legacy
   * duration-only reading for direct callers that do not supply one. */
  fraction?: number;
}

export interface StageNode<T> {
  key: string;
  items: T[];
  required: Set<string>;
  stage: 0 | 1 | 2;
}

function transitioning(item: StageInput): boolean {
  return item.cue.duration > 0 && (item.fraction === undefined || item.fraction < 1);
}

export function solverSwitch(cue: Cue | undefined, previous: Cue | undefined): boolean {
  return cue?.kind === "ik" && previous?.kind === "ik"
    && (cue.solver !== previous.solver || cue.tip !== previous.tip || !!cue.twistRef || !!previous.twistRef);
}

// Shared with track.ts, whose sampler must follow the same ancestry the
// stage plan declares. stage-plan only type-imports compile.ts, so
// track -> stage-plan has no cycle. True only when interrupted
// solver-switch ancestry reaches the sampler's prior-IK reconstruction;
// the scan stops at the first completed link and never walks finished
// cue history.
export function poseBoundary(cue: Cue, previous: Cue | undefined): boolean {
  if (cue.duration <= 0 || !previous) return false;
  if (solverSwitch(cue, previous)) return true;
  let next = cue;
  for (let prior: Cue | undefined = previous; prior; prior = prior.prior) {
    if (next.tick - prior.tick >= prior.duration) return false;
    if (solverSwitch(prior, prior.prior)) return true;
    next = prior;
  }
  return false;
}

function pushPriorReaders(readers: Cue[], prior: Cue | undefined, next: Cue, deep: boolean): void {
  while (prior) {
    if (prior.kind === "prop" || prior.kind === "ik") readers.push(prior);
    else if (prior.kind !== "ik_off") break;
    if (!deep || prior.kind === "prop") break;
    if (!(prior.duration > 0 && next.tick - prior.tick < prior.duration)) break;
    next = prior;
    prior = prior.prior;
  }
}

// Cues whose anchors the sampler actually reads for one staged item: the cue
// itself, plus — only while its transition is still running — the prior cue
// evaluated to reconstruct the transition start. A finished transition must
// not keep stale dependencies alive. ik_off declares no anchors of its own
// and fades from the previous ik, so it reads that cue (existing precedent).
// Beyond the immediate predecessor the sampler reads ancestry only through
// prior-IK reconstruction, which runs solely at a pose boundary (an
// interrupted solver switch); same-solver overlaps evaluate the immediate
// previous cue directly. A prior prop is evaluated directly and never
// recurses.
function stageReaders(item: StageInput): readonly Cue[] {
  const { cue, previous } = item;
  if (cue.kind === "ik_off") {
    if (previous?.kind !== "ik") return [];
    const readers: Cue[] = [];
    pushPriorReaders(readers, previous, cue, poseBoundary(cue, previous));
    return readers;
  }
  if (!transitioning(item) || !previous) return [cue];
  const readers: Cue[] = [cue];
  pushPriorReaders(readers, previous, cue, cue.kind === "ik" && poseBoundary(cue, previous));
  return readers;
}

// Compiled palm refs share identity with their entries in anchors; other
// options retain their own refs even when they read the same anchor name.
// omitPalm drops only palm refs, consistently on every reader cue.
function filteredAnchors(item: StageInput, reader: Cue): Cue["anchors"] {
  return item.omitPalm && reader.kind === "ik" && reader.palmAnchors?.length
    ? reader.anchors.filter(anchor => !reader.palmAnchors!.includes(anchor)) : reader.anchors;
}

// Anchors a staged cue reads. ik_off fades from the previous ik, so it reads that
// cue's anchors even though it declares none of its own. A transitioning
// prop/ik cue likewise reads its previous cue's anchors to reconstruct the
// transition start, so deps must include them until the transition ends.
export function stageAnchors(item: StageInput): Cue["anchors"] {
  const readers = stageReaders(item);
  if (readers.length === 1) return filteredAnchors(item, readers[0]!);
  const anchors: AnchorReference[] = [];
  for (const reader of readers) anchors.push(...filteredAnchors(item, reader));
  return anchors;
}

export type HandoffKind = "incoming" | "outgoing";

// Whether a prop item may be staged after its blocked arm in a pinned
// handoff. Incoming: the prop is attaching to the arm from elsewhere, so the
// arm reads it at its previous placement (existing eligibility, including a
// finished transition whose pin was captured and the zero-duration ik_off
// precedent). An instant attach also qualifies when the arm reaches the
// prop only through a prior reader — no active current arm cue reads it —
// so the pin covers the transition start exactly like ik_off; a current
// read stays a permanent cycle. Outgoing: the prop is leaving the arm during
// its transition and the current cue no longer depends on the arm, so the
// arm reads it at the boundary placement it was held at. A prop that still
// depends on the arm in its current cue is a permanent cycle, never a
// handoff.
// True when every active arm item reaches the prop only through a prior
// reader: no current ik cue reads it, and no ik_off fade (whose effective
// source is its previous ik) reads it either.
function priorOnlyPropRead(armItems: readonly StageInput[] | undefined, propKey: string): boolean {
  if (!armItems?.length) return false;
  let prior = false;
  for (const item of armItems) {
    const reads = (reader: Cue) => filteredAnchors(item, reader)
      .some(anchor => anchorOwner(anchorName(anchor, item.mirrorIK)) === propKey);
    if (item.cue.kind === "ik_off") {
      if (item.previous?.kind === "ik" && reads(item.previous)) return false;
      continue;
    }
    if (item.cue.kind !== "ik") continue;
    if (reads(item.cue)) return false;
    if (!prior && stageAnchors(item).some(anchor => anchorOwner(anchorName(anchor, item.mirrorIK)) === propKey)) prior = true;
  }
  return prior;
}

export function handoffKind(item: StageInput, armKey: string, armItemsAllIkOff: boolean, armItems?: readonly StageInput[]): HandoffKind | undefined {
  const { cue, previous } = item;
  if (cue.kind !== "prop" || previous?.kind !== "prop") return undefined;
  if (cue.placement.kind === "attach" && anchorOwner(cue.placement.socket) === armKey
    && (cue.duration > 0 || armItemsAllIkOff || priorOnlyPropRead(armItems, `prop:${cue.name}`))
    && !previous.anchors.some(anchor => anchorOwner(anchor.name) === armKey)) return "incoming";
  if (transitioning(item)
    && previous.placement.kind === "attach" && anchorOwner(previous.placement.socket) === armKey
    && !(cue.placement.kind === "attach" && anchorOwner(cue.placement.socket) === armKey)
    && !cue.anchors.some(anchor => anchorOwner(anchorName(anchor, item.mirrorIK)) === armKey)) return "outgoing";
  return undefined;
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
      // Any reader cue (current or a transitioning prior) carrying palm refs
      // can form the cycle; omitPalm then drops palm refs on every reader.
      if (!stageReaders(item).some(reader => reader.kind === "ik" && reader.palmAnchors?.length)) return item;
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
          const allIkOff = node.items.every(item => item.cue.kind === "ik_off");
          const eligible = blocked.flatMap(key => tasks.filter(task => {
            if (task.key !== key || !task.required.has(node.key)) return false;
            // Every prop item that itself depends on this arm must be a
            // handoff: one eligible sibling must not mask another item's
            // permanent cycle. Items that never depended on the arm
            // contribute no cycle edge.
            const dependent = task.items.filter(item => stageAnchors(item)
              .some(anchor => anchorOwner(anchorName(anchor, item.mirrorIK)) === node.key));
            return dependent.length > 0
              && dependent.every(item => handoffKind(item, node.key, allIkOff, node.items));
          }));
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
    const live = [...active.values()]
      .filter(({ cue }) => cue.kind !== "ik_off" || tick < cue.tick + cue.duration)
      // Fraction at this tick: a transition that has ended by now contributes
      // no previous-cue dependencies (or outgoing handoff eligibility) here.
      .map(item => ({ ...item, fraction: item.cue.duration > 0
        ? Math.min(1, Math.max(0, (tick - item.cue.tick) / item.cue.duration)) : 1 }));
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
