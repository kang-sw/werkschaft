// DOM builders and renderers for the Option A+ unified Command Search +
// Mini-Assistant Chat modal. Uses shared .ccomp, mini-session iframe, and
// .ucmd-card visual components without duplicating their styles.

import {
  PREFIX_TABLE,
  type PrefixKey,
  type RankedQuickMatch,
} from "./command-modal-state.ts";
import type {
  BoardPickOrigin,
  CommandResultItem,
  MiniChatState,
  MiniChatUnavailable,
  MiniHarnessSelection,
  UcmdItem,
} from "./command-modal-adapters.ts";
import type { ModelChoice, ModelPicker } from "./model-picker-types.ts";

export type TranslateFn = (key: string, ...args: string[]) => string;

export interface UcmdCardHandle {
  el: HTMLElement;
}

export interface UcmdCardRenderer {
  renderCard(
    item: Record<string, unknown>,
    opts?: {
      doc?: Document;
      query?: string;
      actions?: ReadonlyArray<{ id: string; icon: string; title?: string; ariaLabel?: string }>;
      onActivate?: (item: UcmdItem, ev?: Event) => void;
      onAction?: (actionId: string, item: UcmdItem, ev?: Event) => void;
    },
  ): UcmdCardHandle;
}

export interface ModalElements {
  backdrop: HTMLDivElement;
  dialog: HTMLDivElement;
  titleEl: HTMLElement;
  leadBadge: HTMLElement;
  digestBtn: HTMLButtonElement;
  resetBtn: HTMLButtonElement;
  closeBtn: HTMLButtonElement;
  topHost: HTMLDivElement;
  composerSlot: HTMLDivElement;
  pickerHost: HTMLDivElement;
  quickStrip: HTMLDivElement;
  quickNotice: HTMLButtonElement;
  quickMore: HTMLButtonElement;
  quickList: HTMLDivElement;
  body: HTMLDivElement;
  chatStage: HTMLDivElement;
  unavailableHost: HTMLDivElement;
  digestHost: HTMLDivElement;
  digestConfirmHost: HTMLDivElement;
  welcomeHost: HTMLDivElement;
  frameHost: HTMLDivElement;
  prefixStage: HTMLDivElement;
  prefixHeader: HTMLDivElement;
  prefixNotice: HTMLButtonElement;
  resultList: HTMLDivElement;
  statusLive: HTMLDivElement;
  footHint: HTMLSpanElement;
}

function el<K extends keyof HTMLElementTagNameMap>(
  doc: Document,
  tag: K,
  className?: string,
  text?: string,
): HTMLElementTagNameMap[K] {
  const node = doc.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
}

function hiddenButton(doc: Document, className: string): HTMLButtonElement {
  const btn = el(doc, "button", className);
  btn.type = "button";
  btn.hidden = true;
  return btn;
}

const SVG_NS = "http://www.w3.org/2000/svg";

function createResetIcon(doc: Document): SVGSVGElement | HTMLSpanElement {
  if (typeof doc.createElementNS !== "function") {
    const fallback = el(doc, "span", "cq-reset-icon");
    fallback.setAttribute("aria-hidden", "true");
    return fallback;
  }
  const svg = doc.createElementNS(SVG_NS, "svg");
  svg.setAttribute("class", "cq-reset-icon");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("width", "14");
  svg.setAttribute("height", "14");
  svg.setAttribute("fill", "none");
  svg.setAttribute("stroke", "currentColor");
  svg.setAttribute("stroke-width", "1.9");
  svg.setAttribute("stroke-linecap", "round");
  svg.setAttribute("stroke-linejoin", "round");
  svg.setAttribute("aria-hidden", "true");
  const path = doc.createElementNS(SVG_NS, "path");
  path.setAttribute("d", "M3 4v6h6 M3 10a9 9 0 1 1 1 8");
  svg.append(path);
  return svg;
}

