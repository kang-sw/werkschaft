import test from "node:test";
import assert from "node:assert/strict";
import { attach, owns } from "./model-picker.ts";
import type { ModelChoice } from "./lib/model-picker-types.ts";

const translations: Record<string, string> = {
  "js.sup.default": "Default",
  "js.lmenu.model.harness_default": "Harness default",
  "js.settings.combo.thinking": "Thinking",
  "js.settings.combo.unavailable": "Unavailable",
  "js.lead.ns.nomatch": "No matches",
  "js.lmenu.model.search": "Search models",
};
const tr = (key: string): string => translations[key] ?? key;

class FakeEvent {
  type: string;
  bubbles: boolean;
  cancelable: boolean;
  target: unknown = null;
  currentTarget: unknown = null;
  defaultPrevented = false;
  propagationStopped = false;
  immediateStopped = false;
  key = "";
  keyCode = 0;
  isComposing = false;
  metaKey = false;
  ctrlKey = false;
  altKey = false;
  shiftKey = false;

  constructor(type: string, init: { bubbles?: boolean; cancelable?: boolean; key?: string } = {}) {
    this.type = type;
    this.bubbles = init.bubbles ?? false;
    this.cancelable = init.cancelable ?? false;
    this.key = init.key ?? "";
  }

  preventDefault(): void {
    if (this.cancelable) this.defaultPrevented = true;
  }

  stopPropagation(): void {
    this.propagationStopped = true;
  }

  stopImmediatePropagation(): void {
    this.propagationStopped = true;
    this.immediateStopped = true;
  }
}

interface ListenerEntry {
  fn: (event: FakeEvent) => void;
  capture: boolean;
}

const abortCleanups = new WeakMap<AbortSignal, Set<() => void>>();

function cleanupOnAbort(signal: AbortSignal, cleanup: () => void): void {
  if (signal.aborted) {
    cleanup();
    return;
  }
  let cleanups = abortCleanups.get(signal);
  if (!cleanups) {
    cleanups = new Set();
    abortCleanups.set(signal, cleanups);
    signal.addEventListener("abort", () => {
      const pending = abortCleanups.get(signal);
      abortCleanups.delete(signal);
      if (pending) for (const fn of pending) fn();
    }, { once: true });
  }
  cleanups.add(cleanup);
}

class FakeTarget {
  listeners = new Map<string, ListenerEntry[]>();

  addEventListener(
    type: string,
    fn: (event: FakeEvent) => void,
    options?: boolean | { capture?: boolean; signal?: AbortSignal },
  ): void {
    const capture = typeof options === "boolean" ? options : options?.capture === true;
    const signal = typeof options === "object" ? options?.signal : undefined;
    if (signal?.aborted) return;
    const list = this.listeners.get(type) ?? [];
    const entry: ListenerEntry = { fn, capture };
    list.push(entry);
    this.listeners.set(type, list);
    if (signal) {
      cleanupOnAbort(signal, () => {
        const current = this.listeners.get(type);
        if (!current) return;
        const idx = current.indexOf(entry);
        if (idx >= 0) current.splice(idx, 1);
      });
    }
  }

  removeEventListener(
    type: string,
    fn: (event: FakeEvent) => void,
    options?: boolean | { capture?: boolean },
  ): void {
    const capture = typeof options === "boolean" ? options : options?.capture === true;
    const list = this.listeners.get(type);
    if (!list) return;
    const idx = list.findIndex(entry => entry.fn === fn && entry.capture === capture);
    if (idx >= 0) list.splice(idx, 1);
  }

  dispatchEvent(event: FakeEvent): boolean {
    return dispatchEventOn(this, event);
  }
}

class FakeNode extends FakeTarget {
  nodeType = 1;
  tagName: string;
  ownerDocument: FakeDocument;
  parentNode: FakeElement | null = null;
  childNodes: FakeNode[] = [];
  protected _text = "";

  constructor(doc: FakeDocument, tag: string) {
    super();
    this.ownerDocument = doc;
    this.tagName = tag;
  }

