// Pure model for the session rail's Move/Clone dialog: the drag's
// cross-workspace/worktree target, the preview and execute payloads of
// POST /rail/sessions/migrate[/preview], target selection and submit gating.

export type MigrationMode = "move" | "clone";

export const PREVIEW_ROUTE = "/rail/sessions/migrate/preview";
export const EXECUTE_ROUTE = "/rail/sessions/migrate";

export interface MigrationBlocker {
  kind: string;
  count: number;
  items: string[];
}

export interface MigrationWorktree {
  path: string;
  branch: string;
  primary: boolean;
  current: boolean;
}

export interface MigrationTarget {
  workspace: string;
  name: string;
  repo: boolean;
  // A repository lists its admitted worktrees; a plain folder has none.
  worktrees: MigrationWorktree[];
  current: boolean;
  default: string;
  disabled: string;
}

export interface MigrationPreview {
  replyID: string;
  root: string;
  label: string;
  jobID: string;
  status: string;
  preparing: boolean;
  eligible: boolean;
  ineligible: string;
  cloneReady: boolean;
  cloneBlockers: MigrationBlocker[];
  moveReady: boolean;
  moveBlockers: MigrationBlocker[];
  // True when the source root is an admitted target Clone may select.
  currentClone: boolean;
  targets: MigrationTarget[];
}

export interface MigrationResult {
  replyID: string;
  mode: MigrationMode;
  root: string;
  sourceRetired: boolean;
  url: string;
  jobID: string;
  status: string;
  // True when the route admitted an async job instead of completing inline.
  preparing: boolean;
}

export interface MigrationRefusal {
  error: string;
  ineligible: string;
  blockers: MigrationBlocker[];
}

// What the rail reads of a dragged (or menu-picked) session row.
export interface MigrationSourceFacts {
  rid: string;
  // The page is the daemon's local browser (the routes answer it alone).
  local: boolean;
  hosted: boolean;
  child: boolean;
  retired: boolean;
  // "active", "arch" or "del" (WsRail.rowSection).
  section: string;
  // The row's workspace (.rws data-ws) and its own worktree group (.rwt
  // data-g), "" in a plain-folder workspace.
  ws: string;
  wt: string;
}

// The workspace and worktree under the pointer: .rws data-ws and .rwt
// data-g ("" over a workspace bar, its body outside a worktree, or a plain
// folder).
export interface MigrationOverFacts {
  ws: string;
  wt: string;
  // False when the hovered .rwt carries pending or rejected admission markup.
  wtAdmitted?: boolean;
}

export interface MigrationDropTarget {
  workspace: string;
  worktree: string;
}

export interface MigrationSelection {
  workspace: string;
  worktree: string;
}

export interface MigrationGate {
  ok: boolean;
  // Why submit is off: "loading", "error", an ineligible code, "blocked",
  // "no_target", "busy"; "" when ok.
  reason: string;
}

// The localized line of every code the routes send (js.rail.mig.<code>).
export const MIGRATION_REASON_KEYS: Readonly<Record<string, string>> = {
  unknown: "js.rail.mig.unknown",
  not_hosted: "js.rail.mig.not_hosted",
  child: "js.rail.mig.child",
  companion: "js.rail.mig.companion",
  closed: "js.rail.mig.closed",
  retired: "js.rail.mig.retired",
  turn: "js.rail.mig.turn",
  compacting: "js.rail.mig.compacting",
  holding: "js.rail.mig.holding",
  transition: "js.rail.mig.transition",
  approvals: "js.rail.mig.approvals",
  mail: "js.rail.mig.mail",
  mail_capacity: "js.rail.mig.mail_capacity",
  children: "js.rail.mig.children",
  exec: "js.rail.mig.exec",
  exec_unbound: "js.rail.mig.exec_unbound",
  worktree: "js.rail.mig.worktree",
  no_target: "js.rail.mig.no_target",
  same_root: "js.rail.mig.same_root",
};

export function migrationReasonKey(code: string): string {
  const key = Object.prototype.hasOwnProperty.call(MIGRATION_REASON_KEYS, code) ? MIGRATION_REASON_KEYS[code] : undefined;
  return key ?? "js.rail.mig.blocked";
}

// migrationEligible is the rail's own gate for the drag's cross target and
// the row menu's Move/Clone items: a live, top-level, hosted lead that no
// Move retired, on the daemon's local browser. The daemon's preview has the
// final word (companions, closed sessions).
export function migrationEligible(src: MigrationSourceFacts | null | undefined): boolean {
  return !!src && !!src.rid && src.local && src.hosted && !src.child && !src.retired && src.section === "active";
}

