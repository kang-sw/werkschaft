  function rdLineBox(rp, box, lr) {
    if (!rp || (!rp.ref && !rp.boxTop)) return null;
    var left, width, top;
    if (rp.ref) {
      var rr = rp.ref.getBoundingClientRect();
      left = rr.left; width = rr.width;
      top = Math.round((rp.after ? rdBottom(rp.ref) : rr.top) - 1);
    } else if (box) {
      var br = box.getBoundingClientRect();
      left = br.left; width = br.width;
      top = Math.round(br.top - 1);
    } else return null;
    if (lr) top = Math.max(Math.round(lr.top), Math.min(Math.round(lr.bottom) - 2, top));
    return { left: left, width: width, top: top };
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
  // Classic physical-row drags over a virtual group coalesce their target
  // through the document scheduler: pointer moves record the candidate group,
  // the read phase hit-tests/measures the row ref, and the write phase applies
  // marker classes only when the compared target actually changes.
  var rdVGEl = null, rdVGRowEl = null, rdVGRowCls = "";
  var rdVGNextEl = null, rdVGNextRow = null, rdVGNextCls = "";
  var rdVGReadJob = null, rdVGWriteJob = null;
  var RDVG_OWNER = "rail-vgroup";
  function rdVGCancelRead() {
    if (rdVGReadJob && typeof rdVGReadJob.cancel === "function") rdVGReadJob.cancel();
    rdVGReadJob = null;
  }
  function rdVGApply() {
    if (rdVGEl !== rdVGNextEl) {
      if (rdVGEl) rdVGEl.classList.remove("drop-target");
      rdVGEl = rdVGNextEl || null;
      if (rdVGEl) rdVGEl.classList.add("drop-target");
    }
    if (rdVGRowEl !== rdVGNextRow || rdVGRowCls !== rdVGNextCls) {
      if (rdVGRowEl) rdVGRowEl.classList.remove("drop-before", "drop-after");
      rdVGRowEl = rdVGNextRow || null;
      rdVGRowCls = rdVGNextCls;
      if (rdVGRowEl && rdVGRowCls) rdVGRowEl.classList.add(rdVGRowCls);
    }
  }
  function rdVGScheduleWrite() {
    if (typeof window.wsWritePhase === "function") {
      if (rdVGWriteJob) return;
      rdVGWriteJob = window.wsWritePhase(function () { rdVGWriteJob = null; rdVGApply(); }, { owner: RDVG_OWNER, key: "mark" });
      return;
    }
    rdVGApply();
  }
  function rdVGMeasure(group, rid, x, y) {
    var under = doc.elementFromPoint(x, y);
    var row = under && under.closest ? under.closest(".vrow[data-vrid]") : null;
    var ref = "", after = false;
    if (row && group.contains(row)) {
      var rrid = row.getAttribute("data-vrid") || "";
      if (rrid && rrid !== rid) {
        ref = rrid;
        var rect = row.getBoundingClientRect();
        after = y > rect.top + rect.height / 2;
      } else {
        row = null;
      }
    } else {
      row = null;
    }
    return { ref: ref, after: after, row: row };
  }
  // rdVGResolveDrop finalizes the queued target read synchronously at a
  // successful drop, so a release before the scheduled read still keeps the
  // hovered insertion position instead of defaulting to an append.
  function rdVGResolveDrop(d) {
    var vg = d && d.vgroup;
    if (!vg || !vg.gid || !vg.rid || !vg.el || !vg.el.isConnected || !railEl.contains(vg.el)) return;
    var hit = rdVGMeasure(vg.el, vg.rid, d.x, d.y);
    vg.ref = hit.ref;
    vg.after = hit.after;
  }
  function rdVGReadTarget(d, group, gid, rid, x, y) {
    if (rdrag !== d || !d.on || !d.vgroup || d.vgroup.gid !== gid || d.vgroup.rid !== rid) return false;
    if (!group.isConnected || !railEl.contains(group)) return false;
    var hit = rdVGMeasure(group, rid, x, y);
    if (rdrag !== d || !d.on || !d.vgroup || d.vgroup.gid !== gid || d.vgroup.rid !== rid) return false;
    d.vgroup = { rid: rid, gid: gid, ref: hit.ref, after: hit.after, el: group };
    rdVGNextEl = group;
    rdVGNextRow = hit.row;
    rdVGNextCls = hit.row ? (hit.after ? "drop-after" : "drop-before") : "";
    return true;
  }
  function rdVGScheduleRead(d, group, gid, rid, x, y) {
    rdVGCancelRead();
    if (typeof window.wsReadPhase === "function" && typeof window.wsWritePhase === "function") {
      rdVGReadJob = window.wsReadPhase(function () {
        rdVGReadJob = null;
        if (rdVGReadTarget(d, group, gid, rid, x, y) && typeof window.wsWritePhase === "function") {
          if (!rdVGWriteJob) rdVGWriteJob = window.wsWritePhase(function () { rdVGWriteJob = null; rdVGApply(); }, { owner: RDVG_OWNER, key: "mark" });
        }
      }, { owner: RDVG_OWNER, key: "target" });
      return;
    }
    if (rdVGReadTarget(d, group, gid, rid, x, y)) rdVGScheduleWrite();
  }
  function rdVGroupClear() {
    rdVGCancelRead();
    rdVGNextEl = null;
    rdVGNextRow = null;
    rdVGNextCls = "";
    if (rdVGEl || rdVGRowEl || rdVGWriteJob) rdVGScheduleWrite();
  }
  function rdVGroupTarget(d, over, x, y) {
    var V = window.WsRailVirtual;
    if (!d || !V || typeof V.viewOn !== "function" || !V.viewOn()) return false;
    var group = over && over.closest ? over.closest(".vgroup[data-vgroup]") : null;
    if (!group || !railEl.contains(group)) return false;
    var item = d.item;
    if (!item || !item.classList.contains("rs")) return false;
    var rid = item.getAttribute("data-rid") || "";
    var gid = group.getAttribute("data-vgroup") || "";
    if (!rid || !gid) return false;
    var section = WsRail.rowSection(item);
    var child = !!item.closest(".rkids");
    if (!item.hasAttribute("data-veligible") || child || item.classList.contains("ended") || item.classList.contains("archived") || section !== "active") {
      d.vgroup = null;
      d.z = null;
      d.noop = true;
      rdLine(null);
      rdVGroupClear();
      var key = child ? "js.rail.virtual.child" : item.classList.contains("ended") || item.classList.contains("archived") ? "js.rail.virtual.ended" : "js.rail.virtual.unadmitted";
      rdHintShow(wsT(key), false, x, y);
      return true;
    }
    d.vgroup = { rid: rid, gid: gid, ref: "", after: false, el: group };
    d.z = null;
    d.noop = false;
    rdLine(null);
    rdHint("");
    rdKid(null);
    rdVGScheduleRead(d, group, gid, rid, x, y);
    return true;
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
    var dm = d.meta || (d.meta = WsRail.rowMeta(d.item)), canCtrl = root.hasAttribute("data-can-control");
    if (dm && d.labels === undefined) {
      var home = dm.section === "active" ? WsRail.homeRows(d.item) : dm.box;
      d.labels = window.WsLabelFolders?.drag(d.item, home) || null;
      if (d.labels && dm.section === "active") {
        d.labels.mountRoot(wsT("js.rail.drag.root_action"), function () {
          return d.z?.transfer ? d.z : undefined;
        }, function (reason) {
          if (rdrag !== d) return;
          if (reason) toast(wsT(WsRail.layoutRefusal(reason)));
          rdEnd(null);
        });
      }
    }
    var hit = dm ? rdLifeHit(x, y, over, dm, d.labels) : null;
    if (dm && dm.section === "active" && (!hit || hit.section === "active")) {
      rdLifeMark(null);
      d.life = null;
      if (rdMig(d, over, x, y, dm)) { rdDwell(d, ""); return; }
      if (rdVGroupTarget(d, over, x, y)) { rdDwell(d, ""); return; }
      if (over.closest(".rended, .ended, .archived, .rfpop, .rpend, .rrej, .d-pend")) {
        rdDwell(d, ""); rdLine(null);
        rdHint(over.closest(".rpend, .rrej, .d-pend") ? "group" : "ended", x, y);
        return;
      }
      rdRow(d, over, x, y, lr);
      return;
    }
    rdDwell(d, "");
    var activeRows = hit?.section === "active" && !d.labels ? WsRail.activeTopRows(hit.box || dm?.box) : [];
    var res = WsRail.lifecycleDrop(dm, hit, { canControl: canCtrl, activeRows: activeRows });
    if (!res) {
      rdLifeMark(null); rdLine(null); rdHint("hidden-target", x, y); d.life = null; d.noop = true;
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
        if (!plan.op) {
          d.noop = true; d.life = null;
          rdHintShow(rdFeedback(d.item, plan), false, x, y); rdLine(null); return;
        }
        d.restore = plan;
        rdKid(plan.mark);
        res.restore = Object.assign({ op: plan.op }, plan.line);
      }
      rdLine(rdLineBox(res.restore, hit && hit.box ? hit.box : (dm ? dm.box : null), lr));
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
    if (!d || !d.on || !d.vgroup) rdVGroupClear();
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
    d.restore = null;
    d.life = null;
    d.mig = null;
    d.vgroup = null;
    rdKid(null);
    if (remoteOver || !railEl.contains(doc.elementFromPoint(x, y))) {
      d.edge = 0; rdLifeMark(null); rdLine(null); rdHint(""); return;
    }
    if (!rdItem(d)) { rdHint("missing-source", x, y); rdLine(null); rdLifeMark(null); return; }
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
    rdrag = { item: item, key: WsRail.itemKey(item), id: e.pointerId, x0: e.clientX, y0: e.clientY, x: e.clientX, y: e.clientY, on: false, remote: shell && rcRailPayload(grip ? item : t), touch: touch, hold: touch && !grip, timer: 0, ref: null, after: false, z: null, life: null, lifeEligible: false, mig: null, migEl: null, migSrc: undefined, vgroup: null, noop: true, edge: 0, dwell: "", dwellTimer: 0, nest: "" };
    // Pointerdown can blur (and close) a rename before the drag threshold.
    rdrag.editing = railEditing();
    if (rdrag.hold) rdrag.timer = setTimeout(function () { if (rdrag && !rdrag.on) rdBegin(); }, RD_HOLD);
  }
  function rdBegin() {
    var d = rdrag, busy = d.editing ? wsT("js.rail.drag.editing") : rdBusy(d.item);
    if (busy) { toast(busy); rdEnd(null); return; }
    if (!rdItem(d)) { toast(wsT(WsRail.layoutRefusal("missing-source"))); rdEnd(null); return; }
    d.on = true;
    if (d.remote) rcStartRailDrag(d.remote);
    // an open archived/deleted popup would cover the rows and the fold
    // buttons the drag aims at
    if (rp.P && rp.kind === "fold") railPopClose(false);
    try { d.item.setPointerCapture(d.id); } catch (x) { /* no capture: the moves still land on the document */ }
    d.item.classList.add("rdrag");
    root.classList.add("rdragging");
    if (d.item.classList.contains("rs")) {
      var dm = d.meta = WsRail.rowMeta(d.item), elig = WsRail.lifecycleEligibility(dm, root.hasAttribute("data-can-control"));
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
    var stale = d.labels?.stale(d.z?.transfer ? d.z : d.restore);
    if (d.on && !stale && !d.item.isConnected) rdOver(d.x, d.y);
    rdrag = null;
    clearTimeout(d.timer);
    clearTimeout(d.dwellTimer);
    if (d.on) {
      d.labels?.dispose();
      d.item.classList.remove("rdrag");
      root.classList.remove("rdragging");
      if (typeof rdClearLifeUI === "function") rdClearLifeUI();
      rdLine(null);
      rdHint("");
      rdKid(null);
      rdMigMark(null);
      rdVGroupClear();
      rdragged = true;
      setTimeout(function () { rdragged = false; }, 0);
      var remoteDrop = d.remote && e && e.type === "pointerup" && rcPointerDrop(e.clientX, e.clientY);
      if (d.remote) rcEndRailDrag();
      try { d.item.releasePointerCapture(d.id); } catch (x) {}
      if (!remoteDrop && e && e.type === "pointerup") {
        if (stale || !d.item.isConnected) toast(wsT(WsRail.layoutRefusal(stale || "missing-source")));
        else if (d.noop) { if (d.z) toast(rdFeedback(d.item, d.z)); }
        else if (d.mig) rdMigOpen(d.item, d.mig);
        else if (d.vgroup) {
          var V = window.WsRailVirtual;
          if (V && typeof V.assignDrop === "function") {
            if (!V.busy()) {
              rdVGResolveDrop(d);
              V.assignDrop(d.vgroup.rid, d.vgroup.gid, d.vgroup.ref, d.vgroup.after);
            } else toast(wsT("js.rail.drag.pending", railName(d.item)));
          }
        }
        else if (d.life) rdDropLife(d.item, d.life);
        else if (d.z) rdDrop(d.item, d.z);
        else rdSave(d.item, d.ref, d.after);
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
      if (plan.action === "reopen-active" || plan.action === "reopen-archive") clearRailClosed(plan.rid);
      function reportSuccess() {
        toast(wsT(plan.action === "archive" ? "js.rail.archive.success" :
          plan.action === "unarchive" ? "js.rail.unarchive.success" : "js.rail.reopen.success", name));
      }
      // Transfer the hold to layoutSave before releasing any queued render.
      // It can finish synchronously when the transport is unavailable.
      if (heldSwap) railSaving--;
      if (plan.restore?.op) {
        layoutSave(plan.restore.op, null, reportSuccess, function (reason) {
          toast(wsT("js.rail.drag.restore_failed_position", name, reason));
        });
        return;
      }
      reportSuccess();
      if (heldSwap) railRelease();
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
    var reason = rdBusy(item) || ((z.refusal || z.noop) && rdFeedback(item, z));
    if (reason) { toast(reason); railSay(reason); return; }
    if (!item.isConnected) { toast(wsT(WsRail.layoutRefusal("missing-source"))); return; }
    if (z.transfer) { railLabelDrop(item, z.transfer); return; }
    var ref = WsRail.refind(railEl, { cls: "rs", attr: "data-rid", val: z.ref });
    if (!ref || (z.anchor && ref !== z.anchor)) { toast(wsT(WsRail.layoutRefusal("missing-reference"))); return; }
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
    if (!WsRail.drop(item, ref, after)) { toast(wsT(WsRail.layoutRefusal("missing-reference"))); return; }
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