  get textContent(): string {
    if (this.childNodes.length) return this.childNodes.map(node => node.textContent).join("");
    return this._text;
  }

  set textContent(value: string) {
    this.childNodes = [];
    this._text = String(value ?? "");
  }

  get isConnected(): boolean {
    let top: FakeNode = this;
    while (top.parentNode) top = top.parentNode;
    return top === this.ownerDocument.documentElement;
  }

  get nextSibling(): FakeNode | null {
    const parent = this.parentNode;
    if (!parent) return null;
    const idx = parent.childNodes.indexOf(this);
    return idx >= 0 ? parent.childNodes[idx + 1] ?? null : null;
  }

  remove(): void {
    const parent = this.parentNode;
    if (!parent) return;
    const idx = parent.childNodes.indexOf(this);
    if (idx >= 0) parent.childNodes.splice(idx, 1);
    this.parentNode = null;
  }
}

class FakeText extends FakeNode {
  constructor(doc: FakeDocument, text: string) {
    super(doc, "#text");
    this.nodeType = 3;
    this._text = text;
  }
}

class FakeStyle {
  left = "";
  top = "";
  width = "";
  maxWidth = "";
  minWidth = "";
  maxHeight = "";

  setProperty(name: string, value: string): void {
    (this as unknown as Record<string, string>)[name] = value;
  }
}

function matchesSelector(node: FakeElement, selector: string): boolean {
  return selector.split(",").some(part => matchesCompound(node, part.trim()));
}

function matchesCompound(node: FakeElement, selector: string): boolean {
  let rest = selector;
  const tag = /^[a-zA-Z][\w-]*/.exec(rest);
  if (tag) {
    if (node.tagName.toLowerCase() !== tag[0].toLowerCase()) return false;
    rest = rest.slice(tag[0].length);
  }
  while (rest.length) {
    if (rest.startsWith(".")) {
      const match = /^\.([\w-]+)/.exec(rest);
      if (!match || !node.classList.contains(match[1]!)) return false;
      rest = rest.slice(match[0].length);
    } else if (rest.startsWith("[")) {
      const match = /^\[([\w-]+)(?:="([^"]*)")?\]/.exec(rest);
      if (!match) return false;
      const name = match[1]!;
      if (match[2] !== undefined) {
        if (node.getAttribute(name) !== match[2]) return false;
      } else if (!node.hasAttribute(name)
        && !(name === "disabled" && node.disabled)
        && !(name === "readonly" && node.readOnly)
        && !(name === "hidden" && node.hidden)) {
        return false;
      }
      rest = rest.slice(match[0].length);
    } else if (rest.startsWith(":disabled")) {
      if (!node.disabled) return false;
      rest = rest.slice(":disabled".length);
    } else if (rest.startsWith(":not(")) {
      const end = rest.indexOf(")");
      if (end < 0) return false;
      if (matchesSelector(node, rest.slice(5, end))) return false;
      rest = rest.slice(end + 1);
    } else {
      return false;
    }
  }
  return true;
}

class FakeElement extends FakeNode {
  className = "";
  id = "";
  type = "";
  value = "";
  placeholder = "";
  autocomplete = "";
  spellcheck = false;
  hidden = false;
  disabled = false;
  readOnly = false;
  popover = "";
  tabIndex = 0;
  scrollTop = 0;
  scrollHeight = 0;
  clientHeight = 0;
  dataset: Record<string, string> = {};
  attrs = new Map<string, string>();
  style = new FakeStyle();
  rect = { left: 10, top: 10, width: 120, height: 32 };

  constructor(doc: FakeDocument, tag: string) {
    super(doc, tag.toUpperCase());
  }

  get parentElement(): FakeElement | null {
    return this.parentNode;
  }

  get title(): string {
    return this.attrs.get("title") ?? "";
  }

  set title(value: string) {
    this.attrs.set("title", String(value));
  }

