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
    // Hold all's server-backed scope, folded and virtualized topics included.
    var n = pill && pill.holdAllScope ? pill.holdAllScope().count : 0;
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
    function queue() {
      if (frame) return;
      frame = 1;
      window.wsReadPhase(function () {
        frame = 0;
        var m = readMetrics();
        if (m) window.wsWritePhase(function () { applyMetrics(m); });
      });
    }
    function resized() { cachedScroller = null; queue(); }
    function onScroll(e) {
      var t = e && e.target;
      if (t && t.id === "convo") return;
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
    var labels = [wsT("js.board.filter.all"), wsT("js.board.filter.asks"), wsT("js.board.filter.open"), wsT("js.board.filter.researching"), wsT("js.board.filter.discuss"), wsT("js.board.filter.wait"), wsT("js.board.filter.implement"), wsT("js.board.filter.confirm"), wsT("js.board.filter.closed"), wsT("js.board.filter.cards"), wsT("js.board.filter.tickets")];
    var asksShort = wsT("js.board.filter.asks.short");
    var label = wsT("js.board.filter.label");
    stateFilter = opt.load(opt.key + ".state-filter");
    if (filterValues.indexOf(stateFilter) < 0) stateFilter = "open";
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
    fitToolbarPhased(null, force);
  }
