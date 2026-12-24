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
