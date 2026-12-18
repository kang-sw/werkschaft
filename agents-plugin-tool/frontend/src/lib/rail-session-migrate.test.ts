import { getEventListeners } from "node:events";
import { readFileSync } from "node:fs";
import { Script } from "node:vm";
import test from "node:test";
import assert from "node:assert/strict";
import { createMigrateDialog, mount } from "./rail-session-migrate.ts";
import type { FetchLike, FetchReply, MigrateOpenDetail, RailMigrateApi } from "./rail-session-migrate.ts";
import { EXECUTE_ROUTE, PREVIEW_ROUTE } from "./rail-session-migrate-model.ts";
import { createMigrationLiveController, readPageState } from "./rail-session-migrate-state.ts";

const holdScript = new Script(readFileSync(new URL("../../../internal/wsdashboard/assets/hold-confirm.js", import.meta.url), "utf8"), {
  filename: "hold-confirm.js",
});

function dispatch(target: EventTarget, type: string, props = {}): boolean {
  return target.dispatchEvent(Object.assign(new Event(type, { cancelable: true }), props));
}

class FakeElement extends EventTarget {
  tagName: string;
  className = "";
  id = "";
  type = "";
  value = "";
  title = "";
  hidden = false;
  disabled = false;
  open = false;
  parentNode: FakeElement | null = null;
  childNodes: FakeElement[] = [];
  attrs = new Map<string, string>();
  private _text = "";

  constructor(tag: string) {
    super();
    this.tagName = tag.toUpperCase();
  }

  get classList(): { add(c: string): void; remove(...cs: string[]): void; contains(c: string): boolean; toggle(c: string, on?: boolean): boolean } {
    const read = (): string[] => this.className.split(/\s+/).filter(Boolean);
    const write = (cs: string[]): void => {
      this.className = cs.join(" ");
    };
    return {
      add: (c) => {
        if (!read().includes(c)) write([...read(), c]);
      },
      remove: (...cs) => write(read().filter((x) => !cs.includes(x))),
      contains: (c) => read().includes(c),
      toggle: (c, on) => {
        const want = on === undefined ? !read().includes(c) : on;
        if (want) {
          if (!read().includes(c)) write([...read(), c]);
        } else {
          write(read().filter((x) => x !== c));
        }
        return want;
      },
    };
  }

  get textContent(): string {
    return this.childNodes.length ? this.childNodes.map((c) => c.textContent).join("") : this._text;
  }

  set textContent(v: string) {
    this.childNodes = [];
    this._text = String(v ?? "");
  }

  appendChild<T extends FakeElement>(child: T): T {
    child.parentNode = this;
    this.childNodes.push(child);
    return child;
  }

  setAttribute(k: string, v: string): void {
    this.attrs.set(k, String(v));
  }

  getAttribute(k: string): string | null {
    return this.attrs.get(k) ?? null;
  }

  hasAttribute(k: string): boolean {
    return this.attrs.has(k);
  }

  removeAttribute(k: string): void {
    this.attrs.delete(k);
  }

  remove(): void {
    if (this.parentNode) this.parentNode.childNodes = this.parentNode.childNodes.filter((c) => c !== this);
    this.parentNode = null;
  }

  removeChild(child: FakeElement): FakeElement {
    this.childNodes = this.childNodes.filter((c) => c !== child);
    child.parentNode = null;
    return child;
  }

  insertBefore(child: FakeElement, ref: FakeElement | null): FakeElement {
    if (child.parentNode) child.parentNode.removeChild(child);
    child.parentNode = this;
    const at = ref ? this.childNodes.indexOf(ref) : -1;
    if (at >= 0) this.childNodes.splice(at, 0, child);
    else this.childNodes.push(child);
    return child;
  }

  get firstChild(): FakeElement | null {
    return this.childNodes[0] ?? null;
  }