// migrationDropTarget is the Move/Clone target of an eligible row dropped
// over another workspace (any place in it) or another worktree of its own
// workspace; null leaves the drop to the same-group layout path (and its
// refusals).
export function migrationDropTarget(
  src: MigrationSourceFacts | null | undefined,
  over: MigrationOverFacts | null | undefined,
): MigrationDropTarget | null {
  if (!src || !over || !migrationEligible(src) || !over.ws) return null;
  if (over.wtAdmitted === false) return null;
  if (over.ws !== src.ws) return { workspace: over.ws, worktree: over.wt || "" };
  if (over.wt && over.wt !== src.wt) return { workspace: over.ws, worktree: over.wt };
  return null;
}

function str(v: unknown): string {
  return typeof v === "string" ? v : "";
}

function bool(v: unknown): boolean {
  return v === true;
}

function obj(v: unknown): Record<string, unknown> | null {
  return v && typeof v === "object" && !Array.isArray(v) ? (v as Record<string, unknown>) : null;
}

export function parseBlockers(v: unknown): MigrationBlocker[] {
  if (!Array.isArray(v)) return [];
  const out: MigrationBlocker[] = [];
  for (const raw of v) {
    const b = obj(raw);
    if (!b || !str(b.kind)) continue;
    const count = typeof b.count === "number" && Number.isFinite(b.count) && b.count > 0 ? Math.floor(b.count) : 0;
    const items = Array.isArray(b.items) ? b.items.filter((x): x is string => typeof x === "string" && x !== "") : [];
    out.push({ kind: str(b.kind), count, items });
  }
  return out;
}

function parseTarget(v: unknown): MigrationTarget | null {
  const t = obj(v);
  if (!t || !str(t.workspace)) return null;
  const worktrees: MigrationWorktree[] = [];
  if (Array.isArray(t.worktrees)) {
    for (const raw of t.worktrees) {
      const w = obj(raw);
      if (!w || !str(w.path)) continue;
      worktrees.push({ path: str(w.path), branch: str(w.branch), primary: bool(w.primary), current: bool(w.current) });
    }
  }
  return {
    workspace: str(t.workspace),
    name: str(t.name) || str(t.workspace),
    repo: bool(t.repo),
    worktrees,
    current: bool(t.current),
    default: str(t.default),
    disabled: str(t.disabled),
  };
}

function activeMigrationStatus(status: string): boolean {
  return status === "preparing" || status === "summarizing" || status === "publishing";
}

function preparingState(jobID: string, status: string): boolean {
  return activeMigrationStatus(status) || (jobID !== "" && status === "");
}

// parsePreview reads the preview route's 200 body; null when it is not one.
export function parsePreview(v: unknown): MigrationPreview | null {
  const p = obj(v);
  if (!p || !str(p.reply_id)) return null;
  const targets: MigrationTarget[] = [];
  if (Array.isArray(p.targets)) {
    for (const raw of p.targets) {
      const t = parseTarget(raw);
      if (t) targets.push(t);
    }
  }
  const eligible = bool(p.eligible);
  const jobID = str(p.job_id);
  const status = str(p.status);
  return {
    replyID: str(p.reply_id),
    root: str(p.root),
    label: str(p.label),
    jobID,
    status,
    preparing: preparingState(jobID, status),
    eligible,
    ineligible: str(p.ineligible),
    cloneReady: eligible && bool(p.clone_ready),
    cloneBlockers: parseBlockers(p.clone_blockers),
    moveReady: eligible && bool(p.move_ready),
    moveBlockers: parseBlockers(p.move_blockers),
    currentClone: bool(p.current_clone),
    targets,
  };
}

// parseResult reads the execute route's 200 body; null when it is not one.
export function parseResult(v: unknown): MigrationResult | null {
  const r = obj(v);
  if (!r || !str(r.reply_id)) return null;
  const mode = r.mode === "clone" ? "clone" : "move";
  const url = str(r.url);
  const jobID = str(r.job_id);
  const status = str(r.status);
  return {
    replyID: str(r.reply_id),
    mode,
    root: str(r.root),
    sourceRetired: bool(r.source_retired),
    url: url.startsWith("/s/") ? url : "/s/" + encodeURIComponent(str(r.reply_id)),
    jobID,
    status,
    preparing: preparingState(jobID, status),
  };
}

