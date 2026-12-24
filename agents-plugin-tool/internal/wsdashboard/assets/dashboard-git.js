  function glWalkTo(oid, cap, done) {
    var at = glFind(oid);
    if (at >= 0 || !window.fetch) { done(at); return; }
    gitRequestResetLog();
    var seq = ++gl.seq, pages = 0;
    gl.busy = true;
    function finish(i, msg) {
      if (seq !== gl.seq) return;
      gl.busy = false;
      glDraw();
      done(i, msg);
    }
    function next() {
      if (!gl.more || pages >= cap) { finish(-1); return; }
      pages++;
      gitRequest("git/log?offset=" + gl.more).then(function (r) {
        if (!r) { finish(-1); return; }
        return r.text().then(function (s) {
          if (seq !== gl.seq) return;
          var v = null;
          try { v = r.ok ? JSON.parse(s) : null; } catch (e) { v = null; }
          if (!v) { finish(-1, s.trim() || "HTTP " + r.status); return; }
          var from = gl.commits.length;
          gl.commits = gl.commits.concat(v.commits || []);
          gl.width = Math.max(gl.width, v.width || 1);
          gl.more = v.more || 0;
          for (var i = from; i < gl.commits.length; i++) if (gl.commits[i].oid === oid || gl.commits[i].oid.indexOf(oid) === 0) { finish(i); return; }
          next();
        });
      }).catch(function () { finish(-1, wsT("js.post.unreachable")); });
    }
    next();
  }
  // glTrim drops the rows past the first page (the page hid): the next
  // showing reads the log again from page one anyway.
  function glTrim() {
    // Always cancel an in-flight read or frontier walk, even before the
    // first page landed, so nothing reads while the page is hidden.
    gl.seq++;
    gl.busy = false;
    if (!gl.page || gl.commits.length <= gl.page) return;
    gl.commits = gl.commits.slice(0, gl.page);
    gl.more = gl.page;
    glDraw();
  }
  // glRowEl is the drawn row of index i.
  function glRowEl(i) { return glrows ? glrows.querySelector('.glr[data-i="' + i + '"]') : null; }
  // glLoad reads the first page again, or (append) the next one; done
  // (optional) hears whether that read drew.
  function glLoad(append, done, explicit) {
    function end(ok) { if (done) done(ok); }
    if (!glog || !window.fetch) { end(false); return; }
    // Hidden (narrow layout): read it again once it shows.
    if (!glog.offsetWidth) { if (!append) gl.loaded = false; end(false); return; }
    if (append && (!gl.more || gl.busy)) { end(false); return; }
    gl.loaded = true;
    var seq = ++gl.seq, offset = append ? gl.more : 0;
    gl.busy = true;
    if (append) q(".glmore-b", glrows).forEach(function (b) { b.disabled = true; });
    else { gl.err = ""; if (!gl.commits.length) glDraw(); }
    gitRequest("git/log" + (offset ? "?offset=" + offset : ""), explicit).then(function (r) {
      if (!r) { if (seq === gl.seq) { gl.busy = false; gl.loaded = false; end(false); } return; }
      return r.text().then(function (s) {
        if (seq !== gl.seq) return;
        gl.busy = false;
        if (!r.ok) { glFail(s.trim() || "HTTP " + r.status, append); end(false); return; }
        var v;
        try { v = JSON.parse(s); } catch (e) { glFail("malformed answer", append); end(false); return; }
        if (!append) { gl.commits = []; gl.width = 1; gl.page = (v.commits || []).length; }
        gl.commits = gl.commits.concat(v.commits || []);
        gl.width = Math.max(gl.width, v.width || 1);
        gl.more = v.more || 0;
        gl.head = v.head || "";
        glDraw();
        end(true);
      });
    }).catch(function () { if (seq === gl.seq) { gl.busy = false; glFail(wsT("js.post.unreachable"), append); end(false); } });
  }
  // The tooltip: subject, refs, author, age, short hash, under the row.
  var gltip = null;
  function glTipHide() { if (gltip) gltip.hidden = true; gl.tipRow = null; }
  function glTip(row) {
    if (row === gl.tipRow && gltip && !gltip.hidden) return;
    var c = !row.hasAttribute("data-worktree") && gl.commits[+row.getAttribute("data-i")];
    if (!c) { glTipHide(); return; }
    if (!gltip) { gltip = mk("div", "gltip"); gltip.hidden = true; doc.body.appendChild(gltip); }
    gl.tipRow = row;
    gltip.textContent = "";
    gltip.appendChild(mk("div", "ts", c.subject));
    var pills = glPills(c);
    if (pills.length) { var tr = mk("div", "tr"); pills.forEach(function (p) { tr.appendChild(p); }); gltip.appendChild(tr); }
    var tm = mk("div", "tm");
    [c.author, "·", glRel(c.time), "·"].forEach(function (s) { tm.appendChild(mk("span", "", s)); });
    tm.appendChild(mk("code", "", c.oid.slice(0, 9)));
    gltip.appendChild(tm);
    gltip.hidden = false;
    var r = row.getBoundingClientRect(), x = r.left + glX(c.col) + 14, y = r.bottom + 4, th = gltip.offsetHeight;
    if (y + th > window.innerHeight - 8) y = r.top - th - 4;
    gltip.style.left = Math.max(8, Math.min(x, window.innerWidth - gltip.offsetWidth - 8)) + "px";
    gltip.style.top = y + "px";
  }
  if (glrows) {
    glrows.addEventListener("mouseover", function (e) { var row = e.target.closest && e.target.closest(".glr"); if (row) glTip(row); else glTipHide(); });
    glrows.addEventListener("mouseleave", glTipHide);
    glscroll.addEventListener("scroll", glTipHide);
    glrows.addEventListener("click", function (e) {
      if (e.target.closest(".glmore-b")) { glLoad(true, null, true); return; }
      var row = e.target.closest(".glr");
      if (row) { glTipHide(); glOpenRow(row); }
    });
    glrows.addEventListener("keydown", function (e) {
      var row = e.target.closest && e.target.closest(".glr");
      if (row && (e.key === "Enter" || e.key === " ")) { e.preventDefault(); glOpenRow(row); }
    });
    // A graph read while it had no layout reads again once it shows.
    window.addEventListener("resize", function () { if (!gl.loaded && gpShown() && glog.offsetWidth) glLoad(false); });
  }

  // glOpenRow opens a row's commit, or the working tree from its row.
  function glOpenRow(row) {
    if (row.hasAttribute("data-worktree")) glWtOpen();
    else gwOpen(gl.commits[+row.getAttribute("data-i")].oid);
  }

  // The commit window, built on first use and kept on the body (outside the
  // drawer's clip, which a fixed element inside it would not escape).
  var gw = { back: null, oid: "", seq: 0, lastFocus: null, down: false, list: [], pin: -1, io: null, worktree: false };
  function gwBuild() {
    if (gw.back) return;
    var back = mk("div", "gwin-back"), win = mk("div", "gwin"), top = mk("div", "gw-top"), head = mk("div", "gw-head");
    back.hidden = true;
    win.setAttribute("role", "dialog");
    win.setAttribute("aria-modal", "true");
    win.setAttribute("aria-labelledby", "gwsubj");
    win.tabIndex = -1;
    var h2 = mk("h2");
    h2.id = "gwsubj";
    var acts = mk("div", "gw-acts"), copy = mk("button", "idcopy"), refresh = gwRefreshBtn(), close = mk("button", "ia");
    copy.type = close.type = "button";
    copy.title = wsT("js.git.win.copy.title");
    copy.appendChild(gIcon("copy"));
    copy.appendChild(mk("span", "", wsT("js.git.win.copy")));
    close.title = wsT("js.git.win.close");
    close.setAttribute("aria-label", close.title);
    close.appendChild(gIcon("x"));
    [copy, refresh, close].forEach(function (b) { acts.appendChild(b); });
    head.appendChild(h2);
    head.appendChild(acts);
    var chips = mk("div", "gw-chips"), meta = mk("dl", "gw-meta"), msg = mk("pre", "gw-msg");
    [head, chips, meta, msg].forEach(function (e) { top.appendChild(e); });
    var body = mk("div", "gw-body"), diff = mk("div", "gw-diff"), files = mk("aside", "gw-files");
    files.setAttribute("aria-label", wsT("js.git.win.fileslabel"));
    body.appendChild(diff);
    body.appendChild(files);
    win.appendChild(top);
    win.appendChild(body);
    back.appendChild(win);
    doc.body.appendChild(back);
    gw.back = back; gw.win = win; gw.h2 = h2; gw.copy = copy; gw.refresh = refresh; gw.chips = chips; gw.meta = meta; gw.msg = msg; gw.diff = diff; gw.files = files;
    close.addEventListener("click", gwClose);
    // Outside: a press and its release both on the backdrop, so a text
    // selection dragged out of the window keeps it open.
    back.addEventListener("mousedown", function (e) { gw.down = e.target === back; });
    back.addEventListener("click", function (e) { if (e.target === back && gw.down) gwClose(); gw.down = false; });
    copy.addEventListener("click", function () {
      var full = gw.oid, span = copy.querySelector("span");
      gwCopy(full, copy, function (ok) {
        if (!ok) return;
        copy.classList.add("done");
        copy.querySelector("use").setAttribute("href", "#i-check");
        span.textContent = wsT("js.git.win.copied");
        setTimeout(function () {
          copy.classList.remove("done");
          copy.querySelector("use").setAttribute("href", "#i-copy");
          span.textContent = wsT("js.git.win.copy");
        }, 1400);
      });
    });
    meta.addEventListener("click", function (e) { var p = e.target.closest(".gw-par"); if (p) gwOpen(p.getAttribute("data-oid")); });
    files.addEventListener("click", function (e) {
      var r = e.target.closest(".gwf");
      if (r) gwGo(+r.getAttribute("data-i"));
    });
    diff.addEventListener("click", function (e) {
      var b = e.target.closest(".load-b"), f = e.target.closest(".fold-b");
      if (b) gwLoad(b.closest(".dfile"));
      if (f) f.closest(".dfile").classList.toggle("fold");
    });
    diff.addEventListener("scroll", gwSpy, { passive: true });
    // A clicked file stays pinned in view while the sections above it load
    // and grow, until the user scrolls the viewer.
    ["wheel", "touchstart", "keydown", "mousedown"].forEach(function (ev) {
      diff.addEventListener(ev, function () { gw.pin = -1; }, { passive: true });
    });
  }
  function gwCopy(text, near, done) {
    function legacy() {
      var ta = doc.createElement("textarea");
      ta.value = text; ta.setAttribute("readonly", ""); ta.style.position = "fixed"; ta.style.opacity = "0";
      near.appendChild(ta); ta.select();
      var ok = false;
      try { ok = doc.execCommand("copy"); } catch (e) { ok = false; }
      ta.remove(); near.focus();
      done(ok);
    }
    if (navigator.clipboard && window.isSecureContext) navigator.clipboard.writeText(text).then(function () { done(true); }, legacy);
    else legacy();
  }
  // gwSel marks the row the window shows: a commit's, or the working tree's.
  function gwSel() {
    q(".glr", glrows || doc).forEach(function (r) {
      var wt = r.hasAttribute("data-worktree"), c = !wt && gl.commits[+r.getAttribute("data-i")];
      r.classList.toggle("sel", !gw.back.hidden && (wt ? gw.worktree : !!c && !gw.worktree && c.oid === gw.oid));
    });
  }
  // gwClose hides it; focus returns, else to a rebuilt working-tree row.
  function gwClose() {
    if (!gw.back || gw.back.hidden) return;
    gw.back.hidden = true;
    gw.seq++;
    if (gw.io) gw.io.disconnect();
    gwSel();
    var to = gw.lastFocus && gw.lastFocus.focus && doc.contains(gw.lastFocus) ? gw.lastFocus : gw.worktree && glrows ? glrows.querySelector(".glr[data-worktree]") || glrows.querySelector(".glr") : null;
    gw.oid = "";
    gw.worktree = false;
    if (to) to.focus();
  }
  // Escape closes the window before anything else hears it (the drawer
  // would close on it too).
  window.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && gw.back && !gw.back.hidden) { e.preventDefault(); e.stopPropagation(); gwClose(); }
  }, true);
  function gwNote(text, err) { return mk("div", "gempty" + (err ? " err" : ""), text); }
  function gwOpen(oid) {
    if (!oid || !window.fetch) return;
    gwBuild();
    var seq = ++gw.seq;
    gw.oid = oid; gw.worktree = false;
    if (gw.back.hidden) { gw.lastFocus = doc.activeElement; gw.back.hidden = false; }
    gwSel();
    gw.win.focus();
    gw.h2.textContent = oid.slice(0, 12);
    gw.copy.hidden = gw.refresh.hidden = true;
    gw.chips.textContent = gw.meta.textContent = gw.files.textContent = gw.diff.textContent = "";
    gw.msg.hidden = true;
    gw.files.appendChild(gwNote(wsT("js.git.win.loading")));
    fetch("/s/" + rid + "/git/commit/" + encodeURIComponent(oid), { credentials: "same-origin", cache: "no-store" }).then(function (r) {
      return r.text().then(function (s) {
        if (seq !== gw.seq) return;
        var c = null;
        if (r.ok) { try { c = JSON.parse(s); } catch (e) { s = "malformed answer"; } }
        if (!c) { gw.files.textContent = ""; gw.files.appendChild(gwNote(wsT("js.git.win.fail", s.trim() || "HTTP " + r.status), true)); return; }
        gwFill(c);
      });
    }, function () { if (seq === gw.seq) { gw.files.textContent = ""; gw.files.appendChild(gwNote(wsT("js.post.unreachable"), true)); } });
  }
  function gwPerson(dd, name, email, ms) {
    dd.appendChild(doc.createTextNode(name + " "));
    dd.appendChild(mk("span", "em", "<" + email + ">"));
    dd.appendChild(doc.createTextNode(" · " + glRel(ms) + " "));
    dd.appendChild(mk("span", "abs", "(" + glWhen(ms) + ")"));
  }
  function gwPath(p) {
    var el = mk("span", "gp"), slash = p.lastIndexOf("/");
    if (slash >= 0) el.appendChild(mk("span", "gdir", p.slice(0, slash + 1)));
    el.appendChild(mk("span", "gname", p.slice(slash + 1)));
    return el;
  }
  function gwDelta(add, del) {
    var d = mk("span", "gd");
    if (add < 0) d.appendChild(mk("i", "bin", "bin"));
    else {
      if (add) d.appendChild(mk("i", "add", "+" + add));
      if (del) d.appendChild(mk("i", "del", "−" + del));
    }
    return d;
  }
  // gwFill draws a commit read (GitCommit) into the window.
  function gwFill(c) {
    gw.oid = c.oid;
    var lines = (c.message || "").split("\n"), body = lines.slice(1).join("\n").replace(/^\n+/, "");
    gw.h2.textContent = lines[0] || c.oid.slice(0, 12);
    gw.copy.hidden = false;
    gw.chips.textContent = "";
    var hash = mk("code", "hash", c.oid.slice(0, 12));
    hash.title = c.oid;
    gw.chips.appendChild(hash);
    if (gl.by[c.oid]) glPills(gl.by[c.oid]).forEach(function (p) { gw.chips.appendChild(p); });
    if (c.parents.length > 1) gw.chips.appendChild(mk("span", "gw-note", wsT("js.git.win.merge")));
    else if (!c.parents.length) gw.chips.appendChild(mk("span", "gw-note", wsT("js.git.win.root")));
    gw.meta.textContent = "";
    var dd;
    gw.meta.appendChild(mk("dt", "", wsT("js.git.win.author")));
    gw.meta.appendChild(dd = mk("dd"));
    gwPerson(dd, c.author, c.authorEmail, c.authorTime);
    gw.meta.appendChild(mk("dt", "", wsT("js.git.win.committer")));
    gw.meta.appendChild(dd = mk("dd"));
    if (c.committer === c.author && c.committerEmail === c.authorEmail && c.commitTime === c.authorTime) dd.appendChild(mk("span", "em", wsT("js.git.win.same")));
    else gwPerson(dd, c.committer, c.committerEmail, c.commitTime);
    gw.meta.appendChild(mk("dt", "", wsT("js.git.win.parents")));
    gw.meta.appendChild(dd = mk("dd"));
    if (!c.parents.length) dd.appendChild(mk("span", "em", wsT("js.git.win.noparents")));
    c.parents.forEach(function (p, i) {
      if (i) dd.appendChild(doc.createTextNode(" "));
      var b = mk("button", "gw-par", p.slice(0, 9));
      b.type = "button";
      b.setAttribute("data-oid", p);
      b.title = gl.by[p] ? gl.by[p].subject : p;
      dd.appendChild(b);
      if (i === 0 && c.parents.length > 1) { dd.appendChild(doc.createTextNode(" ")); dd.appendChild(mk("span", "em", wsT("js.git.win.base"))); }
    });
    gw.msg.textContent = body;
    gw.msg.hidden = !body;
    var base = "/s/" + rid + "/git/commit/" + c.oid + "/diff?path=";
    gwBody([{ files: c.files.map(function (f) { return { path: f.path, status: f.status, from: f.from, add: f.add, del: f.del, url: base + encodeURIComponent(f.path) }; }) }], -1,
      c.truncated ? wsT("js.git.win.truncated", c.files.length) : "");
  }
  // gwWorktree opens the window on the working tree's changed files (the
  // last status read), the file at index i of side in view; keep (Refresh)
  // leaves focus where it is.
  function gwWorktree(side, i, keep) {
    var v = gitLast;
    if (!v || !window.fetch) return;
    gwBuild();
    var seq = ++gw.seq;
    gw.oid = ""; gw.worktree = true; gw.refresh.hidden = false;
    if (gw.back.hidden) { gw.lastFocus = doc.activeElement; gw.back.hidden = false; }
    gwSel();
    if (!keep) gw.win.focus();
    gw.h2.textContent = wsT("js.git.win.worktree");
    gw.copy.hidden = true;
    gw.chips.textContent = gw.meta.textContent = "";
    gw.chips.appendChild(mk("span", "gw-note", wsT("js.git.win.wtnote")));
    gw.meta.appendChild(mk("dt", "", wsT("js.git.win.branch")));
    gw.meta.appendChild(mk("dd", "", v.detached ? wsT("js.git.detached", v.branch) : v.branch + (v.upstream ? " \u2192 " + v.upstream : "")));
    gw.msg.hidden = true;
    var focus = -1, n = 0, groups = [];
    [["staged", "js.git.staged"], ["unstaged", "js.git.unstaged"], ["untracked", "js.git.untracked"]].forEach(function (g) {
      var list = v[g[0]] || [];
      if (g[0] === side) focus = n + i;
      n += list.length;
      if (!list.length) return;
      var base = "/s/" + rid + "/git/worktree/diff?side=" + g[0] + "&path=";
      groups.push({ label: wsT(g[1]), files: list.map(function (f) { return { path: f.path, status: f.status, add: f.add, del: f.del, untracked: g[0] === "untracked", url: base + encodeURIComponent(f.path) }; }) });
    });
    if (seq === gw.seq) gwBody(groups, focus, v.truncated ? wsT("js.git.truncated", 300) : "");
  }

  // --- the commit window's diff viewer ---------------------------------------
  // One section per changed file (gitdiff.go serves each file's diff). A
  // section reads its diff when it nears the viewport; a file with more than
  // GW_MANUAL changed lines, a binary file, or a deleted file waits behind
  // "Load diff". Clicking a file in the list scrolls to its section and loads
  // it, and keeps it pinned in view until the user scrolls (gwState).
  var GW_MANUAL = 400;
  function gwStatusClass(st) { return "gst st-" + (st === "?" ? "q" : st); }
  function gwManual(f) {
    if (f.add < 0) return wsT("js.git.diff.binarywait");
    if (f.status === "D") return wsTn("js.git.diff.deleted", f.del);
    if (f.add + f.del > GW_MANUAL) return wsT("js.git.diff.large", f.add + f.del);
    return "";
  }
  // gwBody fills the file list (groups of {label, files}) and the viewer's
  // sections, and brings file focus (an index over every group) into view.
  function gwBody(groups, focus, note) {
    var seq = gw.seq, add = 0, del = 0, n = 0;
    gw.list = [];
    gw.pin = -1;
    if (gw.io) gw.io.disconnect();
    gw.files.textContent = gw.diff.textContent = "";
    groups.forEach(function (g) { g.files.forEach(function (f) { gw.list.push(f); if (f.add > 0) add += f.add; if (f.del > 0) del += f.del; }); });
    var sum = mk("div", "gw-fsum");
    sum.appendChild(mk("span", "", wsTn("js.git.win.files", gw.list.length)));
    sum.appendChild(gwDelta(add, del));
    gw.files.appendChild(sum);
    groups.forEach(function (g) {
      if (g.label) {
        var head = mk("div", "ggrp");
        head.appendChild(mk("span", "", g.label));
        head.appendChild(mk("span", "chip", String(g.files.length)));
        gw.files.appendChild(head);
      }
      g.files.forEach(function (f) {
        var row = mk("div", "gf gwf");
        row.setAttribute("data-i", String(n++));
        row.title = f.from ? f.from + " \u2192 " + f.path : f.path;
        row.appendChild(mk("b", gwStatusClass(f.status), f.status));
        row.appendChild(gwPath(f.path));
        row.appendChild(f.untracked ? mk("span", "gd") : gwDelta(f.add, f.del));
        if (f.from) row.appendChild(mk("span", "ren", "\u2190 " + f.from.slice(f.from.lastIndexOf("/") + 1)));
        gw.files.appendChild(row);
      });
    });
    if (note) gw.files.appendChild(gwNote(note));
    if (!gw.list.length) gw.diff.appendChild(gwNote(wsT("js.git.win.nofiles")));
    gw.list.forEach(function (f, i) { gw.diff.appendChild(gwSection(f, i, seq)); });
    gw.diff.scrollTop = 0;
    gw.io = "IntersectionObserver" in window ? new IntersectionObserver(function (es) {
      es.forEach(function (e) { if (e.isIntersecting && e.target.getAttribute("data-state") === "auto") gwLoad(e.target); });
    }, { root: gw.diff, rootMargin: "200px 0px" }) : null;
    q(".dfile", gw.diff).forEach(function (sec) {
      if (gw.io) gw.io.observe(sec);
      else if (sec.getAttribute("data-state") === "auto") gwLoad(sec);
    });
    if (focus >= 0) gwGo(focus);
    else gwSpy();
  }
  function gwSection(f, i, seq) {
    var sec = mk("section", "dfile"), h = mk("header", "dfh"), fold = mk("button", "ia fold-b");
    sec.setAttribute("data-i", String(i));
    sec.gwSeq = seq;
    fold.type = "button";
    fold.title = wsT("js.git.win.fold");
    fold.setAttribute("aria-label", fold.title);
    fold.appendChild(gIcon("chev"));
    h.appendChild(fold);
    h.appendChild(mk("b", gwStatusClass(f.status), f.status));
    h.appendChild(gwPath(f.path));
    if (f.from) h.appendChild(mk("span", "dfren", "\u2190 " + f.from));
    h.appendChild(f.untracked ? mk("span", "gd") : gwDelta(f.add, f.del));
    sec.appendChild(h);
    sec.appendChild(mk("div", "dfb"));
    gwState(sec, gwManual(f) ? "manual" : "auto");
    return sec;
  }
  function gwSkeleton(widths) {
    var sk = mk("div", "dskel");
    widths.forEach(function (w) { var i = mk("i"); i.style.width = w + "%"; sk.appendChild(i); });
    return sk;
  }
  // gwState draws a section's body for its state: auto and loading (a
  // skeleton), manual (why, and "Load diff"), fail, or ready (the diff).
  function gwState(sec, state, data) {
    var f = gw.list[+sec.getAttribute("data-i")], b = sec.querySelector(".dfb");
    sec.setAttribute("data-state", state);
    b.textContent = "";
    if (state === "auto") b.appendChild(gwSkeleton([46, 72, 58]));
    else if (state === "loading") b.appendChild(gwSkeleton([60, 38, 66, 50]));
    else if (state === "manual" || state === "fail") {
      var note = mk("div", "dnote" + (state === "fail" ? " err" : ""));
      note.appendChild(mk("span", "", state === "fail" ? wsT("js.git.diff.fail", data) : gwManual(f)));
      var lb = mk("button", "btn load-b", wsT("js.git.win.loaddiff"));
      lb.type = "button";
      note.appendChild(lb);
      b.appendChild(note);
    } else gwRender(b, data);
    // Sections above the pinned file grow as they load: keep it in place.
    var pin = gw.pin >= 0 && q('.dfile[data-i="' + gw.pin + '"]', gw.diff)[0];
    if (pin) gw.diff.scrollTop = pin.offsetTop - 10;
  }
  function gwLoad(sec) {
    var st = sec.getAttribute("data-state"), seq = sec.gwSeq, f = gw.list[+sec.getAttribute("data-i")];
    if (st === "ready" || st === "loading" || seq !== gw.seq || !f) return;
    gwState(sec, "loading");
    fetch(f.url, { credentials: "same-origin", cache: "no-store" }).then(function (r) {
      return r.text().then(function (s) {
        if (seq !== gw.seq) return;
        var d = null;
        if (r.ok) { try { d = JSON.parse(s); } catch (e) { s = "malformed answer"; } }
        if (d) gwState(sec, "ready", d);
        else gwState(sec, "fail", s.trim() || "HTTP " + r.status);
      });
    }, function () { if (seq === gw.seq) gwState(sec, "fail", wsT("js.post.unreachable")); });
  }
  function gwDnote(text, cls) { return mk("div", "dnote" + (cls ? " " + cls : ""), text); }
  // gwRender draws one file's diff (GitFileDiff): numbered unified lines
  // with their highlight classes and intra-line marks, or a notice.
  function gwRender(b, d) {
    var notices = { dir: wsT("js.git.diff.notice.dir"), gitlink: wsT("js.git.diff.notice.gitlink"), unmerged: wsT("js.git.diff.notice.unmerged"), special: wsT("js.git.diff.notice.special"), outside: wsT("js.git.diff.notice.outside") };
    if (d.notice) b.appendChild(gwDnote(notices[d.notice] || d.notice));
    else if (d.binary) b.appendChild(gwDnote(wsT("js.git.diff.binary")));
    else if (!d.hunks || !d.hunks.length) b.appendChild(gwDnote(wsT("js.git.diff.nochange")));
    else {
      var tab = mk("div", "dtab chroma"), frag = doc.createDocumentFragment();
      d.hunks.forEach(function (h) {
        var o = h.old, n = h.new;
        frag.appendChild(gwRow("hk", "", "", "", [{ s: h.header }]));
        h.lines.forEach(function (l) {
          if (l.k === "+") frag.appendChild(gwRow("add", "", n++, "+", l.t));
          else if (l.k === "-") frag.appendChild(gwRow("del", o++, "", "\u2212", l.t));
          else if (l.k === "\\") frag.appendChild(gwRow("nl", "", "", "", l.t));
          else frag.appendChild(gwRow("", o++, n++, "", l.t));
        });
      });
      tab.appendChild(frag);
      b.appendChild(tab);
    }
    if (d.truncated) b.appendChild(gwDnote(wsT("js.git.diff.cut"), "cut"));
  }
  function gwRow(cls, o, n, sign, pieces) {
    var row = mk("div", "dl" + (cls ? " " + cls : "")), cd = mk("span", "cd");
    row.appendChild(mk("span", "no", String(o)));
    row.appendChild(mk("span", "no", String(n)));
    row.appendChild(mk("span", "sg", sign));
    (pieces || []).forEach(function (p) {
      if (!p.c && !p.x) { cd.appendChild(doc.createTextNode(p.s)); return; }
      cd.appendChild(mk("span", (p.c ? "t-" + p.c : "") + (p.x ? (p.c ? " dx" : "dx") : ""), p.s));
    });
    row.appendChild(cd);
    return row;
  }
  // gwGo scrolls to file i's section, loads it, and pins it.
  function gwGo(i) {
    var sec = q('.dfile[data-i="' + i + '"]', gw.diff)[0];
    if (!sec) return;
    gw.pin = i;
    sec.classList.remove("fold");
    gwLoad(sec);
    gw.diff.scrollTop = sec.offsetTop - 10;
    gwMark(i);
  }
  function gwMark(i) { q(".gwf", gw.files).forEach(function (r) { r.classList.toggle("on", +r.getAttribute("data-i") === i); }); }
  // gwSpy marks the file whose section is at the top of the viewer.
  function gwSpy() {
    if (gw.pin >= 0) { gwMark(gw.pin); return; }
    var top = gw.diff.scrollTop + 40, on = 0;
    q(".dfile", gw.diff).forEach(function (sec) { if (sec.offsetTop <= top) on = +sec.getAttribute("data-i"); });
    gwMark(gw.list.length ? on : -1);
  }
  function gitReset() {
    gw.lastFocus = null;
    gwClose();
    gw.seq++;
    gw.oid = "";
    gw.worktree = false;
    gw.list = [];
    gw.pin = -1;
    if (gw.back) {
      gw.chips.textContent = gw.meta.textContent = gw.files.textContent = gw.diff.textContent = "";
      gw.msg.hidden = true;
    }
    glTipHide();
    wtSeq++;
    wtLast = null;
    if (wtlist) wtlist.textContent = "";
    if (wtcount) { wtcount.textContent = ""; wtcount.hidden = true; }
    if (wtnote) { wtnote.textContent = ""; wtnote.className = "wtnote"; }
    if (wtclean) { wtclean.disabled = false; wtclean.classList.remove("busy"); wtclean.removeAttribute("aria-busy"); }
    gSeq++;
    gBusy = false;
    gitLast = null;
    gDone = [];
    if (gpRoot) q(".gact", gpRoot).forEach(function (b) { b.disabled = false; b.classList.remove("busy"); b.removeAttribute("aria-busy"); });
    if (gmsg) gitMsg("", false);
    gl.seq++;
    gl.commits = [];
    gl.by = {};
    gl.width = 1;
    gl.more = 0;
    gl.page = 0;
    gl.head = "";
    gl.busy = false;
    gl.loaded = false;
    gl.tipRow = null;
    gl.frontier = "";
    gl.err = "";
    if (glrows) glrows.textContent = "";
    if (glcount) glcount.textContent = "";
  }

