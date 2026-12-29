import type { ConversationView } from "./broker.ts";
import { button, el } from "./ui-dom.ts";
import type { OverlayHistory } from "./ui-overlay-history.ts";
import type { Translate } from "./ui-strings.ts";

/** The conversation-info sheet owns its focus and history registration together. */
export function createChatInfo(doc: Document, t: Translate, titleBox: HTMLElement, title: HTMLElement, subtitle: HTMLElement,
  pills: HTMLElement, roomMode: { element: HTMLElement }, forwarding: HTMLElement,
  getRoom: () => ConversationView | undefined, add: (id: string) => void, history?: OverlayHistory) {
  const panel = el(doc, "div", "rc-room-panel-backdrop"); panel.hidden = true;
  const sheet = el(doc, "section", "rc-room-panel");
  sheet.setAttribute("role", "dialog"); sheet.setAttribute("aria-label", t("대화 정보")); sheet.tabIndex = -1;
  const trigger = button(doc, "", () => setPanel(!!panel.hidden), "rc-room-trigger");
  trigger.append(title); titleBox.insertBefore(trigger, subtitle);
  const chevron = el(doc, "span", "rc-room-chevron", "▾"); trigger.append(chevron);
  const status = button(doc, "", () => setPanel(!!panel.hidden), "rc-room-status");
  const busy = el(doc, "span", "rc-member-spinner rc-room-busy"); busy.hidden = true; busy.setAttribute("aria-label", t("작업 중"));
  trigger.append(busy);
  const panelAdd = button(doc, t("+ 멤버 추가"), () => { const room = getRoom(); if (room) { setPanel(false); add(room.conv_id); } }, "rc-chip-btn");
  function section(label: string, ...nodes: HTMLElement[]) {
    const part = el(doc, "section", "rc-room-section");
    part.append(el(doc, "h4", "", label), ...nodes); sheet.append(part);
  }
  sheet.append(button(doc, t("닫기"), () => setPanel(false), "rc-room-close"));
  section(t("멤버"), pills, panelAdd);
  section(t("응답 전달"), roomMode.element);
  section("HOP", forwarding);
  panel.append(sheet);
  let destroyed = false;
  let release: ((navigate?: boolean) => void) | undefined;
  let previousFocus: HTMLElement | null = null;
  function setPanel(open: boolean, navigate = true) {
    if (open && (destroyed || getRoom()?.conv_kind !== "group")) return;
    const closing = !open && !panel.hidden;
    if (open && panel.hidden) previousFocus = doc.activeElement as HTMLElement | null;
    if (open && panel.hidden) doc.addEventListener("keydown", dismissPanel);
    else if (!open && !panel.hidden) doc.removeEventListener("keydown", dismissPanel);
    const opening = open && panel.hidden;
    panel.hidden = !open;
    if (closing) { const stop = release; release = undefined; stop?.(navigate); }
    if (opening) release = history?.register(() => setPanel(false));
    trigger.setAttribute("aria-expanded", String(open)); status.setAttribute("aria-expanded", String(open));
    if (open) sheet.focus();
    else if (closing) {
      const restoreFocus = previousFocus;
      previousFocus = null;
      if (restoreFocus?.isConnected) restoreFocus.focus();
    }
  }
  panel.addEventListener("click", (event) => { if (event.target === panel) setPanel(false); });
  function dismissPanel(event: KeyboardEvent) {
    if (event.key === "Escape" && !panel.hidden) { event.preventDefault(); setPanel(false); }
  }
  return { panel, trigger, chevron, status, busy, panelAdd, setPanel,
    destroy() { setPanel(false, false); destroyed = true; } };
}
