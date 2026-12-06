export const MAX_ALARM_CONDITION_RUNES = 500;

export type AlarmRecord = {
  id: string;
  reply_id: string;
  condition: string;
  created_at: string;
};

export type AlarmParseResult =
  | { kind: "add"; condition: string }
  | { kind: "list" }
  | { kind: "cancel"; id: string }
  | { kind: "cancel-all" }
  | { kind: "error"; code: "usage" }
  | { kind: "error"; code: "too_long"; max: number };

export type TranslateFn = (key: string, ...args: string[]) => string;

export type UserAlarmMountOptions = {
  doc?: Document;
  root?: HTMLElement;
  composer?: HTMLElement;
  getRid?: () => string;
  canAlarm?: () => boolean;
  fetch?: typeof fetch;
  translate?: TranslateFn;
  onOk?: (msg: string) => void;
  onWarn?: (msg: string) => void;
  onArmedCount?: (armedCount: number) => void;
  focusComposer?: () => void;
  formatTime?: (iso: string) => string;
};

export type UserAlarmHandle = {
  boot: () => void;
  reset: () => void;
  wake: (rev?: number) => void;
  invoke: (args: string, onAccepted?: () => void) => Promise<boolean>;
  refresh: (opts?: { force?: boolean }) => Promise<AlarmRecord[] | null>;
  togglePopover: () => void;
  openPopover: () => void;
  closePopover: (restoreFocus?: boolean) => void;
  destroy: () => void;
};

type AlarmEnvelope = {
  alarm?: AlarmRecord;
  alarms?: AlarmRecord[];
  rev?: number;
  removed?: boolean | number;
  error?: string;
};

const ENGLISH_FALLBACKS: Record<string, string> = {
  "js.alarm.description": "Manage session alarms",
  "js.alarm.unavailable": "Alarms are only available on open hosted lead sessions.",
  "js.alarm.usage": "Usage: /alarm <condition>, /alarm list, /alarm cancel <id>, or /alarm cancel all",
  "js.alarm.too_long": "Alarm condition must be {0} characters or fewer.",
  "js.alarm.armed": "Alarm armed ({0}).",
  "js.alarm.list.empty": "No active alarms.",
  "js.alarm.cancelled": "Alarm cancelled ({0}).",
  "js.alarm.cancelled_all": "Cancelled active alarms ({0}).",
  "js.alarm.title": "Active alarms",
  "js.alarm.chip_label": "Alarms",
  "js.alarm.chip_aria": "Active alarms: {0}",
  "js.alarm.cancel": "Cancel alarm",
  "js.alarm.cancel_item": "Cancel alarm {0}",
  "js.alarm.cancel_all": "Cancel all",
  "js.alarm.close": "Close alarms",
  "js.alarm.err.add": "Could not arm alarm: {0}",
  "js.alarm.err.cancel": "Could not cancel alarm: {0}",
  "js.alarm.err.load": "Could not load alarms: {0}",
};

function formatFallback(template: string, args: string[]): string {
  return template.replace(/\{(\d+)\}/g, (_, idx: string) => args[Number(idx)] ?? "");
}

function defaultTranslate(key: string, ...args: string[]): string {
  const hostT = (globalThis as { wsT?: TranslateFn }).wsT;
  if (typeof hostT === "function") {
    const out = hostT(key, ...args);
    if (out && out !== key) return out;
  }
  const tpl = ENGLISH_FALLBACKS[key];
  return tpl ? formatFallback(tpl, args) : key;
}

export function parseAlarmArgs(args: string): AlarmParseResult {
  const trimmed = args.trim();
  if (!trimmed) {
    return { kind: "error", code: "usage" };
  }
  if (/^list$/i.test(trimmed)) {
    return { kind: "list" };
  }
  const cancelMatch = /^cancel(?:\s+([\s\S]*))?$/i.exec(trimmed);
  if (cancelMatch) {
    const rest = (cancelMatch[1] ?? "").trim();
    if (!rest) {
      return { kind: "error", code: "usage" };
    }
    if (/^all$/i.test(rest)) {
      return { kind: "cancel-all" };
    }
    if (/\s/.test(rest)) {
      return { kind: "error", code: "usage" };
    }
    return { kind: "cancel", id: rest };
  }
  if ([...trimmed].length > MAX_ALARM_CONDITION_RUNES) {
    return { kind: "error", code: "too_long", max: MAX_ALARM_CONDITION_RUNES };
  }
  return { kind: "add", condition: trimmed };
}

