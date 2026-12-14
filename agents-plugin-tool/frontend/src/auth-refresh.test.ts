import assert from "node:assert/strict";
import test from "node:test";
import {
  authRefreshBody,
  authRefreshNeedsConfirm,
  authRefreshView,
  createAuthRefresh,
  type AuthRefreshDone,
  type AuthRefreshHost,
  type AuthRefreshState,
} from "./auth-refresh.ts";
import type { LayoutJob, LayoutPhase, LayoutScheduler, LayoutTicket } from "./lib/layout-scheduler.ts";

class FakeScheduler implements LayoutScheduler {
  readonly reads: Array<{ fn: () => void; job: LayoutJob }> = [];
  readonly writes: Array<{ fn: () => void; job: LayoutJob }> = [];
  readonly cancelledOwners: string[] = [];
  private currentPhase: LayoutPhase = "";
  private maxGen = new Map<string, number>();

  private enqueue(
    queue: Array<{ fn: () => void; job: LayoutJob }>,
    fn: () => void,
    job: LayoutJob,
  ): LayoutTicket {
    const k = `${job.owner}\0${job.key}`;
    const prev = this.maxGen.get(k) ?? -Infinity;
    if (job.gen !== undefined && job.gen < prev) {
      return { queued: false, cancel() {} };
    }
    if (job.gen !== undefined) this.maxGen.set(k, job.gen);
    for (let i = queue.length - 1; i >= 0; i--) {
      const q = queue[i];
      if (q && q.job.owner === job.owner && q.job.key === job.key) {
        queue.splice(i, 1);
      }
    }
    const entry = { fn, job };
    queue.push(entry);
    return {
      queued: true,
      cancel() {
        const idx = queue.indexOf(entry);
        if (idx >= 0) queue.splice(idx, 1);
      },
    };
  }

  readPhase(fn: () => void, job: LayoutJob): LayoutTicket {
    return this.enqueue(this.reads, fn, job);
  }

  writePhase(fn: () => void, job: LayoutJob): LayoutTicket {
    return this.enqueue(this.writes, fn, job);
  }

  cancelOwner(owner: string): void {
    this.cancelledOwners.push(owner);
    for (const q of [this.reads, this.writes]) {
      for (let i = q.length - 1; i >= 0; i--) {
        if (q[i]?.job.owner === owner) q.splice(i, 1);
      }
    }
  }

  phase(): LayoutPhase {
    return this.currentPhase;
  }

  drain(): void {
    for (let guard = 0; guard < 8 && (this.reads.length > 0 || this.writes.length > 0); guard++) {
      const r = this.reads.splice(0, this.reads.length);
      this.currentPhase = "read";
      try {
        for (const item of r) item.fn();
      } finally {
        this.currentPhase = "";
      }
      const w = this.writes.splice(0, this.writes.length);
      this.currentPhase = "write";
      try {
        for (const item of w) item.fn();
      } finally {
        this.currentPhase = "";
      }
    }
  }
}

class FakeElement {
  readonly tagName: string;
  readonly doc: FakeDocument;
  className = "";
  type = "";
  disabled = false;
  tabIndex = 0;
  textContent = "";
  parentNode: FakeElement | null = null;
  readonly children: FakeElement[] = [];
  readonly attrs = new Map<string, string>();
  focusCount = 0;

  constructor(tagName: string, doc: FakeDocument) {
    this.tagName = tagName.toUpperCase();
    this.doc = doc;
  }

  get isConnected(): boolean {
    let cur: FakeElement | null = this;
    while (cur) {
      if (cur === this.doc.root) return true;
      cur = cur.parentNode;
    }
    return false;
  }

  setAttribute(name: string, value: string): void {
    this.attrs.set(name, String(value));
  }

  getAttribute(name: string): string | null {
    return this.attrs.get(name) ?? null;
  }

  appendChild<T extends FakeElement>(child: T): T {
    return this.insertBefore(child, null);
  }

