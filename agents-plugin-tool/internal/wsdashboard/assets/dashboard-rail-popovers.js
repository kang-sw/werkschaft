  // --- rail popovers: add workspace, add worktree, forget ----------------------
  // On a daemon that keeps stored workspaces the rail header's + adds a
  // workspace and a repository bar's + adds a worktree, each in a popover;
  // a stored workspace bar's forget takes it off the stored list at once
  // (never its files). The rail region is replaced on every update, so the
  // popovers live outside it: made once, placed fixed against the + that
  // opened it, and kept open across a swap, re-anchored to the new + by
  // railMarks. One popover at a time; Esc, an outside click, and cancel close
  // it. A route's error text is already in the page's language; the rail
  // shows what an add or a forget changed through the stream.
  // railPost posts body to a rail route; done(status, answer, text) gets the
  // HTTP status (0: the daemon was not reached), the parsed JSON answer of a
  // success ({} when there is none), and the body text of a failure.
  // timeout (ms, optional) ends a request that never answers: done runs
  // once with status 0 and the timeout text, and the fetch is aborted, so a
  // caller's busy state can never stay on. The server may still have acted.
  function railPost(route, body, done, timeout) {
    if (!window.fetch) { done(0, {}, wsT("js.post.nobrowser")); return; }
    var ended = false, ctl = timeout && window.AbortController ? new window.AbortController() : null, timer = 0;
    function end(st, v, s) {
      if (ended) return;
      ended = true;
      if (timer) clearTimeout(timer);
      done(st, v, s);
    }
    if (timeout) timer = setTimeout(function () { if (ctl) ctl.abort(); end(0, {}, wsT("js.post.timeout")); }, timeout);
    fetch(route, {
      method: "POST", credentials: "same-origin", cache: "no-store", signal: ctl ? ctl.signal : undefined,
      headers: { "Content-Type": "application/json" }, body: JSON.stringify(body)
    }).then(function (r) {
      return r.text().then(function (s) {
        var v = {};
        if (r.ok) { try { v = s ? JSON.parse(s) : {}; } catch (e) { v = {}; } }
        end(r.status, v && typeof v === "object" ? v : {}, r.ok ? "" : s.trim());
      });
    }).then(null, function () { end(0, {}, ""); });
  }
  // railErr is a failed rail route's line: its own text, except a 404, which
  // names a workspace the rail no longer shows.
  function railErr(status, text) {
    if (status === 404) return wsT("js.rail.unknown");
    return text || (status ? "HTTP " + status : wsT("js.post.unreachable"));
  }
  function rpId() { return "rpop-" + (++rpIds); }
  function rpPop(title) {
    var el = mk("div", "rpop");
    el.hidden = true;
    el.setAttribute("role", "dialog");
    el.setAttribute("aria-label", title);
    return el;
  }
  function rpBtn(cls, text) { var b = mk("button", cls, text); b.type = "button"; return b; }
  function rpInput(cls, label) {
    var i = mk("input", cls);
    i.type = "text";
    i.spellcheck = false;
    i.setAttribute("autocomplete", "off");
    if (label) i.setAttribute("aria-label", label);
    return i;
  }
  // rpLive reports that popover P is still open as it was when gen was
  // taken: an answer that comes later closes nothing, and shows as a toast.
  function rpLive(P, gen) { return rp.P === P && P.gen === gen; }
  function rpEnter(el, fn) { el.addEventListener("keydown", function (e) { if (e.key === "Enter" && !e.isComposing) { e.preventDefault(); fn(); } }); }

  // The add-workspace popover: a pasted absolute path, read by the daemon's
  // preview while the user types (debounced; a stale answer is dropped).
  // "Add" is off while the input is empty or the latest preview refuses it;
  // a preview still on its way leaves it on, as the add reads the path again.
  function rpWsBrowse(P, inp, preview, from) {
    if (P.picker || P.busy || !root.hasAttribute("data-sysopen") || !window.WsFiles) return;
    var D = P.picker = { instance: null }, gen = P.gen;
    var dl = D.el = mk("dialog", "fworkspace-picker");
    dl.setAttribute("aria-label", wsT("js.rail.ws.browse"));
    var pane = dl.appendChild(mk("section", "fpane"));
    var note = pane.appendChild(mk("div", "fnote", wsT("js.files.loading")));
    var row = pane.appendChild(mk("div", "fattachment"));
    row.appendChild(rpBtn("btn", wsT("js.rail.cancel"))).addEventListener("click", function () { D.close(true); });
    D.close = function (focus) {
      if (P.picker !== D) return;
      P.picker = null;
      if (D.instance) D.instance.destroy();
      dl.close(); dl.remove();
      if (focus) from.focus();
    };
    dl.addEventListener("cancel", function (e) { e.preventDefault(); D.close(true); });
    P.el.appendChild(dl);
    dl.showModal();
    fetch("/s/host0/fs/roots", { credentials: "same-origin", cache: "no-store" }).then(function (r) {
      if (!r.ok) throw new Error("roots refused");
      return r.json();
    }).then(function (roots) {
      if (P.picker !== D || P.gen !== gen) return;
      var start = roots.home || (roots.volumes || [])[0];
      if (!start) throw new Error("no browse roots");
      D.instance = window.WsFiles.create(pane, {
        rid: "host0", routeBase: "/s/host0/", local: true, directoriesOnly: true,
        roots: roots, location: { root: start, dir: "" }, toast: toast,
        attachment: function (slot, api) {
          var select = slot.appendChild(rpBtn("btn pr", wsT("js.rail.ws.select")));
          select.disabled = true;
          var cancel = slot.appendChild(rpBtn("btn", wsT("js.rail.cancel")));
          function sync() { select.disabled = !api.selection(); }
          var offNav = api.on("navigation", sync), offSel = api.on("selection", sync);
          select.addEventListener("click", function () {
            var chosen = api.selection();
            if (!chosen || !rpLive(P, gen) || P.busy) return;
            inp.value = chosen.absolute;
            D.close(false); preview(); inp.focus();
          });
          cancel.addEventListener("click", function () { D.close(true); });
          return function () { offNav(); offSel(); };
        }
      });
      D.instance.shown();
    }).catch(function () { if (P.picker === D && P.gen === gen) note.textContent = wsT("js.files.failed"); });
  }

  function rpWsMake() {
    var P = { seq: 0, gen: 0, timer: 0, ok: null, busy: false };
    var el = P.el = rpPop(wsT("js.rail.ws.title"));
    el.appendChild(mk("div", "sphd", wsT("js.rail.ws.title")));
    var sec = el.appendChild(mk("div", "spsec"));
    var lbl = sec.appendChild(mk("label", "splbl", wsT("js.rail.ws.label")));
    var line = sec.appendChild(mk("div", "spline"));
    var inp = line.appendChild(rpInput("spq mono"));
    var browse = root.hasAttribute("data-sysopen") && window.WsFiles ? line.appendChild(rpBtn("pbtn", wsT("js.rail.ws.browse"))) : null;
    if (browse) browse.addEventListener("click", function () { rpWsBrowse(P, inp, preview, browse); });
    var go = line.appendChild(rpBtn("pbtn go", wsT("js.rail.ws.add")));
    var res = sec.appendChild(mk("div", "spres"));
    inp.id = rpId();
    lbl.htmlFor = inp.id;
    inp.placeholder = wsT("js.rail.ws.placeholder");
    res.id = rpId();
    res.setAttribute("aria-live", "polite");
    inp.setAttribute("aria-describedby", res.id);
    function show(cls, parts) {
      res.className = "spres" + (cls ? " " + cls : "");
      res.textContent = "";
      parts.forEach(function (p) { if (p) res.appendChild(p); });
    }
    function hint() { show("", [mk("span", "spnote", wsT("js.rail.ws.hint"))]); }
    function bad(text) { show("bad", [mk("span", "k", text)]); }
    function sync() {
      go.disabled = P.busy || !inp.value.trim() || P.ok === false;
      if (browse) browse.disabled = P.busy;
    }
    function preview() {
      var text = inp.value, n = ++P.seq;
      clearTimeout(P.timer);
      P.ok = null;
      if (!text.trim()) { hint(); sync(); return; }
      sync();
      P.timer = setTimeout(function () {
        railPost("/rail/workspaces/preview", { path: text }, function (status, v, s) {
          if (n !== P.seq) return;
          if (status !== 200) bad(railErr(status, s));
          else if (!v.ok) { P.ok = false; bad(String(v.note || "")); }
          else {
            P.ok = true;
            show("", [mk("span", "k", wsT("js.rail.ws.will")), mk("code", null, String(v.root || v.path || "")), v.note ? mk("span", "spnote", String(v.note)) : null]);
          }
          sync();
        });
      }, 200);
    }
    function submit() {
      sync();
      if (go.disabled) return;
      var gen = P.gen;
      P.busy = true;
      P.seq++;
      clearTimeout(P.timer);
      sync();
      railPost("/rail/workspaces/add", { path: inp.value }, function (status, v, s) {
        var live = rpLive(P, gen);
        if (status === 200) {
          if (live) railPopClose(false);
          toast(String(v.message || ""));
          return;
        }
        if (!live) { toast(railErr(status, s)); return; }
        P.busy = false;
        if (status === 409) P.ok = false;
        bad(railErr(status, s));
        sync();
      });
    }
    inp.addEventListener("input", preview);
    rpEnter(inp, submit);
    go.addEventListener("click", submit);
    P.open = function () { P.gen++; inp.value = ""; P.ok = null; P.busy = false; hint(); sync(); };
    P.focus = function () { inp.focus(); };
    P.back = function () { if (!P.picker) return false; P.picker.close(true); return true; };
    P.close = function () { P.seq++; clearTimeout(P.timer); if (P.picker) P.picker.close(false); };
    return P;
  }

  // The add-worktree popover for one repository workspace: a new branch
  // (from a base, the root's current branch preselected), an existing one
  // no worktree has checked out, or a detached HEAD from that base, and the folder (the daemon's default, or a
  // custom absolute path). The options load when it opens; a failure, and a
  // refused or failed add, show in its error line and keep it open.
  function rpWtMake() {
    var P = { seq: 0, gen: 0, opts: null, mode: "new", pick: "", custom: false, busy: false, ws: "" };
    var el = P.el = rpPop(wsT("js.rail.wt.title"));
    var hd = el.appendChild(mk("div", "sphd", wsT("js.rail.wt.title")));
    var ctx = hd.appendChild(mk("span", "spctx"));
    var bsec = el.appendChild(mk("div", "spsec"));
    bsec.appendChild(mk("div", "splbl", wsT("js.rail.wt.branch")));
    var seg = bsec.appendChild(mk("div", "spseg"));
    seg.setAttribute("role", "radiogroup");
    seg.setAttribute("aria-label", wsT("js.rail.wt.branch"));
    var modes = { "new": rpBtn("", wsT("js.rail.wt.new")), old: rpBtn("", wsT("js.rail.wt.old")), detached: rpBtn("", wsT("js.rail.wt.detached")) };
    Object.keys(modes).forEach(function (k) { modes[k].setAttribute("role", "radio"); modes[k].setAttribute("data-mode", k); seg.appendChild(modes[k]); });
    var lnew = bsec.appendChild(mk("div", "spline"));
    var name = lnew.appendChild(rpInput("spq mono", wsT("js.rail.wt.name")));
    lnew.appendChild(mk("span", "spfrom", wsT("js.rail.wt.from")));
    var base = lnew.appendChild(mk("select", "spsel"));
    base.setAttribute("aria-label", wsT("js.rail.wt.base"));
    var lold = bsec.appendChild(mk("div", "spsec"));
    var find = lold.appendChild(rpInput("spq mono", wsT("js.rail.wt.old")));
    find.type = "search";
    find.placeholder = wsT("js.rail.wt.search");
    var list = lold.appendChild(mk("ul", "splist"));
    list.id = rpId();
    list.setAttribute("role", "listbox");
    list.setAttribute("aria-label", wsT("js.rail.wt.old"));
    find.setAttribute("aria-controls", list.id);
    var fsec = el.appendChild(mk("div", "spsec"));
    var flbl = fsec.appendChild(mk("div", "splbl", wsT("js.rail.wt.folder")));
    var tog = flbl.appendChild(rpBtn("spreset", wsT("js.rail.wt.custom")));
    var def = fsec.appendChild(mk("div", "spdir"));
    var defPath = def.appendChild(mk("code"));
    def.appendChild(mk("span", "spnote", wsT("js.rail.wt.default")));
    var own = fsec.appendChild(mk("div", "spown"));
    var folder = own.appendChild(rpInput("spq mono", wsT("js.rail.wt.folderpath")));
    own.appendChild(mk("span", "spnote", wsT("js.rail.wt.customnote")));
    var err = el.appendChild(mk("p", "spnote err"));
    err.setAttribute("aria-live", "polite");
    var row = el.appendChild(mk("div", "sprow"));
    var status = row.appendChild(mk("span", "spnote"));
    var cancel = row.appendChild(rpBtn("pbtn", wsT("js.rail.cancel")));
    var go = row.appendChild(rpBtn("pbtn go", wsT("js.rail.wt.create")));
    function setErr(text) { err.textContent = text || ""; err.hidden = !text; }
    function sync() {
      Object.keys(modes).forEach(function (k) { modes[k].setAttribute("aria-checked", String(P.mode === k)); });
      lnew.hidden = P.mode === "old";
      name.hidden = P.mode === "detached";
      lold.hidden = P.mode !== "old";
      def.hidden = P.custom;
      own.hidden = !P.custom;
      tog.textContent = wsT(P.custom ? "js.rail.wt.usedefault" : "js.rail.wt.custom");
      find.disabled = !P.opts || !P.opts.free.length;
      go.disabled = P.busy || !P.opts || (P.mode === "new" ? !name.value.trim() : P.mode === "old" && !P.pick);
    }
    // drawList lists the free branches matching the search, keeping the
    // pick when it still matches, else picking the first match.
    function drawList() {
      var free = P.opts ? P.opts.free : [], hits = WsRail.matchBranches(free, find.value);
      if (hits.indexOf(P.pick) < 0) P.pick = hits[0] || "";
      list.textContent = "";
      find.removeAttribute("aria-activedescendant");
      if (P.opts && !hits.length) {
        var none = list.appendChild(mk("li", "spnone", wsT(free.length ? "js.rail.wt.nomatch" : "js.rail.wt.nofree")));
        none.setAttribute("aria-disabled", "true");
      }
      hits.forEach(function (b, i) {
        var li = list.appendChild(mk("li", null, b));
        li.id = list.id + "-" + i;
        li.setAttribute("role", "option");
        li.setAttribute("aria-selected", String(b === P.pick));
        li.setAttribute("data-branch", b);
        if (b === P.pick) find.setAttribute("aria-activedescendant", li.id);
      });
      sync();
    }
    function step(d) {
      var hits = WsRail.matchBranches(P.opts ? P.opts.free : [], find.value), i = hits.indexOf(P.pick) + d;
      if (!hits.length) return;
      P.pick = hits[Math.max(0, Math.min(hits.length - 1, i))];
      drawList();
      var cur = list.querySelector('[aria-selected="true"]');
      if (cur && cur.scrollIntoView) cur.scrollIntoView({ block: "nearest" });
    }
    // edited drops an earlier add's error once the form changed.
    function edited() { if (!P.busy) setErr(""); sync(); }
    function setMode(m) {
      if (P.mode === m) return;
      P.mode = m;
      edited();
      (m === "new" ? name : m === "old" ? find : base).focus();
    }
    function submit() {
      sync();
      if (go.disabled) return;
      var gen = P.gen;
      P.busy = true;
      setErr("");
      sync();
      var body = WsRail.worktreeBody(P.ws, { mode: P.mode, name: name.value, base: base.value, pick: P.pick, custom: P.custom, folder: folder.value, shown: P.opts.folder });
      railPost("/rail/worktrees/add", body, function (st, v, s) {
        var live = rpLive(P, gen);
        if (st === 200) {
          if (live) railPopClose(false);
          toast(String(v.message || ""));
          return;
        }
        if (!live) { toast(railErr(st, s)); return; }
        P.busy = false;
        setErr(railErr(st, s));
        sync();
      });
    }
    seg.addEventListener("click", function (e) { var b = e.target.closest && e.target.closest("[data-mode]"); if (b && !b.disabled) setMode(b.getAttribute("data-mode")); });
    name.addEventListener("input", edited);
    rpEnter(name, submit);
    find.addEventListener("input", function () { drawList(); edited(); });
    find.addEventListener("keydown", function (e) {
      if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); step(e.key === "ArrowDown" ? 1 : -1); }
    });
    rpEnter(find, submit);
    list.addEventListener("click", function (e) {
      var li = e.target.closest && e.target.closest("li[data-branch]");
      if (!li) return;
      P.pick = li.getAttribute("data-branch");
      drawList();
      edited();
      find.focus();
    });
    tog.addEventListener("click", function () {
      P.custom = !P.custom;
      if (P.custom && !folder.value && P.opts) folder.value = P.opts.folder;
      edited();
      (P.custom ? folder : tog).focus();
    });
    folder.addEventListener("input", edited);
    rpEnter(folder, submit);
    cancel.addEventListener("click", function () { railPopClose(true); });
    go.addEventListener("click", submit);
    P.open = function (ws, label) {
      var n = ++P.seq;
      P.gen++;
      P.ws = ws; P.opts = null; P.mode = "new"; P.pick = ""; P.custom = false; P.busy = false;
      ctx.textContent = label || ws;
      ctx.title = ws;
      name.value = ""; find.value = ""; folder.value = "";
      base.textContent = "";
      defPath.textContent = "";
      status.textContent = wsT("js.rail.wt.loading");
      setErr("");
      drawList();
      railPost("/rail/worktrees/options", { workspace: ws }, function (st, v, s) {
        if (n !== P.seq) return;
        status.textContent = "";
        if (st !== 200) { setErr(railErr(st, s)); sync(); return; }
        var arr = function (x) { return Array.isArray(x) ? x.filter(function (b) { return typeof b === "string"; }) : []; };
        P.opts = { current: String(v.current || ""), bases: arr(v.bases), free: arr(v.free), folder: String(v.folder || "") };
        // A detached root has no current branch: the base then defaults to
        // its HEAD, sent as an empty base.
        if (!P.opts.current) base.appendChild(mk("option", null, wsT("js.rail.wt.head"))).value = "";
        P.opts.bases.forEach(function (b) { base.appendChild(mk("option", null, b)).value = b; });
        base.value = P.opts.current;
        defPath.textContent = P.opts.folder;
        drawList();
        railPopPlace();
      });
    };
    P.focus = function () { name.focus(); };
    P.close = function () { P.seq++; };
    return P;
  }

  // rpKey is what a popover of kind opened from btn concerns: the folder of
  // a new session, the viewed session, else the button's workspace.
  function rpKey(kind, btn) {
    if (kind === "fold") return WsRail.groupKey(btn) + "\0" + (btn.getAttribute("data-k") || "");
    if (kind === "sess") return rid;
    if (kind === "lead") return btn.getAttribute("data-root") || "";
    var ws = btn.closest(".rws");
    return ws ? ws.getAttribute("data-ws") || "" : "";
  }
  // railPopBtn is the button the open popover belongs to: the one that
  // opened it, or after a swap the button of the same kind and concern
  // (null when the page shows none any more).
  function railPopBtn() {
    if (!rp.P) return null;
    if (rp.btn && rp.btn.isConnected) return rp.btn;
    var r = region("rail"), found = null;
    if (rp.kind === "settings") found = (botBarEl && botBarEl.querySelector(".settings-toggle")) || (railEl && railEl.querySelector(".settings-toggle"));
    else if (rp.kind === "usage") found = (botBarEl && botBarEl.querySelector(".usage-toggle")) || (topEl && topEl.querySelector(".usage-toggle"));
    else if (rp.kind === "ephemeral") found = botBarEl && botBarEl.querySelector(".ep-trigger");
    else if (rp.kind === "holders") found = botBarEl && botBarEl.querySelector(".hd-trigger");
    else if (rp.kind === "repoHeader" || rp.kind === "wtHeader") {
      if (r) q(rp.kind === "repoHeader" ? ".wsbar" : ".wthd", r).forEach(function (h) {
        var info = railHeaderInfo(h);
        if (info && info.kind === rp.kind && info.path === rp.ws) found = rp.more ? h.querySelector(".rmore") : h;
      });
    } else if (rp.kind === "row") {
      var row = r && WsRail.refind(r, { cls: "rs", attr: "data-rid", val: rp.ws });
      found = row && row.querySelector(rp.more ? ".rc-rail-more" : ".rl");
    } else if (rp.kind === "fold") {
      if (r) q("button.rfh, .rmore[data-plain-folder]", r).forEach(function (b) { if (rpKey("fold", b) === rp.ws) found = b; });
    } else if (r) q(rp.kind === "lead" ? ".rnew" : rp.kind === "wt" ? ".rmore[data-wt-add]" : '.radd[data-add="' + rp.kind + '"]', r).forEach(function (b) {
      if (rpKey(rp.kind, b) === rp.ws) found = b;
    });
    rp.btn = found;
    return found;
  }
  var nsScrim = null;
  function railPopScrim(show) {
    if (show) {
      if (!nsScrim) {
        nsScrim = mk("div", "ns-scrim");
        nsScrim.hidden = true;
      }
      if (!nsScrim.parentNode) doc.body.appendChild(nsScrim);
      nsScrim.hidden = false;
    } else if (nsScrim) {
      nsScrim.hidden = true;
    }
  }
  // A row menu stands at the place in its row it opened at (the pointer),
  // following the row, else under the whole row. The new-session modal centers
  // in the viewport with a backdrop scrim.
  // Apply size constraints before reading the actual box. During a rail
  // update those writes and reads use separate shared phases; unchanged
  // constraints need no extra frame. The opener's synchronous path keeps
  // its existing focus timing, with one measurement after the constraints.
  function railPopBox(el, constraints, phased, place) {
    var state = rp, placement = (state.placement || 0) + 1;
    state.placement = placement;
    var keys = Object.keys(constraints), changed = keys.some(function (k) { return el.style[k] !== constraints[k]; });
    function current() { return rp === state && state.placement === placement; }
    function measure() {
      if (!current()) return;
      var w = el.offsetWidth, h = el.offsetHeight;
      function apply() { if (current()) place(w, h); }
      if (phased) wsWritePhase(apply); else apply();
    }
    function constrain() {
      if (!current()) return;
      keys.forEach(function (k) { if (el.style[k] !== constraints[k]) el.style[k] = constraints[k]; });
      if (phased) wsReadPhase(measure); else measure();
    }
    if (changed) { if (phased) wsWritePhase(constrain); else constrain(); }
    else measure();
  }
  function railPopPlace(phased) {
    phased = phased === true;
    var b = railPopBtn();
    if (!b) return;
    var state = rp, el = rp.P.el;
    var vw = root.clientWidth || window.innerWidth, vh = root.clientHeight || window.innerHeight;
    if (rp.kind === "lead") {
      railPopBox(el, {}, phased, function (w, h) {
        el.style.left = Math.max(8, Math.round((vw - w) / 2)) + "px";
        el.style.top = Math.max(8, Math.round((vh - h) / 2)) + "px";
      });
      return;
    }
    var a = rp.anchor || b.getBoundingClientRect();
    rp.anchor = null;
    if (botBarEl && botBarEl.contains(b)) {
      // These specialized controllers retain their own layout transaction;
      // keep it out of the shared read pass used by the rail swap.
      if (rp.kind === "ephemeral" || rp.kind === "holders") {
        var specialized = function () {
          if (rp !== state) return;
          if (state.kind === "ephemeral") epPlace(el, a, vw, vh);
          else hdPlace(el, a, vw, vh);
        };
        if (phased) wsWritePhase(specialized); else specialized();
        return;
      }
      var m = 8, gap = 6, maxH = Math.max(120, Math.floor(a.top - gap - m));
      railPopBox(el, { maxHeight: maxH + "px" }, phased, function (w, h) {
        var left = Math.max(m, Math.min(state.kind === "settings" ? a.left : a.right - w, vw - w - m));
        el.style.top = Math.round(Math.max(m, a.top - gap - Math.min(h, maxH))) + "px";
        el.style.left = Math.round(left) + "px";
      });
      return;
    }
    var rail = rp.kind === "fold" ? railEl.getBoundingClientRect() : null;
    var header = rp.kind === "repoHeader" || rp.kind === "wtHeader";
    var rr = header ? (rp.more ? b.closest(".wsbar") : b).getBoundingClientRect() : rp.kind === "row" ? (b.closest(".rs, .vrow") || b).getBoundingClientRect() : null;
    if (rp.kind === "fold") {
      // Width changes can rewrap rows, and a larger viewport can release an
      // old height cap. Measure the actual constrained box in the next frame.
      var state = rp, placement = (state.foldPlacement || 0) + 1;
      state.foldPlacement = placement;
      var width = Math.max(0, Math.min(vw - 16, Math.round(rail.width - 12)));
      var maxHeight = Math.max(0, Math.floor(Math.max(vh - a.bottom - 12, a.top - 12)));
      wsWritePhase(function () {
        if (rp !== state || state.foldPlacement !== placement) return;
        el.style.width = width + "px";
        el.style.maxHeight = maxHeight + "px";
        el.style.overflowY = "auto";
        wsReadPhase(function () {
          if (rp !== state || state.foldPlacement !== placement) return;
          var box = b.getBoundingClientRect(), railBox = railEl.getBoundingClientRect();
          var at = WsRail.popPlace({ top: box.top, bottom: box.bottom, left: railBox.left + 6, right: railBox.right - 6 },
            el.offsetWidth, el.offsetHeight, root.clientWidth || window.innerWidth, root.clientHeight || window.innerHeight);
          wsWritePhase(function () {
            if (rp !== state || state.foldPlacement !== placement) return;
            var opening = el.style.visibility === "hidden";
            el.style.top = at.top + "px";
            el.style.left = at.left + "px";
            el.style.visibility = "";
            state.placeClean = true;
            if (opening) state.P.focus();
          });
        });
      });
      return;
    }
    var constraints = { maxHeight: "" };
    if (rp.kind === "usage") {
      var uGap = 4, uMargin = 8;
      var availBelow = vh - a.bottom - uGap - uMargin;
      var availAbove = a.top - uGap - uMargin;
      var maxUH = Math.max(120, Math.min(vh - 2 * uMargin, Math.floor(Math.max(availBelow, availAbove))));
      constraints.maxHeight = maxUH + "px";
    }
    railPopBox(el, constraints, phased, function (w, h) {
      var anchor = a;
      if (state.kind === "row" || header) {
        var o = state.at;
        anchor = o ? { top: rr.top + o.dy, bottom: rr.top + o.dy, left: rr.left + o.dx, right: rr.left + o.dx + w } : state.more ? a : rr;
      } else if (state.kind === "usage") {
        var c = (a.left + a.right) / 2;
        anchor = { top: a.top, bottom: a.bottom, left: c - w / 2, right: c + w / 2 };
      }
      var at = WsRail.popPlace(anchor, w, h, vw, vh);
      el.style.top = at.top + "px";
      el.style.left = at.left + "px";
    });
  }
  // railPopSync runs after a rail swap: the new + shows its popover open, and
  // a popover whose + is gone (its workspace left the rail) closes, as does
  // a row menu whose row is gone or hidden.
  function railPopSync(phased) {
    if (!rp.P) return;
    if (phased === true) {
      var state = rp;
      if (state.syncQueued) return;
      state.syncQueued = true;
      // Redraw first, then check visibility and place from one shared read
      // pass. A burst of row/admission marks redraws an open popup once.
      wsWritePhase(function () {
        if (rp !== state) return;
        state.syncQueued = false;
        railPopSyncApply(true);
      });
      return;
    }
    railPopSyncApply(false);
  }
  if (typeof onSessionReset === "function") onSessionReset(function () {
    rp.syncQueued = false;
    rp.placement = (rp.placement || 0) + 1;
    rp.placeClean = false;
  });
  function railPopSyncApply(phased) {
    if (!rp.P) return;
    var state = rp, prevBtn = rp.btn;
    var b = railPopBtn();
    if (!b) { railPopClose(false); return; }
    var dirty = !rp.placeClean || b !== prevBtn;
    if (rp.kind === "row") rp.P.sess?.syncArchive();
    if (rp.kind === "sess") rp.P.syncArchive();
    if (rp.P.sync) {
      b = rp.P.sync(b);
      if (!b) { railPopClose(false); return; }
      dirty = true;
    }
    if ((rp.more || (rp.kind !== "row" && rp.kind !== "repoHeader" && rp.kind !== "wtHeader")) && b.getAttribute("aria-expanded") !== "true") {
      b.setAttribute("aria-expanded", "true");
    }
    function measure() {
      if (rp !== state || b.isConnected === false) return;
      if ((rp.kind === "row" || rp.kind === "fold" || rp.kind === "repoHeader" || rp.kind === "wtHeader") && !b.getClientRects().length) {
        if (phased) wsWritePhase(function () { if (rp === state) railPopClose(false); });
        else railPopClose(false);
        return;
      }
      if (!dirty && (rp.kind === "usage" || rp.kind === "settings" || rp.kind === "ephemeral" || rp.kind === "holders" || rp.kind === "lead")) return;
      railPopPlace(phased);
      rp.placeClean = true;
    }
    if (phased) wsReadPhase(measure); else measure();
  }
  function railPopClose(refocus) {
    if (!rp.P) return;
    if (window.WsHoldConfirm) window.WsHoldConfirm.cancelAll();
    var P = rp.P, b = railPopBtn(), row = rp.kind === "row" || rp.kind === "repoHeader" || rp.kind === "wtHeader";
    railPopScrim(false);
    railPopRootState(false);
    P.close();
    P.el.hidden = true;
    P.el.style.visibility = "";
    rp = { P: null, kind: "", ws: "", btn: null, placeClean: false };
    if (b) {
      if (b.classList.contains("rmore")) b.closest(".wsbar").removeAttribute("data-menu-open");
      if (!row || b.classList.contains("rc-rail-more") || b.classList.contains("rmore")) b.setAttribute("aria-expanded", "false");
      if (refocus) {
        var rfocus = b.closest && b.closest(".d-rhover") ? b.closest(".rs") : null;
        if (rfocus && rfocus.classList) rfocus.classList.add("d-rfocus");
        try { b.focus(); } finally { if (rfocus && rfocus.classList) rfocus.classList.remove("d-rfocus"); }
      }
    }
  }
  function railPopRootState(on) {
    // Pause only animation owners; changing an ancestor class invalidates
    // every matching descendant in the document. Popover motion stays live.
    q(on ? ".spin, .ws-spin-blocks, .pulse, .caret, .ibadge.busy .istop, .rail .drkwork, .hb .hbr, .rail .hb.perm, .dskel i, .tk .tk-qspin, .tk .tk-job-spin, .hud-ring, .xring, .xbtn .xspinr, .tt-cmp .d-now" : ".rpop-motion-paused").forEach(function (el) {
      if (!on || !el.closest(".rpop")) el.classList.toggle("rpop-motion-paused", !!on);
    });
  }
