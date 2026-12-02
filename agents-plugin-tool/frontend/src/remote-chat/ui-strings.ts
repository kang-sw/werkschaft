import type { ContactSession, ConversationRecord, HostRecord, MemberRef, MountOptions, SessionDirectoryEntry } from "./types.ts";

const english: Record<string, string> = {
  "채팅": "Chats", "주소록": "Address book", "PC 추가": "Add PC", "이 PC": "This PC", "새 단톡방": "New group",
  "+ 새 단톡방": "+ New group", "+ 멤버 추가": "+ Add members", "백업/가져오기": "Backup / import", "전송": "Send",
  "← 목록": "← List", "닫기": "Close", "취소": "Cancel", "음소거": "Mute", "음소거 해제": "Unmute",
  "종료됨 (읽기 전용)": "Ended (read only)", "메시지를 입력하세요": "Write a message", "표시할 대화가 없습니다": "No conversations yet",
  "응답 없이 작업이 완료되었습니다": "The turn completed without a reply", "대기열 보관 · 미수신": "Queued · awaiting pickup",
  "CLI 수신 확인": "Received by CLI", "전달 거부됨": "Delivery rejected", "전달하기": "Forward", "건너뛰기": "Skip",
  "+4 hops 계속": "Continue +4 hops", "연속 응답 일시정지": "Automatic replies paused", "알림": "Notifications", "테마": "Theme",
};
export function translator(options: Pick<MountOptions, "locale" | "strings">): (key: string) => string {
  return (key) => options.strings?.[key] ?? (options.locale?.startsWith("en") ? english[key] : undefined) ?? key;
}
export type Translate = ReturnType<typeof translator>;
export function memberKey(member: MemberRef): string { return `${member.host_id}::${member.session_reply_id}`; }
export function metadata(entry?: Pick<SessionDirectoryEntry, "dir_name" | "branch_name">): string {
  return entry ? `${entry.dir_name} · ${entry.branch_name}` : "";
}
export function memberContact(member: MemberRef | undefined, contacts: ContactSession[]): ContactSession | undefined {
  return member ? contacts.find((c) => memberKey(c) === memberKey(member)) : undefined;
}
export function memberContext(member: MemberRef, contacts: ContactSession[], hosts: HostRecord[], compact = false): string {
  const contact = memberContact(member, contacts);
  const host = hosts.find((h) => h.host_id === member.host_id);
  if (!contact) return "";
  return host && !host.is_local ? `${host.host_name} · ${contact.dir_name}${compact ? "" : ` / ${contact.branch_name}`}` : metadata(contact);
}
export function roomTitle(room: ConversationRecord, contacts: ContactSession[], t: Translate): string {
  return room.conv_kind === "group" ? room.room_title || t("새 단톡방") : memberContact(room.members[0], contacts)?.session_label || room.room_title;
}
export function stopped(entry: SessionDirectoryEntry): boolean {
  return entry.status === "stopped" || entry.turn_state === "stopped" || entry.delivery_mode === "stopped";
}
export function harnessShort(harness: string): string {
  return ({ codex: "Co", claude: "Cl", "pi-rpc": "Pi", agy: "Ag", werk: "Wk" } as Record<string, string>)[harness] ?? "Ws";
}
