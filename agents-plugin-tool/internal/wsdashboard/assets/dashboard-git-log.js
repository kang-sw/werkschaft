  // --- pooled worktrees: the Git page's region over the worktrees route ----
  // The page reads the pool cache-only (worktrees.go ?no_size=1): the list
  // draws at once with the sizes already measured, "—" for the rest, and no
  // disk walk starts. Only a full scan (the page's Refresh button) reads the
  // pool plainly, which measures the sizes, and while they are still
  // measured a second read waits for them. Leased worktrees come first,
  // shown active; idle ones group by profile. The cleanup button asks the
  // session to clean the pool up, then reads the list again. The dashboard
  // itself never removes a worktree.
  var wtlist = $("wtlist"), wtcount = $("wtcount"), wtnote = $("wtnote"), wtclean = $("wtclean"), wtSeq = 0, wtLast = null;
  function wtGet(query, done) {
    if (!window.fetch) { done(false, wsT("js.post.nobrowser")); return; }
    fetch("/s/" + rid + "/worktrees" + query, { credentials: "same-origin", cache: "no-store" }).then(function (r) {
      return r.text().then(function (s) {
        if (!r.ok) { done(false, s.trim() || "HTTP " + r.status); return; }
        try { done(true, JSON.parse(s)); } catch (e) { done(false, "malformed answer"); }
      });
    }, function () { done(false, wsT("js.post.unreachable")); });
  }
  // wtLoad reads the pool: cache-only, or (full) the measuring scan; done
  // (optional) hears the last read's pool, or null when it failed or a later
  // read replaced it.
  function wtLoad(full, done) {
    if (!wtlist) return;
    var seq = ++wtSeq;
    function end(pool) { if (done) done(seq === wtSeq ? pool : null); }
    if (!wtlist.firstChild) wtlist.textContent = wsT("js.wt.loading");
    wtGet(full ? "" : "?no_size=1", function (ok, pool) {
      if (seq !== wtSeq) { end(null); return; }
      if (!ok) { wtFail(pool); end(null); return; }
      wtDraw(pool, full && pool.sizing);
      if (!full || !pool.sizing) { end(pool); return; }
      wtGet("?wait=1", function (ok2, sized) {
        if (seq === wtSeq && ok2) wtDraw(sized, false);
        end(ok2 ? sized : null);
      });
    });
  }
  function wtFail(msg) {
    wtlist.textContent = "";
    wtlist.appendChild(mk("div", "wtempty", wsT("js.wt.fail", msg)));
  }
  // mk makes an element of class cls holding text.
  function mk(tag, cls, text) {
    var e = doc.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    return e;
  }
  // wtSize is a byte count in decimal units, as the cleanup message gives it.
  function wtSize(n) {
    if (n < 1000) return n + " B";
    var v = n / 1000, i = 0;
    while (v >= 1000 && i < 3) { v /= 1000; i++; }
    return v.toFixed(1) + " " + "kMGT".charAt(i) + "B";
  }
  // wtAge is a coarse age: its largest unit only.
  function wtAge(ms) {
    var m = Math.max(0, Math.floor((Date.now() - ms) / 60000));
    if (m < 60) return m + "m";
    if (m < 48 * 60) return Math.floor(m / 60) + "h";
    return Math.floor(m / 1440) + "d";
  }
  function wtStamp(ms) { return new Date(ms).toLocaleString(wsI18n.lang); }
  // wtRow draws one worktree; a size not measured shows "…" while a scan
  // measures it, "—" otherwise.
  function wtRow(w, scanning) {
    var row = mk("div", "wtrow" + (w.leased ? " on" : "") + (w.quarantined ? " quar" : ""));
    row.title = w.path + (w.quarantined ? "\n" + wsT("js.wt.quarantined") : "");
    row.appendChild(mk("span", "wtdot"));
    row.appendChild(mk("b", "wtname", w.name));
    if (w.leased) {
      var br = mk("span", "wtbr", w.detached ? wsT("js.wt.detached") : w.branch);
      if (!w.detached) br.title = w.branch; // a long branch ellipsizes
      row.appendChild(br);
      if (w.holder) {
        var who = mk("span", "wtwho", w.holder);
        who.title = wsT("js.wt.holder", w.holder);
        row.appendChild(who);
      }
    }
    var at = w.leased ? w.acquired_at || w.active_at : w.active_at;
    if (at) {
      var age = mk("span", "wtage", wtAge(at));
      age.title = wsT(w.leased ? "js.wt.held" : "js.wt.unused", wtStamp(at));
      row.appendChild(age);
    }
    var size = mk("span", "wtsize" + (w.size == null ? (scanning ? " gp-wt-scan" : " gp-wt-none") : ""), w.size == null ? (scanning ? "…" : "—") : wtSize(w.size));
    if (w.size == null && !scanning) size.title = wsT("js.gp.wt.unsized");
    row.appendChild(size);
    return row;
  }
  // wtDraw draws the pool, kept as wtLast so a starting scan can redraw it
  // as measuring before its first answer.
  function wtDraw(pool, scanning) {
    wtLast = pool;
    var list = pool.worktrees || [], leased = [], groups = {}, order = [];
    list.forEach(function (w) {
      if (w.leased) { leased.push(w); return; }
      var p = w.profile || "?";
      if (!groups[p]) { groups[p] = []; order.push(p); }
      groups[p].push(w);
    });
    wtlist.textContent = "";
    wtlist.title = wsT("js.wt.pool", pool.pool || "");
    if (!list.length) wtlist.appendChild(mk("div", "wtempty", wsT("js.wt.empty")));
    if (leased.length) {
      var sec = mk("div", "wtsec on");
      leased.forEach(function (w) { sec.appendChild(wtRow(w, scanning)); });
      wtlist.appendChild(sec);
    }
    order.sort().forEach(function (p) {
      var sec = mk("div", "wtsec"), head = mk("div", "wtgrp");
      head.appendChild(mk("span", "wtprof", p));
      head.appendChild(mk("span", "chip", String(groups[p].length)));
      sec.appendChild(head);
      groups[p].forEach(function (w) { sec.appendChild(wtRow(w, scanning)); });
      wtlist.appendChild(sec);
    });
    if (wtcount) {
      wtcount.hidden = !list.length;
      wtcount.textContent = leased.length + "/" + list.length;
      wtcount.title = wsT("js.wt.count", leased.length, list.length);
    }
  }
  if (wtclean) wtclean.addEventListener("click", function () {
    if (wtclean.disabled) return;
    wtclean.disabled = true;
    if (wtnote) wtnote.textContent = "";
    post("worktrees/cleanup", {}, function (ok, res) {
      wtclean.disabled = false;
      if (wtnote) wtnote.classList.toggle("gp-ok", !!ok);
      if (!ok) { if (wtnote) wtnote.textContent = wsT("js.wt.cleanfail", res); return; }
      if (wtnote) wtnote.textContent = wsT("js.gp.wt.cleanasked");
      wtLoad(false);
    });
  });

  // --- git page: the action strip and the changed files over the git routes --
  // Each showing of the Git page asks the daemon to read the git badge again
  // and reads the changed files (gitdrawer.go): the standing line, then the
  // staged, unstaged, and untracked groups, which the graph shows as one
  // working-tree row (dashboard-gitpage-wt.js). Fetch, pull, and push post
  // to their routes (gitpush.go), one at a time: the pressed icon button
  // spins, says busy in its name and on the message line, and the others
  // wait; the daemon's refusal or git's failure shows on the page's message
  // line, a pull's "nothing to pull" as a plain note. Every answer reads the
  // files again, and the graph with them; the badge's own re-read arrives
  // through the stream (the git region, the page's data carrier).
  var gpRoot = $("gitpage"), gmsg = $("gmsg"), gSeq = 0, gBusy = false, gitLast = null, gDone = [];
  // One transport per session endpoint. Read the body once so coalesced
  // callers can independently consume it. Cooldowns are memory-only.
  var gitRequests = Object.create(null);
  var gitRequestClock = 0, gitRequestIdleCap = 32;
  function gitRequestPrune() {
    var idle = Object.keys(gitRequests).filter(function (key) {
      return !gitRequests[key].pending && !gitRequests[key].queued;
    }).sort(function (a, b) { return gitRequests[a].used - gitRequests[b].used; });
    idle.slice(0, Math.max(0, idle.length - gitRequestIdleCap)).forEach(function (key) { delete gitRequests[key]; });
  }
  function gitRequest(path, explicit) {
    if (!explicit && (doc.hidden || !gpShown())) return Promise.resolve(null);
    return gitRequestFor(rid, path, explicit);
  }
  function gitRequestFor(session, path, explicit) {
    var key = session + "/" + path.split("?")[0];
    var state = gitRequests[key] || (gitRequests[key] = { pending: null, queued: null, path: "", failures: 0, until: 0 });
    state.used = ++gitRequestClock;
    if (state.queued) return state.queuedPath === path ? state.queued : Promise.resolve(null);
    if (state.pending) {
      if (!explicit) return state.path === path ? state.pending : Promise.resolve(null);
      state.queuedPath = path;
      // Preserve refresh intent and session through body consumption or failure.
      function refresh() {
        state.queued = null;
        return gitRequestFor(session, path, true);
      }
      state.queued = state.pending.then(refresh, refresh);
      return state.queued;
    }
    if (explicit) { state.failures = 0; state.until = 0; }
    if (Date.now() < state.until) return Promise.resolve(null);
    state.path = path;
    var url = "/s/" + session + "/" + path;
    function failed() {
      state.failures = Math.min(state.failures + 1, 6);
      state.until = Date.now() + Math.min(30000, 1000 * Math.pow(2, state.failures - 1));
    }
    state.pending = Promise.resolve().then(function () {
      return fetch(url, { method: path === "git" ? "POST" : "GET", headers: explicit ? { "X-Git-Refresh": "1" } : {}, credentials: "same-origin", cache: "no-store" });
    }).then(function (r) {
      return r.text().then(function (body) {
        if (r.status >= 500) failed();
        else if (r.ok) { state.failures = 0; state.until = 0; }
        return { ok: r.ok, status: r.status, text: function () { return Promise.resolve(body); } };
      });
    }).catch(function (err) { failed(); throw err; }).finally(function () { state.pending = null; gitRequestPrune(); });
    return state.pending;
  }
  function gitOpened() {
    if (!gpRoot || !window.fetch || doc.hidden || !gpShown()) return;
    gitRequest("git", true).catch(function () {});
    gitLoad(null, true);
    glLoad(false, null, true);
  }
  // gitLoad reads the changed files; done (optional) hears once whether the
  // read drew (ok, err), a read a newer one replaced by the newer one's end.
  function gitLoad(done, explicit) {
    var seq = ++gSeq;
    if (done) gDone.push(done);
    function end(ok, err) {
      if (!ok) gitFail(err);
      gDone.splice(0).forEach(function (d) { d(ok, err); });
    }
    if (!window.fetch) { end(false, wsT("js.post.nobrowser")); return; }
    gitRequest("git/status", explicit).then(function (r) {
      if (!r) { if (seq === gSeq) gDone.splice(0).forEach(function (d) { d(false, ""); }); return; }
      return r.text().then(function (s) {
        if (seq !== gSeq) return;
        var v = null;
        if (r.ok) { try { v = JSON.parse(s); } catch (e) { s = "malformed answer"; } }
        if (!v) { end(false, s.trim() || "HTTP " + r.status); return; }
        gitDraw(v);
        end(true, "");
      });
    }).catch(function () { if (seq === gSeq) end(false, wsT("js.post.unreachable")); });
  }
  // gitFail says a failed read on the message line; the graph keeps its
  // working-tree row as it was.
  function gitFail(msg) { if (gmsg) gitMsg(wsT("js.git.fail", msg), true); }
  function gitDraw(v) {
    gitLast = v;
    gpRef(v);
    glWtSync(v);
  }
  function gitMsg(text, err) {
    gmsg.textContent = text || "";
    gmsg.classList.toggle("err", !!err);
    gmsg.hidden = !text;
  }
  // gitAct runs one action from its icon button: its name and title say
  // busy while it runs.
  function gitAct(btn) {
    if (gBusy || !window.fetch) return;
    var idle = [btn.title, btn.getAttribute("aria-label") || ""], busy = btn.getAttribute("data-busy");
    gBusy = true;
    q(".gact", gpRoot).forEach(function (b) { b.disabled = true; });
    btn.classList.add("busy");
    btn.setAttribute("aria-busy", "true");
    btn.title = busy;
    btn.setAttribute("aria-label", busy);
    gitMsg(busy);
    function done(text, err) {
      gBusy = false;
      q(".gact", gpRoot).forEach(function (b) { b.disabled = false; });
      btn.classList.remove("busy");
      btn.removeAttribute("aria-busy");
      btn.title = idle[0];
      btn.setAttribute("aria-label", idle[1]);
      gitMsg(text, err);
      gitLoad(null, true);
      glLoad(false, null, true);
      gpActed();
    }
    fetch("/s/" + rid + "/git/" + btn.getAttribute("data-git"), { method: "POST", credentials: "same-origin", cache: "no-store" }).then(function (r) {
      return r.text().then(function (t) {
        t = (t || "").trim();
        if (r.status === 204) done("", false);
        else if (r.ok) done(t, false);
        else done(t || "HTTP " + r.status, true);
      });
    }, function () { done(gmsg.getAttribute("data-lost"), true); });
  }
  if (gpRoot) gpRoot.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest(".gact");
    if (b && !b.disabled) gitAct(b);
  });

  // --- git page: the commit graph and the commit window ----------------------
  // The graph reads the session root's log a page at a time (gitlog.go, GET
  // git/log): every local branch, the upstreams they track, and detached
  // worktree HEADs, with the lanes the daemon laid out. A row's down
  // segments run from its node to the next row, so pages stack; the last
  // loaded row's run on dashed into the "more" row while a page remains.
  // The graph is read-only. It loads with the Git page and after each
  // action, never while hidden. A dirty working tree adds one row above
  // HEAD (glDraw). A row's hover shows its tooltip; a click (or Enter)
  // opens the commit window (GET git/commit/<oid>), a centred window over
  // the page: header, message, author and committer, copy-hash, parents (a
  // parent opens in the same window), the changed-file list, and the diff
  // viewer below; the working-tree row opens the same window on the working
  // tree, with a Refresh button in place of copy-hash.
  var glog = $("glog"), glrows = $("glrows"), glscroll = $("glscroll"), glcount = $("glcount");
  var GL_ROW = 28, GL_DX = 14, GL_X0 = 12, GL_MORE = 34;
  // frontier is the review ledger's frontier head (the Git page sets it):
  // its row keeps the Review Frontier mark.
  var gl = { commits: [], by: {}, width: 1, more: 0, page: 0, head: "", seq: 0, busy: false, loaded: false, tipRow: null, frontier: "", err: "" };
  function svgEl(tag, attrs) {
    var e = doc.createElementNS(SVGNS, tag);
    for (var k in attrs) if (Object.prototype.hasOwnProperty.call(attrs, k)) e.setAttribute(k, attrs[k]);
    return e;
  }
  function gIcon(name) {
    var s = svgEl("svg", { "class": "i", "aria-hidden": "true" });
    s.appendChild(svgEl("use", { href: "#i-" + name }));
    return s;
  }
  // luIcon is a vendored Lucide icon (the page's l- sprite), sized as gIcon's.
  function luIcon(name) {
    var s = svgEl("svg", { "class": "i li", "aria-hidden": "true" });
    s.appendChild(svgEl("use", { href: "#l-" + name }));
    return s;
  }
  function glX(col) { return GL_X0 + col * GL_DX; }
  function glY(i) { return i * GL_ROW + GL_ROW / 2; }
  function glLane(color) { return "var(--gl-" + (color % 8) + ")"; }
  // glAgo is a short age: minutes, hours, days, then the date.
  function glAgo(ms) {
    var m = Math.max(0, Math.round((Date.now() - ms) / 60000));
    if (m < 60) return m + "m";
    var h = Math.round(m / 60);
    if (h < 48) return h + "h";
    var d = Math.round(h / 24);
    return d < 60 ? d + "d" : new Date(ms).toLocaleDateString(wsI18n.lang);
  }
  function glRel(ms) {
    var a = glAgo(ms);
    return /^\d+[mhd]$/.test(a) ? wsT("js.ago", a) : a;
  }
  function glWhen(ms) { return new Date(ms).toLocaleString(wsI18n.lang); }
  // glHandle is the drawer handle's abbreviation (gitdrawer.go branchHandle)
  // for an upstream's branch part; the daemon sends it for local branches.
  function glHandle(name) {
    var segs = name.split("/"), h = { text: name };
    if (segs.length < 2 || (segs[0] !== "impl" && segs[0] !== "goal") || !segs[segs.length - 1]) return h;
    h.text = segs[segs.length - 1];
    segs.slice(0, -1).forEach(function (s) { if (s === "impl") h.impl = true; if (s === "goal") h.goal = true; });
    return h;
  }
  function glIcons(el, h) {
    if (h.goal) { var g = mk("span", "gh-goal"); g.appendChild(gIcon("trophy")); el.appendChild(g); }
    if (h.impl) { var m = mk("span", "gh-impl"); m.appendChild(gIcon("hammer")); el.appendChild(m); }
    if (!h.goal && !h.impl) el.appendChild(gIcon("branch"));
  }
  function glBase(path) {
    var p = path.replace(/[\\/]+$/, "");
    return p.slice(Math.max(p.lastIndexOf("/"), p.lastIndexOf("\\")) + 1) || p;
  }
  function glWt(el) { var w = mk("span", "wt"); w.appendChild(gIcon("folder")); el.appendChild(w); }
  // glProv draws a commit's harness/model provenance chip, or null when the
  // commit has none or neither field is set. The title lists the other
  // non-empty fields; all text goes through textContent / title.
  function glProv(c) {
    var p = c.provenance;
    if (!p) return null;
    var label = [p.harness, p.model].filter(Boolean).join(" \u00b7 ");
    if (!label) return null;
    var el = mk("span", "gl-prov", label);
    el.title = ["tier", "effort", "playbook", "wt", "kind", "branch"].filter(function (k) { return p[k]; })
      .map(function (k) { return k + ": " + p[k]; }).join("\n");
    if (!el.title) el.removeAttribute("title");
    return el;
  }

  // glPills draws a commit's ref labels: a local branch in its lane's colour
  // with its upstream folded in when that is on the same commit, an upstream
  // of its own otherwise, and a detached worktree HEAD.
  function glPills(c) {
    var out = [], refs = c.refs || [], folded = {};
    refs.forEach(function (r) {
      if (r.kind !== "branch" || !r.upstream) return;
      refs.forEach(function (u) { if (u.kind === "upstream" && u.name === r.upstream) folded[u.name] = r.name; });
    });
    refs.forEach(function (r) {
      var p, title = [];
      if (r.kind === "branch") {
        p = mk("span", "rf" + (r.head ? " head" : "") + (r.merged ? " merged" : ""));
        if (r.head) p.appendChild(mk("span", "hd", "HEAD"));
        glIcons(p, r);
        p.appendChild(mk("span", "t", r.text || r.name));
        if (r.ahead || r.behind) {
          var ab = mk("span", "ab");
          if (r.ahead) ab.appendChild(mk("b", "up", "↑" + r.ahead));
          if (r.behind) ab.appendChild(mk("b", "dn", "↓" + r.behind));
          p.appendChild(ab);
        }
        if (r.worktree) glWt(p);
        if (r.upstream && folded[r.upstream] === r.name) p.appendChild(mk("span", "ups", r.upstream.split("/")[0]));
        title.push(r.name);
        if (r.gone) title.push(wsT("js.git.ref.gone", r.upstream));
        else if (r.upstream) title.push(wsT("js.git.ref.upstream", r.upstream) + (r.ahead || r.behind ? " " + wsT("js.git.ref.ab", r.ahead || 0, r.behind || 0) : ""));
        else title.push(wsT("js.git.noupstream"));
        if (r.merged) title.push(wsT("js.git.ref.merged"));
      } else if (r.kind === "upstream") {
        if (folded[r.name]) return;
        var parts = r.name.split("/"), h = glHandle(parts.slice(1).join("/"));
        p = mk("span", "rf remote");
        glIcons(p, h);
        p.appendChild(mk("span", "t", parts[0] + "/" + h.text));
        title.push(r.name);
        if (r.of) title.push(wsT("js.git.ref.upof", r.of));
      } else {
        p = mk("span", "rf wtd" + (r.head ? " head" : ""));
        if (r.head) p.appendChild(mk("span", "hd", "HEAD"));
        glWt(p);
        p.appendChild(mk("span", "t", r.worktree ? glBase(r.worktree) : c.oid.slice(0, 7)));
        title.push(wsT("js.git.detached", c.oid.slice(0, 9)));
      }
      if (r.worktree) title.push(wsT("js.git.ref.worktree", r.worktree));
      if (r.head) title.push(wsT("js.git.ref.head"));
      p.style.setProperty("--lc", glLane(c.color));
      p.title = title.join("\n");
      out.push(p);
    });
    return out;
  }
  function glFail(msg, append) {
    // A failed further page keeps the rows already drawn and says so where
    // its "Load more" was.
    var more = append && gl.commits.length && q(".glmore", glrows)[0];
    if (more) { q(".glmore-b", more).forEach(function (b) { b.disabled = false; }); more.lastChild.textContent = wsT("js.git.log.fail", msg); return; }
    gl.commits = [];
    gl.more = 0;
    gl.err = msg;
    glDraw();
  }
  function glPath(x1, y1, x2, y2) { var m = (y1 + y2) / 2; return x1 === x2 ? "M" + x1 + " " + y1 + "V" + y2 : "M" + x1 + " " + y1 + "C" + x1 + " " + m + " " + x2 + " " + m + " " + x2 + " " + y2; }
  // glDraw draws every loaded row and one SVG of lanes and dots under them.
  // A dirty tree's row (glWtRow) takes HEAD's slot, the rows from there one
  // slot down; its hollow node runs dashed into HEAD's, from a stub lane
  // when a lane from above holds HEAD's column there, and stands alone at
  // the top when HEAD is not loaded. With no rows the note says why.
  function glDraw() {
    var cs = gl.commits, n = cs.length, keep = glscroll.scrollTop, wc = glWtCounts(gitLast);
    glTipHide();
    glrows.textContent = "";
    gl.by = {};
    var hi = wc.n && gl.head ? glFind(gl.head) : -1, at = wc.n ? Math.max(hi, 0) : -1, hc = hi >= 0 ? cs[hi].col : 0;
    var stub = hi > 0 && (cs[hi - 1].down || []).some(function (s) { return s.to === hc; });
    var note = gl.err ? wsT("js.git.log.fail", gl.err) : gl.busy ? wsT("js.git.log.loading") : gl.loaded ? wsT("js.git.log.empty") : "";
    function sl(i) { return at >= 0 && i >= at ? i + 1 : i; }
    glcount.hidden = !n;
    glcount.textContent = n + (gl.more ? "+" : "");
    var empty = !n && note ? mk("div", "gempty" + (gl.err ? " err" : ""), note) : null;
    if (!n && at < 0) { if (empty) glrows.appendChild(empty); return; }
    var w = glX(gl.width - (stub ? 0 : 1)) + 12, H = (n + (at >= 0 ? 1 : 0)) * GL_ROW;
    // The column stays wide enough for its header on a one-lane graph.
    glscroll.style.setProperty("--gw", Math.max(w, 52) + "px");
    var svg = svgEl("svg", { "class": "glsvg", width: w, height: H + GL_MORE, "aria-hidden": "true" });
    var lines = svgEl("g", {}), dots = svgEl("g", {}), frag = doc.createDocumentFragment();
    cs.forEach(function (c, i) {
      gl.by[c.oid] = c;
      if (i === at) frag.appendChild(glWtRow(wc));
      var last = i === n - 1;
      (c.down || []).forEach(function (s) {
        var a = { d: glPath(glX(s.from), glY(sl(i)), glX(s.to), last ? H + GL_MORE / 2 : glY(sl(i + 1))), stroke: glLane(s.color) };
        if (last) a["class"] = "cont";
        lines.appendChild(svgEl("path", a));
      });
      var x = glX(c.col), y = glY(sl(i)), lc = glLane(c.color), merge = c.parents.length > 1;
      var front = glIsFrontier(c.oid);
      if (c.oid === gl.head) dots.appendChild(svgEl("circle", { "class": "head", cx: x, cy: y, r: 8 }));
      if (front) dots.appendChild(svgEl("circle", { "class": "gp-ring", cx: x, cy: y, r: 10 }));
      if (c.remote) dots.appendChild(svgEl("circle", { "class": "rem", cx: x, cy: y, r: 4, stroke: lc }));
      else if (merge) dots.appendChild(svgEl("circle", { "class": "mg", cx: x, cy: y, r: 4, stroke: lc }));
      else dots.appendChild(svgEl("circle", { "class": "dot", cx: x, cy: y, r: 5, fill: lc }));
      var row = mk("div", "glr" + (merge ? " mg" : "") + (c.remote ? " rem" : "") + (front ? " gp-front" : "") + (c.oid === gw.oid && gw.back && !gw.back.hidden ? " sel" : ""));
      row.tabIndex = 0;
      row.setAttribute("data-i", String(i));
      row.appendChild(mk("span"));
      var sub = mk("span", "gls");
      if (front) {
        var fb = mk("span", "gp-rf-front");
        fb.appendChild(luIcon("shield-check"));
        fb.appendChild(mk("span", "", wsT("js.gp.frontier.badge")));
        fb.title = wsT("js.gp.frontier.title");
        sub.appendChild(fb);
      }
      glPills(c).forEach(function (p) { sub.appendChild(p); });
      var pv = glProv(c);
      if (pv) sub.appendChild(pv);
      sub.appendChild(mk("span", "glsub", c.subject));
      row.appendChild(sub);
      row.appendChild(mk("span", "gla", c.author));
      var t = mk("span", "glt", glAgo(c.time));
      t.title = glWhen(c.time);
      row.appendChild(t);
      row.appendChild(mk("span", "glh", c.oid.slice(0, 7)));
      frag.appendChild(row);
    });
    if (at >= 0) {
      if (!n) frag.appendChild(glWtRow(wc));
      var wx = glX(stub ? gl.width : hc), wy = glY(at), wl = hi >= 0 ? glLane(cs[hi].color) : "var(--wb-muted-fg)";
      if (hi >= 0) lines.appendChild(svgEl("path", { "class": "cont", d: glPath(wx, wy, glX(hc), glY(hi + 1)), stroke: wl }));
      dots.appendChild(svgEl("circle", { "class": "wt", cx: wx, cy: wy, r: 5, stroke: wl }));
    }
    if (empty) frag.appendChild(empty);
    if (gl.more) {
      var more = mk("div", "glmore"), b = mk("button", "btn glmore-b", wsT("js.git.log.more"));
      b.type = "button";
      b.disabled = gl.busy;
      more.appendChild(b);
      more.appendChild(mk("span", "", wsT("js.git.log.morenote", gl.page)));
      frag.appendChild(more);
    }
    svg.appendChild(lines);
    svg.appendChild(dots);
    frag.appendChild(svg);
    glrows.appendChild(frag);
    glscroll.scrollTop = keep;
  }
  // glIsFrontier tells whether oid is the review frontier's head (a full or
  // abbreviated id).
  function glIsFrontier(oid) {
    var f = gl.frontier;
    return !!f && f.length >= 7 && (oid === f || oid.indexOf(f) === 0 || f.indexOf(oid) === 0);
  }
  // glFind is the loaded row index of oid, or -1.
  function glFind(oid) {
    for (var i = 0; i < gl.commits.length; i++) if (gl.commits[i].oid === oid || gl.commits[i].oid.indexOf(oid) === 0) return i;
    return -1;
  }
  // glWalkTo finds oid in the log: the loaded rows first, then further
  // pages read one after another (at most cap of them), kept in memory and
  // drawn once after the walk. done(index) hears the row, or -1 when the
  // pages ran out, the cap was reached, or a read failed (msg). A later
  // read of the log cancels the walk.
  function gitRequestResetLog() {
    var state = gitRequests[rid + "/git/log"];
    if (state) { state.failures = 0; state.until = 0; }
  }
