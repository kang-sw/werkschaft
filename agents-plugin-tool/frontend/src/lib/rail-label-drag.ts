import {
  parseLabel, planLabelKeyMove, planLabelPlacement,
  type LabelEffect, type LabelEntry, type LabelLayoutOp, type LabelPlacement, type LabelSource, type LabelTarget,
  type LabelViolation,
} from "./rail-label-folders.ts";
import { layoutSchedulerFor } from "./layout-scheduler.ts";

type ServerRows = (box: HTMLElement) => HTMLElement[];
type Line = { ref: HTMLElement; after: boolean };
type PreviewGeometry = { line?: Line; list: HTMLElement | null; button?: HTMLButtonElement };
type PreviewSnapshot = {
  line: { left: number; width: number; top: number } | null;
  button?: DOMRect;
};
type Translate = (key: string, ...args: (string | number)[]) => string;
type Zone = {
  zone?: "before" | "after";
  ref?: string;
  op?: LabelLayoutOp;
  line?: Line;
  refusal?: string;
  transfer?: LabelEffect;
  mark?: HTMLElement;
  anchor?: HTMLElement;
  noop?: boolean;
  preview?: (t: Translate) => string;
};

function id(row: HTMLElement): string { return row.dataset.rid!; }
function stored(row: HTMLElement): string { return row.querySelector<HTMLElement>(".drren")?.dataset.label ?? ""; }

const violationKeys: Record<LabelViolation, string> = {
  "child-slash": "js.label.child-slash",
  "empty-segment": "js.label.empty-segment",
  "padded-segment": "js.label.padded-segment",
  malformed: "js.label.malformed",
  quote: "js.session.label.no_double_quotes",
  "too-long": "js.label.too-long",
};

export function labelViolationText(violation: LabelViolation, t: Translate, label: string, max: number): string {
  const key = violationKeys[violation];
  return violation === "too-long" ? t(key, Array.from(label).length, max) : t(key);
}

function preview(effect: LabelEffect, violation: LabelPlacement["violation"]) {
  return (t: Translate): string => {
    const text = t("js.rail.drag.preview", effect.destinationPath || t("js.rail.drag.root"), effect.label);
    if (!violation) return text;
    return text + "\n" + labelViolationText(violation, t, effect.label, 64);
  };
}