export function parseAlarmCommand(raw: string): AlarmParseResult | null {
  const normalized = raw.replace(/^\s+/, "");
  const match = /^\/alarm(?:\s|$)/i.exec(normalized);
  if (!match) {
    return null;
  }
  return parseAlarmArgs(normalized.slice(match[0].length));
}

function formatAlarmTimeDefault(iso: string): string {
  const ms = Date.parse(iso);
  if (!Number.isFinite(ms)) return iso;
  try {
    const d = new Date(ms);
    const now = new Date();
    const sameDay =
      d.getFullYear() === now.getFullYear() &&
      d.getMonth() === now.getMonth() &&
      d.getDate() === now.getDate();
    if (sameDay) {
      return new Intl.DateTimeFormat(undefined, { hour: "2-digit", minute: "2-digit" }).format(d);
    }
    return new Intl.DateTimeFormat(undefined, {
      month: "short",
      day: "numeric",
      hour: "2-digit",
      minute: "2-digit",
    }).format(d);
  } catch {
    return iso;
  }
}

function createBellIcon(doc: Document): HTMLElement {
  const wrap = doc.createElement("span");
  wrap.setAttribute("aria-hidden", "true");
  if (typeof doc.createElementNS !== "function") {
    wrap.textContent = "!";
    return wrap;
  }
  const ns = "http://www.w3.org/2000/svg";
  const svg = doc.createElementNS(ns, "svg");
  svg.setAttribute("viewBox", "0 0 16 16");
  svg.setAttribute("width", "12");
  svg.setAttribute("height", "12");
  svg.setAttribute("fill", "none");
  svg.setAttribute("stroke", "currentColor");
  svg.setAttribute("stroke-width", "1.6");
  svg.setAttribute("stroke-linecap", "round");
  svg.setAttribute("stroke-linejoin", "round");
  svg.setAttribute("aria-hidden", "true");

  const path = doc.createElementNS(ns, "path");
  path.setAttribute("d", "M4.5 6.5a3.5 3.5 0 0 1 7 0c0 3 1.25 4.25 1.75 4.75H2.75C3.25 10.75 4.5 9.5 4.5 6.5Z");
  const clapper = doc.createElementNS(ns, "path");
  clapper.setAttribute("d", "M6.75 13a1.25 1.25 0 0 0 2.5 0");
  svg.appendChild(path);
  svg.appendChild(clapper);
  wrap.appendChild(svg);
  return wrap;
}

type RowNodes = {
  root: HTMLElement;
  cond: HTMLElement;
  id: HTMLElement;
  time: HTMLElement;
  cancel: HTMLButtonElement;
};

