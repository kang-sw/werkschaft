// Core workflow.mode snapshot helpers, DOM readers, and summary renderer.
// Re-exported by ../workflow-mode-ui.ts (and window.WsWorkflowModeUI).

export interface GlobalWorkflowMode {
  configured_mode: string;
  source_scope: string;
}

export interface WorkspaceWorkflowMode {
  configured_mode: string;
  effective_mode: string;
  source_scope: string;
  fallback: boolean;
  fallback_reason: string;
}

export interface WorkflowModeMeta {
  id: string;
  display_order: number;
  title_key: string;
  summary_key: string;
  badge_key: string;
  hidden_tutorial_chapters: string[];
  non_sw_onboarding_copy: boolean;
}

export interface WorkflowModeSnapshot {
  global_workflow_mode?: GlobalWorkflowMode | null;
  workspace_workflow_mode?: WorkspaceWorkflowMode | null;
  modes?: WorkflowModeMeta[] | null;
}

export type TranslateFn = (key: string, ...args: unknown[]) => string;

export type ModeAccent = "ok" | "primary" | "warn";

export interface Page0SelectResult {
  ok: boolean;
  error?: string;
}

export interface RenderPage0Options {
  container: HTMLElement;
  snapshot: WorkflowModeSnapshot | null | undefined;
  t: TranslateFn;
  onSelect: (modeId: string) => Promise<Page0SelectResult> | Page0SelectResult;
  onBack?: () => void;
  onOpenSettings?: (href: string) => void;
  canReturn?: boolean;
  doc?: Document;
}

export interface Page0Handle {
  update: (snapshot: WorkflowModeSnapshot | null | undefined, opts?: { canReturn?: boolean }) => void;
  dispose: () => void;
}

const DEFAULT_MODE = "wsflow";
export const NON_GIT_FALLBACK_REASON = "non_git_workspace";


export function cleanStr(value: unknown): string {
  return typeof value === "string" ? value.trim() : "";
}

export function translate(t: TranslateFn | undefined, key: string, ...args: unknown[]): string {
  if (typeof t === "function") return t(key, ...args);
  return key;
}

export function effectiveMode(snapshot: WorkflowModeSnapshot | null | undefined): string {
  const ws = snapshot?.workspace_workflow_mode;
  const eff = cleanStr(ws?.effective_mode);
  if (eff) return eff;
  const wsCfg = cleanStr(ws?.configured_mode);
  if (wsCfg) return wsCfg;
  const globCfg = cleanStr(snapshot?.global_workflow_mode?.configured_mode);
  if (globCfg) return globCfg;
  return DEFAULT_MODE;
}

export function isPlainFolderFallback(snapshot: WorkflowModeSnapshot | null | undefined): boolean {
  const ws = snapshot?.workspace_workflow_mode;
  return ws?.fallback === true && ws?.fallback_reason === NON_GIT_FALLBACK_REASON;
}

export function fallbackBadge(
  snapshot: WorkflowModeSnapshot | null | undefined,
  t: TranslateFn,
  doc?: Document,
): HTMLElement | null {
  if (!isPlainFolderFallback(snapshot)) return null;
  const owner = doc || (typeof document !== "undefined" ? document : null);
  if (!owner) return null;
  const badge = owner.createElement("span");
  badge.className = "workflow-mode-fallback";
  badge.setAttribute("data-workflow-mode-fallback", NON_GIT_FALLBACK_REASON);
  badge.textContent = translate(t, "js.workflow.mode.fallback");
  const hint = translate(t, "js.workflow.mode.fallback_hint");
  if (hint) {
    badge.setAttribute("title", hint);
    badge.setAttribute("aria-label", hint);
  }
  return badge;
}

export function hasModeMetadata(snapshot: WorkflowModeSnapshot | null | undefined): boolean {
  const list = snapshot?.modes;
  if (!Array.isArray(list) || list.length === 0) return false;
  return list.some((m) => Boolean(m && cleanStr(m.id)));
}

export function sortedModes(snapshot: WorkflowModeSnapshot | null | undefined): WorkflowModeMeta[] {
  const list = snapshot?.modes;
  if (!Array.isArray(list)) return [];
  const indexed = list
    .filter((m): m is WorkflowModeMeta => Boolean(m && cleanStr(m.id)))
    .map((m, idx) => ({
      meta: {
        id: cleanStr(m.id),
        display_order: typeof m.display_order === "number" && Number.isFinite(m.display_order) ? m.display_order : idx,
        title_key: cleanStr(m.title_key),
        summary_key: cleanStr(m.summary_key),
        badge_key: cleanStr(m.badge_key),
        hidden_tutorial_chapters: Array.isArray(m.hidden_tutorial_chapters)
          ? m.hidden_tutorial_chapters.filter((c): c is string => typeof c === "string" && c.trim() !== "")
          : [],
        non_sw_onboarding_copy: m.non_sw_onboarding_copy === true,
      },
      idx,
    }));
  indexed.sort((a, b) => a.meta.display_order - b.meta.display_order || a.idx - b.idx);
  return indexed.map((entry) => entry.meta);
}

