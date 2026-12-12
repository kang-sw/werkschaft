import assert from "node:assert/strict";
import test from "node:test";

import {
  changeRequest,
  harnessOf,
  hasGlobalOverride,
  levelPatch,
  levelState,
  mergeInstructionEntries,
  modelIds,
  resetChange,
  setChange,
  validateModelId,
  type SnapshotInstructionEntry,
} from "./lib/harness-instructions/model.ts";
import {
  canEditInstructions,
  hasInstructionDrafts,
  renderHarnessInstructions,
  resetInstructionState,
} from "./settings-harness-instructions.ts";

const seed = "Wait for completion notifications.";

function entry(over: Partial<SnapshotInstructionEntry> = {}): SnapshotInstructionEntry {
  return {
    key: "agent.harness_instructions.codex",
    editable: true,
    default: { text: seed },
    value: { text: seed },
    layers: [{ scope: "builtin" }, { scope: "global" }],
    ...over,
  };
}

test("shipped harness text reads as the default source", () => {
  const state = levelState(entry(), null);
  assert.equal(state.text, seed);
  assert.equal(state.textSource, "default");
  assert.equal(state.disabled, false);
  assert.equal(state.overridden, false);
  assert.equal(state.hasDefault, true);
  assert.equal(harnessOf("agent.harness_instructions.pi-rpc"), "pi-rpc");
});

test("a disabled global override keeps the merged text and names both sources", () => {
  const row = entry({
    value: { text: seed, disabled: true },
    layers: [{ scope: "global", selected: { disabled: true } }],
  });
  const state = levelState(row, null);
  assert.equal(state.text, seed);
  assert.equal(state.disabled, true);
  assert.equal(state.textSource, "default");
  assert.equal(state.disabledSource, "global");
  assert.equal(state.overridden, true);
});

test("model levels are exact, sorted and prototype-safe", () => {
  const models = JSON.parse('{"__proto__":{"text":"p"},"gpt-6.3/x":{"disabled":true},"constructor":{"text":7}}');
  const row = entry({ value: { text: seed, models }, layers: [{ scope: "global", selected: { models } }] });
  assert.deepEqual(modelIds(row), ["__proto__", "constructor", "gpt-6.3/x"]);
  assert.equal(levelState(row, "__proto__").text, "p");
  assert.equal(levelState(row, "constructor").hasText, false, "non-string text is ignored");
  assert.equal(levelState(row, "gpt-6.3/x").disabled, true);
  assert.equal(levelState(row, "toString").overridden, false);
  assert.equal(hasGlobalOverride(row), true);
  assert.equal(({} as Record<string, unknown>).text, undefined);
});

test("set and reset send only one level and strip the action", () => {
  const state = levelState(entry(), null);
  assert.equal(levelPatch(state, seed), null, "unchanged text sends nothing");
  assert.deepEqual(levelPatch(state, undefined, true), { disabled: true });
  assert.deepEqual(levelPatch(state, "new"), { text: "new" });

  const harness = changeRequest(setChange("agent.harness_instructions.codex", null, { disabled: true }));
  assert.equal(harness.path, "/api/config/set");
  assert.deepEqual(harness.body, { scope: "global", key: "agent.harness_instructions.codex", selectors: {}, value: { disabled: true } });
  assert.equal(Object.hasOwn(harness.body, "action"), false);

  const model = changeRequest(setChange("agent.harness_instructions.codex", "__proto__", { text: "x" }));
  assert.equal(JSON.stringify(model.body.value), '{"models":{"__proto__":{"text":"x"}}}');

  const reset = changeRequest(resetChange("agent.harness_instructions.codex", "gpt-6.3"));
  assert.equal(reset.path, "/api/config/reset");
  assert.deepEqual(reset.body, { scope: "global", key: "agent.harness_instructions.codex", selectors: { model: "gpt-6.3" } });
  assert.deepEqual(changeRequest(resetChange("agent.harness_instructions.codex", null)).body.selectors, {});
});

