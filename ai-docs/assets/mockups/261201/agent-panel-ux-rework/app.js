(function () {
  "use strict";

  var INITIAL_STATE = {
    view: "rework",        // "rework" | "compare"
    density: "2row",       // "2row" | "1row"
    steerMode: "open",     // "open" | "inline"
    panelOpen: true,
    pinned: false,
    panelWidth: 560,
    lead: {
      phase: "tool",       // "tool" | "idle"
      toolName: "ws/agent.spawn",
      toolSummary: "Spawn implementation reviewer",
      elapsed: "4m 12s",
      batches: [
        { ok: true, tools: ["ws/mailbox.send", "ws/tickets.query"], calls: 3, failed: 0, ago: "1m 전" },
        { ok: true, tools: ["Read", "rg"], calls: 7, failed: 0, ago: "4m 전" },
        { ok: true, tools: ["ws/agent.spawn"], calls: 4, failed: 0, ago: "14m 전" },
        { ok: false, tools: ["exec_shell"], calls: 2, failed: 1, ago: "19m 전" },
        { ok: true, tools: ["ws/route.resolve_implement"], calls: 1, failed: 0, ago: "24m 전" }
      ]
    },
    running: [
      {
        id: "ag-lyrics-01",
        replyId: "lyrics-9f2a10",
        legacyShort: "Fix w...",
        legacyPeerSlug: "nebulapolymer...",
        slug: "lyrics",
        harness: "codex",
        harnessLabel: "Co",
        label: "Fix warm session-swap right pinned panel layout reflow",
        phase: "tool",
        phaseText: "도구",
        elapsed: "21m 19s",
        model: "gpt-6.1-sol",
        effort: "high",
        ctxUsed: "225k",
        ctxMax: "272k",
        ctxPct: 83,
        ctxLevel: "is-hot",
        okCount: 93,
        failCount: 6,
        worktree: "ascend-exhaust · swap-pinned-panel",
        legacyFullPath: "D:\\Workspace\\Repos\\.ws-worktrees\\devenv\\ascend-exhaust-enactment\\internal\\wsdashboard\\assets\\rail.js",
        activityTool: "Write",
        activityDetail: "internal/wsdashboard/assets/rail.js",
        activityAge: "0s",
        batches: [
          { ok: true, tools: ["Write", "Edit"], calls: 6, failed: 0, ago: "42s 전" },
          { ok: true, tools: ["exec_shell"], calls: 3, failed: 0, ago: "2m 전" },
          { ok: false, tools: ["go test ./internal/wsdashboard"], calls: 2, failed: 1, ago: "5m 전" },
          { ok: true, tools: ["Read", "rg"], calls: 14, failed: 0, ago: "8m 전" },
          { ok: true, tools: ["ws/tickets.verify"], calls: 1, failed: 0, ago: "13m 전" },
          { ok: true, tools: ["Read"], calls: 9, failed: 0, ago: "18m 전" }
        ],
        children: [
          {
            id: "ag-exorci-01",
            replyId: "exorci-4c8b21",
            slug: "exorci",
            harness: "claude",
            harnessLabel: "Cl",
            label: "독립 읽기 전용 리뷰 · swap-pinned-panel",
            phase: "thinking",
            phaseText: "생각 중",
            elapsed: "1m 44s",
            model: "opus-5-5",
            effort: "high",
            ctxTokens: "194k / 200k",
            ctxCompact: "194k",
            okCount: 28,
            failCount: 0,
            activityTool: "mailbox_send",
            activityAge: "1m 44s",
            running: true,
            batches: [
              { ok: true, tools: ["git_diff", "Read"], calls: 11, failed: 0, ago: "2m 전" },
              { ok: true, tools: ["rg"], calls: 7, failed: 0, ago: "4m 전" },
              { ok: true, tools: ["ws/path.generate"], calls: 1, failed: 0, ago: "5m 전" },
              { ok: true, tools: ["Read"], calls: 6, failed: 0, ago: "7m 전" },
              { ok: true, tools: ["git_status"], calls: 3, failed: 0, ago: "8m 전" }
            ]
          }
        ]
      },
      {
        id: "ag-deflec-02",
        replyId: "deflec-7a3d09",
        legacyShort: "Imp...",
        legacyPeerSlug: "bustconvene...",
        slug: "deflec",
        harness: "claude",
        harnessLabel: "Cl",
        label: "Implement approved v3 rail context menu redesign",
        phase: "thinking",
        phaseText: "생각 중",
        elapsed: "14m 05s",
        model: "claude-opus-4-6",
        effort: "high",
        ctxUsed: "148k",
        ctxMax: "200k",
        ctxPct: 74,
        ctxLevel: "is-warn",
        okCount: 48,
        failCount: 1,
        worktree: "ascend-exhaust · rail-ctx-v3",
        legacyFullPath: "D:\\Workspace\\Repos\\.ws-worktrees\\devenv\\ascend-exhaust-enactment\\internal\\wsdashboard\\assets\\rail-menu.js",
        activityTool: "ws/mailbox.send",
        activityDetail: "\"Browser acceptance PASS 54s\"",
        activityAge: "12s",
        batches: [
          { ok: true, tools: ["ws/mailbox.send"], calls: 2, failed: 0, ago: "1m 전" },
          { ok: true, tools: ["node testdata/rail-menu.browser.cjs"], calls: 4, failed: 0, ago: "3m 전" },
          { ok: true, tools: ["Edit", "Write"], calls: 9, failed: 0, ago: "6m 전" },
          { ok: false, tools: ["exec_shell"], calls: 2, failed: 1, ago: "9m 전" },
          { ok: true, tools: ["Read"], calls: 12, failed: 0, ago: "12m 전" }
        ],
        children: [
          {
            id: "ag-collie-01",
            replyId: "collie-11d82e",
            slug: "collie",
            harness: "codex",
            harnessLabel: "Co",
            label: "컨텍스트 메뉴 키보드 탐색 및 포커스 트랩 검증",
            phase: "tool",
            phaseText: "도구",
            elapsed: "8m 39s",
            model: "gpt-6.1-sol",
            effort: "medium",
            ctxTokens: "68k / 272k",
            ctxCompact: "68k",
            okCount: 19,
            failCount: 0,
            activityTool: "exec_shell",
            activityAge: "24s",
            running: true,
            batches: [
              { ok: true, tools: ["exec_shell"], calls: 5, failed: 0, ago: "1m 전" },
              { ok: true, tools: ["Read"], calls: 8, failed: 0, ago: "4m 전" }
            ]
          },
          {
            id: "ag-veneer-02",
            replyId: "veneer-64a90c",
            slug: "veneer",
            harness: "agy",
            harnessLabel: "Ag",
            label: "스타일 토큰 대조 점검 · dashboard-style.md",
            phase: "dormant",
            phaseText: "휴면",
            elapsed: "5m 전",
            model: "gemini-3-pro",
            effort: "medium",
            ctxTokens: "42k / 200k",
            ctxCompact: "42k",
            okCount: 14,
            failCount: 0,
            activityTool: "Read",
            activityAge: "5m 전",
            running: false,
            batches: [
              { ok: true, tools: ["Read", "rg"], calls: 14, failed: 0, ago: "5m 전" }
            ]
          }
        ]
      },
      {
        id: "ag-cymbal-03",
        replyId: "cymbal-28e41f",
        legacyShort: "Cat...",
        legacyPeerSlug: "stardom...",
        slug: "cymbal",
        harness: "codex",
        harnessLabel: "Co",
        label: "Catch up track/0.55 with develop (6f9c5b6c5)",
        phase: "permission",
        phaseText: "승인 대기",
        elapsed: "6m 48s",
        model: "gpt-6.1-sol",
        effort: "high",
        ctxUsed: "112k",
        ctxMax: "272k",
        ctxPct: 41,
        ctxLevel: "",
        okCount: 31,
        failCount: 0,
        worktree: "ascend-exhaust · track-0.55-sync",
        legacyFullPath: "D:\\Workspace\\Repos\\.ws-worktrees\\devenv\\ascend-exhaust-enactment\\agents-plugin-tool\\internal\\wsdashboard",
        activityTool: "git-bash/bash",
        activityDetail: "w5090 go test ./internal/wsdashboard",
        activityAge: "19s",
        batches: [
          { ok: true, tools: ["git merge --no-ff"], calls: 1, failed: 0, ago: "2m 전" },
          { ok: true, tools: ["Read", "Edit"], calls: 12, failed: 0, ago: "4m 전" },
          { ok: true, tools: ["ws/git.status"], calls: 4, failed: 0, ago: "6m 전" }
        ],
        children: []
      },
      {
        id: "ag-warden-04",
        replyId: "warden-5b91e3",
        legacyShort: "Ver...",
        legacyPeerSlug: null,
        slug: "warden",
        harness: "codex",
        harnessLabel: "Co",
        label: "Verify exact RAM signals for hover card",
        phase: "tool",
        phaseText: "도구",
        elapsed: "3m 52s",
        model: "gpt-6.1-sol",
        effort: "medium",
        ctxUsed: "64k",
        ctxMax: "272k",
        ctxPct: 24,
        ctxLevel: "",
        okCount: 19,
        failCount: 0,
        worktree: "ascend-exhaust · hover-ram-audit",
        legacyFullPath: "D:\\Workspace\\Repos\\.ws-worktrees\\devenv\\ascend-exhaust-enactment\\internal\\wsdashboard\\pageview_tree.go",
        activityTool: "Read",
        activityDetail: "internal/wsdashboard/pageview_tree.go",
        activityAge: "4s",
        batches: [
          { ok: true, tools: ["rg", "Read"], calls: 11, failed: 0, ago: "1m 전" },
          { ok: true, tools: ["ws/git.log"], calls: 3, failed: 0, ago: "3m 전" }
        ],
        children: []
      }
    ],
    ended: [
      {
        id: "ag-sonnet-05",
        replyId: "sonnet-82c10a",
        slug: "sonnet",
        harness: "claude",
        harnessLabel: "Cl",
        label: "Audit CSS specificity leaks in dashboard-composer.css",
        status: "done",
        statusText: "완료",
        model: "claude-sonnet-4-6",
        effort: "medium",
        ctxTokens: "91k / 200k",
        okCount: 34,
        failCount: 0,
        worktree: "ascend-exhaust · composer-css",
        ago: "9m 전",
        batches: [
          { ok: true, tools: ["Read", "rg"], calls: 18, failed: 0, ago: "9m 전" },
          { ok: true, tools: ["ws/mailbox.send"], calls: 2, failed: 0, ago: "9m 전" },
          { ok: true, tools: ["ws/path.write"], calls: 1, failed: 0, ago: "10m 전" },
          { ok: true, tools: ["Read"], calls: 13, failed: 0, ago: "14m 전" },
          { ok: true, tools: ["ws/path.generate"], calls: 1, failed: 0, ago: "16m 전" }
        ]
      },
      {
        id: "ag-quartz-06",
        replyId: "quartz-14f88c",
        slug: "quartz",
        harness: "codex",
        harnessLabel: "Co",
        label: "Build rail-hover-card-rework mockup & verify DOM smoke",
        status: "done",
        statusText: "완료",
        model: "gpt-6.1-sol",
        effort: "high",
        ctxTokens: "158k / 272k",
        okCount: 52,
        failCount: 0,
        worktree: "ascend-exhaust · mockup-hover",
        ago: "17m 전",
        batches: [
          { ok: true, tools: ["ws/git.commit"], calls: 1, failed: 0, ago: "17m 전" },
          { ok: true, tools: ["exec_shell"], calls: 4, failed: 0, ago: "18m 전" },
          { ok: true, tools: ["Write"], calls: 3, failed: 0, ago: "21m 전" }
        ]
      },
      {
        id: "ag-tinsel-07",
        replyId: "tinsel-33e71b",
        slug: "tinsel",
        harness: "codex",
        harnessLabel: "Co",
        label: "Hold standby worker for follow-up i18n verification",
        status: "dormant",
        statusText: "휴면",
        model: "gpt-6.1-sol",
        effort: "low",
        ctxTokens: "38k / 272k",
        okCount: 15,
        failCount: 0,
        worktree: "ascend-exhaust · i18n-check",
        ago: "23m 전",
        batches: [
          { ok: true, tools: ["Read", "rg"], calls: 15, failed: 0, ago: "23m 전" }
        ]
      },
      {
        id: "ag-burlap-08",
        replyId: "burlap-91d04a",
        slug: "burlap",
        harness: "claude",
        harnessLabel: "Cl",
        label: "Inspect peer-lead duplicate filtering in tree builder",
        status: "done",
        statusText: "완료",
        model: "claude-opus-4-6",
        effort: "high",
        ctxTokens: "126k / 200k",
        okCount: 41,
        failCount: 0,
        worktree: "ascend-exhaust · tree-peers",
        ago: "31m 전",
        batches: [
          { ok: true, tools: ["ws/mailbox.send"], calls: 1, failed: 0, ago: "31m 전" },
          { ok: true, tools: ["Read", "rg"], calls: 24, failed: 0, ago: "33m 전" }
        ]
      },
      {
        id: "ag-marrow-09",
        replyId: "marrow-45a21d",
        slug: "marrow",
        harness: "agy",
        harnessLabel: "Ag",
        label: "Extract compact HUD token ratios from dashboard-hud.js",
        status: "done",
        statusText: "완료",
        model: "gemini-3-pro",
        effort: "medium",
        ctxTokens: "54k / 200k",
        okCount: 22,
        failCount: 0,
        worktree: "ascend-exhaust · hud-audit",
        ago: "39m 전",
        batches: [
          { ok: true, tools: ["Read"], calls: 22, failed: 0, ago: "39m 전" }
        ]
      },
      {
        id: "ag-plinth-10",
        replyId: "plinth-67b30e",
        slug: "plinth",
        harness: "codex",
        harnessLabel: "Co",
        label: "Keep warm test runner sandbox alive for board regression",
        status: "dormant",
        statusText: "휴면",
        model: "gpt-6.1-sol",
        effort: "low",
        ctxTokens: "29k / 272k",
        okCount: 11,
        failCount: 0,
        worktree: "ascend-exhaust · board-regress",
        ago: "46m 전",
        batches: [
          { ok: true, tools: ["exec_shell"], calls: 11, failed: 0, ago: "46m 전" }
        ]
      },
      {
        id: "ag-velvet-11",
        replyId: "velvet-08c55f",
        slug: "velvet",
        harness: "claude",
        harnessLabel: "Cl",
        label: "Verify Korean ko.json terminology alignment for agent tree",
        status: "done",
        statusText: "완료",
        model: "claude-sonnet-4-6",
        effort: "low",
        ctxTokens: "33k / 200k",
        okCount: 18,
        failCount: 0,
        worktree: "ascend-exhaust · ko-i18n",
        ago: "58m 전",
        batches: [
          { ok: true, tools: ["Read", "rg"], calls: 18, failed: 0, ago: "58m 전" }
        ]
      }
    ],
    peers: [
      {
        id: "peer-wound",
        folder: "devenv",
        name: "woundcrawlingpushyrush",
        branch: "develop",
        harness: "claude",
        phaseText: "대기",
        ago: "4m 전"
      }
    ]
  };

  function deepClone(obj) {
    return JSON.parse(JSON.stringify(obj));
  }

  var state = deepClone(INITIAL_STATE);

  // Ephemeral UI state keyed by agent id
  var ui = {
    expandedBatches: {},   // id -> true
    fullBatches: {},       // id -> true
    steerOpen: {},         // id -> true
    steerLogs: {},         // id -> string[]
    confirmInterrupt: {},  // id -> true
    interrupted: {},       // id -> true
    copied: {}             // id -> timeoutId
  };

  var toastTimer = null;

  function esc(str) {
    return String(str == null ? "" : str)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function icon(id, cls) {
    return '<svg class="i' + (cls ? " " + cls : "") + '" aria-hidden="true"><use href="#i-' + id + '"/></svg>';
  }

  function showToast(msg, warn) {
    var el = document.getElementById("mk-toast");
    if (!el) return;
    el.textContent = msg;
    el.className = "mk-toast" + (warn ? " is-warn" : "");
    el.hidden = false;
    if (toastTimer) clearTimeout(toastTimer);
    toastTimer = setTimeout(function () {
      el.hidden = true;
    }, 2600);
  }

  function countSummary() {
    var directRun = 0;
    var nestedRun = 0;
    var i, j, w;
    for (i = 0; i < state.running.length; i++) {
      w = state.running[i];
      if (!ui.interrupted[w.id]) directRun++;
      for (j = 0; j < w.children.length; j++) {
        if (w.children[j].running && !ui.interrupted[w.id]) nestedRun++;
      }
    }
    var doneCount = state.ended.length + Object.keys(ui.interrupted).filter(function (k) { return ui.interrupted[k]; }).length;
    var failCount = 0;
    return {
      directRun: directRun,
      nestedRun: nestedRun,
      doneCount: doneCount,
      failCount: failCount,
      peerCount: state.peers.length
    };
  }

  function renderPhasePill(phase, text) {
    var inner = "";
    if (phase === "permission") {
      inner = icon("lock") + esc(text);
    } else if (phase === "thinking" || phase === "tool" || phase === "replying") {
      inner = '<span class="pulse"></span>' + esc(text);
    } else if (phase === "done") {
      inner = icon("check") + esc(text);
    } else {
      inner = '<span class="idle-dot"></span>' + esc(text);
    }
    return '<span class="phase ' + esc(phase) + '">' + inner + "</span>";
  }

  function renderBatchesDrawer(agent) {
    if (!ui.expandedBatches[agent.id] || !agent.batches || !agent.batches.length) return "";
    var showFull = !!ui.fullBatches[agent.id];
    var list = showFull ? agent.batches : agent.batches.slice(0, 4);
    var rows = list.map(function (b) {
      var tools = b.tools.map(function (t) {
        return '<span class="batch-tool" title="' + esc(t) + '">' + esc(t) + "</span>";
      }).join("");
      var failTxt = b.failed ? " · 실패 " + b.failed + "회" : "";
      return (
        '<li class="batch-row' + (b.failed ? " is-fail" : "") + '">' +
          '<span class="batch-mk">' + (b.failed ? "✗" : "✓") + "</span>" +
          '<span class="batch-tools">' + tools + "</span>" +
          '<span class="batch-meta">호출 ' + b.calls + "회" + failTxt + " · " + esc(b.ago) + "</span>" +
        "</li>"
      );
    }).join("");

    var moreBtn = (!showFull && agent.batches.length > 4)
      ? '<button type="button" class="batch-full-btn" data-action="full-batches" data-id="' + esc(agent.id) + '">전체 출력 열기 (' + agent.batches.length + "개) ↗</button>"
      : "";

    return '<div class="batches-drawer"><ol class="batches-list">' + rows + "</ol>" + moreBtn + "</div>";
  }

  function renderChild(kid) {
    var is1Row = state.density === "1row";
    var isDormant = !kid.running;
    var isExpanded = !!ui.expandedBatches[kid.id];

    if (is1Row) {
      return (
        '<div class="ag-kid is-1row' + (isDormant ? " is-dormant" : "") + '" data-agent-id="' + esc(kid.id) + '">' +
          '<div class="ag-kid-r1">' +
            '<span class="hb sm" data-h="' + esc(kid.harness) + '">' + esc(kid.harnessLabel) + "</span>" +
            '<span class="ag-kid-label" title="' + esc(kid.label) + '">' + esc(kid.label) + "</span>" +
            renderPhasePill(kid.phase, kid.phaseText) +
            '<span class="ag-kid-meta">' + esc(kid.model) + " · " + esc(kid.ctxCompact) + " · " + esc(kid.elapsed) + "</span>" +
            '<button type="button" class="qbtn is-icon chev-btn" data-action="toggle-batches" data-id="' + esc(kid.id) + '" aria-expanded="' + (isExpanded ? "true" : "false") + '" title="완료된 도구 배치 펼치기/접기">' + icon("chev") + "</button>" +
          "</div>" +
          renderBatchesDrawer(kid) +
        "</div>"
      );
    }

    return (
      '<div class="ag-kid is-2row' + (isDormant ? " is-dormant" : "") + '" data-agent-id="' + esc(kid.id) + '">' +
        '<div class="ag-kid-r1">' +
          '<span class="hb sm" data-h="' + esc(kid.harness) + '">' + esc(kid.harnessLabel) + "</span>" +
          '<span class="ag-kid-label" title="' + esc(kid.label) + '">' + esc(kid.label) + "</span>" +
          renderPhasePill(kid.phase, kid.phaseText) +
          '<span class="w-elapsed">' + esc(kid.elapsed) + "</span>" +
        "</div>" +
        '<div class="ag-kid-r2">' +
          '<span class="w-slug">' + esc(kid.slug) + "</span>" +
          '<span class="w-model">' + esc(kid.model) + " · " + esc(kid.effort) + " · " + esc(kid.ctxTokens) + "</span>" +
          '<span class="ag-kid-tool" title="' + esc(kid.activityTool) + '">' + esc(kid.activityTool) + " · " + esc(kid.activityAge) + "</span>" +
          '<button type="button" class="qbtn is-icon chev-btn" data-action="toggle-batches" data-id="' + esc(kid.id) + '" aria-expanded="' + (isExpanded ? "true" : "false") + '" title="완료된 도구 배치 펼치기/접기">' + icon("chev") + "</button>" +
        "</div>" +
        renderBatchesDrawer(kid) +
      "</div>"
    );
  }

  function renderWorkerCard(w) {
    var isInterrupted = !!ui.interrupted[w.id];
    var isConfirming = !!ui.confirmInterrupt[w.id];
    var isCopied = !!ui.copied[w.id];
    var isSteerOpen = !!ui.steerOpen[w.id];
    var isExpanded = !!ui.expandedBatches[w.id];
    var phase = isInterrupted ? "interrupted" : w.phase;
    var phaseText = isInterrupted ? "중단됨" : w.phaseText;
    var logs = ui.steerLogs[w.id] || [];

    var steerBtn = state.steerMode === "inline" && !isInterrupted
      ? '<button type="button" class="qbtn' + (isSteerOpen ? " is-active" : "") + '" data-action="toggle-steer" data-id="' + esc(w.id) + '" title="행 내부 인라인 스티어 입력 열기">' + icon("steer") + "<span>스티어</span></button>"
      : "";

    var stopBtn = !isInterrupted
      ? '<button type="button" class="qbtn ' + (isConfirming ? "is-confirming" : "is-danger") + '" data-action="stop-agent" data-id="' + esc(w.id) + '" title="실행 중인 에이전트 중단">' +
          icon("stop") + "<span>" + (isConfirming ? "중단 확인" : "중단") + "</span>" +
        "</button>"
      : "";

    var steerBox = (state.steerMode === "inline" && isSteerOpen && !isInterrupted)
      ? '<form class="w-steer-box" data-steer-form="' + esc(w.id) + '">' +
          '<input type="text" class="w-steer-input" data-steer-input="' + esc(w.id) + '" placeholder="' + esc(w.slug) + '에게 전달할 지시 입력 후 Enter…">' +
          '<button type="submit" class="w-steer-send">' + icon("send") + "<span>전송</span></button>" +
        "</form>"
      : "";

    var steerLogHtml = logs.map(function (msg) {
      return '<div class="w-steer-log">' + icon("check") + "<span>스티어 전송됨: " + esc(msg) + "</span></div>";
    }).join("");

    var kidsHtml = w.children && w.children.length
      ? '<div class="ag-kids-rail">' + w.children.map(renderChild).join("") + "</div>"
      : "";

    return (
      '<article class="wcard' + (phase === "permission" ? " is-perm" : "") + (isInterrupted ? " is-interrupted" : "") + (state.steerMode === "open" ? " is-clickable" : "") + '" data-agent-card="' + esc(w.id) + '" data-label="' + esc(w.label) + '" data-slug="' + esc(w.slug) + '">' +
        '<div class="w-r1">' +
          '<span class="hb" data-h="' + esc(w.harness) + '">' + esc(w.harnessLabel) + "</span>" +
          '<span class="w-label" title="' + esc(w.label) + '">' + esc(w.label) + "</span>" +
          '<span class="w-r1-right">' +
            renderPhasePill(phase, phaseText) +
            '<span class="w-elapsed">' + esc(w.elapsed) + "</span>" +
          "</span>" +
        "</div>" +
        '<div class="w-r2">' +
          '<span class="w-slug">' + esc(w.slug) + "</span>" +
          '<span class="w-model">' + esc(w.model) + " · " + esc(w.effort) + "</span>" +
          '<span class="w-ctx ' + esc(w.ctxLevel) + '">' +
            '<span class="w-ctx-bar"><i class="w-ctx-fill" style="width:' + w.ctxPct + '%"></i></span>' +
            '<span class="w-ctx-txt">' + esc(w.ctxUsed) + " / " + esc(w.ctxMax) + ' · <span class="w-ctx-pct">' + w.ctxPct + "%</span></span>" +
          "</span>" +
          '<span class="w-counts">' +
            '<span class="ok">✓ ' + w.okCount + "</span>" +
            '<span class="' + (w.failCount ? "fail" : "zero") + '">✗ ' + w.failCount + "</span>" +
          "</span>" +
          '<span class="w-wt" title="' + esc(w.worktree) + '">' + icon("branch") + '<span class="w-wt-tx">' + esc(w.worktree) + "</span></span>" +
        "</div>" +
        '<div class="w-r3">' +
          '<div class="w-act' + (phase === "permission" ? " is-perm" : "") + '">' +
            '<span class="w-act-tool">' + esc(isInterrupted ? "interrupted" : w.activityTool) + "</span>" +
            '<span class="w-act-detail" title="' + esc(w.activityDetail) + '">' + esc(isInterrupted ? "사용자에 의해 중단됨" : w.activityDetail) + "</span>" +
            '<span class="w-act-age">· ' + esc(isInterrupted ? "방금" : w.activityAge) + "</span>" +
          "</div>" +
          '<div class="w-acts">' +
            '<button type="button" class="qbtn" data-action="open-session" data-id="' + esc(w.id) + '" title="이 워커 세션으로 전환">' + icon("open") + "<span>세션 열기</span></button>" +
            steerBtn +
            stopBtn +
            '<button type="button" class="qbtn' + (isCopied ? " is-copied" : "") + '" data-action="copy-id" data-id="' + esc(w.id) + '" data-copy="' + esc(w.replyId) + '" title="Reply ID 복사 (' + esc(w.replyId) + ')">' +
              icon(isCopied ? "check" : "copy") + "<span>" + (isCopied ? "복사됨" : "ID 복사") + "</span>" +
            "</button>" +
            '<button type="button" class="qbtn is-icon chev-btn" data-action="toggle-batches" data-id="' + esc(w.id) + '" aria-expanded="' + (isExpanded ? "true" : "false") + '" title="완료된 도구 배치 펼치기/접기">' + icon("chev") + "</button>" +
          "</div>" +
        "</div>" +
        steerBox +
        steerLogHtml +
        renderBatchesDrawer(w) +
        kidsHtml +
      "</article>"
    );
  }

  function renderEndedCard(e) {
    var isDormant = e.status === "dormant";
    var isCopied = !!ui.copied[e.id];
    var isExpanded = !!ui.expandedBatches[e.id];

    return (
      '<article class="ecard' + (state.steerMode === "open" ? " is-clickable" : "") + '" data-agent-card="' + esc(e.id) + '" data-label="' + esc(e.label) + '" data-slug="' + esc(e.slug) + '">' +
        '<div class="e-r1">' +
          '<span class="e-mk' + (isDormant ? " is-dormant" : "") + '">' + (isDormant ? "●" : "✓") + "</span>" +
          '<span class="hb sm" data-h="' + esc(e.harness) + '">' + esc(e.harnessLabel) + "</span>" +
          '<span class="e-label" title="' + esc(e.label) + '">' + esc(e.label) + "</span>" +
          renderPhasePill(isDormant ? "dormant" : "done", e.statusText) +
          '<span class="w-elapsed">' + esc(e.ago) + "</span>" +
        "</div>" +
        '<div class="e-r2">' +
          '<span class="w-slug">' + esc(e.slug) + "</span>" +
          '<span class="w-model">' + esc(e.model) + " · " + esc(e.effort) + " · " + esc(e.ctxTokens) + "</span>" +
          '<span class="w-counts"><span class="ok">✓ ' + e.okCount + '</span><span class="zero">✗ ' + e.failCount + "</span></span>" +
          '<span class="w-wt" title="' + esc(e.worktree) + '">' + icon("branch") + '<span class="w-wt-tx">' + esc(e.worktree) + "</span></span>" +
          '<span class="w-acts">' +
            '<button type="button" class="qbtn" data-action="open-session" data-id="' + esc(e.id) + '" title="세션 기록 열기">' + icon("open") + "<span>세션 열기</span></button>" +
            '<button type="button" class="qbtn' + (isCopied ? " is-copied" : "") + '" data-action="copy-id" data-id="' + esc(e.id) + '" data-copy="' + esc(e.replyId) + '" title="Reply ID 복사 (' + esc(e.replyId) + ')">' +
              icon(isCopied ? "check" : "copy") + "<span>" + (isCopied ? "복사됨" : "ID 복사") + "</span>" +
            "</button>" +
            '<button type="button" class="qbtn is-icon chev-btn" data-action="toggle-batches" data-id="' + esc(e.id) + '" aria-expanded="' + (isExpanded ? "true" : "false") + '" title="완료된 도구 배치 펼치기/접기">' + icon("chev") + "</button>" +
          "</span>" +
        "</div>" +
        renderBatchesDrawer(e) +
      "</article>"
    );
  }

  function renderReworkPanelHTML(opts) {
    var counts = countSummary();
    var isMain = opts.isMain;
    var leadExpanded = !!ui.expandedBatches["lead"];
    var leadDummy = { id: "lead", batches: state.lead.batches };
    var leadPhaseText = state.lead.phase === "tool" ? "도구" : "대기";

    var headerCtl = isMain
      ? '<div class="agpop-ctl">' +
          '<button type="button" class="agctl-btn" id="agpin" aria-pressed="' + (state.pinned ? "true" : "false") + '" title="고정: 바깥을 클릭해도 열린 채로 유지" aria-label="고정">' + icon("pin") + "</button>" +
          '<button type="button" class="agctl-btn" id="agclose" title="닫기" aria-label="닫기">' + icon("close") + "</button>" +
        "</div>"
      : "";

    var resizeHandle = isMain
      ? '<div class="agpop-resize-handle" id="agpop-resize-handle" title="드래그하여 패널 너비 조절 (480px–680px)"></div>'
      : "";

    var widthBadge = isMain
      ? '<span class="agpop-width-tag" id="agpop-width-tag">' + state.panelWidth + "px</span>"
      : '<span class="agpop-width-tag">560px</span>';

    var runningSub = counts.nestedRun > 0 ? ' <span class="sum-sub">(+하위 ' + counts.nestedRun + ")</span>" : "";

    var peersHtml = state.peers.map(function (p) {
      return (
        '<div class="peer-row">' +
          '<span class="idle-dot"></span>' +
          '<span class="peer-name"><span class="peer-folder">' + esc(p.folder) + "/</span>" + esc(p.name) + "</span>" +
          '<span class="w-wt">' + icon("branch") + '<span class="w-wt-tx">' + esc(p.branch) + "</span></span>" +
          '<span class="peer-harness">' + esc(p.harness) + "</span>" +
          renderPhasePill("idle", p.phaseText) +
          '<span class="peer-meta">' + icon("mail") + "<span>" + esc(p.ago) + "</span></span>" +
        "</div>"
      );
    }).join("");

    var footHint = state.pinned
      ? "📌 고정됨 · 바깥 클릭에도 패널이 유지됩니다"
      : "Esc 또는 바깥 클릭으로 접기 · 📌 고정하면 유지됩니다";

    return (
      resizeHandle +
      '<div class="agpop-hd">' +
        '<span class="agpop-title">' + icon("agents") + "<span>에이전트</span>" + widthBadge + "</span>" +
        '<div class="agpop-sum">' +
          '<span class="sum-chip is-run">실행 중 ' + counts.directRun + runningSub + "</span>" +
          '<span class="sum-chip is-done">완료 ' + counts.doneCount + "</span>" +
          '<span class="sum-chip is-fail is-zero">실패 ' + counts.failCount + "</span>" +
          '<span class="sum-chip is-peer">' + icon("mail") + "피어 " + counts.peerCount + "</span>" +
        "</div>" +
        headerCtl +
      "</div>" +
      '<div class="agpop-body">' +
        '<div class="lead-bar">' +
          '<div class="lead-bar-top">' +
            '<span class="lead-dot' + (state.lead.phase === "idle" ? " is-idle" : "") + '"></span>' +
            '<span class="lead-name">리드</span>' +
            renderPhasePill(state.lead.phase, leadPhaseText) +
            '<div class="lead-tool">' +
              '<span class="lead-tool-name">' + esc(state.lead.toolName) + "</span>" +
              '<span class="lead-tool-sum">"' + esc(state.lead.toolSummary) + '"</span>' +
            "</div>" +
            '<span class="lead-meta">' +
              "<span>" + esc(state.lead.elapsed) + "</span>" +
              '<button type="button" class="qbtn is-icon chev-btn" data-action="toggle-batches" data-id="lead" aria-expanded="' + (leadExpanded ? "true" : "false") + '" title="리드 배치 기록">' + icon("chev") + "</button>" +
            "</span>" +
          "</div>" +
          renderBatchesDrawer(leadDummy) +
        "</div>" +
        '<section class="sec-grp">' +
          '<div class="sec-hd"><span>실행 중</span><span class="sec-count">' + state.running.length + '</span><span class="sec-note">' + (state.steerMode === "inline" ? "행 인라인 스티어 활성" : "카드 클릭 시 세션 열기") + "</span></div>" +
          state.running.map(renderWorkerCard).join("") +
        "</section>" +
        '<section class="sec-grp">' +
          '<div class="sec-hd"><span>종료됨</span><span class="sec-count">' + state.ended.length + "</span></div>" +
          state.ended.map(renderEndedCard).join("") +
        "</section>" +
        '<section class="sec-grp">' +
          '<div class="sec-hd">' + icon("mail") + "<span>피어 리드</span><span class=\"sec-count\">" + state.peers.length + '</span><span class="sec-note" title="현재 세션의 직접 하위 에이전트는 위 목록에만 표시되며 피어 리드에 중복 노출되지 않습니다.">직접 자식 제외됨</span></div>' +
          peersHtml +
        "</section>" +
      "</div>" +
      '<div class="agpop-foot">' +
        "<span>" + footHint + "</span>" +
        "<span>RAM 전용 필드 · 파일 I/O 0</span>" +
      "</div>"
    );
  }

  function renderLegacyPanelHTML() {
    var runningRows = state.running.map(function (w) {
      var kidRows = w.children.map(function (k) {
        return (
          '<div class="leg-kids">' +
            '<div class="leg-row">' +
              '<span class="hb sm" data-h="' + esc(k.harness) + '">' + esc(k.harnessLabel) + "</span>" +
              '<span class="leg-aname">' + esc(k.slug.slice(0, 3) + "..") + "</span>" +
              renderPhasePill(k.phase, k.phaseText) +
              '<span class="leg-stat">' + esc(k.model) + " " + esc(k.ctxCompact) + "</span>" +
              '<span class="leg-am">' + esc(k.elapsed) + "</span>" +
            "</div>" +
          "</div>"
        );
      }).join("");

      return (
        '<div class="leg-row">' +
          '<span class="hb sm" data-h="' + esc(w.harness) + '">' + esc(w.harnessLabel) + "</span>" +
          '<span class="leg-aname" title="' + esc(w.label) + '">' + esc(w.legacyShort) + "</span>" +
          '<span class="leg-arid">' + esc(w.slug.slice(0, 6)) + "</span>" +
          renderPhasePill(w.phase, w.phaseText) +
          '<span class="leg-stat">' + esc(w.model) + " " + esc(w.effort) + " " + esc(w.ctxUsed) + "/" + esc(w.ctxMax) + "</span>" +
          '<span class="leg-am">✓' + w.okCount + " ✗" + w.failCount + " " + esc(w.elapsed) + "</span>" +
        "</div>" +
        '<div class="leg-bguide">↳ ' + esc(w.activityTool) + " · " + esc(w.legacyFullPath) + "</div>" +
        kidRows
      );
    }).join("");

    var dupPeers = state.running.filter(function (w) { return !!w.legacyPeerSlug; }).map(function (w) {
      return (
        '<div class="leg-peer">' +
          '<span class="pulse" style="color:var(--wb-primary)"></span>' +
          '<span class="leg-peer-name">devenv/' + esc(w.legacyPeerSlug) + "</span>" +
          '<span class="leg-bug-tag">중복</span>' +
          '<span class="peer-harness">' + esc(w.harness) + "</span>" +
          renderPhasePill(w.phase, w.phaseText) +
          '<span class="leg-am">0m</span>' +
        "</div>"
      );
    }).join("");

    return (
      '<div class="agpop-legacy">' +
        '<div class="leg-hd">' +
          icon("agents") + "<span>에이전트</span>" +
          '<span class="sum">' +
            '<span class="leg-chip is-run is-bug" title="직접(4)+손자(2)가 합산되어 아래 섹션과 불일치">실행 중 6</span>' +
            '<span class="leg-chip">완료 7</span>' +
            '<span class="leg-chip">실패 0</span>' +
            '<span class="leg-chip is-bug" title="직접 자식이 피어에 중복 합산됨">' + icon("mail") + "4</span>" +
          "</span>" +
        "</div>" +
        '<div class="leg-tree">' +
          '<div class="leg-row">' +
            '<span class="pulse" style="color:var(--wb-primary)"></span>' +
            '<span style="font-weight:800">리드</span>' +
            renderPhasePill("tool", "도구") +
            '<span class="leg-stat" style="overflow:hidden;text-overflow:ellipsis">' + esc(state.lead.toolName) + " " + esc(state.lead.toolSummary) + "</span>" +
            '<span class="leg-am">' + esc(state.lead.elapsed) + "</span>" +
          "</div>" +
          '<div class="leg-pghead"><span>실행 중 · 4</span><span class="leg-bug-tag">헤더(6)와 불일치</span></div>' +
          runningRows +
          '<div class="leg-pghead"><span>종료됨 · 7</span></div>' +
          '<div class="leg-row" style="opacity:.7"><span class="e-mk">✓</span><span class="leg-aname">Aud..</span><span class="leg-arid">sonnet</span><span class="leg-stat">claude-sonnet-4-6 91k</span><span class="leg-am">9m 전</span></div>' +
          '<div class="leg-row" style="opacity:.7"><span class="e-mk">✓</span><span class="leg-aname">Bui..</span><span class="leg-arid">quartz</span><span class="leg-stat">gpt-6.1-sol 158k</span><span class="leg-am">17m 전</span></div>' +
          '<div class="leg-pghead">' + icon("mail") + '<span>피어 리드</span><span class="leg-chip is-bug">4</span><span class="leg-bug-tag">직접 자식 중복</span></div>' +
          dupPeers +
          '<div class="leg-peer">' +
            '<span class="idle-dot"></span>' +
            '<span class="leg-peer-name">devenv/woundcrawlingpushyrush</span>' +
            '<span class="peer-harness">claude</span>' +
            renderPhasePill("idle", "대기") +
            '<span class="leg-am">4m 전</span>' +
          "</div>" +
        "</div>" +
        '<div class="agpop-foot"><span>기존 500px 고정 · 1줄 강제 배치</span><span>문제 재현 뷰</span></div>' +
      "</div>"
    );
  }

  function renderHudStrip() {
    var root = document.getElementById("hud-roots");
    if (!root) return;
    var clusters = state.running.map(function (w) {
      var st = ui.interrupted[w.id] ? "interrupted" : w.phase;
      var permDot = st === "permission" ? '<span class="hud-perm-dot">!</span>' : "";
      var kids = w.children && w.children.length
        ? '<div class="hud-kids">' +
            w.children.map(function (k) {
              var kSt = k.running ? k.phase : "dormant";
              return (
                '<span class="hud-node is-sm" data-hud-agent="' + esc(k.id) + '" data-state="' + esc(kSt) + '" data-tt-title="' + esc(k.label) + '" data-tt-meta="' + esc(k.slug + " · " + k.model + " · " + k.phaseText) + '">' +
                  '<span class="hud-ring"></span>' +
                  '<span class="hud-emblem" data-h="' + esc(k.harness) + '">' + esc(k.harnessLabel) + "</span>" +
                "</span>"
              );
            }).join("") +
          "</div>"
        : "";

      return (
        '<div class="hud-cluster">' +
          '<span class="hud-node" data-hud-agent="' + esc(w.id) + '" data-state="' + esc(st) + '" data-tt-title="' + esc(w.label) + '" data-tt-meta="' + esc(w.slug + " · " + w.model + " · " + (ui.interrupted[w.id] ? "중단됨" : w.phaseText)) + '">' +
            '<span class="hud-ring"></span>' +
            '<span class="hud-emblem" data-h="' + esc(w.harness) + '">' + esc(w.harnessLabel) + "</span>" +
            permDot +
          "</span>" +
          kids +
        "</div>"
      );
    }).join("");

    var counts = countSummary();
    root.innerHTML = clusters + '<span class="hud-folded" title="종료 및 휴면 에이전트 ' + counts.doneCount + '개">+' + counts.doneCount + "</span>";
  }

  function renderCompareSummary() {
    var el = document.getElementById("cmp-summary");
    if (!el) return;
    el.innerHTML =
      '<div class="cmp-kpi"><div class="cmp-kpi-lbl">1. 헤더 실행 카운트</div><div class="cmp-kpi-val"><span class="cmp-before">실행 중 6 vs 4</span> → <span class="cmp-after">실행 중 4 (+하위 2)</span></div></div>' +
      '<div class="cmp-kpi"><div class="cmp-kpi-lbl">2. 작업 라벨 보호</div><div class="cmp-kpi-val"><span class="cmp-before">Fix w... / Imp...</span> → <span class="cmp-after">최대 2줄 전체 문장 보호</span></div></div>' +
      '<div class="cmp-kpi"><div class="cmp-kpi-lbl">3. 워크트리 경로 압축</div><div class="cmp-kpi-val"><span class="cmp-before">D:\\Workspace\\...</span> → <span class="cmp-after">상대경로 + 워크트리 칩</span></div></div>' +
      '<div class="cmp-kpi"><div class="cmp-kpi-lbl">4. 피어 리드 중복 제거</div><div class="cmp-kpi-val"><span class="cmp-before">직접 자식 3개 중복 (4)</span> → <span class="cmp-after">외부 피어만 (1 · 직접 자식 제외)</span></div></div>';
  }

  function syncToolbar() {
    var btns = document.querySelectorAll(".mk-seg-btn");
    for (var i = 0; i < btns.length; i++) {
      var b = btns[i];
      if (b.dataset.view) b.setAttribute("aria-selected", b.dataset.view === state.view ? "true" : "false");
      if (b.dataset.density) b.setAttribute("aria-selected", b.dataset.density === state.density ? "true" : "false");
      if (b.dataset.steer) b.setAttribute("aria-selected", b.dataset.steer === state.steerMode ? "true" : "false");
    }
    var viewRework = document.getElementById("view-rework");
    var viewCompare = document.getElementById("view-compare");
    if (viewRework) viewRework.hidden = state.view !== "rework";
    if (viewCompare) viewCompare.hidden = state.view !== "compare";
  }

  function renderAll() {
    syncToolbar();
    renderHudStrip();

    var popRework = document.getElementById("agpop");
    var compactBtn = document.getElementById("agcompact-btn");
    if (popRework) {
      popRework.hidden = !state.panelOpen;
      popRework.style.width = state.panelWidth + "px";
      popRework.innerHTML = renderReworkPanelHTML({ isMain: true });
    }
    if (compactBtn) {
      compactBtn.setAttribute("aria-expanded", state.panelOpen ? "true" : "false");
    }

    var cmpLegacy = document.getElementById("cmp-legacy-host");
    var cmpRework = document.getElementById("cmp-rework-host");
    if (state.view === "compare") {
      renderCompareSummary();
      if (cmpLegacy) cmpLegacy.innerHTML = renderLegacyPanelHTML();
      if (cmpRework) cmpRework.innerHTML = '<section class="agpop" aria-label="리워크 에이전트 패널">' + renderReworkPanelHTML({ isMain: false }) + "</section>";
    }
  }

  function findAgentById(id) {
    var i, j;
    for (i = 0; i < state.running.length; i++) {
      if (state.running[i].id === id) return state.running[i];
      for (j = 0; j < state.running[i].children.length; j++) {
        if (state.running[i].children[j].id === id) return state.running[i].children[j];
      }
    }
    for (i = 0; i < state.ended.length; i++) {
      if (state.ended[i].id === id) return state.ended[i];
    }
    return null;
  }

  function handleAction(action, btn) {
    var id = btn.dataset.id;
    var agent = id ? findAgentById(id) : null;

    if (action === "toggle-batches") {
      ui.expandedBatches[id] = !ui.expandedBatches[id];
      renderAll();
      return;
    }

    if (action === "full-batches") {
      ui.fullBatches[id] = true;
      renderAll();
      return;
    }

    if (action === "copy-id") {
      var val = btn.dataset.copy || id;
      if (navigator.clipboard && navigator.clipboard.writeText) {
        navigator.clipboard.writeText(val).catch(function () {});
      }
      if (ui.copied[id]) clearTimeout(ui.copied[id]);
      ui.copied[id] = setTimeout(function () {
        delete ui.copied[id];
        renderAll();
      }, 1500);
      renderAll();
      showToast("ID 복사됨: " + val);
      return;
    }

    if (action === "open-session") {
      showToast("세션 이동 시뮬레이션: " + (agent ? agent.slug + " (" + agent.label + ")" : id));
      return;
    }

    if (action === "toggle-steer") {
      ui.steerOpen[id] = !ui.steerOpen[id];
      renderAll();
      if (ui.steerOpen[id]) {
        var inp = document.querySelector('[data-steer-input="' + id + '"]');
        if (inp) inp.focus();
      }
      return;
    }

    if (action === "stop-agent") {
      if (!ui.confirmInterrupt[id]) {
        ui.confirmInterrupt[id] = true;
        renderAll();
        showToast("중단 확인: 한 번 더 클릭하면 " + (agent ? agent.slug : id) + " 작업을 중단합니다.", true);
        return;
      }
      delete ui.confirmInterrupt[id];
      ui.interrupted[id] = true;
      delete ui.steerOpen[id];
      renderAll();
      showToast("에이전트 중단됨: " + (agent ? agent.slug : id), true);
    }
  }

  function initEvents() {
    document.addEventListener("click", function (e) {
      if (!e.target || typeof e.target.closest !== "function") return;
      var seg = e.target.closest(".mk-seg-btn");
      if (seg) {
        if (seg.dataset.view) state.view = seg.dataset.view;
        if (seg.dataset.density) state.density = seg.dataset.density;
        if (seg.dataset.steer) state.steerMode = seg.dataset.steer;
        renderAll();
        return;
      }

      if (e.target.closest("#btn-reset-sim")) {
        var prevView = state.view;
        var prevDensity = state.density;
        var prevSteer = state.steerMode;
        state = deepClone(INITIAL_STATE);
        state.view = prevView;
        state.density = prevDensity;
        state.steerMode = prevSteer;
        ui = {
          expandedBatches: {},
          fullBatches: {},
          steerOpen: {},
          steerLogs: {},
          confirmInterrupt: {},
          interrupted: {},
          copied: {}
        };
        renderAll();
        showToast("시뮬레이션 상태를 초기화했습니다.");
        return;
      }

      if (e.target.closest("#agcompact-btn")) {
        state.panelOpen = !state.panelOpen;
        renderAll();
        return;
      }

      if (e.target.closest("#agpin")) {
        state.pinned = !state.pinned;
        renderAll();
        showToast(state.pinned ? "에이전트 패널 고정됨 (바깥 클릭에도 유지)" : "패널 고정 해제됨");
        return;
      }

      if (e.target.closest("#agclose")) {
        state.panelOpen = false;
        renderAll();
        return;
      }

      var actBtn = e.target.closest("[data-action]");
      if (actBtn) {
        e.stopPropagation();
        handleAction(actBtn.dataset.action, actBtn);
        return;
      }

      var card = e.target.closest("[data-agent-card]");
      if (card && state.steerMode === "open" && !e.target.closest("button, form, input, .batches-drawer")) {
        showToast("세션 열기: " + card.dataset.slug + " · " + card.dataset.label);
        return;
      }

      if (!state.pinned && state.panelOpen && e.target.closest(".stage-well") && !e.target.closest("#ag-anchor-col")) {
        state.panelOpen = false;
        renderAll();
      }
    });

    document.addEventListener("keydown", function (e) {
      if (e.key !== "Escape") return;
      if (Object.keys(ui.steerOpen).length) {
        ui.steerOpen = {};
        renderAll();
        return;
      }
      if (!state.pinned && state.panelOpen && state.view === "rework") {
        state.panelOpen = false;
        renderAll();
      }
    });

    document.addEventListener("submit", function (e) {
      if (!e.target || typeof e.target.closest !== "function") return;
      var form = e.target.closest("[data-steer-form]");
      if (!form) return;
      e.preventDefault();
      var id = form.dataset.steerForm;
      var input = form.querySelector("[data-steer-input]");
      var text = input ? input.value.trim() : "";
      if (!text) return;
      if (!ui.steerLogs[id]) ui.steerLogs[id] = [];
      ui.steerLogs[id].push(text);
      ui.steerOpen[id] = false;
      var agent = findAgentById(id);
      renderAll();
      showToast((agent ? agent.slug : id) + "에게 스티어 전송됨: \"" + text + "\"");
    });

    // Hover tooltip for top-right floating HUD nodes
    document.addEventListener("mouseover", function (e) {
      if (!e.target || typeof e.target.closest !== "function") return;
      var node = e.target.closest("[data-hud-agent]");
      var tt = document.getElementById("hud-tooltip");
      if (!node || !tt) return;
      var rect = node.getBoundingClientRect();
      tt.innerHTML =
        '<div class="hud-tt-title">' + esc(node.dataset.ttTitle) + "</div>" +
        '<div class="hud-tt-meta">' + esc(node.dataset.ttMeta) + "</div>";
      tt.hidden = false;
      tt.style.left = Math.max(8, Math.min(window.innerWidth - 310, rect.right - 260)) + "px";
      tt.style.top = (rect.bottom + 8) + "px";
    });

    document.addEventListener("mouseout", function (e) {
      if (!e.target || typeof e.target.closest !== "function") return;
      var node = e.target.closest("[data-hud-agent]");
      var tt = document.getElementById("hud-tooltip");
      if (node && tt) tt.hidden = true;
    });

    // Left-edge drag resize for #agpop-rework
    var dragging = false;
    var startX = 0;
    var startWidth = 560;

    document.addEventListener("mousedown", function (e) {
      var handle = e.target.closest("#agpop-resize-handle");
      if (!handle) return;
      dragging = true;
      startX = e.clientX;
      startWidth = state.panelWidth;
      handle.classList.add("is-dragging");
      e.preventDefault();
    });

    document.addEventListener("mousemove", function (e) {
      if (!dragging) return;
      var delta = startX - e.clientX;
      var next = Math.max(480, Math.min(680, startWidth + delta));
      state.panelWidth = next;
      var pop = document.getElementById("agpop");
      var tag = document.getElementById("agpop-width-tag");
      if (pop) pop.style.width = next + "px";
      if (tag) tag.textContent = next + "px";
    });

    document.addEventListener("mouseup", function () {
      if (!dragging) return;
      dragging = false;
      var handle = document.getElementById("agpop-resize-handle");
      if (handle) handle.classList.remove("is-dragging");
    });
  }

  renderAll();
  initEvents();
})();
