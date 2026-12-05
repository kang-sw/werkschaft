import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

import {
  MAX_ALARM_CONDITION_RUNES,
  mountUserAlarms,
  parseAlarmArgs,
  parseAlarmCommand,
  type AlarmRecord,
} from "./alarm-command.ts";

class FakeElement {
  readonly tagName: string;
  readonly ownerDocument: FakeDocument;
  id = "";
  className = "";
  type = "";
  hidden = false;
  disabled = false;
  tabIndex = 0;
  parentNode: FakeElement | null = null;
  readonly childNodes: FakeElement[] = [];
  readonly attributes = new Map<string, string>();
  readonly listeners = new Map<string, Array<(ev: FakeEvent) => void>>();
  private _text = "";

  constructor(tagName: string, doc: FakeDocument) {
    this.tagName = tagName.toLowerCase();
    this.ownerDocument = doc;
  }

  get firstChild(): FakeElement | null {
    return this.childNodes[0] ?? null;
  }

  get nextSibling(): FakeElement | null {
    if (!this.parentNode) return null;
    const idx = this.parentNode.childNodes.indexOf(this);
    if (idx < 0 || idx + 1 >= this.parentNode.childNodes.length) return null;
    return this.parentNode.childNodes[idx + 1] ?? null;
  }

  get textContent(): string {
    if (this.childNodes.length === 0) return this._text;
    return this.childNodes.map((c) => c.textContent).join("");
  }

  set textContent(value: string) {
    this._text = String(value);
    for (const c of this.childNodes) {
      c.parentNode = null;
    }
    this.childNodes.length = 0;
  }

  setAttribute(name: string, value: string): void {
    const str = String(value);
    this.attributes.set(name, str);
    if (name === "id") this.id = str;
    if (name === "class") this.className = str;
    if (name === "hidden") this.hidden = true;
  }

  getAttribute(name: string): string | null {
    if (name === "id" && this.id) return this.id;
    if (name === "class" && this.className) return this.className;
    return this.attributes.get(name) ?? null;
  }

  hasAttribute(name: string): boolean {
    if (name === "hidden") return this.hidden;
    return this.attributes.has(name);
  }

  removeAttribute(name: string): void {
    this.attributes.delete(name);
    if (name === "hidden") this.hidden = false;
  }

  appendChild(child: FakeElement): FakeElement {
    if (child.parentNode) child.remove();
    child.parentNode = this;
    this.childNodes.push(child);
    return child;
  }

  insertBefore(child: FakeElement, ref: FakeElement | null): FakeElement {
    if (!ref) return this.appendChild(child);
    if (child.parentNode) child.remove();
    const idx = this.childNodes.indexOf(ref);
    if (idx < 0) return this.appendChild(child);
    child.parentNode = this;
    this.childNodes.splice(idx, 0, child);
    return child;
  }

  remove(): void {
    if (this.ownerDocument.activeElement && this.contains(this.ownerDocument.activeElement)) {
      this.ownerDocument.activeElement = this.ownerDocument.body;
    }
    if (!this.parentNode) return;
    const idx = this.parentNode.childNodes.indexOf(this);
    if (idx >= 0) {
      this.parentNode.childNodes.splice(idx, 1);
    }
    this.parentNode = null;
  }

  contains(target: FakeElement | null): boolean {
    let cur: FakeElement | null = target;
    while (cur) {
      if (cur === this) return true;
      cur = cur.parentNode;
    }
    return false;
  }

  focus(): void {
    this.ownerDocument.activeElement = this;
  }

  addEventListener(type: string, fn: (ev: FakeEvent) => void): void {
    const list = this.listeners.get(type) ?? [];
    list.push(fn);
    this.listeners.set(type, list);
  }

  removeEventListener(type: string, fn: (ev: FakeEvent) => void): void {
    const list = this.listeners.get(type);
    if (!list) return;
    const idx = list.indexOf(fn);
    if (idx >= 0) list.splice(idx, 1);
  }