test("model IDs are taken exactly as typed", () => {
  assert.equal(validateModelId(""), "required");
  assert.equal(validateModelId(" gpt"), "spaces");
  assert.equal(validateModelId("gpt 5"), "spaces");
  assert.equal(validateModelId("claude-opus-5-5[1m]"), "");
  assert.equal(validateModelId("openrouter/vendor:model~v1.2_x"), "");
  assert.equal(validateModelId("x".repeat(128)), "");
  assert.equal(validateModelId("x".repeat(129)), "invalid", "LaunchModelPattern caps at 128");
  assert.equal(validateModelId("model@2"), "invalid");
  assert.equal(validateModelId("modèle"), "invalid");
});

test("mutation results replace rows by key and keep page editability", () => {
  const rows = [
    { key: "agent.harness_instructions.claude", editable: false, disabled_reason: "global_only", value: {} },
    { key: "workflow.lang", value: "en" },
  ];
  const fresh = { key: "agent.harness_instructions.claude", editable: true, value: { text: "hi" }, default: {}, layers: [] };
  const merged = mergeInstructionEntries(rows, { entry: fresh, affected_entries: [fresh, { key: "workflow.lang", value: "ko" }] });
  assert.equal(merged.length, 2);
  assert.deepEqual((merged[0] as Record<string, unknown>).value, { text: "hi" });
  assert.equal((merged[0] as Record<string, unknown>).editable, false);
  assert.equal((merged[0] as Record<string, unknown>).disabled_reason, "global_only");
  assert.equal(merged[1], rows[1], "non-instruction rows are left to their own owners");
});

test("only an editable row viewed at Global scope is editable; drafts start empty", () => {
  resetInstructionState();
  assert.equal(hasInstructionDrafts(), false);
  assert.equal(canEditInstructions(entry({ editable: true }), "global"), true);
  assert.equal(canEditInstructions(entry({ editable: false, disabled_reason: "builtin_read_only" }), "global"), false);
  for (const scope of ["project", "repo", "session", "builtin"]) {
    assert.equal(canEditInstructions(entry({ editable: false, disabled_reason: "global_only" }), scope), false, scope);
    assert.equal(canEditInstructions(entry({ editable: true }), scope), false, scope);
  }
});

test("one model level is read by own-property lookup without touching sibling IDs", () => {
  const reads: string[] = [];
  const models: Record<string, unknown> = {};
  for (const id of ["a", "gpt-5.1", "__proto__", "constructor"]) {
    Object.defineProperty(models, id, {
      enumerable: true,
      get() {
        reads.push(id);
        return { text: id + " note" };
      },
    });
  }
  const row = entry({ default: {}, value: { models } as never, layers: [{ scope: "global", selected: { models } as never }] });
  for (const id of ["gpt-5.1", "__proto__", "constructor"]) {
    reads.length = 0;
    const state = levelState(row, id);
    assert.equal(state.text, id + " note", id);
    assert.equal(state.textSource, "global", id);
    assert.deepEqual([...new Set(reads)], [id], id + " reads only its own entry");
  }
  reads.length = 0;
  assert.equal(levelState(row, "toString").textSource, "none");
  assert.deepEqual(reads, [], "an absent ID inspects no entry");
});

test("model lookup is exact for dotted IDs and never follows the prototype", () => {
  const models = JSON.parse('{"gpt-5.1":{"text":"dot"},"gpt":{"5.1":{"text":"nested"}},"gpt-5":{"text":"plain"}}');
  const row = entry({ default: {}, value: { models }, layers: [{ scope: "global", selected: { models } }] });
  assert.equal(levelState(row, "gpt-5.1").text, "dot");
  assert.equal(levelState(row, "gpt").hasText, false, "a nested object is not a dotted path");
  assert.equal(levelState(row, "gpt-5").text, "plain");
  for (const id of ["gpt-5.1-mini", "GPT-5.1", "toString", "hasOwnProperty", "__proto__", "constructor", "valueOf"]) {
    const state = levelState(row, id);
    assert.equal(state.textSource, "none", id);
    assert.equal(state.hasText, false, id);
    assert.equal(state.disabled, false, id);
    assert.equal(state.overridden, false, id);
  }
  const bare = Object.create(null) as Record<string, unknown>;
  bare["gpt-5.1"] = { disabled: true };
  assert.equal(levelState(entry({ default: {}, value: { models: bare as never }, layers: [] }), "gpt-5.1").disabled, true, "null-prototype maps read");
});

