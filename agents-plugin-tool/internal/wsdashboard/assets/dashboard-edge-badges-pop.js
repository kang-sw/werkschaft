// Left-edge subagent badge fixed body-portal popover and compositor-only #agisland sync.
  // ===== #agisland compositor-only sync & navigation =====
  function edgeClearHudSync() {
    while (edgeSyncedEls.length) {
      var el = edgeSyncedEls.pop();
      if (el && el.classList) el.classList.remove("d-edge-hud-sync");
    }
  }

  function edgeApplyHudSync(sum) {
    edgeClearHudSync();
    if (!sum || !sum.distinct.length) return;
    var island = typeof $ === "function" ? $("agisland") : (doc ? doc.getElementById("agisland") : null);
    if (!island || island.hidden) return;
    var nodes = island.querySelectorAll(".hud-node");
    var matchedIds = Object.create(null);
    var wanted = Object.create(null);
    var anyFoldedCandidate = false;
    sum.distinct.forEach(function (d) {
      if (d.pending) return;
      if (d.id) wanted[d.id] = true;
      if (d.hudId) wanted[d.hudId] = true;
      if (d.replyId) wanted[d.replyId] = true;
      if (d.live || d.inPanel) anyFoldedCandidate = true;
    });
    nodes.forEach(function (node) {
      var nid = node.getAttribute("data-id") || "";
      var ridAttr = node.getAttribute("data-reply-id") || "";
      if ((nid && wanted[nid]) || (ridAttr && wanted[ridAttr])) {
        node.classList.add("d-edge-hud-sync");
        edgeSyncedEls.push(node);
        if (nid) matchedIds[nid] = true;
        if (ridAttr) matchedIds[ridAttr] = true;
      }
    });
    // If a live/panel child is folded into .hud-folded, highlight that chip too.
    if (anyFoldedCandidate) {
      var anyUnmatched = sum.distinct.some(function (d) {
        if (d.pending || !(d.live || d.inPanel)) return false;
        return !(d.id && matchedIds[d.id]) && !(d.hudId && matchedIds[d.hudId]) && !(d.replyId && matchedIds[d.replyId]);
      });
      if (anyUnmatched) {
        var folded = island.querySelector(".hud-folded");
        if (folded && !folded.hidden) {
          folded.classList.add("d-edge-hud-sync");
          edgeSyncedEls.push(folded);
        }
      }
    }
  }

  function edgeFlashAgentCard(targetId) {
    if (edgeFlashTimer) clearTimeout(edgeFlashTimer);
    if (edgeFlashCard && edgeFlashCard.classList) edgeFlashCard.classList.remove("d-edge-agp-flash");
    edgeFlashCard = null;
    var panel = typeof agpop !== "undefined" && agpop ? agpop : (doc ? doc.getElementById("agpop") : null);
    if (!panel || !targetId) return;
    var det = edgeFindAgentDetails(panel, targetId);
    var card = det && det.closest ? det.closest(".agp-card") : null;
    if (!card) return;
    card.classList.add("d-edge-agp-flash");
    edgeFlashCard = card;
    edgeFlashTimer = setTimeout(function () {
      if (edgeFlashCard && edgeFlashCard.classList) edgeFlashCard.classList.remove("d-edge-agp-flash");
      edgeFlashCard = null;
      edgeFlashTimer = 0;
    }, 1800);
  }

  function edgeNavigateToAgent(agent) {
    if (!agent || agent.pending) return false;
    var panel = typeof agpop !== "undefined" && agpop ? agpop : (doc ? doc.getElementById("agpop") : null);
    if (!panel) return false;
    var targetId = agent.hudId || agent.id;
    if (!targetId) return false;
    if (typeof agOpen === "function") agOpen(true);
    // Re-check card after lazy tree materialization on agOpen(true).
    var det = edgeFindAgentDetails(panel, targetId);
    if (!det && agent.id && agent.id !== targetId) {
      targetId = agent.id;
      det = edgeFindAgentDetails(panel, targetId);
    }
    if (!det && !agent.live && !agent.inPanel) return false;
    if (typeof hudFocusNode === "function" && typeof agOpen === "function") {
      hudFocusNode(targetId, panel, agOpen);
    } else if (det) {
      det.open = true;
      var s = det.querySelector("summary");
      if (s && s.scrollIntoView) s.scrollIntoView({ block: "nearest" });
      if (s && s.focus) s.focus();
    }
    edgeFlashAgentCard(targetId);
    return true;
  }

  // ===== Fixed body-portal summary popover =====
  function edgeEnsurePop() {
    if (edgePop && edgePop.parentNode) return edgePop;
    var pop = edgeEl("div", "d-edge-pop");
    pop.id = "edge-badge-popover";
    pop.setAttribute("role", "dialog");
    pop.setAttribute("aria-label", edgeT("js.edge.pop.title"));
    pop.hidden = true;
    pop.addEventListener("mouseenter", function () {
      if (edgePopHideTimer) { clearTimeout(edgePopHideTimer); edgePopHideTimer = 0; }
    });
    pop.addEventListener("mouseleave", function () {
      if (!edgePopPinned) edgeScheduleHide();
    });
    if (doc && doc.body) doc.body.appendChild(pop);
    edgePop = pop;
    return pop;
  }

  function edgePositionPop(pop, anchorBtn) {
    if (!pop || !anchorBtn || !anchorBtn.getBoundingClientRect) return;
    var r = anchorBtn.getBoundingClientRect();
    var vw = typeof window !== "undefined" ? window.innerWidth : 1024;
    var vh = typeof window !== "undefined" ? window.innerHeight : 768;
    var pw = pop.offsetWidth || 310;
    var ph = pop.offsetHeight || 160;
    var left = Math.min(Math.max(12, r.right + 10), Math.max(12, vw - pw - 12));
    var top = Math.min(Math.max(12, r.top - 6), Math.max(12, vh - ph - 12));
    pop.style.left = Math.round(left) + "px";
    pop.style.top = Math.round(top) + "px";
  }

  function edgePopHide() {
    if (edgePopHideTimer) { clearTimeout(edgePopHideTimer); edgePopHideTimer = 0; }
    if (edgePopOwner) edgePopOwner.setAttribute("aria-expanded", "false");
    edgePopOwner = null;
    edgePopPinned = false;
    if (edgePop) edgePop.hidden = true;
    edgeClearHudSync();
  }

  function edgeScheduleHide() {
    if (edgePopHideTimer) clearTimeout(edgePopHideTimer);
    edgePopHideTimer = setTimeout(function () {
      edgePopHideTimer = 0;
      if (!edgePopPinned) edgePopHide();
    }, 150);
  }

  function edgePopShow(btn, pinned) {
    if (edgePopHideTimer) { clearTimeout(edgePopHideTimer); edgePopHideTimer = 0; }
    var meta = edgeMetaMap ? edgeMetaMap.get(btn) : null;
    if (!meta || !meta.sum || !meta.sum.events.length) return;
    var pop = edgeEnsurePop();
    if (edgePopOwner && edgePopOwner !== btn) edgePopOwner.setAttribute("aria-expanded", "false");
    edgePopOwner = btn;
    if (pinned) edgePopPinned = true;
    btn.setAttribute("aria-expanded", "true");

    var sum = meta.sum;
    var hasPanel = !!(typeof agpop !== "undefined" && agpop ? agpop : (doc ? doc.getElementById("agpop") : null));
    pop.textContent = "";

    var hd = edgeEl("div", "d-edge-pop-hd");
    hd.appendChild(edgeEl("span", null, edgeT("js.edge.pop.title")));
    var evText = typeof wsTn === "function" ? wsTn("js.edge.events", sum.events.length) : (sum.events.length + " events");
    hd.appendChild(edgeEl("span", "d-edge-pop-scope", evText));
    pop.appendChild(hd);

    var list = edgeEl("div", "d-edge-pop-list");
    sum.events.forEach(function (ev) {
      var canNav = hasPanel && !ev.pending && (ev.live || ev.inPanel);
      var item = edgeEl("button", "d-edge-pop-item");
      item.type = "button";
      if (!canNav) {
        item.setAttribute("data-readonly", "1");
        item.setAttribute("aria-disabled", "true");
      }
      var emb = edgeEl("span", "d-edge-badge", edgeHarnessCode(ev.harness, ev.pending));
      if (ev.harness) emb.setAttribute("data-h", ev.harness);
      if (ev.pending) emb.setAttribute("data-pending", "1");
      if (ev.state && ev.state !== "ended" && ev.state !== "idle" && ev.state !== "pending") emb.setAttribute("data-state", ev.state);
      item.appendChild(emb);

      var main = edgeEl("span", "d-edge-pop-main");
      var r1 = edgeEl("span", "d-edge-pop-r1");
      var pill = edgeEl("span", "d-edge-pop-pill", edgeActionLabel(ev.action));
      pill.setAttribute("data-act", ev.action);
      r1.appendChild(pill);
      r1.appendChild(edgeEl("span", "d-edge-pop-name", ev.label));
      var stLabel = edgeStateLabel(ev);
      if (ev.time) stLabel = stLabel + " \u00b7 " + ev.time;
      r1.appendChild(edgeEl("span", "d-edge-pop-state", stLabel));
      main.appendChild(r1);

      var sub = ev.snippet || (ev.harness ? edgeHarnessName(ev.harness) : "");
      if (sub) main.appendChild(edgeEl("span", "d-edge-pop-r2", sub));
      item.appendChild(main);

      if (canNav) {
        item.addEventListener("click", function (e) {
          e.preventDefault();
          e.stopPropagation();
          if (edgeNavigateToAgent(ev)) edgePopHide();
        });
      }
      list.appendChild(item);
    });
    pop.appendChild(list);

    var foot = edgeEl("div", "d-edge-pop-foot");
    if (meta.kind === "cluster" || meta.kind === "turn") {
      foot.appendChild(edgeEl("span", null, edgeT("js.edge.pop.hint.expand")));
    } else if (hasPanel && sum.distinct.some(function (d) { return !d.pending && (d.live || d.inPanel); })) {
      foot.appendChild(edgeEl("span", null, edgeT("js.edge.pop.hint.jump")));
    } else {
      foot.appendChild(edgeEl("span", null, edgeT("js.edge.pop.hint.readonly")));
    }
    pop.appendChild(foot);

    pop.hidden = false;
    edgePositionPop(pop, btn);
    edgeApplyHudSync(sum);
  }

  function edgeOnEnter(btn) {
    if (edgePopPinned && edgePopOwner && edgePopOwner !== btn) return;
    edgePopShow(btn, false);
  }

  function edgeOnLeave(btn) {
    if (edgePopPinned) return;
    if (edgePopOwner === btn) edgeScheduleHide();
  }

  function edgeOnClick(btn) {
    var meta = edgeMetaMap ? edgeMetaMap.get(btn) : null;
    if (!meta) return;
    if (meta.kind === "cluster" && meta.targetEl) {
      edgePopHide();
      if (typeof meta.targetEl.click === "function") meta.targetEl.click();
      return;
    }
    if (meta.kind === "turn" && meta.targetEl) {
      edgePopHide();
      meta.targetEl.open = true;
      edgeBadgesSchedule();
      return;
    }
    if (meta.sum.distinct.length === 1) {
      var single = meta.sum.distinct[0];
      if (!single.pending && (single.live || single.inPanel) && edgeNavigateToAgent(single)) {
        edgePopHide();
        return;
      }
    }
    if (edgePopPinned && edgePopOwner === btn) {
      edgePopHide();
    } else {
      edgePopShow(btn, true);
    }
  }
