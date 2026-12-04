// Project-scope legacy-copy notice for Settings.
// Shown on every Settings section at project scope whenever the clone's
// snapshot carries legacy_copy:{source, copied_at}. Lets the user either
// clear all migrated project overrides (after an explicit confirmation step)
// or keep them and dismiss the notice via the daemon's project endpoints.

export interface LegacyCopyInfo {
  readonly source: string;
  readonly copied_at: string;
}

export interface ProjectSelection {
  readonly scope: string;
  readonly target?: string;
  readonly context?: {
    readonly worktree?: string;
    readonly session?: string;
  };
}

export interface LegacyCopyRequestError {
  readonly code?: string;
  readonly message?: string;
}

export interface LegacyNoticeOptions {
  readonly host: HTMLElement;
  readonly legacyCopy: LegacyCopyInfo | null | undefined;
  readonly scope: string;
  readonly selection: ProjectSelection;
  readonly tr: (key: string, ...args: readonly unknown[]) => string;
  readonly request: (path: string, body: Record<string, unknown>) => Promise<unknown>;
  readonly statusText: (code: string) => string;
  readonly onResolved: () => Promise<void> | void;
}

export function formatCopiedDate(copiedAt: string): string {
  const raw = String(copiedAt || "").trim();
  if (!raw) return "";
  const isoDate = /^(\d{4}-\d{2}-\d{2})(?:T|$)/.exec(raw);
  if (isoDate && isoDate[1]) return isoDate[1];
  const parsed = Date.parse(raw);
  if (!Number.isNaN(parsed)) {
    return new Date(parsed).toISOString().slice(0, 10);
  }
  return raw;
}

export function buildProjectSelectionBody(selection: ProjectSelection): Record<string, unknown> {
  return {
    scope: "project",
    target: selection.target || "",
    context: {
      worktree: selection.context?.worktree || "",
      session: selection.context?.session || "",
    },
  };
}

export function renderLegacyCopyNotice(opts: LegacyNoticeOptions): void {
  const { host, legacyCopy, scope, selection, tr, request, statusText, onResolved } = opts;
  if (scope !== "project" || !legacyCopy || (!legacyCopy.source && !legacyCopy.copied_at)) {
    host.hidden = true;
    host.replaceChildren();
    return;
  }

  const doc = host.ownerDocument;
  const el = <K extends keyof HTMLElementTagNameMap>(tag: K, className: string, text?: string): HTMLElementTagNameMap[K] => {
    const node = doc.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined) node.textContent = text;
    return node;
  };

  let busy: "" | "clear" | "keep" = "";
  let confirming = false;
  let errorMessage = "";

  const banner = el("section", "settings-legacy-notice");
  banner.dataset.legacyCopyNotice = "1";
  banner.setAttribute("aria-label", tr("js.settings.legacy_copy.title"));

  const copyCol = el("div", "settings-legacy-notice-copy");
  const title = el("strong", "settings-legacy-notice-title", tr("js.settings.legacy_copy.title"));
  const dateText = formatCopiedDate(legacyCopy.copied_at);
  const body = el("p", "settings-legacy-notice-body", tr("js.settings.legacy_copy.body", dateText || legacyCopy.copied_at || ""));

  const meta = el("div", "settings-legacy-notice-meta");
  const srcLabel = el("span", "settings-legacy-notice-lbl", tr("js.settings.legacy_copy.source_label"));
  const srcCode = el("code", "settings-legacy-notice-src", legacyCopy.source || "");
  srcCode.dataset.legacyCopySource = "1";
  meta.append(srcLabel, srcCode);
  if (dateText) {
    const dateSpan = el("span", "settings-legacy-notice-date", tr("js.settings.legacy_copy.date_label", dateText));
    dateSpan.dataset.legacyCopyDate = dateText;
    meta.append(dateSpan);
  }
  copyCol.append(title, body, meta);

  const actions = el("div", "settings-legacy-notice-acts");
  const errEl = el("p", "settings-legacy-notice-err");
  errEl.dataset.legacyCopyError = "1";
  errEl.setAttribute("role", "alert");
  errEl.hidden = true;

  async function submit(kind: "clear" | "keep"): Promise<void> {
    if (busy) return;
    busy = kind;
    errorMessage = "";
    sync();
    try {
      const endpoint = kind === "clear" ? "/api/config/project/clear" : "/api/config/project/keep";
      await request(endpoint, buildProjectSelectionBody(selection));
      await onResolved();
    } catch (err) {
      const failure = err as LegacyCopyRequestError | null;
      busy = "";
      errorMessage = (failure && failure.code ? statusText(failure.code) : "") ||
        (failure && failure.message) ||
        statusText("config_error");
      sync();
    }
  }

  function makeBtn(cls: string, label: string, onClick: () => void, attr: [string, string]): HTMLButtonElement {
    const b = el("button", "settings-legacy-notice-btn " + cls, label);
    b.type = "button";
    b.setAttribute(attr[0], attr[1]);
    b.addEventListener("click", onClick);
    return b;
  }

  function sync(): void {
    actions.replaceChildren();
    if (confirming) {
      const prompt = el("span", "settings-legacy-notice-confirm", tr("js.settings.legacy_copy.clear_confirm"));
      prompt.dataset.legacyCopyConfirmText = "1";
      const confirmBtn = makeBtn(
        "is-danger",
        busy === "clear" ? tr("js.settings.legacy_copy.clearing") : tr("js.settings.legacy_copy.clear_confirm_btn"),
        () => { void submit("clear"); },
        ["data-legacy-copy-clear-confirm", "1"],
      );
      confirmBtn.disabled = Boolean(busy);
      const cancelBtn = makeBtn(
        "is-ghost",
        tr("js.settings.legacy_copy.cancel"),
        () => {
          if (busy) return;
          confirming = false;
          errorMessage = "";
          sync();
        },
        ["data-legacy-copy-clear-cancel", "1"],
      );
      cancelBtn.disabled = Boolean(busy);
      actions.append(prompt, confirmBtn, cancelBtn);
    } else {
      const clearBtn = makeBtn(
        "is-warn",
        tr("js.settings.legacy_copy.clear"),
        () => {
          if (busy) return;
          confirming = true;
          errorMessage = "";
          sync();
        },
        ["data-legacy-copy-clear", "1"],
      );
      clearBtn.disabled = Boolean(busy);
      const keepBtn = makeBtn(
        "is-ghost",
        busy === "keep" ? tr("js.settings.legacy_copy.keeping") : tr("js.settings.legacy_copy.keep"),
        () => { void submit("keep"); },
        ["data-legacy-copy-keep", "1"],
      );
      keepBtn.disabled = Boolean(busy);
      actions.append(clearBtn, keepBtn);
    }
    errEl.hidden = !errorMessage;
    errEl.textContent = errorMessage;
  }

  sync();
  const top = el("div", "settings-legacy-notice-row");
  top.append(copyCol, actions);
  banner.append(top, errEl);
  host.replaceChildren(banner);
  host.hidden = false;
}