export function modeMetaById(
  snapshot: WorkflowModeSnapshot | null | undefined,
  modeId?: string,
): WorkflowModeMeta | null {
  const target = cleanStr(modeId) || effectiveMode(snapshot);
  const modes = sortedModes(snapshot);
  for (const mode of modes) {
    if (mode.id === target) return mode;
  }
  return null;
}

export function isNonSWCopy(
  snapshot: WorkflowModeSnapshot | null | undefined,
  modeId?: string,
): boolean {
  const meta = modeMetaById(snapshot, modeId);
  return meta ? meta.non_sw_onboarding_copy === true : false;
}

export function hiddenTutorialChapters(
  snapshot: WorkflowModeSnapshot | null | undefined,
  modeId?: string,
): string[] {
  const meta = modeMetaById(snapshot, modeId);
  return meta ? meta.hidden_tutorial_chapters.slice() : [];
}

export function visibleTutorialChapters<T extends { id: string }>(
  chapters: readonly T[],
  snapshot: WorkflowModeSnapshot | null | undefined,
  modeId?: string,
): T[] {
  if (!Array.isArray(chapters)) return [];
  const hidden = hiddenTutorialChapters(snapshot, modeId);
  if (hidden.length === 0) return chapters.slice();
  const hiddenSet = new Set(hidden);
  return chapters.filter((chapter) => !hiddenSet.has(chapter.id));
}

export function globalConfiguredMode(
  globalSnapshot: WorkflowModeSnapshot | null | undefined,
): { mode: string; explicit: boolean; sourceScope: string } {
  const glob = globalSnapshot?.global_workflow_mode;
  const sourceScope = cleanStr(glob?.source_scope) || "builtin";
  const mode = cleanStr(glob?.configured_mode) || DEFAULT_MODE;
  return {
    mode,
    explicit: sourceScope !== "builtin",
    sourceScope,
  };
}

export function shouldShowPage0(
  globalSnapshot: WorkflowModeSnapshot | null | undefined,
  completed: boolean,
): boolean {
  if (completed) return false;
  if (!hasModeMetadata(globalSnapshot)) return false;
  const scope = cleanStr(globalSnapshot?.global_workflow_mode?.source_scope);
  return scope === "builtin";
}

export function modeAccent(modeId: string): ModeAccent {
  if (modeId === "vanilla") return "ok";
  if (modeId === "wsflow") return "primary";
  return "warn";
}

export function localizedModeTitle(
  snapshot: WorkflowModeSnapshot | null | undefined,
  t: TranslateFn,
  modeId?: string,
): string {
  const id = cleanStr(modeId) || effectiveMode(snapshot);
  const meta = modeMetaById(snapshot, id);
  if (meta && meta.title_key) {
    const label = translate(t, meta.title_key);
    if (label) return label;
  }
  return id;
}

export interface RenderModeBarOptions {
  container: HTMLElement;
  snapshot: WorkflowModeSnapshot | null | undefined;
  t: TranslateFn;
  onSwitch: () => void;
  doc?: Document;
}

export function modeSignature(snapshot: WorkflowModeSnapshot | null | undefined): string {
  const mode = effectiveMode(snapshot);
  const nonSW = isNonSWCopy(snapshot);
  const hidden = hiddenTutorialChapters(snapshot).join(",");
  const fb = isPlainFolderFallback(snapshot);
  const hasMeta = hasModeMetadata(snapshot);
  return `${mode}|${nonSW}|${hidden}|${fb}|${hasMeta}`;
}

export function hiddenChapterNote(
  chapters: readonly { id: string; group: string; label: string }[],
  groupId: string,
  snapshot: WorkflowModeSnapshot | null | undefined,
  t: TranslateFn,
  doc?: Document,
): HTMLElement | null {
  if (groupId !== "advanced") return null;
  const hidden = hiddenTutorialChapters(snapshot);
  if (hidden.length === 0) return null;
  const hiddenSet = new Set(hidden);
  const labels = chapters
    .filter((c) => c.group === groupId && hiddenSet.has(c.id))
    .map((c) => translate(t, c.label));
  if (labels.length === 0) return null;
  const owner = doc || (typeof document !== "undefined" ? document : null);
  if (!owner) return null;
  const note = owner.createElement("p");
  note.className = "wob-toc-muted-note";
  note.setAttribute("data-workflow-mode-hidden-note", "1");
  note.textContent = translate(t, "js.onboarding.toc.hidden_in_mode", labels.join(" · "));
  return note;
}

