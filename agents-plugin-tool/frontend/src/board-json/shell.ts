import { insertBeforeHTML, parseSanitizedHTML, replaceNodeHTML, type HydrateFn } from "./insert.ts";

interface ShellRoot {
  readonly key: string;
  readonly html: string;
}

/** Compare canonical shell bytes, never client-mutated controls or lazy content. */
export function shellChanges<T extends ShellRoot>(previous: readonly T[], next: readonly T[]): {
  changed: T[];
  removed: T[];
} {
  const before = new Map(previous.map(node => [node.key, node.html]));
  const after = new Set(next.map(node => node.key));
  return {
    changed: next.filter(node => before.get(node.key) !== node.html),
    removed: previous.filter(node => !after.has(node.key)),
  };
}

function shellKey(node: Element): string | null {
  if (node.matches("template[data-history-topic]")) return "history:" + node.getAttribute("data-history-topic");
  if (node.matches("template[data-history-images]")) return "history-images";
  if (node.matches("button.closed-more")) return "closed";
  if (node.matches(".reply")) return "reply";
  return null;
}

/**
 * Patch only shell-owned roots. Topics, hydrated history and fetched closed
 * pages are outside this ownership boundary and are never parsed or moved.
 */
export function patchBoardShell(
  root: Element,
  previousHTML: string,
  nextHTML: string,
  hydrate?: HydrateFn,
  closedLabel?: (count: number) => string,
  jumped?: Readonly<Record<string, boolean>>,
): boolean {
  if (previousHTML === nextHTML && !jumped) return true;
  function read(html: string) {
    return Array.from(parseSanitizedHTML(root.ownerDocument, html).children).map(node => ({
      key: shellKey(node), html: node.outerHTML, node,
    }));
  }
  const before = read(previousHTML), after = read(nextHTML);
  if (before.concat(after).some(node => node.key === null)) return false;
  const previous = before.map(node => ({ ...node, key: node.key! }));
  const next = after.map(node => ({ ...node, key: node.key! }));
  const changes = shellChanges(previous, next);
  // A promotion or shift can change the fetched prefix with identical
  // shell bytes. Jumped-to topics ahead of the cursor consume no slots.
  const closed = jumped && next.find(entry => entry.key === "closed");
  if (closed && !changes.changed.includes(closed)) changes.changed.push(closed);
  const live = new Map(Array.from(root.children).map(node => [shellKey(node), node]));
  for (const entry of changes.removed) live.get(entry.key)?.remove();
  for (const entry of changes.changed) {
    const old = live.get(entry.key);
    if (old && entry.key === "history-images") {
      for (const name of ["data-history-images", "data-board-incarnation"]) {
        const value = entry.node.getAttribute(name);
        if (value === null) old.removeAttribute(name);
        else old.setAttribute(name, value);
      }
      continue;
    }
    // A closed-more root becomes a nested fetched page after pagination. Keep
    // the committed prefix and advance its tail relative to the new cap.
    const pages = entry.key === "closed" ? Array.from(root.children).filter(node => node.matches(".closed-page")) : [];
    if (pages.length) {
      const page = pages[pages.length - 1]!;
      const seen = new Set<string>();
      for (const prefix of pages) {
        for (const slot of prefix.querySelectorAll("section.topic[data-topic], .closed-slot[data-slot], [data-overview-target-topic]")) {
          const name = slot.getAttribute("data-topic") ?? slot.getAttribute("data-slot") ?? slot.getAttribute("data-overview-target-topic");
          if (name && !jumped?.[name]) seen.add(name);
        }
      }
      const count = seen.size;
      let tail = old ?? page.querySelector("button.closed-more");
      if (!tail) tail = insertBeforeHTML(page, null, entry.html, hydrate)[0]!;
      tail.setAttribute("data-closed-next", String(Number(entry.node.getAttribute("data-closed-next")) + count));
      const remaining = Math.max(0, Number(entry.node.getAttribute("data-closed-more")) - count);
      tail.setAttribute("data-closed-more", String(remaining));
      if (closedLabel) tail.textContent = closedLabel(remaining);
      if (!remaining) tail.remove();
      continue;
    }
    if (old) {
      const inserted = replaceNodeHTML(old, entry.html, hydrate, roots => {
        // The reply controls hold local selection, checkbox and form bindings.
        // Keep their identity while the shell's count/visibility changes.
        if (entry.key !== "reply") return;
        for (const id of ["reply-text", "reply-copy", "reply-hint", "ack-all"]) {
          const retained = old.querySelector('[id="' + id + '"]');
          const placeholder = roots[0]?.querySelector('[id="' + id + '"]');
          if (retained && placeholder) placeholder.replaceWith(retained);
        }
      });
      if (inserted[0]) live.set(entry.key, inserted[0]);
    } else {
      const following = next.slice(next.indexOf(entry) + 1).map(node => live.get(node.key)).find(node => node?.parentNode === root);
      const roots = insertBeforeHTML(root, following ?? null, entry.html, hydrate);
      if (roots[0]) live.set(entry.key, roots[0]);
    }
  }
  return true;
}
