import type { ConversationView, RemoteChatBroker } from "./broker.ts";
import type { ChatMessage, ConversationRecord, HostRecord } from "./types.ts";
import { button, el, setText } from "./ui-dom.ts";
import type { Translate } from "./ui-strings.ts";

const hostNames = (ids: readonly string[] | undefined, hosts: HostRecord[]) =>
  (ids ?? []).map((id) => hosts.find((h) => h.host_id === id)?.host_name || id).join(", ");

/** Daemon rooms are relayed by the member hosts, so browser-only flush controls do not apply. */
export const isDaemonRoom = (room: Pick<ConversationRecord, "fanout_mode">) => room.fanout_mode === "daemon";

/** Compact status badge for a display-only message; empty when forwarding was not stopped. */
export function messageStatus(message: ChatMessage, _hosts: HostRecord[], t: Translate): string {
  switch (message.stop_reason) {
    case "hop_limit": return t("홉 한도 도달");
    case "loop_breaker": return t("루프 방지로 전달 중지");
    case "peer_unsupported": return t("전달되지 않음: {0}").replace("{0}", (message.skipped_hosts ?? []).join(", "));
    case "mesh_unavailable": return t("에이전트 메시 사용 불가");
    case "paused": return t("전달 일시정지됨");
  }
  return message.forwarding_stopped ? t("전달 일시정지됨") : "";
}

/** Group-room chrome: shows who relays replies, toggles the mode when eligible, and explains why it cannot otherwise. */
export function createRoomModeControl(doc: Document, broker: RemoteChatBroker, t: Translate, run: (task: () => Promise<unknown>) => void) {
  const element = el(doc, "div", "rc-room-mode"); element.hidden = true;
  const label = el(doc, "span", "rc-room-mode-label"); label.setAttribute("role", "status");
  let target: { convId: string; mode: "pwa" | "daemon" } | undefined;
  const toggle = button(doc, "", () => { if (target) { const { convId, mode } = target; run(() => broker.setRoomFanoutMode(convId, mode)); } }, "rc-chip-btn rc-room-mode-toggle");
  const note = el(doc, "p", "rc-room-mode-note");
  element.append(label, toggle, note);
  return { element, update(room: ConversationView, hosts: HostRecord[]) {
    element.hidden = room.conv_kind !== "group";
    if (element.hidden) { target = undefined; return; }
    const daemon = isDaemonRoom(room); const eligibility = broker.getRoomFanoutEligibility(room.conv_id);
    target = { convId: room.conv_id, mode: daemon ? "pwa" : "daemon" };
    element.dataset.mode = daemon ? "daemon" : "pwa";
    setText(label, t(daemon ? "호스트가 응답을 전달합니다" : "이 기기가 응답을 전달합니다"));
    setText(toggle, t(daemon ? "이 기기 전달로 전환" : "호스트 전달로 전환"));
    toggle.hidden = !daemon && !eligibility.eligible; toggle.disabled = room.read_only;
    const names = hostNames(eligibility.hosts, hosts);
    setText(note, eligibility.reason === "host_unsupported" ? t("다음 호스트에서 에이전트 메시를 켜고 최신 데몬으로 업데이트해야 합니다: {0}").replace("{0}", names)
      : eligibility.reason === "not_account_host" ? t("모든 호스트를 계정으로 페어링해야 호스트 전달을 쓸 수 있습니다. 계정으로 페어링되지 않은 호스트: {0}").replace("{0}", names) : "");
    note.hidden = !note.textContent;
  } };
}
