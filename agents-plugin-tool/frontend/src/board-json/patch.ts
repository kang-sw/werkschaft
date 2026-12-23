import {
  type NodeProjection,
  type TopicProjection,
} from "./types.ts";
import { assembleNode, validateTh } from "./assemble.ts";
import {
  appendHTML,
  insertBeforeHTML,
  parseSanitizedHTML,
  replaceNodeHTML,
} from "./insert.ts";
import {
  ensureConflictIndicator,
  hasDirtyFormControl,
  hasPressedChoice,
  localDraftText,
  removeConflictIndicator,
  type ConflictKind,
} from "./protect.ts";
import type { FragmentLookup } from "./state.ts";
import { sameItem } from "./projection.ts";
import { richInsertion } from "./rich.ts";
import { unchangedBranches } from "./unchanged.ts";
import {
  computeStationaryKeys,
  hasOwn,
  inspectShellFragment,
  isShellKind,
  locatePrevTree,
  restoreDraftFreeChoiceState,
  type ConflictInfo,
  type LocatedShell,
  type PatchResult,
  type PatchStatus,
  type PatchTopicInternalResult,
  type PatchTopicOptions,
  type ReplaceSlotFn,
} from "./patch-inspect.ts";
import {
  boardOrderSlots,
  currentPanel,
  morphElement3Way,
  morphShellStaticParts,
  panelVersions,
  serializedNodeWithSlots,
  transferPanel,
  virtualTopicHeader,
  type MorphContext,
  type PanelVersion,
} from "./patch-morph.ts";

export {
  boardOrderSlots,
  isShellKind,
  panelVersions,
  virtualTopicHeader,
  type ConflictInfo,
  type PatchResult,
  type PatchStatus,
  type PatchTopicInternalResult,
  type PatchTopicOptions,
  type ReplaceSlotFn,
};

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