export function createModalShell(doc: Document, tr: TranslateFn): ModalElements {
  const backdrop = el(doc, "div", "cq-back");
  backdrop.id = "cq-back";
  backdrop.hidden = true;

  const dialog = el(doc, "div", "cq-modal cq");
  dialog.id = "cq-modal";
  dialog.setAttribute("role", "dialog");
  dialog.setAttribute("aria-modal", "true");
  dialog.setAttribute("aria-labelledby", "cq-title");
  dialog.tabIndex = -1;

  const head = el(doc, "header", "cq-head");
  const headLeft = el(doc, "div", "cq-head-l");
  const titleEl = el(doc, "h2", "cq-title", tr("js.cq.title"));
  titleEl.id = "cq-title";
  const leadBadge = el(doc, "span", "cq-lead-pill", tr("js.cq.lead.none"));
  headLeft.append(titleEl, leadBadge);

  const headRight = el(doc, "div", "cq-head-r");
  const digestBtn = el(doc, "button", "cq-head-btn cq-digest-trigger", tr("js.cq.digest.btn"));
  digestBtn.type = "button";
  digestBtn.hidden = true;
  const resetBtn = el(doc, "button", "cq-head-btn cq-reset");
  resetBtn.type = "button";
  resetBtn.title = tr("js.cq.reset");
  resetBtn.setAttribute("aria-label", tr("js.cq.reset"));
  resetBtn.disabled = true;
  resetBtn.append(createResetIcon(doc));
  const closeBtn = el(doc, "button", "cq-head-btn cq-close", "\u00d7");
  closeBtn.type = "button";
  closeBtn.title = tr("js.cq.close");
  closeBtn.setAttribute("aria-label", tr("js.cq.close"));
  headRight.append(digestBtn, resetBtn, closeBtn);
  head.append(headLeft, headRight);

  const topHost = el(doc, "div", "cq-top");
  const composerSlot = el(doc, "div", "cq-comp-slot");
  const pickerHost = el(doc, "div", "cq-hpick");
  pickerHost.hidden = true;
  pickerHost.setAttribute("role", "dialog");
  pickerHost.setAttribute("aria-label", tr("js.cq.harness.title"));
  topHost.append(composerSlot, pickerHost);

  const prefixChips = el(doc, "div", "cq-prefix-chips");
  for (const meta of PREFIX_TABLE) {
    const chip = el(doc, "button", "cq-pchip");
    chip.type = "button";
    chip.dataset.cqPrefix = meta.key;
    chip.append(el(doc, "b", "cq-pchip-key", meta.key), el(doc, "span", "cq-pchip-lbl", tr(meta.labelKey)));
    prefixChips.append(chip);
  }

  const quickStrip = el(doc, "div", "cq-qstrip");
  quickStrip.hidden = true;
  const quickMeta = el(doc, "div", "cq-qstrip-hd");
  const quickNotice = hiddenButton(doc, "cq-notice");
  const quickMore = hiddenButton(doc, "cq-qstrip-more");
  quickMore.title = tr("js.cq.quick.more");
  quickMeta.append(
    el(doc, "span", "cq-qstrip-lbl", tr("js.cq.quick.label")),
    quickNotice,
    quickMore,
    el(doc, "span", "cq-qstrip-hint", tr("js.cq.quick.hint")),
  );
  const quickList = el(doc, "div", "cq-qstrip-list");
  quickList.setAttribute("role", "listbox");
  quickList.setAttribute("aria-label", tr("js.cq.quick.label"));
  quickStrip.append(quickMeta, quickList);

  const body = el(doc, "div", "cq-body");

  const chatStage = el(doc, "div", "cq-chat-stage");
  const unavailableHost = el(doc, "div", "cq-banner-slot");
  unavailableHost.hidden = true;
  const digestHost = el(doc, "div", "cq-digest-slot");
  digestHost.hidden = true;
  const digestConfirmHost = el(doc, "div", "cq-confirm-slot");
  digestConfirmHost.hidden = true;
  const welcomeHost = el(doc, "div", "cq-welcome");
  const frameHost = el(doc, "div", "cq-frame-host");
  frameHost.hidden = true;
  chatStage.append(unavailableHost, digestHost, digestConfirmHost, welcomeHost, frameHost);

  const prefixStage = el(doc, "div", "cq-prefix-stage");
  prefixStage.hidden = true;
  const prefixHeader = el(doc, "div", "cq-prefix-hd");
  const prefixNotice = hiddenButton(doc, "cq-notice");
  const resultList = el(doc, "div", "cq-res-list");
  resultList.setAttribute("role", "listbox");
  prefixStage.append(prefixHeader, prefixNotice, resultList);

  body.append(chatStage, prefixStage);

  const foot = el(doc, "footer", "cq-foot");
  const footHint = el(doc, "span", "cq-foot-hint", tr("js.cq.foot.hint"));
  const statusLive = el(doc, "div", "cq-sr");
  statusLive.setAttribute("role", "status");
  statusLive.setAttribute("aria-live", "polite");
  foot.append(footHint, head, statusLive);

  dialog.append(topHost, prefixChips, quickStrip, body, foot);
  backdrop.append(dialog);
  doc.body.append(backdrop);

  return {
    backdrop,
    dialog,
    titleEl,
    leadBadge,
    digestBtn,
    resetBtn,
    closeBtn,
    topHost,
    composerSlot,
    pickerHost,
    quickStrip,
    quickNotice,
    quickMore,
    quickList,
    body,
    chatStage,
    unavailableHost,
    digestHost,
    digestConfirmHost,
    welcomeHost,
    frameHost,
    prefixStage,
    prefixHeader,
    prefixNotice,
    resultList,
    statusLive,
    footHint,
  };
}

