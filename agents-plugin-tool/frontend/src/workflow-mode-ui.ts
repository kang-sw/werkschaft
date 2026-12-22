// Typed workflow.mode snapshot helpers, shared fallback badge, Tier Routing
// mode filter helpers, and Home Page 0 mode selector. Built as classic global
// window.WsWorkflowModeUI for both the dashboard script (ahead of onboarding)
// and SettingsScript (ahead of settings and tier consumers). Classic callers
// degrade gracefully when this bundle or snapshot mode metadata is absent.

import {
  TIER_MODE_FILTERS,
  countTierRolesByMode,
  defaultTierModeFilter,
  effectiveNodeModes,
  filterTierRoutingNodes,
  filterTierRoutingView,
  isTierEdgeKeyVisible,
  isTierFocusVisible,
  isTierNodeVisible,
  isTierNodeVisibleInView,
  normalizeTierModeFilter,
} from "./lib/tier-mode-filter.ts";
import type {
  TierFocusLike,
  TierModeFilter,
  TierModeNodeLike,
  TierModeRoleCounts,
  TierModeSnapshotLike,
  TierModeViewLike,
} from "./lib/tier-mode-filter.ts";

export {
  TIER_MODE_FILTERS,
  countTierRolesByMode,
  defaultTierModeFilter,
  effectiveNodeModes,
  filterTierRoutingNodes,
  filterTierRoutingView,
  isTierEdgeKeyVisible,
  isTierFocusVisible,
  isTierNodeVisible,
  isTierNodeVisibleInView,
  normalizeTierModeFilter,
};
export type {
  TierFocusLike,
  TierModeFilter,
  TierModeNodeLike,
  TierModeRoleCounts,
  TierModeSnapshotLike,
  TierModeViewLike,
};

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
const NON_GIT_FALLBACK_REASON = "non_git_workspace";

// Literal i18n keys for built-in Page 0 card details so static i18n scanners
// track every referenced key without dynamic template concatenation.
interface ModeCardDetailKeys {
  subtitle: string;
  highlights: readonly string[];
  note: string;
}

const MODE_CARD_DETAILS: Record<string, ModeCardDetailKeys> = {
  vanilla: {
    subtitle: "js.onboarding.page0.card.vanilla.subtitle",
    highlights: [
      "js.onboarding.page0.card.vanilla.h1",
      "js.onboarding.page0.card.vanilla.h2",
      "js.onboarding.page0.card.vanilla.h3",
    ],
    note: "js.onboarding.page0.card.vanilla.note",
  },
  wsflow: {
    subtitle: "js.onboarding.page0.card.wsflow.subtitle",
    highlights: [
      "js.onboarding.page0.card.wsflow.h1",
      "js.onboarding.page0.card.wsflow.h2",
      "js.onboarding.page0.card.wsflow.h3",
    ],
    note: "js.onboarding.page0.card.wsflow.note",
  },
};

function cleanStr(value: unknown): string {
  return typeof value === "string" ? value.trim() : "";
}