  get classList() {
    const read = (): string[] => this.className.split(/\s+/).filter(Boolean);
    const write = (tokens: string[]): void => { this.className = tokens.join(" "); };
    return {
      add: (...classes: string[]): void => {
        const tokens = read();
        for (const name of classes) if (!tokens.includes(name)) tokens.push(name);
        write(tokens);
      },
      remove: (...classes: string[]): void => {
        write(read().filter(name => !classes.includes(name)));
      },
      contains: (name: string): boolean => read().includes(name),
      toggle: (name: string, force?: boolean): boolean => {
        const want = force === undefined ? !read().includes(name) : force;
        const tokens = read();
        if (want && !tokens.includes(name)) write([...tokens, name]);
        else if (!want) write(tokens.filter(token => token !== name));
        return want;
      },
    };
  }

  get children(): FakeElement[] {
    return this.childNodes.filter((node): node is FakeElement => node instanceof FakeElement);
  }

  get firstChild(): FakeNode | null {
    return this.childNodes[0] ?? null;
  }

  appendChild<T extends FakeNode>(child: T): T {
    if (child.parentNode) child.remove();
    child.parentNode = this;
    this.childNodes.push(child);
    this._text = "";
    return child;
  }

  append(...nodes: Array<FakeNode | string>): void {
    for (const node of nodes) {
      if (typeof node === "string") {
        if (node) this.appendChild(new FakeText(this.ownerDocument, node));
      } else {
        this.appendChild(node);
      }
    }
  }

  insertBefore<T extends FakeNode>(node: T, ref: FakeNode | null): T {
    if (node.parentNode) node.remove();
    const idx = ref ? this.childNodes.indexOf(ref) : -1;
    if (idx >= 0) this.childNodes.splice(idx, 0, node);
    else this.childNodes.push(node);
    node.parentNode = this;
    this._text = "";
    return node;
  }

  setAttribute(name: string, value: string): void {
    this.attrs.set(name, String(value));
    if (name === "id") this.id = String(value);
  }

  getAttribute(name: string): string | null {
    return this.attrs.has(name) ? this.attrs.get(name)! : null;
  }

  hasAttribute(name: string): boolean {
    return this.attrs.has(name);
  }

  removeAttribute(name: string): void {
    this.attrs.delete(name);
  }

  matches(selector: string): boolean {
    return matchesSelector(this, selector);
  }

  closest(selector: string): FakeElement | null {
    let current: FakeElement | null = this;
    while (current) {
      if (matchesSelector(current, selector)) return current;
      current = current.parentNode;
    }
    return null;
  }

  contains(node: unknown): boolean {
    if (!(node instanceof FakeNode)) return false;
    let current: FakeNode | null = node;
    while (current) {
      if (current === this) return true;
      current = current.parentNode;
    }
    return false;
  }

  querySelectorAll(selector: string): FakeElement[] {
    const out: FakeElement[] = [];
    const visit = (node: FakeElement): void => {
      for (const child of node.children) {
        if (matchesSelector(child, selector)) out.push(child);
        visit(child);
      }
    };
    visit(this);
    return out;
  }

  querySelector(selector: string): FakeElement | null {
    return this.querySelectorAll(selector)[0] ?? null;
  }

  focus(_options?: unknown): void {
    const doc = this.ownerDocument;
    if (doc.activeElement === this) return;
    const previous = doc.activeElement;
    doc.activeElement = this;
    previous?.dispatchEvent(new FakeEvent("blur"));
    this.dispatchEvent(new FakeEvent("focus"));
  }

  click(): void {
    this.dispatchEvent(new FakeEvent("click", { bubbles: true, cancelable: true }));
  }

  getBoundingClientRect(): DOMRect {
    const rect = this.rect;
    return {
      left: rect.left,
      top: rect.top,
      width: rect.width,
      height: rect.height,
      right: rect.left + rect.width,
      bottom: rect.top + rect.height,
      x: rect.left,
      y: rect.top,
      toJSON: () => ({}),
    } as DOMRect;
  }

  getClientRects(): DOMRectList {
    return (this.isConnected ? [this.getBoundingClientRect()] : []) as unknown as DOMRectList;
  }
}

class FakeInputElement extends FakeElement {
  constructor(doc: FakeDocument, tag: string) {
    super(doc, tag);
    this.type = "text";
  }
}