  insertBefore<T extends FakeElement>(child: T, ref: FakeElement | null): T {
    if (child.parentNode) child.remove();
    child.parentNode = this;
    if (!ref) {
      this.children.push(child);
    } else {
      const idx = this.children.indexOf(ref);
      if (idx >= 0) this.children.splice(idx, 0, child);
      else this.children.push(child);
    }
    return child;
  }

  replaceWith(next: FakeElement): void {
    if (!this.parentNode) return;
    const parent = this.parentNode;
    const idx = parent.children.indexOf(this);
    if (idx < 0) return;
    if (next.parentNode) next.remove();
    this.parentNode = null;
    next.parentNode = parent;
    parent.children.splice(idx, 1, next);
  }

  remove(): void {
    if (!this.parentNode) return;
    const idx = this.parentNode.children.indexOf(this);
    if (idx >= 0) this.parentNode.children.splice(idx, 1);
    this.parentNode = null;
  }

  contains(other: FakeElement | null): boolean {
    let cur: FakeElement | null = other;
    while (cur) {
      if (cur === this) return true;
      cur = cur.parentNode;
    }
    return false;
  }

  closest(selector: string): FakeElement | null {
    const m = selector.match(/^([a-z0-9]+)?\[([^\]]+)\]$/i);
    const wantTag = m?.[1]?.toUpperCase();
    const wantAttr = m?.[2];
    let cur: FakeElement | null = this;
    while (cur) {
      if (wantTag && wantAttr && cur.tagName === wantTag && cur.attrs.has(wantAttr)) {
        return cur;
      }
      cur = cur.parentNode;
    }
    return null;
  }

  querySelector(selector: string): FakeElement | null {
    const queue = [...this.children];
    while (queue.length > 0) {
      const cur = queue.shift()!;
      if (selector === "button:not(:disabled)" && cur.tagName === "BUTTON" && !cur.disabled) {
        return cur;
      }
      if (selector.startsWith(".") && cur.className.split(/\s+/).includes(selector.slice(1))) {
        return cur;
      }
      queue.unshift(...cur.children);
    }
    return null;
  }

  querySelectorAll(selector: string): FakeElement[] {
    const out: FakeElement[] = [];
    const walk = (node: FakeElement): void => {
      for (const ch of node.children) {
        if (selector === "button[data-auth-act]" && ch.tagName === "BUTTON" && ch.attrs.has("data-auth-act")) {
          out.push(ch);
        }
        walk(ch);
      }
    };
    walk(this);
    return out;
  }

  focus(): void {
    this.focusCount++;
    this.doc.activeElement = this;
  }
}

class FakeDocument {
  readonly scheduler = new FakeScheduler();
  readonly defaultView = { wsLayoutScheduler: this.scheduler };
  readonly root: FakeElement;
  readonly listeners = new Map<string, Set<(e: Event) => void>>();
  activeElement: FakeElement | null = null;
  createdCount = 0;

  constructor() {
    this.root = new FakeElement("div", this);
  }

  createElement(tag: string): FakeElement {
    this.createdCount++;
    return new FakeElement(tag, this);
  }

  addEventListener(type: string, fn: (e: Event) => void): void {
    let set = this.listeners.get(type);
    if (!set) {
      set = new Set();
      this.listeners.set(type, set);
    }
    set.add(fn);
  }

  removeEventListener(type: string, fn: (e: Event) => void): void {
    this.listeners.get(type)?.delete(fn);
  }

  click(target: FakeElement): void {
    const event = { target } as unknown as Event;
    for (const fn of [...(this.listeners.get("click") ?? [])]) {
      fn(event);
    }
  }
}

