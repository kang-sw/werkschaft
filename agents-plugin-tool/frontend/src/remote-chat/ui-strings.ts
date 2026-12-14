import { RemoteRequestError } from "./adapters.ts";
import { accountEnglish } from "./ui-strings-account.ts";
import { activityStrings } from "./ui-strings-activity.ts";
import { approverEnglish } from "./ui-strings-approver.ts";
import { attachmentStrings } from "./ui-strings-attachments.ts";
import { meshEnglish } from "./ui-strings-mesh.ts";
import { moveEnglish } from "./ui-strings-move.ts";
import { pushStrings } from "./ui-strings-push.ts";
import { roomStrings } from "./ui-strings-rooms.ts";
import type { BootstrapErrorKind, ContactSession, ConversationRecord, HostRecord, MemberRef, MountOptions, SessionDirectoryEntry } from "./types.ts";

const english: Record<string, string> = {
  "연결됨": "Connected", "재연결 중": "Reconnecting", "연결 끊김": "Disconnected", "재연결": "Reconnect",
  "채팅": "Chats", "주소록": "Address book", "PC 추가": "Add PC", "이 PC": "This PC", "새 단톡방": "New group",
  "+ 새 단톡방": "+ New group", "+ 멤버 추가": "+ Add members", "백업/가져오기": "Backup / import", "전송": "Send",
  "← 목록": "← List", "닫기": "Close", "취소": "Cancel", "음소거": "Mute", "음소거 해제": "Unmute",
  "종료됨 (읽기 전용)": "Ended (read only)", "메시지를 입력하세요": "Write a message", "표시할 대화가 없습니다": "No conversations yet",
  "응답 없이 작업이 완료되었습니다": "The turn completed without a reply", "대기열 보관 · 미수신": "Queued · awaiting pickup",
  "CLI 수신 확인": "Received by CLI", "전달 거부됨": "Delivery rejected", "전달하기": "Forward", "건너뛰기": "Skip",
  "+4 hops 계속": "Continue +4 hops", "연속 응답 일시정지": "Automatic replies paused", "알림": "Notifications", "테마": "Theme",
  "로컬전용": "Local only", "인터랙티브 카드": "Interactive card",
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
  "루트": "Root",
  "원격 노출": "Remote access",
  "이 PC 세션 원격 노출": "Remote access to sessions on this PC",
  "이 PC 연결을 사용할 수 없습니다": "Connection to this PC is unavailable",
  "이 기기의 연결을 해제할까요?": "Unpair this device?",
  "저장": "Save",
  "취소됨": "Cancelled",
  "페어링된 기기": "Paired devices",
  "먼저 Cloudflare 자동 연결 또는 직접 연결을 완료하세요": "Complete Cloudflare automatic setup or direct connection first",
  "Cloudflare 배포 또는 작업이 이미 진행 중입니다": "A Cloudflare deployment or operation is already in progress",
  "다시 검증할 대기 중인 배포가 없습니다": "There is no pending deployment to verify again",
  "대기 중인 배포 정보가 올바르지 않습니다. 전체 재배포를 진행하세요": "Pending deployment details are invalid. Run a full redeploy",
  "Cloudflare 인증이 필요합니다. 먼저 로그인한 뒤 다시 시도하세요": "Cloudflare authentication is required. Sign in first and try again",
  "Worker가 속한 Cloudflare 계정을 선택하세요": "Select the Cloudflare account that owns the Worker",
  "Cloudflare Worker 삭제에 실패했습니다. 잠시 후 다시 시도하세요": "Failed to delete the Cloudflare Worker. Try again shortly",
  "검증·연결만 다시 시도": "Retry verify & connect",
  "전체 재배포": "Full redeploy",
  "원격 연결 끊기 (Worker 유지)": "Disconnect (keep Worker)",
  "Cloudflare Worker 삭제": "Delete Cloudflare Worker",
  "이 Cloudflare Worker가 삭제되고 페어링된 모바일 기기 연결이 모두 해제됩니다. 이 PC의 로컬 에이전트 세션 기록은 그대로 유지됩니다.": "This Cloudflare Worker will be deleted and all paired mobile devices will be revoked. Local agent session history on this PC will remain untouched.",
  "Worker 삭제 확인": "Confirm Worker deletion",
  "HTTPS URL 또는 루프백 IP의 HTTP URL을 입력하세요. 쿼리와 프래그먼트는 사용할 수 없습니다.": "Enter an HTTPS URL or a loopback IP HTTP URL without a query or fragment.",
  "PC 페어링 확인": "Confirm PC pairing",
  "PC를 페어링하거나 주소록에서 세션을 선택해 첫 대화를 여세요.": "Pair a PC or choose a session from the address book to start chatting.",
  "Serve에서 발급한 HTTPS 페어링 링크 또는 ws-pair://v1 URI를 붙여넣으세요. 루프백 HTTP 링크도 지원합니다.": "Paste an HTTPS pairing link or ws-pair://v1 URI from Serve. Loopback HTTP links also work.",
  "Service Worker 알림": "Service Worker notice",
  "Web Push 및 Service Worker 진단": "Web Push and Service Worker diagnostics",
  "권한": "Permission",
  "기본값 복원": "Reset to default",
  "길게 눌러 대화 비우기 (1.5s)": "Hold to clear messages (1.5s)",
  "길게 눌러 채팅방 삭제 (1.5s)": "Hold to delete chat (1.5s)",
  "다시 동기화": "Sync again",
  "다크": "Dark",
  "대화 옵션": "Chat options",
  "데이터 백업 (Zero-Secret)": "Data backup (Zero-Secret)",
  "등록 실패": "Registration failed",
  "라이트": "Light",
  "레거시 URI 복사": "Copy legacy URI",
  "릴레이 보관 기간이 지나 일부 메시지가 만료되었습니다. 다시 동기화하거나 백업을 확인하세요.": "Some messages expired from relay retention. Sync again or check your backup.",
  "모바일 연결 (Serve)": "Connect mobile (Serve)",
  "사용자 지정 PWA Host URL": "Custom PWA host URL",
  "사용할 수 없음": "Unavailable",
  "상태 새로고침": "Refresh status",
  "설정": "Settings",
  "설치된 앱용 페어링 링크 복사": "Copy pairing link for installed app",
  "승인": "Approve",
  "알림 꺼짐": "Notifications off",
  "알림 켜짐": "Notifications on",
  "에이전트와 대화를 시작해 보세요": "Start a conversation with your agents",
  "여기서 페어링하거나, 설치된 홈 화면 앱의 PC 추가에 링크를 붙여넣으세요. iOS에서는 앱과 브라우저의 저장소가 분리되며 Web Push는 설치된 앱에서 지원됩니다.": "Pair here, or paste the link into Add PC in your installed home-screen app. On iOS, app and browser storage are separate, and Web Push requires the installed app.",
  "왼쪽 세션 레일에서 세션을 끌어와 대화를 열 수 있습니다.": "Drag a session from the left session rail to start a chat.",
  "원격 연결 (Serve)": "Remote connection (Serve)",
  "응답 보류": "Hold replies",
  "이 Cloudflare Worker가 삭제되고 페어링된 모바일 기기 연결이 모두 해제됩니다. 이 PC의 에이전트 세션 기록은 그대로 유지됩니다.": "This Cloudflare Worker will be deleted and all paired mobile devices will be revoked. Agent session history on this PC will remain untouched.",
  "이 PC에 연결할까요? 승인하기 전에는 연결되지 않습니다.": "Connect to this PC? No connection is made until you approve.",
  "이 브라우저 환경에서는 오프라인 캐시와 Web Push를 사용할 수 없습니다. 설치된 앱 또는 보안 연결에서 다시 시도하세요.": "Offline cache and Web Push are unavailable in this browser context. Try the installed app or a secure connection.",
  "이력 누락": "History gap",
  "이력 누락 배너 닫기": "Dismiss history gap",
  "적용": "Apply",
  "주소록에서 세션 선택": "Choose a session from the address book",
  "주소록에서 세션을 선택하거나 PC를 추가하세요.": "Choose a session from the address book or add a PC.",
  "준비됨": "Ready",
  "진행 중인 대화가 없습니다": "No active conversations",
  "카메라로 QR을 스캔하면 PWA가 열립니다. 연결할 PC를 확인하고 승인하세요.": "Scan the QR with your camera to open the PWA. Check the PC and approve pairing.",
  "페어링 링크 또는 URI": "Pairing link or URI",
  "페어링 링크가 올바르지 않습니다. PC의 Serve에서 새 링크를 발급하세요.": "Invalid pairing link. Generate a new link in Serve on your PC.",
  "페어링된 PC": "Paired PCs",
  "페어링됨": "Paired",
  "하단 탭": "Bottom tabs",
  "현재 PWA 주소": "Effective PWA URL",
  "화면 테마": "Appearance",
};
// Remote-chat's standalone strings also serve installations without daemon tables.
const connectionStrings: Record<string, string[]> = {
  ko: ["연결됨", "재연결 중", "연결 끊김", "재연결"],
  en: ["Connected", "Reconnecting", "Disconnected", "Reconnect"],
  de: ["Verbunden", "Verbindung wird wiederhergestellt", "Getrennt", "Neu verbinden"],
  es: ["Conectado", "Reconectando", "Desconectado", "Reconectar"],
  fr: ["Connecté", "Reconnexion en cours", "Déconnecté", "Reconnecter"],
  it: ["Connesso", "Riconnessione in corso", "Disconnesso", "Riconnetti"],
  ja: ["接続済み", "再接続中", "切断", "再接続"],
  "pt-br": ["Conectado", "Reconectando", "Desconectado", "Reconectar"],
  ru: ["Подключено", "Переподключение", "Отключено", "Переподключить"],
  "zh-hans": ["已连接", "正在重新连接", "连接已断开", "重新连接"],
  "zh-hant": ["已連線", "正在重新連線", "連線已中斷", "重新連線"],
};
const rejectionStrings: Record<string, string[]> = {
  "ko": ["세션 미연결", "세션 종료됨", "지원되지 않는 세션", "잘못된 요청", "상대 연결 불가", "메시 일시정지", "메시 비활성화", "메시 반복 차단", "원격 연결 미설정", "알 수 없는 세션", "세션 사용 불가", "반복 차단"],
  "en": ["session not bound", "session stopped", "session ineligible", "invalid request", "peer unavailable", "mesh paused", "mesh disabled", "mesh loop blocked", "not remote bound", "unknown session", "session unavailable", "loop blocked"],
  "de": ["Sitzung nicht verbunden", "Sitzung beendet", "Sitzung nicht geeignet", "ungültige Anfrage", "Gegenstelle nicht verfügbar", "Mesh pausiert", "Mesh deaktiviert", "Mesh-Schleife blockiert", "keine Remote-Bindung", "unbekannte Sitzung", "Sitzung nicht verfügbar", "Schleife blockiert"],
  "es": ["sesión sin vincular", "sesión detenida", "sesión no apta", "solicitud no válida", "destinatario no disponible", "malla en pausa", "malla desactivada", "bucle de malla bloqueado", "sin vínculo remoto", "sesión desconocida", "sesión no disponible", "bucle bloqueado"],
  "fr": ["session non liée", "session arrêtée", "session non admissible", "requête invalide", "destinataire indisponible", "maillage en pause", "maillage désactivé", "boucle de maillage bloquée", "liaison distante absente", "session inconnue", "session indisponible", "boucle bloquée"],
  "it": ["sessione non associata", "sessione arrestata", "sessione non idonea", "richiesta non valida", "destinatario non disponibile", "mesh in pausa", "mesh disattivata", "ciclo mesh bloccato", "associazione remota assente", "sessione sconosciuta", "sessione non disponibile", "ciclo bloccato"],
  "ja": ["セッション未接続", "セッション停止", "対象外のセッション", "無効なリクエスト", "相手が利用不可", "メッシュ一時停止", "メッシュ無効", "メッシュループを遮断", "リモート接続未設定", "不明なセッション", "セッション利用不可", "ループを遮断"],
  "pt-br": ["sessão não vinculada", "sessão parada", "sessão inelegível", "solicitação inválida", "destinatário indisponível", "malha pausada", "malha desativada", "ciclo de malha bloqueado", "sem vínculo remoto", "sessão desconhecida", "sessão indisponível", "ciclo bloqueado"],
  "ru": ["сеанс не привязан", "сеанс остановлен", "сеанс не подходит", "недопустимый запрос", "получатель недоступен", "сеть приостановлена", "сеть отключена", "цикл сети заблокирован", "нет удалённой привязки", "неизвестный сеанс", "сеанс недоступен", "цикл заблокирован"],
  "zh-hans": ["会话未绑定", "会话已停止", "会话不符合条件", "无效请求", "对端不可用", "网格已暂停", "网格已禁用", "网格循环已阻止", "未绑定远程连接", "未知会话", "会话不可用", "循环已阻止"],
  "zh-hant": ["工作階段未綁定", "工作階段已停止", "工作階段不符合條件", "無效請求", "對端無法使用", "網格已暫停", "網格已停用", "網格循環已阻止", "未綁定遠端連線", "未知工作階段", "工作階段無法使用", "循環已阻止"],
};
const uxStrings: Record<string, string[]> = {
  "ko": [
    "PC 색상",
    "사용자 지정 색상",
    "자동 색상 복원",
    "작업 중",
    "Enter: 줄바꿈 · Ctrl/⌘+Enter: 전송",
    "무제한 HOP",
    "전달 중지",
    "전달 재개",
    "앱이 열려 있는 동안 자동 재시도"
  ],
  "en": [
    "PC color",
    "Custom color",
    "Reset to auto color",
    "Working",
    "Enter: newline · Ctrl/⌘+Enter: send",
    "Unlimited HOP",
    "Stop forwarding",
    "Resume forwarding",
    "Automatically retry while the app is open"
  ],
  "de": [
    "PC-Farbe",
    "Eigene Farbe",
    "Automatische Farbe",
    "In Arbeit",
    "Enter: neue Zeile · Ctrl/⌘+Enter: senden",
    "Unbegrenzte HOPs",
    "Weiterleitung stoppen",
    "Weiterleitung fortsetzen",
    "Automatisch erneut versuchen, solange die App geöffnet ist"
  ],
  "es": [
    "Color del PC",
    "Color personalizado",
    "Restablecer color automático",
    "Trabajando",
    "Enter: nueva línea · Ctrl/⌘+Enter: enviar",
    "HOP ilimitado",
    "Detener reenvío",
    "Reanudar reenvío",
    "Reintentar automáticamente mientras la app esté abierta"
  ],
  "fr": [
    "Couleur du PC",
    "Couleur personnalisée",
    "Couleur automatique",
    "En cours",
    "Entrée : nouvelle ligne · Ctrl/⌘+Entrée : envoyer",
    "HOP illimités",
    "Arrêter le transfert",
    "Reprendre le transfert",
    "Réessayer automatiquement tant que l’application est ouverte"
  ],
  "it": [
    "Colore del PC",
    "Colore personalizzato",
    "Colore automatico",
    "In elaborazione",
    "Invio: nuova riga · Ctrl/⌘+Invio: invia",
    "HOP illimitati",
    "Interrompi inoltro",
    "Riprendi inoltro",
    "Riprova automaticamente mentre l’app è aperta"
  ],
  "ja": [
    "PC の色",
    "カスタムカラー",
    "自動色に戻す",
    "作業中",
    "Enter: 改行 · Ctrl/⌘+Enter: 送信",
    "無制限 HOP",
    "転送を停止",
    "転送を再開",
    "アプリを開いている間は自動再試行"
  ],
  "pt-br": [
    "Cor do PC",
    "Cor personalizada",
    "Restaurar cor automática",
    "Trabalhando",
    "Enter: nova linha · Ctrl/⌘+Enter: enviar",
    "HOP ilimitado",
    "Parar encaminhamento",
    "Retomar encaminhamento",
    "Tentar automaticamente enquanto o app estiver aberto"
  ],
  "ru": [
    "Цвет ПК",
    "Свой цвет",
    "Автоматический цвет",
    "В работе",
    "Enter: новая строка · Ctrl/⌘+Enter: отправить",
    "Неограниченные HOP",
    "Остановить пересылку",
    "Продолжить пересылку",
    "Автоповтор, пока приложение открыто"
  ],
  "zh-hans": [
    "PC 颜色",
    "自定义颜色",
    "恢复自动颜色",
    "工作中",
    "Enter：换行 · Ctrl/⌘+Enter：发送",
    "无限 HOP",
    "停止转发",
    "恢复转发",
    "应用打开时自动重试"
  ],
  "zh-hant": [
    "PC 色彩",
    "自訂色彩",
    "恢復自動色彩",
    "工作中",
    "Enter：換行 · Ctrl/⌘+Enter：傳送",
    "無限 HOP",
    "停止轉送",
    "恢復轉送",
    "應用程式開啟時自動重試"
  ]
};
// Validate each locale before converting the compact source tables to keyed lookup.
function keyedStrings(table: Record<string, readonly string[]>): Record<string, Record<string, string>> {
  const keys = table.ko!;
  return Object.fromEntries(Object.entries(table).map(([locale, values]) => {
    if (values.length !== keys.length || new Set(keys).size !== keys.length) throw new Error("Invalid remote translation table");
    return [locale, Object.fromEntries(keys.map((key, index) => [key, values[index]!]))];
  }));
}
const connectionLookup = keyedStrings(connectionStrings);
const uxLookup = keyedStrings(uxStrings);
const rejectionLookup = keyedStrings(rejectionStrings);
const activityLookup = keyedStrings(activityStrings);
const roomLookup = keyedStrings(roomStrings);
const attachmentLookup = keyedStrings(attachmentStrings);
const pushLookup = keyedStrings(pushStrings);
export function translator(options: Pick<MountOptions, "locale" | "strings">): (key: string) => string {
  const locale = options.locale?.toLowerCase() ?? "ko";
  const connection = connectionLookup[locale] ?? connectionLookup[locale.split("-")[0]!] ?? connectionLookup.en!;
  const ux = uxLookup[locale] ?? uxLookup[locale.split("-")[0]!] ?? uxLookup.en!;
  const rejection = rejectionLookup[locale] ?? rejectionLookup[locale.split("-")[0]!] ?? rejectionLookup.en!;
  const activity = activityLookup[locale] ?? activityLookup[locale.split("-")[0]!] ?? activityLookup.en!;
  const rooms = roomLookup[locale] ?? roomLookup[locale.split("-")[0]!] ?? roomLookup.en!;
  const attachments = attachmentLookup[locale] ?? attachmentLookup[locale.split("-")[0]!] ?? attachmentLookup.en!;
  const push = pushLookup[locale] ?? pushLookup[locale.split("-")[0]!] ?? pushLookup.en!;
  return (key) => options.strings?.[key] ?? ux[key] ?? rejection[key] ?? connection[key] ?? activity[key] ?? rooms[key] ?? attachments[key] ?? push[key] ?? (options.locale && !options.locale.toLowerCase().startsWith("ko") ? (english[key] ?? accountEnglish[key] ?? approverEnglish[key] ?? moveEnglish[key] ?? meshEnglish[key]) : undefined) ?? key;
}
export type Translate = ReturnType<typeof translator>;
export function formatRemoteError(cause: unknown, t: Translate): string {
  if (cause instanceof RemoteRequestError) {
    switch (cause.code) {
      case "relay_not_configured": return t("먼저 Cloudflare 자동 연결 또는 직접 연결을 완료하세요");
      case "deploy_running": return t("Cloudflare 배포 또는 작업이 이미 진행 중입니다");
      case "no_pending_deploy": return t("다시 검증할 대기 중인 배포가 없습니다");
      case "invalid_pending_deploy": return t("대기 중인 배포 정보가 올바르지 않습니다. 전체 재배포를 진행하세요");
      case "auth_required": return t("Cloudflare 인증이 필요합니다. 먼저 로그인한 뒤 다시 시도하세요");
      case "multiple_accounts_select": return t("Worker가 속한 Cloudflare 계정을 선택하세요");
      case "teardown_failed": return t("Cloudflare Worker 삭제에 실패했습니다. 잠시 후 다시 시도하세요");
    }
    return cause.serverMessage ?? cause.message;
  }
  return cause instanceof Error ? cause.message : String(cause);
}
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
/** Canonical session address: machine / root folder / branch (worktree dir); unknown segments are omitted. */
export function memberSessionPath(member: MemberRef | undefined, contacts: ContactSession[], hosts: HostRecord[]): string {
  const contact = memberContact(member, contacts);
  const host = member ? hosts.find((h) => h.host_id === member.host_id) : undefined;
  const segments = [host?.host_name?.trim() ?? "", (contact?.workspace_name || contact?.dir_name || "").trim()];
  if (contact) {
    const dir = contact.dir_name?.trim() ?? "", workspace = contact.workspace_name?.trim() ?? "", branch = contact.branch_name?.trim() ?? "";
    if (!contact.is_root && workspace && dir && dir !== workspace) segments.push(branch ? `${branch} (${dir})` : dir);
    else if (branch) segments.push(branch);
  }
  return segments.filter(Boolean).join(" / ");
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


export function classifyBootstrapError(cause: unknown, options?: { offline?: boolean }): BootstrapErrorKind {
  const error = cause && typeof cause === "object" ? cause as { name?: unknown; message?: unknown } : undefined;
  const text = [error?.name, error?.message, typeof cause === "string" ? cause : ""].filter((value) => typeof value === "string").join(" ");
  if (/indexeddb|quotaexceedederror|securityerror|invalidstateerror|storage|database/i.test(text)) return "storage";
  if (options?.offline || /network|offline|fetch|dynamic(?:ally)?[ -]import|dynamically imported module|timeout|timed out|ERR_INTERNET_DISCONNECTED/i.test(text)) return "network";
  return "init";
}