// parseRefusal reads the execute route's 409 body; null when it is not one.
export function parseRefusal(v: unknown): MigrationRefusal | null {
  const r = obj(v);
  if (!r || (!str(r.error) && !str(r.ineligible) && !Array.isArray(r.blockers))) return null;
  return { error: str(r.error), ineligible: str(r.ineligible), blockers: parseBlockers(r.blockers) };
}

// applyRefusal folds an execute refusal for mode into the preview the
// dialog shows, so the gate and the blocker list follow what the daemon
// answered last.
export function applyRefusal(p: MigrationPreview, mode: MigrationMode, r: MigrationRefusal): MigrationPreview {
  if (r.ineligible) {
    return { ...p, eligible: false, ineligible: r.ineligible, cloneReady: false, moveReady: false };
  }
  return mode === "move"
    ? { ...p, moveReady: false, moveBlockers: r.blockers }
    : { ...p, cloneReady: false, cloneBlockers: r.blockers };
}

export function blockersFor(p: MigrationPreview | null, mode: MigrationMode): MigrationBlocker[] {
  if (!p) return [];
  return mode === "move" ? p.moveBlockers : p.cloneBlockers;
}

export function readyFor(p: MigrationPreview | null, mode: MigrationMode): boolean {
  if (!p || !p.eligible) return false;
  return mode === "move" ? p.moveReady : p.cloneReady;
}

export function findTarget(targets: MigrationTarget[], workspace: string): MigrationTarget | null {
  for (const t of targets) if (t.workspace === workspace) return t;
  return null;
}

// worktreeSelectable is a repository target's worktree a session may go to:
// listed and either not the source's own, or the source's own when Clone may
// fork in place (current_clone from a daemon that admits it).
export function worktreeSelectable(
  t: MigrationTarget,
  path: string,
  mode: MigrationMode = "move",
  currentClone = false,
): boolean {
  return t.repo && t.worktrees.some((w) => w.path === path && (!w.current || (mode === "clone" && currentClone)));
}

function currentWorktree(t: MigrationTarget): MigrationWorktree | null {
  if (!t.repo) return null;
  return t.worktrees.find((w) => w.current) ?? null;
}

// currentSelection is the source's own admitted worktree or plain root, if
// the preview lists it.
export function currentSelection(targets: MigrationTarget[]): MigrationSelection | null {
  for (const t of targets) {
    if (!t.repo) {
      if (t.current) return { workspace: t.workspace, worktree: "" };
      continue;
    }
    const cur = currentWorktree(t);
    if (cur) return { workspace: t.workspace, worktree: cur.path };
  }
  return null;
}

// isCurrentSelection reports whether sel names the source's own root.
export function isCurrentSelection(targets: MigrationTarget[], sel: MigrationSelection): boolean {
  if (!sel.workspace) return false;
  const t = findTarget(targets, sel.workspace);
  if (!t) return false;
  if (!t.repo) return t.current && !sel.worktree;
  return t.worktrees.some((w) => w.path === sel.worktree && w.current);
}

// targetDisabledReason is the localized reason a workspace target cannot be
// chosen in mode; "" when it has a selectable destination. Clone unlocks the
// source's own root only when the daemon reported current_clone; Move never
// allows the same root.
export function targetDisabledReason(t: MigrationTarget, mode: MigrationMode = "move", currentClone = false): string {
  if (!t.repo) {
    if (t.current) {
      if (mode === "clone" && currentClone) return "";
      if (mode === "move" && currentClone) return "same_root";
      return t.disabled || "no_target";
    }
    return t.disabled;
  }
  if (t.worktrees.some((w) => !w.current || (mode === "clone" && currentClone))) return "";
  if (t.disabled) {
    if (currentWorktree(t) && currentClone) return mode === "move" ? "same_root" : t.disabled;
    return t.disabled;
  }
  return "";
}

function pickWorktree(t: MigrationTarget, want: string, mode: MigrationMode = "move", currentClone = false): string {
  if (!t.repo) return "";
  if (want) {
    if (worktreeSelectable(t, want, mode, currentClone)) return want;
    // Leave an explicitly wanted worktree unselected when it is not among the
    // preview's admitted worktrees, so the gate shows no_target rather than
    // silently falling back to the workspace default.
    if (!t.worktrees.some((w) => w.path === want)) return "";
  }
  if (mode === "clone" && currentClone) {
    const cur = currentWorktree(t);
    if (cur) return cur.path;
  }
  return t.default;
}