function createFixture(opts: { pinned?: boolean; live?: boolean; attachAnchor?: boolean } = {}) {
  const doc = new FakeDocument();
  const convo = doc.createElement("div");
  doc.root.appendChild(convo);
  const qcbox = doc.createElement("div");
  if (opts.attachAnchor !== false) convo.appendChild(qcbox);

  let anchorEl: FakeElement | null = qcbox;
  let live = opts.live !== false;
  let isPinned = !!opts.pinned;
  let pinCalls = 0;
  const posts: Array<{ body: Record<string, unknown>; done: AuthRefreshDone }> = [];
  const applied: AuthRefreshState[] = [];
  const errors: Array<{ status: number; text: string }> = [];
  const settingsOpened: string[] = [];
  const readPhasesSeen: LayoutPhase[] = [];
  let refreshCount = 0;

  const host: AuthRefreshHost = {
    doc: doc as unknown as Document,
    anchor() {
      readPhasesSeen.push(doc.scheduler.phase());
      return anchorEl as unknown as HTMLElement | null;
    },
    t(key, ...args) {
      return args.length ? `${key}(${args.join(",")})` : key;
    },
    wsTn(key, n) {
      return `${key}#${n}`;
    },
    icon(name) {
      const span = doc.createElement("span");
      span.setAttribute("data-icon", name);
      return span as unknown as Element;
    },
    post(body, done) {
      posts.push({ body, done });
    },
    current() {
      return () => live;
    },
    apply(st) {
      applied.push(st);
    },
    refresh() {
      refreshCount++;
    },
    error(status, text) {
      errors.push({ status, text });
    },
    openSettings(href) {
      settingsOpened.push(href);
    },
    pinned() {
      readPhasesSeen.push(doc.scheduler.phase());
      return isPinned;
    },
    queuePin() {
      pinCalls++;
    },
  };

  const ctl = createAuthRefresh(host);
  return {
    doc,
    convo,
    qcbox,
    ctl,
    posts,
    applied,
    errors,
    settingsOpened,
    readPhasesSeen,
    get refreshCount() {
      return refreshCount;
    },
    get pinCalls() {
      return pinCalls;
    },
    setAnchor(el: FakeElement | null) {
      anchorEl = el;
    },
    setLive(next: boolean) {
      live = next;
    },
    setPinned(next: boolean) {
      isPinned = next;
    },
    card(): FakeElement | null {
      return convo.querySelector(".arcard");
    },
    button(act: string): FakeElement | null {
      return this.card()?.querySelectorAll("button[data-auth-act]").find((b) => b.getAttribute("data-auth-act") === act) ?? null;
    },
    clickAct(act: string): void {
      const btn = this.button(act);
      assert.ok(btn, `expected button[data-auth-act="${act}"]`);
      doc.click(btn);
    },
  };
}

function leadState(over: Partial<AuthRefreshState> = {}): AuthRefreshState {
  return {
    id: "lead-1",
    lead: true,
    is_child: false,
    status: "idle",
    compacting: false,
    process: true,
    can_control: true,
    credential_stale: true,
    auth_refresh_queued: false,
    background_tasks: 0,
    backend: "claude",
    failure: null,
    ...over,
  };
}

