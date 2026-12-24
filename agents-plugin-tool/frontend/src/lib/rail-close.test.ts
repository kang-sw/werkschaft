import assert from "node:assert/strict";
import test from "node:test";
import {
  installRailClose,
  isCloseOutcome,
  isClosePreview,
  type CloseOutcome,
  type ClosePreview,
  type RailCloseHooks,
} from "./rail-close.ts";

const node = (id: string, label = "Label " + id, state = "running") => ({ id, label, state });

const preview = (over: Partial<ClosePreview> = {}): ClosePreview => ({
  complete: true,
  token: "plan-token-1",
  target: node("parent", "Parent", "running"),
  affected: [node("kid", "Child", "idle")],
  excluded: [node("old", "Archived child", "archived")],
  ...over,
});

const outcome = (over: Partial<CloseOutcome> = {}): CloseOutcome => ({
  closed: ["kid", "parent"],
  failed: [],
  unattempted: [],
  pre_cascade_failure: false,
  stale: false,
  ...over,
});

const t = (key: string, ...args: (string | number)[]) =>
  args.length ? key + "(" + args.map(String).join(",") + ")" : key;

class FakeElement {
  tagName: string;
  className = "";
  type = "";
  tabIndex = -1;
  hidden = false;
  scrollTop = 0;
  isConnected = true;
  focused = false;
  children: FakeElement[] = [];
  attrs: Record<string, string> = {};
  private listeners: Record<string, (() => void)[]> = {};
  private text = "";

  constructor(tag: string) {
    this.tagName = tag.toUpperCase();
  }

  appendChild(child: FakeElement): FakeElement {
    this.children.push(child);
    return child;
  }

  setAttribute(name: string, value: string): void {
    this.attrs[name] = String(value);
  }

  getAttribute(name: string): string | null {
    return this.attrs[name] ?? null;
  }

  addEventListener(event: string, listener: () => void): void {
    (this.listeners[event] ??= []).push(listener);
  }

  click(): void {
    for (const listener of this.listeners.click ?? []) listener();
  }

  get textContent(): string {
    return this.text + this.children.map(child => child.textContent).join("");
  }

  set textContent(value: string) {
    this.text = String(value);
    this.children = [];
  }

  focus(options?: { preventScroll?: boolean }): void {
    this.focused = true;
    const doc = this.ownerDocument;
    if (doc) doc.activeElement = this;
    this.lastFocusOptions = options;
  }

  ownerDocument: FakeDocument | null = null;
  lastFocusOptions?: { preventScroll?: boolean };
}

class FakeDocument {
  body: FakeElement;
  activeElement: FakeElement | null;
  created: FakeElement[] = [];

  constructor() {
    this.body = new FakeElement("body");
    this.body.ownerDocument = this;
    this.activeElement = this.body;
  }

  createElement(tag: string): FakeElement {
    const el = new FakeElement(tag);
    el.ownerDocument = this;
    this.created.push(el);
    return el;
  }
}

interface FetchCall {
  url: string;
  options: Record<string, unknown>;
  headers: Record<string, string>;
  body: string;
}

type Reply = {
  status?: number;
  json?: unknown;
  jsonThrows?: boolean;
  text?: string;
};

function response(reply: Reply) {
  return {
    status: reply.status ?? 200,
    json: async () => {
      if (reply.jsonThrows) throw new Error("malformed json");
      return reply.json ?? {};
    },
    text: async () => reply.text ?? "",
  };
}

function findAll(root: FakeElement, predicate: (el: FakeElement) => boolean): FakeElement[] {
  const out: FakeElement[] = [];
  const visit = (el: FakeElement) => {
    if (predicate(el)) out.push(el);
    for (const child of el.children) visit(child);
  };
  visit(root);
  return out;
}

const hasClass = (el: FakeElement, cls: string) => el.className.split(/\s+/).includes(cls);
const attr = (el: FakeElement, key: string, value: string) => el.getAttribute(key) === value;
const group = (body: FakeElement, name: string) =>
  findAll(body, el => el.tagName === "SECTION" && attr(el, "data-group", name))[0];
const groupIds = (body: FakeElement, name: string) => {
  const section = group(body, name);
  if (!section) return null;
  return findAll(section, el => el.tagName === "LI").map(li => li.getAttribute("data-rid"));
};
const groupItems = (body: FakeElement, name: string) => {
  const section = group(body, name);
  if (!section) return [];
  return findAll(section, el => el.tagName === "LI").map(li => {
    const chip = findAll(li, el => el.tagName === "SPAN" && hasClass(el, "rail-close-chip"))[0];
    return {
      id: li.getAttribute("data-rid"),
      title: li.getAttribute("title"),
      label: findAll(li, el => el.tagName === "BDI")[0]?.textContent,
      code: findAll(li, el => el.tagName === "CODE")[0]?.textContent ?? null,
      state: chip?.textContent ?? null,
      chipClass: chip?.className ?? null,
      rowClass: li.className,
    };
  });
};
const groupDisclosure = (body: FakeElement, name: string) => {
  const section = group(body, name);
  if (!section) return undefined;
  return findAll(section, el => el.tagName === "BUTTON" && hasClass(el, "rail-close-disc"))[0];
};
const groupList = (body: FakeElement, name: string) => {
  const section = group(body, name);
  if (!section) return undefined;
  return findAll(section, el => el.tagName === "OL" || el.tagName === "UL")[0];
};
const bodyNotes = (body: FakeElement) =>
  findAll(body, el => el.tagName === "P").map(p => p.textContent);