  matches(selector: string): boolean {
    return selector.split(",").some((raw) => {
      let part = raw.trim();
      if (!part) return false;
      const attrs: Array<{ name: string; value: string | null }> = [];
      const ids: string[] = [];
      part = part.replace(/\[([\w-]+)(?:="([^"]*)")?\]/g, (_m, name: string, value?: string) => {
        attrs.push({ name, value: value ?? null });
        return "";
      });
      part = part.replace(/#([\w-]+)/g, (_m, id: string) => {
        ids.push(id);
        return "";
      });
      const pieces = part.split(".");
      const tag = pieces[0] ?? "";
      if (tag && this.tagName.toLowerCase() !== tag.toLowerCase()) return false;
      for (const id of ids) {
        if (this.id !== id && this.getAttribute("id") !== id) return false;
      }
      for (const cls of pieces.slice(1)) {
        if (cls && !this.classList.contains(cls)) return false;
      }
      for (const a of attrs) {
        const actual = this.getAttribute(a.name);
        if (actual === null) return false;
        if (a.value !== null && actual !== a.value) return false;
      }
      return true;
    });
  }

  closest(selector: string): FakeElement | null {
    let cur: FakeElement | null = this;
    while (cur) {
      if (cur.matches(selector)) return cur;
      cur = cur.parentNode;
    }
    return null;
  }

  querySelectorAll(selector: string): FakeElement[] {
    const out: FakeElement[] = [];
    const walk = (node: FakeElement): void => {
      for (const child of node.childNodes) {
        if (child.matches(selector)) out.push(child);
        walk(child);
      }
    };
    walk(this);
    return out;
  }

  querySelector(selector: string): FakeElement | null {
    return this.querySelectorAll(selector)[0] ?? null;
  }

  set innerHTML(html: string) {
    this.childNodes = [];
    this._text = "";
    const stack: FakeElement[] = [this];
    const token = /<\/\s*([a-zA-Z0-9-]+)\s*>|<([a-zA-Z0-9-]+)((?:\s+[^<>]*?)?)(\/?)>|([^<]+)/g;
    let m: RegExpExecArray | null;
    while ((m = token.exec(html))) {
      const top = stack[stack.length - 1]!;
      if (m[1]) {
        const tag = m[1].toUpperCase();
        for (let i = stack.length - 1; i > 0; i--) {
          if (stack[i]!.tagName === tag) {
            stack.length = i;
            break;
          }
        }
      } else if (m[2]) {
        const el = new FakeElement(m[2]);
        const re = /([a-zA-Z_:][\w:.-]*)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>`]+)))?/g;
        let am: RegExpExecArray | null;
        while ((am = re.exec(m[3] ?? ""))) {
          const name = am[1]!.toLowerCase();
          const value = am[2] ?? am[3] ?? am[4] ?? "";
          el.attrs.set(name, value);
          if (name === "class") el.className = value;
        }
        top.appendChild(el);
        if (m[4] !== "/" && !/^(br|img|input|hr|meta|link)$/i.test(m[2])) stack.push(el);
      } else if (m[5]) {
        top._text += m[5];
      }
    }
  }

  get innerHTML(): string {
    return this._text;
  }

  get isConnected(): boolean {
    return this.tagName === "BODY" || !!this.parentNode?.isConnected;
  }

  getBoundingClientRect() {
    return { left: 0, top: 0, width: 80, height: 32, right: 80, bottom: 32 };
  }

  dispatch(type: string): void {
    dispatch(this, type);
  }

  click(): void {
    if (!this.disabled) this.dispatch("click");
  }

  focus(): void {}

  showModal(): void {
    this.open = true;
  }

  close(): void {
    if (!this.open) return;
    this.open = false;
    this.dispatch("close");
  }

  all(pred: (n: FakeElement) => boolean): FakeElement[] {
    const out: FakeElement[] = [];
    const walk = (n: FakeElement): void => {
      for (const c of n.childNodes) {
        if (pred(c)) out.push(c);
        walk(c);
      }
    };
    walk(this);
    return out;
  }

  byClass(cls: string): FakeElement[] {
    return this.all((n) => n.classList.contains(cls));
  }
}

class FakeDocument extends EventTarget {
  body = new FakeElement("body");
  documentElement = new FakeElement("html");
  reloads = 0;
  defaultView = Object.assign(new EventTarget(), {
    wsT: (k: string) => k,
    WsRailMigrate: undefined as RailMigrateApi | undefined,
    location: { reload: () => { this.reloads++; } },
  });

  constructor() {
    super();
    this.documentElement.appendChild(this.body);
  }

  createElement(tag: string): FakeElement {
    return new FakeElement(tag);
  }

  querySelector(selector: string): FakeElement | null {
    return this.documentElement.querySelector(selector);
  }

  getElementById(id: string): FakeElement | null {
    return this.documentElement.querySelector("#" + id);
  }
}

interface Pending {
  route: string;
  body: Record<string, unknown>;
  signal: AbortSignal | null | undefined;
  answer(status: number, body: unknown): void;
}

function fakeFetch(): { fetch: FetchLike; calls: Pending[] } {
  const calls: Pending[] = [];
  const fetch: FetchLike = (route, init) =>
    new Promise<FetchReply>((resolve) => {
      calls.push({
        route,
        body: JSON.parse(String(init.body)) as Record<string, unknown>,
        signal: init.signal,
        answer(status, body) {
          const text = typeof body === "string" ? body : JSON.stringify(body);
          resolve({ status, text: () => Promise.resolve(text) });
        },
      });
    });
  return { fetch, calls };
}

function flush(): Promise<void> {
  return new Promise((r) => setImmediate(r));
}

function previewBody(over: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    reply_id: "lead-a",
    root: "/w/alpha",
    label: "Lead A",
    eligible: true,
    clone_ready: true,
    clone_blockers: [],
    move_ready: false,
    move_blockers: [{ kind: "exec", count: 2, items: ["job-1", "job-2"] }],
    targets: [
      {
        workspace: "/w/beta",
        name: "beta",
        repo: true,
        worktrees: [
          { path: "/w/beta", branch: "main", primary: true, current: false },
          { path: "/w/beta-wt", branch: "wt", primary: false, current: false },
        ],
        current: false,
        default: "/w/beta",
        disabled: "",
      },
      { workspace: "/w/plain", name: "plain", repo: false, current: false, default: "/w/plain", disabled: "" },
    ],
    ...over,
  };
}

function setup(withHold = true) {
  const doc = new FakeDocument();
  const win = doc.defaultView;
  let now = 0;
  let id = 0;
  const timers = new Map<number, { due: number; run: () => void }>();
  if (withHold) {
    holdScript.runInNewContext({
      window: win,
      document: doc,
      Date: { now: () => now },
      setTimeout(run: () => void, delay: number) {
        timers.set(++id, { due: now + delay, run });
        return id;
      },
      clearTimeout(key: number) { timers.delete(key); },
    });
  }
  function tick(ms: number) {
    now += ms;
    for (const [key, timer] of timers) {
      if (timer.due > now) continue;
      timers.delete(key);
      timer.run();
    }
  }
  const net = fakeFetch();
  const dialog = createMigrateDialog({ doc: doc as unknown as Document, fetch: net.fetch, t: (k) => k });
  const el = (): FakeElement => dialog.element as unknown as FakeElement;
  function submitButton(cls: "danger" | "go") {
    const b = el().byClass("pbtn").find((n) => n.classList.contains(cls));
    assert.ok(b, cls);
    return b;
  }
  const move = () => submitButton("danger");
  const clone = () => submitButton("go");
  const goBtn = () => dialog.snapshot().mode === "move" ? move() : clone();
  const pointer = { button: 0, pointerId: 7, clientX: 10, clientY: 10, isPrimary: true };
  function press() {
    dispatch(win, "pointerdown", pointer);
    dispatch(move(), "pointerdown", pointer);
  }
  function release(button = move()) {
    dispatch(win, "pointerup", pointer);
    dispatch(button, "click", { detail: 1 });
  }
  const recheckBtn = (): FakeElement => {
    const b = el().byClass("rmig-recheck")[0];
    assert.ok(b);
    return b;
  };
  const modeBtn = (i: number): FakeElement => {
    const b = el().byClass("rmig-opt")[i];
    assert.ok(b);
    return b;
  };
  return { doc, win, net, dialog, el, goBtn, move, clone, recheckBtn, modeBtn, tick, timers, press, release };
}

test("the dialog mounts on the body, outside the rail list, and previews the source", async () => {
  const s = setup();
  s.dialog.open({ rid: "lead-a", label: "Lead A", workspace: "/w/beta", worktree: "/w/beta-wt" });
  assert.equal(s.el().parentNode, s.doc.body);
  assert.equal(s.el().open, true);
  assert.equal(s.net.calls.length, 1);
  assert.equal(s.net.calls[0]?.route, PREVIEW_ROUTE);
  assert.deepEqual(s.net.calls[0]?.body, { reply_id: "lead-a" });
  assert.equal(s.goBtn().disabled, true, "no submit before the preview answers");
  s.net.calls[0]?.answer(200, previewBody());
  await flush();
  assert.deepEqual(s.dialog.snapshot().selection, { workspace: "/w/beta", worktree: "/w/beta-wt" }, "the drop target is preselected");
});

test("Move stays disabled while move_ready is false; Clone submits when clone_ready", async () => {
  const s = setup();
  s.dialog.open({ rid: "lead-a", mode: "move", workspace: "/w/beta" });
  s.net.calls[0]?.answer(200, previewBody());
  await flush();
  assert.equal(s.dialog.snapshot().mode, "move");
  assert.equal(s.goBtn().disabled, true);
  assert.equal(s.move().classList.contains("d-hold-btn"), true);
  assert.equal(s.clone().hidden, true);
  const kinds = s.el().all((n) => n.getAttribute("data-kind") !== null).map((n) => n.getAttribute("data-kind"));
  assert.deepEqual(kinds, ["exec"], "the move blockers are listed");
  assert.equal(s.el().byClass("rdpaths")[0]?.childNodes.length, 2, "with their items");
  s.modeBtn(1).click();
  assert.equal(s.dialog.snapshot().mode, "clone");
  assert.equal(s.goBtn().disabled, false);
  assert.equal(s.goBtn().className, "pbtn go");
  assert.equal(s.net.calls.length, 1, "a mode change does not preview again");
});

test("plain-folder targets hide the worktree selector", async () => {
  const s = setup();
  s.dialog.open({ rid: "lead-a", mode: "clone", workspace: "/w/plain" });
  s.net.calls[0]?.answer(200, previewBody());
  await flush();
  const fields = s.el().byClass("rmig-field");
  assert.equal(fields.length, 2);
  assert.equal(fields[0]?.hidden, false);
  assert.equal(fields[1]?.hidden, true);
  assert.equal(s.dialog.snapshot().root, "/w/plain");
});

test("a submit is in flight once: busy disables the controls", async () => {
  const s = setup();
  const opened: string[] = [];
  s.dialog.open({ rid: "lead-a", mode: "clone", workspace: "/w/beta", onOpenSession: (u) => opened.push(u) });
  s.net.calls[0]?.answer(200, previewBody());
  await flush();
  s.goBtn().click();
  s.goBtn().click();
  assert.equal(s.net.calls.length, 2, "one preview and one execute");
  assert.equal(s.net.calls[1]?.route, EXECUTE_ROUTE);
  assert.deepEqual(s.net.calls[1]?.body, { reply_id: "lead-a", mode: "clone", target_root: "/w/beta" });
  assert.equal(s.dialog.snapshot().busy, true);
  assert.equal(s.modeBtn(0).disabled, true);
  s.net.calls[1]?.answer(200, { reply_id: "new-b", mode: "clone", root: "/w/beta", source_retired: false, url: "/s/new-b" });
  await flush();
  assert.deepEqual(opened, ["/s/new-b"]);
  assert.equal(s.dialog.snapshot().open, false);
  assert.equal(s.el().open, false);
});

test("a 409 re-renders the blockers the daemon answered", async () => {
  const s = setup();
  s.dialog.open({ rid: "lead-a", mode: "move", workspace: "/w/beta" });
  s.net.calls[0]?.answer(200, previewBody({ move_ready: true, move_blockers: [] }));
  await flush();
  assert.equal(s.goBtn().disabled, false);
  s.press();
  s.tick(1500);
  s.release();
  assert.equal(s.net.calls[1]?.route, EXECUTE_ROUTE);
  assert.equal(s.net.calls[1]?.body.mode, "move");
  s.net.calls[1]?.answer(409, { error: "session is not ready", blockers: [{ kind: "mail", count: 3 }] });
  await flush();
  const snap = s.dialog.snapshot();
  assert.equal(snap.open, true);
  assert.equal(snap.busy, false);
  assert.equal(snap.error, "session is not ready");
  assert.equal(snap.preview?.moveReady, false);
  assert.equal(s.goBtn().disabled, true);
  const mail = s.el().all((n) => n.getAttribute("data-kind") === "mail")[0];
  assert.ok(mail);
  assert.equal(mail.textContent, "js.rail.mig.mail (3)");
});

test("mail_capacity blocks Move in preview and 409 execute refusal while leaving Clone available", async () => {
  const s = setup();
  s.dialog.open({ rid: "lead-a", mode: "move", workspace: "/w/beta" });
  s.net.calls[0]?.answer(200, previewBody({ move_ready: false, move_blockers: [{ kind: "mail_capacity", count: 201 }], clone_ready: true }));
  await flush();
  assert.equal(s.move().disabled, true);
  const previewBlocker = s.el().all((n) => n.getAttribute("data-kind") === "mail_capacity")[0];
  assert.ok(previewBlocker);
  assert.equal(previewBlocker.textContent, "js.rail.mig.mail_capacity (201)");
  s.modeBtn(1).click();
  assert.equal(s.clone().disabled, false);

  // Also trace a 409 mail_capacity refusal after an initially ready Move preview.
  const s2 = await openReady({ mode: "move", workspace: "/w/beta" });
  s2.press();
  s2.tick(1500);
  s2.release();
  const advice = "Drain the mailbox backlog below 200 messages before moving.";
  s2.net.calls[1]?.answer(409, { error: advice, blockers: [{ kind: "mail_capacity", count: 201 }] });
  await flush();
  const snap = s2.dialog.snapshot();
  assert.equal(snap.error, advice);
  assert.equal(snap.preview?.moveReady, false);
  assert.equal(snap.preview?.cloneReady, true);
  assert.equal(s2.move().disabled, true);
  const msg = s2.el().byClass("rdmsg")[0];
  assert.equal(msg?.hidden, false);
  assert.equal(msg?.textContent, advice);
  const execBlocker = s2.el().all((n) => n.getAttribute("data-kind") === "mail_capacity")[0];
  assert.ok(execBlocker);
  assert.equal(execBlocker.textContent, "js.rail.mig.mail_capacity (201)");
  s2.modeBtn(1).click();
  assert.equal(s2.clone().disabled, false);
});

test("other errors show inline", async () => {
  const s = setup();
  s.dialog.open({ rid: "lead-a", mode: "clone", workspace: "/w/beta" });
  s.net.calls[0]?.answer(200, previewBody());
  await flush();
  s.goBtn().click();
  s.net.calls[1]?.answer(500, "boom\n");
  await flush();
  assert.equal(s.dialog.snapshot().error, "boom");
  const msg = s.el().byClass("rdmsg")[0];
  assert.equal(msg?.hidden, false);
  assert.equal(msg?.textContent, "boom");
});

test("answers for a closed dialog are ignored (seq guard)", async () => {
  const s = setup();
  s.dialog.open({ rid: "lead-a", workspace: "/w/beta" });
  s.dialog.close();
  s.net.calls[0]?.answer(200, previewBody());
  await flush();
  assert.equal(s.dialog.snapshot().preview, null, "a stale preview is dropped");

  // A reopen for another session drops the first one's answers.
  s.dialog.open({ rid: "lead-a", workspace: "/w/beta" });
  s.dialog.open({ rid: "lead-b", workspace: "/w/beta" });
  s.net.calls[1]?.answer(200, previewBody());
  await flush();
  assert.equal(s.dialog.snapshot().preview, null);
  s.net.calls[2]?.answer(200, previewBody({ reply_id: "lead-b", label: "Lead B" }));
  await flush();
  assert.equal(s.dialog.snapshot().preview?.replyID, "lead-b");
});

test("an execute answer after close does not navigate but tells the user", async () => {
  const s = setup();
  const opened: string[] = [];
  const toasts: string[] = [];
  s.dialog.open({ rid: "lead-a", mode: "clone", workspace: "/w/beta", onOpenSession: (u) => opened.push(u), toast: (t) => toasts.push(t) });
  s.net.calls[0]?.answer(200, previewBody());
  await flush();
  s.goBtn().click();
  s.dialog.close();
  s.net.calls[1]?.answer(200, { reply_id: "new-b", mode: "clone", root: "/w/beta", url: "/s/new-b" });
  await flush();
  assert.deepEqual(opened, []);
  assert.deepEqual(toasts, ["js.rail.mig.done.clone"]);
});

test("an unreadable 200 execute body shows an inline error and locks submit until rechecked", async () => {
  const s = setup();
  s.dialog.open({ rid: "lead-a", mode: "clone", workspace: "/w/beta" });
  s.net.calls[0]?.answer(200, previewBody());
  await flush();
  assert.equal(s.goBtn().disabled, false);
  s.goBtn().click();
  s.net.calls[1]?.answer(200, "{bad");
  await flush();
  const snap = s.dialog.snapshot();
  assert.equal(snap.open, true);
  assert.equal(snap.busy, false);
  assert.equal(snap.error, "js.rail.mig.blocked");
  assert.deepEqual(snap.gate, { ok: false, reason: "error" });
  assert.equal(s.goBtn().disabled, true);
  assert.equal(s.recheckBtn().disabled, false);
  const msg = s.el().byClass("rdmsg")[0];
  assert.equal(msg?.hidden, false);
  assert.equal(msg?.textContent, "js.rail.mig.blocked");
  // Mode switches keep the lock and error until Check again runs.
  s.modeBtn(0).click();
  assert.equal(s.goBtn().disabled, true);
  assert.equal(s.dialog.snapshot().error, "js.rail.mig.blocked");
  // Re-running the check clears the lock and restores submit once ready.
  s.recheckBtn().click();
  assert.equal(s.net.calls.length, 3);
  assert.equal(s.net.calls[2]?.route, PREVIEW_ROUTE);
  s.net.calls[2]?.answer(200, previewBody());
  await flush();
  s.modeBtn(1).click();
  assert.equal(s.goBtn().disabled, false);
});

const ready = { move_ready: true, move_blockers: [] };

async function openReady(detail: Partial<MigrateOpenDetail> = {}, withHold = true) {
  const s = setup(withHold);
  s.dialog.open({ rid: "lead-a", ...detail });
  s.net.calls[0]?.answer(200, previewBody(ready));
  await flush();
  assert.equal(s.dialog.snapshot().checking, false);
  return s;
}

function assertDetached(button: FakeElement) {
  assert.equal(button.getAttribute("data-hold-state"), null);
  assert.equal(button.getAttribute("data-hold-mode"), null);
  assert.equal(button.classList.contains("d-hold-btn"), false);
  for (const type of ["pointerdown", "pointerleave", "keydown", "click"]) {
    assert.equal(getEventListeners(button, type).length, 0, type);
  }
}

test("Move ignores a click and an early release, then submits once on release after 1500ms", async () => {
  const s = await openReady({ workspace: "/w/beta", worktree: "/w/beta-wt" });
  const move = s.move();
  assert.equal(move.hidden, false);
  assert.equal(move.getAttribute("data-hold-mode"), "bar");
  move.click();
  s.press();
  s.tick(1499);
  assert.equal(move.getAttribute("data-hold-state"), "holding");
  s.release();
  assert.equal(move.getAttribute("data-hold-state"), null);
  assert.equal(s.net.calls.length, 1);
  s.press();
  s.tick(1500);
  assert.equal(move.getAttribute("data-hold-state"), "ready");
  assert.equal(s.net.calls.length, 1);
  s.release();
  assert.deepEqual(s.net.calls.map((c) => c.route), [PREVIEW_ROUTE, EXECUTE_ROUTE]);
  assert.deepEqual(s.net.calls[1]?.body, { reply_id: "lead-a", mode: "move", target_root: "/w/beta-wt" });
  assert.equal(move.getAttribute("data-hold-state"), null);
  assert.equal(move.classList.contains("d-hold-ready"), false);
});

for (const key of [" ", "Enter"]) {
  const name = key === " " ? "Space" : key;
  test("Move requires a full " + name + " hold and matching key release", async () => {
    const s = await openReady();
    const move = s.move();
    assert.equal(dispatch(move, "keydown", { key }), false, "prevent native click");
    s.tick(1499);
    assert.equal(dispatch(s.win, "keyup", { key }), false);
    assert.equal(move.getAttribute("data-hold-state"), null);
    dispatch(move, "keydown", { key });
    s.tick(1500);
    assert.equal(move.getAttribute("data-hold-state"), "ready");
    dispatch(s.win, "keyup", { key: "Shift" });
    assert.equal(s.net.calls.length, 1);
    assert.equal(dispatch(s.win, "keyup", { key }), false);
    assert.deepEqual(s.net.calls[1]?.body, { reply_id: "lead-a", mode: "move", target_root: "/w/beta" });
  });

  test("Clone allows immediate native " + name + " activation without a hold", async () => {
    const s = await openReady({ mode: "clone" });
    assertDetached(s.move());
    const clone = s.clone();
    assert.equal(clone.hidden, false);
    assert.equal(clone.disabled, false);
    assert.equal(clone.getAttribute("data-hold-mode"), null);
    // Native buttons click on Enter down or Space up unless prevented.
    assert.equal(dispatch(clone, "keydown", { key }), true);
    if (key === " ") assert.equal(dispatch(clone, "keyup", { key }), true);
    dispatch(clone, "click", { detail: 0 });
    assert.equal(s.timers.size, 0);
    assert.deepEqual(s.net.calls[1]?.body, { reply_id: "lead-a", mode: "clone", target_root: "/w/beta" });
  });
}

test("switching mid-hold cannot turn the trailing Move click into Clone", async () => {
  const s = await openReady();
  const move = s.move();
  s.press();
  assert.equal(move.getAttribute("data-hold-state"), "holding");
  s.modeBtn(1).click();
  assertDetached(move);
  assert.equal(move.hidden, true);
  assert.equal(s.timers.size, 0);
  s.tick(1500);
  s.release(move);
  assert.equal(s.net.calls.length, 1);
  s.clone().click();
  assert.equal(s.net.calls[1]?.body.mode, "clone");
});

test("returning from Clone needs a fresh Move hold", async () => {
  const s = await openReady();
  const move = s.move();
  dispatch(move, "keydown", { key: "Enter" });
  s.tick(1500);
  assert.equal(move.getAttribute("data-hold-state"), "ready");
  s.modeBtn(1).click();
  assertDetached(move);
  s.modeBtn(0).click();
  assert.equal(getEventListeners(move, "keydown").length, 1);
  dispatch(s.win, "keyup", { key: "Enter" });
  move.click();
  assert.equal(s.net.calls.length, 1);
  s.press();
  s.tick(1500);
  s.release();
  assert.equal(s.net.calls[1]?.body.mode, "move");
});

test("missing WsHoldConfirm disables Move and leaves Clone available", async () => {
  const s = await openReady({}, false);
  assert.equal(s.dialog.snapshot().gate.ok, true);
  assert.equal(s.move().disabled, true);
  s.press();
  s.tick(1500);
  s.release();
  assert.equal(s.net.calls.length, 1);
  s.modeBtn(1).click();
  s.clone().click();
  assert.equal(s.net.calls[1]?.body.mode, "clone");
});

for (const action of ["cancel", "destroy"]) {
  test(action + " during a Move hold drops the timer and detaches the controller", async () => {
    const s = await openReady();
    const move = s.move();
    s.press();
    assert.equal(s.timers.size, 1);
    if (action === "cancel") s.el().dispatch("cancel");
    else s.dialog.destroy();
    assert.equal(s.dialog.snapshot().open, false);
    assert.equal(s.timers.size, 0);
    assertDetached(move);
    if (action === "destroy") {
      assert.equal(s.dialog.element, null);
      assert.equal(move.isConnected, false);
    }
    s.tick(1500);
    s.release(move);
    assert.equal(s.net.calls.length, 1);
  });
}

test("a ready Move hold cannot authorize a different worktree or survive invalidation", async () => {
  const s = await openReady();
  const wt = s.el().byClass("rmig-sel")[1];
  assert.ok(wt);
  s.press();
  s.tick(1500);
  assert.equal(s.move().getAttribute("data-hold-state"), "ready");
  wt.value = "/w/beta-wt";
  wt.dispatch("change");
  assert.equal(s.dialog.snapshot().root, "/w/beta-wt");
  assert.equal(s.move().getAttribute("data-hold-state"), null);
  s.release();
  assert.equal(s.net.calls.length, 1);

  s.press();
  assert.equal(s.move().getAttribute("data-hold-state"), "holding");
  wt.value = "";
  wt.dispatch("change");
  assert.equal(s.move().disabled, true);
  assert.equal(s.move().getAttribute("data-hold-state"), null);
  assert.equal(s.timers.size, 0);
  wt.value = "/w/beta";
  wt.dispatch("change");
  s.tick(1500);
  s.release();
  assert.equal(s.net.calls.length, 1);
});

test("menu defaults to the first enabled workspace and preserves the chosen worktree on recheck", async () => {
  const s = setup();
  s.dialog.open({ rid: "lead-a" });
  const targets = [
    { workspace: "/w/disabled", disabled: "no_target" },
    { workspace: "/w/beta", repo: true, default: "/w/beta", worktrees: [{ path: "/w/beta" }, { path: "/w/beta-wt" }] },
    { workspace: "/w/plain", default: "/w/plain" },
  ];
  s.net.calls[0]?.answer(200, previewBody({ ...ready, targets }));
  await flush();
  assert.deepEqual(s.dialog.snapshot().selection, { workspace: "/w/beta", worktree: "/w/beta" });
  const wt = s.el().byClass("rmig-sel")[1];
  assert.ok(wt);
  wt.value = "/w/beta-wt";
  wt.dispatch("change");
  s.recheckBtn().click();
  s.net.calls[1]?.answer(200, previewBody(ready));
  await flush();
  assert.equal(s.dialog.snapshot().root, "/w/beta-wt");
});

function assertUnresolved(s: ReturnType<typeof setup>, field: number) {
  assert.equal(s.dialog.snapshot().root, "");
  assert.deepEqual(s.dialog.snapshot().gate, { ok: false, reason: "no_target" });
  assert.ok(s.el().byClass("rdfact").some((n) => n.textContent === "js.rail.mig.no_target"));
  const select = s.el().byClass("rmig-sel")[field];
  assert.ok(select);
  assert.equal(select.getAttribute("aria-invalid"), "true");
  assert.equal(select.value, "");
  assert.equal(select.childNodes[0]?.value, "");
  assert.equal(select.childNodes[0]?.disabled, true);
  const calls = s.net.calls.length;
  assert.equal(s.move().disabled, true);
  s.press();
  s.tick(1500);
  s.release();
  s.modeBtn(1).click();
  assert.equal(s.clone().hidden, false);
  assert.equal(s.clone().disabled, true);
  s.clone().dispatch("click");
  assert.equal(s.net.calls.length, calls);
  return select;
}

for (const [name, detail, field] of [
  ["missing workspace", { workspace: "/w/gone" }, 0],
  ["worktree without workspace", { worktree: "/w/beta-wt" }, 0],
  ["missing worktree", { workspace: "/w/beta", worktree: "/w/gone" }, 1],
] as const) {
  test(name + " stays unresolved across recheck until an explicit choice", async () => {
    const s = await openReady(detail);
    assert.deepEqual(s.dialog.snapshot().selection, { workspace: field ? "/w/beta" : "", worktree: "" });
    assertUnresolved(s, field);
    s.modeBtn(0).click();
    s.recheckBtn().click();
    assert.equal(s.net.calls[1]?.route, PREVIEW_ROUTE);
    s.net.calls[1]?.answer(200, previewBody(ready));
    await flush();
    const select = assertUnresolved(s, field);
    const root = field ? "/w/beta-wt" : "/w/plain";
    select.value = root;
    select.dispatch("change");
    assert.equal(select.getAttribute("aria-invalid"), null);
    assert.equal(s.dialog.snapshot().gate.ok, true);
    s.clone().click();
    assert.deepEqual(s.net.calls[2]?.body, { reply_id: "lead-a", mode: "clone", target_root: root });
  });
}

test("a recheck cancels a hold and refuses a worktree whose repo became a plain folder", async () => {
  const s = await openReady({ workspace: "/w/beta", worktree: "/w/beta-wt" });
  s.press();
  assert.equal(s.move().getAttribute("data-hold-state"), "holding");
  s.recheckBtn().click();
  assert.equal(s.move().getAttribute("data-hold-state"), null);
  assert.equal(s.timers.size, 0);
  s.net.calls[1]?.answer(200, previewBody({ ...ready, targets: [{ workspace: "/w/beta", repo: false, default: "/w/beta" }] }));
  await flush();
  s.tick(1500);
  s.release();
  assert.deepEqual(s.net.calls.map((c) => c.route), [PREVIEW_ROUTE, PREVIEW_ROUTE]);
  assertUnresolved(s, 0);
});

for (const mode of ["move", "clone"] as const) {
  test("explicit missing worktree stays refused across recheck when repo becomes plain folder (" + mode + ")", async () => {
    const s = await openReady({ mode, workspace: "/w/beta", worktree: "/w/gone" });
    assert.deepEqual(s.dialog.snapshot().selection, { workspace: "/w/beta", worktree: "" });
    assertUnresolved(s, 1);

    s.modeBtn(mode === "move" ? 0 : 1).click();
    s.recheckBtn().click();
    assert.equal(s.net.calls[1]?.route, PREVIEW_ROUTE);
    s.net.calls[1]?.answer(200, previewBody({ ...ready, targets: [{ workspace: "/w/beta", name: "beta", repo: false, default: "/w/beta" }] }));
    await flush();

    assert.deepEqual(s.dialog.snapshot().selection, { workspace: "", worktree: "" });
    const ws = assertUnresolved(s, 0);
    assert.deepEqual(s.net.calls.map((c) => c.route), [PREVIEW_ROUTE, PREVIEW_ROUTE]);

    ws.value = "/w/beta";
    ws.dispatch("change");
    s.modeBtn(mode === "move" ? 0 : 1).click();
    assert.equal(ws.getAttribute("aria-invalid"), null);
    assert.equal(s.dialog.snapshot().gate.ok, true);
    assert.equal(s.dialog.snapshot().root, "/w/beta");
    if (mode === "move") {
      s.press();
      s.tick(1500);
      s.release();
    } else {
      s.clone().click();
    }
    assert.deepEqual(s.net.calls.map((c) => c.route), [PREVIEW_ROUTE, PREVIEW_ROUTE, EXECUTE_ROUTE]);
    assert.deepEqual(s.net.calls[2]?.body, { reply_id: "lead-a", mode, target_root: "/w/beta" });
  });
}

test("an unresolved drop still shows the target warning alongside Move blockers", async () => {
  const s = setup();
  s.dialog.open({ rid: "lead-a", workspace: "/w/gone" });
  s.net.calls[0]?.answer(200, previewBody());
  await flush();
  assert.equal(s.dialog.snapshot().gate.reason, "blocked");
  assert.ok(s.el().byClass("rdfact").some((n) => n.textContent === "js.rail.mig.no_target"));
});

test("close and reopen abort any in-flight preview request", async () => {
  const s = setup();
  s.dialog.open({ rid: "lead-a", workspace: "/w/beta" });
  const firstSignal = s.net.calls[0]?.signal;
  assert.ok(firstSignal);
  assert.equal(firstSignal.aborted, false);
  s.dialog.close();
  assert.equal(firstSignal.aborted, true);

  s.dialog.open({ rid: "lead-a", workspace: "/w/beta" });
  const secondSignal = s.net.calls[1]?.signal;
  assert.ok(secondSignal);
  assert.equal(secondSignal.aborted, false);
  s.dialog.open({ rid: "lead-b", workspace: "/w/beta" });
  assert.equal(secondSignal.aborted, true);
  assert.equal(s.net.calls[2]?.signal?.aborted, false);
});

test("mount exposes the rail's eligibility for the drag and the row menu", () => {
  const doc = new FakeDocument();
  const api = mount(doc as unknown as Document) as RailMigrateApi;
  assert.ok(api);
  assert.equal(doc.defaultView?.WsRailMigrate, api);
  assert.equal(mount(doc as unknown as Document), api, "mounting twice keeps one instance");
  const lead = { rid: "lead-a", local: true, hosted: true, child: false, retired: false, section: "active", ws: "/w/alpha", wt: "" };
  assert.equal(api.eligible(lead), true, "a hosted lead gets Move to… / Clone to…");
  assert.equal(api.eligible({ ...lead, hosted: false }), false, "a CLI row gets no item");
  assert.equal(api.eligible({ ...lead, child: true }), false, "a child row gets no item");
  assert.equal(api.eligible({ ...lead, retired: true }), false, "a retired row gets no item");
  assert.deepEqual(api.dropTarget(lead, { ws: "/w/beta", wt: "" }), { workspace: "/w/beta", worktree: "" });
  assert.equal(api.dropTarget(lead, { ws: "/w/alpha", wt: "" }), null, "the same group keeps the layout path");
  assert.equal(mount({ defaultView: null } as unknown as Document), null);
});

function currentPreviewBody(over: Record<string, unknown> = {}): Record<string, unknown> {
  return previewBody({
    current_clone: true,
    targets: [
      {
        workspace: "/w/alpha",
        name: "alpha",
        repo: true,
        worktrees: [
          { path: "/w/alpha", branch: "main", primary: true, current: true },
          { path: "/w/alpha-feat", branch: "feat", primary: false, current: false },
        ],
        current: true,
        default: "/w/alpha-feat",
        disabled: "",
      },
      {
        workspace: "/w/beta",
        name: "beta",
        repo: true,
        worktrees: [
          { path: "/w/beta", branch: "main", primary: true, current: false },
          { path: "/w/beta-wt", branch: "wt", primary: false, current: false },
        ],
        current: false,
        default: "/w/beta",
        disabled: "",
      },
      { workspace: "/w/plain", name: "plain", repo: false, current: true, default: "", disabled: "no_target" },
      { workspace: "/w/other", name: "other", repo: false, current: false, default: "/w/other", disabled: "" },
    ],
    ...over,
  });
}

function optionOf(select: FakeElement, value: string): FakeElement {
  const found = select.childNodes.find((n) => n.tagName === "OPTION" && n.value === value);
  assert.ok(found, "option " + value);
  return found;
}

test("Clone menu preselects the current worktree in place and unlocks it only for Clone", async () => {
  const s = setup();
  s.dialog.open({ rid: "lead-a", mode: "clone" });
  s.net.calls[0]?.answer(200, currentPreviewBody());
  await flush();
  const snap = s.dialog.snapshot();
  assert.deepEqual(snap.selection, { workspace: "/w/alpha", worktree: "/w/alpha" });
  assert.equal(snap.root, "/w/alpha");
  assert.deepEqual(snap.gate, { ok: true, reason: "" });
  const note = s.el().byClass("rdnote")[0];
  assert.equal(note?.textContent, "js.rail.mig.in_place");
  const wt = s.el().byClass("rmig-sel")[1];
  assert.ok(wt);
  assert.equal(optionOf(wt, "/w/alpha").disabled, false);
  assert.equal(optionOf(wt, "/w/alpha-feat").disabled, false);
  const ws = s.el().byClass("rmig-sel")[0];
  assert.ok(ws);
  assert.equal(optionOf(ws, "/w/alpha").disabled, false);
  assert.equal(optionOf(ws, "/w/plain").disabled, false);
});

test("Clone menu defaults a current plain folder root in place without a worktree selector", async () => {
  const s = setup();
  s.dialog.open({ rid: "lead-a", mode: "clone" });
  s.net.calls[0]?.answer(200, currentPreviewBody({
    targets: [
      { workspace: "/w/plain", name: "plain", repo: false, current: true, default: "", disabled: "no_target" },
      { workspace: "/w/beta", name: "beta", repo: true, current: false, default: "/w/beta", worktrees: [{ path: "/w/beta", branch: "main", primary: true, current: false }], disabled: "" },
    ],
  }));
  await flush();
  const snap = s.dialog.snapshot();
  assert.deepEqual(snap.selection, { workspace: "/w/plain", worktree: "" });
  assert.equal(snap.root, "/w/plain");
  assert.deepEqual(snap.gate, { ok: true, reason: "" });
  assert.equal(s.el().byClass("rdnote")[0]?.textContent, "js.rail.mig.in_place");
  const fields = s.el().byClass("rmig-field");
  assert.equal(fields[1]?.hidden, true);
});

test("old preview keeps Clone out of place and disables the current worktree", async () => {
  const s = setup();
  s.dialog.open({ rid: "lead-a", mode: "clone" });
  s.net.calls[0]?.answer(200, previewBody({
    targets: [
      {
        workspace: "/w/alpha",
        name: "alpha",
        repo: true,
        worktrees: [
          { path: "/w/alpha", branch: "main", primary: true, current: true },
          { path: "/w/alpha-feat", branch: "feat", primary: false, current: false },
        ],
        current: true,
        default: "/w/alpha-feat",
        disabled: "",
      },
      { workspace: "/w/beta", name: "beta", repo: true, current: false, default: "/w/beta", worktrees: [{ path: "/w/beta", branch: "main", primary: true, current: false }], disabled: "" },
    ],
  }));
  await flush();
  const snap = s.dialog.snapshot();
  assert.equal(snap.preview?.currentClone, false);
  assert.deepEqual(snap.selection, { workspace: "/w/alpha", worktree: "/w/alpha-feat" });
  assert.equal(snap.root, "/w/alpha-feat");
  assert.equal(s.el().byClass("rdnote")[0]?.textContent, "js.rail.mig.clone.note");
  const wt = s.el().byClass("rmig-sel")[1];
  assert.ok(wt);
  assert.equal(optionOf(wt, "/w/alpha").disabled, true);
  assert.equal(optionOf(wt, "/w/alpha-feat").disabled, false);
});

test("switching in-place Clone to Move disables the current target, shows same_root and never submits", async () => {
  const s = setup();
  let opened = 0;
  s.dialog.open({ rid: "lead-a", mode: "clone", onOpenSession: () => { opened++; } });
  s.net.calls[0]?.answer(200, currentPreviewBody({ move_ready: true, move_blockers: [] }));
  await flush();
  assert.deepEqual(s.dialog.snapshot().selection, { workspace: "/w/alpha", worktree: "/w/alpha" });
  s.modeBtn(0).click();
  let snap = s.dialog.snapshot();
  assert.equal(snap.mode, "move");
  assert.equal(snap.root, "");
  assert.deepEqual(snap.gate, { ok: false, reason: "same_root" });
  assert.equal(s.el().byClass("rdnote")[0]?.textContent, "js.rail.mig.move.warn");
  assert.ok(s.el().byClass("rdfact").some((n) => n.textContent === "js.rail.mig.same_root"));
  const ws = s.el().byClass("rmig-sel")[0];
  assert.ok(ws);
  assert.equal(optionOf(ws, "/w/plain").disabled, true);
  assert.equal(optionOf(ws, "/w/plain").textContent, "plain — js.rail.mig.same_root");
  const wt = s.el().byClass("rmig-sel")[1];
  assert.ok(wt);
  assert.equal(optionOf(wt, "/w/alpha").disabled, true);
  assert.equal(optionOf(wt, "/w/alpha-feat").disabled, false);
  assert.equal(s.move().disabled, true);
  s.press();
  s.tick(1500);
  s.release();
  assert.equal(s.net.calls.length, 1, "a same-root Move is never submitted");
  assert.equal(opened, 0);

  s.modeBtn(1).click();
  snap = s.dialog.snapshot();
  assert.equal(snap.mode, "clone");
  assert.equal(snap.root, "/w/alpha");
  assert.deepEqual(snap.gate, { ok: true, reason: "" });
  assert.equal(s.el().byClass("rdnote")[0]?.textContent, "js.rail.mig.in_place");
  assert.equal(s.clone().disabled, false);
});

const asyncAdmissions: Array<{
  name: string;
  mode: "move" | "clone";
  preview: Record<string, unknown>;
  detail: MigrateOpenDetail;
  body: Record<string, unknown>;
}> = [
  {
    name: "Clone to another workspace",
    mode: "clone",
    preview: previewBody(),
    detail: { rid: "lead-a", mode: "clone", workspace: "/w/beta" },
    body: { reply_id: "lead-a", mode: "clone", target_root: "/w/beta" },
  },
  {
    name: "in-place fork",
    mode: "clone",
    preview: currentPreviewBody(),
    detail: { rid: "lead-a", mode: "clone" },
    body: { reply_id: "lead-a", mode: "clone", target_root: "/w/alpha" },
  },
  {
    name: "Move",
    mode: "move",
    preview: currentPreviewBody({ move_ready: true, move_blockers: [] }),
    detail: { rid: "lead-a", mode: "move", workspace: "/w/beta" },
    body: { reply_id: "lead-a", mode: "move", target_root: "/w/beta" },
  },
];

for (const tc of asyncAdmissions) {
  test("async admission closes without changing the view for " + tc.name, async () => {
    const s = setup();
    const opened: string[] = [];
    const toasts: string[] = [];
    s.dialog.open({ ...tc.detail, onOpenSession: (u) => opened.push(u), toast: (t) => toasts.push(t) });
    s.net.calls[0]?.answer(200, tc.preview);
    await flush();
    assert.equal(s.dialog.snapshot().open, true);
    if (tc.mode === "move") {
      s.press();
      s.tick(1500);
      s.release();
    } else {
      s.clone().click();
    }
    assert.equal(s.net.calls.length, 2);
    assert.equal(s.net.calls[1]?.route, EXECUTE_ROUTE);
    assert.deepEqual(s.net.calls[1]?.body, tc.body);
    s.net.calls[1]?.answer(200, {
      reply_id: "dest-b",
      mode: tc.mode,
      root: tc.body.target_root,
      source_retired: false,
      url: "/s/dest-b",
      job_id: "job-1",
      status: "preparing",
    });
    await flush();
    assert.deepEqual(opened, [], "async admission never navigates the current view");
    assert.deepEqual(toasts, ["js.rail.mig.preparing"]);
    assert.equal(s.dialog.snapshot().open, false);
    assert.equal(s.dialog.snapshot().busy, false);
    assert.equal(s.dialog.snapshot().error, "");
    assert.equal(s.el().open, false);
    assert.equal(s.doc.reloads, 0);
  });
}

test("legacy synchronous Move response keeps open-session navigation", async () => {
  const s = setup();
  const opened: string[] = [];
  const toasts: string[] = [];
  s.dialog.open({
    rid: "lead-a",
    mode: "move",
    workspace: "/w/beta",
    onOpenSession: (u) => opened.push(u),
    toast: (t) => toasts.push(t),
  });
  s.net.calls[0]?.answer(200, previewBody({ move_ready: true, move_blockers: [] }));
  await flush();
  s.press();
  s.tick(1500);
  s.release();
  assert.equal(s.net.calls[1]?.body && (s.net.calls[1]?.body as Record<string, unknown>).mode, "move");
  s.net.calls[1]?.answer(200, { reply_id: "new-b", mode: "move", root: "/w/beta", source_retired: true, url: "/s/new-b" });
  await flush();
  assert.deepEqual(opened, ["/s/new-b"]);
  assert.deepEqual(toasts, []);
  assert.equal(s.dialog.snapshot().open, false);
  assert.equal(s.dialog.snapshot().busy, false);
  assert.equal(s.doc.reloads, 0);
});

test("an async answer after the dialog closed toasts preparing without navigating", async () => {
  const s = setup();
  const opened: string[] = [];
  const toasts: string[] = [];
  s.dialog.open({ rid: "lead-a", mode: "clone", workspace: "/w/beta", onOpenSession: (u) => opened.push(u), toast: (t) => toasts.push(t) });
  s.net.calls[0]?.answer(200, previewBody());
  await flush();
  s.clone().click();
  s.dialog.close();
  s.net.calls[1]?.answer(200, { reply_id: "new-b", mode: "clone", root: "/w/beta", url: "/s/new-b", job_id: "job-1", status: "preparing" });
  await flush();
  assert.deepEqual(opened, []);
  assert.deepEqual(toasts, ["js.rail.mig.preparing"]);
});

test("a 409 refusal keeps the modal open with its banner and clears it on mode change", async () => {
  const s = setup();
  const opened: string[] = [];
  const toasts: string[] = [];
  s.dialog.open({
    rid: "lead-a",
    mode: "move",
    workspace: "/w/beta",
    onOpenSession: (u) => opened.push(u),
    toast: (t) => toasts.push(t),
  });
  s.net.calls[0]?.answer(200, previewBody({ move_ready: true, move_blockers: [] }));
  await flush();
  s.press();
  s.tick(1500);
  s.release();
  s.net.calls[1]?.answer(409, {
    error: "session is not ready",
    ineligible: "",
    blockers: [{ kind: "turn", count: 1, items: ["lead-a"] }],
  });
  await flush();
  let snap = s.dialog.snapshot();
  assert.equal(snap.open, true);
  assert.equal(snap.busy, false);
  assert.equal(snap.error, "session is not ready");
  assert.equal(snap.preview?.moveReady, false);
  assert.deepEqual(snap.preview?.moveBlockers, [{ kind: "turn", count: 1, items: ["lead-a"] }]);
  assert.deepEqual(opened, []);
  assert.deepEqual(toasts, []);
  const msg = s.el().byClass("rdmsg")[0];
  assert.equal(msg?.hidden, false);
  assert.equal(msg?.textContent, "session is not ready");
  const blocker = s.el().all((n) => n.getAttribute("data-kind") === "turn")[0];
  assert.ok(blocker);
  assert.equal(blocker.textContent, "js.rail.mig.turn");
  assert.equal(s.move().disabled, true);

  s.modeBtn(1).click();
  snap = s.dialog.snapshot();
  assert.equal(snap.open, true);
  assert.equal(snap.mode, "clone");
  assert.equal(snap.busy, false);
  assert.equal(snap.error, "");
  assert.equal(s.el().byClass("rdmsg")[0]?.hidden, true);
  assert.equal(s.clone().disabled, false);
  assert.deepEqual(opened, []);
});

function rowHTML(attrs: Record<string, string>): string {
  const parts = Object.entries(attrs).map(([k, v]) => `${k}="${v.replace(/&/g, "&amp;").replace(/"/g, "&quot;")}"`);
  return `<div class="rs" ${parts.join(" ")}></div>`;
}

