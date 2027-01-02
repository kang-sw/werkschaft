import {
  type NodeKind,
  type RenderedFragment,
  type TopicProjection,
} from "./types.ts";
import { parseSanitizedHTML, type HydrateFn } from "./insert.ts";
import {
  CHOICE_SELECTOR,
  CONFLICT_CLASS,
  type ConflictActions,
  type ConflictKind,
  type IsProtectedFn,
  type TranslateFn,
} from "./protect.ts";
import type { FragmentLookup } from "./state.ts";

export type ReplaceSlotFn = (
  host: Element,
  newFragment: RenderedFragment,
  oldFragment: RenderedFragment | undefined,
  defaultReplace: () => Element[],
) => Element[] | void;

export interface ConflictInfo {
  readonly key: string;
  readonly kind: ConflictKind;
  readonly element: Element;
}

export type PatchStatus = "patched" | "deferred" | "fallback";

export interface PatchResult {
  readonly status: PatchStatus;
  readonly deferred: string[];
  readonly conflicts: ConflictInfo[];
  readonly inserted: Element[];
  readonly mutations: number;
}

export interface PatchTopicInternalResult extends PatchResult {
  readonly appliedProjection: TopicProjection | null;
}

export interface PatchTopicOptions extends ConflictActions {
  /** Report the live item only after its canonical controls have landed. */
  readonly onChoiceReset?: (card: Element) => void;
  readonly hydrate?: HydrateFn;
  readonly isProtected: IsProtectedFn;
  readonly wsT: TranslateFn;
  readonly replaceSlot?: ReplaceSlotFn;
  readonly replacePanelFrame?: (old: Element, incoming: Element) => void;
  readonly keepHistoricalOpen?: (oldPanel: Element, priorArticle: Element) => boolean;
  readonly onHistoricalOpen?: (historyPanel: Element, priorArticle: Element) => void;
  readonly isPanelProtected?: IsProtectedFn;
  readonly evictedEntries?: (history: Element) => Iterable<string>;
  readonly labelFold?: (fold: Element, from: string, to: string) => void;
  readonly forceKeys?: ReadonlySet<string>;
}

const SHELL_KINDS: ReadonlySet<NodeKind> = new Set([
  "topic",
  "stream",
  "row",
  "fold",
  "asks",
  "group",
]);

export const CLIENT_STATE_ATTRS: ReadonlySet<string> = new Set([
  "open",
  "data-open",
  "aria-expanded",
  "aria-pressed",
  "hidden",
  "data-no",
]);
const CHOICE_NOTICE_CLASS = "wb-csr-choice-notice";

const NTH_CHILD_PATTERN = /^(.*):nth-child\((\d+)\)$/;
export const HTML_NS = "http://www.w3.org/1999/xhtml";

export function isShellKind(kind: NodeKind): boolean {
  return SHELL_KINDS.has(kind);
}

function isWbChildren(node: Node | null): boolean {
  return node !== null && node.nodeType === 1 && (node as Element).localName === "wb-children";
}

function isWbFrag(node: Node | null): node is Element {
  return node !== null && node.nodeType === 1 && (node as Element).localName === "wb-frag";
}

export function isSlotHost(el: Element): string | null {
  if (el.childNodes.length !== 1) return null;
  const only = el.firstChild;
  if (!isWbFrag(only)) return null;
  return only.getAttribute("data-ref");
}

export function isClientOnlyElement(node: Node): boolean {
  if (node.nodeType !== 1) return false;
  const el = node as Element;
  const cl = el.classList;
  return (
    cl.contains(CONFLICT_CLASS) ||
    cl.contains(CHOICE_NOTICE_CLASS) ||
    cl.contains("bpc-pending-pill") ||
    cl.contains("sheet-width") ||
    cl.contains("doc-frame-next") ||
    cl.contains("wb-pg-ui")
  );
}

export function splitClasses(raw: string | null): string[] {
  if (!raw) return [];
  return raw.trim().split(/\s+/).filter(Boolean);
}