export function chapterLabelKey(chapter: { id: string; label: string }, nonSW: boolean): string {
  if (nonSW && chapter.id === "workflow") return "js.onboarding.step.workflow_non_sw";
  if (nonSW && chapter.id === "tier-routing") return "js.onboarding.step.tier_routing_non_sw";
  return chapter.label;
}

export function projectSnapshotUrl(info: { target?: string; worktree?: string; session?: string } | null | undefined): string {
  const target = cleanStr(info?.target);
  if (!target) return "";
  let qs = "?scope=project&target=" + encodeURIComponent(target);
  const worktree = cleanStr(info?.worktree);
  const session = cleanStr(info?.session);
  if (worktree) {
    qs += "&worktree=" + encodeURIComponent(worktree);
    if (session) qs += "&session=" + encodeURIComponent(session);
  }
  return "/api/config/snapshot" + qs;
}

export interface ActiveProjectInfo {
  target: string;
  name: string;
  worktree: string;
  session: string;
}

export interface WorkflowModeStateMessage {
  wsShell: "workflow-mode-state";
  target: string;
  worktree: string;
  session: string;
  effectiveMode: string;
  configuredMode: string;
  sourceScope: string;
  fallback: boolean;
  fallbackReason: string;
}

export interface RenderWorkflowModeSummaryOptions {
  snapshot: WorkflowModeSnapshot | null | undefined;
  entry?: { value?: unknown; source_scope?: string } | null;
  scope?: string;
  scopeName?: (scope: string) => string;
  t: TranslateFn;
  doc?: Document;
}

export interface WorkspaceFallbackBadgeControllerOptions {
  doc: Document;
  getRailRoot: () => ParentNode | null;
  getRoute: () => { pathname: string; rid: string };
  getBaseWorkspace?: (doc: ParentNode) => Partial<ActiveProjectInfo> | null | undefined;
  fetchSnapshot: (url: string) => Promise<WorkflowModeSnapshot | null>;
  t: TranslateFn;
  isHomeManaged?: (pathname: string, rid: string) => boolean;
}

export interface WorkspaceFallbackBadgeController {
  sync: () => void;
  onMessage: (msg: Partial<WorkflowModeStateMessage> | null | undefined, fromSettings?: boolean) => void;
  onRouteChange: () => void;
  onSettingsClosed: () => void;
  onRailMutated: () => void;
  invalidate: () => void;
  dispose: () => void;
}

function readSectionTargetAndName(ws: Element | null): { target: string; name: string } {
  if (!ws || typeof ws.querySelector !== "function") return { target: "", name: "" };
  const proj = ws.querySelector('.wsbar [data-scope-entry="project"]') as HTMLElement | null;
  const target = cleanStr(proj?.dataset?.settingsTarget);
  const nm = ws.querySelector(".wsbar .nm");
  const name = cleanStr(nm?.textContent);
  return { target, name };
}

function readRowSessionGear(row: Element): HTMLElement | null {
  if (typeof row.querySelectorAll !== "function") return null;
  const gears = row.querySelectorAll('[data-scope-entry="session"]');
  for (let i = 0; i < gears.length; i++) {
    const candidate = gears[i] as HTMLElement;
    if (typeof candidate.closest !== "function" || candidate.closest(".rs") === row) {
      return candidate;
    }
  }
  return null;
}

function readWorktreeTarget(node: Element): string {
  const rwt = typeof node.closest === "function" ? node.closest(".rwt") : null;
  const repo = rwt && typeof rwt.querySelector === "function"
    ? (rwt.querySelector('[data-scope-entry="repo"][data-settings-target]') as HTMLElement | null)
    : null;
  return cleanStr(repo?.dataset?.settingsTarget);
}

export function activeWorkspaceKey(
  info: { target?: string; worktree?: string; session?: string } | null | undefined,
): string {
  const target = cleanStr(info?.target);
  if (!target) return "";
  return `${target}|${cleanStr(info?.worktree)}|${cleanStr(info?.session)}`;
}

