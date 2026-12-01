(function () {
  "use strict";

  var SCENARIOS = [
    {
      id: "streaming",
      presetLabel: "1. 실행 중 · 스트리밍",
      harness: "claude",
      harnessName: "Claude",
      title: "인증 미들웨어 리팩토링",
      replyId: "a8f2c9",
      branch: "impl/develop/auth-mw",
      worktreeGroup: "impl",
      statusKind: "running",
      statusLabel: "실행 중",
      railPreview: "JWT 검증 미들웨어 구현 중…",
      railTime: "4초",
      working: true,
      subagentOrb: true,
      model: "claude-opus-4-6",
      modelFallback: false,
      effort: "high",
      context: {
        pct: 72,
        tokens: "144k / 200k",
        softPct: 80,
        cache: "캐시 84%",
        level: "warn",
        note: "소프트 컴팩션 임계치(80%) 근접"
      },
      metrics: {
        tps: 68,
        turns: 14,
        subagents: 2,
        execs: 1
      },
      activity: {
        isPerm: false,
        caption: "Phase 2: JWT 검증 미들웨어 구현 및 통합 테스트",
        tools: ["ws/exec.run · w5090 검증"],
        children: ["코드베이스 탐색", "테스트 러너"],
        execs: ["exec #4 · go test ./..."],
        boardTopic: null
      },
      lastUser: {
        origin: "화이트보드",
        text: "기존 세션 토큰 검증 로직을 미들웨어로 분리하고 만료·서명 오류 케이스까지 단위 테스트로 묶어서 w5090 환경에서 검증해 주세요."
      },
      lastAgent: {
        streaming: true,
        text: "VerifyToken 미들웨어를 auth/middleware.go로 분리했고 만료·변조 토큰 6건의 테스트를 통과했습니다. 현재 w5090 원격 검증 러너 결과를 수집 중입니다…"
      },
      footer: {
        recent: "최근 활동 4초 전",
        started: "시작 11:04",
        ref: "impl/develop/auth-mw"
      },
      oldMeta: "높이 ~328px · 테두리 KPI 3칸",
      newMeta: "높이 ~360px · 핵심 브리핑 4-섹션",
      compareDelta: ["KPI 1px 테두리 제거", "실시간 작업·대화 문맥 즉시 파악"],
      oldNotes: [
        "3개 KPI 카드 각각 1px 테두리 박스로 시각적 잡음 유발",
        "현재 어떤 도구를 실행 중인지, 직전 대화가 무엇인지 알 수 없음",
        "등록·최근 스냅샷 등 디버그용 타임스탬프가 하단을 차지"
      ],
      newNotes: [
        "<strong>무테두리 토널 지표 스트립</strong>으로 출력 속도·턴·하위 에이전트를 한 줄 정리",
        "<strong>하고 있는 일</strong>에서 실행 중인 도구·하위 에이전트·exec 상태를 즉시 확인",
        "<strong>마지막 유저/에이전트 교환</strong> 2~3줄 미리보기로 클릭 없이 맥락 파악"
      ]
    },
    {
      id: "agy_fallback",
      presetLabel: "2. AgY · 설정 모델 폴백",
      harness: "agy",
      harnessName: "AgY",
      title: "화이트보드 레이아웃 정리",
      replyId: "c41d0e",
      branch: "develop",
      worktreeGroup: "develop",
      statusKind: "waiting",
      statusLabel: "대기 중",
      railPreview: "유저: 레일 호버 카드 4-섹션 시안 반영해줘",
      railTime: "1분",
      working: false,
      subagentOrb: false,
      model: "gemini-4-neon",
      modelFallback: true,
      effort: null,
      context: {
        pct: 38,
        tokens: "76k / 200k",
        softPct: 80,
        cache: "캐시 62%",
        level: "normal",
        note: null
      },
      metrics: {
        tps: 42,
        turns: 6,
        subagents: 0,
        execs: 0
      },
      activity: {
        isPerm: false,
        caption: null,
        tools: [],
        children: [],
        execs: [],
        boardTopic: "화이트보드: (1898)=a 세션 레일 호버 카드 4-섹션 브리핑 확정"
      },
      lastUser: {
        origin: "터미널",
        text: "대시보드 스타일 가이드를 기준으로 레일 호버 카드 4-섹션 시안을 만들고 다크 테마 토널 계층이 깨지지 않게 정리해 줘."
      },
      lastAgent: {
        streaming: false,
        text: "styles.css의 토널 서피스 토큰(--wb-card, --wb-well)을 맞추고 5가지 시나리오 프리셋과 비교 토글을 연결했습니다. 확인 후 다음 지시를 기다리고 있습니다."
      },
      footer: {
        recent: "최근 활동 1분 전",
        started: "시작 10:42",
        ref: "develop"
      },
      oldMeta: "높이 ~318px · \"알 수 없음\" 모델 박스 낭비",
      newMeta: "높이 ~312px · 인라인 폴백 배지",
      compareDelta: ["\"알 수 없음\" 대형 박스 제거", "설정 모델 인라인 폴백 (설정)"],
      oldNotes: [
        "런타임 출력 관측 전이라 거대한 \"출력에서 확인된 모델: 알 수 없음\" 박스 출력",
        "실제로 설정된 모델(gemini-4-neon) 정보가 카드에 전혀 드러나지 않음",
        "하위 에이전트가 0인데도 빈 \"—\" 테두리 박스를 1칸 점유"
      ],
      newNotes: [
        "<strong>인라인 설정 폴백 배지</strong> <code>gemini-4-neon (설정)</code>으로 1줄 요약",
        "유휴 상태에서는 <strong>최신 화이트보드 토픽 헤드라인</strong>을 자동 표시",
        "비어 있는 하위 에이전트/exec 지표는 숨겨 불필요한 빈 칸 제거"
      ]
    },
    {
      id: "approval",
      presetLabel: "3. 승인 대기 (권한 요청)",
      harness: "codex",
      harnessName: "Codex",
      title: "마이그레이션 스크립트 실행",
      replyId: "e73b19",
      branch: "chore/db-reset",
      worktreeGroup: "develop",
      statusKind: "perm",
      statusLabel: "승인 대기",
      railPreview: "exec.shell · rm -rf ./tmp/build-cache && make migrate",
      railTime: "18초",
      working: false,
      subagentOrb: false,
      model: "gpt-5.6-luna",
      modelFallback: false,
      effort: "medium",
      context: {
        pct: 89,
        tokens: "178k / 200k",
        softPct: 80,
        cache: "캐시 71%",
        level: "hot",
        note: "소프트 임계치(80%) 초과 · 컴팩션 임박"
      },
      metrics: {
        tps: 54,
        turns: 23,
        subagents: 0,
        execs: 1
      },
      activity: {
        isPerm: true,
        caption: "Phase 3: 로컬 캐시 초기화 후 스키마 마이그레이션 적용",
        permTool: "ws/exec.shell",
        permArgs: "rm -rf ./tmp/build-cache && make migrate",
        tools: [],
        children: [],
        execs: ["exec #2 · postgres-local"],
        boardTopic: null
      },
      lastUser: {
        origin: "화이트보드",
        text: "로컬 테스트 DB 마이그레이션 전에 빌드 캐시를 정리하고 새 인덱스 스키마가 에러 없이 적용되는지 확인해 주세요."
      },
      lastAgent: {
        streaming: false,
        text: "마이그레이션 SQL 검증을 마쳤습니다. ./tmp/build-cache 정리와 make migrate 실행을 위해 셸 권한 승인을 요청했습니다."
      },
      footer: {
        recent: "최근 활동 18초 전",
        started: "시작 09:51",
        ref: "chore/db-reset"
      },
      oldMeta: "높이 ~334px · 어떤 명령 승인인지 미표시",
      newMeta: "높이 ~358px · 권한 요청 도구/명령 강조",
      compareDelta: ["승인 대기 도구·인자 즉시 노출", "89% 컴팩션 임박 경고 강조"],
      oldNotes: [
        "상단 칩에 \"승인 대기\"만 뜨고 실제 어떤 도구·명령이 막혔는지 보이지 않음",
        "세션을 클릭해 열기 전까지 위험 명령인지 단순 조회인지 판단 불가",
        "89% 높은 컨텍스트와 3개 KPI 박스 테두리가 서로 경쟁"
      ],
      newNotes: [
        "<strong>하고 있는 일</strong>에 앰버 토널 강조로 <code>ws/exec.shell</code> 승인 명령 즉시 표시",
        "컨텍스트 바가 80% 소프트 틱을 넘어 <strong>컴팩션 임박</strong> 상태를 선명히 전달",
        "직전 유저 지시와 에이전트 요청 이유를 함께 읽어 바로 승인 여부 판단 가능"
      ]
    },
    {
      id: "idle",
      presetLabel: "4. 유휴 / 대기 중",
      harness: "werk",
      harnessName: "Werk",
      title: "대시보드 CSS 토큰 감사",
      replyId: "91ab44",
      branch: "fix/css-tokens",
      worktreeGroup: "develop",
      statusKind: "waiting",
      statusLabel: "대기 중",
      railPreview: "최근: 색상 대비 및 border-radius 점검 완료",
      railTime: "7분",
      working: false,
      subagentOrb: false,
      model: "claude-sonnet-4-6",
      modelFallback: false,
      effort: null,
      context: {
        pct: 51,
        tokens: "102k / 200k",
        softPct: 80,
        cache: "캐시 91%",
        level: "normal",
        note: null
      },
      metrics: {
        tps: 81,
        turns: 9,
        subagents: 0,
        execs: 0
      },
      activity: {
        isPerm: false,
        caption: null,
        tools: [],
        children: [],
        execs: [],
        boardTopic: "화이트보드: (1899)=a 무테두리 Material 토널 지표 스트립 확정"
      },
      lastUser: {
        origin: "화이트보드",
        text: "dashboard-rail-popovers.css에 남아 있는 1px 실선 테두리 사용처를 전부 훑어서 무테두리 토널 규칙과 어긋나는 곳만 추려 줘."
      },
      lastAgent: {
        streaming: false,
        text: ".shp-stat과 .shp-note에 남아 있던 1px inset 테두리 4곳을 확인했습니다. 보드에 인라인 칩 전환안을 올려 두었으니 검토 후 알려주세요."
      },
      footer: {
        recent: "최근 활동 7분 전",
        started: "시작 10:15",
        ref: "fix/css-tokens"
      },
      oldMeta: "높이 ~310px · 마지막 대화 내용 부재",
      newMeta: "높이 ~310px · 동일한 높이, 정보량 2배",
      compareDelta: ["같은 높이에 대화 맥락 + 보드 헤드라인 포함", "불필요한 디버그 푸터 정리"],
      oldNotes: [
        "유휴 상태에서 \"하위 에이전트 —\" 같은 의미 없는 빈 통계 박스 차지",
        "세션이 어떤 대화를 끝내고 대기 중인지 전혀 알 수 없음"
      ],
      newNotes: [
        "거의 같은 카드 높이 안에서 <strong>최신 화이트보드 토픽 + 직전 문답</strong>을 모두 제공",
        "<code>81 t/s · 9턴</code> 인라인 스트립으로 핵심 수치만 깔끔하게 유지"
      ]
    },
    {
      id: "sparse_ended",
      presetLabel: "5. 외부 · 종료 세션 (희소)",
      harness: "pi-rpc",
      harnessName: "pi-rpc",
      title: "legacy-parser-check",
      replyId: "9f3a02",
      branch: null,
      worktreeGroup: "ended",
      statusKind: "ended",
      statusLabel: "종료됨",
      railPreview: "종료 코드 0 · 2시간 전",
      railTime: "2시간",
      working: false,
      subagentOrb: false,
      model: null,
      modelFallback: false,
      effort: null,
      context: null,
      metrics: {
        tps: null,
        turns: 12,
        subagents: 0,
        execs: 0
      },
      activity: null,
      lastUser: {
        origin: "터미널",
        text: "구형 JSONL 파서에서 빈 타임스탬프 라인이 들어올 때 패닉이 나는지 회귀 케이스만 돌려보고 결과 요약해 줘."
      },
      lastAgent: {
        streaming: false,
        text: "빈 타임스탬프 3개 샘플을 포함해 전체 파서 테스트 28건을 모두 통과했습니다. 추가 수정 사항은 없어 세션을 종료합니다."
      },
      footer: {
        recent: "최근 활동 2시간 전",
        started: "시작 09:12",
        ref: "sess-9f3a"
      },
      oldMeta: "높이 ~275px · \"알 수 없음\" + \"—\" 도배",
      newMeta: "높이 ~196px · 빈 섹션 자동 숨김 (-29%)",
      compareDelta: ["수직 공간 약 29% 절감", "\"알 수 없음\" · \"—\" 박스 100% 제거"],
      oldNotes: [
        "모델 없음 → \"출력에서 확인된 모델: 알 수 없음\" 회색 박스가 상단 점유",
        "컨텍스트 없음 → \"컨텍스트 알 수 없음\" 문구 별도 노출",
        "속도·턴·하위 에이전트 3칸 모두 \"— / — / —\" 빈 박스만 크게 표시"
      ],
      newNotes: [
        "<strong>모델·컨텍스트·하고 있는 일</strong>이 비어 있을 때 영역 자체를 깔끔히 생략",
        "알려진 <code>12턴</code>과 마지막 문답·종료 시각만 남아 훨씬 간결하고 정돈된 카드"
      ]
    }
  ];

  var state = {
    view: "rework",
    pinnedId: "streaming",
    hoverId: null
  };

  function esc(str) {
    return String(str == null ? "" : str)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function svgIcon(id) {
    return '<svg class="i" aria-hidden="true"><use href="#' + id + '"/></svg>';
  }

  function getScenario(id) {
    for (var i = 0; i < SCENARIOS.length; i++) {
      if (SCENARIOS[i].id === id) return SCENARIOS[i];
    }
    return SCENARIOS[0];
  }

  function activeScenarioId() {
    return state.hoverId || state.pinnedId;
  }

  function renderHarnessBadge(s) {
    var cls = "hb" + (s.statusKind === "perm" ? " perm" : "");
    var ring = s.working ? '<span class="hbr"></span>' : "";
    var orb = s.subagentOrb ? '<span class="sbn" title="실행 중 하위 에이전트">' + svgIcon("i-bot") + "</span>" : "";
    return '<span class="hiw"><span class="' + cls + '" data-h="' + esc(s.harness) + '">' + ring + "</span>" + orb + "</span>";
  }

  var lastRenderedPinnedId = null;

  function renderRail() {
    var railList = document.getElementById("rail-list");
    if (!railList) return;

    if (lastRenderedPinnedId === state.pinnedId && railList.children.length > 0) {
      railList.querySelectorAll(".rs[data-rid]").forEach(function (btn) {
        var rid = btn.getAttribute("data-rid");
        btn.classList.toggle("is-preview", rid === state.hoverId);
      });
      return;
    }
    lastRenderedPinnedId = state.pinnedId;

    var implRows = SCENARIOS.filter(function (s) { return s.worktreeGroup === "impl"; });
    var devRows = SCENARIOS.filter(function (s) { return s.worktreeGroup === "develop"; });
    var endedRows = SCENARIOS.filter(function (s) { return s.worktreeGroup === "ended"; });

    function rowMarkup(s) {
      var isPinned = s.id === state.pinnedId;
      var isPreview = s.id === state.hoverId;
      var cls = "rs" +
        (isPinned ? " is-pinned" : "") +
        (isPreview ? " is-preview" : "") +
        (s.statusKind === "ended" ? " is-ended" : "");
      var secondLine = s.statusKind === "perm"
        ? '<div class="rs-s2 is-perm"><b>권한</b>' + esc(s.railPreview) + "</div>"
        : '<div class="rs-s2">' + esc(s.railPreview) + "</div>";
      var pinBadge = isPinned ? '<span class="rs-pin-tag">고정</span>' : "";
      return (
        '<button type="button" class="' + cls + '" data-rid="' + esc(s.id) + '" aria-pressed="' + (isPinned ? "true" : "false") + '">' +
          '<div class="rs-main">' +
            '<div class="rs-s1">' +
              renderHarnessBadge(s) +
              '<span class="rs-title">' + esc(s.title) + "</span>" +
              pinBadge +
              '<span class="rs-time">' + esc(s.railTime) + "</span>" +
            "</div>" +
            secondLine +
          "</div>" +
        "</button>"
      );
    }

    railList.innerHTML =
      '<div class="wsbar">' +
        svgIcon("i-repo") +
        '<span class="nm">devenv</span>' +
        '<span class="pp">~/Repos/devenv</span>' +
        '<span class="ct">4</span>' +
      "</div>" +
      '<div class="rwt">' +
        '<div class="wthd">' + svgIcon("i-branch") + '<span class="br">impl/develop/auth-mw</span></div>' +
        '<div class="rsessions">' + implRows.map(rowMarkup).join("") + "</div>" +
      "</div>" +
      '<div class="rwt">' +
        '<div class="wthd">' + svgIcon("i-branch") + '<span class="br">develop</span></div>' +
        '<div class="rsessions">' + devRows.map(rowMarkup).join("") + "</div>" +
      "</div>" +
      '<div class="rwt">' +
        '<div class="rs-fold-label">종료됨 · 외부 세션</div>' +
        '<div class="rsessions">' + endedRows.map(rowMarkup).join("") + "</div>" +
      "</div>";
  }

  function renderNewCard(s) {
    var statusCls = "shp2-status is-" + esc(s.statusKind);
    var statusIcon = "";
    if (s.statusKind === "running") statusIcon = '<span class="shp2-pulse"></span>';
    else if (s.statusKind === "perm") statusIcon = svgIcon("i-lock");

    // Inline model badge (hidden completely when unknown)
    var modelHtml = "";
    if (s.model) {
      modelHtml =
        '<span class="shp2-model-pill' + (s.modelFallback ? " is-fallback" : "") + '">' +
          esc(s.model) +
          (s.modelFallback ? '<span class="shp2-model-tag">(설정)</span>' : "") +
        "</span>";
    }
    var effortHtml = s.effort ? '<span class="shp2-effort-pill">' + esc(s.effort) + "</span>" : "";

    // Context window bar (hidden when unknown on sparse ended session)
    var ctxHtml = "";
    if (s.context) {
      var lvlCls = s.context.level && s.context.level !== "normal" ? " is-" + esc(s.context.level) : "";
      var subHtml = (s.context.cache || s.context.note)
        ? '<div class="shp2-ctx-sub">' +
            '<span>' + (s.context.note ? '<span class="shp2-ctx-warn-note">' + esc(s.context.note) + "</span>" : "컨텍스트 윈도우") + "</span>" +
            (s.context.cache ? '<span class="shp2-ctx-cache">' + esc(s.context.cache) + "</span>" : "") +
          "</div>"
        : "";
      ctxHtml =
        '<div class="shp2-ctx' + lvlCls + '" role="meter" aria-label="컨텍스트 사용량" aria-valuemin="0" aria-valuemax="100" aria-valuenow="' + s.context.pct + '">' +
          '<div class="shp2-ctx-row">' +
            '<span class="shp2-ctx-pct">' + s.context.pct + "%</span>" +
            '<div class="shp2-ctx-track" aria-hidden="true">' +
              '<i class="shp2-ctx-fill" style="width:' + s.context.pct + '%"></i>' +
              (s.context.softPct ? '<u class="shp2-ctx-soft" style="left:' + s.context.softPct + '%"></u>' : "") +
            "</div>" +
            '<span class="shp2-ctx-tok">' + esc(s.context.tokens) + "</span>" +
          "</div>" +
          subHtml +
        "</div>";
    }

    // Borderless inline metric strip (only populated metrics shown)
    var metricItems = [];
    if (s.metrics.tps) {
      metricItems.push('<span class="shp2-metric is-speed"><b>' + s.metrics.tps + '</b> t/s</span>');
    }
    if (s.metrics.turns != null) {
      metricItems.push('<span class="shp2-metric"><b>' + s.metrics.turns + '</b>턴</span>');
    }
    if (s.metrics.subagents > 0) {
      metricItems.push('<span class="shp2-metric is-sub">' + svgIcon("i-bot") + '하위 <b>' + s.metrics.subagents + "</b></span>");
    }
    if (s.metrics.execs > 0) {
      metricItems.push('<span class="shp2-metric">' + svgIcon("i-term") + 'exec <b>' + s.metrics.execs + "</b></span>");
    }
    var metricsHtml = metricItems.length ? '<div class="shp2-metrics">' + metricItems.join("") + "</div>" : "";

    // Section 2: Current Activity (하고 있는 일) — automatically hidden when empty
    var activityHtml = "";
    if (s.activity) {
      var chips = [];
      if (s.activity.isPerm && s.activity.permTool) {
        chips.push(
          '<span class="shp2-act-chip is-perm">' +
            svgIcon("i-lock") +
            "<code>" + esc(s.activity.permTool) + "</code>" +
            "<span>" + esc(s.activity.permArgs) + "</span>" +
          "</span>"
        );
      }
      if (s.activity.tools && s.activity.tools.length) {
        s.activity.tools.forEach(function (t) {
          chips.push('<span class="shp2-act-chip">' + svgIcon("i-tool") + "<code>" + esc(t) + "</code></span>");
        });
      }
      if (s.activity.children && s.activity.children.length) {
        chips.push('<span class="shp2-act-chip">' + svgIcon("i-bot") + "하위: " + esc(s.activity.children.join(", ")) + "</span>");
      }
      if (s.activity.execs && s.activity.execs.length) {
        s.activity.execs.forEach(function (ex) {
          chips.push('<span class="shp2-act-chip">' + svgIcon("i-term") + esc(ex) + "</span>");
        });
      }
      if (s.activity.boardTopic) {
        chips.push('<span class="shp2-act-chip is-board">' + svgIcon("i-board") + esc(s.activity.boardTopic) + "</span>");
      }

      var hasActivityBody = Boolean(s.activity.caption || chips.length);
      if (hasActivityBody) {
        activityHtml =
          '<section class="shp2-block' + (s.activity.isPerm ? " is-perm" : "") + '" aria-label="하고 있는 일">' +
            '<div class="shp2-block-hd">' +
              '<span class="shp2-lbl' + (s.activity.isPerm ? " is-perm" : "") + '">' +
                (s.activity.isPerm ? svgIcon("i-lock") + "하고 있는 일 · 권한 확인 필요" : "하고 있는 일") +
              "</span>" +
            "</div>" +
            (s.activity.caption ? '<div class="shp2-act-caption">' + esc(s.activity.caption) + "</div>" : "") +
            (chips.length ? '<div class="shp2-act-chips">' + chips.join("") + "</div>" : "") +
          "</section>";
      }
    }

    // Section 3 & 4: Last User Message + Last Agent Reply
    var userHtml = s.lastUser
      ? '<section class="shp2-block" aria-label="마지막 유저 메시지">' +
          '<div class="shp2-block-hd">' +
            '<span class="shp2-lbl">' + svgIcon("i-user") + "유저</span>" +
            (s.lastUser.origin ? '<span class="shp2-origin-tag">' + esc(s.lastUser.origin) + "</span>" : "") +
          "</div>" +
          '<p class="shp2-msg-txt clamp-2">' + esc(s.lastUser.text) + "</p>" +
        "</section>"
      : "";

    var agentHtml = s.lastAgent
      ? '<section class="shp2-block" aria-label="마지막 에이전트 응답">' +
          '<div class="shp2-block-hd">' +
            '<span class="shp2-lbl">' + svgIcon("i-spark") + "에이전트</span>" +
            (s.lastAgent.streaming ? '<span class="shp2-live-cue"><span class="shp2-live-dot"></span>스트리밍</span>' : "") +
          "</div>" +
          '<p class="shp2-msg-txt clamp-3">' + esc(s.lastAgent.text) + "</p>" +
        "</section>"
      : "";

    var exchangeHtml = (userHtml || agentHtml)
      ? '<div class="shp2-exchange">' + userHtml + agentHtml + "</div>"
      : "";

    // Footer
    var refLabel = s.footer.ref || s.replyId;
    var refIcon = s.branch ? svgIcon("i-branch") : svgIcon("i-clock");
    var footHtml =
      '<footer class="shp2-foot">' +
        '<span class="shp2-foot-time">' + esc(s.footer.recent) + " · " + esc(s.footer.started) + "</span>" +
        '<span class="shp2-foot-ref" title="' + esc(refLabel) + '">' + refIcon + "<span>" + esc(refLabel) + "</span></span>" +
      "</footer>";

    return (
      '<section class="shp2-sec1">' +
        '<div class="shp2-head-top">' +
          renderHarnessBadge(s) +
          '<h2 class="shp2-title" title="' + esc(s.title) + '">' + esc(s.title) + "</h2>" +
          '<span class="' + statusCls + '">' + statusIcon + esc(s.statusLabel) + "</span>" +
        "</div>" +
        '<div class="shp2-meta-line">' +
          '<span class="shp2-harness-lbl">' + esc(s.harnessName) + "</span>" +
          modelHtml +
          effortHtml +
        "</div>" +
        ctxHtml +
        metricsHtml +
      "</section>" +
      activityHtml +
      exchangeHtml +
      footHtml
    );
  }

  function renderOldCard(s) {
    var phaseText = s.statusKind === "running" ? "응답 중" : (s.statusKind === "perm" ? "승인 대기" : (s.statusKind === "ended" ? "종료됨" : "유휴"));
    var phaseCls = s.statusKind === "running" ? "shp2-status is-running" : (s.statusKind === "perm" ? "shp2-status is-perm" : "shp2-status is-waiting");

    var modelBlock = (!s.modelFallback && s.model)
      ? '<div class="shp-model">' +
          '<div class="shp-mtx">' +
            '<span class="shp-last">출력에서 확인된 모델</span>' +
            '<span class="shp-mid">' + esc(s.model) + "</span>" +
            '<span class="shp-last">마지막 관측 · 11:32 · response_meta</span>' +
          "</div>" +
          (s.effort ? '<span class="shp-eff">' + esc(s.effort) + "</span>" : "") +
        "</div>"
      : '<div class="shp-model">' +
          '<div class="shp-mtx">' +
            '<span class="shp-last">출력에서 확인된 모델</span>' +
            '<span class="shp-unk">알 수 없음</span>' +
          "</div>" +
        "</div>";

    var ctxBlock = s.context
      ? '<div class="shp2-ctx' + (s.context.level && s.context.level !== "normal" ? " is-" + esc(s.context.level) : "") + '">' +
          '<div class="shp2-ctx-row">' +
            '<span class="shp2-ctx-pct">' + s.context.pct + "%</span>" +
            '<div class="shp2-ctx-track"><i class="shp2-ctx-fill" style="width:' + s.context.pct + '%"></i>' +
            (s.context.softPct ? '<u class="shp2-ctx-soft" style="left:' + s.context.softPct + '%"></u>' : "") + "</div>" +
            '<span class="shp2-ctx-tok">' + esc(s.context.tokens) + "</span>" +
          "</div>" +
        "</div>"
      : '<div class="shp-unk">컨텍스트 알 수 없음</div>';

    var tpsVal = s.metrics.tps ? '<b class="tps">' + s.metrics.tps + "</b>" : '<b class="na">—</b>';
    var turnVal = s.metrics.turns != null && s.statusKind !== "ended" ? "<b>42초</b>" : '<b class="na">—</b>';
    var subVal = s.statusKind !== "ended" ? "<b>" + s.metrics.subagents + "</b>" : '<b class="na">—</b>';

    return (
      '<div class="shp-hd">' +
        renderHarnessBadge(s) +
        '<b class="shp-nm">' + esc(s.title) + "</b>" +
        '<span class="' + phaseCls + '">' + esc(phaseText) + "</span>" +
      "</div>" +
      '<div class="shp-sub"><span>' + esc(s.replyId) + "</span><span>" + esc(s.harness) + "</span>" + (s.branch ? "<span>" + esc(s.branch) + "</span>" : "") + "</div>" +
      modelBlock +
      ctxBlock +
      '<div class="shp-stats">' +
        '<div class="shp-stat">' + tpsVal + "<span>" + (s.working ? "출력 속도" : "지난 턴 출력 속도") + "</span></div>" +
        '<div class="shp-stat">' + turnVal + "<span>" + (s.working ? "현재 턴" : "지난 턴") + "</span></div>" +
        '<div class="shp-stat">' + subVal + "<span>실행 중 하위 에이전트</span></div>" +
      "</div>" +
      '<div class="shp-foot">' +
        "<span>" + esc(s.footer.recent) + "</span>" +
        "<span>등록 29분 전</span>" +
        "<span>최근 스냅샷 4초 전</span>" +
      "</div>"
    );
  }

  function updateAnchorPosition() {
    var layer = document.getElementById("hover-anchor-layer");
    var railList = document.getElementById("rail-list");
    var stageWell = document.querySelector(".stage-well");
    if (!layer || !railList || !stageWell) return;

    var id = activeScenarioId();
    var row = railList.querySelector('.rs[data-rid="' + id + '"]');
    if (!row) return;

    var rowRect = row.getBoundingClientRect();
    var stageRect = stageWell.getBoundingClientRect();
    var cardHeight = layer.offsetHeight || 330;
    var maxTop = Math.max(0, stageRect.height - cardHeight - 36);
    var offsetTop = Math.max(0, Math.min(rowRect.top - stageRect.top - 12, maxTop));
    layer.style.transform = "translateY(" + Math.round(offsetTop) + "px)";
  }

  function syncUI() {
    var activeId = activeScenarioId();
    var active = getScenario(activeId);
    var pinned = getScenario(state.pinnedId);

    // View mode panels
    var viewRework = document.getElementById("view-rework");
    var viewCompare = document.getElementById("view-compare");
    if (viewRework) viewRework.hidden = state.view !== "rework";
    if (viewCompare) viewCompare.hidden = state.view !== "compare";

    document.querySelectorAll(".mk-seg-btn").forEach(function (btn) {
      btn.setAttribute("aria-selected", btn.getAttribute("data-view") === state.view ? "true" : "false");
    });

    document.querySelectorAll(".mk-preset-btn").forEach(function (btn) {
      btn.setAttribute("aria-selected", btn.getAttribute("data-scenario") === activeId ? "true" : "false");
    });

    // Rail
    renderRail();

    // Live hover card
    var liveCard = document.getElementById("live-hover-card");
    if (liveCard) {
      liveCard.className = "rpop shp-v2" + (active.statusKind === "ended" ? " is-ended" : "");
      liveCard.innerHTML = renderNewCard(active);
    }

    var pinHint = document.getElementById("pin-status-hint");
    if (pinHint) {
      pinHint.textContent = state.hoverId && state.hoverId !== state.pinnedId
        ? "미리보기: " + active.title + " · 마우스를 떼면 고정 카드(" + pinned.title + ")로 복귀"
        : "고정됨: " + pinned.title + " · 다른 행에 마우스를 올리거나 클릭해 전환";
    }

    // Comparison view
    var cmpBar = document.getElementById("cmp-summary-bar");
    if (cmpBar) {
      cmpBar.innerHTML =
        '<div class="cmp-summary-title">시나리오 비교 · ' + esc(active.presetLabel) + "</div>" +
        '<div class="cmp-summary-chips">' +
          active.compareDelta.map(function (d, idx) {
            return '<span class="cmp-delta-pill' + (idx > 0 ? " is-warn" : "") + '">' + esc(d) + "</span>";
          }).join("") +
        "</div>";
    }

    var oldCard = document.getElementById("compare-old-card");
    var newCard = document.getElementById("compare-new-card");
    if (oldCard) oldCard.innerHTML = renderOldCard(active);
    if (newCard) {
      newCard.className = "rpop shp-v2" + (active.statusKind === "ended" ? " is-ended" : "");
      newCard.innerHTML = renderNewCard(active);
    }

    var oldMeta = document.getElementById("cmp-old-meta");
    var newMeta = document.getElementById("cmp-new-meta");
    if (oldMeta) oldMeta.textContent = active.oldMeta;
    if (newMeta) newMeta.textContent = active.newMeta;

    var oldNotes = document.getElementById("cmp-old-notes");
    var newNotes = document.getElementById("cmp-new-notes");
    if (oldNotes) oldNotes.innerHTML = active.oldNotes.map(function (n) { return "<li>" + esc(n) + "</li>"; }).join("");
    if (newNotes) newNotes.innerHTML = active.newNotes.map(function (n) { return "<li>" + n + "</li>"; }).join("");

    if (typeof window !== "undefined" && typeof window.requestAnimationFrame === "function") {
      window.requestAnimationFrame(updateAnchorPosition);
    } else {
      updateAnchorPosition();
    }
  }

  function bindEvents() {
    document.querySelectorAll(".mk-seg-btn").forEach(function (btn) {
      btn.addEventListener("click", function () {
        state.view = btn.getAttribute("data-view") || "rework";
        syncUI();
      });
    });

    document.querySelectorAll(".mk-preset-btn").forEach(function (btn) {
      btn.addEventListener("click", function () {
        state.pinnedId = btn.getAttribute("data-scenario") || "streaming";
        state.hoverId = null;
        syncUI();
      });
    });

    var railList = document.getElementById("rail-list");
    if (railList) {
      railList.addEventListener("mouseover", function (e) {
        var row = e.target && e.target.closest ? e.target.closest(".rs[data-rid]") : null;
        if (!row) return;
        var rid = row.getAttribute("data-rid");
        if (rid && rid !== state.hoverId) {
          state.hoverId = rid;
          syncUI();
        }
      });

      railList.addEventListener("mouseleave", function () {
        if (state.hoverId !== null) {
          state.hoverId = null;
          syncUI();
        }
      });

      railList.addEventListener("click", function (e) {
        var row = e.target && e.target.closest ? e.target.closest(".rs[data-rid]") : null;
        if (!row) return;
        var rid = row.getAttribute("data-rid");
        if (rid) {
          state.pinnedId = rid;
          state.hoverId = null;
          syncUI();
        }
      });
    }

    if (typeof window !== "undefined") {
      window.addEventListener("resize", updateAnchorPosition);
    }
  }

  function init() {
    bindEvents();
    syncUI();
  }

  if (typeof document !== "undefined") {
    if (document.readyState === "loading") {
      document.addEventListener("DOMContentLoaded", init);
    } else {
      init();
    }
  }
})();
