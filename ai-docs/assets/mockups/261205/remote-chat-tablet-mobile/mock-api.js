/**
 * Portable mock API & fixture store for the Companion Remote Chat UI mockup.
 *
 * Mirrors the production remote-chat contracts (SessionDirectoryEntry,
 * HostRecord, ConversationRecord, ChatMessage, ServeStatusView, CFDeployStatus,
 * PairCreateResult, PairedDeviceView, DragPayload) while separating visual
 * layout ("tablet" | "mobile") from orthogonal host capabilities.
 */

export const DEFAULT_PWA_ORIGIN = "https://kang-sw.github.io/werkschaft/remote/";

export const VIEW_PRESETS = {
  "desktop-drawer": {
    id: "desktop-drawer",
    label: "데스크톱 드로어",
    layout: "tablet",
    capabilities: {
      serve: true,
      railDragDrop: true,
      closeDrawer: true,
      pwaOriginOverride: true,
    },
  },
  "tablet-pwa": {
    id: "tablet-pwa",
    label: "태블릿 PWA",
    layout: "tablet",
    capabilities: {
      serve: false,
      railDragDrop: false,
      closeDrawer: false,
      pwaOriginOverride: false,
    },
  },
  "mobile-pwa": {
    id: "mobile-pwa",
    label: "모바일 PWA",
    layout: "mobile",
    capabilities: {
      serve: false,
      railDragDrop: false,
      closeDrawer: false,
      pwaOriginOverride: false,
    },
  },
};

export const HARNESS_META = {
  antigravity: { short: "AGY", label: "Antigravity" },
  claude: { short: "CC", label: "Claude Code" },
  codex: { short: "CDX", label: "Codex" },
  cli: { short: "CLI", label: "CLI Worker" },
};

function clone(value) {
  return JSON.parse(JSON.stringify(value));
}

function hashString(str) {
  let h = 2166136261 >>> 0;
  for (let i = 0; i < str.length; i++) {
    h ^= str.charCodeAt(i);
    h = Math.imul(h, 16777619) >>> 0;
  }
  return h;
}

/**
 * Generates a crisp, deterministic 29x29 QR-style inline SVG representing
 * the pairing URL (including finder patterns, timing tracks, alignment box,
 * and deterministic payload bits).
 */
export function generatePairingQrSvg(payload) {
  const size = 29;
  const grid = Array.from({ length: size }, () => Array(size).fill(false));
  const reserved = Array.from({ length: size }, () => Array(size).fill(false));

  function drawFinder(ox, oy) {
    for (let dy = -1; dy <= 7; dy++) {
      for (let dx = -1; dx <= 7; dx++) {
        const x = ox + dx;
        const y = oy + dy;
        if (x < 0 || y < 0 || x >= size || y >= size) continue;
        reserved[y][x] = true;
        const inOuter = dx >= 0 && dx <= 6 && dy >= 0 && dy <= 6;
        const isBorder = dx === 0 || dx === 6 || dy === 0 || dy === 6;
        const isCenter = dx >= 2 && dx <= 4 && dy >= 2 && dy <= 4;
        grid[y][x] = inOuter && (isBorder || isCenter);
      }
    }
  }

  drawFinder(0, 0);
  drawFinder(size - 7, 0);
  drawFinder(0, size - 7);

  // Timing patterns
  for (let i = 8; i < size - 8; i++) {
    reserved[6][i] = true;
    reserved[i][6] = true;
    grid[6][i] = i % 2 === 0;
    grid[i][6] = i % 2 === 0;
  }

  // Alignment pattern at (22, 22)
  for (let dy = -2; dy <= 2; dy++) {
    for (let dx = -2; dx <= 2; dx++) {
      const x = 22 + dx;
      const y = 22 + dy;
      reserved[y][x] = true;
      grid[y][x] =
        Math.abs(dx) === 2 || Math.abs(dy) === 2 || (dx === 0 && dy === 0);
    }
  }

  // Deterministic PRNG seeded by payload
  let seed = hashString(payload || "werkschaft-remote");
  function nextBit() {
    seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
    return (seed >>> 24) & 1;
  }

  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) {
      if (reserved[y][x]) continue;
      // Bias slightly toward balanced 50% fill with checkerboard mask
      const bit = nextBit() ^ (((x + y) % 3 === 0) ? 1 : 0);
      grid[y][x] = Boolean(bit);
    }
  }

  const quiet = 2;
  const total = size + quiet * 2;
  let path = "";
  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) {
      if (grid[y][x]) {
        path += `M${x + quiet},${y + quiet}h1v1h-1z`;
      }
    }
  }

  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${total} ${total}" width="160" height="160" shape-rendering="crispEdges" role="img" aria-label="Scan-to-Open Pairing QR"><rect x="0" y="0" width="${total}" height="${total}" fill="#ffffff"/><path d="${path}" fill="#111216"/></svg>`;
}

export function normalizePwaOrigin(raw) {
  const trimmed = String(raw || "").trim();
  if (!trimmed) return DEFAULT_PWA_ORIGIN;
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol !== "https:" && parsed.protocol !== "http:") {
      return null;
    }
    const cleanPath = parsed.pathname.endsWith("/")
      ? parsed.pathname
      : `${parsed.pathname}/`;
    return `${parsed.origin}${cleanPath}`;
  } catch {
    return null;
  }
}

