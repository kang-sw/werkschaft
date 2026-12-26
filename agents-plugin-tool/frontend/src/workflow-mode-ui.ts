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

import {
  chapterLabelKey,
  cleanStr,
  effectiveMode,
  fallbackBadge,
  globalConfiguredMode,
  hasModeMetadata,
  hiddenChapterNote,
  hiddenTutorialChapters,
  isNonSWCopy,
  isPlainFolderFallback,
  localizedModeTitle,
  mergeWorkflowModeSnapshot,
  modeAccent,
  modeMetaById,
  modeSignature,
  projectSnapshotUrl,
  renderWorkflowModeSummary,
  resolveActiveProjectInfo,
  shouldShowPage0,
  sortedModes,
  translate,
  visibleTutorialChapters,
} from "./lib/workflow-mode-ui-core.ts";
import type {
  ActiveProjectInfo,
  GlobalWorkflowMode,
  ModeAccent,
  Page0Handle,
  Page0SelectResult,
  RenderModeBarOptions,
  RenderPage0Options,
  RenderWorkflowModeSummaryOptions,
  TranslateFn,
  WorkflowModeMeta,
  WorkflowModeSnapshot,
  WorkspaceWorkflowMode,
} from "./lib/workflow-mode-ui-core.ts";

export {
  chapterLabelKey,
  effectiveMode,
  fallbackBadge,
  globalConfiguredMode,
  hasModeMetadata,
  hiddenChapterNote,
  hiddenTutorialChapters,
  isNonSWCopy,
  isPlainFolderFallback,
  localizedModeTitle,
  mergeWorkflowModeSnapshot,
  modeAccent,
  modeMetaById,
  modeSignature,
  projectSnapshotUrl,
  renderWorkflowModeSummary,
  resolveActiveProjectInfo,
  shouldShowPage0,
  sortedModes,
  visibleTutorialChapters,
};
export type {
  ActiveProjectInfo,
  GlobalWorkflowMode,
  ModeAccent,
  Page0Handle,
  Page0SelectResult,
  RenderModeBarOptions,
  RenderPage0Options,
  RenderWorkflowModeSummaryOptions,
  TranslateFn,
  WorkflowModeMeta,
  WorkflowModeSnapshot,
  WorkspaceWorkflowMode,
};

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