// Only the current gesture owns these references. Cache compact decisions,
// never the planner's candidate lists or projected member arrays.
export function labelDrag(item: HTMLElement, box: HTMLElement, serverRows: ServerRows) {
  if (!box?.matches(".wsbody > .rsessions, .wsbody > .rwt > .rsessions") ||
      box.closest(".rpend, .rrej, .d-pend, .rwt[data-admission]:not([data-admission=admitted])")) return;
  const owner = item.parentElement;
  const rid = id(item), label = stored(item);
  const source: LabelSource = item.closest(".rended, .ended, .archived")
    ? { kind: "restore", rid, label, storedChild: item.querySelector<HTMLElement>(".drgrip")?.dataset.storedChild === "1" }
    : owner?.matches(".rkids") ? { kind: "child", rid, label, parentRid: owner.dataset.parent ?? "" }
      : { kind: "top", rid, label };
  const nodes = serverRows(box);
  const byID = new Map(nodes.map(row => [id(row), row]));
  const rows = nodes.map(row => ({ rid: id(row), label: stored(row) || id(row) }));
  const firstOther = rows.find(row => row.rid !== rid) ?? rows[0];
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
  function resolve(entry: LabelEntry | null): HTMLElement | undefined {
    if (!entry) return;
    return entry.kind === "row" ? byID.get(entry.rid) : headers.get(entry.path);
  }

  function zone(plan: LabelPlacement, active: boolean): Zone {
    const { source, destination, destinationPath, label, op } = plan;
    const effect = { source, destination, destinationPath, label, op };
    const z: Zone = {};
    if (active && (plan.allowed || plan.reason === "label")) z.preview = preview(effect, plan.violation);
    // The keyboard edge case is both disallowed and a no-op.
    if (!plan.allowed) return { ...z, refusal: plan.reason };
    if (plan.noop) return { ...z, noop: true };
    if (op) {
      z.zone = op.after ? "after" : "before";
      z.ref = op.after ?? op.before;
      z.op = op;
    }
    if (active) z.transfer = effect;
    const boundary = plan.boundary;
    if (op && !boundary) return { refusal: "unrepresentable" };
    if (boundary && (op || destination === "root")) {
      // A collapsed destination has a real container, but no visible
      // insertion slot. The server reference can itself be a hidden member.
      if (boundary.container) z.mark = resolve(boundary.container);
      else {
        const next = resolve(boundary.after), previous = resolve(boundary.before);
        const edge = next ?? previous ?? (active ? visible[0] : visible.at(-1));
        if (!edge) return { refusal: "missing-reference" };
        z.line = { ref: edge, after: !next && (!!previous || !active) };
      }
    }
    return z;
  }

  function key(direction: -1 | 1): Zone {
    return zone(planLabelKeyMove(rows, rid, direction, closed), false);
  }

  function placement(target: LabelTarget, mark?: HTMLElement): Zone {
    const key = JSON.stringify(target);
    let z = cache.get(key);
    if (!z) {
      z = zone(planLabelPlacement(rows, source, target, closed), source.kind !== "restore");
      if (target.kind === "row") z.anchor = byID.get(target.rid);
      if (target.kind === "root" && target.beforeRid) z.anchor = byID.get(target.beforeRid);
      cache.set(key, z);
    }
    return mark && !z.mark ? { ...z, mark } : z;
  }

  // A row ID comes from the ownership hit test. Blank areas have their own
  // meaning and must never borrow a nearby row's folder or ordering slot.
  function place(over: HTMLElement | string, after = false): Zone {
    if (typeof over === "string") return placement({ kind: "row", rid: over, after });
    if (over.closest(".rended, .rfh, .rfpop, .ended, .archived")) return { refusal: "ended" };
    if (over.closest(".rpend, .rrej, .d-pend, .rwt[data-admission]:not([data-admission=admitted])")) return { refusal: "group" };
    if (over.closest(".rws") !== box.closest(".rws")) return { refusal: "workspace" };
    const wt = over.closest(".rwt");
    if (wt && wt !== box.closest(".rwt")) return { refusal: "group" };
    const section = over.closest(".rsessions");
    if (section && section !== box) return { refusal: "group" };
    if (over.closest(".rlabel-root")) return placement({ kind: "root", beforeRid: firstOther?.rid }, button);
    const folder = over.closest<HTMLElement>("[data-folder-path]");
    if (folder) return placement({ kind: "folder", path: folder.dataset.folderPath! }, folder);
    const bar = over.closest<HTMLElement>(".wthd, .wsbar");
    if (bar) return placement({ kind: "header" }, bar);
    if (over.matches(".rsessions, .wsbody, .rwt, .rws, .rkids")) return placement({ kind: "background" }, box);
    return { refusal: "hidden-target" };
  }

  function restore(target: HTMLElement | null, after: boolean): Zone {
    const row = target?.closest(".rkids")?.previousElementSibling as HTMLElement | null;
    const ref = row || target || (after ? visible.at(-1) : visible[0]);
    if (!ref) return { refusal: "missing-reference" };
    const path = ref.dataset.folderPath;
    const refID = path ? firstMember.get(path) : id(ref);
    if (!refID) return { refusal: path ? "missing-folder" : "missing-reference" };
    return placement(row || after ? { kind: "root", afterRid: refID } : { kind: "root", beforeRid: refID });
  }

  const scheduler = layoutSchedulerFor(item.ownerDocument.defaultView);
  const job = { owner: "rail-label-drag", key: "preview" };
  let button: HTMLButtonElement | undefined;
  let observer: MutationObserver | undefined;
  function stale(z?: Zone): string {
    if (!item.isConnected || item.parentElement !== owner || id(item) !== rid || stored(item) !== label) return "missing-source";
    if (!box.isConnected || (button && button.parentElement !== box)) return "missing-reference";
    if (z?.ref && (byID.get(z.ref)?.parentElement !== box || byID.get(z.ref)?.dataset.rid !== z.ref)) return "missing-reference";
    if (z?.anchor && z.anchor.parentElement !== box) return "missing-reference";
    if (z?.line && !z.line.ref.isConnected) return "missing-reference";
    if (z?.mark && !z.mark.isConnected) return "hidden-target";
    return "";
  }
  const events = new AbortController();
  function mountRoot(title: string, selected: () => Zone | undefined, lost: (reason: string) => void): HTMLButtonElement {
    button = box.ownerDocument.createElement("button");
    button.type = "button";
    button.className = "rlabel-root";
    button.title = title;
    button.setAttribute("aria-label", title);
    button.textContent = "↥";
    box.append(button);
    observer = new MutationObserver(() => {
      const reason = stale(selected());
      if (reason) lost(reason);
    });
    observer.observe(box.closest(".rail") ?? box, { childList: true, subtree: true });
    box.ownerDocument.addEventListener("visibilitychange", () => {
      if (box.ownerDocument.hidden) lost("");
    }, { signal: events.signal });
    return button;
  }
  // Native button activation covers Enter, Space, click and assistive tech.
  // Blur releases the preview without stealing focus back from the next target.
  function focusRoot(title: string, origin: HTMLElement, done: (drop: Zone | null, reason: string) => void) {
    const root = mountRoot(title, () => z, reason => finish(false, reason));
    const z = place(root);
    function finish(commit: boolean, why = "", leave = false): void {
      const reason = why || stale(z);
      dispose();
      if (!leave && origin.isConnected) origin.focus();
      done(commit && !reason ? z : null, reason);
    }
    const options = { signal: events.signal };
    root.addEventListener("click", () => finish(true), options);
    root.addEventListener("blur", () => finish(false, "", true), options);
    root.addEventListener("keydown", event => {
      if (event.key !== "Escape") return;
      event.preventDefault();
      event.stopPropagation();
      finish(false);
    }, options);
    root.focus();
    if (events.signal.aborted) return;
    if (box.ownerDocument.activeElement !== root) { finish(false, "hidden-target"); return; }
    return { root, z };
  }
  function draw({ line, list, button }: PreviewGeometry, paint: (snapshot: PreviewSnapshot) => void): void {
    if (!scheduler) return;
    scheduler.readPhase(() => {
      const snapshot: PreviewSnapshot = { line: null, button: button?.getBoundingClientRect() };
      if (line) {
        const { ref, after } = line;
        const rect = ref.getBoundingClientRect();
        let edge = after ? rect.bottom : rect.top;
        const kids = ref.nextElementSibling;
        if (after && kids?.classList.contains("rkids") && !ref.classList.contains("kcol")) {
          edge = Math.max(edge, kids.getBoundingClientRect().bottom);
        }
        const bounds = list?.getBoundingClientRect();
        let top = Math.round(edge - 1);
        if (bounds) top = Math.max(Math.round(bounds.top), Math.min(Math.round(bounds.bottom) - 2, top));
        snapshot.line = { left: rect.left, width: rect.width, top };
      }
      scheduler.writePhase(() => paint(snapshot), job);
    }, job);
  }
  function dispose(): void {
    events.abort();
    observer?.disconnect();
    scheduler?.cancelOwner(job.owner);
    button?.remove();
    button = undefined;
    cache.clear();
  }
  return { key, place, restore, nodes, visible, mountRoot, focusRoot, draw, stale, dispose };
}