export function restoreDraftFreeChoiceState(liveEl: Element, canonicalEl: Element): number {
  let mutations = 0;
  if (liveEl.hasAttribute("data-no")) {
    liveEl.removeAttribute("data-no");
    mutations++;
  }
  for (const choice of liveEl.querySelectorAll("[data-no]")) {
    choice.removeAttribute("data-no");
    mutations++;
  }

  const liveChoices = [
    ...(liveEl.matches(CHOICE_SELECTOR) ? [liveEl] : []),
    ...liveEl.querySelectorAll(CHOICE_SELECTOR),
  ];
  const canonicalChoices = [
    ...(canonicalEl.matches(CHOICE_SELECTOR) ? [canonicalEl] : []),
    ...canonicalEl.querySelectorAll(CHOICE_SELECTOR),
  ];
  for (let i = 0; i < liveChoices.length; i++) {
    const liveChoice = liveChoices[i]!;
    const canonicalPressed = canonicalChoices[i]?.getAttribute("aria-pressed");
    if (canonicalPressed === null || canonicalPressed === undefined) {
      if (liveChoice.hasAttribute("aria-pressed")) {
        liveChoice.removeAttribute("aria-pressed");
        mutations++;
      }
    } else if (liveChoice.getAttribute("aria-pressed") !== canonicalPressed) {
      liveChoice.setAttribute("aria-pressed", canonicalPressed);
      mutations++;
    }
  }
  return mutations;
}

export function hasOwn(obj: Record<string, unknown>, key: string): boolean {
  return Object.prototype.hasOwnProperty.call(obj, key);
}

export interface ShellStructure {
  readonly root: Element;
  readonly hostPath: number[];
  readonly host: Element;
  readonly markerIndex: number;
  readonly prefixElements: number;
}

export function inspectShellFragment(doc: Document, html: string): ShellStructure | null {
  const frag = parseSanitizedHTML(doc, html);
  const root = frag.firstElementChild;
  if (!root || root.nextElementSibling !== null) return null;

  const path: number[] = [];
  let cur: Element = root;
  while (true) {
    let foundDirect = -1;
    let elemBefore = 0;
    for (let i = 0; i < cur.childNodes.length; i++) {
      const ch = cur.childNodes[i]!;
      if (isWbChildren(ch)) {
        foundDirect = i;
        break;
      }
      if (ch.nodeType === 1) elemBefore++;
    }
    if (foundDirect >= 0) {
      return { root, hostPath: path, host: cur, markerIndex: foundDirect, prefixElements: elemBefore };
    }
    let nextWrapperIdx = -1;
    let nextWrapper: Element | null = null;
    for (let i = 0; i < cur.children.length; i++) {
      const ch = cur.children[i]!;
      if (ch.querySelector("wb-children") !== null) {
        if (nextWrapper !== null) return null;
        nextWrapper = ch;
        nextWrapperIdx = i;
      }
    }
    if (!nextWrapper) return null;
    path.push(nextWrapperIdx);
    cur = nextWrapper;
  }
}

function resolveLiveShellHost(liveRoot: Element, hostPath: readonly number[]): Element | null {
  let cur: Element = liveRoot;
  for (const idx of hostPath) {
    const next = cur.children[idx];
    if (!next) return null;
    cur = next;
  }
  return cur;
}


const INDEXED_ATTRIBUTES = ["id", "data-row", "data-key", "data-history-item"] as const;

