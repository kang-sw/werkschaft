/* Interactive UI controller for the Overview Side-Agents mockup.
 * Consumes window.MockOverviewApi (mock-api.js) for state and fixtures.
 */
(function () {
  "use strict";

  var doc = document;
  var root = doc.documentElement;
  var api = window.MockOverviewApi;

  var state = {
    cols: "4",
    density: "compact",
    agFilter: "all",
    theme: "dark",
    overviewOpen: true,
    activeTopicId: "topic-ov-gutter",
    previewTopicId: "topic-ov-gutter",
    selectedAgentId: null,
    expandedTopics: {},
    simIdleMode: false,
    topics: [],
    messages: [],
    rail: []
  };

  var previewTimer = 0;
  var hoverTopicId = null;

  var el = {
    viewport: doc.getElementById("mk-dash-viewport"),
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
    apRole: doc.getElementById("ap-role"),
    apHarnessLbl: doc.getElementById("ap-harness-lbl"),
    apCid: doc.getElementById("ap-cid"),
    apStatePill: doc.getElementById("ap-state-pill"),
    apStateTxt: doc.getElementById("ap-state-txt"),
    apElapsed: doc.getElementById("ap-elapsed"),
    apModel: doc.getElementById("ap-model"),
    apWt: doc.getElementById("ap-wt"),
    apTopic: doc.getElementById("ap-topic"),
    apStatus: doc.getElementById("ap-status"),
    apToggleState: doc.getElementById("ap-toggle-state"),
    apJumpTopic: doc.getElementById("ap-jump-topic"),
    apJumpChild: doc.getElementById("ap-jump-child"),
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
    simToggle: doc.getElementById("mk-sim-toggle"),
    ovToggle: doc.getElementById("mk-ov-toggle"),
    botStat: doc.getElementById("mk-bot-stat"),
    botHint: doc.getElementById("mk-bot-hint")
  };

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

  function filteredAgents(topic) {
    var list = topic.agents || [];
    if (state.agFilter === "running") {
      return list.filter(function (a) { return a.state === "running"; });
    }
    return list;
  }

  function countRunningTotal() {
    var n = 0;
    state.topics.forEach(function (t) {
      (t.agents || []).forEach(function (a) {
        if (a.state === "running") n += 1;
      });
    });
    return n;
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

  /* ===== Background Dashboard Renderers ===== */
  function renderRail() {
    el.railList.innerHTML = "";
    var ws = doc.createElement("div");
    ws.className = "rws";
    var bar = doc.createElement("div");
    bar.className = "wsbar";
    bar.innerHTML = '<span>devenv</span><span class="ct">6</span>';
    ws.appendChild(bar);

    state.rail.forEach(function (wt) {
      var box = doc.createElement("div");
      box.className = "rwt";
      var hd = doc.createElement("div");
      hd.className = "wthd";
      hd.appendChild(svgUse("i-branch"));
      var br = doc.createElement("span");
      br.className = "br";
      br.textContent = wt.branch;
      hd.appendChild(br);
      box.appendChild(hd);

      var list = doc.createElement("div");
      list.className = "rsessions";
      wt.sessions.forEach(function (s) {
        var row = doc.createElement("div");
        row.className = "rs" + (s.active ? " cur" : "") + (s.isChild ? " rs-child" : "");
        var hb = doc.createElement("span");
        hb.className = "hb sm";
        hb.setAttribute("data-h", s.harness);
        row.appendChild(hb);
        var nm = doc.createElement("span");
        nm.className = "rs-nm";
        nm.textContent = s.name;
        row.appendChild(nm);
        if (s.running) {
          var dot = doc.createElement("span");
          dot.className = "d-ov-ag-dot";
          dot.setAttribute("data-state", "running");
          dot.setAttribute("data-tone", s.perm ? "amber" : "blue");
          row.appendChild(dot);
        }
        list.appendChild(row);
      });
      box.appendChild(list);
      ws.appendChild(box);
    });

    el.railList.appendChild(ws);
    el.railRunChip.textContent = "실행 " + countRunningTotal();
  }

  function renderConversation() {
    el.convList.innerHTML = "";
    state.messages.forEach(function (m) {
      var msg = doc.createElement("div");
      msg.className = "msg " + (m.role === "user" ? "user" : "fromlead");

      var mh = doc.createElement("div");
      mh.className = "mh";
      mh.innerHTML = "<b>" + (m.role === "user" ? "사용자" : "리드 에이전트") + "</b><span>" + m.time + "</span>";
      msg.appendChild(mh);

      var bub = doc.createElement("div");
      bub.className = "bub";
      if (m.role === "user") {
        bub.textContent = m.text;
      } else {
        var h4 = doc.createElement("h4");
        h4.textContent = m.title;
        bub.appendChild(h4);
        var p = doc.createElement("p");
        p.textContent = m.body;
        bub.appendChild(p);
        if (m.bullets && m.bullets.length) {
          var ul = doc.createElement("ul");
          m.bullets.forEach(function (b) {
            var li = doc.createElement("li");
            li.textContent = b;
            ul.appendChild(li);
          });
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
      var sec = doc.createElement("section");
      sec.className = "topic" + (t.quiet ? " quiet" : "");
      sec.id = "board-" + t.id;
      sec.setAttribute("data-topic", t.id);

      var bar = doc.createElement("div");
      bar.className = "tbar";
      bar.appendChild(svgUse(stateIcon(t.state)));
      var nm = doc.createElement("span");
      nm.className = "tname";
      nm.textContent = t.title;
      bar.appendChild(nm);

      (t.badges || []).forEach(function (b) {
        var chip = doc.createElement("span");
        chip.className = "chip " + (b.kind === "open" ? "policy" : b.kind === "done" ? "wb-chip-ans" : b.kind === "held" ? "wb-chip-held" : "ok");
        chip.textContent = b.count;
        bar.appendChild(chip);
      });
      sec.appendChild(bar);

      var body = doc.createElement("div");
      body.className = "tbody";
      body.textContent = t.recap;
      sec.appendChild(body);

      el.boardList.appendChild(sec);
    });
  }

  function renderQuickLook() {
    if (state.cols !== "4" || !state.overviewOpen) return;
    var topic = state.topics.filter(function (t) { return t.id === state.previewTopicId; })[0] || state.topics[0];
    if (!topic) return;

    el.previewStage.innerHTML = "";
    var sec = doc.createElement("section");
    sec.className = "topic" + (topic.quiet ? " quiet" : "");

    var bar = doc.createElement("div");
    bar.className = "tbar";
    bar.appendChild(svgUse(stateIcon(topic.state)));
    var nm = doc.createElement("span");
    nm.className = "tname";
    nm.textContent = topic.title;
    bar.appendChild(nm);
    var ago = doc.createElement("span");
    ago.style.fontSize = "11px";
    ago.style.opacity = "0.7";
    ago.textContent = topic.timeAgo;
    bar.appendChild(ago);
    sec.appendChild(bar);

    var body = doc.createElement("div");
    body.className = "tbody";
    var p = doc.createElement("div");
    p.style.color = "var(--wb-fg)";
    p.textContent = (topic.previewSnippet && topic.previewSnippet.summary) || topic.recap;
    body.appendChild(p);

    var asks = (topic.previewSnippet && topic.previewSnippet.asks) || [];
    if (asks.length) {
      var asksWrap = doc.createElement("div");
      asksWrap.className = "mk-ql-asks";
      asks.forEach(function (a) {
        var card = doc.createElement("div");
        card.className = "mk-ql-ask-card";
        var hd = doc.createElement("div");
        hd.className = "mk-ql-ask-hd";
        var pill = doc.createElement("span");
        pill.className = "chip " + (a.status === "open" ? "policy" : a.status === "done" ? "wb-chip-ans" : "ok");
        pill.textContent = a.id;
        hd.appendChild(pill);
        hd.appendChild(doc.createTextNode(a.status === "open" ? "열린 질문" : a.status === "done" ? "결정 완료" : "확인됨"));
        card.appendChild(hd);
        var tx = doc.createElement("div");
        tx.textContent = a.text;
        card.appendChild(tx);
        asksWrap.appendChild(card);
      });
      body.appendChild(asksWrap);
    }

    var agents = filteredAgents(topic);
    if (agents.length) {
      var agSec = doc.createElement("div");
      agSec.className = "mk-ql-agents-sec";
      var title = doc.createElement("div");
      title.className = "mk-ql-sec-title";
      title.textContent = "연결된 에이전트 (" + agents.length + ")";
      agSec.appendChild(title);
      var agList = doc.createElement("div");
      agList.className = "mk-ql-ag-list";
      agents.forEach(function (ag) {
        var btn = doc.createElement("button");
        btn.type = "button";
        btn.className = "mk-ql-ag-row";
        btn.addEventListener("click", function () {
          openAgentPopover(ag.id, btn);
        });
        var dot = doc.createElement("span");
        dot.className = "d-ov-ag-dot";
        dot.setAttribute("data-state", ag.state);
        dot.setAttribute("data-tone", ag.tone);
        btn.appendChild(dot);
        var hb = doc.createElement("span");
        hb.className = "hb sm";
        hb.setAttribute("data-h", ag.harness);
        btn.appendChild(hb);
        var role = doc.createElement("strong");
        role.textContent = ag.role;
        role.style.flex = "1 1 0";
        role.style.minWidth = "0";
        role.style.overflow = "hidden";
        role.style.textOverflow = "ellipsis";
        role.style.whiteSpace = "nowrap";
        btn.appendChild(role);
        var elap = doc.createElement("span");
        elap.className = "d-ov-ag-time";
        elap.setAttribute("data-elapsed-id", ag.id);
        elap.textContent = formatDuration(ag.elapsedSec);
        btn.appendChild(elap);
        agList.appendChild(btn);
      });
      agSec.appendChild(agList);
      body.appendChild(agSec);
    }

    sec.appendChild(body);
    el.previewStage.appendChild(sec);
  }

  /* ===== Agent Chip Builder ===== */
  function createAgentChip(ag, isFallback) {
    var btn = doc.createElement("button");
    btn.type = "button";
    btn.className = "d-ov-agent-chip";
    btn.setAttribute("data-agent-id", ag.id);
    btn.setAttribute("data-state", ag.state);
    btn.setAttribute("data-tone", ag.tone);
    btn.setAttribute("aria-expanded", state.selectedAgentId === ag.id ? "true" : "false");
    btn.title = ag.role + " (" + ag.harnessLabel + " · " + ag.phaseLabel + ") — " + ag.statusLine;

    if (state.density === "rich" && !isFallback) {
      var r1 = doc.createElement("div");
      r1.className = "d-ov-ag-r1";
      var dot = doc.createElement("span");
      dot.className = "d-ov-ag-dot";
      dot.setAttribute("data-state", ag.state);
      dot.setAttribute("data-tone", ag.tone);
      var role = doc.createElement("span");
      role.className = "d-ov-ag-role";
      role.textContent = ag.role;
      var time = doc.createElement("span");
      time.className = "d-ov-ag-time";
      time.setAttribute("data-elapsed-id", ag.id);
      time.textContent = formatDuration(ag.elapsedSec);
      r1.appendChild(dot);
      r1.appendChild(role);
      r1.appendChild(time);

      var r2 = doc.createElement("div");
      r2.className = "d-ov-ag-r2";
      var hb = doc.createElement("span");
      hb.className = "hb sm";
      hb.setAttribute("data-h", ag.harness);
      var st = doc.createElement("span");
      st.className = "d-ov-ag-state-lbl";
      st.textContent = ag.phaseLabel;
      r2.appendChild(hb);
      r2.appendChild(st);

      btn.appendChild(r1);
      btn.appendChild(r2);
    } else {
      var cdot = doc.createElement("span");
      cdot.className = "d-ov-ag-dot";
      cdot.setAttribute("data-state", ag.state);
      cdot.setAttribute("data-tone", ag.tone);
      var crole = doc.createElement("span");
      crole.className = "d-ov-ag-role";
      crole.textContent = ag.role;
      btn.appendChild(cdot);
      btn.appendChild(crole);
    }

    btn.addEventListener("click", function (e) {
      e.stopPropagation();
      openAgentPopover(ag.id, btn);
    });

    return btn;
  }

  function buildAgentGroup(container, topic, isFallback) {
    var agents = filteredAgents(topic);
    if (!agents.length) return;

    var limit = isFallback ? 3 : 2;
    var isExpanded = !!state.expandedTopics[topic.id];
    var visible = isExpanded || agents.length <= limit ? agents : agents.slice(0, limit);
    var hiddenCount = agents.length - visible.length;

    visible.forEach(function (ag) {
      container.appendChild(createAgentChip(ag, isFallback));
    });

    if (hiddenCount > 0) {
      var more = doc.createElement("button");
      more.type = "button";
      more.className = "d-ov-agent-more";
      more.textContent = "+" + hiddenCount;
      more.title = "숨겨진 에이전트 " + hiddenCount + "개 더 보기";
      more.addEventListener("click", function (e) {
        e.stopPropagation();
        state.expandedTopics[topic.id] = true;
        renderOverview();
      });
      container.appendChild(more);
    } else if (isExpanded && agents.length > limit) {
      var less = doc.createElement("button");
      less.type = "button";
      less.className = "d-ov-agent-more";
      less.textContent = "접기";
      less.title = "에이전트 칩 접기";
      less.addEventListener("click", function (e) {
        e.stopPropagation();
        delete state.expandedTopics[topic.id];
        renderOverview();
      });
      container.appendChild(less);
    }
  }

  /* ===== Overview 2-Track Row Renderer ===== */
  function renderOverview() {
    var prevScroll = el.ovScroll.scrollTop;
    el.ovList.innerHTML = "";

    state.topics.forEach(function (t, idx) {
      var row = doc.createElement("div");
      row.className = "d-ov-row";
      row.setAttribute("data-ov-row", t.id);

      // Track 1: Right-aligned related agent chips in the transparent left scrim gutter
      var gutter = doc.createElement("div");
      gutter.className = "d-ov-agents-slot";
      var pack = doc.createElement("div");
      pack.className = "d-ov-agents-pack";
      buildAgentGroup(pack, t, false);
      gutter.appendChild(pack);
      row.appendChild(gutter);

      // Track 2: Existing Overview Topic Card
      var card = doc.createElement("div");
      card.className = "d-ov-card" +
        (t.state === "closed" ? " d-ov-closed" : "") +
        (t.quiet ? " d-ov-quiet" : "") +
        (t.id === state.activeTopicId ? " d-ov-here" : "") +
        (state.cols === "4" && t.id === state.previewTopicId ? " d-ov-previewing" : "");
      card.setAttribute("role", "button");
      card.setAttribute("tabindex", idx === 0 ? "0" : "-1");
      card.setAttribute("data-ov-topic", t.id);

      var head = doc.createElement("div");
      head.className = "d-ov-head";

      var dot = doc.createElement("span");
      dot.className = "d-ov-dot";
      dot.setAttribute("data-ov-state", t.state);
      dot.appendChild(svgUse(stateIcon(t.state)));
      head.appendChild(dot);

      var title = doc.createElement("span");
      title.className = "d-ov-title";
      title.textContent = t.title;
      head.appendChild(title);

      var badges = doc.createElement("span");
      badges.className = "d-ov-badges";
      (t.badges || []).forEach(function (b) {
        var sp = badgeSpec(b.kind);
        var bd = doc.createElement("span");
        bd.className = "d-ov-badge " + sp.cls;
        bd.title = b.label;
        bd.appendChild(svgUse(sp.icon));
        var cnt = doc.createElement("span");
        cnt.textContent = String(b.count);
        bd.appendChild(cnt);
        badges.appendChild(bd);
      });
      head.appendChild(badges);
      card.appendChild(head);

      var recap = doc.createElement("div");
      recap.className = "d-ov-recap";
      recap.textContent = t.recap;
      card.appendChild(recap);

      // 1-col Fallback strip inside card bottom
      var fbAgents = doc.createElement("div");
      fbAgents.className = "d-ov-card-agents";
      buildAgentGroup(fbAgents, t, true);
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
    var running = countRunningTotal();
    el.botStat.textContent = "실행 중 에이전트 " + running;
    el.railRunChip.textContent = "실행 " + running;
    if (state.cols === "1") {
      el.botHint.textContent = "1열 폴백 모드 · 각 토픽 카드 하단에 에이전트 칩이 컴팩트하게 표시됩니다";
    } else {
      el.botHint.textContent = "좌측 스크림 여백의 에이전트 칩 클릭 시 상세 · 빈 여백 클릭 시 Overview 닫힘 (스크림 클릭-스루)";
    }
  }

  /* ===== Overlay Geometry Sync (exact bcol + toolbar matching) ===== */
  function positionOverlay() {
    if (!state.overviewOpen) return;
    var vr = el.viewport.getBoundingClientRect();
    var cr = el.bcol.getBoundingClientRect();
    var fr = el.toolbar.getBoundingClientRect();
    var convoEl = doc.getElementById("convo");
    var convoRect = convoEl ? convoEl.getBoundingClientRect() : null;

    var left = Math.round(cr.left - vr.left);
    var width = Math.max(240, Math.round(cr.width));
    var colTop = Math.round(cr.top - vr.top);
    var barBottom = fr && fr.height > 0 ? Math.round(fr.bottom - vr.top) + 6 : colTop;
    var top = Math.max(colTop, barBottom);
    var botLimit = Math.round(vr.height - 32);
    var height = Math.max(140, Math.min(Math.round(cr.bottom - vr.top), botLimit) - top);

    var gutter = 0;
    if (state.cols !== "1" && convoRect && convoRect.width > 0) {
      gutter = Math.max(200, Math.min(232, Math.round(convoRect.width - 28)));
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
          "스크림 클릭-스루로 Overview 닫힘",
          "좌측 스크림의 빈 여백을 클릭해 한눈에 보기 오버레이를 닫았습니다.",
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

    showToast(
      "토픽으로 이동 완료",
      "“" + res.topic.title + "” 토픽 카드로 점프했습니다.",
      true
    );
  }

  /* ===== Agent Detail Popover & Child Session Simulation ===== */
  function syncAgentPopContent() {
    if (!state.selectedAgentId) return;
    var found = api.findAgent(state.selectedAgentId);
    if (!found) { closeAgentPopover(); return; }
    var ag = found.agent;
    var topic = found.topic;

    el.apHb.setAttribute("data-h", ag.harness);
    el.apRole.textContent = ag.role;
    el.apHarnessLbl.textContent = ag.harnessLabel;
    el.apCid.textContent = ag.childSessionId;
    el.apStatePill.setAttribute("data-state", ag.state);
    el.apStatePill.setAttribute("data-tone", ag.tone);
    var dot = el.apStatePill.querySelector(".d-ov-ag-dot");
    dot.setAttribute("data-state", ag.state);
    dot.setAttribute("data-tone", ag.tone);
    el.apStateTxt.textContent = ag.phaseLabel;
    el.apElapsed.textContent = formatDuration(ag.elapsedSec);
    el.apModel.textContent = ag.model;
    el.apWt.textContent = ag.worktree;
    el.apTopic.textContent = topic.title;
    el.apStatus.textContent = ag.statusLine;
  }

  function openAgentPopover(agentId, anchorEl) {
    if (state.selectedAgentId === agentId && !el.agentPop.hidden) {
      closeAgentPopover();
      return;
    }
    state.selectedAgentId = agentId;
    syncAgentPopContent();
    el.agentPop.hidden = false;

    // Update aria-expanded on chips
    var chips = el.ovList.querySelectorAll(".d-ov-agent-chip");
    for (var i = 0; i < chips.length; i++) {
      chips[i].setAttribute("aria-expanded", chips[i].getAttribute("data-agent-id") === agentId ? "true" : "false");
    }

    // Position popover inside .mk-dash-viewport without clipping
    var vr = el.viewport.getBoundingClientRect();
    var ar = anchorEl.getBoundingClientRect();
    var popW = 316;
    var popH = el.agentPop.offsetHeight || 240;

    var left = ar.right - vr.left + 8;
    if (left + popW > vr.width - 12) {
      left = Math.max(10, ar.left - vr.left - popW - 8);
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
    var chips = el.ovList.querySelectorAll('.d-ov-agent-chip[aria-expanded="true"]');
    for (var i = 0; i < chips.length; i++) {
      chips[i].setAttribute("aria-expanded", "false");
    }
  }

  /* ===== Control Bindings ===== */
  function applyCols(cols) {
    state.cols = cols;
    el.viewport.setAttribute("data-cols", cols);
    doc.querySelectorAll("[data-cols]").forEach(function (b) {
      if (b.tagName === "BUTTON") {
        b.setAttribute("aria-pressed", b.getAttribute("data-cols") === cols ? "true" : "false");
      }
    });
    api.savePrefs({ cols: cols });
    closeAgentPopover();
    renderOverview();
  }

  function applyDensity(density) {
    state.density = density;
    el.viewport.setAttribute("data-density", density);
    doc.querySelectorAll("[data-density]").forEach(function (b) {
      if (b.tagName === "BUTTON") {
        b.setAttribute("aria-pressed", b.getAttribute("data-density") === density ? "true" : "false");
      }
    });
    api.savePrefs({ density: density });
    closeAgentPopover();
    renderOverview();
  }

  function applyAgFilter(filter) {
    state.agFilter = filter;
    doc.querySelectorAll("[data-agfilter]").forEach(function (b) {
      b.setAttribute("aria-pressed", b.getAttribute("data-agfilter") === filter ? "true" : "false");
    });
    api.savePrefs({ agFilter: filter });
    closeAgentPopover();
    renderOverview();
  }

  function applyTheme(theme) {
    state.theme = theme;
    root.setAttribute("data-theme", theme);
    doc.querySelectorAll("[data-theme-btn]").forEach(function (b) {
      b.setAttribute("aria-pressed", b.getAttribute("data-theme-btn") === theme ? "true" : "false");
    });
    api.savePrefs({ theme: theme });
  }

  function bindEvents() {
    doc.querySelectorAll("button[data-cols]").forEach(function (btn) {
      btn.addEventListener("click", function () { applyCols(btn.getAttribute("data-cols")); });
    });

    doc.querySelectorAll("button[data-density]").forEach(function (btn) {
      btn.addEventListener("click", function () { applyDensity(btn.getAttribute("data-density")); });
    });

    doc.querySelectorAll("button[data-agfilter]").forEach(function (btn) {
      btn.addEventListener("click", function () { applyAgFilter(btn.getAttribute("data-agfilter")); });
    });

    doc.querySelectorAll("button[data-theme-btn]").forEach(function (btn) {
      btn.addEventListener("click", function () { applyTheme(btn.getAttribute("data-theme-btn")); });
    });

    el.simToggle.addEventListener("click", function () {
      var res = api.toggleSimMode();
      state.simIdleMode = res.simIdleMode;
      state.topics = res.topics;
      el.simToggle.setAttribute("aria-pressed", state.simIdleMode ? "true" : "false");
      el.simToggle.textContent = state.simIdleMode ? "상태 시뮬레이션: 유휴" : "상태 시뮬레이션: 활성";
      renderRail();
      renderBoard();
      renderOverview();
      syncAgentPopContent();
    });

    el.ovToggle.addEventListener("click", function () {
      setOverviewOpen(!state.overviewOpen, "toggle");
    });
    el.toolbarOvBtn.addEventListener("click", function () {
      setOverviewOpen(!state.overviewOpen, "toggle");
    });

    // Scrim click-through: both #d-ov-scrim and empty space in left 224px gutter pass through to close Overview!
    el.ovScrim.addEventListener("click", function () {
      if (!el.agentPop.hidden) { closeAgentPopover(); return; }
      setOverviewOpen(false, "scrim");
    });

    el.ovScroll.addEventListener("click", function (e) {
      if (e.target.closest(".d-ov-agent-chip, .d-ov-agent-more, .d-ov-card")) return;
      if (!el.agentPop.hidden) { closeAgentPopover(); return; }
      var bgRect = el.ovPanelBg.getBoundingClientRect();
      if (e.clientX < bgRect.left) {
        setOverviewOpen(false, "scrim-gutter");
      }
    });

    // Popover actions
    el.apClose.addEventListener("click", closeAgentPopover);

    el.apToggleState.addEventListener("click", function () {
      if (!state.selectedAgentId) return;
      api.toggleAgentState(state.selectedAgentId);
      state.topics = api.getSnapshot().topics;
      renderRail();
      renderOverview();
      syncAgentPopContent();
    });

    el.apJumpTopic.addEventListener("click", function () {
      if (!state.selectedAgentId) return;
      var found = api.findAgent(state.selectedAgentId);
      if (found) jumpToTopic(found.topic.id);
    });

    el.apJumpChild.addEventListener("click", function () {
      if (!state.selectedAgentId) return;
      var res = api.jumpToChildSession(state.selectedAgentId);
      if (!res.ok) return;
      el.childHb.setAttribute("data-h", res.agent.harness);
      el.childRole.textContent = res.agent.role;
      el.childId.textContent = res.sessionId;
      el.childDesc.textContent = "· " + res.agent.phaseLabel + " (" + res.topic.title + ")";
      el.childBanner.hidden = false;
      setOverviewOpen(false, "child-jump");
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

    // Close popover when clicking outside popover and chips
    doc.addEventListener("click", function (e) {
      if (el.agentPop.hidden) return;
      if (el.agentPop.contains(e.target)) return;
      if (e.target.closest(".d-ov-agent-chip, .mk-ql-ag-row")) return;
      closeAgentPopover();
    });

    // Keyboard navigation matching overview.js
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
      var ro = new ResizeObserver(positionOverlay);
      ro.observe(el.viewport);
      ro.observe(el.bcol);
      ro.observe(el.toolbar);
    }
    window.addEventListener("resize", positionOverlay);
  }

  function startTicker() {
    api.subscribe(function (event, payload) {
      if (event === "tick") {
        state.topics = payload.topics;
        state.topics.forEach(function (t) {
          (t.agents || []).forEach(function (ag) {
            var nodes = doc.querySelectorAll('[data-elapsed-id="' + ag.id + '"]');
            for (var i = 0; i < nodes.length; i++) {
              nodes[i].textContent = formatDuration(ag.elapsedSec);
            }
          });
        });
        if (state.selectedAgentId && !el.agentPop.hidden) {
          var found = api.findAgent(state.selectedAgentId);
          if (found) el.apElapsed.textContent = formatDuration(found.agent.elapsedSec);
        }
      }
    });

    setInterval(function () {
      api.tickElapsed();
    }, 1000);
  }

  function init() {
    var snap = api.getSnapshot();
    state.topics = snap.topics;
    state.messages = snap.messages;
    state.rail = snap.rail;

    var prefs = snap.prefs || {};
    if (prefs.cols) state.cols = prefs.cols;
    if (prefs.density) state.density = prefs.density;
    if (prefs.agFilter) state.agFilter = prefs.agFilter;
    if (prefs.theme) state.theme = prefs.theme;

    renderRail();
    renderConversation();
    renderBoard();
    bindEvents();

    applyTheme(state.theme);
    applyCols(state.cols);
    applyDensity(state.density);
    applyAgFilter(state.agFilter);
    setOverviewOpen(true, "init");
    startTicker();
  }

  init();
})();