  dispatchEvent(ev: FakeEvent): void {
    if (!ev.target) ev.target = this;
    let cur: FakeElement | null = this;
    while (cur) {
      for (const fn of [...(cur.listeners.get(ev.type) ?? [])]) {
        fn(ev);
      }
      if (ev.propagationStopped) return;
      cur = cur.parentNode;
    }
    if (!ev.propagationStopped) {
      this.ownerDocument.dispatchDocumentEvent(ev);
    }
  }

  click(): void {
    this.dispatchEvent(new FakeEvent("click", this));
  }

  matchesSelectorPart(part: string): boolean {
    if (part.startsWith("#")) return this.id === part.slice(1);
    if (part.startsWith(".")) {
      const cls = part.slice(1);
      return this.className.split(/\s+/).includes(cls);
    }
    return this.tagName === part.toLowerCase();
  }

  querySelector(selector: string): FakeElement | null {
    const all = this.querySelectorAll(selector);
    return all[0] ?? null;
  }

  querySelectorAll(selector: string): FakeElement[] {
    const parts = selector.trim().split(/\s+/);
    const out: FakeElement[] = [];
    const walk = (node: FakeElement, matchedUpTo: number): void => {
      for (const child of node.childNodes) {
        const part = parts[matchedUpTo];
        if (!part) continue;
        const hit = child.matchesSelectorPart(part);
        if (hit && matchedUpTo === parts.length - 1) {
          out.push(child);
        }
        walk(child, hit ? Math.min(matchedUpTo + 1, parts.length - 1) : matchedUpTo);
      }
    };
    walk(this, 0);
    return out;
  }
}

class FakeEvent {
  readonly type: string;
  readonly key: string;
  target: FakeElement | null;
  defaultPrevented = false;
  propagationStopped = false;

  constructor(type: string, target: FakeElement | null = null, key = "") {
    this.type = type;
    this.target = target;
    this.key = key;
  }

  preventDefault(): void {
    this.defaultPrevented = true;
  }

  stopPropagation(): void {
    this.propagationStopped = true;
  }
}

class FakeDocument {
  readonly documentElement: FakeElement;
  readonly body: FakeElement;
  activeElement: FakeElement | null = null;
  private readonly listeners = new Map<string, Array<(ev: FakeEvent) => void>>();

  constructor() {
    this.documentElement = new FakeElement("html", this);
    this.body = new FakeElement("body", this);
    this.documentElement.appendChild(this.body);
    this.activeElement = this.body;
  }

  createElement(tag: string): FakeElement {
    return new FakeElement(tag, this);
  }

  createElementNS(_ns: string, tag: string): FakeElement {
    return new FakeElement(tag, this);
  }

  querySelector(selector: string): FakeElement | null { return this.documentElement.querySelector(selector); }

  getElementById(id: string): FakeElement | null {
    return this.documentElement.querySelector("#" + id);
  }

  addEventListener(type: string, fn: (ev: FakeEvent) => void): void {
    const list = this.listeners.get(type) ?? [];
    list.push(fn);
    this.listeners.set(type, list);
  }

  removeEventListener(type: string, fn: (ev: FakeEvent) => void): void {
    const list = this.listeners.get(type);
    if (!list) return;
    const idx = list.indexOf(fn);
    if (idx >= 0) list.splice(idx, 1);
  }

  dispatchDocumentEvent(ev: FakeEvent): void {
    for (const fn of [...(this.listeners.get(ev.type) ?? [])]) {
      fn(ev);
    }
  }
}

