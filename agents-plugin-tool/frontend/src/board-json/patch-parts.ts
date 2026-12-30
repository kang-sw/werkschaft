import type { HydrateFn } from "./insert.ts";
import { isClientOnlyElement } from "./patch-inspect.ts";
import { morphAttributes3Way } from "./patch-morph.ts";
import { selectionIn, type IsProtectedFn } from "./protect.ts";

export interface EntryPatchOptions {
  readonly isProtected?: IsProtectedFn;
  readonly hydrate?: HydrateFn;
  readonly replacePanelFrame?: (old: Element, incoming: Element) => void;
}

export interface PartChanges {
  deferred: boolean;
  mutations: number;
  inserted: Element[];
}

const disclosure = new Set(["open", "data-open", "data-max", "aria-expanded", "style"]);
const headerRoles = ["tbar", "tlead", "tname", "topic-state", "wb-tbar-actions", "tsub", "trecap",
  "wb-topic-hold", "wb-topic-rubber-stamp", "wb-hitem", "sx", "timeline-answer", "sbody"];

function identity(node: Node): string {
  if (node.nodeType !== 1) return String(node.nodeType);
  const el = node as Element;
  const role = headerRoles.find(cls => el.classList.contains(cls));
  return role || el.getAttribute("data-tbar-ask") || el.getAttribute("data-bpc-key") ||
    el.id || el.getAttribute("class")?.split(/\s+/)[0] || el.tagName;
}

/** Reconcile a bounded server-owned part from what is actually on screen.
 * This also handles partial retries where neither server revision describes
 * the mix of old and new children. Never move a selected sibling to insert
 * another one. The incoming tree is detached, and may be consumed. */
export function patchParts(live: Element, incoming: Element, options: EntryPatchOptions): PartChanges {
  const result: PartChanges = { deferred: false, mutations: 0, inserted: [] };
  function held(node: Node): boolean {
    const blocked = node.nodeType === 1
      ? selectionIn(node as Element) || !!options.isProtected?.(node as Element)
      : selectionIn(node);
    if (blocked) result.deferred = true;
    return blocked;
  }
  function sync(el: Element, fresh: Element): void {
    if (el.classList.contains("bpc-pill-slot")) return;
    if (el.tagName === "TIME" && el.hasAttribute("data-at") &&
        el.getAttribute("data-at") === fresh.getAttribute("data-at") &&
        el.getAttribute("data-stamp") === fresh.getAttribute("data-stamp")) return;
    // A selected link may change its destination without changing its text.
    // Preserve that part until release while still walking sibling parts.
    const changed = (a: Element, b: Element) => {
      for (let i = 0; i < a.attributes.length; i++) {
        const { name, value } = a.attributes[i]!;
        if (!disclosure.has(name) && b.getAttribute(name) !== value) return true;
      }
      return false;
    };
    if (changed(el, fresh) || changed(fresh, el)) {
      if (selectionIn(el)) result.deferred = true;
      else result.mutations += morphAttributes3Way(el, el, fresh, disclosure);
    }
    if (!el.children.length && !fresh.children.length) {
      if (el.textContent !== fresh.textContent && !held(el)) {
        el.textContent = fresh.textContent;
        result.mutations++;
      }
      return;
    }
    const buckets = new Map<string, ChildNode[]>();
    for (const child of Array.from(el.childNodes)) {
      if (isClientOnlyElement(child)) continue;
      const key = identity(child);
      if (!buckets.has(key)) buckets.set(key, []);
      buckets.get(key)!.push(child);
    }
    const desired = Array.from(fresh.childNodes, child => {
      const bucket = buckets.get(identity(child));
      return { child, prior: bucket?.shift() };
    });
    for (const rest of buckets.values()) {
      for (const unused of rest) {
        if (held(unused)) continue;
        unused.remove();
        result.mutations++;
      }
    }
    let anchor: ChildNode | null = null;
    for (const { child, prior } of desired.reverse()) {
      if (prior && prior.nodeType === child.nodeType && (prior as Element).tagName === (child as Element).tagName) {
        if (prior.nodeType === 1) sync(prior as Element, child as Element);
        else if (prior.nodeValue !== child.nodeValue && !held(prior)) {
          prior.nodeValue = child.nodeValue;
          result.mutations++;
        }
        anchor = prior;
      } else if (prior && held(prior)) {
        anchor = prior;
      } else {
        prior?.remove();
        el.insertBefore(child, anchor);
        anchor = child;
        if (child.nodeType === 1) result.inserted.push(child as Element);
        result.mutations++;
      }
    }
  }
  sync(live, incoming);
  for (const el of result.inserted) options.hydrate?.(el);
  return result;
}

/** Apply server-derived data from a detached, fully assembled entry. A range
 * refresh uses the same code as the live tail. Never morph the entry text,
 * Markdown, hydrated widgets or its body container as a whole. */
