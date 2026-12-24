import {
  computeDurations,
  filterCalls,
  formatDuration,
  isErrStatus,
  isOnStatus,
  pickDefaultTab,
  type EphemeralAuditTab,
  type EphemeralCallDetail,
  type EphemeralCallList,
  type EphemeralCallSummary,
  type EphemeralFilter,
} from "./lib/ephemeral-audit-logic.ts";
import {
  buildAuditWindowDom,
  buildMatrixPopoverDom,
  createRow,
  patchRow,
  setAttr,
  setClass,
  setText,
  type RowDom,
} from "./lib/ephemeral-audit-dom.ts";
import {
  getTabCopyPayload,
  placeAuditWin as placeAuditWinWith,
  renderAuditPopup as renderAuditPopupWith,
  type AuditPopupContext,
} from "./lib/ephemeral-audit-popup.ts";

export interface EphemeralRailEvent {
  rev?: number;
  on?: number;
  err?: number;
}

export interface EphemeralAuditHost {
  doc: Document;
  win: Window;
  popEl: HTMLElement;
  getSessionId: () => string;
  t: (key: string, ...args: Array<string | number>) => string;
  onClosePopover: () => void;
  onPlacePopover: () => void;
  onUnavailable: () => void;
  onBadgeUpdate: (onCount: number, errCount: number, inRing?: number, capacity?: number) => void;
}

export interface EphemeralAuditController {
  openPopover: () => void;
  closePopover: () => void;
  onRailEvent: (ev: EphemeralRailEvent) => void;
  onSessionChange: (rid: string) => void;
  isAuditOpen: () => boolean;
  closeAudit: () => void;
  placeAuditWin: () => void;
  destroy: () => void;
}

const NARROW_MAX_WIDTH = 1099;
const DURATION_TICK_MS = 500;