function setupDom(opts?: { withSbwrap?: boolean; sibling?: boolean }) {
  const doc = new FakeDocument();
  doc.documentElement.setAttribute("data-rid", "sess-1");
  doc.documentElement.setAttribute("data-hosted", "1");
  doc.documentElement.setAttribute("data-sysopen", "1");

  const composer = doc.createElement("div");
  composer.id = "composer";
  const cbadges = doc.createElement("div");
  cbadges.className = "cbadges";
  if (opts?.sibling) doc.body.appendChild(cbadges);
  else composer.appendChild(cbadges);
  if (opts?.withSbwrap) {
    const sbwrap = doc.createElement("span");
    sbwrap.className = "sbwrap";
    cbadges.appendChild(sbwrap);
  }
  const ctext = doc.createElement("textarea");
  ctext.id = "ctext";
  composer.appendChild(ctext);
  doc.body.appendChild(composer);
  return { doc, composer, cbadges, ctext };
}

function jsonResponse(status: number, body: unknown): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    json: async () => JSON.parse(JSON.stringify(body)),
  } as unknown as Response;
}

async function flushMicrotasks(): Promise<void> {
  for (let i = 0; i < 8; i++) {
    await Promise.resolve();
  }
}

test("parseAlarmArgs handles add, list, cancel, cancel-all, usage, and 500-rune boundary", () => {
  assert.deepEqual(parseAlarmArgs("  notify when CI finishes  "), {
    kind: "add",
    condition: "notify when CI finishes",
  });
  assert.deepEqual(parseAlarmArgs("line1\nline2"), {
    kind: "add",
    condition: "line1\nline2",
  });
  // Words starting with "cancel" followed by letters are still conditions, not cancel subcommands.
  assert.deepEqual(parseAlarmArgs("cancelled deploy drops"), {
    kind: "add",
    condition: "cancelled deploy drops",
  });

  assert.deepEqual(parseAlarmArgs("list"), { kind: "list" });
  assert.deepEqual(parseAlarmArgs("  LIST "), { kind: "list" });
  assert.deepEqual(parseAlarmArgs("cancel all"), { kind: "cancel-all" });
  assert.deepEqual(parseAlarmArgs("CANCEL   ALL"), { kind: "cancel-all" });
  assert.deepEqual(parseAlarmArgs("cancel alm_123"), { kind: "cancel", id: "alm_123" });

  assert.deepEqual(parseAlarmArgs(""), { kind: "error", code: "usage" });
  assert.deepEqual(parseAlarmArgs("   \n  "), { kind: "error", code: "usage" });
  assert.deepEqual(parseAlarmArgs("cancel"), { kind: "error", code: "usage" });
  assert.deepEqual(parseAlarmArgs("cancel   "), { kind: "error", code: "usage" });
  assert.deepEqual(parseAlarmArgs("cancel one two"), { kind: "error", code: "usage" });

  // Surrogate-pair Unicode rune counting (500 passes, 501 fails with too_long).
  const ok500 = "🔥".repeat(MAX_ALARM_CONDITION_RUNES);
  assert.equal(ok500.length, 1000);
  assert.deepEqual(parseAlarmArgs(ok500), { kind: "add", condition: ok500 });

  const tooLong501 = "🔥".repeat(MAX_ALARM_CONDITION_RUNES + 1);
  assert.deepEqual(parseAlarmArgs(tooLong501), {
    kind: "error",
    code: "too_long",
    max: MAX_ALARM_CONDITION_RUNES,
  });
});

test("parseAlarmCommand enforces /alarm word boundary and passthroughs", () => {
  assert.deepEqual(parseAlarmCommand("/alarm watch PR #42"), {
    kind: "add",
    condition: "watch PR #42",
  });
  assert.deepEqual(parseAlarmCommand("  /ALARM list"), { kind: "list" });
  assert.deepEqual(parseAlarmCommand("/alarm\nfirst\nsecond"), {
    kind: "add",
    condition: "first\nsecond",
  });
  assert.deepEqual(parseAlarmCommand("/alarm"), { kind: "error", code: "usage" });

  assert.equal(parseAlarmCommand("/alarmclock ring"), null);
  assert.equal(parseAlarmCommand("/alarm/extra"), null);
  assert.equal(parseAlarmCommand("hello /alarm world"), null);
  assert.equal(parseAlarmCommand(""), null);
  assert.equal(parseAlarmCommand("   "), null);
});

