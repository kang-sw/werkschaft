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
  function loadSysActive() {
    var v = opt && opt.load ? opt.load(BGAL_SYS_KEY) : null;
    return G.sysIndex(v) >= 0 ? v : null;
  }
  function saveSysActive(id) {
    if (opt && opt.save) opt.save(BGAL_SYS_KEY, G.sysIndex(id) >= 0 ? id : null);
  }
  function curPos() {
    var narrow = !!(lay && lay.narrow), gc = globalCount();
    var gi = globalActive ? globalIndex(globalActive) : -1;
    return G.position(gal, narrow, narrow ? sysActive : (sysActive || storedSys || G.DEFAULT_SYS), gc, gi);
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
  function closeBoardRefs(refs) {
    if (!gal || !refs || !refs.length) return;
    var moved = [], undocked = false;
    refs.forEach(function (r) {
      var c = cards.filter(function (x) { return refOf(x) === r; })[0];
      if (c && !c.disposed) c.close();
      else if (G.pageOf(gal, r) >= 0) {
        var u = unitForRef(r);
        if (u) moved.push(u);
        gal = G.undock(gal, r);
        undocked = true;
      }
    });
    if (undocked) galSet(gal, moved);
  }
  function closeBoardPageDot(pageId, opener) {
    var i = gal ? G.pageIndex(gal, pageId) : -1;
    if (i < 0) return;
    var refs = G.leaves(gal.pages[i].root);
    closePageWithConfirm(refs, opener, function () { closeBoardRefs(refs); }, closeBoardRefs);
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
    topKeys.forEach(function (k, i) {
      var p = narrow ? i - 1 : i, b = dotEls[k], isPage = k !== "main" && k !== G.PLUS, wrap = isPage ? dotWrapEls[k] : null, label;
      if (!b) {
        b = dotEls[k] = mk("button", "gal-dot");
        b.type = "button";
        if (isPage) {
          wrap = dotWrapEls[k] = mk("span", "gal-dot-wrap");
          var close = ibtn("gal-dot-close", "x", wsT("js.card.close"));
          close.addEventListener("pointerdown", function (e) { e.stopPropagation(); });
          close.addEventListener("click", function (e) {
            e.stopPropagation();
            if (window.WsGalPreview && window.WsGalPreview.hide) window.WsGalPreview.hide();
            closeBoardPageDot(k, close);
          });
          wrap.appendChild(b);
          wrap.appendChild(close);
        }
      }
      seen[k] = true;
      b.className = "gal-dot" + (k === "main" ? " main" : k === G.PLUS ? " empty" : " page") + (p === pos ? " active" : "");
      b.setAttribute("data-pos", String(p));
      b.removeAttribute("data-sys");
      if (isPage) b.setAttribute("data-page-id", k); else b.removeAttribute("data-page-id");
      if (k === "main") { b.removeAttribute("data-count"); b.textContent = "⌂"; label = wsT("tab.board"); }
      else if (k === G.PLUS) { b.removeAttribute("data-count"); b.textContent = "+"; label = wsT("js.pins.drop"); }
      else {
        var refs = G.leaves(gal.pages[p].root);
        pageCapsule(b, refs);
        label = (p + 1) + ": " + refs.map(refName).join(" + ");
      }
      if (window.WsGalPreview) b.removeAttribute("title");
      else b.title = label;
      b.setAttribute("aria-label", label);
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
    galEl.hidden = !shown && !doc.documentElement.hasAttribute("data-overview-preview");
    railEl.hidden = !rail;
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
    cvPaintStrip();
  }
  // away stands the narrow view's Main Board (Page 0) off the view while a
  // docked page shows over it, as slide does an inactive page: the root's
  // data-gal-away translates the board column's content out of the
  // column's clip (the stylesheet), so intersection observers see the
  // board out of view (viewed topics, terminals) while its DOM and scroll
  // offset stay as they were; it takes no focus (inert).
  function away(on) {
    var r = doc.documentElement;
    if (on === r.hasAttribute("data-gal-away")) return;
    if (on) r.setAttribute("data-gal-away", ""); else r.removeAttribute("data-gal-away");
    if (board) board.inert = on;
    // Return upward from Pinned Page 1 lands back on the last Hero Panel.
    if (!on && window.WsBoardAnchor && window.WsBoardAnchor.restore) window.WsBoardAnchor.restore();
  }
  // slide stands a page off positions from the one shown: an inactive page
  // stays mounted, translated out of the clipped viewport (the stylesheet's
  // --gal-off), so intersection observers see it out of view and its frames
  // keep their documents; it takes no focus (inert). The page that comes
  // into view jumps there, or settles from the flip's overshoot.
  function slide(el, off, dir) {
    if (!el) return;
    if (off) {
      el.removeAttribute("data-active");
      el.style.setProperty("--gal-off", String(off));
      el.setAttribute("aria-hidden", "true");
      el.inert = true;
      return;
    }
    var was = el.hasAttribute("data-active");
    el.setAttribute("data-active", "");
    el.style.removeProperty("--gal-off");
    el.removeAttribute("aria-hidden");
    el.inert = false;
    if (was) return;
    if (!dir || calm()) { el.style.transform = ""; return; }
    el.style.transition = "none";
    el.style.transform = dir && !calm() ? "translateY(" + dir * G.C.OVERSHOOT_PX + "px)" : "";
    void el.offsetWidth;
    el.style.transition = "";
    el.style.transform = "";
  }
  // galSet takes a new model: the units' pin orders follow it, and moved
  // (the unit whose place changed, if any) moves; the record is saved. A
  // card whose docking changed tells its kind (a preview's transient state
  // ends).
  function galSet(g, moved) {
    var was = cards.map(docked), leftConvo = false;
    (Array.isArray(moved) ? moved : [moved]).forEach(function (u) { if (cvLeave(u)) leftConvo = true; });
    gal = g;
    if (gal.active !== null) {
      sysActive = null;
      globalActive = null;
      saveGlobalActive(null);
      userNavigatedGlobal = true;
    }
    var list = cards.slice();
    sync();
    list.forEach(function (c) { c.paint(); });
    arrange(moved || null);
    persist();
    list.forEach(function (c, i) { if (was[i] !== docked(c) && c.k.pinned && cards.indexOf(c) >= 0) c.k.pinned(c); });
    if (leftConvo) cvNotify();
    notifyGalChange("model");
  }
  // show switches the gallery to position pos (WsGallery.position: -1 the
  // narrow view's Main Board, then user pages, +, then fixed system pages),
  // animated by dir.
  function show(pos, dir) {
    var narrow = !!(lay && lay.narrow), gc = globalCount();
    var min = narrow ? -1 : 0, max = G.maxPos(gal, gc);
    pos = Math.max(min, Math.min(max, pos));
    var cur = curPos();
    if (pos === cur) return false;
    userNavigatedGlobal = true;
    var nextGi = G.globalAt(gal, pos, gc);
    var nextGlobal = nextGi >= 0 ? globalPanels[nextGi].id : null;
    var nextSys = G.sysAt(gal, pos, gc);
    var g = G.activate(gal, pos, narrow, gc);
    if (window.WsGalPreview && window.WsGalPreview.hide) window.WsGalPreview.hide();
    gal = g;
    globalActive = nextGlobal;
    saveGlobalActive(nextGlobal);
    sysActive = nextSys;
    if (nextSys) {
      storedSys = nextSys;
      saveSysActive(nextSys);
    }
    if (pullEl) { pullOff(); gate.clear(); }
    paintGallery(dir === undefined ? (pos > cur ? 1 : -1) : dir);
    if (nextGlobal) onGlobalActivated(nextGlobal);
    persist();
    notifyGalChange("show");
    return true;
  }
  function showSys(id) {
    if (!gal || !galEl) return false;
    var pos = G.sysPos(gal, id, globalCount());
    if (pos < 0) return false;
    if (pos === curPos()) { notifyGalChange("show"); return true; }
    return show(pos, 0);
  }
  function step(d) { show(curPos() + d, d); }
  // activate shows the page a node stands on (in the narrow view a node on
  // the Main Board shows Page 0) and tells whether it switched; a caller
  // scrolls the node into view after it.
  function activate(node) {
    if (cvPages && node && cvPages.contains(node)) return cvReveal(node.closest("[data-cv-tab]").getAttribute("data-cv-tab"));
    if (!node || !board || !galEl || !node.closest) return false;
    var narrow = !!(lay && lay.narrow), pane = node.closest(".gal-pane[data-ref]"), want;
    if (pane && galEl.contains(pane)) {
      want = G.pageOf(gal, pane.getAttribute("data-ref"));
      if (want < 0) return false;
    } else if (narrow && board.contains(node)) want = -1;
    else return false;
    return want !== curPos() && show(want, 0);
  }
  // buildGalleryEl builds the gallery's element in host: the width handle,
  // the rail and the viewport with its + and system pages; the rail navigates
  // (a dot's click or Enter, a wheel tick, the empty rail above or below the
  // dots, a vertical press-drag) and a dragged page dot reorders user pages.
  function buildGalleryEl(host) {
    galEl = mk("aside", "bgal");
    galEl.id = "bgal";
    galEl.setAttribute("aria-label", wsT("js.pins.title"));
    galEl.hidden = true;
    railEl = mk("div", "gal-rail");
    railEl.setAttribute("role", "navigation");
    railEl.setAttribute("aria-label", wsT("js.pins.title"));
    var up = mk("div", "gal-rzone up", "▲"), down = mk("div", "gal-rzone down", "▼");
    [up, down].forEach(function (z) { z.setAttribute("aria-hidden", "true"); });
    dotsEl = mk("div", "gal-dots");
    [up, dotsEl, down].forEach(function (n) { railEl.appendChild(n); });
    viewEl = mk("div", "gal-viewport");
    plusEl = mk("div", "gal-page gal-plus", wsT("js.pins.drop"));
    plusEl.setAttribute("data-page", G.PLUS);
    viewEl.appendChild(plusEl);
    // The quick-launch cards run the toolbar's own creation flows and pin
    // the card they make; the page keeps its drop hint without the module.
    if (window.WsGalLaunch) {
      launchUI = window.WsGalLaunch.attach(buildLaunchOptions());
    }
    buildSysPages();
    galEl.appendChild(railEl);
    galEl.appendChild(viewEl);
    edgeHandle();
    host.appendChild(galEl);
    dotsEl.addEventListener("click", function (e) {
      if (e.target.closest && e.target.closest(".gal-dot-close")) return;
      var b = e.target.closest && e.target.closest(".gal-dot");
      if (b && !railMoved) show(+b.getAttribute("data-pos"));
    });
    up.addEventListener("click", function () { if (!railMoved) step(-1); });
    down.addEventListener("click", function () { if (!railMoved) step(1); });
    boardRailNav = createStripNav({
      axis: "vertical", railEl: railEl, scrollEl: dotsEl, lineClass: "gal-rail-drop-line",
      isBlocked: function () { return overviewOn || !gal || !galEl || galEl.hidden || !!(dg && dg.on) || !!(rg && rg.on); },
      isWheelBlocked: function () { return overviewOn || !gal || !galEl || galEl.hidden || !!(rg && rg.on); },
      canReveal: function () { return !!(lay && lay.rail && galEl && !galEl.hidden) && !(dg && dg.on) && !(rg && rg.on); },
      hidePreview: function () { if (window.WsGalPreview && window.WsGalPreview.hide) window.WsGalPreview.hide(); },
      getSlots: boardRailSlots,
      getActiveIndex: function (slots) { return slots.indexOf(curPos()); },
      matchDot: function (t) { var b = t.closest(".gal-dot"); return b && dotsEl.contains(b) ? b : null; },
      getDotIndex: function (slots, dot) { return slots.indexOf(+dot.getAttribute("data-pos")); },
      getDotEl: function (p) { return dotEls[dotKey(p)] || null; },
      onActivate: function (p, dir) { show(p, dir); },
      onEnter: function (dot) { show(+dot.getAttribute("data-pos"), 0); }
    });
    boardRailNav.bind();
    viewEl.addEventListener("wheel", function (e) { gateWheel(e, false); }, { passive: false });
    railEl.addEventListener("pointerdown", function (e) {
      if (rg || dg || (e.button !== undefined && e.button !== 0)) return;
      if (e.target.closest && e.target.closest(".gal-dot-close")) return;
      var b = e.target.closest && e.target.closest(".gal-dot"), p = b ? +b.getAttribute("data-pos") : NaN;
      var gid = b ? b.getAttribute("data-global") : null;
      if (gid) {
        if (globalWritable) globalDotPress(e, b, gid);
        return;
      }
      if (b && !gid && !b.classList.contains("sys") && p >= 0 && p < gal.pages.length) {
        boardDotPress(e, b, gal.pages[p].id);
        return;
      }
      rg = { id: e.pointerId, x0: e.clientX, y0: e.clientY, from: curPos(), on: false,
        onDot: !!b };
    });
    if (window.WsGalPreview && window.WsGalPreview.attach) {
      window.WsGalPreview.attach({
        railEl: railEl,
        dotsEl: dotsEl,
        t: wsT,
        isOverview: function () { return overviewOn; },
        isDragging: function () { return !!(dg && dg.on); },
        getState: function () {
          var narrow = !!(lay && lay.narrow);
          return { gal: gal, narrow: narrow, pos: curPos() };
        },
        getSysInfo: function (id) { return SYS_META[id] || null; },
        getGlobalInfo: function (id) {
          var p = globalById(id);
          return p ? { id: p.id, kind: p.kind, title: globalPanelTitle(p), sub: globalPanelSub(p), iconHref: "#l-" + globalIconName(p.kind) } : null;
        },
        getLeafInfo: function (ref) {
          var icon = pageIcon(ref);
          if (ref.slice(0, 2) === "t:") {
            var name = ref.slice(2), topic = topics[name], el = topic && topic.el;
            var tnEl = el && el.querySelector && el.querySelector(":scope > .tophead > .tbar .tname");
            var title = (tnEl && tnEl.textContent ? tnEl.textContent.trim() : "") || name;
            var rtextEl = el && el.querySelector && el.querySelector(":scope > .tophead > .tsub .trecap .rtext");
            var subEl = rtextEl || (el && el.querySelector && el.querySelector(":scope > .tophead > .tsub"));
            var askChip = el && el.querySelector && el.querySelector(":scope > .tophead > .tbar > .chip.policy");
            var okChip = el && el.querySelector && el.querySelector(":scope > .tophead > .tbar > .chip.ok");
            var asksCount = askChip && !askChip.hidden ? askChip.getAttribute("data-status-count") || "" : "";
            var asks = el ? (askChip ? !!(asksCount || (okChip && !okChip.hidden)) : (el.hasAttribute("data-open-asks") ? el.getAttribute("data-open-asks") === "true" : false)) : false;
            var closed = !!(el && el.classList.contains("closed"));
            var rawState = el ? (el.getAttribute("data-state") || "") : "";
            var state = closed ? "closed" : rawState;
            var stateMap = {
              implementing: ["impl", "js.wb.state.implementing"],
              researching: ["research", "js.wb.state.researching"],
              discussing: ["discuss", "js.wb.state.discussing"],
              waiting: ["wait", "js.wb.state.waiting"],
              "awaiting-confirmation": ["confirm", "js.wb.state.awaiting-confirmation"],
              closed: ["closed", "js.board.filter.closed"]
            };
            var sm = stateMap[state];
            var stateCode = sm ? sm[0] : "";
            var stateLabel = "";
            if (sm) {
              var tr = wsT(sm[1]);
              stateLabel = tr && tr !== sm[1] ? tr : (state === "closed" ? "Closed" : state);
            }
            return {
              title: title,
              iconHref: icon.href,
              iconState: icon.state,
              state: state,
              stateCode: stateCode,
              stateLabel: stateLabel,
              sub: subEl && subEl.textContent ? subEl.textContent.trim() : "",
              asks: asks,
              asksCount: asksCount,
              closed: closed,
              kind: "topic"
            };
          }
          var c = cards.filter(function (x) { return "c:" + x.id === ref; })[0];
          var rawFolded = c && c.k && typeof c.k.folded === "function" ? c.k.folded(c) : "";
          var folded = String(rawFolded && typeof rawFolded === "object" && "textContent" in rawFolded ? rawFolded.textContent : (rawFolded || "")).trim();
          if (!folded && c && c.sub && c.sub.textContent) folded = c.sub.textContent.trim();
          var badge = c && c.badge && c.badge.textContent ? c.badge.textContent.trim() : "";
          return {
            title: refName(ref),
            iconHref: icon.href,
            iconState: icon.state,
            state: "card",
            stateCode: "card",
            stateLabel: badge,
            sub: folded,
            asks: false,
            closed: false,
            kind: c ? c.kind : "card"
          };
        }
      });
    }
  }
  // verticalReorderSlot finds the target index and rail-relative insertion line
  // for a dragged vertical dot over items (elements in order, from is the
  // dragged index). Exact centers of earlier/later dots always advance past
  // them so dragging dot 0 to center(dot 1) or dot 1 to center(dot 0) swaps cleanly.
  function verticalReorderSlot(items, from, y) {
    var rr = rectOf(railEl);
    if (!rr || !items.length) return null;
    var idx = items.length, lineY = rr.top + 8;
    for (var i = 0; i < items.length; i++) {
      var r = rectOf(items[i]);
      if (!r) continue;
      var mid = r.top + r.height / 2;
      if (i < from ? y <= mid + 1 : i > from ? y < mid - 1 : y < mid) {
        idx = i;
        lineY = r.top - 3;
        break;
      }
      lineY = r.bottom + 3;
    }
    if (idx === from || idx === from + 1) return null;
    return { idx: idx > from ? idx - 1 : idx, line: Math.max(4, Math.min(rr.height - 6, lineY - rr.top)) };
  }
  function boardRailDrop(x, y, d) {
    if (!d.pageDrag || d.pageDrag.zone !== "board" || !inRail(x, y)) return undefined;
    var hit = dotAt(x, y);
    if (hit && !hit.mirror && hit.el && hit.el.classList.contains("main") && hit.pos < 0) return { gal: "home", light: hit.el };
    if (hit && !hit.mirror && hit.el && hit.el.classList.contains("global")) return d.globalOk ? { gal: "global", light: globalGroupEl } : null;
    if (globalDropHit(x, y)) return d.globalOk ? { gal: "global", light: globalGroupEl } : null;
    if (hit && !hit.mirror && hit.el && hit.el.classList.contains("sys")) return null;
    var nodes = gal.pages.map(function (pg) { return dotWrapEls[pg.id] || dotEls[pg.id]; }).filter(Boolean);
    var slot = verticalReorderSlot(nodes, d.pageDrag.pagePos, y);
    return slot ? { gal: "movePage", from: d.pageDrag.pagePos, to: slot.idx, railLine: slot.line } : null;
  }
  // A press on the empty rail pans (RAIL_PAN px per page). Page dots use
  // dragFrom for whole-page moves across either gallery.
  var RAIL_PAN = 36;
  function railMove(e) {
    var r = rg;
    if (!r || e.pointerId !== r.id) return;
    if (!r.on) {
      if (Math.abs(e.clientX - r.x0) <= SLOP && Math.abs(e.clientY - r.y0) <= SLOP) return;
      if (r.onDot) { rg = null; return; }
      r.on = true;
      railMoved = true;
    }
    if (e.preventDefault) e.preventDefault();
    var narrow = !!(lay && lay.narrow);
    var next = Math.max(narrow ? -1 : 0, Math.min(G.maxPos(gal, globalCount()), r.from + Math.round((e.clientY - r.y0) / RAIL_PAN)));
    if (next !== curPos()) show(next);
  }
  function railEnd(e) {
    var r = rg;
    if (!r || (e && e.pointerId !== r.id)) return;
    rg = null;
    if (!r.on) return;
    galEl.removeAttribute("data-dotdrag");
    if (boardRailNav) boardRailNav.setDropLine(null);
    markDrop(null);
    setTimeout(function () { railMoved = false; }, 0);
  }
  // dotAt is the rail dot at (x, y): {pos, el}, or null; one column, the
  // strip's mirror of it (cvMirrorAt, {mirror}).
  function dotAt(x, y) {
    var hit = cvMirrorAt(x, y);
    if (hit || !galEl || galEl.hidden || !railEl || railEl.hidden) return hit;
    Array.prototype.some.call(dotsEl.querySelectorAll(".gal-dot"), function (b) {
      if (!inside(rectOf(b), x, y)) return false;
      hit = { pos: +b.getAttribute("data-pos"), el: b };
      return true;
    });
    return hit;
  }
  // markDrop lights the one drop target a drag would land on.
  var lit = null;
  function markDrop(el) {
    if (lit === el) return;
    if (lit) lit.classList.remove("drop");
    lit = el || null;
    if (lit) lit.classList.add("drop");
  }
  function clock() { return window.performance && window.performance.now ? window.performance.now() : Date.now(); }
  // dotKey is the key of the rail dot (dotEls) for position p.
  function dotKey(p) {
    var n = gal.pages.length, gc = globalCount();
    if (p < 0) return "main";
    if (p < n) return gal.pages[p].id;
    if (p === n) return G.PLUS;
    var gi = G.globalAt(gal, p, gc);
    if (gi >= 0) return "global:" + globalPanels[gi].id;
    var sys = G.sysAt(gal, p, gc);
    return sys ? "sys:" + sys : G.PLUS;
  }

