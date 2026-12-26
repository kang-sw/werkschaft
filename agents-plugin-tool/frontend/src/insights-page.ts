// The global Insights page (/insights, insights.tmpl). It draws every view
// from the daemon's RAM-only /api/insights/overview and report index, and
// patches the page by key (lib/insights/vdom.ts), so changing the range,
// role or workspace rewrites only what moved. It runs no timer or animation
// frame while idle: work happens on a user action, a fetch answer (the
// drawer's LLM routing and estimate are fetched when it opens and when its
// range or scope changes; reading them never starts a call), one
// bounded re-fetch while the daemon reports project data still refreshing,
// a bounded job poll while a report generates (paused while hidden), the
// delete hold, and a re-fetch when the tab returns after a long absence. In
// the iframe shell it owns its header, follows the shell's theme and rail
// width, and keeps its tab/drawer/report state in the shell's address hash
// (lib/insights/urlstate.ts).

import { render } from "./lib/insights/vdom.ts";
import { view } from "./lib/insights/view.ts";
import type { ViewState } from "./lib/insights/view.ts";
import { createFormat, makeTranslate } from "./lib/insights/format.ts";
import { nextQuery, parseControl, shellMessage } from "./lib/insights/controller.ts";
import type { Change } from "./lib/insights/controller.ts";
import { canGenerate, closedDrawer, jobRequest, needsOptions, openDrawer, optionsKey, optionsQuery, setLLM, setPreset, toggleSection, withOptions } from "./lib/insights/drawer.ts";
import { LLM_POLL_MAX, POLL_MAX, startPoll } from "./lib/insights/jobs.ts";
import type { PollEnd, Poller } from "./lib/insights/jobs.ts";
import { bindHold, createHold } from "./lib/insights/hold.ts";
import { routing, variantOf } from "./lib/insights/reports-view.ts";
import { formatUrlState, parseUrlState, stripUrlState } from "./lib/insights/urlstate.ts";
import type { UrlState } from "./lib/insights/urlstate.ts";
import type { Job, LLMOptions, Overview, Report, Variant } from "./lib/insights/types.ts";

declare global {
  interface Window {
    wsI18n?: { lang: string; t: Record<string, string> };
  }
}

const PENDING_RETRY_MS = 3000;
const PENDING_RETRY_MAX = 10;
const STALE_MS = 5 * 60 * 1000;
const JSON_HEADERS = { Accept: "application/json" };

const root = document.getElementById("insights");
if (root) start(root);

