/**
 * mock-api.js — Werkschaft Remote Chat v2 Mock Adapter & Domain Contracts
 *
 * Portable frontend contract layer separating UI state from relay/RPC transport.
 * Models:
 *   - HostAdapter (local Host #0 + paired remote PCs with m PC : n Session topology)
 *   - BindingMode ('unbound' | 'local_only' | 'remote_bound')
 *   - Delivery Adapter ('auto-wake' | 'manual-poll' | 'raw')
 *   - Conversations (1:1 DMs, 1:N Group Rooms, Stopped read-only sessions)
 *   - Protocol identifiers: conv_id, event_id, max_hops (= 4), autoFlush, consumed_by_cli
 *   - Pairing: ws-pair://v1 one-time URI + QR matrix + Worker /v1/health check + 1.5s device revoke
 *   - Reconnect Flush queue + Address Book snapshot backup/import
 */
(function (global) {
  'use strict';

  var STORAGE_VERSION = 'remote-chat-v2';

  var ADAPTER_LABELS = {
    'auto-wake': 'Hosted (자동 기상)',
    'manual-poll': 'CLI 수동 폴링 (mailbox.recv)',
    'raw': 'PTY 직접 주입'
  };

  var BINDING_LABELS = {
    unbound: '미연결',
    local_only: '로컬 전용',
    remote_bound: '원격 노출 ON'
  };

  function nowIso(offsetMs) {
    return new Date(Date.now() + (offsetMs || 0)).toISOString();
  }

  function clone(obj) {
    return JSON.parse(JSON.stringify(obj));
  }

  function nextId(prefix) {
    return prefix + '-' + Math.random().toString(36).slice(2, 8);
  }

  // Deterministic 29x29 pseudo-QR matrix generator for crisp offline SVG rendering.
  function hashSeed(str) {
    var h = 2166136261;
    for (var i = 0; i < str.length; i++) {
      h ^= str.charCodeAt(i);
      h = Math.imul(h, 16777619);
    }
    return h >>> 0;
  }

  function generateQrMatrix(text) {
    var size = 29;
    var grid = [];
    for (var r = 0; r < size; r++) {
      grid[r] = new Array(size).fill(false);
    }

    function placeFinder(top, left) {
      for (var dr = 0; dr < 7; dr++) {
        for (var dc = 0; dc < 7; dc++) {
          var border = dr === 0 || dr === 6 || dc === 0 || dc === 6;
          var core = dr >= 2 && dr <= 4 && dc >= 2 && dc <= 4;
          grid[top + dr][left + dc] = border || core;
        }
      }
    }

    function isFinderZone(r, c) {
      if (r < 9 && c < 9) return true;
      if (r < 9 && c >= size - 8) return true;
      if (r >= size - 8 && c < 9) return true;
      if (r >= 20 && r <= 24 && c >= 20 && c <= 24) return true;
      if (r === 6 || c === 6) return true;
      return false;
    }

    placeFinder(0, 0);
    placeFinder(0, size - 7);
    placeFinder(size - 7, 0);

    // Alignment pattern at (22, 22)
    for (var ar = 20; ar <= 24; ar++) {
      for (var ac = 20; ac <= 24; ac++) {
        var ab = ar === 20 || ar === 24 || ac === 20 || ac === 24;
        var acore = ar === 22 && ac === 22;
        grid[ar][ac] = ab || acore;
      }
    }

    // Timing lines
    for (var i = 8; i < size - 8; i++) {
      grid[6][i] = i % 2 === 0;
      grid[i][6] = i % 2 === 0;
    }

    var state = hashSeed(String(text || 'ws-pair://v1'));
    for (var row = 0; row < size; row++) {
      for (var col = 0; col < size; col++) {
        if (isFinderZone(row, col)) continue;
        state = (Math.imul(state, 1664525) + 1013904223) >>> 0;
        grid[row][col] = ((state >>> 24) & 1) === 1;
      }
    }

    return grid;
  }

  function buildQrSvg(text, opts) {
    opts = opts || {};
    var pxSize = opts.size || 156;
    var fg = opts.fg || '#141518';
    var bg = opts.bg || '#e7e7e4';
    var grid = generateQrMatrix(text);
    var n = grid.length;
    var quiet = 2;
    var total = n + quiet * 2;
    var rects = ['<rect width="' + total + '" height="' + total + '" fill="' + bg + '" rx="1.6"/>'];
    for (var r = 0; r < n; r++) {
      for (var c = 0; c < n; c++) {
        if (grid[r][c]) {
          rects.push('<rect x="' + (c + quiet) + '" y="' + (r + quiet) + '" width="1" height="1" fill="' + fg + '"/>');
        }
      }
    }
    return '<svg xmlns="http://www.w3.org/2000/svg" width="' + pxSize + '" height="' + pxSize + '" viewBox="0 0 ' + total + ' ' + total + '" shape-rendering="crispEdges" role="img" aria-label="1회용 ws-pair://v1 페어링 QR 코드">' + rects.join('') + '</svg>';
  }

  function createInitialStore() {
    return {
      version: STORAGE_VERSION,
      localHostId: 'host-0',
      serve: {
        active: true,
        deployTab: 'button', // 'button' | 'cli'
        workerUrl: 'https://ws-relay-seoul.workers.dev',
        hostToken: 'wst_host_0a9f3e7c12d84f5b',
        healthStatus: 'ok', // 'idle' | 'checking' | 'ok' | 'error'
        healthLatencyMs: 28,
        lastHealthCheckedAt: nowIso(-120000),
        pairToken: {
          code: 'PAIR-7492-V1',
          uri: 'ws-pair://v1?relay=wss%3A%2F%2Fws-relay-seoul.workers.dev&host=host-0&name=MacBook-M3&tok=otk_91f7a3e2c8&fp=sha256:9c41e8b2',
          issuedAt: Date.now(),
          expiresAt: Date.now() + 5 * 60 * 1000
        }
      },
      // Paired client devices + inbound paired HostAdapters
      pairedDevices: [
        {
          id: 'dev-iphone',
          name: 'iPhone 16 Pro PWA',
          kind: 'mobile',
          pairedAt: '2026-12-01 18:10',
          lastSeen: '방금 전 · Web Push 구독됨',
          pushSubscribed: true,
          revoking: false
        },
        {
          id: 'dev-ipad',
          name: 'iPad Pro Studio',
          kind: 'tablet',
          pairedAt: '2026-11-29 21:44',
          lastSeen: '32분 전 · WebSocket 대기',
          pushSubscribed: true,
          revoking: false
        },
        {
          id: 'dev-win11',
          name: 'Workstation-Win11 (리버스 링크)',
          kind: 'desktop',
          pairedAt: '2026-11-26 10:05',
          lastSeen: '온라인 · 양방향 릴레이',
          pushSubscribed: false,
          revoking: false
        }
      ],
      /**
       * HostAdapter registry (m PC : n Session)
       */
      hosts: [
        {
          id: 'host-0',
          name: '이 PC',
          shortName: '이 PC',
          os: 'macOS arm64',
          isLocal: true,
          online: true,
          relayUrl: 'wss://ws-relay-seoul.workers.dev',
          fingerprint: 'sha256:9c41e8b2',
          latencyMs: 1
        },
        {
          id: 'host-win11',
          name: 'Workstation-Win11',
          shortName: 'Win11',
          os: 'Windows 11 x64',
          isLocal: false,
          online: true,
          relayUrl: 'wss://ws-relay-win11.workers.dev',
          fingerprint: 'sha256:5d28aa7c',
          latencyMs: 24
        },
        {
          id: 'host-linux',
          name: 'Lab-Linux',
          shortName: 'Lab-Linux',
          os: 'Ubuntu 24.04',
          isLocal: false,
          online: true,
          relayUrl: 'wss://ws-relay-lab.workers.dev',
          fingerprint: 'sha256:71b04e91',
          latencyMs: 39
        }
      ],
      /**
       * Sessions across all HostAdapters.
       * Note: Local sessions (host-0) mirror the realistic Werkschaft Left Session Rail:
       *   Hosted: 메인, 원격채팅, 서브
       *   Non-Hosted: External CLI, Worker
       *   Stopped: 레거시 릴레이 점검
       */
      sessions: [
        {
          id: 'ses-local-main',
          hostId: 'host-0',
          sessionLabel: '메인',
          name: '메인',
          dirName: 'devenv',
          repo: 'devenv',
          repoPath: '~/work/devenv',
          branchName: 'develop',
          branch: 'develop',
          worktreeLabel: 'root',
          harness: 'claude',
          isHosted: true,
          adapterType: 'auto-wake',
          bindingMode: 'remote_bound',
          status: 'active',
          phase: 'idle',
          when: '방금',
          preview: 'wsflow v2 원격 채팅 스펙 및 상태머신 검토 완료',
          current: true
        },
        {
          id: 'ses-local-remote',
          hostId: 'host-0',
          sessionLabel: '원격채팅',
          name: '원격채팅',
          dirName: 'devenv',
          repo: 'devenv',
          repoPath: '~/work/devenv',
          branchName: 'impl/remote-chat-v2',
          branch: 'impl/remote-chat-v2',
          worktreeLabel: 'wt-1',
          harness: 'codex',
          isHosted: true,
          adapterType: 'auto-wake',
          bindingMode: 'remote_bound',
          status: 'active',
          phase: 'turn',
          when: '1분',
          preview: '3컬럼 Drawer & HostAdapter 계약 프로토타입 반영 중',
          current: false
        },
        {
          id: 'ses-local-sub',
          hostId: 'host-0',
          sessionLabel: '서브',
          name: '서브',
          dirName: 'devenv',
          repo: 'devenv',
          repoPath: '~/work/devenv',
          branchName: 'impl/relay-guard',
          branch: 'impl/relay-guard',
          worktreeLabel: 'wt-2',
          harness: 'agy',
          isHosted: true,
          adapterType: 'auto-wake',
          bindingMode: 'unbound',
          status: 'active',
          phase: 'idle',
          when: '6분',
          preview: '로컬 워크트리 대기 중 (드래그하면 local_only 참여 가능)',
          current: false
        },
        {
          id: 'ses-local-cli',
          hostId: 'host-0',
          sessionLabel: 'External CLI',
          name: 'External CLI',
          dirName: 'devenv',
          repo: 'devenv',
          repoPath: '~/work/devenv',
          branchName: 'develop',
          branch: 'develop',
          worktreeLabel: 'cli-tty1',
          harness: 'pi-rpc',
          isHosted: false,
          adapterType: 'manual-poll',
          bindingMode: 'remote_bound',
          status: 'active',
          phase: 'wait',
          when: '3분',
          preview: '수동 mailbox.recv 폴링 대기 중 (미수신 메시지 1건)',
          current: false
        },
        {
          id: 'ses-local-worker',
          hostId: 'host-0',
          sessionLabel: 'Worker',
          name: 'Worker',
          dirName: 'payments-api',
          repo: 'payments-api',
          repoPath: '~/work/payments-api',
          branchName: 'fix/webhook-retry',
          branch: 'fix/webhook-retry',
          worktreeLabel: 'cli-tty2',
          harness: 'codex',
          isHosted: false,
          adapterType: 'manual-poll',
          bindingMode: 'unbound',
          status: 'active',
          phase: 'idle',
          when: '14분',
          preview: '웹훅 재시도 백오프 단위 테스트 준비 완료',
          current: false
        },
        {
          id: 'ses-local-stopped',
          hostId: 'host-0',
          sessionLabel: '릴레이 초기점검',
          name: '릴레이 초기점검',
          dirName: 'devenv',
          repo: 'devenv',
          repoPath: '~/work/devenv',
          branchName: 'archive/v1-spike',
          branch: 'archive/v1-spike',
          worktreeLabel: 'root',
          harness: 'claude',
          isHosted: true,
          adapterType: 'auto-wake',
          bindingMode: 'remote_bound',
          status: 'stopped',
          phase: 'stopped',
          when: '어제',
          preview: '종료된 세션 · 타임라인 읽기 전용 보관',
          current: false
        },
        // Workstation-Win11 remote sessions
        {
          id: 'ses-win-builder',
          hostId: 'host-win11',
          sessionLabel: 'Win-CI-빌더',
          name: 'Win-CI-빌더',
          dirName: 'werkschaft',
          repo: 'werkschaft',
          repoPath: 'C:\\src\\werkschaft',
          branchName: 'release/0.54',
          branch: 'release/0.54',
          worktreeLabel: 'win-wt',
          harness: 'codex',
          isHosted: true,
          adapterType: 'auto-wake',
          bindingMode: 'remote_bound',
          status: 'active',
          phase: 'idle',
          when: '2분',
          preview: 'Windows 트레이 배지 & Antivirus I/O 프로파일 검증 대기',
          current: false
        },
        {
          id: 'ses-win-tester',
          hostId: 'host-win11',
          sessionLabel: 'Playwright-E2E',
          name: 'Playwright-E2E',
          dirName: 'devenv',
          repo: 'devenv',
          repoPath: 'C:\\src\\devenv',
          branchName: 'feat/win-tray-badge',
          branch: 'feat/win-tray-badge',
          worktreeLabel: 'e2e',
          harness: 'pi-rpc',
          isHosted: false,
          adapterType: 'manual-poll',
          bindingMode: 'remote_bound',
          status: 'active',
          phase: 'idle',
          when: '9분',
          preview: 'Chromium 스모크 테스트 큐 대기',
          current: false
        },
        {
          id: 'ses-win-stopped',
          hostId: 'host-win11',
          sessionLabel: 'Win-릴리스-0.54',
          name: 'Win-릴리스-0.54',
          dirName: 'werkschaft',
          repo: 'werkschaft',
          repoPath: 'C:\\src\\werkschaft',
          branchName: 'release/0.54.1',
          branch: 'release/0.54.1',
          worktreeLabel: 'rel',
          harness: 'claude',
          isHosted: true,
          adapterType: 'auto-wake',
          bindingMode: 'remote_bound',
          status: 'stopped',
          phase: 'stopped',
          when: '2일 전',
          preview: 'Windows 릴리스 패키징 완료 후 종료됨',
          current: false
        },
        // Lab-Linux remote sessions
        {
          id: 'ses-linux-bench',
          hostId: 'host-linux',
          sessionLabel: 'Relay-부하테스트',
          name: 'Relay-부하테스트',
          dirName: 'devenv',
          repo: 'devenv',
          repoPath: '/opt/devenv',
          branchName: 'impl/relay-load',
          branch: 'impl/relay-load',
          worktreeLabel: 'bench',
          harness: 'claude',
          isHosted: true,
          adapterType: 'auto-wake',
          bindingMode: 'remote_bound',
          status: 'active',
          phase: 'idle',
          when: '5분',
          preview: 'DO WebSocket 팬아웃 지연 p99 = 11.4ms 확인',
          current: false
        },
        {
          id: 'ses-linux-sec',
          hostId: 'host-linux',
          sessionLabel: 'Cloudflare-감사',
          name: 'Cloudflare-감사',
          dirName: 'infra-ops',
          repo: 'infra-ops',
          repoPath: '/opt/infra-ops',
          branchName: 'main',
          branch: 'main',
          worktreeLabel: 'audit',
          harness: 'agy',
          isHosted: true,
          adapterType: 'auto-wake',
          bindingMode: 'remote_bound',
          status: 'active',
          phase: 'idle',
          when: '18분',
          preview: 'HOST_TOKEN 회전 및 HMAC 서명 검증 준비 완료',
          current: false
        }
      ],
      /**
       * Conversations:
       *  - conv-grp-cross: Cross-PC / Local 1:N group room at max_hops = 4 pause
       *  - conv-dm-main: 1:1 DM with Hosted 메인 showing neutral turn-end divider
       *  - conv-dm-cli: 1:1 DM with External CLI (manual-poll) showing pending vs received badge
       *  - conv-dm-win: 1:1 DM with Win-CI-빌더
       *  - conv-stopped-1: Stopped read-only bound session
       */
      conversations: [
        {
          conv_id: 'conv-grp-cross',
          kind: 'group',
          title: '크로스PC 릴레이 · UI 검증방',
          memberSessionIds: ['ses-local-main', 'ses-win-builder', 'ses-linux-bench'],
          unreadCount: 2,
          muted: false,
          autoFlush: false,
          maxHops: 4,
          consecutiveAgentHops: 4,
          loopPaused: true,
          pendingFlushEvents: [],
          turnNotice: null,
          messages: [
            {
              event_id: 'evt-g101',
              senderType: 'user',
              senderName: '나 (사용자)',
              hostId: 'host-0',
              text: '@메인 @Win-CI-빌더 로컬 대시보드랑 Windows 빌더 둘 다 Reconnect Flush 시 이벤트 중복 없는지 맞춰봐 주세요.',
              ts: '21:14',
              deliveryState: 'delivered',
              consumed_by_cli: 'n/a'
            },
            {
              event_id: 'evt-g102',
              senderType: 'agent',
              sessionId: 'ses-local-main',
              hostId: 'host-0',
              hop: 1,
              text: '[hop 1/4] 로컬 Hosted 기준 `event_id` 멱등 키를 Durable Object 스트림 SEQ와 합쳐서 중복 수신을 차단하겠습니다.',
              ts: '21:14',
              deliveryState: 'delivered',
              consumed_by_cli: 'n/a'
            },
            {
              event_id: 'evt-g103',
              senderType: 'agent',
              sessionId: 'ses-win-builder',
              hostId: 'host-win11',
              hop: 2,
              text: '[hop 2/4] Windows 트레이 알림 훅도 동일 `event_id` 캐시를 씁니다. @Relay-부하테스트 팬아웃 순서 보장이 되나요?',
              ts: '21:15',
              deliveryState: 'delivered',
              consumed_by_cli: 'n/a'
            },
            {
              event_id: 'evt-g104',
              senderType: 'agent',
              sessionId: 'ses-linux-bench',
              hostId: 'host-linux',
              hop: 3,
              text: '[hop 3/4] DO 단일 룸 액터 직렬화로 순서 보장됩니다. 다만 오프라인 재접속 시 `@` 멘션 폭주를 막으려면 `Auto-Flush` 기본 OFF가 안전해요.',
              ts: '21:16',
              deliveryState: 'delivered',
              consumed_by_cli: 'n/a'
            },
            {
              event_id: 'evt-g105',
              senderType: 'agent',
              sessionId: 'ses-local-main',
              hostId: 'host-0',
              hop: 4,
              text: '[hop 4/4] 동의합니다. `Auto-Flush` OFF일 때는 재접속 배너에서 사용자 1탭 승인 후에만 멤버들에게 전달하도록 고정하죠.',
              ts: '21:16',
              deliveryState: 'delivered',
              consumed_by_cli: 'n/a'
            }
          ]
        },
        {
          conv_id: 'conv-dm-main',
          kind: 'dm',
          title: '메인',
          memberSessionIds: ['ses-local-main'],
          unreadCount: 0,
          muted: false,
          autoFlush: false,
          maxHops: 4,
          consecutiveAgentHops: 0,
          loopPaused: false,
          pendingFlushEvents: [],
          turnNotice: {
            ts: '21:12',
            text: '에이전트가 턴을 마쳤습니다 · 별도 답장 없음'
          },
          messages: [
            {
              event_id: 'evt-m201',
              senderType: 'user',
              senderName: '나 (사용자)',
              hostId: 'host-0',
              text: '방금 올린 `dashboard-style.md` 토큰 기준으로 Hosted 아이콘 초록 채움 대비 확인해 둬.',
              ts: '21:10',
              deliveryState: 'delivered',
              consumed_by_cli: 'n/a'
            },
            {
              event_id: 'evt-m202',
              senderType: 'agent',
              sessionId: 'ses-local-main',
              hostId: 'host-0',
              text: '확인했습니다. 다크/라이트 양쪽 모두 `remote_bound` 일 때만 `#i-hosted` 서버 렉트 내부를 `#56d364`(다크) / `#2ea043`(라이트)로 채우고, `local_only`나 `unbound`에서는 내부를 비워 두도록 기록했습니다.',
              ts: '21:11',
              deliveryState: 'delivered',
              consumed_by_cli: 'n/a'
            }
          ]
        },
        {
          conv_id: 'conv-dm-cli',
          kind: 'dm',
          title: 'External CLI',
          memberSessionIds: ['ses-local-cli'],
          unreadCount: 1,
          muted: false,
          autoFlush: false,
          maxHops: 4,
          consecutiveAgentHops: 0,
          loopPaused: false,
          pendingFlushEvents: [],
          turnNotice: null,
          messages: [
            {
              event_id: 'evt-c301',
              senderType: 'user',
              senderName: '나 (사용자)',
              hostId: 'host-0',
              text: '외부 터미널에서 `git status --short` 먼저 점검해 줘.',
              ts: '20:58',
              deliveryState: 'delivered',
              consumed_by_cli: 'received',
              receivedAt: '20:59'
            },
            {
              event_id: 'evt-c302',
              senderType: 'agent',
              sessionId: 'ses-local-cli',
              hostId: 'host-0',
              text: '수신 완료 (`mailbox.recv`): 워킹트리 clean 상태이며 staged 파일은 없습니다.',
              ts: '20:59',
              deliveryState: 'delivered',
              consumed_by_cli: 'n/a'
            },
            {
              event_id: 'evt-c303',
              senderType: 'user',
              senderName: '나 (사용자)',
              hostId: 'host-0',
              text: '좋아, 다음 커밋 전까지 `ai-docs/assets/mockups/261202/remote-chat/` 변경 파일 목록만 검증 대기열에 올려 둬.',
              ts: '21:19',
              deliveryState: 'queued',
              consumed_by_cli: 'pending'
            }
          ]
        },
        {
          conv_id: 'conv-dm-win',
          kind: 'dm',
          title: 'Win-CI-빌더',
          memberSessionIds: ['ses-win-builder'],
          unreadCount: 0,
          muted: true,
          autoFlush: false,
          maxHops: 4,
          consecutiveAgentHops: 0,
          loopPaused: false,
          pendingFlushEvents: [],
          turnNotice: null,
          messages: [
            {
              event_id: 'evt-w401',
              senderType: 'agent',
              sessionId: 'ses-win-builder',
              hostId: 'host-win11',
              text: 'Workstation-Win11 빌드 완료: `wsdashboard.exe` 바이너리 해시 일치 및 트레이 아이콘 테스트 통과.',
              ts: '20:42',
              deliveryState: 'delivered',
              consumed_by_cli: 'n/a'
            }
          ]
        },
        {
          conv_id: 'conv-stopped-1',
          kind: 'dm',
          title: '릴레이 초기점검',
          memberSessionIds: ['ses-local-stopped'],
          unreadCount: 0,
          muted: false,
          autoFlush: false,
          maxHops: 4,
          consecutiveAgentHops: 0,
          loopPaused: false,
          pendingFlushEvents: [],
          readOnly: true,
          turnNotice: null,
          messages: [
            {
              event_id: 'evt-s501',
              senderType: 'agent',
              sessionId: 'ses-local-stopped',
              hostId: 'host-0',
              text: '초기 PoC 검증을 마치고 세션을 종료했습니다. 이 대화는 읽기 전용 아카이브로만 보관됩니다.',
              ts: '어제 22:30',
              deliveryState: 'delivered',
              consumed_by_cli: 'n/a'
            }
          ]
        }
      ],
      selectedConvId: 'conv-grp-cross'
    };
  }

  var store = createInitialStore();

  function getHost(hostId) {
    return store.hosts.find(function (h) { return h.id === hostId; }) || null;
  }

  function getSession(sessionId) {
    return store.sessions.find(function (s) { return s.id === sessionId; }) || null;
  }

  function getConversation(convId) {
    return store.conversations.find(function (c) { return c.conv_id === convId; }) || null;
  }

  function isSessionRemotelyVisible(session) {
    return Boolean(session && session.bindingMode === 'remote_bound');
  }

  function isConversationVisibleInMobile(conv) {
    if (!conv) return false;
    var members = conv.memberSessionIds.map(getSession).filter(Boolean);
    if (!members.length) return false;
    if (conv.kind === 'dm') {
      // Mobile PWA only sees remote_bound DMs (remote PC sessions are paired, local must be remote_bound)
      return isSessionRemotelyVisible(members[0]);
    }
    // Group room is visible in Mobile PWA if Serve is active or contains remote PC / remote_bound members
    return members.some(function (s) {
      return isSessionRemotelyVisible(s);
    });
  }

  function getVisibleConversations(viewport) {
    return store.conversations.filter(function (conv) {
      var members = conv.memberSessionIds.map(getSession).filter(Boolean);
      if (!members.length) return false;
      // Unbound sessions never clutter the chat list
      if (conv.kind === 'dm' && members[0].bindingMode === 'unbound') return false;
      if (viewport === 'mobile') {
        return isConversationVisibleInMobile(conv);
      }
      return true;
    });
  }

  function ensureDmConversationForSession(session) {
    var existing = store.conversations.find(function (c) {
      return c.kind === 'dm' && c.memberSessionIds.length === 1 && c.memberSessionIds[0] === session.id;
    });
    if (existing) return existing;

    var created = {
      conv_id: nextId('conv-dm'),
      kind: 'dm',
      title: session.sessionLabel || session.name,
      memberSessionIds: [session.id],
      unreadCount: 0,
      muted: false,
      autoFlush: false,
      maxHops: 4,
      consecutiveAgentHops: 0,
      loopPaused: false,
      pendingFlushEvents: [],
      readOnly: session.status === 'stopped',
      turnNotice: null,
      messages: [
        {
          event_id: nextId('evt'),
          senderType: 'system',
          hostId: session.hostId,
          text: session.name + ' 세션이 원격 채팅(`remote_bound`)에 연결되었습니다.',
          ts: '방금',
          deliveryState: 'delivered',
          consumed_by_cli: 'n/a'
        }
      ]
    };
    store.conversations.unshift(created);
    return created;
  }

  function isSessionInAnyGroup(sessionId) {
    return store.conversations.some(function (c) {
      return c.kind === 'group' && c.memberSessionIds.indexOf(sessionId) !== -1;
    });
  }

  function formatNowClock() {
    var d = new Date();
    var hh = String(d.getHours()).padStart(2, '0');
    var mm = String(d.getMinutes()).padStart(2, '0');
    return hh + ':' + mm;
  }

  var api = {
    ADAPTER_LABELS: ADAPTER_LABELS,
    BINDING_LABELS: BINDING_LABELS,

    getState: function () {
      return clone(store);
    },

    getHost: function (hostId) {
      var h = getHost(hostId);
      return h ? clone(h) : null;
    },

    getSession: function (sessionId) {
      var s = getSession(sessionId);
      return s ? clone(s) : null;
    },

    getConversation: function (convId) {
      var c = getConversation(convId);
      return c ? clone(c) : null;
    },

    getVisibleConversations: function (viewport) {
      return clone(getVisibleConversations(viewport));
    },

    selectSessionInRail: function (sessionId) {
      var target = getSession(sessionId);
      if (!target || target.hostId !== store.localHostId) return null;
      store.sessions.forEach(function (s) {
        if (s.hostId === store.localHostId) {
          s.current = s.id === sessionId;
        }
      });
      // If bound, focus its DM too
      var dm = store.conversations.find(function (c) {
        return c.kind === 'dm' && c.memberSessionIds[0] === sessionId;
      });
      if (dm && target.bindingMode !== 'unbound') {
        store.selectedConvId = dm.conv_id;
        dm.unreadCount = 0;
      }
      return this.getState();
    },

    selectConversation: function (convId) {
      var conv = getConversation(convId);
      if (!conv) return null;
      store.selectedConvId = conv.conv_id;
      conv.unreadCount = 0;
      return clone(conv);
    },

    /**
     * Toggle remote exposure (remote_bound <-> local_only/unbound).
     * Never silently promotes local_only when turning OFF if member stays in a local group.
     */
    setSessionRemoteExposure: function (sessionId, enabled) {
      var session = getSession(sessionId);
      if (!session) return { ok: false, error: '세션을 찾을 수 없습니다.' };

      if (enabled) {
        session.bindingMode = 'remote_bound';
        var dm = ensureDmConversationForSession(session);
        store.selectedConvId = dm.conv_id;
      } else {
        session.bindingMode = isSessionInAnyGroup(sessionId) ? 'local_only' : 'unbound';
      }

      return {
        ok: true,
        session: clone(session),
        state: this.getState()
      };
    },

    /**
     * Set Serve deploy tab or configuration fields.
     */
    updateServeConfig: function (patch) {
      if (!patch || typeof patch !== 'object') return clone(store.serve);
      if (typeof patch.deployTab === 'string') store.serve.deployTab = patch.deployTab;
      if (typeof patch.workerUrl === 'string') store.serve.workerUrl = patch.workerUrl.trim();
      if (typeof patch.hostToken === 'string') store.serve.hostToken = patch.hostToken.trim();
      if (typeof patch.active === 'boolean') store.serve.active = patch.active;
      return clone(store.serve);
    },

    /**
     * Simulate live `/v1/health` check against Cloudflare Worker URL + HOST_TOKEN.
     */
    checkServeHealth: function () {
      var url = (store.serve.workerUrl || '').trim();
      var token = (store.serve.hostToken || '').trim();
      var validUrl = /^https?:\/\/.+/.test(url);
      var validToken = token.length >= 8;

      if (!validUrl || !validToken) {
        store.serve.healthStatus = 'error';
        store.serve.healthLatencyMs = null;
        store.serve.lastHealthCheckedAt = nowIso();
        return {
          ok: false,
          status: 401,
          error: !validUrl
            ? 'Worker URL 형식이 올바르지 않습니다 (https://...).'
            : 'HOST_TOKEN이 비어 있거나 너무 짧습니다.'
        };
      }

      store.serve.healthStatus = 'ok';
      store.serve.healthLatencyMs = 19 + Math.floor(Math.random() * 18);
      store.serve.lastHealthCheckedAt = nowIso();
      return {
        ok: true,
        status: 200,
        latencyMs: store.serve.healthLatencyMs,
        relay: url,
        doActor: 'room-router-v2'
      };
    },

    /**
     * Issue a fresh 5-minute one-time ws-pair://v1 URI.
     */
    regeneratePairToken: function () {
      var rnd = Math.random().toString(36).slice(2, 10);
      var code = 'PAIR-' + Math.floor(1000 + Math.random() * 9000) + '-V1';
      var encodedRelay = encodeURIComponent(store.serve.workerUrl || 'https://ws-relay-seoul.workers.dev');
      var uri = 'ws-pair://v1?relay=' + encodedRelay + '&host=host-0&name=MacBook-M3&tok=otk_' + rnd + '&fp=sha256:9c41e8b2';
      store.serve.pairToken = {
        code: code,
        uri: uri,
        issuedAt: Date.now(),
        expiresAt: Date.now() + 5 * 60 * 1000
      };
      return clone(store.serve.pairToken);
    },

    /**
     * Revoke a paired client device after 1.5s hold confirmation.
     */
    revokePairedDevice: function (deviceId) {
      var idx = store.pairedDevices.findIndex(function (d) { return d.id === deviceId; });
      if (idx === -1) return { ok: false, error: '기기를 찾을 수 없습니다.' };
      var removed = store.pairedDevices.splice(idx, 1)[0];
      return { ok: true, removed: clone(removed), pairedDevices: clone(store.pairedDevices) };
    },

    /**
     * Redeem an inbound ws-pair://v1 URI (from QR scan or URI paste modal on Desktop/Mobile).
     */
    redeemPairingUri: function (rawUri) {
      var text = String(rawUri || '').trim();
      if (!text) return { ok: false, error: 'ws-pair://v1 URI를 입력해 주세요.' };
      if (text.indexOf('ws-pair://v1') !== 0 && text.indexOf('ws-remote://pair') !== 0) {
        return { ok: false, error: '유효한 ws-pair://v1 URI 형식이 아닙니다.' };
      }

      var queryPart = text.split('?')[1] || '';
      var params = new URLSearchParams(queryPart);
      var hostName = params.get('name') || ('Remote-Node-' + String(store.hosts.length));
      var relay = params.get('relay') || 'wss://ws-relay-edge.workers.dev';
      var fp = params.get('fp') || ('sha256:' + Math.random().toString(16).slice(2, 10));

      // Prevent duplicate sample collision by naming sequentially if same name exists
      if (store.hosts.some(function (h) { return h.name === hostName; })) {
        hostName = hostName + '-' + store.hosts.length;
      }

      var hostId = nextId('host');
      var newHost = {
        id: hostId,
        name: hostName,
        shortName: hostName.slice(0, 12),
        os: params.get('os') || 'Linux / Remote HostAdapter',
        isLocal: false,
        online: true,
        relayUrl: relay,
        fingerprint: fp,
        latencyMs: 31
      };
      store.hosts.push(newHost);

      var newSession = {
        id: nextId('ses'),
        hostId: hostId,
        sessionLabel: hostName + '-메인',
        name: hostName + '-메인',
        dirName: params.get('repo') || 'edge-service',
        repo: params.get('repo') || 'edge-service',
        repoPath: '~/workspace/edge-service',
        branchName: 'main',
        branch: 'main',
        worktreeLabel: 'remote',
        harness: 'claude',
        isHosted: true,
        adapterType: 'auto-wake',
        bindingMode: 'remote_bound',
        status: 'active',
        phase: 'idle',
        when: '방금',
        preview: '방금 ws-pair://v1 핸드셰이크로 연결됨',
        current: false
      };
      store.sessions.push(newSession);

      var dm = ensureDmConversationForSession(newSession);
      dm.messages.push({
        event_id: nextId('evt'),
        senderType: 'agent',
        sessionId: newSession.id,
        hostId: hostId,
        text: hostName + ' HostAdapter 페어링이 완료되었습니다. 원격 턴 전달이 준비되었습니다.',
        ts: formatNowClock(),
        deliveryState: 'delivered',
        consumed_by_cli: 'n/a'
      });

      store.selectedConvId = dm.conv_id;
      return {
        ok: true,
        host: clone(newHost),
        session: clone(newSession),
        conversation: clone(dm)
      };
    },

    /**
     * Create a new 1:N group room. Adding an unbound local session keeps it local_only.
     */
    createGroupConversation: function (title, memberSessionIds) {
      var uniqueIds = [];
      (memberSessionIds || []).forEach(function (sid) {
        if (uniqueIds.indexOf(sid) === -1 && getSession(sid)) uniqueIds.push(sid);
      });
      if (!uniqueIds.length) {
        return { ok: false, error: '최소 1개 이상의 세션을 선택해 주세요.' };
      }

      var promotedLocalOnly = [];
      uniqueIds.forEach(function (sid) {
        var s = getSession(sid);
        if (s && s.bindingMode === 'unbound') {
          s.bindingMode = 'local_only';
          promotedLocalOnly.push(s.name);
        }
      });

      var conv = {
        conv_id: nextId('conv-grp'),
        kind: 'group',
        title: (title || '').trim() || ('단톡방 · ' + uniqueIds.length + '명'),
        memberSessionIds: uniqueIds,
        unreadCount: 0,
        muted: false,
        autoFlush: false,
        maxHops: 4,
        consecutiveAgentHops: 0,
        loopPaused: false,
        pendingFlushEvents: [],
        turnNotice: null,
        messages: [
          {
            event_id: nextId('evt'),
            senderType: 'system',
            hostId: store.localHostId,
            text: '단톡방이 개설되었습니다 (`max_hops = 4`, `Auto-Flush = OFF`).' +
              (promotedLocalOnly.length ? ' (' + promotedLocalOnly.join(', ') + ': 로컬 전용 local_only 합류)' : ''),
            ts: formatNowClock(),
            deliveryState: 'delivered',
            consumed_by_cli: 'n/a'
          }
        ]
      };
      store.conversations.unshift(conv);
      store.selectedConvId = conv.conv_id;
      return { ok: true, conversation: clone(conv), promotedLocalOnly: promotedLocalOnly };
    },

    /**
     * Add a session member (or batch of sessions from workspace/branch drag) to a room.
     * KEY RULE (1563=a, 1564=a): Dropping an unbound local session sets bindingMode='local_only'
     * and NEVER turns Serve remote exposure ('remote_bound') ON.
     */
    addSessionToGroup: function (convId, sessionId, viaDragDrop) {
      return this.addSessionsToGroup(convId, [sessionId], {
        viaDragDrop: Boolean(viaDragDrop),
        kind: 'session'
      });
    },

    addSessionsToGroup: function (convId, sessionIds, meta) {
      meta = meta || {};
      var conv = getConversation(convId);
      if (!conv) return { ok: false, error: '대상 채팅방을 찾을 수 없습니다.' };

      var validSessions = [];
      (sessionIds || []).forEach(function (sid) {
        var s = getSession(sid);
        if (s && s.status !== 'stopped' && validSessions.every(function (x) { return x.id !== s.id; })) {
          validSessions.push(s);
        }
      });
      if (!validSessions.length) {
        return { ok: false, error: '추가할 수 있는 활성 세션이 없습니다.' };
      }

      // If target conversation is a DM, upgrade into a new Group Room with DM member + dragged sessions
      if (conv.kind !== 'group') {
        var combined = [conv.memberSessionIds[0]];
        validSessions.forEach(function (s) {
          if (combined.indexOf(s.id) === -1) combined.push(s.id);
        });
        if (combined.length === 1) {
          return { ok: true, alreadyMember: true, conversation: clone(conv), session: clone(validSessions[0]) };
        }
        var hostSession = getSession(conv.memberSessionIds[0]);
        var baseLabel = hostSession ? (hostSession.sessionLabel || hostSession.name) : '세션';
        var addedLabel = meta.label || (validSessions.length === 1
          ? (validSessions[0].sessionLabel || validSessions[0].name)
          : (validSessions.length + '개 세션'));
        var newTitle = baseLabel + ' + ' + addedLabel;
        var res = this.createGroupConversation(newTitle, combined);
        var anyLocalOnly = validSessions.some(function (s) { return getSession(s.id).bindingMode === 'local_only'; });
        return {
          ok: res.ok,
          createdNewGroup: true,
          keptRemoteOff: anyLocalOnly,
          addedCount: validSessions.length,
          conversation: res.conversation,
          session: this.getSession(validSessions[0].id),
          toastMessage: res.promotedLocalOnly && res.promotedLocalOnly.length
            ? (meta.kind === 'branch' && meta.branchName
                ? meta.branchName + ' 브랜치 세션 ' + validSessions.length + '개를 로컬 전용으로 새 단톡방에 추가 · 원격 노출 OFF 유지'
                : (meta.kind === 'workspace' && meta.label
                    ? meta.label + ' 워크스페이스 세션 ' + validSessions.length + '개를 로컬 전용으로 새 단톡방에 추가 · 원격 노출 OFF 유지'
                    : '로컬 전용으로 단톡방 참여 · 원격 노출 OFF 유지'))
            : addedLabel + ' 멤버로 새 단톡방을 만들었습니다.'
        };
      }

      var added = [];
      var promoted = [];
      validSessions.forEach(function (session) {
        if (conv.memberSessionIds.indexOf(session.id) !== -1) return;
        if (session.bindingMode === 'unbound') {
          session.bindingMode = 'local_only';
          promoted.push(session.sessionLabel || session.name);
        }
        conv.memberSessionIds.push(session.id);
        added.push(session);
      });

      if (!added.length) {
        return { ok: true, alreadyMember: true, conversation: clone(conv), session: clone(validSessions[0]) };
      }

      var keptRemoteOff = added.some(function (s) { return s.bindingMode === 'local_only'; });
      var joinedNames = added.map(function (s) { return s.sessionLabel || s.name; }).join(', ');
      conv.messages.push({
        event_id: nextId('evt'),
        senderType: 'system',
        hostId: added[0].hostId,
        text: joinedNames + ' 합류 (' +
          (promoted.length ? '로컬 전용 `local_only` · 원격 노출 OFF 유지' : '그룹 참여') +
          (meta.viaDragDrop ? ' · 드래그 앤 드롭' : '') + ')',
        ts: formatNowClock(),
        deliveryState: 'delivered',
        consumed_by_cli: 'n/a'
      });

      var toastMsg;
      if (promoted.length) {
        if (meta.kind === 'branch' && meta.branchName) {
          toastMsg = meta.branchName + ' 브랜치 세션 ' + added.length + '개를 로컬 전용으로 단톡방에 추가 · 원격 노출 OFF 유지';
        } else if (meta.kind === 'workspace' && meta.label) {
          toastMsg = meta.label + ' 워크스페이스 세션 ' + added.length + '개를 로컬 전용으로 단톡방에 추가 · 원격 노출 OFF 유지';
        } else {
          toastMsg = '로컬 전용으로 단톡방 참여 · 원격 노출 OFF 유지';
        }
      } else {
        toastMsg = added.length === 1
          ? (added[0].sessionLabel || added[0].name) + ' 세션이 단톡방에 참여했습니다.'
          : (meta.label ? meta.label + ' (' + added.length + '개 세션)이 단톡방에 참여했습니다.' : added.length + '개 세션이 단톡방에 참여했습니다.');
      }

      return {
        ok: true,
        alreadyMember: false,
        keptRemoteOff: keptRemoteOff,
        addedCount: added.length,
        conversation: clone(conv),
        session: clone(added[0]),
        toastMessage: toastMsg
      };
    },

    /**
     * Create a brand-new room directly from dropping a session, branch, or workspace
     * onto the Column 2 blue dashed drop placeholder.
     */
    createConversationFromDrag: function (payload) {
      payload = payload || {};
      var validSessions = [];
      (payload.sessionIds || []).forEach(function (sid) {
        var s = getSession(sid);
        if (s && s.status !== 'stopped' && validSessions.every(function (x) { return x.id !== s.id; })) {
          validSessions.push(s);
        }
      });
      if (!validSessions.length) {
        return { ok: false, error: '새 채팅방을 만들 활성 세션이 없습니다.' };
      }

      var title = payload.label || (validSessions[0].sessionLabel || validSessions[0].name);
      if (payload.kind === 'branch' && payload.dirName && payload.branchName) {
        title = payload.dirName + ' · ' + payload.branchName;
      } else if (payload.kind === 'workspace' && payload.label) {
        title = payload.label;
      }

      var res = this.createGroupConversation(title, validSessions.map(function (s) { return s.id; }));
      if (!res.ok) return res;

      var toastMsg;
      if (res.promotedLocalOnly && res.promotedLocalOnly.length) {
        if (payload.kind === 'branch' && payload.branchName) {
          toastMsg = payload.branchName + ' 브랜치 세션 ' + validSessions.length + '개로 새 채팅방 생성 (로컬 전용 · 원격 노출 OFF 유지)';
        } else if (payload.kind === 'workspace' && payload.label) {
          toastMsg = payload.label + ' 워크스페이스 세션 ' + validSessions.length + '개로 새 채팅방 생성 (로컬 전용 · 원격 노출 OFF 유지)';
        } else {
          toastMsg = title + ' 새 채팅방 생성 (로컬 전용 · 원격 노출 OFF 유지)';
        }
      } else {
        toastMsg = title + ' (' + validSessions.length + '개 세션) 새 채팅방을 만들었습니다.';
      }

      return {
        ok: true,
        conversation: res.conversation,
        promotedLocalOnly: res.promotedLocalOnly,
        toastMessage: toastMsg
      };
    },

    removeSessionFromGroup: function (convId, sessionId) {
      var conv = getConversation(convId);
      if (!conv || conv.kind !== 'group') return { ok: false, error: '단톡방이 아닙니다.' };
      if (conv.memberSessionIds.length <= 1) {
        return { ok: false, error: '최소 1명의 멤버는 유지해야 합니다.' };
      }
      var idx = conv.memberSessionIds.indexOf(sessionId);
      if (idx === -1) return { ok: false, error: '멤버가 아닙니다.' };
      var removed = getSession(sessionId);
      conv.memberSessionIds.splice(idx, 1);

      // Revert local_only back to unbound if no other group holds it
      if (removed && removed.bindingMode === 'local_only' && !isSessionInAnyGroup(sessionId)) {
        removed.bindingMode = 'unbound';
      }

      conv.messages.push({
        event_id: nextId('evt'),
        senderType: 'system',
        hostId: store.localHostId,
        text: (removed ? removed.name : sessionId) + ' 멤버가 단톡방에서 제외되었습니다.',
        ts: formatNowClock(),
        deliveryState: 'delivered',
        consumed_by_cli: 'n/a'
      });

      return { ok: true, conversation: clone(conv) };
    },

    toggleMute: function (convId) {
      var conv = getConversation(convId);
      if (!conv) return null;
      conv.muted = !conv.muted;
      return clone(conv);
    },

    toggleAutoFlush: function (convId) {
      var conv = getConversation(convId);
      if (!conv || conv.kind !== 'group') return null;
      conv.autoFlush = !conv.autoFlush;
      return clone(conv);
    },

    /**
     * Send user message into a 1:1 DM or 1:N Group Room.
     */
    sendMessage: function (convId, rawText) {
      var conv = getConversation(convId);
      var text = String(rawText || '').trim();
      if (!conv) return { ok: false, error: '대화를 찾을 수 없습니다.' };
      if (conv.readOnly) return { ok: false, error: '종료된 세션은 읽기 전용입니다.' };
      if (!text) return { ok: false, error: '메시지를 입력해 주세요.' };

      var members = conv.memberSessionIds.map(getSession).filter(Boolean);
      var primaryMember = members[0];
      var isManualPoll = conv.kind === 'dm' && primaryMember && primaryMember.adapterType === 'manual-poll';

      var msg = {
        event_id: nextId('evt'),
        senderType: 'user',
        senderName: '나 (사용자)',
        hostId: store.localHostId,
        text: text,
        ts: formatNowClock(),
        deliveryState: isManualPoll ? 'queued' : 'delivered',
        consumed_by_cli: isManualPoll ? 'pending' : 'n/a'
      };
      conv.messages.push(msg);
      conv.turnNotice = null;

      // Reset consecutive agent hop budget on explicit human turn
      conv.consecutiveAgentHops = 0;
      conv.loopPaused = false;

      var triggeredReply = null;
      if (!conv.muted && !isManualPoll && members.length) {
        // Pick mentioned member or first auto-wake member
        var responder = members.find(function (m) {
          return text.indexOf('@' + m.name) !== -1 && m.status !== 'stopped';
        }) || members.find(function (m) {
          return m.adapterType === 'auto-wake' && m.status !== 'stopped';
        });

        if (responder) {
          conv.consecutiveAgentHops = 1;
          triggeredReply = {
            event_id: nextId('evt'),
            senderType: 'agent',
            sessionId: responder.id,
            hostId: responder.hostId,
            hop: conv.kind === 'group' ? 1 : undefined,
            text: conv.kind === 'group'
              ? '[hop 1/' + conv.maxHops + '] 요청 수신 완료. `' + responder.name + '` 기준으로 변경 사항 반영 후 공유하겠습니다.'
              : '네, 요청하신 내용 확인했습니다. `' + responder.name + '` 컨텍스트에서 바로 이어서 처리하겠습니다.',
            ts: formatNowClock(),
            deliveryState: 'delivered',
            consumed_by_cli: 'n/a'
          };
          conv.messages.push(triggeredReply);
        }
      }

      return {
        ok: true,
        message: clone(msg),
        reply: triggeredReply ? clone(triggeredReply) : null,
        conversation: clone(conv)
      };
    },

    /**
     * Simulate manual-poll `mailbox.recv` consumption on a pending CLI message.
     */
    simulateMailboxRecv: function (convId, eventId) {
      var conv = getConversation(convId);
      if (!conv) return { ok: false, error: '대화를 찾을 수 없습니다.' };
      var targetMsg = conv.messages.find(function (m) { return m.event_id === eventId; });
      if (!targetMsg) return { ok: false, error: '메시지를 찾을 수 없습니다.' };

      targetMsg.consumed_by_cli = 'received';
      targetMsg.deliveryState = 'delivered';
      targetMsg.receivedAt = formatNowClock();

      var cliSession = getSession(conv.memberSessionIds[0]);
      if (cliSession) {
        conv.messages.push({
          event_id: nextId('evt'),
          senderType: 'agent',
          sessionId: cliSession.id,
          hostId: cliSession.hostId,
          text: '`mailbox.recv` 폴링 확인 (' + targetMsg.event_id + ') — CLI 워커가 지시를 수신하고 실행 큐에 적재했습니다.',
          ts: formatNowClock(),
          deliveryState: 'delivered',
          consumed_by_cli: 'n/a'
        });
      }
      return { ok: true, conversation: clone(conv) };
    },

    /**
     * Simulate 1:1 neutral turn completion without explicit reply ((1556)=a).
     * In group rooms, silent members produce zero warning.
     */
    simulateTurnEndNoReply: function (convId) {
      var conv = getConversation(convId || 'conv-dm-main');
      if (!conv) return { ok: false, error: '대화를 찾을 수 없습니다.' };
      if (conv.kind === 'group') {
        return {
          ok: true,
          silentGroup: true,
          conversation: clone(conv),
          toastMessage: '단톡방에서는 응답 없는 멤버에게 별도 경고나 시스템 배너를 띄우지 않습니다.'
        };
      }
      conv.turnNotice = {
        ts: formatNowClock(),
        text: '에이전트가 턴을 마쳤습니다 · 별도 답장 없음'
      };
      return { ok: true, silentGroup: false, conversation: clone(conv) };
    },

    /**
     * Continue +4 hops after max_hops loop guard paused the group room ((1563)=a).
     */
    continueGroupHops: function (convId) {
      var conv = getConversation(convId);
      if (!conv || conv.kind !== 'group') return { ok: false, error: '단톡방이 아닙니다.' };
      conv.maxHops += 4;
      conv.loopPaused = false;

      var members = conv.memberSessionIds.map(getSession).filter(function (s) {
        return s && s.status !== 'stopped';
      });
      var nextAgent = members[1] || members[0];
      if (nextAgent && !conv.muted) {
        conv.consecutiveAgentHops += 1;
        conv.messages.push({
          event_id: nextId('evt'),
          senderType: 'agent',
          sessionId: nextAgent.id,
          hostId: nextAgent.hostId,
          hop: conv.consecutiveAgentHops,
          text: '[hop ' + conv.consecutiveAgentHops + '/' + conv.maxHops + '] 루프 상한 +4 hops 연장 승인됨. 이어서 교차 검증 결과를 정리합니다.',
          ts: formatNowClock(),
          deliveryState: 'delivered',
          consumed_by_cli: 'n/a'
        });
      }
      return { ok: true, conversation: clone(conv) };
    },

    /**
     * Simulate Reconnect Flush when client/device reconnects after offline period ((1565)=a).
     * - Delivers 2 missed agent replies into the group timeline.
     * - When autoFlush is OFF, stages pendingFlushEvents and surfaces 1-tap confirmation bar.
     * - When autoFlush is ON, forwards immediately to group members without extra confirmation.
     */
    simulateReconnectFlush: function (convId) {
      var conv = getConversation(convId);
      if (!conv || conv.kind !== 'group') {
        // Default to primary group room if current view is a DM
        conv = store.conversations.find(function (c) { return c.kind === 'group'; }) || null;
      }
      if (!conv) return { ok: false, error: '재접속 Flush 대상 단톡방이 없습니다.' };

      var missed1 = {
        event_id: nextId('evt'),
        senderType: 'agent',
        sessionId: 'ses-win-builder',
        hostId: 'host-win11',
        text: '[오프라인 수신 #1] @메인 Windows 쪽 WebSocket 재연결 백오프 측정값(320ms)을 공유했습니다.',
        ts: formatNowClock(),
        deliveryState: 'delivered',
        consumed_by_cli: 'n/a'
      };
      var missed2 = {
        event_id: nextId('evt'),
        senderType: 'agent',
        sessionId: 'ses-linux-bench',
        hostId: 'host-linux',
        text: '[오프라인 수신 #2] @Win-CI-빌더 DO 큐 스냅샷 직렬화 검증 완료했습니다.',
        ts: formatNowClock(),
        deliveryState: 'delivered',
        consumed_by_cli: 'n/a'
      };

      conv.messages.push(missed1, missed2);
      store.selectedConvId = conv.conv_id;

      if (conv.autoFlush) {
        conv.pendingFlushEvents = [];
        conv.messages.push({
          event_id: nextId('evt'),
          senderType: 'system',
          hostId: store.localHostId,
          text: 'Auto-Flush ON: 오프라인 중 도착한 2건의 응답을 단톡방 멤버들에게 즉시 전달했습니다.',
          ts: formatNowClock(),
          deliveryState: 'delivered',
          consumed_by_cli: 'n/a'
        });
        return { ok: true, autoForwarded: true, conversation: clone(conv) };
      }

      conv.pendingFlushEvents = [missed1.event_id, missed2.event_id];
      return { ok: true, autoForwarded: false, conversation: clone(conv) };
    },

    /**
     * Resolve pending Reconnect Flush confirmation bar: 'deliver' | 'skip'.
     */
    resolvePendingFlush: function (convId, action) {
      var conv = getConversation(convId);
      if (!conv) return { ok: false, error: '대화를 찾을 수 없습니다.' };
      var count = (conv.pendingFlushEvents || []).length || 2;
      conv.pendingFlushEvents = [];

      conv.messages.push({
        event_id: nextId('evt'),
        senderType: 'system',
        hostId: store.localHostId,
        text: action === 'deliver'
          ? '재접속 Flush 승인: 대기 중이던 ' + count + '건의 응답을 단톡방 멤버들에게 전달했습니다.'
          : '재접속 Flush 건너뜀: ' + count + '건의 응답은 타임라인에만 보관하고 멤버들에게 재전달하지 않았습니다.',
        ts: formatNowClock(),
        deliveryState: 'delivered',
        consumed_by_cli: 'n/a'
      });

      return { ok: true, action: action, count: count, conversation: clone(conv) };
    },

    /**
     * Build portable JSON snapshot of Address Book hosts/endpoints ((1566)=a).
     */
    exportAddressBookSnapshot: function () {
      var payload = {
        schema: 'ws-address-book/v1',
        exportedAt: nowIso(),
        hosts: store.hosts.map(function (h) {
          return {
            id: h.id,
            name: h.name,
            os: h.os,
            isLocal: h.isLocal,
            relayUrl: h.relayUrl,
            fingerprint: h.fingerprint
          };
        })
      };
      return JSON.stringify(payload, null, 2);
    },

    /**
     * Import Address Book snapshot JSON and merge unseen remote HostAdapters.
     */
    importAddressBookSnapshot: function (rawJson) {
      var parsed;
      try {
        parsed = JSON.parse(String(rawJson || ''));
      } catch (e) {
        return { ok: false, error: '유효한 JSON 형식이 아닙니다.' };
      }
      if (!parsed || !Array.isArray(parsed.hosts)) {
        return { ok: false, error: '`hosts` 배열이 포함된 주소록 스냅샷이 아닙니다.' };
      }

      var addedHosts = [];
      parsed.hosts.forEach(function (h) {
        if (!h || !h.name) return;
        var exists = store.hosts.some(function (cur) {
          return cur.id === h.id || (cur.fingerprint && cur.fingerprint === h.fingerprint && cur.name === h.name);
        });
        if (!exists) {
          var newHostId = nextId('host');
          var importedHost = {
            id: newHostId,
            name: String(h.name),
            shortName: String(h.name).slice(0, 12),
            os: String(h.os || 'Remote Host'),
            isLocal: false,
            online: true,
            relayUrl: String(h.relayUrl || 'wss://ws-relay-edge.workers.dev'),
            fingerprint: String(h.fingerprint || ('sha256:' + nextId('fp'))),
            latencyMs: 36
          };
          store.hosts.push(importedHost);
          store.sessions.push({
            id: nextId('ses'),
            hostId: newHostId,
            sessionLabel: importedHost.name + '-메인',
            name: importedHost.name + '-메인',
            dirName: 'restored-repo',
            repo: 'restored-repo',
            repoPath: '~/workspace/restored',
            branchName: 'main',
            branch: 'main',
            worktreeLabel: 'remote',
            harness: 'claude',
            isHosted: true,
            adapterType: 'auto-wake',
            bindingMode: 'remote_bound',
            status: 'active',
            phase: 'idle',
            when: '복원됨',
            preview: '주소록 스냅샷에서 복원된 HostAdapter',
            current: false
          });
          addedHosts.push(importedHost.name);
        }
      });

      return {
        ok: true,
        addedCount: addedHosts.length,
        addedHosts: addedHosts
      };
    },

    buildQrSvg: buildQrSvg
  };

  global.WsRemoteMockApi = api;
})(typeof window !== 'undefined' ? window : globalThis);
