/* Interactive UI controller for Overview Side-Agents v2 mockup.
 * Consumes window.MockOverviewV2Api (mock-api.js) for state and fixtures.
 */
(function () {
  "use strict";

  var doc = document;
  var root = doc.documentElement;
  var api = window.MockOverviewV2Api;

  var state = {
    variant: "a", // "a" | "b" | "c"
    cols: "4",    // "4" | "3" | "2" | "1"
    closedMode: "include", // "include" | "active"
    theme: "dark", // "dark" | "light"
    overviewOpen: true,
    activeTopicId: "topic-ticket-promo",
    previewTopicId: "topic-ticket-promo",
    selectedAgentId: null,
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
    apCtxVal: doc.getElementById("ap-ctx-val"),
    apCtxFill: doc.getElementById("ap-ctx-fill"),
    apBranch: doc.getElementById("ap-branch"),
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
    if (pct >= 75) return "is-hot";
    if (pct >= 45) return "is-warm";
    return "";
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
    state.topics.forEach(function (t) {
      (t.agents || []).forEach(function (ag) {
        if (ag.status === "running") running += 1;
        if (ag.status === "failed") failed += 1;
        (ag.children || []).forEach(function (ch) {
          if (ch.status === "running") running += 1;
          if (ch.status === "failed") failed += 1;
        });
      });
    });
    return { running: running, failed: failed };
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

  function mkRoleTag(ag) {
    var tag = elMk("span", "ov2-role-tag", ag.roleTag);
    tag.setAttribute("data-role", ag.roleTag);
    return tag;
  }

  function mkTierPill(ag) {
    var pill = elMk("span", "ov2-tier-pill");
    var hb = elMk("span", "hb sm");
    hb.setAttribute("data-h", ag.harness);
    pill.appendChild(hb);
    var txt = ag.tier + (ag.effort && ag.effort !== "medium" ? " · " + ag.effort : "");
    pill.appendChild(elMk("span", "", txt));
    return pill;
  }

  function mkBranchPill(ag) {
    var pill = elMk("span", "ov2-branch-pill");
    var isRo = ag.branch === "read-only";
    if (isRo) pill.setAttribute("data-ro", "1");
    pill.appendChild(svgUse("i-branch"));
    pill.appendChild(elMk("span", "ov2-branch-name", ag.branch));
    var dirty = formatDirtySummary(ag.dirty);
    if (dirty) {
      pill.appendChild(elMk("span", "ov2-dirty", "· " + dirty));
    }
    pill.title = ag.branch + (dirty ? " (" + dirty + ")" : "");
    return pill;
  }

  function appendSignalPills(parent, ag) {
    if (ag.execJobs && (ag.execJobs.running > 0 || ag.execJobs.failed > 0)) {
      var isFail = ag.execJobs.failed > 0;
      var ex = elMk("span", "ov2-sig-pill ov2-sig-exec" + (isFail ? " is-fail" : ""));
      ex.appendChild(svgUse(isFail ? "i-alert" : "i-term"));
      ex.appendChild(elMk("span", "", isFail ? "exec fail" : "exec " + ag.execJobs.running));
      ex.title = ag.execJobs.summary || "";
      parent.appendChild(ex);
    }
    if (ag.mail && (ag.mail.unread > 0 || ag.mail.held > 0)) {
      var m = elMk("span", "ov2-sig-pill ov2-sig-mail");
      m.appendChild(svgUse("i-mail"));
      var mTxt = ag.mail.unread > 0 ? "mail " + ag.mail.unread : "held " + ag.mail.held;
      m.appendChild(elMk("span", "", mTxt));
      m.title = ag.mail.latest || "";
      parent.appendChild(m);
    }
  }

  function mkPhaseTag(ag) {
    var tag = elMk("span", "ov2-phase-tag", ag.phaseLabel);
    tag.setAttribute("data-status", ag.status);
    tag.setAttribute("data-phase", ag.phase || "idle");
    return tag;
  }

  function mkContextInline(ag, compact) {
    var pct = ctxPercent(ag);
    var wrap = elMk("span", "ov2-ctx-inline");

    var bar = elMk("span", "ov2-ctx-bar " + ctxToneClass(pct));
    var fill = elMk("i");
    fill.style.width = pct + "%";
    bar.appendChild(fill);
    wrap.appendChild(bar);

    var lbl = compact
      ? pct + "%"
      : formatK(ag.contextTokens) + " / " + formatK(ag.contextWindow) + " · " + pct + "%";
    wrap.appendChild(elMk("span", "", lbl));

    if (ag.status === "running" && ag.outputTps > 0 && !compact) {
      var tps = elMk("span", "ov2-tps", Math.round(ag.outputTps) + " t/s");
      tps.setAttribute("data-tps-id", ag.id);
      wrap.appendChild(tps);
    }
    return wrap;
  }

  function mkElapsed(ag) {
    var sp = elMk("span", "ov2-elapsed", formatDuration(ag.elapsedSec));
    sp.setAttribute("data-elapsed-id", ag.id);
    return sp;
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

  /* ===== VARIANT A: Wide Telemetry Ribbons ===== */
  function buildRibbonNode(ag, isChild) {
    var btn = elMk("button", isChild ? "ov2-interactive ov2-child-strip" : "ov2-interactive ov2-ribbon");
    btn.type = "button";
    wireAgentClick(btn, ag);

    var r1 = elMk("div", "ov2-rib-r1");
    r1.appendChild(mkDot(ag));
    r1.appendChild(mkRoleTag(ag));
    r1.appendChild(elMk("span", "ov2-label", ag.label));
    r1.appendChild(mkTierPill(ag));
    if (!isChild || ag.branch !== "read-only") {
      r1.appendChild(mkBranchPill(ag));
    }
    appendSignalPills(r1, ag);
    r1.appendChild(mkElapsed(ag));
    btn.appendChild(r1);

    var r2 = elMk("div", "ov2-rib-r2");
    r2.appendChild(mkPhaseTag(ag));
    r2.appendChild(elMk("span", "ov2-tool-tx", ag.toolPreview));
    r2.appendChild(mkContextInline(ag, state.cols === "2"));
    btn.appendChild(r2);

    return btn;
  }

  function renderVariantA(pack, agents) {
    agents.forEach(function (ag) {
      var group = elMk("div", "ov2-ribbon-group");
      group.appendChild(buildRibbonNode(ag, false));

      var children = visibleChildren(ag);
      if (children.length) {
        var chWrap = elMk("div", "ov2-ribbon-children");
        children.forEach(function (ch) {
          chWrap.appendChild(buildRibbonNode(ch, true));
        });
        group.appendChild(chWrap);
      }
      pack.appendChild(group);
    });
  }

  /* ===== VARIANT B: 2-Up Rich Agent Cards ===== */
  function renderVariantB(pack, agents) {
    agents.forEach(function (ag) {
      var card = elMk("button", "ov2-interactive ov2-card");
      card.type = "button";
      wireAgentClick(card, ag);

      var hd = elMk("div", "ov2-card-hd");
      hd.appendChild(mkDot(ag));
      hd.appendChild(mkRoleTag(ag));
      hd.appendChild(elMk("span", "ov2-label", ag.label));
      hd.appendChild(mkElapsed(ag));
      card.appendChild(hd);

      var sub = elMk("div", "ov2-card-sub");
      sub.appendChild(mkTierPill(ag));
      sub.appendChild(mkBranchPill(ag));
      appendSignalPills(sub, ag);
      card.appendChild(sub);

      var well = elMk("div", "ov2-card-well");
      well.appendChild(mkPhaseTag(ag));
      well.appendChild(elMk("span", "ov2-tool-tx", ag.toolPreview));
      card.appendChild(well);

      var ft = elMk("div", "ov2-card-ft");
      ft.appendChild(mkContextInline(ag, false));
      ft.appendChild(elMk("span", "ov2-turn-chip", "턴 " + ag.turns));
      card.appendChild(ft);

      var children = visibleChildren(ag);
      if (children.length) {
        var chWrap = elMk("div", "ov2-card-children");
        children.forEach(function (ch) {
          var mini = elMk("button", "ov2-interactive ov2-child-mini");
          mini.type = "button";
          wireAgentClick(mini, ch);
          mini.appendChild(mkDot(ch));
          mini.appendChild(mkRoleTag(ch));
          mini.appendChild(elMk("span", "ov2-label", ch.label));
          mini.appendChild(mkTierPill(ch));
          mini.appendChild(mkElapsed(ch));
          chWrap.appendChild(mini);
        });
        card.appendChild(chWrap);
      }

      pack.appendChild(card);
    });
  }

  /* ===== VARIANT C: Hero Active + History Strip ===== */
  function renderHeroCard(ag) {
    var hero = elMk("button", "ov2-interactive ov2-hero-card");
    hero.type = "button";
    wireAgentClick(hero, ag);

    var hd = elMk("div", "ov2-hero-hd");
    hd.appendChild(mkDot(ag));
    hd.appendChild(mkRoleTag(ag));
    hd.appendChild(elMk("span", "ov2-label", ag.label));
    appendSignalPills(hd, ag);
    hd.appendChild(mkElapsed(ag));
    hero.appendChild(hd);

    var meta = elMk("div", "ov2-hero-meta");
    meta.appendChild(mkTierPill(ag));
    meta.appendChild(mkBranchPill(ag));
    hero.appendChild(meta);

    var well = elMk("div", "ov2-hero-well");
    var tline = elMk("div", "ov2-hero-tool-line");
    tline.appendChild(mkPhaseTag(ag));
    tline.appendChild(elMk("span", "ov2-tool-tx", ag.toolPreview));
    well.appendChild(tline);
    if (ag.liveSnippet) {
      well.appendChild(elMk("div", "ov2-hero-snippet", ag.liveSnippet));
    }
    hero.appendChild(well);

    var ft = elMk("div", "ov2-hero-ft");
    var pct = ctxPercent(ag);
    var bar = elMk("span", "ov2-ctx-bar " + ctxToneClass(pct));
    var fill = elMk("i");
    fill.style.width = pct + "%";
    bar.appendChild(fill);
    ft.appendChild(bar);
    ft.appendChild(elMk("span", "ov2-ctx-inline", formatK(ag.contextTokens) + " / " + formatK(ag.contextWindow) + " · " + pct + "%"));
    if (ag.status === "running" && ag.outputTps > 0) {
      var tps = elMk("span", "ov2-tps ov2-turn-chip", Math.round(ag.outputTps) + " t/s");
      tps.setAttribute("data-tps-id", ag.id);
      ft.appendChild(tps);
    }
    ft.appendChild(elMk("span", "ov2-turn-chip", "턴 " + ag.turns));
    hero.appendChild(ft);

    var children = visibleChildren(ag);
    if (children.length) {
      var chWrap = elMk("div", "ov2-card-children");
      children.forEach(function (ch) {
        chWrap.appendChild(buildRibbonNode(ch, true));
      });
      hero.appendChild(chWrap);
    }
    return hero;
  }

  function renderHistoryStrip(ag) {
    var strip = elMk("button", "ov2-interactive ov2-history-strip");
    strip.type = "button";
    wireAgentClick(strip, ag);

    var r1 = elMk("div", "ov2-hist-r1");
    r1.appendChild(mkDot(ag));
    r1.appendChild(mkRoleTag(ag));
    r1.appendChild(elMk("span", "ov2-label", ag.label));
    r1.appendChild(mkTierPill(ag));
    r1.appendChild(mkElapsed(ag));
    strip.appendChild(r1);

    var r2 = elMk("div", "ov2-hist-r2");
    r2.appendChild(mkPhaseTag(ag));
    r2.appendChild(elMk("span", "ov2-tool-tx", ag.toolPreview));
    r2.appendChild(mkContextInline(ag, true));
    strip.appendChild(r2);

    return strip;
  }

  function renderVariantC(pack, agents) {
    var stack = elMk("div", "ov2-hero-stack");
    var heroes = [];
    var strips = [];

    agents.forEach(function (ag) {
      if (ag.status === "running" || ag.status === "failed") {
        heroes.push(ag);
      } else {
        strips.push(ag);
      }
    });

    heroes.forEach(function (ag) {
      stack.appendChild(renderHeroCard(ag));
    });

    if (strips.length) {
      var stripGrid = elMk("div", "ov2-strip-grid");
      strips.forEach(function (ag) {
        stripGrid.appendChild(renderHistoryStrip(ag));
      });
      stack.appendChild(stripGrid);
    }

    pack.appendChild(stack);
  }

  /* ===== 1-Col Inline Fallback Renderer ===== */
  function renderFallbackCards(container, agents) {
    agents.forEach(function (ag) {
      var card = elMk("button", "ov2-interactive ov2-fb-card");
      card.type = "button";
      wireAgentClick(card, ag);

      var r1 = elMk("div", "ov2-fb-r1");
      r1.appendChild(mkDot(ag));
      r1.appendChild(mkRoleTag(ag));
      r1.appendChild(elMk("span", "ov2-label", ag.label));
      r1.appendChild(mkTierPill(ag));
      r1.appendChild(mkElapsed(ag));
      card.appendChild(r1);

      var r2 = elMk("div", "ov2-fb-r2");
      r2.appendChild(mkPhaseTag(ag));
      r2.appendChild(elMk("span", "ov2-tool-tx", ag.toolPreview));
      r2.appendChild(mkContextInline(ag, true));
      card.appendChild(r2);

      container.appendChild(card);

      var children = visibleChildren(ag);
      if (children.length) {
        var chWrap = elMk("div", "ov2-fb-children");
        children.forEach(function (ch) {
          var sub = elMk("button", "ov2-interactive ov2-fb-card");
          sub.type = "button";
          wireAgentClick(sub, ch);
          var sr1 = elMk("div", "ov2-fb-r1");
          sr1.appendChild(mkDot(ch));
          sr1.appendChild(mkRoleTag(ch));
          sr1.appendChild(elMk("span", "ov2-label", ch.label));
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
        var hb = elMk("span", "hb sm");
        hb.setAttribute("data-h", ag.harness);
        btn.appendChild(hb);
        var lbl = elMk("strong", "", ag.label);
        lbl.style.flex = "1 1 0";
        lbl.style.minWidth = "0";
        lbl.style.overflow = "hidden";
        lbl.style.textOverflow = "ellipsis";
        lbl.style.whiteSpace = "nowrap";
        btn.appendChild(lbl);
        btn.appendChild(mkElapsed(ag));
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
        var wrap = elMk("div", "ov2-bay-wrap");
        var pack = elMk("div", "d-ov-agents-pack");
        if (state.variant === "a") renderVariantA(pack, agents);
        else if (state.variant === "b") renderVariantB(pack, agents);
        else renderVariantC(pack, agents);

        wrap.appendChild(pack);
        wrap.appendChild(elMk("span", "ov2-bridge"));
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
        if (e.target.closest(".ov2-interactive")) return;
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
    el.botStat.textContent = "실행 중 " + stats.running + (stats.failed ? " · 실패 " + stats.failed : "");
    el.railRunChip.textContent = "실행 " + stats.running;
    if (state.cols === "1") {
      el.botHint.textContent = "1열 폴백 모드 · 좁은 화면에서는 각 토픽 카드 하단에 에이전트 카드가 인라인 배치됩니다";
    } else {
      el.botHint.textContent = "좌측 스크림 빈 여백 클릭 시 Overview 닫힘(투과) · 에이전트 카드 클릭 시 퀵 인스펙터 열림";
    }
  }

  /* ===== Aggressive Horizontal Scrim Geometry Sync ===== */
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
      el.bayMeasure.textContent = "1-col 인라인 폴백 (" + Math.round(vr.width) + "px)";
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
          "에이전트 카드 바깥의 빈 스크림 공간을 클릭해 Overview를 닫았습니다.",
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
    el.apRoleTag.setAttribute("data-role", ag.roleTag);
    el.apRole.textContent = ag.label;
    el.apHarnessTier.textContent = ag.tier + (ag.effort ? " · " + ag.effort : "");
    el.apCid.textContent = ag.replyId;

    el.apStatePill.setAttribute("data-status", ag.status);
    var dot = el.apStatePill.querySelector(".d-ov-ag-dot");
    dot.setAttribute("data-status", ag.status);
    dot.setAttribute("data-phase", ag.phase || "idle");
    el.apStateTxt.textContent = ag.status + " · " + ag.phaseLabel;
    el.apTurns.textContent = "턴 " + ag.turns;
    el.apElapsed.textContent = formatDuration(ag.elapsedSec);

    var pct = ctxPercent(ag);
    var tpsStr = ag.status === "running" && ag.outputTps > 0 ? " · " + Math.round(ag.outputTps) + " t/s" : "";
    el.apCtxVal.textContent = formatK(ag.contextTokens) + " / " + formatK(ag.contextWindow) + " · " + pct + "%" + tpsStr;
    el.apCtxFill.style.width = pct + "%";
    el.apCtxFill.className = "d-ov-ctx-fill " + ctxToneClass(pct);

    var dirty = formatDirtySummary(ag.dirty);
    el.apBranch.textContent = ag.branch + (dirty ? " · " + dirty : "");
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

    el.apWellLbl.textContent = ag.status === "running" ? "현재 실행 중인 도구 / 툴 호출" : ag.status === "failed" ? "실패 진단 / 종료 원인" : "마지막 턴 요약";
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

    var nodes = el.ovList.querySelectorAll(".ov2-interactive");
    for (var i = 0; i < nodes.length; i++) {
      nodes[i].setAttribute("aria-expanded", nodes[i].getAttribute("data-agent-id") === agentId ? "true" : "false");
    }

    var vr = el.viewport.getBoundingClientRect();
    var ar = anchorEl.getBoundingClientRect();
    var popW = 396;
    var popH = el.agentPop.offsetHeight || 340;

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
    var nodes = el.ovList.querySelectorAll('.ov2-interactive[aria-expanded="true"]');
    for (var i = 0; i < nodes.length; i++) {
      nodes[i].setAttribute("aria-expanded", "false");
    }
  }

  /* ===== Control Bindings ===== */
  function applyVariant(variant) {
    state.variant = variant;
    el.viewport.setAttribute("data-variant", variant);
    doc.querySelectorAll("button[data-variant]").forEach(function (b) {
      b.setAttribute("aria-pressed", b.getAttribute("data-variant") === variant ? "true" : "false");
    });
    api.savePrefs({ variant: variant });
    closeAgentPopover();
    renderOverview();
  }

  function applyCols(cols) {
    state.cols = cols;
    el.viewport.setAttribute("data-cols", cols);
    doc.querySelectorAll("button[data-cols]").forEach(function (b) {
      b.setAttribute("aria-pressed", b.getAttribute("data-cols") === cols ? "true" : "false");
    });
    api.savePrefs({ cols: cols });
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
    doc.querySelectorAll("button[data-variant]").forEach(function (btn) {
      btn.addEventListener("click", function () { applyVariant(btn.getAttribute("data-variant")); });
    });

    doc.querySelectorAll("button[data-cols]").forEach(function (btn) {
      btn.addEventListener("click", function () { applyCols(btn.getAttribute("data-cols")); });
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
      if (e.target.closest(".ov2-interactive, .d-ov-card")) return;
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
      if (e.target.closest(".ov2-interactive, .mk-ql-ag-row")) return;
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
              el.apCtxVal.textContent = formatK(found.agent.contextTokens) + " / " + formatK(found.agent.contextWindow) + " · " + pct + "% · " + Math.round(found.agent.outputTps) + " t/s";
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

    var prefs = snap.prefs || {};
    if (prefs.variant) state.variant = prefs.variant;
    if (prefs.cols) state.cols = prefs.cols;
    if (prefs.closedMode) state.closedMode = prefs.closedMode;
    if (prefs.theme) state.theme = prefs.theme;

    renderRail();
    renderConversation();
    renderBoard();
    bindEvents();

    applyTheme(state.theme);
    applyVariant(state.variant);
    applyCols(state.cols);
    applyClosedMode(state.closedMode);
    setOverviewOpen(true, "init");
    startTicker();
  }

  init();
})();