// ---- Card DOM: a minimal fake document --------------------------------

type Handler = (event: FakeEvent) => void;

interface FakeEvent {
  readonly type: string;
  readonly target: FakeElement;
  preventDefault(): void;
}

class FakeDocument {
  activeElement: FakeElement | null = null;
  readonly body: FakeElement;
  constructor() {
    this.body = this.createElement("body");
  }
  createElement(tag: string): FakeElement {
    if (tag === "button") return new FakeButton(tag, this);
    if (tag === "textarea") return new FakeTextArea(tag, this);
    if (tag === "input") return new FakeInput(tag, this);
    return new FakeElement(tag, this);
  }
}

class FakeElement {
  readonly tagName: string;
  readonly ownerDocument: FakeDocument;
  className = "";
  id = "";
  title = "";
  type = "";
  hidden = false;
  dataset: Record<string, string> = {};
  attrs = new Map<string, string>();
  children: FakeElement[] = [];
  parent: FakeElement | null = null;
  listeners = new Map<string, Handler[]>();
  own = "";

  constructor(tag: string, doc: FakeDocument) {
    this.tagName = tag.toUpperCase();
    this.ownerDocument = doc;
  }

  get textContent(): string {
    return this.own + this.children.map((child) => child.textContent).join("");
  }

  set textContent(value: string) {
    this.own = value;
    this.children = [];
  }

  get classList(): { toggle(name: string, force?: boolean): boolean; contains(name: string): boolean } {
    const names = () => this.className.split(/\s+/).filter(Boolean);
    return {
      toggle: (name, force) => {
        const want = force ?? !names().includes(name);
        const rest = names().filter((item) => item !== name);
        this.className = (want ? [...rest, name] : rest).join(" ");
        return want;
      },
      contains: (name) => names().includes(name),
    };
  }

  get isConnected(): boolean {
    let node: FakeElement | null = this;
    while (node.parent) node = node.parent;
    return node === this.ownerDocument.body;
  }

  append(...nodes: Array<FakeElement | string>): void {
    for (const item of nodes) {
      const node = typeof item === "string" ? this.text(item) : item;
      node.remove();
      node.parent = this;
      this.children.push(node);
    }
  }

  replaceChildren(...nodes: Array<FakeElement | string>): void {
    for (const child of this.children) child.parent = null;
    this.children = [];
    this.append(...nodes);
  }

  remove(): void {
    if (!this.parent) return;
    this.parent.children = this.parent.children.filter((child) => child !== this);
    this.parent = null;
  }

  text(value: string): FakeElement {
    const node = new FakeElement("#text", this.ownerDocument);
    node.own = value;
    return node;
  }

  setAttribute(name: string, value: string): void {
    this.attrs.set(name, String(value));
  }

  getAttribute(name: string): string | null {
    return this.attrs.get(name) ?? null;
  }

  removeAttribute(name: string): void {
    this.attrs.delete(name);
  }

  hasAttribute(name: string): boolean {
    return this.attrs.has(name);
  }

  addEventListener(type: string, handler: Handler): void {
    this.listeners.set(type, [...(this.listeners.get(type) ?? []), handler]);
  }

  dispatch(type: string): void {
    const event: FakeEvent = { type, target: this, preventDefault() {} };
    for (const handler of this.listeners.get(type) ?? []) handler(event);
  }

  focus(): void {
    this.ownerDocument.activeElement = this;
  }

  contains(node: unknown): boolean {
    for (let cur = node instanceof FakeElement ? node : null; cur; cur = cur.parent) if (cur === this) return true;
    return false;
  }

