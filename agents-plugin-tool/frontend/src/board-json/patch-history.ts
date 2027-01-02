import { assembleNode } from "./assemble.ts";
import { parseSanitizedHTML } from "./insert.ts";
import type { PatchTopicOptions } from "./patch-inspect.ts";
import { currentPanel, transferPanel, type MorphContext, type PanelVersion } from "./patch-morph.ts";
import { patchEntryDerived, patchParts } from "./patch-parts.ts";
import { selectionIn, type TranslateFn } from "./protect.ts";
import type { FragmentLookup } from "./state.ts";
import type { TopicProjection } from "./types.ts";

const sequence = (id: string) => /^e[1-9]\d*$/.test(id) ? Number(id.slice(1)) : 0;
const FOLD_MAX = 200;

interface MemberGroup {
  id: string;
  nodes: Element[];
  log: boolean;
}

function foldMemberElements(fold: Element): Element[] {
  return Array.from(fold.children).filter(
    el => el.localName !== "summary" && !el.classList.contains("wb-ftools"),
  );
}

function isLogMember(el: Element): boolean {
  return el.classList.contains("agent") || el.getAttribute("data-kind") === "agent";
}

function groupElements(elements: readonly Element[]): MemberGroup[] {
  const groups: MemberGroup[] = [];
  for (const el of elements) {
    const id = el.getAttribute("data-entry") ?? el.id ?? "";
    if (groups.length > 0 && /^ask:/.test(id)) {
      groups[groups.length - 1]!.nodes.push(el);
    } else {
      groups.push({ id, nodes: [el], log: isLogMember(el) });
    }
  }
  return groups;
}

function foldEventCount(fold: Element, row?: Element | null): number {
  const members = foldMemberElements(fold);
  let numeric = 0;
  for (const el of members) {
    if (sequence(el.getAttribute("data-entry") ?? "") > 0) numeric++;
  }
  if (numeric > 0) return numeric;
  if (members.length > 0) return members.length;
  const declared = Number(row?.getAttribute("data-count") ?? fold.getAttribute("data-count") ?? 0);
  return Number.isFinite(declared) && declared > 0 ? declared : 0;
}

function firstMemberId(elements: readonly Element[]): string {
  for (const el of elements) {
    const id = el.getAttribute("data-entry") ?? "";
    if (sequence(id) > 0) return id;
  }
  const first = elements[0];
  return first?.getAttribute("data-entry") ?? first?.id ?? "";
}

function entryTime(node: Element): { at: number; stamp: string; clock: string } {
  const time = node.querySelector(".entry-at");
  const stamp = time?.getAttribute("data-stamp") ?? "";
  const rawAt = time?.getAttribute("data-at");
  const at = rawAt !== null && rawAt !== undefined && rawAt !== "" ? Number(rawAt) : NaN;
  const clock = stamp.slice(11) || (time?.textContent ?? "").trim();
  return { at, stamp, clock };
}

function firstClock(elements: readonly Element[]): string {
  for (const el of elements) {
    const clock = entryTime(el).clock;
    if (clock) return clock;
  }
  return "";
}

function lastClock(elements: readonly Element[]): string {
  for (let i = elements.length - 1; i >= 0; i--) {
    const clock = entryTime(elements[i]!).clock;
    if (clock) return clock;
  }
  return "";
}

function rangeText(text: Element): string {
  const copy = text.cloneNode(true) as Element;
  for (const n of copy.querySelectorAll(".entry-at, .sep, .ptag, .entry-imported")) n.remove();
  const chars = Array.from((copy.textContent ?? "").replace(/\s+/g, " ").trim());
  return chars.length > 120 ? chars.slice(0, 120).join("") + "…" : chars.join("");
}

function memberPreview(group: MemberGroup): string {
  const node = group.nodes[0];
  if (!node) return "";
  const text = node.querySelector(".entry-text");
  if (text) return rangeText(text);
  return node.getAttribute("data-fold-preview") ?? "";
}

function directSummary(fold: Element): Element | null {
  const kids = fold.children;
  for (let i = 0; i < kids.length; i++) {
    if (kids[i]!.localName === "summary") return kids[i]!;
  }
  return null;
}