function abortHTML(attrs: Record<string, string>, text = "Failed"): string {
  const parts = Object.entries(attrs).map(([k, v]) => `${k}="${v.replace(/&/g, "&amp;").replace(/"/g, "&quot;")}"`);
  return `<span data-migration-abort="" ${parts.join(" ")}>${text}</span>`;
}

function placeholderDocument(over: Record<string, string> = {}) {
  const doc = new FakeDocument();
  doc.documentElement.setAttribute("data-migration-placeholder", "1");
  const section = new FakeElement("section");
  section.className = "migstate";
  const attrs: Record<string, string> = {
    id: "migration-state",
    "data-migration-placeholder": "1",
    "data-migration-status": "preparing",
    "data-migration-key": "rail.mig.preparing",
    "data-migration-job": "job-1",
    "data-migration-source": "lead-a",
    "data-migration-destination": "dest-a",
    "data-migration-mode": "clone",
    "data-migration-active": "1",
    ...over,
  };
  for (const [name, value] of Object.entries(attrs)) section.setAttribute(name, value);
  doc.body.appendChild(section);
  return { doc, section };
}

test("preparing destination page follows the SSE lifecycle and reloads index completion once", () => {
  const { doc, section } = placeholderDocument();
  let reloads = 0;
  const toasts: Array<{ text: string; kind: string }> = [];
  const ctl = createMigrationLiveController({
    doc: doc as unknown as Document,
    t: (key) => key,
    toast: (text, opts) => toasts.push({ text, kind: opts.kind }),
    reload: () => { reloads++; },
  });
  assert.equal(ctl.isPlaceholder(), true);

  ctl.railUpdate({
    kind: "full",
    html: rowHTML({
      "data-rid": "dest-a",
      "data-migration-job": "job-1",
      "data-migration-source": "lead-a",
      "data-migration-destination": "dest-a",
      "data-migration-mode": "clone",
      "data-migration-status": "summarizing",
      "data-migration-key": "rail.mig.summarizing",
      "data-migration-active": "1",
    }),
  });
  assert.equal(section.getAttribute("data-migration-status"), "summarizing");
  assert.equal(section.getAttribute("data-migration-key"), "rail.mig.summarizing");
  assert.equal(section.querySelector(".migst")?.textContent, "js.rail.mig.summarizing");
  assert.equal(reloads, 0, "a live status change stays on the preparing page");

  ctl.railUpdate({
    kind: "rows",
    order: ["dest-a"],
    rows: [{
      key: "dest-a",
      html: rowHTML({
        "data-rid": "dest-a",
        "data-migration-job": "job-1",
        "data-migration-destination": "dest-a",
        "data-migration-mode": "clone",
        "data-migration-status": "publishing",
        "data-migration-key": "rail.mig.publishing",
        "data-migration-active": "1",
      }),
    }],
  });
  assert.equal(section.getAttribute("data-migration-status"), "publishing");
  assert.equal(section.querySelector(".migst")?.textContent, "js.rail.mig.publishing");
  assert.equal(reloads, 0);

  ctl.railUpdate({
    kind: "rows",
    order: ["dest-a"],
    rows: [{
      key: "dest-a",
      html: rowHTML({
        "data-rid": "dest-a",
        "data-migration-job": "job-1",
        "data-migration-destination": "dest-a",
        "data-migration-mode": "clone",
        "data-migration-status": "completed",
        "data-migration-key": "rail.mig.completed",
        "data-migration-fallback": "1",
      }),
    }],
  });
  assert.equal(section.getAttribute("data-migration-status"), "completed");
  assert.equal(section.querySelector(".migfb")?.textContent, "js.rail.mig.fallback");
  assert.equal(reloads, 0, "terminal fallback waits for the indexed destination");
  assert.deepEqual(toasts, [{ text: "js.rail.mig.completed · js.rail.mig.fallback", kind: "notice" }]);

  const indexed = rowHTML({
    "data-rid": "dest-a",
    "data-migration-job": "job-1",
    "data-migration-destination": "dest-a",
    "data-migration-mode": "clone",
    "data-migration-status": "completed",
  });
  ctl.railUpdate({ kind: "rows", order: ["dest-a"], rows: [{ key: "dest-a", html: indexed }] });
  assert.equal(reloads, 1, "an indexed destination refreshes the same URL once");
  ctl.railUpdate({ kind: "rows", order: ["dest-a"], rows: [{ key: "dest-a", html: indexed }] });
  assert.equal(reloads, 1, "repeated status updates do not reload twice");
  assert.equal(doc.reloads, 0, "no forced top-level navigation");
});

