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

const MAX_LABEL = 64;

export function validPath(path: string): boolean {
  return path === "" || path.split("/").every(part => part !== "" && part.trim() === part);
}

/** Folder moves and root extraction keep the leaf; malformed flat labels stay verbatim. */
export function moveLabel(label: string, destinationPath: string): string {
  if (!validPath(destinationPath)) throw new Error("Invalid folder path");
  const leaf = parseLabel(label).leaf;
  return destinationPath ? destinationPath + "/" + leaf : leaf;
}

/** Strict new-entry grammar; empty clears a stored label, inherited legacy labels are checked by callers. */
export function labelViolation(label: string, child: boolean, max = MAX_LABEL): LabelViolation | "" {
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
    if (code < 0x20 || (code >= 0x7f && code <= 0x9f) || code === 0x2028 || code === 0x2029) return "malformed";
    if (ch.length === 1 && code >= 0xd800 && code <= 0xdfff) return "malformed";
  }
  return "";
}

export function limitedViolation(label: string, max = MAX_LABEL): LabelViolation | "" {
  if (Array.from(label).length > max) return "too-long";
  if (label.includes('"')) return "quote";
  return "";
}

export function malformedTopLabel(label: string): boolean {
  if (label === "") return false;
  return !parseLabel(label).foldered && labelViolation(label, false) !== "";
}

/** Inherited malformed flat top-level labels stay verbatim when prefixed with a folder. */
export function candidateViolation(source: LabelSource, destinationPath: string, label: string): LabelViolation | "" {
  if (source.kind === "restore") return "";
  if (source.kind === "child") {
    if (destinationPath !== "") return labelViolation(label, false);
    return limitedViolation(label);
  }
  if (malformedTopLabel(source.label)) return limitedViolation(label);
  return labelViolation(label, false);
}