// Rows drawn at once. Every match stays reachable: arrow keys, the strip pager
// and the result-list scroll shift the window over the full ranked list.
export const QUICK_WINDOW = 4;
export const RESULT_WINDOW = 60;
const RESULT_ROW_PITCH = 42;

// Moves the window only as far as needed to contain `index`, leaving `lead`
// rows beyond it, and clamps it to the list.
export function windowStart(start: number, index: number, count: number, size: number, lead = 0): number {
  let next = start;
  if (index >= 0 && index < start) next = index - lead;
  else if (index >= start + size) next = index - size + 1 + lead;
  return Math.max(0, Math.min(next, count - size));
}

// A keyboard-generated click reports detail 0.
function pickOrigin(ev?: Event): BoardPickOrigin {
  if (!ev) return "click";
  return ev.type === "click" && (ev as MouseEvent).detail !== 0 ? "click" : "keyboard";
}

function markOption(row: HTMLElement, id: string, index: number, count: number, selected: boolean): void {
  row.dataset.cqKey = id;
  row.setAttribute("role", "option");
  row.setAttribute("aria-posinset", String(index + 1));
  row.setAttribute("aria-setsize", String(count));
  setRowSelected(row, selected);
}

export function setRowSelected(row: HTMLElement, selected: boolean): void {
  row.classList.toggle("is-sel", selected);
  row.setAttribute("aria-selected", String(selected));
}

export function setNotice(btn: HTMLButtonElement, text: string, retryable: boolean): void {
  if (btn.textContent !== text) btn.textContent = text;
  btn.hidden = !text;
  btn.disabled = !retryable;
}

// Redraws rows without dropping keyboard focus: the same control of the same
// row regains focus, and `fallback` runs when that row left the window.
export function redrawKeepingFocus(doc: Document, draw: () => void, rows: () => readonly HTMLElement[], fallback: () => void): void {
  const active = doc.activeElement as HTMLElement | null;
  const key = active?.closest<HTMLElement>(".ucmd-card")?.dataset.cqKey;
  const act = active?.getAttribute("data-act");
  draw();
  if (!active || key === undefined || active.isConnected) return;
  const row = rows().find((r) => r.dataset.cqKey === key);
  const target = row?.querySelector<HTMLElement>(act ? `[data-act="${act}"]` : ".uc-body");
  if (target) target.focus({ preventScroll: true });
  else fallback();
}

export function renderQuickStrip(
  els: ModalElements,
  matches: readonly RankedQuickMatch[],
  start: number,
  selectedIndex: number,
  onPick: (index: number, origin: BoardPickOrigin) => void,
  renderer?: UcmdCardRenderer | null,
): HTMLElement[] {
  const doc = els.quickList.ownerDocument;
  const rows: HTMLElement[] = [];
  els.quickList.replaceChildren();
  els.quickList.classList.add("ucmd-list");
  const shown = matches.slice(start, start + QUICK_WINDOW);
  els.quickMore.hidden = matches.length <= QUICK_WINDOW;
  const range = els.quickMore.hidden ? "" : `${start + 1}-${start + shown.length} / ${matches.length}`;
  els.quickMore.textContent = range;
  els.quickMore.setAttribute("aria-label", `${els.quickMore.title} ${range}`);
  if (!renderer) return rows;
  shown.forEach((m, offset) => {
    const idx = start + offset;
    const btn = renderer.renderCard({
      title: m.title,
      subtitle: m.subtitle,
      badge: shortKindLabel(m.kind),
      badgeTone: "user",
    }, {
      doc,
      actions: [{ id: "go", icon: "go" }],
      onActivate: (_item, ev) => onPick(idx, pickOrigin(ev)),
      onAction: (_id, _item, ev) => onPick(idx, pickOrigin(ev)),
    }).el;
    btn.classList.add("cq-qitem");
    markOption(btn, m.id, idx, matches.length, idx === selectedIndex);
    btn.dataset.qidx = String(idx);
    els.quickList.append(btn);
    rows.push(btn);
  });
  return rows;
}

