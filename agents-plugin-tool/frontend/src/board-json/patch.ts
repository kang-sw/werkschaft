import {
  type NodeKind,
  type NodeProjection,
  type RenderedFragment,
  type TopicProjection,
} from "./types.ts";
import { assembleNode, assembleTopic, substituteSlots, validateTh } from "./assemble.ts";
import {
  appendHTML,
  insertBeforeHTML,
  parseSanitizedHTML,
  replaceChildrenHTML,
  replaceNodeHTML,
  type HydrateFn,
} from "./insert.ts";
import {
  CONFLICT_CLASS,
  CHOICE_SELECTOR,
  ensureConflictIndicator,
  hasDirtyFormControl,
  hasPressedChoice,
  localDraftText,
  removeConflictIndicator,
  type ConflictActions,
  type ConflictKind,
  type IsProtectedFn,
  type TranslateFn,
} from "./protect.ts";
import type { FragmentLookup } from "./state.ts";
import { sameItem } from "./projection.ts";
import { richInsertion } from "./rich.ts";
import { unchangedBranches } from "./unchanged.ts";
import type { PrepareFn } from "./insert.ts";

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
  readonly isPanelProtected?: IsProtectedFn;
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

const CLIENT_STATE_ATTRS: ReadonlySet<string> = new Set([
  "open",
  "aria-expanded",
  "aria-pressed",
  "hidden",
  "data-no",
]);
const CHOICE_NOTICE_CLASS = "wb-csr-choice-notice";

const NTH_CHILD_PATTERN = /^(.*):nth-child\((\d+)\)$/;
const HTML_NS = "http://www.w3.org/1999/xhtml";

export function isShellKind(kind: NodeKind): boolean {
  return SHELL_KINDS.has(kind);
}

function isWbChildren(node: Node | null): boolean {
  return node !== null && node.nodeType === 1 && (node as Element).localName === "wb-children";
}

function isWbFrag(node: Node | null): node is Element {
  return node !== null && node.nodeType === 1 && (node as Element).localName === "wb-frag";
}

function isSlotHost(el: Element): string | null {
  if (el.childNodes.length !== 1) return null;
  const only = el.firstChild;
  if (!isWbFrag(only)) return null;
  return only.getAttribute("data-ref");
}

function isClientOnlyElement(node: Node): boolean {
  if (node.nodeType !== 1) return false;
  const el = node as Element;
  const cl = el.classList;
  return (
    cl.contains(CONFLICT_CLASS) ||
    cl.contains(CHOICE_NOTICE_CLASS) ||
    cl.contains("bpc-pending-pill") ||
    cl.contains("sheet-width") ||
    cl.contains("doc-frame-next")
  );
}

function splitClasses(raw: string | null): string[] {
  if (!raw) return [];
  return raw.trim().split(/\s+/).filter(Boolean);
}

