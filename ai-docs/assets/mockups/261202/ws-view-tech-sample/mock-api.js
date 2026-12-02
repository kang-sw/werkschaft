/**
 * mock-api.js — Synchronous in-memory fixture & contract adapter for
 * Werkschaft <ws:view> Real-World Technical Sample
 * (grounded in ai-docs/tickets/ready/261202-feat-daemon-control-timed-approval.md).
 */
(function (global) {
  'use strict';

  const META = {
    contract: 'ws-view-article/v2-tech-sample',
    compatTier: 'T0 transparent / T1 body-child fallback',
    sourceTicket: '261202-feat-daemon-control-timed-approval'
  };

  /** Compact Hover <v:term> chips (code/type tag rendered in popover header) */
  const TERMS = {
    scopeKey: {
      id: 'scopeKey',
      label: 'scopeKey',
      tag: 'exact · no wildcard',
      tone: 'blue',
      title: '정규화 스코프 키 (scopeKey)',
      definition: '와일드카드(*)를 금지하고 요청 단위로 정확히 일치하는 3종 정규화 문법만 허용합니다.',
      codeHtml:
        'daemon.curl:&lt;METHOD&gt;:&lt;normalized_path&gt;\n' +
        'daemon.ui:click_ref | daemon.ui:fill_ref\n' +
        'mcp:&lt;tool_name&gt;  (companion-work 전용)',
      miniSvg: 'scope'
    },
    conversation: {
      id: 'conversation',
      label: 's.conversation',
      tag: 'server-bound ID',
      tone: 'purple',
      title: '서버 바인딩 세션 ID (s.conversation)',
      definition: '클라이언트가 전달한 session_key 대신 mcp.Server의 위조 불가 reply ID를 callerSessionID로 사용합니다. 비어 있으면 fail-closed로 1회 승인만 수행합니다.',
      codeHtml: 'key = (callerSessionID = s.conversation, scopeKey)',
      miniSvg: 'session'
    },
    t0: {
      id: 't0',
      label: 'T0',
      tag: 'patch-safe',
      tone: 'green',
      title: 'T0 투명 호환 (Patch-Safe)',
      definition: '신규 도구·필드(ttl_sec)·라우트·SSE 이벤트(daemon-grant-state)가 모두 additive이며 디스크 스키마 변경이 0건이라 구버전 바이너리와 충돌하지 않습니다.',
      codeHtml: '0 files written · unknown SSE events ignored · ttl_sec defaults to 0',
      miniSvg: 'compat'
    },
    dcPlace: {
      id: 'dcPlace',
      label: 'dcPlace()',
      tag: 'single tab_id dock',
      tone: 'blue',
      title: '단일 배너 동적 도킹 (dcPlace)',
      definition: '최상위 셸의 단 하나뿐인 section[data-daemon-confirm]을 활성 화면에 따라 #companion-messenger, .dc-pane-host, 셸 폴백으로 이동합니다.',
      codeHtml: 'data-dc-dock="pane" | "messenger" | (shell fallback)',
      miniSvg: 'dock'
    },
    isTrusted: {
      id: 'isTrusted',
      label: 'isTrusted 가드',
      tag: 'anti-self-approval',
      tone: 'amber',
      title: '자가 승인 방지 (isTrusted + DOM 제외)',
      definition: '모든 배너·필·팝오버에 data-ws-dom-exclude="1"을 부여해 daemon.dom/ui 탐색에서 감추고, 실제 사용자 클릭(event.isTrusted === true)만 수락합니다.',
      codeHtml: 'if (!event.isTrusted) return;\n[data-ws-dom-exclude="1"]',
      miniSvg: 'shield'
    },
    forbiddenPath: {
      id: 'forbiddenPath',
      label: 'isDaemonCurlForbiddenPath',
      tag: 'permanent block',
      tone: 'red',
      title: '영구 차단 경로 & 엄격 TTL 검증',
      definition: '/api/config, /api/daemon/bridge-reply, /api/daemon/grants*는 요청·승인·자동통과 모두 영구 거부됩니다. 번들 요청의 누락/범위외 ttl_sec도 400 invalid_ttl로 거절합니다.',
      codeHtml: 'daemon_curl.go:78-125  → forbidden_path\ndaemon_bridge.go:754   → 400 invalid_ttl',
      miniSvg: 'block'
    },
    mcpGuard: {
      id: 'mcpGuard',
      label: 'mcp: 가드 (164)',
      tag: 'companion-work only',
      tone: 'purple',
      title: 'mcp: 스코프 호출자 제한 (Decision 164)',
      definition: 'mcp:<tool_name> 스코프는 companionWorkApprovalGate만 소비하므로, 일반 리드 호출 시 invalid_request로 즉시 거절해 빈 권한 표시를 막습니다.',
      codeHtml: 'caller != "companion-work" && startsWith("mcp:") → invalid_request',
      miniSvg: 'guard'
    }
  };

  /** Indented <v:deep> rigor blocks (exact file paths, contracts, edge cases) */
  const DEEPS = {
    store: {
      id: 'store',
      tone: 'blue',
      summary: '스토어 계약 · Fast-Pass 판정 · daemon.request_permission 스키마',
      badge: '0 file I/O · T0',
      notes: [
        'Live Tab 우선 검증 (159): RequestDaemonConfirmation은 활성 로컬 대시보드 탭 선택 뒤에 GrantStore를 조회합니다. 열린 탭이 없으면 일치하는 TTL이 있어도 no_active_tab으로 fail-closed합니다.',
        '지연 정리 (162): 만료 브로드캐스트 타이머 없이 Check/List/HasAllWithMinTTL에서 지연 정리하고, daemon-grant-state는 추가·연장·회수 시에만 푸시합니다.',
        'Fast-Pass & 자동 연장: 모든 요청 스코프의 남은 TTL이 duration_minutes 이상이면 배너 없이 즉시 승인(fast_pass: true, granted_ttl_sec: 0)하고, 기존 grant 연장 시 max(existing.expires_at, now + ttl_sec)를 적용합니다.'
      ],
      codeBlock:
        '// daemon.request_permission 입력 / 성공 응답 (160)\n' +
        'Input:  { scopes: ["daemon.ui:click_ref", "daemon.curl:POST:/api/..."], duration_minutes: 1..30, reason: "..." }\n' +
        'Output: { approved: true, fast_pass: bool, granted_ttl_sec: int, scopes: [...], expires_at: <unix_ms> }',
      kv: [
        { k: '소유자 · 동시성', v: 'wsdashboard.Daemon (sync.Mutex in-memory map)', mono: true },
        { k: '파일 터치 예산', v: '0회 (grant / check / tick / revoke)', tone: 'green', mono: true },
        { k: '등록 위치', v: 'internal/mcp/daemon_tools.go:50-54', mono: true }
      ]
    },
    ui: {
      id: 'ui',
      tone: 'purple',
      summary: '공통 DOM/CSS 도킹 계약 · 전역 Grant 가시성 (158)',
      badge: 'dashboard-daemon-confirm.js',
      notes: [
        '단일 소유권: 최상위 셸(dashboard.tmpl:79,91,172)만 /rail/events 브리지 tab_id(dashboard-stream.js:514-528)와 단일 배너를 보유하므로 iframe·메신저 간 이중 프롬프트가 발생하지 않습니다.',
        '전역 가시성 (158): 필·스트립의 개수 {N}과 최장 카운트다운은 모든 세션의 활성 grant를 합산 표시하며, 팝오버에 caller_label(세션 제목)과 개별 × 회수 버튼을 함께 노출합니다.',
        '시각적 여백 보호: 활성 grant가 있을 때 .dc-pane-host[data-has-grants="1"]에 padding-bottom: 18px를 주어 배너가 25px .dc-grant-pill과 겹치지 않습니다. 잔여 <= 60s면 data-expiring="1" 경고 톤으로 전환됩니다.'
      ],
      codeBlock:
        'Single 프리셋: [승인 (ttl_sec=0)] [5분 (300)] [15분 (900)] [거부] [×]\n' +
        'Bundle 프리셋: [N분 승인 (requested_ttl_sec)] [5분만 (shorter_ttl_sec)] [거부] [×]\n' +
        'Revoke API:    개별 × → { grant_id }  |  일괄 회수 → { all: true }',
      kv: [
        { k: '공통 컨트롤러', v: 'internal/wsdashboard/assets/dashboard-daemon-confirm.js', mono: true },
        { k: 'CSS 로드 순서', v: 'daemon-confirm.css → daemon-guide.css → ide-shell.css', mono: true },
        { k: 'i18n 동기화', v: '11개 로케일 js.dc.* 동시 반영', tone: 'blue' }
      ]
    },
    safety: {
      id: 'safety',
      tone: 'red',
      summary: 'Go 회수 훅 경로 · Wire HTTP/SSE 보안 가드 상세',
      badge: '4 hooks · fail-closed',
      notes: [
        'POST /api/daemon/bridge-reply & /api/daemon/grants/revoke: 모두 outer accessGuard + TrustedWrite(localViewer && sameOrigin && !crossSiteFetch) 뒤에서만 수락합니다.',
        'GET /api/daemon/grants: accessGuard + localViewer + Cache-Control: no-store 헤더를 강제하며, isDaemonCurlForbiddenPath가 에이전트의 self-curl 접근을 영구 차단합니다.',
        '프로세스 종료 회수 (161): companion 전용 OnCompanionClose 외에 모든 세션의 프로세스 종료·컴팩션 재시작 경로에 회수 훅을 걸어, 재개(resume)된 대화는 항상 빈 grant 상태로 시작합니다.'
      ],
      codeBlock:
        '1. UI 회수     : POST /api/daemon/grants/revoke (wsdashboard/daemon_http.go:84)\n' +
        '2. 권한 OFF    : setDashboardControlAccess(false) (wsagent/runner_events.go:701-718)\n' +
        '3. 종료/크래시 : conv.finishClose (runner_finish_close.go:7-34) + process exit (runner_events_process.go:90-94)\n' +
        '4. 명시적 Deny : handleDaemonBridgeReply → 해당 scope / bundle grant 즉시 삭제',
      kv: [
        { k: '번들 TTL 검증 (156)', v: 'requested_ttl_sec | shorter_ttl_sec 외 400 invalid_ttl', tone: 'red', mono: true },
        { k: '에러 코드 재사용 (160)', v: 'invalid_request · forbidden_path · denied · timeout · no_active_tab', mono: true },
        { k: '단계적 랜딩 (163)', v: 'Phase 1 선반영 시 번들 요청은 fail-closed 유지', tone: 'amber' }
      ]
    }
  };

  /** Embedded <v:mermaid> flow for Beat 01 */
  const MERMAID_FLOW = {
    title: 'MCP 제어 호출 → GrantStore 조회 → 즉시 통과 vs SSE 승인 배너',
    scenes: [
      { id: 'all', label: '전체 흐름', focus: ['m1', 'm2', 'f1', 'f2', 'b1', 'b2'] },
      { id: 'fast', label: 'Fast-Pass 즉시 통과', focus: ['m1', 'm2', 'f1', 'f2'] },
      { id: 'banner', label: 'SSE 배너 승인', focus: ['m1', 'm2', 'b1', 'b2'] }
    ],
    shared: [
      {
        id: 'm1',
        title: 'MCP 제어 도구 호출',
        badge: 's.conversation',
        summary: 'daemon.curl / ui / request_permission',
        tone: 'blue',
        detail: '호출 시 서버 바인딩 s.conversation으로 callerSessionID를 고정하고 scopeKey를 정규화합니다.'
      },
      {
        id: 'm2',
        title: 'Live Tab & GrantStore 조회',
        badge: '0 file I/O',
        summary: '활성 탭 확인 후 (session, scope) 검사',
        tone: 'purple',
        detail: '로컬 대시보드 탭이 없으면 no_active_tab으로 fail-closed합니다. 탭이 있을 때만 인메모리 TTL을 조회합니다.'
      }
    ],
    branches: [
      {
        id: 'fast',
        label: 'Fast-Pass 경로 (유효 TTL 존재)',
        labelClass: 'is-quantum',
        tone: 'green',
        nodes: [
          {
            id: 'f1',
            title: '유효 TTL 매칭',
            badge: 'expires_at > now',
            summary: '정확한 scopeKey 일치 + 만료 전',
            tone: 'green',
            detail: '단건 호출은 유효 grant만 있으면 통과, 선제 번들은 모든 스코프가 requestedTTL 이상일 때 통과합니다.'
          },
          {
            id: 'f2',
            title: '배너·Pause 없이 즉시 실행',
            badge: 'fast_pass: true',
            summary: '사용자 중단 0회 · 기존 필 유지',
            tone: 'green',
            detail: '확인 배너를 띄우지 않고 companionPhone 일시정지도 생략한 채 즉시 명령을 수행합니다.'
          }
        ]
      },
      {
        id: 'banner',
        label: 'SSE 배너 승인 경로 (TTL 미매칭)',
        labelClass: 'is-classical',
        tone: 'amber',
        nodes: [
          {
            id: 'b1',
            title: 'SSE 확인 배너 푸시',
            badge: 'single | bundle',
            summary: '1x / 5분 / 15분 또는 번들 프리셋 표시',
            tone: 'amber',
            detail: '단일 셸 배너로 푸시하고, companion-work 호출이면 companionPhone 승인 대기를 시작합니다.'
          },
          {
            id: 'b2',
            title: '사용자 승인 → TTL 등록',
            badge: 'daemon-grant-state',
            summary: '스토어 저장 + 대기열 자동 통과 + 필 갱신',
            tone: 'blue',
            detail: '클릭한 ttl_sec 검증 후 스토어에 저장하고, 동일 세션의 커버된 대기 요청을 즉시 자동 승인합니다.'
          }
        ]
      }
    ]
  };

  /** Embedded <v:compare> 3-surface UI matrix for Beat 02 */
  const SURFACE_COMPARE = [
    {
      title: '일반 세션 팬',
      badge: '520px · pane',
      tone: 'blue',
      rows: [
        { k: '배너 도킹', v: '.dc-pane-host (max-width 560px)' },
        { k: '프리셋 배치', v: '1줄 가로 바 (승인 · 5분 · 15분 | 거부 · ×)' },
        { k: '활성 TTL 표시', v: '.composer > .cbadges 내 25px .dc-grant-pill' },
        { k: '스코프 팝오버', v: '상향 316px 우측 정렬 (18px 하단 여백 보호)' }
      ]
    },
    {
      title: '컴패니언 메신저',
      badge: '360px · messenger',
      tone: 'purple',
      rows: [
        { k: '배너 도킹', v: '#companion-messenger 내부 인라인 도킹' },
        { k: '프리셋 배치', v: '2줄 스택 (1행: 승인·5분·15분 / 2행: 안내·거부·×)' },
        { k: '활성 TTL 표시', v: '.ws-cm-composer 위 32px 풀폭 .dc-grant-strip' },
        { k: '스코프 팝오버', v: '상향 풀폭 (left/right 8px, 자동 폭)' }
      ]
    },
    {
      title: '셸 폴백',
      badge: 'Shell Fallback',
      tone: 'amber',
      rows: [
        { k: '배너 도킹', v: '세션 프레임·메신저 부재 시 최상위 셸 오버레이' },
        { k: '프리셋 배치', v: '폭에 따라 1줄 또는 2줄 자동 전환' },
        { k: '활성 TTL 표시', v: '폴백 배너 옆 셸 레벨 필(pill) 형태로 도킹' },
        { k: '스코프 팝오버', v: '상향 팝오버 (전역 모든 세션 grant 표시)' }
      ]
    }
  ];

  /** Embedded <v:steps> 4 Revocation Hooks for Beat 03 */
  const REVOKE_HOOKS = [
    {
      num: '01',
      title: 'UI 1-Click 즉시 회수',
      badge: 'POST /api/daemon/grants/revoke',
      tone: 'blue',
      desc: '필·스트립의 Revoke 또는 팝오버의 Revoke all({ all: true }), 개별 ×({ grant_id })로 즉시 무효화합니다.'
    },
    {
      num: '02',
      title: '제어 권한 OFF 전환',
      badge: 'setDashboardControlAccess(false)',
      tone: 'amber',
      desc: '세션의 대시보드 제어 권한을 끄는 순간 해당 ReplyID의 모든 활성 grant를 즉시 제거합니다.'
    },
    {
      num: '03',
      title: '세션 종료 · 크래시 · 컴팩션 재시작',
      badge: 'finishClose + process exit',
      tone: 'purple',
      desc: '정상 종료뿐 아니라 모든 프로세스 종료·재개 경계에서 grant를 비워, 새 프로세스는 항상 무권한으로 시작합니다.'
    },
    {
      num: '04',
      title: '명시적 거부 (Deny)',
      badge: 'decision: "deny"',
      tone: 'red',
      desc: '단건 또는 번들 요청을 거부하면 동일 세션의 해당 스코프 기존 TTL까지 함께 무효화합니다.'
    }
  ];

  /** Full 3-Beat Technical Article */
  const ARTICLE = {
    eyebrow: 'WERKSCHAFT ARCHITECTURE · TIMED CONTROL GRANTS',
    title: '공통 제어 승인 인터페이스 — 시간제 자동 승인(Timed Grant) 아키텍처',
    subtitle: '티켓 261202-feat-daemon-control-timed-approval 기준. 사후 배너와 선제 권한 요청을 단일 인메모리 스토어와 공통 UI로 통합하면서도 Fail-Closed 안전 경계를 유지합니다.',
    beats: [
      {
        id: 'beat-1',
        num: '01',
        title: '단일 진실 원천 — 순수 인메모리 TTL 스토어',
        blocks: [
          {
            lead: '사후 배너(RequestDaemonConfirmation)와 선제 요청(daemon.request_permission)은 하나의 TTL 스토어만 봅니다:',
            bullets: [
              '모든 자동 승인 권한은 와일드카드 없는 (callerSessionID, scopeKey) 쌍으로만 저장됩니다 {{term:scopeKey}}',
              '호출 세션 ID는 위조할 수 없는 서버 바인딩 값만 신뢰하며, 비어 있으면 1회 승인으로 폴백합니다 {{term:conversation}}',
              '디스크 기록 없는 순수 인메모리 맵(파일 터치 0회)으로 동작하며 구버전과 {{em:ok|T0 패치 호환}}을 유지합니다 {{term:t0}}'
            ]
          }
        ],
        deepId: 'store',
        embedAfter: 'mermaid'
      },
      {
        id: 'beat-2',
        num: '02',
        title: '단일 UI 컴포넌트 — 일반 세션 팬(520px) · 컴패니언 메신저(360px) 공통 적용',
        blocks: [
          {
            lead: 'dashboard-daemon-confirm.js 하나가 데스크톱 팬과 좁은 메신저를 중복 팝업 없이 모두 커버합니다:',
            bullets: [
              '최상위 셸이 단일 배너와 브리지 tab_id를 소유하고, 화면에 따라 동적으로 도킹합니다 {{term:dcPlace}}',
              '520px 팬은 1줄 프리셋·.dc-grant-pill을, 360px 메신저는 {{em:accent|2줄 프리셋·.dc-grant-strip}}과 상향 팝오버를 씁니다',
              '모든 승인·회수 버튼은 {{em:warn|event.isTrusted === true}}와 DOM 제외로 자가 승인을 차단합니다 {{term:isTrusted}}'
            ]
          }
        ],
        deepId: 'ui',
        embedAfter: 'compare'
      },
      {
        id: 'beat-3',
        num: '03',
        title: 'Fail-Closed 안전 경계 — 4대 즉시 회수 훅 & 차단 경로',
        blocks: [
          {
            lead: '편의성을 위한 시간제 승인이라도 권한 누수·우회 경로는 서버 측에서 원천 차단합니다:',
            bullets: [
              '회수 API·권한 OFF·세션/프로세스 종료·명시적 거부 시 활성 grant가 {{em:danger|즉시 전량 회수}}됩니다',
              '/api/config·/api/daemon/grants*는 영구 차단되고, 잘못된 ttl_sec는 400으로 거절됩니다 {{term:forbiddenPath}}',
              'mcp: 스코프는 {{em:accent|companion-work 세션 전용}}으로 제한해 일반 리드의 빈 권한 부여를 막습니다 {{term:mcpGuard}}'
            ]
          }
        ],
        deepId: 'safety',
        embedAfter: 'steps'
      }
    ],
    callout: {
      tone: 'green',
      title: '아키텍처 핵심 (<v:callout>)',
      text: '단일 인메모리 스토어(0 I/O) + 단일 셸 UI 컴포넌트(520px/360px/폴백 공용) + 4대 즉시 회수 훅으로, 반복 클릭 피로는 없애고 Fail-Closed 보안 경계는 그대로 지킵니다.'
    }
  };

  /** Faithful plain-markdown wall-of-text comparison of the exact same architecture */
  const PLAIN_MD_HTML = [
    '<h1>공통 제어 승인 인터페이스 — 시간제 자동 승인(Timed Grant) 아키텍처</h1>',
    '<p>기존의 대시보드 제어 작업(<code>ws/daemon.curl</code>의 비-GET/HEAD 요청, <code>ws/daemon.ui</code>의 <code>click_ref</code>/<code>fill_ref</code>, <code>companion-work</code>의 <code>companionWorkApprovalGate</code>)은 호출마다 1회성 확인 배너를 요구해 다단계 워크플로우에서 사용자 피로가 컸습니다. 이를 해결하기 위해 <code>wsdashboard.Daemon</code>이 소유하는 단일 순수 인메모리 TTL 스토어를 도입하며, 키는 반드시 서버 바인딩된 위조 불가 <code>s.conversation</code> 기반 <code>callerSessionID</code>와 와일드카드가 금지된 정규화 <code>scopeKey</code>(<code>daemon.curl:&lt;METHOD&gt;:&lt;normalized_path&gt;</code>, <code>daemon.ui:click_ref|fill_ref</code>, <code>mcp:&lt;tool_name&gt;</code>) 쌍으로 제한합니다. 디스크나 SQLite에 쓰지 않으므로 AhnLab V3 파일 터치 예산(0 I/O)을 지키며, <code>RequestDaemonConfirmation</code>(활성 로컬 탭 확인 후 스토어 조회)과 신규 선제 일괄 요청 도구 <code>daemon.request_permission</code>(1..30분, 모든 스코프가 이미 충족되면 배너 없이 fast-pass)이 같은 스토어를 공유합니다. 신규 도구·<code>ttl_sec</code>·<code>GET /api/daemon/grants</code>·<code>POST /api/daemon/grants/revoke</code>·<code>daemon-grant-state</code> SSE 이벤트는 모두 additive이므로 T0 패치 호환을 유지합니다.</p>',
    '<h2>단일 UI 컴포넌트와 반응형 도킹</h2>',
    '<p>최상위 대시보드 셸(<code>data-shell="1"</code>, <code>dashboard.tmpl:79,91,172</code>)만이 단일 <code>section[data-daemon-confirm]</code>과 <code>/rail/events</code> 브리지 <code>tab_id</code>를 소유하며, <code>dashboard-daemon-confirm.js</code>의 <code>dcPlace()</code>가 이를 일반 세션 팬(<code>520px</code>, <code>.dc-pane-host</code>, 1줄 프리셋 <code>승인/5분/15분/거부/×</code>, <code>.composer &gt; .cbadges</code> 내 25px <code>.dc-grant-pill</code> + 18px 하단 여백 보호), 컴패니언 메신저(<code>360px</code>, <code>#companion-messenger</code>, 2줄 프리셋, <code>.ws-cm-composer</code> 위 32px <code>.dc-grant-strip</code>), 또는 셸 폴백으로 동적 도킹합니다. 모든 표면은 전체 세션의 활성 grant를 합산해 <code>MM:SS</code> 카운트다운(60초 이하 경고 톤)과 상향 스코프 팝오버를 표시하며, 모든 제어 DOM에는 <code>data-ws-dom-exclude="1"</code>을 부착하고 클릭 핸들러는 <code>event.isTrusted === true</code>를 강제합니다.</p>',
    '<h2>Fail-Closed 안전 경계 및 4대 즉시 회수 훅</h2>',
    '<p>시간제 권한은 다음 4개 지점에서 즉시 회수됩니다: (1) <code>POST /api/daemon/grants/revoke</code> (<code>accessGuard</code> + <code>TrustedWrite</code> + <code>!crossSiteFetch</code>), (2) <code>setDashboardControlAccess(false)</code>(<code>runner_events.go:701-718</code>), (3) <code>conv.finishClose</code>(<code>runner_finish_close.go:7-34</code>) 및 컴팩션 재시작을 포함한 모든 프로세스 종료 훅(<code>runner_events_process.go:90-94</code>), (4) 명시적 <code>deny</code> 응답. 또한 <code>isDaemonCurlForbiddenPath</code>(<code>daemon_curl.go:78-125</code>)는 <code>/api/config</code>와 <code>/api/daemon/grants*</code>를 영구 차단하며, <code>handleDaemonBridgeReply</code>는 번들 모드에서 <code>ttl_sec</code>가 누락되거나 프리셋 외 값이면 <code>400 invalid_ttl</code>로 거절하고, <code>mcp:</code> 스코프는 <code>companion-work</code> 호출자 외에는 <code>invalid_request</code>로 차단합니다.</p>',
    '<pre><code>MCP tool -> Check live tab -> GrantStore(s.conversation, scopeKey)\n  |-- hit (valid TTL)  -> fast-pass (no banner, no pause)\n  +-- miss             -> SSE daemon-confirm-request -> Approve(0|300|900|bundle) -> Store + daemon-grant-state</code></pre>',
    '<blockquote><p>참고: 기존 평문 마크다운 방식에서는 개념·파일 경로·JSON 계약·예외 규칙이 한 문단에 뒤섞여 있어 핵심 설계 의도를 1초 만에 스캔하기 어렵습니다.</p></blockquote>'
  ].join('\n');

  /** Model-friendly <ws:view> DSL snippet for this real engineering article */
  const DSL_SNIPPETS = {
    article: `<ws:view>
  <v:article title="공통 제어 승인 인터페이스 — 시간제 자동 승인 아키텍처" depth-lock="true">
    ### 01. 단일 진실 원천 — 순수 인메모리 TTL 스토어
    사후 배너와 선제 요청은 하나의 TTL 스토어만 봅니다:
    - 모든 자동 승인 권한은 (callerSessionID, scopeKey) 쌍으로만 저장됩니다 <v:term label="scopeKey" tag="exact · no wildcard" tone="blue">...</v:term>
    - 호출 세션 ID는 서버 바인딩 값만 신뢰합니다 <v:term label="s.conversation" tag="server-bound ID" tone="purple">...</v:term>
    - 순수 인메모리 맵(0 I/O)으로 동작하며 <v:em tone="ok">T0 패치 호환</v:em>을 유지합니다 <v:term label="T0" tag="patch-safe" tone="green">...</v:term>

    <v:deep summary="스토어 계약 · Fast-Pass 판정 · daemon.request_permission 스키마" badge="0 file I/O · T0" tone="blue">
      <!-- Live Tab 우선 검증(159), 지연 정리(162), JSON 입출력 스키마, <v:kv> -->
    </v:deep>

    <v:mermaid title="MCP 제어 호출 → GrantStore 조회 → 즉시 통과 vs SSE 승인 배너">
      flowchart LR
        M1[MCP 호출] --> M2[Live Tab & GrantStore]
        M2 --> F1[유효 TTL 매칭] --> F2[즉시 실행]
        M2 --> B1[SSE 배너 푸시] --> B2[승인 → TTL 등록]
    </v:mermaid>

    ### 02. 단일 UI 컴포넌트 — 520px 팬 · 360px 메신저 공통 적용
    <v:compare cols="3">
      <v:card title="일반 세션 팬" badge="520px · pane" tone="blue">...</v:card>
      <v:card title="컴패니언 메신저" badge="360px · messenger" tone="purple">...</v:card>
      <v:card title="셸 폴백" badge="Shell Fallback" tone="amber">...</v:card>
    </v:compare>

    ### 03. Fail-Closed 안전 경계 — 4대 즉시 회수 훅 & 차단 경로
    <v:steps>
      <v:step n="01" title="UI 1-Click 즉시 회수" badge="POST /api/daemon/grants/revoke" />
      <v:step n="02" title="제어 권한 OFF 전환" badge="setDashboardControlAccess(false)" />
      <v:step n="03" title="세션 종료·크래시·컴팩션" badge="finishClose + process exit" />
      <v:step n="04" title="명시적 거부 (Deny)" badge="decision: deny" />
    </v:steps>
  </v:article>
</ws:view>`,

    plain: `<!-- 기존 평문 마크다운: 계층·호버 용어·심화 접기·도식 없이 한 덩어리로 출력 -->
# 공통 제어 승인 인터페이스 — 시간제 자동 승인(Timed Grant) 아키텍처
기존의 대시보드 제어 작업(\`ws/daemon.curl\`, \`ws/daemon.ui\`, \`companionWorkApprovalGate\`)은 ...
(Go 파일 경로, JSON 계약, 4대 회수 훅, UI CSS 규칙이 모두 1차 읽기 트랙에 혼재)`
  };

  function ok(data) {
    return { ok: true, data: data, meta: META };
  }

  global.WsTechSampleApi = {
    getArticle: function () { return ok(ARTICLE); },
    getTerms: function () { return ok(TERMS); },
    getDeeps: function () { return ok(DEEPS); },
    getMermaidFlow: function () { return ok(MERMAID_FLOW); },
    getSurfaceCompare: function () { return ok(SURFACE_COMPARE); },
    getRevokeHooks: function () { return ok(REVOKE_HOOKS); },
    getPlainMarkdownHtml: function () { return ok({ html: PLAIN_MD_HTML }); },
    getDslSnippet: function (viewMode) {
      return ok({ viewMode: viewMode, source: DSL_SNIPPETS[viewMode] || DSL_SNIPPETS.article });
    }
  };
})(window);
