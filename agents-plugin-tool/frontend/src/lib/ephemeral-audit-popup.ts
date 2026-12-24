import {
  computeDurations,
  formatBytes,
  formatClock,
  formatDuration,
  formatField,
  formatModeLabel,
  formatUsageMeta,
  isOnStatus,
  statusMeta,
  truncationOmission,
  truncationSplitLineIndex,
  utf8ByteLength,
  type EphemeralAuditTab,
  type EphemeralBody,
  type EphemeralCallDetail,
  type EphemeralCallSummary,
} from "./ephemeral-audit-logic.ts";
import {
  setAttr,
  setClass,
  setText,
  type AuditWindowDom,
  type EphemeralTranslate,
} from "./ephemeral-audit-dom.ts";

const REDACTED_TOKEN_RE = /(\[REDACTED(?::[^\]]+)?\]|\*\*\*)/g;

export interface AuditPopupContext {
  doc: Document;
  win: Window;
  popEl: HTMLElement;
  t: EphemeralTranslate;
  dom: AuditWindowDom;
  isNarrow: () => boolean;
  currentFiltered: () => EphemeralCallSummary[];
  isAuditOpen: () => boolean;
  getSelectedId: () => string;
  getAuditDetail: () => EphemeralCallDetail | null;
  getAuditError: () => string;
  isAuditEvicted: () => boolean;
  getAuditTab: () => EphemeralAuditTab;
  getWrapLines: () => boolean;
  getDragPos: () => { left: number; top: number } | null;
  setMetaDurValueEl: (el: HTMLElement | null) => void;
  syncDurationTimer: () => void;
}

export function getBodyForTab(
  detail: EphemeralCallDetail,
  tab: EphemeralAuditTab,
): EphemeralBody | null {
  if (tab === "prompt") return detail.prompt;
  if (tab === "system") return detail.system_prompt;
  if (tab === "output") return detail.output;
  return null;
}

