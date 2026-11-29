  // --- the row menu ----------------------------------------------------------
  function closeMenu(refocus) {
    if (!menu) return;
    menu.parentNode.removeChild(menu);
    menu = null;
    if (refocus && menuFrom) {
      var row = Array.prototype.find.call(ui.directory.querySelectorAll(".fentry"), function (n) { return n.getAttribute("data-entry") === menuFrom; });
      if (row) row.focus();
      else if (rowEls[menuFrom]) rowEls[menuFrom].focus();
    }
    menuFrom = null;
  }
  function act(path, action) {
    if (!h.post) return;
    h.post("fs/act", { path: path, action: action, root: rootAbs }, function (ok, v) {
      toast(ok ? (action === "open" ? wsT("js.toast.openednative") : wsT("js.files.revealed")) : wsT("js.toast.openfail", v));
    });
  }
  // downloadFile saves the file at path through the browser: an anchor with
  // the download attribute, which the desktop shell's download hook also sees.
  function downloadFile(path) {
    var url = window.WsFilesDnd ? window.WsFilesDnd.downloadURL(window.location.href, routeBase, path, rootAbs) : "";
    if (!url) return;
    var a = doc.createElement("a");
    a.href = url; a.download = ""; a.rel = "noopener";
    doc.body.appendChild(a); a.click(); doc.body.removeChild(a);
  }
  // copyFiles puts the selected entries on the host's clipboard as files
  // (fs/clipboard-copy; the daemon refuses a browser off the host's machine).
  function copyFiles(values) {
    if (!h.post || !values.length) return;
    // The explorer's own clipboard holds the copy too, for its paste.
    if (writable() && window.WsFilesDnd && window.WsFilesDnd.setClip) { window.WsFilesDnd.setClip("copy", writeKey(), values.map(function (s) { return s.path; })); paintCut(); }
    h.post("fs/clipboard-copy", { paths: values.map(function (s) { return s.path; }), root: rootAbs }, function (ok, v) {
      toast(ok ? wsTn("js.files.clipboard.copied", values.length) : wsT("js.files.clipboard.failed", v));
    });
  }
  // copyShortcut handles Ctrl/Cmd+C for the explorer: only with the focus
  // inside this pane, outside a field, with no text selected in the page, on
  // the host's own machine, and with entries picked on purpose (the folder
  // shown when nothing is selected does not count). It reports whether the
  // key was taken; otherwise the browser's own copy goes on.
  function copyShortcut(ev) {
    var D = window.WsFilesDnd;
    if (!D || directoriesOnly || !D.isCopyKey(ev) || ev.defaultPrevented) return false;
    var values = (viewMode === "column" ? sel !== null : sels.length > 0) ? selections() : [];
    var g = window.getSelection ? window.getSelection() : null;
    var ok = D.canCopy(ev, {
      focused: shows(el) && el.contains(doc.activeElement) && el.contains(ev.target),
      editable: editable(ev.target) || editable(doc.activeElement),
      textSelected: !!g && !g.isCollapsed && String(g).length > 0,
      local: local(), count: values.length, busy: !!menu || !!pop || !ui.path.hidden
    });
    if (!ok) return false;
    ev.preventDefault();
    copyFiles(values);
    return true;
  }
  // openMenu opens a row's menu at x, y: preview (a file), the two host
  // actions (a browser on the daemon's machine only; the daemon checks
  // again), a terminal in a folder (a page that offers terminals,
  // terminal.js), and the two copy entries. A deleted entry offers only the
  // copy entries.
  function openMenu(r, x, y) {
    if (directoriesOnly) return;
    closeMenu(false);
    closePop(false);
    var e = r.e, path = r.path, l = lists[r.dir], items = [];
    var values = viewMode !== "column" && sels.indexOf(path) >= 0 ? selections() : [entrySelection(path)], multi = values.length > 1;
    if (!e.gone || multi) {
      if ((!e.dir && !e.link) || multi) items.push([wsT("js.menu.preview"), function () { resetSelection(path); render(); preview(path, 0, false, true); }, multi]);
      if (!e.dir && !e.link && !multi && window.WsFilesDnd) items.push([wsT("js.files.menu.download"), function () { downloadFile(path); }]);
      if (local()) {
        items.push([wsT("js.preview.openext"), function () { act(path, "open"); }, multi]);
        items.push([wsT("js.files.menu.reveal"), function () { act(path, "reveal"); }, multi]);
        items.push([wsT("js.files.menu.copyfiles"), function () { copyFiles(values); }]);
      }
      if (((e.dir && l && l.abs) || multi) && window.WsTerm) {
        var dirAbs = absPath(l.abs, l.sep || "/", e.name);
        items.push([wsT("js.files.menu.terminal"), function () {
          window.WsTerm.create({ folder: "path", path: dirAbs }, function (err) { if (err) toast(err); });
        }, multi]);
      }
    }
    if (items.length) items.push(null);
    if (h.send) items.push([wsT("js.files.send"), function () { sendSelections(values); }]);
    items.push([wsT("js.menu.copyrel"), function () { if (h.copy) h.copy(values.map(function (s) { return s.path; }).join("\n")); }]);
    if (l && l.abs) items.push([wsT("js.menu.copyabs"), function () { if (h.copy) h.copy(values.map(function (s) { return s.absolute; }).join("\n")); }]);
    var m = mk("div", "lmenu fmenu");
    m.setAttribute("role", "menu");
    items.forEach(function (it) {
      if (!it) { var s = mk("div", "msep"); s.setAttribute("role", "separator"); m.appendChild(s); return; }
      var b = mk("button", "", it[0]);
      b.type = "button";
      b.setAttribute("role", "menuitem"); b.disabled = !!it[2];
      b.addEventListener("click", function (ev) { if (b.disabled) return; ev.stopPropagation(); closeMenu(true); it[1](); });
      m.appendChild(b);
    });
    m.addEventListener("keydown", function (ev) {
      var bs = Array.prototype.slice.call(m.querySelectorAll("button")).filter(function (b) { return !b.disabled; }), i = bs.indexOf(doc.activeElement);
      if (ev.key === "Escape") { ev.preventDefault(); ev.stopPropagation(); closeMenu(true); return; }
      if (ev.key === "Tab") { ev.preventDefault(); closeMenu(true); return; }
      var j = ev.key === "ArrowDown" ? (i + 1) % bs.length : ev.key === "ArrowUp" ? (i + bs.length - 1) % bs.length :
        ev.key === "Home" ? 0 : ev.key === "End" ? bs.length - 1 : -1;
      if (j < 0) return;
      ev.preventDefault();
      bs[j].focus();
    });
    doc.body.appendChild(m);
    var w = m.offsetWidth, ht = m.offsetHeight;
    m.style.left = Math.max(4, Math.min(x, window.innerWidth - w - 4)) + "px";
    m.style.top = Math.max(4, y + ht + 4 > window.innerHeight ? y - ht - 4 : y + 4) + "px";
    menu = m;
    menuFrom = path;
    Array.prototype.find.call(m.querySelectorAll("button"), function (b) { return !b.disabled; }).focus();
  }
  function menuAtRow(r) {
    var d = rowEls[r.path], b = d.getBoundingClientRect(), n = d.querySelector(".fn").getBoundingClientRect();
    openMenu(r, n.left, b.bottom);
  }

  // --- popovers: View and change root -----------------------------------------
  function closePop(refocus) {
    if (!pop) return;
    pop.hidden = true;
    if (popFrom) popFrom.setAttribute("aria-expanded", "false");
    if (refocus && popFrom) popFrom.focus();
    pop = popFrom = null;
  }
  function togglePop(p, btn) {
    if (pop === p) { closePop(true); return; }
    closePop(false);
    closeMenu(false);
    p.hidden = false;
    btn.setAttribute("aria-expanded", "true");
    pop = p;
    popFrom = btn;
    if (p === ui.rootPop) {
      ui.rFilter.value = "";
      loadRootChoices();
      ui.rErr.textContent = "";
      ui.rIn.value = info ? info.root : "";
      ui.rFilter.focus();
    } else {
      ui.vIgn.checked = view.ign;
      ui.vDot.checked = view.dot;
      ui.vIgn.focus();
    }
  }

  // --- search ------------------------------------------------------------------
  function input() { return ui.q; }
  function setMode(m) {
    mode = m === "content" ? "content" : "name";
    el.setAttribute("data-fm", mode);
    ui.mName.setAttribute("aria-pressed", String(mode === "name"));
    ui.mText.setAttribute("aria-pressed", String(mode === "content"));
    ui.opts.hidden = mode !== "content";
    ui.q.placeholder = mode === "name" ? wsT("js.files.find.name") : wsT("js.files.find.content");
    ui.q.setAttribute("aria-label", ui.q.placeholder);
    if (ui.q.value) search(true);
  }
  // Search state stays live on its inner tab, never in another owner's
  // browser record. Pending work is restarted on return, not reused across tabs.
  function restoreSearch(s) {
    caseOn = !!(s && s.caseOn); regexOn = !!(s && s.regexOn);
    ui.caseBtn.setAttribute("aria-pressed", String(caseOn));
    ui.regexBtn.setAttribute("aria-pressed", String(regexOn));
    setMode(s && s.mode);
    ui.q.value = s ? s.q : "";
    searchResult = s && s.result;
    if (!query().trim()) return;
    if (!searchResult) { search(true); return; }
    showHits();
    if (mode === "name") drawNames(searchResult.items || []);
    else drawMatches(searchResult);
    hitsTop = s.scroll || 0;
    ui.hits.scrollTop = hitsTop;
  }
  function abort() {
    if (ctrl && ctrl.c) ctrl.c.abort();
    ctrl = null;
  }
  function query() { return mode === "name" ? ui.q.value.trim() : ui.q.value; }
  function showTree() {
    if (!ui.tree.hidden) return;
    if (shows(ui.hits)) hitsTop = ui.hits.scrollTop;
    ui.hits.hidden = true;
    ui.tree.hidden = false;
    ui.workspace.hidden = false;
    ui.tree.scrollTop = treeTop;
  }
  function showHits() {
    if (!ui.hits.hidden) return;
    if (shows(ui.tree)) treeTop = ui.tree.scrollTop;
    ui.tree.hidden = true;
    ui.workspace.hidden = true;
    ui.hits.hidden = false;
  }
  function clearSearch() {
    clearTimeout(timer);
    abort();
    ui.q.value = "";
    searchResult = null;
    ui.hits.textContent = "";
    showTree();
    hitsTop = 0;
  }
  // Invalidate immediately, before debounce: even a fetch that ignores abort
  // cannot repaint or leave actionable results for a superseded query/mode.
  function search(now) {
    if (directoriesOnly) return;
    clearTimeout(timer);
    abort();
    searchResult = null;
    ui.hits.textContent = "";
    hitsTop = 0;
    if (!query().trim()) { showTree(); return; }
    if (searchPaused) return;
    showHits();
    timer = setTimeout(runSearch, now ? 0 : mode === "name" ? NAME_WAIT : TEXT_WAIT);
  }
  function runSearch() {
    abort();
    var tok = { c: window.AbortController ? new AbortController() : null }, m = mode, q = query();
    ctrl = tok;
    showHits();
    var p = m === "name" ? fsGet("find", { q: q, root: rootAbs }, tok.c && tok.c.signal) :
      fsGet("search", { q: q, "case": caseOn ? "1" : "", regex: regexOn ? "1" : "", root: rootAbs }, tok.c && tok.c.signal);
    p.then(function (a) {
      if (ctrl !== tok) return;
      ctrl = null;
      searchResult = a;
      if (m === "name") drawNames(a.items || []);
      else drawMatches(a);
    }, function (err) {
      if (ctrl !== tok) return;
      ctrl = null;
      ui.hits.textContent = "";
      ui.hits.appendChild(mk("div", "hnote err", err && err.status === 400 && err.text ? err.text : wsT("js.files.failed")));
    });
  }
  function hit(cls, path, line) {
    var d = mk("div", cls + " hit");
    d.setAttribute("role", "option");
    d.setAttribute("data-path", path);
    if (line) d.setAttribute("data-line", String(line));
    d.tabIndex = -1;
    return d;
  }
  function endHits(nodes, note) {
    var frag = doc.createDocumentFragment();
    nodes.forEach(function (n) { frag.appendChild(n); });
    frag.appendChild(mk("div", "hnote", note));
    ui.hits.textContent = "";
    ui.hits.appendChild(frag);
    var first = ui.hits.querySelector(".hit");
    if (first) first.tabIndex = 0;
    hitsTop = 0;
    ui.hits.scrollTop = 0;
  }
  function drawNames(items) {
    var nodes = items.map(function (it) {
      var d = hit("fr", it.path);
      if (it.dir) d.setAttribute("data-dir", "");
      var ic = mk("span", "fi");
      ic.innerHTML = it.dir ? licon("folder") : licon(kindIcon(it.path));
      d.appendChild(ic);
      d.appendChild(mk("span", "fn", it.path + (it.dir ? "/" : "")));
      d.title = it.path;
      return d;
    });
    endHits(nodes, (items.length ? "" : wsT("js.files.nohits") + " \u00b7 ") + wsT("js.files.find.ign"));
  }
  function drawMatches(a) {
    var nodes = [], total = 0, files = a.files || [];
    files.forEach(function (f) {
      var hd = hit("hf", f.path), ic = mk("span", "fi");
      ic.innerHTML = licon(kindIcon(f.path));
      hd.appendChild(ic);
      hd.appendChild(mk("span", "fn", f.path));
      hd.appendChild(mk("span", "hc", String((f.matches || []).length)));
      hd.title = f.path;
      nodes.push(hd);
      (f.matches || []).forEach(function (m) {
        total++;
        var ln = hit("hl", f.path, m.line), tx = mk("span", "tx");
        ln.appendChild(mk("span", "ln", String(m.line)));
        tx.appendChild(doc.createTextNode(m.pre || ""));
        tx.appendChild(mk("mark", "", m.hit || ""));
        tx.appendChild(doc.createTextNode(m.post || ""));
        ln.appendChild(tx);
        nodes.push(ln);
      });
    });
    var note = files.length ? [wsTn("js.files.hits.files", files.length), wsTn("js.files.hits.matches", total)] : [wsT("js.files.nohits")];
    if (a.more) note.push(wsT("js.files.hits.more"));
    note.push(wsT("js.files.hits.ign"));
    endHits(nodes, note.join(" \u00b7 "));
  }
  function openHit(d, keep) {
    var path = d.getAttribute("data-path");
    if (d.hasAttribute("data-dir")) { revealDir(path); return; }
    preview(path, +d.getAttribute("data-line") || 0, keep);
  }

