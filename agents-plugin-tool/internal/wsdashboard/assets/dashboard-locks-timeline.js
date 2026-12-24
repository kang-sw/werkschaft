  // --- lk view pure helpers
  var LK_LANE_TONES = 6;
  var LK_LANE_FIXED = { "default": 0, parallel: 1, lite: 2 };
  // Deterministic cross-host lane tone: well-known lanes pin to 0..2; any other
  // canonical (trimmed, ASCII-lowercased per wslock.NormalizeLane) lane hashes
  // via FNV-1a 32-bit into 3..LK_LANE_TONES-1. Empty/missing lane resolves to 0.
  function lkLaneTone(lane) {
    var k = String(lane == null ? "" : lane).trim().toLowerCase();
    if (!k) return 0;
    if (Object.prototype.hasOwnProperty.call(LK_LANE_FIXED, k)) return LK_LANE_FIXED[k];
    var h = 2166136261;
    for (var i = 0; i < k.length; i++) {
      h ^= k.charCodeAt(i);
      h = Math.imul(h, 16777619);
    }
    return 3 + ((h >>> 0) % (LK_LANE_TONES - 3));
  }
  function lkIsOutOfRange(sl) {
    return !!(sl && sl.slot_index != null && Number(sl.slot_index) >= (Number(sl.capacity) || 1));
  }
  function lkIsTimeout(it) { return !!(it && it.outcome === "timeout"); }
  function lkIsQueueOnlyHistory(it) {
    return !!(it &&
      (it.outcome === "cancelled" || (typeof it.enqueued_at === "number" && it.enqueued_at > 0)) &&
      typeof it.lane === "string" && it.lane.length > 0 && it.slot === it.lane &&
      !(typeof it.started_at === "number" && it.started_at > 0) &&
      it.slot_index == null &&
      (!Array.isArray(it.slots) || it.slots.length === 0));
  }
  function lkHasCompletedWait(it) {
    return !!(it &&
      typeof it.enqueued_at === "number" && isFinite(it.enqueued_at) && it.enqueued_at > 0 &&
      typeof it.finished_at === "number" && isFinite(it.finished_at) && it.finished_at >= it.enqueued_at);
  }
  function lkSlotLabel(sl) {
    if (sl && sl.slot_index != null && ((sl.capacity || 1) > 1 || lkIsOutOfRange(sl))) return (sl.lane || sl.key) + " · #" + sl.slot_index;
    return sl ? sl.key : "";
  }
  function lkItemPlace(it, hostName) {
    if (!it) return hostName || "";
    var lane = it.lane || it.slot || "";
    if ((it.capacity || 1) > 1) {
      if (it.exclusive && it.slots && it.slots.length > 1) return hostName + " · " + lane + " · #" + it.slots[0] + "–#" + it.slots[it.slots.length - 1];
      if (it.slot_index != null) return hostName + " · " + lane + " · #" + it.slot_index;
    }
    if (!it.exclusive && lkIsOutOfRange(it)) return hostName + " · " + lane + " · #" + it.slot_index;
    return hostName + " · " + (it.slot || lane);
  }
  function lkExclCovers(it, sl) {
    if (!it || !it.exclusive || !sl || sl.slot_index == null) return false;
    if ((sl.capacity || 1) <= 1 && !lkIsOutOfRange(sl)) return false;
    if (it.lane !== sl.lane || it.slot === sl.key) return false;
    return !it.slots || !it.slots.length || it.slots.indexOf(sl.slot_index) >= 0;
  }
  function lkInspExit(it, t) {
    var tr = t || lkT;
    if (lkIsTimeout(it)) {
      var tmoText = it.exit_code == null || it.exit_code === 124 ? tr("js.lk.exit124") : "exit " + it.exit_code + (it.signal ? " · " + it.signal : "");
      return { text: tmoText, cls: "lk-exit-chip is-124" };
    }
    var code = it && it.exit_code != null ? it.exit_code : "-";
    var text = "exit " + code + (it && it.signal ? " · " + it.signal : "");
    var cls = it && it.exit_code === 0 ? "is-ok" : "is-fail";
    return { text: text, cls: "lk-exit-chip " + cls };
  }
  // Worker identity: collapsed bars, pills, queue rows, and tooltips are labeled
  // by the worker path stem, never the command. A pooled worktree
  // (.../.ws-worktrees/<repo>/<wt-stem>[/<subdir>]) yields <wt-stem>, anything
  // else its last segment (a generic subdir such as src yields its parent).
  var LK_GENERIC_DIRS = { src: 1, internal: 1, cmd: 1, pkg: 1, lib: 1, bin: 1, build: 1, dist: 1, out: 1, scripts: 1, test: 1, tests: 1, docs: 1 };
  function lkCwdContext(cwd) {
    var parts = String(cwd || "").replace(/\\/g, "/").replace(/\/+$/, "").split("/").filter(Boolean), r = { stem: "", repo: "", subdir: "" }, i;
    if (!parts.length) return r;
    for (i = 0; i < parts.length; i++) if (parts[i].toLowerCase() === ".ws-worktrees") break;
    if (i < parts.length - 1) {
      var two = i + 2 < parts.length;
      r.stem = parts[two ? i + 2 : i + 1];
      r.repo = two ? parts[i + 1] : "";
      r.subdir = parts.slice(i + 3).join("/");
      return r;
    }
    var last = parts.length - 1;
    if (last > 0 && LK_GENERIC_DIRS[parts[last].toLowerCase()]) {
      r.stem = parts[last - 1];
      r.subdir = parts[last];
    } else r.stem = parts[last];
    return r;
  }
  function lkCwdStem(cwd) { return lkCwdContext(cwd).stem; }
  function lkItemStem(it, t) {
    if (!it) return "";
    var s = lkCwdStem(it.cwd), tr = t || (typeof lkT === "function" ? lkT : function (k) { return k; });
    return s || it.session_address || (it.external ? tr("js.lk.external") : it.owner || it.lane || "");
  }
  // Session Rail identity from the backend's session_path:
  // <root_dir> / <branch> / <lead_label> / <subagent>...; empty segments drop out.
  function lkBranchLabel(it) {
    var sp = it && it.session_path;
    return sp ? String(sp.branch || (sp.detached ? lkCwdContext(it.cwd).stem || sp.worktree || "" : "")) : "";
  }
  function lkSessionSegs(it) {
    var sp = it && it.session_path, out = [];
    if (!sp) return out;
    [sp.root_dir, lkBranchLabel(it), sp.lead_label].forEach(function (s) { if (s) out.push(String(s)); });
    return out;
  }
  function lkSubagents(it) {
    var sp = it && it.session_path;
    return sp && sp.subagents ? sp.subagents.filter(Boolean).map(String) : [];
  }
  // Compact surfaces: up to the lead label; without session_path (external
  // holders, evicted history, older payloads) the worker path stem.
  function lkSessionLeadLabel(it, t) {
    var segs = lkSessionSegs(it);
    return segs.length ? segs.join(" / ") : lkItemStem(it, t);
  }
  // Hover and inspector: the whole recursive hierarchy.
  function lkSessionFullChain(it, t) {
    var segs = lkSessionSegs(it).concat(lkSubagents(it));
    return segs.length ? segs.join(" / ") : lkItemStem(it, t);
  }
  // The session hierarchy as one row per level (root, branch, lead, then each
  // subagent one level deeper); empty fields drop out. Without a session_path
  // (external holders, evicted history, older payloads) one row carries the
  // worker stem / owner. No row ever joins levels with a separator.
  function lkSessionTree(it, t) {
    var sp = it && it.session_path, rows = [], root = sp && (sp.root_dir || sp.root_name);
    if (root) rows.push({ kind: "root", depth: 0, text: String(root) });
    if (lkBranchLabel(it)) rows.push({ kind: "branch", depth: 0, text: lkBranchLabel(it) });
    if (sp && sp.lead_label) rows.push({ kind: "lead", depth: 0, text: String(sp.lead_label) });
    lkSubagents(it).forEach(function (s, i) { rows.push({ kind: "sub", depth: i + 1, text: s }); });
    if (!rows.length) {
      var stem = lkItemStem(it, t);
      if (stem) rows.push({ kind: "lead", depth: 0, text: stem });
    }
    return rows;
  }
  // Compact bar labels: the lead first (it always survives), then the subagent
  // count, then branch and root, which the CSS reveals only on wider bars.
  function lkBarParts(it, t) {
    var sp = it && it.session_path, root = sp && (sp.root_dir || sp.root_name);
    return {
      lead: (sp && sp.lead_label) || lkItemStem(it, t),
      subN: lkSubagents(it).length,
      branch: lkBranchLabel(it),
      root: root ? String(root) : ""
    };
  }
  // The muted secondary line: session first, then repo/subdir, then lane/owner
  // only when nothing else says where the work runs. Never a command. With a
  // session_path the identity line already carries root/branch/lead, so only
  // what it does not say remains: the worktree stem, subdir, and subagent count.
  function lkItemSub(it, t) {
    if (!it) return "";
    var c = lkCwdContext(it.cwd), out = [];
    if (lkSessionSegs(it).length) {
      var chain = lkSessionSegs(it).concat(lkSubagents(it)), n = lkSubagents(it).length;
      if (c.stem && chain.indexOf(c.stem) < 0) out.push(c.stem);
      if (c.subdir) out.push(c.subdir);
      if (n) out.push("+" + n);
      return out.join(" · ");
    }
    var stem = lkItemStem(it, t);
    if (it.session_address && it.session_address !== stem) out.push(it.session_address);
    if (c.repo && c.repo !== stem) out.push(c.repo);
    if (c.subdir) out.push(c.subdir);
    if (!out.length) [it.lane, it.owner].forEach(function (x) { if (x && x !== stem && !out.length) out.push(x); });
    return out.join(" · ");
  }
  // The inspector shows the command without a noisy `bash -c` wrapper; the
  // exact it.command stays in the title tooltip and the click-to-copy text.
  var LK_SHELL_WRAP = /^\s*(?:"[^"]*?(?:bash|zsh|sh)(?:\.exe)?"|(?:[A-Za-z]:[\\/][^"&|;]*?[\\/]|[^\s"]*[\\/])?(?:bash|zsh|sh)(?:\.exe)?)\s+(?:-[A-Za-z]+\s+)*-[A-Za-z]*c\s+/i;
  function lkCmdDisplay(cmd) {
    var s = String(cmd || ""), m = LK_SHELL_WRAP.exec(s), q;
    if (!m) return s;
    s = s.slice(m[0].length).trim();
    q = s.charAt(0);
    if ((q === '"' || q === "'") && s.length > 1 && s.charAt(s.length - 1) === q && s.slice(1, -1).indexOf(q) < 0) s = s.slice(1, -1);
    return s || String(cmd);
  }
  // The worktree cell shows the last two path segments; the title carries the whole path.
  function lkShortPath(p) {
    var s = String(p || ""), parts = s.replace(/\\/g, "/").replace(/\/+$/, "").split("/").filter(Boolean);
    return parts.length > 2 ? "…/" + parts.slice(-2).join("/") : s;
  }
  // Only a dashboard-launched holder owns a session page to open.
  function lkCanJump(it) { return !!(it && it.owner && !it.external); }
  // The retired (history-only) rows of a host and the history runs recorded on
  // them: n rows, m runs (entries whose slot is a retired row key), keys the
  // set of retired row keys. Every row of a retired host is retired.
  function lkRetiredFold(h, hist) {
    var keys = Object.create(null), n = 0, m = 0;
    ((h && h.slots) || []).forEach(function (sl) {
      if (sl && (sl.retired || h.retired) && !keys[sl.key]) { keys[sl.key] = true; n++; }
    });
    if (n) (hist || []).forEach(function (x) { if (x && keys[x.slot] && (!x.host_id || x.host_id === h.id)) m++; });
    return { n: n, m: m, keys: keys };
  }
  // Rows per lane (lane, or the key of a lane-less row): what a lane head's
  // capacity label counts once the retired rows are set aside.
  function lkLaneCounts(rows) {
    var c = Object.create(null);
    (rows || []).forEach(function (sl) { var k = sl.lane || sl.key; c[k] = (c[k] || 0) + 1; });
    return c;
  }
  // --- lk elastic helpers
  // count, when given, replaces the (history-expanded) capacity: the lane head
  // counts only its non-retired rows.
  function lkSlotCapText(sl, t, count) {
    var tr = t || (typeof lkT === "function" ? lkT : function (k) { return k; });
    var cap = count != null ? Number(count) || 0 : Number(sl && sl.capacity) || 0;
    var base = Number(sl && sl.base_capacity) || 0;
    if (base > 0 && base < cap) return tr("js.lk.slot.cap_elastic", base, cap);
    return tr("js.lk.slot.cap", cap);
  }
  // A row is elastic when its index lies beyond the lane's base capacity.
  function lkIsElasticSlot(sl) {
    var base = Number(sl && sl.base_capacity) || 0;
    return base > 0 && sl.slot_index != null && Number(sl.slot_index) >= base;
  }
  function lkIsElasticTier(it) {
    return !!(it && it.tier === "elastic");
  }
  // --- end lk elastic helpers
  // --- end lk view pure helpers

  // The vertical session tree (tooltip and inspector): one icon-prefixed row
  // per level, each subagent a caret deeper.
  function lkTreeEl(it, cls) {
    var box = lkEl("div", "lk-tree" + (cls ? " " + cls : ""));
    lkSessionTree(it).forEach(function (r) {
      var row = box.appendChild(lkEl("div", "lk-tree-row is-" + r.kind));
      if (r.depth) row.style.paddingLeft = "calc(10px + " + r.depth * 12 + "px)";
      row.appendChild(lkSvg(LK_ICO[LK_KIND_ICO[r.kind]])).setAttribute("class", "lk-tree-ico");
      row.appendChild(lkEl("span", "lk-tree-txt", r.text));
    });
    return box;
  }
  // The compact bar label; CSS container queries on the bar decide how much shows.
  function lkBarLabel(it, cls) {
    var p = lkBarParts(it), box = lkEl("span", cls);
    box.appendChild(lkEl("span", "lk-bp-lead", p.lead));
    if (p.subN) box.appendChild(lkEl("span", "lk-bp-sub", "↳" + p.subN));
    [["branch", p.branch], ["root", p.root]].forEach(function (c) {
      if (!c[1]) return;
      var x = box.appendChild(lkEl("span", "lk-bp-ctx is-" + c[0]));
      x.appendChild(lkSvg(LK_ICO[LK_KIND_ICO[c[0]]])).setAttribute("class", "lk-bp-ico");
      x.appendChild(lkEl("span", "lk-bp-txt", c[1]));
    });
    return box;
  }

  function lkAppendBadges(parent, it, compact) {
    var added = 0;
    if (!it) return 0;
    if (it.priority === "user") {
      var ub = parent.appendChild(lkEl("span", "lk-badge is-user", lkT("js.lk.prio.user")));
      ub.setAttribute("data-lk-badge", "user");
      added++;
    }
    if (it.exclusive) {
      var eb = parent.appendChild(lkEl("span", "lk-badge is-excl", lkT("js.lk.exclusive")));
      eb.setAttribute("data-lk-badge", "exclusive");
      added++;
    }
    if (!compact && it.job_breakaway) {
      var bb = parent.appendChild(lkEl("span", "lk-badge is-breakaway", lkT("js.lk.breakaway")));
      bb.setAttribute("data-lk-badge", "breakaway");
      added++;
    }
    // Compact bars stay clean: the elastic marker lives on the slot label
    // (lkIsElasticSlot). Tooltip/detail keep the tier for inspection.
    if (!compact && lkIsElasticTier(it)) {
      var elb = parent.appendChild(lkEl("span", "lk-badge is-elastic", lkT("js.lk.badge.elastic")));
      elb.setAttribute("data-lk-badge", "elastic");
      added++;
    }
    var fbText = lkFallbackText(it);
    if (fbText) {
      var fbb = parent.appendChild(lkEl("span", "lk-badge is-fallback", fbText));
      fbb.setAttribute("data-lk-badge", "fallback");
      fbb.setAttribute("data-requested-lane", lkFallbackLane(it));
      fbb.title = fbText;
      added++;
    }
    return added;
  }
  // --- end lk badges

  function lkExclSpan(tr, kind, it, h, b) {
    var left, width;
    if (kind === "active") {
      var started = it.started_at || it.seen_at || b.now;
      if (b.now < b.viewStart || started > b.trackEnd) return;
      var g = lkRunGeom(started, b);
      left = g.left;
      width = g.width;
    } else {
      var start = it.started_at || it.enqueued_at || it.finished_at, hg = lkSpanGeom(start, it.finished_at || start, b, lk.tw);
      if (!hg) return;
      left = hg.left;
      width = hg.width;
    }
    var span = tr.appendChild(lkBtn("lk-excl-span is-" + kind + (lk.sel === it.attempt_id ? " is-selected" : "") + (lkMatch(lk.filter, lk.q, kind, it, h.name) ? "" : " is-dimmed")));
    span.style.left = left.toFixed(3) + "%";
    span.style.width = width.toFixed(3) + "%";
    span.setAttribute("data-lk-excl-for", it.attempt_id);
    span.setAttribute("aria-label", h.name + " " + (it.lane || it.slot) + " " + lkT("js.lk.slot.excl"));
    span.appendChild(lkEl("span", "lk-excl-lbl", lkT("js.lk.exclusive")));
    span.addEventListener("mouseenter", function (e) { lkTipShow(e, kind, it, h); });
    span.addEventListener("mousemove", lkTipMove);
    span.addEventListener("mouseleave", lkTipHide);
    span.addEventListener("click", function () { lkSelect(it.attempt_id, lkOrigin(".lk-excl-span", "data-lk-excl-for", it.attempt_id)); });
  }

  function lkHistBar(tr, x, h, b) {
    var start = x.started_at || x.enqueued_at || x.finished_at, g = lkSpanGeom(start, x.finished_at || start, b, lk.tw);
    if (!g) return;
    var width = g.width, narrow = lk.tw > 0 && width / 100 * lk.tw < 44;
    var bar = tr.appendChild(lkBtn("lk-bar is-hist out-" + (x.outcome || "fail") + (narrow ? " is-narrow" : "") + (lk.sel === x.attempt_id ? " is-selected" : "") + (lkMatch(lk.filter, lk.q, "history", x, h.name) ? "" : " is-dimmed")));
    bar.style.left = g.left.toFixed(3) + "%";
    bar.style.width = width.toFixed(3) + "%";
    var stem = lkSessionLeadLabel(x), hFb = lkFallbackText(x);
    bar.setAttribute("aria-label", h.name + " " + x.slot + (hFb ? " " + hFb : "") + " " + stem + " " + lkStatusText("history", x));
    if (lkIsTimeout(x)) bar.appendChild(lkEl("span", "lk-bar-124", "124"));
    lkAppendBadges(bar, x, true);
    bar.appendChild(lkBarLabel(x, "lk-bar-lbl"));
    if (width >= 3.6) bar.appendChild(lkEl("span", "lk-bar-dur", lkDur(x.duration_ms)));
    lkBarEvents(bar, "history", x, h);
  }
  function lkRunBar(tr, a, h, b) {
    var started = a.started_at || a.seen_at || b.now;
    if (b.now < b.viewStart || started > b.trackEnd) return;
    var g = lkRunGeom(started, b), st = lkStatusCls("active", a);
    var bar = tr.appendChild(lkBtn("lk-bar is-running st-" + st + (a.exclusive ? " is-excl" : "") + (g.clipped ? " is-clipped-left" : "") + (g.tail ? "" : " is-no-tail") + (lk.sel === a.attempt_id ? " is-selected" : "") + (lkMatch(lk.filter, lk.q, "active", a, h.name) ? "" : " is-dimmed")));
    bar.style.left = g.left.toFixed(3) + "%";
    bar.style.width = g.width.toFixed(3) + "%";
    var aFb = lkFallbackText(a);
    bar.setAttribute("aria-label", h.name + " " + a.slot + (aFb ? " " + aFb : "") + " " + lkStatusText("active", a) + " " + lkSessionLeadLabel(a));
    var solid = bar.appendChild(lkEl("div", "lk-run-solid-bg")), cap = a.timeout_sec || 0;
    solid.style.width = g.split.toFixed(3) + "%";
    var fill = solid.appendChild(lkEl("div", "lk-run-prog")).appendChild(lkEl("div", "lk-run-prog-fill"));
    lkLive(fill, started, cap, "prog");
    if (g.tail) {
      bar.appendChild(lkEl("div", "lk-run-seam")).style.left = g.split.toFixed(3) + "%";
      bar.appendChild(lkEl("div", "lk-run-tail-bg")).style.left = g.split.toFixed(3) + "%";
    }
    var c = bar.appendChild(lkEl("div", "lk-run-content"));
    c.style.maxWidth = (g.tail ? Math.max(g.width, 99.5 - g.left) / g.width * 100 : 100).toFixed(2) + "%";
    var top = c.appendChild(lkEl("div", "lk-run-top"));
    top.appendChild(lkEl("i", "lk-run-dot"));
    top.appendChild(lkBarLabel(a, "lk-run-addr"));
    lkAppendBadges(top, a, true);
    var meta = c.appendChild(lkEl("div", "lk-run-meta")), sub = a.call_reason || lkItemSub(a);
    if (sub) meta.appendChild(lkEl("span", "lk-run-sub" + (a.call_reason ? " is-reason" : " is-fallback"), sub));
    lkLive(meta.appendChild(lkEl("span", "lk-run-time")), started, cap, "time");
    lkBarEvents(bar, "active", a, h);
  }
  // Live nodes carry their clock; lkPatch rewrites them each second.
  function lkLive(e, started, cap, kind) {
    e.setAttribute("data-lk-run", String(started));
    e.setAttribute("data-lk-cap", String(cap || 0));
    e.setAttribute("data-lk-kind", kind);
    lkPatchRun(e, Date.now());
    return e;
  }
  function lkLiveWait(e, since, pre) {
    if (since) e.setAttribute("data-lk-wait", String(since));
    if (pre) e.setAttribute("data-lk-pre", pre);
    e.textContent = (pre || "") + lkHMS(since ? lkSec(Date.now() - since) : 0);
    return e;
  }

  // The host queue popover: right-aligned under its badge, clamped inside the
  // modal; rows are title + live wait only, and a row opens the inspector.
  function lkQClose() {
    if (!lk.E) return;
    lk.qHost = "";
    lk.E.pop.hidden = true;
    lk.E.modal.querySelectorAll(".lk-host-qbadge[aria-expanded='true']").forEach(function (q) { q.setAttribute("aria-expanded", "false"); });
  }
  function lkQRender(anchor) {
    var E = lk.E, v = lk.view, h =v && v.hosts.filter(function (x) { return x.id === lk.qHost; })[0];
    E.modal.querySelectorAll(".lk-host-qbadge").forEach(function (q) {
      var on = !!h && q.getAttribute("data-host-qbadge") === h.id;
      if (on && !anchor) anchor = q;
      lkAttr(q, "aria-expanded", String(on));
    });
    if (!h || !anchor) { lkQClose(); return; }
    var list = lkHostQueued(v, h.id), oldest = lkOldest(list), P = E.pop, sel = lk.sel;
    P.textContent = "";
    P.setAttribute("aria-label", lkT("js.lk.q.title", h.name));
    var hd = P.appendChild(lkEl("div", "lk-qpop-hd"));
    hd.appendChild(lkEl("span", "lk-qpop-title", lkT("js.lk.q.title", h.name)));
    hd.appendChild(lkEl("span", "lk-qpop-cnt", lkT("js.lk.q.count", list.length))).setAttribute("data-zero", String(!list.length));
    lkLiveWait(hd.appendChild(lkEl("span", "lk-qpop-max")), oldest, oldest ? lkT("js.lk.q.max") + " " : "");
    hd.appendChild(lkBtn("lk-qpop-close", lkT("js.lk.q.close"), "x")).addEventListener("click", function (e) { e.stopPropagation(); lkQClose(); });
    if (!list.length) P.appendChild(lkEl("div", "lk-q-empty", lkT("js.lk.q.empty")));
    else {
      var ul = P.appendChild(lkEl("div", "lk-q-list"));
      list.forEach(function (q) {
        var qs = lkSessionLeadLabel(q), qsub = q.call_reason || lkItemSub(q), qfull = lkSessionFullChain(q), qfb = lkFallbackText(q);
        var qTitle = lkT("js.lk.profile.requested") + ": " + (q.profile || lkT("js.lk.local")) + " · " + qsub + " · " + (q.cwd ? qfull + " — " + q.cwd : qfull) + (qfb ? " — " + qfb : "");
        var r = ul.appendChild(lkBtn("lk-qrow" + (sel === q.attempt_id ? " is-selected" : "") + (lkMatch(lk.filter, lk.q, "queued", q, h.name) ? "" : " is-dimmed"), qTitle));
        r.setAttribute("data-lk-id", q.attempt_id);
        r.appendChild(lkEl("span", "lk-qrow-title", qs));
        if (qsub) r.appendChild(lkEl("span", "lk-qrow-sub", qsub));
        lkAppendBadges(r, q, true);
        lkLiveWait(r.appendChild(lkEl("span", "lk-qrow-wait")), q.enqueued_at);
        r.addEventListener("click", function (e) { e.stopPropagation(); lkSelect(q.attempt_id, lkOrigin(".lk-host-qbadge", "data-host-qbadge", h.id)); });
      });
    }
    P.hidden = false;
    var mr = E.modal.getBoundingClientRect(), ar = anchor.getBoundingClientRect(), w = P.offsetWidth || 320, ph = P.offsetHeight || 160, pad = 10;
    var left = Math.max(pad, Math.min(mr.width - w - pad, ar.right - mr.left - w)), top = ar.bottom - mr.top + 6;
    if (top + ph > mr.height - pad) top = ar.top - mr.top - ph - 6 >= pad ? ar.top - mr.top - ph - 6 : Math.max(pad, mr.height - ph - pad);
    P.style.left = Math.round(left) + "px";
    P.style.top = Math.round(top) + "px";
  }

  function lkTipShow(e, kind, it, h) {
    var T = lk.E.tip, span = function (t) { return m.appendChild(lkEl("span", null, t)); };
    T.textContent = "";
    var hd = T.appendChild(lkEl("div", "lk-tip-hd"));
    hd.appendChild(lkEl("span", null, lkItemPlace(it, h.name)));
    hd.appendChild(lkEl("span", "lk-st " + lkStatusCls(kind, it), lkStatusText(kind, it)));
    if (it.priority === "user" || it.exclusive || it.job_breakaway || lkIsElasticTier(it) || lkFallbackLane(it)) {
      var tb = T.appendChild(lkEl("div", "lk-tip-badges"));
      lkAppendBadges(tb, it, false);
    }
    T.appendChild(lkTreeEl(it, "lk-tip-tree"));
    var profileRow = T.appendChild(lkEl("div", "lk-tip-profile-row"));
    profileRow.appendChild(lkEl("span", "lk-tip-key", lkT("js.lk.profile.requested")));
    profileRow.appendChild(lkEl("span", "lk-tip-profile", it.profile || lkT("js.lk.local")));
    T.appendChild(lkEl("div", "lk-tip-call-reason", lkT(it.call_reason ? "js.lk.reason.execution" : "js.lk.reason.context") + ": " + (it.call_reason || lkItemSub(it))));
    if (it.cwd) T.appendChild(lkEl("div", "lk-tip-cwd", it.cwd));
    var m = T.appendChild(lkEl("div", "lk-tip-meta"));
    if (kind === "active") {
      if (it.session_address && !lkSessionSegs(it).length) span(lkT("js.lk.tip.session", it.session_address));
      span(lkT("js.lk.k.since", lkClock(it.started_at || it.seen_at, true)));
    } else {
      span(lkClock(it.started_at || it.finished_at, true) + " ~ " + lkClock(it.finished_at, true));
      span(lkDur(it.duration_ms));
      if (it.exit_code != null) span("exit " + it.exit_code);
    }
    if (it.fetch_paths && it.fetch_paths.length) span(lkT("js.lk.tip.fetch", it.fetch_paths.length));
    var tipNotice = it.notice || it.reason;
    if (tipNotice) {
      var tn = T.appendChild(lkEl("div", "lk-tip-notice", lkT("js.lk.tip.notice", tipNotice)));
      tn.setAttribute("data-lk-notice", "true");
    }
    T.hidden = false;
    lkTipMove(e);
  }
  function lkTipMove(e) {
    var T = lk.E && lk.E.tip;
    if (!T || T.hidden) return;
    var pad = 12, w = T.offsetWidth || 310, ht = T.offsetHeight || 90, x = Math.min(window.innerWidth - w - pad, e.clientX + 14), y = e.clientY - ht - 12;
    if (y < pad) y = e.clientY + 18;
    T.style.left = Math.max(pad, x) + "px";
    T.style.top = Math.max(pad, y) + "px";
  }
  function lkTipHide() { if (lk.E) lk.E.tip.hidden = true; }

  // The detail panel (content-sized, never scrolls itself): status, place and
  // badges, a localized metadata grid, the command well, strips for the notice,
  // timeout / fence note and fetch state, and the side actions.
  // A metadata group card: the div.lk-d-grid stacks the identity and timing
  // dl cards, and each card lays its cells out on the shared column grid
  // inside a dim wash. The dl/dt/dd pairing stays a direct WHATWG child so
  // the markup validates.
  function lkDCard(parent) {
    return parent.appendChild(lkEl("dl", "lk-d-card"));
  }
  function lkDCell(grid, label, wide) {
    var f = grid.appendChild(lkEl("div", "lk-d-f" + (wide ? " is-wide" : "")));
    f.appendChild(lkEl("dt", "lk-d-k", label));
    return f.appendChild(lkEl("dd", "lk-d-v"));
  }
  // The session cell: the hierarchy on one row (icon + text per level, a
  // chevron between), a subagent count chip, and the external-holder note.
  function lkDSession(v, it) {
    var box = v.appendChild(lkEl("span", "lk-d-sess")), subs = lkSubagents(it), first = true;
    box.title = it.session_address || lkSessionFullChain(it);
    lkSessionTree(it).forEach(function (r) {
      if (r.kind === "sub") return;
      if (!first) box.appendChild(lkEl("span", "lk-d-sep", "›"));
      first = false;
      var seg = box.appendChild(lkEl("span", "lk-d-seg is-" + r.kind));
      seg.appendChild(lkSvg(LK_ICO[LK_KIND_ICO[r.kind]])).setAttribute("class", "lk-d-ico");
      seg.appendChild(lkEl("span", "lk-d-t", r.text));
    });
    if (subs.length) box.appendChild(lkEl("span", "lk-d-subn", "↳" + subs.length)).title = subs.join(", ");
    if (it.external) v.appendChild(lkEl("span", "lk-d-mute", "· " + lkT("js.lk.external")));
  }
  function lkDTimeout(v, st, cap, live) {
    if (!cap) { v.appendChild(lkEl("span", "lk-d-mute", "-")); return; }
    v.appendChild(lkEl("span", null, lkT("js.lk.d.limit", lkMMSS(cap))));
    if (live) {
      lkLive(v.appendChild(lkEl("span", "lk-d-mute")), st, cap, "left");
      lkLive(v.appendChild(lkEl("span", "lk-d-meter")).appendChild(lkEl("u")), st, cap, "meter");
    }
  }
  function lkDStrip(parent, cls, tag, text) {
    var s = parent.appendChild(lkEl("div", "lk-d-strip " + cls));
    if (tag) s.appendChild(lkEl("span", "lk-d-tag", tag));
    if (text != null) s.appendChild(lkEl("span", "lk-d-note", text));
    return s;
  }
  function lkCopyIcoBtn(label) {
    var b = lkBtn("lk-d-copy", lkT("js.lk.d.copy"), "copy");
    b.setAttribute("data-act", "copycmd");
    b.appendChild(lkEl("span", "t", label));
    return b;
  }
  function lkRenderDetail(animate) {
    var E = lk.E;
    if (!E || !lk.det) return;
    var f = lkFind(lk.sel);
    // The item left the view (finished and aged out, dequeued): fold the panel.
    if (!f) { lkDetailClose(true); return; }
    // A stream re-read must not replace the button under an active hold.
    if (lk.hold && lk.holdSel === lk.sel && window.WsHoldConfirm.isHolding()) return;
    if (lk.hold) { lk.hold.destroy(); lk.hold = null; }
    var I = E.insp, kind = f.kind, it = f.it, h = lkHostOf(it.host_id), tone = lkStatusCls(kind, it), cap = it.timeout_sec || 0;
    I.textContent = "";
    I.setAttribute("data-tone", tone);
    I.setAttribute("data-lk-id", it.attempt_id);
    var hd = I.appendChild(lkEl("div", "lk-d-hd"));
    hd.appendChild(lkEl("span", "lk-st " + tone, lkStatusText(kind, it)));
    hd.appendChild(lkEl("span", "lk-d-loc", kind === "queued" && it.queue_position ? lkT("js.lk.insp.queue", h.name, it.queue_position) : lkItemPlace(it, h.name)));
    lkAppendBadges(hd, it, false);
    if (it.external) hd.appendChild(lkEl("span", "lk-badge is-ext", lkT("js.lk.external")));
    if (it.pid) hd.appendChild(lkEl("span", "lk-d-chip", "PID " + it.pid));
    if (h.capacity_known === true && (it.capacity || 1) > 1) hd.appendChild(lkEl("span", "lk-d-chip", lkT("js.lk.slot.cap", it.capacity)));
    hd.appendChild(lkEl("span", "lk-d-spacer"));
    hd.appendChild(lkEl("kbd", "lk-d-kbd", "Esc"));
    hd.appendChild(lkEl("span", "lk-d-fold", lkT("js.lk.d.fold")));
    var cb = hd.appendChild(lkBtn("lk-d-close", lkT("js.lk.d.close"), "x"));
    cb.setAttribute("data-act", "close");
    var main = I.appendChild(lkEl("div", "lk-d-main")), g = main.appendChild(lkEl("div", "lk-d-grid")), v;
    // Identity (session + worktree) and the timing fields each form one dim
    // card, so the metadata reads as two grouped blocks instead of bare cells.
    var gId = lkDCard(g), gTime = lkDCard(g);
    lkDCell(gId, lkT("js.lk.profile.requested")).appendChild(lkEl("span", "lk-d-requested-profile", it.profile || lkT("js.lk.local")));
    lkDCell(gTime, lkT("js.lk.reason.execution"), true).appendChild(lkEl("span", "lk-d-call-reason" + (it.call_reason ? "" : " lk-d-mute"), it.call_reason || lkT("js.lk.reason.context") + ": " + lkItemSub(it)));
    lkDSession(lkDCell(gId, lkT(kind === "queued" ? "js.lk.d.f.requester" : "js.lk.d.f.session"), true), it);
    v = lkDCell(gId, lkT("js.lk.d.f.worktree"));
    v.appendChild(lkEl("span", "lk-d-mono", it.cwd ? lkShortPath(it.cwd) : "-")).title = it.cwd || "";
    if (kind === "active") {
      var st = it.started_at || it.seen_at;
      lkDCell(gTime, lkT("js.lk.d.f.start")).appendChild(lkEl("span", "lk-d-mono", lkClock(st, true)));
      lkLive(lkDCell(gTime, lkT("js.lk.d.f.elapsed")).appendChild(lkEl("b")), st, 0, "el");
      lkDTimeout(lkDCell(gTime, lkT("js.lk.d.f.timeout")), st, cap, true);
    } else if (kind === "queued") {
      v = lkDCell(gTime, lkT("js.lk.d.f.pos"));
      v.appendChild(lkEl("b", null, it.queue_position ? "#" + it.queue_position : lkT("js.lk.st.queued.np")));
      if (it.eta) v.appendChild(lkEl("span", "lk-d-mute", "· ETA " + it.eta));
      lkLiveWait(lkDCell(gTime, lkT("js.lk.d.f.wait")).appendChild(lkEl("b")), it.enqueued_at);
      lkDTimeout(lkDCell(gTime, lkT("js.lk.d.f.timeout")), 0, cap, false);
    } else {
      if (lkIsQueueOnlyHistory(it)) {
        if (lkHasCompletedWait(it)) {
          lkDCell(gTime, lkT("js.lk.d.f.wait")).appendChild(lkEl("b", null, lkHMS(lkSec(it.finished_at - it.enqueued_at))));
        }
      } else {
        lkDCell(gTime, lkT("js.lk.d.f.ran")).appendChild(lkEl("span", "lk-d-mono", lkClock(it.started_at || it.finished_at, true) + " → " + lkClock(it.finished_at, true)));
        v = lkDCell(gTime, lkT("js.lk.d.f.dur"));
        v.appendChild(lkEl("b", null, lkDur(it.duration_ms)));
        if (cap) v.appendChild(lkEl("span", "lk-d-mute", "· " + lkT("js.lk.d.limit", lkMMSS(cap))));
      }
      v = lkDCell(gTime, lkT("js.lk.d.f.result"));
      v.appendChild(lkEl("span", "lk-d-chip is-" + tone, lkStatusText(kind, it)));
      var exitChip = lkInspExit(it);
      v.appendChild(lkEl("span", exitChip.cls, exitChip.text));
    }
    var cmd = main.appendChild(lkEl("div", "lk-d-cmd"));
    cmd.appendChild(lkEl("span", "lk-d-prompt", "$"));
    var code = cmd.appendChild(lkEl("code", null, lkCmdDisplay(it.command)));
    code.title = (it.cwd ? "[" + it.cwd + "] " : "") + it.command;
    cmd.appendChild(lkCopyIcoBtn(lkT("js.lk.d.copy")));
    var fbLane = lkFallbackLane(it);
    if (fbLane) lkDStrip(main, "is-keep", fbLane, lkT("js.lk.lane.fallback")).setAttribute("data-lk-fallback", "true");
    var notice = it.notice || it.reason;
    if (notice) lkDStrip(main, kind === "history" && it.outcome === "fail" ? "is-note" : "is-info", "", lkT("js.lk.tip.notice", notice)).setAttribute("data-lk-notice", "true");
    if (lkIsTimeout(it)) lkDStrip(main, "is-note", lkT("js.lk.out.timeout"), lkT("js.lk.d.timeout.note", cap ? lkMMSS(cap) : "-"));
    if (kind === "history" && it.outcome === "fenced") lkDStrip(main, "is-note", lkT("js.lk.out.fenced"), lkT("js.lk.d.fenced.note"));
    var fp = it.fetch_paths || [], fs = it.fetch_status;
    if (fp.length || fs) {
      var bad = kind === "history" && it.exit_code != null && it.exit_code !== 0, row = lkDStrip(main, "is-keep" + (bad ? " is-guaranteed" : ""), kind !== "history" ? lkT("js.lk.fetch.planned") : bad ? lkT("js.lk.fetch.kept", it.exit_code) : lkT("js.lk.fetch.done"));
      fp.forEach(function (p) {
        var c = row.appendChild(lkBtn("lk-d-path lk-fetch-path", lkT("js.lk.copy"), "", p));
        c.setAttribute("data-act", "copypath");
        c.setAttribute("data-path", p);
      });
      if (fs) row.appendChild(lkEl("span", "lk-fetch-status", "fetch_status " + fs.state + (fs.missing && fs.missing.length ? " · " + lkT("js.lk.fetch.missing", fs.missing.length) : "") + (fs.error ? " · " + fs.error : "")));
    }
    var side = I.appendChild(lkEl("div", "lk-d-side")), canJump = lkCanJump(it);
    var jb = side.appendChild(lkBtn("lk-d-btn is-jump", "", "jump"));
    jb.title = canJump ? it.session_address || "" : lkT("js.lk.d.jump.none");
    jb.setAttribute("data-act", "jump");
    jb.appendChild(lkEl("span", "t", lkT("js.lk.d.jump")));
    jb.disabled = !canJump;
    if (kind === "active" && it.can_fence && lk.view.can_fence !== false && window.WsHoldConfirm) {
      var hb = side.appendChild(lkBtn("lk-d-btn is-danger lk-hold-btn", "", "", lkT("js.lk.fence"))), hint = side.appendChild(lkEl("div", "lk-d-hint lk-hold-hint", lkT("js.lk.hold.hint")));
      hint.id = "lk-d-hint";
      hb.setAttribute("aria-describedby", hint.id);
      var say = function (key, cls) { hint.textContent = lkT(key); hint.className = "lk-d-hint lk-hold-hint" + (cls ? " " + cls : ""); };
      lk.holdSel = it.attempt_id;
      lk.hold = window.WsHoldConfirm.attach(hb, {
        duration: 1500,
        shouldHold: function () { return true; },
        onStart: function () { say("js.lk.hold.holding", "is-holding"); },
        onReady: function () { say("js.lk.hold.ready", "is-ready"); },
        onCancel: function (el, reason) { say(reason === "early-release" ? "js.lk.hold.short" : "js.lk.hold.hint"); },
        onConfirm: function (el, held) {
          if (held !== true) return;
          say("js.lk.fence.sending");
          hb.disabled = true;
          lkFence(it);
        }
      });
    } else if (kind === "queued") {
      var dq = side.appendChild(lkBtn("lk-d-btn is-danger lk-act-btn", "", "", lkT("js.lk.dequeue")));
      dq.disabled = !it.cancelable;
      if (it.cancelable) dq.addEventListener("click", function () { dq.disabled = true; lkDequeue(it); });
      else {
        var why = side.appendChild(lkEl("div", "lk-d-why", lkT("js.lk.dequeue.why")));
        why.id = "lk-dequeue-why";
        dq.setAttribute("aria-describedby", why.id);
      }
    }
    if (animate) {
      I.classList.remove("is-switching");
      void I.offsetWidth;
      I.classList.add("is-switching");
    }
  }