test("a refreshed placeholder page resumes from server-rendered state and keyed SSE rows", () => {
  const { doc, section } = placeholderDocument({
    "data-migration-status": "summarizing",
    "data-migration-key": "rail.mig.summarizing",
  });
  const state = readPageState(doc as unknown as Document);
  assert.equal(state.present, true);
  assert.equal(state.placeholder, true);
  assert.equal(state.status, "summarizing");
  assert.equal(state.key, "rail.mig.summarizing");
  assert.equal(state.active, true);
  let reloads = 0;
  const ctl = createMigrationLiveController({
    doc: doc as unknown as Document,
    t: (key) => key,
    reload: () => { reloads++; },
  });
  ctl.railUpdate({
    kind: "rows",
    order: ["dest-a"],
    rows: [{
      key: "dest-a",
      html: rowHTML({
        "data-rid": "dest-a",
        "data-migration-job": "job-1",
        "data-migration-destination": "dest-a",
        "data-migration-mode": "clone",
        "data-migration-status": "publishing",
        "data-migration-key": "rail.mig.publishing",
        "data-migration-active": "1",
      }),
    }],
  });
  assert.equal(section.getAttribute("data-migration-status"), "publishing");
  assert.equal(section.querySelector(".migst")?.textContent, "js.rail.mig.publishing");
  assert.equal(reloads, 0);
  assert.equal(readPageState(doc as unknown as Document).status, "publishing");
});

