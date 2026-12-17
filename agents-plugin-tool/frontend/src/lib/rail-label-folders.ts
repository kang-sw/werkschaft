/** Slash folders are a projection of top-level labels, never ownership. */
export interface ParsedLabel {
  label: string;
  path: string;
  leaf: string;
  segments: string[];
  foldered: boolean;
}

export function parseLabel(label: string): ParsedLabel {
  const parts = label.split("/");
  const foldered = parts.length > 1 && parts.every(part => part !== "" && part.trim() === part);
  return {
    label, foldered,
    path: foldered ? parts.slice(0, -1).join("/") : "",
    leaf: foldered ? parts[parts.length - 1]! : label,
    segments: foldered ? parts : [label],
  };
}

function validPath(path: string): boolean {
  return path === "" || path.split("/").every(part => part !== "" && part.trim() === part);
}

/** Root strips valid prefixes even for detached children; folder detaches preserve their verbatim label. */
export function moveLabel(label: string, destinationPath: string, isChild: boolean): string {
  if (!validPath(destinationPath)) throw new Error("Invalid folder path");
  const leaf = destinationPath && isChild ? label : parseLabel(label).leaf;
  return destinationPath ? destinationPath + "/" + leaf : leaf;
}

export interface LabelRow { rid: string; label: string }
export interface FolderEntry {
  kind: "folder";
  path: string;
  depth: number;
  hidden: boolean;
  collapsed: boolean;
  /** All descendant IDs, in server order, including hidden descendants. */
  members: string[];
}
export interface LabelRowEntry extends LabelRow {
  kind: "row";
  path: string;
  name: string;
  depth: number;
  hidden: boolean;
}
export type LabelEntry = FolderEntry | LabelRowEntry;

interface FolderNode {
  path: string;
  children: Array<FolderNode | LabelRowEntry>;
  folders: Map<string, FolderNode>;
  members: string[];
}

/** Input contains top-level ownership units only, in authoritative server order. */
export function projectLabelFolders(rows: readonly LabelRow[], collapsed: ReadonlySet<string> = new Set()): LabelEntry[] {
  const root: FolderNode = { path: "", children: [], folders: new Map(), members: [] };
  for (const row of rows) {
    const parsed = parseLabel(row.label);
    let node = root;
    const parts = parsed.foldered ? parsed.segments.slice(0, -1) : [];
    for (const part of parts) {
      let child = node.folders.get(part);
      if (!child) {
        child = { path: node.path ? node.path + "/" + part : part, children: [], folders: new Map(), members: [] };
        node.folders.set(part, child);
        node.children.push(child);
      }
      child.members.push(row.rid);
      node = child;
    }
    node.children.push({ kind: "row", ...row, path: parsed.path, name: parsed.leaf, depth: parts.length, hidden: false });
  }
  const out: LabelEntry[] = [];
  function flatten(node: FolderNode, depth: number, hidden: boolean): void {
    for (const child of node.children) {
      if ("kind" in child) out.push({ ...child, hidden });
      else {
        const closed = collapsed.has(child.path);
        out.push({ kind: "folder", path: child.path, depth, hidden, collapsed: closed, members: child.members });
        flatten(child, depth + 1, hidden || closed);
      }
    }
  }
  flatten(root, 0, false);
  return out;
}

