import type { ContactSession, ConversationRecord, HostRecord, MemberRef, MountOptions, SessionDirectoryEntry } from "./types.ts";

const english: Record<string, string> = {
  "채팅": "Chats", "주소록": "Address book", "PC 추가": "Add PC", "이 PC": "This PC", "새 단톡방": "New group",
  "+ 새 단톡방": "+ New group", "+ 멤버 추가": "+ Add members", "백업/가져오기": "Backup / import", "전송": "Send",
  "← 목록": "← List", "닫기": "Close", "취소": "Cancel", "음소거": "Mute", "음소거 해제": "Unmute",
  "종료됨 (읽기 전용)": "Ended (read only)", "메시지를 입력하세요": "Write a message", "표시할 대화가 없습니다": "No conversations yet",
  "응답 없이 작업이 완료되었습니다": "The turn completed without a reply", "대기열 보관 · 미수신": "Queued · awaiting pickup",
  "CLI 수신 확인": "Received by CLI", "전달 거부됨": "Delivery rejected", "전달하기": "Forward", "건너뛰기": "Skip",
  "+4 hops 계속": "Continue +4 hops", "연속 응답 일시정지": "Automatic replies paused", "알림": "Notifications", "테마": "Theme",
  "로컬전용": "Local only",
  "재페어링 필요": "Pair again",
  "종료됨": "Ended",
  "건의 응답 전달 확인": " replies awaiting forwarding",
  "나": "Me",
  "명": " members",
  "에이전트": "Agent",
  "이 채팅방에 추가": "Add to this chat",
  "제외": "Remove",
  "JSON 다운로드": "Download JSON",
  "QR 이미지 업로드": "Upload QR image",
  "QR 코드를 찾을 수 없습니다": "No QR code found",
  "가져오기": "Import",
  "가져올 JSON": "JSON to import",
  "기기 이름 (선택)": "Device name (optional)",
  "단톡방 생성": "Create group",
  "단톡방 이름": "Group name",
  "메시지": "Message",
  "백업 JSON": "Backup JSON",
  "백업 파일 가져오기": "Import backup file",
  "비밀키와 토큰은 백업에 포함되지 않습니다. 새 기기에서는 PC를 다시 페어링하세요.": "Private keys and tokens are excluded from backups. Pair your PCs again on a new device.",
  "원격 PC의 Serve에서 발급한 일회용 QR 또는 URI로 연결하세요": "Connect using a one-time QR code or URI issued by Serve on the remote PC",
  "잘못된 백업 형식": "Invalid backup format",
  "참여 멤버를 선택하세요": "Select members",
  "추가됨": "Added",
  "카메라 QR 스캔": "Scan QR with camera",
  "텍스트 복사": "Copy text",
  "페어링 연결": "Pair device",
  "+ 여기에 놓아 새 채팅방 만들기": "+ Drop here to create a chat",
  "개 세션": " sessions",
  "1회용 기기 페어링": "One-time device pairing",
  "Cloudflare 자동 연결": "Cloudflare automatic setup",
  "Cloudflare로 로그인 & 자동 연결": "Sign in with Cloudflare & connect automatically",
  "Cloudflare에서 workers.dev 하위 도메인을 설정한 뒤 다시 시도하세요": "Set up a workers.dev subdomain in Cloudflare, then try again",
  "Node.js와 npx를 설치한 뒤 다시 시도하세요": "Install Node.js and npx, then try again",
  "PC 이름 (선택)": "PC name (optional)",
  "QR 발급 / 재발급": "Generate / regenerate QR",
  "URI 복사": "Copy URI",
  "고급: 직접 연결 (자가 호스팅 · 사설망 · Tunnel · SSH)": "Advanced: direct connection (self-hosted · private network · Tunnel · SSH)",
  "길게 눌러 연결 해제 (1.5s)": "Hold to unpair (1.5s)",
  "다시 시도": "Try again",
  "로그인 URL 복사": "Copy sign-in URL",
  "로그인 시간이 만료되었습니다. 다시 시도하세요": "Sign-in timed out. Try again",
  "로그인 페이지 열기": "Open sign-in page",
  "배포에 실패했습니다. 계정 권한과 네트워크를 확인한 뒤 다시 시도하세요": "Deployment failed. Check account permissions and your network, then try again",
  "연결 실패": "Connection failed",
  "연결 테스트": "Test connection",
  "연결할 Cloudflare 계정을 선택하세요": "Select a Cloudflare account to connect",
  "오프라인": "Offline",
  "온라인": "Online",
  "원격 노출": "Remote access",
  "이 PC 세션 원격 노출": "Remote access to sessions on this PC",
  "이 PC 연결을 사용할 수 없습니다": "Connection to this PC is unavailable",
  "이 기기의 연결을 해제할까요?": "Unpair this device?",
  "저장": "Save",
  "취소됨": "Cancelled",
  "페어링된 기기": "Paired devices",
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
