/* Interactive Mockup View Controller for Werkschaft (2104) Option B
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
    edgeRail: document.getElementById("convo-edge-rail"),
    edgeClip: document.getElementById("edge-rail-clip"),
    edgePopover: document.getElementById("edge-popover"),
    agisland: document.getElementById("agisland"),
    agcompact: document.getElementById("agcompact"),
    hudCanvas: document.getElementById("hud-canvas"),
    hudLines: document.getElementById("hud-lines"),
    hudRoots: document.getElementById("hud-roots"),
    hudFoldedChip: document.getElementById("hud-folded-chip"),
    hudFoldedCount: document.getElementById("hud-folded-count"),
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

  /* ===== Utilities ===== */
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
      html += '<span class="edge-badge" data-harness="' + escapeHtml(a.harness) + '" data-state="' + escapeHtml(a.state) + '">' + escapeHtml(meta.abbr) + "</span>";
    }
    html += "</span>";
    if (extra > 0) {
      html += '<span class="edge-plus">+' + extra + "</span>";
    }
    return html;
  }

  /* ===== 1. #agisland HUD & #agpop Renderer ===== */
  function renderHud() {
    const tree = api.getHudTree();
    els.hudRoots.innerHTML = "";

    for (const root of tree.activeRoots) {
      els.hudRoots.appendChild(buildHudTreeNode(root));
    }

    els.hudFoldedCount.textContent = "+" + tree.counts.ended;
    els.agpRunCnt.textContent = tree.counts.running + " active";
    els.agpEndCnt.textContent = tree.counts.ended + " ended";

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
      '<span class="hud-emblem" data-harness="' + escapeHtml(agent.harness) + '">' + escapeHtml(meta.abbr) + "</span>" +
      '<span class="hud-dot" aria-hidden="true"></span>';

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
    html +=
      '<div class="agp-lead agp-sec">' +
      '  <div class="agp-sec-title">Lead Session</div>' +
      '  <div class="agp-card" style="padding:7px 9px;display:flex;align-items:center;gap:8px">' +
      '    <span class="hud-emblem" data-harness="claude">Cl</span>' +
      '    <div><div class="agp-r1">devenv · Lead <span class="agp-badge run">tool</span></div><div class="agp-r2">develop &middot; 261204-feat-convo-left-edge-subagent-activity-badges</div></div>' +
      "  </div>" +
      "</div>";

    html += '<div class="tgroup run agp-sec"><div class="agp-sec-title">Active Subagents (' + activeFlat.length + ')</div><div class="agp-list">';
    for (const a of activeFlat) {
      html += buildAgpCardHtml(a, true);
    }
    html += "</div></div>";

    html += '<div class="tgroup ended agp-sec"><div class="agp-sec-title">Completed &amp; Ended (' + tree.foldedEnded.length + ')</div><div class="agp-list">';
    for (const a of tree.foldedEnded) {
      html += buildAgpCardHtml(a, false);
    }
    html += "</div></div>";

    html += '<div class="pgroup agp-sec"><div class="agp-sec-title">Peer Leads (' + tree.peerLeads.length + ')</div><div class="agp-list">';
    for (const p of tree.peerLeads) {
      const meta = api.getHarnessMeta(p.harness);
      html +=
        '<div class="agp-card" style="padding:6px 9px;display:flex;align-items:center;gap:8px">' +
        '  <span class="hud-emblem" data-harness="' + escapeHtml(p.harness) + '">' + escapeHtml(meta.abbr) + "</span>" +
        '  <div><div class="agp-r1">' + escapeHtml(p.address) + ' <span class="agp-badge">peer</span></div><div class="agp-r2">' + escapeHtml(p.note) + "</div></div>" +
        "</div>";
    }
    html += "</div></div>";

    els.agpBody.innerHTML = html;
  }

  function buildAgpCardHtml(agent, isRunning) {
    const meta = api.getHarnessMeta(agent.harness);
    const badgeCls = agent.state === "failed" ? "fail" : (agent.state === "permission" ? "perm" : (isRunning ? "run" : "ok"));
    return (
      '<details class="agp-card agp-d1' + (isRunning ? " running" : "") + '" data-key="agent-' + escapeHtml(agent.id) + '">' +
      "  <summary>" +
      '    <span class="hud-emblem" data-harness="' + escapeHtml(agent.harness) + '">' + escapeHtml(meta.abbr) + "</span>" +
      '    <div style="min-width:0;flex:1 1 auto">' +
      '      <div class="agp-r1">' + escapeHtml(agent.name) + ' <span class="agp-badge ' + badgeCls + '">' + escapeHtml(agent.state) + "</span></div>" +
      '      <div class="agp-r2">' + escapeHtml(agent.role) + " &middot; " + escapeHtml(agent.replyId) + "</div>" +
      "    </div>" +
      '    <svg class="i row-chevron"><use href="#i-chev"/></svg>' +
      "  </summary>" +
      '  <div class="agp-detail">' +
      "    <div><b>Summary:</b> " + escapeHtml(agent.summary) + "</div>" +
      "    <div><b>Last activity:</b> <code>" + escapeHtml(agent.lastTool) + "</code></div>" +
      "    <div><b>Started:</b> " + escapeHtml(agent.startedAt) + (agent.endedAt ? " &rarr; " + escapeHtml(agent.endedAt) + " (" + escapeHtml(agent.duration) + ")" : " (live)") + "</div>" +
      "  </div>" +
      "</details>"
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
    const card = els.agpop.querySelector('details[data-key="agent-' + CSS.escape(agentId) + '"]');
    if (!card) return;
    card.open = true;
    card.scrollIntoView({ behavior: uiState.reducedMotion ? "auto" : "smooth", block: "nearest" });
    card.classList.remove("agp-sync-flash");
    void card.offsetWidth; // restart animation cleanly
    card.classList.add("agp-sync-flash");
    setTimeout(() => {
      card.classList.remove("agp-sync-flash");
    }, 2200);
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
        els.hudFoldedChip.classList.add("hud-sync-pulse");
        matchedFoldedNames.push(agent.name);
      }
    }

    const parts = [];
    if (matchedActiveNames.length) parts.push("Active: " + matchedActiveNames.join(", "));
    if (matchedFoldedNames.length) parts.push("In +4 folded: " + matchedFoldedNames.join(", "));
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
    const foldedBadge = els.centries.querySelector('[data-conv-turn-folded-badge]');
    const foldedCount = els.centries.querySelector('[data-conv-turn-folded-count]');
    if (midReply && cloneSlot) {
      cloneSlot.innerHTML = "";
      if (isWb) {
        midReply.setAttribute("data-wb-folded", "1");
        const inner = midReply.querySelector(".msg.fromlead");
        if (inner) {
          const clone = inner.cloneNode(true);
          clone.setAttribute("data-wb-clone", "1");
          clone.setAttribute("data-wb-clone-entry", "a-mid");
          const mh = clone.querySelector(".mh");
          if (mh) {
            const tag = document.createElement("span");
            tag.className = "wb-clone-badge";
            tag.textContent = "Folded clone";
            mh.insertBefore(tag, mh.querySelector(".row-time"));
          }
          cloneSlot.appendChild(clone);
        }
        if (foldedBadge) foldedBadge.hidden = false;
        if (foldedCount) foldedCount.textContent = "1";
      } else {
        midReply.removeAttribute("data-wb-folded");
        if (foldedBadge) foldedBadge.hidden = true;
        if (foldedCount) foldedCount.textContent = "0";
      }
    }

    // B) Adjacent multi-topic whiteboard card merge (wb-2a + wb-2b -> [data-wb-merged-card="1"])
    const existingMerged = els.centries.querySelector('[data-wb-merged-card="1"]');
    if (existingMerged) existingMerged.remove();
    const wb2a = els.centries.querySelector('[data-entry="wb-2a"]');
    const wb2b = els.centries.querySelector('[data-entry="wb-2b"]');
    if (wb2a && wb2b) {
      if (isWb) {
        wb2a.setAttribute("data-wb-folded", "1");
        wb2b.setAttribute("data-wb-folded", "1");
        const mergedEvents = parseEvents(wb2a).concat(parseEvents(wb2b));
        const merged = document.createElement("article");
        merged.className = "wbeffects wbupdate";
        merged.setAttribute("data-wb-merged-card", "1");
        merged.setAttribute("data-entry", "wb-merged-pair-1");
        merged.setAttribute("data-agent-events", JSON.stringify(mergedEvents));
        merged.innerHTML =
          '<div class="wbupdate-head">' +
          '  <svg class="i" style="color:var(--wb-primary)"><use href="#i-layers"/></svg>' +
          "  <b>Whiteboard update</b>" +
          '  <span class="wbupdate-merged-tag">Merged 2 topics</span>' +
          '  <time class="t" style="margin-left:auto">21:14..21:16</time>' +
          "</div>" +
          '<section class="wbupdate-topic" data-wb-topic="2103-hud-sync,2104-option-b">' +
          '  <div class="wbupdate-bar"><span>Topics: 2103-hud-sync &amp; 2104-option-b</span><span class="chip wb-mode-chip">Coalesced</span></div>' +
          '  <div class="wbupdate-rows">' +
          '    <div class="wbupdate-log-well">' +
          '      <div class="wbupdate-log"><span class="wbupdate-l">L</span><span>Hovering left-edge badge triggers strong yellow light blink on active <code>.hud-node</code> or <code>.hud-folded</code> chip.</span></div>' +
          '      <div class="wbupdate-log"><span class="wbupdate-l">L</span><span>Option B folds collapsed turn/cluster summary chrome into compact badge strips while preserving inline <code>&lt;details&gt;</code> audit drawers.</span></div>' +
          "    </div>" +
          '    <div class="wbupdate-items wbupdate-hydrated">' +
          '      <span class="wbupdate-qitem"><a href="#q-2103" class="wbupdate-cap wbupdate-cls-technical wbupdate-settled">&#10003; 2103=a &middot; Yellow HUD sync</a></span>' +
          '      <span class="wbupdate-qitem"><a href="#q-2104" class="wbupdate-cap wbupdate-cls-policy">? 2104 &middot; Settle Option B chrome folding</a></span>' +
          "    </div>" +
          "  </div>" +
          "</section>";
        wb2a.parentNode.insertBefore(merged, wb2a);
      } else {
        wb2a.removeAttribute("data-wb-folded");
        wb2b.removeAttribute("data-wb-folded");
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
      const act = dominantAction(clusterEvents);

      const clusterBtn = document.createElement("button");
      clusterBtn.type = "button";
      clusterBtn.className = "wb-turn-cluster";
      clusterBtn.setAttribute("data-wb-cluster-key", "cluster-1");
      clusterBtn.setAttribute("aria-expanded", uiState.clusterExpanded ? "true" : "false");
      clusterBtn.setAttribute("data-agent-events", JSON.stringify(clusterEvents));
      clusterBtn.innerHTML =
        '<span class="wbc-ico"><svg class="i"><use href="#i-layers"/></svg></span>' +
        '<span class="optb-inline-strip">' +
          '<span class="optb-pill-hint">Audit &lt;details&gt;</span>' +
        "</span>" +
        '<span class="wbc-main">' +
        '  <span class="wbc-count">' + clusterMembers.length + " turns</span>" +
        '  <span class="wbc-calls">' + totalCalls + " calls</span>" +
        '  <span class="wbc-mails">' + totalMails + " mails</span>" +
        '  <span class="wbc-tok">' + (totalTok / 1000).toFixed(1) + "k tok</span>" +
        "</span>" +
        '<span class="wbc-time">21:06..21:11</span>' +
        '<svg class="i wbc-chev"><use href="#i-chev"/></svg>';

      clusterBtn.addEventListener("click", () => {
        uiState.clusterExpanded = !uiState.clusterExpanded;
        syncWhiteboardOnly();
        if (uiState.clusterExpanded && uiState.variant === "option-b") {
          // Immediately open first turn's real <details> audit drawer inline!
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
      // Tag action attr for popover parity
      clusterBtn.setAttribute("data-dominant-act", act);
    }

    // D) Populate inline Option B drawer cue inside standalone turns (no duplicate emblems)
    els.centries.querySelectorAll("[data-optb-strip]").forEach((strip) => {
      strip.innerHTML = '<span class="optb-pill-hint">Drawer</span>';
    });
  }

  /* ===== 4. Disclosure Sync (Collapsed <-> Expanded) ===== */
  function applyDisclosureState() {
    const expand = uiState.disclosure === "expanded";
    if (uiState.viewMode === "whiteboard-only") {
      uiState.clusterExpanded = expand;
      syncWhiteboardOnly();
    }

    // Toggle completed turns (keep live turn always open, keep failed turn open when expanded or user toggles)
    els.convo.querySelectorAll('details.toolsline.d-turn[data-conv-turn="1"]').forEach((d) => {
      if (d.classList.contains("d-turn-live")) {
        d.open = true;
        return;
      }
      if (d.classList.contains("d-turn-has-fail")) {
        d.open = expand;
        return;
      }
      d.open = expand;
    });

    // Also expand/collapse inner reasoning summaries & mail details subtly
    els.convo.querySelectorAll("details.d-summary.saved").forEach((d) => {
      d.open = expand;
    });
  }

  /* ===== 5. Left-Edge Subagent Activity Rail (Zero ScrollHeight Inflation) ===== */
  const anchorDomPool = new Map(); // anchorKey -> HTMLElement

  function collectAnchors() {
    const anchors = [];
    if (uiState.variant === "current") return anchors;

    const convoRect = els.convo.getBoundingClientRect();

    function addAnchor(key, targetEl, events, opts) {
      if (!targetEl || !events.length) return;
      const rect = targetEl.getBoundingClientRect();
      if (rect.height === 0 && rect.width === 0) return;
      const y = Math.round(rect.top - convoRect.top + Math.min(4, Math.max(0, (rect.height - 24) / 2)));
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
        scopeLabel: "3-turn cluster",
        onClickTarget: () => {
          uiState.clusterExpanded = true;
          syncWhiteboardOnly();
          const firstTurn = els.centries.querySelector('details[data-entry="t-1-turn"]');
          if (firstTurn) firstTurn.open = true;
          syncEdgeRailAndMetrics();
        }
      });
    }

    // 2) Visible turns (both completed, failed, and live)
    const turns = els.convo.querySelectorAll('details.toolsline.d-turn[data-conv-turn="1"]');
    for (const turn of turns) {
      if (turn.closest('[data-wb-clustered="1"]')) continue;
      const turnEvents = parseEvents(turn);
      if (!turnEvents.length) continue;
      const turnEntry = turn.getAttribute("data-entry") || turn.getAttribute("data-turn-key") || "turn";
      const isLive = turn.classList.contains("d-turn-live");

      if (!turn.open) {
        // Collapsed state -> single container-level anchor on summary row
        const sum = turn.querySelector(":scope > summary");
        addAnchor("turn-" + turnEntry, sum || turn, turnEvents, {
          scopeLabel: isLive ? "Live turn" : (turn.classList.contains("d-turn-has-fail") ? "Failed turn" : "Collapsed turn"),
          hasLive: isLive,
          onClickTarget: () => {
            turn.open = true;
            syncEdgeRailAndMetrics();
          }
        });
      } else {
        // Expanded state -> per-row anchoring on individual tool calls & folded mail items!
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
              scopeLabel: callId ? "Tool call (" + callId + ")" : "Folded mail",
              onClickTarget: () => openHudAgent(agentId)
            });
          });
        } else {
          const sum = turn.querySelector(":scope > summary");
          addAnchor("turn-" + turnEntry, sum || turn, turnEvents, { scopeLabel: "Turn", hasLive: isLive });
        }
      }
    }

    // 3) Independent mail blocks (subagent done/fail wake receipts)
    els.centries.querySelectorAll("article.mail-block[data-agent-events]").forEach((mb) => {
      const entry = mb.getAttribute("data-entry") || "mail";
      const events = parseEvents(mb);
      const sum = mb.querySelector("summary") || mb;
      addAnchor("mail-" + entry, sum, events, {
        scopeLabel: "Subagent wake receipt",
        onClickTarget: () => {
          if (events[0]) openHudAgent(events[0].agentId);
        }
      });
    });

    // 4) Visible Whiteboard update cards (single & merged [data-wb-merged-card="1"])
    els.centries.querySelectorAll("article.wbeffects.wbupdate[data-agent-events]").forEach((wb) => {
      if (wb.getAttribute("data-wb-folded") === "1") return;
      const entry = wb.getAttribute("data-entry") || "wb";
      const isMerged = wb.getAttribute("data-wb-merged-card") === "1";
      addAnchor("wb-" + entry, wb, parseEvents(wb), {
        scopeLabel: isMerged ? "Merged whiteboard card" : "Whiteboard card",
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
        scopeLabel: "Approval prompt",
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

      // Rebuild inner button only when event signature changes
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
        const leaveHandler = () => {
          schedulePopoverHide();
        };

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
          // If targeting a single completed agent (or non-Option-B click), also open #agpop & flash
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

    // Prune stale anchors cleanly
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
      "  <span>Subagent Activity (" + anchorInfo.events.length + ")</span>" +
      '  <span class="ep-scope">' + escapeHtml(anchorInfo.scopeLabel) + "</span>" +
      "</div>" +
      '<div class="ep-list">';

    for (const ev of anchorInfo.events) {
      const agent = api.getAgent(ev.agentId);
      if (!agent) continue;
      const meta = api.getHarnessMeta(agent.harness);
      const stateTag = agent.active ? agent.state : "ended (+4 folded)";
      html +=
        '<button type="button" class="ep-item" data-ep-agent="' + escapeHtml(agent.id) + '">' +
        '  <span class="edge-badge" data-harness="' + escapeHtml(agent.harness) + '" data-state="' + escapeHtml(agent.state) + '" style="margin-top:2px">' + escapeHtml(meta.abbr) + "</span>" +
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
      "  <span><b>#agisland synced</b> &middot; " + (hasFolded ? "click agent &rarr; open #agpop &amp; flash" : "yellow pulse on active node") + "</span>" +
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
    uiState.popoverHideTimer = setTimeout(() => {
      hideEdgePopover();
    }, 180);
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
    // Measure current variant scrollHeight vs "current" baseline without visual flicker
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
    els.cheadModeChip.textContent = mode === "whiteboard-only" ? "Whiteboard-Only" : "Normal Convo";
    syncWhiteboardOnly();
    syncEdgeRailAndMetrics();
  }

  function setVariant(variant) {
    uiState.variant = variant;
    els.body.setAttribute("data-variant", variant);
    document.querySelectorAll("[data-variant-btn]").forEach((b) => {
      b.setAttribute("aria-pressed", b.getAttribute("data-variant-btn") === variant ? "true" : "false");
    });
    const labels = { current: "Current", "option-a": "Option A", "option-b": "Option B" };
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
    if (theme === "light") {
      els.root.setAttribute("data-theme", "light");
    } else {
      els.root.removeAttribute("data-theme");
    }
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

    els.reducedMotionChk.addEventListener("change", () => {
      uiState.reducedMotion = els.reducedMotionChk.checked;
      if (uiState.reducedMotion) {
        els.root.setAttribute("data-reduced-motion", "true");
      } else {
        els.root.removeAttribute("data-reduced-motion");
      }
    });

    // Coverage drawer toggle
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

    // #agisland compact/full toggle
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
    els.hudFoldedChip.addEventListener("mouseenter", () => {
      showHudTooltip(els.hudFoldedChip, "4 completed/ended subagents (sage-reviewer, pi-drawer-scan, agy-sym-scan, codex-test-fail). Click to expand #agpop.");
    });
    els.hudFoldedChip.addEventListener("mouseleave", hideHudTooltip);
    els.hudFoldedChip.addEventListener("click", (e) => {
      e.stopPropagation();
      setAgislandMode("full");
    });
    els.agpCloseBtn.addEventListener("click", () => setAgislandMode("compact"));

    // Scroll & resize & native <details> toggle listeners for live badge rail repositioning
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

    // Hovering a folded Option B standalone turn pill also syncs #agisland yellow blink
    els.centries.querySelectorAll('details.toolsline.d-turn[data-agent-events] > summary').forEach((sum) => {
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
        '<div><b>Status:</b> ' + escapeHtml(call.status) + " &middot; <b>Duration:</b> " + escapeHtml(call.dur) + " &middot; <b>Tokens:</b> " + escapeHtml(call.tok) + "</div>" +
        '<div><b>Input</b></div><pre>' + escapeHtml(call.input) + "</pre>" +
        '<div><b>Output</b></div><pre>' + escapeHtml(call.output) + "</pre>";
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
      apDesc.innerHTML = "Approved &mdash; <b>werk-guard</b> resumed running dry-run verification (HUD node transitioned to <code>thinking</code>).";
      apAllow.hidden = true;
      apDeny.hidden = true;
      apReset.hidden = false;
      renderHud();
      syncEdgeRailAndMetrics();
    });
    apDeny.addEventListener("click", () => {
      api.resolveApproval("deny");
      apDesc.innerHTML = "Denied &mdash; <b>werk-guard</b> paused (HUD node transitioned to <code>holding</code>).";
      apAllow.hidden = true;
      apDeny.hidden = true;
      apReset.hidden = false;
      renderHud();
      syncEdgeRailAndMetrics();
    });
    apReset.addEventListener("click", () => {
      api.resetApproval();
      apDesc.innerHTML = "Subagent <b>werk-guard</b> requests permission to run a dry-run push verification command.";
      apAllow.hidden = false;
      apDeny.hidden = false;
      apReset.hidden = true;
      renderHud();
      syncEdgeRailAndMetrics();
    });

    // Interactive Quota card buttons
    const qcDesc = document.getElementById("qc-desc");
    document.getElementById("btn-qc-switch").addEventListener("click", () => {
      api.resolveQuota("switched");
      qcDesc.textContent = "Switched active fallback tier -> medium (auto-continuation disarmed).";
    });
    document.getElementById("btn-qc-cancel").addEventListener("click", () => {
      api.resolveQuota("cancelled");
      qcDesc.textContent = "Scheduled continuation cancelled (banner stays visible for audit confirmation).";
    });

    // Interactive Held message buttons
    const heldMsg = document.getElementById("held-user-msg");
    document.getElementById("btn-held-steer").addEventListener("click", () => {
      api.resolveHeldMessage("steered");
      const tag = heldMsg.querySelector(".heldtag");
      if (tag) tag.textContent = "Steered into live turn";
    });
    document.getElementById("btn-held-cancel").addEventListener("click", () => {
      api.resolveHeldMessage("cancelled");
      const tag = heldMsg.querySelector(".heldtag");
      if (tag) tag.textContent = "Cancelled";
    });

    // Composer demo feedback
    document.getElementById("btn-send-demo").addEventListener("click", () => {
      const inp = document.querySelector("#composer input");
      if (!inp || !inp.value.trim()) return;
      inp.value = "";
      inp.placeholder = "Mock message queued — use harness controls to inspect Option B states…";
    });
  }

  /* ===== Boot ===== */
  function init() {
    renderHud();
    wireControls();
    syncWhiteboardOnly();
    applyDisclosureState();
    syncEdgeRailAndMetrics();
  }

  init();
})();
