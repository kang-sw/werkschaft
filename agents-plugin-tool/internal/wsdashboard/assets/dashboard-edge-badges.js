// Left-edge subagent activity badges, Option B whiteboard-only inline hints,
// fixed body-portal summary popover, and compositor-only #agisland sync.
// Anchoring uses pure CSS position: sticky inside #convo (zero scroll listeners).
  var EDGE_HARNESS_CODE = { claude: "Cl", codex: "Co", agy: "Ag", werk: "Wk", pi: "Pi", "pi-rpc": "Pi" };
  var EDGE_HARNESS_NAME = { claude: "Claude", codex: "Codex", agy: "Antigravity", werk: "werk", pi: "Pi", "pi-rpc": "Pi" };
  var EDGE_ACT_PRI = { fail: 4, spawn: 3, recv: 2, send: 1 };
  var EDGE_ACT_GLYPH = { spawn: "+", send: "\u2191", recv: "\u2193", fail: "!" };
  var EDGE_MAX_EMBLEMS = 3;

  var edgeRaf = 0, edgeTimer = 0, edgeSyncing = false, edgeObserver = null;
  var edgePop = null, edgePopOwner = null, edgePopPinned = false, edgePopHideTimer = 0;
  var edgeFlashTimer = 0, edgeFlashCard = null;
  var edgeSyncedEls = [];
  var edgeMetaMap = typeof WeakMap === "function" ? new WeakMap() : null;

  function edgeT(key, a, b) {
    if (typeof wsT === "function") return wsT(key, a, b);
    return key;
  }

  function edgeFindAgentDetails(panel, targetId) {
    if (!panel || !targetId || !panel.querySelectorAll) return null;
    var want = "agent-" + targetId;
    var list = panel.querySelectorAll("details[data-key]");
    for (var i = 0; i < list.length; i++) {
      if (list[i].getAttribute("data-key") === want) return list[i];
    }
    return null;
  }

  function edgeIsCompact() {
    return typeof root !== "undefined" && root && root.getAttribute("data-compact") === "1";
  }

  function edgeConvo() {
    return typeof $ === "function" ? $("convo") : (typeof doc !== "undefined" && doc ? doc.getElementById("convo") : null);
  }

  function edgeEl(tag, cls, text) {
    var el = doc.createElement(tag);
    if (cls) el.className = cls;
    if (text !== undefined && text !== null) el.textContent = String(text);
    return el;
  }

  function edgeHarnessCode(h, pending) {
    if (pending) return "\u2026";
    if (!h) return "??";
    var k = String(h).toLowerCase();
    return EDGE_HARNESS_CODE[k] || k.slice(0, 2).toUpperCase();
  }

  function edgeHarnessName(h) {
    if (!h) return "";
    var k = String(h).toLowerCase();
    return EDGE_HARNESS_NAME[k] || h;
  }

  // Lookup live child metadata from hudRegistry (in-memory HUD index) and #r-tree/#agpop.
  function edgeBuildAgentLookup() {
    var byKey = Object.create(null);
    if (typeof hudRegistry === "object" && hudRegistry) {
      Object.keys(hudRegistry).forEach(function (id) {
        var entry = hudRegistry[id];
        if (!entry || !entry.data) return;
        var d = entry.data;
        var info = {
          id: d.id || id,
          replyId: d.replyId || "",
          harness: d.harness || "",
          label: d.label || d.id || id,
          state: d.state || "idle",
          live: true,
          inPanel: true
        };
        if (info.id) byKey[info.id] = info;
        if (info.replyId) byKey[info.replyId] = info;
      });
    }
    var panelHost = typeof agpop !== "undefined" && agpop ? agpop : (typeof doc !== "undefined" && doc ? doc.getElementById("agpop") : null);
    if (panelHost && panelHost.querySelectorAll) {
      panelHost.querySelectorAll("details[data-key]").forEach(function (d) {
        var k = d.getAttribute("data-key") || "";
        if (k.indexOf("agent-") !== 0) return;
        var id = k.slice(6);
        if (!id) return;
        var card = d.closest ? d.closest(".agp-card") : d.parentNode;
        var hb = d.querySelector(".hb[data-h]");
        var lbl = d.querySelector(".agp-label");
        var slug = d.querySelector(".agp-slug");
        var replyId = "";
        if (card && card.querySelector) {
          var closeBtn = card.querySelector("[data-reply-id]");
          if (closeBtn) replyId = closeBtn.getAttribute("data-reply-id") || "";
        }
        var existing = byKey[id] || (replyId && byKey[replyId]);
        if (existing) {
          existing.inPanel = true;
          if (!existing.harness && hb) existing.harness = hb.getAttribute("data-h") || "";
          if (!existing.label && lbl) existing.label = (lbl.textContent || "").trim();
          return;
        }
        var running = !!(card && card.classList && card.classList.contains("running"));
        var failed = !!(card && card.classList && card.classList.contains("failed"));
        var info = {
          id: id,
          replyId: replyId,
          harness: hb ? hb.getAttribute("data-h") || "" : "",
          label: lbl ? (lbl.textContent || "").trim() : (slug ? (slug.textContent || "").trim() : id),
          state: failed ? "failed" : running ? "thinking" : "ended",
          live: running,
          inPanel: true
        };
        byKey[id] = info;
        if (replyId) byKey[replyId] = info;
      });
    }
    return byKey;
  }

  function edgeRowHidden(el) {
    if (!el || el.nodeType !== 1) return true;
    if (el.hidden || el.hasAttribute("hidden")) return true;
    if (el.hasAttribute("data-wb-clustered") || el.hasAttribute("data-wb-folded") || el.hasAttribute("data-wb-merged") ||
        el.hasAttribute("data-turn-absorbed") || el.hasAttribute("data-turn-live-absorbed") ||
        el.hasAttribute("data-absorbed") || el.getAttribute("data-mail-wake") === "suppressed") {
      return true;
    }
    return false;
  }

  function edgeExtractSnippet(carrier) {
    if (!carrier || !carrier.querySelector) return "";
    if (carrier.matches && carrier.matches("details.au-call-details")) {
      var tool = carrier.querySelector(".au-tool");
      var args = carrier.querySelector(".au-args");
      var parts = [];
      if (tool && tool.textContent) parts.push(tool.textContent.trim());
      if (args && args.textContent) parts.push(args.textContent.trim());
      return parts.join(" ").slice(0, 96);
    }
    if (carrier.matches && carrier.matches(".apcard, .apanswered")) {
      var code = carrier.querySelector("code");
      var desc = carrier.querySelector(".apdesc");
      var ap = [];
      if (code && code.textContent) ap.push(code.textContent.trim());
      if (desc && desc.textContent) ap.push(desc.textContent.trim());
      return ap.join(" \u2014 ").slice(0, 96);
    }
    var mfirst = carrier.querySelector(".mfirst");
    if (mfirst && mfirst.textContent) return mfirst.textContent.trim().slice(0, 96);
    var mpeer = carrier.querySelector(".mpeer");
    if (mpeer && mpeer.textContent) return mpeer.textContent.trim().slice(0, 96);
    return (carrier.textContent || "").replace(/\s+/g, " ").trim().slice(0, 96);
  }

  function edgeExtractTime(carrier) {
    if (!carrier) return "";
    var scope = carrier.closest ? (carrier.closest(".d-turn-mail-gap, .mail-block, .mailline, .apcard, .apanswered, li") || carrier) : carrier;
    var t = scope && scope.querySelector ? scope.querySelector(".row-time time, time.t, .bm") : null;
    return t && t.textContent ? t.textContent.trim() : "";
  }

  function edgeEventFromCarrier(carrier, lookup) {
    if (!carrier || !carrier.getAttribute) return null;
    if (carrier.closest && carrier.closest(".wbupdate, [data-wb-merged-card], [data-wb-clone]")) return null;
    var action = (carrier.getAttribute("data-agent-action") || "").toLowerCase();
    if (!action) return null;
    var id = carrier.getAttribute("data-agent-id") || "";
    var harness = (carrier.getAttribute("data-agent-harness") || "").toLowerCase();
    var role = carrier.getAttribute("data-agent-role") || "";
    var perm = carrier.getAttribute("data-agent-perm") === "1" && !(carrier.matches && carrier.matches("details.apanswered"));
    // Escalate failed audit tool rows even when server emitted spawn/send.
    if (carrier.matches && carrier.matches("details.au-call-details")) {
      var sum = carrier.querySelector(":scope > summary");
      if (sum && sum.classList && sum.classList.contains("au-fail")) action = "fail";
    }
    // Child lifecycle reports also carry recv for the mail counter. Preserve
    // their agent identity without turning ordinary mailbox traffic into spawns.
    var reportEvent = !!(carrier.closest && carrier.closest('.child-report, .agent-note[data-wake-cause="subagent_done"], .agent-note[data-wake-cause="subagent_failed"]'));
    var toolName = carrier.querySelector(".au-tool");
    var fullToolName = toolName ? toolName.getAttribute("title") || toolName.textContent : "";
    var isSpawn = action === "spawn" || (action === "fail" && /agent[_.]spawn(?:_playbook)?$/.test(fullToolName));
    var mailAction = action === "send" || action === "recv" ? action :
      action === "fail" && /mailbox[_.]send$/.test(fullToolName) ? "send" :
      action === "fail" && !fullToolName && !isSpawn ? "recv" : "";
    var lookupId = id.replace(/^(?:agent|id):/, "");
    var liveInfo = lookup[id] || lookup[lookupId] || null;
    if (liveInfo) id = liveInfo.id || lookupId;
    var pending = !id && action === "spawn";
    if (liveInfo) {
      if (!harness && liveInfo.harness) harness = liveInfo.harness.toLowerCase();
      if (!role && liveInfo.label) role = liveInfo.label;
    }
    var state = "ended";
    if (pending) state = "pending";
    else if (perm) state = "permission";
    else if (action === "fail") state = "failed";
    else if (liveInfo) state = liveInfo.state || "idle";
    if (reportEvent && action === "recv") state = "idle";
    var label = (liveInfo && liveInfo.label) || role || id || (pending ? edgeT("js.edge.pending") : edgeT("js.edge.unknown"));
    return {
      action: action,
      spawnEvent: isSpawn,
      reportEvent: reportEvent,
      mailAction: mailAction,
      id: id,
      hudId: liveInfo ? liveInfo.id : "",
      replyId: liveInfo ? liveInfo.replyId : "",
      harness: harness,
      role: role,
      label: label,
      state: state,
      live: !!(liveInfo && liveInfo.live && !reportEvent),
      inPanel: !!(liveInfo && liveInfo.inPanel),
      pending: pending,
      perm: perm,
      snippet: edgeExtractSnippet(carrier),
      time: edgeExtractTime(carrier)
    };
  }

  function edgeCollectCarriers(rootEl, lookup) {
    var out = [];
    if (!rootEl) return out;
    if (rootEl.matches && rootEl.matches(".wbupdate, [data-wb-merged-card]")) return out;
    if (rootEl.hasAttribute && rootEl.hasAttribute("data-agent-action")) {
      var selfEv = edgeEventFromCarrier(rootEl, lookup);
      if (selfEv) out.push(selfEv);
    }
    if (rootEl.querySelectorAll) {
      rootEl.querySelectorAll("[data-agent-action]").forEach(function (node) {
        var ev = edgeEventFromCarrier(node, lookup);
        if (ev) out.push(ev);
      });
    }
    return out;
  }

  // Summarize an event-ordered list into distinct emblems (capped at 3),
  // overflow count, dominant action, and status flags.
  function edgeSummarizeEvents(events) {
    var distinct = [], seen = Object.create(null);
    var domAction = "", domPri = 0, hasFail = false, hasLive = false, hasPerm = false;
    events.forEach(function (ev, idx) {
      var pri = EDGE_ACT_PRI[ev.action] || 0;
      if (pri > domPri) { domPri = pri; domAction = ev.action; }
      if (ev.action === "fail" || ev.state === "failed") hasFail = true;
      if (ev.state === "thinking" || ev.state === "tool") hasLive = true;
      if (ev.perm || ev.state === "permission") hasPerm = true;
      var key = ev.id || ("pending:" + idx);
      if (!seen[key]) {
        seen[key] = {
          key: key,
          id: ev.id,
          hudId: ev.hudId,
          replyId: ev.replyId,
          harness: ev.harness,
          label: ev.label,
          state: ev.state,
          live: ev.live,
          inPanel: ev.inPanel,
          reportEvent: ev.reportEvent,
          pending: ev.pending,
          perm: ev.perm
        };
        distinct.push(seen[key]);
      } else {
        var d = seen[key];
        if (!d.harness && ev.harness) d.harness = ev.harness;
        if (ev.state === "failed" || ev.action === "fail") d.state = "failed";
        else if (ev.perm || ev.state === "permission") d.state = "permission";
        else if ((ev.state === "thinking" || ev.state === "tool") && d.state !== "failed") d.state = ev.state;
        if (ev.reportEvent) d.reportEvent = true;
        if (ev.live) d.live = true;
        if (ev.inPanel) d.inPanel = true;
      }
    });
    var visible, overflow = 0;
    if (distinct.length <= EDGE_MAX_EMBLEMS) {
      visible = distinct;
    } else {
      visible = distinct.slice(0, 2);
      overflow = distinct.length - 2;
    }
    return {
      events: events,
      distinct: distinct,
      visible: visible,
      overflow: overflow,
      dominantAction: domAction || "recv",
      hasFail: hasFail,
      hasLive: hasLive,
      hasPerm: hasPerm
    };
  }

  function edgeSummarySig(kind, sum) {
    var lang = typeof wsI18n === "object" && wsI18n ? wsI18n.lang : "";
    var parts = [kind, sum.dominantAction, sum.overflow, sum.hasFail ? 1 : 0, sum.hasLive ? 1 : 0, sum.hasPerm ? 1 : 0, lang];
    sum.events.forEach(function (ev) { parts.push([ev.action, ev.spawnEvent, ev.reportEvent, ev.mailAction, ev.id, ev.state, ev.live].join(":")); });
    sum.distinct.forEach(function (d) {
      parts.push([d.id || "p", d.harness, d.state, d.inPanel ? 1 : 0].join(":"));
    });
    parts.push("e" + sum.events.length);
    return parts.join("|");
  }

  function edgeActionLabel(act) {
    if (act === "spawn") return edgeT("js.edge.act.spawn");
    if (act === "send") return edgeT("js.edge.act.send");
    if (act === "fail") return edgeT("js.edge.act.fail");
    return edgeT("js.edge.act.recv");
  }

  function edgeStateLabel(ev) {
    if (ev.pending) return edgeT("js.edge.state.pending");
    if (ev.perm || ev.state === "permission") return edgeT("js.edge.state.permission");
    if (ev.state === "thinking") return edgeT("js.edge.state.thinking");
    if (ev.state === "tool") return edgeT("js.edge.state.tool");
    if (ev.state === "failed") return edgeT("js.edge.state.failed");
    if (ev.state === "idle" && ev.live) return edgeT("js.edge.state.idle");
    return edgeT("js.edge.state.ended");
  }

  function edgeBuildClusterBtn(btn, kind, sum, targetEl) {
    var sig = edgeSummarySig(kind, sum);
    if (edgeMetaMap) edgeMetaMap.set(btn, { kind: kind, sum: sum, targetEl: targetEl });
    if (btn.getAttribute("data-edge-sig") === sig) return;
    btn.setAttribute("data-edge-sig", sig);
    btn.className = "d-edge-cluster" +
      (sum.hasFail ? " d-edge-has-fail" : sum.hasPerm ? " d-edge-has-perm" : sum.hasLive ? " d-edge-has-live" : "");
    var countText = typeof wsTn === "function" ? wsTn("js.edge.agents", sum.distinct.length) : (sum.distinct.length + " agents");
    var actText = edgeActionLabel(sum.dominantAction);
    var aria = edgeT("js.edge.cluster.aria", countText, actText);
    btn.setAttribute("aria-label", aria);
    btn.setAttribute("aria-haspopup", "dialog");
    if (!btn.hasAttribute("aria-expanded")) btn.setAttribute("aria-expanded", "false");
    btn.textContent = "";
    var badges = edgeEl("span", "d-edge-badges" +
      (sum.visible.length === 2 && sum.overflow === 0 ? " d-edge-pair" : (sum.visible.length >= 3 || sum.overflow > 0) ? " d-edge-stacked" : ""));
    var spawnIds = Object.create(null);
    sum.events.forEach(function (ev) { if (ev.reportEvent || ev.action === "spawn" || (ev.action === "fail" && ev.spawnEvent)) spawnIds[ev.id || "pending"] = true; });
    var spawns = sum.distinct.filter(function (d) { return spawnIds[d.id || "pending"]; });
    var spawnVisible = spawns.slice(0, 2);
    badges.className = "d-edge-badges" + (spawnVisible.length === 2 ? " d-edge-pair" : "");
    var spawnOverflow = spawns.length - spawnVisible.length;
    spawnVisible.forEach(function (d) {
      var b = edgeEl("span", "d-edge-badge", edgeHarnessCode(d.harness, d.pending));
      b.setAttribute("data-lifecycle", d.reportEvent || d.state === "idle" || d.state === "ended" ? "idle-report" : "spawn");
      if (d.harness) b.setAttribute("data-h", d.harness);
      if (d.pending) b.setAttribute("data-pending", "1");
      if (d.state && d.state !== "ended" && d.state !== "idle" && d.state !== "pending") b.setAttribute("data-state", d.state);
      badges.appendChild(b);
    });
    if (spawns.length) { btn.appendChild(badges); btn.classList.add("d-edge-has-agents"); }
    if (spawnOverflow > 0) {
      btn.appendChild(edgeEl("span", "d-edge-plus", "+" + spawnOverflow));
    }
    var sends = sum.events.filter(function (ev) { return ev.mailAction === "send"; }).length;
    var recvs = sum.events.filter(function (ev) { return ev.mailAction === "recv"; }).length;
    if (sends || recvs) {
      var pill = edgeEl("span", "d-edge-mail-pill" + (sends && recvs ? "" : " d-edge-single-dir"));
      pill.setAttribute("aria-hidden", "true");
      [["recv", recvs, "↙"], ["send", sends, "↗"]].forEach(function (row) {
        if (!row[1]) return;
        var count = edgeEl("span", "d-edge-mail-count", row[2] + row[1]);
        count.setAttribute("data-act", row[0]);
        pill.appendChild(count);
      });
      btn.appendChild(pill);
    }
  }

  function edgeCreateClusterBtn() {
    var btn = edgeEl("button", "d-edge-cluster");
    btn.type = "button";
    btn.setAttribute("aria-expanded", "false");
    btn.addEventListener("mouseenter", function () { edgeOnEnter(btn); });
    btn.addEventListener("mouseleave", function () { edgeOnLeave(btn); });
    btn.addEventListener("focus", function () { edgeOnEnter(btn); });
    btn.addEventListener("blur", function (e) {
      if (edgePop && e.relatedTarget && edgePop.contains(e.relatedTarget)) return;
      if (!edgePopPinned) edgeScheduleHide();
    });
    btn.addEventListener("click", function (e) {
      e.preventDefault();
      e.stopPropagation();
      edgeOnClick(btn);
    });
    return btn;
  }

  // Attach/update a pure-CSS sticky .d-edge-track inside a tall non-<details> host
  // (or an open <details> host).
  function edgeEnsureTrack(host, kind, sum, targetEl, activeTracks) {
    if (!host.classList.contains("d-edge-host")) host.classList.add("d-edge-host");
    var track = null;
    for (var i = 0; i < host.children.length; i++) {
      if (host.children[i].classList && host.children[i].classList.contains("d-edge-track")) {
        track = host.children[i];
        break;
      }
    }
    if (!track) {
      track = edgeEl("div", "d-edge-track");
      track.setAttribute("data-edge-track", "1");
      var sticky = edgeEl("div", "d-edge-sticky");
      sticky.appendChild(edgeCreateClusterBtn());
      track.appendChild(sticky);
      host.insertBefore(track, host.firstChild);
    }
    var btn = track.querySelector(".d-edge-cluster");
    edgeBuildClusterBtn(btn, kind, sum, targetEl || host);
    activeTracks.add(track);
  }

  // Attach/update a zero-height preceding sibling anchor before a collapsed
  // single-row element (.wb-turn-cluster, closed .d-turn, closed .mailline).
  function edgeEnsureSibling(refEl, kind, sum, targetEl, activeSiblings) {
    var parent = refEl && refEl.parentNode;
    if (!parent) return;
    var sib = refEl.previousElementSibling;
    if (!sib || !sib.hasAttribute || !sib.hasAttribute("data-edge-anchor")) {
      sib = edgeEl("div", "d-edge-anchor d-edge-sibling");
      sib.setAttribute("data-edge-anchor", "1");
      var pin = edgeEl("div", "d-edge-sibling-pin");
      pin.appendChild(edgeCreateClusterBtn());
      sib.appendChild(pin);
      parent.insertBefore(sib, refEl);
    }
    var btn = sib.querySelector(".d-edge-cluster");
    edgeBuildClusterBtn(btn, kind, sum, targetEl || refEl);
    activeSiblings.add(sib);
  }

  // Option B inline agent count hint inside collapsed .wb-turn-cluster or closed .d-turn.
  // CSS hides .d-optb-inline-strip everywhere outside :root[data-wb-only]:not([data-compact="1"]).
  function edgeSyncOptBStrip(container, sum) {
    if (!container) return;
    var strip = container.querySelector(":scope > .d-optb-inline-strip");
    if (!sum || !sum.distinct.length) {
      if (strip) strip.hidden = true;
      return;
    }
    if (!strip) {
      strip = edgeEl("span", "d-optb-inline-strip");
      strip.appendChild(edgeEl("span", "d-optb-pill-hint"));
      container.appendChild(strip);
    }
    strip.hidden = false;
    var hint = strip.firstElementChild;
    var text = typeof wsTn === "function" ? wsTn("js.edge.optb.agents", sum.distinct.length) : (sum.distinct.length + " agents");
    if (hint && hint.textContent !== text) hint.textContent = text;
  }

  // ===== Main DOM sync pass =====
  function edgeSyncTurn(detailsEl, siblingRef, lookup, activeTracks, activeSiblings) {
    if (!detailsEl) return;
    if (edgeRowHidden(detailsEl) || edgeRowHidden(siblingRef)) {
      edgeSyncOptBStrip(detailsEl.querySelector("summary .d-turn-head"), null);
      return;
    }
    var drawer = detailsEl.querySelector(":scope > [data-conv-turn-drawer]");
    var head = detailsEl.querySelector("summary .d-turn-head");
    var events = drawer ? edgeCollectCarriers(drawer, lookup) : [];
    var sum = events.length ? edgeSummarizeEvents(events) : null;
    if (sum) edgeEnsureSibling(siblingRef, "turn", sum, detailsEl, activeSiblings);
    edgeSyncOptBStrip(head, detailsEl.open ? null : sum);
  }

  function edgeSyncContainer(box, lookup, activeTracks, activeSiblings) {
    if (!box || !box.children) return;
    var kids = Array.prototype.slice.call(box.children);
    var byKey = Object.create(null);
    kids.forEach(function (c) {
      if (!c || c.nodeType !== 1 || c.hasAttribute("data-edge-anchor")) return;
      if (c.hasAttribute("data-turn-absorbed") || c.hasAttribute("data-turn-live-absorbed") || c.hasAttribute("data-absorbed")) return;
      var tk = c.hasAttribute("data-conv-turn") ? c.getAttribute("data-turn-key") : "";
      if (!tk && c.matches && c.matches(".turn-plain-host")) {
        var pt = c.querySelector("[data-conv-turn-plain]");
        if (pt) tk = pt.getAttribute("data-turn-key") || "";
      }
      var ek = c.getAttribute("data-entry") || "";
      if (tk) byKey[tk] = c;
      if (ek && !byKey[ek]) byKey[ek] = c;
    });

    kids.forEach(function (c) {
      if (!c || c.nodeType !== 1) return;
      if (c.hasAttribute("data-edge-anchor") || c.hasAttribute("data-wb-merged-card")) return;
      if (c.matches && c.matches(".wbupdate")) return;

      // 1. Whiteboard-only turn cluster header button.
      if (c.matches && c.matches(".wb-turn-cluster")) {
        var expanded = c.getAttribute("aria-expanded") === "true";
        var main = c.querySelector(".wbc-main");
        if (expanded) {
          edgeSyncOptBStrip(main, null);
          return;
        }
        var keys = Array.isArray(c.wbKeys) ? c.wbKeys : [];
        var events = [];
        keys.forEach(function (k) {
          var member = byKey[k];
          if (!member) return;
          edgeCollectCarriers(member, lookup).forEach(function (ev) { events.push(ev); });
        });
        if (events.length) {
          var sum = edgeSummarizeEvents(events);
          edgeEnsureSibling(c, "cluster", sum, c, activeSiblings);
          edgeSyncOptBStrip(main, sum);
        } else {
          edgeSyncOptBStrip(main, null);
        }
        return;
      }

      if (edgeRowHidden(c)) return;

      // 2. Turn summary (<details class="d-turn">) or plain-turn wrapper (.turn-plain-host).
      if (c.hasAttribute("data-conv-turn")) {
        edgeSyncTurn(c, c, lookup, activeTracks, activeSiblings);
        return;
      }
      if (c.matches && c.matches(".turn-plain-host")) {
        var plainTurn = c.querySelector("[data-conv-turn-plain]");
        if (plainTurn && !plainTurn.hidden) edgeSyncTurn(plainTurn, c, lookup, activeTracks, activeSiblings);
        return;
      }

      // 3. Standalone mail-block / mailline / apanswered / orphan au-tools.
      if (c.matches && c.matches("article.mail-block, div.mailline")) {
        var mEvs = edgeCollectCarriers(c, lookup);
        if (mEvs.length) edgeEnsureTrack(c, "row", edgeSummarizeEvents(mEvs), c, activeTracks);
        return;
      }
      if (c.matches && c.matches("details.mailline, details.apanswered")) {
        var dEvs = edgeCollectCarriers(c, lookup);
        if (!dEvs.length) return;
        var dSum = edgeSummarizeEvents(dEvs);
        if (c.open) edgeEnsureTrack(c, "row", dSum, c, activeTracks);
        else edgeEnsureSibling(c, "row", dSum, c, activeSiblings);
        return;
      }
      if (c.matches && c.matches(".d-edge-row-wrap")) c = c.querySelector(".au-tools");
      if (c && c.matches && c.matches("details.au-tools")) {
        var toolEvents = edgeCollectCarriers(c, lookup);
        if (toolEvents.length) {
          if (!c.parentNode.classList.contains("d-edge-row-wrap")) {
            var wrap = edgeEl("div", "d-edge-row-wrap");
            c.parentNode.insertBefore(wrap, c);
            wrap.appendChild(c);
          }
          edgeEnsureSibling(c, "row", edgeSummarizeEvents(toolEvents), c, activeSiblings);
        }
        return;
      }
      if (c && c.matches && c.matches(".au-tools")) {
        c.querySelectorAll("li").forEach(function (li) {
          var call = li.querySelector(":scope > details.au-call-details[data-agent-action]");
          if (!call) return;
          var ev = edgeEventFromCarrier(call, lookup);
          if (ev) edgeEnsureTrack(li, "row", edgeSummarizeEvents([ev]), li, activeTracks);
        });
      }
    });
  }

  function edgeSyncApprovals(apbox, lookup, activeTracks) {
    if (!apbox || apbox.hidden) return;
    apbox.querySelectorAll(".apcard[data-agent-id]").forEach(function (card) {
      if (card.hidden) return;
      var ev = edgeEventFromCarrier(card, lookup);
      if (ev) edgeEnsureTrack(card, "row", edgeSummarizeEvents([ev]), card, activeTracks);
    });
  }

  function edgeBadgesSync() {
    edgeCancelSchedule();
    var convo = edgeConvo();
    if (!convo) return;
    if (edgeSyncing) return;
    edgeSyncing = true;
    try {
      if (edgeIsCompact()) {
        edgePopHide();
        convo.querySelectorAll("[data-edge-anchor], [data-edge-track]").forEach(function (n) { n.remove(); });
        convo.querySelectorAll(".d-edge-host").forEach(function (n) { n.classList.remove("d-edge-host"); });
        convo.querySelectorAll(".d-optb-inline-strip").forEach(function (n) { n.hidden = true; });
        return;
      }
      var lookup = edgeBuildAgentLookup();
      var activeTracks = typeof Set === "function" ? new Set() : null;
      var activeSiblings = typeof Set === "function" ? new Set() : null;
      var centries = convo.querySelector(".centries");
      var clive = convo.querySelector(".clive");
      var apbox = convo.querySelector("#apbox");

      edgeSyncContainer(centries, lookup, activeTracks, activeSiblings);
      edgeSyncContainer(clive, lookup, activeTracks, activeSiblings);
      edgeSyncApprovals(apbox, lookup, activeTracks);

      // Prune stale tracks and sibling anchors not touched in this pass.
      convo.querySelectorAll("[data-edge-track]").forEach(function (t) {
        if (!activeTracks || !activeTracks.has(t)) {
          var p = t.parentNode;
          if (edgePopOwner && t.contains(edgePopOwner)) edgePopHide();
          t.remove();
          if (p && p.classList) p.classList.remove("d-edge-host");
        }
      });
      convo.querySelectorAll("[data-edge-anchor]").forEach(function (s) {
        if (!activeSiblings || !activeSiblings.has(s)) {
          if (edgePopOwner && s.contains(edgePopOwner)) edgePopHide();
          s.remove();
        }
      });
      if (edgePopOwner && !convo.contains(edgePopOwner)) edgePopHide();
    } finally {
      if (edgeObserver && typeof edgeObserver.takeRecords === "function") edgeObserver.takeRecords();
      edgeSyncing = false;
    }
  }

  function edgeCancelSchedule() {
    if (edgeRaf && typeof cancelAnimationFrame === "function") cancelAnimationFrame(edgeRaf);
    if (edgeTimer) clearTimeout(edgeTimer);
    edgeRaf = 0;
    edgeTimer = 0;
  }

  function edgeBadgesSchedule() {
    if (edgeRaf || edgeTimer) return;
    var flush = function () {
      edgeRaf = 0;
      edgeTimer = 0;
      edgeBadgesSync();
    };
    if (typeof requestAnimationFrame === "function") edgeRaf = requestAnimationFrame(flush);
    else if (typeof setTimeout === "function") edgeTimer = setTimeout(flush, 0);
    else flush();
  }

  function edgeMutationRelevant(records) {
    if (!records || !records.length) return false;
    for (var i = 0; i < records.length; i++) {
      var rec = records[i];
      if (!rec) continue;
      if (rec.type === "attributes") return true;
      var lists = [rec.addedNodes, rec.removedNodes];
      for (var l = 0; l < lists.length; l++) {
        var nodes = lists[l];
        if (!nodes) continue;
        for (var j = 0; j < nodes.length; j++) {
          var n = nodes[j];
          if (!n || n.nodeType !== 1) continue;
          if (n.hasAttribute && (n.hasAttribute("data-edge-anchor") || n.hasAttribute("data-edge-track"))) continue;
          if (n.classList && n.classList.contains("d-optb-inline-strip")) continue;
          return true;
        }
      }
    }
    return false;
  }

  function edgeBindConvo() {
    var convo = edgeConvo();
    if (!convo) return;
    if (edgeObserver) { edgeObserver.disconnect(); edgeObserver = null; }
    if (typeof MutationObserver === "function") {
      edgeObserver = new MutationObserver(function (records) {
        if (edgeSyncing) return;
        if (edgeMutationRelevant(records)) edgeBadgesSchedule();
      });
      var opts = { childList: true, subtree: true, attributes: true, attributeFilter: ["hidden", "open", "data-wb-clustered", "data-wb-folded", "data-agent-id", "data-agent-action", "aria-expanded"] };
      edgeObserver.observe(convo, opts);
    }
    if (!convo.hasAttribute("data-edge-toggle-bound")) {
      convo.setAttribute("data-edge-toggle-bound", "1");
      // Capture-phase toggle fires whenever any <details> (.d-turn, .mailline, .apanswered) opens/closes.
      convo.addEventListener("toggle", function (e) {
        if (e.target && e.target.tagName === "DETAILS") edgeBadgesSchedule();
      }, true);
    }
  }

  (function edgeInit() {
    if (typeof doc === "undefined" || !doc) return;
    doc.addEventListener("ws-entries-merged", edgeBadgesSchedule);
    doc.addEventListener("ws-approval-rows-changed", edgeBadgesSchedule);
    doc.addEventListener("pointerdown", function (e) {
      if (!edgePop || edgePop.hidden) return;
      if (edgePop.contains(e.target)) return;
      if (edgePopOwner && edgePopOwner.contains(e.target)) return;
      edgePopHide();
    });
    doc.addEventListener("keydown", function (e) {
      if (e.key === "Escape" && edgePop && !edgePop.hidden) edgePopHide();
    });
    if (typeof window !== "undefined" && window.addEventListener) {
      window.addEventListener("resize", function () {
        if (edgePop && !edgePop.hidden && edgePopOwner) edgePositionPop(edgePop, edgePopOwner);
      });
    }
    if (typeof onSessionReset === "function") {
      onSessionReset(function () {
        edgeCancelSchedule();
        if (edgeFlashTimer) clearTimeout(edgeFlashTimer);
        if (edgeFlashCard && edgeFlashCard.classList) edgeFlashCard.classList.remove("d-edge-agp-flash");
        edgeFlashTimer = 0;
        edgeFlashCard = null;
        edgePopHide();
        if (edgeObserver) { edgeObserver.disconnect(); edgeObserver = null; }
      });
    }
    if (typeof onSessionBoot === "function") {
      onSessionBoot(function () {
        edgeBindConvo();
        edgeBadgesSync();
      });
    }
    if (typeof window !== "undefined") {
      window.WsEdgeBadges = {
        sync: edgeBadgesSync,
        schedule: edgeBadgesSchedule,
        closePopover: edgePopHide,
        summarize: edgeSummarizeEvents
      };
    }
    edgeBindConvo();
    edgeBadgesSync();
  })();
