// Settings > Prompts card for the global harness and harness-plus-model
// instructions. Every edit writes the Global layer, one level and one field at
// a time; drafts live here so re-renders, sibling saves and transfer refreshes
// keep unsaved text.
import {
  addDraftKey,
  changeRequest,
  draftKey,
  harnessOf,
  hasGlobalOverride,
  instructionPrefix,
  isInstructionKey,
  levelPatch,
  levelState,
  mergeInstructionEntries,
  modelIds,
  resetChange,
  setChange,
  validateModelId,
  type LevelState,
  type ModelIdError,
  type SnapshotInstructionEntry,
} from "./lib/harness-instructions/model.ts";
import type { InstructionChange } from "./lib/harness-instructions/contracts.ts";

export { instructionPrefix, isInstructionKey, mergeInstructionEntries };

export interface HarnessInstructionsOptions {
  readonly host: HTMLElement;
  readonly entries: () => readonly SnapshotInstructionEntry[];
  readonly matches: (entry: SnapshotInstructionEntry) => boolean;
  readonly unfiltered: boolean;
  readonly scope: string;
  readonly scopeName: (scope: string) => string;
  /** Global-scope Settings URL; empty when no link applies. */
  readonly globalHref: string;
  readonly navigate: (href: string) => void;
  readonly harnessLabel: (harness: string) => string;
  readonly tr: (key: string, ...args: readonly unknown[]) => string;
  readonly request: (path: string, body: Record<string, unknown>) => Promise<unknown>;
  readonly statusText: (code: string) => string;
  readonly commit: (result: unknown) => void;
}

export interface HarnessInstructionsCard {
  readonly sync: () => void;
}

interface AddDraft {
  id: string;
  text: string;
}

interface Message {
  readonly text: string;
  readonly error: boolean;
}

// The rendered card that receives write completions. A page re-render (a
// filter change, for example) replaces the card while a write is in flight,
// so completion goes to whichever card is current.
interface CardOwner {
  readonly host: HTMLElement;
  readonly finish: (focus: string | undefined, parked: string | undefined) => void;
}

const drafts = new Map<string, string>();
const addDrafts = new Map<string, AddDraft>();
const expanded = new Map<string, boolean>();
const messages = new Map<string, Message>();
// Message key of the one write in flight; every card locks its write actions.
let inflight: string | null = null;
let owner: CardOwner | null = null;

// The page hosts one card per Settings frame, so module state is that card's.
export function hasInstructionDrafts(): boolean {
  if (drafts.size) return true;
  for (const draft of addDrafts.values()) if (draft.id || draft.text) return true;
  return false;
}

export function resetInstructionState(): void {
  drafts.clear();
  addDrafts.clear();
  expanded.clear();
  messages.clear();
}

// The server's editable flag for the viewed scope decides; other scopes stay
// read-only and link to Global instead of writing to it implicitly.
export function canEditInstructions(entry: SnapshotInstructionEntry, scope: string): boolean {
  return scope === "global" && entry.editable === true;
}

const idErrors: Record<Exclude<ModelIdError, "">, string> = {
  required: "js.settings.hinstr.model_id_help",
  spaces: "js.settings.hinstr.model_id_spaces",
  invalid: "js.settings.hinstr.model_id_invalid",
};

