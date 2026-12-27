  // --- the tree --------------------------------------------------------------
  function status(text) {
    ui.tree.textContent = "";
    ui.tree.appendChild(ui.treeHead);
    ui.tree.appendChild(mk("div", "fnote", text));
  }
  function rowEl(r) {
    var d = mk("div", "fr");
    d.style.paddingLeft = 4 + r.depth * INDENT + "px";
    if (r.more) {
      d.className = "fr fmore";
      d.setAttribute("role", "treeitem");
      d.setAttribute("aria-disabled", "true");
      d.setAttribute("aria-level", String(r.depth + 1));
      d.appendChild(mk("span", "ch"));
      d.appendChild(mk("span", "fn", wsT("js.files.more")));
      return d;
    }
    var e = r.e;
    d.setAttribute("role", "treeitem");
    d.setAttribute("aria-level", String(r.depth + 1));
    d.setAttribute("aria-selected", String(sel === r.path));
    d.setAttribute("data-path", r.path);
    d.tabIndex = cur === r.path ? 0 : -1;
    d.title = r.path;
    d.draggable = !directoriesOnly && !e.gone;
    if (opens(e)) d.setAttribute("aria-expanded", String(r.open));
    if (e.ign) d.classList.add("ign");
    if (directoriesOnly && e.name.charAt(0) === ".") d.classList.add("fdot");
    if (e.st) d.classList.add("gm");
    if (e.gone) d.classList.add("gone");
    if (isCut(r.path)) d.classList.add("fcut");
    if (sel === r.path) d.classList.add("sel");
    if (dir === r.path) { d.classList.add("cur"); d.setAttribute("aria-current", "location"); }
    var ch = mk("span", "ch");
    if (opens(e)) ch.innerHTML = licon("chevron-right");
    d.appendChild(ch);
    var ic = mk("span", "fi");
    ic.innerHTML = e.dir ? licon(r.open ? "folder-open" : "folder") : e.link ? licon("file-symlink") : licon(kindIcon(e.name));
    d.appendChild(ic);
    d.appendChild(mk("span", "fn", e.name));
    paintMarksState(d, lists[r.dir]);
    appendMark(d, e.st);
    return d;
  }
  // appendMark draws the git mark st, when there is one, at the end of a row.
  function appendMark(row, st) {
    if (!st) return;
    var m = mk("span", st === "*" ? "gmk dot" : "gmk", st === "*" ? "" : st);
    m.title = stTitle(st);
    row.appendChild(m);
    row.setAttribute("aria-description", stTitle(st));
  }
  function stTitle(s) {
    if (s === "M") return wsT("js.files.st.m");
    if (s === "A") return wsT("js.files.st.a");
    if (s === "U") return wsT("js.files.st.u");
    if (s === "D") return wsT("js.files.st.d");
    return wsT("js.files.st.dir");
  }
  function navRows() { return rows.filter(function (r) { return !r.more; }); }
  function rowOf(path) { return rows.filter(function (r) { return r.path === path; })[0] || null; }
  // render draws the tree's rows again, keeping its scroll and, when a row
  // had the focus, the focus on the current row.
  function render() {
    hydrateMarks();
    var t = ui.tree, had = t.contains(doc.activeElement), top = shows(t) ? t.scrollTop : treeTop;
    // The side tree navigates folders; files belong to the directory pane.
    rows = info ? flatRows(lists, open, view).filter(function (r) { return r.more || r.e.dir; }) : [];
    var nav = navRows();
    if (!applyingMarks && sel !== null && sel !== dir && !rowOf(sel) && !(lists[dir] && (lists[dir].entries || []).some(function (e) { return joinRel(dir, e.name) === sel; }))) resetSelection(null);
    if (cur === null || !rowOf(cur)) cur = sel !== null && rowOf(sel) ? sel : nav.length ? nav[0].path : null;
    var frag = doc.createDocumentFragment();
    frag.appendChild(ui.treeHead);
    rowEls = {};
    rows.forEach(function (r) {
      var d = rowEl(r);
      if (!r.more) rowEls[r.path] = d;
      frag.appendChild(d);
    });
    if (info && !rows.length) frag.appendChild(mk("div", "fnote", wsT("js.files.empty")));
    t.textContent = "";
    t.appendChild(frag);
    if (shows(t)) t.scrollTop = top;
    if (had && cur !== null && rowEls[cur]) rowEls[cur].focus({ preventScroll: true });
    paintHead(); renderDirectory();
  }
  // The date groups' labels, by the bucket keys of the sort/group bundle.
  var GROUP_LABELS = { today: "js.files.group.today", yesterday: "js.files.group.yesterday", earlier_this_week: "js.files.group.earlier_this_week",
    last_week: "js.files.group.last_week", earlier_this_month: "js.files.group.earlier_this_month", last_month: "js.files.group.last_month",
    earlier_this_year: "js.files.group.earlier_this_year", long_ago: "js.files.group.long_ago", unknown: "js.files.group.unknown" };
  var SORT_COLUMNS = [["name", "js.files.column.name", "fh-name"], ["mtime", "js.files.column.modified", "fh-date"],
    ["type", "js.files.column.type", "fh-type"], ["size", "js.files.column.size", "fh-size"]];
  function columnLabel(col) {
    return wsT(SORT_COLUMNS.filter(function (c) { return c[0] === col; })[0][1]);
  }
  // rearrange draws the pane again from the listing in hand after a sort,
  // grouping or collapse change; nothing is fetched.
  function rearrange(focusSelector) {
    renderDirectory(); persistTabs(); notify("selection");
    var n = focusSelector && ui.directory.querySelector(focusSelector);
    if (n) n.focus({ preventScroll: true });
  }
  function setDetailsSort(spec) {
    sortCol = spec ? spec.col : null; sortDir = spec ? spec.dir : null;
  }
  function detailHead() {
    var SG = sortGroup(), hd = mk("div", "fdetail-head");
    hd.setAttribute("role", "row");
    SORT_COLUMNS.forEach(function (c) {
      var col = c[0], label = wsT(c[1]), active = sortCol === col;
      var b = mk("button", "fh " + c[2]);
      b.type = "button"; b.setAttribute("role", "columnheader"); b.setAttribute("data-sort", col);
      b.setAttribute("aria-sort", active ? (sortDir === "asc" ? "ascending" : "descending") : "none");
      b.appendChild(mk("span", "fh-t", label));
      var si = mk("span", "fsi", active && sortDir === "desc" ? "▼" : "▲"); si.setAttribute("aria-hidden", "true");
      b.appendChild(si);
      if (SG) {
        var next = SG.nextDetailsSort(SG.normalizeSortSpec(sortCol, sortDir), col);
        b.title = wsT("js.files.sort.by", label) + (active ? " — " + wsT(!next ? "js.files.sort.next.clear" : next.dir === "asc" ? "js.files.sort.next.asc" : "js.files.sort.next.desc") : "");
        b.addEventListener("click", function () {
          var S = sortGroup();
          if (!S) return;
          setDetailsSort(S.nextDetailsSort(S.normalizeSortSpec(sortCol, sortDir), col));
          rearrange('.fh[data-sort="' + col + '"]');
        });
      } else b.disabled = true;
      hd.appendChild(b);
    });
    return hd;
  }
  function toggleGroup(key) {
    if (collapsed[key]) delete collapsed[key]; else collapsed[key] = true;
    rearrange('.fgroup-hd[data-group="' + key + '"]');
  }
  function groupSection(g) {
    var shut = !!collapsed[g.key], sec = mk("section", "fgroup"), hd = mk("button", "fgroup-hd");
    sec.setAttribute("data-group", g.key); sec.setAttribute("data-collapsed", String(shut));
    hd.type = "button"; hd.setAttribute("data-group", g.key); hd.setAttribute("aria-expanded", String(!shut));
    var chev = mk("span", "fgc"); chev.innerHTML = licon("chevron-down"); hd.appendChild(chev);
    hd.appendChild(mk("span", "fgl", wsT(GROUP_LABELS[g.key] || GROUP_LABELS.unknown)));
    hd.appendChild(mk("span", "fgn", "(" + g.items.length + ")"));
    hd.appendChild(mk("span", "fgrule"));
    hd.addEventListener("click", function () { toggleGroup(g.key); });
    sec.appendChild(hd);
    var rowsBox = mk("div", "fgroup-rows"); rowsBox.setAttribute("role", "presentation");
    // A collapsed group draws no rows, so the keys, the marquee and the
    // selection all pass over them.
    if (!shut) g.items.forEach(function (e) { rowsBox.appendChild(directoryEntry(e, dir)); });
    sec.appendChild(rowsBox);
    return sec;
  }
  function renderDirectory() {
    var top = contentTop, listing = lists[dir], box = ui.directory;
    var focused = box.contains(doc.activeElement) ? doc.activeElement.getAttribute("data-entry") : null;
    var a = arranged(dir, true);
    endMarquee();
    if (ui.cap) ui.cap.hidden = !(listing && listing.more);
    paintViewPop();
    if (!applyingMarks && viewMode !== "column" && lists[dir]) {
      var visible = visiblePaths();
      sels = sels.filter(function (p) { return visible.indexOf(p) >= 0; });
      if (sel !== null && visible.indexOf(sel) < 0) sel = sels.length ? sels[sels.length - 1] : null;
    }
    box.textContent = ""; box.setAttribute("data-view", viewMode); box.removeAttribute("data-grouped");
    ui.modes.forEach(function (b, i) { b.setAttribute("aria-pressed", String(viewMode === viewModes[i])); });
    ui.workspace.setAttribute("data-view", viewMode);
    // Layout hides the sidebar independently of search's tree/hits visibility.
    ui.tree.inert = viewMode === "column";
    box.setAttribute("role", viewMode === "column" ? "group" : "listbox");
    box.setAttribute("aria-multiselectable", String(viewMode !== "column" && !directoriesOnly));
    if (viewMode === "column") { renderColumns(focused); return; }
    if (viewMode === "details") box.appendChild(detailHead());
    if (a.groups) {
      box.setAttribute("data-grouped", "");
      a.groups.forEach(function (g) { box.appendChild(groupSection(g)); });
    } else a.shown.forEach(function (e) { box.appendChild(directoryEntry(e, dir)); });
    if (listing && !a.all.length) box.appendChild(mk("div", "fnote", wsT("js.files.empty")));
    if (listing && listing.more) box.appendChild(mk("div", "fnote", wsT("js.files.more")));
    if (listing) box.appendChild(mk("div", "fcount", wsTn("js.files.count", a.all.length)));
    box.scrollLeft = 0; box.scrollTop = top;
  }
  function directoryEntry(e, folder, column) {
    var p = joinRel(folder, e.name), selected = (column ? sel === p : sels.indexOf(p) >= 0) || !!(column && opens(e) && (dir === p || dir.indexOf(p + "/") === 0));
    var row = mk("div", "fentry" + (selected ? " sel" : "") + (isCut(p) ? " fcut" : "") + (e.dir ? " fdir" : "") + (e.ign ? " ign" : "") + (e.st ? " gm" : "") + (directoriesOnly && e.name.charAt(0) === "." ? " fdot" : ""));
    row.setAttribute("data-entry", p); row.setAttribute("role", "option"); row.setAttribute("aria-selected", String(selected)); row.tabIndex = 0;
    var ic = mk("span", "fi");
    ic.innerHTML = licon(e.dir ? "folder" : e.link ? "file-symlink" : kindIcon(e.name));
    if (viewMode === "gallery" && !e.dir && !e.link && !e.gone && kindIcon(e.name) === "image") {
      var img = mk("img", "fthumb"); img.alt = e.name; img.loading = "lazy";
      img.src = routeBase + "fs/raw?path=" + encodeURIComponent(p) + (rootAbs ? "&root=" + encodeURIComponent(rootAbs) : ""); row.appendChild(img);
    } else row.appendChild(ic);
    var name = mk("span", "fn", e.name);
    if (!e.dir && !e.link) name.appendChild(mk("span", "fstate"));
    row.appendChild(name);
    paintFileState(row);
    if (viewMode === "details" && !column) {
      // Without the sort/group bundle the date and size show a dash.
      var SG = sortGroup();
      row.appendChild(mk("span", "fdate", SG ? SG.formatDate(e.mtime, uiLocale()) : "—"));
      row.appendChild(mk("span", "ftype", e.dir ? wsT("js.files.folder") : e.name.indexOf(".") >= 0 ? e.name.split(".").pop().toUpperCase() : wsT("js.files.file")));
      row.appendChild(mk("span", "fsize", e.dir ? "" : SG ? SG.formatSize(e.size) : "—"));
    }
    if (column && opens(e)) {
      var ch = mk("span", "fcolumn-chevron"); ch.innerHTML = licon("chevron-right"); row.appendChild(ch);
    }
    paintMarksState(row, lists[folder]);
    appendMark(row, e.st);
    row.title = p;
    function choose(ev) {
      if (column && (opens(e) || folder !== dir)) { navigate(opens(e) ? p : folder, p, p); return; }
      var add = !column && !directoriesOnly && ev && (ev.ctrlKey || ev.metaKey), paths = add ? sels.slice() : [];
      if (!column && !directoriesOnly && ev && ev.shiftKey && visiblePaths().indexOf(anchor) >= 0) {
        var visible = visiblePaths(), a = visible.indexOf(anchor), b = visible.indexOf(p);
        visible.slice(Math.min(a, b), Math.max(a, b) + 1).forEach(function (path) { if (paths.indexOf(path) < 0) paths.push(path); });
      } else {
        anchor = p;
        if (add && paths.indexOf(p) >= 0) paths.splice(paths.indexOf(p), 1);
        else paths.push(p);
      }
      selectPaths(paths, p);
    }
    row.addEventListener("click", function (ev) {
      choose(ev);
      if (!ev.ctrlKey && !ev.metaKey && !ev.shiftKey && !e.dir && !e.link && !e.gone) preview(p);
    });
    row.addEventListener("dblclick", function () { if (!column && opens(e)) navigate(p); else if (!e.dir && !e.link && !e.gone) preview(p, 0, true); });
    row.addEventListener("keydown", function (ev) {
      if (column && columnKey(ev, row, choose)) return;
      if (!column && !ev.altKey && !ev.ctrlKey && !ev.metaKey && !ev.shiftKey && /^Arrow(Up|Down|Left|Right)$/.test(ev.key)) {
        ev.preventDefault();
        var all = Array.prototype.slice.call(ui.directory.querySelectorAll(".fentry")), i = all.indexOf(row);
        var next = all[Math.max(0, Math.min(all.length - 1, i + (/Up|Left/.test(ev.key) ? -1 : 1)))];
        if (next) { next.focus({ preventScroll: true }); next.scrollIntoView({ block: "nearest" }); }
        return;
      }
      if (ev.key === "Enter") { ev.preventDefault(); choose(); if (!column && opens(e)) navigate(p); else if (!e.dir && !e.link && !e.gone) preview(p, 0, true); }
    });
    row.addEventListener("auxclick", function (ev) { if (ev.button === 1 && opens(e)) { ev.preventDefault(); newTab({ root: rootAbs, dir: p, view: viewMode }, true); } });
    row.addEventListener("contextmenu", function (ev) { ev.preventDefault(); if (column || sels.indexOf(p) < 0) choose(); openMenu({ e: e, path: p, dir: folder }, ev.clientX, ev.clientY); });
    if (!directoriesOnly && !e.gone) {
      row.draggable = true;
      row.addEventListener("dragstart", function (ev) { dragStart(ev, p, e, column); });
    }
    return row;
  }
  // dragStart fills a drag out of the row p (entry e): the whole selection
  // when p is part of it, else p alone, which a list view then selects. The
  // column view and the side tree drag the row alone and keep the selection.
  // The composer takes the paths as @ references; a single file also carries
  // a DownloadURL, so a drop on the OS file manager saves it (files-dnd.js).
  function dragStart(ev, p, e, alone) {
    var D = window.WsFilesDnd;
    if (!D || !info || directoriesOnly) { ev.preventDefault(); return; }
    if (!alone && sels.indexOf(p) < 0) { anchor = p; selectPaths([p], p); }
    var values = alone ? [entrySelection(p)] : selections();
    var items = values.map(function (s) { return { path: s.session ? s.path : s.absolute, name: e.name, dir: e.dir || e.link }; });
    // An explorer drop of the drag moves the entries (files-write.js).
    var internal = writable() ? { key: writeKey(), paths: values.map(function (s) { return s.path; }) } : null;
    // In the desktop shell the drag is an OS drag session over the real
    // files; the daemon vets the paths and hands the shell a ticket.
    if (D.nativeStart && h.post && local() && D.nativeStart(ev, items, function (done) {
      h.post("fs/drag-prepare", { paths: values.map(function (s) { return s.path; }), root: rootAbs }, function (ok, v) {
        if (!ok && h.toast) h.toast(wsT("js.files.drag.failed", v));
        done(ok && v && typeof v.ticket === "string" ? v.ticket : "");
      });
    }, function (code) {
      // The shell started no drag (another is still running, ...): say so
      // rather than let the gesture vanish.
      if (h.toast) h.toast(wsT("js.files.drag.failed", code));
    }, internal)) return;
    var one = values.length === 1 && !e.dir && !e.link;
    D.start(ev, items, one ? D.downloadURL(window.location.href, routeBase, p, rootAbs) : "", internal);
  }
  function paintFileState(row) {
    var mark = row.querySelector(".fstate");
    if (!mark) return;
    var path = row.getAttribute("data-entry");
    var state = !directoriesOnly && ((window.WsPreview && window.WsPreview.state(path, { root: rootAbs })) || (h.previewState ? h.previewState(path, rootAbs) : ""));
    mark.hidden = !state;
    mark.setAttribute("data-state", state || "");
    mark.textContent = state === "preview" ? wsT("js.preview.state.preview") : state === "pinned" ? wsT("js.preview.state.pinned") : state ? wsT("js.preview.state.open") : "";
  }
  function paintFileStates() {
    Array.prototype.forEach.call(ui.directory.querySelectorAll(".fentry"), paintFileState);
  }
  function columnDirs() {
    var chain = [""], path = "";
    dir.split("/").forEach(function (part) { if (part) { path = joinRel(path, part); chain.push(path); } });
    return chain;
  }
  // Only ancestor listings are needed to reveal the current folder in the
  // lazy sidebar. Column mode shares these in-flight reads rather than
  // requesting the same ancestor again.
  function loadAncestor(folder) {
    var pending = ancestorLoads[folder];
    if (!info || lists[folder] || (pending && pending.gen === gen)) return;
    var request = { gen: gen }; ancestorLoads[folder] = request;
    listDir(folder).then(function (a) {
      if (request.gen !== gen) return;
      lists[folder] = a; render();
    }, function () {
      if (request.gen !== gen) return;
      request.error = true; render();
    });
  }
  function expandAncestors() {
    for (var folder = parentRel(dir); folder; folder = parentRel(folder)) {
      open[folder] = true;
      loadAncestor(folder);
    }
  }
  function focusColumn(path) {
    var all = ui.directory.querySelectorAll(".fentry");
    Array.prototype.some.call(all, function (row) {
      if (row.getAttribute("data-entry") !== path) return false;
      row.focus({ preventScroll: true }); row.scrollIntoView({ block: "nearest", inline: "nearest" }); return true;
    });
  }
  function renderColumns(focused) {
    var box = ui.directory;
    columnDirs().forEach(function (folder) {
      var col = mk("div", "fcolumn"), listing = lists[folder], pending = ancestorLoads[folder];
      col.setAttribute("data-column", folder); col.setAttribute("role", "listbox");
      col.setAttribute("aria-label", folder || (info && (info.name || info.root)) || wsT("js.files.root.session"));
      var entries = arranged(folder, true).all;
      entries.forEach(function (e) { col.appendChild(directoryEntry(e, folder, true)); });
      if (!listing) {
        col.appendChild(mk("div", "fnote", wsT(pending && pending.gen === gen && pending.error ? "js.files.failed" : "js.files.loading")));
        loadAncestor(folder);
      } else {
        if (!entries.length) col.appendChild(mk("div", "fnote", wsT("js.files.empty")));
        if (listing.more) col.appendChild(mk("div", "fnote", wsT("js.files.more")));
        col.appendChild(mk("div", "fcount", wsTn("js.files.count", entries.length)));
      }
      box.appendChild(col); col.scrollTop = +columnScroll[folder] || 0;
      col.addEventListener("scroll", function () { if (shows(col)) { columnScroll[folder] = col.scrollTop; persistTabs(); } });
    });
    box.scrollTop = 0; box.scrollLeft = columnLeft;
    if (focused != null) focusColumn(focused);
  }
  function columnKey(ev, row, choose) {
    if (ev.altKey || ev.ctrlKey || ev.metaKey || ev.shiftKey || !/^Arrow(Up|Down|Left|Right)$/.test(ev.key)) return false;
    ev.preventDefault();
    var col = row.parentNode, all = Array.prototype.slice.call(col.querySelectorAll(".fentry")), i = all.indexOf(row), target;
    if (ev.key === "ArrowUp" || ev.key === "ArrowDown") {
      target = all[Math.max(0, Math.min(all.length - 1, i + (ev.key === "ArrowUp" ? -1 : 1)))];
      if (target) focusColumn(target.getAttribute("data-entry"));
    } else {
      var cols = Array.prototype.slice.call(ui.directory.querySelectorAll(".fcolumn")), next = cols[cols.indexOf(col) + (ev.key === "ArrowLeft" ? -1 : 1)];
      if (next) {
        target = next.querySelector('.fentry[aria-selected="true"]') || next.querySelector(".fentry");
        if (target) focusColumn(target.getAttribute("data-entry"));
      } else if (ev.key === "ArrowRight") choose();
    }
    return true;
  }
  function moveTo(path) {
    if (!rowEls[path]) return;
    if (cur !== null && rowEls[cur]) rowEls[cur].tabIndex = -1;
    cur = path;
    rowEls[path].tabIndex = 0;
    rowEls[path].focus();
  }
  function toggle(path, browse) {
    var g = gen, navigation = browse ? ++navAttempt : navAttempt;
    if (open[path]) { delete open[path]; render(); if (browse) navigate(path); return; }
    open[path] = true;
    render();
    if (lists[path]) { if (browse) navigate(path); return; }
    listDir(path).then(function (a) {
      if (g !== gen) return;
      lists[path] = a;
      render();
      if (browse && navigation === navAttempt) navigate(path);
    }, function () {
      if (g !== gen) return;
      delete open[path];
      toast(wsT("js.files.failed"));
      render();
    });
  }
  function preview(path, line, keep, explicit) {
    if (directoriesOnly) return;
    if (!window.WsPreview) return;
    var o = {}, g = gen, navigation = navAttempt, attempt = ++previewAttempt;
    if (keep) o.keep = true;
    if (rootAbs) o.root = rootAbs;
    if (line > 0) o.line = line;
    function rowActions(card) {
      if (destroyed || g !== gen) return false;
      var container = ui.directory;
      var row = Array.prototype.find.call(container.querySelectorAll(".fentry"), function (n) { return n.getAttribute("data-entry") === path; });
      if (!shows(row)) {
        container = ui.hits;
        row = Array.prototype.find.call(container.querySelectorAll("[data-path]"), function (n) { return n.getAttribute("data-path") === path; });
      }
      if (!shows(row)) return false;
      var b = row.getBoundingClientRect(), area = container.getBoundingClientRect();
      if (b.bottom <= Math.max(0, area.top) || b.top >= Math.min(window.innerHeight, area.bottom) ||
          b.right <= Math.max(0, area.left) || b.left >= Math.min(window.innerWidth, area.right)) return false;
      var folder = parentRel(path), listing = lists[folder];
      var entry = listing && (listing.entries || []).filter(function (e) { return joinRel(folder, e.name) === path; })[0];
      if (!entry && container === ui.hits) entry = { name: path.slice(folder ? folder.length + 1 : 0) };
      if (!entry) return false;
      if (card) card.close();
      openMenu({ e: entry, path: path, dir: folder }, b.left, b.bottom);
      return true;
    }
    o.mediaError = rowActions;
    // Ask before creating a card: unpreviewable files (kind === "none": both
    // binary and >2 MiB) keep row selection only on single click so double-click
    // never flashes a card or popup; on double-click or Enter local viewers
    // trigger default-app open (except executables/scripts, which fall back to
    // row actions), while remote viewers preserve the existing fallback.
    fsGet("preview", { path: path, root: rootAbs, text: line > 0 ? "1" : "" }).then(function (answer) {
      if (destroyed || g !== gen || navigation !== navAttempt || attempt !== previewAttempt) return;
      if (answer.kind === "none") {
        if (!keep && !explicit) return;
        if (local() && keep) {
          if (isExecutablePath(path)) { rowActions(); return; }
          act(path, "open");
          return;
        }
        if (answer.reason_code === "binary" && !explicit) { rowActions(); return; }
      }
      o.answer = answer;
      (h.preview || window.WsPreview.open)(path, o);
    }, function () {
      if (!destroyed && g === gen && navigation === navAttempt && attempt === previewAttempt) (h.preview || window.WsPreview.open)(path, o);
    });
  }
  // activate is a click or Enter on a row: a folder opens or closes, a file
  // is selected (and previewed, or opened/offered row actions on Enter when
  // unpreviewable); a deleted entry or a symlink only takes the focus.
  function activate(r, keep) {
    if (!r || r.more) return;
    if (opens(r.e)) { toggle(r.path, true); return; }
    if (r.e.dir || r.e.gone || r.e.link) return;
    resetSelection(r.path);
    render(); persistTabs(); notify("selection");
    preview(r.path, 0, keep);
  }
  function collapseAll() {
    open = {};
    if (cur !== null) cur = cur.split("/")[0];
    render();
  }
  // present reports whether a folder is still listed, all the way up.
  function present(p) {
    if (p === "") return true;
    var d = parentRel(p), l = lists[d], name = d ? p.slice(d.length + 1) : p;
    return !!l && (l.entries || []).some(function (e) { return e.name === name && opens(e); }) && present(d);
  }
  // refresh lists the root and every open folder again (the git marks come
  // with the listings), keeping expansion, selection, focus, and scroll; a
  // folder that is gone collapses away, and a loaded but closed folder is
  // listed afresh when it opens next.
  function refresh() {
    if (!lists[""]) { loadRoot(true); return; }
    ancestorLoads = {};
    var chain = viewMode === "column" ? columnDirs() : [];
    var g = gen, dirs = Object.keys(lists).filter(function (d) { return d === "" || d === dir || open[d] || chain.indexOf(d) >= 0; });
    Object.keys(lists).forEach(function (d) { if (dirs.indexOf(d) < 0) delete lists[d]; });
    Promise.all(dirs.map(function (d) {
      return listDir(d).then(function (a) { return [d, a, null]; }, function (err) { return [d, null, err || {}]; });
    })).then(function (res) {
      if (g !== gen) return;
      var lost = false;
      res.forEach(function (x) {
        if (x[1]) { lists[x[0]] = x[1]; if (x[0] === "") info = x[1]; return; }
        if (x[2].status !== 404) return;
        if (x[0] === "") lost = true;
        else { delete lists[x[0]]; delete open[x[0]]; if (dir === x[0]) { dir = ""; resetSelection(null); contentTop = 0; } }
      });
      if (lost) { lists = {}; loadRoot(); return; }
      Object.keys(open).forEach(function (p) { if (!present(p)) delete open[p]; });
      Object.keys(lists).forEach(function (p) { if (p !== dir && !present(p)) delete lists[p]; });
      render();
    });
  }
  // revealDir leaves the search and opens a folder and every folder above
  // it, then focuses it.
  function revealDir(path) {
    clearSearch();
    var g = gen, chain = [], acc = "";
    path.split("/").forEach(function (p) { if (p) { acc = joinRel(acc, p); chain.push(acc); } });
    (function step(i) {
      if (g !== gen) return;
      if (i >= chain.length) {
        resetSelection(path); cur = path;
        navigate(path);
        render();
        if (rowEls[path]) { rowEls[path].scrollIntoView({ block: "nearest" }); moveTo(path); }
        return;
      }
      var p = chain[i];
      open[p] = true;
      if (lists[p]) { step(i + 1); return; }
      // An answer for a root the explorer has left is dropped, not kept
      // as the new root's listing of the same path.
      listDir(p).then(function (a) { if (g !== gen) return; lists[p] = a; step(i + 1); }, function () { if (g !== gen) return; delete open[p]; render(); });
    })(0);
  }

  // A marquee starts only on pane whitespace, never interfering with row drags.
  function endMarquee() {
    if (marquee && marquee.box) marquee.box.parentNode.removeChild(marquee.box);
    marquee = null;
  }
  function startMarquee(ev) {
    if (viewMode === "column" || directoriesOnly || ev.button !== 0 || ev.target.closest(".fentry, .fdetail-head, .fgroup-hd")) return;
    endMarquee(); closeMenu(false); closePop(false); skipEmptyClick = false;
    marquee = { x: ev.clientX, y: ev.clientY, pointer: ev.pointerId, base: ev.ctrlKey || ev.metaKey ? sels.slice() : [], primary: sel };
    if (!ev.ctrlKey && !ev.metaKey) clearSelection();
    ui.directory.focus({ preventScroll: true }); ev.preventDefault();
  }
  function moveMarquee(ev) {
    if (!marquee || ev.pointerId !== marquee.pointer) return;
    var m = marquee, area = ui.directory.getBoundingClientRect();
    if (!m.box && Math.abs(ev.clientX - m.x) + Math.abs(ev.clientY - m.y) < 4) return;
    if (!m.box) { m.box = mk("div", "fmarquee"); doc.body.appendChild(m.box); }
    skipEmptyClick = true;
    var left = Math.max(area.left, Math.min(m.x, ev.clientX)), right = Math.min(area.right, Math.max(m.x, ev.clientX));
    var top = Math.max(area.top, Math.min(m.y, ev.clientY)), bottom = Math.min(area.bottom, Math.max(m.y, ev.clientY));
    m.box.style.left = left + "px"; m.box.style.top = top + "px";
    m.box.style.width = Math.max(0, right - left) + "px"; m.box.style.height = Math.max(0, bottom - top) + "px";
    var paths = m.base.slice();
    Array.prototype.forEach.call(ui.directory.querySelectorAll(".fentry"), function (row) {
      var b = row.getBoundingClientRect(), path = row.getAttribute("data-entry");
      if (right > left && bottom > top && b.right > left && b.left < right && b.bottom > top && b.top < bottom && paths.indexOf(path) < 0) paths.push(path);
    });
    selectPaths(paths, m.primary); ev.preventDefault();
  }

