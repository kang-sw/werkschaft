(function () {
  // The file explorer (window.WsFiles): independent card, conversation-tab
  // and toolbar-sheet browsers over the guarded read-only fs routes. Each
  // inner tab owns its root/directory, selection, view mode and scroll.
  // The lazy tree stays beside non-column directory views; previewable files
  // open in the board's preview slot (preview.js), while unpreviewable files
  // (kind === "none") keep row selection on single click and open in the
  // host's default app on double-click or Enter (falling back to row actions
  // for executable/script extensions or existing fallback when remote).
  //
  // The page script owns the tab switch and hands the module its pieces
  // once (create), then calls shown each time the pane comes into view: the
  // first time loads the root, every later time puts the tree's scroll back
  // and refreshes the current directory and expanded folders' git marks.
  //
  // The browsing root is the session's project root unless a browser on the
  // daemon's machine changed it (the header's change root); the changed
  // root is kept per session in browser storage, and dropped when the
  // server refuses it. The View toggles (ignored and dot entries) are kept
  // per root, for a bounded number of roots.
  var doc = document, cards = window.WsCards;
  if (!cards) return;
  var VIEW_KEY = "ws.dashboard.files.view", ROOT_KEY = "ws.dashboard.files.root.", VIEW_MAX = 24;
  var TABS_KEY = "ws.dashboard.files.tabs.", viewModes = ["details", "list", "icon", "gallery", "column"], cardHooks = {};
  // NAME_WAIT and TEXT_WAIT are the search debounces in ms; INDENT a tree
  // level's indent in px.
  var NAME_WAIT = 120, TEXT_WAIT = 300, INDENT = 14;

  // --- pure parts (files_test.go runs them under node) ---------------------
  // showsEntry reports whether the View toggles show the listing entry e:
  // an ignored entry unless view.ign is false, a dot entry unless view.dot
  // (hide dot entries) is on.
  function showsEntry(e, view) {
    return (!e.ign || !view || view.ign !== false) && !(view && view.dot && e.name.charAt(0) === ".");
  }
  // opens reports a folder the tree can expand: on disk and no symlink.
  function opens(e) {
    return !!e.dir && !e.gone && !e.link;
  }
  function joinRel(dir, name) {
    return dir ? dir + "/" + name : name;
  }
  function parentRel(p) {
    var i = p.lastIndexOf("/");
    return i < 0 ? "" : p.slice(0, i);
  }
  // Listings use slash-canonicalized roots; discovery keeps native paths.
  function browsePath(path) {
    return (path || "").replace(/\\/g, "/").replace(/\/+$/, "") || "/";
  }
  // absPath is an entry's absolute path from its folder's listing: the
  // folder's absolute path (abs) in the host's spelling, the host's
  // separator (sep), and the entry's name. A root folder ("/", "C:\")
  // already ends in the separator.
  function absPath(abs, sep, name) {
    if (!abs) return name;
    return abs.slice(-sep.length) === sep ? abs + name : abs + sep + name;
  }
  // flatRows is the tree's rows as the screen shows them, top to bottom:
  // the root's entries, and right after an open folder its own entries one
  // level deeper. lists maps a loaded folder (its path relative to the
  // root, "" for the root) to its listing; open holds the folders shown
  // open; view the View toggles. A folder cut at the listing cap ends with
  // a "more" row. The keyboard walks these rows.
  function flatRows(lists, open, view) {
    var out = [];
    (function walk(dir, depth) {
      var l = lists[dir];
      if (!l) return;
      (l.entries || []).forEach(function (e) {
        if (!showsEntry(e, view)) return;
        var p = joinRel(dir, e.name), isOpen = opens(e) && !!open[p];
        out.push({ path: p, dir: dir, depth: depth, e: e, open: isOpen });
        if (isOpen) walk(p, depth + 1);
      });
      if (l.more) out.push({ path: dir + "/\u0000more", dir: dir, depth: depth, more: true });
    })("", 0);
    return out;
  }
  // rememberView returns the stored View map with key's toggles set at time
  // now, keeping at most max roots: the root set longest ago goes first.
  function rememberView(map, key, view, now, max) {
    var out = {};
    Object.keys(map || {}).forEach(function (k) { if (k !== key && map[k] && typeof map[k] === "object") out[k] = map[k]; });
    out[key] = { ign: !!view.ign, dot: !!view.dot, t: now };
    var keys = Object.keys(out).sort(function (a, b) { return (out[a].t || 0) - (out[b].t || 0); });
    while (keys.length > max) delete out[keys.shift()];
    return out;
  }
  // sortState is a tab record's Details sort, grouping and non-Details name
  // direction, each falling back to its default (no sort, no grouping,
  // ascending) when absent or unknown. normalize is the sort/group bundle's
  // normalizeSortSpec when it is loaded.
  function sortState(s, normalize) {
    s = s || {};
    var spec = normalize ? normalize(s.sortCol, s.sortDir) :
      ["name", "mtime", "type", "size"].indexOf(s.sortCol) >= 0 && (s.sortDir === "asc" || s.sortDir === "desc") ? { col: s.sortCol, dir: s.sortDir } : null;
    return { sortCol: spec ? spec.col : null, sortDir: spec ? spec.dir : null,
      groupBy: s.groupBy === "date" ? "date" : "none", nonDetailsDir: s.nonDetailsDir === "desc" ? "desc" : "asc" };
  }
  // sortGroup is the optional generated sort/group bundle, or null when the
  // page was served without it: the explorer then keeps the server's order
  // and never groups.
  function sortGroup() {
    var SG = window.WsFilesSortGroup;
    return SG && ["normalizeSortSpec", "nextDetailsSort", "sortEntries", "groupByDate", "formatSize", "formatDate"].every(function (k) { return typeof SG[k] === "function"; }) ? SG : null;
  }
  // uiLocale is the dashboard's interface language as a locale tag for
  // collation and dates; undefined (the browser's own) when unusable.
  var localeTag;
  function uiLocale() {
    if (localeTag !== undefined) return localeTag || undefined;
    var lang = window.wsI18n && window.wsI18n.lang;
    localeTag = "";
    try { if (typeof lang === "string" && lang && Intl.getCanonicalLocales(lang).length) localeTag = lang; } catch (e) { /* the browser default stays */ }
    return localeTag || undefined;
  }
  // kindIcon is a file's Lucide icon by its extension.
  function kindIcon(name) {
    var i = name.lastIndexOf("."), x = i > 0 ? name.slice(i + 1).toLowerCase() : "";
    if (/^(png|jpe?g|gif|webp|avif|bmp|ico)$/.test(x)) return "image";
    if (/^(mp4|webm|ogg|ogv|mov|mkv|avi)$/.test(x)) return "film";
    if (/^(diff|patch)$/.test(x)) return "file-diff";
    if (/^(md|markdown|txt|rst|log|csv|tsv|adoc)$/.test(x)) return "file-text";
    if (/^(html?|svg|xml|css|scss|less|js|mjs|cjs|jsx|ts|tsx|json|ya?ml|toml|go|py|rb|rs|c|h|cc|cpp|hpp|cs|java|kt|swift|php|lua|sh|bash|zsh|ps1|sql|vue|svelte|tmpl|mod|sum)$/.test(x)) return "file-code";
    return "file";
  }
  var EXEC_EXT_RE = /^(exe|bat|cmd|ps1|psm1|msi|msp|lnk|vbs|vbe|com|scr|hta|sh|bash|zsh|ksh|csh|app|command|pif|jse|wsf|wsh|reg|msc|cpl|scf|url|desktop|appimage)$/;
  // isExecutablePath reports whether path ends in an executable, installer,
  // shortcut, or script extension excluded from auto-open (case-insensitive).
  function isExecutablePath(path) {
    var s = String(path || "");
    var base = s.slice(Math.max(s.lastIndexOf("/"), s.lastIndexOf("\\")) + 1);
    var dot = base.lastIndexOf(".");
    return dot >= 0 && EXEC_EXT_RE.test(base.slice(dot + 1).toLowerCase());
  }

  // Each owner gets its own DOM, requests, search token and storage adapter.
  function create(node, options) {
  var el = node, h = options || {}, rid = h.rid || doc.documentElement.getAttribute("data-rid") || "";
  var directoriesOnly = !!h.directoriesOnly, routeBase = h.routeBase || "/s/" + rid + "/", rootPending = false;
  var mkdirAttempt = 0, mkdirBusy = false;
  var paneVisible = false, overlayUnsupported = false, applyingMarks = false;
  var marksActive = 0, marksReconcile = false;
  var gen = 0, rootAttempt = 0, previewAttempt = 0, started = false, destroyed = false, listeners = [];
  var lists = {}, open = {}, sel = null, sels = [], anchor = null, cur = null, info = null, rootAbs = "";
  var marquee = null, skipEmptyClick = false;
  var view = { ign: true, dot: false }, rows = [], rowEls = {};
  var mode = "name", caseOn = false, regexOn = false, timer = null, ctrl = null, searchResult = null, searchPaused = false;
  var treeTop = 0, hitsTop = 0, pop = null, popFrom = null, menu = null, menuFrom = null;
  var ui = {}, api, tabs = [], active = -1, tabSeq = 0, dir = "", viewMode = "details", contentTop = 0, navAttempt = 0;
  var subscribers = { selection: [], navigation: [] }, detachAttachment = null;
  var columnLeft = 0, columnScroll = {}, ancestorLoads = {};
  // Details sort (null/null keeps the server's order) and date grouping, and
  // the name direction of the other views: per tab, in the tab record. Which
  // date groups are collapsed lives only until the next navigation.
  var sortCol = null, sortDir = null, groupBy = "none", nonDetailsDir = "asc", collapsed = {}, arrangedMemo = null;

  function licon(name) { return cards.icon(name); }
  function mk(tag, cls, text) {
    var e = doc.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }
  function iconBtn(icon, title) {
    var b = mk("button", "ibtn");
    b.type = "button";
    b.innerHTML = licon(icon);
    b.title = title;
    b.setAttribute("aria-label", title);
    return b;
  }
  function shows(n) { return !!n && n.getClientRects().length > 0; }
  function local() { return typeof h.local === "function" ? !!h.local() : !!h.local; }
  function localBrowse() { return directoriesOnly && rid === "host0" && local() && !!h.roots; }
  function browseParent() {
    if (!localBrowse() || !info) return "";
    var path = browsePath(info.abs || info.root);
    if (path === "/" || /^[a-z]:$/i.test(path)) return "";
    var parent = path.slice(0, path.lastIndexOf("/"));
    return /^[a-z]:$/i.test(parent) ? parent + "/" : parent || "/";
  }
  function up() {
    if (dir) navigate(parentRel(dir));
    else if (browseParent()) applyRoot(browseParent());
  }
  function home() {
    if (localBrowse() && h.roots.home && browsePath(rootAbs) !== browsePath(h.roots.home)) applyRoot(h.roots.home);
    else if (dir) navigate("");
  }
  function load(k) { return h.load ? h.load(k) : null; }
  function save(k, v) { if (h.save) h.save(k, v); }
  function toast(s) { if (!destroyed && h.toast) h.toast(s); }
  function listen(target, type, fn, options) {
    target.addEventListener(type, fn, options);
    listeners.push(function () { target.removeEventListener(type, fn, options); });
  }
  function editable(t) {
    return !!t && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName || ""));
  }

  // Tabs retain live trees separately; only the small browser record is persisted.
  function snapshot() {
    if (!tabs[active]) return;
    tabs[active].state = { root: rootAbs, dir: dir, selection: sel, scroll: contentTop, treeScroll: treeTop, view: viewMode,
      columnLeft: columnLeft, columnScroll: Object.assign({}, columnScroll),
      sortCol: sortCol, sortDir: sortDir, groupBy: groupBy, nonDetailsDir: nonDetailsDir };
    tabs[active].live = { lists: lists, open: open, cur: cur, info: info, sels: sels.slice(), anchor: anchor,
      search: { q: ui.q.value, mode: mode, caseOn: caseOn, regexOn: regexOn, result: searchResult, scroll: hitsTop } };
  }
  function persistTabs() {
    if (destroyed || !started) return;
    snapshot();
    save(TABS_KEY + rid, JSON.stringify({ active: active, tabs: tabs.map(function (t) { return t.state; }) }));
  }
  function cleanLocation(p) {
    return typeof p === "string" && !/(^|\/)\.\.(\/|$)|^\/|^[a-z]:|\\|\u0000/i.test(p) ? p : "";
  }
  function newTab(location, background) {
    if (destroyed) return;
    snapshot();
    var state = location || { root: rootAbs, dir: dir, view: viewMode }, SG = sortGroup();
    tabs.push({ id: ++tabSeq, history: { paths: [cleanLocation(state.dir)], index: 0 }, state: Object.assign({ root: local() && typeof state.root === "string" ? state.root : "", dir: cleanLocation(state.dir),
      selection: state.selection == null ? null : cleanLocation(state.selection), scroll: +state.scroll || 0, treeScroll: +state.treeScroll || 0,
      view: viewModes.indexOf(state.view) >= 0 ? state.view : "details", columnLeft: +state.columnLeft || 0,
      columnScroll: state.columnScroll && typeof state.columnScroll === "object" ? Object.assign({}, state.columnScroll) : {} }, sortState(state, SG && SG.normalizeSortSpec)) });
    if (!background) switchTab(tabs.length - 1);
    else { paintTabs(); persistTabs(); }
  }
  function paintTabs() {
    ui.tabs.textContent = "";
    tabs.forEach(function (t, i) {
      var rootInfo = t.live && t.live.info || (t.state.root === rootAbs ? info : null);
      var rootName = rootInfo ? rootInfo.name || rootInfo.root : t.state.root.replace(/[\\/]+$/, "").split(/[\\/]/).pop();
      var wrap = mk("span", "ftab"), b = mk("button", "ftab-select");
      var ic = mk("span", "fi"); ic.innerHTML = licon(i === active ? "folder-open" : "folder");
      b.appendChild(ic);
      b.appendChild(mk("span", "fn", t.state.dir.split("/").pop() || rootName || wsT("js.files.loading")));
      b.type = "button"; b.setAttribute("role", "tab"); b.setAttribute("aria-selected", String(i === active));
      b.addEventListener("click", function () { switchTab(i); });
      var x = iconBtn("x", wsT("js.files.tab.close")); x.classList.add("ftab-close");
      x.disabled = tabs.length === 1;
      x.addEventListener("click", function () { closeTab(i); });
      wrap.appendChild(b); wrap.appendChild(x); ui.tabs.appendChild(wrap);
    });
    var plus = iconBtn("plus", wsT("js.files.tab.new")); plus.classList.add("ftab-new");
    plus.addEventListener("click", function () { newTab({ root: rootAbs, dir: dir, view: viewMode }); });
    ui.tabs.appendChild(plus);
    // One tab: the stylesheet hides its chip and the bar is one row led by +.
    // Two or more: the tabs take their own row above the address row.
    ui.bar.classList.toggle("fbar-multi", tabs.length > 1);
  }
  function switchTab(index) {
    if (destroyed || !tabs[index] || index === active) return;
    snapshot();
    closeFolder(false);
    closePath(false);
    gen++; rootAttempt++; navAttempt++; rootPending = false;
    clearSearch(); closeMenu(false); closePop(false);
    active = index;
    var t = tabs[active], s = t.state, live = t.live;
    rootAbs = s.root; dir = s.dir; resetSelection(s.selection); cur = sel;
    if (live && live.sels) { sels = live.sels.slice(); anchor = live.anchor; }
    contentTop = s.scroll; treeTop = s.treeScroll; viewMode = s.view;
    columnLeft = s.columnLeft; columnScroll = Object.assign({}, s.columnScroll);
    sortCol = s.sortCol; sortDir = s.sortDir; groupBy = s.groupBy; nonDetailsDir = s.nonDetailsDir; collapsed = {};
    ui.tree.scrollTop = treeTop;
    lists = live ? live.lists : {}; open = live ? live.open : {}; info = live ? live.info : null;
    if (live && info) { readView(); paintHead(); expandAncestors(); render(); notify("navigation"); }
    else {
      // Never leave another tab's actionable rows under this tab's root.
      rows = []; rowEls = {}; ui.tree.textContent = "";
      paintHead(); renderDirectory(); notify("navigation");
      loadRoot(true);
    }
    restoreSearch(live && live.search);
    paintTabs(); persistTabs();
  }
  function closeTab(index) {
    if (tabs.length < 2 || !tabs[index]) return;
    snapshot();
    var was = active;
    tabs.splice(index, 1);
    active = index < was ? was - 1 : was;
    if (index === was) { active = -1; switchTab(Math.min(index, tabs.length - 1)); }
    else { paintTabs(); persistTabs(); }
  }
  function location() { return { root: rootAbs, dir: dir }; }
  function selection() {
    if (!info || (directoriesOnly && rootPending)) return null;
    var p = sel === null ? dir : sel;
    if (directoriesOnly) {
      var parent = lists[parentRel(p)];
      if (!lists[dir] || (p !== dir && !(parent && parent.entries.some(function (e) { return joinRel(parentRel(p), e.name) === p && opens(e); })))) return null;
    }
    return entrySelection(p);
  }
  function entrySelection(p) {
    var sep = info.sep || "/";
    return { root: info.root, session: !!info.session, path: p || ".", absolute: p ? absPath(info.abs || info.root, sep, p.split("/").join(sep)) : info.abs || info.root };
  }
  function resetSelection(path) {
    sel = path == null ? null : path;
    sels = sel === null ? [] : [sel]; anchor = sel;
  }
  function typeLabels() { return { folder: wsT("js.files.folder"), file: wsT("js.files.file") }; }
  // arranged is a folder's shown entries as the pane orders them: Details by
  // its header sort (the server's order when cleared), grouped by date when
  // asked; every other view by name. groups (Details grouping only) holds
  // every group; shown leaves out the rows of collapsed groups. Selection,
  // batch actions and the keys all follow shown. The last answer is reused
  // while its inputs stand, so selection changes never sort again; fresh
  // (a repaint) asks again, as date buckets move with the clock.
  function arranged(folder, fresh) {
    var listing = lists[folder], details = viewMode === "details", SG = sortGroup();
    var key = [folder, view.ign, view.dot, details, sortCol, sortDir, groupBy, nonDetailsDir, Object.keys(collapsed).join("/"), !!SG].join("\u0000");
    if (!fresh && arrangedMemo && arrangedMemo.listing === listing && arrangedMemo.key === key) return arrangedMemo.value;
    var entries = listing ? (listing.entries || []).filter(function (e) { return showsEntry(e, view); }) : [], value;
    if (!SG) value = { all: entries, shown: entries, groups: null };
    else {
      var spec = details ? SG.normalizeSortSpec(sortCol, sortDir) : { col: "name", dir: nonDetailsDir };
      if (details && groupBy === "date") {
        var groups = SG.groupByDate(entries, spec, Date.now(), uiLocale(), typeLabels()), shown = [];
        groups.forEach(function (g) { if (!collapsed[g.key]) shown = shown.concat(g.items); });
        value = { all: entries, shown: shown, groups: groups };
      } else {
        var sorted = SG.sortEntries(entries, spec, uiLocale(), typeLabels());
        value = { all: sorted, shown: sorted, groups: null };
      }
    }
    arrangedMemo = { listing: listing, key: key, value: value };
    return value;
  }
  function visiblePaths() {
    return arranged(dir).shown.map(function (e) { return joinRel(dir, e.name); });
  }
  // Batch actions follow displayed order; the public selection stays primary.
  function selections() {
    if (!info) return [];
    if (viewMode === "column" || directoriesOnly) return selection() ? [selection()] : [];
    var paths = visiblePaths().filter(function (p) { return sels.indexOf(p) >= 0; });
    return paths.length ? paths.map(entrySelection) : sel === null && selection() ? [selection()] : [];
  }
  function sendSelections(values) {
    if (h.send) values.forEach(function (s) { h.send(s.session ? s.path : s.absolute); });
  }
  function paintSelection() {
    Array.prototype.forEach.call(ui.directory.querySelectorAll(".fentry"), function (n) {
      var path = n.getAttribute("data-entry"), on = sels.indexOf(path) >= 0 || !!(viewMode === "column" && (dir === path || dir.indexOf(path + "/") === 0));
      n.classList.toggle("sel", on); n.setAttribute("aria-selected", String(on));
    });
    Object.keys(rowEls).forEach(function (path) {
      rowEls[path].classList.toggle("sel", path === sel); rowEls[path].setAttribute("aria-selected", String(path === sel));
    });
  }
  function selectPaths(paths, primary) {
    sels = paths;
    sel = primary != null ? primary : paths.length ? paths[paths.length - 1] : null;
    paintSelection(); persistTabs(); notify("selection");
  }
  function clearSelection() { anchor = null; selectPaths([], null); }
  function notify(type) {
    var value = selection(), values = selections();
    if (ui.send) ui.send.disabled = !values.length || !h.send;
    if (ui.copy) ui.copy.disabled = !values.length || !h.copy;
    ui.selected.textContent = "";
    ui.selected.title = values.map(function (s) { return s.absolute; }).join("\n");
    if (values.length > 1) ui.selected.textContent = wsT("js.files.selected.count", values.length);
    else if (values.length) {
      ui.selected.appendChild(mk("span", "", wsT("js.files.selected") + " "));
      ui.selected.appendChild(mk("b", "", values[0].path.split("/").pop()));
      ui.selected.appendChild(mk("span", "", "  " + values[0].path));
    }
    if (!value && !directoriesOnly) return;
    subscribers[type].slice().forEach(function (fn) { fn(value, api); });
    if (h[type === "selection" ? "onSelection" : "onNavigate"]) h[type === "selection" ? "onSelection" : "onNavigate"](value, api);
  }
  function setAttachment(mount) {
    if (detachAttachment) detachAttachment();
    detachAttachment = null; ui.attachment.textContent = ""; ui.send = ui.copy = null;
    if (mount) { detachAttachment = mount(ui.attachment, api) || null; return; }
    ui.send = mk("button", "btn pr");
    ui.send.hidden = !h.send;
    ui.copy = mk("button", "btn");
    ui.send.innerHTML = licon("paperclip"); ui.send.appendChild(mk("span", "", wsT("js.files.send")));
    ui.copy.innerHTML = licon("copy"); ui.copy.appendChild(mk("span", "", wsT("js.files.copy")));
    [ui.send, ui.copy].forEach(function (b) { b.type = "button"; ui.attachment.appendChild(b); });
    ui.send.addEventListener("click", function () { sendSelections(selections()); });
    ui.copy.addEventListener("click", function () { if (h.copy) h.copy(selections().map(function (s) { return s.session ? s.path : s.absolute; }).join("\n")); });
    notify("selection");
  }
  function history() { return tabs[active] && tabs[active].history; }
  function resetHistory() {
    if (tabs[active]) tabs[active].history = { paths: [dir], index: 0 };
  }
  function traverseHistory(delta) {
    var hist = history(), index = hist ? hist.index + delta : -1;
    if (!hist || index < 0 || index >= hist.paths.length) return;
    navigate(hist.paths[index], null, null, { index: index });
  }
  function editPath() {
    if (destroyed || !info || !lists[dir]) return;
    ui.crumbs.hidden = true; ui.path.hidden = false; ui.path.value = dir;
    ui.path.focus(); ui.path.select();
  }
  function closePath(focus) {
    if (!ui.path || ui.path.hidden) return;
    ui.path.hidden = true; ui.crumbs.hidden = false;
    if (focus) ui.crumbs.focus();
  }
  function navigate(path, selected, focusPath, navigation) {
    if (destroyed) return;
    closeFolder(false);
    navigation = navigation || {};
    // Typed paths bypass storage sanitization and the listing cache: only
    // /fs/list may authorize them and return their canonical relative dir.
    path = navigation.typed ? path : cleanLocation(path);
    closePath(false);
    clearSearch();
    var g = gen, attempt = ++navAttempt;
    function accept(a) {
      if (g !== gen || attempt !== navAttempt) return;
      path = typeof a.dir === "string" ? a.dir : path;
      var hist = history();
      if (hist) {
        if (navigation.index != null) hist.index = navigation.index;
        else if (hist.paths[hist.index] !== path) {
          hist.paths = hist.paths.slice(0, hist.index + 1);
          hist.paths.push(path); hist.index++;
        }
      }
      lists[path] = a; dir = path; resetSelection(selected); cur = sel; contentTop = 0; collapsed = {};
      expandAncestors(); render();
      if (viewMode === "column" && focusPath != null) {
        focusColumn(focusPath);
        if (selected === path) {
          var columns = ui.directory.querySelectorAll(".fcolumn");
          if (columns.length) columns[columns.length - 1].scrollIntoView({ block: "nearest", inline: "nearest" });
        }
        columnLeft = ui.directory.scrollLeft;
      }
      persistTabs(); paintTabs(); notify("navigation");
      if (selected != null) notify("selection");
    }
    if (!navigation.typed && navigation.index == null && lists[path]) accept(lists[path]);
    else listDir(path).then(accept, function (err) {
      if (g === gen && attempt === navAttempt) toast(wsT(err && err.status === 404 ? "js.files.root.refused" : "js.files.failed"));
    });
  }

  // fsGet asks a file browser route; it rejects with {status, text} on a
  // refusal, or the fetch's own error (an abort).
  function fsGet(route, params, signal) {
    var qs = Object.keys(params).filter(function (k) { return params[k] !== "" && params[k] != null; })
      .map(function (k) { return k + "=" + encodeURIComponent(params[k]); }).join("&");
    return fetch(routeBase + "fs/" + route + "?" + qs, { credentials: "same-origin", cache: "no-store", signal: signal }).then(function (r) {
      if (r.ok) return r.json();
      return r.text().then(function (t) { throw { status: r.status, text: (t || "").trim() }; });
    });
  }
  function listDir(dir, root) {
    return fsGet("list", { dir: dir, root: root === undefined ? rootAbs : root, marks: "0" }).then(function (a) {
      // The picker never puts files, symlinks or vanished folders into any view.
      return directoriesOnly ? Object.assign({}, a, { entries: (a.entries || []).filter(opens) }) : a;
    });
  }

  // A listing identity survives navigation but never a root/tab replacement.
  function reconcileMarks() {
    if (marksReconcile) return;
    marksReconcile = true;
    var schedule = window.requestAnimationFrame || function (fn) { Promise.resolve().then(fn); };
    schedule(function () {
      marksReconcile = false;
      if (destroyed || !paneVisible || !shows(el)) return;
      applyingMarks = true;
      try { render(); } finally { applyingMarks = false; }
    });
  }
  function patchMarks(folder, listing) {
    var entries = Object.create(null);
    (listing.entries || []).forEach(function (e) { entries[joinRel(folder, e.name)] = e; });
    [ui.tree, ui.directory].forEach(function (box) {
      Array.prototype.forEach.call(box.querySelectorAll("[data-path], [data-entry]"), function (row) {
        var path = row.getAttribute("data-entry") || row.getAttribute("data-path"), e = entries[path];
        if (!e) return;
        Array.prototype.forEach.call(row.querySelectorAll(".gmk"), function (m) { m.parentNode.removeChild(m); });
        row.classList.toggle("ign", !!e.ign);
        row.classList.toggle("gm", !!e.st);
        row.removeAttribute("aria-description");
        paintMarksState(row, listing);
        if (e.st) {
          var m = mk("span", e.st === "*" ? "gmk dot" : "gmk", e.st === "*" ? "" : e.st);
          m.title = stTitle(e.st); row.appendChild(m);
          row.setAttribute("aria-description", stTitle(e.st));
        }
      });
    });
  }
  function hydrateMarks() {
    if (!paneVisible || !shows(el) || destroyed) return;
    Object.keys(lists).filter(function (folder) {
      return folder === dir || folder === "" || open[folder] || (viewMode === "column" && columnDirs().indexOf(folder) >= 0);
    }).sort(function (a, b) { return a === dir ? -1 : b === dir ? 1 : 0; }).forEach(function (folder) {
      var listing = lists[folder];
      if (!listing.marksPending || listing._marksFlight || marksActive >= 3) return;
      var token = { rid: rid, root: rootAbs, generation: gen };
      if (overlayUnsupported) { listing.marksState = "unavailable"; return; }
      listing._marksFlight = token;
      marksActive++;
      listing.marksState = "pending";
      var root = rootAbs, requestedDir = listing.dir == null ? folder : listing.dir;
      function current() {
        return !destroyed && paneVisible && shows(el) && lists[folder] === listing &&
          token.rid === rid && token.root === rootAbs && token.generation === gen;
      }
      fsGet("git-marks", { dir: requestedDir, root: root }).then(function (overlay) {
        if (!current() || overlay.dir !== requestedDir) return;
        var before = (listing.entries || []).filter(function (e) { return showsEntry(e, view); }).map(function (e) { return e.name; }).join("\0");
        var oldMore = !!listing.more;
        var byName = Object.create(null);
        (listing.entries || []).concat(overlay.deleted || []).forEach(function (entry) {
          var e = entry, mark = overlay.marks && overlay.marks[e.name];
          delete e.st; delete e.ign;
          if (mark) Object.assign(e, mark);
          if (e.name === ".git") e.ign = true;
          if (!directoriesOnly || opens(e)) byName[e.name] = e;
        });
        var merged = Object.keys(byName).map(function (name) { return byName[name]; });
        merged.sort(function (a, b) {
          if (!!a.dir !== !!b.dir) return a.dir ? -1 : 1;
          var x = a.name.toLowerCase(), y = b.name.toLowerCase();
          return x < y ? -1 : x > y ? 1 : a.name < b.name ? -1 : a.name > b.name ? 1 : 0;
        });
        listing.more = !!(listing.more || overlay.more || merged.length > overlay.limit);
        listing.entries = merged.slice(0, overlay.limit);
        listing.repo = overlay.repo;
        listing.marksPending = false;
        listing.marksState = overlay.gitAllowed ? "ready" : "unavailable";
        var after = listing.entries.filter(function (e) { return showsEntry(e, view); }).map(function (e) { return e.name; }).join("\0");
        if ((overlay.deleted || []).length || before !== after || oldMore !== listing.more) reconcileMarks();
        else patchMarks(folder, listing);
      }, function (err) {
        if (err && (err.status === 404 || err.status === 405)) overlayUnsupported = true;
        if (!current()) return;
        listing.marksPending = false;
        listing.marksState = "unavailable";
        patchMarks(folder, listing);
      }).then(finish, finish);
      function finish() {
        marksActive--;
        if (listing._marksFlight === token) delete listing._marksFlight;
        hydrateMarks();
      }
    });
  }
  function paintMarksState(row, listing) {
    var state = listing && (listing.marksState || (listing.marksPending ? "pending" : "ready"));
    row.setAttribute("data-marks", state || "ready");
    if (state === "pending" || state === "unavailable") row.appendChild(mk("span", "gmk", state === "pending" ? "…" : "—"));
  }

  // --- View toggles, per root ------------------------------------------------
  function viewMap() {
    try { var m = JSON.parse(load(VIEW_KEY) || "{}"); return m && typeof m === "object" ? m : {}; } catch (e) { return {}; }
  }
  function readView() {
    var v = info ? viewMap()[info.root] : null;
    view = directoriesOnly ? { ign: true, dot: false } : { ign: v && typeof v.ign === "boolean" ? v.ign : true, dot: !!(v && v.dot) };
    ui.vIgn.checked = view.ign;
    ui.vDot.checked = view.dot;
  }
  function saveView() {
    if (info) save(VIEW_KEY, JSON.stringify(rememberView(viewMap(), info.root, view, Date.now(), VIEW_MAX)));
  }

  // --- the root --------------------------------------------------------------
  var rootsAttempt = 0, rootChoices = [], rootRows = [];
  // Lower scores win. A substring beats a scattered subsequence; within
  // either kind prefer tighter, earlier matches. Null means no match.
  function rootMatch(text, query) {
    text = (text || "").toLowerCase();
    var contiguous = text.indexOf(query);
    if (contiguous >= 0) return contiguous;
    var best = null;
    for (var start = 0; start < text.length; start++) {
      if (text[start] !== query[0]) continue;
      var end = start, q = 1;
      while (q < query.length && (end = text.indexOf(query[q], end + 1)) >= 0) q++;
      if (q !== query.length) continue;
      var score = 100000 + (end - start + 1 - query.length) * 100 + start;
      if (best == null || score < best) best = score;
    }
    return best;
  }
  function paintRootChoices() {
    ui.rCurrent.textContent = ""; ui.rChoices.textContent = ""; rootRows = [];
    var query = ui.rFilter.value.trim().toLowerCase(), groups = [[], []], pinned;
    function row(item, parent) {
      var b = mk("button", "froot-row" + (item.current ? " froot-row-current" : ""));
      b.type = "button"; b.title = item.root.path;
      b.setAttribute("aria-pressed", String(item.current));
      b.appendChild(mk("span", "froot-check", item.current ? "✓" : ""));
      b.appendChild(mk("span", "froot-name", item.name));
      var branch = mk("span", "froot-branch");
      branch.appendChild(mk("bdi", "", item.branch)); b.appendChild(branch);
      b.addEventListener("click", function () { if (local() && pop === ui.rootPop) applyRoot(item.index === 0 ? "" : item.root.path); });
      parent.appendChild(b); rootRows.push(b);
    }
    if (local() && !directoriesOnly) {
      rootChoices.forEach(function (root, index) {
        if (!root || typeof root.path !== "string") return;
        var name = root.path.replace(/[\\/]+$/, "").split(/[\\/]/).pop() || root.path;
        var branch = root.detached ? wsT("js.wt.detached") : root.branch || "";
        var current = info ? info.root === root.path : rootAbs ? rootAbs === root.path : index === 0;
        var item = { root: root, index: index, name: name, branch: branch, current: current, score: 0 };
        if (current) { pinned = item; return; }
        if (query) {
          var n = rootMatch(name, query), b = rootMatch(branch, query);
          if (n == null && b == null) return;
          item.score = n == null ? b : b == null ? n : Math.min(n, b);
        }
        groups[root.pooled ? 1 : 0].push(item);
      });
      // An arbitrary, validated folder need not appear in git's suggestions.
      if (!pinned && info) pinned = { root: { path: info.root }, index: rootAbs ? -1 : 0, name: info.name || info.root, branch: "", current: true };
      if (pinned) row(pinned, ui.rCurrent);
      groups.forEach(function (items, group) {
        if (query) items.sort(function (a, b) { return a.score - b.score || a.index - b.index; });
        if (group && items.length && groups[0].length) {
          var sep = mk("div", "froot-separator"); sep.setAttribute("role", "separator"); ui.rChoices.appendChild(sep);
        }
        items.forEach(function (item) { row(item, ui.rChoices); });
      });
    }
    ui.rCurrent.hidden = !ui.rCurrent.children.length;
    ui.rChoices.hidden = !ui.rChoices.children.length;
    ui.rFilter.hidden = !local() || directoriesOnly;
  }
  function loadRootChoices() {
    var attempt = ++rootsAttempt;
    rootChoices = []; paintRootChoices();
    if (!local() || directoriesOnly) return;
    // Suggestions are session-scoped, never scoped to the active alternate root.
    fsGet("worktrees", {}).then(function (a) {
      if (destroyed || attempt !== rootsAttempt || pop !== ui.rootPop || !local()) return;
      rootChoices = Array.isArray(a.roots) ? a.roots : [];
      paintRootChoices();
    }, function () { /* Older daemons or a failed read leave the free-text path usable. */ });
  }
  function paintBrowseRoots() {
    if (!ui.roots) return;
    var choices = [h.roots.home].concat(h.roots.volumes || []), current = info ? browsePath(rootAbs) : null, seen = {};
    // Up can land between home and a volume root; keep that location labeled.
    if (info) choices.push(info.abs || info.root);
    ui.roots.textContent = "";
    choices.forEach(function (path) {
      if (!path) return;
      var key = browsePath(path);
      if (seen[key]) return;
      seen[key] = true;
      var option = mk("option", "", h.roots.host + " · " + path);
      option.value = path; ui.roots.appendChild(option);
      if (key === current) ui.roots.value = path;
    });
  }
  function canCreateFolder() {
    return !destroyed && local() && (directoriesOnly || !!h.post) && !!info && !!lists[dir] && !rootPending;
  }
  function closeFolder(focus) {
    mkdirAttempt++; mkdirBusy = false;
    if (!ui.mkdir) return;
    ui.mkdir.hidden = true; ui.mkdirName.disabled = ui.mkdirSubmit.disabled = false;
    if (focus) ui.newFolder.focus();
  }
  function beginFolder() {
    if (!canCreateFolder() || mkdirBusy) return;
    clearSearch(); closeMenu(false); closePop(false);
    ui.mkdir.hidden = false; ui.mkdirName.value = ""; ui.mkdirError.textContent = "";
    ui.mkdirName.focus();
  }
  function submitFolder() {
    if (!canCreateFolder() || mkdirBusy || ui.mkdir.hidden) return;
    var name = ui.mkdirName.value;
    if (!name.trim() || name === "." || name === ".." || /[\\/\x00]/.test(name)) {
      ui.mkdirError.textContent = wsT("js.files.mkdir.invalid"); return;
    }
    var attempt = ++mkdirAttempt, g = gen, nav = navAttempt, parent = dir, root = rootAbs;
    mkdirBusy = true; ui.mkdirName.disabled = ui.mkdirSubmit.disabled = true; ui.mkdirError.textContent = "";
    function current() { return !destroyed && attempt === mkdirAttempt && g === gen && nav === navAttempt && root === rootAbs && parent === dir; }
    function failed(err) {
      if (!current()) return;
      mkdirBusy = false; ui.mkdirName.disabled = ui.mkdirSubmit.disabled = false;
      ui.mkdirError.textContent = (err && err.message) || wsT(err && err.status === 409 ? "js.files.mkdir.exists" : err && err.status === 400 ? "js.files.mkdir.invalid" : err && err.status === 403 ? "js.files.mkdir.refused" : "js.files.failed");
      ui.mkdirName.focus();
    }
    var body = { dir: parent, name: name }; if (root) body.root = root;
    fetch(routeBase + "fs/mkdir", {
      method: "POST", credentials: "same-origin", cache: "no-store",
      headers: { "Content-Type": "application/json" }, body: JSON.stringify(body)
    }).then(function (r) {
      if (r.ok) return;
      return r.text().then(function (t) { var v; try { v = JSON.parse(t); } catch (e) {} throw { status: r.status, message: v ? (typeof v.error === "string" ? v.error : "") : t.trim() }; });
    }).then(function () {
      if (!current()) return;
      return listDir(parent).then(function (a) {
        if (!current()) return;
        lists[parent] = a; if (!parent) info = a;
        var path = joinRel(parent, name);
        // A newly created dot folder must remain visible under Hide dot files.
        if (name.charAt(0) === ".") { view.dot = false; ui.vDot.checked = false; saveView(); }
        if ((a.entries || []).some(function (e) { return e.name === name && e.ign; })) { view.ign = true; ui.vIgn.checked = true; saveView(); }
        resetSelection(path); cur = path;
        closeFolder(false); render(); persistTabs(); notify("selection");
        var entry = Array.prototype.find.call(ui.directory.querySelectorAll(".fentry"), function (n) { return n.getAttribute("data-entry") === path; });
        if (entry) { entry.scrollIntoView({ block: "nearest", inline: "nearest" }); entry.focus({ preventScroll: true }); }
      }, function () {
        if (!current()) return;
        closeFolder(false); refresh(); toast(wsT("js.files.mkdir.refresh"));
      });
    }).catch(failed);
  }
  function paintHead() {
    ui.newFolder.hidden = !local() || (!directoriesOnly && !h.post);
    ui.newFolder.disabled = !canCreateFolder();
    ui.rootBtn.disabled = directoriesOnly || !local();
    paintBrowseRoots();
    var name = info ? info.name || info.root : "";
    ui.root.textContent = name;
    ui.root.title = info ? info.root : "";
    ui.root.classList.toggle("alt", !!rootAbs);
    ui.crumbRoot.textContent = name;
    ui.rootBtn.title = (local() ? wsT("js.files.root.change") + " · " : "") + (info ? info.root : "");
    ui.crumbs.textContent = "";
    var parts = dir ? dir.split("/") : [];
    parts.forEach(function (part, i) {
      ui.crumbs.appendChild(mk("span", "fcrumb-sep", "/"));
      var b = mk("button", "fcrumb" + (i === parts.length - 1 ? " last" : ""), part);
      b.type = "button";
      b.title = parts.slice(0, i + 1).join("/");
      b.addEventListener("click", function () { navigate(parts.slice(0, i + 1).join("/")); });
      ui.crumbs.appendChild(b);
    });
    ui.up.disabled = !dir && !browseParent();
    ui.home.disabled = !dir && !(localBrowse() && h.roots.home && browsePath(rootAbs) !== browsePath(h.roots.home));
    var hist = history();
    ui.back.disabled = !hist || hist.index === 0;
    ui.forward.disabled = !hist || hist.index >= hist.paths.length - 1;
  }
  // useRoot makes a listing of a root's top folder the tree's root, with a
  // fresh tree.
  function useRoot(a, restore) {
    var saved = restore ? { dir: dir, selection: sel, scroll: contentTop, treeScroll: treeTop, columnLeft: columnLeft, columnScroll: columnScroll } : null;
    gen++; navAttempt++;
    closePath(false);
    clearTimeout(timer);
    abort();
    searchResult = null;
    ui.hits.textContent = "";
    hitsTop = 0;
    rootAbs = a.session ? "" : a.root;
    save(ROOT_KEY + rid, rootAbs || null);
    info = a;
    if (pop === ui.rootPop) paintRootChoices();
    lists = { "": a };
    open = {};
    resetSelection(null); cur = null;
    treeTop = 0; dir = ""; contentTop = 0; collapsed = {};
    if (!restore) resetHistory();
    columnLeft = saved ? saved.columnLeft : 0; columnScroll = saved ? saved.columnScroll : {}; ancestorLoads = {};
    readView();
    paintHead();
    render();
    function complete() {
      var hist = history();
      if (!hist || hist.paths[hist.index] !== dir) resetHistory();
      paintHead(); persistTabs(); paintTabs(); notify("navigation");
    }
    if (saved && saved.dir) {
      var g = gen, attempt = navAttempt;
      dir = saved.dir; resetSelection(saved.selection); contentTop = saved.scroll; treeTop = saved.treeScroll;
      paintHead();
      listDir(saved.dir).then(function (listing) {
        if (g !== gen || attempt !== navAttempt) return;
        lists[saved.dir] = listing; dir = saved.dir; resetSelection(saved.selection); contentTop = saved.scroll; treeTop = saved.treeScroll;
        ui.tree.scrollTop = treeTop; expandAncestors(); render(); complete();
      }, function () { if (g === gen && attempt === navAttempt) { dir = ""; resetSelection(null); render(); complete(); } });
    } else {
      if (saved) { resetSelection(saved.selection); contentTop = saved.scroll; treeTop = saved.treeScroll; ui.tree.scrollTop = treeTop; render(); }
      complete();
    }
    if (input().value) search(true);
  }
  // loadRoot lists the current root. A changed root the server refuses is
  // dropped for the session root.
  function loadRoot(restore) {
    var g = ++gen;
    status(wsT("js.files.loading"));
    listDir("").then(function (a) { if (g === gen) useRoot(a, restore); }, function (err) {
      if (g !== gen) return;
      if (rootAbs && !directoriesOnly) {
        rootAbs = "";
        save(ROOT_KEY + rid, null);
        toast(wsT("js.files.root.dropped"));
        dir = ""; resetSelection(null);
        loadRoot();
        return;
      }
      status(err && err.status === 404 ? wsT("js.files.missing") : wsT("js.files.failed"));
    });
  }
  // applyRoot tries another root and keeps the current one when the server
  // refuses it ("" is the session root).
  function applyRoot(path) {
    closeFolder(false);
    ui.rErr.textContent = "";
    // A candidate must not invalidate the active tree until accepted:
    // refusal still leaves its initial load and expansions usable.
    var attempt = ++rootAttempt;
    if (directoriesOnly) { rootPending = true; notify("navigation"); }
    listDir("", path).then(function (a) { if (attempt !== rootAttempt) return; rootPending = false; closePop(false); useRoot(a); }, function (err) {
      if (attempt !== rootAttempt) return;
      rootPending = false;
      ui.rErr.textContent = err && err.status === 404 ? wsT("js.files.root.refused") : wsT("js.files.failed");
      if (directoriesOnly) { paintHead(); notify("navigation"); toast(ui.rErr.textContent); }
    });
  }

