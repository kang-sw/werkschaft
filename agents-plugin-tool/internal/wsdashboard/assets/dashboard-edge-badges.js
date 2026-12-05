// Floating activity chips and fixed body-portal details.
// Decorations retain keyed anchors across disclosure and live updates.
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
      if (d.state === "thinking" || d.state === "tool") b.appendChild(edgeEl("i", "spin"));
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
    btn.setAttribute("aria-controls", "edge-badge-popover");
    btn.addEventListener("mouseenter", function () { edgeOnEnter(btn); });
    btn.addEventListener("mouseleave", function () { edgeOnLeave(btn); });
    btn.addEventListener("focus", function () { edgeOnEnter(btn); });
    btn.addEventListener("blur", function (e) {
      if (edgePop && e.relatedTarget && edgePop.contains(e.relatedTarget)) return;
      if (!edgePopPinned) edgeScheduleHide();
    });
    btn.addEventListener("keydown", function (e) {
      if (e.key !== "ArrowDown") return;
      e.preventDefault();
      e.stopPropagation();
      edgePopShow(btn, true);
      var first = edgePop && edgePop.querySelector(".d-edge-pop-item");
      if (first) first.focus();
    });
    btn.addEventListener("click", function (e) {
      e.preventDefault();
      e.stopPropagation();
      edgeOnClick(btn);
    });
    return btn;
  }

  var edgeLayer = null, edgeResize = null;
  function edgeOverlay() {
    var convo = edgeConvo();
    if (!convo) return null;
    if (!edgeLayer || edgeLayer.parentElement !== convo.parentElement) {
      if (edgeLayer) edgeLayer.remove();
      edgeLayer = edgeEl("div", "d-edge-overlay");
      convo.parentElement.appendChild(edgeLayer);
    }
    return edgeLayer;
  }

  // Trace metadata can extend across the seam from the preceding row. Read
  // painted text once per placement pass; ordinary bubble chips keep right:12px.
  function edgeTraceObstacles(convo) {
    var boxes = [];
    if (!doc.createTreeWalker || !doc.createRange) return boxes;
    var walker = doc.createTreeWalker(convo, 4), node;
    var range = doc.createRange();
    while ((node = walker.nextNode())) {
      if (!node.textContent.trim()) continue;
      var parent = node.parentElement;
      if (!parent || !parent.getClientRects().length ||
          (parent.checkVisibility && !parent.checkVisibility())) continue;
      range.selectNodeContents(node);
      Array.prototype.forEach.call(range.getClientRects(), function (rect) { boxes.push(rect); });
    }
    convo.querySelectorAll("svg, .row-icon, .arr, input, select, textarea, button:not(.wbc-toggle)").forEach(function (control) {
      if (!control.getClientRects || !control.getClientRects().length ||
          (control.checkVisibility && !control.checkVisibility())) return;
      boxes.push(control.getBoundingClientRect());
    });
    return boxes;
  }

  function edgeTraceSlot(rect, width, boxes, bounds, height, reservedRight) {
    height = height || 20;
    reservedRight = reservedRight === undefined ? 96 : reservedRight;
    var preferredTop = rect.top - 16;
    var preferredLeft = rect.right - reservedRight - width;
    // Trace slots reserve the rightmost 96px for metadata; ordinary fallback
    // slots pass their normal 12px edge inset.
    var minLeft = rect.left, maxLeft = preferredLeft;
    function at(top) {
      var blocked = boxes.filter(function (b) { return b.top < top + height && b.bottom > top; });
      // Every free horizontal interval has an endpoint at the row boundary or
      // an obstacle edge. Test those endpoints, never clamp a colliding result.
      var candidates = [Math.max(minLeft, Math.min(maxLeft, preferredLeft)), minLeft, maxLeft];
      blocked.forEach(function (b) { candidates.push(b.left - width, b.right); });
      candidates.sort(function (a, b) { return Math.abs(a - preferredLeft) - Math.abs(b - preferredLeft); });
      for (var i = 0; i < candidates.length; i++) {
        var left = candidates[i];
        if (left < minLeft || left > maxLeft) continue;
        if (!blocked.some(function (b) { return left < b.right && left + width > b.left; })) return {left:left, top:top};
      }
      return null;
    }
    var slot = at(preferredTop);
    if (slot) return slot;
    // A wrapped report may occupy the entire preferred seam. Search obstacle
    // boundaries vertically, re-solving horizontal clearance at each height.
    var tops = [bounds.top, bounds.bottom - height, rect.bottom];
    boxes.forEach(function (b) { tops.push(b.top - height - 1, b.bottom + 1); });
    tops.sort(function (a, b) { return Math.abs(a - preferredTop) - Math.abs(b - preferredTop); });
    for (var i = 0; i < tops.length; i++) {
      if (tops[i] < bounds.top || tops[i] + height > bounds.bottom) continue;
      slot = at(tops[i]);
      if (slot) return slot;
    }
    // No paint is safer than placing a control over content if the entire
    // bounded region is occupied. A later content/scroll/resize event retries.
    return null;
  }

  function edgePositionChips() {
    var convo = edgeConvo();
    if (!convo || !edgeLayer) return;
    var frame = convo.getBoundingClientRect();
    var shell = edgeLayer.getBoundingClientRect();
    var clip = "inset(" + Math.max(0, frame.top - shell.top) + "px 0 " + Math.max(0, shell.bottom - frame.bottom) + "px 0)";
    var traceRects = edgeTraceObstacles(convo);
    var placedRects = [];
    var positions = Array.prototype.map.call(edgeLayer.querySelectorAll(".d-edge-cluster"), function (btn) {
      var anchor = btn.edgeAnchor;
      if (!anchor || !anchor.isConnected) return null;
      var r = anchor.getBoundingClientRect();
      var width = btn.offsetWidth || 0;
      var height = btn.offsetHeight || 20;
      var contentTop = frame.top + convo.clientTop - convo.scrollTop;
      var bounds = {top:contentTop, bottom:contentTop + convo.scrollHeight};
      if (r.bottom > frame.top && r.top < frame.bottom) {
        bounds.top = Math.max(bounds.top, frame.top);
        bounds.bottom = Math.min(bounds.bottom, frame.bottom);
      }
      var isTrace = anchor.matches("summary.conv-row");
      var preferred = {
        left:Math.min(r.right, frame.right) - 12 - width,
        top:r.top - 16,
        right:Math.min(r.right, frame.right) - 12,
        bottom:r.top - 16 + height
      };
      var boxes = traceRects.concat(placedRects);
      var badgeCollision = placedRects.some(function (box) {
        return preferred.left < box.right && preferred.right > box.left &&
          preferred.top < box.bottom && preferred.bottom > box.top;
      });
      var slot = isTrace ? edgeTraceSlot(r, width, boxes, bounds, height, 96) :
        (badgeCollision ? edgeTraceSlot(r, width, boxes, bounds, height, 12) :
          {left:preferred.left, top:preferred.top});
      if (slot && r.width && r.height) {
        placedRects.push({left:slot.left, top:slot.top,
          right:slot.left + width, bottom:slot.top + height});
      }
      return {btn:btn, top:((slot ? slot.top : r.top - 16) - shell.top) + "px",
        left:((slot ? slot.left : r.left) - shell.left) + "px",
        visibility:slot && r.width && r.height ? "" : "hidden"};
    });
    if (edgeLayer.style.clipPath !== clip) edgeLayer.style.clipPath = clip;
    positions.forEach(function (p) {
      if (!p) return;
      ["top", "left", "visibility"].forEach(function (key) {
        if (p.btn.style[key] !== p[key]) p.btn.style[key] = p[key];
      });
    });
  }

  // Anchors are read only: badges never participate in conversation flow.
  function edgeHeaderFor(host) {
    if (!host) return null;
    var summary = host.querySelector(":scope > summary");
    var header = summary || host.querySelector(".conv-row, .mh, .apmeta, header, .d-edge-header");
    return header || host;
  }

  function edgeEnsureHeader(header, kind, sum, targetEl, active) {
    if (!header) return;
    var layer = edgeOverlay();
    var btn = header.edgeBadge;
    if (!btn || btn.parentElement !== layer) {
      btn = edgeCreateClusterBtn();
      header.edgeBadge = btn;
      layer.appendChild(btn);
    }
    btn.edgeAnchor = header;
    edgeBuildClusterBtn(btn, kind, sum, targetEl);
    active.add(btn);
  }

  function edgeSyncTurn(turn, host, lookup, active) {
    if (edgeRowHidden(turn) || edgeRowHidden(host)) return;
    var drawer = turn.querySelector(":scope > [data-conv-turn-drawer]");
    var events = drawer ? edgeCollectCarriers(drawer, lookup) : [];
    if (events.length) edgeEnsureHeader(edgeHeaderFor(turn), "turn", edgeSummarizeEvents(events), turn, active);
  }

  function edgeSyncContainer(box, lookup, active) {
    if (!box || !box.children) return;
    var kids = Array.prototype.slice.call(box.children);
    var byKey = Object.create(null);
    kids.forEach(function (c) {
      if (!c || c.nodeType !== 1 || c.hasAttribute("data-turn-absorbed") ||
          c.hasAttribute("data-turn-live-absorbed") || c.hasAttribute("data-absorbed")) return;
      var turn = c.hasAttribute("data-conv-turn") ? c : c.matches(".turn-plain-host") ? c.querySelector("[data-conv-turn-plain]") : null;
      var key = turn ? turn.getAttribute("data-turn-key") : "";
      if (key) byKey[key] = c;
      var entry = c.getAttribute("data-entry");
      if (entry && !byKey[entry]) byKey[entry] = c;
    });
    kids.forEach(function (c) {
      if (!c || c.nodeType !== 1 || c.hasAttribute("data-wb-merged-card") || c.matches(".wbupdate")) return;
      if (c.matches(".wb-turn-cluster")) {
        var events = [];
        (c.wbKeys || []).forEach(function (key) {
          edgeCollectCarriers(byKey[key], lookup).forEach(function (ev) { events.push(ev); });
        });
        if (events.length) edgeEnsureHeader(c, "cluster", edgeSummarizeEvents(events), c, active);
        return;
      }
      if (edgeRowHidden(c)) return;
      if (c.hasAttribute("data-conv-turn")) {
        edgeSyncTurn(c, c, lookup, active);
        return;
      }
      if (c.matches(".turn-plain-host")) {
        var turn = c.querySelector("[data-conv-turn-plain]");
        if (turn) edgeSyncTurn(turn, c, lookup, active);
        return;
      }
      if (c.matches("article.mail-block, div.mailline, details.mailline, details.apanswered, details.au-tools")) {
        var rowEvents = edgeCollectCarriers(c, lookup);
        if (rowEvents.length) edgeEnsureHeader(edgeHeaderFor(c), "row", edgeSummarizeEvents(rowEvents), c, active);
        return;
      }
      if (c.matches(".au-tools")) {
        c.querySelectorAll("li").forEach(function (li) {
          var call = li.querySelector(":scope > details.au-call-details[data-agent-action]");
          var ev = call ? edgeEventFromCarrier(call, lookup) : null;
          if (ev) edgeEnsureHeader(edgeHeaderFor(call), "row", edgeSummarizeEvents([ev]), call, active);
        });
      }
    });
  }

  function edgeBadgesSync() {
    edgeCancelSchedule();
    var convo = edgeConvo();
    if (!convo || edgeSyncing) return;
    edgeSyncing = true;
    try {
      var active = new Set();
      if (!edgeIsCompact()) {
        var lookup = edgeBuildAgentLookup();
        edgeSyncContainer(convo.querySelector(".centries"), lookup, active);
        edgeSyncContainer(convo.querySelector(".clive"), lookup, active);
        var apbox = convo.querySelector("#apbox");
        if (apbox && !apbox.hidden) apbox.querySelectorAll(".apcard[data-agent-id]").forEach(function (card) {
          if (card.hidden) return;
          var ev = edgeEventFromCarrier(card, lookup);
          if (ev) edgeEnsureHeader(edgeHeaderFor(card), "row", edgeSummarizeEvents([ev]), card, active);
        });
      } else edgePopHide();
      (edgeLayer ? edgeLayer.querySelectorAll(".d-edge-cluster") : []).forEach(function (btn) {
        if (!active.has(btn)) {
          if (btn === edgePopOwner) edgePopHide();
          btn.remove();
        }
      });
      if (edgePopOwner && !edgePopOwner.isConnected) edgePopHide();
      edgePositionChips();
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
          if (n.classList && n.classList.contains("d-edge-cluster")) continue;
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
    if (edgeResize) edgeResize.disconnect();
    if (typeof ResizeObserver === "function") {
      edgeResize = new ResizeObserver(edgeBadgesSchedule);
      edgeResize.observe(convo);
      [convo.querySelector(".centries"), convo.querySelector(".clive")].forEach(function (box) {
        if (box) edgeResize.observe(box);
      });
    }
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
      convo.addEventListener("scroll", edgePositionChips, {passive:true});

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
      if (e.key === "Escape" && edgePop && !edgePop.hidden) {
        var owner = edgePopOwner;
        if (owner && owner.focus) owner.focus();
        edgePopHide();
      }
    });
    if (typeof window !== "undefined" && window.addEventListener) {
      window.addEventListener("resize", function () {
        edgePositionChips();
        if (edgePop && !edgePop.hidden && edgePopOwner) edgePositionPop(edgePop, edgePopOwner);
      });
    }
    if (typeof onSessionReset === "function") {
      onSessionReset(function () {
        edgeCancelSchedule();
        if (edgeResize) { edgeResize.disconnect(); edgeResize = null; }
        if (edgeLayer) { edgeLayer.remove(); edgeLayer = null; }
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
