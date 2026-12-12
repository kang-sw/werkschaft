  var auditSlot = null, auditUI = null, auditLoad = null, auditEpoch = 0, auditSnapshot = null;
  var holdAllBtn = null, holdAllSubPill = null;
  function ensureHoldAllSub() {
    var pill = window.wbPill;
    if (!holdAllBtn || !pill || !pill.onBulkHoldState || holdAllSubPill === pill) return;
    holdAllSubPill = pill;
    pill.onBulkHoldState(syncHoldAll);
  }
  function syncHoldAll() {
    if (!holdAllBtn || !opt || !opt.toolbar || !opt.toolbar.holdAll) return;
    ensureHoldAllSub();
    var pill = window.wbPill;
    var list = pill && pill.visibleOpenAsks ? pill.visibleOpenAsks() : [];
    var n = Array.isArray(list) ? list.length : 0;
    var empty = n === 0;
    if (holdAllBtn.disabled !== empty) holdAllBtn.disabled = empty;
    var tip = empty ? wsT("js.board.toolbar.hold_all.empty") : wsTn("js.board.toolbar.hold_all.title", n);
    if (holdAllBtn.title !== tip) holdAllBtn.title = tip;
    if (holdAllBtn.getAttribute("aria-label") !== tip) holdAllBtn.setAttribute("aria-label", tip);
  }
  // Capture connection hydration while the lazy module is loading.
  doc.addEventListener("ws-board-audit", function (e) {
    var state = e.detail;
    if (!state || state.rid !== doc.documentElement.getAttribute("data-rid")) return;
    auditSnapshot = state;
    if (auditUI) auditUI.update(state);
  });
  function auditStop(preserveSnapshot) {
    auditEpoch++;
    if (auditUI) auditUI.dispose();
    auditUI = null;
    if (!preserveSnapshot) auditSnapshot = null;
    if (auditSlot) auditSlot.hidden = true;
  }
  function auditStart() {
    auditStop(true);
    var root = doc.documentElement, rid = root.getAttribute("data-rid"), url = root.getAttribute("data-board-audit-module");
    if (auditSnapshot && auditSnapshot.rid !== rid) auditSnapshot = null;
    if (!auditSlot || !rid || !url || root.getAttribute("data-mode") !== "live" || !root.hasAttribute("data-sysopen")) return;
    var epoch = auditEpoch;
    if (!auditLoad) auditLoad = import(url).catch(function () { auditLoad = null; return null; });
    auditLoad.then(function (module) {
      if (!module || epoch !== auditEpoch || !opt) return;
      auditUI = module.mount({ slot: auditSlot, rid: rid, t: wsT, changed: function () { fitToolbar(true); } });
      if (auditSnapshot) auditUI.update(auditSnapshot);
    });
  }
  function buildToolbar() {
    toolbar = mk("div", "board-toolbar");
    toolbar.setAttribute("role", "toolbar");
    toolbar.setAttribute("aria-label", wsT("js.board.toolbar.label"));
    var row = mk("div", "board-tools"), actions = opt.toolbar || {};
    function action(parent, cls, icon, label, run) {
      var b = mk("button", "board-action " + cls);
      b.type = "button";
      b.innerHTML = licon(icon);
      b.appendChild(mk("span", "board-label", label));
      b.title = label;
      b.setAttribute("aria-label", label);
      b.addEventListener("click", function (e) { if (opt && run) run(e, b); });
      parent.appendChild(b);
      return b;
    }
    var overview = action(row, "board-overview", "chevrons-down-up", wsT("js.board.toolbar.overview"), actions.overview);
    overview.setAttribute("aria-pressed", "false");
    overview.title = wsT("js.board.toolbar.overview.title");
    var stack = mk("div", "board-stack");
    var acts = mk("div", "board-acts");
    var term = mk("span", "board-term-slot");
    term.id = "board-term-slot";
    acts.appendChild(term);
    var web = mk("span", "board-web-slot");
    web.id = "board-web-slot";
    acts.appendChild(web);
    if (actions.download) {
      var download = action(acts, "board-download", "download", wsT("js.board.toolbar.download"), actions.download);
      download.title = wsT("js.board.toolbar.download.title");
      download.setAttribute("aria-haspopup", "menu");
      download.setAttribute("aria-expanded", "false");
    }
    if (actions.files) {
      var files = action(acts, "board-files", "folder-open", wsT("js.board.toolbar.files"), function () {
        var owner = actions.files;
        if (!owner.el) return;
        maximize(maxed && maxed.files ? null : { files: true, el: owner.el, owner: owner, back: files });
      });
      if (actions.files.el) files.setAttribute("aria-controls", actions.files.el.id);
      files.setAttribute("aria-expanded", "false");
      files.title = wsT("js.board.toolbar.files.title");
    }
    if (actions.stageFill) {
      var fill = mk("button", "board-action board-stage-fill");
      fill.type = "button";
      fill.innerHTML = '<svg class="li" viewBox="0 0 24 24" aria-hidden="true"><path d="M2 5v14M22 5v14M6 12h12M9 9l-3 3 3 3M15 9l3 3-3 3"/></svg>';
      fill.appendChild(mk("span", "board-label", wsT("js.board.toolbar.stage_fill")));
      fill.title = wsT("js.board.toolbar.stage_fill.title");
      fill.setAttribute("aria-label", wsT("js.board.toolbar.stage_fill"));
      fill.setAttribute("aria-pressed", String(doc.documentElement.hasAttribute("data-stage-fill")));
      fill.addEventListener("click", function (e) { actions.stageFill(e); });
      acts.appendChild(fill);
    }
    var actsDiv = mk("span", "board-acts-vdiv");
    actsDiv.setAttribute("aria-hidden", "true");
    acts.appendChild(actsDiv);
    auditSlot = mk("span", "board-audit-slot");
    auditSlot.id = "board-audit-slot";
    auditSlot.hidden = true;
    acts.appendChild(auditSlot);
    if (actions.holdAll) {
      holdAllBtn = mk("button", "board-action board-hold-all");
      holdAllBtn.type = "button";
      holdAllBtn.innerHTML = '<svg class="li" aria-hidden="true"><use href="#i-pause"/></svg>';
      holdAllBtn.appendChild(mk("span", "board-label", wsT("js.board.toolbar.hold_all")));
      holdAllBtn.addEventListener("click", function (e) {
        if (opt && !holdAllBtn.disabled) actions.holdAll(e, holdAllBtn);
      });
      acts.appendChild(holdAllBtn);
      syncHoldAll();
    }
    stack.appendChild(acts);
    stack.appendChild(buildStateFilter());
    row.appendChild(stack);
    var face = mk("div", "board-toolbar-face");
    face.appendChild(row);
    toolbar.appendChild(face);
    toolbarFit.width = 0;
    toolbarFit.actsWidth = 0;
    toolbarFit.contentSig = "";
    toolbarFit.probing = false;
    window.addEventListener("resize", function () { fitToolbar(false); });
    if (window.ResizeObserver) {
      var fitFrame = 0, fitWidth = null;
      new window.ResizeObserver(function (entries) {
        var width = entries[0].contentRect.width;
        if (fitWidth !== null && Math.abs(width - fitWidth) < 0.25) return;
        fitWidth = width;
        if (typeof requestAnimationFrame !== "function") { fitToolbar(false); return; }
        if (fitFrame) return;
        fitFrame = requestAnimationFrame(function () { fitFrame = 0; fitToolbar(false); });
      }).observe(toolbar);
    }
    if (window.MutationObserver) {
      var clockCh = 4;
      new window.MutationObserver(function (records) {
        if (records.some(function (r) {
          var c = r.target.closest(".board-audit-clock"), was = clockCh;
          return c ? (clockCh = Math.max(4, c.textContent.length)) !== was : !stateUI || !stateUI.root.contains(r.target);
        })) fitToolbar(true);
      }).observe(row, { childList: true, subtree: true, attributes: true, attributeFilter: ["hidden"] });
    }
    if (doc.fonts && doc.fonts.ready) doc.fonts.ready.then(function () { fitToolbar(true); });
  }
  // height: no scroll writer, replacement controls, or transient measuring DOM.
  var floatQueue = null;
  function floatToolbar() {
    if (!window.ResizeObserver) return;
    var face = toolbar.firstChild, row = face.firstChild, scrollBox = null, cachedScroller = null, frame = 0;
    function style(n, key, value) {
      if (n.style.getPropertyValue(key) !== value) n.style.setProperty(key, value);
    }
    function readMetrics() {
      if (!opt) return null;
      var faceRect = face.getBoundingClientRect();
      if (!faceRect.width) return null;
      var s = cachedScroller || (cachedScroller = scroller(board) || doc.scrollingElement), main = s === doc.scrollingElement;
      // Document boards share the viewport with the fixed drawer handles.
      // Keep the face below them, rather than raising the
      // toolbar over unrelated controls or changing horizontal action boxes.
      var inset = 0;
      if (main) Array.prototype.forEach.call(doc.querySelectorAll(".tk-handle, .gh, .dr-handle"), function (n) {
        if (!n.getClientRects().length) return;
        var r = n.getBoundingClientRect();
        if (r.top <= 0 && r.bottom > 0) inset = Math.max(inset, r.bottom + 4);
      });
      var top = main ? inset : s.getBoundingClientRect().top + s.clientTop;
      var snapDeck = !main && !!(s && s.wbScrollOwner) && !overviewOn;
      var floating = snapDeck ? false : board.getBoundingClientRect().top < top;
      var rows = {};
      Array.prototype.forEach.call(row.children, function (n) {
        var r = n.getBoundingClientRect();
        if (!r.height) return;
        var key = Math.round((r.top + r.bottom) * 2) / 4;
        rows[key] = 44;
      });
      var keys = Object.keys(rows), wrapped = keys.length > 1, reserved = 6 + Math.max(0, keys.length - 1) * 6;
      keys.forEach(function (key) { reserved += rows[key]; });
      var fit = toolbar.getAttribute ? toolbar.getAttribute("data-toolbar-fit") : null;
      return {
        s: s, inset: inset, floating: floating, wrapped: wrapped, reserved: reserved,
        height: faceRect.height, bottom: faceRect.bottom,
        narrow: fit === "dropdown" || fit === "tight"
      };
    }
    function applyMetrics(m) {
      if (!m || !opt) return;
      // All geometry above, all writes below; ResizeObserver settles a face
      // whose dimensions change when floating or wrapping changes.
      style(toolbar, "--toolbar-top", m.inset + "px");
      if (toolbar.hasAttribute("data-floating") !== m.floating) toolbar.toggleAttribute("data-floating", m.floating);
      if (toolbar.hasAttribute("data-wrapped-actions") !== m.wrapped) toolbar.toggleAttribute("data-wrapped-actions", m.wrapped);
      style(toolbar, "--toolbar-reserved", (m.floating && !m.narrow ? m.reserved : m.height) + "px");
      // The rail already exposes a host inset; include the lower hit extension.
      style(doc.getElementById("bcol") || board, "--wb-rail-inset", (m.inset + m.height + 6) + "px");
      if (scrollBox && scrollBox !== m.s) scrollBox.style.removeProperty("scroll-padding-top");
      scrollBox = m.s;
      style(m.s, "scroll-padding-top", (m.inset + m.height + 6) + "px");
      if (maxed && maxed.files) style(maxed.el, "--files-top", Math.max(52, m.bottom + 8) + "px");
    }
    function update() {
      frame = 0;
      applyMetrics(readMetrics());
    }
    function queue() {
      if (frame) return;
      if (window.wsReadPhase && window.wsWritePhase) {
        frame = 1;
        window.wsReadPhase(function () {
          frame = 0;
          var m = readMetrics();
          if (m) window.wsWritePhase(function () { applyMetrics(m); });
        });
        return;
      }
      frame = requestAnimationFrame(update);
    }
    function resized() { cachedScroller = null; queue(); }
    function onScroll(e) {
      var t = e && e.target;
      if (t && !overviewOn) {
        var s = cachedScroller || (cachedScroller = scroller(board) || doc.scrollingElement);
        if (t === s && s !== doc.scrollingElement && s.wbScrollOwner) return;
        if (t.id === "bcol" && t.wbScrollOwner) return;
      }
      queue();
    }
    floatQueue = queue;
    doc.addEventListener("scroll", onScroll, { capture: true, passive: true });
    window.addEventListener("resize", resized);
    var observer = new window.ResizeObserver(resized);
    observer.observe(face); observer.observe(board);
    queue();
  }
  function filterMark(value) {
    var n = mk("span", value === "asks" ? "board-state-glyph" : value === "cards" || value === "tickets" ? "board-state-icon" : "board-state-dot");
    if (value === "asks") n.textContent = "?";
    if (value === "cards") n.innerHTML = '<svg class="li" aria-hidden="true"><use href="#i-app-window"/></svg>';
    if (value === "tickets") n.innerHTML = '<svg class="li" aria-hidden="true"><use href="#i-ticket"/></svg>';
    return n;
  }
  function buildStateFilter() {
    var root = mk("div", "board-state-filter"), inline = mk("div", "board-state-inline");
    var meta = mk("div", "board-state-meta"), pipeline = mk("div", "board-state-pipeline");
    var trigger = mk("button", "board-action board-state-trigger"), pop = mk("div", "tpop board-state-pop");
    var labels = [wsT("js.board.filter.all"), wsT("js.board.filter.asks"), wsT("js.board.filter.researching"), wsT("js.board.filter.discuss"), wsT("js.board.filter.wait"), wsT("js.board.filter.implement"), wsT("js.board.filter.confirm"), wsT("js.board.filter.closed"), wsT("js.board.filter.cards"), wsT("js.board.filter.tickets")];
    var asksShort = wsT("js.board.filter.asks.short");
    var label = wsT("js.board.filter.label");
    stateFilter = opt.load(opt.key + ".state-filter");
    if (filterValues.indexOf(stateFilter) < 0) stateFilter = "all";
    stateUI = { root: root, inline: inline, meta: meta, pipeline: pipeline, trigger: trigger, pop: pop, labels: labels, radios: [], totals: {} };
    trigger.type = "button";
    trigger.hidden = true;
    trigger.setAttribute("aria-label", label);
    trigger.setAttribute("aria-haspopup", "dialog");
    trigger.setAttribute("aria-expanded", "false");
    pop.hidden = true;
    pop.setAttribute("role", "dialog");
    pop.setAttribute("aria-label", label);
    pop.appendChild(mk("div", "lb", label));
    var options = mk("div", "board-state-options");
    inline.setAttribute("role", "radiogroup");
    inline.setAttribute("aria-label", label);
    options.setAttribute("role", "radiogroup");
    options.setAttribute("aria-label", label);
    function makeRadio(group, container, value, isPop, extraCls) {
      var idx = filterValues.indexOf(value);
      var b = mk("button", (isPop ? "board-state-option" : "board-state-radio") + (extraCls ? " " + extraCls : ""));
      b.type = "button";
      b.setAttribute("role", "radio");
      b.setAttribute("data-filter", value);
      if (isPop) b.appendChild(mk("span", "board-state-ring"));
      b.appendChild(filterMark(value));
      var text = !isPop && value === "asks" ? asksShort : labels[idx];
      b.appendChild(mk("span", "board-state-label", text));
      b.appendChild(mk("span", "board-state-count"));
      b.addEventListener("click", function () { selectFilter(value, b, isPop); });
      b.addEventListener("keydown", function (e) {
        var radios = group.querySelectorAll('[role="radio"]');
        var index = Array.prototype.indexOf.call(radios, b), next;
        if (e.key === "ArrowRight" || e.key === "ArrowDown") next = (index + 1) % radios.length;
        else if (e.key === "ArrowLeft" || e.key === "ArrowUp") next = (index + radios.length - 1) % radios.length;
        else if (e.key === "Home") next = 0;
        else if (e.key === "End") next = radios.length - 1;
        if (next === undefined) return;
        e.preventDefault(); e.stopPropagation();
        selectFilter(radios[next].getAttribute("data-filter"), radios[next], false);
      });
      container.appendChild(b);
      stateUI.radios.push(b);
    }
    metaFilterValues.forEach(function (value) {
      makeRadio(inline, meta, value, false, "board-state-chip");
      if (value === "all") {
        var vdiv = mk("span", "board-state-vdiv");
        vdiv.setAttribute("aria-hidden", "true");
        meta.appendChild(vdiv);
      }
    });
    pipelineFilterValues.forEach(function (value) {
      makeRadio(inline, pipeline, value, false, "board-state-seg");
    });
    inline.appendChild(meta);
    inline.appendChild(pipeline);
    filterValues.forEach(function (value) {
      makeRadio(options, options, value, true, "");
    });
    pop.appendChild(options);
    root.appendChild(inline); root.appendChild(trigger); root.appendChild(pop);
    function close(back) {
      pop.hidden = true;
      trigger.setAttribute("aria-expanded", "false");
      if (back) trigger.focus({ preventScroll: true });
    }
    stateUI.close = close;
    trigger.addEventListener("click", function () {
      if (!pop.hidden) { close(false); return; }
      pop.hidden = false; trigger.setAttribute("aria-expanded", "true");
      placeStatePop();
      options.querySelector('[data-filter="' + stateFilter + '"]').focus({ preventScroll: true });
    });
    pop.addEventListener("keydown", function (e) {
      if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); close(true); }
    });
    root.addEventListener("focusout", function (e) { if (e.relatedTarget && !root.contains(e.relatedTarget)) close(false); });
    doc.addEventListener("click", function (e) { if (!root.contains(e.target)) close(false); });
    doc.addEventListener("scroll", placeStatePop, { capture: true, passive: true });
    return root;
  }
  function selectFilter(value, focus, dismiss, after) {
    var run = function () {
      stateFilter = value;
      opt.save(opt.key + ".state-filter", value);
      countTopics();
      if (window.WsBoardAnchor && window.WsBoardAnchor.reveal) window.WsBoardAnchor.reveal(true);
      if (dismiss) stateUI.close(true);
      else if (focus) (stateUI.inline.hidden && stateUI.inline.contains(focus) ? stateUI.trigger : focus).focus({ preventScroll: true });
      if (after) after();
    };
    // Let Overview finish restoring its anchor before visibility changes.
    if (opt.toolbar && opt.toolbar.filter) opt.toolbar.filter(run); else run();
  }
  function placeStatePop() {
    var apply = readStatePop();
    if (apply) apply();
  }
  function readStatePop() {
    if (!stateUI || stateUI.pop.hidden) return null;
    var r = stateUI.trigger.getBoundingClientRect(), pop = stateUI.pop;
    var width = Math.min(232, window.innerWidth - 16), top = Math.min(r.bottom + 8, Math.max(8, window.innerHeight - 80));
    return function () {
      pop.style.width = width + "px";
      pop.style.left = Math.max(8, Math.min(r.right - width, window.innerWidth - width - 8)) + "px";
      pop.style.top = top + "px";
      pop.style.maxHeight = Math.max(0, window.innerHeight - top - 8) + "px";
    };
  }
  function toolbarContentSig() {
    if (!stateUI || !stateUI.totals) return "";
    var counts = filterValues.map(function (v) { return stateUI.totals[v] || 0; }).join(",");
    return stateUI.inline.hidden ? counts + "|" + stateFilter : counts;
  }
  function applyToolbarFit(mode) {
    var cur = toolbar.getAttribute("data-toolbar-fit");
    if (mode) { if (cur !== mode) toolbar.setAttribute("data-toolbar-fit", mode); }
    else if (cur !== null) toolbar.removeAttribute("data-toolbar-fit");
    if (stateUI && stateUI.root.isConnected) {
      var narrow = mode === "dropdown" || mode === "tight";
      if (stateUI.inline.hidden !== narrow) stateUI.inline.hidden = narrow;
      if (stateUI.trigger.hidden !== !narrow) stateUI.trigger.hidden = !narrow;
    }
  }
  function toolbarRowFits(face, row, preActsRect) {
    var faceRect = face.getBoundingClientRect();
    if (!faceRect.width) return true;
    var actsRect = preActsRect !== undefined ? preActsRect : (function () {
      var acts = row.querySelector(".board-acts");
      return acts ? acts.getBoundingClientRect() : null;
    })();
    if (stateUI && stateUI.root.isConnected && !stateUI.inline.hidden) {
      var metaRect = stateUI.meta.getBoundingClientRect();
      var pipeRect = stateUI.pipeline.getBoundingClientRect();
      if (actsRect && actsRect.width > 0 && metaRect.left < actsRect.right - 0.5) return false;
      if (metaRect.right > faceRect.right - 0.5) return false;
      if (pipeRect.right > faceRect.right - 0.5) return false;
      var chips = stateUI.meta.querySelectorAll(".board-state-radio");
      for (var i = 0; i < chips.length; i++) {
        if (chips[i].scrollWidth > chips[i].clientWidth + 1) return false;
      }
      var segs = stateUI.pipeline.querySelectorAll(".board-state-radio");
      for (var j = 0; j < segs.length; j++) {
        if (segs[j].scrollWidth > segs[j].clientWidth + 1) return false;
      }
      return true;
    }
    if (stateUI && stateUI.root.isConnected && !stateUI.trigger.hidden) {
      var trigRect = stateUI.trigger.getBoundingClientRect();
      if (actsRect && actsRect.width > 0 && trigRect.left < actsRect.right - 0.5) return false;
      if (trigRect.right > faceRect.right - 0.5) return false;
      return true;
    }
    return true;
  }
  function fitToolbar(force) {
    if (!opt) return;
    if (!toolbar || !toolbar.firstChild || !toolbar.firstChild.firstChild) return;
    if (toolbarFit.probing) { toolbarFit.pending = true; toolbarFit.pendingForce = toolbarFit.pendingForce || !!force; return; }
    if (window.wsReadPhase && window.wsWritePhase) { fitToolbarPhased(null, force); return; }
    var face = toolbar.firstChild, row = face.firstChild;
    var width = toolbar.getBoundingClientRect().width;
    if (!width) return;
    var acts = row.querySelector(".board-acts");
    var actsWidth = acts ? acts.getBoundingClientRect().width : 0;
    var sig = toolbarContentSig();
    if (!force && toolbarFit.contentSig === sig && Math.abs(width - toolbarFit.width) < 0.25 && Math.abs(actsWidth - toolbarFit.actsWidth) < 0.25) {
      placeStatePop();
      return;
    }
    toolbarFit.width = width;
    toolbarFit.actsWidth = actsWidth;
    toolbarFit.contentSig = sig;
    var ui = stateUI && stateUI.root.isConnected ? stateUI : null;
    var active = doc.activeElement;
    var wasNarrow = !!(ui && ui.inline.hidden);
    var inFilter = !!(ui && active && (ui.inline.contains(active) || active === ui.trigger || ui.pop.contains(active)));
    var modes = ui ? toolbarFit.modes : ["", "compact", "tight"];
    var chosen = modes[modes.length - 1];
    toolbarFit.probing = true;
    try {
      for (var i = 0; i < modes.length; i++) {
        applyToolbarFit(modes[i]);
        if (i === modes.length - 1 || toolbarRowFits(face, row)) {
          chosen = modes[i];
          break;
        }
      }
    } finally {
      toolbarFit.probing = false;
    }
    if (ui) {
      var narrow = chosen === "dropdown" || chosen === "tight";
      if (narrow !== wasNarrow) {
        ui.close(false);
        if (inFilter) (narrow ? ui.trigger : ui.inline.querySelector('[data-filter="' + stateFilter + '"]')).focus({ preventScroll: true });
      } else if (inFilter && active && active.isConnected && doc.activeElement !== active) {
        active.focus({ preventScroll: true });
      }
      placeStatePop();
    }
  }
  // A swap prepares the widest mode with its initial DOM writes. Later
  // invalidations check the cached width/content in the shared read pass first.
  // Failed probes advance one mode per rendering frame; each frame reads once,
  // then applies, preserving the synchronous fitter's exact mode order.
  var toolbarFitSeq = 0;
  function fitToolbarPhased(prepare, force) {
    var seq = ++toolbarFitSeq;
    toolbarFit.probing = true;
    cardsPhasedLayout = true;
    try { if (prepare) prepare(); } catch (e) { toolbarFit.probing = false; throw e; }
    finally { cardsPhasedLayout = false; }
    // This full probe measures all preparation writes, including countTopics
    // requests raised by arrange. Only later changes need another probe.
    toolbarFit.pending = toolbarFit.pendingForce = false;
    if (!toolbar || !toolbar.firstChild || !toolbar.firstChild.firstChild) { toolbarFit.probing = false; return; }
    var current = toolbar, face = toolbar.firstChild, row = face.firstChild;
    var ui = stateUI && stateUI.root.isConnected ? stateUI : null, active = doc.activeElement;
    var wasNarrow = !!(ui && ui.inline.hidden);
    var inFilter = !!(ui && active && (ui.inline.contains(active) || active === ui.trigger || ui.pop.contains(active)));
    var modes = ui ? toolbarFit.modes : ["", "compact", "tight"], index = 0;
    function measure() {
      if (seq !== toolbarFitSeq || toolbar !== current) return;
      var width = toolbar.getBoundingClientRect().width;
      var acts = row.querySelector(".board-acts"), actsRect = acts ? acts.getBoundingClientRect() : null, actsWidth = actsRect ? actsRect.width : 0;
      var fits = !width || index === modes.length - 1 || toolbarRowFits(face, row, actsRect);
      var sig = toolbarContentSig(), popApply = fits ? readStatePop() : null;
      window.wsWritePhase(function () {
        if (seq !== toolbarFitSeq || toolbar !== current) return;
        if (!fits) {
          applyToolbarFit(modes[++index]);
          window.wsReadPhase(measure);
          return;
        }
        toolbarFit.probing = false;
        toolbarFit.width = width;
        toolbarFit.actsWidth = actsWidth;
        toolbarFit.contentSig = sig;
        if (ui) {
          var narrow = modes[index] === "dropdown" || modes[index] === "tight";
          if (narrow !== wasNarrow) {
            ui.close(false);
            if (inFilter) (narrow ? ui.trigger : ui.inline.querySelector('[data-filter="' + stateFilter + '"]')).focus({ preventScroll: true });
          } else if (inFilter && active && active.isConnected && doc.activeElement !== active) active.focus({ preventScroll: true });
          if (popApply && !ui.pop.hidden) popApply();
        }
        if (toolbarFit.pending) pendingRefit();
      });
    }
    function pendingRefit() {
      var force = toolbarFit.pendingForce;
      toolbarFit.pending = toolbarFit.pendingForce = false;
      toolbarFit.probing = true;
      // Recheck after the previous writes render, before preparing any mode.
      // An unchanged own-resize notification must not restart widest probes.
      window.wsReadPhase(function () {
        if (seq !== toolbarFitSeq || !opt) return;
        force = force || toolbarFit.pendingForce;
        toolbarFit.pending = toolbarFit.pendingForce = false;
        var width = current.getBoundingClientRect().width;
        var acts = row.querySelector(".board-acts"), actsWidth = acts ? acts.getBoundingClientRect().width : 0;
        var same = !force && toolbarFit.contentSig === toolbarContentSig() &&
          Math.abs(width - toolbarFit.width) < 0.25 && Math.abs(actsWidth - toolbarFit.actsWidth) < 0.25;
        var popApply = same ? readStatePop() : null;
        window.wsWritePhase(function () {
          if (seq !== toolbarFitSeq || !opt) return;
          toolbarFit.probing = false;
          if (!same) fitToolbarPhased(function () {});
          else {
            if (popApply && stateUI && !stateUI.pop.hidden) popApply();
            // A prior write in this batch may have changed the counts after
            // our cache read. Consume that request rather than stranding it.
            if (toolbarFit.pending) pendingRefit();
          }
        });
      });
    }
    if (prepare) {
      applyToolbarFit(modes[0]);
      window.wsReadPhase(measure);
    } else {
      toolbarFit.pendingForce = !!force;
      pendingRefit();
    }
  }
  function filtered(n, hide) {
    var has = n.hasAttribute("data-state-filtered");
    if (hide) { if (!has) n.setAttribute("data-state-filtered", ""); }
    else if (has) n.removeAttribute("data-state-filtered");
  }
  function countTopics() {
    var scrollOwner = window.WsBoardScroll, scrollUpdate = scrollOwner && scrollOwner.beginUpdate("filter");
    try {
    if (!stateUI || !galEl) return;
    var totals = {}, seen = new Set();
    filterValues.forEach(function (v) { totals[v] = 0; });
    // Gallery-mounted topics (pinned or conversation-docked) stay exempt from
    // main-board filtering while still contributing to topic counts.
    var cv = typeof cvPages !== "undefined" ? cvPages : null;
    [board, galEl, cv].forEach(function (box) {
      if (!box) return;
      var onBoard = box === board;
      Array.prototype.forEach.call(box.querySelectorAll("section.topic[data-topic]"), function (n) {
        var closed = n.classList.contains("closed"), state = n.getAttribute("data-state"), name = n.getAttribute("data-topic"), asks = n.getAttribute("data-open-asks") === "true", tickets = n.getAttribute("data-open-tickets") === "true";
        filtered(n, onBoard && (stateFilter === "asks" ? !asks : stateFilter === "tickets" ? !tickets : stateFilter === "cards" || stateFilter !== "all" && (closed ? stateFilter !== "closed" : stateFilter === "closed" || stateFilter !== state)));
        if (seen.has(name)) return;
        seen.add(name);
        totals.all++;
        if (asks) totals.asks++;
        if (tickets) totals.tickets++;
        if (closed) totals.closed++;
        else if (filterValues.indexOf(state) > 0 && state !== "closed" && state !== "cards" && state !== "asks" && state !== "tickets") totals[state]++;
      });
    });
    // Registry entries are framework roots, never panels or logs within a topic.
    // Count identities rather than paths; pinning changes placement, not membership.
    cards.forEach(function (c) {
      totals.cards++;
      var isDocked = c.pinned > 0 || !!c.convo;
      filtered(c.el, !isDocked && stateFilter !== "all" && stateFilter !== "cards");
    });
    var more = board.querySelector("button.closed-more[data-closed-more]");
    if (more) {
      var remaining = Math.max(0, +more.getAttribute("data-closed-more") || 0);
      totals.closed += remaining; totals.all += remaining;
    }
    Array.prototype.forEach.call(board.querySelectorAll(".closed-more"), function (n) { filtered(n, stateFilter !== "all" && stateFilter !== "closed"); });
    stateUI.totals = totals;
    var toolbarChanged = false;
    stateUI.radios.forEach(function (b) {
      var value = b.getAttribute("data-filter"), checked = value === stateFilter;
      var count = totals[value] || 0, countStr = String(count);
      var label = stateUI.labels[filterValues.indexOf(value)] + " " + count;
      var checkedStr = String(checked), tabStr = checked ? "0" : "-1";
      if (b.getAttribute("aria-checked") !== checkedStr) b.setAttribute("aria-checked", checkedStr);
      if (b.getAttribute("tabindex") !== tabStr) b.setAttribute("tabindex", tabStr);
      if (b.getAttribute("aria-label") !== label) b.setAttribute("aria-label", label);
      if (b.title !== label) b.title = label;
      if (b.getAttribute("data-count") !== countStr) { b.setAttribute("data-count", countStr); toolbarChanged = true; }
      var hadZero = b.hasAttribute("data-zero");
      if (count === 0) { if (!hadZero) { b.setAttribute("data-zero", ""); toolbarChanged = true; } }
      else if (hadZero) { b.removeAttribute("data-zero"); toolbarChanged = true; }
      var countEl = b.querySelector(".board-state-count");
      if (countEl && countEl.textContent !== countStr) { countEl.textContent = countStr; toolbarChanged = true; }
    });
    var i = filterValues.indexOf(stateFilter), trigger = stateUI.trigger;
    var trigCount = totals[stateFilter] || 0;
    var trigKey = stateFilter + "|" + trigCount;
    if (stateUI.trigKey !== trigKey) {
      stateUI.trigKey = trigKey;
      trigger.setAttribute("data-filter", stateFilter);
      trigger.innerHTML = licon("list-filter");
      trigger.appendChild(filterMark(stateFilter));
      trigger.appendChild(mk("span", "board-state-label", stateUI.labels[i]));
      trigger.appendChild(mk("span", "board-state-count", String(trigCount)));
      trigger.appendChild(mk("span", "term-arrow", "▾"));
      trigger.setAttribute("aria-label", wsT("js.board.filter.label") + ": " + stateUI.labels[i] + " " + trigCount);
      if (stateUI.inline.hidden) toolbarChanged = true;
    }
    var sig = toolbarContentSig();
    if (!toolbarChanged && toolbarFit.width > 0 && toolbarFit.contentSig === sig) placeStatePop();
    else fitToolbar(false);
    if (window.WsBoardAnchor && window.WsBoardAnchor.settle) window.WsBoardAnchor.settle();
    syncHoldAll();
    } finally { if (scrollUpdate) { scrollOwner.applyGeometryDelta("filter", { layout: true }); scrollOwner.commitUpdate(scrollUpdate); } }
  }
  function topicName(n) {
    return n && n.nodeType === 1 && n.tagName === "SECTION" && n.classList.contains("topic") && n.hasAttribute("data-topic") ? n.getAttribute("data-topic") : null;
  }

  // topicAt is an open topic's last update (epoch ms), the time in its bar
  // (a recap line carries a time of its own), or null for any other node: a
  // closed topic, the closed-topic control, the reply bar.
  function topicAt(n) {
    if (n.nodeType !== 1 || !n.hasAttribute("data-topic") || n.classList.contains("closed")) return null;
    var t = n.querySelector(".tbar time.tago[data-at]");
    return t ? +t.getAttribute("data-at") || 0 : 0;
  }
  // order weaves the cards in list into base, the board's own nodes in
  // order, by the placement rule; at reads a node's topicAt.
  function order(base, list, at) {
    var pins = list.filter(function (c) { return docked(c); }).sort(function (a, b) { return a.pinned - b.pinned; });
    var flow = list.filter(function (c) { return !docked(c); }).sort(function (a, b) { return b.at - a.at || rank(a) - rank(b); });
    var out = pins.map(function (c) { return c.el; }), i = 0, counts = {};
    base.forEach(function (n) {
      var t = at(n), time = t === null ? -1 : t, r = counts[time] || 0;
      counts[time] = r + 1;
      // rank is an independent snapshot within a tied timestamp (or the
      // closed tail), not an attachment to a topic. Ordinary opens retain
      // the original rule: before all equal/older topics and controls.
      while (i < flow.length && (flow[i].at > time || (flow[i].at === time && rank(flow[i]) <= r))) out.push(flow[i++].el);
      out.push(n);
    });
    while (i < flow.length) out.push(flow[i++].el);
    return out;
  }
  function rank(u) { return typeof u.rank === "number" ? u.rank : -1; }
  // settle makes el's children the nodes in want, in order. Stale nodes go
  // first, so the kept ones that stay in order are never moved (moving a
  // frame reloads it). A fixed node already in el is never moved either:
  // the nodes standing before it that are wanted after it move past it.
  // A node already in el, or moving in from another container on the page
  // (the pin list and the board), moves with Element.moveBefore where the
  // browser has it, which keeps its frames loaded; a new node, or a browser
  // without it, takes insertBefore. A child in skip is not stale: another
  // container wants it and takes it from here.
  function settle(el, want, fixed, skip) {
    var keep = new Set(want);
    function put(n, ref) {
      if (el.moveBefore && (n.parentNode === el || (n.isConnected && el.isConnected))) {
        try { el.moveBefore(n, ref); return; } catch (e) { /* insertBefore below */ }
      }
      el.insertBefore(n, ref);
    }
    Array.prototype.slice.call(el.childNodes).forEach(function (n) { if (!keep.has(n) && !(skip && skip.has(n))) el.removeChild(n); });
    var cur = el.firstChild;
    want.forEach(function (n) {
      if (n === cur) { cur = cur.nextSibling; return; }
      if (fixed(n) && n.parentNode === el) {
        var after = n.nextSibling;
        while (cur !== n) { var next = cur.nextSibling; put(cur, after); cur = next; }
        cur = n.nextSibling;
        return;
      }
      put(n, cur);
    });
  }
  // headTime is an open time that puts a card at the head of the unpinned
  // flow: now, or just past the newest topic and card where the server's
  // clock (a topic's time) runs ahead of this browser's.
  function headTime() {
    var t = Date.now();
    if (board) Array.prototype.forEach.call(board.children, function (n) { var a = isCard(n) ? null : topicAt(n); if (a !== null && a >= t) t = a + 1; });
    units().forEach(function (c) { if (!docked(c) && c.at >= t) t = c.at + 1; });
    return t;
  }

  // --- topics among the units ---------------------------------------------------
  // A topic's record: name, pinned (pin order, 0 when unpinned), at (a
  // hand-moved topic's place in the flow, 0 for none), bar (its bar time when
  // moved, so its own update ends the move), el (its last served node).
  function topicRec(name) { return topics[name] || (topics[name] = { name: name, pinned: 0, at: 0, bar: 0, el: null }); }
  function tidy(r) { if (!docked(r) && !r.at && !r.folded && topics[r.name] === r) delete topics[r.name]; }
  function units() {
    var list = cards.slice();
    Object.keys(topics).forEach(function (k) { var r = topics[k]; if (r.el && (docked(r) || r.at)) list.push(r); });
    return list;
  }
  function pinned() { return units().filter(function (u) { return docked(u); }).sort(function (a, b) { return a.pinned - b.pinned; }); }
  // A unit's gallery reference ("c:<id>", "t:<name>"), and a node's.
  function refOf(u) { return isCard(u.el) || u instanceof Card ? "c:" + u.id : "t:" + u.name; }
  function nodeRef(n) { return isCard(n) ? "c:" + n.getAttribute("data-card") : "t:" + topicName(n); }
  function sync() {
    cvSync();
    var o = G.ordinals(gal);
    cards.forEach(function (c) { c.pinned = o["c:" + c.id] || 0; });
    Object.keys(topics).forEach(function (k) { var r = topics[k]; r.pinned = o["t:" + k] || 0; tidy(r); });
  }
  function claimed(n) {
    var name = topicName(n), r = name !== null ? topics[name] : null;
    return !!r && r.el === n && !!(docked(r) || r.at);
  }
  function unitOf(n) {
    if (isCard(n)) return cards.filter(function (c) { return c.el === n; })[0] || null;
    var name = topicName(n);
    return name === null ? null : topics[name] && topics[name].el === n ? topics[name] : { name: name, pinned: 0, at: 0, bar: 0, el: n, loose: true };
  }

  // claim reads the board's own nodes (a board update's): each pinned or
  // hand-moved topic takes its node from them, a hand move whose topic
  // updated, closed or left the board lapses, and the rest stay in the
  // board's order. A pinned topic the board no longer serves keeps its node.
  function claim(base) {
    var seen = {};
    var rest = base.filter(function (n) {
      var name = topicName(n), r = name !== null ? topics[name] : null;
      if (!r) return true;
      seen[name] = true;
      r.el = n;
      if (docked(r)) return false;
      if (r.at && topicAt(n) === r.bar) return false;
      r.at = 0;
      tidy(r);
      return true;
    });
    Object.keys(topics).forEach(function (k) { var r = topics[k]; if (!seen[k] && !docked(r)) { r.at = 0; tidy(r); } });
    return rest;
  }
  // split is the placement of base, the board's own nodes less the claimed
  // topics: the docked nodes, in pin order, and the board column's.
  function split(base) {
    var flow = units().filter(function (u) { return !docked(u); });
    var out = order(base, flow, topicAt);
    // A page may give transient cards a leading seat (the worktree's narrow
    // preview). This changes placement only, never the persisted open time.
    var leading = flow.filter(function (u) { return opt.leading && opt.leading(u); }).map(function (u) { return u.el; });
    out = out.filter(function (n) { return leading.indexOf(n) < 0; });
    return { pins: pinned().map(function (u) { return u.el; }), board: [toolbar].concat(leading, out) };
  }
  function weave(base) {
    var rest = claim(base);
    cvReconcile();
    relayout();
    return split(rest);
  }
  // seat puts a topic that leaves the gallery without a place of its own
  // back among the board's nodes: an open one above the first open topic
  // older than it, a closed one at the head of the closed section (the next
  // board update puts it where the board keeps it).
  function seat(base, n) {
    var i = base.indexOf(n);
    if (i >= 0) base.splice(i, 1);
    var t = topicAt(n);
    for (i = 0; i < base.length; i++) {
      if (base[i].nodeType !== 1) continue;
      var a = topicAt(base[i]);
      if (a === null || (t !== null && a < t)) break;
    }
    base.splice(i, 0, n);
  }
  // put moves n before ref in el: with Element.moveBefore where the browser
  // has it and both stand on the page (a frame keeps its document), else
  // with insertBefore.
  function put(el, n, ref) {
    if (el.moveBefore && (n.parentNode === el || (n.isConnected && el.isConnected))) {
      try { el.moveBefore(n, ref); return; } catch (e) { /* insertBefore below */ }
    }
    el.insertBefore(n, ref);
  }
  // arrange seats every moved topic before sweeping source pages, keeping
  // the original nodes when a whole page returns to the board.
  function releaseFreeNode(n) {
    if (!n || n.nodeType !== 1) return;
    if (window.WsBoardAnchor && window.WsBoardAnchor.releaseNode) {
      window.WsBoardAnchor.releaseNode(n);
    } else {
      if (n.style && n.style.top) n.style.top = "";
      if (n.removeAttribute) n.removeAttribute("data-wb-offwindow");
    }
  }
  // suspendFreeNode lifts inline free-canvas top and ResizeObserver tracking
  // while a node is drawn fixed ([data-max]), keeping its free-canvas Y and
  // laid height so restore lands at the pre-maximize scroll position.
  function suspendFreeNode(n) {
    if (!n || n.nodeType !== 1) return;
    if (window.WsBoardAnchor && window.WsBoardAnchor.releaseNode) {
      window.WsBoardAnchor.releaseNode(n, { keepCoords: true });
    } else {
      if (n.style && n.style.top) n.style.top = "";
      if (n.removeAttribute) n.removeAttribute("data-wb-offwindow");
    }
  }
  function captureFreeOffset(n) {
    var anchor = window.WsBoardAnchor;
    if (!n || !board || !board.contains(n) || !anchor || !anchor.free || !anchor.free()) return undefined;
    var col = doc.getElementById("bcol");
    var info = anchor.windowInfo && anchor.windowInfo();
    var y = info && info.posOf ? info.posOf(n) : undefined;
    return col && typeof y === "number" ? y - col.scrollTop : undefined;
  }
  function restoreFreeNode(el, freeOffset) {
    if (window.WsBoardScroll) return window.WsBoardScroll.restoreNode(el, freeOffset);
    var anchor = window.WsBoardAnchor;
    if (anchor && anchor.settle) anchor.settle();
    return !!(anchor && anchor.select && anchor.select(el, { keep: true, fullVirtual: true, jumpOffset: freeOffset }));
  }

  function arrange(moved) {
    if (!board) return;
    relayout();
    var moving = Array.isArray(moved) ? moved : moved ? [moved] : [];
    moving.forEach(function (u) { if (u.el && !isCard(u.el)) leaveSlot(u.el); });
    var base = Array.prototype.filter.call(board.childNodes, function (n) { return !fixedNode(n) && !claimed(n); });
    moving.forEach(function (u) {
      if (u.el && !isCard(u.el) && !claimed(u.el) && u.el.parentNode !== board) seat(base, u.el);
    });
    moved = moving.length === 1 ? moving[0] : null;
    var p = split(base), at = moved && moved.el && moved.el.parentNode === board ? p.board.indexOf(moved.el) : -1;
    if (at >= 0) {
      var ref = p.board[at + 1] || null;
      if (moved.el.nextSibling !== ref) put(board, moved.el, ref);
    }
    place(p, function (n) { return n === toolbar; });
    if (window.WsBoardAnchor && window.WsBoardAnchor.settle) window.WsBoardAnchor.settle();
  }
  // Place docked nodes before settling the board, retaining frame identity.
  function place(p, fixed) {
    var scrollOwner = window.WsBoardScroll, scrollUpdate = scrollOwner && scrollOwner.beginUpdate("dock");
    try {
    p.pins.forEach(releaseFreeNode);
    var built = buildGallery(p.pins);
    var cvBuilt = cvBuild(p.pins);
    settle(board, p.board, fixed, new Set(p.pins));
    sweepGallery(built); cvSweep(cvBuilt);
    p.pins.concat(p.board).forEach(function (n) { var name = topicName(n); if (name !== null && topics[name]) topics[name].el = n; });
    decorate(null, true);
    paintGallery();
    } finally { if (scrollUpdate) { scrollOwner.applyGeometryDelta("dock", { layout: true }); scrollOwner.commitUpdate(scrollUpdate); } }
  }

