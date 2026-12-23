  // Filters orgTree visibility for search query q and "selected only" mode.
  // Returns { show: {id: true}, matched: {id: true}, expand: {id: true}, hasAny: bool }.
  function pmFilter(ot, q, onlySelected, isRowSelected, matchFn) {
    var qq = String(q || '').trim().toLowerCase(), active = !!qq || !!onlySelected;
    var show = {}, matched = {}, expand = {}, hasAny = false;
    function selfHit(id) {
      if (onlySelected && !isRowSelected(id)) return false;
      if (qq && !matchFn(id, qq)) return false;
      return true;
    }
    function walk(node) {
      if (!node || node.cycle) return false;
      var hit = selfHit(node.id), childHit = false;
      (node.children || []).forEach(function (c) {
        if (walk(c)) childHit = true;
      });
      if (!active || hit || childHit) {
        show[node.id] = true;
        if (hit) { matched[node.id] = true; hasAny = true; }
        if (active && childHit) expand[node.id] = true;
        return true;
      }
      return false;
    }
    (ot && ot.roots || []).forEach(walk);
    ((ot && ot.unplaced) || []).concat((ot && ot.unreachable) || []).forEach(function (id) {
      var hit = selfHit(id);
      if (!active || hit) {
        show[id] = true;
        if (hit) { matched[id] = true; hasAny = true; }
      }
    });
    return { show: show, matched: matched, expand: expand, hasAny: active ? hasAny : Object.keys(show).length > 0 };
  }
  // Computes locked people in assign/retarget picker. When skipping rules (skipRule string or
  // { ruleId: true } map), members holding records under a skipped rule stay unlocked unless
  // another surviving live rule on the item covers them (since item.unassign triggers
  // refreshItemRules before item.assign).
  function pmRetargetLockedPeople(it, rules, assignments, orgs, members, skipRule) {
    var lockedP = {};
    if (!it) return lockedP;
    var skipSet = {};
    if (typeof skipRule === 'string' && skipRule) skipSet[skipRule] = true;
    else if (skipRule && typeof skipRule === 'object') {
      Object.keys(skipRule).forEach(function (k) { if (skipRule[k]) skipSet[k] = true; });
    }
    var hasSkip = Object.keys(skipSet).length > 0;
    var amap = assignments || {}, M = members || {}, oi = orgIndex(orgs, M), rawC = hasSkip ? pmRawChildren(M) : null;
    var rlist = Array.isArray(rules) ? rules : Object.keys(rules || {}).map(function (k) { return rules[k]; });
    var surviving = hasSkip ? rlist.filter(function (ru) {
      return ru && !ru.ended && ru.state === 'live' && ru.item === it.id && !skipSet[ru.id];
    }) : [];
    var seen = {};
    (it.assignments || []).concat(it.pending || []).forEach(function (aid) {
      var r = typeof aid === 'string' ? amap[aid] : aid;
      if (!r || !r.id || seen[r.id]) return;
      seen[r.id] = true;
      if (r.state !== 'live' && r.state !== 'pending') return;
      if (hasSkip && r.rule && skipSet[r.rule]) {
        if (surviving.some(function (ru) { return pmLiveRuleCoversMember(ru, r.to, oi, M, rawC); })) lockedP[r.to] = true;
        return;
      }
      lockedP[r.to] = true;
    });
    return lockedP;
  }
  // Indexes org id <-> live head mapping and removed flag from orgIndex output.
  function pmOrgStateMap(oi) {
    var byOrg = {}, byHead = {};
    var h2o = (oi && oi.headToOrg) || {};
    Object.keys(h2o).forEach(function (hid) {
      if (h2o[hid] && h2o[hid].id) byHead[hid] = h2o[hid].id;
    });
    var byId = (oi && oi.byId) || {};
    Object.keys(byId).forEach(function (oid) {
      var o = byId[oid];
      if (!o) return;
      var lh = (o.head && byHead[o.head] === oid) ? o.head : '';
      byOrg[oid] = { removed: !!o.removed, head: lh };
    });
    return { byOrg: byOrg, byHead: byHead };
  }
  function pmOrgStateFromHeadToOrg(h2o) {
    var byOrg = {}, byHead = {};
    Object.keys(h2o || {}).forEach(function (hid) {
      var o = h2o[hid];
      if (o && o.id) {
        byHead[hid] = o.id;
        byOrg[o.id] = { removed: !!o.removed, head: hid };
      }
    });
    return { byOrg: byOrg, byHead: byHead };
  }
  // Canonical per-member CC provenance signature: personal | sorted org sources | excluded.
  function pmCcSourceSig(inCc, srcs, hasSources, excl, mid) {
    var was = !!inCc[mid];
    var src = hasSources ? srcs[mid] : null;
    var personal = was && (src ? !!src.personal : !hasSources);
    var orgs = (was && src && Array.isArray(src.orgs)) ? src.orgs.slice().sort().join(',') : '';
    var isExcl = !was && !!excl[mid];
    return (personal ? '1' : '0') + '|' + orgs + '|' + (isExcl ? '1' : '0');
  }
  // Canonical item-scoped assign state signature: sorted current assignees | sorted open rule ids.
  function pmAssignStateSig(itemId, it, assignments, rules) {
    var amap = assignments || {}, aSet = {};
    if (it) {
      (it.assignments || []).concat(it.pending || []).forEach(function (aid) {
        var r = typeof aid === 'string' ? amap[aid] : aid;
        if (!r) {
          if (typeof aid === 'string' && aid) aSet['#' + aid] = true;
          return;
        }
        if (r.state !== 'live' && r.state !== 'pending') return;
        if (r.to) aSet[r.to] = true;
      });
    }
    var rlist = Array.isArray(rules) ? rules : Object.keys(rules || {}).map(function (k) { return rules[k]; });
    var rSet = {};
    rlist.forEach(function (ru) {
      if (!ru || !ru.id || ru.item !== itemId || ru.ended || ru.state === 'ended') return;
      rSet[ru.id + ':' + (ru.state || 'live')] = true;
    });
    return Object.keys(aSet).sort().join(',') + '|' + Object.keys(rSet).sort().join(',');
  }
  // Captures an isolated open-time snapshot of the item, orgs, members, rules, and
  // assignments so in-place projection updates never shift staged choices or hide drift.
  function pmSnapshot(vs, itemId, oi) {
    var it = vs && vs.items && vs.items[itemId];
    if (!it) return null;
    var orgs = (vs.orgs || []).map(function (o) {
      return o ? { id: o.id, name: o.name, head: o.head, removed: o.removed } : o;
    });
    var members = {};
    Object.keys(vs.members || {}).forEach(function (id) {
      var m = vs.members[id];
      if (m) members[id] = { removed: m.removed, leads: Array.isArray(m.leads) ? m.leads.slice() : [] };
    });
    var rules = {};
    var rawRules = vs.rules || {};
    (Array.isArray(rawRules) ? rawRules : Object.keys(rawRules).map(function (k) { return rawRules[k]; })).forEach(function (ru) {
      if (ru && ru.id && ru.item === itemId) rules[ru.id] = Object.assign({}, ru);
    });
    var assignments = {};
    var rawAsg = vs.assignments || {};
    (Array.isArray(rawAsg) ? rawAsg : Object.keys(rawAsg).map(function (k) { return rawAsg[k]; })).forEach(function (a) {
      if (a && a.id && a.item === itemId) assignments[a.id] = Object.assign({}, a);
    });
    var ccSources = {};
    Object.keys(it.ccSources || {}).forEach(function (id) {
      var s = it.ccSources[id];
      if (s) ccSources[id] = { personal: !!s.personal, orgs: Array.isArray(s.orgs) ? s.orgs.slice() : [] };
    });
    var orgCC = Array.isArray(it.orgCC) ? it.orgCC.map(function (reg) {
      if (typeof reg === 'string') return reg;
      return reg ? { org: reg.org, added: Array.isArray(reg.added) ? reg.added.slice() : [] } : reg;
    }) : [];
    var snapItem = {
      id: it.id, kind: it.kind, hidden: !!it.hidden,
      cc: Array.isArray(it.cc) ? it.cc.slice() : [],
      orgCC: orgCC,
      ccSources: ccSources,
      ccExcluded: pmCcExcluded(it),
      assignments: Array.isArray(it.assignments) ? it.assignments.slice() : [],
      pending: Array.isArray(it.pending) ? it.pending.slice() : []
    };
    return {
      hidden: !!it.hidden,
      viewer: (vs.viewer && vs.viewer.member) || '',
      reach: Object.assign({}, (vs.viewer && vs.viewer.reach) || {}),
      oi: oi,
      orgMap: pmOrgStateMap(oi),
      orgs: orgs,
      members: members,
      item: snapItem,
      rules: rules,
      assignments: assignments
    };
  }
  // Computes the exact staged event batch against the open-time snapshot and validates
  // only the live-state dependencies that batch relies on:
  // - org id <-> head mapping for every staged/removed org or lead group,
  // - rule ids being removed, and
  // - CC sources (personal/org/excluded) of every member the batch touches.
  // Returns { events, stale }. On drift, sends nothing (stale: true) and never rewrites state.
  function pmBuildApplyEvents(cur, vs) {
    if (!cur || cur.draft || !cur.item) return { events: [], stale: false };
    var snap = cur.snap || null;
    var openH2o = cur.headToOrg || {};
    var openOi = (snap && snap.oi) || cur.oi || null;
    var openOrgMap = (snap && snap.orgMap) || (openOi ? pmOrgStateMap(openOi) : pmOrgStateFromHeadToOrg(openH2o));
    var openIdx = cur.idx || (openOi && pmIndex(openOi.tree)) || pmIndex(null);

    function sameOrgState(oid, liveMap) {
      var o = openOrgMap.byOrg[oid] || null;
      var l = liveMap.byOrg[oid] || null;
      if (!o || !l) return o === l;
      return o.removed === l.removed && o.head === l.head;
    }
    function isLiveMember(members, id) {
      return !!(members && members[id] && !members[id].removed);
    }

    var events = [];
    if (cur.kind === 'cc') {
      var stagedAddedOrgs = [], stagedRemovedOrgs = [], stagedPlainLeads = [], touchedMembers = {}, addedPeople = [];
      if (cur.retarget) {
        var hasPick = Object.keys(cur.picks || {}).some(function (k) { return !!cur.picks[k]; });
        var hasGrp = Object.keys(cur.groups || {}).some(function (k) { return !!cur.groups[k]; });
        if (!hasPick && !hasGrp) return { events: [], stale: false };
        events = pmRetargetCcEvents(cur.item, cur.retarget, openIdx, cur.picks, cur.groups, openH2o, cur.ccExcluded);
        if (!events.length) return { events: [], stale: false };
        var rtRawCov = pmCover(openIdx, cur.groups, openH2o);
        stagedRemovedOrgs.push({ org: cur.retarget.org, head: '' });
        rtRawCov.topGroups.forEach(function (gid) {
          var o = openH2o[gid];
          if (o && o.id) stagedAddedOrgs.push({ org: o.id, head: gid });
          else stagedPlainLeads.push(gid);
        });
        events.forEach(function (ev) {
          if (ev[0] === 'item.cc' && ev[1] && ev[1].member) {
            touchedMembers[ev[1].member] = true;
            addedPeople.push(ev[1].member);
          }
        });
      } else {
        var orgCtx = { origOrgCc: cur.origOrgCc, ccSources: cur.ccSources, ccExcluded: cur.ccExcluded, unpicks: cur.unpicks };
        var ccEv = pmCcEval(openIdx, cur.origCc, cur.picks, cur.groups, openH2o, orgCtx);
        if (!ccEv.dirty) return { events: [], stale: false };
        events = pmCcEvents(cur.item, openIdx, cur.origCc, cur.picks, cur.groups, openH2o, orgCtx);
        stagedAddedOrgs = ccEv.addedOrgs;
        stagedRemovedOrgs = ccEv.removedOrgs;
        ccEv.cov.topGroups.forEach(function (gid) {
          if (!(openH2o[gid] && openH2o[gid].id)) stagedPlainLeads.push(gid);
        });
        ccEv.ccMembers.forEach(function (id) { touchedMembers[id] = true; addedPeople.push(id); });
        ccEv.unccMembers.forEach(function (id) { touchedMembers[id] = true; });
      }

      var liveIt = vs && vs.items && vs.items[cur.item];
      if (!liveIt || (!!liveIt.hidden !== !!(snap && snap.hidden))) return { events: [], stale: true };
      var liveMembers = vs.members || {};
      var liveOi = orgIndex(vs.orgs || [], liveMembers);
      var liveOrgMap = pmOrgStateMap(liveOi);

      var liveOrigOrgSet = {}, openOrigOrgSet = {};
      (Array.isArray(liveIt.orgCC) ? liveIt.orgCC : []).forEach(function (reg) {
        var oid = typeof reg === 'string' ? reg : (reg && reg.org);
        if (oid) liveOrigOrgSet[oid] = true;
      });
      var openOrigOrgCc = (snap && snap.item && snap.item.orgCC) || cur.origOrgCc || [];
      openOrigOrgCc.forEach(function (reg) {
        var oid = typeof reg === 'string' ? reg : (reg && reg.org);
        if (oid) openOrigOrgSet[oid] = true;
      });
      var openCcList = (snap && snap.item && snap.item.cc) || cur.origCc || [];
      var openCcSources = (snap && snap.item && snap.item.ccSources) || cur.ccSources || {};
      var openCcExcluded = (snap && snap.item && snap.item.ccExcluded) || cur.ccExcluded || {};

      for (var i = 0; i < stagedAddedOrgs.length; i++) {
        var ao = stagedAddedOrgs[i];
        var lSt = liveOrgMap.byOrg[ao.org];
        if (!lSt || lSt.removed || lSt.head !== ao.head || liveOrgMap.byHead[ao.head] !== ao.org) {
          return { events: [], stale: true };
        }
        if (!!liveOrigOrgSet[ao.org] !== !!openOrigOrgSet[ao.org]) return { events: [], stale: true };
        (openIdx.subtree[ao.head] || [ao.head]).forEach(function (mid) { touchedMembers[mid] = true; });
      }
      for (var j = 0; j < stagedRemovedOrgs.length; j++) {
        var ro = stagedRemovedOrgs[j];
        if (!liveOrigOrgSet[ro.org]) return { events: [], stale: true };
        if (!sameOrgState(ro.org, liveOrgMap)) return { events: [], stale: true };
        if (ro.head && liveOrgMap.byHead[ro.head] !== ro.org) return { events: [], stale: true };
        if (ro.head) (openIdx.subtree[ro.head] || []).forEach(function (mid) { touchedMembers[mid] = true; });
        openOrigOrgCc.forEach(function (reg) {
          if (reg && typeof reg === 'object' && reg.org === ro.org && Array.isArray(reg.added)) {
            reg.added.forEach(function (mid) { touchedMembers[mid] = true; });
          }
        });
        openCcList.forEach(function (mid) {
          var s = openCcSources[mid];
          if (s && Array.isArray(s.orgs) && s.orgs.indexOf(ro.org) >= 0) touchedMembers[mid] = true;
        });
      }
      var liveIdx = stagedPlainLeads.length ? pmIndex(liveOi.tree) : null;
      for (var k = 0; k < stagedPlainLeads.length; k++) {
        var lid = stagedPlainLeads[k];
        if (liveOrgMap.byHead[lid] || !isLiveMember(liveMembers, lid)) return { events: [], stale: true };
        var openSub = (openIdx.subtree[lid] || [lid]).slice().sort().join(',');
        var liveSub = ((liveIdx && liveIdx.subtree[lid]) || []).slice().sort().join(',');
        if (openSub !== liveSub) return { events: [], stale: true };
        (openIdx.subtree[lid] || [lid]).forEach(function (mid) { touchedMembers[mid] = true; });
      }
      for (var p = 0; p < addedPeople.length; p++) {
        if (!isLiveMember(liveMembers, addedPeople[p])) return { events: [], stale: true };
      }

      var openCcSet = {}, liveCcSet = {};
      openCcList.forEach(function (id) { openCcSet[id] = true; });
      (Array.isArray(liveIt.cc) ? liveIt.cc : []).forEach(function (id) { liveCcSet[id] = true; });
      var liveCcSources = liveIt.ccSources || {};
      var liveCcExcluded = pmCcExcluded(liveIt);
      var hasOpenSources = Object.keys(openCcSources).length > 0;
      var hasLiveSources = Object.keys(liveCcSources).length > 0;
      var touchedList = Object.keys(touchedMembers);
      for (var m = 0; m < touchedList.length; m++) {
        var mid = touchedList[m];
        if (pmCcSourceSig(openCcSet, openCcSources, hasOpenSources, openCcExcluded, mid) !==
            pmCcSourceSig(liveCcSet, liveCcSources, hasLiveSources, liveCcExcluded, mid)) {
          return { events: [], stale: true };
        }
      }
      return { events: events, stale: false };
    }

    // Assign / retarget assign mode
    var openViewer = (snap && snap.viewer) || (vs && vs.viewer && vs.viewer.member) || '';
    var openReach = (snap && snap.reach) || (vs && vs.viewer && vs.viewer.reach) || {};
    var openLocks = (snap && snap.item)
      ? pmAssignLocks(openIdx, snap.item, snap.rules, snap.assignments, snap.orgs, snap.members, openViewer, openH2o, cur.origOrgAssign, cur.groups, cur.retarget, !!cur.norule)
      : { lockedP: cur.lockedP || {}, lockedG: cur.lockedG || {} };
    var openEv = pmAssignEval(openIdx, {
      viewer: openViewer, reach: openReach,
      lockedPeople: openLocks.lockedP, lockedGroups: openLocks.lockedG,
      picks: cur.picks, groups: cur.groups,
      norule: !!cur.norule, single: !!cur.single, compl: cur.compl,
      headToOrg: openH2o, origOrgAssign: cur.origOrgAssign
    });
    var removedRules;
    if (cur.retarget) {
      if (!openEv.targets.length) return { events: [], stale: false };
      removedRules = cur.retarget.rule ? [{ id: cur.retarget.rule, assignRoot: cur.retarget.root, root: cur.retarget.root }] : [];
      events = pmRetargetAssignEvents(cur.item, cur.retarget, openEv.targets, cur.compl, openViewer, openReach, openH2o);
    } else {
      if (!openEv.dirty) return { events: [], stale: false };
      removedRules = openEv.removedRules;
      events = pmAssignEvents(cur.item, openEv.targets, cur.compl, openViewer, openReach, openH2o, removedRules);
    }
    if (!events.length) return { events: [], stale: false };

    var liveAsgIt = vs && vs.items && vs.items[cur.item];
    if (!liveAsgIt || (!!liveAsgIt.hidden !== !!(snap && snap.hidden))) return { events: [], stale: true };
    var liveAsgMembers = vs.members || {};
    var liveAsgOi = orgIndex(vs.orgs || [], liveAsgMembers);
    var liveAsgOrgMap = pmOrgStateMap(liveAsgOi);
    var liveRules = vs.rules || {};
    var liveRuleById = {};
    (Array.isArray(liveRules) ? liveRules : Object.keys(liveRules).map(function (rk) { return liveRules[rk]; })).forEach(function (ru) {
      if (ru && ru.id) liveRuleById[ru.id] = ru;
    });

    if (snap && snap.item) {
      if (pmAssignStateSig(cur.item, snap.item, snap.assignments, snap.rules) !==
          pmAssignStateSig(cur.item, liveAsgIt, vs.assignments, liveRules)) {
        return { events: [], stale: true };
      }
    }

    for (var ri = 0; ri < removedRules.length; ri++) {
      var remRu = removedRules[ri];
      var liveRu = remRu && remRu.id && liveRuleById[remRu.id];
      if (!liveRu || liveRu.ended || liveRu.state === 'ended' || liveRu.item !== cur.item) {
        return { events: [], stale: true };
      }
    }
    if (cur.retarget && cur.retarget.org && !sameOrgState(cur.retarget.org, liveAsgOrgMap)) {
      return { events: [], stale: true };
    }
    var origO = cur.origOrgAssign || {};
    var origOHeads = Object.keys(origO);
    for (var oiIdx = 0; oiIdx < origOHeads.length; oiIdx++) {
      var ohid = origOHeads[oiIdx];
      var oinfo = origO[ohid];
      if (!oinfo || !oinfo.canRemove || (cur.groups && cur.groups[ohid])) continue;
      if (!sameOrgState(oinfo.org, liveAsgOrgMap) || liveAsgOrgMap.byHead[ohid] !== oinfo.org) {
        return { events: [], stale: true };
      }
    }
    for (var ti = 0; ti < openEv.targets.length; ti++) {
      var tr = openEv.targets[ti];
      if (tr.t === 'r') {
        if (tr.org) {
          var tSt = liveAsgOrgMap.byOrg[tr.org];
          if (!tSt || tSt.removed || tSt.head !== tr.root || liveAsgOrgMap.byHead[tr.root] !== tr.org) {
            return { events: [], stale: true };
          }
        } else {
          if (liveAsgOrgMap.byHead[tr.root] || !isLiveMember(liveAsgMembers, tr.root)) {
            return { events: [], stale: true };
          }
        }
      } else if (tr.t === 'p') {
        if (!isLiveMember(liveAsgMembers, tr.id)) return { events: [], stale: true };
      }
    }
    return { events: events, stale: false };
  }
  // --- end picker modal pure logic

  // --- picker modal state & renderer
  var PM = null;

  function pmMatch(id, qq) {
    var m = VS && VS.members[id], hd = PM && PM.headToOrg && PM.headToOrg[id];
    var hay = (nm(id) + ' ' + id + ' ' + (m && m.profile && m.profile.org ? m.profile.org : '') + (hd ? ' ' + hd.name : '')).toLowerCase();
    return hay.indexOf(qq) >= 0;
  }

  function openPicker(kind, ctx, opener) {
    if (!VS) return;
    ctx = ctx || {};
    var it = ctx.item ? VS.items[ctx.item] : null;
    var draftObj = ctx.draft ? (ctx.ed ? ui.ned : ui.nrow[ui.store]) : null;
    if (!ctx.draft && !it) return;
    if (ctx.draft && !draftObj) return;
    var retarget = ctx.retarget || null;
    var oi = orgIndex(VS.orgs, VS.members), ot = oi.tree, idx = pmIndex(ot);
    var snap = ctx.draft ? null : pmSnapshot(VS, ctx.item, oi);
    var picks = {}, unpicks = {}, groups = {}, origCc = [], origOrgCc = [], ccSources = {}, ccExcluded = {}, origOrgByHead = {}, origPersonal = {};
    var origOrgAssign = {}, lockedP = {}, lockedOrder = [], lockedG = {};
    var norule = false, single = false, compl = null;
    if (kind === 'cc') {
      if (!retarget) {
        var ccInit = pmCcInit(idx, it, oi.headToOrg);
        origCc = ccInit.origCc;
        origOrgCc = ccInit.origOrgCc;
        ccSources = ccInit.ccSources;
        ccExcluded = ccInit.ccExcluded;
        origOrgByHead = ccInit.origOrgByHead;
        origPersonal = ccInit.origPersonal;
        picks = ccInit.picks;
        unpicks = ccInit.unpicks;
        groups = ccInit.groups;
      } else {
        ccExcluded = pmCcExcluded(it);
      }
    } else if (kind === 'assign') {
      if (ctx.draft) {
        norule = true; single = draftObj.kind === 'topic'; compl = draftObj.compl || null;
        listOf(draftObj.who).forEach(function (id) {
          if (idx.listed[id] && (!single || !Object.keys(picks).length)) picks[id] = true;
        });
      } else {
        norule = it.kind === 'topic'; single = it.kind === 'topic';
        if (!retarget && !norule) {
          var asgInit = pmAssignOrgInit(idx, snap.item, snap.rules, oi.headToOrg, snap.viewer);
          origOrgAssign = asgInit.origOrgAssign;
          groups = asgInit.groups;
        }
        var locks = pmAssignLocks(idx, snap.item, snap.rules, snap.assignments, snap.orgs, snap.members, snap.viewer, oi.headToOrg, origOrgAssign, groups, retarget, norule);
        lockedP = locks.lockedP;
        lockedOrder = locks.lockedOrder;
        lockedG = locks.lockedG;
      }
    }
    PM = {
      kind: kind, item: ctx.item || null, draft: !!ctx.draft, ed: !!ctx.ed, store: ui.store,
      retarget: retarget, snap: snap, oi: oi, headToOrg: oi.headToOrg,
      ot: ot, idx: idx, origCc: origCc, origOrgCc: origOrgCc, ccSources: ccSources, ccExcluded: ccExcluded,
      origOrgByHead: origOrgByHead, origPersonal: origPersonal, origOrgAssign: origOrgAssign,
      picks: picks, unpicks: unpicks, groups: groups,
      lockedP: lockedP, lockedOrder: lockedOrder, lockedG: lockedG,
      norule: norule, single: single, compl: compl,
      shut: {}, q: '', only: false, focusId: null, err: '', stale: false, busy: false,
      backEl: opener || null, back: opener ? returnSel(opener) : null
    };
    hideTip();
    var dl = $('tkpm');
    dl.className = 'tk tk-pm' + (kind === 'assign' ? ' pm-asg' : ' pm-cc');
    dl.innerHTML = pmShellHtml();
    pmDraw();
    if (!dl.open) dl.showModal();
    var q = $('tkpmq');
    if (q) q.focus();
  }

  function pmClose(refocus) {
    var m = PM;
    PM = null;
    var dl = $('tkpm');
    if (dl) {
      if (dl.open) dl.close();
      dl.innerHTML = '';
    }
    if (!refocus || !m) return;
    var el = m.backEl && m.backEl.isConnected ? m.backEl : m.back && document.querySelector(m.back);
    if (el && !el.matches('a[href], button, input, [tabindex]')) el = el.querySelector('a[href], button, [tabindex]');
    if (el) el.focus({ preventScroll: true });
  }

  function pmShellHtml() {
    var it = PM.item && VS.items[PM.item];
    var draftObj = PM.draft ? (PM.ed ? ui.ned : ui.nrow[PM.store]) : null;
    var rt = PM.retarget;
    var title = rt ? wsT(PM.kind === 'cc' ? "js.tk.pm.retarget.cc.title" : "js.tk.pm.retarget.asg.title", orgNameOf(rt.org))
      : (PM.kind === 'cc' ? wsT("js.tk.pm.cc.title") : wsT("js.tk.pm.assign.title"));
    var sub = it ? '<code>' + esc(it.alias) + '</code> ' + esc(it.title) :
      draftObj ? esc((draftObj.val || '').trim() || wsT("js.tk.new.item")) : '';
    var hasTools = PM.kind === 'cc' && !rt;
    var hasNote = !!rt || (PM.kind === 'assign' && !PM.norule);
    var noteTxt = rt ? wsT(PM.kind === 'cc' ? "js.tk.pm.retarget.cc.note" : "js.tk.pm.retarget.asg.note", esc(orgNameOf(rt.org)))
      : wsT("js.tk.pm.asg.note");
    return '<div class="pm-dlg" role="document" aria-label="' + esc(title) + '">' +
      '<div class="pm-dh"><h2>' + esc(title) + '</h2>' + (sub ? '<span class="pm-sub">' + sub + '</span>' : '') +
      '<span class="grow"></span><button type="button" class="pm-x" data-pm="close" aria-label="' + esc(wsT("js.tk.dlg.close")) + '">&times;</button></div>' +
      '<div class="pm-tb"><input type="search" id="tkpmq" autocomplete="off" spellcheck="false" placeholder="' + esc(wsT("js.tk.pm.search")) + '" aria-label="' + esc(wsT("js.tk.pm.search")) + '">' +
      (hasTools ? '<button type="button" class="pm-btn mini" data-pm="expand">' + wsT("js.tk.pm.expand") + '</button>' +
        '<button type="button" class="pm-btn mini" id="tkpm-only" data-pm="only" aria-pressed="false" title="' + esc(wsT("js.tk.pm.only.tip")) + '">' + wsT("js.tk.pm.only") + '</button>' : '') + '</div>' +
      '<div class="pm-sel"><span class="pm-lab">' + wsT("js.tk.pm.selected") + '</span><div class="pm-chips" id="tkpm-chips"></div></div>' +
      '<div class="pm-body" id="tkpm-body"></div>' +
      (hasNote ? '<div class="pm-note">' + noteTxt + '</div>' : '') +
      '<div class="pm-err" id="tkpm-err" role="alert" hidden></div>' +
      '<div class="pm-df" id="tkpm-foot"></div>' +
      '</div>';
  }

