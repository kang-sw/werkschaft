import { assembleNode } from "./assemble.ts";
import { parseSanitizedHTML } from "./insert.ts";
import type { PatchTopicOptions } from "./patch-inspect.ts";
import { currentPanel, transferPanel, type MorphContext, type PanelVersion } from "./patch-morph.ts";
import { patchEntryDerived, patchParts } from "./patch-parts.ts";
import type { FragmentLookup } from "./state.ts";
import type { TopicProjection } from "./types.ts";

const sequence = (id: string) => /^e[1-9]\d*$/.test(id) ? Number(id.slice(1)) : 0;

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
          for (const id of (child.getAttribute("data-entries") ?? "").split(" ")) if (id) absent.add(id);
          for (const member of child.children) if (!register(member)) return null;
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
      if (row && !row.querySelector("[data-entry]")) row.remove();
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
      if (same.has(key)) {
        if (row?.parentElement === host) anchor = row;
        continue;
      }
      const leaves: string[] = [];
      function collect(k: string) {
        const n = next.nodes[k]!;
        if (n.kind === "row" || n.kind === "fold") n.children?.forEach(collect);
        else if (n.kind !== "input") leaves.push(k);
      }
      collect(key);
      const missing: Element[] = [];
      for (const leaf of leaves) {
        if (guarded.has(leaf)) { deferred.add(leaf); continue; }
        if (blocked.has(leaf) || retiring.has(leaf) || absent.has(leaf)) continue;
        if (same.has(leaf)) continue;
        const fresh = parse(leaf), id = fresh.getAttribute("data-entry")!;
        if (absent.has(id)) continue;
        const old = entries.get(id);
        if (!old) { missing.push(fresh); continue; }
        if (old.classList.contains("wb-pair-reply") && fresh.classList.contains("wb-entry")) {
          if (options.isProtected(old)) deferred.add(leaf);
          else missing.push(fresh);
          continue;
        }
        if (fresh.hasAttribute("data-reply-entry")) pair(old, fresh, leaf);
        merge(leaf, patchEntryDerived(old, fresh, options));
      }
      if (row && row.parentElement === host) {
        const fold = row.querySelector(":scope > .system-run");
        for (const leaf of missing) {
          mount(fold ?? row, leaf, null);
          finish(leaf);
        }
        if (node.kind === "row" && missing.length) {
          const to = shellOf(key).getAttribute("data-to");
          if (to !== null) row.setAttribute("data-to", to);
          // The range loader can have merged an older prefix into this
          // row. Its count must include members outside the current tail.
          if (fold) {
            const total = Array.from(fold.children).filter(el => sequence(el.getAttribute("data-entry") ?? "")).length;
            row.setAttribute("data-count", String(total));
          }
        }
        const foldKey = node.children?.find(k => next.nodes[k]?.kind === "fold");
        if (fold && foldKey && !same.has(foldKey)) {
          const summary = fold.querySelector("summary"), updated = shellOf(foldKey).querySelector("summary");
          if (summary && updated) merge(foldKey, patchParts(summary, updated, options));
        }
        anchor = row;
      } else if (missing.length) {
        const fresh = node.kind === "row" ? parse(key) : missing[0]!;
        if (node.kind === "row" && missing.length !== leaves.length) {
          const ids = new Set(missing.map(el => el.getAttribute("data-entry")));
          for (const el of fresh.querySelectorAll(".wb-entry")) {
            if (!ids.has(el.getAttribute("data-entry"))) el.remove();
          }
          const id = missing[0]!.getAttribute("data-entry")!;
          fresh.setAttribute("data-row", id);
          const fold = fresh.querySelector(":scope > .system-run");
          if (fold) {
            fold.setAttribute("data-key", "system:" + id);
            fold.setAttribute("data-history-anchor", id);
            fresh.setAttribute("data-count", String(missing.length));
          }
        }
        mount(host, fresh, anchor);
        finish(fresh);
        anchor = fresh;
      }
    }
  } };
}