  matches(selector: string): boolean {
    return selector.split(",").some((part) => {
      if (this.tagName === "#TEXT") return false;
      if (part.trim() === "*") return true;
      const m = /^([a-z0-9]+)?(?:\.([\w-]+))?(?:\[([\w-]+)(?:="?([^"\]]*)"?)?\])?$/i.exec(part.trim());
      if (!m) return false;
      const [, tag, cls, attr, value] = m;
      if (tag && this.tagName !== tag.toUpperCase()) return false;
      if (cls && !this.classList.contains(cls)) return false;
      if (attr) {
        const actual = attr.startsWith("data-")
          ? this.dataset[attr.slice(5).replace(/-([a-z])/g, (_, ch: string) => ch.toUpperCase())]
          : attr === "id" ? this.id || undefined : this.attrs.get(attr);
        if (actual === undefined || (value !== undefined && actual !== value)) return false;
      }
      return true;
    });
  }

  querySelectorAll<T = FakeElement>(selector: string): T[] {
    const out: FakeElement[] = [];
    const walk = (node: FakeElement) => {
      for (const child of node.children) {
        if (child.matches(selector)) out.push(child);
        walk(child);
      }
    };
    walk(this);
    return out as T[];
  }

  querySelector<T = FakeElement>(selector: string): T | null {
    return (this.querySelectorAll(selector)[0] as T | undefined) ?? null;
  }

  closest<T = FakeElement>(selector: string): T | null {
    for (let cur: FakeElement | null = this; cur; cur = cur.parent) if (cur.matches(selector)) return cur as T;
    return null;
  }
}

class FakeButton extends FakeElement {
  #disabled = false;
  get disabled(): boolean {
    return this.#disabled;
  }
  // Like a browser, disabling the focused button drops focus to the page.
  set disabled(value: boolean) {
    this.#disabled = value;
    if (value && this.ownerDocument.activeElement === this) this.ownerDocument.activeElement = this.ownerDocument.body;
  }
  override focus(): void {
    if (!this.disabled) super.focus();
  }
  // A user click: focus, then the handler, unless the control is disabled.
  click(): void {
    if (this.disabled) return;
    this.focus();
    this.dispatch("click");
  }
}

class FakeField extends FakeElement {
  value = "";
  placeholder = "";
  readOnly = false;
  disabled = false;
  spellcheck = true;
  selectionStart: number | null = 0;
  selectionEnd: number | null = 0;
  setSelectionRange(start: number, end: number): void {
    this.selectionStart = start;
    this.selectionEnd = end;
  }
  // Typing: the value, the caret at its end, and the input event.
  type_(value: string): void {
    this.focus();
    this.value = value;
    this.setSelectionRange(value.length, value.length);
    this.dispatch("input");
  }
}

class FakeTextArea extends FakeField {
  rows = 0;
}

class FakeInput extends FakeField {
  autocomplete = "";
}

Object.assign(globalThis, {
  HTMLElement: FakeElement,
  HTMLButtonElement: FakeButton,
  HTMLTextAreaElement: FakeTextArea,
  HTMLInputElement: FakeInput,
});

const codexKey = "agent.harness_instructions.codex";
const claudeKey = "agent.harness_instructions.claude";

function rows(): SnapshotInstructionEntry[] {
  return [
    entry({ key: claudeKey, default: {}, value: { text: "claude note" }, layers: [{ scope: "global", selected: { text: "claude note" } }] }),
    entry({ value: { text: seed, models: { "gpt-5.5": { text: "gpt note" } } }, layers: [{ scope: "global", selected: { models: { "gpt-5.5": { text: "gpt note" } } } }] }),
  ];
}

interface Pending {
  readonly path: string;
  readonly body: Record<string, unknown>;
  readonly resolve: (value: unknown) => void;
}

