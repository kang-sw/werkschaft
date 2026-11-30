/* app.js — UI + state for the compact User Commands popover. Talks to the
   backend only through window.MockApi (mock-api.js). */
(function () {
  "use strict";

  var RID = "r7f3a";
  var HOLD_MS = 1000;
  var FIELDS = ["label", "description", "cwd", "line", "prompt"];

  var $ = function (s, r) { return (r || document).querySelector(s); };
  var $$ = function (s, r) { return Array.prototype.slice.call((r || document).querySelectorAll(s)); };
  function esc(s) {
    return String(s == null ? "" : s).replace(/[&<>"']/g, function (c) {
      return { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c];
    });
  }

  /* ---------- icons ---------- */
  function svg(inner, size, fill) {
    return '<svg viewBox="0 0 24 24" width="' + size + '" height="' + size + '" fill="' + (fill ? "currentColor" : "none") +
      '" stroke="' + (fill ? "none" : "currentColor") + '" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">' + inner + "</svg>";
  }
  var I = {
    run: function (s) { return svg('<path d="M7 4.5v15a1 1 0 0 0 1.5.86l12-7.5a1 1 0 0 0 0-1.72l-12-7.5A1 1 0 0 0 7 4.5z"/>', s || 13, true); },
    ask: function (s) { return svg('<path d="M7 17 17 7"/><path d="M8 7h9v9"/>', s || 14); },
    more: function (s) { return svg('<circle cx="5" cy="12" r="1.6" fill="currentColor"/><circle cx="12" cy="12" r="1.6" fill="currentColor"/><circle cx="19" cy="12" r="1.6" fill="currentColor"/>', s || 14); },
    save: function (s) { return svg('<path d="M19 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h11l5 5v11a2 2 0 0 1-2 2z"/><path d="M17 21v-8H7v8"/><path d="M7 3v5h8"/>', s || 13); },
    undo: function (s) { return svg('<path d="M3 7v6h6"/><path d="M21 17a9 9 0 0 0-15-6.7L3 13"/>', s || 13); },
    x: function (s) { return svg('<path d="M18 6 6 18"/><path d="m6 6 12 12"/>', s || 14); },
    send: function (s) { return svg('<path d="m22 2-7 20-4-9-9-4z"/><path d="M22 2 11 13"/>', s || 13); },
    plus: function (s) { return svg('<path d="M12 5v14"/><path d="M5 12h14"/>', s || 12); },
    term: function (s) { return svg('<path d="m7 11 2-2-2-2"/><path d="M11 13h4"/><rect width="18" height="18" x="3" y="3" rx="2"/>', s || 15); },
    sun: function (s) { return svg('<circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"/>', s || 13); },
    moon: function (s) { return svg('<path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9z"/>', s || 13); },
    chat: function (s) { return svg('<path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/>', s || 12); }
  };

  /* ---------- bash highlighter (visual only; text is preserved 1:1) ---------- */
  var KW = /^(set|if|then|else|elif|fi|for|while|do|done|case|esac|in|export|cd|source|exit|return|local|function)$/;
  var TOK = /(#[^\n]*)|('[^']*'|"(?:\\.|[^"\\])*")|(\$\{[^}]*\}|\$\(|\$[A-Za-z_][A-Za-z0-9_]*|\$[0-9?@*#])|(&&|\|\||2>&1|[|;&<>])|([^\s'"$|;&<>#]+)|(\s+)|([\s\S])/g;
  function highlight(src) {
    var out = "", m, cmdStart = true, prevWs = true;
    TOK.lastIndex = 0;
    while ((m = TOK.exec(src))) {
      if (m[1] !== undefined) { out += '<span class="ucmd-hl-c">' + esc(m[1]) + "</span>"; }
      else if (m[2] !== undefined) { out += '<span class="ucmd-hl-s">' + esc(m[2]) + "</span>"; cmdStart = false; }
      else if (m[3] !== undefined) { out += '<span class="ucmd-hl-v">' + esc(m[3]) + "</span>"; cmdStart = false; }
      else if (m[4] !== undefined) { out += '<span class="ucmd-hl-o">' + esc(m[4]) + "</span>"; cmdStart = m[4] !== "<" && m[4] !== ">" && m[4] !== "2>&1"; }
      else if (m[5] !== undefined) {
        var w = m[5], cls = "";
        if (KW.test(w)) { cls = "ucmd-hl-k"; cmdStart = /^(then|else|do|if|while|elif)$/.test(w); }
        else if (cmdStart) { cls = "ucmd-hl-x"; cmdStart = false; }
        else if (prevWs && /^--?[A-Za-z]/.test(w)) cls = "ucmd-hl-f";
        else if (/^[0-9]+$/.test(w)) cls = "ucmd-hl-n";
        out += cls ? '<span class="' + cls + '">' + esc(w) + "</span>" : esc(w);
      } else if (m[6] !== undefined) {
        if (m[6].indexOf("\n") >= 0) cmdStart = true;
        out += esc(m[6]);
      } else { out += esc(m[7]); }
      prevWs = m[6] !== undefined;
    }
    return out;
  }

  /* ---------- code editor (overlay: <pre> highlight under transparent <textarea>) ---------- */
  function codeEditor(opts) {
    var wrap = document.createElement("div");
    wrap.className = "ucmd-code";
    wrap.innerHTML = '<span class="ucmd-code-gl">$</span><div class="ucmd-code-in">' +
      '<pre class="ucmd-code-hl" aria-hidden="true"><code></code></pre>' +
      '<textarea class="ucmd-code-ta" spellcheck="false" wrap="off" autocomplete="off" data-f="' + (opts.field || "line") + '"></textarea></div>';
    var ta = $("textarea", wrap), code = $("code", wrap), pre = $("pre", wrap);
    ta.value = opts.value || "";
    ta.placeholder = opts.placeholder || "";
    function sync() {
      var lines = ta.value.split("\n").length;
      wrap.style.setProperty("--rows", Math.max(opts.minRows || 2, Math.min(8, lines)));
      code.innerHTML = highlight(ta.value) + "\n";
      pre.scrollTop = ta.scrollTop; pre.scrollLeft = ta.scrollLeft;
    }
    ta.addEventListener("input", sync);
    ta.addEventListener("scroll", function () { pre.scrollTop = ta.scrollTop; pre.scrollLeft = ta.scrollLeft; });
    sync();
    return { el: wrap, ta: ta, sync: sync };
  }

  /* ---------- state ---------- */
  var S = {
    cmds: [],
    open: null,        // { id, kind: "ask" | "edit" }
    edits: {},         // id -> draft (kept while dirty, so closing the drawer does not lose edits)
    ask: null,         // { id, line, prompt, persist } — send-once draft, dropped on close
    addOpen: false,
    addMode: "agent",
    editors: {}        // live code editors keyed "ask" | "edit" | "add"
  };

  var els = {
    pop: $("#pop"), body: $("#body"), list: $("#list"), empty: $("#empty"), cnt: $("#cnt"), sub: $("#sub"),
    trigger: $("#trigger"), trigCnt: $("#trigCnt"), addBtn: $("#addBtn"), addPanel: $("#addPanel"),
    evList: $("#evList")
  };

  function byId(id) { for (var i = 0; i < S.cmds.length; i++) if (S.cmds[i].id === id) return S.cmds[i]; return null; }
  function pick(c) { var d = {}; FIELDS.forEach(function (f) { d[f] = c[f] || ""; }); return d; }
  function isDirty(c, d) { return FIELDS.some(function (f) { return (d[f] || "") !== (c[f] || ""); }); }
  function askDirty(c, a) { return (a.line || "") !== (c.line || "") || (a.prompt || "") !== (c.prompt || ""); }
  function linesOf(s) { return s ? s.split("\n").length : 0; }

  /* ---------- header status line ---------- */
  var DEFAULT_HINT = "▶ 1초간 길게 눌러 실행 · ↗ 에이전트에게 요청 · ⋯ 편집";
  var subTimer = 0;
  function setSub(text, cls, ms) {
    clearTimeout(subTimer);
    els.sub.textContent = text;
    els.sub.className = "ucmd-pop-sub" + (cls ? " " + cls : "");
    els.sub.title = text;
    if (ms) subTimer = setTimeout(function () { setSub(DEFAULT_HINT, ""); }, ms);
  }

  /* ---------- rendering ---------- */
  function rowHtml(c) {
    var open = S.open && S.open.id === c.id ? S.open.kind : null;
    var d = S.edits[c.id];
    var dirty = d && isDirty(c, d);
    return '<div class="uc-item' + (open ? " is-open" : "") + '" data-id="' + c.id + '">' +
      '<div class="uc-row">' +
        '<span class="ucmd-src ' + c.source + '">' + (c.source === "agent" ? "에이전트" : "내 커맨드") + "</span>" +
        '<div class="uc-main"><span class="uc-title" title="' + esc(c.description || c.label) + '">' + esc(c.label) + "</span>" +
          (c.cwd ? '<span class="ucmd-cwd" title="cwd: ' + esc(c.cwd) + '">' + esc(c.cwd) + "</span>" : "") +
          (c.prompt ? '<span class="uc-pmark" title="저장된 지시문: ' + esc(c.prompt) + '">' + I.chat(12) + "</span>" : "") +
        "</div>" +
        '<div class="ucmd-acts">' +
          '<button type="button" class="ucmd-ibtn ucmd-ibtn-run uc-hold" data-hold="run" data-id="' + c.id + '" title="즉시 실행 — 1초간 길게 누르세요" aria-label="즉시 실행 (길게 누르기)">' + I.run() + "</button>" +
          '<button type="button" class="ucmd-ibtn ucmd-ibtn-ask" data-act="toggle-ask" aria-expanded="' + (open === "ask") + '" title="에이전트에게 실행 요청 — 클릭해서 내용 확인 후 보내기" aria-label="에이전트에게 실행 요청">' + I.ask() + "</button>" +
          '<button type="button" class="ucmd-ibtn ucmd-ibtn-more' + (dirty ? " has-dirty" : "") + '" data-act="toggle-edit" aria-expanded="' + (open === "edit") + '" title="' + (dirty ? "저장하지 않은 변경 있음 — " : "") + '편집 / 삭제" aria-label="편집 / 삭제">' + I.more() + "</button>" +
        "</div>" +
      "</div>" +
      (open ? '<div class="uc-drawer" data-kind="' + open + '"></div>' : "") +
    "</div>";
  }

  function render() {
    els.list.innerHTML = S.cmds.map(rowHtml).join("");
    els.empty.hidden = S.cmds.length > 0;
    els.cnt.textContent = S.cmds.length + "개";
    els.trigCnt.textContent = S.cmds.length ? String(S.cmds.length) : "";
    S.editors = { add: S.editors.add };
    if (S.open) {
      var item = $('.uc-item[data-id="' + S.open.id + '"]', els.list);
      var host = item && $(".uc-drawer", item);
      if (host) { S.open.kind === "ask" ? fillAsk(host) : fillEdit(host); }
    }
  }

  function fillAsk(host) {
    var c = byId(S.open.id), a = S.ask;
    host.innerHTML =
      '<div class="uc-dh"><b class="ask">에이전트에게 요청</b><span>커맨드와 지시문을 확인·수정한 뒤 보내세요. 수정은 이번 요청에만 쓰입니다.</span></div>' +
      '<div class="uc-field"><span class="uc-lbl">셸 커맨드<span class="uc-lines" data-lines></span></span><div data-mount="line"></div></div>' +
      '<label class="uc-field"><span class="uc-lbl">지시문 <i>선택</i></span><textarea class="ucmd-ta" rows="2" data-f="prompt" placeholder="에이전트에게 보낼 지시문 (예: 실패하면 원인만 요약해줘)"></textarea></label>' +
      '<div class="uc-foot">' +
        '<label class="uc-chk" data-persist-wrap hidden><input type="checkbox" data-f="persist"> 수정 내용을 커맨드에 저장</label>' +
        '<span class="uc-grow"></span>' +
        '<button type="button" class="uc-btn ghost" data-act="close-drawer">닫기</button>' +
        '<button type="button" class="uc-tbtn send uc-hold" data-hold="ask-send" data-id="' + c.id + '" title="1초간 길게 눌러 에이전트에게 전송" aria-label="보내기 (길게 누르기)">' +
          '<span>' + I.send() + '</span><span class="when-idle">보내기</span><span class="when-ready">놓으면 전송</span><small class="when-idle">1초 길게</small></button>' +
      "</div>";
    var ed = codeEditor({ value: a.line, placeholder: "실행할 셸 커맨드", minRows: 2 });
    $('[data-mount="line"]', host).appendChild(ed.el);
    S.editors.ask = ed;
    $('textarea[data-f="prompt"]', host).value = a.prompt;
    refreshAsk();
  }

  function fillEdit(host) {
    var c = byId(S.open.id);
    var d = S.edits[c.id] || (S.edits[c.id] = pick(c));
    host.innerHTML =
      '<div class="uc-dh"><b class="edit">편집 / 관리</b><span>저장하면 이 커맨드 템플릿이 갱신됩니다.</span></div>' +
      '<div class="uc-grid2">' +
        '<label class="uc-field"><span class="uc-lbl">제목</span><input class="ucmd-input" data-f="label"></label>' +
        '<label class="uc-field"><span class="uc-lbl">cwd <i>선택</i></span><input class="ucmd-input mono" data-f="cwd" placeholder="워크트리 상대 경로"></label>' +
      "</div>" +
      '<label class="uc-field"><span class="uc-lbl">설명 <i>선택 · 행 툴팁으로 표시</i></span><input class="ucmd-input" data-f="description" placeholder="이 커맨드가 하는 일"></label>' +
      '<div class="uc-field"><span class="uc-lbl">셸 커맨드<span class="uc-lines" data-lines></span></span><div data-mount="line"></div></div>' +
      '<label class="uc-field"><span class="uc-lbl">기본 지시문 <i>선택 · ↗ 요청 시 미리 채워짐</i></span><textarea class="ucmd-ta" rows="2" data-f="prompt" placeholder="에이전트에게 보낼 기본 지시문"></textarea></label>' +
      '<div class="uc-err" data-err hidden></div>' +
      '<div class="uc-foot">' +
        '<button type="button" class="uc-tbtn del uc-hold" data-hold="delete" data-id="' + c.id + '" title="1초간 길게 눌러 삭제" aria-label="삭제 (길게 누르기)">' +
          '<span>' + I.x() + '</span><span class="when-idle">삭제</span><span class="when-ready">놓으면 삭제</span><small class="when-idle">1초 길게</small></button>' +
        '<span class="uc-dirtytag" data-dirtytag hidden>● 저장하지 않은 변경</span>' +
        '<span class="uc-grow"></span>' +
        '<button type="button" class="uc-btn ghost" data-act="close-drawer">닫기</button>' +
        '<button type="button" class="uc-btn warn" data-act="revert" disabled>' + I.undo() + "되돌리기</button>" +
        '<button type="button" class="uc-btn green" data-act="save" disabled>' + I.save() + "저장</button>" +
      "</div>";
    FIELDS.forEach(function (f) {
      var inp = $('[data-f="' + f + '"]', host);
      if (inp && f !== "line") inp.value = d[f];
    });
    var ed = codeEditor({ value: d.line, placeholder: "실행할 셸 커맨드", minRows: 2 });
    $('[data-mount="line"]', host).appendChild(ed.el);
    S.editors.edit = ed;
    refreshEdit();
  }

  function refreshAsk() {
    if (!S.open || S.open.kind !== "ask") return;
    var c = byId(S.open.id), a = S.ask, host = $('.uc-item[data-id="' + c.id + '"] .uc-drawer', els.list);
    if (!host) return;
    var dirty = askDirty(c, a);
    $("[data-persist-wrap]", host).hidden = !dirty;
    if (!dirty) { a.persist = false; $('input[data-f="persist"]', host).checked = false; }
    var ln = $("[data-lines]", host); ln.textContent = linesOf(a.line) + "줄";
    $(".ucmd-code", host).classList.toggle("is-changed", (a.line || "") !== (c.line || ""));
    $('textarea[data-f="prompt"]', host).classList.toggle("is-changed", (a.prompt || "") !== (c.prompt || ""));
  }

  function refreshEdit() {
    if (!S.open || S.open.kind !== "edit") return;
    var c = byId(S.open.id), d = S.edits[c.id];
    var item = $('.uc-item[data-id="' + c.id + '"]', els.list);
    var host = item && $(".uc-drawer", item);
    if (!host) return;
    var dirty = isDirty(c, d);
    $('[data-act="save"]', host).disabled = !dirty;
    $('[data-act="revert"]', host).disabled = !dirty;
    $("[data-dirtytag]", host).hidden = !dirty;
    $(".ucmd-ibtn-more", item).classList.toggle("has-dirty", dirty);
    FIELDS.forEach(function (f) {
      var inp = $('[data-f="' + f + '"]', host);
      if (!inp) return;
      var box = f === "line" ? $(".ucmd-code", host) : inp;
      box.classList.toggle("is-changed", (d[f] || "") !== (c[f] || ""));
    });
    $("[data-lines]", host).textContent = linesOf(d.line) + "줄";
  }

  /* ---------- drawer open / close ---------- */
  function openDrawer(id, kind) {
    var c = byId(id);
    if (!c) return;
    if (S.open && S.open.id === id && S.open.kind === kind) return closeDrawer();
    closeDrawer(true);
    S.open = { id: id, kind: kind };
    if (kind === "ask") S.ask = { id: id, line: c.line, prompt: c.prompt || "", persist: false };
    render();
    var item = $('.uc-item[data-id="' + id + '"]', els.list);
    var first = item && (kind === "ask" ? $('textarea[data-f="prompt"]', item) : $('input[data-f="label"]', item));
    if (first) first.focus({ preventScroll: true });
    if (item) item.scrollIntoView({ block: "nearest", behavior: "smooth" });
  }
  function closeDrawer(silent) {
    if (!S.open) return;
    var id = S.open.id, c = byId(id);
    if (S.edits[id] && c && !isDirty(c, S.edits[id])) delete S.edits[id];
    S.open = null; S.ask = null;
    if (!silent) render();
  }

  /* ---------- confirmed actions (all go through MockApi) ---------- */
  function flash(id, cls) {
    var item = $('.uc-item[data-id="' + id + '"]', els.list);
    if (!item) return;
    item.classList.remove("is-sent", "is-new"); void item.offsetWidth; item.classList.add(cls);
  }
  function fail(res, what) {
    var d = (res.body && (res.body.detail || res.body.error)) || "오류";
    setSub("✕ " + what + " 실패 (" + res.status + "): " + d, "is-err", 6000);
  }

  function doRun(id) {
    var c = byId(id);
    if (!c) return;
    setSub("▶ “" + c.label + "” 실행 요청 중…", "is-run");
    MockApi.run(RID, id).then(function (res) {
      if (!res.ok) return fail(res, "실행");
      setSub("✓ “" + c.label + "” 실행 시작 · " + res.body.run_id, "is-ok", 5000);
      flash(id, "is-sent");
    });
  }

  function doAsk(id) {
    var c = byId(id), a = S.ask;
    if (!c || !a) return;
    var line = a.line.replace(/\s+$/, "");
    if (!line.trim()) { setSub("셸 커맨드가 비어 있어 보낼 수 없습니다.", "is-warn", 4000); return; }
    var persist = !!a.persist && askDirty(c, a);
    setSub("↗ 에이전트에게 요청 전송 중…", "is-ask");
    MockApi.ask(RID, id, { line: line, prompt: a.prompt, persist: persist }).then(function (res) {
      if (!res.ok) return fail(res, "에이전트 요청");
      if (res.body.persisted) { var cc = byId(id); cc.line = line; cc.prompt = (a.prompt || "").trim(); }
      closeDrawer(true);
      render();
      flash(id, "is-sent");
      setSub("✓ 에이전트에게 전달됨" + (res.body.persisted ? " · 수정 내용 저장됨" : ""), "is-ok", 5000);
    });
  }

  function doSave() {
    var c = byId(S.open.id), d = S.edits[c.id];
    var err = $(".uc-item.is-open [data-err]", els.list);
    if (!d.label.trim() || !d.line.trim()) {
      err.textContent = "제목과 셸 커맨드는 비울 수 없습니다.";
      err.hidden = false;
      return;
    }
    err.hidden = true;
    setSub("저장 중…", "");
    MockApi.put(RID, c.id, d).then(function (res) {
      if (!res.ok) { err.textContent = "저장 실패 (" + res.status + "): " + ((res.body && (res.body.detail || res.body.error)) || ""); err.hidden = false; return fail(res, "저장"); }
      Object.assign(c, res.body.command);
      delete S.edits[c.id];
      var id = c.id;
      closeDrawer(true);
      render();
      flash(id, "is-sent");
      setSub("✓ “" + c.label + "” 저장됨", "is-ok", 4000);
    });
  }

  function doRevert() {
    var c = byId(S.open.id);
    S.edits[c.id] = pick(c);
    render();
    setSub("↺ 저장된 값으로 되돌렸습니다", "is-warn", 3000);
  }

  function doDelete(id) {
    var c = byId(id);
    if (!c) return;
    setSub("× “" + c.label + "” 삭제 중…", "is-del");
    MockApi.remove(RID, id).then(function (res) {
      if (!res.ok) return fail(res, "삭제");
      S.cmds = S.cmds.filter(function (x) { return x.id !== id; });
      delete S.edits[id];
      if (S.open && S.open.id === id) { S.open = null; S.ask = null; }
      render();
      setSub("✓ “" + c.label + "” 삭제됨", "is-ok", 4000);
    });
  }

  /* ---------- hold-to-confirm wiring (WsHoldConfirm, 1000ms) ---------- */
  var HOLD_TXT = { run: ["▶ 계속 누르세요 — 1초 뒤 놓으면 즉시 실행", "is-run"], "ask-send": ["↗ 계속 누르세요 — 1초 뒤 놓으면 에이전트에게 전송", "is-ask"], "delete": ["× 계속 누르세요 — 1초 뒤 놓으면 삭제", "is-del"] };
  var HOLD_EARLY = { run: "너무 일찍 놓았어요 — 실행하려면 1초간 길게 누르세요", "ask-send": "너무 일찍 놓았어요 — 보내려면 1초간 길게 누르세요", "delete": "너무 일찍 놓았어요 — 삭제하려면 1초간 길게 누르세요" };
  WsHoldConfirm.delegate(els.pop, "[data-hold]", {
    duration: HOLD_MS,
    mode: "radial",
    onStart: function (el) { var t = HOLD_TXT[el.dataset.hold]; setSub(t[0], t[1]); },
    onCancel: function (el, reason) {
      if (reason === "early-release") setSub("⚠ " + HOLD_EARLY[el.dataset.hold], "is-warn", 3200);
      else setSub(DEFAULT_HINT, "");
    },
    onConfirm: function (el) {
      var k = el.dataset.hold, id = el.dataset.id;
      if (k === "run") doRun(id);
      else if (k === "ask-send") doAsk(id);
      else if (k === "delete") doDelete(id);
    }
  });

  /* ---------- delegated UI events ---------- */
  els.list.addEventListener("click", function (e) {
    var b = e.target.closest("[data-act]");
    if (!b) return;
    var item = b.closest(".uc-item"), id = item && item.dataset.id;
    var act = b.dataset.act;
    if (act === "toggle-ask") openDrawer(id, "ask");
    else if (act === "toggle-edit") openDrawer(id, "edit");
    else if (act === "close-drawer") closeDrawer();
    else if (act === "save") doSave();
    else if (act === "revert") doRevert();
  });

  els.list.addEventListener("input", function (e) {
    var t = e.target, f = t.dataset && t.dataset.f;
    if (!f || !S.open) return;
    if (S.open.kind === "ask") { S.ask[f] = t.type === "checkbox" ? t.checked : t.value; refreshAsk(); }
    else { S.edits[S.open.id][f] = t.value; refreshEdit(); }
  });
  els.list.addEventListener("change", function (e) {
    var t = e.target;
    if (t.dataset && t.dataset.f === "persist" && S.ask) S.ask.persist = t.checked;
  });

  /* popover open / close */
  function setPop(open) {
    els.pop.hidden = !open;
    els.trigger.setAttribute("aria-expanded", String(open));
    if (!open) { WsHoldConfirm.cancelAll(); }
  }
  els.trigger.addEventListener("click", function () { setPop(els.pop.hidden); });
  $("#closeBtn").addEventListener("click", function () { setPop(false); els.trigger.focus(); });
  els.pop.addEventListener("keydown", function (e) {
    if (e.key !== "Escape" || WsHoldConfirm.isHolding()) return;
    e.stopPropagation();
    if (S.open) closeDrawer();
    else if (S.addOpen) setAdd(false);
    else { setPop(false); els.trigger.focus(); }
  });

  /* + 새 커맨드 */
  function setAdd(open) {
    S.addOpen = open;
    els.addPanel.hidden = !open;
    els.addBtn.setAttribute("aria-expanded", String(open));
    if (open) { closeDrawer(); render(); setAddMode(S.addMode); }
  }
  function setAddMode(mode) {
    S.addMode = mode;
    $$(".uc-seg button").forEach(function (b) { var on = b.dataset.mode === mode; b.classList.toggle("is-on", on); b.setAttribute("aria-selected", String(on)); });
    $("#addAgent").hidden = mode !== "agent";
    $("#addManual").hidden = mode !== "manual";
    var f = mode === "agent" ? $("#agentTa") : $('#addManual [name="label"]');
    if (f) f.focus({ preventScroll: true });
  }
  els.addBtn.addEventListener("click", function () { setAdd(!S.addOpen); });
  $$(".uc-seg button").forEach(function (b) { b.addEventListener("click", function () { setAddMode(b.dataset.mode); }); });
  $("#toManual").addEventListener("click", function () { setAddMode("manual"); });
  $("#toAgent").addEventListener("click", function () { setAddMode("agent"); });
  $$('[data-act="add-cancel"]').forEach(function (b) { b.addEventListener("click", function () { setAdd(false); }); });
  $("#chips").addEventListener("click", function (e) {
    var c = e.target.closest("[data-fill]");
    if (c) { $("#agentTa").value = c.dataset.fill; $("#agentTa").focus(); }
  });

  $("#agentSend").addEventListener("click", function () {
    var ta = $("#agentTa"), text = ta.value.trim();
    if (!text) { setSub("만들고 싶은 커맨드를 먼저 적어 주세요.", "is-warn", 3500); ta.focus(); return; }
    setSub("↗ 에이전트에게 커맨드 추가 요청 중…", "is-ask");
    MockApi.request(RID, text).then(function (res) {
      if (!res.ok) return fail(res, "추가 요청");
      ta.value = "";
      setAdd(false);
      setSub("✓ 요청 전달됨 · 에이전트가 커맨드를 등록하면 목록에 나타납니다", "is-ok", 6000);
    });
  });

  var addEd = codeEditor({ field: "line", placeholder: "실행할 셸 커맨드 (여러 줄 가능)", minRows: 2 });
  $("#addLineMount").appendChild(addEd.el);
  S.editors.add = addEd;
  $("#addManual").addEventListener("submit", function (e) {
    e.preventDefault();
    var f = e.target, err = $("#addErr");
    var draft = { label: f.label.value, cwd: f.cwd.value, prompt: f.prompt.value, line: addEd.ta.value, description: "" };
    if (!draft.label.trim() || !draft.line.trim()) { err.textContent = "제목과 셸 커맨드는 필수입니다."; err.hidden = false; return; }
    err.hidden = true;
    MockApi.create(RID, draft).then(function (res) {
      if (!res.ok) { err.textContent = "저장 실패 (" + res.status + "): " + ((res.body && (res.body.detail || res.body.error)) || ""); err.hidden = false; return fail(res, "생성"); }
      S.cmds.push(res.body.command);
      f.reset(); addEd.ta.value = ""; addEd.sync();
      setAdd(false);
      render();
      flash(res.body.command.id, "is-new");
      setSub("✓ “" + res.body.command.label + "” 추가됨", "is-ok", 4000);
    });
  });

  /* server push (agent registered a command via MCP) */
  MockApi.on("change", function (ev) {
    MockApi.list(RID).then(function (res) {
      if (!res.ok) return;
      var known = {};
      S.cmds.forEach(function (c) { known[c.id] = true; });
      S.cmds = res.body.commands;
      if (S.open && !byId(S.open.id)) { S.open = null; S.ask = null; }
      render();
      if (ev.reason === "agent_registered") {
        flash(ev.id, "is-new");
        var c = byId(ev.id);
        setSub("✓ 에이전트가 “" + (c ? c.label : "새 커맨드") + "” 를 등록했습니다", "is-ok", 6000);
      }
    });
  });

  /* ---------- event strip ---------- */
  var evCount = 0;
  function clock() { var d = new Date(); return [d.getHours(), d.getMinutes(), d.getSeconds()].map(function (n) { return String(n).padStart(2, "0"); }).join(":"); }
  function addEv(method, path, status, payload) {
    if (!evCount) els.evList.innerHTML = "";
    evCount++;
    var row = document.createElement("div");
    row.className = "ev is-fresh";
    var json = typeof payload === "string" ? payload : JSON.stringify(payload, null, 2);
    row.innerHTML = '<span class="ev-t">' + clock() + '</span><span class="ev-m ' + method + '">' + method + '</span><span class="ev-p">' + esc(path) + "</span>" +
      (status ? '<span class="ev-s' + (status >= 400 ? " bad" : "") + '">' + status + "</span>" : "") +
      '<span class="ev-b" title="클릭: 본문 펼치기">' + esc(typeof payload === "string" ? payload : JSON.stringify(payload)) + "</span>";
    row.dataset.full = json;
    row.addEventListener("click", function () {
      var open = row.classList.toggle("is-open");
      $(".ev-b", row).textContent = open ? row.dataset.full : (typeof payload === "string" ? payload : JSON.stringify(payload));
    });
    els.evList.insertBefore(row, els.evList.firstChild);
    while (els.evList.children.length > 24) els.evList.removeChild(els.evList.lastChild);
    els.evList.scrollTop = 0;
  }
  MockApi.on("call", function (ev) {
    if (ev.method === "GET") return;              // list refreshes are noise
    addEv(ev.method, ev.path, ev.method === "MCP" ? 0 : ev.status, { req: ev.req, res: ev.body });
  });
  MockApi.on("chat", function (chat) { addEv("CHAT", "→ " + chat.to + " (lead 채팅)", 0, chat.text); });
  $("#evClear").addEventListener("click", function () {
    evCount = 0;
    els.evList.innerHTML = '<div class="ev-empty">아직 이벤트가 없습니다. ▶ 를 1초간 길게 눌러 보세요.</div>';
  });

  /* ---------- toolbar: theme, reset, failure sim ---------- */
  var root = document.documentElement;
  function paintTheme() {
    var dark = root.dataset.theme === "dark";
    $("#themeIco").innerHTML = dark ? I.sun() : I.moon();
    $("#themeLbl").textContent = dark ? "라이트 모드" : "다크 모드";
    $("#themeBtn").setAttribute("aria-pressed", String(!dark));
  }
  $("#themeBtn").addEventListener("click", function () { root.dataset.theme = root.dataset.theme === "dark" ? "light" : "dark"; paintTheme(); });
  $("#failToggle").addEventListener("change", function (e) { MockApi.configure({ fail: e.target.checked }); setSub(e.target.checked ? "API 실패 시뮬레이션 켜짐 — 변경 요청이 503을 반환합니다" : DEFAULT_HINT, e.target.checked ? "is-warn" : ""); });
  $("#resetBtn").addEventListener("click", function () {
    WsHoldConfirm.cancelAll();
    S.open = null; S.ask = null; S.edits = {};
    $("#evClear").click();
    MockApi.reset();
    setSub(DEFAULT_HINT, "");
  });

  /* ---------- boot ---------- */
  $("#icoTerm").innerHTML = I.term(16);
  $("#icoTermPop").innerHTML = I.term(15);
  $("#icoTermTrig").innerHTML = I.term(14);
  $("#icoPlus").innerHTML = I.plus();
  $("#icoClose").innerHTML = I.x(15);
  $("#icoSend1").innerHTML = I.send();
  paintTheme();
  setSub(DEFAULT_HINT, "");
  MockApi.list(RID).then(function (res) {
    S.cmds = res.body.commands;
    render();
    setPop(true);
  });
})();