test("authRefreshView gates eligibility across roles, statuses, backends and triggers", () => {
  assert.equal(authRefreshView(null), null);
  assert.equal(authRefreshView(undefined), null);
  assert.equal(authRefreshView(leadState({ lead: false })), null);
  assert.equal(authRefreshView(leadState({ is_child: true })), null);
  assert.equal(authRefreshView(leadState({ status: "closed" })), null);
  assert.equal(authRefreshView(leadState({ status: "handed_off" })), null);
  assert.equal(authRefreshView(leadState({ can_control: false })), null);
  assert.equal(authRefreshView(leadState({ backend: "werk" })), null);
  assert.equal(authRefreshView(leadState({ backend: "unknown" })), null);
  assert.equal(authRefreshView(leadState({ backend: "" })), null);
  assert.equal(authRefreshView(leadState({ credential_stale: false, failure: { kind: "error", text: "boom" } })), null);

  for (const backend of ["claude", "codex", "agy", "pi-rpc", " claude "]) {
    const v = authRefreshView(leadState({ backend }));
    assert.ok(v, `expected ${backend} to be eligible`);
    assert.equal(v.backend, backend.trim());
  }

  const staleIdle = authRefreshView(leadState({ background_tasks: -3.7 }))!;
  assert.equal(staleIdle.kind, "stale");
  assert.equal(staleIdle.busy, false);
  assert.equal(staleIdle.backgroundTasks, 0);
  assert.deepEqual(staleIdle.actions, [
    { id: "now", primary: true, destructive: false },
    { id: "dismiss", primary: false, destructive: false },
  ]);

  const staleRunning = authRefreshView(leadState({ status: "running", background_tasks: 2.9 }))!;
  assert.equal(staleRunning.busy, true);
  assert.equal(staleRunning.backgroundTasks, 2);
  assert.equal(staleRunning.key, staleIdle.key);
  assert.notEqual(staleRunning.sig, staleIdle.sig);
  assert.deepEqual(staleRunning.actions, [
    { id: "queue", primary: true, destructive: false },
    { id: "interrupt", primary: false, destructive: true },
    { id: "dismiss", primary: false, destructive: false },
  ]);

  const compacting = authRefreshView(leadState({ status: "idle", compacting: true }))!;
  assert.equal(compacting.busy, true);

  const loginOnly = authRefreshView(
    leadState({ credential_stale: false, failure: { kind: "login", text: "OAuth expired" } }),
  )!;
  assert.equal(loginOnly.kind, "login");
  assert.equal(loginOnly.failureText, "OAuth expired");
  assert.deepEqual(loginOnly.actions, [
    { id: "reauth", primary: true, destructive: false },
    { id: "now", primary: false, destructive: false },
    { id: "dismiss", primary: false, destructive: false },
  ]);

  const loginAndStale = authRefreshView(
    leadState({ credential_stale: true, failure: { kind: "login", text: "Login required" } }),
  )!;
  assert.equal(loginAndStale.kind, "login");
  assert.deepEqual(loginAndStale.actions, [
    { id: "now", primary: true, destructive: false },
    { id: "reauth", primary: false, destructive: false },
    { id: "dismiss", primary: false, destructive: false },
  ]);

  const loginBusy = authRefreshView(
    leadState({ status: "running", credential_stale: false, failure: { kind: "login", text: "expired" } }),
  )!;
  assert.deepEqual(loginBusy.actions, [
    { id: "queue", primary: true, destructive: false },
    { id: "reauth", primary: false, destructive: false },
    { id: "interrupt", primary: false, destructive: true },
    { id: "dismiss", primary: false, destructive: false },
  ]);

  const queuedBusy = authRefreshView(
    leadState({
      status: "running",
      auth_refresh_queued: true,
      credential_stale: false,
      failure: { kind: "login", text: "expired" },
    }),
  )!;
  assert.equal(queuedBusy.kind, "queued");
  assert.deepEqual(queuedBusy.actions, [
    { id: "reauth", primary: false, destructive: false },
    { id: "interrupt", primary: false, destructive: true },
    { id: "cancel", primary: false, destructive: false },
  ]);

  const queuedIdle = authRefreshView(leadState({ auth_refresh_queued: true, credential_stale: false }))!;
  assert.equal(queuedIdle.kind, "queued");
  assert.deepEqual(queuedIdle.actions, [
    { id: "now", primary: true, destructive: false },
    { id: "cancel", primary: false, destructive: false },
  ]);
});

