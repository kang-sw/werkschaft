  function railMove(row, z) {
    if (railSaving || z.noop || z.refusal) return;
    var o = z.op, name = railName(row), undo = null, link = row.querySelector(".rl");
    var ref = z.ref ? WsRail.refind(railEl, { cls: "rs", attr: "data-rid", val: z.ref }) : null;
    var text = o.op === "attach" ? wsT("js.rail.moved.under", name, railName(WsRail.refind(railEl, { cls: "rs", attr: "data-rid", val: o.parent })))
      : o.op === "detach" ? wsT("js.rail.moved.top", name)
      : o.before ? wsT("js.rail.moved.before", name, railName(ref)) : wsT("js.rail.moved.after", name, railName(ref));
    if (ref && z.zone) {
      if (z.zone === "child" && ref.classList.contains("kcol")) kidFold(ref, false);
      undo = WsRail.moveRow(row, ref, z.zone, function () {
        var b = doc.createElement("div");
        b.className = "rkids";
        return b;
      });
      railMarks();
    }
    if (link) link.focus();
    layoutSave(o, function () {
      if (!undo) return;
      undo();
      railMarks();
      if (link && link.isConnected && (!doc.activeElement || doc.activeElement === doc.body)) link.focus();
    }, function () { railSay(text); });
  }
  if (railEl && WsRail) {
    // The live line the keyboard path and the row menu say their moves in.
    rliveEl = doc.body.appendChild(mk("div", "rlive"));
    rliveEl.setAttribute("role", "status");
    rliveEl.setAttribute("aria-live", "polite");
    if (railBtn) railBtn.addEventListener("click", function (e) {
      if (e.button || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
      e.preventDefault();
      if (typeof shell !== "undefined" && shell && railWide() && typeof ideRailToggleCollapse === "function") {
        ideRailToggleCollapse();
        return;
      }
      railOpen(!railShown());
    });
    if (rscrim) rscrim.addEventListener("click", function () { railOpen(false); });
    // Esc inside the admission notice closes the notice, not the rail.
    railEl.addEventListener("keydown", function (e) {
      if (e.key !== "Escape" || !e.target.closest || !e.target.closest(".admission-feedback")) return;
      e.preventDefault(); e.stopPropagation(); admissionDismiss();
    });
    doc.addEventListener("keydown", function (e) { if (e.key === "Escape" && railShown()) railOpen(false); });
    // Ctrl+` (the physical key, so any layout) also opens memos beside
    // the permanent rail column.
    // A topic body frame holding the focus hands the key over ({wbDoc:
    // "rail"}, the frame listener above).
    doc.addEventListener("keydown", function (e) {
      if (e.code !== "Backquote" || !e.ctrlKey || e.altKey || e.metaKey || e.shiftKey || e.isComposing) return;
      e.preventDefault();
      railKey();
    });
    if (RAIL_WIDE && RAIL_WIDE.addEventListener) RAIL_WIDE.addEventListener("change", function () { railOpen(false); });
    if (topEl) {
      topEl.addEventListener("click", function (e) {
        var usage = e.target.closest && e.target.closest(".usage-toggle");
        if (usage && usageGutter) { e.preventDefault(); railPopOpen("usage", usage); }
      });
      WsRail.topWatch(topEl);
    }
    if (botBarEl) {
      botBarEl.addEventListener("click", function (e) {
        var t = e.target;
        var usage = t.closest && t.closest(".usage-toggle");
        if (usage && usageGutter) { e.preventDefault(); railPopOpen("usage", usage); return; }
        var settings = t.closest && t.closest(".settings-toggle");
        if (settings && gmenu) { e.preventDefault(); railPopOpen("settings", settings); return; }
        var ephemeral = t.closest && t.closest(".ep-trigger");
        if (ephemeral) { e.preventDefault(); railPopOpen("ephemeral", ephemeral); return; }
        var holders = t.closest && t.closest(".hd-trigger");
        if (holders) { e.preventDefault(); railPopOpen("holders", holders); return; }
        var gear = t.closest && t.closest("[data-scope-entry]");
        if (gear && root.hasAttribute("data-can-control")) {
          e.preventDefault();
          e.stopPropagation();
          railGearOpen(gear);
          return;
        }
        var home = t.closest && t.closest(".rail-home");
        if (home) {
          e.preventDefault();
          railHome();
          return;
        }
        var memo = t.closest && t.closest(".memo-count");
        if (memo) {
          e.preventDefault();
          if (memoPad && memoPad.toggle) memoPad.toggle();
          return;
        }
      });
      if (WsRail.botWatch) WsRail.botWatch(botBarEl);
    }
    if (window.WsHoldConfirm) {
      window.WsHoldConfirm.delegate(railEl, ".drstop", {
        mode: "radial",
        shouldHold: function (el) { return el.getAttribute("data-safe") !== "1"; },
        canStart: function (el) { return !el.disabled && !el.classList.contains("busy") && root.hasAttribute("data-sysopen"); },
        onConfirm: function (el, held) { railStop(el, held); railRelease(); },
        onCancel: function () { railRelease(); }
      });
    }
    railEl.addEventListener("click", function (e) {
      var t = e.target;
      var gear = t.closest && t.closest("[data-scope-entry]");
      if (gear && root.hasAttribute("data-can-control")) {
        e.preventDefault();
        e.stopPropagation();
        railGearOpen(gear);
        return;
      }
      var wtt = t.closest && t.closest(".wthd-tog");
      if (wtt) {
        e.preventDefault();
        e.stopPropagation();
        var wtr = wtt.closest(".rwt");
        if (wtr && wtColSet) wtColSet.toggle(wtr.getAttribute("data-g") || "");
        railMarks();
        return;
      }
      if (admissionClick(t)) { e.preventDefault(); return; }
      var kt = t.closest && t.closest(".kidtog");
      if (kt) {
        e.preventDefault();
        var kr = kt.closest(".rs");
        if (kr) kidFold(kr, !kr.classList.contains("kcol"));
        return;
      }
      var settings = t.closest && t.closest(".settings-toggle");
      if (settings && gmenu) { e.preventDefault(); railPopOpen("settings", settings); return; }
      var add = t.closest && t.closest(".radd, .rail-empty-add");
      if (add) {
        e.preventDefault();
        railPopOpen(add.getAttribute("data-add"), add);
        return;
      }
      var forget = t.closest && t.closest(".rforget");
      if (forget) {
        e.preventDefault();
        railForgetHint();
        return;
      }
      var rev = t.closest && t.closest(".rrev");
      if (rev) {
        e.preventDefault();
        railRevive(rev);
        return;
      }
      var fresh = t.closest && t.closest(".rnew");
      if (fresh) {
        e.preventDefault();
        railPopOpen("lead", fresh);
        return;
      }
      var pwt = t.closest && t.closest(".rpwt");
      if (pwt) {
        e.preventDefault();
        railParallelToggle(pwt);
        return;
      }
      var init = t.closest && t.closest(".rgit");
      if (init) {
        e.preventDefault();
        railGitInit(init);
        return;
      }
      var del = t.closest && t.closest(".rdel");
      if (del) {
        e.preventDefault();
        railDelete(del);
        return;
      }
      var sleep = t.closest && t.closest("#railsleep");
      if (sleep) {
        e.preventDefault();
        railSleep(sleep);
        return;
      }
      var fold = t.closest && t.closest(".rfh");
      if (fold) {
        e.preventDefault();
        if (!fold.disabled) railPopOpen("fold", fold);
        return;
      }
      var stopBtn = t.closest && t.closest(".drstop");
      if (stopBtn) {
        e.preventDefault();
        return;
      }
      var trash = t.closest && t.closest(".d-rarchive-trash");
      if (trash) {
        e.preventDefault();
        railArchiveClose(trash);
        return;
      }
      var arch = t.closest && t.closest(".drarch");
      if (arch) {
        e.preventDefault();
        railArchive(arch);
        return;
      }
      var ren = t.closest && t.closest(".drren");
      if (ren) {
        e.preventDefault();
        railRename(ren.closest(".rs"));
        return;
      }
      var cp = t.closest && t.closest(".drcopy");
      if (cp) {
        e.preventDefault();
        copyText(cp.getAttribute("data-copy") || "");
        return;
      }
      // The whole bar toggles the workspace's collapse; its toggle button
      // (.wstog) is the keyboard's way to it.
      var bar = t.closest && t.closest(".wsbar");
      if (bar) {
        var ws = bar.closest(".rws");
        if (ws) colSet.toggle(ws.getAttribute("data-ws") || "");
        railMarks();
        return;
      }
      var ref = t.closest && t.closest("#railref");
      if (ref) {
        if (!window.fetch || ref.classList.contains("busy")) return;
        ref.classList.add("busy");
        fetch("/rail/refresh", { method: "POST", credentials: "same-origin" }).then(function () { ref.classList.remove("busy"); }, function () { ref.classList.remove("busy"); });
        return;
      }
      // Picking a session navigates; the draft is saved first and the
      // overlay closes, so a back navigation finds the page as it was. The
      // shell keeps its page (and the memo pad's state) and shows the
      // session's frame (the shell's link clicks, below). Picking the open
      // session again does nothing; the footer's Home button returns to
      // the index. A modified click keeps the link's own behaviour.
      var home = t.closest && t.closest(".rail-home");
      if (home) {
        e.preventDefault();
        railHome();
        return;
      }
      var revealJump = t.closest && t.closest(".conv-reveal-jump");
      if (revealJump && !e.button && !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey) {
        e.preventDefault();
        var jumpHref = revealJump.getAttribute("href") || "";
        railRevealClear();
        if (!shell) { saveDraft(); if (memoPad) memoPad.remember(); }
        railOpen(false);
        if (jumpHref) go(jumpHref);
        return;
      }
      var pick = t.closest && t.closest("a[href]");
      if (pick) {
        var prow = pick.closest(".rs");
        if (prow && rid && prow.getAttribute("data-rid") === rid && !e.button && !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey) {
          e.preventDefault();
          return;
        }
        if (!shell) { saveDraft(); if (memoPad) memoPad.remember(); }
        if (pick.closest(".rfpop")) railPopClose(false);
        railOpen(false);
      }
    });
    // Left and Right on a focused parent row collapse and expand it (with
    // Alt they are the keyboard path's, not this).
    railEl.addEventListener("keydown", function (e) {
      if ((e.key !== "ArrowLeft" && e.key !== "ArrowRight") || e.altKey || e.ctrlKey || e.metaKey || e.shiftKey || e.isComposing) return;
      var t = e.target, row = t.closest && !t.closest("input, textarea, .rfpop") ? t.closest(".rs") : null;
      if (!row || !row.querySelector(".kidtog")) return;
      e.preventDefault();
      kidFold(row, e.key === "ArrowLeft");
    });
    // The keyboard path: Alt and an arrow on a focused row move it
    // (WsRail.keyMove; railMove): Up and Down past the next row of its
    // level, Right under the top-level row above it as its last child,
    // Left out of its parent. One move posts at a time (another key
    // meanwhile does nothing, as two posts in flight could land out of
    // order), and a refused one toasts the route's reason. Alt+Left and
    // Alt+Right are also the browser's Back and Forward (Windows, Linux;
    // under the iframe shell a Back would pop the shell's history), so the
    // row takes them even when they move nothing. Shift+F10 and the
    // ContextMenu key open the row's menu (railRowMenu).
    var RAIL_KEYS = { ArrowUp: "up", ArrowDown: "down", ArrowRight: "in", ArrowLeft: "out" };
    railEl.addEventListener("keydown", function (e) {
      var t = e.target, row = t.closest && !t.closest("input, textarea, .rfpop") ? t.closest(".rs") : null;
      if (!row || e.ctrlKey || e.metaKey || e.isComposing) return;
      if (!e.altKey && ((e.key === "F10" && e.shiftKey) || e.key === "ContextMenu")) {
        e.preventDefault();
        railRowMenu(row, null);
        return;
      }
      var dir = RAIL_KEYS[e.key];
      if (!dir || !e.altKey || e.shiftKey) return;
      e.preventDefault();
      if (railSaving > 0 || rdrag || railEditing()) return;
      var z = WsRail.keyMove(row, dir);
      if (z && z.refusal) toast(wsT(WsRail.layoutRefusal(z.refusal)));
      else if (z) railMove(row, z);
    });
    // The rail list keeps its scroll across navigations.
    var savedRailTop = parseInt(load(RAIL_SCROLL_KEY), 10);
    window.addEventListener("pagehide", function () { var top = railScrollTop(); if (top !== null) save(RAIL_SCROLL_KEY, String(Math.round(top))); });
    railMarks();
    if (isFinite(savedRailTop)) railScrollTo(savedRailTop);
    railOpen(!!(memoPad && memoPad.resume()));
    layoutImport();
  }

  // --- rail drag: sessions in their tree, workspaces among themselves ---
  // A live session row drags by its grip (the gutter left of its harness
  // icon) or, with a mouse or pen, by its whole body, a parent with its
  // children; a workspace section drags by its bar among the sections.
  // Over a live row its halves are a line before or after it at its
  // level (WsRail.dropZone with halves), which reorders, attaches among a
  // parent's children, or detaches a child to the top level of its own
  // group; a top-level row takes a parent with its shown children as one
  // unit (rdUnit), so it lands top-level before or after that unit and
  // joins children only by the dwell below. The pointer held still
  // RD_NEST in a valid parent's middle half
  // instead attaches the row as its last child (the parent outlined, no
  // line). The child zone is never armed by a pass alone: it once took the
  // middle half of every top-level row at once, so a drop aimed at a row
  // nested under it, and its quarters left 7px for a reorder on a
  // one-line row. Anywhere else in its own
  // group the drop takes the nearest place among its top-level peers on
  // its side of the stars. A line shows where it lands, clamped to the
  // list's edge when that place is scrolled out of view, and the drop
  // shows at once and posts its op to the rail layout (layoutSave), which
  // the next rail swap shows; a refused op goes back to where it stood,
  // with the reason in a toast. Over a place it cannot land (another
  // workspace or worktree, the other side of the stars, an ended row, too
  // deep) the cursor says no and a hint says why. A press that never moves past
  // RD_SLOP stays a click (a row's link opens). A row's buttons and rename
  // field never drag, nor does a touch on a row off its grip; a
  // touch on a grip drags with no hold, while a touch on a bar drags only
  // after holding still for RD_HOLD, so a swipe still scrolls the list. No
  // drag starts from a button in a bar (+, forget); the bar's own toggle is
  // the bar. A link's native drag would take the pointer away, so it is
  // cancelled. Every rail swap waits from the press until it ends
  // (railGate), and a node replaced anyway is found again by its reply-id
  // or path.
  var RD_SLOP = 5, RD_HOLD = 380, RD_EDGE = 48, RD_NEST = 600;
  var rdragged = false, rdLineEl = null, rdHintEl = null, rdKidEl = null, rdRaf = 0;
  function rdPeers(item) {
    var ws = item.classList.contains("rws"), wt = item.classList.contains("rwt");
    return Array.prototype.filter.call(item.parentNode.children, function (c) {
      return ws ? c.classList.contains("rws") : wt ? c.classList.contains("rwt") : c.classList.contains("rs") && !c.classList.contains("ended");
    });
  }
  function rdLine(box) {
    if (!box) { if (rdLineEl) rdLineEl.hidden = true; return; }
    if (!rdLineEl) {
      rdLineEl = doc.body.appendChild(doc.createElement("div"));
      rdLineEl.className = "rdrop";
      rdLineEl.setAttribute("aria-hidden", "true");
    }
    rdLineEl.style.left = box.left + "px";
    rdLineEl.style.width = box.width + "px";
    rdLineEl.style.top = box.top + "px";
    rdLineEl.hidden = false;
  }
  var rdHintMig = false, rdHintText = "", rdHintDrno = false, rdHintLife = "";
  function rdHintShow(text, mig, x, y, life) {
    var drno = !mig && !life;
    if (rdHintDrno !== drno) { rdHintDrno = drno; root.classList.toggle("drno", drno); }
    if (!rdHintEl) {
      rdHintEl = doc.body.appendChild(doc.createElement("div"));
      rdHintEl.className = "drhint";
      rdHintEl.setAttribute("role", "status");
    }
    if (rdHintMig !== !!mig) { rdHintMig = !!mig; rdHintEl.classList.toggle("rmig", rdHintMig); }
    if (rdHintLife !== (life || "")) {
      rdHintLife = life || "";
      if (life) rdHintEl.setAttribute("data-life", life);
      else rdHintEl.removeAttribute("data-life");
    }
    if (rdHintText !== text) { rdHintText = text; rdHintEl.textContent = text; }
    rdHintEl.style.setProperty("--hint-x", Math.round(x + 14) + "px");
    rdHintEl.style.setProperty("--hint-y", Math.round(y + 16) + "px");
    if (rdHintEl.hidden) rdHintEl.hidden = false;
  }
  // rdHint shows why a drop is refused (why, a WsRail.dropRefusal value)
  // beside the pointer, with the not-allowed cursor; an empty why hides it.
  function rdHint(why, x, y) {
    if (!why) {
      if (rdHintDrno) { rdHintDrno = false; root.classList.remove("drno"); }
      if (rdHintEl && !rdHintEl.hidden) rdHintEl.hidden = true;
      return;
    }
    rdHintShow(wsT(WsRail.layoutRefusal(why)), false, x, y);
  }
  // rdKid outlines row, the parent a drop would attach to (the child
  // zone); none clears it.
  function rdKid(row) {
    if (rdKidEl === row) return;
    if (rdKidEl) rdKidEl.classList.remove("rdkid");
    rdKidEl = row || null;
    if (rdKidEl) rdKidEl.classList.add("rdkid");
  }
  // rdBottom is the bottom of row's unit: its children's box while it shows.
  function rdBottom(row) {
    var k = row.nextElementSibling, b = row.getBoundingClientRect().bottom;
    return k && k.classList.contains("rkids") && !row.classList.contains("kcol") ? Math.max(b, k.getBoundingClientRect().bottom) : b;
  }
  // rdUnit is the parent whose shown children make one unit with it, for
  // row: row itself when its children show, its parent when it is one of
  // them; else null.
  function rdUnit(row) {
    var box = row.parentNode, kids = row.nextElementSibling;
    if (box && box.classList.contains("rkids")) {
      var p = box.previousElementSibling;
      return p && p.classList.contains("rs") && !p.classList.contains("ended") ? p : null;
    }
    return kids && kids.classList.contains("rkids") && !row.classList.contains("kcol") && kids.querySelector(":scope > .rs") ? row : null;
  }
  // rdHomePeers are a dragged row's top-level peers for a drop over no
  // row: the live rows of its own group's list (WsRail.homeRows).
  function rdHomePeers(item) {
    var box = WsRail.homeRows(item);
    return box ? Array.prototype.filter.call(box.children, function (c) {
      return c.classList.contains("rs") && !c.classList.contains("ended");
    }) : [];
  }
  // rdRow places a session row's drop (rdOver): d.z the zone and op, or
  // none with no line (no drop there, or one that changes nothing) or the
  // hint (refused).
  function rdRow(d, over, x, y, lr) {
    var row = over && over.closest ? over.closest(".rs") : null, z = null, ref = null;
    // Left of a child row (a grip held at the top-level indent) the
    // pointer is over its indent: the row is the one at its height.
    if (!row && lr) {
      var mid = doc.elementFromPoint(lr.left + lr.width / 2, y);
      row = mid && mid.closest ? mid.closest(".rs") : null;
    }
    if (row && (!railEl.contains(row) || row.classList.contains("ended"))) row = null;
    if (row) {
      var rr = row.getBoundingClientRect(), df = WsRail.rowFacts(d.item), tf0 = WsRail.rowFacts(row);
      var frac = rr.height ? (y - rr.top) / rr.height : 0.5, kz = WsRail.dropZone(df, tf0, frac);
      // The child zone (a valid parent's middle half) arms only once the
      // pointer has dwelt there RD_NEST: a pass over a row on the way is a
      // line at its halves, the same line the drop lands on.
      if (kz && kz.zone === "child") rdDwell(d, tf0.rid);
      else rdDwell(d, "");
      var unit = !df.parent ? rdUnit(row) : null;
      if (kz && kz.zone === "child" && d.nest === tf0.rid) z = kz;
      else if (unit) {
        // A top-level row lands among top-level units: over a parent whose
        // children show, or over one of those children, the parent with
        // its children splits in halves, before the parent or after its
        // last child. The seam under a last child (where the line would
        // also be the next row's top) is otherwise a child's place, and a
        // top-level row aimed between two top-level rows nested there.
        var ut = unit.getBoundingClientRect().top, ub = rdBottom(unit), uf = WsRail.rowFacts(unit);
        uf.first = "";
        z = WsRail.dropZone(df, uf, ub > ut ? (y - ut) / (ub - ut) : 0.5, true);
        row = unit;
      } else z = WsRail.dropZone(df, tf0, frac, true);
      ref = row;
      if (z && z.ref !== row.getAttribute("data-rid")) ref = row.nextElementSibling && row.nextElementSibling.firstElementChild;
      if (d.labels && z?.op && z.zone !== "child" && (z.op.op === "detach" || (!df.parent && z.op.op === "move"))) {
        z = d.labels.reorder(z.ref, z.zone === "after") || z;
      }
    } else {
      rdDwell(d, "");
      var why = WsRail.dropRefusal(d.item, over);
      if (why) z = { refusal: why };
      else if (d.labels) z = d.labels.destination(over, y) || d.labels.background(y);
      else {
        var peers = rdHomePeers(d.item), at = peers.length, i;
        for (i = 0; i < peers.length; i++) {
          var pr = peers[i].getBoundingClientRect();
          if (y < pr.top + pr.height / 2) { at = i; break; }
        }
        if (peers.length) {
          ref = peers[Math.min(at, peers.length - 1)];
          var tf = WsRail.rowFacts(ref);
          tf.first = "";
          z = WsRail.dropZone(WsRail.rowFacts(d.item), tf, at < peers.length ? 0 : 1);
        }
      }
    }
    rdHint(z && z.refusal ? z.refusal : "", x, y);
    if (z?.error) rdHintShow(rdLabelError(z.error), false, x, y);
    if (!z || z.refusal || z.noop) { rdLine(null); return; }
    if (z.transfer || z.error || z.line) {
      d.z = z;
      d.noop = false;
      rdKid(z.mark);
      rdRestoreLine(z.line, null, lr);
      return;
    }
    if (!ref || WsRail.dropNoop(d.item, z)) { rdLine(null); return; }
    d.z = z;
    d.noop = false;
    if (z.zone === "child") { rdKid(ref); rdLine(null); return; }
    var box = ref.getBoundingClientRect(), top = Math.round((z.zone === "after" ? rdBottom(ref) : box.top) - 1);
    if (lr) top = Math.max(Math.round(lr.top), Math.min(Math.round(lr.bottom) - 2, top));
    rdLine({ left: box.left, width: box.width, top: top });
  }
  // rdDwell tracks the pointer over a valid parent's child zone (rid, ""
  // for none): RD_NEST after it entered that zone, without leaving it,
  // d.nest arms it and the drop is redrawn; leaving it disarms.
  function rdDwell(d, rid) {
    if (d.dwell === rid) return;
    clearTimeout(d.dwellTimer);
    d.dwell = rid;
    d.nest = "";
    if (!rid) return;
    d.dwellTimer = setTimeout(function () {
      if (rdrag !== d || !d.on || d.dwell !== rid) return;
      d.nest = rid;
      rdOver(d.x, d.y);
    }, RD_NEST);
  }
  // rdItem keeps the press on its item: a node a swap replaced anyway is
  // found again (WsRail.refind) and takes the drag's marks. False when it is
  // gone.
  function rdItem(d) {
    if (d.item.isConnected) return true;
    var n = WsRail.refind(railEl, d.key);
    if (!n) return false;
    d.item = n;
    d.migSrc = undefined;
    d.labels = undefined;
    if (d.on) {
      n.classList.add("rdrag");
      if (d.lifeEligible && n.classList.contains("rs")) {
        var dm = WsRail.rowMeta(n);
        if (dm && dm.box) dm.box.classList.add("d-rlife-src");
      }
      try { n.setPointerCapture(d.id); } catch (x) { /* no capture: the moves still land on the document */ }
    }
    return true;
  }
  var rdLifeEl = null, rdLifeCls = "", lifeBusy = Object.create(null);
  function rdLifeMark(el, sec, kind) {
    var cls = !el ? "" : (kind === "rfh" ? (sec === "del" ? "d-rdrop-del" : "d-rdrop-arch") : "d-rdrop-list");
    if (rdLifeEl === el && rdLifeCls === cls) return;
    if (rdLifeEl && rdLifeCls) rdLifeEl.classList.remove(rdLifeCls);
    rdLifeEl = el || null;
    rdLifeCls = cls;
    if (rdLifeEl && rdLifeCls) rdLifeEl.classList.add(rdLifeCls);
  }
  function rdClearLifeUI() {
    rdLifeMark(null);
    root.classList.remove("rdragging-life");
    q(".rsessions.d-rlife-src", railEl).forEach(function (b) { b.classList.remove("d-rlife-src"); });
  }
  function rdLifeHit(x, y, over, dm, labels) {
    var i, els, r;
    els = railEl.querySelectorAll(".rfh");
    for (i = 0; i < els.length; i++) {
      r = els[i].getBoundingClientRect();
      if (r.width > 0 && r.height > 0 && x >= r.left && x <= r.right && y >= r.top && y <= r.bottom) {
        return { section: els[i].getAttribute("data-k") === "del" ? "del" : "arch", groupKey: WsRail.groupKey(els[i]), targetEl: els[i], kind: "rfh" };
      }
    }
    if (dm && (dm.section === "arch" || dm.section === "del")) {
      var row = over && over.closest ? over.closest(".rs") : null;
      if (!row && railEl.contains(over)) {
        var lr = railEl.getBoundingClientRect();
        if (x >= lr.left && x <= lr.right) {
          var mid = doc.elementFromPoint(lr.left + lr.width / 2, y);
          row = mid && mid.closest ? mid.closest(".rs") : null;
        }
      }
      if (row && railEl.contains(row) && WsRail.rowSection(row) === "active") {
        var rr = row.getBoundingClientRect();
        return {
          section: "active",
          groupKey: WsRail.groupKey(row),
          targetRow: row,
          frac: rr.height > 0 ? Math.max(0, Math.min(1, (y - rr.top) / rr.height)) : 0.5,
          box: WsRail.activeRowsBox(row)
        };
      }
      var grp = over && over.closest ? over.closest(".rwt, .rws") : null;
      if (grp && railEl.contains(grp)) {
        var box = WsRail.activeRowsBox(grp);
        if (box) {
          {
            var topRows = labels?.visible || WsRail.activeTopRows(box);
            var frac = 0;
            if (topRows.length) {
              var firstR = topRows[0].getBoundingClientRect();
              frac = y < firstR.top ? 0 : 1;
            }
            return { section: "active", groupKey: WsRail.groupKey(grp), targetRow: null, frac: frac, box: box };
          }
        } else if (grp.classList.contains("rws") && (grp.getAttribute("data-ws") || "") !== dm.ws) {
          return { section: "active", groupKey: (grp.getAttribute("data-ws") || "") + "\0ws", targetRow: null, frac: 0, box: null };
        }
      }
    }
    return null;
  }
  function rdRestoreLine(rp, box, lr) {
    if (!rp || (!rp.ref && !rp.boxTop)) { rdLine(null); return; }
    var left, width, top;
    if (rp.ref) {
      var rr = rp.ref.getBoundingClientRect();
      left = rr.left; width = rr.width;
      top = Math.round((rp.after ? rdBottom(rp.ref) : rr.top) - 1);
    } else if (box) {
      var br = box.getBoundingClientRect();
      left = br.left; width = br.width;
      top = Math.round(br.top - 1);
    } else {
      rdLine(null);
      return;
    }
    if (lr) top = Math.max(Math.round(lr.top), Math.min(Math.round(lr.bottom) - 2, top));
    rdLine({ left: left, width: width, top: top });
  }
  // A hosted lead dropped over another workspace, or another worktree of
  // its own, is a Move/Clone (WsRailMigrate): rdMig marks that place and
  // keeps it in d.mig, and the drop opens the dialog instead of a layout
  // op. False leaves the drop to rdRow (same-group places and refusals).
  var rdMigEl = null;
  function rdMigMark(el) {
    if (rdMigEl === el) return;
    if (rdMigEl) rdMigEl.classList.remove("d-rmig-target");
    rdMigEl = el || null;
    if (rdMigEl) rdMigEl.classList.add("d-rmig-target");
  }
  function rdWtAdmitted(rwt) {
    if (!rwt) return true;
    if (rwt.classList.contains("d-pend")) return false;
    var adm = rwt.getAttribute("data-admission");
    if (adm && adm !== "admitted") return false;
    return !rwt.closest(".rpend, .rrej");
  }
  function rdMigSrc(d, dm) {
    if (d.migSrc !== undefined) return d.migSrc;
    if (!dm) dm = WsRail.rowMeta(d.item);
    d.migSrc = dm ? { rid: dm.rid, local: root.hasAttribute("data-sysopen"), hosted: dm.hosted, child: dm.child, retired: dm.retired, section: dm.section, ws: dm.ws, wt: dm.wt } : null;
    return d.migSrc;
  }
  function rdMig(d, over, x, y, dm) {
    var M = window.WsRailMigrate, src = M ? rdMigSrc(d, dm) : null;
    if (!M || !M.eligible(src)) return false;
    var rws = over && over.closest ? over.closest(".rws") : null;
    if (!rws || !railEl.contains(rws)) return false;
    var rwt = over.closest(".rwt");
    if (rwt && !rws.contains(rwt)) rwt = null;
    var wtAdmitted = rdWtAdmitted(rwt);
    if (!wtAdmitted) return false;
    var tg = M.dropTarget(src, { ws: rws.getAttribute("data-ws") || "", wt: rwt ? rwt.getAttribute("data-g") || "" : "", wtAdmitted: wtAdmitted });
    if (!tg) return false;
    d.mig = tg;
    d.migEl = tg.worktree && rwt ? rwt : rws;
    d.noop = false;
    rdLine(null);
    rdHintShow(wsT("js.rail.mig.drop_hint"), true, x, y);
    return true;
  }
  function rdMigOpen(item, tg) {
    var M = window.WsRailMigrate;
    if (!M) return;
    M.open({ rid: item.getAttribute("data-rid") || "", label: railName(item), mode: "move", workspace: tg.workspace, worktree: tg.worktree, onOpenSession: function (u) { go(u); }, toast: toast });
  }
  function rdRowOrLife(d, over, x, y, lr) {
    var dm = WsRail.rowMeta(d.item), canCtrl = root.hasAttribute("data-can-control");
    if (dm && d.labels === undefined) {
      var home = dm.section === "active" ? WsRail.homeRows(d.item) : dm.box;
      d.labels = window.WsLabelFolders?.drag(d.item, home) || null;
    }
    var hit = dm ? rdLifeHit(x, y, over, dm, d.labels) : null;
    if (dm && dm.section === "active" && (!hit || hit.section === "active")) {
      rdLifeMark(null);
      d.life = null;
      if (rdMig(d, over, x, y, dm)) { rdDwell(d, ""); return; }
      rdRow(d, over, x, y, lr);
      return;
    }
    rdDwell(d, "");
    var activeRows = hit?.section === "active" && !d.labels ? WsRail.activeTopRows(hit.box || dm?.box) : [];
    var res = WsRail.lifecycleDrop(dm, hit, { canControl: canCtrl, activeRows: activeRows });
    if (!res) {
      rdLifeMark(null); rdLine(null); rdHint(""); d.life = null; d.noop = true;
      return;
    }
    if (res.refusal) {
      rdLifeMark(null); rdLine(null); d.life = null; d.noop = true;
      if (hit?.section === "arch" && res.refusal === "child_life") rdHintShow(wsT("js.rail.archive.child"), false, x, y);
      else rdHint(res.refusal, x, y);
      return;
    }
    if (res.noop || railLifeBusy(res)) {
      rdLifeMark(null); rdLine(null); d.life = null; d.noop = true;
      rdHintShow(wsT(res.noop ? "js.rail.drag.unchanged" : "js.rail.drag.pending", railName(d.item)), false, x, y);
      return;
    }
    res.sourceSection = dm.section;
    d.life = res;
    d.noop = false;
    if (res.targetSection === "active") {
      rdHint("");
      rdLifeMark(null);
      if (d.labels && d.labels.nodes.length) {
        var plan = d.labels.restore(hit.targetRow || over.closest(".rlabel-folder"), hit.frac >= 0.5);
        if (!plan.op) { d.noop = true; rdHint("level", x, y); rdLine(null); return; }
        rdKid(plan.mark);
        res.restore = Object.assign({ op: plan.op }, plan.line);
      }
      rdRestoreLine(res.restore, hit && hit.box ? hit.box : (dm ? dm.box : null), lr);
    } else {
      rdLine(null);
      rdLifeMark(hit.targetEl, res.targetSection, hit.kind);
      var key = res.action === "delete" ? "js.rail.close.preview" :
        res.action === "reopen-archive" ? "js.rail.archive.reopen" : "js.rail.archive.preview";
      rdHintShow(wsT(key, railName(d.item)), false, x, y, res.targetSection);
    }
  }
  // rdOver places the drop at the pointer (x, y): a session row's by
  // rdRow, a workspace's before the first section whose middle is below y,
  // else after the last. A drop that would leave the item where it stands
  // shows no line, and one the pointer's place refuses shows the hint
  // instead. Near the list's top or bottom edge the list scrolls, and
  // keeps scrolling while the pointer stays there.
  function rdOver(x, y) {
    rdOverAt(x, y);
    var d = rdrag, mig = d && d.on && d.mig ? d.migEl : null;
    rdMigMark(mig);
    if (!mig && rdHintEl && rdHintMig && !rdHintEl.hidden) rdHint("");
  }
  function rdOverAt(x, y) {
    var d = rdrag, list = $("rlist");
    if (!d || !d.on || d.releaseTimer) return;
    d.x = x;
    d.y = y;
    var remoteOver = d.remote && rcPointerOver(x, y);
    var lr = list ? list.getBoundingClientRect() : null;
    d.edge = lr ? (y < lr.top + RD_EDGE ? -1 : y > lr.bottom - RD_EDGE ? 1 : 0) : 0;
    if (d.edge && !rdRaf) rdRaf = requestAnimationFrame(rdScroll);
    d.noop = true;
    d.z = null;
    d.life = null;
    d.mig = null;
    rdKid(null);
    if (remoteOver || !railEl.contains(doc.elementFromPoint(x, y))) {
      d.edge = 0; rdLifeMark(null); rdLine(null); rdHint(""); return;
    }
    if (!rdItem(d)) { rdHint(""); rdLine(null); rdLifeMark(null); return; }
    if (d.item.classList.contains("rs")) { rdRowOrLife(d, doc.elementFromPoint(x, y), x, y, lr); return; }
    var wt = d.item.classList.contains("rwt");
    var why = wt ? WsRail.dropRefusal(d.item, doc.elementFromPoint(x, y)) : "";
    rdHint(why, x, y);
    if (why) { rdLine(null); return; }
    var peers = rdPeers(d.item), at = peers.length, i;
    for (i = 0; i < peers.length; i++) {
      var r = (wt ? peers[i].querySelector(".wthd") : peers[i]).getBoundingClientRect();
      if (y < r.top + r.height / 2) { at = i; break; }
    }
    var me = peers.indexOf(d.item);
    d.noop = at === me || at === me + 1;
    d.ref = at < peers.length ? peers[at] : peers[peers.length - 1];
    d.after = at === peers.length;
    if (d.noop) { rdLine(null); return; }
    var rr = d.ref.getBoundingClientRect(), top = d.after ? rr.bottom : rr.top;
    if (!d.after && at > 0) top = (peers[at - 1].getBoundingClientRect().bottom + rr.top) / 2;
    top = Math.round(top - 1);
    if (lr) top = Math.max(Math.round(lr.top), Math.min(Math.round(lr.bottom) - 2, top));
    rdLine({ left: rr.left, width: rr.width, top: top });
  }
  function rdScroll() {
    rdRaf = 0;
    var d = rdrag, list = $("rlist");
    if (!d || !d.on || d.releaseTimer || !d.edge || !list) return;
    var was = list.scrollTop;
    list.scrollTop += d.edge * 8;
    if (list.scrollTop === was) return;
    rdOver(d.x, d.y);
  }
  function rdStart(e) {
    if (rdrag || !e.isPrimary || (e.button !== undefined && e.button !== 0)) return;
    var t = e.target, item, grip = t.closest && t.closest(".drgrip");
    if (!t.closest || t.closest(".rfpop")) return;
    // Eligible header touch holds belong to the context menu. Mouse/pen
    // header dragging and touch dragging from session grips keep their owners.
    if (e.pointerType === "touch" && railHeaderInfo(t)) return;
    // A mouse or pen press drags a live row from anywhere on it but its
    // buttons and its rename field; a touch drags by the grip alone (on
    // the rest of the row it scrolls the list or holds for the row menu).
    var body = !grip && e.pointerType !== "touch" && !t.closest("button, input, textarea, select, [contenteditable]") ? t.closest(".rs") : null;
    if (t.closest("[data-scope-entry]")) return;
    if (grip || body) {
      item = (grip || body).closest(".rs");
      if (!item || !railEl.contains(item)) return;
      var folded = item.classList.contains("ended") || item.classList.contains("archived") || !!item.parentNode.closest(".rended");
      if (folded) {
        var gEl = item.querySelector(".drgrip");
        if (e.pointerType === "touch" && !(gEl && gEl.getAttribute("data-drag") === "1" && root.hasAttribute("data-can-control"))) return;
      }
    } else {
      var b = t.closest("button"), hd = t.closest(".wthd"), bar = hd || t.closest(".wsbar");
      if ((b && (hd || !b.classList.contains("wstog"))) || !bar || !railEl.contains(bar)) return;
      item = bar.closest(hd ? ".rwt" : ".rws");
      if (!item || (rdPeers(item).length < 2 && !rcRailPayload(t))) return;
    }
    var touch = e.pointerType === "touch";
    rdrag = { item: item, key: WsRail.itemKey(item), id: e.pointerId, x0: e.clientX, y0: e.clientY, x: e.clientX, y: e.clientY, on: false, remote: shell && rcRailPayload(grip ? item : t), touch: touch, hold: touch && !grip, timer: 0, ref: null, after: false, z: null, life: null, lifeEligible: false, mig: null, migEl: null, migSrc: undefined, noop: true, edge: 0, dwell: "", dwellTimer: 0, nest: "" };
    if (rdrag.hold) rdrag.timer = setTimeout(function () { if (rdrag && !rdrag.on) rdBegin(); }, RD_HOLD);
  }
  function rdBegin() {
    if (railSaving > 0 || railEditing()) { rdEnd(null); return; }
    var d = rdrag;
    if (!rdItem(d)) { rdEnd(null); return; }
    d.on = true;
    if (d.remote) rcStartRailDrag(d.remote);
    // an open archived/deleted popup would cover the rows and the fold
    // buttons the drag aims at
    if (rp.P && rp.kind === "fold") railPopClose(false);
    try { d.item.setPointerCapture(d.id); } catch (x) { /* no capture: the moves still land on the document */ }
    d.item.classList.add("rdrag");
    root.classList.add("rdragging");
    if (d.item.classList.contains("rs")) {
      var dm = WsRail.rowMeta(d.item), elig = WsRail.lifecycleEligibility(dm, root.hasAttribute("data-can-control"));
      d.lifeEligible = elig.eligible;
      if (elig.eligible && dm && dm.box) {
        root.classList.add("rdragging-life");
        dm.box.classList.add("d-rlife-src");
      }
    }
    var sel = window.getSelection && window.getSelection();
    if (sel && sel.removeAllRanges) sel.removeAllRanges();
    rdOver(d.x, d.y);
  }
  function rdMove(e) {
    var d = rdrag;
    if (!d || e.pointerId !== d.id) return;
    // Trackpads can clear the button bit just before delivering pointerup.
    if (e.pointerType === "mouse" && e.buttons !== undefined && (e.buttons & 1) === 0) {
      if (!d.on) { rdEnd(null); return; }
      if (!d.releaseTimer) d.releaseTimer = setTimeout(function () { if (rdrag === d) rdEnd(null); }, 100);
      return;
    }
    clearTimeout(d.releaseTimer);
    d.releaseTimer = 0;
    if (!d.on) {
      if (Math.abs(e.clientX - d.x0) <= RD_SLOP && Math.abs(e.clientY - d.y0) <= RD_SLOP) return;
      // A touch on a bar that moves before its hold is a scroll.
      if (d.hold) { rdEnd(null); return; }
      d.x = e.clientX;
      d.y = e.clientY;
      rdBegin();
      if (!rdrag) return;
    }
    e.preventDefault();
    rdOver(e.clientX, e.clientY);
  }
  // rdEnd ends the press or drag; only a release drops (a cancel, or a
  // release this page never heard, leaves the rail as it stood). A drop
  // moves the item at once and posts its op (rdDrop for a session row,
  // rdSave for a workspace). A drag's click is
  // swallowed (the capture listener below), and the rail swap held since
  // the press lands after it, or after the move's answer.
  function rdEnd(e) {
    var d = rdrag;
    if (!d || (e && e.pointerId !== d.id)) return;
    clearTimeout(d.releaseTimer);
    d.releaseTimer = 0;
    if (d.on && !d.item.isConnected) rdOver(d.x, d.y);
    rdrag = null;
    clearTimeout(d.timer);
    clearTimeout(d.dwellTimer);
    if (d.on) {
      d.item.classList.remove("rdrag");
      root.classList.remove("rdragging");
      if (typeof rdClearLifeUI === "function") rdClearLifeUI();
      rdLine(null);
      rdHint("");
      rdKid(null);
      rdMigMark(null);
      rdragged = true;
      setTimeout(function () { rdragged = false; }, 0);
      var remoteDrop = d.remote && e && e.type === "pointerup" && rcPointerDrop(e.clientX, e.clientY);
      if (d.remote) rcEndRailDrag();
      try { d.item.releasePointerCapture(d.id); } catch (x) {}
      if (!remoteDrop && e && e.type === "pointerup" && !d.noop && d.item.isConnected) {
        if (d.mig) rdMigOpen(d.item, d.mig); else if (d.life) rdDropLife(d.item, d.life); else if (d.z) rdDrop(d.item, d.z); else rdSave(d.item, d.ref, d.after);
      }
      railMarks();
    }
    // The press's click lands first, on the nodes it pressed.
    setTimeout(railRelease, 0);
  }
  function lifeErr(act, status, text) {
    if (act === "archive") return archErr("hide", status, text);
    if (act === "unarchive") return archErr("unhide", status, text);
    return leadErr(status, text);
  }
  function railLifeBusy(plan) {
    var id = plan.rid;
    if (lifeBusy[id] || leadActions.has(id) || stopBusy === id) return true;
    return (plan.action === "archive" || plan.action === "unarchive") && !!(archBusy || closeArchiveBusy || subagentClosing[id]);
  }
  function railExecLife(plan, name) {
    if (!plan || plan.action === "delete" || !plan.rid || !plan.url || !root.hasAttribute("data-can-control") || railLifeBusy(plan)) return;
    var visibility = plan.action === "archive" || plan.action === "unarchive";
    if (visibility) {
      archBusy = plan.rid;
      leadActions.add(plan.rid);
      syncArchiveControls();
    }
    lifeBusy[plan.rid] = plan.action;
    var heldSwap = !!plan.restore;
    if (heldSwap) railSaving++;
    railPost(plan.url, plan.body || {}, function (status, v, s) {
      delete lifeBusy[plan.rid];
      if (visibility) {
        archBusy = "";
        leadActions.delete(plan.rid);
        syncArchiveControls();
        if (rid === plan.rid && (hostedPage || handedPage)) {
          leadEpoch++;
          if (status === 200 && v.id === rid) lead.st = v;
          else leadFetch();
          leadDraw();
        }
        if (rp.kind === "row" && rp.ws === plan.rid) rp.P.sess?.fetch();
      }
      if (status < 200 || status >= 300) {
        if (heldSwap) railSaving--;
        toast(lifeErr(plan.action, status, s));
        if (heldSwap) railRelease();
        return;
      }
      if (visibility) toast(wsT(plan.action === "archive" ? "js.rail.archive.success" : "js.rail.unarchive.success", name));
      if (plan.action === "reopen-active" || plan.action === "reopen-archive") clearRailClosed(plan.rid);
      if (heldSwap) {
        var moveOp = plan.restore && plan.restore.op;
        if (moveOp) {
          layoutSave(moveOp, function () {});
        }
        railSaving--;
        if (!moveOp) railRelease();
      }
    }, visibility ? 30000 : 0);
  }
  function rdDropLife(item, plan) {
    var source = WsRail.rowMeta(item);
    if (!source || source.rid !== plan.rid || !WsRail.lifecycleEligibility(source, root.hasAttribute("data-can-control")).eligible ||
        source.section !== plan.sourceSection) return;
    if (plan.action === "delete") {
      requestRailClose(plan.rid, item.querySelector(".rl") || item, function (id) {
        var dm = WsRail.rowMeta(railCloseRow(id));
        return dm && dm.section !== "del" && WsRail.lifecycleEligibility(dm, root.hasAttribute("data-can-control")).eligible;
      });
      return;
    }
    railExecLife(plan, railName(item));
  }
  // rdDrop shows a session row's drop (z, from WsRail.dropZone) at once
  // (WsRail.moveRow) and posts its op, with an undo that puts the rows back.
  function rdDrop(item, z) {
    if (z.error) { toast(rdLabelError(z.error)); return; }
    if (z.transfer) { railLabelDrop(item, z.transfer); return; }
    var ref = WsRail.refind(railEl, { cls: "rs", attr: "data-rid", val: z.ref });
    if (!ref) return;
    var undo = WsRail.moveRow(item, ref, z.zone, function () {
      var b = doc.createElement("div");
      b.className = "rkids";
      return b;
    });
    railMarks();
    layoutSave(z.op, function () { undo(); railMarks(); });
  }
  // rdSave drops a workspace or complete worktree group next to ref and
  // posts wsmove/wtmove, with an undo that restores the whole subtree.
  function rdSave(item, ref, after) {
    var box = item.parentNode, next = item.nextSibling;
    if (!WsRail.drop(item, ref, after)) return;
    railMarks();
    var wt = item.classList.contains("rwt"), attr = wt ? "data-g" : "data-ws";
    var body = { op: wt ? "wtmove" : "wsmove", path: item.getAttribute(attr) || "" };
    if (wt) body.workspace = item.closest(".rws").getAttribute("data-ws") || "";
    body[after ? "after" : "before"] = ref.getAttribute(attr) || "";
    layoutSave(body, function () {
      if (box.isConnected && item.isConnected) box.insertBefore(item, next && next.parentNode === box ? next : null);
      railMarks();
    });
  }
  if (railEl && WsRail) {
    function openWorktree(e) {
      if (!root.hasAttribute("data-sysopen") || e.defaultPrevented || rdragged || e.ctrlKey || e.metaKey || e.altKey || e.shiftKey) return;
      if (e.type === "keydown" && e.key !== "Enter") return;
      var hd = e.target.closest && e.target.closest(".wthd");
      if (!hd || e.target.closest("button, a") || (e.type === "keydown" && e.target !== hd)) return;
      var path = hd.closest(".rwt").getAttribute("data-g").replace(/\\/g, "/").replace(/^\//, "");
      go("/w/" + path.split("/").map(encodeURIComponent).join("/").replace(/^([A-Za-z])%3A/, "$1:"));
      e.preventDefault();
    }
    railEl.addEventListener("click", openWorktree);
    railEl.addEventListener("keydown", openWorktree);
    railEl.addEventListener("pointerdown", rdStart);
    doc.addEventListener("pointermove", rdMove);
    doc.addEventListener("pointerup", rdEnd);
    doc.addEventListener("pointercancel", rdEnd);
    doc.addEventListener("keydown", function (e) { if (e.key === "Escape") rdEnd(null); });
    // A press the window loses (another window took the focus) ends there,
    // so a release it never hears does not hold the rail's swaps. Focusing
    // a session iframe also blurs the parent window while the document
    // still has focus; that must not cancel a drag over the rail.
    window.addEventListener("blur", function () { if (!doc.hasFocus()) rdEnd(null); });
    railEl.addEventListener("click", function (e) { if (rdragged) { e.preventDefault(); e.stopPropagation(); } }, true);
    railEl.addEventListener("dragstart", function (e) { e.preventDefault(); });
    // A dragged touch is a drag, not a scroll or the long-press menu.
    railEl.addEventListener("touchmove", function (e) { if (rdrag && rdrag.on) e.preventDefault(); }, { passive: false });
    railEl.addEventListener("contextmenu", function (e) { if (rdrag && rdrag.touch) e.preventDefault(); });
  }
