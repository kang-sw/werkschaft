import { labelFolderDisclosure, labelViolation, parseLabel, projectLabelFolders } from "./rail-label-folders.ts";
import { labelDrag, labelViolationText } from "./rail-label-drag.ts";
import { commitLabelDrop } from "./rail-label-commit.ts";

// Direct children are the drop and focus targets. Only admitted worktrees
// and plain workspace lists participate, never the nested .rended lists.
const boxes = ".wsbody > .rsessions, .wsbody > .rwt > .rsessions";
const folder = "button.rlabel-folder[data-folder-path]";
const active = ".rs[data-rid]:not(.ended, .archived)";
const hidden = "rlabel-hidden";

interface Rail {
  fullName(row: HTMLElement): string;
  foldedLabels(box: HTMLElement): Iterable<string>;
  groupKey(box: HTMLElement): string;
  wtRollup(root: HTMLElement, header: HTMLElement, rows: HTMLElement[]): void;
}

declare global {
  interface Window {
    WsLabelFolders?: ReturnType<typeof createView>;
  }
}

function id(row: HTMLElement): string { return row.dataset.rid!; }

function display(node: HTMLElement, depth: number, hide: boolean): void {
  node.classList.toggle(hidden, hide);
  const indent = depth ? String(depth) : "";
  if (node.style.getPropertyValue("--label-depth") !== indent) node.style.setProperty("--label-depth", indent);
}

function showName(row: HTMLElement, name: string, full: string): void {
  const title = row.querySelector<HTMLElement>(".rl .rid");
  if (!title) return;
  if (title.textContent !== name) title.textContent = name;
  if (name !== full && title.title !== full) title.title = full;
}

function makeHeader(doc: Document, path: string): HTMLButtonElement {
  const button = doc.createElement("button");
  button.className = "rlabel-folder";
  button.type = "button";
  button.dataset.folderPath = path;
  button.title = path + "/";
  button.setAttribute("aria-label", button.title);
  const label = doc.createElement("span");
  label.className = "rlabel-name";
  label.textContent = path.slice(path.lastIndexOf("/") + 1) + "/";
  const slot = doc.createElement("span");
  slot.className = "wt-rollup";
  button.append(label, slot);
  return button;
}