test("mountUserAlarms handles GET/POST/DELETE lifecycle, chip visibility, and XSS-safe condition text", async () => {
  const { doc, composer, ctext } = setupDom({ withSbwrap: true, sibling: true });
  const calls: Array<{ method: string; url: string; body?: string }> = [];
  const okNotes: string[] = [];
  const warnNotes: string[] = [];
  let state: AlarmRecord[] = [];
  let rev = 0;

  const mockFetch = (async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = typeof init?.body === "string" ? init.body : undefined;
    calls.push({ method, url, body });

    if (method === "GET" && url === "/s/sess-1/alarms") {
      return jsonResponse(200, { alarms: state, rev });
    }
    if (method === "POST" && url === "/s/sess-1/alarms") {
      const parsed = JSON.parse(body ?? "{}") as { condition: string };
      rev++;
      const created: AlarmRecord = {
        id: "alm-" + rev,
        reply_id: "sess-1",
        condition: parsed.condition,
        created_at: "2026-12-04T04:00:00Z",
      };
      state = [...state, created];
      return jsonResponse(201, { alarm: created, alarms: state, rev });
    }
    if (method === "DELETE" && url === "/s/sess-1/alarms/alm-1") {
      rev++;
      state = state.filter((a) => a.id !== "alm-1");
      return jsonResponse(200, { removed: true, alarms: state, rev });
    }
    if (method === "DELETE" && url === "/s/sess-1/alarms") {
      rev++;
      const removed = state.length;
      state = [];
      return jsonResponse(200, { removed, alarms: state, rev });
    }
    return jsonResponse(404, { error: "unexpected" });
  }) as unknown as typeof fetch;

  const handle = mountUserAlarms({
    doc: doc as unknown as Document,
    onOk: (m) => okNotes.push(m),
    onWarn: (m) => warnNotes.push(m),
    focusComposer: () => ctext.focus(),
    fetch: mockFetch,
    formatTime: () => "04:00",
  });

  handle.boot();
  await flushMicrotasks();

  const chip = doc.querySelector(".cbadges .sbwrap .d-ualarm-chip")!;
  assert.ok(chip, "chip mounted inside .sbwrap");
  assert.equal(chip.hidden, true, "chip hidden when 0 alarms");

  let accepted = 0;
  assert.equal(await handle.invoke("   ", () => accepted++), false);
  assert.equal(accepted, 0, "invalid usage does not invoke onAccepted");
  assert.equal(warnNotes.length, 1);

  assert.equal(await handle.invoke("<img src=x onerror=alert(1)>", () => accepted++), true);
  assert.equal(accepted, 1);
  assert.equal(chip.hidden, false);
  assert.equal(chip.querySelector(".d-ualarm-chip-count")?.textContent, "1");
  assert.match(okNotes.at(-1) ?? "", /alm-1/);

  // Open popover and verify safe textContent rendering without HTML injection.
  chip.click();
  const pop = composer.querySelector(".d-ualarm-pop")!;
  assert.equal(pop.hidden, false);
  assert.equal(pop.getAttribute("role"), "dialog");
  assert.equal(pop.getAttribute("aria-modal"), "false");
  assert.equal(pop.getAttribute("tabindex"), "-1");
  assert.equal(pop.querySelectorAll("img").length, 0);
  assert.equal(pop.querySelector(".d-ualarm-item-cond")?.textContent, "<img src=x onerror=alert(1)>");
  assert.equal(pop.querySelector(".d-ualarm-cancel-all")?.hidden, true, "cancel-all hidden when <= 1 alarm");

  // Add second alarm: cancel-all becomes visible.
  assert.equal(await handle.invoke("ping on deploy"), true);
  assert.equal(chip.querySelector(".d-ualarm-chip-count")?.textContent, "2");
  assert.equal(pop.querySelector(".d-ualarm-cancel-all")?.hidden, false);

  // Cancel single alarm via command.
  assert.equal(await handle.invoke("cancel alm-1"), true);
  assert.equal(chip.querySelector(".d-ualarm-chip-count")?.textContent, "1");
  assert.match(okNotes.at(-1) ?? "", /alm-1/);

  // Cancel all via command clears alarms and hides chip/popover.
  assert.equal(await handle.invoke("cancel all"), true);
  assert.equal(chip.hidden, true);
  assert.equal(pop.hidden, true);
  assert.equal(calls.filter((c) => c.method === "DELETE").length, 2);

  handle.destroy();
});

