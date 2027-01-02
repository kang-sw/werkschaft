  // --- the gallery ----------------------------------------------------------------
  // buildGallery makes the gallery's pages, splits and panes stand for its
  // model, each docked node (nodes) in its pane, and returns what each of
  // those elements holds (sweepGallery drops the rest). A page, a split and
  // a pane keep their elements across changes, so a node stays put unless
  // its own place changed; the pages' DOM order never changes either (the
  // rail and the slides' transforms order them), so a page switch moves
  // nothing. A docked topic still being fetched has an empty pane. Each
  // element is filled after it stands in its parent (top down), so a pane
  // or a unit that moves goes from one place on the page to another, with
  // Element.moveBefore where the browser has it (its frames keep their
  // documents), never through a detached element: a split that takes a
  // pane, a collapse that lifts one, a move across pages.
  function boardGalleryView() {
    return {
      pages: function () { return gal.pages; }, pageEls: pageEls, paneEls: paneEls,
      splitEls: splitEls, divEls: divEls, viewEl: viewEl, before: plusEl,
      pageClass: "gal-page", pageAttr: "data-page",
      root: function (id) { var i = G.pageIndex(gal, id); return i < 0 ? null : gal.pages[i].root; },
      ratio: function (id, path, r) { gal = G.setRatio(gal, id, path, r); },
      save: persist
    };
  }
  function buildGallery(nodes, ctx) {
    ctx = ctx || boardGalleryView();
    var by = {}, want = new Map(), used = { panes: Object.create(null), splits: Object.create(null), pages: Object.create(null) };
    nodes.forEach(function (n) { by[nodeRef(n)] = n; });
    function hold(el, list) {
      want.set(el, list);
      var cur = el.firstChild;
      list.forEach(function (n) {
        if (n === cur) { cur = cur.nextSibling; return; }
        put(el, n, cur);
      });
    }
    // tree gives the element standing for node n (path from its page's
    // root) and fill, which puts its children in it once it stands.
    function tree(pid, n, path) {
      if (G.isSplit(n)) {
        var key = pid + "/" + path, s = ctx.splitEls[key] || (ctx.splitEls[key] = mk("div")), v = ctx.divEls[key] || (ctx.divEls[key] = divider(ctx));
        s.className = "gal-split " + n.axis;
        s.setAttribute("data-path", path);
        used.splits[key] = true;
        var a = tree(pid, n.a, path + "a"), b = tree(pid, n.b, path + "b");
        sizeSplit(s, a.el, v, b.el, n.axis, n.ratio);
        return { el: s, fill: function () { hold(s, [a.el, v, b.el]); a.fill(); b.fill(); } };
      }
      var ref = G.refOf(n), p = ctx.paneEls[ref];
      if (!p) {
        p = ctx.paneEls[ref] = mk("div", "gal-pane");
        p.setAttribute("data-ref", ref);
      }
      used.panes[ref] = true;
      return { el: p, fill: function () { hold(p, by[ref] ? [by[ref]] : []); } };
    }
    ctx.pages().forEach(function (pg) {
      var el = ctx.pageEls[pg.id];
      if (!el) {
        el = ctx.pageEls[pg.id] = mk("div", ctx.pageClass);
        el.setAttribute(ctx.pageAttr, pg.id);
        if (ctx.pageAttr === "data-page") el.setAttribute("data-session-page", "");
        ctx.viewEl.insertBefore(el, ctx.before);
      }
      used.pages[pg.id] = true;
      var root = tree(pg.id, pg.root, "");
      root.el.style.flex = "";
      hold(el, [root.el]);
      root.fill();
    });
    return { want: want, used: used, ctx: ctx };
  }
  // sizeSplit gives a split's two children their shares (ratio is a's)
  // and its divider the axis and value it reports.
  function sizeSplit(s, a, v, b, axis, ratio) {
    a.style.flex = ratio + " 1 0px";
    b.style.flex = (1 - ratio) + " 1 0px";
    v.setAttribute("aria-orientation", axis === "row" ? "vertical" : "horizontal");
    v.setAttribute("aria-valuenow", String(Math.round(ratio * 100)));
  }
  // divider makes a split's divider: dragged (pointer capture), it sets the
  // split's ratio (WsGallery.setRatio clamps it) as the pointer moves and
  // saves on release; a double click goes back to half and half; focused,
  // the arrow keys along its axis nudge it by RATIO_STEP.
  var RATIO_STEP = 0.05;
  function divider(ctx) {
    var v = mk("div", "gal-div"), from = null;
    v.setAttribute("role", "separator");
    v.setAttribute("aria-valuemin", String(Math.round(G.C.RATIO_MIN * 100)));
    v.setAttribute("aria-valuemax", String(Math.round(G.C.RATIO_MAX * 100)));
    v.setAttribute("aria-label", wsT("js.pins.width"));
    v.title = wsT("js.pins.width");
    v.tabIndex = 0;
    // at is the split v divides: its page id, path and model node.
    function at() {
      var s = v.parentNode, pg = s && s.closest && s.closest("." + ctx.pageClass + "[" + ctx.pageAttr + "]");
      if (!pg) return null;
      var id = pg.getAttribute(ctx.pageAttr), path = s.getAttribute("data-path") || "";
      var n = G.nodeAt(ctx.root(id), path);
      return G.isSplit(n) ? { id: id, path: path, node: n, s: s } : null;
    }
    function set(t, r) {
      ctx.ratio(t.id, t.path, Math.round(r * 1000) / 1000);
      var n = G.nodeAt(ctx.root(t.id), t.path);
      sizeSplit(t.s, t.s.children[0], v, t.s.children[2], n.axis, n.ratio);
    }
    v.addEventListener("pointerdown", function (e) {
      if (e.button !== undefined && e.button !== 0) return;
      var t = at();
      if (!t) return;
      var r = t.s.getBoundingClientRect(), w = v.getBoundingClientRect();
      from = { t: t, row: t.node.axis === "row", r: r, thick: t.node.axis === "row" ? w.width : w.height };
      v.classList.add("drag");
      try { v.setPointerCapture(e.pointerId); } catch (x) { /* no capture: the moves still land */ }
      e.preventDefault();
    });
    v.addEventListener("pointermove", function (e) {
      if (!from) return;
      var f = from, span = (f.row ? f.r.width : f.r.height) - f.thick;
      if (span <= 0) return;
      set(f.t, ((f.row ? e.clientX - f.r.left : e.clientY - f.r.top) - f.thick / 2) / span);
    });
    function end() { if (!from) return; from = null; v.classList.remove("drag"); ctx.save(); }
    v.addEventListener("pointerup", end);
    v.addEventListener("pointercancel", end);
    v.addEventListener("dblclick", function () { var t = at(); if (t) { set(t, 0.5); ctx.save(); } });
    v.addEventListener("keydown", function (e) {
      var t = at();
      if (!t) return;
      var row = t.node.axis === "row", d = e.key === (row ? "ArrowLeft" : "ArrowUp") ? -1 : e.key === (row ? "ArrowRight" : "ArrowDown") ? 1 : 0;
      if (!d) return;
      e.preventDefault();
      set(t, t.node.ratio + d * RATIO_STEP);
      ctx.save();
    });
    return v;
  }
  function sweepGallery(b) {
    var ctx = b.ctx;
    b.want.forEach(function (list, el) {
      Array.prototype.slice.call(el.childNodes).forEach(function (c) { if (list.indexOf(c) < 0) el.removeChild(c); });
    });
    [[ctx.paneEls, b.used.panes], [ctx.splitEls, b.used.splits], [ctx.divEls, b.used.splits], [ctx.pageEls, b.used.pages]].forEach(function (m) {
      Object.keys(m[0]).forEach(function (k) {
        if (m[1][k]) return;
        var el = m[0][k];
        if (el.parentNode) el.parentNode.removeChild(el);
        delete m[0][k];
      });
    });
  }
  function calm() { return !!(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches); }
  // refName is what a rail dot calls a docked unit.
  function refName(ref) {
    if (ref.charAt(0) === "t") return ref.slice(2);
    var c = cards.filter(function (x) { return "c:" + x.id === ref; })[0];
    return c ? c.name.textContent || c.kind : ref.slice(2);
  }
  function pageIcon(ref) {
    if (ref.slice(0, 2) === "t:") {
      var topic = topics[ref.slice(2)], el = topic && topic.el;
      var state = el && !el.classList.contains("closed") && el.getAttribute("data-state");
      var states = { implementing: "impl", researching: "research", discussing: "discuss", waiting: "wait", "awaiting-confirmation": "confirm" };
      var glyph = states[state];
      return { href: glyph ? "#i-st-" + glyph : "#i-chat", state: glyph ? "d-gal-" + glyph : "plain" };
    }
    var c = cards.filter(function (x) { return "c:" + x.id === ref; })[0];
    var use = c && c.icon && c.icon.querySelector("use"), href = use && use.getAttribute("href");
    if (!href || !/^#l-[a-z0-9-]+$/.test(href)) {
      var kinds = { explorer: "folder-open", terminal: "square-terminal", preview: "file", web: "globe", panel: "file-text", scratchpad: "file-text" };
      href = "#l-" + (c && kinds[c.kind] || "file");
    }
    return { href: href, state: "card" };
  }
  function pageCapsule(b, refs) {
    b.textContent = "";
    b.setAttribute("data-count", String(refs.length));
    refs.slice(0, 5).forEach(function (ref) {
      var icon = pageIcon(ref), svg = doc.createElementNS("http://www.w3.org/2000/svg", "svg");
      svg.setAttribute("class", "gal-dot-icon " + icon.state);
      svg.setAttribute("aria-hidden", "true");
      var use = doc.createElementNS("http://www.w3.org/2000/svg", "use");
      use.setAttribute("href", icon.href);
      svg.appendChild(use);
      b.appendChild(svg);
    });
    if (refs.length > 5) b.appendChild(mk("span", "gal-dot-more", "+" + (refs.length - 5)));
  }
  var SYS_META = {
    workpanel: {
      title: "Workpanel",
      sub: "Todo · Agenda · Notes · Manuals",
      svg: '<rect x="3" y="3" width="7" height="7" rx="1.2"/><rect x="14" y="3" width="7" height="7" rx="1.2"/><rect x="14" y="14" width="7" height="7" rx="1.2"/><rect x="3" y="14" width="7" height="7" rx="1.2"/>'
    },
    ticketmap: {
      title: "Ticket Map",
      sub: "Hierarchy · Graph · Inspector",
      svg: '<circle cx="12" cy="5" r="2.2"/><circle cx="5.5" cy="18" r="2.2"/><circle cx="18.5" cy="18" r="2.2"/><path d="M10.9 6.9 6.6 16.1M13.1 6.9l4.3 9.2M7.7 18h8.6"/>'
    },
    git: {
      title: "Git",
      sub: "Graph · Diff · Worktrees",
      svg: '<line x1="6" y1="3" x2="6" y2="15"/><circle cx="18" cy="6" r="3"/><circle cx="6" cy="18" r="3"/><path d="M18 9a9 9 0 0 1-9 9"/>'
    }
  };
  function sysSvg(id) {
    var m = SYS_META[id];
    return '<svg class="gal-dot-icon" viewBox="0 0 24 24" aria-hidden="true">' + (m ? m.svg : "") + '</svg>';
  }
  function pageElAt(p) {
    var n = gal.pages.length, gc = globalCount();
    if (p < 0) return null;
    if (p < n) return pageEls[gal.pages[p].id] || null;
    if (p === n) return plusEl;
    var gi = G.globalAt(gal, p, gc);
    if (gi >= 0) return globalPageEls[globalPanels[gi].id] || null;
    var sys = G.sysAt(gal, p, gc);
    return sys ? sysPageEls[sys] || null : null;
  }
  function notifyGalChange(reason) {
    var pos = curPos(), gc = globalCount(), sys = G.sysAt(gal, pos, gc);
    var gi = G.globalAt(gal, pos, gc), gid = gi >= 0 ? globalPanels[gi].id : null;
    galListeners.slice().forEach(function (fn) {
      try { fn({ reason: reason, pos: pos, sys: sys, global: gid, narrow: !!(lay && lay.narrow), width: bgalW }); } catch (e) {}
    });
  }
  function buildSysPages() {
    function makeScaffold(id, badgeText, badgeCls, bannerText, bodyEl, jumpLabel) {
      var pg = mk("div", "gal-page gal-sys-page");
      pg.setAttribute("data-page", id);
      pg.setAttribute("data-page-panel", id);
      var shell = mk("div", "gal-sys-shell");
      var hd = mk("div", "gal-sys-head");
      var row = mk("div", "gal-sys-title-row");
      var ic = mk("span", "gal-sys-icon");
      ic.innerHTML = sysSvg(id);
      var meta = mk("div", "gal-sys-meta");
      meta.appendChild(mk("h3", "gal-sys-h", SYS_META[id].title));
      meta.appendChild(mk("p", "gal-sys-sub", SYS_META[id].sub));
      var badge = mk("span", "gal-sys-badge " + badgeCls, badgeText);
      row.appendChild(ic); row.appendChild(meta); row.appendChild(badge);
      hd.appendChild(row);
      if (bannerText) {
        var ban = mk("div", "gal-sys-banner");
        ban.appendChild(mk("span", "gal-sys-bdot"));
        ban.appendChild(mk("span", "", bannerText));
        hd.appendChild(ban);
      }
      shell.appendChild(hd);
      var body = mk("div", "gal-sys-body");
      if (bodyEl) body.appendChild(bodyEl);
      shell.appendChild(body);
      if (jumpLabel) {
        var foot = mk("div", "gal-sys-foot");
        var jbtn = mk("button", "gal-sys-jump", jumpLabel);
        jbtn.type = "button";
        jbtn.addEventListener("click", function () { showSys("ticketmap"); });
        foot.appendChild(jbtn);
        shell.appendChild(foot);
      }
      pg.appendChild(shell);
      return pg;
    }
    function makeZone(title, chip, desc) {
      var z = mk("section", "gal-sys-zone");
      var zh = mk("div", "gal-sys-zone-hd");
      zh.appendChild(mk("strong", "", title));
      zh.appendChild(mk("span", "gal-sys-chip", chip));
      z.appendChild(zh);
      z.appendChild(mk("p", "gal-sys-zone-desc", desc));
      return z;
    }
    // The Workpanel page is one full-fill host: the page's server-rendered
    // Workpanel (dashboard.tmpl "workpanel", #wproot, holding the panels
    // region) is adopted into it by dashboard-workpanel.js.
    var wpPg = mk("div", "gal-page gal-sys-page gal-sys-wppage");
    wpPg.setAttribute("data-page", "workpanel");
    wpPg.setAttribute("data-page-panel", "workpanel");
    var wpDock = mk("div", "wp-dock");
    wpDock.id = "wpdock";
    wpPg.appendChild(wpDock);
    sysPageEls.workpanel = wpPg;

    // The Ticket Map page is one full-fill host: the ticket map
    // (dashboard-ticketmap.js) docks its root in it when the page shows,
    // and its bare shortcuts act only while focus is inside it.
    var tmPg = mk("div", "gal-page gal-sys-page gal-sys-tmpage");
    tmPg.setAttribute("data-page", "ticketmap");
    tmPg.setAttribute("data-page-panel", "ticketmap");
    var tmDock = mk("div", "tm-docked");
    tmDock.id = "tmdock";
    tmDock.tabIndex = 0;
    tmDock.setAttribute("role", "region");
    tmDock.setAttribute("aria-label", SYS_META.ticketmap.title);
    tmPg.appendChild(tmDock);
    sysPageEls.ticketmap = tmPg;

    // The Git page is a full-fill host as well: the session page's Git page
    // (dashboard-gitpage.js) moves its root (#gitpage) into it when the page
    // first shows; Ctrl+G focuses it. A container query on it picks the wide
    // three-region grid or the narrow tabs.
    var gitPg = mk("div", "gal-page gal-sys-page gal-sys-gitpage");
    gitPg.setAttribute("data-page", "git");
    gitPg.setAttribute("data-page-panel", "git");
    var gitDock = mk("div", "gp-dock");
    gitDock.id = "gitdock";
    gitDock.tabIndex = -1;
    gitDock.setAttribute("role", "region");
    gitDock.setAttribute("aria-label", SYS_META.git.title);
    gitPg.appendChild(gitDock);
    sysPageEls.git = gitPg;

    G.SYS.forEach(function (id) { viewEl.appendChild(sysPageEls[id]); });
  }
  function unitForRef(ref) {
    if (!ref) return null;
    if (ref.slice(0, 2) === "t:") return topics[ref.slice(2)] || topicRec(ref.slice(2));
    return cards.filter(function (c) { return refOf(c) === ref; })[0] || null;
  }
  function boardDotPress(e, dot, pageId) {
    var i = gal ? G.pageIndex(gal, pageId) : -1;
    if (i < 0) return;
    var pg = gal.pages[i], refs = G.leaves(pg.root), u = unitForRef(refs[0]);
    var el = pageEls[pageId] || (u && u.el);
    if (!u || !el) return;
    dragFrom(e, el, dot, u, { zone: "board", pageId: pageId, pagePos: i, root: pg.root, refs: refs,
      wrapEl: (dot.closest && dot.closest(".gal-dot-wrap, .conv-dot-wrap")) || dot });
  }
  function boardRailSlots() {
    if (!gal) return [];
    var narrow = !!(lay && lay.narrow), min = narrow ? -1 : 0, max = G.maxPos(gal, globalCount()), out = [];
    for (var p = min; p <= max; p++) out.push(p);
    return out;
  }
  // paintGallery draws the rail in exact top-to-bottom order:
  // [Home (narrow)] -> [User pages] -> [+] -> [.gal-sep] -> [.gal-group-global] -> [.gal-sep-sys] -> [.gal-group-sys]
  // and shows the current page. dir (+1 down, -1 up) animates the flip.
  function paintGallery(dir) {
    if (!galEl) return;
    var narrow = !!(lay && lay.narrow), n = gal.pages.length, gc = globalCount(), pos = curPos(), seen = {};
    var topKeys = (narrow ? ["main"] : []).concat(gal.pages.map(function (pg) { return pg.id; }), [G.PLUS]);
    var topNodes = [];
    var unheld = collectUnheldAsks();
    topKeys.forEach(function (k, i) {
      var p = narrow ? i - 1 : i, b = dotEls[k], isPage = k !== "main" && k !== G.PLUS, wrap = isPage ? dotWrapEls[k] : null, label;
      if (!b) {
        b = dotEls[k] = mk("button", "gal-dot");
        b.type = "button";
        if (k === G.PLUS) b.innerHTML = '<svg class="gal-plus-svg" viewBox="0 0 24 24" aria-hidden="true"><path d="M5 12h14"/><path d="M12 5v14"/></svg>';
        if (isPage) {
          wrap = dotWrapEls[k] = mk("span", "gal-dot-wrap");
          wrap.appendChild(b);
        }
      }
      seen[k] = true;
      var refs = isPage ? G.leaves(gal.pages[p].root) : null;
      var hasUnheld = k === "main" ? unheld.board : (isPage ? pageHasUnheldAsks(refs, unheld.topics) : false);
      var wantCls = "gal-dot" + (k === "main" ? " main" : k === G.PLUS ? " empty" : " page") + (p === pos ? " active" : "") + (hasUnheld ? " has-unheld-asks" : "");
      if (b.className !== wantCls) b.className = wantCls;
      b.setAttribute("data-pos", String(p));
      b.removeAttribute("data-sys");
      if (isPage) b.setAttribute("data-page-id", k); else b.removeAttribute("data-page-id");
      if (k === "main") { b.removeAttribute("data-count"); b.textContent = "⌂"; label = wsT("js.tab.board"); }
      else if (k === G.PLUS) { b.removeAttribute("data-count"); label = wsT("js.pins.drop"); }
      else {
        pageCapsule(b, refs);
        label = (p + 1) + ": " + refs.map(refName).join(" + ");
      }
      if (k === G.PLUS) {
        if (window.WsGalPreview) b.removeAttribute("title");
        else if (b.title !== label) b.title = label;
        if (b.getAttribute("aria-label") !== label) b.setAttribute("aria-label", label);
      } else {
        if (window.WsGalPreview) b.removeAttribute("title");
        applyUnheldDotState(b, hasUnheld, label, { title: !window.WsGalPreview });
      }
      b.tabIndex = p === pos ? 0 : -1;
      if (p === pos) b.setAttribute("aria-current", "page"); else b.removeAttribute("aria-current");
      topNodes.push(wrap || b);
    });
    if (!sepEl) {
      sepEl = mk("span", "gal-sep");
      sepEl.setAttribute("role", "separator");
      sepEl.setAttribute("aria-orientation", "horizontal");
    }
    paintGlobalRail(n, pos, seen);
    if (!sysGroupEl) {
      sysGroupEl = mk("div", "gal-group-sys");
      sysGroupEl.setAttribute("role", "group");
      sysGroupEl.setAttribute("aria-label", "System pages");
    }
    G.SYS.forEach(function (id, si) {
      var k = "sys:" + id, p = n + 1 + gc + si, b = dotEls[k];
      if (!b) {
        b = dotEls[k] = mk("button", "gal-dot sys");
        b.type = "button";
        b.innerHTML = sysSvg(id);
      }
      seen[k] = true;
      // The Workpanel slot's approval wait (dashboard-workpanel.js
      // drawerWait) survives a repaint.
      var wait = b.classList.contains("wait");
      b.className = "gal-dot sys" + (p === pos ? " active" : "") + (wait ? " wait" : "");
      b.setAttribute("data-pos", String(p));
      b.setAttribute("data-sys", id);
      var label = SYS_META[id] ? SYS_META[id].title : id;
      if (wait) label += "; " + wsT("js.drawer.waiting");
      if (window.WsGalPreview) b.removeAttribute("title");
      else b.title = label;
      b.setAttribute("aria-label", label);
      b.tabIndex = p === pos ? 0 : -1;
      if (p === pos) b.setAttribute("aria-current", "page"); else b.removeAttribute("aria-current");
      if (sysGroupEl.children[si] !== b) sysGroupEl.insertBefore(b, sysGroupEl.children[si] || null);
    });
    Object.keys(dotEls).forEach(function (k) {
      if (seen[k]) return;
      var node = dotWrapEls[k] || dotEls[k];
      if (node && node.parentNode) node.parentNode.removeChild(node);
      delete dotWrapEls[k];
      delete dotEls[k];
    });
    var wantTop = topNodes.concat([sepEl, globalGroupEl, sepSysEl, sysGroupEl]);
    wantTop.forEach(function (node, idx) {
      if (dotsEl.children[idx] !== node) dotsEl.insertBefore(node, dotsEl.children[idx] || null);
    });
    while (dotsEl.children.length > wantTop.length) dotsEl.removeChild(dotsEl.lastChild);
    var rail = !!(lay && lay.rail), shown = rail;
    var hide = !shown && !doc.documentElement.hasAttribute("data-overview-preview");
    if (galEl.hidden !== hide) galEl.hidden = hide;
    if (railEl.hidden !== !rail) railEl.hidden = !rail;
    galEl.setAttribute("data-pos", String(pos));
    galEl.setAttribute("data-pages", String(n));
    var curSys = G.sysAt(gal, pos, gc), curGi = G.globalAt(gal, pos, gc);
    if (curSys) galEl.setAttribute("data-sys-active", curSys); else galEl.removeAttribute("data-sys-active");
    if (curGi >= 0) galEl.setAttribute("data-global-active", globalPanels[curGi].id); else galEl.removeAttribute("data-global-active");
    if (narrow) galEl.setAttribute("data-narrow", ""); else galEl.removeAttribute("data-narrow");
    gal.pages.forEach(function (pg, i) { slide(pageEls[pg.id], i - pos, dir); });
    slide(plusEl, n - pos, dir);
    if (launchUI && pos === n) launchUI.refresh();
    slideGlobalPages(n, pos, dir);
    G.SYS.forEach(function (id, si) { slide(sysPageEls[id], n + 1 + gc + si - pos, dir); });
    var activeDot = dotEls[dotKey(pos)];
    if (boardRailNav) boardRailNav.reveal(activeDot);
    away(rail && narrow && pos >= 0);
    homeWheel(rail && narrow);
    if (window.WsGalPreview && window.WsGalPreview.sync) window.WsGalPreview.sync();
    cvPaintStrip(); viewFlush();
  }
