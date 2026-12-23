  // ------------------------------------------------------- CC & assign picker modal

  // --- picker modal pure logic
  // Indexes the output of orgTree(members) for the CC and assign picker modal:
  // display order (forest preorder, then unplaced, then unreachable), lead flags,
  // self-inclusive subtrees, strict descendant depth maps, and ancestor chains.
  function pmIndex(ot) {
    ot = ot || { roots: [], unplaced: [], removed: [], unreachable: [], parentOf: {}, depthOf: {}, countOf: {} };
    var order = [], listed = {}, isLead = {}, subtree = {}, desc = {}, ancestors = {}, count = {};
    var parentOf = ot.parentOf || {};
    function walk(node, chain) {
      if (!node || node.cycle || listed[node.id]) return [];
      var id = node.id;
      listed[id] = true;
      order.push(id);
      ancestors[id] = chain.slice();
      var sub = [id], dmap = {}, ch = node.children || [], realKids = 0;
      var nextChain = [id].concat(chain);
      ch.forEach(function (c) {
        if (!c || c.cycle || listed[c.id]) return;
        realKids++;
        var csub = walk(c, nextChain);
        csub.forEach(function (cid) { sub.push(cid); });
        dmap[c.id] = 1;
        var cd = desc[c.id] || {};
        Object.keys(cd).forEach(function (did) { dmap[did] = cd[did] + 1; });
      });
      if (realKids > 0) isLead[id] = true;
      subtree[id] = sub;
      desc[id] = dmap;
      count[id] = sub.length;
      return sub;
    }
    (ot.roots || []).forEach(function (r) { walk(r, []); });
    (ot.unplaced || []).concat(ot.unreachable || []).forEach(function (id) {
      if (listed[id]) return;
      listed[id] = true;
      order.push(id);
      subtree[id] = [id];
      desc[id] = {};
      count[id] = 1;
      var chain = [], seen = {}, cur = parentOf[id];
      seen[id] = true;
      while (cur && !seen[cur]) { seen[cur] = true; chain.push(cur); cur = parentOf[cur]; }
      ancestors[id] = chain;
    });
    return { order: order, listed: listed, isLead: isLead, subtree: subtree, desc: desc, ancestors: ancestors, count: count };
  }
  // Computes covered state from active group toggles ({ leadId: true }):
  // - personBy[id]: outermost active group covering id (lead's own "본인" included)
  // - groupBy[leadId]: outermost strict-ancestor active group covering leadId's group toggle
  // - topGroups: active leads whose group toggle is not covered by a higher active group
  function pmCover(idx, groups, headToOrg) {
    var G = groups || {}, h2o = headToOrg || {}, personBy = {}, groupBy = {}, topGroups = [];
    function isGrp(id) { return !!(idx.isLead[id] || h2o[id]); }
    idx.order.forEach(function (id) {
      var anc = idx.ancestors[id] || [], up = '';
      for (var i = anc.length - 1; i >= 0; i--) {
        if (G[anc[i]] && isGrp(anc[i])) { up = anc[i]; break; }
      }
      if (up) {
        personBy[id] = up;
        if (isGrp(id)) groupBy[id] = up;
      } else if (G[id] && isGrp(id)) {
        personBy[id] = id;
        topGroups.push(id);
      }
    });
    return { personBy: personBy, groupBy: groupBy, topGroups: topGroups };
  }
  // Returns live orgs with no live head, sorted by name then id, filtered by optional query.
  function pmVacantOrgs(oi, q, onlySelected) {
    if (!oi || !oi.live || onlySelected) return [];
    var qq = String(q || '').trim().toLowerCase();
    var h2o = oi.headToOrg || {};
    return oi.live.filter(function (o) {
      if (!o || o.removed) return false;
      if (o.head && h2o[o.head] && h2o[o.head].id === o.id) return false;
      if (qq && (String(o.name || '') + ' ' + String(o.id || '')).toLowerCase().indexOf(qq) < 0) return false;
      return true;
    }).sort(function (a, b) {
      var an = String(a.name || ''), bn = String(b.name || '');
      return an !== bn ? an.localeCompare(bn) : (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
    });
  }
  // Reads the item's server-projected global CC exclusion set (ItemView.CCExcluded,
  // matching wstracker state_cc.go:49-70). Honors either an array or boolean map.
  function pmCcExcluded(it) {
    var out = {}, orig = {};
    if (!it) return out;
    (Array.isArray(it.cc) ? it.cc : []).forEach(function (id) { orig[id] = true; });
    if (it.ccExcluded) {
      if (Array.isArray(it.ccExcluded)) {
        it.ccExcluded.forEach(function (id) { if (id && !orig[id]) out[id] = true; });
      } else {
        Object.keys(it.ccExcluded).forEach(function (id) { if (it.ccExcluded[id] && !orig[id]) out[id] = true; });
      }
    }
    return out;
  }
  // Derives initial CC picker picks and checked org groups from server per-source CC state.
  // Live headed orgs registered in it.orgCC start checked in groups; ONLY members with a
  // personal CC source start in picks. Members CC'd solely via org sources (including
  // moved-out members or deleted/vacant orgs) are never auto-picked as personal.
  function pmCcInit(idx, it, headToOrg) {
    var origCc = (it && Array.isArray(it.cc)) ? it.cc.slice() : [];
    var origOrgCc = (it && Array.isArray(it.orgCC)) ? it.orgCC.map(function (reg) {
      if (typeof reg === 'string') return reg;
      return reg ? { org: reg.org, added: Array.isArray(reg.added) ? reg.added.slice() : [] } : reg;
    }) : [];
    var rawSources = (it && it.ccSources) || {}, ccSources = {};
    Object.keys(rawSources).forEach(function (id) {
      var s = rawSources[id];
      if (s) ccSources[id] = { personal: !!s.personal, orgs: Array.isArray(s.orgs) ? s.orgs.slice() : [] };
    });
    var ccExcluded = pmCcExcluded(it);
    var h2o = headToOrg || {};
    var origOrgSet = {}, origOrgByHead = {}, origPersonal = {}, groups = {}, picks = {};
    origOrgCc.forEach(function (reg) {
      var oid = typeof reg === 'string' ? reg : (reg && reg.org);
      if (oid) origOrgSet[oid] = true;
    });
    idx.order.forEach(function (id) {
      var o = h2o[id];
      if (o && o.id && origOrgSet[o.id]) {
        groups[id] = true;
        origOrgByHead[id] = o.id;
      }
    });
    var hasSources = Object.keys(ccSources).length > 0;
    origCc.forEach(function (id) {
      if (!idx.listed[id]) return;
      var src = hasSources ? ccSources[id] : null;
      var personal = src ? !!src.personal : !hasSources;
      if (personal) {
        picks[id] = true;
        origPersonal[id] = true;
      }
    });
    return {
      origCc: origCc, origOrgCc: origOrgCc, ccSources: ccSources, ccExcluded: ccExcluded,
      origOrgByHead: origOrgByHead, origPersonal: origPersonal, picks: picks, unpicks: {}, groups: groups
    };
  }
  // Evaluates CC picker state from per-source CC state (personal vs org sources vs global
  // exclusion, matching wstracker state_cc.go:49-70, 113-119).
  // - Org heads emit item.cc_org / item.uncc_org without touching members' personal provenance.
  // - Globally excluded members are never covered by any org (existing or newly selected) and
  //   stay personally re-addable via item.cc.
  // - Plain leads (no org) emit personal item.cc for every listed subtree member lacking a
  //   personal source (including members currently CC'd only via an org).
  function pmCcEval(idx, origCc, picks, groups, headToOrg, orgCtx) {
    var P = picks || {}, U = (orgCtx && orgCtx.unpicks) || {}, G = groups || {}, h2o = headToOrg || {}, orig = {};
    (origCc || []).forEach(function (id) { orig[id] = true; });
    var origOrgSet = {}, origToggleOrgByHead = {};
    ((orgCtx && orgCtx.origOrgCc) || []).forEach(function (entry) {
      var oid = typeof entry === 'string' ? entry : (entry && entry.org);
      if (oid) origOrgSet[oid] = true;
    });
    idx.order.forEach(function (id) {
      var o = h2o[id];
      if (o && o.id && origOrgSet[o.id]) origToggleOrgByHead[id] = o.id;
    });
    var excluded = {};
    var rawExcl = orgCtx && orgCtx.ccExcluded;
    if (rawExcl) {
      if (Array.isArray(rawExcl)) {
        rawExcl.forEach(function (id) { if (id && !orig[id]) excluded[id] = true; });
      } else {
        Object.keys(rawExcl).forEach(function (id) { if (rawExcl[id] && !orig[id]) excluded[id] = true; });
      }
    }
    // Any live member inside an already-registered live org's subtree who is absent from
    // origCc was excluded on the server (fallback when event history is omitted).
    Object.keys(origToggleOrgByHead).forEach(function (hid) {
      (idx.subtree[hid] || [hid]).forEach(function (mid) {
        if (!orig[mid]) excluded[mid] = true;
      });
    });
    var rawCov = pmCover(idx, G, h2o);
    var cov = { personBy: {}, groupBy: rawCov.groupBy, topGroups: rawCov.topGroups };
    idx.order.forEach(function (id) {
      var gid = rawCov.personBy[id];
      if (!gid) return;
      var isOrgGrp = !!(h2o[gid] && h2o[gid].id);
      if (isOrgGrp && excluded[id]) return;
      cov.personBy[id] = gid;
    });
    var addedOrgs = [], addedOrgSet = {}, removedOrgs = [], removedOrgSet = {};
    cov.topGroups.forEach(function (gid) {
      var o = h2o[gid];
      if (o && o.id && !origOrgSet[o.id] && !addedOrgSet[o.id]) {
        addedOrgSet[o.id] = true;
        addedOrgs.push({ head: gid, org: o.id, name: o.name, n: idx.count[gid] || 1 });
      }
    });
    idx.order.forEach(function (id) {
      var oid = origToggleOrgByHead[id];
      if (oid && !G[id] && !removedOrgSet[oid]) {
        removedOrgSet[oid] = true;
        removedOrgs.push({ head: id, org: oid, name: h2o[id].name, n: idx.count[id] || 1 });
      }
    });
    var srcs = (orgCtx && orgCtx.ccSources) || null;
    var hasSources = !!(srcs && Object.keys(srcs).length > 0);
    var effective = {}, retained = {}, added = [], removed = [], ccMembers = [], unccMembers = [];
    var grpChips = [], addChips = [], rmOrgChips = [], rmChips = [], effectiveCount = 0;
    cov.topGroups.forEach(function (gid) {
      var o = h2o[gid];
      if (o && o.id) grpChips.push({ t: 'g', id: gid, org: o.id, name: o.name, n: idx.count[gid] || 1, wasOrig: !!origOrgSet[o.id] });
      else grpChips.push({ t: 'g', id: gid, n: idx.count[gid] || 1 });
    });
    removedOrgs.forEach(function (r) {
      rmOrgChips.push({ t: 'rmg', id: r.head, org: r.org, name: r.name, n: r.n });
    });
    idx.order.forEach(function (id) {
      var on = !!P[id], unpicked = !!U[id], covBy = cov.personBy[id] || '', covered = !!covBy;
      var covOrg = covBy ? h2o[covBy] : null;
      var coveredByOrg = !!(covOrg && covOrg.id);
      var coveredByPlainLead = !!(covered && !coveredByOrg);
      var was = !!orig[id];
      var src = hasSources ? srcs[id] : null;
      var hadPersonal = was && (src ? !!src.personal : !hasSources);
      var hasSurvivingOrg = !!(was && src && Array.isArray(src.orgs) && src.orgs.some(function (oid) {
        return !removedOrgSet[oid];
      }));
      var retainedByOrg = hasSurvivingOrg && !unpicked;
      var eff = on || covered || retainedByOrg;
      var wantsPersonal = (on && !coveredByOrg) || coveredByPlainLead;
      var shouldUncc = !eff && (hadPersonal || (unpicked && hasSurvivingOrg));
      if (eff) { effective[id] = true; effectiveCount++; }
      if (retainedByOrg) retained[id] = true;
      if (eff && !was) added.push(id);
      if (!eff && was) removed.push(id);
      if (wantsPersonal && !hadPersonal) ccMembers.push(id);
      if (shouldUncc) unccMembers.push(id);
      if ((on || retainedByOrg) && !covered) addChips.push({ t: 'p', id: id, wasOrig: was });
      if (shouldUncc) rmChips.push({ t: 'rm', id: id });
    });
    var eventCount = removedOrgs.length + addedOrgs.length + ccMembers.length + unccMembers.length;
    return {
      cov: cov,
      effective: effective,
      retained: retained,
      excluded: excluded,
      added: added,
      removed: removed,
      addedOrgs: addedOrgs,
      removedOrgs: removedOrgs,
      ccMembers: ccMembers,
      unccMembers: unccMembers,
      chips: grpChips.concat(addChips, rmOrgChips, rmChips),
      dirty: eventCount > 0,
      eventCount: eventCount,
      effectiveCount: effectiveCount
    };
  }
  // Builds atomic item.uncc_org / item.cc_org / item.cc / item.uncc event batch for CC picker apply.
  function pmCcEvents(itemId, idx, origCc, picks, groups, headToOrg, orgCtx) {
    var ev = pmCcEval(idx, origCc, picks, groups, headToOrg, orgCtx), out = [];
    ev.removedOrgs.forEach(function (r) { out.push(['item.uncc_org', { item: itemId, org: r.org }]); });
    ev.addedOrgs.forEach(function (a) { out.push(['item.cc_org', { item: itemId, org: a.org }]); });
    ev.ccMembers.forEach(function (id) { out.push(['item.cc', { item: itemId, member: id }]); });
    ev.unccMembers.forEach(function (id) { out.push(['item.uncc', { item: itemId, member: id }]); });
    return out;
  }
  // Maps each lead (including removed leads still referenced in live members' leads[])
  // to its live direct followers, matching wstracker state.go:children().
  function pmRawChildren(members) {
    var M = members || {}, c = {};
    Object.keys(M).forEach(function (id) {
      var m = M[id];
      if (!m || m.removed) return;
      (m.leads || []).forEach(function (l) {
        if (!l) return;
        (c[l] = c[l] || []).push(id);
      });
    });
    return c;
  }
  // Whether `target` is strictly below `from` within maxDepth hops in the server's reach
  // graph (state.go:reach), following live members' leads[] even when `from` is removed.
  function pmReaches(rawChildren, from, target, maxDepth) {
    if (!rawChildren || !from || !target || from === target) return false;
    var lim = (maxDepth != null && maxDepth !== 0) ? maxDepth : Infinity;
    var seen = {}, frontier = [from];
    seen[from] = true;
    for (var depth = 1; depth <= lim && frontier.length; depth++) {
      var next = [];
      for (var i = 0; i < frontier.length; i++) {
        var kids = rawChildren[frontier[i]] || [];
        for (var j = 0; j < kids.length; j++) {
          var k = kids[j];
          if (k === target) return true;
          if (!seen[k]) { seen[k] = true; next.push(k); }
        }
      }
      frontier = next;
    }
    return false;
  }
  // Whether existing live rule y covers proposed whole-subtree rule {root, include_root: true} (no levels).
  // Matches wstracker/check.go:510-519 & state.go:589-629,780-797: overlap is judged from the
  // assign-time root (assignRoot || root) over live members' raw leads[] (even if assignRoot is removed).
  function pmRuleCovers(idx, y, root, members) {
    if (!y || (y.levels != null && y.levels !== 0)) return false;
    var yRoot = y.assignRoot || y.root;
    if (!yRoot) return false;
    if (yRoot === root) return !!(y.includeRoot || y.include_root);
    if (members) return pmReaches(pmRawChildren(members), yRoot, root, null);
    return !!(idx.desc[yRoot] && idx.desc[yRoot][root] > 0);
  }
  // Whether any live rule of viewer on itemId already covers {root, include_root: true}.
  function pmRuleCovered(idx, rules, itemId, viewer, root, members) {
    var list = Array.isArray(rules) ? rules : Object.keys(rules || {}).map(function (k) { return rules[k]; });
    var rawC = members ? pmRawChildren(members) : null;
    return list.some(function (y) {
      if (!y || y.ended || y.item !== itemId || y.by !== viewer || y.state !== 'live') return false;
      if (y.levels != null && y.levels !== 0) return false;
      var yRoot = y.assignRoot || y.root;
      if (!yRoot) return false;
      if (yRoot === root) return !!(y.includeRoot || y.include_root);
      return rawC ? pmReaches(rawC, yRoot, root, null) : !!(idx.desc[yRoot] && idx.desc[yRoot][root] > 0);
    });
  }
  // Whether a live rule currently covers memberId per wstracker state.go:coveredBy (uses live
  // org head for org rules, and follows live members' raw leads[] even when non-org root is removed).
  function pmLiveRuleCoversMember(ru, memberId, oi, members, rawC) {
    if (!ru || ru.ended || ru.state !== 'live' || !memberId) return false;
    var M = members || {}, root = ru.root || '';
    if (ru.org && oi) {
      var o = oi.byId && oi.byId[ru.org];
      if (!o || o.removed || !o.head || (members && (!M[o.head] || M[o.head].removed))) return false;
      root = o.head;
    }
    if (!root) return false;
    if (memberId === root) return !!(ru.includeRoot && (!members || (M[root] && !M[root].removed)));
    return pmReaches(rawC || pmRawChildren(M), root, memberId, ru.levels != null && ru.levels !== 0 ? ru.levels : null);
  }
  // Pure completion class for a single assign target, matching complClass/asgClass.
  function pmComplClass(o, viewer, reach) {
    var id = o.t === 'r' ? o.root : o.id;
    return (o.t === 'r' && id === viewer) || !!(reach && reach[id]) ? 'assigner' : 'assignee';
  }
  function pmAsgClass(o, compl, viewer, reach) {
    return pmComplClass(o, viewer, reach) === 'assigner' ? 'assigner' : (compl || 'assignee');
  }
  // Collects open org assign rules on it mapped by each live org's current head.
  // Decision 20: only the rule's author (ru.by === viewer, non-hidden item) may uncheck it.
  function pmAssignOrgInit(idx, it, rules, headToOrg, viewer) {
    var origOrgAssign = {}, groups = {};
    if (!it || !rules) return { origOrgAssign: origOrgAssign, groups: groups };
    var h2o = headToOrg || {};
    var rlist = Array.isArray(rules) ? rules : Object.keys(rules).map(function (k) { return rules[k]; });
    var byOrg = {};
    rlist.forEach(function (ru) {
      if (!ru || ru.ended || !ru.org || ru.item !== it.id) return;
      (byOrg[ru.org] = byOrg[ru.org] || []).push(ru);
    });
    idx.order.forEach(function (id) {
      var o = h2o[id];
      if (!o || !o.id || !byOrg[o.id] || !byOrg[o.id].length) return;
      var allR = byOrg[o.id].slice().sort(function (a, b) {
        var ta = a.ts || '', tb = b.ts || '';
        return ta !== tb ? (ta < tb ? -1 : 1) : (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
      });
      var removable = !it.hidden ? allR.filter(function (ru) { return ru.by === viewer; }) : [];
      var unremovable = allR.filter(function (ru) { return !!it.hidden || ru.by !== viewer; });
      var canRemove = removable.length > 0 && unremovable.length === 0;
      origOrgAssign[id] = {
        org: o.id, name: o.name, rules: allR, removable: removable, unremovable: unremovable,
        canRemove: canRemove, pending: allR.every(function (ru) { return ru.state === 'pending'; })
      };
      if (canRemove) groups[id] = true;
    });
    return { origOrgAssign: origOrgAssign, groups: groups };
  }
  // Computes current locked people and locked groups in assign/retarget mode, accounting for
  // rules being removed in the same batch (retarget rule or unchecked removable org rules).
  // A viewer-authored removable org rule stays unlocked even when a broader plain rule
  // covers it, since check.go:1307-1323 lets the author item.unassign {rule}.
  function pmAssignLocks(idx, it, rules, assignments, orgs, members, viewer, headToOrg, origOrgAssign, groups, retarget, norule) {
    var h2o = headToOrg || {}, origO = origOrgAssign || {}, G = groups || {};
    var skipSet = {};
    if (retarget && retarget.rule) skipSet[retarget.rule] = true;
    var activeRemOwner = {};
    Object.keys(origO).forEach(function (hid) {
      var info = origO[hid];
      if (!info || !info.canRemove) return;
      if (!G[hid]) {
        info.removable.forEach(function (ru) { skipSet[ru.id] = true; });
      } else {
        info.removable.forEach(function (ru) { activeRemOwner[ru.id] = hid; });
      }
    });
    var lockedP = pmRetargetLockedPeople(it, rules, assignments, orgs, members, skipSet);
    var lockedOrder = [];
    idx.order.forEach(function (id) { if (lockedP[id]) lockedOrder.push(id); });
    var lockedG = {};
    if (!norule && it) {
      var rlist = Array.isArray(rules) ? rules : Object.keys(rules || {}).map(function (k) { return rules[k]; });
      var keptRules = rlist.filter(function (ru) { return ru && !skipSet[ru.id]; });
      idx.order.forEach(function (id) {
        if (!(idx.isLead[id] || h2o[id])) return;
        var info = origO[id];
        if (info && !info.canRemove) { lockedG[id] = true; return; }
        if (info && info.canRemove) return;
        var ancSet = {};
        ancSet[id] = true;
        (idx.ancestors[id] || []).forEach(function (a) { ancSet[a] = true; });
        var checkRules = keptRules.filter(function (ru) {
          var own = activeRemOwner[ru.id];
          return !(own && ancSet[own]);
        });
        if (pmRuleCovered(idx, checkRules, it.id, viewer, id, members)) lockedG[id] = true;
      });
    }
    return { lockedP: lockedP, lockedOrder: lockedOrder, lockedG: lockedG };
  }
  // Evaluates assign picker state.
  // - visCov uses all unlocked active groups (live + pending) for the tree's covered display.
  // - payCov uses ONLY live active groups (root === viewer or in reach, or live existing org rules),
  //   so picks/sub-groups under a pending group remain in payload and keep their own chips.
  function pmAssignEval(idx, opts) {
    opts = opts || {};
    var viewer = opts.viewer || '', reach = opts.reach || {};
    var lockedP = opts.lockedPeople || {}, lockedG = opts.lockedGroups || {};
    var P = opts.picks || {}, G = opts.groups || {};
    var norule = !!opts.norule, single = !!opts.single, compl = opts.compl || null;
    var h2o = opts.headToOrg || {}, origO = opts.origOrgAssign || {};
    function isLive(id) { return id === viewer || !!reach[id]; }
    var activeG = {}, liveG = {};
    if (!norule) {
      idx.order.forEach(function (id) {
        if ((idx.isLead[id] || h2o[id]) && G[id] && !lockedG[id]) {
          activeG[id] = true;
          var oinfo = origO[id];
          if (oinfo && oinfo.canRemove ? !oinfo.pending : isLive(id)) liveG[id] = true;
        }
      });
    }
    var visCov = pmCover(idx, activeG, h2o);
    var payCov = pmCover(idx, liveG, h2o);
    var targets = [], removedRules = [], remSeen = {}, origOrgChips = [], rmOrgChips = [];
    idx.order.forEach(function (id) {
      var oinfo = !norule ? origO[id] : null;
      if (oinfo && oinfo.canRemove) {
        if (!G[id]) {
          oinfo.removable.forEach(function (ru) {
            if (ru && ru.id && !remSeen[ru.id]) {
              remSeen[ru.id] = true;
              removedRules.push(ru);
            }
          });
          rmOrgChips.push({ t: 'rmg', id: id, org: oinfo.org, name: oinfo.name, n: idx.count[id] || 1 });
        } else if (activeG[id] && !payCov.groupBy[id]) {
          origOrgChips.push({ t: 'og', id: id, org: oinfo.org, name: oinfo.name, n: idx.count[id] || 1, pend: !!oinfo.pending });
        }
      } else if (activeG[id] && !payCov.groupBy[id]) {
        var org = h2o[id];
        var tr = { t: 'r', root: id, include_root: true, levels: null, pend: !isLive(id), n: idx.count[id] || 1 };
        if (org && org.id) { tr.org = org.id; tr.orgName = org.name; }
        targets.push(tr);
      }
      if (P[id] && !lockedP[id] && !payCov.personBy[id]) {
        targets.push({ t: 'p', id: id, pend: !isLive(id) });
      }
    });
    if (single && targets.length > 1) targets = [targets[0]];
    var below = targets.some(function (o) { return pmComplClass(o, viewer, reach) === 'assigner'; });
    var cseen = {}, ckeys = [];
    targets.forEach(function (o) {
      var c = pmAsgClass(o, compl, viewer, reach);
      if (!cseen[c]) { cseen[c] = true; ckeys.push(c); }
    });
    var mode = ckeys.length > 1 ? 'mixed' : ckeys[0] || compl || null;
    var targetChips = targets.map(function (o) {
      if (o.t === 'r') {
        var ch = { t: 'g', id: o.root, n: o.n, pend: o.pend };
        if (o.org) { ch.org = o.org; ch.name = o.orgName; }
        return ch;
      }
      return { t: 'p', id: o.id, pend: o.pend };
    });
    return {
      visCov: visCov, payCov: payCov, targets: targets, removedRules: removedRules,
      chips: origOrgChips.concat(targetChips, rmOrgChips),
      below: below, mode: mode, dirty: targets.length > 0 || removedRules.length > 0
    };
  }
  // Builds atomic item.unassign (first, Decision 20) + item.assign event batch from pmAssignEval,
  // attaching org ids to org-headed rules and grouping targets by completion class.
  function pmAssignEvents(itemId, targets, compl, viewer, reach, headToOrg, removedRules) {
    var h2o = headToOrg || {}, out = [];
    (removedRules || []).forEach(function (ru) {
      if (!ru || !ru.id) return;
      var p = { item: itemId, rule: ru.id };
      var rt = ru.assignRoot || ru.root;
      if (rt) p.root = rt;
      out.push(['item.unassign', p]);
    });
    var groups = [], by = {};
    (targets || []).forEach(function (o) {
      var c = pmAsgClass(o, compl, viewer, reach);
      if (!by[c]) groups.push(by[c] = { c: c, sel: [] });
      by[c].sel.push(o);
    });
    groups.forEach(function (g) {
      var people = g.sel.filter(function (o) { return o.t === 'p'; }).map(function (o) { return o.id; });
      var rules = g.sel.filter(function (o) { return o.t === 'r'; }).map(function (o) {
        var r = { root: o.root };
        if (o.include_root) r.include_root = true;
        var orgId = o.org || (h2o[o.root] && h2o[o.root].id);
        if (orgId) r.org = orgId;
        else if (o.levels != null) r.levels = o.levels;
        return r;
      });
      out.push(['item.assign', { item: itemId, targets: people.concat(rules), completion: g.c }]);
    });
    return out;
  }
  // Builds atomic retarget batch for replacing an org assign rule (Decision 11 & 8):
  // emits item.unassign first, then item.assign with org-linked rules for org heads,
  // plain lead rules for non-org leads, and personal member targets unchanged.
  function pmRetargetAssignEvents(itemId, retarget, targets, compl, viewer, reach, headToOrg) {
    var rem = retarget && retarget.rule ? [{ id: retarget.rule, assignRoot: retarget.root, root: retarget.root }] : [];
    return pmAssignEvents(itemId, targets, compl, viewer, reach, headToOrg, rem);
  }
  // Builds atomic retarget batch for replacing an org CC registration (Decision 11 & 8):
  // emits item.uncc_org first, then item.cc_org for org heads, expanded item.cc snapshots for
  // non-org leads, and item.cc for individual picks. Never emits personal item.uncc.
  function pmRetargetCcEvents(itemId, retarget, idx, picks, groups, headToOrg, ccExcluded) {
    var h2o = headToOrg || {}, P = picks || {}, G = groups || {}, excl = ccExcluded || {};
    var out = [['item.uncc_org', { item: itemId, org: retarget.org }]];
    var rawCov = pmCover(idx, G, h2o), sentMember = {}, sentOrg = {};
    var covPersonBy = {};
    idx.order.forEach(function (id) {
      var gid = rawCov.personBy[id];
      if (!gid) return;
      var isOrgGrp = !!(h2o[gid] && h2o[gid].id);
      if (isOrgGrp && excl[id]) return;
      covPersonBy[id] = gid;
    });
    rawCov.topGroups.forEach(function (gid) {
      var org = h2o[gid];
      if (org && org.id) {
        if (!sentOrg[org.id]) {
          sentOrg[org.id] = true;
          out.push(['item.cc_org', { item: itemId, org: org.id }]);
        }
      } else {
        (idx.subtree[gid] || [gid]).forEach(function (mid) {
          if (!sentMember[mid]) {
            sentMember[mid] = true;
            out.push(['item.cc', { item: itemId, member: mid }]);
          }
        });
      }
    });
    idx.order.forEach(function (id) {
      if (P[id] && !covPersonBy[id] && !sentMember[id]) {
        sentMember[id] = true;
        out.push(['item.cc', { item: itemId, member: id }]);
      }
    });
    return out;
  }