export function patchEntryDerived(live: Element, incoming: Element, options: EntryPatchOptions = {}): PartChanges {
  const id = live.getAttribute("data-entry");
  if (!id || id !== incoming.getAttribute("data-entry")) throw new Error("mismatched history entry");
  const result: PartChanges = { deferred: false, mutations: 0, inserted: [] };
  const held = (part: Element) => {
    if (!selectionIn(part) && !options.isProtected?.(part)) return false;
    result.deferred = true;
    return true;
  };
  function insert(parent: Element, part: Element, before: Element | null) {
    parent.insertBefore(part, before);
    result.inserted.push(part);
    options.hydrate?.(part);
    result.mutations++;
  }
  function sync(part: Element, fresh: Element) {
    if (part.tagName !== fresh.tagName) {
      if (held(part)) return;
      insert(part.parentElement!, fresh, part);
      part.remove();
      return;
    }
    const change = patchParts(part, fresh, options);
    result.deferred ||= change.deferred;
    result.inserted.push(...change.inserted);
    result.mutations += change.mutations;
  }
  function part(selector: string, parent: Element | null = null, before: Element | null = null) {
    const old = live.querySelector(selector), fresh = incoming.querySelector(selector);
    if (old && fresh) sync(old, fresh);
    else if (old && !held(old)) { old.remove(); result.mutations++; }
    else if (!old && fresh && parent) insert(parent, fresh, before);
  }
  for (const cls of ["current", "historical", "wb-paired-b"]) {
    const on = incoming.classList.contains(cls);
    if (live.classList.contains(cls) === on) continue;
    if (on) live.classList.add(cls);
    else live.classList.remove(cls);
    result.mutations++;
  }
  for (const attr of ["data-reply-entry", "data-history-item", "data-entry-item"]) {
    const value = incoming.getAttribute(attr);
    if (value === live.getAttribute(attr)) continue;
    if (value === null) live.removeAttribute(attr);
    else live.setAttribute(attr, value);
    result.mutations++;
  }
  if (incoming.querySelector(".wb-hitem, .timeline-answer")) {
    part(".wb-hitem", live);
    part(".timeline-answer", live);
    return result;
  }
  // Match inline targets by occurrence in the immutable source. Capture both
  // lists before inserting or removing optional version marks.
  for (const selector of [".wbref", "time.entry-at"]) {
    const old = live.querySelectorAll(selector);
    incoming.querySelectorAll(selector).forEach((fresh, i) => {
      if (old[i]) sync(old[i]!, fresh);
    });
  }
  part(".ptag", live.querySelector(".entry-text"));
  part(".wb-rfoot", live.querySelector(".wb-rcard"));
  const panel = live.querySelector(":scope > .entry-panel");
  if (!panel) return result;
  const tools = panel.querySelector(".entry-panel-tools");
  const body = panel.querySelector(":scope > .entry-body");
  const meta = panel.querySelector(".pmeta-info");
  part(".pfver", meta);
  part(".wb-panel-updated", meta, meta?.querySelector(".pfname, .pfver") ?? null);
  part(".pdg-chip", tools, tools?.firstElementChild ?? null);
  part(".pfnewer", tools, tools?.querySelector(".mref") ?? null);
  part(".mref", tools, tools?.querySelector(".d-max, .pfmention") ?? null);
  part(".pfoldnote:not(.pdg-note)", panel, panel.querySelector(".pdg-note") ?? body);
  part(".pdg-note", panel, body);
  part(".pfprev", panel);
  const freshBody = incoming.querySelector(".entry-body");
  if (body && freshBody && !freshBody.hasAttribute("data-lazy")) {
    const frame = body.querySelector(".doc-frame:not(.doc-frame-next)");
    const replacement = freshBody.querySelector(".doc-frame");
    const shown = body.querySelector(".doc-frame-next") ?? frame;
    if (frame && shown && replacement && (shown.getAttribute("data-srcdoc") !== replacement.getAttribute("data-srcdoc") ||
        shown.getAttribute("data-mockup-src") !== replacement.getAttribute("data-mockup-src"))) {
      if (!held(frame)) {
        const wrapper = body.querySelector(".mockup-wrap");
        const nextWrapper = freshBody.querySelector(".mockup-wrap");
        const parent = nextWrapper && !wrapper ? nextWrapper : !nextWrapper && wrapper ? body : frame.parentElement!;
        if (parent === nextWrapper) body.insertBefore(nextWrapper, frame);
        else parent.insertBefore(replacement, wrapper && parent === body ? wrapper : frame);
        if (options.replacePanelFrame && typeof parent.moveBefore === "function") {
          // The frame owner moves the outgoing frame before the incoming
          // placeholder. Both must be connected throughout that handoff.
          options.replacePanelFrame(frame, replacement);
          result.mutations++;
        } else {
          frame.remove();
          result.inserted.push(replacement);
          options.hydrate?.(replacement);
          result.mutations++;
        }
        if (wrapper && !nextWrapper) wrapper.remove();
      }
    } else if (freshBody.querySelector(".mockup-missing") && !body.querySelector(".mockup-missing") && !held(body)) {
      body.replaceChildren(...Array.from(freshBody.childNodes));
      result.mutations++;
      options.hydrate?.(body);
    }
  }
  return result;
}