function translate(t: TranslateFn | undefined, key: string, ...args: unknown[]): string {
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

export function syncWorkspaceFallbackBadge(
  railRoot: ParentNode | null | undefined,
  activeTarget: string,
  snapshot: WorkflowModeSnapshot | null | undefined,
  t: TranslateFn,
  doc?: Document,
): boolean {
  if (!railRoot || typeof railRoot.querySelectorAll !== "function") return false;
  const owner = doc || (typeof document !== "undefined" ? document : null);
  const wantTarget = cleanStr(activeTarget);
  const wantFallback = Boolean(wantTarget && isPlainFolderFallback(snapshot));
  if (!wantFallback) {
    const stale = railRoot.querySelectorAll("[data-workflow-mode-fallback]");
    for (let j = 0; j < stale.length; j++) stale[j]?.remove();
    return false;
  }
  const sections = railRoot.querySelectorAll(".rws");
  let displayed = false;

  for (let i = 0; i < sections.length; i++) {
    const ws = sections[i];
    if (!ws || typeof ws.querySelector !== "function") continue;
    const bar = ws.querySelector(".wsbar");
    if (!bar || typeof bar.querySelectorAll !== "function") continue;

    const proj = bar.querySelector('[data-scope-entry="project"]') as HTMLElement | null;
    const target = cleanStr(proj?.dataset?.settingsTarget);
    const existing = bar.querySelectorAll("[data-workflow-mode-fallback]");
    const match = wantFallback && target !== "" && target === wantTarget;

    if (!match) {
      for (let j = 0; j < existing.length; j++) existing[j]?.remove();
      continue;
    }

    const expectedText = translate(t, "js.workflow.mode.fallback");
    const expectedHint = translate(t, "js.workflow.mode.fallback_hint");
    const first = existing[0];
    if (
      existing.length === 1 &&
      first &&
      first.getAttribute("data-workflow-mode-fallback") === NON_GIT_FALLBACK_REASON &&
      first.textContent === expectedText &&
      first.getAttribute("title") === expectedHint
    ) {
      displayed = true;
      continue;
    }

    for (let j = 0; j < existing.length; j++) existing[j]?.remove();
    const badge = fallbackBadge(snapshot, t, owner || undefined);
    if (!badge) continue;
    const anchor = bar.querySelector(".r-config-gear") || bar.querySelector(".ct");
    if (anchor && anchor.parentNode === bar) {
      bar.insertBefore(badge, anchor);
    } else {
      bar.appendChild(badge);
    }
    displayed = true;
  }

  return displayed;
}

const MAX_WORKSPACE_MODE_CACHE = 16;

type WorkspaceFallbackBadgeState = "fallback" | "none" | "failed";

// Reused constant snapshot so the controller caches only scalar badge states.
const FALLBACK_BADGE_SNAPSHOT: WorkflowModeSnapshot = {
  workspace_workflow_mode: {
    configured_mode: "",
    effective_mode: "",
    source_scope: "",
    fallback: true,
    fallback_reason: NON_GIT_FALLBACK_REASON,
  },
};

function badgeStateFromSnapshot(
  snap: WorkflowModeSnapshot | null | undefined,
): WorkspaceFallbackBadgeState {
  if (!snap || !snap.workspace_workflow_mode) return "failed";
  return isPlainFolderFallback(snap) ? "fallback" : "none";
}

function badgeStateFromMessage(
  msg: Partial<WorkflowModeStateMessage> | null | undefined,
): WorkspaceFallbackBadgeState | null {
  if (!msg || !cleanStr(msg.target)) return null;
  return msg.fallback === true && cleanStr(msg.fallbackReason) === NON_GIT_FALLBACK_REASON
    ? "fallback"
    : "none";
}

export function createWorkspaceFallbackBadgeController(
  options: WorkspaceFallbackBadgeControllerOptions,
): WorkspaceFallbackBadgeController {
  const { doc, getRailRoot, getRoute, getBaseWorkspace, fetchSnapshot, t, isHomeManaged } = options;
  const cache = new Map<string, WorkspaceFallbackBadgeState>();
  let inflightKey = "";
  let lastRouteKey = "";
  let fetchGen = 0;
  let disposed = false;

  function cacheSet(key: string, state: WorkspaceFallbackBadgeState): void {
    cache.delete(key);
    cache.set(key, state);
    while (cache.size > MAX_WORKSPACE_MODE_CACHE) {
      const oldest = cache.keys().next().value;
      if (oldest === undefined) break;
      cache.delete(oldest);
    }
  }

  function applyState(
    railRoot: ParentNode,
    target: string,
    state: WorkspaceFallbackBadgeState,
  ): void {
    if (state === "fallback") {
      syncWorkspaceFallbackBadge(railRoot, target, FALLBACK_BADGE_SNAPSHOT, t, doc);
      return;
    }
    syncWorkspaceFallbackBadge(railRoot, "", null, t, doc);
  }

  function activeContext(): { info: ActiveProjectInfo; key: string; railRoot: ParentNode | null; pathname: string; rid: string } {
    const railRoot = getRailRoot();
    const route = getRoute();
    const pathname = cleanStr(route?.pathname) || "/";
    const rid = cleanStr(route?.rid);
    const base = pathname === "/" && !rid && typeof getBaseWorkspace === "function"
      ? getBaseWorkspace(doc)
      : null;
    const info = resolveShellWorkspaceContext(doc, railRoot, pathname, rid, base);
    return { info, key: activeWorkspaceKey(info), railRoot, pathname, rid };
  }

  function shouldFetch(pathname: string, rid: string): boolean {
    if (typeof isHomeManaged === "function") {
      return !isHomeManaged(pathname, rid);
    }
    return !(pathname === "/" && !rid);
  }

  function sync(allowFetch: boolean): void {
    if (disposed) return;
    const { info, key, railRoot, pathname, rid } = activeContext();
    if (!railRoot) return;
    if (!key) {
      syncWorkspaceFallbackBadge(railRoot, "", null, t, doc);
      return;
    }
    if (allowFetch && !lastRouteKey) lastRouteKey = key;
    const cached = cache.get(key);
    if (cached !== undefined) {
      applyState(railRoot, info.target, cached);
      return;
    }
    // Always clear any stale badge from previous active workspace immediately.
    syncWorkspaceFallbackBadge(railRoot, "", null, t, doc);
    if (!allowFetch || !shouldFetch(pathname, rid)) return;
    if (inflightKey === key) return;
    const url = projectSnapshotUrl(info);
    if (!url) return;
    const gen = ++fetchGen;
    inflightKey = key;
    Promise.resolve(fetchSnapshot(url))
      .then((snap) => {
        if (disposed || gen !== fetchGen) return;
        if (inflightKey === key) inflightKey = "";
        const nextState = badgeStateFromSnapshot(snap);
        cacheSet(key, nextState);
        const now = activeContext();
        if (now.key === key && now.railRoot) {
          applyState(now.railRoot, now.info.target, nextState);
        }
      })
      .catch(() => {
        if (disposed || gen !== fetchGen) return;
        if (inflightKey === key) inflightKey = "";
        cacheSet(key, "failed");
      });
  }

  return {
    sync() {
      if (disposed) return;
      const { key } = activeContext();
      if (key) lastRouteKey = key;
      sync(true);
    },
    onMessage(msg, fromSettings) {
      if (disposed) return;
      const nextState = badgeStateFromMessage(msg);
      if (nextState === null || !msg) return;
      const msgKey = activeWorkspaceKey({ target: msg.target, worktree: msg.worktree, session: msg.session });
      if (!msgKey) return;
      const now = activeContext();
      const prev = cache.get(msgKey);
      if (
        (fromSettings && msgKey === now.key) ||
        (msgKey === now.key && prev !== undefined && prev !== "failed" && prev !== nextState)
      ) {
        cache.clear();
        fetchGen++;
        inflightKey = "";
      } else if (inflightKey === msgKey) {
        fetchGen++;
        inflightKey = "";
      }
      cacheSet(msgKey, nextState);
      if (msgKey === now.key) {
        sync(false);
      }
    },
    onRouteChange() {
      if (disposed) return;
      const { key } = activeContext();
      if (key && key !== lastRouteKey && cache.get(key) === "failed") {
        cache.delete(key);
      }
      if (key !== inflightKey) {
        fetchGen++;
        inflightKey = "";
      }
      lastRouteKey = key;
      sync(true);
    },
    onSettingsClosed() {
      cache.clear();
      fetchGen++;
      inflightKey = "";
      lastRouteKey = "";
      sync(true);
    },
    onRailMutated() {
      sync(true);
    },
    invalidate() {
      cache.clear();
      fetchGen++;
      inflightKey = "";
      lastRouteKey = "";
    },
    dispose() {
      disposed = true;
      cache.clear();
      fetchGen++;
      inflightKey = "";
      lastRouteKey = "";
    },
  };
}

export function renderModeBar(options: RenderModeBarOptions): boolean {
  const { container, snapshot, t, onSwitch } = options;
  container.textContent = "";
  if (!hasModeMetadata(snapshot)) {
    container.hidden = true;
    return false;
  }
  const owner = options.doc || container.ownerDocument || document;
  const effMode = effectiveMode(snapshot);
  const pill = owner.createElement("span");
  pill.className = "wob-mode-pill";
  pill.setAttribute("data-accent", modeAccent(effMode));
  pill.setAttribute("data-workflow-mode-pill", effMode);
  pill.textContent = translate(t, "js.onboarding.mode_bar.current", localizedModeTitle(snapshot, t, effMode));
  container.appendChild(pill);

  const fb = fallbackBadge(snapshot, t, owner);
  if (fb) container.appendChild(fb);

  const swBtn = owner.createElement("button");
  swBtn.type = "button";
  swBtn.className = "wob-btn wob-ghost wob-mode-switch";
  swBtn.setAttribute("data-workflow-mode-switch", "1");
  swBtn.textContent = translate(t, "js.onboarding.mode_bar.switch");
  swBtn.addEventListener("click", (e) => {
    e.preventDefault();
    onSwitch();
  });
  container.appendChild(swBtn);
  container.hidden = false;
  return true;
}

export function renderPage0(options: RenderPage0Options): Page0Handle {
  const { container, t, onSelect, onBack, onOpenSettings } = options;
  const owner = options.doc || container.ownerDocument || document;
  let currentSnap = options.snapshot;
  let canReturn = Boolean(options.canReturn);
  let busyModeId = "";
  let errorText = "";
  let disposed = false;
  let saveSeq = 0;

  function makeEl<K extends keyof HTMLElementTagNameMap>(
    tag: K,
    cls?: string,
    text?: string,
  ): HTMLElementTagNameMap[K] {
    const node = owner.createElement(tag);
    if (cls) node.className = cls;
    if (text != null && text !== "") node.textContent = text;
    return node;
  }

  function handleSelect(modeId: string): void {
    if (disposed || busyModeId) return;
    busyModeId = modeId;
    errorText = "";
    const seq = ++saveSeq;
    draw();
    let pending: Promise<Page0SelectResult>;
    try {
      pending = Promise.resolve(onSelect(modeId));
    } catch {
      pending = Promise.reject(new Error("select_failed"));
    }
    pending
      .then((res) => {
        if (disposed || seq !== saveSeq) return;
        busyModeId = "";
        if (!res || !res.ok) {
          errorText = cleanStr(res?.error) || translate(t, "js.onboarding.page0.save_failed");
          draw();
        }
      })
      .catch(() => {
        if (disposed || seq !== saveSeq) return;
        busyModeId = "";
        errorText = translate(t, "js.onboarding.page0.save_failed");
        draw();
      });
  }

  function draw(): void {
    if (disposed) return;
    container.textContent = "";

    const wrap = makeEl("div", "p0-wrap");
    wrap.setAttribute("data-workflow-mode-page0", "1");

    const head = makeEl("div", "p0-head");
    const headText = makeEl("div", "p0-head-text");
    headText.appendChild(makeEl("span", "p0-kicker", translate(t, "js.onboarding.page0.kicker")));
    const title = makeEl("h2", "p0-title", translate(t, "js.onboarding.page0.title"));
    title.id = "wob-p0-title";
    headText.appendChild(title);
    headText.appendChild(makeEl("p", "p0-lead", translate(t, "js.onboarding.page0.lead")));
    head.appendChild(headText);

    const glob = globalConfiguredMode(currentSnap);
    if ((canReturn || glob.explicit) && typeof onBack === "function") {
      const backBtn = makeEl("button", "wob-btn wob-ghost p0-back", translate(t, "js.onboarding.page0.back_to_hub"));
      backBtn.type = "button";
      backBtn.setAttribute("data-workflow-mode-back", "1");
      backBtn.disabled = Boolean(busyModeId);
      backBtn.addEventListener("click", (e) => {
        e.preventDefault();
        if (!busyModeId && !disposed) onBack();
      });
      head.appendChild(backBtn);
    }
    wrap.appendChild(head);

    if (errorText) {
      const err = makeEl("p", "wob-feedback p0-error", errorText);
      err.setAttribute("data-kind", "err");
      err.setAttribute("role", "alert");
      err.setAttribute("data-workflow-mode-error", "1");
      wrap.appendChild(err);
    }

    const modes = sortedModes(currentSnap);
    const grid = makeEl("div", "p0-grid");
    grid.setAttribute("data-count", String(modes.length));

    for (const mode of modes) {
      const selected = glob.explicit && glob.mode === mode.id;
      const isBusy = busyModeId === mode.id;
      const accent = modeAccent(mode.id);
      const details = MODE_CARD_DETAILS[mode.id];

      const card = makeEl("button", "p0-card");
      card.type = "button";
      card.setAttribute("data-workflow-mode-card", mode.id);
      card.setAttribute("data-accent", accent);
      card.setAttribute("data-selected", selected ? "true" : "false");
      card.disabled = Boolean(busyModeId);
      if (isBusy) card.setAttribute("aria-busy", "true");
      card.addEventListener("click", (e) => {
        e.preventDefault();
        handleSelect(mode.id);
      });

      const top = makeEl("div", "p0-card-top");
      const badgeText = mode.badge_key ? translate(t, mode.badge_key) : mode.id;
      top.appendChild(makeEl("span", "p0-card-badge", badgeText));
      if (selected) {
        top.appendChild(makeEl("span", "p0-current-pill", translate(t, "js.onboarding.page0.current_default")));
      }
      card.appendChild(top);

      const nameText = mode.title_key ? translate(t, mode.title_key) : mode.id;
      card.appendChild(makeEl("h3", "p0-card-name", nameText));

      if (details) {
        card.appendChild(makeEl("p", "p0-card-sub", translate(t, details.subtitle)));
      }
      if (mode.summary_key) {
        card.appendChild(makeEl("p", "p0-card-desc", translate(t, mode.summary_key)));
      }

      if (details && details.highlights.length > 0) {
        const ul = makeEl("ul", "p0-card-list");
        for (const hKey of details.highlights) {
          ul.appendChild(makeEl("li", "", translate(t, hKey)));
        }
        card.appendChild(ul);
      }

      const foot = makeEl("div", "p0-card-foot");
      foot.appendChild(makeEl("span", "p0-card-note", details ? translate(t, details.note) : ""));
      const ctaKey = isBusy
        ? "js.onboarding.saving"
        : selected
          ? "js.onboarding.page0.cta_open"
          : "js.onboarding.page0.cta_select";
      foot.appendChild(makeEl("span", "p0-card-cta", translate(t, ctaKey)));
      card.appendChild(foot);

      grid.appendChild(card);
    }

    wrap.appendChild(grid);

    const banner = makeEl("div", "p0-foot-banner");
    banner.appendChild(makeEl("span", "p0-foot-note", translate(t, "js.onboarding.page0.fallback_note")));
    if (typeof onOpenSettings === "function") {
      const settingsBtn = makeEl("button", "wob-btn wob-ghost p0-scopes-link", translate(t, "js.onboarding.page0.scopes_link"));
      settingsBtn.type = "button";
      settingsBtn.setAttribute("data-workflow-mode-scopes-link", "1");
      settingsBtn.addEventListener("click", (e) => {
        e.preventDefault();
        if (!disposed) onOpenSettings("/settings?section=workflow");
      });
      banner.appendChild(settingsBtn);
    }
    wrap.appendChild(banner);

    container.appendChild(wrap);
  }

  draw();

  return {
    update(snapshot, opts) {
      if (disposed) return;
      currentSnap = snapshot;
      if (opts && typeof opts.canReturn === "boolean") {
        canReturn = opts.canReturn;
      }
      draw();
    },
    dispose() {
      disposed = true;
      saveSeq++;
      container.textContent = "";
    },
  };
}

export interface RenderTierModeFilterBarOptions {
  container: HTMLElement;
  view: TierModeViewLike | null | undefined;
  active: TierModeFilter;
  t: TranslateFn;
  onChange: (mode: TierModeFilter) => void;
  doc?: Document;
}

const TIER_MODE_FILTER_LABELS: Record<TierModeFilter, string> = {
  vanilla: "js.settings.tier_routing.mode_filter.vanilla",
  wsflow: "js.settings.tier_routing.mode_filter.wsflow",
  all: "js.settings.tier_routing.mode_filter.all",
};

export function renderTierModeFilterBar(options: RenderTierModeFilterBarOptions): boolean {
  const { container, view, t, onChange } = options;
  const owner = options.doc || container.ownerDocument || document;
  const activeEl = owner.activeElement as HTMLElement | null;
  const focusedMode =
    activeEl && typeof container.contains === "function" && container.contains(activeEl)
      ? activeEl.getAttribute("data-tier-mode-filter")
      : null;
  container.textContent = "";
  if (!view || !Array.isArray(view.nodes)) {
    container.hidden = true;
    return false;
  }
  const active = normalizeTierModeFilter(options.active);
  const counts = countTierRolesByMode(view.nodes);

  const label = owner.createElement("span");
  label.className = "blbl";
  label.textContent = translate(t, "js.settings.tier_routing.mode_filter.label");

  const seg = owner.createElement("div");
  seg.className = "seg tr-mode-filter";
  seg.setAttribute("role", "group");
  seg.setAttribute("aria-label", translate(t, "js.settings.tier_routing.mode_filter.aria"));

  let restoreFocusBtn: HTMLButtonElement | null = null;
  for (const mode of TIER_MODE_FILTERS) {
    const btn = owner.createElement("button");
    btn.type = "button";
    btn.className = "tr-mode-chip";
    btn.setAttribute("data-tier-mode-filter", mode);
    btn.setAttribute("aria-pressed", String(active === mode));
    const textLabel = translate(t, TIER_MODE_FILTER_LABELS[mode]);
    const count = counts[mode];
    btn.setAttribute("aria-label", translate(t, "js.settings.tier_routing.mode_filter.chip_aria", textLabel, count));

    const nameEl = owner.createElement("span");
    nameEl.className = "tr-mode-lbl";
    nameEl.textContent = textLabel;
    const countEl = owner.createElement("span");
    countEl.className = "tr-mode-cnt";
    countEl.setAttribute("data-tier-mode-count", mode);
    countEl.textContent = String(count);

    btn.appendChild(nameEl);
    btn.appendChild(countEl);
    btn.addEventListener("click", () => {
      onChange(mode);
    });
    seg.appendChild(btn);
    if (focusedMode === mode) restoreFocusBtn = btn;
  }

  container.appendChild(label);
  container.appendChild(seg);
  container.hidden = false;
  if (restoreFocusBtn && typeof restoreFocusBtn.focus === "function") {
    restoreFocusBtn.focus();
  }
  return true;
}