class FakeDocument extends FakeTarget {
  defaultView: FakeWindow | null = null;
  documentElement: FakeElement;
  body: FakeElement;
  hidden = false;
  activeElement: FakeElement | null = null;

  constructor() {
    super();
    this.documentElement = new FakeElement(this, "html");
    this.body = new FakeElement(this, "body");
    this.documentElement.appendChild(this.body);
  }

  createElement(tag: string): FakeElement {
    return tag.toLowerCase() === "input" ? new FakeInputElement(this, tag) : new FakeElement(this, tag);
  }

  querySelector(selector: string): FakeElement | null {
    return this.documentElement.querySelector(selector);
  }

  querySelectorAll(selector: string): FakeElement[] {
    return this.documentElement.querySelectorAll(selector);
  }
}

class StubObserver {
  observe(): void {}
  unobserve(): void {}
  disconnect(): void {}
}

class FakeScheduler {
  queued: Array<() => void> = [];

  readPhase(fn: () => void, _job?: unknown) {
    this.queued.push(fn);
    return { queued: true, cancel: () => {} };
  }

  writePhase(fn: () => void, _job?: unknown) {
    this.queued.push(fn);
    return { queued: true, cancel: () => {} };
  }

  cancelOwner(_owner: string): void {}

  phase(): "" | "read" | "write" {
    return "";
  }
}

class FakeWindow extends FakeTarget {
  document: FakeDocument;
  innerHeight = 800;
  Node = FakeNode;
  Element = FakeElement;
  HTMLInputElement = FakeInputElement;
  AbortController = AbortController;
  IntersectionObserver = StubObserver;
  ResizeObserver = StubObserver;
  MutationObserver = StubObserver;
  wsLayoutScheduler: FakeScheduler;

  constructor(doc: FakeDocument) {
    super();
    this.document = doc;
    doc.defaultView = this;
    this.wsLayoutScheduler = new FakeScheduler();
  }

  getComputedStyle(_node: unknown): { visibility: string } {
    return { visibility: "visible" };
  }
}

function dispatchEventOn(host: FakeTarget, event: FakeEvent): boolean {
  event.target = host;
  const elements: FakeElement[] = [];
  let doc: FakeDocument | null = null;
  if (host instanceof FakeElement) {
    doc = host.ownerDocument;
    let current: FakeElement | null = host;
    while (current) {
      elements.push(current);
      current = current.parentNode;
    }
  } else if (host instanceof FakeDocument) {
    doc = host;
  }

  const invoke = (node: FakeTarget, mode: "capture" | "target" | "bubble"): void => {
    const list = node.listeners.get(event.type);
    if (!list) return;
    for (const entry of [...list]) {
      if (event.immediateStopped) return;
      if (mode === "capture" && !entry.capture) continue;
      if (mode === "bubble" && entry.capture) continue;
      event.currentTarget = node;
      entry.fn(event);
    }
  };

  if (host instanceof FakeElement && doc) {
    invoke(doc, "capture");
    if (event.propagationStopped) return !event.defaultPrevented;
    for (let i = elements.length - 1; i >= 1; i--) {
      invoke(elements[i]!, "capture");
      if (event.propagationStopped) return !event.defaultPrevented;
    }
  }
  invoke(host, "target");
  if (event.propagationStopped) return !event.defaultPrevented;
  if (event.bubbles && host instanceof FakeElement) {
    for (let i = 1; i < elements.length; i++) {
      invoke(elements[i]!, "bubble");
      if (event.propagationStopped) return !event.defaultPrevented;
    }
    if (doc) invoke(doc, "bubble");
  }
  return !event.defaultPrevented;
}

function setup() {
  const doc = new FakeDocument();
  const win = new FakeWindow(doc);
  return { doc, win, scheduler: win.wsLayoutScheduler };
}

function addButton(doc: FakeDocument, parent: FakeElement = doc.body): FakeElement {
  const trigger = doc.createElement("button");
  trigger.type = "button";
  parent.appendChild(trigger);
  return trigger;
}

