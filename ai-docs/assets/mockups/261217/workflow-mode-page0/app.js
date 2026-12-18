(function () {
  "use strict";

  var api = window.MockApi;
  var state = api.getSnapshotSync();
  var busyModeId = "";
  var modalState = null; // { kind: "new-session", ... } | { kind: "settings", ... }
  var toastTimer = 0;

  var stageRoot = document.getElementById("stage-root");
  var railList = document.getElementById("rail-list");
  var modalHost = document.getElementById("modal-host");
  var topGlobalPill = document.getElementById("topbar-global-pill");
  var toastEl = document.getElementById("toast");

  function el(tag, cls, text) {
    var node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text != null && text !== "") node.textContent = text;
    return node;
  }

  function btn(cls, text, onClick) {
    var node = el("button", cls, text);
    node.type = "button";
    if (onClick) node.addEventListener("click", onClick);
    return node;
  }

  function showToast(message) {
    if (!toastEl) return;
    toastEl.textContent = message;
    toastEl.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () {
      toastEl.hidden = true;
    }, 2600);
  }

  function toneForResolved(resolved) {
    if (!resolved) return "neutral";
    if (resolved.plainFolderFallback) return "warn";
    if (resolved.modeId === "wsflow") return "primary";
    if (resolved.modeId === "vanilla") return "ok";
    return "warn";
  }

  function modeById(modes, id) {
    for (var i = 0; i < modes.length; i++) {
      if (modes[i].id === id) return modes[i];
    }
    return modes[0];
  }

  function workspaceById(id) {
    for (var i = 0; i < state.workspaces.length; i++) {
      if (state.workspaces[i].id === id) return state.workspaces[i];
    }
    return null;
  }

  function syncDemoToolbar() {
    var buttons = document.querySelectorAll(".demo-preset-btn");
    buttons.forEach(function (b) {
      var active = b.getAttribute("data-preset") === state.preset;
      b.setAttribute("aria-pressed", active ? "true" : "false");
    });
    if (state.globalMode) {
      var m = modeById(state.modes, state.globalMode);
      topGlobalPill.textContent = "글로벌 기본값: " + m.name;
    } else {
      topGlobalPill.textContent = "글로벌 기본값: 미설정 (0페이지)";
    }
  }

  // ---- Workspace Rail -----------------------------------------------------
  function renderRail() {
    railList.textContent = "";
    state.workspaces.forEach(function (ws) {
      var card = el("section", "rws");
      card.setAttribute("aria-label", ws.name);

      var bar = el("div", "wsbar");
      var ico = el("span", "wsbar-ico", ws.isGit ? "⎇" : "📁");
      ico.setAttribute("aria-hidden", "true");
      bar.appendChild(ico);
      bar.appendChild(el("span", "wsbar-name", ws.name));

      var acts = el("div", "wsbar-acts");
      var newBtn = btn("rail-act-btn", "+ 새 세션", function () {
        openNewSessionModal(ws.id);
      });
      newBtn.title = ws.name + "에서 새 세션 시작";
      var gearBtn = btn("rail-ico-btn", "⚙", function () {
        openSettingsModal(ws.id, ws.isGit ? "project" : "project", null);
      });
      gearBtn.title = ws.name + " 워크플로우 범위 설정";
      gearBtn.setAttribute("aria-label", ws.name + " 설정");
      acts.appendChild(newBtn);
      acts.appendChild(gearBtn);
      bar.appendChild(acts);
      card.appendChild(bar);

      // Workspace kind + effective mode badge + Git init toggle for plain folder
      var meta = el("div", "ws-meta-row");
      var kindWrap = el("span", "ws-kind-tag");
      kindWrap.textContent = ws.isGit ? ("Git · " + (ws.branch || "main")) : "일반 폴더 · Git 없음";
      meta.appendChild(kindWrap);

      if (ws.id === "ws-cad-folder") {
        var gitBtn = btn("ws-git-btn", ws.isGit ? "일반 폴더로 되돌리기" : "Git 초기화", function () {
          gitBtn.disabled = true;
          api.toggleGitInit(ws.id).then(function (res) {
            if (res && res.ok) {
              state = res.data.snapshot;
              renderAll();
              showToast(res.data.isGit
                ? "Git 저장소로 전환되어 글로벌 설정 상속 규칙이 적용됩니다."
                : "일반 폴더로 전환되어 안전 자동 적용 규칙이 활성화됩니다.");
            }
          });
        });
        gitBtn.title = ws.isGit ? "데모용: 일반 폴더 상태로 되돌리기" : "Git 저장소 초기화 시뮬레이션";
        meta.appendChild(gitBtn);
      }

      var pill = el("span", "ws-mode-pill");
      pill.setAttribute("data-tone", toneForResolved(ws.resolved));
      pill.appendChild(el("span", "ws-mode-dot"));
      pill.appendChild(el("span", "", ws.resolved.modeName + " · " + ws.resolved.originLabel));
      if (ws.resolved.plainFolderFallback) {
        pill.title = "글로벌 설정은 wsflow이지만 Git 없는 일반 폴더이므로 바닐라가 자동 적용됩니다.";
      }
      meta.appendChild(pill);
      card.appendChild(meta);

      if (ws.repoProposals && ws.repoProposals.length && ws.repoProposals[0].status === "sent") {
        var propNote = el("div", "ws-proposal-note",
          "저장소 설정 제안 대기 중: " + ws.repoProposals[0].targetLabel);
        card.appendChild(propNote);
      }

      if (ws.sessions && ws.sessions.length) {
        var sessList = el("div", "ws-sessions");
        ws.sessions.forEach(function (s) {
          var row = el("div", "ws-sess-row");
          row.tabIndex = 0;
          row.title = "클릭하여 세션 범위 설정 확인";
          var left = el("div", "ws-sess-left");
          var hb = el("span", "ws-sess-hb" + (s.status === "working" ? " working" : ""));
          left.appendChild(hb);
          left.appendChild(el("span", "ws-sess-lbl", s.label));
          if (s.sessionMode) {
            left.appendChild(el("span", "ws-sess-badge", s.resolved.modeName + " · 세션"));
          }
          row.appendChild(left);
          row.appendChild(el("span", "ws-sess-time", s.updatedAt));
          row.addEventListener("click", function () {
            openSettingsModal(ws.id, "session", s.id);
          });
          row.addEventListener("keydown", function (e) {
            if (e.key === "Enter" || e.key === " ") {
              e.preventDefault();
              openSettingsModal(ws.id, "session", s.id);
            }
          });
          sessList.appendChild(row);
        });
        card.appendChild(sessList);
      } else {
        card.appendChild(el("div", "ws-empty-sess", "실행 중인 세션 없음 · '+ 새 세션'으로 시작"));
      }

      railList.appendChild(card);
    });
  }

  // ---- Home Stage: Page 0 vs Tutorial Hub ---------------------------------
  function renderStage() {
    stageRoot.textContent = "";
    var wob = el("section", "wob");
    wob.setAttribute("aria-label", state.view === "page0" ? "워크플로우 선택하기" : "시작 가이드");

    if (state.view === "page0") {
      wob.appendChild(renderPage0());
    } else {
      wob.appendChild(renderTutorialHub());
    }
    stageRoot.appendChild(wob);
  }

  function renderPage0() {
    var wrap = el("div", "p0-wrap");

    var hd = el("div", "p0-head");
    var hdText = el("div");
    hdText.appendChild(el("span", "p0-kicker", "Werkschaft 시작하기 · 0페이지"));
    hdText.appendChild(el("h1", "p0-title", "워크플로우 선택하기"));
    hdText.appendChild(el("p", "p0-lead",
      "새 작업에 기본으로 적용할 워크플로우를 선택하세요. 선택한 모드는 글로벌 기본값으로 저장되며, 폴더·저장소·세션마다 언제든 다르게 지정할 수 있습니다."));
    hd.appendChild(hdText);

    if (state.globalMode) {
      hd.appendChild(btn("wob-btn wob-ghost", "← 시작 가이드로 돌아가기", function () {
        state = api.setView("hub");
        renderStage();
      }));
    }
    wrap.appendChild(hd);

    var grid = el("div", "p0-grid");
    grid.setAttribute("data-count", String(state.modes.length));

    state.modes.forEach(function (mode) {
      var selected = state.globalMode === mode.id;
      var card = btn("p0-card", "", function () {
        if (busyModeId) return;
        busyModeId = mode.id;
        renderStage();
        api.setConfig({ scope: "global", value: mode.id, enterHub: true }).then(function (res) {
          busyModeId = "";
          if (res && res.ok) {
            state = res.data.snapshot;
            renderAll();
            showToast("글로벌 워크플로우가 '" + mode.name + "'(으)로 설정되었습니다.");
          }
        });
      });
      card.setAttribute("data-accent", mode.accent);
      card.setAttribute("data-selected", selected ? "true" : "false");
      card.disabled = busyModeId === mode.id;

      var top = el("div", "p0-card-top");
      top.appendChild(el("span", "p0-card-badge", mode.badge));
      if (selected) {
        top.appendChild(el("span", "p0-current-pill", "현재 기본값"));
      }
      card.appendChild(top);

      card.appendChild(el("h2", "p0-card-name", mode.name));
      card.appendChild(el("p", "p0-card-sub", mode.subtitle));
      card.appendChild(el("p", "p0-card-desc", mode.description));

      var ul = el("ul", "p0-card-list");
      mode.highlights.forEach(function (item) {
        ul.appendChild(el("li", "", item));
      });
      card.appendChild(ul);

      var foot = el("div", "p0-card-foot");
      foot.appendChild(el("span", "p0-card-note", mode.detailNote));
      foot.appendChild(el("span", "", busyModeId === mode.id ? "저장 중…" : (selected ? "가이드 열기 →" : "선택하고 시작하기 →")));
      card.appendChild(foot);

      grid.appendChild(card);
    });

    wrap.appendChild(grid);

    var banner = el("div", "p0-foot-banner");
    banner.appendChild(el("span", "",
      "안심하고 시작하세요: 'wsflow'를 글로벌 기본값으로 골라도 Git이 없는 일반 폴더(예: 설계실_조립품_폴더)에는 자동으로 '바닐라'가 안전 적용됩니다."));
    banner.appendChild(btn("wob-btn wob-ghost", "워크스페이스별 상속 미리보기 (⚙)", function () {
      openSettingsModal("ws-cad-folder", "global", null);
    }));
    wrap.appendChild(banner);

    return wrap;
  }

  function renderTutorialHub() {
    var mode = state.effectiveHubMode;
    var chapters = mode.hubChapters;
    var activeChapter = chapters[0];
    for (var i = 0; i < chapters.length; i++) {
      if (chapters[i].id === state.activeChapterId) {
        activeChapter = chapters[i];
        break;
      }
    }
    state.activeChapterId = activeChapter.id;

    var shell = el("div", "wob-shell");

    // Left Table of Contents
    var toc = el("nav", "wob-toc");
    toc.setAttribute("aria-label", "가이드 목차");

    var tocHead = el("div", "wob-toc-head");
    tocHead.appendChild(el("span", "wob-kicker", "Werkschaft에 오신 것을 환영합니다"));
    tocHead.appendChild(el("h2", "wob-title", "시작 가이드"));
    var doneCount = chapters.filter(function (c) { return c.group === "basic" && c.done; }).length;
    var basicTotal = chapters.filter(function (c) { return c.group === "basic"; }).length;
    var badge = el("span", "wob-badge", state.onboardingCompleted ? "설정 완료" : (basicTotal + "개 중 " + doneCount + "개 완료"));
    if (state.onboardingCompleted) badge.setAttribute("data-state", "done");
    tocHead.appendChild(badge);
    toc.appendChild(tocHead);

    function appendGroup(groupId, groupTitle) {
      var list = chapters.filter(function (c) { return c.group === groupId; });
      if (!list.length && !(mode.hiddenSwChapters && mode.hiddenSwChapters.length && groupId === "advanced")) return;
      toc.appendChild(el("p", "wob-toc-label", groupTitle));
      if (list.length) {
        var ol = el("ol", "wob-toc-list");
        list.forEach(function (c) {
          var globalIdx = chapters.indexOf(c) + 1;
          var li = el("li");
          var item = btn("wob-toc-item", "", function () {
            state.activeChapterId = c.id;
            renderStage();
          });
          if (c.id === activeChapter.id) item.setAttribute("aria-current", "step");
          if (c.done) item.setAttribute("data-done", "true");
          item.appendChild(el("span", "wob-toc-n", c.done && c.id !== activeChapter.id ? "✓" : String(globalIdx)));
          item.appendChild(el("span", "", c.title));
          li.appendChild(item);
          ol.appendChild(li);
        });
        toc.appendChild(ol);
      }
      if (groupId === "advanced" && mode.hiddenSwChapters && mode.hiddenSwChapters.length) {
        var note = el("div", "wob-toc-muted-note");
        note.appendChild(el("div", "", mode.hiddenSwChapters.join(" · ") + " 챕터는 'wsflow' 사용 시 활성화됩니다."));
        toc.appendChild(note);
      }
    }

    appendGroup("basic", "기본");
    appendGroup("advanced", "심화");
    shell.appendChild(toc);

    // Right Main Content Area
    var main = el("div", "wob-main");
    var topBar = el("div", "hub-top-bar");
    topBar.appendChild(el("p", "wob-crumb", activeChapter.crumb));

    var modeBar = el("div", "hub-mode-bar");
    var pill = el("span", "hub-mode-pill", "현재 글로벌 워크플로우: " + mode.name);
    pill.setAttribute("data-accent", mode.accent);
    modeBar.appendChild(pill);
    modeBar.appendChild(btn("wob-btn wob-ghost", "워크플로우 변경 (0페이지)", function () {
      state = api.setView("page0");
      renderStage();
    }));
    topBar.appendChild(modeBar);
    main.appendChild(topBar);

    var body = el("div", "wob-body");
    body.appendChild(renderChapterContent(mode, activeChapter));
    main.appendChild(body);

    var foot = el("div", "wob-foot");
    var curIdx = chapters.indexOf(activeChapter);
    if (curIdx > 0) {
      foot.appendChild(btn("wob-btn wob-ghost", "이전", function () {
        state.activeChapterId = chapters[curIdx - 1].id;
        renderStage();
      }));
    }
    foot.appendChild(btn("wob-btn wob-ghost", "글로벌 설정에서 보기", function () {
      openSettingsModal("ws-new-app", "global", null);
    }));
    foot.appendChild(el("span", "wob-foot-sp"));
    if (curIdx < chapters.length - 1) {
      foot.appendChild(btn("wob-btn wob-primary", "다음 단계", function () {
        state.activeChapterId = chapters[curIdx + 1].id;
        renderStage();
      }));
    } else {
      foot.appendChild(btn("wob-btn wob-primary", "새 세션 시작하기", function () {
        openNewSessionModal(mode.id === "wsflow" ? "ws-new-app" : "ws-cad-folder");
      }));
    }
    main.appendChild(foot);
    shell.appendChild(main);

    return shell;
  }

  function renderChapterContent(mode, chapter) {
    var box = el("div");
    box.appendChild(el("h3", "wob-step-title", chapter.title));
    box.appendChild(el("p", "wob-step-lead", chapter.lead));

    if (chapter.id === "harness") {
      var grid = el("div", "wob-cards-grid");
      [
        { name: "Claude Code", status: "준비 완료", desc: "기본 코딩 및 문서 작업에 바로 연결됨", ok: true },
        { name: "Codex", status: "준비 완료", desc: "빠른 보조 작업 및 코드 리뷰 연동", ok: true },
        { name: "Antigravity", status: "로그인됨", desc: "고난도 추론 및 멀티모달 작업 지원", ok: true }
      ].forEach(function (h) {
        var c = el("article", "wob-card-box ok");
        c.appendChild(el("span", "wob-card-tag", h.status));
        c.appendChild(el("h4", "wob-card-h", h.name));
        c.appendChild(el("p", "wob-card-p", h.desc));
        grid.appendChild(c);
      });
      box.appendChild(grid);
    } else if (chapter.id === "workflow" || chapter.id === "cad-manuals") {
      var flow = el("div", "wob-flow-strip");
      var steps = mode.id === "wsflow"
        ? ["논의", "티켓화", "실행", "리뷰"]
        : mode.id === "cad-design"
          ? ["조립품 열기", "매뉴얼 대조", "규칙 점검", "화이트보드 보고"]
          : ["폴더 선택", "화이트보드 브리핑", "서브에이전트 위임", "노트 기록"];
      steps.forEach(function (label, idx) {
        if (idx > 0) flow.appendChild(el("span", "wob-flow-arr", "→"));
        var p = el("span", "wob-flow-pill");
        p.appendChild(el("span", "wob-flow-num", String(idx + 1)));
        p.appendChild(el("span", "", label));
        flow.appendChild(p);
      });
      box.appendChild(flow);

      var cards = el("div", "wob-cards-grid");
      var info = mode.id === "wsflow"
        ? [
            { tag: "01", title: "티켓 기반 계획·실행", body: "작업을 티켓으로 구조화하고 단계별 결과를 기록합니다." },
            { tag: "02", title: "서브에이전트 위임", body: "조사·구현·리뷰를 독립 에이전트에 나누어 처리합니다." },
            { tag: "03", title: "인터랙티브 화이트보드", body: "설계 다이어그램과 목업을 대시보드 옆에서 바로 확인합니다." }
          ]
        : mode.id === "cad-design"
          ? [
              { tag: "01", title: "설계 표준 매뉴얼", body: "사내 공차·재질·네이밍 매뉴얼을 대화 중 자동으로 참조합니다." },
              { tag: "02", title: "화이트보드 도면 브리핑", body: "조립품 변경 내역과 간섭 체크 결과를 시각 카드로 정리합니다." },
              { tag: "03", title: "일반 폴더 안전 작업", body: "Git이 없는 설계실 네트워크·로컬 폴더에서도 그대로 동작합니다." }
            ]
          : [
              { tag: "01", title: "화이트보드 중심 작업", body: "긴 답변 대신 구조화된 화이트보드 카드와 노트로 정리합니다." },
              { tag: "02", title: "가벼운 서브에이전트", body: "티켓 절차 없이 필요할 때만 보조 에이전트를 호출합니다." },
              { tag: "03", title: "노트 & 매뉴얼", body: "작업 맥락과 개인 메모를 폴더에 맞게 깔끔하게 보관합니다." }
            ];
      info.forEach(function (item) {
        var c = el("article", "wob-card-box");
        c.appendChild(el("span", "wob-card-tag", item.tag));
        c.appendChild(el("h4", "wob-card-h", item.title));
        c.appendChild(el("p", "wob-card-p", item.body));
        cards.appendChild(c);
      });
      box.appendChild(cards);

      var ctrls = el("div", "wob-ctrl-list");
      var langRow = el("div", "wob-ctrl-row");
      var langMeta = el("div");
      langMeta.appendChild(el("div", "wob-ctrl-title", "에이전트 문서 및 보고 언어"));
      langMeta.appendChild(el("p", "wob-ctrl-desc", "노트, 요약, 문서 작성 시 사용할 기본 언어를 지정합니다."));
      var langSel = el("select", "wob-select");
      ["한국어", "English", "日本語"].forEach(function (optVal) {
        var opt = el("option", "", optVal);
        opt.value = optVal;
        langSel.appendChild(opt);
      });
      langSel.value = state.hubPrefs.lang;
      langSel.addEventListener("change", function () {
        api.setHubPref("lang", langSel.value).then(function (r) {
          if (r && r.ok) {
            state = r.data.snapshot;
            showToast("기본 언어가 '" + langSel.value + "'(으)로 저장되었습니다.");
          }
        });
      });
      langRow.appendChild(langMeta);
      langRow.appendChild(langSel);
      ctrls.appendChild(langRow);

      var subRow = el("div", "wob-ctrl-row");
      var subMeta = el("div");
      subMeta.appendChild(el("div", "wob-ctrl-title", "서브에이전트 우선 위임"));
      subMeta.appendChild(el("p", "wob-ctrl-desc", "큰 탐색·정리 작업을 독립 에이전트에게 맡겨 기본 대화를 가볍게 유지합니다."));
      var seg = el("div", "wob-seg");
      [
        { val: true, label: "켜기" },
        { val: false, label: "끄기" }
      ].forEach(function (choice) {
        var sb = btn("wob-seg-btn", choice.label, function () {
          api.setHubPref("preferSubagent", choice.val).then(function (r) {
            if (r && r.ok) {
              state = r.data.snapshot;
              renderStage();
            }
          });
        });
        sb.setAttribute("aria-checked", state.hubPrefs.preferSubagent === choice.val ? "true" : "false");
        seg.appendChild(sb);
      });
      subRow.appendChild(subMeta);
      subRow.appendChild(seg);
      ctrls.appendChild(subRow);
      box.appendChild(ctrls);
    } else if (chapter.id === "cad-safety") {
      var safetyGrid = el("div", "wob-cards-grid");
      [
        { tag: "도면 보호", title: "외부 전송 차단 규칙", body: "사내 CAD 도면 및 조립품 파일은 승인된 사내 경로 밖으로 복사·전송하지 않도록 차단합니다.", cls: "warn" },
        { tag: "iLogic 검증", title: "파라미터 변경 전 승인", body: "iLogic 규칙 파일을 수정하기 전 변경 영향 범위를 요약하고 사용자 확인을 받습니다.", cls: "ok" }
      ].forEach(function (item) {
        var c = el("article", "wob-card-box " + item.cls);
        c.appendChild(el("span", "wob-card-tag", item.tag));
        c.appendChild(el("h4", "wob-card-h", item.title));
        c.appendChild(el("p", "wob-card-p", item.body));
        safetyGrid.appendChild(c);
      });
      box.appendChild(safetyGrid);
    } else if (chapter.id === "vrm") {
      var vrmRow = el("div", "wob-ctrl-row");
      var vrmMeta = el("div");
      vrmMeta.appendChild(el("div", "wob-ctrl-title", "컴패니언 표시 수준"));
      vrmMeta.appendChild(el("p", "wob-ctrl-desc", "메신저 채팅만 사용하거나 3D 아바타를 함께 표시할 수 있습니다."));
      var vrmSeg = el("div", "wob-seg");
      [
        { id: "off", label: "끔" },
        { id: "messenger", label: "메신저" },
        { id: "avatar", label: "아바타" }
      ].forEach(function (lvl) {
        var b = btn("wob-seg-btn", lvl.label, function () {
          api.setHubPref("companionLevel", lvl.id).then(function (r) {
            if (r && r.ok) {
              state = r.data.snapshot;
              renderStage();
            }
          });
        });
        b.setAttribute("aria-checked", state.hubPrefs.companionLevel === lvl.id ? "true" : "false");
        vrmSeg.appendChild(b);
      });
      vrmRow.appendChild(vrmMeta);
      vrmRow.appendChild(vrmSeg);
      box.appendChild(vrmRow);
    } else {
      var advGrid = el("div", "wob-cards-grid");
      [
        { tag: "권장 기본값", title: chapter.title + " 정책", body: chapter.lead },
        { tag: "적용 범위", title: "글로벌 또는 프로젝트별 조정", body: "왼쪽 워크스페이스 레일의 ⚙ 버튼에서 저장소·프로젝트·세션 단위로 세부 값을 바꿀 수 있습니다." }
      ].forEach(function (item) {
        var c = el("article", "wob-card-box");
        c.appendChild(el("span", "wob-card-tag", item.tag));
        c.appendChild(el("h4", "wob-card-h", item.title));
        c.appendChild(el("p", "wob-card-p", item.body));
        advGrid.appendChild(c);
      });
      box.appendChild(advGrid);
    }

    return box;
  }

  // ---- Modals: New Session & Settings Scope Strip -------------------------
  function closeModal() {
    modalState = null;
    modalHost.hidden = true;
    modalHost.textContent = "";
  }

  function openNewSessionModal(workspaceId) {
    var ws = workspaceById(workspaceId);
    if (!ws) return;
    modalState = {
      kind: "new-session",
      workspaceId: ws.id,
      harness: "claude",
      model: "기본값",
      effort: "보통",
      permissionMode: "default",
      wbOnly: true,
      sessionWorkflowMode: "", // "" means inherit workspace resolution
      label: ""
    };
    renderModal();
  }

  function openSettingsModal(workspaceId, scope, sessionId) {
    var ws = workspaceById(workspaceId) || state.workspaces[0];
    var pickedSessionId = sessionId || (ws.sessions[0] ? ws.sessions[0].id : null);
    modalState = {
      kind: "settings",
      workspaceId: ws.id,
      scope: scope || "global",
      sessionId: pickedSessionId,
      repoDraftMode: ws.repoMode || "",
      busy: false
    };
    renderModal();
  }

  function renderModal() {
    if (!modalState) {
      modalHost.hidden = true;
      modalHost.textContent = "";
      return;
    }
    modalHost.hidden = false;
    modalHost.textContent = "";

    var card = el("div", "modal-card");
    card.setAttribute("role", "dialog");
    card.setAttribute("aria-modal", "true");
    card.appendChild(btn("modal-close", "×", closeModal));

    if (modalState.kind === "new-session") {
      renderNewSessionDialog(card);
    } else if (modalState.kind === "settings") {
      renderSettingsDialog(card);
    }

    modalHost.appendChild(card);
  }

  function renderNewSessionDialog(card) {
    var ws = workspaceById(modalState.workspaceId);
    if (!ws) return;

    var hd = el("div", "ns-hd");
    hd.appendChild(el("h2", "", "새 세션"));
    var loc = el("div", "ns-loc");
    loc.appendChild(el("b", "", ws.name));
    loc.appendChild(el("span", "", ws.isGit ? ("브랜치: " + ws.branch) : "일반 폴더 (Git 없음)"));
    loc.appendChild(el("span", "", ws.path));
    hd.appendChild(loc);
    card.appendChild(hd);

    // Effective mode preview with optional session override dropdown
    var effectiveName = modalState.sessionWorkflowMode
      ? modeById(state.modes, modalState.sessionWorkflowMode).name
      : ws.resolved.modeName;
    var effectiveOrigin = modalState.sessionWorkflowMode
      ? "세션 덮어쓰기"
      : ws.resolved.originLabel;
    var effectiveTone = modalState.sessionWorkflowMode
      ? (modalState.sessionWorkflowMode === "wsflow" ? "primary" : (modalState.sessionWorkflowMode === "vanilla" ? "ok" : "warn"))
      : toneForResolved(ws.resolved);

    var resolvedBox = el("div", "ns-resolved-box");
    var left = el("div", "ns-resolved-left");
    left.appendChild(el("span", "ns-resolved-lbl", "이 세션에 적용될 워크플로우 모드"));
    var badge = el("span", "ws-mode-pill");
    badge.setAttribute("data-tone", effectiveTone);
    badge.appendChild(el("span", "ws-mode-dot"));
    badge.appendChild(el("span", "", effectiveName + " · " + effectiveOrigin));
    left.appendChild(badge);

    var explainText = modalState.sessionWorkflowMode
      ? "이 세션에만 워크플로우를 임시 지정합니다. 다른 세션이나 워크스페이스 설정은 바뀌지 않습니다."
      : ws.resolved.plainFolderFallback
        ? "글로벌 기본값이 'wsflow'이지만 Git이 없는 일반 폴더이므로 '바닐라'가 자동 적용됩니다."
        : ("현재 '" + ws.resolved.originLabel + "' 범위 규칙을 그대로 따릅니다.");
    left.appendChild(el("span", "ns-resolved-explain", explainText));
    resolvedBox.appendChild(left);

    var overrideWrap = el("div", "ns-override-wrap");
    overrideWrap.appendChild(el("label", "ns-override-lbl", "이번 세션만 변경 (세션 범위)"));
    var modeSel = el("select", "wob-select");
    modeSel.setAttribute("aria-label", "이번 세션만 변경");
    var inheritOpt = el("option", "", "기본 상속 (" + ws.resolved.modeName + " · " + ws.resolved.originLabel + ")");
    inheritOpt.value = "";
    modeSel.appendChild(inheritOpt);
    state.modes.forEach(function (m) {
      var o = el("option", "", m.name + " — " + m.subtitle);
      o.value = m.id;
      modeSel.appendChild(o);
    });
    modeSel.value = modalState.sessionWorkflowMode;
    modeSel.addEventListener("change", function () {
      modalState.sessionWorkflowMode = modeSel.value;
      renderModal();
    });
    overrideWrap.appendChild(modeSel);
    resolvedBox.appendChild(overrideWrap);
    card.appendChild(resolvedBox);

    // Hero Start CTA
    var harnessNames = { claude: "Claude Code", codex: "Codex", agy: "Antigravity" };
    var cta = btn("ns-cta", "", function () {
      cta.disabled = true;
      api.createSession({
        workspaceId: ws.id,
        label: modalState.label,
        harness: modalState.harness,
        model: modalState.model,
        effort: modalState.effort,
        permissionMode: modalState.permissionMode,
        wbOnly: modalState.wbOnly,
        sessionWorkflowMode: modalState.sessionWorkflowMode || null
      }).then(function (res) {
        if (res && res.ok) {
          state = res.data.snapshot;
          closeModal();
          renderAll();
          showToast("'" + res.data.session.label + "' 세션이 " + effectiveName + " 모드로 시작되었습니다.");
        }
      });
    });
    cta.appendChild(el("span", "ns-cta-lbl", "시작하기"));
    cta.appendChild(el("span", "ns-cta-sum", harnessNames[modalState.harness] + " · " + modalState.model + " · " + effectiveName));
    card.appendChild(cta);

    var labelIn = el("input", "ns-input");
    labelIn.type = "text";
    labelIn.placeholder = "세션 이름 (선택 입력 — 비워두면 자동 이름 부여)";
    labelIn.value = modalState.label;
    labelIn.addEventListener("input", function () {
      modalState.label = labelIn.value;
    });
    card.appendChild(labelIn);

    // Harness segmented bar
    var harSec = el("div");
    harSec.appendChild(el("div", "ns-sec-lbl", "에이전트 하네스"));
    var harBar = el("div", "ns-har-bar");
    [
      { id: "claude", name: "Claude Code" },
      { id: "codex", name: "Codex" },
      { id: "agy", name: "Antigravity" }
    ].forEach(function (h) {
      var hb = btn("ns-har-btn", h.name, function () {
        modalState.harness = h.id;
        renderModal();
      });
      hb.setAttribute("aria-checked", modalState.harness === h.id ? "true" : "false");
      harBar.appendChild(hb);
    });
    harSec.appendChild(harBar);
    card.appendChild(harSec);

    // Model + Effort row
    var row2 = el("div", "ns-row-2");
    var modCol = el("div");
    modCol.appendChild(el("div", "ns-sec-lbl", "모델"));
    var modSel = el("select", "wob-select");
    modSel.style.width = "100%";
    ["기본값", "Sonnet", "Opus", "GPT-5"].forEach(function (m) {
      var o = el("option", "", m);
      o.value = m;
      modSel.appendChild(o);
    });
    modSel.value = modalState.model;
    modSel.addEventListener("change", function () {
      modalState.model = modSel.value;
      renderModal();
    });
    modCol.appendChild(modSel);

    var effCol = el("div");
    effCol.appendChild(el("div", "ns-sec-lbl", "추론 노력도"));
    var effSel = el("select", "wob-select");
    effSel.style.width = "100%";
    ["낮음", "보통", "높음"].forEach(function (e) {
      var o = el("option", "", e);
      o.value = e;
      effSel.appendChild(o);
    });
    effSel.value = modalState.effort;
    effSel.addEventListener("change", function () {
      modalState.effort = effSel.value;
      renderModal();
    });
    effCol.appendChild(effSel);
    row2.appendChild(modCol);
    row2.appendChild(effCol);
    card.appendChild(row2);

    // Recessed footer band
    var foot = el("div", "ns-foot");
    var caps = el("div", "ns-caps");
    caps.appendChild(el("span", "ns-sec-lbl", "권한:"));
    [
      { id: "default", name: "기본" },
      { id: "acceptEdits", name: "편집 허용" },
      { id: "auto", name: "자동" }
    ].forEach(function (p) {
      var cb = btn("ns-cap-btn", p.name, function () {
        modalState.permissionMode = p.id;
        renderModal();
      });
      cb.setAttribute("aria-checked", modalState.permissionMode === p.id ? "true" : "false");
      caps.appendChild(cb);
    });
    foot.appendChild(caps);

    var wbToggle = btn("ns-cap-btn", "화이트보드 전용: " + (modalState.wbOnly ? "켜짐" : "꺼짐"), function () {
      modalState.wbOnly = !modalState.wbOnly;
      renderModal();
    });
    wbToggle.setAttribute("aria-checked", modalState.wbOnly ? "true" : "false");
    foot.appendChild(wbToggle);
    card.appendChild(foot);
  }

  function renderSettingsDialog(card) {
    var ws = workspaceById(modalState.workspaceId) || state.workspaces[0];
    var session = null;
    if (modalState.sessionId) {
      for (var i = 0; i < ws.sessions.length; i++) {
        if (ws.sessions[i].id === modalState.sessionId) {
          session = ws.sessions[i];
          break;
        }
      }
    }
    var resolvedForWs = session ? session.resolved : ws.resolved;

    var head = el("div", "settings-head");
    var titleWrap = el("div", "settings-title-wrap");
    titleWrap.appendChild(el("h2", "", "설정 · 워크플로우 모드"));
    var scopePill = el("span", "scope-target-pill" + (modalState.scope === "repo" ? " repo" : ""));
    scopePill.textContent = api.SCOPE_LABELS[modalState.scope] + (modalState.scope === "global" || modalState.scope === "builtin" ? "" : " · " + ws.name);
    titleWrap.appendChild(scopePill);
    head.appendChild(titleWrap);

    // Quick workspace switcher inside settings for reviewer convenience
    var wsSwitch = el("select", "wob-select");
    wsSwitch.setAttribute("aria-label", "대상 워크스페이스 선택");
    state.workspaces.forEach(function (w) {
      var opt = el("option", "", w.name + (w.isGit ? " (Git)" : " (일반 폴더)"));
      opt.value = w.id;
      wsSwitch.appendChild(opt);
    });
    wsSwitch.value = ws.id;
    wsSwitch.addEventListener("change", function () {
      var nextWs = workspaceById(wsSwitch.value);
      modalState.workspaceId = nextWs.id;
      modalState.sessionId = nextWs.sessions[0] ? nextWs.sessions[0].id : null;
      modalState.repoDraftMode = nextWs.repoMode || "";
      renderModal();
    });
    head.appendChild(wsSwitch);
    card.appendChild(head);

    // Precedence Strip: 내장 기본값 -> 글로벌 -> 저장소 -> 프로젝트 -> 세션
    var strip = el("div", "prec-strip");
    strip.appendChild(el("span", "prec-lbl", "우선순위"));
    api.SCOPE_ORDER.forEach(function (sc, idx) {
      if (idx > 0) strip.appendChild(el("span", "prec-arrow", "→"));
      var node = btn("prec-node", api.SCOPE_LABELS[sc], function () {
        modalState.scope = sc;
        if (sc === "repo") modalState.repoDraftMode = ws.repoMode || "";
        renderModal();
      });
      node.setAttribute("data-scope", sc);
      node.setAttribute("aria-current", modalState.scope === sc ? "true" : "false");
      strip.appendChild(node);
    });
    strip.appendChild(el("span", "prec-hint", "오른쪽 레이어가 왼쪽을 덮어씀"));
    card.appendChild(strip);

    // Live effective trace for this workspace
    var trace = el("div", "trace-strip");
    trace.appendChild(el("strong", "", ws.name + " 최종 적용:"));
    var effChip = el("span", "ws-mode-pill");
    effChip.setAttribute("data-tone", toneForResolved(resolvedForWs));
    effChip.appendChild(el("span", "ws-mode-dot"));
    effChip.appendChild(el("span", "", resolvedForWs.modeName + " · " + resolvedForWs.originLabel));
    trace.appendChild(effChip);

    resolvedForWs.layers.forEach(function (layer) {
      var txt = layer.label + ": ";
      if (!layer.applicable) txt += "해당 없음";
      else if (!layer.value) txt += "상속";
      else txt += modeById(state.modes, layer.value).name;
      var chip = el("span", "trace-chip" + (layer.scope === resolvedForWs.rawInheritedScope ? " winner" : ""), txt);
      trace.appendChild(chip);
    });
    card.appendChild(trace);

    // Active Scope Editor Panel
    var panel = el("div", "settings-panel");

    if (modalState.scope === "builtin") {
      var bBanner = el("div", "settings-banner info");
      bBanner.appendChild(el("strong", "", "내장 기본값 (읽기 전용)"));
      bBanner.appendChild(el("span", "", "시스템 초기 기본값은 '바닐라'입니다. 아직 글로벌 기본값을 고르지 않았거나 모든 상위 설정이 비어 있을 때 적용됩니다."));
      panel.appendChild(bBanner);
    } else if (modalState.scope === "global") {
      var gBanner = el("div", "settings-banner info");
      gBanner.appendChild(el("strong", "", "글로벌 기본값 — 이 컴퓨터의 모든 워크스페이스에 즉시 적용"));
      gBanner.appendChild(el("span", "", "단, Git이 없는 일반 폴더는 글로벌이 'wsflow'여도 안전을 위해 '바닐라'로 자동 적용됩니다."));
      panel.appendChild(gBanner);
      panel.appendChild(buildModeChoiceGrid(state.globalMode, false, function (modeId) {
        api.setConfig({ scope: "global", value: modeId, enterHub: false }).then(function (r) {
          if (r && r.ok) {
            state = r.data.snapshot;
            renderAll();
            renderModal();
            showToast("글로벌 워크플로우가 '" + modeById(state.modes, modeId).name + "'(으)로 저장되었습니다.");
          }
        });
      }));
      if (state.globalMode) {
        var gActs = el("div", "settings-actions");
        gActs.appendChild(btn("wob-btn wob-ghost", "글로벌 설정 비우기 (0페이지 상태로)", function () {
          api.resetConfig({ scope: "global" }).then(function (r) {
            if (r && r.ok) {
              state = r.data.snapshot;
              renderAll();
              renderModal();
              showToast("글로벌 설정을 초기화했습니다.");
            }
          });
        }));
        panel.appendChild(gActs);
      }
    } else if (modalState.scope === "repo") {
      if (!ws.isGit) {
        var nonGitBanner = el("div", "settings-banner");
        nonGitBanner.appendChild(el("strong", "", "일반 폴더에서는 저장소 범위를 사용할 수 없습니다"));
        nonGitBanner.appendChild(el("span", "",
          "'" + ws.name + "'은(는) Git 저장소가 아니므로 팀 공유용 저장소 설정 파일을 둘 수 없습니다. 이 컴퓨터의 폴더별 설정은 '프로젝트' 범위를 사용하세요."));
        panel.appendChild(nonGitBanner);
        var switchActs = el("div", "settings-actions");
        switchActs.appendChild(btn("wob-btn wob-primary", "프로젝트 범위로 이동", function () {
          modalState.scope = "project";
          renderModal();
        }));
        panel.appendChild(switchActs);
      } else {
        var rBanner = el("div", "settings-banner");
        rBanner.appendChild(el("strong", "", "저장소 설정 — 변경 제안 방식"));
        rBanner.appendChild(el("span", "",
          "저장소 범위 설정은 디스크에 바로 덮어쓰지 않고, 리드가 검토·반영할 수 있도록 변경 제안을 보냅니다."));
        panel.appendChild(rBanner);

        var currentRepoLabel = ws.repoMode ? modeById(state.modes, ws.repoMode).name : "설정 없음 (글로벌 상속)";
        panel.appendChild(el("div", "ns-sec-lbl", "현재 저장소 설정: " + currentRepoLabel));

        panel.appendChild(buildModeChoiceGrid(modalState.repoDraftMode, false, function (modeId) {
          modalState.repoDraftMode = modeId;
          renderModal();
        }));

        var draftLabel = modalState.repoDraftMode ? modeById(state.modes, modalState.repoDraftMode).name : "상위 상속 (설정 해제)";
        var hasDraftChange = (modalState.repoDraftMode || null) !== (ws.repoMode || null);

        var rActs = el("div", "settings-actions");
        if (ws.repoMode) {
          rActs.appendChild(btn("wob-btn wob-ghost", "저장소 설정 해제 제안 선택", function () {
            modalState.repoDraftMode = "";
            renderModal();
          }));
        }
        var sendPropBtn = btn("wob-btn wob-primary", "리드에게 저장소 설정 변경 제안 보내기", function () {
          sendPropBtn.disabled = true;
          api.proposeRepoConfig({
            workspaceId: ws.id,
            value: modalState.repoDraftMode || null
          }).then(function (r) {
            if (r && r.ok) {
              state = r.data.snapshot;
              renderAll();
              renderModal();
              showToast("리드에게 저장소 설정 변경 제안(" + draftLabel + ")을 보냈습니다.");
            }
          });
        });
        sendPropBtn.disabled = !hasDraftChange;
        rActs.appendChild(sendPropBtn);
        panel.appendChild(rActs);

        if (ws.repoProposals && ws.repoProposals.length) {
          var latest = ws.repoProposals[0];
          var propBox = el("div", "settings-banner " + (latest.status === "applied" ? "ok" : "info"));
          propBox.appendChild(el("strong", "",
            latest.status === "applied"
              ? ("리드 승인 완료: '" + latest.targetLabel + "' 적용됨")
              : ("변경 제안 전송됨: '" + latest.targetLabel + "' (검토 대기 중)")));
          propBox.appendChild(el("span", "",
            latest.status === "applied"
              ? "저장소 설정에 반영되어 하위 워크스페이스에 즉시 적용되었습니다."
              : "활성 리드가 변경 제안을 검토하고 워크트리에 반영하면 저장소 설정이 업데이트됩니다."));
          if (latest.status === "sent") {
            var simActs = el("div", "settings-actions");
            simActs.appendChild(btn("wob-btn wob-ghost", "데모: 리드 승인 즉시 반영 시뮬레이션", function () {
              api.applyLatestRepoProposal({ workspaceId: ws.id }).then(function (r) {
                if (r && r.ok) {
                  state = r.data.snapshot;
                  modalState.repoDraftMode = workspaceById(ws.id).repoMode || "";
                  renderAll();
                  renderModal();
                  showToast("리드가 제안을 승인해 저장소 설정에 반영되었습니다.");
                }
              });
            }));
            propBox.appendChild(simActs);
          }
          panel.appendChild(propBox);
        }
      }
    } else if (modalState.scope === "project") {
      var pBanner = el("div", "settings-banner info");
      pBanner.appendChild(el("strong", "", "프로젝트 덮어쓰기 — '" + ws.name + "' 로컬 설정"));
      pBanner.appendChild(el("span", "", "이 컴퓨터의 해당 워크스페이스에만 즉시 저장되며, 저장소 설정과 글로벌 기본값보다 우선 적용됩니다."));
      panel.appendChild(pBanner);
      panel.appendChild(buildModeChoiceGrid(ws.projectMode, false, function (modeId) {
        api.setConfig({ scope: "project", workspaceId: ws.id, value: modeId }).then(function (r) {
          if (r && r.ok) {
            state = r.data.snapshot;
            renderAll();
            renderModal();
            showToast("'" + ws.name + "' 프로젝트 설정이 '" + modeById(state.modes, modeId).name + "'(으)로 저장되었습니다.");
          }
        });
      }));
      if (ws.projectMode) {
        var pActs = el("div", "settings-actions");
        pActs.appendChild(btn("wob-btn wob-ghost", "프로젝트 덮어쓰기 해제 (상위 범위 상속)", function () {
          api.resetConfig({ scope: "project", workspaceId: ws.id }).then(function (r) {
            if (r && r.ok) {
              state = r.data.snapshot;
              renderAll();
              renderModal();
              showToast("프로젝트 덮어쓰기를 해제하여 상위 범위 설정을 따릅니다.");
            }
          });
        }));
        panel.appendChild(pActs);
      }
    } else if (modalState.scope === "session") {
      if (!ws.sessions.length) {
        var noSess = el("div", "settings-banner");
        noSess.appendChild(el("strong", "", "선택된 세션이 없습니다"));
        noSess.appendChild(el("span", "", "'+ 새 세션' 버튼을 누르면 세션 생성 시 '이번 세션만 변경' 드롭다운으로 세션 범위를 지정할 수 있습니다."));
        panel.appendChild(noSess);
      } else {
        var sPickRow = el("div", "wob-ctrl-row");
        sPickRow.appendChild(el("span", "wob-ctrl-title", "대상 세션"));
        var sSel = el("select", "wob-select");
        ws.sessions.forEach(function (s) {
          var o = el("option", "", s.label);
          o.value = s.id;
          sSel.appendChild(o);
        });
        sSel.value = session ? session.id : ws.sessions[0].id;
        sSel.addEventListener("change", function () {
          modalState.sessionId = sSel.value;
          renderModal();
        });
        sPickRow.appendChild(sSel);
        panel.appendChild(sPickRow);

        var activeSess = session || ws.sessions[0];
        panel.appendChild(buildModeChoiceGrid(activeSess.sessionMode, false, function (modeId) {
          api.setConfig({ scope: "session", workspaceId: ws.id, sessionId: activeSess.id, value: modeId }).then(function (r) {
            if (r && r.ok) {
              state = r.data.snapshot;
              renderAll();
              renderModal();
              showToast("'" + activeSess.label + "' 세션에 '" + modeById(state.modes, modeId).name + "' 모드가 적용되었습니다.");
            }
          });
        }));
        if (activeSess.sessionMode) {
          var sActs = el("div", "settings-actions");
          sActs.appendChild(btn("wob-btn wob-ghost", "세션 덮어쓰기 해제 (상위 범위 상속)", function () {
            api.resetConfig({ scope: "session", workspaceId: ws.id, sessionId: activeSess.id }).then(function (r) {
              if (r && r.ok) {
                state = r.data.snapshot;
                renderAll();
                renderModal();
                showToast("세션 덮어쓰기를 해제했습니다.");
              }
            });
          }));
          panel.appendChild(sActs);
        }
      }
    }

    card.appendChild(panel);
  }

  function buildModeChoiceGrid(selectedId, disabled, onPick) {
    var grid = el("div", "settings-choice-grid");
    state.modes.forEach(function (m) {
      var b = btn("scope-choice-btn", "", function () {
        if (!disabled) onPick(m.id);
      });
      b.disabled = !!disabled;
      b.setAttribute("aria-pressed", selectedId === m.id ? "true" : "false");
      b.appendChild(el("span", "scope-choice-name", m.name));
      b.appendChild(el("span", "scope-choice-sub", m.subtitle));
      grid.appendChild(b);
    });
    return grid;
  }

  function renderAll() {
    syncDemoToolbar();
    renderRail();
    renderStage();
  }

  // ---- Wire Static Controls -----------------------------------------------
  document.querySelectorAll(".demo-preset-btn").forEach(function (b) {
    b.addEventListener("click", function () {
      var preset = b.getAttribute("data-preset");
      api.applyDemoPreset(preset).then(function (res) {
        if (res && res.ok) {
          state = res.data;
          closeModal();
          renderAll();
        }
      });
    });
  });

  document.getElementById("rail-global-settings-btn").addEventListener("click", function () {
    openSettingsModal("ws-new-app", "global", null);
  });
  document.getElementById("bot-settings-btn").addEventListener("click", function () {
    openSettingsModal("ws-new-app", "global", null);
  });
  document.getElementById("bot-home-btn").addEventListener("click", function () {
    state = api.setView(state.globalMode ? "hub" : "page0");
    renderStage();
  });
  document.getElementById("bot-memo-btn").addEventListener("click", function () {
    showToast("메모 패드는 실제 대시보드 레일 옆에 도킹되어 열립니다.");
  });
  document.getElementById("topbar-search-btn").addEventListener("click", function () {
    showToast("빠른 찾기 모달 (Ctrl+K) — 워크스페이스 및 세션 통합 검색");
  });

  modalHost.addEventListener("click", function (e) {
    if (e.target === modalHost) closeModal();
  });
  window.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && modalState) closeModal();
  });

  renderAll();
})();