function page(initial: SnapshotInstructionEntry[], scope = "global") {
  const doc = new FakeDocument();
  let entries = initial;
  const requests: Pending[] = [];
  const commits: unknown[] = [];
  const mount = () => {
    const host = doc.createElement("section");
    doc.body.append(host);
    const card = renderHarnessInstructions({
      host: host as unknown as HTMLElement,
      entries: () => entries,
      matches: () => true,
      unfiltered: true,
      scope,
      scopeName: (name) => "scope:" + name,
      globalHref: "",
      navigate: () => {},
      harnessLabel: (name) => "H(" + name + ")",
      tr: (key, ...args) => (args.length ? key + ":" + args.join("|") : key),
      request: (path, body) => new Promise((resolve) => requests.push({ path, body, resolve })),
      statusText: (code) => "status:" + code,
      commit: (result) => {
        commits.push(result);
        entries = mergeInstructionEntries(entries, result);
      },
    });
    return { host, card };
  };
  return { doc, requests, commits, mount, entries: () => entries };
}

// Runs after every pending microtask, so a resolved write has settled.
const settle = () => new Promise<void>((resolve) => setImmediate(resolve));

function levelIn(host: FakeElement, key: string, model: string | null): FakeElement {
  const article = host.querySelectorAll("article").find((node) => node.dataset.configKey === key);
  assert.ok(article, "article " + key);
  const block = article.querySelectorAll(".hinstr-level").find((node) => node.dataset.hinstrModel === (model ?? ""));
  assert.ok(block, "level " + key + " " + model);
  return block;
}

const control = <T extends FakeElement>(block: FakeElement, selector: string): T => {
  const node = block.querySelector<T>(selector);
  assert.ok(node, selector);
  return node;
};

function writeActions(host: FakeElement): FakeButton[] {
  return host.querySelectorAll<FakeButton>("[data-hinstr-action]");
}

test("a pending write disables every write action on the card and keeps drafts editable", async () => {
  resetInstructionState();
  const p = page(rows());
  const { host } = p.mount();
  const claudeText = control<FakeTextArea>(levelIn(host, claudeKey, null), "textarea");
  claudeText.type_("claude draft");
  assert.equal(control<FakeButton>(levelIn(host, claudeKey, null), "[data-hinstr-action=save]").disabled, false);

  control<FakeButton>(levelIn(host, codexKey, null), "[data-hinstr-action=toggle]").click();
  assert.equal(p.requests.length, 1);
  assert.deepEqual(p.requests[0]?.body, { scope: "global", key: codexKey, selectors: {}, value: { disabled: true } });
  assert.equal(host.getAttribute("aria-busy"), "true");
  for (const action of writeActions(host)) assert.equal(action.disabled, true, "locked " + action.dataset.hinstrAction);
  const written = control<FakeTextArea>(levelIn(host, codexKey, null), "textarea");
  for (const field of host.querySelectorAll<FakeField>("textarea, input")) {
    assert.equal(field.disabled, false);
    assert.equal(field.readOnly, field === written, "only the written level's text is read-only");
  }
  assert.equal(control(levelIn(host, codexKey, null), "[data-hinstr-status]").textContent, "js.settings.saving");
  assert.ok(p.doc.activeElement === control(levelIn(host, codexKey, null), "textarea"), "keyboard focus parks in the pressed block");

  // A sibling draft stays editable, and a forced click on its locked Save sends nothing.
  const siblingText = control<FakeTextArea>(levelIn(host, codexKey, "gpt-5.5"), "textarea");
  siblingText.type_("gpt draft");
  const siblingSave = control<FakeButton>(levelIn(host, codexKey, "gpt-5.5"), "[data-hinstr-action=save]");
  assert.equal(siblingSave.disabled, true);
  siblingSave.disabled = false;
  siblingSave.click();
  assert.equal(p.requests.length, 1, "no second write while one is in flight");
  siblingSave.disabled = true;
  assert.equal(hasInstructionDrafts(), true);
  // Back to typing in the sibling while the write is still in flight.
  siblingText.type_("gpt draft");

  const updated = entry({ value: { text: seed, disabled: true, models: { "gpt-5.5": { text: "gpt note" } } },
    layers: [{ scope: "global", selected: { disabled: true, models: { "gpt-5.5": { text: "gpt note" } } } }] });
  p.requests[0]?.resolve({ entry: updated, affected_entries: [updated] });
  await settle();
  assert.equal(host.hasAttribute("aria-busy"), false);
  assert.equal(levelIn(host, codexKey, null).dataset.hinstrDisabled, "true");
  assert.equal(control<FakeTextArea>(levelIn(host, claudeKey, null), "textarea").value, "claude draft");
  assert.equal(control<FakeTextArea>(levelIn(host, codexKey, "gpt-5.5"), "textarea").value, "gpt draft");
  assert.equal(control<FakeButton>(levelIn(host, codexKey, "gpt-5.5"), "[data-hinstr-action=save]").disabled, false);
  assert.equal(control<FakeButton>(levelIn(host, codexKey, null), "[data-hinstr-action=toggle]").disabled, false);
  assert.ok(p.doc.activeElement === control<FakeTextArea>(levelIn(host, codexKey, "gpt-5.5"), "textarea"),
    "the field typed into during the write keeps focus");
  resetInstructionState();
});