function addInput(doc: FakeDocument, parent: FakeElement = doc.body): FakeElement {
  const input = doc.createElement("input");
  input.type = "text";
  parent.appendChild(input);
  return input;
}

function find(root: FakeElement, selector: string): FakeElement {
  const node = root.querySelector(selector);
  assert.ok(node, `missing ${selector}`);
  return node;
}

function keydown(target: FakeElement, key: string): FakeEvent {
  const event = new FakeEvent("keydown", { bubbles: true, cancelable: true, key });
  target.dispatchEvent(event);
  return event;
}

function inputEvent(target: FakeElement): void {
  target.dispatchEvent(new FakeEvent("input", { bubbles: true }));
}

test("button popup renders searchable two-line cards with title, badges, check and plain trigger text", () => {
  const { doc } = setup();
  const trigger = addButton(doc);
  trigger.value = "pi|openrouter/openai/gpt-6.2";
  const choices: ModelChoice[] = [
    {
      harness: "pi",
      id: "openrouter/openai/gpt-6.2",
      label: "OpenAI: GPT-6.2",
      provider: "openrouter",
      value: "pi|openrouter/openai/gpt-6.2",
      thinking: true,
      available: false,
      isDefault: true,
    },
    {
      harness: "pi",
      id: "openrouter/anthropic/claude-opus-4",
      label: "Anthropic: Claude Opus 4",
      provider: "openrouter",
      thinking: false,
      available: true,
    },
    { harness: "werk", id: "gpt-5" },
  ];
  const picks: Array<{ value: string; choice: ModelChoice }> = [];
  const picker = attach(trigger as unknown as HTMLButtonElement, {
    label: "Model",
    tr,
    choices: () => choices,
    onPick: (value, item) => picks.push({ value, choice: item }),
  });

  const fullTitle =
    "OpenAI: GPT-6.2 · openrouter/openai/gpt-6.2 · openrouter · Thinking · Unavailable · Default";
  assert.equal(trigger.textContent, "OpenAI: GPT-6.2");
  assert.equal(trigger.getAttribute("title"), fullTitle);
  assert.equal(trigger.getAttribute("aria-label"), `Model · ${fullTitle}`);

  trigger.click();
  const pop = find(doc.body, ".ws-model-pop");
  const search = find(pop, ".ws-model-search");
  const list = find(pop, ".ws-model-list");
  assert.equal(list.getAttribute("role"), "listbox");
  const options = list.querySelectorAll('[role="option"]');
  assert.equal(options.length, 3);

  const first = options[0]!;
  assert.equal(first.dataset.modelId, "openrouter/openai/gpt-6.2");
  assert.equal(first.dataset.value, "pi|openrouter/openai/gpt-6.2");
  assert.equal(first.getAttribute("role"), "option");
  assert.equal(first.getAttribute("aria-selected"), "true");
  assert.equal(first.title, fullTitle);
  assert.equal(find(first, ".ws-model-primary").textContent, "OpenAI: GPT-6.2");
  assert.equal(find(first, ".ws-model-secondary").textContent, "openrouter/openai/gpt-6.2 · openrouter");
  assert.deepEqual(first.querySelectorAll(".ws-model-badge").map(node => node.textContent),
    ["Thinking", "Unavailable", "Default"]);
  const check = find(first, ".ws-model-check");
  assert.equal(check.textContent, "✓");
  assert.equal(check.getAttribute("aria-hidden"), "true");

  const third = options[2]!;
  assert.equal(find(third, ".ws-model-primary").textContent, "gpt-5");
  assert.equal(find(third, ".ws-model-secondary").textContent, "werk");
  assert.deepEqual(third.querySelectorAll(".ws-model-badge").map(node => node.textContent), []);
  assert.equal(third.getAttribute("aria-selected"), "false");

  search.value = "anthropic";
  inputEvent(search);
  let filtered = list.querySelectorAll('[role="option"]');
  assert.equal(filtered.length, 1);
  assert.equal(filtered[0]?.dataset.modelId, "openrouter/anthropic/claude-opus-4");
  const primary = find(filtered[0]!, ".ws-model-primary");
  const secondary = find(filtered[0]!, ".ws-model-secondary");
  assert.equal(find(primary, "mark").textContent, "Anthropic");
  assert.equal(find(secondary, "mark").textContent, "anthropic");

  search.value = "openrouter/openai";
  inputEvent(search);
  filtered = list.querySelectorAll('[role="option"]');
  assert.equal(filtered.length, 1);
  assert.equal(filtered[0]?.dataset.modelId, "openrouter/openai/gpt-6.2");
  assert.equal(find(filtered[0]!, ".ws-model-primary").querySelector("mark"), null);
  assert.equal(find(find(filtered[0]!, ".ws-model-secondary"), "mark").textContent, "openrouter/openai");

  filtered[0]!.click();
  assert.equal(picks.length, 1);
  assert.equal(picks[0]?.value, "pi|openrouter/openai/gpt-6.2");
  assert.equal(picks[0]?.choice, choices[0]);
  assert.equal(trigger.value, "pi|openrouter/openai/gpt-6.2");
  assert.equal(trigger.textContent, "OpenAI: GPT-6.2");
  assert.equal(pop.isConnected, false);
  assert.equal(doc.activeElement, trigger);
  picker.dispose();
});