export function mount(host: EphemeralAuditHost): EphemeralAuditController {
  const { doc, win, popEl, t } = host;

  let popoverOpen = false;
  let filter: EphemeralFilter = "all";
  let onlyCurrentSession = false;
  let snapshot: EphemeralCallList | null = null;
  let listError = "";
  let listSeq = 0;
  let listBusy = false;
  let listPending = false;

  let auditOpen = false;
  let selectedId = "";
  let auditDetail: EphemeralCallDetail | null = null;
  let auditError = "";
  let auditEvicted = false;
  let auditTab: EphemeralAuditTab = "prompt";
  let auditSeq = 0;
  let wrapLines = true;
  let dragPos: { left: number; top: number } | null = null;
  let copyTimer = 0;
  let durationTimer = 0;

  let metaDurValueEl: HTMLElement | null = null;
  const rowRefs = new Map<string, RowDom>();

  // --- Build Matrix Popover DOM inside popEl ---
  const {
    sumEl,
    refreshBtn,
    closeBtn,
    filtersEl,
    fAllBtn,
    fOnBtn,
    fErrBtn,
    curSessBtn,
    capTotVal,
    capEvVal,
    tbody,
    emptyEl,
  } = buildMatrixPopoverDom(doc, popEl, t);

  // --- Build Separate Floating Audit Window (.au-win.ep-au-win) ---
  const auditDom = buildAuditWindowDom(doc, t);
  const { auWin, auWhd, auPrev, auNext, auClose, auTabs, auWrapBtn, auCopyBtn } = auditDom;

  // --- Helpers ---
  function isNarrow(): boolean {
    const w = doc.documentElement.clientWidth || win.innerWidth || 1440;
    return w <= NARROW_MAX_WIDTH;
  }

  function currentFiltered(): EphemeralCallSummary[] {
    return filterCalls(snapshot ? snapshot.calls : [], filter);
  }

  function syncSessionToggle(): void {
    const rid = host.getSessionId();
    if (!rid && onlyCurrentSession) {
      onlyCurrentSession = false;
    }
    curSessBtn.disabled = !rid;
    setAttr(curSessBtn, "aria-pressed", onlyCurrentSession ? "true" : "false");
  }

  function hasLiveVisibleCall(): boolean {
    if (popoverOpen) {
      for (const ref of rowRefs.values()) {
        if (ref.isOn) return true;
      }
    }
    if (auditOpen && auditDetail && isOnStatus(auditDetail.status)) {
      return true;
    }
    return false;
  }

  function stopDurationTimer(): void {
    if (durationTimer) {
      win.clearInterval(durationTimer);
      durationTimer = 0;
    }
  }

  function tickDurations(): void {
    if (doc.hidden || (!popoverOpen && !auditOpen)) {
      stopDurationTimer();
      return;
    }
    const now = Date.now();
    let anyActive = false;
    if (popoverOpen) {
      for (const ref of rowRefs.values()) {
        if (!ref.isOn) continue;
        anyActive = true;
        const durs = computeDurations(ref.call, now);
        setText(ref.durEl, formatDuration(durs.displayMs));
      }
    }
    if (auditOpen && auditDetail && isOnStatus(auditDetail.status)) {
      anyActive = true;
      if (auditTab === "meta" && metaDurValueEl) {
        const durs = computeDurations(auditDetail, now);
        setText(
          metaDurValueEl,
          `queue ${formatDuration(durs.queueMs)} · exec ${formatDuration(durs.execMs)}`,
        );
      }
    }
    if (!anyActive) {
      stopDurationTimer();
    }
  }

  function syncDurationTimer(): void {
    const want = !doc.hidden && (popoverOpen || auditOpen) && hasLiveVisibleCall();
    if (want && !durationTimer) {
      durationTimer = win.setInterval(tickDurations, DURATION_TICK_MS);
    } else if (!want && durationTimer) {
      stopDurationTimer();
    }
  }

  function renderMatrixChrome(): void {
    syncSessionToggle();
    const calls = snapshot ? snapshot.calls : [];
    const cap = snapshot ? snapshot.capacity : 50;
    const onCount = snapshot ? snapshot.on_count : 0;
    let errInView = 0;
    let onInView = 0;
    for (const c of calls) {
      if (isOnStatus(c.status)) onInView++;
      if (isErrStatus(c.status)) errInView++;
    }

    const sumText =
      onCount > 0
        ? t("js.ep.sum.on", onCount, calls.length, cap)
        : t("js.ep.sum.idle", calls.length, cap);
    setText(sumEl, sumText);
    setAttr(sumEl, "data-tone", onCount > 0 ? "on" : "idle");

    setText(capTotVal, String(snapshot ? snapshot.total_recorded : 0));
    setText(capEvVal, String(snapshot ? snapshot.evicted_count : 0));

    setText(fAllBtn, t("js.ep.filter.all", calls.length));
    setAttr(fAllBtn, "aria-pressed", filter === "all" ? "true" : "false");

    setText(fOnBtn, t("js.ep.filter.on", onInView));
    setAttr(fOnBtn, "aria-pressed", filter === "on" ? "true" : "false");

    setText(fErrBtn, t("js.ep.filter.err", errInView));
    setAttr(fErrBtn, "aria-pressed", filter === "err" ? "true" : "false");
    setClass(fErrBtn, errInView > 0 ? "ep-fchip ep-is-err" : "ep-fchip");
  }

  function renderMatrix(): void {
    if (!popoverOpen) return;
    renderMatrixChrome();
    refreshBtn.classList.toggle("ep-spin", listBusy);

    if (!snapshot) {
      for (const ref of rowRefs.values()) ref.tr.remove();
      rowRefs.clear();
      emptyEl.hidden = false;
      setText(emptyEl, listError ? t("js.ep.load.fail", listError) : t("js.ep.loading"));
      syncDurationTimer();
      return;
    }

    const list = currentFiltered();
    if (list.length === 0) {
      for (const ref of rowRefs.values()) ref.tr.remove();
      rowRefs.clear();
      emptyEl.hidden = false;
      setText(emptyEl, listError ? t("js.ep.load.fail", listError) : t("js.ep.empty"));
      syncDurationTimer();
      return;
    }

    emptyEl.hidden = true;
    const nowMs = Date.now();
    const keepIds = new Set<string>();
    for (const c of list) keepIds.add(c.id);

    for (const [id, ref] of rowRefs.entries()) {
      if (!keepIds.has(id)) {
        ref.tr.remove();
        rowRefs.delete(id);
      }
    }

    for (let i = 0; i < list.length; i++) {
      const c = list[i]!;
      let ref = rowRefs.get(c.id);
      if (!ref) {
        ref = createRow(doc, t, c);
        rowRefs.set(c.id, ref);
      }
      patchRow(ref, c, auditOpen && selectedId === c.id, nowMs, t);
      const currentAtIndex = tbody.children[i] ?? null;
      if (currentAtIndex !== ref.tr) {
        tbody.insertBefore(ref.tr, currentAtIndex);
      }
    }

    syncDurationTimer();
  }

  const popupCtx: AuditPopupContext = {
    doc,
    win,
    popEl,
    t,
    dom: auditDom,
    isNarrow,
    currentFiltered,
    isAuditOpen: () => auditOpen,
    getSelectedId: () => selectedId,
    getAuditDetail: () => auditDetail,
    getAuditError: () => auditError,
    isAuditEvicted: () => auditEvicted,
    getAuditTab: () => auditTab,
    getWrapLines: () => wrapLines,
    getDragPos: () => dragPos,
    setMetaDurValueEl: (el) => {
      metaDurValueEl = el;
    },
    syncDurationTimer,
  };

  function placeAuditWin(): void {
    placeAuditWinWith(popupCtx);
  }

  function renderAuditPopup(preserveScroll = false): void {
    renderAuditPopupWith(popupCtx, preserveScroll);
  }

  // --- Data Fetching ---
  function fetchList(): void {
    if (!win.fetch) return;
    if (listBusy) {
      listPending = true;
      return;
    }
    const seq = ++listSeq;
    listBusy = true;
    listPending = false;
    if (popoverOpen) refreshBtn.classList.add("ep-spin");

    const rid = onlyCurrentSession ? host.getSessionId() : "";
    const url = rid
      ? `/api/ephemeral/calls?session=${encodeURIComponent(rid)}`
      : "/api/ephemeral/calls";

    win
      .fetch(url, { credentials: "same-origin", cache: "no-store" })
      .then((res) => {
        if (res.status === 404) {
          host.onUnavailable();
          return null;
        }
        if (!res.ok) {
          throw new Error(`HTTP ${res.status}`);
        }
        return res.json() as Promise<EphemeralCallList>;
      })
      .then((data) => {
        if (seq !== listSeq || !data) return;
        snapshot = data;
        listError = "";
        const cap = data.capacity || 50;
        const retained = Math.max(0, Math.min(cap, (data.total_recorded || 0) - (data.evicted_count || 0)));
        host.onBadgeUpdate(
          data.on_count || 0,
          data.err_count || 0,
          retained,
          cap,
        );
        if (popoverOpen) {
          renderMatrix();
          host.onPlacePopover();
        }
        if (auditOpen && selectedId) {
          renderAuditPopup(true);
        }
      })
      .catch((err: unknown) => {
        if (seq !== listSeq) return;
        listError = err instanceof Error ? err.message : "error";
        if (popoverOpen) renderMatrix();
      })
      .finally(() => {
        if (seq !== listSeq) return;
        listBusy = false;
        refreshBtn.classList.remove("ep-spin");
        if (listPending && popoverOpen) {
          listPending = false;
          fetchList();
        }
      });
  }

  function fetchDetail(id: string, autoTab: boolean): void {
    if (!id || !win.fetch) return;
    const seq = ++auditSeq;
    win
      .fetch(`/api/ephemeral/calls/${encodeURIComponent(id)}`, {
        credentials: "same-origin",
        cache: "no-store",
      })
      .then(async (res): Promise<{ evicted: true } | { evicted: false; detail: EphemeralCallDetail }> => {
        if (res.status === 404) {
          return { evicted: true };
        }
        if (!res.ok) {
          throw new Error(`HTTP ${res.status}`);
        }
        const detail = (await res.json()) as EphemeralCallDetail;
        return { evicted: false, detail };
      })
      .then((result) => {
        if (seq !== auditSeq || selectedId !== id) return;
        if (result.evicted) {
          auditDetail = null;
          auditEvicted = true;
          auditError = "";
          renderAuditPopup(false);
          return;
        }
        auditDetail = result.detail;
        auditEvicted = false;
        auditError = "";
        if (autoTab) {
          auditTab = pickDefaultTab(result.detail);
        }
        if (popoverOpen) renderMatrix();
        renderAuditPopup(!autoTab);
      })
      .catch((err: unknown) => {
        if (seq !== auditSeq || selectedId !== id) return;
        auditDetail = null;
        auditEvicted = false;
        auditError = err instanceof Error ? err.message : "error";
        renderAuditPopup(false);
      });
  }

  function openAuditRow(id: string): void {
    if (!id) return;
    const changed = selectedId !== id || !auditOpen;
    selectedId = id;
    auditOpen = true;
    if (changed) {
      auditDetail = null;
      auditError = "";
      auditEvicted = false;
    }
    if (popoverOpen) renderMatrix();
    renderAuditPopup(false);
    fetchDetail(id, true);
  }

  function closeAudit(): void {
    if (!auditOpen) return;
    auditOpen = false;
    auditSeq++;
    auWin.hidden = true;
    metaDurValueEl = null;
    if (popoverOpen) renderMatrix();
    syncDurationTimer();
  }

  // --- Event Listeners ---
  refreshBtn.addEventListener("click", () => {
    fetchList();
    if (auditOpen && selectedId) fetchDetail(selectedId, false);
  });

  closeBtn.addEventListener("click", () => {
    host.onClosePopover();
  });

  filtersEl.addEventListener("click", (e) => {
    const target = e.target as Element | null;
    const fBtn = target && target.closest ? target.closest<HTMLButtonElement>("[data-filter]") : null;
    if (fBtn) {
      const next = fBtn.getAttribute("data-filter") as EphemeralFilter | null;
      if (next === "all" || next === "on" || next === "err") {
        filter = next;
        renderMatrix();
        host.onPlacePopover();
        if (auditOpen) renderAuditPopup(true);
      }
      return;
    }
    const sessBtn =
      target && target.closest ? target.closest<HTMLButtonElement>("[data-cur-sess]") : null;
    if (sessBtn && !sessBtn.disabled) {
      onlyCurrentSession = !onlyCurrentSession;
      syncSessionToggle();
      fetchList();
    }
  });

  tbody.addEventListener("click", (e) => {
    const target = e.target as Element | null;
    const row = target && target.closest ? target.closest<HTMLTableRowElement>("tr.ep-mrow[data-call-id]") : null;
    if (!row) return;
    const id = row.getAttribute("data-call-id") || "";
    if (id) openAuditRow(id);
  });

  tbody.addEventListener("keydown", (e) => {
    if (e.key !== "Enter" && e.key !== " ") return;
    const target = e.target as Element | null;
    const row = target && target.closest ? target.closest<HTMLTableRowElement>("tr.ep-mrow[data-call-id]") : null;
    if (!row) return;
    e.preventDefault();
    const id = row.getAttribute("data-call-id") || "";
    if (id) openAuditRow(id);
  });

  auTabs.addEventListener("click", (e) => {
    const target = e.target as Element | null;
    const tabBtn = target && target.closest ? target.closest<HTMLButtonElement>("[data-ep-tab]") : null;
    if (!tabBtn) return;
    const next = tabBtn.getAttribute("data-ep-tab") as EphemeralAuditTab | null;
    if (next === "prompt" || next === "system" || next === "output" || next === "meta") {
      auditTab = next;
      renderAuditPopup(false);
    }
  });

  auClose.addEventListener("click", () => {
    closeAudit();
  });

  auPrev.addEventListener("click", () => {
    const list = currentFiltered();
    const idx = list.findIndex((c) => c.id === selectedId);
    if (idx > 0 && list[idx - 1]) {
      openAuditRow(list[idx - 1]!.id);
    }
  });

  auNext.addEventListener("click", () => {
    const list = currentFiltered();
    const idx = list.findIndex((c) => c.id === selectedId);
    if (idx >= 0 && idx < list.length - 1 && list[idx + 1]) {
      openAuditRow(list[idx + 1]!.id);
    }
  });

  auWrapBtn.addEventListener("click", () => {
    wrapLines = !wrapLines;
    renderAuditPopup(true);
  });

  auCopyBtn.addEventListener("click", () => {
    if (!auditDetail) return;
    const text = getTabCopyPayload(auditDetail, auditTab);
    if (text && win.navigator.clipboard && win.navigator.clipboard.writeText) {
      win.navigator.clipboard.writeText(text).catch(() => {});
    }
    auCopyBtn.textContent = t("js.ep.au.copied");
    win.clearTimeout(copyTimer);
    copyTimer = win.setTimeout(() => {
      auCopyBtn.textContent = t("js.ep.au.copy");
    }, 1200);
  });

  // Desktop dragging on .au-whd (disabled on narrow bottom sheet)
  let drag: { id: number; ox: number; oy: number } | null = null;
  auWhd.addEventListener("pointerdown", (e) => {
    const target = e.target as Element | null;
    if (e.button !== 0 || isNarrow() || (target && target.closest("button"))) return;
    const rect = auWin.getBoundingClientRect();
    drag = {
      id: e.pointerId,
      ox: e.clientX - rect.left,
      oy: e.clientY - rect.top,
    };
    try {
      auWhd.setPointerCapture(e.pointerId);
    } catch {
      // fallback without capture
    }
  });

  auWhd.addEventListener("pointermove", (e) => {
    if (!drag || e.pointerId !== drag.id) return;
    dragPos = {
      left: e.clientX - drag.ox,
      top: e.clientY - drag.oy,
    };
    placeAuditWin();
  });

  const endDrag = (e: PointerEvent): void => {
    if (drag && e.pointerId === drag.id) drag = null;
  };
  auWhd.addEventListener("pointerup", endDrag);
  auWhd.addEventListener("pointercancel", endDrag);

  const onVisibilityChange = (): void => {
    syncDurationTimer();
  };
  doc.addEventListener("visibilitychange", onVisibilityChange);

  const onResize = (): void => {
    if (auditOpen) placeAuditWin();
  };
  win.addEventListener("resize", onResize);

  const onKeydown = (e: KeyboardEvent): void => {
    if (e.key === "Escape" && auditOpen && !popoverOpen) {
      e.preventDefault();
      e.stopPropagation();
      closeAudit();
    }
  };
  win.addEventListener("keydown", onKeydown);

  return {
    openPopover() {
      popoverOpen = true;
      renderMatrix();
      fetchList();
      if (auditOpen) placeAuditWin();
    },
    closePopover() {
      popoverOpen = false;
      listPending = false;
      syncDurationTimer();
    },
    onRailEvent(_ev: EphemeralRailEvent) {
      if (popoverOpen) {
        fetchList();
      }
      if (auditOpen && selectedId && (!auditDetail || isOnStatus(auditDetail.status))) {
        fetchDetail(selectedId, false);
      }
    },
    onSessionChange(_rid: string) {
      const wasOnly = onlyCurrentSession;
      syncSessionToggle();
      if (popoverOpen && (onlyCurrentSession || wasOnly !== onlyCurrentSession)) {
        fetchList();
      }
    },
    isAuditOpen() {
      return auditOpen;
    },
    closeAudit,
    placeAuditWin,
    destroy() {
      stopDurationTimer();
      win.clearTimeout(copyTimer);
      doc.removeEventListener("visibilitychange", onVisibilityChange);
      win.removeEventListener("resize", onResize);
      win.removeEventListener("keydown", onKeydown);
      auWin.remove();
    },
  };
}