export function buildPairUrl(origin, token, relayUrl, hostName) {
  const base = normalizePwaOrigin(origin) || DEFAULT_PWA_ORIGIN;
  const params = new URLSearchParams({
    v: "1",
    code: token,
    relay: relayUrl,
    host: hostName,
  });
  return `${base}#pair=${params.toString()}`;
}

function makeBaseHosts() {
  return [
    {
      host_id: "host-local",
      host_name: "MacBook Pro · 메인",
      relay_url: "https://ws-remote-kang-sw.workers.dev",
      last_seq: 142,
      status: "local",
      is_local: true,
      updated_at: "2026-12-05T09:10:00+09:00",
    },
    {
      host_id: "host-studio",
      host_name: "Mac Studio · 작업실",
      relay_url: "https://ws-remote-studio.workers.dev",
      last_seq: 68,
      status: "paired",
      is_local: false,
      paired_at: "2026-12-02T14:20:00+09:00",
      updated_at: "2026-12-05T08:52:00+09:00",
    },
  ];
}

function makeBaseContacts() {
  return [
    {
      host_id: "host-local",
      session_reply_id: "sess-art",
      session_label: "아트",
      dir_name: "devenv",
      branch_name: "develop",
      harness: "antigravity",
      hosted: true,
      binding_mode: "remote_bound",
      delivery_mode: "auto-wake",
      turn_state: "idle",
      status: "running",
      phase: "ready",
      updated_at: "2026-12-05T09:15:00+09:00",
    },
    {
      host_id: "host-local",
      session_reply_id: "sess-main",
      session_label: "메인",
      dir_name: "devenv",
      branch_name: "feat/remote-chat-ui",
      harness: "claude",
      hosted: true,
      binding_mode: "remote_bound",
      delivery_mode: "auto-wake",
      turn_state: "busy",
      status: "running",
      phase: "reply",
      updated_at: "2026-12-05T09:14:00+09:00",
    },
    {
      host_id: "host-local",
      session_reply_id: "sess-sub",
      session_label: "서브",
      dir_name: "devenv",
      branch_name: "fix/pwa-sw-cache",
      harness: "codex",
      hosted: true,
      binding_mode: "local_only",
      delivery_mode: "auto-wake",
      turn_state: "idle",
      status: "running",
      phase: "idle",
      updated_at: "2026-12-05T09:04:00+09:00",
    },
    {
      host_id: "host-local",
      session_reply_id: "sess-remote",
      session_label: "원격",
      dir_name: "werkschaft-relay",
      branch_name: "main",
      harness: "cli",
      hosted: false,
      binding_mode: "remote_bound",
      delivery_mode: "manual-poll",
      turn_state: "idle",
      status: "running",
      phase: "idle",
      updated_at: "2026-12-05T08:48:00+09:00",
    },
    {
      host_id: "host-studio",
      session_reply_id: "sess-build",
      session_label: "빌드러너",
      dir_name: "devenv",
      branch_name: "release/0.55",
      harness: "codex",
      hosted: true,
      binding_mode: "remote_bound",
      delivery_mode: "auto-wake",
      turn_state: "idle",
      status: "running",
      phase: "idle",
      updated_at: "2026-12-05T08:30:00+09:00",
    },
  ];
}

function makeActiveConversations() {
  return [
    {
      conv_id: "conv-dm-art",
      conv_kind: "dm",
      room_title: "",
      members: [{ host_id: "host-local", session_reply_id: "sess-art" }],
      hop_count: 0,
      hop_budget: 4,
      hop_paused: false,
      muted: false,
      auto_flush: false,
      pending_flush_event_ids: [],
      read_only: false,
      unread_count: 1,
      retention_gap: false,
      created_at: "2026-12-05T08:30:00+09:00",
      updated_at: "2026-12-05T09:15:00+09:00",
    },
    {
      conv_id: "conv-grp-ui",
      conv_kind: "group",
      room_title: "Remote Chat 리디자인",
      members: [
        { host_id: "host-local", session_reply_id: "sess-art" },
        { host_id: "host-local", session_reply_id: "sess-main" },
        { host_id: "host-local", session_reply_id: "sess-sub" },
      ],
      hop_count: 2,
      hop_budget: 4,
      hop_paused: false,
      muted: false,
      auto_flush: true,
      pending_flush_event_ids: [],
      read_only: false,
      unread_count: 2,
      retention_gap: false,
      created_at: "2026-12-05T08:40:00+09:00",
      updated_at: "2026-12-05T09:12:00+09:00",
    },
    {
      conv_id: "conv-dm-remote",
      conv_kind: "dm",
      room_title: "",
      members: [{ host_id: "host-local", session_reply_id: "sess-remote" }],
      hop_count: 0,
      hop_budget: 4,
      hop_paused: false,
      muted: false,
      auto_flush: false,
      pending_flush_event_ids: [],
      read_only: false,
      unread_count: 0,
      retention_gap: false,
      created_at: "2026-12-05T08:10:00+09:00",
      updated_at: "2026-12-05T08:50:00+09:00",
    },
    {
      conv_id: "conv-dm-studio",
      conv_kind: "dm",
      room_title: "",
      members: [{ host_id: "host-studio", session_reply_id: "sess-build" }],
      hop_count: 0,
      hop_budget: 4,
      hop_paused: false,
      muted: true,
      auto_flush: false,
      pending_flush_event_ids: [],
      read_only: false,
      unread_count: 0,
      retention_gap: false,
      created_at: "2026-12-04T21:10:00+09:00",
      updated_at: "2026-12-05T08:30:00+09:00",
    },
  ];
}

