(function () {
  "use strict";

  var mockApi = window.WsOnboardingMockApi.create();
  var TIER_ORDER = window.WsOnboardingMockApi.TIER_ORDER;
  var HARNESS_ORDER = window.WsOnboardingMockApi.HARNESS_ORDER;

  var I18N = {
    ko: {
      "bar.mockup": "MOCKUP",
      "bar.surface": "화면",
      "bar.surface.harness": "하네스 설정 (온보딩 1단계)",
      "bar.surface.guide": "시작 가이드 (Getting Started)",
      "bar.layout": "배치안",
      "bar.layout.a": "A안 · 단계형 인라인 드로어",
      "bar.layout.b": "B안 · 2컬럼 스플릿 워크벤치",
      "bar.layout.step1_only": "1단계 전용",
      "bar.scenario": "시나리오",
      "bar.scenario.default": "기본 (Codex+Claude 준비)",
      "bar.scenario.plan_gated": "요금제 제한 (gpt-6.2-sol 경고)",
      "bar.lang": "언어",

      "ob.kicker": "Werkschaft에 오신 것을 환영합니다",
      "ob.title": "시작 설정",
      "ob.badge.progress": "{1}단계 중 {0}단계 완료",
      "ob.toc.setup": "설정",
      "ob.step.harness": "하네스 설정",
      "ob.step.companion": "컴패니언 설정",
      "ob.step.tour": "라이브 투어",
      "ob.toc.guide_btn": "시작 가이드 보기",
      "ob.crumb": "설정 · 3단계 중 1단계",
      "ob.back": "이전",
      "ob.next": "다음 단계",
      "ob.layout_tag.a": "A안 · 단계형 인라인 드로어",
      "ob.layout_tag.b": "B안 · 2컬럼 스플릿 워크벤치",

      "harness.title": "에이전트 하네스 확인 및 티어 모델 설정",
      "harness.lead": "Werkschaft는 각 코딩 에이전트의 CLI로 에이전트를 실행합니다. 준비된 하네스가 하나만 있어도 세션을 시작할 수 있으며, 아래에서 티어별 모델과 추론 노력(effort)을 요금제에 맞게 바로 검토하고 바꿀 수 있습니다.",
      "harness.name.claude": "Claude Code",
      "harness.name.codex": "Codex",
      "harness.name.agy": "Antigravity",
      "harness.chip.ready": "준비 완료",
      "harness.chip.signin": "로그인 필요",
      "harness.chip.missing": "미설치",
      "harness.chip.plan_warn": "요금제 확인 필요",
      "harness.chip.editing": "티어 편집 중",
      "harness.signin_hint": "여기에서 바로 로그인하거나 계정 설정에서 인증할 수 있습니다.",
      "harness.ready_hint": "CLI 및 인증 준비 완료",
      "harness.sign_in": "로그인",
      "harness.recheck": "다시 확인",
      "harness.signin_waiting": "로그인이 끝나기를 기다리는 중… (모의 코드 아무 값이나 입력해 완료)",
      "harness.signin_placeholder": "예: mock-auth-code",
      "harness.signin_submit": "완료",
      "harness.signin_cancel": "취소",
      "harness.pi": "Pi 런타임",
      "harness.optional": "선택 사항",
      "harness.open_account": "계정 설정",

      "tier.section.title": "티어별 모델 · 노력(Effort) 매핑",
      "tier.edu.title": "기본값으로 바로 시작하되, 요금제에 맞게 조정하세요",
      "tier.edu.body": "Werkschaft는 각 하네스별 권장 기본값(Codex: gpt-5.6-luna / gpt-6.1-terra / gpt-6.2-sol, Claude: haiku / sonnet / opus, Antigravity: gemini-4-hydrogen / gemini-4-neon)을 제공합니다. 다만 gpt-6.2-sol이나 opus처럼 상위 모델은 구독 요금제에 따라 제한될 수 있으므로 아래에서 모델과 노력 수준을 바로 확인·변경하세요.",
      "tier.plan_alert.title": "현재 요금제에서 gpt-6.2-sol을 사용할 수 없습니다",
      "tier.plan_alert.body": "Codex의 large·xlarge 티어 기본값이 현재 요금제에서 제한된 모델(gpt-6.2-sol)을 가리키고 있습니다. 대체 모델로 변경하고 저장하면 작업 실행 시 모델 오류를 예방할 수 있습니다.",
      "tier.plan_alert.apply": "추천 대체 모델 적용 (gpt-6.1-terra)",

      "tier.small.tag": "속도·비용 최우선",
      "tier.small.desc": "빠른 탐색 · 단순 수정 · 명령 실행",
      "tier.medium.tag": "일상 주력",
      "tier.medium.desc": "일반 기능 구현 · 버그 수정 · 범위가 명확한 조사",
      "tier.large.tag": "정확도·판단력 중시",
      "tier.large.desc": "복합 진단 · 설계 민감 변경 · 다중 모듈 수정",
      "tier.xlarge.tag": "최대 추론",
      "tier.xlarge.desc": "미해결 아키텍처 · 연구급 문제 · 고난도 리팩터링",

      "tier.field.model": "모델",
      "tier.field.effort": "노력 (Effort)",
      "tier.default_label": "기본값",
      "tier.state.default": "기본값",
      "tier.state.custom": "사용자 지정",
      "tier.state.dirty": "수정됨",
      "tier.state.restricted": "요금제 미지원",
      "tier.model_restricted_suffix": " (요금제 미지원)",
      "tier.revert_row": "이 티어를 기본값으로 되돌리기",

      "tier.actions.dirty": "저장되지 않은 변경",
      "tier.actions.reset": "기본값 복원",
      "tier.actions.save": "저장",
      "tier.actions.saving": "저장 중…",
      "tier.actions.saved": "전역 설정(global)에 저장되었습니다.",
      "tier.actions.restored": "{0} 기본값으로 복원했습니다.",
      "tier.actions.fallback_applied": "large · xlarge 초안에 gpt-6.1-terra를 적용했습니다. 저장을 눌러 반영하세요.",
      "tier.actions.advanced": "전체 설정에서 보기 (/settings?section=agents)",
      "tier.legend.title": "4단계 티어 기준",
      "tier.rail.title": "하네스 선택 및 준비 상태",

      "guide.title": "시작하기",
      "guide.lead": "처음이라면 이 순서대로 따라 해 보세요. 작업 공간 연결부터 화이트보드, 티어·모델 설정까지 핵심 흐름을 안내합니다.",
      "guide.jump_setup": "온보딩 1단계 (하네스·티어 설정) 열기",
      "guide.step.open.title": "세션 목록 열기",
      "guide.step.open.body": "왼쪽 위의 ‹ 버튼(Ctrl+`)을 누르면 세션 목록이 열립니다. 세션을 누르면 열리고, 열린 세션을 한 번 더 누르면 이 페이지로 돌아옵니다. 세션은 계속 실행됩니다.",
      "guide.step.workspace.title": "워크스페이스 추가하기",
      "guide.step.workspace.body": "워크스페이스는 세션을 관리할 프로젝트 폴더(보통 git 저장소)입니다. 세션 목록 맨 위의 + ①을 누르고, 폴더 경로 ②를 적거나 붙여넣은 뒤 추가 ③을 누르세요.",
      "guide.step.new.title": "새 세션 추가하기",
      "guide.step.new.body": "브랜치 줄에 마우스를 올리면 나오는 + 버튼 ①을 누르고, 하네스를 고른 뒤 시작 ②를 누르세요.",
      "guide.step.ask.title": "화이트보드 부탁하기",
      "guide.step.ask.body": "새 세션의 입력창에 \"화이트보드 사용해주세요\"라고 적고 Enter를 누르세요. 에이전트가 질문과 결정할 거리를 보드에 정리합니다.",
      "guide.step.board.title": "보드 확인하기",
      "guide.step.board.body": "대화에 보드 업데이트 카드 ①이 나타나고, 옆의 화이트보드 ②에 토픽이 펼쳐집니다. 카드의 토픽 ↗을 누르면 그 자리로 이동합니다.",
      "guide.step.answer.title": "보드에서 답하기",
      "guide.step.answer.body": "선택지 ①을 누르면 답이 입력창에 붙고, 전송 ②을 누르면 전달됩니다. 입력창에 1=a처럼 항목 번호와 선택지 글자를 적어 답해도 됩니다.",
      "guide.step.files.title": "파일 보기",
      "guide.step.files.body": "대화 위의 파일 탭에서 세션의 워크트리를 볼 수 있습니다.",
      "guide.step.tiers.title": "티어 · 모델 · 노력 설정하기",
      "guide.step.tiers.new": "새 안내",
      "guide.step.tiers.body": "Werkschaft는 작업의 무게에 따라 small부터 xlarge까지 4단계 티어로 서브에이전트와 리뷰어를 배정합니다. 기본값이 바로 동작하도록 준비되어 있지만, 요금제에 따라 gpt-6.2-sol이나 opus 같은 모델이 막힐 수 있어 초기 설정이나 설정 화면에서 본인 요금제에 맞게 조정하는 것이 좋습니다.",
      "guide.tiers.effort_title": "노력(Effort)은 무엇을 바꾸나요?",
      "guide.tiers.effort_body": "같은 모델이라도 effort(추론 깊이)에 따라 응답 속도와 토큰 소비, 복잡한 설계 판단력이 달라집니다.",
      "guide.tiers.effort.low": "가장 빠른 응답 · 단순 확인",
      "guide.tiers.effort.medium": "속도와 추론 깊이의 균형",
      "guide.tiers.effort.high": "복잡한 버그·다중 모듈 기본 권장",
      "guide.tiers.effort.xhigh": "최대 추론 · 아키텍처·난제 전용",
      "guide.tiers.live_title": "현재 선택 하네스({0}) 설정 요약",
      "guide.tiers.live_warn": "요금제 제한 모델이 감지되었습니다 — 1단계에서 변경을 권장합니다.",
      "guide.tiers.live_ok": "모든 티어가 사용 가능한 모델에 매핑되어 있습니다.",
      "guide.tiers.btn_step1": "온보딩 1단계에서 바로 수정",
      "guide.tiers.btn_settings": "고급 매트릭스 (/settings?section=agents)",
      "guide.step.settings.title": "설정 바꾸기",
      "guide.step.settings.body": "세션 목록 왼쪽 아래의 톱니바퀴에서 레이아웃, 전송 키, 테마, 언어, 그리고 전체 티어·에이전트 정책을 바꿀 수 있습니다.",

      "toast.settings_nav": "실제 앱에서는 설정 모달의 {0} 화면으로 이동합니다.",
      "toast.other_step": "이 목업은 1단계(하네스·티어 설정)와 시작 가이드 비교에 집중합니다.",
      "toast.rechecked": "하네스 준비 상태를 다시 확인했습니다."
    },
    en: {
      "bar.mockup": "MOCKUP",
      "bar.surface": "Surface",
      "bar.surface.harness": "Harness Setup (Step 1)",
      "bar.surface.guide": "Getting Started Guide",
      "bar.layout": "Layout",
      "bar.layout.a": "Option A · Stacked Inline Drawer",
      "bar.layout.b": "Option B · 2-Column Split Workbench",
      "bar.layout.step1_only": "Step 1 only",
      "bar.scenario": "Scenario",
      "bar.scenario.default": "Default (Codex + Claude ready)",
      "bar.scenario.plan_gated": "Plan-gated (gpt-6.2-sol warning)",
      "bar.lang": "Language",

      "ob.kicker": "Welcome to Werkschaft",
      "ob.title": "Setup",
      "ob.badge.progress": "{0} of {1} ready",
      "ob.toc.setup": "Setup",
      "ob.step.harness": "Harnesses",
      "ob.step.companion": "Companion",
      "ob.step.tour": "Live tour",
      "ob.toc.guide_btn": "Open Getting Started",
      "ob.crumb": "Setup · Step 1 of 3",
      "ob.back": "Back",
      "ob.next": "Next",
      "ob.layout_tag.a": "Option A · Stacked Inline Drawer",
      "ob.layout_tag.b": "Option B · 2-Column Split Workbench",

      "harness.title": "Check agent harnesses & tier defaults",
      "harness.lead": "Werkschaft runs coding agents through their own CLIs. One ready harness is enough to start a session, and you can review or tailor each tier's model and reasoning effort below to match your plan.",
      "harness.name.claude": "Claude Code",
      "harness.name.codex": "Codex",
      "harness.name.agy": "Antigravity",
      "harness.chip.ready": "Ready",
      "harness.chip.signin": "Sign in required",
      "harness.chip.missing": "Not installed",
      "harness.chip.plan_warn": "Plan check",
      "harness.chip.editing": "Editing tiers",
      "harness.signin_hint": "Sign in right here or authenticate from Account settings.",
      "harness.ready_hint": "CLI & auth ready",
      "harness.sign_in": "Sign in",
      "harness.recheck": "Re-check",
      "harness.signin_waiting": "Waiting for sign-in… (enter any mock code to finish)",
      "harness.signin_placeholder": "e.g. mock-auth-code",
      "harness.signin_submit": "Submit",
      "harness.signin_cancel": "Cancel",
      "harness.pi": "Pi runtime",
      "harness.optional": "Optional",
      "harness.open_account": "Account settings",

      "tier.section.title": "Tier Model & Effort Mapping",
      "tier.edu.title": "Sensible defaults out of the box — adjust for your plan",
      "tier.edu.body": "Werkschaft ships built-in defaults per harness (Codex: gpt-5.6-luna / gpt-6.1-terra / gpt-6.2-sol, Claude: haiku / sonnet / opus, Antigravity: gemini-4-hydrogen / gemini-4-neon). However, certain top-end models like gpt-6.2-sol or opus may be restricted depending on your subscription plan — review and customize each tier below.",
      "tier.plan_alert.title": "gpt-6.2-sol is unavailable on the current plan",
      "tier.plan_alert.body": "Codex's large and xlarge defaults point to gpt-6.2-sol, which is gated on your active plan. Switch to an available model and save to avoid model errors when spawning agents.",
      "tier.plan_alert.apply": "Apply suggested fallback (gpt-6.1-terra)",

      "tier.small.tag": "Speed & cost first",
      "tier.small.desc": "Fast exploration · simple edits · command runs",
      "tier.medium.tag": "Everyday workhorse",
      "tier.medium.desc": "Standard feature work · bug fixes · scoped research",
      "tier.large.tag": "Accuracy & judgment",
      "tier.large.desc": "Complex debugging · design-sensitive changes · multi-module edits",
      "tier.xlarge.tag": "Maximum reasoning",
      "tier.xlarge.desc": "Open-ended architecture · research-grade problems · deep refactors",

      "tier.field.model": "Model",
      "tier.field.effort": "Effort",
      "tier.default_label": "Default",
      "tier.state.default": "Default",
      "tier.state.custom": "Saved",
      "guide.tiers.btn_step1": "Edit in Setup Step 1",
      "tier.state.dirty": "Modified",
      "tier.state.restricted": "Plan restricted",
      "tier.model_restricted_suffix": " (Plan restricted)",
      "tier.revert_row": "Revert this tier to built-in default",

      "tier.actions.dirty": "Unsaved changes",
      "tier.actions.reset": "Reset to defaults",
      "tier.actions.save": "Save",
      "tier.actions.saving": "Saving…",
      "tier.actions.saved": "Saved to global config.",
      "tier.actions.restored": "Restored {0} built-in defaults.",
      "tier.actions.fallback_applied": "Applied gpt-6.1-terra to large & xlarge drafts. Click Save to persist.",
      "tier.actions.advanced": "Advanced in Settings (/settings?section=agents)",
      "tier.legend.title": "4-Tier Capability Ladder",
      "tier.rail.title": "Harnesses & readiness",

      "guide.title": "Getting started",
      "guide.lead": "New here? Follow these steps from adding a workspace and working on the whiteboard to tuning your tier defaults.",
      "guide.jump_setup": "Open Setup Step 1 (Harnesses & Tiers)",
      "guide.step.open.title": "Open the session list",
      "guide.step.open.body": "The ‹ button at the top left (Ctrl+`) opens the session list. Click a session to open it; click the open session again to return here while it keeps running.",
      "guide.step.workspace.title": "Add a workspace",
      "guide.step.workspace.body": "A workspace is a project folder (usually a git repository). Press + ① at the top of the session list, paste the folder path ②, and press Add ③.",
      "guide.step.new.title": "Start a new session",
      "guide.step.new.body": "Hover a branch row and press + ①, pick a harness, then press Start ②.",
      "guide.step.ask.title": "Ask for the whiteboard",
      "guide.step.ask.body": "In the new session's message box, type \"Please use the whiteboard.\" and press Enter. The agent organizes questions and decisions on the board.",
      "guide.step.board.title": "Read the board",
      "guide.step.board.body": "A board update card ① appears in the conversation, and the topic opens on the whiteboard beside it ②. Topic ↗ jumps straight there.",
      "guide.step.answer.title": "Answer on the board",
      "guide.step.answer.body": "Pick an option ① to attach your answer to the message box, then press Send ② — or type 1=a directly.",
      "guide.step.files.title": "Look at files",
      "guide.step.files.body": "The Files tab above the conversation lets you browse the session's worktree.",
      "guide.step.tiers.title": "Tiers, models & effort",
      "guide.step.tiers.new": "New guide",
      "guide.step.tiers.body": "Werkschaft assigns subagents and reviewers across four capability tiers from small to xlarge. Built-in defaults work out of the box, but subscription plans sometimes restrict models like gpt-6.2-sol or opus — review and tune each tier for your account.",
      "guide.tiers.effort_title": "Why effort matters",
      "guide.tiers.effort_body": "Even on the same model, reasoning effort trades speed and token budget against deeper multi-step planning.",
      "guide.tiers.effort.low": "Fastest response · quick checks",
      "guide.tiers.effort.medium": "Balanced speed & reasoning",
      "guide.tiers.effort.high": "Default for complex fixes & multi-file edits",
      "guide.tiers.effort.xhigh": "Maximum depth · architecture & hard bugs",
      "guide.tiers.live_title": "Current mapping snapshot ({0})",
      "guide.tiers.live_warn": "Plan-restricted model detected — adjust in Setup Step 1.",
      "guide.tiers.live_ok": "All four tiers map to available models.",
      "guide.tiers.btn_settings": "Advanced matrix (/settings?section=agents)",
      "guide.step.settings.title": "Change settings",
      "guide.step.settings.body": "The gear at the bottom left of the session list controls layout, send key, theme, language, and full agent tier policies.",

      "toast.settings_nav": "In production this opens Settings at {0}.",
      "toast.other_step": "This mockup focuses on Step 1 (Harnesses & Tiers) and the Getting Started Guide.",
      "toast.rechecked": "Re-checked harness readiness."
    }
  };

  var appState = {
    lang: "ko",
    surface: "harness", // "harness" | "guide"
    layout: "a",        // "a" | "b"
    scenario: "default",// "default" | "plan_gated"
    selectedHarness: "codex",
    choices: null,
    account: null,
    snapshot: null,
    drafts: { claude: {}, codex: {}, agy: {} },
    saving: false,
    feedback: null,     // { harness, kind, text }
    toast: null,
    toastTimer: 0
  };

  function t(key) {
    var dict = I18N[appState.lang] || I18N.ko;
    var s = dict[key] || I18N.en[key] || key;
    var args = arguments;
    return s.replace(/\{(\d+)\}/g, function (_, idx) {
      var n = Number(idx) + 1;
      return n < args.length ? String(args[n]) : "";
    });
  }

  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text != null && text !== "") n.textContent = text;
    return n;
  }

  function btn(cls, text, onClick) {
    var b = el("button", cls, text);
    b.type = "button";
    if (onClick) b.addEventListener("click", onClick);
    return b;
  }

  function findHarnessChoice(id) {
    var list = (appState.choices && appState.choices.harnesses) || [];
    for (var i = 0; i < list.length; i++) if (list[i].harness === id) return list[i];
    return null;
  }

  function findHarnessAuth(id) {
    var list = (appState.account && appState.account.harness_auth) || [];
    for (var i = 0; i < list.length; i++) if (list[i].harness === id) return list[i];
    return null;
  }

  function harnessReadiness(id) {
    var c = findHarnessChoice(id);
    var a = findHarnessAuth(id);
    var state = !c || !c.available ? "missing" : a && a.auth_required ? "signin" : "ready";
    var signIn = a && a.sign_in && a.sign_in.state && a.sign_in.state !== "idle" ? a.sign_in : null;
    return {
      id: id,
      name: t("harness.name." + id),
      state: state,
      available: !!(c && c.available),
      authRequired: !!(a && a.auth_required),
      signIn: signIn,
      models: (c && c.models) || [],
      efforts: (c && c.efforts) || ["low", "medium", "high"]
    };
  }

  function readyCount() {
    var n = 0;
    HARNESS_ORDER.forEach(function (id) {
      if (harnessReadiness(id).state === "ready") n++;
    });
    return n;
  }

  function findTierEntry(harness, tier) {
    var entries = (appState.snapshot && appState.snapshot.entries) || [];
    for (var i = 0; i < entries.length; i++) {
      var e = entries[i];
      if (e.key === "agents.tier" && e.selectors && e.selectors.harness === harness && e.selectors.tier === tier) {
        return e;
      }
    }
    return null;
  }

  function getServerTierValue(harness, tier) {
    var entry = findTierEntry(harness, tier);
    if (entry && entry.value) return { backend: entry.value.backend, model: entry.value.model, effort: entry.value.effort };
    var def = window.WsOnboardingMockApi.BUILTIN_TIERS[harness][tier];
    return { backend: def.backend, model: def.model, effort: def.effort };
  }

  function getEffectiveTierValue(harness, tier) {
    var draft = appState.drafts[harness] && appState.drafts[harness][tier];
    if (draft) return draft;
    return getServerTierValue(harness, tier);
  }

  function isRowDirty(harness, tier) {
    var draft = appState.drafts[harness] && appState.drafts[harness][tier];
    if (!draft) return false;
    var srv = getServerTierValue(harness, tier);
    return draft.model !== srv.model || draft.effort !== srv.effort || draft.backend !== srv.backend;
  }

  function isHarnessDirty(harness) {
    return TIER_ORDER.some(function (tier) { return isRowDirty(harness, tier); });
  }

  function isDefaultValue(harness, tier, val) {
    var def = window.WsOnboardingMockApi.BUILTIN_TIERS[harness][tier];
    return val.model === def.model && val.effort === def.effort;
  }

  function isHarnessCustomized(harness) {
    return TIER_ORDER.some(function (tier) {
      return !isDefaultValue(harness, tier, getEffectiveTierValue(harness, tier));
    });
  }

  function isModelRestricted(harness, model) {
    var c = findHarnessChoice(harness);
    if (!c || !Array.isArray(c.models)) return false;
    for (var i = 0; i < c.models.length; i++) {
      if (c.models[i].id === model) return !!c.models[i].plan_restricted;
    }
    return false;
  }

  function harnessHasPlanWarning(harness) {
    return TIER_ORDER.some(function (tier) {
      var val = getEffectiveTierValue(harness, tier);
      return isModelRestricted(harness, val.model);
    });
  }

  function harnessDigest(harness) {
    var seen = [];
    TIER_ORDER.forEach(function (tier) {
      var m = getEffectiveTierValue(harness, tier).model;
      if (m && seen.indexOf(m) < 0) seen.push(m);
    });
    return seen.join(" · ");
  }

  function loadAll() {
    return Promise.all([
      mockApi.request("/support/choices"),
      mockApi.request("/api/account/status"),
      mockApi.request("/api/config/snapshot?scope=global")
    ]).then(function (res) {
      if (res[0].ok) appState.choices = res[0].data;
      if (res[1].ok) appState.account = res[1].data;
      if (res[2].ok) appState.snapshot = res[2].data;
      render();
    });
  }

  function showToast(text) {
    appState.toast = text;
    if (appState.toastTimer) clearTimeout(appState.toastTimer);
    appState.toastTimer = setTimeout(function () {
      appState.toast = null;
      renderToast();
    }, 3600);
    renderToast();
  }

  function setDraftField(harness, tier, field, value) {
    var cur = getEffectiveTierValue(harness, tier);
    var next = { backend: cur.backend, model: cur.model, effort: cur.effort };
    next[field] = value;
    var srv = getServerTierValue(harness, tier);
    if (next.model === srv.model && next.effort === srv.effort && next.backend === srv.backend) {
      delete appState.drafts[harness][tier];
    } else {
      appState.drafts[harness][tier] = next;
    }
    appState.feedback = null;
    render();
  }

  function revertRowToDefault(harness, tier) {
    var def = window.WsOnboardingMockApi.BUILTIN_TIERS[harness][tier];
    var srv = getServerTierValue(harness, tier);
    if (def.model === srv.model && def.effort === srv.effort) {
      delete appState.drafts[harness][tier];
    } else {
      appState.drafts[harness][tier] = { backend: def.backend, model: def.model, effort: def.effort };
    }
    appState.feedback = null;
    render();
  }

  function applySuggestedFallback(harness) {
    var applied = false;
    TIER_ORDER.forEach(function (tier) {
      var val = getEffectiveTierValue(harness, tier);
      if (isModelRestricted(harness, val.model)) {
        var fb = mockApi.getSuggestedFallback(harness, tier);
        if (fb) {
          appState.drafts[harness][tier] = fb;
          applied = true;
        }
      }
    });
    if (applied) {
      appState.feedback = {
        harness: harness,
        kind: "warn",
        text: t("tier.actions.fallback_applied")
      };
      render();
    }
  }

  function saveHarness(harness) {
    if (appState.saving) return;
    var dirtyTiers = TIER_ORDER.filter(function (tier) { return isRowDirty(harness, tier); });
    if (!dirtyTiers.length) return;
    appState.saving = true;
    appState.feedback = null;
    render();

    var chain = Promise.resolve();
    dirtyTiers.forEach(function (tier) {
      chain = chain.then(function () {
        var next = getEffectiveTierValue(harness, tier);
        var def = window.WsOnboardingMockApi.BUILTIN_TIERS[harness][tier];
        if (next.model === def.model && next.effort === def.effort) {
          return mockApi.request("/api/config/reset", {
            method: "POST",
            body: JSON.stringify({ scope: "global", key: "agents.tier", selectors: { harness: harness, tier: tier } })
          });
        }
        return mockApi.request("/api/config/set", {
          method: "POST",
          body: JSON.stringify({
            scope: "global",
            key: "agents.tier",
            selectors: { harness: harness, tier: tier },
            value: next
          })
        });
      });
    });

    chain.then(function () {
      appState.drafts[harness] = {};
      appState.saving = false;
      appState.feedback = { harness: harness, kind: "ok", text: t("tier.actions.saved") };
      return loadAll();
    });
  }

  function resetHarnessDefaults(harness) {
    if (appState.saving) return;
    appState.saving = true;
    appState.feedback = null;
    render();

    var chain = Promise.resolve();
    TIER_ORDER.forEach(function (tier) {
      chain = chain.then(function () {
        return mockApi.request("/api/config/reset", {
          method: "POST",
          body: JSON.stringify({ scope: "global", key: "agents.tier", selectors: { harness: harness, tier: tier } })
        });
      });
    });

    chain.then(function () {
      appState.drafts[harness] = {};
      appState.saving = false;
      appState.feedback = { harness: harness, kind: "ok", text: t("tier.actions.restored", t("harness.name." + harness)) };
      return loadAll();
    });
  }

  function startSignIn(harness) {
    mockApi.request("/api/account/harness-auth/start", {
      method: "POST",
      body: JSON.stringify({ harness: harness })
    }).then(function () {
      return loadAll();
    });
  }

  function completeSignIn(harness, code) {
    if (!code) return;
    mockApi.request("/api/account/harness-auth/complete", {
      method: "POST",
      body: JSON.stringify({ harness: harness, input: code })
    }).then(function () {
      return loadAll();
    });
  }

  function cancelSignIn(harness) {
    mockApi.request("/api/account/harness-auth/cancel", {
      method: "POST",
      body: JSON.stringify({ harness: harness })
    }).then(function () {
      return loadAll();
    });
  }

  function buildControlBar() {
    var bar = el("header", "mk-bar");
    bar.setAttribute("aria-label", "Mockup controls");

    var brand = el("div", "mk-brand");
    brand.appendChild(el("span", "mk-pill-tag", t("bar.mockup")));
    bar.appendChild(brand);

    // Surface switch
    var gSurface = el("div", "mk-group");
    gSurface.appendChild(el("span", "mk-lbl", t("bar.surface")));
    var segSurface = el("div", "mk-seg");
    segSurface.setAttribute("role", "group");
    var bHarness = btn("mk-seg-btn", t("bar.surface.harness"), function () {
      appState.surface = "harness";
      render();
    });
    bHarness.setAttribute("aria-pressed", String(appState.surface === "harness"));
    var bGuide = btn("mk-seg-btn", t("bar.surface.guide"), function () {
      appState.surface = "guide";
      render();
    });
    bGuide.setAttribute("aria-pressed", String(appState.surface === "guide"));
    segSurface.appendChild(bHarness);
    segSurface.appendChild(bGuide);
    gSurface.appendChild(segSurface);
    bar.appendChild(gSurface);

    // Layout variant switch (Option A vs Option B)
    var gLayout = el("div", "mk-group");
    if (appState.surface !== "harness") gLayout.setAttribute("data-dimmed", "true");
    gLayout.appendChild(el("span", "mk-lbl", t("bar.layout")));
    var segLayout = el("div", "mk-seg");
    var bA = btn("mk-seg-btn", t("bar.layout.a"), function () {
      appState.surface = "harness";
      appState.layout = "a";
      render();
    });
    bA.setAttribute("aria-pressed", String(appState.layout === "a"));
    var bB = btn("mk-seg-btn", t("bar.layout.b"), function () {
      appState.surface = "harness";
      appState.layout = "b";
      render();
    });
    bB.setAttribute("aria-pressed", String(appState.layout === "b"));
    segLayout.appendChild(bA);
    segLayout.appendChild(bB);
    gLayout.appendChild(segLayout);
    bar.appendChild(gLayout);

    bar.appendChild(el("span", "mk-bar-sp"));

    // Scenario simulator
    var gScenario = el("div", "mk-group");
    gScenario.appendChild(el("span", "mk-lbl", t("bar.scenario")));
    var segScen = el("div", "mk-seg");
    var bDef = btn("mk-seg-btn", t("bar.scenario.default"), function () {
      appState.scenario = mockApi.setScenario("default");
      appState.feedback = null;
      loadAll();
    });
    bDef.setAttribute("aria-pressed", String(appState.scenario === "default"));

    var bGate = btn("mk-seg-btn", "", function () {
      appState.scenario = mockApi.setScenario("plan_gated");
      appState.selectedHarness = "codex";
      appState.feedback = null;
      loadAll();
    });
    bGate.setAttribute("data-tone", "warn");
    bGate.setAttribute("aria-pressed", String(appState.scenario === "plan_gated"));
    bGate.appendChild(el("span", "mk-dot-warn"));
    bGate.appendChild(document.createTextNode(t("bar.scenario.plan_gated")));
    segScen.appendChild(bDef);
    segScen.appendChild(bGate);
    gScenario.appendChild(segScen);
    bar.appendChild(gScenario);

    // Language switch
    var gLang = el("div", "mk-group");
    var segLang = el("div", "mk-seg");
    var bKo = btn("mk-seg-btn", "한국어", function () {
      appState.lang = "ko";
      document.documentElement.setAttribute("data-lang", "ko");
      document.documentElement.lang = "ko";
      render();
    });
    bKo.setAttribute("aria-pressed", String(appState.lang === "ko"));
    var bEn = btn("mk-seg-btn", "English", function () {
      appState.lang = "en";
      document.documentElement.setAttribute("data-lang", "en");
      document.documentElement.lang = "en";
      render();
    });
    bEn.setAttribute("aria-pressed", String(appState.lang === "en"));
    segLang.appendChild(bKo);
    segLang.appendChild(bEn);
    gLang.appendChild(segLang);
    bar.appendChild(gLang);

    return bar;
  }

  function buildLogo() {
    var wrap = el("div", "dlogo-wrap");
    var mark = el("span", "dlogo-mark");
    mark.innerHTML = '<svg width="16" height="16" viewBox="0 0 16 16" fill="none" aria-hidden="true"><path d="M2.5 4.2 5.4 12l2.6-5.2L10.6 12l2.9-7.8" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/></svg>';
    wrap.appendChild(mark);
    wrap.appendChild(el("span", "dlogo-text", "Werkschaft"));
    wrap.appendChild(el("span", "dlogo-alpha", "alpha"));
    return wrap;
  }

  function buildHarnessIcon(id, small) {
    var s = el("span", small ? "hb sm" : "hb");
    s.setAttribute("data-h", id);
    s.setAttribute("aria-hidden", "true");
    return s;
  }

  function buildStatusChip(info) {
    var tone = info.state === "ready" ? "ok" : info.state === "signin" ? "warn" : "muted";
    var chip = el("span", "wob-chip", t("harness.chip." + info.state));
    chip.setAttribute("data-tone", tone);
    return chip;
  }

  function buildSignInInline(info) {
    var box = el("div", "wob-attempt");
    box.appendChild(el("p", "wob-attempt-text", t("harness.signin_waiting")));
    var form = el("form", "wob-paste");
    var inp = el("input", "wb-input");
    inp.type = "text";
    inp.value = "mock-auth-code";
    inp.placeholder = t("harness.signin_placeholder");
    var submit = el("button", "wob-btn sm wob-primary", t("harness.signin_submit"));
    submit.type = "submit";
    var cancel = btn("wob-btn sm wob-ghost", t("harness.signin_cancel"), function (e) {
      e.stopPropagation();
      cancelSignIn(info.id);
    });
    form.addEventListener("submit", function (e) {
      e.preventDefault();
      e.stopPropagation();
      completeSignIn(info.id, inp.value.trim() || "mock-auth-code");
    });
    form.addEventListener("click", function (e) { e.stopPropagation(); });
    form.appendChild(inp);
    form.appendChild(submit);
    form.appendChild(cancel);
    box.appendChild(form);
    return box;
  }

  function buildTierDrawer(harnessId, showTabs) {
    var info = harnessReadiness(harnessId);
    var dirty = isHarnessDirty(harnessId);
    var customized = isHarnessCustomized(harnessId);
    var hasPlanWarn = harnessHasPlanWarning(harnessId);

    var drawer = el("section", "ht-drawer");
    drawer.setAttribute("aria-label", t("tier.section.title"));

    // Header strip
    var head = el("div", "ht-drawer-head");
    if (showTabs) {
      var tabs = el("div", "ht-tabs");
      tabs.setAttribute("role", "tablist");
      HARNESS_ORDER.forEach(function (id) {
        var tab = btn("ht-tab", "", function () {
          appState.selectedHarness = id;
          appState.feedback = null;
          render();
        });
        tab.setAttribute("role", "tab");
        tab.setAttribute("aria-selected", String(id === harnessId));
        tab.appendChild(buildHarnessIcon(id, true));
        tab.appendChild(document.createTextNode(t("harness.name." + id)));
        if (harnessHasPlanWarning(id)) {
          tab.appendChild(el("span", "mk-dot-warn"));
        }
        tabs.appendChild(tab);
      });
      head.appendChild(tabs);
    } else {
      var titleGroup = el("div", "mk-group");
      titleGroup.appendChild(buildHarnessIcon(harnessId, false));
      titleGroup.appendChild(el("strong", "", info.name + " · " + t("tier.section.title")));
      titleGroup.appendChild(buildStatusChip(info));
      head.appendChild(titleGroup);
    }

    var actions = el("div", "ht-head-actions");
    if (dirty) {
      var dpill = el("span", "ht-dirty-pill");
      dpill.appendChild(el("span", "ht-dirty-dot"));
      dpill.appendChild(document.createTextNode(t("tier.actions.dirty")));
      actions.appendChild(dpill);
    }
    var resetBtn = btn("wob-btn sm wob-ghost", t("tier.actions.reset"), function () {
      resetHarnessDefaults(harnessId);
    });
    resetBtn.disabled = appState.saving || (!customized && !dirty);
    var saveBtn = btn("wob-btn sm wob-primary", appState.saving ? t("tier.actions.saving") : t("tier.actions.save"), function () {
      saveHarness(harnessId);
    });
    saveBtn.disabled = appState.saving || !dirty;
    actions.appendChild(resetBtn);
    actions.appendChild(saveBtn);
    head.appendChild(actions);
    drawer.appendChild(head);

    // Calm educational callout
    var edu = el("div", "ht-edu");
    edu.appendChild(el("span", "ht-edu-ico", "i"));
    var eduBody = el("div", "ht-edu-body");
    eduBody.appendChild(el("p", "ht-edu-title", t("tier.edu.title")));
    eduBody.appendChild(el("p", "ht-edu-text", t("tier.edu.body")));
    edu.appendChild(eduBody);
    drawer.appendChild(edu);

    // Plan-gated warning callout when active
    if (hasPlanWarn) {
      var alert = el("div", "ht-plan-alert");
      alert.setAttribute("role", "status");
      var alertMain = el("div", "ht-plan-alert-main");
      alertMain.appendChild(el("p", "ht-plan-alert-title", t("tier.plan_alert.title")));
      alertMain.appendChild(el("p", "ht-plan-alert-text", t("tier.plan_alert.body")));
      alert.appendChild(alertMain);
      if (mockApi.getSuggestedFallback(harnessId, "large")) {
        alert.appendChild(btn("wob-btn sm wob-warn-btn", t("tier.plan_alert.apply"), function () {
          applySuggestedFallback(harnessId);
        }));
      }
      drawer.appendChild(alert);
    }

    // 4-Tier inline rows
    var list = el("div", "ht-list");
    TIER_ORDER.forEach(function (tier) {
      var val = getEffectiveTierValue(harnessId, tier);
      var def = window.WsOnboardingMockApi.BUILTIN_TIERS[harnessId][tier];
      var rowDirty = isRowDirty(harnessId, tier);
      var restricted = isModelRestricted(harnessId, val.model);
      var isDef = isDefaultValue(harnessId, tier, val);

      var row = el("div", "ht-row");
      row.setAttribute("data-tier", tier);
      if (rowDirty) row.setAttribute("data-dirty", "true");
      if (restricted) row.setAttribute("data-restricted", "true");

      // Column 1: Tier identity + role + default reference
      var colInfo = el("div", "ht-tier-info");
      var topLine = el("div", "ht-tier-top");
      var tBadge = el("span", "ht-tier-badge", tier);
      tBadge.setAttribute("data-tier", tier);
      topLine.appendChild(tBadge);
      topLine.appendChild(el("span", "ht-tradeoff", t("tier." + tier + ".tag")));
      colInfo.appendChild(topLine);
      colInfo.appendChild(el("p", "ht-tier-desc", t("tier." + tier + ".desc")));
      colInfo.appendChild(el("span", "ht-tier-def", t("tier.default_label") + ": " + def.model + " · " + def.effort));
      row.appendChild(colInfo);

      // Column 2: Model selector
      var colModel = el("label", "ht-field");
      colModel.appendChild(el("span", "ht-field-lbl", t("tier.field.model")));
      var selModel = el("select", "wb-select");
      if (restricted) selModel.setAttribute("data-restricted", "true");
      info.models.forEach(function (m) {
        var opt = el("option");
        opt.value = m.id;
        opt.textContent = m.id + (m.plan_restricted ? t("tier.model_restricted_suffix") : "");
        if (m.id === val.model) opt.selected = true;
        selModel.appendChild(opt);
      });
      selModel.addEventListener("change", function () {
        setDraftField(harnessId, tier, "model", selModel.value);
      });
      colModel.appendChild(selModel);
      row.appendChild(colModel);

      // Column 3: Effort selector
      var colEffort = el("label", "ht-field");
      colEffort.appendChild(el("span", "ht-field-lbl", t("tier.field.effort")));
      var selEffort = el("select", "wb-select");
      info.efforts.forEach(function (ef) {
        var opt = el("option");
        opt.value = ef;
        opt.textContent = ef;
        if (ef === val.effort) opt.selected = true;
        selEffort.appendChild(opt);
      });
      selEffort.addEventListener("change", function () {
        setDraftField(harnessId, tier, "effort", selEffort.value);
      });
      colEffort.appendChild(selEffort);
      row.appendChild(colEffort);

      // Column 4: Status chip + quick row revert
      var colState = el("div", "ht-row-state");
      var stateTone = restricted ? "warn" : rowDirty ? "primary" : isDef ? "muted" : "ok";
      var stateText = restricted ? t("tier.state.restricted")
        : rowDirty ? t("tier.state.dirty")
        : isDef ? t("tier.state.default")
        : t("tier.state.custom");
      var chip = el("span", "wob-chip", stateText);
      chip.setAttribute("data-tone", stateTone);
      colState.appendChild(chip);

      var rev = btn("wob-icon-btn", "↺", function () {
        revertRowToDefault(harnessId, tier);
      });
      rev.title = t("tier.revert_row");
      rev.setAttribute("aria-label", t("tier.revert_row"));
      rev.disabled = isDef;
      colState.appendChild(rev);
      row.appendChild(colState);

      list.appendChild(row);
    });
    drawer.appendChild(list);

    // Footer with status message & /settings?section=agents deep link
    var foot = el("div", "ht-drawer-foot");
    if (appState.feedback && appState.feedback.harness === harnessId) {
      var msg = el("span", "ht-status-msg", appState.feedback.text);
      msg.setAttribute("data-kind", appState.feedback.kind);
      foot.appendChild(msg);
    } else {
      foot.appendChild(el("span", ""));
    }
    foot.appendChild(btn("wob-link", t("tier.actions.advanced"), function () {
      showToast(t("toast.settings_nav", "/settings?section=agents"));
    }));
    drawer.appendChild(foot);

    return drawer;
  }

  function buildOptionA() {
    var wrap = el("div");
    var cards = el("div", "wob-cards");

    HARNESS_ORDER.forEach(function (id) {
      var info = harnessReadiness(id);
      var selected = appState.selectedHarness === id;
      var warn = harnessHasPlanWarning(id);
      var c = el("div", "wob-card");
      c.setAttribute("role", "button");
      c.tabIndex = 0;
      c.setAttribute("data-harness", id);
      c.setAttribute("data-selected", String(selected));
      c.addEventListener("click", function () {
        appState.selectedHarness = id;
        appState.feedback = null;
        render();
      });
      c.addEventListener("keydown", function (e) {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          appState.selectedHarness = id;
          appState.feedback = null;
          render();
        }
      });

      var head = el("div", "wob-card-head");
      head.appendChild(buildHarnessIcon(id, false));
      head.appendChild(el("span", "wob-card-name", info.name));
      head.appendChild(buildStatusChip(info));
      c.appendChild(head);

      c.appendChild(el("div", "wob-card-models", harnessDigest(id)));

      if (info.state === "signin") {
        c.appendChild(el("p", "wob-card-note", t("harness.signin_hint")));
      } else {
        c.appendChild(el("p", "wob-card-note", t("harness.ready_hint")));
      }

      if (info.signIn && info.signIn.state === "waiting") {
        c.appendChild(buildSignInInline(info));
      } else {
        var foot = el("div", "wob-card-foot");
        var acts = el("div", "wob-card-acts");
        if (info.state === "signin") {
          acts.appendChild(btn("wob-btn sm wob-primary", t("harness.sign_in"), function (e) {
            e.stopPropagation();
            startSignIn(id);
          }));
        }
        acts.appendChild(btn("wob-btn sm wob-ghost", t("harness.recheck"), function (e) {
          e.stopPropagation();
          loadAll().then(function () { showToast(t("toast.rechecked")); });
        }));
        foot.appendChild(acts);

        if (warn) {
          var wChip = el("span", "wob-chip", t("harness.chip.plan_warn"));
          wChip.setAttribute("data-tone", "warn");
          foot.appendChild(wChip);
        } else if (selected) {
          var eChip = el("span", "wob-chip no-dot", t("harness.chip.editing"));
          eChip.setAttribute("data-tone", "primary");
          foot.appendChild(eChip);
        }
        c.appendChild(foot);
      }

      cards.appendChild(c);
    });

    wrap.appendChild(cards);
    wrap.appendChild(buildPiRow());
    wrap.appendChild(buildTierDrawer(appState.selectedHarness, true));
    return wrap;
  }

  function buildOptionB() {
    var grid = el("div", "wb2-grid");
    var left = el("div", "wb2-left");

    var rail = el("div", "wb2-rail");
    rail.appendChild(el("div", "wb2-rail-lbl", t("tier.rail.title")));

    HARNESS_ORDER.forEach(function (id) {
      var info = harnessReadiness(id);
      var selected = appState.selectedHarness === id;
      var warn = harnessHasPlanWarning(id);

      var item = el("div", "wb2-hitem");
      item.setAttribute("role", "button");
      item.tabIndex = 0;
      item.setAttribute("data-selected", String(selected));
      item.addEventListener("click", function () {
        appState.selectedHarness = id;
        appState.feedback = null;
        render();
      });
      item.addEventListener("keydown", function (e) {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          appState.selectedHarness = id;
          appState.feedback = null;
          render();
        }
      });

      var top = el("div", "wb2-hitem-top");
      top.appendChild(buildHarnessIcon(id, true));
      top.appendChild(el("span", "wb2-hitem-name", info.name));
      if (warn) {
        var wChip = el("span", "wob-chip", t("harness.chip.plan_warn"));
        wChip.setAttribute("data-tone", "warn");
        top.appendChild(wChip);
      } else {
        top.appendChild(buildStatusChip(info));
      }
      item.appendChild(top);

      var meta = el("div", "wb2-hitem-meta");
      meta.appendChild(el("span", "", harnessDigest(id)));
      item.appendChild(meta);

      if (info.signIn && info.signIn.state === "waiting") {
        item.appendChild(buildSignInInline(info));
      } else if (info.state === "signin") {
        var acts = el("div", "wb2-hitem-acts");
        acts.appendChild(btn("wob-btn sm wob-primary", t("harness.sign_in"), function (e) {
          e.stopPropagation();
          startSignIn(id);
        }));
        acts.appendChild(btn("wob-btn sm wob-ghost", t("harness.recheck"), function (e) {
          e.stopPropagation();
          loadAll().then(function () { showToast(t("toast.rechecked")); });
        }));
        item.appendChild(acts);
      }

      rail.appendChild(item);
    });

    left.appendChild(rail);
    left.appendChild(buildPiRow());

    // Compact 4-tier legend below harness list in Option B
    var legend = el("div", "wb2-legend");
    legend.appendChild(el("h4", "wb2-legend-title", t("tier.legend.title")));
    var ul = el("ul", "wb2-legend-list");
    TIER_ORDER.forEach(function (tier) {
      var li = el("li", "wb2-legend-item");
      var badge = el("span", "ht-tier-badge", tier);
      badge.setAttribute("data-tier", tier);
      li.appendChild(badge);
      li.appendChild(el("span", "", t("tier." + tier + ".tag")));
      ul.appendChild(li);
    });
    legend.appendChild(ul);
    left.appendChild(legend);

    var right = el("div", "wb2-right");
    right.appendChild(buildTierDrawer(appState.selectedHarness, false));

    grid.appendChild(left);
    grid.appendChild(right);
    return grid;
  }

  function buildPiRow() {
    var pi = (appState.account && appState.account.pi_runtime) || { installed: false };
    var row = el("div", "wob-pi");
    row.appendChild(buildHarnessIcon("pi-rpc", true));
    row.appendChild(el("span", "wob-pi-name", t("harness.pi")));
    row.appendChild(el("span", "wob-opt", t("harness.optional")));
    var chip = el("span", "wob-chip", pi.installed ? "Ready" : t("harness.chip.missing"));
    chip.setAttribute("data-tone", pi.installed ? "ok" : "muted");
    row.appendChild(chip);
    row.appendChild(el("span", "wob-foot-sp"));
    row.appendChild(btn("wob-link", t("harness.open_account"), function () {
      showToast(t("toast.settings_nav", "/settings?section=account"));
    }));
    return row;
  }

  function buildHarnessSurface() {
    var landing = el("main", "dlanding");
    landing.appendChild(buildLogo());

    var wob = el("section", "wob");
    wob.setAttribute("data-layout", appState.layout);
    var shell = el("div", "wob-shell");

    // Left TOC
    var toc = el("nav", "wob-toc");
    var head = el("div", "wob-toc-head");
    head.appendChild(el("span", "wob-kicker", t("ob.kicker")));
    head.appendChild(el("h2", "wob-title", t("ob.title")));
    var ready = readyCount();
    var badge = el("span", "wob-badge", t("ob.badge.progress", ready > 0 ? 1 : 0, 3));
    if (ready > 0) badge.setAttribute("data-state", "ready");
    head.appendChild(badge);
    toc.appendChild(head);

    toc.appendChild(el("p", "wob-toc-label", t("ob.toc.setup")));
    var ol = el("ol", "wob-toc-list");
    [
      { id: "harness", label: t("ob.step.harness"), current: true, done: ready > 0 },
      { id: "companion", label: t("ob.step.companion"), current: false, done: false },
      { id: "tour", label: t("ob.step.tour"), current: false, done: false }
    ].forEach(function (step, idx) {
      var li = el("li");
      var b = btn("wob-toc-item", "", function () {
        if (!step.current) showToast(t("toast.other_step"));
      });
      if (step.current) b.setAttribute("aria-current", "step");
      if (step.done) b.setAttribute("data-status", "done");
      b.appendChild(el("span", "wob-toc-n", step.done ? "✓" : String(idx + 1)));
      b.appendChild(el("span", "", step.label));
      li.appendChild(b);
      ol.appendChild(li);
    });
    toc.appendChild(ol);

    var tocFoot = el("div", "wob-toc-foot");
    var gBtn = btn("wob-toc-guide-btn", "", function () {
      appState.surface = "guide";
      render();
    });
    gBtn.appendChild(el("span", "", t("ob.toc.guide_btn")));
    gBtn.appendChild(el("span", "", "↗"));
    tocFoot.appendChild(gBtn);
    toc.appendChild(tocFoot);

    shell.appendChild(toc);

    // Main content
    var main = el("div", "wob-main");
    var crumbRow = el("div", "wob-crumb-row");
    crumbRow.appendChild(el("p", "wob-crumb", t("ob.crumb")));
    crumbRow.appendChild(el("span", "wob-layout-chip", t("ob.layout_tag." + appState.layout)));
    main.appendChild(crumbRow);

    var body = el("div", "wob-body");
    body.appendChild(el("h3", "wob-step-title", t("harness.title")));
    body.appendChild(el("p", "wob-step-lead", t("harness.lead")));
    body.appendChild(appState.layout === "b" ? buildOptionB() : buildOptionA());
    main.appendChild(body);

    var foot = el("div", "wob-foot");
    foot.appendChild(el("span", "wob-foot-sp"));
    foot.appendChild(btn("wob-btn wob-primary", t("ob.next"), function () {
      showToast(t("toast.other_step"));
    }));
    main.appendChild(foot);

    shell.appendChild(main);
    wob.appendChild(shell);
    landing.appendChild(wob);
    return landing;
  }

  function buildShot(items) {
    var fig = el("figure", "dshot");
    var mock = el("div", "dshot-mock");
    items.forEach(function (it) {
      var box = el("span", "dshot-box");
      if (it.badge) box.appendChild(el("span", "dshot-callout", it.badge));
      box.appendChild(document.createTextNode(it.text));
      mock.appendChild(box);
    });
    fig.appendChild(mock);
    return fig;
  }

  function buildGuideTiersStep() {
    var li = el("li", "dstep");
    li.setAttribute("data-step", "tiers");

    var h = el("h3", "", t("guide.step.tiers.title"));
    h.appendChild(el("span", "dstep-new-tag", t("guide.step.tiers.new")));
    li.appendChild(h);
    li.appendChild(el("p", "", t("guide.step.tiers.body")));

    var card = el("div", "gd-tier-card");

    // 4-tier guide grid
    var grid = el("div", "gd-tier-grid");
    TIER_ORDER.forEach(function (tier) {
      var box = el("div", "gd-tier-box");
      var bh = el("div", "gd-tier-box-head");
      var badge = el("span", "ht-tier-badge", tier);
      badge.setAttribute("data-tier", tier);
      bh.appendChild(badge);
      bh.appendChild(el("span", "ht-tradeoff", t("tier." + tier + ".tag")));
      box.appendChild(bh);
      box.appendChild(el("p", "gd-tier-box-desc", t("tier." + tier + ".desc")));

      var codexDef = window.WsOnboardingMockApi.BUILTIN_TIERS.codex[tier];
      var claudeDef = window.WsOnboardingMockApi.BUILTIN_TIERS.claude[tier];
      box.appendChild(el("span", "gd-tier-box-ex", "Codex: " + codexDef.model + " · Claude: " + claudeDef.model));
      grid.appendChild(box);
    });
    card.appendChild(grid);

    // Effort explanation bar
    var effortBar = el("div", "gd-effort-bar");
    effortBar.appendChild(el("h4", "", t("guide.tiers.effort_title")));
    effortBar.appendChild(el("p", "gd-tier-box-desc", t("guide.tiers.effort_body")));
    var pills = el("div", "gd-effort-pills");
    ["low", "medium", "high", "xhigh"].forEach(function (ef) {
      var p = el("span", "gd-effort-pill");
      p.appendChild(el("b", "", ef));
      p.appendChild(document.createTextNode(t("guide.tiers.effort." + ef)));
      pills.appendChild(p);
    });
    effortBar.appendChild(pills);
    card.appendChild(effortBar);

    // Live mapping snapshot synced with mock-api.js
    var hId = appState.selectedHarness || "codex";
    var warn = harnessHasPlanWarning(hId);
    var live = el("div", "gd-live-summary");
    if (warn) live.setAttribute("data-warn", "true");
    var lHead = el("div", "gd-live-head");
    lHead.appendChild(el("strong", "", t("guide.tiers.live_title", t("harness.name." + hId))));
    var statusChip = el("span", "wob-chip", warn ? t("guide.tiers.live_warn") : t("guide.tiers.live_ok"));
    statusChip.setAttribute("data-tone", warn ? "warn" : "ok");
    lHead.appendChild(statusChip);
    live.appendChild(lHead);

    var chips = el("div", "gd-live-chips");
    TIER_ORDER.forEach(function (tier) {
      var val = getEffectiveTierValue(hId, tier);
      var restricted = isModelRestricted(hId, val.model);
      var c = el("span", "gd-live-chip", tier + ": " + val.model + " (" + val.effort + ")");
      if (restricted) c.setAttribute("data-restricted", "true");
      chips.appendChild(c);
    });
    live.appendChild(chips);
    card.appendChild(live);

    // Direct action links
    var acts = el("div", "gd-tier-actions");
    acts.appendChild(btn("wob-btn sm wob-primary", t("guide.tiers.btn_step1"), function () {
      appState.surface = "harness";
      render();
    }));
    acts.appendChild(btn("wob-link", t("guide.tiers.btn_settings"), function () {
      showToast(t("toast.settings_nav", "/settings?section=agents"));
    }));
    card.appendChild(acts);

    li.appendChild(card);
    return li;
  }

  function buildGuideSurface() {
    var landing = el("main", "dlanding");
    landing.appendChild(buildLogo());

    var article = el("article", "dguide");
    var head = el("header", "dguide-head");
    var headText = el("div");
    headText.appendChild(el("h2", "", t("guide.title")));
    headText.appendChild(el("p", "", t("guide.lead")));
    head.appendChild(headText);
    head.appendChild(btn("wob-btn sm wob-ghost", t("guide.jump_setup") + " →", function () {
      appState.surface = "harness";
      render();
    }));
    article.appendChild(head);

    var ol = el("ol", "dguide-list");
    var preSteps = appState.lang === "ko" ? [
      { id: "open", shots: [{ text: "‹ Ctrl+`" }, { text: "세션 목록" }] },
      { id: "workspace", shots: [{ badge: "1", text: "+ 워크스페이스" }, { badge: "2", text: "~/repo" }, { badge: "3", text: "추가" }] },
      { id: "new", shots: [{ badge: "1", text: "main · +" }, { text: "Codex / Claude" }, { badge: "2", text: "시작" }] },
      { id: "ask", shots: [{ text: "\"화이트보드 사용해주세요\"" }] },
      { id: "board", shots: [{ badge: "1", text: "보드 업데이트 ↗" }, { badge: "2", text: "화이트보드 토픽" }] },
      { id: "answer", shots: [{ badge: "1", text: "(a) 선택지 A" }, { badge: "2", text: "전송" }] },
      { id: "files", shots: [{ text: "대화" }, { text: "파일" }] }
    ] : [
      { id: "open", shots: [{ text: "‹ Ctrl+`" }, { text: "Sessions" }] },
      { id: "workspace", shots: [{ badge: "1", text: "+ Workspace" }, { badge: "2", text: "~/repo" }, { badge: "3", text: "Add" }] },
      { id: "new", shots: [{ badge: "1", text: "main · +" }, { text: "Codex / Claude" }, { badge: "2", text: "Start" }] },
      { id: "ask", shots: [{ text: "\"Please use the whiteboard.\"" }] },
      { id: "board", shots: [{ badge: "1", text: "Board update ↗" }, { badge: "2", text: "Whiteboard topic" }] },
      { id: "answer", shots: [{ badge: "1", text: "(a) Option A" }, { badge: "2", text: "Send" }] },
      { id: "files", shots: [{ text: "Chat" }, { text: "Files" }] }
    ];

    preSteps.forEach(function (st) {
      var li = el("li", "dstep");
      li.setAttribute("data-step", st.id);
      li.appendChild(el("h3", "", t("guide.step." + st.id + ".title")));
      li.appendChild(el("p", "", t("guide.step." + st.id + ".body")));
      li.appendChild(buildShot(st.shots));
      ol.appendChild(li);
    });

    ol.appendChild(buildGuideTiersStep());

    var last = el("li", "dstep");
    last.setAttribute("data-step", "settings");
    last.appendChild(el("h3", "", t("guide.step.settings.title")));
    last.appendChild(el("p", "", t("guide.step.settings.body")));
    last.appendChild(buildShot(appState.lang === "ko"
      ? [{ text: "⚙ 설정" }, { text: "에이전트 · 티어 · 테마 · 언어" }]
      : [{ text: "⚙ Settings" }, { text: "Agents · Tiers · Theme · Language" }]));
    ol.appendChild(last);

    article.appendChild(ol);
    landing.appendChild(article);
    return landing;
  }

  function renderToast() {
    var existing = document.getElementById("mk-toast-root");
    if (existing) existing.remove();
    if (!appState.toast) return;
    var box = el("div", "mk-toast");
    box.id = "mk-toast-root";
    box.setAttribute("role", "status");
    box.appendChild(el("span", "", appState.toast));
    var x = btn("mk-toast-close", "✕", function () {
      appState.toast = null;
      renderToast();
    });
    x.setAttribute("aria-label", "Close");
    box.appendChild(x);
    document.body.appendChild(box);
  }

  function render() {
    var root = document.getElementById("app");
    if (!root) return;
    root.textContent = "";
    var shell = el("div", "mk-shell");
    shell.appendChild(buildControlBar());
    var stage = el("div", "mk-stage");
    stage.appendChild(appState.surface === "guide" ? buildGuideSurface() : buildHarnessSurface());
    shell.appendChild(stage);
    root.appendChild(shell);
    renderToast();
  }

  document.documentElement.setAttribute("data-lang", appState.lang);
  document.documentElement.lang = appState.lang;
  loadAll();
})();