export function mountUserAlarms(opts: UserAlarmMountOptions = {}): UserAlarmHandle {
  const doc = opts.doc ?? globalThis.document;
  const root = opts.root ?? doc.documentElement;
  const fetchFn = opts.fetch ?? globalThis.fetch.bind(globalThis);
  const t = opts.translate ?? defaultTranslate;
  const onOk = opts.onOk ?? (() => {});
  const onWarn = opts.onWarn ?? (() => {});
  const onArmedCount = opts.onArmedCount;
  const formatTime = opts.formatTime ?? formatAlarmTimeDefault;

  const getRid = (): string => {
    if (opts.getRid) return opts.getRid();
    return root?.getAttribute("data-rid") ?? "";
  };

  const canAlarm = (): boolean => {
    if (opts.canAlarm) return opts.canAlarm();
    return Boolean(
      getRid() &&
        root?.hasAttribute("data-hosted") &&
        !root.hasAttribute("data-child") &&
        !root.hasAttribute("data-handed") &&
        root.hasAttribute("data-sysopen"),
    );
  };

  const resolveComposer = (): HTMLElement | null => {
    if (opts.composer) return opts.composer;
    return doc.getElementById("composer");
  };

  const focusComposer = (): void => {
    if (opts.focusComposer) {
      opts.focusComposer();
      return;
    }
    const ctext = doc.getElementById("ctext") as HTMLElement | null;
    ctext?.focus?.();
  };

  let destroyed = false;
  let sessionGen = 0;
  let getSeq = 0;
  let lastRev: number | null = null;
  let lastReportedArmedCount: number | null = null;
  let alarms: AlarmRecord[] = [];
  let isOpen = false;
  let pendingCancelAll = false;
  const pendingCancelIds = new Set<string>();
  let inflightGet: {
    gen: number;
    rid: string;
    targetRev: number | null;
    promise: Promise<AlarmRecord[] | null>;
  } | null = null;
  let queuedWakeRev: number | null = null;

  const popoverId = "d-ualarm-pop";

  // Chip element rendered in the composer badge row (prefer .sbwrap when present).
  const chip = doc.createElement("button") as HTMLButtonElement;
  chip.type = "button";
  chip.className = "d-ualarm-chip";
  chip.hidden = true;
  chip.setAttribute("aria-haspopup", "dialog");
  chip.setAttribute("aria-expanded", "false");
  chip.setAttribute("aria-controls", popoverId);

  const chipIcon = createBellIcon(doc);
  chipIcon.className = "d-ualarm-chip-ico";
  const chipLabel = doc.createElement("span");
  chipLabel.className = "d-ualarm-chip-label";
  chipLabel.textContent = t("js.alarm.chip_label");
  const chipCount = doc.createElement("span");
  chipCount.className = "d-ualarm-chip-count";
  chipCount.textContent = "0";
  chip.appendChild(chipIcon);
  chip.appendChild(chipLabel);
  chip.appendChild(chipCount);

  // Floating dialog popover above #composer.
  const pop = doc.createElement("div");
  pop.id = popoverId;
  pop.className = "d-ualarm-pop";
  pop.hidden = true;
  pop.setAttribute("role", "dialog");
  pop.setAttribute("aria-modal", "false");
  pop.setAttribute("aria-label", t("js.alarm.title"));
  pop.setAttribute("tabindex", "-1");

  const hd = doc.createElement("div");
  hd.className = "d-ualarm-hd";

  const titleWrap = doc.createElement("div");
  titleWrap.className = "d-ualarm-title";
  const hdIcon = createBellIcon(doc);
  hdIcon.className = "d-ualarm-hd-ico";
  const titleText = doc.createElement("span");
  titleText.textContent = t("js.alarm.title");
  const popCount = doc.createElement("span");
  popCount.className = "d-ualarm-count";
  popCount.textContent = "0";
  titleWrap.appendChild(hdIcon);
  titleWrap.appendChild(titleText);
  titleWrap.appendChild(popCount);

  const hdActions = doc.createElement("div");
  hdActions.className = "d-ualarm-actions";
  const cancelAllBtn = doc.createElement("button") as HTMLButtonElement;
  cancelAllBtn.type = "button";
  cancelAllBtn.className = "d-ualarm-cancel-all";
  cancelAllBtn.textContent = t("js.alarm.cancel_all");
  cancelAllBtn.hidden = true;

  const closeBtn = doc.createElement("button") as HTMLButtonElement;
  closeBtn.type = "button";
  closeBtn.className = "d-ualarm-close";
  closeBtn.setAttribute("aria-label", t("js.alarm.close"));
  closeBtn.setAttribute("title", t("js.alarm.close"));
  closeBtn.textContent = "\u00d7";

  hdActions.appendChild(cancelAllBtn);
  hdActions.appendChild(closeBtn);
  hd.appendChild(titleWrap);
  hd.appendChild(hdActions);

  const listEl = doc.createElement("div");
  listEl.className = "d-ualarm-list";
  listEl.setAttribute("role", "list");

  pop.appendChild(hd);
  pop.appendChild(listEl);

  const rowMap = new Map<string, RowNodes>();

  const ensureMounted = (): boolean => {
    if (destroyed) return false;
    const composer = resolveComposer();
    if (!composer) return false;
    const badgeHost = doc.querySelector(".cbadges .sbwrap") ?? doc.querySelector(".cbadges");
    if (!badgeHost) return false;
    if (chip.parentNode !== badgeHost) {
      badgeHost.appendChild(chip);
    }
    if (pop.parentNode !== composer) {
      composer.appendChild(pop);
    }
    return true;
  };

  const renderRows = (): void => {
    const active = doc.activeElement as HTMLElement | null;
    let focusedRemovedIndex = -1;
    const orderedIds = alarms.map((a) => a.id);
    const priorIds = Array.from(listEl.childNodes)
      .map((node) => (node as HTMLElement).getAttribute("data-alarm-id"))
      .filter((id): id is string => Boolean(id));
    const keepSet = new Set(orderedIds);

    // Check before removal if focus currently sits inside a row being deleted.
    if (isOpen && active) {
      for (const [id, row] of rowMap) {
        if (!keepSet.has(id) && (row.root === active || row.root.contains(active))) {
          focusedRemovedIndex = priorIds.indexOf(id);
          break;
        }
      }
    }

    for (const [id, row] of rowMap) {
      if (!keepSet.has(id)) {
        row.root.remove();
        rowMap.delete(id);
      }
    }

    let cursor: ChildNode | null = listEl.firstChild;
    for (const alarm of alarms) {
      let row = rowMap.get(alarm.id);
      if (!row) {
        const li = doc.createElement("div");
        li.className = "d-ualarm-item";
        li.setAttribute("role", "listitem");
        li.setAttribute("data-alarm-id", alarm.id);

        const main = doc.createElement("div");
        main.className = "d-ualarm-item-main";

        const cond = doc.createElement("div");
        cond.className = "d-ualarm-item-cond";

        const meta = doc.createElement("div");
        meta.className = "d-ualarm-item-meta";

        const idEl = doc.createElement("code");
        idEl.className = "d-ualarm-id";

        const timeEl = doc.createElement("time");
        timeEl.className = "d-ualarm-time";

        meta.appendChild(idEl);
        meta.appendChild(timeEl);
        main.appendChild(cond);
        main.appendChild(meta);

        const cancel = doc.createElement("button") as HTMLButtonElement;
        cancel.type = "button";
        cancel.className = "d-ualarm-cancel";
        cancel.textContent = "\u00d7";
        cancel.setAttribute("title", t("js.alarm.cancel"));
        cancel.addEventListener("click", (e) => {
          e.stopPropagation();
          void cancelById(alarm.id);
        });

        li.appendChild(main);
        li.appendChild(cancel);
        row = { root: li, cond, id: idEl, time: timeEl, cancel };
        rowMap.set(alarm.id, row);
      }

      if (row.cond.textContent !== alarm.condition) {
        row.cond.textContent = alarm.condition;
      }
      if (row.id.textContent !== alarm.id) {
        row.id.textContent = alarm.id;
      }
      const timeLabel = formatTime(alarm.created_at);
      if (row.time.textContent !== timeLabel) {
        row.time.textContent = timeLabel;
      }
      if (row.time.getAttribute("datetime") !== alarm.created_at) {
        row.time.setAttribute("datetime", alarm.created_at);
      }
      const ariaCancel = t("js.alarm.cancel_item", alarm.id);
      if (row.cancel.getAttribute("aria-label") !== ariaCancel) {
        row.cancel.setAttribute("aria-label", ariaCancel);
      }
      row.cancel.disabled = pendingCancelAll || pendingCancelIds.has(alarm.id);

      if (row.root !== cursor) {
        listEl.insertBefore(row.root, cursor);
      } else {
        cursor = cursor.nextSibling;
      }
    }

    if (focusedRemovedIndex >= 0 && isOpen) {
      if (alarms.length > 0) {
        const nextIdx = Math.min(focusedRemovedIndex, alarms.length - 1);
        const nextAlarm = alarms[nextIdx];
        const nextRow = nextAlarm ? rowMap.get(nextAlarm.id) : undefined;
        if (nextRow && !nextRow.cancel.disabled) {
          nextRow.cancel.focus?.();
        } else {
          closeBtn.focus?.();
        }
      }
    }
  };

  const syncUI = (): void => {
    if (!ensureMounted()) return;
    const count = alarms.length;
    const show = count > 0 && canAlarm();
    chip.hidden = !show;
    const countText = String(count);
    if (chipCount.textContent !== countText) chipCount.textContent = countText;
    if (popCount.textContent !== countText) popCount.textContent = countText;
    const chipAria = t("js.alarm.chip_aria", countText);
    if (chip.getAttribute("aria-label") !== chipAria) {
      chip.setAttribute("aria-label", chipAria);
    }
    chip.setAttribute("title", chipAria);

    cancelAllBtn.hidden = count <= 1;
    cancelAllBtn.disabled = pendingCancelAll;

    const wasOpen = isOpen;
    if (!show && isOpen) {
      const hadFocusInPop = Boolean(doc.activeElement && pop.contains(doc.activeElement));
      isOpen = false;
      pop.hidden = true;
      chip.setAttribute("aria-expanded", "false");
      renderRows();
      if (hadFocusInPop) {
        focusComposer();
      }
      return;
    }

    pop.hidden = !isOpen;
    chip.setAttribute("aria-expanded", isOpen ? "true" : "false");
    renderRows();
    if (wasOpen && isOpen && alarms.length === 0) {
      isOpen = false;
      pop.hidden = true;
      chip.setAttribute("aria-expanded", "false");
    }
  };

  const closePopover = (restoreFocus = false): void => {
    if (!isOpen) return;
    const hadFocusInPop = Boolean(doc.activeElement && pop.contains(doc.activeElement));
    isOpen = false;
    pop.hidden = true;
    chip.setAttribute("aria-expanded", "false");
    if (restoreFocus || hadFocusInPop) {
      if (!chip.hidden && typeof chip.focus === "function") {
        chip.focus();
      } else {
        focusComposer();
      }
    }
  };

  const openPopover = (focusDialog = true): void => {
    if (destroyed || !canAlarm() || alarms.length === 0) return;
    ensureMounted();
    isOpen = true;
    syncUI();
    if (focusDialog) {
      pop.focus?.();
    }
  };

  const togglePopover = (): void => {
    if (isOpen) closePopover(true);
    else openPopover(true);
  };

  const reportArmedCount = (): void => {
    if (!onArmedCount) return;
    const count = alarms.length;
    if (count === lastReportedArmedCount) return;
    lastReportedArmedCount = count;
    try {
      onArmedCount(count);
    } catch {
      // Best-effort metadata observer.
    }
  };

  const applySnapshot = (nextAlarms: AlarmRecord[] | undefined, nextRev: number | undefined): void => {
    if (typeof nextRev === "number") {
      if (lastRev !== null && nextRev < lastRev) return;
      lastRev = nextRev;
    }
    if (Array.isArray(nextAlarms)) {
      alarms = nextAlarms.slice();
    }
    syncUI();
    reportArmedCount();
  };

  const requestJson = async (
    suffix: string,
    init: { method: string; body?: string },
    targetRid: string,
    reqGen: number,
  ): Promise<{ ok: boolean; status: number; data: AlarmEnvelope | null; stale: boolean }> => {
    const url = "/s/" + encodeURIComponent(targetRid) + "/alarms" + suffix;
    const headers: Record<string, string> = {};
    if (init.body !== undefined) {
      headers["Content-Type"] = "application/json";
    }
    const res = await fetchFn(url, { method: init.method, headers, body: init.body });
    if (destroyed || reqGen !== sessionGen || getRid() !== targetRid) {
      return { ok: false, status: res.status, data: null, stale: true };
    }
    let data: AlarmEnvelope | null = null;
    try {
      data = (await res.json()) as AlarmEnvelope;
    } catch {
      data = null;
    }
    if (destroyed || reqGen !== sessionGen || getRid() !== targetRid) {
      return { ok: false, status: res.status, data: null, stale: true };
    }
    return { ok: res.ok, status: res.status, data, stale: false };
  };

  const refreshInternal = (
    targetRev: number | null,
    quiet: boolean,
    force = false,
  ): Promise<AlarmRecord[] | null> => {
    if (destroyed || !canAlarm()) return Promise.resolve(null);
    const targetRid = getRid();
    if (!targetRid) return Promise.resolve(null);
    const reqGen = sessionGen;

    if (!force && inflightGet && inflightGet.gen === reqGen && inflightGet.rid === targetRid) {
      if (targetRev !== null && (inflightGet.targetRev === null || targetRev > inflightGet.targetRev)) {
        queuedWakeRev = queuedWakeRev === null ? targetRev : Math.max(queuedWakeRev, targetRev);
      }
      return inflightGet.promise;
    }

    const reqGetSeq = ++getSeq;
    let promise!: Promise<AlarmRecord[] | null>;
    promise = (async (): Promise<AlarmRecord[] | null> => {
      try {
        const res = await requestJson("", { method: "GET" }, targetRid, reqGen);
        if (res.stale || reqGetSeq !== getSeq) return null;
        if (!res.ok) {
          const msg = res.data?.error || "HTTP " + res.status;
          if (!quiet) onWarn(t("js.alarm.err.load", msg));
          return null;
        }
        applySnapshot(res.data?.alarms, res.data?.rev);
        return alarms.slice();
      } catch (err) {
        if (!destroyed && reqGen === sessionGen && getRid() === targetRid && reqGetSeq === getSeq && !quiet) {
          onWarn(t("js.alarm.err.load", err instanceof Error ? err.message : String(err)));
        }
        return null;
      } finally {
        const isCurrentInflight = Boolean(inflightGet && inflightGet.promise === promise);
        if (isCurrentInflight) {
          inflightGet = null;
        }
        if (isCurrentInflight && !destroyed && reqGen === sessionGen && getRid() === targetRid && queuedWakeRev !== null) {
          const pendingRev = queuedWakeRev;
          queuedWakeRev = null;
          if (lastRev === null || pendingRev > lastRev) {
            void refreshInternal(pendingRev, true);
          }
        }
      }
    })();

    inflightGet = { gen: reqGen, rid: targetRid, targetRev, promise };
    return promise;
  };

  const refresh = (refreshOpts?: { force?: boolean }): Promise<AlarmRecord[] | null> => {
    return refreshInternal(null, false, Boolean(refreshOpts?.force));
  };

  const boot = (): void => {
    if (destroyed) return;
    ensureMounted();
    if (!canAlarm()) {
      reset();
      return;
    }
    syncUI();
    void refreshInternal(null, true);
  };

  const reset = (): void => {
    sessionGen++;
    lastRev = null;
    alarms = [];
    inflightGet = null;
    queuedWakeRev = null;
    pendingCancelAll = false;
    pendingCancelIds.clear();
    isOpen = false;
    pop.hidden = true;
    chip.hidden = true;
    chip.setAttribute("aria-expanded", "false");
    renderRows();
    if (!destroyed) {
      syncUI();
    }
    if (lastReportedArmedCount !== null) {
      reportArmedCount();
    }
  };

  const wake = (rev?: number): void => {
    if (destroyed || !canAlarm()) return;
    if (typeof rev === "number") {
      if (lastRev !== null && rev <= lastRev) return;
      void refreshInternal(rev, true);
      return;
    }
    void refreshInternal(null, true);
  };

  const cancelById = async (id: string): Promise<void> => {
    if (destroyed || !canAlarm() || pendingCancelAll || pendingCancelIds.has(id)) return;
    const targetRid = getRid();
    if (!targetRid) return;
    const reqGen = sessionGen;
    pendingCancelIds.add(id);
    syncUI();
    try {
      const res = await requestJson(
        "/" + encodeURIComponent(id),
        { method: "DELETE" },
        targetRid,
        reqGen,
      );
      if (res.stale) return;
      if (res.data && Array.isArray(res.data.alarms)) {
        applySnapshot(res.data.alarms, res.data.rev);
      }
      if (!res.ok) {
        onWarn(t("js.alarm.err.cancel", res.data?.error || "HTTP " + res.status));
        return;
      }
      onOk(t("js.alarm.cancelled", id));
    } catch (err) {
      if (!destroyed && reqGen === sessionGen && getRid() === targetRid) {
        onWarn(t("js.alarm.err.cancel", err instanceof Error ? err.message : String(err)));
      }
    } finally {
      pendingCancelIds.delete(id);
      if (!destroyed && reqGen === sessionGen && getRid() === targetRid) {
        syncUI();
      }
    }
  };

  const cancelAll = async (): Promise<void> => {
    if (destroyed || !canAlarm() || pendingCancelAll) return;
    const targetRid = getRid();
    if (!targetRid) return;
    const reqGen = sessionGen;
    const hadFocusInPop = Boolean(doc.activeElement && pop.contains(doc.activeElement));
    pendingCancelAll = true;
    syncUI();
    try {
      const res = await requestJson("", { method: "DELETE" }, targetRid, reqGen);
      if (res.stale) return;
      if (!res.ok) {
        onWarn(t("js.alarm.err.cancel", res.data?.error || "HTTP " + res.status));
        return;
      }
      applySnapshot(res.data?.alarms ?? [], res.data?.rev);
      if (hadFocusInPop) {
        focusComposer();
      }
      const removedCount = typeof res.data?.removed === "number" ? res.data.removed : 0;
      onOk(
        removedCount > 0
          ? t("js.alarm.cancelled_all", String(removedCount))
          : t("js.alarm.list.empty"),
      );
    } catch (err) {
      if (!destroyed && reqGen === sessionGen && getRid() === targetRid) {
        onWarn(t("js.alarm.err.cancel", err instanceof Error ? err.message : String(err)));
      }
    } finally {
      pendingCancelAll = false;
      if (!destroyed && reqGen === sessionGen && getRid() === targetRid) {
        syncUI();
      }
    }
  };

  const invoke = async (args: string, onAccepted?: () => void): Promise<boolean> => {
    if (destroyed || !canAlarm()) {
      onWarn(t("js.alarm.unavailable"));
      return false;
    }
    const parsed = parseAlarmArgs(args);
    if (parsed.kind === "error") {
      if (parsed.code === "too_long") {
        onWarn(t("js.alarm.too_long", String(parsed.max)));
      } else {
        onWarn(t("js.alarm.usage"));
      }
      return false;
    }

    const targetRid = getRid();
    if (!targetRid) {
      onWarn(t("js.alarm.unavailable"));
      return false;
    }
    const reqGen = sessionGen;
    onAccepted?.();

    if (parsed.kind === "list") {
      const loaded = await refreshInternal(null, false);
      if (destroyed || reqGen !== sessionGen || getRid() !== targetRid || loaded === null) {
        return true;
      }
      if (loaded.length > 0) {
        openPopover(true);
      } else {
        closePopover(false);
        onOk(t("js.alarm.list.empty"));
      }
      return true;
    }

    if (parsed.kind === "cancel") {
      await cancelById(parsed.id);
      return true;
    }

    if (parsed.kind === "cancel-all") {
      await cancelAll();
      return true;
    }

    try {
      const res = await requestJson(
        "",
        { method: "POST", body: JSON.stringify({ condition: parsed.condition }) },
        targetRid,
        reqGen,
      );
      if (res.stale) return true;
      if (!res.ok) {
        onWarn(t("js.alarm.err.add", res.data?.error || "HTTP " + res.status));
        return true;
      }
      const nextAlarms = Array.isArray(res.data?.alarms)
        ? res.data.alarms
        : res.data?.alarm
          ? [...alarms, res.data.alarm]
          : alarms;
      applySnapshot(nextAlarms, res.data?.rev);
      const id = res.data?.alarm?.id ?? "";
      onOk(t("js.alarm.armed", id));
    } catch (err) {
      if (!destroyed && reqGen === sessionGen && getRid() === targetRid) {
        onWarn(t("js.alarm.err.add", err instanceof Error ? err.message : String(err)));
      }
    }
    return true;
  };

  const onChipClick = (e: Event): void => {
    e.stopPropagation();
    togglePopover();
  };

  const onCloseClick = (e: Event): void => {
    e.stopPropagation();
    closePopover(true);
  };

  const onCancelAllClick = (e: Event): void => {
    e.stopPropagation();
    void cancelAll();
  };

  const onDocKeyDown = (e: KeyboardEvent): void => {
    if (destroyed || !isOpen) return;
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      closePopover(true);
    }
  };

  const onDocClick = (e: Event): void => {
    if (destroyed || !isOpen) return;
    const target = e.target as Node | null;
    if (!target) return;
    if (pop.contains(target) || chip.contains(target)) return;
    closePopover(false);
  };

  chip.addEventListener("click", onChipClick);
  closeBtn.addEventListener("click", onCloseClick);
  cancelAllBtn.addEventListener("click", onCancelAllClick);
  doc.addEventListener("keydown", onDocKeyDown);
  doc.addEventListener("click", onDocClick);

  const destroy = (): void => {
    if (destroyed) return;
    destroyed = true;
    sessionGen++;
    doc.removeEventListener("keydown", onDocKeyDown);
    doc.removeEventListener("click", onDocClick);
    chip.remove();
    pop.remove();
    rowMap.clear();
  };

  return {
    boot,
    reset,
    wake,
    invoke,
    refresh,
    togglePopover,
    openPopover: () => openPopover(true),
    closePopover,
    destroy,
  };
}