function makeActiveMessages() {
  return [
    {
      event_id: "evt-101",
      conv_id: "conv-dm-art",
      role: "human",
      text: "드로어 열었을 때 왼쪽 세션 레일이 가려지지 않도록 우측 여백이랑 폭 정리해 줄 수 있어?",
      ts: "2026-12-05T09:11:00+09:00",
      updated_at: "2026-12-05T09:11:00+09:00",
      receipts: [
        {
          host_id: "host-local",
          session_reply_id: "sess-art",
          status: "delivered_to_mailbox",
          updated_at: "2026-12-05T09:11:01+09:00",
        },
      ],
    },
    {
      event_id: "evt-102",
      conv_id: "conv-dm-art",
      role: "agent",
      host_id: "host-local",
      session_reply_id: "sess-art",
      text: "네, 데스크톱 드로어 폭을 min(820px, calc(100% - 272px))로 제한해서 왼쪽 세션 레일(248px)이 항상 완전히 보이도록 잡았습니다. 닫기 × 버튼도 드로어 우측 상단 모서리에 전역 고정했습니다.",
      ts: "2026-12-05T09:12:30+09:00",
      updated_at: "2026-12-05T09:12:30+09:00",
      receipts: [],
    },
    {
      event_id: "evt-103",
      conv_id: "conv-dm-art",
      role: "human",
      text: "좋아. Serve 쪽 QR은 이제 https://kang-sw.github.io/werkschaft/remote/#pair=... 형식으로 바로 스캔해서 열리게 반영됐지?",
      ts: "2026-12-05T09:14:10+09:00",
      updated_at: "2026-12-05T09:14:10+09:00",
      receipts: [
        {
          host_id: "host-local",
          session_reply_id: "sess-art",
          status: "delivered_to_mailbox",
          updated_at: "2026-12-05T09:14:11+09:00",
        },
      ],
    },
    {
      event_id: "evt-104",
      conv_id: "conv-dm-art",
      role: "agent",
      host_id: "host-local",
      session_reply_id: "sess-art",
      text: "맞습니다! 기본 PWA Host URL은 https://kang-sw.github.io/werkschaft/remote/ 로 두고, 커스텀 도메인 오버라이드 입력과 원클릭 복사·기본값 복원까지 Serve 뷰에 배치했습니다.",
      ts: "2026-12-05T09:15:00+09:00",
      updated_at: "2026-12-05T09:15:00+09:00",
      receipts: [],
    },
    // Group conversation
    {
      event_id: "evt-201",
      conv_id: "conv-grp-ui",
      role: "human",
      text: "태블릿 레이아웃이랑 모바일 푸시/팝 네비게이션 구조 최종 점검하자.",
      ts: "2026-12-05T09:05:00+09:00",
      updated_at: "2026-12-05T09:05:00+09:00",
      receipts: [],
    },
    {
      event_id: "evt-202",
      conv_id: "conv-grp-ui",
      role: "agent",
      host_id: "host-local",
      session_reply_id: "sess-main",
      text: "레이아웃은 tablet / mobile 딱 2종으로 분리하고, serve·railDragDrop·closeDrawer·pwaOriginOverride는 hostCapabilities로 주입하도록 정리했습니다.",
      ts: "2026-12-05T09:08:20+09:00",
      updated_at: "2026-12-05T09:08:20+09:00",
      receipts: [],
    },
    {
      event_id: "evt-203",
      conv_id: "conv-grp-ui",
      role: "agent",
      host_id: "host-local",
      session_reply_id: "sess-sub",
      text: "모바일 PWA는 하단 safe-area 탭바(채팅·주소록·설정)와 슬라이드 푸시/팝 채팅 화면으로 동작하며, Service Worker 캐시와 Web Push 상태 배지도 설정 탭에 묶었습니다.",
      ts: "2026-12-05T09:12:00+09:00",
      updated_at: "2026-12-05T09:12:00+09:00",
      receipts: [],
    },
    // CLI manual-poll DM
    {
      event_id: "evt-301",
      conv_id: "conv-dm-remote",
      role: "human",
      text: "Cloudflare Worker 헬스체크랑 릴레이 보관 주기 상태 확인해 줘.",
      ts: "2026-12-05T08:46:00+09:00",
      updated_at: "2026-12-05T08:46:00+09:00",
      receipts: [
        {
          host_id: "host-local",
          session_reply_id: "sess-remote",
          status: "consumed_by_cli",
          updated_at: "2026-12-05T08:47:12+09:00",
        },
      ],
    },
    {
      event_id: "evt-302",
      conv_id: "conv-dm-remote",
      role: "agent",
      host_id: "host-local",
      session_reply_id: "sess-remote",
      text: "ws-remote-kang-sw.workers.dev 200 OK 확인 완료. Durable Object 슬롯 지연 18ms, 미전달 메시지 보관 주기 24h 정상입니다.",
      ts: "2026-12-05T08:48:15+09:00",
      updated_at: "2026-12-05T08:48:15+09:00",
      receipts: [],
    },
    {
      event_id: "evt-303",
      conv_id: "conv-dm-remote",
      role: "human",
      text: "다음 배포 때 #pair fragment 리다이렉트 테스트도 돌려줘.",
      ts: "2026-12-05T08:50:00+09:00",
      updated_at: "2026-12-05T08:50:00+09:00",
      receipts: [
        {
          host_id: "host-local",
          session_reply_id: "sess-remote",
          status: "queued",
          updated_at: "2026-12-05T08:50:01+09:00",
        },
      ],
    },
    // Studio DM
    {
      event_id: "evt-401",
      conv_id: "conv-dm-studio",
      role: "agent",
      host_id: "host-studio",
      session_reply_id: "sess-build",
      text: "v0.55.0 릴리즈 후보 빌드 및 통합 테스트 통과했습니다. 머지 준비 완료 상태입니다.",
      ts: "2026-12-05T08:30:00+09:00",
      updated_at: "2026-12-05T08:30:00+09:00",
      receipts: [],
    },
  ];
}