function createView(rail: Rail, win: Window) {
  // Only IDs survive a projection. Replacing a keyed row never invalidates
  // its slot and releasing a section releases all of its ordering state.
  const order = new WeakMap<HTMLElement, string[]>();
  const volatile = new WeakMap<HTMLElement, string | null>();
  let current = "";

  function serverRows(box: HTMLElement): HTMLElement[] {
    const rows = new Map(Array.from(box.querySelectorAll<HTMLElement>(":scope > " + active), row => [id(row), row]));
    const sorted: HTMLElement[] = [];
    for (const key of order.get(box) ?? []) {
      const row = rows.get(key);
      if (row) { sorted.push(row); rows.delete(key); }
    }
    return sorted.concat([...rows.values()]);
  }

  function reconcile(root: HTMLElement, ids: string[]): void {
    const rank = new Map(ids.map((key, i) => [key, i]));
    for (const box of root.querySelectorAll<HTMLElement>(boxes)) {
      const keys = Array.from(box.querySelectorAll<HTMLElement>(":scope > " + active), id);
      order.set(box, keys.sort((a, b) => rank.get(a)! - rank.get(b)!));
    }
  }

  // Capture the two lists before moveRow changes ownership. A child carries
  // its full label verbatim until detached. railMarks projects after move/undo.
  function prepareMove(item: HTMLElement, ref: HTMLElement, zone: string): () => void {
    const from = item.parentElement!, to = ref.parentElement!;
    const before = new Map<HTMLElement, string[]>();
    for (const box of new Set([from, to])) {
      if (!box.matches(boxes)) continue;
      const keys = serverRows(box).map(id);
      before.set(box, keys);
      const next = keys.filter(key => key !== id(item));
      if (box === to && zone !== "child") next.splice(next.indexOf(id(ref)) + Number(zone === "after"), 0, id(item));
      order.set(box, next);
    }
    function flatten(): void {
      display(item, 0, false);
      const name = rail.fullName(item);
      showName(item, name, name);
    }
    if (zone === "child" || to.matches(".rkids")) flatten();
    return () => {
      for (const [box, keys] of before) order.set(box, keys);
      if (from.matches(".rkids")) flatten();
    };
  }

  function disclosure(box: HTMLElement) {
    return labelFolderDisclosure({
      load(key) {
        if (volatile.has(box)) return volatile.get(box);
        try { return win.localStorage.getItem(key); } catch { return null; }
      },
      save(key, value) {
        try {
          if (value === null) win.localStorage.removeItem(key);
          else win.localStorage.setItem(key, value);
          volatile.delete(box);
        } catch {
          // A blocked storage API should only cost persistence.
          volatile.set(box, value);
        }
      },
    }, rail.groupKey(box));
  }

  function openPath(box: HTMLElement, path: string): void {
    const state = disclosure(box);
    for (const key of state.list()) {
      if (path === key || path.startsWith(key + "/")) state.put(key, false);
    }
  }

  // Cold slots belong to this list only. Once a popup has opened, the
  // same labels live on direct rows of the corresponding hidden source.
  function* inactiveLabels(box: HTMLElement): Iterable<string> {
    yield* rail.foldedLabels(box);
    const members = ':scope > .rended:is([data-k="arch"], [data-k="del"]) > .rsessions > .rs';
    for (const row of box.querySelectorAll<HTMLElement>(members)) yield rail.fullName(row);
  }

  function render(box: HTMLElement, currentID: string): string {
    const rows = serverRows(box);
    order.set(box, rows.map(id));
    const byID = new Map(rows.map(row => [id(row), row]));
    const kids = new Map(Array.from(box.querySelectorAll<HTMLElement>(":scope > .rkids[data-parent]"),
      node => [node.dataset.parent!, node]));
    const headers = new Map(Array.from(box.querySelectorAll<HTMLButtonElement>(":scope > " + folder),
      node => [node.dataset.folderPath!, node]));
    const labels = rows.map(row => ({ rid: id(row), label: rail.fullName(row) }));
    let selected = "";
    if (currentID) {
      const parent = box.querySelector<HTMLElement>(":scope > .rkids > .rs.cur")?.parentElement?.dataset.parent;
      const row = byID.get(currentID) ?? byID.get(parent ?? "");
      if (row) {
        const path = parseLabel(rail.fullName(row)).path;
        selected = JSON.stringify([currentID, rail.groupKey(box), path]);
        if (path && selected !== current) openPath(box, path);
      }
    }
    const state = disclosure(box);
    const missing = new Set(state.list());
    const entries = projectLabelFolders(labels, missing);
    const paths = new Set<string>();
    for (const entry of entries) {
      if (entry.kind !== "folder") continue;
      paths.add(entry.path);
      missing.delete(entry.path);
    }
    for (const [path, node] of headers) if (!paths.has(path)) node.remove();
    if (missing.size) {
      for (const label of inactiveLabels(box)) {
        let path = parseLabel(label).path;
        while (path) {
          if (missing.delete(path)) paths.add(path);
          path = path.substring(0, path.lastIndexOf("/"));
        }
        if (!missing.size) break;
      }
      if (missing.size) state.prune(paths);
    }
    let cursor = box.firstElementChild;
    function place(node: HTMLElement): void {
      if (node === cursor) cursor = node.nextElementSibling;
      else if (node.parentElement === box && box.moveBefore) box.moveBefore(node, cursor);
      else box.insertBefore(node, cursor);
    }
    for (const entry of entries) {
      if (entry.kind === "row") {
        const row = byID.get(entry.rid)!;
        place(row);
        display(row, entry.depth, entry.hidden);
        showName(row, entry.name, entry.label);
        const children = kids.get(entry.rid);
        if (children) {
          place(children);
          display(children, entry.depth, entry.hidden);
        }
        continue;
      }
      const header = headers.get(entry.path) ?? makeHeader(box.ownerDocument, entry.path);
      place(header);
      display(header, entry.depth, entry.hidden);
      const expanded = String(!entry.collapsed);
      if (header.getAttribute("aria-expanded") !== expanded) header.setAttribute("aria-expanded", expanded);
      if (entry.collapsed) {
        // Count actual ownership rows exactly once, never a nested summary.
        const members: HTMLElement[] = [];
        for (const key of entry.members) {
          members.push(byID.get(key)!);
          const children = kids.get(key);
          if (children) members.push(...children.querySelectorAll<HTMLElement>(":scope > " + active));
        }
        rail.wtRollup(box, header, members);
      }
    }
    return selected;
  }

  function project(root: HTMLElement, currentID: string): void {
    let selected = "";
    for (const box of root.querySelectorAll<HTMLElement>(boxes)) selected = render(box, currentID) || selected;
    current = selected;
  }

  function reveal(row: HTMLElement): void {
    const children = row.closest<HTMLElement>(".rkids");
    const owner = children ? children.previousElementSibling as HTMLElement | null : row;
    const box = owner?.parentElement;
    if (!owner || !box?.matches(boxes) || !owner.classList.contains(hidden)) return;
    openPath(box, parseLabel(rail.fullName(owner)).path);
    render(box, "");
  }

  function toggle(header: HTMLElement): void {
    const box = header.parentElement!;
    disclosure(box).toggle(header.dataset.folderPath!);
    render(box, "");
  }

  function drag(item: HTMLElement, box: HTMLElement) {
    return labelDrag(item, box, serverRows);
  }

  return { serverRows, reconcile, prepareMove, project, reveal, toggle, drag, commitLabelDrop, labelViolation, labelViolationText };
}

export function mountLabelFolders(doc: Document, win: Window): void {
  const root = doc.getElementById("r-rail");
  const rail = (win as Window & { WsRail?: Rail }).WsRail;
  if (!root || !rail || win.WsLabelFolders) return;
  const view = win.WsLabelFolders = createView(rail, win);
  function click(event: MouseEvent): void {
    const button = event.target instanceof Element && event.target.closest<HTMLElement>(folder);
    if (button) view.toggle(button);
  }
  // Enter and Space are native button activation. Mirror the parent-row
  // disclosure shortcuts without stealing modified keys from the rail.
  function keydown(event: KeyboardEvent): void {
    if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey || event.isComposing) return;
    if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
    const button = event.target;
    if (!(button instanceof HTMLElement) || !button.matches(folder)) return;
    event.preventDefault();
    if (button.getAttribute("aria-expanded") !== String(event.key === "ArrowRight")) view.toggle(button);
  }
  function dispose(event: PageTransitionEvent): void {
    if (event.persisted) return;
    root!.removeEventListener("click", click);
    root!.removeEventListener("keydown", keydown);
    win.removeEventListener("pagehide", dispose);
    delete win.WsLabelFolders;
  }
  root.addEventListener("click", click);
  root.addEventListener("keydown", keydown);
  win.addEventListener("pagehide", dispose);
  view.project(root, root.querySelector<HTMLElement>(".rs.cur")?.dataset.rid ?? "");
}
