/* Portable mock API adapter for the Overview Side-Agents interactive mockup.
 * Decouples fixture state & async/subscription behavior from UI rendering.
 */
(function (global) {
  "use strict";

  var STORAGE_KEY = "ws.mock.overview_side_agents.v1";

  var INITIAL_TOPICS = [
    {
      id: "topic-ov-gutter",
      state: "implementing",
      quiet: false,
      title: "한눈에 보기(Overview) 좌측 여백 에이전트 칩 연동",
      recap: "2~4열 레이아웃에서 .d-ov-scroll을 좌측 스크림으로 224px 확장하여 토픽 행과 0프레임 지연 스크롤 동기화.",
      timeAgo: "방금",
      badges: [
        { kind: "open", count: 1, label: "열린 질문 1" },
        { kind: "done", count: 2, label: "완료된 결정 2" }
      ],
      previewSnippet: {
        summary: "좌측 스크림 영역(224px)을 .d-ov-scroll에 투명 편입해 토픽 카드와 1:1 행으로 정렬합니다. 빈 여백 클릭은 기존 스크림 클릭-스루로 동작해 오버뷰를 닫습니다.",
        asks: [
          { id: "Q-412", status: "open", text: "기본 칩 밀도는 Compact(1줄)로 두고 Rich(2줄)는 옵션으로 둘까요?" },
          { id: "Q-409", status: "done", text: "1열(모바일 탭) 폴백 위치는 카드 하단 푸터로 확정" }
        ]
      },
      agents: [
        {
          id: "ag-code-audit",
          role: "코드베이스 실사",
          harness: "agy",
          harnessLabel: "Antigravity",
          state: "running",
          tone: "blue",
          phaseLabel: "도구 실행 · rg",
          elapsedSec: 134,
          model: "gemini-2.5-pro",
          worktree: "impl/develop/overview-side-agents",
          statusLine: "rg -n \"d-ov-scroll|d-ov-scrim\" dashboard-overview.css overview.js",
          childSessionId: "ch-audit-92f1",
          turns: 6
        },
        {
          id: "ag-mockup-writer",
          role: "목업 제작",
          harness: "claude",
          harnessLabel: "Claude Code",
          state: "running",
          tone: "blue",
          phaseLabel: "응답 작성 중",
          elapsedSec: 248,
          model: "claude-sonnet-4-5",
          worktree: "astonish-spray-bonehead",
          statusLine: "overview-side-agents/styles.css 토큰 및 2-트랙 그리드 구현 중",
          childSessionId: "ch-mockup-41a8",
          turns: 11
        },
        {
          id: "ag-scrim-verify",
          role: "스크림 투과 검증",
          harness: "codex",
          harnessLabel: "Codex CLI",
          state: "running",
          tone: "amber",
          phaseLabel: "승인 대기",
          elapsedSec: 102,
          model: "gpt-5-codex",
          worktree: "astonish-spray-bonehead",
          statusLine: "좌측 224px 거터 빈 영역 pointer-events 투과 테스트 실행 승인 요청",
          childSessionId: "ch-scrim-77b3",
          turns: 4
        },
        {
          id: "ag-css-token",
          role: "CSS 토큰 감사",
          harness: "werk",
          harnessLabel: "Werkschaft",
          state: "waiting",
          tone: "neutral",
          phaseLabel: "대기 중",
          elapsedSec: 52,
          model: "werk-fast",
          worktree: "shared",
          statusLine: "dashboard-style.md 보더리스 톤 규칙 대조 대기",
          childSessionId: "ch-token-19c4",
          turns: 2
        },
        {
          id: "ag-a11y-kb",
          role: "키보드 탐색 검증",
          harness: "claude",
          harnessLabel: "Claude Code",
          state: "closed",
          tone: "ok",
          phaseLabel: "완료",
          elapsedSec: 79,
          model: "claude-haiku-4-5",
          worktree: "shared",
          statusLine: "ArrowUp/Down 로빙 포커스 및 Tab 칩 이동 충돌 없음 확인",
          childSessionId: "ch-a11y-05d2",
          turns: 3
        }
      ]
    },
    {
      id: "topic-sage-review",
      state: "researching",
      quiet: false,
      title: "Sage 설계 리뷰 및 호환성 티어(T0) 검토",
      recap: "오버뷰 상태 payload에 topic_id ↔ child_session 매핑을 추가할 때 구버전 클라이언트의 T0 투명 호환 여부 확인.",
      timeAgo: "3분 전",
      badges: [
        { kind: "ack", count: 1, label: "확인됨 1" }
      ],
      previewSnippet: {
        summary: "기존 /api/overview 스냅샷 필드에 optional related_agents 배열을 추가해도 구버전 UI는 알 수 없는 필드를 무시하므로 T0 호환성을 유지합니다.",
        asks: [
          { id: "Q-405", status: "ack", text: "Compatibility Tier: T0 (transparent) 확정" }
        ]
      },
      agents: [
        {
          id: "ag-sage-design",
          role: "Sage 설계 리뷰",
          harness: "claude",
          harnessLabel: "Claude Code",
          state: "running",
          tone: "blue",
          phaseLabel: "분석 중",
          elapsedSec: 115,
          model: "claude-opus-4-5",
          worktree: "read-only",
          statusLine: "release-compatibility.md T0 시나리오 및 tracker 이벤트 역직렬화 검토 중",
          childSessionId: "ch-sage-88e0",
          turns: 5
        },
        {
          id: "ag-schema-trace",
          role: "API 스키마 추적",
          harness: "codex",
          harnessLabel: "Codex CLI",
          state: "closed",
          tone: "ok",
          phaseLabel: "완료",
          elapsedSec: 190,
          model: "gpt-5-codex",
          worktree: "read-only",
          statusLine: "overview_state.go 엔드포인트 및 SSE 델타 페이로드 매핑 정리 완료",
          childSessionId: "ch-schema-33a9",
          turns: 7
        }
      ]
    },
    {
      id: "topic-chip-density",
      state: "discussing",
      quiet: false,
      title: "에이전트 칩 밀도: Compact vs Rich 선택 기준",
      recap: "기본 상태에서는 1줄 Compact로 스캔 속도를 높이고, 2줄 Rich 모드는 하네스·상태·경과시간까지 노출할지 논의 중.",
      timeAgo: "8분 전",
      badges: [
        { kind: "open", count: 2, label: "열린 질문 2" },
        { kind: "held", count: 1, label: "보류 1" }
      ],
      previewSnippet: {
        summary: "좌측 스크림 위 224px 공간은 대화 버블 위를 지나가므로 시각적 무게를 줄이는 것이 중요합니다. Compact는 역할명+상태점만으로 깔끔하며, Rich는 다중 하네스 구분에 유리합니다.",
        asks: [
          { id: "Q-398", status: "open", text: "4개 이상 에이전트가 붙은 토픽에서 +N 오버플로우 임계값을 2개로 할지 3개로 할지?" },
          { id: "Q-399", status: "open", text: "Compact 칩에도 호버 시 툴팁/미니 하네스 색상을 넣을까요?" }
        ]
      },
      agents: [
        {
          id: "ag-ux-density",
          role: "UX 밀도 비교",
          harness: "agy",
          harnessLabel: "Antigravity",
          state: "running",
          tone: "amber",
          phaseLabel: "검토 요청",
          elapsedSec: 47,
          model: "gemini-2.5-flash",
          worktree: "read-only",
          statusLine: "224px 거터 폭 내 한국어 역할명 8~12자 칩 줄바꿈 한계 측정 완료",
          childSessionId: "ch-ux-61c2",
          turns: 3
        }
      ]
    },
    {
      id: "topic-ts-build",
      state: "awaiting-confirmation",
      quiet: false,
      title: "프론트엔드 TypeScript 빌드 파이프라인 점검",
      recap: "frontend/ 빌드 산출물과 generated_assets.go 해시 일치 검증 완료. 최종 승인 대기 중.",
      timeAgo: "14분 전",
      badges: [
        { kind: "done", count: 3, label: "완료된 결정 3" }
      ],
      previewSnippet: {
        summary: "esbuild 번들링 및 asset manifest 재생성이 오류 없이 완료되었고 Go 임베드 테스트 42건 모두 통과했습니다.",
        asks: [
          { id: "Q-391", status: "done", text: "overview-agents.ts 모듈 분리 및 ES6 타겟 유지" }
        ]
      },
      agents: [
        {
          id: "ag-impl-worker",
          role: "구현 워커",
          harness: "werk",
          harnessLabel: "Werkschaft",
          state: "waiting",
          tone: "neutral",
          phaseLabel: "대기 중",
          elapsedSec: 372,
          model: "werk-pro",
          worktree: "impl/develop/fe-pipeline",
          statusLine: "리드 브랜치 머지 승인 대기 중 (작업 커밋 3건 준비됨)",
          childSessionId: "ch-impl-20f7",
          turns: 14
        },
        {
          id: "ag-test-runner",
          role: "단위 테스트 러너",
          harness: "pi-rpc",
          harnessLabel: "Pi RPC",
          state: "closed",
          tone: "ok",
          phaseLabel: "완료",
          elapsedSec: 124,
          model: "pi-fast",
          worktree: "impl/develop/fe-pipeline",
          statusLine: "go test ./internal/wsdashboard/... 42 passed, 0 failed",
          childSessionId: "ch-test-11b0",
          turns: 2
        }
      ]
    },
    {
      id: "topic-1col-fallback",
      state: "implementing",
      quiet: false,
      title: "모바일 1열 탭 전환 시 오버뷰 카드 내 폴백 배치",
      recap: "좌측 스크림 거터가 없는 1열 뷰에서는 각 오버뷰 카드 하단에 컴팩트 에이전트 칩 줄로 폴백 표시.",
      timeAgo: "21분 전",
      badges: [
        { kind: "open", count: 1, label: "열린 질문 1" }
      ],
      previewSnippet: {
        summary: "좁은 화면(< 760px 또는 탭 모드)에서는 대화 컬럼이 숨겨지므로 카드 내부 하단(.d-ov-card-agents)으로 칩이 자동 재배치됩니다.",
        asks: [
          { id: "Q-388", status: "open", text: "1열 폴백에서는 최대 3개까지 1줄 표시 후 +N으로 접을까요?" }
        ]
      },
      agents: [
        {
          id: "ag-rwd-worker",
          role: "반응형 레이아웃 워커",
          harness: "claude",
          harnessLabel: "Claude Code",
          state: "running",
          tone: "blue",
          phaseLabel: "CSS 편집 중",
          elapsedSec: 209,
          model: "claude-sonnet-4-5",
          worktree: "impl/develop/mobile-ov",
          statusLine: "dashboard-overview.css 1-col @media 분기 및 카드 내부 칩 간격 조정",
          childSessionId: "ch-rwd-55e1",
          turns: 8
        },
        {
          id: "ag-touch-audit",
          role: "터치 타겟 실사",
          harness: "codex",
          harnessLabel: "Codex CLI",
          state: "waiting",
          tone: "neutral",
          phaseLabel: "대기 중",
          elapsedSec: 65,
          model: "gpt-5-codex",
          worktree: "read-only",
          statusLine: "칩 클릭 영역 vs 카드 점프 클릭 이벤트 전파 차단(stopPropagation) 확인 대기",
          childSessionId: "ch-touch-90d4",
          turns: 1
        },
        {
          id: "ag-visual-diff",
          role: "스크린샷 비교",
          harness: "agy",
          harnessLabel: "Antigravity",
          state: "closed",
          tone: "fail",
          phaseLabel: "경고 · 재확인",
          elapsedSec: 58,
          model: "gemini-2.5-flash",
          worktree: "read-only",
          statusLine: "375px 뷰포트에서 긴 한국어 역할명 칩 flex-wrap 확인됨 → max-width 보정 필요",
          childSessionId: "ch-vis-74c8",
          turns: 3
        }
      ]
    },
    {
      id: "topic-worktree-ttl",
      state: "waiting",
      quiet: false,
      title: "워크트리 풀 자동 회수 유휴 타임아웃 완화",
      recap: "비활성 풀드 워크트리 유휴 회수 주기를 30분에서 45분으로 조정하는 안은 다음 마이너 릴리스로 보류.",
      timeAgo: "39분 전",
      badges: [
        { kind: "held", count: 1, label: "보류 1" }
      ],
      previewSnippet: {
        summary: "연결된 에이전트가 없는 일반 보류 토픽입니다. 좌측 에이전트 거터가 비어 있어 빈 공간 클릭 시 그대로 스크림 클릭-스루로 동작합니다.",
        asks: []
      },
      agents: []
    },
    {
      id: "topic-rail-fold",
      state: "closed",
      quiet: false,
      title: "좌측 세션 레일 워크트리 헤더 접기/펼치기 거터 토글",
      recap: "워크트리 .wthd 좌측 거터 토글 추가 및 접힘 상태 localStorage 영속화 구현 완료.",
      timeAgo: "1시간 전",
      badges: [
        { kind: "done", count: 2, label: "완료된 결정 2" },
        { kind: "ack", count: 1, label: "확인됨 1" }
      ],
      previewSnippet: {
        summary: "완료 및 닫힘 상태의 토픽입니다. 완료된 서브에이전트 기록은 차분한 투명도로 축소 표시됩니다.",
        asks: []
      },
      agents: [
        {
          id: "ag-rail-ui",
          role: "레일 UI 워커",
          harness: "claude",
          harnessLabel: "Claude Code",
          state: "closed",
          tone: "ok",
          phaseLabel: "완료",
          elapsedSec: 340,
          model: "claude-sonnet-4-5",
          worktree: "impl/develop/rail-fold",
          statusLine: "rail.js 접힘 상태 복원 및 테스트 커밋 완료 (42f9a1c)",
          childSessionId: "ch-rail-12a3",
          turns: 9
        },
        {
          id: "ag-rail-review",
          role: "코드 리뷰어 (lite)",
          harness: "codex",
          harnessLabel: "Codex CLI",
          state: "closed",
          tone: "ok",
          phaseLabel: "완료",
          elapsedSec: 72,
          model: "gpt-5-codex",
          worktree: "read-only",
          statusLine: "Critical/Important 결함 없음 · 머지 승인",
          childSessionId: "ch-rev-88f2",
          turns: 2
        }
      ]
    },
    {
      id: "topic-bootstrap-quiet",
      state: "closed",
      quiet: true,
      title: "초기 대시보드 SSE 스트림 및 보드 스냅샷 복구",
      recap: "세션 전환 후 14ms 이내 초기 스냅샷 복원 확인.",
      timeAgo: "2시간 전",
      badges: [],
      previewSnippet: {
        summary: "조용한(quiet) 완료 토픽입니다.",
        asks: []
      },
      agents: []
    }
  ];

  var CONVO_MESSAGES = [
    {
      role: "user",
      time: "06:28",
      text: "한눈에 보기(Overview) 모드를 켰을 때 각 토픽 카드에 붙은 관련 에이전트들이 왼쪽 스크림 여백에 나란히 보이면 좋겠어. 스크롤할 때 어긋나지 않게!"
    },
    {
      role: "lead",
      time: "06:31",
      title: "좌측 스크림 여백 통합 스크롤 설계안",
      body: "2~4열 레이아웃에서 대화 컬럼(`>= 320px`)이 보드 왼쪽의 어두운 스크림 아래에 위치합니다. `.d-ov-scroll`을 왼쪽으로 `224px` 투명 확장하면 **[우측 정렬 에이전트 칩 | 토픽 카드]**가 같은 스크롤 컨테이너를 공유해 **0프레임 지연**으로 함께 스크롤됩니다.",
      bullets: [
        "빈 왼쪽 여백 클릭은 기존 스크림 클릭-스루로 동작해 Overview를 닫음",
        "에이전트 칩 클릭 시 상태·경과시간·최근 로그 팝오버 표시 및 자식 세션 이동",
        "1열 모바일 탭에서는 카드 하단 푸터에 컴팩트 칩 줄로 자동 폴백"
      ]
    },
    {
      role: "user",
      time: "06:36",
      text: "좋아, Compact(1줄+오버플로우)랑 Rich(2줄 하네스·상태) 스타일도 비교해볼 수 있게 인터랙티브 목업으로 만들어줘."
    },
    {
      role: "lead",
      time: "06:41",
      title: "인터랙티브 목업 구성 및 검증",
      body: "실제 대시보드 CSS 토큰(`dashboard-overview.css`, `dashboard-style.md`)을 기준으로 4열/3열/2열/1열 레이아웃, 다크/라이트 테마, 실행 중 필터, 스크림 클릭-스루 토스트를 모두 테스트할 수 있도록 구성했습니다."
    }
  ];

  var RAIL_WORKTREES = [
    {
      branch: "impl/develop/overview-side-agents",
      workflow: "overview-mockup",
      sessions: [
        { id: "lead-main", name: "오버뷰 사이드 에이전트 설계", harness: "agy", active: true, running: true, children: 5 },
        { id: "ch-audit-92f1", name: "코드베이스 실사", harness: "agy", active: false, running: true, isChild: true },
        { id: "ch-mockup-41a8", name: "목업 제작", harness: "claude", active: false, running: true, isChild: true },
        { id: "ch-scrim-77b3", name: "스크림 투과 검증", harness: "codex", active: false, running: true, perm: true, isChild: true }
      ]
    },
    {
      branch: "develop",
      workflow: "dashboard-core",
      sessions: [
        { id: "dev-sage", name: "Sage 설계 리뷰 스레드", harness: "claude", active: false, running: true, children: 2 },
        { id: "dev-rail", name: "레일 거터 토글 머지", harness: "werk", active: false, running: false, children: 0 }
      ]
    }
  ];

  function clone(obj) {
    return JSON.parse(JSON.stringify(obj));
  }

  function createAdapter() {
    var topics = clone(INITIAL_TOPICS);
    var listeners = [];
    var simIdleMode = false;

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
      } catch (_) { /* ignore storage restrictions in opaque iframe */ }
    }

    function emit(event, payload) {
      listeners.forEach(function (fn) {
        try { fn(event, payload); } catch (_) {}
      });
    }

    return {
      getSnapshot: function () {
        return {
          topics: clone(topics),
          messages: clone(CONVO_MESSAGES),
          rail: clone(RAIL_WORKTREES),
          simIdleMode: simIdleMode,
          prefs: loadPrefs()
        };
      },
      savePrefs: savePrefs,
      tickElapsed: function () {
        var changed = false;
        topics.forEach(function (t) {
          t.agents.forEach(function (ag) {
            if (ag.state === "running") {
              ag.elapsedSec += 1;
              changed = true;
            }
          });
        });
        if (changed) emit("tick", { topics: clone(topics) });
      },
      toggleSimMode: function () {
        simIdleMode = !simIdleMode;
        topics.forEach(function (t) {
          t.agents.forEach(function (ag, idx) {
            if (simIdleMode) {
              if (ag.state === "running") {
                ag._wasRunning = true;
                ag._prevTone = ag.tone;
                ag._prevPhase = ag.phaseLabel;
                ag.state = idx % 2 === 0 ? "waiting" : "closed";
                ag.tone = ag.state === "waiting" ? "neutral" : "ok";
                ag.phaseLabel = ag.state === "waiting" ? "유휴 대기" : "완료";
              }
            } else if (ag._wasRunning) {
              ag.state = "running";
              ag.tone = ag._prevTone || "blue";
              ag.phaseLabel = ag._prevPhase || "실행 중";
              delete ag._wasRunning;
            }
          });
        });
        emit("topics:updated", { topics: clone(topics), simIdleMode: simIdleMode });
        return { simIdleMode: simIdleMode, topics: clone(topics) };
      },
      toggleAgentState: function (agentId) {
        var updated = null;
        topics.forEach(function (t) {
          t.agents.forEach(function (ag) {
            if (ag.id !== agentId) return;
            if (ag.state === "running") {
              ag.state = "waiting";
              ag.tone = "neutral";
              ag.phaseLabel = "대기 중";
            } else if (ag.state === "waiting") {
              ag.state = "closed";
              ag.tone = "ok";
              ag.phaseLabel = "완료";
            } else {
              ag.state = "running";
              ag.tone = "blue";
              ag.phaseLabel = "재실행 중";
            }
            updated = clone(ag);
          });
        });
        if (updated) emit("topics:updated", { topics: clone(topics), simIdleMode: simIdleMode });
        return updated;
      },
      findAgent: function (agentId) {
        for (var i = 0; i < topics.length; i++) {
          var t = topics[i];
          for (var j = 0; j < t.agents.length; j++) {
            if (t.agents[j].id === agentId) {
              return { agent: clone(t.agents[j]), topic: clone(t) };
            }
          }
        }
        return null;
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
      jumpToChildSession: function (agentId) {
        var found = this.findAgent(agentId);
        if (!found) return { ok: false, error: "agent not found" };
        return {
          ok: true,
          sessionId: found.agent.childSessionId,
          agent: found.agent,
          topic: found.topic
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

  global.MockOverviewApi = createAdapter();
})(window);