test("live SSE notices fire once for fallback, failure and cancellation", () => {
  const doc = new FakeDocument();
  const toasts: Array<{ text: string; kind: string }> = [];
  const ctl = createMigrationLiveController({
    doc: doc as unknown as Document,
    t: (key) => key,
    toast: (text, opts) => toasts.push({ text, kind: opts.kind }),
  });
  ctl.railUpdate({
    kind: "full",
    html: rowHTML({
      "data-rid": "dest-a",
      "data-migration-job": "job-1",
      "data-migration-destination": "dest-a",
      "data-migration-mode": "clone",
      "data-migration-status": "preparing",
      "data-migration-key": "rail.mig.preparing",
    }),
  });
  assert.deepEqual(toasts, []);
  const done = rowHTML({
    "data-rid": "dest-a",
    "data-migration-job": "job-1",
    "data-migration-destination": "dest-a",
    "data-migration-mode": "clone",
    "data-migration-status": "completed",
    "data-migration-key": "rail.mig.completed",
    "data-migration-fallback": "1",
  });
  ctl.railUpdate({ kind: "rows", order: ["dest-a"], rows: [{ key: "dest-a", html: done }] });
  assert.deepEqual(toasts, [{ text: "js.rail.mig.completed · js.rail.mig.fallback", kind: "notice" }]);
  ctl.railUpdate({ kind: "rows", order: ["dest-a"], rows: [{ key: "dest-a", html: done }] });
  assert.equal(toasts.length, 1, "a repeated terminal update does not re-notify");

  const failed = abortHTML({
    "data-migration-job": "job-2",
    "data-migration-source": "lead-a",
    "data-migration-destination": "dest-b",
    "data-migration-mode": "move",
    "data-migration-status": "failed",
  });
  ctl.railUpdate({ kind: "full", html: failed });
  assert.deepEqual(toasts[1], { text: "js.rail.mig.failed", kind: "warn" });
  ctl.railUpdate({ kind: "full", html: failed });
  assert.equal(toasts.length, 2);

  const canceled = abortHTML({
    "data-migration-job": "job-3",
    "data-migration-source": "lead-a",
    "data-migration-destination": "dest-c",
    "data-migration-mode": "clone",
    "data-migration-status": "canceled",
  }, "Canceled");
  ctl.railUpdate({ kind: "full", html: canceled });
  assert.deepEqual(toasts[2], { text: "js.rail.mig.canceled", kind: "warn" });
  assert.equal(toasts.length, 3);
  ctl.railUpdate({ kind: "full", html: "<div class=\"rws\"></div>" });
  ctl.railUpdate({ kind: "full", html: canceled });
  assert.equal(toasts.length, 3, "clearing and re-rendering a known terminal state stays quiet");
});

