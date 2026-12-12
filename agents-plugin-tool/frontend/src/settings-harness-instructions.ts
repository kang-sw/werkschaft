// Settings editor for global harness and exact-model default instructions
// (agent.harness_instructions.*). Each edit sends one field-level POST to
// /api/config/harness-instructions so sibling levels and models stay untouched.

export interface HarnessInstructionLevel {
  readonly effective: string;
  readonly shipped: string;
  readonly text: string;
  readonly has_text: boolean;
  readonly disabled: boolean;
}

export interface HarnessInstructionsItem {
  readonly harness: string;
  readonly level: HarnessInstructionLevel;
  readonly models?: Readonly<Record<string, HarnessInstructionLevel>>;
}

export interface HarnessInstructionsListResponse {
  readonly harnesses: readonly HarnessInstructionsItem[];
}

export type HarnessInstructionAction = "set" | "disable" | "enable" | "reset";

export interface HarnessInstructionRequestBody {
  readonly harness: string;
  readonly model?: string;
  readonly action: HarnessInstructionAction;
  readonly text?: string;
}

export interface HarnessInstructionsError {
  readonly code?: string;
  readonly message?: string;
}

export interface HarnessInstructionsMountOptions {
  readonly host: HTMLElement;
  readonly scope: string;
  readonly tr: (key: string, ...args: readonly unknown[]) => string;
  readonly request: (path: string, body?: Record<string, unknown>) => Promise<unknown>;
  readonly statusText: (code: string) => string;
  readonly onEditGlobal?: () => void;
  readonly onChanged?: () => void;
}

export interface HarnessInstructionsHandle {
  readonly refresh: (skipIfDirty?: boolean) => Promise<boolean>;
  readonly hasDrafts: () => boolean;
  readonly destroy: () => void;
}

export type LevelStateKind = "disabled" | "custom" | "shipped" | "empty";

export const MAX_MODEL_ID_BYTES = 256;

const utf8Encoder = new TextEncoder();

export function normalizeLevel(raw: Partial<HarnessInstructionLevel> | null | undefined): HarnessInstructionLevel {
  const shipped = typeof raw?.shipped === "string" ? raw.shipped : "";
  const text = typeof raw?.text === "string" ? raw.text : "";
  const hasText = Boolean(raw?.has_text);
  const disabled = Boolean(raw?.disabled);
  const effective = typeof raw?.effective === "string"
    ? raw.effective
    : (disabled ? "" : (hasText ? text : shipped));
  return {
    effective,
    shipped,
    text,
    has_text: hasText,
    disabled,
  };
}

export function normalizeHarnessItem(raw: Partial<HarnessInstructionsItem> | null | undefined): HarnessInstructionsItem {
  const harness = typeof raw?.harness === "string" ? raw.harness : "";
  const models: Record<string, HarnessInstructionLevel> = Object.create(null);
  if (raw?.models && typeof raw.models === "object") {
    for (const [id, entry] of Object.entries(raw.models)) {
      models[id] = normalizeLevel(entry);
    }
  }
  return {
    harness,
    level: normalizeLevel(raw?.level),
    models,
  };
}

export function levelStateKind(level: HarnessInstructionLevel): LevelStateKind {
  if (level.disabled) return "disabled";
  if (level.has_text) return "custom";
  if (level.shipped !== "") return "shipped";
  return "empty";
}

export function levelHasOverride(level: HarnessInstructionLevel): boolean {
  return level.disabled || level.has_text;
}

export function validateExactModelID(raw: string): "" | "empty" | "invalid" {
  if (raw === "") return "empty";
  if (raw !== raw.trim()) return "invalid";
  if (/[\r\n\t]/.test(raw)) return "invalid";
  if (utf8Encoder.encode(raw).length > MAX_MODEL_ID_BYTES) return "invalid";
  return "";
}

