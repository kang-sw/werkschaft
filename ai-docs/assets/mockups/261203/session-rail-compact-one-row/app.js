(function () {
  "use strict";

  const VARIANT_META = {
    before: {
      id: "before",
      name: "현행 (Before)",
      tag: "전체 2행",
      tagClass: "before",
      desc: "자식 없는 세션도 .drmsg 2행이 남아 세로 밀도가 낮고, 부모 2행은 왼쪽에 ▾ 👤 N만 있어 여백이 큽니다.",
      sample: "▾ 👤 6 ₂   <ws:wref topic=\"...\""
    },
    A: {
      id: "A",
      name: "안 A · 텍스트 점 구분",
      tag: "Quiet Text",
      tagClass: "",
      desc: "점(·) 구분 텍스트로 실행·휴지·총 서브에이전트 수를 읽히기 쉽게 나열합니다. 실행 수만 은은한 틴트를 씁니다.",
      sample: "▾ 6 · 실행 2 · 휴지 4 · 총 14"
    },
    B: {
      id: "B",
      name: "안 B · 마이크로 도트 토큰",
      tag: "Compact Dots",
      tagClass: "",
      desc: "기존 ▾ 👤 6 뒤에 5.5px 상태 점(● 실행 / ○ 휴지 / ? 승인)과 로봇 아이콘으로 한국어 반복 없이 압축합니다.",
      sample: "▾ 👤 6   ● 2  ○ 4  🤖 14"
    },
    C: {
      id: "C",
      name: "안 C · 비율 / 활성 중심",
      tag: "Active-First",
      tagClass: "",
      desc: "접기 토글 바로 뒤에 실행 비율(2/6)을 먼저 배치해 현재 가동 여부와 누적 서브에이전트 규모를 즉시 판별합니다.",
      sample: "▾ 실행 2/6 · 누적 14"
    },
    D: {
      id: "D",
      name: "안 D · 좌우 밸런스 정렬",
      tag: "Balanced",
      tagClass: "rec",
      desc: "왼쪽은 기존 ▾ 👤 6 토글을 유지하고, 오른쪽 상태 요약을 Row 1 시간 열에 맞춰 배치해 좌측 쏠림을 해소합니다.",
      sample: "▾ 👤 6          실행 2 · 휴지 4"
    }
  };

  const RAIL_DATA = {
    workspace: "devenv",
    workspacePath: "D:/Workspace/Repos/devenv",
    liveCount: 16,
    worktrees: [
      {
        branch: "develop",
        folderLabel: "루트",
        changes: "±14",
        sessions: [
          {
            id: "main",
            label: "메인",
            harness: "agy",
            hosted: true,
            current: true,
            time: "방금",
            legacyMsg: "<ws:wref topic=\"rail-density-audit\"/> 2행 압축 검토",
            defaultCollapsed: false,
            stats: { total: 6, running: 2, idle: 4, approval: 0, subagents: 14 },
            children: [
              { id: "c1", label: "설계-워커", harness: "claude", working: true, subagents: 4, time: "12초" },
              { id: "c2", label: "코드-리뷰", harness: "codex", working: true, branchTag: "impl/rail", subagents: 4, time: "34초" },
              { id: "c3", label: "문서-검토", harness: "agy", time: "3분" },
              { id: "c4", label: "테스트-분석", harness: "pi-rpc", time: "7분" },
              { id: "c5", label: "패키징-확인", harness: "codex", time: "12분" },
              { id: "c6", label: "릴리즈-노트", harness: "claude", time: "18분" }
            ]
          },
          {
            id: "refactor",
            label: "리팩터링",
            harness: "claude",
            hosted: true,
            time: "9분",
            legacyMsg: "패널 상태 분리 후 단위 테스트 정리 완료",
            defaultCollapsed: false,
            stats: { total: 3, running: 0, idle: 3, approval: 0, subagents: 5 },
            children: [
              { id: "r1", label: "타입-정리", harness: "claude", time: "9분" },
              { id: "r2", label: "모듈-분리", harness: "codex", time: "14분" },
              { id: "r3", label: "회귀-검증", harness: "agy", time: "22분" }
            ]
          },
          {
            id: "deploy",
            label: "배포-파이프라인",
            harness: "codex",
            hosted: true,
            time: "방금",
            legacyMsg: "승인 대기: git push origin develop",
            defaultCollapsed: true,
            stats: { total: 2, running: 1, idle: 0, approval: 1, subagents: 4 },
            children: [
              { id: "d1", label: "빌드-검증", harness: "codex", working: true, subagents: 2, time: "19초" },
              { id: "d2", label: "태그-푸시", harness: "claude", approval: true, time: "1분" }
            ]
          }
        ]
      },
      {
        branch: "track/ws-ext",
        folderLabel: "261201-1...",
        changes: "",
        sessions: [
          {
            id: "discuss",
            label: "논의",
            harness: "agy",
            hosted: true,
            qdot: true,
            time: "1분",
            legacyMsg: "<ws:wref topic=\"user-alarm-and-call-user\" panel..."
          },
          {
            id: "extend",
            label: "확장",
            harness: "agy",
            hosted: true,
            qdot: true,
            time: "2분",
            legacyMsg: "<ws:wref topic=\"chat-adapter\"/> 보드에 `261201..."
          },
          {
            id: "term-build",
            label: "터미널 · 빌드",
            harness: "codex",
            hosted: false,
            time: "6분",
            legacyMsg: "go test ./internal/wsdashboard -run TestRail..."
          },
          {
            id: "issue-check",
            label: "이슈-점검",
            harness: "pi-rpc",
            hosted: false,
            stopped: true,
            time: "24분",
            legacyMsg: "남은 작업 없음 · 대기 중"
          }
        ]
      }
    ]
  };

  const state = {
    view: "all",          // "all" | "before"
    compareVariant: "D",  // "A" | "B" | "C" | "D"
    kidViewMode: "expanded", // "expanded" | "collapsed"
    hoverPreview: true,
    collapsed: {
      main: false,
      refactor: false,
      deploy: true
    }
  };

  function svgIcon(name, extraClass) {
    const cls = extraClass ? "i " + extraClass : "i";
    return '<svg class="' + cls + '" aria-hidden="true"><use href="#i-' + name + '"/></svg>';
  }

  function esc(str) {
    return String(str)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function renderMeta(variantId, sess, isCollapsed) {
    const st = sess.stats;
    const chev = svgIcon("chev");
    const person = svgIcon("person");
    const robot = svgIcon("robot");
    const expandedAttr = isCollapsed ? "false" : "true";
    const titleTip = "자식 " + st.total + "개 · 실행 " + st.running + " · 휴지 " + st.idle +
      (st.approval ? " · 승인 대기 " + st.approval : "") + " · 총 서브에이전트 " + st.subagents;

    if (variantId === "before") {
      return (
        '<div class="drmeta">' +
          '<button type="button" class="kidtog" data-toggle-kid="' + sess.id + '" aria-expanded="' + expandedAttr + '" title="' + esc(titleTip) + '">' +
            chev + person + '<span class="kn">' + st.total + '</span>' +
          '</button>' +
          (st.running > 0 ? '<sub class="drkwork" title="실행 중 ' + st.running + '">' + st.running + '</sub>' : '') +
          '<a class="drmsg" href="#' + sess.id + '" tabindex="-1"><span class="s2">' + esc(sess.legacyMsg || "") + '</span></a>' +
        '</div>'
      );
    }

    if (variantId === "A") {
      const parts = [];
      if (st.running > 0) parts.push('<span class="meta-run">실행 ' + st.running + '</span>');
      if (st.approval > 0) parts.push('<span class="meta-perm">승인 ' + st.approval + '</span>');
      if (st.idle > 0) {
        parts.push('<span class="meta-idle">' + (st.running === 0 && st.approval === 0 ? "전원 휴지" : "휴지 " + st.idle) + '</span>');
      }
      parts.push('<span class="meta-sub">총 ' + st.subagents + '</span>');
      return (
        '<div class="drmeta" title="' + esc(titleTip) + '">' +
          '<button type="button" class="kidtog" data-toggle-kid="' + sess.id + '" aria-expanded="' + expandedAttr + '">' +
            chev + '<span class="kn">' + st.total + '</span>' +
          '</button>' +
          '<span class="meta-seq">' +
            '<span class="meta-sep">·</span>' +
            parts.join('<span class="meta-sep">·</span>') +
          '</span>' +
        '</div>'
      );
    }

    if (variantId === "B") {
      const tokens = [];
      if (st.running > 0) {
        tokens.push('<span class="b-tok run" title="실행 중 ' + st.running + '"><i class="b-dot run" aria-hidden="true"></i>' + st.running + '</span>');
      }
      if (st.approval > 0) {
        tokens.push('<span class="b-tok perm" title="승인 대기 ' + st.approval + '"><i class="b-dot perm" aria-hidden="true"></i>' + st.approval + '</span>');
      }
      if (st.idle > 0) {
        tokens.push('<span class="b-tok idle" title="휴지 ' + st.idle + '"><i class="b-dot idle" aria-hidden="true"></i>' + st.idle + '</span>');
      }
      tokens.push('<span class="b-tok sub" title="총 서브에이전트 ' + st.subagents + '">' + robot + st.subagents + '</span>');
      return (
        '<div class="drmeta" title="' + esc(titleTip) + '">' +
          '<button type="button" class="kidtog" data-toggle-kid="' + sess.id + '" aria-expanded="' + expandedAttr + '">' +
            chev + person + '<span class="kn">' + st.total + '</span>' +
          '</button>' +
          '<span class="b-tokens">' + tokens.join("") + '</span>' +
        '</div>'
      );
    }

    if (variantId === "C") {
      let leadText = "";
      if (st.running > 0) {
        leadText = '<span class="meta-run">실행 ' + st.running + '</span><span class="c-ratio-denom">/' + st.total + '</span>';
      } else {
        leadText = '<span class="meta-idle">전원 휴지 (' + st.total + ')</span>';
      }
      const tail = [];
      if (st.approval > 0) tail.push('<span class="meta-perm">승인 ' + st.approval + '</span>');
      tail.push('<span class="meta-sub">누적 ' + st.subagents + '</span>');
      return (
        '<div class="drmeta" title="' + esc(titleTip) + '">' +
          '<button type="button" class="kidtog" data-toggle-kid="' + sess.id + '" aria-expanded="' + expandedAttr + '">' +
            chev + '<span class="meta-seq">' + leadText + '</span>' +
          '</button>' +
          '<span class="meta-seq">' +
            '<span class="meta-sep">·</span>' +
            tail.join('<span class="meta-sep">·</span>') +
          '</span>' +
        '</div>'
      );
    }

    // Variant D: Left toggle (▾ 👤 N) + right-aligned quiet status
    const rightParts = [];
    if (st.running > 0) rightParts.push('<span class="meta-run">실행 ' + st.running + '</span>');
    if (st.approval > 0) rightParts.push('<span class="meta-perm">승인 ' + st.approval + '</span>');
    if (st.idle > 0) {
      rightParts.push('<span class="meta-idle">' + (st.running === 0 && st.approval === 0 ? "전원 휴지" : "휴지 " + st.idle) + '</span>');
    }
    return (
      '<div class="drmeta" title="' + esc(titleTip) + '">' +
        '<button type="button" class="kidtog" data-toggle-kid="' + sess.id + '" aria-expanded="' + expandedAttr + '">' +
          chev + person + '<span class="kn">' + st.total + '</span>' +
        '</button>' +
        '<span class="meta-seq d-right">' + rightParts.join('<span class="meta-sep">·</span>') + '</span>' +
      '</div>'
    );
  }

  function renderSessionRow(variantId, sess, isChild) {
    const hasKids = Array.isArray(sess.children) && sess.children.length > 0;
    const isCollapsed = hasKids && !!state.collapsed[sess.id];
    const showLegacyMsg = variantId === "before" && !isChild && !hasKids && sess.legacyMsg;
    const isHoverDemo = !isChild && sess.id === "main" && state.hoverPreview;

    const rowClasses = ["rs"];
    if (sess.current) rowClasses.push("cur");
    if (sess.hosted) rowClasses.push("hosted-row");
    if (sess.stopped) rowClasses.push("stopped");
    if (isCollapsed) rowClasses.push("kcol");
    if (isHoverDemo) rowClasses.push("demo-hover");

    const hbClasses = ["hb"];
    if (isChild) hbClasses.push("sm");
    if (sess.approval) hbClasses.push("perm");

    const kidWorking = hasKids && sess.stats.running > 0;
    const kidApprovals = hasKids && sess.stats.approval > 0 ? sess.stats.approval : 0;

    let html = '<div class="' + rowClasses.join(" ") + '"' + (hasKids ? ' data-kids="1"' : '') + '>';
    html += '<span class="drgrip" aria-hidden="true">' + svgIcon("grip") + '</span>';
    html += '<div class="drbody"><div class="s1">';
    html += '<a class="rl" href="#' + sess.id + '" onclick="return false;">';
    html += '<span class="hiw">';
    html += '<span class="' + hbClasses.join(" ") + '" data-h="' + sess.harness + '">';
    if (sess.working && !sess.approval) html += '<span class="hbr"></span>';
    if (kidWorking) html += '<span class="hbr kidorb"></span>';
    html += '</span>';
    if (sess.qdot) html += '<span class="qdot" title="답변 대기 질문"></span>';
    if (sess.subagents) html += '<span class="sbn" title="서브에이전트 ' + sess.subagents + '">' + svgIcon("robot") + '</span>';
    html += '</span>';
    html += '<span class="rid lbl">' + esc(sess.label) + '</span>';
    if (sess.hosted) html += '<span class="hosted" title="대시보드 호스팅 세션">' + svgIcon("hosted") + '</span>';
    if (sess.branchTag) html += '<span class="rbt">' + svgIcon("branch") + '<span>' + esc(sess.branchTag) + '</span></span>';
    html += '</a>';

    html += '<a class="drtail" href="#' + sess.id + '" tabindex="-1" onclick="return false;">';
    if (sess.approval) {
      html += '<span class="chip perm" title="도구 실행 승인 대기">' + svgIcon("lock") + '승인</span>';
    }
    if (kidApprovals > 0) {
      html += '<span class="chip perm kap" title="자식 세션 승인 대기 ' + kidApprovals + '">?</span>';
    }
    html += '<span class="drslot"><time class="when">' + esc(sess.time) + '</time></span>';
    html += '</a>';

    html += '<button type="button" class="r-config-gear" title="세션 설정" aria-label="세션 설정">' + svgIcon("gear") + '</button>';
    html += '<span class="dracts">';
    if (!sess.stopped) html += '<button type="button" class="rc-rail-more" title="더 보기">⋯</button>';
    html += '<button type="button" class="drren" title="이름 바꾸기">' + svgIcon("pencil") + '</button>';
    html += '<button type="button" class="drcopy" title="메시지 주소 복사">' + svgIcon("copy") + '</button>';
    if (sess.hosted) {
      html += '<button type="button" class="drstop d-stop-unsafe" title="세션 중지">' + svgIcon("stop") + '</button>';
    }
    html += '</span>';
    html += '</div>'; // .s1

    if (hasKids) {
      html += renderMeta(variantId, sess, isCollapsed);
    } else if (showLegacyMsg) {
      html += '<a class="drmsg" href="#' + sess.id + '" tabindex="-1" onclick="return false;"><span class="s2">' + esc(sess.legacyMsg) + '</span></a>';
    }

    html += '</div></div>'; // .drbody, .rs

    if (hasKids) {
      html += '<div class="rkids">';
      for (let i = 0; i < sess.children.length; i++) {
        html += renderSessionRow(variantId, sess.children[i], true);
      }
      html += '</div>';
    }

    return html;
  }

  function renderRail(variantId) {
    let html = '<aside class="rail" data-variant="' + variantId + '" aria-label="' + esc(VARIANT_META[variantId].name) + '">';
    html += '<div class="rhd">' +
      '<b class="rtitle">세션</b>' +
      '<button type="button" class="radd" title="작업공간 추가">' + svgIcon("plus") + '</button>' +
      '<span class="rsp"></span>' +
      '<span class="chip" title="실행 중인 세션">' + RAIL_DATA.liveCount + ' 활성</span>' +
      '<span class="chip perm" title="승인 대기">' + svgIcon("lock") + '1</span>' +
      '<button type="button" class="rref" title="유휴 세션 정리">' + svgIcon("moon") + '</button>' +
      '<button type="button" class="rref" title="새로고침">' + svgIcon("reload") + '</button>' +
      '</div>';

    html += '<div class="rlist"><section class="rws">';
    html += '<div class="wsbar">' +
      '<button type="button" class="wstog" aria-expanded="true">' +
        '<span class="wsi">' + svgIcon("repo") + '</span>' +
        '<span class="nm">' + esc(RAIL_DATA.workspace) + '</span>' +
        '<span class="pp">' + esc(RAIL_DATA.workspacePath) + '</span>' +
      '</button>' +
      '<span class="ct">' + RAIL_DATA.liveCount + '</span>' +
      '</div>';

    html += '<div class="wsbody">';
    for (let w = 0; w < RAIL_DATA.worktrees.length; w++) {
      const wt = RAIL_DATA.worktrees[w];
      html += '<div class="rwt">';
      html += '<div class="wthd">' +
        svgIcon("branch") +
        '<span class="wt-label">' +
          '<span class="br">' + esc(wt.branch) + '</span>' +
          '<span class="wf">· ' + esc(wt.folderLabel) + '</span>' +
        '</span>' +
        (wt.changes ? '<span class="gs">' + esc(wt.changes) + '</span>' : '') +
        '</div>';
      html += '<div class="rsessions">';
      for (let s = 0; s < wt.sessions.length; s++) {
        html += renderSessionRow(variantId, wt.sessions[s], false);
      }
      html += '</div></div>';
    }
    html += '</div></section></div></aside>';
    return html;
  }

  function renderColumn(variantId) {
    const meta = VARIANT_META[variantId];
    return (
      '<section class="variant-col" data-col="' + variantId + '">' +
        '<header class="variant-head">' +
          '<div class="variant-head-top">' +
            '<span class="variant-name">' + esc(meta.name) + '</span>' +
            '<span class="variant-tag ' + meta.tagClass + '">' + esc(meta.tag) + '</span>' +
          '</div>' +
          '<p class="variant-desc">' + esc(meta.desc) + '</p>' +
          '<div class="variant-sample">' + esc(meta.sample) + '</div>' +
        '</header>' +
        '<div class="rail-frame">' + renderRail(variantId) + '</div>' +
        '<div class="rail-metric" data-metric="' + variantId + '"></div>' +
      '</section>'
    );
  }

  function updateVisibilityAndMetrics() {
    const page = document.getElementById("cmp-page");
    page.setAttribute("data-view", state.view);

    const cols = document.querySelectorAll(".variant-col");
    for (let i = 0; i < cols.length; i++) {
      const id = cols[i].getAttribute("data-col");
      if (state.view === "all") {
        cols[i].hidden = id === "before";
      } else {
        cols[i].hidden = id !== "before" && id !== state.compareVariant;
      }
    }

    // Measure actual rendered heights to show density savings
    const beforeRail = document.querySelector('.variant-col[data-col="before"] .rail');
    let beforeH = 0;
    if (beforeRail) {
      const wasHidden = beforeRail.closest(".variant-col").hidden;
      if (wasHidden) {
        beforeRail.closest(".variant-col").hidden = false;
        beforeH = Math.round(beforeRail.getBoundingClientRect().height);
        beforeRail.closest(".variant-col").hidden = true;
      } else {
        beforeH = Math.round(beforeRail.getBoundingClientRect().height);
      }
    }

    const activeIds = ["before", "A", "B", "C", "D"];
    for (let i = 0; i < activeIds.length; i++) {
      const id = activeIds[i];
      const rail = document.querySelector('.variant-col[data-col="' + id + '"] .rail');
      const metric = document.querySelector('[data-metric="' + id + '"]');
      if (!rail || !metric || rail.closest(".variant-col").hidden) continue;
      const h = Math.round(rail.getBoundingClientRect().height);
      if (id === "before") {
        metric.innerHTML = '<span>총 레일 높이</span><strong>' + h + 'px</strong>';
      } else {
        const diff = beforeH - h;
        const pct = beforeH > 0 ? Math.round((diff / beforeH) * 100) : 0;
        metric.innerHTML =
          '<span>높이 <strong>' + h + 'px</strong></span>' +
          '<span class="save">현행 대비 -' + diff + 'px (-' + pct + '%)</span>';
      }
    }

    const beforeStat = document.getElementById("before-stat");
    if (beforeStat) {
      const compRail = document.querySelector('.variant-col[data-col="' + state.compareVariant + '"] .rail');
      const compH = compRail ? Math.round(compRail.getBoundingClientRect().height) : 0;
      const saved = Math.max(0, beforeH - compH);
      beforeStat.innerHTML = '자식 없는 4개 세션 1행 압축 · 세로 <b>-' + saved + 'px</b> 절약';
    }
  }

  function renderAll() {
    const grid = document.getElementById("cmp-grid");
    grid.innerHTML = ["before", "A", "B", "C", "D"].map(renderColumn).join("");
    updateVisibilityAndMetrics();
  }

  function syncStateButtons() {
    const viewBtns = document.querySelectorAll("[data-set-view]");
    for (let i = 0; i < viewBtns.length; i++) {
      viewBtns[i].setAttribute("aria-pressed", viewBtns[i].getAttribute("data-set-view") === state.view ? "true" : "false");
    }

    const compBtns = document.querySelectorAll("[data-set-compare]");
    for (let i = 0; i < compBtns.length; i++) {
      compBtns[i].setAttribute("aria-pressed", compBtns[i].getAttribute("data-set-compare") === state.compareVariant ? "true" : "false");
    }

    const allCollapsed = state.collapsed.main && state.collapsed.refactor && state.collapsed.deploy;
    const expandBtn = document.getElementById("btn-expand-all");
    const collapseBtn = document.getElementById("btn-collapse-all");
    if (expandBtn) expandBtn.setAttribute("aria-pressed", (!allCollapsed && state.kidViewMode === "expanded") ? "true" : "false");
    if (collapseBtn) collapseBtn.setAttribute("aria-pressed", (allCollapsed || state.kidViewMode === "collapsed") ? "true" : "false");

    const hoverBtn = document.getElementById("btn-hover-demo");
    if (hoverBtn) hoverBtn.setAttribute("aria-pressed", state.hoverPreview ? "true" : "false");
  }

  document.addEventListener("DOMContentLoaded", function () {
    renderAll();
    syncStateButtons();

    document.addEventListener("click", function (ev) {
      const viewBtn = ev.target.closest("[data-set-view]");
      if (viewBtn) {
        state.view = viewBtn.getAttribute("data-set-view");
        syncStateButtons();
        updateVisibilityAndMetrics();
        return;
      }

      const compBtn = ev.target.closest("[data-set-compare]");
      if (compBtn) {
        state.compareVariant = compBtn.getAttribute("data-set-compare");
        syncStateButtons();
        updateVisibilityAndMetrics();
        return;
      }

      if (ev.target.closest("#btn-expand-all")) {
        state.kidViewMode = "expanded";
        state.collapsed.main = false;
        state.collapsed.refactor = false;
        state.collapsed.deploy = false;
        renderAll();
        syncStateButtons();
        return;
      }

      if (ev.target.closest("#btn-collapse-all")) {
        state.kidViewMode = "collapsed";
        state.collapsed.main = true;
        state.collapsed.refactor = true;
        state.collapsed.deploy = true;
        renderAll();
        syncStateButtons();
        return;
      }

      if (ev.target.closest("#btn-hover-demo")) {
        state.hoverPreview = !state.hoverPreview;
        renderAll();
        syncStateButtons();
        return;
      }

      const kidTog = ev.target.closest("[data-toggle-kid]");
      if (kidTog) {
        const sid = kidTog.getAttribute("data-toggle-kid");
        state.collapsed[sid] = !state.collapsed[sid];
        renderAll();
        syncStateButtons();
      }
    });
  });
})();