test("popover keyboard/focus accessibility: Escape, outside click, and focus-safe cancel removal", async () => {
  const { doc, composer, ctext } = setupDom();
  let state: AlarmRecord[] = [
    { id: "a1", reply_id: "sess-1", condition: "First", created_at: "2026-12-04T04:00:00Z" },
    { id: "a2", reply_id: "sess-1", condition: "Second", created_at: "2026-12-04T04:01:00Z" },
  ];
  let rev = 2;

  const mockFetch = (async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
    const url = String(input);
    const method = init?.method ?? "GET";
    if (method === "GET") return jsonResponse(200, { alarms: state, rev });
    if (method === "DELETE" && url.endsWith("/a1")) {
      rev++;
      state = state.filter((a) => a.id !== "a1");
      return jsonResponse(200, { removed: true, alarms: state, rev });
    }
    if (method === "DELETE" && url.endsWith("/a2")) {
      rev++;
      state = state.filter((a) => a.id !== "a2");
      return jsonResponse(200, { removed: true, alarms: state, rev });
    }
    return jsonResponse(404, { error: "not found" });
  }) as unknown as typeof fetch;

  const handle = mountUserAlarms({
    doc: doc as unknown as Document,
    focusComposer: () => ctext.focus(),
    fetch: mockFetch,
    formatTime: () => "04:00",
  });
  handle.boot();
  await flushMicrotasks();

  const chip = composer.querySelector(".d-ualarm-chip")!;
  const pop = composer.querySelector(".d-ualarm-pop")!;
  assert.equal(pop.getAttribute("role"), "dialog");
  assert.equal(pop.getAttribute("aria-modal"), "false");

  // Click chip opens & focuses popover; Escape closes & restores focus to chip.
  chip.click();
  assert.equal(pop.hidden, false);
  assert.equal(doc.activeElement, pop);
  doc.dispatchDocumentEvent(new FakeEvent("keydown", null, "Escape"));
  assert.equal(pop.hidden, true);
  assert.equal(chip.getAttribute("aria-expanded"), "false");
  assert.equal(doc.activeElement, chip);

  // Reopen & test outside click closes popover.
  chip.click();
  assert.equal(pop.hidden, false);
  doc.body.click();
  assert.equal(pop.hidden, true);

  // Reopen, focus first row's cancel button, click cancel -> focus moves safely to remaining cancel button.
  chip.click();
  const rows1 = pop.querySelectorAll(".d-ualarm-item");
  assert.equal(rows1.length, 2);
  const row1 = rows1[0];
  assert.ok(row1);
  const btn1 = row1.querySelector(".d-ualarm-cancel")!;
  btn1.focus();
  btn1.click();
  await flushMicrotasks();

  const rows2 = pop.querySelectorAll(".d-ualarm-item");
  assert.equal(rows2.length, 1);
  const row2 = rows2[0];
  assert.ok(row2);
  const btn2 = row2.querySelector(".d-ualarm-cancel")!;
  assert.equal(doc.activeElement, btn2, "focus moved to remaining cancel button before row removal");

  // Click remaining alarm's cancel button -> closes popover, hides chip, returns focus to #ctext.
  btn2.click();
  await flushMicrotasks();
  assert.equal(pop.hidden, true);
  assert.equal(chip.hidden, true);
  assert.equal(doc.activeElement, ctext, "focus restored to composer when last alarm cancelled");

  handle.destroy();
});