interface ConfirmCall {
  message: string;
  options?: {
    body?: FakeElement;
    opener?: FakeElement | null;
    accept?: string | null;
    cancel?: string;
  };
}

interface WindowLike {
  document: FakeDocument;
  fetch(url: string, options?: Record<string, unknown>): Promise<unknown>;
  wsConfirm?: (message: string, options?: ConfirmCall["options"]) => Promise<boolean> | boolean;
  WsRailClose?: {
    request(id: string, opener: HTMLElement | null, hooks: RailCloseHooks): Promise<void>;
  };
}

function makeEnv(setup?: (url: string, options: Record<string, unknown>) => Reply | Promise<Reply>) {
  const doc = new FakeDocument();
  const calls: FetchCall[] = [];
  const confirmations: ConfirmCall[] = [];
  const toasts: { lines: string[]; ok: boolean }[] = [];
  const confirmAnswers: boolean[] = [];
  let confirmHook: ((message: string, options: ConfirmCall["options"]) => Promise<boolean> | boolean) | null = null;
  const windowLike: WindowLike = {
    document: doc,
    fetch: async (url: string, options: Record<string, unknown> = {}) => {
      const headers = (options.headers ?? {}) as Record<string, string>;
      const call = { url, options, headers, body: String(options.body ?? "") };
      calls.push(call);
      if (!setup) return response({ status: 404, text: "missing" });
      const reply = await setup(url, options);
      return response(reply);
    },
    wsConfirm: async (message: string, options?: ConfirmCall["options"]) => {
      confirmations.push({ message, options });
      if (confirmHook) return await confirmHook(message, options);
      return confirmAnswers.length ? confirmAnswers.shift()! : true;
    },
  };
  const hooksCalls = {
    guards: [] as string[],
    marked: [] as string[][],
    refreshes: 0,
    toasts,
  };
  let guard = true;
  const fallback = new FakeElement("button");
  fallback.isConnected = true;
  const hooks: RailCloseHooks = {
    guard(id) {
      hooksCalls.guards.push(id);
      return guard;
    },
    markClosed(ids) {
      hooksCalls.marked.push([...ids]);
    },
    refresh() {
      hooksCalls.refreshes++;
    },
    t,
    toast(lines, ok) {
      toasts.push({ lines, ok });
    },
    refind() {
      return fallback as unknown as HTMLElement;
    },
  };
  installRailClose(windowLike as unknown as Window);
  return {
    window: windowLike,
    doc,
    calls,
    confirmations,
    toasts,
    hooksCalls,
    hooks,
    fallback,
    setGuard(value: boolean) { guard = value; },
    setConfirm(fn: typeof confirmHook) { confirmHook = fn; },
    answerConfirm(...answers: boolean[]) { confirmAnswers.push(...answers); },
    actions() { return calls.map(c => c.url.split("/").pop()); },
    resetCalls() { calls.length = 0; },
  };
}

const previewReply = (id: string, value: unknown = preview({ target: { id, label: "Parent", state: "running" } })): Reply => ({
  status: 200,
  json: value,
});
const defaultSetup =
  (plan: unknown = preview(), result: unknown = outcome(), closeReply: Reply = { status: 200, text: "{}" }) =>
  (url: string): Reply => {
    if (url.endsWith("/close-preview")) return { status: 200, json: plan };
    if (url.endsWith("/close")) return closeReply;
    if (url.endsWith("/close-outcome")) return { status: 200, json: result };
    return { status: 404, text: "not found" };
  };

test("isClosePreview validates complete unique membership and safe identifiers", () => {
  assert.equal(isClosePreview(preview(), "parent"), true);
  assert.equal(isClosePreview(preview({ affected: [], excluded: [] }), "parent"), true);
  const excludedClosed = preview({ excluded: [node("gone", "Gone", "closed"), node("hand", "Handed", "handed_off")] });
  assert.equal(isClosePreview(excludedClosed, "parent"), true);
  // (6826)=a: unknown nonblank session states are accepted so future/unrecognized states remain visible.
  for (const unknownState of ["bogus", "constructor", "toString", "unknown"]) {
    assert.equal(isClosePreview(preview({ affected: [node("kid", "Kid", unknownState)] }), "parent"), true, unknownState);
    assert.equal(isClosePreview(preview({ excluded: [node("ex", "Ex", unknownState)] }), "parent"), true, unknownState);
    assert.equal(isClosePreview(preview({ target: node("parent", "Parent", unknownState) }), "parent"), true, unknownState);
  }

  for (const bad of [
    null,
    [],
    "preview",
    preview({ complete: false }),
    preview({ token: "" }),
    preview({ token: "has space" }),
    preview({ token: "a,b" }),
    preview({ target: { ...node("parent"), id: "other" } }),
    preview({ affected: [node("parent", "Duplicate target")] }),
    preview({ affected: [node("kid"), node("kid", "Again")] }),
    preview({ excluded: [node("kid", "Duplicate cross group")] }),
    preview({ excluded: [node("e", "E"), node("e", "E2")] }),
    preview({ excluded: [node(" padded", "Padded")] }),
    preview({ excluded: [node(".", "Dot")] }),
    preview({ excluded: [node("..", "Dotdot")] }),
    preview({ excluded: [node("id", "")] }),
    preview({ excluded: [node("id", "   ")] }),
    preview({ affected: [node("kid", "Kid", "")] }),
    preview({ affected: [node("kid", "Kid", "   ")] }),
    preview({ target: node("parent", "Parent", "") }),
    preview({ target: node("parent", "Parent", "closed") }),
    preview({ target: node("parent", "Parent", "handed_off") }),
    preview({ affected: [node("kid", "Kid", "closed")] }),
    preview({ affected: [node("kid", "Kid", "handed_off")] }),
    preview({ affected: [node("kid", "Kid", " closed ")] }),
    { ...preview(), affected: "not-array" },
    { ...preview(), token: 7 },
  ]) {
    assert.equal(isClosePreview(bad, "parent"), false, JSON.stringify(bad));
  }
});

