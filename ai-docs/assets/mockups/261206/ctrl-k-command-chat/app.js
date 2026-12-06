/* UI + state only. All data comes from window.CqApi (mock-api.js). */
(function () {
  var api = window.CqApi;
  var $ = function (id) { return document.getElementById(id); };
  var PREFIXES = "?>@:#/\"!";
  var el = { scrim: $("cq-scrim"), inp: $("cq-in"), mode: $("cq-mode"), chips: $("cq-chips"), vchat: $("v-chat"), vsearch: $("v-search"),
    quick: $("quick"), ask: $("askbar"), chat: $("chat"), slist: $("slist"), sprev: $("sprev"), foot: $("cq-foot"), body: $("cq-body"),
    tierBtn: $("tier-btn"), tierLbl: $("tier-lbl"), tierMenu: $("tier-menu"), tierMem: $("tier-mem"), toast: $("toast") };
  var S = { open: false, input: "hybrid", sel: -1, items: [], token: 0, busy: false, view: "" };

  function esc(s) { return String(s).replace(/[&<>"]/g, function (c) { return { "&": "&amp;", "<": "&lt;", ">": "&gt;", "\"": "&quot;" }[c]; }); }
  function fmt(s) { return esc(s).replace(/`([^`]+)`/g, "<code>$1</code>"); }
  function hl(s, q) {
    var out = esc(s);
    String(q || "").split(/\s+/).filter(Boolean).forEach(function (t) {
      out = out.replace(new RegExp("(" + t.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + ")(?![^<]*>)", "ig"), "<mark>$1</mark>");
    });
    return out;
  }
  function toast(msg) { el.toast.textContent = msg; el.toast.hidden = false; clearTimeout(toast.t); toast.t = setTimeout(function () { el.toast.hidden = true; }, 2200); }

  /* ---------- open / close ---------- */
  function openModal() { S.open = true; el.scrim.hidden = false; document.body.removeAttribute("data-closed"); render(); el.inp.focus(); scrollChat(); }
  function closeModal() { S.open = false; el.scrim.hidden = true; el.tierMenu.hidden = true; document.body.setAttribute("data-closed", ""); }
  function toggle() { S.open ? closeModal() : openModal(); }

  /* ---------- tier picker ---------- */
  function tierLabel() {
    var p = api.getHarness();
    return p ? "📌 " + p + " · small" : "현재 리드 (" + api.lead.harness + " · " + api.lead.tier + ")";
  }
  function renderTier() {
    el.tierLbl.textContent = tierLabel();
    var p = api.getHarness(), h = "";
    h += '<button data-h="" class="' + (!p ? "on" : "") + '" role="menuitem"><span>현재 리드 (' + api.lead.harness + ' · small)</span><span>' + (!p ? "✓" : "") + "</span></button><div class='sep'></div>";
    api.harnesses.forEach(function (n) { h += '<button data-h="' + n + '" class="' + (p === n ? "on" : "") + '" role="menuitem"><span>' + n + " · small</span><span>" + (p === n ? "✓ 고정" : "") + "</span></button>"; });
    el.tierMenu.innerHTML = h;
  }
  el.tierBtn.addEventListener("click", function (e) { e.stopPropagation(); el.tierMenu.hidden = !el.tierMenu.hidden; });
  el.tierMenu.addEventListener("click", function (e) {
    var b = e.target.closest("button"); if (!b) return;
    api.setHarness(b.dataset.h || null); renderTier(); el.tierMenu.hidden = true;
    el.tierMem.textContent = b.dataset.h ? "마지막 선택 기억됨" : "현재 리드를 따릅니다"; el.tierMem.hidden = false;
    clearTimeout(renderTier.t); renderTier.t = setTimeout(function () { el.tierMem.hidden = true; }, 2200);
    el.inp.focus();
  });
  document.addEventListener("click", function (e) { if (!e.target.closest(".cq-tier")) el.tierMenu.hidden = true; });

  /* ---------- chips ---------- */
  api.prefixes.forEach(function (x) {
    var b = document.createElement("button"); b.className = "chip"; b.dataset.p = x.p; b.title = x.desc;
    b.innerHTML = "<b>" + esc(x.p) + "</b>" + esc(x.chip.slice(2)); el.chips.appendChild(b);
  });
  el.chips.addEventListener("click", function (e) {
    var b = e.target.closest(".chip"); if (!b) return;
    setInput(b.dataset.p); // chip always morphs into Search Mode
  });
  function setInput(v) { el.inp.value = v; el.inp.focus(); el.inp.setSelectionRange(v.length, v.length); render(); }

  /* ---------- mode pill ---------- */
  function setPill(prefix) {
    var chat = !prefix, ml = el.mode.querySelector(".ml"), mi = el.mode.querySelector(".mi");
    var info = api.prefixes.filter(function (x) { return x.p === prefix; })[0];
    var next = chat ? "미니 어시스턴트" : "검색 · " + prefix + " " + info.label;
    if (el.mode.dataset.m === (chat ? "chat" : "search") && ml.textContent === next) return;
    el.mode.dataset.m = chat ? "chat" : "search"; mi.textContent = chat ? "💬" : "🔍";
    ml.textContent = next; ml.style.animation = "none"; void ml.offsetWidth; ml.style.animation = "";
    el.inp.placeholder = chat ? "질문하거나 ? > @ : # / \" ! 로 검색…" : "검색어 입력 (Backspace로 채팅 복귀)";
    Array.prototype.forEach.call(el.chips.children, function (c) { c.classList.toggle("on", c.dataset.p === prefix); });
  }

  /* ---------- footer ---------- */
  function setFoot(kind) {
    var f = {
      chat: "<span><kbd>Enter</kbd>에이전트 질문</span><span><kbd>? &gt; @ : # / \" !</kbd>검색 전환</span><span><kbd>Esc</kbd>닫기</span>",
      hybrid: "<span><kbd>↑</kbd><kbd>↓</kbd>빠른 일치</span><span><kbd>Enter</kbd>선택 이동 / 선택 없으면 질문</span><span><kbd>Esc</kbd>닫기</span>",
      search: "<span><kbd>↑</kbd><kbd>↓</kbd>이동</span><span><kbd>Enter</kbd>실행</span><span><kbd>⌫</kbd>접두어 지우면 채팅 복귀</span><span><kbd>Esc</kbd>닫기</span>"
    };
    el.foot.innerHTML = f[kind];
  }

  /* ---------- render ---------- */
  function render() {
    var v = el.inp.value, prefix = PREFIXES.indexOf(v.charAt(0)) >= 0 && v.length ? v.charAt(0) : "";
    setPill(prefix);
    S.sel = -1;
    if (prefix) { showView("search"); setFoot("search"); runSearch(prefix, v.slice(1)); return; }
    showView("chat");
    var text = v.trim(), hybrid = S.input === "hybrid";
    el.ask.hidden = !text;
    if (text) el.ask.innerHTML = "<b>↵ Enter</b>로 " + esc(api.getHarness() || api.lead.harness) + " small 에이전트에게 질문: <span class='q'>\"" + esc(text) + "\"</span>";
    S.items = [];
    if (text && hybrid) {
      var r = api.quick(text); S.items = r.items;
      el.quick.hidden = false; renderQuick();
    } else el.quick.hidden = true;
    setFoot(text ? (hybrid ? "hybrid" : "chat") : "chat");
    updateAsk();
  }
  function showView(name) {
    if (S.view === name) return; S.view = name;
    el.vchat.hidden = name !== "chat"; el.vsearch.hidden = name !== "search";
    if (name === "chat") scrollChat();
  }
  function renderQuick() {
    var h = '<div class="lbl">⚡ 빠른 일치 (토픽 타이틀 우선)</div>';
    if (!S.items.length) h += '<div class="s" style="padding:4px 8px;color:var(--wb-muted-fg)">일치 없음 — Enter로 에이전트에게 물어보세요</div>';
    S.items.forEach(function (it, i) {
      h += '<button class="row' + (i === S.sel ? " sel" : "") + '" data-i="' + i + '"><span class="ic">' + (it.kind === "topic" ? "▤" : it.kind === "panel" ? "▦" : "?") + '</span><span class="tx"><div class="t">' + (it.kind === "ask" ? "(" + it.id + ") " : "") + hl(it.title, el.inp.value) + '</div><div class="s">' + esc(it.kindLabel + " · " + it.sub) + '</div></span><span class="badge ' + (it.tone || "") + '">' + esc(it.status) + "</span></button>";
    });
    el.quick.innerHTML = h;
  }
  function updateAsk() { el.ask.classList.toggle("sel", S.sel < 0 && !el.ask.hidden); }

  /* search */
  function runSearch(prefix, q) {
    var tok = ++S.token;
    api.search(prefix, q).then(function (r) {
      if (tok !== S.token) return;
      S.items = []; var h = "";
      r.groups.forEach(function (g) {
        h += '<div class="lbl">' + esc(g.label) + "</div>";
        g.items.forEach(function (it) {
          var i = S.items.push(it) - 1;
          h += '<button class="row" data-i="' + i + '"><span class="ic">' + esc(it.icon || "·") + '</span><span class="tx"><div class="t">' + hl(it.title, it.hl) + '</div><div class="s">' + hl(it.sub || "", it.hl) + "</div></span>" +
            (it.status ? '<span class="badge ' + (it.tone || "") + '">' + esc(it.status) + "</span>" : "") + (it.keys ? "<kbd>" + esc(it.keys) + "</kbd>" : "") + "</button>";
        });
      });
      el.slist.innerHTML = h || '<div class="empty">결과 없음</div>';
      S.sel = S.items.length ? 0 : -1; markSel();
    });
  }
  function markSel() {
    var rows = (S.view === "search" ? el.slist : el.quick).querySelectorAll(".row");
    Array.prototype.forEach.call(rows, function (r) { r.classList.toggle("sel", +r.dataset.i === S.sel); });
    var cur = S.items[S.sel];
    if (S.view === "search") {
      el.sprev.textContent = cur ? cur.preview : "";
      var s = el.slist.querySelector(".row.sel"); if (s) s.scrollIntoView({ block: "nearest" });
    }
    updateAsk();
  }

  /* ---------- activation ---------- */
  function jump(kind, id) {
    var map = { "rig-studio-wave1": 1, "skybox-scenery": 1, "ctrl-k-rework": 1, "inbox-rail-fix": 1 };
    closeModal();
    var t = map[id] ? document.querySelector('.topic[data-id="' + id + '"]') : null;
    if (t) { t.classList.add("flash"); t.scrollIntoView({ block: "nearest" }); setTimeout(function () { t.classList.remove("flash"); }, 1600); }
    toast("이동 → " + kind + " " + id);
  }
  function activate(it) {
    if (!it) return;
    if (it.kind === "prefix") return setInput(it.id);
    if (it.kind === "cmd") {
      if (it.id === "c2") { toggleTheme(); toast("테마를 전환했습니다"); closeModal(); return; }
      closeModal(); return toast("커맨드 실행: " + it.title);
    }
    if (it.kind === "topic" || it.kind === "panel" || it.kind === "ask" || it.kind === "entry") {
      return jump(it.kind, it.kind === "panel" ? (it.sub || it.id) : it.id);
    }
    closeModal(); toast("열기: " + it.title.slice(0, 48));
  }
  el.slist.addEventListener("click", function (e) { var r = e.target.closest(".row"); if (r) { S.sel = +r.dataset.i; markSel(); activate(S.items[S.sel]); } });
  el.slist.addEventListener("mousemove", function (e) { var r = e.target.closest(".row"); if (r && S.sel !== +r.dataset.i) { S.sel = +r.dataset.i; markSel(); } });
  el.quick.addEventListener("click", function (e) { var r = e.target.closest(".row"); if (r) activate(S.items[+r.dataset.i]); });
  el.ask.addEventListener("click", function () { sendPrompt(); });

  /* ---------- chat ---------- */
  function refHtml(refs) { return refs && refs.length ? '<div class="refs">' + refs.map(function (r) { return '<button class="rf" data-k="' + r[0] + '" data-id="' + esc(r[1]) + '" title="&lt;wref&gt; ' + r[0] + '">' + esc(r[1]) + "</button>"; }).join("") + "</div>" : ""; }
  function digestHtml(d) {
    if (!d) return "";
    if (d.sent) return '<div class="dg sent"><div class="h">🔒 자기 세션 리드 전용 메일 발송 완료 (id:' + esc(d.id || api.lead.session) + ')<span class="lock">수신자 제한: 현재 리드만</span></div><div class="sub">' + esc(d.subject) + '</div><div class="bd">' + esc(d.body) + "</div></div>";
    return '<div class="dg"><div class="h">✉ 리드에게 다이제스트 메일 미리보기<span class="lock">수신자 제한: 현재 리드만</span></div><div class="sub">' + esc(d.subject) + '</div><div class="bd">' + esc(d.body) + '</div><button class="dgbtn">리드에게 다이제스트 메일 전송</button></div>';
  }
  function msgHtml(m) {
    return '<div class="msg ' + m.role + '"><div class="meta">' + (m.role === "user" ? "나" : "small 에이전트") + " · " + esc(m.at || "") + '</div><div class="bd">' + fmt(m.text) + "</div>" + refHtml(m.refs) + digestHtml(m.digest) + "</div>";
  }
  function renderChat() { el.chat.innerHTML = api.history().map(msgHtml).join(""); }
  function scrollChat() { requestAnimationFrame(function () { el.body.scrollTop = el.body.scrollHeight; }); }
  function now() { var d = new Date(); return ("0" + d.getHours()).slice(-2) + ":" + ("0" + d.getMinutes()).slice(-2); }

  el.chat.addEventListener("click", function (e) {
    var rf = e.target.closest(".rf"); if (rf) return jump(rf.dataset.k, rf.dataset.id.replace(/[()]/g, ""));
    var b = e.target.closest(".dgbtn"); if (!b) return;
    var card = b.closest(".dg"), msg = card._msg; doSend(card, msg, b);
  });
  function doSend(card, msg, btn) {
    if (btn) { btn.disabled = true; btn.textContent = "전송 중…"; }
    api.sendDigest(msg.digest).then(function (r) {
      msg.digest.sent = true; msg.digest.id = r.id;
      var tmp = document.createElement("div"); tmp.innerHTML = digestHtml(msg.digest);
      card.replaceWith(tmp.firstChild); scrollChat();
    });
  }

  function sendPrompt() {
    var text = el.inp.value.trim(); if (!text || S.busy) return;
    S.busy = true; el.inp.value = ""; render();
    var um = { role: "user", text: text, at: now() }; api.pushHistory(um);
    el.chat.insertAdjacentHTML("beforeend", msgHtml(um));
    var wrap = document.createElement("div"); wrap.className = "msg agent";
    wrap.innerHTML = '<div class="meta">small 에이전트 · 읽기 전용 확인 중…</div><div class="bd"></div>';
    el.chat.appendChild(wrap); var bd = wrap.querySelector(".bd"); bd.innerHTML = '<span class="typing"></span>'; scrollChat();
    api.ask(text, { harness: api.getHarness() }).then(function (r) {
      if (!r.ok) { wrap.classList.add("err"); bd.textContent = "⚠ " + r.error.message; wrap.querySelector(".meta").textContent = "오류 · " + r.error.code; S.busy = false; return; }
      var acc = ""; bd.textContent = "";
      wrap.querySelector(".meta").textContent = r.harness + " · " + r.tier + " · " + now();
      return r.stream(function (c) { acc += c; bd.innerHTML = fmt(acc) + '<span class="typing"></span>'; scrollChat(); }).then(function () {
        var m = { role: "agent", at: now(), text: acc, refs: r.refs, digest: r.digest };
        bd.innerHTML = fmt(acc); wrap.insertAdjacentHTML("beforeend", refHtml(r.refs));
        if (r.digest) {
          var tmp = document.createElement("div"); tmp.innerHTML = digestHtml(r.digest); var card = tmp.firstChild; card._msg = m; wrap.appendChild(card);
          if (r.digest.auto) doSend(card, m, null);
        }
        api.pushHistory(m); S.busy = false; scrollChat();
      });
    });
  }

  /* ---------- keyboard ---------- */
  el.inp.addEventListener("input", render);
  document.addEventListener("keydown", function (e) {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") { e.preventDefault(); toggle(); return; }
    if (!S.open) return;
    if (e.key === "Escape") { e.preventDefault(); if (!el.tierMenu.hidden) el.tierMenu.hidden = true; else closeModal(); return; }
    if (document.activeElement && document.activeElement.closest(".tier-menu")) return;
    var n = S.items.length, search = S.view === "search";
    if (e.key === "ArrowDown") { e.preventDefault(); S.sel = Math.min(S.sel + 1, n - 1); markSel(); }
    else if (e.key === "ArrowUp") { e.preventDefault(); S.sel = Math.max(S.sel - 1, search ? 0 : -1); markSel(); }
    else if (e.key === "Enter") {
      e.preventDefault();
      if (S.sel >= 0 && S.items[S.sel]) activate(S.items[S.sel]); else if (!search) sendPrompt();
    }
  });
  el.scrim.addEventListener("mousedown", function (e) { if (e.target === el.scrim) closeModal(); });

  /* ---------- mockup bar ---------- */
  function toggleTheme() { var r = document.documentElement; r.dataset.theme = r.dataset.theme === "dark" ? "light" : "dark"; }
  $("mk-theme").addEventListener("click", toggleTheme);
  $("mk-open").addEventListener("click", openModal);
  $("mk-mode").addEventListener("click", function (e) {
    var b = e.target.closest("button"); if (!b) return; S.input = b.dataset.v;
    Array.prototype.forEach.call($("mk-mode").children, function (x) { x.classList.toggle("on", x === b); });
    if (S.open) { render(); el.inp.focus(); }
  });

  renderTier(); renderChat(); openModal();
})();
