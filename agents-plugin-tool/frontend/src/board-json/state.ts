import { modifiedCard } from "./arrival.ts";
import { historyOrderChanged } from "./projection.ts";
import {
  CHILDREN_MARKER,
  SLOT_CLOSE,
  SLOT_OPEN,
  type BoardJsonDelta,
  type BoardJsonSnapshot,
  type BoardShellState,
  type RenderedFragment,
  type TopicProjection,
} from "./types.ts";

/** Named default cap for retained unprotected fragments (bytes, UTF-16 estimate). */
export const DEFAULT_UNPROTECTED_MAX_BYTES = 4 * 1024 * 1024;

/** Named default cap for retained unprotected fragments (entry count). */
export const DEFAULT_UNPROTECTED_MAX_ENTRIES = 512;

export const TOPIC_HASH_PATTERN = /^[0-9a-f]{16}$/;

// The static reply bar is keyed by topic name and label. patchLeafNode
// copies only the two label attributes onto the persistent editor.
function replyLabelOnly(previous: TopicProjection, next: TopicProjection): boolean {
  const before = previous.nodes.treply, after = next.nodes.treply;
  if (previous.name !== next.name || previous.label === next.label || previous.closed || next.closed ||
      before?.kind !== "static" || after?.kind !== "static" ||
      before.match !== ".wb-treply" || after.match !== before.match ||
      before.children || after.children || before.slots || after.slots) return false;
  const root = previous.nodes[previous.root], target = next.nodes[next.root];
  return previous.root === next.root && root?.kind === "topic" && target?.kind === "topic" &&
    root.ref === target.ref && root.match === target.match && !!root.children?.includes("treply") &&
    root.children.length === target.children?.length &&
    root.children.every((key, i) => key === target.children?.[i]);
}

// Compare canonical projections, independent of held leaves or mounted ranges.
// A paired reply can live inside the panel node and be absent from entries_order.
// Panel aliases, system folds and historical versions are not new messages.
export function boardUpdateFacts(
  previous: TopicProjection | undefined, next: TopicProjection,
  modified?: (key: string, id: string) => void,
) {
  if (previous?.th === next.th) return { layout: false, arrivals: [] as string[] };
  const added = new Set<string>();
  const keys = next.entries_order ?? [];
  for (const id of keys) {
    const entry = next.entries?.[id];
    if (entry && entry.kind !== "system" && !entry.historical && !previous?.entries?.[id]) added.add(id);
  }
  // Every log and system event folds into a 1-line run whose entries_order
  // slot is the run's system: key, so a new run member (a new agent log) is
  // still an arrival for the unread count and live follow.
  for (const [id, entry] of Object.entries(next.entries ?? {})) {
    if (entry.fold && entry.kind !== "system" && !entry.historical && !previous?.entries?.[id]) added.add(id);
  }
  for (const id of Object.keys(next.pairings ?? {})) {
    const reply = next.entries?.[id];
    if (reply?.parent && !previous?.entries?.[id]) added.add(id);
  }
  const arrivals = Array.from(added);

  // A recap or title patch needs no synchronous geometry. ResizeObserver
  // still accounts for wrapping. Compare body keys, including rewritten
  // leaves inside unchanged stream rows and panel slots.
  const body = (topic: TopicProjection, key: string) => {
    const node = topic.nodes[key];
    return node && node.kind !== "head" && node.kind !== "recap" && node.kind !== "topic";
  };
  let layout = !previous || arrivals.length > 0 || historyOrderChanged(previous, next);
  if (previous && !layout) {
    let edits = 0;
    for (const key of Object.keys(next.nodes)) {
      if (!body(next, key)) continue;
      const before = previous.nodes[key], after = next.nodes[key]!;
      if (before && before.ref === after.ref &&
          before.slots?.length === after.slots?.length &&
          !after.slots?.some((id, i) => before.slots?.[i] !== id) &&
          before.children?.length === after.children?.length &&
          !after.children?.some((id, i) => before.children?.[i] !== id)) continue;
      if (key === "treply" && replyLabelOnly(previous, next)) continue;
      layout = true;
      if (!modified) break;
      const id = modifiedCard(previous, next, key);
      if (id) {
        modified(key, id);
        if (++edits === 2) break; // already a burst
      }
    }
    layout ||= Object.keys(previous.nodes).some(key => !next.nodes[key] && body(previous, key));
  }
  return { layout, arrivals };
}

