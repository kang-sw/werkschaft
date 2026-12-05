/* Interactive UI controller for Overview Side-Agents v3 mockup.
 * Preserves Layout A's wide horizontal telemetry ribbon geometry while
 * adopting Session Rail's calm monochrome/low-chroma tonal discipline,
 * SVG Context Window ring + compaction count, and tabular git/RAM telemetry.
 * Consumes window.MockOverviewV3Api (mock-api.js).
 */
(function () {
  "use strict";

  var doc = document;
  var root = doc.documentElement;
  var api = window.MockOverviewV3Api;

  var RING_RADIUS = 7;
  var RING_CIRCUMFERENCE = 2 * Math.PI * RING_RADIUS; // ~43.982

  var state = {
    tone: "a1", // "a1" | "a2" | "v2a"
    colsMode: "auto", // "auto" | "4" | "3" | "2" | "1"
    cols: "3", // resolved active column count "4" | "3" | "2" | "1"
    closedMode: "include", // "include" | "active"
    theme: "dark", // "dark" | "light"
    overviewOpen: true,
    activeTopicId: "topic-ticket-promo",
    previewTopicId: "topic-ticket-promo",
    selectedAgentId: null,
    topics: [],
    messages: [],
    rail: [],
    totalRamMb: 0
  };

  var previewTimer = 0;
  var hoverTopicId = null;

  var el = {
    viewport: doc.getElementById("mk-dash-viewport"),
    bayMeasure: doc.getElementById("mk-bay-measure"),
    railList: doc.getElementById("mk-rail-list"),
    railRunChip: doc.getElementById("mk-rail-run-chip"),
    convList: doc.getElementById("mk-conv-list"),
    bcol: doc.getElementById("bcol"),
    toolbar: doc.getElementById("mk-board-toolbar"),
    toolbarOvBtn: doc.getElementById("mk-toolbar-ov-btn"),
    boardList: doc.getElementById("mk-board-list"),
    previewStage: doc.getElementById("mk-preview-stage"),
    ovLayer: doc.getElementById("d-ov-layer"),
    ovScrim: doc.getElementById("d-ov-scrim"),
    ovPanel: doc.getElementById("d-ov-panel"),
    ovPanelBg: doc.getElementById("d-ov-panel-bg"),
    ovScroll: doc.getElementById("d-ov-scroll"),
    ovList: doc.getElementById("d-ov-list"),
    agentPop: doc.getElementById("d-ov-agent-pop"),
    apClose: doc.getElementById("ap-close"),
    apHb: doc.getElementById("ap-hb"),
    apRoleTag: doc.getElementById("ap-role-tag"),
    apRole: doc.getElementById("ap-role"),
    apHarnessTier: doc.getElementById("ap-harness-tier"),
    apCid: doc.getElementById("ap-cid"),
    apStatePill: doc.getElementById("ap-state-pill"),
    apStateTxt: doc.getElementById("ap-state-txt"),
    apTurns: doc.getElementById("ap-turns"),
    apElapsed: doc.getElementById("ap-elapsed"),
    apCtxRingHost: doc.getElementById("ap-ctx-ring-host"),
    apCtxVal: doc.getElementById("ap-ctx-val"),
    apCtxFill: doc.getElementById("ap-ctx-fill"),
    apWorktree: doc.getElementById("ap-worktree"),
    apBranch: doc.getElementById("ap-branch"),
    apRam: doc.getElementById("ap-ram"),
    apModel: doc.getElementById("ap-model"),
    apExecRow: doc.getElementById("ap-exec-row"),
    apExec: doc.getElementById("ap-exec"),
    apMailRow: doc.getElementById("ap-mail-row"),
    apMail: doc.getElementById("ap-mail"),
    apRel: doc.getElementById("ap-rel"),
    apWellLbl: doc.getElementById("ap-well-lbl"),
    apTool: doc.getElementById("ap-tool"),
    apSnippet: doc.getElementById("ap-snippet"),
    apInterrupt: doc.getElementById("ap-interrupt"),
    apInterruptLbl: doc.getElementById("ap-interrupt-lbl"),
    apJumpTopic: doc.getElementById("ap-jump-topic"),
    apJumpConvo: doc.getElementById("ap-jump-convo"),
    toast: doc.getElementById("mk-toast"),
    toastTitle: doc.getElementById("mk-toast-title"),
    toastMsg: doc.getElementById("mk-toast-msg"),
    toastReopen: doc.getElementById("mk-toast-reopen"),
    toastClose: doc.getElementById("mk-toast-close"),
    childBanner: doc.getElementById("mk-child-banner"),
    childHb: doc.getElementById("mk-child-hb"),
    childRole: doc.getElementById("mk-child-role"),
    childId: doc.getElementById("mk-child-id"),
    childDesc: doc.getElementById("mk-child-desc"),
    childBack: doc.getElementById("mk-child-back"),
    ovToggle: doc.getElementById("mk-ov-toggle"),
    botRam: doc.getElementById("mk-bot-ram"),
    botStat: doc.getElementById("mk-bot-stat"),
    botHint: doc.getElementById("mk-bot-hint")
  };

  /* ===== Formatting & DOM Helpers ===== */
  function elMk(tag, cls, text) {
    var node = doc.createElement(tag);
    if (cls) node.className = cls;
    if (text !== undefined && text !== null) node.textContent = text;
    return node;
  }

  function svgUse(id, cls) {
    var svg = doc.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("class", cls || "i");
    svg.setAttribute("aria-hidden", "true");
    var use = doc.createElementNS("http://www.w3.org/2000/svg", "use");
    use.setAttribute("href", "#" + id);
    svg.appendChild(use);
    return svg;
  }

  function formatDuration(sec) {
    var s = Math.max(0, Math.floor(sec || 0));
    var m = Math.floor(s / 60);
    var r = s % 60;
    if (m <= 0) return r + "s";
    return m + "m " + (r < 10 ? "0" : "") + r + "s";
  }

  function formatK(tokens) {
    return Math.round((tokens || 0) / 1000) + "k";
  }

  function ctxPercent(ag) {
    if (!ag.contextWindow) return 0;
    return Math.min(100, Math.max(1, Math.round((ag.contextTokens / ag.contextWindow) * 100)));
  }

  function ctxToneClass(pct) {
    if (pct >= 85) return "is-hot";
    if (pct >= 65) return "is-warm";
    return "";
  }

  function modifiedCount(dirty) {
    if (!dirty) return 0;
    return (dirty.modified || 0) + (dirty.staged || 0);
  }

  function formatDirtySummary(dirty) {
    if (!dirty) return "";
    var parts = [];
    if (dirty.modified) parts.push(dirty.modified + " modified");
    if (dirty.staged) parts.push(dirty.staged + " staged");
    if (dirty.untracked) parts.push(dirty.untracked + " untracked");
    return parts.join(", ");
  }

  function stateIcon(st) {
    var map = {
      implementing: "i-st-impl",
      researching: "i-st-research",
      discussing: "i-st-discuss",
      waiting: "i-st-wait",
      "awaiting-confirmation": "i-st-confirm",
      closed: "i-check"
    };
    return map[st] || "i-st-wait";
  }

  function badgeSpec(kind) {
    var map = {
      open: { icon: "i-ask", cls: "d-ov-badge-open" },
      done: { icon: "i-box-done", cls: "d-ov-badge-done" },
      held: { icon: "i-pause", cls: "d-ov-badge-held" },
      ack: { icon: "i-check", cls: "d-ov-badge-ack" }
    };
    return map[kind] || { icon: "i-ask", cls: "" };
  }

  function includeClosed() {
    return state.closedMode === "include";
  }

  function visibleChildren(ag) {
    var list = ag.children || [];
    if (includeClosed()) return list;
    return list.filter(function (ch) { return ch.status !== "closed"; });
  }

  function visibleAgents(topic) {
    return api.flattenTopicAgents(topic, includeClosed());
  }

  function countStats() {
    var running = 0;
    var failed = 0;
    var totalRam = 0;
    state.topics.forEach(function (t) {
      (t.agents || []).forEach(function (ag) {
        if (ag.status === "running") running += 1;
        if (ag.status === "failed") failed += 1;
        totalRam += ag.ramMb || 0;
        (ag.children || []).forEach(function (ch) {
          if (ch.status === "running") running += 1;
          if (ch.status === "failed") failed += 1;
          totalRam += ch.ramMb || 0;
        });
      });
    });
    return { running: running, failed: failed, totalRam: totalRam };
  }

  function showToast(title, msg, showReopen) {
    el.toastTitle.textContent = title;
    el.toastMsg.textContent = msg;
    el.toastReopen.hidden = !showReopen;
    el.toast.hidden = false;
  }

  function hideToast() {
    el.toast.hidden = true;
  }

  /* ===== Shared Telemetry Building Blocks ===== */
  function mkDot(ag) {
    var dot = elMk("span", "d-ov-ag-dot");
    dot.setAttribute("data-status", ag.status);
    dot.setAttribute("data-phase", ag.phase || "idle");
    return dot;
  }

  function mkElapsed(ag) {
    var sp = elMk("span", "ov3-elapsed", formatDuration(ag.elapsedSec));
    sp.setAttribute("data-elapsed-id", ag.id);
    return sp;
  }

  function mkSvgRing(pct) {
    var svg = doc.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("class", "ov3-ctx-svg");
    svg.setAttribute("viewBox", "0 0 20 20");
    svg.setAttribute("aria-hidden", "true");

    var track = doc.createElementNS("http://www.w3.org/2000/svg", "circle");
    track.setAttribute("class", "ov3-ctx-track-c");
    track.setAttribute("cx", "10");
    track.setAttribute("cy", "10");
    track.setAttribute("r", String(RING_RADIUS));
    svg.appendChild(track);

    var arc = doc.createElementNS("http://www.w3.org/2000/svg", "circle");
    arc.setAttribute("class", "ov3-ctx-arc");
    arc.setAttribute("cx", "10");
    arc.setAttribute("cy", "10");
    arc.setAttribute("r", String(RING_RADIUS));
    arc.setAttribute("stroke-dasharray", RING_CIRCUMFERENCE.toFixed(2));
    var offset = RING_CIRCUMFERENCE * (1 - Math.max(0, Math.min(100, pct)) / 100);
    arc.setAttribute("stroke-dashoffset", offset.toFixed(2));
    svg.appendChild(arc);

    return svg;
  }

  function mkContextRing(ag) {
    var pct = ctxPercent(ag);
    var comp = typeof ag.compactionCount === "number" ? ag.compactionCount : 0;
    var wrap = elMk("span", "ov3-ctx-ring-wrap " + ctxToneClass(pct));
    wrap.appendChild(mkSvgRing(pct));
    wrap.appendChild(elMk("span", "ov3-ctx-pct", pct + "%"));
    wrap.appendChild(elMk("span", "ov3-sep", "·"));
    wrap.appendChild(elMk("span", "ov3-ctx-comp", comp + "회 압축"));

    var tpsPart = ag.status === "running" && ag.outputTps > 0 ? " · " + Math.round(ag.outputTps) + " t/s" : "";
    wrap.title = "컨텍스트 윈도우 " + formatK(ag.contextTokens) + " / " + formatK(ag.contextWindow) + " (" + pct + "%) · " + comp + "회 압축" + tpsPart;
    return wrap;
  }

  function wireAgentClick(node, ag) {
    node.setAttribute("data-agent-id", ag.id);
    node.setAttribute("data-status", ag.status);
    node.setAttribute("data-phase", ag.phase || "idle");
    node.setAttribute("aria-expanded", state.selectedAgentId === ag.id ? "true" : "false");
    node.addEventListener("click", function (e) {
      e.stopPropagation();
      openAgentPopover(ag.id, node);
    });
  }

  /* ===== v3 Calm Wide Telemetry Ribbon Renderer (A1 & A2) ===== */
  function buildV3RibbonNode(ag, isChild) {
    var btn = elMk("button", isChild ? "ov3-interactive ov3-child-strip" : "ov3-interactive ov3-ribbon");
    btn.type = "button";
    wireAgentClick(btn, ag);

    // Row 1: Live Dot + Role + Label + Quiet Tier + Quiet Signals + Elapsed
    var r1 = elMk("div", "ov3-rib-r1");
    r1.appendChild(mkDot(ag));
    r1.appendChild(elMk("span", "ov3-role", ag.roleTag));
    r1.appendChild(elMk("span", "ov3-label", ag.label));

    var tier = elMk("span", "ov3-tier");
    var hb = elMk("span", "hb sm");
    hb.setAttribute("data-h", ag.harness);
    tier.appendChild(hb);
    var tierTxt = ag.tier + (ag.effort && ag.effort !== "medium" ? " · " + ag.effort : "");
    tier.appendChild(elMk("span", "", tierTxt));
    r1.appendChild(tier);

    if (ag.execJobs && (ag.execJobs.running > 0 || ag.execJobs.failed > 0)) {
      var isFail = ag.execJobs.failed > 0;
      var ex = elMk("span", "ov3-quiet-sig" + (isFail ? " is-fail" : ""));
      ex.appendChild(svgUse(isFail ? "i-alert" : "i-term"));
      ex.appendChild(elMk("span", "", isFail ? "exec 실패" : "exec " + ag.execJobs.running));
      ex.title = ag.execJobs.summary || "";
      r1.appendChild(ex);
    }
    if (ag.mail && (ag.mail.unread > 0 || ag.mail.held > 0)) {
      var ml = elMk("span", "ov3-quiet-sig");
      ml.appendChild(svgUse("i-mail"));
      ml.appendChild(elMk("span", "", ag.mail.unread > 0 ? "메일 " + ag.mail.unread : "보류 " + ag.mail.held));
      ml.title = ag.mail.latest || "";
      r1.appendChild(ml);
    }

    if (isChild) {
      var roTxt = ag.worktree && ag.worktree !== "read-only" ? ag.worktree : "읽기 전용";
      r1.appendChild(elMk("span", "ov3-child-meta", roTxt + " · RAM " + (ag.ramMb || 0) + "MB"));
    }

    r1.appendChild(mkElapsed(ag));
    btn.appendChild(r1);

    // Row 2 (Parent Ribbons): Aligned Tabular Git / Worktree / 0-IO Daemon RAM Telemetry
    if (!isChild) {
      var r2 = elMk("div", "ov3-rib-r2");
      var gitCluster = elMk("div", "ov3-git-cluster");
      var isRo = !ag.worktree || ag.worktree === "read-only";

      var wtEl = elMk("span", "ov3-wt");
      wtEl.appendChild(svgUse("i-folder"));
      wtEl.appendChild(elMk("span", "", isRo ? "읽기 전용" : ag.worktree));
      wtEl.title = isRo ? "워크트리: 읽기 전용" : "워크트리: " + ag.worktree;
      gitCluster.appendChild(wtEl);

      if (!isRo && ag.branch && ag.branch !== "read-only") {
        gitCluster.appendChild(elMk("span", "ov3-sep", "·"));
        var brEl = elMk("span", "ov3-br");
        brEl.appendChild(svgUse("i-branch"));
        brEl.appendChild(elMk("span", "", ag.branch));
        brEl.title = "브랜치: " + ag.branch;
        gitCluster.appendChild(brEl);
      }

      r2.appendChild(gitCluster);

      var counts = elMk("div", "ov3-git-counts");
      var mod = modifiedCount(ag.dirty);
      var modEl = elMk("span", "ov3-stat-item" + (mod > 0 ? " has-val" : ""));
      modEl.appendChild(svgUse("i-diff"));
      modEl.appendChild(elMk("span", "", "수정 " + mod));
      modEl.title = mod > 0 ? "수정된 파일 " + mod + "개" : "수정된 파일 없음";
      counts.appendChild(modEl);

      var commits = ag.commits || 0;
      var comEl = elMk("span", "ov3-stat-item" + (commits > 0 ? " has-val" : ""));
      comEl.appendChild(svgUse("i-commit"));
      comEl.appendChild(elMk("span", "", "커밋 " + commits));
      comEl.title = "브랜치 커밋 " + commits + "개";
      counts.appendChild(comEl);
      r2.appendChild(counts);

      var ramEl = elMk("span", "ov3-ram");
      ramEl.appendChild(svgUse("i-ram"));
      ramEl.appendChild(elMk("span", "", "RAM " + (ag.ramMb || 0) + "MB"));
      ramEl.title = "0-IO 데몬 RAM 스냅샷 (" + (ag.ramMb || 0) + " MB)";
      r2.appendChild(ramEl);

      btn.appendChild(r2);
    }

    // Bottom Status Line: Session Rail refined understated state + activity + SVG Context Ring
    var r3 = elMk("div", "ov3-rib-r3");
    var st = elMk("span", "ov3-state", ag.phaseLabel);
    st.setAttribute("data-status", ag.status);
    st.setAttribute("data-phase", ag.phase || "idle");
    r3.appendChild(st);
    r3.appendChild(elMk("span", "ov3-sep", "·"));
    r3.appendChild(elMk("span", "ov3-tool-tx", ag.toolPreview));
    r3.appendChild(mkContextRing(ag));
    btn.appendChild(r3);

    return btn;
  }

  /* ===== Comparison Renderer: v2 Original Layout A (v2a) ===== */
  function buildV2RibbonNode(ag, isChild) {
    var btn = elMk("button", isChild ? "ov3-interactive ov2-child-strip" : "ov3-interactive ov2-ribbon");
    btn.type = "button";
    wireAgentClick(btn, ag);

    var r1 = elMk("div", "ov2-rib-r1");
    r1.appendChild(mkDot(ag));

    var rtag = elMk("span", "ov2-role-tag", ag.roleTag);
    rtag.setAttribute("data-role", ag.roleTag);
    r1.appendChild(rtag);

    r1.appendChild(elMk("span", "ov2-label", ag.label));

    var tpill = elMk("span", "ov2-tier-pill");
    var hb = elMk("span", "hb sm");
    hb.setAttribute("data-h", ag.harness);
    tpill.appendChild(hb);
    tpill.appendChild(elMk("span", "", ag.tier + (ag.effort && ag.effort !== "medium" ? " · " + ag.effort : "")));
    r1.appendChild(tpill);

    if (!isChild || ag.branch !== "read-only") {
      var bpill = elMk("span", "ov2-branch-pill");
      bpill.appendChild(svgUse("i-branch"));
      bpill.appendChild(elMk("span", "ov2-branch-name", ag.branch));
      var dirty = formatDirtySummary(ag.dirty);
      if (dirty) bpill.appendChild(elMk("span", "ov2-dirty", "· " + dirty));
      r1.appendChild(bpill);
    }

    if (ag.execJobs && (ag.execJobs.running > 0 || ag.execJobs.failed > 0)) {
      var isFail = ag.execJobs.failed > 0;
      var ex = elMk("span", "ov2-sig-pill ov2-sig-exec" + (isFail ? " is-fail" : ""));
      ex.appendChild(svgUse(isFail ? "i-alert" : "i-term"));
      ex.appendChild(elMk("span", "", isFail ? "exec fail" : "exec " + ag.execJobs.running));
      r1.appendChild(ex);
    }
    if (ag.mail && (ag.mail.unread > 0 || ag.mail.held > 0)) {
      var ml = elMk("span", "ov2-sig-pill ov2-sig-mail");
      ml.appendChild(svgUse("i-mail"));
      ml.appendChild(elMk("span", "", ag.mail.unread > 0 ? "mail " + ag.mail.unread : "held " + ag.mail.held));
      r1.appendChild(ml);
    }

    r1.appendChild(mkElapsed(ag));
    btn.appendChild(r1);

    var r2 = elMk("div", "ov2-rib-r2");
    var ptag = elMk("span", "ov2-phase-tag", ag.v2PhaseLabel || ag.phaseLabel);
    ptag.setAttribute("data-status", ag.status);
    ptag.setAttribute("data-phase", ag.phase || "idle");
    r2.appendChild(ptag);
    r2.appendChild(elMk("span", "ov3-tool-tx", ag.toolPreview));

    var pct = ctxPercent(ag);
    var cwrap = elMk("span", "ov2-ctx-inline");
    var bar = elMk("span", "ov2-ctx-bar " + ctxToneClass(pct));
    var fill = elMk("i");
    fill.style.width = pct + "%";
    bar.appendChild(fill);
    cwrap.appendChild(bar);
    var lbl = state.cols === "2" ? pct + "%" : formatK(ag.contextTokens) + " / " + formatK(ag.contextWindow) + " · " + pct + "%";
    cwrap.appendChild(elMk("span", "", lbl));
    if (ag.status === "running" && ag.outputTps > 0 && state.cols !== "2") {
      var tps = elMk("span", "ov2-tps", Math.round(ag.outputTps) + " t/s");
      tps.setAttribute("data-tps-id", ag.id);
      cwrap.appendChild(tps);
    }
    r2.appendChild(cwrap);
    btn.appendChild(r2);

    return btn;
  }

  function renderRibbonPack(pack, agents) {
    var builder = state.tone === "v2a" ? buildV2RibbonNode : buildV3RibbonNode;
    agents.forEach(function (ag) {
      var group = elMk("div", "ov3-ribbon-group");
      group.appendChild(builder(ag, false));

      var children = visibleChildren(ag);
      if (children.length) {
        var chWrap = elMk("div", "ov3-ribbon-children");
        children.forEach(function (ch) {
          chWrap.appendChild(builder(ch, true));
        });
        group.appendChild(chWrap);
      }
      pack.appendChild(group);
    });
  }

  /* ===== 1-Col Inline Fallback Renderer ===== */
  function renderFallbackCards(container, agents) {
    agents.forEach(function (ag) {
      var card = elMk("button", "ov3-interactive ov3-fb-card");
      card.type = "button";
      wireAgentClick(card, ag);

      var r1 = elMk("div", "ov3-fb-r1");
      r1.appendChild(mkDot(ag));
      r1.appendChild(elMk("span", "ov3-role", ag.roleTag));
      r1.appendChild(elMk("span", "ov3-label", ag.label));
      r1.appendChild(mkElapsed(ag));
      card.appendChild(r1);

      var r2 = elMk("div", "ov3-fb-r2");
      var st = elMk("span", "ov3-state", ag.phaseLabel);
      st.setAttribute("data-status", ag.status);
      st.setAttribute("data-phase", ag.phase || "idle");
      r2.appendChild(st);
      r2.appendChild(elMk("span", "ov3-sep", "·"));
      r2.appendChild(elMk("span", "ov3-tool-tx", ag.toolPreview));
      r2.appendChild(mkContextRing(ag));
      card.appendChild(r2);

      container.appendChild(card);

      var children = visibleChildren(ag);
      if (children.length) {
        var chWrap = elMk("div", "ov3-fb-children");
        children.forEach(function (ch) {
          var sub = elMk("button", "ov3-interactive ov3-fb-card");
          sub.type = "button";
          wireAgentClick(sub, ch);
          var sr1 = elMk("div", "ov3-fb-r1");
          sr1.appendChild(mkDot(ch));
          sr1.appendChild(elMk("span", "ov3-role", ch.roleTag));
          sr1.appendChild(elMk("span", "ov3-label", ch.label));
          sr1.appendChild(mkElapsed(ch));
          sub.appendChild(sr1);
          chWrap.appendChild(sub);
        });
        container.appendChild(chWrap);
      }
    });
  }

  /* ===== Background Dashboard Renderers ===== */
  function renderRail() {
    el.railList.innerHTML = "";
    var ws = elMk("div", "rws");
    var bar = elMk("div", "wsbar");
    bar.innerHTML = '<span>devenv</span><span class="ct">6</span>';
    ws.appendChild(bar);

    state.rail.forEach(function (wt) {
      var box = elMk("div", "rwt");
      var hd = elMk("div", "wthd");
      hd.appendChild(svgUse("i-branch"));
      hd.appendChild(elMk("span", "br", wt.branch));
      box.appendChild(hd);

      var list = elMk("div", "rsessions");
      wt.sessions.forEach(function (s) {
        var row = elMk("div", "rs" + (s.active ? " cur" : "") + (s.isChild ? " rs-child" : ""));
        var hb = elMk("span", "hb sm");
        hb.setAttribute("data-h", s.harness);
        row.appendChild(hb);
        row.appendChild(elMk("span", "rs-nm", s.name));
        if (s.act) {
          row.appendChild(elMk("span", "rs-act", s.act));
        }
        if (s.running || s.failed) {
          var dot = elMk("span", "d-ov-ag-dot");
          dot.setAttribute("data-status", s.failed ? "failed" : "running");
          row.appendChild(dot);
        }
        list.appendChild(row);
      });
      box.appendChild(list);
      ws.appendChild(box);
    });

    el.railList.appendChild(ws);
    var stats = countStats();
    el.railRunChip.textContent = "실행 " + stats.running;
  }

  function renderConversation() {
    el.convList.innerHTML = "";
    state.messages.forEach(function (m) {
      var msg = elMk("div", "msg " + (m.role === "user" ? "user" : "fromlead"));
      var mh = elMk("div", "mh");
      mh.innerHTML = "<b>" + (m.role === "user" ? "사용자" : "리드 에이전트") + "</b><span>" + m.time + "</span>";
      msg.appendChild(mh);

      var bub = elMk("div", "bub");
      if (m.role === "user") {
        bub.textContent = m.text;
      } else {
        bub.appendChild(elMk("h4", "", m.title));
        bub.appendChild(elMk("p", "", m.body));
        if (m.bullets && m.bullets.length) {
          var ul = elMk("ul");
          m.bullets.forEach(function (b) { ul.appendChild(elMk("li", "", b)); });
          bub.appendChild(ul);
        }
      }
      msg.appendChild(bub);
      el.convList.appendChild(msg);
    });
  }

  function renderBoard() {
    el.boardList.innerHTML = "";
    state.topics.forEach(function (t) {
      var sec = elMk("section", "topic" + (t.quiet ? " quiet" : ""));
      sec.id = "board-" + t.id;
      sec.setAttribute("data-topic", t.id);

      var bar = elMk("div", "tbar");
      bar.appendChild(svgUse(stateIcon(t.state)));
      bar.appendChild(elMk("span", "tname", t.title));
      (t.badges || []).forEach(function (b) {
        var chip = elMk("span", "chip " + (b.kind === "open" ? "policy" : b.kind === "done" ? "wb-chip-ans" : b.kind === "held" ? "wb-chip-held" : "ok"), String(b.count));
        bar.appendChild(chip);
      });
      sec.appendChild(bar);
      sec.appendChild(elMk("div", "tbody", t.recap));
      el.boardList.appendChild(sec);
    });
  }

  function renderQuickLook() {
    if (state.cols !== "4" || !state.overviewOpen) return;
    var topic = state.topics.filter(function (t) { return t.id === state.previewTopicId; })[0] || state.topics[0];
    if (!topic) return;

    el.previewStage.innerHTML = "";
    var sec = elMk("section", "topic" + (topic.quiet ? " quiet" : ""));

    var bar = elMk("div", "tbar");
    bar.appendChild(svgUse(stateIcon(topic.state)));
    bar.appendChild(elMk("span", "tname", topic.title));
    var ago = elMk("span", "", topic.timeAgo);
    ago.style.fontSize = "11px";
    ago.style.opacity = "0.7";
    bar.appendChild(ago);
    sec.appendChild(bar);

    var body = elMk("div", "tbody");
    var summary = elMk("div", "", (topic.previewSnippet && topic.previewSnippet.summary) || topic.recap);
    summary.style.color = "var(--wb-fg)";
    body.appendChild(summary);

    var asks = (topic.previewSnippet && topic.previewSnippet.asks) || [];
    if (asks.length) {
      var asksWrap = elMk("div", "mk-ql-asks");
      asks.forEach(function (a) {
        var card = elMk("div", "mk-ql-ask-card");
        var hd = elMk("div", "mk-ql-ask-hd");
        hd.appendChild(elMk("span", "chip " + (a.status === "open" ? "policy" : a.status === "done" ? "wb-chip-ans" : "ok"), a.id));
        hd.appendChild(doc.createTextNode(a.status === "open" ? "열린 질문" : a.status === "done" ? "결정 완료" : "확인됨"));
        card.appendChild(hd);
        card.appendChild(elMk("div", "", a.text));
        asksWrap.appendChild(card);
      });
      body.appendChild(asksWrap);
    }

    var agents = visibleAgents(topic);
    if (agents.length) {
      var agSec = elMk("div", "mk-ql-agents-sec");
      agSec.appendChild(elMk("div", "mk-ql-sec-title", "연결된 에이전트 (" + agents.length + ")"));
      var agList = elMk("div", "mk-ql-ag-list");
      agents.forEach(function (ag) {
        var btn = elMk("button", "mk-ql-ag-row");
        btn.type = "button";
        btn.appendChild(mkDot(ag));
        var lbl = elMk("strong", "", ag.label);
        lbl.style.flex = "1 1 0";
        lbl.style.minWidth = "0";
        lbl.style.overflow = "hidden";
        lbl.style.textOverflow = "ellipsis";
        lbl.style.whiteSpace = "nowrap";
        btn.appendChild(lbl);
        btn.appendChild(mkContextRing(ag));
        btn.addEventListener("click", function () { openAgentPopover(ag.id, btn); });
        agList.appendChild(btn);
      });
      agSec.appendChild(agList);
      body.appendChild(agSec);
    }

    sec.appendChild(body);
    el.previewStage.appendChild(sec);
  }

  /* ===== Overview 2-Track Row Renderer ===== */
  function renderOverview() {
    var prevScroll = el.ovScroll.scrollTop;
    el.ovList.innerHTML = "";

    state.topics.forEach(function (t, idx) {
      var row = elMk("div", "d-ov-row");
      row.setAttribute("data-ov-row", t.id);

      var agents = visibleAgents(t);

      // Track 1: Wide Left Agent Bay (transparent over scrim)
      var gutter = elMk("div", "d-ov-agents-slot");
      if (agents.length) {
        var wrap = elMk("div", "ov3-bay-wrap");
        var pack = elMk("div", "d-ov-agents-pack");
        renderRibbonPack(pack, agents);
        wrap.appendChild(pack);
        wrap.appendChild(elMk("span", "ov3-bridge"));
        gutter.appendChild(wrap);
      }
      row.appendChild(gutter);

      // Track 2: Right Overview Topic Card
      var card = elMk("div", "d-ov-card" +
        (t.quiet ? " d-ov-quiet" : "") +
        (t.id === state.activeTopicId ? " d-ov-here" : "") +
        (state.cols === "4" && t.id === state.previewTopicId ? " d-ov-previewing" : ""));
      card.setAttribute("role", "button");
      card.setAttribute("tabindex", idx === 0 ? "0" : "-1");
      card.setAttribute("data-ov-topic", t.id);

      var head = elMk("div", "d-ov-head");
      var dot = elMk("span", "d-ov-dot");
      dot.setAttribute("data-ov-state", t.state);
      dot.appendChild(svgUse(stateIcon(t.state)));
      head.appendChild(dot);
      head.appendChild(elMk("span", "d-ov-title", t.title));

      var badges = elMk("span", "d-ov-badges");
      (t.badges || []).forEach(function (b) {
        var sp = badgeSpec(b.kind);
        var bd = elMk("span", "d-ov-badge " + sp.cls);
        bd.title = b.label;
        bd.appendChild(svgUse(sp.icon));
        bd.appendChild(elMk("span", "", String(b.count)));
        badges.appendChild(bd);
      });
      head.appendChild(badges);
      card.appendChild(head);
      card.appendChild(elMk("div", "d-ov-recap", t.recap));

      // 1-col Fallback container
      var fbAgents = elMk("div", "d-ov-card-agents");
      if (agents.length) renderFallbackCards(fbAgents, agents);
      card.appendChild(fbAgents);

      card.addEventListener("pointerenter", function () {
        if (state.cols !== "4" || !state.overviewOpen) return;
        if (hoverTopicId === t.id) return;
        hoverTopicId = t.id;
        clearTimeout(previewTimer);
        previewTimer = setTimeout(function () {
          state.previewTopicId = t.id;
          syncPreviewMark();
          renderQuickLook();
        }, 120);
      });

      card.addEventListener("click", function (e) {
        if (e.target.closest(".ov3-interactive")) return;
        e.stopPropagation();
        jumpToTopic(t.id);
      });

      row.appendChild(card);
      el.ovList.appendChild(row);
    });

    el.ovScroll.scrollTop = prevScroll;
    positionOverlay();
    renderQuickLook();
    updateBottomStats();
  }

  function syncPreviewMark() {
    var cards = el.ovList.querySelectorAll(".d-ov-card");
    for (var i = 0; i < cards.length; i++) {
      var id = cards[i].getAttribute("data-ov-topic");
      cards[i].classList.toggle("d-ov-previewing", state.cols === "4" && id === state.previewTopicId);
    }
  }

  function updateBottomStats() {
    var stats = countStats();
    el.botRam.textContent = "0-IO 데몬 RAM " + stats.totalRam + " MB";
    el.botStat.textContent = "실행 중 " + stats.running + (stats.failed ? " · 실패 " + stats.failed : "");
    el.railRunChip.textContent = "실행 " + stats.running;
    if (state.cols === "1") {
      el.botHint.textContent = "1열 폴백 모드 · 좁은 화면에서는 각 토픽 카드 하단에 리본이 인라인 배치됩니다";
    } else {
      el.botHint.textContent = "좌측 스크림 빈 여백 클릭 시 Overview 닫힘 · 리본 클릭 시 퀵 인스펙터 열림";
    }
  }

  /* ===== Responsive Column Resolution + Scrim Geometry Sync ===== */
  function resolveResponsiveCols() {
    if (state.colsMode !== "auto") return state.colsMode;
    var w = window.innerWidth || 1440;
    if (w >= 1560) return "4";
    if (w >= 1120) return "3";
    if (w >= 760) return "2";
    return "1";
  }

  function syncResolvedCols() {
    var next = resolveResponsiveCols();
    if (next !== state.cols) {
      state.cols = next;
      el.viewport.setAttribute("data-cols", next);
      return true;
    }
    el.viewport.setAttribute("data-cols", next);
    return false;
  }

  function positionOverlay() {
    if (!state.overviewOpen) return;
    var vr = el.viewport.getBoundingClientRect();
    var cr = el.bcol.getBoundingClientRect();
    var fr = el.toolbar.getBoundingClientRect();

    var left = Math.round(cr.left - vr.left);
    var width = Math.max(260, Math.round(cr.width));
    var colTop = Math.round(cr.top - vr.top);
    var barBottom = fr && fr.height > 0 ? Math.round(fr.bottom - vr.top) + 6 : colTop;
    var top = Math.max(colTop, barBottom);
    var botLimit = Math.round(vr.height - 32);
    var height = Math.max(160, Math.min(Math.round(cr.bottom - vr.top), botLimit) - top);

    var gutter = 0;
    if (state.cols !== "1") {
      var scrimAvail = Math.max(0, left);
      gutter = Math.max(360, Math.min(820, scrimAvail - 18));
      el.bayMeasure.textContent = "좌측 베이 " + gutter + "px / 스크림 " + scrimAvail + "px";
    } else {
      el.bayMeasure.textContent = "1열 인라인 (" + Math.round(vr.width) + "px)";
    }

    el.viewport.style.setProperty("--ov-gutter", gutter + "px");
    el.ovPanel.style.setProperty("--ov-left", left + "px");
    el.ovPanel.style.setProperty("--ov-top", top + "px");
    el.ovPanel.style.setProperty("--ov-width", width + "px");
    el.ovPanel.style.setProperty("--ov-height", height + "px");
  }

  /* ===== Overview Open / Close / Scrim Click-Through / Topic Jump ===== */
  function setOverviewOpen(open, reason) {
    state.overviewOpen = !!open;
    if (open) {
      root.setAttribute("data-overview", "1");
      hideToast();
      el.ovToggle.textContent = "한눈에 보기 닫기";
      el.ovToggle.setAttribute("aria-pressed", "true");
      el.toolbarOvBtn.setAttribute("aria-pressed", "true");
      renderOverview();
    } else {
      clearTimeout(previewTimer);
      closeAgentPopover();
      root.removeAttribute("data-overview");
      el.ovToggle.textContent = "한눈에 보기 열기";
      el.ovToggle.setAttribute("aria-pressed", "false");
      el.toolbarOvBtn.setAttribute("aria-pressed", "false");
      if (reason === "scrim-gutter") {
        showToast(
          "좌측 스크림 빈 여백 클릭-스루",
          "에이전트 리본 바깥의 빈 스크림 공간을 클릭해 Overview를 닫았습니다.",
          true
        );
      } else if (reason === "scrim") {
        showToast(
          "배경 스크림 클릭으로 Overview 닫힘",
          "오버레이 바깥 영역을 클릭해 보드 뷰로 복귀했습니다.",
          true
        );
      }
    }
  }

  function jumpToTopic(topicId) {
    var res = api.jumpToTopic(topicId);
    if (!res.ok) return;
    state.activeTopicId = topicId;
    state.previewTopicId = topicId;
    setOverviewOpen(false, "jump");

    var targetEl = doc.getElementById("board-" + topicId);
    if (targetEl) {
      targetEl.scrollIntoView({ behavior: "smooth", block: "center" });
      targetEl.classList.remove("overview-flash");
      void targetEl.offsetWidth;
      targetEl.classList.add("overview-flash");
      setTimeout(function () { targetEl.classList.remove("overview-flash"); }, 1200);
    }

    showToast("토픽으로 이동 완료", "“" + res.topic.title + "” 토픽 카드로 점프했습니다.", true);
  }

  /* ===== Agent Quick Inspector Popover ===== */
  function syncAgentPopContent() {
    if (!state.selectedAgentId) return;
    var found = api.findAgent(state.selectedAgentId);
    if (!found) { closeAgentPopover(); return; }
    var ag = found.agent;
    var parent = found.parent;

    el.apHb.setAttribute("data-h", ag.harness);
    el.apRoleTag.textContent = ag.roleTag;
    el.apRole.textContent = ag.label;
    el.apHarnessTier.textContent = ag.tier + (ag.effort ? " · " + ag.effort : "");
    el.apCid.textContent = ag.replyId;

    var dot = el.apStatePill.querySelector(".d-ov-ag-dot");
    dot.setAttribute("data-status", ag.status);
    dot.setAttribute("data-phase", ag.phase || "idle");
    el.apStateTxt.textContent = ag.phaseLabel;
    el.apTurns.textContent = "턴 " + ag.turns;
    el.apElapsed.textContent = formatDuration(ag.elapsedSec);

    var pct = ctxPercent(ag);
    var comp = typeof ag.compactionCount === "number" ? ag.compactionCount : 0;
    var tpsStr = ag.status === "running" && ag.outputTps > 0 ? " · " + Math.round(ag.outputTps) + " t/s" : "";
    el.apCtxRingHost.innerHTML = "";
    var rWrap = elMk("span", ctxToneClass(pct));
    rWrap.style.display = "inline-flex";
    rWrap.appendChild(mkSvgRing(pct));
    el.apCtxRingHost.appendChild(rWrap);
    el.apCtxVal.textContent = pct + "% · " + comp + "회 압축 · " + formatK(ag.contextTokens) + " / " + formatK(ag.contextWindow) + tpsStr;
    el.apCtxFill.style.width = pct + "%";
    el.apCtxFill.className = "d-ov-ctx-fill " + ctxToneClass(pct);

    var isRo = !ag.worktree || ag.worktree === "read-only";
    el.apWorktree.textContent = isRo ? "읽기 전용 (워크트리 없음)" : ag.worktree;
    el.apBranch.textContent = (ag.branch || "read-only") + " · 수정 " + modifiedCount(ag.dirty) + " · 커밋 " + (ag.commits || 0);
    el.apRam.textContent = (ag.ramMb || 0) + " MB (0-IO 스냅샷)";
    el.apModel.textContent = ag.model + (ag.effort ? " (" + ag.effort + ")" : "");

    if (ag.execJobs && (ag.execJobs.running > 0 || ag.execJobs.failed > 0)) {
      el.apExecRow.hidden = false;
      el.apExec.textContent = (ag.execJobs.failed > 0 ? "실패: " : "실행 중: ") + ag.execJobs.summary;
    } else {
      el.apExecRow.hidden = true;
    }

    if (ag.mail && (ag.mail.unread > 0 || ag.mail.held > 0)) {
      el.apMailRow.hidden = false;
      el.apMail.textContent = "읽지 않음 " + ag.mail.unread + " · 보류 " + ag.mail.held + (ag.mail.latest ? " — " + ag.mail.latest : "");
    } else {
      el.apMailRow.hidden = true;
    }

    if (parent) {
      el.apRel.textContent = "부모: " + parent.roleTag + " (" + parent.label + ")";
    } else if (ag.children && ag.children.length) {
      el.apRel.textContent = "하위 에이전트 " + ag.children.length + "개 연결됨";
    } else {
      el.apRel.textContent = "토픽 직속 워커 (독립)";
    }

    el.apWellLbl.textContent = ag.status === "running" ? "현재 활동" : ag.status === "failed" ? "실패 진단" : "마지막 턴 요약";
    el.apTool.textContent = ag.toolPreview;
    if (ag.liveSnippet) {
      el.apSnippet.hidden = false;
      el.apSnippet.textContent = ag.liveSnippet;
    } else {
      el.apSnippet.hidden = true;
    }

    el.apInterruptLbl.textContent = ag.status === "running" ? "턴 중단" : "턴 재시작";
  }

  function openAgentPopover(agentId, anchorEl) {
    if (state.selectedAgentId === agentId && !el.agentPop.hidden) {
      closeAgentPopover();
      return;
    }
    state.selectedAgentId = agentId;
    syncAgentPopContent();
    el.agentPop.hidden = false;

    var nodes = el.ovList.querySelectorAll(".ov3-interactive");
    for (var i = 0; i < nodes.length; i++) {
      nodes[i].setAttribute("aria-expanded", nodes[i].getAttribute("data-agent-id") === agentId ? "true" : "false");
    }

    var vr = el.viewport.getBoundingClientRect();
    var ar = anchorEl.getBoundingClientRect();
    var popW = 404;
    var popH = el.agentPop.offsetHeight || 360;

    var left = ar.right - vr.left + 10;
    if (left + popW > vr.width - 12) {
      left = Math.max(10, ar.left - vr.left - popW - 10);
    }
    if (left + popW > vr.width - 12) {
      left = Math.max(10, vr.width - popW - 12);
    }

    var top = ar.top - vr.top - 6;
    if (top + popH > vr.height - 34) {
      top = Math.max(42, vr.height - popH - 36);
    }
    top = Math.max(42, top);

    el.agentPop.style.left = Math.round(left) + "px";
    el.agentPop.style.top = Math.round(top) + "px";
  }

  function closeAgentPopover() {
    state.selectedAgentId = null;
    el.agentPop.hidden = true;
    var nodes = el.ovList.querySelectorAll('.ov3-interactive[aria-expanded="true"]');
    for (var i = 0; i < nodes.length; i++) {
      nodes[i].setAttribute("aria-expanded", "false");
    }
  }

  /* ===== Control Bindings ===== */
  function applyTone(tone) {
    state.tone = tone;
    root.setAttribute("data-tone", tone);
    doc.querySelectorAll("button[data-tone-btn]").forEach(function (b) {
      b.setAttribute("aria-pressed", b.getAttribute("data-tone-btn") === tone ? "true" : "false");
    });
    api.savePrefs({ tone: tone });
    closeAgentPopover();
    renderOverview();
  }

  function applyColsMode(mode) {
    state.colsMode = mode;
    el.viewport.setAttribute("data-cols-mode", mode);
    doc.querySelectorAll("button[data-cols-btn]").forEach(function (b) {
      b.setAttribute("aria-pressed", b.getAttribute("data-cols-btn") === mode ? "true" : "false");
    });
    syncResolvedCols();
    api.savePrefs({ colsMode: mode });
    closeAgentPopover();
    renderOverview();
  }

  function applyClosedMode(mode) {
    state.closedMode = mode;
    doc.querySelectorAll("button[data-closed-mode]").forEach(function (b) {
      b.setAttribute("aria-pressed", b.getAttribute("data-closed-mode") === mode ? "true" : "false");
    });
    api.savePrefs({ closedMode: mode });
    closeAgentPopover();
    renderOverview();
  }

  function applyTheme(theme) {
    state.theme = theme;
    root.setAttribute("data-theme", theme);
    doc.querySelectorAll("button[data-theme-btn]").forEach(function (b) {
      b.setAttribute("aria-pressed", b.getAttribute("data-theme-btn") === theme ? "true" : "false");
    });
    api.savePrefs({ theme: theme });
  }

  function bindEvents() {
    doc.querySelectorAll("button[data-tone-btn]").forEach(function (btn) {
      btn.addEventListener("click", function () { applyTone(btn.getAttribute("data-tone-btn")); });
    });

    doc.querySelectorAll("button[data-cols-btn]").forEach(function (btn) {
      btn.addEventListener("click", function () { applyColsMode(btn.getAttribute("data-cols-btn")); });
    });

    doc.querySelectorAll("button[data-closed-mode]").forEach(function (btn) {
      btn.addEventListener("click", function () { applyClosedMode(btn.getAttribute("data-closed-mode")); });
    });

    doc.querySelectorAll("button[data-theme-btn]").forEach(function (btn) {
      btn.addEventListener("click", function () { applyTheme(btn.getAttribute("data-theme-btn")); });
    });

    el.ovToggle.addEventListener("click", function () {
      setOverviewOpen(!state.overviewOpen, "toggle");
    });
    el.toolbarOvBtn.addEventListener("click", function () {
      setOverviewOpen(!state.overviewOpen, "toggle");
    });

    // Empty scrim & empty left gutter click-through
    el.ovScrim.addEventListener("click", function () {
      if (!el.agentPop.hidden) { closeAgentPopover(); return; }
      setOverviewOpen(false, "scrim");
    });

    el.ovScroll.addEventListener("click", function (e) {
      if (e.target.closest(".ov3-interactive, .d-ov-card")) return;
      if (!el.agentPop.hidden) { closeAgentPopover(); return; }
      var bgRect = el.ovPanelBg.getBoundingClientRect();
      if (e.clientX < bgRect.left) {
        setOverviewOpen(false, "scrim-gutter");
      } else {
        setOverviewOpen(false, "scrim");
      }
    });

    // Quick Inspector Actions
    el.apClose.addEventListener("click", closeAgentPopover);

    el.apInterrupt.addEventListener("click", function () {
      if (!state.selectedAgentId) return;
      var res = api.interruptOrResumeAgent(state.selectedAgentId);
      if (!res) return;
      state.topics = api.getSnapshot().topics;
      renderRail();
      renderOverview();
      syncAgentPopContent();
      showToast(
        res.action === "interrupted" ? "에이전트 턴 중단됨" : "에이전트 턴 재시작됨",
        res.agent.label + " (" + res.agent.replyId + ")",
        false
      );
    });

    el.apJumpTopic.addEventListener("click", function () {
      if (!state.selectedAgentId) return;
      var found = api.findAgent(state.selectedAgentId);
      if (found) jumpToTopic(found.topic.id);
    });

    el.apJumpConvo.addEventListener("click", function () {
      if (!state.selectedAgentId) return;
      var res = api.jumpToConversation(state.selectedAgentId);
      if (!res.ok) return;
      el.childHb.setAttribute("data-h", res.agent.harness);
      el.childRole.textContent = res.agent.label;
      el.childId.textContent = res.replyId;
      el.childDesc.textContent = "· " + res.agent.phaseLabel + " (" + res.topic.title + ")";
      el.childBanner.hidden = false;
      setOverviewOpen(false, "convo-jump");
      hideToast();
    });

    el.childBack.addEventListener("click", function () {
      el.childBanner.hidden = true;
      setOverviewOpen(true, "reopen");
    });

    el.toastReopen.addEventListener("click", function () {
      setOverviewOpen(true, "reopen");
    });
    el.toastClose.addEventListener("click", hideToast);

    doc.addEventListener("click", function (e) {
      if (el.agentPop.hidden) return;
      if (el.agentPop.contains(e.target)) return;
      if (e.target.closest(".ov3-interactive, .mk-ql-ag-row")) return;
      closeAgentPopover();
    });

    doc.addEventListener("keydown", function (e) {
      if (e.key === "Escape") {
        if (!el.agentPop.hidden) { closeAgentPopover(); return; }
        if (state.overviewOpen) { setOverviewOpen(false, "esc"); }
        return;
      }
      if (!state.overviewOpen) return;
      if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        var cards = Array.prototype.slice.call(el.ovList.querySelectorAll(".d-ov-card"));
        if (!cards.length) return;
        e.preventDefault();
        var curIdx = cards.indexOf(doc.activeElement);
        if (curIdx < 0) curIdx = 0;
        else curIdx = Math.max(0, Math.min(cards.length - 1, curIdx + (e.key === "ArrowDown" ? 1 : -1)));
        cards.forEach(function (c, idx) { c.setAttribute("tabindex", idx === curIdx ? "0" : "-1"); });
        cards[curIdx].focus();
        state.previewTopicId = cards[curIdx].getAttribute("data-ov-topic");
        syncPreviewMark();
        renderQuickLook();
      } else if (e.key === "Enter" && doc.activeElement && doc.activeElement.classList.contains("d-ov-card")) {
        e.preventDefault();
        jumpToTopic(doc.activeElement.getAttribute("data-ov-topic"));
      }
    });

    if (window.ResizeObserver) {
      var ro = new ResizeObserver(function () {
        var changed = syncResolvedCols();
        if (changed && state.overviewOpen) renderOverview();
        else positionOverlay();
      });
      ro.observe(el.viewport);
      ro.observe(el.bcol);
      ro.observe(el.toolbar);
    }
    window.addEventListener("resize", function () {
      var changed = syncResolvedCols();
      if (changed && state.overviewOpen) renderOverview();
      else positionOverlay();
    });
  }

  function startTicker() {
    api.subscribe(function (event, payload) {
      if (event === "tick") {
        state.topics = payload.topics;
        state.topics.forEach(function (t) {
          (t.agents || []).forEach(function (ag) {
            updateLiveFields(ag);
            (ag.children || []).forEach(updateLiveFields);
          });
        });
        if (state.selectedAgentId && !el.agentPop.hidden) {
          var found = api.findAgent(state.selectedAgentId);
          if (found) {
            el.apElapsed.textContent = formatDuration(found.agent.elapsedSec);
            if (found.agent.status === "running" && found.agent.outputTps > 0) {
              var pct = ctxPercent(found.agent);
              var comp = typeof found.agent.compactionCount === "number" ? found.agent.compactionCount : 0;
              el.apCtxVal.textContent = pct + "% · " + comp + "회 압축 · " + formatK(found.agent.contextTokens) + " / " + formatK(found.agent.contextWindow) + " · " + Math.round(found.agent.outputTps) + " t/s";
            }
          }
        }
      }
    });

    setInterval(function () {
      api.tickElapsed();
    }, 1000);
  }

  function updateLiveFields(ag) {
    var eNodes = doc.querySelectorAll('[data-elapsed-id="' + ag.id + '"]');
    for (var i = 0; i < eNodes.length; i++) {
      eNodes[i].textContent = formatDuration(ag.elapsedSec);
    }
    if (ag.status === "running" && ag.outputTps > 0) {
      var tNodes = doc.querySelectorAll('[data-tps-id="' + ag.id + '"]');
      for (var j = 0; j < tNodes.length; j++) {
        tNodes[j].textContent = Math.round(ag.outputTps) + " t/s";
      }
    }
  }

  function init() {
    var snap = api.getSnapshot();
    state.topics = snap.topics;
    state.messages = snap.messages;
    state.rail = snap.rail;
    state.totalRamMb = snap.totalRamMb || 0;

    var prefs = snap.prefs || {};
    if (prefs.tone) state.tone = prefs.tone;
    if (prefs.colsMode) state.colsMode = prefs.colsMode;
    if (prefs.closedMode) state.closedMode = prefs.closedMode;
    if (prefs.theme) state.theme = prefs.theme;

    renderRail();
    renderConversation();
    renderBoard();
    bindEvents();

    applyTheme(state.theme);
    applyTone(state.tone);
    applyColsMode(state.colsMode);
    applyClosedMode(state.closedMode);
    setOverviewOpen(true, "init");
    startTicker();
  }

  init();
})();
