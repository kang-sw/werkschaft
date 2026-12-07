// app.js — Interactive view controller for Werkschaft Multi-Host 12h Execution Slot Timeline Mockup (v4).
// Classic IIFE; communicates only with window.MockLockTimelineApi.
(function (global) {
  "use strict";

  var api = global.MockLockTimelineApi;
  if (!api) return;

  // ===== Embedded WsHoldConfirm (mirrors agents-plugin-tool/internal/wsdashboard/assets/hold-confirm.js) =====
  var WsHoldConfirm = (function () {
    var DEFAULT_DURATION = 1500;
    var active = null;
    var suppressedEl = null;
    var suppressedTimer = 0;

    function isInside(el, x, y) {
      if (!el || typeof el.getBoundingClientRect !== "function") return false;
      var r = el.getBoundingClientRect();
      if (!r || (r.width === 0 && r.height === 0)) return false;
      return x >= r.left && x <= r.right && y >= r.top && y <= r.bottom;
    }

    function canStartDefault(el) {
      return !!el && !el.disabled && el.getAttribute("aria-disabled") !== "true";
    }

    function suppressClick(el) {
      suppressedEl = el;
      if (suppressedTimer) clearTimeout(suppressedTimer);
      suppressedTimer = setTimeout(function () {
        suppressedEl = null;
        suppressedTimer = 0;
      }, 80);
    }

    function clearVisuals(h) {
      if (!h) return;
      if (h.timer) {
        clearTimeout(h.timer);
        h.timer = 0;
      }
      if (h.el) {
        h.el.removeAttribute("data-hold-state");
        h.el.classList.remove("d-hold-active", "d-hold-ready");
        if (h.el.style) h.el.style.removeProperty("--d-hold-dur");
      }
    }

    function cancelActive(reason) {
      if (!active) return;
      var h = active;
      active = null;
      clearVisuals(h);
      if (h.opts && typeof h.opts.onCancel === "function") h.opts.onCancel(h.el, reason || "cancel");
    }

    function startHold(el, opts, meta) {
      cancelActive("replaced");
      var dur = typeof opts.duration === "number" && opts.duration >= 0 ? opts.duration : DEFAULT_DURATION;
      var h = {
        el: el,
        opts: opts,
        source: meta.source,
        pointerId: meta.pointerId,
        key: meta.key,
        ready: false,
        timer: 0
      };
      active = h;
      el.setAttribute("data-hold-mode", "bar");
      el.setAttribute("data-hold-state", "holding");
      if (el.style) el.style.setProperty("--d-hold-dur", dur + "ms");
      el.classList.add("d-hold-active");
      el.classList.remove("d-hold-ready");
      if (typeof opts.onStart === "function") opts.onStart(el);
      h.timer = setTimeout(function () {
        if (active !== h) return;
        h.timer = 0;
        if (!el.isConnected || !canStartDefault(el)) {
          cancelActive("detached");
          return;
        }
        h.ready = true;
        el.setAttribute("data-hold-state", "ready");
        el.classList.add("d-hold-ready");
        if (typeof opts.onReady === "function") opts.onReady(el);
      }, dur);
    }

    function finishHold(h) {
      active = null;
      clearVisuals(h);
      if (h.opts && typeof h.opts.onConfirm === "function") h.opts.onConfirm(h.el, true);
    }

    window.addEventListener("pointermove", function (e) {
      if (!active || active.source !== "pointer") return;
      if (active.pointerId !== undefined && e.pointerId !== undefined && e.pointerId !== active.pointerId) return;
      if (!active.el.isConnected || !canStartDefault(active.el) || !isInside(active.el, e.clientX, e.clientY)) {
        cancelActive("leave");
      }
    }, true);

    window.addEventListener("pointerup", function (e) {
      if (!active || active.source !== "pointer") return;
      if (active.pointerId !== undefined && e.pointerId !== undefined && e.pointerId !== active.pointerId) return;
      var h = active;
      var inside = h.el.isConnected && canStartDefault(h.el) && isInside(h.el, e.clientX, e.clientY);
      suppressClick(h.el);
      if (h.ready && inside) {
        finishHold(h);
      } else {
        cancelActive(!h.ready && inside ? "early-release" : "leave");
      }
    }, true);

    window.addEventListener("pointercancel", function (e) {
      if (!active || active.source !== "pointer") return;
      if (active.pointerId !== undefined && e.pointerId !== undefined && e.pointerId !== active.pointerId) return;
      cancelActive("cancel");
    }, true);

    window.addEventListener("keydown", function (e) {
      if (!active || e.key !== "Escape") return;
      e.preventDefault();
      e.stopImmediatePropagation();
      cancelActive("escape");
    }, true);

    window.addEventListener("keyup", function (e) {
      if (!active || active.source !== "key" || e.key !== active.key) return;
      e.preventDefault();
      var h = active;
      var alive = h.el.isConnected && canStartDefault(h.el);
      suppressClick(h.el);
      if (h.ready && alive) {
        finishHold(h);
      } else {
        cancelActive(!h.ready && alive ? "early-release" : "cancel");
      }
    }, true);

    window.addEventListener("blur", function () {
      if (active) cancelActive("blur");
    });

    document.addEventListener("visibilitychange", function () {
      if (active && document.hidden) cancelActive("hidden");
    });

    function attach(el, opts) {
      opts = opts || {};
      el.setAttribute("data-hold-mode", "bar");
      el.classList.add("d-hold-btn");

      function onPointerDown(e) {
        if (typeof e.button === "number" && e.button !== 0) return;
        if (e.isPrimary === false) return;
        if (e.ctrlKey || e.metaKey || e.altKey) return;
        if (!canStartDefault(el)) return;
        startHold(el, opts, { source: "pointer", pointerId: e.pointerId });
      }
      function onPointerLeave() {
        if (active && active.el === el && active.source === "pointer") cancelActive("leave");
      }
      function onKeyDown(e) {
        if (e.key !== " " && e.key !== "Enter") return;
        if (e.ctrlKey || e.metaKey || e.altKey) return;
        if (!canStartDefault(el)) return;
        e.preventDefault();
        if (e.repeat) return;
        startHold(el, opts, { source: "key", key: e.key });
      }
      function onClick(e) {
        if (suppressedEl === el) {
          suppressedEl = null;
          e.preventDefault();
          e.stopPropagation();
          return;
        }
        e.preventDefault();
        e.stopPropagation();
      }

      el.addEventListener("pointerdown", onPointerDown);
      el.addEventListener("pointerleave", onPointerLeave);
      el.addEventListener("keydown", onKeyDown);
      el.addEventListener("click", onClick);

      return {
        destroy: function () {
          if (active && active.el === el) cancelActive("destroyed");
          el.removeEventListener("pointerdown", onPointerDown);
          el.removeEventListener("pointerleave", onPointerLeave);
          el.removeEventListener("keydown", onKeyDown);
          el.removeEventListener("click", onClick);
        }
      };
    }

    return {
      DURATION: DEFAULT_DURATION,
      attach: attach,
      isHolding: function () { return !!active; },
      cancelAll: function () { cancelActive("cancelAll"); }
    };
  })();

  // ===== View State =====
  var state = {
    open: true,
    scenario: "default",
    viewport: "desktop",
    theme: "dark",
    windowHours: 9,
    panOffsetMs: 0,
    statusFilter: "all",
    searchQuery: "",
    selectedId: null,
    openQueueHostId: null,
    timeline: null,
    execJobs: []
  };

  var holdBinding = null;
  var $ = function (id) { return document.getElementById(id); };

  var els = {
    simFrame: $("sim-frame"),
    simSse: $("sim-sse"),
    simSseRev: $("sim-sse-rev"),
    simHostChip: $("sim-host-chip"),
    simToast: $("sim-toast"),
    talert: $("talert"),
    locksTrigger: $("locks-trigger"),
    lkPillLabel: $("lk-pill-label"),
    xgroup: $("xgroup"),
    btnSimStep: $("btn-sim-step"),
    btnToggleModal: $("btn-toggle-modal"),
    lkBackdrop: $("lk-backdrop"),
    lkModal: $("lk-modal"),
    lkMhdSummary: $("lk-mhd-summary"),
    lkPanPrev: $("lk-pan-prev"),
    lkPanNow: $("lk-pan-now"),
    lkPanNext: $("lk-pan-next"),
    lkClearHistory: $("lk-clear-history"),
    lkRefresh: $("lk-refresh"),
    lkClose: $("lk-close"),
    lkSearch: $("lk-search"),
    lkTlScroll: $("lk-tl-scroll"),
    lkAxisTicks: $("lk-axis-ticks"),
    lkHostsWrap: $("lk-hosts-wrap"),
    lkQPopover: $("lk-q-popover"),
    lkTlTip: $("lk-tl-tip"),
    lkInspector: $("lk-inspector")
  };

  function el(tag, cls, text) {
    var node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text != null) node.textContent = text;
    return node;
  }

  function pad2(n) {
    return n < 10 ? "0" + n : String(n);
  }

  function fmtWallClock(ts) {
    var d = new Date(ts);
    return pad2(d.getHours()) + ":" + pad2(d.getMinutes());
  }

  function fmtWallClockSec(ts) {
    var d = new Date(ts);
    return pad2(d.getHours()) + ":" + pad2(d.getMinutes()) + ":" + pad2(d.getSeconds());
  }

  var NOW_ANCHOR_PCT = 75; // Left 75% = past window (default 9h), right 25% = future/projection overflow zone

  function fmtMMSS(sec) {
    var s = Math.max(0, Math.floor(sec));
    var h = Math.floor(s / 3600);
    var m = Math.floor((s % 3600) / 60);
    var r = s % 60;
    if (h > 0) return h + ":" + pad2(m) + ":" + pad2(r);
    return pad2(m) + ":" + pad2(r);
  }

  function fmtHMS(sec) {
    var s = Math.max(0, Math.floor(sec));
    var h = Math.floor(s / 3600);
    var m = Math.floor((s % 3600) / 60);
    var r = s % 60;
    return h + ":" + pad2(m) + ":" + pad2(r);
  }

  function svgEl(tag, attrs) {
    var node = document.createElementNS("http://www.w3.org/2000/svg", tag);
    if (attrs) {
      Object.keys(attrs).forEach(function (k) {
        node.setAttribute(k, String(attrs[k]));
      });
    }
    return node;
  }

  function makeClockSvg() {
    var svg = svgEl("svg", {
      class: "lk-qb-ico",
      viewBox: "0 0 24 24",
      fill: "none",
      stroke: "currentColor",
      "stroke-width": "2.1",
      "stroke-linecap": "round",
      "stroke-linejoin": "round",
      "aria-hidden": "true"
    });
    svg.appendChild(svgEl("circle", { cx: 12, cy: 12, r: 9.5 }));
    svg.appendChild(svgEl("polyline", { points: "12 6.5 12 12 15.8 14" }));
    return svg;
  }

  function makeChevronSvg() {
    var svg = svgEl("svg", {
      class: "lk-qb-chev",
      viewBox: "0 0 24 24",
      fill: "none",
      stroke: "currentColor",
      "stroke-width": "2.4",
      "stroke-linecap": "round",
      "stroke-linejoin": "round",
      "aria-hidden": "true"
    });
    svg.appendChild(svgEl("polyline", { points: "6 9 12 15 18 9" }));
    return svg;
  }

  function makeCloseSvg() {
    var svg = svgEl("svg", {
      class: "i",
      viewBox: "0 0 24 24",
      fill: "none",
      stroke: "currentColor",
      "stroke-width": "2.2",
      "stroke-linecap": "round",
      "stroke-linejoin": "round",
      "aria-hidden": "true"
    });
    svg.appendChild(svgEl("path", { d: "M18 6 6 18M6 6l12 12" }));
    return svg;
  }

  function fmtDurCompact(ms) {
    var s = Math.max(1, Math.floor(ms / 1000));
    if (s < 60) return s + "s";
    var m = Math.floor(s / 60);
    var r = s % 60;
    if (m < 60) return r > 0 ? m + "m" + pad2(r) + "s" : m + "m";
    var h = Math.floor(m / 60);
    var rm = m % 60;
    return h + "h" + pad2(rm) + "m";
  }

  function fmtAgoSec(ts) {
    var s = Math.max(0, Math.floor((Date.now() - ts) / 1000));
    if (s < 60) return s + "s 전";
    var m = Math.floor(s / 60);
    if (m < 60) return m + "m 전";
    return Math.floor(m / 60) + "h 전";
  }

  function cmdHead(cmd) {
    var c = String(cmd || "").trim().replace(/^ws-mcp\s+lock\s+.*?--\s*/, "");
    return c.split(/\s+/).slice(0, 2).join(" ") || c.slice(0, 24);
  }

  var toastTimer = 0;
  function showToast(msg) {
    if (!els.simToast) return;
    els.simToast.textContent = msg;
    els.simToast.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () {
      els.simToast.hidden = true;
    }, 2800);
  }

  function statusText(kind, entry) {
    if (kind === "active") {
      if (entry.state === "syncing") return "동기화 중";
      if (entry.state === "fetching") return "회수 중";
      if (entry.state === "suspect") return "응답 의심";
      return "실행 중";
    }
    if (kind === "queued") return "대기 #" + entry.queue_position;
    switch (entry.outcome) {
      case "pass": return "성공 0";
      case "fail": return "실패 " + (entry.exit_code != null ? entry.exit_code : 1);
      case "timeout_124": return "타임아웃 exit 124";
      case "fenced": return "펜싱됨";
      default: return "종료";
    }
  }

  function statusClass(kind, entry) {
    if (kind === "active") {
      if (entry.state === "syncing" || entry.state === "fetching") return "syncing";
      if (entry.state === "suspect") return "suspect";
      return "running";
    }
    if (kind === "queued") return "queued";
    return entry.outcome || "pass";
  }

  // ===== Matching for Status Filter & Search =====
  function itemMatchesFilter(kind, entry, hostName) {
    var f = state.statusFilter;
    if (f !== "all") {
      if (f === "running" && kind !== "active") return false;
      if (f === "queued" && kind !== "queued") return false;
      if (f === "pass" && !(kind === "history" && entry.outcome === "pass")) return false;
      if (f === "fail" && !(kind === "history" && (entry.outcome === "fail" || entry.outcome === "timeout_124"))) return false;
      if (f === "fenced" && !(kind === "history" && entry.outcome === "fenced")) return false;
    }

    var q = state.searchQuery.trim().toLowerCase();
    if (!q) return true;

    var parts = [
      hostName || entry.host_id || "",
      entry.command || "",
      entry.short_label || "",
      entry.cwd || "",
      entry.reason || "",
      entry.exit_code != null ? "exit " + entry.exit_code : ""
    ];
    if (kind !== "history" && entry.session_address) {
      parts.push(entry.session_address);
    }
    if (entry.fetch_paths && entry.fetch_paths.length) {
      parts.push(entry.fetch_paths.join(" "));
    }
    return parts.join(" ").toLowerCase().indexOf(q) >= 0;
  }

  // ===== Render Bottombar Pill (#locks-trigger) & Topbar Chips =====
  function renderChrome() {
    var tl = state.timeline;
    if (!tl) return;
    var sum = tl.summary;
    var meta = api.getMeta();

    if (els.simSseRev) els.simSseRev.textContent = "rev " + tl.rev;
    if (els.simHostChip) {
      els.simHostChip.textContent = tl.hosts.length + " hosts · " + sum.capacity + " slots";
    }

    var pillState = "idle";
    if (sum.has_suspect || sum.has_fencing) pillState = "warn";
    else if (sum.queued > 0) pillState = "warn";
    else if (sum.active > 0) pillState = "active";

    els.locksTrigger.setAttribute("data-state", pillState);
    els.locksTrigger.setAttribute("aria-expanded", state.open ? "true" : "false");

    var label = "";
    if (sum.active === 0 && sum.queued === 0) {
      label = "Lock 0";
    } else {
      label = "Lock " + sum.active + "/" + sum.capacity;
      if (sum.queued > 0) label += " · +" + sum.queued;
    }
    els.lkPillLabel.textContent = label;
    els.locksTrigger.title = "실행 슬롯 타임라인 · " + sum.active + "/" + sum.capacity + " 활성 · 대기 " + sum.queued;

    if (sum.active === 0 && sum.queued === 0) {
      els.lkMhdSummary.textContent = "유휴 (0/" + sum.capacity + " 슬롯)";
      els.lkMhdSummary.setAttribute("data-tone", "idle");
    } else {
      els.lkMhdSummary.textContent = sum.active + "/" + sum.capacity + " 슬롯 활성" + (sum.queued > 0 ? " · 대기 " + sum.queued : "");
      els.lkMhdSummary.setAttribute("data-tone", pillState);
    }

    if (meta.talert) {
      els.talert.textContent = meta.talert;
      els.talert.hidden = false;
    } else {
      els.talert.textContent = "";
      els.talert.hidden = true;
    }

    if (els.btnToggleModal) {
      els.btnToggleModal.textContent = state.open ? "모달 닫기" : "모달 열기";
    }
  }

  // ===== Render Composer Exec HUD Backdrop =====
  function renderExecHud() {
    var jobs = state.execJobs || [];
    els.xgroup.textContent = "";
    jobs.forEach(function (job) {
      var isQueued = job.lock_state === "queued";
      var isDone = job.state === "exited" || job.state === "stopped";
      var st = isQueued ? "queued" : (isDone ? "ok" : "running");

      var chip = el("button", "xchip");
      chip.type = "button";
      chip.setAttribute("data-st", st);

      var node = el("span", "xnode");
      node.setAttribute("data-st", st);
      var embText = isQueued ? "#" + job.queue_position : (job.origin === "user" ? "!" : ">_");
      node.appendChild(el("span", "xemb" + (isQueued ? " queued" : (job.origin === "user" ? " user" : "")), embText));
      node.appendChild(el("span", "xring"));
      if (isDone) node.appendChild(el("span", "xbadge ok", "✓"));
      if (isQueued) node.appendChild(el("span", "xbadge warn", String(job.queue_position)));
      chip.appendChild(node);

      if (isQueued) {
        chip.appendChild(el("span", "xlab", "대기 #" + job.queue_position + " · " + job.host_id));
      } else {
        chip.appendChild(el("span", "xlab", cmdHead(job.command)));
        if (isDone) {
          chip.appendChild(el("span", "xst ok", "완료 0"));
        } else {
          chip.appendChild(el("span", "xel", fmtMMSS(Math.max(0, Math.floor((Date.now() - job.started_at) / 1000)))));
        }
      }

      chip.addEventListener("click", function () {
        if (job.attempt_id) state.selectedId = job.attempt_id;
        setModalOpen(true);
      });
      els.xgroup.appendChild(chip);
    });
  }

  // ===== Render Sticky X-Axis & Compute Window Coordinates =====
  function getWindowBounds() {
    var now = Date.now();
    var windowMs = state.windowHours * 3600 * 1000;
    var viewEnd = now - state.panOffsetMs;
    var viewStart = viewEnd - windowMs;
    var totalTrackMs = windowMs / (NOW_ANCHOR_PCT / 100);
    var trackEnd = viewStart + totalTrackMs;
    return {
      now: now,
      windowMs: windowMs,
      viewStart: viewStart,
      viewEnd: viewEnd,
      totalTrackMs: totalTrackMs,
      trackEnd: trackEnd
    };
  }

  function tsToPct(ts, bounds) {
    return ((ts - bounds.viewStart) / bounds.totalTrackMs) * 100;
  }

  function formatRelOffset(relMs) {
    var absMs = Math.abs(relMs);
    if (absMs < 30000) return "NOW";
    var sign = relMs >= 0 ? "-" : "+";
    if (absMs >= 3600000) {
      var hrs = absMs / 3600000;
      return sign + (Math.abs(hrs - Math.round(hrs)) < 0.05 ? Math.round(hrs) : hrs.toFixed(1)) + "h";
    }
    return sign + Math.round(absMs / 60000) + "m";
  }

  function getTickHourOffsets(winHours) {
    if (winHours === 1) return [0, 1 / 3, 2 / 3, 1, 1 + 1 / 6, 1 + 1 / 3]; // -1h, -40m, -20m, NOW, +10m, +20m
    if (winHours === 3) return [0, 1, 2, 3, 3 + 1 / 3, 3 + 2 / 3, 4]; // -3h, -2h, -1h, NOW, +20m, +40m, +1h
    if (winHours === 24) return [0, 8, 16, 24, 26, 28, 30, 32]; // -24h..NOW..+8h
    return [0, 3, 6, 9, 10, 11, 12]; // Default 12h window: -9h, -6h, -3h, NOW (75%), +1h, +2h, +3h
  }

  function renderAxisAndPanControls(bounds) {
    var maxPanMs = 24 * 3600 * 1000;
    els.lkPanPrev.disabled = state.panOffsetMs >= maxPanMs;
    els.lkPanNext.disabled = state.panOffsetMs <= 0;
    els.lkPanNow.setAttribute("aria-pressed", state.panOffsetMs === 0 ? "true" : "false");

    els.lkAxisTicks.textContent = "";
    var offsets = getTickHourOffsets(state.windowHours);
    var ticks = [];
    for (var i = 0; i < offsets.length; i++) {
      var ts = bounds.viewStart + offsets[i] * 3600 * 1000;
      var fracPct = Math.min(100, Math.max(0, tsToPct(ts, bounds)));
      var relMs = bounds.now - ts;
      ticks.push({
        fracPct: fracPct,
        ts: ts,
        relText: formatRelOffset(relMs),
        isStart: i === 0,
        isEnd: i === offsets.length - 1,
        isFuture: ts > bounds.now + 30000
      });
    }

    var nowPct = tsToPct(bounds.now, bounds);
    var showNow = nowPct >= 0 && nowPct <= 100.5;

    ticks.forEach(function (t) {
      if (showNow && Math.abs(t.fracPct - nowPct) < 3.5) return; // Avoid colliding with NOW pill
      var cls = "lk-tick" + (t.isStart ? " is-start" : "") + (t.isEnd ? " is-end" : "") + (t.isFuture ? " is-future" : "");
      var tick = el("div", cls);
      tick.style.left = t.fracPct.toFixed(3) + "%";
      tick.appendChild(el("span", "lk-tick-lbl", fmtWallClock(t.ts)));
      tick.appendChild(el("span", "lk-tick-rel", t.relText));
      els.lkAxisTicks.appendChild(tick);
    });

    if (showNow) {
      var nowPill = el("span", "lk-now-pill" + (nowPct >= 97 ? " is-edge" : ""));
      nowPill.style.left = Math.min(100, Math.max(0, nowPct)).toFixed(2) + "%";
      nowPill.title = "현재 시각 (지금 · " + fmtWallClockSec(bounds.now) + ")";
      nowPill.appendChild(el("i", "lk-now-dot"));
      nowPill.appendChild(document.createTextNode("NOW"));
      els.lkAxisTicks.appendChild(nowPill);
    }

    return { ticks: ticks, nowPct: nowPct };
  }

  function getHostQueuedSorted(tl, hostId) {
    return tl.queued
      .filter(function (q) { return q.host_id === hostId; })
      .sort(function (a, b) {
        if (a.queue_position !== b.queue_position) return a.queue_position - b.queue_position;
        return a.enqueued_at - b.enqueued_at;
      });
  }

  function getOldestEnqueuedAt(hostQueued) {
    if (!hostQueued || !hostQueued.length) return null;
    var oldest = hostQueued[0].enqueued_at;
    for (var i = 1; i < hostQueued.length; i++) {
      if (hostQueued[i].enqueued_at < oldest) oldest = hostQueued[i].enqueued_at;
    }
    return oldest;
  }

  // ===== Render Full-Width 12h Timeline Swimlanes + Per-Host Top-Right Queue Badge =====
  function renderTimeline() {
    var tl = state.timeline;
    if (!tl) return;
    var bounds = getWindowBounds();
    var axis = renderAxisAndPanControls(bounds);
    var ticks = axis.ticks;
    var nowPct = axis.nowPct;
    var now = Date.now();

    els.lkHostsWrap.textContent = "";

    tl.hosts.forEach(function (host) {
      var hostActive = tl.active.filter(function (a) { return a.host_id === host.id; });
      var hostQueued = getHostQueuedSorted(tl, host.id);
      var hostHistory = tl.history.filter(function (h) { return h.host_id === host.id; });
      var oldestEnqueuedAt = getOldestEnqueuedAt(hostQueued);
      var longestWaitSec = oldestEnqueuedAt != null ? Math.max(0, Math.floor((now - oldestEnqueuedAt) / 1000)) : 0;

      var group = el("section", "lk-host-group");
      group.setAttribute("aria-label", host.name + " 실행 슬롯");

      // Host Header (Left: identity + active count + note; Top-Right: Clock + Sup Count + Sub Longest Wait H:MM:SS)
      var hd = el("div", "lk-host-hd");
      hd.appendChild(el("span", "lk-host-dot"));
      hd.appendChild(el("strong", "lk-host-name", host.name));
      hd.appendChild(el("span", "lk-host-domain" + (host.domain === "remote" ? " remote" : ""), host.domain === "remote" ? "원격" : "로컬"));
      var statStr = hostActive.length + "/" + host.capacity + " 활성";
      hd.appendChild(el("span", "lk-host-stat" + (hostQueued.length > 0 ? " has-q" : ""), statStr));
      hd.appendChild(el("span", "lk-host-note", host.note));

      var qBadge = el("button", "lk-host-qbadge");
      qBadge.type = "button";
      qBadge.setAttribute("data-host-qbadge", host.id);
      qBadge.setAttribute("data-empty", hostQueued.length === 0 ? "true" : "false");
      qBadge.setAttribute("aria-haspopup", "dialog");
      qBadge.setAttribute("aria-expanded", state.openQueueHostId === host.id ? "true" : "false");
      qBadge.title = hostQueued.length > 0
        ? host.name + " 대기 " + hostQueued.length + "건 · 최장 대기 " + fmtHMS(longestWaitSec) + " (클릭해 대기열 열기)"
        : host.name + " 대기 중인 작업 없음";
      qBadge.setAttribute("aria-label", host.name + " 대기열 " + hostQueued.length + "건 최장 대기 " + fmtHMS(longestWaitSec));

      qBadge.appendChild(makeClockSvg());
      qBadge.appendChild(el("sup", "lk-qb-sup", String(hostQueued.length)));
      var subWait = el("sub", "lk-qb-sub", fmtHMS(longestWaitSec));
      if (oldestEnqueuedAt != null) {
        subWait.setAttribute("data-live-longest-wait", String(oldestEnqueuedAt));
      }
      qBadge.appendChild(subWait);
      qBadge.appendChild(makeChevronSvg());

      qBadge.addEventListener("click", function (ev) {
        ev.stopPropagation();
        toggleQueuePopover(host.id, qBadge);
      });
      hd.appendChild(qBadge);
      group.appendChild(hd);

      var body = el("div", "lk-host-body");
      var slotsCol = el("div", "lk-slots-col");

      for (var sNum = 1; sNum <= host.capacity; sNum++) {
        var slotActive = hostActive.find(function (a) { return a.slot === sNum; });
        var slotHist = hostHistory.filter(function (h) { return h.slot === sNum; });

        var row = el("div", "lk-slot-row" + (slotActive ? " has-active" : ""));

        // Y-axis Slot Label
        var yCell = el("div", "lk-slot-label");
        var yTop = el("div", "lk-slot-top");
        var dotCls = "lk-slot-dot" + (slotActive ? (slotActive.state === "suspect" ? " suspect" : " busy") : "");
        yTop.appendChild(el("span", dotCls));
        yTop.appendChild(el("span", "lk-slot-name", "Slot " + sNum));
        yCell.appendChild(yTop);
        yCell.appendChild(el("span", "lk-slot-sub", slotActive ? statusText("active", slotActive) : "유휴"));
        row.appendChild(yCell);

        // X-axis Swimlane Track
        var track = el("div", "lk-slot-track");

        // Future / projection overflow zone past NOW (+3h unobstructed runway)
        if (nowPct >= 0 && nowPct < 100) {
          var fz = el("div", "lk-future-zone");
          fz.style.left = Math.max(0, nowPct).toFixed(2) + "%";
          track.appendChild(fz);
        }

        // Vertical gridlines matching sticky time header
        ticks.forEach(function (t) {
          if (t.isStart || t.isEnd) return;
          if (nowPct >= 0 && nowPct <= 100 && Math.abs(t.fracPct - nowPct) < 2) return;
          var gl = el("div", "lk-gridline" + (t.isFuture ? " is-future" : ""));
          gl.style.left = t.fracPct.toFixed(3) + "%";
          track.appendChild(gl);
        });

        // Live NOW vertical line
        if (nowPct >= 0 && nowPct <= 100.5) {
          var nline = el("div", "lk-now-line");
          nline.style.left = Math.min(100, Math.max(0, nowPct)).toFixed(2) + "%";
          track.appendChild(nline);
        }

        // Completed History Bars (true time interval; NEVER display session address on history bars!)
        slotHist.forEach(function (hItem) {
          if (hItem.finished_at <= bounds.viewStart || hItem.started_at >= bounds.trackEnd) return;
          var cStart = Math.max(hItem.started_at, bounds.viewStart);
          var cEnd = Math.min(hItem.finished_at, bounds.trackEnd);
          var leftPct = tsToPct(cStart, bounds);
          var widthPct = tsToPct(cEnd, bounds) - leftPct;

          var matched = itemMatchesFilter("history", hItem, host.name);
          var bar = el("button", "lk-bar is-hist out-" + hItem.outcome + (state.selectedId === hItem.attempt_id ? " is-selected" : "") + (!matched ? " is-dimmed" : ""));
          bar.type = "button";
          bar.style.left = Math.min(96.5, Math.max(0, leftPct)).toFixed(3) + "%";
          bar.style.width = Math.max(2.0, widthPct).toFixed(3) + "%";
          bar.setAttribute("aria-label", host.name + " Slot " + sNum + " " + hItem.short_label + " " + statusText("history", hItem));

          if (hItem.outcome === "timeout_124") {
            bar.appendChild(el("span", "lk-bar-124", "124"));
          }
          bar.appendChild(el("span", "lk-bar-lbl", hItem.short_label));
          if (widthPct >= 3.6) {
            bar.appendChild(el("span", "lk-bar-dur", fmtDurCompact(hItem.duration_ms)));
          }

          bar.addEventListener("mouseenter", function (ev) { showBarTooltip(ev, "history", hItem, host); });
          bar.addEventListener("mousemove", moveBarTooltip);
          bar.addEventListener("mouseleave", hideBarTooltip);
          bar.addEventListener("click", function () { selectEntry(hItem.attempt_id); });
          track.appendChild(bar);
        });

        // Currently Running Bar:
        // Strictly left-anchored to exact startTime (never stretched backwards for label!),
        // 2-part hybrid capsule split at NOW: solid left (startTime->NOW) + dashed/dissolved tail (NOW->+3h runway).
        // Label spans cleanly across the empty +3h runway without premature clipping or truncation.
        if (slotActive && bounds.now >= bounds.viewStart && slotActive.started_at <= bounds.trackEnd) {
          var rMatched = itemMatchesFilter("active", slotActive, host.name);
          var clippedLeft = slotActive.started_at < bounds.viewStart;
          var hasFutureTail = nowPct <= 99.2;
          var clampedNowPct = Math.min(100, Math.max(0, nowPct));
          var rawStartPct = tsToPct(slotActive.started_at, bounds);
          var trueStartPct = Math.max(0, rawStartPct);
          // Minimum 0.65% crisp solid cap immediately left of NOW so 0s/38s jobs stay visible
          var solidStartPct = clippedLeft ? 0 : Math.max(0, Math.min(trueStartPct, clampedNowPct - 0.65));
          var elapsedPct = Math.max(0, clampedNowPct - solidStartPct);

          var endPct = clampedNowPct;
          if (hasFutureTail) {
            var availRightPct = Math.max(0, 99.5 - clampedNowPct);
            var desiredTailPct = elapsedPct < 10
              ? Math.min(availRightPct, Math.max(18, 24.2 - elapsedPct * 0.45))
              : Math.min(availRightPct, 16.5);
            endPct = clampedNowPct + desiredTailPct;
          }

          var totalWidthPct = Math.max(1.0, endPct - solidStartPct);
          var splitPct = hasFutureTail
            ? Math.min(100, Math.max(0, ((clampedNowPct - solidStartPct) / totalWidthPct) * 100))
            : 100;

          var barCls = "lk-bar is-running st-" + slotActive.state +
            (clippedLeft ? " is-clipped-left" : "") +
            (!hasFutureTail ? " is-no-tail" : "") +
            (state.selectedId === slotActive.attempt_id ? " is-selected" : "") +
            (!rMatched ? " is-dimmed" : "");

          var rBar = el("button", barCls);
          rBar.type = "button";
          rBar.style.left = solidStartPct.toFixed(3) + "%";
          rBar.style.width = totalWidthPct.toFixed(3) + "%";
          rBar.setAttribute("aria-label", host.name + " Slot " + sNum + " 실행 중 " + slotActive.session_address);

          // Part 1: Solid elapsed cap (startTime -> NOW)
          var solidBg = el("div", "lk-run-solid-bg");
          solidBg.style.width = splitPct.toFixed(3) + "%";

          var elapsedSec = Math.max(0, Math.floor((Date.now() - slotActive.started_at) / 1000));
          var progTrack = el("div", "lk-run-prog");
          var ratio = Math.min(1, elapsedSec / (slotActive.timeout_sec || 600));
          var pFill = el("div", "lk-run-prog-fill" + (ratio >= 0.85 ? " crit" : (ratio >= 0.65 ? " near" : "")));
          pFill.style.width = Math.round(ratio * 100) + "%";
          pFill.setAttribute("data-live-prog", "1");
          pFill.setAttribute("data-live-started", String(slotActive.started_at));
          pFill.setAttribute("data-live-cap", String(slotActive.timeout_sec));
          progTrack.appendChild(pFill);
          solidBg.appendChild(progTrack);
          rBar.appendChild(solidBg);

          // Part 2: Seam + dashed/dissolved continuation past NOW
          if (hasFutureTail) {
            var seam = el("div", "lk-run-seam");
            seam.style.left = splitPct.toFixed(3) + "%";
            rBar.appendChild(seam);

            var tailBg = el("div", "lk-run-tail-bg");
            tailBg.style.left = splitPct.toFixed(3) + "%";
            rBar.appendChild(tailBg);
          }

          // Foreground label flowing naturally from startTime across NOW seam into entire +3h runway
          var rContent = el("div", "lk-run-content");
          if (hasFutureTail) {
            var maxRunwayPct = ((Math.max(totalWidthPct, 99.5 - solidStartPct)) / totalWidthPct) * 100;
            rContent.style.maxWidth = maxRunwayPct.toFixed(2) + "%";
          } else {
            rContent.style.width = "100%";
            rContent.style.maxWidth = "100%";
          }

          var rTop = el("div", "lk-run-top");
          rTop.appendChild(el("i", "lk-run-dot"));
          rTop.appendChild(el("span", "lk-run-addr", slotActive.session_address));
          rContent.appendChild(rTop);

          var rMeta = el("div", "lk-run-meta");
          rMeta.appendChild(el("span", "lk-run-cmd", slotActive.short_label));
          var rTime = el("span", "lk-run-time", fmtMMSS(elapsedSec) + " / " + fmtMMSS(slotActive.timeout_sec));
          rTime.setAttribute("data-live-started", String(slotActive.started_at));
          rTime.setAttribute("data-live-cap", String(slotActive.timeout_sec));
          rMeta.appendChild(rTime);
          rContent.appendChild(rMeta);
          rBar.appendChild(rContent);

          rBar.addEventListener("mouseenter", function (ev) { showBarTooltip(ev, "active", slotActive, host); });
          rBar.addEventListener("mousemove", moveBarTooltip);
          rBar.addEventListener("mouseleave", hideBarTooltip);
          rBar.addEventListener("click", function () { selectEntry(slotActive.attempt_id); });
          track.appendChild(rBar);
        }

        row.appendChild(track);
        slotsCol.appendChild(row);
      }

      body.appendChild(slotsCol);
      group.appendChild(body);
      els.lkHostsWrap.appendChild(group);
    });

    if (state.openQueueHostId) {
      renderQueuePopover();
    }
  }

  // ===== Anchored Per-Host Queue Popover =====
  function closeQueuePopover() {
    if (!state.openQueueHostId && (!els.lkQPopover || els.lkQPopover.hidden)) return;
    state.openQueueHostId = null;
    if (els.lkQPopover) els.lkQPopover.hidden = true;
    document.querySelectorAll(".lk-host-qbadge[aria-expanded='true']").forEach(function (b) {
      b.setAttribute("aria-expanded", "false");
    });
  }

  function toggleQueuePopover(hostId, anchorEl) {
    if (state.openQueueHostId === hostId) {
      closeQueuePopover();
      return;
    }
    state.openQueueHostId = hostId;
    document.querySelectorAll(".lk-host-qbadge").forEach(function (b) {
      b.setAttribute("aria-expanded", b.getAttribute("data-host-qbadge") === hostId ? "true" : "false");
    });
    renderQueuePopover(anchorEl);
  }

  function positionQueuePopover(anchorEl) {
    if (!els.lkQPopover || els.lkQPopover.hidden || !els.lkModal || !anchorEl) return;
    var modalRect = els.lkModal.getBoundingClientRect();
    var anchorRect = anchorEl.getBoundingClientRect();
    if (!modalRect.width || !anchorRect.width) return;

    var popW = els.lkQPopover.offsetWidth || 320;
    var popH = els.lkQPopover.offsetHeight || 160;
    var pad = 10;

    // Right-align popover with the top-right badge, clamped inside modal
    var left = (anchorRect.right - modalRect.left) - popW;
    left = Math.max(pad, Math.min(modalRect.width - popW - pad, left));

    var top = (anchorRect.bottom - modalRect.top) + 6;
    if (top + popH > modalRect.height - pad) {
      var aboveTop = (anchorRect.top - modalRect.top) - popH - 6;
      if (aboveTop >= pad) top = aboveTop;
      else top = Math.max(pad, modalRect.height - popH - pad);
    }

    els.lkQPopover.style.left = Math.round(left) + "px";
    els.lkQPopover.style.top = Math.round(top) + "px";
  }

  function renderQueuePopover(explicitAnchor) {
    if (!els.lkQPopover) return;
    var tl = state.timeline;
    var hostId = state.openQueueHostId;
    if (!tl || !hostId) {
      closeQueuePopover();
      return;
    }
    var host = tl.hosts.find(function (h) { return h.id === hostId; });
    if (!host) {
      closeQueuePopover();
      return;
    }
    var anchorEl = explicitAnchor || document.querySelector('.lk-host-qbadge[data-host-qbadge="' + hostId + '"]');
    if (!anchorEl) {
      closeQueuePopover();
      return;
    }

    var hostQueued = getHostQueuedSorted(tl, hostId);
    var oldestEnqueuedAt = getOldestEnqueuedAt(hostQueued);
    var now = Date.now();
    var longestWaitSec = oldestEnqueuedAt != null ? Math.max(0, Math.floor((now - oldestEnqueuedAt) / 1000)) : 0;

    els.lkQPopover.textContent = "";
    els.lkQPopover.setAttribute("aria-label", host.name + " 대기열");

    var popHd = el("div", "lk-qpop-hd");
    popHd.appendChild(el("span", "lk-qpop-title", host.name + " 대기열"));
    var cntPill = el("span", "lk-qpop-cnt", hostQueued.length + "건");
    cntPill.setAttribute("data-zero", hostQueued.length === 0 ? "true" : "false");
    popHd.appendChild(cntPill);

    var maxSpan = el("span", "lk-qpop-max", hostQueued.length > 0 ? "최장 " + fmtHMS(longestWaitSec) : "0:00:00");
    if (oldestEnqueuedAt != null) {
      maxSpan.setAttribute("data-live-longest-wait", String(oldestEnqueuedAt));
      maxSpan.setAttribute("data-live-prefix", "최장 ");
    }
    popHd.appendChild(maxSpan);

    var closeBtn = el("button", "lk-qpop-close");
    closeBtn.type = "button";
    closeBtn.title = "대기열 닫기 (Esc)";
    closeBtn.setAttribute("aria-label", "대기열 닫기");
    closeBtn.appendChild(makeCloseSvg());
    closeBtn.addEventListener("click", function (ev) {
      ev.stopPropagation();
      closeQueuePopover();
    });
    popHd.appendChild(closeBtn);
    els.lkQPopover.appendChild(popHd);

    if (hostQueued.length === 0) {
      els.lkQPopover.appendChild(el("div", "lk-q-empty", "대기 중인 작업이 없습니다."));
    } else {
      var qList = el("div", "lk-q-list");
      hostQueued.forEach(function (qItem) {
        var qMatched = itemMatchesFilter("queued", qItem, host.name);
        var qRow = el("button", "lk-qrow" + (state.selectedId === qItem.attempt_id ? " is-selected" : "") + (!qMatched ? " is-dimmed" : ""));
        qRow.type = "button";
        qRow.title = qItem.short_label + " · 클릭하여 하단 인스펙터에서 상세 확인 및 대기 취소";
        qRow.setAttribute("aria-label", host.name + " 대기 " + qItem.short_label);

        qRow.appendChild(el("span", "lk-qrow-title", qItem.short_label));
        var waitSec = Math.max(0, Math.floor((now - qItem.enqueued_at) / 1000));
        var waitEl = el("span", "lk-qrow-wait", fmtHMS(waitSec));
        waitEl.setAttribute("data-live-wait-hms", String(qItem.enqueued_at));
        qRow.appendChild(waitEl);

        qRow.addEventListener("click", function (ev) {
          ev.stopPropagation();
          selectEntry(qItem.attempt_id);
        });
        qList.appendChild(qRow);
      });
      els.lkQPopover.appendChild(qList);
    }

    els.lkQPopover.hidden = false;
    positionQueuePopover(anchorEl);
  }

  // ===== Hover Tooltip =====
  function showBarTooltip(ev, kind, entry, host) {
    if (!els.lkTlTip) return;
    els.lkTlTip.textContent = "";

    var hd = el("div", "lk-tip-hd");
    hd.appendChild(el("span", null, host.name + " · Slot " + entry.slot));
    hd.appendChild(el("span", "lk-insp-st " + statusClass(kind, entry), statusText(kind, entry)));
    els.lkTlTip.appendChild(hd);

    els.lkTlTip.appendChild(el("pre", "lk-tip-cmd", "$ " + entry.command));

    var meta = el("div", "lk-tip-meta");
    if (kind === "active") {
      meta.appendChild(el("span", null, "세션: " + entry.session_address));
      meta.appendChild(el("span", null, "시작: " + fmtWallClockSec(entry.started_at) + " ~ NOW"));
    } else {
      meta.appendChild(el("span", null, fmtWallClockSec(entry.started_at) + " ~ " + fmtWallClockSec(entry.finished_at)));
      meta.appendChild(el("span", null, "소요 " + fmtDurCompact(entry.duration_ms)));
      if (entry.exit_code != null) meta.appendChild(el("span", null, "exit " + entry.exit_code));
    }
    if (entry.fetch_paths && entry.fetch_paths.length) {
      meta.appendChild(el("span", null, "fetch_paths " + entry.fetch_paths.length + "건"));
    }
    els.lkTlTip.appendChild(meta);

    els.lkTlTip.hidden = false;
    moveBarTooltip(ev);
  }

  function moveBarTooltip(ev) {
    if (!els.lkTlTip || els.lkTlTip.hidden) return;
    var pad = 12;
    var w = els.lkTlTip.offsetWidth || 310;
    var h = els.lkTlTip.offsetHeight || 90;
    var x = Math.min(window.innerWidth - w - pad, ev.clientX + 14);
    var y = ev.clientY - h - 12;
    if (y < pad) y = ev.clientY + 18;
    els.lkTlTip.style.left = Math.max(pad, x) + "px";
    els.lkTlTip.style.top = Math.max(pad, y) + "px";
  }

  function hideBarTooltip() {
    if (els.lkTlTip) els.lkTlTip.hidden = true;
  }

  // ===== Bottom Slim Inspector Strip =====
  function findSelectedEntry() {
    var tl = state.timeline;
    if (!tl || !state.selectedId) return null;
    var act = tl.active.find(function (a) { return a.attempt_id === state.selectedId; });
    if (act) return { kind: "active", entry: act };
    var q = tl.queued.find(function (item) { return item.attempt_id === state.selectedId; });
    if (q) return { kind: "queued", entry: q };
    var h = tl.history.find(function (item) { return item.attempt_id === state.selectedId; });
    if (h) return { kind: "history", entry: h };
    return null;
  }

  function selectEntry(attemptId) {
    state.selectedId = attemptId;
    renderTimeline();
    renderInspector();
  }

  function renderInspector() {
    if (holdBinding) {
      holdBinding.destroy();
      holdBinding = null;
    }
    els.lkInspector.textContent = "";

    var found = findSelectedEntry();
    if (!found) {
      els.lkInspector.appendChild(el("div", "lk-insp-empty", "타임라인 바 또는 대기열 항목을 클릭하면 명령어, exit 코드, seen_at, fetch_paths 회수 경로 및 WsHoldConfirm 강제 해제 도구가 표시됩니다."));
      return;
    }

    var kind = found.kind;
    var entry = found.entry;
    var host = state.timeline.hosts.find(function (h) { return h.id === entry.host_id; }) || { name: entry.host_id };

    // Row 1: Status + Host/Slot + Live Session Address (when running) + Action Buttons
    var r1 = el("div", "lk-insp-r1");
    r1.appendChild(el("span", "lk-insp-st " + statusClass(kind, entry), statusText(kind, entry)));
    var locStr = kind === "queued" ? host.name + " · 대기 #" + entry.queue_position : host.name + " · Slot " + entry.slot;
    r1.appendChild(el("span", "lk-insp-loc", locStr));

    if ((kind === "active" || kind === "queued") && entry.session_address) {
      var addrChip = el("span", "lk-insp-addr", entry.session_address);
      addrChip.title = "라이브 세션 주소 (<workspace>/<branch>[/<label>][(subagent)])";
      r1.appendChild(addrChip);
    }

    var actions = el("div", "lk-insp-actions");
    if (kind === "active") {
      var hint = el("span", "lk-hold-hint", "WsHoldConfirm · 1.5초 꾹 누르기");
      var holdBtn = el("button", "lk-hold-btn", "강제 해제 (1.5초 꾹 누르기)");
      holdBtn.type = "button";
      actions.appendChild(hint);
      actions.appendChild(holdBtn);

      holdBinding = WsHoldConfirm.attach(holdBtn, {
        duration: 1500,
        onStart: function () {
          hint.textContent = "계속 누르는 중… (놓으면 취소)";
          hint.className = "lk-hold-hint is-holding";
        },
        onReady: function () {
          hint.textContent = "준비 완료 — 놓으면 즉시 강제 해제!";
          hint.className = "lk-hold-hint is-ready";
        },
        onCancel: function () {
          hint.textContent = "취소됨 · 1.5초 꾹 누르면 펜싱";
          hint.className = "lk-hold-hint";
        },
        onConfirm: function () {
          runFenceSlot(entry);
        }
      });
    } else if (kind === "queued") {
      var cancelBtn = el("button", "lk-act-btn", "대기 취소 · Dequeue");
      cancelBtn.type = "button";
      cancelBtn.title = "대기열에서 이 요청을 제거합니다";
      cancelBtn.addEventListener("click", function () {
        runCancelWaiter(entry);
      });
      actions.appendChild(cancelBtn);
    }
    r1.appendChild(actions);
    els.lkInspector.appendChild(r1);

    // Row 2: Command + Timing + Timeout Cap + Exit Code + seen_at
    var r2 = el("div", "lk-insp-r2");
    var cmdEl = el("code", "lk-insp-cmd", "$ " + entry.command);
    cmdEl.title = (entry.cwd ? "[" + entry.cwd + "] " : "") + entry.command;
    r2.appendChild(cmdEl);

    var kv = el("div", "lk-insp-kv");
    if (kind === "active") {
      var elSec = Math.max(0, Math.floor((Date.now() - entry.started_at) / 1000));
      var remSec = Math.max(0, (entry.timeout_sec || 600) - elSec);
      kv.appendChild(el("span", null, "구간 " + fmtWallClockSec(entry.started_at) + " ~ NOW"));
      var durSpan = el("b", null, fmtMMSS(elSec));
      durSpan.setAttribute("data-insp-elapsed", String(entry.started_at));
      kv.appendChild(durSpan);
      var capSpan = el("span", null, "상한 " + fmtMMSS(entry.timeout_sec) + " · 잔여 " + fmtMMSS(remSec));
      capSpan.setAttribute("data-insp-cap", String(entry.timeout_sec));
      capSpan.setAttribute("data-insp-started", String(entry.started_at));
      kv.appendChild(capSpan);
      var seenSpan = el("span", null, "PID " + entry.pid + " · seen_at " + fmtAgoSec(entry.seen_at));
      seenSpan.setAttribute("data-insp-seen", String(entry.seen_at));
      seenSpan.setAttribute("data-insp-pid", String(entry.pid));
      kv.appendChild(seenSpan);
    } else if (kind === "queued") {
      var waitSec = Math.max(0, Math.floor((Date.now() - entry.enqueued_at) / 1000));
      var reqSpan = el("span", null, "요청자 ");
      reqSpan.appendChild(el("b", null, entry.requester || entry.session_address || "agent"));
      kv.appendChild(reqSpan);
      kv.appendChild(el("span", null, "호스트 " + host.name + " · 순번 #" + entry.queue_position));
      kv.appendChild(el("span", null, "등록 " + fmtWallClockSec(entry.enqueued_at)));
      var qWaitWrap = el("span", null, "대기 ");
      var qWaitVal = el("b", null, fmtHMS(waitSec));
      qWaitVal.setAttribute("data-insp-wait-hms", String(entry.enqueued_at));
      qWaitWrap.appendChild(qWaitVal);
      kv.appendChild(qWaitWrap);
      kv.appendChild(el("span", null, "상한 " + fmtMMSS(entry.timeout_sec)));
    } else {
      kv.appendChild(el("span", null, fmtWallClockSec(entry.started_at) + " ~ " + fmtWallClockSec(entry.finished_at) + " (" + fmtDurCompact(entry.duration_ms) + ")"));
      if (entry.timeout_sec) kv.appendChild(el("span", null, "상한 " + fmtMMSS(entry.timeout_sec)));
      var exitCls = entry.exit_code === 124 ? "is-124" : (entry.exit_code === 0 ? "is-ok" : "is-fail");
      var exitTxt = entry.exit_code === 124 ? "exit 124 (TIMEOUT)" : ("exit " + (entry.exit_code != null ? entry.exit_code : "-") + (entry.signal ? " · " + entry.signal : ""));
      kv.appendChild(el("span", "lk-exit-chip " + exitCls, exitTxt));
      kv.appendChild(el("span", null, "seen_at " + fmtWallClockSec(entry.seen_at)));
    }
    r2.appendChild(kv);
    els.lkInspector.appendChild(r2);

    // Row 3: fetch_paths Artifact Recovery Strip
    if (entry.fetch_paths && entry.fetch_paths.length > 0) {
      var isNonZero = kind === "history" && entry.exit_code != null && entry.exit_code !== 0;
      var fetchRow = el("div", "lk-insp-fetch" + (isNonZero ? " is-guaranteed" : ""));
      var tagTxt = isNonZero
        ? "fetch_paths 보장 회수 (exit " + entry.exit_code + " 실패·타임아웃 후 보존):"
        : (kind === "active" ? "fetch_paths 회수 예정 경로:" : "fetch_paths 회수 완료:");
      fetchRow.appendChild(el("span", "lk-fetch-tag", tagTxt));
      entry.fetch_paths.forEach(function (fp) {
        var chip = el("button", "lk-fetch-path", fp);
        chip.type = "button";
        chip.title = "클릭하여 경로 복사";
        chip.addEventListener("click", function () {
          if (navigator.clipboard && navigator.clipboard.writeText) {
            navigator.clipboard.writeText(fp).catch(function () {});
          }
          showToast("복사됨: " + fp);
        });
        fetchRow.appendChild(chip);
      });
      els.lkInspector.appendChild(fetchRow);
    }
  }

  // ===== Actions =====
  function runFenceSlot(entry) {
    api.fenceSlot({ attempt_id: entry.attempt_id }).then(function (res) {
      if (!res.ok) {
        showToast(res.error || "강제 해제 실패");
        return refreshAll();
      }
      if (res.promoted) {
        state.selectedId = res.promoted.attempt_id;
        showToast("펜싱 완료 → 대기 #1 승격 (" + res.promoted.session_address + ")");
      } else {
        state.selectedId = res.fenced_attempt_id;
        showToast("강제 해제(펜싱) 완료 · 이력에 기록됨");
      }
      return refreshAll();
    });
  }

  function runCancelWaiter(qItem) {
    api.cancelWaiter({ attempt_id: qItem.attempt_id }).then(function (res) {
      if (!res.ok) {
        showToast(res.error || "대기 취소 실패");
      } else {
        if (state.selectedId === qItem.attempt_id) state.selectedId = null;
        showToast("대기 취소됨: " + qItem.short_label);
      }
      return refreshAll();
    });
  }

  function setModalOpen(open) {
    state.open = !!open;
    els.lkBackdrop.hidden = !state.open;
    els.lkBackdrop.setAttribute("aria-hidden", state.open ? "false" : "true");
    if (!state.open) {
      WsHoldConfirm.cancelAll();
      hideBarTooltip();
      closeQueuePopover();
    } else {
      els.lkModal.focus({ preventScroll: true });
    }
    renderChrome();
  }

  function setScenario(name) {
    state.scenario = name;
    state.panOffsetMs = 0;
    state.statusFilter = "all";
    state.searchQuery = "";
    closeQueuePopover();
    if (els.lkSearch) els.lkSearch.value = "";
    document.querySelectorAll("[data-status-filter]").forEach(function (b) {
      b.setAttribute("aria-pressed", b.getAttribute("data-status-filter") === "all" ? "true" : "false");
    });
    document.querySelectorAll("[data-scenario]").forEach(function (b) {
      b.setAttribute("aria-pressed", b.getAttribute("data-scenario") === name ? "true" : "false");
    });

    setViewport(name === "mobile" ? "mobile" : "desktop");
    api.loadScenario(name).then(function () {
      var meta = api.getMeta();
      state.selectedId = meta.autoSelectId || null;
      setModalOpen(true);
      return refreshAll();
    });
  }

  function setViewport(vp) {
    state.viewport = vp;
    els.simFrame.setAttribute("data-viewport", vp);
  }

  function setTheme(theme) {
    state.theme = theme;
    if (theme === "light") {
      document.documentElement.setAttribute("data-theme", "light");
    } else {
      document.documentElement.removeAttribute("data-theme");
    }
    document.querySelectorAll("[data-theme-btn]").forEach(function (btn) {
      btn.setAttribute("aria-pressed", btn.getAttribute("data-theme-btn") === theme ? "true" : "false");
    });
  }

  function refreshTimeline() {
    return api.getTimeline().then(function (data) {
      state.timeline = data;
      if (!state.selectedId) {
        var meta = api.getMeta();
        if (meta.autoSelectId) state.selectedId = meta.autoSelectId;
      }
      renderChrome();
      renderTimeline();
      if (!WsHoldConfirm.isHolding()) {
        renderInspector();
      }
    });
  }

  function refreshExecJobs() {
    return api.getExecJobs().then(function (data) {
      state.execJobs = data.jobs || [];
      renderExecHud();
    });
  }

  function refreshAll() {
    return Promise.all([refreshTimeline(), refreshExecJobs()]);
  }

  // ===== Event Wiring =====
  els.locksTrigger.addEventListener("click", function () { setModalOpen(!state.open); });
  els.btnToggleModal.addEventListener("click", function () { setModalOpen(!state.open); });
  els.lkClose.addEventListener("click", function () { setModalOpen(false); });

  els.lkBackdrop.addEventListener("click", function (e) {
    if (e.target === els.lkBackdrop) setModalOpen(false);
  });

  document.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && state.open && !WsHoldConfirm.isHolding()) {
      if (state.openQueueHostId) {
        closeQueuePopover();
        return;
      }
      setModalOpen(false);
    }
  });

  document.addEventListener("click", function (e) {
    if (!state.openQueueHostId || !els.lkQPopover || els.lkQPopover.hidden) return;
    if (els.lkQPopover.contains(e.target)) return;
    if (e.target && typeof e.target.closest === "function" && e.target.closest(".lk-host-qbadge")) return;
    closeQueuePopover();
  });

  if (els.lkTlScroll) {
    els.lkTlScroll.addEventListener("scroll", function () {
      if (!state.openQueueHostId) return;
      var anchor = document.querySelector('.lk-host-qbadge[data-host-qbadge="' + state.openQueueHostId + '"]');
      if (anchor) positionQueuePopover(anchor);
    });
  }

  window.addEventListener("resize", function () {
    if (!state.openQueueHostId) return;
    var anchor = document.querySelector('.lk-host-qbadge[data-host-qbadge="' + state.openQueueHostId + '"]');
    if (anchor) positionQueuePopover(anchor);
  });

  document.querySelectorAll("[data-window-hours]").forEach(function (btn) {
    btn.addEventListener("click", function () {
      state.windowHours = Number(btn.getAttribute("data-window-hours")) || 9;
      document.querySelectorAll("[data-window-hours]").forEach(function (b) {
        b.setAttribute("aria-pressed", b === btn ? "true" : "false");
      });
      renderTimeline();
    });
  });

  els.lkPanPrev.addEventListener("click", function () {
    var step = state.windowHours * (1 / 3) * 3600 * 1000;
    state.panOffsetMs = Math.min(24 * 3600 * 1000, state.panOffsetMs + step);
    renderTimeline();
  });

  els.lkPanNext.addEventListener("click", function () {
    var step = state.windowHours * (1 / 3) * 3600 * 1000;
    state.panOffsetMs = Math.max(0, state.panOffsetMs - step);
    renderTimeline();
  });

  els.lkPanNow.addEventListener("click", function () {
    state.panOffsetMs = 0;
    renderTimeline();
  });

  document.querySelectorAll("[data-status-filter]").forEach(function (btn) {
    btn.addEventListener("click", function () {
      state.statusFilter = btn.getAttribute("data-status-filter") || "all";
      document.querySelectorAll("[data-status-filter]").forEach(function (b) {
        b.setAttribute("aria-pressed", b === btn ? "true" : "false");
      });
      renderTimeline();
    });
  });

  els.lkSearch.addEventListener("input", function (e) {
    state.searchQuery = e.target.value || "";
    renderTimeline();
  });

  els.lkClearHistory.addEventListener("click", function () {
    api.clearHistory().then(function () {
      var found = findSelectedEntry();
      if (found && found.kind === "history") state.selectedId = null;
      showToast("완료된 실행 이력을 비웠습니다 (실행 중·대기 유지)");
      return refreshAll();
    });
  });

  els.lkRefresh.addEventListener("click", function () {
    els.lkRefresh.classList.add("lk-spin");
    refreshAll().then(function () {
      setTimeout(function () {
        els.lkRefresh.classList.remove("lk-spin");
      }, 280);
    });
  });

  document.querySelectorAll("[data-scenario]").forEach(function (btn) {
    btn.addEventListener("click", function () {
      setScenario(btn.getAttribute("data-scenario"));
    });
  });

  document.querySelectorAll("[data-theme-btn]").forEach(function (btn) {
    btn.addEventListener("click", function () {
      setTheme(btn.getAttribute("data-theme-btn"));
    });
  });

  els.btnSimStep.addEventListener("click", function () {
    api.simulateStep().then(function (msg) {
      els.simSse.classList.add("pulse");
      setTimeout(function () { els.simSse.classList.remove("pulse"); }, 500);
      showToast("SSE: " + msg);
      return refreshAll();
    });
  });

  api.subscribe(function () {
    refreshAll();
  });

  // 1-second live timer (updates text & progress width in-place so active WsHoldConfirm CSS is never interrupted)
  setInterval(function () {
    if (document.hidden) return;
    var now = Date.now();
    document.querySelectorAll("[data-live-started]").forEach(function (node) {
      var started = Number(node.getAttribute("data-live-started"));
      var cap = Number(node.getAttribute("data-live-cap")) || 600;
      var elSec = Math.max(0, Math.floor((now - started) / 1000));
      if (node.getAttribute("data-live-prog") === "1") {
        var ratio = Math.min(1, elSec / cap);
        node.style.width = Math.round(ratio * 100) + "%";
        node.className = "lk-run-prog-fill" + (ratio >= 0.85 ? " crit" : (ratio >= 0.65 ? " near" : ""));
      } else {
        node.textContent = fmtMMSS(elSec) + " / " + fmtMMSS(cap);
      }
    });
    document.querySelectorAll("[data-live-longest-wait]").forEach(function (node) {
      var enq = Number(node.getAttribute("data-live-longest-wait"));
      var prefix = node.getAttribute("data-live-prefix") || "";
      node.textContent = prefix + fmtHMS(Math.max(0, Math.floor((now - enq) / 1000)));
    });
    document.querySelectorAll("[data-live-wait-hms]").forEach(function (node) {
      var enq = Number(node.getAttribute("data-live-wait-hms"));
      node.textContent = fmtHMS(Math.max(0, Math.floor((now - enq) / 1000)));
    });
    document.querySelectorAll("[data-insp-wait-hms]").forEach(function (node) {
      var enq = Number(node.getAttribute("data-insp-wait-hms"));
      node.textContent = fmtHMS(Math.max(0, Math.floor((now - enq) / 1000)));
    });
    document.querySelectorAll("[data-insp-elapsed]").forEach(function (node) {
      var st = Number(node.getAttribute("data-insp-elapsed"));
      node.textContent = fmtMMSS(Math.max(0, Math.floor((now - st) / 1000)));
    });
    document.querySelectorAll("[data-insp-cap]").forEach(function (node) {
      var cap = Number(node.getAttribute("data-insp-cap"));
      var st = Number(node.getAttribute("data-insp-started"));
      var elSec = Math.max(0, Math.floor((now - st) / 1000));
      node.textContent = "상한 " + fmtMMSS(cap) + " · 잔여 " + fmtMMSS(Math.max(0, cap - elSec));
    });
    document.querySelectorAll("[data-insp-seen]").forEach(function (node) {
      var seen = Number(node.getAttribute("data-insp-seen"));
      var pid = node.getAttribute("data-insp-pid");
      node.textContent = "PID " + pid + " · seen_at " + fmtAgoSec(seen);
    });
  }, 1000);

  // Boot
  setTheme("dark");
  setViewport("desktop");
  refreshAll().then(function () {
    setModalOpen(true);
  });
})(window);
