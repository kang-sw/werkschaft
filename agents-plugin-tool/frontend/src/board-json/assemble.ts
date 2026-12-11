import {
  CHILDREN_MARKER,
  SLOT_CLOSE,
  SLOT_OPEN,
  type BoardShellState,
  type TopicProjection,
} from "./types.ts";
import { TOPIC_HASH_PATTERN, type FragmentLookup } from "./state.ts";

export function validateTh(th: string): string {
  if (!TOPIC_HASH_PATTERN.test(th)) {
    throw new RangeError(`invalid topic hash: ${th}`);
  }
  return th;
}

/** Replace the first literal occurrence of marker without interpreting '$' patterns. */
function replaceOnceLiteral(source: string, marker: string, replacement: string): string {
  const idx = source.indexOf(marker);
  if (idx < 0) return source;
  return source.slice(0, idx) + replacement + source.slice(idx + marker.length);
}

/** Replace every literal occurrence of marker without interpreting '$' patterns. */
function replaceAllLiteral(source: string, marker: string, replacement: string): string {
  if (!source.includes(marker)) return source;
  return source.split(marker).join(replacement);
}

export function substituteSlots(html: string, slots: readonly string[] | undefined, dict: FragmentLookup): string {
  let out = html;
  if (slots && slots.length > 0) {
    for (const ref of slots) {
      const frag = dict.get(ref);
      if (!frag) {
        throw new Error(`missing slot fragment ${ref}`);
      }
      out = replaceAllLiteral(out, SLOT_OPEN + ref + SLOT_CLOSE, frag.html ?? "");
    }
    return out;
  }
  // Fallback scan when assembling a sub-fragment whose slot refs were not enumerated separately.
  if (!out.includes(SLOT_OPEN)) return out;
  let result = "";
  let pos = 0;
  while (true) {
    const start = out.indexOf(SLOT_OPEN, pos);
    if (start < 0) {
      result += out.slice(pos);
      return result;
    }
    const refStart = start + SLOT_OPEN.length;
    const end = out.indexOf(SLOT_CLOSE, refStart);
    if (end < 0) {
      result += out.slice(pos);
      return result;
    }
    const ref = out.slice(refStart, end);
    const frag = dict.get(ref);
    if (!frag) {
      throw new Error(`missing slot fragment ${ref}`);
    }
    result += out.slice(pos, start) + (frag.html ?? "");
    pos = end + SLOT_CLOSE.length;
  }
}

/**
 * Assemble one keyed node and its descendants from dictionary fragments only.
 * Mirrors internal/wswhiteboard/board_projection.go assembleNode.
 */
export function assembleNode(topic: TopicProjection, dict: FragmentLookup, key: string): string {
  const node = topic.nodes[key];
  if (!node) {
    throw new Error(`missing node ${key} in topic ${topic.name}`);
  }
  const frag = dict.get(node.ref);
  if (!frag) {
    throw new Error(`missing fragment ${node.ref} for node ${key}`);
  }
  let html = frag.html ?? "";
  const children = node.children;
  if ((children && children.length > 0) || html.includes(CHILDREN_MARKER)) {
    let childrenHtml = "";
    if (children) {
      for (const childKey of children) {
        childrenHtml += assembleNode(topic, dict, childKey);
      }
    }
    html = replaceOnceLiteral(html, CHILDREN_MARKER, childrenHtml);
  }
  if (node.slots && node.slots.length > 0) {
    html = substituteSlots(html, node.slots, dict);
  }
  return html;
}

/**
 * Assemble one topic <section>, inserting data-th before the opening tag's first '>'.
 * Mirrors internal/wswhiteboard/board_projection.go AssembleTopicHTML.
 */
export function assembleTopic(topic: TopicProjection, dict: FragmentLookup): string {
  const th = validateTh(topic.th);
  const raw = assembleNode(topic, dict, topic.root);
  const at = raw.indexOf(">");
  if (at < 0) {
    throw new Error(`malformed topic root fragment for ${topic.name}`);
  }
  return raw.slice(0, at) + ` data-th="${th}"` + raw.slice(at);
}

export interface AssembleBoardInput {
  readonly order: readonly string[];
  readonly topics: ReadonlyMap<string, TopicProjection> | Record<string, TopicProjection>;
  readonly shell: BoardShellState;
}

function getTopic(
  topics: ReadonlyMap<string, TopicProjection> | Record<string, TopicProjection>,
  name: string,
): TopicProjection | undefined {
  if (topics instanceof Map) return topics.get(name);
  const rec = topics as Record<string, TopicProjection>;
  return Object.prototype.hasOwnProperty.call(rec, name) ? rec[name] : undefined;
}

/**
 * Assemble the complete board region: sum of (topic section + after) over order,
 * followed by the shell fragment. Byte-identical to BoardProjection.AssembleBoardHTML.
 */
export function assembleBoard(board: AssembleBoardInput, dict: FragmentLookup): string {
  let out = "";
  for (const name of board.order) {
    const topic = getTopic(board.topics, name);
    if (!topic) {
      throw new Error(`missing topic ${name} in board assembly`);
    }
    out += assembleTopic(topic, dict);
    out += topic.after;
  }
  const shellFrag = dict.get(board.shell.ref);
  if (!shellFrag) {
    throw new Error(`missing shell fragment ${board.shell.ref}`);
  }
  out += shellFrag.html ?? "";
  return out;
}
