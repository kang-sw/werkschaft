import {
  computeDurations,
  formatClock,
  formatDuration,
  formatField,
  formatModelEffort,
  formatTokensCell,
  formatUsageMeta,
  statusMeta,
  type EphemeralCallSummary,
} from "./ephemeral-audit-logic.ts";

export type EphemeralTranslate = (key: string, ...args: Array<string | number>) => string;

export interface RowDom {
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

export interface MatrixPopoverDom {
  sumEl: HTMLSpanElement;
  refreshBtn: HTMLButtonElement;
  closeBtn: HTMLButtonElement;
  filtersEl: HTMLDivElement;
  fAllBtn: HTMLButtonElement;
  fOnBtn: HTMLButtonElement;
  fErrBtn: HTMLButtonElement;
  curSessBtn: HTMLButtonElement;
  capTotVal: HTMLElement;
  capEvVal: HTMLElement;
  tbody: HTMLTableSectionElement;
  emptyEl: HTMLDivElement;
}

export interface AuditWindowDom {
  auWin: HTMLElement;
  auWhd: HTMLElement;
  auStatus: HTMLSpanElement;
  auName: HTMLSpanElement;
  auId: HTMLSpanElement;
  auPrev: HTMLButtonElement;
  auNext: HTMLButtonElement;
  auClose: HTMLButtonElement;
  auTabs: HTMLElement;
  auTbar: HTMLDivElement;
  auTbarInfo: HTMLSpanElement;
  auWrapBtn: HTMLButtonElement;
  auCopyBtn: HTMLButtonElement;
  auPanel: HTMLDivElement;
}

const SVG_NS = "http://www.w3.org/2000/svg";

export function createSvgIcon(doc: Document, pathD: string): SVGSVGElement {
  const svg = doc.createElementNS(SVG_NS, "svg");
  svg.setAttribute("class", "i");
  svg.setAttribute("viewBox", "0 0 16 16");
  svg.setAttribute("aria-hidden", "true");
  const path = doc.createElementNS(SVG_NS, "path");
  path.setAttribute("d", pathD);
  svg.appendChild(path);
  return svg;
}

export function setText(el: Node | null, value: string): void {
  if (el && el.textContent !== value) {
    el.textContent = value;
  }
}

export function setAttr(el: Element | null, name: string, value: string): void {
  if (el && el.getAttribute(name) !== value) {
    el.setAttribute(name, value);
  }
}

export function setClass(el: Element | null, cls: string): void {
  if (el && el.className !== cls) {
    el.className = cls;
  }
}

export function buildMatrixPopoverDom(
  doc: Document,
  popEl: HTMLElement,
  t: EphemeralTranslate,
): MatrixPopoverDom {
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

  return {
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
  };
}

export function buildAuditWindowDom(doc: Document, t: EphemeralTranslate): AuditWindowDom {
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

  return {
    auWin,
    auWhd,
    auStatus,
    auName,
    auId,
    auPrev,
    auNext,
    auClose,
    auTabs,
    auTbar,
    auTbarInfo,
    auWrapBtn,
    auCopyBtn,
    auPanel,
  };
}

export function createRow(doc: Document, t: EphemeralTranslate, call: EphemeralCallSummary): RowDom {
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

export function patchRow(
  ref: RowDom,
  call: EphemeralCallSummary,
  selected: boolean,
  nowMs: number,
  t: EphemeralTranslate,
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
