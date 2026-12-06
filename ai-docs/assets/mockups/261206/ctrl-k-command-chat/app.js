/* UI + state only. All data comes from window.CqApi (mock-api.js).
 * Markup uses real production classes: .ccomp/.cc-*, .uc-item.ucmd-card/.uc-row/.uc-body, .conv/.msg/.bub, .d-turn. */
(function () {
  var api = window.CqApi;
  var $ = function (id) { return document.getElementById(id); };
  var PREFIXES = "?>@:#/\"!";
  var el = { scrim: $("cq-scrim"), inp: $("cc-in"), send: $("cc-send"), pfx: $("ck-pfx"), pfxL: $("ck-pfx-l"), chips: $("ck-chips"),
    vchat: $("v-chat"), vsearch: $("v-search"), quickWrap: $("quick-wrap"), quick: $("quick"), ask: $("askbar"), chat: $("chat"), fbody: $("ck-fbody"),
    slist: $("slist"), sprev: $("sprev"), foot: $("cq-foot"), emb: $("cc-emb"), name: $("cc-name"), effort: $("cc-effort"), hint: $("cc-hint"),
    harness: $("cc-harness"), model: $("cc-model"), pick: $("cc-pick"), toast: $("toast"), src: $("ck-src") };
  var S = { open: false, sel: -1, items: [], token: 0, busy: false, view: "", ctl: null };

  var ICON = {
    send: '<svg class="i" viewBox="0 0 24 24" width="17" height="17" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 19V5M5 12l7-7 7 7"/></svg>',
    stop: '<svg class="i" viewBox="0 0 24 24" width="17" height="17" fill="currentColor"><rect x="6" y="6" width="12" height="12" rx="2.5"/></svg>',
    chev: '<svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M9 6l6 6-6 6"/></svg>',
    chevd: '<svg class="i" viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M6 9l6 6 6-6"/></svg>',
    check: '<svg class="i" viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12.5l4.5 4.5L19 7"/></svg>',
    go: '<svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12h12M13 6l6 6-6 6"/></svg>'
  };

  function esc(s) { return String(s).replace(/[&<>"]/g, function (c) { return { "&": "&amp;", "<": "&lt;", ">": "&gt;", "\"": "&quot;" }[c]; }); }
  function fmt(s) { return esc(s).replace(/`([^`]+)`/g, "<code>$1</code>"); }
  function hl(s, q) {
    var out = esc(s);
    String(q || "").split(/\s+/).filter(Boolean).forEach(function (t) {
      out = out.replace(new RegExp("(" + esc(t).replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + ")(?![^<]*>)", "ig"), "<mark>$1</mark>");
    });
    return out;
  }
  function toast(msg) { el.toast.textContent = msg; el.toast.hidden = false; clearTimeout(toast.t); toast.t = setTimeout(function () { el.toast.hidden = true; }, 2200); }
  function now() { var d = new Date(); return ("0" + d.getHours()).slice(-2) + ":" + ("0" + d.getMinutes()).slice(-2); }

  /* ---------- open / close ---------- */
  function openModal() { S.open = true; el.scrim.hidden = false; document.body.removeAttribute("data-closed"); render(); el.inp.focus(); scrollChat(); }
  function closeModal() { S.open = false; el.scrim.hidden = true; closePick(); document.body.setAttribute("data-closed", ""); }
  function toggle() { S.open ? closeModal() : openModal(); }

  /* ---------- harness / model pill (persisted by mock-api in localStorage, try/catch) ---------- */
  function curHarness() { return api.getHarness() || api.lead.harness; }
  function renderPill() {
    var h = curHarness();
    el.emb.dataset.h = h; el.emb.textContent = h.charAt(0);
    el.name.textContent = h + (api.getHarness() ? " 📌" : "");
    el.effort.textContent = api.lead.tier;
  }
  function renderPick() {
    var p = api.getHarness(), h = "";
    h += '<button data-h="" class="' + (!p ? "on" : "") + '" role="menuitem"><span>현재 리드 따르기 (' + esc(api.lead.harness) + ' · ' + api.lead.tier + ')</span><span>' + (!p ? "✓" : "") + "</span></button><div class='sep'></div>";
    api.harnesses.forEach(function (n) { h += '<button data-h="' + n + '" class="' + (p === n ? "on" : "") + '" role="menuitem"><span>' + n + " · " + api.lead.tier + "</span><span>" + (p === n ? "✓ 고정" : "") + "</span></button>"; });
    el.pick.innerHTML = h;
  }
  function closePick() { el.pick.hidden = true; el.harness.setAttribute("aria-expanded", "false"); el.model.setAttribute("aria-expanded", "false"); }
  function togglePick(e) {
    e.stopPropagation();
    var open = el.pick.hidden; renderPick(); el.pick.hidden = !open;
    el.harness.setAttribute("aria-expanded", String(open)); el.model.setAttribute("aria-expanded", String(open));
  }
  el.harness.addEventListener("click", togglePick);
  el.model.addEventListener("click", togglePick);
  el.pick.addEventListener("click", function (e) {
    var b = e.target.closest("button"); if (!b) return;
    api.setHarness(b.dataset.h || null); renderPill(); closePick();
    toast(b.dataset.h ? "마지막 선택 기억됨 · " + b.dataset.h : "현재 리드를 따릅니다"); el.inp.focus();
  });
  document.addEventListener("click", function (e) { if (!e.target.closest(".cc-pick")) closePick(); });

  /* ---------- prefix chips ---------- */
  api.prefixes.forEach(function (x) {
    var b = document.createElement("button"); b.className = "chip"; b.dataset.p = x.p; b.title = x.desc;
    b.innerHTML = "<b>" + esc(x.p) + "</b>" + esc(x.chip.slice(2)); el.chips.appendChild(b);
  });
  el.chips.addEventListener("click", function (e) { var b = e.target.closest(".chip"); if (b) setInput(b.dataset.p); });
  function setInput(v) { el.inp.value = v; el.inp.focus(); el.inp.setSelectionRange(v.length, v.length); render(); }

  /* ---------- prefix badge / send-stop button ---------- */
  function setPill(prefix) {
    var chat = !prefix, info = api.prefixes.filter(function (x) { return x.p === prefix; })[0];
    el.pfx.className = "ck-pfx" + (chat ? " chat" : "");
    el.pfx.firstChild.textContent = chat ? "💬" : prefix;
    el.pfxL.textContent = chat ? "미니 어시스턴트" : info.label;
    el.inp.placeholder = chat ? "질문하거나 ? > @ : # / \" ! 로 검색…" : "검색어 입력 (Backspace로 채팅 복귀)";
    Array.prototype.forEach.call(el.chips.children, function (c) { c.classList.toggle("on", c.dataset.p === prefix); });
  }
  function setSend() {
    el.send.innerHTML = S.busy ? ICON.stop : ICON.send;
    el.send.classList.toggle("is-stop", S.busy);
    el.send.title = S.busy ? "중지 (Stop)" : "전송 (Enter)";
    el.send.disabled = !S.busy && !el.inp.value.trim();
  }

  function setFoot(kind) {
    var f = {
      chat: "<span><kbd>Enter</kbd>미니 어시스턴트에 질문</span><span><kbd>? &gt; @ : # / \" !</kbd>검색 전환</span><span><kbd>Esc</kbd>닫기</span>",
      hybrid: "<span><kbd>↓</kbd>빠른 일치 선택</span><span><kbd>Enter</kbd>선택 없으면 질문 전송</span><span><kbd>Esc</kbd>닫기</span>",
      search: "<span><kbd>↑</kbd><kbd>↓</kbd>이동</span><span><kbd>Enter</kbd>실행</span><span><kbd>⌫</kbd>접두어 지우면 채팅 복귀</span><span><kbd>Esc</kbd>닫기</span>",
      busy: "<span><kbd>Enter</kbd>스티어 (진행 중 지시 추가)</span><span><kbd>■</kbd>중지</span><span><kbd>Esc</kbd>닫기</span>"
    };
    el.foot.innerHTML = f[kind];
  }

  /* ---------- rows: real .uc-item.ucmd-card > .uc-row > .uc-body ---------- */
  var SRC = { topic: "토픽", panel: "패널", entry: "항목", ask: "ask", ticket: "티켓", cmd: "커맨드", prefix: "접두어", session: "세션", file: "파일", line: "심볼", conv: "대화", tracker: "트래커", audit: "감사", exec: "exec" };
  var AGENT = { session: 1, conv: 1, tracker: 1, audit: 1, exec: 1 };
  function rowHtml(it, i, q) {
    var tone = it.tone && it.tone !== "muted" ? " " + it.tone : "";
    return '<div class="uc-item ucmd-card" role="listitem" data-i="' + i + '"><div class="uc-row"><div class="uc-body" role="button" tabindex="-1">' +
      '<span class="ucmd-src ' + (AGENT[it.kind] ? "agent" : "user") + '">' + esc(SRC[it.kind] || it.kind) + "</span>" +
      '<div class="uc-main"><span class="uc-title">' + hl(it.title, q) + '</span><span class="uc-sub">' + hl(it.sub || "", q) + "</span>" +
      (it.status ? '<span class="ucmd-cwd' + tone + '">' + esc(it.status) + "</span>" : "") + (it.keys ? "<kbd>" + esc(it.keys) + "</kbd>" : "") +
      '</div><span class="uc-chev" aria-hidden="true">' + ICON.chev + '</span></div><div class="ucmd-acts"><button class="ucmd-ibtn go" type="button" tabindex="-1" title="열기 (Enter)">' + ICON.go + "</button></div></div></div>";
  }

  /* ---------- render ---------- */
  function render() {
    var v = el.inp.value, prefix = PREFIXES.indexOf(v.charAt(0)) >= 0 && v.length ? v.charAt(0) : "";
    setPill(prefix); setSend();
    S.sel = -1;
    if (prefix) { showView("search"); setFoot("search"); runSearch(prefix, v.slice(1)); return; }
    showView("chat");
    var text = v.trim();
    el.ask.hidden = !text || S.busy;
    if (text) el.ask.innerHTML = "<b>↵ Enter</b> 미니 어시스턴트(" + esc(curHarness()) + " · " + api.lead.tier + ")에게 질문: <span class='q'>\"" + esc(text) + "\"</span>";
    S.items = [];
    if (text) { S.items = api.quick(text).items; el.quickWrap.hidden = false; renderQuick(text); } else el.quickWrap.hidden = true;
    setFoot(S.busy ? "busy" : text ? "hybrid" : "chat");
    el.hint.innerHTML = text ? "<b>Enter</b> → 미니 어시스턴트" : "";
    markSel();
  }
  function showView(name) {
    if (S.view === name) return; S.view = name;
    el.vchat.hidden = name !== "chat"; el.vsearch.hidden = name !== "search";
    if (name === "chat") scrollChat();
  }
  function renderQuick(q) {
    var h = '<div class="ck-lbl" style="padding-top:0">⚡ 빠른 일치 — ↓ 로 선택</div>';
    if (!S.items.length) h += '<div class="ck-empty" style="padding:6px">일치 없음 — Enter로 미니 어시스턴트에게 물어보세요</div>';
    S.items.forEach(function (it, i) { h += rowHtml(it, i, q); });
    el.quick.querySelectorAll(".ck-lbl,.ck-empty,.uc-item").forEach(function (n) { n.remove(); });
    el.quick.insertAdjacentHTML("beforeend", h);
  }

  function runSearch(prefix, q) {
    var tok = ++S.token;
    api.search(prefix, q).then(function (r) {
      if (tok !== S.token) return;
      S.items = []; var h = "";
      r.groups.forEach(function (g) {
        h += '<div class="ck-lbl">' + esc(g.label) + '</div><div class="ucmd-list" role="list">';
        g.items.forEach(function (it) { h += rowHtml(it, S.items.push(it) - 1, it.hl); });
        h += "</div>";
      });
      el.slist.innerHTML = h || '<div class="ck-empty">결과 없음</div>';
      S.sel = S.items.length ? 0 : -1; markSel();
    });
  }
  function markSel() {
    var root = S.view === "search" ? el.slist : el.quick;
    Array.prototype.forEach.call(root.querySelectorAll(".uc-item"), function (r) { r.classList.toggle("is-sel", +r.dataset.i === S.sel); });
    var cur = S.items[S.sel];
    if (S.view === "search") {
      el.sprev.textContent = cur ? cur.preview : ""; el.sprev.hidden = !cur;
      var s = el.slist.querySelector(".uc-item.is-sel"); if (s) s.scrollIntoView({ block: "nearest" });
    }
    el.ask.classList.toggle("is-sel", S.sel < 0 && !el.ask.hidden);
  }

  /* ---------- activation ---------- */
  function jump(kind, id) {
    var map = { "rig-studio-wave1": 1, "skybox-scenery": 1, "ctrl-k-rework": 1, "inbox-rail-fix": 1 };
    closeModal();
    var t = map[id] ? document.querySelector('.topic[data-id="' + id + '"]') : null;
    if (t) { t.classList.add("flash"); setTimeout(function () { t.classList.remove("flash"); }, 1600); }
    toast("이동 → " + kind + " " + id);
  }
  function activate(it) {
    if (!it) return;
    if (it.kind === "prefix") return setInput(it.id);
    if (it.kind === "cmd") {
      if (it.id === "c2") { toggleTheme(); toast("테마를 전환했습니다"); closeModal(); return; }
      closeModal(); return toast("커맨드 실행: " + it.title);
    }
    if (it.kind === "topic" || it.kind === "panel" || it.kind === "entry") return jump(it.kind, it.kind === "panel" ? (it.sub || it.id) : it.id);
    closeModal(); toast("열기: " + it.title.slice(0, 48));
  }
  el.slist.addEventListener("click", function (e) { var r = e.target.closest(".uc-item"); if (r) { S.sel = +r.dataset.i; markSel(); activate(S.items[S.sel]); } });
  el.slist.addEventListener("mousemove", function (e) { var r = e.target.closest(".uc-item"); if (r && S.sel !== +r.dataset.i) { S.sel = +r.dataset.i; markSel(); } });
  el.quick.addEventListener("click", function (e) { var r = e.target.closest(".uc-item"); if (r) activate(S.items[+r.dataset.i]); });
  el.ask.addEventListener("click", function () { sendPrompt(); });
  el.send.addEventListener("click", function () { if (S.busy) stopRun(); else primary(); });

  /* ---------- transcript: same .conv/.msg/.bub/.d-turn stream as the compact session iframe ---------- */
  function refHtml(refs) { return refs && refs.length ? '<div class="refs">' + refs.map(function (r) { return '<button class="rf" data-k="' + r[0] + '" data-id="' + esc(r[1]) + '" title="&lt;wref&gt; ' + r[0] + '">' + esc(r[1]) + "</button>"; }).join("") + "</div>" : ""; }
  function viewHtml(v) {
    if (!v) return "";
    return '<div class="wsview"><div class="vh"><span>&lt;ws:view&gt;</span><span>compact · sandbox</span></div><div class="vr"><b style="grid-column:1/3">' + esc(v.title) + "</b></div>" +
      v.rows.map(function (r) { return '<div class="vr"><span>' + esc(r[0]) + "</span><span>" + esc(r[1]) + "</span></div>"; }).join("") + "</div>";
  }
  function digestHtml(d) {
    if (!d) return "";
    var lock = '<span class="lock">수신자 고정: 자기 부모 리드 ' + esc(d.to) + "</span>";
    if (d.sent) return '<div class="dg sent"><div class="h">🔒 리드 전용 다이제스트 메일 발송 완료' + lock + '</div><div class="sub">' + esc(d.subject) + '</div><div class="bd">' + esc(d.body) + "</div></div>";
    return '<div class="dg"><div class="h">✉ 리드 전용 다이제스트 메일 미리보기' + lock + '</div><div class="sub">' + esc(d.subject) + '</div><div class="bd">' + esc(d.body) + '</div><button class="dgbtn" type="button">리드에게 1-click 전송</button></div>';
  }
  function turnHtml(tools, at) {
    if (!tools || !tools.length) return "";
    var ms = tools.reduce(function (a, t) { return a + t.ms; }, 0);
    var cat = function (n) { return /tickets/.test(n) ? "tickets" : /mailbox/.test(n) ? "agent" : "file"; };
    return '<details class="d-turn d-turn-gap"><summary class="d-turn-sum conv-row"><span class="row-icon d-turn-ico">' + ICON.check + '</span><span class="row-content d-turn-main"><span class="d-turn-head"><span class="d-turn-count">도구 ' + tools.length + '회</span><span class="d-turn-dot">·</span><span class="d-turn-dur">' + (ms / 1000).toFixed(1) + 's</span><span class="d-turn-tok">' + esc(tools[0].name) + (tools.length > 1 ? " +" + (tools.length - 1) : "") + '</span></span></span><span class="row-time">' + esc(at || "") + '</span><span class="row-chevron">' + ICON.chevd + '</span></summary><div class="d-turn-drawer">' +
      tools.map(function (t) { return '<div class="brow"><span class="mk"><span class="d-turn-cat" data-cat="' + cat(t.name) + '"></span></span><span class="bp"><code>' + esc(t.name) + "</code> " + esc(t.arg) + '</span><span class="bm">' + t.ms + "ms</span></div>"; }).join("") + "</div></details>";
  }
  function msgHtml(m) {
    if (m.role === "user") return '<div class="msg user"><div class="mh"><b>나</b><span>' + esc(m.at || "") + '</span></div><div class="bub">' + esc(m.text) + "</div></div>";
    return turnHtml(m.tools, m.at) + '<div class="msg fromlead"><div class="mh"><b>미니 어시스턴트</b><span>' + esc(m.at || "") + '</span></div><div class="bub md">' + fmt(m.text) + refHtml(m.refs) + viewHtml(m.view) + digestHtml(m.digest) + "</div></div>";
  }
  function renderChat() { el.chat.innerHTML = api.history().map(msgHtml).join(""); }
  function scrollChat() { requestAnimationFrame(function () { el.fbody.scrollTop = el.fbody.scrollHeight; }); }

  el.chat.addEventListener("click", function (e) {
    var rf = e.target.closest(".rf"); if (rf) return jump(rf.dataset.k, rf.dataset.id.replace(/[()]/g, ""));
    var b = e.target.closest(".dgbtn"); if (!b) return;
    var card = b.closest(".dg"); doSend(card, card._msg, b);
  });
  function doSend(card, msg, btn) {
    if (btn) { btn.disabled = true; btn.textContent = "전송 중…"; }
    return api.sendDigest(msg.digest).then(function (r) {
      msg.digest.sent = true; msg.digest.to = r.to;
      var tmp = document.createElement("div"); tmp.innerHTML = digestHtml(msg.digest);
      card.replaceWith(tmp.firstChild); scrollChat();
    });
  }

  function stopRun() { if (S.ctl) S.ctl.abort(); }
  function sendPrompt() {
    var text = el.inp.value.trim(); if (!text) return;
    if (S.busy) { el.inp.value = ""; render(); return toast("스티어: 진행 중인 턴에 \"" + text.slice(0, 24) + "\" 추가"); }
    S.busy = true; S.ctl = { aborted: false, abort: function () { this.aborted = true; } };
    var ctl = S.ctl; el.inp.value = ""; render();
    var um = { role: "user", text: text, at: now() }; api.pushHistory(um);
    el.chat.insertAdjacentHTML("beforeend", msgHtml(um));
    var wrap = document.createElement("div"); wrap.className = "msg fromlead";
    wrap.innerHTML = '<div class="mh"><b>미니 어시스턴트</b><span>읽기 전용 확인 중…</span></div><div class="bub md"><span class="typing"></span></div>';
    el.chat.appendChild(wrap); var bd = wrap.querySelector(".bub"); scrollChat();
    api.ask(text, { harness: api.getHarness() }).then(function (r) {
      if (!r.ok) { wrap.classList.add("err"); bd.textContent = "⚠ " + r.error.message; wrap.querySelector(".mh span").textContent = "오류 · " + r.error.code; S.busy = false; render(); return; }
      var at = now(), acc = ""; bd.textContent = "";
      wrap.querySelector(".mh span").textContent = r.harness + " · " + r.tier + " · " + at;
      wrap.insertAdjacentHTML("beforebegin", turnHtml(r.tools, at));
      return r.stream(function (c) { acc += c; bd.innerHTML = fmt(acc) + '<span class="typing"></span>'; scrollChat(); }, ctl).then(function (res) {
        var m = { role: "agent", at: at, tools: r.tools, text: acc + (res && res.aborted ? " (중단됨)" : ""), refs: res && res.aborted ? null : r.refs, view: res && res.aborted ? null : r.view, digest: res && res.aborted ? null : r.digest };
        bd.innerHTML = fmt(m.text) + refHtml(m.refs) + viewHtml(m.view);
        if (m.digest) {
          var tmp = document.createElement("div"); tmp.innerHTML = digestHtml(m.digest); var card = tmp.firstChild; card._msg = m; bd.appendChild(card);
          if (m.digest.auto) doSend(card, m, null);
        }
        api.pushHistory(m); S.busy = false; S.ctl = null; render(); scrollChat();
      });
    });
  }
  function primary() {
    var search = S.view === "search";
    if (S.sel >= 0 && S.items[S.sel]) activate(S.items[S.sel]); else if (!search) sendPrompt();
  }

  /* ---------- keyboard: ONE Ctrl/Cmd+K owner ---------- */
  el.inp.addEventListener("input", render);
  document.addEventListener("keydown", function (e) {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") { e.preventDefault(); toggle(); return; }
    if (!S.open) return;
    if (e.key === "Escape") { e.preventDefault(); if (!el.pick.hidden) closePick(); else closeModal(); return; }
    if (document.activeElement && document.activeElement.closest(".cc-pick")) return;
    var n = S.items.length, search = S.view === "search";
    if (e.key === "ArrowDown") { e.preventDefault(); S.sel = Math.min(S.sel + 1, n - 1); markSel(); }
    else if (e.key === "ArrowUp") { e.preventDefault(); S.sel = Math.max(S.sel - 1, search ? 0 : -1); markSel(); }
    else if (e.key === "Enter") { e.preventDefault(); if (S.busy && S.sel < 0) sendPrompt(); else primary(); }
  });
  el.scrim.addEventListener("mousedown", function (e) { if (e.target === el.scrim) closeModal(); });

  /* ---------- mockup bar ---------- */
  function toggleTheme() { var r = document.documentElement; r.dataset.theme = r.dataset.theme === "dark" ? "light" : "dark"; }
  $("mk-theme").addEventListener("click", toggleTheme);
  $("mk-open").addEventListener("click", openModal);
  $("mk-map").addEventListener("click", function () {
    var on = !document.body.hasAttribute("data-map");
    if (on) document.body.setAttribute("data-map", ""); else document.body.removeAttribute("data-map");
    this.setAttribute("aria-pressed", String(on));
  });

  el.src.textContent = '<iframe src="' + api.miniSrc() + '">';
  renderPill(); renderChat(); openModal();
})();
