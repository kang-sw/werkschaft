import { commandStatusText } from "./lib/user-alert-command.ts";
// Topbar alarm-history bell (the shell header's #ah-btn beside the search
// pill) and its popover: unified call/alarm history plus currently armed
// one-shot alarms. The shell lazy-loads this module when its page stream
// first reports `alert-history {rev}`; a GET that is not OK leaves the bell
// hidden. Rows are patched by key; nothing runs while the page is idle.

import {
  FILTERS,
  badge,
  buildRows,
  filterCounts,
  markRead,
  relativeTime,
  retentionHint,
  rowSignature,
  triggerLabel,
  withoutArmed,
  type Filter,
  type HistoryPayload,
  type Row,
  type TranslateFn,
} from "./lib/alert-history-model.ts";
import { createHistorySync, type LoadResult } from "./lib/alert-history-sync.ts";
import { readAlertSoundEnabled, subscribeAlertSoundEnabled, writeAlertSoundEnabled } from "./lib/user-alert-sound-pref.ts";

export type AlertHistoryMountOptions = {
  doc?: Document;
  button: HTMLButtonElement;
  navigate: (sessionId: string, topic: string) => void;
  reopenSilent?: (alert: unknown) => void;
  translate?: TranslateFn;
  fetch?: typeof fetch;
  now?: () => number;
};

export type AlertHistoryHandle = {
  wake: (rev?: number) => Promise<void>;
  open: () => void;
  close: (restoreFocus?: boolean) => void;
  isOpen: () => boolean;
  destroy: () => void;
};

type HoldApi = { attach: (el: HTMLElement, opts: { mode?: string; onConfirm: () => void }) => { destroy: () => void } };

function defaultTranslate(key: string, ...args: string[]): string {
  // The page's wsT fills {n} once (a filled-in value is never filled again).
  const hostT = (globalThis as { wsT?: TranslateFn }).wsT;
  if (typeof hostT === "function") return hostT(key, ...args);
  return key.replace(/\{(\d+)\}/g, (m, i: string) => args[Number(i)] ?? m);
}

const SOUND_SVG = '<svg viewBox="0 0 24 24" width="16" height="16" fill="currentColor" aria-hidden="true" focusable="false"';
const SOUND_ICON_ON = SOUND_SVG + ' class="ah-snd-on"><path d="M3 9v6h4l5 4V5L7 9H3zm13.5 3a4.5 4.5 0 0 0-2.5-4v8a4.5 4.5 0 0 0 2.5-4zM14 3.2v2.1a7 7 0 0 1 0 13.4v2.1a9 9 0 0 0 0-17.6z"/></svg>';
const SOUND_ICON_OFF = SOUND_SVG + ' class="ah-snd-off"><path d="M16.5 12A4.5 4.5 0 0 0 14 8v2.2l2.5 2.5V12zM19 12a6.9 6.9 0 0 1-.9 3.4l1.5 1.5A8.9 8.9 0 0 0 21 12a9 9 0 0 0-7-8.8v2.1a7 7 0 0 1 5 6.7zM4.3 3 3 4.3 7.7 9H3v6h4l5 4v-6.7l4.3 4.3c-.7.5-1.4.9-2.3 1.2v2.1a9 9 0 0 0 3.7-1.8l2 2 1.3-1.3L4.3 3zM12 5 9.9 6.6 12 8.7V5z"/></svg>';

const PREVIEW_MAX = 240;
const clip = (s: string): string => (s.length > PREVIEW_MAX ? s.slice(0, PREVIEW_MAX - 1) + "…" : s);

