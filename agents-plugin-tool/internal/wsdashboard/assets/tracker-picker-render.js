  function pmCcEvalCur() {
    var orgCtx = PM.retarget
      ? { ccExcluded: PM.ccExcluded }
      : { origOrgCc: PM.origOrgCc, ccSources: PM.ccSources, ccExcluded: PM.ccExcluded, unpicks: PM.unpicks };
    return pmCcEval(PM.idx, PM.origCc, PM.picks, PM.groups, PM.headToOrg, orgCtx);
  }

  function pmAssignEvalCur() {
    var s = PM.snap;
    if (!PM.draft && PM.item && s && s.item) {
      var locks = pmAssignLocks(PM.idx, s.item, s.rules, s.assignments, s.orgs, s.members, s.viewer, PM.headToOrg, PM.origOrgAssign, PM.groups, PM.retarget, PM.norule);
      PM.lockedP = locks.lockedP;
      PM.lockedOrder = locks.lockedOrder;
      PM.lockedG = locks.lockedG;
    }
    return pmAssignEval(PM.idx, {
      viewer: s ? s.viewer : ((VS && VS.viewer && VS.viewer.member) || ''),
      reach: s ? s.reach : ((VS && VS.viewer && VS.viewer.reach) || {}),
      lockedPeople: PM.lockedP, lockedGroups: PM.lockedG,
      picks: PM.picks, groups: PM.groups,
      norule: PM.norule, single: PM.single, compl: PM.compl,
      headToOrg: PM.headToOrg, origOrgAssign: PM.origOrgAssign
    });
  }

  function pmGrpLabel(id, org) {
    var n = PM.idx.count[id] || 1;
    return org ? wsTn("js.tk.pm.grp.org", n, esc(org.name)) : wsTn("js.tk.pm.grp", n);
  }

  function pmCovTip(covBy) {
    var o = PM && PM.headToOrg && PM.headToOrg[covBy];
    return o ? wsT("js.tk.pm.cov.org.tip", o.name) : wsT("js.tk.pm.cov.tip", nm(covBy));
  }

  function pmAsgCovText(covBy, escaped) {
    var o = PM && PM.headToOrg && PM.headToOrg[covBy];
    var label = o ? o.name : nm(covBy);
    if (escaped) label = esc(label);
    return wsT(o ? "js.tk.pm.asg.cov.org" : "js.tk.pm.asg.cov", label);
  }

  function pmAsgPendTip(id) {
    var o = PM && PM.headToOrg && PM.headToOrg[id];
    return o ? wsT("js.tk.pm.asg.grp.org.pend.tip", o.name, nm(id)) : wsT("js.tk.pm.asg.grp.pend.tip", nm(id));
  }

  function pmAsgChipsHtml(ev) {
    var out = [];
    if (!PM.draft) {
      PM.idx.order.forEach(function (id) {
        var oinfo = PM.origOrgAssign && PM.origOrgAssign[id];
        if (oinfo && !oinfo.canRemove) {
          var by = oinfo.unremovable && oinfo.unremovable[0] ? nm(oinfo.unremovable[0].by) : '';
          out.push('<span class="pm-chip was" title="' + esc(wsT("js.tk.pm.asg.org.locked.tip", by)) + '">&#x1F512; ' + wsT("js.tk.pm.chip.asg.locked", esc(oinfo.name)) + '</span>');
        }
      });
      PM.lockedOrder.forEach(function (id) {
        var covHead = ev.visCov && ev.visCov.personBy[id];
        if (covHead && PM.origOrgAssign && PM.origOrgAssign[covHead]) return;
        out.push('<span class="pm-chip was" title="' + esc(wsT("js.tk.pm.asg.locked.tip")) + '">&#x1F512; ' + wsT("js.tk.pm.chip.asg.locked", esc(nm(id))) + '</span>');
      });
    }
    ev.chips.forEach(function (c) {
      if (c.t === 'og' || c.t === 'g') {
        var txt = c.org
          ? '&#x1F3E2; ' + (c.pend ? wsTn("js.tk.pm.chip.asg.org.pend", c.n, esc(c.name)) : wsTn("js.tk.pm.chip.asg.org", c.n, esc(c.name)))
          : (c.pend ? wsTn("js.tk.pm.chip.asg.grp.pend", c.n, esc(nm(c.id))) : wsTn("js.tk.pm.chip.asg.grp", c.n, esc(nm(c.id))));
        out.push('<button type="button" class="pm-chip ' + (c.pend ? 'pend' : 'org') + '" data-pm="chip" data-k="g:' + esc(c.id) + '" title="' + esc(wsT("js.tk.pm.chip.clear")) + '">' + txt + '</button>');
      } else if (c.t === 'rmg') {
        out.push('<button type="button" class="pm-chip rm" data-pm="chip" data-k="rmg:' + esc(c.id) + '" title="' + esc(wsT("js.tk.pm.chip.undo")) + '"><s>&minus; ' + esc(c.name) + '</s></button>');
      } else {
        var ptxt = c.pend ? wsT("js.tk.pm.chip.asg.pend", esc(nm(c.id))) : esc(nm(c.id));
        out.push('<button type="button" class="pm-chip ' + (c.pend ? 'pend' : 'add') + '" data-pm="chip" data-k="p:' + esc(c.id) + '" title="' + esc(wsT("js.tk.pm.chip.clear")) + '">' + ptxt + '</button>');
      }
    });
    return out.length ? out.join('') : '<span class="pm-chip was">' + wsT("js.tk.pm.none") + '</span>';
  }

  function pmAsgRowHtml(id, isLead, ev) {
    var v = (PM.snap && PM.snap.viewer) || VS.viewer.member, reach = (PM.snap && PM.snap.reach) || VS.viewer.reach || {};
    var org = PM.headToOrg && PM.headToOrg[id];
    var showGrp = (isLead || !!org) && !PM.norule, locked = !!PM.lockedP[id];
    var covBy = !locked ? (ev.visCov.personBy[id] || '') : '', covered = !!covBy;
    var on = !locked && !covered && !!PM.picks[id], isLive = id === v || !!reach[id];
    var cls = 'pm-nd' + (covered ? ' cvr' : '') + (!showGrp && (on || locked) ? ' on' : '') + (!showGrp && covered ? ' cov' : '') + (!showGrp && locked ? ' lock' : '') + (PM.focusId === id ? ' focus' : '');
    var rowTip = locked ? ' title="' + esc(wsT("js.tk.pm.asg.locked.tip")) + '"' : covered ? ' title="' + esc(pmAsgCovText(covBy, false)) + '"' : '';
    var col1 = isLead ? '<button type="button" class="pm-tg" data-pm="tog" data-id="' + esc(id) + '" aria-label="' + esc(wsT("js.tk.pm.toggle")) + '">&#9662;</button>' : '<span></span>';
    var col2 = showGrp ? '<span></span>' : PM.single
      ? '<span class="pm-rdo' + (locked ? ' lock' : '') + '" data-pm="self" data-id="' + esc(id) + '" role="radio" aria-checked="' + (on || locked ? 'true' : 'false') + '"' + (locked ? ' aria-disabled="true"' : '') + rowTip + '></span>'
      : '<span class="pm-ck' + (locked ? ' lock' : '') + '" data-pm="self" data-id="' + esc(id) + '" role="checkbox" aria-checked="' + (on || covered || locked ? 'true' : 'false') + '"' + (locked || covered ? ' aria-disabled="true"' : '') + rowTip + '></span>';
    var subTxt = (!showGrp && covered) ? pmAsgCovText(covBy, true) : pmRowSub(id, !!org);
    var orgTag = org ? '<span class="tk-org-badge">' + esc(org.name) + '</span>' : '';
    var who = '<span class="pm-who"' + (showGrp ? '' : ' data-pm="self" data-id="' + esc(id) + '"') + rowTip + '><span class="pm-nm">' + esc(nm(id)) + '</span>' +
      orgTag + (id === v ? '<span class="pm-chip you">' + wsT("js.tk.pm.you") + '</span>' : '') + '<span class="pm-o">' + subTxt + '</span></span>';
    var rt = (locked ? '<span class="pm-chip">' + wsT("js.tk.pm.asg.locked") + '</span>' : '') +
      (on && !isLive ? '<span class="pm-chip pend" title="' + esc(wsT("js.tk.pm.asg.pend.tip")) + '">' + wsT("js.tk.pm.asg.pend") + '</span>' : '');
    if (showGrp) {
      var origInfo = PM.origOrgAssign && PM.origOrgAssign[id];
      var gLocked = !!PM.lockedG[id], gCov = !gLocked ? (ev.visCov.groupBy[id] || '') : '', gOn = !gLocked && !gCov && !!PM.groups[id];
      var gLockTip = (origInfo && !origInfo.canRemove && origInfo.unremovable && origInfo.unremovable[0])
        ? wsT("js.tk.pm.asg.org.locked.tip", nm(origInfo.unremovable[0].by))
        : wsT("js.tk.pm.asg.rule.locked.tip");
      var gTip = gLocked ? ' title="' + esc(gLockTip) + '"' : gCov ? ' title="' + esc(pmAsgCovText(gCov, false)) + '"' : (!isLive && !(origInfo && origInfo.canRemove && !origInfo.pending)) ? ' title="' + esc(pmAsgPendTip(id)) + '"' : '';
      rt += '<button type="button" class="pm-opt self' + (on || locked ? ' on' : '') + (locked ? ' lock' : '') + (covered ? ' cov' : '') + '" data-pm="self" data-id="' + esc(id) + '" aria-pressed="' + (on || covered || locked ? 'true' : 'false') + '"' + (locked || covered ? ' aria-disabled="true"' : '') + rowTip + '><span class="pm-ck"></span>' + wsT("js.tk.pm.self") + '</button>';
      rt += '<button type="button" class="pm-opt grp' + (gOn || gLocked ? ' on' : '') + (gLocked ? ' lock' : '') + (gCov ? ' cov' : '') + '" data-pm="grp" data-id="' + esc(id) + '" aria-pressed="' + (gOn || gLocked || !!gCov ? 'true' : 'false') + '"' + (gLocked || gCov ? ' aria-disabled="true"' : '') + gTip + '><span class="pm-ck"></span><span class="k">' + pmGrpLabel(id, org) + '</span></button>';
      if (gOn) {
        var gIsPend = origInfo && origInfo.canRemove ? origInfo.pending : !isLive;
        rt += gIsPend ? '<span class="pm-chip pend" title="' + esc(pmAsgPendTip(id)) + '">' + wsT("js.tk.pm.asg.pend") + '</span>' : '<span class="pm-chip rule">' + wsT("js.tk.pm.asg.rule") + '</span>';
      } else if (!gLocked && !gCov && origInfo && origInfo.canRemove) {
        rt += '<span class="pm-chip rm">' + wsT("js.tk.pm.cc.rm") + '</span>';
      }
    }
    return '<div class="' + cls + '" data-id="' + esc(id) + '"' + (showGrp ? ' data-lead="1"' : '') + '>' + col1 + col2 + avHtml(id, false, false) + who + '<span class="pm-rt">' + rt + '</span></div>';
  }

  function pmCcChipsHtml(ev) {
    if (!ev.chips.length) return '<span class="pm-chip was">' + wsT("js.tk.pm.none") + '</span>';
    return ev.chips.map(function (c) {
      if (c.t === 'g') {
        var lbl = c.org
          ? '&#x1F3E2; ' + wsTn("js.tk.pm.chip.cc.org", c.n, esc(c.name))
          : wsTn("js.tk.pm.chip.cc.grp", c.n, esc(nm(c.id)));
        return '<button type="button" class="pm-chip org" data-pm="chip" data-k="g:' + esc(c.id) + '" title="' + esc(wsT("js.tk.pm.chip.clear")) + '">' + lbl + '</button>';
      }
      if (c.t === 'rmg') {
        return '<button type="button" class="pm-chip rm" data-pm="chip" data-k="rmg:' + esc(c.id) + '" title="' + esc(wsT("js.tk.pm.chip.undo")) + '"><s>&minus; ' + esc(c.name) + '</s></button>';
      }
      if (c.t === 'rm') {
        return '<button type="button" class="pm-chip rm" data-pm="chip" data-k="p:' + esc(c.id) + '" title="' + esc(wsT("js.tk.pm.chip.undo")) + '"><s>&minus; ' + esc(nm(c.id)) + '</s></button>';
      }
      return '<button type="button" class="pm-chip ' + (c.wasOrig ? 'was' : 'add') + '" data-pm="chip" data-k="p:' + esc(c.id) + '" title="' + esc(wsT("js.tk.pm.chip.clear")) + '">' +
        (c.wasOrig ? '' : '+ ') + esc(nm(c.id)) + '</button>';
    }).join('');
  }

  function pmRowSub(id, hasOrgBadge) {
    if (hasOrgBadge) return esc(id);
    var o = orgOf(id);
    return o ? esc(o) + ' &middot; ' + esc(id) : esc(id);
  }

  function pmCcRowHtml(id, isLead, ev, origMap) {
    var v = VS.viewer.member;
    var org = PM.headToOrg && PM.headToOrg[id];
    var showGrp = isLead || !!org;
    var covBy = ev.cov.personBy[id] || '';
    var covered = !!covBy;
    var eff = !!ev.effective[id], retained = !!ev.retained[id], on = !!PM.picks[id] || retained, was = !!origMap[id];
    var cls = 'pm-nd';
    if (covered) cls += ' cvr';
    if (!showGrp && on && !covered) cls += ' on';
    if (!showGrp && covered) cls += ' cov';
    if (eff && !was && !covered) cls += ' add';
    if (!eff && was) cls += ' rm';
    if (PM.focusId === id) cls += ' focus';
    var covTip = covered ? ' title="' + esc(pmCovTip(covBy)) + '"' : '';
    var col1 = isLead ? '<button type="button" class="pm-tg" data-pm="tog" data-id="' + esc(id) + '" aria-label="' + esc(wsT("js.tk.pm.toggle")) + '">&#9662;</button>' : '<span></span>';
    var col2 = showGrp ? '<span></span>' : '<span class="pm-ck" data-pm="self" data-id="' + esc(id) + '" role="checkbox" aria-checked="' + (eff ? 'true' : 'false') + '"' + (covered ? ' aria-disabled="true"' : '') + covTip + '></span>';
    var orgTag = org ? '<span class="tk-org-badge">' + esc(org.name) + '</span>' : '';
    var who = '<span class="pm-who"' + (showGrp ? '' : ' data-pm="self" data-id="' + esc(id) + '"') + covTip + '><span class="pm-nm">' + esc(nm(id)) + '</span>' +
      orgTag + (id === v ? '<span class="pm-chip you">' + wsT("js.tk.pm.you") + '</span>' : '') +
      '<span class="pm-o">' + pmRowSub(id, !!org) + '</span></span>';
    var rt = '';
    if (was && eff) rt += '<span class="pm-chip was">' + wsT("js.tk.pm.cc.was") + '</span>';
    else if (!was && eff && !covered) rt += '<span class="pm-chip add">' + wsT("js.tk.pm.cc.add") + '</span>';
    else if (was && !eff) rt += '<span class="pm-chip rm">' + wsT("js.tk.pm.cc.rm") + '</span>';
    if (showGrp) {
      var gCov = ev.cov.groupBy[id] || '', gOn = !!PM.groups[id];
      var gTip = gCov ? ' title="' + esc(pmCovTip(gCov)) + '"' : '';
      rt += '<button type="button" class="pm-opt self' + (on && !covered ? ' on' : '') + (covered ? ' cov' : '') + '" data-pm="self" data-id="' + esc(id) + '" aria-pressed="' + (eff ? 'true' : 'false') + '"' + (covered ? ' aria-disabled="true"' : '') + covTip + '><span class="pm-ck"></span>' + wsT("js.tk.pm.self") + '</button>';
      rt += '<button type="button" class="pm-opt grp' + (gOn && !gCov ? ' on' : '') + (gCov ? ' cov' : '') + '" data-pm="grp" data-id="' + esc(id) + '" aria-pressed="' + ((gOn || !!gCov) ? 'true' : 'false') + '"' + (gCov ? ' aria-disabled="true"' : '') + gTip + '><span class="pm-ck"></span><span class="k">' + pmGrpLabel(id, org) + '</span></button>';
    }
    return '<div class="' + cls + '" data-id="' + esc(id) + '"' + (showGrp ? ' data-lead="1"' : '') + (was ? ' data-was="1"' : '') + '>' +
      col1 + col2 + avHtml(id, false, false) + who + '<span class="pm-rt">' + rt + '</span></div>';
  }

  function pmVacantRowHtml(o) {
    return '<li data-vac-org="' + esc(o.id) + '"><div class="pm-nd vac" aria-disabled="true" title="' + esc(wsT("js.tk.pm.vac.tip")) + '">' +
      '<span></span><span class="pm-ck"></span><i class="av org" aria-hidden="true">&#x1F3E2;</i>' +
      '<span class="pm-who"><span class="pm-nm">' + esc(o.name) + '</span><span class="pm-chip vac">' + esc(wsT("js.tk.org.tag.vacant")) + '</span></span>' +
      '<span class="pm-rt"><span class="pm-hint">' + esc(wsT("js.tk.pm.vac.hint")) + '</span></span></div></li>';
  }

  function pmTreeHtml(flt, rowFn, vacOrgs) {
    var vacList = vacOrgs || [];
    if (!flt.hasAny && !vacList.length) return '<p class="pm-empty">' + wsT("js.tk.pm.empty") + '</p>';
    function walk(node) {
      if (!node || node.cycle || !flt.show[node.id]) return '';
      var ch = (node.children || []).map(walk).join('');
      var shut = PM.shut[node.id] && !flt.expand[node.id];
      return '<li' + (shut ? ' class="shut"' : '') + ' data-node="' + esc(node.id) + '">' +
        rowFn(node.id, !!PM.idx.isLead[node.id]) + (ch ? '<ul>' + ch + '</ul>' : '') + '</li>';
    }
    var h = '';
    var rootsHtml = (PM.ot.roots || []).map(walk).join('') + vacList.map(pmVacantRowHtml).join('');
    if (rootsHtml) h += '<ul class="pm-org">' + rootsHtml + '</ul>';
    var unplaced = (PM.ot.unplaced || []).concat(PM.ot.unreachable || []).filter(function (id) { return !!flt.show[id]; });
    if (unplaced.length) {
      h += '<div class="pm-unas"><h4>' + wsT("js.tk.pm.unplaced") + '</h4>' +
        unplaced.map(function (id) { return rowFn(id, false); }).join('') + '</div>';
    }
    return h;
  }

  function pmAsgFootHtml(ev) {
    var left = PM.single ? '<span class="pm-sum">' + wsT("js.tk.ap.topic") + '</span>' :
      '<span class="pm-cm" role="radiogroup" aria-label="' + esc(wsT("js.tk.form.completion")) + '">' + ['assignee', 'assigner'].map(function (c) {
        var on = ev.mode === c;
        return '<button type="button" role="radio" class="' + (on ? 'on' : '') + '" aria-checked="' + (on ? 'true' : 'false') + '" data-pm="compl" data-c="' + c + '"' + (c === 'assignee' && ev.below ? ' hidden' : '') + '>' + esc(complText(c)) + '</button>';
      }).join('') + '</span>' +
      (ev.mode === 'mixed' ? '<span class="pm-sum" title="' + esc(wsT("js.tk.ap.compl.mixed.tip")) + '"><b>' + wsT("js.tk.ap.compl.mixed") + '</b></span>' : '');
    var remCnt = (ev.removedRules || []).length;
    var cnt = ev.targets.length + remCnt;
    var applyLbl = PM.retarget ? wsT("js.tk.pm.retarget.apply")
      : (ev.targets.length === 0 && remCnt > 0 ? wsTn("js.tk.pm.cc.apply.n", remCnt)
        : (cnt ? wsTn("js.tk.pm.asg.apply.n", cnt) : wsT("js.tk.pm.asg.apply")));
    return '<div class="pm-row">' + left + '<span class="grow"></span>' +
      '<button type="button" class="pm-btn" data-pm="close">' + wsT("js.tk.dlg.cancel") + '</button>' +
      '<button type="button" class="pm-btn primary" id="tkpm-apply" data-pm="apply"' + (!ev.dirty || PM.busy || PM.stale ? ' disabled' : '') + '>' + applyLbl + '</button></div>';
  }

  function pmDraw() {
    if (!PM) return;
    var isCc = PM.kind === 'cc', origMap = {}, ev, flt, rowFn, chipsHtml, footHtml;
    var vacOrgs = PM.norule ? [] : pmVacantOrgs(PM.oi, PM.q, isCc && PM.only);
    if (isCc) {
      PM.origCc.forEach(function (id) { origMap[id] = true; });
      ev = pmCcEvalCur();
      flt = pmFilter(PM.ot, PM.q, PM.only, function (id) {
        return !!PM.picks[id] || !!PM.groups[id] || !!ev.effective[id] || !!origMap[id] || !!(PM.origOrgByHead && PM.origOrgByHead[id]);
      }, pmMatch);
      chipsHtml = pmCcChipsHtml(ev);
      rowFn = function (id, isLead) { return pmCcRowHtml(id, isLead, ev, origMap); };
      var cnt = ev.eventCount;
      var ccApplyLbl = PM.retarget ? wsT("js.tk.pm.retarget.apply") : (cnt ? wsTn("js.tk.pm.cc.apply.n", cnt) : wsT("js.tk.pm.cc.apply"));
      var ccSumTxt = PM.retarget ? wsTn("js.tk.pm.retarget.cc.sum", ev.effectiveCount) : wsT("js.tk.pm.cc.sum", ev.effectiveCount, ev.added.length, ev.removed.length);
      footHtml = '<div class="pm-row"><span class="pm-sum">' + ccSumTxt +
        '</span><span class="grow"></span><button type="button" class="pm-btn" data-pm="close">' + wsT("js.tk.dlg.cancel") + '</button>' +
        '<button type="button" class="pm-btn primary" id="tkpm-apply" data-pm="apply"' + (!ev.dirty || PM.busy || PM.stale ? ' disabled' : '') + '>' +
        ccApplyLbl + '</button></div>';
    } else {
      ev = pmAssignEvalCur();
      flt = pmFilter(PM.ot, PM.q, false, function () { return true; }, pmMatch);
      chipsHtml = pmAsgChipsHtml(ev);
      rowFn = function (id, isLead) { return pmAsgRowHtml(id, isLead, ev); };
      footHtml = pmAsgFootHtml(ev);
    }
    var chips = $('tkpm-chips');
    if (chips) chips.innerHTML = chipsHtml;
    var body = $('tkpm-body');
    if (body) { var st = body.scrollTop; body.innerHTML = pmTreeHtml(flt, rowFn, vacOrgs); body.scrollTop = st; }
    var onlyBtn = $('tkpm-only');
    if (onlyBtn) { onlyBtn.setAttribute('aria-pressed', PM.only ? 'true' : 'false'); onlyBtn.classList.toggle('on', PM.only); }
    var err = $('tkpm-err');
    if (err) { err.textContent = PM.err || ''; err.hidden = !PM.err; }
    var foot = $('tkpm-foot');
    if (foot) foot.innerHTML = footHtml;
  }

  function pmVisibleIds() {
    var body = $('tkpm-body');
    if (!body) return [];
    var out = [];
    Array.prototype.forEach.call(body.querySelectorAll('.pm-nd[data-id]'), function (el) {
      var li = el.parentNode;
      if (li && li.parentNode && li.parentNode.closest && li.parentNode.closest('li.shut')) return;
      out.push(el.getAttribute('data-id'));
    });
    return out;
  }

  function pmTogMap(map, id) {
    if (map[id]) delete map[id]; else map[id] = true;
  }

  function pmToggleCcPerson(id) {
    var ev = pmCcEvalCur();
    if (ev.cov.personBy[id]) return false;
    PM.err = '';
    PM.stale = false;
    if (ev.effective[id]) {
      delete PM.picks[id];
      if (ev.retained[id]) PM.unpicks[id] = true;
    } else if (PM.unpicks[id]) {
      delete PM.unpicks[id];
      if (PM.origPersonal && PM.origPersonal[id]) PM.picks[id] = true;
      if (!pmCcEvalCur().effective[id]) PM.picks[id] = true;
    } else {
      PM.picks[id] = true;
    }
    return true;
  }

  function pmToggleSelf(id, fromKey) {
    if (!PM || !id) return;
    if (PM.kind === 'cc') {
      if (!pmToggleCcPerson(id)) return;
    } else {
      if (PM.lockedP[id] || pmAssignEvalCur().visCov.personBy[id]) return;
      PM.err = '';
      PM.stale = false;
      if (PM.single) {
        if (PM.picks[id]) delete PM.picks[id];
        else { PM.picks = {}; PM.picks[id] = true; }
      } else pmTogMap(PM.picks, id);
    }
    if (!fromKey) PM.focusId = null;
    pmDraw();
  }

  function pmToggleGrp(id) {
    if (!PM || !id || PM.norule) return;
    if (PM.kind === 'cc') {
      if (pmCcEvalCur().cov.groupBy[id]) return;
    } else {
      if (PM.lockedG[id] || pmAssignEvalCur().visCov.groupBy[id]) return;
    }
    PM.err = '';
    PM.stale = false;
    pmTogMap(PM.groups, id);
    PM.focusId = null;
    pmDraw();
  }

  function pmRestoreFocus(backEl, back) {
    var el = backEl && backEl.isConnected ? backEl : back && document.querySelector(back);
    if (el && !el.matches('a[href], button, input, [tabindex]')) el = el.querySelector('a[href], button, [tabindex]');
    if (el) el.focus({ preventScroll: true });
  }

  function pmApply() {
    if (!PM || PM.busy || PM.stale) return;
    var cur = PM;
    if (cur.kind === 'assign' && cur.draft) {
      var ev = pmAssignEvalCur();
      if (!ev.targets.length) return;
      var n = cur.ed ? ui.ned : ui.nrow[cur.store];
      if (n) { n.who = ev.targets.map(function (o) { return o.id; }); n.compl = cur.compl; }
      var backId = cur.backEl && cur.backEl.id, ed = cur.ed;
      pmClose(false);
      render();
      var el = (backId && $(backId)) || $(ed ? 'tkned' : 'tknew');
      if (el) el.focus({ preventScroll: true });
      return;
    }
    var plan = pmBuildApplyEvents(cur, VS);
    if (plan.stale) {
      cur.stale = true;
      cur.err = wsT("js.tk.pm.stale");
      pmDraw();
      return;
    }
    var events = plan.events;
    if (!events.length) return;
    cur.busy = true;
    cur.stale = false;
    cur.err = '';
    pmDraw();
    AD.dispatch(cur.store, events.map(function (ev) {
      return { type: ev[0], payload: ev[1], origin: ev[2] || 'human' };
    }), function (res) {
      if (PM !== cur) return;
      if (!res || !res.ok) {
        cur.busy = false;
        var r = res && res.refusal && res.refusal.reason;
        cur.err = r ? String(r) : String((res && res.error) || wsT("js.tk.toast.refused"));
        pmDraw();
        return;
      }
      var backEl = cur.backEl, back = cur.back;
      pmClose(false);
      wrote(res.results || []);
      pmRestoreFocus(backEl, back);
    });
  }

  function pmClick(e) {
    e.stopPropagation();
    if (!PM) return;
    if (e.target === $('tkpm')) { pmClose(true); return; }
    var a = e.target.closest('[data-pm]');
    if (!a) {
      var row = e.target.closest('.pm-nd[data-id]');
      if (row && row.getAttribute('data-lead') !== '1' && e.target.closest('.av')) {
        pmToggleSelf(row.getAttribute('data-id'));
      }
      return;
    }
    var act = a.getAttribute('data-pm'), id = a.getAttribute('data-id');
    if (act === 'close') { pmClose(true); return; }
    if (act === 'expand') { PM.shut = {}; pmDraw(); return; }
    if (act === 'only') { PM.only = !PM.only; pmDraw(); return; }
    if (act === 'tog' && id) { pmTogMap(PM.shut, id); pmDraw(); return; }
    if (act === 'self' && id) { pmToggleSelf(id); return; }
    if (act === 'grp' && id) { pmToggleGrp(id); return; }
    if (act === 'compl') { PM.compl = a.getAttribute('data-c'); pmDraw(); return; }
    if (act === 'chip') {
      var k = a.getAttribute('data-k') || '', sep = k.indexOf(':');
      if (sep < 0) return;
      var kind = k.slice(0, sep), cid = k.slice(sep + 1);
      PM.err = '';
      PM.stale = false;
      if (kind === 'g') delete PM.groups[cid];
      else if (kind === 'rmg') PM.groups[cid] = true;
      else if (kind === 'p') {
        if (PM.kind === 'cc') pmToggleCcPerson(cid);
        else pmTogMap(PM.picks, cid);
      }
      pmDraw();
      return;
    }
    if (act === 'apply') pmApply();
  }

  function pmInput(e) {
    if (!PM) return;
    var t = e.target;
    if (t && t.id === 'tkpmq') {
      if (e.isComposing) return;
      PM.q = t.value || '';
      pmDraw();
    }
  }

  function pmKey(e) {
    if (!PM) return;
    e.stopPropagation();
    var k = e.key, t = e.target;
    if (k === 'Escape') { e.preventDefault(); pmClose(true); return; }
    if (e.isComposing || e.keyCode === 229) return;
    if ((k === 'ArrowLeft' || k === 'ArrowRight') && t && t.closest('.pm-cm')) {
      var nx = t.parentNode.querySelector('[data-c]:not([hidden]):not([data-c="' + t.getAttribute('data-c') + '"])');
      if (nx) { e.preventDefault(); PM.compl = nx.getAttribute('data-c'); pmDraw(); var nb = $('tkpm-foot') && $('tkpm-foot').querySelector('[data-c="' + PM.compl + '"]'); if (nb) nb.focus(); }
      return;
    }
    if (k === 'Enter' && (e.metaKey || e.ctrlKey)) { e.preventDefault(); pmApply(); return; }
    if (k === 'ArrowDown' || k === 'ArrowUp') {
      var ids = pmVisibleIds();
      if (!ids.length) return;
      e.preventDefault();
      var at = PM.focusId ? ids.indexOf(PM.focusId) : -1;
      var nxIdx = at < 0 ? (k === 'ArrowDown' ? 0 : ids.length - 1) : (at + (k === 'ArrowDown' ? 1 : ids.length - 1)) % ids.length;
      PM.focusId = ids[nxIdx];
      pmDraw();
      var row = $('tkpm-body') && $('tkpm-body').querySelector('.pm-nd[data-id="' + CSS.escape(PM.focusId) + '"]');
      if (row && row.scrollIntoView) row.scrollIntoView({ block: 'nearest' });
      return;
    }
    if (k === 'Enter' && t && t.id === 'tkpmq') {
      e.preventDefault();
      var visIds = pmVisibleIds();
      var targetId = (PM.focusId && visIds.indexOf(PM.focusId) >= 0) ? PM.focusId : visIds[0];
      if (targetId) pmToggleSelf(targetId, true);
    }
  }
  // --- end picker modal state & renderer