export function buildHarnessInstructionEditBody(
  harness: string,
  model: string | undefined,
  action: HarnessInstructionAction,
  text?: string,
): HarnessInstructionRequestBody {
  const body: {
    harness: string;
    model?: string;
    action: HarnessInstructionAction;
    text?: string;
  } = { harness, action };
  if (model !== undefined && model !== "") {
    body.model = model;
  }
  if (action === "set") {
    body.text = text ?? "";
  }
  return body;
}

export function mergeUpdatedHarness(
  list: readonly HarnessInstructionsItem[],
  updated: HarnessInstructionsItem,
): HarnessInstructionsItem[] {
  const normalized = normalizeHarnessItem(updated);
  let found = false;
  const next = list.map((item) => {
    if (item.harness !== normalized.harness) return item;
    found = true;
    return normalized;
  });
  if (!found && normalized.harness) {
    next.push(normalized);
    next.sort((a, b) => (a.harness < b.harness ? -1 : a.harness > b.harness ? 1 : 0));
  }
  return next;
}

export function sortedModelEntries(
  models?: Readonly<Record<string, HarnessInstructionLevel>>,
): Array<[string, HarnessInstructionLevel]> {
  if (!models) return [];
  return Object.entries(models).sort((a, b) => (a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0));
}

export function formatHarnessInstructionError(
  err: unknown,
  statusText: (code: string) => string,
  fallbackText: string,
): string {
  const failure = err as HarnessInstructionsError | null | undefined;
  const code = failure && typeof failure.code === "string" ? failure.code : "";
  if (code) {
    const mapped = statusText(code);
    if (mapped) return mapped;
  }
  if (failure && typeof failure.message === "string" && failure.message.trim() !== "") {
    return failure.message;
  }
  return fallbackText;
}

function draftKey(harness: string, model?: string): string {
  return model ? `${harness}\u0000${model}` : harness;
}

interface AddModelDraft {
  id: string;
  text: string;
}