// selectTarget preselects the dialog's target: an explicit drop workspace
// selects that workspace only (returning empty rather than substituting
// another workspace when missing from targets or when an explicit worktree
// targets a plain folder, and leaving worktree empty when an explicit
// worktree is missing from a repo); an explicit worktree without a workspace
// also stays unselected rather than falling back. When no explicit drop
// target was supplied (menu-opened), Clone with current_clone preselects the
// source's own worktree/plain root for an in-place fork; otherwise it selects
// the first enabled workspace in rail order, else the first one, with its
// default worktree.
export function selectTarget(
  targets: MigrationTarget[],
  want: Partial<MigrationSelection> = {},
  mode: MigrationMode = "move",
  currentClone = false,
): MigrationSelection {
  if (want.workspace) {
    const wanted = findTarget(targets, want.workspace);
    if (!wanted || (want.worktree && !wanted.repo)) return { workspace: "", worktree: "" };
    return { workspace: wanted.workspace, worktree: pickWorktree(wanted, want.worktree || "", mode, currentClone) };
  }
  if (want.worktree) return { workspace: "", worktree: "" };
  if (mode === "clone" && currentClone) {
    const cur = currentSelection(targets);
    if (cur) return cur;
  }
  const t = targets.find((x) => !targetDisabledReason(x, mode, currentClone)) || targets[0] || null;
  if (!t) return { workspace: "", worktree: "" };
  return { workspace: t.workspace, worktree: pickWorktree(t, "", mode, currentClone) };
}

// reselectWorkspace is the selection after the user picks workspace.
export function reselectWorkspace(
  targets: MigrationTarget[],
  workspace: string,
  mode: MigrationMode = "move",
  currentClone = false,
): MigrationSelection {
  const t = findTarget(targets, workspace);
  return t ? { workspace, worktree: pickWorktree(t, "", mode, currentClone) } : { workspace: "", worktree: "" };
}

// targetRoot is the target_root the execute route takes for sel: a plain
// folder's own path (only when no explicit worktree is selected; its root
// stays available to Clone when current_clone admits it), a repository's
// picked worktree (the source's own only for Clone with current_clone); ""
// when there is none.
export function targetRoot(
  targets: MigrationTarget[],
  sel: MigrationSelection,
  mode: MigrationMode = "move",
  currentClone = false,
): string {
  const t = findTarget(targets, sel.workspace);
  if (!t) return "";
  if (!t.repo) {
    if (sel.worktree) return "";
    if (t.current) return mode === "clone" && currentClone ? t.workspace : "";
    return t.disabled ? "" : t.default;
  }
  return worktreeSelectable(t, sel.worktree, mode, currentClone) ? sel.worktree : "";
}

// targetFailureReason explains why sel has no target_root in mode.
export function targetFailureReason(
  targets: MigrationTarget[],
  sel: MigrationSelection,
  mode: MigrationMode = "move",
  currentClone = false,
): string {
  if (targetRoot(targets, sel, mode, currentClone)) return "";
  if (mode === "move" && currentClone && isCurrentSelection(targets, sel)) return "same_root";
  const t = findTarget(targets, sel.workspace);
  if (t) {
    const reason = targetDisabledReason(t, mode, currentClone);
    if (reason) return reason;
  }
  return "no_target";
}

// migrationGate decides whether submit is on for mode.
export function migrationGate(
  p: MigrationPreview | null,
  mode: MigrationMode,
  sel: MigrationSelection,
  busy: boolean,
  failed: boolean,
): MigrationGate {
  if (busy) return { ok: false, reason: "busy" };
  if (failed) return { ok: false, reason: "error" };
  if (!p) return { ok: false, reason: "loading" };
  if (!p.eligible) return { ok: false, reason: p.ineligible || "unknown" };
  if (!readyFor(p, mode)) return { ok: false, reason: "blocked" };
  if (!targetRoot(p.targets, sel, mode, p.currentClone)) {
    return { ok: false, reason: targetFailureReason(p.targets, sel, mode, p.currentClone) };
  }
  return { ok: true, reason: "" };
}

// worktreeLabel names a worktree in the picker: its branch, else the last
// part of its path.
export function worktreeLabel(w: MigrationWorktree): string {
  if (w.branch) return w.branch;
  const parts = w.path.split(/[\\/]+/).filter(Boolean);
  return parts[parts.length - 1] ?? w.path;
}
