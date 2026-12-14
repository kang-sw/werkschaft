// Inline account re-authentication card for a hosted lead session.
//
// A slot sign-in renews a harness account while a session's process keeps the
// credentials it launched with (`credential_stale`), or the harness reports a
// login failure (`failure.kind === "login"`). The card offers the matching
// recovery: refresh the process now while idle, queue the refresh after the
// current turn, interrupt the turn and refresh (the only destructive choice
// while busy), cancel a queued refresh, or open the account settings.
//
// Built as the classic global `window.WsAuthRefresh`; dashboard-leads.js owns
// one controller per page, feeds it every lead state from leadDraw, and resets
// it when the framed page swaps sessions. Drawing runs in the scheduler's write
// phase; nothing polls: the next lead state (head swap or SSE-driven fetch) is
// the only redraw trigger besides the user's own clicks.

import { layoutSchedulerFor, type LayoutScheduler } from "./lib/layout-scheduler.ts";

/** The lead state fields the card reads (GET /agents/:id, POST auth-refresh). */
export interface AuthRefreshState {
  id?: string;
  lead?: boolean;
  is_child?: boolean;
  status?: string;
  compacting?: boolean;
  process?: boolean;
  can_control?: boolean;
  credential_stale?: boolean;
  auth_refresh_queued?: boolean;
  background_tasks?: number;
  backend?: string;
  failure?: { kind?: string; text?: string } | null;
  [key: string]: unknown;
}

export type AuthRefreshMode = "now" | "interrupt" | "queue" | "cancel";
export type AuthRefreshActionId = AuthRefreshMode | "reauth" | "dismiss";

export interface AuthRefreshAction {
  readonly id: AuthRefreshActionId;
  readonly primary: boolean;
  /** Ends the running turn: always asks before it posts. */
  readonly destructive: boolean;
}

export interface AuthRefreshView {
  readonly kind: "queued" | "login" | "stale";
  readonly busy: boolean;
  readonly can: boolean;
  readonly backgroundTasks: number;
  readonly backend: string;
  readonly failureText: string;
  readonly actions: readonly AuthRefreshAction[];
  /** Identity of the situation; a dismissal holds until it changes. */
  readonly key: string;
  /** Identity of everything the card draws; a confirmation holds until it changes. */
  readonly sig: string;
}

function act(id: AuthRefreshActionId, primary = false, destructive = false): AuthRefreshAction {
  return { id, primary, destructive };
}

/**
 * What the card shows for a lead state, or null when it shows nothing. A
 * queued refresh keeps its status and cancel even after a login failure
 * recovers, because the server keeps the queue until cancel or a fresh launch.
 */
export function authRefreshView(st: AuthRefreshState | null | undefined): AuthRefreshView | null {
  if (!st || !st.lead || st.is_child || st.status === "closed" || st.status === "handed_off") return null;
  const queued = st.auth_refresh_queued === true;
  const login = !!st.failure && st.failure.kind === "login";
  const stale = st.credential_stale === true;
  if (!queued && !login && !stale) return null;
  const busy = st.status === "running" || st.compacting === true;
  const can = st.can_control === true;
  const bg = Math.max(0, Math.floor(Number(st.background_tasks) || 0));
  const kind = queued ? "queued" : login ? "login" : "stale";
  const actions: AuthRefreshAction[] = [];
  if (can) {
    if (kind === "queued") {
      if (busy) actions.push(act("interrupt", false, true));
      else actions.push(act("now", true));
      actions.push(act("cancel"));
    } else {
      if (login) actions.push(act("reauth", true));
      if (busy) {
        actions.push(act("queue", !login));
        actions.push(act("interrupt", false, true));
      } else {
        actions.push(act("now", !login));
      }
    }
  }
  if (kind !== "queued") actions.push(act("dismiss"));
  const backend = typeof st.backend === "string" ? st.backend : "";
  const failureText = login && typeof st.failure?.text === "string" ? st.failure.text : "";
  const key = JSON.stringify([String(st.id || ""), kind, backend, failureText, login, stale]);
  const sig = JSON.stringify([key, busy, can, bg]);
  return { kind, busy, can, backgroundTasks: bg, backend, failureText, actions, key, sig };
}

/** Request body for one mode; the count is what the user confirmed. */
export function authRefreshBody(mode: AuthRefreshMode, confirmedBackgroundTasks: number): Record<string, unknown> {
  if (mode === "cancel") return { mode };
  return { mode, confirmed_background_tasks: Math.max(0, Math.floor(confirmedBackgroundTasks) || 0) };
}