function shortKindLabel(kind: string): string {
  switch (kind) {
    case "board-topic": return "topic";
    case "board-panel": return "panel";
    case "board-item": return "item";
    case "board-entry": return "entry";
    case "board-answer": return "answer";
    case "board-body": return "topic";
    case "command": return "cmd";
    case "setting": return "set";
    case "session": return "ses";
    default: return kind;
  }
}

export interface PrefixRenderOptions {
  prefix: PrefixKey;
  items: readonly CommandResultItem[];
  start: number;
  selectedIndex: number;
  // Scroll the selected row into view; false while the user is scrolling.
  reveal: boolean;
  rowPitch?: number;
  loading: boolean;
  errorText: string;
  emptyText: string;
  tr: TranslateFn;
  ucmdCard?: UcmdCardRenderer | null;
  onPick: (index: number, origin: BoardPickOrigin) => void;
  onUcmdRun?: (item: UcmdItem) => void;
  onUcmdAsk?: (item: UcmdItem) => void;
  onUcmdEdit?: (item: UcmdItem) => void;
}

// The drawn slice of the result list. Spacers stand in for undrawn rows and
// exist only when the list is longer than one window.
export interface ResultWindow {
  readonly start: number;
  readonly rows: readonly HTMLElement[];
  readonly before: HTMLElement | null;
  readonly after: HTMLElement | null;
}

function spacer(doc: Document, rows: number, pitch: number): HTMLElement {
  const node = el(doc, "div", "cq-res-space");
  node.setAttribute("aria-hidden", "true");
  node.setAttribute("style", `height:${Math.round(rows * pitch)}px`);
  return node;
}

export interface ResultWindowObserver {
  watch(view: ResultWindow, count: number): void;
  pitch(): number;
  disconnect(): void;
}

// Shifts the result window when the user scrolls a spacer into view. Rects come
// from the observer entries, so scrolling adds no listener or layout read.
// Without IntersectionObserver the window still follows the keyboard.
export function createResultWindowObserver(
  win: Window,
  root: HTMLElement,
  onShift: (start: number) => void,
): ResultWindowObserver {
  const Observer = (win as { IntersectionObserver?: typeof IntersectionObserver }).IntersectionObserver;
  const margin = 200;
  let pitch = RESULT_ROW_PITCH;
  let io: IntersectionObserver | null = null;

  function disconnect(): void {
    io?.disconnect();
    io = null;
  }

  return {
    disconnect,
    pitch: () => pitch,
    watch(view, count) {
      disconnect();
      const { before, after, start } = view;
      const shown = view.rows.length;
      if (!Observer || !before || !after || shown === 0) return;
      io = new Observer((entries) => {
        const top = entries.findLast((e) => e.target === before);
        const bottom = entries.findLast((e) => e.target === after);
        const entry = top ?? bottom;
        if (!entry?.rootBounds) return;
        if (top && bottom) {
          const measured = (bottom.boundingClientRect.top - top.boundingClientRect.bottom) / shown;
          if (measured > 0) pitch = measured;
        }
        if (!entries.some((e) => e.isIntersecting)) return;
        const rootTop = entry.rootBounds.top + margin;
        const viewRows = (entry.rootBounds.height - 2 * margin) / pitch;
        const first = top
          ? start + (rootTop - top.boundingClientRect.bottom) / pitch
          : start + shown - (bottom!.boundingClientRect.top - rootTop) / pitch;
        const centered = Math.round(first + (viewRows - RESULT_WINDOW) / 2);
        const next = Math.max(0, Math.min(centered, count - RESULT_WINDOW));
        if (next !== start) onShift(next);
      }, { root, rootMargin: `${margin}px 0px` });
      io.observe(before);
      io.observe(after);
    },
  };
}

