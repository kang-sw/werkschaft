  // --- building the pane ---------------------------------------------------------
  function build() {
    el.textContent = "";
    el.setAttribute("data-fm", mode);
    el.classList.toggle("fpicker", directoriesOnly);
    var bar = ui.bar = mk("div", "fbar");
    ui.tabs = mk("div", "ftabs"); ui.tabs.setAttribute("role", "tablist");
    ui.tabs.setAttribute("aria-label", wsT("js.files.tabs")); bar.appendChild(ui.tabs);
    var ctl = mk("div", "fbar-ctl"); bar.appendChild(ctl);
    ctl.appendChild(mk("span", "fbar-sep"));
    ui.back = iconBtn("chevron-right", wsT("js.files.back")); ui.back.classList.add("fback");
    ui.forward = iconBtn("chevron-right", wsT("js.files.forward")); ui.forward.classList.add("fforward");
    ui.back.addEventListener("click", function () { traverseHistory(-1); });
    ui.forward.addEventListener("click", function () { traverseHistory(1); });
    ctl.appendChild(ui.back); ctl.appendChild(ui.forward);
    ui.up = iconBtn("chevron-up", wsT("js.files.up")); ui.up.addEventListener("click", up);
    ctl.appendChild(ui.up);
    ui.home = iconBtn("house", wsT("js.files.home")); ui.home.classList.add("fhome");
    ui.home.addEventListener("click", home);
    ctl.appendChild(ui.home);
    ui.location = mk("div", "flocation");
    ui.rootBtn = mk("button", "fcrumb fcrumb-root fchange-root"); ui.rootBtn.type = "button";
    ui.rootBtn.setAttribute("aria-label", wsT("js.files.root.change"));
    ui.crumbRoot = mk("span", "froot"); ui.rootBtn.appendChild(ui.crumbRoot);
    var down = mk("span", "fi"); down.innerHTML = licon("chevron-down"); ui.rootBtn.appendChild(down);
    ui.root = ui.crumbRoot;
    if (h.rootSlot) { ui.root = mk("span", "froot"); h.rootSlot.appendChild(ui.root); }
    ui.location.appendChild(ui.rootBtn);
    ui.crumbs = mk("span", "fcrumb-trail"); ui.crumbs.tabIndex = 0;
    ui.crumbs.title = wsT("js.files.path"); ui.crumbs.setAttribute("aria-label", wsT("js.files.path"));
    ui.crumbs.addEventListener("click", function (e) { if (!e.target.closest(".fcrumb")) editPath(); });
    ui.crumbs.addEventListener("keydown", function (e) { if (e.target === ui.crumbs && e.key === "Enter") { e.preventDefault(); editPath(); } });
    ui.location.appendChild(ui.crumbs);
    ui.path = mk("input", "fpin fpath"); ui.path.type = "text"; ui.path.hidden = true; ui.path.spellcheck = false;
    ui.path.setAttribute("aria-label", wsT("js.files.path")); ui.path.setAttribute("autocomplete", "off");
    ui.path.addEventListener("keydown", function (e) {
      if (e.key !== "Enter" && e.key !== "Escape") return;
      e.preventDefault(); e.stopPropagation();
      var path = ui.path.value;
      closePath(true);
      if (e.key === "Enter") navigate(path, null, null, { typed: true });
    });
    ui.path.addEventListener("blur", function () { closePath(false); });
    ui.location.appendChild(ui.path); ctl.appendChild(ui.location);
    var head = mk("div", "fhd");
    ui.collapse = iconBtn("chevrons-down-up", wsT("js.files.collapse"));
    ui.refresh = iconBtn("refresh-cw", wsT("js.files.refresh"));
    ui.viewBtn = iconBtn("sliders-horizontal", wsT("js.files.view"));
    [ui.rootBtn, ui.viewBtn].forEach(function (b) { b.setAttribute("aria-haspopup", "dialog"); b.setAttribute("aria-expanded", "false"); });
    [ui.collapse, ui.refresh, ui.viewBtn].forEach(function (b) { head.appendChild(b); });
    ui.openCard = iconBtn("external-link", wsT("js.files.open.card"));
    ui.openCard.classList.add("fopen-card");
    ui.openCard.hidden = directoriesOnly;
    ui.viewBtn.hidden = directoriesOnly;
    ui.openCard.addEventListener("click", function () { if (h.openCard) h.openCard(location()); else openCard(location()); });
    head.appendChild(ui.openCard);
    ui.newFolder = iconBtn("folder-plus", wsT("js.files.mkdir"));
    ui.newFolder.innerHTML = '<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M20 20H4a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h5l2 2h9a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2Z"/><path d="M12 10v6m-3-3h6"/></svg>';
    ui.newFolder.classList.add("fnew-folder");
    ui.newFolder.addEventListener("click", beginFolder);

    if (directoriesOnly && h.roots) {
      ui.roots = mk("select", "froot-choices");
      ui.roots.setAttribute("aria-label", wsT("js.files.root.label"));
      ui.roots.addEventListener("change", function () { applyRoot(ui.roots.value); });
      ctl.appendChild(ui.roots);
    }
    ctl.appendChild(head); el.appendChild(bar);

    ui.mkdir = mk("form", "fmkdir"); ui.mkdir.hidden = true;
    ui.mkdirName = mk("input", "fpin"); ui.mkdirName.type = "text";
    ui.mkdirName.autocomplete = "off"; ui.mkdirName.spellcheck = false;
    ui.mkdirName.placeholder = wsT("js.files.mkdir.name");
    ui.mkdirName.setAttribute("aria-label", wsT("js.files.mkdir.name"));
    ui.mkdirSubmit = mk("button", "btn pr", wsT("js.files.mkdir.create")); ui.mkdirSubmit.type = "submit";
    var cancelFolder = mk("button", "btn", wsT("js.files.mkdir.cancel")); cancelFolder.type = "button";
    cancelFolder.addEventListener("click", function () { closeFolder(true); });
    ui.mkdirError = mk("span", "fmkdir-error"); ui.mkdirError.setAttribute("role", "alert");
    [ui.mkdirName, ui.mkdirSubmit, cancelFolder, ui.mkdirError].forEach(function (n) { ui.mkdir.appendChild(n); });
    ui.mkdir.addEventListener("submit", function (e) { e.preventDefault(); submitFolder(); });
    ui.mkdirName.addEventListener("keydown", function (e) {
      if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); closeFolder(true); }
      if (e.key === "Enter") e.stopPropagation();
    });
    el.appendChild(ui.mkdir);

    var searchRow = mk("div", "fsrow"), row = mk("div", "fsr");
    var seg = mk("div", "fseg");
    seg.setAttribute("role", "group");
    seg.setAttribute("aria-label", wsT("js.files.mode"));
    ui.mName = mk("button", "", wsT("js.files.mode.name"));
    ui.mText = mk("button", "", wsT("js.files.mode.content"));
    [ui.mName, ui.mText].forEach(function (b) { b.type = "button"; seg.appendChild(b); });
    row.appendChild(seg);

    row.hidden = directoriesOnly;
    var si = mk("span", "fi");
    si.innerHTML = licon("search");
    row.appendChild(si);
    ui.q = mk("input", "fq");
    ui.q.type = "text";
    ui.q.spellcheck = false;
    ui.q.setAttribute("autocomplete", "off");
    row.appendChild(ui.q);
    var opts = ui.opts = mk("span", "fopts");
    ui.caseBtn = iconBtn("case-sensitive", wsT("js.files.case"));
    ui.regexBtn = iconBtn("regex", wsT("js.files.regex"));
    [ui.caseBtn, ui.regexBtn].forEach(function (b) { b.setAttribute("aria-pressed", "false"); opts.appendChild(b); });
    row.appendChild(opts);
    searchRow.appendChild(row);

    ui.tree = mk("div", "flist ftree");
    ui.treeHead = mk("div", "ftree-head", wsT("js.files.folders"));
    ui.treeHead.setAttribute("role", "presentation");
    ui.tree.appendChild(ui.treeHead);
    ui.tree.setAttribute("role", "tree");
    ui.tree.setAttribute("aria-label", wsT("js.files.tree"));
    ui.hits = mk("div", "flist fhits");
    ui.hits.setAttribute("role", "listbox");
    ui.hits.setAttribute("aria-label", wsT("js.files.results"));
    ui.hits.hidden = true;
    var modes = mk("div", "fview-modes"); ui.modes = [];
    modes.setAttribute("role", "group"); modes.setAttribute("aria-label", wsT("js.files.view"));
    var modeIcons = ["rows-3", "list", "layout-grid", "images", "columns-3"];
    viewModes.forEach(function (value) {
      var labels = [wsT("js.files.view.details"), wsT("js.files.view.list"), wsT("js.files.view.icon"), wsT("js.files.view.gallery"), wsT("js.files.view.column")];
      var label = labels[viewModes.indexOf(value)], b = iconBtn(modeIcons[viewModes.indexOf(value)], label);
      b.addEventListener("click", function () { viewMode = value; if (value === "column") resetSelection(sel); renderDirectory(); persistTabs(); notify("selection"); });
      modes.appendChild(b); ui.modes.push(b);
    }); searchRow.appendChild(modes); searchRow.appendChild(ui.newFolder); el.appendChild(searchRow);
    ui.workspace = mk("div", "fworkspace");
    ui.directory = mk("div", "fdirectory"); ui.directory.setAttribute("role", "listbox"); ui.directory.tabIndex = 0;
    ui.directory.setAttribute("aria-label", wsT("js.files.directory"));
    ui.workspace.appendChild(ui.tree); ui.workspace.appendChild(ui.directory);
    el.appendChild(ui.workspace); el.appendChild(ui.hits);
    var footer = mk("div", "ffooter");
    ui.selected = mk("span", "fselection"); footer.appendChild(ui.selected);
    ui.cap = mk("span", "fcap"); ui.cap.hidden = true;
    ui.cap.innerHTML = licon("info"); ui.cap.appendChild(mk("span", "", wsT("js.files.cap.pill", capCount())));
    ui.cap.title = wsT("js.files.cap.tip", capCount()); footer.appendChild(ui.cap);
    ui.attachment = mk("div", "fattachment"); footer.appendChild(ui.attachment); el.appendChild(footer);

    ui.viewPop = mk("div", "fpop");
    ui.viewPop.setAttribute("role", "dialog");
    ui.viewPop.setAttribute("aria-label", wsT("js.files.view"));
    ui.viewPop.hidden = true;
    ui.viewPop.appendChild(mk("div", "lb", wsT("js.files.view")));
    function opt(text) {
      var l = mk("label", "opt"), c = mk("input");
      c.type = "checkbox";
      l.appendChild(c);
      l.appendChild(doc.createTextNode(text));
      ui.viewPop.appendChild(l);
      return c;
    }
    ui.vIgn = opt(wsT("js.files.view.ign"));
    ui.vDot = opt(wsT("js.files.view.dot"));
    ui.vIgn.checked = view.ign;
    ui.vDot.checked = view.dot;
    ui.viewPop.classList.add("fview-pop");
    // The sort and grouping controls are buttons, drawn again by paintViewPop.
    ui.viewArrange = mk("div", "farrange"); ui.viewPop.appendChild(ui.viewArrange);
    el.appendChild(ui.viewPop);

    ui.rootPop = mk("div", "fpop froot-pop");
    ui.rootPop.setAttribute("role", "dialog");
    ui.rootPop.setAttribute("aria-label", wsT("js.files.root.label"));
    ui.rootPop.hidden = true;
    var rootLabel = mk("div", "lb"); rootLabel.innerHTML = licon("folder-input");
    rootLabel.appendChild(mk("span", "", wsT("js.files.root.label"))); ui.rootPop.appendChild(rootLabel);
    ui.rCurrent = mk("div", "froot-current");
    ui.rCurrent.hidden = true;
    ui.rootPop.appendChild(ui.rCurrent);
    ui.rFilter = mk("input", "froot-filter");
    ui.rFilter.type = "text"; ui.rFilter.spellcheck = false;
    ui.rFilter.setAttribute("autocomplete", "off");
    ui.rFilter.placeholder = wsT("js.files.root.filter");
    ui.rFilter.setAttribute("aria-label", ui.rFilter.placeholder);
    ui.rootPop.appendChild(ui.rFilter);
    ui.rChoices = mk("div", "froot-list");
    ui.rChoices.hidden = true;
    ui.rChoices.setAttribute("role", "group");
    ui.rChoices.setAttribute("aria-label", wsT("js.files.root.label"));
    ui.rootPop.appendChild(ui.rChoices);
    ui.rIn = mk("input", "fpin");
    ui.rIn.type = "text";
    ui.rIn.spellcheck = false;
    ui.rIn.setAttribute("autocomplete", "off");
    ui.rIn.placeholder = wsT("js.files.root.placeholder");
    ui.rIn.setAttribute("aria-label", wsT("js.files.root.placeholder"));
    ui.rootPop.appendChild(ui.rIn);
    ui.rErr = mk("div", "ferr");
    ui.rErr.setAttribute("role", "alert");
    ui.rootPop.appendChild(ui.rErr);
    var go = mk("div", "fgo");
    ui.rHome = mk("button", "btn", wsT("js.files.root.session"));
    ui.rApply = mk("button", "btn pr", wsT("js.files.root.apply"));
    [ui.rHome, ui.rApply].forEach(function (b) { b.type = "button"; go.appendChild(b); });
    ui.rootPop.appendChild(go);
    el.appendChild(ui.rootPop);
  }

  // A listing stops at this many entries (more: true), so sorting and
  // grouping cover those alone.
  var LIST_CAP = 2000;
  function capCount() { return LIST_CAP.toLocaleString(uiLocale()); }
  function sortLabel() {
    return sortCol ? columnLabel(sortCol) + (sortDir === "asc" ? " ▲" : " ▼") : wsT("js.files.sort.none");
  }
  // paintViewPop draws the View popover's sort and grouping sections for the
  // current view, keeping the focus on the same control.
  function paintViewPop() {
    var box = ui.viewArrange;
    if (!box) return;
    var a = doc.activeElement, keep = null;
    if (a && box.contains(a)) ["data-sort-by", "data-sort-dir", "data-name-dir", "data-group-by"].some(function (k) {
      if (a.hasAttribute(k)) { keep = "[" + k + '="' + a.getAttribute(k) + '"]'; return true; }
      return false;
    });
    var details = viewMode === "details", SG = sortGroup(), listing = lists[dir];
    function seg(items, current, attr, off) {
      var s = mk("div", "fseg"); s.setAttribute("role", "group");
      items.forEach(function (it) {
        var b = mk("button", "", it[1]);
        b.type = "button"; b.setAttribute(attr, it[0]); b.setAttribute("aria-pressed", String(current === it[0]));
        b.disabled = !!off; s.appendChild(b);
      });
      return s;
    }
    function hint(lead, bold, tail) {
      var d = mk("div", "fhint", lead);
      if (bold != null) { d.appendChild(doc.createTextNode(" ")); d.appendChild(mk("b", "", bold)); }
      if (tail) d.appendChild(doc.createTextNode(" · " + tail));
      return d;
    }
    var dirs = [["asc", wsT("js.files.sort.asc") + " ↑"], ["desc", wsT("js.files.sort.desc") + " ↓"]];
    box.textContent = "";
    box.appendChild(mk("div", "fsep"));
    var sort = mk("div", "fsec"); sort.setAttribute("data-sec", "sort");
    sort.appendChild(mk("div", "lb", wsT(details ? "js.files.sort.title" : "js.files.sort.name_title")));
    if (details) {
      sort.appendChild(seg(SORT_COLUMNS.map(function (c) { return [c[0], wsT(c[1])]; }), sortCol, "data-sort-by", !SG));
      sort.appendChild(seg(dirs, sortDir, "data-sort-dir", !SG || !sortCol));
      sort.appendChild(hint(wsT("js.files.sort.current"), sortLabel(), wsT("js.files.sort.hint")));
    } else {
      sort.appendChild(seg(dirs, nonDetailsDir, "data-name-dir", !SG));
      sort.appendChild(hint(wsT("js.files.sort.name_hint"), sortLabel()));
    }
    box.appendChild(sort);
    box.appendChild(mk("div", "fsep"));
    var group = mk("div", "fsec"); group.setAttribute("data-sec", "group"); group.setAttribute("data-off", String(!details));
    group.appendChild(mk("div", "lb", wsT("js.files.groupby.title")));
    group.appendChild(seg([["none", wsT("js.files.groupby.none")], ["date", wsT("js.files.groupby.date")]], groupBy, "data-group-by", !details || !SG));
    if (!details) group.appendChild(mk("div", "fhint", wsT("js.files.groupby.details_only")));
    box.appendChild(group);
    if (listing && listing.more) {
      var cap = mk("div", "fhint", wsT("js.files.cap.hint", capCount())); cap.setAttribute("data-cap", "");
      box.appendChild(cap);
    }
    var back = keep && box.querySelector(keep);
    if (back) back.focus({ preventScroll: true });
  }
  // arrangeClick applies a View popover sort or grouping button.
  function arrangeClick(e) {
    var b = e.target.closest && e.target.closest("button"), SG = sortGroup();
    if (!b || b.disabled || !SG) return;
    if (b.hasAttribute("data-sort-by")) {
      var col = b.getAttribute("data-sort-by");
      if (col !== sortCol) setDetailsSort(SG.normalizeSortSpec(col, SG.DEFAULT_SORT_DIR && SG.DEFAULT_SORT_DIR[col] || "asc"));
    } else if (b.hasAttribute("data-sort-dir")) setDetailsSort(SG.normalizeSortSpec(sortCol, b.getAttribute("data-sort-dir")));
    else if (b.hasAttribute("data-name-dir")) nonDetailsDir = b.getAttribute("data-name-dir") === "desc" ? "desc" : "asc";
    else if (b.hasAttribute("data-group-by")) groupBy = b.getAttribute("data-group-by") === "date" ? "date" : "none";
    else return;
    rearrange();
  }

  function wire() {
    ui.viewArrange.addEventListener("click", arrangeClick);
    ui.rootBtn.addEventListener("click", function () { togglePop(ui.rootPop, ui.rootBtn); });
    ui.viewBtn.addEventListener("click", function () { togglePop(ui.viewPop, ui.viewBtn); });
    ui.collapse.addEventListener("click", collapseAll);
    ui.refresh.addEventListener("click", refresh);
    ui.vIgn.addEventListener("change", function () { view.ign = ui.vIgn.checked; saveView(); render(); notify("selection"); });
    ui.vDot.addEventListener("change", function () { view.dot = ui.vDot.checked; saveView(); render(); notify("selection"); });
    ui.rApply.addEventListener("click", function () { if (ui.rIn.value.trim()) applyRoot(ui.rIn.value.trim()); });
    ui.rHome.addEventListener("click", function () { applyRoot(""); });
    ui.rIn.addEventListener("keydown", function (e) {
      if (e.key === "Enter") { e.preventDefault(); ui.rApply.click(); }
    });
    ui.rFilter.addEventListener("input", paintRootChoices);
    ui.rootPop.addEventListener("keydown", function (e) {
      if (e.target !== ui.rFilter && rootRows.indexOf(e.target) < 0) return;
      var index = rootRows.indexOf(e.target);
      if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        e.preventDefault();
        if (!rootRows.length) return;
        index = index < 0 ? (e.key === "ArrowDown" ? 0 : rootRows.length - 1) : (index + (e.key === "ArrowDown" ? 1 : -1) + rootRows.length) % rootRows.length;
        rootRows[index].focus(); rootRows[index].scrollIntoView({ block: "nearest" });
      } else if (e.key === "Enter") {
        e.preventDefault();
        var pick = index >= 0 ? rootRows[index] : ui.rFilter.value.trim() ? ui.rChoices.querySelector("button") : rootRows[0];
        if (pick) pick.click();
      }
    });
    [ui.viewPop, ui.rootPop].forEach(function (p) {
      p.addEventListener("keydown", function (e) {
        if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); closePop(true); }
      });
    });
    ui.mName.addEventListener("click", function () { setMode("name"); });
    ui.mText.addEventListener("click", function () { setMode("content"); });
    [[ui.caseBtn, function (v) { caseOn = v; }], [ui.regexBtn, function (v) { regexOn = v; }]].forEach(function (p) {
      p[0].addEventListener("click", function () {
        var v = p[0].getAttribute("aria-pressed") !== "true";
        p[0].setAttribute("aria-pressed", String(v));
        p[1](v);
        if (ui.q.value) search(true);
      });
    });
    ui.q.addEventListener("input", function () { search(false); });
    ui.q.addEventListener("keydown", function (e) {
      if (e.key === "Escape") {
        if (!ui.q.value) return;
        e.preventDefault();
        e.stopPropagation();
        clearSearch();
      } else if (e.key === "ArrowDown") {
        var first = ui.hits.hidden ? null : ui.hits.querySelector(".hit");
        if (first) { e.preventDefault(); first.focus(); }
      } else if (e.key === "Enter") {
        e.preventDefault();
        if (mode === "name" && !ctrl && !ui.hits.hidden && ui.hits.querySelector(".hit")) openHit(ui.hits.querySelector(".hit"), true);
        else search(true);
      }
    });

    // the tree: a click, the right click, and the keys
    ui.tree.addEventListener("click", function (e) {
      var d = e.target.closest && e.target.closest(".fr[data-path]");
      if (!d) return;
      var r = rowOf(d.getAttribute("data-path"));
      moveTo(r.path);
      activate(r);
    });
    ui.tree.addEventListener("dragstart", function (e) {
      var d = e.target.closest && e.target.closest(".fr[data-path]"), r = d && rowOf(d.getAttribute("data-path"));
      if (r && r.e) dragStart(e, r.path, r.e, true);
    });
    ui.tree.addEventListener("contextmenu", function (e) {
      var d = e.target.closest && e.target.closest(".fr[data-path]");
      if (!d) return;
      e.preventDefault();
      var r = rowOf(d.getAttribute("data-path"));
      moveTo(r.path);
      openMenu(r, e.clientX, e.clientY);
    });
    ui.tree.addEventListener("keydown", function (e) {
      var nav = navRows(), r = rowOf(cur), i = r ? nav.indexOf(r) : -1;
      if (!nav.length || e.altKey || e.ctrlKey || e.metaKey) return;
      if (e.key === "ContextMenu" || (e.key === "F10" && e.shiftKey)) {
        if (r) { e.preventDefault(); menuAtRow(r); }
        return;
      }
      if (e.shiftKey) return;
      var to = null;
      if (e.key === "ArrowDown") to = nav[Math.min(nav.length - 1, i + 1)];
      else if (e.key === "ArrowUp") to = nav[Math.max(0, i - 1)];
      else if (e.key === "Home") to = nav[0];
      else if (e.key === "End") to = nav[nav.length - 1];
      else if (e.key === "ArrowRight" && r) {
        if (opens(r.e) && !r.open) { e.preventDefault(); toggle(r.path); return; }
        if (r.open && nav[i + 1] && nav[i + 1].dir === r.path) to = nav[i + 1];
        else { e.preventDefault(); return; }
      } else if (e.key === "ArrowLeft" && r) {
        if (r.open) { e.preventDefault(); toggle(r.path); return; }
        to = rowOf(r.dir);
        if (!to) { e.preventDefault(); return; }
      } else if (e.key === "Enter" && r) {
        e.preventDefault();
        activate(r, true);
        return;
      } else return;
      e.preventDefault();
      if (to) moveTo(to.path);
    });
    ui.tree.addEventListener("scroll", function () { if (info && shows(ui.tree)) { treeTop = ui.tree.scrollTop; persistTabs(); } });
    ui.directory.addEventListener("pointerdown", startMarquee);
    listen(doc, "pointermove", moveMarquee);
    ["pointerup", "pointercancel"].forEach(function (type) {
      listen(doc, type, function (e) { if (marquee && e.pointerId === marquee.pointer) endMarquee(); });
    });
    ui.directory.addEventListener("click", function (e) {
      if (e.target.closest(".fentry, .fdetail-head, .fgroup-hd") || viewMode === "column" || directoriesOnly) return;
      if (skipEmptyClick) { skipEmptyClick = false; return; }
      if (!e.ctrlKey && !e.metaKey) clearSelection();
      ui.directory.focus({ preventScroll: true });
    });
    ui.directory.addEventListener("scroll", function () {
      if (!info || !lists[dir] || !shows(ui.directory)) return;
      if (viewMode === "column") columnLeft = ui.directory.scrollLeft;
      else contentTop = ui.directory.scrollTop;
      persistTabs();
    });
    ui.tree.addEventListener("auxclick", function (e) {
      var d = e.target.closest && e.target.closest(".fr[data-path]"), r = d && rowOf(d.getAttribute("data-path"));
      if (e.button === 1 && r && opens(r.e)) { e.preventDefault(); newTab({ root: rootAbs, dir: r.path, view: viewMode }, true); }
    });

    // the results: a click, and the keys
    ui.hits.addEventListener("click", function (e) {
      var d = e.target.closest && e.target.closest(".hit");
      if (d) openHit(d);
    });
    ui.hits.addEventListener("dblclick", function (e) {
      var d = e.target.closest && e.target.closest(".hit");
      if (d) openHit(d, true);
    });
    ui.hits.addEventListener("keydown", function (e) {
      var all = Array.prototype.slice.call(ui.hits.querySelectorAll(".hit")), i = all.indexOf(doc.activeElement);
      if (i < 0) return;
      if (e.key === "Enter") { e.preventDefault(); openHit(all[i], true); return; }
      if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); ui.q.focus(); return; }
      var j = e.key === "ArrowDown" ? Math.min(all.length - 1, i + 1) : e.key === "ArrowUp" ? i - 1 :
        e.key === "Home" ? 0 : e.key === "End" ? all.length - 1 : -2;
      if (j === -2) return;
      e.preventDefault();
      if (j < 0) ui.q.focus();
      else all[j].focus();
    });
    ui.hits.addEventListener("scroll", function () { if (shows(ui.hits)) hitsTop = ui.hits.scrollTop; });

    // "/" focuses the search box while the pane shows; a click elsewhere,
    // a scroll, a resize, or leaving the window closes a menu or popover.
    listen(doc, "keydown", function (e) {
      if (copyShortcut(e) || cutShortcut(e) || pasteShortcut(e)) return;
      if (!e.defaultPrevented && shows(el) && el.contains(e.target) && el.contains(doc.activeElement) && !editable(e.target) && !menu && !pop && ui.path.hidden && !directoriesOnly) {
        if (viewMode !== "column" && (e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === "a") {
          e.preventDefault(); selectPaths(visiblePaths(), sel); return;
        }
        if (e.key === "Escape" && !e.ctrlKey && !e.metaKey && !e.altKey && !e.shiftKey) {
          e.preventDefault(); endMarquee(); clearSelection(); clearCut(); return;
        }
      }
      if ((e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === "l" && !e.defaultPrevented && shows(el) && el.contains(e.target)) {
        e.preventDefault(); editPath(); return;
      }
      var pane = e.target.closest && e.target.closest(".fpane"), sheet = doc.querySelector(".bcard[data-max] .fpane, .fpane[data-max]");
      if ((pane && pane !== el) || (sheet && sheet !== el) || (!pane && !sheet)) return;
      if (directoriesOnly || e.key !== "/" || e.ctrlKey || e.metaKey || e.altKey || e.defaultPrevented || editable(e.target) || !shows(el)) return;
      e.preventDefault();
      closeMenu(false);
      ui.q.focus();
      ui.q.select();
    });
    listen(doc, "mousedown", function (e) {
      var t = e.target;
      if (menu && !menu.contains(t)) closeMenu(false);
      if (pop && !pop.contains(t) && !(popFrom && popFrom.contains(t))) closePop(false);
    }, true);
    listen(doc, "wheel", function (e) { if (menu && !menu.contains(e.target)) closeMenu(false); }, { capture: true, passive: true });
    listen(window, "resize", function () { closeMenu(false); });
    listen(window, "blur", function () { closeMenu(false); endMarquee(); });
    wireWrites();
  }

  build();
  wire();
  listen(doc, "ws-file-cards", paintFileStates);
  setMode("name");
  paintHead();
  api = {
    location: location,
    selection: selection,
    navigate: navigate,
    newTab: newTab,
    refresh: function () {
      if (destroyed) return false;
      refresh();
      return true;
    },
    setAttachment: setAttachment,
    on: function (type, fn) {
      if (!subscribers[type]) return function () {};
      subscribers[type].push(fn);
      return function () { subscribers[type] = subscribers[type].filter(function (f) { return f !== fn; }); };
    },
    // shown is called each time the pane comes into view: the first time
    // it loads the root (a changed root kept for the session, if this
    // browser may use one), later it restores the scroll and refreshes
    // unless opts.refresh === false (warm session resume).
    shown: function (opts) {
      if (destroyed) return;
      paneVisible = true;
      searchPaused = false;
      paintHead();
      if (!started) {
        started = true;
        var stored = null;
        try { stored = JSON.parse(load(TABS_KEY + rid) || "null"); } catch (e) { /* legacy root/View records still load */ }
        if (stored && Array.isArray(stored.tabs) && stored.tabs.length) {
          stored.tabs.forEach(function (s) { newTab(s || {}, true); });
          switchTab(Math.max(0, Math.min(tabs.length - 1, Math.floor(+stored.active) || 0)));
        } else newTab(h.location || { root: local() ? load(ROOT_KEY + rid) || "" : "", dir: "" });
        return;
      }
      if (!ui.tree.hidden) {
        ui.tree.scrollTop = treeTop;
        if (viewMode === "column") {
          ui.directory.scrollLeft = columnLeft;
          Array.prototype.forEach.call(ui.directory.querySelectorAll(".fcolumn[data-column]"), function (col) {
            col.scrollTop = +columnScroll[col.getAttribute("data-column")] || 0;
          });
        } else ui.directory.scrollTop = contentTop;
      } else ui.hits.scrollTop = hitsTop;
      if (query().trim() && !searchResult) search(true);
      if (!opts || opts.refresh !== false) refresh();
      else if (!lists[""]) loadRoot(true);
      else hydrateMarks();
    },
    // A dismissed preview surface also retires this owner's pending preflight.
    cancelPreview: function () { previewAttempt++; },
    syncStates: paintFileStates,
    // Leaving a window pauses only its own search; returning restarts any
    // unfinished query. Other visible explorers keep their requests.
    hidden: function () {
      if (destroyed) return;
      paneVisible = false;
      searchPaused = true;
      closeFolder(false);
      closePath(false);
      endMarquee();
      clearTimeout(timer);
      abort();
      closeMenu(false);
      closePop(false);
      persistTabs();
    },
    // The owner calls destroy before discarding its pane. Late list/root
    // responses are invalidated; search and global handlers are retired.
    destroy: function () {
      if (destroyed) return;
      persistTabs();
      destroyed = true;
      endMarquee();
      if (detachAttachment) detachAttachment();
      subscribers = { selection: [], navigation: [] };
      gen++;
      rootAttempt++;
      clearTimeout(timer);
      clearTimeout(pasteWait); clearTimeout(pasteLate);
      pasteWait = pasteLate = null; lightDrop(null);
      abort();
      closeMenu(false);
      closePop(false);
      listeners.forEach(function (off) { off(); });
      listeners = [];
      if (ui.root.parentNode) ui.root.parentNode.removeChild(ui.root);
      el.textContent = "";
    }
  };
  setAttachment(h.attachment);
  return api;
  }

  // A docked explorer owns its preview and splitter; neither enters the gallery
  // tree or the card record. Ratios last for this card's live session only.
  function inlinePreview(c, pane) {
    function node(tag, cls) { var n = doc.createElement(tag); n.className = cls; return n; }
    var split = node("div", "d-exp-split"), div = node("div", "d-exp-div");
    var preview = node("section", "file-preview-pane d-exp-preview"), toggle = node("button", "ibtn");
    c.body.appendChild(split); split.appendChild(pane); split.appendChild(div); split.appendChild(preview);
    split.setAttribute("data-split", "off"); split.setAttribute("data-orient", "row");
    div.hidden = preview.hidden = true; div.tabIndex = 0; pane.tabIndex = -1;
    div.setAttribute("role", "separator");
    toggle.type = "button";
    var destroyed = false, manual = null, orient = "row", ratios = { row: 0.40, col: 0.42 };
    var width = 0, height = 0, raf = null, drag = null, listeners = [];
    function docked() { return cards.isDocked ? cards.isDocked(c.el) : !!(c.pinned || c.convo); }
    function listen(el, type, fn) {
      el.addEventListener(type, fn);
      listeners.push(function () { el.removeEventListener(type, fn); });
    }
    function sync() { if (c.explorer) c.explorer.syncStates(); }
    function cancelPreview() { if (c.explorer) c.explorer.cancelPreview(); }
    function endDrag() {
      if (!drag) return;
      var pointer = drag.pointer; drag = null;
      split.classList.remove("d-exp-dragging");
      if (div.hasPointerCapture && div.hasPointerCapture(pointer)) div.releasePointerCapture(pointer);
    }
    function apply() {
      if (destroyed || !surface.current() || !docked() || !split.isConnected) return;
      var next = manual || (height > 0 && width / height >= 1.15 && width >= 760 ? "row" : "col");
      if (next !== orient) endDrag();
      orient = next;
      var size = Math.max(0, (orient === "row" ? width : height) - 8), min = orient === "row" ? 180 : 140;
      var low = size >= 2 * min ? min / size : 0.2, high = 1 - low;
      var ratio = Math.max(low, Math.min(high, ratios[orient]));
      split.setAttribute("data-orient", orient);
      split.style.setProperty("--d-exp-ratio", String(ratio));
      div.setAttribute("aria-orientation", orient === "row" ? "vertical" : "horizontal");
      div.setAttribute("aria-valuemin", String(Math.round(low * 100)));
      div.setAttribute("aria-valuemax", String(Math.round(high * 100)));
      div.setAttribute("aria-valuenow", String(Math.round(ratio * 100)));
      toggle.title = orient === "row" ? wsT("js.preview.split.col") : wsT("js.preview.split.row");
      toggle.setAttribute("aria-label", toggle.title);
      toggle.setAttribute("aria-pressed", String(!!manual));
      toggle.innerHTML = cards.icon(orient === "row" ? "rows-2" : "columns-2");
    }
    function schedule() {
      if (destroyed || raf !== null || !surface.current() || !docked()) return;
      raf = window.requestAnimationFrame(function () { raf = null; apply(); });
    }
    function closed(previous, hadFocus) {
      var divHadFocus = div.contains(doc.activeElement);
      cancelPreview(); endDrag();
      if (raf !== null) { window.cancelAnimationFrame(raf); raf = null; }
      manual = null; div.hidden = true; split.setAttribute("data-split", "off"); sync();
      if (!destroyed && (hadFocus || divHadFocus)) {
        var target = pane.querySelector('.fentry[aria-selected="true"]') || pane.querySelector('.fr[tabindex="0"]') || pane.querySelector(".fq") || pane;
        if (target.isConnected) target.focus({ preventScroll: true });
      }
    }
    var surface = window.WsPreview.createPane(preview, null, {
      renderActions: true, leadingControls: [toggle], onClose: closed,
      onOpen: function () {
        split.setAttribute("data-split", "open"); div.hidden = false;
        var rect = split.getBoundingClientRect(); width = rect.width; height = rect.height;
        apply(); sync();
      }
    });
    var observer = new window.ResizeObserver(function (entries) {
      if (destroyed) return;
      var rect = entries[entries.length - 1].contentRect; width = rect.width; height = rect.height; schedule();
    });
    observer.observe(split);
    listen(toggle, "click", function () { manual = orient === "row" ? "col" : "row"; apply(); });
    listen(div, "pointerdown", function (e) {
      if (e.button !== 0 || !surface.current()) return;
      e.preventDefault(); endDrag();
      drag = { pointer: e.pointerId, rect: split.getBoundingClientRect(), orient: orient };
      split.classList.add("d-exp-dragging");
      if (div.setPointerCapture) div.setPointerCapture(e.pointerId);
    });
    listen(div, "pointermove", function (e) {
      if (!drag || drag.pointer !== e.pointerId) return;
      var row = drag.orient === "row", rect = drag.rect, size = Math.max(1, (row ? rect.width : rect.height) - 8);
      var min = row ? 180 : 140, low = size >= 2 * min ? min / size : 0.2;
      ratios[orient] = Math.max(low, Math.min(1 - low, ((row ? e.clientX - rect.left : e.clientY - rect.top) - 4) / size));
      apply();
    });
    ["pointerup", "pointercancel", "lostpointercapture"].forEach(function (type) {
      listen(div, type, function (e) { if (drag && drag.pointer === e.pointerId) endDrag(); });
    });
    listen(window, "blur", endDrag);
    listen(div, "dblclick", function (e) { e.preventDefault(); ratios[orient] = orient === "row" ? 0.40 : 0.42; apply(); });
    listen(div, "keydown", function (e) {
      if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
      var keys = orient === "row" ? ["ArrowLeft", "ArrowRight"] : ["ArrowUp", "ArrowDown"], index = keys.indexOf(e.key);
      if (index < 0) return;
      e.preventDefault();
      ratios[orient] = (+split.style.getPropertyValue("--d-exp-ratio")) + (index ? 0.05 : -0.05);
      ratios[orient] = Math.max(0.2, Math.min(0.8, ratios[orient])); apply();
    });
    listen(c.body, "keydown", function (e) {
      var t = e.target, path = pane.querySelector(".fpath"), q = pane.querySelector(".fq");
      if (!surface.current() || e.defaultPrevented || e.key !== "Escape" || e.ctrlKey || e.metaKey || e.altKey || e.shiftKey ||
          t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName || "") ||
          pane.querySelector(".fmenu") || Array.prototype.some.call(pane.querySelectorAll(".fpop"), function (pop) { return !pop.hidden; }) || (path && !path.hidden) || (q && q.value)) return;
      e.preventDefault(); e.stopPropagation(); surface.close();
    });
    return {
      viewState: surface.viewState, resumeView: surface.resumeView, reload: surface.reload,
      preview: function (path, o) {
        if (destroyed) return;
        if (!docked() || o.keep) {
          var previous = surface.close(true);
          if (o.keep && previous && previous.path === path && (previous.options.root || "") === (o.root || "") && previous.zoom) o = Object.assign({}, o, { zoom: previous.zoom });
          window.WsPreview.open(path, o.keep ? Object.assign({}, o, { keep: true }) : o);
        } else surface.open(path, o);
      },
      previewState: function (path, root) {
        var current = surface.current();
        return current && current.path === path && (current.options.root || "") === (root || "") ? "preview" : "";
      },
      pinned: function () { if (!docked()) { cancelPreview(); surface.close(true); } },
      destroy: function () {
        if (destroyed) return;
        destroyed = true; observer.disconnect();
        if (raf !== null) { window.cancelAnimationFrame(raf); raf = null; }
        endDrag(); cancelPreview(); surface.destroy();
        listeners.forEach(function (off) { off(); }); listeners = [];
      }
    };
  }

  // o.reuse takes the card that already shows location instead of adding one;
  // o.show === false leaves the board as it stands.
  function openCard(location, o) {
    var want = location || {}, c = o && o.reuse ? cards.list("explorer").filter(function (e) {
      cards.finish(e);
      var at = e.explorer && e.explorer.location();
      return !!at && (at.root || "") === (want.root || "") && at.dir === (want.dir || "");
    })[0] : null;
    if (c && o.show !== false) c.fold(false);
    c = c || cards.open("explorer", want);
    if (c && !(o && o.show === false)) c.show();
    return c;
  }
  if (cards.register) cards.register("explorer", {
    base: 480, viewState: cards.explorerViewState, restoreView: cards.restoreExplorerView,
    open: function (c) {
      var hooks = cardHooks, key = "ws.dashboard.explorer." + (hooks.rid || "") + "." + c.id, record = {};
      try { record = JSON.parse(hooks.load && hooks.load(key) || "{}"); } catch (e) { /* a bad browser record starts clean */ }
      if (!record || typeof record !== "object") record = {};
      var pane = doc.createElement("section"); pane.className = "fpane fcard";
      c.inlinePreview = inlinePreview(c, pane); cards.restoreInlineView(c);
      c.title({ icon: "folder-open", name: wsT("js.board.toolbar.files") });
      c.explorerKey = key;
      c.clearExplorerState = function () { if (hooks.save) hooks.save(key, null); };
      c.explorer = create(pane, Object.assign({}, hooks, { location: c.data,
        preview: c.inlinePreview.preview, previewState: c.inlinePreview.previewState,
        load: function (k) { return record[k]; },
        save: function (k, v) { if (v == null) delete record[k]; else record[k] = v; if (hooks.save) hooks.save(key, JSON.stringify(record)); },
        onNavigate: function (s) { if (s) c.title({ icon: "folder-open", name: wsT("js.board.toolbar.files"), sub: c.explorer.location().dir || s.root }); }
      }));
      c.actions([{ icon: "external-link", cls: "bc-float", title: wsT("js.files.float"), run: function () { cards.float(c); } }]);
      c.explorer.shown();
    },
    pinned: function (c) { c.inlinePreview.pinned(); },
    dispose: function (c) { c.inlinePreview.destroy(); c.explorer.destroy(); },
    close: function (c) { c.inlinePreview.destroy(); c.explorer.destroy(); c.clearExplorerState(); }
  });

  // Owner adapters isolate root, View and tabs. directoriesOnly uses host roots
  // and routeBase outside sessions, with no search/preview/actions.
  // on(type, listener) returns an unsubscribe; selection/navigation carry
  // {root,session,path,absolute}. setAttachment replaces/disposes the slot.
  // Existing root and bounded View records remain readable.
  // ready and defaultLocation serve the quick-launch card: a page that ran
  // setup can open an explorer card, at its own root (a worktree) or the
  // session's.
  var globalExplorers = [];
  function hostPost(route, body, done) {
    if (typeof fetch !== "function") { done(false, wsT("js.post.nobrowser")); return; }
    fetch("/s/host0/" + route, {
      method: "POST", credentials: "same-origin", cache: "no-store",
      headers: { "Content-Type": "application/json" }, body: JSON.stringify(body)
    }).then(function (r) {
      return r.text().then(function (s) {
        if (!r.ok) { done(false, (s || "").trim() || "HTTP " + r.status); return; }
        var v = {};
        try { v = JSON.parse(s); } catch (e) { v = {}; }
        done(true, v);
      }, function () { done(false, wsT("js.post.unreachable")); });
    }, function () { done(false, wsT("js.post.unreachable")); });
  }
  function globalStorageLoad(key) {
    try { return window.localStorage ? window.localStorage.getItem(key) : null; } catch (e) { return null; }
  }
  function globalStorageSave(key, val) {
    try {
      if (!window.localStorage) return;
      if (val == null) window.localStorage.removeItem(key);
      else window.localStorage.setItem(key, val);
    } catch (e) {}
  }
  function findGlobalExplorer(cardOrId) {
    if (!cardOrId) return -1;
    for (var i = 0; i < globalExplorers.length; i++) {
      if (globalExplorers[i].card === cardOrId || (typeof cardOrId === "string" && globalExplorers[i].id === cardOrId)) return i;
    }
    return -1;
  }
  function startGlobalExplorer(entry) {
    var card = entry.card, id = entry.id, key = "ws.dashboard.global.explorer." + id;
    var loadFn = typeof card.load === "function" ? card.load : globalStorageLoad;
    var saveFn = typeof card.save === "function" ? card.save : globalStorageSave;
    var record = {};
    try { record = JSON.parse(loadFn(key) || "{}"); } catch (e) { record = {}; }
    if (!record || typeof record !== "object") record = {};
    var wantRoot = String(card.data && card.data.root || "");
    var wantDir = String(card.data && card.data.dir || "");
    // Keep view toggles per global panel, but start from the daemon-persisted
    // {root, dir} whenever stored tabs point to a different root.
    if (record[TABS_KEY + "host0"]) {
      try {
        var st = JSON.parse(record[TABS_KEY + "host0"]);
        var act = st && Array.isArray(st.tabs) ? st.tabs[Math.max(0, Math.min(st.tabs.length - 1, Math.floor(+st.active) || 0))] : null;
        if (!act || act.root !== wantRoot) delete record[TABS_KEY + "host0"];
      } catch (e) { delete record[TABS_KEY + "host0"]; }
    }
    card.body.textContent = "";
    var pane = doc.createElement("section");
    pane.className = "fpane fcard";
    card.body.appendChild(pane);
    entry.pane = pane;
    entry.lastRoot = wantRoot;
    entry.lastDir = wantDir;
    var explorer = create(pane, {
      rid: "host0",
      routeBase: "/s/host0/",
      location: { root: wantRoot, dir: wantDir },
      local: function () { return doc.documentElement.hasAttribute("data-sysopen"); },
      post: typeof card.post === "function" ? card.post : hostPost,
      toast: typeof card.toast === "function" ? card.toast : function (msg) {
        if (window.WsToast && window.WsToast.show) window.WsToast.show(msg);
      },
      copy: typeof card.copy === "function" ? card.copy : function (text) {
        if (navigator.clipboard && navigator.clipboard.writeText) navigator.clipboard.writeText(text).catch(function () {});
      },
      load: function (k) { return record[k]; },
      save: function (k, v) {
        if (v == null) delete record[k]; else record[k] = v;
        saveFn(key, JSON.stringify(record));
      },
      preview: function (path, o) {
        var r = (o && o.root) || entry.lastRoot || wantRoot;
        if (typeof card.onOpenFile === "function") { card.onOpenFile(r, path, o); return; }
        if (typeof card.preview === "function") { card.preview(path, o); return; }
        if (window.WsPreview && window.WsPreview.open) window.WsPreview.open(path, o);
      },
      openCard: typeof card.openCard === "function" ? card.openCard : function (loc) {
        if (cardHooks && cardHooks.post) openCard(loc);
      },
      onNavigate: function (s, api) {
        if (!s || !api) return;
        var loc = api.location();
        var nextRoot = loc.root || s.root || "";
        var nextDir = loc.dir || "";
        var sub = nextDir || s.root || nextRoot;
        if (typeof card.title === "function") card.title({ icon: "folder-open", name: wsT("js.board.toolbar.files"), sub: sub });
        else if (typeof card.setTitle === "function") card.setTitle(sub);
        if (entry.syncing) return;
        if (nextRoot !== entry.lastRoot || nextDir !== entry.lastDir) {
          entry.lastRoot = nextRoot;
          entry.lastDir = nextDir;
          card.data = { root: nextRoot, dir: nextDir };
          if (typeof card.onNavigate === "function") card.onNavigate(nextRoot, nextDir);
          if (typeof card.onUpdate === "function") card.onUpdate({ root: nextRoot, dir: nextDir });
        }
      }
    });
    entry.explorer = explorer;
    explorer.shown();
  }
  function unmountGlobal(cardOrId) {
    var i = findGlobalExplorer(cardOrId);
    if (i < 0) return false;
    var entry = globalExplorers.splice(i, 1)[0];
    if (entry.explorer) entry.explorer.destroy();
    if (entry.card && entry.card.body) entry.card.body.textContent = "";
    return true;
  }
  function updateGlobal(cardOrId, data) {
    var i = findGlobalExplorer(cardOrId);
    if (i < 0) return false;
    var entry = globalExplorers[i];
    var nextRoot = String(data && data.root || "");
    var nextDir = String(data && data.dir || "");
    if (!nextRoot || (nextRoot === entry.lastRoot && nextDir === entry.lastDir)) return false;
    entry.card.data = { root: nextRoot, dir: nextDir };
    if (nextRoot !== entry.lastRoot) {
      if (entry.explorer) entry.explorer.destroy();
      entry.syncing = true;
      try { startGlobalExplorer(entry); } finally { entry.syncing = false; }
      return true;
    }
    entry.lastDir = nextDir;
    entry.syncing = true;
    try { if (entry.explorer) entry.explorer.navigate(nextDir); } finally { entry.syncing = false; }
    return true;
  }
  function mountGlobal(card) {
    if (!card || !card.body) return null;
    var id = String(card.id || "");
    if (id) unmountGlobal(id);
    card.data = { root: String(card.data && card.data.root || ""), dir: String(card.data && card.data.dir || "") };
    var entry = { id: id, card: card, explorer: null, pane: null, lastRoot: "", lastDir: "", syncing: false };
    globalExplorers.push(entry);
    startGlobalExplorer(entry);
    return {
      card: card,
      explorer: function () { return entry.explorer; },
      shown: function (opts) { if (entry.explorer) entry.explorer.shown(opts); },
      hidden: function () { if (entry.explorer) entry.explorer.hidden(); },
      update: function (data) { return updateGlobal(card, data); },
      unmount: function () { return unmountGlobal(card); }
    };
  }

  window.WsFiles = { create: create, setup: function (hooks) { cardHooks = hooks || {}; }, open: openCard,
    mountGlobal: mountGlobal, unmountGlobal: unmountGlobal, updateGlobal: updateGlobal,
    ready: function () { return !!(cardHooks && cardHooks.post); },
    defaultLocation: function () { return cardHooks && cardHooks.location ? Object.assign({}, cardHooks.location) : {}; } };
})();