test("keyed SSE rail rows merge by order, drop removals and clear on ordinary renders", () => {
  const doc = new FakeDocument();
  const ctl = createMigrationLiveController({ doc: doc as unknown as Document, t: (key) => key });
  ctl.railUpdate({
    kind: "full",
    html: rowHTML({
      "data-rid": "a",
      "data-migration-job": "job-1",
      "data-migration-destination": "dest-a",
      "data-migration-mode": "clone",
      "data-migration-status": "preparing",
      "data-migration-key": "rail.mig.preparing",
    }) + abortHTML({
      "data-migration-job": "job-0",
      "data-migration-destination": "dest-0",
      "data-migration-mode": "clone",
      "data-migration-status": "canceled",
    }, "Canceled"),
  });
  let snap = ctl.snapshot();
  assert.deepEqual(snap?.rows.map((r) => r.rid), ["a"]);
  assert.equal(snap?.aborts.length, 1);

  ctl.railUpdate({
    kind: "rows",
    order: ["b", "a"],
    rows: [
      {
        key: "b",
        html: rowHTML({
          "data-rid": "b",
          "data-migration-job": "job-2",
          "data-migration-destination": "dest-b",
          "data-migration-mode": "move",
          "data-migration-status": "summarizing",
          "data-migration-key": "rail.mig.summarizing",
          "data-migration-active": "1",
        }),
      },
      { key: "a", html: "" },
    ],
  });
  snap = ctl.snapshot();
  assert.deepEqual(snap?.rows.map((r) => r.rid), ["b"]);
  assert.equal(snap?.rows[0]?.status, "summarizing");
  assert.equal(snap?.aborts.length, 1, "abort notices survive keyed row merges");

  ctl.railUpdate({ kind: "full", html: "<div class=\"rws\"></div>" });
  snap = ctl.snapshot();
  assert.deepEqual(snap, { rows: [], aborts: [] });
});

test("a viewed Move source updates in place and shows the destination link on completion", () => {
  const doc = new FakeDocument();
  const section = new FakeElement("section");
  section.className = "migstate";
  for (const [name, value] of Object.entries({
    id: "migration-state",
    "data-migration-status": "preparing",
    "data-migration-key": "rail.mig.preparing",
    "data-migration-job": "job-1",
    "data-migration-source": "lead-a",
    "data-migration-destination": "dest-a",
    "data-migration-mode": "move",
    "data-migration-active": "1",
    "data-migration-for-source": "1",
  })) section.setAttribute(name, value);
  doc.body.appendChild(section);
  let reloads = 0;
  const toasts: Array<{ text: string; kind: string }> = [];
  const ctl = createMigrationLiveController({
    doc: doc as unknown as Document,
    t: (key) => key,
    toast: (text, opts) => toasts.push({ text, kind: opts.kind }),
    reload: () => { reloads++; },
  });
  ctl.railUpdate({
    kind: "full",
    html: rowHTML({
      "data-rid": "lead-a",
      "data-migration-job": "job-1",
      "data-migration-source": "lead-a",
      "data-migration-destination": "dest-a",
      "data-migration-mode": "move",
      "data-migration-status": "summarizing",
      "data-migration-key": "rail.mig.summarizing",
      "data-migration-active": "1",
      "data-migration-for-source": "1",
    }),
  });
  assert.equal(section.getAttribute("data-migration-status"), "summarizing");
  assert.equal(section.getAttribute("data-migration-key"), "rail.mig.summarizing");
  assert.equal(section.querySelector(".migopen"), null);
  assert.equal(reloads, 0);

  ctl.railUpdate({
    kind: "full",
    html: rowHTML({
      "data-rid": "lead-a",
      "data-migration-job": "job-1",
      "data-migration-source": "lead-a",
      "data-migration-destination": "dest-a",
      "data-migration-mode": "move",
      "data-migration-status": "completed",
      "data-migration-key": "rail.mig.moved",
      "data-migration-fallback": "1",
      "data-migration-for-source": "1",
    }),
  });
  assert.equal(section.getAttribute("data-migration-status"), "completed");
  assert.equal(section.getAttribute("data-migration-key"), "rail.mig.moved");
  assert.equal(section.querySelector(".migfb")?.textContent, "js.rail.mig.fallback");
  const open = section.querySelector(".migopen");
  assert.ok(open);
  assert.equal(open.getAttribute("href"), "/s/dest-a");
  assert.equal(open.textContent, "js.rail.mig.open");
  assert.equal(reloads, 0, "the viewed Move source updates in place");
  assert.equal(doc.reloads, 0, "completion never forces navigation");
  assert.deepEqual(toasts, [{ text: "js.rail.mig.moved · js.rail.mig.fallback", kind: "notice" }]);
  assert.equal(doc.body.querySelector("#migration-state"), section, "the section node is kept");
});

