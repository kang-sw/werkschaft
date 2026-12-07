import type { RemoteChatBroker } from "./broker.ts";
import { setPushPreviewMode } from "./push-prefs.ts";
import { button, el } from "./ui-dom.ts";
import type { Translate } from "./ui-strings.ts";
import type { PushPreviewMode } from "./types.ts";

const modes: readonly (readonly [PushPreviewMode, string, string])[] = [
  ["full", "전체 미리보기", "잠금 화면에 방 이름, 보낸 사람, 메시지 일부를 표시합니다"],
  ["sender_only", "보낸 사람만", "잠금 화면에 방 이름과 보낸 사람만 표시하고 메시지 내용은 숨깁니다"],
  ["generic", "숨김", "잠금 화면에는 새 활동이 있다는 알림만 표시합니다"],
];

/** Radio-style selector for what push notifications reveal on the lock screen; the saved mode is read from the broker. */
export function createPushPreviewSelector(doc: Document, broker: RemoteChatBroker, t: Translate, run: (task: () => Promise<unknown>) => void) {
  const element = el(doc, "div", "rc-push-preview"); element.setAttribute("role", "radiogroup"); element.setAttribute("aria-label", t("알림 미리보기"));
  const options = new Map<PushPreviewMode, HTMLButtonElement>();
  function show(mode: PushPreviewMode) {
    options.forEach((btn, key) => { btn.setAttribute("aria-checked", String(key === mode)); btn.tabIndex = key === mode ? 0 : -1; });
  }
  async function refresh() { show((await broker.getPushPrefs()).preview_mode); }
  for (const [mode, label, description] of modes) {
    const btn = button(doc, "", () => run(async () => {
      show(mode);
      try { await setPushPreviewMode(broker, mode); } catch (cause) { await refresh(); throw cause; }
    }), "rc-push-option");
    btn.setAttribute("role", "radio"); btn.dataset.mode = mode;
    btn.append(el(doc, "strong", "", t(label)), el(doc, "span", "rc-push-option-desc", t(description)));
    options.set(mode, btn); element.append(btn);
  }
  show("full"); run(refresh);
  return { element, refresh };
}
