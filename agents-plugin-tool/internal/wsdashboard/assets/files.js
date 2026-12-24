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