test("a write that settles after a page re-render updates the new card and leaves the old one detached", async () => {
  resetInstructionState();
  const p = page(rows());
  const first = p.mount();
  control<FakeButton>(levelIn(first.host, codexKey, "gpt-5.5"), "[data-hinstr-action=reset]").click();
  assert.equal(p.requests.length, 1);
  assert.deepEqual(p.requests[0]?.body.selectors, { model: "gpt-5.5" });

  // The page replaces its content: the old host leaves, a new card mounts.
  first.host.remove();
  const second = p.mount();
  assert.equal(second.host.getAttribute("aria-busy"), "true", "the new card shows the write in flight");
  for (const action of writeActions(second.host)) assert.equal(action.disabled, true, "new card locked " + action.dataset.hinstrAction);
  assert.equal(control(levelIn(second.host, codexKey, "gpt-5.5"), "[data-hinstr-status]").textContent, "js.settings.saving");

  // Someone types in a sibling, caret mid-text, while the write settles.
  const sibling = control<FakeTextArea>(levelIn(second.host, claudeKey, null), "textarea");
  sibling.type_("claude typing");
  sibling.setSelectionRange(3, 5);

  const updated = entry({ value: { text: seed }, layers: [{ scope: "global" }] });
  p.requests[0]?.resolve({ entry: updated, affected_entries: [updated] });
  await settle();
  assert.equal(p.commits.length, 1);
  assert.equal(second.host.hasAttribute("aria-busy"), false);
  const codexArticle = second.host.querySelectorAll("article").find((node) => node.dataset.configKey === codexKey);
  assert.deepEqual(codexArticle?.querySelectorAll(".hinstr-level").map((node) => node.dataset.hinstrModel), [""], "latest snapshot reached the new card");
  for (const action of writeActions(second.host)) {
    if (action.dataset.hinstrAction === "toggle") assert.equal(action.disabled, false, "unlocked toggle");
  }
  const focused = p.doc.activeElement as FakeTextArea;
  assert.ok(focused === control(levelIn(second.host, claudeKey, null), "textarea"), "focus stays in the sibling");
  assert.equal(focused.value, "claude typing");
  assert.deepEqual([focused.selectionStart, focused.selectionEnd], [3, 5], "caret kept");
  assert.equal(first.host.getAttribute("aria-busy"), "true", "the detached card was not re-rendered");
  resetInstructionState();
});