export function mountHarnessInstructionsSettings(
  opts: HarnessInstructionsMountOptions,
): HarnessInstructionsHandle {
  const { host, scope, tr, request, statusText, onEditGlobal, onChanged } = opts;
  const doc = host.ownerDocument;
  const editable = scope === "global";

  const el = <K extends keyof HTMLElementTagNameMap>(
    tag: K,
    className: string,
    text?: string,
  ): HTMLElementTagNameMap[K] => {
    const node = doc.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined) node.textContent = text;
    return node;
  };

  let destroyed = false;
  let loadSeq = 0;
  let items: HarnessInstructionsItem[] = [];
  const drafts = new Map<string, string>();
  const saves = new Map<string, { busy: boolean; revision: number; onFailure?: (message: string) => void }>();
  const addSaves = new Map<string, { busy: boolean; revision: number; error: string; sync?: () => void }>();
  const addDrafts = new Map<string, AddModelDraft>();
  const harnessNodes = new Map<string, HTMLElement>();

  const root = el("div", "hi-editor");
  root.dataset.settingsHarnessInstructions = "1";
  root.dataset.hiScope = scope;

  const head = el("header", "hi-head");
  const titleLine = el("div", "hi-title-line");
  const heading = el("h3", "", tr("js.settings.key.agent.harness_instructions.label"));
  const keyCode = el("code", "skey", "agent.harness_instructions.*");
  const globalPill = el("span", "hi-pill is-global", tr("js.settings.harness_instructions.global_only"));
  titleLine.append(heading, keyCode, globalPill);
  const desc = el("p", "hi-desc", tr("js.settings.key.agent.harness_instructions.description"));
  head.append(titleLine, desc);
  root.append(head);

  if (!editable) {
    const banner = el("div", "hi-scope-note");
    banner.dataset.hiGlobalOnlyBanner = "1";
    banner.setAttribute("role", "note");
    const copy = el("span", "", tr("js.settings.harness_instructions.global_only_note"));
    banner.append(copy);
    if (onEditGlobal) {
      const goGlobal = el("button", "hi-btn is-pri", tr("js.settings.harness_instructions.edit_global"));
      goGlobal.type = "button";
      goGlobal.dataset.hiEditGlobal = "1";
      goGlobal.addEventListener("click", () => { onEditGlobal(); });
      banner.append(goGlobal);
    }
    root.append(banner);
  }

  const listWrap = el("div", "hi-list");
  const loadState = el("p", "hi-status-note", tr("js.settings.harness_instructions.loading"));
  loadState.setAttribute("role", "status");
  root.append(loadState, listWrap);

  host.replaceChildren(root);

  function savedTextFor(level: HarnessInstructionLevel): string {
    return level.has_text ? level.text : "";
  }

  function hasDrafts(): boolean {
    for (const [key, value] of drafts) {
      const sep = key.indexOf("\u0000");
      const harness = sep >= 0 ? key.slice(0, sep) : key;
      const model = sep >= 0 ? key.slice(sep + 1) : "";
      const item = items.find((entry) => entry.harness === harness);
      if (!item) continue;
      const level = model ? item.models?.[model] : item.level;
      if (!level) continue;
      if (value !== savedTextFor(level)) return true;
    }
    for (const draft of addDrafts.values()) {
      if (draft.id !== "" || draft.text !== "") return true;
    }
    return false;
  }

  // POST snapshots include siblings captured before other responses may arrive.
  // Only the requested level is authoritative for this response.
  function applySavedLevel(updated: HarnessInstructionsItem, model?: string): HarnessInstructionsItem {
    const current = items.find((item) => item.harness === updated.harness);
    if (!current) {
      items = mergeUpdatedHarness(items, updated);
      return updated;
    }
    const models = Object.assign(Object.create(null), current.models) as Record<string, HarnessInstructionLevel>;
    if (model) {
      if (Object.prototype.hasOwnProperty.call(updated.models, model)) {
        models[model] = updated.models![model]!;
      } else {
        delete models[model];
      }
    }
    const merged = { ...current, level: model ? current.level : updated.level, models };
    items = mergeUpdatedHarness(items, merged);
    return merged;
  }

  function stateLabel(kind: LevelStateKind): string {
    switch (kind) {
      case "disabled": return tr("js.settings.harness_instructions.state_disabled");
      case "custom": return tr("js.settings.harness_instructions.state_custom");
      case "shipped": return tr("js.settings.harness_instructions.state_shipped");
      case "empty": return tr("js.settings.harness_instructions.state_empty");
    }
  }

  function buildEffectiveBlock(level: HarnessInstructionLevel): HTMLElement {
    const box = el("div", "hi-effective");
    const lbl = el("span", "hi-field-lbl", tr("js.settings.harness_instructions.effective"));
    const body = el("div", "hi-effective-val");
    body.dataset.hiEffective = "1";
    if (level.disabled) {
      body.dataset.hiEffectiveDisabled = "1";
      body.classList.add("is-disabled");
      body.textContent = tr("js.settings.harness_instructions.effective_disabled");
    } else if (level.effective === "") {
      body.dataset.hiEffectiveEmpty = "1";
      body.classList.add("is-empty");
      body.textContent = tr("js.settings.harness_instructions.effective_none");
    } else {
      const pre = el("pre", "hi-code-preview", level.effective);
      body.append(pre);
    }
    box.append(lbl, body);
    return box;
  }

  function buildLevelEditor(
    harness: string,
    model: string | undefined,
    level: HarnessInstructionLevel,
    initialStatus?: string,
  ): HTMLElement {
    const isModel = model !== undefined && model !== "";
    const dKey = draftKey(harness, model);
    const savedText = savedTextFor(level);
    const currentDraft = drafts.has(dKey) ? (drafts.get(dKey) ?? savedText) : savedText;
    const state = levelStateKind(level);

    const block = el(isModel ? "article" : "div", isModel ? "hi-level hi-model-entry" : "hi-level");
    block.dataset.hiLevel = isModel ? "model" : "harness";
    block.dataset.hiHarness = harness;
    if (isModel) {
      block.dataset.hiModel = model;
    }

    const rowHead = el("div", "hi-level-head");
    if (isModel) {
      rowHead.append(el("code", "hi-model-id", model));
    } else {
      rowHead.append(el("span", "hi-level-title", tr("js.settings.harness_instructions.harness_level")));
    }
    const pill = el("span", `hi-pill is-${state}`, stateLabel(state));
    pill.dataset.hiLevelState = state;
    rowHead.append(pill);
    block.append(rowHead);

    block.append(buildEffectiveBlock(level));

    if (level.shipped !== "") {
      const shippedBox = el("div", "hi-shipped");
      shippedBox.dataset.hiShipped = "1";
      shippedBox.append(
        el("span", "hi-field-lbl", tr("js.settings.harness_instructions.shipped_default")),
        el("pre", "hi-code-preview is-muted", level.shipped),
      );
      block.append(shippedBox);
    }

    if (level.disabled && level.has_text) {
      block.append(el("p", "hi-disabled-note", tr("js.settings.harness_instructions.disabled_note")));
    }

    const fieldWrap = el("label", "hi-field");
    fieldWrap.append(el("span", "hi-field-lbl", tr("js.settings.harness_instructions.custom_text")));
    const textarea = el("textarea", "hi-textarea");
    textarea.dataset.hiTextarea = "1";
    textarea.rows = Math.min(8, Math.max(2, currentDraft.split("\n").length));
    textarea.value = currentDraft;
    textarea.readOnly = !editable;
    textarea.placeholder = tr("js.settings.harness_instructions.custom_placeholder");
    textarea.setAttribute("aria-label", isModel ? `${harness} ${model}` : `${harness} ${tr("js.settings.harness_instructions.harness_level")}`);
    fieldWrap.append(textarea);
    block.append(fieldWrap);

    const footer = el("div", "hi-actions");
    const status = el("span", "hint hi-row-status", initialStatus ?? "");
    status.dataset.hiStatus = "1";
    status.setAttribute("role", "status");
    footer.append(status);

    let saveState = saves.get(dKey);
    if (!saveState) {
      saveState = { busy: false, revision: 0 };
      saves.set(dKey, saveState);
    }
    const pending = saveState;
    let saveBtn: HTMLButtonElement | null = null;
    let toggleBtn: HTMLButtonElement | null = null;
    let resetBtn: HTMLButtonElement | null = null;

    function syncDirty(): void {
      if (!saveBtn) return;
      const dirty = textarea.value !== savedText;
      saveBtn.disabled = pending.busy || !dirty;
      if (!pending.busy && dirty) {
        status.className = "hint hi-row-status";
        status.textContent = tr("js.settings.harness_instructions.unsaved");
      } else if (!pending.busy && status.textContent === tr("js.settings.harness_instructions.unsaved")) {
        status.textContent = "";
      }
    }

    async function sendAction(action: HarnessInstructionAction): Promise<void> {
      if (pending.busy || !editable) return;
      const submittedRevision = pending.revision;
      const submittedDraft = drafts.get(dKey);
      pending.busy = true;
      block.setAttribute("aria-busy", "true");
      textarea.readOnly = true;
      if (saveBtn) saveBtn.disabled = true;
      if (toggleBtn) toggleBtn.disabled = true;
      if (resetBtn) resetBtn.disabled = true;
      status.className = "hint hi-row-status";
      status.textContent = tr("js.settings.saving");
      try {
        const payload = buildHarnessInstructionEditBody(
          harness,
          model,
          action,
          action === "set" ? textarea.value : undefined,
        );
        const res = await request("/api/config/harness-instructions", payload as unknown as Record<string, unknown>);
        if (destroyed) return;
        const updated = normalizeHarnessItem(res as Partial<HarnessInstructionsItem>);
        const merged = applySavedLevel(updated, model);
        pending.busy = false;
        if ((action === "set" || action === "reset")
          && pending.revision === submittedRevision && drafts.get(dKey) === submittedDraft) {
          drafts.delete(dKey);
        }
        replaceHarnessCard(merged, action === "reset" && isModel ? undefined : { key: dKey, message: tr("js.settings.harness_instructions.saved") });
        onChanged?.();
      } catch (err) {
        if (destroyed) return;
        pending.busy = false;
        pending.onFailure?.(formatHarnessInstructionError(err, statusText, statusText("config_error")));
      }
    }

    if (editable) {
      textarea.addEventListener("input", () => {
        pending.revision++;
        if (textarea.value === savedText) {
          drafts.delete(dKey);
        } else {
          drafts.set(dKey, textarea.value);
        }
        syncDirty();
      });

      saveBtn = el("button", "hi-btn is-pri", tr("js.settings.harness_instructions.save"));
      saveBtn.type = "button";
      saveBtn.dataset.hiAction = "set";
      saveBtn.disabled = currentDraft === savedText;
      saveBtn.addEventListener("click", () => { void sendAction("set"); });

      const toggleAction: HarnessInstructionAction = level.disabled ? "enable" : "disable";
      toggleBtn = el(
        "button",
        level.disabled ? "hi-btn is-ok" : "hi-btn is-warn",
        tr(level.disabled ? "js.settings.harness_instructions.enable" : "js.settings.harness_instructions.disable"),
      );
      toggleBtn.type = "button";
      toggleBtn.dataset.hiAction = toggleAction;
      toggleBtn.addEventListener("click", () => { void sendAction(toggleAction); });

      resetBtn = el(
        "button",
        "hi-btn is-ghost",
        tr(isModel ? "js.settings.harness_instructions.reset_model" : "js.settings.harness_instructions.reset"),
      );
      resetBtn.type = "button";
      resetBtn.dataset.hiAction = "reset";
      resetBtn.disabled = !isModel && !levelHasOverride(level);
      resetBtn.addEventListener("click", () => { void sendAction("reset"); });

      footer.append(saveBtn, toggleBtn, resetBtn);
    }

    pending.onFailure = (message) => {
      block.removeAttribute("aria-busy");
      textarea.readOnly = false;
      if (toggleBtn) toggleBtn.disabled = false;
      if (resetBtn) resetBtn.disabled = !isModel && !levelHasOverride(level);
      syncDirty();
      status.className = "hint err hi-row-status";
      status.textContent = message;
    };
    if (pending.busy) {
      block.setAttribute("aria-busy", "true");
      textarea.readOnly = true;
      if (saveBtn) saveBtn.disabled = true;
      if (toggleBtn) toggleBtn.disabled = true;
      if (resetBtn) resetBtn.disabled = true;
      status.textContent = tr("js.settings.saving");
    }
    syncDirty();
    block.append(footer);
    return block;
  }

  function buildAddModelForm(item: HarnessInstructionsItem): HTMLElement {
    const harness = item.harness;
    let saveState = addSaves.get(harness);
    if (!saveState) {
      saveState = { busy: false, revision: 0, error: "" };
      addSaves.set(harness, saveState);
    }
    const pending = saveState;
    const saved = addDrafts.get(harness) ?? { id: "", text: "" };
    const form = el("form", "hi-add-model");
    form.dataset.hiAddModel = harness;

    const title = el("h4", "hi-add-title", tr("js.settings.harness_instructions.add_model_title"));

    const idField = el("label", "hi-field");
    idField.append(el("span", "hi-field-lbl", tr("js.settings.harness_instructions.add_model_id")));
    const idInput = el("input", "hi-input mono");
    idInput.type = "text";
    idInput.autocomplete = "off";
    idInput.spellcheck = false;
    idInput.value = saved.id;
    idInput.placeholder = tr("js.settings.harness_instructions.add_model_placeholder");
    idInput.dataset.hiAddModelInput = "1";
    idInput.setAttribute("aria-label", tr("js.settings.harness_instructions.add_model_id"));
    idField.append(idInput, el("span", "hi-add-hint", tr("js.settings.harness_instructions.add_model_hint")));

    const textField = el("label", "hi-field");
    textField.append(el("span", "hi-field-lbl", tr("js.settings.harness_instructions.add_model_text")));
    const textInput = el("textarea", "hi-textarea");
    textInput.rows = 2;
    textInput.value = saved.text;
    textInput.placeholder = tr("js.settings.harness_instructions.custom_placeholder");
    textInput.dataset.hiAddModelText = "1";
    textInput.setAttribute("aria-label", tr("js.settings.harness_instructions.add_model_text"));
    textField.append(textInput);

    const footer = el("div", "hi-actions");
    const status = el("span", "hint hi-row-status");
    status.dataset.hiAddStatus = "1";
    status.setAttribute("role", "status");
    const submitBtn = el("button", "hi-btn is-pri", tr("js.settings.harness_instructions.add_model_submit"));
    submitBtn.type = "submit";
    submitBtn.dataset.hiAddModelSubmit = "1";
    footer.append(status, submitBtn);

    function persistDraft(): void {
      pending.revision++;
      pending.error = "";
      pending.sync?.();
      if (idInput.value === "" && textInput.value === "") {
        addDrafts.delete(harness);
      } else {
        addDrafts.set(harness, { id: idInput.value, text: textInput.value });
      }
    }

    idInput.addEventListener("input", () => {
      persistDraft();
      if (status.classList.contains("err")) {
        status.className = "hint hi-row-status";
        status.textContent = "";
      }
    });
    textInput.addEventListener("input", () => {
      persistDraft();
    });

    pending.sync = () => {
      if (pending.busy) form.setAttribute("aria-busy", "true");
      else form.removeAttribute("aria-busy");
      idInput.readOnly = pending.busy;
      textInput.readOnly = pending.busy;
      submitBtn.disabled = pending.busy;
      status.className = pending.error ? "hint err hi-row-status" : "hint hi-row-status";
      status.textContent = pending.busy ? tr("js.settings.saving") : pending.error;
    };
    pending.sync();
    form.addEventListener("submit", (event) => {
      event.preventDefault();
      if (pending.busy || !editable) return;
      const modelID = idInput.value;
      const validation = validateExactModelID(modelID);
      if (validation !== "") {
        status.className = "hint err hi-row-status";
        status.textContent = tr("js.settings.harness_instructions.add_model_invalid");
        return;
      }
      if (item.models && Object.prototype.hasOwnProperty.call(item.models, modelID)) {
        status.className = "hint err hi-row-status";
        status.textContent = tr("js.settings.harness_instructions.add_model_duplicate");
        return;
      }
      const submittedRevision = pending.revision;
      const submittedDraft = addDrafts.get(harness);
      pending.busy = true;
      pending.error = "";
      pending.sync?.();
      const payload = buildHarnessInstructionEditBody(harness, modelID, "set", textInput.value);
      void request("/api/config/harness-instructions", payload as unknown as Record<string, unknown>)
        .then((res) => {
          if (destroyed) return;
          const updated = normalizeHarnessItem(res as Partial<HarnessInstructionsItem>);
          const merged = applySavedLevel(updated, modelID);
          pending.busy = false;
          if (pending.revision === submittedRevision && addDrafts.get(harness) === submittedDraft) {
            addDrafts.delete(harness);
          }
          replaceHarnessCard(merged, { key: draftKey(harness, modelID), message: tr("js.settings.harness_instructions.saved") });
          onChanged?.();
        })
        .catch((err: unknown) => {
          if (destroyed) return;
          pending.busy = false;
          pending.error = formatHarnessInstructionError(err, statusText, statusText("config_error"));
          pending.sync?.();
        });
    });

    form.append(title, idField, textField, footer);
    return form;
  }

  function buildHarnessCard(
    item: HarnessInstructionsItem,
    savedNotice?: { readonly key: string; readonly message: string },
  ): HTMLElement {
    const card = el("section", "hi-harness");
    card.dataset.hiHarness = item.harness;

    const cardHead = el("header", "hi-harness-head");
    const badge = el("span", "hb");
    badge.dataset.h = item.harness;
    badge.setAttribute("aria-hidden", "true");
    const name = el("strong", "hi-harness-name", item.harness);
    const keyPill = el("code", "skey", `agent.harness_instructions.${item.harness}`);
    cardHead.append(badge, name, keyPill);
    card.append(cardHead);

    const harnessKey = draftKey(item.harness);
    card.append(buildLevelEditor(
      item.harness,
      undefined,
      item.level,
      savedNotice?.key === harnessKey ? savedNotice.message : undefined,
    ));

    const modelsWrap = el("div", "hi-models");
    modelsWrap.dataset.hiModels = item.harness;
    const modelsHead = el("div", "hi-models-head");
    modelsHead.append(el("span", "hi-models-title", tr("js.settings.harness_instructions.models_heading")));
    const modelList = sortedModelEntries(item.models);
    if (modelList.length > 0) {
      modelsHead.append(el("span", "hi-models-count", String(modelList.length)));
    }
    modelsWrap.append(modelsHead);

    if (modelList.length === 0) {
      modelsWrap.append(el("p", "hi-models-empty", tr("js.settings.harness_instructions.models_empty")));
    } else {
      const modelEntriesWrap = el("div", "hi-models-list");
      for (const [modelID, level] of modelList) {
        const mKey = draftKey(item.harness, modelID);
        modelEntriesWrap.append(buildLevelEditor(
          item.harness,
          modelID,
          level,
          savedNotice?.key === mKey ? savedNotice.message : undefined,
        ));
      }
      modelsWrap.append(modelEntriesWrap);
    }

    if (editable) {
      modelsWrap.append(buildAddModelForm(item));
    }

    card.append(modelsWrap);
    return card;
  }

  function replaceHarnessCard(
    item: HarnessInstructionsItem,
    savedNotice?: { readonly key: string; readonly message: string },
  ): void {
    const fresh = buildHarnessCard(item, savedNotice);
    const existing = harnessNodes.get(item.harness);
    if (existing && existing.isConnected) {
      existing.replaceWith(fresh);
    } else {
      listWrap.append(fresh);
    }
    harnessNodes.set(item.harness, fresh);
  }

  function renderAll(): void {
    harnessNodes.clear();
    listWrap.replaceChildren();
    if (items.length === 0) {
      loadState.hidden = false;
      loadState.className = "hi-status-note";
      loadState.textContent = tr("js.settings.harness_instructions.empty_harnesses");
      return;
    }
    loadState.hidden = true;
    loadState.textContent = "";
    for (const item of items) {
      const card = buildHarnessCard(item);
      harnessNodes.set(item.harness, card);
      listWrap.append(card);
    }
  }

  async function refresh(skipIfDirty = false): Promise<boolean> {
    if (destroyed) return false;
    if (skipIfDirty && hasDrafts()) return true;
    const seq = ++loadSeq;
    if (items.length === 0) {
      loadState.hidden = false;
      loadState.className = "hi-status-note";
      loadState.textContent = tr("js.settings.harness_instructions.loading");
    }
    try {
      const res = await request("/api/config/harness-instructions");
      if (destroyed || seq !== loadSeq) return false;
      const list = Array.isArray((res as HarnessInstructionsListResponse | null)?.harnesses)
        ? (res as HarnessInstructionsListResponse).harnesses.map(normalizeHarnessItem)
        : [];
      items = list;
      renderAll();
      return false;
    } catch (err) {
      if (destroyed || seq !== loadSeq) return false;
      loadState.hidden = false;
      loadState.className = "hi-status-note err";
      loadState.textContent = formatHarnessInstructionError(
        err,
        statusText,
        tr("js.settings.harness_instructions.load_failed"),
      );
      return false;
    }
  }

  void refresh(false);

  return {
    refresh,
    hasDrafts,
    destroy: () => {
      destroyed = true;
      drafts.clear();
      addDrafts.clear();
      harnessNodes.clear();
    },
  };
}