test("a Move source opened before admission gets a notice section in its active frame", () => {
  const shell = new FakeDocument();
  const frameDoc = new FakeDocument();
  frameDoc.documentElement.setAttribute("data-rid", "lead-a");
  const grid = new FakeElement("div");
  grid.className = "grid";
  grid.setAttribute("id", "grid");
  const existing = new FakeElement("div");
  grid.appendChild(existing);
  frameDoc.body.appendChild(grid);
  const iframe = new FakeElement("iframe");
  iframe.className = "sframe on";
  Object.assign(iframe, { contentDocument: frameDoc as unknown as Document });
  shell.body.appendChild(iframe);

  const ctl = createMigrationLiveController({
    doc: shell as unknown as Document,
    t: (key) => key,
    reload: () => { throw new Error("viewed Move source must not reload"); },
  });
  ctl.railUpdate({
    kind: "full",
    html: rowHTML({
      "data-rid": "dest-a",
      "data-migration-job": "job-1",
      "data-migration-source": "lead-a",
      "data-migration-destination": "dest-a",
      "data-migration-mode": "move",
      "data-migration-status": "preparing",
      "data-migration-key": "rail.mig.preparing",
      "data-migration-active": "1",
    }),
  });
  const section = frameDoc.querySelector("#migration-state");
  assert.ok(section);
  assert.equal(grid.firstChild, section, "the notice section is inserted at the top of the frame grid");
  assert.equal(section.getAttribute("data-migration-for-source"), "1");
  assert.equal(section.getAttribute("data-migration-status"), "preparing");
  assert.equal(section.getAttribute("data-migration-destination"), "dest-a");
  assert.equal(shell.reloads, 0);
  assert.equal(frameDoc.reloads, 0);

  ctl.railUpdate({
    kind: "full",
    html: rowHTML({
      "data-rid": "dest-a",
      "data-migration-job": "job-1",
      "data-migration-source": "lead-a",
      "data-migration-destination": "dest-a",
      "data-migration-mode": "move",
      "data-migration-status": "completed",
      "data-migration-key": "rail.mig.completed",
      "data-migration-fallback": "1",
    }),
  });
  assert.equal(section.getAttribute("data-migration-status"), "completed");
  assert.equal(section.getAttribute("data-migration-key"), "rail.mig.moved");
  assert.equal(section.querySelector(".migfb")?.textContent, "js.rail.mig.fallback");
  assert.equal(section.querySelector(".migopen")?.getAttribute("href"), "/s/dest-a");
  assert.equal(shell.reloads, 0);
  assert.equal(frameDoc.reloads, 0);
});

test("a stale Move source notice updates in place through cancel, retry and completion", () => {
  const doc = new FakeDocument();
  doc.documentElement.setAttribute("data-rid", "lead-a");
  const section = new FakeElement("section");
  section.className = "migstate";
  for (const [name, value] of Object.entries({
    id: "migration-state",
    "data-migration-status": "canceled",
    "data-migration-key": "rail.mig.canceled",
    "data-migration-job": "job-1",
    "data-migration-source": "lead-a",
    "data-migration-destination": "dest-a",
    "data-migration-mode": "move",
    "data-migration-for-source": "1",
  })) section.setAttribute(name, value);
  doc.body.appendChild(section);
  let reloads = 0;
  const toasts: Array<{ text: string; kind: string }> = [];
  const ctl = createMigrationLiveController({
    doc: doc as unknown as Document,
    t: (key) => key,
    toast: (text, opts) => toasts.push({ text, kind: opts.kind }),
    reload: () => { reloads++; },
  });
  const oldAbort = abortHTML({
    "data-migration-job": "job-1",
    "data-migration-source": "lead-a",
    "data-migration-destination": "dest-a",
    "data-migration-mode": "move",
    "data-migration-status": "canceled",
  }, "Canceled");
  ctl.railUpdate({ kind: "full", html: oldAbort });
  assert.equal(section.getAttribute("data-migration-job"), "job-1");
  assert.equal(section.getAttribute("data-migration-status"), "canceled");
  assert.equal(section.getAttribute("data-migration-destination"), "dest-a");
  assert.equal(section.querySelector(".migopen"), null);
  assert.equal(reloads, 0);

  ctl.railUpdate({
    kind: "full",
    html: rowHTML({
      "data-rid": "lead-a",
      "data-migration-job": "job-2",
      "data-migration-source": "lead-a",
      "data-migration-destination": "dest-b",
      "data-migration-mode": "move",
      "data-migration-status": "summarizing",
      "data-migration-key": "rail.mig.summarizing",
      "data-migration-active": "1",
      "data-migration-for-source": "1",
    }) + oldAbort,
  });
  assert.equal(section.getAttribute("data-migration-job"), "job-2");
  assert.equal(section.getAttribute("data-migration-status"), "summarizing");
  assert.equal(section.getAttribute("data-migration-key"), "rail.mig.summarizing");
  assert.equal(section.getAttribute("data-migration-source"), "lead-a");
  assert.equal(section.getAttribute("data-migration-destination"), "dest-b");
  assert.equal(section.getAttribute("data-migration-mode"), "move");
  assert.equal(section.getAttribute("data-migration-active"), "1");
  assert.equal(section.hasAttribute("data-migration-fallback"), false);
  assert.equal(section.getAttribute("data-migration-for-source"), "1");
  assert.equal(section.querySelector(".migst")?.textContent, "js.rail.mig.summarizing");
  assert.equal(section.querySelector(".migopen"), null);
  assert.equal(reloads, 0, "a retried Move stays in place");
  assert.equal(doc.body.querySelector("#migration-state"), section, "the stale section node is kept");

  ctl.railUpdate({
    kind: "full",
    html: rowHTML({
      "data-rid": "lead-a",
      "data-migration-job": "job-2",
      "data-migration-source": "lead-a",
      "data-migration-destination": "dest-b",
      "data-migration-mode": "move",
      "data-migration-status": "completed",
      "data-migration-key": "rail.mig.moved",
      "data-migration-fallback": "1",
      "data-migration-for-source": "1",
    }) + oldAbort,
  });
  assert.equal(section.getAttribute("data-migration-job"), "job-2");
  assert.equal(section.getAttribute("data-migration-status"), "completed");
  assert.equal(section.getAttribute("data-migration-key"), "rail.mig.moved");
  assert.equal(section.getAttribute("data-migration-destination"), "dest-b");
  assert.equal(section.hasAttribute("data-migration-active"), false);
  assert.equal(section.getAttribute("data-migration-fallback"), "1");
  assert.equal(section.querySelector(".migst")?.textContent, "js.rail.mig.moved");
  assert.equal(section.querySelector(".migfb")?.textContent, "js.rail.mig.fallback");
  const open = section.querySelector(".migopen");
  assert.ok(open);
  assert.equal(open.getAttribute("href"), "/s/dest-b");
  assert.equal(open.textContent, "js.rail.mig.open");
  assert.equal(reloads, 0, "completion updates the viewed source in place");
  assert.equal(doc.reloads, 0);
  assert.deepEqual(toasts, [{ text: "js.rail.mig.moved · js.rail.mig.fallback", kind: "notice" }]);

  ctl.railUpdate({ kind: "full", html: oldAbort });
  assert.equal(section.getAttribute("data-migration-job"), "job-2");
  assert.equal(section.getAttribute("data-migration-status"), "completed");
  assert.equal(section.getAttribute("data-migration-destination"), "dest-b");
  assert.equal(section.querySelector(".migopen")?.getAttribute("href"), "/s/dest-b", "overlay expiry keeps the completed link");
  assert.equal(reloads, 0);
  assert.equal(toasts.length, 1);
});

test("a stale Move source notice in an active frame updates in place through failure, retry and completion", () => {
  const shell = new FakeDocument();
  const frameDoc = new FakeDocument();
  frameDoc.documentElement.setAttribute("data-rid", "lead-a");
  const section = new FakeElement("section");
  section.className = "migstate";
  for (const [name, value] of Object.entries({
    id: "migration-state",
    "data-migration-status": "failed",
    "data-migration-key": "rail.mig.failed",
    "data-migration-job": "job-1",
    "data-migration-source": "lead-a",
    "data-migration-destination": "dest-a",
    "data-migration-mode": "move",
    "data-migration-for-source": "1",
  })) section.setAttribute(name, value);
  frameDoc.body.appendChild(section);
  const iframe = new FakeElement("iframe");
  iframe.className = "sframe on";
  Object.assign(iframe, { contentDocument: frameDoc as unknown as Document });
  shell.body.appendChild(iframe);
  let reloads = 0;
  const ctl = createMigrationLiveController({
    doc: shell as unknown as Document,
    t: (key) => key,
    reload: () => { reloads++; },
  });
  const oldAbort = abortHTML({
    "data-migration-job": "job-1",
    "data-migration-source": "lead-a",
    "data-migration-destination": "dest-a",
    "data-migration-mode": "move",
    "data-migration-status": "failed",
  }, "Failed");
  ctl.railUpdate({ kind: "full", html: oldAbort });
  assert.equal(section.getAttribute("data-migration-job"), "job-1");
  assert.equal(section.getAttribute("data-migration-status"), "failed");
  assert.equal(section.getAttribute("data-migration-destination"), "dest-a");
  assert.equal(reloads, 0);

  ctl.railUpdate({
    kind: "full",
    html: rowHTML({
      "data-rid": "lead-a",
      "data-migration-job": "job-2",
      "data-migration-source": "lead-a",
      "data-migration-destination": "dest-b",
      "data-migration-mode": "move",
      "data-migration-status": "summarizing",
      "data-migration-key": "rail.mig.summarizing",
      "data-migration-active": "1",
      "data-migration-for-source": "1",
    }) + oldAbort,
  });
  assert.equal(section.getAttribute("data-migration-job"), "job-2");
  assert.equal(section.getAttribute("data-migration-status"), "summarizing");
  assert.equal(section.getAttribute("data-migration-key"), "rail.mig.summarizing");
  assert.equal(section.getAttribute("data-migration-destination"), "dest-b");
  assert.equal(section.getAttribute("data-migration-active"), "1");
  assert.equal(section.querySelector(".migopen"), null);
  assert.equal(shell.reloads, 0);
  assert.equal(frameDoc.reloads, 0);
  assert.equal(reloads, 0, "the active frame source updates in place");
  assert.equal(frameDoc.body.querySelector("#migration-state"), section);

  ctl.railUpdate({
    kind: "full",
    html: rowHTML({
      "data-rid": "lead-a",
      "data-migration-job": "job-2",
      "data-migration-source": "lead-a",
      "data-migration-destination": "dest-b",
      "data-migration-mode": "move",
      "data-migration-status": "completed",
      "data-migration-key": "rail.mig.moved",
      "data-migration-for-source": "1",
    }) + oldAbort,
  });
  assert.equal(section.getAttribute("data-migration-job"), "job-2");
  assert.equal(section.getAttribute("data-migration-status"), "completed");
  assert.equal(section.getAttribute("data-migration-key"), "rail.mig.moved");
  assert.equal(section.getAttribute("data-migration-destination"), "dest-b");
  assert.equal(section.hasAttribute("data-migration-fallback"), false);
  assert.equal(section.querySelector(".migopen")?.getAttribute("href"), "/s/dest-b");
  assert.equal(section.querySelector(".migopen")?.textContent, "js.rail.mig.open");
  assert.equal(shell.reloads, 0);
  assert.equal(frameDoc.reloads, 0);
  assert.equal(reloads, 0);

  ctl.railUpdate({ kind: "full", html: oldAbort });
  assert.equal(section.getAttribute("data-migration-job"), "job-2");
  assert.equal(section.getAttribute("data-migration-destination"), "dest-b");
  assert.equal(section.querySelector(".migopen")?.getAttribute("href"), "/s/dest-b");
  assert.equal(reloads, 0);
});

