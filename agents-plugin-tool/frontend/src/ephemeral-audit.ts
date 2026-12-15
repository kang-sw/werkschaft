import {
  computeDurations,
  filterCalls,
  formatBytes,
  formatClock,
  formatDuration,
  formatField,
  formatModeLabel,
  formatModelEffort,
  formatTokensCell,
  formatUsageMeta,
  isErrStatus,
  isOnStatus,
  pickDefaultTab,
  statusMeta,
  truncationOmission,
  truncationSplitLineIndex,
  utf8ByteLength,
  type EphemeralAuditTab,
  type EphemeralBody,
  type EphemeralCallDetail,
  type EphemeralCallList,
  type EphemeralCallSummary,
  type EphemeralFilter,
} from "./lib/ephemeral-audit-logic.ts";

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

interface RowDom {
  tr: HTMLTableRowElement;
  stEl: HTMLSpanElement;
  roleNmEl: HTMLSpanElement;
  rotTagEl: HTMLSpanElement;
  flagDotEl: HTMLSpanElement;
  tierEl: HTMLTableCellElement;
  harEl: HTMLTableCellElement;
  modEl: HTMLTableCellElement;
  tokEl: HTMLTableCellElement;
  durEl: HTMLTableCellElement;
  atEl: HTMLTableCellElement;
  call: EphemeralCallSummary;
  isOn: boolean;
}

const SVG_NS = "http://www.w3.org/2000/svg";
const NARROW_MAX_WIDTH = 1099;
const DURATION_TICK_MS = 500;
const REDACTED_TOKEN_RE = /(\[REDACTED(?::[^\]]+)?\]|\*\*\*)/g;

function createSvgIcon(doc: Document, pathD: string): SVGSVGElement {
  const svg = doc.createElementNS(SVG_NS, "svg");
  svg.setAttribute("class", "i");
  svg.setAttribute("viewBox", "0 0 16 16");
  svg.setAttribute("aria-hidden", "true");
  const path = doc.createElementNS(SVG_NS, "path");
  path.setAttribute("d", pathD);
  svg.appendChild(path);
  return svg;
}

function setText(el: Node | null, value: string): void {
  if (el && el.textContent !== value) {
    el.textContent = value;
  }
}

function setAttr(el: Element | null, name: string, value: string): void {
  if (el && el.getAttribute(name) !== value) {
    el.setAttribute(name, value);
  }
}