export function renderPrefixResults(els: ModalElements, opts: PrefixRenderOptions): ResultWindow {
  const doc = els.resultList.ownerDocument;
  const meta = PREFIX_TABLE.find((p) => p.key === opts.prefix) ?? PREFIX_TABLE[0];
  els.prefixHeader.replaceChildren(
    el(doc, "span", "cq-pbadge", opts.prefix),
    el(doc, "span", "cq-ptitle", opts.tr(meta.labelKey)),
    el(doc, "span", "cq-pdesc", opts.tr(meta.descKey)),
  );

  els.resultList.replaceChildren();

  const rows: HTMLElement[] = [];
  const count = opts.items.length;
  const empty: ResultWindow = { start: 0, rows, before: null, after: null };
  if (opts.loading) {
    els.resultList.append(el(doc, "div", "cq-empty", opts.tr("js.cq.loading")));
    return empty;
  }
  if (opts.errorText) {
    els.resultList.append(el(doc, "div", "cq-empty cq-err", opts.errorText));
    return empty;
  }
  if (count === 0) {
    els.resultList.append(el(doc, "div", "cq-empty", opts.emptyText));
    return empty;
  }

  const start = opts.start;
  const end = Math.min(count, start + RESULT_WINDOW);
  const pitch = opts.rowPitch ?? RESULT_ROW_PITCH;
  const before = count > RESULT_WINDOW ? spacer(doc, start, pitch) : null;
  const after = before ? spacer(doc, count - end, pitch) : null;
  if (before) els.resultList.append(before);

  let ucmdListHost: HTMLDivElement | null = null;

  opts.items.slice(start, end).forEach((item, offset) => {
    const idx = start + offset;
    // Mount Contract 3: reuse shared WsUcmdCard inside .ucmd-list for > user commands.
    if (item.kind === "ucmd" && item.ucmd && opts.ucmdCard && typeof opts.ucmdCard.renderCard === "function") {
      if (!ucmdListHost) {
        ucmdListHost = el(doc, "div", "ucmd-list cq-ucmd-list");
        els.resultList.append(ucmdListHost);
      }
      const cardHandle = opts.ucmdCard.renderCard(
        {
          ...item.ucmd,
          title: item.ucmd.label || item.ucmd.id,
          code: item.ucmd.line,
          badge: item.ucmd.source === "agent" ? "agent" : "user",
          selected: idx === opts.selectedIndex,
        },
        {
          doc,
          actions: [
            { id: "run", icon: "play", title: opts.tr("js.cq.ucmd.run"), ariaLabel: opts.tr("js.cq.ucmd.run") },
            { id: "ask", icon: "ask", title: opts.tr("js.cq.ucmd.ask"), ariaLabel: opts.tr("js.cq.ucmd.ask") },
            { id: "edit", icon: "more", title: opts.tr("js.cq.ucmd.edit"), ariaLabel: opts.tr("js.cq.ucmd.edit") },
          ],
          onActivate: () => opts.onUcmdRun?.(item.ucmd!),
          onAction: (actionId) => {
            if (actionId === "run") opts.onUcmdRun?.(item.ucmd!);
            else if (actionId === "ask") opts.onUcmdAsk?.(item.ucmd!);
            else if (actionId === "edit") opts.onUcmdEdit?.(item.ucmd!);
          },
        },
      );
      const cardEl = cardHandle?.el;
      if (cardEl) {
        cardEl.dataset.ridx = String(idx);
        markOption(cardEl, item.id, idx, count, idx === opts.selectedIndex);
        ucmdListHost.append(cardEl);
        rows.push(cardEl);
        return;
      }
    }

    if (!opts.ucmdCard) return;
    if (!ucmdListHost) {
      ucmdListHost = el(doc, "div", "ucmd-list cq-ucmd-list");
      els.resultList.append(ucmdListHost);
    }
    const row = opts.ucmdCard.renderCard({
      title: item.title,
      subtitle: item.snippet || item.subtitle,
      badge: item.badge || shortKindLabel(item.kind),
      badgeTone: "user",
      cwd: item.meta,
    }, {
      doc,
      actions: [{ id: "go", icon: "go" }],
      onActivate: (_item, ev) => opts.onPick(idx, pickOrigin(ev)),
      onAction: (_id, _item, ev) => opts.onPick(idx, pickOrigin(ev)),
    }).el;
    row.classList.add("cq-row");
    row.dataset.ridx = String(idx);
    markOption(row, item.id, idx, count, idx === opts.selectedIndex);

    ucmdListHost.append(row);
    rows.push(row);
  });

  if (after) els.resultList.append(after);
  if (opts.reveal) revealRow(rows[opts.selectedIndex - start]);
  return { start, rows, before, after };
}