/** Index direct children once. Unsupported CSS retains the native selector path. */
function indexDirectElements(elements: readonly Element[]): (selector: string) => Element[] | null {
  const byToken = new Map<string, Element[]>();
  const tokensByElement = new Map<Element, Set<string>>();
  for (const el of elements) {
    if (isClientOnlyElement(el)) continue;
    const tokens = new Set<string>(["tag:" + el.localName]);
    for (const cls of splitClasses(el.getAttribute("class"))) tokens.add("class:" + cls);
    for (const attr of INDEXED_ATTRIBUTES) {
      const value = el.getAttribute(attr);
      if (value !== null) tokens.add("attr:" + attr + "=" + value);
    }
    tokensByElement.set(el, tokens);
    for (const token of tokens) {
      let bucket = byToken.get(token);
      if (!bucket) { bucket = []; byToken.set(token, bucket); }
      bucket.push(el);
    }
  }
  return (selector) => {
    const tokens: string[] = [];
    let remaining = selector;
    const tag = /^[a-zA-Z][\w-]*/.exec(remaining);
    if (tag) { tokens.push("tag:" + tag[0].toLowerCase()); remaining = remaining.slice(tag[0].length); }
    while (remaining) {
      const named = /^([.#])([_a-zA-Z][\w-]*)/.exec(remaining);
      if (named) {
        tokens.push(named[1] === "." ? "class:" + named[2] : "attr:id=" + named[2]);
        remaining = remaining.slice(named[0].length);
        continue;
      }
      const attr = /^\[(id|data-row|data-key|data-history-item)="([^"\\]*)"\]/.exec(remaining);
      if (!attr) return null;
      tokens.push("attr:" + attr[1] + "=" + attr[2]);
      remaining = remaining.slice(attr[0].length);
    }
    if (!tokens.length) return null;
    let candidates: Element[] | undefined;
    for (const token of tokens) {
      const bucket = byToken.get(token);
      if (!bucket) return [];
      if (!candidates || bucket.length < candidates.length) candidates = bucket;
    }
    return candidates!.filter(el => tokens.every(token => tokensByElement.get(el)!.has(token)));
  };
}

export interface LocatedShell {
  readonly element: Element;
  readonly host: Element;
  readonly prefixElements: number;
  readonly childElements: Map<string, Element>;
}

/**
 * Pure read-only pre-flight locate pass across the prev tree.
 * Returns null if any expected node cannot be located unambiguously,
 * ensuring fallback leaves the DOM completely untouched.
 */
export function locatePrevTree(
  section: Element,
  prev: TopicProjection,
  dict: FragmentLookup,
  unchanged: ReadonlySet<string>,
  historyKey?: string,
): { nodes: Map<string, Element>; shells: Map<string, LocatedShell> } | null {
  const doc = section.ownerDocument;
  const rootNode = prev.nodes[prev.root];
  if (!rootNode || !isShellKind(rootNode.kind)) return null;
  if (!section.matches(rootNode.match)) return null;

  const nodes = new Map<string, Element>();
  const shells = new Map<string, LocatedShell>();

  const walk = (key: string, liveEl: Element): boolean => {
    const node = prev.nodes[key];
    if (!node) return false;
    nodes.set(key, liveEl);
    if (!isShellKind(node.kind) || unchanged.has(key)) return true;

    if (key === historyKey) return true;
    // An unadopted SSR section has no fragment hashes. All of its keyed
    // children are direct children, apart from the dock wrapper below.
    const structure = node.ref ? inspectShellFragment(doc, dict.get(node.ref)?.html ?? "")
      : { hostPath: [], prefixElements: 0 };
    if (!structure) return false;
    const host = resolveLiveShellHost(liveEl, structure.hostPath);
    if (!host) return false;

    const childKeys = node.children ?? [];
    const childElements = new Map<string, Element>();
    const claimed = new Set<Element>();

    // Server element children inside host (skip static prefix and conflict bars).
    // Docking wraps the body while leaving the head in the section.
    const body = liveEl === section && host.querySelector(":scope > .gal-pbody");
    const allDirectElems = Array.from(host.children).flatMap(el => el === body ? Array.from(el.children) : [el]);
    const indexedMatches = indexDirectElements(allDirectElems);
    const serverElems: Element[] = [];
    for (let i = structure.prefixElements; i < allDirectElems.length; i++) {
      const candidate = allDirectElems[i]!;
      if (isClientOnlyElement(candidate)) continue;
      serverElems.push(candidate);
    }

    // Pass 1: locate all non-positional children first so positional resolution
    // cannot collide with unique-selector siblings.
    const positional: Array<{ index: number; key: string; baseSelector: string; nth: number; fullMatch: string }> = [];
    for (let i = 0; i < childKeys.length; i++) {
      const ck = childKeys[i]!;
      const childNode = prev.nodes[ck];
      if (!childNode) return false;
      const nthMatch = NTH_CHILD_PATTERN.exec(childNode.match);
      if (nthMatch) {
        positional.push({
          index: i,
          key: ck,
          baseSelector: nthMatch[1]!,
          nth: Number(nthMatch[2]),
          fullMatch: childNode.match,
        });
        continue;
      }
      let matches: Element[];
      try {
        matches = (indexedMatches(childNode.match) ?? allDirectElems.filter(el => el.matches(childNode.match))).filter(
          (el) => !isClientOnlyElement(el),
        );
      } catch {
        return false;
      }
      if (matches.length !== 1) return false;
      const found = matches[0]!;
      if (claimed.has(found)) return false;
      claimed.add(found);
      childElements.set(ck, found);
    }

    // Pass 2: locate positional (:nth-child) children.
    for (const item of positional) {
      let chosen: Element | null = null;
      // Exact server-order position first (handles both clean DOM and shifted
      // DOM when a deferred sibling was retained in prev).
      const byOrder = serverElems[item.index];
      if (byOrder && !claimed.has(byOrder)) {
        try {
          if (item.baseSelector === "" || byOrder.matches(item.baseSelector)) {
            chosen = byOrder;
          }
        } catch {
          return false;
        }
      }
      // Fallback to exact :scope > match when prefix counts differ but selector is unique.
      if (!chosen) {
        try {
          const direct = Array.from(host.querySelectorAll(`:scope > ${item.fullMatch}`)).filter(
            (el) => !isClientOnlyElement(el) && !claimed.has(el),
          );
          if (direct.length === 1) {
            chosen = direct[0]!;
          } else {
            return false;
          }
        } catch {
          return false;
        }
      }
      if (claimed.has(chosen)) return false;
      claimed.add(chosen);
      childElements.set(item.key, chosen);
    }

    shells.set(key, {
      element: liveEl,
      host: body || host,
      prefixElements: structure.prefixElements,
      childElements,
    });

    for (const ck of childKeys) {
      const childEl = childElements.get(ck);
      if (!childEl || !walk(ck, childEl)) return false;
    }
    return true;
  };

  if (!walk(prev.root, section)) return null;
  return { nodes, shells };
}

/**
 * Longest increasing subsequence on index-annotated items, returning the kept keys.
 */
function lisKeys(items: Array<{ key: string; pos: number }>): Set<string> {
  const n = items.length;
  const kept = new Set<string>();
  if (n === 0) return kept;
  const tails: number[] = [];
  const prevIdx: number[] = new Array(n).fill(-1);
  for (let i = 0; i < n; i++) {
    const val = items[i]!.pos;
    let lo = 0;
    let hi = tails.length;
    while (lo < hi) {
      const mid = (lo + hi) >>> 1;
      if (items[tails[mid]!]!.pos < val) lo = mid + 1;
      else hi = mid;
    }
    if (lo > 0) prevIdx[i] = tails[lo - 1]!;
    tails[lo] = i;
  }
  let cur = tails[tails.length - 1];
  while (cur !== undefined && cur >= 0) {
    kept.add(items[cur]!.key);
    cur = prevIdx[cur];
  }
  return kept;
}

/**
 * Compute stationary surviving keys so that every protected key stays fixed
 * (assuming protected keys' DOM positions are strictly increasing) and non-protected
 * moves are minimized via segmented LIS.
 */
export function computeStationaryKeys(
  surviving: Array<{ key: string; pos: number; locked: boolean }>,
): Set<string> {
  const stationary = new Set<string>();
  const lockedIndices: number[] = [];
  for (let i = 0; i < surviving.length; i++) {
    if (surviving[i]!.locked) {
      lockedIndices.push(i);
      stationary.add(surviving[i]!.key);
    }
  }
  if (lockedIndices.length === 0) {
    return lisKeys(surviving);
  }

  // Run LIS on free items within each bounded interval between consecutive locked items.
  const bounds: Array<{ start: number; end: number; minPos: number; maxPos: number }> = [];
  let segStart = 0;
  let minPos = -1;
  for (const li of lockedIndices) {
    const maxPos = surviving[li]!.pos;
    bounds.push({ start: segStart, end: li, minPos, maxPos });
    segStart = li + 1;
    minPos = maxPos;
  }
  bounds.push({ start: segStart, end: surviving.length, minPos, maxPos: Number.POSITIVE_INFINITY });

  for (const b of bounds) {
    const eligible: Array<{ key: string; pos: number }> = [];
    for (let i = b.start; i < b.end; i++) {
      const item = surviving[i]!;
      if (item.pos > b.minPos && item.pos < b.maxPos) {
        eligible.push({ key: item.key, pos: item.pos });
      }
    }
    for (const k of lisKeys(eligible)) {
      stationary.add(k);
    }
  }
  return stationary;
}