test("a level's text is read-only while its reset runs, and focus moved out of the card stays out", async () => {
  resetInstructionState();
  const p = page(rows());
  const { host } = p.mount();
  const outside = p.doc.createElement("input") as FakeInput;
  p.doc.body.append(outside);
  const modelText = control<FakeTextArea>(levelIn(host, codexKey, "gpt-5.5"), "textarea");
  modelText.type_("gpt draft");
  control<FakeButton>(levelIn(host, codexKey, "gpt-5.5"), "[data-hinstr-action=reset]").click();
  assert.equal(p.requests.length, 1);
  assert.equal(control<FakeTextArea>(levelIn(host, codexKey, "gpt-5.5"), "textarea").readOnly, true, "the reset level cannot take a concurrent edit");
  assert.equal(control<FakeTextArea>(levelIn(host, codexKey, null), "textarea").readOnly, false, "sibling level stays editable");
  assert.equal(control<FakeTextArea>(levelIn(host, claudeKey, null), "textarea").readOnly, false, "other harness stays editable");

  // Focus leaves the card (the page search, say) before the reply lands.
  outside.type_("search");
  const updated = entry({ value: { text: seed }, layers: [{ scope: "global" }] });
  p.requests[0]?.resolve({ entry: updated, affected_entries: [updated] });
  await settle();
  assert.equal(host.hasAttribute("aria-busy"), false);
  assert.ok(p.doc.activeElement === outside, "focus outside the card is not pulled back");
  assert.equal(control<FakeTextArea>(levelIn(host, codexKey, null), "textarea").readOnly, false);
  resetInstructionState();
});

test("switch names carry their level and ids stay unique across punctuation-only harness names", () => {
  resetInstructionState();
  const models = { "m.1": { text: "one" } };
  const p = page([
    entry({ key: "agent.harness_instructions.x.y", default: {}, value: { text: "a", models }, layers: [{ scope: "global", selected: { text: "a", models } }] }),
    entry({ key: "agent.harness_instructions.x_y", default: {}, value: { text: "b", models }, layers: [{ scope: "global", selected: { text: "b", models } }] }),
  ]);
  const { host } = p.mount();
  const all = [host, ...host.querySelectorAll("*")].filter((node) => node.id);
  const ids = all.map((node) => node.id);
  assert.equal(new Set(ids).size, ids.length, "unique ids " + ids.join(","));
  const byId = new Map(all.map((node) => [node.id, node] as const));
  const nameOf = (node: FakeElement) => (node.getAttribute("aria-labelledby") ?? "").split(" ").map((id) => {
    const ref = byId.get(id);
    assert.ok(ref, "labelledby target " + id);
    return ref === node ? ref.getAttribute("aria-label") : ref.textContent;
  }).join(" ");
  const names = host.querySelectorAll("[data-hinstr-action=toggle]").map(nameOf);
  assert.deepEqual(names, [
    "js.settings.hinstr.enabled js.settings.hinstr.harness_level:H(x.y)",
    "js.settings.hinstr.enabled H(x.y) m.1",
    "js.settings.hinstr.enabled js.settings.hinstr.harness_level:H(x_y)",
    "js.settings.hinstr.enabled H(x_y) m.1",
  ]);
  const described = host.querySelectorAll("[data-hinstr-model-id]").map((node) => node.getAttribute("aria-describedby") ?? "");
  assert.equal(new Set(described).size, 2, "add hints " + described.join(","));
  for (const id of described) assert.equal(byId.get(id)?.dataset.hinstrStatus, "1");
});

test("a stored value the daemon cannot parse shows the localized error, not a clean default", () => {
  resetInstructionState();
  const p = page([entry({ editable: false, disabled_reason: "invalid_value", default: {}, value: {}, layers: [{ scope: "global" }] })]);
  const { host } = p.mount();
  const article = host.querySelector("article");
  assert.ok(article);
  assert.equal(article.dataset.hinstrInvalid, "1");
  assert.equal(article.dataset.hinstrExpanded, "true", "the error is visible without expanding");
  assert.equal(article.querySelector(".hinstr-summary")?.children[0]?.textContent, "status:config_error");
  const hint = control(levelIn(host, codexKey, null), "[data-hinstr-status]");
  assert.equal(hint.textContent, "status:config_error");
  assert.equal(hint.classList.contains("err"), true);
  assert.equal(hint.getAttribute("role"), "alert");
  for (const action of writeActions(host)) {
    action.disabled = false;
    action.click();
  }
  assert.equal(p.requests.length, 0, "a malformed row is never written from the card");
});