test("/alarm list opens popover when non-empty, warns/notices empty, and wake(rev) dedupes monotonically", async () => {
  const { doc, composer } = setupDom();
  const okNotes: string[] = [];
  let getCount = 0;
  let state: AlarmRecord[] = [];
  let rev = 1;

  const mockFetch = (async (): Promise<Response> => {
    getCount++;
    return jsonResponse(200, { alarms: state, rev });
  }) as unknown as typeof fetch;

  const handle = mountUserAlarms({
    doc: doc as unknown as Document,
    onOk: (m) => okNotes.push(m),
    fetch: mockFetch,
  });

  // Empty list shows informative notice and keeps popover closed.
  await handle.invoke("list");
  const pop = composer.querySelector(".d-ualarm-pop")!;
  assert.equal(pop.hidden, true);
  assert.equal(okNotes.at(-1), "No active alarms.");
  assert.equal(getCount, 1);

  // Same or older rev does not re-fetch.
  handle.wake(1);
  handle.wake(0);
  await flushMicrotasks();
  assert.equal(getCount, 1);

  // Higher rev re-fetches, and subsequent `/alarm list` opens and focuses popover.
  state = [{ id: "a9", reply_id: "sess-1", condition: "Done", created_at: "2026-12-04T04:05:00Z" }];
  rev = 3;
  handle.wake(3);
  await flushMicrotasks();
  assert.equal(getCount, 2);

  await handle.invoke("list");
  assert.equal(pop.hidden, false);
  assert.equal(doc.activeElement, pop);
  assert.equal(getCount, 3);

  handle.destroy();
});

test("session reset isolates in-flight stale responses and HTTP 403/404/409 errors surface cleanly", async () => {
  const { doc, composer } = setupDom();
  const warnNotes: string[] = [];
  let rid = "sess-1";
  let resolveStale!: (r: Response) => void;
  let callIdx = 0;

  const mockFetch = (async (input: RequestInfo | URL): Promise<Response> => {
    callIdx++;
    const url = String(input);
    if (callIdx === 1 && url === "/s/sess-1/alarms") {
      return await new Promise<Response>((resolve) => {
        resolveStale = resolve;
      });
    }
    if (url.endsWith("/missing")) {
      return jsonResponse(404, { error: "alarm not found", removed: false, alarms: [], rev: 4 });
    }
    if (url === "/s/sess-2/alarms") {
      return jsonResponse(409, { error: "maximum active alarms reached" });
    }
    return jsonResponse(403, { error: "forbidden" });
  }) as unknown as typeof fetch;

  const handle = mountUserAlarms({
    doc: doc as unknown as Document,
    getRid: () => rid,
    onWarn: (m) => warnNotes.push(m),
    fetch: mockFetch,
  });

  // Start GET for sess-1, then reset + switch to sess-2 before sess-1 resolves.
  const stalePromise = handle.refresh();
  handle.reset();
  rid = "sess-2";
  resolveStale(
    jsonResponse(200, {
      alarms: [{ id: "stale", reply_id: "sess-1", condition: "Old session", created_at: "2026-12-04T04:00:00Z" }],
      rev: 9,
    }),
  );
  await stalePromise;
  await flushMicrotasks();

  const chip = composer.querySelector(".d-ualarm-chip")!;
  assert.equal(chip.hidden, true, "stale sess-1 response must not populate sess-2 chip");

  // 409 on add surfaces actionable error.
  await handle.invoke("another alarm");
  assert.match(warnNotes.at(-1) ?? "", /maximum active alarms reached/);

  // 404 on cancel missing surfaces error and syncs rev/alarms.
  await handle.invoke("cancel missing");
  assert.match(warnNotes.at(-1) ?? "", /alarm not found/);

  handle.destroy();
});