test("isCloseOutcome validates exact partition, stale and pre-cascade invariants", () => {
  const plan = preview();
  assert.equal(isCloseOutcome(outcome(), plan), true);
  assert.equal(isCloseOutcome(outcome({
    closed: ["kid"], failed: ["parent"], unattempted: [], pre_cascade_failure: false,
  }), plan), true);
  assert.equal(isCloseOutcome(outcome({
    closed: [], failed: [], unattempted: ["kid", "parent"], stale: true,
  }), plan), true);
  assert.equal(isCloseOutcome(outcome({
    closed: [], failed: ["kid"], unattempted: ["parent"], pre_cascade_failure: true,
  }), plan), true);

  for (const bad of [
    null,
    [],
    outcome({ stale: "false" as unknown as boolean }),
    outcome({ closed: [], failed: [], unattempted: ["kid"] }),
    outcome({ closed: ["parent", "parent"], failed: [], unattempted: ["kid"] }),
    outcome({ closed: ["parent"], failed: ["parent"], unattempted: ["kid"] }),
    outcome({ closed: ["kid", "parent"], failed: ["extra"] }),
    outcome({ closed: ["kid", "parent"], failed: [], unattempted: ["kid"] }),
    outcome({ closed: ["old", "kid", "parent"] }),
    outcome({ closed: [], failed: [], unattempted: ["kid", "parent"], stale: true, pre_cascade_failure: true }),
    outcome({ closed: ["kid"], failed: [], unattempted: ["parent"], stale: true }),
    outcome({ closed: [], failed: ["kid"], unattempted: ["parent"], stale: true }),
    outcome({ closed: [], failed: [], unattempted: ["kid"], pre_cascade_failure: true }),
    outcome({ closed: [], failed: [], unattempted: ["parent"], pre_cascade_failure: true }),
    outcome({ closed: "parent" as unknown as string[] }),
  ]) {
    assert.equal(isCloseOutcome(bad, plan), false, JSON.stringify(bad));
  }
  // Malformed membership is rejected even when the shape otherwise looks stale.
  assert.equal(isCloseOutcome(outcome({
    stale: true, closed: [], failed: [], unattempted: ["parent"],
  }), plan), false);
});

test("installRailClose is idempotent and keeps an existing bridge", () => {
  const win = {} as { WsRailClose?: unknown };
  const existing = { request: async () => {} };
  win.WsRailClose = existing;
  installRailClose(win as unknown as Window);
  assert.equal(win.WsRailClose, existing);

  const env = makeEnv();
  const bridge = env.window.WsRailClose;
  installRailClose(env.window as unknown as Window);
  assert.equal(env.window.WsRailClose, bridge);
});

test("idle leaf still requires the confirmation modal; cancel writes nothing and restores focus", async () => {
  const plan = preview({ affected: [], excluded: [], target: node("leaf", "Idle leaf", "idle") });
  const h = makeEnv(defaultSetup(plan));
  const opener = new FakeElement("button");
  opener.ownerDocument = h.doc;
  h.doc.activeElement = opener;
  h.answerConfirm(false);
  await h.window.WsRailClose!.request("leaf", opener as unknown as HTMLElement, h.hooks);

  assert.deepEqual(h.actions(), ["close-preview"]);
  assert.equal(h.confirmations.length, 1);
  assert.equal(h.confirmations[0]!.message, "js.rail.close.title");
  assert.equal(h.confirmations[0]!.options?.accept, "js.rail.close.accept");
  assert.equal(h.confirmations[0]!.options?.cancel, "js.confirm.cancel");
  assert.equal(h.confirmations[0]!.options?.opener, opener);
  const body = h.confirmations[0]!.options!.body!;
  assert.equal(body.className, "rail-close");
  assert.equal(body.getAttribute("data-mode"), "preview");
  assert.equal(body.getAttribute("role"), "region");
  const notice = findAll(body, el => el.tagName === "P")[0]!;
  assert.equal(notice.className, "rail-close-notice");
  assert.equal(notice.textContent, "js.rail.close.effects");
  assert.deepEqual(groupItems(body, "target"), [
    {
      id: "leaf",
      title: "leaf",
      label: "Idle leaf",
      code: null,
      state: "js.rail.close.state.idle",
      chipClass: "rail-close-chip is-quiet",
      rowClass: "rail-close-row is-quiet",
    },
  ]);
  assert.deepEqual(groupIds(body, "target"), ["leaf"]);
  assert.equal(group(body, "affected"), undefined);
  assert.equal(group(body, "excluded"), undefined);
  assert.equal(h.calls[0]!.url, "/agents/leaf/close-preview");
  assert.equal(h.calls[0]!.options.method, "POST");
  assert.equal(h.calls[0]!.body, "{}");
  assert.equal("X-WS-Close-Plan" in h.calls[0]!.headers, false);
  assert.equal(h.hooksCalls.refreshes, 0);
  assert.equal(h.hooksCalls.marked.length, 0);
  assert.deepEqual(h.toasts, []);
});

