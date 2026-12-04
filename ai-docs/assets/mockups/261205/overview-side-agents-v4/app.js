/* Interactive UI controller for Overview Side-Agents v4 mockup.
 * Canonical A1 calm wide telemetry ribbons for active sessions +
 * 1-row compressed ended-session badge array (V4-A inline chips vs V4-B ultra-compact hover pills),
 * deterministic 1-row +N overflow fitting, and unified Quick Inspector popover.
 * Consumes window.MockOverviewV4Api (mock-api.js).
 */
(function () {
  "use strict";

  var doc = document;
  var root = doc.documentElement;
  var api = window.MockOverviewV4Api;

  var RING_RADIUS = 7;
  var RING_CIRCUMFERENCE = 2 * Math.PI * RING_RADIUS;

  var state = {
    endedVariant: "v4a", // "v4a" | "v4b"
    colsMode: "auto",    // "auto" | "4" | "3" | "2" | "1"
    cols: "3",           // resolved active column count "4" | "3" | "2" | "1"
    theme: "dark",       // "dark" | "light"
    overviewOpen: true,
    activeTopicId: "topic-ticket-promo",
    previewTopicId: "topic-ticket-promo",
    popoverMode: null,   // null | "detail" | "ended-list"
    selectedAgentId: null,
    listTopicId: null,
    cameFromListTopicId: null,
    topics: [],
    messages: [],
    rail: []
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
    apDetailView: doc.getElementById("ap-detail-view"),
    apListView: doc.getElementById("ap-list-view"),
    apNavRow: doc.getElementById("ap-nav-row"),
    apBackList: doc.getElementById("ap-back-list"),
    apBackListLbl: doc.getElementById("ap-back-list-lbl"),
    apClose: doc.getElementById("ap-close"),
    apListClose: doc.getElementById("ap-list-close"),
    apListTitle: doc.getElementById("ap-list-title"),
    apListSub: doc.getElementById("ap-list-sub"),
    apEndedList: doc.getElementById("ap-ended-list"),
    apListJumpTopic: doc.getElementById("ap-list-jump-topic"),
    apHb: doc.getElementById("ap-hb"),
    apRoleTag: doc.getElementById("ap-role-tag"),
    apRole: doc.getElementById("ap-role"),
    apHarnessTier: doc.getElementById("ap-harness-tier"),
    apCid: doc.getElementById("ap-cid"),
    apStatePill: doc.getElementById("ap-state-pill"),
    apStateTxt: doc.getElementById("ap-state-txt"),
    apEndedAgo: doc.getElementById("ap-ended-ago"),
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
    apShowEndedList: doc.getElementById("ap-show-ended-list"),
    apJumpTopic: doc.getElementById("ap-jump-topic"),
    apJumpConvo: doc.getElementById("ap-jump-convo"),
    apJumpConvoLbl: doc.getElementById("ap-jump-convo-lbl"),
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

  function filesDisplayCount(ag) {
    if (typeof ag.filesChanged === "number" && ag.filesChanged > 0) return ag.filesChanged;
    return modifiedCount(ag.dirty);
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

  function countActiveRibbons(topic) {
    var count = 0;
    (topic.agents || []).forEach(function (ag) {
      count += 1;
      count += (ag.children || []).length;
    });
    return count;
  }

  function countStats() {
    var running = 0;
    var activeFailed = 0;
    var endedCount = 0;
    var totalRam = 0;
    state.topics.forEach(function (t) {
      (t.agents || []).forEach(function (ag) {
        if (ag.status === "running") running += 1;
        if (ag.status === "failed") activeFailed += 1;
        totalRam += ag.ramMb || 0;
        (ag.children || []).forEach(function (ch) {
          if (ch.status === "running") running += 1;
          if (ch.status === "failed") activeFailed += 1;
          totalRam += ch.ramMb || 0;
        });
      });
      endedCount += (t.endedAgents || []).length;
    });
    return { running: running, activeFailed: activeFailed, endedCount: endedCount, totalRam: totalRam };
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
  function mkDot(ag, isEnded) {
    var dot = elMk("span", "d-ov-ag-dot");
    dot.setAttribute("data-status", ag.status);
    dot.setAttribute("data-phase", ag.phase || "idle");
    if (isEnded) dot.setAttribute("data-ended", "1");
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
    node.setAttribute("aria-expanded", state.popoverMode === "detail" && state.selectedAgentId === ag.id ? "true" : "false");
    node.addEventListener("click", function (e) {
      e.stopPropagation();
      openAgentPopover(ag.id, node, null);
    });
  }

  /* ===== A1 Calm Wide Telemetry Ribbon Renderer (Active Sessions) ===== */
  function buildA1RibbonNode(ag, isChild) {
    var btn = elMk("button", isChild ? "ov3-interactive ov3-child-strip" : "ov3-interactive ov3-ribbon");
    btn.type = "button";
    wireAgentClick(btn, ag);

    // Row 1: Live Dot + Role + Label + Quiet Tier + Quiet Signals + Elapsed
    var r1 = elMk("div", "ov3-rib-r1");
    r1.appendChild(mkDot(ag, false));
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

    // Row 2 (Parent Ribbons): Aligned Git / Worktree / 0-IO Daemon RAM Telemetry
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

    // Row 3: Session Rail status + activity + SVG Context Ring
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

  function renderRibbonPack(pack, agents) {
    agents.forEach(function (ag) {
      var group = elMk("div", "ov3-ribbon-group");
      group.appendChild(buildA1RibbonNode(ag, false));

      var children = ag.children || [];
      if (children.length) {
        var chWrap = elMk("div", "ov3-ribbon-children");
        children.forEach(function (ch) {
          chWrap.appendChild(buildA1RibbonNode(ch, true));
        });
        group.appendChild(chWrap);
      }
      pack.appendChild(group);
    });
  }

  /* ===== NEW IN V4: 1-Row Compressed Ended-Session Strip Builder ===== */
  function buildEndedStrip(topic) {
    var ended = topic.endedAgents || [];
    if (!ended.length) return null;

    var activeCount = countActiveRibbons(topic);
    var totalCount = activeCount + ended.length;

    var strip = elMk("div", "ov4-ended-strip");
    strip.setAttribute("data-topic-id", topic.id);

    // Summary breadth counter (clickable to open full ended-session list)
    var sumBtn = elMk("button", "ov4-interactive ov4-ended-summary");
    sumBtn.type = "button";
    sumBtn.setAttribute("data-ended-list-topic", topic.id);
    sumBtn.setAttribute("aria-expanded", state.popoverMode === "ended-list" && state.listTopicId === topic.id ? "true" : "false");
    sumBtn.appendChild(svgUse("i-history"));
    var sumLabel = activeCount > 0 ? "총 " + totalCount + " · 종료 " + ended.length : "종료 " + ended.length;
    sumBtn.appendChild(elMk("span", "", sumLabel));
    sumBtn.title = "이 토픽의 총 세션 " + totalCount + "개 중 종료된 세션 " + ended.length + "개 전체 보기";
    sumBtn.addEventListener("click", function (e) {
      e.stopPropagation();
      openEndedListPopover(topic.id, sumBtn);
    });
    strip.appendChild(sumBtn);

    // Chip container (strictly single-line horizontal flex)
    var chipsWrap = elMk("div", "ov4-ended-chips");
    ended.forEach(function (ea) {
      var isFail = ea.outcome === "failed" || ea.status === "failed";
      var chip = elMk("button", "ov4-interactive ov4-echip" + (isFail ? " is-failed" : ""));
      chip.type = "button";
      wireAgentClick(chip, ea);

      var ico = elMk("span", "ov4-echip-ico");
      ico.appendChild(svgUse(isFail ? "i-alert" : "i-check"));
      chip.appendChild(ico);

      chip.appendChild(elMk("span", "ov4-echip-role", ea.roleTag));
      chip.appendChild(elMk("span", "ov4-echip-short", ea.shortRole || ea.roleTag));

      var exp = elMk("span", "ov4-echip-expand");
      exp.appendChild(elMk("span", "ov3-sep", "·"));
      exp.appendChild(elMk("span", "ov4-echip-metric", ea.shortMetric || (isFail ? "실패" : "완료")));
      chip.appendChild(exp);

      chip.title = "[" + ea.roleTag + "] " + ea.label + " (" + ea.shortMetric + " · " + formatDuration(ea.elapsedSec) + ")";
      chipsWrap.appendChild(chip);
    });

    // Overflow +N pill
    var moreBtn = elMk("button", "ov4-interactive ov4-ended-more", "+0");
    moreBtn.type = "button";
    moreBtn.hidden = true;
    moreBtn.setAttribute("data-ended-more-topic", topic.id);
    moreBtn.setAttribute("aria-expanded", state.popoverMode === "ended-list" && state.listTopicId === topic.id ? "true" : "false");
    moreBtn.addEventListener("click", function (e) {
      e.stopPropagation();
      openEndedListPopover(topic.id, moreBtn);
    });
    chipsWrap.appendChild(moreBtn);

    strip.appendChild(chipsWrap);
    return strip;
  }

  /* Deterministic 1-row fit pass: guarantees zero line wrapping and zero horizontal overflow */
  function reflowEndedStrips() {
    var strips = el.ovList.querySelectorAll(".ov4-ended-strip");
    var isV4B = state.endedVariant === "v4b";
    var gap = isV4B ? 3 : 5;
    var wrapPad = isV4B ? 8 : 0;

    for (var s = 0; s < strips.length; s++) {
      var strip = strips[s];
      var stripW = strip.clientWidth;
      if (!stripW || strip.offsetParent === null) continue;

      var summary = strip.querySelector(".ov4-ended-summary");
      var chips = strip.querySelectorAll(".ov4-echip");
      var moreBtn = strip.querySelector(".ov4-ended-more");
      var n = chips.length;
      if (!n || !moreBtn) continue;

      // Reset to full visibility for accurate width measurement
      for (var i = 0; i < n; i++) chips[i].hidden = false;
      moreBtn.hidden = true;

      var summaryW = summary ? summary.offsetWidth : 0;
      var baseAvail = Math.max(80, stripW - summaryW - 6 - wrapPad);
      // Reserve headroom in V4-B so hover inline expansion stays inside the single row without clipping
      var hoverHeadroom = isV4B ? Math.min(96, Math.max(24, Math.floor(baseAvail * 0.16))) : 0;
      var avail = Math.max(80, baseAvail - hoverHeadroom);

      var widths = [];
      var totalAll = 0;
      for (var j = 0; j < n; j++) {
        var w = chips[j].offsetWidth;
        widths.push(w);
        totalAll += w + (j > 0 ? gap : 0);
      }

      if (totalAll <= avail) {
        moreBtn.hidden = true;
        continue;
      }

      // Measure overflow pill width accurately
      moreBtn.textContent = "+" + (n - 1);
      moreBtn.hidden = false;
      var moreW = Math.max(34, moreBtn.offsetWidth);

      var used = 0;
      var keep = 0;
      for (var k = 0; k < n; k++) {
        var nextUsed = used + widths[k] + (k > 0 ? gap : 0);
        // Reserve room for +N pill after kept chips
        if (nextUsed + gap + moreW <= avail) {
          used = nextUsed;
          keep = k + 1;
        } else {
          break;
        }
      }

      if (keep === 0 && n > 0) keep = 1;
      for (var m = 0; m < n; m++) {
        chips[m].hidden = m >= keep;
      }
      var hiddenCount = n - keep;
      if (hiddenCount > 0) {
        moreBtn.textContent = "+" + hiddenCount;
        moreBtn.title = "나머지 종료 세션 " + hiddenCount + "개 포함 전체 " + n + "개 보기";
        moreBtn.hidden = false;
      } else {
        moreBtn.hidden = true;
      }
    }
  }

  /* ===== 1-Col Inline Fallback Renderer ===== */
  function renderFallbackCards(container, topic) {
    var agents = topic.agents || [];
    agents.forEach(function (ag) {
      var card = elMk("button", "ov3-interactive ov3-fb-card");
      card.type = "button";
      wireAgentClick(card, ag);

      var r1 = elMk("div", "ov3-fb-r1");
      r1.appendChild(mkDot(ag, false));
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

      var children = ag.children || [];
      if (children.length) {
        var chWrap = elMk("div", "ov3-fb-children");
        children.forEach(function (ch) {
          var sub = elMk("button", "ov3-interactive ov3-fb-card");
          sub.type = "button";
          wireAgentClick(sub, ch);
          var sr1 = elMk("div", "ov3-fb-r1");
          sr1.appendChild(mkDot(ch, false));
          sr1.appendChild(elMk("span", "ov3-role", ch.roleTag));
          sr1.appendChild(elMk("span", "ov3-label", ch.label));
          sr1.appendChild(mkElapsed(ch));
          sub.appendChild(sr1);
          chWrap.appendChild(sub);
        });
        container.appendChild(chWrap);
      }
    });

    var endedStrip = buildEndedStrip(topic);
    if (endedStrip) container.appendChild(endedStrip);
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
        if (s.act) row.appendChild(elMk("span", "rs-act", s.act));
        if (s.running || s.failed) {
          var dot = elMk("span", "d-ov-ag-dot");
          dot.setAttribute("data-status", s.failed ? "failed" : "running");
          if (s.failed) dot.setAttribute("data-ended", "1");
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

    var activeList = [];
    (topic.agents || []).forEach(function (ag) {
      activeList.push(ag);
      (ag.children || []).forEach(function (ch) { activeList.push(ch); });
    });
    var endedList = topic.endedAgents || [];

    if (activeList.length || endedList.length) {
      var agSec = elMk("div", "mk-ql-agents-sec");
      agSec.appendChild(elMk("div", "mk-ql-sec-title", "연결된 세션 (활성 " + activeList.length + " · 종료 " + endedList.length + ")"));
      var agList = elMk("div", "mk-ql-ag-list");

      activeList.forEach(function (ag) {
        var btn = elMk("button", "mk-ql-ag-row");
        btn.type = "button";
        btn.appendChild(mkDot(ag, false));
        var lbl = elMk("strong", "", ag.label);
        lbl.style.cssText = "flex:1 1 0;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;";
        btn.appendChild(lbl);
        btn.appendChild(mkContextRing(ag));
        btn.addEventListener("click", function () { openAgentPopover(ag.id, btn, null); });
        agList.appendChild(btn);
      });

      endedList.forEach(function (ea) {
        var btn = elMk("button", "mk-ql-ag-row is-ended");
        btn.type = "button";
        btn.appendChild(mkDot(ea, true));
        var lbl = elMk("span", "", "[" + ea.roleTag + "] " + ea.label);
        lbl.style.cssText = "flex:1 1 0;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;";
        btn.appendChild(lbl);
        btn.appendChild(elMk("span", "", ea.shortMetric));
        btn.addEventListener("click", function () { openAgentPopover(ea.id, btn, null); });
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
      var activeAgents = t.agents || [];
      var endedAgents = t.endedAgents || [];
      var hasActive = activeAgents.length > 0;
      var hasEnded = endedAgents.length > 0;

      var row = elMk("div", "d-ov-row" + (!hasActive && hasEnded ? " has-only-ended" : ""));
      row.setAttribute("data-ov-row", t.id);

      // Track 1: Wide Left Agent Bay (active A1 ribbons + 1-row compressed ended strip)
      var gutter = elMk("div", "d-ov-agents-slot");
      if (hasActive || hasEnded) {
        var wrap = elMk("div", "ov3-bay-wrap");
        var pack = elMk("div", "d-ov-agents-pack");
        if (hasActive) {
          renderRibbonPack(pack, activeAgents);
        }
        if (hasEnded) {
          var strip = buildEndedStrip(t);
          if (strip) pack.appendChild(strip);
        }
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
      if (hasActive || hasEnded) renderFallbackCards(fbAgents, t);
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
        if (e.target.closest(".ov3-interactive, .ov4-interactive")) return;
        e.stopPropagation();
        jumpToTopic(t.id);
      });

      row.appendChild(card);
      el.ovList.appendChild(row);
    });

    el.ovScroll.scrollTop = prevScroll;
    positionOverlay();
    reflowEndedStrips();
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
    el.botStat.textContent = "실행 중 " + stats.running + " · 종료 이력 " + stats.endedCount;
    el.railRunChip.textContent = "실행 " + stats.running;
    if (state.cols === "1") {
      el.botHint.textContent = "1열 폴백 모드 · 토픽 카드 내부에서도 종료 세션이 1행 +N으로 압축됩니다";
    } else {
      el.botHint.textContent = "활성 리본·종료 배지·+N 필 클릭 시 퀵 인스펙터 열림 · 좌측 빈 스크림 클릭 시 닫힘";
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

    reflowEndedStrips();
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
          "에이전트 리본 및 종료 배지 바깥의 빈 스크림 공간을 클릭해 Overview를 닫았습니다.",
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

  /* ===== Quick Inspector Popover (Detail Mode + Ended Overflow List Mode) ===== */
  function syncExpandedAttributes() {
    var nodes = el.ovList.querySelectorAll(".ov3-interactive, .ov4-interactive");
    for (var i = 0; i < nodes.length; i++) {
      var n = nodes[i];
      var exp = false;
      if (state.popoverMode === "detail" && state.selectedAgentId) {
        exp = n.getAttribute("data-agent-id") === state.selectedAgentId;
      } else if (state.popoverMode === "ended-list" && state.listTopicId) {
        exp = n.getAttribute("data-ended-more-topic") === state.listTopicId ||
              n.getAttribute("data-ended-list-topic") === state.listTopicId;
      }
      n.setAttribute("aria-expanded", exp ? "true" : "false");
    }
  }

  function positionPopover(anchorEl) {
    var vr = el.viewport.getBoundingClientRect();
    var popW = 416;
    var popH = el.agentPop.offsetHeight || 360;

    // Keep current coordinates when switching between list and detail inside the popover
    if (!anchorEl || el.agentPop.contains(anchorEl)) {
      var curLeft = parseFloat(el.agentPop.style.left) || 24;
      var curTop = parseFloat(el.agentPop.style.top) || 64;
      el.agentPop.style.left = Math.round(Math.max(10, Math.min(curLeft, vr.width - popW - 12))) + "px";
      el.agentPop.style.top = Math.round(Math.max(42, Math.min(curTop, vr.height - popH - 34))) + "px";
      return;
    }

    var ar = anchorEl.getBoundingClientRect();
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

  function syncAgentPopContent() {
    if (!state.selectedAgentId) return;
    var found = api.findAgent(state.selectedAgentId);
    if (!found) { closeAgentPopover(); return; }
    var ag = found.agent;
    var topic = found.topic;
    var parent = found.parent;
    var isEnded = !!found.isEnded;
    var endedList = topic.endedAgents || [];

    el.apDetailView.hidden = false;
    el.apListView.hidden = true;

    if (state.cameFromListTopicId && endedList.length) {
      el.apNavRow.hidden = false;
      el.apBackListLbl.textContent = "종료 세션 목록 (" + endedList.length + ")";
    } else {
      el.apNavRow.hidden = true;
    }

    el.apHb.setAttribute("data-h", ag.harness);
    el.apRoleTag.textContent = ag.roleTag;
    el.apRole.textContent = ag.label;
    el.apHarnessTier.textContent = ag.tier + (ag.effort ? " · " + ag.effort : "");
    el.apCid.textContent = ag.replyId;

    var dot = el.apStatePill.querySelector(".d-ov-ag-dot");
    dot.setAttribute("data-status", ag.status);
    dot.setAttribute("data-phase", ag.phase || "idle");
    if (isEnded) dot.setAttribute("data-ended", "1");
    else dot.removeAttribute("data-ended");

    el.apStateTxt.textContent = ag.phaseLabel;
    if (isEnded && ag.endedAgo) {
      el.apEndedAgo.hidden = false;
      el.apEndedAgo.textContent = "· " + ag.endedAgo;
    } else {
      el.apEndedAgo.hidden = true;
    }

    el.apTurns.textContent = "턴 " + ag.turns;
    el.apElapsed.textContent = formatDuration(ag.elapsedSec);

    var pct = ctxPercent(ag);
    var comp = typeof ag.compactionCount === "number" ? ag.compactionCount : 0;
    var tpsStr = !isEnded && ag.status === "running" && ag.outputTps > 0 ? " · " + Math.round(ag.outputTps) + " t/s" : "";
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
    el.apBranch.textContent = (ag.branch || "read-only") + " · 파일 " + filesDisplayCount(ag) + " · 커밋 " + (ag.commits || 0);
    el.apRam.textContent = isEnded ? (ag.ramMb || 0) + " MB (종료 당시 · 해제됨)" : (ag.ramMb || 0) + " MB (0-IO 스냅샷)";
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
      el.apRel.textContent = "활성 하위 에이전트 " + ag.children.length + "개 연결됨";
    } else {
      el.apRel.textContent = isEnded ? "토픽 직속 세션 (종료됨)" : "토픽 직속 워커 (독립)";
    }

    el.apWellLbl.textContent = isEnded
      ? (ag.status === "failed" ? "실패 종료 진단" : "종료 요약")
      : (ag.status === "running" ? "현재 활동" : "마지막 턴 요약");
    el.apTool.textContent = ag.toolPreview;
    if (ag.liveSnippet) {
      el.apSnippet.hidden = false;
      el.apSnippet.textContent = ag.liveSnippet;
    } else {
      el.apSnippet.hidden = true;
    }

    if (isEnded) {
      el.apInterrupt.classList.add("is-reopen");
      el.apInterruptLbl.textContent = "세션 재개";
      el.apJumpConvoLbl.textContent = "대화 기록";
      el.apShowEndedList.hidden = endedList.length <= 1 || !!state.cameFromListTopicId;
      el.apShowEndedList.textContent = "종료 목록 (" + endedList.length + ")";
    } else {
      el.apInterrupt.classList.remove("is-reopen");
      el.apInterruptLbl.textContent = ag.status === "running" ? "턴 중단" : "턴 재시작";
      el.apJumpConvoLbl.textContent = "대화 이동";
      el.apShowEndedList.hidden = true;
    }
  }

  function renderEndedListPopover(topicId) {
    var topic = api.findTopic(topicId);
    if (!topic) { closeAgentPopover(); return; }
    var ended = topic.endedAgents || [];
    var total = countActiveRibbons(topic) + ended.length;

    el.apDetailView.hidden = true;
    el.apListView.hidden = false;
    el.apListTitle.textContent = "최근 종료 세션 (" + ended.length + ")";
    el.apListSub.textContent = topic.title + " · 총 " + total + "개 세션";
    el.apEndedList.innerHTML = "";

    ended.forEach(function (ea) {
      var isFail = ea.outcome === "failed" || ea.status === "failed";
      var row = elMk("button", "d-ov-ap-ended-row");
      row.type = "button";
      row.setAttribute("role", "listitem");

      var r1 = elMk("div", "d-ov-ap-er-r1");
      var ico = elMk("span", "ov4-echip-ico");
      if (isFail) ico.style.color = "var(--wb-fail)";
      ico.appendChild(svgUse(isFail ? "i-alert" : "i-check"));
      r1.appendChild(ico);
      r1.appendChild(elMk("span", "ov3-role", ea.roleTag));
      r1.appendChild(elMk("span", "d-ov-ap-er-title", ea.label));
      r1.appendChild(elMk("span", "d-ov-ap-er-dur", formatDuration(ea.elapsedSec)));
      row.appendChild(r1);

      var r2 = elMk("div", "d-ov-ap-er-r2");
      r2.appendChild(elMk("span", "d-ov-ap-er-metric" + (isFail ? " is-fail" : ""), ea.shortMetric));
      r2.appendChild(elMk("span", "ov3-sep", "·"));
      r2.appendChild(elMk("span", "", "커밋 " + (ea.commits || 0) + " · 파일 " + filesDisplayCount(ea)));
      if (ea.endedAgo) {
        r2.appendChild(elMk("span", "ov3-sep", "·"));
        r2.appendChild(elMk("span", "", ea.endedAgo));
      }
      r2.appendChild(mkContextRing(ea));
      row.appendChild(r2);

      row.addEventListener("click", function (e) {
        e.stopPropagation();
        openAgentPopover(ea.id, row, topicId);
      });
      el.apEndedList.appendChild(row);
    });
  }

  function openAgentPopover(agentId, anchorEl, fromListTopicId) {
    if (!fromListTopicId && state.popoverMode === "detail" && state.selectedAgentId === agentId && !el.agentPop.hidden) {
      closeAgentPopover();
      return;
    }
    state.popoverMode = "detail";
    state.selectedAgentId = agentId;
    state.cameFromListTopicId = fromListTopicId || null;
    if (!fromListTopicId) state.listTopicId = null;

    syncAgentPopContent();
    el.agentPop.hidden = false;
    syncExpandedAttributes();
    positionPopover(anchorEl);
  }

  function openEndedListPopover(topicId, anchorEl) {
    if (state.popoverMode === "ended-list" && state.listTopicId === topicId && !el.agentPop.hidden) {
      closeAgentPopover();
      return;
    }
    state.popoverMode = "ended-list";
    state.listTopicId = topicId;
    state.selectedAgentId = null;
    state.cameFromListTopicId = null;

    renderEndedListPopover(topicId);
    el.agentPop.hidden = false;
    syncExpandedAttributes();
    positionPopover(anchorEl);
  }

  function closeAgentPopover() {
    state.popoverMode = null;
    state.selectedAgentId = null;
    state.listTopicId = null;
    state.cameFromListTopicId = null;
    el.agentPop.hidden = true;
    syncExpandedAttributes();
  }

  /* ===== Control Bindings ===== */
  function applyEndedVariant(variant) {
    state.endedVariant = variant;
    root.setAttribute("data-ended-variant", variant);
    doc.querySelectorAll("button[data-ended-btn]").forEach(function (b) {
      b.setAttribute("aria-pressed", b.getAttribute("data-ended-btn") === variant ? "true" : "false");
    });
    api.savePrefs({ endedVariant: variant });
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

  function applyTheme(theme) {
    state.theme = theme;
    root.setAttribute("data-theme", theme);
    doc.querySelectorAll("button[data-theme-btn]").forEach(function (b) {
      b.setAttribute("aria-pressed", b.getAttribute("data-theme-btn") === theme ? "true" : "false");
    });
    api.savePrefs({ theme: theme });
  }

  function bindEvents() {
    doc.querySelectorAll("button[data-ended-btn]").forEach(function (btn) {
      btn.addEventListener("click", function () { applyEndedVariant(btn.getAttribute("data-ended-btn")); });
    });

    doc.querySelectorAll("button[data-cols-btn]").forEach(function (btn) {
      btn.addEventListener("click", function () { applyColsMode(btn.getAttribute("data-cols-btn")); });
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
      if (e.target.closest(".ov3-interactive, .ov4-interactive, .d-ov-card")) return;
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
    el.apListClose.addEventListener("click", closeAgentPopover);

    el.apBackList.addEventListener("click", function () {
      if (!state.cameFromListTopicId) return;
      openEndedListPopover(state.cameFromListTopicId, el.apBackList);
    });

    el.apShowEndedList.addEventListener("click", function () {
      if (!state.selectedAgentId) return;
      var found = api.findAgent(state.selectedAgentId);
      if (found) openEndedListPopover(found.topic.id, el.apShowEndedList);
    });

    el.apListJumpTopic.addEventListener("click", function () {
      if (state.listTopicId) jumpToTopic(state.listTopicId);
    });

    el.apInterrupt.addEventListener("click", function () {
      if (!state.selectedAgentId) return;
      var res = api.interruptOrResumeAgent(state.selectedAgentId);
      if (!res) return;
      state.topics = api.getSnapshot().topics;
      renderRail();
      renderOverview();
      syncAgentPopContent();
      showToast(
        res.action === "interrupted" ? "에이전트 턴 중단됨" : res.action === "reopened" ? "종료 세션 재개됨" : "에이전트 턴 재시작됨",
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
      if (e.target.closest(".ov3-interactive, .ov4-interactive, .mk-ql-ag-row")) return;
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
        if (state.popoverMode === "detail" && state.selectedAgentId && !el.agentPop.hidden) {
          var found = api.findAgent(state.selectedAgentId);
          if (found && !found.isEnded) {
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
  }

  function init() {
    var snap = api.getSnapshot();
    state.topics = snap.topics;
    state.messages = snap.messages;
    state.rail = snap.rail;

    var prefs = snap.prefs || {};
    if (prefs.endedVariant) state.endedVariant = prefs.endedVariant;
    if (prefs.colsMode) state.colsMode = prefs.colsMode;
    if (prefs.theme) state.theme = prefs.theme;

    renderRail();
    renderConversation();
    renderBoard();
    bindEvents();

    applyTheme(state.theme);
    applyEndedVariant(state.endedVariant);
    applyColsMode(state.colsMode);
    setOverviewOpen(true, "init");
    startTicker();
  }

  init();
})();