/** Whether `id` asks before posting: interrupt always, a refresh while tasks run. */
export function authRefreshNeedsConfirm(view: AuthRefreshView, id: AuthRefreshActionId, process: boolean): boolean {
  if (id === "interrupt") return true;
  if (id === "now") return view.backgroundTasks > 0;
  // A queued refresh on a live process waits; without one it starts at once.
  if (id === "queue") return !process && view.backgroundTasks > 0;
  return false;
}

export type AuthRefreshDone = (status: number, value: AuthRefreshState | null, text: string) => void;

/** Page services the classic glue provides. */
export interface AuthRefreshHost {
  readonly doc: Document;
  /** Element the card is inserted before (the quota card box). */
  anchor(): HTMLElement | null;
  t(key: string, ...args: string[]): string;
  tn(key: string, n: number): string;
  icon(name: string): Element | null;
  /** POST /agents/<page session>/auth-refresh. */
  post(body: Record<string, unknown>, done: AuthRefreshDone): void;
  /** Guard for the page session at call time; false once the page swapped. */
  current(): () => boolean;
  /** Adopt a fresh lead state returned by the route. */
  apply(state: AuthRefreshState): void;
  /** Re-read the lead state after a rejected request. */
  refresh(): void;
  error(status: number, text: string): void;
  openSettings(href: string): void;
  pinned(): boolean;
  queuePin(): void;
}

export interface AuthRefreshController {
  draw(st: AuthRefreshState | null | undefined): void;
  /** Show (undismiss) and focus the card; false when nothing applies. */
  reveal(): boolean;
  /** Forget the session: drop pending draws and in-flight answers. */
  reset(): void;
  dispose(): void;
}

const OWNER = "auth-refresh";

const TITLE: Record<AuthRefreshView["kind"], string> = {
  queued: "js.auth.title.queued",
  login: "js.auth.title.login",
  stale: "js.auth.title.stale",
};

const LABEL: Record<AuthRefreshActionId, string> = {
  now: "js.auth.refresh_now",
  interrupt: "js.auth.interrupt",
  queue: "js.auth.refresh_after_turn",
  cancel: "js.auth.cancel_queue",
  reauth: "js.auth.reauth",
  dismiss: "js.auth.dismiss",
};