test("preview renders target, deepest affected and excluded groups, then close requests use the plan token", async () => {
  const plan = preview({
    affected: [node("deep", "Deep", "compacting"), node("kid", "Kid", "holding")],
    excluded: [node("closedKid", "Closed kid", "closed"), node("archKid", "Archived kid", "archived")],
  });
  const h = makeEnv(defaultSetup(plan, outcome({ closed: ["deep", "kid", "parent"] })));
  const opener = new FakeElement("button");
  opener.ownerDocument = h.doc;
  await h.window.WsRailClose!.request("parent", opener as unknown as HTMLElement, h.hooks);

  assert.deepEqual(h.actions(), ["close-preview", "close", "close-outcome"]);
  assert.equal(h.calls[0]!.url, "/agents/parent/close-preview");
  assert.equal(h.calls[1]!.url, "/agents/parent/close");
  assert.equal(h.calls[2]!.url, "/agents/parent/close-outcome");
  for (const call of h.calls) {
    assert.equal(call.options.method, "POST");
    assert.equal(call.options.credentials, "same-origin");
    assert.equal(call.options.cache, "no-store");
    assert.equal(call.body, "{}");
    assert.equal(call.options.headers && (call.options.headers as Record<string, string>)["Content-Type"], "application/json");
  }
  assert.equal("X-WS-Close-Plan" in h.calls[0]!.headers, false);
  assert.equal(h.calls[1]!.headers["X-WS-Close-Plan"], "plan-token-1");
  assert.equal(h.calls[2]!.headers["X-WS-Close-Plan"], "plan-token-1");

  const body = h.confirmations[0]!.options!.body!;
  assert.ok(group(body, "target"));
  assert.deepEqual(groupItems(body, "target").map(x => [x.id, x.title, x.code, x.state]), [
    ["parent", "parent", null, "js.rail.close.state.running"],
  ]);
  assert.deepEqual(groupItems(body, "affected").map(x => [x.id, x.label, x.code, x.state]), [
    ["deep", "Deep", null, "js.rail.close.state.compacting"],
    ["kid", "Kid", null, "js.rail.close.state.holding"],
  ]);
  assert.equal(groupDisclosure(body, "affected"), undefined);
  assert.deepEqual(groupItems(body, "excluded"), []);
  const exDisc = groupDisclosure(body, "excluded")!;
  assert.ok(exDisc);
  assert.equal(exDisc.getAttribute("aria-expanded"), "false");
  assert.match(exDisc.textContent, /js\.rail\.close\.excluded_summary\.other\(2\)/);
  exDisc.click();
  assert.equal(exDisc.getAttribute("aria-expanded"), "true");
  assert.deepEqual(groupItems(body, "excluded").map(x => [x.id, x.label, x.code, x.state]), [
    ["closedKid", "Closed kid", "closedKid", "js.rail.close.state.closed"],
    ["archKid", "Archived kid", "archKid", "js.rail.close.state.archived"],
  ]);
  assert.match(bodyNotes(body).join("\n"), /js\.rail\.close\.effects/);

  assert.deepEqual(h.hooksCalls.guards, ["parent", "parent"]);
  assert.deepEqual(h.hooksCalls.marked, [["deep", "kid", "parent"]]);
  assert.equal(h.hooksCalls.refreshes, 1);
  assert.equal(h.confirmations.length, 1);
  assert.equal(h.toasts.length, 1);
  assert.equal(h.toasts[0]!.ok, true);
  assert.match(h.toasts[0]!.lines[0]!, /js\.rail\.close\.success\(Parent \(parent\)\)/);
});

test("guard is checked at start and immediately before close; refusal never writes or refreshes", async () => {
  const startDenied = makeEnv(defaultSetup());
  startDenied.setGuard(false);
  await startDenied.window.WsRailClose!.request("parent", null, startDenied.hooks);
  assert.equal(startDenied.calls.length, 0);
  assert.equal(startDenied.confirmations.length, 0);
  assert.deepEqual(startDenied.hooksCalls.guards, ["parent"]);

  for (const denyAfter of ["preview", "confirm"] as const) {
    const h = makeEnv(defaultSetup());
    h.setConfirm(async () => {
      if (denyAfter === "confirm") h.setGuard(false);
      return true;
    });
    if (denyAfter === "preview") {
      const originalFetch = h.window.fetch;
      h.window.fetch = async (url: string, options: Record<string, unknown> = {}) => {
        const reply = await originalFetch(url, options);
        if (url.endsWith("/close-preview")) h.setGuard(false);
        return reply;
      };
    }
    await h.window.WsRailClose!.request("parent", null, h.hooks);
    assert.deepEqual(h.actions(), ["close-preview"], denyAfter);
    assert.equal(h.hooksCalls.guards.length, 2);
    assert.equal(h.hooksCalls.refreshes, 0);
    assert.equal(h.hooksCalls.marked.length, 0);
  }
});

