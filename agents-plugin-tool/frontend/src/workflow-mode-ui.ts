// Typed workflow.mode snapshot helpers, shared fallback badge, and Home Page 0
// mode selector. Built as classic global window.WsWorkflowModeUI for both the
// dashboard script (ahead of onboarding) and SettingsScript (ahead of settings
// and tier consumers). Classic callers degrade gracefully when this bundle or
// snapshot mode metadata is absent.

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

export function resolveActiveProjectInfo(
  doc: ParentNode | null | undefined,
  base?: Partial<ActiveProjectInfo> | null,
): ActiveProjectInfo {
  const info: ActiveProjectInfo = {
    target: cleanStr(base?.target),
    name: cleanStr(base?.name),
    worktree: cleanStr(base?.worktree),
    session: "",
  };
  if (!doc || typeof doc.querySelector !== "function") return info;
  const row = doc.querySelector('.rail .rws .rs[data-active="1"]');
  if (!row) return info;

  let gear: HTMLElement | null = null;
  if (typeof row.querySelectorAll === "function") {
    const gears = row.querySelectorAll('[data-scope-entry="session"]');
    for (let i = 0; i < gears.length; i++) {
      const candidate = gears[i] as HTMLElement;
      if (typeof candidate.closest !== "function" || candidate.closest(".rs") === row) {
        gear = candidate;
        break;
      }
    }
  }
  const wt = cleanStr(gear?.dataset?.settingsWorktree);
  const sess = cleanStr(gear?.dataset?.settingsTarget);
  if (wt && sess) {
    info.worktree = wt;
    info.session = sess;
    return info;
  }

  info.session = "";
  const rwt = typeof row.closest === "function" ? row.closest(".rwt") : null;
  const repo = rwt && typeof rwt.querySelector === "function"
    ? (rwt.querySelector('[data-scope-entry="repo"][data-settings-target]') as HTMLElement | null)
    : null;
  const repoWt = cleanStr(repo?.dataset?.settingsTarget);
  if (repoWt) info.worktree = repoWt;
  return info;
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