test("authRefreshBody and authRefreshNeedsConfirm enforce safety gating", () => {
  assert.deepEqual(authRefreshBody("cancel", 4), { mode: "cancel" });
  assert.deepEqual(authRefreshBody("now", 3), { mode: "now", confirmed_background_tasks: 3 });
  assert.deepEqual(authRefreshBody("interrupt", -2), { mode: "interrupt", confirmed_background_tasks: 0 });
  assert.deepEqual(authRefreshBody("queue", Number.NaN), { mode: "queue", confirmed_background_tasks: 0 });

  const idleNoBg = authRefreshView(leadState({ background_tasks: 0 }))!;
  const idleWithBg = authRefreshView(leadState({ background_tasks: 2 }))!;
  const busyWithBg = authRefreshView(leadState({ status: "running", background_tasks: 2 }))!;

  assert.equal(authRefreshNeedsConfirm(idleNoBg, "now", true), false);
  assert.equal(authRefreshNeedsConfirm(idleWithBg, "now", true), true);
  assert.equal(authRefreshNeedsConfirm(busyWithBg, "interrupt", true), true);
  assert.equal(authRefreshNeedsConfirm(authRefreshView(leadState({ status: "running" }))!, "interrupt", true), true);
  assert.equal(authRefreshNeedsConfirm(busyWithBg, "queue", true), false);
  assert.equal(authRefreshNeedsConfirm(busyWithBg, "queue", false), true);
  assert.equal(authRefreshNeedsConfirm(busyWithBg, "cancel", false), false);
  assert.equal(authRefreshNeedsConfirm(busyWithBg, "reauth", false), false);
  assert.equal(authRefreshNeedsConfirm(busyWithBg, "dismiss", false), false);
});

test("createAuthRefresh renders in write phase before #qcbox, preserves DOM on identical sig, and pins scroll", () => {
  const f = createFixture({ pinned: true });
  const beforeDrawCreated = f.doc.createdCount;
  f.ctl.draw(leadState({ background_tasks: 2 }));

  // Nothing is created synchronously before the scheduler drains.
  assert.equal(f.doc.createdCount, beforeDrawCreated);
  assert.equal(f.card(), null);

  f.doc.scheduler.drain();
  assert.deepEqual(f.readPhasesSeen, ["read", "read"]);
  assert.equal(f.pinCalls, 1);

  const card = f.card()!;
  assert.ok(card);
  assert.equal(card.className, "arcard arcard-stale");
  assert.equal(card.getAttribute("role"), "status");
  assert.equal(card.getAttribute("data-auth-card"), "stale");
  assert.equal(card.tabIndex, -1);
  assert.equal(f.convo.children[0], card);
  assert.equal(f.convo.children[1], f.qcbox);
  assert.equal(card.querySelector(".artitle")?.textContent, "js.auth.title.stale");
  assert.equal(card.querySelector(".ardesc")?.textContent, "js.auth.body.stale");
  assert.equal(card.querySelector(".arbg")?.textContent, "js.auth.bg_note#2");
  assert.equal(f.doc.activeElement, null, "passive draw must not steal focus");

  // Re-drawing with an identical signature keeps the mounted element intact.
  f.ctl.draw(leadState({ background_tasks: 2 }));
  f.doc.scheduler.drain();
  assert.equal(f.card(), card);
  assert.equal(f.pinCalls, 1);

  // Login + stale renders combined copy and omits .arbg note.
  f.ctl.draw(leadState({ background_tasks: 2, failure: { kind: "login", text: "Token revoked." } }));
  f.doc.scheduler.drain();
  const loginCard = f.card()!;
  assert.equal(loginCard.className, "arcard arcard-login");
  assert.equal(loginCard.querySelector(".ardesc")?.textContent, "Token revoked. js.auth.body.stale");
  assert.equal(loginCard.querySelector(".arbg"), null);

  // Werk or clean state removes the card cleanly and suppresses reveal().
  f.ctl.draw(leadState({ backend: "werk" }));
  f.doc.scheduler.drain();
  assert.equal(f.card(), null);
  assert.equal(f.ctl.reveal(), false);

  f.ctl.draw(leadState({ backend: "codex" }));
  f.doc.scheduler.drain();
  assert.ok(f.card());
  f.ctl.draw(leadState({ backend: "codex", credential_stale: false, failure: null }));
  f.doc.scheduler.drain();
  assert.equal(f.card(), null);
  assert.equal(f.ctl.reveal(), false);
});