test("popup mark highlighting keeps original emoji offsets in the rendered primary label", () => {
  const { doc } = setup();
  const trigger = addButton(doc);
  const choices: ModelChoice[] = [{ harness: "h", id: "robot/gpt-6", label: "🤖 GPT-6" }];
  const picker = attach(trigger as unknown as HTMLButtonElement, {
    label: "Model",
    tr,
    choices: () => choices,
    onPick: () => {},
  });
  trigger.click();
  const pop = find(doc.body, ".ws-model-pop");
  const search = find(pop, ".ws-model-search");
  search.value = "gpt";
  inputEvent(search);
  const option = find(pop, '[role="option"]');
  const primary = find(option, ".ws-model-primary");
  assert.equal(primary.textContent, "🤖 GPT-6");
  assert.equal(find(primary, "mark").textContent, "GPT");
  picker.dispose();
});

test("Escape is handled on the target while earlier capturing guards use owns() and hero.back()", () => {
  const { doc } = setup();
  const owner = doc.createElement("div");
  doc.body.appendChild(owner);
  const trigger = addButton(doc, owner);
  const choices: ModelChoice[] = [
    { harness: "h", id: "alpha", label: "Alpha" },
    { harness: "h", id: "beta", label: "Beta" },
  ];
  const picker = attach(trigger as unknown as HTMLButtonElement, {
    label: "Model",
    tr,
    choices: () => choices,
    onPick: () => {},
  });

  trigger.click();
  const pop = find(doc.body, ".ws-model-pop");
  const search = find(pop, ".ws-model-search");
  const option = find(pop, '[role="option"]');
  const ownerElement = owner as unknown as HTMLElement;
  assert.equal(owns(ownerElement, search as unknown as EventTarget), true);
  assert.equal(owns(ownerElement, option as unknown as EventTarget), true);
  assert.equal(owns(ownerElement, trigger as unknown as EventTarget), false);
  const otherOwner = doc.createElement("div");
  doc.body.appendChild(otherOwner);
  assert.equal(owns(otherOwner as unknown as HTMLElement, search as unknown as EventTarget), false);
  assert.equal(owns(ownerElement, null), false);

  let guardSawOwned = false;
  let heroClosed = false;
  doc.addEventListener("keydown", event => {
    if (event.key !== "Escape") return;
    guardSawOwned = owns(ownerElement, event.target as EventTarget);
    if (!guardSawOwned) heroClosed = true;
  }, { capture: true });

  const escape = keydown(search, "Escape");
  assert.equal(guardSawOwned, true, "capturing guard deferred through owns()");
  assert.equal(heroClosed, false);
  assert.equal(escape.defaultPrevented, true);
  assert.equal(escape.propagationStopped, true);
  assert.equal(pop.isConnected, false);
  assert.equal(doc.activeElement, trigger);
  assert.equal(owns(ownerElement, search as unknown as EventTarget), false);

  trigger.click();
  const reopened = find(doc.body, ".ws-model-pop");
  const heroBack = (): boolean => {
    if (picker.close(true)) return true;
    heroClosed = true;
    return false;
  };
  assert.equal(heroBack(), true);
  assert.equal(heroClosed, false);
  assert.equal(reopened.isConnected, false);
  assert.equal(heroBack(), false);
  assert.equal(heroClosed, true);
  picker.dispose();
});