test("stale previous-session GET does not clear successor session queuedWakeRev on A->B switch", async () => {
  const { doc, composer } = setupDom();
  let rid = "sess-a";
  let resolveA!: (r: Response) => void;
  let resolveB1!: (r: Response) => void;
  const getUrls: string[] = [];

  const mockFetch = (async (input: RequestInfo | URL): Promise<Response> => {
    const url = String(input);
    getUrls.push(url);
    if (getUrls.length === 1 && url === "/s/sess-a/alarms") {
      return await new Promise<Response>((resolve) => {
        resolveA = resolve;
      });
    }
    if (getUrls.length === 2 && url === "/s/sess-b/alarms") {
      return await new Promise<Response>((resolve) => {
        resolveB1 = resolve;
      });
    }
    if (getUrls.length === 3 && url === "/s/sess-b/alarms") {
      return jsonResponse(200, {
        alarms: [{ id: "b-5", reply_id: "sess-b", condition: "Session B rev 5", created_at: "2026-12-04T04:05:00Z" }],
        rev: 5,
      });
    }
    return jsonResponse(500, { error: "unexpected request" });
  }) as unknown as typeof fetch;

  const handle = mountUserAlarms({
    doc: doc as unknown as Document,
    getRid: () => rid,
    fetch: mockFetch,
  });

  // 1. Session A starts boot GET.
  handle.boot();
  assert.deepEqual(getUrls, ["/s/sess-a/alarms"]);

  // 2. Switch to Session B and start B's boot GET.
  handle.reset();
  rid = "sess-b";
  handle.boot();
  assert.deepEqual(getUrls, ["/s/sess-a/alarms", "/s/sess-b/alarms"]);

  // 3. While B's GET is inflight, SSE wake arrives for B at rev 5.
  handle.wake(5);

  // 4. Session A's stale GET resolves first; must NOT apply A's data or clear B's queuedWakeRev.
  resolveA(
    jsonResponse(200, {
      alarms: [{ id: "a-9", reply_id: "sess-a", condition: "Stale A", created_at: "2026-12-04T04:00:00Z" }],
      rev: 9,
    }),
  );
  await flushMicrotasks();

  const chip = composer.querySelector(".d-ualarm-chip")!;
  assert.equal(chip.hidden, true, "stale session A response must not populate session B chip");
  assert.equal(getUrls.length, 2, "stale session A finally must not trigger follow-up GET");

  // 5. Session B's first GET resolves with older snapshot rev 3 -> must drain queuedWakeRev=5 and refetch.
  resolveB1(jsonResponse(200, { alarms: [], rev: 3 }));
  await flushMicrotasks();

  assert.deepEqual(getUrls, ["/s/sess-a/alarms", "/s/sess-b/alarms", "/s/sess-b/alarms"]);
  assert.equal(chip.hidden, false);
  assert.equal(chip.querySelector(".d-ualarm-chip-count")?.textContent, "1");
  const pop = composer.querySelector(".d-ualarm-pop")!;
  assert.equal(pop.querySelector(".d-ualarm-item-cond")?.textContent, "Session B rev 5");

  handle.destroy();
});