function setClass(el: Element | null, cls: string): void {
  if (el && el.className !== cls) {
    el.className = cls;
  }
}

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
  popEl.textContent = "";

  const head = doc.createElement("div");
  head.className = "ep-hd";
  const titleEl = doc.createElement("b");
  titleEl.className = "ep-title";
  titleEl.textContent = t("js.ep.title");
  head.appendChild(titleEl);

  const sumEl = doc.createElement("span");
  sumEl.id = "ep-sum";
  sumEl.className = "ep-sum";
  sumEl.setAttribute("data-tone", "idle");
  head.appendChild(sumEl);

  const spacer = doc.createElement("span");
  spacer.className = "ep-sp";
  head.appendChild(spacer);

  const refreshBtn = doc.createElement("button");
  refreshBtn.type = "button";
  refreshBtn.id = "ep-refresh-btn";
  refreshBtn.className = "ep-ibtn";
  refreshBtn.title = t("js.ep.refresh");
  refreshBtn.setAttribute("aria-label", t("js.ep.refresh"));
  refreshBtn.appendChild(createSvgIcon(doc, "M13 8a5 5 0 1 1-1.3-3.4M13 2.5v2.6h-2.6"));
  head.appendChild(refreshBtn);

  const closeBtn = doc.createElement("button");
  closeBtn.type = "button";
  closeBtn.id = "ep-close-btn";
  closeBtn.className = "ep-ibtn";
  closeBtn.title = t("js.ep.close");
  closeBtn.setAttribute("aria-label", t("js.ep.close"));
  closeBtn.appendChild(createSvgIcon(doc, "M4 4l8 8M12 4l-8 8"));
  head.appendChild(closeBtn);
  popEl.appendChild(head);

  const strip = doc.createElement("div");
  strip.className = "ep-strip";

  const filtersEl = doc.createElement("div");
  filtersEl.id = "ep-filters";
  filtersEl.className = "ep-filters";

  const fAllBtn = doc.createElement("button");
  fAllBtn.type = "button";
  fAllBtn.className = "ep-fchip";
  fAllBtn.setAttribute("data-filter", "all");
  fAllBtn.setAttribute("aria-pressed", "true");

  const fOnBtn = doc.createElement("button");
  fOnBtn.type = "button";
  fOnBtn.className = "ep-fchip";
  fOnBtn.setAttribute("data-filter", "on");
  fOnBtn.setAttribute("aria-pressed", "false");

  const fErrBtn = doc.createElement("button");
  fErrBtn.type = "button";
  fErrBtn.className = "ep-fchip";
  fErrBtn.setAttribute("data-filter", "err");
  fErrBtn.setAttribute("aria-pressed", "false");

  const fDiv = doc.createElement("span");
  fDiv.className = "ep-fdiv";
  fDiv.setAttribute("aria-hidden", "true");

  const curSessBtn = doc.createElement("button");
  curSessBtn.type = "button";
  curSessBtn.className = "ep-fchip";
  curSessBtn.setAttribute("data-cur-sess", "1");
  curSessBtn.setAttribute("aria-pressed", "false");
  curSessBtn.textContent = t("js.ep.filter.session");

  filtersEl.append(fAllBtn, fOnBtn, fErrBtn, fDiv, curSessBtn);
  strip.appendChild(filtersEl);

  const capMetaEl = doc.createElement("div");
  capMetaEl.id = "ep-cap-meta";
  capMetaEl.className = "ep-cap-meta";
  const capTotLbl = doc.createTextNode(`${t("js.ep.cap.total")} `);
  const capTotVal = doc.createElement("b");
  capTotVal.textContent = "0";
  const capSep = doc.createTextNode(` · ${t("js.ep.cap.evicted")} `);
  const capEvVal = doc.createElement("b");
  capEvVal.textContent = "0";
  capMetaEl.append(capTotLbl, capTotVal, capSep, capEvVal);
  strip.appendChild(capMetaEl);
  popEl.appendChild(strip);

  const tableWrap = doc.createElement("div");
  tableWrap.className = "ep-table-wrap";

  const table = doc.createElement("table");
  table.className = "ep-table";
  table.setAttribute("aria-label", t("js.ep.title"));

  const thead = doc.createElement("thead");
  const headRow = doc.createElement("tr");
  const cols: Array<[string, string]> = [
    ["ep-col-st", t("js.ep.col.status")],
    ["ep-col-role", t("js.ep.col.role")],
    ["ep-col-tier", t("js.ep.col.tier")],
    ["ep-col-har", t("js.ep.col.harness")],
    ["ep-col-mod", t("js.ep.col.model")],
    ["ep-col-tok ep-num", t("js.ep.col.tokens")],
    ["ep-col-dur ep-num", t("js.ep.col.duration")],
    ["ep-col-at ep-num", t("js.ep.col.time")],
  ];
  for (const [cls, label] of cols) {
    const th = doc.createElement("th");
    th.className = cls;
    th.textContent = label;
    headRow.appendChild(th);
  }
  thead.appendChild(headRow);
  table.appendChild(thead);

  const tbody = doc.createElement("tbody");
  tbody.id = "ep-tbody";
  table.appendChild(tbody);
  tableWrap.appendChild(table);

  const emptyEl = doc.createElement("div");
  emptyEl.id = "ep-empty";
  emptyEl.className = "ep-empty";
  emptyEl.hidden = true;
  tableWrap.appendChild(emptyEl);
  popEl.appendChild(tableWrap);

  const noteEl = doc.createElement("div");
  noteEl.className = "ep-note";
  const noteLeft = doc.createElement("span");
  noteLeft.textContent = t("js.ep.note.ram");
  const noteRight = doc.createElement("span");
  noteRight.textContent = t("js.ep.note.click");
  noteEl.append(noteLeft, noteRight);
  popEl.appendChild(noteEl);

  // --- Build Separate Floating Audit Window (.au-win.ep-au-win) ---
  const auWin = doc.createElement("section");
  auWin.id = "ep-au-win";
  auWin.className = "au-win ep-au-win";
  auWin.setAttribute("role", "dialog");
  auWin.setAttribute("aria-modal", "false");
  auWin.setAttribute("aria-label", t("js.ep.au.aria"));
  auWin.hidden = true;

  const auWhd = doc.createElement("header");
  auWhd.id = "ep-au-whd";
  auWhd.className = "au-whd";

  const auStatus = doc.createElement("span");
  auStatus.id = "ep-au-status";
  auStatus.className = "ep-st ep-st-cncl";
  auWhd.appendChild(auStatus);

  const auWtitle = doc.createElement("div");
  auWtitle.className = "au-wtitle";
  const auName = doc.createElement("span");
  auName.id = "ep-au-name";
  auName.className = "au-wname";
  const auId = doc.createElement("span");
  auId.id = "ep-au-id";
  auId.className = "ep-au-wid";
  auWtitle.append(auName, auId);
  auWhd.appendChild(auWtitle);

  const auWacts = doc.createElement("div");
  auWacts.className = "au-wacts";

  const auPrev = doc.createElement("button");
  auPrev.type = "button";
  auPrev.id = "ep-au-prev";
  auPrev.className = "au-wbtn";
  auPrev.title = t("js.ep.au.prev");
  auPrev.setAttribute("aria-label", t("js.ep.au.prev"));
  auPrev.textContent = "←";

  const auNext = doc.createElement("button");
  auNext.type = "button";
  auNext.id = "ep-au-next";
  auNext.className = "au-wbtn";
  auNext.title = t("js.ep.au.next");
  auNext.setAttribute("aria-label", t("js.ep.au.next"));
  auNext.textContent = "→";

  const auClose = doc.createElement("button");
  auClose.type = "button";
  auClose.id = "ep-au-close";
  auClose.className = "au-wbtn";
  auClose.title = t("js.ep.close");
  auClose.setAttribute("aria-label", t("js.ep.close"));
  auClose.textContent = "×";

  auWacts.append(auPrev, auNext, auClose);
  auWhd.appendChild(auWacts);
  auWin.appendChild(auWhd);

  const auTabs = doc.createElement("nav");
  auTabs.id = "ep-au-tabs";
  auTabs.className = "au-tabs";
  auTabs.setAttribute("role", "tablist");
  auWin.appendChild(auTabs);

  const auTbar = doc.createElement("div");
  auTbar.id = "ep-au-tbar";
  auTbar.className = "au-tbar";

  const auTbarInfo = doc.createElement("span");
  auTbarInfo.id = "ep-au-tbar-info";
  auTbarInfo.className = "ep-au-tbar-info";

  const auTbarSp = doc.createElement("span");
  auTbarSp.className = "au-tbar-sp";

  const auWrapBtn = doc.createElement("button");
  auWrapBtn.type = "button";
  auWrapBtn.id = "ep-au-wrap";
  auWrapBtn.className = "au-wbtn";
  auWrapBtn.setAttribute("aria-pressed", "true");
  auWrapBtn.textContent = t("js.ep.au.wrap");

  const auCopyBtn = doc.createElement("button");
  auCopyBtn.type = "button";
  auCopyBtn.id = "ep-au-copy";
  auCopyBtn.className = "au-wbtn";
  auCopyBtn.textContent = t("js.ep.au.copy");

  auTbar.append(auTbarInfo, auTbarSp, auWrapBtn, auCopyBtn);
  auWin.appendChild(auTbar);

  const auPanel = doc.createElement("div");
  auPanel.id = "ep-au-panel";
  auPanel.className = "au-panel";
  auPanel.setAttribute("role", "tabpanel");
  auWin.appendChild(auPanel);

  doc.body.appendChild(auWin);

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

  function createRow(call: EphemeralCallSummary): RowDom {
    const tr = doc.createElement("tr");
    tr.className = "ep-mrow";
    tr.setAttribute("data-call-id", call.id);
    tr.tabIndex = 0;

    const tdSt = doc.createElement("td");
    const stEl = doc.createElement("span");
    tdSt.appendChild(stEl);

    const tdRole = doc.createElement("td");
    const roleWrap = doc.createElement("span");
    roleWrap.className = "ep-cell-role";
    const roleNmEl = doc.createElement("span");
    roleNmEl.className = "ep-role-nm";
    const rotTagEl = doc.createElement("span");
    rotTagEl.className = "ep-rot-tag";
    rotTagEl.textContent = "ROT";
    rotTagEl.title = t("js.ep.rot.title");
    rotTagEl.hidden = true;
    const flagDotEl = doc.createElement("span");
    flagDotEl.className = "ep-flag-dot";
    flagDotEl.hidden = true;
    roleWrap.append(roleNmEl, rotTagEl, flagDotEl);
    tdRole.appendChild(roleWrap);

    const tierEl = doc.createElement("td");
    tierEl.className = "ep-cell-mono";

    const harEl = doc.createElement("td");
    harEl.className = "ep-cell-mono";

    const modEl = doc.createElement("td");
    modEl.className = "ep-cell-model";

    const tokEl = doc.createElement("td");
    tokEl.className = "ep-cell-mono ep-num";

    const durEl = doc.createElement("td");
    durEl.className = "ep-cell-mono ep-cell-dur ep-num";

    const atEl = doc.createElement("td");
    atEl.className = "ep-cell-mono ep-num";

    tr.append(tdSt, tdRole, tierEl, harEl, modEl, tokEl, durEl, atEl);
    return {
      tr,
      stEl,
      roleNmEl,
      rotTagEl,
      flagDotEl,
      tierEl,
      harEl,
      modEl,
      tokEl,
      durEl,
      atEl,
      call,
      isOn: false,
    };
  }

  function patchRow(
    ref: RowDom,
    call: EphemeralCallSummary,
    selected: boolean,
    nowMs: number,
  ): void {
    ref.call = call;
    const st = statusMeta(call.status);
    ref.isOn = st.on;

    setClass(ref.tr, selected ? "ep-mrow ep-is-sel" : "ep-mrow");
    setClass(ref.stEl, `ep-st ${st.cls}`);
    setText(ref.stEl, st.code);
    setAttr(ref.stEl, "title", call.status);

    setText(ref.roleNmEl, formatField(call.role));
    const showRot = call.mode === "bounded_rotation";
    if (ref.rotTagEl.hidden !== !showRot) ref.rotTagEl.hidden = !showRot;

    const showFlag = Boolean(call.flags.redacted || call.flags.truncated);
    if (ref.flagDotEl.hidden !== !showFlag) ref.flagDotEl.hidden = !showFlag;
    if (showFlag) {
      const flagParts: string[] = [];
      if (call.flags.redacted) flagParts.push(t("js.ep.flag.redacted"));
      if (call.flags.truncated) flagParts.push(t("js.ep.flag.truncated"));
      const flagTip = flagParts.join(" · ");
      if (ref.flagDotEl.title !== flagTip) ref.flagDotEl.title = flagTip;
    }

    setText(ref.tierEl, formatField(call.tier));
    setText(ref.harEl, formatField(call.harness));

    const modelTxt = formatModelEffort(call.model, call.effort);
    setText(ref.modEl, modelTxt);
    if (ref.modEl.title !== modelTxt) ref.modEl.title = modelTxt;

    setText(ref.tokEl, formatTokensCell(call.usage));
    setAttr(ref.tokEl, "title", formatUsageMeta(call.usage, ""));

    const durs = computeDurations(call, nowMs);
    setClass(
      ref.durEl,
      st.on ? "ep-cell-mono ep-cell-dur ep-num ep-is-live" : "ep-cell-mono ep-cell-dur ep-num",
    );
    setText(ref.durEl, formatDuration(durs.displayMs));

    setText(ref.atEl, formatClock(call.created_at));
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
        ref = createRow(c);
        rowRefs.set(c.id, ref);
      }
      patchRow(ref, c, auditOpen && selectedId === c.id, nowMs);
      const currentAtIndex = tbody.children[i] ?? null;
      if (currentAtIndex !== ref.tr) {
        tbody.insertBefore(ref.tr, currentAtIndex);
      }
    }

    syncDurationTimer();
  }

  // --- Audit Window Rendering ---
  function getBodyForTab(detail: EphemeralCallDetail, tab: EphemeralAuditTab): EphemeralBody | null {
    if (tab === "prompt") return detail.prompt;
    if (tab === "system") return detail.system_prompt;
    if (tab === "output") return detail.output;
    return null;
  }

  function getTabCopyPayload(detail: EphemeralCallDetail, tab: EphemeralAuditTab): string {
    if (tab === "meta") {
      return JSON.stringify(
        {
          id: detail.id,
          seq: detail.seq,
          status: detail.status,
          role: detail.role,
          tier: detail.tier,
          session: detail.session,
          harness: detail.harness,
          model: detail.model,
          effort: detail.effort,
          mode: detail.mode,
          created_at: detail.created_at,
          started_at: detail.started_at,
          ended_at: detail.ended_at,
          usage: detail.usage,
          error_code: detail.error_code,
          flags: detail.flags,
          error: detail.error ? detail.error.text : null,
        },
        null,
        2,
      );
    }
    const body = getBodyForTab(detail, tab);
    return body ? body.text : "";
  }

  function appendBanner(
    parent: DocumentFragment,
    tone: "" | "ep-au-is-err" | "ep-au-is-warn" | "ep-au-is-info",
    text: string,
  ): void {
    const div = doc.createElement("div");
    div.className = tone ? `au-banner ep-au-banner ${tone}` : "au-banner ep-au-banner";
    const span = doc.createElement("span");
    span.textContent = text;
    div.appendChild(span);
    parent.appendChild(div);
  }

  function buildAuditBanners(detail: EphemeralCallDetail, body: EphemeralBody | null): DocumentFragment {
    const frag = doc.createDocumentFragment();
    if (detail.mode === "bounded_rotation") {
      appendBanner(frag, "ep-au-is-info", t("js.ep.au.banner.rot"));
    }
    const errText = detail.error ? detail.error.text : "";
    const errCode = detail.error_code || detail.status;
    if (detail.status === "failed" && detail.flags.rejected) {
      appendBanner(frag, "ep-au-is-err", t("js.ep.au.banner.rejected", errCode, errText || errCode));
    } else if (detail.status === "failed") {
      appendBanner(frag, "ep-au-is-err", t("js.ep.au.banner.failed", errCode, errText || errCode));
    } else if (detail.status === "timed_out") {
      appendBanner(frag, "ep-au-is-warn", t("js.ep.au.banner.timeout", errCode, errText || errCode));
    } else if (detail.status === "cancelled") {
      appendBanner(frag, "", t("js.ep.au.banner.cancelled", errCode, errText || errCode));
    }
    if (body && body.redactions > 0) {
      appendBanner(frag, "ep-au-is-warn", t("js.ep.au.redacted.note", body.redactions));
    }
    return frag;
  }

  function appendRedactedLine(container: HTMLElement, line: string, highlightRedactions: boolean): void {
    if (!highlightRedactions || !line) {
      container.textContent = line || " ";
      return;
    }
    REDACTED_TOKEN_RE.lastIndex = 0;
    let last = 0;
    let matched = false;
    let m: RegExpExecArray | null;
    while ((m = REDACTED_TOKEN_RE.exec(line)) !== null) {
      matched = true;
      if (m.index > last) {
        container.appendChild(doc.createTextNode(line.slice(last, m.index)));
      }
      const chip = doc.createElement("span");
      chip.className = "au-red";
      chip.textContent = m[0];
      container.appendChild(chip);
      last = m.index + m[0].length;
    }
    if (!matched) {
      container.textContent = line;
      return;
    }
    if (last < line.length) {
      container.appendChild(doc.createTextNode(line.slice(last)));
    }
  }

  function buildCodeBody(body: EphemeralBody | null, isActiveCall: boolean): HTMLElement {
    if (body === null) {
      const st = doc.createElement("div");
      st.className = "au-state";
      st.textContent = isActiveCall ? t("js.ep.au.pending") : t("js.ep.au.empty");
      return st;
    }
    if (!body.text) {
      const st = doc.createElement("div");
      st.className = "au-state";
      st.textContent = t("js.ep.au.empty");
      return st;
    }
    const code = doc.createElement("div");
    code.className = wrapLines ? "au-code au-wrap" : "au-code";
    const lines = body.text.split("\n");
    const om = truncationOmission(body);
    const gapAfter = om ? truncationSplitLineIndex(lines, om.keptBytes) : -1;
    const highlightRedactions = body.redactions > 0;

    for (let i = 0; i < lines.length; i++) {
      const row = doc.createElement("div");
      row.className = "au-line";
      const num = doc.createElement("span");
      num.className = "au-lnum";
      num.textContent = String(i + 1);
      const txt = doc.createElement("span");
      txt.className = "au-ltxt";
      appendRedactedLine(txt, lines[i] ?? "", highlightRedactions);
      row.append(num, txt);
      code.appendChild(row);

      if (om && i === gapAfter) {
        const truncRow = doc.createElement("div");
        truncRow.className = "au-trunc-row";
        const span = doc.createElement("span");
        span.textContent = t(
          "js.ep.au.trunc",
          formatBytes(om.omittedBytes),
          formatBytes(om.originalBytes),
          formatBytes(om.keptBytes),
        );
        truncRow.appendChild(span);
        code.appendChild(truncRow);
      }
    }
    return code;
  }

  function buildAuditMeta(detail: EphemeralCallDetail): HTMLElement {
    const grid = doc.createElement("div");
    grid.className = "au-meta";
    metaDurValueEl = null;

    const durs = computeDurations(detail, Date.now());
    const tsParts = [formatClock(detail.created_at)];
    if (detail.started_at != null) tsParts.push(formatClock(detail.started_at));
    if (detail.ended_at != null) tsParts.push(formatClock(detail.ended_at));
    else tsParts.push(t("js.ep.au.meta.inprogress"));

    const statusLine = detail.error_code
      ? `${detail.status} (${detail.error_code})`
      : detail.status;
    const runtimeLine = [
      formatField(detail.harness),
      formatField(detail.model),
      formatField(detail.effort),
    ].join(" · ");

    const rows: Array<{ k: string; v: string; span2?: boolean; isDur?: boolean }> = [
      { k: t("js.ep.au.meta.role"), v: formatField(detail.role) },
      { k: t("js.ep.au.meta.tier"), v: formatField(detail.tier) },
      { k: t("js.ep.au.meta.session"), v: formatField(detail.session) },
      { k: t("js.ep.au.meta.mode"), v: formatModeLabel(detail.mode) },
      { k: t("js.ep.au.meta.runtime"), v: runtimeLine },
      { k: t("js.ep.au.meta.status"), v: statusLine },
      {
        k: t("js.ep.au.meta.durations"),
        v: `queue ${formatDuration(durs.queueMs)} · exec ${formatDuration(durs.execMs)}`,
        isDur: true,
      },
      { k: t("js.ep.au.meta.timestamps"), v: tsParts.join(" → ") },
      {
        k: t("js.ep.au.meta.usage"),
        v: formatUsageMeta(detail.usage, t("js.ep.au.meta.usage.na")),
        span2: true,
      },
    ];
    if (detail.error && detail.error.text) {
      rows.push({
        k: t("js.ep.au.meta.error"),
        v: detail.error.text,
        span2: true,
      });
    }

    for (const r of rows) {
      const kv = doc.createElement("div");
      kv.className = r.span2 ? "au-kv ep-au-span2" : "au-kv";
      const kEl = doc.createElement("span");
      kEl.className = "au-k";
      kEl.textContent = r.k;
      const vEl = doc.createElement("span");
      vEl.className = "au-v";
      vEl.textContent = r.v;
      if (r.isDur) metaDurValueEl = vEl;
      kv.append(kEl, vEl);
      grid.appendChild(kv);
    }
    return grid;
  }

  function renderAuditTabs(detail: EphemeralCallDetail): void {
    auTabs.textContent = "";
    const promptTrunc = Boolean(detail.prompt && detail.prompt.truncated);
    const promptRed = Boolean(detail.prompt && detail.prompt.redactions > 0);
    const sysTrunc = Boolean(detail.system_prompt && detail.system_prompt.truncated);
    const sysRed = Boolean(detail.system_prompt && detail.system_prompt.redactions > 0);
    const outTrunc = Boolean(detail.output && detail.output.truncated);
    const outRed = Boolean(detail.output && detail.output.redactions > 0);

    const defs: Array<{
      id: EphemeralAuditTab;
      label: string;
      badge?: string;
      badgeCls?: string;
    }> = [
      {
        id: "prompt",
        label: t("js.ep.au.tab.prompt"),
        badge: promptTrunc
          ? t("js.ep.au.badge.trunc")
          : promptRed
            ? t("js.ep.au.badge.masked")
            : undefined,
        badgeCls: "ep-au-tab-warn",
      },
      {
        id: "system",
        label: t("js.ep.au.tab.system"),
        badge: sysTrunc
          ? t("js.ep.au.badge.trunc")
          : sysRed
            ? t("js.ep.au.badge.masked")
            : undefined,
        badgeCls: "ep-au-tab-warn",
      },
      {
        id: "output",
        label: detail.flags.rejected
          ? t("js.ep.au.tab.output.rejected")
          : t("js.ep.au.tab.output"),
        badge: detail.flags.rejected
          ? t("js.ep.au.badge.rejected")
          : outTrunc
            ? t("js.ep.au.badge.trunc")
            : outRed
              ? t("js.ep.au.badge.masked")
              : undefined,
        badgeCls: detail.flags.rejected ? "ep-au-tab-err" : "ep-au-tab-warn",
      },
      {
        id: "meta",
        label: t("js.ep.au.tab.meta"),
        badge: detail.error_code || detail.error ? "!" : undefined,
        badgeCls: "ep-au-tab-err",
      },
    ];

    for (const def of defs) {
      const btn = doc.createElement("button");
      btn.type = "button";
      btn.className = "au-tab";
      btn.setAttribute("role", "tab");
      btn.setAttribute("data-ep-tab", def.id);
      btn.setAttribute("aria-selected", auditTab === def.id ? "true" : "false");
      btn.appendChild(doc.createTextNode(def.label));
      if (def.badge) {
        const cnt = doc.createElement("span");
        cnt.className = def.badgeCls ? `au-tab-cnt ${def.badgeCls}` : "au-tab-cnt";
        cnt.textContent = def.badge;
        btn.appendChild(cnt);
      }
      auTabs.appendChild(btn);
    }
  }

  function placeAuditWin(): void {
    if (auWin.hidden) return;
    if (isNarrow()) {
      auWin.style.left = "";
      auWin.style.top = "";
      auWin.style.width = "";
      auWin.style.height = "";
      return;
    }
    const vw = doc.documentElement.clientWidth || win.innerWidth || 1440;
    const vh = doc.documentElement.clientHeight || win.innerHeight || 860;
    const margin = 10;
    const topLimit = 44;
    const botLimit = vh - 34;

    const w = Math.min(560, vw - margin * 2);
    const h = Math.min(510, Math.max(260, botLimit - topLimit));
    auWin.style.width = `${w}px`;
    auWin.style.height = `${h}px`;

    if (dragPos) {
      const dl = Math.max(margin, Math.min(dragPos.left, vw - w - margin));
      const dt = Math.max(topLimit, Math.min(dragPos.top, botLimit - h));
      auWin.style.left = `${Math.round(dl)}px`;
      auWin.style.top = `${Math.round(dt)}px`;
      return;
    }

    const popRect = !popEl.hidden ? popEl.getBoundingClientRect() : null;
    const defaultLeft =
      popRect && popRect.left > 380
        ? Math.max(margin, Math.round(popRect.left - w - 10))
        : Math.max(margin, Math.round((vw - w) / 2 - 40));
    const defaultTop = Math.max(topLimit, Math.round(botLimit - h - 10));
    auWin.style.left = `${defaultLeft}px`;
    auWin.style.top = `${defaultTop}px`;
  }

  function renderAuditPopup(preserveScroll = false): void {
    if (!auditOpen || !selectedId) {
      auWin.hidden = true;
      metaDurValueEl = null;
      syncDurationTimer();
      return;
    }

    const prevScroll = preserveScroll ? auPanel.scrollTop : 0;
    auWin.hidden = false;

    const list = currentFiltered();
    const idx = list.findIndex((c) => c.id === selectedId);
    auPrev.disabled = idx <= 0;
    auNext.disabled = idx < 0 || idx >= list.length - 1;

    if (auditEvicted || auditError) {
      setClass(auStatus, "ep-st ep-st-err");
      setText(auStatus, "ERR");
      setText(auName, selectedId);
      setText(auId, "");
      auTabs.textContent = "";
      auTbar.hidden = true;
      auPanel.textContent = "";
      metaDurValueEl = null;
      const st = doc.createElement("div");
      st.className = "au-state";
      st.textContent = auditEvicted
        ? t("js.ep.au.evicted")
        : t("js.ep.au.load.fail", auditError);
      auPanel.appendChild(st);
      placeAuditWin();
      syncDurationTimer();
      return;
    }

    const d = auditDetail;
    if (!d) {
      setClass(auStatus, "ep-st ep-st-cncl");
      setText(auStatus, "…");
      setText(auName, selectedId);
      setText(auId, "");
      auTabs.textContent = "";
      auTbar.hidden = true;
      auPanel.textContent = "";
      metaDurValueEl = null;
      const st = doc.createElement("div");
      st.className = "au-state";
      st.textContent = t("js.ep.au.loading");
      auPanel.appendChild(st);
      placeAuditWin();
      syncDurationTimer();
      return;
    }

    const stMeta = statusMeta(d.status);
    setClass(auStatus, `ep-st ${stMeta.cls}`);
    setText(auStatus, stMeta.code);

    const runtimeShort = [d.harness, d.model].filter(Boolean).join("/");
    setText(auName, runtimeShort ? `${formatField(d.role)} · ${runtimeShort}` : formatField(d.role));
    setText(auId, `#${d.seq} · ${d.id}`);

    renderAuditTabs(d);

    const isMeta = auditTab === "meta";
    const copyText = getTabCopyPayload(d, auditTab);
    auTbar.hidden = false;
    auWrapBtn.hidden = isMeta;
    setAttr(auWrapBtn, "aria-pressed", wrapLines ? "true" : "false");
    auCopyBtn.disabled = !copyText;

    auPanel.textContent = "";
    metaDurValueEl = null;
    if (isMeta) {
      setText(auTbarInfo, t("js.ep.au.tbar.meta"));
      auPanel.appendChild(buildAuditBanners(d, null));
      auPanel.appendChild(buildAuditMeta(d));
    } else {
      const body = getBodyForTab(d, auditTab);
      if (body && body.text) {
        const bytes = utf8ByteLength(body.text);
        const linesCount = body.text.split("\n").length;
        setText(auTbarInfo, t("js.ep.au.tbar.body", formatBytes(bytes), linesCount));
      } else {
        setText(auTbarInfo, t("js.ep.au.tbar.empty"));
      }
      auPanel.appendChild(buildAuditBanners(d, body));
      auPanel.appendChild(buildCodeBody(body, isOnStatus(d.status)));
    }

    if (preserveScroll) {
      auPanel.scrollTop = prevScroll;
    }
    placeAuditWin();
    syncDurationTimer();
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