function fallbackLabelFold(fold: Element, from: string, to: string, wsT: TranslateFn): void {
  const head = directSummary(fold);
  const label = head?.querySelector(".lbl");
  const range = from === to ? from : from + "–" + to;
  const members = foldMemberElements(fold);
  const groups = groupElements(members);
  const n = groups.filter(g => sequence(g.id) > 0).length;
  const logs = groups.filter(g => g.log);
  const isLfold = fold.classList.contains("wb-lfold");
  const singleSys = isLfold && groups.length === 1 && n === 1 && logs.length === 0;
  const siblings = groups.reduce((sum, g) => sum + g.nodes.length, 0);
  let firstTime: { at: number; stamp: string; clock: string } | null = null;
  for (const el of members) {
    const t = entryTime(el);
    if (Number.isFinite(t.at) && t.at > 0 && t.stamp) {
      firstTime = t;
      break;
    }
  }
  let lastTime: { at: number; stamp: string; clock: string } | null = null;
  for (let i = members.length - 1; i >= 0; i--) {
    const t = entryTime(members[i]!);
    if (Number.isFinite(t.at) && t.at > 0 && t.stamp) {
      lastTime = t;
      break;
    }
  }

  if (label) {
    const rangeNode = fold.ownerDocument.createElement("span");
    rangeNode.className = "wb-range-at";
    if (
      firstTime && lastTime &&
      Number.isFinite(firstTime.at) && firstTime.at > 0 &&
      Number.isFinite(lastTime.at) && lastTime.at > 0 &&
      firstTime.stamp && lastTime.stamp
    ) {
      rangeNode.setAttribute("data-from-at", String(firstTime.at));
      rangeNode.setAttribute("data-to-at", String(lastTime.at));
      const endStamp = firstTime.stamp.slice(0, 10) === lastTime.stamp.slice(0, 10)
        ? lastTime.stamp.slice(11)
        : lastTime.stamp;
      rangeNode.setAttribute("title", firstTime.stamp + " – " + endStamp);
    }
    rangeNode.textContent = range;
    label.textContent = singleSys ? "" : wsT("js.wb.fold.count", n, "");
    label.appendChild(rangeNode);
  }

  if (!isLfold) return;

  const pv = head?.querySelector(".wb-fpv");
  if (pv) {
    if (logs.length > 0) {
      pv.textContent = memberPreview(logs[logs.length - 1]!) || "…";
      pv.classList.remove("wb-fpv-none");
    } else if (singleSys) {
      const preview = memberPreview(groups[0]!);
      pv.textContent = preview || wsT("js.wb.fold.empty");
      if (preview) pv.classList.remove("wb-fpv-none");
      else pv.classList.add("wb-fpv-none");
    } else {
      pv.textContent = wsT("js.wb.fold.empty");
      pv.classList.add("wb-fpv-none");
    }
  }

  let tools = Array.from(fold.children).find(c => c.classList.contains("wb-ftools"));
  if (!logs.length || logs.length === siblings) {
    tools?.remove();
    return;
  }
  const sysCount = groups.length - logs.length || siblings - logs.length;
  if (!tools) {
    const doc = fold.ownerDocument;
    tools = doc.createElement("div");
    tools.className = "wb-ftools";
    const btn = doc.createElement("button");
    btn.setAttribute("type", "button");
    btn.className = "wb-fsys";
    btn.setAttribute("aria-expanded", "false");
    tools.appendChild(btn);
    fold.insertBefore(tools, head ? head.nextElementSibling : fold.firstElementChild);
  }
  const btn = tools.querySelector(".wb-fsys");
  if (btn) {
    const showing = fold.classList.contains("wb-show-sys");
    btn.setAttribute("aria-expanded", showing ? "true" : "false");
    btn.textContent = showing
      ? wsT("js.wb.fold.system.hide")
      : wsT("js.wb.fold.system", sysCount);
  }
}

function updateFoldChrome(fold: Element, row: Element, options: PatchTopicOptions): void {
  const from = row.getAttribute("data-from") ?? "";
  const to = row.getAttribute("data-to") ?? "";
  if (options.labelFold) options.labelFold(fold, from, to);
  else fallbackLabelFold(fold, from, to, options.wsT);
}

