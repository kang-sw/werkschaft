(function () {
  "use strict";

  var OPTIONS = [
    {
      id: "a",
      tag: "Option A",
      title: "절제형 거터 셰브런 (Quiet Gutter Chevron)",
      cue: "",
      desc: "left: 8px 위치의 16×16 고스트 셰브런(#i-chev). 평상시 배경 없이 숨겨두고 직접 호버·포커스 시에만 연한 톤 채움을 주며, 접힌 상태에서는 -90deg 회전된 셰브런과 라벨 뒤 숫자만 남깁니다."
    },
    {
      id: "b",
      tag: "Option B",
      title: "거터 셰브런 + 접힘 상태 롤업 (Collapsed Status Roll-up)",
      cue: "",
      desc: "Option A와 동일한 16×16 거터 셰브런을 쓰되, 접혔을 때만 .wthd가 스마트 롤업을 표시합니다. 접힌 브랜치 안에 현재 세션(.cur)이 있으면 파란 좌측 바+틴트를 승계하고, 대기 알림(?)·서브에이전트(🤖1)를 우측에 요약합니다."
    },
    {
      id: "c",
      tag: "Option C",
      title: "트리선 연동 접기 (Tree-Line Hover & Click Sync)",
      cue: "세로 트리선 호버·클릭도 연동",
      desc: "헤더 거터 셰브런과 .rsessions 좌측 세로 트리선(x=33px)의 10px 히트존을 연동합니다. 세션 목록 옆 세로선에 마우스를 올리면 선이 파랗게 강조되며 헤더 셰브런도 동시에 나타나고, 클릭 시 즉시 접힙니다."
    },
    {
      id: "d",
      tag: "Option D",
      title: "톤 캡슐 거터 배지 (Tonal Gutter Capsule · 접힘 시인성 강조)",
      cue: "",
      desc: "펼침 호버에서는 깔끔한 18×18 고스트 셰브런(left: 7px)을 보이다가, 접히면 파란 톤 캡슐(rgba(122,162,255,.15)) + .wthd 표면 리프트 + 알약형 카운트 배지로 빈 워크트리(.empty)와 뚜렷이 구분됩니다."
    }
  ];

  var WORKSPACE = {
    name: "devenv",
    path: "D:\\Workspace\\Repos\\devenv",
    liveCount: 6,
    worktrees: [
      {
        id: "wt-develop",
        branch: "develop",
        root: true,
        folder: "루트",
        empty: false,
        defaultCollapsed: false,
        sessions: [
          { id: "s-main", harness: "agy", qdot: true, label: "메인", act: "도구 실행", subagents: 0, stopped: false },
          { id: "s-discuss", harness: "agy", qdot: true, label: "논의", act: "", subagents: 1, stopped: false },
          { id: "s-idea", harness: "agy", qdot: true, label: "아이디어", act: "작업 중", subagents: 0, stopped: false },
          { id: "s-extend", harness: "agy", qdot: true, label: "확장", act: "중단됨", subagents: 0, stopped: true }
        ]
      },
      {
        id: "wt-feat",
        branch: "feat/rail-toggle",
        root: false,
        folder: "rail-ui",
        empty: false,
        defaultCollapsed: true,
        sessions: [
          { id: "s-impl", harness: "claude", qdot: true, label: "구현", act: "작업 중", subagents: 0, stopped: false },
          { id: "s-review", harness: "agy", qdot: false, label: "리뷰", act: "대기", subagents: 0, stopped: false }
        ]
      },
      {
        id: "wt-empty",
        branch: "chore/docs",
        root: false,
        folder: "docs-wt",
        empty: true,
        defaultCollapsed: false,
        sessions: []
      }
    ],
    rejectedCount: 1
  };

  function makeInitialState() {
    var collapsed = {};
    var curSessionByOpt = {};
    OPTIONS.forEach(function (opt) {
      collapsed[opt.id] = {
        "wt-develop": false,
        "wt-feat": true
      };
      curSessionByOpt[opt.id] = "s-discuss";
    });
    return {
      hoverLocked: false,
      curInCollapsed: false,
      attnInCollapsed: true,
      collapsed: collapsed,
      curSessionByOpt: curSessionByOpt,
      lastEvent: {
        a: { text: "대기 중 · 거터/헤더 클릭 테스트", kind: "" },
        b: { text: "대기 중 · 거터/헤더 클릭 테스트", kind: "" },
        c: { text: "대기 중 · 트리선 호버·클릭 테스트", kind: "" },
        d: { text: "대기 중 · 거터/헤더 클릭 테스트", kind: "" }
      }
    };
  }

  var state = makeInitialState();

  function esc(str) {
    return String(str)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function svgIcon(id, cls) {
    return '<svg class="i' + (cls ? " " + cls : "") + '" aria-hidden="true"><use href="#' + id + '"/></svg>';
  }

  function getSessionQdot(wt, sess) {
    if (wt.id === "wt-feat" && sess.id === "s-impl") {
      return state.attnInCollapsed;
    }
    return sess.qdot;
  }

  function computeWorktreeMeta(optId, wt) {
    var curId = state.curSessionByOpt[optId];
    var hasCur = false;
    var hasAttn = false;
    var subagentTotal = 0;
    var hasRunning = false;

    wt.sessions.forEach(function (sess) {
      if (sess.id === curId) hasCur = true;
      if (getSessionQdot(wt, sess)) hasAttn = true;
      if (sess.subagents > 0) subagentTotal += sess.subagents;
      if (!sess.stopped && (sess.act === "도구 실행" || sess.act === "작업 중" || sess.subagents > 0)) {
        hasRunning = true;
      }
    });

    return {
      count: wt.sessions.length,
      hasCur: hasCur,
      hasAttn: hasAttn,
      subagentTotal: subagentTotal,
      hasRunning: hasRunning
    };
  }

  function renderSessionRow(optId, wt, sess) {
    var isCur = state.curSessionByOpt[optId] === sess.id;
    var hasQdot = getSessionQdot(wt, sess);
    var rowCls = "rs" + (isCur ? " cur" : "") + (sess.stopped ? " stopped" : "");

    var statusHtml = "";
    if (sess.stopped) {
      statusHtml = '<span class="rstate">' + esc(sess.act) + "</span>";
    } else if (sess.act) {
      statusHtml = '<span class="ract">' + esc(sess.act) + "</span>";
    }

    var sbnHtml = "";
    if (sess.subagents > 0) {
      sbnHtml =
        '<span class="sbn" title="서브에이전트 ' + sess.subagents + '개">' +
          svgIcon("i-robot") +
          '<span class="d-sbn-sub">×' + sess.subagents + "</span>" +
        "</span>";
    }

    return (
      '<div class="' + rowCls + '" data-sid="' + esc(sess.id) + '" role="button" tabindex="0" aria-label="세션 ' + esc(sess.label) + ' 선택">' +
        '<span class="drgrip" aria-hidden="true">' + svgIcon("i-grip") + "</span>" +
        '<div class="drbody">' +
          '<div class="s1">' +
            '<span class="rl">' +
              '<span class="hiw">' +
                '<span class="hb" data-h="' + esc(sess.harness) + '"></span>' +
                (hasQdot ? '<span class="qdot" title="대기 알림"></span>' : "") +
              "</span>" +
              '<span class="rid">' + esc(sess.label) + "</span>" +
              sbnHtml +
            "</span>" +
            '<span class="drtail">' + statusHtml + "</span>" +
          "</div>" +
        "</div>" +
      "</div>"
    );
  }

  function renderWorktree(optId, wt) {
    var isCollapsed = !wt.empty && !!state.collapsed[optId][wt.id];
    var meta = computeWorktreeMeta(optId, wt);

    var rwtCls = "rwt" +
      (wt.empty ? " empty" : "") +
      (isCollapsed ? " is-collapsed" : "") +
      (meta.hasCur ? " has-cur" : "");

    var toggleBtn = wt.empty
      ? ""
      : '<button type="button" class="wthd-tog" aria-expanded="' + (!isCollapsed) + '" aria-label="' + esc(wt.branch) + ' 세션 목록 ' + (isCollapsed ? "펼치기" : "접기") + '" title="' + (isCollapsed ? "펼치기" : "접기") + '">' +
          svgIcon("i-chev") +
        "</button>";

    var inlineCnt = wt.empty ? "" : '<span class="wt-inline-cnt">' + meta.count + "</span>";
    var pillCnt = wt.empty ? "" : '<span class="wt-pill-cnt" title="세션 ' + meta.count + '개">' + meta.count + "</span>";

    var rollupHtml = "";
    if (!wt.empty) {
      rollupHtml =
        '<span class="wt-rollup" aria-label="접힌 세션 요약">' +
          '<span class="wt-rollup-cnt">' + meta.count + "</span>" +
          (meta.hasRunning && !meta.hasAttn && meta.subagentTotal === 0 ? '<span class="wt-rollup-run" title="작업 중"></span>' : "") +
          (meta.hasAttn ? '<span class="wt-rollup-dot" title="대기 알림 있음"></span>' : "") +
          (meta.subagentTotal > 0 ? '<span class="wt-rollup-sbn" title="서브에이전트 ' + meta.subagentTotal + '개">' + svgIcon("i-robot") + meta.subagentTotal + "</span>" : "") +
        "</span>";
    }

    var actsHtml =
      '<span class="wthd-acts">' +
        '<button type="button" class="wthd-act" data-act="new" title="새 세션" aria-label="새 세션">' + svgIcon("i-plus") + "</button>" +
        '<button type="button" class="wthd-act" data-act="gear" title="워크트리 설정" aria-label="워크트리 설정">' + svgIcon("i-gear") + "</button>" +
        '<button type="button" class="wthd-act" data-act="parallel" title="병렬 워크트리 모드" aria-label="병렬 워크트리 모드">' + svgIcon("i-parallel") + "</button>" +
      "</span>";

    var sessionsHtml = "";
    if (!wt.empty) {
      var rows = wt.sessions.map(function (s) { return renderSessionRow(optId, wt, s); }).join("");
      sessionsHtml =
        '<div class="rsessions">' +
          '<button type="button" class="tree-hit" aria-label="' + esc(wt.branch) + ' 트리선 클릭으로 접기" title="클릭하여 브랜치 접기"></button>' +
          rows +
        "</div>";
    }

    return (
      '<div class="' + rwtCls + '" data-wt="' + esc(wt.id) + '">' +
        '<div class="wthd" tabindex="0" role="link" title="' + esc(wt.branch + " · " + wt.folder) + '">' +
          toggleBtn +
          svgIcon("i-branch") +
          '<span class="wt-label">' +
            '<span class="br">' + esc(wt.branch) + "</span>" +
            (wt.root ? '<span class="wtroot" title="루트 저장소">' + svgIcon("i-repo") + "</span>" : "") +
            '<span class="wf">· ' + esc(wt.folder) + "</span>" +
            inlineCnt +
          "</span>" +
          rollupHtml +
          pillCnt +
          actsHtml +
        "</div>" +
        sessionsHtml +
      "</div>"
    );
  }

  function renderOptionCard(opt) {
    var worktreesHtml = WORKSPACE.worktrees.map(function (wt) {
      return renderWorktree(opt.id, wt);
    }).join("");

    var devCollapsed = state.collapsed[opt.id]["wt-develop"];
    var featCollapsed = state.collapsed[opt.id]["wt-feat"];
    var stateSummary =
      "develop: " + (devCollapsed ? "접힘(4)" : "펼침(4)") +
      " · feat/rail-toggle: " + (featCollapsed ? "접힘(2)" : "펼침(2)");

    var ev = state.lastEvent[opt.id];
    var cueHtml = opt.cue ? '<span class="opt-cue-badge">' + esc(opt.cue) + "</span>" : "";

    return (
      '<article class="opt-card" data-opt="' + esc(opt.id) + '">' +
        '<div class="opt-head">' +
          '<div class="opt-title-row">' +
            '<span class="opt-tag">' + esc(opt.tag) + "</span>" +
            '<h2 class="opt-title">' + esc(opt.title) + "</h2>" +
            cueHtml +
          "</div>" +
          '<p class="opt-desc">' + esc(opt.desc) + "</p>" +
        "</div>" +
        '<div class="rail-stage">' +
          '<aside class="rail" aria-label="' + esc(opt.tag) + ' 세션 레일 미리보기">' +
            '<div class="rhd">' +
              '<b class="rtitle">세션</b>' +
              '<span class="rsp"></span>' +
              '<span class="chip">실행 중 ' + WORKSPACE.liveCount + "</span>" +
              '<button type="button" class="rref" title="새로고침" aria-label="새로고침">' + svgIcon("i-refresh") + "</button>" +
            "</div>" +
            '<div class="rlist">' +
              '<section class="rws">' +
                '<div class="wsbar">' +
                  '<button type="button" class="wstog" aria-expanded="true" title="' + esc(WORKSPACE.path) + '">' +
                    '<span class="wsi">' + svgIcon("i-repo") + "</span>" +
                    '<span class="nm">' + esc(WORKSPACE.name) + "</span>" +
                    '<span class="pp">' + esc(WORKSPACE.path) + "</span>" +
                  "</button>" +
                  '<span class="ct" title="실행 중 세션">' + WORKSPACE.liveCount + "</span>" +
                "</div>" +
                '<div class="wsbody">' +
                  worktreesHtml +
                  '<details class="rrej">' +
                    "<summary>" +
                      svgIcon("i-x") +
                      '<span class="fl">거부된 워크트리 <b class="d-n">' + WORKSPACE.rejectedCount + "</b></span>" +
                    "</summary>" +
                  "</details>" +
                "</div>" +
              "</section>" +
            "</div>" +
          "</aside>" +
        "</div>" +
        '<div class="opt-foot">' +
          '<span class="opt-state-summary">' + esc(stateSummary) + "</span>" +
          '<span class="opt-event-pill ' + esc(ev.kind) + '">' + esc(ev.text) + "</span>" +
        "</div>" +
      "</article>"
    );
  }

  function render() {
    var grid = document.getElementById("options-grid");
    grid.classList.toggle("preview-hover", state.hoverLocked);
    grid.innerHTML = OPTIONS.map(renderOptionCard).join("");

    var realBtn = document.getElementById("btn-mode-real");
    var lockBtn = document.getElementById("btn-mode-hover-lock");
    realBtn.classList.toggle("is-active", !state.hoverLocked);
    realBtn.setAttribute("aria-pressed", String(!state.hoverLocked));
    lockBtn.classList.toggle("is-active", state.hoverLocked);
    lockBtn.setAttribute("aria-pressed", String(state.hoverLocked));

    document.getElementById("chk-cur-in-collapsed").checked = state.curInCollapsed;
    document.getElementById("chk-attn-in-collapsed").checked = state.attnInCollapsed;
  }

  function toggleWorktree(optId, wtId, sourceLabel) {
    if (wtId === "wt-empty") return;
    var next = !state.collapsed[optId][wtId];
    state.collapsed[optId][wtId] = next;
    state.lastEvent[optId] = {
      text: sourceLabel + " → " + (next ? "접힘" : "펼침") + " (이동 안 함)",
      kind: "is-tog"
    };
    render();
  }

  function setupEvents() {
    var grid = document.getElementById("options-grid");

    grid.addEventListener("click", function (e) {
      var card = e.target.closest(".opt-card");
      if (!card) return;
      var optId = card.getAttribute("data-opt");

      var togBtn = e.target.closest(".wthd-tog");
      if (togBtn) {
        e.stopPropagation();
        var rwt = togBtn.closest(".rwt");
        toggleWorktree(optId, rwt.getAttribute("data-wt"), "거터 토글 클릭");
        return;
      }

      var treeHit = e.target.closest(".tree-hit");
      if (treeHit) {
        e.stopPropagation();
        var rwtTree = treeHit.closest(".rwt");
        toggleWorktree(optId, rwtTree.getAttribute("data-wt"), "세로 트리선 클릭");
        return;
      }

      var actBtn = e.target.closest(".wthd-act");
      if (actBtn) {
        e.stopPropagation();
        var actName = actBtn.getAttribute("title") || "액션";
        state.lastEvent[optId] = {
          text: "우측 버튼(" + actName + ") 클릭",
          kind: ""
        };
        render();
        return;
      }

      var wthd = e.target.closest(".wthd");
      if (wthd) {
        var wtId = wthd.closest(".rwt").getAttribute("data-wt");
        var branchName = wtId === "wt-develop" ? "develop" : wtId === "wt-feat" ? "feat/rail-toggle" : "chore/docs";
        state.lastEvent[optId] = {
          text: branchName + " 헤더 클릭 → 워크트리 페이지 이동",
          kind: "is-nav"
        };
        render();
        return;
      }

      var rs = e.target.closest(".rs");
      if (rs) {
        var sid = rs.getAttribute("data-sid");
        state.curSessionByOpt[optId] = sid;
        state.lastEvent[optId] = {
          text: "현재 세션(.cur) 전환",
          kind: "is-nav"
        };
        render();
      }
    });

    grid.addEventListener("keydown", function (e) {
      if (e.key !== "Enter" && e.key !== " ") return;
      var rs = e.target.closest(".rs");
      if (rs && e.target === rs) {
        e.preventDefault();
        rs.click();
        return;
      }
      var wthd = e.target.closest(".wthd");
      if (wthd && e.target === wthd) {
        e.preventDefault();
        wthd.click();
      }
    });

    /* JS hover sync fallback for Option C tree line */
    grid.addEventListener("mouseover", function (e) {
      var hit = e.target.closest(".tree-hit");
      if (!hit) return;
      var rwt = hit.closest(".rwt");
      if (rwt) rwt.classList.add("is-tree-hover");
    });

    grid.addEventListener("mouseout", function (e) {
      var hit = e.target.closest(".tree-hit");
      if (!hit) return;
      var rwt = hit.closest(".rwt");
      if (rwt) rwt.classList.remove("is-tree-hover");
    });

    document.getElementById("btn-mode-real").addEventListener("click", function () {
      state.hoverLocked = false;
      render();
    });

    document.getElementById("btn-mode-hover-lock").addEventListener("click", function () {
      state.hoverLocked = true;
      render();
    });

    document.getElementById("btn-collapse-all").addEventListener("click", function () {
      OPTIONS.forEach(function (opt) {
        state.collapsed[opt.id]["wt-develop"] = true;
        state.collapsed[opt.id]["wt-feat"] = true;
        state.lastEvent[opt.id] = { text: "전체 워크트리 접기", kind: "is-tog" };
      });
      render();
    });

    document.getElementById("btn-expand-all").addEventListener("click", function () {
      OPTIONS.forEach(function (opt) {
        state.collapsed[opt.id]["wt-develop"] = false;
        state.collapsed[opt.id]["wt-feat"] = false;
        state.lastEvent[opt.id] = { text: "전체 워크트리 펼치기", kind: "is-tog" };
      });
      render();
    });

    document.getElementById("btn-reset").addEventListener("click", function () {
      state = makeInitialState();
      render();
    });

    document.getElementById("chk-cur-in-collapsed").addEventListener("change", function (e) {
      state.curInCollapsed = !!e.target.checked;
      OPTIONS.forEach(function (opt) {
        if (state.curInCollapsed) {
          state.curSessionByOpt[opt.id] = "s-impl";
          state.collapsed[opt.id]["wt-feat"] = true;
          state.lastEvent[opt.id] = { text: "접힌 브랜치로 .cur 이동", kind: "is-nav" };
        } else {
          state.curSessionByOpt[opt.id] = "s-discuss";
          state.lastEvent[opt.id] = { text: "기본 .cur(논의) 복원", kind: "" };
        }
      });
      render();
    });

    document.getElementById("chk-attn-in-collapsed").addEventListener("change", function (e) {
      state.attnInCollapsed = !!e.target.checked;
      OPTIONS.forEach(function (opt) {
        state.lastEvent[opt.id] = {
          text: state.attnInCollapsed ? "접힌 브랜치 대기 알림(?) 켜짐" : "접힌 브랜치 대기 알림(?) 꺼짐",
          kind: ""
        };
      });
      render();
    });
  }

  setupEvents();
  render();
})();