test("superseded inflight GET does not clear queuedWakeRev during overlapping refresh({ force: true })", async () => {
  const { doc, composer } = setupDom();
  let resolve1!: (r: Response) => void;
  let resolve2!: (r: Response) => void;
  const getUrls: string[] = [];

  const mockFetch = (async (input: RequestInfo | URL): Promise<Response> => {
    const url = String(input);
    getUrls.push(url);
    if (getUrls.length === 1) {
      return await new Promise<Response>((resolve) => {
        resolve1 = resolve;
      });
    }
    if (getUrls.length === 2) {
      return await new Promise<Response>((resolve) => {
        resolve2 = resolve;
      });
    }
    if (getUrls.length === 3) {
      return jsonResponse(200, {
        alarms: [{ id: "f-5", reply_id: "sess-1", condition: "Forced catchup rev 5", created_at: "2026-12-04T04:05:00Z" }],
        rev: 5,
      });
    }
    return jsonResponse(500, { error: "unexpected request" });
  }) as unknown as typeof fetch;

  const handle = mountUserAlarms({
    doc: doc as unknown as Document,
    fetch: mockFetch,
  });

  // 1. Start initial GET, then force an overlapping second GET in the same session.
  const p1 = handle.refresh();
  const p2 = handle.refresh({ force: true });
  assert.equal(getUrls.length, 2, "refresh({ force: true }) must start a fresh GET");

  // 2. Queue wake(5) while GET #2 is inflight.
  handle.wake(5);

  // 3. Superseded GET #1 finishes first -> must not overwrite state or clear queuedWakeRev.
  resolve1(
    jsonResponse(200, {
      alarms: [{ id: "stale-1", reply_id: "sess-1", condition: "Superseded 1", created_at: "2026-12-04T04:01:00Z" }],
      rev: 1,
    }),
  );
  assert.equal(await p1, null);
  await flushMicrotasks();

  const chipBefore = composer.querySelector(".d-ualarm-chip");
  assert.equal(chipBefore ? chipBefore.hidden : true, true, "superseded GET #1 must not apply stale snapshot");
  assert.equal(getUrls.length, 2, "superseded GET #1 must not consume queuedWakeRev while GET #2 is inflight");

  // 4. GET #2 resolves at rev 4 -> drains queuedWakeRev=5 and fetches rev 5.
  resolve2(jsonResponse(200, { alarms: [], rev: 4 }));
  await p2;
  await flushMicrotasks();

  const chip = composer.querySelector(".d-ualarm-chip")!;
  assert.equal(getUrls.length, 3);
  assert.equal(chip.hidden, false);
  assert.equal(chip.querySelector(".d-ualarm-chip-count")?.textContent, "1");
  const pop = composer.querySelector(".d-ualarm-pop")!;
  assert.equal(pop.querySelector(".d-ualarm-item-cond")?.textContent, "Forced catchup rev 5");

  handle.destroy();
});

test("js.alarm.* i18n keys match across all 11 locale tables", () => {
  const thisDir = path.dirname(fileURLToPath(import.meta.url));
  const tablesDir = path.resolve(thisDir, "..", "..", "internal", "wsi18n", "tables");
  const expectedLocales = ["de", "en", "es", "fr", "it", "ja", "ko", "pt-BR", "ru", "zh-Hans", "zh-Hant"];
  const foundLocales = fs
    .readdirSync(tablesDir)
    .filter((f) => f.endsWith(".json"))
    .map((f) => f.slice(0, -5))
    .sort();
  assert.deepEqual(foundLocales, expectedLocales.slice().sort());

  const enTable = JSON.parse(fs.readFileSync(path.join(tablesDir, "en.json"), "utf8")) as Record<string, string>;
  const alarmKeys = Object.keys(enTable).filter((k) => k.startsWith("js.alarm.")).sort();
  assert.ok(alarmKeys.length >= 10, "expected js.alarm.* keys in en.json");

  const placeholdersOf = (s: string): string[] => (s.match(/\{\d+\}/g) ?? []).sort();

  for (const loc of expectedLocales) {
    const filePath = path.join(tablesDir, `${loc}.json`);
    assert.ok(fs.existsSync(filePath), `missing locale file ${loc}.json`);
    const table = JSON.parse(fs.readFileSync(filePath, "utf8")) as Record<string, string>;
    const locAlarmKeys = Object.keys(table).filter((k) => k.startsWith("js.alarm.")).sort();
    assert.deepEqual(locAlarmKeys, alarmKeys, `locale ${loc} js.alarm.* key set mismatch`);
    for (const k of alarmKeys) {
      const val = table[k];
      const enVal = enTable[k];
      assert.ok(typeof val === "string" && val.trim().length > 0, `${loc}:${k} empty`);
      assert.ok(typeof enVal === "string");
      assert.deepEqual(
        placeholdersOf(val),
        placeholdersOf(enVal),
        `${loc}:${k} placeholders mismatch`,
      );
    }
  }
});
