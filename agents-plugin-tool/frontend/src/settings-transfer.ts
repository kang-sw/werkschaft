import {
  SettingsTransferModel, TransferError, applySettingsTransfer, checkboxState,
  diagnosticKey, encodeTransferUpload, selectable,
} from "./lib/settings-transfer-model.ts";
import type { TransferMode, TransferRow, TransferSelection, TransferSnapshot } from "./lib/settings-transfer-model.ts";

declare global {
  interface Window { wsT: (key: string, ...args: (string | number)[]) => string }
}

export interface SettingsTransferOptions {
  mode: TransferMode;
  selection: TransferSelection;
  projectTarget?: string;
  initialCategories?: string[];
  trigger?: HTMLElement;
  /** Refresh general settings and routing snapshots for active scopes; true preserves a visible editor draft conflict. */
  onApplied: () => Promise<boolean>;
}

// Explicit IDs keep dynamically chosen labels visible to the translation inventory.
const labels: Record<string, string> = {
  "all": "js.settings.transfer.all",
  "applied": "js.settings.transfer.applied",
  "apply": "js.settings.transfer.apply",
  "applying": "js.settings.transfer.applying",
  "bare_stripped": "js.settings.transfer.bare_stripped",
  "category.adapters": "js.settings.transfer.category.adapters",
  "category.agents": "js.settings.transfer.category.agents",
  "category.compaction": "js.settings.transfer.category.compaction",
  "category.companion": "js.settings.transfer.category.companion",
  "category.fixed_tiers": "js.settings.transfer.category.fixed_tiers",
  "category.misc": "js.settings.transfer.category.misc",
  "category.prompts": "js.settings.transfer.category.prompts",
  "category.tier_routing": "js.settings.transfer.category.tier_routing",
  "category.workflow": "js.settings.transfer.category.workflow",
  "changed": "js.settings.transfer.changed",
  "choose": "js.settings.transfer.choose",
  "choose_zip": "js.settings.transfer.choose_zip",
  "close": "js.settings.transfer.close",
  "conflicting_sources": "js.settings.transfer.conflicting_sources",
  "current": "js.settings.transfer.current",
  "diff": "js.settings.transfer.diff",
  "download": "js.settings.transfer.download",
  "downloaded": "js.settings.transfer.downloaded",
  "draft_conflict": "js.settings.transfer.draft_conflict",
  "empty": "js.settings.transfer.empty",
  "error": "js.settings.transfer.error",
  "excluded": "js.settings.transfer.excluded",
  "expand": "js.settings.transfer.expand",
  "export": "js.settings.transfer.export",
  "export_help": "js.settings.transfer.export_help",
  "forbidden": "js.settings.transfer.forbidden",
  "global": "js.settings.transfer.global",
  "global_only": "js.settings.transfer.global_only",
  "import": "js.settings.transfer.import",
  "import_help": "js.settings.transfer.import_help",
  "incoming": "js.settings.transfer.incoming",
  "invalid_context": "js.settings.transfer.invalid_context",
  "invalid_request": "js.settings.transfer.invalid_request",
  "invalid_value": "js.settings.transfer.invalid_value",
  "companion_unavailable": "js.settings.transfer.companion_unavailable",
  "loading": "js.settings.transfer.loading",
  "missing_provider": "js.settings.transfer.missing_provider",
  "mode": "js.settings.transfer.mode",
  "not_stored": "js.settings.transfer.not_stored",
  "preview": "js.settings.transfer.preview",
  "preview_required": "js.settings.transfer.preview_required",
  "project": "js.settings.transfer.project",
  "project_bundle": "js.settings.transfer.project_bundle",
  "refresh_error": "js.settings.transfer.refresh_error",
  "scope_unsupported": "js.settings.transfer.scope_unsupported",
  "selected": "js.settings.transfer.selected",
  "skipped": "js.settings.transfer.skipped",
  "source": "js.settings.transfer.source",
  "stale_revision": "js.settings.transfer.stale_revision",
  "stored": "js.settings.transfer.stored",
  "target": "js.settings.transfer.target",
  "target_not_found": "js.settings.transfer.target_not_found",
  "title": "js.settings.transfer.title",
  "too_large": "js.settings.transfer.too_large",
  "unchanged": "js.settings.transfer.unchanged",
  "unknown_key": "js.settings.transfer.unknown_key",
  "unsafe_value": "js.settings.transfer.unsafe_value",
  "upload": "js.settings.transfer.upload",
  "value": "js.settings.transfer.value",
};
const tr = (key: string, ...args: (string | number)[]) => window.wsT(labels[key] ?? labels.skipped!, ...args);
const categories = new Set(["tier_routing", "fixed_tiers", "workflow", "agents", "compaction", "prompts", "adapters", "companion"]);

