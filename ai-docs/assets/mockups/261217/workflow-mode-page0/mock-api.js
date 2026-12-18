(function (global) {
  "use strict";

  // Mode registry: extensible list of workflow modes rendered dynamically on Page 0,
  // Tutorial Hub, New Session modal, and Settings Scope Strip.
  var BASE_MODES = [
    {
      id: "vanilla",
      name: "바닐라",
      badge: "범용 작업",
      subtitle: "가벼운 범용 AI 작업실",
      description: "화이트보드 · 서브에이전트 · 노트 · 매뉴얼 · 일반 폴더 작업",
      detailNote: "티켓·Git·리뷰 규칙 및 부트스트랩 유도 없음",
      highlights: [
        "화이트보드와 노트·매뉴얼 중심의 자유로운 작업",
        "필요할 때만 쓰는 서브에이전트 위임",
        "Git 없는 일반 폴더에서도 규칙 부담 없이 즉시 시작"
      ],
      accent: "ok",
      hubChapters: [
        {
          id: "harness",
          group: "basic",
          title: "하네스 설정",
          crumb: "기본 · 3단계 중 1단계",
          lead: "설치된 코딩/범용 AI 에이전트 연결 상태를 확인합니다. 하나만 준비되어도 바로 시작할 수 있습니다.",
          done: true
        },
        {
          id: "workflow",
          group: "basic",
          title: "화이트보드 · 노트 · 매뉴얼",
          crumb: "기본 · 3단계 중 2단계",
          lead: "티켓이나 Git 규칙 없이 화이트보드, 서브에이전트, 노트와 매뉴얼로 가볍게 작업하는 방식을 설정합니다.",
          done: true
        },
        {
          id: "vrm",
          group: "basic",
          title: "컴패니언 & 투어",
          crumb: "기본 · 3단계 중 3단계",
          lead: "대시보드 옆에서 작업을 돕는 컴패니언 메신저와 인터랙티브 둘러보기를 선택합니다.",
          done: false
        },
        {
          id: "tier-routing",
          group: "advanced",
          title: "플레이북 티어 라우팅",
          crumb: "심화 · 선택 설정",
          lead: "서브에이전트 호출 시 작업 성격에 맞는 모델 등급을 연결합니다.",
          done: false
        },
        {
          id: "compaction",
          group: "advanced",
          title: "컴팩션 & 컨텍스트",
          crumb: "심화 · 선택 설정",
          lead: "긴 대화에서도 핵심 맥락을 유지하도록 자동 요약 시점을 조정합니다.",
          done: false
        }
      ],
      hiddenSwChapters: [
        "워크트리 관리",
        "리뷰 & 품질 게이트"
      ]
    },
    {
      id: "wsflow",
      name: "wsflow",
      badge: "SW 개발 표준",
      subtitle: "소프트웨어 개발 워크플로우",
      description: "티켓 기반 계획·실행 · Git 워크트리 격리 · 자동 코드 리뷰 · 릴리즈 품질 게이트",
      detailNote: "설계부터 병합·검증까지 일관된 엔지니어링 파이프라인 제공",
      highlights: [
        "논의 → 티켓화 → 실행 → 리뷰로 이어지는 티켓 기반 작업",
        "브랜치 충돌을 막는 Git 워크트리 자동 격리",
        "단계별 자동 코드 리뷰 및 릴리즈 품질 게이트"
      ],
      accent: "primary",
      hubChapters: [
        {
          id: "harness",
          group: "basic",
          title: "하네스 설정",
          crumb: "기본 · 7단계 중 1단계",
          lead: "각 에이전트 CLI 연결과 기본 모델 티어를 확인합니다. 하나만 준비되어도 세션을 시작할 수 있습니다.",
          done: true
        },
        {
          id: "workflow",
          group: "basic",
          title: "워크플로우 & 화이트보드",
          crumb: "기본 · 7단계 중 2단계",
          lead: "티켓 기반 계획·실행 흐름, 서브에이전트 위임, 화이트보드 보고 방식을 설정합니다.",
          done: true
        },
        {
          id: "vrm",
          group: "basic",
          title: "컴패니언 & 투어",
          crumb: "기본 · 7단계 중 3단계",
          lead: "컴패니언 메신저·아바타 수준을 정하고 대시보드 주요 기능을 둘러봅니다.",
          done: false
        },
        {
          id: "tier-routing",
          group: "advanced",
          title: "플레이북 티어 라우팅",
          crumb: "심화 · 7단계 중 4단계",
          lead: "탐색·설계·구현·리뷰 역할별로 연결할 에이전트와 모델 티어를 지정합니다.",
          done: false
        },
        {
          id: "compaction",
          group: "advanced",
          title: "컴팩션 & 컨텍스트",
          crumb: "심화 · 7단계 중 5단계",
          lead: "소프트 권고와 하드 컴팩션 임계값으로 긴 개발 세션의 품질을 지킵니다.",
          done: false
        },
        {
          id: "worktree",
          group: "advanced",
          title: "워크트리 관리",
          crumb: "심화 · 7단계 중 6단계",
          lead: "병렬 작업용 Git 워크트리 풀과 오래된 워크트리 정리 기준을 설정합니다.",
          done: false
        },
        {
          id: "review-gates",
          group: "advanced",
          title: "리뷰 & 품질 게이트",
          crumb: "심화 · 7단계 중 7단계",
          lead: "티켓 점검, 단계별 코드 리뷰 깊이, 미검토 머지 워터마크 정책을 정합니다.",
          done: false
        }
      ],
      hiddenSwChapters: []
    }
  ];

  var EXTRA_CAD_MODE = {
    id: "cad-design",
    name: "설계실 모드 (예시)",
    badge: "도메인 확장 예시",
    subtitle: "기구설계 · CAD/iLogic 작업실",
    description: "CAD/iLogic 작업 규칙 · 도면 보안 안전장치 · 설계 매뉴얼",
    detailNote: "Inventor 조립품·iLogic 규칙 검토와 도면 반출 보호 중심 구성",
    highlights: [
      "Inventor + iLogic 파라미터·규칙 검증 매뉴얼",
      "도면·사내 표준 문서 외부 반출 차단 안전장치",
      "일반 설계 폴더에 맞춘 파일 변경 전 확인 절차"
    ],
    accent: "warn",
    hubChapters: [
      {
        id: "harness",
        group: "basic",
        title: "하네스 설정",
        crumb: "기본 · 4단계 중 1단계",
        lead: "설계실 작업에 사용할 승인된 AI 에이전트 연결 상태를 확인합니다.",
        done: true
      },
      {
        id: "cad-manuals",
        group: "basic",
        title: "화이트보드 & 설계 매뉴얼",
        crumb: "기본 · 4단계 중 2단계",
        lead: "조립품 검토 결과를 화이트보드로 브리핑하고 사내 설계 표준 매뉴얼을 연결합니다.",
        done: true
      },
      {
        id: "cad-safety",
        group: "basic",
        title: "iLogic · CAD 안전장치",
        crumb: "기본 · 4단계 중 3단계",
        lead: "iLogic 스크립트 수정 전 승인 절차와 도면·모델 파일 반출 방지 규칙을 확인합니다.",
        done: false
      },
      {
        id: "vrm",
        group: "basic",
        title: "컴패니언 & 투어",
        crumb: "기본 · 4단계 중 4단계",
        lead: "작업 알림을 전하는 컴패니언과 설계실 화면 둘러보기를 설정합니다.",
        done: false
      }
    ],
    hiddenSwChapters: [
      "워크트리 관리",
      "리뷰 & 품질 게이트"
    ]
  };

  var SCOPE_ORDER = ["builtin", "global", "repo", "project", "session"];
  var SCOPE_LABELS = {
    builtin: "내장 기본값",
    global: "글로벌",
    repo: "저장소",
    project: "프로젝트",
    session: "세션"
  };

  function deepClone(obj) {
    return JSON.parse(JSON.stringify(obj));
  }

  function createInitialState() {
    return {
      preset: "fresh-page0",
      threeModeEnabled: false,
      view: "page0", // "page0" | "hub"
      activeChapterId: "harness",
      builtinMode: "vanilla",
      globalMode: null, // null = brand-new unset
      onboardingCompleted: false,
      hubPrefs: {
        lang: "한국어",
        preferSubagent: true,
        companionLevel: "messenger",
        reviewPhase: "lite",
        watermarkMode: "nudge"
      },
      workspaces: [
        {
          id: "ws-cad-folder",
          name: "설계실_조립품_폴더",
          path: "D:\\Design\\Assemblies\\MainUnit_v4",
          isGit: false,
          branch: null,
          repoMode: null,
          projectMode: null,
          repoProposals: [],
          sessions: [
            {
              id: "sess-cad-01",
              label: "iLogic 파라미터 점검",
              harness: "claude",
              model: "기본값",
              effort: "보통",
              status: "idle",
              updatedAt: "방금 전",
              sessionMode: null
            }
          ]
        },
        {
          id: "ws-corp-sw",
          name: "사내_SW_저장소",
          path: "D:\\Workspace\\Repos\\CorePlatform",
          isGit: true,
          branch: "develop",
          repoMode: "wsflow",
          projectMode: null,
          repoProposals: [],
          sessions: [
            {
              id: "sess-sw-01",
              label: "결제 모듈 리팩토링",
              harness: "claude",
              model: "Sonnet",
              effort: "높음",
              status: "working",
              updatedAt: "2분 전",
              sessionMode: null
            },
            {
              id: "sess-sw-02",
              label: "API 스펙 초안 검토",
              harness: "codex",
              model: "기본값",
              effort: "보통",
              status: "idle",
              updatedAt: "1시간 전",
              sessionMode: null
            }
          ]
        },
        {
          id: "ws-personal-docs",
          name: "개인_문서_저장소",
          path: "D:\\Notes\\PersonalDocs",
          isGit: true,
          branch: "main",
          repoMode: null,
          projectMode: "vanilla",
          repoProposals: [],
          sessions: [
            {
              id: "sess-doc-01",
              label: "주간 회의록 정리",
              harness: "agy",
              model: "기본값",
              effort: "보통",
              status: "idle",
              updatedAt: "어제",
              sessionMode: null
            }
          ]
        },
        {
          id: "ws-new-app",
          name: "신규_앱_개발",
          path: "D:\\Workspace\\Repos\\NewApp",
          isGit: true,
          branch: "main",
          repoMode: null,
          projectMode: null,
          repoProposals: [],
          sessions: []
        }
      ],
      nextSessionSeq: 10
    };
  }

  var state = createInitialState();

  function getModes() {
    var list = BASE_MODES.slice();
    if (state.threeModeEnabled) list.push(EXTRA_CAD_MODE);
    return deepClone(list);
  }

  function findMode(modeId) {
    var modes = getModes();
    for (var i = 0; i < modes.length; i++) {
      if (modes[i].id === modeId) return modes[i];
    }
    // If 3-mode was turned off while a scope held cad-design, fall back cleanly.
    return modes[0];
  }

  function findWorkspace(workspaceId) {
    for (var i = 0; i < state.workspaces.length; i++) {
      if (state.workspaces[i].id === workspaceId) return state.workspaces[i];
    }
    return null;
  }

  function findSession(ws, sessionId) {
    if (!ws || !sessionId) return null;
    for (var i = 0; i < ws.sessions.length; i++) {
      if (ws.sessions[i].id === sessionId) return ws.sessions[i];
    }
    return null;
  }

  // Exact 4-tier scope resolution + (5541)=a plain-folder safe auto-fallback:
  // Precedence: session > project > repo (Git only) > global > builtin.
  // Rule (5541)=a: If effective source would be global "wsflow" on a plain non-git
  // folder with no explicit project override, automatically fall back to "vanilla".
  function resolveWorkflow(ws, session) {
    var sessionVal = session && session.sessionMode ? session.sessionMode : null;
    var projectVal = ws && ws.projectMode ? ws.projectMode : null;
    var repoVal = ws && ws.isGit && ws.repoMode ? ws.repoMode : null;
    var globalVal = state.globalMode || null;
    var builtinVal = state.builtinMode || "vanilla";

    var layers = [
      { scope: "builtin", label: SCOPE_LABELS.builtin, value: builtinVal, applicable: true },
      { scope: "global", label: SCOPE_LABELS.global, value: globalVal, applicable: true },
      { scope: "repo", label: SCOPE_LABELS.repo, value: repoVal, applicable: !!(ws && ws.isGit) },
      { scope: "project", label: SCOPE_LABELS.project, value: projectVal, applicable: !!ws },
      { scope: "session", label: SCOPE_LABELS.session, value: sessionVal, applicable: !!session }
    ];

    var rawWinnerScope = "builtin";
    var rawWinnerValue = builtinVal;

    if (sessionVal) {
      rawWinnerScope = "session";
      rawWinnerValue = sessionVal;
    } else if (projectVal) {
      rawWinnerScope = "project";
      rawWinnerValue = projectVal;
    } else if (repoVal) {
      rawWinnerScope = "repo";
      rawWinnerValue = repoVal;
    } else if (globalVal) {
      rawWinnerScope = "global";
      rawWinnerValue = globalVal;
    }

    var plainFolderFallback = false;
    var effectiveModeId = rawWinnerValue;
    var originScope = rawWinnerScope;
    var originLabel = "";

    if (ws && !ws.isGit && rawWinnerScope === "global" && rawWinnerValue === "wsflow") {
      plainFolderFallback = true;
      effectiveModeId = "vanilla";
      originScope = "plain_fallback";
      originLabel = "일반 폴더 자동 적용";
    } else {
      if (rawWinnerScope === "session") originLabel = "세션 덮어쓰기";
      else if (rawWinnerScope === "project") originLabel = "프로젝트 덮어쓰기";
      else if (rawWinnerScope === "repo") originLabel = "저장소 설정";
      else if (rawWinnerScope === "global") originLabel = "글로벌";
      else originLabel = "내장 기본값";
    }

    var modeObj = findMode(effectiveModeId);

    return {
      modeId: modeObj.id,
      modeName: modeObj.name,
      originScope: originScope,
      originLabel: originLabel,
      plainFolderFallback: plainFolderFallback,
      rawInheritedScope: rawWinnerScope,
      rawInheritedModeId: rawWinnerValue,
      layers: layers
    };
  }

  function delay(result, ms) {
    return new Promise(function (resolve) {
      setTimeout(function () { resolve(deepClone(result)); }, ms || 45);
    });
  }

  function getAppSnapshot() {
    var workspaces = state.workspaces.map(function (ws) {
      var resolved = resolveWorkflow(ws, null);
      var sessions = ws.sessions.map(function (s) {
        return Object.assign({}, s, { resolved: resolveWorkflow(ws, s) });
      });
      return Object.assign({}, ws, {
        resolved: resolved,
        sessions: sessions
      });
    });

    var activeGlobalId = state.globalMode || state.builtinMode;
    return {
      preset: state.preset,
      threeModeEnabled: state.threeModeEnabled,
      view: state.view,
      activeChapterId: state.activeChapterId,
      builtinMode: state.builtinMode,
      globalMode: state.globalMode,
      effectiveHubMode: findMode(activeGlobalId),
      onboardingCompleted: state.onboardingCompleted,
      hubPrefs: deepClone(state.hubPrefs),
      modes: getModes(),
      workspaces: workspaces
    };
  }

  function getConfigSnapshot(params) {
    params = params || {};
    var scope = params.scope || "global";
    var ws = params.workspaceId ? findWorkspace(params.workspaceId) : null;
    var session = ws && params.sessionId ? findSession(ws, params.sessionId) : null;
    var resolved = resolveWorkflow(ws, session);

    return delay({
      ok: true,
      status: 200,
      data: {
        scope: scope,
        target: ws ? ws.path : "",
        workspaceId: ws ? ws.id : "",
        workspaceName: ws ? ws.name : "",
        isGit: ws ? ws.isGit : true,
        sessionId: session ? session.id : "",
        sessionLabel: session ? session.label : "",
        resolved: resolved,
        repoProposals: ws ? deepClone(ws.repoProposals) : [],
        scopes: SCOPE_ORDER
      }
    }, 30);
  }

  // Mirrors POST /api/config/set envelope.
  function setConfig(req) {
    req = req || {};
    var scope = req.scope || "global";
    var value = req.value || null;
    var ws = req.workspaceId ? findWorkspace(req.workspaceId) : null;

    if (scope === "builtin") {
      return delay({
        ok: false,
        status: 403,
        data: { error: { code: "builtin_read_only", message: "내장 기본값은 변경할 수 없습니다." } }
      }, 30);
    }

    if (scope === "repo") {
      return delay({
        ok: false,
        status: 403,
        data: { error: { code: "repo_proposal_required", message: "저장소 설정은 변경 제안을 통해 리드에게 전달됩니다." } }
      }, 30);
    }

    if (scope === "global") {
      state.globalMode = value;
      if (value && state.view === "page0" && req.enterHub !== false) {
        state.view = "hub";
        var mode = findMode(value);
        state.activeChapterId = mode.hubChapters[0] ? mode.hubChapters[0].id : "harness";
      }
    } else if (scope === "project") {
      if (!ws) {
        return delay({ ok: false, status: 404, data: { error: { code: "not_found", message: "워크스페이스를 찾지 못했습니다." } } }, 30);
      }
      ws.projectMode = value;
    } else if (scope === "session") {
      var session = findSession(ws, req.sessionId);
      if (!session) {
        return delay({ ok: false, status: 404, data: { error: { code: "not_found", message: "세션을 찾지 못했습니다." } } }, 30);
      }
      session.sessionMode = value;
    }

    return delay({
      ok: true,
      status: 200,
      data: {
        ok: true,
        scope: scope,
        value: value,
        snapshot: getAppSnapshot()
      }
    }, 60);
  }

  function resetConfig(req) {
    return setConfig(Object.assign({}, req, { value: null, enterHub: false }));
  }

  // Mirrors Werkschaft's repo-scope proposal flow instead of direct disk write.
  function proposeRepoConfig(req) {
    req = req || {};
    var ws = findWorkspace(req.workspaceId);
    if (!ws) {
      return delay({ ok: false, status: 404, data: { error: { code: "not_found", message: "워크스페이스를 찾지 못했습니다." } } }, 30);
    }
    if (!ws.isGit) {
      return delay({ ok: false, status: 400, data: { error: { code: "not_git_repo", message: "일반 폴더에는 저장소 설정을 제안할 수 없습니다." } } }, 30);
    }

    var modeName = req.value ? findMode(req.value).name : "상위 상속 (초기화)";
    var proposal = {
      id: "prop-" + Date.now(),
      targetValue: req.value || null,
      targetLabel: modeName,
      status: "sent",
      sentAt: "방금 전"
    };
    ws.repoProposals.unshift(proposal);

    return delay({
      ok: true,
      status: 200,
      data: {
        ok: true,
        proposal: proposal,
        snapshot: getAppSnapshot()
      }
    }, 80);
  }

  function applyLatestRepoProposal(req) {
    var ws = findWorkspace(req && req.workspaceId);
    if (!ws || !ws.repoProposals.length) {
      return delay({ ok: false, status: 404, data: null }, 20);
    }
    var latest = ws.repoProposals[0];
    latest.status = "applied";
    ws.repoMode = latest.targetValue;
    return delay({
      ok: true,
      status: 200,
      data: { ok: true, snapshot: getAppSnapshot() }
    }, 45);
  }

  function toggleGitInit(workspaceId) {
    var ws = findWorkspace(workspaceId);
    if (!ws) return delay({ ok: false, status: 404, data: null }, 20);
    ws.isGit = !ws.isGit;
    ws.branch = ws.isGit ? "main" : null;
    if (!ws.isGit) {
      ws.repoMode = null;
      ws.repoProposals = [];
    }
    return delay({
      ok: true,
      status: 200,
      data: { ok: true, isGit: ws.isGit, snapshot: getAppSnapshot() }
    }, 60);
  }

  function createSession(req) {
    req = req || {};
    var ws = findWorkspace(req.workspaceId);
    if (!ws) {
      return delay({ ok: false, status: 404, data: { error: { code: "not_found", message: "워크스페이스를 찾지 못했습니다." } } }, 30);
    }
    var seq = ++state.nextSessionSeq;
    var label = (req.label && String(req.label).trim()) || ("세션 #" + seq);
    var session = {
      id: "sess-new-" + seq,
      label: label,
      harness: req.harness || "claude",
      model: req.model || "기본값",
      effort: req.effort || "보통",
      permissionMode: req.permissionMode || "default",
      wbOnly: req.wbOnly !== false,
      status: "working",
      updatedAt: "방금 시작",
      sessionMode: req.sessionWorkflowMode || null
    };
    ws.sessions.unshift(session);
    return delay({
      ok: true,
      status: 201,
      data: {
        ok: true,
        session: Object.assign({}, session, { resolved: resolveWorkflow(ws, session) }),
        snapshot: getAppSnapshot()
      }
    }, 70);
  }

  function setHubPref(key, value) {
    if (key in state.hubPrefs) {
      state.hubPrefs[key] = value;
    }
    return delay({ ok: true, status: 200, data: { ok: true, snapshot: getAppSnapshot() } }, 40);
  }

  function setView(view, chapterId) {
    state.view = view === "hub" ? "hub" : "page0";
    if (chapterId) state.activeChapterId = chapterId;
    return deepClone(getAppSnapshot());
  }

  function applyDemoPreset(presetId) {
    var fresh = createInitialState();
    state = fresh;
    state.preset = presetId;

    if (presetId === "fresh-page0") {
      state.threeModeEnabled = false;
      state.globalMode = null;
      state.view = "page0";
    } else if (presetId === "three-mode-preview") {
      state.threeModeEnabled = true;
      state.globalMode = null;
      state.view = "page0";
    } else if (presetId === "existing-wsflow") {
      state.threeModeEnabled = false;
      state.globalMode = "wsflow";
      state.view = "hub";
      state.onboardingCompleted = true;
      state.activeChapterId = "harness";
    }
    return delay({ ok: true, status: 200, data: getAppSnapshot() }, 25);
  }

  global.MockApi = {
    SCOPE_ORDER: SCOPE_ORDER,
    SCOPE_LABELS: SCOPE_LABELS,
    getSnapshotSync: function () { return deepClone(getAppSnapshot()); },
    getConfigSnapshot: getConfigSnapshot,
    setConfig: setConfig,
    resetConfig: resetConfig,
    proposeRepoConfig: proposeRepoConfig,
    applyLatestRepoProposal: applyLatestRepoProposal,
    toggleGitInit: toggleGitInit,
    createSession: createSession,
    setHubPref: setHubPref,
    setView: setView,
    applyDemoPreset: applyDemoPreset
  };
})(window);