export function createAuthRefresh(host: AuthRefreshHost): AuthRefreshController {
  const doc = host.doc;
  let st: AuthRefreshState | null = null;
  let el: HTMLElement | null = null;
  let drawnSig = "";
  let dismissed = "";
  let armed: AuthRefreshActionId | "" = "";
  let armedSig = "";
  let pending: AuthRefreshMode | "" = "";
  let focus = false;
  let gen = 0;
  let seq = 0;
  let disposed = false;

  function scheduler(): LayoutScheduler | null {
    return layoutSchedulerFor(doc.defaultView);
  }

  function schedule(): void {
    if (disposed) return;
    scheduler()?.writePhase(render, { owner: OWNER, key: "card", gen: ++gen });
  }

  function remove(): void {
    if (el) el.remove();
    el = null;
    drawnSig = "";
  }

  function button(id: AuthRefreshActionId | "confirm" | "back", label: string, cls: string, disabled: boolean): HTMLButtonElement {
    const b = doc.createElement("button");
    b.type = "button";
    b.className = "btn " + cls;
    b.setAttribute("data-auth-act", id);
    b.textContent = label;
    b.disabled = disabled;
    return b;
  }

  function confirmText(view: AuthRefreshView, id: AuthRefreshActionId): string {
    const n = view.backgroundTasks;
    if (id === "interrupt") return n > 0 ? host.tn("js.auth.confirm.interrupt_bg", n) : host.t("js.auth.confirm.interrupt");
    return host.tn("js.auth.confirm.bg", n);
  }

  function bodyText(view: AuthRefreshView): string {
    if (view.kind === "queued") return host.t(view.busy ? "js.auth.body.queued_busy" : "js.auth.body.queued_idle");
    if (view.kind === "login") return view.failureText || host.t("js.auth.body.login");
    return host.t("js.auth.body.stale");
  }

  function render(): void {
    if (disposed) return;
    const view = authRefreshView(st);
    const anchor = host.anchor();
    // A dismissal covers one situation; a different one shows again.
    if (dismissed && (!view || dismissed !== view.key)) dismissed = "";
    if (!view || !anchor || !anchor.parentNode || dismissed === view.key) {
      remove();
      focus = false;
      return;
    }
    if (armed && armedSig !== view.sig) armed = "";
    const sig = JSON.stringify([view.sig, armed, pending]);
    if (el && el.isConnected && drawnSig === sig) {
      if (focus) focusCard();
      return;
    }
    const pin = host.pinned();
    const card = doc.createElement("div");
    card.className = "arcard arcard-" + view.kind;
    card.setAttribute("role", "status");
    card.setAttribute("data-auth-card", view.kind);
    card.tabIndex = -1;
    const body = card.appendChild(doc.createElement("div"));
    body.className = "arbody";
    const hd = body.appendChild(doc.createElement("div"));
    hd.className = "arhd";
    const ic = host.icon(view.kind === "queued" ? "clock" : view.kind === "login" ? "x" : "reload");
    if (ic) hd.appendChild(ic);
    const title = hd.appendChild(doc.createElement("b"));
    title.className = "artitle";
    title.textContent = host.t(TITLE[view.kind]);
    const desc = body.appendChild(doc.createElement("div"));
    desc.className = "ardesc";
    desc.textContent = bodyText(view);
    if (view.backgroundTasks > 0 && view.kind !== "login") {
      const bg = body.appendChild(doc.createElement("div"));
      bg.className = "arbg";
      bg.textContent = host.tn("js.auth.bg_note", view.backgroundTasks);
    }
    const acts = card.appendChild(doc.createElement("div"));
    acts.className = "aract";
    if (armed) {
      const ask = body.appendChild(doc.createElement("div"));
      ask.className = "arask";
      ask.setAttribute("role", "alert");
      ask.textContent = confirmText(view, armed);
      const danger = armed === "interrupt";
      acts.appendChild(button("confirm", host.t(danger ? "js.auth.interrupt" : "js.auth.confirm_go"), danger ? "ardanger" : "go", !!pending));
      acts.appendChild(button("back", host.t("js.auth.back"), "armuted", !!pending));
    } else {
      for (const a of view.actions) {
        const cls = a.destructive ? "ardanger" : a.primary ? "go" : a.id === "dismiss" ? "armuted arhide" : "arsoft";
        const busy = !!pending && a.id !== "dismiss" && a.id !== "reauth";
        const b = acts.appendChild(button(a.id, host.t(LABEL[a.id]), cls, busy));
        if (pending && a.id === pending) b.setAttribute("aria-busy", "true");
      }
    }
    if (el && el.isConnected) el.replaceWith(card);
    else anchor.parentNode.insertBefore(card, anchor);
    el = card;
    drawnSig = sig;
    if (focus) focusCard();
    if (pin) host.queuePin();
  }

  function focusCard(): void {
    focus = false;
    if (!el) return;
    const first = el.querySelector<HTMLButtonElement>("button:not(:disabled)");
    (first || el).focus();
  }

  function send(mode: AuthRefreshMode, confirmed: number): void {
    if (pending || disposed) return;
    const live = host.current(), mine = ++seq;
    pending = mode;
    schedule();
    host.post(authRefreshBody(mode, confirmed), (status, value, text) => {
      // A page swap or reset moved on: this answer belongs to another session.
      if (disposed || mine !== seq || !live()) return;
      pending = "";
      armed = "";
      if (status === 200 && value && value.id) host.apply(value);
      else {
        host.error(status, text);
        if (status === 409 || status === 400) host.refresh();
      }
      schedule();
    });
  }

  function click(e: Event): void {
    const t = e.target as Element | null;
    const b = t && t.closest ? t.closest<HTMLButtonElement>("button[data-auth-act]") : null;
    if (!b || b.disabled || !el || !el.contains(b)) return;
    const view = authRefreshView(st);
    if (!view) return;
    const id = b.getAttribute("data-auth-act") || "";
    if (id === "back") { armed = ""; focus = true; schedule(); return; }
    if (id === "confirm") {
      const what = armed;
      if (!what || armedSig !== view.sig || what === "reauth" || what === "dismiss") { armed = ""; schedule(); return; }
      send(what, view.backgroundTasks);
      return;
    }
    if (id === "dismiss") { dismissed = view.key; armed = ""; schedule(); return; }
    if (id === "reauth") {
      const provider = view.backend ? "&provider=" + encodeURIComponent(view.backend) : "";
      host.openSettings("/settings?section=account" + provider);
      return;
    }
    if (id !== "now" && id !== "interrupt" && id !== "queue" && id !== "cancel") return;
    if (!view.actions.some(a => a.id === id)) return;
    if (authRefreshNeedsConfirm(view, id, st?.process !== false)) {
      armed = id;
      armedSig = view.sig;
      focus = true;
      schedule();
      return;
    }
    // Only a confirmation vouches for running background tasks.
    send(id, 0);
  }

  doc.addEventListener("click", click);

  function reset(): void {
    seq++;
    st = null;
    dismissed = armed = armedSig = pending = "";
    focus = false;
    scheduler()?.cancelOwner(OWNER);
    remove();
  }

  return {
    draw(next) {
      st = next || null;
      schedule();
    },
    reveal() {
      if (disposed || !authRefreshView(st)) return false;
      dismissed = "";
      focus = true;
      schedule();
      return true;
    },
    reset,
    dispose() {
      reset();
      disposed = true;
      doc.removeEventListener("click", click);
    },
  };
}
