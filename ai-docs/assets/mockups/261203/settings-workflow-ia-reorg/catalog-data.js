(function (root) {
  "use strict";

  var groups = [
    {
      id: "workflow",
      label: "워크플로",
      items: ["workflow", "execution", "compaction", "review", "prompts"]
    },
    {
      id: "agents-models",
      label: "에이전트 · 모델",
      items: ["agents", "tier_routing"]
    },
    {
      id: "account-auth",
      label: "계정 · 음성",
      items: ["account", "voice"]
    },
    {
      id: "companion",
      label: "컴패니언",
      items: ["companion", "companion_avatars", "companion_soul"]
    },
    {
      id: "system-adapters",
      label: "시스템 · 어댑터",
      items: ["hosted", "adapters"]
    }
  ];

  var sections = {
    workflow: {
      id: "workflow",
      group: "workflow",
      navLabel: "기본 · 화이트보드",
      title: "기본 · 화이트보드",
      note: "기본 대화 언어 · 부트스트랩 알림 · 화이트보드 및 트래커 기록",
      machine: false,
      showSyncCard: true,
      subgroups: [
        { id: "basic", label: "기본" },
        { id: "whiteboard", label: "화이트보드" }
      ]
    },
    execution: {
      id: "execution",
      group: "workflow",
      navLabel: "실행 · 워크트리",
      title: "실행 · 워크트리",
      note: "워커 워크트리 풀 · 실행 프로필 · 병합 파일 크기 가드",
      machine: false,
      subgroups: [
        { id: "worktree", label: "워크트리" },
        { id: "merge-guard", label: "머지 크기 가드" }
      ]
    },
    compaction: {
      id: "compaction",
      group: "workflow",
      navLabel: "컴팩션",
      title: "컴팩션",
      note: "리드·워커 컨텍스트 컴팩션 방식 및 권고·강제 임계치",
      machine: false,
      subgroups: [
        { id: "compaction-main", label: "" }
      ]
    },
    review: {
      id: "review",
      group: "workflow",
      navLabel: "리뷰 · 티켓",
      title: "리뷰 · 티켓",
      note: "코드 리뷰 깊이 · 워터마크 병합 차단 · 티켓 ready/ 승격 게이트",
      machine: false,
      subgroups: [
        { id: "review-policy", label: "리뷰" },
        { id: "ticket-policy", label: "티켓" }
      ]
    },
    prompts: {
      id: "prompts",
      group: "workflow",
      navLabel: "프롬프트",
      title: "프롬프트",
      note: "지점과 하네스별 플레이북 텍스트 및 사용자 선호 슬롯",
      machine: false,
      subgroups: [
        { id: "prompts-main", label: "" }
      ]
    },
    agents: {
      id: "agents",
      group: "agents-models",
      navLabel: "에이전트 · 티어",
      title: "에이전트 · 티어",
      note: "하네스 티어 매트릭스 · 위임 · 워커 감독 · Werk 웹 검색",
      machine: false,
      subgroups: [
        { id: "agents-matrix", label: "" },
        { id: "delegation", label: "위임 · 수명주기" },
        { id: "supervisor", label: "워커 감독" },
        { id: "werk-search", label: "Werk 웹 검색" }
      ]
    },
    tier_routing: {
      id: "tier_routing",
      group: "agents-models",
      navLabel: "티어 라우팅",
      title: "티어 라우팅",
      note: "사용자 티어 이름·번들과 리드의 티어 선택 기준",
      machine: false,
      subgroups: [
        { id: "tier-routing-main", label: "" }
      ]
    },
    account: {
      id: "account",
      group: "account-auth",
      navLabel: "계정",
      title: "계정",
      note: "프로바이더 자격 증명과 로컬 엔드포인트 · 이 컴퓨터의 모든 프로젝트와 세션에 적용",
      machine: true,
      subgroups: [
        { id: "account-main", label: "" }
      ]
    },
    voice: {
      id: "voice",
      group: "account-auth",
      navLabel: "음성",
      title: "음성",
      note: "이 기기의 음성 입력(STT) 제공자, 우선순위 및 음성 API 키를 관리합니다.",
      machine: true,
      subgroups: [
        { id: "voice-main", label: "" }
      ]
    },
    companion: {
      id: "companion",
      group: "companion",
      navLabel: "일반",
      title: "컴패니언",
      note: "컴패니언 모양과 동작 · 전역 전용",
      machine: true,
      subgroups: [
        { id: "companion-general", label: "" }
      ]
    },
    companion_avatars: {
      id: "companion_avatars",
      group: "companion",
      navLabel: "아바타 · 팩",
      title: "아바타 · 팩",
      note: "활성 VRM 아바타, 설치된 팩, 스토어 및 .vrm 파일 업로드",
      machine: true,
      subgroups: [
        { id: "companion-avatars", label: "" }
      ]
    },
    companion_soul: {
      id: "companion_soul",
      group: "companion",
      navLabel: "소울 · 메모리",
      title: "소울 · 메모리",
      note: "휴대용 페르소나, 프로필, 승인 대기열, 로컬 에피소드 및 동기화",
      machine: true,
      subgroups: [
        { id: "companion-soul", label: "" }
      ]
    },
    hosted: {
      id: "hosted",
      group: "system-adapters",
      navLabel: "호스팅 세션",
      title: "호스팅 세션",
      note: "데몬이 실행하는 호스팅 프로세스, 절전 방지, 쿼터 재개 및 경로 정책",
      machine: false,
      subgroups: [
        { id: "hosted-main", label: "" }
      ]
    },
    adapters: {
      id: "adapters",
      group: "system-adapters",
      navLabel: "하네스 어댑터",
      title: "하네스 어댑터",
      note: "어댑터별 설정 (Claude · AgY · Dashboard)",
      machine: false,
      adapters: [
        {
          id: "claude",
          label: "Claude",
          count: 13,
          subgroups: [
            { id: "claude-compaction", label: "컴팩션 · 매뉴얼" },
            { id: "claude-terminal", label: "터미널 · 요약" },
            { id: "claude-conn", label: "연결 · 실행" }
          ]
        },
        {
          id: "agy",
          label: "AgY",
          count: 6,
          subgroups: [
            { id: "agy-wait", label: "모델 대기 · 진단" },
            { id: "agy-subagent", label: "서브에이전트" }
          ]
        },
        {
          id: "dashboard",
          label: "Dashboard",
          count: 10,
          subgroups: [
            { id: "dash-net", label: "서버 · 네트워크" },
            { id: "dash-notify", label: "알림 · 초기 설정" },
            { id: "dash-audit", label: "감사 · 보존" }
          ]
        }
      ]
    }
  };

  var entries = [
    // 1. workflow (기본 · 화이트보드) — 6 visible + 1 deprecated hidden
    {
      key: "workflow.lang",
      section: "workflow",
      subgroup: "basic",
      control: "text",
      label: "대화 언어",
      description: "리드 응답과 UserPreferenceSection 언어 지침에 주입되는 기본 언어. 비워 두면 고정하지 않습니다.",
      selectors: [],
      value: "ko",
      defaultValue: "",
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "bootstrap_alarm",
      section: "workflow",
      subgroup: "basic",
      control: "toggle",
      label: "부트스트랩 버전 경고",
      description: "프로젝트 루트 AGENTS.md의 Template Version이 배포 템플릿보다 뒤처질 때 세션 시작 경고를 띄웁니다.",
      selectors: [],
      value: true,
      defaultValue: true,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "workflow.profile",
      section: "workflow",
      subgroup: "basic",
      control: "choice",
      label: "워크플로 프로필",
      description: "리드 플레이북 프로필을 선택합니다. direct는 기본 플레이북, orchestrate는 다단계 오케스트레이션 변형을 사용합니다.",
      selectors: ["harness"],
      value: "direct",
      defaultValue: "direct",
      choices: ["direct", "orchestrate"],
      sourceScope: "builtin",
      overriddenIn: [],
      surface: "deprecated"
    },
    {
      key: "workflow.whiteboard_enabled",
      section: "workflow",
      subgroup: "whiteboard",
      control: "toggle",
      label: "화이트보드 주 채널",
      description: "사용자에게 묻는 결정 사항과 진행 설명을 세션 화이트보드로 올리는 매뉴얼 섹션을 활성화합니다.",
      selectors: ["harness"],
      value: true,
      defaultValue: true,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "workflow.prefer_diagram",
      section: "workflow",
      subgroup: "whiteboard",
      control: "toggle",
      label: "다이어그램 우선",
      description: "화이트보드 설명에 간결한 다이어그램과 작은 비교표를 우선 사용합니다. 기본값은 꺼짐입니다.",
      selectors: [],
      value: true,
      defaultValue: false,
      sourceScope: "project",
      overriddenIn: ["project"]
    },
    {
      key: "workflow.whiteboard_log_emoji",
      section: "workflow",
      subgroup: "whiteboard",
      control: "choice",
      label: "화이트보드 로그 이모지",
      description: "각 wb:log 줄 앞에 상태 이모지 하나를 붙입니다. 채팅 문장이 아닌 화이트보드 로그에만 적용됩니다. 기본값은 꺼짐입니다.",
      selectors: [],
      value: "off",
      defaultValue: "off",
      choices: ["off", "on"],
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "workflow.tracker_enabled",
      section: "workflow",
      subgroup: "whiteboard",
      control: "toggle",
      label: "트래커 기록 섹션",
      description: "리드가 등록된 트래커 스토어에 작업 경과를 기록하도록 안내하는 매뉴얼 섹션을 켭니다.",
      selectors: ["harness"],
      value: true,
      defaultValue: true,
      sourceScope: "builtin",
      overriddenIn: []
    },

    // 2. execution (실행 · 워크트리) — 6 scalar + worktree.profile.* + 2 deprecated lines keys
    {
      key: "worktree_pool",
      section: "execution",
      subgroup: "worktree",
      control: "text",
      label: "워크트리 풀 경로 템플릿",
      description: "worktree.acquire가 워커용 워크트리를 생성·재활용하는 풀 디렉터리 ($(GitRoot), $(GitRootDirName) 치환 지원).",
      selectors: [],
      value: "$(GitRoot)/.ws/pool",
      defaultValue: "",
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "worktree.nudge_stale_days",
      section: "execution",
      subgroup: "worktree",
      control: "number",
      unit: "일",
      label: "오래된 워크트리 알림 기준",
      description: "활동이 없는 풀 워크트리를 worktree.acquire 일일 알림에 표시하고 worktree.remove 보호 경계로 쓰는 일수.",
      selectors: [],
      value: 7,
      defaultValue: 7,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "worktree.nudge_preserved_gb",
      section: "execution",
      subgroup: "worktree",
      control: "number",
      unit: "GB",
      label: "보존 산출물 용량 알림",
      description: "분리된 풀 워크트리의 보존된 무시 산출물이 이 용량 이상일 때 알림을 띄웁니다.",
      selectors: [],
      value: 4,
      defaultValue: 4,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "worktree.profile.*",
      section: "execution",
      subgroup: "worktree",
      control: "profile",
      label: "워크트리 프로필",
      description: "워커 워크트리를 준비하는 방법을 지정하는 설정입니다.",
      selectors: [],
      value: "full · housekeeping",
      defaultValue: "full · housekeeping",
      sourceScope: "repo",
      overriddenIn: ["repo"]
    },
    {
      key: "git.merge_size_soft_bytes",
      section: "execution",
      subgroup: "merge-guard",
      control: "number",
      unit: "B",
      label: "병합 파일 크기 경고 (소프트, 바이트)",
      description: "git.merge가 소스 파일을 이 바이트 수 미만에서 이상으로 밀어 올릴 때 경고를 출력합니다 (40960 = 40 KiB, 0은 끔).",
      selectors: [],
      value: 40960,
      defaultValue: 40960,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "git.merge_size_hard_bytes",
      section: "execution",
      subgroup: "merge-guard",
      control: "number",
      unit: "B",
      label: "병합 파일 크기 경고 (하드, 바이트)",
      description: "git.merge 후 이 바이트 수 이상인 파일을 수정했을 때 무조건 경고를 출력합니다 (81920 = 80 KiB, 0은 끔).",
      selectors: [],
      value: 81920,
      defaultValue: 81920,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "git.merge_size_extensions",
      section: "execution",
      subgroup: "merge-guard",
      control: "text",
      label: "병합 크기 검사 확장자",
      description: "git.merge 크기 경고가 검사할 파일 확장자(점 제외, 공백 구분). 비우면 검사를 끕니다.",
      selectors: [],
      value: "go ts tsx js css html",
      defaultValue: "go ts tsx js css html",
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "git.merge_size_soft_lines",
      section: "execution",
      subgroup: "merge-guard",
      control: "number",
      unit: "줄",
      label: "병합 파일 크기 경고 (소프트)",
      description: "git.merge가 소스 파일을 이 줄 수 이하에서 초과로 밀어 올릴 때 경고를 출력합니다 (0은 끔).",
      selectors: [],
      value: 0,
      defaultValue: 0,
      sourceScope: "builtin",
      overriddenIn: [],
      surface: "deprecated"
    },
    {
      key: "git.merge_size_hard_lines",
      section: "execution",
      subgroup: "merge-guard",
      control: "number",
      unit: "줄",
      label: "병합 파일 크기 경고 (하드)",
      description: "git.merge 후 이 줄 수 이상인 파일을 수정했을 때 무조건 경고를 출력합니다 (0은 끔).",
      selectors: [],
      value: 0,
      defaultValue: 0,
      sourceScope: "builtin",
      overriddenIn: [],
      surface: "deprecated"
    },

    // 3. compaction (컴팩션) — 7 keys
    {
      key: "compaction.lead_mode",
      section: "compaction",
      subgroup: "compaction-main",
      control: "choice",
      label: "리드 컴팩션 모드",
      description: "호스트된 리드 세션이 하네스 기본 컴팩션(native)을 사용할지, ws 관리 체크포인트와 세션 회전(ws)을 사용할지 선택합니다.",
      selectors: ["harness"],
      value: "ws",
      defaultValue: "native",
      choices: ["native", "ws"],
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "compaction.summary_mode",
      section: "compaction",
      subgroup: "compaction-main",
      control: "choice",
      label: "압축 요약 방식",
      description: "호스팅된 에이전트의 자체 요약(self, 기본값) 또는 전용 풀 요약기(pooled)를 사용합니다.",
      selectors: ["harness"],
      value: "pooled",
      defaultValue: "self",
      choices: ["self", "pooled"],
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "compaction.worker_mode",
      section: "compaction",
      subgroup: "compaction-main",
      control: "choice",
      label: "워커 컴팩션 모드",
      description: "호스트된 워커 세션이 하네스 기본 컴팩션(native)을 사용할지, ws 관리 체크포인트와 세션 회전(ws)을 사용할지 선택합니다.",
      selectors: ["harness"],
      value: "native",
      defaultValue: "native",
      choices: ["native", "ws"],
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "compaction.lead_advisory",
      section: "compaction",
      subgroup: "compaction-main",
      control: "threshold",
      label: "리드 컴팩션 권고 임계치",
      description: "리드 세션이 다음 안전한 경계에서 compact 호출을 권고받는 컨텍스트 사용량(퍼센트, 토큰, 또는 | 조합).",
      selectors: ["harness"],
      value: "65%|220k",
      defaultValue: "70%",
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "compaction.lead_hard",
      section: "compaction",
      subgroup: "compaction-main",
      control: "threshold",
      label: "리드 강제 컴팩션 임계치",
      description: "리드 세션이 다음 도구 경계에서 즉시 컴팩션 준비로 전환되는 상한선.",
      selectors: ["harness"],
      value: "82%|300k",
      defaultValue: "85%",
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "compaction.worker_advisory",
      section: "compaction",
      subgroup: "compaction-main",
      control: "threshold",
      label: "워커 컴팩션 권고 임계치",
      description: "워커 세션에 컴팩션을 권고하기 시작하는 컨텍스트 임계치.",
      selectors: ["harness"],
      value: "75%",
      defaultValue: "75%",
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "compaction.worker_hard",
      section: "compaction",
      subgroup: "compaction-main",
      control: "threshold",
      label: "워커 강제 컴팩션 임계치",
      description: "워커 세션이 강제 컴팩션으로 진입하는 상한선.",
      selectors: ["harness"],
      value: "90%",
      defaultValue: "90%",
      sourceScope: "builtin",
      overriddenIn: []
    },

    // 4. review (리뷰 · 티켓) — 7 keys
    {
      key: "review_phase",
      section: "review",
      subgroup: "review-policy",
      control: "choice",
      label: "단계별 코드 리뷰",
      description: "구현 페이즈 종료 후 독립 코드 리뷰 깊이: lite(중간 티어 1패스) · full(위험도 기반 2라운드) · off(생략).",
      selectors: [],
      value: "full",
      defaultValue: "lite",
      choices: ["off", "lite", "full"],
      sourceScope: "repo",
      overriddenIn: ["repo"]
    },
    {
      key: "review.watermark_mode",
      section: "review",
      subgroup: "review-policy",
      control: "choice",
      label: "리뷰 워터마크 정책",
      description: "off는 검사를 끄고, nudge는 리뷰를 권고하며, require는 임계값 중 하나에 도달하면 리뷰 트랙 병합을 차단합니다.",
      selectors: [],
      value: "require",
      defaultValue: "nudge",
      choices: ["off", "nudge", "require"],
      sourceScope: "repo",
      overriddenIn: ["repo"]
    },
    {
      key: "review.watermark_merges",
      section: "review",
      subgroup: "review-policy",
      control: "number",
      label: "미검토 병합 수",
      description: "병합 임계값(최소 1). 명시적 설정이 로컬 리뷰 파일보다 우선합니다.",
      selectors: [],
      value: 3,
      defaultValue: 5,
      sourceScope: "repo",
      overriddenIn: ["repo"]
    },
    {
      key: "review.watermark_lines",
      section: "review",
      subgroup: "review-policy",
      control: "number",
      label: "미검토 순 변경 줄 수",
      description: "순 변경 줄 임계값(최소 1). 명시적 설정이 로컬 리뷰 파일보다 우선합니다.",
      selectors: [],
      value: 600,
      defaultValue: 800,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "sage_review",
      section: "review",
      subgroup: "ticket-policy",
      control: "choice",
      label: "완결성 리뷰 (ready/ 승격)",
      description: "티켓 ready/ 승격 시 완결성 리뷰 게이트 정책: off 건너뜀 · ask 권장 · auto 필수.",
      selectors: [],
      value: "auto",
      defaultValue: "ask",
      choices: ["off", "ask", "auto"],
      sourceScope: "project",
      overriddenIn: ["project"]
    },
    {
      key: "sage_review_design",
      section: "review",
      subgroup: "ticket-policy",
      control: "choice",
      label: "설계 리뷰 (ready/ 승격)",
      description: "티켓 ready/ 승격 시 설계 리뷰어 통과 요구 여부. 기본값은 off(옵트인)입니다.",
      selectors: [],
      value: "ask",
      defaultValue: "off",
      choices: ["off", "ask", "auto"],
      sourceScope: "project",
      overriddenIn: ["project"]
    },
    {
      key: "ticket_review_auto_ack",
      section: "review",
      subgroup: "ticket-policy",
      control: "toggle",
      label: "리뷰 지적 자동 확인",
      description: "티켓 정착 중 리뷰어나 팩트 수집기가 올린 announced/technical 항목을 리드가 자동 확인할 수 있게 합니다.",
      selectors: [],
      value: false,
      defaultValue: false,
      sourceScope: "builtin",
      overriddenIn: []
    },

    // 5. prompts (프롬프트) — 2 keys
    {
      key: "preference.*",
      section: "prompts",
      subgroup: "prompts-main",
      control: "textarea",
      label: "워크플로 선호사항",
      description: "워크플로의 선호사항 섹션에 포함되는 이름 있는 지침입니다.",
      selectors: [],
      value: "응답은 간결하게 유지하고, 파일 경로는 항상 클릭 가능한 링크로 표기한다.",
      defaultValue: "",
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "prompt.*",
      section: "prompts",
      subgroup: "prompts-main",
      control: "prompt",
      label: "플레이북 오버라이드",
      description: "이름 있는 플레이북 지점과 하네스 버킷의 지침 텍스트입니다.",
      selectors: ["harness"],
      value: "lead-workflow-manual.review_handoff",
      defaultValue: "",
      sourceScope: "builtin",
      overriddenIn: []
    },

    // 6. agents (에이전트 · 티어) — matrix + 위임·수명주기 + agent.profile.* + 워커 감독 + Werk 웹 검색
    {
      key: "agents.tier",
      section: "agents",
      subgroup: "agents-matrix",
      control: "tier",
      label: "능력 티어 매트릭스",
      description: "하네스별 백엔드, 모델, 추론 강도를 각 능력 티어에 연결합니다.",
      selectors: ["harness", "tier"],
      value: "claude / codex / agy / werk / pi-rpc",
      defaultValue: "",
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "workflow.prefer_subagent",
      section: "agents",
      subgroup: "delegation",
      control: "toggle",
      label: "기본 위임 성향",
      description: "조사·진단·초안처럼 범위가 분명한 일반 작업을 서브에이전트에 우선 위임하도록 매뉴얼에 지침을 추가합니다.",
      selectors: [],
      value: true,
      defaultValue: false,
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "agent.child_waiting_days",
      section: "agents",
      subgroup: "delegation",
      control: "number",
      unit: "일",
      label: "대기 자식 에이전트 보존 일수",
      description: "child-agent-waiting 상태로 유휴 대기 중인 자식 에이전트와 하위 트리를 데몬이 정리하기까지의 일수.",
      selectors: [],
      value: 7,
      defaultValue: 7,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "agent.profile.*",
      section: "agents",
      subgroup: "delegation",
      control: "profile",
      label: "에이전트 프로필",
      description: "데몬에서 자격 증명을 가린 에이전트 설정입니다.",
      selectors: [],
      value: "reviewer · research",
      defaultValue: "reviewer · research",
      sourceScope: "repo",
      overriddenIn: ["repo"]
    },
    {
      key: "agent.worker_supervisor",
      section: "agents",
      subgroup: "supervisor",
      control: "toggle",
      label: "워커 감독",
      description: "저렴한 분류 모델로 호스팅된 워커 세션을 지켜보고, 워커가 멈췄거나 방향을 잃은 것으로 보이면 부모 리드에게 알립니다. 하네스별(또는 전체)로 설정하며 기본값은 꺼짐입니다. 리드 세션은 감독하지 않습니다.",
      selectors: ["harness"],
      value: true,
      defaultValue: false,
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "agent.worker_supervisor_cooldown_minutes",
      section: "agents",
      subgroup: "supervisor",
      control: "number",
      unit: "분",
      label: "감독 대기 시간",
      description: "감독이 워커에 대해 알린 뒤 같은 워커에 대해 다시 알릴 수 있을 때까지 기다리는 시간(분)입니다. 대기 시간은 워커의 턴이 바뀌어도 유지됩니다.",
      selectors: [],
      value: 8,
      defaultValue: 10,
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "agent.worker_supervisor_alert_cap",
      section: "agents",
      subgroup: "supervisor",
      control: "number",
      label: "감독 알림 한도",
      description: "한 워커 턴에 대해 보내는 감독 알림의 최대 횟수입니다. 워커가 새 턴을 시작하면 횟수가 초기화됩니다.",
      selectors: [],
      value: 3,
      defaultValue: 3,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "agent.werk_web_search",
      section: "agents",
      subgroup: "werk-search",
      control: "toggle",
      label: "내장 하네스 웹 검색",
      description: "내장 에이전트 하네스에서 공급자 서버 측 웹 검색을 사용합니다(기본값은 OpenRouter이며 OpenAI SIWC는 아래 SIWC 옵션을 함께 켜야 합니다).",
      selectors: [],
      value: true,
      defaultValue: false,
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "agent.werk_web_search_max_uses",
      section: "agents",
      subgroup: "werk-search",
      control: "number",
      label: "턴당 웹 검색 횟수",
      description: "한 턴당 허용되는 최대 서버 측 웹 검색 횟수입니다. 하네스가 요청 간 예산을 강제하며 소진 시 검색 도구를 제외합니다.",
      selectors: [],
      value: 5,
      defaultValue: 5,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "agent.werk_web_search_max_results",
      section: "agents",
      subgroup: "werk-search",
      control: "number",
      label: "웹 검색당 결과 수",
      description: "OpenRouter 서버 측 웹 검색 호출당 반환할 최대 결과 개수입니다.",
      selectors: [],
      value: 5,
      defaultValue: 5,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "agent.werk_web_search_engine",
      section: "agents",
      subgroup: "werk-search",
      control: "choice",
      label: "OpenRouter 웹 검색 엔진",
      description: "OpenRouter에서 사용할 검색 백엔드입니다. 기본값 exa는 요청당 제한을 지키지만, native와 auto는 단일 요청 내에서 예산을 초과할 수 있습니다.",
      selectors: [],
      value: "exa",
      defaultValue: "exa",
      choices: ["exa", "native", "auto"],
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "agent.werk_web_search_siwc",
      section: "agents",
      subgroup: "werk-search",
      control: "toggle",
      label: "OpenAI SIWC 웹 검색",
      description: "OpenAI Sign in with ChatGPT 계정에서 서버 측 웹 검색을 선택적으로 활성화합니다. SIWC는 요청 단위 제한이 없어 턴 예산은 요청 간 최선 노력(best-effort)으로 적용됩니다.",
      selectors: [],
      value: false,
      defaultValue: false,
      sourceScope: "builtin",
      overriddenIn: []
    },

    // 7. tier_routing (티어 라우팅) — 5 visible + 1 deprecated
    {
      key: "agent.tier_routing",
      section: "tier_routing",
      subgroup: "tier-routing-main",
      control: "tier_routing",
      label: "티어 라우팅",
      description: "agent.spawn으로 자식 에이전트를 시작할 때 티어 이름(플레이북 역할, 그룹, 사용자 노드, 번들)을 하네스·모델·노력도로 연결하는 포인터 그래프. 전역 그래프 하나이며, 수정 내용은 저장 전에 데몬이 검증합니다.",
      selectors: [],
      value: "DAG 유효 · 깊이 2",
      defaultValue: "",
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "agent.tier_routing_expose",
      section: "tier_routing",
      subgroup: "tier-routing-main",
      control: "toggle",
      label: "사용자 티어를 리드에게 표시",
      description: "직접 정의한 라우팅 노드(<node>:<size> 형식)와 번들을 대상과 함께 리드 워크플로 매뉴얼의 티어 안내에 나열합니다. 내장 그룹과 플레이북 역할은 나열하지 않으며, 정의한 항목이 없으면 아무것도 추가하지 않습니다.",
      selectors: [],
      value: true,
      defaultValue: false,
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "agent.tier_routing_guidance",
      section: "tier_routing",
      subgroup: "tier-routing-main",
      control: "textarea",
      label: "라우팅 안내",
      description: "티어 선택 기준을 자연어로 적습니다. 예: UI 목업에는 mockup:large, 간단한 조회에는 agy.small 우선. 비어 있지 않으면 리드 워크플로 매뉴얼의 티어 안내에 추가됩니다.",
      selectors: [],
      value: "UI 목업은 mockup:large, 단순 코드 탐색은 agy.small 우선 사용",
      defaultValue: "",
      sourceScope: "project",
      overriddenIn: ["project"]
    },
    {
      key: "agent.tier_routing_dynamic",
      section: "tier_routing",
      subgroup: "tier-routing-main",
      control: "toggle",
      label: "동적 티어 라우팅",
      description: "agent.spawn 시 경량 일회성 분류기 호출로 호출자가 허용된 스폰 가능 티어 중 하나를 동적으로 선택합니다. 기본값은 꺼짐이며, 타임아웃·오류·잘못된 출력 시 정적 티어 해석으로 폴백합니다.",
      selectors: [],
      value: false,
      defaultValue: false,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "agent.tier_routing_dynamic_classifier",
      section: "tier_routing",
      subgroup: "tier-routing-main",
      control: "text",
      label: "동적 라우팅 분류기",
      description: "동적 라우팅 분류기 호출에 사용할 티어 토큰입니다(예: small, claude.small, werk.small). 정적 티어 해석기로 해석하며, 비워 두면 small을 사용합니다.",
      selectors: [],
      value: "werk.small",
      defaultValue: "small",
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "agent.tier_aliases",
      section: "tier_routing",
      subgroup: "tier-routing-main",
      control: "text",
      label: "사용자 티어 별칭",
      description: "더 이상 권장되지 않음: 티어 라우팅의 노드와 번들을 사용하세요. agent.spawn에서 쓸 별칭 매핑. 공백 구분 name=<harness>.<tier> 형식 (예: mockup=werk.large quick=claude.small).",
      selectors: [],
      value: "",
      defaultValue: "",
      sourceScope: "builtin",
      overriddenIn: [],
      surface: "deprecated"
    },

    // 8. account (계정)
    {
      key: "agent.werk_endpoints",
      section: "account",
      subgroup: "account-main",
      control: "werk_endpoints",
      label: "Werk 로컬 엔드포인트",
      description: "직접 운영하는 vLLM·Ollama 서버입니다. 각 엔드포인트는 티어에서 local/<이름> 프로바이더로 고를 수 있습니다.",
      selectors: [],
      value: "ollama-local (localhost:11434)",
      defaultValue: "",
      sourceScope: "global",
      overriddenIn: ["global"]
    },

    // 9. voice (음성) — exclusively owns 6 dashboard.voice_* keys (surface: "voice")
    {
      key: "dashboard.voice_backend_order",
      section: "voice",
      subgroup: "voice-main",
      control: "text",
      label: "음성 제공자 우선순위",
      description: "공백으로 구분한 음성 전사 백엔드 우선순위 목록입니다(예: native openrouter openai_api groq local/<name>). 현재 환경에서 사용 가능한 첫 백엔드가 선택되며, 비어 있으면 dashboard.voice_backend 또는 native를 사용합니다.",
      selectors: [],
      value: "native openrouter openai_api groq",
      defaultValue: "native",
      sourceScope: "global",
      overriddenIn: ["global"],
      surface: "voice"
    },
    {
      key: "dashboard.voice_openrouter_shared_key",
      section: "voice",
      subgroup: "voice-main",
      control: "toggle",
      label: "음성 입력에 Werk OpenRouter 키 재사용",
      description: "켜면 음성 전용 OpenRouter 키 대신 계정 섹션의 Werk OpenRouter API 키를 음성 전사에 함께 사용합니다.",
      selectors: [],
      value: true,
      defaultValue: false,
      sourceScope: "global",
      overriddenIn: ["global"],
      surface: "voice"
    },
    {
      key: "dashboard.voice_openrouter_model",
      section: "voice",
      subgroup: "voice-main",
      control: "text",
      label: "OpenRouter 전사 모델",
      description: "OpenRouter 음성 전사에 사용할 모델 ID(provider/model)입니다. 예: openai/gpt-4o-transcribe, elevenlabs/scribe-v2. 비워 두면 기본값 openai/gpt-4o-transcribe를 사용합니다.",
      selectors: [],
      value: "openai/gpt-4o-transcribe",
      defaultValue: "openai/gpt-4o-transcribe",
      sourceScope: "builtin",
      overriddenIn: [],
      surface: "voice"
    },
    {
      key: "dashboard.voice_model",
      section: "voice",
      subgroup: "voice-main",
      control: "text",
      label: "음성 전사 모델",
      description: "선택한 음성 백엔드에 전달할 모델 ID입니다(예: gpt-transcribe, whisper-large-v3-turbo). 비워 두면 백엔드 기본 모델을 사용합니다.",
      selectors: [],
      value: "",
      defaultValue: "",
      sourceScope: "builtin",
      overriddenIn: [],
      surface: "voice"
    },
    {
      key: "dashboard.voice_language",
      section: "voice",
      subgroup: "voice-main",
      control: "text",
      label: "음성 전사 언어",
      description: "선택적 ISO-639-1/BCP-47 언어 힌트입니다(OpenAI gpt-transcribe는 쉼표로 구분). 비워 두면 언어를 자동 감지합니다.",
      selectors: [],
      value: "ko, en",
      defaultValue: "",
      sourceScope: "global",
      overriddenIn: ["global"],
      surface: "voice"
    },
    {
      key: "dashboard.voice_backend",
      section: "voice",
      subgroup: "voice-main",
      control: "text",
      label: "음성 전사 백엔드",
      description: "컴포저 음성 입력에 사용하는 레거시 단일 음성 전사 백엔드입니다(예: openai_api, groq, openrouter, native, local/<name>). dashboard.voice_backend_order가 비어 있을 때만 적용됩니다.",
      selectors: [],
      value: "native",
      defaultValue: "native",
      sourceScope: "builtin",
      overriddenIn: [],
      surface: "voice"
    },

    // 10. companion (일반)
    {
      key: "dashboard.companion_level",
      section: "companion",
      subgroup: "companion-general",
      control: "choice",
      label: "컴패니언",
      description: "컴패니언 활성화 단계입니다. 비활성은 아무것도 실행하지 않고, 메신저는 3D 캐릭터 없이 AI 메신저와 Brain만 실행하며, 아바타는 팩을 고르면 3D VRM 아바타 무대까지 더합니다. 전역 값만 적용됩니다.",
      selectors: [],
      value: "avatar",
      defaultValue: "off",
      choices: ["off", "messenger", "avatar"],
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "dashboard.companion_body_tier",
      section: "companion",
      subgroup: "companion-general",
      control: "text",
      label: "퍼펫티어(Body) 티어",
      description: "VRM 리액션과 무대 말풍선 한마디를 담당하는 경량 코스메틱 퍼펫티어(body)의 에이전트 티어입니다. Auto는 사용 가능한 첫 하네스의 small 티어를 쓰며, <harness>.<tier>, 티어 별칭, 라우팅 번들을 지정할 수 있습니다.",
      selectors: [],
      value: "auto",
      defaultValue: "auto",
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "dashboard.companion_work_tier",
      section: "companion",
      subgroup: "companion-general",
      control: "text",
      label: "풀 리드(Brain) 티어",
      description: "컴패니언 메신저 대화, Soul/Episodes 메모리, 백그라운드 서브에이전트 조율을 담당하는 고용량 모바일 풀 리드(brain)의 에이전트 티어입니다.",
      selectors: [],
      value: "werk.medium",
      defaultValue: "auto",
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "dashboard.companion_stage_scene",
      section: "companion",
      subgroup: "companion-general",
      control: "choice",
      label: "풍경 창",
      description: "3D 아바타가 활성화되어 있을 때 세션 목록 아래에 표시할 풍경을 선택하세요. 끄기를 선택하면 창이 숨겨집니다.",
      selectors: [],
      value: "moraine",
      defaultValue: "off",
      choices: ["off", "moraine", "colosseum"],
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "dashboard.companion_window_mode",
      section: "companion",
      subgroup: "companion-general",
      control: "choice",
      label: "컴패니언 창 모드",
      description: "장면이 켜져 있을 때 왼쪽 레일의 장면 창 배치를 선택합니다. 목록 하단, 목록 앞의 고정 창 또는 떠 있는 워크스페이스 카드 뒤에 표시합니다.",
      selectors: [],
      value: "menu-slot",
      defaultValue: "bottom",
      choices: ["bottom", "menu-slot", "scene-front"],
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "dashboard.companion_stage_scene_view",
      section: "companion",
      subgroup: "companion-general",
      control: "text",
      label: "장면 시점",
      description: "현재 3D 장면의 카메라 시점을 선택합니다. 비워 두면 장면의 기본 시점을 사용합니다.",
      selectors: [],
      value: "outlook",
      defaultValue: "",
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "dashboard.companion_stage_scene_tod",
      section: "companion",
      subgroup: "companion-general",
      control: "choice",
      label: "장면 시간대",
      description: "콜로세움과 모레인 호수의 조명을 선택합니다. 자동은 현지 시간을 따릅니다.",
      selectors: [],
      value: "auto",
      defaultValue: "auto",
      choices: ["auto", "day", "golden"],
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "dashboard.companion_stage_scene_quality",
      section: "companion",
      subgroup: "companion-general",
      control: "choice",
      label: "장면 품질",
      description: "콜로세움과 모레인 호수의 렌더링 품질을 선택합니다.",
      selectors: [],
      value: "balanced",
      defaultValue: "balanced",
      choices: ["low", "balanced", "high"],
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "dashboard.companion_director",
      section: "companion",
      subgroup: "companion-general",
      control: "choice",
      label: "아바타 퍼페티어",
      description: "내장 규칙에 동작 오버라이드와 대사를 추가합니다. 전역 설정입니다.",
      selectors: [],
      value: "agent",
      defaultValue: "rules",
      choices: ["rules", "agent"],
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "dashboard.companion_agent_cooldown_seconds",
      section: "companion",
      subgroup: "companion-general",
      control: "number",
      unit: "초",
      label: "에이전트 쿨다운",
      description: "에이전트 디렉터를 두 번 호출하는 사이의 최소 간격(초)입니다. 전역 값만 적용됩니다.",
      selectors: [],
      value: 45,
      defaultValue: 60,
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "dashboard.companion_agent_hourly_cap",
      section: "companion",
      subgroup: "companion-general",
      control: "number",
      label: "에이전트 시간당 한도",
      description: "에이전트 디렉터를 최근 1시간 동안 호출할 수 있는 최대 횟수입니다. 전역 값만 적용됩니다.",
      selectors: [],
      value: 20,
      defaultValue: 20,
      sourceScope: "builtin",
      overriddenIn: []
    },

    // 11. companion_avatars (아바타 · 팩)
    {
      key: "dashboard.companion_pack",
      section: "companion_avatars",
      subgroup: "companion-avatars",
      control: "text",
      label: "팩",
      description: "아바타를 표시하지 않으려면 비워 두고, 아니면 auto 또는 VRM 팩 ID를 입력하세요. auto는 현재 표시 중인 세션을 따릅니다.",
      selectors: [],
      value: "auto",
      defaultValue: "",
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "dashboard.companion_sources",
      section: "companion_avatars",
      subgroup: "companion-avatars",
      control: "text",
      label: "팩 소스",
      description: "팩 소스 URL을 공백으로 구분해 적습니다. https의 git 저장소나 zip 파일이며 최대 16개입니다. 소스는 직접 요청할 때만 가져옵니다. 전역 값만 적용됩니다.",
      selectors: [],
      value: "",
      defaultValue: "",
      sourceScope: "builtin",
      overriddenIn: []
    },

    // 12. companion_soul (소울 · 메모리)
    {
      key: "dashboard.companion_soul",
      section: "companion_soul",
      subgroup: "companion-soul",
      control: "text",
      label: "활성 Soul",
      description: "활성 Portable Soul ID를 선택합니다. 비워 두면 기본(default) Soul을 사용하며, 기존 Soul이 없을 때만 활성 팩의 시작 페르소나로 초기화됩니다.",
      selectors: [],
      value: "default",
      defaultValue: "default",
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "dashboard.companion_soul_dir",
      section: "companion_soul",
      subgroup: "companion-soul",
      control: "text",
      label: "Soul 디렉터리",
      description: "Portable Soul 폴더를 저장할 절대 경로입니다(예: Git 동기화 디렉터리). 비워 두면 ~/.ws/companion-soul을 사용합니다.",
      selectors: [],
      value: "~/.ws/companion-soul",
      defaultValue: "~/.ws/companion-soul",
      sourceScope: "builtin",
      overriddenIn: []
    },

    // 13. hosted (호스팅 세션) — 5 keys
    {
      key: "hosted.plugin_package",
      section: "hosted",
      subgroup: "hosted-main",
      control: "choice",
      label: "호스팅 플러그인 패키지",
      description: "데몬이 실행하는 프로세스가 사용할 플러그인 패키지를 선택합니다 (ws 또는 wsflow).",
      selectors: [],
      value: "wsflow",
      defaultValue: "wsflow",
      choices: ["ws", "wsflow"],
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "agent.keep_awake_during_turns",
      section: "hosted",
      subgroup: "hosted-main",
      control: "toggle",
      label: "턴 동안 절전 방지",
      description: "에이전트 턴이 도는 동안 유휴 시스템 절전을 막습니다(macOS, Windows). 화면 꺼짐과 덮개 닫기는 그대로 적용됩니다.",
      selectors: [],
      value: true,
      defaultValue: false,
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "agent.quota_continuation",
      section: "hosted",
      subgroup: "hosted-main",
      control: "choice",
      label: "쿼터 소진 후 이어서 진행",
      description: "호스팅 리드 세션이 사용량 한도에 도달했을 때 이어서 진행 턴을 자동으로 예약할지 설정합니다(off: 세션별 수동 예약, auto: 자동 예약).",
      selectors: ["harness"],
      value: "auto",
      defaultValue: "off",
      choices: ["off", "auto"],
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "exec.native_tool_removal",
      section: "hosted",
      subgroup: "hosted-main",
      control: "toggle",
      label: "네이티브 셸 도구 대체",
      description: "이 하네스의 대시보드 호스팅 세션을 네이티브 셸·백그라운드 프로세스 도구 없이 시작하고, 명령은 ws exec 도구로 실행합니다. 새 프로세스가 시작될 때마다 적용되며, 끄면 네이티브 도구를 유지합니다.",
      selectors: ["harness"],
      value: true,
      defaultValue: true,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "agent.git_search_roots",
      section: "hosted",
      subgroup: "hosted-main",
      control: "text",
      label: "git.search 추가 검색 경로",
      description: "호스팅 에이전트의 읽기 전용 git.search가 최근 세션 루트 외에 추가로 읽을 수 있는 절대 디렉터리 목록.",
      selectors: [],
      value: "D:\\Workspace\\Repos",
      defaultValue: "",
      sourceScope: "global",
      overriddenIn: ["global"]
    },

    // 14a. adapters -> claude (13 keys)
    {
      key: "claude.compaction_advisory_enabled",
      section: "adapters",
      adapterTab: "claude",
      subgroup: "claude-compaction",
      control: "toggle",
      label: "컴팩션 권고 턴 실행",
      description: "Claude Code 자동 컴팩션 전에 권고 턴과 2회의 리마인더 턴을 실행할지 결정합니다.",
      selectors: [],
      value: true,
      defaultValue: true,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "claude.compaction_advisory_percent",
      section: "adapters",
      adapterTab: "claude",
      subgroup: "claude-compaction",
      control: "threshold",
      label: "컴팩션 권고 시점",
      description: "리드에게 컴팩션을 권고할 컨텍스트 사용률(1-100%), 토큰 수(150k, 1.5m), 또는 | 조합.",
      selectors: [],
      value: "65%|220k",
      defaultValue: "70%",
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "claude.manual_injection_enabled",
      section: "adapters",
      adapterTab: "claude",
      subgroup: "claude-compaction",
      control: "toggle",
      label: "워크플로 매뉴얼 자동 주입",
      description: "리드 대화 시작 시 세션 키를 발급하고 리드 스킬 확장 시 워크플로 매뉴얼과 상태를 자동 주입합니다.",
      selectors: [],
      value: true,
      defaultValue: true,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "claude.mailbox_drain",
      section: "adapters",
      adapterTab: "claude",
      subgroup: "claude-compaction",
      control: "choice",
      label: "메일박스 수신 전달 방식",
      description: "direct는 푸시가 메일을 직접 받아 프롬프트로 전달하고, notice는 리드에게 수신 도구 호출을 알립니다.",
      selectors: [],
      value: "direct",
      defaultValue: "direct",
      choices: ["direct", "notice"],
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "claude.display_summary_enabled",
      section: "adapters",
      adapterTab: "claude",
      subgroup: "claude-terminal",
      control: "toggle",
      label: "도구 행 캡션 요약",
      description: "터미널 뷰에서 접힌 도구 호출 행에 요약 모델이 작성한 짧은 캡션을 표시합니다.",
      selectors: [],
      value: true,
      defaultValue: true,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "claude.status_band_enabled",
      section: "adapters",
      adapterTab: "claude",
      subgroup: "claude-terminal",
      control: "toggle",
      label: "터미널 상태 밴드 표시",
      description: "프롬프트 상단에 모델·폴더·브랜치·컨텍스트 사용량·세션 비용 상태 밴드를 그립니다.",
      selectors: [],
      value: true,
      defaultValue: true,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "claude.dashboard_enabled",
      section: "adapters",
      adapterTab: "claude",
      subgroup: "claude-terminal",
      control: "toggle",
      label: "대시보드 실시간 활동 전송",
      description: "턴·도구 호출·서브에이전트 활동·사용량을 대시보드로 스트리밍하고 대시보드 입력/중단을 허용합니다.",
      selectors: [],
      value: true,
      defaultValue: true,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "claude.display_summary_model",
      section: "adapters",
      adapterTab: "claude",
      subgroup: "claude-terminal",
      control: "text",
      label: "캡션 요약 모델",
      description: "도구 행 캡션을 작성할 모델 별칭 또는 전체 ID. 비우면 haiku를 사용합니다.",
      selectors: [],
      value: "haiku",
      defaultValue: "haiku",
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "claude.display_summary_style",
      section: "adapters",
      adapterTab: "claude",
      subgroup: "claude-terminal",
      control: "textarea",
      label: "캡션 스타일 지침",
      description: "도구 행 캡션 프롬프트의 길이·어조·세부 수준 지침. 설정 시 기본 문구 전체를 대체합니다.",
      selectors: [],
      value: "",
      defaultValue: "",
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "claude.display_summary_context_tokens",
      section: "adapters",
      adapterTab: "claude",
      subgroup: "claude-terminal",
      control: "number",
      unit: "토큰",
      label: "캡션 모델 컨텍스트 크기",
      description: "캡션 요청에 사용하는 모델의 컨텍스트 창 토큰 수 (70% 초과 시 오래된 대화 축소).",
      selectors: [],
      value: 200000,
      defaultValue: 200000,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "claude.mcp_watchdog_enabled",
      section: "adapters",
      adapterTab: "claude",
      subgroup: "claude-conn",
      control: "toggle",
      label: "MCP 연결 감시 (Watchdog)",
      description: "세션이 유휴 상태일 때 MCP 도구 목록 소실을 주기적으로 확인하고 /mcp reconnect로 자동 복구합니다.",
      selectors: [],
      value: true,
      defaultValue: true,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "claude.mcp_watchdog_interval_minutes",
      section: "adapters",
      adapterTab: "claude",
      subgroup: "claude-conn",
      control: "number",
      unit: "분",
      label: "MCP 감시 확인 간격",
      description: "MCP 감시가 도구 목록을 점검하는 주기(분).",
      selectors: [],
      value: 5,
      defaultValue: 5,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "claude.exec_cutover_enabled",
      section: "adapters",
      adapterTab: "claude",
      subgroup: "claude-conn",
      control: "toggle",
      label: "셸 대신 exec 도구 사용",
      description: "호스팅된 Claude Code 리드와 생성된 작업자는 기본 셸 및 백그라운드 프로세스 도구 대신 ws-mcp 세션 경로의 ws exec 도구로 명령을 실행합니다.",
      selectors: [],
      value: true,
      defaultValue: true,
      sourceScope: "builtin",
      overriddenIn: []
    },

    // 14b. adapters -> agy (6 keys)
    {
      key: "agy.model_wait_timeout_seconds",
      section: "adapters",
      adapterTab: "agy",
      subgroup: "agy-wait",
      control: "number",
      unit: "초",
      label: "모델 응답 침묵 타임아웃",
      description: "호스팅된 agy 리드와 워커에서 로그로 확인하는 중단(agy.stall_log_check)까지의 무응답 시간(초)입니다. 양수이면 11분 폴백도 적용됩니다.",
      selectors: [],
      value: 180,
      defaultValue: 180,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "agy.model_wait_retries",
      section: "adapters",
      adapterTab: "agy",
      subgroup: "agy-wait",
      control: "number",
      label: "자동 재시도 최대 횟수",
      description: "모델 대기 침묵 또는 인밴드 모델 실패 시 논리적 턴당 자동 재개(continue) 최대 시도 횟수 (0은 끔).",
      selectors: [],
      value: 2,
      defaultValue: 2,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "agy.stall_log_check",
      section: "adapters",
      adapterTab: "agy",
      subgroup: "agy-wait",
      control: "toggle",
      label: "로그 확인 스톨 차단",
      description: "호스팅된 agy 리드와 워커는 세션 로그에서 응답 헤더가 없음을 확인한 경우에만 짧은 타임아웃으로 중단합니다.",
      selectors: [],
      value: true,
      defaultValue: true,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "agy.http2_frame_trace",
      section: "adapters",
      adapterTab: "agy",
      subgroup: "agy-wait",
      control: "toggle",
      label: "HTTP/2 프레임 추적",
      description: "호스팅된 agy 리드: agy를 HTTP/2 프레임 추적과 함께 시작하고 필터링된 프레임 요약을 세션 디렉터리에 보관합니다 (최선 노력, 진단용).",
      selectors: [],
      value: false,
      defaultValue: false,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "agy.prefer_native_subagent",
      section: "adapters",
      adapterTab: "agy",
      subgroup: "agy-subagent",
      control: "toggle",
      label: "기본 서브에이전트 우선",
      description: "호스팅된 agy 리드: 활성화 시 제한된 탐색에 agy 기본 서브에이전트를 사용하고, 비활성화 시 모든 서브에이전트 작업에 ws/agent.spawn을 요구합니다.",
      selectors: [],
      value: false,
      defaultValue: true,
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "agy.avoid_agy_subagent",
      section: "adapters",
      adapterTab: "agy",
      subgroup: "agy-subagent",
      control: "toggle",
      label: "agy 스폰 회피",
      description: "호스팅된 agy 리드: agy.prefer_native_subagent가 비활성화된 경우 ws/agent.spawn에서 외부 하네스 티어를 우선하도록 안내합니다.",
      selectors: [],
      value: true,
      defaultValue: false,
      sourceScope: "global",
      overriddenIn: ["global"]
    },

    // 14c. adapters -> dashboard (10 keys; 6 dashboard.voice_* removed via surface: "voice")
    {
      key: "dashboard.enabled",
      section: "adapters",
      adapterTab: "dashboard",
      subgroup: "dash-net",
      control: "toggle",
      label: "대시보드 세션 노출",
      description: "MCP 서버가 이 리드 세션을 머신 대시보드 목록에 올리고 브라우저를 열지 여부.",
      selectors: [],
      value: true,
      defaultValue: true,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "dashboard.port",
      section: "adapters",
      adapterTab: "dashboard",
      subgroup: "dash-net",
      control: "number",
      label: "대시보드 데몬 포트",
      description: "루프백 TCP 포트 (0~65535, 0은 OS 자동 할당). 사용 중이면 직전 포트로 폴백합니다.",
      selectors: [],
      value: 7420,
      defaultValue: 0,
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "dashboard.lan_enabled",
      section: "adapters",
      adapterTab: "dashboard",
      subgroup: "dash-net",
      control: "toggle",
      label: "LAN 원격 접근 허용",
      description: "네트워크 인터페이스에서도 리스닝해 액세스 토큰으로 다른 기기 접속을 허용합니다 (전역 전용).",
      selectors: [],
      value: false,
      defaultValue: false,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "dashboard.mailbox_undelivered_minutes",
      section: "adapters",
      adapterTab: "dashboard",
      subgroup: "dash-notify",
      control: "number",
      unit: "분",
      label: "미전달 메일 알림 시간",
      description: "수신자 메일박스에 읽히지 않고 남은 메시지에 대해 발신자에게 시스템 알림을 보낼 시간(분).",
      selectors: [],
      value: 5,
      defaultValue: 5,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "dashboard.onboarding_completed",
      section: "adapters",
      adapterTab: "dashboard",
      subgroup: "dash-notify",
      control: "toggle",
      label: "설정 완료",
      description: "켜 두면 홈의 설정 및 가이드 카드가 설정을 완료로 표시하고, 완료되지 않은 첫 설정 단계 대신 가이드 장을 엽니다.",
      selectors: [],
      value: true,
      defaultValue: false,
      sourceScope: "global",
      overriddenIn: ["global"]
    },
    {
      key: "dashboard.audit_session_cap_mib",
      section: "adapters",
      adapterTab: "dashboard",
      subgroup: "dash-audit",
      control: "number",
      unit: "MiB",
      label: "세션당 감사 기록 크기",
      description: "호스팅된 세션 하나의 감사 기록이 쓸 수 있는 디스크 공간. 넘으면 오래된 기록부터 지웁니다.",
      selectors: [],
      value: 64,
      defaultValue: 64,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "dashboard.audit_total_cap_mib",
      section: "adapters",
      adapterTab: "dashboard",
      subgroup: "dash-audit",
      control: "number",
      unit: "MiB",
      label: "전체 감사 기록 크기",
      description: "모든 감사 기록이 쓸 수 있는 디스크 공간. 넘으면 가장 오래 쉬고 있는 세션의 기록부터 지웁니다.",
      selectors: [],
      value: 1024,
      defaultValue: 1024,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "dashboard.audit_body_cap_kib",
      section: "adapters",
      adapterTab: "dashboard",
      subgroup: "dash-audit",
      control: "number",
      unit: "KiB",
      label: "본문당 감사 기록 크기",
      description: "도구 입력·출력 하나를 저장하는 최대 크기. 더 긴 본문은 앞뒤 절반만 남깁니다.",
      selectors: [],
      value: 128,
      defaultValue: 128,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "dashboard.session_retention_days",
      section: "adapters",
      adapterTab: "dashboard",
      subgroup: "dash-audit",
      control: "number",
      unit: "일",
      label: "세션 보관 기간",
      description: "종료되거나 삭제된 세션과 대화 기록을 마지막 활동 이후 보관할 일수입니다. 데몬 시작 시 전역 값이 적용되며 매시간 확인합니다.",
      selectors: [],
      value: 30,
      defaultValue: 30,
      sourceScope: "builtin",
      overriddenIn: []
    },
    {
      key: "dashboard.audit_retention_days",
      section: "adapters",
      adapterTab: "dashboard",
      subgroup: "dash-audit",
      control: "number",
      unit: "일",
      label: "감사 기록 보존 기간",
      description: "세션이 마지막으로 확인된 뒤 감사 기록을 보관하는 일수.",
      selectors: [],
      value: 14,
      defaultValue: 14,
      sourceScope: "builtin",
      overriddenIn: []
    }
  ];

  var profiles = {
    "worktree.profile.*": [
      {
        name: "full",
        scope: "repo",
        desc: "전체 체크아웃 + 빌드/테스트 도구 훅 실행",
        pills: [
          { k: "Sparse 체크아웃", v: "전체 트리" },
          { k: "보존 경로", v: ".ws-build, node_modules" },
          { k: "실행 훅", v: "post_acquire · pre_release" }
        ]
      },
      {
        name: "housekeeping",
        scope: "builtin",
        desc: "ai-docs/ 문서·티켓 전용 경량 체크아웃",
        pills: [
          { k: "Sparse 체크아웃", v: "ai-docs/ 전용" },
          { k: "보존 경로", v: "없음" },
          { k: "실행 훅", v: "없음" }
        ]
      }
    ],
    "agent.profile.*": [
      {
        name: "reviewer",
        scope: "builtin",
        desc: "독립 코드·설계 리뷰용 읽기 전용 에이전트",
        pills: [
          { k: "권한", v: "read-only" },
          { k: "백엔드", v: "codex · claude" },
          { k: "ws 도구", v: "git.diff, rationale.query" }
        ]
      },
      {
        name: "research",
        scope: "builtin",
        desc: "코드베이스 조사 및 요약 보고용 탐색 에이전트",
        pills: [
          { k: "권한", v: "read-only" },
          { k: "백엔드", v: "agy · werk" },
          { k: "ws 도구", v: "project.tree, git.log" }
        ]
      }
    ]
  };

  var tierMatrix = {
    harnesses: [
      { id: "claude", label: "Claude", badge: "전역 1", badgeKind: "ov", sub: "opus-4-5 · sonnet-4-5 · haiku" },
      { id: "codex", label: "Codex", badge: "기본값", badgeKind: "builtin", sub: "gpt-5.2-codex · mini" },
      { id: "agy", label: "AgY", badge: "전역 2", badgeKind: "ov", sub: "gemini-3-pro · flash" },
      { id: "werk", label: "Werk", badge: "전역 1", badgeKind: "ov", sub: "openrouter/claude-sonnet-4" },
      { id: "pi-rpc", label: "Pi", badge: "기본값", badgeKind: "builtin", sub: "pi-rpc/default" }
    ],
    rowsByHarness: {
      claude: [
        { tier: "small", backend: "claude", model: "claude-haiku-4-5", effort: "low", source: "내장 기본값" },
        { tier: "medium", backend: "claude", model: "claude-sonnet-4-5", effort: "medium", source: "내장 기본값" },
        { tier: "large", backend: "claude", model: "claude-opus-4-5", effort: "high", source: "전역" },
        { tier: "xlarge", backend: "claude", model: "claude-opus-4-5", effort: "max", source: "내장 기본값" }
      ],
      codex: [
        { tier: "small", backend: "codex", model: "gpt-5.1-codex-mini", effort: "low", source: "내장 기본값" },
        { tier: "medium", backend: "codex", model: "gpt-5.2-codex", effort: "medium", source: "내장 기본값" },
        { tier: "large", backend: "codex", model: "gpt-5.2-codex", effort: "high", source: "내장 기본값" },
        { tier: "xlarge", backend: "codex", model: "gpt-5.2-codex", effort: "xhigh", source: "내장 기본값" }
      ],
      agy: [
        { tier: "small", backend: "agy", model: "gemini-3-flash", effort: "low", source: "내장 기본값" },
        { tier: "medium", backend: "agy", model: "gemini-3-pro", effort: "medium", source: "전역" },
        { tier: "large", backend: "agy", model: "gemini-3-pro", effort: "high", source: "전역" },
        { tier: "xlarge", backend: "agy", model: "gemini-3-pro", effort: "high", source: "내장 기본값" }
      ],
      werk: [
        { tier: "small", backend: "werk", model: "openrouter/google/gemini-2.5-flash", effort: "low", source: "내장 기본값" },
        { tier: "medium", backend: "werk", model: "openrouter/anthropic/claude-sonnet-4", effort: "medium", source: "전역" },
        { tier: "large", backend: "werk", model: "openrouter/anthropic/claude-opus-4", effort: "high", source: "내장 기본값" },
        { tier: "xlarge", backend: "werk", model: "openrouter/openai/gpt-5", effort: "high", source: "내장 기본값" }
      ],
      "pi-rpc": [
        { tier: "small", backend: "pi-rpc", model: "default", effort: "low", source: "내장 기본값" },
        { tier: "medium", backend: "pi-rpc", model: "default", effort: "medium", source: "내장 기본값" },
        { tier: "large", backend: "pi-rpc", model: "default", effort: "high", source: "내장 기본값" },
        { tier: "xlarge", backend: "pi-rpc", model: "default", effort: "high", source: "내장 기본값" }
      ]
    }
  };

  var voiceProviders = [
    { id: "native", rank: 1, name: "OS 네이티브 STT", state: "현재 활성", active: true },
    { id: "openrouter", rank: 2, name: "OpenRouter (음성)", state: "대기 (Werk 키 재사용)", active: false },
    { id: "openai_api", rank: 3, name: "OpenAI API", state: "대기", active: false },
    { id: "groq", rank: 4, name: "Groq", state: "대기", active: false }
  ];

  var data = {
    groups: groups,
    sections: sections,
    entries: entries,
    profiles: profiles,
    tierMatrix: tierMatrix,
    voiceProviders: voiceProviders
  };

  if (typeof module !== "undefined" && module.exports) module.exports = data;
  root.WS_SETTINGS_MOCKUP_DATA = data;
})(typeof window !== "undefined" ? window : globalThis);