/** Same nonthrowing adapter contract as the existing rail disclosure stores. */
export interface DisclosureStore {
  load(key: string): string | null | undefined;
  save(key: string, value: string | null): unknown;
}
export function folderDisclosureKey(groupKey: string): string {
  return "ws.dashboard.railfolders." + JSON.stringify(groupKey);
}
export function labelFolderDisclosure(store: DisclosureStore, groupKey: string) {
  const key = folderDisclosureKey(groupKey);
  function list(): string[] {
    try {
      const value: unknown = JSON.parse(store.load(key) || "[]");
      return Array.isArray(value) ? [...new Set(value.filter((v): v is string => typeof v === "string" && v !== "" && validPath(v)))] : [];
    } catch { return []; }
  }
  function save(paths: string[]): void { store.save(key, paths.length ? JSON.stringify(paths) : null); }
  function put(path: string, closed: boolean): void {
    if (!path || !validPath(path)) return;
    const paths = list(), next = paths.filter(p => p !== path);
    if (closed) next.push(path);
    if (paths.includes(path) !== closed) save(next);
  }
  return {
    list,
    has: (path: string): boolean => list().includes(path),
    put,
    toggle(path: string): boolean { const closed = !list().includes(path); put(path, closed); return closed; },
    /** Call only after reconciling this section; other sections are untouched. */
    prune(existingPaths: Iterable<string>): void {
      const existing = new Set(existingPaths), paths = list(), kept = paths.filter(path => existing.has(path));
      if (kept.length !== paths.length) save(kept);
    },
  };
}

/** Stored ownership is distinct from both the projected order and the visible parent. */
export type LabelSource = LabelRow & (
  | { kind: "top" }
  | { kind: "child"; parentRid: string }
  | { kind: "restore"; storedChild: boolean }
);

export type LabelTarget =
  | { kind: "row"; rid: string; after: boolean; reorderOnly?: boolean }
  | { kind: "folder"; path: string; after?: boolean; reorderOnly?: boolean }
  | { kind: "header" | "background" }
  | { kind: "root"; beforeRid?: string; afterRid?: string };

export type LabelViolation = "empty-segment" | "padded-segment" | "too-long" | "quote" | "child-slash" | "malformed";
export type PlacementRefusal = "missing-source" | "not-detached" | "root-position-required" |
  "hidden-target" | "missing-folder" | "missing-reference" | "unrepresentable" | "edge" | "folder-path" | "label";

/** The gesture retains only this effect. Never derive the write from the preview text or the DOM. */
export interface LabelEffect {
  source: LabelSource;
  destination: LabelTarget["kind"];
  destinationPath: string;
  /** Exact candidate, including on validation failure. Empty means the stored label is cleared. */
  label: string;
  op: LabelLayoutOp | null;
}

export type PlacementTarget =
  | { kind: "row"; rid: string; after: boolean }
  | { kind: "folder"; path: string; after: boolean }
  | { kind: "root"; parentRid?: string; beforeRid?: string };
export interface PlacementSource extends LabelRow { isChild?: boolean }
export interface LabelLayoutOp { op: "move" | "detach"; rid: string; before?: string; after?: string }
export interface PlacementBoundary {
  before: LabelEntry | null;
  after: LabelEntry | null;
  /** Collapsed destination header when the inserted row itself is hidden. */
  container: FolderEntry | null;
}
export interface LabelPlacement {
  allowed: boolean;
  noop: boolean;
  op: LabelLayoutOp | null;
  boundary: PlacementBoundary | null;
  rows: LabelRow[];
  reason: string;
}
function entryKey(entry: LabelEntry): string {
  return JSON.stringify(entry.kind === "row" ? ["row", entry.rid] : ["folder", entry.path]);
}
function within(entry: LabelEntry, path: string): boolean {
  return entry.path === path || entry.path.startsWith(path + "/");
}

/**
 * Plans a server move without renaming. Folder targets denote whole projected
 * blocks, not row-renames. The caller passes the intended label for detaches.
 * A root header detach requires the old parent's RID; beforeRid is explicit.
 */
