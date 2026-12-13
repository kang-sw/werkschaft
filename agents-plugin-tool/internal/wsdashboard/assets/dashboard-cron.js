// Composer scheduled-jobs (ws/cron) capsule: #cronbadge and its #cronpop list.
  // --- scheduled jobs (ws/cron) capsule --------------------------------------------
  // #cronbadge sits in .sbwrap just left of #ucmdbadge on hosted lead sessions:
  // a clock and the job count, dimmed at zero. It opens #cronpop, the job list
  // (GET /s/<rid>/cron), where a 1.5s hold cancels a job
  // (POST /s/<rid>/cron/<id>/delete). The stream's `cron` event re-reads it.
  // This fragment is the DOM adapter: the job text, list order and the
  // fetch/delete state (with the generation guard a session switch bumps) are
  // window.WsCronCapsuleModel (frontend/src/cron-capsule-model.ts), riding the
  // mention bundle. Without it (no frontend build) the capsule stays hidden.
  var CRON_MODEL = window.WsCronCapsuleModel || null;
  var cronState = CRON_MODEL ? CRON_MODEL.createState() : null;
  function cronT(key, arg) {
    if (typeof wsT !== "function") return key;
    return arg === undefined ? wsT(key) : wsT(key, arg);
  }
  function cronUnits() { return CRON_MODEL.durationUnits((doc.documentElement && doc.documentElement.lang) || ""); }
  var CAP_CLOCK = [["circle", Object.assign({ cx: "8", cy: "9", r: "5.25" }, CAP_LINE)], capLine("M8 6.5V9l1.75 1.25"), capLine("M2.25 3.75 4.25 2M13.75 3.75 11.75 2")];
  var CAP_X = [capLine("M4.5 4.5l7 7M11.5 4.5l-7 7")];
  var cronBadge = null, cronCnt = null, cronPop = null, cronHdN = null, cronListEl = null, cronEmpty = null, cronErr = null;
  var cronIsOpen = false, cronHold = null, cronTickLease = null, cronEtas = [];
  var cronExpanded = Object.create(null);
  function cronOn() { return !!(cronState && cronState.on); }
  function cronEnabled() {
    return !!(cronState && typeof composer !== "undefined" && composer && composer.getAttribute && composer.getAttribute("data-cexec") === "1" && rid && window.fetch);
  }
  function cronEl(tag, cls, text) {
    var n = doc.createElement(tag);
    if (cls) n.className = cls;
    if (text != null) n.textContent = text;
    return n;
  }
  function cronEnsureUI() {
    if (cronBadge || !cronOn()) return;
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
    cronPop.setAttribute("aria-label", cronT("js.cron.title"));
    cronPop.hidden = true;
    var hd = cronPop.appendChild(cronEl("div", "cronp-hd"));
    var title = hd.appendChild(cronEl("span", "cronp-title"));
    var tico = capSvg("cron-clock", CAP_CLOCK);
    if (tico) title.appendChild(tico);
    title.appendChild(cronEl("span", "", cronT("js.cron.title")));
    cronHdN = hd.appendChild(cronEl("span", "cronp-n", "0"));
    cronListEl = cronPop.appendChild(cronEl("ul", "cronp-list"));
    cronEmpty = cronPop.appendChild(cronEl("div", "cronp-empty", cronT("js.cron.empty")));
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
  // The 1 Hz ETA refresh is a lease interval: it runs only while the popover
  // is open and the document (or shell frame) is active, and catches up once
  // when it resumes.
  function cronTickSync() {
    if (!cronTickLease) {
      var L = window.wsActivityLease;
      if (!L || typeof L.register !== "function") return;
      cronTickLease = L.register({
        owner: "composer-cron", surface: "cron ETA tick",
        releaseCondition: "popover closed | document hidden",
        isActive: function () { return cronIsOpen; },
        onActive: function (meta) { cronTick(); meta.lease.setInterval(cronTick, 1000); }
      });
      return;
    }
    cronTickLease.sync(cronIsOpen ? "cron-open" : "cron-close");
  }
  function cronSetOpen(open) {
    if (!cronPop || open === cronIsOpen) return;
    cronIsOpen = open;
    cronPop.hidden = !open;
    cronBadge.setAttribute("aria-expanded", open ? "true" : "false");
    cronBadge.classList.toggle("idle", !open && cronState.jobs.length === 0);
    if (open) {
      if (!cronState.loaded && !cronState.fetching) cronFetch();
      cronRenderPop();
    } else {
      if (cronHold) cronHold.cancel();
      cronErr.hidden = true;
    }
    cronTickSync();
  }
  function cronRender() {
    if (!cronOn()) { if (cronBadge) { cronSetOpen(false); cronBadge.hidden = true; } return; }
    cronEnsureUI();
    if (!cronBadge) return;
    var n = cronState.jobs.length, count = String(n), wide = cronCnt.textContent.length !== count.length;
    cronBadge.hidden = false;
    cronBadge.classList.toggle("idle", n === 0 && !cronIsOpen);
    cronBadge.classList.toggle("active", n > 0);
    if (cronCnt.textContent !== count) cronCnt.textContent = count;
    var label = cronT("js.cron.badge", count);
    if (cronBadge.getAttribute("aria-label") !== label) { cronBadge.setAttribute("aria-label", label); cronBadge.title = label; }
    if (wide && typeof xhLayout === "function") xhLayout();
    if (cronIsOpen) cronRenderPop();
  }
  function cronRenderPop() {
    var now = Date.now(), units = cronUnits(), jobs = CRON_MODEL.sortJobs(cronState.jobs);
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
      top.appendChild(cronEl("span", "cronp-sched" + (j.once ? " cronp-once" : ""), CRON_MODEL.scheduleText(j, now, cronT)));
      if (j.pending) top.appendChild(cronEl("span", "cronp-flag cronp-pend", cronT("js.cron.pending")));
      if (j.dropped > 0) top.appendChild(cronEl("span", "cronp-flag cronp-drop", cronT("js.cron.dropped", String(j.dropped))));
      var when = main.appendChild(cronEl("div", "cronp-when"));
      var next = CRON_MODEL.nextFire(j), eta = when.appendChild(cronEl("span", "cronp-eta", CRON_MODEL.etaText(j, now, cronT, units)));
      cronEtas.push({ el: eta, job: j });
      if (next) when.appendChild(cronEl("span", "cronp-at", CRON_MODEL.clockText(next, now)));
      var last = CRON_MODEL.parseTime(j.last_at);
      if (last) when.appendChild(cronEl("span", "cronp-last", cronT("js.cron.last", CRON_MODEL.clockText(last, now))));
      if (j.prompt) {
        var p = main.appendChild(cronEl("div", "cronp-prompt" + (cronExpanded[j.id] ? " open" : ""), j.prompt));
        p.setAttribute("role", "button");
        p.setAttribute("tabindex", "0");
        p.setAttribute("data-cron-id", j.id);
        p.setAttribute("aria-expanded", cronExpanded[j.id] ? "true" : "false");
        p.title = cronT("js.cron.prompt.toggle");
      }
      var del = li.appendChild(cronEl("button", "cronp-del"));
      del.type = "button";
      del.setAttribute("data-cron-id", j.id);
      del.disabled = cronState.isBusy(j.id);
      var dl = cronT("js.cron.delete", j.name || j.id);
      del.setAttribute("aria-label", dl);
      del.title = dl;
      var x = capSvg("cron-x", CAP_X);
      if (x) del.appendChild(x);
    });
    cronEmpty.hidden = jobs.length > 0;
    cronListEl.hidden = jobs.length === 0;
  }
  function cronTick() {
    var now = Date.now(), units = cronUnits();
    cronEtas.forEach(function (e) {
      var t = CRON_MODEL.etaText(e.job, now, cronT, units);
      if (e.el.textContent !== t) e.el.textContent = t;
    });
  }
  function cronShowErr(msg) {
    if (!cronErr) return;
    cronErr.textContent = msg;
    cronErr.hidden = !msg;
  }
  function cronFetch() {
    if (!cronOn() || cronState.fetching) return;
    if (typeof sessionAuxiliaryReady === "function" && !sessionAuxiliaryReady("cron", cronFetch, cronIsOpen)) return;
    var token = cronState.beginFetch();
    if (token === null) return;
    fetch("/s/" + rid + "/cron", { credentials: "same-origin", cache: "no-store" }).then(function (r) {
      if (CRON_MODEL.deniedStatus(r.status)) return { kind: "denied" };
      if (!r.ok) return { kind: "error" };
      return r.json().then(function (body) { return { kind: "ok", body: body }; });
    }).catch(function () { return { kind: "error" }; }).then(function (outcome) {
      var res = cronState.finishFetch(token, outcome);
      if (res.stale) return;
      cronRender();
      if (res.refetch) cronFetch();
    });
  }
  function cronRefresh() {
    if (cronState && cronState.refresh()) cronFetch();
  }
  // cronWake is the stream's `cron` event (dashboard-stream.js).
  function cronWake(rev) {
    if (cronState && cronState.wake(rev)) cronRefresh();
  }
  function cronDelete(id) {
    if (!cronState) return;
    var token = cronState.beginDelete(id);
    if (token === null) return;
    cronShowErr("");
    if (cronIsOpen) cronRenderPop();
    fetch("/s/" + rid + "/cron/" + encodeURIComponent(id) + "/delete", {
      method: "POST", credentials: "same-origin", cache: "no-store",
      headers: { "Content-Type": "application/json" }, body: "{}"
    }).then(function (r) {
      if (!r.ok) return { ok: false, status: r.status };
      return r.json().catch(function () { return {}; }).then(function (body) { return { ok: true, body: body }; });
    }).catch(function () { return { ok: false, status: 0 }; }).then(function (outcome) {
      var res = cronState.finishDelete(token, id, outcome);
      if (res === "stale") return;
      if (res === "failed") {
        cronShowErr(cronT("js.cron.delete.failed") + (outcome.status ? " (" + outcome.status + ")" : ""));
        cronRender();
        // The row may be gone already (a 404) or changed: re-read the list.
        cronRefresh();
        return;
      }
      delete cronExpanded[id];
      cronRender();
      cronRefresh();
    });
  }

  if (cronState) cronState.setEnabled(cronEnabled());
  cronRender();
  cronFetch();
  if (typeof onSessionReset === "function") onSessionReset(function () {
    if (!cronState) return;
    cronState.reset();
    cronExpanded = Object.create(null);
    cronSetOpen(false);
    cronShowErr("");
    // The badge drops the previous lead's count even with the popover closed.
    cronRender();
  });
  if (typeof onSessionBoot === "function") onSessionBoot(function () {
    if (cronState) cronState.setEnabled(cronEnabled());
    cronRender();
    cronFetch();
  });
