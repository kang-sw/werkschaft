  // --- compact horizontal icon org-chart HUD -------------------------------
  var HUD_HARNESS_NAME = { claude: "Claude", codex: "Codex", agy: "Antigravity", werk: "werk" };
  var HUD_STATE_KEYS = {
    thinking: "js.hud.state.thinking",
    tool: "js.hud.state.tool",
    compacting: "js.hud.compacting",
    holding: "js.hud.state.holding",
    idle: "js.hud.state.idle",
    permission: "js.hud.state.permission",
    failed: "js.hud.state.failed"
  };
  var HUD_ANIMATION_STATE_KEY = { thinking: "ws-ring-chase", tool: "ws-ring-chase" };
  var HUD_HIDE_DELAY_MS = 160;
  var hudRegistry = {}, hudEdges = [], hudHoveredId = "", hudFoldedHovered = false, hudFoldedBtn = null, hudFoldedCount = 0, hudLead = "", hudBound = false, hudRO = null, hudRaf = 0, hudHideTimer = 0, hudDrawn = "", hudRedraw = true;
  // Background exec badges: hudXk holds the >= 1m exec groups fed by the bg exec
  // monitor's list reads (bgXkPull) and re-projects the tree when they change;
  // hudXkRoots gates those reads on the HUD showing agents.
  var XB = window.WsHudExecBadges || null, hudXkRoots = 0, hudXkOwners = new Map();
  var hudXk = XB ? XB.createController({
    onChange: function () { if (typeof agProject === "function") agProject(); },
    hidden: function () { return typeof pageHidden === "function" ? pageHidden() : !!doc.hidden; }
  }) : null;

  function hudCanControl() {
    return typeof root !== "undefined" && root.hasAttribute("data-can-control");
  }
  function hudClosed(replyId) {
    return typeof subagentClosing !== "undefined" && subagentClosing && subagentClosing[replyId] === "closed";
  }
  function hudPanelOpen(agpop) { return !!agpop && !agpop.hidden; }

  function hudStateText(st, holdingShell) {
    if (st === "holding" && holdingShell) return wsT("js.hud.state.holding_shell");
    return wsT(HUD_STATE_KEYS[st] || "js.hud.state.idle");
  }
  function hudReadData(tree) {
    var el = tree.querySelector(".ag-source .ag-hud-data"), raw = {};
    if (el) { try { raw = JSON.parse(el.textContent || "{}") || {}; } catch (e) { raw = {}; } }
    return {
      lead: typeof raw.lead === "string" ? raw.lead : "",
      completed: Number(raw.completed) || 0,
      folded: Number(raw.folded) || 0,
      observationEnded: Number(raw.observationEnded) || 0,
      peers: Number(raw.peers) || 0,
      roots: Array.isArray(raw.roots) ? raw.roots : []
    };
  }
  function hudParseInt(text) {
    var m = String(text || "").match(/\d+/);
    return m ? parseInt(m[0], 10) || 0 : 0;
  }
  function hudCollectOwnMeta(tree) {
    // A lazy stub (frame_window.go lazyTree) carries it as .ag-own-data.
    var data = tree.querySelector(".ag-source .ag-own-data"), own = null;
    if (data) { try { own = (JSON.parse(data.textContent || "{}") || {}).own; } catch (e) { own = null; } }
    if (own && typeof own === "object") {
      return Object.keys(own).reduce(function (m, id) {
        var o = own[id] || {};
        m[id] = { task: String(o.task || ""), done: Number(o.done) || 0, failed: Number(o.failed) || 0, outputTps: Number(o.tps) || 0 };
        return m;
      }, {});
    }
    var meta = {};
    q("details[data-key]", tree).forEach(function (d) {
      var k = d.getAttribute("data-key") || "";
      if (k.indexOf("agent-") !== 0) return;
      // The panel card's summary carries the row's task and counts as data
      // attributes (template agent), whatever rows the card's depth shows.
      var id = k.slice(6), sum = d.firstElementChild, text = "";
      if (!sum || sum.tagName !== "SUMMARY" || !sum.hasAttribute("data-task")) return;
      text = (sum.getAttribute("data-task") || "").trim();
      var done = hudParseInt(sum.getAttribute("data-done")), failed = hudParseInt(sum.getAttribute("data-failed")), tps = hudParseInt(sum.getAttribute("data-tps"));
      if (text || done > 0 || failed > 0 || tps > 0) meta[id] = { task: text, done: done, failed: failed, outputTps: tps };
    });
    return meta;
  }
  function hudBuildNode() {
    var wrap = doc.createElement("div"); wrap.className = "tree-node";
    var slot = doc.createElement("div"); slot.className = "node-slot";
    var btn = doc.createElement("button"); btn.type = "button"; btn.className = "hud-node";
    var ring = doc.createElement("span"); ring.className = "hud-ring";
    animationRingSvg(ring, false);
    var emb = doc.createElement("span"); emb.className = "hud-emblem hb";
    btn.appendChild(ring); btn.appendChild(emb);
    slot.appendChild(btn);
    wrap.appendChild(slot);
    return wrap;
  }
  function star4(cx, cy, r) {
    var k = r * 0.3;
    return "M" + cx + " " + (cy - r) + "L" + (cx + k) + " " + (cy - k) + "L" + (cx + r) + " " + cy + "L" + (cx + k) + " " + (cy + k) +
      "L" + cx + " " + (cy + r) + "L" + (cx - k) + " " + (cy + k) + "L" + (cx - r) + " " + cy + "L" + (cx - k) + " " + (cy - k) + "Z";
  }
  function hudTierInsignia(rank) {
    var r = ({small:"s",medium:"m",large:"l",xlarge:"x"})[rank] || "u";
    var COL = {s:"#b9c0cb",m:"#6cbcf5",l:"#f2bb4a",u:"#8a8f98"}, GOLD="#ffd36b";
    function q() { return '<text class="hud-tier-glyph" x="5" y="7.2" fill="#8a8f98">?</text>'; }
      var c = COL[r], out = '<circle class="hud-tier-halo" cx="5" cy="5" r="4.6"/><circle class="hud-tier-body" cx="5" cy="5" r="4.6"/>';
      if (r === "s") out += '<circle cx="5" cy="5" r="1.5" fill="' + c + '"/>';
      if (r === "m") out += '<circle cx="3.4" cy="5" r="1.25" fill="' + c + '"/><circle cx="6.6" cy="5" r="1.25" fill="' + c + '"/>';
      if (r === "l") out += '<circle cx="5" cy="3.1" r="1.1" fill="' + c + '"/><circle cx="3.2" cy="6.2" r="1.1" fill="' + c + '"/><circle cx="6.8" cy="6.2" r="1.1" fill="' + c + '"/>';
      if (r === "x") out += '<circle cx="5" cy="5" r="4.2" fill="none" stroke="' + GOLD + '" stroke-width=".7" opacity=".8"/><path d="' + star4(5, 5, 3.6) + '" fill="' + GOLD + '"/>';
      if (r === "u") out += q(5, 7.2);
      return '<svg class="hud-tier-insignia" viewBox="0 0 10 10" aria-hidden="true">' + out + "</svg>";
  }
  // hudBundleBadge shows a node's custom tier bundle badge (HUD JSON tier_bundle
  // + badge) on a canonical span.hb, or the default one when the node has none.
  function hudBundleBadge(el, d) {
    if (window.WsBundleBadge) window.WsBundleBadge.sync(el, d.tierBundle, d.badge, d.tierBundle ? wsT("js.hb.bundle.title", d.tierBundle, d.harness) : "", d.tierBundle ? d.tierBundleTier : "");
  }
  function hudUpdateNode(wrap, node, ownMeta, moved) {
    var slot = wrap.firstElementChild, btn = slot.firstElementChild;
    var ring = btn.querySelector(".hud-ring"), emb = btn.querySelector(".hud-emblem");
    var state = node.state || "idle", harness = node.harness || "", label = node.label || node.id || "";
    var rank = node.tierRank || "unknown";
    if (btn.wsTierRank !== rank) {
      var insignia = btn.querySelector(".hud-tier-insignia");
      if (insignia) insignia.remove();
      btn.insertAdjacentHTML("beforeend", hudTierInsignia(rank));
      btn.wsTierRank = rank;
    }
    var oldState = btn.getAttribute("data-state");
    btn.setAttribute("data-id", node.id || "");
    if (oldState !== state) btn.setAttribute("data-state", state);
    if (node.replyId) btn.setAttribute("data-reply-id", node.replyId); else btn.removeAttribute("data-reply-id");
    if (node.linked) btn.setAttribute("data-linked", "1"); else btn.removeAttribute("data-linked");
    if (node.native) btn.setAttribute("data-native", "1"); else btn.removeAttribute("data-native");
    btn.setAttribute("aria-label", label + " (" + (HUD_HARNESS_NAME[harness] || harness || "?") + ", " + hudStateText(state, node.holdingShell) + ")");
    if (harness) emb.setAttribute("data-h", harness); else emb.removeAttribute("data-h");
    animationRingSvg(ring, !!HUD_ANIMATION_STATE_KEY[state]);
    if (ANIMATION_PERIOD_MS[state]) animationPhaseDelay(ring, ANIMATION_PERIOD_MS[state], node.id || "", HUD_ANIMATION_STATE_KEY[state] || state, moved);
    else if (oldState !== state) { ring.style.setProperty("--ws-phase", ""); ring.wsAnimationStamp = ""; }
    var badge = btn.querySelector(".hud-badge"), badgeClass = state === "permission" ? "perm" : state === "failed" ? "fail" : "";
    if (badgeClass) {
      if (!badge) { badge = doc.createElement("span"); btn.appendChild(badge); }
      badge.className = "hud-badge " + badgeClass;
      badge.textContent = badgeClass === "perm" ? "!" : "\u00d7";
    } else if (badge) badge.remove();
    var overflow = slot.querySelector(".hud-overflow");
    if (node.overflow > 0) {
      if (!overflow) { overflow = doc.createElement("span"); overflow.className = "hud-overflow"; slot.appendChild(overflow); }
      overflow.textContent = "+" + node.overflow;
    } else if (overflow) overflow.remove();
    var close = slot.querySelector(".hud-close");
    if (node.replyId && hudCanControl() && !hudClosed(node.replyId)) {
      if (!close) {
        close = doc.createElement("button"); close.type = "button"; close.className = "hud-close";
        close.textContent = "\u00d7"; slot.appendChild(close);
      }
      close.setAttribute("data-reply-id", node.replyId);
      var closeLabel = wsT(node.closeActive ? "js.subagent.close.active" : "js.subagent.close.ended", label);
      close.setAttribute("aria-label", closeLabel);
      close.setAttribute("title", closeLabel);
    } else if (close) close.remove();
    var own = ownMeta[node.id] || {};
    var entry = hudRegistry[node.id] || { data: {}, el: btn };
    Object.assign(entry.data, {
        id: node.id || "", replyId: node.replyId || "", linked: !!node.linked, label: label,
        tierRank: rank, tierSource: node.tierSource || "", harness: harness, state: state, model: node.model || "", effort: node.effort || "",
        holdingShell: state === "holding" && !!node.holdingShell,
        elapsedMs: Number(node.elapsedMs) || 0, activeSince: Number(node.activeSince) || 0,
        lastTurnStartedAtMs: Number(node.lastTurnStartedAtMs) || 0,
        chain: Array.isArray(node.chain) ? node.chain : [],
        task: node.task || own.task || "", overflow: Number(node.overflow) || 0,
        done: Number(node.done) || own.done || 0, failed: Number(node.failed) || own.failed || 0,
        outputTps: Number(node.outputTps) || own.outputTps || 0,
        branch: node.branch || "", dir: node.dir || "",
        playbook: node.playbook || "", role: node.role || "", authority: node.authority || "",
        native: !!node.native, startedAt: Number(node.startedAt) || 0, endedAt: Number(node.endedAt) || 0, endUnknown: !!node.endUnknown,
        contextTokens: Number(node.contextTokens) || 0, contextWindow: Number(node.contextWindow) || 0,
        contextSoft: Number(node.contextSoft) || 0, contextLevel: node.contextLevel || "", contextText: node.contextText || "",
        compacting: !!node.compacting, compactions: Number(node.compactions) || 0, compactOrigin: node.compactOrigin || "",
        tierBundle: node.tier_bundle || "", tierBundleTier: node.tier_bundle ? (node.tier_bundle_tier || "") : "", badge: node.badge || null,
        usage: node.usage && typeof node.usage === "object" ? node.usage : null
    });
    hudBundleBadge(emb, entry.data);
    entry.el = btn;
    hudRegistry[node.id] = entry;
  }
  // hudXkPut places exec badge groups at parent.children[at...] and returns the
  // index after them; an agent's groups trail its child agents.
  function hudXkPut(parent, groups, at, existing, parentId, seen, owner) {
    (groups || []).forEach(function (g, k) {
      var wrap = XB.renderBadge(doc, existing[g.id] || null, g, owner, wsT);
      if (parent.children[at + k] !== wrap) parent.insertBefore(wrap, parent.children[at + k] || null);
      seen[g.id] = true;
      hudRegistry[g.id] = { data: {}, xk: g, owner: owner, el: wrap.firstElementChild.firstElementChild };
      if (parentId) hudEdges.push([parentId, g.id]);
    });
    return at + (groups ? groups.length : 0);
  }
  function hudReconcile(parent, nodes, existing, ownMeta, parentId, seen, lead, tail, owner) {
    // Lead-owned groups lead .hud-roots; offsetting the agents by their count
    // keeps unchanged agents unmoved, so ring phases survive a badge appearing.
    var off = hudXkPut(parent, lead, 0, existing, "", seen, hudLead);
    nodes.forEach(function (node, i) {
      var wrap = existing[node.id] || hudBuildNode();
      var moved = parent.children[off + i] !== wrap;
      if (moved) parent.insertBefore(wrap, parent.children[off + i] || null);
      hudUpdateNode(wrap, node, ownMeta, moved);
      seen[node.id] = true;
      if (parentId) hudEdges.push([parentId, node.id]);
      var children = Array.isArray(node.children) ? node.children : [];
      var xg = node.replyId ? hudXkOwners.get(node.replyId) : null;
      var kidsEl = wrap.querySelector(":scope > .tree-kids");
      if (children.length || (xg && xg.length)) {
        if (!kidsEl) { kidsEl = doc.createElement("div"); kidsEl.className = "tree-kids"; wrap.appendChild(kidsEl); }
        hudReconcile(kidsEl, children, existing, ownMeta, node.id, seen, null, xg, node.label || node.id || "");
      } else if (kidsEl) kidsEl.remove();
    });
    var end = hudXkPut(parent, tail, off + nodes.length, existing, parentId, seen, owner);
    for (var r = parent.children.length - 1; r >= end; r--) {
      var extra = parent.children[r];
      if (!extra.classList || !extra.classList.contains("hud-folded")) extra.remove();
    }
  }
  function hudFindFolded(rootsEl) {
    for (var i = 0; i < rootsEl.children.length; i++) {
      var child = rootsEl.children[i];
      if (child.classList && child.classList.contains("hud-folded")) return child;
    }
    return null;
  }
  function hudUpdateFolded(rootsEl, count) {
    var btn = hudFindFolded(rootsEl);
    if (count > 0) {
      if (!btn) {
        btn = doc.createElement("button");
        btn.type = "button";
        btn.className = "hud-folded";
        rootsEl.appendChild(btn);
      } else if (rootsEl.lastElementChild !== btn) {
        rootsEl.appendChild(btn);
      }
      var text = "+" + count;
      if (btn.textContent !== text) btn.textContent = text;
      var aria = wsT("js.hud.folded.aria", count);
      if (btn.getAttribute("aria-label") !== aria) btn.setAttribute("aria-label", aria);
      hudFoldedBtn = btn;
      hudFoldedCount = count;
    } else {
      if (btn) btn.remove();
      hudFoldedBtn = null;
      hudFoldedCount = 0;
    }
  }
  function hudDrawConnectors(agcompact) {
    var island = $("agisland");
    if (!agcompact || !island || island.hidden) return;
    // The strip shows in compact mode and above the open panel while agents run.
    var mode = island.getAttribute("data-mode");
    if (mode !== "compact" && !(mode === "full" && island.classList.contains("agp-has-run"))) return;
    var canvas = agcompact.querySelector(".hud-canvas"), svg = agcompact.querySelector(".hud-lines");
    if (!canvas || !svg || !canvas.getBoundingClientRect) return;
    // Node positions follow the nodes' order and edges, and the canvas size
    // (hudRedraw: its observer fired). Reading them forces layout, so an
    // update that changed none of these draws nothing and reads nothing.
    var sig = q(".hud-node", canvas).map(function (n) { return n.getAttribute("data-id"); }).join(",") + "|" + hudEdges.join(";");
    if (!hudRedraw && sig === hudDrawn) return;
    var cRect = canvas.getBoundingClientRect();
    if (!cRect.width || !cRect.height) return;
    hudRedraw = false; hudDrawn = sig;
    svg.setAttribute("viewBox", "0 0 " + cRect.width + " " + cRect.height);
    svg.setAttribute("width", String(cRect.width));
    svg.setAttribute("height", String(cRect.height));
    var byParent = {}, order = [];
    hudEdges.forEach(function (edge) {
      if (!byParent[edge[0]]) { byParent[edge[0]] = []; order.push(edge[0]); }
      byParent[edge[0]].push(edge[1]);
    });
    var parts = [];
    order.forEach(function (pid) {
      var pEnt = hudRegistry[pid];
      if (!pEnt || !pEnt.el.getBoundingClientRect) return;
      var pr = pEnt.el.getBoundingClientRect();
      var px = Math.round(pr.left - cRect.left + pr.width / 2) + 0.5, py = Math.round(pr.bottom - cRect.top);
      var coords = [];
      byParent[pid].forEach(function (cid) {
        var cEnt = hudRegistry[cid];
        if (!cEnt || !cEnt.el.getBoundingClientRect) return;
        var cr = cEnt.el.getBoundingClientRect();
        coords.push({ cx: Math.round(cr.left - cRect.left + cr.width / 2) + 0.5, cy: Math.round(cr.top - cRect.top) });
      });
      if (!coords.length) return;
      var minCy = coords.reduce(function (m, c) { return Math.min(m, c.cy); }, coords[0].cy);
      var midY = Math.round((py + minCy) / 2) + 0.5;
      if (coords.length === 1) {
        var c0 = coords[0];
        parts.push(Math.abs(px - c0.cx) < 1 ? "M" + px + "," + py + "V" + c0.cy : "M" + px + "," + py + "V" + midY + "H" + c0.cx + "V" + c0.cy);
      } else {
        var minX = coords.reduce(function (m, c) { return Math.min(m, c.cx); }, coords[0].cx);
        var maxX = coords.reduce(function (m, c) { return Math.max(m, c.cx); }, coords[0].cx);
        parts.push("M" + px + "," + py + "V" + midY);
        parts.push("M" + minX + "," + midY + "H" + maxX);
        coords.forEach(function (c) { parts.push("M" + c.cx + "," + midY + "V" + c.cy); });
      }
    });
    svg.textContent = "";
    if (parts.length) {
      var p = doc.createElementNS(SVGNS, "path");
      p.setAttribute("d", parts.join(" "));
      svg.appendChild(p);
    }
  }
  function hudRedrawConnectors() {
    hudRedraw = true;
    hudScheduleConnectors();
  }
  function hudCancelHide() {
    if (hudHideTimer) { clearTimeout(hudHideTimer); hudHideTimer = 0; }
  }
  function hudScheduleHideTooltip() {
    hudCancelHide();
    if (typeof setTimeout === "function") {
      hudHideTimer = setTimeout(function () { hudHideTimer = 0; hudHideTooltip(); }, HUD_HIDE_DELAY_MS);
    } else {
      hudHideTooltip();
    }
  }
  function hudScheduleConnectors() {
    if (hudRaf || typeof requestAnimationFrame !== "function") return;
    hudRaf = requestAnimationFrame(function () {
      hudRaf = 0;
      hudDrawConnectors($("agcompact"));
      if (hudHoveredId) hudShowTooltip(hudHoveredId, true);
      else if (hudFoldedHovered) hudShowFoldedTooltip(true);
    });
  }
  function hudPositionTooltip(tt, btn, wide) {
    if (!tt.getBoundingClientRect || !btn.getBoundingClientRect) return;
    var anchor = $("convo") || $("agisland");
    var vw = window.innerWidth || 800, vh = window.innerHeight || 600, pad = 8;
    var ar = anchor && anchor.getBoundingClientRect ? anchor.getBoundingClientRect() : null;
    var br = btn.getBoundingClientRect();
    var box = ar && ar.width > 0 && ar.height > 0 ? {
      left: Math.max(0, ar.left), top: Math.max(0, ar.top), right: Math.min(vw, ar.right), bottom: Math.min(vh, ar.bottom)
    } : { left: 0, top: 0, right: vw, bottom: vh };
    var avail = Math.floor(box.right - box.left - pad * 2);
    if (avail < 220) avail = Math.max(180, Math.min(252, vw - pad * 2));
    tt.style.width = wide ? avail + "px" : "";
    tt.style.maxWidth = avail + "px";
    var tr = tt.getBoundingClientRect();
    var w = wide ? avail : tr.width;
    var left = br.left + br.width / 2 - w / 2;
    left = Math.max(box.left + pad, Math.min(left, box.right - w - pad));
    var top = br.bottom + 8;
    if (top + tr.height > box.bottom - pad) top = Math.max(box.top + pad, br.top - tr.height - 8);
    tt.style.left = Math.round(left) + "px";
    tt.style.top = Math.round(top) + "px";
  }
  function hudHideTooltip() {
    hudCancelHide();
    hudHoveredId = "";
    hudFoldedHovered = false;
    Object.keys(hudRegistry).forEach(function (k) {
      if (hudRegistry[k].el.classList) hudRegistry[k].el.classList.remove("is-hovered");
    });
    if (hudFoldedBtn && hudFoldedBtn.classList) hudFoldedBtn.classList.remove("is-hovered");
    var tt = $("hud-tooltip");
    if (tt) {
      if (typeof window.wsUntrackTimes === "function") window.wsUntrackTimes(tt);
      tt.hidden = true;
    }
  }
  function hudShowFoldedTooltip(refresh) {
    if (!refresh) hudCancelHide();
    var tt = $("hud-tooltip");
    if (!tt || !hudFoldedBtn || hudFoldedCount <= 0) { hudHideTooltip(); return; }
    hudHoveredId = "";
    hudFoldedHovered = true;
    Object.keys(hudRegistry).forEach(function (k) {
      if (hudRegistry[k].el.classList) hudRegistry[k].el.classList.remove("is-hovered");
    });
    if (hudFoldedBtn.classList) hudFoldedBtn.classList.add("is-hovered");
    tt.textContent = "";
    tt.removeAttribute("data-card");
    var head = doc.createElement("div"); head.className = "tt-head";
    var title = doc.createElement("span"); title.className = "tt-title"; title.textContent = wsT("js.hud.folded.title", hudFoldedCount);
    var pill = doc.createElement("span"); pill.className = "tt-pill"; pill.setAttribute("data-state", "idle"); pill.textContent = "+" + hudFoldedCount;
    head.appendChild(title); head.appendChild(pill);
    tt.appendChild(head);
    var hint = doc.createElement("div"); hint.className = "tt-hint";
    hint.textContent = wsT("js.hud.hint.details");
    tt.appendChild(hint);
    tt.hidden = false;
    hudPositionTooltip(tt, hudFoldedBtn, false);
  }
  function hudShowTooltip(id, refresh) {
    if (!refresh) hudCancelHide();
    var tt = $("hud-tooltip"), entry = hudRegistry[id];
    if (!tt || !entry) { hudHideTooltip(); return; }
    hudHoveredId = id;
    hudFoldedHovered = false;
    Object.keys(hudRegistry).forEach(function (k) {
      if (hudRegistry[k].el.classList) hudRegistry[k].el.classList.toggle("is-hovered", hudRegistry[k].el === entry.el);
    });
    if (hudFoldedBtn && hudFoldedBtn.classList) hudFoldedBtn.classList.remove("is-hovered");
    var d = entry.data;
    tt.textContent = "";
    tt.removeAttribute("data-card");
    if (entry.xk) {
      XB.fillTooltip(doc, tt, entry.xk, entry.owner, Date.now(), wsT);
      tt.hidden = false;
      hudPositionTooltip(tt, entry.el, false);
      return;
    }
    // The agent card (frontend/src/hud-card.ts); without the frontend build the
    // classic rows below stay the tooltip.
    var HC = window.WsHudCard;
    if (HC) {
      HC.fill(doc, tt, d, { t: wsT, lead: hudLead, state: hudStateText, life: hudLifecycle,
        fmtTime: typeof fmtTime === "function" ? fmtTime : null, dur: typeof dur === "function" ? dur : null });
      tt.hidden = false;
      hudPositionTooltip(tt, entry.el, false);
      return;
    }
    var head = doc.createElement("div"); head.className = "tt-head";
    var hb = doc.createElement("span"); hb.className = "hb sm";
    if (d.harness) hb.setAttribute("data-h", d.harness);
    hudBundleBadge(hb, d);
    var title = doc.createElement("span"); title.className = "tt-title"; title.textContent = d.label;
    var pill = doc.createElement("span"); pill.className = "tt-pill"; pill.setAttribute("data-state", d.state); pill.textContent = hudStateText(d.state, d.holdingShell);
    head.appendChild(hb); head.appendChild(title);
    if (d.native) { var nb = doc.createElement("span"); nb.className = "tt-native"; nb.textContent = wsT("js.hud.native"); head.appendChild(nb); }
    head.appendChild(pill);
    tt.appendChild(head);
    if (d.native) tt.appendChild(hudLifecycle(d));
    var meta = doc.createElement("div"); meta.className = "tt-meta";
    if (d.model) { var mc = doc.createElement("code"); mc.textContent = d.model; meta.appendChild(mc); }
    if (d.effort) { var ef = doc.createElement("span"); ef.textContent = d.effort; meta.appendChild(ef); }
    var tier = doc.createElement("span");
    tier.textContent = (d.tierRank === "unknown" ? "?" : d.tierRank) + (d.tierSource ? " · " + d.tierSource : "");
    meta.appendChild(tier);
    var elSpan = doc.createElement("span");
    if (meta.childNodes.length) elSpan.appendChild(doc.createTextNode("\u00b7 "));
    if (d.activeSince > 0) {
      var tm = doc.createElement("time"); tm.setAttribute("data-ms", String(d.activeSince)); tm.setAttribute("data-f", "since");
      if (typeof fmtTime === "function") fmtTime(tm, Date.now());
      elSpan.appendChild(tm);
    } else {
      elSpan.appendChild(doc.createTextNode(typeof dur === "function" ? dur(d.elapsedMs) : String(d.elapsedMs) + "ms"));
    }
    if (d.overflow > 0) elSpan.appendChild(doc.createTextNode(" \u00b7 " + wsT("js.hud.deeper", d.overflow)));
    meta.appendChild(elSpan);
    if (d.branch) { var br = doc.createElement("span"); br.className = "tt-chip tt-br"; br.textContent = d.branch; meta.appendChild(br); }
    if (d.done > 0 || d.failed > 0 || d.outputTps > 0) {
      var stats = doc.createElement("span"); stats.className = "tt-stats";
      if (d.done > 0) { var ok = doc.createElement("span"); ok.className = "tt-ok"; ok.textContent = "\u2713 " + d.done; stats.appendChild(ok); }
      if (d.failed > 0) { var fl = doc.createElement("span"); fl.className = "tt-fail"; fl.textContent = "\u2717 " + d.failed; stats.appendChild(fl); }
      if (d.outputTps > 0) { var tp = doc.createElement("span"); tp.className = "tt-tps"; tp.textContent = Math.round(d.outputTps) + " t/s"; stats.appendChild(tp); }
      meta.appendChild(stats);
    }
    tt.appendChild(meta);
    var ctx = hudContextRow(d), cmp = hudCompactionRow(d);
    if (ctx) {
      if (cmp) { cmp.classList.add("tt-cmp-inline"); ctx.appendChild(cmp); }
      tt.appendChild(ctx);
    } else if (cmp) {
      tt.appendChild(cmp);
    }
    var chain = doc.createElement("div"); chain.className = "tt-chain";
    chain.textContent = [hudLead].concat(d.chain, [d.label]).filter(Boolean).join(" \u203a ");
    tt.appendChild(chain);
    if (d.task) { var task = doc.createElement("div"); task.className = "tt-task"; task.textContent = d.task; tt.appendChild(task); }
    var hint = doc.createElement("div"); hint.className = "tt-hint";
    var hintText = d.linked && d.replyId ? wsT("js.hud.hint.link", d.replyId) : wsT("js.hud.hint.details");
    if (d.dir) {
      var hm = doc.createElement("span"); hm.className = "tt-hint-main"; hm.textContent = hintText;
      var hr = doc.createElement("span"); hr.className = "tt-hint-meta"; hr.textContent = d.dir;
      hint.appendChild(hm); hint.appendChild(hr);
    } else {
      hint.textContent = hintText;
    }
    tt.appendChild(hint);
    tt.hidden = false;
    hudPositionTooltip(tt, entry.el, true);
  }
  // hudContextRow is the card's context occupancy row: percent, bar, ws soft
  // tick and "used / window" text when the window is known; the bare token
  // figure when it is not; nothing when the tokens are not known either. The
  // colour class (contextLevel) is the status band's, computed server-side.
  function hudContextRow(d) {
    if (!(d.contextTokens > 0)) return null;
    var row = doc.createElement("div"); row.className = "tt-ctx";
    if (!(d.contextWindow > 0)) {
      row.classList.add("d-unknown");
      var only = doc.createElement("span"); only.className = "tok"; only.textContent = wsT("js.hud.context", d.contextText);
      row.appendChild(only);
      return row;
    }
    if (d.contextLevel) row.classList.add(d.contextLevel);
    var raw = d.contextTokens / d.contextWindow * 100;
    var pct = doc.createElement("span"); pct.className = "pct"; pct.textContent = Math.round(raw) + "%";
    var bar = doc.createElement("span"); bar.className = "bar";
    bar.setAttribute("role", "progressbar"); bar.setAttribute("aria-valuemin", "0"); bar.setAttribute("aria-valuemax", "100");
    bar.setAttribute("aria-valuenow", String(Math.min(100, Math.max(0, Math.round(raw)))));
    var fill = doc.createElement("span"); fill.className = "fill"; fill.style.width = Math.min(100, Math.max(0, raw)).toFixed(1) + "%";
    bar.appendChild(fill);
    if (d.contextSoft > 0 && d.contextSoft < d.contextWindow) {
      var soft = doc.createElement("span"); soft.className = "m-soft"; soft.style.left = (d.contextSoft / d.contextWindow * 100).toFixed(1) + "%";
      bar.appendChild(soft);
    }
    var tok = doc.createElement("span"); tok.className = "tok"; tok.textContent = d.contextText;
    row.appendChild(pct); row.appendChild(bar); row.appendChild(tok);
    return row;
  }
  // hudCompactionRow is the card's compaction line under the context row: an
  // accent chip while a compaction is queued or running, then the count and the
  // latest compaction's origin when known. No line without either.
  function hudCompactionRow(d) {
    if (!d.compacting && !(d.compactions > 0)) return null;
    var row = doc.createElement("div"); row.className = "tt-cmp";
    if (d.compacting) {
      var now = doc.createElement("span"); now.className = "d-now"; now.textContent = wsT("js.hud.compacting");
      row.appendChild(now);
    }
    if (d.compactions > 0) {
      var cnt = doc.createElement("span"); cnt.className = "cnt";
      var text = wsT("js.hud.compactions", d.compactions);
      var origin = d.compactOrigin === "auto" ? wsT("js.hud.compactorigin.auto") : d.compactOrigin === "manual" ? wsT("js.hud.compactorigin.manual") : d.compactOrigin === "native" ? wsT("js.hud.compactorigin.native") : "";
      if (origin) text += " \u00b7 " + origin;
      cnt.textContent = text;
      row.appendChild(cnt);
    }
    return row;
  }
  // hudLifecycle is a native row's start and end; a row whose observation
  // ended with the outcome unknown (endUnknown) reads as such, never as a
  // completion.
  function hudLifecycle(d) {
    var life = doc.createElement("div"); life.className = "tt-life";
    function stamp(key, ms) {
      var span = doc.createElement("span");
      span.appendChild(doc.createTextNode(wsT(key) + " "));
      var tm = doc.createElement("time"); tm.setAttribute("data-ms", String(ms)); tm.setAttribute("data-f", "clock");
      if (typeof fmtTime === "function") fmtTime(tm, Date.now()); else tm.textContent = new Date(ms).toLocaleTimeString();
      span.appendChild(tm);
      return span;
    }
    if (d.startedAt > 0) life.appendChild(stamp("js.hud.started", d.startedAt));
    var terminal = d.state === "idle" || d.state === "failed";
    if (terminal && !d.endUnknown && d.endedAt > 0) {
      if (life.childNodes.length) life.appendChild(doc.createTextNode(" \u00b7 "));
      life.appendChild(stamp("js.hud.ended", d.endedAt));
    } else if (terminal && d.endUnknown) {
      var unk = doc.createElement("span"); unk.className = "tt-unknown"; unk.textContent = wsT("js.hud.unknownend");
      if (life.childNodes.length) life.appendChild(doc.createTextNode(" \u00b7 "));
      life.appendChild(unk);
    }
    return life;
  }
  // hudObservationEnded shows, in a view (the compact HUD or the idle
  // island), how many native rows ended with their outcome unknown; they are
  // not in the completed count.
  function hudObservationEnded(view, holder, n) {
    if (!view) return;
    var host = holder || view, chip = null;
    for (var i = 0; i < host.children.length; i++) {
      if (host.children[i].classList && host.children[i].classList.contains("hud-obs")) chip = host.children[i];
    }
    if (n > 0) {
      if (!chip) { chip = doc.createElement("span"); chip.className = "hud-obs"; host.appendChild(chip); }
      chip.textContent = wsT("js.hud.obsended", n);
      chip.setAttribute("title", wsT("js.hud.obsended.title"));
    } else if (chip) chip.remove();
  }
  function hudFocusNode(id, agpop, agOpenFn) {
    var target = null;
    q("details[data-key]", agpop).forEach(function (d) {
      if (!target && d.getAttribute("data-key") === "agent-" + id) target = d;
    });
    if (target) {
      var cur = target;
      while (cur && cur !== agpop) {
        if (cur.tagName === "DETAILS") cur.open = true;
        cur = cur.parentNode;
      }
    }
    agOpenFn(true);
    if (target) {
      var sum = target.querySelector("summary");
      if (sum && sum.scrollIntoView) sum.scrollIntoView({ block: "nearest" });
      if (sum && sum.focus) sum.focus();
    }
  }
  function hudBindEvents(agcompact, agpop, agOpenFn) {
    if (hudBound || !agcompact) return;
    hudBound = true;
    var rootsEl = agcompact.querySelector(".hud-roots");
    var canvas = agcompact.querySelector(".hud-canvas"), island = $("agisland");
    agcompact.addEventListener("click", function (e) {
      if (e.target && e.target.closest && (e.target.closest(".hud-node") || e.target.closest(".hud-close") || e.target.closest(".hud-folded"))) return;
      agOpenFn(!hudPanelOpen(agpop));
    });
    agcompact.addEventListener("keydown", function (e) {
      if (e.target === agcompact && (e.key === "Enter" || e.key === " ")) { e.preventDefault(); agOpenFn(!hudPanelOpen(agpop)); }
    });
    if (rootsEl) {
      rootsEl.addEventListener("mouseover", function (e) {
        var folded = e.target && e.target.closest && e.target.closest(".hud-folded");
        if (folded) { hudShowFoldedTooltip(); return; }
        var btn = e.target && e.target.closest && e.target.closest(".hud-node");
        if (btn) hudShowTooltip(btn.getAttribute("data-id"));
      });
      rootsEl.addEventListener("mouseout", function (e) {
        var folded = e.target && e.target.closest && e.target.closest(".hud-folded");
        if (folded && (!e.relatedTarget || !folded.contains(e.relatedTarget))) { hudHideTooltip(); return; }
        var btn = e.target && e.target.closest && e.target.closest(".hud-node");
        if (btn && (!e.relatedTarget || !btn.contains(e.relatedTarget))) {
          var tt = $("hud-tooltip");
          if (tt && !tt.hidden && tt.getAttribute("data-card") === "agent") {
            if (e.relatedTarget && tt.contains(e.relatedTarget)) { hudCancelHide(); return; }
            hudScheduleHideTooltip();
            return;
          }
          hudHideTooltip();
        }
      });
      rootsEl.addEventListener("focusin", function (e) {
        var folded = e.target && e.target.closest && e.target.closest(".hud-folded");
        if (folded) { hudShowFoldedTooltip(); return; }
        var btn = e.target && e.target.closest && e.target.closest(".hud-node");
        if (btn) hudShowTooltip(btn.getAttribute("data-id"));
      });
      rootsEl.addEventListener("focusout", function (e) {
        var tt = $("hud-tooltip");
        if (!e.relatedTarget || (!rootsEl.contains(e.relatedTarget) && !(tt && tt.contains(e.relatedTarget)))) hudHideTooltip();
      });
      rootsEl.addEventListener("click", function (e) {
        var folded = e.target && e.target.closest && e.target.closest(".hud-folded");
        if (folded) {
          if (e.preventDefault) e.preventDefault();
          if (e.stopPropagation) e.stopPropagation();
          hudHideTooltip();
          agOpenFn(true);
          return;
        }
        var close = e.target && e.target.closest && e.target.closest(".hud-close");
        if (close) {
          e.preventDefault(); e.stopPropagation();
          var owner = close.parentNode && close.parentNode.querySelector(".hud-node");
          var target = owner && hudRegistry[owner.getAttribute("data-id")];
          if (hudCanControl() && target && target.data.replyId && typeof subagentClose === "function") {
            hudHideTooltip();
            subagentClose(target.data.replyId, target.data.label, target.data.state, close);
          }
          return;
        }
        var btn = e.target && e.target.closest && e.target.closest(".hud-node");
        if (!btn) return;
        var id = btn.getAttribute("data-id"), entry = hudRegistry[id];
        if (entry && entry.xk) {
          hudHideTooltip();
          if (typeof window.wsBgExecJump === "function") window.wsBgExecJump(entry.xk.ids[0], btn, entry.xk.ids);
          return;
        }
        if (entry && entry.data.linked && entry.data.replyId) {
          hudHideTooltip();
          var href = "/s/" + encodeURIComponent(entry.data.replyId);
          if (typeof go === "function") go(href);
          else if (window.location) window.location.href = href;
          return;
        }
        hudFocusNode(id, agpop, agOpenFn);
      });
    }
    var ttEl = $("hud-tooltip");
    if (ttEl && ttEl.addEventListener) {
      ttEl.addEventListener("mouseenter", function () {
        if (ttEl.getAttribute("data-card") === "agent" && !ttEl.hidden) hudCancelHide();
      });
      ttEl.addEventListener("mouseleave", function (e) {
        if (ttEl.getAttribute("data-card") !== "agent") return;
        var active = hudHoveredId && hudRegistry[hudHoveredId] ? hudRegistry[hudHoveredId].el : null;
        if (active && e.relatedTarget && active.contains(e.relatedTarget)) { hudCancelHide(); return; }
        hudScheduleHideTooltip();
      });
    }
    if (agpop) agpop.addEventListener("click", function (e) {
      var close = e.target && e.target.closest && e.target.closest(".aclose");
      if (!close) return;
      e.preventDefault(); e.stopPropagation();
      var rid = close.getAttribute("data-reply-id");
      if (rid && hudCanControl()) subagentClose(rid, close.getAttribute("data-label"), close.getAttribute("data-state"), close);
    });
    doc.addEventListener("ws:subagent-reopened", function () { agProject(); });
    doc.addEventListener("ws:subagent-closed", function (e) {
      var rid = e.detail && e.detail.replyId;
      q(".hud-close", rootsEl).forEach(function (el) {
        var owner = el.parentNode && el.parentNode.querySelector(".hud-node");
        if (owner && owner.getAttribute("data-reply-id") === rid) el.remove();
      });
      q(".aclose", agpop).forEach(function (el) { if (el.getAttribute("data-reply-id") === rid) el.remove(); });
    });
    if (window.ResizeObserver && canvas) { hudRO = new ResizeObserver(hudRedrawConnectors); hudRO.observe(canvas); }
    if (island) island.addEventListener("transitionend", function (e) {
      if (e.target === island && (e.propertyName === "width" || e.propertyName === "height")) hudRedrawConnectors();
    });
  }
  function hudProject(tree, agcompact, agidle, agpop, agOpenFn) {
    var hud = hudReadData(tree), ownMeta = hudCollectOwnMeta(tree);
    q(".aclose", agpop).forEach(function (el) {
      var hide = !hudCanControl() || hudClosed(el.getAttribute("data-reply-id"));
      if (el.hidden !== hide) el.hidden = hide;
    });
    hudLead = hud.lead || wsT("js.hud.lead");
    hudEdges = [];
    var rootsEl = agcompact.querySelector(".hud-roots");
    if (rootsEl) {
      var existing = Object.create(null);
      q(".tree-node > .node-slot > .hud-node", rootsEl).forEach(function (btn) {
        existing[btn.getAttribute("data-id")] = btn.parentElement.parentElement;
      });
      var seen = Object.create(null);
      hudXkRoots = hud.roots.length;
      hudXkOwners = hudXk && hudXkRoots ? XB.byOwner(hudXk.groups()) : new Map();
      // Lead-owned groups key on the session reply-id the page script holds as
      // its rid global (data-rid); read it defensively so the fragment also
      // evaluates where that global is absent instead of throwing.
      hudReconcile(rootsEl, hud.roots, existing, ownMeta, "", seen, typeof rid !== "undefined" ? hudXkOwners.get(rid) : null, null, "");
      Object.keys(hudRegistry).forEach(function (id) { if (!seen[id]) delete hudRegistry[id]; });
      hudUpdateFolded(rootsEl, hud.roots.length > 0 ? hud.folded : 0);
    }
    hudObservationEnded(agcompact, agcompact.querySelector(".hud-canvas"), hud.observationEnded);
    hudObservationEnded(agidle, null, hud.observationEnded);
    hudBindEvents(agcompact, agpop, agOpenFn);
    if (hudHoveredId) {
      if (hudRegistry[hudHoveredId] && agpop && agpop.hidden) hudShowTooltip(hudHoveredId, true);
      else hudHideTooltip();
    } else if (hudFoldedHovered) {
      if (hudFoldedBtn && hudFoldedCount > 0 && agpop && agpop.hidden) hudShowFoldedTooltip(true);
      else hudHideTooltip();
    }
    hudScheduleConnectors();
    if (hudXkRoots && typeof bgXkPull === "function") bgXkPull();
    return { visibleCount: hud.roots.length, folded: hud.folded, completed: hud.completed, observationEnded: hud.observationEnded, peers: hud.peers };
  }
  function hudReset() {
    if (hudRaf && typeof cancelAnimationFrame === "function") cancelAnimationFrame(hudRaf);
    hudRaf = 0;
    hudHideTooltip();
    var compact = $("agcompact"), idle = $("agidle");
    if (compact && compact.querySelector) {
      var rootsEl = compact.querySelector(".hud-roots");
      if (rootsEl) rootsEl.textContent = "";
      var lines = compact.querySelector(".hud-lines");
      if (lines) lines.textContent = "";
      hudObservationEnded(compact, compact.querySelector(".hud-canvas"), 0);
    }
    hudObservationEnded(idle, null, 0);
    hudRegistry = {}; hudEdges = []; hudHoveredId = ""; hudFoldedHovered = false;
    hudFoldedBtn = null; hudFoldedCount = 0; hudLead = ""; hudDrawn = ""; hudRedraw = true;
    if (hudXk) hudXk.reset();
    // The bg monitor feeds the badges only on a changed list: the next one,
    // changed or not, feeds them again (dashboard-bg-exec-monitor.js).
    if (typeof bgXkFed !== "undefined") bgXkFed = false;
    hudXkRoots = 0; hudXkOwners = new Map();
  }
  window.wsHud = { project: hudProject, drawConnectors: hudScheduleConnectors, hideTooltip: hudHideTooltip, reset: hudReset };