test("dismissal holds across status/bg changes for same key, reappears on new key or reveal(), and reveal() focuses", () => {
  const f = createFixture();
  f.ctl.draw(leadState());
  f.doc.scheduler.drain();
  assert.ok(f.card());

  // Click dismiss: card hides and stays hidden when status/bg change within the same situation key.
  f.clickAct("dismiss");
  f.doc.scheduler.drain();
  assert.equal(f.card(), null);

  f.ctl.draw(leadState({ status: "running", background_tasks: 3 }));
  f.doc.scheduler.drain();
  assert.equal(f.card(), null);

  // reveal() un-dismisses, draws, and focuses the first non-disabled action button.
  assert.equal(f.ctl.reveal(), true);
  f.doc.scheduler.drain();
  const firstBtn = f.button("queue")!;
  assert.ok(firstBtn);
  assert.equal(f.doc.activeElement, firstBtn);
  assert.equal(firstBtn.focusCount, 1);

  // Dismiss again, then transition to a different key (login failure) -> card reappears automatically.
  f.clickAct("dismiss");
  f.doc.scheduler.drain();
  assert.equal(f.card(), null);

  f.ctl.draw(leadState({ failure: { kind: "login", text: "Expired" } }));
  f.doc.scheduler.drain();
  assert.ok(f.card());
  assert.equal(f.card()!.getAttribute("data-auth-card"), "login");

  // Detaching the anchor prevents reveal() and removes the card on the next draw.
  f.qcbox.remove();
  assert.equal(f.ctl.reveal(), false);
  f.ctl.draw(leadState({ failure: { kind: "login", text: "Expired" } }));
  f.doc.scheduler.drain();
  assert.equal(f.card(), null);
});

test("reveal() falls back to focusing the card element when every button is disabled", () => {
  const f = createFixture();
  f.ctl.draw(leadState());
  f.doc.scheduler.drain();

  f.clickAct("now");
  f.doc.scheduler.drain();
  assert.equal(f.posts.length, 1);
  // While pending, simulate all rendered buttons being disabled and call reveal().
  for (const btn of f.card()!.querySelectorAll("button[data-auth-act]")) {
    btn.disabled = true;
  }
  assert.equal(f.ctl.reveal(), true);
  f.doc.scheduler.drain();
  assert.equal(f.doc.activeElement, f.card());
});