function eagerFoldOf(row: Element, allowOwnerInput: boolean): Element | null {
  if (!row.classList.contains("timeline-row")) return null;
  if (row.classList.contains("history-gap") || row.classList.contains("wb-history-spacer")) return null;
  if (row.hasAttribute("data-wb-held")) return null;
  const kids = row.children;
  const len = kids.length;
  let i = 0;
  if (allowOwnerInput) {
    while (i < len && kids[i]!.classList.contains("owner-input")) i++;
  } else if (len !== 1) {
    return null;
  }
  if (i !== len - 1) return null;
  const fold = kids[i]!;
  if (!allowOwnerInput && fold.classList.contains("owner-input")) return null;
  if (fold.localName !== "details" || !fold.classList.contains("system-run") || !fold.classList.contains("wb-lfold")) {
    return null;
  }
  if (fold.hasAttribute("data-stub")) return null;
  return fold;
}

function coalesceAdjacentFolds(
  host: Element,
  touchedRows: ReadonlySet<Element>,
  dirtyChrome: Set<Element>,
  options: PatchTopicOptions,
  ctx: MorphContext,
): void {
  if (touchedRows.size === 0) return;
  const visited = new Set<Element>();
  const replacements = new Map<Element, Element[]>();

  for (const seed of touchedRows) {
    if (seed.parentElement !== host || visited.has(seed)) continue;
    const seedFold = eagerFoldOf(seed, true);
    if (!seedFold || options.isProtected(seed) || options.isProtected(seedFold)) {
      visited.add(seed);
      continue;
    }

    // Walk left to the start of the contiguous eligible run that can still
    // coalesce into seed. Stopping when prevCount + runStartCount > FOLD_MAX
    // only stops at guaranteed split boundaries (counts never shrink), so
    // distant full folds earlier in .history-live are never scanned.
    let runStart = seed;
    let runStartFold = seedFold;
    let runStartCount = foldEventCount(seedFold, seed);
    while (runStart.firstElementChild === runStartFold) {
      const prev = runStart.previousElementSibling;
      if (!prev || visited.has(prev)) break;
      const prevFold = eagerFoldOf(prev, true);
      if (!prevFold || options.isProtected(prev) || options.isProtected(prevFold)) break;
      const prevCount = foldEventCount(prevFold, prev);
      if (prevCount + runStartCount > FOLD_MAX) break;
      runStart = prev;
      runStartFold = prevFold;
      runStartCount = prevCount;
    }

    let cur = runStart;
    let curFold = runStartFold;
    let curCount = runStartCount;
    visited.add(cur);

    while (true) {
      const nextSibling: Element | null = cur.nextElementSibling;
      if (!nextSibling || visited.has(nextSibling)) break;
      const newerFold = eagerFoldOf(nextSibling, false);
      if (!newerFold || options.isProtected(nextSibling) || options.isProtected(newerFold)) {
        break;
      }
      const newerCount = foldEventCount(newerFold, nextSibling);
      const combined = curCount + newerCount;
      if (combined > FOLD_MAX) {
        if (!touchedRows.has(nextSibling) && visited.has(seed)) break;
        cur = nextSibling;
        curFold = newerFold;
        curCount = newerCount;
        visited.add(cur);
        continue;
      }
      const moved = foldMemberElements(newerFold);
      for (const member of moved) {
        if (curFold.moveBefore && curFold.isConnected && member.isConnected) {
          curFold.moveBefore(member, null);
        } else {
          curFold.appendChild(member);
        }
      }
      replacements.set(nextSibling, moved);
      if (newerFold.hasAttribute("open") && !curFold.hasAttribute("open")) {
        curFold.setAttribute("open", "");
        const summary = directSummary(curFold);
        if (summary) summary.setAttribute("aria-expanded", "true");
      }
      if (newerFold.classList.contains("wb-show-sys")) {
        curFold.classList.add("wb-show-sys");
      }
      const newerTo = nextSibling.getAttribute("data-to");
      if (newerTo !== null && newerTo !== "") {
        cur.setAttribute("data-to", newerTo);
      } else {
        const clock = lastClock(moved);
        if (clock) cur.setAttribute("data-to", clock);
      }
      curCount = combined;
      cur.setAttribute("data-count", String(combined));
      dirtyChrome.delete(nextSibling);
      dirtyChrome.add(cur);
      visited.add(nextSibling);
      nextSibling.remove();
      ctx.mutations++;
    }
  }

  if (replacements.size > 0 && ctx.inserted.length > 0) {
    const nextInserted: Element[] = [];
    for (const el of ctx.inserted) {
      const moved = replacements.get(el);
      if (moved) nextInserted.push(...moved);
      else nextInserted.push(el);
    }
    ctx.inserted.length = 0;
    ctx.inserted.push(...nextInserted);
  }
}