export function getTabCopyPayload(detail: EphemeralCallDetail, tab: EphemeralAuditTab): string {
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
  doc: Document,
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

function buildAuditBanners(
  doc: Document,
  t: EphemeralTranslate,
  detail: EphemeralCallDetail,
  body: EphemeralBody | null,
): DocumentFragment {
  const frag = doc.createDocumentFragment();
  if (detail.mode === "bounded_rotation") {
    appendBanner(doc, frag, "ep-au-is-info", t("js.ep.au.banner.rot"));
  }
  const errText = detail.error ? detail.error.text : "";
  const errCode = detail.error_code || detail.status;
  if (detail.status === "failed" && detail.flags.rejected) {
    appendBanner(doc, frag, "ep-au-is-err", t("js.ep.au.banner.rejected", errCode, errText || errCode));
  } else if (detail.status === "failed") {
    appendBanner(doc, frag, "ep-au-is-err", t("js.ep.au.banner.failed", errCode, errText || errCode));
  } else if (detail.status === "timed_out") {
    appendBanner(doc, frag, "ep-au-is-warn", t("js.ep.au.banner.timeout", errCode, errText || errCode));
  } else if (detail.status === "cancelled") {
    appendBanner(doc, frag, "", t("js.ep.au.banner.cancelled", errCode, errText || errCode));
  }
  if (body && body.redactions > 0) {
    appendBanner(doc, frag, "ep-au-is-warn", t("js.ep.au.redacted.note", body.redactions));
  }
  return frag;
}

function appendRedactedLine(
  doc: Document,
  container: HTMLElement,
  line: string,
  highlightRedactions: boolean,
): void {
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

function buildCodeBody(
  doc: Document,
  t: EphemeralTranslate,
  body: EphemeralBody | null,
  isActiveCall: boolean,
  wrapLines: boolean,
): HTMLElement {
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
    appendRedactedLine(doc, txt, lines[i] ?? "", highlightRedactions);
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

function buildAuditMeta(
  doc: Document,
  t: EphemeralTranslate,
  detail: EphemeralCallDetail,
  setMetaDurValueEl: (el: HTMLElement | null) => void,
): HTMLElement {
  const grid = doc.createElement("div");
  grid.className = "au-meta";
  setMetaDurValueEl(null);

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
    if (r.isDur) setMetaDurValueEl(vEl);
    kv.append(kEl, vEl);
    grid.appendChild(kv);
  }
  return grid;
}

function renderAuditTabs(
  doc: Document,
  t: EphemeralTranslate,
  auTabs: HTMLElement,
  detail: EphemeralCallDetail,
  auditTab: EphemeralAuditTab,
): void {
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

export function placeAuditWin(ctx: AuditPopupContext): void {
  const { doc, win, popEl } = ctx;
  const { auWin } = ctx.dom;
  if (auWin.hidden) return;
  if (ctx.isNarrow()) {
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

  const dragPos = ctx.getDragPos();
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

export function renderAuditPopup(ctx: AuditPopupContext, preserveScroll = false): void {
  const { doc, t, dom } = ctx;
  const { auWin, auStatus, auName, auId, auPrev, auNext, auTabs, auTbar, auTbarInfo, auWrapBtn, auCopyBtn, auPanel } = dom;
  const selectedId = ctx.getSelectedId();
  if (!ctx.isAuditOpen() || !selectedId) {
    auWin.hidden = true;
    ctx.setMetaDurValueEl(null);
    ctx.syncDurationTimer();
    return;
  }

  const prevScroll = preserveScroll ? auPanel.scrollTop : 0;
  auWin.hidden = false;

  const list = ctx.currentFiltered();
  const idx = list.findIndex((c) => c.id === selectedId);
  auPrev.disabled = idx <= 0;
  auNext.disabled = idx < 0 || idx >= list.length - 1;

  const auditEvicted = ctx.isAuditEvicted();
  const auditError = ctx.getAuditError();
  if (auditEvicted || auditError) {
    setClass(auStatus, "ep-st ep-st-err");
    setText(auStatus, "ERR");
    setText(auName, selectedId);
    setText(auId, "");
    auTabs.textContent = "";
    auTbar.hidden = true;
    auPanel.textContent = "";
    ctx.setMetaDurValueEl(null);
    const st = doc.createElement("div");
    st.className = "au-state";
    st.textContent = auditEvicted
      ? t("js.ep.au.evicted")
      : t("js.ep.au.load.fail", auditError);
    auPanel.appendChild(st);
    placeAuditWin(ctx);
    ctx.syncDurationTimer();
    return;
  }

  const d = ctx.getAuditDetail();
  if (!d) {
    setClass(auStatus, "ep-st ep-st-cncl");
    setText(auStatus, "…");
    setText(auName, selectedId);
    setText(auId, "");
    auTabs.textContent = "";
    auTbar.hidden = true;
    auPanel.textContent = "";
    ctx.setMetaDurValueEl(null);
    const st = doc.createElement("div");
    st.className = "au-state";
    st.textContent = t("js.ep.au.loading");
    auPanel.appendChild(st);
    placeAuditWin(ctx);
    ctx.syncDurationTimer();
    return;
  }

  const stMeta = statusMeta(d.status);
  setClass(auStatus, `ep-st ${stMeta.cls}`);
  setText(auStatus, stMeta.code);

  const runtimeShort = [d.harness, d.model].filter(Boolean).join("/");
  setText(auName, runtimeShort ? `${formatField(d.role)} · ${runtimeShort}` : formatField(d.role));
  setText(auId, `#${d.seq} · ${d.id}`);

  const auditTab = ctx.getAuditTab();
  renderAuditTabs(doc, t, auTabs, d, auditTab);

  const isMeta = auditTab === "meta";
  const copyText = getTabCopyPayload(d, auditTab);
  const wrapLines = ctx.getWrapLines();
  auTbar.hidden = false;
  auWrapBtn.hidden = isMeta;
  setAttr(auWrapBtn, "aria-pressed", wrapLines ? "true" : "false");
  auCopyBtn.disabled = !copyText;

  auPanel.textContent = "";
  ctx.setMetaDurValueEl(null);
  if (isMeta) {
    setText(auTbarInfo, t("js.ep.au.tbar.meta"));
    auPanel.appendChild(buildAuditBanners(doc, t, d, null));
    auPanel.appendChild(buildAuditMeta(doc, t, d, ctx.setMetaDurValueEl));
  } else {
    const body = getBodyForTab(d, auditTab);
    if (body && body.text) {
      const bytes = utf8ByteLength(body.text);
      const linesCount = body.text.split("\n").length;
      setText(auTbarInfo, t("js.ep.au.tbar.body", formatBytes(bytes), linesCount));
    } else {
      setText(auTbarInfo, t("js.ep.au.tbar.empty"));
    }
    auPanel.appendChild(buildAuditBanners(doc, t, d, body));
    auPanel.appendChild(buildCodeBody(doc, t, body, isOnStatus(d.status), wrapLines));
  }

  if (preserveScroll) {
    auPanel.scrollTop = prevScroll;
  }
  placeAuditWin(ctx);
  ctx.syncDurationTimer();
}