export function revealRow(row: HTMLElement | undefined): void {
  if (row && typeof row.scrollIntoView === "function") row.scrollIntoView({ block: "nearest" });
}

export function renderWelcome(
  els: ModalElements,
  tr: TranslateFn,
  hasLead: boolean,
  unsupported: boolean,
  onInsertPrefix: (prefix: PrefixKey) => void,
): void {
  const doc = els.welcomeHost.ownerDocument;
  els.welcomeHost.replaceChildren();

  const card = el(doc, "div", "cq-welcome-card");
  card.append(el(doc, "h3", "cq-welcome-title", tr("js.cq.chat.welcome.title")));
  const bodyKey = !hasLead
    ? "js.cq.chat.no_lead"
    : unsupported
      ? "js.cq.chat.unsupported"
      : "js.cq.chat.welcome.body";
  card.append(el(doc, "p", "cq-welcome-body", tr(bodyKey)));

  const chips = el(doc, "div", "cq-prefix-chips");
  for (const meta of PREFIX_TABLE) {
    const chip = el(doc, "button", "cq-pchip");
    chip.type = "button";
    chip.append(
      el(doc, "kbd", "cq-pchip-key", meta.key),
      el(doc, "span", "cq-pchip-lbl", tr(meta.labelKey)),
    );
    chip.addEventListener("click", () => onInsertPrefix(meta.key));
    chips.append(chip);
  }
  card.append(chips);
  els.welcomeHost.append(card);
}

export function renderUnavailableBanner(
  els: ModalElements,
  unavailable: MiniChatUnavailable | null | undefined,
  tr: TranslateFn,
  onSwitchHarness: () => void,
  chatError?: string,
  onDismissError?: () => void,
): void {
  const doc = els.unavailableHost.ownerDocument;
  els.unavailableHost.replaceChildren();
  if (unavailable && unavailable.message) {
    els.unavailableHost.hidden = false;
    const box = el(doc, "div", "cq-banner cq-banner-warn");
    box.setAttribute("role", "alert");
    const msg = el(doc, "span", "cq-banner-msg", unavailable.message);
    const btn = el(doc, "button", "cq-banner-act", tr("js.cq.chat.unavailable.switch"));
    btn.type = "button";
    btn.addEventListener("click", onSwitchHarness);
    box.append(msg, btn);
    els.unavailableHost.append(box);
    return;
  }
  if (chatError) {
    els.unavailableHost.hidden = false;
    const box = el(doc, "div", "cq-banner cq-banner-err");
    box.setAttribute("role", "alert");
    const msg = el(doc, "span", "cq-banner-msg", chatError);
    const dismiss = el(doc, "button", "cq-confirm-x", "\u00d7");
    dismiss.type = "button";
    dismiss.setAttribute("aria-label", tr("js.cq.close"));
    dismiss.addEventListener("click", () => onDismissError?.());
    box.append(msg, dismiss);
    els.unavailableHost.append(box);
    return;
  }
  els.unavailableHost.hidden = true;
}

export interface DigestPreviewOptions {
  initialText: string;
  sending: boolean;
  errorText: string;
  tr: TranslateFn;
  onSend: (text: string) => void;
  onCancel: () => void;
}

