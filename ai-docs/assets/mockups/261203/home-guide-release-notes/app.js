(function () {
  "use strict";

  var CHAPTERS = [
    { id: "harness-tiers", group: "기본", label: "하네스 & 에이전트 티어", deepLink: "/settings?section=account" },
    { id: "workflow", group: "기본", label: "워크플로우 & 화이트보드", deepLink: "/settings?section=workflow" },
    { id: "companion", group: "기본", label: "컴패니언 & 둘러보기", deepLink: "/settings?section=companion" },
    { id: "tier-routing", group: "심화", label: "플레이북 티어 라우팅", deepLink: "/settings?section=tier_routing" },
    { id: "compaction", group: "심화", label: "컴팩션 & 컨텍스트 관리", deepLink: "/settings?section=compaction" },
    { id: "worktree", group: "심화", label: "워크트리 관리", deepLink: "/settings?section=profiles" },
    { id: "review-gates", group: "심화", label: "리뷰 & 품질 게이트", deepLink: "/settings?section=review" }
  ];

  var VP_HINTS = {
    wide: "Wide 1440px: 1280px 셸 안에서 튜토리얼 허브 + 릴리즈 노트(접기 가능)가 뷰포트 높이를 채웁니다.",
    standard: "Standard 1280px: 1280px 최대 너비로 튜토리얼 허브와 릴리즈 노트가 나란히 배치됩니다.",
    narrow: "Narrow 960px (<1160px): 릴리즈 노트가 상단 'v0.55 새 소식' 배지+팝업으로 접힙니다."
  };

  // Authentic Step 1 + Option A (agents.tier) data
  var HARNESS_LABELS = {
    claude: "Claude Code",
    codex: "Codex",
    agy: "Antigravity"
  };

  var BASIC_TIER_META = [
    { tier: "small", tag: "빠름", desc: "빠른 확인, 소규모 수정, 탐색" },
    { tier: "medium", tag: "균형", desc: "일반 작업 및 서브에이전트 실행" },
    { tier: "large", tag: "고급", desc: "다중 파일 수정 및 코드 리뷰" },
    { tier: "xlarge", tag: "최상위", desc: "심층 아키텍처 및 리드 작업" }
  ];

  var BASIC_HARNESS_CATALOG = {
    claude: {
      models: ["claude-haiku-4-5", "claude-sonnet-4-6", "claude-opus-4-6"],
      efforts: ["off", "low", "medium", "high"],
      defaults: {
        small: { model: "claude-haiku-4-5", effort: "low" },
        medium: { model: "claude-sonnet-4-6", effort: "medium" },
        large: { model: "claude-opus-4-6", effort: "high" },
        xlarge: { model: "claude-opus-4-6", effort: "high" }
      }
    },
    codex: {
      models: ["gpt-5.6-luna", "gpt-5.8-nova", "gpt-6.1-sol"],
      efforts: ["low", "medium", "high", "xhigh"],
      defaults: {
        small: { model: "gpt-5.6-luna", effort: "low" },
        medium: { model: "gpt-5.6-luna", effort: "medium" },
        large: { model: "gpt-6.1-sol", effort: "high" },
        xlarge: { model: "gpt-6.1-sol", effort: "xhigh" }
      }
    },
    agy: {
      models: ["gemini-4-hydrogen", "gemini-4-neon", "gemini-4-argon"],
      efforts: ["low", "medium", "high"],
      defaults: {
        small: { model: "gemini-4-hydrogen", effort: "low" },
        medium: { model: "gemini-4-hydrogen", effort: "medium" },
        large: { model: "gemini-4-neon", effort: "high" },
        xlarge: { model: "gemini-4-neon", effort: "high" }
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

  function shortModelLabel(id) {
    if (id.indexOf("claude-") === 0) return id.split("-")[1] || id;
    return id;
  }

  var ARCH_SCENARIOS = {
    explore: {
      html: "<code>explore:small</code> → [그룹 규칙] <code>explore → agy</code> → [1장 기본 티어] <strong>Antigravity · small (gemini-4-hydrogen)</strong>"
    },
    impl: {
      html: "<code>implementer:medium</code> → [그룹 규칙] <code>implement → @lead</code> → [1장 기본 티어] <strong>현재 리드 하네스 · medium</strong>"
    },
    review: {
      html: "<code>code-review:large</code> → [역할 예외] <code>code-review → codex</code> → [1장 기본 티어] <strong>Codex · large (gpt-6.1-sol)</strong>"
    }
  };

  var TRACES = {
    explore: [
      { cls: "start", text: "explore:S" },
      { cls: "", text: "fast-readers" },
      { cls: "end", text: "agy.small" },
      { binding: "agy · gemini-4-hydrogen · low" }
    ],
    implementer: [
      { cls: "start", text: "implementer:L" },
      { cls: "", text: "heavy-coders" },
      { cls: "end", text: "codex.large" },
      { binding: "codex · gpt-6.1-sol · high" }
    ],
    "code-reviewer": [
      { cls: "start", text: "code-reviewer:L" },
      { cls: "end", text: "bundle:deep-review" },
      { binding: "claude (opus) + codex (gpt-6.1-sol) · parallel" }
    ],
    "compaction-summary": [
      { cls: "start", text: "compaction-summary:S" },
      { cls: "end", text: "agy.small" },
      { binding: "agy · gemini-4-hydrogen · low" }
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
          kicker: "릴리즈 노트 · 11개 언어",
          title: "새 소식",
          summary: "Electron 데스크톱 셸 전환과 Go Core 파이프 홀더, 홈 튜토리얼 허브가 도입되었습니다.",
          items: [
            { tag: "Shell", tagCls: "shell", title: "Electron 데스크톱 셸 전환", desc: "네이티브 창 프레임, 트레이 상주 및 다중 워크트리 전환을 지원합니다." },
            { tag: "Core", tagCls: "core", title: "Go Core 파이프 홀더 통합", desc: "백그라운드 명령과 워커 스트림 수명주기를 단일 홀더로 안정화했습니다." },
            { tag: "UI", tagCls: "ui", title: "ws:view 3단 카드 & 홈 허브", desc: "통합 하네스·기본 티어 설정과 심화 라우팅 가이드를 제공합니다." }
          ],
          footerMore: "전체 변경 이력 ↗",
          footerMark: "읽음 표시"
        },
        en: {
          kicker: "RELEASE NOTES · 11 LANGS",
          title: "What's New",
          summary: "Completes the Electron desktop shell cutover, Go Core pipe holders, and the Home Tutorial Hub.",
          items: [
            { tag: "Shell", tagCls: "shell", title: "Electron Desktop Shell Cutover", desc: "Native window chrome, tray integration, and instant multi-worktree switching." },
            { tag: "Core", tagCls: "core", title: "Go Core Pipe Holders", desc: "Unified stdout/stderr stream ownership across background commands and workers." },
            { tag: "UI", tagCls: "ui", title: "ws:view 3-Tier Cards & Home Hub", desc: "Integrated Harness + Basic Tiers setup paired with Advanced Tier Routing." }
          ],
          footerMore: "Full changelog ↗",
          footerMark: "Mark as read"
        },
        ja: {
          kicker: "リリースノート · 11言語",
          title: "新着情報",
          summary: "Electron デスクトップ移行、Go Core パイプホルダー、ホームチュートリアルハブを導入しました。",
          items: [
            { tag: "Shell", tagCls: "shell", title: "Electron デスクトップシェル移行", desc: "ネイティブ枠、トレイ常駐、複数ワークツリー切り替えに対応しました。" },
            { tag: "Core", tagCls: "core", title: "Go Core パイプホルダー統合", desc: "長時間ワーカーとバックグラウンド実行のストリーム管理を安定化しました。" },
            { tag: "UI", tagCls: "ui", title: "ws:view 3段カード & ハブ", desc: "基本ティア設定と上級ティアルーティングを統合しました。" }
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
          summary: "티어 라우팅 그래프 편집기와 1.5초 홀드 투 컨펌 안전 게이지가 추가되었습니다.",
          items: [
            { tag: "UI", tagCls: "ui", title: "티어 라우팅 DAG & 번들 매트릭스", desc: "역할-그룹-하네스 연결을 편집하고 @caller/@lead 해석을 추적합니다." },
            { tag: "Safety", tagCls: "safety", title: "1.5초 Hold-to-Confirm 게이지", desc: "강제 종료나 워크트리 정리를 클릭 실수로부터 보호합니다." }
          ],
          footerMore: "전체 변경 이력 ↗",
          footerMark: "최신 버전 보기"
        },
        en: {
          kicker: "RELEASE NOTES · PREVIOUS",
          title: "Changelog",
          summary: "Added the interactive Tier Routing DAG editor and 1.5s hold-to-confirm protection.",
          items: [
            { tag: "UI", tagCls: "ui", title: "Tier Routing DAG & Bundle Matrix", desc: "Edit role-group-harness wiring with live @caller/@lead resolution tracing." },
            { tag: "Safety", tagCls: "safety", title: "1.5s Hold-to-Confirm Guard", desc: "Prevents accidental process stops or archive actions." }
          ],
          footerMore: "Full changelog ↗",
          footerMark: "Back to latest"
        },
        ja: {
          kicker: "リリースノート · 以前のバージョン",
          title: "更新履歴",
          summary: "ティアルーティング DAG エディターと 1.5秒長押し確認パターンを導入しました。",
          items: [
            { tag: "UI", tagCls: "ui", title: "ティアルーティング DAG & バンドル表", desc: "ロール・グループ・ハーネス間の配線を編集し解決パスを表示します。" },
            { tag: "Safety", tagCls: "safety", title: "1.5秒 Hold-to-Confirm 保護", desc: "誤クリックによるプロセス強制終了を防ぎます。" }
          ],
          footerMore: "すべての変更履歴 ↗",
          footerMark: "最新へ戻る"
        }
      }
    }
  };

  var state = {
    viewport: "wide",
    chapter: "harness-tiers",
    tierOpen: true,
    tierHarness: "claude",
    basicTiers: makeInitialBasicState(),
    archPinned: "explore",
    archActive: "explore",
    archCollapsed: false,
    rnLang: "ko",
    rnVer: "v0.55.0",
    rnUnread: true,
    rnCollapsed: false,
    rnPopoverOpen: false,
    trSelected: "implementer",
    trScope: "global",
    trDirtyCount: 0,
    cmpRole: "lead",
    cmpThresholds: {
      lead: { softK: 180, hardK: 250 },
      worker: { softK: 200, hardK: 500 }
    }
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
    document.querySelectorAll(".mk-vp-btn").forEach(function (btn) {
      btn.setAttribute("aria-pressed", btn.dataset.vp === vp ? "true" : "false");
    });
    mkHint.textContent = VP_HINTS[vp] || "";
    if (vp !== "narrow" && !state.rnCollapsed) {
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

  // ---- Continuous 7-Chapter Navigation ----
  var wobCrumb = document.getElementById("wobCrumb");
  var wobPrevBtn = document.getElementById("wobPrevBtn");
  var wobNextBtn = document.getElementById("wobNextBtn");
  var wobDeepLink = document.getElementById("wobDeepLink");
  var wobBody = document.getElementById("wobBody");

  function setChapter(id) {
    var idx = CHAPTERS.findIndex(function (c) { return c.id === id; });
    if (idx < 0) return;
    state.chapter = id;

    document.querySelectorAll(".wob-toc-item").forEach(function (btn) {
      if (btn.dataset.chapter === id) btn.setAttribute("aria-current", "page");
      else btn.removeAttribute("aria-current");
    });
    document.querySelectorAll(".wob-step").forEach(function (panel) {
      panel.hidden = panel.dataset.panel !== id;
    });

    var ch = CHAPTERS[idx];
    wobCrumb.textContent = ch.group + " · " + (idx + 1) + " / " + CHAPTERS.length + " · " + ch.label;
    wobPrevBtn.disabled = idx === 0;
    wobNextBtn.disabled = idx === CHAPTERS.length - 1;
    wobNextBtn.textContent = idx === CHAPTERS.length - 1 ? "완료됨" : "다음 →";
    wobDeepLink.setAttribute("data-href", ch.deepLink);
    wobDeepLink.setAttribute("title", ch.label + " — 설정에서 상세 보기");
    wobDeepLink.textContent = "설정에서 상세 보기";
    wobBody.scrollTop = 0;

    if (id === "tier-routing") {
      requestAnimationFrame(function () {
        requestAnimationFrame(drawTierWires);
      });
    }
  }

  document.querySelectorAll(".wob-toc-item").forEach(function (btn) {
    btn.addEventListener("click", function () {
      setChapter(btn.dataset.chapter);
    });
  });

  wobPrevBtn.addEventListener("click", function () {
    var idx = CHAPTERS.findIndex(function (c) { return c.id === state.chapter; });
    if (idx > 0) setChapter(CHAPTERS[idx - 1].id);
  });

  wobNextBtn.addEventListener("click", function () {
    var idx = CHAPTERS.findIndex(function (c) { return c.id === state.chapter; });
    if (idx < CHAPTERS.length - 1) setChapter(CHAPTERS[idx + 1].id);
  });

  var jumpToAdvRouting = document.getElementById("jumpToAdvRouting");
  if (jumpToAdvRouting) {
    jumpToAdvRouting.addEventListener("click", function () {
      setChapter("tier-routing");
    });
  }

  // ---- Chapter 1: Integrated Harness Cards + Collapsible Option A Drawer ----
  var wobTiersSlot = document.getElementById("wobTiersSlot");
  var htRows = document.getElementById("htRows");
  var htStatus = document.getElementById("htStatus");
  var htSaveBtn = document.getElementById("htSaveBtn");
  var htResetAllBtn = document.getElementById("htResetAllBtn");
  var htCollapseBtn = document.getElementById("htCollapseBtn");

  function isSameVal(a, b) {
    return a.model === b.model && a.effort === b.effort;
  }

  function syncHarnessCards() {
    Object.keys(BASIC_HARNESS_CATALOG).forEach(function (hId) {
      var card = document.querySelector('.wob-card[data-harness="' + hId + '"]');
      if (!card) return;
      var active = !!(state.tierOpen && state.tierHarness === hId);
      if (active) card.setAttribute("data-tier-open", "true");
      else card.removeAttribute("data-tier-open");

      var tb = card.querySelector("[data-onboarding-tier-toggle]");
      if (tb) {
        tb.textContent = active ? "모델 설정 닫기" : "모델 및 추론";
        tb.setAttribute("aria-expanded", active ? "true" : "false");
      }

      var dg = card.querySelector("[data-digest-for]");
      if (dg) {
        var store = state.basicTiers[hId];
        var seen = {};
        var list = [];
        BASIC_TIER_META.forEach(function (m) {
          var s = shortModelLabel(store.saved[m.tier].model);
          if (!seen[s]) { seen[s] = true; list.push(s); }
        });
        dg.textContent = list.join(" · ");
      }
    });
  }

  function renderBasicTiers() {
    wobTiersSlot.hidden = !state.tierOpen;
    syncHarnessCards();

    var h = state.tierHarness;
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
        opt.textContent = ef === "off" ? "끄기" : ef;
        if (ef === draftVal.effort) opt.selected = true;
        effSel.appendChild(opt);
      });
      effSel.addEventListener("change", function () {
        store.draft[meta.tier].effort = effSel.value;
        renderBasicTiers();
      });
      effCtrl.append(effLbl, effSel);

      var acts = document.createElement("div");
      acts.className = "wob-ht-acts";
      var statePill = document.createElement("span");
      statePill.className = "wob-ht-state";
      if (isDirty) {
        statePill.dataset.tone = "dirty";
        statePill.textContent = "수정됨";
      } else if (!isDefault) {
        statePill.dataset.tone = "custom";
        statePill.textContent = "사용자 지정";
      } else {
        statePill.textContent = "기본값";
      }

      var resetBtn = document.createElement("button");
      resetBtn.type = "button";
      resetBtn.className = "wob-btn wob-ghost wob-ht-reset";
      resetBtn.title = "기본값으로 재설정";
      resetBtn.setAttribute("aria-label", meta.tier + " 기본값으로 재설정");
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
      htStatus.textContent = dirtyCount + "건 저장 전";
    } else if (customCount > 0) {
      htStatus.dataset.kind = "ok";
      htStatus.textContent = customCount + "건 사용자 지정";
    } else {
      delete htStatus.dataset.kind;
      htStatus.textContent = "기본값 사용 중";
    }
  }

  document.querySelectorAll("[data-onboarding-tier-toggle]").forEach(function (btn) {
    btn.addEventListener("click", function () {
      var hId = btn.dataset.onboardingTierToggle;
      if (state.tierOpen && state.tierHarness === hId) {
        state.tierOpen = false;
      } else {
        state.tierOpen = true;
        state.tierHarness = hId;
      }
      renderBasicTiers();
    });
  });

  document.querySelectorAll("[data-ht-harness]").forEach(function (tab) {
    tab.addEventListener("click", function () {
      state.tierOpen = true;
      state.tierHarness = tab.dataset.htHarness;
      renderBasicTiers();
    });
  });

  htCollapseBtn.addEventListener("click", function () {
    state.tierOpen = false;
    renderBasicTiers();
  });

  htSaveBtn.addEventListener("click", function () {
    var h = state.tierHarness;
    var store = state.basicTiers[h];
    BASIC_TIER_META.forEach(function (meta) {
      store.saved[meta.tier] = {
        model: store.draft[meta.tier].model,
        effort: store.draft[meta.tier].effort
      };
    });
    renderBasicTiers();
    htStatus.dataset.kind = "ok";
    htStatus.textContent = "저장됨 · " + HARNESS_LABELS[h];
  });

  htResetAllBtn.addEventListener("click", function () {
    var h = state.tierHarness;
    var defs = BASIC_HARNESS_CATALOG[h].defaults;
    var store = state.basicTiers[h];
    BASIC_TIER_META.forEach(function (meta) {
      store.draft[meta.tier] = { model: defs[meta.tier].model, effort: defs[meta.tier].effort };
      store.saved[meta.tier] = { model: defs[meta.tier].model, effort: defs[meta.tier].effort };
    });
    renderBasicTiers();
    htStatus.dataset.kind = "ok";
    htStatus.textContent = "기본값으로 되돌렸습니다";
  });

  // ---- Chapter 2: Browser Auto-Seeded workflow.lang & Live Settings ----
  var cfgWfLangInput = document.getElementById("cfgWfLangInput");
  var cfgWfLangReset = document.getElementById("cfgWfLangReset");
  var wfLangSeedBadge = document.getElementById("wfLangSeedBadge");

  function flashSaved(key, customText) {
    var pill = document.querySelector('[data-saved-for="' + key + '"]');
    if (!pill) return;
    pill.textContent = customText || "방금 저장됨 · 전역";
  }

  cfgWfLangInput.addEventListener("input", function () {
    var val = cfgWfLangInput.value.trim();
    if (val === "한국어") {
      wfLangSeedBadge.hidden = false;
      wfLangSeedBadge.textContent = "브라우저 언어에서 1회 자동 설정됨";
    } else if (val === "") {
      wfLangSeedBadge.hidden = false;
      wfLangSeedBadge.textContent = "고정 안 함 (프롬프트 언어 따름)";
    } else {
      wfLangSeedBadge.hidden = false;
      wfLangSeedBadge.textContent = "사용자 지정 언어";
    }
    flashSaved("wfLang");
  });

  cfgWfLangReset.addEventListener("click", function () {
    cfgWfLangInput.value = "한국어";
    wfLangSeedBadge.hidden = false;
    wfLangSeedBadge.textContent = "브라우저 언어에서 1회 자동 설정됨";
    flashSaved("wfLang", "초기화됨 · 전역");
  });

  function bindSwitch(id, savedKey, savedText) {
    var sw = document.getElementById(id);
    if (!sw) return;
    sw.addEventListener("click", function () {
      var next = sw.getAttribute("aria-checked") !== "true";
      sw.setAttribute("aria-checked", next ? "true" : "false");
      flashSaved(savedKey, savedText);
    });
  }

  bindSwitch("cfgWbEnabled", "wbEnabled");
  bindSwitch("cfgPreferSubagent", "prefSub");
  bindSwitch("cfgPreferDiag", "wbDiag");
  bindSwitch("cfgTrackerEnabled", "wbTracker");
  bindSwitch("cfgTicketRevAutoAck", "revAutoAck", "방금 저장됨 · 프로젝트");

  function bindRadioGroup(attr, savedKey, savedText) {
    var buttons = document.querySelectorAll("[" + attr + "]");
    buttons.forEach(function (btn) {
      btn.addEventListener("click", function () {
        buttons.forEach(function (b) {
          b.setAttribute("aria-checked", b === btn ? "true" : "false");
        });
        if (savedKey) flashSaved(savedKey, savedText);
      });
    });
  }

  bindRadioGroup("data-emoji", "wbEmoji");
  bindRadioGroup("data-lmode", "leadMode");
  bindRadioGroup("data-wmode", "workerMode");
  bindRadioGroup("data-smode", "sumMode");
  bindRadioGroup("data-sage-design", "sageDesign", "방금 저장됨 · 프로젝트");
  bindRadioGroup("data-sage", "sageRev", "방금 저장됨 · 프로젝트");
  bindRadioGroup("data-rev-phase", "revPhase", "방금 저장됨 · 프로젝트");
  bindRadioGroup("data-wm-mode", "wmMode", "방금 저장됨 · 프로젝트");
  bindRadioGroup("data-comp", null);

  // ---- Chapter 5: Unified Single-Source Compaction Threshold Widget ----
  var cmpSoftRange = document.getElementById("cmpSoftRange");
  var cmpSoftInput = document.getElementById("cmpSoftInput");
  var cmpHardRange = document.getElementById("cmpHardRange");
  var cmpHardInput = document.getElementById("cmpHardInput");
  var cmpPreviewText = document.getElementById("cmpPreviewText");
  var cmpStoredChip = document.getElementById("cmpStoredChip");

  function clampInt(raw, min, max, fallback) {
    var n = parseInt(raw, 10);
    if (!isFinite(n)) return fallback;
    if (n < min) return min;
    if (n > max) return max;
    return n;
  }

  function renderCompactionReadouts(softK, hardK) {
    if (cmpSoftRange) cmpSoftRange.value = String(softK);
    if (cmpHardRange) cmpHardRange.value = String(hardK);
    if (cmpPreviewText) {
      cmpPreviewText.innerHTML =
        "1M 컨텍스트 모델 기준: <strong>" + softK + "K</strong>에서 압축을 제안합니다. <strong>" +
        hardK + "K</strong>에서 무조건 압축이 시작됩니다.";
    }
    if (cmpStoredChip) {
      cmpStoredChip.textContent = "70%|" + softK + "k · 85%|" + hardK + "k";
    }
  }

  function syncCompactionWidget() {
    var role = state.cmpRole === "worker" ? "worker" : "lead";
    var cfg = state.cmpThresholds[role];

    document.querySelectorAll("[data-cmp-role]").forEach(function (tab) {
      tab.setAttribute("aria-selected", tab.dataset.cmpRole === role ? "true" : "false");
    });

    if (cmpSoftInput) cmpSoftInput.value = String(cfg.softK);
    if (cmpHardInput) cmpHardInput.value = String(cfg.hardK);
    renderCompactionReadouts(cfg.softK, cfg.hardK);
  }

  function setSoftThreshold(rawVal) {
    var cfg = state.cmpThresholds[state.cmpRole];
    var nextSoft = clampInt(rawVal, 40, 850, cfg.softK);
    cfg.softK = nextSoft;
    if (cfg.hardK <= cfg.softK) {
      cfg.hardK = Math.min(950, cfg.softK + 10);
      if (cfg.softK >= cfg.hardK) cfg.softK = cfg.hardK - 10;
    }
    syncCompactionWidget();
    flashSaved("cmpThresholds");
  }

  function setHardThreshold(rawVal) {
    var cfg = state.cmpThresholds[state.cmpRole];
    var nextHard = clampInt(rawVal, 80, 950, cfg.hardK);
    cfg.hardK = nextHard;
    if (cfg.softK >= cfg.hardK) {
      cfg.softK = Math.max(40, cfg.hardK - 10);
      if (cfg.hardK <= cfg.softK) cfg.hardK = cfg.softK + 10;
    }
    syncCompactionWidget();
    flashSaved("cmpThresholds");
  }

  function bindFreeNumericInput(el, opts) {
    if (!el) return;
    var suppressMouseUp = false;

    el.addEventListener("focus", function () {
      suppressMouseUp = true;
      if (typeof el.select === "function") el.select();
    });

    el.addEventListener("mouseup", function (e) {
      if (suppressMouseUp) {
        suppressMouseUp = false;
        if (e && typeof e.preventDefault === "function") e.preventDefault();
      }
    });

    el.addEventListener("input", function () {
      var raw = String(el.value == null ? "" : el.value);
      var digits = raw.replace(/\D+/g, "");
      if (digits !== raw) el.value = digits;
      if (digits === "") return;
      var parsed = parseInt(digits, 10);
      if (isFinite(parsed) && parsed >= opts.min && parsed <= opts.max) {
        if (opts.onLiveValid) opts.onLiveValid(parsed);
      }
    });

    function commit() {
      var digits = String(el.value == null ? "" : el.value).replace(/\D+/g, "");
      var fallback = opts.getCommitted();
      var clamped = digits === "" ? fallback : clampInt(digits, opts.min, opts.max, fallback);
      opts.onCommit(clamped);
    }

    el.addEventListener("blur", commit);
    el.addEventListener("keydown", function (e) {
      if (e.key === "Enter") {
        if (typeof e.preventDefault === "function") e.preventDefault();
        commit();
        if (typeof el.select === "function") el.select();
      } else if (e.key === "Escape") {
        if (typeof e.preventDefault === "function") e.preventDefault();
        el.value = String(opts.getCommitted());
        if (opts.onRevert) opts.onRevert();
        if (typeof el.select === "function") el.select();
        if (typeof el.blur === "function") el.blur();
      }
    });
  }

  document.querySelectorAll("[data-cmp-role]").forEach(function (tab) {
    tab.addEventListener("click", function () {
      state.cmpRole = tab.dataset.cmpRole === "worker" ? "worker" : "lead";
      syncCompactionWidget();
    });
  });

  if (cmpSoftRange) cmpSoftRange.addEventListener("input", function () { setSoftThreshold(cmpSoftRange.value); });
  if (cmpHardRange) cmpHardRange.addEventListener("input", function () { setHardThreshold(cmpHardRange.value); });

  bindFreeNumericInput(cmpSoftInput, {
    min: 40,
    max: 850,
    getCommitted: function () { return state.cmpThresholds[state.cmpRole].softK; },
    onLiveValid: function (n) {
      var cfg = state.cmpThresholds[state.cmpRole];
      if (n < cfg.hardK) renderCompactionReadouts(n, cfg.hardK);
    },
    onCommit: function (n) { setSoftThreshold(n); },
    onRevert: syncCompactionWidget
  });

  bindFreeNumericInput(cmpHardInput, {
    min: 80,
    max: 950,
    getCommitted: function () { return state.cmpThresholds[state.cmpRole].hardK; },
    onLiveValid: function (n) {
      var cfg = state.cmpThresholds[state.cmpRole];
      if (n > cfg.softK) renderCompactionReadouts(cfg.softK, n);
    },
    onCommit: function (n) { setHardThreshold(n); },
    onRevert: syncCompactionWidget
  });

  // ---- Chapter 6 & 7: Project-Scope Inputs ----
  var cfgWtPool = document.getElementById("cfgWtPool");
  if (cfgWtPool) {
    cfgWtPool.addEventListener("change", function () { flashSaved("wtPool", "방금 저장됨 · 프로젝트"); });
  }

  function bindProjectNumeric(id, min, max, initial, savedKey) {
    var el = document.getElementById(id);
    if (!el) return;
    var lastVal = clampInt(el.value, min, max, initial);
    el.value = String(lastVal);
    bindFreeNumericInput(el, {
      min: min,
      max: max,
      getCommitted: function () { return lastVal; },
      onLiveValid: function () { flashSaved(savedKey, "방금 저장됨 · 프로젝트"); },
      onCommit: function (n) {
        lastVal = n;
        el.value = String(n);
        flashSaved(savedKey, "방금 저장됨 · 프로젝트");
      }
    });
  }

  bindProjectNumeric("cfgWtStaleDays", 1, 90, 7, "wtStale");
  bindProjectNumeric("cfgWtPreservedGb", 1, 100, 1, "wtPreserved");
  bindProjectNumeric("cfgWmMerges", 1, 200, 10, "wmThresh");
  bindProjectNumeric("cfgWmLines", 100, 50000, 5000, "wmThresh");

  // ---- Chapter 4: Interactive 3-Stage Architecture Diagram (Hover + Click-to-Pin) ----
  var trArchBody = document.getElementById("trArchBody");
  var trArchCaption = document.getElementById("trArchCaption");
  var trArchToggle = document.getElementById("trArchToggle");

  function applyArchScenario(sc, pin) {
    if (!ARCH_SCENARIOS[sc]) return;
    state.archActive = sc;
    if (pin) state.archPinned = sc;
    trArchBody.setAttribute("data-active-scenario", sc);
    trArchBody.setAttribute("data-pinned-scenario", state.archPinned);
    trArchCaption.innerHTML = ARCH_SCENARIOS[sc].html;
    document.querySelectorAll(".tr-uc-card[data-arch-scenario]").forEach(function (card) {
      card.setAttribute("aria-pressed", card.dataset.archScenario === state.archPinned ? "true" : "false");
    });
  }

  document.querySelectorAll(".tr-uc-card[data-arch-scenario]").forEach(function (card) {
    var sc = card.dataset.archScenario;
    card.addEventListener("mouseenter", function () { applyArchScenario(sc, false); });
    card.addEventListener("focus", function () { applyArchScenario(sc, false); });
    card.addEventListener("mouseleave", function () { applyArchScenario(state.archPinned, false); });
    card.addEventListener("blur", function () { applyArchScenario(state.archPinned, false); });
    card.addEventListener("click", function () { applyArchScenario(sc, true); });
  });

  trArchToggle.addEventListener("click", function () {
    state.archCollapsed = !state.archCollapsed;
    trArchBody.hidden = state.archCollapsed;
    trArchToggle.setAttribute("aria-expanded", state.archCollapsed ? "false" : "true");
    trArchToggle.textContent = state.archCollapsed ? "도식 펼치기" : "도식 접기";
    requestAnimationFrame(function () {
      requestAnimationFrame(drawTierWires);
    });
  });

  // ---- Chapter 4: Single-Source Tier Routing (.tr-card) ----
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
    if (state.chapter !== "tier-routing") return;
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
      trDirtyText.innerHTML = "<b>저장하지 않은 변경 " + state.trDirtyCount + "건</b> · 폴백 포인터 수정됨";
      trStatusPill.textContent = "미저장 변경 " + state.trDirtyCount + "건";
    } else {
      trDirtyText.textContent = "모든 변경이 전역 설정에 저장되었습니다. 노드나 폴백 포인터를 변경해 경로를 시험해 보세요.";
      trStatusPill.textContent = state.trScope === "global" ? "전역 설정 · 저장됨" : "프로젝트 범위 · 저장됨";
    }
  }

  document.querySelectorAll("[data-bare-select]").forEach(function (sel) {
    sel.addEventListener("change", function () {
      state.trDirtyCount += 1;
      var row = sel.closest(".brow");
      var res = row && row.querySelector(".bres");
      if (res) res.textContent = sel.value.split(".")[0];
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

  // ---- Release Notes Card (Collapsible) & Popover ----
  function setReleaseNotesCollapsed(collapsed) {
    state.rnCollapsed = collapsed;
    if (collapsed) {
      simWindow.setAttribute("data-rn-collapsed", "true");
    } else {
      simWindow.removeAttribute("data-rn-collapsed");
      setPopoverOpen(false);
    }
    requestAnimationFrame(function () {
      requestAnimationFrame(drawTierWires);
    });
  }

  function buildReleaseNotesDOM(isPopover) {
    var verData = RELEASE_NOTES[state.rnVer] || RELEASE_NOTES["v0.55.0"];
    var txt = verData.i18n[state.rnLang] || verData.i18n.ko;

    var frag = document.createDocumentFragment();

    var head = document.createElement("div");
    head.className = "rn-head";

    var topRow = document.createElement("div");
    topRow.className = "rn-head-top";
    var kicker = document.createElement("span");
    kicker.className = "rn-kicker";
    kicker.textContent = txt.kicker;
    topRow.appendChild(kicker);

    if (isPopover) {
      var popActs = document.createElement("div");
      popActs.style.display = "flex";
      popActs.style.gap = "4px";
      if (state.viewport !== "narrow") {
        var pinBtn = document.createElement("button");
        pinBtn.type = "button";
        pinBtn.className = "rn-collapse-btn";
        pinBtn.textContent = "우측에 고정";
        pinBtn.addEventListener("click", function () { setReleaseNotesCollapsed(false); });
        popActs.appendChild(pinBtn);
      }
      var closeBtn = document.createElement("button");
      closeBtn.type = "button";
      closeBtn.className = "rn-close-btn";
      closeBtn.setAttribute("aria-label", "닫기");
      closeBtn.textContent = "×";
      closeBtn.addEventListener("click", function () { setPopoverOpen(false); });
      popActs.appendChild(closeBtn);
      topRow.appendChild(popActs);
    } else {
      var collapseBtn = document.createElement("button");
      collapseBtn.type = "button";
      collapseBtn.className = "rn-collapse-btn";
      collapseBtn.textContent = "접기";
      collapseBtn.addEventListener("click", function () { setReleaseNotesCollapsed(true); });
      topRow.appendChild(collapseBtn);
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
  applyArchScenario("explore", true);
  syncCompactionWidget();
  renderAllReleaseNotes();
  setChapter("harness-tiers");
  setViewport("wide");
})();
