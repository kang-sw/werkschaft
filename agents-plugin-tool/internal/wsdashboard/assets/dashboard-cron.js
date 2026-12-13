// Composer scheduled-jobs (ws/cron) capsule: #cronbadge and its #cronpop list.
  // --- scheduled jobs (ws/cron) capsule --------------------------------------------
  // #cronbadge sits in .sbwrap just left of #ucmdbadge on hosted lead sessions:
  // a clock and the job count, dimmed at zero. It opens #cronpop, the job list
  // (GET /s/<rid>/cron), where a 1.5s hold cancels a job
  // (POST /s/<rid>/cron/<id>/delete). The stream's `cron` event re-reads it.
  // capT reads a catalog string and falls back to Korean or English while the
  // running daemon's catalog does not know the key yet.
  function capKo() { return /^ko/i.test((doc.documentElement && doc.documentElement.lang) || ""); }
  function capT(key, ko, en, arg) {
    var s = typeof wsT === "function" ? (arg === undefined ? wsT(key) : wsT(key, arg)) : key;
    if (typeof s === "string" && s && s !== key) return s;
    var t = capKo() ? ko : en;
    return arg === undefined ? t : t.split("{0}").join(String(arg));
  }
  var CAP_CLOCK = [["circle", Object.assign({ cx: "8", cy: "9", r: "5.25" }, CAP_LINE)], capLine("M8 6.5V9l1.75 1.25"), capLine("M2.25 3.75 4.25 2M13.75 3.75 11.75 2")];
  var CAP_X = [capLine("M4.5 4.5l7 7M11.5 4.5l-7 7")];
  var cronOn = false, cronJobs = [], cronRev = "", cronGen = 0, cronFetching = false, cronDirty = false, cronLoaded = false;
  var cronBadge = null, cronCnt = null, cronPop = null, cronHdN = null, cronListEl = null, cronEmpty = null, cronErr = null;
  var cronIsOpen = false, cronHold = null, cronTickT = 0, cronEtas = [];
  var cronExpanded = Object.create(null), cronBusy = Object.create(null);
  function cronEnabled() {
    return !!(typeof composer !== "undefined" && composer && composer.getAttribute && composer.getAttribute("data-cexec") === "1" && rid && window.fetch);
  }
  function cronTime(v) {
    if (typeof v === "number" && v > 0) return v < 1e12 ? v * 1000 : v;
    if (typeof v === "string" && v) { var t = Date.parse(v); return t === t ? t : 0; }
    return 0;
  }
  function cronPad(n) { return n < 10 ? "0" + n : String(n); }
  function cronClock(t) {
    var d = new Date(t), now = new Date(), hm = cronPad(d.getHours()) + ":" + cronPad(d.getMinutes());
    return d.toDateString() === now.toDateString() ? hm : (d.getMonth() + 1) + "/" + d.getDate() + " " + hm;
  }
  function cronDur(ms) {
    var s = Math.max(0, Math.round(ms / 1000)), ko = capKo();
    if (s < 60) return s + (ko ? "초" : "s");
    var m = Math.floor(s / 60);
    if (m < 60) return m + (ko ? "분" : "m");
    var h = Math.floor(m / 60), d = Math.floor(h / 24);
    if (d > 0) return d + (ko ? "일 " : "d ") + (h % 24) + (ko ? "시간" : "h");
    return h + (ko ? "시간 " : "h ") + (m % 60) + (ko ? "분" : "m");
  }
  function cronNext(j) { return cronTime(j.next_at) || cronTime(j.at); }
  function cronEta(j, now) {
    var t = cronNext(j);
    if (!t) return "";
    var ms = t - now;
    return ms <= 0 ? capT("js.cron.due", "곧 실행", "due now") : capT("js.cron.in", "{0} 후", "in {0}", cronDur(ms));
  }
  function cronSched(j) {
    if (j.once) {
      var at = cronTime(j.at) || cronTime(j.next_at);
      return capT("js.cron.once", "1회", "once") + (at ? " · " + cronClock(at) : "");
    }
    return String(j.expr || "") + (j.tz ? " · " + j.tz : "");
  }
  function cronEl(tag, cls, text) {
    var n = doc.createElement(tag);
    if (cls) n.className = cls;
    if (text != null) n.textContent = text;
    return n;
  }
  function cronEnsureUI() {
    if (cronBadge || !cronOn) return;
    var wrap = (composer.parentNode && composer.parentNode.querySelector(".cbadges .sbwrap")) || composer.querySelector(".cbadges .sbwrap");
    if (!wrap) return;
    cronBadge = cronEl("button", "cronbadge idle");
    cronBadge.type = "button";
    cronBadge.id = "cronbadge";
    cronBadge.setAttribute("aria-haspopup", "dialog");
    cronBadge.setAttribute("aria-expanded", "false");
    cronBadge.setAttribute("aria-controls", "cronpop");
    var ico = capSvg("cron-clock", CAP_CLOCK);
    if (ico) cronBadge.appendChild(ico);
    cronCnt = cronBadge.appendChild(cronEl("span", "blabel", "0"));
    // Left of the user-command pill, which stays rightmost whichever mounts first.
    var u = $("ucmdbadge");
    wrap.insertBefore(cronBadge, u && u.parentNode === wrap ? u : null);
    cronBadge.addEventListener("click", function () { cronSetOpen(!cronIsOpen); });

    cronPop = cronEl("div", "cronpop");
    cronPop.id = "cronpop";
    cronPop.setAttribute("role", "dialog");
    cronPop.setAttribute("aria-label", capT("js.cron.title", "예약 작업", "Scheduled jobs"));
    cronPop.hidden = true;
    var hd = cronPop.appendChild(cronEl("div", "cronp-hd"));
    var title = hd.appendChild(cronEl("span", "cronp-title"));
    var tico = capSvg("cron-clock", CAP_CLOCK);
    if (tico) title.appendChild(tico);
    title.appendChild(cronEl("span", "", capT("js.cron.title", "예약 작업", "Scheduled jobs")));
    cronHdN = hd.appendChild(cronEl("span", "cronp-n", "0"));
    cronListEl = cronPop.appendChild(cronEl("ul", "cronp-list"));
    cronEmpty = cronPop.appendChild(cronEl("div", "cronp-empty", capT("js.cron.empty", "예약된 작업이 없습니다", "No scheduled jobs")));
    cronEmpty.hidden = true;
    cronErr = cronPop.appendChild(cronEl("div", "cronp-err"));
    cronErr.setAttribute("role", "status");
    cronErr.hidden = true;
    composer.appendChild(cronPop);

    cronListEl.addEventListener("click", function (ev) {
      var p = ev.target && ev.target.closest ? ev.target.closest(".cronp-prompt") : null;
      if (p) cronTogglePrompt(p);
    });
    cronListEl.addEventListener("keydown", function (ev) {
      var p = ev.target && ev.target.closest ? ev.target.closest(".cronp-prompt") : null;
      if (p && (ev.key === "Enter" || ev.key === " ")) { ev.preventDefault(); cronTogglePrompt(p); }
    });
    if (window.WsHoldConfirm && typeof window.WsHoldConfirm.delegate === "function") {
      cronHold = window.WsHoldConfirm.delegate(cronListEl, ".cronp-del", {
        duration: 1500,
        mode: "radial",
        canStart: function (el) { return !el.disabled && cronIsOpen; },
        onConfirm: function (el) { cronDelete(el.getAttribute("data-cron-id")); }
      });
    }
    doc.addEventListener("mousedown", function (ev) {
      if (!cronIsOpen || (window.WsHoldConfirm && window.WsHoldConfirm.isHolding())) return;
      if (cronPop.contains(ev.target) || cronBadge.contains(ev.target)) return;
      cronSetOpen(false);
    });
    doc.addEventListener("keydown", function (ev) {
      if (!cronIsOpen || ev.key !== "Escape" || ev.isComposing) return;
      ev.preventDefault();
      ev.stopPropagation();
      cronSetOpen(false);
      cronBadge.focus();
    });
    if (typeof xhRo !== "undefined" && xhRo) xhRo.observe(cronBadge);
  }
  function cronTogglePrompt(p) {
    var id = p.getAttribute("data-cron-id"), open = !cronExpanded[id];
    if (open) cronExpanded[id] = true; else delete cronExpanded[id];
    p.classList.toggle("open", open);
    p.setAttribute("aria-expanded", open ? "true" : "false");
  }
  function cronSetOpen(open) {
    if (!cronPop || open === cronIsOpen) return;
    cronIsOpen = open;
    cronPop.hidden = !open;
    cronBadge.setAttribute("aria-expanded", open ? "true" : "false");
    cronBadge.classList.toggle("idle", !open && cronJobs.length === 0);
    clearInterval(cronTickT);
    cronTickT = 0;
    if (open) {
      if (!cronLoaded && !cronFetching) cronFetch();
      cronRenderPop();
      cronTickT = setInterval(function () { if (!doc.hidden) cronTick(); }, 1000);
    } else {
      if (cronHold) cronHold.cancel();
      cronErr.hidden = true;
    }
  }
  function cronRender() {
    if (!cronOn) { if (cronBadge) { cronSetOpen(false); cronBadge.hidden = true; } return; }
    cronEnsureUI();
    if (!cronBadge) return;
    var n = cronJobs.length, count = String(n), wide = cronCnt.textContent.length !== count.length;
    cronBadge.hidden = false;
    cronBadge.classList.toggle("idle", n === 0 && !cronIsOpen);
    cronBadge.classList.toggle("active", n > 0);
    if (cronCnt.textContent !== count) cronCnt.textContent = count;
    var label = capT("js.cron.badge", "예약 작업 {0}개", "{0} scheduled jobs", count);
    if (cronBadge.getAttribute("aria-label") !== label) { cronBadge.setAttribute("aria-label", label); cronBadge.title = label; }
    if (wide && typeof xhLayout === "function") xhLayout();
    if (cronIsOpen) cronRenderPop();
  }
  function cronRenderPop() {
    var now = Date.now(), jobs = cronJobs.slice().sort(function (a, b) { return (cronNext(a) || Infinity) - (cronNext(b) || Infinity); });
    if (cronHold) cronHold.cancel();
    cronHdN.textContent = String(jobs.length);
    cronListEl.textContent = "";
    cronEtas = [];
    jobs.forEach(function (j) {
      var li = cronListEl.appendChild(cronEl("li", "cronp-row"));
      li.setAttribute("data-cron-id", j.id);
      var main = li.appendChild(cronEl("div", "cronp-main"));
      var top = main.appendChild(cronEl("div", "cronp-top"));
      var name = top.appendChild(cronEl("span", "cronp-name", j.name || j.id));
      name.title = j.name || j.id;
      top.appendChild(cronEl("span", "cronp-sched" + (j.once ? " cronp-once" : ""), cronSched(j)));
      if (j.pending) top.appendChild(cronEl("span", "cronp-flag cronp-pend", capT("js.cron.pending", "대기 중", "pending")));
      if (j.dropped > 0) top.appendChild(cronEl("span", "cronp-flag cronp-drop", capT("js.cron.dropped", "누락 {0}", "{0} dropped", String(j.dropped))));
      var when = main.appendChild(cronEl("div", "cronp-when"));
      var next = cronNext(j), eta = when.appendChild(cronEl("span", "cronp-eta", cronEta(j, now)));
      cronEtas.push({ el: eta, job: j });
      if (next) when.appendChild(cronEl("span", "cronp-at", cronClock(next)));
      var last = cronTime(j.last_at);
      if (last) when.appendChild(cronEl("span", "cronp-last", capT("js.cron.last", "마지막 {0}", "last {0}", cronClock(last))));
      if (j.prompt) {
        var p = main.appendChild(cronEl("div", "cronp-prompt" + (cronExpanded[j.id] ? " open" : ""), j.prompt));
        p.setAttribute("role", "button");
        p.setAttribute("tabindex", "0");
        p.setAttribute("data-cron-id", j.id);
        p.setAttribute("aria-expanded", cronExpanded[j.id] ? "true" : "false");
        p.title = capT("js.cron.prompt.toggle", "클릭해 전체 프롬프트 보기", "Click to show the full prompt");
      }
      var del = li.appendChild(cronEl("button", "cronp-del"));
      del.type = "button";
      del.setAttribute("data-cron-id", j.id);
      del.disabled = !!cronBusy[j.id];
      var dl = capT("js.cron.delete", "길게 눌러 예약 취소: {0}", "Hold to cancel: {0}", j.name || j.id);
      del.setAttribute("aria-label", dl);
      del.title = dl;
      var x = capSvg("cron-x", CAP_X);
      if (x) del.appendChild(x);
    });
    cronEmpty.hidden = jobs.length > 0;
    cronListEl.hidden = jobs.length === 0;
  }
  function cronTick() {
    var now = Date.now();
    cronEtas.forEach(function (e) {
      var t = cronEta(e.job, now);
      if (e.el.textContent !== t) e.el.textContent = t;
    });
  }
  function cronShowErr(msg) {
    if (!cronErr) return;
    cronErr.textContent = msg;
    cronErr.hidden = !msg;
  }
  function cronFetch() {
    if (!cronOn || cronFetching) return;
    if (typeof sessionAuxiliaryReady === "function" && !sessionAuxiliaryReady("cron", cronFetch, cronIsOpen)) return;
    cronFetching = true;
    cronDirty = false;
    var gen = cronGen;
    fetch("/s/" + rid + "/cron", { credentials: "same-origin", cache: "no-store" }).then(function (r) {
      if (r.status === 401 || r.status === 403 || r.status === 404 || r.status === 405) return { denied: true };
      if (!r.ok) return null;
      return r.json();
    }).catch(function () { return null; }).then(function (body) {
      if (gen !== cronGen) return;
      cronFetching = false;
      if (body && body.denied) {
        cronOn = false;
      } else if (body && Array.isArray(body.jobs)) {
        cronJobs = body.jobs.filter(function (j) { return j && typeof j.id === "string" && j.id; });
        cronRev = typeof body.rev === "string" ? body.rev : "";
        cronLoaded = true;
      }
      cronRender();
      if (cronDirty) cronFetch();
    });
  }
  function cronRefresh() {
    if (cronFetching) cronDirty = true;
    else cronFetch();
  }
  // cronWake is the stream's `cron` event (dashboard-stream.js).
  function cronWake(rev) {
    if (!cronOn || (typeof rev === "string" && rev && rev === cronRev)) return;
    cronRefresh();
  }
  function cronDrop(id) {
    cronJobs = cronJobs.filter(function (j) { return j.id !== id; });
    delete cronExpanded[id];
  }
  function cronDelete(id) {
    if (!id || cronBusy[id]) return;
    cronBusy[id] = true;
    cronShowErr("");
    if (cronIsOpen) cronRenderPop();
    var gen = cronGen;
    fetch("/s/" + rid + "/cron/" + encodeURIComponent(id) + "/delete", {
      method: "POST", credentials: "same-origin", cache: "no-store",
      headers: { "Content-Type": "application/json" }, body: "{}"
    }).then(function (r) {
      if (!r.ok) return { failed: r.status };
      return r.json().catch(function () { return {}; });
    }).catch(function () { return { failed: 0 }; }).then(function (body) {
      if (gen !== cronGen) return;
      delete cronBusy[id];
      if (body && body.failed !== undefined) {
        cronShowErr(capT("js.cron.delete.failed", "예약을 취소하지 못했습니다", "Could not cancel the job") + (body.failed ? " (" + body.failed + ")" : ""));
        cronRender();
        return;
      }
      cronDrop(id);
      if (body && typeof body.rev === "string") cronRev = body.rev;
      cronRender();
      cronRefresh();
    });
  }

  cronOn = cronEnabled();
  cronRender();
  cronFetch();
  if (typeof onSessionReset === "function") onSessionReset(function () {
    cronGen++;
    cronFetching = false;
    cronDirty = false;
    cronLoaded = false;
    cronJobs = [];
    cronRev = "";
    cronExpanded = Object.create(null);
    cronBusy = Object.create(null);
    cronSetOpen(false);
    cronShowErr("");
  });
  if (typeof onSessionBoot === "function") onSessionBoot(function () {
    cronOn = cronEnabled();
    cronRender();
    cronFetch();
  });