export function renderDigestPreview(els: ModalElements, opts: DigestPreviewOptions | null): void {
  const doc = els.digestHost.ownerDocument;
  els.digestHost.replaceChildren();
  if (!opts) {
    els.digestHost.hidden = true;
    return;
  }
  els.digestHost.hidden = false;
  const card = el(doc, "div", "cq-digest-card");
  card.append(el(doc, "div", "cq-digest-hd", opts.tr("js.cq.digest.title")));

  const ta = el(doc, "textarea", "cq-digest-input");
  ta.rows = 3;
  ta.value = opts.initialText;
  ta.placeholder = opts.tr("js.cq.digest.placeholder");
  ta.disabled = opts.sending;
  card.append(ta);

  if (opts.errorText) {
    const err = el(doc, "div", "cq-digest-err", opts.errorText);
    err.setAttribute("role", "alert");
    card.append(err);
  }

  const acts = el(doc, "div", "cq-digest-acts");
  const cancelBtn = el(doc, "button", "cq-btn-ghost", opts.tr("js.cq.digest.cancel"));
  cancelBtn.type = "button";
  cancelBtn.disabled = opts.sending;
  cancelBtn.addEventListener("click", opts.onCancel);

  const sendLabel = opts.sending
    ? opts.tr("js.cq.digest.sending")
    : opts.errorText
      ? opts.tr("js.cq.digest.retry")
      : opts.tr("js.cq.digest.send");
  const sendBtn = el(doc, "button", "cq-btn-primary", sendLabel);
  sendBtn.type = "button";
  sendBtn.disabled = opts.sending;
  sendBtn.addEventListener("click", () => opts.onSend(ta.value));

  acts.append(cancelBtn, sendBtn);
  card.append(acts);
  els.digestHost.append(card);
  if (!opts.sending) ta.focus();
}

export function renderDigestConfirmed(
  els: ModalElements,
  info: { to?: string; sent_at?: string } | null,
  tr: TranslateFn,
  onDismiss: () => void,
): void {
  const doc = els.digestConfirmHost.ownerDocument;
  els.digestConfirmHost.replaceChildren();
  if (!info) {
    els.digestConfirmHost.hidden = true;
    return;
  }
  els.digestConfirmHost.hidden = false;
  const card = el(doc, "div", "cq-confirm-card");
  card.setAttribute("role", "status");
  const body = el(doc, "div", "cq-confirm-body");
  body.append(el(doc, "strong", "cq-confirm-title", tr("js.cq.digest.sent")));
  const metaParts = [info.to, info.sent_at].filter(Boolean);
  if (metaParts.length) body.append(el(doc, "span", "cq-confirm-meta", metaParts.join(" · ")));
  const dismiss = el(doc, "button", "cq-confirm-x", "\u00d7");
  dismiss.type = "button";
  dismiss.setAttribute("aria-label", tr("js.cq.close"));
  dismiss.addEventListener("click", onDismiss);
  card.append(body, dismiss);
  els.digestConfirmHost.append(card);
}

export interface HarnessPickerOptions {
  state: MiniChatState;
  tr: TranslateFn;
  errorText?: string;
  onSelect: (sel: MiniHarnessSelection) => void;
  onClose: () => void;
}