function makeBaseDevices() {
  return [
    {
      device_id: "dev-iphone",
      label: "iPhone 16 Pro",
      kind: "iOS PWA",
      online: true,
      push_enabled: true,
      paired_at: "2026-12-01T19:10:00+09:00",
      last_seen_at: "방금 전",
    },
    {
      device_id: "dev-ipad",
      label: "iPad Air 11",
      kind: "iPadOS PWA",
      online: false,
      push_enabled: true,
      paired_at: "2026-12-03T11:20:00+09:00",
      last_seen_at: "2시간 전",
    },
  ];
}

const SIMULATED_REPLIES = {
  "sess-art": [
    "확인했습니다! 레이아웃 간격과 토큰 대비를 바로 반영해 두겠습니다.",
    "좋습니다. 다크/라이트 양쪽 모두 보더리스 토널 레이어 기준으로 깔끔하게 맞춰져 있습니다.",
    "방금 전달받은 내용 기준으로 빈 화면 온보딩 카드와 인터랙션 흐름까지 점검했습니다.",
  ],
  "sess-main": [
    "호스트 capability 경계 확인 완료했습니다. 데스크톱 드로어와 태블릿 PWA가 동일 컴포넌트를 공유합니다.",
    "네, 해당 변경은 T0 호환 범위 내라서 별도 마이그레이션 없이 바로 적용 가능합니다.",
  ],
  "sess-sub": [
    "Service Worker 캐시 무효화와 푸시 구독 동기화 쪽 테스트 통과 확인했습니다.",
    "모바일 safe-area 인셋과 슬라이드 전환 동작까지 모두 안정적입니다.",
  ],
  "sess-remote": [
    "CLI 폴링으로 메시지 수신했습니다. 릴레이 헬스체크 및 로그 검증을 큐에 반영했습니다.",
    "릴레이 슬롯 정상 응답 확인했습니다. 추가 명령이 있으면 남겨 주세요.",
  ],
  "sess-build": [
    "작업실 Mac Studio 빌드 러너에서 확인했습니다. 다음 파이프라인 트리거 대기 중입니다.",
  ],
};

