/* Portable mock API adapter for Overview Side-Agents v2 interactive mockup.
 * Mirrors real daemon RAM structures:
 *   agent_relations + wslive.Agent + wsagent.State + wslive.Repo + execjob + wsmailbox
 */
(function (global) {
  "use strict";

  var STORAGE_KEY = "ws.mock.overview_side_agents.v2";

  var INITIAL_TOPICS = [
    {
      id: "topic-ticket-promo",
      state: "implementing",
      quiet: false,
      title: "261204-unified-card-dashboard 티켓 승격 및 설계·완전성 검증",
      recap: "ticket-handler 리드가 워크플로 Phase 1~3를 조율하며 Sage 설계/완전성 리뷰와 독립 코드 리뷰를 병렬 진행 중.",
      timeAgo: "방금",
      badges: [
        { kind: "open", count: 1, label: "열린 질문 1" },
        { kind: "done", count: 3, label: "완료된 결정 3" }
      ],
      previewSnippet: {
        summary: "Phase 2 통합 카드 상태 모델과 Overview 2-트랙 행 구조를 동시에 검토하고 있습니다. Sage 설계 리뷰는 T0 호환성 확인 중이며, 완료된 완전성 리뷰는 통과했습니다.",
        asks: [
          { id: "Q-518", status: "open", text: "Overview 좌측 에이전트 베이에서 부모→자식 계층을 접힘 가능하게 둘지, 기본 2단계 펼침으로 둘까요?" },
          { id: "Q-515", status: "done", text: "agent_relations + wslive.Agent RAM 스냅샷 0-IO 조합 확정" }
        ]
      },
      agents: [
        {
          id: "ag-ticket-handler",
          replyId: "th-unified-71a2",
          roleTag: "ticket-handler",
          label: "통합 카드 대시보드 티켓 핸들러 (Phase 2 조율)",
          harness: "claude",
          harnessLabel: "Claude Code",
          tier: "claude.medium",
          effort: "medium",
          model: "claude-sonnet-4-5",
          status: "running",
          phase: "thinking",
          phaseLabel: "생각 중",
          toolPreview: "ws/tickets.sage_gate · landing: \"ready\" 완전성 판정 통합 중",
          liveSnippet: "Sage 설계 리뷰 응답(T0 호환성 확인) 수신 대기 중 — 수신 즉시 ready/ 승격 처리 예정",
          branch: "impl/develop/unified-card-dashboard",
          dirty: { modified: 4, staged: 1, untracked: 0 },
          contextTokens: 68400,
          contextWindow: 200000,
          outputTps: 64.2,
          elapsedSec: 222,
          turns: 11,
          execJobs: { running: 0, failed: 0, summary: "" },
          mail: { unread: 1, held: 0, latest: "from Sage 완전성 리뷰: Phase 1-3 AC 누락 없음 확인" },
          children: [
            {
              id: "ag-sage-design",
              parentId: "ag-ticket-handler",
              replyId: "ch-sage-design-9c01",
              roleTag: "sage",
              label: "Sage 설계 리뷰 (T0 호환성·아키텍처 감사)",
              harness: "codex",
              harnessLabel: "Codex CLI",
              tier: "codex.large",
              effort: "high",
              model: "gpt-5-codex",
              status: "running",
              phase: "tool",
              phaseLabel: "도구 실행",
              toolPreview: "read_file · agents-plugin-tool/internal/wsdashboard/overview.js:110-260",
              liveSnippet: "wsagent.State JSON 직렬화 필드 추가 시 구버전 클라이언트 T0 투명성 확인 중",
              branch: "read-only",
              dirty: { modified: 0, staged: 0, untracked: 0 },
              contextTokens: 31200,
              contextWindow: 128000,
              outputTps: 78.5,
              elapsedSec: 78,
              turns: 4,
              execJobs: { running: 0, failed: 0, summary: "" },
              mail: { unread: 0, held: 0, latest: "" }
            },
            {
              id: "ag-sage-complete",
              parentId: "ag-ticket-handler",
              replyId: "ch-sage-comp-44b8",
              roleTag: "sage",
              label: "Sage 완전성 리뷰 (수용 기준·테스트 매핑)",
              harness: "agy",
              harnessLabel: "Antigravity",
              tier: "agy.medium",
              effort: "medium",
              model: "gemini-2.5-pro",
              status: "closed",
              phase: "idle",
              phaseLabel: "완료",
              toolPreview: "마지막 턴: 티켓 Phase 1–3 검증 완료 · 누락 항목 없음 (승인)",
              liveSnippet: "verdict: pass — 3개 Phase 모두 테스트 파일과 1:1 매핑됨",
              branch: "read-only",
              dirty: { modified: 0, staged: 0, untracked: 0 },
              contextTokens: 22100,
              contextWindow: 200000,
              outputTps: 0,
              elapsedSec: 54,
              turns: 3,
              execJobs: { running: 0, failed: 0, summary: "" },
              mail: { unread: 0, held: 0, latest: "" }
            }
          ]
        },
        {
          id: "ag-reviewer-corr",
          replyId: "ch-rev-corr-18e5",
          roleTag: "reviewer",
          label: "독립 코드 리뷰어 (correctness · 동시성 안전)",
          harness: "codex",
          harnessLabel: "Codex CLI",
          tier: "codex.large",
          effort: "high",
          model: "gpt-5-codex",
          status: "idle",
          phase: "idle",
          phaseLabel: "유휴",
          toolPreview: "마지막 턴: overview_test.go 계약 검증 완료 · Critical 0건",
          liveSnippet: "라운드 1 리뷰 완료 — Minor 스타일 1건만 남고 Critical/Important 없음",
          branch: "read-only",
          dirty: { modified: 0, staged: 0, untracked: 0 },
          contextTokens: 41600,
          contextWindow: 128000,
          outputTps: 0,
          elapsedSec: 125,
          turns: 5,
          execJobs: { running: 0, failed: 0, summary: "" },
          mail: { unread: 0, held: 0, latest: "" }
        }
      ]
    },
    {
      id: "topic-gallery-fix",
      state: "implementing",
      quiet: false,
      title: "갤러리 패널 폭 깨짐 수정 및 Chromium E2E 회귀 테스트",
      recap: "4열→2열 전환 시 #bgal 및 우측 프리뷰 스테이지의 min-width 클램프 오류를 수정하고 Go/Chromium 스위트를 실행 중.",
      timeAgo: "1분 전",
      badges: [
        { kind: "open", count: 1, label: "열린 질문 1" },
        { kind: "ack", count: 1, label: "확인됨 1" }
      ],
      previewSnippet: {
        summary: "gallery-width 패치가 적용된 워크트리에서 Go 단위 테스트와 Chromium 레이아웃 단언을 실행하고 있습니다.",
        asks: [
          { id: "Q-512", status: "open", text: "1040px 2-col 전환 시 #bgal 숨김 트랜지션 지연(120ms)을 제거할까요?" }
        ]
      },
      agents: [
        {
          id: "ag-fix-gallery",
          replyId: "ch-fix-81c4",
          roleTag: "worker",
          label: "갤러리 폭 버그수정 및 CSS 그리드 패치 워커",
          harness: "codex",
          harnessLabel: "Codex CLI",
          tier: "codex.large",
          effort: "high",
          model: "gpt-5-codex",
          status: "running",
          phase: "tool",
          phaseLabel: "도구 실행",
          toolPreview: "exec_shell · go test ./internal/wsdashboard -run TestGalleryWidth",
          liveSnippet: "=== RUN TestGalleryWidth_ResponsiveTabs — 1680px/1360px/1040px 그리드 단언 실행 중 (pid 18422)",
          branch: "impl/develop/fix-gallery-width",
          dirty: { modified: 3, staged: 0, untracked: 1 },
          contextTokens: 48200,
          contextWindow: 200000,
          outputTps: 96.4,
          elapsedSec: 134,
          turns: 9,
          execJobs: { running: 1, failed: 0, summary: "go test ./internal/wsdashboard -run TestGalleryWidth" },
          mail: { unread: 0, held: 0, latest: "" }
        },
        {
          id: "ag-chromium-e2e",
          replyId: "ch-e2e-52d9",
          roleTag: "tester",
          label: "Chromium 뷰포트 스냅샷 회귀 검증기",
          harness: "agy",
          harnessLabel: "Antigravity",
          tier: "agy.medium",
          effort: "medium",
          model: "gemini-2.5-pro",
          status: "waiting",
          phase: "idle",
          phaseLabel: "메일 대기",
          toolPreview: "대기 중 · 갤러리 CSS 패치 테스트 통과 후 스크린샷 diff 재실행",
          liveSnippet: "직전 스냅샷 1040px에서 14px 오버플로우 검출 — 패치 완료 메일 수신 시 재검증",
          branch: "impl/develop/fix-gallery-width",
          dirty: { modified: 0, staged: 0, untracked: 0 },
          contextTokens: 19400,
          contextWindow: 200000,
          outputTps: 0,
          elapsedSec: 41,
          turns: 2,
          execJobs: { running: 0, failed: 0, summary: "" },
          mail: { unread: 0, held: 1, latest: "held: 버그수정 워커 테스트 결과 대기 중" }
        }
      ]
    },
    {
      id: "topic-mockup-v2",
      state: "discussing",
      quiet: false,
      title: "Overview 좌측 스크림 에이전트 베이 v2 (광폭 레이아웃 3종 비교)",
      recap: "v1의 좁은 224px 칩 대신 520~820px 좌측 스크림 전체를 활용하는 Wide Ribbon / 2-Up Card / Hero+History 변형 비교.",
      timeAgo: "3분 전",
      badges: [
        { kind: "open", count: 2, label: "열린 질문 2" },
        { kind: "done", count: 1, label: "완료된 결정 1" }
      ],
      previewSnippet: {
        summary: "빈 좌측 스크림 여백(500~960px)을 활용해 전체 한글 역할명, 실시간 툴 호출 미리보기, 브랜치·dirty 상태, 컨텍스트 사용량 바를 0프레임 스크롤 동기로 노출합니다.",
        asks: [
          { id: "Q-509", status: "open", text: "기본 레이아웃을 A(와이드 리본)와 C(히어로+히스토리) 중 무엇으로 채택할까요?" },
          { id: "Q-510", status: "open", text: "종료된 에이전트 기본 노출 범위: 최근 3개 유지 vs 활성만?" }
        ]
      },
      agents: [
        {
          id: "ag-mockup-v2",
          replyId: "ch-mockv2-66f3",
          roleTag: "mockup",
          label: "Overview v2 인터랙티브 목업 제작 워커",
          harness: "agy",
          harnessLabel: "Antigravity",
          tier: "agy.medium",
          effort: "high",
          model: "gemini-2.5-pro",
          status: "running",
          phase: "replying",
          phaseLabel: "응답 작성",
          toolPreview: "edit_file · ai-docs/assets/mockups/261205/overview-side-agents-v2/styles.css:214",
          liveSnippet: "Variant A/B/C 광폭 좌측 스크림 그리드(520~820px) 및 Tonal Bridge 연결선 구현 중",
          branch: "impl/develop/mockup-overview-side-agents-v2",
          dirty: { modified: 0, staged: 0, untracked: 4 },
          contextTokens: 57200,
          contextWindow: 200000,
          outputTps: 112.8,
          elapsedSec: 112,
          turns: 7,
          execJobs: { running: 0, failed: 0, summary: "" },
          mail: { unread: 1, held: 0, latest: "from lead: bound worktree key algebra-paternal-clubbing 사용" }
        },
        {
          id: "ag-style-audit",
          replyId: "ch-style-03a1",
          roleTag: "audit",
          label: "대시보드 Material 톤 토큰 감사기",
          harness: "werk",
          harnessLabel: "Werkschaft",
          tier: "werk.small",
          effort: "low",
          model: "werk-fast",
          status: "closed",
          phase: "idle",
          phaseLabel: "완료",
          toolPreview: "마지막 턴: dashboard-style.md 보더리스 톤 규칙 및 light-dark() 대조 검증 완료",
          liveSnippet: "0건 위반 — 카드 외곽선 없음, #16181c 입력 웰 및 tabular-nums 준수 확인",
          branch: "read-only",
          dirty: { modified: 0, staged: 0, untracked: 0 },
          contextTokens: 14800,
          contextWindow: 128000,
          outputTps: 0,
          elapsedSec: 38,
          turns: 2,
          execJobs: { running: 0, failed: 0, summary: "" },
          mail: { unread: 0, held: 0, latest: "" }
        }
      ]
    },
    {
      id: "topic-fe-failed",
      state: "awaiting-confirmation",
      quiet: false,
      title: "프론트엔드 TypeScript 번들 빌드 및 임베드 자산 동기화",
      recap: "overview_bay.ts 타입 불일치로 빌드가 실패해 중단됨. 타입 경로 탐색 결과를 반영해 재빌드 확인 필요.",
      timeAgo: "9분 전",
      badges: [
        { kind: "open", count: 1, label: "열린 질문 1" },
        { kind: "held", count: 1, label: "보류 1" }
      ],
      previewSnippet: {
        summary: "빌드 워커가 TS2345 타입 오류로 failed 상태입니다. explore 워커가 찾은 wslive.ts 정의를 넘겨 재시도할지 결정이 필요합니다.",
        asks: [
          { id: "Q-504", status: "open", text: "AgentRelationRow nullable 가드 추가 후 프론트엔드 번들을 재빌드할까요?" }
        ]
      },
      agents: [
        {
          id: "ag-fe-build-fail",
          replyId: "ch-febld-39c0",
          roleTag: "worker",
          label: "프론트엔드 TypeScript 번들 빌드 워커",
          harness: "claude",
          harnessLabel: "Claude Code",
          tier: "claude.medium",
          effort: "medium",
          model: "claude-sonnet-4-5",
          status: "failed",
          phase: "idle",
          phaseLabel: "실패 · 중단됨",
          toolPreview: "exec_shell · npm run build:dashboard (exit 2 · TS2345 overview_bay.ts:142)",
          liveSnippet: "error TS2345: Argument of type 'AgentRelationRow | undefined' is not assignable to parameter of type 'AgentNode'.",
          branch: "impl/develop/fe-overview-bay",
          dirty: { modified: 2, staged: 0, untracked: 1 },
          contextTokens: 94100,
          contextWindow: 200000,
          outputTps: 0,
          elapsedSec: 249,
          turns: 12,
          execJobs: { running: 0, failed: 1, summary: "npm run build:dashboard (exit 2)" },
          mail: { unread: 2, held: 0, latest: "from explore: AgentRelationRow 타입 정의 위치 전달" }
        },
        {
          id: "ag-fe-explore",
          replyId: "ch-exp-77d1",
          roleTag: "explore",
          label: "TypeScript wslive 타입 계약 탐색기",
          harness: "werk",
          harnessLabel: "Werkschaft",
          tier: "werk.small",
          effort: "low",
          model: "werk-fast",
          status: "idle",
          phase: "idle",
          phaseLabel: "유휴",
          toolPreview: "마지막 턴: frontend/src/types/wslive.ts:44 AgentRelationRow 정의 위치 전달 완료",
          liveSnippet: "parentId?: string 필드 누락으로 strictNullChecks 오류 발생 확인",
          branch: "read-only",
          dirty: { modified: 0, staged: 0, untracked: 0 },
          contextTokens: 16200,
          contextWindow: 128000,
          outputTps: 0,
          elapsedSec: 46,
          turns: 3,
          execJobs: { running: 0, failed: 0, summary: "" },
          mail: { unread: 0, held: 0, latest: "" }
        }
      ]
    },
    {
      id: "topic-quiet-wait",
      state: "waiting",
      quiet: true,
      title: "워크트리 풀 유휴 회수 임계값 45분 상향 (다음 마이너 보류)",
      recap: "연결된 에이전트가 없는 보류 토픽입니다. 좌측 스크림이 완전히 비어 있어 빈 공간 클릭-스루로 Overview가 즉시 닫힙니다.",
      timeAgo: "34분 전",
      badges: [
        { kind: "held", count: 1, label: "보류 1" }
      ],
      previewSnippet: {
        summary: "이 토픽에는 실행 중이거나 연결된 에이전트가 없습니다. 좌측 스크림의 빈 영역을 클릭하면 그대로 스크림 클릭-스루로 동작합니다.",
        asks: []
      },
      agents: []
    }
  ];

  var CONVO_MESSAGES = [
    {
      role: "user",
      time: "06:48",
      text: "v1에서는 왼쪽 스크림에 200~240px짜리 좁은 칩만 붙어서 정보가 너무 적었어. Overview가 열려 있을 때 왼쪽 스크림 전체가 500~960px 넘게 비어 있으니 가로 폭을 훨씬 공격적으로 쓰는 풍부한 맥락의 UI가 됐으면 좋겠어."
    },
    {
      role: "lead",
      time: "06:51",
      title: "v2 광폭 좌측 스크림 에이전트 베이 3종 비교 설계",
      body: "2~4열 레이아웃에서 `#bcol` 왼쪽의 어두운 스크림 전체(`520px~820px`)를 `.d-ov-scroll`에 투명 편입했습니다. `wslive.Agent`, `wsagent.State`, `wslive.Repo`, `execjob`, `wsmailbox`, `agent_relations` RAM 데이터만 사용해 0-IO로 렌더링합니다.",
      bullets: [
        "Variant A (Wide Telemetry Ribbons): 전체 한글 역할명, 실행 중 툴/인자, 브랜치·dirty, 컨텍스트 바를 2줄 와이드 리본으로 배치",
        "Variant B (2-Up Rich Agent Cards): 다중 에이전트를 2열 카드 클러스터(~360px)로 펼쳐 한눈에 스캔",
        "Variant C (Hero Active + History Strip): 실행/실패 워커는 와이드 히어로 카드로, 유휴/완료 에이전트는 컴팩트 스트립으로 분리"
      ]
    },
    {
      role: "user",
      time: "06:54",
      text: "좋아, 4열(1680px)·3열(1360px)·2열(1040px)·1열(640px 폴백)이랑 다크/라이트, 종료 에이전트 토글까지 바로 비교할 수 있게 v2 목업으로 올려줘."
    },
    {
      role: "lead",
      time: "06:56",
      title: "인터랙티브 v2 목업 준비 완료",
      body: "빈 스크림 영역은 `pointer-events: none` 투과를 유지해 어디를 눌러도 Overview가 닫히며, 각 에이전트 카드·자식 행 클릭 시 퀵 인스펙터에서 턴 중단·대화 이동·토픽 점프를 테스트할 수 있습니다."
    }
  ];

  var RAIL_WORKTREES = [
    {
      branch: "develop",
      workflow: "lead",
      sessions: [
        { id: "lead-main", name: "Werkschaft 통합 리드", harness: "agy", active: true, running: true },
        { id: "th-unified-71a2", name: "통합 카드 티켓 핸들러", harness: "claude", active: false, running: true, isChild: true },
        { id: "ch-sage-design-9c01", name: "Sage 설계 리뷰", harness: "codex", active: false, running: true, isChild: true }
      ]
    },
    {
      branch: "impl/develop/fix-gallery-width",
      workflow: "bugfix",
      sessions: [
        { id: "ch-fix-81c4", name: "갤러리 폭 버그수정", harness: "codex", active: false, running: true }
      ]
    },
    {
      branch: "impl/develop/mockup-overview-side-agents-v2",
      workflow: "mockup",
      sessions: [
        { id: "ch-mockv2-66f3", name: "Overview v2 목업 워커", harness: "agy", active: false, running: true }
      ]
    },
    {
      branch: "impl/develop/fe-overview-bay",
      workflow: "build",
      sessions: [
        { id: "ch-febld-39c0", name: "TS 번들 빌드 워커", harness: "claude", active: false, failed: true }
      ]
    }
  ];

  function clone(obj) {
    return JSON.parse(JSON.stringify(obj));
  }

  function flattenTopicAgents(topic, includeClosed) {
    var out = [];
    (topic.agents || []).forEach(function (ag) {
      if (!includeClosed && ag.status === "closed") return;
      out.push(ag);
    });
    return out;
  }

  function createAdapter() {
    var topics = clone(INITIAL_TOPICS);
    var listeners = [];

    function loadPrefs() {
      try {
        var raw = global.localStorage && global.localStorage.getItem(STORAGE_KEY);
        return raw ? JSON.parse(raw) : {};
      } catch (_) {
        return {};
      }
    }

    function savePrefs(patch) {
      try {
        if (!global.localStorage) return;
        var cur = loadPrefs();
        Object.keys(patch).forEach(function (k) { cur[k] = patch[k]; });
        global.localStorage.setItem(STORAGE_KEY, JSON.stringify(cur));
      } catch (_) {}
    }

    function emit(event, payload) {
      listeners.forEach(function (fn) {
        try { fn(event, payload); } catch (_) {}
      });
    }

    function forEachAgent(cb) {
      topics.forEach(function (t) {
        (t.agents || []).forEach(function (ag) {
          cb(ag, t, null);
          (ag.children || []).forEach(function (ch) {
            cb(ch, t, ag);
          });
        });
      });
    }

    function findAgentInternal(agentId) {
      var found = null;
      forEachAgent(function (ag, t, parent) {
        if (!found && ag.id === agentId) {
          found = { agent: ag, topic: t, parent: parent };
        }
      });
      return found;
    }

    return {
      getSnapshot: function () {
        return {
          topics: clone(topics),
          messages: clone(CONVO_MESSAGES),
          rail: clone(RAIL_WORKTREES),
          prefs: loadPrefs()
        };
      },
      savePrefs: savePrefs,
      flattenTopicAgents: flattenTopicAgents,
      tickElapsed: function () {
        var changed = false;
        forEachAgent(function (ag) {
          if (ag.status === "running") {
            ag.elapsedSec += 1;
            if (ag.outputTps > 0) {
              var delta = ((ag.elapsedSec % 3) - 1) * 1.4;
              ag.outputTps = Math.max(24, Math.round((ag.outputTps + delta) * 10) / 10);
            }
            changed = true;
          }
        });
        if (changed) emit("tick", { topics: clone(topics) });
      },
      interruptOrResumeAgent: function (agentId) {
        var f = findAgentInternal(agentId);
        if (!f) return null;
        var ag = f.agent;
        var action = "interrupted";
        if (ag.status === "running") {
          ag._savedPhase = ag.phase;
          ag._savedPhaseLabel = ag.phaseLabel;
          ag._savedTool = ag.toolPreview;
          ag._savedTps = ag.outputTps;
          ag.status = "idle";
          ag.phase = "idle";
          ag.phaseLabel = "중단됨 (유휴)";
          ag.toolPreview = "사용자 요청으로 턴이 중단되었습니다 — " + ag.toolPreview;
          ag.outputTps = 0;
          if (ag.execJobs && ag.execJobs.running > 0) {
            ag.execJobs.running = 0;
          }
        } else {
          action = "resumed";
          ag.status = "running";
          ag.phase = ag._savedPhase || "tool";
          ag.phaseLabel = ag._savedPhaseLabel || "도구 실행";
          if (ag._savedTool) ag.toolPreview = ag._savedTool;
          ag.outputTps = ag._savedTps || 84.5;
          ag.turns = (ag.turns || 1) + 1;
        }
        emit("topics:updated", { topics: clone(topics) });
        return { action: action, agent: clone(ag), topic: clone(f.topic) };
      },
      findAgent: function (agentId) {
        var f = findAgentInternal(agentId);
        if (!f) return null;
        return {
          agent: clone(f.agent),
          topic: clone(f.topic),
          parent: f.parent ? clone(f.parent) : null
        };
      },
      findTopic: function (topicId) {
        for (var i = 0; i < topics.length; i++) {
          if (topics[i].id === topicId) return clone(topics[i]);
        }
        return null;
      },
      jumpToTopic: function (topicId) {
        var topic = this.findTopic(topicId);
        return { ok: !!topic, topic: topic };
      },
      jumpToConversation: function (agentId) {
        var f = findAgentInternal(agentId);
        if (!f) return { ok: false };
        return {
          ok: true,
          replyId: f.agent.replyId,
          agent: clone(f.agent),
          topic: clone(f.topic)
        };
      },
      subscribe: function (fn) {
        if (typeof fn === "function") listeners.push(fn);
        return function () {
          listeners = listeners.filter(function (f) { return f !== fn; });
        };
      }
    };
  }

  global.MockOverviewV2Api = createAdapter();
})(window);
