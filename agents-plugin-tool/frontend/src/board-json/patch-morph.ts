import type { TopicProjection } from "./types.ts";
import { assembleTopic, substituteSlots } from "./assemble.ts";
import {
  insertBeforeHTML,
  parseSanitizedHTML,
  replaceChildrenHTML,
  replaceNodeHTML,
  type HydrateFn,
  type PrepareFn,
} from "./insert.ts";
import type { IsProtectedFn } from "./protect.ts";
import type { FragmentLookup } from "./state.ts";
import { unchangedBranches } from "./unchanged.ts";
import {
  CLIENT_STATE_ATTRS,
  HTML_NS,
  isClientOnlyElement,
  isSlotHost,
  splitClasses,
  type PatchTopicOptions,
  type ReplaceSlotFn,
  type ShellStructure,
} from "./patch-inspect.ts";

/** Only a permutation can use connected placement. Preserve all board-owned
 * non-topic slots, including deferred templates and fetched closed pages.
 * Cards and toolbar are reintroduced by the card framework's weave pass. */
export function boardOrderSlots(
  board: Element,
  order: readonly string[],
  docked: readonly Element[],
  toolbar: Element | null,
): Node[] | null {
  // Slot identity is independent of the browser's placement primitive.
  // The card framework chooses a connected move or an offscreen insertion.
  if (!board.isConnected) return null;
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

export interface PanelVersion {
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

export function currentPanel(entry: Element | null, key: string, panel: string): Element | null {
  if (!entry || entry.id !== key || entry.getAttribute("data-panel") !== panel ||
      entry.getAttribute("data-entry") !== key) return null;
  const shells = entry.querySelectorAll(":scope > .entry-panel");
  return shells.length === 1 && shells[0]!.id === panel ? shells[0]! : null;
}

// The article and its body belong to eN. Only the current sheet, its
// controls and the outgoing frame during paint belong to pN.
export function transferPanel(old: Element, fresh: Element, historical: Element | null, options: PatchTopicOptions): void {
  const parent = fresh.parentElement!, prior = old.parentElement!;
  const open = old.hasAttribute("data-open");
  const keepHistory = open && !!options.keepHistoricalOpen?.(old, prior);
  const move = (host: Element, el: ChildNode, before: ChildNode | null) => {
    if (host.moveBefore && el.isConnected) host.moveBefore(el, before);
    else host.insertBefore(el, before);
  };
  if (old.hasAttribute("data-max")) {
    parent.style.height = prior.style.height;
    prior.style.removeProperty("height");
  }
  const history = historical ?? old.cloneNode(false) as Element;
  if (!historical) {
    history.removeAttribute("id");
    history.removeAttribute("data-max");
    history.removeAttribute("style");
    history.setAttribute("data-key", "entry:" + prior.id + ":history");
    for (const child of Array.from(old.children)) {
      if (!child.matches(".entry-body, .wb-pair-reply, .bpc-pill-slot")) history.appendChild(child.cloneNode(true));
    }
    const link = history.querySelector(".mref");
    if (link) {
      link.classList.add("pfnewer");
      link.setAttribute("href", "#" + parent.id);
      link.textContent = "→ #" + parent.id;
    }
  }
  prior.insertBefore(history, old);
  const tools = old.querySelector(":scope > .entry-panel-tools");
  const incoming = fresh.querySelector(":scope > .entry-panel-tools");
  if (tools && incoming) {
    for (const selector of [".d-min", ".d-max", ".ppin", ".sheet-width"]) {
      const retained = tools.querySelector(selector);
      if (!retained) continue;
      const target = incoming.querySelector(selector);
      move(incoming, retained, target ?? incoming.querySelector(selector === ".ppin" ? ".d-max" : ".d-min"));
      target?.remove();
    }
  }
  const body = old.querySelector(":scope > .entry-body");
  const replacement = history.querySelector(":scope > .entry-body");
  const frame = body?.querySelector(".doc-frame:not(.doc-frame-next)");
  const nextFrame = fresh.querySelector(":scope > .entry-body")?.querySelector(".doc-frame");
  if (frame && nextFrame && nextFrame.parentElement?.moveBefore && options.replacePanelFrame) {
    options.replacePanelFrame(frame, nextFrame);
    if (replacement && replacement.childNodes.length) body!.replaceChildren(...Array.from(replacement.childNodes));
    else {
      body!.replaceChildren();
      body!.setAttribute("data-lazy", "");
    }
  }
  if (body) {
    move(history, body, replacement);
    replacement?.remove();
  }
  const paired = old.querySelector(":scope > .wb-pair-reply");
  if (paired) {
    const placeholder = history.querySelector(":scope > .wb-pair-reply");
    move(history, paired, placeholder ?? body);
    placeholder?.remove();
  }
  prior.classList.add("historical");
  prior.classList.remove("current");
  const kept = new Set(["data-open", "data-max", "data-has-sheet-width", "style"]);
  morphAttributes3Way(old, old.cloneNode(false) as Element, fresh, kept);
  move(parent, old, fresh);
  for (const child of Array.from(old.childNodes)) child.remove();
  for (const child of Array.from(fresh.childNodes)) move(old, child, null);
  fresh.remove();
  // Only the current sheet inherits the reader's fold. A new historical
  // disclosure stays open only when retained by keepHistoricalOpen; otherwise
  // it starts closed so its first open triggers the lazy body read.
  for (const shell of [old, history]) {
    const expanded = shell === old ? open : keepHistory;
    shell.toggleAttribute("data-open", expanded);
    for (const button of [":scope > .entry-panel-head", ":scope > .entry-panel-tools > .pchev"]) {
      shell.querySelector(button)?.setAttribute("aria-expanded", String(expanded));
    }
    shell.querySelector(":scope > .entry-body")?.toggleAttribute("hidden", !expanded);
  }
  if (keepHistory) options.onHistoricalOpen?.(history, prior);
}

export function morphAttributes3Way(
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

/** A whiteboard document frame: the server's `div.doc-frame` placeholder, or
 * the iframe the dashboard mounted in its place. */
function isDocFrame(el: Element): boolean {
  return splitClasses(el.getAttribute("class")).includes("doc-frame") && !!el.getAttribute("data-doc-key");
}

function isMountedFrameOf(live: Element, server: Element): boolean {
  return live.tagName === "IFRAME" && server.tagName === "DIV" && isDocFrame(live) && isDocFrame(server) &&
    live.getAttribute("data-doc-key") === server.getAttribute("data-doc-key");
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

  // Placeholder and mounted iframe share one identity.
  if (isDocFrame(el)) {
    const sig = `frame:${el.getAttribute("data-doc-key")}`;
    const idx = ordinalBySig.get(sig) ?? 0;
    ordinalBySig.set(sig, idx + 1);
    return `${sig}:${idx}`;
  }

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

export interface MorphContext {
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

export function serializedNodeWithSlots(node: Node, dict: FragmentLookup): string {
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
    if (lv.nodeType === 1 && (lv as Element).tagName !== (ov as Element).tagName &&
        !isMountedFrameOf(lv as Element, ov as Element)) {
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

export function morphElement3Way(
  ctx: MorphContext,
  liveEl: Element,
  oldEl: Element,
  newEl: Element,
  skipAttrs?: ReadonlySet<string>,
): MorphOutcome {
  // A mounted srcdoc frame stays as it is while its document and sandbox do:
  // moving or replacing it would reload it. Otherwise the new placeholder
  // replaces it, to be mounted again.
  if (isMountedFrameOf(liveEl, oldEl) && newEl.tagName === "DIV") {
    const srcdoc = newEl.getAttribute("data-srcdoc");
    if (srcdoc === null || !isMountedFrameOf(liveEl, newEl) || liveEl.getAttribute("data-srcdoc") !== srcdoc ||
        oldEl.getAttribute("data-sandbox") !== newEl.getAttribute("data-sandbox")) {
      return "diverged";
    }
    ctx.mutations += morphAttributes3Way(liveEl, oldEl, newEl, skipAttrs);
    return "ok";
  }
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

export function morphShellStaticParts(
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