function start(root: HTMLElement): void {
  const i18n = window.wsI18n ?? { lang: document.documentElement.lang || "en", t: {} };
  const t = makeTranslate(i18n.t);
  let fmt = createFormat(i18n.lang);
  let zone = "";
  const url = parseUrlState(location.search, location.hash);
  const state: ViewState = {
    tab: url.tab, range: "7d", role: "all", workspace: "", data: null, loading: true, error: false,
    reports: null, reportsError: false, drawer: url.drawer ? openDrawer("7d") : closedDrawer("7d"),
    viewer: { id: url.report, variant: "full" }, holding: null, deleting: [], notice: "", now: Date.now(),
  };
  let seq = 0;
  let inflight: AbortController | null = null;
  let fetchedAt = 0;
  let pendingTimer = 0;
  let pendingTries = 0;
  let busy = "";
  let reportsSeq = 0;
  let reportsCtl: AbortController | null = null;
  let poller: Poller | null = null;
  // The report id whose preset already chose the viewer's variant.
  let variantFor = "";
  let optionsCtl: AbortController | null = null;
  let optionsWant = "";

  root.textContent = "";
  const draw = (): void => {
    render(document, root, view(state, t, fmt));
    const next = String(state.loading);
    if (next !== busy) {
      busy = next;
      root.setAttribute("aria-busy", next);
    }
  };

  // ---------- shell ----------
  // Hand over the header (null head html) so the shell shows the frame at
  // once, follow its theme and rail width, report presses so its popovers
  // close, and send the state hash up so the shell's address follows it.
  const framed = window.parent !== window;
  const post = (kind: string, m: Record<string, unknown> = {}): void => {
    if (!framed) return;
    try {
      window.parent.postMessage({ ...m, wsShell: kind }, location.origin);
    } catch {
      /* the shell left */
    }
  };
  let postedHash: string | null = null;
  const writeUrl = (): void => {
    const hash = formatUrlState({ tab: state.tab, drawer: state.drawer.open, report: state.viewer.id });
    const next = location.pathname + stripUrlState(location.search) + hash;
    if (next !== location.pathname + location.search + location.hash) history.replaceState(history.state, "", next);
    if (hash !== postedHash) {
      postedHash = hash;
      post("hash", { hash });
    }
  };
  // docId tells the shell a repeated ready from this document from a new one.
  const docId = String(Math.random());
  // announce sends the frame's opening messages: at boot, and again on the
  // shell's sync when it may have listened only after the boot ones.
  const announce = (): void => {
    post("ready", { docId });
    post("head", { html: null, qs: "", pad: 0, top: 0 });
    post("title", { title: document.title });
    postedHash = null;
    writeUrl();
  };

  // ---------- overview ----------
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
      const res = await fetch("/api/insights/overview?" + nextQuery(state), { signal: ctrl.signal, credentials: "same-origin", headers: JSON_HEADERS });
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

  // ---------- reports ----------
  const frame = (): HTMLIFrameElement | null => root.querySelector<HTMLIFrameElement>("iframe.d-ins-frame");
  const postVariant = (): void => {
    try {
      // A sandboxed frame has an opaque origin, so only "*" reaches it.
      frame()?.contentWindow?.postMessage({ type: "insights-variant", variant: state.viewer.variant }, "*");
    } catch {
      /* the frame is navigating */
    }
  };
  const find = (id: string): Report | undefined => state.reports?.find((r) => r.id === id);
  const resolveVariant = (): void => {
    const id = state.viewer.id;
    const r = id ? find(id) : undefined;
    if (!r || variantFor === id) return;
    variantFor = id;
    const v = variantOf(r);
    if (v !== state.viewer.variant) {
      state.viewer = { id, variant: v };
      draw();
      postVariant();
    }
  };

  const loadReports = async (): Promise<void> => {
    reportsCtl?.abort();
    const ctrl = new AbortController();
    reportsCtl = ctrl;
    const mine = ++reportsSeq;
    if (state.reports === null && state.reportsError) {
      state.reportsError = false;
      draw();
    }
    try {
      const res = await fetch("/api/insights/reports", { signal: ctrl.signal, credentials: "same-origin", headers: JSON_HEADERS });
      if (!res.ok) throw new Error("HTTP " + res.status);
      const body = (await res.json()) as { reports?: Report[] };
      if (mine !== reportsSeq) return;
      state.reports = Array.isArray(body.reports) ? body.reports : [];
      state.reportsError = false;
    } catch (err) {
      if (mine !== reportsSeq || (err instanceof DOMException && err.name === "AbortError")) return;
      if (state.reports === null) state.reportsError = true;
    } finally {
      if (mine === reportsSeq) {
        reportsCtl = null;
        draw();
        resolveVariant();
      }
    }
  };

  const fetchJob = async (id: string): Promise<Job | null> => {
    const res = await fetch("/api/insights/jobs/" + encodeURIComponent(id), { credentials: "same-origin", headers: JSON_HEADERS });
    if (res.status === 404) return null;
    if (!res.ok) throw new Error("HTTP " + res.status);
    return (await res.json()) as Job;
  };

  // loadOptions reads the LLM routing and token/time estimate for the
  // drawer's range and scope (RAM-only on the daemon). An answer for a scope
  // the drawer has since left is dropped (withOptions).
  const loadOptions = async (): Promise<void> => {
    if (!needsOptions(state.drawer)) return;
    const key = optionsKey(state.drawer);
    if (optionsCtl && optionsWant === key) return;
    optionsCtl?.abort();
    const ctrl = new AbortController();
    optionsCtl = ctrl;
    optionsWant = key;
    let options: LLMOptions | null = null;
    let error = "";
    try {
      const res = await fetch("/api/insights/llm/options?" + optionsQuery(state.drawer), { signal: ctrl.signal, credentials: "same-origin", headers: JSON_HEADERS });
      const body = (await res.json().catch(() => null)) as (LLMOptions & { error?: string }) | null;
      if (res.ok && body && Array.isArray(body.harnesses) && body.estimate) options = body;
      else error = body?.error || t("js.insights.drawer.llm_options_error");
    } catch (err) {
      if (err instanceof DOMException && err.name === "AbortError") return;
      error = t("js.insights.drawer.llm_options_error");
    }
    if (optionsCtl !== ctrl) return;
    optionsCtl = null;
    optionsWant = "";
    state.drawer = withOptions(state.drawer, key, options, error);
    draw();
  };

  const failGenerate = (reason: string): void => {
    poller = null;
    state.drawer = { ...state.drawer, submitting: false, running: "", error: reason || t("js.insights.report.failed") };
    draw();
  };

  const openReport = (id: string, variant: Variant): void => {
    state.viewer = { id, variant };
    state.tab = "viewer";
    draw();
    writeUrl();
    postVariant();
  };

  const onPollEnd = (end: PollEnd): void => {
    if (end.kind === "failed") return failGenerate(end.reason);
    if (end.kind === "timeout") return failGenerate(t("js.insights.drawer.timeout"));
    poller = null;
    const preset = state.drawer.preset;
    state.drawer = { ...state.drawer, open: false, submitting: false, running: "", error: "" };
    variantFor = end.reportId;
    openReport(end.reportId, preset === "shareable" ? "shareable" : "full");
    void loadReports();
  };

  const generate = async (): Promise<void> => {
    if (!canGenerate(state.drawer) || poller) return;
    // This press is the user's explicit consent: only a request built here
    // can carry llm:true, and it spends tokens once.
    const req = jobRequest(state.drawer);
    state.drawer = { ...state.drawer, submitting: true, running: req.llm ? routing(state.drawer) : "", error: "" };
    draw();
    try {
      const res = await fetch("/api/insights/jobs", {
        method: "POST", credentials: "same-origin",
        headers: { ...JSON_HEADERS, "Content-Type": "application/json" },
        body: JSON.stringify(req),
      });
      const body = (await res.json().catch(() => null)) as { job_id?: string; error?: string } | null;
      if (res.status !== 202 || !body?.job_id) return failGenerate(body?.error ?? "");
      poller = startPoll(body.job_id, {
        fetchJob,
        setTimer: (fn, ms) => window.setTimeout(fn, ms),
        clearTimer: (id) => clearTimeout(id),
        visible: () => document.visibilityState === "visible",
      }, onPollEnd, req.llm ? LLM_POLL_MAX : POLL_MAX);
    } catch {
      failGenerate("");
    }
  };

  const remove = async (id: string): Promise<void> => {
    if (state.deleting.includes(id)) return;
    state.deleting = [...state.deleting, id];
    state.notice = "";
    draw();
    try {
      const res = await fetch("/api/insights/reports/" + encodeURIComponent(id), { method: "DELETE", credentials: "same-origin", headers: JSON_HEADERS });
      if (res.status !== 204 && res.status !== 404) throw new Error("HTTP " + res.status);
      state.reports = state.reports?.filter((r) => r.id !== id) ?? null;
      if (state.viewer.id === id) state.viewer = { id: "", variant: "full" };
    } catch {
      state.notice = t("js.insights.gallery.delete_failed");
    } finally {
      state.deleting = state.deleting.filter((x) => x !== id);
      draw();
      writeUrl();
    }
  };

  const hold = createHold({
    setTimer: (fn, ms) => window.setTimeout(fn, ms),
    clearTimer: (id) => clearTimeout(id),
    onChange: (h) => {
      state.holding = h ? { id: h.id, phase: h.phase } : null;
      draw();
    },
    onConfirm: (id) => void remove(id),
  });
  bindHold(root, window, document, hold);

  // ---------- actions ----------
  const openNew = (): void => {
    if (state.tab !== "gallery" || !state.drawer.open) {
      state.tab = "gallery";
      if (!state.drawer.open) state.drawer = openDrawer(state.range);
      state.now = Date.now();
    }
    draw();
    writeUrl();
    void loadReports();
    void loadOptions();
  };

  const apply = (change: Change): void => {
    switch (change.kind) {
      case "retry":
        void load();
        return;
      case "reports":
        void loadReports();
        return;
      case "tab":
        if (state.tab === change.tab) return;
        state.tab = change.tab;
        draw();
        writeUrl();
        if (change.tab === "gallery" || state.reports === null) void loadReports();
        if (change.tab === "viewer") postVariant();
        return;
      case "range":
        if (state.range === change.range) return;
        state.range = change.range;
        void load();
        return;
      case "role":
        if (state.role === change.role) return;
        state.role = change.role;
        void load();
        return;
      case "ws":
        if (state.workspace === change.workspace) return;
        state.workspace = change.workspace;
        void load();
        return;
      case "new":
        openNew();
        return;
      case "drawer-close":
        state.drawer = { ...state.drawer, open: false, error: state.drawer.submitting ? state.drawer.error : "" };
        draw();
        writeUrl();
        return;
      case "d-range":
        state.drawer = { ...state.drawer, range: change.range };
        draw();
        void loadOptions();
        return;
      case "d-ws":
        state.drawer = { ...state.drawer, workspace: change.workspace };
        draw();
        void loadOptions();
        return;
      case "d-llm":
        if (state.drawer.submitting) return;
        state.drawer = setLLM(state.drawer, change.on);
        break;
      case "d-harness":
        state.drawer = { ...state.drawer, harness: change.harness };
        break;
      case "d-preset":
        state.drawer = setPreset(state.drawer, change.preset);
        break;
      case "d-sec":
        state.drawer = toggleSection(state.drawer, change.section, change.on);
        break;
      case "generate":
        void generate();
        return;
      case "open": {
        variantFor = change.id;
        openReport(change.id, variantOf(find(change.id)));
        return;
      }
      case "variant":
        if (state.viewer.variant === change.variant) return;
        state.viewer = { ...state.viewer, variant: change.variant };
        draw();
        postVariant();
        return;
    }
    draw();
  };
  const act = (name: string, value: string): void => {
    const change = parseControl(name, value);
    if (change) apply(change);
  };

  const applyUrl = (u: UrlState): void => {
    let changed = false;
    if (u.tab !== state.tab) {
      state.tab = u.tab;
      changed = true;
    }
    if (u.drawer !== (state.tab === "gallery" && state.drawer.open)) {
      state.drawer = u.drawer ? openDrawer(state.range) : { ...state.drawer, open: false };
      state.now = Date.now();
      changed = true;
    }
    if (u.report && u.report !== state.viewer.id) {
      state.viewer = { id: u.report, variant: "full" };
      variantFor = "";
      changed = true;
    }
    if (changed) {
      draw();
      if (state.tab !== "insights") void loadReports();
      resolveVariant();
      void loadOptions();
    }
    writeUrl();
  };

  root.addEventListener("click", (e) => {
    const el = (e.target as Element | null)?.closest?.("[data-act]");
    if (!el || !root.contains(el) || el.tagName === "SELECT" || el.tagName === "INPUT") return;
    act(el.getAttribute("data-act") ?? "", el.getAttribute("data-v") ?? "");
  });
  root.addEventListener("keydown", (e) => {
    const el = e.target as Element | null;
    if (!el || (e.key !== "Enter" && e.key !== " ") || (el.tagName !== "TR" && el.getAttribute("role") !== "switch")) return;
    e.preventDefault();
    act(el.getAttribute("data-act") ?? "", el.getAttribute("data-v") ?? "");
  });
  root.addEventListener("change", (e) => {
    const el = e.target as HTMLInputElement | HTMLSelectElement | null;
    const name = el?.getAttribute("data-act") ?? "";
    if (!el) return;
    if (el.tagName === "SELECT" && (name === "ws" || name === "d-ws" || name === "d-harness")) act(name, el.value);
    else if (el instanceof HTMLInputElement && el.type === "checkbox" && name === "d-sec") act(name, (el.getAttribute("data-v") ?? "") + ":" + (el.checked ? "1" : "0"));
  });
  // A (re)loaded report frame starts from its own default; tell it the
  // variant the toolbar shows. load does not bubble, so listen in capture.
  root.addEventListener("load", (e) => {
    if (e.target instanceof HTMLIFrameElement && e.target.classList.contains("d-ins-frame")) postVariant();
  }, true);
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState !== "visible") return;
    poller?.resume();
    if (!inflight && fetchedAt > 0 && Date.now() - fetchedAt > STALE_MS) void load();
  });
  window.addEventListener("hashchange", () => applyUrl(parseUrlState(location.search, location.hash)));

  window.addEventListener("message", (e) => {
    if (e.origin !== location.origin || e.source !== window.parent) return;
    const m = shellMessage(e.data);
    if (!m) return;
    const html = document.documentElement;
    if (m.kind === "sync") {
      announce();
    } else if (m.kind === "theme") {
      if (html.getAttribute("data-theme") !== m.theme) html.setAttribute("data-theme", m.theme);
    } else {
      html.style.setProperty("--d-ins-rail", m.width + "px");
      html.setAttribute("data-rail-collapsed", String(m.collapsed));
    }
  });
  document.addEventListener("pointerdown", () => post("press"), { capture: true, passive: true });

  draw();
  announce();
  void load();
  if (state.tab !== "insights") void loadReports();
  void loadOptions();
}
