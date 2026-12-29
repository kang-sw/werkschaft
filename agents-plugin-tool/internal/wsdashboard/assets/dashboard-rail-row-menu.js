  // --- rail row menu --------------------------------------------------------------
  // Every session row has a menu: a right click on the row, a long touch on
  // it (RM_HOLD; a touch on its grip drags at once instead), or Shift+F10
  // or the ContextMenu key on it (the rail's keydown) opens it. It renames
  // and copies the address as the row's own buttons do, promotes eligible
  // rows to Squad Leader, moves the row under
  // another session (the rows WsRail.underRows allows, a list that opens in
  // place; shown disabled, with the reason, when there is none), detaches a
  // child from its parent (where Alt+Left puts it), and revives an ended
  // row as its own button does; a hosted row adds the session menu of that
  // row's session (rpSessMake(true)), shown once its state says this viewer
  // holds the controls. It is a rail popover (kind "row", rp.ws the row's
  // reply-id) at the pointer, or under the row from the keyboard, kept on
  // the row across a rail swap; the arrows, Home, and End move among its
  // items, Right and Left open and close the list, and Escape closes the
  // list, then the menu, the focus back on the row's link. The items are
  // made at each open, from the row as it was then; each one acts on the
  // row as the rail shows it when picked.
  // Settings replace the quick menu in a sibling dialog. Keep the row's
  // anchor and generation so swaps, outside clicks and focus return still
  // belong to this same rail popover.
  var RM_HOLD = 500, rmHold = null, rmHeld = false;
  function rpRowMake() {
    var P = { gen: 0, rid: "", sess: null };
    var el = P.el = mk("div", "rpop rmenu lmenu-pop");
    el.hidden = true;
    var colAct = el.appendChild(mk("div", "lmenu-col-act"));
    var idBox = colAct.appendChild(mk("div", "lmenu-id"));
    var grp = colAct.appendChild(mk("div", "lmenu-act-group"));
    grp.appendChild(mk("div", "lmenu-sec-lbl", wsT("js.lmenu.actions")));
    var list = grp.appendChild(mk("div", "rmlist")), under = null, sub = null;
    list.setAttribute("role", "menu");
    var dialog = rpPop(wsT("js.controls.title"));
    dialog.classList.add("lmenu-solo");
    function openDialog(controls, label) {
      if (!P.sess || P.sess.life.hidden || P.el !== el) return;
      if (sub) subShow(false);
      el.hidden = true;
      P.el = dialog;
      dialog.replaceChildren();
      dialog.classList.toggle("lmenu-console", controls);
      dialog.setAttribute("aria-label", label);
      doc.body.appendChild(dialog);
      dialog.hidden = false;
      if (controls) P.sess.showControls(dialog);
      else P.sess.showSetup(dialog);
      railPopPlace();
      if (controls) dialog.querySelector(".d-sc-close")?.focus();
      else P.sess.focus();
    }
    // idDraw heads the menu with row as the rail shows it.
    function idDraw(id, row) {
      idBox.textContent = "";
      var top = idBox.appendChild(mk("div", "lmenu-id-top"));
      var hiw = row.querySelector(".hiw"), hb = row.querySelector(".hb"), label = hb ? hb.getAttribute("aria-label") || "" : "";
      var badgeSrc = hiw || hb;
      if (badgeSrc) {
        var b = top.appendChild(badgeSrc.cloneNode(true));
        b.removeAttribute("id");
        b.removeAttribute("title");
        b.removeAttribute("aria-description");
        if (b.querySelectorAll) {
          Array.prototype.forEach.call(b.querySelectorAll("[title], [aria-description]"), function (n) {
            n.removeAttribute("title");
            n.removeAttribute("aria-description");
          });
          Array.prototype.forEach.call(b.querySelectorAll(".remote-dot"), function (n) { n.remove(); });
          Array.prototype.forEach.call(b.querySelectorAll("[id]"), function (n) { n.removeAttribute("id"); });
        }
        b.setAttribute("aria-hidden", "true");
      }
      top.appendChild(mk("span", "lmenu-id-title", railName(row)));
      var meta = idBox.appendChild(mk("div", "lmenu-id-meta"));
      var cut = label.indexOf(" · "), status = cut >= 0 ? label.slice(cut + 3) : "";
      var ended = row.classList.contains("ended") || row.classList.contains("archived");
      if (status) meta.appendChild(mk("span", "lmenu-status" + (ended ? " is-ended" : row.querySelector(".hbr") ? "" : " is-idle"), status));
      if (WsRail.squadLeader(row)) {
        var pill = meta.appendChild(mk("span", "lmenu-leader-pill"));
        pill.appendChild(gIcon("squad-leader"));
        pill.appendChild(mk("span", "", wsT("js.rail.menu.squad_leader")));
      }
      meta.appendChild(mk("span", "lmenu-id-rid", id));
    }
    function reason(button, text) {
      if (!text) return;
      var note = button.appendChild(mk("span", "rm-reason", text));
      note.hidden = true;
      note.id = rpId();
      button.setAttribute("aria-describedby", note.id);
    }
    function rowNow() {
      var r = region("rail");
      return r ? WsRail.refind(r, { cls: "rs", attr: "data-rid", val: P.rid }) : null;
    }
    // item adds a menu item under box; a pick runs fn(row), or toasts why
    // a disabled item does nothing.
    function item(box, icon, text, fn) {
      var b = box.appendChild(rpBtn("rmi"));
      b.setAttribute("role", "menuitem");
      b.appendChild(icon ? gIcon(icon) : mk("span", "i"));
      b.appendChild(mk("span", "rmt", text));
      b.addEventListener("click", function () {
        if (b.getAttribute("aria-disabled") === "true") {
          var why = b.querySelector(".rm-reason, .d-hire-mi-why");
          if (why) toast(why.textContent);
          return;
        }
        var row = rowNow();
        if (row) fn(row);
        else railPopClose(false);
      });
      return b;
    }
    function items(box) {
      return Array.prototype.filter.call(box.children, function (b) { return (b.getAttribute("role") === "menuitem" || b.getAttribute("role") === "menuitemcheckbox") && !b.hidden; });
    }
    function subShow(on) {
      sub.hidden = !on;
      under.setAttribute("aria-expanded", String(on));
    }
    list.addEventListener("keydown", function (e) {
      var t = e.target, box = t.parentNode;
      if (e.altKey || e.ctrlKey || e.metaKey || e.isComposing || !box) return;
      var bs = items(box), i = bs.indexOf(t), n = -1;
      if (e.key === "ArrowDown") n = (i + 1) % bs.length;
      else if (e.key === "ArrowUp") n = i < 0 ? bs.length - 1 : (i + bs.length - 1) % bs.length;
      else if (e.key === "Home") n = 0;
      else if (e.key === "End") n = bs.length - 1;
      else if (e.key === "ArrowRight" && t === under && under.getAttribute("aria-disabled") !== "true") {
        e.preventDefault();
        if (sub.hidden) under.click();
        else if (items(sub)[0]) items(sub)[0].focus();
        return;
      } else if (e.key === "ArrowLeft" && sub && box === sub) {
        // Inside the list, ArrowLeft closes it alone (not a card's tip).
        e.preventDefault();
        subBack();
        return;
      } else return;
      e.preventDefault();
      if (bs[n]) bs[n].focus();
    });
    // moveUnder moves row under the row pid, as a drop on its middle would.
    function moveUnder(row, pid) {
      var r = region("rail"), p = r && WsRail.refind(r, { cls: "rs", attr: "data-rid", val: pid });
      var z = p ? WsRail.dropZone(WsRail.rowFacts(row), WsRail.rowFacts(p), 0.5) : { refusal: "unknown" };
      railPopClose(true);
      if (z && z.zone === "child") railMove(row, z);
      else toast(wsT(WsRail.layoutRefusal((z && z.refusal) || "invalid")));
    }
    P.open = function (id, row) {
      P.gen++;
      P.rid = id;
      list.textContent = "";
      under = sub = null;
      list.setAttribute("aria-label", railName(row));
      var d = WsRail.rowFacts(row), pen = row.querySelector(".drren"), cp = row.querySelector(".drcopy"), rev = row.querySelector(".rrev");
      if (pen) item(list, "pencil", pen.getAttribute("aria-label") || "", function (r) {
        railPopClose(false);
        railRename(r);
      });
      if (cp) item(list, "copy", cp.getAttribute("aria-label") || "", function (r) {
        var c = r.querySelector(".drcopy");
        railPopClose(true);
        if (c) copyText(c.getAttribute("data-copy") || "");
      });
      if (shell && !row.classList.contains("stopped") && !row.classList.contains("ended") && !row.classList.contains("archived")) {
        var remoteOn = remoteBindingByRid.get(id) === "remote_bound";
        var remoteToggle = item(list, "chat", wsT("js.remote.rail.toggle"), function (r) {
          railPopClose(true);
          rcToggleBinding(r);
        });
        remoteToggle.setAttribute("role", "menuitemcheckbox");
        remoteToggle.setAttribute("aria-checked", String(remoteOn));
        var pill = remoteToggle.appendChild(mk("span", "rc-rail-switch", remoteOn ? "ON" : "OFF"));
        pill.setAttribute("data-on", String(remoteOn));
      }
      if (WsRail.squadEligible(row) && !WsRail.squadLeader(row)) {
        var promote = item(list, "squad-leader", wsT("js.rail.menu.promote_squad_leader"), function (r) {
          var z = WsRail.promoteSquadLeader(r);
          railPopClose(true);
          if (z) railMove(r, z);
        });
        promote.classList.add("rmpromote");
      }
      if (window.WsRailVirtual && typeof window.WsRailVirtual.menuItems === "function") {
        var vItems = window.WsRailVirtual.menuItems(row);
        if (vItems.length) {
          var vHead = item(list, "repo", wsT("js.rail.virtual.group_menu"), function () {});
          vHead.setAttribute("aria-disabled", "true");
          vHead.hidden = true;
          var vSub = list.appendChild(mk("div", "rmsub"));
          vSub.setAttribute("role", "menu");
          vSub.setAttribute("aria-label", wsT("js.rail.virtual.group_menu"));
          vItems.forEach(function (entry) {
            var vb = item(vSub, entry.checked ? "check" : "", entry.label, function () { if (entry.run) entry.run(); railPopClose(true); });
            if (entry.checked) vb.setAttribute("aria-checked", "true");
            if (entry.disabled) {
              vb.setAttribute("aria-disabled", "true");
              reason(vb, entry.reason);
            }
          });
          var vToggle = item(list, "repo", wsT("js.rail.virtual.group_menu"), function () {
            vSub.hidden = !vSub.hidden;
            vToggle.setAttribute("aria-expanded", String(!vSub.hidden));
            railPopPlace();
            if (!vSub.hidden && items(vSub)[0]) items(vSub)[0].focus();
          });
          vToggle.setAttribute("aria-haspopup", "menu");
          vToggle.setAttribute("aria-expanded", "false");
          vSub.hidden = true;
          list.insertBefore(vSub, vToggle.nextSibling);
        }
      }
      if (d.live) {
        var u = WsRail.underRows(row), chev = gIcon("chev");
        under = item(list, "", wsT("js.rail.menu.under"), function () {
          subShow(sub.hidden);
          railPopPlace();
          var f = items(sub)[0];
          if (!sub.hidden && f) f.focus();
        });
        chev.setAttribute("class", "i rmgo");
        under.appendChild(chev);
        sub = list.appendChild(mk("div", "rmsub"));
        sub.id = rpId();
        sub.setAttribute("role", "menu");
        sub.setAttribute("aria-label", wsT("js.rail.menu.under"));
        under.setAttribute("aria-haspopup", "menu");
        under.setAttribute("aria-controls", sub.id);
        subShow(false);
        u.rows.forEach(function (k) {
          var pid = k.getAttribute("data-rid") || "";
          item(sub, "", railName(k), function (r) { moveUnder(r, pid); }).setAttribute("aria-label", railName(k) + " · " + pid);
        });
        if (!u.rows.length) {
          under.setAttribute("aria-disabled", "true");
          reason(under, wsT(u.refusal ? WsRail.layoutRefusal(u.refusal) : "js.rail.menu.nounder"));
        }
      }
      if (d.live && d.parent) item(list, "back", wsT("js.rail.menu.detach"), function (r) {
        var z = WsRail.keyMove(r, "out");
        railPopClose(true);
        if (z && z.refusal) toast(wsT(WsRail.layoutRefusal(z.refusal)));
        else if (z) railMove(r, z);
      });
      // Move/Clone to another workspace or worktree: a hosted lead the drag
      // could take there too (WsRailMigrate.eligible); the dialog picks it.
      var mig = window.WsRailMigrate, dm = WsRail.rowMeta(row);
      if (mig && dm && mig.eligible({ rid: dm.rid, local: root.hasAttribute("data-sysopen"), hosted: dm.hosted, child: dm.child, retired: dm.retired, section: dm.section, ws: dm.ws, wt: dm.wt })) {
        [["move", "js.rail.mig.menu.move"], ["clone", "js.rail.mig.menu.clone"]].forEach(function (m) {
          item(list, "", wsT(m[1]), function (r) {
            railPopClose(true);
            mig.open({ rid: r.getAttribute("data-rid") || id, label: railName(r), mode: m[0], onOpenSession: function (u) { go(u); }, toast: toast });
          }).classList.add("rmmig");
        });
      }
      if (rev) {
        var rb = item(list, "", rev.textContent, function (r) {
          var b = r.querySelector(".rrev");
          railPopClose(true);
          if (b) railRevive(b);
        });
        if (rev.title) reason(rb, rev.title);
        if (rev.getAttribute("aria-disabled") === "true") rb.setAttribute("aria-disabled", "true");
      }
      if (row.classList.contains("hosted-row") || !!row.querySelector('.drgrip[data-host="1"]')) {
        if (!P.sess) {
          P.sess = rpSessMake(true);
          colAct.appendChild(P.sess.life);
        }
        var title = wsT("js.controls.title"), model = wsT("js.lmenu.hero.model") + " · " + wsT("js.lmenu.perm");
        var controlItem = item(list, "gear", title, function () { openDialog(true, title); });
        var modelItem = item(list, "lock", model, function () { openDialog(false, model); });
        controlItem.classList.add("lmenu-open-console");
        modelItem.classList.add("lmenu-open-model");
        controlItem.setAttribute("aria-haspopup", "dialog");
        modelItem.setAttribute("aria-haspopup", "dialog");
        P.sess.shown = function (can, lead) {
          modelItem.hidden = !can;
          controlItem.hidden = !lead;
          if (P.el === dialog && (!can || (!lead && dialog.classList.contains("lmenu-console")))) railPopClose(true);
        };
        P.sess.open(id, true);
      } else {
        if (P.sess) P.sess.close();
        // A CLI lead's "can request sessions" switch (dashboard-session-hire.js).
        var gen = P.gen;
        if (typeof hireMenuItem === "function") hireMenuItem(function (icon, text, fn) { return item(list, icon, text, fn); }, id, function () { return P.gen === gen && P.rid === id; });
      }
      idDraw(id, row);
    };
    P.remoteSync = function () {
      var toggle = list.querySelector('[role="menuitemcheckbox"]');
      if (!toggle) return;
      var on = remoteBindingByRid.get(P.rid) === "remote_bound";
      toggle.setAttribute("aria-checked", String(on));
      var pill = toggle.querySelector(".rc-rail-switch");
      pill.textContent = on ? "ON" : "OFF";
      pill.setAttribute("data-on", String(on));
    };
    // back closes a layer the session's cards have open (a list, a tip),
    // else the open "move under" list, the focus back on its item; false
    // when none is open.
    P.back = function () {
      if (P.sess && P.sess.back && P.sess.back()) return true;
      return subBack();
    };
    function subBack() {
      if (!sub || sub.hidden) return false;
      subShow(false);
      railPopPlace();
      under.focus();
      return true;
    }
    P.focus = function () {
      var f = items(list)[0];
      if (f) f.focus();
    };
    P.close = function () {
      P.gen++;
      if (sub) subShow(false);
      if (P.sess) P.sess.close();
      dialog.hidden = true;
      dialog.remove();
      P.el = el;
    };
    return P;
  }
  function railVirtualRow(row) {
    return !!(row && row.classList && row.classList.contains("vrow") && row.hasAttribute("data-vrid"));
  }
  function railPhysicalFor(row) {
    if (!railVirtualRow(row)) return row;
    var id = row.getAttribute("data-vrid") || "", r = region("rail");
    if (!r || !id) return null;
    var rows = q(".rs[data-rid]", r);
    for (var i = 0; i < rows.length; i++) if (rows[i].getAttribute("data-rid") === id) return rows[i];
    return null;
  }
  function railRowById(id, virtual) {
    var r = region("rail");
    if (!r || !id) return null;
    if (!virtual) return WsRail.refind(r, { cls: "rs", attr: "data-rid", val: id });
    var rows = q(".vrow[data-vrid]", r);
    for (var i = 0; i < rows.length; i++) if (rows[i].getAttribute("data-vrid") === id) return rows[i];
    return null;
  }
  // railRowMenu opens row's menu at pt (the pointer, {x, y}) or, with
  // none, under the row. On the row whose menu is open it only moves it to
  // pt: a long touch and the contextmenu event a browser sends for it, or
  // Shift+F10 and the one some browsers send after it, open it once.
  // A virtual row anchors the menu on its visible line while shared
  // actions resolve its canonical physical row.
  function railRowMenu(row, pt, anchor) {
    var virtual = railVirtualRow(row);
    var id = row.getAttribute(virtual ? "data-vrid" : "data-rid") || "";
    var phys = virtual ? railPhysicalFor(row) : row;
    var link = (virtual ? row.querySelector(".vrow-label") : null) || (phys && phys.querySelector(".rl")) || row.querySelector(".rl");
    if (!id || !link) return;
    var rr = row.getBoundingClientRect(), at = pt ? { dx: pt.x - rr.left, dy: pt.y - rr.top } : null;
    if (rp.P && rp.kind === "row" && rp.ws === id) {
      if (at) { rp.at = at; railPopPlace(); }
      return;
    }
    railPopClose(false);
    var P = rpRow || (rpRow = rpRowMake());
    if (!P.el.parentNode) doc.body.appendChild(P.el);
    rp = { P: P, kind: "row", ws: id, btn: anchor || link, more: !!anchor, at: at, placeClean: false };
    if (anchor) anchor.setAttribute("aria-expanded", "true");
    railPopRootState(true);
    P.open(id, phys || row);
    P.el.hidden = false;
    railPopPlace();
    rp.placeClean = true;
    P.focus();
  }
  // Native paths stay opaque: fs/act and the clipboard need the original
  // separators, including Windows drive and UNC paths.
  function railHeaderInfo(t) {
    if (!t || !t.closest || t.closest("input, textarea, .rfpop")) return null;
    var h = t.closest(".wsbar, .wthd");
    if (!h || h.closest(".rws-unreg")) return null;
    var wt = h.classList.contains("wthd"), group = h.closest(wt ? ".rwt[data-g]" : ".rws[data-ws]");
    var path = group && group.getAttribute(wt ? "data-g" : "data-ws");
    return path && path.trim() ? { el: h, kind: wt ? "wtHeader" : "repoHeader", path: path } : null;
  }
  function railHeaderMenu(info, pt, toggle) {
    var h = info.el, rr = h.getBoundingClientRect();
    var at = pt ? { dx: pt.x - rr.left, dy: pt.y - rr.top } : null;
    if (rp.P && rp.kind === info.kind && rp.ws === info.path) {
      if (toggle) { railPopClose(true); return; }
      if (at) { rp.at = at; railPopPlace(); }
      return;
    }
    railPopClose(false);
    var el = mk("div", "rpop rmenu lmenu-pop");
    var col = el.appendChild(mk("div", "lmenu-col-act"));
    var identity = col.appendChild(mk("div", "lmenu-id"));
    var more = info.kind === "repoHeader" && h.querySelector(".rmore");
    if (more) {
      el.classList.add("ws-menu");
      var top = identity.appendChild(mk("div", "lmenu-id-top"));
      top.appendChild(gIcon(more.hasAttribute("data-plain-folder") ? "wsfolder" : "repo"));
      top.appendChild(mk("div", "lmenu-id-title", h.querySelector(".nm").textContent));
      identity.appendChild(mk("div", "ws-menu-path", info.path)).title = info.path;
    } else {
      identity.appendChild(mk("div", "lmenu-id-title", info.path));
    }
    var list = col.appendChild(mk("div", "rmlist"));
    list.setAttribute("role", "menu");
    list.setAttribute("aria-label", info.path);
    var buttons = [];
    function item(icon, label, fn, follow) {
      var b = list.appendChild(rpBtn("rmi"));
      buttons.push(b);
      b.setAttribute("role", "menuitem");
      b.appendChild(gIcon(icon));
      b.appendChild(mk("span", "rmt", label));
      b.addEventListener("click", function () {
        var opener = railPopBtn();
        railPopClose(!follow);
        if (opener) fn(opener);
      });
      return b;
    }
    var local = root.hasAttribute("data-sysopen");
    if (more) {
      if (more.hasAttribute("data-plain-folder")) {
        ["arch", "del"].forEach(function (k) {
          var source = h.querySelector('.ws-drops .rfh[data-k="' + k + '"]');
          var count = source.getAttribute("data-count");
          var b = item(k === "arch" ? "archive" : "trash", source.getAttribute("data-label"),
            function (opener) { railPopOpen("fold", opener, k); }, true);
          b.setAttribute("data-k", k);
          b.setAttribute("data-count", count);
          b.setAttribute("data-empty", source.getAttribute("data-empty"));
          b.appendChild(mk("span", "ws-count", count));
        });
      }
      if (more.hasAttribute("data-wt-add")) {
        var add = item("plus", wsT("js.rail.wt.title"), function (opener) {
          railPopOpen("wt", opener);
        }, true);
        add.title = more.getAttribute("data-wt-add");
        add.setAttribute("data-add", "wt");
      } else if (local && more.hasAttribute("data-git-init")) {
        item("gitinit", more.getAttribute("data-git-init"), railGitInit, true).setAttribute("data-git-init", "");
      }
      if (root.hasAttribute("data-can-control")) {
        var settings = item("gear", more.getAttribute("data-settings-label"), railGearOpen, true);
        ["data-scope-entry", "data-settings-target", "data-settings-worktree", "aria-current"].forEach(function (name) {
          if (more.hasAttribute(name)) settings.setAttribute(name, more.getAttribute(name));
        });
        if (settings.getAttribute("aria-current") === "page") settings.appendChild(gIcon("check"));
      }
      if (buttons.length) list.appendChild(mk("div", "ws-sep")).setAttribute("role", "separator");
    }
    if (local) item("folder", wsT("js.rail.menu.openfolder"), function () {
      browsePost("fs/act", { path: "", action: "open", root: info.path }, function (ok, v) {
        toast(ok ? wsT("js.toast.openednative") : wsT("js.toast.openfail", v));
      });
    });
    item("copy", wsT("js.menu.copyabs"), function () { copyText(info.path); });
    list.addEventListener("keydown", function (e) {
      if (e.altKey || e.ctrlKey || e.metaKey || e.isComposing) return;
      var bs = buttons, i = bs.indexOf(e.target), n;
      if (e.key === "ArrowDown") n = (i + 1) % bs.length;
      else if (e.key === "ArrowUp") n = (i + bs.length - 1) % bs.length;
      else if (e.key === "Home") n = 0;
      else if (e.key === "End") n = bs.length - 1;
      else return;
      e.preventDefault(); bs[n].focus();
    });
    var P = { el: el, close: function () { el.remove(); } };
    doc.body.appendChild(el);
    if (more) {
      h.setAttribute("data-menu-open", "1");
      more.setAttribute("aria-expanded", "true");
      // Keep the menu and keyboard position across unrelated rail swaps.
      // Dismiss if the available actions or their target have changed.
      P.sync = function (b) {
        if (local !== root.hasAttribute("data-sysopen") || !!settings !== root.hasAttribute("data-can-control") ||
            ["data-plain-folder", "data-wt-add", "data-git-init", "data-settings-target", "aria-current"].some(function (key) {
              return b.getAttribute(key) !== more.getAttribute(key);
            })) return null;
        if (b !== more) {
          more = b;
          h = b.closest(".wsbar");
          h.setAttribute("data-menu-open", "1");
          q(".ws-drops .rfh", h).forEach(function (source) {
            var entry = list.querySelector('[data-k="' + source.dataset.k + '"]');
            entry.dataset.count = entry.querySelector(".ws-count").textContent = source.dataset.count;
            entry.dataset.empty = source.dataset.empty;
          });
        }
        return b;
      };
    }
    rp = { P: P, kind: info.kind, ws: info.path, btn: more || h, more: !!more, at: at, placeClean: false };
    railPopRootState(true);
    railPopPlace();
    rp.placeClean = true;
    list.firstChild.focus();
  }
  function rmCancel(e) {
    if (!rmHold || (e && e.pointerId !== rmHold.id)) return;
    clearTimeout(rmHold.timer);
    rmHold = null;
  }
  if (railEl && WsRail) {
    railEl.addEventListener("click", function (e) {
      var button = e.target.closest && e.target.closest(".rc-rail-more");
      if (!button) return;
      e.preventDefault(); e.stopPropagation();
      railRowMenu(button.closest(".rs"), null, button);
    });
    railEl.addEventListener("keydown", function (e) {
      if (e.altKey || e.ctrlKey || e.metaKey || e.isComposing || !((e.key === "F10" && e.shiftKey) || e.key === "ContextMenu")) return;
      var info = railHeaderInfo(e.target);
      if (!info || rdrag) return;
      e.preventDefault(); e.stopPropagation();
      railHeaderMenu(info, null);
    });
    // A right click on a row opens its menu at the pointer (one the
    // keyboard sends, with no point in the row, under the row). A press on
    // a grip is the drag's (its long touch opens nothing).
    railEl.addEventListener("contextmenu", function (e) {
      var t = e.target, row = t.closest && !t.closest("input, textarea, .rfpop") ? t.closest(".rs[data-rid], .vrow[data-vrid]") : null;
      var info = !row && railHeaderInfo(t);
      if ((!row && !info) || rdrag) return;
      e.preventDefault();
      var rr = (row || info.el).getBoundingClientRect(), x = e.clientX, y = e.clientY;
      if (info) {
        railHeaderMenu(info, x >= rr.left && x <= rr.right && y >= rr.top && y <= rr.bottom ? { x: x, y: y } : null);
        return;
      }
      railRowMenu(row, x >= rr.left && x <= rr.right && y >= rr.top && y <= rr.bottom ? { x: x, y: y } : null);
    });
    // A right click anywhere else closes a row menu (inside it, it opens
    // no browser menu over it).
    doc.addEventListener("contextmenu", function (e) {
      var t = e.target;
      if (!rp.P || (rp.kind !== "row" && rp.kind !== "repoHeader" && rp.kind !== "wtHeader") || !t || !t.closest) return;
      if (rp.P.el.contains(t) || window.WsModelPicker?.owns(rp.P.el, t)) { e.preventDefault(); return; }
      if (rp.kind !== "row") {
        var info = railHeaderInfo(t);
        if (!info || !railEl.contains(info.el) || info.kind !== rp.kind || info.path !== rp.ws) railPopClose(false);
        return;
      }
      var row = t.closest(".rs[data-rid], .vrow[data-vrid]");
      var rid = row ? row.getAttribute(railVirtualRow(row) ? "data-vrid" : "data-rid") || "" : "";
      if (!row || !railEl.contains(row) || rid !== rp.ws) railPopClose(false);
    }, true);
    // A touch held still on a row for RM_HOLD opens its menu there; one
    // that moves past RD_SLOP (a scroll) or lifts first does not. The
    // click the held touch may end with is the menu's, not the link's (a
    // keyboard's click, detail 0, never is).
    railEl.addEventListener("pointerdown", function (e) {
      rmHeld = false;
      rmCancel(null);
      if (e.pointerType !== "touch" || !e.isPrimary) return;
      var t = e.target, row = t.closest && !t.closest(".drgrip, button, input, textarea, .rfpop") ? t.closest(".rs[data-rid], .vrow[data-vrid]") : null;
      var button = t.closest && t.closest("button");
      var info = !row && (!button || button.classList.contains("wstog")) && railHeaderInfo(t);
      if (!row && !info) return;
      var virtual = row ? railVirtualRow(row) : false;
      var id = row ? row.getAttribute(virtual ? "data-vrid" : "data-rid") || "" : info.path, h = { id: e.pointerId, x: e.clientX, y: e.clientY, timer: 0 };
      h.timer = setTimeout(function () {
        var now = info ? (info.el.isConnected && info.el) : railRowById(id, virtual);
        rmHold = null;
        if (!now || rdrag || railEditing()) return;
        rmHeld = true;
        if (info) railHeaderMenu(info, { x: h.x, y: h.y });
        else railRowMenu(now, { x: h.x, y: h.y });
      }, RM_HOLD);
      rmHold = h;
    });
    doc.addEventListener("pointermove", function (e) {
      if (rmHold && e.pointerId === rmHold.id && (Math.abs(e.clientX - rmHold.x) > RD_SLOP || Math.abs(e.clientY - rmHold.y) > RD_SLOP)) rmCancel(e);
    });
    doc.addEventListener("pointerup", rmCancel);
    doc.addEventListener("pointercancel", rmCancel);
    window.addEventListener("click", function (e) {
      if (!rmHeld || !e.detail || !railEl.contains(e.target)) return;
      rmHeld = false;
      e.preventDefault();
      e.stopPropagation();
    }, true);
  }
