import type { HeldRecovery, RecoveryAction } from "./window-capture-contract.ts";
import type { Translate } from "./window-camera.ts";

// Held recovery UI for drafts held after an uncertain send. Each held version is
// shown with its own text; the part it shares with a superseded autosave is
// marked as possibly already delivered, and any matching later message is
// evidence only. The user chooses Keep, Edit or (held) Discard per version;
// this renderer never acts on its own and never touches storage.

export type RecoveryHold = {
  attach(el: HTMLElement, opts: { duration?: number; mode?: string; onConfirm(el: HTMLElement, held: boolean): void }): { destroy(): void };
};
export type HeldRecoveryOptions = {
  t: Translate;
  onAction(id: string, action: RecoveryAction): void;
  // window.WsHoldConfirm; without it Discard stays disabled (fail safe).
  hold?: RecoveryHold | null;
};
export type HeldRecoveryView = { el: HTMLElement; dispose(): void };

export const RECOVERY_HOLD_MS = 1500;

// splitShared locates sharedText inside text: [before, shared, after], or
// null when the text does not contain it verbatim.
export function splitShared(text: string, shared: string): [string, string, string] | null {
  if (!shared) return null;
  const i = text.indexOf(shared);
  return i < 0 ? null : [text.slice(0, i), shared, text.slice(i + shared.length)];
}

export function renderHeldRecovery(doc: Document, items: readonly HeldRecovery[], o: HeldRecoveryOptions): HeldRecoveryView {
  const { t } = o;
  const holds: { destroy(): void }[] = [];
  const mk = <K extends keyof HTMLElementTagNameMap>(tag: K, cls: string, text?: string): HTMLElementTagNameMap[K] => {
    const el = doc.createElement(tag);
    if (cls) el.className = cls;
    if (text !== undefined) el.textContent = text;
    return el;
  };
  const el = mk("section", "wcr");
  el.setAttribute("data-wcr", "");
  el.setAttribute("aria-label", t("js.camera.recovery.title"));
  const head = mk("div", "wcr-hd");
  head.appendChild(mk("span", "wcr-title", t("js.camera.recovery.title")));
  head.appendChild(mk("span", "wcr-count", t("js.camera.recovery.count", items.length)));
  el.appendChild(head);
  el.appendChild(mk("p", "wcr-lede", t("js.camera.recovery.lede")));

  items.forEach((item) => {
    const card = mk("article", "wcr-item");
    card.setAttribute("data-recovery", item.id);
    card.setAttribute("data-source", item.source);
    const top = mk("div", "wcr-item-hd");
    top.appendChild(mk("span", "wcr-src", t(item.source === "protected" ? "js.camera.recovery.protected" : "js.camera.recovery.regular")));
    if (item.possiblyDelivered) {
      const warn = mk("span", "wcr-warn", t("js.camera.recovery.delivered"));
      warn.setAttribute("role", "note");
      top.appendChild(warn);
    }
    card.appendChild(top);

    const body = mk("div", "wcr-text");
    const parts = item.possiblyDelivered ? splitShared(item.text, item.sharedText) : null;
    if (parts) {
      if (parts[0]) body.appendChild(doc.createTextNode(parts[0]));
      const mark = mk("mark", "wcr-shared", parts[1]);
      mark.title = t("js.camera.recovery.delivered");
      body.appendChild(mark);
      if (parts[2]) body.appendChild(doc.createTextNode(parts[2]));
    } else body.textContent = item.text;
    card.appendChild(body);
    if (item.possiblyDelivered && item.sharedText && !parts) {
      const shared = mk("div", "wcr-block wcr-shared-block");
      shared.appendChild(mk("span", "wcr-block-lbl", t("js.camera.recovery.shared")));
      shared.appendChild(mk("div", "wcr-block-txt", item.sharedText));
      card.appendChild(shared);
    }
    if (item.evidence) {
      const ev = mk("div", "wcr-block wcr-evidence");
      ev.appendChild(mk("span", "wcr-block-lbl", t("js.camera.recovery.evidence")));
      ev.appendChild(mk("div", "wcr-block-txt", item.evidence));
      card.appendChild(ev);
    }

    const acts = mk("div", "wcr-acts");
    let done = false;
    const buttons: HTMLButtonElement[] = [];
    const act = (action: RecoveryAction): void => {
      if (done) return;
      done = true;
      card.setAttribute("data-acted", action);
      buttons.forEach((b) => { b.disabled = true; });
      o.onAction(item.id, action);
    };
    const button = (cls: string, key: string, action: RecoveryAction | null): HTMLButtonElement => {
      const b = mk("button", "wcr-act " + cls, t(key));
      b.type = "button";
      b.setAttribute("data-action", action || "discard");
      if (action) b.addEventListener("click", (e) => { e.preventDefault(); act(action); });
      buttons.push(b);
      acts.appendChild(b);
      return b;
    };
    button("wcr-keep", "js.camera.recovery.keep", "keep");
    button("wcr-edit", "js.camera.recovery.edit", "edit");
    const discard = button("wcr-discard", "js.camera.recovery.discard", null);
    discard.title = t("js.camera.recovery.discard.title");
    if (o.hold) holds.push(o.hold.attach(discard, { duration: RECOVERY_HOLD_MS, mode: "bar", onConfirm: () => act("discard") }));
    else discard.disabled = true;
    card.appendChild(acts);
    el.appendChild(card);
  });

  return {
    el,
    dispose() {
      holds.splice(0).forEach((h) => { try { h.destroy(); } catch { /* detached */ } });
      el.remove();
    },
  };
}
