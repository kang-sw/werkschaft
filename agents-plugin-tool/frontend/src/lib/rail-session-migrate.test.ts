import test from "node:test";
import assert from "node:assert/strict";
import { createMigrateDialog, mount } from "./rail-session-migrate.ts";
import type { FetchLike, FetchReply, RailMigrateApi } from "./rail-session-migrate.ts";
import { EXECUTE_ROUTE, PREVIEW_ROUTE } from "./rail-session-migrate-model.ts";

class FakeElement {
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
  listeners = new Map<string, Array<(ev: unknown) => void>>();
  private _text = "";

  constructor(tag: string) {
    this.tagName = tag.toUpperCase();
  }

  get classList(): { add(c: string): void; remove(c: string): void; contains(c: string): boolean; toggle(c: string, on?: boolean): boolean } {
    const read = (): string[] => this.className.split(/\s+/).filter(Boolean);
    const write = (cs: string[]): void => {
      this.className = cs.join(" ");
    };
    return {
      add: (c) => {
        if (!read().includes(c)) write([...read(), c]);
      },
      remove: (c) => write(read().filter((x) => x !== c)),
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

  addEventListener(type: string, fn: (ev: unknown) => void): void {
    const list = this.listeners.get(type) ?? [];
    list.push(fn);
    this.listeners.set(type, list);
  }

  dispatch(type: string): void {
    const ev = { type, target: this, preventDefault(): void {} };
    for (const fn of this.listeners.get(type) ?? []) fn(ev);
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

class FakeDocument {
  body = new FakeElement("body");
  defaultView: Record<string, unknown> | null = { wsT: (k: string) => k };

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

function setup() {
  const doc = new FakeDocument();
  const net = fakeFetch();
  const dialog = createMigrateDialog({ doc: doc as unknown as Document, fetch: net.fetch, t: (k) => k });
  const el = (): FakeElement => dialog.element as unknown as FakeElement;
  const goBtn = (): FakeElement => {
    const b = el().byClass("rdrow")[0]?.childNodes[2];
    assert.ok(b);
    return b;
  };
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
  return { doc, net, dialog, el, goBtn, recheckBtn, modeBtn };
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
  assert.equal(s.goBtn().className, "pbtn danger");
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
  s.goBtn().click();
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

test("an unlisted wanted worktree stays unselected with no_target until the user picks", async () => {
  const s = setup();
  s.dialog.open({ rid: "lead-a", mode: "clone", workspace: "/w/beta", worktree: "/w/beta-pending" });
  s.net.calls[0]?.answer(200, previewBody());
  await flush();
  const snap = s.dialog.snapshot();
  assert.deepEqual(snap.selection, { workspace: "/w/beta", worktree: "" });
  assert.equal(snap.root, "");
  assert.deepEqual(snap.gate, { ok: false, reason: "no_target" });
  assert.equal(s.goBtn().disabled, true);
  const wtSel = s.el().byClass("rmig-sel")[1];
  assert.ok(wtSel);
  assert.equal(wtSel.value, "");
  wtSel.value = "/w/beta-wt";
  wtSel.dispatch("change");
  assert.deepEqual(s.dialog.snapshot().gate, { ok: true, reason: "" });
  assert.equal(s.goBtn().disabled, false);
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