export function renderHarnessPicker(els: ModalElements, opts: HarnessPickerOptions): ModelPicker | null {
  const doc = els.pickerHost.ownerDocument;
  els.pickerHost.replaceChildren();

  const wrap = el(doc, "div", "cq-hpick-body");
  wrap.append(el(doc, "div", "cq-hpick-hd", opts.tr("js.cq.harness.title")));

  const currentExplicit = opts.state.explicit?.harness ?? "";
  const list = el(doc, "div", "cq-hpick-list");

  const autoBtn = el(doc, "button", "cq-hpick-opt");
  autoBtn.type = "button";
  autoBtn.classList.toggle("is-on", !currentExplicit);
  autoBtn.append(el(doc, "span", "cq-hpick-name", opts.tr("js.cq.harness.auto")));
  if (opts.state.resolved?.harness) {
    autoBtn.append(el(doc, "span", "cq-hpick-sub", opts.state.resolved.harness));
  }
  autoBtn.addEventListener("click", () => opts.onSelect({ harness: "" }));
  list.append(autoBtn);

  const harnesses = opts.state.available_harnesses ?? [];
  const pickedHarness = currentExplicit || opts.state.resolved?.harness || "";
  const activeOpt = harnesses.find((h) => h.harness === pickedHarness);
  const explicit = currentExplicit ? opts.state.explicit : undefined;
  const resolved = opts.state.resolved?.harness === pickedHarness ? opts.state.resolved : undefined;
  const heldModel = explicit?.model || resolved?.model;
  const heldEffort = explicit?.effort || resolved?.effort;
  const provider = explicit?.provider || resolved?.provider;

  for (const h of harnesses) {
    const btn = el(doc, "button", "cq-hpick-opt");
    btn.type = "button";
    const isOn = currentExplicit === h.harness;
    btn.classList.toggle("is-on", isOn);
    const unavailable = h.available === false;
    if (unavailable) btn.classList.add("is-unavail");
    btn.append(el(doc, "span", "cq-hpick-name", h.label || h.harness));
    if (unavailable) {
      btn.append(el(doc, "span", "cq-hpick-sub cq-err", h.reason || opts.tr("js.cq.harness.unavailable")));
    } else if (h.default_model) {
      btn.append(el(doc, "span", "cq-hpick-sub", h.default_model));
    }
    btn.addEventListener("click", () => {
      opts.onSelect({
        harness: h.harness,
        model: h.default_model ?? "",
        effort: h.default_effort ?? "",
      });
    });
    list.append(btn);
  }
  wrap.append(list);

  let picker: ModelPicker | null = null;
  if (pickedHarness && (heldModel || activeOpt?.models?.length || activeOpt?.efforts?.length)) {
    const controls = el(doc, "div", "cq-hpick-fields");
    let modelSel: HTMLButtonElement | HTMLSelectElement | null = null;
    let effortSel: HTMLSelectElement | null = null;

    // Mini-chat advertises string IDs only. Preserve the held override even
    // when the response lists just harness names or drops a model.
    const ids = new Set(activeOpt?.models);
    const curModel = heldModel || activeOpt?.default_model || activeOpt?.models?.[0] || "";
    if (curModel) ids.add(curModel);
    if (ids.size) {
      const label = opts.tr("js.cq.harness.model");
      const lbl = el(doc, "label", "cq-hpick-field");
      lbl.append(el(doc, "span", "cq-hpick-flbl", label));
      const api = doc.defaultView?.WsModelPicker;
      if (api) {
        const trigger = el(doc, "button", "cq-hpick-sel");
        trigger.type = "button";
        trigger.value = curModel;
        const choices: ModelChoice[] = Array.from(ids, id => ({
          harness: pickedHarness, id, isDefault: activeOpt?.default_model ? id === activeOpt.default_model : undefined,
        }));
        picker = api.attach(trigger, {
          label, tr: opts.tr, choices: () => choices,
          onPick: () => trigger.dispatchEvent(new Event("change", { bubbles: true })),
        });
        modelSel = trigger;
      } else {
        modelSel = el(doc, "select", "cq-hpick-sel");
        for (const id of ids) {
          const option = el(doc, "option", "", id);
          option.value = id;
          modelSel.append(option);
        }
        modelSel.value = curModel;
      }
      lbl.append(modelSel);
      controls.append(lbl);
    }

    if (activeOpt?.efforts?.length) {
      const lbl = el(doc, "label", "cq-hpick-field");
      lbl.append(el(doc, "span", "cq-hpick-flbl", opts.tr("js.cq.harness.effort")));
      effortSel = doc.createElement("select");
      effortSel.className = "cq-hpick-sel";
      const curEffort = heldEffort || activeOpt.default_effort || "";
      const efforts = new Set(activeOpt.efforts);
      if (curEffort) efforts.add(curEffort);
      for (const ef of efforts) {
        const o = doc.createElement("option");
        o.value = ef;
        o.textContent = ef;
        o.selected = ef === curEffort;
        effortSel.append(o);
      }
      lbl.append(effortSel);
      controls.append(lbl);
    }

    const applyBtn = el(doc, "button", "cq-btn-primary cq-hpick-apply", opts.tr("js.cq.harness.apply"));
    applyBtn.type = "button";
    applyBtn.addEventListener("click", () => {
      opts.onSelect({
        harness: pickedHarness,
        provider,
        model: modelSel?.value ?? "",
        effort: effortSel?.value ?? heldEffort ?? "",
      });
    });
    controls.append(applyBtn);
    wrap.append(controls);
  }

  if (opts.errorText) {
    const err = el(doc, "div", "cq-digest-err", opts.errorText);
    err.setAttribute("role", "alert");
    wrap.append(err);
  }

  els.pickerHost.append(wrap);
  return picker;
}
