/* Interactive Mockup View Controller for Werkschaft (2104) Option B
   Layered cleanly over verbatim production CSS (prod-styles.css) & dashboard.tmpl DOM.
   Consumes MockDashboardAPI (mock-api.js) without embedding fixture storage here. */

(function () {
  "use strict";

  const api = window.MockDashboardAPI;
  if (!api) return;

  const uiState = {
    viewMode: "whiteboard-only", // "normal" | "whiteboard-only"
    variant: "option-b",         // "current" | "option-a" | "option-b"
    disclosure: "collapsed",     // "collapsed" | "expanded"
    viewport: "wide",            // "wide" | "narrow"
    theme: "dark",               // "dark" | "light"
    reducedMotion: false,
    clusterExpanded: false,
    popoverHideTimer: null,
    activeSyncKey: null
  };

  const els = {
    body: document.body,
    root: document.documentElement,
    convo: document.getElementById("convo"),
    centries: document.getElementById("centries"),
    convoBottomBtn: document.getElementById("convo-bottom-btn"),
    wbonlyBtn: document.getElementById("wbonly"),
    sbadge: document.getElementById("sbadge"),
    edgeRail: document.getElementById("convo-edge-rail"),
    edgeClip: document.getElementById("edge-rail-clip"),
    edgePopover: document.getElementById("edge-popover"),
    agisland: document.getElementById("agisland"),
    agcompact: document.getElementById("agcompact"),
    hudCanvas: document.getElementById("hud-canvas"),
    hudLines: document.getElementById("hud-lines"),
    hudRoots: document.getElementById("hud-roots"),
    hudSyncBanner: document.getElementById("hud-sync-banner"),
    hudSyncText: document.getElementById("hud-sync-text"),
    hudTooltip: document.getElementById("hud-tooltip"),
    agpop: document.getElementById("agpop"),
    agpBody: document.getElementById("agp-body"),
    agpRunCnt: document.getElementById("agp-run-cnt"),
    agpEndCnt: document.getElementById("agp-end-cnt"),
    agpCloseBtn: document.getElementById("agp-close-btn"),
    cheadModeChip: document.getElementById("chead-mode-chip"),
    cheadVariantChip: document.getElementById("chead-variant-chip"),
    scrollMetric: document.getElementById("scroll-metric"),
    scrollDeltaVal: document.getElementById("scroll-delta-val"),
    reducedMotionChk: document.getElementById("reduced-motion-chk"),
    covToggleBtn: document.getElementById("cov-toggle-btn"),
    covDrawer: document.getElementById("cov-drawer"),
    covCloseBtn: document.getElementById("cov-close-btn"),
    covList: document.getElementById("cov-list"),
    covCountBadge: document.getElementById("cov-count-badge"),
    covDrawerSummary: document.getElementById("cov-drawer-summary"),
    auditModalBg: document.getElementById("audit-modal-bg"),
    auditModalTitle: document.getElementById("audit-modal-title"),
    auditModalBody: document.getElementById("audit-modal-body"),
    auditModalClose: document.getElementById("audit-modal-close")
  };

  let hudFoldedChipEl = null;

  const ACTION_GLYPHS = {
    spawn: "+",
    send: "\u2197",
    recv: "\u2199",
    fail: "!"
  };

  const ACTION_LABELS = {
    spawn: "spawn",
    send: "send",
    recv: "recv",
    fail: "fail"
  };

  function escapeHtml(s) {
    return String(s == null ? "" : s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  }

  function parseEvents(el) {
    const raw = el && el.getAttribute("data-agent-events");
    if (!raw) return [];
    try {
      const parsed = JSON.parse(raw);
      return Array.isArray(parsed) ? parsed : [];
    } catch (_e) {
      return [];
    }
  }

  function uniqueAgentsFromEvents(events) {
    const seen = new Set();
    const out = [];
    for (const ev of events) {
      if (!ev || !ev.agentId || seen.has(ev.agentId)) continue;
      seen.add(ev.agentId);
      const agent = api.getAgent(ev.agentId);
      if (agent) out.push(agent);
    }
    return out;
  }

  function dominantAction(events) {
    if (events.some((e) => e.action === "fail")) return "fail";
    if (events.some((e) => e.action === "spawn")) return "spawn";
    if (events.some((e) => e.action === "recv")) return "recv";
    return "send";
  }

  function renderMiniEmblemsHtml(agents, maxVisible) {
    const cap = maxVisible || 2;
    const shown = agents.slice(0, cap);
    const extra = agents.length - shown.length;
    const cls = agents.length >= 3 ? "edge-badges is-stacked" : (agents.length === 2 ? "edge-badges is-pair" : "edge-badges");
    let html = '<span class="' + cls + '">';
    for (const a of shown) {
      const meta = api.getHarnessMeta(a.harness);
      html += '<span class="edge-badge" data-h="' + escapeHtml(a.harness) + '" data-state="' + escapeHtml(a.state) + '">' + escapeHtml(meta.abbr) + "</span>";
    }
    html += "</span>";
    if (extra > 0) {
      html += '<span class="edge-plus">+' + extra + "</span>";
    }
    return html;
  }

  /* ===== 1. Production #agisland HUD & #agpop Renderer ===== */
  function renderHud() {
    const tree = api.getHudTree();
    els.hudRoots.innerHTML = "";

    for (const root of tree.activeRoots) {
      els.hudRoots.appendChild(buildHudTreeNode(root));
    }

    // Production .hud-folded chip lives inside .hud-roots (matching dashboard-hud.js)
    const folded = document.createElement("button");
    folded.type = "button";
    folded.className = "hud-folded";
    folded.id = "hud-folded-chip";
    folded.textContent = "+" + tree.counts.ended;
    folded.title = "완료/종료된 서브에이전트 " + tree.counts.ended + "개 (클릭하여 #agpop 펼치기)";
    folded.addEventListener("mouseenter", () => {
      showHudTooltip(folded, "완료/종료 에이전트 " + tree.counts.ended + "개 (sage-reviewer, pi-drawer-scan, agy-sym-scan, codex-test-fail). 클릭하여 #agpop 펼치기.");
    });
    folded.addEventListener("mouseleave", hideHudTooltip);
    folded.addEventListener("click", (e) => {
      e.stopPropagation();
      setAgislandMode("full");
    });
    els.hudRoots.appendChild(folded);
    hudFoldedChipEl = folded;

    els.agpRunCnt.textContent = "실행 중 " + tree.counts.running;
    els.agpEndCnt.textContent = "완료 " + tree.counts.ended;

    renderAgpop(tree);
    requestAnimationFrame(drawHudLines);
  }

  function buildHudTreeNode(agent) {
    const wrap = document.createElement("div");
    wrap.className = "tree-node";

    const slot = document.createElement("div");
    slot.className = "node-slot";

    const meta = api.getHarnessMeta(agent.harness);
    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = "hud-node";
    btn.setAttribute("data-id", agent.id);
    btn.setAttribute("data-reply-id", agent.replyId);
    btn.setAttribute("data-state", agent.state);
    btn.setAttribute("aria-label", agent.name + " (" + meta.label + " · " + agent.state + ")");
    btn.innerHTML =
      '<span class="hud-ring" aria-hidden="true"></span>' +
      '<span class="hud-emblem" data-h="' + escapeHtml(agent.harness) + '">' + escapeHtml(meta.abbr) + "</span>";

    btn.addEventListener("mouseenter", () => showHudTooltip(btn, agent.name + " · " + agent.role + " (" + agent.state + ")"));
    btn.addEventListener("mouseleave", hideHudTooltip);
    btn.addEventListener("click", (e) => {
      e.stopPropagation();
      openHudAgent(agent.id);
    });

    slot.appendChild(btn);
    wrap.appendChild(slot);

    if (agent.children && agent.children.length > 0) {
      const kids = document.createElement("div");
      kids.className = "tree-kids";
      for (const child of agent.children) {
        kids.appendChild(buildHudTreeNode(child));
      }
      wrap.appendChild(kids);
    }

    return wrap;
  }

  function drawHudLines() {
    const svg = els.hudLines;
    const canvasRect = els.hudCanvas.getBoundingClientRect();
    if (!canvasRect.width || !canvasRect.height) return;
    svg.setAttribute("width", String(Math.ceil(canvasRect.width)));
    svg.setAttribute("height", String(Math.ceil(canvasRect.height)));
    svg.innerHTML = "";

    const parents = els.hudRoots.querySelectorAll(".tree-node");
    for (const parentNode of parents) {
      const kidsWrap = parentNode.querySelector(":scope > .tree-kids");
      if (!kidsWrap) continue;
      const parentBtn = parentNode.querySelector(":scope > .node-slot > .hud-node");
      if (!parentBtn) continue;
      const pRect = parentBtn.getBoundingClientRect();
      const px = pRect.left + pRect.width / 2 - canvasRect.left;
      const py = pRect.bottom - canvasRect.top;

      const kidBtns = kidsWrap.querySelectorAll(":scope > .tree-node > .node-slot > .hud-node");
      for (const kb of kidBtns) {
        const kRect = kb.getBoundingClientRect();
        const kx = kRect.left + kRect.width / 2 - canvasRect.left;
        const ky = kRect.top - canvasRect.top;
        const midY = (py + ky) / 2;
        const path = document.createElementNS("http://www.w3.org/2000/svg", "path");
        path.setAttribute("d", "M" + px + " " + py + " C" + px + " " + midY + ", " + kx + " " + midY + ", " + kx + " " + ky);
        svg.appendChild(path);
      }
    }
  }

  function renderAgpop(tree) {
    const activeFlat = [];
    for (const r of tree.activeRoots) {
      activeFlat.push(r);
      if (r.children) {
        for (const c of r.children) activeFlat.push(c);
      }
    }

    let html = "";
    // Verbatim r-tree lead + running + ended + peers DOM structure
    html +=
      '<div class="agent root agp-lead tool">' +
      '  <details data-key="agent-lead">' +
      '    <summary class="agp-leadsum">' +
      '      <span class="amk"><span class="pulse"></span></span>' +
      '      <span class="aname">리드</span>' +
      '      <span class="phase tool">도구</span>' +
      '      <span class="agp-ltool"><span class="agp-tn">agent.spawn_playbook</span><span class="agp-det">codex-rail</span></span>' +
      '      <span class="agp-lmeta"><span>배치 6개</span><span class="agp-ico agp-chev"><svg class="i"><use href="#i-chev"/></svg></span></span>' +
      "    </summary>" +
      "  </details>" +
      "</div>";

    html +=
      '<section class="tgroup run agp-sec">' +
      '  <div class="agp-sechd"><span>실행 중</span><span class="agp-cnt">' + activeFlat.length + "</span></div>";
    for (const a of activeFlat) html += buildAgpCardHtml(a, true);
    html += "</section>";

    html +=
      '<section class="tgroup ended agp-sec">' +
      '  <div class="agp-sechd"><span>종료됨</span><span class="agp-cnt">' + tree.foldedEnded.length + "</span></div>";
    for (const a of tree.foldedEnded) html += buildAgpCardHtml(a, false);
    html += "</section>";

    html +=
      '<section class="pgroup agp-sec">' +
      '  <div class="agp-sechd"><svg class="i"><use href="#i-mail"/></svg><span>피어 리드</span><span class="agp-cnt">' + tree.peerLeads.length + "</span></div>";
    for (const p of tree.peerLeads) {
      html +=
        '<div class="peer live nophase labeled">' +
        '  <span class="amk"><span class="pdot"></span></span>' +
        '  <span class="pname">' + escapeHtml(p.address) + "</span>" +
        '  <span class="phost"><span class="host sm">' + escapeHtml(p.harness) + "</span></span>" +
        '  <span class="am"><span>' + escapeHtml(p.note) + "</span></span>" +
        "</div>";
    }
    html += "</section>";

    els.agpBody.innerHTML = html;
  }

  function buildAgpCardHtml(agent, isRunning) {
    const statusCls = isRunning ? "running" : (agent.state === "failed" ? "failed" : "done");
    const phasePill = isRunning
      ? '<span class="phase ' + escapeHtml(agent.state) + '">' + escapeHtml(agent.state) + "</span>"
      : '<span class="agp-epill' + (agent.state === "failed" ? " agp-bad" : "") + '">' + (agent.state === "failed" ? "실패" : "완료") + "</span>";
    const endMark = isRunning ? "" : '<span class="agp-emk">' + (agent.state === "failed" ? "✗" : "✓") + "</span>";
    return (
      '<div class="agent agp-card agp-d1 ' + statusCls + (agent.state === "permission" ? " agp-perm" : "") + '">' +
      '  <details data-key="agent-' + escapeHtml(agent.id) + '">' +
      '    <summary class="agp-sum">' +
      '      <span class="agp-r1">' +
               endMark +
      '        <span class="hb' + (isRunning ? "" : " sm") + '" data-h="' + escapeHtml(agent.harness) + '"></span>' +
      '        <span class="aname agp-label">' + escapeHtml(agent.name) + "</span>" +
      '        <span class="agp-r1r">' + phasePill + '<span class="agp-el">' + escapeHtml(agent.duration || agent.startedAt) + "</span></span>" +
      "      </span>" +
      '      <span class="agp-r2">' +
      '        <span class="agp-slug" data-reply-id="' + escapeHtml(agent.replyId) + '">' + escapeHtml(agent.replyId) + "</span>" +
      '        <span class="amodel agp-model">' + escapeHtml(agent.role) + "</span>" +
      "      </span>" +
      "    </summary>" +
      '    <ol class="brows">' +
      '      <li class="brow ' + (agent.state === "failed" ? "fail" : "done") + '">' +
      '        <span class="mk">' + (agent.state === "failed" ? "✗" : "✓") + "</span>" +
      '        <span class="bp"><span class="tool">' + escapeHtml(agent.lastTool) + '</span><span class="ba">' + escapeHtml(agent.summary) + "</span></span>" +
      "      </li>" +
      "    </ol>" +
      "  </details>" +
      "</div>"
    );
  }

  function showHudTooltip(anchorEl, text) {
    const rect = anchorEl.getBoundingClientRect();
    els.hudTooltip.textContent = text;
    els.hudTooltip.hidden = false;
    const tipRect = els.hudTooltip.getBoundingClientRect();
    const left = Math.max(8, Math.min(window.innerWidth - tipRect.width - 8, rect.left + rect.width / 2 - tipRect.width / 2));
    const top = Math.min(window.innerHeight - tipRect.height - 8, rect.bottom + 8);
    els.hudTooltip.style.left = left + "px";
    els.hudTooltip.style.top = top + "px";
  }

  function hideHudTooltip() {
    els.hudTooltip.hidden = true;
  }

  function setAgislandMode(mode) {
    els.agisland.setAttribute("data-mode", mode);
    els.agcompact.setAttribute("aria-expanded", mode === "full" ? "true" : "false");
    if (mode === "compact") {
      els.agpop.querySelectorAll(".agp-sync-flash").forEach((el) => el.classList.remove("agp-sync-flash"));
    }
  }

  function openHudAgent(agentId) {
    setAgislandMode("full");
    const details = els.agpop.querySelector('details[data-key="agent-' + CSS.escape(agentId) + '"]');
    if (!details) return;
    details.open = true;
    const card = details.closest(".agp-card") || details;
    card.scrollIntoView({ behavior: uiState.reducedMotion ? "auto" : "smooth", block: "nearest" });
    card.classList.remove("agp-sync-flash");
    void card.offsetWidth;
    card.classList.add("agp-sync-flash");
    setTimeout(() => card.classList.remove("agp-sync-flash"), 2200);
  }

  /* ===== 2. #agisland Yellow Overlay Light Sync ===== */
  function clearHudSync() {
    els.agisland.querySelectorAll(".hud-sync-pulse").forEach((el) => el.classList.remove("hud-sync-pulse"));
    els.hudSyncBanner.hidden = true;
  }

  function applyHudSync(agentIds) {
    clearHudSync();
    if (!agentIds || !agentIds.length) return;
    const matchedActiveNames = [];
    const matchedFoldedNames = [];

    for (const id of agentIds) {
      const agent = api.getAgent(id);
      if (!agent) continue;
      if (agent.active) {
        const node = els.hudRoots.querySelector('.hud-node[data-id="' + CSS.escape(id) + '"]');
        if (node) node.classList.add("hud-sync-pulse");
        matchedActiveNames.push(agent.name);
      } else {
        if (hudFoldedChipEl) hudFoldedChipEl.classList.add("hud-sync-pulse");
        matchedFoldedNames.push(agent.name);
      }
    }

    const parts = [];
    if (matchedActiveNames.length) parts.push("활성: " + matchedActiveNames.join(", "));
    if (matchedFoldedNames.length) parts.push("+4 완료 칩: " + matchedFoldedNames.join(", "));
    if (parts.length) {
      els.hudSyncText.textContent = parts.join(" · ");
      els.hudSyncBanner.hidden = false;
    }
  }

  /* ===== 3. Whiteboard-Only Engine (wbFoldSync / wbMergeSync / wbClusterSync) ===== */
  function syncWhiteboardOnly() {
    const isWb = uiState.viewMode === "whiteboard-only";

    // A) Mid-turn reply folding (a-mid -> clone inside t-1-turn drawer)
    const midReply = els.centries.querySelector('[data-entry="a-mid"]');
    const cloneSlot = els.centries.querySelector('[data-wb-clone-slot="t-1-turn"]');
    const foldedBadge = els.centries.querySelector('#centries [data-entry="t-1-turn"] [data-conv-turn-folded]');
    const foldedCount = els.centries.querySelector('#centries [data-entry="t-1-turn"] [data-conv-turn-folded-count]');
    if (midReply && cloneSlot) {
      cloneSlot.innerHTML = "";
      if (isWb) {
        midReply.setAttribute("data-wb-folded", "1");
        const inner = midReply.querySelector(".msg.fromlead");
        if (inner) {
          const clone = inner.cloneNode(true);
          clone.setAttribute("data-wb-clone", "1");
          clone.setAttribute("data-wb-clone-entry", "a-mid");
          cloneSlot.appendChild(clone);
        }
        if (foldedBadge) foldedBadge.hidden = false;
        if (foldedCount) foldedCount.textContent = " 1";
      } else {
        midReply.removeAttribute("data-wb-folded");
        if (foldedBadge) foldedBadge.hidden = true;
        if (foldedCount) foldedCount.textContent = "";
      }
    }

    // B) Adjacent multi-topic whiteboard card merge (wb-2a + wb-2b -> [data-wb-merged-card="1"])
    const existingMerged = els.centries.querySelector('[data-wb-merged-card="1"]');
    if (existingMerged) existingMerged.remove();
    const wb2a = els.centries.querySelector('[data-entry="wb-2a"]');
    const wb2b = els.centries.querySelector('[data-entry="wb-2b"]');
    if (wb2a && wb2b) {
      if (isWb) {
        wb2a.setAttribute("data-wb-merged", "1");
        wb2b.setAttribute("data-wb-merged", "1");
        const mergedEvents = parseEvents(wb2a).concat(parseEvents(wb2b));
        const merged = document.createElement("article");
        merged.className = "wbeffects wbupdate";
        merged.setAttribute("data-wb-merged-card", "1");
        merged.setAttribute("data-entry", "wb-merged-pair-1");
        merged.setAttribute("data-agent-events", JSON.stringify(mergedEvents));
        merged.innerHTML =
          '<div class="wbupdate-head"><b>화이트보드 업데이트 확정됨 (병합 2개 토픽)</b><time class="t">22:17..22:18</time></div>' +
          '<section class="wbupdate-topic" data-wb-topic="2103-hud-sync,2104-option-b">' +
          '  <div class="wbupdate-bar"><b>좌측 배지 HUD 동기화 &amp; Option B 요약 크롬 배지화</b><span class="wbupdate-key">2103-hud-sync · 2104-option-b</span><a href="#2104-option-b">토픽 ↗</a></div>' +
          '  <div class="wbupdate-rows">' +
          '    <div class="wbupdate-log-well">' +
          '      <div class="wbupdate-row wbupdate-log"><span class="wbupdate-l" aria-hidden="true">L</span><span class="wbupdate-text">좌측 배지 호버/포커스 시 매칭되는 활성 <code>.hud-node</code> 또는 완료 합산 <code>.hud-folded</code> 칩에 강한 노란색 점멸 표시.</span></div>' +
          '      <div class="wbupdate-row wbupdate-log"><span class="wbupdate-l" aria-hidden="true">L</span><span class="wbupdate-text">Option B는 접힌 턴/클러스터 요약 크롬을 콤팩트 배지로 접되 클릭 시 기존 <code>&lt;details&gt;</code> 감사 드로어를 인라인으로 재사용.</span></div>' +
          "    </div>" +
          '    <div class="wbupdate-items wbupdate-hydrated">' +
          '      <span class="wbupdate-qitem" data-wb-state="settled"><a class="wbupdate-item-id wbupdate-cap wbupdate-cls-technical" href="#item-2103"><span class="wbupdate-cap-id">(2103)</span><span class="wbupdate-cap-cls">기술</span><span class="wbupdate-cap-ttl">좌측 배지 호버 ↔ #agisland HUD 노란색 하이라이트 동기화</span><span class="wbupdate-cap-mark"><svg viewBox="0 0 16 16"><path d="M3 8.5l3.2 3.1L13 4.6"/></svg></span><span class="wbupdate-cap-arr" aria-hidden="true">↗</span></a></span>' +
          '      <span class="wbupdate-qitem" data-wb-state="open"><a class="wbupdate-item-id wbupdate-cap wbupdate-cls-policy" href="#item-2104"><span class="wbupdate-cap-id">(2104)</span><span class="wbupdate-cap-cls">정책</span><span class="wbupdate-cap-ttl">화이트보드 전용 모드 Option B 요약 크롬 배지화 채택 여부</span><span class="wbupdate-cap-arr" aria-hidden="true">↗</span></a></span>' +
          "    </div>" +
          "  </div>" +
          "</section>";
        wb2a.parentNode.insertBefore(merged, wb2a);
      } else {
        wb2a.removeAttribute("data-wb-merged");
        wb2b.removeAttribute("data-wb-merged");
      }
    }

    // C) Consecutive completed turns cluster (t-1, t-2, t-3 -> button.wb-turn-cluster)
    const oldCluster = els.centries.querySelector(".wb-turn-cluster");
    if (oldCluster) oldCluster.remove();
    const clusterMembers = Array.from(els.centries.querySelectorAll('[data-cluster-eligible="1"]'));
    for (const m of clusterMembers) {
      m.removeAttribute("data-wb-clustered");
      m.removeAttribute("data-wb-cluster-open");
    }

    if (isWb && clusterMembers.length >= 2) {
      const clusterEvents = [];
      let totalCalls = 0;
      let totalMails = 0;
      let totalTok = 0;
      for (const m of clusterMembers) {
        totalCalls += Number(m.getAttribute("data-turn-calls") || 0);
        totalMails += Number(m.getAttribute("data-turn-mails") || 0);
        totalTok += Number(m.getAttribute("data-turn-tok") || 0);
        const turnEl = m.matches("details.d-turn") ? m : m.querySelector("details.d-turn");
        if (turnEl) clusterEvents.push(...parseEvents(turnEl));
      }

      const uniqueAgents = uniqueAgentsFromEvents(clusterEvents);

      const clusterBtn = document.createElement("button");
      clusterBtn.type = "button";
      clusterBtn.className = "wb-turn-cluster";
      clusterBtn.setAttribute("data-wb-cluster-key", "cluster-1");
      clusterBtn.setAttribute("aria-expanded", uiState.clusterExpanded ? "true" : "false");
      clusterBtn.setAttribute("data-agent-events", JSON.stringify(clusterEvents));
      clusterBtn.innerHTML =
        '<span class="wbc-ico"><svg class="i"><use href="#i-layers"/></svg></span>' +
        '<span class="optb-inline-strip"><span class="optb-pill-hint">Audit &lt;details&gt;</span></span>' +
        '<span class="wbc-main">' +
        '  <span class="wbc-count">턴 ' + clusterMembers.length + "개</span>" +
        '  <span class="wbc-calls">도구 호출 ' + totalCalls + "회</span>" +
        '  <span class="wbc-mails">메일 ' + totalMails + "건</span>" +
        '  <span class="wbc-tok">+' + (totalTok / 1000).toFixed(1) + "k tok</span>" +
        "</span>" +
        '<span class="wbc-time">22:13..22:15</span>' +
        '<span class="wbc-chev"><svg class="i"><use href="#i-chev"/></svg></span>';

      clusterBtn.addEventListener("click", () => {
        uiState.clusterExpanded = !uiState.clusterExpanded;
        syncWhiteboardOnly();
        if (uiState.clusterExpanded && uiState.variant === "option-b") {
          const firstTurn = els.centries.querySelector('details[data-entry="t-1-turn"]');
          if (firstTurn) firstTurn.open = true;
        }
        syncEdgeRailAndMetrics();
      });

      clusterBtn.addEventListener("mouseenter", () => {
        if (uiState.variant === "option-b" && !uiState.clusterExpanded) {
          applyHudSync(uniqueAgents.map((a) => a.id));
        }
      });
      clusterBtn.addEventListener("mouseleave", () => {
        if (!els.edgePopover.matches(":hover")) clearHudSync();
      });

      clusterMembers[0].parentNode.insertBefore(clusterBtn, clusterMembers[0]);

      for (const m of clusterMembers) {
        if (uiState.clusterExpanded) {
          m.setAttribute("data-wb-cluster-open", "1");
        } else {
          m.setAttribute("data-wb-clustered", "1");
        }
      }
    }

    // D) Inline Option B drawer cue inside standalone collapsed turns (zero emblem duplication)
    els.centries.querySelectorAll("[data-optb-strip]").forEach((strip) => {
      strip.innerHTML = '<span class="optb-pill-hint">Drawer</span>';
    });

    if (els.wbonlyBtn) {
      els.wbonlyBtn.setAttribute("aria-pressed", isWb ? "true" : "false");
    }
  }

  /* ===== 4. Disclosure Sync (Collapsed <-> Expanded) ===== */
  function applyDisclosureState() {
    const expand = uiState.disclosure === "expanded";
    if (uiState.viewMode === "whiteboard-only") {
      uiState.clusterExpanded = expand;
      syncWhiteboardOnly();
    }

    els.convo.querySelectorAll('details.toolsline.d-turn[data-conv-turn="1"]').forEach((d) => {
      if (d.classList.contains("d-turn-live")) {
        d.open = true;
        return;
      }
      d.open = expand;
    });

    els.convo.querySelectorAll("details.d-summary.saved").forEach((d) => {
      d.open = expand;
    });
  }

  /* ===== 5. Left-Edge Subagent Activity Rail (Zero ScrollHeight Inflation) ===== */
  const anchorDomPool = new Map();

  function collectAnchors() {
    const anchors = [];
    if (uiState.variant === "current") return anchors;

    const convoRect = els.convo.getBoundingClientRect();

    function addAnchor(key, targetEl, events, opts) {
      if (!targetEl || !events.length) return;
      const rect = targetEl.getBoundingClientRect();
      if (rect.height === 0 && rect.width === 0) return;
      const y = Math.round(rect.top - convoRect.top + Math.min(4, Math.max(0, (rect.height - 22) / 2)));
      anchors.push({
        key,
        targetEl,
        events,
        y,
        isRowLevel: Boolean(opts && opts.isRowLevel),
        scopeLabel: (opts && opts.scopeLabel) || "Turn",
        hasFail: events.some((e) => e.action === "fail"),
        hasLive: Boolean(opts && opts.hasLive),
        onClickTarget: (opts && opts.onClickTarget) || null
      });
    }

    // 1) Collapsed WB cluster button
    const clusterBtn = els.centries.querySelector(".wb-turn-cluster");
    if (clusterBtn && clusterBtn.getAttribute("aria-expanded") === "false") {
      addAnchor("cluster-1", clusterBtn, parseEvents(clusterBtn), {
        scopeLabel: "턴 3개 클러스터",
        onClickTarget: () => {
          uiState.clusterExpanded = true;
          syncWhiteboardOnly();
          const firstTurn = els.centries.querySelector('details[data-entry="t-1-turn"]');
          if (firstTurn) firstTurn.open = true;
          syncEdgeRailAndMetrics();
        }
      });
    }

    // 2) Visible turns (completed, failed, live)
    const turns = els.convo.querySelectorAll('details.toolsline.d-turn[data-conv-turn="1"]');
    for (const turn of turns) {
      if (turn.closest('[data-wb-clustered="1"]')) continue;
      const turnEvents = parseEvents(turn);
      if (!turnEvents.length) continue;
      const turnEntry = turn.getAttribute("data-entry") || turn.getAttribute("data-turn-key") || "turn";
      const isLive = turn.classList.contains("d-turn-live");

      if (!turn.open) {
        const sum = turn.querySelector(":scope > summary");
        addAnchor("turn-" + turnEntry, sum || turn, turnEvents, {
          scopeLabel: isLive ? "라이브 턴" : (turn.classList.contains("d-turn-has-fail") ? "실패 턴" : "접힌 턴"),
          hasLive: isLive,
          onClickTarget: () => {
            turn.open = true;
            syncEdgeRailAndMetrics();
          }
        });
      } else {
        const rows = turn.querySelectorAll(".au-call-details[data-agent-id], .d-turn-mail-gap .mailline[data-agent-id]");
        if (rows.length) {
          rows.forEach((row, idx) => {
            const agentId = row.getAttribute("data-agent-id");
            const action = row.getAttribute("data-agent-action") || "send";
            const summaryEl = row.querySelector(":scope > summary") || row;
            const callId = summaryEl.getAttribute("data-call");
            const matchedEv = turnEvents.find((e) => e.agentId === agentId && e.action === action) || {
              agentId,
              action,
              at: "",
              detail: summaryEl.textContent.trim().slice(0, 80)
            };
            addAnchor("row-" + turnEntry + "-" + idx + "-" + agentId, summaryEl, [matchedEv], {
              isRowLevel: true,
              hasLive: isLive,
              scopeLabel: callId ? "도구 호출 (" + callId + ")" : "접힌 메일",
              onClickTarget: () => openHudAgent(agentId)
            });
          });
        } else {
          const sum = turn.querySelector(":scope > summary");
          addAnchor("turn-" + turnEntry, sum || turn, turnEvents, { scopeLabel: "턴", hasLive: isLive });
        }
      }
    }

    // 3) Subagent wake receipts (production top-level details.mailline[data-agent-events] or article.mail-block)
    els.centries.querySelectorAll("details.mailline[data-agent-events], article.mail-block[data-agent-events]").forEach((mb) => {
      if (mb.closest(".d-turn-drawer")) return;
      const entry = mb.getAttribute("data-entry") || "mail";
      const events = parseEvents(mb);
      const sum = mb.querySelector(":scope > summary") || mb;
      addAnchor("mail-" + entry, sum, events, {
        scopeLabel: "서브에이전트 보고",
        onClickTarget: () => {
          if (events[0]) openHudAgent(events[0].agentId);
        }
      });
    });

    // 4) Visible Whiteboard update cards (single & merged [data-wb-merged-card="1"])
    els.centries.querySelectorAll("article.wbeffects.wbupdate[data-agent-events]").forEach((wb) => {
      if (wb.getAttribute("data-wb-merged") === "1" || wb.getAttribute("data-wb-folded") === "1") return;
      const entry = wb.getAttribute("data-entry") || "wb";
      const isMerged = wb.getAttribute("data-wb-merged-card") === "1";
      addAnchor("wb-" + entry, wb, parseEvents(wb), {
        scopeLabel: isMerged ? "병합 화이트보드 카드" : "화이트보드 카드",
        onClickTarget: () => {
          const evs = parseEvents(wb);
          if (evs[0]) openHudAgent(evs[0].agentId);
        }
      });
    });

    // 5) Approval box (#apbox)
    const apbox = document.getElementById("apbox");
    if (apbox && !apbox.hidden) {
      const evs = parseEvents(apbox);
      addAnchor("apbox-main", apbox, evs, {
        scopeLabel: "승인 요청",
        hasLive: true,
        onClickTarget: () => {
          if (evs[0]) openHudAgent(evs[0].agentId);
        }
      });
    }

    return anchors;
  }

  function renderEdgeRail() {
    if (uiState.variant === "current") {
      els.edgeClip.innerHTML = "";
      anchorDomPool.clear();
      return;
    }

    const anchors = collectAnchors();
    const convoH = els.convo.clientHeight;
    const activeKeys = new Set();

    for (const a of anchors) {
      activeKeys.add(a.key);
      let node = anchorDomPool.get(a.key);
      if (!node) {
        node = document.createElement("div");
        node.className = "edge-anchor";
        node.setAttribute("data-anchor-key", a.key);
        els.edgeClip.appendChild(node);
        anchorDomPool.set(a.key, node);
      }

      const uniqueAgents = uniqueAgentsFromEvents(a.events);
      const act = dominantAction(a.events);
      const offscreen = a.y < -28 || a.y > convoH + 12;

      node.classList.toggle("is-offscreen", offscreen);
      node.classList.toggle("is-row-level", a.isRowLevel);
      node.style.transform = "translateY(" + a.y + "px)";

      const sig = a.key + "|" + uniqueAgents.map((x) => x.id + ":" + x.state).join(",") + "|" + act + "|" + a.events.length;
      if (node.getAttribute("data-sig") !== sig) {
        node.setAttribute("data-sig", sig);
        const btn = document.createElement("button");
        btn.type = "button";
        btn.className = "edge-cluster" + (a.hasFail ? " has-fail" : "") + (a.hasLive ? " has-live" : "");
        btn.setAttribute("aria-label", a.scopeLabel + ": " + uniqueAgents.map((x) => x.name).join(", "));
        btn.innerHTML =
          renderMiniEmblemsHtml(uniqueAgents, 2) +
          '<span class="edge-act" data-act="' + escapeHtml(act) + '" title="' + escapeHtml(ACTION_LABELS[act]) + '">' + escapeHtml(ACTION_GLYPHS[act]) + "</span>";

        const agentIds = uniqueAgents.map((x) => x.id);

        const enterHandler = () => {
          clearTimeout(uiState.popoverHideTimer);
          uiState.activeSyncKey = a.key;
          applyHudSync(agentIds);
          showEdgePopover(btn, a, uniqueAgents);
        };
        const leaveHandler = () => schedulePopoverHide();

        btn.addEventListener("mouseenter", enterHandler);
        btn.addEventListener("focus", enterHandler);
        btn.addEventListener("mouseleave", leaveHandler);
        btn.addEventListener("blur", () => {
          setTimeout(() => {
            if (!els.edgePopover.contains(document.activeElement)) schedulePopoverHide();
          }, 80);
        });
        btn.addEventListener("click", (e) => {
          e.stopPropagation();
          hideEdgePopover();
          if (a.onClickTarget) a.onClickTarget();
          const hasCompleted = uniqueAgents.some((ag) => !ag.active);
          if (uniqueAgents.length === 1) {
            openHudAgent(uniqueAgents[0].id);
          } else if (hasCompleted && uiState.variant !== "option-b") {
            const firstCompleted = uniqueAgents.find((ag) => !ag.active);
            if (firstCompleted) openHudAgent(firstCompleted.id);
          }
        });

        node.innerHTML = "";
        node.appendChild(btn);
      }
    }

    for (const [key, dom] of anchorDomPool.entries()) {
      if (!activeKeys.has(key)) {
        dom.remove();
        anchorDomPool.delete(key);
      }
    }
  }

  function showEdgePopover(anchorBtn, anchorInfo, uniqueAgents) {
    const pop = els.edgePopover;
    const hasFolded = uniqueAgents.some((a) => !a.active);
    let html =
      '<div class="ep-hd">' +
      "  <span>서브에이전트 활동 (" + anchorInfo.events.length + ")</span>" +
      '  <span class="ep-scope">' + escapeHtml(anchorInfo.scopeLabel) + "</span>" +
      "</div>" +
      '<div class="ep-list">';

    for (const ev of anchorInfo.events) {
      const agent = api.getAgent(ev.agentId);
      if (!agent) continue;
      const meta = api.getHarnessMeta(agent.harness);
      const stateTag = agent.active ? agent.state : "완료 (+4 접힘)";
      html +=
        '<button type="button" class="ep-item" data-ep-agent="' + escapeHtml(agent.id) + '">' +
        '  <span class="edge-badge" data-h="' + escapeHtml(agent.harness) + '" data-state="' + escapeHtml(agent.state) + '" style="margin-top:2px">' + escapeHtml(meta.abbr) + "</span>" +
        '  <span class="ep-item-main">' +
        '    <span class="ep-item-r1">' +
        "      <span>" + escapeHtml(agent.name) + "</span>" +
        '      <span class="ep-act-pill ' + escapeHtml(ev.action) + '">' + escapeHtml(ev.action) + "</span>" +
        '      <span style="margin-left:auto;font-size:10px;color:var(--wb-muted-fg)">' + escapeHtml(stateTag) + "</span>" +
        "    </span>" +
        '    <span class="ep-item-r2">' + escapeHtml(ev.detail) + "</span>" +
        "  </span>" +
        "</button>";
    }
    html += "</div>";
    html +=
      '<div class="ep-foot">' +
      "  <span><b>#agisland 동기화</b> &middot; " + (hasFolded ? "클릭 시 #agpop 오픈 &amp; 플래시" : "활성 노드에 노란색 점멸") + "</span>" +
      "</div>";

    pop.innerHTML = html;
    pop.hidden = false;

    pop.querySelectorAll("[data-ep-agent]").forEach((itemBtn) => {
      itemBtn.addEventListener("click", () => {
        const id = itemBtn.getAttribute("data-ep-agent");
        hideEdgePopover();
        openHudAgent(id);
      });
    });

    const rect = anchorBtn.getBoundingClientRect();
    const popRect = pop.getBoundingClientRect();
    let left = rect.right + 10;
    if (left + popRect.width > window.innerWidth - 10) {
      left = Math.max(10, window.innerWidth - popRect.width - 10);
    }
    let top = rect.top - 6;
    if (top + popRect.height > window.innerHeight - 10) {
      top = Math.max(54, window.innerHeight - popRect.height - 10);
    }
    pop.style.left = left + "px";
    pop.style.top = top + "px";
  }

  function schedulePopoverHide() {
    clearTimeout(uiState.popoverHideTimer);
    uiState.popoverHideTimer = setTimeout(() => hideEdgePopover(), 180);
  }

  function hideEdgePopover() {
    els.edgePopover.hidden = true;
    uiState.activeSyncKey = null;
    clearHudSync();
  }

  els.edgePopover.addEventListener("mouseenter", () => clearTimeout(uiState.popoverHideTimer));
  els.edgePopover.addEventListener("mouseleave", () => schedulePopoverHide());

  /* ===== 6. ScrollHeight Delta Verification Metric ===== */
  function updateScrollHeightMetric() {
    const prevVariant = els.body.getAttribute("data-variant");
    const activeH = els.convo.scrollHeight;

    els.body.setAttribute("data-variant", "current");
    const baselineH = els.convo.scrollHeight;
    els.body.setAttribute("data-variant", prevVariant);

    const delta = activeH - baselineH;
    els.scrollMetric.classList.toggle("saved", delta < 0);
    if (delta === 0) {
      els.scrollDeltaVal.textContent = "0px (zero inflation)";
    } else if (delta < 0) {
      els.scrollDeltaVal.textContent = delta + "px (chrome saved)";
    } else {
      els.scrollDeltaVal.textContent = "+" + delta + "px";
    }
  }

  let rafPending = false;
  function scheduleEdgeRailUpdate() {
    if (rafPending) return;
    rafPending = true;
    requestAnimationFrame(() => {
      rafPending = false;
      renderEdgeRail();
    });
  }

  function syncEdgeRailAndMetrics() {
    requestAnimationFrame(() => {
      renderEdgeRail();
      updateScrollHeightMetric();
      renderCoverageList();
    });
  }

  /* ===== 7. Element Coverage Checklist Drawer ===== */
  function renderCoverageList() {
    const items = api.getCoverageInventory();
    let presentCount = 0;
    let html = "";

    for (const item of items) {
      let count = 0;
      try {
        count = document.querySelectorAll(item.selector).length;
      } catch (_e) {
        count = 1;
      }
      if (count > 0) presentCount++;
      html +=
        '<button type="button" class="cov-item" data-cov-id="' + escapeHtml(item.id) + '">' +
        '  <div class="cov-item-top">' +
        '    <span class="cov-num">' + item.num + "</span>" +
        '    <span class="cov-title">' + escapeHtml(item.title) + "</span>" +
        '    <span class="cov-dom-badge">' + (count > 0 ? "\u2713 " + count + " in DOM" : "switch mode") + "</span>" +
        "  </div>" +
        '  <div class="cov-sel">' + escapeHtml(item.selector) + "</div>" +
        '  <div class="cov-desc">' + escapeHtml(item.desc) + "</div>" +
        "</button>";
    }

    els.covList.innerHTML = html;
    els.covCountBadge.textContent = presentCount + "/" + items.length;
    els.covDrawerSummary.textContent = presentCount + " / " + items.length + " verified";

    els.covList.querySelectorAll(".cov-item").forEach((btn) => {
      btn.addEventListener("click", () => {
        const id = btn.getAttribute("data-cov-id");
        const found = items.find((x) => x.id === id);
        if (found) jumpToCoverageItem(found);
      });
    });
  }

  function jumpToCoverageItem(item) {
    if (item.needsWhiteboardOnly && uiState.viewMode !== "whiteboard-only") {
      setViewMode("whiteboard-only");
    }
    if (item.needsExpand) {
      const t4 = els.centries.querySelector('details[data-entry="t-4"]');
      if (t4) t4.open = true;
      syncEdgeRailAndMetrics();
    }

    requestAnimationFrame(() => {
      let target = document.querySelector(item.targetSelector);
      if (item.id === "cov-9" && uiState.viewMode === "whiteboard-only") {
        target = document.querySelector('[data-wb-merged-card="1"]') || target;
      }
      if (!target) return;

      document.querySelectorAll(".cov-spotlight").forEach((el) => el.classList.remove("cov-spotlight"));
      target.scrollIntoView({ behavior: uiState.reducedMotion ? "auto" : "smooth", block: "center" });
      target.classList.add("cov-spotlight");
      setTimeout(() => target.classList.remove("cov-spotlight"), 2200);
      scheduleEdgeRailUpdate();
    });
  }

  /* ===== 8. Harness Controls & Interactive Callbacks ===== */
  function setViewMode(mode) {
    uiState.viewMode = mode;
    els.body.setAttribute("data-view-mode", mode);
    document.querySelectorAll("[data-view-btn]").forEach((b) => {
      b.setAttribute("aria-pressed", b.getAttribute("data-view-btn") === mode ? "true" : "false");
    });
    els.cheadModeChip.textContent = mode === "whiteboard-only" ? "화이트보드 전용" : "일반 대화";
    syncWhiteboardOnly();
    syncEdgeRailAndMetrics();
  }

  function setVariant(variant) {
    uiState.variant = variant;
    els.body.setAttribute("data-variant", variant);
    document.querySelectorAll("[data-variant-btn]").forEach((b) => {
      b.setAttribute("aria-pressed", b.getAttribute("data-variant-btn") === variant ? "true" : "false");
    });
    const labels = { current: "현재 (Current)", "option-a": "Option A", "option-b": "Option B" };
    els.cheadVariantChip.textContent = labels[variant] || variant;
    syncEdgeRailAndMetrics();
  }

  function setDisclosure(disc) {
    uiState.disclosure = disc;
    els.body.setAttribute("data-disclosure", disc);
    document.querySelectorAll("[data-disc-btn]").forEach((b) => {
      b.setAttribute("aria-pressed", b.getAttribute("data-disc-btn") === disc ? "true" : "false");
    });
    applyDisclosureState();
    syncEdgeRailAndMetrics();
  }

  function setViewport(vp) {
    uiState.viewport = vp;
    els.body.setAttribute("data-viewport", vp);
    document.querySelectorAll("[data-vp-btn]").forEach((b) => {
      b.setAttribute("aria-pressed", b.getAttribute("data-vp-btn") === vp ? "true" : "false");
    });
    requestAnimationFrame(() => {
      drawHudLines();
      syncEdgeRailAndMetrics();
    });
  }

  function setTheme(theme) {
    uiState.theme = theme;
    els.root.setAttribute("data-theme", theme === "light" ? "light" : "dark");
    document.querySelectorAll("[data-theme-btn]").forEach((b) => {
      b.setAttribute("aria-pressed", b.getAttribute("data-theme-btn") === theme ? "true" : "false");
    });
  }

  function wireControls() {
    document.querySelectorAll("[data-view-btn]").forEach((b) => {
      b.addEventListener("click", () => setViewMode(b.getAttribute("data-view-btn")));
    });
    document.querySelectorAll("[data-variant-btn]").forEach((b) => {
      b.addEventListener("click", () => setVariant(b.getAttribute("data-variant-btn")));
    });
    document.querySelectorAll("[data-disc-btn]").forEach((b) => {
      b.addEventListener("click", () => setDisclosure(b.getAttribute("data-disc-btn")));
    });
    document.querySelectorAll("[data-vp-btn]").forEach((b) => {
      b.addEventListener("click", () => setViewport(b.getAttribute("data-vp-btn")));
    });
    document.querySelectorAll("[data-theme-btn]").forEach((b) => {
      b.addEventListener("click", () => setTheme(b.getAttribute("data-theme-btn")));
    });

    if (els.wbonlyBtn) {
      els.wbonlyBtn.addEventListener("click", () => {
        setViewMode(uiState.viewMode === "whiteboard-only" ? "normal" : "whiteboard-only");
      });
    }
    if (els.sbadge) {
      els.sbadge.addEventListener("click", () => {
        const isFull = els.agisland.getAttribute("data-mode") === "full";
        setAgislandMode(isFull ? "compact" : "full");
      });
    }
    if (els.convoBottomBtn) {
      els.convoBottomBtn.addEventListener("click", () => {
        els.convo.scrollTo({ top: els.convo.scrollHeight, behavior: uiState.reducedMotion ? "auto" : "smooth" });
      });
    }

    els.reducedMotionChk.addEventListener("change", () => {
      uiState.reducedMotion = els.reducedMotionChk.checked;
      if (uiState.reducedMotion) {
        els.root.setAttribute("data-reduced-motion", "true");
      } else {
        els.root.removeAttribute("data-reduced-motion");
      }
    });

    els.covToggleBtn.addEventListener("click", () => {
      const opening = els.covDrawer.hidden;
      els.covDrawer.hidden = !opening;
      els.covToggleBtn.setAttribute("aria-expanded", opening ? "true" : "false");
      if (opening) renderCoverageList();
    });
    els.covCloseBtn.addEventListener("click", () => {
      els.covDrawer.hidden = true;
      els.covToggleBtn.setAttribute("aria-expanded", "false");
    });

    els.agcompact.addEventListener("click", () => {
      const isFull = els.agisland.getAttribute("data-mode") === "full";
      setAgislandMode(isFull ? "compact" : "full");
    });
    els.agcompact.addEventListener("keydown", (e) => {
      if (e.key === "Enter" || e.key === " ") {
        e.preventDefault();
        const isFull = els.agisland.getAttribute("data-mode") === "full";
        setAgislandMode(isFull ? "compact" : "full");
      }
    });
    els.agpCloseBtn.addEventListener("click", () => setAgislandMode("compact"));

    els.convo.addEventListener("scroll", scheduleEdgeRailUpdate, { passive: true });
    window.addEventListener("resize", () => {
      drawHudLines();
      scheduleEdgeRailUpdate();
    });
    els.convo.addEventListener("toggle", (e) => {
      if (e.target && e.target.tagName === "DETAILS") {
        syncEdgeRailAndMetrics();
      }
    }, true);

    els.centries.querySelectorAll("details.toolsline.d-turn[data-agent-events] > summary").forEach((sum) => {
      sum.addEventListener("mouseenter", () => {
        if (uiState.variant === "option-b" && uiState.viewMode === "whiteboard-only") {
          const turn = sum.parentElement;
          if (turn && !turn.open) {
            const agents = uniqueAgentsFromEvents(parseEvents(turn));
            applyHudSync(agents.map((a) => a.id));
          }
        }
      });
      sum.addEventListener("mouseleave", () => {
        if (!els.edgePopover.matches(":hover")) clearHudSync();
      });
    });

    // Audit call inspector modal
    els.convo.addEventListener("click", (e) => {
      const btn = e.target.closest("[data-open-call]");
      if (!btn) return;
      const callId = btn.getAttribute("data-open-call");
      const call = api.getAuditCall(callId);
      if (!call) return;
      els.auditModalTitle.textContent = call.tool + " (" + call.id + ")";
      els.auditModalBody.innerHTML =
        "<div><b>Status:</b> " + escapeHtml(call.status) + " &middot; <b>Duration:</b> " + escapeHtml(call.dur) + " &middot; <b>Tokens:</b> " + escapeHtml(call.tok) + "</div>" +
        "<div><b>Input</b></div><pre>" + escapeHtml(call.input) + "</pre>" +
        "<div><b>Output</b></div><pre>" + escapeHtml(call.output) + "</pre>";
      els.auditModalBg.hidden = false;
    });
    els.auditModalClose.addEventListener("click", () => { els.auditModalBg.hidden = true; });
    els.auditModalBg.addEventListener("click", (e) => {
      if (e.target === els.auditModalBg) els.auditModalBg.hidden = true;
    });

    // Interactive Approval card buttons
    const apAllow = document.getElementById("btn-ap-allow");
    const apDeny = document.getElementById("btn-ap-deny");
    const apReset = document.getElementById("btn-ap-reset");
    const apDesc = document.getElementById("ap-desc");
    apAllow.addEventListener("click", () => {
      api.resolveApproval("allow");
      apDesc.innerHTML = "허용됨 &mdash; <b>werk-guard</b>가 검증 명령을 재개했습니다 (HUD 상태: <code>thinking</code>).";
      apAllow.hidden = true;
      apDeny.hidden = true;
      apReset.hidden = false;
      renderHud();
      syncEdgeRailAndMetrics();
    });
    apDeny.addEventListener("click", () => {
      api.resolveApproval("deny");
      apDesc.innerHTML = "거부됨 &mdash; <b>werk-guard</b>가 대기 상태로 전환되었습니다 (HUD 상태: <code>holding</code>).";
      apAllow.hidden = true;
      apDeny.hidden = true;
      apReset.hidden = false;
      renderHud();
      syncEdgeRailAndMetrics();
    });
    apReset.addEventListener("click", () => {
      api.resetApproval();
      apDesc.innerHTML = "서브에이전트 <b>werk-guard</b>가 드라이런 푸시 검증 명령 실행 승인을 요청했습니다.";
      apAllow.hidden = false;
      apDeny.hidden = false;
      apReset.hidden = true;
      renderHud();
      syncEdgeRailAndMetrics();
    });

    const qcDesc = document.getElementById("qc-desc");
    document.getElementById("btn-qc-switch").addEventListener("click", () => {
      api.resolveQuota("switched");
      qcDesc.textContent = "폴백 티어로 전환되었습니다 (자동 재개 예약 해제).";
    });
    document.getElementById("btn-qc-cancel").addEventListener("click", () => {
      api.resolveQuota("cancelled");
      qcDesc.textContent = "자동 재개 예약이 취소되었습니다 (배너는 감사 확인을 위해 유지됨).";
    });

    const heldMsg = document.getElementById("held-user-msg");
    document.getElementById("btn-held-steer").addEventListener("click", () => {
      api.resolveHeldMessage("steered");
      const tag = heldMsg.querySelector(".heldtag");
      if (tag) tag.textContent = "즉시 전달됨";
    });
    document.getElementById("btn-held-cancel").addEventListener("click", () => {
      api.resolveHeldMessage("cancelled");
      const tag = heldMsg.querySelector(".heldtag");
      if (tag) tag.textContent = "취소됨";
    });

    document.getElementById("btn-send-demo").addEventListener("click", () => {
      const inp = document.getElementById("ctext");
      if (!inp || !inp.value.trim()) return;
      inp.value = "";
      inp.placeholder = "모의 메시지 전송됨 — 상단 하네스 컨트롤로 Option B 상태를 비교해 보세요…";
    });
  }

  function init() {
    renderHud();
    wireControls();
    syncWhiteboardOnly();
    applyDisclosureState();
    syncEdgeRailAndMetrics();
  }

  init();
})();