test("the bridge ignores a concurrent duplicate request and accepts one after completion", async () => {
  let release!: () => void;
  const gate = new Promise<void>(resolve => { release = resolve; });
  let previews = 0;
  const h = makeEnv(async url => {
    if (url.endsWith("/close-preview")) {
      previews++;
      await gate;
      return previewReply("parent");
    }
    if (url.endsWith("/close")) return { status: 200, text: "{}" };
    return { status: 200, json: outcome() };
  });
  h.setConfirm(() => false);
  const first = h.window.WsRailClose!.request("parent", null, h.hooks);
  const duplicate = h.window.WsRailClose!.request("parent", null, h.hooks);
  release();
  await Promise.all([first, duplicate]);
  assert.equal(previews, 1);
  assert.equal(h.confirmations.length, 1);

  await h.window.WsRailClose!.request("parent", null, h.hooks);
  assert.equal(previews, 2);
  assert.equal(h.confirmations.length, 2);
});

test("unavailable preview (HTTP errors, malformed duplicate membership, invalid JSON, missing wsConfirm) leaves the action unsubmitted", async () => {
  const cases: Reply[] = [
    { status: 404, text: "no preview" },
    { status: 200, json: { ...preview(), complete: false } },
    { status: 200, json: preview({ affected: [node("kid"), node("kid", "duplicate")] }) },
    { status: 200, json: preview({ excluded: [node("parent", "duplicate target")] }) },
    { status: 200, json: preview({ token: "" }) },
    { status: 200, jsonThrows: true },
  ];
  for (const reply of cases) {
    const h = makeEnv(() => reply);
    await h.window.WsRailClose!.request("parent", null, h.hooks);
    assert.deepEqual(h.actions(), ["close-preview"]);
    assert.equal(h.confirmations.length, 0);
    assert.equal(h.hooksCalls.refreshes, 0);
    assert.equal(h.toasts.length, 1);
    assert.equal(h.toasts[0]!.ok, false);
    assert.equal(h.toasts[0]!.lines[0], "js.rail.close.unavailable");
  }

  const h = makeEnv(defaultSetup());
  (h.window as unknown as { wsConfirm: undefined }).wsConfirm = undefined;
  await h.window.WsRailClose!.request("parent", null, h.hooks);
  assert.deepEqual(h.actions(), ["close-preview"]);
  assert.equal(h.toasts[0]!.lines[0], "js.rail.close.unavailable");
});

test("validated stale outcome reports nothing closed, while unvalidated stale and 409 without outcome are unknown", async () => {
  const stale: CloseOutcome = {
    closed: [], failed: [], unattempted: ["kid", "parent"], pre_cascade_failure: false, stale: true,
  };
  const h = makeEnv(defaultSetup(preview(), stale, { status: 409, text: "plan stale" }));
  await h.window.WsRailClose!.request("parent", null, h.hooks);
  assert.deepEqual(h.actions(), ["close-preview", "close", "close-outcome"]);
  assert.equal(h.hooksCalls.marked.length, 0);
  assert.equal(h.hooksCalls.refreshes, 1);
  assert.equal(h.confirmations.length, 1);
  assert.equal(h.toasts.length, 1);
  assert.equal(h.toasts[0]!.ok, false);
  assert.equal(h.toasts[0]!.lines[0], "js.rail.close.stale");

  const conflict = makeEnv(url => {
    if (url.endsWith("/close-preview")) return previewReply("parent");
    return { status: 409, text: "conflict" };
  });
  await conflict.window.WsRailClose!.request("parent", null, conflict.hooks);
  assert.equal(conflict.toasts[0]!.lines[0], "js.rail.close.unknown");
  assert.equal(conflict.hooksCalls.marked.length, 0);
  assert.equal(conflict.hooksCalls.refreshes, 1);
  assert.equal(conflict.calls.filter(c => c.url.endsWith("/close")).length, 1);

  const malformedStale = makeEnv(defaultSetup(preview(), {
    ...stale, unattempted: ["parent"],
  }, { status: 200, text: "{}" }));
  await malformedStale.window.WsRailClose!.request("parent", null, malformedStale.hooks);
  assert.equal(malformedStale.toasts[0]!.lines[0], "js.rail.close.unknown");
  assert.notEqual(malformedStale.toasts[0]!.lines[0], "js.rail.close.stale");

  const duplicateOutcome = makeEnv(defaultSetup(preview(), {
    ...outcome(), closed: ["kid", "parent"], failed: ["kid"], unattempted: [],
  }));
  await duplicateOutcome.window.WsRailClose!.request("parent", null, duplicateOutcome.hooks);
  assert.equal(duplicateOutcome.toasts[0]!.lines[0], "js.rail.close.unknown");
  assert.equal(duplicateOutcome.hooksCalls.marked.length, 0);
});

test("HTTP 200 partial outcome reports closed, failed and unattempted nodes in a dismiss-only report", async () => {
  const plan = preview({
    target: node("parent", "Parent", "running"),
    affected: [node("mid", "Middle", "holding"), node("leaf", "Leaf", "running")],
  });
  const partial: CloseOutcome = {
    closed: ["leaf"],
    failed: ["mid"],
    unattempted: ["parent"],
    pre_cascade_failure: false,
    stale: false,
  };
  const h = makeEnv(defaultSetup(plan, partial, { status: 200, text: "{}" }));
  h.answerConfirm(true, true);
  const opener = new FakeElement("button");
  opener.ownerDocument = h.doc;
  await h.window.WsRailClose!.request("parent", opener as unknown as HTMLElement, h.hooks);

  assert.equal(h.confirmations.length, 2);
  const result = h.confirmations[1]!;
  assert.equal(result.message, "js.rail.close.result");
  assert.equal(result.options?.accept, null);
  assert.equal(result.options?.cancel, "js.alert.dismiss");
  assert.equal(result.options?.body instanceof FakeElement, true);
  assert.equal(result.options?.opener, opener);
  const body = result.options!.body!;
  assert.deepEqual(groupIds(body, "failed"), ["mid"]);
  assert.deepEqual(groupIds(body, "unattempted"), ["parent"]);
  assert.deepEqual(groupIds(body, "closed"), ["leaf"]);
  assert.equal(group(body, "target"), undefined);
  assert.equal(groupIds(body, "affected"), null);
  assert.equal(groupIds(body, "excluded"), null);
  assert.deepEqual(groupItems(body, "failed").map(x => x.label), ["Middle"]);
  assert.equal(groupItems(body, "failed")[0]!.state, null);
  assert.deepEqual(hooksToToast(h), []);

  assert.deepEqual(h.hooksCalls.marked, [["leaf"]]);
  assert.equal(h.hooksCalls.refreshes, 1);
});