test("editable input preserves custom IDs and lets non-active Enter remain native", () => {
  const { doc } = setup();
  const input = addInput(doc);
  input.value = "held/custom-model";
  const choices: ModelChoice[] = [
    { harness: "pi", id: "openai/gpt-5", label: "GPT-5" },
    { harness: "pi", id: "openai/gpt-5-mini", label: "GPT-5 mini" },
  ];
  const picks: Array<{ value: string; choice: ModelChoice }> = [];
  let changes = 0;
  input.addEventListener("change", () => { changes++; });
  const picker = attach(input as unknown as HTMLInputElement, {
    label: "Model",
    tr,
    choices: () => choices,
    onPick: (value, item) => picks.push({ value, choice: item }),
  });

  picker.open();
  const pop = find(doc.body, ".ws-model-pop");
  const list = find(pop, ".ws-model-list");
  assert.equal(pop.querySelector(".ws-model-search"), null, "editable trigger is the search field");
  assert.equal(list.querySelectorAll('[role="option"]').length, 2);

  input.value = "org/private-model";
  inputEvent(input);
  assert.equal(input.value, "org/private-model");
  assert.equal(find(list, ".ws-model-empty").textContent, "No matches");
  const enter = keydown(input, "Enter");
  assert.equal(enter.defaultPrevented, false);
  assert.equal(enter.propagationStopped, false);
  assert.equal(input.value, "org/private-model");
  assert.equal(picks.length, 0);
  assert.equal(changes, 0, "picker does not fabricate change; native commit still owns it");
  assert.equal(pop.isConnected, false);

  picker.open();
  const filteredPop = find(doc.body, ".ws-model-pop");
  const filteredList = find(filteredPop, ".ws-model-list");
  input.value = "gpt";
  inputEvent(input);
  assert.equal(filteredList.querySelectorAll('[role="option"]').length, 2);
  assert.equal(filteredList.querySelector(".is-active"), null, "typing does not auto-highlight a suggestion");
  const nonActiveEnter = keydown(input, "Enter");
  assert.equal(nonActiveEnter.defaultPrevented, false);
  assert.equal(nonActiveEnter.propagationStopped, false);
  assert.equal(input.value, "gpt");
  assert.equal(picks.length, 0);
  assert.equal(filteredPop.isConnected, false);

  picker.open();
  const activePop = find(doc.body, ".ws-model-pop");
  input.value = "gpt";
  inputEvent(input);
  const down = keydown(input, "ArrowDown");
  assert.equal(down.defaultPrevented, true);
  assert.ok(find(activePop, ".is-active"));
  assert.equal(input.value, "gpt");
  const pickEnter = keydown(input, "Enter");
  assert.equal(pickEnter.defaultPrevented, true);
  assert.equal(pickEnter.propagationStopped, true);
  assert.equal(picks.length, 1);
  assert.equal(picks[0]?.value, "openai/gpt-5");
  assert.equal(input.value, "openai/gpt-5");
  assert.equal(doc.activeElement, input);
  assert.equal(activePop.isConnected, false);

  picker.open();
  const escapePop = find(doc.body, ".ws-model-pop");
  input.value = "org/private-model";
  inputEvent(input);
  const escape = keydown(input, "Escape");
  assert.equal(escape.defaultPrevented, true);
  assert.equal(escape.propagationStopped, true);
  assert.equal(input.value, "org/private-model");
  assert.equal(picks.length, 1);
  assert.equal(escapePop.isConnected, false);
  assert.equal(doc.activeElement, input);
  picker.dispose();
});
