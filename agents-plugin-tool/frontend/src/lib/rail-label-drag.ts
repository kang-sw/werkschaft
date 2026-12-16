import {
  parseLabel, planLabelDestination, planLabelKeyMove, planLabelPlacement,
  type LabelEntry, type LabelLayoutOp, type LabelPlacement, type PlacementTarget,
} from "./rail-label-folders.ts";
import type { RailLabelTransferRequest } from "./rail-label-transfer.ts";

type ServerRows = (box: HTMLElement) => HTMLElement[];
type Line = { ref: HTMLElement; after: boolean };
type Zone = {
  zone?: "before" | "after";
  ref?: string;
  op?: LabelLayoutOp;
  line?: Line;
  refusal?: string;
  transfer?: RailLabelTransferRequest;
  mark?: HTMLElement;
  noop?: boolean;
  error?: string;
};

function id(row: HTMLElement): string { return row.dataset.rid!; }
function stored(row: HTMLElement): string { return row.querySelector<HTMLElement>(".drren")?.dataset.label ?? ""; }

// Only the current gesture owns these references. A keyed replacement starts
// a new snapshot. Cache compact decisions, never the planner's candidate lists.
export function labelDrag(item: HTMLElement, box: HTMLElement, serverRows: ServerRows) {
  if (!box?.matches(".wsbody > .rsessions, .wsbody > .rwt > .rsessions") ||
      box.closest(".rpend, .rrej, .d-pend, .rwt[data-admission]:not([data-admission=admitted])")) return;
  const parentRid = item.parentElement?.dataset.parent;
  const source = { rid: id(item), label: stored(item), isChild: !!parentRid };
  const foldered = parseLabel(source.label).foldered;
  const nodes = serverRows(box);
  const byID = new Map(nodes.map(row => [id(row), row]));
  const rows = nodes.map(row => ({ rid: id(row), label: stored(row) || id(row) }));
  const firstMember = new Map<string, string>();
  for (const row of rows) {
    let path = parseLabel(row.label).path;
    while (path && !firstMember.has(path)) {
      firstMember.set(path, row.rid);
      path = path.slice(0, Math.max(0, path.lastIndexOf("/")));
    }
  }
  const headers = new Map<string, HTMLElement>();
  const closed = new Set<string>();
  const visible: HTMLElement[] = [];
  for (const node of box.children) {
    if (!(node instanceof HTMLElement)) continue;
    const path = node.dataset.folderPath;
    if (path) {
      headers.set(path, node);
      if (node.getAttribute("aria-expanded") === "false") closed.add(path);
    } else if (!byID.has(id(node))) continue;
    if (!node.classList.contains("rlabel-hidden")) visible.push(node);
  }
  const cache = new Map<string, Zone>();
  function memo(key: string, make: () => Zone): Zone {
    const cached = cache.get(key);
    if (cached) return cached;
    const zone = make();
    cache.set(key, zone);
    return zone;
  }
  function resolve(entry: LabelEntry | null): HTMLElement | undefined {
    if (!entry) return;
    return entry.kind === "row" ? byID.get(entry.rid) : headers.get(entry.path);
  }
  function zone(plan: LabelPlacement): Zone {
    if (plan.noop) return { noop: true };
    if (!plan.allowed || !plan.op || !plan.boundary) return { refusal: "level" };
    const { before, after, container } = plan.boundary;
    // A restore can add a new header at the very end of the section.
    const next = resolve(after), edge = next ?? resolve(before) ?? visible.at(-1);
    return {
      noop: false, zone: plan.op.after ? "after" : "before", ref: plan.op.after ?? plan.op.before, op: plan.op,
      line: edge && !container ? { ref: edge, after: !next } : undefined,
      mark: resolve(container),
    };
  }

  function key(direction: -1 | 1): Zone | null {
    const z = zone(planLabelKeyMove(rows, source.rid, direction, closed));
    return z.noop ? null : z;
  }

  function placement(target: PlacementTarget, restoring = false): Zone {
    return memo(JSON.stringify([target, restoring]), () => {
      const moving = restoring ? { ...source, isChild: true } : source;
      const z = zone(planLabelPlacement(rows, moving, target, closed));
      if (restoring && z.op) z.op.op = item.querySelector<HTMLElement>(".drgrip")?.dataset.storedChild ? "detach" : "move";
      return z;
    });
  }

  function reorder(ref: string, after: boolean): Zone | undefined {
    if (!byID.has(ref)) return;
    return placement({ kind: "row", rid: ref, after });
  }

  // Search only visible units, including collapsed headers. Geometry stays
  // live across auto-scroll, without laying out every peer on each move.
  function nearest(y: number): { node: HTMLElement; after: boolean } | undefined {
    let lo = 0, hi = visible.length;
    while (lo < hi) {
      const i = (lo + hi) >>> 1;
      const rect = visible[i]!.getBoundingClientRect();
      if (y < rect.top + rect.height / 2) hi = i;
      else lo = i + 1;
    }
    const node = visible[Math.min(lo, visible.length - 1)];
    if (node) return { node, after: lo === visible.length };
  }

  function destination(over: HTMLElement, y: number): Zone | undefined {
    const header = over.closest<HTMLElement>(".rlabel-folder");
    const bar = over.closest<HTMLElement>(".wthd, .wsbar");
    const group = box.closest(".rwt, .rws");
    if (over.closest(".rended, .rfh, .rpend, .rrej, .d-pend")) return { noop: true };
    if (over.closest(".rwt, .rws") !== group) return header ? { refusal: "group" } : undefined;
    const path = header?.dataset.folderPath ?? "";
    if (!path && !parentRid && !foldered) return;
    if (!header && !bar && !over.matches(".rsessions, .wsbody, .rwt, .rws, .rkids")) return;
    const gap = parentRid && !bar && !path ? nearest(y) : undefined;
    const ref = gap?.node;
    let hint: { parentRid?: string; beforeRid?: string } = { parentRid };
    if (ref) {
      const first = ref.dataset.folderPath ? firstMember.get(ref.dataset.folderPath) : id(ref);
      hint = gap?.after ? { parentRid: first } : { beforeRid: first };
    }
    return memo(JSON.stringify(["destination", path, hint, !!bar]), () => {
      const plan = planLabelDestination(rows, source, path, hint, closed);
      if (plan.noop) return { noop: true };
      if (!plan.allowed) return plan.reason === "label" ? { error: plan.label } : { refusal: "level" };
      const transfer = { ...source, destinationPath: path, placement: plan.op, parentRid };
      return { transfer, mark: header ?? bar ?? box, line: gap ? zone(plan).line : undefined };
    });
  }

  function background(y: number): Zone {
    const hit = nearest(y);
    if (!hit) return { noop: true };
    const path = hit.node.dataset.folderPath;
    return placement(path ? { kind: "folder", path, after: hit.after } :
      { kind: "row", rid: id(hit.node), after: hit.after });
  }

  function restore(target: HTMLElement | null, after: boolean): Zone {
    const row = target?.closest(".rkids")?.previousElementSibling as HTMLElement | null;
    const ref = row || target || (after ? visible.at(-1) : visible[0]);
    if (!ref) return { noop: true };
    const path = ref.dataset.folderPath;
    const refID = path ? firstMember.get(path) : id(ref);
    if (!refID) return { refusal: "level" };
    // A restored row can introduce an entirely new header. Root placement
    // computes its actual projected boundary even when that happens.
    return placement(row || after ? { kind: "root", parentRid: refID } : { kind: "root", beforeRid: refID }, true);
  }

  return { key, reorder, destination, background, restore, nodes, visible };
}
