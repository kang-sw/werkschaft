(() => {
  'use strict';

  /* ========================================================================
     Capability Model (Lv.1 ~ Lv.4)
     ======================================================================== */
  const CAP_LEVELS = {
    1: {
      name: 'Lv.1 기본 채팅',
      short: 'Lv.1',
      caps: ['chat', 'channels', 'dm', 'send']
    },
    2: {
      name: 'Lv.2 표준 메신저',
      short: 'Lv.2',
      caps: [
        'chat', 'channels', 'dm', 'send',
        'user_directory', 'open_dm', 'member_roster',
        'threads', 'quoted_replies', 'reactions', 'edit', 'delete',
        'attachments_in', 'attachments_out', 'rich_ext_tags',
        'presence', 'typing'
      ]
    },
    3: {
      name: 'Lv.3 풀 기능 + 조직도·초안승인',
      short: 'Lv.3',
      caps: [
        'chat', 'channels', 'dm', 'send',
        'user_directory', 'open_dm', 'member_roster',
        'threads', 'quoted_replies', 'reactions', 'edit', 'delete',
        'attachments_in', 'attachments_out', 'rich_ext_tags',
        'presence', 'typing',
        'org_tree', 'search_remote', 'pin', 'read_receipts',
        'agent_read_opt_in', 'agent_draft_approval'
      ]
    },
    4: {
      name: 'Lv.4 채팅 + 메일 통합',
      short: 'Lv.4',
      caps: [
        'chat', 'channels', 'dm', 'send',
        'user_directory', 'open_dm', 'member_roster',
        'threads', 'quoted_replies', 'reactions', 'edit', 'delete',
        'attachments_in', 'attachments_out', 'rich_ext_tags',
        'presence', 'typing',
        'org_tree', 'search_remote', 'pin', 'read_receipts',
        'agent_read_opt_in', 'agent_draft_approval',
        'mail', 'mail_folder', 'mail_meta'
      ]
    }
  };

  const ALL_CAPS = CAP_LEVELS[4].caps;

  const CAP_REASONS = {
    user_directory: '현재 어댑터가 <code>user_directory</code> 기능을 제공하지 않아 주소록을 열 수 없습니다.',
    open_dm: '현재 어댑터가 <code>open_dm</code> 기능을 지원하지 않아 새 DM 세션을 생성할 수 없습니다.',
    member_roster: '현재 어댑터가 <code>member_roster</code> 기능을 지원하지 않아 참여자 수를 조회할 수 없습니다.',
    threads: '현재 어댑터가 <code>threads</code> 기능을 지원하지 않아 스레드 답글을 사용할 수 없습니다.',
    quoted_replies: '현재 어댑터가 <code>quoted_replies</code> 기능을 지원하지 않아 인용 답글을 사용할 수 없습니다.',
    reactions: '현재 어댑터가 <code>reactions</code> 기능을 지원하지 않아 이모지 반응을 남길 수 없습니다.',
    edit: '현재 어댑터가 <code>edit</code> 기능을 지원하지 않아 보낸 메시지를 수정할 수 없습니다.',
    delete: '현재 어댑터가 <code>delete</code> 기능을 지원하지 않아 메시지를 삭제할 수 없습니다.',
    attachments_out: '현재 어댑터가 <code>attachments_out</code> 기능을 지원하지 않아 파일을 첨부할 수 없습니다.',
    rich_ext_tags: '현재 어댑터가 <code>rich_ext_tags</code>를 지원하지 않아 평문 폴백으로 표시됩니다.',
    presence: '현재 어댑터가 <code>presence</code> 상태 동기화를 제공하지 않습니다.',
    typing: '현재 어댑터가 <code>typing</code> 입력 중 표시를 제공하지 않습니다.',
    org_tree: '현재 어댑터가 <code>org_tree</code> 기능을 제공하지 않아 조직도를 표시할 수 없습니다.',
    search_remote: '현재 어댑터가 <code>search_remote</code>를 지원하지 않아 로컬 SQLite FTS5 검색만 동작합니다.',
    pin: '현재 어댑터가 <code>pin</code> 기능을 지원하지 않아 메시지를 고정할 수 없습니다.',
    read_receipts: '현재 어댑터가 <code>read_receipts</code>를 지원하지 않습니다.',
    agent_read_opt_in: '현재 어댑터가 <code>agent_read_opt_in</code> 정책 제어를 지원하지 않습니다.',
    agent_draft_approval: 'Lv.3 이상 어댑터에서 <code>ws/ext.chat.propose_message</code> 초안 승인 트레이가 활성화됩니다.',
    mail: '현재 어댑터가 <code>mail</code> 도메인(<code>mail_folder</code>, <code>mail_meta</code>)을 제공하지 않습니다.'
  };

  /* ========================================================================
     Inline SVG Icons (100% self-contained, zero external URLs)
     ======================================================================== */
  const ICONS = {
    chat: '<svg class="i" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round" d="M2.5 3.5h11a1 1 0 0 1 1 1v6.2a1 1 0 0 1-1 1H6.2l-3.2 2.3v-2.3h-.5a1 1 0 0 1-1-1V4.5a1 1 0 0 1 1-1Z"/></svg>',
    mail: '<svg class="i" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round" d="M2.2 4h11.6a.8.8 0 0 1 .8.8v6.4a.8.8 0 0 1-.8.8H2.2a.8.8 0 0 1-.8-.8V4.8a.8.8 0 0 1 .8-.8Zm.3.6L8 8.7l5.5-4.1"/></svg>',
    tracker: '<svg class="i" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" d="M4.5 3.2h7a1 1 0 0 1 1 1v8.2a1 1 0 0 1-1 1h-7a1 1 0 0 1-1-1V4.2a1 1 0 0 1 1-1Zm1.5 3h4m-4 2.5h4m-4 2.5h2.5"/></svg>',
    plus: '<svg class="i" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" d="M8 3.2v9.6M3.2 8h9.6"/></svg>',
    chevUp: '<svg class="i hl-fold" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" d="M4 10l4-4 4 4"/></svg>',
    chevDown: '<svg class="i" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" d="M4 6l4 4 4-4"/></svg>',
    chevRight: '<svg class="i" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" d="M6 4l4 4-4 4"/></svg>',
    dots: '<svg class="i" viewBox="0 0 16 16"><circle cx="3.5" cy="8" r="1.2" fill="currentColor"/><circle cx="8" cy="8" r="1.2" fill="currentColor"/><circle cx="12.5" cy="8" r="1.2" fill="currentColor"/></svg>',
    close: '<svg class="i" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" d="M4.2 4.2l7.6 7.6m0-7.6-7.6 7.6"/></svg>',
    users: '<svg class="i" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" d="M6 7.6a2.3 2.3 0 1 0 0-4.6 2.3 2.3 0 0 0 0 4.6Zm-4 5.2c.3-2 1.8-3.1 4-3.1s3.7 1.1 4 3.1m.6-5.6a1.9 1.9 0 1 0 0-3.6m.8 9.2c1.6-.2 2.7-1.1 3-2.6"/></svg>',
    org: '<svg class="i" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round" d="M6 2.5h4v2.8H6V2.5Zm-4 8.2h3.6v2.8H2v-2.8Zm8.4 0H14v2.8h-3.6v-2.8ZM8 5.3V8m0 0H3.8v2.7M8 8h4.2v2.7"/></svg>',
    search: '<svg class="i" viewBox="0 0 16 16"><circle cx="7.2" cy="7.2" r="4.3" fill="none" stroke="currentColor" stroke-width="1.5"/><path fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" d="M10.5 10.5l3 3"/></svg>',
    eye: '<svg class="i" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round" d="M1.6 8s2.4-4 6.4-4 6.4 4 6.4 4-2.4 4-6.4 4-6.4-4-6.4-4Z"/><circle cx="8" cy="8" r="1.7" fill="none" stroke="currentColor" stroke-width="1.4"/></svg>',
    eyeOff: '<svg class="i" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" d="M2.4 2.4l11.2 11.2M6.7 4.2A6.5 6.5 0 0 1 8 4c4 0 6.4 4 6.4 4a11 11 0 0 1-2.2 2.5M4.2 5.4A10.7 10.7 0 0 0 1.6 8s2.4 4 6.4 4c1 0 1.9-.2 2.7-.6"/></svg>',
    pin: '<svg class="i" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" d="M5.5 2.8h5l-.8 3.8 2 1.8v1.2H4.3V8.4l2-1.8-.8-3.8ZM8 9.6v4"/></svg>',
    thread: '<svg class="i" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" d="M3 4.2h10M3 8h7.5M3 11.8h5.5m3.3-1.4 2 1.8-2 1.8"/></svg>',
    quote: '<svg class="i" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" d="M6.2 4.5H3.3v3.2h2.2c0 1.5-.7 2.4-2 2.8m8.2-6H8.8v3.2H11c0 1.5-.7 2.4-2 2.8"/></svg>',
    smile: '<svg class="i" viewBox="0 0 16 16"><circle cx="8" cy="8" r="5.6" fill="none" stroke="currentColor" stroke-width="1.4"/><circle cx="6.1" cy="6.8" r=".7" fill="currentColor"/><circle cx="9.9" cy="6.8" r=".7" fill="currentColor"/><path fill="none" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" d="M5.7 9.6c.6.9 1.4 1.3 2.3 1.3s1.7-.4 2.3-1.3"/></svg>',
    edit: '<svg class="i" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" d="M10.8 2.8l2.4 2.4-7.2 7.2-3 .6.6-3 7.2-7.2Z"/></svg>',
    trash: '<svg class="i" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" d="M3 4.5h10M6 4.5V3h4v1.5m-5.5 0 .7 8.5h5.6l.7-8.5"/></svg>',
    clip: '<svg class="i" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" d="M10.8 5.2 6.3 9.7a1.5 1.5 0 0 0 2.1 2.1l5-5a3 3 0 0 0-4.2-4.2l-5.4 5.4a4.2 4.2 0 0 0 6 6l4.4-4.4"/></svg>',
    send: '<svg class="i" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round" d="M2.2 7.6l11.4-4.8-3.4 10.6-2.4-4-5.6-1.8Z"/></svg>',
    spark: '<svg class="i" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round" d="M8 2l1.4 4.1L13.5 7.5l-4.1 1.4L8 13l-1.4-4.1L2.5 7.5l4.1-1.4L8 2Z"/></svg>',
    star: '<svg class="i" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.4" stroke-linejoin="round" d="M8 2.3l1.7 3.5 3.9.5-2.8 2.7.7 3.9L8 11l-3.5 1.9.7-3.9-2.8-2.7 3.9-.5L8 2.3Z"/></svg>',
    starFill: '<svg class="i" viewBox="0 0 16 16"><path fill="currentColor" d="M8 2.3l1.7 3.5 3.9.5-2.8 2.7.7 3.9L8 11l-3.5 1.9.7-3.9-2.8-2.7 3.9-.5L8 2.3Z"/></svg>',
    lock: '<svg class="i" viewBox="0 0 16 16"><rect x="3.5" y="7.2" width="9" height="6.2" rx="1.5" fill="none" stroke="currentColor" stroke-width="1.4"/><path fill="none" stroke="currentColor" stroke-width="1.4" d="M5.5 7.2V5.3a2.5 2.5 0 0 1 5 0v1.9"/></svg>',
    bolt: '<svg class="i" viewBox="0 0 16 16"><path fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round" d="M9 1.8L3.5 9h4.2l-.7 5.2L12.5 7H8.3L9 1.8Z"/></svg>',
    globe: '<svg class="i" viewBox="0 0 16 16"><circle cx="8" cy="8" r="5.6" fill="none" stroke="currentColor" stroke-width="1.4"/><path fill="none" stroke="currentColor" stroke-width="1.2" d="M2.6 8h10.8M8 2.4c1.6 1.6 2.4 3.5 2.4 5.6S9.6 12 8 13.6C6.4 12 5.6 10.1 5.6 8S6.4 4 8 2.4Z"/></svg>',
    at: '<svg class="i" viewBox="0 0 16 16"><circle cx="8" cy="8" r="2.3" fill="none" stroke="currentColor" stroke-width="1.4"/><path fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" d="M10.3 8v1.2a1.7 1.7 0 0 0 3.3.4A5.8 5.8 0 1 0 11 13"/></svg>'
  };

  const ACCENTS = {
    blue: { bg: 'color-mix(in srgb, #7aa2ff 16%, #1e2024)', fg: '#7aa2ff', label: '블루' },
    green: { bg: 'color-mix(in srgb, #6cc39a 16%, #1e2024)', fg: '#6cc39a', label: '민트' },
    amber: { bg: 'color-mix(in srgb, #e0a36c 16%, #1e2024)', fg: '#e0a36c', label: '앰버' },
    purple: { bg: 'color-mix(in srgb, #b89cff 16%, #1e2024)', fg: '#b89cff', label: '바이올렛' },
    teal: { bg: 'color-mix(in srgb, #67d3dc 16%, #1e2024)', fg: '#67d3dc', label: '시안' }
  };

  /* ========================================================================
     Generic Sample Dataset (strictly public/generic Korean & English)
     ======================================================================== */
  const PEOPLE = [
    { id: 'minsu', name: '민수', initials: '민수', av: 'av-blue', role: 'Backend Engineer', dept: '코어 플랫폼팀', org: '제품개발본부', email: 'minsu@example.dev', presence: 'online', status: 'v0.54.2 릴리즈 점검 중', lead: '하은 (팀장)', channels: ['#general', '#release-ops'] },
    { id: 'seoyeon', name: '서연', initials: '서연', av: 'av-purple', role: 'Product Designer', dept: '프로덕트 디자인팀', org: '제품개발본부', email: 'seoyeon@example.dev', presence: 'online', status: '다크 테마 토큰 검수 중', lead: '유진 (디자인 리드)', channels: ['#general', '#release-ops', '#design-review'] },
    { id: 'jihoon', name: '지훈', initials: '지훈', av: 'av-amber', role: 'QA Engineer', dept: '품질보증·릴리즈팀', org: '제품개발본부', email: 'jihoon@example.dev', presence: 'away', status: 'Windows ARM64 회귀 테스트', lead: '도윤 (QA 리드)', channels: ['#general', '#release-ops'] },
    { id: 'haeun', name: '하은', initials: '하은', av: 'av-green', role: 'Core Tech Lead', dept: '코어 플랫폼팀', org: '제품개발본부', email: 'haeun@example.dev', presence: 'online', status: '어댑터 프로토콜 리뷰', lead: '본부장', channels: ['#general', '#release-ops'] },
    { id: 'doyun', name: '도윤', initials: '도윤', av: 'av-teal', role: 'Release Ops Lead', dept: '품질보증·릴리즈팀', org: '제품개발본부', email: 'doyun@example.dev', presence: 'online', status: '배포 파이프라인 모니터링', lead: '본부장', channels: ['#release-ops'] },
    { id: 'yujin', name: '유진', initials: '유진', av: 'av-purple', role: 'Design Lead', dept: '프로덕트 디자인팀', org: '제품개발본부', email: 'yujin@example.dev', presence: 'offline', status: '오후 2시 복귀 예정', lead: '본부장', channels: ['#design-review'] }
  ];

  const ORG_TREE = [
    {
      id: 'org-root',
      name: '제품개발본부',
      open: true,
      teams: [
        { id: 'team-core', name: '코어 플랫폼팀', open: true, members: ['haeun', 'minsu'] },
        { id: 'team-design', name: '프로덕트 디자인팀', open: true, members: ['yujin', 'seoyeon'] },
        { id: 'team-qa', name: '품질보증·릴리즈팀', open: true, members: ['doyun', 'jihoon'] }
      ]
    }
  ];

  function createInitialChannels() {
    return [
      {
        id: 'ch-general',
        kind: 'channel',
        name: 'general',
        topic: '팀 전체 공지 및 주간 공유',
        members: 12,
        unread: 0,
        mentions: 0,
        agentReadOptIn: false,
        pinnedId: 'g1',
        messages: [
          {
            id: 'g1', authorId: 'haeun', author: '하은', role: 'Core Lead', av: 'av-green', time: '09:30', readCount: 11,
            text: '금주 수요일 오후 3시에 플러그인 드로어 통합 구조 짧은 데모 진행합니다. 관심 있는 분들은 편하게 참석해 주세요.',
            reactions: [{ emoji: '👏', count: 5, mine: true }]
          },
          {
            id: 'g2', authorId: 'seoyeon', author: '서연', role: 'Design', av: 'av-purple', time: '09:45', readCount: 9,
            text: '데모용 다크 테마 목업 링크는 #design-review 에 먼저 공유해 두었습니다!',
            reactions: [{ emoji: '👀', count: 3, mine: false }]
          }
        ]
      },
      {
        id: 'ch-release',
        kind: 'channel',
        name: 'release-ops',
        topic: 'v0.54 배포 점검 · 스모크 테스트 · 체크리스트',
        members: 6,
        unread: 2,
        mentions: 1,
        agentReadOptIn: false,
        pinnedId: 'r1',
        unreadBeforeId: 'r4',
        messages: [
          {
            id: 'r1', authorId: 'minsu', author: '민수', role: 'Backend', av: 'av-blue', time: '10:42', readCount: 5,
            text: 'v0.54.2 윈도우 빌드 아티팩트 업로드 완료했습니다. 스모크 테스트 끝나면 바로 태깅할게요.',
            reactions: [
              { emoji: '🚀', count: 3, mine: true },
              { emoji: '👍', count: 2, mine: false }
            ]
          },
          {
            id: 'r2', authorId: 'jihoon', author: '지훈', role: 'QA', av: 'av-amber', time: '10:48', readCount: 5,
            quote: {
              msgId: 'r1',
              author: '민수',
              time: '10:42',
              excerpt: 'v0.54.2 윈도우 빌드 아티팩트 업로드 완료했습니다. 스모크 테스트 끝나면 바로 태깅할게요.'
            },
            text: '윈도우 ARM64 패키지 체크섬까지 확인 완료했습니다. 설치 후 첫 기동 시간도 1.1초로 정상입니다.',
            reactions: [{ emoji: '✅', count: 2, mine: false }]
          },
          {
            id: 'r3', authorId: 'seoyeon', author: '서연', role: 'Design', av: 'av-purple', time: '11:05', readCount: 4,
            text: '드로어 상단 핸들 간격이랑 비활성 툴팁 톤 한 번만 같이 봐주실 수 있나요? 다크 테마에서 경계선 없이 톤 차로 구분되는지 확인이 필요합니다.',
            reactions: [{ emoji: '🎨', count: 2, mine: false }],
            thread: [
              { id: 't1', author: '민수', role: 'Backend', av: 'av-blue', time: '11:12', text: '상단 26px 플랫 필 규격 그대로라 기존 Tracker 핸들과 높이 딱 맞네요!' },
              { id: 't2', author: '지훈', role: 'QA', av: 'av-amber', time: '11:19', text: '960px 좁은 폭에서도 우측 스레드 패널 열었을 때 잘림 없이 자연스럽습니다.' },
              { id: 't3', author: '서연', role: 'Design', av: 'av-purple', time: '11:24', text: '확인 감사합니다! Lv.1~Lv.4 비활성 툴팁 문구만 한국어 톤으로 최종 다듬을게요.' }
            ]
          },
          {
            id: 'r4', authorId: 'bot', author: '릴리즈 봇', role: 'Adapter · wsext', av: 'av-teal', time: '11:28', readCount: 3,
            text: '릴리즈 파이프라인 #418 검증이 완료되었습니다.',
            wsext: {
              title: '릴리즈 파이프라인 #418 · 전체 통과',
              status: 'PASS · 42/42',
              branch: 'develop',
              commit: 'a9f3c21',
              duration: '2m 14s',
              imageRef: 'ext://img/smoke-report-418',
              imageLabel: '스모크 테스트 레이턴시 분포 (지연 로드됨)',
              plainFallback: '[릴리즈 파이프라인 #418 통과]\n- 브랜치: develop (a9f3c21)\n- 소요시간: 2m 14s | 테스트: 42/42 PASS\n- 첨부 이미지: <wsext:image ref="ext://img/smoke-report-418" alt="스모크 테스트 레이턴시 분포"/>'
            },
            showFallback: false,
            reactions: [{ emoji: '🎉', count: 2, mine: false }]
          },
          {
            id: 'r5', authorId: 'minsu', author: '민수', role: 'Backend', av: 'av-blue', time: '11:34', readCount: 2,
            mentionMe: true,
            text: '@나 릴리즈 노트 초안만 공유되면 12시 전에 develop 머지 진행할까요?',
            reactions: []
          }
        ]
      },
      {
        id: 'ch-design',
        kind: 'channel',
        name: 'design-review',
        topic: 'Borderless Material Tonal UI · 접근성 리뷰',
        members: 5,
        unread: 1,
        mentions: 0,
        agentReadOptIn: true,
        pinnedId: 'd1',
        messages: [
          {
            id: 'd1', authorId: 'seoyeon', author: '서연', role: 'Design', av: 'av-purple', time: '10:15', readCount: 4,
            text: '카드와 리스트 행에 1px 테두리 대신 #141518 → #1e2024 → #2b2d32 톤 사다리만 적용한 시안 공유합니다.',
            reactions: [{ emoji: '✨', count: 4, mine: true }]
          },
          {
            id: 'd2', authorId: 'yujin', author: '유진', role: 'Design Lead', av: 'av-purple', time: '10:29', readCount: 3,
            text: '입력창 리세스 웰(#16181c) 대비가 깔끔하네요. 이 채널은 AI 읽기 허용(opt-in) 켜두었으니 리드 에이전트가 바로 맥락 참고할 수 있습니다.',
            reactions: []
          }
        ]
      },
      {
        id: 'dm-minsu',
        kind: 'dm',
        personId: 'minsu',
        name: '민수',
        role: 'Backend',
        topic: 'Backend · 코어 플랫폼팀',
        unread: 0,
        mentions: 0,
        agentReadOptIn: false,
        messages: [
          {
            id: 'dm1', authorId: 'minsu', author: '민수', role: 'Backend', av: 'av-blue', time: '10:12', readCount: 2,
            text: '어댑터 manifest에서 capability 배열만 내려주면 프론트가 자동으로 숨김/비활성 전환되게 맞추면 깔끔할 것 같아요.',
            reactions: [{ emoji: '👍', count: 1, mine: true }]
          }
        ]
      },
      {
        id: 'dm-seoyeon',
        kind: 'dm',
        personId: 'seoyeon',
        name: '서연',
        role: 'Design',
        topic: 'Design · 프로덕트 디자인팀',
        unread: 1,
        mentions: 0,
        agentReadOptIn: false,
        messages: [
          {
            id: 'dm2', authorId: 'seoyeon', author: '서연', role: 'Design', av: 'av-purple', time: '11:20', readCount: 1,
            text: '상단 + 메뉴에서 채팅/Tracker/메일 항목이 한눈에 구분되는지 확인 부탁드려요!',
            reactions: []
          }
        ]
      },
      {
        id: 'dm-jihoon',
        kind: 'dm',
        personId: 'jihoon',
        name: '지훈',
        role: 'QA',
        topic: 'QA · 품질보증·릴리즈팀',
        unread: 0,
        mentions: 0,
        agentReadOptIn: false,
        messages: [
          {
            id: 'dm3', authorId: 'jihoon', author: '지훈', role: 'QA', av: 'av-amber', time: '09:50', readCount: 2,
            text: '로컬 FTS5 검색 인덱싱 속도 측정해 보니 1만 건 기준 14ms 나옵니다.',
            reactions: [{ emoji: '⚡', count: 1, mine: false }]
          }
        ]
      }
    ];
  }

  function createInitialMails() {
    return [
      {
        id: 'm1',
        folder: 'inbox',
        unread: true,
        starred: true,
        from: '도윤 <doyun@example.dev>',
        fromShort: '도윤 (Release Ops)',
        to: ['나 <me@example.dev>', '민수 <minsu@example.dev>'],
        cc: ['지훈 <jihoon@example.dev>', '하은 <haeun@example.dev>'],
        subject: '[배포 공지] v0.54.2 릴리즈 윈도우 및 최종 체크리스트',
        date: '11:18',
        attachment: 'v0.54.2-release-checklist.pdf (184 KB)',
        body: '안녕하세요,\n\n금일 오후 12시 30분 예정된 v0.54.2 패치 릴리즈 점검 사항을 공유드립니다.\n\n1. Windows x64 / ARM64 바이너리 서명 및 체크섬 검증 완료\n2. 로컬 SQLite FTS5 마이그레이션 호환성(T0) 확인 완료\n3. 릴리즈 노트 최종본 확인 후 develop → main 승격 진행\n\n특이사항 있으시면 본 메일로 회신하거나 #release-ops 채널에 남겨주세요.\n감사합니다.'
      },
      {
        id: 'm2',
        folder: 'inbox',
        unread: false,
        starred: false,
        from: '유진 <yujin@example.dev>',
        fromShort: '유진 (Design Lead)',
        to: ['나 <me@example.dev>'],
        cc: ['서연 <seoyeon@example.dev>'],
        subject: 'Re: 플러그형 드로어 다크 테마 검수 의견',
        date: '어제 17:40',
        attachment: '',
        body: '안녕하세요,\n\n공유해주신 드로어 시안 잘 확인했습니다.\n외곽 스테이지 웰에만 1px 림을 유지하고 내부 패널은 전부 보더리스 톤 사다리로 맞춘 방향이 기존 Variant D 셸과 이질감 없이 잘 어울립니다.\n\n비활성 플레이스홀더 툴팁에 누락된 capability 코드명을 함께 노출하는 아이디어도 개발자/운영자 입장에서 디버깅에 큰 도움이 될 것 같습니다.'
      },
      {
        id: 'm3',
        folder: 'sent',
        unread: false,
        starred: false,
        from: '나 <me@example.dev>',
        fromShort: '나',
        to: ['하은 <haeun@example.dev>'],
        cc: ['민수 <minsu@example.dev>'],
        subject: '채팅·메일 어댑터 Capability 명세 초안 공유',
        date: '어제 14:15',
        attachment: 'chat-mail-capabilities.json (6 KB)',
        body: '하은님,\n\nLv.1(기본 채팅) ~ Lv.4(채팅+메일 통합) 단계별 capability 매트릭스 초안 첨부드립니다.\n에이전트 읽기 정책은 채널별 opt-in(기본 OFF), 발송은 1-클릭 승인 초안(propose_message) 전용으로 분리했습니다.'
      }
    ];
  }

  /* ========================================================================
     Application State
     ======================================================================== */
  const state = {
    policy: 'hide', // 'hide' | 'disabled'
    openDrawerId: 'dr-team-chat',
    drawers: [
      {
        id: 'dr-tracker',
        kind: 'tracker',
        label: 'Tasks',
        icon: 'tracker',
        accent: 'green',
        badge: 4,
        repo: 'workspace-demo / issues',
        items: [
          { id: 'TK-142', title: '상단 드로어 + 메뉴 일반화 (Tracker · Chat · Mail)', status: '진행 중', tone: 'primary', assignee: '민수' },
          { id: 'TK-145', title: 'Capability 레벨별 숨김/비활성 플레이스홀더 정책 구현', status: '리뷰 대기', tone: 'warn', assignee: '서연' },
          { id: 'TK-148', title: '로컬 SQLite FTS5 통합 검색 인덱스 마이그레이션', status: '완료', tone: 'ok', assignee: '지훈' },
          { id: 'TK-151', title: '에이전트 초안 제안(propose_message) 1-클릭 승인 트레이', status: '진행 중', tone: 'primary', assignee: '하은' }
        ]
      },
      {
        id: 'dr-team-chat',
        kind: 'chat',
        label: '팀 메신저',
        adapter: '표준 웹소켓 메신저 v1.4',
        icon: 'chat',
        accent: 'blue',
        level: 3,
        connected: true,
        workspace: '팀 워크스페이스',
        activeTab: 'chat',
        activeChannelId: 'ch-release',
        openThreadMsgId: null,
        showPinned: false,
        quoteReply: null,
        attachments: [],
        composerDraft: '',
        editingLabel: false,
        remoteSearchOn: true,
        searchQuery: '',
        searchFilter: 'all',
        dirQuery: '',
        dirFilter: 'all',
        selectedOrgPersonId: 'minsu',
        mailFolder: 'inbox',
        selectedMailId: 'm1',
        mailComposeMode: false,
        mailComposeTo: '',
        mailComposeCc: '',
        mailComposeSubject: '',
        agentDraft: {
          status: 'pending', // 'pending' | 'approved' | 'loaded' | 'rejected'
          channelId: 'ch-release',
          tool: 'ws/ext.chat.propose_message',
          text: '체크섬 및 스모크 테스트 결과 확인했습니다. v0.54.2 릴리즈 노트는 문서 정리 후 11:50까지 공유드리겠습니다. 예정대로 develop 머지 진행해 주세요!'
        },
        channels: createInitialChannels(),
        mails: createInitialMails()
      },
      {
        id: 'dr-work-mail',
        kind: 'mail',
        label: '업무 메일',
        adapter: '사내 메일·채팅 브리지 v2.1',
        icon: 'mail',
        accent: 'amber',
        level: 4,
        connected: true,
        workspace: '업무 메일함',
        activeTab: 'mail',
        activeChannelId: 'ch-general',
        openThreadMsgId: null,
        showPinned: false,
        quoteReply: null,
        attachments: [],
        composerDraft: '',
        editingLabel: false,
        remoteSearchOn: true,
        searchQuery: '',
        searchFilter: 'mail',
        dirQuery: '',
        dirFilter: 'all',
        selectedOrgPersonId: 'doyun',
        mailFolder: 'inbox',
        selectedMailId: 'm1',
        mailComposeMode: false,
        mailComposeTo: '',
        mailComposeCc: '',
        mailComposeSubject: '',
        agentDraft: {
          status: 'pending',
          channelId: 'ch-general',
          tool: 'ws/ext.chat.propose_message',
          text: '오후 3시 데모 참석 가능합니다. 메일 어댑터 통합 화면도 함께 공유드리겠습니다.'
        },
        channels: createInitialChannels(),
        mails: createInitialMails()
      }
    ]
  };

  /* ========================================================================
     DOM Refs & Helpers
     ======================================================================== */
  const $ = (sel, root = document) => root.querySelector(sel);
  const elShell = $('#ws-shell');
  const elHandles = $('#tkhandles');
  const elDrawer = $('#tk-drawer');
  const elSheet = $('#tk-dr-sheet');
  const elAddPop = $('#add-popover');
  const elDrawerMenu = $('#drawer-menu-popover');
  const elModalBg = $('#modal-backdrop');
  const elModalBox = $('#modal-box');
  const elTooltip = $('#ws-tooltip');
  const elToastHost = $('#toast-host');
  const elBotDrawerCount = $('#bot-drawer-count');
  const elBotCapSummary = $('#bot-cap-summary');

  function esc(str) {
    return String(str ?? '')
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;');
  }

  function formatMsgText(text) {
    return esc(text).replace(/@(나|민수|서연|지훈|하은|도윤|유진)/g, '<span class="mention">@$1</span>');
  }

  function getActiveDrawer() {
    return state.drawers.find(d => d.id === state.openDrawerId) || null;
  }

  function getCaps(drawer) {
    if (!drawer || drawer.kind === 'tracker') return new Set();
    return new Set(CAP_LEVELS[drawer.level || 3].caps);
  }

  function hasCap(drawer, cap) {
    return getCaps(drawer).has(cap);
  }

  function getDrawerBadge(drawer) {
    if (drawer.kind === 'tracker') return drawer.badge;
    if (drawer.kind === 'mail') {
      return drawer.mails.filter(m => m.folder === 'inbox' && m.unread).length;
    }
    return drawer.channels.reduce((sum, c) => sum + (c.unread || 0), 0);
  }

  function nowTime() {
    const d = new Date();
    const hh = String(d.getHours()).padStart(2, '0');
    const mm = String(d.getMinutes()).padStart(2, '0');
    return `${hh}:${mm}`;
  }

  function showToast(msg) {
    const t = document.createElement('div');
    t.className = 'ws-toast';
    t.innerHTML = `<span class="ws-dot ok"></span><span>${esc(msg)}</span>`;
    elToastHost.appendChild(t);
    setTimeout(() => {
      t.style.opacity = '0';
      t.style.transition = 'opacity .18s';
      setTimeout(() => t.remove(), 200);
    }, 2600);
  }

  /* Tooltip Engine */
  function showTooltip(target, html) {
    if (!html) return;
    elTooltip.innerHTML = html;
    elTooltip.hidden = false;
    const r = target.getBoundingClientRect();
    const tw = elTooltip.offsetWidth;
    const th = elTooltip.offsetHeight;
    let left = r.left + r.width / 2 - tw / 2;
    let top = r.bottom + 7;
    if (left < 8) left = 8;
    if (left + tw > window.innerWidth - 8) left = window.innerWidth - tw - 8;
    if (top + th > window.innerHeight - 8) top = r.top - th - 7;
    elTooltip.style.left = `${Math.round(left)}px`;
    elTooltip.style.top = `${Math.round(top)}px`;
  }

  function hideTooltip() {
    elTooltip.hidden = true;
  }

  document.addEventListener('pointerover', e => {
    const target = e.target.closest('[data-tip]');
    if (target) showTooltip(target, target.getAttribute('data-tip'));
  });
  document.addEventListener('pointerout', e => {
    const target = e.target.closest('[data-tip]');
    if (target) hideTooltip();
  });
  document.addEventListener('focusin', e => {
    const target = e.target.closest('[data-tip]');
    if (target) showTooltip(target, target.getAttribute('data-tip'));
  });
  document.addEventListener('focusout', e => {
    if (e.target.closest('[data-tip]')) hideTooltip();
  });

  /* Close Popovers on Outside Click / Escape */
  function closePopovers() {
    elAddPop.hidden = true;
    elDrawerMenu.hidden = true;
    const addBtn = elHandles.querySelector('.tk-add');
    if (addBtn) addBtn.classList.remove('open');
  }

  document.addEventListener('click', e => {
    if (!e.target.closest('#add-popover') && !e.target.closest('.tk-add')) {
      elAddPop.hidden = true;
      const addBtn = elHandles.querySelector('.tk-add');
      if (addBtn) addBtn.classList.remove('open');
    }
    if (!e.target.closest('#drawer-menu-popover') && !e.target.closest('[data-action="drawer-menu"]')) {
      elDrawerMenu.hidden = true;
    }
  });

  document.addEventListener('keydown', e => {
    if (e.key === 'Escape') {
      closePopovers();
      if (!elModalBg.hidden) closeModal();
    }
  });

  /* ========================================================================
     Sync Mockup Controls Bar with Active Drawer
     ======================================================================== */
  function syncControlBar() {
    const active = getActiveDrawer();
    const curLevel = active && active.kind !== 'tracker' ? active.level : null;
    document.querySelectorAll('#level-presets .mk-seg-btn').forEach(btn => {
      btn.classList.toggle('active', Number(btn.dataset.level) === curLevel);
    });
    document.querySelectorAll('#policy-toggle .mk-seg-btn').forEach(btn => {
      btn.classList.toggle('active', btn.dataset.policy === state.policy);
    });
    elBotDrawerCount.textContent = `드로어 ${state.drawers.length}개 활성`;
    if (active && active.kind !== 'tracker') {
      const lvl = CAP_LEVELS[active.level];
      elBotCapSummary.textContent = `${lvl.short} · ${lvl.caps.length}개 기능 · 미지원=${state.policy === 'hide' ? '숨김' : '비활성+툴팁'}`;
    } else if (active && active.kind === 'tracker') {
      elBotCapSummary.textContent = `Tracker 저장소 · ${active.repo}`;
    } else {
      elBotCapSummary.textContent = '드로어 접힘';
    }
  }

  /* ========================================================================
     Render Top-Right Generalized Drawer Handle Strip (#tkhandles)
     ======================================================================== */
  function renderHandles() {
    const parts = state.drawers.map(d => {
      const isOpen = state.openDrawerId === d.id;
      const badge = getDrawerBadge(d);
      const iconSvg = ICONS[d.icon] || ICONS.chat;
      const accentColor = (ACCENTS[d.accent] || ACCENTS.blue).fg;
      const dotHtml = d.kind !== 'tracker'
        ? `<span class="hl-dot" style="background:${d.connected ? 'var(--wb-ok)' : 'var(--wb-warn)'}" title="${d.connected ? '연결됨' : '재연결 중'}"></span>`
        : '';
      const badgeHtml = badge > 0
        ? `<span class="tk-badge ${d.kind === 'tracker' ? 'muted' : ''}">${badge}</span>`
        : '';
      const foldHtml = isOpen ? ICONS.chevUp : '';
      return `
        <button type="button"
                class="tk-handle ${isOpen ? 'on' : ''}"
                data-handle-id="${esc(d.id)}"
                data-tip="${isOpen ? esc(d.label) + ' 드로어 접기' : esc(d.label) + ' 드로어 열기'}"
                aria-pressed="${isOpen}">
          ${dotHtml}
          <span class="hl-ic" style="color:${isOpen ? 'currentColor' : accentColor}">${iconSvg}</span>
          <span class="hl">${esc(d.label)}</span>
          ${badgeHtml}
          ${foldHtml}
        </button>`;
    });

    parts.push(`
      <button type="button"
              class="tk-handle tk-add"
              data-action="open-add-menu"
              data-tip="새 채팅·Tracker·메일 플러그인 드로어 추가"
              aria-label="드로어 플러그인 추가"
              aria-haspopup="menu">
        ${ICONS.plus}
      </button>
    `);

    elHandles.innerHTML = parts.join('');
  }

  /* ========================================================================
     Render Active Drawer Sheet
     ======================================================================== */
  function renderDrawer() {
    const active = getActiveDrawer();
    const isOpen = Boolean(active);
    elDrawer.classList.toggle('open', isOpen);
    elShell.classList.toggle('drawer-open', isOpen);

    if (!active) {
      return;
    }

    if (active.kind === 'tracker') {
      elSheet.innerHTML = renderTrackerSheet(active);
      return;
    }

    // Ensure activeTab is valid when policy === 'hide'
    const caps = getCaps(active);
    const tabCapMap = { chat: 'chat', directory: 'user_directory', org: 'org_tree', mail: 'mail', search: null };
    const reqCap = tabCapMap[active.activeTab];
    if (reqCap && !caps.has(reqCap)) {
      active.activeTab = 'chat';
    }
    if (!caps.has('threads')) {
      active.openThreadMsgId = null;
    }

    const accent = ACCENTS[active.accent] || ACCENTS.blue;
    const lvlInfo = CAP_LEVELS[active.level];

    const labelHtml = active.editingLabel
      ? `<input class="dr-label-input" id="dr-label-edit" value="${esc(active.label)}" maxlength="24" aria-label="드로어 이름 편집">`
      : `<button type="button" class="dr-label-btn" data-action="start-rename" data-tip="클릭하여 드로어 이름 변경">
           <span>${esc(active.label)}</span>
           <span class="edit-hint">${ICONS.edit}</span>
         </button>`;

    elSheet.innerHTML = `
      <div class="dr-header">
        <div class="dr-hd-left">
          <span class="dr-icon-badge" style="background:${accent.bg};color:${accent.fg}">${ICONS[active.icon] || ICONS.chat}</span>
          ${labelHtml}
          <span class="dr-pill ok"><span class="ws-dot ok"></span>연결됨 · ${esc(active.adapter)}</span>
          <button type="button" class="dr-pill cap" data-action="inspect-caps" data-tip="클릭하여 현재 어댑터의 Capability 명세 확인">
            ${esc(lvlInfo.short)} · ${lvlInfo.caps.length}개 기능
          </button>
        </div>
        <div class="dr-hd-right">
          <button type="button" class="ibtn" data-action="drawer-menu" data-tip="드로어 설정 및 관리" aria-label="드로어 메뉴">
            ${ICONS.dots}
          </button>
          <button type="button" class="ibtn" data-action="close-drawer" data-tip="드로어 접기" aria-label="드로어 접기">
            ${ICONS.chevUp}
          </button>
        </div>
      </div>

      <div class="dr-body">
        ${renderNavRail(active, caps)}
        <div class="dr-content">
          ${renderActiveTabContent(active, caps)}
        </div>
      </div>
    `;

    if (active.editingLabel) {
      const inp = $('#dr-label-edit', elSheet);
      if (inp) {
        inp.focus();
        inp.select();
      }
    }
  }

  function renderTrackerSheet(drawer) {
    const accent = ACCENTS[drawer.accent] || ACCENTS.green;
    const rows = drawer.items.map(it => {
      const toneStyle = it.tone === 'ok'
        ? 'background:var(--wb-announced);color:var(--wb-on-announced)'
        : it.tone === 'warn'
          ? 'background:var(--wb-policy);color:var(--wb-on-policy)'
          : 'background:var(--wb-technical);color:var(--wb-on-technical)';
      return `
        <div class="tk-row">
          <div style="display:flex;align-items:center;gap:8px;min-width:0">
            <code class="tnum">${esc(it.id)}</code>
            <span style="font-weight:600;white-space:nowrap;overflow:hidden;text-overflow:ellipsis">${esc(it.title)}</span>
          </div>
          <div style="display:flex;align-items:center;gap:7px;flex-shrink:0">
            <span style="font-size:11.5px;color:var(--wb-muted-fg)">${esc(it.assignee)}</span>
            <span style="padding:2px 8px;border-radius:999px;font-size:10.5px;font-weight:700;${toneStyle}">${esc(it.status)}</span>
          </div>
        </div>
      `;
    }).join('');

    return `
      <div class="dr-header">
        <div class="dr-hd-left">
          <span class="dr-icon-badge" style="background:${accent.bg};color:${accent.fg}">${ICONS.tracker}</span>
          <strong style="font-size:14px">${esc(drawer.label)}</strong>
          <span class="dr-pill ok"><span class="ws-dot ok"></span>Tracker 저장소 · ${esc(drawer.repo)}</span>
        </div>
        <div class="dr-hd-right">
          <button type="button" class="ibtn" data-action="close-drawer" data-tip="드로어 접기">${ICONS.chevUp}</button>
        </div>
      </div>
      <div class="tk-preview-grid">
        <div class="tk-card">
          <header>
            <span>활성 항목 (${drawer.items.length})</span>
            <span style="font-size:11px;color:var(--wb-muted-fg)">기존 Tracker 드로어와 공존</span>
          </header>
          <div class="tk-cbody">${rows}</div>
          <div class="tk-ribbon">
            <span class="ws-dot ok"></span>
            <span>origin/develop 동기화 완료 · 상단 우측 필에서 채팅·메일 드로어로 즉시 전환할 수 있습니다.</span>
          </div>
        </div>
        <div class="tk-card">
          <header><span>연동 요약</span></header>
          <div class="tk-cbody" style="gap:10px;padding:12px">
            <div style="padding:10px;border-radius:8px;background:var(--wb-well);font-size:12px;color:var(--wb-muted-fg);line-height:1.55">
              상단 우측 <code>#tkhandles</code> 영역은 기존 Tracker 저장소와 새로운 채팅·메일 플러그인을 동일한 26px 플랫 필과 드롭다운 시트로 호스팅합니다.
            </div>
            ${(() => {
              const firstChat = state.drawers.find(d => d.kind !== 'tracker');
              return firstChat
                ? `<button type="button" class="btn-primary" data-switch-drawer="${esc(firstChat.id)}" style="align-self:flex-start">${ICONS.chat}<span>${esc(firstChat.label)} 드로어로 돌아가기</span></button>`
                : '';
            })()}
          </div>
        </div>
      </div>
    `;
  }

  /* ========================================================================
     Left Navigation Rail (Capability-Gated)
     ======================================================================== */
  function renderNavRail(drawer, caps) {
    const unreadChat = drawer.channels.reduce((s, c) => s + (c.unread || 0), 0);
    const unreadMail = drawer.mails.filter(m => m.folder === 'inbox' && m.unread).length;

    const tabs = [
      { id: 'chat', label: '채팅', icon: ICONS.chat, cap: 'chat', badge: unreadChat },
      { id: 'directory', label: '주소록', icon: ICONS.users, cap: 'user_directory', badge: 0 },
      { id: 'org', label: '조직도', icon: ICONS.org, cap: 'org_tree', badge: 0 },
      { id: 'mail', label: '메일', icon: ICONS.mail, cap: 'mail', badge: unreadMail },
      { id: 'search', label: '검색', icon: ICONS.search, cap: null, badge: 0 }
    ];

    const buttons = tabs.map(t => {
      const supported = !t.cap || caps.has(t.cap);
      if (!supported && state.policy === 'hide') return '';
      const active = drawer.activeTab === t.id && supported;
      const tip = supported
        ? t.label
        : CAP_REASONS[t.cap] || '현재 어댑터에서 지원하지 않는 기능입니다.';
      const badgeHtml = supported && t.badge > 0 ? `<span class="nav-badge">${t.badge}</span>` : '';
      const lockHtml = !supported ? `<span class="cap-lock-mark" aria-hidden="true">×</span>` : '';
      return `
        <button type="button"
                class="nav-btn ${active ? 'active' : ''} ${!supported ? 'is-disabled' : ''}"
                ${supported ? `data-nav-tab="${t.id}"` : 'aria-disabled="true"'}
                data-tip="${esc(tip)}">
          ${t.icon}
          <span class="nav-lbl">${t.label}</span>
          ${badgeHtml}
          ${lockHtml}
        </button>
      `;
    }).join('');

    return `<nav class="nav-rail" aria-label="드로어 내부 탭">${buttons}</nav>`;
  }

  function renderActiveTabContent(drawer, caps) {
    switch (drawer.activeTab) {
      case 'directory': return renderDirectoryTab(drawer, caps);
      case 'org': return renderOrgTab(drawer, caps);
      case 'mail': return renderMailTab(drawer, caps);
      case 'search': return renderSearchTab(drawer, caps);
      case 'chat':
      default:
        return renderChatTab(drawer, caps);
    }
  }

  /* ========================================================================
     Tab 1: Chat (3-Pane Slack-Style Progressive UX)
     ======================================================================== */
  function renderChatTab(drawer, caps) {
    const ch = drawer.channels.find(c => c.id === drawer.activeChannelId) || drawer.channels[0];
    const channels = drawer.channels.filter(c => c.kind === 'channel');
    const dms = drawer.channels.filter(c => c.kind === 'dm');
    const canPresence = caps.has('presence');
    const canOptIn = caps.has('agent_read_opt_in');

    const chRows = channels.map(c => {
      const isCur = c.id === ch.id;
      const aiIndicator = canOptIn
        ? `<span class="sb-ai-ic ${c.agentReadOptIn ? 'on' : ''}" data-tip="${c.agentReadOptIn ? 'AI 읽기 허용됨 (agent_read_opt_in: ON)' : 'AI 읽기 차단됨 (기본 OFF · agent_read_opt_in)'}">${c.agentReadOptIn ? ICONS.eye : ICONS.eyeOff}</span>`
        : '';
      const badge = c.mentions > 0
        ? `<span class="sb-pill mention">@${c.mentions}</span>`
        : c.unread > 0
          ? `<span class="sb-pill">${c.unread}</span>`
          : '';
      return `
        <button type="button" class="sb-row ${isCur ? 'active' : ''} ${c.unread > 0 ? 'unread' : ''}" data-select-channel="${esc(c.id)}">
          <span class="sb-hash">#</span>
          <span class="sb-name">${esc(c.name)}</span>
          ${aiIndicator}
          ${badge}
        </button>
      `;
    }).join('');

    const dmRows = dms.map(d => {
      const isCur = d.id === ch.id;
      const p = PEOPLE.find(x => x.id === d.personId) || { initials: d.name.slice(0, 2), av: 'av-blue', presence: 'online' };
      const dotHtml = canPresence ? `<span class="pdot ${p.presence}"></span>` : '';
      const badge = d.unread > 0 ? `<span class="sb-pill">${d.unread}</span>` : '';
      return `
        <button type="button" class="sb-row ${isCur ? 'active' : ''} ${d.unread > 0 ? 'unread' : ''}" data-select-channel="${esc(d.id)}">
          <span class="dm-av ${p.av}">${esc(p.initials.slice(0, 1))}${dotHtml}</span>
          <span class="sb-name">${esc(d.name)}</span>
          ${badge}
        </button>
      `;
    }).join('');

    // Channel Header controls
    const rosterBtn = renderGatedControl(caps, 'member_roster', () => `
      <span class="chip-btn tnum" data-tip="채널 참여자 목록 (member_roster)">${ICONS.users}<span>${ch.members || 2}명</span></span>
    `, () => `
      <span class="chip-btn is-disabled" data-tip="${esc(CAP_REASONS.member_roster)}">${ICONS.users}<span>참여자</span></span>
    `);

    const optInBtn = renderGatedControl(caps, 'agent_read_opt_in', () => `
      <button type="button"
              class="chip-btn ${ch.agentReadOptIn ? 'opt-on' : 'opt-off'}"
              data-action="toggle-opt-in"
              data-tip="${ch.agentReadOptIn ? 'AI 읽기 허용됨 (클릭하여 OFF로 전환 · 에이전트 접근 차단)' : 'AI 읽기 꺼짐 (기본값 OFF · 클릭 시 이 채널의 맥락을 에이전트가 읽도록 허용)'}">
        ${ch.agentReadOptIn ? ICONS.eye : ICONS.lock}
        <span>AI 읽기 ${ch.agentReadOptIn ? 'ON' : 'OFF'}</span>
      </button>
    `, () => `
      <button type="button" class="chip-btn is-disabled" aria-disabled="true" data-tip="${esc(CAP_REASONS.agent_read_opt_in)}">
        ${ICONS.lock}<span>AI 읽기</span>
      </button>
    `);

    const pinBtn = renderGatedControl(caps, 'pin', () => `
      <button type="button" class="ibtn ibtn-sm ${drawer.showPinned ? 'active' : ''}" data-action="toggle-pin-strip" data-tip="고정된 메시지 보기 (pin)">
        ${ICONS.pin}
      </button>
    `, () => `
      <button type="button" class="ibtn ibtn-sm is-disabled" aria-disabled="true" data-tip="${esc(CAP_REASONS.pin)}">
        ${ICONS.pin}
      </button>
    `);

    const pinnedMsg = ch.pinnedId ? ch.messages.find(m => m.id === ch.pinnedId) : null;
    const pinStripHtml = (caps.has('pin') && drawer.showPinned && pinnedMsg)
      ? `<div class="pin-strip"><strong>고정됨</strong><span>${esc(pinnedMsg.author)}: ${esc(pinnedMsg.text)}</span><button type="button" class="ibtn ibtn-sm" data-action="toggle-pin-strip">${ICONS.close}</button></div>`
      : '';

    // Timeline messages
    const msgHtml = ch.messages.map(m => {
      const unreadDiv = ch.unreadBeforeId === m.id
        ? `<div class="unread-div"><span>새 메시지 · last_read_ext_msg_id 기준</span></div>`
        : '';
      return unreadDiv + renderMessageItem(drawer, ch, m, caps);
    }).join('');

    // Agent Draft & 1-Click Approval Tray (Lv.3 & Lv.4)
    const draftTrayHtml = renderAgentDraftTray(drawer, ch, caps);

    // Typing Indicator (typing cap)
    const typingHtml = caps.has('typing')
      ? `<div class="typing-row"><span class="typing-dots"><i></i><i></i><i></i></span><span>서연님이 입력 중...</span></div>`
      : state.policy === 'disabled'
        ? `<div class="typing-row is-disabled" data-tip="${esc(CAP_REASONS.typing)}"><span>입력 중 표시 미지원 (typing)</span></div>`
        : '';

    // Quote Reply chip in Composer
    const quoteChipHtml = drawer.quoteReply
      ? `<div class="comp-quote-chip">
           <span>↩ <strong>${esc(drawer.quoteReply.author)}</strong>님 메시지 인용: "${esc(drawer.quoteReply.excerpt)}"</span>
           <button type="button" class="ibtn ibtn-sm" data-action="clear-quote" data-tip="인용 취소">${ICONS.close}</button>
         </div>`
      : '';

    const attachChipsHtml = drawer.attachments.length
      ? `<div class="comp-attach-row">${drawer.attachments.map((f, idx) => `
           <span class="attach-chip">${ICONS.clip}<span>${esc(f)}</span><button type="button" data-remove-attach="${idx}" style="color:var(--wb-muted-fg)">×</button></span>
         `).join('')}</div>`
      : '';

    const attachBtn = renderGatedControl(caps, 'attachments_out', () => `
      <button type="button" class="ibtn ibtn-sm" data-action="add-mock-attach" data-tip="파일 첨부 (attachments_out)">${ICONS.clip}</button>
    `, () => `
      <button type="button" class="ibtn ibtn-sm is-disabled" aria-disabled="true" data-tip="${esc(CAP_REASONS.attachments_out)}">${ICONS.clip}</button>
    `);

    const emojiBtn = renderGatedControl(caps, 'reactions', () => `
      <button type="button" class="ibtn ibtn-sm" data-action="insert-emoji" data-tip="이모지 삽입">${ICONS.smile}</button>
    `, () => `
      <button type="button" class="ibtn ibtn-sm is-disabled" aria-disabled="true" data-tip="${esc(CAP_REASONS.reactions)}">${ICONS.smile}</button>
    `);

    // Collapsible Thread Pane
    const threadMsg = (caps.has('threads') && drawer.openThreadMsgId)
      ? ch.messages.find(m => m.id === drawer.openThreadMsgId)
      : null;
    const threadPaneHtml = threadMsg ? renderThreadPane(ch, threadMsg) : '';

    return `
      <aside class="pane chat-sidebar" aria-label="채널 및 DM 목록">
        <button type="button" class="ws-switch" data-action="toggle-workspace" data-tip="워크스페이스 전환">
          <div>
            <div>${esc(drawer.workspace)}</div>
            <span class="ws-switch-sub">${channels.length}개 채널 · ${dms.length}개 DM</span>
          </div>
          ${ICONS.chevDown}
        </button>
        <div class="sb-scroll">
          <div class="sb-sec"><span>채널</span><span>${channels.length}</span></div>
          ${chRows}
          <div class="sb-sec"><span>다이렉트 메시지</span><span>${dms.length}</span></div>
          ${dmRows}
        </div>
      </aside>

      <section class="pane chat-main" aria-label="메시지 타임라인">
        <header class="ch-header">
          <div class="ch-hd-left">
            <span class="ch-title">${ch.kind === 'channel' ? '#' : '@'}${esc(ch.name)}</span>
            <span class="ch-topic">${esc(ch.topic)}</span>
          </div>
          <div class="ch-hd-right">
            ${rosterBtn}
            ${optInBtn}
            ${pinBtn}
            <button type="button" class="ibtn ibtn-sm" data-action="search-in-channel" data-tip="이 채널에서 검색 (로컬 FTS5)">${ICONS.search}</button>
          </div>
        </header>
        ${pinStripHtml}

        <div class="timeline" id="chat-timeline">
          ${msgHtml}
        </div>

        ${draftTrayHtml}

        <div class="composer-wrap">
          ${typingHtml}
          <div class="composer-well">
            ${quoteChipHtml}
            ${attachChipsHtml}
            <textarea class="comp-input" id="chat-composer" rows="1" placeholder="${ch.kind === 'channel' ? '#' + esc(ch.name) : esc(ch.name)}에 메시지 보내기... (Enter로 전송)">${esc(drawer.composerDraft)}</textarea>
            <div class="comp-bar">
              <div class="comp-tools">
                ${attachBtn}
                ${emojiBtn}
                <button type="button" class="ibtn ibtn-sm" data-action="insert-mention" data-tip="멘션 추가">@</button>
              </div>
              <button type="button" class="comp-send" data-action="send-chat">
                <span>전송</span>${ICONS.send}
              </button>
            </div>
          </div>
        </div>
      </section>

      ${threadPaneHtml}
    `;
  }

  function renderGatedControl(caps, capName, supportedFn, disabledFn) {
    if (caps.has(capName)) return supportedFn();
    if (state.policy === 'disabled') return disabledFn();
    return '';
  }

  function renderMessageItem(drawer, ch, m, caps) {
    const canReact = caps.has('reactions');
    const canThread = caps.has('threads');
    const canQuote = caps.has('quoted_replies');
    const canRich = caps.has('rich_ext_tags');
    const canRead = caps.has('read_receipts');
    const canEdit = caps.has('edit');
    const canDelete = caps.has('delete');
    const canPin = caps.has('pin');

    // Quote bar
    let quoteHtml = '';
    if (m.quote) {
      if (canQuote) {
        quoteHtml = `
          <div class="quote-bar" data-tip="인용 답글 (reply_to_ext_msg_id: ${esc(m.quote.msgId)})">
            ${ICONS.quote}
            <strong>${esc(m.quote.author)} · ${esc(m.quote.time)}</strong>
            <span>${esc(m.quote.excerpt)}</span>
          </div>
        `;
      } else if (state.policy === 'disabled') {
        quoteHtml = `
          <div class="quote-bar is-disabled" data-tip="${esc(CAP_REASONS.quoted_replies)}">
            ${ICONS.quote}
            <span>인용 원본 생략 (quoted_replies 미지원)</span>
          </div>
        `;
      }
    }

    // Rich <wsext:.../> progressive enhancement card vs plain-text fallback
    let wsextHtml = '';
    if (m.wsext) {
      if (canRich && !m.showFallback) {
        wsextHtml = `
          <div class="wsext-card">
            <div class="wsext-hd">
              <div class="wsext-title">
                <code>&lt;wsext:card/&gt;</code>
                <span>${esc(m.wsext.title)}</span>
                <span class="wsext-ok-pill">${esc(m.wsext.status)}</span>
              </div>
              <button type="button" class="wsext-toggle" data-toggle-wsext="${esc(m.id)}">원문 폴백 보기</button>
            </div>
            <div class="wsext-kv">
              <span>브랜치 <b>${esc(m.wsext.branch)}</b></span>
              <span>커밋 <b class="tnum">${esc(m.wsext.commit)}</b></span>
              <span>소요시간 <b class="tnum">${esc(m.wsext.duration)}</b></span>
            </div>
            <div class="wsext-img-box">
              <div class="wsext-thumb" data-tip="클릭: &lt;wsext:image ref=&quot;${esc(m.wsext.imageRef)}&quot;/&gt; 지연 로드 썸네일">
                <svg viewBox="0 0 136 62" width="136" height="62" aria-label="스모크 테스트 레이턴시 차트">
                  <rect width="136" height="62" fill="#14171f"/>
                  <path d="M10 46 L28 38 L46 41 L64 26 L82 29 L100 18 L124 14" fill="none" stroke="#6cc39a" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/>
                  <path d="M10 46 L28 38 L46 41 L64 26 L82 29 L100 18 L124 14 L124 54 L10 54 Z" fill="#6cc39a" opacity=".14"/>
                  <circle cx="100" cy="18" r="2.8" fill="#7aa2ff"/>
                  <circle cx="124" cy="14" r="2.8" fill="#6cc39a"/>
                  <text x="10" y="14" fill="#a2a6ad" font-size="7.5" font-family="ui-monospace, monospace">p95 14ms · OK</text>
                </svg>
              </div>
              <div class="wsext-img-meta">
                <span class="wsext-img-title">${esc(m.wsext.imageLabel)}</span>
                <span class="wsext-img-ref">&lt;wsext:image ref="${esc(m.wsext.imageRef)}"/&gt;</span>
              </div>
            </div>
          </div>
        `;
      } else {
        const badge = !canRich
          ? `<div class="wsext-fallback-hint">rich_ext_tags 미지원 → 평문 폴백 렌더링</div>`
          : `<div style="display:flex;align-items:center;justify-content:space-between;margin-bottom:4px">
               <span class="wsext-fallback-hint">평문 폴백 원문 미리보기</span>
               <button type="button" class="wsext-toggle" data-toggle-wsext="${esc(m.id)}">리치 카드로 복원</button>
             </div>`;
        wsextHtml = `${badge}<div class="wsext-fallback">${esc(m.wsext.plainFallback)}</div>`;
      }
    }

    // Attachments on sent message
    const attachHtml = (m.attachments && m.attachments.length)
      ? `<div class="comp-attach-row" style="margin-top:2px">${m.attachments.map(f => `<span class="attach-chip">${ICONS.clip}<span>${esc(f)}</span></span>`).join('')}</div>`
      : '';

    // Reactions
    let reactHtml = '';
    if (m.reactions && m.reactions.length) {
      if (canReact) {
        reactHtml = `<div class="msg-meta-row">${m.reactions.map((r, i) => `
          <button type="button" class="react-chip ${r.mine ? 'mine' : ''}" data-react-msg="${esc(m.id)}" data-react-idx="${i}">
            <span>${r.emoji}</span><span>${r.count}</span>
          </button>
        `).join('')}</div>`;
      } else if (state.policy === 'disabled') {
        reactHtml = `<div class="msg-meta-row">${m.reactions.map(r => `
          <span class="react-chip is-disabled" data-tip="${esc(CAP_REASONS.reactions)}"><span>${r.emoji}</span><span>${r.count}</span></span>
        `).join('')}</div>`;
      }
    }

    // Thread bar
    let threadHtml = '';
    if (m.thread && m.thread.length) {
      if (canThread) {
        const last = m.thread[m.thread.length - 1];
        threadHtml = `
          <button type="button" class="thread-bar" data-open-thread="${esc(m.id)}">
            ${ICONS.thread}
            <span class="tnum">${m.thread.length}개의 답글</span>
            <small>마지막 답글 ${esc(last.time)} · 스레드 보기 →</small>
          </button>
        `;
      } else if (state.policy === 'disabled') {
        threadHtml = `
          <button type="button" class="thread-bar is-disabled" aria-disabled="true" data-tip="${esc(CAP_REASONS.threads)}">
            ${ICONS.thread}
            <span class="tnum">${m.thread.length}개의 답글 (미지원)</span>
          </button>
        `;
      }
    }

    // Hover action toolbar
    const actions = [];
    if (canReact) {
      actions.push(`<button type="button" class="msg-act-btn" data-quick-react="${esc(m.id)}" data-tip="이모지 반응 추가 (reactions)">${ICONS.smile}</button>`);
    } else if (state.policy === 'disabled') {
      actions.push(`<button type="button" class="msg-act-btn is-disabled" aria-disabled="true" data-tip="${esc(CAP_REASONS.reactions)}">${ICONS.smile}</button>`);
    }
    if (canThread) {
      actions.push(`<button type="button" class="msg-act-btn" data-open-thread="${esc(m.id)}" data-tip="스레드 답글 열기 (threads)">${ICONS.thread}</button>`);
    } else if (state.policy === 'disabled') {
      actions.push(`<button type="button" class="msg-act-btn is-disabled" aria-disabled="true" data-tip="${esc(CAP_REASONS.threads)}">${ICONS.thread}</button>`);
    }
    if (canQuote) {
      actions.push(`<button type="button" class="msg-act-btn" data-quote-msg="${esc(m.id)}" data-tip="인용 답글 (quoted_replies)">${ICONS.quote}</button>`);
    } else if (state.policy === 'disabled') {
      actions.push(`<button type="button" class="msg-act-btn is-disabled" aria-disabled="true" data-tip="${esc(CAP_REASONS.quoted_replies)}">${ICONS.quote}</button>`);
    }
    if (canPin) {
      actions.push(`<button type="button" class="msg-act-btn" data-pin-msg="${esc(m.id)}" data-tip="이 메시지 고정 (pin)">${ICONS.pin}</button>`);
    } else if (state.policy === 'disabled') {
      actions.push(`<button type="button" class="msg-act-btn is-disabled" aria-disabled="true" data-tip="${esc(CAP_REASONS.pin)}">${ICONS.pin}</button>`);
    }
    if (m.mine) {
      if (canEdit) {
        actions.push(`<button type="button" class="msg-act-btn" data-edit-msg="${esc(m.id)}" data-tip="메시지 수정 (edit)">${ICONS.edit}</button>`);
      } else if (state.policy === 'disabled') {
        actions.push(`<button type="button" class="msg-act-btn is-disabled" aria-disabled="true" data-tip="${esc(CAP_REASONS.edit)}">${ICONS.edit}</button>`);
      }
      if (canDelete) {
        actions.push(`<button type="button" class="msg-act-btn danger" data-delete-msg="${esc(m.id)}" data-tip="메시지 삭제 (delete)">${ICONS.trash}</button>`);
      } else if (state.policy === 'disabled') {
        actions.push(`<button type="button" class="msg-act-btn is-disabled" aria-disabled="true" data-tip="${esc(CAP_REASONS.delete)}">${ICONS.trash}</button>`);
      }
    }

    const actionsHtml = actions.length ? `<div class="msg-actions">${actions.join('')}</div>` : '';
    const readHtml = (canRead && m.readCount) ? `<span class="msg-read" data-tip="읽음 확인 (read_receipts)">✓ 읽음 ${m.readCount}</span>` : '';
    const tagHtml = m.approvedDraft
      ? `<span class="msg-tag approved">1-클릭 승인 발송</span>`
      : m.fromThreadBroadcast
        ? `<span class="msg-tag bcast">스레드 동시 전송</span>`
        : m.edited
          ? `<span class="msg-tag">수정됨</span>`
          : '';

    return `
      <article class="msg ${m.mentionMe ? 'mention-me' : ''}" data-msg-id="${esc(m.id)}">
        <div class="msg-av ${esc(m.av)}">${esc(m.author.slice(0, 2))}</div>
        <div class="msg-body">
          <div class="msg-head">
            <span class="msg-author">${esc(m.author)}</span>
            ${m.role ? `<span class="msg-role">${esc(m.role)}</span>` : ''}
            ${tagHtml}
            <span class="msg-time">${esc(m.time)}</span>
            ${readHtml}
          </div>
          ${quoteHtml}
          <div class="msg-text">${formatMsgText(m.text)}</div>
          ${attachHtml}
          ${wsextHtml}
          ${reactHtml}
          ${threadHtml}
        </div>
        ${actionsHtml}
      </article>
    `;
  }

  function renderAgentDraftTray(drawer, ch, caps) {
    const draft = drawer.agentDraft;
    if (!draft || draft.channelId !== ch.id) return '';
    const supported = caps.has('agent_draft_approval');
    if (!supported) {
      if (state.policy === 'disabled') {
        return `
          <div class="draft-replay-bar is-disabled" data-tip="${esc(CAP_REASONS.agent_draft_approval)}">
            <span>🤖 에이전트 초안 승인 트레이 (Lv.3 이상 어댑터 필요)</span>
            <span>미지원</span>
          </div>
        `;
      }
      return '';
    }

    if (draft.status !== 'pending') {
      const statusText = draft.status === 'approved'
        ? '초안이 1-클릭 승인으로 발송되었습니다.'
        : draft.status === 'loaded'
          ? '초안이 하단 편집기로 불러와졌습니다.'
          : '에이전트 초안 제안을 거절했습니다.';
      return `
        <div class="draft-replay-bar">
          <span>${esc(statusText)}</span>
          <button type="button" class="btn-ghost" style="height:22px;font-size:11px" data-action="reset-draft">초안 데모 다시 보기</button>
        </div>
      `;
    }

    return `
      <div class="draft-tray" role="region" aria-label="에이전트 초안 승인 트레이">
        <div class="draft-hd">
          <span class="draft-title">
            ${ICONS.spark}
            <span>🤖 리드 에이전트 초안 제안</span>
          </span>
          <span class="draft-policy">자율 발송 안 됨 · ${esc(draft.tool)}</span>
        </div>
        <div class="draft-preview">${esc(draft.text)}</div>
        <div class="draft-btns">
          <button type="button" class="btn-primary" data-action="draft-approve">
            ${ICONS.send}<span>1-클릭 승인 발송</span>
          </button>
          <button type="button" class="btn-tonal" data-action="draft-load">
            ${ICONS.edit}<span>편집기로 불러오기</span>
          </button>
          <button type="button" class="btn-ghost" data-action="draft-reject">거절</button>
        </div>
      </div>
    `;
  }

  function renderThreadPane(ch, rootMsg) {
    const replies = rootMsg.thread || [];
    const replyHtml = replies.map(r => `
      <div class="msg" style="padding:6px 6px">
        <div class="msg-av ${esc(r.av)}" style="width:26px;height:26px;font-size:10.5px">${esc(r.author.slice(0, 2))}</div>
        <div class="msg-body">
          <div class="msg-head">
            <span class="msg-author">${esc(r.author)}</span>
            <span class="msg-time">${esc(r.time)}</span>
          </div>
          <div class="msg-text" style="font-size:12.5px">${formatMsgText(r.text)}</div>
        </div>
      </div>
    `).join('');

    return `
      <aside class="pane thread-pane" aria-label="스레드 패널">
        <header class="th-header">
          <div class="th-title">
            ${ICONS.thread}
            <span>스레드</span>
            <small>#${esc(ch.name)}</small>
          </div>
          <button type="button" class="ibtn ibtn-sm" data-action="close-thread" data-tip="스레드 닫기">${ICONS.close}</button>
        </header>
        <div class="th-scroll" id="thread-scroll">
          <div class="msg" style="padding:6px 6px;background:var(--wb-well)">
            <div class="msg-av ${esc(rootMsg.av)}" style="width:26px;height:26px;font-size:10.5px">${esc(rootMsg.author.slice(0, 2))}</div>
            <div class="msg-body">
              <div class="msg-head">
                <span class="msg-author">${esc(rootMsg.author)}</span>
                <span class="msg-time">${esc(rootMsg.time)}</span>
              </div>
              <div class="msg-text" style="font-size:12.5px">${formatMsgText(rootMsg.text)}</div>
            </div>
          </div>
          <div class="th-div tnum">${replies.length}개의 답글</div>
          ${replyHtml}
        </div>
        <div class="th-foot">
          <label class="bcast-chk" data-tip="thread_broadcast: 스레드 답글을 본 채널 타임라인에도 함께 게시">
            <input type="checkbox" id="thread-broadcast">
            <span>채널에도 함께 보내기 (<code>thread_broadcast</code>)</span>
          </label>
          <div class="composer-well" style="padding:7px 9px">
            <textarea class="comp-input" id="thread-composer" rows="2" placeholder="스레드에 답글 달기..."></textarea>
            <div class="comp-bar">
              <span style="font-size:10.5px;color:var(--wb-dim-fg)">Enter로 답글</span>
              <button type="button" class="comp-send" data-action="send-thread">답글</button>
            </div>
          </div>
        </div>
      </aside>
    `;
  }

  /* ========================================================================
     Tab 2: Directory (주소록 — user_directory + open_dm + presence)
     ======================================================================== */
  function renderDirectoryTab(drawer, caps) {
    const canDm = caps.has('open_dm');
    const canPresence = caps.has('presence');
    const q = (drawer.dirQuery || '').trim().toLowerCase();
    const list = PEOPLE.filter(p => {
      if (drawer.dirFilter === 'online' && p.presence !== 'online') return false;
      if (drawer.dirFilter === 'offline' && p.presence === 'online') return false;
      if (!q) return true;
      return `${p.name} ${p.role} ${p.dept} ${p.email}`.toLowerCase().includes(q);
    });

    const pLabel = pr => pr === 'online' ? '온라인' : pr === 'away' ? '자리 비움' : '오프라인';

    const cards = list.map(p => {
      const dmBtn = canDm
        ? `<button type="button" class="btn-tonal" style="height:26px;font-size:11.5px" data-open-dm="${esc(p.id)}">${ICONS.chat}<span>DM 열기</span></button>`
        : state.policy === 'disabled'
          ? `<button type="button" class="btn-tonal is-disabled" style="height:26px;font-size:11.5px" aria-disabled="true" data-tip="${esc(CAP_REASONS.open_dm)}">${ICONS.chat}<span>DM 열기</span></button>`
          : '';
      return `
        <div class="dir-card">
          <div class="dir-top">
            <div class="dir-av ${p.av}">
              ${esc(p.initials)}
              ${canPresence ? `<span class="pdot ${p.presence}"></span>` : ''}
            </div>
            <div class="dir-info">
              <div class="dir-name">${esc(p.name)}</div>
              <div class="dir-role">${esc(p.role)} · ${esc(p.dept)}</div>
              <div class="dir-mail">${esc(p.email)}</div>
            </div>
          </div>
          <div class="dir-foot">
            <span class="presence-lbl">
              ${canPresence ? `<span class="ws-dot ${p.presence === 'online' ? 'ok' : p.presence === 'away' ? 'warn' : 'off'}"></span>${pLabel(p.presence)} · ${esc(p.status)}` : esc(p.status)}
            </span>
            ${dmBtn}
          </div>
        </div>
      `;
    }).join('');

    return `
      <section class="pane pane-full" aria-label="주소록">
        <div class="pane-toolbar">
          <div class="search-well">
            ${ICONS.search}
            <input type="text" id="dir-search" value="${esc(drawer.dirQuery)}" placeholder="이름, 역할, 부서, 이메일 검색 (user_directory)...">
          </div>
          <div class="filter-pills">
            <button type="button" class="fpill ${drawer.dirFilter === 'all' ? 'active' : ''}" data-dir-filter="all">전체 (${PEOPLE.length})</button>
            <button type="button" class="fpill ${drawer.dirFilter === 'online' ? 'active' : ''}" data-dir-filter="online">온라인 (${PEOPLE.filter(p => p.presence === 'online').length})</button>
            <button type="button" class="fpill ${drawer.dirFilter === 'offline' ? 'active' : ''}" data-dir-filter="offline">자리비움·오프라인</button>
          </div>
        </div>
        <div class="dir-grid">
          ${cards || '<div class="empty-state">일치하는 구성원이 없습니다.</div>'}
        </div>
      </section>
    `;
  }

  /* ========================================================================
     Tab 3: Org Tree (조직도 — org_tree)
     ======================================================================== */
  function renderOrgTab(drawer, caps) {
    const canPresence = caps.has('presence');
    const canDm = caps.has('open_dm');
    const canMail = caps.has('mail');
    const selected = PEOPLE.find(p => p.id === drawer.selectedOrgPersonId) || PEOPLE[0];

    const treeHtml = ORG_TREE.map(root => {
      const teamsHtml = root.open ? root.teams.map(t => {
        const members = t.members.map(id => PEOPLE.find(p => p.id === id)).filter(Boolean);
        const onlineCnt = members.filter(m => m.presence === 'online').length;
        const mRows = t.open ? members.map(m => `
          <button type="button" class="org-member-btn ${m.id === selected.id ? 'active' : ''}" data-org-person="${esc(m.id)}">
            <span class="dm-av ${m.av}">${esc(m.initials.slice(0, 1))}${canPresence ? `<span class="pdot ${m.presence}"></span>` : ''}</span>
            <span class="sb-name">${esc(m.name)}</span>
            <span style="font-size:11px;color:var(--wb-dim-fg)">${esc(m.role.split(' ')[0])}</span>
          </button>
        `).join('') : '';

        return `
          <div>
            <button type="button" class="org-node-btn" data-toggle-org="${esc(t.id)}">
              ${t.open ? ICONS.chevDown : ICONS.chevRight}
              <span style="flex:1 1 0">${esc(t.name)}</span>
              <span class="sb-pill tnum">${members.length}</span>
              ${canPresence ? `<span style="font-size:10.5px;color:var(--wb-ok)" class="tnum">●${onlineCnt}</span>` : ''}
            </button>
            ${t.open ? `<div class="org-children">${mRows}</div>` : ''}
          </div>
        `;
      }).join('') : '';

      return `
        <div>
          <button type="button" class="org-node-btn" data-toggle-org="${esc(root.id)}">
            ${root.open ? ICONS.chevDown : ICONS.chevRight}
            ${ICONS.org}
            <span style="flex:1 1 0">${esc(root.name)}</span>
            <span class="sb-pill tnum">${PEOPLE.length}</span>
          </button>
          ${root.open ? `<div class="org-children">${teamsHtml}</div>` : ''}
        </div>
      `;
    }).join('');

    const dmBtn = canDm
      ? `<button type="button" class="btn-primary" data-open-dm="${esc(selected.id)}">${ICONS.chat}<span>DM 열기</span></button>`
      : state.policy === 'disabled'
        ? `<button type="button" class="btn-primary is-disabled" aria-disabled="true" data-tip="${esc(CAP_REASONS.open_dm)}">${ICONS.chat}<span>DM 열기</span></button>`
        : '';

    const mailBtn = canMail
      ? `<button type="button" class="btn-tonal" data-compose-mail-to="${esc(selected.name)} <${esc(selected.email)}>">${ICONS.mail}<span>메일 보내기</span></button>`
      : state.policy === 'disabled'
        ? `<button type="button" class="btn-tonal is-disabled" aria-disabled="true" data-tip="${esc(CAP_REASONS.mail)}">${ICONS.mail}<span>메일 보내기</span></button>`
        : '';

    return `
      <aside class="pane org-tree-pane" aria-label="조직도 트리">
        <div class="ch-header">
          <span class="ch-title">조직도</span>
          <code>org_tree</code>
        </div>
        <div class="org-list">${treeHtml}</div>
      </aside>
      <section class="pane pane-full" aria-label="구성원 상세">
        <div class="org-detail">
          <div class="org-hero">
            <div class="org-hero-av ${selected.av}">${esc(selected.initials)}</div>
            <div>
              <div style="font-size:16px;font-weight:800">${esc(selected.name)}</div>
              <div style="font-size:12.5px;color:var(--wb-muted-fg)">${esc(selected.role)} · ${esc(selected.dept)}</div>
              <div style="margin-top:4px;font-size:11.5px;color:var(--wb-ok)">${esc(selected.status)}</div>
            </div>
          </div>
          <div style="display:flex;gap:8px;flex-wrap:wrap">
            ${dmBtn}
            ${mailBtn}
          </div>
          <div class="org-kv-grid">
            <div class="org-kv"><span>소속 본부</span><strong>${esc(selected.org)}</strong></div>
            <div class="org-kv"><span>소속 팀</span><strong>${esc(selected.dept)}</strong></div>
            <div class="org-kv"><span>이메일</span><strong style="font-family:var(--wb-mono);font-size:12px">${esc(selected.email)}</strong></div>
            <div class="org-kv"><span>보고 라인</span><strong>${esc(selected.lead)}</strong></div>
          </div>
          <div class="org-kv">
            <span>함께 참여 중인 채널</span>
            <div style="display:flex;gap:6px;flex-wrap:wrap;margin-top:6px">
              ${selected.channels.map(c => `<span class="addr-chip">${esc(c)}</span>`).join('')}
            </div>
          </div>
        </div>
      </section>
    `;
  }

  /* ========================================================================
     Tab 4: Mail (mail domain — mail_folder & mail_meta)
     ======================================================================== */
  function renderMailTab(drawer) {
    const inboxUnread = drawer.mails.filter(m => m.folder === 'inbox' && m.unread).length;
    const starCount = drawer.mails.filter(m => m.starred).length;
    const folders = [
      { id: 'inbox', label: '받은편지함', count: inboxUnread },
      { id: 'sent', label: '보낸편지함', count: 0 },
      { id: 'starred', label: '중요 메일함', count: starCount }
    ];

    const list = drawer.mails.filter(m => {
      if (drawer.mailFolder === 'starred') return m.starred;
      return m.folder === drawer.mailFolder;
    });

    const curMail = list.find(m => m.id === drawer.selectedMailId) || list[0] || null;
    if (curMail) drawer.selectedMailId = curMail.id;

    const folderHtml = folders.map(f => `
      <button type="button" class="sb-row ${drawer.mailFolder === f.id ? 'active' : ''}" data-mail-folder="${f.id}">
        ${f.id === 'starred' ? ICONS.star : ICONS.mail}
        <span class="sb-name">${f.label}</span>
        ${f.count > 0 ? `<span class="sb-pill">${f.count}</span>` : ''}
      </button>
    `).join('');

    const listHtml = list.map(m => `
      <button type="button" class="mail-row ${!drawer.mailComposeMode && curMail && curMail.id === m.id ? 'active' : ''}" data-select-mail="${esc(m.id)}">
        <div class="mail-r1">
          <span class="mail-from">
            ${m.unread ? '<span class="mail-unread-dot"></span>' : ''}
            <span>${esc(m.fromShort)}</span>
          </span>
          <span class="mail-date">${esc(m.date)}</span>
        </div>
        <div class="mail-subj">${esc(m.subject)}</div>
        <div class="mail-snip">${esc(m.body.replace(/\n/g, ' '))}</div>
      </button>
    `).join('');

    let readerHtml = '';
    if (drawer.mailComposeMode) {
      readerHtml = `
        <header class="ch-header">
          <span class="ch-title">새 메일 작성</span>
          <button type="button" class="btn-ghost" data-action="cancel-mail-compose">취소</button>
        </header>
        <div class="mail-read-body">
          <div class="form-field">
            <label for="mc-to">받는 사람 (To)</label>
            <input class="well-input" id="mc-to" value="${esc(drawer.mailComposeTo)}" placeholder="예: 민수 <minsu@example.dev>">
          </div>
          <div class="form-field">
            <label for="mc-cc">참조 (CC)</label>
            <input class="well-input" id="mc-cc" value="${esc(drawer.mailComposeCc)}" placeholder="예: 지훈 <jihoon@example.dev>">
          </div>
          <div class="form-field">
            <label for="mc-subj">제목 (Subject)</label>
            <input class="well-input" id="mc-subj" value="${esc(drawer.mailComposeSubject)}" placeholder="메일 제목 입력">
          </div>
          <div class="form-field">
            <label for="mc-body">본문</label>
            <textarea class="well-textarea" id="mc-body" style="min-height:130px" placeholder="메일 내용을 입력하세요..."></textarea>
          </div>
          <div style="display:flex;justify-content:flex-end;gap:8px">
            <button type="button" class="btn-primary" data-action="send-new-mail">${ICONS.send}<span>메일 발송</span></button>
          </div>
        </div>
      `;
    } else if (curMail) {
      readerHtml = `
        <header class="ch-header">
          <span class="ch-title" style="overflow:hidden;text-overflow:ellipsis">${esc(curMail.subject)}</span>
          <div class="ch-hd-right">
            <button type="button" class="ibtn ibtn-sm" data-star-mail="${esc(curMail.id)}" data-tip="중요 표시 토글" style="color:${curMail.starred ? 'var(--wb-warn)' : 'var(--wb-muted-fg)'}">
              ${curMail.starred ? ICONS.starFill : ICONS.star}
            </button>
          </div>
        </header>
        <div class="mail-read-body">
          <div class="mail-meta-card">
            <div class="mail-meta-row"><span class="mail-meta-k">보낸사람</span><span class="addr-chip">${esc(curMail.from)}</span><span class="mail-date" style="margin-left:auto">${esc(curMail.date)}</span></div>
            <div class="mail-meta-row"><span class="mail-meta-k">To</span>${curMail.to.map(a => `<span class="addr-chip">${esc(a)}</span>`).join('')}</div>
            ${curMail.cc.length ? `<div class="mail-meta-row"><span class="mail-meta-k">CC</span>${curMail.cc.map(a => `<span class="addr-chip">${esc(a)}</span>`).join('')}</div>` : ''}
            ${curMail.attachment ? `<div class="mail-meta-row"><span class="mail-meta-k">첨부</span><span class="attach-chip">${ICONS.clip}<span>${esc(curMail.attachment)}</span></span></div>` : ''}
          </div>
          <div class="mail-content">${esc(curMail.body)}</div>
          <div class="mail-reply-box">
            <div style="font-size:12px;font-weight:700;color:var(--wb-fg)">빠른 회신 (<code>mail_meta</code>)</div>
            <div style="display:grid;grid-template-columns:1fr 1fr;gap:8px">
              <div class="form-field"><label for="mr-to">To</label><input class="well-input" id="mr-to" value="${esc(curMail.from)}"></div>
              <div class="form-field"><label for="mr-cc">CC</label><input class="well-input" id="mr-cc" value="${esc(curMail.cc.join(', '))}"></div>
            </div>
            <div class="form-field"><label for="mr-subj">Subject</label><input class="well-input" id="mr-subj" value="Re: ${esc(curMail.subject.replace(/^Re:\s*/i, ''))}"></div>
            <textarea class="well-textarea" id="mr-body" placeholder="회신 내용을 입력하세요..."></textarea>
            <div style="display:flex;justify-content:flex-end">
              <button type="button" class="btn-primary" data-action="send-mail-reply">${ICONS.send}<span>회신 발송</span></button>
            </div>
          </div>
        </div>
      `;
    } else {
      readerHtml = `<div class="empty-state">이 폴더에 메일이 없습니다.</div>`;
    }

    return `
      <aside class="pane mail-folders" aria-label="메일 폴더">
        <button type="button" class="btn-primary" style="width:100%;justify-content:center;margin-bottom:4px" data-action="start-mail-compose">
          ${ICONS.edit}<span>새 메일 작성</span>
        </button>
        <div class="sb-sec"><span>폴더 (mail_folder)</span></div>
        ${folderHtml}
      </aside>
      <section class="pane mail-list-pane" aria-label="메일 목록">
        <header class="ch-header">
          <span class="ch-title">${folders.find(f => f.id === drawer.mailFolder)?.label || '메일'}</span>
          <span class="sb-pill tnum">${list.length}</span>
        </header>
        <div class="mail-list">${listHtml || '<div class="empty-state">메일 없음</div>'}</div>
      </section>
      <section class="pane mail-reader" aria-label="메일 본문 및 회신">
        ${readerHtml}
      </section>
    `;
  }

  /* ========================================================================
     Tab 5: Unified Search (Local SQLite FTS5 + Optional search_remote)
     ======================================================================== */
  function renderSearchTab(drawer, caps) {
    const canRemote = caps.has('search_remote');
    const remoteActive = canRemote && drawer.remoteSearchOn;
    const q = (drawer.searchQuery || '').trim();
    const qLower = q.toLowerCase();

    const results = [];
    // Local FTS5 index across channels
    if (drawer.searchFilter === 'all' || drawer.searchFilter === 'chat') {
      drawer.channels.forEach(c => {
        c.messages.forEach(m => {
          const hay = `${c.name} ${m.author} ${m.text} ${m.wsext ? m.wsext.title : ''}`.toLowerCase();
          if (!qLower || hay.includes(qLower)) {
            results.push({
              kind: 'chat',
              channelId: c.id,
              where: c.kind === 'channel' ? `#${c.name}` : `@${c.name}`,
              author: m.author,
              time: m.time,
              text: m.text,
              source: 'fts'
            });
          }
        });
      });
    }
    // Local FTS5 index across mail (when mail cap active)
    if (caps.has('mail') && (drawer.searchFilter === 'all' || drawer.searchFilter === 'mail')) {
      drawer.mails.forEach(m => {
        const hay = `${m.subject} ${m.from} ${m.body}`.toLowerCase();
        if (!qLower || hay.includes(qLower)) {
          results.push({
            kind: 'mail',
            mailId: m.id,
            where: `메일 · ${m.subject}`,
            author: m.fromShort,
            time: m.date,
            text: m.body.split('\n')[0],
            source: 'fts'
          });
        }
      });
    }
    // Remote archive results when search_remote enabled
    if (remoteActive && (drawer.searchFilter === 'all' || drawer.searchFilter === 'chat')) {
      const remoteFixtures = [
        { where: '#release-ops (아카이브)', author: '도윤', time: '2026-11-28', text: 'v0.54.1 윈도우 배포 파이프라인 스모크 테스트 로그 및 원격 아카이브 기록입니다.' },
        { where: '#design-review (아카이브)', author: '서연', time: '2026-11-25', text: 'Variant D 외곽 1px 스테이지 림과 보더리스 카드 톤 사다리 가이드 합의안입니다.' }
      ];
      remoteFixtures.forEach(rf => {
        if (!qLower || `${rf.where} ${rf.author} ${rf.text}`.toLowerCase().includes(qLower)) {
          results.push({ kind: 'remote', ...rf, source: 'remote' });
        }
      });
    }

    const highlight = text => {
      const safe = esc(text);
      if (!q) return safe;
      const re = new RegExp(`(${q.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')})`, 'gi');
      return safe.replace(re, '<mark class="hl">$1</mark>');
    };

    const remoteToggleHtml = canRemote
      ? `<button type="button" class="remote-toggle ${remoteActive ? 'on' : ''}" data-action="toggle-remote-search" data-tip="어댑터 원격 서버 아카이브 검색 병합 (search_remote)">
           ${ICONS.globe}
           <span>원격 검색 포함 (<code>search_remote</code>)</span>
           <span class="sw-track" aria-hidden="true"></span>
         </button>`
      : state.policy === 'disabled'
        ? `<button type="button" class="remote-toggle is-disabled" aria-disabled="true" data-tip="${esc(CAP_REASONS.search_remote)}">
             ${ICONS.globe}
             <span>원격 검색 포함 (미지원)</span>
             <span class="sw-track" aria-hidden="true"></span>
           </button>`
        : '';

    const cards = results.map(r => `
      <button type="button" class="sr-card" ${r.kind === 'chat' ? `data-jump-channel="${esc(r.channelId)}"` : r.kind === 'mail' ? `data-jump-mail="${esc(r.mailId)}"` : ''}>
        <div class="sr-top">
          <div class="sr-meta">
            <strong style="color:var(--wb-fg)">${esc(r.where)}</strong>
            <span>·</span>
            <span>${esc(r.author)}</span>
            <span class="tnum">${esc(r.time)}</span>
          </div>
          <span class="sr-src ${r.source}">${r.source === 'fts' ? '로컬 FTS5' : '원격 어댑터'}</span>
        </div>
        <div class="sr-snippet">${highlight(r.text)}</div>
      </button>
    `).join('');

    return `
      <section class="pane pane-full" aria-label="통합 검색">
        <div class="pane-toolbar">
          <div class="search-well">
            ${ICONS.search}
            <input type="text" id="unified-search" value="${esc(drawer.searchQuery)}" placeholder="메시지, 릴리즈, 스모크, 디자인 등으로 검색...">
          </div>
          <div class="filter-pills">
            <button type="button" class="fpill ${drawer.searchFilter === 'all' ? 'active' : ''}" data-search-filter="all">전체</button>
            <button type="button" class="fpill ${drawer.searchFilter === 'chat' ? 'active' : ''}" data-search-filter="chat">채팅</button>
            ${caps.has('mail') ? `<button type="button" class="fpill ${drawer.searchFilter === 'mail' ? 'active' : ''}" data-search-filter="mail">메일</button>` : ''}
          </div>
        </div>
        <div class="search-engine-bar">
          <span class="fts-badge">${ICONS.bolt}<span>로컬 SQLite FTS5 · 항상 활성 (${results.filter(r => r.source === 'fts').length}건)</span></span>
          ${remoteToggleHtml}
        </div>
        <div class="search-results">
          ${cards || '<div class="empty-state">검색 결과가 없습니다.</div>'}
        </div>
      </section>
    `;
  }

  /* ========================================================================
     Modals: Add Chat / Mail / Tracker Plugin, Marketplace, Capability Inspector
     ======================================================================== */
  function openModal(html) {
    elModalBox.innerHTML = html;
    elModalBg.hidden = false;
    const first = elModalBox.querySelector('input, select, button');
    if (first) first.focus();
  }

  function closeModal() {
    elModalBg.hidden = true;
    elModalBox.innerHTML = '';
  }

  function openAddPluginModal(kind) {
    closePopovers();
    if (kind === 'tracker') {
      openModal(`
        <div class="modal-hd">
          <h2 id="modal-title">새 Tracker 저장소 등록</h2>
          <button type="button" class="ibtn ibtn-sm" data-action="close-modal">${ICONS.close}</button>
        </div>
        <form class="modal-body" id="add-tracker-form">
          <div class="form-field">
            <label for="tk-name">드로어 라벨</label>
            <input class="well-input" id="tk-name" value="릴리즈 보드" required>
          </div>
          <div class="form-field">
            <label for="tk-repo">저장소 / 보드 경로</label>
            <input class="well-input" id="tk-repo" value="org/release-tracker · main" required>
          </div>
          <div class="modal-foot" style="margin:6px -14px -14px">
            <button type="button" class="btn-ghost" data-action="close-modal">취소</button>
            <button type="submit" class="btn-primary">저장소 추가</button>
          </div>
        </form>
      `);
      return;
    }

    if (kind === 'marketplace') {
      openModal(`
        <div class="modal-hd">
          <h2 id="modal-title">플러그인 마켓플레이스 (Settings → Extensions)</h2>
          <button type="button" class="ibtn ibtn-sm" data-action="close-modal">${ICONS.close}</button>
        </div>
        <div class="modal-body">
          <div style="font-size:12px;color:var(--wb-muted-fg)">로컬에 설치된 채팅·메일·트래커 어댑터 목록입니다.</div>
          ${[
            { name: '표준 웹소켓 메신저 어댑터', ver: 'v1.4.2', caps: 'Lv.3 (chat, org_tree, threads, wsext)' },
            { name: '오픈소스 팀 채팅 어댑터', ver: 'v0.9.5', caps: 'Lv.2 (chat, threads, reactions, attachments)' },
            { name: '사내 메일·채팅 브리지', ver: 'v2.1.0', caps: 'Lv.4 (chat + mail 통합)' },
            { name: '경량 알림 브리지', ver: 'v1.0.1', caps: 'Lv.1 (chat, channels, dm, send)' }
          ].map(p => `
            <div style="padding:10px 12px;border-radius:9px;background:var(--wb-well);display:flex;justify-content:space-between;align-items:center;gap:8px">
              <div>
                <div style="font-weight:700;font-size:12.5px">${p.name} <span style="color:var(--wb-dim-fg);font-weight:500">${p.ver}</span></div>
                <div style="font-size:11px;color:var(--wb-muted-fg);margin-top:2px">${p.caps}</div>
              </div>
              <span class="dr-pill ok">설치됨</span>
            </div>
          `).join('')}
        </div>
        <div class="modal-foot">
          <button type="button" class="btn-primary" data-action="close-modal">닫기</button>
        </div>
      `);
      return;
    }

    const isMail = kind === 'mail';
    const defaultLabel = isMail ? '고객지원 메일' : '오픈소스 채팅';
    const defaultLevel = isMail ? 4 : 2;
    const defaultAccent = isMail ? 'amber' : 'teal';

    openModal(`
      <div class="modal-hd">
        <h2 id="modal-title">${isMail ? '새 메일 어댑터 드로어 추가' : '새 채팅 플러그인 드로어 추가'}</h2>
        <button type="button" class="ibtn ibtn-sm" data-action="close-modal">${ICONS.close}</button>
      </div>
      <form class="modal-body" id="add-chat-form" data-kind="${esc(kind)}">
        <div class="form-field">
          <label for="pl-adapter">설치된 어댑터 선택</label>
          <select class="well-select" id="pl-adapter">
            <option value="오픈소스 팀 채팅 어댑터 v0.9" ${!isMail ? 'selected' : ''}>오픈소스 팀 채팅 어댑터 v0.9</option>
            <option value="표준 웹소켓 메신저 v1.4">표준 웹소켓 메신저 v1.4</option>
            <option value="사내 메일·채팅 브리지 v2.1" ${isMail ? 'selected' : ''}>사내 메일·채팅 브리지 v2.1</option>
            <option value="IMAP/SMTP 메일 어댑터 v1.2">IMAP/SMTP 메일 어댑터 v1.2</option>
          </select>
        </div>
        <div class="form-field">
          <label for="pl-label">상단 드로어 라벨 (사용자 지정)</label>
          <input class="well-input" id="pl-label" value="${esc(defaultLabel)}" maxlength="20" required>
        </div>
        <div class="form-field">
          <label>아이콘 강조 색상</label>
          <div class="swatch-row" id="pl-swatches">
            ${Object.entries(ACCENTS).map(([key, val]) => `
              <button type="button" class="swatch-btn ${key === defaultAccent ? 'active' : ''}" data-swatch="${key}" style="background:${val.bg};color:${val.fg}" title="${val.label}">
                ${isMail ? ICONS.mail : ICONS.chat}
              </button>
            `).join('')}
          </div>
          <input type="hidden" id="pl-accent" value="${defaultAccent}">
        </div>
        <div class="form-field">
          <label for="pl-level">Capability 프리셋</label>
          <select class="well-select" id="pl-level">
            <option value="1" ${defaultLevel === 1 ? 'selected' : ''}>Lv.1 기본 채팅 (chat, channels, dm, send)</option>
            <option value="2" ${defaultLevel === 2 ? 'selected' : ''}>Lv.2 표준 메신저 (주소록, 스레드, 인용, 리액션, wsext)</option>
            <option value="3" ${defaultLevel === 3 ? 'selected' : ''}>Lv.3 풀 기능 + 조직도 · 초안 승인</option>
            <option value="4" ${defaultLevel === 4 ? 'selected' : ''}>Lv.4 채팅 + 메일 통합</option>
          </select>
        </div>
        <div class="modal-foot" style="margin:6px -14px -14px">
          <button type="button" class="btn-ghost" data-action="close-modal">취소</button>
          <button type="submit" class="btn-primary">${ICONS.plus}<span>추가하고 열기</span></button>
        </div>
      </form>
    `);
  }

  function openCapabilitiesModal(drawer) {
    const caps = getCaps(drawer);
    const lvl = CAP_LEVELS[drawer.level];
    openModal(`
      <div class="modal-hd">
        <h2 id="modal-title">${esc(drawer.label)} · Capability 명세</h2>
        <button type="button" class="ibtn ibtn-sm" data-action="close-modal">${ICONS.close}</button>
      </div>
      <div class="modal-body">
        <div style="font-size:12px;color:var(--wb-muted-fg)">
          어댑터: <strong style="color:var(--wb-fg)">${esc(drawer.adapter)}</strong> · 프리셋: <strong style="color:var(--wb-primary)">${esc(lvl.name)}</strong>
        </div>
        <div class="cap-chip-grid">
          ${ALL_CAPS.map(c => `<span class="cap-tag ${caps.has(c) ? 'on' : 'off'}">${esc(c)}</span>`).join('')}
        </div>
      </div>
      <div class="modal-foot">
        <button type="button" class="btn-primary" data-action="close-modal">확인</button>
      </div>
    `);
  }

  /* ========================================================================
     Hold-to-Confirm (1.5s) for Destructive Drawer Removal (dashboard-style.md §3)
     ======================================================================== */
  let holdTimer = null;
  function attachHoldConfirm(btn, onConfirm) {
    const start = () => {
      btn.classList.add('holding');
      clearTimeout(holdTimer);
      holdTimer = setTimeout(() => {
        btn.classList.remove('holding');
        onConfirm();
      }, 1500);
    };
    const cancel = () => {
      clearTimeout(holdTimer);
      btn.classList.remove('holding');
    };
    btn.addEventListener('pointerdown', start);
    btn.addEventListener('pointerup', cancel);
    btn.addEventListener('pointerleave', cancel);
    btn.addEventListener('pointercancel', cancel);
  }

  /* ========================================================================
     Full Render Orchestrator
     ======================================================================== */
  function render() {
    renderHandles();
    renderDrawer();
    syncControlBar();
  }

  /* ========================================================================
     Event Delegation
     ======================================================================== */
  // Mockup Preview Control Strip
  $('#level-presets').addEventListener('click', e => {
    const btn = e.target.closest('[data-level]');
    if (!btn) return;
    const lvl = Number(btn.dataset.level);
    let target = getActiveDrawer();
    if (!target || target.kind === 'tracker') {
      target = state.drawers.find(d => d.kind !== 'tracker');
      if (target) state.openDrawerId = target.id;
    }
    if (target) {
      target.level = lvl;
      render();
      showToast(`${target.label}: ${CAP_LEVELS[lvl].name} 적용됨`);
    }
  });

  $('#policy-toggle').addEventListener('click', e => {
    const btn = e.target.closest('[data-policy]');
    if (!btn) return;
    state.policy = btn.dataset.policy;
    render();
    showToast(`미지원 기능 정책: ${state.policy === 'hide' ? '숨김 (Hide)' : '비활성 플레이스홀더 (Disabled + Tooltip)'}`);
  });

  // Top-Right Drawer Handles & '+' Button
  elHandles.addEventListener('click', e => {
    const addBtn = e.target.closest('[data-action="open-add-menu"]');
    if (addBtn) {
      e.stopPropagation();
      const willOpen = elAddPop.hidden;
      closePopovers();
      if (willOpen) {
        const r = addBtn.getBoundingClientRect();
        elAddPop.hidden = false;
        addBtn.classList.add('open');
        const pw = elAddPop.offsetWidth || 270;
        elAddPop.style.top = `${Math.round(r.bottom + 6)}px`;
        elAddPop.style.left = `${Math.max(8, Math.round(r.right - pw))}px`;
      }
      return;
    }

    const hBtn = e.target.closest('[data-handle-id]');
    if (hBtn) {
      const id = hBtn.dataset.handleId;
      state.openDrawerId = state.openDrawerId === id ? null : id;
      closePopovers();
      render();
    }
  });

  // '+' Popover Menu Actions
  elAddPop.addEventListener('click', e => {
    const item = e.target.closest('[data-add-kind]');
    if (!item) return;
    openAddPluginModal(item.dataset.addKind);
  });

  // Modal Interactions
  elModalBg.addEventListener('click', e => {
    if (e.target === elModalBg || e.target.closest('[data-action="close-modal"]')) {
      closeModal();
      return;
    }
    const sw = e.target.closest('[data-swatch]');
    if (sw) {
      elModalBox.querySelectorAll('.swatch-btn').forEach(b => b.classList.remove('active'));
      sw.classList.add('active');
      const hidden = $('#pl-accent', elModalBox);
      if (hidden) hidden.value = sw.dataset.swatch;
    }
  });

  elModalBg.addEventListener('submit', e => {
    e.preventDefault();
    if (e.target.id === 'add-tracker-form') {
      const label = $('#tk-name', elModalBox).value.trim() || '새 보드';
      const repo = $('#tk-repo', elModalBox).value.trim() || 'workspace/board';
      const newId = 'dr-tk-' + Date.now();
      state.drawers.push({
        id: newId,
        kind: 'tracker',
        label,
        icon: 'tracker',
        accent: 'green',
        badge: 2,
        repo,
        items: [
          { id: 'NEW-01', title: '신규 연결 저장소 초기 동기화 완료', status: '완료', tone: 'ok', assignee: '민수' },
          { id: 'NEW-02', title: '릴리즈 브랜치 자동 검증 연동', status: '진행 중', tone: 'primary', assignee: '지훈' }
        ]
      });
      state.openDrawerId = newId;
      closeModal();
      render();
      showToast(`Tracker 저장소 "${label}" 추가됨`);
      return;
    }

    if (e.target.id === 'add-chat-form') {
      const kind = e.target.dataset.kind;
      const adapter = $('#pl-adapter', elModalBox).value;
      const label = $('#pl-label', elModalBox).value.trim() || '새 채팅';
      const accent = $('#pl-accent', elModalBox).value || 'blue';
      const level = Number($('#pl-level', elModalBox).value) || 2;
      const newId = 'dr-ext-' + Date.now();
      state.drawers.push({
        id: newId,
        kind: kind === 'mail' ? 'mail' : 'chat',
        label,
        adapter,
        icon: kind === 'mail' ? 'mail' : 'chat',
        accent,
        level,
        connected: true,
        workspace: label,
        activeTab: kind === 'mail' && level === 4 ? 'mail' : 'chat',
        activeChannelId: 'ch-release',
        openThreadMsgId: null,
        showPinned: false,
        quoteReply: null,
        attachments: [],
        composerDraft: '',
        editingLabel: false,
        remoteSearchOn: true,
        searchQuery: '',
        searchFilter: 'all',
        dirQuery: '',
        dirFilter: 'all',
        selectedOrgPersonId: 'minsu',
        mailFolder: 'inbox',
        selectedMailId: 'm1',
        mailComposeMode: false,
        mailComposeTo: '',
        mailComposeCc: '',
        mailComposeSubject: '',
        agentDraft: {
          status: 'pending',
          channelId: 'ch-release',
          tool: 'ws/ext.chat.propose_message',
          text: `${label} 채널 연동이 정상적으로 완료되었습니다. 공유할 이슈가 있으면 편하게 남겨주세요.`
        },
        channels: createInitialChannels(),
        mails: createInitialMails()
      });
      state.openDrawerId = newId;
      closeModal();
      render();
      showToast(`"${label}" 드로어가 상단 바에 추가되었습니다`);
    }
  });

  // Main Drawer Sheet Event Delegation
  elSheet.addEventListener('click', e => {
    const active = getActiveDrawer();
    if (!active) return;

    // Switch drawer button (from Tracker preview)
    const swDr = e.target.closest('[data-switch-drawer]');
    if (swDr) {
      state.openDrawerId = swDr.dataset.switchDrawer;
      render();
      return;
    }

    // Close / Fold drawer
    if (e.target.closest('[data-action="close-drawer"]')) {
      state.openDrawerId = null;
      closePopovers();
      render();
      return;
    }

    if (active.kind === 'tracker') return;

    // Rename drawer label
    if (e.target.closest('[data-action="start-rename"]')) {
      active.editingLabel = true;
      render();
      return;
    }

    // Inspect capabilities
    if (e.target.closest('[data-action="inspect-caps"]')) {
      openCapabilitiesModal(active);
      return;
    }

    // Drawer overflow menu
    const menuBtn = e.target.closest('[data-action="drawer-menu"]');
    if (menuBtn) {
      e.stopPropagation();
      const willOpen = elDrawerMenu.hidden;
      closePopovers();
      if (willOpen) {
        const canRemove = state.drawers.length > 1;
        elDrawerMenu.innerHTML = `
          <div class="ws-pop-lbl">${esc(active.label)} 설정</div>
          <button type="button" class="ws-pop-item" data-dm-act="rename"><span class="ws-pop-txt"><strong>드로어 이름 변경</strong><small>상단 필 라벨을 즉시 수정</small></span></button>
          <button type="button" class="ws-pop-item" data-dm-act="sync"><span class="ws-pop-txt"><strong>어댑터 연결 다시 동기화</strong><small>로컬 FTS5 캐시 갱신</small></span></button>
          <button type="button" class="ws-pop-item" data-dm-act="caps"><span class="ws-pop-txt"><strong>지원 Capability 명세 보기</strong><small>${CAP_LEVELS[active.level].name}</small></span></button>
          ${canRemove ? `
            <div class="ws-pop-div"></div>
            <button type="button" class="ws-pop-item danger d-hold-btn" id="hold-remove-drawer">
              <span class="ws-pop-txt"><strong>이 드로어 제거 (1.5초 길게 누르기)</strong><small>상단 바에서 플러그인 인스턴스 제거</small></span>
            </button>
          ` : ''}
        `;
        const r = menuBtn.getBoundingClientRect();
        elDrawerMenu.hidden = false;
        const pw = elDrawerMenu.offsetWidth || 268;
        elDrawerMenu.style.top = `${Math.round(r.bottom + 6)}px`;
        elDrawerMenu.style.left = `${Math.max(8, Math.round(r.right - pw))}px`;

        const holdBtn = $('#hold-remove-drawer', elDrawerMenu);
        if (holdBtn) {
          attachHoldConfirm(holdBtn, () => {
            const removed = active.label;
            state.drawers = state.drawers.filter(d => d.id !== active.id);
            state.openDrawerId = state.drawers[0]?.id || null;
            closePopovers();
            render();
            showToast(`"${removed}" 드로어가 제거되었습니다`);
          });
        }
      }
      return;
    }

    // Nav rail tab switch
    const navBtn = e.target.closest('[data-nav-tab]');
    if (navBtn) {
      active.activeTab = navBtn.dataset.navTab;
      render();
      return;
    }

    // Channel / DM selection
    const chBtn = e.target.closest('[data-select-channel]');
    if (chBtn) {
      active.activeChannelId = chBtn.dataset.selectChannel;
      const ch = active.channels.find(c => c.id === active.activeChannelId);
      if (ch) {
        ch.unread = 0;
        ch.mentions = 0;
      }
      active.openThreadMsgId = null;
      active.quoteReply = null;
      render();
      return;
    }

    // Workspace switcher toggle
    if (e.target.closest('[data-action="toggle-workspace"]')) {
      active.workspace = active.workspace === '팀 워크스페이스' ? '릴리즈 TF 워크스페이스' : '팀 워크스페이스';
      render();
      showToast(`워크스페이스 전환: ${active.workspace}`);
      return;
    }

    const ch = active.channels.find(c => c.id === active.activeChannelId);

    // Channel AI Read Opt-In Toggle
    if (e.target.closest('[data-action="toggle-opt-in"]') && ch) {
      ch.agentReadOptIn = !ch.agentReadOptIn;
      render();
      showToast(`#${ch.name} AI 읽기 허용: ${ch.agentReadOptIn ? 'ON (에이전트 맥락 읽기 허용)' : 'OFF (에이전트 접근 차단)'}`);
      return;
    }

    // Toggle Pinned strip
    if (e.target.closest('[data-action="toggle-pin-strip"]')) {
      active.showPinned = !active.showPinned;
      render();
      return;
    }

    // Jump to channel search
    if (e.target.closest('[data-action="search-in-channel"]') && ch) {
      active.activeTab = 'search';
      active.searchFilter = 'chat';
      active.searchQuery = '';
      render();
      const inp = $('#unified-search', elSheet);
      if (inp) inp.focus();
      return;
    }

    // Toggle <wsext:.../> card vs plain-text fallback
    const wsextBtn = e.target.closest('[data-toggle-wsext]');
    if (wsextBtn && ch) {
      const m = ch.messages.find(x => x.id === wsextBtn.dataset.toggleWsext);
      if (m) {
        m.showFallback = !m.showFallback;
        render();
      }
      return;
    }

    // Toggle existing reaction chip
    const rChip = e.target.closest('[data-react-msg]');
    if (rChip && ch) {
      const m = ch.messages.find(x => x.id === rChip.dataset.reactMsg);
      const r = m && m.reactions[Number(rChip.dataset.reactIdx)];
      if (r) {
        r.mine = !r.mine;
        r.count += r.mine ? 1 : -1;
        if (r.count <= 0) m.reactions.splice(Number(rChip.dataset.reactIdx), 1);
        render();
      }
      return;
    }

    // Quick add reaction
    const qReact = e.target.closest('[data-quick-react]');
    if (qReact && ch) {
      const m = ch.messages.find(x => x.id === qReact.dataset.quickReact);
      if (m) {
        m.reactions = m.reactions || [];
        const found = m.reactions.find(r => r.emoji === '👍');
        if (found) {
          if (!found.mine) { found.mine = true; found.count += 1; }
        } else {
          m.reactions.push({ emoji: '👍', count: 1, mine: true });
        }
        render();
      }
      return;
    }

    // Open thread pane
    const thBtn = e.target.closest('[data-open-thread]');
    if (thBtn && ch) {
      const msgId = thBtn.dataset.openThread;
      const m = ch.messages.find(x => x.id === msgId);
      if (m) {
        m.thread = m.thread || [];
        active.openThreadMsgId = msgId;
        render();
      }
      return;
    }

    // Close thread pane
    if (e.target.closest('[data-action="close-thread"]')) {
      active.openThreadMsgId = null;
      render();
      return;
    }

    // Quote reply
    const qtBtn = e.target.closest('[data-quote-msg]');
    if (qtBtn && ch) {
      const m = ch.messages.find(x => x.id === qtBtn.dataset.quoteMsg);
      if (m) {
        active.quoteReply = { msgId: m.id, author: m.author, time: m.time, excerpt: m.text.slice(0, 64) };
        render();
        const comp = $('#chat-composer', elSheet);
        if (comp) comp.focus();
      }
      return;
    }

    if (e.target.closest('[data-action="clear-quote"]')) {
      active.quoteReply = null;
      render();
      return;
    }

    // Pin message
    const pinMsgBtn = e.target.closest('[data-pin-msg]');
    if (pinMsgBtn && ch) {
      ch.pinnedId = pinMsgBtn.dataset.pinMsg;
      active.showPinned = true;
      render();
      showToast('메시지가 채널 상단에 고정되었습니다');
      return;
    }

    // Edit own message
    const editMsgBtn = e.target.closest('[data-edit-msg]');
    if (editMsgBtn && ch) {
      const m = ch.messages.find(x => x.id === editMsgBtn.dataset.editMsg);
      if (m) {
        m.text = m.text.endsWith(' (확인 완료)') ? m.text.replace(' (확인 완료)', '') : m.text + ' (확인 완료)';
        m.edited = true;
        render();
        showToast('메시지가 수정되었습니다');
      }
      return;
    }

    // Delete own message
    const delMsgBtn = e.target.closest('[data-delete-msg]');
    if (delMsgBtn && ch) {
      ch.messages = ch.messages.filter(x => x.id !== delMsgBtn.dataset.deleteMsg);
      render();
      showToast('메시지가 삭제되었습니다');
      return;
    }

    // Agent Draft 1-Click Approval Actions
    if (e.target.closest('[data-action="draft-approve"]') && ch) {
      ch.messages.push({
        id: 'm-' + Date.now(),
        authorId: 'me',
        author: '나',
        role: 'Lead',
        av: 'av-me',
        time: nowTime(),
        readCount: 1,
        mine: true,
        approvedDraft: true,
        text: active.agentDraft.text,
        reactions: []
      });
      active.agentDraft.status = 'approved';
      render();
      const tl = $('#chat-timeline', elSheet);
      if (tl) tl.scrollTop = tl.scrollHeight;
      showToast('에이전트 초안을 1-클릭 승인 발송했습니다');
      return;
    }

    if (e.target.closest('[data-action="draft-load"]')) {
      active.composerDraft = active.agentDraft.text;
      active.agentDraft.status = 'loaded';
      render();
      const comp = $('#chat-composer', elSheet);
      if (comp) {
        comp.focus();
        comp.setSelectionRange(comp.value.length, comp.value.length);
      }
      showToast('초안을 편집기로 불러왔습니다');
      return;
    }

    if (e.target.closest('[data-action="draft-reject"]')) {
      active.agentDraft.status = 'rejected';
      render();
      showToast('에이전트 초안 제안을 거절했습니다');
      return;
    }

    if (e.target.closest('[data-action="reset-draft"]')) {
      active.agentDraft.status = 'pending';
      render();
      return;
    }

    // Composer helpers
    if (e.target.closest('[data-action="add-mock-attach"]')) {
      if (!active.attachments.includes('release-checklist.md')) {
        active.attachments.push('release-checklist.md');
        render();
      }
      return;
    }

    const rmAtt = e.target.closest('[data-remove-attach]');
    if (rmAtt) {
      active.attachments.splice(Number(rmAtt.dataset.removeAttach), 1);
      render();
      return;
    }

    if (e.target.closest('[data-action="insert-emoji"]')) {
      active.composerDraft = (active.composerDraft || '') + ' 👍';
      render();
      const comp = $('#chat-composer', elSheet);
      if (comp) comp.focus();
      return;
    }

    if (e.target.closest('[data-action="insert-mention"]')) {
      active.composerDraft = (active.composerDraft || '') + '@서연 ';
      render();
      const comp = $('#chat-composer', elSheet);
      if (comp) comp.focus();
      return;
    }

    if (e.target.closest('[data-action="send-chat"]')) {
      sendChatMessage(active);
      return;
    }

    if (e.target.closest('[data-action="send-thread"]')) {
      sendThreadReply(active);
      return;
    }

    // Directory filters & Open DM
    const dirF = e.target.closest('[data-dir-filter]');
    if (dirF) {
      active.dirFilter = dirF.dataset.dirFilter;
      render();
      return;
    }

    const openDmBtn = e.target.closest('[data-open-dm]');
    if (openDmBtn) {
      const pid = openDmBtn.dataset.openDm;
      const person = PEOPLE.find(p => p.id === pid);
      if (person) {
        let dm = active.channels.find(c => c.kind === 'dm' && c.personId === pid);
        if (!dm) {
          dm = {
            id: 'dm-' + pid,
            kind: 'dm',
            personId: pid,
            name: person.name,
            role: person.role,
            topic: `${person.role} · ${person.dept}`,
            unread: 0,
            mentions: 0,
            agentReadOptIn: false,
            messages: [
              { id: 'init-' + Date.now(), authorId: pid, author: person.name, role: person.role.split(' ')[0], av: person.av, time: nowTime(), text: `안녕하세요! ${person.name}입니다. 편하게 말씀해 주세요.`, reactions: [] }
            ]
          };
          active.channels.push(dm);
        }
        active.activeChannelId = dm.id;
        active.activeTab = 'chat';
        render();
        showToast(`${person.name}님과의 DM 세션을 열었습니다`);
      }
      return;
    }

    // Org tree interactions
    const toggleOrg = e.target.closest('[data-toggle-org]');
    if (toggleOrg) {
      const oid = toggleOrg.dataset.toggleOrg;
      ORG_TREE.forEach(r => {
        if (r.id === oid) r.open = !r.open;
        r.teams.forEach(t => { if (t.id === oid) t.open = !t.open; });
      });
      render();
      return;
    }

    const orgPerson = e.target.closest('[data-org-person]');
    if (orgPerson) {
      active.selectedOrgPersonId = orgPerson.dataset.orgPerson;
      render();
      return;
    }

    const composeTo = e.target.closest('[data-compose-mail-to]');
    if (composeTo) {
      active.activeTab = 'mail';
      active.mailComposeMode = true;
      active.mailComposeTo = composeTo.dataset.composeMailTo;
      active.mailComposeCc = '';
      active.mailComposeSubject = '';
      render();
      return;
    }

    // Mail interactions
    const mailF = e.target.closest('[data-mail-folder]');
    if (mailF) {
      active.mailFolder = mailF.dataset.mailFolder;
      active.mailComposeMode = false;
      render();
      return;
    }

    const mailSel = e.target.closest('[data-select-mail]');
    if (mailSel) {
      active.selectedMailId = mailSel.dataset.selectMail;
      active.mailComposeMode = false;
      const m = active.mails.find(x => x.id === active.selectedMailId);
      if (m) m.unread = false;
      render();
      return;
    }

    const starBtn = e.target.closest('[data-star-mail]');
    if (starBtn) {
      const m = active.mails.find(x => x.id === starBtn.dataset.starMail);
      if (m) {
        m.starred = !m.starred;
        render();
      }
      return;
    }

    if (e.target.closest('[data-action="start-mail-compose"]')) {
      active.mailComposeMode = true;
      active.mailComposeTo = '';
      active.mailComposeCc = '';
      active.mailComposeSubject = '';
      render();
      return;
    }

    if (e.target.closest('[data-action="cancel-mail-compose"]')) {
      active.mailComposeMode = false;
      render();
      return;
    }

    if (e.target.closest('[data-action="send-new-mail"]')) {
      const to = ($('#mc-to', elSheet)?.value || '').trim();
      const cc = ($('#mc-cc', elSheet)?.value || '').trim();
      const subj = ($('#mc-subj', elSheet)?.value || '').trim() || '(제목 없음)';
      const body = ($('#mc-body', elSheet)?.value || '').trim();
      if (!to || !body) {
        showToast('받는 사람(To)과 본문을 입력해 주세요');
        return;
      }
      const newMail = {
        id: 'm-' + Date.now(),
        folder: 'sent',
        unread: false,
        starred: false,
        from: '나 <me@example.dev>',
        fromShort: '나',
        to: to.split(',').map(s => s.trim()).filter(Boolean),
        cc: cc ? cc.split(',').map(s => s.trim()).filter(Boolean) : [],
        subject: subj,
        date: nowTime(),
        attachment: '',
        body
      };
      active.mails.unshift(newMail);
      active.mailComposeMode = false;
      active.mailFolder = 'sent';
      active.selectedMailId = newMail.id;
      render();
      showToast('메일이 발송되어 보낸편지함에 저장되었습니다');
      return;
    }

    if (e.target.closest('[data-action="send-mail-reply"]')) {
      const to = ($('#mr-to', elSheet)?.value || '').trim();
      const cc = ($('#mr-cc', elSheet)?.value || '').trim();
      const subj = ($('#mr-subj', elSheet)?.value || '').trim();
      const body = ($('#mr-body', elSheet)?.value || '').trim();
      if (!body) {
        showToast('회신 내용을 입력해 주세요');
        return;
      }
      const reply = {
        id: 'm-' + Date.now(),
        folder: 'sent',
        unread: false,
        starred: false,
        from: '나 <me@example.dev>',
        fromShort: '나',
        to: [to],
        cc: cc ? cc.split(',').map(s => s.trim()).filter(Boolean) : [],
        subject: subj,
        date: nowTime(),
        attachment: '',
        body
      };
      active.mails.unshift(reply);
      active.mailFolder = 'sent';
      active.selectedMailId = reply.id;
      render();
      showToast('회신 메일이 발송되었습니다');
      return;
    }

    // Search interactions
    const sfBtn = e.target.closest('[data-search-filter]');
    if (sfBtn) {
      active.searchFilter = sfBtn.dataset.searchFilter;
      render();
      return;
    }

    if (e.target.closest('[data-action="toggle-remote-search"]')) {
      active.remoteSearchOn = !active.remoteSearchOn;
      render();
      return;
    }

    const jumpCh = e.target.closest('[data-jump-channel]');
    if (jumpCh) {
      active.activeChannelId = jumpCh.dataset.jumpChannel;
      active.activeTab = 'chat';
      render();
      return;
    }

    const jumpMail = e.target.closest('[data-jump-mail]');
    if (jumpMail) {
      active.selectedMailId = jumpMail.dataset.jumpMail;
      active.activeTab = 'mail';
      active.mailComposeMode = false;
      render();
      return;
    }
  });

  // Overflow Menu Actions
  elDrawerMenu.addEventListener('click', e => {
    const active = getActiveDrawer();
    const btn = e.target.closest('[data-dm-act]');
    if (!btn || !active) return;
    const act = btn.dataset.dmAct;
    closePopovers();
    if (act === 'rename') {
      active.editingLabel = true;
      render();
    } else if (act === 'sync') {
      showToast(`${active.label}: 어댑터 및 로컬 FTS5 동기화 완료`);
    } else if (act === 'caps') {
      openCapabilitiesModal(active);
    }
  });

  // Live Input Handlers (Composer, Inline Rename, Search inputs)
  elSheet.addEventListener('input', e => {
    const active = getActiveDrawer();
    if (!active) return;
    if (e.target.id === 'chat-composer') {
      active.composerDraft = e.target.value;
    } else if (e.target.id === 'dir-search') {
      active.dirQuery = e.target.value;
      const pos = e.target.selectionStart;
      render();
      const inp = $('#dir-search', elSheet);
      if (inp) { inp.focus(); inp.setSelectionRange(pos, pos); }
    } else if (e.target.id === 'unified-search') {
      active.searchQuery = e.target.value;
      const pos = e.target.selectionStart;
      render();
      const inp = $('#unified-search', elSheet);
      if (inp) { inp.focus(); inp.setSelectionRange(pos, pos); }
    }
  });

  elSheet.addEventListener('keydown', e => {
    const active = getActiveDrawer();
    if (!active) return;

    if (e.target.id === 'dr-label-edit') {
      if (e.key === 'Enter') {
        const next = e.target.value.trim();
        if (next) active.label = next;
        active.editingLabel = false;
        render();
      } else if (e.key === 'Escape') {
        active.editingLabel = false;
        render();
      }
      return;
    }

    if (e.target.id === 'chat-composer' && e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault();
      sendChatMessage(active);
      return;
    }

    if (e.target.id === 'thread-composer' && e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault();
      sendThreadReply(active);
    }
  });

  elSheet.addEventListener('focusout', e => {
    const active = getActiveDrawer();
    if (active && e.target.id === 'dr-label-edit') {
      const next = e.target.value.trim();
      if (next) active.label = next;
      active.editingLabel = false;
      render();
    }
  });

  function sendChatMessage(drawer) {
    const comp = $('#chat-composer', elSheet);
    const text = (comp ? comp.value : drawer.composerDraft || '').trim();
    if (!text && !drawer.attachments.length) return;
    const ch = drawer.channels.find(c => c.id === drawer.activeChannelId);
    if (!ch) return;

    ch.messages.push({
      id: 'm-' + Date.now(),
      authorId: 'me',
      author: '나',
      role: 'Lead',
      av: 'av-me',
      time: nowTime(),
      readCount: 1,
      mine: true,
      quote: drawer.quoteReply ? { ...drawer.quoteReply } : null,
      attachments: drawer.attachments.length ? [...drawer.attachments] : [],
      text: text || '(첨부 파일 전송)',
      reactions: []
    });

    drawer.composerDraft = '';
    drawer.quoteReply = null;
    drawer.attachments = [];
    render();
    const tl = $('#chat-timeline', elSheet);
    if (tl) tl.scrollTop = tl.scrollHeight;
  }

  function sendThreadReply(drawer) {
    const comp = $('#thread-composer', elSheet);
    const bcast = $('#thread-broadcast', elSheet);
    const text = (comp ? comp.value : '').trim();
    if (!text) return;
    const ch = drawer.channels.find(c => c.id === drawer.activeChannelId);
    const root = ch && ch.messages.find(m => m.id === drawer.openThreadMsgId);
    if (!root) return;

    root.thread = root.thread || [];
    root.thread.push({
      id: 'tr-' + Date.now(),
      author: '나',
      role: 'Lead',
      av: 'av-me',
      time: nowTime(),
      text
    });

    if (bcast && bcast.checked) {
      ch.messages.push({
        id: 'mb-' + Date.now(),
        authorId: 'me',
        author: '나',
        role: 'Lead',
        av: 'av-me',
        time: nowTime(),
        readCount: 1,
        mine: true,
        fromThreadBroadcast: true,
        quote: { msgId: root.id, author: root.author, time: root.time, excerpt: root.text.slice(0, 56) },
        text,
        reactions: []
      });
    }

    render();
    const sc = $('#thread-scroll', elSheet);
    if (sc) sc.scrollTop = sc.scrollHeight;
    if (bcast && bcast.checked) {
      showToast('스레드 답글이 채널에도 함께 전송되었습니다 (thread_broadcast)');
    }
  }

  // Initial mount
  render();
})();