test("an earlier destination fallback notice yields to a retried Move from the same source", () => {
  const doc = new FakeDocument();
  doc.documentElement.setAttribute("data-rid", "lead-a");
  const section = new FakeElement("section");
  section.className = "migstate";
  for (const [name, value] of Object.entries({
    id: "migration-state",
    "data-migration-status": "completed",
    "data-migration-key": "rail.mig.completed",
    "data-migration-fallback": "1",
    "data-migration-job": "job-0",
    "data-migration-source": "lead-old",
    "data-migration-destination": "lead-a",
    "data-migration-mode": "move",
  })) section.setAttribute(name, value);
  doc.body.appendChild(section);
  let reloads = 0;
  const ctl = createMigrationLiveController({
    doc: doc as unknown as Document,
    t: (key) => key,
    reload: () => { reloads++; },
  });
  ctl.railUpdate({
    kind: "full",
    html: rowHTML({
      "data-rid": "dest-b",
      "data-migration-job": "job-2",
      "data-migration-source": "lead-a",
      "data-migration-destination": "dest-b",
      "data-migration-mode": "move",
      "data-migration-status": "summarizing",
      "data-migration-key": "rail.mig.summarizing",
      "data-migration-active": "1",
    }),
  });
  assert.equal(section.getAttribute("data-migration-job"), "job-2");
  assert.equal(section.getAttribute("data-migration-source"), "lead-a");
  assert.equal(section.getAttribute("data-migration-destination"), "dest-b");
  assert.equal(section.getAttribute("data-migration-status"), "summarizing");
  assert.equal(section.getAttribute("data-migration-key"), "rail.mig.summarizing");
  assert.equal(section.getAttribute("data-migration-for-source"), "1");
  assert.equal(section.hasAttribute("data-migration-fallback"), false);
  assert.equal(section.querySelector(".migopen"), null);
  assert.equal(reloads, 0);

  ctl.railUpdate({
    kind: "full",
    html: rowHTML({
      "data-rid": "dest-b",
      "data-migration-job": "job-2",
      "data-migration-source": "lead-a",
      "data-migration-destination": "dest-b",
      "data-migration-mode": "move",
      "data-migration-status": "completed",
      "data-migration-key": "rail.mig.completed",
      "data-migration-fallback": "1",
    }),
  });
  assert.equal(section.getAttribute("data-migration-job"), "job-2");
  assert.equal(section.getAttribute("data-migration-status"), "completed");
  assert.equal(section.getAttribute("data-migration-key"), "rail.mig.moved");
  assert.equal(section.getAttribute("data-migration-destination"), "dest-b");
  assert.equal(section.querySelector(".migopen")?.getAttribute("href"), "/s/dest-b");
  assert.equal(reloads, 0);
});

test("existing placeholder pages stay bound to their original Move job", () => {
  const direct = placeholderDocument({
    "data-migration-status": "preparing",
    "data-migration-key": "rail.mig.preparing",
    "data-migration-job": "job-1",
    "data-migration-source": "lead-a",
    "data-migration-destination": "dest-a",
    "data-migration-mode": "move",
    "data-migration-for-source": "1",
  });
  direct.doc.documentElement.setAttribute("data-rid", "lead-a");
  let directReloads = 0;
  const directCtl = createMigrationLiveController({
    doc: direct.doc as unknown as Document,
    t: (key) => key,
    reload: () => { directReloads++; },
  });
  const retryRow = rowHTML({
    "data-rid": "lead-a",
    "data-migration-job": "job-2",
    "data-migration-source": "lead-a",
    "data-migration-destination": "dest-b",
    "data-migration-mode": "move",
    "data-migration-status": "completed",
    "data-migration-key": "rail.mig.moved",
    "data-migration-for-source": "1",
  });
  directCtl.railUpdate({ kind: "full", html: retryRow });
  assert.equal(direct.section.getAttribute("data-migration-job"), "job-1");
  assert.equal(direct.section.getAttribute("data-migration-destination"), "dest-a");
  assert.equal(direct.section.getAttribute("data-migration-status"), "preparing");
  assert.equal(directReloads, 0);

  const shell = new FakeDocument();
  const frameDoc = new FakeDocument();
  frameDoc.documentElement.setAttribute("data-rid", "lead-a");
  frameDoc.documentElement.setAttribute("data-migration-placeholder", "1");
  const section = new FakeElement("section");
  section.className = "migstate";
  for (const [name, value] of Object.entries({
    id: "migration-state",
    "data-migration-placeholder": "1",
    "data-migration-status": "preparing",
    "data-migration-key": "rail.mig.preparing",
    "data-migration-job": "job-1",
    "data-migration-source": "lead-a",
    "data-migration-destination": "dest-a",
    "data-migration-mode": "move",
    "data-migration-for-source": "1",
  })) section.setAttribute(name, value);
  frameDoc.body.appendChild(section);
  const iframe = new FakeElement("iframe");
  iframe.className = "sframe on";
  Object.assign(iframe, { contentDocument: frameDoc as unknown as Document });
  shell.body.appendChild(iframe);
  let frameReloads = 0;
  const frameCtl = createMigrationLiveController({
    doc: shell as unknown as Document,
    t: (key) => key,
    reload: () => { frameReloads++; },
  });
  frameCtl.railUpdate({ kind: "full", html: retryRow });
  assert.equal(section.getAttribute("data-migration-job"), "job-1");
  assert.equal(section.getAttribute("data-migration-destination"), "dest-a");
  assert.equal(section.getAttribute("data-migration-status"), "preparing");
  assert.equal(frameReloads, 0);
});

test("mount drains queued SSE updates in order and primes existing rail state quietly", () => {
  const queuedDoc = new FakeDocument();
  const toasts: Array<{ content: string; opts?: { kind?: string } }> = [];
  const queuedWin = queuedDoc.defaultView as unknown as {
    WsToast: { show(content: string, opts?: { kind?: string }): void };
    __wsMigUpdates?: Array<{ kind: "full"; html: string }>;
  };
  queuedWin.WsToast = { show(content, opts) { toasts.push({ content, opts }); } };
  queuedWin.__wsMigUpdates = [
    {
      kind: "full",
      html: rowHTML({
        "data-rid": "dest-a",
        "data-migration-job": "job-9",
        "data-migration-destination": "dest-a",
        "data-migration-mode": "clone",
        "data-migration-status": "preparing",
        "data-migration-key": "rail.mig.preparing",
      }),
    },
    {
      kind: "full",
      html: rowHTML({
        "data-rid": "dest-a",
        "data-migration-job": "job-9",
        "data-migration-destination": "dest-a",
        "data-migration-mode": "clone",
        "data-migration-status": "completed",
        "data-migration-key": "rail.mig.completed",
        "data-migration-fallback": "1",
      }),
    },
  ];
  const api = mount(queuedDoc as unknown as Document);
  assert.ok(api);
  assert.deepEqual(queuedWin.__wsMigUpdates, []);
  assert.deepEqual(toasts, [{ content: "js.rail.mig.completed · js.rail.mig.fallback", opts: { kind: "notice" } }]);

  const primedDoc = new FakeDocument();
  const primedToasts: Array<{ content: string; opts?: { kind?: string } }> = [];
  const primedWin = primedDoc.defaultView as unknown as {
    WsToast: { show(content: string, opts?: { kind?: string }): void };
  };
  primedWin.WsToast = { show(content, opts) { primedToasts.push({ content, opts }); } };
  const railRoot = new FakeElement("div");
  railRoot.setAttribute("id", "rail");
  const row = new FakeElement("div");
  row.className = "rs";
  for (const [name, value] of Object.entries({
    "data-rid": "dest-x",
    "data-migration-job": "job-x",
    "data-migration-destination": "dest-x",
    "data-migration-mode": "clone",
    "data-migration-status": "completed",
    "data-migration-key": "rail.mig.completed",
  })) row.setAttribute(name, value);
  railRoot.appendChild(row);
  primedDoc.body.appendChild(railRoot);
  const api2 = mount(primedDoc as unknown as Document);
  assert.ok(api2);
  assert.deepEqual(primedToasts, [], "initial terminal rows are baseline state, not new notices");
  api2.railUpdate?.({
    kind: "full",
    html: rowHTML({
      "data-rid": "dest-x",
      "data-migration-job": "job-x",
      "data-migration-destination": "dest-x",
      "data-migration-mode": "clone",
      "data-migration-status": "completed",
      "data-migration-key": "rail.mig.completed",
    }),
  });
  assert.deepEqual(primedToasts, []);
  api2.railUpdate?.({
    kind: "full",
    html: abortHTML({
      "data-migration-job": "job-y",
      "data-migration-source": "lead-a",
      "data-migration-destination": "dest-y",
      "data-migration-mode": "move",
      "data-migration-status": "failed",
    }),
  });
  assert.deepEqual(primedToasts, [{ content: "js.rail.mig.failed", opts: { kind: "warn" } }]);
});
