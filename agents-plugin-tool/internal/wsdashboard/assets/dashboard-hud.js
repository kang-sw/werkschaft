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
