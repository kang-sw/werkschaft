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

/** Folder moves and root extraction keep the leaf; malformed flat labels stay verbatim. */
export function moveLabel(label: string, destinationPath: string, isChild: boolean): string {
  if (!validPath(destinationPath)) throw new Error("Invalid folder path");
  void isChild;
  const leaf = parseLabel(label).leaf;
  return destinationPath ? destinationPath + "/" + leaf : leaf;
}

/** Strict new-entry grammar; empty clears a stored label, inherited legacy labels are checked by callers. */
export function labelViolation(label: string, child: boolean, max = 64): LabelViolation | "" {
  if (Array.from(label).length > max) return "too-long";
  if (label.includes('"')) return "quote";
  if (child && label.includes("/")) return "child-slash";
  if (label === "") return "";
  for (const part of label.split("/")) {
    if (part === "") return "empty-segment";
    if (part.trim() !== part) return "padded-segment";
  }
  for (const ch of label) {
    const code = ch.codePointAt(0)!;
    if (code < 0x20 || code === 0x7f || code === 0x2028 || code === 0x2029) return "malformed";
    if (ch.length === 1 && code >= 0xd800 && code <= 0xdfff) return "malformed";
  }
  return "";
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

export interface LabelLayoutOp { op: "move" | "detach"; rid: string; before?: string; after?: string }
export interface PlacementBoundary {
  before: LabelEntry | null;
  after: LabelEntry | null;
  /** Collapsed destination header when the inserted row itself is hidden. */
  container: FolderEntry | null;
}
export interface LabelPlacement extends LabelEffect {
  allowed: boolean;
  noop: boolean;
  reason: PlacementRefusal | "";
  violation?: LabelViolation;
  boundary: PlacementBoundary | null;
  rows: LabelRow[];
}
function entryKey(entry: LabelEntry): string {
  return JSON.stringify(entry.kind === "row" ? ["row", entry.rid] : ["folder", entry.path]);
}
function within(entry: LabelEntry, path: string): boolean {
  return entry.path === path || entry.path.startsWith(path + "/");
}
function plainRow(row: LabelRow): LabelRow {
  return { rid: row.rid, label: row.label };
}
function expectedRow(label: string, rid: string): LabelRowEntry {
  const parsed = parseLabel(label);
  return { kind: "row", rid, label, path: parsed.path, name: parsed.leaf, depth: 0, hidden: false };
}
function visibleEntries(rows: readonly LabelRow[], collapsed: ReadonlySet<string>): LabelEntry[] {
  return projectLabelFolders(rows, collapsed).filter(entry => !entry.hidden);
}
function sameEntries(a: readonly LabelEntry[], b: readonly LabelEntry[]): boolean {
  return a.length === b.length && a.every((entry, index) => entryKey(entry) === entryKey(b[index]!));
}
function withoutNewSourceFolders(entries: readonly LabelEntry[], label: string, restVisible: readonly LabelEntry[]): LabelEntry[] {
  const parsed = parseLabel(label);
  if (!parsed.foldered) return [...entries];
  const existing = new Set(restVisible.filter((entry): entry is FolderEntry => entry.kind === "folder").map(entry => entry.path));
  const added = new Set<string>();
  const parts = parsed.path.split("/");
  for (let i = 1; i <= parts.length; i++) {
    const path = parts.slice(0, i).join("/");
    if (!existing.has(path)) added.add(path);
  }
  if (!added.size) return [...entries];
  return entries.filter(entry => entry.kind !== "folder" || !added.has(entry.path));
}
function limitedViolation(label: string, max = 64): LabelViolation | "" {
  if (Array.from(label).length > max) return "too-long";
  if (label.includes('"')) return "quote";
  return "";
}
function malformedTopLabel(label: string): boolean {
  if (label === "") return false;
  return !parseLabel(label).foldered && labelViolation(label, false) !== "";
}
function targetDestinationPath(rows: readonly LabelRow[], target: LabelTarget): string {
  if (target.kind === "row") {
    const row = rows.find(item => item.rid === target.rid);
    return row ? parseLabel(row.label).path : "";
  }
  if (target.kind === "folder") return target.path;
  return "";
}
function sourceOp(source: LabelSource): "move" | "detach" {
  if (source.kind === "child") return "detach";
  if (source.kind === "restore") return source.storedChild ? "detach" : "move";
  return "move";
}
function layoutOp(source: LabelSource, ref: string, after: boolean): LabelLayoutOp {
  const op: LabelLayoutOp = { op: sourceOp(source), rid: source.rid };
  if (after) op.after = ref; else op.before = ref;
  return op;
}
function destinationBoundary(rows: readonly LabelRow[], rid: string, collapsed: ReadonlySet<string>): PlacementBoundary | null {
  const all = projectLabelFolders(rows, collapsed), shown = all.filter(entry => !entry.hidden);
  const row = all.find(entry => entry.kind === "row" && entry.rid === rid);
  if (!row) return null;
  const index = shown.findIndex(entry => entry.kind === "row" && entry.rid === rid);
  const container = index < 0
    ? shown.find(entry => entry.kind === "folder" && entry.collapsed && within(row, entry.path))
    : undefined;
  const anchor = index < 0 ? (container ? shown.indexOf(container) : -1) : index;
  return {
    before: anchor > 0 ? shown[anchor - 1]! : null,
    after: anchor >= 0 ? shown[anchor + 1] || null : null,
    container: container?.kind === "folder" ? container : null,
  };
}

/**
 * Plans one label and layout effect. Row targets use the target row's exact
 * folder and projected position; folder headers default to label-only for top
 * rows and detach children after the last descendant; general root
 * header/background targets are label-only while explicit root targets require
 * a truthful beforeRid/afterRid reference.
 */
export function planLabelPlacement(
  rows: readonly LabelRow[], source: LabelSource, target: LabelTarget,
  collapsed: ReadonlySet<string> = new Set(),
): LabelPlacement {
  const destinationPath = targetDestinationPath(rows, target);
  const fail = (reason: PlacementRefusal, label = source.label, violation?: LabelViolation): LabelPlacement => ({
    source, destination: target.kind, destinationPath, label, op: null,
    allowed: false, noop: false, reason,
    ...(violation ? { violation } : {}),
    boundary: null, rows: [...rows],
  });
  if (!validPath(destinationPath)) return fail("folder-path");
  if (target.kind === "row" && !rows.some(row => row.rid === target.rid)) return fail("missing-reference");
  const reorderOnly = (target.kind === "row" || target.kind === "folder") && target.reorderOnly === true;
  let candidate = source.label;
  if (!reorderOnly) {
    if (source.kind !== "restore") {
      const destIsFolder = destinationPath !== "";
      const base = destIsFolder ? source.label || source.rid : source.label;
      try { candidate = moveLabel(base, destinationPath, source.kind === "child"); }
      catch { return fail("folder-path"); }
      if (source.kind === "child") {
        const violation = destIsFolder ? labelViolation(candidate, false) : limitedViolation(candidate);
        if (violation) return fail("label", candidate, violation);
      } else {
        const violation = malformedTopLabel(source.label) ? limitedViolation(candidate) : labelViolation(candidate, false);
        if (violation) return fail("label", candidate, violation);
      }
    }
  }
  const sourceInRows = rows.some(row => row.rid === source.rid);
  if (source.kind === "top" && !sourceInRows) return fail("missing-source", candidate);
  if (source.kind === "child" && sourceInRows) return fail("not-detached", candidate);
  if (source.kind === "restore" && sourceInRows) return fail("not-detached", candidate);
  if (source.kind === "restore" && target.kind !== "root") return fail("root-position-required", candidate);

  const checked = (finalRows: readonly LabelRow[], extra: Partial<LabelPlacement> = {}): LabelPlacement => {
    const result: LabelPlacement = {
      source, destination: target.kind, destinationPath, label: candidate, op: null,
      allowed: true, noop: false, reason: "",
      boundary: destinationBoundary(finalRows, source.rid, collapsed),
      rows: [...finalRows],
      ...extra,
    };
    if (result.noop) {
      result.rows = [...rows];
      result.boundary = destinationBoundary(rows, source.rid, collapsed);
    }
    return result;
  };

  if (target.kind === "header" || target.kind === "background") {
    if (source.kind === "top") {
      const labelRows = rows.map(row => row.rid === source.rid ? plainRow({ rid: row.rid, label: candidate }) : row);
      const noop = candidate === source.label;
      return checked(noop ? rows : labelRows, { noop, op: null });
    }
    if (source.kind === "child") {
      if (!source.parentRid) return fail("missing-reference", candidate);
      const rest = [...rows];
      const pi = rest.findIndex(row => row.rid === source.parentRid);
      if (pi < 0) return fail("missing-reference", candidate);
      const next = [...rest];
      next.splice(pi + 1, 0, { rid: source.rid, label: candidate });
      return checked(next, { op: layoutOp(source, source.parentRid, true) });
    }
    return fail("root-position-required", candidate);
  }

  if (target.kind === "root") {
    const before = target.beforeRid;
    const ref = before ?? target.afterRid;
    if (!ref) return fail("root-position-required", candidate);
    const after = !before;
    if (source.kind === "top" && ref === source.rid) {
      const labelRows = rows.map(row => row.rid === source.rid ? plainRow({ rid: row.rid, label: candidate }) : row);
      const noop = candidate === source.label;
      return checked(noop ? rows : labelRows, { noop, op: null });
    }
    const rest = source.kind === "top" ? rows.filter(row => row.rid !== source.rid) : [...rows];
    const ri = rest.findIndex(row => row.rid === ref);
    if (ri < 0) return fail("missing-reference", candidate);
    const next = [...rest];
    next.splice(ri + (after ? 1 : 0), 0, { rid: source.rid, label: candidate });
    const resultAll = projectLabelFolders(next, collapsed);
    const shown = resultAll.filter(entry => !entry.hidden);
    const sourceEntry = resultAll.find(entry => entry.kind === "row" && entry.rid === source.rid);
    if (!sourceEntry) return fail("unrepresentable", candidate);
    const sourcePos = shown.findIndex(entry => entry.kind === "row" && entry.rid === source.rid);
    const restVisible = visibleEntries(rest, collapsed);
    const refVisibleIndex = restVisible.findIndex(entry => entry.kind === "row" && entry.rid === ref);
    if (sourcePos < 0) {
      const container = shown.find(entry => entry.kind === "folder" && entry.collapsed && within(sourceEntry, entry.path));
      if (!container) return fail("unrepresentable", candidate);
    } else if (refVisibleIndex < 0) {
      const originalPos = source.kind === "top"
        ? visibleEntries(rows, collapsed).findIndex(entry => entry.kind === "row" && entry.rid === source.rid)
        : -1;
      if (sourcePos === 0 && originalPos !== 0) return fail("hidden-target", candidate);
    } else if (source.kind !== "restore" || !parseLabel(candidate).foldered) {
      const desired = refVisibleIndex + (after ? 1 : 0);
      const expected = [...restVisible];
      expected.splice(desired, 0, expectedRow(candidate, source.rid));
      if (!sameEntries(expected, shown)) return fail("unrepresentable", candidate);
    }
    let op: LabelLayoutOp | null = layoutOp(source, ref, after);
    let finalRows = next;
    if (source.kind === "top") {
      const labelRows = rows.map(row => row.rid === source.rid ? plainRow({ rid: row.rid, label: candidate }) : row);
      if (sameEntries(visibleEntries(labelRows, collapsed), shown)) {
        op = null;
        finalRows = labelRows;
      }
    }
    const noop = op === null && candidate === source.label;
    return checked(noop ? rows : finalRows, { op, noop });
  }

  if (target.kind === "row") {
    const targetRow = rows.find(row => row.rid === target.rid)!;
    if (source.kind === "top" && target.rid === source.rid) {
      const labelRows = rows.map(row => row.rid === source.rid ? plainRow({ rid: row.rid, label: candidate }) : row);
      const noop = candidate === source.label;
      return checked(noop ? rows : labelRows, { noop, op: null });
    }
    const rest = source.kind === "top" ? rows.filter(row => row.rid !== source.rid) : [...rows];
    const restVisible = visibleEntries(rest, collapsed);
    const targetIndex = restVisible.findIndex(entry => entry.kind === "row" && entry.rid === target.rid);
    if (targetIndex < 0) return fail("hidden-target", candidate);
    const ri = rest.findIndex(row => row.rid === targetRow.rid);
    if (ri < 0) return fail("missing-reference", candidate);
    const next = [...rest];
    next.splice(ri + (target.after ? 1 : 0), 0, { rid: source.rid, label: candidate });
    const resultAll = projectLabelFolders(next, collapsed);
    const shown = resultAll.filter(entry => !entry.hidden);
    const sourceEntry = resultAll.find(entry => entry.kind === "row" && entry.rid === source.rid);
    if (!sourceEntry) return fail("unrepresentable", candidate);
    const sourcePos = shown.findIndex(entry => entry.kind === "row" && entry.rid === source.rid);
    if (sourcePos < 0) return fail("unrepresentable", candidate);
    const desired = targetIndex + (target.after ? 1 : 0);
    const expected = [...restVisible];
    expected.splice(desired, 0, expectedRow(candidate, source.rid));
    if (!sameEntries(expected, withoutNewSourceFolders(shown, candidate, restVisible))) return fail("unrepresentable", candidate);
    let op: LabelLayoutOp | null = layoutOp(source, target.rid, target.after);
    let finalRows = next;
    if (source.kind === "top") {
      const labelRows = rows.map(row => row.rid === source.rid ? plainRow({ rid: row.rid, label: candidate }) : row);
      if (sameEntries(visibleEntries(labelRows, collapsed), shown)) {
        op = null;
        finalRows = labelRows;
      }
    }
    const noop = op === null && candidate === source.label;
    return checked(noop ? rows : finalRows, { op, noop });
  }

  // target.kind === "folder"
  if (target.kind !== "folder") return fail("missing-folder", candidate);
  if (source.kind === "restore") return fail("root-position-required", candidate);
  if (target.after === undefined) {
    if (source.kind === "top") {
      const currentAll = projectLabelFolders(rows, collapsed);
      const folder = currentAll.find(entry => entry.kind === "folder" && entry.path === target.path);
      if (!folder || folder.kind !== "folder") return fail("missing-folder", candidate);
      if (folder.hidden) return fail("hidden-target", candidate);
      const labelRows = rows.map(row => row.rid === source.rid ? plainRow({ rid: row.rid, label: candidate }) : row);
      const noop = candidate === source.label;
      return checked(noop ? rows : labelRows, { noop, op: null });
    }
    if (source.kind === "child") {
      const rest = [...rows];
      const restAll = projectLabelFolders(rest, collapsed);
      const folder = restAll.find(entry => entry.kind === "folder" && entry.path === target.path);
      if (!folder || folder.kind !== "folder") return fail("missing-folder", candidate);
      if (folder.hidden) return fail("hidden-target", candidate);
      const last = folder.members[folder.members.length - 1];
      if (!last) return fail("missing-reference", candidate);
      const ri = rest.findIndex(row => row.rid === last);
      if (ri < 0) return fail("missing-reference", candidate);
      const next = [...rest];
      next.splice(ri + 1, 0, { rid: source.rid, label: candidate });
      const resultAll = projectLabelFolders(next, collapsed);
      const shown = resultAll.filter(entry => !entry.hidden);
      const sourceEntry = resultAll.find(entry => entry.kind === "row" && entry.rid === source.rid);
      if (!sourceEntry) return fail("unrepresentable", candidate);
      const sourcePos = shown.findIndex(entry => entry.kind === "row" && entry.rid === source.rid);
      const restVisible = visibleEntries(rest, collapsed);
      if (sourcePos < 0) {
        const container = shown.find(entry => entry.kind === "folder" && entry.collapsed && within(sourceEntry, entry.path));
        if (!container || !sameEntries(restVisible, shown)) return fail("unrepresentable", candidate);
      } else {
        const fi = restVisible.findIndex(entry => entry.kind === "folder" && entry.path === target.path);
        let desired = fi + 1;
        while (desired < restVisible.length && within(restVisible[desired]!, target.path)) desired++;
        const expected = [...restVisible];
        expected.splice(desired, 0, expectedRow(candidate, source.rid));
        if (!sameEntries(expected, shown)) return fail("unrepresentable", candidate);
      }
      return checked(next, { op: { op: "detach", rid: source.rid, after: last } });
    }
    return fail("root-position-required", candidate);
  }

  const afterFlag = target.after === true;
  const rest = source.kind === "top" ? rows.filter(row => row.rid !== source.rid) : [...rows];
  const restAll = projectLabelFolders(rest, collapsed);
  const folder = restAll.find(entry => entry.kind === "folder" && entry.path === target.path);
  if (!folder || folder.kind !== "folder") return fail("missing-folder", candidate);
  if (folder.hidden) return fail("hidden-target", candidate);
  const restVisible = restAll.filter(entry => !entry.hidden);
  const fi = restVisible.findIndex(entry => entry.kind === "folder" && entry.path === target.path);
  if (fi < 0) return fail("missing-folder", candidate);
  const firstMember = folder.members[0];
  if (!firstMember) return fail("missing-reference", candidate);
  const parsedCandidate = parseLabel(candidate);
  const candidateInFolder = parsedCandidate.foldered &&
    (parsedCandidate.path === target.path || parsedCandidate.path.startsWith(target.path + "/"));
  let ref = firstMember;
  let refAfter = afterFlag;
  if (afterFlag && candidateInFolder) {
    const lastMember = folder.members[folder.members.length - 1];
    if (!lastMember) return fail("missing-reference", candidate);
    ref = lastMember;
    refAfter = true;
  }
  const ri = rest.findIndex(row => row.rid === ref);
  if (ri < 0) return fail("missing-reference", candidate);
  const next = [...rest];
  next.splice(ri + (refAfter ? 1 : 0), 0, { rid: source.rid, label: candidate });
  const resultAll = projectLabelFolders(next, collapsed);
  const shown = resultAll.filter(entry => !entry.hidden);
  const sourceEntry = resultAll.find(entry => entry.kind === "row" && entry.rid === source.rid);
  if (!sourceEntry) return fail("unrepresentable", candidate);
  const sourcePos = shown.findIndex(entry => entry.kind === "row" && entry.rid === source.rid);
  let desired = fi;
  if (afterFlag) {
    desired = fi + 1;
    while (desired < restVisible.length && within(restVisible[desired]!, target.path)) desired++;
  }
  if (sourcePos < 0) {
    const container = shown.find(entry => entry.kind === "folder" && entry.collapsed && within(sourceEntry, entry.path));
    if (!container || !sameEntries(restVisible, shown)) return fail("unrepresentable", candidate);
  } else {
    const expected = [...restVisible];
    expected.splice(desired, 0, expectedRow(candidate, source.rid));
    if (!sameEntries(expected, withoutNewSourceFolders(shown, candidate, restVisible))) return fail("unrepresentable", candidate);
  }
  let op: LabelLayoutOp | null = layoutOp(source, ref, refAfter);
  let finalRows = next;
  if (source.kind === "top") {
    const labelRows = rows.map(row => row.rid === source.rid ? plainRow({ rid: row.rid, label: candidate }) : row);
    if (sameEntries(visibleEntries(labelRows, collapsed), shown)) {
      op = null;
      finalRows = labelRows;
    }
  }
  const noop = op === null && candidate === source.label;
  return checked(noop ? rows : finalRows, { op, noop });
}

/** Keyboard reorders retain labels, including folder steps, through the same planner. */
export function planLabelKeyMove(
  rows: readonly LabelRow[], rid: string, direction: -1 | 1,
  collapsed: ReadonlySet<string> = new Set(),
): LabelPlacement {
  const row = rows.find(item => item.rid === rid);
  const source: LabelSource = row ? { rid: row.rid, label: row.label, kind: "top" } : { rid, label: "", kind: "top" };
  const shown = projectLabelFolders(rows, collapsed).filter(entry => !entry.hidden);
  const index = shown.findIndex(entry => entry.kind === "row" && entry.rid === rid);
  const adjacent = index >= 0 ? shown[index + direction] : undefined;
  if (!row || index < 0 || !adjacent) {
    return {
      source, destination: "root", destinationPath: "", label: source.label, op: null,
      allowed: false, noop: true, reason: "edge", boundary: null, rows: [...rows],
    };
  }
  const path = parseLabel(source.label).path;
  let target: LabelTarget;
  if (adjacent.kind === "folder") {
    target = { kind: "folder", path: adjacent.path, after: direction > 0, reorderOnly: true };
  } else if (adjacent.path !== path && adjacent.path) {
    const parts = adjacent.path.split("/");
    const own = path ? path.split("/") : [];
    let shared = 0;
    while (shared < parts.length && shared < own.length && parts[shared] === own[shared]) shared++;
    target = { kind: "folder", path: parts.slice(0, shared + 1).join("/"), after: direction > 0, reorderOnly: true };
  } else {
    target = { kind: "row", rid: adjacent.rid, after: direction > 0, reorderOnly: true };
  }
  return planLabelPlacement(rows, source, target, collapsed);
}
