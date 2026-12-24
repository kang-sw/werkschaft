  // --- telemetry readouts: built with the host groups, then only patched in place
  // (text and widths), so a hover, a drag or a tooltip survives every sample.
  function lkHostById(id) {
    return lk.view && lk.view.hosts && lk.view.hosts.filter(function (x) { return x.id === id; })[0] || null;
  }
  function lkHostM(id, host) {
    var m = lk.metrics;
    if (!m) return null;
    var h = host !== undefined ? host : lkHostById(id);
    return h && h.aliases && window.WsLockPool ? window.WsLockPool.poolMetric(h, m.hosts || {}) || (id === "local" && m.local) || null : m.hosts && m.hosts[id] || (id === "local" && m.local) || null;
  }
  function lkConnDetailText(d) {
    var reason = d.message || lkT(d.status === "connecting" ? "js.lk.tele.connecting" : d.status === "error" ? "js.lk.tele.error" : "js.lk.tele.unavailable");
    return d.alias ? d.alias + ": " + reason : reason;
  }
  function lkHostConn(h) {
    if (!window.WsLockPool || !window.WsLockPool.poolConnection) {
      // A source build without the generated pool module still shows wake status.
      return { state: h.retired ? "retired" : h.status === "connected" || h.status === "online" ? h.status : "disconnected", details: [] };
    }
    return window.WsLockPool.poolConnection(h, lk.metrics && lk.metrics.hosts || null);
  }
  function lkConnPatch(el, h) {
    if (!el || !h) return;
    var conn = lkHostConn(h), key = LK_CONN_KEY[conn.state];
    var label = key ? lkT(key) : "";
    var detail = conn.details.map(lkConnDetailText).join(" · ");
    lkSetText(el, label);
    if (el.title !== detail) el.title = detail;
    lkAttr(el, "aria-label", detail ? (label ? label + " · " + detail : detail) : label);
    lkAttr(el, "data-state", conn.state || "");
  }
  function lkMetricsPatch() {
    var E = lk.E;
    if (!E) return;
    if (lkCollectedMetrics !== lk.metrics) { lkSeriesCollect(); lkCollectedMetrics = lk.metrics; }
    E.hosts.querySelectorAll(".lk-host-group").forEach(function (g) {
      var id = g.getAttribute("data-host"), h = lkHostById(id), hm = lkHostM(id, h);
      lkConnPatch(g.querySelector(".lk-host-connection"), h);
      g.querySelector(".lk-host-graph-row").hidden = !hm;
      lkTeleHost(g.querySelector(".lk-host-tele"), hm || { status: "unavailable" });
      lkGraphPatch(g);
      g.querySelectorAll(".lk-slot-m").forEach(function (el) { lkTeleSlot(el, hm); });
    });
  }
  function lkMChip(parent, k, label) {
    var c = parent.appendChild(lkEl("span", "lk-m lk-m-" + k));
    c.setAttribute("data-m", k);
    c.appendChild(lkEl("em", null, label));
    c.appendChild(lkEl("b", "lk-m-v"));
    return c;
  }
  function lkMBar(c) { c.appendChild(lkEl("i", "lk-m-bar")).appendChild(lkEl("u")); }
  function lkMBarSet(c, pct) {
    var w = Math.max(0, Math.min(100, pct)).toFixed(0) + "%", u = c.querySelector(".lk-m-bar > u");
    if (u && u.style.width !== w) u.style.width = w;
  }
  function lkTeleHostBuild(el, kind) {
    el.textContent = "";
    el.setAttribute("data-kind", kind);
    if (kind === "ok") {
      var cpu = lkMChip(el, "cpu", lkT("js.lk.tele.cpu")), mem = lkMChip(el, "mem", lkT("js.lk.tele.mem"));
      lkMBar(cpu);
      mem.insertBefore(lkEl("span", "lk-m-sub"), mem.querySelector(".lk-m-bar") || null);
      lkMBar(mem);
      lkMChip(el, "io", lkT("js.lk.tele.io"));
      var x = el.appendChild(lkEl("span", "lk-m-ext"));
      x.hidden = true;
    } else if (kind === "connecting") {
      el.appendChild(lkEl("i", "lk-m-pulse"));
      el.appendChild(lkEl("span", "lk-m-state", lkT("js.lk.tele.connecting")));
    } else {
      el.appendChild(lkEl("span", "lk-m-na", "—"));
    }
  }
  // Host header strip: ok → CPU / RAM / Disk IO; connecting → pulsing dot;
  // unavailable / error → a muted dash whose tooltip carries the reason.
  function lkTeleHost(el, hm) {
    if (!el) return;
    if (!hm) { if (!el.hidden) el.hidden = true; return; }
    if (el.hidden) el.hidden = false;
    var st = hm.status || "ok", kind = st === "ok" ? "ok" : st === "connecting" ? "connecting" : "na", tip;
    if (el.getAttribute("data-kind") !== kind) lkTeleHostBuild(el, kind);
    if (kind === "connecting") tip = lkT("js.lk.tele.connecting.tip");
    else if (kind === "na") {
      tip = hm.error || hm.unavailable_reason || lkT(st === "error" ? "js.lk.tele.error" : "js.lk.tele.unavailable");
      lkAttr(el, "data-state", st);
    } else {
      var cpuP = lkNum(hm.cpu_pct), memP = lkMemPct(hm), cc = el.querySelector(".lk-m-cpu"), mc = el.querySelector(".lk-m-mem"), ic = el.querySelector(".lk-m-io");
      lkSetText(cc.querySelector(".lk-m-v"), cpuP == null ? "—" : lkPctTxt(cpuP));
      lkAttr(cc, "data-tone", cpuP == null ? "" : lkTone(cpuP));
      lkMBarSet(cc, cpuP || 0);
      lkSetText(mc.querySelector(".lk-m-v"), memP == null ? "—" : lkPctTxt(memP));
      lkSetText(mc.querySelector(".lk-m-sub"), lkMemPair(hm.mem_used_bytes, hm.mem_total_bytes));
      lkAttr(mc, "data-tone", memP == null ? "" : lkTone(memP));
      lkMBarSet(mc, memP || 0);
      var dis = hm.disk_unavailable_reason;
      lkSetText(ic.querySelector(".lk-m-v"), dis ? "—" : lkIoPair(hm.disk_read_bps, hm.disk_write_bps));
      var ex = hm.external_active && hm.external_active.length || 0, xe = el.querySelector(".lk-m-ext");
      if (xe.hidden !== !ex) xe.hidden = !ex;
      if (ex) { lkSetText(xe, lkT("js.lk.tele.external.count", ex)); xe.title = lkT("js.lk.tele.external.count.tip", ex); }
      tip = lkMemTip(hm) + " (" + (memP == null ? "—" : memP.toFixed(1) + "%") + ") · " + lkT("js.lk.tele.disk", dis || lkIoPair(hm.disk_read_bps, hm.disk_write_bps)) + (hm.sampled_at ? " · " + lkT("js.lk.tele.sampled", String(hm.sampled_at).replace(/^.*T/, "").replace(/Z$/, "")) : "");
    }
    if (el.title !== tip) el.title = tip;
  }
  var LK_REASON = { access_denied: "js.lk.tele.restricted", job_breakaway: "js.lk.tele.breakaway" };
  function lkReasonTip(r) {
    if (r === "access_denied") return lkT("js.lk.tele.restricted.tip");
    if (r === "job_breakaway") return lkT("js.lk.tele.breakaway.tip");
    return r;
  }
  function lkSlotMetric(hm, key, lane, idx) {
    var s = hm && hm.slots;
    return s && (s[key] || (lane && idx != null ? s[lane + "#" + idx] : null)) || null;
  }
  function lkIsExt(hm, sm, it, key) {
    if (sm && sm.external || it && it.external) return true;
    return !!(hm && hm.external_active || []).some(function (e) {
      return typeof e === "string" ? e === key : !!e && (e.slot === key || e.key === key || (it && e.attempt_id === it.attempt_id));
    });
  }
  function lkTeleSlotBuild(el) {
    el.textContent = "";
    el.appendChild(lkEl("span", "lk-sm-ext", lkT("js.lk.tele.external"))).hidden = true;
    el.appendChild(lkEl("span", "lk-sm lk-sm-cpu")).hidden = true;
    el.appendChild(lkEl("span", "lk-sm lk-sm-mem")).hidden = true;
    el.appendChild(lkEl("span", "lk-sm lk-sm-io")).hidden = true;
    el.appendChild(lkEl("span", "lk-sm lk-sm-p")).hidden = true;
    el.appendChild(lkEl("span", "lk-sm-na")).hidden = true;
  }
  // Per active slot: `28% · 2.0G · 10M/s` + `6p`; degraded → a dash badge;
  // externally started remote lock → EXT. An idle slot has no element at all.
  function lkTeleSlot(el, hm) {
    var key = el.getAttribute("data-slot"), sm = lkSlotMetric(hm, key, el.getAttribute("data-lane"), el.getAttribute("data-slot-index")), it = lkFind(el.getAttribute("data-lk-item"));
    if (!el.firstChild) lkTeleSlotBuild(el);
    var q = function (c) { return el.querySelector("." + c); }, ext = lkIsExt(hm, sm, it && it.it, key), reason = sm && (sm.unavailable_reason || (sm.breakaway ? "job_breakaway" : ""));
    var show = function (n, on) { if (n.hidden !== !on) n.hidden = !on; };
    show(q("lk-sm-ext"), ext);
    q("lk-sm-ext").title = lkT("js.lk.tele.external.tip");
    var cpu = q("lk-sm-cpu"), mem = q("lk-sm-mem"), io = q("lk-sm-io"), pr = q("lk-sm-p"), na = q("lk-sm-na");
    if (!sm) { [cpu, mem, io, pr, na].forEach(function (n) { show(n, false); }); show(el, ext); el.title = ""; return; }
    show(el, true);
    if (reason) {
      [cpu, mem, io, pr].forEach(function (n) { show(n, false); });
      show(na, true);
      var rr = LK_REASON[reason];
      lkSetText(na, "— " + (rr ? lkT(rr) : ""));
      var tip = lkReasonTip(reason);
      if (el.title !== tip) el.title = tip;
      return;
    }
    show(na, false);
    var c = lkNum(sm.cpu_pct);
    lkSetText(cpu, c == null ? "—" : lkPctTxt(c));
    lkAttr(cpu, "data-tone", c == null ? "" : lkTone(c));
    lkSetText(mem, lkSlotMem(sm.mem_bytes));
    lkSetText(io, lkRateShort((sm.io_read_bps || 0) + (sm.io_write_bps || 0)));
    lkSetText(pr, lkT("js.lk.tele.procs", sm.procs || 0));
    [cpu, mem, io].forEach(function (n) { show(n, true); });
    show(pr, !!sm.procs);
    var tip2 = lkT("js.lk.tele.slot.tip", c == null ? "—" : c.toFixed(1) + "%", ((sm.mem_bytes || 0) / LK_GIB).toFixed(2), lkIoPair(sm.io_read_bps, sm.io_write_bps), sm.procs || 0);
    if (el.title !== tip2) el.title = tip2;
  }
  // --- end telemetry readouts

  function lkGraphBuild(g, h, b, ticks, nowPct) {
    var row = g.appendChild(lkEl("div", "lk-host-graph-row"));
    row.appendChild(lkEl("div", "lk-host-tele"));
    var track = row.appendChild(lkEl("div", "lk-host-graph-track"));
    track._lkView = b;
    ticks.forEach(function (t) { track.appendChild(lkEl("div", "lk-gridline")).style.left = t.pct + "%"; });
    if (nowPct >= 0 && nowPct <= 100) track.appendChild(lkEl("div", "lk-now-line")).style.left = nowPct + "%";
    var svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("viewBox", "0 0 1000 100"); svg.setAttribute("preserveAspectRatio", "none"); svg.setAttribute("aria-hidden", "true");
    track.appendChild(svg);
    var gradientId = "lk-cpu-fill-" + String(h.id).replace(/[^a-zA-Z0-9_-]/g, "_");
    var defs = document.createElementNS(svg.namespaceURI, "defs"), gradient = document.createElementNS(svg.namespaceURI, "linearGradient");
    gradient.setAttribute("id", gradientId); gradient.setAttribute("x2", "0"); gradient.setAttribute("y2", "1");
    ["0", "1"].forEach(function (offset) { var stop = document.createElementNS(svg.namespaceURI, "stop"); stop.setAttribute("offset", offset); stop.setAttribute("stop-color", "var(--lk-cpu)"); stop.setAttribute("stop-opacity", offset === "0" ? ".2" : ".02"); gradient.appendChild(stop); });
    defs.appendChild(gradient); svg.appendChild(defs);
    ["area", "cpu", "mem", "io"].forEach(function (k) {
      var path = document.createElementNS(svg.namespaceURI, "path");
      path.setAttribute("class", "lk-graph-" + k); if (k === "area") path.style.fill = "url(#" + gradientId + ")"; svg.appendChild(path);
    });
    if (h.domain === "remote") track.appendChild(lkEl("span", "lk-graph-note", lkT("js.lk.tele.jobs.only")));
    var cross = track.appendChild(lkEl("div", "lk-graph-cross")), tip = track.appendChild(lkEl("div", "lk-graph-tip"));
    cross.hidden = tip.hidden = true;
    track.addEventListener("pointermove", function (e) {
      var rect = track.getBoundingClientRect(), frac = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
      var ts = b.viewStart + frac * b.total, nearest = lkSeriesHover(lkSeries[h.id] || [], ts);
      cross.hidden = tip.hidden = false; cross.style.left = frac * 100 + "%";
      lkSetText(tip, lkClock(ts, true) + " · " + (nearest ? lkT("js.lk.tele.hover", nearest.cpu_pct.toFixed(1), nearest.mem_pct == null ? "—" : nearest.mem_pct.toFixed(1), lkIoPair(nearest.disk_read_bps, nearest.disk_write_bps)) : lkT("js.lk.tele.disconnected")));
    });
    track.addEventListener("pointerleave", function () { cross.hidden = tip.hidden = true; });
  }
  function lkGraphPatch(g) {
    var track = g.querySelector(".lk-host-graph-track");
    if (!track) return;
    var b = track._lkView, series = lkSeriesWindow(lkSeries[g.getAttribute("data-host")] || [], b, lk.tw || 1000);
    var maxIO = 50 * LK_MIB;
    series.forEach(function (p) { if (p && p.ts >= b.viewStart && p.ts <= b.viewEnd) maxIO = Math.max(maxIO, p.io); });
    maxIO = Math.ceil(maxIO / (50 * LK_MIB)) * 50 * LK_MIB;
    ["area", "cpu", "mem", "io"].forEach(function (k) {
      lkAttr(track.querySelector(".lk-graph-" + k), "d", lkSeriesPath(series, k === "mem" ? "mem_pct" : k === "io" ? "io" : "cpu_pct", b, k === "io" ? maxIO : 100, k === "area", true));
    });
  }

  function lkHostGroup(v, h, b, ticks, nowPct) {
    var act = v.active.filter(function (a) { return (h.aliases || [h.id]).indexOf(a.host_id) >= 0; }), hist = v.history.filter(function (x) { return (h.aliases || [h.id]).indexOf(x.host_id) >= 0 && !lkIsQueueOnlyHistory(x); });
    var queued = lkHostQueued(v, h.id), oldest = lkOldest(queued), wait = lkHMS(oldest ? lkSec(b.now - oldest) : 0);
    var gone = !!h.retired, g = lkEl("section", "lk-host-group" + (gone ? " is-retired" : "")), hd = g.appendChild(lkEl("div", "lk-host-hd"));
    g.setAttribute("aria-label", h.name);
    g.setAttribute("data-host", h.id);
    var identified = typeof h.queue_id === "string" && h.queue_id.trim();
    if (identified) g.setAttribute("data-queue-id", h.queue_id);
    if (gone) g.setAttribute("data-retired", "true");
    hd.appendChild(lkEl("span", "lk-host-dot"));
    var head = hd.appendChild(lkEl("div", "lk-host-headmain"));
    head.appendChild(hd.firstChild);
    head.appendChild(lkEl("strong", "lk-host-name", h.shared ? lkT("js.lk.pool.shared") : h.name));
    head.appendChild(lkEl("span", "lk-host-domain" + (h.domain === "remote" ? " remote" : ""), lkT(h.domain === "remote" ? "js.lk.remote" : "js.lk.local")));
    head.appendChild(lkEl("span", "lk-host-stat" + (queued.length ? " has-q" : ""), lkT("js.lk.host.stat", act.length)));
    var noteKey = "js.lk.pool.unverified";
    if (gone) noteKey = "js.lk.retired.host";
    else if (identified) {
      var live = h.queue_verified_live === true || (!h.shared && h.domain === "local");
      noteKey = live ? (h.shared ? "js.lk.pool.verified.shared" : "js.lk.pool.verified") : "js.lk.pool.cached";
    }
    var note = head.appendChild(lkEl("span", "lk-host-note", lkT(noteKey)));
    // Identity evidence must remain visible when narrow layouts hide secondary notes.
    if (!gone) note.style.display = "inline";
    head.appendChild(lkEl("span", "lk-host-connection"));
    if (h.shared) {
      var names = hd.appendChild(lkEl("div", "lk-host-names"));
      h.profile_names.forEach(function (name, i) { if (i) names.appendChild(lkEl("span", "lk-host-join", "+")); names.appendChild(lkEl("strong", null, name)); });
    }
    // The graph row stays (hidden while the host has no telemetry) so the
    // metrics patch finds it on every group.
    lkGraphBuild(g, h, b, ticks, nowPct);
    var col = g.appendChild(lkEl("div", "lk-host-body")).appendChild(lkEl("div", "lk-slots-col"));
    var fold = lkRetiredFold(h, hist), rows = (h.slots || []).filter(function (sl) {
      return !fold.keys[sl.key] && (sl.capacity_known === true || act.some(function (a) { return a.slot === sl.key; }) || hist.some(function (x) { return x.slot === sl.key; }));
    });
    if (h.capacity_known !== true && !gone) {
      var unknown = col.appendChild(lkEl("div", "lk-slot-unknown"));
      unknown.appendChild(lkEl("div", "lk-slot-label lk-capacity-unknown", lkT("js.lk.slot.unverified")));
      unknown.appendChild(lkEl("div", "lk-unknown-context", lkT("js.lk.slot.state.unverified")));
    }
    var caps = lkLaneCounts(rows);
    var idle = window.WsLockPool && window.WsLockPool.idleElasticKeys
      ? window.WsLockPool.idleElasticKeys(h, act, hist, b) : new Set();
    if (idle.size) lk.elasticKeys[h.id] = idle;
    lkSlotRows(col, idle.size ? rows.filter(function (sl) { return !idle.has(sl.key); }) : rows,
      false, caps, act, hist, h, b, ticks, nowPct);
    if (idle.size) lkElasticFoldRow(col, h, rows.filter(function (sl) { return idle.has(sl.key); }), b, ticks, nowPct);
    if (fold.n) lkRetiredFoldRow(col, h, fold, act, hist, b, ticks, nowPct);
    // A retired host holds and queues nothing, so it has no queue badge.
    if (gone) return g;
    var qb = head.appendChild(lkBtn("lk-host-qbadge", queued.length ? lkT("js.lk.qb", h.name, queued.length, wait) : lkT("js.lk.qb.empty", h.name)));
    qb.setAttribute("data-host-qbadge", h.id);
    qb.setAttribute("data-empty", String(!queued.length));
    qb.setAttribute("aria-haspopup", "dialog");
    qb.setAttribute("aria-expanded", String(lk.qHost === h.id));
    qb.appendChild(lkSvg(LK_ICO.clock)).setAttribute("class", "lk-qb-ico");
    qb.appendChild(lkEl("sup", "lk-qb-sup", String(queued.length)));
    lkLiveWait(qb.appendChild(lkEl("span", "lk-qb-wait")), oldest);
    qb.appendChild(lkSvg(LK_ICO.chev)).setAttribute("class", "lk-qb-chev");
    qb.addEventListener("click", function (e) { e.stopPropagation(); if (lk.qHost === h.id) lkQClose(); else { lk.qHost = h.id; lkQRender(qb); } });
    return g;
  }
  // The button and its empty group stay in place on toggle. Eligible rows
  // have no visible bars, so expanding needs neither a history scan nor a redraw.
  function lkElasticFoldRow(col, h, rows, b, ticks, nowPct) {
    var text = lkT("js.lk.elastic.fold", rows.length);
    var button = col.appendChild(lkBtn("lk-elastic-fold", text));
    button.setAttribute("data-lk-elastic-fold", h.id);
    var label = button.appendChild(lkEl("span", "lk-retired-lbl"));
    label.appendChild(lkSvg(LK_ICO.chev)).setAttribute("class", "lk-retired-chev");
    label.appendChild(lkEl("span", "lk-retired-txt", text));
    var box = col.appendChild(lkEl("div", "lk-elastic-rows"));
    box.id = "lk-elastic-" + encodeURIComponent(h.id);
    box.setAttribute("role", "group");
    box.setAttribute("aria-label", text);
    button.setAttribute("aria-controls", box.id);
    function show(open) {
      button.setAttribute("aria-expanded", String(open));
      box.hidden = !open;
      if (open) lkSlotRows(box, rows, false, null, [], [], h, b, ticks, nowPct);
      else box.textContent = "";
    }
    button.addEventListener("click", function () {
      if (lk.elasticFolds[h.id]) delete lk.elasticFolds[h.id]; else lk.elasticFolds[h.id] = true;
      show(!!lk.elasticFolds[h.id]);
      button.focus({ preventScroll: true });
    });
    show(!!lk.elasticFolds[h.id]);
  }
  // The default-collapsed fold of a host's retired rows: a button spanning the
  // label column and the track, then (expanded only) the rows themselves,
  // built like the active rows. Collapsed, no retired row is in the DOM.
  function lkRetiredFoldRow(col, h, fold, act, hist, b, ticks, nowPct) {
    var open = !!lk.folds[h.id], rid = "lk-retired-" + String(h.id).replace(/[^a-zA-Z0-9_-]/g, "_"), text = lkT("js.lk.retired.fold", fold.n, fold.m);
    var fb = col.appendChild(lkBtn("lk-retired-fold", ""));
    fb.setAttribute("data-host", h.id);
    fb.setAttribute("aria-expanded", String(open));
    fb.setAttribute("aria-controls", rid);
    fb.title = text;
    var lbl = fb.appendChild(lkEl("span", "lk-retired-lbl"));
    lbl.appendChild(lkSvg(LK_ICO.chev)).setAttribute("class", "lk-retired-chev");
    lbl.appendChild(lkEl("span", "lk-retired-txt", text));
    fb.appendChild(lkEl("span", "lk-retired-band"));
    var box = col.appendChild(lkEl("div", "lk-retired-rows"));
    box.id = rid;
    box.setAttribute("role", "group");
    box.setAttribute("aria-label", text);
    box.hidden = !open;
    fb.addEventListener("click", function () {
      if (lk.folds[h.id]) delete lk.folds[h.id]; else lk.folds[h.id] = true;
      lkRenderTimeline();
      var again = lk.E && lk.E.hosts.querySelector(lkOrigin(".lk-retired-fold", "data-host", h.id));
      if (again) again.focus();
    });
    if (open) lkSlotRows(box, (h.slots || []).filter(function (sl) { return fold.keys[sl.key]; }), true, null, act, hist, h, b, ticks, nowPct);
  }
  // Only the main section shows capacity. Count all current rows before
  // folding so the lane head keeps its declared base and maximum.
  function lkSlotRows(col, rows, retired, caps, act, hist, h, b, ticks, nowPct) {
    var prevLane = null, lanePos = 0;
    rows.forEach(function (sl) {
      var lane = sl.lane || sl.key || "", multi = (sl.capacity || 1) > 1, wide = multi || lkIsOutOfRange(sl);
      var isHead = lane !== prevLane, isBreak = isHead && prevLane !== null;
      lanePos = isHead ? 0 : lanePos + 1;
      prevLane = lane;
      var isAlt = (lanePos % 2) === 1;
      var running = retired ? [] : act.filter(function (a) { return a.slot === sl.key; }), lead = running[0];
      var exclCover = !lead && wide && !retired ? act.filter(function (a) { return lkExclCovers(a, sl); })[0] : null;
      var rowCls = "lk-slot-row" + (lead ? " has-active" : "") + (multi ? " is-multi" : "") + (isHead ? " is-lane-head" : " is-lane-cont") + (isBreak ? " is-lane-break" : "") + (isAlt ? " is-lane-alt" : "") + (exclCover ? " is-excl-held" : "") + (retired ? " is-retired" : "");
      var row = col.appendChild(lkEl("div", rowCls));
      row.setAttribute("data-slot", sl.key);
      if (retired) row.setAttribute("data-retired", "true");
      row.setAttribute("data-lane", lane);
      row.setAttribute("data-lane-tone", String(lkLaneTone(lane)));
      if (wide) {
        row.setAttribute("data-capacity", String(sl.capacity || 1));
        if (sl.slot_index != null) row.setAttribute("data-slot-index", String(sl.slot_index));
      }
      var y = row.appendChild(lkEl("div", "lk-slot-label")), top = y.appendChild(lkEl("div", "lk-slot-top"));
      var dotCls = "lk-slot-dot" + (lead ? (lead.suspected || lead.state === "fencing" ? " suspect" : " busy") : exclCover ? " excl" : "");
      top.appendChild(lkEl("span", dotCls));
      var nameEl = top.appendChild(lkEl("span", "lk-slot-name")), slotLbl = lkSlotLabel(sl);
      if (isHead) {
        var sep = slotLbl.indexOf(" · #");
        if (sep > 0) {
          nameEl.appendChild(lkEl("span", "lk-lane-pill", slotLbl.slice(0, sep)));
          nameEl.appendChild(lkEl("span", "lk-slot-idx", slotLbl.slice(sep)));
        } else {
          nameEl.appendChild(lkEl("span", "lk-lane-pill", slotLbl));
        }
      } else {
        nameEl.textContent = slotLbl;
      }
      if (lkIsElasticSlot(sl)) top.appendChild(lkEl("span", "lk-badge is-elastic", lkT("js.lk.badge.elastic"))).setAttribute("data-lk-badge", "elastic");
      var leadFb = lead ? lkFallbackText(lead) : "";
      if (leadFb) {
        var rfb = top.appendChild(lkEl("span", "lk-badge is-fallback", leadFb));
        rfb.setAttribute("data-lk-badge", "fallback");
        rfb.setAttribute("data-requested-lane", lkFallbackLane(lead));
        rfb.title = leadFb;
      }
      var sub = top.appendChild(lkEl("span", "lk-slot-sub", retired ? lkT("js.lk.retired.slot") : lead ? lkStatusText("active", lead) : exclCover ? lkT("js.lk.slot.excl") : lkT(sl.capacity_known === true ? "js.lk.slot.idle" : "js.lk.slot.state.unverified")));
      if (multi && isHead && caps && sl.capacity_known === true) y.appendChild(lkEl("div", "lk-slot-capline")).appendChild(lkEl("span", "lk-slot-cap", lkSlotCapText(sl, null, caps[sl.lane || sl.key])));
      if (lead) {
        var sm = y.appendChild(lkEl("div", "lk-slot-m"));
        sm.hidden = true;
        sm.setAttribute("data-slot", sl.key);
        sm.setAttribute("data-lk-item", lead.attempt_id);
        if (sl.lane) sm.setAttribute("data-lane", sl.lane);
        if (sl.slot_index != null) sm.setAttribute("data-slot-index", String(sl.slot_index));
      }
      var tr = row.appendChild(lkEl("div", "lk-slot-track"));
      if (nowPct >= 0 && nowPct < 100) tr.appendChild(lkEl("div", "lk-future-zone")).style.left = nowPct.toFixed(2) + "%";
      ticks.forEach(function (t) {
        if (t.start || t.end || nowPct >= 0 && nowPct <= 100 && Math.abs(t.pct - nowPct) < 2) return;
        tr.appendChild(lkEl("div", "lk-gridline" + (t.future ? " is-future" : ""))).style.left = t.pct.toFixed(3) + "%";
      });
      if (nowPct >= 0 && nowPct <= 100.5) tr.appendChild(lkEl("div", "lk-now-line")).style.left = Math.min(100, nowPct).toFixed(2) + "%";
      hist.forEach(function (x) {
        if (x.slot === sl.key) lkHistBar(tr, x, h, b);
        else if (wide && lkExclCovers(x, sl)) lkExclSpan(tr, "history", x, h, b);
      });
      running.forEach(function (a) { lkRunBar(tr, a, h, b); });
      if (exclCover) lkExclSpan(tr, "active", exclCover, h, b);
    });
  }

  function lkBarEvents(bar, kind, it, h) {
    bar.setAttribute("data-lk-id", it.attempt_id);
    bar.setAttribute("aria-controls", "lk-detail");
    bar.setAttribute("aria-expanded", String(lk.det && lk.sel === it.attempt_id));
    bar.setAttribute("aria-label", (bar.getAttribute("aria-label") || "") + " · " + lkT("js.lk.profile.requested") + ": " + (it.profile || lkT("js.lk.local")) + " · " + (it.call_reason || lkItemSub(it)));
    bar.addEventListener("focus", function () {
      if (lk.suppressTip) return;
      var r = bar.getBoundingClientRect(); lkTipShow({ clientX: r.left, clientY: r.top }, kind, it, h);
      bar.setAttribute("aria-describedby", "lk-tip");
    });
    bar.addEventListener("blur", lkTipHide);
    bar.addEventListener("mouseenter", function (e) { lkTipShow(e, kind, it, h); });
    bar.addEventListener("mousemove", lkTipMove);
    bar.addEventListener("mouseleave", lkTipHide);
    bar.addEventListener("click", function () { lkSelect(it.attempt_id, lkOrigin(".lk-bar", "data-lk-id", it.attempt_id)); });
  }
  // The selector that finds a control again after the timeline re-renders.
  function lkOrigin(sel, attr, val) { return sel + "[" + attr + '="' + String(val).replace(/["\\]/g, "\\$&") + '"]'; }