function hooksToToast(h: { toasts: { lines: string[]; ok: boolean }[] }) {
  return h.toasts;
}

test("pre-cascade failure and error body are reported exactly and still reconcile", async () => {
  const plan = preview({ target: node("parent", "Parent", "parked"), affected: [node("kid", "Kid", "idle")] });
  const pre: CloseOutcome = {
    closed: [],
    failed: [],
    unattempted: ["kid", "parent"],
    pre_cascade_failure: true,
    stale: false,
  };
  const h = makeEnv(defaultSetup(plan, pre, { status: 500, text: "exec job did not stop" }));
  h.answerConfirm(true, true);
  await h.window.WsRailClose!.request("parent", null, h.hooks);

  assert.equal(h.confirmations.length, 2);
  const body = h.confirmations[1]!.options!.body!;
  assert.deepEqual(groupIds(body, "unattempted"), ["kid", "parent"]);
  assert.equal(group(body, "failed"), undefined);
  assert.equal(group(body, "closed"), undefined);
  assert.match(bodyNotes(body).join("\n"), /js\.rail\.close\.pre_cascade/);
  assert.match(bodyNotes(body).join("\n"), /exec job did not stop/);
  assert.equal(h.hooksCalls.marked.length, 0);
  assert.equal(h.hooksCalls.refreshes, 1);
  assert.equal(h.toasts.length, 0);
});

test("unreachable outcome is unknown: no guessed failures, no second close, refresh still runs", async () => {
  const h = makeEnv(url => {
    if (url.endsWith("/close-preview")) return previewReply("parent");
    if (url.endsWith("/close")) return { status: 500, text: "connection dropped" };
    throw new Error("outcome fetch failed");
  });
  await h.window.WsRailClose!.request("parent", null, h.hooks);
  assert.equal(h.calls.filter(c => c.url.endsWith("/close")).length, 1);
  assert.equal(h.calls.filter(c => c.url.endsWith("/close-outcome")).length, 1);
  assert.equal(h.hooksCalls.marked.length, 0);
  assert.equal(h.hooksCalls.refreshes, 1);
  assert.equal(h.toasts.length, 1);
  assert.equal(h.toasts[0]!.lines[0], "js.rail.close.unknown");
  assert.equal(h.toasts[0]!.ok, false);
  assert.equal(h.confirmations.length, 1);
});

test("refresh failures surface as warnings on success and partial reports without hiding closed IDs", async () => {
  const success = makeEnv(defaultSetup(preview(), outcome({
    closed: ["kid", "parent"], failed: [], unattempted: [],
  })));
  let successRefreshes = 0;
  success.hooks.refresh = () => { successRefreshes++; throw new Error("stream down"); };
  await success.window.WsRailClose!.request("parent", null, success.hooks);
  assert.equal(successRefreshes, 1);
  assert.deepEqual(success.hooksCalls.marked, [["kid", "parent"]]);
  assert.equal(success.toasts.length, 1);
  assert.equal(success.toasts[0]!.ok, false);
  assert.deepEqual(success.toasts[0]!.lines, [
    "js.rail.close.success(Parent (parent))",
    "js.rail.close.refresh",
  ]);

  const partial = makeEnv(defaultSetup(preview(), outcome({
    closed: ["kid"], failed: ["parent"], unattempted: [],
  })));
  let partialRefreshes = 0;
  partial.hooks.refresh = async () => { partialRefreshes++; throw new Error("stream down"); };
  partial.answerConfirm(true, true);
  await partial.window.WsRailClose!.request("parent", null, partial.hooks);
  const body = partial.confirmations[1]!.options!.body!;
  assert.match(bodyNotes(body).join("\n"), /js\.rail\.close\.refresh/);
  assert.deepEqual(groupIds(body, "failed"), ["parent"]);
  assert.deepEqual(groupIds(body, "closed"), ["kid"]);
  assert.equal(partialRefreshes, 1);
});

test("markClosed failures still refresh and warning keeps success attribution truthful", async () => {
  const h = makeEnv(defaultSetup(preview(), outcome({
    closed: ["kid", "parent"], failed: [], unattempted: [],
  })));
  h.hooks.markClosed = () => { throw new Error("closed set failed"); };
  await h.window.WsRailClose!.request("parent", null, h.hooks);
  assert.equal(h.hooksCalls.refreshes, 1);
  assert.equal(h.toasts.length, 1);
  assert.equal(h.toasts[0]!.ok, false);
  assert.deepEqual(h.toasts[0]!.lines, [
    "js.rail.close.success(Parent (parent))",
    "js.rail.close.refresh",
  ]);
});

