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
      b.addEventListener("click", function (e) { if (run) run(e, b); });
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
      // fitToolbar toggles data-toolbar-fit on toolbar itself (2-row 50px <->
      // 1-row 34px); mutating the observed element's height synchronously
      // during ResizeObserver delivery causes an undelivered-notification loop.
      var fitFrame = 0;
      new window.ResizeObserver(function () {
        if (typeof requestAnimationFrame !== "function") { fitToolbar(false); return; }
        if (fitFrame) return;
        fitFrame = requestAnimationFrame(function () { fitFrame = 0; fitToolbar(false); });
      }).observe(toolbar);
    }
    if (window.MutationObserver) {
      new window.MutationObserver(function (records) {
        for (var i = 0; i < records.length; i++) {
          if (!stateUI || !stateUI.root.contains(records[i].target)) { fitToolbar(true); return; }
        }
      }).observe(row, { childList: true, subtree: true, attributes: true, attributeFilter: ["hidden"] });
    }
    if (doc.fonts && doc.fonts.ready) doc.fonts.ready.then(function () { fitToolbar(true); });
  }
  // The sticky root keeps the original flex footprint. Only its face changes
  // height: no scroll writer, replacement controls, or transient measuring DOM.
  var floatQueue = null;
  function floatToolbar() {
    if (!window.ResizeObserver) return;
    var face = toolbar.firstChild, row = face.firstChild, scrollBox = null, cachedScroller = null, frame = 0;
    function style(n, key, value) {
      if (n.style.getPropertyValue(key) !== value) n.style.setProperty(key, value);
    }
    function update() {
      frame = 0;
      var faceRect = face.getBoundingClientRect();
      if (!faceRect.width) return;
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
      var wrapped = Object.keys(rows).length > 1;
      var keys = Object.keys(rows), reserved = 6 + Math.max(0, keys.length - 1) * 6;
      keys.forEach(function (key) { reserved += rows[key]; });
      var height = faceRect.height;
      var fit = toolbar.getAttribute ? toolbar.getAttribute("data-toolbar-fit") : null;
      var narrow = fit === "dropdown" || fit === "tight";
      // All geometry above, all writes below; ResizeObserver settles a face
      // whose dimensions change when floating or wrapping changes.
      style(toolbar, "--toolbar-top", inset + "px");
      if (toolbar.hasAttribute("data-floating") !== floating) toolbar.toggleAttribute("data-floating", floating);
      if (toolbar.hasAttribute("data-wrapped-actions") !== wrapped) toolbar.toggleAttribute("data-wrapped-actions", wrapped);
      style(toolbar, "--toolbar-reserved", (floating && !narrow ? reserved : height) + "px");
      // The rail already exposes a host inset; include the lower hit extension.
      style(doc.getElementById("bcol") || board, "--wb-rail-inset", (inset + height + 6) + "px");
      if (scrollBox && scrollBox !== s) scrollBox.style.removeProperty("scroll-padding-top");
      scrollBox = s;
      style(s, "scroll-padding-top", (inset + height + 6) + "px");
      if (maxed && maxed.files) style(maxed.el, "--files-top", Math.max(52, faceRect.bottom + 8) + "px");
    }
    function queue() { if (!frame) frame = requestAnimationFrame(update); }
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
    root.addEventListener("focusout", function (e) { if (!toolbarFit.probing && e.relatedTarget && !root.contains(e.relatedTarget)) close(false); });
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
    if (!stateUI || stateUI.pop.hidden) return;
    var r = stateUI.trigger.getBoundingClientRect(), pop = stateUI.pop;
    var width = Math.min(232, window.innerWidth - 16), top = Math.min(r.bottom + 8, Math.max(8, window.innerHeight - 80));
    pop.style.width = width + "px";
    pop.style.left = Math.max(8, Math.min(r.right - width, window.innerWidth - width - 8)) + "px";
    pop.style.top = top + "px";
    pop.style.maxHeight = Math.max(0, window.innerHeight - top - 8) + "px";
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
  function toolbarRowFits(face, row) {
    var faceRect = face.getBoundingClientRect();
    if (!faceRect.width) return true;
    var acts = row.querySelector(".board-acts");
    var actsRect = acts ? acts.getBoundingClientRect() : null;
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
    if (!toolbar || !toolbar.firstChild || !toolbar.firstChild.firstChild || toolbarFit.probing) return;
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
  function filtered(n, hide) {
    var has = n.hasAttribute("data-state-filtered");
    if (hide) { if (!has) n.setAttribute("data-state-filtered", ""); }
    else if (has) n.removeAttribute("data-state-filtered");
  }
  function countTopics() {
    if (!stateUI || !galEl) return;
    var totals = {}, seen = new Set();
    filterValues.forEach(function (v) { totals[v] = 0; });
    [board, galEl].forEach(function (box) {
      Array.prototype.forEach.call(box.querySelectorAll("section.topic[data-topic]"), function (n) {
        var closed = n.classList.contains("closed"), state = n.getAttribute("data-state"), name = n.getAttribute("data-topic"), asks = n.getAttribute("data-open-asks") === "true", tickets = n.getAttribute("data-open-tickets") === "true";
        filtered(n, stateFilter === "asks" ? !asks : stateFilter === "tickets" ? !tickets : stateFilter === "cards" || stateFilter !== "all" && (closed ? stateFilter !== "closed" : stateFilter === "closed" || stateFilter !== state));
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
      filtered(c.el, stateFilter !== "all" && stateFilter !== "cards");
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
  }