function createFallbackFoldShell(doc: Document, templateFold?: Element | null): Element {
  const fold = doc.createElement("details");
  fold.className = "system-run wb-lfold";
  const existingSummary = templateFold ? directSummary(templateFold) : null;
  if (existingSummary) {
    fold.appendChild(existingSummary.cloneNode(true) as Element);
    return fold;
  }
  const summary = doc.createElement("summary");
  summary.setAttribute("aria-expanded", "false");
  const bar = doc.createElement("span");
  bar.className = "wb-fbar";
  const lbl = doc.createElement("span");
  lbl.className = "lbl";
  const rangeAt = doc.createElement("span");
  rangeAt.className = "wb-range-at";
  lbl.appendChild(rangeAt);
  const fl2 = doc.createElement("span");
  fl2.className = "wb-fl2";
  fl2.setAttribute("data-fold-summary", "");
  const fpv = doc.createElement("span");
  fpv.className = "wb-fpv";
  fl2.appendChild(fpv);
  bar.appendChild(lbl);
  bar.appendChild(fl2);
  summary.appendChild(bar);
  fold.appendChild(summary);
  return fold;
}

function projectedLeafEventCount(leaves: readonly string[]): number {
  let numeric = 0;
  for (const k of leaves) {
    if (sequence(k) > 0) numeric++;
  }
  return numeric > 0 ? numeric : leaves.length;
}

export function historyRoot(topic: TopicProjection): string | undefined {
  const live = topic.nodes.live;
  return live?.match === ".history-live" && live.children?.every(key => {
    const child = topic.nodes[key];
    return child?.kind === "gap" || (child?.kind === "row" && !!child.children) || sequence(key) > 0;
  }) ? "live" : undefined;
}

interface PanelMove extends PanelVersion {
  shell: Element;
  history: Element | null;
}

interface Mounted {
  entries: Map<string, Element>;
  panels: Map<string, Element>;
  rows: Map<string, Element>;
  absent: Set<string>;
  gaps: Element[];
}

// The range loader owns row cuts, merged folds, gap cursors and spacers.
// Only index row and fold children. No traversal of rich article bodies.
function indexHistory(host: Element, options: PatchTopicOptions): Mounted | null {
  const entries = new Map<string, Element>(), panels = new Map<string, Element>();
  const rows = new Map<string, Element>(), absent = new Set<string>(), gaps: Element[] = [];
  function register(node: Element): boolean {
    const id = node.getAttribute("data-entry");
    if (!id) return true;
    if (entries.has(id)) return false;
    entries.set(id, node);
    const panel = node.getAttribute("data-panel");
    if (panel) {
      const shell = currentPanel(node, id, panel);
      if (!shell && !node.classList.contains("historical") &&
          node.querySelector(":scope > .entry-panel")?.id) return false;
      if (shell) {
        if (panels.has(panel)) return false;
        panels.set(panel, node);
      }
      const reply = node.querySelector(".wb-pair-reply");
      if (reply && !register(reply)) return false;
    }
    return true;
  }
  let readSpacers = false;
  for (const row of host.children) {
    const key = row.getAttribute("data-row");
    if (row.classList.contains("history-gap")) gaps.push(row);
    else if (row.classList.contains("wb-history-spacer")) {
      if (key) absent.add(key);
      if (!readSpacers) {
        for (const id of options.evictedEntries?.(host.closest(".wb-history") ?? host) ?? []) absent.add(id);
        readSpacers = true;
      }
    } else if (key) {
      if (rows.has(key)) return null;
      rows.set(key, row);
      for (const child of row.children) {
        if (child.classList.contains("system-run")) {
          for (const member of child.children) if (!register(member)) return null;
          for (const id of (child.getAttribute("data-entries") ?? "").split(" ")) {
            if (id && !entries.has(id)) absent.add(id);
          }
        } else if (!register(child)) return null;
      }
    } else if (!register(row)) return null;
  }
  return { entries, panels, rows, absent, gaps };
}

