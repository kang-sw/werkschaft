/* app.js — UI + state for the locks mockup. Talks only to window.MockLocksApi
   (see mock-api.js); no fixture arrays are read here, so the file ports with
   minimal churn once the adapter is replaced by fetch() calls. */
(function () {
  "use strict";
  var API = window.MockLocksApi;
  var $ = function (s, r) { return (r || document).querySelector(s); };
  var $$ = function (s, r) { return Array.prototype.slice.call((r || document).querySelectorAll(s)); };

  /* ------------------------------------------------------------------ icons */
  /* Paths marked (prod) are copied verbatim from LK_ICO in dashboard-locks-view.js; cpu/mem/monitor/server
     do not exist in the codebase (sprite.svg has no such symbol) and are new 24x24 stroke-2 icons. */
  var P = {
    lock: '<rect x="3" y="11" width="18" height="11" rx="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/>',
    refresh: '<path d="M21 12a9 9 0 1 1-2.64-6.36"/><polyline points="21 3 21 9 15 9"/>',
    x: '<path d="M18 6 6 18M6 6l12 12"/>',
    search: '<circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/>',
    folder: '<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>',
    branch: '<circle cx="6" cy="5" r="2"/><circle cx="6" cy="19" r="2"/><circle cx="18" cy="8" r="2"/><path d="M6 7v10M18 10c0 5-8 3-12 7"/>',
    agent: '<path d="M12 3.5 20.5 12 12 20.5 3.5 12z"/>',
    chev: '<polyline points="6 9 12 15 18 9"/>',
    cpu: '<rect x="6" y="6" width="12" height="12" rx="2"/><rect x="9.5" y="9.5" width="5" height="5" rx="1"/><path d="M9 2.5V6M15 2.5V6M9 18v3.5M15 18v3.5M2.5 9H6M2.5 15H6M18 9h3.5M18 15h3.5"/>',
    mem: '<rect x="2.5" y="6.5" width="19" height="10" rx="2"/><path d="M7 10v3M12 10v3M17 10v3M6.5 16.5V20M10.5 16.5V20M14.5 16.5V20M18.5 16.5V20"/>',
    clock: '<circle cx="12" cy="12" r="9.5"/><polyline points="12 6.5 12 12 15.8 14"/>',
    monitor: '<rect x="2.5" y="4" width="19" height="12.5" rx="2"/><path d="M8 21h8M12 16.5V21"/>',
    server: '<rect x="3" y="3.5" width="18" height="7" rx="2"/><rect x="3" y="13.5" width="18" height="7" rx="2"/><path d="M7 7h.01M7 17h.01"/>',
    copy: '<rect x="9" y="9" width="12" height="12" rx="2"/><path d="M5 15H4a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1h10a1 1 0 0 1 1 1v1"/>',
    check: '<path d="m5 12.5 4.5 4.5L19 7"/>',
    jump: '<path d="M7 17 17 7M8 7h9v9"/>',
    home: '<path d="M3 11l9-8 9 8M5 10v10h5v-6h4v6h5V10"/>',
    gear: '<circle cx="12" cy="12" r="3.5"/><path d="M12 2v3M12 19v3M2 12h3M19 12h3M4.9 4.9 7 7M17 17l2.1 2.1M4.9 19.1 7 17M17 7l2.1-2.1"/>',
    bell: '<path d="M6 9a6 6 0 0 1 12 0c0 6 2.5 7 2.5 7h-17S6 15 6 9M10 20a2 2 0 0 0 4 0"/>',
    warn: '<path d="M12 4 2.5 20h19z"/><path d="M12 10v4.5M12 17.5h.01"/>'
  };
  function svg(n) {
    return '<svg class="i" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' + (P[n] || "") + "</svg>";
  }
  function ico(root) {
    $$("[data-ico]", root).forEach(function (el) { if (!el.firstChild || el.dataset.icoDone !== "1") { el.innerHTML = svg(el.dataset.ico); el.dataset.icoDone = "1"; } });
  }

  /* --------------------------------------------------------------- helpers */
  function esc(s) { return String(s == null ? "" : s).replace(/[&<>"']/g, function (c) { return { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]; }); }
  function p2(n) { return (n < 10 ? "0" : "") + n; }
  function fmtTime(ms) { var d = new Date(ms); return p2(d.getHours()) + ":" + p2(d.getMinutes()) + ":" + p2(d.getSeconds()); }
  function fmtHM(ms) { var d = new Date(ms); return p2(d.getHours()) + ":" + p2(d.getMinutes()); }
  function fmtKo(ms) {
    var s = Math.max(0, Math.round(ms / 1000));
    if (s < 60) return s + "초";
    var m = Math.floor(s / 60), r = s % 60;
    if (m < 60) return m + "분" + (r ? " " + r + "초" : "");
    var h = Math.floor(m / 60); m = m % 60;
    return h + "시간" + (m ? " " + m + "분" : "");
  }
  function fmtClock(ms) {
    var s = Math.max(0, Math.round(ms / 1000)), h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), r = s % 60;
    return h ? h + ":" + p2(m) + ":" + p2(r) : m + ":" + p2(r);
  }
  function fmtSecs(ms) { return (Math.round(ms / 100) / 10) + "초"; }
  function fmtBytes(n) {
    if (n < 1024) return n + " B";
    if (n < 1048576) return (n / 1024).toFixed(n < 10240 ? 1 : 0) + " KB";
    if (n < 1073741824) return (n / 1048576).toFixed(1) + " MB";
    return (n / 1073741824).toFixed(1) + " GB";
  }
  function shortPath(p) {
    var parts = String(p || "").split(/[\\/]+/).filter(Boolean);
    return parts.length > 2 ? "…/" + parts.slice(-2).join("/") : parts.join("/");
  }
  function trunc(s, n) { s = String(s || ""); return s.length > n ? s.slice(0, n - 1) + "…" : s; }
  function pct(v) { return Math.max(0, Math.min(100, v)); }

  /* ------------------------------------------------------------------ state */
  var D = { hosts: [], active: [], queued: [], history: [], summary: null };
  var M = { hosts: {} };
  var U = { span: 60, filter: "all", q: "", sel: null, origin: null, popHost: null, open: true };
  var span = { 15: 15, 60: 60, 180: 180, 540: 540, 1440: 1440 };
  var SPANS = [[15, "15분"], [60, "1시간"], [180, "3시간"], [540, "9시간"], [1440, "24시간"]];
  var TICK = { 15: 3, 60: 10, 180: 30, 540: 60, 1440: 180 };
  var NOW_FRAC = 0.75;

  var modal = $("#lk-modal"), wrap = $("#lk-d-wrap"), detail = $("#lk-detail"), pop = $("#lk-pop"), banner = $("#lk-banner");

  function byId(id) {
    var i;
    for (i = 0; i < D.active.length; i++) if (D.active[i].attempt_id === id) return { it: D.active[i], kind: D.active[i].state === "syncing" ? "syncing" : "running" };
    for (i = 0; i < D.queued.length; i++) if (D.queued[i].attempt_id === id) return { it: D.queued[i], kind: "queued" };
    for (i = 0; i < D.history.length; i++) if (D.history[i].attempt_id === id) return { it: D.history[i], kind: D.history[i].outcome };
    return null;
  }
  function hostOf(id) { return D.hosts.filter(function (h) { return h.id === id; })[0] || { id: id, name: id, domain: "remote", slots: [] }; }
  var KIND_LABEL = { running: "실행 중", syncing: "동기화 중", queued: "대기 중", pass: "성공", fail: "실패", timeout: "타임아웃", fenced: "강제 해제됨" };

  /* ---------------------------------------------------------------- banner */
  var bTimer = 0;
  function say(text, tone) {
    banner.textContent = text; banner.hidden = false;
    if (tone) banner.dataset.tone = tone; else delete banner.dataset.tone;
    clearTimeout(bTimer); bTimer = setTimeout(function () { banner.hidden = true; }, 3200);
  }

  /* ---------------------------------------------------------------- loading */
  function load() {
    return Promise.all([API.getLocks(), API.getMetrics()]).then(function (r) {
      D = r[0]; M = r[1] || { hosts: {} };
      renderAll();
    }).catch(function (e) { say("불러오지 못했습니다: " + (e && e.message || e), "fail"); });
  }

  /* ------------------------------------------------------- modal: rendering */
  function renderAll() {
    renderSummary(); renderSeg(); renderChips(); renderHosts(); paint(); applyFilter(); syncSel();
    if (U.sel) { if (byId(U.sel)) renderDetail(false); else closeDetail(false); }
  }
  function renderSummary() {
    var s = D.summary, el = $("#lk-summary");
    el.textContent = "실행 중 " + s.active + " · 대기 " + s.queued;
    el.dataset.tone = s.queued > 0 || s.has_suspect ? "warn" : s.active > 0 ? "active" : "idle";
  }
  function renderSeg() {
    $("#lk-seg").innerHTML = SPANS.map(function (s) {
      return '<button class="lk-seg-btn" type="button" data-span="' + s[0] + '" aria-pressed="' + (U.span === s[0]) + '">' + s[1] + "</button>";
    }).join("");
  }
  var CHIPS = [["all", "전체", ""], ["running", "실행 중", "is-running"], ["queued", "대기", "is-queued"], ["pass", "성공", "is-pass"], ["fail", "실패", "is-fail"], ["fenced", "강제 해제", "is-fenced"]];
  function countOf(f) {
    var h = D.history;
    if (f === "all") return D.active.length + D.queued.length + h.length;
    if (f === "running") return D.active.length;
    if (f === "queued") return D.queued.length;
    return h.filter(function (x) { return kindMatch(x.outcome, f); }).length;
  }
  function kindMatch(kind, f) {
    if (f === "all") return true;
    if (f === "running") return kind === "running" || kind === "syncing";
    if (f === "fail") return kind === "fail" || kind === "timeout";
    return kind === f;
  }
  function renderChips() {
    $("#lk-chips").innerHTML = CHIPS.map(function (c) {
      return '<button class="lk-fchip ' + c[2] + '" type="button" data-f="' + c[0] + '" aria-pressed="' + (U.filter === c[0]) + '">' + c[1] + " " + countOf(c[0]) + "</button>";
    }).join("");
  }

  function sessInline(sp) {
    var lead = sp.lead_label;
    return '<span class="lk-bp-ctx is-root"><span class="lk-bp-ico" data-ico="folder"></span><span class="lk-bp-txt">' + esc(sp.root_dir) + '</span></span>' +
      '<span class="lk-bp-ctx is-branch"><span class="lk-bp-ico" data-ico="branch"></span><span class="lk-bp-txt">' + esc(sp.branch) + "</span></span>";
  }

  function mTone(v) { return v >= 90 ? "hot" : v >= 75 ? "warm" : ""; }
  function hostTele(h) {
    var m = M.hosts && M.hosts[h.id];
    if (!m || m.status !== "ok") return '<span class="lk-host-note">텔레메트리 없음</span>';
    function one(icon, label, v, txt) {
      return '<span class="lk-m" data-tone="' + mTone(v) + '" title="' + label + '">' + svg(icon) + '<span class="lk-m-bar"><u style="width:' + pct(v) + '%"></u></span><span class="lk-m-v">' + txt + "</span></span>";
    }
    return '<span class="lk-host-tele">' + one("cpu", "CPU", m.cpu_pct, Math.round(m.cpu_pct) + "%") + one("mem", "메모리 사용량", m.mem_pct, gib(m.mem_used_bytes)) + "</span>";
  }
  function gib(bytes) { return (bytes / 1073741824).toFixed(1) + "G"; }

  function renderHosts() {
    var html = D.hosts.map(function (h) {
      var acts = D.active.filter(function (a) { return a.host_id === h.id; });
      var qs = D.queued.filter(function (q) { return q.host_id === h.id; });
      var lanes = {}, cap = 0;
      h.slots.forEach(function (s) { if (!lanes[s.lane]) { lanes[s.lane] = s.capacity; cap += s.capacity; } });
      var laneNames = Object.keys(lanes).join(", ");
      var remote = h.domain === "remote";
      var oldest = qs.length ? Math.max.apply(null, qs.map(function (q) { return Date.now() - q.enqueued_at; })) : 0;
      var qb = '<button class="lk-host-qbadge' + (selHostQ(h.id) ? " is-sel" : "") + '" type="button" data-host="' + esc(h.id) + '" data-empty="' + (qs.length ? "false" : "true") + '" aria-haspopup="dialog" aria-expanded="' + (U.popHost === h.id) + '"' + (qs.length ? "" : " disabled") +
        ' title="' + (qs.length ? "대기열 열기" : "대기 중인 실행 없음") + '"><span class="lk-qb-ico" data-ico="clock"></span><span class="lk-qb-sup">' + qs.length + "</span>" +
        (qs.length ? '<span class="lk-qb-wait" data-live="oldest" data-host="' + esc(h.id) + '">' + fmtClock(oldest) + "</span>" : "") +
        '<span class="lk-qb-chev" data-ico="chev"></span></button>';
      var rows = h.slots.map(function (s) {
        var act = acts.filter(function (a) { return a.slot === s.key; })[0];
        var multi = s.capacity > 1;
        var m = act && act.tele ? '<span>CPU ' + act.tele.cpu + "%</span><span>" + esc(act.tele.mem) + "</span><span>" + act.tele.procs + "개 프로세스</span>" : "<span>유휴</span>";
        return '<div class="lk-slot-row' + (multi ? " is-multi " + (s.slot_index === 1 ? "is-lane-head" : "is-lane-cont") : "") + '">' +
          '<div class="lk-slot-label"><div class="lk-slot-top"><i class="lk-slot-dot' + (act ? " busy" : "") + '"></i><span class="lk-slot-name">' + esc(s.lane) + " · " + s.slot_index + '</span><span class="lk-slot-sub">동시 ' + s.capacity + "</span></div>" +
          '<div class="lk-slot-m">' + m + "</div></div>" +
          '<div class="lk-slot-track" data-slot="' + esc(s.key) + '" data-host="' + esc(h.id) + '"><span class="lk-grid-layer"></span><span class="lk-future-zone" style="width:' + ((1 - NOW_FRAC) * 100) + '%"></span><span class="lk-now-line" style="left:' + (NOW_FRAC * 100) + '%"></span>' +
          barsFor(h, s) + "</div></div>";
      }).join("");
      return '<div class="lk-host-group" data-host="' + esc(h.id) + '"><div class="lk-host-hd"><i class="lk-host-dot"></i><span class="lk-host-name">' + esc(h.name) + "</span>" +
        '<span class="lk-host-domain' + (remote ? " remote" : "") + '">' + (remote ? "원격" : "로컬") + "</span>" +
        '<span class="lk-host-stat' + (qs.length ? " has-q" : "") + '">실행 중 ' + acts.length + "/" + cap + (qs.length ? " · 대기 " + qs.length : "") + "</span>" +
        '<span class="lk-host-note">레인 ' + esc(laneNames) + "</span>" + hostTele(h) + qb + '</div><div class="lk-slots-col">' + rows + "</div></div>";
    }).join("");
    $("#lk-hosts").innerHTML = html;
    ico($("#lk-hosts"));
  }
  function selHostQ(hid) {
    if (!U.sel) return false;
    var f = byId(U.sel);
    return !!(f && f.kind === "queued" && f.it.host_id === hid);
  }

  function hay(it, h) {
    var sp = it.session_path || {};
    return [it.command, it.cwd, sp.lead_label, sp.branch, sp.root_dir, it.owner, it.session_address, h.name, h.id].join(" ").toLowerCase();
  }
  function barsFor(h, s) {
    var out = "";
    D.history.filter(function (x) { return x.host_id === h.id && x.slot === s.key; }).forEach(function (x) {
      var sp = x.session_path || {}, lbl = sp.lead_label || trunc(x.command, 24);
      out += '<button class="lk-bar is-hist out-' + esc(x.outcome) + '" type="button" data-id="' + esc(x.attempt_id) + '" data-kind="' + esc(x.outcome) + '" data-hay="' + esc(hay(x, h)) + '" title="' + esc(x.command) + " · " + fmtKo(x.duration_ms) + '">' +
        '<span class="lk-bar-lbl"><span class="lk-bp-lead">' + esc(lbl) + "</span>" + (sp.subagents && sp.subagents.length ? '<span class="lk-bp-sub">↳' + sp.subagents.length + "</span>" : "") + (x.outcome === "timeout" ? '<span class="lk-bar-124">124</span>' : "") + (x.session_path ? sessInline(sp) : "") + "</span>" +
        '<span class="lk-bar-dur">' + fmtClock(x.duration_ms) + "</span></button>";
    });
    D.active.filter(function (x) { return x.host_id === h.id && x.slot === s.key; }).forEach(function (a) {
      var sp = a.session_path || {}, lbl = sp.lead_label || a.session_address;
      out += '<button class="lk-bar is-running st-' + esc(a.state === "syncing" ? "syncing" : "running") + '" type="button" data-id="' + esc(a.attempt_id) + '" data-kind="' + esc(a.state === "syncing" ? "syncing" : "running") + '" data-hay="' + esc(hay(a, h)) + '" title="' + esc(a.command) + '">' +
        '<span class="lk-run-solid-bg"></span><span class="lk-run-seam"></span><span class="lk-run-tail-bg"></span>' +
        '<span class="lk-run-content"><span class="lk-run-top"><i class="lk-run-dot"></i><span class="lk-run-addr">' + esc(lbl) + (a.priority === "user" ? '<span class="lk-badge is-user">사용자</span>' : "") + (a.state === "syncing" ? '<span class="lk-badge is-sync">동기화</span>' : "") + (a.exclusive ? '<span class="lk-badge is-excl">단독</span>' : "") + "</span></span>" +
        '<span class="lk-run-meta"><span class="lk-run-sub">$ ' + esc(trunc(a.command, 70)) + '</span><span class="lk-run-time" data-live="bartime" data-id="' + esc(a.attempt_id) + '"></span></span></span>' +
        '<span class="lk-run-prog"><span class="lk-run-prog-fill"></span></span></button>';
    });
    // An exclusive holder blocks every other slot of the same host + lane: draw a hatched, non-interactive shadow bar there.
    D.active.filter(function (x) { return x.exclusive && x.host_id === h.id && x.lane === s.lane && x.slot !== s.key; }).forEach(function (a) {
      out += '<span class="lk-excl-shadow" data-for="' + esc(a.attempt_id) + '" data-kind="running" data-hay="' + esc(hay(a, h)) + '" title="단독 실행이 이 레인의 다른 슬롯을 함께 점유합니다">단독 점유 · ' + esc(s.lane) + "</span>";
    });
    return out;
  }

  /* --------------------------------------------- timeline: sliding geometry */
  function paint() {
    if (!U.open) return;
    var now = Date.now(), sp = U.span * 60000, ws = now - sp * NOW_FRAC, we = ws + sp;
    function frac(t) { return (t - ws) / sp * 100; }
    // axis ticks + gridlines
    var step = TICK[U.span] * 60000, tz = new Date().getTimezoneOffset() * 60000;
    var t = Math.ceil((ws - tz) / step) * step + tz, ticks = "", lines = "";
    for (; t <= we; t += step) {
      var f = frac(t);
      lines += '<i class="lk-gridline" style="left:' + f + '%"></i>';
      if (Math.abs(f - NOW_FRAC * 100) < 5 || f < 2 || f > 98) continue;
      var dm = Math.round((t - now) / 60000), ad = Math.abs(dm);
      var rel = (dm < 0 ? "−" : "+") + (ad >= 60 && ad % 60 === 0 ? ad / 60 + "시간" : ad + "분");
      ticks += '<div class="lk-tick' + (t > now ? " is-future" : "") + '" style="left:' + f + '%"><span class="lk-tick-lbl">' + fmtHM(t) + '</span><span class="lk-tick-rel">' + rel + "</span></div>";
    }
    ticks += '<div class="lk-now-pill" style="left:' + NOW_FRAC * 100 + '%"><i class="lk-now-dot"></i>NOW</div>';
    $("#lk-ticks").innerHTML = ticks;
    $$(".lk-grid-layer").forEach(function (el) { el.innerHTML = lines; });
    var trackW = ($(".lk-slot-track") || {}).clientWidth || 800;

    $$(".lk-bar").forEach(function (el) {
      var f = byId(el.dataset.id);
      if (!f) return;
      var it = f.it, a, b;
      if (el.classList.contains("is-running")) {
        a = it.started_at; b = it.started_at + it.timeout_sec * 1000;
      } else { a = it.started_at; b = it.finished_at; }
      var l = Math.max(0, frac(a)), r = Math.min(100, frac(b));
      if (r <= l || r <= 0 || l >= 100) { el.style.display = "none"; return; }
      el.style.display = ""; el.style.left = l + "%"; el.style.width = (r - l) + "%";
      if (el.classList.contains("is-running")) {
        var total = b - Math.max(a, ws), done = Math.min(total, now - Math.max(a, ws)), solid = total > 0 ? done / total * 100 : 0;
        var used = (now - a) / (b - a) * 100;
        $(".lk-run-solid-bg", el).style.width = solid + "%";
        $(".lk-run-seam", el).style.left = solid + "%";
        $(".lk-run-tail-bg", el).style.left = solid + "%";
        var fill = $(".lk-run-prog-fill", el);
        fill.style.width = pct(used) + "%"; fill.className = "lk-run-prog-fill" + (used >= 90 ? " crit" : used >= 70 ? " near" : "");
      } else {
        el.classList.toggle("is-narrow", (r - l) / 100 * trackW < 44);
      }
    });
    $$(".lk-excl-shadow").forEach(function (el) {
      var f = byId(el.dataset.for);
      if (!f) { el.style.display = "none"; return; }
      var a = f.it.started_at, b = a + f.it.timeout_sec * 1000;
      var l = Math.max(0, frac(a)), r = Math.min(100, frac(b));
      if (r <= l || r <= 0 || l >= 100) { el.style.display = "none"; return; }
      el.style.display = ""; el.style.left = l + "%"; el.style.width = (r - l) + "%";
    });
    liveTick();
  }

  function liveTick() {
    var now = Date.now();
    $$("[data-live]").forEach(function (el) {
      var k = el.dataset.live, f = el.dataset.id ? byId(el.dataset.id) : null, it = f && f.it;
      if (k === "oldest") {
        var w = 0; D.queued.forEach(function (q) { if (q.host_id === el.dataset.host) w = Math.max(w, now - q.enqueued_at); });
        el.textContent = fmtClock(w); return;
      }
      if (!it) return;
      if (k === "bartime") el.textContent = fmtClock(now - it.started_at) + " / " + fmtClock(it.timeout_sec * 1000);
      else if (k === "elapsed") el.textContent = fmtKo(now - it.started_at);
      else if (k === "remain") el.textContent = fmtKo(it.started_at + it.timeout_sec * 1000 - now);
      else if (k === "wait") el.textContent = fmtKo(now - it.enqueued_at);
      else if (k === "qwait") el.textContent = fmtClock(now - it.enqueued_at);
      else if (k === "meter") {
        var used = (now - it.started_at) / (it.timeout_sec * 1000) * 100;
        el.style.width = pct(used) + "%"; el.className = used >= 90 ? "crit" : used >= 70 ? "near" : "";
      }
    });
  }

  function applyFilter() {
    var q = U.q.trim().toLowerCase();
    $$(".lk-bar, .lk-excl-shadow").forEach(function (el) {
      var ok = kindMatch(el.dataset.kind, U.filter) && (!q || el.dataset.hay.indexOf(q) >= 0);
      if (U.filter === "queued") ok = false;
      el.classList.toggle("is-dimmed", !ok);
    });
  }
  function syncSel() {
    $$(".lk-bar").forEach(function (el) { el.classList.toggle("is-selected", el.dataset.id === U.sel); });
    $$(".lk-host-qbadge").forEach(function (el) { el.classList.toggle("is-sel", selHostQ(el.dataset.host)); });
    $$(".lk-qrow").forEach(function (el) { el.classList.toggle("is-selected", el.dataset.id === U.sel); });
  }

  /* ------------------------------------------------- queue popover (host) */
  function openPop(hid, anchor) {
    var qs = D.queued.filter(function (q) { return q.host_id === hid; });
    if (!qs.length) return;
    U.popHost = hid;
    pop.innerHTML = '<div class="lk-qpop-hd"><span class="lk-qpop-title">' + esc(hostOf(hid).name) + ' 대기열</span><span class="lk-qpop-cnt">' + qs.length + '</span><span class="lk-qpop-max">대기 시간</span></div><div class="lk-q-list">' +
      qs.map(function (q) {
        return '<button class="lk-qrow' + (U.sel === q.attempt_id ? " is-selected" : "") + '" type="button" data-id="' + esc(q.attempt_id) + '"><span class="lk-qrow-title">' + q.queue_position + ". " + esc(trunc(q.command, 34)) + '</span><span class="lk-qrow-sub">' + esc(q.owner || "") + '</span><span class="lk-qrow-wait" data-live="qwait" data-id="' + esc(q.attempt_id) + '">' + fmtClock(Date.now() - q.enqueued_at) + "</span></button>";
      }).join("") + "</div>";
    pop.hidden = false;
    var mr = modal.getBoundingClientRect(), ar = anchor.getBoundingClientRect(), pw = pop.offsetWidth;
    pop.style.top = (ar.bottom - mr.top + 6) + "px";
    pop.style.left = Math.max(10, Math.min(mr.width - pw - 10, ar.right - mr.left - pw)) + "px";
    $$(".lk-host-qbadge").forEach(function (b) { b.setAttribute("aria-expanded", String(b.dataset.host === hid)); });
  }
  function closePop() {
    if (pop.hidden) return false;
    pop.hidden = true; U.popHost = null;
    $$(".lk-host-qbadge").forEach(function (b) { b.setAttribute("aria-expanded", "false"); });
    return true;
  }

  /* ------------------------------------------------------- detail panel */
  function sessHtml(it) {
    var sp = it.session_path;
    if (!sp) return '<span>' + esc(it.owner || "알 수 없음") + '</span><span class="mute">· 이 대시보드 밖에서 시작됨</span>';
    return '<span class="lk-d-sess" title="' + esc(it.session_address || "") + '">' +
      '<span><span data-ico="folder"></span><span class="t">' + esc(sp.root_dir) + '</span></span><span class="sep">›</span>' +
      '<span><span data-ico="branch"></span><span class="t">' + esc(sp.branch) + '</span></span><span class="sep">›</span>' +
      '<span class="lead"><span data-ico="agent"></span><span class="t">' + esc(sp.lead_label) + "</span></span>" +
      (sp.subagents && sp.subagents.length ? '<span class="subn" title="' + esc(sp.subagents.join(", ")) + '">↳' + sp.subagents.length + "</span>" : "") + "</span>";
  }
  function cell(k, v, wide) { return '<div class="lk-d-f' + (wide ? " is-wide" : "") + '"><dt class="lk-d-k">' + k + '</dt><dd class="lk-d-v">' + v + "</dd></div>"; }
  function wtCell(it) { return cell("워크트리", '<span class="mono" title="' + esc(it.cwd) + '">' + esc(shortPath(it.cwd)) + "</span>"); }
  function syncStrip(sy) {
    if (!sy) return "";
    return '<div class="lk-d-strip is-sync"><span class="lk-d-tag">동기화 업로드</span><span class="lk-d-kv"><b>' + sy.files_uploaded + '</b>개 · <b>' + fmtBytes(sy.bytes_uploaded) + '</b> · 건너뜀 <b>' + sy.files_skipped + "</b>개 · <b>" + fmtSecs(sy.duration_ms) + "</b></span></div>";
  }

  function renderDetail(animate) {
    var f = byId(U.sel);
    if (!f) return;
    holdEnd(false, true);
    var it = f.it, kind = f.kind, now = Date.now(), h = hostOf(it.host_id), id = esc(it.attempt_id);
    var tone = kind, grid = "", strips = "", badges = "";
    if (it.priority === "user") badges += '<span class="lk-badge is-user">사용자 요청</span>';
    if (it.external) badges += '<span class="lk-badge is-ext">외부 보유자</span>';
    if (it.exclusive) badges += '<span class="lk-badge is-excl">단독</span>';
    if (kind === "syncing") badges += '<span class="lk-badge is-sync">동기화</span>';
    var place = kind === "queued" ? esc(h.name) + " · " + esc(it.lane) + " 대기열" : esc(h.name) + " · " + esc(it.lane) + " #" + it.slot_index;
    if (kind === "running" || kind === "syncing") {
      var used = (now - it.started_at) / (it.timeout_sec * 1000) * 100;
      grid = cell("세션", sessHtml(it), true) + wtCell(it) +
        cell("시작", '<span class="mono">' + fmtTime(it.started_at) + "</span>") +
        cell("경과", '<b data-live="elapsed" data-id="' + id + '">' + fmtKo(now - it.started_at) + "</b>") +
        cell("타임아웃", '<span>상한 <b>' + fmtKo(it.timeout_sec * 1000) + '</b></span><span class="mute">· 잔여 <span data-live="remain" data-id="' + id + '">' + fmtKo(it.started_at + it.timeout_sec * 1000 - now) + '</span></span><span class="lk-d-meter"><u data-live="meter" data-id="' + id + '" style="width:' + pct(used) + '%"></u></span>');
      strips = syncStrip(it.sync);
      badges += '<span class="lk-d-chip">PID ' + it.pid + "</span>";
    } else if (kind === "queued") {
      grid = cell("요청자", sessHtml(it), true) + wtCell(it) +
        cell("대기 순번", '<b>' + it.queue_position + '</b>번째<span class="mute">· ' + esc(it.eta || "") + "</span>") +
        cell("대기 시간", '<b data-live="wait" data-id="' + id + '">' + fmtKo(now - it.enqueued_at) + "</b>") +
        cell("타임아웃", "상한 <b>" + fmtKo(it.timeout_sec * 1000) + "</b>");
    } else {
      var chip = kind === "pass" ? '<span class="lk-d-chip is-ok">성공</span><span class="mono mute">종료 코드 0</span>'
        : kind === "fail" ? '<span class="lk-d-chip is-fail">실패</span><span class="mono mute">종료 코드 ' + it.exit_code + "</span>"
        : kind === "timeout" ? '<span class="lk-d-chip is-124">타임아웃</span><span class="mono mute">종료 코드 124</span>'
        : '<span class="lk-d-chip">강제 해제</span><span class="mono mute">' + esc(it.signal || "") + "</span>";
      grid = cell("세션", sessHtml(it), true) + wtCell(it) +
        cell("실행 시각", '<span class="mono">' + fmtTime(it.started_at) + " → " + fmtTime(it.finished_at) + "</span>") +
        cell("소요 시간", "<b>" + fmtKo(it.duration_ms) + '</b><span class="mute">· 상한 ' + fmtKo(it.timeout_sec * 1000) + "</span>") +
        cell("결과", chip);
      if (kind === "fail" && it.notice) strips += '<div class="lk-d-strip is-note"><span class="lk-d-tag">마지막 메시지</span><span class="mono" style="font-size:11px">' + esc(it.notice) + "</span></div>";
      if (kind === "timeout") strips += '<div class="lk-d-strip is-note"><span class="lk-d-tag">타임아웃</span><span>제한 시간 ' + fmtKo(it.timeout_sec * 1000) + "을 넘겨 프로세스가 종료되었습니다.</span></div>";
      if (kind === "fenced") strips += '<div class="lk-d-strip is-note"><span class="lk-d-tag">강제 해제</span><span>대시보드에서 락을 강제 해제해 프로세스가 종료되었습니다.</span></div>';
      if (it.fetch_paths && it.fetch_paths.length) {
        strips += '<div class="lk-d-strip is-keep"><span class="lk-d-tag">회수 경로</span>' + it.fetch_paths.map(function (p) { return '<button class="lk-d-path" type="button" data-act="copypath" data-v="' + esc(p) + '" title="경로 복사">' + esc(p) + "</button>"; }).join("") +
          '<span>' + (it.fetch_status && it.fetch_status.state === "kept" ? "실패한 실행이라 결과 파일을 보관했습니다" : "") + "</span></div>";
      }
      strips += syncStrip(it.sync);
    }

    var canJump = !!(it.session_path || it.session_address);
    var side = '<button class="lk-d-btn is-jump" type="button" data-act="jump"' + (canJump ? "" : " disabled") + ' title="' + (canJump ? esc(it.session_address || "") : "연결된 세션이 없습니다") + '"><span data-ico="jump"></span>세션 열기</button>';
    if (kind === "running" || kind === "syncing") {
      side += '<button class="lk-d-btn is-danger d-hold-btn" type="button" data-id="' + id + '" aria-describedby="lk-d-hint"><span class="t">꾹 눌러 강제 해제</span></button><div class="lk-d-hint" id="lk-d-hint">1.5초 동안 누르고 있어야 실행이 종료됩니다</div>';
    } else if (kind === "queued") {
      side += '<button class="lk-d-btn is-danger" type="button" data-act="cancel" data-id="' + id + '"' + (it.cancelable ? "" : " disabled") + ">대기 취소</button>" +
        (it.cancelable ? "" : '<div class="lk-d-why">이 대시보드에서 띄운 대기만 취소할 수 있습니다.</div>');
    }

    detail.dataset.tone = tone;
    detail.innerHTML =
      '<div class="lk-d-hd"><span class="lk-st ' + tone + '">' + KIND_LABEL[kind] + '</span><span class="lk-d-loc">' + place + "</span>" + badges +
      '<span class="lk-d-spacer"></span><kbd class="lk-d-kbd">Esc</kbd><span class="lk-d-hint" style="min-height:0">접기</span>' +
      '<button class="lk-d-close" type="button" data-act="close" data-ico="x" title="상세 패널 접기 (Esc)" aria-label="상세 패널 접기"></button></div>' +
      '<div class="lk-d-main"><dl class="lk-d-grid">' + grid + "</dl>" +
      '<div class="lk-d-cmd"><span class="lk-d-prompt">$</span><code>' + esc(it.command) + '</code><button class="lk-d-copy" type="button" data-act="copycmd" title="명령어 복사"><span data-ico="copy"></span><span class="t">복사</span></button></div>' +
      strips + '</div><div class="lk-d-side">' + side + "</div>";
    ico(detail);
    if (animate) { detail.classList.remove("is-switching"); void detail.offsetWidth; detail.classList.add("is-switching"); }
  }

  function openDetail(id, originSel) {
    var was = U.open && wrap.dataset.open === "true" && U.sel;
    closePop();
    U.sel = id; U.origin = originSel || null;
    renderDetail(!!was);
    modal.dataset.detail = "open"; wrap.dataset.open = "true"; detail.inert = false;
    syncSel(); renderHostBadges();
  }
  function renderHostBadges() { syncSel(); }
  function closeDetail(restoreFocus) {
    if (wrap.dataset.open !== "true") return false;
    holdEnd(false, true);
    var inside = detail.contains(document.activeElement) || document.activeElement === document.body;
    U.sel = null;
    modal.dataset.detail = "closed"; wrap.dataset.open = "false"; detail.inert = true;
    syncSel();
    if (restoreFocus !== false && inside && U.origin) { var o = $(U.origin); if (o) o.focus(); }
    return true;
  }
  function toggleItem(id, originSel) {
    if (U.sel === id && wrap.dataset.open === "true") closeDetail(true); else openDetail(id, originSel);
  }

  /* ------------------------------------------------- hold-to-fence + actions */
  var H = null, hintTimer = 0;
  function hintEl() { return $("#lk-d-hint"); }
  function setHint(cls, txt) { var e = hintEl(); if (e) { e.className = "lk-d-hint" + (cls ? " " + cls : ""); e.textContent = txt; } }
  var HINT0 = "1.5초 동안 누르고 있어야 실행이 종료됩니다";
  function holdStart(btn) {
    if (H) return;
    clearTimeout(hintTimer);
    H = { btn: btn, id: btn.dataset.id, ready: false };
    btn.classList.remove("d-hold-ready"); btn.classList.add("d-hold-active");
    setHint("is-holding", "계속 누르고 계세요…");
    H.timer = setTimeout(function () {
      if (!H) return;
      H.ready = true; btn.classList.remove("d-hold-active"); btn.classList.add("d-hold-ready");
      btn.querySelector(".t").textContent = "놓으면 강제 해제"; setHint("is-ready", "손을 떼면 바로 해제됩니다");
    }, 1500);
  }
  function holdEnd(commit, silent) {
    if (!H) return;
    var h = H; H = null; clearTimeout(h.timer);
    h.btn.classList.remove("d-hold-active", "d-hold-ready");
    var t = h.btn.querySelector(".t"); if (t) t.textContent = "꾹 눌러 강제 해제";
    if (h.ready && commit) { doFence(h.id, h.btn); return; }
    if (silent || !commit) { setHint("", HINT0); return; }
    setHint("is-holding", "클릭만으로는 동작하지 않습니다. 1.5초 꾹 눌러 강제 해제하세요");
    hintTimer = setTimeout(function () { setHint("", HINT0); }, 2800);
  }
  function doFence(id, btn) {
    btn.disabled = true; btn.querySelector(".t").textContent = "해제 중…"; setHint("", "락을 해제하는 중입니다…");
    API.fence({ domain: id }).then(function () {
      return load().then(function () { say("강제 해제했습니다. 이력에서 확인할 수 있습니다.", ""); if (byId(id)) openDetail(id, '.lk-bar[data-id="' + id + '"]'); });
    }).catch(function (e) { btn.disabled = false; btn.querySelector(".t").textContent = "꾹 눌러 강제 해제"; setHint("is-holding", (e && e.message) || "해제하지 못했습니다"); say((e && e.message) || "해제하지 못했습니다", "fail"); });
  }
  function copyText(txt, btn) {
    function done() {
      if (!btn) return;
      var t = btn.querySelector(".t"), old = t ? t.textContent : null;
      btn.classList.add("is-done"); if (t) t.textContent = "복사됨";
      setTimeout(function () { btn.classList.remove("is-done"); if (t) t.textContent = old; }, 1200);
    }
    try { navigator.clipboard.writeText(txt).then(done, function () { fallbackCopy(txt); done(); }); }
    catch (e) { fallbackCopy(txt); done(); }
  }
  function fallbackCopy(txt) {
    try { var ta = document.createElement("textarea"); ta.value = txt; ta.style.position = "fixed"; ta.style.opacity = "0"; document.body.appendChild(ta); ta.select(); document.execCommand("copy"); ta.remove(); } catch (e) { /* sandbox may block */ }
  }

  detail.addEventListener("click", function (e) {
    var b = e.target.closest("[data-act]");
    if (!b) return;
    var act = b.dataset.act, f = U.sel && byId(U.sel);
    if (act === "close") closeDetail(true);
    else if (act === "copycmd" && f) copyText(f.it.command, b);
    else if (act === "copypath") { copyText(b.dataset.v, null); say("경로를 복사했습니다: " + b.dataset.v, ""); }
    else if (act === "jump" && f) say("세션 " + (f.it.session_address || (f.it.session_path && f.it.session_path.lead_label)) + "(으)로 이동합니다 (목업)", "");
    else if (act === "cancel" && f) {
      var id = f.it.attempt_id; b.disabled = true; b.textContent = "취소 중…";
      API.cancel({ domain: id }).then(function () { closeDetail(false); return load().then(function () { say("대기를 취소했습니다.", ""); }); })
        .catch(function (er) { b.disabled = false; b.textContent = "대기 취소"; say((er && er.message) || "취소하지 못했습니다", "fail"); });
    }
  });
  detail.addEventListener("pointerdown", function (e) {
    var b = e.target.closest(".d-hold-btn");
    if (!b || e.button !== 0 || b.disabled) return;
    try { b.setPointerCapture(e.pointerId); } catch (x) { /* ignore */ }
    holdStart(b);
  });
  detail.addEventListener("pointerup", function (e) { if (e.target.closest(".d-hold-btn")) holdEnd(true); });
  detail.addEventListener("pointercancel", function () { holdEnd(false); });
  detail.addEventListener("contextmenu", function (e) { if (e.target.closest(".d-hold-btn")) e.preventDefault(); });
  detail.addEventListener("keydown", function (e) {
    var b = e.target.closest && e.target.closest(".d-hold-btn");
    if (b && (e.key === " " || e.key === "Enter") && !e.repeat) { e.preventDefault(); holdStart(b); }
  });
  detail.addEventListener("keyup", function (e) {
    var b = e.target.closest && e.target.closest(".d-hold-btn");
    if (b && (e.key === " " || e.key === "Enter")) { e.preventDefault(); holdEnd(true); }
  });
  detail.addEventListener("focusout", function (e) { if (e.target.closest && e.target.closest(".d-hold-btn")) holdEnd(false); });

  /* ----------------------------------------------------- modal-level events */
  function closeModal() {
    if (!U.open) return;
    closePop(); U.open = false;
    $("#lk-backdrop").hidden = true; $("#mk-closed").hidden = false;
    $("#mk-reopen").focus();
  }
  function openModal() {
    if (U.open) return;
    U.open = true; $("#lk-backdrop").hidden = false; $("#mk-closed").hidden = true;
    paint(); modal.focus();
  }

  document.addEventListener("click", function (e) {
    var t = e.target;
    var pick = t.closest("[data-pick]");
    if (pick) {
      openModal();
      var id = pick.dataset.pick;
      if (!byId(id)) { say("이 항목은 이미 사라졌습니다. '데모 초기화'로 되돌릴 수 있습니다.", "fail"); return; }
      var f = byId(id);
      U.filter = "all"; renderChips(); applyFilter();
      openDetail(id, f.kind === "queued" ? '.lk-host-qbadge[data-host="' + f.it.host_id + '"]' : '.lk-bar[data-id="' + id + '"]');
      return;
    }
    var bar = t.closest(".lk-bar");
    if (bar) { toggleItem(bar.dataset.id, '.lk-bar[data-id="' + bar.dataset.id + '"]'); return; }
    var qb = t.closest(".lk-host-qbadge");
    if (qb && !qb.disabled) { if (U.popHost === qb.dataset.host) closePop(); else openPop(qb.dataset.host, qb); return; }
    var qr = t.closest(".lk-qrow");
    if (qr) {
      var f2 = byId(qr.dataset.id), hid = f2 && f2.it.host_id;
      closePop();
      if (U.sel === qr.dataset.id && wrap.dataset.open === "true") closeDetail(true); else openDetail(qr.dataset.id, '.lk-host-qbadge[data-host="' + hid + '"]');
      return;
    }
    if (!pop.hidden && !t.closest("#lk-pop")) closePop();
    var sp = t.closest("[data-span]");
    if (sp) { U.span = +sp.dataset.span; renderSeg(); paint(); return; }
    var fc = t.closest("[data-f]");
    if (fc) { U.filter = fc.dataset.f; renderChips(); applyFilter(); return; }
    if (t.closest("#lk-refresh")) { $("#lk-summary").textContent = "불러오는 중…"; load(); return; }
    if (t.closest("#lk-close")) { closeModal(); return; }
    if (t.closest("#mk-reopen")) { openModal(); return; }
    if (t.closest("#mk-reset")) {
      closePop(); closeDetail(false); U.filter = "all"; U.q = ""; $("#lk-search").value = ""; openModal();
      API.reset().then(function () { return load(); }).then(function () { say("데모 데이터를 처음 상태로 되돌렸습니다.", ""); });
      return;
    }
    if (t.closest("#mk-theme")) {
      var light = document.documentElement.getAttribute("data-theme") !== "light";
      if (light) document.documentElement.setAttribute("data-theme", "light"); else document.documentElement.removeAttribute("data-theme");
      var tb = $("#mk-theme"); tb.setAttribute("aria-pressed", String(light)); tb.textContent = light ? "다크 테마로 보기" : "라이트 테마로 보기";
      return;
    }
    var trig = t.closest(".lk-trigger");
    if (trig) {
      var on = trig.getAttribute("aria-expanded") !== "true";
      $$(".lk-trigger").forEach(function (b) { b.setAttribute("aria-expanded", String(on)); });
      if (on) { openModal(); $("#surf-1").scrollIntoView({ behavior: "smooth", block: "start" }); }
      return;
    }
  });
  $("#lk-search").addEventListener("input", function (e) { U.q = e.target.value; applyFilter(); });

  document.addEventListener("keydown", function (e) {
    var tg = e.target, typing = tg && (tg.tagName === "INPUT" || tg.tagName === "TEXTAREA");
    if (e.key === "Escape") {
      if (H) { holdEnd(false, true); e.preventDefault(); return; }
      if (!U.open) return;
      if (closePop()) { e.preventDefault(); return; }
      if (closeDetail(true)) { e.preventDefault(); return; }
      closeModal(); e.preventDefault();
    } else if (e.key === "`" && !typing && !U.open) { openModal(); e.preventDefault(); }
  });

  /* ============================== Surface 2: footer capsule ============================== */
  var C = { scen: "mixed", width: 0, tele: true, zoom: false, scens: [], data: null };

  function cmodel(d, teleOn) {
    var s = d.view.summary, qs = d.view.queued || [];
    var local = Math.max(0, s.active - s.remote_active), remote = s.remote_active;
    var ql = qs.filter(function (q) { return q.host_id === "local"; }).length;
    var qr = Math.max(0, s.queued - ql);
    var warn = s.queued > 0 || s.has_suspect || s.has_fencing;
    var lm = d.metrics && d.metrics.local, tele = null;
    if (teleOn && lm && lm.status === "ok") tele = { cpu: Math.round(lm.cpu_pct), memG: gib(lm.mem_used_bytes), memPct: lm.mem_pct };
    return { s: s, local: local, remote: remote, ql: ql, qr: qr, warn: warn, state: warn ? "warn" : s.active > 0 ? "active" : "idle", tele: tele, suspect: s.has_suspect, fencing: s.has_fencing };
  }
  function qpill(n) { return n > 0 ? '<span class="lk-qpill" title="대기 ' + n + '건">' + svg("clock") + n + "</span>" : ""; }
  function teleHtml(t) {
    if (!t) return "";
    return '<span class="lk-tele"><span class="lk-tele-it" data-k="cpu" data-tone="' + mTone(t.cpu) + '" title="CPU ' + t.cpu + '%">' + svg("cpu") + t.cpu + '%</span><i class="lk-tele-gap"></i>' +
      '<span class="lk-tele-it" data-k="mem" data-tone="' + mTone(t.memPct) + '" title="메모리 ' + t.memG + '">' + svg("mem") + t.memG + "</span></span>";
  }
  function tip(m) {
    var a = "실행 락 — 로컬 " + m.local + " · 원격 " + m.remote;
    if (m.s.queued) a += " · 대기 " + m.s.queued;
    if (m.suspect) a += " · 점검 필요";
    if (m.fencing) a += " · 강제 해제 중";
    if (m.tele) a += " · 로컬 CPU " + m.tele.cpu + "% · 메모리 " + m.tele.memG;
    return a;
  }
  function flagPill(m) { return (m.suspect || m.fencing) && !m.s.queued ? '<span class="lk-qpill" title="점검 필요">' + svg("warn") + "</span>" : ""; }
  /* Settled design (owner, v2): tonal mini chips. Per-host queue pills: local queue -> local chip, remote queue -> remote chip. */
  function capsule(m) {
    var t = tip(m), lq = qpill(m.ql), rq = qpill(m.qr) + flagPill(m);
    return '<button class="lk-trigger is-b" type="button" data-state="' + m.state + '" aria-expanded="false" title="' + esc(t) + '" aria-label="' + esc(t) + '">' + svg("lock") +
      '<span class="lk-chip local" data-busy="' + (m.local > 0) + '">' + svg("monitor") + '<span class="lk-n">' + m.local + "</span>" + lq + teleHtml(m.tele) + "</span>" +
      '<span class="lk-chip remote" data-busy="' + (m.remote > 0) + '">' + svg("server") + '<span class="lk-n">' + m.remote + "</span>" + rq + "</span></button>";
  }

  function stripRow(title, sub, m, w) {
    return '<div class="mk-strip-row"><div class="mk-lbl"><b>' + title + "</b>" + sub + '</div><div class="mk-frame"><div class="shell-bottom"' + (w ? ' style="width:' + w + 'px;max-width:100%"' : "") + ">" +
      '<div class="bot-left"><span class="bot-btn">' + svg("home") + '<span class="bot-lbl">홈</span></span><span class="bot-btn">' + svg("gear") + '<span class="bot-lbl">설정</span></span></div>' +
      '<div class="bot-right"><span class="bot-btn">' + svg("branch") + '<span class="bot-lbl">main</span></span><span class="bot-btn">' + svg("bell") + '<span class="bot-lbl">알림</span></span>' + capsule(m) + "</div></div></div></div>";
  }

  function renderStrips() {
    var m = cmodel(C.data, C.tele);
    $("#mk-strips").innerHTML = stripRow("톤 미니 칩", "확정 디자인", m, C.width);
  }
  function renderCalc() {
    var m = cmodel(C.data, C.tele), s = m.s, st = { idle: "idle", active: "active", warn: "warn" }[m.state];
    var tel = m.tele ? "local.cpu_pct = <b>" + m.tele.cpu + "</b> → <b>" + m.tele.cpu + "%</b> (" + (mTone(m.tele.cpu) || "보통") + ")<br>local.mem_used_bytes ÷ 2³⁰ = <b>" + m.tele.memG + "</b> (총량·% 미표시, 색조는 mem_pct " + Math.round(m.tele.memPct) + " → " + (mTone(m.tele.memPct) || "보통") + ")<br>→ 로컬 칩에 [CPU 아이콘] · [메모리 아이콘] 표시"
      : (C.data.metrics ? "텔레메트리 스위치 꺼짐<br>→ CPU / 메모리 생략" : "GET /api/locks/metrics → <b>404</b> (T0)<br>→ CPU / 메모리 생략, 개수만 표시");
    $("#mk-calc").innerHTML =
      "<div><h4>로컬 / 원격 계산</h4>summary.active = <b>" + s.active + "</b><br>summary.remote_active = <b>" + s.remote_active + "</b><br>로컬 = active − remote_active = <b>" + m.local + "</b><br>원격 = remote_active = <b>" + m.remote + "</b></div>" +
      "<div><h4>대기 · 경고 → 상태 톤</h4>summary.queued = <b>" + s.queued + "</b> (로컬 " + m.ql + " · 원격 " + m.qr + ")<br>has_suspect = <b>" + s.has_suspect + "</b> · has_fencing = <b>" + s.has_fencing + '</b><br>→ data-state = <b>"' + st + '"</b></div>' +
      "<div><h4>로컬 텔레메트리</h4>" + tel + "</div>";
  }
  function renderScen() {
    $("#mk-scen").innerHTML = C.scens.map(function (s) {
      return '<button class="mk-btn" type="button" data-scen="' + s.id + '" aria-pressed="' + (C.scen === s.id) + '">' + esc(s.label) + "<small>" + esc(s.sub) + "</small></button>";
    }).join("");
    $$("#mk-width [data-w]").forEach(function (b) { b.setAttribute("aria-pressed", String(+b.dataset.w === C.width)); });
  }
  function loadScenario(id) {
    var sc = C.scens.filter(function (s) { return s.id === id; })[0] || {};
    var fromScen = C.widthByScen;
    C.scen = id;
    if (sc.width) { C.width = sc.width; C.widthByScen = true; } else if (fromScen) { C.width = 0; C.widthByScen = false; }
    return API.getCapsule(id).then(function (d) { C.data = d; renderScen(); renderStrips(); renderCalc(); });
  }
  function renderMatrix() {
    return Promise.all(C.scens.map(function (s) { return API.getCapsule(s.id); })).then(function (all) {
      var h = '<div class="h">시나리오</div><div class="h">톤 미니 칩 (확정)</div>';
      C.scens.forEach(function (s, i) {
        var m = cmodel(all[i], true), n = s.width ? " is-narrow" : "";
        h += '<div class="r">' + esc(s.label) + "<small>" + esc(s.sub) + '</small></div><div class="mk-cell' + n + '"><div class="shell-bottom"><div class="bot-right">' + capsule(m) + "</div></div></div>";
      });
      $("#mk-matrix").innerHTML = h;
    });
  }

  $("#mk-scen").addEventListener("click", function (e) { var b = e.target.closest("[data-scen]"); if (b) loadScenario(b.dataset.scen); });
  $("#mk-width").addEventListener("click", function (e) {
    var b = e.target.closest("[data-w]"); if (!b) return;
    C.width = +b.dataset.w; C.widthByScen = false; renderScen(); renderStrips();
  });
  $("#mk-tele").addEventListener("change", function (e) { C.tele = e.target.checked; renderStrips(); renderCalc(); });
  $("#mk-zoom").addEventListener("change", function (e) { $("#cap-stage").classList.toggle("mk-zoom", e.target.checked); });

  /* -------------------------------------------------------------------- boot */
  ico(document);
  setInterval(function () { if (!document.hidden && U.open) paint(); }, 1000);
  window.addEventListener("resize", function () { if (!pop.hidden) closePop(); });
  Promise.all([load(), API.capsuleScenarios()]).then(function (r) {
    C.scens = r[1] || API.capsuleScenarios();
    return loadScenario(C.scen).then(renderMatrix);
  }).catch(function (e) { say("초기화 오류: " + (e && e.message || e), "fail"); });
})();
