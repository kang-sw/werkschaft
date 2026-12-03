(function () {
  "use strict";

  var CHAPTER_GROUPS = {
    basic: {
      label: "기본 설정 및 시작 가이드",
      tabTitle: "기본",
      chapters: [
        { id: "harness", label: "하네스 & 계정 연결", deepLink: "/settings?section=account" },
        { id: "basic-tiers", label: "에이전트 티어", deepLink: "/settings?section=tiers" },
        { id: "workflow", label: "워크플로우 & 화이트보드", deepLink: "/settings?section=workflow" },
        { id: "companion", label: "컴패니언 & 둘러보기", deepLink: "/settings?section=companion" }
      ]
    },
    advanced: {
      label: "심화 라우팅 및 운영 제어",
      tabTitle: "심화",
      chapters: [
        { id: "tiers-routing", label: "에이전트 티어 라우팅", deepLink: "/settings?section=tier_routing" },
        { id: "compaction", label: "컴팩션 & 컨텍스트 관리", deepLink: "/settings?section=compaction" },
        { id: "workflow-adv", label: "워크플로우 심화 설정", deepLink: "/settings?section=workflow" }
      ]
    }
  };

  var VP_HINTS = {
    wide: "넓은 화면 (≥1700px): 좌측 기본|심화 목차와 우측 릴리즈 노트 카드가 나란히 고정됩니다.",
    standard: "표준 화면 (1440px): 우측 카드가 상단 'v0.55 새 소식' 배지로 접힙니다. 배지를 클릭해 팝업을 열어보세요.",
    narrow: "좁은 화면 (≤760px): 목차가 상단 칩 행으로 접히고 좌측 세션 레일이 서랍으로 전환됩니다."
  };

  // Basic agents.tier catalog per harness
  var BASIC_TIER_META = [
    { tier: "small", tag: "경량", desc: "빠른 탐색 · 요약 · 경미한 수정" },
    { tier: "medium", tag: "균형", desc: "일반 작업 및 서브에이전트 실행" },
    { tier: "large", tag: "고급", desc: "다중 파일 수정 및 코드 리뷰" },
    { id: "xlarge", tag: "최고", desc: "복합 아키텍처 설계 및 난제 해결" }
  ];

  var BASIC_HARNESS_CATALOG = {
    claude: {
      models: ["claude-haiku-4-5", "claude-sonnet-4-5", "claude-sonnet-4-6", "claude-opus-4-5"],
      efforts: ["off", "low", "medium", "high"],
      defaults: {
        small: { model: "claude-haiku-4-5", effort: "low" },
        medium: { model: "claude-sonnet-4-6", effort: "medium" },
        large: { model: "claude-opus-4-5", effort: "high" },
        xlarge: { model: "claude-opus-4-5", effort: "high" }
      }
    },
    codex: {
      models: ["gpt-5.1-codex-mini", "gpt-5.2-codex", "gpt-5.3-codex", "gpt-5.4"],
      efforts: ["low", "medium", "high", "xhigh"],
      defaults: {
        small: { model: "gpt-5.1-codex-mini", effort: "low" },
        medium: { model: "gpt-5.2-codex", effort: "medium" },
        large: { model: "gpt-5.3-codex", effort: "high" },
        xlarge: { model: "gpt-5.3-codex", effort: "xhigh" }
      }
    },
    agy: {
      models: ["gemini-3-flash-lite", "gemini-3-flash", "gemini-3.1-pro"],
      efforts: ["low", "medium", "high"],
      defaults: {
        small: { model: "gemini-3-flash", effort: "low" },
        medium: { model: "gemini-3-flash", effort: "medium" },
        large: { model: "gemini-3.1-pro", effort: "high" },
        xlarge: { model: "gemini-3.1-pro", effort: "high" }
      }
    }
  };

  function makeInitialBasicState() {
    var out = {};
    Object.keys(BASIC_HARNESS_CATALOG).forEach(function (h) {
      var defs = BASIC_HARNESS_CATALOG[h].defaults;
      out[h] = { saved: {}, draft: {} };
      BASIC_TIER_META.forEach(function (m) {
        out[h].saved[m.tier] = { model: defs[m.tier].model, effort: defs[m.tier].effort };
        out[h].draft[m.tier] = { model: defs[m.tier].model, effort: defs[m.tier].effort };
      });
    });
    return out;
  }

  var TRACES = {
    explore: [
      { cls: "start", text: "explore:S" },
      { cls: "", text: "fast-readers" },
      { cls: "end", text: "agy.small" },
      { binding: "agy · google · gemini-3-flash · low" }
    ],
    implementer: [
      { cls: "start", text: "implementer:L" },
      { cls: "", text: "heavy-coders" },
      { cls: "end", text: "codex.large" },
      { binding: "codex · openai · gpt-5.3-codex · high" }
    ],
    "code-reviewer": [
      { cls: "start", text: "code-reviewer:L" },
      { cls: "end", text: "bundle:deep-review" },
      { binding: "claude (opus) + codex (gpt-5.3) · parallel" }
    ],
    "compaction-summary": [
      { cls: "start", text: "compaction-summary:S" },
      { cls: "end", text: "agy.small" },
      { binding: "agy · google · gemini-3-flash · low" }
    ],
    "fast-readers": [
      { cls: "start", text: "fast-readers:*" },
      { cls: "end", text: "agy.*" },
      { binding: "agy · 요청 크기 유지 (S/M/L/XL)" }
    ],
    "heavy-coders": [
      { cls: "start", text: "heavy-coders:L" },
      { cls: "end", text: "codex.large" },
      { binding: "L→codex.large · M→claude.medium 예외 적용" }
    ],
    "lead-default": [
      { cls: "start", text: "@lead-default:*" },
      { cls: "fall", text: "호출자 폴백" },
      { binding: "현재 호출자 하네스의 기본 크기를 따릅니다" }
    ],
    "deep-review": [
      { cls: "start", text: "bundle:deep-review" },
      { cls: "end", text: "multi-slot" },
      { binding: "claude.large + codex.large 동시 검증" }
    ]
  };

  var RELEASE_NOTES = {
    "v0.55.0": {
      date: "2026-12-03",
      i18n: {
        ko: {
          kicker: "릴리즈 노트 · 11개 언어 내장",
          title: "새 소식",
          summary: "Electron 데스크톱 셸 전환과 Go Core 백그라운드 파이프 통합, 그리고 3단 카드·튜토리얼 허브가 도입되었습니다.",
          items: [
            { tag: "Shell", tagCls: "shell", title: "Electron 데스크톱 셸 전환 (Cutover)", desc: "네이티브 창 프레임과 트레이 상주, 다중 워크트리 즉시 전환 및 로컬 파일 열기를 지원합니다." },
            { tag: "Core", tagCls: "core", title: "Go Core 파이프 홀더 & 런타임 통합", desc: "장시간 실행 워커와 백그라운드 명령의 stdout/stderr 스트림 수명주기를 단일 파이프 홀더로 안정화했습니다." },
            { tag: "UI", tagCls: "ui", title: "ws:view 3단 카드 & 홈 튜토리얼 허브", desc: "화이트보드 카드 위계(요약/상세/액션)와 기본/심화 탭이 분리된 홈 튜토리얼 허브가 추가되었습니다." }
          ],
          footerMore: "전체 변경 이력 ↗",
          footerMark: "읽음 표시"
        },
        en: {
          kicker: "RELEASE NOTES · 11 LANGUAGES",
          title: "What's New",
          summary: "Completes the Electron desktop shell cutover, Go Core pipe holders, and the new 3-tier cards & Home Tutorial Hub.",
          items: [
            { tag: "Shell", tagCls: "shell", title: "Electron Desktop Shell Cutover", desc: "Native window chrome, system tray integration, and instant multi-worktree switching out of the box." },
            { tag: "Core", tagCls: "core", title: "Go Core Pipe Holders", desc: "Unified stdout/stderr stream ownership across long-running background commands and spawned workers." },
            { tag: "UI", tagCls: "ui", title: "ws:view 3-Tier Cards & Home Tutorial Hub", desc: "Structured whiteboard card hierarchy paired with Basic/Advanced Home guide tabs and inline settings." }
          ],
          footerMore: "Full changelog ↗",
          footerMark: "Mark as read"
        },
        ja: {
          kicker: "リリースノート · 11言語内蔵",
          title: "新着情報",
          summary: "Electron デスクトップシェル移行、Go Core パイプホルダー統合、3段カードとホームチュートリアルハブを導入しました。",
          items: [
            { tag: "Shell", tagCls: "shell", title: "Electron デスクトップシェル移行", desc: "ネイティブウィンドウ枠、トレイ常駐、複数ワークツリーの即時切り替えに対応しました。" },
            { tag: "Core", tagCls: "core", title: "Go Core パイプホルダー統合", desc: "長時間バックグラウンド実行とワーカーストリームのライフサイクルを単一パイプホルダーで安定化しました。" },
            { tag: "UI", tagCls: "ui", title: "ws:view 3段カード & チュートリアルハブ", desc: "ホワイトボードカード階層と基本・上級タブを備えたホームチュートリアルハブを追加しました。" }
          ],
          footerMore: "すべての変更履歴 ↗",
          footerMark: "既読にする"
        }
      }
    },
    "v0.54.1": {
      date: "2026-11-24",
      i18n: {
        ko: {
          kicker: "릴리즈 노트 · 이전 버전",
          title: "변경 내역",
          summary: "티어 라우팅 그래프 편집기와 파괴적 작업 보호를 위한 1.5초 홀드 투 컨펌 패턴이 추가되었습니다.",
          items: [
            { tag: "UI", tagCls: "ui", title: "티어 라우팅 DAG & 번들 매트릭스", desc: "역할-그룹-하네스 연결을 드래그로 편집하고 @caller/@lead 동적 해석을 실시간 추적합니다." },
            { tag: "Safety", tagCls: "safety", title: "1.5초 Hold-to-Confirm 안전 게이지", desc: "프로세스 강제 종료나 워크트리 정리를 클릭 실수로부터 보호하는 방사형·막대형 홀드 버튼을 적용했습니다." }
          ],
          footerMore: "전체 변경 이력 ↗",
          footerMark: "최신 버전 보기"
        },
        en: {
          kicker: "RELEASE NOTES · PREVIOUS",
          title: "Changelog",
          summary: "Added the interactive Tier Routing DAG editor and 1.5s hold-to-confirm protection for destructive actions.",
          items: [
            { tag: "UI", tagCls: "ui", title: "Tier Routing DAG & Bundle Matrix", desc: "Drag-wire roles, groups, and harness terminals with live @caller/@lead resolution tracing." },
            { tag: "Safety", tagCls: "safety", title: "1.5s Hold-to-Confirm Guard", desc: "Radial and progress-bar hold gestures prevent accidental process stops or archive actions." }
          ],
          footerMore: "Full changelog ↗",
          footerMark: "Back to latest"
        },
        ja: {
          kicker: "リリースノート · 以前のバージョン",
          title: "更新履歴",
          summary: "ティアルーティング DAG エディターと、誤操作を防ぐ 1.5秒長押し確認パターンを導入しました。",
          items: [
            { tag: "UI", tagCls: "ui", title: "ティアルーティング DAG & バンドル表", desc: "ロール・グループ・ハーネス間の配線をドラッグ編集し、動的解決パスをリアルタイム表示します。" },
            { tag: "Safety", tagCls: "safety", title: "1.5秒 Hold-to-Confirm 保護", desc: "プロセス強制終了やアーカイブ操作に誤クリック防止のホールドゲージを導入しました。" }
          ],
          footerMore: "すべての変更履歴 ↗",
          footerMark: "最新へ戻る"
        }
      }
    }
  };

  var state = {
    viewport: "wide",
    tocTab: "basic",
    chapterByTab: {
      basic: "basic-tiers",
      advanced: "tiers-routing"
    },
    basicHarness: "claude",
    basicTiers: makeInitialBasicState(),
    rnLang: "ko",
    rnVer: "v0.55.0",
    rnUnread: true,
    rnPopoverOpen: false,
    trSelected: "implementer",
    trScope: "global",
    trDirtyCount: 0
  };

  var simWindow = document.getElementById("simWindow");
  var mkHint = document.getElementById("mkHint");
  var rnBadgeBtn = document.getElementById("rnBadgeBtn");
  var rnPopover = document.getElementById("rnPopover");
  var rnWideCard = document.getElementById("rnWideCard");
  var rnUnreadDot = document.getElementById("rnUnreadDot");

  // ---- Viewport Switching ----
  function setViewport(vp) {
    state.viewport = vp;
    simWindow.setAttribute("data-sim-vp", vp);
    simWindow.classList.remove("rail-open");
    document.querySelectorAll(".mk-vp-btn").forEach(function (btn) {
      btn.setAttribute("aria-pressed", btn.dataset.vp === vp ? "true" : "false");
    });
    mkHint.textContent = VP_HINTS[vp] || "";
    if (vp === "wide") {
      setPopoverOpen(false);
    }
    requestAnimationFrame(function () {
      requestAnimationFrame(drawTierWires);
    });
  }

  document.querySelectorAll(".mk-vp-btn").forEach(function (btn) {
    btn.addEventListener("click", function () {
      setViewport(btn.dataset.vp);
    });
  });

  var narrowRailToggle = document.getElementById("narrowRailToggle");
  if (narrowRailToggle) {
    narrowRailToggle.addEventListener("click", function () {
      simWindow.classList.toggle("rail-open");
    });
  }

  // ---- Tutorial Hub Tab & Chapter Switching ----
  var wobCrumb = document.getElementById("wobCrumb");
  var wobPrevBtn = document.getElementById("wobPrevBtn");
  var wobNextBtn = document.getElementById("wobNextBtn");
  var wobDeepLink = document.getElementById("wobDeepLink");
  var wobBody = document.getElementById("wobBody");
  var wobTocGroupLabel = document.getElementById("wobTocGroupLabel");

  function findChapterTab(chapterId) {
    if (CHAPTER_GROUPS.basic.chapters.some(function (c) { return c.id === chapterId; })) return "basic";
    if (CHAPTER_GROUPS.advanced.chapters.some(function (c) { return c.id === chapterId; })) return "advanced";
    return "basic";
  }

  function setTocTab(tabId, explicitChapter) {
    if (!CHAPTER_GROUPS[tabId]) return;
    state.tocTab = tabId;
    document.querySelectorAll("[data-toc-tab]").forEach(function (tabBtn) {
      tabBtn.setAttribute("aria-selected", tabBtn.dataset.tocTab === tabId ? "true" : "false");
    });
    document.querySelectorAll("[data-toc-group]").forEach(function (listEl) {
      listEl.hidden = listEl.dataset.tocGroup !== tabId;
    });
    wobTocGroupLabel.textContent = CHAPTER_GROUPS[tabId].label;

    var targetChapter = explicitChapter || state.chapterByTab[tabId] || CHAPTER_GROUPS[tabId].chapters[0].id;
    setChapter(targetChapter);
  }

  function setChapter(id) {
    var tabId = findChapterTab(id);
    if (tabId !== state.tocTab) {
      state.tocTab = tabId;
      document.querySelectorAll("[data-toc-tab]").forEach(function (tabBtn) {
        tabBtn.setAttribute("aria-selected", tabBtn.dataset.tocTab === tabId ? "true" : "false");
      });
      document.querySelectorAll("[data-toc-group]").forEach(function (listEl) {
        listEl.hidden = listEl.dataset.tocGroup !== tabId;
      });
      wobTocGroupLabel.textContent = CHAPTER_GROUPS[tabId].label;
    }

    var list = CHAPTER_GROUPS[tabId].chapters;
    var idx = list.findIndex(function (c) { return c.id === id; });
    if (idx < 0) return;

    state.chapterByTab[tabId] = id;

    document.querySelectorAll(".wob-toc-item").forEach(function (btn) {
      if (btn.dataset.chapter === id) btn.setAttribute("aria-current", "page");
      else btn.removeAttribute("aria-current");
    });
    document.querySelectorAll(".wob-step").forEach(function (panel) {
      panel.hidden = panel.dataset.panel !== id;
    });

    var ch = list[idx];
    wobCrumb.textContent = CHAPTER_GROUPS[tabId].tabTitle + " · " + list.length + "단계 중 " + (idx + 1) + "단계 · " + ch.label;
    wobPrevBtn.disabled = idx === 0;
    wobNextBtn.disabled = idx === list.length - 1;
    wobNextBtn.textContent = idx === list.length - 1 ? (tabId === "basic" ? "심화 탭 둘러보기" : "완료됨") : "다음 →";
    if (idx === list.length - 1 && tabId === "basic") {
      wobNextBtn.disabled = false;
    }
    wobDeepLink.textContent = ch.deepLink + " 에서 상세 보기";
    wobBody.scrollTop = 0;

    if (id === "tiers-routing") {
      requestAnimationFrame(function () {
        requestAnimationFrame(drawTierWires);
      });
    }
  }

  document.querySelectorAll("[data-toc-tab]").forEach(function (tabBtn) {
    tabBtn.addEventListener("click", function () {
      setTocTab(tabBtn.dataset.tocTab);
    });
  });

  document.querySelectorAll(".wob-toc-item").forEach(function (btn) {
    btn.addEventListener("click", function () {
      setChapter(btn.dataset.chapter);
    });
  });

  wobPrevBtn.addEventListener("click", function () {
    var list = CHAPTER_GROUPS[state.tocTab].chapters;
    var cur = state.chapterByTab[state.tocTab];
    var idx = list.findIndex(function (c) { return c.id === cur; });
    if (idx > 0) setChapter(list[idx - 1].id);
  });

  wobNextBtn.addEventListener("click", function () {
    var list = CHAPTER_GROUPS[state.tocTab].chapters;
    var cur = state.chapterByTab[state.tocTab];
    var idx = list.findIndex(function (c) { return c.id === cur; });
    if (idx < list.length - 1) {
      setChapter(list[idx + 1].id);
    } else if (state.tocTab === "basic") {
      setTocTab("advanced", "tiers-routing");
    }
  });

  var jumpToAdvRouting = document.getElementById("jumpToAdvRouting");
  if (jumpToAdvRouting) {
    jumpToAdvRouting.addEventListener("click", function () {
      setTocTab("advanced", "tiers-routing");
    });
  }

  // ---- Basic Agent Tiers (agents.tier) Interactive Matrix ----
  var htRows = document.getElementById("htRows");
  var htStatus = document.getElementById("htStatus");
  var htSaveBtn = document.getElementById("htSaveBtn");
  var htResetAllBtn = document.getElementById("htResetAllBtn");

  function isSameVal(a, b) {
    return a.model === b.model && a.effort === b.effort;
  }

  function renderBasicTiers() {
    var h = state.basicHarness;
    var cat = BASIC_HARNESS_CATALOG[h];
    var store = state.basicTiers[h];

    document.querySelectorAll("[data-ht-harness]").forEach(function (tab) {
      tab.setAttribute("data-active", tab.dataset.htHarness === h ? "true" : "false");
    });

    var frag = document.createDocumentFragment();
    var dirtyCount = 0;
    var customCount = 0;

    BASIC_TIER_META.forEach(function (meta) {
      var defVal = cat.defaults[meta.tier];
      var savedVal = store.saved[meta.tier];
      var draftVal = store.draft[meta.tier];
      var isDirty = !isSameVal(draftVal, savedVal);
      var isDefault = isSameVal(draftVal, defVal);
      if (isDirty) dirtyCount++;
      if (!isDefault) customCount++;

      var row = document.createElement("div");
      row.className = "wob-ht-row";
      if (isDirty) row.setAttribute("data-dirty", "true");

      // Info column
      var info = document.createElement("div");
      info.className = "wob-ht-info";
      var top = document.createElement("div");
      top.className = "wob-ht-top";
      var badge = document.createElement("span");
      badge.className = "wob-ht-badge";
      badge.dataset.tier = meta.tier;
      badge.textContent = meta.tier;
      var tag = document.createElement("span");
      tag.className = "wob-ht-tag";
      tag.textContent = meta.tag;
      top.append(badge, tag);

      var desc = document.createElement("p");
      desc.className = "wob-ht-desc";
      desc.textContent = meta.desc;

      var defLine = document.createElement("p");
      defLine.className = "wob-ht-def";
      defLine.textContent = "기본값: " + defVal.model + " · " + defVal.effort;

      info.append(top, desc, defLine);

      // Model select column
      var modelCtrl = document.createElement("div");
      modelCtrl.className = "wob-ht-ctrl";
      var modelLbl = document.createElement("span");
      modelLbl.className = "wob-ht-lbl";
      modelLbl.textContent = "모델";
      var modelSel = document.createElement("select");
      modelSel.className = "wob-ht-select";
      modelSel.setAttribute("aria-label", meta.tier + " 모델");
      cat.models.forEach(function (m) {
        var opt = document.createElement("option");
        opt.value = m;
        opt.textContent = m;
        if (m === draftVal.model) opt.selected = true;
        modelSel.appendChild(opt);
      });
      modelSel.addEventListener("change", function () {
        store.draft[meta.tier].model = modelSel.value;
        renderBasicTiers();
      });
      modelCtrl.append(modelLbl, modelSel);

      // Effort select column
      var effCtrl = document.createElement("div");
      effCtrl.className = "wob-ht-ctrl";
      var effLbl = document.createElement("span");
      effLbl.className = "wob-ht-lbl";
      effLbl.textContent = "추론 수준";
      var effSel = document.createElement("select");
      effSel.className = "wob-ht-select";
      effSel.setAttribute("aria-label", meta.tier + " 추론 수준");
      cat.efforts.forEach(function (ef) {
        var opt = document.createElement("option");
        opt.value = ef;
        opt.textContent = ef === "off" ? "끄기 (off)" : ef;
        if (ef === draftVal.effort) opt.selected = true;
        effSel.appendChild(opt);
      });
      effSel.addEventListener("change", function () {
        store.draft[meta.tier].effort = effSel.value;
        renderBasicTiers();
      });
      effCtrl.append(effLbl, effSel);

      // Actions column
      var acts = document.createElement("div");
      acts.className = "wob-ht-acts";
      var statePill = document.createElement("span");
      statePill.className = "wob-ht-state";
      if (isDirty) {
        statePill.dataset.tone = "dirty";
        statePill.textContent = "저장 전";
      } else if (!isDefault) {
        statePill.dataset.tone = "custom";
        statePill.textContent = "사용자 지정";
      } else {
        statePill.textContent = "기본값";
      }

      var resetBtn = document.createElement("button");
      resetBtn.type = "button";
      resetBtn.className = "wob-btn wob-ghost wob-ht-reset";
      resetBtn.title = "기본값으로 되돌리기";
      resetBtn.setAttribute("aria-label", meta.tier + " 기본값으로 되돌리기");
      resetBtn.textContent = "↺";
      resetBtn.disabled = isDefault;
      resetBtn.addEventListener("click", function () {
        store.draft[meta.tier] = { model: defVal.model, effort: defVal.effort };
        renderBasicTiers();
      });

      acts.append(statePill, resetBtn);
      row.append(info, modelCtrl, effCtrl, acts);
      frag.appendChild(row);
    });

    htRows.replaceChildren(frag);

    htSaveBtn.disabled = dirtyCount === 0;
    htResetAllBtn.disabled = customCount === 0 && dirtyCount === 0;
    if (dirtyCount > 0) {
      htStatus.dataset.kind = "dirty";
      htStatus.textContent = dirtyCount + "건 저장 전 · 변경 저장을 눌러 전역에 반영하세요";
    } else if (customCount > 0) {
      htStatus.dataset.kind = "ok";
      htStatus.textContent = customCount + "건 사용자 지정 저장됨 · 전역 적용 중";
    } else {
      delete htStatus.dataset.kind;
      htStatus.textContent = "기본값 사용 중 · 전역 즉시 적용";
    }
  }

  document.querySelectorAll("[data-ht-harness]").forEach(function (tab) {
    tab.addEventListener("click", function () {
      state.basicHarness = tab.dataset.htHarness;
      renderBasicTiers();
    });
  });

  htSaveBtn.addEventListener("click", function () {
    var h = state.basicHarness;
    var store = state.basicTiers[h];
    BASIC_TIER_META.forEach(function (meta) {
      store.saved[meta.tier] = {
        model: store.draft[meta.tier].model,
        effort: store.draft[meta.tier].effort
      };
    });
    renderBasicTiers();
    htStatus.dataset.kind = "ok";
    htStatus.textContent = "방금 저장됨 · " + h + " 전역 기본 티어 반영 완료";
  });

  htResetAllBtn.addEventListener("click", function () {
    var h = state.basicHarness;
    var defs = BASIC_HARNESS_CATALOG[h].defaults;
    var store = state.basicTiers[h];
    BASIC_TIER_META.forEach(function (meta) {
      store.draft[meta.tier] = { model: defs[meta.tier].model, effort: defs[meta.tier].effort };
      store.saved[meta.tier] = { model: defs[meta.tier].model, effort: defs[meta.tier].effort };
    });
    renderBasicTiers();
    htStatus.dataset.kind = "ok";
    htStatus.textContent = "기본값으로 복원되었습니다";
  });

  // ---- Advanced Tab Chapter 1: Tier Routing Interactive Graph & Wires ----
  var trFrame = document.getElementById("trFrame");
  var trWires = document.getElementById("trWires");
  var trTraceLines = document.getElementById("trTraceLines");
  var trDirtyPulse = document.getElementById("trDirtyPulse");
  var trDirtyText = document.getElementById("trDirtyText");
  var trUndoBtn = document.getElementById("trUndoBtn");
  var trSaveBtn = document.getElementById("trSaveBtn");
  var trStatusPill = document.getElementById("trStatusPill");
  var trScopeBadge = document.getElementById("trScopeBadge");
  var trPrecGlobal = document.getElementById("trPrecGlobal");
  var trPrecProj = document.getElementById("trPrecProj");

  function relatedIds(selectedNode) {
    var set = {};
    if (!selectedNode) return set;
    set["n:" + selectedNode] = true;
    set["b:" + selectedNode] = true;
    var el = trFrame.querySelector('[data-node="' + selectedNode + '"]');
    if (el) {
      var t1 = el.dataset.target;
      if (t1) {
        set[t1] = true;
        var mid = trFrame.querySelector('[data-id="' + t1 + '"]');
        if (mid && mid.dataset.target) set[mid.dataset.target] = true;
        if (mid && mid.dataset.excTarget) set[mid.dataset.excTarget] = true;
      }
      if (el.dataset.excTarget) set[el.dataset.excTarget] = true;
    }
    return set;
  }

  function drawTierWires() {
    if (!trFrame || !trWires) return;
    if (state.tocTab !== "advanced" || state.chapterByTab.advanced !== "tiers-routing") return;
    var rect = trFrame.getBoundingClientRect();
    if (rect.width === 0 || rect.height === 0) return;

    trWires.setAttribute("width", String(Math.ceil(rect.width)));
    trWires.setAttribute("height", String(Math.ceil(rect.height)));
    trWires.setAttribute("viewBox", "0 0 " + rect.width + " " + rect.height);
    while (trWires.firstChild) trWires.removeChild(trWires.firstChild);

    var litMap = relatedIds(state.trSelected);
    var nodes = trFrame.querySelectorAll("[data-target]");

    function addPath(srcEl, targetId, kind, isExc) {
      var dstEl = trFrame.querySelector('[data-id="' + targetId + '"]');
      if (!srcEl || !dstEl) return;
      var port = srcEl.querySelector(".port") || srcEl;
      var inport = dstEl.querySelector(".inport") || dstEl;
      var pr = port.getBoundingClientRect();
      var dr = inport.getBoundingClientRect();
      var x1 = pr.left + pr.width / 2 - rect.left;
      var y1 = pr.top + pr.height / 2 - rect.top;
      var x2 = dr.left + dr.width / 2 - rect.left;
      var y2 = dr.top + dr.height / 2 - rect.top;
      var dx = Math.max(24, (x2 - x1) * 0.5);
      var path = document.createElementNS("http://www.w3.org/2000/svg", "path");
      var d = "M " + x1.toFixed(1) + " " + y1.toFixed(1) +
        " C " + (x1 + dx).toFixed(1) + " " + y1.toFixed(1) + ", " +
        (x2 - dx).toFixed(1) + " " + y2.toFixed(1) + ", " +
        x2.toFixed(1) + " " + y2.toFixed(1);
      path.setAttribute("d", d);
      var isLit = litMap[srcEl.dataset.id] && litMap[targetId];
      path.setAttribute("class", "wire " + (isExc ? "exc" : (kind || "user")) + (isLit ? " lit" : ""));
      trWires.appendChild(path);
    }

    nodes.forEach(function (srcEl) {
      addPath(srcEl, srcEl.dataset.target, srcEl.dataset.wireKind, false);
      if (srcEl.dataset.excTarget) {
        addPath(srcEl, srcEl.dataset.excTarget, "exc", true);
      }
    });

    trFrame.querySelectorAll(".node, .term").forEach(function (item) {
      var id = item.dataset.id;
      var isSel = item.dataset.node === state.trSelected;
      item.classList.toggle("sel", isSel);
      item.classList.toggle("lit", !isSel && !!litMap[id]);
    });
  }

  function renderTrace(nodeName) {
    var segs = TRACES[nodeName] || TRACES.implementer;
    var route = document.createElement("span");
    route.className = "route";
    var hasHop = false;
    segs.forEach(function (seg) {
      if (seg.binding) {
        var b = document.createElement("span");
        b.className = "binding";
        b.textContent = seg.binding;
        route.appendChild(b);
        return;
      }
      if (hasHop) {
        var arr = document.createElement("span");
        arr.className = "arrow";
        arr.textContent = "→";
        route.appendChild(arr);
      }
      var code = document.createElement("code");
      code.className = "hop" + (seg.cls ? " " + seg.cls : "");
      code.textContent = seg.text;
      route.appendChild(code);
      hasHop = true;
    });
    var line = document.createElement("div");
    line.className = "tline";
    line.appendChild(route);
    trTraceLines.replaceChildren(line);
  }

  trFrame.addEventListener("click", function (e) {
    var node = e.target.closest("[data-node]");
    if (!node) return;
    state.trSelected = node.dataset.node;
    renderTrace(state.trSelected);
    drawTierWires();
  });

  document.querySelectorAll(".tr-card .scope-box button").forEach(function (btn) {
    btn.addEventListener("click", function () {
      var scope = btn.dataset.scope;
      state.trScope = scope;
      document.querySelectorAll(".tr-card .scope-box button").forEach(function (b) {
        b.setAttribute("aria-pressed", b.dataset.scope === scope ? "true" : "false");
      });
      if (scope === "global") {
        trScopeBadge.className = "scope-badge glob";
        trScopeBadge.querySelector("span").textContent = "모든 워크트리에 적용";
        trPrecGlobal.classList.add("on");
        trPrecProj.classList.remove("on");
        trPrecProj.textContent = "프로젝트(상속)";
        trStatusPill.textContent = "전역 설정 · 저장됨";
      } else {
        trScopeBadge.className = "scope-badge over";
        trScopeBadge.querySelector("span").textContent = "devenv 프로젝트 오버라이드 미리보기";
        trPrecProj.classList.add("on");
        trPrecProj.textContent = "프로젝트(활성)";
        trStatusPill.textContent = "프로젝트 범위 · 미리보기";
      }
    });
  });

  var trCallerSel = document.getElementById("trCallerSel");
  var trCallerTermName = document.getElementById("trCallerTermName");
  trCallerSel.addEventListener("change", function () {
    trCallerTermName.textContent = "호출자 · " + trCallerSel.value + ".*";
  });

  function updateDirtyUI() {
    var hasDirty = state.trDirtyCount > 0;
    trDirtyPulse.hidden = !hasDirty;
    trUndoBtn.disabled = !hasDirty;
    trSaveBtn.disabled = !hasDirty;
    if (hasDirty) {
      trDirtyText.innerHTML = "<b>저장하지 않은 변경 " + state.trDirtyCount + "건</b> · 기본 크기 포인터 수정됨";
      trStatusPill.textContent = "미저장 변경 " + state.trDirtyCount + "건";
    } else {
      trDirtyText.textContent = "모든 변경이 전역 설정에 저장되었습니다. 노드나 기본 크기를 변경해 경로를 시험해 보세요.";
      trStatusPill.textContent = state.trScope === "global" ? "전역 설정 · 저장됨" : "프로젝트 범위 · 저장됨";
    }
  }

  document.querySelectorAll("[data-bare-select]").forEach(function (sel) {
    sel.addEventListener("change", function () {
      state.trDirtyCount += 1;
      var row = sel.closest(".brow");
      var res = row && row.querySelector(".bres");
      if (res) res.textContent = sel.value.split(".")[0] + " · updated";
      updateDirtyUI();
    });
  });

  trUndoBtn.addEventListener("click", function () {
    state.trDirtyCount = 0;
    updateDirtyUI();
  });
  trSaveBtn.addEventListener("click", function () {
    state.trDirtyCount = 0;
    updateDirtyUI();
    trStatusPill.textContent = "방금 저장됨 · 리비전 #14";
  });

  if (typeof ResizeObserver === "function") {
    var ro = new ResizeObserver(function () {
      requestAnimationFrame(drawTierWires);
    });
    ro.observe(trFrame);
  }
  window.addEventListener("resize", function () {
    requestAnimationFrame(drawTierWires);
  });

  // ---- Live Settings Feedback (Basic Workflow, Companion & Advanced Chapters) ----
  function flashSaved(key) {
    var pill = document.querySelector('[data-saved-for="' + key + '"]');
    if (!pill) return;
    pill.textContent = "방금 저장됨 · 전역";
    pill.classList.add("flash");
    setTimeout(function () { pill.classList.remove("flash"); }, 350);
  }

  var cfgWbEnabled = document.getElementById("cfgWbEnabled");
  cfgWbEnabled.addEventListener("click", function () {
    var next = cfgWbEnabled.getAttribute("aria-checked") !== "true";
    cfgWbEnabled.setAttribute("aria-checked", next ? "true" : "false");
    flashSaved("wbEnabled");
  });

  function bindRadioGroup(attr, savedKey) {
    var buttons = document.querySelectorAll("[" + attr + "]");
    buttons.forEach(function (btn) {
      btn.addEventListener("click", function () {
        buttons.forEach(function (b) {
          b.setAttribute("aria-checked", b === btn ? "true" : "false");
        });
        if (savedKey) flashSaved(savedKey);
      });
    });
  }

  bindRadioGroup("data-emoji", "wbEmoji");
  bindRadioGroup("data-lmode", "leadMode");
  bindRadioGroup("data-smode", "sumMode");
  bindRadioGroup("data-wfprof", "wfProfile");
  bindRadioGroup("data-revpol", "revPolicy");
  bindRadioGroup("data-comp", null);

  document.getElementById("cfgWfLang").addEventListener("change", function () {
    flashSaved("wfLang");
  });

  var cfgParkTimeout = document.getElementById("cfgParkTimeout");
  if (cfgParkTimeout) {
    cfgParkTimeout.addEventListener("change", function () {
      flashSaved("parkTimeout");
    });
  }

  var cfgSubPref = document.getElementById("cfgSubPref");
  if (cfgSubPref) {
    cfgSubPref.addEventListener("change", function () {
      flashSaved("subPref");
    });
  }

  var cfgLeadAdv = document.getElementById("cfgLeadAdv");
  var cfgLeadAdvVal = document.getElementById("cfgLeadAdvVal");
  cfgLeadAdv.addEventListener("input", function () {
    cfgLeadAdvVal.textContent = cfgLeadAdv.value + "%";
    flashSaved("leadAdv");
  });

  var cfgLeadHard = document.getElementById("cfgLeadHard");
  var cfgLeadHardVal = document.getElementById("cfgLeadHardVal");
  cfgLeadHard.addEventListener("input", function () {
    cfgLeadHardVal.textContent = cfgLeadHard.value + "%";
    flashSaved("leadAdv");
  });

  // ---- Multilingual Release Notes Renderer (Shared by Wide Card & Popover) ----
  function buildReleaseNotesDOM(isPopover) {
    var verData = RELEASE_NOTES[state.rnVer] || RELEASE_NOTES["v0.55.0"];
    var txt = verData.i18n[state.rnLang] || verData.i18n.ko;

    var frag = document.createDocumentFragment();

    var head = document.createElement("div");
    head.className = "rn-head";

    var topRow = document.createElement("div");
    topRow.className = "rn-head-top";
    var kRow = document.createElement("div");
    kRow.className = "rn-kicker-row";
    var kicker = document.createElement("span");
    kicker.className = "rn-kicker";
    kicker.textContent = txt.kicker;
    kRow.appendChild(kicker);
    topRow.appendChild(kRow);

    if (isPopover) {
      var closeBtn = document.createElement("button");
      closeBtn.type = "button";
      closeBtn.className = "rn-close-btn";
      closeBtn.setAttribute("aria-label", "닫기");
      closeBtn.textContent = "×";
      closeBtn.addEventListener("click", function () { setPopoverOpen(false); });
      topRow.appendChild(closeBtn);
    }

    var titleRow = document.createElement("div");
    titleRow.className = "rn-title-row";
    var h2 = document.createElement("h2");
    h2.className = "rn-title";
    h2.textContent = txt.title;

    var verSel = document.createElement("select");
    verSel.className = "rn-ver-sel";
    verSel.setAttribute("aria-label", "릴리즈 버전 선택");
    [
      { val: "v0.55.0", label: "v0.55.0 · 최신" },
      { val: "v0.54.1", label: "v0.54.1" }
    ].forEach(function (opt) {
      var o = document.createElement("option");
      o.value = opt.val;
      o.textContent = opt.label;
      if (opt.val === state.rnVer) o.selected = true;
      verSel.appendChild(o);
    });
    verSel.addEventListener("change", function () {
      state.rnVer = verSel.value;
      renderAllReleaseNotes();
    });
    titleRow.append(h2, verSel);

    var langBar = document.createElement("div");
    langBar.className = "rn-lang-bar";
    var pills = document.createElement("div");
    pills.className = "rn-lang-pills";
    pills.setAttribute("role", "group");
    pills.setAttribute("aria-label", "릴리즈 노트 언어 미리보기");
    [
      { code: "ko", label: "한국어" },
      { code: "en", label: "English" },
      { code: "ja", label: "日本語" }
    ].forEach(function (lang) {
      var b = document.createElement("button");
      b.type = "button";
      b.className = "rn-lang-btn";
      b.textContent = lang.label;
      b.setAttribute("aria-pressed", state.rnLang === lang.code ? "true" : "false");
      b.addEventListener("click", function () {
        state.rnLang = lang.code;
        renderAllReleaseNotes();
      });
      pills.appendChild(b);
    });
    var dateSpan = document.createElement("span");
    dateSpan.className = "rn-date";
    dateSpan.textContent = verData.date;
    langBar.append(pills, dateSpan);

    head.append(topRow, titleRow, langBar);
    frag.appendChild(head);

    var body = document.createElement("div");
    body.className = "rn-body";
    var sum = document.createElement("p");
    sum.className = "rn-summary";
    sum.textContent = txt.summary;
    body.appendChild(sum);

    txt.items.forEach(function (it) {
      var card = document.createElement("div");
      card.className = "rn-item";
      var iHead = document.createElement("div");
      iHead.className = "rn-item-head";
      var tag = document.createElement("span");
      tag.className = "rn-tag " + it.tagCls;
      tag.textContent = it.tag;
      var iTitle = document.createElement("strong");
      iTitle.className = "rn-item-title";
      iTitle.textContent = it.title;
      iHead.append(tag, iTitle);

      var desc = document.createElement("p");
      desc.className = "rn-item-desc";
      desc.textContent = it.desc;
      card.append(iHead, desc);
      body.appendChild(card);
    });
    frag.appendChild(body);

    var foot = document.createElement("div");
    foot.className = "rn-foot";
    var moreBtn = document.createElement("button");
    moreBtn.type = "button";
    moreBtn.className = "rn-foot-btn";
    moreBtn.textContent = txt.footerMore;
    var markBtn = document.createElement("button");
    markBtn.type = "button";
    markBtn.className = "rn-foot-btn rn-foot-muted";
    markBtn.textContent = txt.footerMark;
    markBtn.addEventListener("click", function () {
      if (state.rnVer !== "v0.55.0") {
        state.rnVer = "v0.55.0";
        renderAllReleaseNotes();
      } else {
        state.rnUnread = false;
        rnUnreadDot.classList.add("is-read");
        if (isPopover) setPopoverOpen(false);
      }
    });
    foot.append(moreBtn, markBtn);
    frag.appendChild(foot);

    return frag;
  }

  function renderAllReleaseNotes() {
    rnWideCard.replaceChildren(buildReleaseNotesDOM(false));
    rnPopover.replaceChildren(buildReleaseNotesDOM(true));
  }

  function setPopoverOpen(open) {
    state.rnPopoverOpen = open;
    rnPopover.hidden = !open;
    rnBadgeBtn.setAttribute("aria-expanded", open ? "true" : "false");
    if (open) {
      state.rnUnread = false;
      rnUnreadDot.classList.add("is-read");
    }
  }

  rnBadgeBtn.addEventListener("click", function (e) {
    e.stopPropagation();
    setPopoverOpen(!state.rnPopoverOpen);
  });

  document.addEventListener("click", function (e) {
    if (!state.rnPopoverOpen) return;
    if (!rnPopover.contains(e.target) && !rnBadgeBtn.contains(e.target)) {
      setPopoverOpen(false);
    }
  });

  document.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && state.rnPopoverOpen) {
      setPopoverOpen(false);
    }
  });

  // Initial render
  renderBasicTiers();
  renderAllReleaseNotes();
  setTocTab("basic", "basic-tiers");
  setViewport("wide");
})();