// A new gap usually covers exactly the previous live tail plus an existing
// gap. Cursors are board-wide, so subtract actual membership, never distance.
function missingGap(gap: Element, mounted: Mounted): boolean {
  const after = Number(gap.getAttribute("data-after"));
  const before = Number(gap.getAttribute("data-before")) || Infinity;
  let count = Number(gap.getAttribute("data-count")), edge = after;
  for (const other of mounted.gaps) {
    const lo = Number(other.getAttribute("data-after")), hi = Number(other.getAttribute("data-before")) || Infinity;
    if (lo === after && hi === before) return false;
    if (lo >= after && hi <= before) {
      count -= Number(other.getAttribute("data-count"));
    }
  }
  for (const id of new Set([...mounted.entries.keys(), ...mounted.absent])) {
    const n = sequence(id);
    if (n <= after || n >= before || mounted.entries.get(id)?.classList.contains("wb-pair-reply")) continue;
    count--;
    edge = Math.max(edge, n);
  }
  if (count <= 0) return false;
  if (edge > after) {
    gap.setAttribute("data-after", String(edge));
    gap.setAttribute("data-count", String(count));
    const label = gap.querySelector(".gap-label");
    if (label) label.textContent = label.textContent?.replace(/\d+/, String(count)) ?? "";
  }
  return true;
}

export interface HistoryPlan {
  held: PanelVersion[];
  apply(ctx: MorphContext, deferred: Set<string>): void;
}

/** Resolve versions before mutating any sibling. Only changed nodes are
 * parsed. The plan and its element references live for this call alone. */