test("idle refresh, background-task confirmation, queued cancel, interrupt, and reauth actions", () => {
  const f = createFixture();
  f.ctl.draw(leadState({ background_tasks: 2, backend: "pi-rpc" }));
  f.doc.scheduler.drain();

  // First click on "now" with background tasks arms confirmation instead of posting.
  f.clickAct("now");
  f.doc.scheduler.drain();
  assert.equal(f.posts.length, 0);
  const ask = f.card()!.querySelector(".arask")!;
  assert.ok(ask);
  assert.equal(ask.getAttribute("role"), "alert");
  assert.equal(ask.textContent, "js.auth.confirm.bg#2");
  assert.equal(f.doc.activeElement, f.button("confirm"));

  // Back returns to normal actions and restores focus without posting.
  f.clickAct("back");
  f.doc.scheduler.drain();
  assert.equal(f.posts.length, 0);
  assert.ok(f.button("now"));
  assert.equal(f.doc.activeElement, f.button("now"));

  // Re-arm and confirm: posts confirmed_background_tasks: 2, marks aria-busy, and applies 200 response.
  f.clickAct("now");
  f.doc.scheduler.drain();
  f.clickAct("confirm");
  f.doc.scheduler.drain();
  assert.equal(f.posts.length, 1);
  assert.deepEqual(f.posts[0]!.body, { mode: "now", confirmed_background_tasks: 2 });
  assert.equal(f.button("confirm")?.getAttribute("aria-busy"), null);

  // Verify aria-busy when direct action posts without confirmation.
  f.posts[0]!.done(200, leadState({ credential_stale: false }), "");
  f.doc.scheduler.drain();
  assert.equal(f.applied.length, 1);

  // Busy turn with live process: "queue" posts immediately without confirmation even with bg tasks.
  f.ctl.draw(leadState({ backend: "pi-rpc", status: "running", process: true, background_tasks: 2, failure: { kind: "login", text: "bad" } }));
  f.doc.scheduler.drain();
  f.clickAct("queue");
  f.doc.scheduler.drain();
  assert.equal(f.posts.length, 2);
  assert.deepEqual(f.posts[1]!.body, { mode: "queue", confirmed_background_tasks: 0 });
  assert.equal(f.button("queue")?.getAttribute("aria-busy"), "true");
  assert.equal(f.button("queue")?.disabled, true);
  assert.equal(f.button("interrupt")?.disabled, true);
  assert.equal(f.button("reauth")?.disabled, false);
  assert.equal(f.button("dismiss")?.disabled, false);

  // Reauth opens account settings with encoded provider even while queue is pending.
  f.clickAct("reauth");
  assert.deepEqual(f.settingsOpened, ["/settings?section=account&provider=pi-rpc"]);

  // Queued state renders cancel and posts { mode: "cancel" }.
  f.posts[1]!.done(200, leadState({ status: "running", auth_refresh_queued: true, credential_stale: false }), "");
  f.ctl.draw(leadState({ status: "running", auth_refresh_queued: true, credential_stale: false }));
  f.doc.scheduler.drain();
  assert.equal(f.card()!.getAttribute("data-auth-card"), "queued");
  assert.equal(f.card()!.querySelector(".ardesc")?.textContent, "js.auth.body.queued_busy");

  f.clickAct("cancel");
  f.doc.scheduler.drain();
  assert.equal(f.posts.length, 3);
  assert.deepEqual(f.posts[2]!.body, { mode: "cancel" });
  f.posts[2]!.done(200, leadState({ status: "running", auth_refresh_queued: false, credential_stale: true }), "");
  f.ctl.draw(leadState({ status: "running", auth_refresh_queued: false, credential_stale: true }));
  f.doc.scheduler.drain();

  // Interrupt always asks (uses interrupt_bg when bg > 0, plain interrupt when bg === 0).
  f.ctl.draw(leadState({ status: "running", process: true, background_tasks: 2 }));
  f.doc.scheduler.drain();
  f.clickAct("interrupt");
  f.doc.scheduler.drain();
  assert.equal(f.posts.length, 3);
  assert.equal(f.card()!.querySelector(".arask")?.textContent, "js.auth.confirm.interrupt_bg#2");
  f.clickAct("confirm");
  f.doc.scheduler.drain();
  assert.equal(f.posts.length, 4);
  assert.deepEqual(f.posts[3]!.body, { mode: "interrupt", confirmed_background_tasks: 2 });
  f.posts[3]!.done(200, leadState({ status: "idle", credential_stale: false }), "");

  f.ctl.draw(leadState({ status: "running", process: true, background_tasks: 0 }));
  f.doc.scheduler.drain();
  f.clickAct("interrupt");
  f.doc.scheduler.drain();
  assert.equal(f.posts.length, 4);
  assert.equal(f.card()!.querySelector(".arask")?.textContent, "js.auth.confirm.interrupt");
  f.clickAct("confirm");
  f.doc.scheduler.drain();
  assert.equal(f.posts.length, 5);
  assert.deepEqual(f.posts[4]!.body, { mode: "interrupt", confirmed_background_tasks: 0 });
  f.posts[4]!.done(200, leadState({ status: "idle", credential_stale: false }), "");

  // When process === false and bg > 0, "queue" also requires confirmation before posting.
  f.ctl.draw(leadState({ status: "running", process: false, background_tasks: 1 }));
  f.doc.scheduler.drain();
  f.clickAct("queue");
  f.doc.scheduler.drain();
  assert.equal(f.posts.length, 5);
  assert.equal(f.card()!.querySelector(".arask")?.textContent, "js.auth.confirm.bg#1");
});