export function createMockRemoteChatAPI() {
  let seqCounter = 500;
  let pairCounter = 1;
  let replyTimers = [];
  const listeners = new Set();

  const state = {
    dataPreset: "active", // "empty" | "active" | "retention-gap"
    hosts: makeBaseHosts(),
    contacts: makeBaseContacts(),
    conversations: makeActiveConversations(),
    messages: makeActiveMessages(),
    devices: makeBaseDevices(),
    pwaOrigin: DEFAULT_PWA_ORIGIN,
    serveStatus: {
      transport_kind: "cf_oauth",
      host_id: "host-local",
      host_name: "MacBook Pro · 메인",
      relay_url: "https://ws-remote-kang-sw.workers.dev",
      has_host_token: true,
      connection_state: "connected",
      last_error: "",
      paired_count: 2,
      worker_name: "ws-remote-kang-sw",
      has_staged_cf_worker: true,
      can_verify_only: false,
    },
    cfDeployStatus: {
      job_id: "job-cf-261205",
      state: "succeeded",
      step: "connect",
      worker_name: "ws-remote-kang-sw",
      worker_url: "https://ws-remote-kang-sw.workers.dev",
      can_verify_only: false,
      last_probe_detail: "GET /healthz 200 OK · 18ms · DO slot ready",
    },
    pairing: null,
    pushState: {
      enabled: true,
      permission: "granted",
      swState: "activated",
      swVersion: "sw-v0.55.0",
      endpointHint: "web.push.apple.com/QHx…9a2",
      lastSync: "방금 전",
    },
    typingByConv: new Map(), // conv_id -> label
  };

  function emit(change) {
    for (const fn of listeners) {
      try {
        fn(change);
      } catch (err) {
        console.error("[mock-api] listener error:", err);
      }
    }
  }

  function clearReplyTimers() {
    for (const id of replyTimers) clearTimeout(id);
    replyTimers = [];
    state.typingByConv.clear();
  }

  function buildPairingSnapshot() {
    const code = `WS${String(1042 + pairCounter * 37).padStart(4, "0")}K9`;
    const pairUri = buildPairUrl(
      state.pwaOrigin,
      code,
      state.serveStatus.relay_url,
      state.serveStatus.host_name
    );
    const expiresAt = new Date(Date.now() + 5 * 60 * 1000).toISOString();
    return {
      pairing_code: code,
      pair_uri: pairUri,
      qr_svg: generatePairingQrSvg(pairUri),
      expires_at: expiresAt,
    };
  }

  state.pairing = buildPairingSnapshot();

  function formatNowIso() {
    return new Date().toISOString();
  }

  function findContact(hostId, sessionReplyId) {
    return state.contacts.find(
      (c) => c.host_id === hostId && c.session_reply_id === sessionReplyId
    );
  }

  function roomTitle(conv) {
    if (conv.room_title && conv.room_title.trim()) return conv.room_title.trim();
    const names = conv.members
      .map((m) => findContact(m.host_id, m.session_reply_id)?.session_label || m.session_reply_id)
      .filter(Boolean);
    return names.length ? names.join(" · ") : "새 대화";
  }

  function applyDataPreset(preset) {
    clearReplyTimers();
    state.dataPreset = preset;
    state.hosts = makeBaseHosts();
    state.contacts = makeBaseContacts();
    state.devices = makeBaseDevices();

    if (preset === "empty") {
      state.conversations = [];
      state.messages = [];
    } else if (preset === "active") {
      state.conversations = makeActiveConversations();
      state.messages = makeActiveMessages();
    } else if (preset === "retention-gap") {
      state.conversations = makeActiveConversations().map((c) => ({
        ...c,
        retention_gap: c.conv_id === "conv-dm-art" || c.conv_id === "conv-grp-ui",
      }));
      state.messages = makeActiveMessages();
    }
    emit({ type: "preset", preset });
  }

  function subscribe(fn) {
    listeners.add(fn);
    return () => listeners.delete(fn);
  }

  function listHosts() {
    return clone(state.hosts);
  }

  function listContacts() {
    return clone(state.contacts);
  }

  function listConversations() {
    return clone(state.conversations).sort((a, b) =>
      b.updated_at.localeCompare(a.updated_at)
    );
  }

  function listMessages(convId) {
    return clone(
      state.messages
        .filter((m) => !convId || m.conv_id === convId)
        .sort((a, b) => a.ts.localeCompare(b.ts) || a.event_id.localeCompare(b.event_id))
    );
  }

  function getLastMessagePreview(convId) {
    const msgs = state.messages
      .filter((m) => m.conv_id === convId && m.role !== "divider" && m.role !== "forward")
      .sort((a, b) => a.ts.localeCompare(b.ts));
    return msgs.length ? msgs[msgs.length - 1] : null;
  }

  function getTotalUnreadCount() {
    return state.conversations.reduce(
      (sum, c) => sum + (c.muted ? 0 : c.unread_count || 0),
      0
    );
  }

  function getTypingLabel(convId) {
    return state.typingByConv.get(convId) || "";
  }

  function markRead(convId) {
    const conv = state.conversations.find((c) => c.conv_id === convId);
    if (!conv || !conv.unread_count) return;
    conv.unread_count = 0;
    emit({ type: "unread", convId });
  }

  async function openOrCreateDM(contactOrRef) {
    const hostId = contactOrRef.host_id || "host-local";
    const sessionReplyId = contactOrRef.session_reply_id;
    let existing = state.conversations.find(
      (c) =>
        c.conv_kind === "dm" &&
        !c.read_only &&
        c.members.length === 1 &&
        c.members[0].host_id === hostId &&
        c.members[0].session_reply_id === sessionReplyId
    );
    if (existing) {
      existing.unread_count = 0;
      emit({ type: "conversation", convId: existing.conv_id });
      return clone(existing);
    }

    const now = formatNowIso();
    const conv = {
      conv_id: `conv-dm-${sessionReplyId}-${++seqCounter}`,
      conv_kind: "dm",
      room_title: "",
      members: [{ host_id: hostId, session_reply_id: sessionReplyId }],
      hop_count: 0,
      hop_budget: 4,
      hop_paused: false,
      muted: false,
      auto_flush: false,
      pending_flush_event_ids: [],
      read_only: false,
      unread_count: 0,
      retention_gap: state.dataPreset === "retention-gap",
      created_at: now,
      updated_at: now,
    };
    state.conversations.unshift(conv);

    // Ensure local contact moves from unbound -> local_only when added to a room
    const contact = findContact(hostId, sessionReplyId);
    if (contact && contact.binding_mode === "unbound") {
      contact.binding_mode = "local_only";
    }

    state.messages.push({
      event_id: `evt-sys-${++seqCounter}`,
      conv_id: conv.conv_id,
      role: "system",
      text: `${contact?.session_label || sessionReplyId} 세션과 1:1 대화가 시작되었습니다.`,
      ts: now,
      updated_at: now,
      receipts: [],
    });

    emit({ type: "conversation", convId: conv.conv_id });
    return clone(conv);
  }

  async function createGroup(memberRefs, title = "") {
    const unique = [];
    for (const ref of memberRefs) {
      const key = `${ref.host_id}::${ref.session_reply_id}`;
      if (!unique.some((m) => `${m.host_id}::${m.session_reply_id}` === key)) {
        unique.push({ host_id: ref.host_id, session_reply_id: ref.session_reply_id });
      }
    }
    if (unique.length === 0) throw new Error("최소 1개 이상의 세션을 선택하세요.");
    if (unique.length === 1 && !title.trim()) {
      return openOrCreateDM(unique[0]);
    }
    const now = formatNowIso();
    const conv = {
      conv_id: `conv-grp-${++seqCounter}`,
      conv_kind: "group",
      room_title: title.trim(),
      members: unique,
      hop_count: 0,
      hop_budget: 4,
      hop_paused: false,
      muted: false,
      auto_flush: false,
      pending_flush_event_ids: [],
      read_only: false,
      unread_count: 0,
      retention_gap: false,
      created_at: now,
      updated_at: now,
    };
    state.conversations.unshift(conv);
    const names = unique
      .map((m) => findContact(m.host_id, m.session_reply_id)?.session_label || m.session_reply_id)
      .join(", ");
    state.messages.push({
      event_id: `evt-sys-${++seqCounter}`,
      conv_id: conv.conv_id,
      role: "system",
      text: `단톡방이 생성되었습니다 · 참여 세션: ${names}`,
      ts: now,
      updated_at: now,
      receipts: [],
    });
    emit({ type: "conversation", convId: conv.conv_id });
    return clone(conv);
  }

  async function addMembersToConversation(convId, memberRefs) {
    const conv = state.conversations.find((c) => c.conv_id === convId);
    if (!conv || conv.read_only) return null;
    const addedLabels = [];
    for (const ref of memberRefs) {
      const exists = conv.members.some(
        (m) => m.host_id === ref.host_id && m.session_reply_id === ref.session_reply_id
      );
      if (!exists) {
        conv.members.push({ host_id: ref.host_id, session_reply_id: ref.session_reply_id });
        const contact = findContact(ref.host_id, ref.session_reply_id);
        addedLabels.push(contact?.session_label || ref.session_reply_id);
      }
    }
    if (!addedLabels.length) {
      return { conv: clone(conv), addedLabels: [] };
    }
    if (conv.members.length > 1) {
      conv.conv_kind = "group";
    }
    const now = formatNowIso();
    conv.updated_at = now;
    state.messages.push({
      event_id: `evt-sys-${++seqCounter}`,
      conv_id: conv.conv_id,
      role: "system",
      text: `${addedLabels.join(", ")} 세션이 대화에 참여했습니다.`,
      ts: now,
      updated_at: now,
      receipts: [],
    });
    emit({ type: "conversation", convId: conv.conv_id });
    return { conv: clone(conv), addedLabels };
  }

  async function removeMemberFromConversation(convId, memberRef) {
    const conv = state.conversations.find((c) => c.conv_id === convId);
    if (!conv || conv.read_only || conv.members.length <= 1) return clone(conv);
    conv.members = conv.members.filter(
      (m) => !(m.host_id === memberRef.host_id && m.session_reply_id === memberRef.session_reply_id)
    );
    const contact = findContact(memberRef.host_id, memberRef.session_reply_id);
    const now = formatNowIso();
    conv.updated_at = now;
    state.messages.push({
      event_id: `evt-sys-${++seqCounter}`,
      conv_id: conv.conv_id,
      role: "system",
      text: `${contact?.session_label || memberRef.session_reply_id} 세션을 대화에서 제외했습니다.`,
      ts: now,
      updated_at: now,
      receipts: [],
    });
    emit({ type: "conversation", convId: conv.conv_id });
    return clone(conv);
  }

  /**
   * Handles dropping a Dashboard Session Rail payload onto either:
   * - targetConvId: adds session(s) into that conversation (promoting DM -> group)
   * - no targetConvId: opens/creates 1:1 DM (1 session) or group (>1 session)
   */
  async function handleRailDrop(payload, targetConvId) {
    const refs = (payload?.sessionIds || []).map((id) => ({
      host_id: "host-local",
      session_reply_id: id,
    }));
    if (!refs.length) return null;

    if (targetConvId) {
      const result = await addMembersToConversation(targetConvId, refs);
      if (result) {
        return {
          conv: result.conv,
          action: result.addedLabels.length ? "added" : "already_member",
          addedLabels: result.addedLabels,
        };
      }
    }

    if (refs.length === 1) {
      const conv = await openOrCreateDM(refs[0]);
      return {
        conv,
        action: "opened_dm",
        addedLabels: [payload.label || refs[0].session_reply_id],
      };
    }
    const conv = await createGroup(refs, payload.label || "");
    return {
      conv,
      action: "created_group",
      addedLabels: refs.map((r) => findContact(r.host_id, r.session_reply_id)?.session_label || r.session_reply_id),
    };
  }

  async function sendHumanMessage(convId, text) {
    const conv = state.conversations.find((c) => c.conv_id === convId);
    if (!conv || conv.read_only) throw new Error("읽기 전용 대화입니다.");
    const trimmed = String(text || "").trim();
    if (!trimmed) return null;

    const now = formatNowIso();
    const msgId = `evt-msg-${++seqCounter}`;
    const receipts = conv.members.map((m) => {
      const contact = findContact(m.host_id, m.session_reply_id);
      return {
        host_id: m.host_id,
        session_reply_id: m.session_reply_id,
        status: contact?.delivery_mode === "manual-poll" ? "queued" : "delivered_to_mailbox",
        updated_at: now,
      };
    });

    const message = {
      event_id: msgId,
      conv_id: convId,
      role: "human",
      text: trimmed,
      ts: now,
      updated_at: now,
      receipts,
    };
    state.messages.push(message);
    conv.updated_at = now;
    emit({ type: "message", convId, message: clone(message) });

    // Schedule realistic simulated agent reply
    const responder = conv.members[0];
    const contact = responder && findContact(responder.host_id, responder.session_reply_id);
    if (contact) {
      state.typingByConv.set(convId, `${contact.session_label} 응답 작성 중…`);
      emit({ type: "typing", convId });

      const timerId = setTimeout(() => {
        state.typingByConv.delete(convId);
        // Update CLI manual-poll receipt if applicable
        if (contact.delivery_mode === "manual-poll") {
          const targetMsg = state.messages.find((m) => m.event_id === msgId);
          if (targetMsg && targetMsg.receipts[0]) {
            targetMsg.receipts[0].status = "consumed_by_cli";
            targetMsg.receipts[0].updated_at = formatNowIso();
          }
        }
        const pool = SIMULATED_REPLIES[contact.session_reply_id] || [
          "메시지를 확인했습니다. 요청하신 항목을 검토해서 바로 반영하겠습니다.",
        ];
        const replyBody = pool[seqCounter % pool.length];
        const replyNow = formatNowIso();
        const reply = {
          event_id: `evt-rep-${++seqCounter}`,
          conv_id: convId,
          role: "agent",
          host_id: contact.host_id,
          session_reply_id: contact.session_reply_id,
          text: `${replyBody}`,
          ts: replyNow,
          updated_at: replyNow,
          receipts: [],
        };
        state.messages.push(reply);
        const liveConv = state.conversations.find((c) => c.conv_id === convId);
        if (liveConv) liveConv.updated_at = replyNow;
        emit({ type: "message", convId, message: clone(reply) });
      }, 650);
      replyTimers.push(timerId);
    }

    return clone(message);
  }

  async function setMuted(convId, muted) {
    const conv = state.conversations.find((c) => c.conv_id === convId);
    if (!conv) return;
    conv.muted = Boolean(muted);
    emit({ type: "conversation", convId });
  }

  async function setAutoFlush(convId, autoFlush) {
    const conv = state.conversations.find((c) => c.conv_id === convId);
    if (!conv) return;
    conv.auto_flush = Boolean(autoFlush);
    emit({ type: "conversation", convId });
  }

  function dismissRetentionGap(convId) {
    const conv = state.conversations.find((c) => c.conv_id === convId);
    if (!conv) return;
    conv.retention_gap = false;
    emit({ type: "conversation", convId });
  }

  // ---- Serve API (Desktop Daemon capability) ----
  function getServeSnapshot() {
    return {
      serveStatus: clone(state.serveStatus),
      cfDeployStatus: clone(state.cfDeployStatus),
      pairing: clone(state.pairing),
      devices: clone(state.devices),
      pwaOrigin: state.pwaOrigin,
      isDefaultPwaOrigin: state.pwaOrigin === DEFAULT_PWA_ORIGIN,
    };
  }

  async function setPwaOrigin(rawUrl) {
    const normalized = normalizePwaOrigin(rawUrl);
    if (!normalized) {
      throw new Error("올바른 https:// URL을 입력하세요.");
    }
    state.pwaOrigin = normalized;
    state.pairing = buildPairingSnapshot();
    emit({ type: "serve" });
    return getServeSnapshot();
  }

  async function resetPwaOrigin() {
    state.pwaOrigin = DEFAULT_PWA_ORIGIN;
    state.pairing = buildPairingSnapshot();
    emit({ type: "serve" });
    return getServeSnapshot();
  }

  async function createPairing() {
    pairCounter += 1;
    state.pairing = buildPairingSnapshot();
    emit({ type: "serve" });
    return clone(state.pairing);
  }

  async function verifyServe() {
    const ms = 14 + (seqCounter++ % 15);
    state.serveStatus.connection_state = "connected";
    state.serveStatus.transport_kind = "cf_oauth";
    state.cfDeployStatus.state = "succeeded";
    state.cfDeployStatus.step = "connect";
    state.cfDeployStatus.last_probe_detail = `GET /healthz 200 OK · ${ms}ms · 방금 검증됨`;
    emit({ type: "serve" });
    return getServeSnapshot();
  }

  async function disconnectRemote() {
    state.serveStatus.connection_state = "disconnected";
    state.serveStatus.transport_kind = "local_only";
    state.cfDeployStatus.last_probe_detail = "Worker 유지됨 · 원격 연결 일시 중단";
    emit({ type: "serve" });
    return getServeSnapshot();
  }

  async function reconnectRemote() {
    state.serveStatus.connection_state = "connected";
    state.serveStatus.transport_kind = "cf_oauth";
    state.cfDeployStatus.state = "succeeded";
    state.cfDeployStatus.step = "connect";
    state.cfDeployStatus.last_probe_detail = "GET /healthz 200 OK · 19ms · 재연결 완료";
    state.pairing = buildPairingSnapshot();
    emit({ type: "serve" });
    return getServeSnapshot();
  }

  async function toggleSessionBinding(sessionReplyId) {
    const contact = findContact("host-local", sessionReplyId);
    if (!contact) return null;
    contact.binding_mode =
      contact.binding_mode === "remote_bound" ? "local_only" : "remote_bound";
    contact.updated_at = formatNowIso();
    emit({ type: "directory", hostId: "host-local" });
    return clone(contact);
  }

  async function revokeDevice(deviceId) {
    state.devices = state.devices.filter((d) => d.device_id !== deviceId);
    state.serveStatus.paired_count = state.devices.length;
    emit({ type: "serve" });
    return getServeSnapshot();
  }

  async function pairHostFromUri(rawUri) {
    const trimmed = String(rawUri || "").trim();
    if (!trimmed) throw new Error("페어링 URL 또는 URI를 입력하세요.");
    let hostLabel = "새 워크스테이션";
    let relay = "https://ws-remote-peer.workers.dev";
    try {
      const hashIdx = trimmed.indexOf("#pair=");
      const queryPart =
        hashIdx >= 0
          ? trimmed.slice(hashIdx + 6)
          : trimmed.includes("?")
          ? trimmed.split("?")[1]
          : "";
      const params = new URLSearchParams(queryPart);
      if (params.get("host")) hostLabel = params.get("host");
      if (params.get("relay")) relay = params.get("relay");
    } catch {
      // Fallback to defaults
    }
    const hostId = `host-paired-${++seqCounter}`;
    const now = formatNowIso();
    const newHost = {
      host_id: hostId,
      host_name: hostLabel,
      relay_url: relay,
      last_seq: 1,
      status: "paired",
      is_local: false,
      paired_at: now,
      updated_at: now,
    };
    state.hosts.push(newHost);
    state.contacts.push({
      host_id: hostId,
      session_reply_id: `sess-peer-${seqCounter}`,
      session_label: "에이전트",
      dir_name: "workspace",
      branch_name: "main",
      harness: "claude",
      hosted: true,
      binding_mode: "remote_bound",
      delivery_mode: "auto-wake",
      turn_state: "idle",
      status: "running",
      phase: "idle",
      updated_at: now,
    });
    emit({ type: "directory", hostId });
    return clone(newHost);
  }

  // ---- Mobile Push & Backup ----
  function getPushDiagnostics() {
    return clone(state.pushState);
  }

  async function togglePush() {
    state.pushState.enabled = !state.pushState.enabled;
    state.pushState.lastSync = "방금 전";
    emit({ type: "push" });
    return getPushDiagnostics();
  }

  function exportBackupJson() {
    return JSON.stringify(
      {
        v: 1,
        exported_at: formatNowIso(),
        hosts: state.hosts.map(({ host_id, host_name, relay_url, is_local, updated_at }) => ({
          host_id,
          host_name,
          relay_url,
          is_local,
          updated_at,
        })),
        contacts: state.contacts,
        conversations: state.conversations,
        messages: state.messages,
        seen_events: state.messages.map((m) => m.event_id),
      },
      null,
      2
    );
  }

  return {
    subscribe,
    applyDataPreset,
    getDataPreset: () => state.dataPreset,
    listHosts,
    listContacts,
    listConversations,
    listMessages,
    getLastMessagePreview,
    getTotalUnreadCount,
    getTypingLabel,
    markRead,
    roomTitle,
    findContact,
    openOrCreateDM,
    createGroup,
    addMembersToConversation,
    removeMemberFromConversation,
    handleRailDrop,
    sendHumanMessage,
    setMuted,
    setAutoFlush,
    dismissRetentionGap,
    getServeSnapshot,
    setPwaOrigin,
    resetPwaOrigin,
    createPairing,
    verifyServe,
    disconnectRemote,
    reconnectRemote,
    toggleSessionBinding,
    revokeDevice,
    pairHostFromUri,
    getPushDiagnostics,
    togglePush,
    exportBackupJson,
  };
}