export interface FragmentLookup {
  get(hash: string): RenderedFragment | undefined;
  has(hash: string): boolean;
}

export interface BoardJsonCaps {
  maxUnprotectedBytes?: number;
  maxUnprotectedEntries?: number;
}

export type StateRejectReason =
  | "invalid_payload"
  | "no_baseline"
  | "base_rev_mismatch"
  | "missing_fragment"
  | "inconsistent_order"
  | "inconsistent_topics"
  | "invalid_topic";

export interface StateRejectResult {
  readonly ok: false;
  readonly reason: StateRejectReason;
  readonly detail: string;
}

export interface ApplySnapshotOk {
  readonly ok: true;
  readonly rev: string;
  readonly topics: readonly string[];
}

export interface ApplyDeltaOk {
  readonly ok: true;
  readonly rev: string;
  readonly changedTopics: readonly string[];
  readonly removedTopics: readonly string[];
  readonly orderChanged: boolean;
  readonly shellChanged: boolean;
}

export type ApplySnapshotResult = ApplySnapshotOk | StateRejectResult;
export type ApplyDeltaResult = ApplyDeltaOk | StateRejectResult;

export interface BoardJsonStats {
  readonly rev: string | null;
  readonly topicCount: number;
  readonly appliedCount: number;
  readonly dictEntries: number;
  readonly dictBytes: number;
  readonly protectedEntries: number;
  readonly unprotectedEntries: number;
  readonly unprotectedBytes: number;
  readonly maxUnprotectedBytes: number;
  readonly maxUnprotectedEntries: number;
  readonly evictions: number;
  readonly rejectedSnapshots: number;
  readonly rejectedDeltas: number;
}