export function renderHarnessInstructions(opts: HarnessInstructionsOptions): HarnessInstructionsCard | null {
  const { host, tr } = opts;
  const doc = host.ownerDocument;
  const all = (): SnapshotInstructionEntry[] => opts.entries().filter((entry) => isInstructionKey(entry.key));
  const shown = (): SnapshotInstructionEntry[] => (opts.unfiltered ? all() : all().filter(opts.matches));
  if (!shown().length) {
    host.hidden = true;
    host.replaceChildren();
    return null;
  }

  function el<K extends keyof HTMLElementTagNameMap>(tag: K, className = "", text?: string): HTMLElementTagNameMap[K] {
    const node = doc.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined) node.textContent = text;
    return node;
  }

  function btn(className: string, label: string, onClick: () => void): HTMLButtonElement {
    const node = el("button", className, label);
    node.type = "button";
    node.addEventListener("click", onClick);
    return node;
  }

  host.hidden = false;
  host.className = "settings-hinstr";
  host.dataset.settingsHarnessInstructions = "1";
  host.dataset.hinstrScope = opts.scope;
  const title = el("h3", "", tr("js.settings.hinstr.title") + " ");
  title.append(el("code", "skey", instructionPrefix + "<harness>"));
  const globalPill = el("span", "hinstr-global", tr("js.settings.hinstr.global_only"));
  globalPill.dataset.hinstrGlobalOnly = "1";
  title.append(globalPill);
  const heading = el("header", "sec-head");
  heading.append(title, el("p", "", tr("js.settings.hinstr.description")));
  const parts: HTMLElement[] = [heading];
  if (opts.scope !== "global") {
    const note = el("p", "info-note hinstr-global-note", tr("js.settings.hinstr.global_note", opts.scopeName("global")));
    note.dataset.hinstrGlobalNote = "1";
    const href = opts.globalHref;
    if (href) {
      const open = btn("btn hinstr-open-global", tr("js.settings.hinstr.open_global", opts.scopeName("global")), () => opts.navigate(href));
      open.dataset.hinstrOpenGlobal = "1";
      note.append(" ", open);
    }
    parts.push(note);
  }
  const list = el("div", "hinstr-list");
  parts.push(list);
  host.replaceChildren(...parts);

  // Rebuilt by each sync: one refresh per rendered level block or add form.
  let refreshers: Array<() => void> = [];

  function errorText(error: unknown): string {
    const code = typeof error === "object" && error !== null && "code" in error ? String((error as { code?: unknown }).code || "") : "";
    return opts.statusText(code || "config_error");
  }

  // Every write passes here; a row this page may not edit never sends one,
  // whatever dispatched the event (a disabled control only stops real clicks).
  function writable(key: string): boolean {
    const entry = all().find((row) => row.key === key);
    return !!entry && canEditInstructions(entry, opts.scope);
  }

  // A stored value the daemon could not parse is read-only and shows no text;
  // the error keeps it from reading as a clean, empty level.
  function invalid(entry: SnapshotInstructionEntry): boolean {
    return entry.disabled_reason === "invalid_value";
  }

  // While a write runs, every write action on the card is disabled so a
  // click cannot be silently dropped. The written level's text is read-only
  // until the reply lands, so the reply cannot overwrite a concurrent edit;
  // every other text field stays editable.
  function lock(): void {
    if (inflight === null) host.removeAttribute("aria-busy");
    else host.setAttribute("aria-busy", "true");
    for (const refresh of refreshers) refresh();
  }

  async function mutate(change: InstructionChange, messageKey: string, done?: () => void): Promise<void> {
    if (inflight !== null || !writable(change.key)) return;
    inflight = messageKey;
    const active = doc.activeElement instanceof HTMLElement && list.contains(doc.activeElement) ? doc.activeElement : null;
    const focus = active ? active.dataset.hinstrFocus : undefined;
    messages.delete(messageKey);
    lock();
    // A disabled button cannot hold keyboard focus; park it on the same
    // block's text until the write settles.
    let parked: string | undefined;
    if (active instanceof HTMLButtonElement && active.disabled) {
      const field = active.closest<HTMLElement>(".hinstr-level, .hinstr-add")?.querySelector<HTMLElement>("textarea");
      if (field) {
        field.focus({ preventScroll: true });
        parked = field.dataset.hinstrFocus;
      }
    }
    try {
      const request = changeRequest(change);
      const result = await opts.request(request.path, request.body);
      opts.commit(result);
      if (done) done();
    } catch (error) {
      messages.set(messageKey, { text: errorText(error), error: true });
    } finally {
      inflight = null;
      // The page may have replaced this card meanwhile; the current one
      // shows the result and the old one stays detached.
      const card = owner;
      if (card && card.host.isConnected) card.finish(focus, parked);
    }
  }

  function finish(focus: string | undefined, parked: string | undefined): void {
    const current = doc.activeElement instanceof HTMLElement && doc.activeElement !== doc.body ? doc.activeElement : null;
    // Focus returns only from the parked field or from nowhere; someone who
    // moved on, inside the card or out of it, keeps that field and its caret.
    const parkedHere = current !== null && list.contains(current) && parked !== undefined && current.dataset.hinstrFocus === parked;
    sync(current === null || parkedHere ? focus : undefined);
  }

  function sourceText(state: LevelState): string {
    if (state.textSource === "global") return tr("js.settings.hinstr.source_global");
    if (state.textSource === "default") return tr("js.settings.hinstr.source_default");
    return tr("js.settings.hinstr.source_none");
  }

  function focusKey(node: HTMLElement, key: string): void {
    node.dataset.hinstrFocus = key;
  }

  function applyMessage(hint: HTMLElement, message: Message | undefined, fallback: string): void {
    hint.className = "hint hinstr-status" + (message && message.error ? " err" : "");
    hint.setAttribute("role", message && message.error ? "alert" : "status");
    hint.textContent = message ? message.text : fallback;
  }

  // nodeId is unique on the page (row index based), and harnessNameId names
  // the article's harness, so a model switch reads "Enabled <harness> <model>".
  function levelBlock(entry: SnapshotInstructionEntry, model: string | null, editable: boolean, nodeId: string, harnessNameId: string): HTMLElement {
    const state = levelState(entry, model);
    const id = draftKey(entry.key, model);
    const block = el("div", "hinstr-level");
    block.dataset.hinstrLevel = model === null ? "harness" : "model";
    block.dataset.hinstrModel = model ?? "";
    block.dataset.hinstrSource = state.textSource;
    block.dataset.hinstrDisabled = String(state.disabled);
    block.classList.toggle("is-disabled", state.disabled);
    block.classList.toggle("is-override", state.overridden);

    const head = el("header", "hinstr-level-head");
    const name = el("span", "hinstr-level-name");
    name.id = nodeId + "-name";
    if (model === null) name.textContent = tr("js.settings.hinstr.harness_level", opts.harnessLabel(harnessOf(entry.key)));
    else name.append(el("code", "hinstr-model", model));
    const source = el("span", "hinstr-pill hinstr-source", sourceText(state));
    source.classList.toggle("is-global", state.textSource === "global");
    source.title = state.overridden ? opts.scopeName("global") : "";
    const off = el("span", "hinstr-pill hinstr-off", tr("js.settings.hinstr.disabled"));
    off.hidden = !state.disabled;
    const toggle = btn("hinstr-switch", "", () => {
      if (!editable) return;
      const patch = levelPatch(state, undefined, !state.disabled);
      if (patch) void mutate(setChange(entry.key, model, patch), id);
    });
    toggle.id = nodeId + "-toggle";
    toggle.setAttribute("role", "switch");
    toggle.setAttribute("aria-checked", String(!state.disabled));
    toggle.setAttribute("aria-label", tr("js.settings.hinstr.enabled"));
    // Its own label, then the level it switches; a model level adds the harness.
    toggle.setAttribute("aria-labelledby", [toggle.id, ...(model === null ? [] : [harnessNameId]), name.id].join(" "));
    toggle.title = tr("js.settings.hinstr.enabled");
    toggle.dataset.hinstrAction = "toggle";
    toggle.append(el("span", "hinstr-knob"));
    focusKey(toggle, id + "|toggle");
    head.append(name, source, off, toggle);

    const text = el("textarea", "hinstr-text");
    // A read-only view shows the effective value; a Global draft waits for Global.
    const draft = editable ? drafts.get(id) : undefined;
    text.value = draft ?? state.text;
    text.rows = Math.min(10, Math.max(3, text.value.split("\n").length));
    text.placeholder = tr("js.settings.hinstr.placeholder");
    text.spellcheck = false;
    text.setAttribute("aria-label", model === null ? name.textContent || entry.key : model);
    text.dataset.hinstrText = "1";
    focusKey(text, id + "|text");

    const footer = el("footer", "hinstr-actions");
    const hint = el("span", "hint hinstr-status");
    hint.dataset.hinstrStatus = "1";
    const save = btn("btn pri save-btn", tr("js.settings.save"), () => {
      if (!editable) return;
      const value = text.value;
      const patch = levelPatch(state, value);
      if (!patch) {
        drafts.delete(id);
        sync();
        return;
      }
      void mutate(setChange(entry.key, model, patch), id, () => {
        if (drafts.get(id) === value) drafts.delete(id);
      });
    });
    save.dataset.hinstrAction = "save";
    const resetLabel = state.hasDefault ? "js.settings.hinstr.reset_default" : model === null ? "js.settings.hinstr.clear" : "js.settings.hinstr.remove";
    const reset = btn("btn hinstr-reset", tr(resetLabel), () => {
      if (!editable) return;
      void mutate(resetChange(entry.key, model), id, () => drafts.delete(id));
    });
    reset.dataset.hinstrAction = "reset";
    focusKey(save, id + "|save");
    focusKey(reset, id + "|reset");
    footer.append(hint, save, reset);

    const broken: Message | undefined = invalid(entry) ? { text: opts.statusText("config_error"), error: true } : undefined;
    const baseHint = !editable ? tr("js.settings.hinstr.read_only") : state.disabled
      ? tr("js.settings.hinstr.disabled_hint") : !state.hasText ? tr("js.settings.hinstr.empty_hint") : "";
    function refresh(): void {
      const dirty = text.value !== state.text;
      const locked = inflight !== null;
      save.hidden = !dirty;
      // Hidden Save stays disabled too: the page reads enabled .save-btn as a draft.
      save.disabled = !dirty || !editable || !text.value.trim() || locked;
      toggle.disabled = !editable || locked;
      reset.disabled = !editable || !state.overridden || locked;
      text.readOnly = !editable || inflight === id;
      const pendingHint = dirty ? tr(text.value.trim() ? "js.settings.hinstr.unsaved" : "js.settings.hinstr.text_required") : baseHint;
      const message = inflight === id ? { text: tr("js.settings.saving"), error: false } : messages.get(id) ?? (dirty ? undefined : broken);
      applyMessage(hint, message, pendingHint);
    }
    text.addEventListener("input", () => {
      if (!editable) {
        text.value = state.text;
        return;
      }
      if (text.value === state.text) drafts.delete(id);
      else drafts.set(id, text.value);
      messages.delete(id);
      refresh();
    });
    refresh();
    refreshers.push(refresh);
    block.append(head, text, footer);
    return block;
  }

  function addForm(entry: SnapshotInstructionEntry, ids: readonly string[], editable: boolean, hintId: string): HTMLElement {
    const key = entry.key;
    const messageKey = addDraftKey(key);
    const form = el("form", "hinstr-add");
    form.dataset.hinstrAdd = "1";
    const state = (editable ? addDrafts.get(key) : undefined) ?? { id: "", text: "" };
    const idInput = el("input", "hinstr-model-input");
    idInput.type = "text";
    idInput.spellcheck = false;
    idInput.autocomplete = "off";
    idInput.value = state.id;
    idInput.placeholder = tr("js.settings.hinstr.model_id_placeholder");
    idInput.dataset.hinstrModelId = "1";
    idInput.readOnly = !editable;
    focusKey(idInput, messageKey + "|id");
    const text = el("textarea", "hinstr-text");
    text.rows = 2;
    text.value = state.text;
    text.spellcheck = false;
    text.placeholder = tr("js.settings.hinstr.placeholder");
    text.dataset.hinstrAddText = "1";
    text.readOnly = !editable;
    text.setAttribute("aria-label", tr("js.settings.hinstr.add_text"));
    focusKey(text, messageKey + "|text");
    const submit = el("button", "btn pri", tr("js.settings.hinstr.add"));
    submit.type = "submit";
    submit.dataset.hinstrAction = "add";
    focusKey(submit, messageKey + "|add");
    const hint = el("span", "hint hinstr-status");
    hint.dataset.hinstrStatus = "1";
    hint.id = hintId;
    idInput.setAttribute("aria-describedby", hint.id);

    function refresh(): void {
      const id = idInput.value;
      const error = validateModelId(id);
      const exists = !error && ids.includes(id);
      submit.disabled = !editable || !!error || exists || !text.value.trim() || inflight !== null;
      idInput.setAttribute("aria-invalid", String(!!id && (!!error || exists)));
      const fallback = !id || error === "required" ? tr("js.settings.hinstr.model_id_help")
        : error ? tr(idErrors[error]) : exists ? tr("js.settings.hinstr.model_exists")
        : !text.value.trim() ? tr("js.settings.hinstr.text_required") : "";
      const message = inflight === messageKey ? { text: tr("js.settings.saving"), error: false } : messages.get(messageKey);
      applyMessage(hint, message, fallback);
    }
    function remember(): void {
      if (!editable) {
        idInput.value = "";
        text.value = "";
        return;
      }
      messages.delete(messageKey);
      if (idInput.value || text.value) addDrafts.set(key, { id: idInput.value, text: text.value });
      else addDrafts.delete(key);
      refresh();
    }
    idInput.addEventListener("input", remember);
    text.addEventListener("input", remember);
    form.addEventListener("submit", (event) => {
      event.preventDefault();
      if (!editable) return;
      refresh();
      if (submit.disabled) return;
      const id = idInput.value;
      const value = text.value;
      void mutate(setChange(key, id, { text: value }), messageKey, () => {
        const current = addDrafts.get(key);
        if (current && current.id === id && current.text === value) addDrafts.delete(key);
      });
    });
    const idLabel = el("label", "hinstr-field");
    idLabel.append(el("span", "", tr("js.settings.hinstr.model_id")), idInput);
    const actions = el("div", "hinstr-actions");
    actions.append(hint, submit);
    form.append(el("h5", "", tr("js.settings.hinstr.add_model")), idLabel, text, actions);
    refresh();
    refreshers.push(refresh);
    return form;
  }

  function harnessArticle(entry: SnapshotInstructionEntry, index: number): HTMLElement {
    const harness = harnessOf(entry.key);
    const editable = canEditInstructions(entry, opts.scope);
    const broken = invalid(entry);
    const base = levelState(entry, null);
    const ids = modelIds(entry);
    const overridden = hasGlobalOverride(entry);
    const open = expanded.get(entry.key) ?? (broken || base.hasText || overridden || ids.length > 0);
    const article = el("article", "hinstr-harness");
    article.dataset.configKey = entry.key;
    article.dataset.hinstrHarness = harness;
    article.dataset.hinstrExpanded = String(open);
    if (broken) article.dataset.hinstrInvalid = "1";
    article.classList.toggle("is-override", overridden);

    // Row-index ids: harness names that differ only by punctuation stay distinct.
    const nodeId = "hinstr-" + index;
    const bodyId = "hinstr-body-" + index;
    const head = btn("hinstr-head", "", () => {
      expanded.set(entry.key, !open);
      sync();
    });
    head.setAttribute("aria-expanded", String(open));
    head.setAttribute("aria-controls", bodyId);
    head.dataset.hinstrToggle = "1";
    focusKey(head, entry.key + "|head");
    const summary = el("span", "hinstr-summary");
    const stateText = broken ? opts.statusText("config_error") : base.disabled ? tr("js.settings.hinstr.disabled") : sourceText(base);
    const state = el("span", "hinstr-pill", stateText);
    state.classList.toggle("is-global", !broken && !base.disabled && base.textSource === "global");
    state.classList.toggle("hinstr-off", broken || base.disabled);
    summary.append(state);
    if (ids.length) summary.append(el("span", "hinstr-pill", tr("js.settings.hinstr.models_count", ids.length)));
    if (overridden) {
      const dot = el("span", "hinstr-dot");
      dot.title = tr("js.settings.hinstr.source_global");
      summary.append(dot);
    }
    const chev = el("span", "chev", "▾");
    chev.setAttribute("aria-hidden", "true");
    const name = el("span", "hinstr-name", opts.harnessLabel(harness));
    name.id = nodeId + "-harness";
    head.append(name, el("code", "hinstr-key", entry.key), summary, chev);

    const body = el("div", "hinstr-body");
    body.id = bodyId;
    body.hidden = !open;
    if (open) {
      const models = el("section", "hinstr-models");
      const modelsHead = el("header", "hinstr-models-head");
      modelsHead.append(el("h4", "", tr("js.settings.hinstr.models")), el("p", "hint", tr("js.settings.hinstr.models_help")));
      models.append(modelsHead);
      ids.forEach((id, n) => models.append(levelBlock(entry, id, editable, nodeId + "-m" + n, name.id)));
      models.append(addForm(entry, ids, editable, nodeId + "-add-hint"));
      body.append(levelBlock(entry, null, editable, nodeId + "-h", name.id), models);
    }
    article.append(head, body);
    return article;
  }

  function sync(preferred?: string): void {
    const active = doc.activeElement instanceof HTMLElement && list.contains(doc.activeElement) ? doc.activeElement : null;
    const focus = preferred ?? (active ? active.dataset.hinstrFocus : undefined);
    const range = active instanceof HTMLTextAreaElement || active instanceof HTMLInputElement
      ? [active.selectionStart, active.selectionEnd] as const : null;
    const entries = shown();
    refreshers = [];
    list.replaceChildren(...entries.map(harnessArticle));
    host.hidden = !entries.length;
    if (inflight === null) host.removeAttribute("aria-busy");
    else host.setAttribute("aria-busy", "true");
    if (!focus) return;
    for (const node of list.querySelectorAll<HTMLElement>("[data-hinstr-focus]")) {
      if (node.dataset.hinstrFocus !== focus) continue;
      const target = node instanceof HTMLButtonElement && node.disabled
        ? node.closest<HTMLElement>(".hinstr-level, .hinstr-add")?.querySelector<HTMLElement>("textarea") ?? node : node;
      target.focus({ preventScroll: true });
      if (range && (target instanceof HTMLTextAreaElement || target instanceof HTMLInputElement) && range[0] !== null && range[1] !== null) {
        target.setSelectionRange(range[0], range[1]);
      }
      break;
    }
  }

  owner = { host, finish };
  sync();
  return { sync: () => sync() };
}
