/* app.js — UI + state for the Alarm History popover. Talks only to window.MockApi. */
(function () {
  "use strict";
  var api = window.MockApi;
  var $ = function (id) { return document.getElementById(id); };
  var root = document.documentElement;
  var win = $("win"), btn = $("ah-btn"), pop = $("ah-pop"), list = $("ah-list"), toast = $("ah-toast");

  var state = { open: false, filter: "all", hideRead: false, status: "idle", error: "", data: null, fresh: {}, toastTimer: 0, summary: null };

  function esc(s) { return String(s == null ? "" : s).replace(/[&<>"']/g, function (c) { return { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]; }); }
  function rel(iso) {
    var d = Math.max(0, Date.now() - Date.parse(iso)), m = Math.floor(d / 6e4);
    if (m < 1) return "방금";
    if (m < 60) return m + "분 전";
    var h = Math.floor(m / 60); if (h < 24) return h + "시간 전";
    return Math.floor(h / 24) + "일 전";
  }

  /* ---------- trigger button (always reflects the *unfiltered* summary) ---------- */
  function renderTrigger(sum) {
    var u = sum.unread_count, a = sum.unread_alarm_count, armed = sum.armed_count;
    btn.dataset.state = u === 0 ? "none" : a > 0 ? "alarm" : "normal";
    var b = $("ah-badge");
    b.hidden = u === 0; b.textContent = u > 99 ? "99+" : String(u);
    $("ah-armed").hidden = armed === 0;
    btn.title = btn.ariaLabel = "알람 이력" + (u ? " · 미확인 " + u + (a ? " (긴급 " + a + ")" : "") : "") + (armed ? " · 예약 " + armed : "");
    btn.setAttribute("aria-label", btn.title);
  }
  function refreshSummary() {
    return api.getHistory({ filter: "all", limit: 200 }).then(function (r) { state.summary = r; renderTrigger(r); return r; }).catch(function () {});
  }

  /* ---------- popover ---------- */
  function itemHtml(a) {
    var s = a.session, alarmUrg = a.urgency === "alarm", isUA = a.kind === "user_alarm";
    var badge = isUA
      ? '<span class="ah-badge-u ' + (a.event === "fired" ? "alarm" : "muted") + '">' + { fired: "발화", cancelled: "취소", armed: "예약" }[a.event] + "</span>"
      : '<span class="ah-badge-u ' + (alarmUrg ? "alarm" : "") + '">' + (alarmUrg ? "긴급" : "일반") + "</span>";
    // cancel pill is a sibling of the row button (no nested interactive controls)
    var cancel = isUA && a.event === "armed" ? '<button type="button" class="ah-cancel" data-cancel="' + esc(a.alarm_id) + '" title="예약 알람 취소">취소</button>' : "";
    return '<div role="listitem" class="ah-li"><button type="button" class="ah-it ' + (a.read ? "read" : "") + (state.fresh[a.alert_id] ? " fresh" : "") + '" data-id="' + esc(a.alert_id) + '" data-urg="' + a.urgency + '" data-kind="' + a.kind + '" data-event="' + esc(a.event || "") + '">' +
      '<div class="ah-l1"><span class="ah-dot" aria-label="미확인"></span><span class="ah-it-t">' + esc(a.title) + "</span>" + badge + '<span class="ah-time" title="' + esc(a.created_at) + '">' + rel(a.created_at) + "</span></div>" +
      '<p class="ah-msg">' + esc(a.message) + "</p>" +
      (a.condition ? '<span class="ah-cond" title="' + esc(a.condition) + '">⏱ ' + esc(a.condition) + "</span>" : "") +
      '<div class="ah-l3"><span class="ah-chip s">' + esc(s.label) + "</span>" +
      '<span class="ah-chip b" title="' + esc(s.worktree + " / " + s.branch) + '">' + esc(s.worktree) + " / " + esc(s.branch.replace(/^impl\/develop\//, "")) + "</span>" +
      (a.topic ? '<span class="ah-chip t" title="토픽 이동">' + esc(a.topic) + "</span>" : "") + "</div></button>" + cancel + "</div>";
  }
  // cancel control sits outside the row button (no nested interactive); overlay it via wrapper below
  function renderList() {
    var d = state.data;
    if (state.status === "loading" && !d) { list.innerHTML = '<div class="ah-skel"></div><div class="ah-skel"></div><div class="ah-skel"></div>'; return; }
    if (state.status === "error") {
      list.innerHTML = '<div class="ah-err"><b>이력을 불러오지 못했습니다</b><span>' + esc(state.error) + '</span><button type="button" class="ah-act" id="ah-retry">다시 시도</button></div>'; return;
    }
    var items = d.alerts.filter(function (a) { return !(state.hideRead && a.read); });
    if (!items.length) {
      var msg = state.filter === "all" && d.total === 0 ? ["알람 이력이 없습니다", "call_user 알림과 예약 알람 이벤트가 여기에 모입니다."] : ["조건에 맞는 항목이 없습니다", "다른 필터를 선택해 보세요."];
      list.innerHTML = '<div class="ah-empty"><svg class="i" viewBox="0 0 24 24"><path d="M6 8a6 6 0 0 1 12 0c0 7 3 9 3 9H3s3-2 3-9"/><path d="M10.3 21a1.94 1.94 0 0 0 3.4 0"/><path d="M3 3l18 18"/></svg><b>' + msg[0] + "</b><span>" + msg[1] + "</span></div>"; return;
    }
    list.innerHTML = items.map(itemHtml).join("");
  }
  function renderHeader() {
    var d = state.data || state.summary; if (!d) return;
    var up = $("ah-unread-pill"), u = d.unread_count;
    up.textContent = u + " 미확인"; up.className = "ah-pill " + (u === 0 ? "zero" : d.unread_alarm_count ? "alarm" : "");
    var ap = $("ah-armed-pill"); ap.hidden = !d.armed_count; ap.textContent = "⏱ 예약 " + d.armed_count;
    $("ah-readall").disabled = u === 0;
    $("ah-ret").textContent = "최근 " + d.retention.max_items + "건 · " + d.retention.max_days + "일 보관";
    $("ah-hide-read").textContent = state.hideRead ? "읽은 항목 표시" : "읽은 항목 숨기기";
    $("ah-clear").disabled = d.total === 0;
    pop.querySelectorAll(".ah-f").forEach(function (f) { f.setAttribute("aria-pressed", String(f.dataset.f === state.filter)); });
  }
  function load(showSkel) {
    if (showSkel) { state.status = "loading"; state.data = null; renderList(); }
    return api.getHistory({ filter: state.filter, limit: 200 }).then(function (r) {
      state.status = "ok"; state.data = r; state.summary = state.filter === "all" ? r : state.summary;
      renderHeader(); renderList();
      if (state.filter === "all") renderTrigger(r); else refreshSummary();
    }).catch(function (e) { state.status = "error"; state.error = e.message; renderList(); });
  }

  function place() {
    var w = $("dwrap").getBoundingClientRect(), b = btn.getBoundingClientRect();
    var pw = pop.offsetWidth || 408, left = b.left - w.left + b.width / 2 - pw / 2;
    left = Math.max(8, Math.min(left, w.width - pw - 8));
    pop.style.left = left + "px";
  }
  function setOpen(v) {
    state.open = v; pop.hidden = !v; btn.setAttribute("aria-expanded", String(v));
    root.classList.toggle("ah-pop-open", v);
    if (v) { place(); load(true); pop.focus({ preventScroll: true }); }
  }
  btn.addEventListener("click", function (e) { e.stopPropagation(); setOpen(!state.open); });
  document.addEventListener("click", function (e) { if (state.open && !pop.contains(e.target) && !btn.contains(e.target)) setOpen(false); });
  document.addEventListener("keydown", function (e) { if (e.key === "Escape" && state.open) { setOpen(false); btn.focus(); } });
  window.addEventListener("resize", function () { if (state.open) place(); });

  pop.querySelectorAll(".ah-f").forEach(function (f) { f.addEventListener("click", function () { state.filter = f.dataset.f; load(true); }); });
  $("ah-readall").addEventListener("click", function () { api.markRead({ all: true }).then(function () { return load(false); }); });
  $("ah-hide-read").addEventListener("click", function () { state.hideRead = !state.hideRead; renderHeader(); if (state.data) renderList(); });
  $("ah-clear").addEventListener("click", function () {
    api.clear({}).then(function (r) { showToast("이력 비움 · " + r.removed + "건 삭제 (예약 알람은 유지)"); return load(true); });
  });
  list.addEventListener("click", function (e) {
    if (e.target.id === "ah-retry") { load(true); return; }
    var c = e.target.closest("[data-cancel]");
    if (c) { api.cancelAlarm(c.dataset.cancel).then(function () { showToast("예약 알람 취소: " + c.dataset.cancel); return load(false); }); return; }
    var it = e.target.closest(".ah-it"); if (!it) return;
    var a = state.data.alerts.filter(function (x) { return x.alert_id === it.dataset.id; })[0]; if (!a) return;
    var go = function () { showToast("세션 이동: " + a.session.label + (a.topic ? " · 토픽: " + a.topic : ""), a.urgency); };
    if (!a.read) api.markRead({ ids: [a.alert_id] }).then(function () { go(); return load(false); }); else go();
  });

  /* ---------- toast ---------- */
  function showToast(msg, urg) {
    toast.textContent = msg; toast.dataset.urg = urg || "normal"; toast.hidden = false;
    clearTimeout(state.toastTimer); state.toastTimer = setTimeout(function () { toast.hidden = true; }, 3200);
  }

  /* ---------- SSE user-alert arrival ---------- */
  api.onUserAlert(function (p) {
    state.fresh[p.alert_id] = true;
    showToast((p.urgency === "alarm" ? "긴급 · " : "") + p.title + " — " + p.session.label, p.urgency);
    if (state.open) load(false); else refreshSummary();
    setTimeout(function () { delete state.fresh[p.alert_id]; }, 1600);
  });

  /* ---------- preview controls ---------- */
  var note = $("pv-note");
  function updateNote() {
    var vp = win.dataset.vp, md = win.dataset.mode;
    note.textContent = (md === "desktop" ? "Desktop: 두 개의 빈 .tb-drag 형제만 app-region:drag. 벨·검색 필은 .top-center 안에 있으며 no-drag 펀치아웃이 없습니다." : "Web: .tb-drag는 visibility:hidden (드래그존 표시 시 점선은 비활성 영역을 의미).") +
      "  ·  " + (vp === "narrow" ? "좁은 화면(≤720px 상당): 검색 필이 26px 아이콘으로 축소되고 벨은 바로 오른쪽에 유지됩니다." : "검색 필 바로 오른쪽(6px 간격)에 벨 배치.");
  }
  function seg(name, fn) {
    var g = document.querySelector('[data-ctl="' + name + '"]');
    g.addEventListener("click", function (e) {
      var b = e.target.closest("button"); if (!b) return;
      g.querySelectorAll("button").forEach(function (x) { x.setAttribute("aria-pressed", String(x === b)); });
      fn(b.dataset.v);
    });
  }
  seg("theme", function (v) { if (v === "light") root.setAttribute("data-theme", "light"); else root.removeAttribute("data-theme"); });
  seg("vp", function (v) { win.dataset.vp = v; updateNote(); if (state.open) setTimeout(place, 0); });
  seg("mode", function (v) { win.dataset.mode = v; if (v === "desktop") root.setAttribute("data-desktop-titlebar", "win"); else root.removeAttribute("data-desktop-titlebar"); updateNote(); if (state.open) setTimeout(place, 0); });
  seg("scn", function (v) { api.setScenario(v); state.hideRead = false; refreshSummary().then(function () { if (state.open) load(true); }); });
  $("pv-inject-n").addEventListener("click", function () { api.emitUserAlert("normal"); });
  $("pv-inject-a").addEventListener("click", function () { api.emitUserAlert("alarm"); });
  $("pv-fail").addEventListener("click", function () { api.setFailNext(); showToast("다음 API 요청이 503으로 실패합니다 — 팝오버를 열거나 필터를 바꿔 보세요."); });
  $("pv-drag").addEventListener("click", function (e) {
    var on = win.dataset.dragdbg !== "1"; win.dataset.dragdbg = on ? "1" : "0"; e.currentTarget.setAttribute("aria-pressed", String(on)); e.currentTarget.classList.toggle("act", on);
  });

  root.setAttribute("data-desktop-titlebar", "win");
  updateNote();
  refreshSummary();
  setInterval(function () { if (state.open && state.data) renderList(); }, 30000);
})();
