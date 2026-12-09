/* explorer.js — the explorer pane UI for the Details sort / group mockup.
 * Talks to data only through MockApi.request("fs/list", ...) and to ordering /
 * formatting only through ExplorerSortGroup, so it ports into
 * files.js / files-views.js / files-dom.js without touching fixtures.
 *
 * State that survives view switches (owner decisions (3090)=a, (3091)=a):
 *   det      = { by, dir, group }   Details-only sort + grouping (kept while in other views)
 *   nameDir  = "asc" | "desc"       the only sort the non-Details views honour
 * Sorting and grouping are 100% client side — no refetch.
 */
(function () {
  "use strict";
  var SG = window.ExplorerSortGroup, API = window.MockApi;
  var VIEWS = ["details", "list", "icon", "gallery", "column"];
  var VIEW_LABEL = { details: "자세히", list: "목록", icon: "아이콘", gallery: "갤러리", column: "열" };
  var VIEW_ICON = { details: "rows-3", list: "list", icon: "layout-grid", gallery: "images", column: "columns-3" };
  var COLS = [["name", "이름"], ["mtime", "수정한 날짜"], ["type", "유형"], ["size", "크기"]];
  var DEFAULT_DIR = { name: "asc", type: "asc", mtime: "desc", size: "desc" };
  var COL_LABEL = { name: "이름", mtime: "수정한 날짜", type: "유형", size: "크기" };

  var ICONS = {
    folder: '<path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"/>',
    "folder-open": '<path d="m6 14 1.5-2.9A2 2 0 0 1 9.24 10H20a2 2 0 0 1 1.94 2.5l-1.54 6a2 2 0 0 1-1.95 1.5H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h3.9a2 2 0 0 1 1.69.9l.81 1.2a2 2 0 0 0 1.67.9H18a2 2 0 0 1 2 2v2"/>',
    "folder-plus": '<path d="M12 10v6"/><path d="M9 13h6"/><path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"/>',
    file: '<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/>',
    "file-text": '<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="M10 9H8"/><path d="M16 13H8"/><path d="M16 17H8"/>',
    "file-code": '<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="m10 13-2 2 2 2"/><path d="m14 17 2-2-2-2"/>',
    "file-symlink": '<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="m10 18 3-3-3-3"/>',
    image: '<rect width="18" height="18" x="3" y="3" rx="2"/><circle cx="9" cy="9" r="2"/><path d="m21 15-3.09-3.09a2 2 0 0 0-2.82 0L6 21"/>',
    archive: '<rect width="20" height="5" x="2" y="3" rx="1"/><path d="M4 8v11a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8"/><path d="M10 12h4"/>',
    "chevron-right": '<path d="m9 18 6-6-6-6"/>', "chevron-down": '<path d="m6 9 6 6 6-6"/>', "chevron-up": '<path d="m18 15-6-6-6 6"/>',
    house: '<path d="M15 21v-8a1 1 0 0 0-1-1h-4a1 1 0 0 0-1 1v8"/><path d="M3 10a2 2 0 0 1 .709-1.528l7-5.999a2 2 0 0 1 2.582 0l7 5.999A2 2 0 0 1 21 10v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>',
    "chevrons-down-up": '<path d="m7 20 5-5 5 5"/><path d="m7 4 5 5 5-5"/>',
    "refresh-cw": '<path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/><path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16"/><path d="M8 16H3v5"/>',
    "sliders-horizontal": '<line x1="21" x2="14" y1="4" y2="4"/><line x1="10" x2="3" y1="4" y2="4"/><line x1="21" x2="12" y1="12" y2="12"/><line x1="8" x2="3" y1="12" y2="12"/><line x1="21" x2="16" y1="20" y2="20"/><line x1="12" x2="3" y1="20" y2="20"/><line x1="14" x2="14" y1="2" y2="6"/><line x1="8" x2="8" y1="10" y2="14"/><line x1="16" x2="16" y1="18" y2="22"/>',
    "external-link": '<path d="M15 3h6v6"/><path d="M10 14 21 3"/><path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"/>',
    "rows-3": '<rect width="18" height="18" x="3" y="3" rx="2"/><path d="M21 9H3"/><path d="M21 15H3"/>',
    list: '<path d="M3 12h.01"/><path d="M3 18h.01"/><path d="M3 6h.01"/><path d="M8 12h13"/><path d="M8 18h13"/><path d="M8 6h13"/>',
    "layout-grid": '<rect width="7" height="7" x="3" y="3" rx="1"/><rect width="7" height="7" x="14" y="3" rx="1"/><rect width="7" height="7" x="14" y="14" rx="1"/><rect width="7" height="7" x="3" y="14" rx="1"/>',
    images: '<path d="M18 22H4a2 2 0 0 1-2-2V6"/><path d="m22 13-1.296-1.296a2.41 2.41 0 0 0-3.408 0L11 18"/><circle cx="12" cy="8" r="2"/><rect width="16" height="16" x="6" y="2" rx="2"/>',
    "columns-3": '<rect width="18" height="18" x="3" y="3" rx="2"/><path d="M9 3v18"/><path d="M15 3v18"/>',
    search: '<circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/>',
    info: '<circle cx="12" cy="12" r="10"/><path d="M12 16v-4"/><path d="M12 8h.01"/>'
  };
  function icon(name) { return '<svg class="li" viewBox="0 0 24 24" aria-hidden="true">' + (ICONS[name] || ICONS.file) + "</svg>"; }
  function kindIcon(e) {
    if (e.dir) return "folder";
    if (e.link) return "file-symlink";
    var x = e.name.indexOf(".") >= 0 ? e.name.split(".").pop().toLowerCase() : "";
    if (/^(png|jpe?g|gif|webp|svg)$/.test(x)) return "image";
    if (/^(py|js|json|yaml|yml|go|ts)$/.test(x)) return "file-code";
    if (/^(gz|zip|tar|parquet)$/.test(x)) return "archive";
    if (/^(md|txt|log|csv|pdf|docx)$/.test(x)) return "file-text";
    return "file";
  }
  function esc(s) { return String(s).replace(/[&<>"]/g, function (c) { return { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]; }); }
  function fmtCount(n) { return n.toLocaleString("en-US"); }

  var TREE = [
    [0, "devenv", "house", false], [1, "agents-plugin-tool", "folder", false], [1, "ai-docs", "folder-open", true],
    [2, "assets", "folder", false], [2, "manuals", "folder", false], [2, "reports", "folder-open", "cur"], [1, "scripts", "folder", false]
  ];

  function create(host, opts) {
    opts = opts || {};
    var st = {
      view: "details", det: { by: null, dir: null, group: "none" }, nameDir: "asc", collapsed: {},
      ign: true, dot: false, sizeUnit: "auto", sel: [], pop: false, status: "loading", error: "", listing: null, scenario: "normal"
    };
    var ui = {}, gen = 0, subs = [];

    // ---- shell -------------------------------------------------------------
    function ibtn(name, label, cls) { return '<button type="button" class="ibtn ' + (cls || "") + '" title="' + label + '" aria-label="' + label + '">' + icon(name) + "</button>"; }
    host.innerHTML =
      '<section class="fpane fcard" aria-label="파일 탐색기" data-testid="pane">' +
      '<div class="fbar"><div class="fbar-ctl"><span class="fbar-sep"></span>' +
      ibtn("chevron-right", "뒤로", "fback") + ibtn("chevron-right", "앞으로", "fforward") + ibtn("chevron-up", "위로", "fup") + ibtn("house", "홈", "fhome") +
      '<div class="flocation"><button type="button" class="fcrumb fcrumb-root"><span>devenv</span>' + icon("chevron-down") + '</button>' +
      '<span class="fcrumb-trail"><span class="fcrumb-sep">/</span><button type="button" class="fcrumb">ai-docs</button><span class="fcrumb-sep">/</span><button type="button" class="fcrumb last">reports</button></span></div>' +
      '<div class="fhd">' + ibtn("chevrons-down-up", "모두 접기") + ibtn("refresh-cw", "새로 고침", "frefresh") + ibtn("sliders-horizontal", "보기", "fviewbtn") + ibtn("external-link", "카드로 열기") + "</div></div></div>" +
      '<div class="fsrow"><div class="fsr"><div class="fseg" role="group" aria-label="검색 대상"><button type="button" aria-pressed="true">이름</button><button type="button" aria-pressed="false">내용</button></div>' +
      '<span class="fi">' + icon("search") + '</span><input class="fq" type="text" spellcheck="false" autocomplete="off" aria-label="검색" placeholder="이름 검색  ( / )"></div>' +
      '<div class="fview-modes" role="group" aria-label="보기"></div>' + ibtn("folder-plus", "새 폴더", "fnew-folder") + "</div>" +
      '<div class="fworkspace"><div class="flist ftree" role="tree" aria-label="폴더 트리"></div><div class="fdirectory" role="listbox" tabindex="0" aria-label="폴더 내용" data-testid="directory"></div></div>' +
      '<div class="ffooter"><span class="fselection"></span><span class="fcap" hidden title="목록이 최대 2,000건으로 잘려, 정렬은 불러온 항목 안에서만 적용됩니다.">' + icon("info") + '<span>상위 2,000건 내 정렬</span></span></div>' +
      '<div class="fpop" role="dialog" aria-label="보기" hidden></div></section>';
    ui.pane = host.firstElementChild;
    ["fbar", "fview-modes", "ftree", "fdirectory", "fselection", "fcap", "fpop", "fviewbtn", "frefresh"].forEach(function (c) { ui[c] = ui.pane.querySelector("." + c); });
    ui.workspace = ui.pane.querySelector(".fworkspace");
    ui.viewBtn = ui.fviewbtn; ui.viewBtn.setAttribute("aria-haspopup", "dialog"); ui.viewBtn.setAttribute("aria-expanded", "false");
    ui.pop = ui.fpop; ui.box = ui.fdirectory; ui.cap = ui.fcap;
    ui.modes = VIEWS.map(function (v) {
      var b = document.createElement("button"); b.type = "button"; b.className = "ibtn"; b.title = VIEW_LABEL[v]; b.setAttribute("aria-label", VIEW_LABEL[v]);
      b.setAttribute("data-view", v); b.innerHTML = icon(VIEW_ICON[v]); ui["fview-modes"].appendChild(b); return b;
    });
    ui.ftree.innerHTML = '<div class="ftree-head">폴더</div>' + TREE.map(function (r) {
      return '<div class="fr' + (r[3] === "cur" ? " cur" : "") + '" style="padding-left:' + (4 + r[0] * 14) + 'px"><span class="ch' + (r[3] ? " open" : "") + '">' + (r[1] === "devenv" || r[3] ? icon("chevron-right") : icon("chevron-right")) + '</span><span class="fi">' + icon(r[2]) + '</span><span class="fn">' + r[1] + "</span></div>";
    }).join("");

    // ---- derived data ------------------------------------------------------
    function visibleEntries() {
      if (!st.listing) return [];
      return st.listing.entries.filter(function (e) { return (st.ign || !e.ign) && !(st.dot && e.name.charAt(0) === "."); });
    }
    // by === null means "no active sort": the listing keeps the server's natural
    // order (fs_routes.go sortEntries: folders first, then name, case-insensitive).
    function effectiveSort() { return st.view === "details" ? { by: st.det.by, dir: st.det.dir } : { by: "name", dir: st.nameDir }; }
    function arranged() {
      var s = effectiveSort(), vis = visibleEntries(), sorted = s.by ? SG.sortEntries(vis, s.by, s.dir) : vis;
      if (st.view === "details" && st.det.group === "date") {
        return { grouped: true, groups: SG.groupByDate(sorted, API.NOW_SEC, st.det.by === "mtime" && st.det.dir === "asc"), flat: sorted };
      }
      return { grouped: false, flat: sorted };
    }

    // ---- rendering ---------------------------------------------------------
    function rowHtml(e) {
      var det = st.view === "details", sel = st.sel.indexOf(e.name) >= 0;
      var cls = "fentry" + (sel ? " sel" : "") + (e.ign ? " ign" : "") + (e.dir ? " dir" : "");
      var ic = icon(kindIcon(e)), lead = ic;
      if (st.view === "gallery" && kindIcon(e) === "image" && !e.dir) lead = '<span class="fthumb">' + esc(SG.typeLabel(e)) + "</span>";
      var mark = e.st ? '<span class="gmk" data-st="' + esc(e.st) + '" title="git: ' + esc(e.st) + '">' + esc(e.st) + "</span>" : "";
      var h = '<div class="' + cls + '" role="option" aria-selected="' + sel + '" tabindex="0" data-entry="' + esc(e.name) + '" data-kind="' + (e.dir ? "dir" : "file") + '" title="' + esc(e.name) + '">' +
        '<span class="fi">' + lead + '</span><span class="fn"><span class="fnt">' + esc(e.name) + "</span>" + mark + "</span>";
      if (det) {
        h += '<span class="fdate">' + SG.formatDate(e.mtime) + '</span><span class="ftype">' + esc(SG.typeLabel(e)) + '</span><span class="fsize">' + (e.dir ? "" : SG.formatSize(e.size, st.sizeUnit)) + "</span>";
      }
      if (st.view === "column" && e.dir) h += '<span class="fcolumn-chevron">' + icon("chevron-right") + "</span>";
      return h + "</div>";
    }
    function headHtml() {
      var s = st.det;
      return '<div class="fdetail-head" role="row">' + COLS.map(function (c, i) {
        var active = s.by === c[0], cls = "fh fh-" + (c[0] === "mtime" ? "date" : c[0]);
        return '<button type="button" class="' + cls + '" role="columnheader" data-sort="' + c[0] + '" aria-sort="' + (active ? (s.dir === "asc" ? "ascending" : "descending") : "none") + '" ' +
          'title="' + c[1] + '(으)로 정렬' + (active ? (s.dir === DEFAULT_DIR[c[0]] ? " — 다시 누르면 " + (s.dir === "asc" ? "내림차순" : "오름차순") : " — 다시 누르면 정렬 해제") : "") + '">' +
          '<span class="fh-t">' + c[1] + '</span><span class="fsi" aria-hidden="true">' + (active ? (s.dir === "asc" ? "▲" : "▼") : "▲") + "</span></button>";
      }).join("") + "</div>";
    }
    function renderDirectory() {
      var box = ui.box, top = box.scrollTop;
      box.setAttribute("data-view", st.view);
      ui.workspace.setAttribute("data-view", st.view);
      box.removeAttribute("data-grouped");
      box.setAttribute("role", st.view === "column" ? "group" : "listbox");
      ui.modes.forEach(function (b) { b.setAttribute("aria-pressed", String(b.getAttribute("data-view") === st.view)); });
      if (st.status === "loading") { box.innerHTML = '<div class="fnote" role="status">불러오는 중…</div>'; return; }
      if (st.status === "error") { box.innerHTML = '<div class="fnote err" role="alert">' + esc(st.error) + '<button type="button" class="mk-btn" data-act="retry">다시 시도</button></div>'; return; }
      var a = arranged(), html = "", n = a.flat.length;
      if (st.view === "column") {
        var parent = ["assets", "manuals", "reports", "scripts"].map(function (nm) {
          return '<div class="fentry' + (nm === "reports" ? " sel" : "") + '" data-kind="dir"><span class="fi">' + icon("folder") + '</span><span class="fn"><span class="fnt">' + nm + '</span></span><span class="fcolumn-chevron">' + icon("chevron-right") + "</span></div>";
        }).join("");
        html = '<div class="fcolumn">' + parent + '</div><div class="fcolumn">' + a.flat.map(rowHtml).join("") + "</div>";
      } else {
        if (st.view === "details") html += headHtml();
        if (a.grouped) {
          box.setAttribute("data-grouped", "");
          html += a.groups.map(function (g) {
            var coll = !!st.collapsed[g.id];
            return '<section class="fgroup" data-bucket="' + g.id + '" data-collapsed="' + coll + '">' +
              '<button type="button" class="fgroup-hd" data-group="' + g.id + '" aria-expanded="' + !coll + '"><span class="fgc">' + icon("chevron-down") + '</span><span class="fgl">' + g.label + '</span><span class="fgn">(' + g.items.length + ')</span><span class="fgrule"></span></button>' +
              '<div class="fgroup-rows" role="presentation">' + g.items.map(rowHtml).join("") + "</div></section>";
          }).join("");
        } else html += a.flat.map(rowHtml).join("");
        if (!n) html += '<div class="fnote">빈 폴더입니다</div>';
        if (st.listing.more) html += '<div class="fnote" data-testid="more-note">더 많은 항목은 보이지 않습니다</div>';
        html += '<div class="fcount" data-testid="count">항목 ' + fmtCount(n) + "개</div>";
      }
      box.innerHTML = html; box.scrollLeft = 0; box.scrollTop = top;
    }
    function renderFooter() {
      var sel = st.sel;
      ui.fselection.innerHTML = sel.length === 1 ? "<b>" + esc(sel[0]) + "</b>" : sel.length > 1 ? "<b>" + sel.length + "개 항목</b> 선택됨" : "";
      ui.cap.hidden = !(st.listing && st.listing.more);
    }
    function sortLabel(s) { return s.by ? COL_LABEL[s.by] + (s.dir === "asc" ? " ▲" : " ▼") : "정렬 없음 (기본 순서)"; }
    function popHtml() {
      var det = st.view === "details", s = st.det, more = st.listing && st.listing.more;
      function seg(items, cur, attr, off) {
        return '<div class="fseg" role="group">' + items.map(function (it) {
          return '<button type="button" ' + attr + '="' + it[0] + '" aria-pressed="' + (cur === it[0]) + '"' + (off ? " disabled" : "") + ">" + it[1] + "</button>";
        }).join("") + "</div>";
      }
      var dirItems = [["asc", "오름차순 ↑"], ["desc", "내림차순 ↓"]];
      var h = '<div class="lb">보기</div>' +
        '<label class="opt"><input type="checkbox" data-opt="ign"' + (st.ign ? " checked" : "") + ">gitignore된 항목 보기</label>" +
        '<label class="opt"><input type="checkbox" data-opt="dot"' + (st.dot ? " checked" : "") + ">점(.)으로 시작하는 항목 숨기기</label>" +
        '<div class="fsep"></div><div class="fsec" data-sec="sort"><div class="lb">' + (det ? "정렬" : "이름 정렬") + "</div>";
      if (det) {
        h += seg(COLS, s.by, "data-sort-by") + seg(dirItems, s.dir, "data-sort-dir", !s.by) +
          '<div class="fhint">현재 <b>' + sortLabel(s) + "</b> · 열 머리글을 눌러도 같은 정렬이 적용됩니다(세 번째 클릭은 정렬 해제). 폴더는 항상 먼저 표시됩니다.</div>";
      } else {
        h += seg(dirItems, st.nameDir, "data-name-dir") +
          '<div class="fhint">이 보기에서는 <b>이름 정렬</b>만 적용됩니다. 자세히 보기의 정렬(<b>' + sortLabel(s) + (s.group === "date" ? ", 기간별" : "") + "</b>)은 그대로 유지됩니다.</div>";
      }
      h += "</div>";
      h += '<div class="fsep"></div><div class="fsec" data-sec="group" data-off="' + !det + '"><div class="lb">묶어보기</div>' +
        seg([["none", "없음 (기본값)"], ["date", "수정한 날짜 (기간별)"]], s.group, "data-group-by", !det) +
        (det ? "" : '<div class="fhint">자세히 보기에서만 사용할 수 있습니다.</div>') + "</div>";
      if (more) h += '<div class="fhint" data-testid="pop-cap">정렬은 불러온 <b>상위 2,000건</b> 안에서만 적용됩니다.</div>';
      return h;
    }
    function renderPop() {
      ui.pop.hidden = !st.pop;
      ui.viewBtn.setAttribute("aria-expanded", String(st.pop));
      if (!st.pop) return;
      var a = document.activeElement, key = null;
      if (a && ui.pop.contains(a)) {
        ["data-sort-by", "data-sort-dir", "data-name-dir", "data-group-by", "data-opt"].forEach(function (n) { if (a.hasAttribute && a.hasAttribute(n)) key = "[" + n + '="' + a.getAttribute(n) + '"]'; });
      }
      ui.pop.innerHTML = popHtml();
      var again = key && ui.pop.querySelector(key);
      if (again && !again.disabled) again.focus({ preventScroll: true });
    }
    function render() { renderDirectory(); renderFooter(); renderPop(); emit(); }
    function snapshot() {
      var s = effectiveSort();
      return { sortBy: s.by || "none", sortDir: s.dir || "none", groupBy: st.view === "details" ? st.det.group : "none", viewMode: st.view,
        detailsSort: st.det.by ? st.det.by + " " + st.det.dir : "none", detailsGroup: st.det.group, nameDir: st.nameDir, status: st.status, more: !!(st.listing && st.listing.more), count: visibleEntries().length };
    }
    function emit() { var s = snapshot(); subs.forEach(function (f) { f(s); }); }

    // ---- actions -----------------------------------------------------------
    function load() {
      var my = ++gen;
      st.status = "loading"; st.listing = null; st.sel = []; render();
      API.request("fs/list", { dir: "ai-docs/reports", scenario: st.scenario }).then(function (a) {
        if (my !== gen) return;
        st.listing = a; st.status = "ready"; render();
      }, function (err) {
        if (my !== gen) return;
        st.status = "error"; st.error = (err && err.message) || "목록을 읽지 못했습니다"; render();
      });
    }
    function sortBy(by) {
      // 3-state cycle: default dir -> reversed -> cleared (natural order) -> default dir ...
      if (st.det.by === by) {
        if (st.det.dir === DEFAULT_DIR[by]) st.det.dir = st.det.dir === "asc" ? "desc" : "asc";
        else { st.det.by = null; st.det.dir = null; }
      } else { st.det.by = by; st.det.dir = DEFAULT_DIR[by]; }
      render();
    }
    function setView(v) { st.view = v; if (v === "column") st.sel = []; render(); }

    ui.box.addEventListener("click", function (e) {
      var t = e.target, h = t.closest(".fh"), g = t.closest(".fgroup-hd"), r = t.closest(".fentry"), rt = t.closest("[data-act]");
      if (rt && rt.getAttribute("data-act") === "retry") { load(); return; }
      if (h) { sortBy(h.getAttribute("data-sort")); var again = ui.box.querySelector('.fh[data-sort="' + h.getAttribute("data-sort") + '"]'); if (again) again.focus({ preventScroll: true }); return; }
      if (g) { var id = g.getAttribute("data-group"); st.collapsed[id] = !st.collapsed[id]; renderDirectory(); var f = ui.box.querySelector('[data-group="' + id + '"]'); if (f) f.focus({ preventScroll: true }); emit(); return; }
      if (r && r.getAttribute("data-entry") && st.view !== "column") {
        var name = r.getAttribute("data-entry"), i = st.sel.indexOf(name);
        if (e.ctrlKey || e.metaKey) { if (i >= 0) st.sel.splice(i, 1); else st.sel.push(name); } else st.sel = [name];
        renderDirectory(); renderFooter(); emit();
      } else if (!r) { st.sel = []; renderDirectory(); renderFooter(); }
    });
    ui.box.addEventListener("keydown", function (e) {
      var r = e.target.closest && e.target.closest(".fentry");
      if (r && e.key === "Enter" && r.getAttribute("data-entry")) { r.click(); }
    });
    ui.modes.forEach(function (b) { b.addEventListener("click", function () { setView(b.getAttribute("data-view")); }); });
    ui.viewBtn.addEventListener("click", function () { st.pop = !st.pop; renderPop(); });
    ui.frefresh.addEventListener("click", load);
    ui.pop.addEventListener("change", function (e) {
      var k = e.target.getAttribute("data-opt");
      if (k) { st[k] = e.target.checked; renderDirectory(); renderFooter(); emit(); }
    });
    ui.pop.addEventListener("click", function (e) {
      var b = e.target.closest("button[data-sort-by], button[data-sort-dir], button[data-name-dir], button[data-group-by]");
      if (!b || b.disabled) return;
      if (b.hasAttribute("data-sort-by")) { var by = b.getAttribute("data-sort-by"); if (st.det.by !== by) { st.det.by = by; st.det.dir = DEFAULT_DIR[by]; } }
      else if (b.hasAttribute("data-sort-dir")) st.det.dir = b.getAttribute("data-sort-dir");
      else if (b.hasAttribute("data-name-dir")) st.nameDir = b.getAttribute("data-name-dir");
      else st.det.group = b.getAttribute("data-group-by");
      render();
    });
    // Document-level so Escape still closes after a section click re-rendered the popup.
    document.addEventListener("keydown", function (e) {
      if (e.key === "Escape" && st.pop) { e.preventDefault(); st.pop = false; renderPop(); ui.viewBtn.focus(); }
    });
    document.addEventListener("mousedown", function (e) {
      if (st.pop && !ui.pop.contains(e.target) && !ui.viewBtn.contains(e.target)) { st.pop = false; renderPop(); }
    }, true);

    return {
      reset: function (o) {
        o = o || {};
        st.scenario = o.scenario || st.scenario; st.view = "details"; st.nameDir = "asc"; st.collapsed = {}; st.pop = false;
        st.det = Object.assign({ by: null, dir: null, group: "none" }, o.det || {});
        load();
      },
      setSizeUnit: function (u) { st.sizeUnit = u; renderDirectory(); emit(); },
      state: snapshot,
      onChange: function (f) { subs.push(f); f(snapshot()); }
    };
  }

  window.ExplorerMock = { create: create };
})();