test("focus returns to a connected opener or the refound keyed control after a rail swap", async () => {
  const h = makeEnv(defaultSetup());
  const opener = new FakeElement("button");
  opener.ownerDocument = h.doc;
  h.setConfirm(async () => {
    h.doc.activeElement = h.doc.body;
    return false;
  });
  await h.window.WsRailClose!.request("parent", opener as unknown as HTMLElement, h.hooks);
  assert.equal(opener.focused, true);
  assert.deepEqual(opener.lastFocusOptions, { preventScroll: true });

  const swapped = makeEnv(defaultSetup());
  const old = new FakeElement("button");
  old.ownerDocument = swapped.doc;
  old.isConnected = false;
  swapped.setConfirm(async () => {
    swapped.doc.activeElement = swapped.doc.body;
    return false;
  });
  await swapped.window.WsRailClose!.request("parent", old as unknown as HTMLElement, swapped.hooks);
  assert.equal(old.focused, false);
  assert.equal(swapped.fallback.focused, true);
  assert.deepEqual(swapped.fallback.lastFocusOptions, { preventScroll: true });

  const other = makeEnv(defaultSetup());
  const active = new FakeElement("input");
  active.ownerDocument = other.doc;
  other.doc.activeElement = active;
  other.setConfirm(() => true);
  await other.window.WsRailClose!.request("parent", null, other.hooks);
  assert.equal(active.focused, false);
  assert.equal(other.fallback.focused, false);
});

test("mixed active and inactive descendants fold inactive rows and expand in exact backend deepest-first order", async () => {
  const plan = preview({
    target: node("lead", "Lead", "idle"),
    affected: [
      node("d1", "Idle deep", "idle"),
      node("d2", "Running worker", "running"),
      node("d3", "Parked worker", "parked"),
      node("d4", "Perm worker", "permission"),
      node("d5", "Archived child", "archived"),
      node("d6", "Compacting worker", "compacting"),
      node("d7", "Holding worker", "holding"),
      node("d8", "Idle shallow", "idle"),
    ],
    excluded: [],
  });
  const h = makeEnv(defaultSetup(plan));
  h.answerConfirm(false);
  await h.window.WsRailClose!.request("lead", null, h.hooks);

  const body = h.confirmations[0]!.options!.body!;
  const sec = group(body, "affected")!;
  assert.equal(findAll(sec, el => el.tagName === "H3")[0]?.textContent, "js.rail.close.affected");
  const list = groupList(body, "affected")!;
  assert.equal(list.hidden, false);
  assert.equal(hasClass(list, "is-expanded"), false);
  assert.deepEqual(
    groupItems(body, "affected").map(x => [x.id, x.title, x.code, x.state, x.chipClass, x.rowClass]),
    [
      ["d2", "d2", null, "js.rail.close.state.running", "rail-close-chip is-running", "rail-close-row"],
      ["d4", "d4", null, "js.rail.close.state.permission", "rail-close-chip is-permission", "rail-close-row"],
      ["d6", "d6", null, "js.rail.close.state.compacting", "rail-close-chip is-compacting", "rail-close-row"],
      ["d7", "d7", null, "js.rail.close.state.holding", "rail-close-chip is-holding", "rail-close-row"],
    ],
  );

  const disc = groupDisclosure(body, "affected")!;
  assert.ok(disc);
  assert.equal(disc.type, "button");
  assert.equal(disc.getAttribute("aria-expanded"), "false");
  assert.equal(
    disc.textContent,
    "js.rail.close.inactive_summary.other(4,js.rail.close.count.idle(2) · js.rail.close.count.parked(1) · js.rail.close.count.archived(1))js.rail.close.expand",
  );

  // Expanding replaces active-only with the complete deepest-first order and exposes inline IDs.
  disc.click();
  assert.equal(disc.getAttribute("aria-expanded"), "true");
  assert.equal(hasClass(list, "is-expanded"), true);
  assert.match(disc.textContent, /js\.rail\.close\.collapse$/);
  assert.deepEqual(
    groupItems(body, "affected").map(x => [x.id, x.code, x.title]),
    [
      ["d1", "d1", "d1"],
      ["d2", "d2", "d2"],
      ["d3", "d3", "d3"],
      ["d4", "d4", "d4"],
      ["d5", "d5", "d5"],
      ["d6", "d6", "d6"],
      ["d7", "d7", "d7"],
      ["d8", "d8", "d8"],
    ],
  );

  // Collapsing restores active-only, hides inline IDs, and resets scrollTop.
  body.scrollTop = 240;
  disc.click();
  assert.equal(disc.getAttribute("aria-expanded"), "false");
  assert.equal(hasClass(list, "is-expanded"), false);
  assert.equal(body.scrollTop, 0);
  assert.deepEqual(groupItems(body, "affected").map(x => [x.id, x.code]), [
    ["d2", null],
    ["d4", null],
    ["d6", null],
    ["d7", null],
  ]);
});

