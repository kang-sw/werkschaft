  function railMove(row, z) {
    var reason = railSaving ? wsT("js.rail.drag.pending", railName(row)) :
      railEditing() ? wsT("js.rail.drag.editing") :
      z.refusal ? wsT(WsRail.layoutRefusal(z.refusal)) :
      z.noop ? wsT("js.rail.drag.unchanged", railName(row)) : "";
    if (reason) { toast(reason); railSay(reason); return; }
    var o = z.op, name = railName(row), undo = null, link = row.querySelector(".rl");
    var ref = z.ref ? WsRail.refind(railEl, { cls: "rs", attr: "data-rid", val: z.ref }) : null;
    var parent = o.parent && WsRail.refind(railEl, { cls: "rs", attr: "data-rid", val: o.parent });
    if (!row.isConnected || (z.ref && !ref) || (o.parent && !parent)) {
      reason = wsT(WsRail.layoutRefusal(row.isConnected ? "missing-reference" : "missing-source"));
      toast(reason); railSay(reason); return;
    }
    var text = o.op === "attach" ? wsT("js.rail.moved.under", name, railName(parent))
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
      var more = t.closest && t.closest(".rmore");
      if (more) {
        e.preventDefault();
        e.stopPropagation();
        var info = railHeaderInfo(more);
        if (info) railHeaderMenu(info, null, true);
        return;
      }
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
      var fold = t.closest && t.closest("button.rfh");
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
    // Left out of its parent. Alt+Home previews extraction at the root.
    // One move posts at a time. Refusals are announced. Alt+Left and
    // Alt+Right are also the browser's Back and Forward (Windows, Linux;
    // under the iframe shell a Back would pop the shell's history), so the
    // row takes them even when they move nothing. Shift+F10 and the
    // ContextMenu key open the row's menu (railRowMenu).
    var RAIL_KEYS = { ArrowUp: "up", ArrowDown: "down", ArrowRight: "in", ArrowLeft: "out" };
    railEl.addEventListener("keydown", function (e) {
      var t = e.target;
      var row = t.closest && !t.closest("input, textarea, .rfpop") ? t.closest(".rs[data-rid]") : null;
      var vrow = !row && t.closest && !t.closest("input, textarea, .rfpop") ? t.closest(".vrow[data-vrid]") : null;
      if (!row && !vrow) return;
      if (e.ctrlKey || e.metaKey || e.isComposing) return;
      if (!e.altKey && ((e.key === "F10" && e.shiftKey) || e.key === "ContextMenu")) {
        e.preventDefault();
        railRowMenu(row || vrow, null);
        return;
      }
      if (!row) return;
      var dir = RAIL_KEYS[e.key], home = e.key === "Home";
      if ((!dir && !home) || !e.altKey || e.shiftKey) return;
      e.preventDefault();
      var busy = rdBusy(row) || (rdrag && wsT("js.rail.drag.pending", railName(row)));
      if (busy) { toast(busy); railSay(busy); return; }
      if (home) { rdRootKey(row, t); return; }
      railMove(row, WsRail.keyMove(row, dir) || { refusal: "edge" });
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
  // group a folder or section target chooses the destination label.
  // A line shows an actual insertion boundary, clamped to the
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
  var rdLineTarget = null;
  function rdLine(box, target) {
    rdLineTarget = target || null;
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
  function rdHintShow(text, mig, x, y, life, placement) {
    var drno = !mig && !life && !placement;
    if (rdHintDrno !== drno) { rdHintDrno = drno; root.classList.toggle("drno", drno); }
    if (!rdHintEl) {
      rdHintEl = doc.body.appendChild(doc.createElement("div"));
      rdHintEl.className = "drhint";
      rdHintEl.setAttribute("role", "status");
    }
    rdHintEl.classList.toggle("rplacement", !!placement);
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
  function rdBusy(item) {
    return railSaving ? wsT("js.rail.drag.pending", railName(item)) : railEditing() ? wsT("js.rail.drag.editing") : "";
  }
  function rdFeedback(item, z) {
    var preview = z.preview ? z.preview(wsT) : "";
    var reason = z.refusal ? wsT(WsRail.layoutRefusal(z.refusal)) :
      z.noop ? wsT("js.rail.drag.unchanged", railName(item)) : "";
    return preview && reason ? preview + "\n" + reason : preview || reason;
  }
  // Focus a real button so Enter, Space and assistive technology all use
  // the same click. Hold swaps until the preview is cancelled or committed.
  function rdRootKey(item, origin) {
    var active = WsRail.rowSection(item) === "active";
    var labels = active && window.WsLabelFolders?.drag(item, WsRail.homeRows(item));
    if (!labels) {
      var reason = wsT(WsRail.layoutRefusal(active ? "hidden-target" : "ended"));
      toast(reason); railSay(reason); return;
    }
    railRootKey = labels;
    var focus = labels.focusRoot(wsT("js.rail.drag.root_action"), origin, function (drop, reason) {
      railRootKey = null;
      rdLine(null); rdHint("");
      if (reason) { var msg = wsT(WsRail.layoutRefusal(reason)); toast(msg); railSay(msg); }
      else if (drop) rdDrop(item, drop);
      railRelease();
    });
    if (!focus) return;
    var z = focus.z, text = rdFeedback(item, z);
    railSay(text);
    labels.draw({ line: z.line, list: $("rlist"), button: focus.root }, function (p) {
      if (railRootKey !== labels) return;
      rdHintShow(text, false, p.button.right, p.button.top, "", !!z.transfer);
      rdLine(p.line);
    });
  }
  // rdRow places a session row's drop (rdOver): d.z the zone and op, or
  // none with no line (no drop there, or one that changes nothing) or the
  // hint (refused).
  function rdRow(d, over, x, y, lr) {
    var row = over && over.closest ? over.closest(".rs") : null, z = null, ref = null;
    if (row && (!railEl.contains(row) || WsRail.rowSection(row) !== "active")) row = null;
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
      } else {
        // A direct top-level hit retains that row's path, even above a
        // visible children box. Actual child hits keep the ownership rules.
        if (!tf0.parent) tf0.first = "";
        z = WsRail.dropZone(df, tf0, frac, true);
      }
      ref = row;
      if (z && z.ref !== row.getAttribute("data-rid")) ref = row.nextElementSibling && row.nextElementSibling.firstElementChild;
      // A nested child can have no home list. Only top-level placement
      // needs a label plan, so sibling moves and attaches still work.
      if (z?.op && z.zone !== "child" && (z.op.op === "detach" || (!df.parent && z.op.op === "move"))) {
        z = d.labels ? d.labels.place(z.ref, z.zone === "after") : { refusal: "hidden-target" };
      }
    } else {
      rdDwell(d, "");
      z = d.labels ? d.labels.place(over) : { refusal: WsRail.dropRefusal(d.item, over) || "hidden-target" };
    }
    if (!z) z = { noop: true };
    if (z.op && !z.transfer && !z.refusal && !z.noop) {
      if (!ref) z = { refusal: "missing-reference" };
      else {
        z.anchor = ref;
        if (WsRail.dropNoop(d.item, z)) z = { noop: true };
      }
    }
    d.z = z;
    d.noop = !!(z.refusal || z.noop);
    var text = rdFeedback(d.item, z);
    if (text) rdHintShow(text, false, x, y, "", !!z.transfer);
    else rdHint("");
    if (d.noop) { rdLine(null); return; }
    if (z.transfer) {
      rdKid(z.mark);
      if (!z.line) { rdLine(null); return; }
      // Keep the painted line only while the same cached boundary is pending.
      if (rdLineTarget !== z.line) rdLine(null);
      d.labels.draw({ line: z.line, list: $("rlist") }, function (p) {
        if (rdrag === d && d.z === z) rdLine(p.line, z.line);
      });
      return;
    }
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
    d.labels?.dispose();
    d.labels = undefined;
    d.meta = null;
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
    var fold = over.closest(".rfh");
    if (fold) {
      return { section: fold.getAttribute("data-k") === "del" ? "del" : "arch",
        groupKey: WsRail.groupKey(fold), targetEl: fold, kind: "rfh" };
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