export function planHistory(
  host: Element, prev: TopicProjection, next: TopicProjection, dict: FragmentLookup,
  same: ReadonlySet<string>, options: PatchTopicOptions, guarded: ReadonlySet<string>,
): HistoryPlan | null {
  const mounted = indexHistory(host, options);
  if (!mounted) return null;
  const { entries, panels, rows, absent } = mounted;
  const moves = new Map<string, PanelMove>(), held: PanelVersion[] = [];
  const retiring = new Set<string>(), blocked = new Set<string>();
  const parse = (key: string) =>
    parseSanitizedHTML(host.ownerDocument, assembleNode(next, dict, key)).firstElementChild!;
  // Read changed shell metadata without assembling retained rich bodies.
  const shellOf = (key: string) =>
    parseSanitizedHTML(host.ownerDocument, dict.get(next.nodes[key]!.ref)!.html!).firstElementChild!;
  for (const [to, fact] of Object.entries(next.entries)) {
    const panel = fact.panel;
    if (!panel || fact.historical || to !== fact.node || !next.nodes[to]) continue;
    const live = panels.get(panel), expected = prev.entries[panel]?.node;
    if (!live && expected && entries.has(expected)) return null;
    if (!live || live.id === to) continue;
    const from = live.id, shell = currentPanel(live, from, panel);
    if (!shell || !currentPanel(parse(to), to, panel) || retiring.has(from)) return null;
    retiring.add(from);
    if ((options.isPanelProtected ?? options.isProtected)(shell)) {
      held.push({ panel, from, to });
      blocked.add(to);
    } else {
      const history = next.nodes[from] ? parse(from).querySelector(":scope > .entry-panel") : null;
      moves.set(to, { panel, from, to, shell, history });
    }
  }

  return { held, apply(ctx, deferred) {
    const touchedRows = new Set<Element>();
    const dirtyChrome = new Set<Element>();
    const merge = (key: string, change: ReturnType<typeof patchParts>) => {
      if (change.deferred) deferred.add(key);
      ctx.mutations += change.mutations;
      ctx.inserted.push(...change.inserted);
    };
    const mount = (parent: Element, fresh: Element, anchor: Element | null) => {
      parent.insertBefore(fresh, anchor);
      ctx.mutations++;
      ctx.inserted.push(fresh);
    };
    function finish(root: Element) {
      const articles = root.classList.contains("wb-entry") ? [root] : root.querySelectorAll(".wb-entry");
      for (const article of articles) {
        const reply = entries.get(article.id);
        if (reply?.classList.contains("wb-pair-reply")) moveReply(reply, article);
        else if (article.hasAttribute("data-reply-entry")) pair(article, article, article.id);
      }
      for (const [key, move] of moves) {
        const entry = root.id === key ? root : root.querySelector("#" + key);
        const fresh = currentPanel(entry, key, move.panel);
        if (!fresh) continue;
        transferPanel(move.shell, fresh, move.history, options);
        moves.delete(key);
        ctx.mutations++;
      }
      ctx.hydrate?.(root);
    }
    // Newly paired replies keep their eN and Markdown host. A selection
    // inside the reply postpones its relocation independently of the panel.
    function pair(entry: Element, incoming: Element, key: string) {
      const target = incoming.querySelector(".wb-pair-reply");
      if (!target) return;
      const prior = entries.get(target.id);
      if (prior && entry.contains(prior)) return;
      if (absent.has(target.id)) { target.remove(); return; }
      const panel = entry.querySelector(":scope > .entry-panel");
      if (!panel) return;
      if (prior && options.isProtected(prior)) {
        target.remove();
        deferred.add(key);
        return;
      }
      if (!entry.contains(target)) {
        panel.insertBefore(target, panel.querySelector(".pfoldnote, .entry-body"));
        if (!prior) {
          ctx.inserted.push(target);
          ctx.hydrate?.(target);
          ctx.mutations++;
        }
      }
      if (!prior) return;
      moveReply(prior, target);
    }
    function moveReply(prior: Element, target: Element) {
      const parent = target.parentElement!;
      const row = prior.closest(".timeline-row");
      const body = prior.querySelector(".wb-rbody"), placeholder = target.querySelector(".wb-rbody");
      if (body && placeholder) {
        if (target.moveBefore) target.moveBefore(body, placeholder);
        else target.insertBefore(body, placeholder);
        placeholder.remove();
      }
      if (parent.moveBefore) parent.moveBefore(prior, target);
      else parent.insertBefore(prior, target);
      for (const attr of ["class", "data-kind", "data-history-anchor"]) {
        const value = target.getAttribute(attr);
        if (value === null) prior.removeAttribute(attr);
        else prior.setAttribute(attr, value);
      }
      for (const child of Array.from(prior.childNodes)) child.remove();
      for (const child of Array.from(target.childNodes)) {
        if (prior.moveBefore) prior.moveBefore(child, null);
        else prior.appendChild(child);
      }
      target.remove();
      if (row && !row.querySelector("[data-entry]")) {
        if (row.parentElement === host) {
          if (row.previousElementSibling) touchedRows.add(row.previousElementSibling);
          if (row.nextElementSibling) touchedRows.add(row.nextElementSibling);
        }
        row.remove();
      }
      ctx.mutations++;
    }
    // Remove stale current tags even when their entries have slid outside
    // the projection. Other derived content there comes from the range read.
    if (Object.values(next.entries).some(f => f.current)) {
      for (const [id, el] of entries) {
        if (next.entries[id] || !el.classList.contains("current")) continue;
        const tag = el.querySelector(".ptag");
        if (tag && options.isProtected(tag)) { deferred.add(id); continue; }
        el.classList.remove("current");
        tag?.remove();
        ctx.mutations++;
      }
    }

    function buildEagerFoldRows(
      elements: readonly Element[],
      rowKey: string | undefined,
      foldKey: string | undefined,
      templateFold?: Element | null,
    ): Element[] {
      const groups = groupElements(elements);
      const result: Element[] = [];
      for (let i = 0; i < groups.length; i += FOLD_MAX) {
        const chunk = groups.slice(i, i + FOLD_MAX).flatMap(g => g.nodes);
        const freshRow = rowKey ? shellOf(rowKey) : host.ownerDocument.createElement("div");
        if (!rowKey) freshRow.className = "timeline-row";
        for (const child of Array.from(freshRow.children)) child.remove();

        const freshFold = foldKey ? shellOf(foldKey) : createFallbackFoldShell(host.ownerDocument, templateFold);
        if (foldKey) {
          for (const child of Array.from(freshFold.children)) {
            if (child.localName !== "summary") child.remove();
          }
          freshFold.removeAttribute("data-stub");
        }
        for (const member of chunk) freshFold.appendChild(member);
        freshRow.appendChild(freshFold);

        const id = firstMemberId(chunk);
        if (id) {
          freshRow.setAttribute("data-row", id);
          freshFold.setAttribute("data-key", "system:" + id);
          freshFold.setAttribute("data-history-anchor", id);
        }
        const from = firstClock(chunk) || freshRow.getAttribute("data-from") || "";
        const to = lastClock(chunk) || freshRow.getAttribute("data-to") || "";
        freshRow.setAttribute("data-from", from);
        freshRow.setAttribute("data-to", to);
        freshRow.setAttribute("data-count", String(foldEventCount(freshFold, freshRow)));
        dirtyChrome.add(freshRow);
        result.push(freshRow);
      }
      return result;
    }

    let anchor: Element | null = null;
    for (const key of [...next.nodes.live!.children ?? []].reverse()) {
      const node = next.nodes[key]!;
      if (node.kind === "gap") {
        if (!same.has(key)) {
          const gap = parse(key);
          if (missingGap(gap, mounted)) {
            mount(host, gap, anchor);
            finish(gap);
          }
        }
        continue;
      }
      const rowID = key.startsWith("row:") ? key.slice(4) : key;
      const primary = entries.get(rowID);
      const row = rows.get(rowID) ?? (primary?.classList.contains("wb-pair-reply")
        ? undefined : primary?.closest(".timeline-row") ?? primary);
      const connectedRow = row?.parentElement === host ? row : undefined;
      if (same.has(key)) {
        if (connectedRow) anchor = connectedRow;
        continue;
      }
      const leaves: string[] = [];
      function collect(k: string) {
        const n = next.nodes[k]!;
        if (n.kind === "row" || n.kind === "fold") n.children?.forEach(collect);
        else if (n.kind !== "input") leaves.push(k);
      }
      collect(key);
      let oldestRow: Element | undefined;
      let newestRow: Element | undefined;
      const noteMountedRow = (el: Element | undefined) => {
        if (!el || el.classList.contains("wb-pair-reply")) return;
        const candidate = el.closest(".timeline-row") ?? el;
        if (candidate.parentElement !== host) return;
        if (!oldestRow) oldestRow = candidate;
        newestRow = candidate;
      };
      const missing: Element[] = [];
      let firstLeafMissing = false;
      for (let i = 0; i < leaves.length; i++) {
        const leaf = leaves[i]!;
        const mountedByLeaf = entries.get(leaf);
        if (mountedByLeaf) noteMountedRow(mountedByLeaf);
        if (guarded.has(leaf)) { deferred.add(leaf); continue; }
        if (blocked.has(leaf) || retiring.has(leaf) || absent.has(leaf)) continue;
        if (same.has(leaf)) continue;
        const fresh = parse(leaf), id = fresh.getAttribute("data-entry")!;
        if (absent.has(id)) continue;
        const old = entries.get(id);
        if (!old) {
          if (i === 0) firstLeafMissing = true;
          missing.push(fresh);
          continue;
        }
        if (!mountedByLeaf) noteMountedRow(old);
        if (old.classList.contains("wb-pair-reply") && fresh.classList.contains("wb-entry")) {
          if (options.isProtected(old)) deferred.add(leaf);
          else {
            if (i === 0) firstLeafMissing = true;
            missing.push(fresh);
          }
          continue;
        }
        if (fresh.hasAttribute("data-reply-entry")) pair(old, fresh, leaf);
        merge(leaf, patchEntryDerived(old, fresh, options));
      }
      const foldKey = node.children?.find(k => next.nodes[k]?.kind === "fold");
      const targetRow = newestRow ?? connectedRow;
      const anchorRow = connectedRow ?? oldestRow ?? targetRow;
      if (targetRow) {
        const fold = targetRow.querySelector(":scope > .system-run");
        if (fold && fold.hasAttribute("data-stub")) {
          // Mixed-stub guard: never append live leaves into a stub fold or
          // rewrite its summary/metadata. Mount new live entries in fresh eager
          // sibling row(s) after the stub while keeping anchor at the stub.
          if (missing.length) {
            const freshRows = buildEagerFoldRows(
              missing,
              node.kind === "row" ? key : undefined,
              foldKey,
              fold,
            );
            for (const freshRow of freshRows) {
              mount(host, freshRow, anchor);
              finish(freshRow);
              touchedRows.add(freshRow);
            }
          }
          anchor = anchorRow!;
          continue;
        }
        if (fold) {
          touchedRows.add(targetRow);
          const existingCount = foldEventCount(fold, targetRow);
          const missingGroups = groupElements(missing);
          const room = Math.max(0, FOLD_MAX - existingCount);
          const fitGroups = missingGroups.slice(0, room);
          const fit = fitGroups.flatMap(g => g.nodes);
          const overflowGroups = missingGroups.slice(room);
          const overflow = overflowGroups.flatMap(g => g.nodes);
          const total = existingCount + fitGroups.length;
          for (const leaf of fit) {
            mount(fold, leaf, null);
            finish(leaf);
          }
          if (fit.length) {
            const shellTo = node.kind === "row" ? shellOf(key).getAttribute("data-to") : null;
            const to = overflow.length === 0 ? (shellTo || lastClock(fit)) : lastClock(fit);
            if (to) targetRow.setAttribute("data-to", to);
            if (!targetRow.getAttribute("data-from")) {
              const from = firstClock(foldMemberElements(fold));
              if (from) targetRow.setAttribute("data-from", from);
            }
            targetRow.setAttribute("data-count", String(total));
          }
          if (overflow.length) {
            const overflowRows = buildEagerFoldRows(
              overflow,
              node.kind === "row" ? key : undefined,
              foldKey,
              fold,
            );
            for (const freshRow of overflowRows) {
              mount(host, freshRow, anchor);
              finish(freshRow);
              touchedRows.add(freshRow);
            }
          }
          const projectedCount = projectedLeafEventCount(leaves);
          const summary = directSummary(fold);
          const summaryProtected = !!summary && (selectionIn(summary) || options.isProtected(summary));
          const serverSummaryMatchesMounted = fit.length === 0 && overflow.length === 0 && total === projectedCount;
          if (fit.length > 0 || (foldKey && !same.has(foldKey) && !serverSummaryMatchesMounted)) {
            if (summaryProtected) {
              if (foldKey) deferred.add(foldKey);
            } else {
              dirtyChrome.add(targetRow);
              ctx.mutations++;
            }
          } else if (foldKey && !same.has(foldKey)) {
            const updated = shellOf(foldKey).querySelector("summary");
            if (summary && updated) merge(foldKey, patchParts(summary, updated, options));
          }
        } else {
          for (const leaf of missing) {
            mount(targetRow, leaf, null);
            finish(leaf);
          }
          if (node.kind === "row" && missing.length) {
            const to = shellOf(key).getAttribute("data-to");
            if (to !== null) targetRow.setAttribute("data-to", to);
          }
        }
        anchor = anchorRow!;
      } else if (missing.length) {
        const fresh = node.kind === "row" ? parse(key) : missing[0]!;
        if (node.kind === "row" && missing.length !== leaves.length) {
          const ids = new Set(missing.map(el => el.getAttribute("data-entry")));
          for (const el of fresh.querySelectorAll(".wb-entry")) {
            if (!ids.has(el.getAttribute("data-entry"))) el.remove();
          }
          if (!firstLeafMissing) {
            for (const child of Array.from(fresh.children)) {
              if (child.classList.contains("owner-input")) child.remove();
            }
          }
          const id = firstMemberId(missing);
          fresh.setAttribute("data-row", id);
          const fold = fresh.querySelector(":scope > .system-run");
          if (fold) {
            fold.setAttribute("data-key", "system:" + id);
            fold.setAttribute("data-history-anchor", id);
            const members = foldMemberElements(fold);
            const from = firstClock(members) || fresh.getAttribute("data-from") || "";
            const to = lastClock(members) || fresh.getAttribute("data-to") || "";
            fresh.setAttribute("data-from", from);
            fresh.setAttribute("data-to", to);
            fresh.setAttribute("data-count", String(foldEventCount(fold, fresh)));
            dirtyChrome.add(fresh);
          }
        }
        mount(host, fresh, anchor);
        finish(fresh);
        touchedRows.add(fresh);
        anchor = fresh;
      }
    }
    coalesceAdjacentFolds(host, touchedRows, dirtyChrome, options, ctx);
    for (const row of dirtyChrome) {
      if (row.parentElement !== host) continue;
      const fold = row.querySelector(":scope > .system-run");
      if (fold && !fold.hasAttribute("data-stub")) {
        updateFoldChrome(fold, row, options);
      }
    }
  } };
}
