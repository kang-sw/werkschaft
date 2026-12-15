import { getEventListeners } from "node:events";
import { readFileSync } from "node:fs";
import { Script } from "node:vm";
import test from "node:test";
import assert from "node:assert/strict";
import { createMigrateDialog, mount } from "./rail-session-migrate.ts";
import type { FetchLike, FetchReply, MigrateOpenDetail, RailMigrateApi } from "./rail-session-migrate.ts";
import { EXECUTE_ROUTE, PREVIEW_ROUTE } from "./rail-session-migrate-model.ts";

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

  removeAttribute(k: string): void {
    this.attrs.delete(k);
  }

  remove(): void {
    if (this.parentNode) this.parentNode.childNodes = this.parentNode.childNodes.filter((c) => c !== this);
    this.parentNode = null;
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
  defaultView = Object.assign(new EventTarget(), { wsT: (k: string) => k, WsRailMigrate: undefined as RailMigrateApi | undefined });

  createElement(tag: string): FakeElement {
    return new FakeElement(tag);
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