export function mountAlertHistory(opts: AlertHistoryMountOptions): AlertHistoryHandle {
  const doc = opts.doc ?? document;
  const win = doc.defaultView ?? window;
  const btn = opts.button;
  const t = opts.translate ?? defaultTranslate;
  const fetchFn = opts.fetch ?? ((input: RequestInfo | URL, init?: RequestInit) => fetch(input, init));
  const now = opts.now ?? (() => Date.now());
  const badgeEl = btn.querySelector<HTMLElement>(".ah-badge");
  const armedEl = btn.querySelector<HTMLElement>(".ah-armed");

  let data: HistoryPayload | null = null;
  let filter: Filter = "all";
  let isOpen = false;
  let destroyed = false;
  let pop: HTMLElement | null = null;
  let list: HTMLElement | null = null;
  let empty: HTMLElement | null = null;
  let status: HTMLElement | null = null;
  let hold: { destroy: () => void } | null = null;
  const rows = new Map<string, { el: HTMLElement; sig: string; row: Row }>();
  const hinted = new Set<string>();
  let lastTrigger = "";

  const el = <K extends keyof HTMLElementTagNameMap>(tag: K, cls?: string, text?: string): HTMLElementTagNameMap[K] => {
    const n = doc.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined) n.textContent = text;
    return n;
  };
  const setText = (n: HTMLElement | null, s: string): void => {
    if (n && n.textContent !== s) n.textContent = s;
  };
  const setAttr = (n: HTMLElement | null, k: string, v: string): void => {
    if (n && n.getAttribute(k) !== v) n.setAttribute(k, v);
  };
  const setHidden = (n: HTMLElement | null, hidden: boolean): void => {
    if (n && n.hidden !== hidden) n.hidden = hidden;
  };

  // --- trigger -------------------------------------------------------------
  const syncTrigger = (): void => {
    const b = badge(data);
    const label = triggerLabel(data, t);
    const key = [b.state, b.text, b.armed, label].join("|");
    if (key === lastTrigger) return;
    lastTrigger = key;
    setAttr(btn, "data-state", b.state);
    setAttr(btn, "data-armed", b.armed > 0 ? "1" : "0");
    setText(badgeEl, b.text);
    setHidden(badgeEl, b.count === 0);
    setHidden(armedEl, b.armed === 0);
    setAttr(btn, "title", label);
    setAttr(btn, "aria-label", label);
  };

  // --- sound mute (browser-local) ----------------------------------------
  let soundBtn: HTMLButtonElement | null = null;
  const syncSound = (): void => {
    if (!soundBtn) return;
    const on = readAlertSoundEnabled();
    const label = t(on ? "js.alerthist.sound.on" : "js.alerthist.sound.off");
    setAttr(soundBtn, "aria-pressed", String(!on));
    setAttr(soundBtn, "aria-label", label);
    setAttr(soundBtn, "title", label);
    setAttr(soundBtn, "data-muted", on ? "0" : "1");
  };
  const unsubSound = subscribeAlertSoundEnabled(() => syncSound(), win);

  // --- requests ------------------------------------------------------------
  const request = async (url: string, method: string, body?: unknown): Promise<LoadResult> => {
    const init: RequestInit = { method, credentials: "same-origin", headers: {} };
    if (body !== undefined) {
      init.headers = { "Content-Type": "application/json" };
      init.body = JSON.stringify(body);
    }
    const res = await fetchFn(url, init);
    let parsed: unknown = null;
    try {
      parsed = await res.json();
    } catch {
      parsed = null;
    }
    return { ok: res.ok, status: res.status, body: parsed };
  };
  const errorText = (r: LoadResult): string => {
    const b = r.body as { error?: unknown } | null;
    return b && typeof b.error === "string" && b.error ? b.error : "HTTP " + r.status;
  };
  const report = (msg: string): void => {
    if (!status) return;
    setText(status, msg);
    setHidden(status, msg === "");
  };
  const write = (url: string, method: string, body?: unknown): void => {
    request(url, method, body)
      .then((r) => {
        if (!r.ok) {
          report(t("js.alerthist.err.action", errorText(r)));
          void sync.wake();
        }
      })
      .catch((e: unknown) => {
        report(t("js.alerthist.err.action", e instanceof Error ? e.message : String(e)));
        void sync.wake();
      });
  };

  const apply = (next: HistoryPayload): void => {
    data = next;
    setHidden(btn, false);
    syncTrigger();
    if (isOpen) render();
  };

  const sync = createHistorySync({
    load: () => request("/api/alerts/history", "GET"),
    apply: (p) => {
      if (!destroyed) apply(p);
    },
  });

  // --- popover -------------------------------------------------------------
  const build = (): void => {
    pop = el("section", "ah-pop");
    pop.id = "ah-pop";
    pop.hidden = true;
    pop.tabIndex = -1;
    pop.setAttribute("role", "dialog");
    pop.setAttribute("aria-label", t("js.alerthist.title"));

    const hd = el("header", "ah-hd");
    const row1 = el("div", "ah-row");
    const unread = el("span", "ah-pill");
    unread.id = "ah-unread-pill";
    const armed = el("span", "ah-pill");
    armed.id = "ah-armed-pill";
    armed.setAttribute("data-tone", "armed");
    const readAll = el("button", "ah-act", t("js.alerthist.read_all"));
    readAll.type = "button";
    readAll.id = "ah-readall";
    const mute = el("button", "ah-mute");
    mute.type = "button";
    mute.id = "ah-mute";
    mute.innerHTML = SOUND_ICON_ON + SOUND_ICON_OFF;
    soundBtn = mute;
    syncSound();
    mute.addEventListener("click", () => {
      writeAlertSoundEnabled(!readAlertSoundEnabled());
    });
    row1.append(el("span", "ah-title", t("js.alerthist.title")), unread, armed, el("span", "ah-sp"), mute, readAll);
    const filters = el("div", "ah-filters");
    filters.setAttribute("role", "group");
    filters.setAttribute("aria-label", t("js.alerthist.filters"));
    const filterLabels: Record<Filter, string> = {
      all: t("js.alerthist.filter.all"),
      unread: t("js.alerthist.filter.unread"),
      alarm: t("js.alerthist.filter.alarm"),
      scheduled: t("js.alerthist.filter.scheduled"),
    };
    for (const f of FILTERS) {
      const b = el("button", "ah-f", filterLabels[f]);
      b.type = "button";
      b.setAttribute("data-f", f);
      b.setAttribute("aria-pressed", String(f === filter));
      b.append(el("span", "ah-n"));
      filters.append(b);
    }
    hd.append(row1, filters);

    list = el("div", "ah-list");
    list.id = "ah-list";
    list.setAttribute("role", "list");
    empty = el("div", "ah-empty");
    empty.id = "ah-empty";
    empty.hidden = true;
    empty.append(el("b"), el("span"));
    status = el("div", "ah-status");
    status.id = "ah-status";
    status.setAttribute("role", "status");
    status.hidden = true;

    const ft = el("footer", "ah-ft");
    const ret = el("span", "ah-ret");
    ret.id = "ah-ret";
    const clear = el("button", "ah-act ah-danger", t("js.alerthist.clear"));
    clear.type = "button";
    clear.id = "ah-clear";
    ft.append(ret, el("span", "ah-sp"), clear);
    pop.append(hd, list, empty, status, ft);
    doc.body.append(pop);

    readAll.addEventListener("click", () => {
      if (!data || data.total_unread === 0) return;
      data = markRead(data, null, new Date(now()).toISOString());
      syncTrigger();
      render();
      write("/api/alerts/read", "POST", { all: true });
    });
    filters.addEventListener("click", (e) => {
      const b = (e.target as Element).closest<HTMLElement>(".ah-f");
      const f = b?.getAttribute("data-f") as Filter | null;
      if (!f || f === filter) return;
      filter = f;
      render();
    });
    const doClear = (): void => {
      if (!data || data.entries.length === 0) return;
      data = { ...data, entries: [], total_unread: 0, alarm_unread: 0 };
      syncTrigger();
      render();
      request("/api/alerts/history", "DELETE")
        .then((r) => {
          if (r.ok) {
            const n = (r.body as { removed?: unknown } | null)?.removed;
            report(t("js.alerthist.cleared", String(typeof n === "number" ? n : 0)));
          } else {
            report(t("js.alerthist.err.action", errorText(r)));
          }
          void sync.wake();
        })
        .catch(() => void sync.wake());
    };
    const holdApi = (win as unknown as { WsHoldConfirm?: HoldApi }).WsHoldConfirm;
    if (holdApi && typeof holdApi.attach === "function") {
      clear.title = t("js.alerthist.clear_hold");
      hold = holdApi.attach(clear, { mode: "bar", onConfirm: doClear });
    } else {
      clear.addEventListener("click", doClear);
    }
    list.addEventListener("click", onListClick);
  };

  const fillRow = (li: HTMLElement, row: Row, time: string, hint: boolean): void => {
    li.replaceChildren();
    const it = el("button", "ah-it");
    it.type = "button";
    it.setAttribute("data-type", row.type);
    it.setAttribute("data-kind", row.kind);
    it.setAttribute("data-tone", row.tone);
    it.setAttribute("data-unread", row.unread ? "1" : "0");
    const l1 = el("span", "ah-l1");
    const dot = el("span", "ah-dot");
    if (row.unread) dot.append(el("span", "ah-sr", t("js.alerthist.unread")));
    const when = el("time", "ah-time", time);
    when.dateTime = row.createdAt;
    when.title = row.createdAt;
    const tag = el("span", "ah-tag", row.label);
    tag.setAttribute("data-tone", row.tone);
    l1.append(dot, el("span", "ah-it-t", row.title), tag, when);
    it.append(l1);
    if (row.preview) it.append(el("span", "ah-msg", clip(row.preview)));
    if (row.condition) {
      const cond = el("span", "ah-cond", clip(row.condition));
      cond.title = row.condition;
      it.append(cond);
    }
    const l3 = el("span", "ah-l3");
    if (row.session) l3.append(el("span", "ah-chip ah-chip-s", row.session));
    if (row.place) {
      const p = el("span", "ah-chip ah-chip-b", row.place);
      p.title = row.placeTitle;
      l3.append(p);
    }
    if (row.topic) l3.append(el("span", "ah-chip ah-chip-t", row.topic));
    if (row.command) l3.append(el("span", "ah-chip ah-command", commandStatusText(row.command, t)));
    if (hint) it.append(el("span", "ah-hint", t("js.alerthist.session_unavailable")));
    li.append(it);
    const actions = el("div", "ah-row-actions");
    const jump = el("button", "ah-open", t("js.alerthist.open") + " ↗");
    jump.type = "button";
    actions.append(l3, jump);
    li.append(actions);
    if (row.type === "armed") {
      const c = el("button", "ah-cancel", t("js.alerthist.cancel"));
      c.type = "button";
      c.title = t("js.alerthist.cancel_title");
      c.setAttribute("aria-label", t("js.alerthist.cancel_title"));
      actions.insertBefore(c, jump);
    }
  };

  const render = (): void => {
    if (!pop || !list || !empty) return;
    const counts = filterCounts(data);
    const unread = data ? data.total_unread : 0;
    const unreadPill = pop.querySelector<HTMLElement>("#ah-unread-pill");
    setText(unreadPill, t("js.alerthist.unread_pill", String(unread)));
    setAttr(unreadPill, "data-tone", unread === 0 ? "zero" : data && data.alarm_unread > 0 ? "alarm" : "normal");
    const armedPill = pop.querySelector<HTMLElement>("#ah-armed-pill");
    const armedN = data ? data.armed.length : 0;
    setText(armedPill, t("js.alerthist.armed_pill", String(armedN)));
    setHidden(armedPill, armedN === 0);
    const readAll = pop.querySelector<HTMLButtonElement>("#ah-readall");
    if (readAll && readAll.disabled !== (unread === 0)) readAll.disabled = unread === 0;
    const clear = pop.querySelector<HTMLButtonElement>("#ah-clear");
    const noEntries = !data || data.entries.length === 0;
    if (clear && clear.disabled !== noEntries) clear.disabled = noEntries;
    setText(pop.querySelector<HTMLElement>("#ah-ret"), retentionHint(data, t));
    for (const b of pop.querySelectorAll<HTMLElement>(".ah-f")) {
      const f = b.getAttribute("data-f") as Filter;
      setAttr(b, "aria-pressed", String(f === filter));
      setText(b.querySelector<HTMLElement>(".ah-n"), String(counts[f]));
    }

    const next = buildRows(data, filter, t);
    const at = now();
    const keep = new Set(next.map((r) => r.key));
    for (const [key, v] of rows) {
      if (!keep.has(key)) {
        v.el.remove();
        rows.delete(key);
        hinted.delete(key);
      }
    }
    let cursor = list.firstElementChild;
    for (const row of next) {
      const time = relativeTime(row.createdAt, at, t);
      const hint = hinted.has(row.key);
      const sig = rowSignature(row, time) + (hint ? "\u0001h" : "");
      let entry = rows.get(row.key);
      if (!entry) {
        const li = el("div", "ah-li");
        li.setAttribute("role", "listitem");
        li.setAttribute("data-key", row.key);
        entry = { el: li, sig: "", row };
        rows.set(row.key, entry);
      }
      entry.row = row;
      if (entry.sig !== sig) {
        fillRow(entry.el, row, time, hint);
        entry.sig = sig;
      }
      if (entry.el === cursor) cursor = cursor.nextElementSibling;
      else list.insertBefore(entry.el, cursor);
    }
    const none = next.length === 0;
    setHidden(list, none);
    setHidden(empty, !none);
    if (none) {
      const total = data ? data.entries.length + data.armed.length : 0;
      const [title, body] = filter === "all" || total === 0
        ? [t("js.alerthist.empty.title"), t("js.alerthist.empty.body")]
        : [t("js.alerthist.empty_filter.title"), t("js.alerthist.empty_filter.body")];
      setText(empty.querySelector("b"), title);
      setText(empty.querySelector("span"), body);
    }
  };

  const activate = (row: Row, direct = false): void => {
    if (row.type === "entry" && row.unread && data) {
      data = markRead(data, row.id, new Date(now()).toISOString());
      syncTrigger();
      write("/api/alerts/read", "POST", { id: row.id });
    }
    if (row.type === "entry" && !direct && opts.reopenSilent) {
      const entry = data?.entries.find((e) => e.alert_id === row.id);
      if (entry) opts.reopenSilent(entry);
      close(false);
      return;
    }
    if (!row.sessionAvailable || !row.replyId) {
      hinted.add(row.key);
      render();
      return;
    }
    close(false);
    opts.navigate(row.replyId, row.topic);
  };

  const cancelArmed = (row: Row): void => {
    if (data) {
      data = withoutArmed(data, row.replyId, row.id);
      syncTrigger();
      render();
    }
    write("/s/" + encodeURIComponent(row.replyId) + "/alarms/" + encodeURIComponent(row.id), "DELETE");
  };

  function onListClick(e: Event): void {
    const target = e.target as Element;
    const li = target.closest<HTMLElement>(".ah-li");
    const entry = li ? rows.get(li.getAttribute("data-key") ?? "") : undefined;
    if (!entry) return;
    if (target.closest(".ah-cancel")) cancelArmed(entry.row);
    else if (target.closest(".ah-open")) activate(entry.row, true);
    else if (target.closest(".ah-it, .ah-l3")) activate(entry.row);
  }

  // --- open / close --------------------------------------------------------
  const place = (): void => {
    if (!pop) return;
    // Read the anchor before writing; the popover's width is CSS-fixed.
    const b = btn.getBoundingClientRect();
    const vw = doc.documentElement.clientWidth || win.innerWidth;
    const w = Math.min(408, vw - 16);
    const left = Math.max(8, Math.min(b.left + b.width / 2 - w / 2, vw - w - 8));
    pop.style.left = Math.round(left) + "px";
    pop.style.top = Math.round(b.bottom + 4) + "px";
  };
  const onDocPointer = (e: Event): void => {
    const n = e.target as Node | null;
    if (pop && n && !pop.contains(n) && !btn.contains(n)) close(false);
  };
  const onDocKey = (e: KeyboardEvent): void => {
    if (e.key === "Escape") {
      e.preventDefault();
      close(true);
      return;
    }
    if ((e.key === "ArrowDown" || e.key === "ArrowUp") && pop && list) {
      const items = [...list.querySelectorAll<HTMLElement>(".ah-it")];
      if (!items.length) return;
      const i = items.indexOf(doc.activeElement as HTMLElement);
      const nextIdx = e.key === "ArrowDown" ? (i < 0 ? 0 : Math.min(items.length - 1, i + 1)) : i <= 0 ? 0 : i - 1;
      e.preventDefault();
      items[nextIdx]?.focus();
    }
  };
  // A click into the session frame never reaches this document; the shell
  // window blurs instead.
  const onWinBlur = (): void => {
    if (doc.activeElement && doc.activeElement.tagName === "IFRAME") close(false);
  };
  const onResize = (): void => place();

  const open = (): void => {
    if (destroyed || isOpen || !data) return;
    if (!pop) build();
    isOpen = true;
    place();
    report("");
    render();
    setHidden(pop, false);
    setAttr(btn, "aria-expanded", "true");
    doc.addEventListener("pointerdown", onDocPointer, true);
    doc.addEventListener("keydown", onDocKey);
    win.addEventListener("blur", onWinBlur);
    win.addEventListener("resize", onResize);
    pop?.focus({ preventScroll: true });
  };
  function close(restoreFocus?: boolean): void {
    if (!isOpen) return;
    isOpen = false;
    setHidden(pop, true);
    setAttr(btn, "aria-expanded", "false");
    hinted.clear();
    doc.removeEventListener("pointerdown", onDocPointer, true);
    doc.removeEventListener("keydown", onDocKey);
    win.removeEventListener("blur", onWinBlur);
    win.removeEventListener("resize", onResize);
    if (restoreFocus) btn.focus();
  }
  const onBtnClick = (e: Event): void => {
    e.preventDefault();
    if (isOpen) close(false);
    else open();
  };
  btn.addEventListener("click", onBtnClick);
  setAttr(btn, "aria-controls", "ah-pop");

  return {
    wake: (rev?: number) => sync.wake(rev),
    open,
    close,
    isOpen: () => isOpen,
    destroy() {
      destroyed = true;
      close(false);
      sync.stop();
      unsubSound();
      btn.removeEventListener("click", onBtnClick);
      hold?.destroy();
      pop?.remove();
      pop = list = empty = status = soundBtn = null;
      rows.clear();
    },
  };
}