test("armed confirmation disarms when view sig changes and error statuses trigger refresh only on 400/409", () => {
  const f = createFixture();
  f.ctl.draw(leadState({ status: "running", background_tasks: 1 }));
  f.doc.scheduler.drain();

  f.clickAct("interrupt");
  f.doc.scheduler.drain();
  assert.ok(f.button("confirm"));

  // Changing background_tasks invalidates view.sig and disarms the stale confirmation.
  f.ctl.draw(leadState({ status: "running", background_tasks: 2 }));
  f.doc.scheduler.drain();
  assert.equal(f.button("confirm"), null);
  assert.ok(f.button("interrupt"));

  // Trigger a direct post on idle 0-bg state and verify 409 / 400 / 500 handling.
  f.ctl.draw(leadState({ status: "idle", background_tasks: 0 }));
  f.doc.scheduler.drain();
  f.clickAct("now");
  f.doc.scheduler.drain();
  assert.equal(f.posts.length, 1);
  f.posts[0]!.done(409, null, "conflict");
  f.doc.scheduler.drain();
  assert.deepEqual(f.errors, [{ status: 409, text: "conflict" }]);
  assert.equal(f.refreshCount, 1);

  f.clickAct("now");
  f.doc.scheduler.drain();
  assert.equal(f.posts.length, 2);
  f.posts[1]!.done(400, null, "bad");
  f.doc.scheduler.drain();
  assert.equal(f.refreshCount, 2);

  f.clickAct("now");
  f.doc.scheduler.drain();
  assert.equal(f.posts.length, 3);
  f.posts[2]!.done(500, null, "internal");
  f.doc.scheduler.drain();
  assert.deepEqual(f.errors, [
    { status: 409, text: "conflict" },
    { status: 400, text: "bad" },
    { status: 500, text: "internal" },
  ]);
  assert.equal(f.refreshCount, 2, "500 must not trigger host.refresh()");
});

test("session reset, stale current() guard, and dispose lifecycle drop pending work and ignore late replies", () => {
  const f = createFixture();
  f.ctl.draw(leadState());
  f.doc.scheduler.drain();
  assert.ok(f.card());

  // Start an in-flight post, then reset() before it settles.
  f.clickAct("now");
  f.doc.scheduler.drain();
  assert.equal(f.posts.length, 1);

  f.ctl.reset();
  assert.equal(f.card(), null);
  assert.ok(f.doc.scheduler.cancelledOwners.includes("auth-refresh"));

  // Late response after reset() is ignored.
  f.posts[0]!.done(200, leadState({ credential_stale: false }), "");
  assert.equal(f.applied.length, 0);
  assert.equal(f.errors.length, 0);

  // Start another post, then simulate session swap via current()() === false.
  f.ctl.draw(leadState({ id: "lead-2" }));
  f.doc.scheduler.drain();
  f.clickAct("now");
  f.doc.scheduler.drain();
  assert.equal(f.posts.length, 2);
  f.setLive(false);
  f.posts[1]!.done(400, null, "swapped");
  assert.equal(f.errors.length, 0);
  assert.equal(f.refreshCount, 0);

  // dispose() detaches click listeners and permanently suppresses draw/reveal.
  f.setLive(true);
  f.ctl.draw(leadState({ id: "lead-3" }));
  f.doc.scheduler.drain();
  assert.ok(f.card());
  assert.equal(f.doc.listeners.get("click")?.size, 1);

  f.ctl.dispose();
  assert.equal(f.card(), null);
  assert.equal(f.doc.listeners.get("click")?.size, 0);
  assert.equal(f.ctl.reveal(), false);
  f.ctl.draw(leadState({ id: "lead-4" }));
  f.doc.scheduler.drain();
  assert.equal(f.card(), null);
});
