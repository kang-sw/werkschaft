// The global Insights page (/insights, insights.tmpl). It draws every view
// from the daemon's RAM-only /api/insights/overview and patches the page by
// key (lib/insights/vdom.ts), so changing the range, role or workspace
// rewrites only what moved. It runs no timer or animation frame while idle:
// work happens on a user action, a fetch answer, one bounded re-fetch while
// the daemon reports project data still refreshing, and a re-fetch when the
// tab returns after a long absence. In the iframe shell it owns its header
// and follows the shell's theme and rail width.

import { render } from "./lib/insights/vdom.ts";
import { view } from "./lib/insights/view.ts";
import type { ViewState } from "./lib/insights/view.ts";
import { createFormat, makeTranslate } from "./lib/insights/format.ts";
import { nextQuery, parseControl, shellMessage } from "./lib/insights/controller.ts";
import type { Overview } from "./lib/insights/types.ts";

declare global {
  interface Window {
    wsI18n?: { lang: string; t: Record<string, string> };
  }
}

const PENDING_RETRY_MS = 3000;
const PENDING_RETRY_MAX = 10;
const STALE_MS = 5 * 60 * 1000;

const root = document.getElementById("insights");
if (root) start(root);

function start(root: HTMLElement): void {
  const i18n = window.wsI18n ?? { lang: document.documentElement.lang || "en", t: {} };
  const t = makeTranslate(i18n.t);
  let fmt = createFormat(i18n.lang);
  let zone = "";
  const state: ViewState = { tab: "insights", range: "7d", role: "all", workspace: "", data: null, loading: true, error: false };
  let seq = 0;
  let inflight: AbortController | null = null;
  let fetchedAt = 0;
  let pendingTimer = 0;
  let pendingTries = 0;
  let busy = "";

  root.textContent = "";
  const draw = (): void => {
    render(document, root, view(state, t, fmt));
    const next = String(state.loading);
    if (next !== busy) {
      busy = next;
      root.setAttribute("aria-busy", next);
    }
  };

  const load = async (fromPending = false): Promise<void> => {
    if (!fromPending) pendingTries = 0;
    if (pendingTimer) {
      clearTimeout(pendingTimer);
      pendingTimer = 0;
    }
    inflight?.abort();
    const ctrl = new AbortController();
    inflight = ctrl;
    const mine = ++seq;
    state.loading = true;
    draw();
    try {
      const res = await fetch("/api/insights/overview?" + nextQuery(state), { signal: ctrl.signal, credentials: "same-origin", headers: { Accept: "application/json" } });
      if (!res.ok) throw new Error("HTTP " + res.status);
      const data = (await res.json()) as Overview;
      if (mine !== seq) return;
      if (data.timezone && data.timezone !== zone) {
        zone = data.timezone;
        fmt = createFormat(i18n.lang, zone);
      }
      state.data = data;
      state.error = false;
      fetchedAt = Date.now();
      if (data.refresh_pending && pendingTries < PENDING_RETRY_MAX) {
        pendingTries++;
        pendingTimer = window.setTimeout(() => {
          pendingTimer = 0;
          void load(true);
        }, PENDING_RETRY_MS);
      }
    } catch (err) {
      if (mine !== seq || (err instanceof DOMException && err.name === "AbortError")) return;
      state.error = true;
    } finally {
      if (mine === seq) {
        inflight = null;
        state.loading = false;
        draw();
      }
    }
  };

  const act = (name: string, value: string): void => {
    const change = parseControl(name, value);
    if (!change) return;
    if (change.kind === "retry") {
      void load();
      return;
    }
    if (change.kind === "tab") {
      if (state.tab === change.tab) return;
      state.tab = change.tab;
      draw();
      return;
    }
    if (change.kind === "range") {
      if (state.range === change.range) return;
      state.range = change.range;
    } else if (change.kind === "role") {
      if (state.role === change.role) return;
      state.role = change.role;
    } else {
      if (state.workspace === change.workspace) return;
      state.workspace = change.workspace;
    }
    void load();
  };

  root.addEventListener("click", (e) => {
    const el = (e.target as Element | null)?.closest?.("[data-act]");
    if (!el || !root.contains(el) || el.tagName === "SELECT") return;
    act(el.getAttribute("data-act") ?? "", el.getAttribute("data-v") ?? "");
  });
  root.addEventListener("keydown", (e) => {
    const el = e.target as Element | null;
    if (!el || (e.key !== "Enter" && e.key !== " ") || el.tagName !== "TR") return;
    e.preventDefault();
    act(el.getAttribute("data-act") ?? "", el.getAttribute("data-v") ?? "");
  });
  root.addEventListener("change", (e) => {
    const el = e.target as HTMLSelectElement | null;
    if (el && el.tagName === "SELECT" && el.getAttribute("data-act") === "ws") act("ws", el.value);
  });
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible" && !inflight && fetchedAt > 0 && Date.now() - fetchedAt > STALE_MS) void load();
  });

  // Shell: hand over the header (null head html) so the shell shows the
  // frame at once, follow its theme and rail width, report presses so its
  // popovers close.
  const framed = window.parent !== window;
  const post = (kind: string, m: Record<string, unknown> = {}): void => {
    if (!framed) return;
    try {
      window.parent.postMessage({ ...m, wsShell: kind }, location.origin);
    } catch {
      /* the shell left */
    }
  };
  window.addEventListener("message", (e) => {
    if (e.origin !== location.origin || e.source !== window.parent) return;
    const m = shellMessage(e.data);
    if (!m) return;
    const html = document.documentElement;
    if (m.kind === "theme") {
      if (html.getAttribute("data-theme") !== m.theme) html.setAttribute("data-theme", m.theme);
    } else {
      html.style.setProperty("--d-ins-rail", m.width + "px");
      html.setAttribute("data-rail-collapsed", String(m.collapsed));
    }
  });
  document.addEventListener("pointerdown", () => post("press"), { capture: true, passive: true });

  draw();
  post("ready");
  post("head", { html: null, qs: "", pad: 0, top: 0 });
  post("title", { title: document.title });
  void load();
}