function restoreDraftFreeChoiceState(liveEl: Element, canonicalEl: Element): number {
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

function hasOwn(obj: Record<string, unknown>, key: string): boolean {
  return Object.prototype.hasOwnProperty.call(obj, key);
}

interface ShellStructure {
  readonly root: Element;
  readonly hostPath: number[];
  readonly host: Element;
  readonly markerIndex: number;
  readonly prefixElements: number;
}

function inspectShellFragment(doc: Document, html: string): ShellStructure | null {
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

interface LocatedShell {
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
function locatePrevTree(
  section: Element,
  prev: TopicProjection,
  dict: FragmentLookup,
  unchanged: ReadonlySet<string>,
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

    const frag = dict.get(node.ref);
    if (!frag) return false;
    const structure = inspectShellFragment(doc, frag.html ?? "");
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
function computeStationaryKeys(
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

/** Only a permutation can use connected placement. Preserve all board-owned
 * non-topic slots, including deferred templates and fetched closed pages.
 * Cards and toolbar are reintroduced by the card framework's weave pass. */
export function boardOrderSlots(
  board: Element,
  order: readonly string[],
  docked: readonly Element[],
  toolbar: Element | null,
): Node[] | null {
  if (!board.moveBefore || !board.isConnected) return null;
  const slots: Node[] = [];
  const topics = new Map<string, Element>();
  const positions: number[] = [];
  const wanted = new Set(order);
  for (const node of board.childNodes) {
    if (node === toolbar) continue;
    if (node.nodeType === 1) {
      const el = node as Element;
      if (el.hasAttribute("data-card")) continue;
      // Quick Look moves the live section to the preview stage and leaves an
      // inert placeholder in its slot. Ordering follows that slot identity.
      const placeholder = el.hasAttribute("data-overview-placeholder") &&
        el.hasAttribute("data-overview-target-topic");
      if (el.matches("section.topic[data-topic]") || placeholder) {
        const key = el.getAttribute("data-topic") ?? el.getAttribute("data-overview-target-topic");
        if (key === null || !wanted.has(key) || topics.has(key)) return null;
        topics.set(key, el);
        positions.push(slots.length);
      }
    }
    slots.push(node);
  }
  const pins = new Set<string>();
  for (const el of docked) {
    const key = el.getAttribute("data-topic");
    if (key === null || !wanted.has(key) || !el.matches("section.topic")) continue;
    if (!el.isConnected || topics.has(key) || pins.has(key)) return null;
    pins.add(key);
  }
  if (wanted.size !== order.length || topics.size + pins.size !== order.length) return null;
  let index = 0;
  for (const key of order) {
    const el = topics.get(key);
    if (el) slots[positions[index++]!] = el;
  }
  return slots;
}

/** Project only the live part of a collapsed section. Every cached body
 * branch must still be byte-identical, including ordered slot references. */
export function virtualTopicHeader(
  section: Element, prev: TopicProjection, next: TopicProjection, dict: FragmentLookup,
): Element | null {
  if (prev.th !== section.getAttribute("data-th") || prev.name !== next.name ||
      prev.root !== next.root || prev.closed !== next.closed) return null;
  const root = next.nodes[next.root], before = prev.nodes[prev.root];
  if (!root || !before || root.kind !== "topic" || root.match !== before.match ||
      JSON.stringify(root.children) !== JSON.stringify(before.children)) return null;
  const same = unchangedBranches(prev, next);
  const heads = root.children?.filter(key => next.nodes[key]?.kind === "head") ?? [];
  if (heads.length !== 1 || prev.nodes[heads[0]!]?.kind !== "head" ||
      root.children?.some(key => key !== heads[0] && !same.has(key))) return null;
  const nodes = { ...next.nodes, [next.root]: { ...root, children: heads } };
  const draft = parseSanitizedHTML(section.ownerDocument, assembleTopic({ ...next, nodes }, dict));
  const inc = draft.firstElementChild;
  return inc && !inc.nextElementSibling && inc.matches("section.topic") &&
    inc.getAttribute("data-topic") === next.name && inc.children.length === 1 &&
    inc.firstElementChild?.matches(".tophead") ? inc : null;
}

interface PanelVersion {
  panel: string;
  from: string;
  to: string;
}

/** Match actual entry nodes to the previous pN alias. A metadata-only
 * projection never needs a second pass over the previous history. */
export function panelVersions(prev: TopicProjection, next: TopicProjection): PanelVersion[] {
  const versions: PanelVersion[] = [];
  for (const [key, node] of Object.entries(next.nodes)) {
    if (node.kind !== "entry" || prev.nodes[key]) continue;
    const entry = next.entries[key];
    if (!entry?.panel || entry.historical) continue;
    const panel = entry.panel;
    const from = prev.entries[panel]?.node ?? prev.entries_order.find(id =>
      prev.entries[id]?.panel === panel && !prev.entries[id]?.historical);
    if (from && from !== key) versions.push({ panel, from, to: key });
  }
  return versions;
}

function currentPanel(entry: Element | null, key: string, panel: string): Element | null {
  if (!entry || entry.id !== key || entry.getAttribute("data-panel") !== panel ||
      entry.getAttribute("data-entry") !== key) return null;
  const shells = entry.querySelectorAll(":scope > .entry-panel");
  return shells.length === 1 && shells[0]!.id === panel ? shells[0]! : null;
}

// Both versions are connected during prepare, before hydration and retirement.
// Keep the sheet object, focused controls and mounted browsing contexts while
// the new article supplies its entry identity, links, recap and document.
function transferPanel(old: Element, fresh: Element, options: PatchTopicOptions): void {
  const parent = fresh.parentElement!;
  const max = old.hasAttribute("data-max");
  if (max) parent.style.height = old.parentElement!.style.height;
  const controls = [".d-min", ".d-max", ".ppin", ".sheet-width"];
  const incoming = fresh.querySelector(":scope > summary, :scope > .entry-panel-tools");
  const summary = old.querySelector(":scope > summary, :scope > .entry-panel-tools");
  if (summary && incoming) {
    for (const selector of controls) {
      const retained = summary.querySelector(selector);
      if (!retained) continue;
      const target = incoming.querySelector(selector);
      const before = target ?? incoming.querySelector(selector === ".ppin" ? ".d-max" : ".d-min");
      if (before) {
        incoming.moveBefore(retained, before);
        target?.remove();
      }
    }
  }
  // A paired reply owns its own document, independent of the panel body.
  const frames = fresh.querySelectorAll(":scope > .entry-body .doc-frame");
  const current = old.querySelectorAll(":scope > .entry-body .doc-frame:not(.doc-frame-next)");
  if (current.length === 1 && frames.length === 1) options.replacePanelFrame?.(current[0]!, frames[0]!);
  if (old.tagName !== fresh.tagName) {
    if (max) fresh.setAttribute("data-max", "");
    return;
  }
  const kept = new Set(["open", "data-open", "data-max", "data-has-sheet-width", "style"]);
  morphAttributes3Way(old, old.cloneNode(false) as Element, fresh, kept);
  parent.moveBefore(old, fresh);
  for (const child of Array.from(old.childNodes)) child.remove();
  for (const child of Array.from(fresh.childNodes)) old.moveBefore(child, null);
  fresh.remove();
  if (old.tagName !== "DETAILS") {
    const open = old.hasAttribute("data-open");
    old.querySelector(".entry-panel-head")?.setAttribute("aria-expanded", String(open));
    old.querySelector(".entry-body")?.toggleAttribute("hidden", !open);
  }
}

function morphAttributes3Way(
  liveEl: Element,
  oldEl: Element,
  newEl: Element,
  skipAttrs?: ReadonlySet<string>,
): number {
  let mutations = 0;
  const names = new Set<string>();
  for (let i = 0; i < oldEl.attributes.length; i++) {
    names.add(oldEl.attributes[i]!.name);
  }
  for (let i = 0; i < newEl.attributes.length; i++) {
    names.add(newEl.attributes[i]!.name);
  }

  for (const name of names) {
    if (skipAttrs?.has(name)) continue;
    const oldVal = oldEl.getAttribute(name);
    const newVal = newEl.getAttribute(name);
    if (oldVal === newVal) continue;

    if (name === "class") {
      const oldSet = new Set(splitClasses(oldVal));
      const newSet = new Set(splitClasses(newVal));
      for (const tok of oldSet) {
        if (!newSet.has(tok) && liveEl.classList.contains(tok)) {
          liveEl.classList.remove(tok);
          mutations++;
        }
      }
      for (const tok of newSet) {
        if (!oldSet.has(tok) && !liveEl.classList.contains(tok)) {
          liveEl.classList.add(tok);
          mutations++;
        }
      }
      continue;
    }

    const liveVal = liveEl.getAttribute(name);
    if (CLIENT_STATE_ATTRS.has(name) && liveVal !== oldVal) {
      // Client toggled this interactive state attribute; preserve live value.
      continue;
    }

    if (name === "checked" && liveEl.tagName === "INPUT") {
      const inp = liveEl as HTMLInputElement;
      if (inp.checked !== inp.defaultChecked) continue;
      if (newVal === null) {
        inp.removeAttribute("checked");
        inp.defaultChecked = false;
        inp.checked = false;
      } else {
        inp.setAttribute("checked", newVal);
        inp.defaultChecked = true;
        inp.checked = true;
      }
      mutations++;
      continue;
    }

    if (name === "value" && liveEl.tagName === "INPUT") {
      const inp = liveEl as HTMLInputElement;
      if (inp.value !== inp.defaultValue) continue;
      if (newVal === null) {
        inp.removeAttribute("value");
        inp.defaultValue = "";
        inp.value = "";
      } else {
        inp.setAttribute("value", newVal);
        inp.defaultValue = newVal;
        inp.value = newVal;
      }
      mutations++;
      continue;
    }

    if (newVal === null) {
      if (liveEl.hasAttribute(name)) {
        liveEl.removeAttribute(name);
        mutations++;
      }
    } else if (liveVal !== newVal) {
      liveEl.setAttribute(name, newVal);
      mutations++;
    }
  }
  return mutations;
}

function childIdentityKey(node: Node, ordinalBySig: Map<string, number>): string {
  if (node.nodeType === 3) {
    const idx = ordinalBySig.get("#text") ?? 0;
    ordinalBySig.set("#text", idx + 1);
    return `#text:${idx}`;
  }
  if (node.nodeType === 8) {
    const idx = ordinalBySig.get("#comment") ?? 0;
    ordinalBySig.set("#comment", idx + 1);
    return `#comment:${idx}`;
  }
  if (node.nodeType !== 1) {
    const sig = `#node${node.nodeType}`;
    const idx = ordinalBySig.get(sig) ?? 0;
    ordinalBySig.set(sig, idx + 1);
    return `${sig}:${idx}`;
  }
  const el = node as Element;
  const tag = el.tagName;
  const id = el.getAttribute("id");
  if (id) return `id:${tag}:${id}`;

  const keyedAttrs = [
    "data-opt",
    "data-v",
    "data-tbar-ask",
    "data-bpc-key",
    "data-key",
    "data-target",
    "data-ticket",
    "data-row",
    "data-load",
    "data-hold-action",
  ];
  for (const attr of keyedAttrs) {
    const val = el.getAttribute(attr);
    if (val !== null && val !== "") {
      return `attr:${tag}:${attr}=${val}`;
    }
  }

  // Distinguish common structural siblings by tag + sorted stable classes.
  const classes = splitClasses(el.getAttribute("class")).slice(0, 3).join(".");
  const sig = `el:${tag}.${classes}`;
  const idx = ordinalBySig.get(sig) ?? 0;
  ordinalBySig.set(sig, idx + 1);
  return `${sig}:${idx}`;
}

interface MorphContext {
  readonly dict: FragmentLookup;
  readonly insertionDict: FragmentLookup;
  readonly prepare: PrepareFn;
  readonly hydrate?: HydrateFn;
  readonly isProtected: IsProtectedFn;
  readonly replaceSlot?: ReplaceSlotFn;
  readonly inserted: Element[];
  mutations: number;
}

function applySlotReplacement(
  ctx: MorphContext,
  host: Element,
  newRef: string,
  oldRef: string | undefined,
): void {
  const newFrag = ctx.dict.get(newRef);
  if (!newFrag) return;
  const oldFrag = oldRef ? ctx.dict.get(oldRef) : undefined;
  let usedDefault = false;
  const defaultReplace = (): Element[] => {
    usedDefault = true;
    const roots = replaceChildrenHTML(host, newFrag.html ?? "", ctx.hydrate);
    ctx.inserted.push(...roots);
    ctx.mutations++;
    return roots;
  };
  if (ctx.replaceSlot) {
    const custom = ctx.replaceSlot(host, newFrag, oldFrag, defaultReplace);
    if (!usedDefault) {
      if (Array.isArray(custom)) {
        ctx.inserted.push(...custom);
      }
      ctx.mutations++;
    }
  } else {
    defaultReplace();
  }
}

function serializedNodeWithSlots(node: Node, dict: FragmentLookup): string {
  if (node.nodeType === 1) {
    return substituteSlots((node as Element).outerHTML, undefined, dict);
  }
  return node.nodeValue ?? "";
}

type MorphOutcome = "ok" | "diverged" | "deferred";

function morphChildList3Way(
  ctx: MorphContext,
  liveParent: Element,
  liveChildren: Node[],
  oldChildren: Node[],
  newChildren: Node[],
  endAnchor: Node | null,
): MorphOutcome {
  // Align liveChildren (excluding client-only elements) 1:1 with oldChildren.
  const liveServerNodes: Node[] = [];
  for (const n of liveChildren) {
    if (isClientOnlyElement(n)) continue;
    liveServerNodes.push(n);
  }
  if (liveServerNodes.length !== oldChildren.length) {
    return "diverged";
  }
  for (let i = 0; i < oldChildren.length; i++) {
    const lv = liveServerNodes[i]!;
    const ov = oldChildren[i]!;
    if (lv.nodeType !== ov.nodeType) return "diverged";
    if (lv.nodeType === 1 && (lv as Element).tagName !== (ov as Element).tagName) {
      return "diverged";
    }
  }

  const oldSigCounts = new Map<string, number>();
  const oldKeys: string[] = [];
  const oldByKey = new Map<string, { oldNode: Node; liveNode: Node; index: number }>();
  for (let i = 0; i < oldChildren.length; i++) {
    const k = childIdentityKey(oldChildren[i]!, oldSigCounts);
    oldKeys.push(k);
    oldByKey.set(k, { oldNode: oldChildren[i]!, liveNode: liveServerNodes[i]!, index: i });
  }

  const newSigCounts = new Map<string, number>();
  const newEntries: Array<{ key: string; newNode: Node }> = [];
  const newKeySet = new Set<string>();
  for (let i = 0; i < newChildren.length; i++) {
    const k = childIdentityKey(newChildren[i]!, newSigCounts);
    newEntries.push({ key: k, newNode: newChildren[i]! });
    newKeySet.add(k);
  }

  // First remove old nodes no longer in newChildren (unless protected).
  let hadDeferred = false;
  for (const ok of oldKeys) {
    if (newKeySet.has(ok)) continue;
    const entry = oldByKey.get(ok)!;
    if (entry.liveNode.nodeType === 1 && ctx.isProtected(entry.liveNode as Element)) {
      hadDeferred = true;
      continue;
    }
    entry.liveNode.parentNode?.removeChild(entry.liveNode);
    ctx.mutations++;
  }

  // Reconcile surviving and new children in reverse order using anchor.
  let anchor: Node | null = endAnchor;
  for (let i = newEntries.length - 1; i >= 0; i--) {
    const { key, newNode } = newEntries[i]!;
    const matched = oldByKey.get(key);
    if (!matched) {
      if (newNode.nodeType === 1) {
        const html = serializedNodeWithSlots(newNode, ctx.insertionDict);
        const roots = insertBeforeHTML(liveParent, anchor, html, ctx.hydrate, ctx.prepare);
        ctx.inserted.push(...roots);
        ctx.mutations++;
        if (roots[0]) anchor = roots[0];
      } else if (newNode.nodeType === 3) {
        const textNode = liveParent.ownerDocument.createTextNode(newNode.nodeValue ?? "");
        liveParent.insertBefore(textNode, anchor);
        ctx.mutations++;
        anchor = textNode;
      }
      continue;
    }

    const { oldNode, liveNode } = matched;
    if (liveNode.nodeType === 3 && oldNode.nodeType === 3 && newNode.nodeType === 3) {
      if (oldNode.nodeValue !== newNode.nodeValue && liveNode.nodeValue !== newNode.nodeValue) {
        liveNode.nodeValue = newNode.nodeValue;
        ctx.mutations++;
      }
      if (liveNode.nextSibling !== anchor) {
        liveParent.insertBefore(liveNode, anchor);
        ctx.mutations++;
      }
      anchor = liveNode;
      continue;
    }

    if (liveNode.nodeType === 1 && oldNode.nodeType === 1 && newNode.nodeType === 1) {
      const liveEl = liveNode as Element;
      const oldEl = oldNode as Element;
      const newEl = newNode as Element;
      const outcome = morphElement3Way(ctx, liveEl, oldEl, newEl);
      if (outcome === "deferred") {
        hadDeferred = true;
        anchor = liveEl;
        continue;
      }
      if (outcome === "diverged") {
        if (ctx.isProtected(liveEl)) {
          hadDeferred = true;
          anchor = liveEl;
          continue;
        }
        const html = serializedNodeWithSlots(newEl, ctx.insertionDict);
        const roots = replaceNodeHTML(liveEl, html, ctx.hydrate, ctx.prepare);
        ctx.inserted.push(...roots);
        ctx.mutations++;
        if (roots[0]) {
          if (roots[0].nextSibling !== anchor) {
            liveParent.insertBefore(roots[0], anchor);
          }
          anchor = roots[0];
        }
        continue;
      }
      if (liveEl.nextSibling !== anchor) {
        if (!ctx.isProtected(liveEl)) {
          liveParent.insertBefore(liveEl, anchor);
          ctx.mutations++;
        } else {
          hadDeferred = true;
        }
      }
      anchor = liveEl;
    }
  }

  return hadDeferred ? "deferred" : "ok";
}

function morphElement3Way(
  ctx: MorphContext,
  liveEl: Element,
  oldEl: Element,
  newEl: Element,
  skipAttrs?: ReadonlySet<string>,
): MorphOutcome {
  if (liveEl.tagName !== oldEl.tagName || oldEl.tagName !== newEl.tagName) {
    return "diverged";
  }

  // Non-HTML namespaces (e.g. inline SVG icons): if markup changed, let parent replace cleanly.
  if (liveEl.namespaceURI && liveEl.namespaceURI !== HTML_NS) {
    return oldEl.outerHTML === newEl.outerHTML ? "ok" : "diverged";
  }

  // <template> elements store payload in .content rather than childNodes.
  if (liveEl.tagName === "TEMPLATE") {
    return oldEl.outerHTML === newEl.outerHTML ? "ok" : "diverged";
  }

  ctx.mutations += morphAttributes3Way(liveEl, oldEl, newEl, skipAttrs);

  const oldSlotRef = isSlotHost(oldEl);
  const newSlotRef = isSlotHost(newEl);

  if (oldSlotRef !== null && newSlotRef !== null) {
    if (oldSlotRef !== newSlotRef) {
      applySlotReplacement(ctx, liveEl, newSlotRef, oldSlotRef);
    }
    return "ok";
  }
  if (oldSlotRef === null && newSlotRef !== null) {
    applySlotReplacement(ctx, liveEl, newSlotRef, undefined);
    return "ok";
  }
  if (oldSlotRef !== null && newSlotRef === null) {
    if (newEl.childNodes.length === 0) {
      if (liveEl.childNodes.length > 0) {
        liveEl.replaceChildren();
        ctx.mutations++;
      }
      return "ok";
    }
    const html = Array.from(newEl.childNodes)
      .map((c) => serializedNodeWithSlots(c, ctx.dict))
      .join("");
    const roots = replaceChildrenHTML(liveEl, html, ctx.hydrate);
    ctx.inserted.push(...roots);
    ctx.mutations++;
    return "ok";
  }

  // Empty-in-old and empty-in-new hosts (such as .bpc-pill-slot) keep client-inserted children.
  if (oldEl.childNodes.length === 0 && newEl.childNodes.length === 0) {
    return "ok";
  }

  // Textarea value preservation: server does not change textarea body unless old !== new.
  if (liveEl.tagName === "TEXTAREA") {
    const ta = liveEl as HTMLTextAreaElement;
    const oldText = oldEl.textContent ?? "";
    const newText = newEl.textContent ?? "";
    if (oldText !== newText && ta.value === ta.defaultValue) {
      ta.defaultValue = newText;
      ta.value = newText;
      ctx.mutations++;
    }
    return "ok";
  }

  return morphChildList3Way(
    ctx,
    liveEl,
    Array.from(liveEl.childNodes),
    Array.from(oldEl.childNodes),
    Array.from(newEl.childNodes),
    null,
  );
}

function morphShellStaticParts(
  ctx: MorphContext,
  liveRoot: Element,
  oldStructure: ShellStructure,
  newStructure: ShellStructure,
  firstChildBoundary: Node | null,
  skipRootAttrs?: ReadonlySet<string>,
): boolean {
  if (oldStructure.root.tagName !== newStructure.root.tagName) return false;
  if (oldStructure.hostPath.length !== newStructure.hostPath.length) return false;
  for (let i = 0; i < oldStructure.hostPath.length; i++) {
    if (oldStructure.hostPath[i] !== newStructure.hostPath[i]) return false;
  }

  // Morph attributes along root -> host path.
  let liveCur: Element = liveRoot;
  let oldCur: Element = oldStructure.root;
  let newCur: Element = newStructure.root;
  ctx.mutations += morphAttributes3Way(liveCur, oldCur, newCur, skipRootAttrs);
  for (const idx of oldStructure.hostPath) {
    const nl = liveCur.children[idx];
    const no = oldCur.children[idx];
    const nn = newCur.children[idx];
    if (!nl || !no || !nn) return false;
    liveCur = nl;
    oldCur = no;
    newCur = nn;
    ctx.mutations += morphAttributes3Way(liveCur, oldCur, newCur);
  }

  // Morph static prefix childNodes before <wb-children>.
  const oldPrefix = Array.from(oldStructure.host.childNodes).slice(0, oldStructure.markerIndex);
  const newPrefix = Array.from(newStructure.host.childNodes).slice(0, newStructure.markerIndex);
  if (oldPrefix.length === 0 && newPrefix.length === 0) return true;

  const livePrefix: Node[] = [];
  for (let n = liveCur.firstChild; n && n !== firstChildBoundary; n = n.nextSibling) {
    livePrefix.push(n);
  }

  const outcome = morphChildList3Way(ctx, liveCur, livePrefix, oldPrefix, newPrefix, firstChildBoundary);
  return outcome !== "diverged";
}

function classifyItemConflict(key: string, prev: TopicProjection, next: TopicProjection): ConflictKind | null {
  const prevItem = hasOwn(prev.items as Record<string, unknown>, key) ? prev.items[key] : undefined;
  if (!prevItem) return null;
  const nextItem = hasOwn(next.items as Record<string, unknown>, key) ? next.items[key] : undefined;
  if (nextItem) {
    const stillActive =
      nextItem.status === "open" || (nextItem.class === "check" && nextItem.status === "assumed" && prevItem.status === "assumed");
    if (stillActive) return "changed";
    return "settled";
  }
  const settled = next.settled_items.some((item) => item.id === key);
  return settled ? "settled" : "deleted";
}

// A conflict outlives blur, clearing the field, and even a remote revert.
// Only scalar keys follow the synthetic projection through retries.
const unresolved = new WeakMap<TopicProjection, Set<string>>();

function skippableBranches(
  prev: TopicProjection,
  next: TopicProjection,
  pending: ReadonlySet<string>,
  parents: ReadonlyMap<string, string>,
): ReadonlySet<string> {
  const same = unchangedBranches(prev, next);
  const revisit = new Set(pending);
  for (const key of Object.keys(prev.items)) {
    if (!sameItem(prev.items[key], next.items[key])) revisit.add(key);
  }
  if (!revisit.size) return same;
  // Only descend through unchanged shells on the path to a held item.
  for (const key of revisit) {
    const parent = parents.get(key);
    if (parent) revisit.add(parent);
  }
  const result = new Set(same);
  for (const key of revisit) result.delete(key);
  return result;
}

// The ordered slot list can change independently of its containing markup.
// Align the detached comparison tree, leaving live hosts to replaceSlot.
function bindSlots(root: Element, node: NodeProjection): boolean {
  if (!node.slots?.length) return false;
  let changed = false;
  const markers = root.querySelectorAll("wb-frag");
  for (let i = 0; i < markers.length; i++) {
    const ref = node.slots[i];
    if (ref !== undefined && ref !== markers[i]!.getAttribute("data-ref")) {
      markers[i]!.setAttribute("data-ref", ref);
      changed = true;
    }
  }
  return changed;
}

function cloneNodeSubtreeInto(
  src: TopicProjection,
  dstNodes: Record<string, NodeProjection>,
  key: string,
  keptChildrenFilter?: ReadonlyMap<string, string[]>,
): void {
  const node = src.nodes[key];
  if (!node) return;
  const childrenOverride = keptChildrenFilter?.get(key);
  const children = childrenOverride !== undefined ? childrenOverride : node.children ? node.children.slice() : undefined;
  dstNodes[key] = {
    kind: node.kind,
    ref: node.ref,
    match: node.match,
    ...(children !== undefined ? { children } : {}),
    ...(node.slots !== undefined ? { slots: node.slots.slice() } : {}),
  };
  if (children) {
    for (const ck of children) {
      cloneNodeSubtreeInto(src, dstNodes, ck, keptChildrenFilter);
    }
  }
}

/**
 * Patch a single live topic <section> in place from its applied projection `prev`
 * to target projection `next`.
 *
 * Performs zero layout reads. Returns `fallback` with zero mutations if any
 * expected prev node cannot be located unambiguously.
 */
export function patchTopicDOM(
  section: Element,
  prev: TopicProjection,
  next: TopicProjection,
  dict: FragmentLookup,
  options: PatchTopicOptions,
): PatchTopicInternalResult {
  const doc = section.ownerDocument;
  const rootPrev = prev.nodes[prev.root];
  const rootNext = next.nodes[next.root];
  if (
    prev.root !== next.root ||
    !rootPrev ||
    !rootNext ||
    !isShellKind(rootPrev.kind) ||
    rootPrev.kind !== rootNext.kind
  ) {
    return { status: "fallback", deferred: [], conflicts: [], inserted: [], mutations: 0, appliedProjection: null };
  }

  // Phase 1: Pure read-only pre-flight locate pass.
  const parents = new Map<string, string>();
  for (const [key, node] of Object.entries(prev.nodes)) {
    for (const child of node.children ?? []) parents.set(child, key);
  }
  const pending = unresolved.get(prev) ?? new Set<string>();
  const unchanged = skippableBranches(prev, next, pending, parents);
  const located = locatePrevTree(section, prev, dict, unchanged);
  if (!located) {
    return { status: "fallback", deferred: [], conflicts: [], inserted: [], mutations: 0, appliedProjection: null };
  }

  const isForced = (key: string): boolean => Boolean(options.forceKeys?.has(key));
  const protectedKeys = new Set<string>();
  const retiring = new Set<string>();
  const transfers = new Map<string, Element>();
  const checkProtected = (key: string, el: Element): boolean =>
    !isForced(key) && !retiring.has(key) && (protectedKeys.has(key) || options.isProtected(el));

  // Group identities can change when their first item disappears. Keep a
  // protected child in its old group and omit it from the new parent until
  // release, otherwise an insertion would duplicate the same live item.
  const heldInsertions = new Set<string>();
  const heldVersions: PanelVersion[] = [];
  for (const version of panelVersions(prev, next)) {
    const { from, to, panel } = version;
    const live = located.nodes.get(from);
    const shell = live && currentPanel(live, from, panel);
    const node = next.nodes[to];
    const incoming = node && parseSanitizedHTML(doc, dict.get(node.ref)?.html ?? "").firstElementChild;
    if (!/^e[1-9]\d*$/.test(to) || !next.entries_order.includes(to) ||
        !live || !shell || !shell.isConnected || !shell.moveBefore || !incoming ||
        incoming.nextElementSibling || !currentPanel(incoming, to, panel) ||
        transfers.has(to) || retiring.has(from) || protectedKeys.has(from) ||
        (next.nodes[from] && !next.entries[from]?.historical)) {
      return { status: "fallback", deferred: [], conflicts: [], inserted: [], mutations: 0, appliedProjection: null };
    }
    if ((options.isPanelProtected ?? options.isProtected)(live) || options.draftOwner?.text(live) != null) {
      protectedKeys.add(from);
      heldInsertions.add(to);
      heldVersions.push(version);
    } else {
      retiring.add(from);
      transfers.set(to, shell);
    }
  }
  if (heldVersions.length) {
    // Keep the previous eN and pN facts through repeated arrivals. A new row
    // containing only the held version must not appear as an empty timeline row.
    const entries = { ...next.entries }, order = next.entries_order.slice();
    for (const { from, to, panel } of heldVersions) {
      delete entries[to];
      entries[from] = prev.entries[from]!;
      if (prev.entries[panel]) entries[panel] = prev.entries[panel];
      else delete entries[panel];
      order.splice(order.indexOf(to), 1);
      if (!order.includes(from)) order.splice(prev.entries_order.indexOf(from), 0, from);
    }
    for (const [key, node] of Object.entries(next.nodes)) {
      if (node.kind === "row" && !prev.nodes[key] && node.children?.length &&
          node.children.every(child => heldInsertions.has(child))) heldInsertions.add(key);
    }
    next = { ...next, entries, entries_order: order };
  }
  for (const key of Object.keys(prev.items)) {
    const el = located.nodes.get(key);
    if (!el || isForced(key)) continue;
    if (pending.has(key) || options.draftOwner?.text(el) != null) {
      let owner: string | undefined = key;
      while (owner && !protectedKeys.has(owner)) {
        protectedKeys.add(owner);
        owner = parents.get(owner);
      }
    }
    // Settlement transfers item-N from the card to a child of ask:N.
    // Keep the open question as displayed, or omit a newly arriving one
    // even when its whole row is assembled in a single insertion.
    if (!next.nodes[key] && key.startsWith("item-") && el.id === key) {
      const question = "ask:" + key.slice("item-".length);
      if (next.nodes[question]?.kind === "ask" && checkProtected(key, el)) {
        protectedKeys.add(key);
        if (prev.nodes[question]) protectedKeys.add(question);
        else heldInsertions.add(question);
      }
    }
  }
  for (const [key, node] of Object.entries(next.nodes)) {
    for (const child of node.children ?? []) {
      if (parents.get(child) === key) continue;
      const el = located.nodes.get(child);
      if (el && checkProtected(child, el)) heldInsertions.add(child);
    }
  }
  if (heldInsertions.size) {
    const nodes = { ...next.nodes };
    for (const key of heldInsertions) {
      if (!prev.nodes[key]) delete nodes[key];
    }
    for (const [key, node] of Object.entries(nodes)) {
      if (node.children?.some(child => heldInsertions.has(child))) {
        nodes[key] = { ...node, children: node.children.filter(child => !heldInsertions.has(child)) };
      }
    }
    next = { ...next, nodes };
  }

  // Phase 2: Execute minimal in-place mutations.
  const dropped: Element[] = [];
  // A historical version may carry the exact same slot ref. Its new body
  // must never take the current sheet's connected document from the pool.
  for (const key of retiring) located.nodes.delete(key);
  const rich = richInsertion(prev, located.nodes, dict, dropped);
  const ctx: MorphContext = {
    dict,
    insertionDict: rich.dict,
    prepare(roots, replacing) {
      rich.prepare(roots, replacing);
      // A structural replacement (e.g. pairing a reply) can also change
      // the body bytes. Same-entry documents still use the connected swap.
      if (options.replacePanelFrame && replacing?.nodeType === 1 && roots.length === 1 &&
          typeof roots[0]!.moveBefore === "function") {
        const prior = (replacing as Element).querySelectorAll(".entry-body .doc-frame[data-entry]:not(.doc-frame-next)");
        if (prior.length === 1) {
          const frames = roots[0]!.querySelectorAll(".entry-body div.doc-frame[data-entry]");
          if (frames.length === 1 && prior[0]!.getAttribute("data-doc-key") === frames[0]!.getAttribute("data-doc-key")) {
            options.replacePanelFrame(prior[0]!, frames[0]!);
          }
        }
      }
      if (!transfers.size) return;
      for (const root of roots) {
        for (const [key, old] of transfers) {
          const entry = root.id === key ? root : root.querySelector(`[data-entry="${key}"]`);
          const fresh = currentPanel(entry, key, old.id);
          if (!fresh) continue;
          transferPanel(old, fresh, options);
          transfers.delete(key);
        }
      }
    },
    hydrate: options.hydrate,
    isProtected: options.isProtected,
    replaceSlot: options.replaceSlot,
    inserted: [],
    mutations: 0,
  };

  const deferredSet = new Set(heldVersions.map(version => version.from));
  const conflicts: ConflictInfo[] = [];

  const draftFreeChoice = (el: Element): boolean =>
    hasPressedChoice(el) && !hasDirtyFormControl(el) && options.draftOwner?.text(el) == null;
  const isDraftFreeChoiceItem = (key: string, el: Element): boolean =>
    hasOwn(prev.items as Record<string, unknown>, key) && draftFreeChoice(el);
  const notifyChoiceReset = (el: Element, wasDraftFreeChoice: boolean): void => {
    if (wasDraftFreeChoice && !hasPressedChoice(el)) options.onChoiceReset?.(el);
  };

  // Track which nodes stay from prev (so we can construct an exact synthetic
  // applied projection when any part of the topic is deferred).
  const appliedNodes: Record<string, NodeProjection> = {};
  for (const k of Object.keys(next.nodes)) {
    const n = next.nodes[k]!;
    appliedNodes[k] = {
      kind: n.kind,
      ref: n.ref,
      match: n.match,
      ...(n.children !== undefined ? { children: n.children.slice() } : {}),
      ...(n.slots !== undefined ? { slots: n.slots.slice() } : {}),
    };
  }
  const appliedItems: Record<string, TopicProjection["items"][string]> = { ...next.items };

  const keepLeaf = (key: string, el: Element): void => {
    deferredSet.add(key);
    appliedNodes[key] = prev.nodes[key]!;
    if (!hasOwn(prev.items as Record<string, unknown>, key)) return;
    appliedItems[key] = prev.items[key]!;
    if (!pending.has(key) && localDraftText(el) === null && options.draftOwner?.text(el) == null) return;
    if (draftFreeChoice(el)) return;
    const kind = classifyItemConflict(key, prev, next);
    if (!kind || (kind === "changed" && unchanged.has(key) && !pending.has(key))) return;
    if (ensureConflictIndicator(el, key, kind, options.wsT, options)) ctx.mutations++;
    conflicts.push({ key, kind, element: el });
  };

  /**
   * Handle a dropped subtree from `prev` (a key present in `prev` but absent in `next`).
   * Returns true if the node (or a protected descendant) was kept in place.
   */
  const handleDroppedSubtree = (key: string, liveEl: Element): boolean => {
    const prevNode = prev.nodes[key];
    if (!prevNode) {
      dropped.push(liveEl);
      ctx.mutations++;
      return false;
    }

    if (!isShellKind(prevNode.kind)) {
      if (!checkProtected(key, liveEl)) {
        removeConflictIndicator(liveEl);
        dropped.push(liveEl);
        ctx.mutations++;
        return false;
      }
      keepLeaf(key, liveEl);
      return true;
    }

    // Dropped shell (e.g. `asks` or `group` when the last open item is settled):
    // prune non-protected children and keep the shell only if at least one child stays.
    const loc = located.shells.get(key);
    const prevChildren = prevNode.children ?? [];
    if (!loc && heldInsertions.has(key)) {
      // An unchanged shell was deliberately skipped during lookup.
      deferredSet.add(key);
      cloneNodeSubtreeInto(prev, appliedNodes, key);
      return true;
    }
    const keptChildren: string[] = [];
    if (loc) {
      for (const ck of prevChildren) {
        const childEl = loc.childElements.get(ck);
        if (!childEl) continue;
        if (handleDroppedSubtree(ck, childEl)) {
          keptChildren.push(ck);
        }
      }
    }
    // Forced descendants still exist until rich insertion has finished. Their
    // dirty controls must not keep an otherwise empty retired shell alive.
    const forcedBelow = options.forceKeys && Array.from(options.forceKeys).some(k => {
      const forced = located.nodes.get(k);
      return forced && liveEl.contains(forced);
    });
    const transferred = prevChildren.some(child => retiring.has(child));
    if (keptChildren.length === 0 && (forcedBelow || transferred || !checkProtected(key, liveEl))) {
      dropped.push(liveEl);
      ctx.mutations++;
      return false;
    }
    deferredSet.add(key);
    appliedNodes[key] = {
      kind: prevNode.kind,
      ref: prevNode.ref,
      match: prevNode.match,
      children: keptChildren,
      ...(prevNode.slots !== undefined ? { slots: prevNode.slots.slice() } : {}),
    };
    return true;
  };

  const patchShellNode = (key: string, liveEl: Element, isRoot: boolean): boolean => {
    if (unchanged.has(key)) return true;
    const prevNode = prev.nodes[key]!;
    const nextNode = next.nodes[key]!;
    const loc = located.shells.get(key);
    if (!loc) return false;

    const prevKeys = prevNode.children ?? [];
    const nextKeys = nextNode.children ?? [];
    const prevKeySet = new Set(prevKeys);
    const nextKeySet = new Set(nextKeys);

    // Find first existing keyed server child boundary for static prefix morphing.
    let firstChildBoundary: Node | null = null;
    for (let i = 0; i < prevKeys.length; i++) {
      const el = loc.childElements.get(prevKeys[i]!);
      if (el && el.parentNode === loc.host) {
        firstChildBoundary = el;
        break;
      }
    }

    // Morph shell's own attributes and static prefix if its ref changed.
    if (prevNode.ref !== nextNode.ref) {
      const oldFrag = dict.get(prevNode.ref);
      const newFrag = dict.get(nextNode.ref);
      if (!oldFrag || !newFrag) return false;
      const oldStruct = inspectShellFragment(doc, oldFrag.html ?? "");
      const newStruct = inspectShellFragment(doc, newFrag.html ?? "");
      if (!oldStruct || !newStruct) return false;
      const skipAttrs = isRoot ? new Set(["data-th"]) : undefined;
      const heldPrefix = oldStruct.prefixElements > 0 &&
        Array.from(loc.host.children).slice(0, oldStruct.prefixElements).some(el => options.isProtected(el));
      if (heldPrefix) {
        deferredSet.add(key);
        appliedNodes[key] = { ...nextNode, ref: prevNode.ref, match: prevNode.match };
      } else if (!morphShellStaticParts(ctx, liveEl, oldStruct, newStruct, firstChildBoundary, skipAttrs)) {
        return false;
      }
    }

    // Reconcile dropped children (keep protected ones in place with conflict banners).
    const keptDropped: Array<{ key: string; pos: number; el: Element }> = [];
    for (let i = 0; i < prevKeys.length; i++) {
      const pk = prevKeys[i]!;
      if (nextKeySet.has(pk)) continue;
      const childEl = loc.childElements.get(pk);
      if (!childEl) continue;
      if (handleDroppedSubtree(pk, childEl)) {
        keptDropped.push({ key: pk, pos: i, el: childEl });
      }
    }

    // Build surviving map and compute stationary set so protected elements never move.
    const prevPos = new Map<string, number>();
    for (let i = 0; i < prevKeys.length; i++) {
      prevPos.set(prevKeys[i]!, i);
    }

    const surviving: Array<{ key: string; pos: number; locked: boolean }> = [];
    let reordered = false;
    for (const nk of nextKeys) {
      const pos = prevPos.get(nk);
      if (pos === undefined) continue;
      const childEl = loc.childElements.get(nk);
      if (!childEl) return false;
      if (pos < (surviving.at(-1)?.pos ?? -1)) reordered = true;
      surviving.push({ key: nk, pos, locked: false });
    }
    // Inverted protected siblings cannot cross. Reconcile safe siblings
    // anyway and record the actual order for the next release.
    let lockedPos = -1;
    let inverted = false;
    if (reordered) {
      for (const item of surviving) {
        item.locked = checkProtected(item.key, loc.childElements.get(item.key)!);
        if (!item.locked) continue;
        if (item.pos < lockedPos) {
          inverted = true;
          deferredSet.add(item.key);
        } else lockedPos = item.pos;
      }
    }
    const stationary = reordered ? computeStationaryKeys(surviving) : prevKeySet;

    // Patch every surviving child recursively first (so protected leaves stay intact).
    for (const item of surviving) {
      const childEl = loc.childElements.get(item.key)!;
      const childPrev = prev.nodes[item.key]!;
      const childNext = next.nodes[item.key]!;
      if (isShellKind(childPrev.kind) && isShellKind(childNext.kind)) {
        if (!patchShellNode(item.key, childEl, false)) return false;
      } else if (!isShellKind(childPrev.kind) && !isShellKind(childNext.kind)) {
        patchLeafNode(item.key, childEl, loc);
      } else {
        // Kind changed between shell and leaf: replace unless protected.
        if (checkProtected(item.key, childEl)) {
          deferredSet.add(item.key);
          cloneNodeSubtreeInto(prev, appliedNodes, item.key);
        } else {
          const wasDraftFreeChoice = isDraftFreeChoiceItem(item.key, childEl);
          const html = assembleNode(next, ctx.insertionDict, item.key);
          const roots = replaceNodeHTML(childEl, html, ctx.hydrate, ctx.prepare);
          ctx.inserted.push(...roots);
          ctx.mutations++;
          if (roots[0]) {
            loc.childElements.set(item.key, roots[0]);
            notifyChoiceReset(roots[0], wasDraftFreeChoice);
          }
        }
      }
    }

    // Walk nextKeys right-to-left to insert new children and fix order without
    // moving stationary (including all protected) elements.
    let anchor: ChildNode | null = null;
    for (let i = nextKeys.length - 1; i >= 0; i--) {
      const nk = nextKeys[i]!;
      if (!prevKeySet.has(nk)) {
        const html = assembleNode(next, ctx.insertionDict, nk);
        const roots: Element[] = anchor
          ? insertBeforeHTML(loc.host, anchor, html, ctx.hydrate, ctx.prepare)
          : appendHTML(loc.host, html, ctx.hydrate, ctx.prepare);
        ctx.inserted.push(...roots);
        ctx.mutations++;
        if (roots[0]) {
          loc.childElements.set(nk, roots[0]);
          anchor = roots[0];
        }
        continue;
      }
      const childEl = loc.childElements.get(nk)!;
      if (!stationary.has(nk)) {
        if (childEl.nextSibling !== anchor) {
          if (loc.host.moveBefore && childEl.isConnected) loc.host.moveBefore(childEl, anchor);
          else loc.host.insertBefore(childEl, anchor);
          ctx.mutations++;
        }
      }
      anchor = childEl;
    }

    // If any dropped children stayed in place (protected), record exact live DOM
    // child order in appliedNodes[key].children so subsequent deltas locate them cleanly.
    if (keptDropped.length > 0 || inverted) {
      const domElToKey = new Map<Element, string>();
      for (const nk of nextKeys) {
        const el = loc.childElements.get(nk);
        if (el) domElToKey.set(el, nk);
      }
      for (const kd of keptDropped) {
        domElToKey.set(kd.el, kd.key);
      }
      const orderedKeys: string[] = [];
      const seen = new Set<string>();
      for (let i = 0; i < loc.host.children.length; i++) {
        const ch = loc.host.children[i]!;
        const k = domElToKey.get(ch);
        if (k && !seen.has(k)) {
          orderedKeys.push(k);
          seen.add(k);
        }
      }
      // Include newly inserted nextKeys in their live DOM order too.
      if (seen.size < nextKeys.length + keptDropped.length) {
        const merged = nextKeys.slice();
        for (const kd of keptDropped) {
          if (!merged.includes(kd.key)) merged.push(kd.key);
        }
        appliedNodes[key] = { ...appliedNodes[key]!, children: merged };
      } else {
        appliedNodes[key] = { ...appliedNodes[key]!, children: orderedKeys };
      }
    }

    return true;
  };

  const patchLeafNode = (key: string, liveEl: Element, loc: LocatedShell): void => {
    const prevNode = prev.nodes[key]!;
    const nextNode = next.nodes[key]!;
    if (unchanged.has(key) && !isForced(key)) return;
    if (checkProtected(key, liveEl)) {
      keepLeaf(key, liveEl);
      return;
    }

    if (retiring.has(key)) {
      // Install the historical article now. Keep its outgoing sheet connected
      // until the new current row has been inserted and prepared.
      const wasDraftFreeChoice = isDraftFreeChoiceItem(key, liveEl);
      const roots = insertBeforeHTML(liveEl.parentElement!, liveEl, assembleNode(next, ctx.insertionDict, key), ctx.hydrate, ctx.prepare);
      if (roots[0]) {
        loc.childElements.set(key, roots[0]);
        notifyChoiceReset(roots[0], wasDraftFreeChoice);
      }
      ctx.inserted.push(...roots);
      dropped.push(liveEl);
      ctx.mutations++;
      return;
    }

    if (removeConflictIndicator(liveEl)) ctx.mutations++;

    const newFrag = dict.get(nextNode.ref);
    const newRoot = newFrag && parseSanitizedHTML(doc, newFrag.html ?? "").firstElementChild;
    const rebound = newRoot && bindSlots(newRoot, nextNode);
    const wasDraftFreeChoice = isDraftFreeChoiceItem(key, liveEl);
    const replace = (): void => {
      const html = rebound ? serializedNodeWithSlots(newRoot, ctx.insertionDict)
        : assembleNode(next, ctx.insertionDict, key);
      const roots = replaceNodeHTML(liveEl, html, ctx.hydrate, ctx.prepare);
      if (roots[0]) loc.childElements.set(key, roots[0]);
      ctx.inserted.push(...roots);
      ctx.mutations++;
      if (roots[0]) notifyChoiceReset(roots[0], wasDraftFreeChoice);
    };
    const oldFrag = dict.get(prevNode.ref);
    // Three-way morphing intentionally retains client-owned dirty fields.
    // Explicit resolution instead restores the entire canonical card.
    if (isForced(key) || !oldFrag || !newFrag) return replace();

    const oldParsed = parseSanitizedHTML(doc, oldFrag.html ?? "");
    const oldRoot = oldParsed.firstElementChild;

    if (
      oldRoot &&
      newRoot &&
      oldRoot.nextElementSibling === null &&
      newRoot.nextElementSibling === null
    ) {
      bindSlots(oldRoot, prevNode);
      const outcome = morphElement3Way(ctx, liveEl, oldRoot, newRoot);
      if (outcome === "ok") {
        if (wasDraftFreeChoice) ctx.mutations += restoreDraftFreeChoiceState(liveEl, newRoot);
        notifyChoiceReset(liveEl, wasDraftFreeChoice);
        return;
      }
      if (outcome === "deferred") {
        keepLeaf(key, liveEl);
        return;
      }
    }

    replace();
  };

  const ok = patchShellNode(prev.root, section, true);
  for (const element of dropped) element.remove();
  if (!ok) {
    return {
      status: "fallback",
      deferred: [],
      conflicts: [],
      inserted: ctx.inserted,
      mutations: ctx.mutations,
      appliedProjection: null,
    };
  }

  if (deferredSet.size > 0) {
    const retainedItems = [...deferredSet].filter(key => appliedItems[key] && !next.items[key]);
    const partialApplied: TopicProjection = {
      ...next,
      th: prev.th,
      nodes: appliedNodes,
      items: appliedItems,
      items_order: retainedItems.length ? [...next.items_order, ...retainedItems] : next.items_order,
    };
    if (conflicts.length) unresolved.set(partialApplied, new Set(conflicts.map(c => c.key)));
    return {
      status: "deferred",
      deferred: [...deferredSet],
      conflicts,
      inserted: ctx.inserted,
      mutations: ctx.mutations,
      appliedProjection: partialApplied,
    };
  }

  // Complete patch: update data-th to next.th.
  const th = validateTh(next.th);
  if (section.getAttribute("data-th") !== th) {
    section.setAttribute("data-th", th);
    ctx.mutations++;
  }

  return {
    status: "patched",
    deferred: [],
    conflicts: [],
    inserted: ctx.inserted,
    mutations: ctx.mutations,
    appliedProjection: next,
  };
}
