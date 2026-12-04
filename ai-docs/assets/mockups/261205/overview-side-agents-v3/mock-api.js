/* Portable mock API adapter for Overview Side-Agents v3 interactive mockup.
 * Mirrors real daemon RAM structures (0-IO snapshot):
 *   agent_relations + wslive.Agent + wsagent.State + wslive.Repo + execjob + wsmailbox
 */
(function (global) {
  "use strict";

  var STORAGE_KEY = "ws.mock.overview_side_agents.v3";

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
          { id: "Q-518", status: "open", text: "Overview 좌측 에이전트 베이에서 부모→자식 계층을 기본 2단계 펼침으로 둘까요?" },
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
          v2PhaseLabel: "생각 중",
          toolPreview: "ws/tickets.sage_gate · landing: \"ready\" 완전성 판정 통합 중",
          liveSnippet: "Sage 설계 리뷰 응답(T0 호환성 확인) 수신 대기 중 — 수신 즉시 ready/ 승격 처리 예정",
          worktree: "orbit-flint-harbor",
          branch: "impl/develop/unified-card-dashboard",
          dirty: { modified: 4, staged: 1, untracked: 0 },
          commits: 3,
          ramMb: 44,
          contextTokens: 84000,
          contextWindow: 200000,
          compactionCount: 2,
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
              phaseLabel: "작업 중",
              v2PhaseLabel: "도구 실행",
              toolPreview: "read_file · agents-plugin-tool/internal/wsdashboard/overview.js:110-260",
              liveSnippet: "wsagent.State JSON 직렬화 필드 추가 시 구버전 클라이언트 T0 투명성 확인 중",
              worktree: "read-only",
              branch: "read-only",
              dirty: { modified: 0, staged: 0, untracked: 0 },
              commits: 0,
              ramMb: 28,
              contextTokens: 30720,
              contextWindow: 128000,
              compactionCount: 0,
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
              v2PhaseLabel: "완료",
              toolPreview: "마지막 턴: 티켓 Phase 1–3 검증 완료 · 누락 항목 없음",
              liveSnippet: "verdict: pass — 3개 Phase 모두 테스트 파일과 1:1 매핑됨",
              worktree: "read-only",
              branch: "read-only",
              dirty: { modified: 0, staged: 0, untracked: 0 },
              commits: 0,
              ramMb: 14,
              contextTokens: 38000,
              contextWindow: 200000,
              compactionCount: 0,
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
          phaseLabel: "대기",
          v2PhaseLabel: "유휴",
          toolPreview: "마지막 턴: overview_test.go 계약 검증 완료 · Critical 0건",
          liveSnippet: "라운드 1 리뷰 완료 — Minor 스타일 1건만 남고 Critical/Important 없음",
          worktree: "read-only",
          branch: "read-only",
          dirty: { modified: 0, staged: 0, untracked: 0 },
          commits: 0,
          ramMb: 22,
          contextTokens: 42240,
          contextWindow: 128000,
          compactionCount: 1,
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
          { id: "Q-512", status: "open", text: "1040px 2-col 전환 시 #bgal 숨김 트랜지션 지연을 제거할까요?" }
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
          phaseLabel: "작업 중",
          v2PhaseLabel: "도구 실행",
          toolPreview: "exec_shell · go test ./internal/wsdashboard -run TestGalleryWidth",
          liveSnippet: "=== RUN TestGalleryWidth_ResponsiveTabs — 1280px/1440px/1680px 그리드 단언 실행 중",
          worktree: "cedar-prism-latch",
          branch: "impl/develop/fix-gallery-width",
          dirty: { modified: 3, staged: 0, untracked: 1 },
          commits: 5,
          ramMb: 62,
          contextTokens: 156000,
          contextWindow: 200000,
          compactionCount: 4,
          outputTps: 96.4,
          elapsedSec: 134,
          turns: 18,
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
          phaseLabel: "대기",
          v2PhaseLabel: "메일 대기",
          toolPreview: "갤러리 CSS 패치 테스트 통과 후 스크린샷 diff 재실행 대기",
          liveSnippet: "직전 스냅샷 1280px에서 검증 완료 — 패치 완료 메일 수신 시 재검증",
          worktree: "cedar-prism-latch",
          branch: "impl/develop/fix-gallery-width",
          dirty: { modified: 0, staged: 0, untracked: 0 },
          commits: 5,
          ramMb: 19,
          contextTokens: 38000,
          contextWindow: 200000,
          compactionCount: 0,
          outputTps: 0,
          elapsedSec: 41,
          turns: 2,
          execJobs: { running: 0, failed: 0, summary: "" },
          mail: { unread: 0, held: 1, latest: "held: 버그수정 워커 테스트 결과 대기 중" }
        }
      ]
    },
    {
      id: "topic-mockup-v3",
      state: "discussing",
      quiet: false,
      title: "Overview 좌측 스크림 에이전트 베이 v3 (정돈 톤 & 컨텍스트 링)",
      recap: "Layout A 와이드 리본 구조를 유지하면서 다색 알약 노이즈를 제거하고 Session Rail 톤·컨텍스트 링·압축 횟수를 통합.",
      timeAgo: "방금",
      badges: [
        { kind: "open", count: 1, label: "열린 질문 1" },
        { kind: "done", count: 2, label: "완료된 결정 2" }
      ],
      previewSnippet: {
        summary: "v2의 알록달록한 배지·배경 틴트를 Session Rail 스타일의 차분한 모노/저채도 Material 표면으로 정돈하고, 라이브 펄스 도트와 컨텍스트 링에만 색채를 허용합니다.",
        asks: [
          { id: "Q-521", status: "open", text: "A1(정돈 톤: 라이브 도트+링 포인트)과 A2(초절제 모노) 중 기본값을 무엇으로 확정할까요?" }
        ]
      },
      agents: [
        {
          id: "ag-mockup-v3",
          replyId: "ch-mockv3-88a4",
          roleTag: "mockup",
          label: "Overview v3 정돈 톤 리본 목업 워커",
          harness: "agy",
          harnessLabel: "Antigravity",
          tier: "agy.medium",
          effort: "high",
          model: "gemini-2.5-pro",
          status: "running",
          phase: "replying",
          phaseLabel: "응답 중",
          v2PhaseLabel: "응답 작성",
          toolPreview: "edit_file · ai-docs/assets/mockups/261205/overview-side-agents-v3/styles.css",
          liveSnippet: "A1 정돈 톤 / A2 초절제 모노 / v2 원안 A 비교 전환 및 1280/1440 Chromium 검증 중",
          worktree: "astonish-spray-bonehead",
          branch: "impl/develop/mockup-overview-side-agents-v3",
          dirty: { modified: 2, staged: 0, untracked: 4 },
          commits: 2,
          ramMb: 36,
          contextTokens: 54000,
          contextWindow: 200000,
          compactionCount: 1,
          outputTps: 112.8,
          elapsedSec: 112,
          turns: 7,
          execJobs: { running: 0, failed: 0, summary: "" },
          mail: { unread: 1, held: 0, latest: "from lead: Session Rail 톤 매칭 및 컨텍스트 링 피드백 반영" }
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
          v2PhaseLabel: "완료",
          toolPreview: "마지막 턴: dashboard-style.md 보더리스 톤 규칙 및 다크/라이트 대조 검증",
          liveSnippet: "0건 위반 — 카드 외곽선 없음, #16181c 입력 웰 및 tabular-nums 준수 확인",
          worktree: "read-only",
          branch: "read-only",
          dirty: { modified: 0, staged: 0, untracked: 0 },
          commits: 0,
          ramMb: 11,
          contextTokens: 24320,
          contextWindow: 128000,
          compactionCount: 0,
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
          phaseLabel: "실패",
          v2PhaseLabel: "실패 · 중단됨",
          toolPreview: "exec_shell · npm run build:dashboard (exit 2 · TS2345 overview_bay.ts:142)",
          liveSnippet: "error TS2345: Argument of type 'AgentRelationRow | undefined' is not assignable to parameter of type 'AgentNode'.",
          worktree: "lumen-slate-anvil",
          branch: "impl/develop/fe-overview-bay",
          dirty: { modified: 2, staged: 0, untracked: 1 },
          commits: 7,
          ramMb: 51,
          contextTokens: 174000,
          contextWindow: 200000,
          compactionCount: 5,
          outputTps: 0,
          elapsedSec: 249,
          turns: 24,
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
          phaseLabel: "대기",
          v2PhaseLabel: "유휴",
          toolPreview: "마지막 턴: frontend/src/types/wslive.ts:44 정의 위치 전달 완료",
          liveSnippet: "parentId?: string 필드 누락으로 strictNullChecks 오류 발생 확인",
          worktree: "read-only",
          branch: "read-only",
          dirty: { modified: 0, staged: 0, untracked: 0 },
          commits: 0,
          ramMb: 16,
          contextTokens: 20480,
          contextWindow: 128000,
          compactionCount: 0,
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
      recap: "연결된 에이전트가 없는 보류 토픽입니다. 좌측 스크림 빈 공간 클릭-스루로 Overview가 즉시 닫힙니다.",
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
      time: "08:22",
      text: "Layout A 와이드 리본 구조는 아주 좋아. 그런데 v2가 너무 알록달록해서 오히려 눈에 잘 안 들어오네. 세션 레일처럼 차분하고 정돈된 톤으로 가고, 색채는 살아있는 상태 점(생각 중/작업 중)과 컨텍스트 링에만 남기자."
    },
    {
      role: "lead",
      time: "08:25",
      title: "v3 정돈 톤 와이드 리본 반영 사항",
      body: "Layout A의 0-프레임 스크롤 동기 광폭 리본 구조를 그대로 유지하면서 다색 배지·배경 틴트를 제거하고 Session Rail 수준의 차분한 Material 톤으로 정리했습니다.",
      bullets: [
        "A1 정돈 톤(추천) · A2 초절제 모노 · v2 원안 A 즉시 비교 전환",
        "하단 상태 줄: Session Rail 스타일의 담백한 '생각 중 / 작업 중 / 대기' 인라인 표기",
        "컨텍스트 윈도우 SVG 링 + '42% · 2회 압축' 형식의 압축 횟수 병기",
        "워크트리명, 브랜치, 수정 파일 수, 커밋 수, 0-IO 데몬 RAM 텔레메트리를 저채도 고정폭으로 정렬"
      ]
    },
    {
      role: "user",
      time: "08:30",
      text: "좋아. 다크/라이트 전환이랑 1280px, 1440px 뷰포트에서도 겹침 없이 깔끔하게 보이도록 v3 목업으로 정리해줘."
    }
  ];

  var RAIL_WORKTREES = [
    {
      branch: "develop",
      workflow: "lead",
      sessions: [
        { id: "lead-main", name: "Werkschaft 통합 리드", harness: "agy", active: true, running: true, act: "작업 중" },
        { id: "th-unified-71a2", name: "통합 카드 티켓 핸들러", harness: "claude", active: false, running: true, isChild: true, act: "생각 중" },
        { id: "ch-sage-design-9c01", name: "Sage 설계 리뷰", harness: "codex", active: false, running: true, isChild: true, act: "도구 실행" }
      ]
    },
    {
      branch: "impl/develop/fix-gallery-width",
      workflow: "bugfix",
      sessions: [
        { id: "ch-fix-81c4", name: "갤러리 폭 버그수정", harness: "codex", active: false, running: true, act: "작업 중" }
      ]
    },
    {
      branch: "impl/develop/mockup-overview-side-agents-v3",
      workflow: "mockup",
      sessions: [
        { id: "ch-mockv3-88a4", name: "Overview v3 목업 워커", harness: "agy", active: false, running: true, act: "응답 중" }
      ]
    },
    {
      branch: "impl/develop/fe-overview-bay",
      workflow: "build",
      sessions: [
        { id: "ch-febld-39c0", name: "TS 번들 빌드 워커", harness: "claude", active: false, failed: true, act: "실패" }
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

    function totalRamMb() {
      var sum = 0;
      forEachAgent(function (ag) {
        sum += ag.ramMb || 0;
      });
      return sum;
    }

    return {
      getSnapshot: function () {
        return {
          topics: clone(topics),
          messages: clone(CONVO_MESSAGES),
          rail: clone(RAIL_WORKTREES),
          totalRamMb: totalRamMb(),
          prefs: loadPrefs()
        };
      },
      savePrefs: savePrefs,
      flattenTopicAgents: flattenTopicAgents,
      totalRamMb: totalRamMb,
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
          ag._savedV2PhaseLabel = ag.v2PhaseLabel;
          ag._savedTool = ag.toolPreview;
          ag._savedTps = ag.outputTps;
          ag.status = "idle";
          ag.phase = "idle";
          ag.phaseLabel = "대기";
          ag.v2PhaseLabel = "중단됨 (유휴)";
          ag.toolPreview = "턴 중단됨 — " + ag.toolPreview;
          ag.outputTps = 0;
          if (ag.execJobs && ag.execJobs.running > 0) {
            ag.execJobs.running = 0;
          }
        } else {
          action = "resumed";
          ag.status = "running";
          ag.phase = ag._savedPhase || "tool";
          ag.phaseLabel = ag._savedPhaseLabel || "작업 중";
          ag.v2PhaseLabel = ag._savedV2PhaseLabel || "도구 실행";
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

  global.MockOverviewV3Api = createAdapter();
})(window);