export function planLabelPlacement(
  rows: readonly LabelRow[], source: PlacementSource, target: PlacementTarget,
  collapsed: ReadonlySet<string> = new Set(),
): LabelPlacement {
  const fail = (reason: string): LabelPlacement => ({ allowed: false, noop: false, op: null, boundary: null, rows: [...rows], reason });
  const originalIndex = rows.findIndex(row => row.rid === source.rid);
  if (!source.isChild && originalIndex < 0) return fail("missing-source");
  if (source.isChild && originalIndex >= 0) return fail("not-detached");
  // Root prefix stripping for a top-level row must not reorder it.
  if (target.kind === "root" && !source.isChild) {
    return { allowed: true, noop: true, op: null, boundary: null, rows: [...rows], reason: "" };
  }
  const rest = rows.filter(row => row.rid !== source.rid);
  const projected = projectLabelFolders(rest, collapsed);
  const visible = projected.filter(entry => !entry.hidden);
  let ref: string | undefined, after = false, desired = 0;
  if (target.kind === "root") {
    ref = target.beforeRid || target.parentRid;
    after = !target.beforeRid;
    if (!ref) return fail("root-position-required");
    const entry = visible.findIndex(e => e.kind === "row" && e.rid === ref);
    // A hidden parent's unit still has a faithful server position. Its final
    // visible boundary is computed below, rather than pointing at hidden DOM.
    desired = entry < 0 ? -1 : entry + (after ? 1 : 0);
  } else if (target.kind === "row") {
    ref = target.rid; after = target.after;
    if (ref === source.rid) return { allowed: true, noop: true, op: null, boundary: null, rows: [...rows], reason: "" };
    const i = visible.findIndex(entry => entry.kind === "row" && entry.rid === ref);
    if (i < 0) return fail("hidden-target");
    desired = i + (after ? 1 : 0);
  } else {
    const i = visible.findIndex(entry => entry.kind === "folder" && entry.path === target.path);
    const folder = visible[i];
    if (!folder || folder.kind !== "folder") return fail("missing-folder");
    after = target.after;
    // The first member anchors the entire projected block, even when later
    // members are noncontiguous in server order.
    ref = folder.members[0];
    desired = i;
    if (after) {
      desired++;
      while (desired < visible.length && within(visible[desired]!, folder.path)) desired++;
    }
  }
  const ri = rest.findIndex(row => row.rid === ref);
  if (ri < 0) return fail("missing-reference");
  const next = [...rest];
  next.splice(ri + (after ? 1 : 0), 0, { rid: source.rid, label: source.label });
  const result = projectLabelFolders(next, collapsed), shown = result.filter(entry => !entry.hidden);
  const position = shown.findIndex(entry => entry.kind === "row" && entry.rid === source.rid);
  const rowEntry = result.find(entry => entry.kind === "row" && entry.rid === source.rid)!;
  const container = position < 0
    ? shown.find(entry => entry.kind === "folder" && within(rowEntry, entry.path) && entry.collapsed)
    : undefined;
  // Detached root positions may be hidden by an existing collapsed ancestor.
  // Other row/folder insertion hints must equal the resulting visible order.
  if (target.kind !== "root") {
    const expected = [...visible];
    expected.splice(desired, 0, { kind: "row", ...source, name: parseLabel(source.label).leaf, path: parseLabel(source.label).path, depth: 0, hidden: false });
    if (expected.map(entryKey).join("\n") !== shown.map(entryKey).join("\n")) return fail("unrepresentable");
  }
  const noop = !source.isChild && projectLabelFolders(rows, collapsed).filter(entry => !entry.hidden).map(entryKey).join("\n") === shown.map(entryKey).join("\n");
  const op: LabelLayoutOp = { op: source.isChild ? "detach" : "move", rid: source.rid };
  if (after) op.after = ref; else op.before = ref;
  const anchor = position >= 0 ? position : shown.indexOf(container!);
  return {
    allowed: true, noop, op: noop ? null : op, rows: noop ? [...rows] : next, reason: "",
    boundary: {
      before: anchor > 0 ? shown[anchor - 1]! : null,
      after: anchor >= 0 ? shown[anchor + 1] || null : null,
      container: container?.kind === "folder" ? container : null,
    },
  };
}