export function resolveActiveProjectInfo(
  doc: ParentNode | null | undefined,
  base?: Partial<ActiveProjectInfo> | null,
): ActiveProjectInfo {
  const info: ActiveProjectInfo = {
    target: cleanStr(base?.target),
    name: cleanStr(base?.name),
    worktree: cleanStr(base?.worktree),
    session: cleanStr(base?.session),
  };
  if (!doc || typeof doc.querySelector !== "function") return info;

  const row = doc.querySelector('.rail .rws .rs.cur, .rail .rws .rs[data-active="1"]');
  if (row) {
    const rowWs = typeof row.closest === "function" ? row.closest(".rws") : null;
    const wsMeta = readSectionTargetAndName(rowWs);
    if (info.target && wsMeta.target && wsMeta.target !== info.target) {
      return info;
    }
    if (!info.target && wsMeta.target) info.target = wsMeta.target;
    if (!info.name && wsMeta.name) info.name = wsMeta.name;

    const gear = readRowSessionGear(row);
    const wt = cleanStr(gear?.dataset?.settingsWorktree);
    const sess = cleanStr(gear?.dataset?.settingsTarget);
    if (wt && sess) {
      info.worktree = wt;
      info.session = sess;
      return info;
    }

    info.session = "";
    const repoWt = readWorktreeTarget(row);
    if (repoWt) info.worktree = repoWt;
    return info;
  }

  const wtHead = doc.querySelector(".rail .rws .wthd.worktree-selected");
  if (wtHead) {
    const wtWs = typeof wtHead.closest === "function" ? wtHead.closest(".rws") : null;
    const wsMeta = readSectionTargetAndName(wtWs);
    if (info.target && wsMeta.target && wsMeta.target !== info.target) {
      return info;
    }
    if (!info.target && wsMeta.target) info.target = wsMeta.target;
    if (!info.name && wsMeta.name) info.name = wsMeta.name;
    info.session = "";
    const repoWt = readWorktreeTarget(wtHead);
    if (repoWt) info.worktree = repoWt;
  }
  return info;
}

