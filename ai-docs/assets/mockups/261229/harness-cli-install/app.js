(function () {
  "use strict";
  var api = window.mockApi;
  var NAMES = { claude: "Claude Code", codex: "Codex", agy: "Antigravity" };
  var GLYPH = { claude: "C", codex: "X", agy: "A" };
  var OS = { windows: "Windows", macos: "macOS" };
  var ACTIVE = ["starting", "running", "cancelling"];
  var ui = {
    os: "windows", viewer: "local", pattern: "a", surface: "home",
    data: null,
    open: {},       // harness -> pre-execution/progress panel is shown (pattern A)
    modal: "",      // harness shown in the pattern B dialog
    custom: {},     // harness -> {value, error}
    flash: {},      // harness -> {text, tone}
    rescanning: ""
  };
  var poll = 0, epoch = 0;

  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text != null) n.textContent = text;
    return n;
  }
  function add(parent) {
    for (var i = 1; i < arguments.length; i++) if (arguments[i]) parent.appendChild(arguments[i]);
    return parent;
  }
  function btn(cls, text, fn, key) {
    var b = el("button", cls, text);
    b.type = "button";
    if (fn) b.addEventListener("click", fn);
    if (key) b.dataset.k = key;
    return b;
  }
  function $(id) { return document.getElementById(id); }
  function item(id) { return ui.data && ui.data.harness_auth.filter(function (h) { return h.harness === id; })[0]; }
  function installing(h) { return !!(h.install_attempt && ACTIVE.indexOf(h.install_attempt.state) >= 0); }
  function anyInstalling() { return ui.data.harness_auth.some(installing); }
  function stateOf(h) { return !h.available ? "missing" : h.auth_required ? "signin" : "ready"; }
  function clock(ms) {
    var s = Math.floor((ms || 0) / 1000);
    return String(Math.floor(s / 60)).padStart(2, "0") + ":" + String(s % 60).padStart(2, "0");
  }
  function chip(h) {
    var st = stateOf(h), label, tone;
    if (installing(h)) { label = h.install_attempt.state === "cancelling" ? "취소 중" : "설치 중"; tone = "pri"; }
    else if (st === "ready") { label = "준비 완료"; tone = "ok"; }
    else if (st === "signin") {
      var fresh = h.install_attempt && h.install_attempt.state === "succeeded";
      label = fresh ? "설치 완료 · 로그인 필요" : "로그인 필요"; tone = "warn";
    } else { label = "미설치"; tone = "muted"; }
    var c = el("span", "wob-chip", label);
    c.dataset.tone = tone;
    return c;
  }

  // ---- data -----------------------------------------------------------------
  function adopt(data) { ui.data = data; }
  function load() {
    var at = epoch;
    return api.get("/api/account/status").then(function (r) {
      if (at !== epoch || !r.ok) return;
      var before = ui.data ? shape(ui.data) : "";
      var justDone = r.data.harness_auth.filter(function (h) {
        var old = item(h.harness);
        return old && installing(old) && h.install_attempt && h.install_attempt.state === "succeeded";
      });
      adopt(r.data);
      if (before !== shape(r.data)) render(); else tickProgress();
      justDone.forEach(function (h) { rescan(h.harness, true); });
      schedule();
    });
  }
  function shape(d) {
    return d.harness_auth.map(function (h) {
      return [h.harness, h.available, h.auth_required, h.install_attempt && h.install_attempt.state, h.sign_in && h.sign_in.state].join(":");
    }).join("|");
  }
  function schedule() {
    clearTimeout(poll);
    var busy = ui.data.harness_auth.some(function (h) { return installing(h) || (h.sign_in && h.sign_in.state === "waiting"); });
    if (busy) poll = setTimeout(load, 400);
  }
  function tickProgress() {
    ui.data.harness_auth.forEach(function (h) {
      if (!installing(h)) return;
      var a = h.install_attempt;
      document.querySelectorAll('[data-elapsed="' + h.harness + '"]').forEach(function (n) { n.textContent = clock(a.elapsed_ms); });
      document.querySelectorAll('[data-log="' + h.harness + '"]').forEach(function (n) {
        var text = a.log_tail.join("\n");
        if (n.textContent !== text) { n.textContent = text; n.scrollTop = n.scrollHeight; }
      });
    });
  }
  function rescan(id, auto) {
    ui.rescanning = id;
    delete ui.flash[id];
    render();
    var at = epoch;
    api.post("/api/account/harness-binary/rescan", {}).then(function (r) {
      if (at !== epoch) return;
      ui.rescanning = "";
      adopt(r.data);
      var h = item(id);
      if (h.available) {
        ui.flash[id] = { tone: "ok", text: (auto ? "설치를 마치고 자동으로 다시 탐색했습니다." : "새로 설치된 CLI를 찾았습니다 — 데몬 재시작 없이 반영됨.") + (h.auth_required ? " 로그인하면 사용할 수 있습니다." : "") };
        ui.open[id] = false;
        if (ui.modal === id) closeModal();
      } else ui.flash[id] = { tone: "", text: "새로 발견된 CLI가 없습니다." };
      render();
      schedule();
    });
  }
  function start(id) {
    delete ui.flash[id];
    var at = epoch;
    api.post("/api/account/harness-install/start", { harness: id }).then(function (r) {
      if (at !== epoch) return;
      if (!r.ok) ui.flash[id] = { tone: "fail", text: "설치를 시작하지 못했습니다 (" + r.data.error + ")." };
      load();
    });
  }
  function cancelInstall(id) {
    var a = item(id).install_attempt;
    api.post("/api/account/harness-install/cancel", { harness: id, attempt: a.attempt }).then(load);
  }
  function signIn(id) {
    delete ui.flash[id];
    api.post("/api/account/harness-auth/start", { harness: id }).then(load);
  }
  function cancelSignIn(id) {
    api.post("/api/account/harness-auth/cancel", { harness: id }).then(load);
  }

  // ---- shared pieces --------------------------------------------------------
  function copy(h, button) {
    var text = h.install.command;
    var host = button.closest("dialog") || document.body;
    function done(ok) {
      if (ok) api.control.installedOnHost(h.harness);
      toast(ok ? OS[h.install.host_os] + "용 커맨드를 복사했습니다. 호스트 " + h.install.shell + "에서 실행한 뒤 ‘다시 탐색’을 누르세요."
        : "자동 복사가 막혀 있습니다. 아래 커맨드를 직접 선택해 복사하세요.", h);
    }
    function legacy() {
      var t = el("textarea", "sr");
      t.value = text;
      host.appendChild(t);
      t.select();
      var ok = false;
      try { ok = document.execCommand("copy"); } catch (e) { ok = false; }
      t.remove();
      button.focus();
      done(ok);
    }
    if (navigator.clipboard && navigator.clipboard.writeText) navigator.clipboard.writeText(text).then(function () { done(true); }, legacy);
    else legacy();
  }
  var toastTimer = 0;
  function toast(msg, h) {
    var t = $("toast");
    t.textContent = "";
    add(t, el("span", "", msg));
    if (msg.indexOf("자동 복사") === 0) add(t, el("code", "toast-cmd", h.install.command));
    t.hidden = false;
    // A modal dialog sits in the top layer, so the toast moves inside it.
    ($("modal").open ? $("modal") : document.body).appendChild(t);
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () { t.hidden = true; }, 6000);
  }
  function copyBtn(h, cls, label) {
    var label2 = label || (ui.viewer === "remote" ? OS[h.install.host_os] + " 호스트용 커맨드 복사" : "커맨드 복사");
    var b = btn(cls, label2, function () { copy(h, b); }, "copy-" + h.harness);
    b.title = h.install.command;
    return b;
  }
  function openPanel(id) {
    if (ui.pattern === "a") { ui.open[id] = true; render(); return; }
    ui.modal = id;
    render();
    if (!$("modal").open) $("modal").showModal();
  }
  function closeModal() {
    ui.modal = "";
    if ($("modal").open) $("modal").close();
  }
  function closePanel(id) {
    ui.open[id] = false;
    if (ui.modal === id) closeModal();
    render();
  }
  function installBtn(h, cls) {
    if (!h.install.can_run) return null;
    var b = btn(cls, "설치", function () { openPanel(h.harness); }, "install-" + h.harness);
    if (anyInstalling()) { b.disabled = true; b.title = "다른 CLI를 설치하는 중입니다"; }
    return b;
  }
  function openCustom(id) {
    ui.surface = "settings";
    ui.custom[id] = ui.custom[id] || { value: "", error: "" };
    closeModal();
    render();
    var i = $("custom-" + id);
    if (i) { i.focus(); i.scrollIntoView({ block: "center" }); }
  }

  /* Body shared by pattern A (card drawer) and pattern B (dialog):
   * confirm -> progress -> cancelled / failed. */
  function flow(h, inModal) {
    var id = h.harness, a = h.install_attempt, state = a ? a.state : "";
    var box = el("div", "flow");
    var k = function (n) { return n + "-" + id + (inModal ? "-m" : ""); };

    function command() {
      var w = el("div", "cmd");
      add(w, el("div", "cmd-h", OS[h.install.host_os] + " · " + h.install.shell));
      var c = el("code", "", h.install.command);
      c.tabIndex = 0;
      return add(w, c);
    }
    function log() {
      var p = el("pre", "log", a.log_tail.join("\n"));
      p.dataset.log = id;
      p.tabIndex = 0;
      p.setAttribute("aria-label", NAMES[id] + " 설치 로그");
      setTimeout(function () { p.scrollTop = p.scrollHeight; }, 0);
      return p;
    }
    var acts = el("div", "acts");

    if (installing(h)) {
      var head = el("div", "run-h");
      head.setAttribute("role", "status");
      var sp = el("span", "spin");
      sp.setAttribute("aria-hidden", "true");
      var time = el("time", "elapsed", clock(a.elapsed_ms));
      time.dataset.elapsed = id;
      add(head, sp, el("b", "", state === "cancelling" ? "설치 프로세스를 종료하는 중…" : "공식 설치 스크립트 실행 중…"), el("span", "grow"), time);
      var cancel = btn("wob-btn wob-ghost", "취소", function () { cancelInstall(id); }, k("cancel"));
      cancel.disabled = state === "cancelling";
      add(acts, cancel);
      if (inModal) add(acts, btn("wob-link", "창 닫기 (설치는 계속)", function () { closePanel(id); }, k("hide")));
      return add(box, head, log(), acts);
    }
    if (state === "succeeded") {
      var w = el("div", "run-h");
      var sp2 = el("span", "spin");
      add(w, sp2, el("b", "", "설치 완료 — CLI를 다시 탐색하는 중…"));
      return add(box, w, log());
    }
    if (state === "failed" || state === "cancelled") {
      var warn = el("div", "callout " + (state === "failed" ? "fail" : "warn"));
      warn.setAttribute("role", "alert");
      var title = state === "cancelled" ? "설치를 취소했습니다"
        : a.reason === "network" ? "네트워크 연결에 실패했습니다" : "설치 스크립트가 입력을 요구해 중단했습니다";
      var body = state === "cancelled" ? "일부 파일이 남아 있을 수 있습니다. 다시 설치하거나, 터미널에서 직접 실행해 상태를 확인하세요."
        : a.reason === "network" ? "프록시·방화벽 설정을 확인한 뒤 다시 시도하세요." : "여기서는 질문에 답할 수 없습니다. 커맨드를 복사해 터미널에서 직접 실행하세요.";
      add(warn, el("b", "", title), el("span", "", body));
      add(acts, h.install.can_run ? btn("wob-btn wob-primary", "다시 시도", function () { start(id); }, k("retry")) : null,
        copyBtn(h, "wob-btn wob-ghost", "커맨드 복사"),
        btn("wob-btn wob-ghost", "다시 탐색", function () { rescan(id); }, k("rs")),
        btn("wob-link", "직접 경로 지정", function () { openCustom(id); }, k("path")),
        btn("wob-link", "닫기", function () { closePanel(id); }, k("close")));
      return add(box, warn, log(), el("p", "fine", "로그의 계정·자격 증명 정보는 가려서 표시합니다."), command(), acts);
    }
    add(acts, btn("wob-btn wob-primary", "설치 시작", function () { start(id); }, k("go")),
      copyBtn(h, "wob-btn wob-ghost", "커맨드만 복사"),
      btn("wob-btn wob-ghost", "취소", function () { closePanel(id); }, k("no")));
    return add(box, command(), el("p", "fine", "제공사의 공식 설치 스크립트를 내려받아 이 컴퓨터에서 실행합니다."), acts);
  }

  function flashNode(id) {
    var f = ui.flash[id];
    if (!f) return null;
    var p = el("p", "wob-feedback", f.text);
    p.dataset.kind = f.tone;
    p.setAttribute("role", "status");
    return p;
  }
  function signInNode(h) {
    if (!h.sign_in || h.sign_in.state !== "waiting") return null;
    var box = el("div", "wob-attempt");
    box.setAttribute("role", "status");
    var p = el("p", "wob-attempt-text");
    var sp = el("span", "spin warn");
    add(p, sp, document.createTextNode("로그인이 끝나기를 기다리는 중…"));
    return add(box, p, btn("wob-btn wob-ghost", "취소", function () { cancelSignIn(h.harness); }, "nosign-" + h.harness));
  }
  function rescanBtn(h, cls) {
    var busy = ui.rescanning === h.harness;
    var b = btn(cls, "", function () { rescan(h.harness); }, "rescan-" + h.harness);
    var ico = el("span", busy ? "spin" : "", busy ? "" : "↻");
    ico.setAttribute("aria-hidden", "true");
    add(b, ico, el("span", "", busy ? "탐색 중…" : "다시 탐색"));
    b.disabled = !!ui.rescanning;
    return b;
  }

  // ---- surface 1: onboarding cards ------------------------------------------
  function card(h) {
    var id = h.harness, st = stateOf(h), a = h.install_attempt;
    var expanded = ui.pattern === "a" && st === "missing" && (ui.open[id] || installing(h));
    var c = el("article", "wob-card" + (expanded ? " expanded" : ""));
    c.dataset.state = st;
    var head = el("div", "wob-card-head");
    add(head, el("span", "wob-glyph", GLYPH[id]), el("span", "wob-card-name", NAMES[id]), chip(h));
    add(c, head);
    if (h.available) {
      var found = el("div", "wob-found");
      var p = el("span", "wob-bin-path", h.binary_path);
      p.title = h.binary_path;
      var meta = el("div", "wob-bin-meta");
      add(meta, el("span", "wob-bin-pill", h.binary_source === "explicit" ? "지정 경로" : "자동 탐색"), el("span", "wob-bin-pill mono", h.version));
      add(c, add(found, p, meta));
    }
    if (st === "signin") add(c, el("p", "wob-card-note", "여기에서 바로 로그인할 수 있습니다. 제공자 페이지가 브라우저에서 열립니다."));
    if (st === "missing" && !expanded) {
      var note = installing(h) ? "설치를 진행하는 중입니다."
        : a && a.state === "failed" ? "설치에 실패했습니다. 로그를 확인하세요."
        : a && a.state === "cancelled" ? "설치를 취소했습니다. 일부 파일이 남아 있을 수 있습니다."
        : h.install.can_run ? "이 컴퓨터에 CLI가 없습니다. 바로 설치할 수 있습니다."
        : "원격에서는 설치를 실행할 수 없습니다. " + OS[h.install.host_os] + " 호스트에서 커맨드를 실행하세요.";
      add(c, el("p", "wob-card-note", note));
    }
    add(c, flashNode(id), signInNode(h));
    if (expanded) return add(c, flow(h, false));
    var acts = el("div", "wob-card-acts");
    if (st === "signin" && !(h.sign_in && h.sign_in.state === "waiting")) add(acts, btn("wob-btn wob-primary", "로그인", function () { signIn(id); }, "signin-" + id));
    if (st === "missing") {
      if (installing(h)) add(acts, btn("wob-btn wob-primary", "진행 보기", function () { openPanel(id); }, "view-" + id));
      else if (a && (a.state === "failed" || a.state === "cancelled") && h.install.can_run) add(acts, btn("wob-btn wob-primary", "자세히 · 다시 시도", function () { openPanel(id); }, "view-" + id));
      else add(acts, installBtn(h, "wob-btn wob-primary"));
      add(acts, copyBtn(h, "wob-btn wob-ghost"), rescanBtn(h, "wob-btn wob-ghost"));
    }
    if (acts.children.length) add(c, acts);
    return c;
  }
  function renderHome(root) {
    add(root, el("h3", "wob-step-title", "에이전트 하네스 확인"),
      el("p", "wob-step-lead", "Werkschaft는 각 코딩 에이전트의 CLI로 에이전트를 실행합니다. 준비된 하네스가 하나만 있어도 세션을 시작할 수 있습니다."));
    var cards = el("div", "wob-cards");
    ui.data.harness_auth.forEach(function (h) { add(cards, card(h)); });
    add(root, cards);
    var pi = el("div", "wob-pi"), c = el("span", "wob-chip", "준비됨 " + ui.data.pi_runtime.version);
    c.dataset.tone = "ok";
    add(pi, el("span", "wob-pi-name", "Pi 런타임"), el("span", "wob-opt", "SDK 번들 포함 · 별도 설치 없음"), c);
    add(root, pi);
    if (ui.os === "windows") add(root, el("p", "footnote", "선택 사항: Git for Windows(Git Bash)가 있으면 셸 도구와 Claude Code의 Bash 도구를 쓸 수 있습니다. 없어도 계속 진행할 수 있습니다."));
    if (!ui.data.harness_auth.some(function (h) { return stateOf(h) === "ready"; }))
      add(root, el("p", "wob-note", "아직 준비된 하네스가 없습니다. 그래도 계속 진행하고 나중에 설정할 수 있습니다."));
  }

  // ---- surface 2: settings > account binary picker --------------------------
  function pill(text, tone) { return el("span", "acc-bin-pill" + (tone ? " " + tone : ""), text); }
  function provider(h) {
    var id = h.harness, st = stateOf(h), custom = ui.custom[id];
    var sec = el("section", "acc-prov");
    var head = el("div", "acc-prov-h");
    var title = el("div", "acc-prov-id");
    var b = el("b", "", NAMES[id]);
    add(b, chip(h));
    add(title, b, el("span", "acc-prov-sub", st === "missing" ? "CLI 바이너리 미감지" : st === "signin" ? "로그아웃됨" : "로그인됨"));
    var act = el("div", "acc-prov-act");
    if (st === "signin" && !(h.sign_in && h.sign_in.state === "waiting")) add(act, btn("ab solid", "로그인", function () { signIn(id); }, "s-signin-" + id));
    if (st === "missing") {
      if (installing(h)) add(act, btn("ab solid", "진행 보기", function () { openPanel(id); }, "s-view-" + id));
      else add(act, installBtn(h, "ab solid"));
      add(act, copyBtn(h, "ab"));
    }
    add(act, rescanBtn(h, "ab pri"));
    add(head, el("span", "acc-mono-ic ic-" + id, GLYPH[id]), title, act);
    add(sec, head);

    var kids = el("div", "acc-kids");
    var box = el("div", "acc-bin" + (st === "missing" ? " is-missing" : ""));
    var line = el("div", "acc-bin-line");
    var sel = el("div", "acc-bin-sel"), s = el("select");
    s.setAttribute("aria-label", NAMES[id] + " CLI 바이너리");
    add(s, el("option", "", h.available ? (h.binary_source === "explicit" ? h.binary_path + " (직접 지정)" : "Auto (우선순위 자동)") : "Auto (우선순위 자동)"),
      el("option", "", "직접 경로 입력…"));
    s.addEventListener("change", function () { if (s.selectedIndex === 1) openCustom(id); });
    add(line, el("span", "acc-bin-lbl", "CLI 바이너리"), add(sel, s),
      st === "missing" ? pill("미감지") : h.binary_source === "explicit" ? pill("지정 경로", "pri") : pill("Auto", "ok"),
      btn("ab", "직접 입력", function () { if (ui.custom[id]) { delete ui.custom[id]; render(); } else openCustom(id); }, "s-custom-" + id));
    add(box, line);
    if (custom) {
      var form = el("form", "acc-bin-custom");
      var inp = el("input", "acc-bin-inp");
      inp.id = "custom-" + id;
      inp.dataset.k = "custom-" + id;
      inp.value = custom.value;
      inp.spellcheck = false;
      inp.placeholder = ui.os === "windows" ? "C:\\path\\to\\" + id + ".exe" : "/path/to/" + id;
      inp.setAttribute("aria-label", NAMES[id] + " 바이너리 절대 경로");
      inp.addEventListener("input", function () { custom.value = inp.value; });
      var go = el("button", "ab solid", "적용");
      go.type = "submit";
      add(form, inp, go, btn("ab", "취소", function () { delete ui.custom[id]; render(); }, "s-cc-" + id));
      form.addEventListener("submit", function (e) {
        e.preventDefault();
        api.post("/api/account/harness-binary/select", { harness: id, path: custom.value }).then(function (r) {
          if (!r.ok) custom.error = "절대 경로를 입력하세요.";
          else { delete ui.custom[id]; adopt(r.data); ui.flash[id] = { tone: "ok", text: "저장됨" }; }
          render();
        });
      });
      add(box, form, el("div", "acc-bin-msg" + (custom.error ? " fail" : ""), custom.error || "실행 파일의 절대 경로를 입력하세요."));
    } else {
      var res = el("div", "acc-bin-res");
      if (h.available) add(res, pill("사용 중", "ok"), el("span", "acc-bin-path", h.binary_path), pill(h.version));
      else add(res, el("span", "acc-bin-path dim", "PATH 및 기본 설치 위치에서 찾지 못했습니다"));
      add(box, res);
    }
    add(kids, box, flashNode(id), signInNode(h));
    if (ui.pattern === "a" && st === "missing" && (ui.open[id] || installing(h))) add(kids, flow(h, false));
    return add(sec, kids);
  }
  function renderSettings(root) {
    add(root, el("h3", "wob-step-title", "설정 › 계정"), el("p", "wob-step-lead", "하네스별 CLI 바이너리와 로그인 상태를 관리합니다."));
    var grp = el("div", "acc-grp account-panel");
    var head = el("div", "acc-grp-h"), t = el("div");
    add(t, el("h3", "", "코딩 에이전트 하네스"), el("p", "", "CLI 바이너리 · 로그인"));
    add(grp, add(head, el("span", "acc-grp-n", "1"), t));
    ui.data.harness_auth.forEach(function (h) { add(grp, provider(h)); });
    add(root, grp);
  }

  function render() {
    if (!ui.data) return;
    var key = document.activeElement && document.activeElement.dataset.k;
    var root = $("view");
    root.textContent = "";
    $("shell").dataset.surface = ui.surface;
    (ui.surface === "home" ? renderHome : renderSettings)(root);
    var dlg = $("modal-body");
    dlg.textContent = "";
    if (ui.modal) {
      var h = item(ui.modal);
      var head = el("div", "modal-h");
      var title = el("b", "", NAMES[h.harness] + " 설치");
      title.id = "modal-title";
      var x = btn("ibtn", "✕", function () { closePanel(h.harness); }, "x-m");
      x.setAttribute("aria-label", "닫기");
      x.title = installing(h) ? "창 닫기 (설치는 계속됩니다)" : "닫기";
      add(head, el("span", "wob-glyph", GLYPH[h.harness]), title, chip(h), el("span", "grow"), x);
      add(dlg, head, flow(h, true));
    }
    if (key) {
      var f = document.querySelector('[data-k="' + key + '"]');
      if (f) f.focus({ preventScroll: true });
    }
  }

  // ---- mockup controls ------------------------------------------------------
  function restart() {
    epoch++;
    clearTimeout(poll);
    ui.data = null; ui.open = {}; ui.custom = {}; ui.flash = {}; ui.rescanning = "";
    closeModal();
    $("toast").hidden = true;
    load();
  }
  document.querySelectorAll("[data-ctl]").forEach(function (group) {
    var name = group.dataset.ctl;
    group.addEventListener("click", function (e) {
      var b = e.target.closest("button");
      if (!b) return;
      ui[name] = b.dataset.v;
      group.querySelectorAll("button").forEach(function (x) { x.setAttribute("aria-pressed", String(x === b)); });
      if (name === "os") { api.control.set("os", b.dataset.v); restart(); return; }
      if (name === "viewer") {
        api.control.set("viewer", b.dataset.v);
        if (b.dataset.v === "remote") ui.open = {};
        closeModal();
        load().then(render);
        return;
      }
      if (name === "pattern") { ui.open = {}; closeModal(); }
      render();
    });
  });
  $("scenario").addEventListener("change", function (e) { api.control.set("scenario", e.target.value); });
  $("reset").addEventListener("click", function () { api.control.reset(); restart(); });
  $("modal").addEventListener("close", function () {
    // Esc closes the dialog only; a running install keeps going.
    if (ui.modal) { ui.modal = ""; render(); }
  });
  load();
})();