export function sourceOp(source: LabelSource): "move" | "detach" {
  if (source.kind === "child") return "detach";
  if (source.kind === "restore") return source.storedChild ? "detach" : "move";
  return "move";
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
interface RowsProjection {
  all: LabelEntry[];
  shown: LabelEntry[];
}
function projectRows(rows: readonly LabelRow[], collapsed: ReadonlySet<string>): RowsProjection {
  const all = projectLabelFolders(rows, collapsed);
  return { all, shown: all.filter(entry => !entry.hidden) };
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
function targetDestinationPath(rows: readonly LabelRow[], target: LabelTarget): string {
  if (target.kind === "row") {
    const row = rows.find(item => item.rid === target.rid);
    return row ? parseLabel(row.label).path : "";
  }
  if (target.kind === "folder") return target.path;
  return "";
}
function layoutOp(source: LabelSource, ref: string, after: boolean): LabelLayoutOp {
  const op: LabelLayoutOp = { op: sourceOp(source), rid: source.rid };
  if (after) op.after = ref; else op.before = ref;
  return op;
}
function replaceSourceLabel(rows: readonly LabelRow[], rid: string, label: string): LabelRow[] {
  return rows.map(row => row.rid === rid ? plainRow({ rid: row.rid, label }) : row);
}
function insertRow(rows: readonly LabelRow[], index: number, rid: string, label: string): LabelRow[] {
  const next = [...rows];
  next.splice(index, 0, { rid, label });
  return next;
}
function boundaryFromProjection(projected: RowsProjection, rid: string): PlacementBoundary | null {
  const row = projected.all.find(entry => entry.kind === "row" && entry.rid === rid);
  if (!row) return null;
  const index = projected.shown.findIndex(entry => entry.kind === "row" && entry.rid === rid);
  const container = index < 0
    ? projected.shown.find(entry => entry.kind === "folder" && entry.collapsed && within(row, entry.path))
    : undefined;
  const anchor = index < 0 ? (container ? projected.shown.indexOf(container) : -1) : index;
  return {
    before: anchor > 0 ? projected.shown[anchor - 1]! : null,
    after: anchor >= 0 ? projected.shown[anchor + 1] || null : null,
    container: container?.kind === "folder" ? container : null,
  };
}
function rootInsertionIndex(rest: readonly LabelRow[], shown: readonly LabelEntry[], position: number): number {
  const serverIndex = new Map(rest.map((row, index) => [row.rid, index]));
  for (let index = 0; index < shown.length; index++) {
    const entry = shown[index]!;
    if (entry.depth !== 0) continue;
    let first: number | undefined;
    if (entry.kind === "row") first = serverIndex.get(entry.rid);
    else {
      const member = entry.members[0];
      first = member === undefined ? undefined : serverIndex.get(member);
    }
    if (first !== undefined && first >= position) return index;
  }
  return shown.length;
}
function endOfFolder(shown: readonly LabelEntry[], folderIndex: number, path: string): number {
  let index = folderIndex + 1;
  while (index < shown.length && within(shown[index]!, path)) index++;
  return index;
}

/**
 * Plans one label and layout effect. Row targets use the target row's exact
 * folder and visible position; folder headers default to label-only for top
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
  if (!reorderOnly && source.kind !== "restore") {
    const destIsFolder = destinationPath !== "";
    const base = destIsFolder ? source.label || source.rid : source.label;
    try { candidate = moveLabel(base, destinationPath); }
    catch { return fail("folder-path"); }
    const violation = candidateViolation(source, destinationPath, candidate);
    if (violation) return fail("label", candidate, violation);
  }
  const sourceInRows = rows.some(row => row.rid === source.rid);
  if (source.kind === "top" && !sourceInRows) return fail("missing-source", candidate);
  if (source.kind === "child" && sourceInRows) return fail("not-detached", candidate);
  if (source.kind === "restore" && sourceInRows) return fail("not-detached", candidate);
  if (source.kind === "restore" && target.kind !== "root") return fail("root-position-required", candidate);

  let originalProj: RowsProjection | undefined;
  const currentProjection = (): RowsProjection => originalProj ??= projectRows(rows, collapsed);
  const result = (
    finalRows: readonly LabelRow[], finalProj: RowsProjection, op: LabelLayoutOp | null,
  ): LabelPlacement => {
    const noop = op === null && candidate === source.label;
    const projected = noop ? currentProjection() : finalProj;
    return {
      source, destination: target.kind, destinationPath, label: candidate, op: noop ? null : op,
      allowed: true, noop, reason: "",
      boundary: boundaryFromProjection(projected, source.rid),
      rows: [...(noop ? rows : finalRows)],
    };
  };
  const labelOnly = (): LabelPlacement => {
    if (candidate === source.label) return result(rows, currentProjection(), null);
    const labelRows = replaceSourceLabel(rows, source.rid, candidate);
    return result(labelRows, projectRows(labelRows, collapsed), null);
  };
  const finishPlacement = (
    next: readonly LabelRow[], nextProj: RowsProjection, op: LabelLayoutOp,
  ): LabelPlacement => {
    if (source.kind !== "top") return result(next, nextProj, op);
    const labelRows = candidate === source.label ? rows : replaceSourceLabel(rows, source.rid, candidate);
    const labelProj = candidate === source.label ? currentProjection() : projectRows(labelRows, collapsed);
    return sameEntries(labelProj.shown, nextProj.shown)
      ? result(labelRows, labelProj, null)
      : result(next, nextProj, op);
  };
  const checkVisible = (
    restShown: readonly LabelEntry[], nextProj: RowsProjection, desired: number,
    hiddenMode: "fail" | "container" | "container-same",
  ): PlacementRefusal | "" => {
    const sourceEntry = nextProj.all.find(entry => entry.kind === "row" && entry.rid === source.rid);
    if (!sourceEntry) return "unrepresentable";
    const shown = nextProj.shown;
    const sourcePos = shown.findIndex(entry => entry.kind === "row" && entry.rid === source.rid);
    if (sourcePos < 0) {
      if (hiddenMode === "fail") return "unrepresentable";
      const container = shown.find(entry => entry.kind === "folder" && entry.collapsed && within(sourceEntry, entry.path));
      if (!container) return "unrepresentable";
      if (hiddenMode === "container-same" && !sameEntries(restShown, shown)) return "unrepresentable";
      return "";
    }
    const expected = [...restShown];
    expected.splice(desired, 0, expectedRow(candidate, source.rid));
    return sameEntries(expected, withoutNewSourceFolders(shown, candidate, restShown)) ? "" : "unrepresentable";
  };

  if (target.kind === "header" || target.kind === "background") {
    if (source.kind === "top") return labelOnly();
    if (source.kind === "child") {
      if (!source.parentRid) return fail("missing-reference", candidate);
      const rest = [...rows];
      const restProj = projectRows(rest, collapsed);
      const ri = rest.findIndex(row => row.rid === source.parentRid);
      if (ri < 0) return fail("missing-reference", candidate);
      const position = ri + 1;
      const next = insertRow(rest, position, source.rid, candidate);
      const nextProj = projectRows(next, collapsed);
      const desired = rootInsertionIndex(rest, restProj.shown, position);
      const invalid = checkVisible(restProj.shown, nextProj, desired, "fail");
      if (invalid) return fail(invalid, candidate);
      return finishPlacement(next, nextProj, layoutOp(source, source.parentRid, true));
    }
    return fail("root-position-required", candidate);
  }

  if (target.kind === "root") {
    const before = target.beforeRid;
    const ref = before ?? target.afterRid;
    if (!ref) return fail("root-position-required", candidate);
    const after = !before;
    if (source.kind === "top" && ref === source.rid) return labelOnly();
    const rest = source.kind === "top" ? rows.filter(row => row.rid !== source.rid) : [...rows];
    const restProj = projectRows(rest, collapsed);
    const ri = rest.findIndex(row => row.rid === ref);
    if (ri < 0) return fail("missing-reference", candidate);
    const position = ri + (after ? 1 : 0);
    const next = insertRow(rest, position, source.rid, candidate);
    const nextProj = projectRows(next, collapsed);
    const shown = nextProj.shown;
    const sourceEntry = nextProj.all.find(entry => entry.kind === "row" && entry.rid === source.rid);
    if (!sourceEntry) return fail("unrepresentable", candidate);
    const sourcePos = shown.findIndex(entry => entry.kind === "row" && entry.rid === source.rid);
    const parsedCandidate = parseLabel(candidate);
    if (source.kind === "restore") {
      if (sourcePos < 0) {
        const container = shown.find(entry => entry.kind === "folder" && entry.collapsed && within(sourceEntry, entry.path));
        if (!container) return fail("unrepresentable", candidate);
      } else {
        const refVisibleIndex = restProj.shown.findIndex(entry => entry.kind === "row" && entry.rid === ref);
        if (refVisibleIndex < 0) {
          if (sourcePos === 0) return fail("hidden-target", candidate);
        } else if (!parsedCandidate.foldered) {
          const desired = refVisibleIndex + (after ? 1 : 0);
          const expected = [...restProj.shown];
          expected.splice(desired, 0, expectedRow(candidate, source.rid));
          if (!sameEntries(expected, shown)) return fail("unrepresentable", candidate);
        }
      }
      return finishPlacement(next, nextProj, layoutOp(source, ref, after));
    }
    if (sourcePos < 0) return fail("unrepresentable", candidate);
    const desired = rootInsertionIndex(rest, restProj.shown, position);
    const expected = [...restProj.shown];
    expected.splice(desired, 0, expectedRow(candidate, source.rid));
    if (!sameEntries(expected, withoutNewSourceFolders(shown, candidate, restProj.shown))) {
      return fail("unrepresentable", candidate);
    }
    return finishPlacement(next, nextProj, layoutOp(source, ref, after));
  }

  if (target.kind === "row") {
    const targetRow = rows.find(row => row.rid === target.rid)!;
    if (source.kind === "top" && target.rid === source.rid) {
      const rowEntry = currentProjection().all.find(entry => entry.kind === "row" && entry.rid === target.rid);
      if (!rowEntry || rowEntry.hidden) return fail("hidden-target", candidate);
      return labelOnly();
    }
    const rest = source.kind === "top" ? rows.filter(row => row.rid !== source.rid) : [...rows];
    const restProj = projectRows(rest, collapsed);
    const restShown = restProj.shown;
    const targetIndex = restShown.findIndex(entry => entry.kind === "row" && entry.rid === target.rid);
    if (targetIndex < 0) return fail("hidden-target", candidate);
    const ri = rest.findIndex(row => row.rid === targetRow.rid);
    if (ri < 0) return fail("missing-reference", candidate);
    const after = target.after;
    const position = ri + (after ? 1 : 0);
    const next = insertRow(rest, position, source.rid, candidate);
    const nextProj = projectRows(next, collapsed);
    const parsedCandidate = parseLabel(candidate);
    const desired = parsedCandidate.foldered
      ? targetIndex + (after ? 1 : 0)
      : rootInsertionIndex(rest, restShown, position);
    const invalid = checkVisible(restShown, nextProj, desired, "fail");
    if (invalid) return fail(invalid, candidate);
    return finishPlacement(next, nextProj, layoutOp(source, target.rid, after));
  }

  if (target.kind !== "folder") return fail("missing-folder", candidate);
  if (source.kind === "restore") return fail("root-position-required", candidate);
  if (target.after === undefined) {
    if (source.kind === "top") {
      const current = currentProjection();
      const folder = current.all.find(entry => entry.kind === "folder" && entry.path === target.path);
      if (!folder || folder.kind !== "folder") return fail("missing-folder", candidate);
      if (folder.hidden) return fail("hidden-target", candidate);
      return labelOnly();
    }
    if (source.kind === "child") {
      const rest = [...rows];
      const restProj = projectRows(rest, collapsed);
      const folder = restProj.all.find(entry => entry.kind === "folder" && entry.path === target.path);
      if (!folder || folder.kind !== "folder") return fail("missing-folder", candidate);
      if (folder.hidden) return fail("hidden-target", candidate);
      const fi = restProj.shown.findIndex(entry => entry.kind === "folder" && entry.path === target.path);
      if (fi < 0) return fail("missing-folder", candidate);
      const last = folder.members[folder.members.length - 1];
      if (!last) return fail("missing-reference", candidate);
      const ri = rest.findIndex(row => row.rid === last);
      if (ri < 0) return fail("missing-reference", candidate);
      const next = insertRow(rest, ri + 1, source.rid, candidate);
      const nextProj = projectRows(next, collapsed);
      const desired = endOfFolder(restProj.shown, fi, target.path);
      const invalid = checkVisible(restProj.shown, nextProj, desired, "container-same");
      if (invalid) return fail(invalid, candidate);
      return finishPlacement(next, nextProj, layoutOp(source, last, true));
    }
    return fail("root-position-required", candidate);
  }

  const afterFlag = target.after === true;
  const rest = source.kind === "top" ? rows.filter(row => row.rid !== source.rid) : [...rows];
  const restProj = projectRows(rest, collapsed);
  const restShown = restProj.shown;
  const folder = restProj.all.find(entry => entry.kind === "folder" && entry.path === target.path);
  if (!folder || folder.kind !== "folder") return fail("missing-folder", candidate);
  if (folder.hidden) return fail("hidden-target", candidate);
  const fi = restShown.findIndex(entry => entry.kind === "folder" && entry.path === target.path);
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
  const next = insertRow(rest, ri + (refAfter ? 1 : 0), source.rid, candidate);
  const nextProj = projectRows(next, collapsed);
  const desired = afterFlag
    ? endOfFolder(restShown, fi, target.path)
    : fi + (candidateInFolder ? 1 : 0);
  const invalid = checkVisible(restShown, nextProj, desired, "container-same");
  if (invalid) return fail(invalid, candidate);
  return finishPlacement(next, nextProj, layoutOp(source, ref, refAfter));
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