export function resolveShellWorkspaceContext(
  doc: ParentNode | null | undefined,
  railRoot: ParentNode | null | undefined,
  pathname: string,
  rid: string,
  base?: Partial<ActiveProjectInfo> | null,
): ActiveProjectInfo {
  const cleanPath = cleanStr(pathname) || "/";
  const cleanRid = cleanStr(rid);
  if (!railRoot || typeof railRoot.querySelector !== "function") {
    return { target: "", name: "", worktree: "", session: "" };
  }

  if (cleanRid || cleanPath.startsWith("/s/")) {
    let row: Element | null = null;
    if (cleanRid) {
      const safeRid = cleanRid.replace(/["\\]/g, "");
      row = railRoot.querySelector(`.rws .rs[data-rid="${safeRid}"]`);
    }
    if (!row) {
      row = railRoot.querySelector('.rws .rs.cur, .rws .rs[data-active="1"]');
    }
    if (!row) return { target: "", name: "", worktree: "", session: "" };
    const ws = typeof row.closest === "function" ? row.closest(".rws") : null;
    const wsMeta = readSectionTargetAndName(ws);
    if (!wsMeta.target) return { target: "", name: "", worktree: "", session: "" };
    const gear = readRowSessionGear(row);
    const wt = cleanStr(gear?.dataset?.settingsWorktree);
    const sess = cleanStr(gear?.dataset?.settingsTarget);
    if (wt && sess) {
      return { target: wsMeta.target, name: wsMeta.name, worktree: wt, session: sess };
    }
    return { target: wsMeta.target, name: wsMeta.name, worktree: readWorktreeTarget(row), session: "" };
  }

  if (cleanPath.startsWith("/w/")) {
    const wtHead = railRoot.querySelector(".rws .wthd.worktree-selected");
    if (!wtHead) return { target: "", name: "", worktree: "", session: "" };
    const ws = typeof wtHead.closest === "function" ? wtHead.closest(".rws") : null;
    const wsMeta = readSectionTargetAndName(ws);
    if (!wsMeta.target) return { target: "", name: "", worktree: "", session: "" };
    return { target: wsMeta.target, name: wsMeta.name, worktree: readWorktreeTarget(wtHead), session: "" };
  }

  if (cleanPath === "/") {
    return resolveActiveProjectInfo(doc || railRoot, base);
  }

  return { target: "", name: "", worktree: "", session: "" };
}

export function mergeWorkflowModeSnapshot(
  primary: WorkflowModeSnapshot | null | undefined,
  projectSnap: WorkflowModeSnapshot | null | undefined,
  hasPrimaryWorkspaceContext: boolean,
): WorkflowModeSnapshot | null {
  if (!primary) return projectSnap || null;
  if (hasPrimaryWorkspaceContext || !projectSnap) return primary;
  if (!projectSnap.workspace_workflow_mode) return primary;
  return {
    ...primary,
    workspace_workflow_mode: projectSnap.workspace_workflow_mode,
    modes: hasModeMetadata(primary) ? primary.modes : projectSnap.modes,
  };
}

export function workflowModeStatePayload(
  info: { target?: string; worktree?: string; session?: string } | null | undefined,
  snapshot: WorkflowModeSnapshot | null | undefined,
): WorkflowModeStateMessage | null {
  const target = cleanStr(info?.target);
  const ws = snapshot?.workspace_workflow_mode;
  if (!target || !ws) return null;
  return {
    wsShell: "workflow-mode-state",
    target,
    worktree: cleanStr(info?.worktree),
    session: cleanStr(info?.session),
    effectiveMode: cleanStr(ws.effective_mode) || effectiveMode(snapshot),
    configuredMode: cleanStr(ws.configured_mode),
    sourceScope: cleanStr(ws.source_scope),
    fallback: ws.fallback === true,
    fallbackReason: cleanStr(ws.fallback_reason),
  };
}

export function snapshotFromStateMessage(
  msg: Partial<WorkflowModeStateMessage> | null | undefined,
): WorkflowModeSnapshot | null {
  if (!msg || !cleanStr(msg.target)) return null;
  return {
    workspace_workflow_mode: {
      configured_mode: cleanStr(msg.configuredMode),
      effective_mode: cleanStr(msg.effectiveMode) || DEFAULT_MODE,
      source_scope: cleanStr(msg.sourceScope) || "builtin",
      fallback: msg.fallback === true,
      fallback_reason: cleanStr(msg.fallbackReason),
    },
  };
}

export function postWorkflowModeState(
  win: Window | null | undefined,
  info: { target?: string; worktree?: string; session?: string } | null | undefined,
  snapshot: WorkflowModeSnapshot | null | undefined,
): boolean {
  const payload = workflowModeStatePayload(info, snapshot);
  if (!payload || !win || !win.parent || win.parent === win) return false;
  try {
    win.parent.postMessage(payload, win.location.origin);
    return true;
  } catch {
    return false;
  }
}

export function renderWorkflowModeSummary(
  options: RenderWorkflowModeSummaryOptions,
): HTMLElement | null {
  const { snapshot, entry, scopeName, t } = options;
  if (!snapshot || (!hasModeMetadata(snapshot) && !snapshot.workspace_workflow_mode && !snapshot.global_workflow_mode)) {
    return null;
  }
  const owner = options.doc || (typeof document !== "undefined" ? document : null);
  if (!owner) return null;

  const ws = snapshot.workspace_workflow_mode;
  const glob = snapshot.global_workflow_mode;
  const eff = effectiveMode(snapshot);
  const configured = cleanStr(ws?.configured_mode) || cleanStr(glob?.configured_mode) || cleanStr(entry?.value) || eff;
  const srcScope = cleanStr(ws?.source_scope) || cleanStr(glob?.source_scope) || cleanStr(entry?.source_scope) || "builtin";
  const formatScope = (s: string): string => (typeof scopeName === "function" ? scopeName(s) : s);

  const wrap = owner.createElement("div");
  wrap.className = "workflow-mode-summary";
  wrap.setAttribute("data-workflow-mode-summary", "1");

  const pills = owner.createElement("div");
  pills.className = "workflow-mode-pills";

  const effPill = owner.createElement("span");
  effPill.className = "workflow-mode-pill";
  effPill.setAttribute("data-accent", modeAccent(eff));
  effPill.setAttribute("data-workflow-mode-effective", eff);
  effPill.textContent = translate(t, "js.settings.workflow_mode.effective", localizedModeTitle(snapshot, t, eff));
  pills.appendChild(effPill);

  const cfgPill = owner.createElement("span");
  cfgPill.className = "workflow-mode-pill is-source";
  cfgPill.setAttribute("data-workflow-mode-configured", configured);
  cfgPill.setAttribute("data-workflow-mode-source", srcScope);
  cfgPill.textContent = translate(
    t,
    "js.settings.workflow_mode.configured",
    formatScope(srcScope),
    localizedModeTitle(snapshot, t, configured),
  );
  pills.appendChild(cfgPill);

  const fb = fallbackBadge(snapshot, t, owner);
  if (fb) pills.appendChild(fb);
  wrap.appendChild(pills);

  if (fb) {
    const note = owner.createElement("p");
    note.className = "workflow-mode-fallback-note";
    note.setAttribute("data-workflow-mode-fallback-note", "1");
    note.textContent = translate(t, "js.workflow.mode.fallback_hint");
    wrap.appendChild(note);
  }

  return wrap;
}