function el<K extends keyof HTMLElementTagNameMap>(tag: K, className = "", text?: string): HTMLElementTagNameMap[K] {
  const node = document.createElement(tag);
  node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
}

function setText(node: HTMLElement, text: string): void {
  if (node.textContent !== text) node.textContent = text;
}

function valueText(value: unknown): string {
  return value === undefined || value === null ? tr("not_stored") :
    typeof value === "string" ? value : JSON.stringify(value, null, 2);
}

async function transferFetch(action: string, selection: TransferSelection, body?: object, signal?: AbortSignal): Promise<Response> {
  const query = new URLSearchParams({
    scope: selection.scope, target: selection.target,
    worktree: selection.context.worktree ?? "", session: selection.context.session ?? "",
  });
  const response = await fetch("/api/config/transfer/" + action + (body ? "" : "?" + query), {
    method: body ? "POST" : "GET", credentials: "same-origin", cache: "no-store", signal,
    ...(body ? { headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) } : {}),
  });
  if (!response.ok) {
    const failure = await response.json().catch(() => null) as { error?: { code?: string } } | null;
    throw new TransferError(failure?.error?.code ?? "error");
  }
  return response;
}

/** Resolves once mounted and the initial catalog/preview request has settled. */
export async function openSettingsTransfer(options: SettingsTransferOptions): Promise<void> {
  const model = new SettingsTransferModel(options.mode, options.selection, options.initialCategories);
  const returnFocus = options.trigger ?? (document.activeElement instanceof HTMLElement ? document.activeElement : undefined);
  const lifetime = new AbortController();
  let closed = false;
  let source = "all";
  let sequence = 0;
  const dialog = el("dialog", "settings-transfer");
  const heading = el("h2", "", tr("title"));
  heading.id = "settings-transfer-title";
  dialog.setAttribute("aria-labelledby", heading.id);
  const header = el("header", "settings-transfer-header");
  const close = el("button", "", tr("close"));
  close.type = "button";
  header.append(heading, close);
  const controls = el("fieldset", "settings-transfer-controls");
  const modeLabel = el("label", "", tr("mode"));
  const mode = el("select");
  for (const value of ["export", "import"] as const) {
    const option = el("option", "", tr(value));
    option.value = value;
    mode.append(option);
  }
  mode.value = model.mode;
  modeLabel.append(mode);
  const targetLabel = el("label", "", tr("target"));
  const target = el("select");
  const projectTarget = options.selection.scope === "project" ? options.selection.target : (options.projectTarget ?? "");
  const hasProject = Boolean(projectTarget || options.selection.context.worktree);
  for (const value of ["global", "project"]) {
    const option = el("option", "", tr(value));
    option.value = value;
    if (value === "project" && !hasProject) option.disabled = true;
    target.append(option);
  }
  target.value = model.target.scope;
  targetLabel.append(target);
  const sourceLabel = el("label", "", tr("source"));
  const filter = el("select");
  for (const value of ["all", "global", "project"]) {
    const option = el("option", "", tr(value));
    option.value = value;
    filter.append(option);
  }
  sourceLabel.append(filter);
  controls.append(modeLabel, targetLabel, sourceLabel);
  const help = el("p", "settings-transfer-help");
  const uploadLabel = el("label", "settings-transfer-upload", tr("upload"));
  const upload = el("input");
  upload.type = "file";
  upload.accept = ".zip,application/zip";
  uploadLabel.append(upload);
  const filename = el("span", "settings-transfer-filename");
  uploadLabel.append(filename);
  const treeControls = el("fieldset", "settings-transfer-tree-controls");
  const tree = el("ul", "settings-transfer-tree");
  tree.setAttribute("role", "tree");
  tree.setAttribute("aria-label", tr("choose"));
  treeControls.append(tree);
  const diagnostics = el("ul", "settings-transfer-diagnostics");
  const footer = el("footer", "settings-transfer-footer");
  const count = el("span", "settings-transfer-count");
  const preview = el("button", "", tr("preview"));
  const action = el("button", "settings-transfer-primary");
  preview.type = action.type = "button";
  const status = el("p", "settings-transfer-status");
  status.setAttribute("role", "status");
  status.setAttribute("aria-live", "polite");
  footer.append(count, preview, action);
  dialog.append(header, controls, help, uploadLabel, treeControls, diagnostics, status, footer);
  document.body.append(dialog);

  interface Leaf { input: HTMLInputElement; item: HTMLLIElement; row: TransferRow; category: string }
  interface Group { item: HTMLLIElement; input: HTMLInputElement; list: HTMLUListElement; expand: HTMLButtonElement; rows: TransferRow[] }
  const leaves = new Map<string, Leaf>();
  const groups = new Map<string, Group>();

  function showStatus(key: string, error = false): void {
    if (closed) return;
    status.textContent = tr(key);
    status.classList.toggle("is-error", error);
  }

  function updateControls(): void {
    if (closed) return;
    controls.disabled = treeControls.disabled = upload.disabled = model.busy;
    if (dialog.getAttribute("aria-busy") !== String(model.busy)) dialog.setAttribute("aria-busy", String(model.busy));
    uploadLabel.hidden = model.mode !== "import";
    setText(help, tr(model.mode === "import" ? "import_help" : "export_help"));
    preview.hidden = model.mode !== "import";
    preview.disabled = model.busy || !model.bundle;
    setText(action, tr(model.mode === "export" ? "download" : "apply"));
    action.disabled = model.mode === "export" ? model.busy || model.selected.size === 0 : !model.canApply;
    setText(count, tr("selected", model.selected.size));
  }

  function visibleRows(group: Group): TransferRow[] {
    return group.rows.filter(row => source === "all" || row.scope === source);
  }

  function patchGroup(group: Group): void {
    const state = checkboxState(visibleRows(group), model.selected);
    group.input.checked = state.checked;
    group.input.indeterminate = state.mixed;
    group.input.disabled = state.disabled;
    group.item.setAttribute("aria-checked", state.mixed ? "mixed" : String(state.checked));
  }

  function changed(ids: string[]): void {
    const ancestors = new Set<string>();
    for (const id of ids) {
      const leaf = leaves.get(id);
      if (!leaf) continue;
      leaf.input.checked = model.selected.has(id);
      leaf.item.setAttribute("aria-checked", String(leaf.input.checked));
      ancestors.add(leaf.category);
    }
    for (const category of ancestors) {
      const group = groups.get(category);
      if (group) patchGroup(group);
    }
    if (ids.length) {
      showStatus(model.conflictingSources ? "conflicting_sources" : model.mode === "import" ? "preview_required" : "choose", model.conflictingSources);
      updateControls();
    }
  }

  function expandGroup(group: Group, expanded: boolean): void {
    group.list.hidden = !expanded;
    group.item.setAttribute("aria-expanded", String(expanded));
    group.expand.setAttribute("aria-expanded", String(expanded));
    group.expand.textContent = expanded ? "▾" : "▸";
  }

  function scopeText(scope: string): string { return tr(scope === "project" ? "project" : "global"); }

  function render(): void {
    leaves.clear();
    groups.clear();
    tree.replaceChildren();
    diagnostics.replaceChildren();
    const byCategory = new Map<string, TransferRow[]>();
    for (const row of model.rows) {
      const category = categories.has(row.category) ? row.category : "misc";
      const rows = byCategory.get(category) ?? [];
      rows.push(row);
      byCategory.set(category, rows);
    }
    for (const [category, rows] of byCategory) {
      const item = el("li", "settings-transfer-category");
      item.setAttribute("role", "treeitem");
      const bar = el("div", "settings-transfer-category-bar");
      const expand = el("button", "settings-transfer-expand", "▾");
      expand.type = "button";
      expand.tabIndex = -1;
      expand.setAttribute("aria-label", tr("expand", tr("category." + category)));
      const label = el("label");
      const input = el("input");
      input.type = "checkbox";
      label.append(input, document.createTextNode(tr("category." + category)));
      const list = el("ul");
      list.setAttribute("role", "group");
      const group = { item, input, list, expand, rows };
      groups.set(category, group);
      bar.append(expand, label);
      item.append(bar, list);
      tree.append(item);
      expandGroup(group, true);
      expand.addEventListener("click", () => expandGroup(group, list.hidden === true));
      input.addEventListener("change", () => changed(model.check(visibleRows(group).map(row => row.id), input.checked)));
      for (const row of rows) {
        const leafItem = el("li", "settings-transfer-leaf");
        leafItem.setAttribute("role", "treeitem");
        const leafLabel = el("label", "settings-transfer-leaf-label");
        const check = el("input");
        check.type = "checkbox";
        check.checked = model.selected.has(row.id);
        check.disabled = !selectable(row);
        const name = row.key + Object.entries(row.selectors ?? {}).map(([key, value]) => " [" + key + "=" + value + "]").join("");
        const code = el("code", "", name);
        const scope = el("span", "settings-transfer-scope", scopeText(row.scope));
        leafLabel.append(check, code, scope);
        leafItem.setAttribute("aria-checked", String(check.checked));
        leafItem.setAttribute("aria-disabled", String(check.disabled));
        const note = el("div", "settings-transfer-row-status", window.wsT(diagnosticKey(row.status)));
        leafItem.append(leafLabel, note);
        const safe = !["excluded", "unknown_key", "unsafe_value"].includes(row.status);
        if (safe && (row.value !== undefined && row.value !== null)) {
          const detail = el("details", "settings-transfer-values");
          const summary = el("summary", "", tr(model.mode === "import" ? "diff" : "value"));
          detail.append(summary);
          if (model.mode === "import") {
            detail.append(el("span", "", tr("current")), el("pre", "", valueText(row.current)),
              el("span", "", tr("incoming")), el("pre", "", valueText(row.value)));
          } else detail.append(el("pre", "", valueText(row.value)));
          leafItem.append(detail);
        }
        for (const warning of row.warnings ?? []) {
          leafItem.append(el("p", "settings-transfer-warning", window.wsT(diagnosticKey(warning))));
        }
        leaves.set(row.id, { input: check, item: leafItem, row, category });
        check.addEventListener("change", () => changed(model.check([row.id], check.checked)));
        list.append(leafItem);
      }
      patchGroup(group);
    }
    for (const diagnostic of model.diagnostics) {
      const item = el("li");
      const check = el("input");
      check.type = "checkbox";
      check.disabled = true;
      item.append(check, document.createTextNode([
        diagnostic.scope ? scopeText(diagnostic.scope) : "",
        diagnostic.key ?? "", window.wsT(diagnosticKey(diagnostic.code)),
      ].filter(Boolean).join(" · ")));
      diagnostics.append(item);
    }
    if (!model.rows.length && !model.diagnostics.length) tree.append(el("li", "", tr(model.mode === "import" && !model.bundle ? "choose_zip" : "empty")));
    applyFilter();
    updateControls();
  }

  function applyFilter(): void {
    for (const leaf of leaves.values()) leaf.item.hidden = source !== "all" && leaf.row.scope !== source;
    for (const group of groups.values()) {
      group.item.hidden = visibleRows(group).length === 0;
      patchGroup(group);
    }
    // Diagnostic source scopes stay visible under the same filter.
    [...diagnostics.children].forEach((item, index) => {
      const scope = model.diagnostics[index]?.scope;
      (item as HTMLElement).hidden = source !== "all" && !!scope && scope !== source;
    });
  }

  async function load(): Promise<void> {
    if (closed) return;
    const requestSequence = ++sequence;
    if (model.mode === "import" && !model.bundle) { render(); showStatus("choose_zip"); return; }
    model.busy = true;
    showStatus("loading");
    updateControls();
    try {
      const response = await transferFetch(model.mode === "export" ? "catalog" : "preview", model.target,
        model.mode === "import" ? { ...model.target, bundle: model.bundle } : undefined, lifetime.signal);
      const snapshot = await response.json() as TransferSnapshot;
      if (closed || requestSequence !== sequence) return;
      model.install(snapshot);
      render();
      showStatus(model.conflictingSources ? "conflicting_sources" : "choose", model.conflictingSources);
    } catch (error) {
      if (!closed) showError(error);
    } finally {
      model.busy = false;
      updateControls();
    }
  }

  function showError(error: unknown): void {
    const code = error instanceof TransferError ? error.code : "error";
    const known = ["stale_revision", "too_large", "preview_required", "refresh_error", "conflicting_sources", "invalid_request", "forbidden", "invalid_context", "target_not_found", "scope_unsupported"];
    showStatus(known.includes(code) ? code : "error", true);
  }

  function dismiss(): void {
    if (closed) return;
    closed = true;
    ++sequence;
    lifetime.abort();
    dialog.close();
    dialog.remove();
    const replacement = options.trigger?.hasAttribute("data-tier-transfer") ?
      document.querySelector<HTMLElement>("[data-tier-transfer]") : null;
    const headerAction = document.querySelector<HTMLElement>('[data-settings-transfer="' + options.mode + '"]');
    (returnFocus?.isConnected ? returnFocus : replacement ?? headerAction)?.focus();
  }
  close.addEventListener("click", dismiss);
  dialog.addEventListener("cancel", event => { event.preventDefault(); dismiss(); });
  dialog.addEventListener("close", dismiss);
  mode.addEventListener("change", () => {
    model.setMode(mode.value as TransferMode);
    render();
    void load();
  });
  target.addEventListener("change", () => {
    model.setTarget({ ...options.selection, scope: target.value as TransferSelection["scope"],
      target: target.value === "global" ? "" : projectTarget });
    showStatus("preview_required");
    void load();
  });
  filter.addEventListener("change", () => { source = filter.value; applyFilter(); });
  upload.addEventListener("change", () => {
    const file = upload.files?.[0];
    if (!file) return;
    void (async () => {
      model.busy = true;
      updateControls();
      try {
        const bundle = await encodeTransferUpload(file);
        if (closed) return;
        model.busy = false;
        model.setBundle(bundle);
        render();
        filename.textContent = file.name;
        await load();
      } catch (error) { showError(error); }
      finally { model.busy = false; updateControls(); upload.value = ""; }
    })();
  });
  preview.addEventListener("click", () => { void load(); });
  action.addEventListener("click", () => {
    if (model.busy) return;
    void (async () => {
      if (model.mode === "import") {
        try {
          const pending = applySettingsTransfer(model, request => transferFetch("apply", request, request), options.onApplied);
          updateControls();
          showStatus("applying");
          showStatus(await pending);
        } catch (error) { showError(error); }
        finally { updateControls(); }
        return;
      }
      if (!model.selected.size) return;
      model.busy = true;
      updateControls();
      showStatus("loading");
      try {
        const response = await transferFetch("export", model.target, { ...model.target, selection: [...model.selected] }, lifetime.signal);
        const blob = await response.blob();
        if (closed) return;
        const url = URL.createObjectURL(blob);
        const link = el("a");
        link.href = url;
        link.download = "ws-settings.zip";
        dialog.append(link);
        link.click();
        link.remove();
        URL.revokeObjectURL(url);
        showStatus("downloaded");
      } catch (error) { showError(error); }
      finally { model.busy = false; updateControls(); }
    })();
  });

  tree.addEventListener("keydown", event => {
    if (!(event.target instanceof HTMLInputElement)) return;
    const input = event.target;
    const group = [...groups.values()].find(entry => entry.input === input);
    const leaf = [...leaves.values()].find(entry => entry.input === input);
    const parent = group ?? (leaf ? groups.get(leaf.category) : undefined);
    if (!parent) return;
    if (event.key === "ArrowLeft") {
      event.preventDefault();
      if (group && !parent.list.hidden) expandGroup(parent, false);
      else parent.input.focus();
    } else if (event.key === "ArrowRight") {
      event.preventDefault();
      expandGroup(parent, true);
      if (group) [...parent.list.querySelectorAll<HTMLInputElement>("input")].find(node => !node.disabled && !node.closest("[hidden]"))?.focus();
    } else if (["ArrowUp", "ArrowDown", "Home", "End"].includes(event.key)) {
      event.preventDefault();
      const visible = [...tree.querySelectorAll<HTMLInputElement>("input")].filter(node => !node.disabled && !node.closest("[hidden]"));
      const index = visible.indexOf(input);
      const next = event.key === "Home" ? 0 : event.key === "End" ? visible.length - 1 : index + (event.key === "ArrowDown" ? 1 : -1);
      visible[next]?.focus();
    }
  });
  dialog.showModal();
  close.focus();
  await load();
}
