(function () {
  // The session rail's browser-side state, window.WsRail, for the session
  // page's script (dashboard.js) and the iframe shell's first paint:
  // per-session drafts, collapsed workspaces, worktrees and parents, ended
  // folds left open, and client-side marks (the viewed session's row,
  // the revive entry in flight), with the drag's refusal, re-find, and
  // swap-hold rules, the tree's drop zones (which the keyboard path's moves
  // and the context menu's "move under" read too), and the rail layout
  // route's answers. The daemon keeps the rows' order and tree, the stars,
  // and the workspace order (its rail layout, POST /rail/layout) and renders
  // the rail in that order; the page only reads a row's star and place from
  // it. The drafts and the collapsed and open sets are in localStorage
  // under ws.dashboard., through the store the caller passes ({ load(key),
  // save(key, value or null) }, which must not throw), so the page works
  // the same with storage absent; the retired local order and stars are
  // read there once, for the layout's import. The DOM helpers touch only
  // the elements they are given; the revive route and hand-off notice, the
  // popover and delete modal helpers at the end, and the approval card's
  // input preview after them, are pure.
  var DRAFT = "ws.dashboard.draft.", DRAFTS = "ws.dashboard.drafts";
  var STARS = "ws.dashboard.stars", COLLAPSED = "ws.dashboard.railcol";
  var ORDER = "ws.dashboard.railorder", WSORDER = "ws.dashboard.wsorder";
  var WTCOL = "ws.dashboard.railwtcol";
  var ENDED = "ws.dashboard.railended";
  // DRAFT_CAP bounds the sessions whose drafts are kept; the oldest saved
  // goes first.
  var DRAFT_CAP = 50;

  function parse(raw, def) {
    if (raw === null || raw === undefined) return def;
    try { var v = JSON.parse(raw); return v === null || v === undefined ? def : v; } catch (e) { return def; }
  }
  function strings(v) { return Array.isArray(v) ? v.filter(function (x) { return typeof x === "string"; }) : []; }
  function keys(o) { return o && typeof o === "object" ? Object.keys(o) : []; }

  // Admission drafts keep the original observation revision until the user
  // explicitly clears/reselects. A reload or server render is not fresh consent.
  function admissionDrafts(store) {
    var key = "ws.dashboard.worktree-admission.drafts";
    return {
      load: function () {
        var v = parse(store.load(key), []);
        return Array.isArray(v) ? v.filter(function (s) {
          return s && typeof s.repository === "string" && typeof s.path === "string" && typeof s.revision === "string" &&
            (s.action === "approve" || s.action === "reject" || s.action === "undo");
        }) : [];
      },
      save: function (v) { store.save(key, v.length ? JSON.stringify(v) : null); }
    };
  }

  // A draft is one session's unsent input and view state: text and
  // mentions ({start, end, text}) of the composer, sel its selection
  // ([start, end]), cmd its slash command selection ({name, args}: args a
  // string when the capsule holds them, else null), answers the board answers by item (readAnswers' shape,
  // topic notes among them), chips the answer chips, bmentions the board
  // mentions ({topic, id?, text}), wpicks and wconsoles the web card's
  // picked elements ({url, selector, text}) and console blocks ({url,
  // lines}), stagedActions the unsent board actions ({kind, topic, on, title}),
  // refs the images that
  // reference written attachment files ({ref, name, n}), lost the numbers
  // of the pasted images it could not keep, open the open details by key, and tab
  // the tab shown. emptyDraft reports one that holds nothing to restore.
  function emptyDraft(d) {
    if (!d || typeof d !== "object") return true;
    return !d.captureTransfer && !d.text && !d.cmd && !(d.cancelReceipts && d.cancelReceipts.length) && !(d.chips && d.chips.length) && !(d.bmentions && d.bmentions.length) && !(d.closeRequests && d.closeRequests.length) && !(d.stagedActions && d.stagedActions.length) &&
      !(d.wpicks && d.wpicks.length) && !(d.wconsoles && d.wconsoles.length) && !keys(d.answers).length && !(d.refs && d.refs.length) &&
      !(d.textRefs && d.textRefs.length) && !(d.textFiles && d.textFiles.length) && !(d.lostTextFiles && d.lostTextFiles.length) &&
      !(d.binFiles && d.binFiles.length) && !(d.lostBinFiles && d.lostBinFiles.length) && !(d.lost && d.lost.length) && !keys(d.open).length && (!d.tab || d.tab === "convo");
  }

  // drafts is the draft store: load(rid), save(rid, draft) (an empty draft
  // clears), and clear(rid). Saves return the storage adapter's write result
  // (false means failure). Beyond cap sessions the oldest saved is dropped.
  function drafts(store, cap) {
    cap = cap || DRAFT_CAP;
    function index() { return strings(parse(store.load(DRAFTS), [])); }
    function clear(rid) {
      var saved = store.save(DRAFT + rid, null);
      var ids = index(), rest = ids.filter(function (x) { return x !== rid; });
      if (rest.length !== ids.length) store.save(DRAFTS, rest.length ? JSON.stringify(rest) : null);
      return saved;
    }
    return {
      load: function (rid) {
        var d = parse(store.load(DRAFT + rid), null);
        return d && typeof d === "object" && !Array.isArray(d) ? d : null;
      },
      save: function (rid, d) {
        if (emptyDraft(d)) return clear(rid);
        // Interrupted empty capture exits need an exact token+hash proof, but
        // have no ordinary content to admit or to evict another session for.
        if (d.captureTransfer && emptyDraft(Object.assign({}, d, { captureTransfer: null })))
          return store.save(DRAFT + rid, JSON.stringify(d));
        var ids = index().filter(function (x) { return x !== rid; });
        ids.push(rid);
        while (ids.length > cap) store.save(DRAFT + ids.shift(), null);
        store.save(DRAFTS, JSON.stringify(ids));
        return store.save(DRAFT + rid, JSON.stringify(d));
      },
      clear: clear
    };
  }

  // stripMarkers removes each image marker ("[Image #n]" and the space after
  // it) naming one of nums from text, moving the mentions after a removed
  // marker with the text and dropping one a removal cuts into.
  function stripMarkers(text, mentions, nums, sel) {
    var want = new Set(nums || []), cuts = [];
    function strip(mark, n, at) {
      if (!want.has(+n)) return mark;
      cuts.push([at, at + mark.length]);
      return "";
    }
    var re = /\[Image #([1-9][0-9]{0,5})\] ?/g;
    if (want.size) text = text.indexOf("<") < 0 ? text.replace(re, strip) :
      window.WsCapsules.replaceAttachmentMarkers(text, re, strip);
    function offset(pos) {
      var shift = 0;
      cuts.forEach(function (c) { if (c[0] < pos) shift += Math.min(pos, c[1]) - c[0]; });
      return pos - shift;
    }
    var kept = (mentions || []).filter(function (m) {
      return !cuts.some(function (c) { return c[0] < m.end && c[1] > m.start; });
    }).map(function (m) { return Object.assign({}, m, { start: offset(m.start), end: offset(m.end) }); });
    var out = { text: text, mentions: kept };
    if (Array.isArray(sel)) out.sel = sel.map(offset);
    return out;
  }

  // A set of strings kept as one JSON array: has(x), toggle(x) returning
  // the new state, put(x, on), list().
  function stringSet(store, key) {
    function list() { return strings(parse(store.load(key), [])); }
    function put(x, on) {
      var l = list(), i = l.indexOf(x);
      if ((i >= 0) === !!on) return;
      if (i >= 0) l.splice(i, 1); else l.push(x);
      store.save(key, l.length ? JSON.stringify(l) : null);
    }
    return {
      list: list,
      has: function (x) { return list().indexOf(x) >= 0; },
      toggle: function (x) {
        var on = list().indexOf(x) < 0;
        put(x, on);
        return on;
      },
      put: put
    };
  }
  // collapsed is the collapsed workspaces' paths; endedOpen the fold rows'
  // open lists, by FOLD_KEYS (marks).
  function collapsed(store) { return stringSet(store, COLLAPSED); }
  function wtCollapsed(store) { return stringSet(store, WTCOL); }
  function endedOpen(store) { return stringSet(store, ENDED); }

  // LEGACY are the retired local layout's keys (the starred sessions, the
  // sessions' drag order by reply-id, the workspaces' by path), and what
  // the import op calls each.
  var LEGACY = [[ORDER, "order"], [STARS, "stars"], [WSORDER, "wsorder"]];
  function legacyClear(store) { LEGACY.forEach(function (k) { store.save(k[0], null); }); }
  // legacyImport is the rail layout's import of the retired local layout
  // held in store, for a page whose rail reports the server layout empty
  // (empty); null when there is nothing to import. A server layout that
  // holds an entry wins: the local keys are cleared, never imported.
  function legacyImport(store, empty) {
    var body = { op: "import" }, any = false;
    LEGACY.forEach(function (k) {
      var v = strings(parse(store.load(k[0]), []));
      body[k[1]] = v;
      if (store.load(k[0]) !== null) any = true;
    });
    if (!any) return null;
    if (!empty) { legacyClear(store); return null; }
    return body;
  }
  // legacyDone takes the import's answer: an import applied, or one the
  // server did not apply (another browser's came first), clears the local
  // keys; any other answer (retry: the daemon has not read its registry
  // yet; an unreachable daemon) keeps them for a later load.
  function legacyDone(store, answer) {
    var a = answer || {};
    if (a.applied === true || a.reason === "not_applied") legacyClear(store);
  }

  // LAYOUT_REFUSALS maps the rail layout route's refusal reasons (the
  // layout* codes in rail_layout.go) to their strings; the drag's own
  // refusals (dropRefusal) and later the tree's and the keyboard's name
  // the same codes. layoutRefusal is a reason's string key, an unknown or
  // missing reason's the generic one.
  var LAYOUT_REFUSALS = {
    unknown: "js.rail.layout.unknown", ended: "js.rail.layout.ended", self: "js.rail.layout.self",
    depth: "js.rail.layout.depth", workspace: "js.rail.layout.workspace", group: "js.rail.layout.group",
    level: "js.rail.layout.level", stars: "js.rail.layout.stars", child: "js.rail.layout.child",
    toplevel: "js.rail.layout.toplevel", invalid: "js.rail.layout.invalid", retry: "js.rail.layout.retry",
    store: "js.rail.layout.store", hiring: "js.rail.layout.hiring",
    "missing-source": "js.rail.layout.missing-source",
    "not-detached": "js.rail.layout.not-detached",
    "root-position-required": "js.rail.layout.root-position-required",
    "hidden-target": "js.rail.layout.hidden-target",
    "missing-folder": "js.rail.layout.missing-folder",
    "missing-reference": "js.rail.layout.missing-reference",
    "unrepresentable": "js.rail.layout.unrepresentable",
    "edge": "js.rail.layout.edge",
    "folder-path": "js.rail.layout.folder-path",
    "label": "js.rail.layout.label",
    control: "js.rail.drag.control", child_life: "js.rail.drag.child",
    hosted: "js.rail.drag.hosted", blocked: "js.rail.drag.blocked"
  };
  function layoutRefusal(reason) {
    return LAYOUT_REFUSALS.hasOwnProperty(reason) ? LAYOUT_REFUSALS[reason] : LAYOUT_REFUSALS.invalid;
  }
  // staleRail reports a rail render (its HTML) older than the layout
  // generation min: its list's data-lgen is below it. A render without one
  // is never stale.
  function staleRail(html, min) {
    var m = /\bdata-lgen="([0-9]+)"/.exec(typeof html === "string" ? html : html && html.shell ? html.shell.join("") : "");
    return !!m && +m[1] < min;
  }

  function hasClass(el, c) { return (" " + (el.className || "") + " ").indexOf(" " + c + " ") >= 0; }
  function squadEligible(el) { return !!el && attr(el, "data-squad-eligible") === "1"; }
  function squadLeader(el) { return !!el && attr(el, "data-squad-leader") === "1"; }

  // markAttnResync flags a moved session row (or rows inside a moved container)
  // so attention.mark() re-syncs its CSS animation phase after DOM reinsertion.
  function markAttnResync(n) {
    if (!n) return;
    if (hasClass(n, "rs")) { n.wsAttnResync = true; return; }
    if (n.querySelectorAll) {
      Array.prototype.forEach.call(n.querySelectorAll(".rs"), function (r) { r.wsAttnResync = true; });
    }
  }

  // drop moves item (a live session row, worktree group or workspace section) next to
  // ref, a sibling of its kind, before it or (after) after it, and reports
  // whether it moved. It refuses a ref in another list (a session never
  // leaves its own group), a ref of another kind, an ended row, and the item itself.
  function drop(item, ref, after) {
    if (!item || !ref || item === ref || !item.parentNode || ref.parentNode !== item.parentNode) return false;
    var kind = hasClass(item, "rws") ? "rws" : hasClass(item, "rwt") ? "rwt" : "rs";
    if (!hasClass(ref, kind) || hasClass(item, "ended") || hasClass(ref, "ended")) return false;
    item.parentNode.insertBefore(item, after ? ref.nextSibling : ref);
    markAttnResync(item);
    return true;
  }

  // up is el or its nearest ancestor of class c, or null.
  function up(el, c) {
    for (var n = el; n; n = n.parentNode) if (hasClass(n, c)) return n;
    return null;
  }
  // dropRefusal names why a dragged session row cannot land where the
  // pointer is (over, the element under it), as a layout refusal reason
  // (LAYOUT_REFUSALS): "workspace" over another workspace, "group" over
  // another worktree than its own group's (a child's own is where it would
  // go top-level, not its parent's); "" anywhere else (its own group,
  // a header, the ended fold, or outside the list, where the drop takes the
  // nearest place). A workspace section is never refused.
  function dropRefusal(item, over) {
    if (!item || !over || hasClass(item, "rws")) return "";
    var ws = up(over, "rws");
    if (!ws) return "";
    if (ws !== up(item, "rws")) return "workspace";
    if (hasClass(item, "rwt")) return "";
    var wt = up(over, "rwt");
    if (wt && wt !== homeWt(item)) return "group";
    return "";
  }

  // The tree: a child row sits in its parent's children box (.rkids, the
  // parent row's next sibling, data-parent the parent's reply-id) and
  // carries data-g, the path of its own worktree group; a top-level row's
  // group is its worktree's (.rwt data-g), or its plain-folder workspace's
  // path. data-kids marks a stored parent (of a live or an ended child),
  // which never becomes a child; kcol marks a parent the page shows
  // collapsed (kidsCollapsed, the parents' reply-ids, per browser).
  var KIDS_COLLAPSED = "ws.dashboard.railkids";
  function kidsCollapsed(store) { return stringSet(store, KIDS_COLLAPSED); }
  function attr(el, k) { return el && el.getAttribute ? el.getAttribute(k) : null; }
  // The visible .rid may be only the leaf of a folder path.
  function fullName(row) {
    return attr(row?.querySelector?.(".drren"), "data-label") || attr(row, "data-rid") || "";
  }
  function kidsOf(row) {
    var k = row && row.nextSibling;
    return k && hasClass(k, "rkids") ? k : null;
  }
  function rowGroup(row) {
    var g = attr(row, "data-g");
    if (g !== null) return g;
    var wt = up(row, "rwt"), ws = up(row, "rws");
    return wt ? attr(wt, "data-g") || "" : attr(ws, "data-ws") || "";
  }
  // rowFacts is what a drop reads of a session row: its reply-id, its
  // workspace and group, live, its parent (a child's), kids (a stored
  // parent), and first, its first child while its children show.
  function rowFacts(row) {
    var box = row.parentNode, kids = kidsOf(row), ws = up(row, "rws"), kid1 = kids && !hasClass(row, "kcol") ?
      find(kids, function (child) { return hasClass(child, "rs"); }, true) : null;
    return {
      rid: attr(row, "data-rid") || "", ws: attr(ws, "data-ws") || "", group: rowGroup(row),
      live: !hasClass(row, "ended"), parent: box && hasClass(box, "rkids") ? attr(box, "data-parent") || "" : "",
      kids: attr(row, "data-kids") === "1",
      first: kid1 ? attr(kid1, "data-rid") || "" : ""
    };
  }
  // dropZone is where the dragged session row d lands over the row t (both
  // rowFacts) with the pointer at frac of t's height (0 its top, 1 its
  // bottom): { zone, ref, op }, op the layout op the drop posts and ref the
  // reply-id the zone is drawn against: the line before or after that row,
  // or (zone "child") the parent outlined. A place the route would refuse
  // is { refusal }, the route's reason code (LAYOUT_REFUSALS); d itself
  // and its own children are no target (null). The middle half of a valid
  // parent (top-level, live, d's workspace, d no parent itself) attaches d
  // as its last child, its quarters are before and after; any other row
  // splits in halves. A line among a parent's children attaches d there
  // (among its own siblings it moves); a line at the top level moves a
  // top-level row (its own group) or detaches a child (its own group only).
  // The line after a parent whose children show is the line before its
  // first child. An orphan shows top-level, so it is a target as one.
  // With halves every row splits in halves (no child zone): the pointer
  // drag's line, whose child zone arms only after a dwell.
  function dropZone(d, t, frac, halves) {
    if (!d || !t || !d.rid || t.rid === d.rid || t.parent === d.rid) return null;
    var parentOK = !t.parent && t.live && t.ws === d.ws && !d.kids;
    var zone = parentOK && !halves ? (frac < 0.25 ? "before" : frac > 0.75 ? "after" : "child") : (frac < 0.5 ? "before" : "after");
    if (zone === "child") return { zone: zone, ref: t.rid, op: { op: "attach", rid: d.rid, parent: t.rid } };
    if (zone === "after" && parentOK && t.first) {
      return dropZone(d, { rid: t.first, ws: t.ws, group: "", live: true, parent: t.rid, kids: false, first: "" }, 0);
    }
    if (!t.live) return { refusal: "ended" };
    if (t.ws !== d.ws) return { refusal: "workspace" };
    var op;
    if (t.parent) {
      if (d.kids) return { refusal: "depth" };
      op = d.parent === t.parent ? { op: "move", rid: d.rid } : { op: "attach", rid: d.rid, parent: t.parent };
    } else {
      if (t.group !== d.group) return { refusal: "group" };
      op = { op: d.parent ? "detach" : "move", rid: d.rid };
    }
    op[zone] = t.rid;
    return { zone: zone, ref: t.rid, op: op };
  }
  function rowsIn(box) {
    return box ? Array.prototype.filter.call(box.children, function (c) { return hasClass(c, "rs"); }) : [];
  }
  function nextRow(item) {
    for (var node = item.nextSibling; node; node = node.nextSibling) if (hasClass(node, "rs")) return node;
    return null;
  }
  // dropNoop reports a drop (z, from dropZone) that leaves the dragged row
  // item where it stands: a move right next to it, on the side it is on, or
  // an attach to its own parent while it is already the last child.
  function dropNoop(item, z) {
    if (z && typeof z.noop === "boolean") return z.noop;
    if (z && z.transfer) return false;
    var o = z && z.op;
    if (!o) return true;
    if (o.op === "move" && !hasClass(item.parentNode, "rkids")) {
      var plan = window.WsLabelFolders?.drag(item, item.parentNode)?.place(z.ref, z.zone === "after");
      if (plan) return !!(plan.noop || plan.refusal);
    }
    if (o.op === "attach" && !o.before && !o.after) {
      return hasClass(item.parentNode, "rkids") && attr(item.parentNode, "data-parent") === o.parent && !nextRow(item);
    }
    if (o.op !== "move") return false;
    if (z.anchor) return o.before ? nextRow(item) === z.anchor : nextRow(z.anchor) === item;
    var rows = rowsIn(item.parentNode), i = rows.indexOf(item);
    var j = -1;
    rows.forEach(function (r, k) { if (attr(r, "data-rid") === (o.before || o.after)) j = k; });
    return j >= 0 && (o.before ? j === i + 1 : j === i - 1);
  }
  // moveRow shows a tree drop at once: item (with its children's box) goes
  // before ref, after ref and its children (zone "after"), or last into
  // ref's children's box (zone "child"), which make() makes when ref has
  // none; a child keeps its own group (data-g), and a children's box it
  // leaves empty goes. It returns the undo, which puts every node back.
  function moveRow(item, ref, zone, make) {
    var restoreOrder = window.WsLabelFolders?.prepareMove(item, ref, zone);
    var undo = [], from = item.parentNode, kids = kidsOf(item), group = rowGroup(item), had = attr(item, "data-g");
    function put(n, box, next) {
      var p = n.parentNode, s = n.nextSibling;
      // A now-empty folder header may disappear before rollback. The next
      // projection restores the exact slot and adjacent children by ID.
      undo.push(function () { if (p) { p.insertBefore(n, s && s.parentNode === p ? s : null); markAttnResync(n); } else if (n.parentNode) n.parentNode.removeChild(n); });
      box.insertBefore(n, next);
      markAttnResync(n);
    }
    var box = ref.parentNode, next = ref;
    if (zone === "after") next = (kidsOf(ref) || ref).nextSibling;
    else if (zone === "child") {
      box = kidsOf(ref);
      if (!box) {
        box = make();
        box.setAttribute("data-parent", attr(ref, "data-rid") || "");
        put(box, ref.parentNode, ref.nextSibling);
      }
      next = null;
    }
    if (next === item) next = (kids || item).nextSibling;
    put(item, box, next);
    if (kids) put(kids, box, next);
    if (hasClass(box, "rkids")) {
      undo.push(function () { if (had === null) item.removeAttribute("data-g"); else item.setAttribute("data-g", had); });
      item.setAttribute("data-g", group);
    }
    if (from && from !== box && hasClass(from, "rkids") && !from.children.length) {
      var fp = from.parentNode, fs = from.nextSibling;
      undo.push(function () { fp.insertBefore(from, fs && fs.parentNode === fp ? fs : null); });
      fp.removeChild(from);
    }
    return function () {
      for (var i = undo.length - 1; i >= 0; i--) undo[i]();
      if (restoreOrder) restoreOrder();
    };
  }
  // homeWt is the worktree a session row's own group renders in: a
  // top-level row's own, a child's by its data-g; null in a plain-folder
  // workspace.
  function homeWt(item) {
    var box = item.parentNode;
    if (!box || !hasClass(box, "rkids")) return up(item, "rwt");
    var g = attr(item, "data-g") || "";
    return find(up(item, "rws"), function (n) { return hasClass(n, "rwt") && attr(n, "data-g") === g; });
  }
  // homeRows is the list a dragged row's top-level peers stand in, for a
  // drop over no row: a top-level row's own, a child's own group's (null
  // when that group lists no row).
  function homeRows(item) {
    var box = item.parentNode;
    if (!box || !hasClass(box, "rkids")) return box;
    var home = homeWt(item) || find(up(item, "rws"), function (n) { return hasClass(n, "wsbody"); });
    return home ? find(home, function (n) { return hasClass(n, "rsessions"); }, true) : null;
  }

  function gripEl(row) {
    return row ? find(row, function (n) { return hasClass(n, "drgrip"); }) : null;
  }
  function homeGroup(row) {
    var wt = homeWt(row);
    if (wt) return wt;
    var ws = up(row, "rws");
    return (ws && find(ws, function (n) { return hasClass(n, "wsbody"); })) || ws;
  }
  function nodeGroup(node) {
    if (!node) return null;
    if (hasClass(node, "rwt")) return node;
    var wt = up(node, "rwt");
    if (wt) return wt;
    if (hasClass(node, "rs")) return homeGroup(node);
    if (hasClass(node, "wsbody")) return node;
    var ws = hasClass(node, "rws") ? node : up(node, "rws");
    return (ws && find(ws, function (n) { return hasClass(n, "wsbody"); })) || ws;
  }
  function activeRowsBox(node) {
    var g = nodeGroup(node);
    if (!g) return null;
    return find(g, function (n) {
      return hasClass(n, "rsessions") && !up(n, "rended") && (hasClass(g, "rwt") || !up(n, "rwt"));
    }, true);
  }
  function groupKey(node) {
    var g = nodeGroup(node);
    if (!g) return "";
    var rws = hasClass(g, "rws") ? g : up(g, "rws");
    var ws = attr(rws, "data-ws") || "";
    return hasClass(g, "rwt") ? ws + "\0wt:" + (attr(g, "data-g") || "") : ws + "\0ws";
  }
  function rowSection(row) {
    if (!row) return "";
    var ed = up(row, "rended");
    if (ed) return attr(ed, "data-k") === "arch" ? "arch" : "del";
    if (hasClass(row, "archived")) return "arch";
    if (hasClass(row, "ended")) return "del";
    return "active";
  }
  function rowMeta(row) {
    if (!row) return null;
    var sec = rowSection(row), grip = gripEl(row), box = activeRowsBox(row);
    var rws = up(row, "rws");
    return {
      rid: attr(row, "data-rid") || "",
      section: sec,
      groupKey: groupKey(row),
      ws: attr(rws, "data-ws") || "",
      box: box,
      child: !!(row.parentNode && hasClass(row.parentNode, "rkids")) || attr(row, "data-g") !== null,
      hosted: !!(grip && attr(grip, "data-host") === "1"),
      hasProcess: !!(grip && attr(grip, "data-proc") === "1"),
      hasKids: attr(row, "data-kids") === "1",
      hasBg: !!(grip && attr(grip, "data-bg") === "1"),
      revive: grip ? (attr(grip, "data-revive") || "") : "",
      reviveBlocked: grip ? (attr(grip, "data-revive-blocked") || "") : "",
      storedChild: !!(grip && attr(grip, "data-stored-child") === "1"),
      retired: !!(grip && attr(grip, "data-retired") === "1"),
      wt: attr(up(row, "rwt"), "data-g") || ""
    };
  }
  function lifecycleEligibility(dm, canControl) {
    if (!dm) return { eligible: false, refusal: "unknown" };
    if (dm.child) return { eligible: false, refusal: "child_life" };
    if (!canControl) return { eligible: false, refusal: "control" };
    if (!dm.hosted) return { eligible: false, refusal: "hosted" };
    if (dm.section === "del") {
      if (dm.reviveBlocked) return { eligible: false, refusal: "blocked" };
      if (dm.revive !== "reopen") return { eligible: false, refusal: "hosted" };
    }
    return { eligible: true, refusal: "" };
  }
  function activeTopRows(box) {
    var out = [], kids = (box && box.children) || [];
    for (var i = 0; i < kids.length; i++) {
      var c = kids[i];
      if (hasClass(c, "rs") && !hasClass(c, "ended") && !hasClass(c, "archived")) out.push(c);
    }
    return out;
  }
  function restoreOp(dm, targetRow, frac, activeRows) {
    var topRows = activeRows || [], tgt = targetRow || null;
    var f = typeof frac === "number" ? frac : 1;
    if (tgt && tgt.parentNode && hasClass(tgt.parentNode, "rkids")) {
      var pid = attr(tgt.parentNode, "data-parent") || "";
      tgt = null;
      for (var i = 0; i < topRows.length; i++) {
        if ((attr(topRows[i], "data-rid") || "") === pid) { tgt = topRows[i]; f = 1; break; }
      }
    }
    if (!topRows.length) {
      var fallbackOp = dm.storedChild ? { op: "detach", rid: dm.rid } : null;
      return { op: fallbackOp, ref: null, after: false, boxTop: true };
    }
    var ref = null, after = false;
    for (var j = 0; j < topRows.length; j++) {
      if (topRows[j] === tgt) { ref = tgt; after = f >= 0.5; break; }
    }
    if (!ref) {
      if (f <= 0) { ref = topRows[0]; after = false; }
      else { ref = topRows[topRows.length - 1]; after = true; }
    }
    var refId = attr(ref, "data-rid") || "";
    var op = { op: dm.storedChild ? "detach" : "move", rid: dm.rid };
    if (after) op.after = refId; else op.before = refId;
    return { op: op, ref: ref, after: after, boxTop: false };
  }
  function lifecycleDrop(dm, target, opts) {
    opts = opts || {};
    var canControl = !!opts.canControl;
    var elig = lifecycleEligibility(dm, canControl);
    if (!target) {
      if (dm && dm.section !== "active" && !elig.eligible) return { refusal: elig.refusal };
      return null;
    }
    if (dm.section === "active" && target.section === "active") return null;
    if (dm.section !== "active" && !elig.eligible) {
      if (target.groupKey && dm.groupKey !== target.groupKey) {
        var tWs0 = target.groupKey.split("\0")[0];
        return { refusal: dm.ws !== tWs0 ? "workspace" : "group" };
      }
      return { refusal: elig.refusal };
    }
    if (target.groupKey && dm.groupKey !== target.groupKey) {
      var tWs = target.groupKey.split("\0")[0];
      return { refusal: dm.ws !== tWs ? "workspace" : "group" };
    }
    if (dm.section === target.section) return { noop: true, refusal: "" };
    if (!elig.eligible) return { refusal: elig.refusal };
    var enc = encodeURIComponent(dm.rid);
    if (target.section === "arch") {
      if (dm.section === "del") {
        return { action: "reopen-archive", rid: dm.rid, url: "/agents/" + enc + "/reopen", body: { hidden: true }, targetSection: "arch" };
      }
      return { action: "archive", rid: dm.rid, url: "/agents/" + enc + "/hide", body: {}, targetSection: "arch" };
    }
    if (target.section === "del") {
      return { action: "delete", rid: dm.rid, targetSection: "del" };
    }
    if (target.section === "active") {
      var rp = restoreOp(dm, target.targetRow, target.frac, opts.activeRows);
      if (dm.section === "arch") {
        return { action: "unarchive", rid: dm.rid, url: "/agents/" + enc + "/unhide", body: {}, targetSection: "active", restore: rp };
      }
      return { action: "reopen-active", rid: dm.rid, url: "/agents/" + enc + "/reopen", body: { hidden: false }, targetSection: "active", restore: rp };
    }
    return { refusal: "unknown" };
  }