/** Keyboard steps over a folder block when entering it would change no label. */
export function planLabelKeyMove(
  rows: readonly LabelRow[], rid: string, direction: -1 | 1,
  collapsed: ReadonlySet<string> = new Set(),
): LabelPlacement {
  const source = rows.find(row => row.rid === rid);
  const shown = projectLabelFolders(rows, collapsed).filter(entry => !entry.hidden);
  const index = shown.findIndex(entry => entry.kind === "row" && entry.rid === rid);
  const adjacent = shown[index + direction];
  if (!source || index < 0 || !adjacent) {
    return { allowed: false, noop: true, op: null, boundary: null, rows: [...rows], reason: "edge" };
  }
  const path = parseLabel(source.label).path;
  let target: PlacementTarget;
  if (adjacent.kind === "folder") target = { kind: "folder", path: adjacent.path, after: direction > 0 };
  else if (adjacent.path !== path && adjacent.path) {
    const parts = adjacent.path.split("/");
    const own = path ? path.split("/") : [];
    let shared = 0;
    while (shared < parts.length && shared < own.length && parts[shared] === own[shared]) shared++;
    target = { kind: "folder", path: parts.slice(0, shared + 1).join("/"), after: direction > 0 };
  } else target = { kind: "row", rid: adjacent.rid, after: direction > 0 };
  return planLabelPlacement(rows, source, target, collapsed);
}

/**
 * Folder/root rename destinations differ from session-row reorder targets.
 * Computes the intended label and, for a child, the detach reference without
 * claiming the pointer boundary is where the projected row will appear.
 */
export function planLabelDestination(
  rows: readonly LabelRow[], source: PlacementSource, destinationPath: string,
  hint: { parentRid?: string; beforeRid?: string } = {},
  collapsed: ReadonlySet<string> = new Set(),
): LabelPlacement & { label: string } {
  const fail = (reason: string, label = source.label): LabelPlacement & { label: string } => ({
    allowed: false, noop: false, op: null, boundary: null, rows: [...rows], reason, label,
  });
  let label: string;
  try { label = moveLabel(destinationPath ? source.label || source.rid : source.label, destinationPath, !!source.isChild); }
  catch { return fail("folder-path"); }
  if (Array.from(label).length > 64 || label.includes('"')) return fail("label", label);
  if (!source.isChild) {
    if (!rows.some(row => row.rid === source.rid)) return fail("missing-source", label);
    const next = rows.map(row => row.rid === source.rid ? { ...row, label } : row);
    return {
      allowed: true, noop: label === source.label, op: null, boundary: destinationBoundary(next, source.rid, collapsed),
      rows: next, reason: "", label,
    };
  }
  if (rows.some(row => row.rid === source.rid)) return fail("not-detached", label);
  let ref: string | undefined, after = true;
  if (destinationPath) {
    const folder = projectLabelFolders(rows).find(entry => entry.kind === "folder" && entry.path === destinationPath);
    if (!folder || folder.kind !== "folder") return fail("missing-folder", label);
    ref = folder.members[folder.members.length - 1];
  } else {
    ref = hint.beforeRid || hint.parentRid;
    after = !hint.beforeRid;
  }
  const index = rows.findIndex(row => row.rid === ref);
  if (index < 0) return fail("missing-reference", label);
  const next = [...rows];
  next.splice(index + (after ? 1 : 0), 0, { rid: source.rid, label });
  const op: LabelLayoutOp = { op: "detach", rid: source.rid };
  if (after) op.after = ref; else op.before = ref;
  return {
    allowed: true, noop: false, op, rows: next, reason: "", label,
    boundary: destinationBoundary(next, source.rid, collapsed),
  };
}

function destinationBoundary(rows: readonly LabelRow[], rid: string, collapsed: ReadonlySet<string>): PlacementBoundary {
  const all = projectLabelFolders(rows, collapsed), shown = all.filter(entry => !entry.hidden);
  const row = all.find(entry => entry.kind === "row" && entry.rid === rid)!;
  const index = shown.findIndex(entry => entry.kind === "row" && entry.rid === rid);
  const container = index < 0
    ? shown.find(entry => entry.kind === "folder" && entry.collapsed && within(row, entry.path))
    : undefined;
  const anchor = index < 0 ? shown.indexOf(container!) : index;
  return {
    before: anchor > 0 ? shown[anchor - 1]! : null,
    after: anchor >= 0 ? shown[anchor + 1] || null : null,
    container: container?.kind === "folder" ? container : null,
  };
}
