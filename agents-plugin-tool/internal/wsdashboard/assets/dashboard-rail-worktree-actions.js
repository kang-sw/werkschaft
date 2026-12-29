  // --- plain-folder git init --------------------------------------------------
  // The modal lives outside the streamed rail, like the delete modal. Replies
  // to a closed/reopened instance must not close or overwrite the newer one.
  var rgit = null;
  function rgitMake() {
    var D = { seq: 0, path: "", busy: false, btn: null };
    var dl = D.el = mk("dialog", "rdeldlg rgitdlg");
    var hd = dl.appendChild(mk("h2", "rdhd"));
    hd.id = rpId();
    dl.setAttribute("aria-labelledby", hd.id);
    hd.appendChild(gIcon("gitinit"));
    hd.appendChild(mk("span", null, wsT("js.rail.gitinit.title")));
    var where = dl.appendChild(mk("code", "rdpath"));
    var lead = dl.appendChild(mk("p", "rdlead"));
    wsT("js.rail.gitinit.body", "\u0001").split("\u0001").forEach(function (part, i) {
      if (i) lead.appendChild(mk("code", null, wsT("js.rail.gitinit.submit")));
      if (part) lead.appendChild(doc.createTextNode(part));
    });
    var note = dl.appendChild(mk("p", "rdnote bad"));
    note.setAttribute("role", "alert");
    var row = dl.appendChild(mk("div", "rdrow"));
    var cancel = row.appendChild(rpBtn("pbtn", wsT("js.rail.cancel")));
    var go = row.appendChild(rpBtn("pbtn go", wsT("js.rail.gitinit.submit")));
    function button() {
      if (D.btn && D.btn.isConnected) return D.btn;
      var found = null;
      q(".rmore", region("rail") || railEl).forEach(function (b) {
        var ws = b.closest(".rws");
        if (ws && ws.getAttribute("data-ws") === D.path) found = b;
      });
      return found;
    }
    go.addEventListener("click", function () {
      if (D.busy) return;
      var n = D.seq;
      D.busy = go.disabled = true;
      note.textContent = "";
      note.hidden = true;
      railPost("/rail/workspaces/git-init", { path: D.path }, function (st, v, s) {
        if (st === 200) {
          if (n === D.seq) D.close();
          toast(String(v.message || ""));
          return;
        }
        if (n !== D.seq) { toast(railErr(st, s)); return; }
        D.busy = go.disabled = false;
        note.textContent = railErr(st, s);
        note.hidden = false;
      });
    });
    cancel.addEventListener("click", function () { D.close(); });
    dl.addEventListener("cancel", function (e) { e.preventDefault(); D.close(); });
    dl.addEventListener("close", function () {
      D.seq++;
      var b = button();
      if (b) { b.setAttribute("aria-expanded", "false"); b.focus(); }
    });
    D.open = function (btn, path) {
      D.seq++;
      D.path = path;
      D.btn = btn;
      D.busy = go.disabled = false;
      where.textContent = where.title = path;
      note.textContent = "";
      note.hidden = true;
      btn.setAttribute("aria-expanded", "true");
      if (!dl.parentNode) doc.body.appendChild(dl);
      if (!dl.open) dl.showModal();
      cancel.focus();
    };
    D.close = function () { if (dl.open) dl.close(); };
    return D;
  }
  function railGitInit(btn) {
    if (!root.hasAttribute("data-sysopen")) return;
    var ws = btn.closest(".rws"), path = ws && ws.getAttribute("data-ws");
    if (!path) return;
    railPopClose(false);
    rgit = rgit || rgitMake();
    rgit.open(btn, path);
  }

  // --- rail worktree delete ----------------------------------------------------
  // A linked worktree row's delete button (.rdel) opens the delete modal: a
  // <dialog> shown modal, made once outside the rail region (which every
  // update replaces). It reads the daemon's check (the preview route) and
  // shows it: the folder, the branch the delete keeps, the changed files, a
  // detached HEAD's unreached commits, submodules, the lock, and the
  // sessions and terminals in the worktree (a live one blocks, an ended one
  // is listed only); the refusal's note when there is one; and, when the
  // check needs force, that force will be used and why. Delete turns on
  // once the folder name is typed exactly against the current open's check
  // (WsRail.deleteReady): an answer to an earlier open is dropped. The
  // submit carries force and the check's token only when the check needs
  // force (WsRail.deleteBody). A 409 with a check (refused, or force needed
  // or moved since the check) shows that check in place and clears the
  // typed name, so the next confirmation is made against what is shown now;
  // a failure's text shows inline. A success closes the modal and toasts its
  // message; the stream redraws the rail. Escape and Cancel close it.
  var rdel = null;
  function rdelMake() {
    var D = { seq: 0, ws: "", path: "", shown: null, busy: false, btn: null };
    var dl = D.el = mk("dialog", "rdeldlg");
    var hd = dl.appendChild(mk("h2", "rdhd"));
    hd.id = rpId();
    dl.setAttribute("aria-labelledby", hd.id);
    hd.appendChild(gIcon("trash"));
    hd.appendChild(mk("span", null, wsT("js.rail.wt.del.title")));
    var where = dl.appendChild(mk("code", "rdpath"));
    var facts = dl.appendChild(mk("div", "rdfacts"));
    facts.setAttribute("aria-live", "polite");
    var note = dl.appendChild(mk("p", "rdnote"));
    var force = dl.appendChild(mk("div", "rdforce"));
    var conf = dl.appendChild(mk("label", "rdconf"));
    var confText = conf.appendChild(mk("span", "rdconft"));
    var inp = conf.appendChild(rpInput("rdq"));
    var msg = dl.appendChild(mk("p", "rdmsg"));
    msg.setAttribute("aria-live", "polite");
    var row = dl.appendChild(mk("div", "rdrow"));
    var cancel = row.appendChild(rpBtn("pbtn", wsT("js.rail.cancel")));
    var go = row.appendChild(rpBtn("pbtn danger", wsT("js.rail.wt.del.submit")));
    function setMsg(text, err) { msg.textContent = text || ""; msg.className = "rdmsg" + (err ? " err" : ""); msg.hidden = !text; }
    function sync() { go.disabled = D.busy || !WsRail.deleteReady(D.shown, inp.value, D.seq); }
    // fact is one line of the check: an icon, its text, and an optional tone.
    function fact(icon, text, tone) {
      var f = facts.appendChild(mk("div", "rdfact" + (tone ? " " + tone : "")));
      f.appendChild(gIcon(icon));
      f.appendChild(mk("span", null, text));
      return f;
    }
    // draw shows the check c. The worktree's state (changes, commits,
    // submodules, lock, holders) shows only once the daemon read it (the
    // token marks that): a refusal before the read (unknown, primary,
    // pooled, missing) has none to show.
    function draw(c) {
      var r = c.refusal ? String(c.refusal) : "", blocked = !!r && r !== "force" && r !== "changed", read = !!c.token;
      var folder = String(c.folder || "");
      where.textContent = String(c.path || D.path);
      where.title = where.textContent;
      facts.textContent = "";
      if (c.detached) fact("branch", wsT("js.rail.wt.del.detached"));
      else if (c.branch) fact("branch", wsT("js.rail.wt.del.branch", String(c.branch)));
      if (read) {
        var paths = Array.isArray(c.dirty_paths) ? c.dirty_paths : [], dirty = +c.dirty || 0;
        if (dirty > 0) {
          fact("pencil", wsTn("js.rail.wt.del.dirty", dirty), "warn");
          var ul = facts.appendChild(mk("ul", "rdpaths"));
          paths.forEach(function (p) { var li = ul.appendChild(mk("li", null, String(p))); li.title = li.textContent; });
          if (dirty > paths.length) ul.appendChild(mk("li", "more", wsT("js.rail.wt.del.more", dirty - paths.length)));
        } else fact("check", wsT("js.rail.wt.del.clean"));
        if (c.detached && +c.unreached > 0) fact("branch", wsTn("js.rail.wt.del.unreached", +c.unreached), "warn");
        if (c.submodules) fact("repo", wsT("js.rail.wt.del.submodules"), "warn");
        if (c.locked) fact("lock", c.lock_reason ? wsT("js.rail.wt.del.lockedwhy", String(c.lock_reason)) : wsT("js.rail.wt.del.locked"), "bad");
        var holders = Array.isArray(c.holders) ? c.holders : [];
        if (holders.length) {
          facts.appendChild(mk("div", "rdsub", wsT("js.rail.wt.del.holders")));
          var hl = facts.appendChild(mk("ul", "rdholders"));
          holders.forEach(function (h) {
            var li = hl.appendChild(mk("li", h.live ? "live" : null));
            var name = String(h.label || h.id || "");
            if (h.kind === "terminal") name = h.label ? wsT("js.rail.wt.del.terminalfrom", String(h.id || ""), String(h.label)) : wsT("js.rail.wt.del.terminal", String(h.id || ""));
            else if (h.harness) name += " (" + h.harness + ")";
            var nm = li.appendChild(mk("span", "nm", name));
            nm.title = nm.textContent;
            var state = h.live ? "js.rail.wt.del.live" : h.idleOpen ? "js.rail.wt.del.idle_close" : h.kind === "terminal" ? "js.rail.wt.del.exited" : "js.rail.wt.del.ended";
            li.appendChild(mk("span", "rdst", wsT(state)));
          });
        }
      }
      note.textContent = String(c.note || "");
      note.className = "rdnote" + (blocked ? " bad" : " warn");
      note.hidden = !c.note;
      force.textContent = "";
      force.hidden = blocked || !c.force;
      if (c.force && !blocked) {
        force.appendChild(mk("div", "rdforcehd", wsT("js.rail.wt.del.force")));
        var why = force.appendChild(mk("ul"));
        if (+c.dirty > 0) why.appendChild(mk("li", null, wsT("js.rail.wt.del.why.dirty")));
        if (+c.unreached > 0) why.appendChild(mk("li", null, wsT("js.rail.wt.del.why.unreached")));
        if (c.submodules) why.appendChild(mk("li", null, wsT("js.rail.wt.del.why.submodules")));
      }
      conf.hidden = blocked || !folder;
      confText.textContent = "";
      wsT("js.rail.wt.del.confirm", "\u0001").split("\u0001").forEach(function (part, i) {
        if (i) confText.appendChild(mk("code", null, folder));
        if (part) confText.appendChild(doc.createTextNode(part));
      });
      go.textContent = wsT(c.force ? "js.rail.wt.del.forcesubmit" : "js.rail.wt.del.submit");
    }
    // show displays the check c as request n's answer; again clears the
    // typed name, so a check that changed is confirmed afresh.
    function show(c, n, again) {
      D.shown = { key: n, check: c };
      draw(c);
      if (again) {
        inp.value = "";
        if (!conf.hidden) setMsg(wsT("js.rail.wt.del.again"), false);
      }
      sync();
      if (!conf.hidden) inp.focus();
    }
    function submit() {
      sync();
      if (go.disabled) return;
      var n = D.seq, c = D.shown.check;
      D.busy = true;
      setMsg("", false);
      go.textContent = wsT("js.rail.wt.del.busy");
      sync();
      railPost("/rail/worktrees/delete", WsRail.deleteBody(D.ws, D.path, c), function (st, v, s) {
        if (st === 200) {
          if (n === D.seq) D.close();
          toast(String(v.message || ""));
          return;
        }
        // A 409 answers with the fresh check, or with text while another
        // git action of the repository runs.
        var fresh = null;
        if (st === 409) { try { fresh = JSON.parse(s); } catch (e) { fresh = null; } }
        if (!fresh || typeof fresh !== "object" || Array.isArray(fresh)) fresh = null;
        if (n !== D.seq) { toast(fresh && fresh.note ? String(fresh.note) : railErr(st, fresh ? "" : s)); return; }
        D.busy = false;
        if (fresh) { show(fresh, n, true); return; }
        draw(c);
        setMsg(railErr(st, s), true);
        sync();
      });
    }
    inp.addEventListener("input", function () { if (!D.busy) setMsg("", false); sync(); });
    rpEnter(inp, submit);
    go.addEventListener("click", submit);
    cancel.addEventListener("click", function () { D.close(); });
    // The native Escape (cancel) closes through close too.
    dl.addEventListener("cancel", function (e) { e.preventDefault(); D.close(); });
    dl.addEventListener("close", function () {
      D.seq++;
      D.busy = false;
      var b = D.btn;
      if (!b || !b.isConnected) {
        b = null;
        q(".rdel", region("rail") || railEl).forEach(function (x) { if (x.getAttribute("data-path") === D.path) b = x; });
      }
      if (b) b.focus();
    });
    D.open = function (btn) {
      var n = ++D.seq;
      D.btn = btn;
      D.ws = btn.getAttribute("data-ws") || "";
      D.path = btn.getAttribute("data-path") || "";
      D.shown = null;
      D.busy = false;
      inp.value = "";
      setMsg("", false);
      draw({ path: D.path, folder: btn.getAttribute("data-folder") || "" });
      conf.hidden = true;
      facts.appendChild(mk("div", "rdfact", wsT("js.rail.wt.del.loading")));
      sync();
      if (!dl.parentNode) doc.body.appendChild(dl);
      if (!dl.open) dl.showModal();
      cancel.focus();
      railPost("/rail/worktrees/delete/preview", { workspace: D.ws, path: D.path }, function (st, v, s) {
        if (n !== D.seq) return;
        if (st !== 200) {
          facts.textContent = "";
          setMsg(railErr(st, s), true);
          sync();
          return;
        }
        show(v, n, false);
      });
    };
    D.close = function () { if (dl.open) dl.close(); };
    return D;
  }
  function railDelete(btn) {
    if (!btn.getAttribute("data-path")) return;
    rdel = rdel || rdelMake();
    rdel.open(btn);
  }
  // --- rail: put the idle sessions to sleep -----------------------------------
  // The header's moon reads the runner's idle list (GET /agents/idle), shows
  // it in a modal beside the delete modal's look, and on confirm posts the
  // listed ids (POST /agents/sleep-idle): the runner checks each is still
  // idle and stops it as the session menu's Stop does, skipping one that
  // became busy. The stream redraws the rows. Replies to an earlier open
  // are dropped by the sequence number.
  var rsleep = null;
  function rsleepMake() {
    var D = { seq: 0, ids: [], busy: false, btn: null };
    var dl = D.el = mk("dialog", "rdeldlg rsleepdlg");
    var hd = dl.appendChild(mk("h2", "rdhd"));
    hd.id = rpId();
    dl.setAttribute("aria-labelledby", hd.id);
    hd.appendChild(gIcon("moon"));
    var title = hd.appendChild(mk("span"));
    var lead = dl.appendChild(mk("p", "rdlead"));
    wsT("js.rail.sleep.body", "\u0001").split("\u0001").forEach(function (part, i) {
      if (i) lead.appendChild(mk("b", null, wsT("js.rail.sleep.body.em")));
      if (part) lead.appendChild(doc.createTextNode(part));
    });
    var list = dl.appendChild(mk("ul", "rdsleeplist"));
    var note = dl.appendChild(mk("p", "rdnote"));
    var msg = dl.appendChild(mk("p", "rdmsg err"));
    msg.setAttribute("aria-live", "polite");
    msg.hidden = true;
    var row = dl.appendChild(mk("div", "rdrow"));
    var cancel = row.appendChild(rpBtn("pbtn", wsT("js.rail.cancel")));
    var go = row.appendChild(rpBtn("pbtn go"));
    go.appendChild(gIcon("moon"));
    go.appendChild(doc.createTextNode(wsT("js.rail.sleep.submit")));
    // rowOf is the rail row of session id: it names the workspace and the
    // branch, and carries the last activity.
    function rowOf(id) {
      var found = null;
      q(".rs[data-rid]", region("rail") || railEl).forEach(function (r) { if (!found && r.getAttribute("data-rid") === id) found = r; });
      return found;
    }
    function text(el) { return el ? el.textContent : ""; }
    function entry(s) {
      var id = String(s.id || ""), r = rowOf(id), li = mk("li");
      li.appendChild(mk("span", "hb")).setAttribute("data-h", String(s.backend || ""));
      var who = li.appendChild(mk("span", "who"));
      who.appendChild(mk("span", "nm", railName(r) || String(s.label || id)));
      var ws = r && r.closest(".rws"), wt = r && r.closest(".rwt");
      var pj = [text(ws && ws.querySelector(".wsbar .nm")), text(wt && wt.querySelector(".wthd .br"))].filter(Boolean).join(" · ");
      if (pj) who.appendChild(mk("span", "pj", pj));
      var when = r && r.querySelector("time.when[data-ms]");
      if (when) {
        var t = li.appendChild(mk("time", "ago"));
        t.setAttribute("data-ms", when.getAttribute("data-ms"));
        t.setAttribute("data-f", "rel");
      }
      return li;
    }
    cancel.addEventListener("click", function () { D.close(); });
    // The native Escape (cancel) closes through close too.
    dl.addEventListener("cancel", function (e) { e.preventDefault(); D.close(); });
    dl.addEventListener("close", function () {
      D.seq++;
      D.busy = go.disabled = false;
      var b = D.btn;
      if (!b || !b.isConnected) b = q("#railsleep", region("rail") || railEl)[0];
      if (b && !b.disabled) b.focus();
    });
    go.addEventListener("click", function () {
      if (D.busy) return;
      var n = D.seq;
      D.busy = go.disabled = true;
      msg.hidden = true;
      railPost("/agents/sleep-idle", { ids: D.ids }, function (st, v, s) {
        if (st === 200) {
          if (n === D.seq) D.close();
          var slept = Array.isArray(v.slept) ? v.slept.length : 0, skipped = Array.isArray(v.skipped) ? v.skipped.length : 0;
          var line = wsTn("js.rail.sleep.done", slept) + (skipped ? " " + wsT("js.rail.sleep.skipped", skipped) : "");
          if (window.WsToast) window.WsToast.show(line, { kind: "summary" });
          return;
        }
        if (n !== D.seq) { toast(railErr(st, s)); return; }
        D.busy = go.disabled = false;
        msg.textContent = railErr(st, s);
        msg.hidden = false;
      });
    });
    D.open = function (btn) {
      var n = ++D.seq;
      D.btn = btn;
      btn.classList.add("busy");
      tkFetch("/agents/idle", undefined, function (st, v) {
        btn.classList.remove("busy");
        if (n !== D.seq) return;
        if (st !== 200) { toast(railErr(st, "")); return; }
        var sessions = Array.isArray(v.sessions) ? v.sessions : [];
        if (!sessions.length) { toast(wsT("js.rail.sleep.empty")); return; }
        D.ids = sessions.map(function (s) { return String(s.id); });
        D.busy = go.disabled = false;
        title.textContent = wsTn("js.rail.sleep.title", sessions.length);
        list.textContent = "";
        sessions.forEach(function (s) { list.appendChild(entry(s)); });
        var kept = +v.kept || 0, out = +v.uncontrollable || 0;
        note.textContent = [kept ? wsTn("js.rail.sleep.kept", kept) : "", out ? wsTn("js.rail.sleep.excluded", out) : ""].filter(Boolean).join(" ");
        note.hidden = !note.textContent;
        msg.hidden = true;
        if (!dl.parentNode) doc.body.appendChild(dl);
        if (!dl.open) dl.showModal();
        fmtTimes(list);
        cancel.focus();
      });
    };
    D.close = function () { if (dl.open) dl.close(); };
    return D;
  }
  function railSleep(btn) {
    if (btn.disabled || btn.classList.contains("busy") || !root.hasAttribute("data-sysopen")) return;
    railPopClose(false);
    rsleep = rsleep || rsleepMake();
    rsleep.open(btn);
  }
  function railParallelToggle(btn) {
    if (!btn || !window.fetch || btn.disabled) return;
    var wtPath = btn.getAttribute("data-path") || "";
    if (!wtPath) return;
    var was = btn.getAttribute("aria-pressed") === "true";
    var next = !was;
    function apply(on) {
      btn.classList.toggle("on", on);
      btn.setAttribute("aria-pressed", on ? "true" : "false");
      var label = btn.getAttribute(on ? "data-title-on" : "data-title-off") || "";
      if (label) {
        btn.title = label;
        btn.setAttribute("aria-label", label);
      }
    }
    apply(next);
    btn.disabled = true;
    railSaving++;
    fetch("/api/worktree/parallel-mode", {
      method: "POST",
      credentials: "same-origin",
      cache: "no-store",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ path: wtPath, enabled: next })
    }).then(function (r) {
      return r.text().then(function (s) {
        var v = {};
        try { v = s ? JSON.parse(s) : {}; } catch (_) { v = {}; }
        return { ok: r.ok && v.ok === true, enabled: !!v.enabled, status: r.status };
      });
    }).then(function (res) {
      btn.disabled = false;
      railSaving--;
      if (res.ok) {
        apply(res.enabled);
        railSay(wsT(res.enabled ? "js.rail.wt.parallel.enabled" : "js.rail.wt.parallel.disabled"));
      } else {
        apply(was);
        toast(res.status ? wsT("js.rail.wt.parallel.failed") : wsT("js.post.unreachable"));
      }
      railRelease();
    }).catch(function () {
      btn.disabled = false;
      railSaving--;
      apply(was);
      toast(wsT("js.post.unreachable"));
      railRelease();
    });
  }
  if (railEl && WsRail) {
    // Escape closes the delete modal before anything else hears it (the
    // rail overlay would close on it too).
    window.addEventListener("keydown", function (e) {
      var modal = rgit && rgit.el.open ? rgit : rdel && rdel.el.open ? rdel : rsleep && rsleep.el.open ? rsleep : null;
      if (e.key === "Escape" && modal) { e.preventDefault(); e.stopPropagation(); modal.close(); }
    }, true);
  }
  // A framed page opens the session menu (the shell's menu message) against
  // its own head's chip, which stands where the shell shows its copy.
  if ((railEl || framed) && WsRail) {
    // Escape closes the popover before anything else hears it (the rail
    // overlay and the drawer would close on it too); in a row menu it first
    // closes the open "move under" list.
    // The full-permission warning a popover opened closes first, as its
    // cancel: the popover stays.
    window.addEventListener("keydown", function (e) {
      if (e.key !== "Escape" || !rp.P || e.isComposing || e.keyCode === 229) return;
      // Session popovers dismiss help and clear slot searches before their
      // model picker, even when focus is in its portaled search field.
      if (window.WsModelPicker?.owns(rp.P.el, e.target) && !["row", "sess", "lead"].includes(rp.kind)) return;
      if (doc.querySelector(".ci-scrim:not([hidden])")) return;
      e.preventDefault();
      e.stopPropagation();
      if (permFullOpen()) { permFullDrop(); return; }
      if (!(rp.P.back && rp.P.back())) railPopClose(true);
    }, true);
    function railPopInsideTarget(t) {
      if (!t || !t.closest) return false;
      if (rp.P.el.contains(t) || window.WsModelPicker?.owns(rp.P.el, t)) return true;
      return !!t.closest(".radd, .rnew, .rmore, .rfh, .usage-toggle, .settings-toggle, .ep-trigger, .hd-trigger, .pmdlg, .ci-scrim, #ep-au-win, dialog.ws-confirm:has(.rail-close)");
    }
    // Settings suppresses frame hit testing while it is open. Capture its
    // pointerdown before the suppressed frame can swallow the press, reusing
    // the same inside/opener exclusions as the click fallback. Prevent the
    // eventual click from reaching the frame after the suppression is lifted.
    doc.addEventListener("pointerdown", function (e) {
      var t = e.target;
      if (rp.kind !== "settings" || rdrag || rdragged || !rp.P || railPopInsideTarget(t)) return;
      if (window.WsHoldConfirm && (window.WsHoldConfirm.isHolding() || window.WsHoldConfirm.wasJustCancelled())) return;
      e.preventDefault();
      railPopClose(false);
    }, true);
    // A click outside the popover and its + closes it (the warning it
    // opened, and the head's permission chip, count as inside). Capture sees
    // the target before the popover's own handlers redraw it.
    doc.addEventListener("click", function (e) {
      var t = e.target;
      if (rdrag || rdragged || !rp.P || !t || !t.closest) return;
      if (window.WsHoldConfirm && (window.WsHoldConfirm.isHolding() || window.WsHoldConfirm.wasJustCancelled())) return;
      if (railPopInsideTarget(t)) return;
      railPopClose(false);
    }, true);
    // A press inside an iframe never reaches the listener above (the shell's
    // own frames post "press"; a frame of a frame, a card's web page, does
    // not): the window blurs when focus moves into one, which closes it.
    // Checked a tick later, once activeElement names the frame; a blur
    // to another application leaves the popover.
    window.addEventListener("blur", function () {
      setTimeout(function () {
        var a = doc.activeElement;
        if (rp.P && a && a.tagName === "IFRAME") railPopClose(false);
      }, 0);
    });
    window.addEventListener("resize", railPopPlace);
    doc.addEventListener("scroll", function (e) {
      if (!rp.P) return;
      var t = e && e.target, b = rp.btn;
      if (b && t && t !== doc && typeof t.contains === "function" && !t.contains(b)) return;
      railPopPlace();
    }, true);
    if (RAIL_WIDE && RAIL_WIDE.addEventListener) RAIL_WIDE.addEventListener("change", function () { railPopClose(false); });
  }
