/* ==========================================================================
   Werkschaft Companion Remote Chat — Portable Mock API Adapter Layer
   Mirrors real daemon/relay/mailbox API contracts cleanly decoupled from UI.
   ========================================================================== */
(function (global) {
  'use strict';

  const DEFAULT_CLOUDFLARE_URL = 'wss://ws-remote.kang-sw.workers.dev';
  const PAIRING_TTL_MS = 5 * 60 * 1000;

  function nowTime() {
    const d = new Date();
    return String(d.getHours()).padStart(2, '0') + ':' + String(d.getMinutes()).padStart(2, '0');
  }

  function randomHex(len) {
    const chars = '0123456789abcdef';
    let out = '';
    for (let i = 0; i < len; i++) {
      out += chars[Math.floor(Math.random() * chars.length)];
    }
    return out;
  }

  function makePairingUri(relayUrl, pubKey, nonce) {
    return (
      'ws-remote://pair?v=1' +
      '&relay=' + encodeURIComponent(relayUrl) +
      '&pub=' + encodeURIComponent(pubKey) +
      '&nonce=' + encodeURIComponent(nonce)
    );
  }

  function clone(obj) {
    return JSON.parse(JSON.stringify(obj));
  }

  // Initial Store State
  const store = {
    relay: {
      url: DEFAULT_CLOUDFLARE_URL,
      customUrl: 'wss://relay.internal.company.dev/ws',
      mode: 'cloudflare', // 'cloudflare' | 'custom'
      tierLabel: 'Cloudflare Workers 무료 티어',
      transportLabel: 'WS Hibernation',
      pushLabel: 'PC 데몬 VAPID Web Push 직발송',
      status: 'connected', // 'connected' | 'connecting' | 'disconnected' | 'error'
      latencyMs: 24,
      lastCheckedAt: '방금 전',
      errorMessage: null
    },

    pcs: [
      {
        id: 'pc-home',
        name: 'Home Mac',
        tag: '현재 PC',
        isLocal: true,
        online: true,
        os: 'macOS · Apple Silicon',
        daemon: 'ws-mcp v0.54.1'
      },
      {
        id: 'pc-office',
        name: 'Office ThinkPad',
        tag: '원격',
        isLocal: false,
        online: true,
        os: 'Windows 11 · WSL2',
        daemon: 'ws-mcp v0.54.1'
      }
    ],

    sessions: [
      {
        id: 's-rc-lead',
        pcId: 'pc-home',
        title: 'devenv · remote-chat 리드',
        kind: 'Hosted Lead',
        wakeMode: 'auto', // 'auto' | 'manual' | 'none'
        wakeLabel: '자동 기상',
        bound: true,
        canBind: true,
        stopped: false,
        online: true,
        av: 'av-blue',
        initials: 'RC',
        mailboxId: 'id:remote-m4k9',
        branch: 'impl/remote-chat',
        unread: 2,
        typing: false
      },
      {
        id: 's-companion',
        pcId: 'pc-home',
        title: '컴패니언 (Brain)',
        kind: 'Companion Brain',
        wakeMode: 'auto',
        wakeLabel: '자동 기상',
        bound: true,
        canBind: true,
        stopped: false,
        online: true,
        av: 'av-purple',
        initials: 'CB',
        mailboxId: 'id:remote-b1x8',
        branch: 'companion/main',
        unread: 1,
        typing: false
      },
      {
        id: 's-main-lead',
        pcId: 'pc-home',
        title: 'devenv · 메인 리드',
        kind: 'Hosted Lead',
        wakeMode: 'auto',
        wakeLabel: '자동 기상',
        bound: true,
        canBind: true,
        stopped: false,
        online: true,
        av: 'av-green',
        initials: 'ML',
        mailboxId: 'id:remote-a7c2',
        branch: 'track/ws-ext',
        unread: 0,
        typing: false
      },
      {
        id: 's-billing-cli',
        pcId: 'pc-office',
        title: 'billing-api · CLI 리드',
        kind: 'External CLI',
        wakeMode: 'manual',
        wakeLabel: '수동 수신',
        bound: true,
        canBind: true,
        stopped: false,
        online: true,
        av: 'av-amber',
        initials: 'BA',
        mailboxId: 'id:remote-k9p3',
        branch: 'fix/webhook-retry',
        unread: 1,
        typing: false
      },
      {
        id: 's-ops-worker',
        pcId: 'pc-office',
        title: 'ops-monitor · 워커',
        kind: 'Worker',
        wakeMode: 'manual',
        wakeLabel: '수동 수신',
        bound: true,
        canBind: true,
        stopped: false,
        online: true,
        av: 'av-teal',
        initials: 'OM',
        mailboxId: 'id:remote-p6q1',
        branch: 'impl/alert-dedup',
        unread: 0,
        typing: false
      },
      // Additional local Home Mac sessions managed in Serve tab
      {
        id: 's-local-worker',
        pcId: 'pc-home',
        title: 'worker · ws-relay-tests',
        kind: 'Worker',
        wakeMode: 'manual',
        wakeLabel: '수동 수신',
        bound: false,
        canBind: true,
        stopped: false,
        online: true,
        av: 'av-teal',
        initials: 'WT',
        mailboxId: 'id:remote-t3v7',
        branch: 'impl/relay-e2e-test',
        unread: 0,
        typing: false
      },
      {
        id: 's-local-raw',
        pcId: 'pc-home',
        title: 'legacy-cli · raw-shell',
        kind: 'External CLI',
        wakeMode: 'none',
        wakeLabel: '어댑터 없음·불가',
        bound: false,
        canBind: false,
        stopped: false,
        bindReason: 'ws/mailbox 어댑터가 없는 원시 CLI 세션입니다',
        online: true,
        av: 'av-dim',
        initials: 'SH',
        mailboxId: '어댑터 없음',
        branch: 'local-tty',
        unread: 0,
        typing: false
      },
      {
        id: 's-local-stopped',
        pcId: 'pc-home',
        title: 'docs-sync · 종료된 세션',
        kind: 'Stopped',
        wakeMode: 'manual',
        wakeLabel: '수동 수신',
        bound: false,
        canBind: false,
        stopped: true,
        bindReason: '종료된 세션입니다 (재시작 후 원격 공개 가능)',
        online: false,
        av: 'av-dim',
        initials: 'DS',
        mailboxId: 'id:remote-z0d2',
        branch: 'chore/docs',
        unread: 0,
        typing: false
      }
    ],

    messagesBySession: {
      's-rc-lead': [
        {
          id: 'msg-101',
          sender: 'user',
          author: '나 (Mobile PWA)',
          role: '원격 클라이언트',
          time: '20:11',
          text: '데스크톱 드로어랑 모바일 PWA가 같은 공유 코어(RemoteChatCore)를 쓰도록 구조 잡았나요?',
          deliveryStatus: 'delivered',
          curated: false
        },
        {
          id: 'msg-102',
          sender: 'agent',
          author: 'devenv · remote-chat 리드',
          role: 'Hosted Lead',
          time: '20:12',
          text: '네, RemoteChatCore가 PC·세션 필터, 타임라인, 컴포저를 공통으로 렌더링하고 데스크톱 호스트만 좌측 레일에 Serve 탭을 추가합니다.',
          curated: true,
          curatedTarget: 'id:remote-m4k9'
        },
        {
          id: 'msg-103',
          sender: 'agent',
          author: 'devenv · remote-chat 리드',
          role: 'Hosted Lead',
          time: '20:19',
          unreadDividerBefore: true,
          text: 'Cloudflare Workers 무료 티어 WS Hibernation 경로도 X25519 블라인드 릴레이로 점검 끝났습니다. VAPID Web Push는 PC 데몬에서 직접 발송합니다.',
          curated: true,
          curatedTarget: 'id:remote-m4k9'
        },
        {
          id: 'msg-104',
          sender: 'agent',
          author: 'devenv · remote-chat 리드',
          role: 'Hosted Lead',
          time: '20:23',
          text: '지금 Serve 탭에서 새 기기 페어링 QR/URI를 생성하고 1.5초 길게 눌러 기기 해제하는 플로우까지 바로 테스트해 보실 수 있어요.',
          curated: true,
          curatedTarget: 'id:remote-m4k9'
        }
      ],
      's-companion': [
        {
          id: 'msg-201',
          sender: 'user',
          author: '나 (Desktop)',
          role: '로컬 호스트',
          time: '19:45',
          text: '오늘 저녁 작업 우선순위랑 백그라운드 테스트 상태 정리해 줘.',
          deliveryStatus: 'delivered',
          curated: false
        },
        {
          id: 'msg-202',
          sender: 'agent',
          author: '컴패니언 (Brain)',
          role: 'Companion Brain',
          time: '19:46',
          text: '현재 Home Mac에서 remote-chat 리드와 메인 리드가 활성 상태입니다. ws-mcp 단위 테스트 42건은 모두 통과했습니다.',
          curated: true,
          curatedTarget: 'id:remote-b1x8'
        },
        {
          id: 'msg-203',
          sender: 'agent',
          author: '컴패니언 (Brain)',
          role: 'Companion Brain',
          time: '20:18',
          unreadDividerBefore: true,
          text: '외출 중에도 모바일 PWA에서 자동 기상 세션은 즉시 깨워 응답할 수 있습니다. 필요하시면 Office ThinkPad의 billing-api 진행 상황도 요약해 둘게요.',
          curated: true,
          curatedTarget: 'id:remote-b1x8'
        }
      ],
      's-main-lead': [
        {
          id: 'msg-301',
          sender: 'user',
          author: '나 (Desktop)',
          role: '로컬 호스트',
          time: '18:52',
          text: 'track/ws-ext 브랜치 머지 전에 남은 리뷰 항목 확인해 주세요.',
          deliveryStatus: 'delivered',
          curated: false
        },
        {
          id: 'msg-302',
          sender: 'agent',
          author: 'devenv · 메인 리드',
          role: 'Hosted Lead',
          time: '18:54',
          text: '리뷰 워터마크 기준 미검토 커밋은 2건이며, 워커가 목업 산출물 검증을 마치는 대로 병합 준비하겠습니다.',
          curated: true,
          curatedTarget: 'id:remote-a7c2'
        },
        {
          id: 'msg-303',
          sender: 'system-turn',
          time: '19:10',
          text: '세션이 턴을 마쳤습니다 · 별도 원격 답신 없음'
        }
      ],
      's-billing-cli': [
        {
          id: 'msg-401',
          sender: 'user',
          author: '나 (Mobile PWA)',
          role: '원격 클라이언트',
          time: '17:30',
          text: 'Office ThinkPad 쪽 webhook-retry 패치 테스트 결과 나왔나요?',
          deliveryStatus: 'delivered',
          curated: false
        },
        {
          id: 'msg-402',
          sender: 'agent',
          author: 'billing-api · CLI 리드',
          role: 'External CLI',
          time: '17:38',
          unreadDividerBefore: true,
          text: '수동 수신 모드라 다음 mailbox 폴링 주기에 확인했습니다. 재시도 백오프 테스트 18/18 통과했고 PR 초안만 남겨둔 상태입니다.',
          curated: true,
          curatedTarget: 'id:remote-k9p3'
        }
      ],
      's-ops-worker': [
        {
          id: 'msg-501',
          sender: 'agent',
          author: 'ops-monitor · 워커',
          role: 'Worker',
          time: '16:12',
          text: '중복 알람 필터링 워커 대기 중입니다. 새 지시가 도착하면 다음 수동 폴링 시점에 처리합니다.',
          curated: true,
          curatedTarget: 'id:remote-p6q1'
        }
      ],
      's-local-worker': [
        {
          id: 'msg-601',
          sender: 'agent',
          author: 'worker · ws-relay-tests',
          role: 'Worker',
          time: '15:40',
          text: '로컬 릴레이 Hibernation 재연결 스트레스 테스트 100회 완료. 원격 공개 시 모바일에서도 상태를 조회할 수 있습니다.',
          curated: true,
          curatedTarget: 'id:remote-t3v7'
        }
      ]
    },

    devices: [
      {
        id: 'dev-iphone',
        name: 'iPhone 16 Pro · Mobile PWA',
        kind: 'mobile',
        platform: 'iOS Safari PWA',
        fingerprint: 'fp:9a4f·c821·44b0',
        pushStatus: 'VAPID 활성',
        pushOk: true,
        lastActive: '방금 전'
      },
      {
        id: 'dev-thinkpad',
        name: 'Office ThinkPad · 대시보드 드로어',
        kind: 'desktop',
        platform: 'Desktop Chromium',
        fingerprint: 'fp:3d1e·70b4·8f12',
        pushStatus: '데스크톱 배지',
        pushOk: true,
        lastActive: '4분 전'
      },
      {
        id: 'dev-ipad',
        name: 'iPad mini · 현장 점검용',
        kind: 'tablet',
        platform: 'iPadOS PWA',
        fingerprint: 'fp:71c2·e19a·03d8',
        pushStatus: '구독 대기',
        pushOk: false,
        lastActive: '2일 전'
      }
    ],

    pairing: null
  };

  // Initialize one active pairing token so user sees QR immediately or can regenerate
  function generatePairingToken() {
    const pub = 'x25519_' + randomHex(12);
    const nonce = randomHex(8);
    const uri = makePairingUri(store.relay.url, pub, nonce);
    store.pairing = {
      uri,
      pub,
      nonce,
      fingerprint: 'fp:' + pub.slice(7, 11) + '·' + pub.slice(11, 15) + '·' + nonce.slice(0, 4),
      createdAt: Date.now(),
      expiresAt: Date.now() + PAIRING_TTL_MS,
      used: false
    };
    return clone(store.pairing);
  }
  generatePairingToken();

  // Pub-sub listeners
  const listeners = new Set();
  const pushListeners = new Set();

  function notify() {
    const snap = getSnapshot();
    listeners.forEach(fn => {
      try { fn(snap); } catch (_) { /* ignore */ }
    });
  }

  function emitPush(payload) {
    pushListeners.forEach(fn => {
      try { fn(payload); } catch (_) { /* ignore */ }
    });
  }

  function getSnapshot() {
    const boundSessions = store.sessions.filter(s => s.bound);
    const totalUnread = boundSessions.reduce((acc, s) => acc + (s.unread || 0), 0);
    return {
      relay: clone(store.relay),
      pcs: clone(store.pcs),
      sessions: clone(store.sessions),
      boundSessions: clone(boundSessions),
      messagesBySession: clone(store.messagesBySession),
      devices: clone(store.devices),
      pairing: clone(store.pairing),
      totalUnread
    };
  }

  // Deterministic Curated Replies per Session
  const CURATED_REPLIES = {
    's-rc-lead': [
      '요청 확인했습니다. Shared Core 이벤트 루프에 반영해 두었고, `mailbox.send`로 요약 결과만 큐레이션해 보냅니다.',
      '테스트 스위트 점검 완료했습니다. 변경된 E2E 페이로드 규격도 Desktop·PWA 양쪽에서 동일하게 파싱됩니다.',
      '좋습니다. 해당 UI 조정은 `styles.css`의 tonal ladder 토큰만 사용해 보더 없이 반영하겠습니다.'
    ],
    's-companion': [
      '메모해 두었습니다. 현재 실행 중인 리드 세션들의 상태를 계속 주시하다가 중요한 변화가 생기면 알림을 드릴게요.',
      '확인했습니다. 다음 턴에서 관련 맥락을 우선 정리해 두고, 필요하시면 바로 원격으로 보고하겠습니다.'
    ],
    's-main-lead': [
      '확인했습니다. 현재 머지 큐에 반영해 두었고, 후속 검증이 끝나면 `mailbox.send`로 다시 보고드리겠습니다.',
      '수신했습니다. `track/ws-ext` 호환성 티어(T0) 유지 조건으로 안전하게 처리 중입니다.'
    ],
    's-billing-cli': [
      '[수동 폴링 수신] 요청하신 CLI 파이프라인 로그 확인했습니다. 재시도 큐 정상이며 오류 건수 0건입니다.',
      '[수동 폴링 수신] 스테이징 배포 체크리스트에 항목 추가 완료했습니다.'
    ],
    's-ops-worker': [
      '[수동 폴링 수신] 알림 중복 제거 임계치(120초) 반영 완료했습니다.'
    ],
    's-local-worker': [
      '[수동 폴링 수신] 릴레이 Hibernation 테스트 50회 추가 실행을 대기열에 올렸습니다.'
    ]
  };

  function pickCuratedReply(sessionId, userText) {
    const pool = CURATED_REPLIES[sessionId] || [
      '원격 메시지를 수신해 처리를 마쳤습니다. 요약 결과를 `mailbox.send`로 전달합니다.'
    ];
    const idx = userText.length % pool.length;
    return pool[idx];
  }

  // API Methods (Request/Response Envelopes)
  const api = {
    subscribe(fn) {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },

    onPush(fn) {
      pushListeners.add(fn);
      return () => pushListeners.delete(fn);
    },

    getState() {
      return { ok: true, data: getSnapshot() };
    },

    markSessionRead(sessionId) {
      const s = store.sessions.find(item => item.id === sessionId);
      if (!s) return { ok: false, error: { code: 'NOT_FOUND', message: '세션을 찾을 수 없습니다.' } };
      if (s.unread > 0) {
        s.unread = 0;
        const msgs = store.messagesBySession[sessionId] || [];
        msgs.forEach(m => { delete m.unreadDividerBefore; });
        notify();
      }
      return { ok: true, data: { sessionId, unread: 0 } };
    },

    toggleLocalSessionBinding(sessionId, enabled) {
      const s = store.sessions.find(item => item.id === sessionId);
      if (!s) return { ok: false, error: { code: 'NOT_FOUND', message: '세션을 찾을 수 없습니다.' } };
      if (!s.canBind) {
        return {
          ok: false,
          error: {
            code: 'BIND_UNSUPPORTED',
            message: s.bindReason || '원격 공개를 지원하지 않는 세션입니다.'
          }
        };
      }
      s.bound = Boolean(enabled);
      if (s.bound && !store.messagesBySession[s.id]) {
        store.messagesBySession[s.id] = [
          {
            id: 'msg-' + Date.now(),
            sender: 'agent',
            author: s.title,
            role: s.kind,
            time: nowTime(),
            text: '원격 공개가 활성화되었습니다. 이제 모바일 PWA와 대시보드 드로어에서 메시지를 주고받을 수 있습니다.',
            curated: true,
            curatedTarget: s.mailboxId
          }
        ];
      }
      notify();
      return { ok: true, data: { session: clone(s) } };
    },

    async testRelayConnection(candidateUrl) {
      const url = (candidateUrl || '').trim();
      if (!/^wss?:\/\/.+/i.test(url)) {
        return {
          ok: false,
          error: { code: 'INVALID_URL', message: 'ws:// 또는 wss:// 로 시작하는 유효한 릴레이 URL을 입력해 주세요.' }
        };
      }
      store.relay.status = 'connecting';
      store.relay.errorMessage = null;
      notify();

      await new Promise(r => setTimeout(r, 520));

      const latency = 18 + Math.floor(Math.random() * 24);
      store.relay.status = 'connected';
      store.relay.latencyMs = latency;
      store.relay.lastCheckedAt = '방금 전';
      notify();

      return {
        ok: true,
        data: {
          url,
          latencyMs: latency,
          hibernation: true,
          e2eBlind: true
        }
      };
    },

    saveRelayConfig({ url, mode }) {
      const cleanUrl = (url || '').trim();
      if (!/^wss?:\/\/.+/i.test(cleanUrl)) {
        return {
          ok: false,
          error: { code: 'INVALID_URL', message: '올바른 WebSocket 릴레이 주소를 입력하세요.' }
        };
      }
      store.relay.mode = mode === 'custom' ? 'custom' : 'cloudflare';
      store.relay.url = cleanUrl;
      if (store.relay.mode === 'custom') {
        store.relay.customUrl = cleanUrl;
        store.relay.tierLabel = '자체 호스팅 · Custom Workers/Node';
      } else {
        store.relay.tierLabel = 'Cloudflare Workers 무료 티어';
      }
      store.relay.status = 'connected';
      store.relay.lastCheckedAt = '방금 전';
      // Update active unused pairing URI with new relay URL
      if (store.pairing && !store.pairing.used) {
        store.pairing.uri = makePairingUri(store.relay.url, store.pairing.pub, store.pairing.nonce);
      }
      notify();
      return { ok: true, data: { relay: clone(store.relay) } };
    },

    toggleRelayConnection() {
      if (store.relay.status === 'connected') {
        store.relay.status = 'disconnected';
        store.relay.latencyMs = null;
      } else {
        store.relay.status = 'connected';
        store.relay.latencyMs = 21 + Math.floor(Math.random() * 14);
        store.relay.lastCheckedAt = '방금 전';
      }
      notify();
      return { ok: true, data: { relay: clone(store.relay) } };
    },

    createPairingToken() {
      const token = generatePairingToken();
      notify();
      return { ok: true, data: token };
    },

    async redeemPairingUri(rawUri, customLabel) {
      const uri = (rawUri || '').trim();
      if (!uri.startsWith('ws-remote://pair?')) {
        return {
          ok: false,
          error: {
            code: 'INVALID_URI',
            message: '올바른 페어링 URI가 아닙니다 (`ws-remote://pair?...` 형식 필요).'
          }
        };
      }

      let params;
      try {
        const query = uri.slice('ws-remote://pair?'.length);
        params = new URLSearchParams(query);
      } catch (_) {
        return { ok: false, error: { code: 'PARSE_ERROR', message: '페어링 URI 구문을 해석할 수 없습니다.' } };
      }

      const relay = params.get('relay') || store.relay.url;
      const pub = params.get('pub') || ('x25519_' + randomHex(10));
      const nonce = params.get('nonce') || randomHex(8);

      // Simulate X25519 key handshake latency
      await new Promise(r => setTimeout(r, 420));

      const isCurrentToken = store.pairing && store.pairing.nonce === nonce;
      if (isCurrentToken && store.pairing.used) {
        return {
          ok: false,
          error: {
            code: 'NONCE_REUSED',
            message: '이미 사용된 1회용 페어링 토큰입니다. Serve 탭에서 새 페어링을 생성하세요.'
          }
        };
      }
      if (isCurrentToken && Date.now() > store.pairing.expiresAt) {
        return {
          ok: false,
          error: {
            code: 'TOKEN_EXPIRED',
            message: '페어링 유효 시간(5분)이 만료되었습니다. 새 페어링을 생성해 주세요.'
          }
        };
      }

      if (isCurrentToken) {
        store.pairing.used = true;
      }

      // Register device in registered devices list
      const fp = 'fp:' + pub.slice(-8, -4) + '·' + pub.slice(-4) + '·' + nonce.slice(0, 4);
      const devId = 'dev-' + Date.now();
      const devName = customLabel || (isCurrentToken ? 'Galaxy S25 · Mobile PWA' : 'Lab Linux · 원격 워크스테이션');
      const newDevice = {
        id: devId,
        name: devName,
        kind: isCurrentToken ? 'mobile' : 'desktop',
        platform: isCurrentToken ? 'Android PWA · Web Push' : 'Linux Daemon · ws-mcp',
        fingerprint: fp,
        pushStatus: 'VAPID 활성',
        pushOk: true,
        lastActive: '방금 연결됨'
      };
      store.devices.unshift(newDevice);

      // If redeeming a remote PC sample or external code, also add a paired remote PC + session if not present
      let addedSession = null;
      if (!isCurrentToken && !store.pcs.some(p => p.id === 'pc-lab')) {
        store.pcs.push({
          id: 'pc-lab',
          name: 'Lab Linux',
          tag: '원격',
          isLocal: false,
          online: true,
          os: 'Ubuntu 24.04 · x86_64',
          daemon: 'ws-mcp v0.54.1'
        });
        addedSession = {
          id: 's-lab-lead',
          pcId: 'pc-lab',
          title: 'ml-pipeline · 학습 리드',
          kind: 'Hosted Lead',
          wakeMode: 'auto',
          wakeLabel: '자동 기상',
          bound: true,
          canBind: true,
          stopped: false,
          online: true,
          av: 'av-blue',
          initials: 'ML',
          mailboxId: 'id:remote-x8r4',
          branch: 'exp/vram-opt',
          unread: 1,
          typing: false
        };
        store.sessions.push(addedSession);
        store.messagesBySession[addedSession.id] = [
          {
            id: 'msg-lab-1',
            sender: 'agent',
            author: 'ml-pipeline · 학습 리드',
            role: 'Hosted Lead',
            time: nowTime(),
            unreadDividerBefore: true,
            text: `새 X25519 페어링이 완료되었습니다 (${relay}). 이제 이 세션과 종단간 암호화 대화가 가능합니다.`,
            curated: true,
            curatedTarget: 'id:remote-x8r4'
          }
        ];
      }

      notify();
      return {
        ok: true,
        data: {
          device: clone(newDevice),
          addedSession: addedSession ? clone(addedSession) : null,
          relay
        }
      };
    },

    revokeDevice(deviceId) {
      const idx = store.devices.findIndex(d => d.id === deviceId);
      if (idx === -1) {
        return { ok: false, error: { code: 'NOT_FOUND', message: '기기를 찾을 수 없습니다.' } };
      }
      const [removed] = store.devices.splice(idx, 1);
      notify();
      return { ok: true, data: { removed: clone(removed) } };
    },

    sendMessage({ sessionId, text, simulateNoReply = false, hostOrigin = 'desktop', pushEnabled = true }) {
      const s = store.sessions.find(item => item.id === sessionId);
      if (!s) {
        return { ok: false, error: { code: 'NOT_FOUND', message: '세션을 찾을 수 없습니다.' } };
      }
      if (!s.bound) {
        return { ok: false, error: { code: 'UNBOUND', message: '원격 공개가 꺼진 세션입니다.' } };
      }
      if (store.relay.status !== 'connected') {
        return { ok: false, error: { code: 'RELAY_OFFLINE', message: '릴레이가 연결되지 않아 전송할 수 없습니다.' } };
      }

      const cleanText = (text || '').trim();
      if (!cleanText) {
        return { ok: false, error: { code: 'EMPTY', message: '메시지 내용을 입력해 주세요.' } };
      }

      const list = store.messagesBySession[sessionId] || (store.messagesBySession[sessionId] = []);
      // Clear any previous unread divider once user replies
      list.forEach(m => { delete m.unreadDividerBefore; });
      s.unread = 0;

      const msgId = 'msg-' + Date.now() + '-' + randomHex(3);
      const outgoing = {
        id: msgId,
        sender: 'user',
        author: hostOrigin === 'mobile' ? '나 (Mobile PWA)' : '나 (대시보드 드로어)',
        role: hostOrigin === 'mobile' ? '원격 클라이언트' : '로컬 호스트',
        time: nowTime(),
        text: cleanText,
        deliveryStatus: 'encrypting',
        curated: false
      };
      list.push(outgoing);
      notify();

      // Step 1 -> Step 2: Relay forwarding
      setTimeout(() => {
        outgoing.deliveryStatus = 'relayed';
        notify();
      }, 240);

      // Step 2 -> Step 3: Mailbox arrival + session turn wake
      setTimeout(() => {
        outgoing.deliveryStatus = 'delivered';
        s.typing = true;
        notify();
      }, 620);

      // Step 4: Either curated reply via mailbox.send OR silent no-reply turn completion
      const replyDelay = s.wakeMode === 'manual' ? 1650 : 1350;
      setTimeout(() => {
        s.typing = false;
        if (simulateNoReply) {
          list.push({
            id: 'turn-' + Date.now(),
            sender: 'system-turn',
            time: nowTime(),
            text: '세션이 턴을 마쳤습니다 · 별도 원격 답신 없음'
          });
          notify();
        } else {
          const replyText = pickCuratedReply(sessionId, cleanText);
          list.push({
            id: 'reply-' + Date.now(),
            sender: 'agent',
            author: s.title,
            role: s.kind,
            time: nowTime(),
            text: replyText,
            curated: true,
            curatedTarget: s.mailboxId
          });
          notify();

          if (pushEnabled) {
            emitPush({
              title: 'Werkschaft',
              body: '새 원격 응답 도착',
              meta: 'VAPID Web Push · 종단간 암호화 (본문 미포함)',
              sessionId: s.id
            });
          }
        }
      }, replyDelay);

      return { ok: true, data: { message: clone(outgoing) } };
    },

    triggerPreviewPush() {
      emitPush({
        title: 'Werkschaft',
        body: '새 원격 응답 도착',
        meta: 'PC 데몬 VAPID Web Push 직발송 · 본문 비노출',
        sessionId: 's-rc-lead'
      });
    }
  };

  // Deterministic 29x29 QR SVG matrix generator for crisp inline vector QR
  function buildQrMatrix(text) {
    const size = 29;
    const grid = Array.from({ length: size }, () => Array(size).fill(0));
    const fixed = Array.from({ length: size }, () => Array(size).fill(false));

    function placeFinder(r0, c0) {
      for (let r = -1; r <= 7; r++) {
        for (let c = -1; c <= 7; c++) {
          const rr = r0 + r;
          const cc = c0 + c;
          if (rr < 0 || rr >= size || cc < 0 || cc >= size) continue;
          fixed[rr][cc] = true;
          if (r === -1 || r === 7 || c === -1 || c === 7) {
            grid[rr][cc] = 0;
          } else if (r === 0 || r === 6 || c === 0 || c === 6) {
            grid[rr][cc] = 1;
          } else if (r >= 2 && r <= 4 && c >= 2 && c <= 4) {
            grid[rr][cc] = 1;
          } else {
            grid[rr][cc] = 0;
          }
        }
      }
    }

    placeFinder(0, 0);
    placeFinder(0, size - 7);
    placeFinder(size - 7, 0);

    // Alignment pattern at (20, 20)
    for (let r = -2; r <= 2; r++) {
      for (let c = -2; c <= 2; c++) {
        const rr = 20 + r;
        const cc = 20 + c;
        fixed[rr][cc] = true;
        grid[rr][cc] = (Math.abs(r) === 2 || Math.abs(c) === 2 || (r === 0 && c === 0)) ? 1 : 0;
      }
    }

    // Timing strips
    for (let i = 8; i < size - 8; i++) {
      fixed[6][i] = true;
      grid[6][i] = i % 2 === 0 ? 1 : 0;
      fixed[i][6] = true;
      grid[i][6] = i % 2 === 0 ? 1 : 0;
    }

    // Hash text into deterministic bits
    let h = 2166136261;
    for (let i = 0; i < text.length; i++) {
      h ^= text.charCodeAt(i);
      h = Math.imul(h, 16777619) >>> 0;
    }

    let seed = h || 0x9e3779b9;
    for (let r = 0; r < size; r++) {
      for (let c = 0; c < size; c++) {
        if (fixed[r][c]) continue;
        seed ^= seed << 13;
        seed ^= seed >>> 17;
        seed ^= seed << 5;
        seed = seed >>> 0;
        grid[r][c] = (seed & 1) === 1 ? 1 : 0;
      }
    }

    return grid;
  }

  api.buildQrSvg = function (text) {
    const grid = buildQrMatrix(text || 'ws-remote://pair');
    const size = grid.length;
    let rects = '';
    for (let r = 0; r < size; r++) {
      for (let c = 0; c < size; c++) {
        if (grid[r][c]) {
          rects += `<rect x="${c}" y="${r}" width="1" height="1"/>`;
        }
      }
    }
    return `<svg class="qr-svg" viewBox="-2 -2 ${size + 4} ${size + 4}" shape-rendering="crispEdges" role="img" aria-label="1회용 기기 페어링 QR 코드"><rect x="-2" y="-2" width="${size + 4}" height="${size + 4}" fill="#e7e7e4" rx="2"/><g fill="#141518">${rects}</g></svg>`;
  };

  global.WsRemoteMockApi = api;
})(window);