test("all-inactive descendants omit the heading and use affected_summary until expanded", async () => {
  const plan = preview({
    target: node("lead", "Quiet lead", "idle"),
    affected: [node("k1", "Idle one", "idle")],
    excluded: [],
  });
  const h = makeEnv(defaultSetup(plan));
  h.answerConfirm(false);
  await h.window.WsRailClose!.request("lead", null, h.hooks);

  const body = h.confirmations[0]!.options!.body!;
  const sec = group(body, "affected")!;
  assert.equal(findAll(sec, el => el.tagName === "H3").length, 0);
  const list = groupList(body, "affected")!;
  assert.equal(list.hidden, true);
  assert.equal(list.getAttribute("aria-label"), "js.rail.close.affected");
  assert.deepEqual(groupItems(body, "affected"), []);

  const disc = groupDisclosure(body, "affected")!;
  assert.equal(disc.getAttribute("aria-expanded"), "false");
  assert.equal(
    disc.textContent,
    "js.rail.close.affected_summary.one(1,js.rail.close.count.idle(1))js.rail.close.expand",
  );

  disc.click();
  assert.equal(list.hidden, false);
  assert.equal(disc.getAttribute("aria-expanded"), "true");
  assert.deepEqual(groupItems(body, "affected").map(x => [x.id, x.code, x.state, x.rowClass]), [
    ["k1", "k1", "js.rail.close.state.idle", "rail-close-row is-quiet"],
  ]);

  disc.click();
  assert.equal(list.hidden, true);
  assert.deepEqual(groupItems(body, "affected"), []);
});

test("zero inactive descendants omits the disclosure row and keeps active IDs tooltip-only", async () => {
  const plan = preview({
    target: node("lead", "Active lead", "running"),
    affected: [node("w1", "Worker 1", "running"), node("w2", "Worker 2", "permission")],
    excluded: [],
  });
  const h = makeEnv(defaultSetup(plan));
  h.answerConfirm(false);
  await h.window.WsRailClose!.request("lead", null, h.hooks);

  const body = h.confirmations[0]!.options!.body!;
  assert.equal(groupDisclosure(body, "affected"), undefined);
  assert.deepEqual(groupItems(body, "affected").map(x => [x.id, x.title, x.code]), [
    ["w1", "w1", null],
    ["w2", "w2", null],
  ]);
});

test("unknown states stay visible in neutral chips on affected/target and stay folded on excluded", async () => {
  const plan = preview({
    target: node("lead", "Lead", "unknown"),
    affected: [
      node("i1", "Idle kid", "idle"),
      node("u1", "Mystery kid", "unknown"),
      node("u2", "Proto kid", "constructor"),
      node("u3", "ToString kid", "toString"),
    ],
    excluded: [
      node("ex1", "Excluded unknown", "bogus"),
    ],
  });
  const h = makeEnv(defaultSetup(plan));
  h.answerConfirm(false);
  await h.window.WsRailClose!.request("lead", null, h.hooks);

  const body = h.confirmations[0]!.options!.body!;
  assert.deepEqual(groupItems(body, "target").map(x => [x.state, x.chipClass, x.rowClass]), [
    ["unknown", "rail-close-chip", "rail-close-row"],
  ]);
  // Unknown states are active/visible immediately with raw text in a neutral chip.
  assert.deepEqual(groupItems(body, "affected").map(x => [x.id, x.state, x.chipClass, x.rowClass]), [
    ["u1", "unknown", "rail-close-chip", "rail-close-row"],
    ["u2", "constructor", "rail-close-chip", "rail-close-row"],
    ["u3", "toString", "rail-close-chip", "rail-close-row"],
  ]);
  const affDisc = groupDisclosure(body, "affected")!;
  assert.equal(
    affDisc.textContent,
    "js.rail.close.inactive_summary.one(1,js.rail.close.count.idle(1))js.rail.close.expand",
  );
  // Excluded session with unknown state stays folded inside the excluded disclosure row.
  const exList = groupList(body, "excluded")!;
  assert.equal(exList.hidden, true);
  assert.equal(exList.getAttribute("aria-label"), "js.rail.close.excluded");
  assert.deepEqual(groupItems(body, "excluded"), []);
  const exDisc = groupDisclosure(body, "excluded")!;
  assert.equal(exDisc.textContent, "js.rail.close.excluded_summary.one(1)js.rail.close.expand");

  exDisc.click();
  assert.equal(exList.hidden, false);
  assert.deepEqual(groupItems(body, "excluded").map(x => [x.id, x.code, x.state, x.chipClass]), [
    ["ex1", "ex1", "bogus", "rail-close-chip"],
  ]);
});

test("outcome report preserves data-mode=outcome, .rdnote.bad notes, inline IDs, and no state chips", async () => {
  const plan = preview({ target: node("parent", "Parent", "running"), affected: [node("kid", "Kid", "idle")] });
  const pre: CloseOutcome = {
    closed: [], failed: ["kid"], unattempted: ["parent"], pre_cascade_failure: true, stale: false,
  };
  const h = makeEnv(defaultSetup(plan, pre, { status: 500, text: "boom" }));
  h.answerConfirm(true, true);
  await h.window.WsRailClose!.request("parent", null, h.hooks);

  const previewBody = h.confirmations[0]!.options!.body!;
  assert.equal(previewBody.getAttribute("data-mode"), "preview");
  assert.equal(findAll(previewBody, el => hasClass(el, "rdnote")).length, 0);

  const outcomeBody = h.confirmations[1]!.options!.body!;
  assert.equal(outcomeBody.getAttribute("data-mode"), "outcome");
  const badNotes = findAll(outcomeBody, el => el.tagName === "P" && el.className === "rdnote bad");
  assert.deepEqual(badNotes.map(p => p.textContent), ["js.rail.close.pre_cascade", "boom"]);
  assert.deepEqual(groupItems(outcomeBody, "failed").map(x => [x.id, x.label, x.code, x.state]), [
    ["kid", "Kid", "kid", null],
  ]);
});