export interface BoardJsonState {
  applySnapshot(snapshot: BoardJsonSnapshot): ApplySnapshotResult;
  applyDelta(delta: BoardJsonDelta): ApplyDeltaResult;
  rev(): string | null;
  shell(): BoardShellState | null;
  order(): readonly string[];
  topic(name: string): TopicProjection | undefined;
  topics(): ReadonlyMap<string, TopicProjection>;
  fragment(hash: string): RenderedFragment | undefined;
  dict(): FragmentLookup;
  applied(name: string): TopicProjection | undefined;
  appliedTopics(): ReadonlyMap<string, TopicProjection>;
  markApplied(name: string, projection: TopicProjection): void;
  forgetApplied(name: string): boolean;
  clearApplied(): void;
  stats(): BoardJsonStats;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function ownKeys(obj: Record<string, unknown>): string[] {
  return Object.keys(obj);
}

function hasOwn(obj: Record<string, unknown>, key: string): boolean {
  return Object.prototype.hasOwnProperty.call(obj, key);
}

const VALID_FRAGMENT_KINDS: ReadonlySet<string> = new Set([
  "node",
  "inline",
  "block",
  "panel",
  "panel_diff",
  "reply",
  "framed_doc",
]);

export function estimateFragmentBytes(fragment: RenderedFragment): number {
  let bytes = 64;
  if (typeof fragment.hash === "string") bytes += fragment.hash.length * 2;
  if (typeof fragment.kind === "string") bytes += fragment.kind.length * 2;
  if (typeof fragment.html === "string") bytes += fragment.html.length * 2;
  const frame = fragment.frame;
  if (frame && typeof frame === "object") {
    bytes += 64;
    if (typeof frame.key === "string") bytes += frame.key.length * 2;
    if (typeof frame.topic === "string") bytes += frame.topic.length * 2;
    if (typeof frame.sandbox === "string") bytes += frame.sandbox.length * 2;
    if (typeof frame.entry === "string") bytes += frame.entry.length * 2;
    if (Array.isArray(frame.relay)) {
      for (const r of frame.relay) {
        if (typeof r === "string") bytes += r.length * 2 + 8;
      }
    }
  }
  return bytes;
}

/** Collect every unique fragment hash referenced by a topic projection. */
export function collectTopicRefs(topic: TopicProjection): Set<string> {
  const refs = new Set<string>();
  if (topic.headline_ref) {
    refs.add(topic.headline_ref);
  }
  for (const key of ownKeys(topic.nodes as Record<string, unknown>)) {
    const node = topic.nodes[key];
    if (!node) continue;
    refs.add(node.ref);
    if (node.slots) {
      for (const slot of node.slots) {
        refs.add(slot);
      }
    }
  }
  return refs;
}

function validateFragmentEntry(key: string, value: unknown): string | null {
  if (!isRecord(value)) return `fragment ${key} is not an object`;
  if (typeof value.hash !== "string" || value.hash !== key) {
    return `fragment ${key} hash mismatch`;
  }
  if (typeof value.kind !== "string" || !VALID_FRAGMENT_KINDS.has(value.kind)) {
    return `fragment ${key} invalid kind`;
  }
  if (value.html !== undefined && typeof value.html !== "string") {
    return `fragment ${key} html is not a string`;
  }
  if (value.kind === "framed_doc" && value.frame === undefined) {
    return `fragment ${key} framed_doc missing frame`;
  }
  if (value.frame !== undefined) {
    if (!isRecord(value.frame)) {
      return `fragment ${key} frame is not an object`;
    }
    if (
      typeof value.frame.key !== "string" ||
      typeof value.frame.topic !== "string" ||
      typeof value.frame.sandbox !== "string"
    ) {
      return `fragment ${key} frame missing required string fields`;
    }
    if (value.frame.entry !== undefined && typeof value.frame.entry !== "string") {
      return `fragment ${key} frame.entry is not a string`;
    }
    if (
      value.frame.relay !== undefined &&
      (!Array.isArray(value.frame.relay) || !value.frame.relay.every((r) => typeof r === "string"))
    ) {
      return `fragment ${key} frame.relay must be a string array`;
    }
  }
  return null;
}

function validateShell(shell: unknown): string | null {
  if (!isRecord(shell)) return "board_shell is not an object";
  if (typeof shell.ref !== "string" || shell.ref.length === 0) {
    return "board_shell.ref must be a non-empty string";
  }
  return null;
}

function validateOrderAgainstMap(
  order: unknown,
  topicNames: ReadonlySet<string>,
): { ok: true; order: string[] } | StateRejectResult {
  if (!Array.isArray(order)) {
    return { ok: false, reason: "inconsistent_order", detail: "topic_order must be an array" };
  }
  const seen = new Set<string>();
  const out: string[] = [];
  for (const item of order) {
    if (typeof item !== "string" || item.length === 0) {
      return { ok: false, reason: "inconsistent_order", detail: "topic_order contains non-string entry" };
    }
    if (seen.has(item)) {
      return { ok: false, reason: "inconsistent_order", detail: `duplicate topic ${item} in topic_order` };
    }
    if (!topicNames.has(item)) {
      return { ok: false, reason: "inconsistent_order", detail: `topic_order references missing topic ${item}` };
    }
    seen.add(item);
    out.push(item);
  }
  if (seen.size !== topicNames.size) {
    return {
      ok: false,
      reason: "inconsistent_order",
      detail: `topic_order length (${seen.size}) does not match topics count (${topicNames.size})`,
    };
  }
  return { ok: true, order: out };
}

function validateTopicProjection(
  name: string,
  topic: unknown,
  hasFrag: (hash: string) => boolean,
  getFrag: (hash: string) => RenderedFragment | undefined,
): StateRejectResult | null {
  if (!isRecord(topic)) {
    return { ok: false, reason: "invalid_topic", detail: `topic ${name} is not an object` };
  }
  const t = topic as unknown as TopicProjection;
  if (typeof t.name !== "string" || t.name !== name) {
    return { ok: false, reason: "invalid_topic", detail: `topic ${name} name mismatch` };
  }
  if (typeof t.th !== "string" || !TOPIC_HASH_PATTERN.test(t.th)) {
    return { ok: false, reason: "invalid_topic", detail: `topic ${name} has invalid th` };
  }
  if (typeof t.after !== "string") {
    return { ok: false, reason: "invalid_topic", detail: `topic ${name} missing after string` };
  }
  if (typeof t.root !== "string" || t.root.length === 0 || !isRecord(t.nodes)) {
    return { ok: false, reason: "invalid_topic", detail: `topic ${name} missing root or nodes` };
  }
  if (!hasOwn(t.nodes as Record<string, unknown>, t.root)) {
    return { ok: false, reason: "invalid_topic", detail: `topic ${name} root ${t.root} not in nodes` };
  }
  if (t.headline_ref !== undefined && t.headline_ref !== "") {
    if (typeof t.headline_ref !== "string" || !hasFrag(t.headline_ref)) {
      return { ok: false, reason: "missing_fragment", detail: `topic ${name} missing headline_ref ${String(t.headline_ref)}` };
    }
  }
  for (const key of ownKeys(t.nodes as Record<string, unknown>)) {
    const node = t.nodes[key];
    if (!isRecord(node) || typeof node.ref !== "string" || typeof node.kind !== "string" || typeof node.match !== "string") {
      return { ok: false, reason: "invalid_topic", detail: `topic ${name} node ${key} malformed` };
    }
    if (!hasFrag(node.ref)) {
      return { ok: false, reason: "missing_fragment", detail: `topic ${name} node ${key} missing ref ${node.ref}` };
    }
    if (node.slots !== undefined) {
      if (!Array.isArray(node.slots)) {
        return { ok: false, reason: "invalid_topic", detail: `topic ${name} node ${key} slots not array` };
      }
      for (const slotRef of node.slots) {
        if (typeof slotRef !== "string" || !hasFrag(slotRef)) {
          return { ok: false, reason: "missing_fragment", detail: `topic ${name} node ${key} missing slot ${String(slotRef)}` };
        }
      }
    }
    if (node.children !== undefined) {
      if (!Array.isArray(node.children)) {
        return { ok: false, reason: "invalid_topic", detail: `topic ${name} node ${key} children not array` };
      }
      for (const childKey of node.children) {
        if (typeof childKey !== "string" || !hasOwn(t.nodes as Record<string, unknown>, childKey)) {
          return { ok: false, reason: "invalid_topic", detail: `topic ${name} node ${key} missing child ${String(childKey)}` };
        }
      }
    }
    // Validate referenced markup by role before the canonical state can commit.
    const frag = getFrag(node.ref)!;
    if (frag.kind !== "node" || typeof frag.html !== "string") {
      return { ok: false, reason: "invalid_payload", detail: `topic ${name} node ${key} requires node html` };
    }
    if (key === t.root && !/^\s*<section(?:\s[^>]*|)>[\s\S]*<\/section>\s*$/.test(frag.html)) {
      return { ok: false, reason: "invalid_payload", detail: `topic ${name} root must be section markup` };
    }
    for (const ref of node.slots ?? []) {
      const slot = getFrag(ref)!;
      if (slot.kind === "node" || (slot.kind === "framed_doc" ? !slot.frame : typeof slot.html !== "string")) {
        return { ok: false, reason: "invalid_payload", detail: `topic ${name} node ${key} invalid body slot ${ref}` };
      }
    }
    // Verify slot markers referenced in node markup resolve if present.
    if (frag && typeof frag.html === "string" && frag.html.includes(SLOT_OPEN)) {
      let pos = 0;
      while (true) {
        const start = frag.html.indexOf(SLOT_OPEN, pos);
        if (start < 0) break;
        const refStart = start + SLOT_OPEN.length;
        const end = frag.html.indexOf(SLOT_CLOSE, refStart);
        if (end < 0) break;
        const ref = frag.html.slice(refStart, end);
        if (!hasFrag(ref)) {
          return { ok: false, reason: "missing_fragment", detail: `topic ${name} node ${key} missing inline slot ${ref}` };
        }
        pos = end + SLOT_CLOSE.length;
      }
    }
    if (node.children && node.children.length > 0 && frag.html.split(CHILDREN_MARKER).length !== 2) {
      return { ok: false, reason: "invalid_topic", detail: `topic ${name} shell ${key} missing children marker` };
    }
  }
  // Verify node graph reachable from root is acyclic.
  const visiting = new Set<string>();
  const visited = new Set<string>();
  const walk = (key: string): string | null => {
    if (visiting.has(key)) return `cycle at node ${key}`;
    if (visited.has(key)) return null;
    visiting.add(key);
    const node = t.nodes[key];
    if (node?.children) {
      for (const childKey of node.children) {
        const err = walk(childKey);
        if (err) return err;
      }
    }
    visiting.delete(key);
    visited.add(key);
    return null;
  };
  const cycleErr = walk(t.root);
  if (cycleErr) {
    return { ok: false, reason: "invalid_topic", detail: `topic ${name}: ${cycleErr}` };
  }
  return null;
}

export function createBoardJsonState(caps?: BoardJsonCaps): BoardJsonState {
  const maxUnprotectedBytes = Math.max(0, caps?.maxUnprotectedBytes ?? DEFAULT_UNPROTECTED_MAX_BYTES);
  const maxUnprotectedEntries = Math.max(0, caps?.maxUnprotectedEntries ?? DEFAULT_UNPROTECTED_MAX_ENTRIES);

  let currentRev: string | null = null;
  let currentShell: BoardShellState | null = null;
  let currentOrder: string[] = [];
  const canonicalTopics = new Map<string, TopicProjection>();
  const appliedTopics = new Map<string, TopicProjection>();

  const dict = new Map<string, RenderedFragment>();
  const sizes = new Map<string, number>();
  let totalDictBytes = 0;

  // Refcounts over canonical shell + canonical topics + applied topics.
  // Each topic contributes 1 per unique ref it references.
  const refCounts = new Map<string, number>();
  const canonicalTopicRefs = new Map<string, Set<string>>();
  const appliedTopicRefs = new Map<string, Set<string>>();

  // Insertion-ordered LRU of dictionary entries with refCount === 0.
  const unprotectedLru = new Map<string, number>();
  let unprotectedBytes = 0;
  let evictions = 0;
  let rejectedSnapshots = 0;
  let rejectedDeltas = 0;

  const lookupView: FragmentLookup = {
    get(hash: string): RenderedFragment | undefined {
      const frag = dict.get(hash);
      if (frag !== undefined && unprotectedLru.has(hash)) {
        const sz = unprotectedLru.get(hash)!;
        unprotectedLru.delete(hash);
        unprotectedLru.set(hash, sz);
      }
      return frag;
    },
    has(hash: string): boolean {
      return dict.has(hash);
    },
  };

  function putFragment(hash: string, frag: RenderedFragment): void {
    const newBytes = estimateFragmentBytes(frag);
    const prevBytes = sizes.get(hash);
    dict.set(hash, frag);
    sizes.set(hash, newBytes);
    if (prevBytes === undefined) {
      totalDictBytes += newBytes;
    } else {
      totalDictBytes += newBytes - prevBytes;
    }
    const count = refCounts.get(hash) ?? 0;
    if (count === 0) {
      const oldUnp = unprotectedLru.get(hash);
      if (oldUnp !== undefined) {
        unprotectedBytes -= oldUnp;
        unprotectedLru.delete(hash);
      }
      unprotectedLru.set(hash, newBytes);
      unprotectedBytes += newBytes;
    }
  }

  function incRef(hash: string): void {
    const prev = refCounts.get(hash) ?? 0;
    refCounts.set(hash, prev + 1);
    if (prev === 0) {
      const unp = unprotectedLru.get(hash);
      if (unp !== undefined) {
        unprotectedLru.delete(hash);
        unprotectedBytes -= unp;
      }
    }
  }

  function decRef(hash: string): void {
    const prev = refCounts.get(hash) ?? 0;
    if (prev <= 1) {
      refCounts.delete(hash);
      const sz = sizes.get(hash);
      if (sz !== undefined && !unprotectedLru.has(hash)) {
        unprotectedLru.set(hash, sz);
        unprotectedBytes += sz;
      }
    } else {
      refCounts.set(hash, prev - 1);
    }
  }

  function incRefSet(refs: ReadonlySet<string>): void {
    for (const h of refs) incRef(h);
  }

  function decRefSet(refs: ReadonlySet<string>): void {
    for (const h of refs) decRef(h);
  }

  function dropUnprotectedKey(hash: string): boolean {
    if ((refCounts.get(hash) ?? 0) > 0) return false;
    const sz = sizes.get(hash);
    if (sz === undefined) return false;
    dict.delete(hash);
    sizes.delete(hash);
    totalDictBytes -= sz;
    const unp = unprotectedLru.get(hash);
    if (unp !== undefined) {
      unprotectedLru.delete(hash);
      unprotectedBytes -= unp;
    }
    evictions++;
    return true;
  }

  function evictUnprotected(): void {
    while (
      unprotectedLru.size > 0 &&
      (unprotectedLru.size > maxUnprotectedEntries || unprotectedBytes > maxUnprotectedBytes)
    ) {
      const oldest = unprotectedLru.keys().next();
      if (oldest.done) break;
      dropUnprotectedKey(oldest.value);
    }
  }

  function applySnapshot(snapshot: BoardJsonSnapshot): ApplySnapshotResult {
    const reject = (reason: StateRejectReason, detail: string): StateRejectResult => {
      rejectedSnapshots++;
      return { ok: false, reason, detail };
    };
    if (!isRecord(snapshot)) {
      return reject("invalid_payload", "snapshot must be an object");
    }
    if (typeof snapshot.rev !== "string" || snapshot.rev.length === 0) {
      return reject("invalid_payload", "snapshot.rev must be a non-empty string");
    }
    const shellErr = validateShell(snapshot.board_shell);
    if (shellErr) {
      return reject("invalid_payload", shellErr);
    }
    if (!isRecord(snapshot.topics) || !isRecord(snapshot.content_dict)) {
      return reject("invalid_payload", "snapshot.topics and snapshot.content_dict must be objects");
    }
    const incomingDict = snapshot.content_dict as Record<string, RenderedFragment>;
    for (const key of ownKeys(incomingDict)) {
      const err = validateFragmentEntry(key, incomingDict[key]);
      if (err) return reject("invalid_payload", err);
    }
    const hasFrag = (hash: string): boolean => hasOwn(incomingDict, hash);
    const getFrag = (hash: string): RenderedFragment | undefined =>
      hasOwn(incomingDict, hash) ? incomingDict[hash] : undefined;

    if (!hasFrag(snapshot.board_shell.ref)) {
      return reject("missing_fragment", `missing board_shell fragment ${snapshot.board_shell.ref}`);
    }
    const incomingTopics = snapshot.topics as Record<string, TopicProjection>;
    const topicNames = new Set(ownKeys(incomingTopics));
    const orderCheck = validateOrderAgainstMap(snapshot.topic_order, topicNames);
    if (!orderCheck.ok) {
      rejectedSnapshots++;
      return orderCheck;
    }
    for (const name of orderCheck.order) {
      const topicErr = validateTopicProjection(name, incomingTopics[name], hasFrag, getFrag);
      if (topicErr) {
        rejectedSnapshots++;
        return topicErr;
      }
    }

    // Commit atomically. Increment new refs before decrementing old refs so
    // shared fragments never transition through refCount 0.
    for (const key of ownKeys(incomingDict)) {
      const frag = incomingDict[key];
      if (frag) putFragment(key, frag);
    }
    const nextTopicRefs = new Map<string, Set<string>>();
    for (const name of orderCheck.order) {
      const t = incomingTopics[name]!;
      const refs = collectTopicRefs(t);
      nextTopicRefs.set(name, refs);
      incRefSet(refs);
    }
    incRef(snapshot.board_shell.ref);

    // Release previous canonical references.
    if (currentShell !== null) {
      decRef(currentShell.ref);
    }
    for (const prevRefs of canonicalTopicRefs.values()) {
      decRefSet(prevRefs);
    }

    canonicalTopics.clear();
    canonicalTopicRefs.clear();
    for (const name of orderCheck.order) {
      canonicalTopics.set(name, incomingTopics[name]!);
      canonicalTopicRefs.set(name, nextTopicRefs.get(name)!);
    }
    for (const name of appliedTopics.keys()) {
      if (!canonicalTopics.has(name)) releaseApplied(name);
    }
    currentRev = snapshot.rev;
    currentShell = snapshot.board_shell;
    currentOrder = orderCheck.order;

    evictUnprotected();
    return { ok: true, rev: currentRev, topics: currentOrder.slice() };
  }

  function applyDelta(delta: BoardJsonDelta): ApplyDeltaResult {
    const reject = (reason: StateRejectReason, detail: string): StateRejectResult => {
      rejectedDeltas++;
      return { ok: false, reason, detail };
    };
    if (currentRev === null || currentShell === null) {
      return reject("no_baseline", "cannot apply delta without canonical snapshot");
    }
    if (!isRecord(delta)) {
      return reject("invalid_payload", "delta must be an object");
    }
    if (typeof delta.base_rev !== "string" || delta.base_rev !== currentRev) {
      return reject(
        "base_rev_mismatch",
        `delta base_rev ${String(delta.base_rev)} does not match canonical rev ${currentRev}`,
      );
    }
    if (typeof delta.rev !== "string" || delta.rev.length === 0) {
      return reject("invalid_payload", "delta.rev must be a non-empty string");
    }
    if (delta.board_shell !== undefined) {
      const shellErr = validateShell(delta.board_shell);
      if (shellErr) return reject("invalid_payload", shellErr);
    }
    if (delta.topic_upserts !== undefined && !isRecord(delta.topic_upserts)) {
      return reject("invalid_payload", "delta.topic_upserts must be an object");
    }
    if (delta.topic_removes !== undefined && !Array.isArray(delta.topic_removes)) {
      return reject("invalid_payload", "delta.topic_removes must be an array");
    }
    if (delta.content_dict !== undefined && !isRecord(delta.content_dict)) {
      return reject("invalid_payload", "delta.content_dict must be an object");
    }
    if (delta.content_evict !== undefined && !Array.isArray(delta.content_evict)) {
      return reject("invalid_payload", "delta.content_evict must be an array");
    }

    const incomingDict = (delta.content_dict ?? {}) as Record<string, RenderedFragment>;
    for (const key of ownKeys(incomingDict)) {
      const err = validateFragmentEntry(key, incomingDict[key]);
      if (err) return reject("invalid_payload", err);
    }
    const hasFrag = (hash: string): boolean => hasOwn(incomingDict, hash) || dict.has(hash);
    const getFrag = (hash: string): RenderedFragment | undefined =>
      hasOwn(incomingDict, hash) ? incomingDict[hash] : dict.get(hash);

    const nextShell = delta.board_shell ?? currentShell;
    if (!hasFrag(nextShell.ref)) {
      return reject("missing_fragment", `missing board_shell fragment ${nextShell.ref}`);
    }

    const upserts = (delta.topic_upserts ?? {}) as Record<string, TopicProjection>;
    const upsertNames = ownKeys(upserts);
    const removeSet = new Set<string>();
    const removes: string[] = [];
    if (delta.topic_removes) {
      for (const name of delta.topic_removes) {
        if (typeof name !== "string" || name.length === 0) {
          return reject("inconsistent_topics", "topic_removes contains non-string entry");
        }
        if (hasOwn(upserts, name)) {
          return reject("inconsistent_topics", `topic ${name} present in both topic_removes and topic_upserts`);
        }
        if (!removeSet.has(name)) {
          removeSet.add(name);
          removes.push(name);
        }
      }
    }

    const nextTopicNames = new Set<string>(canonicalTopics.keys());
    for (const name of removeSet) {
      nextTopicNames.delete(name);
    }
    for (const name of upsertNames) {
      nextTopicNames.add(name);
    }

    const rawNextOrder = delta.topic_order !== undefined ? delta.topic_order : currentOrder;
    const orderCheck = validateOrderAgainstMap(rawNextOrder, nextTopicNames);
    if (!orderCheck.ok) {
      rejectedDeltas++;
      return orderCheck;
    }

    for (const name of upsertNames) {
      const topicErr = validateTopicProjection(name, upserts[name], hasFrag, getFrag);
      if (topicErr) {
        rejectedDeltas++;
        return topicErr;
      }
    }

    // All validation passed; commit atomically.
    for (const key of ownKeys(incomingDict)) {
      const frag = incomingDict[key];
      if (frag) putFragment(key, frag);
    }

    const shellChanged = delta.board_shell !== undefined && delta.board_shell.ref !== currentShell.ref;
    if (shellChanged) {
      incRef(nextShell.ref);
      decRef(currentShell.ref);
    }

    const changedTopics: string[] = [];
    for (const name of upsertNames) {
      const nextTopic = upserts[name]!;
      const nextRefs = collectTopicRefs(nextTopic);
      const prevRefs = canonicalTopicRefs.get(name);
      incRefSet(nextRefs);
      if (prevRefs) decRefSet(prevRefs);
      canonicalTopics.set(name, nextTopic);
      canonicalTopicRefs.set(name, nextRefs);
      changedTopics.push(name);
    }

    const removedTopics: string[] = [];
    for (const name of removes) {
      releaseApplied(name);
      const prevRefs = canonicalTopicRefs.get(name);
      if (prevRefs) {
        decRefSet(prevRefs);
        canonicalTopicRefs.delete(name);
      }
      if (canonicalTopics.delete(name)) {
        removedTopics.push(name);
      }
    }

    const orderChanged =
      delta.topic_order !== undefined &&
      (orderCheck.order.length !== currentOrder.length ||
        orderCheck.order.some((name, idx) => currentOrder[idx] !== name));

    currentRev = delta.rev;
    currentShell = nextShell;
    currentOrder = orderCheck.order;

    if (delta.content_evict) {
      for (const hash of delta.content_evict) {
        if (typeof hash === "string") {
          dropUnprotectedKey(hash);
        }
      }
    }
    evictUnprotected();

    return {
      ok: true,
      rev: currentRev,
      changedTopics,
      removedTopics,
      orderChanged,
      shellChanged: delta.board_shell !== undefined,
    };
  }

  function markApplied(name: string, projection: TopicProjection): void {
    const nextRefs = collectTopicRefs(projection);
    const prevRefs = appliedTopicRefs.get(name);
    incRefSet(nextRefs);
    if (prevRefs) decRefSet(prevRefs);
    appliedTopics.set(name, projection);
    appliedTopicRefs.set(name, nextRefs);
    evictUnprotected();
  }

  // Batch release with canonical updates before enforcing the cache caps.
  function releaseApplied(name: string): boolean {
    const prevRefs = appliedTopicRefs.get(name);
    if (!appliedTopics.delete(name)) return false;
    if (prevRefs) {
      decRefSet(prevRefs);
      appliedTopicRefs.delete(name);
    }
    return true;
  }

  function forgetApplied(name: string): boolean {
    const removed = releaseApplied(name);
    evictUnprotected();
    return removed;
  }

  function clearApplied(): void {
    for (const prevRefs of appliedTopicRefs.values()) {
      decRefSet(prevRefs);
    }
    appliedTopics.clear();
    appliedTopicRefs.clear();
    evictUnprotected();
  }

  return {
    applySnapshot,
    applyDelta,
    rev: () => currentRev,
    shell: () => currentShell,
    order: () => currentOrder.slice(),
    topic: (name: string) => canonicalTopics.get(name),
    topics: () => canonicalTopics,
    fragment: (hash: string) => lookupView.get(hash),
    dict: () => lookupView,
    applied: (name: string) => appliedTopics.get(name),
    appliedTopics: () => appliedTopics,
    markApplied,
    forgetApplied,
    clearApplied,
    stats(): BoardJsonStats {
      return {
        rev: currentRev,
        topicCount: canonicalTopics.size,
        appliedCount: appliedTopics.size,
        dictEntries: dict.size,
        dictBytes: totalDictBytes,
        protectedEntries: dict.size - unprotectedLru.size,
        unprotectedEntries: unprotectedLru.size,
        unprotectedBytes,
        maxUnprotectedBytes,
        maxUnprotectedEntries,
        evictions,
        rejectedSnapshots,
        rejectedDeltas,
      };
    },
  };
}
