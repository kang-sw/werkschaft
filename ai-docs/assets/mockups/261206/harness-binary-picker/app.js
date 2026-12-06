/* app.js — UI + state. Talks to the daemon only through window.MockApi. */
(function () {
  "use strict";
  const api = window.MockApi;
  const META = {
    claude: {title: "Claude Code", mono: "C", ic: "ic-claude"},
    codex: {title: "Codex CLI", mono: "X", ic: "ic-codex"},
    agy: {title: "Antigravity", mono: "A", ic: "ic-agy"}
  };
  const ORDER = ["claude", "codex", "agy"];
  const CUSTOM = "__custom__";

  const ui = {
    view: "settings", layout: "A",
    status: null, loading: true,
    busy: {},        // harness -> "save" | "rescan"
    custom: {},      // harness -> {value, error, checking}
    open: {},        // Option B: harness -> editor expanded
    flash: {},       // harness -> {text, tone}
    focus: null,
    onbMsg: ""
  };
  const root = document.getElementById("root");

  function el(tag, cls, text) {
    const n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text != null) n.textContent = text;
    return n;
  }
  function add(p, ...kids) { kids.forEach(k => k && p.append(k)); return p; }
  function pill(text, tone, mono) { return el("span", "pill" + (tone ? " " + tone : "") + (mono ? " mono" : ""), text); }
  function btn(text, cls, fn, title) {
    const b = el("button", "ab " + (cls || ""), text);
    b.type = "button";
    if (title) b.title = title;
    b.addEventListener("click", fn);
    return b;
  }
  function spinner() { return el("span", "spin"); }
  function pathEl(p, cls) { const s = el("span", "path" + (cls ? " " + cls : ""), p || "—"); s.title = p; return s; }
  const item = id => ui.status && ui.status.harness_auth.find(i => i.harness === id);

  async function load() {
    ui.status = await api.getStatus();
    ui.loading = false;
  }
  function flash(id, text, tone) {
    ui.flash[id] = {text, tone};
    clearTimeout(flash[id]);
    flash[id] = setTimeout(() => { delete ui.flash[id]; render(); }, 3200);
  }

  // ---- actions ----
  async function save(id, value, okText) {
    ui.busy[id] = "save"; render();
    try {
      await api.configSet("harness." + id + ".binary_path", value);
      delete ui.custom[id];
      ui.open[id] = false;
      await load();
      ui.busy[id] = "";
      flash(id, okText || "✓ 저장됨 · harness." + id + ".binary_path", "ok");
    } catch (e) {
      ui.busy[id] = "";
      if (ui.custom[id]) ui.custom[id].error = api.__errorText(e.code);
      else flash(id, api.__errorText(e.code), "fail");
    }
    render();
  }
  async function rescan(id) {
    ui.busy[id] = "rescan";
    ORDER.forEach(h => { if (h !== id) ui.busy[h] = ui.busy[h] || ""; });
    render();
    const before = item("codex") && item("codex").available;
    const r = await api.rescan();
    await load();
    ui.busy[id] = "";
    const cur = item(id);
    const n = cur.discovered_binaries.length;
    if (id && n && !before && id === "codex") flash(id, "✓ " + n + "개 발견 — 데몬 재시작 없이 반영됨", "ok");
    else flash(id, r.changed ? "✓ 다시 탐색 완료 · 후보 " + n + "개" : "변경 없음 · 후보 " + n + "개", r.changed ? "ok" : "");
    render();
  }
  async function onbRescan() {
    ui.busy.codex = "rescan"; ui.onbMsg = ""; render();
    const r = await api.rescan();
    await load();
    ui.busy.codex = "";
    ui.onbMsg = r.changed ? "✓ 새로 설치된 CLI를 찾았습니다 — 데몬 재시작 없이 반영됨" : "새로 발견된 CLI가 없습니다.";
    render();
  }
  function openCustom(id) {
    ui.custom[id] = {value: "", error: ""};
    ui.focus = "custom-" + id;
    render();
  }

  // ---- shared pieces ----
  function statePill(it) {
    if (it.configured_missing) return pill("지정 경로 누락", "warn");
    if (!it.available) return pill("미감지", "");
    return pill(it.binary_source === "configured" ? "지정 경로" : "Auto", it.binary_source === "configured" ? "pri" : "ok");
  }
  function candLabel(c) {
    return c.path + "   (" + c.source_label + (c.recommended ? " · 추천" : "") + (c.version ? " · " + c.version : "") + ")";
  }
  function resolvedLine(it) {
    const row = el("div", "bin-res");
    if (it.available) {
      add(row, pill("사용 중", "ok"), pathEl(it.resolved_binary));
      if (it.binary_source_label) row.append(pill(it.binary_source_label, ""));
      if (it.binary_version) row.append(pill(it.binary_version, "", true));
    } else if (it.configured_missing) {
      add(row, pill("사용 불가", "warn"), pathEl(it.configured_binary, "strike"));
    } else {
      add(row, pill("미감지", ""), el("span", "path dim", "PATH · %APPDATA%\\npm · 공식 설치 위치에서 찾지 못했습니다"));
    }
    return row;
  }
  function messageLine(id, it) {
    const f = ui.flash[id];
    if (f) { const m = el("div", "bin-msg flash " + (f.tone || ""), f.text); m.setAttribute("role", "status"); return m; }
    if (it.configured_missing) return el("div", "bin-msg warn", "지정한 경로에 파일이 없습니다. 자동으로 다른 바이너리로 바꾸지 않습니다 — Auto로 복원하거나 경로를 고치세요.");
    if (!it.available) return el("div", "bin-msg", "방금 설치했다면 데몬 재시작 없이 다시 탐색하세요.");
    return null;
  }
  function rescanBtn(id, it, primary) {
    const busy = ui.busy[id] === "rescan";
    const b = btn("", (primary ? "warn" : "pri"), () => rescan(id));
    b.disabled = !!ui.busy[id];
    b.append(busy ? spinner() : el("span", "", "↻"), el("span", "", busy ? "탐색 중…" : "다시 탐색"));
    b.title = "Registry PATH · %APPDATA%\\npm 을 다시 읽습니다 (재시작 불필요)";
    return b;
  }
  function customForm(id) {
    const c = ui.custom[id];
    const form = el("form", "custom");
    const inp = el("input", "");
    inp.type = "text"; inp.spellcheck = false; inp.autocomplete = "off";
    inp.placeholder = "C:\\Tools\\" + id + ".exe";
    inp.value = c.value; inp.dataset.focus = "custom-" + id;
    inp.setAttribute("aria-label", META[id].title + " 바이너리 절대 경로");
    if (c.error) inp.setAttribute("aria-invalid", "true");
    inp.addEventListener("input", () => { c.value = inp.value; if (c.error) { c.error = ""; inp.removeAttribute("aria-invalid"); const e = form.nextSibling; if (e && e.classList.contains("fail")) e.remove(); } });
    const ok = btn("적용", "solid", () => form.requestSubmit());
    ok.type = "submit"; ok.disabled = ui.busy[id] === "save";
    const cancel = btn("취소", "", () => { delete ui.custom[id]; render(); });
    form.addEventListener("submit", e => {
      e.preventDefault();
      const v = c.value.trim();
      if (!v) { c.error = "경로를 입력하세요."; render(); return; }
      save(id, v, "✓ 직접 경로 저장됨 · 파일 확인 완료");
    });
    inp.addEventListener("keydown", e => { if (e.key === "Escape") { delete ui.custom[id]; render(); } });
    add(form, inp, ok, cancel);
    const wrap = document.createDocumentFragment();
    wrap.append(form);
    if (c.error) wrap.append(el("div", "bin-msg fail", c.error));
    else wrap.append(el("div", "bin-msg", "절대 경로 필요 · 데모: 'missing' 이 들어가면 파일 없음으로 시뮬레이션"));
    return wrap;
  }

  // ---- Option A: always-visible one-row dropdown ----
  function binA(id, it) {
    const box = el("div", "bin" + (it.configured_missing ? " broken" : !it.available ? " missing" : ""));
    const line = el("div", "bin-line");
    line.append(el("span", "bin-lbl", "CLI 바이너리"));
    const wrap = el("div", "sel" + (it.configured_missing ? " warn" : ""));
    const sel = el("select", "");
    sel.setAttribute("aria-label", META[id].title + " CLI 바이너리");
    const addOpt = (v, t) => { const o = el("option", "", t); o.value = v; sel.append(o); };
    addOpt("", "Auto (우선순위 자동)");
    it.discovered_binaries.forEach(c => addOpt(c.path, candLabel(c)));
    if (it.configured_binary && !it.discovered_binaries.some(c => c.path === it.configured_binary)) {
      addOpt(it.configured_binary, it.configured_binary + (it.configured_missing ? "   (누락)" : "   (직접 지정)"));
    }
    addOpt(CUSTOM, "직접 경로 입력...");
    sel.value = ui.custom[id] ? CUSTOM : it.configured_binary;
    sel.disabled = !!ui.busy[id];
    sel.addEventListener("change", () => {
      if (sel.value === CUSTOM) openCustom(id);
      else { delete ui.custom[id]; save(id, sel.value); }
    });
    wrap.append(sel);
    add(line, wrap, statePill(it));
    if (ui.busy[id] === "save") line.append(spinner());
    box.append(line);
    if (ui.custom[id]) box.append(customForm(id));
    else {
      box.append(resolvedLine(it));
      const m = messageLine(id, it);
      m && box.append(m);
    }
    return box;
  }

  // ---- Option B: summary chip + expandable editor ----
  function binB(id, it) {
    const box = el("div", "bin" + (it.configured_missing ? " broken" : !it.available ? " missing" : ""));
    const line = el("div", "bin-line");
    line.append(el("span", "bin-lbl", "CLI 바이너리"));
    const chip = el("div", "sumchip");
    const shown = it.configured_missing ? it.configured_binary : it.resolved_binary;
    chip.append(shown ? pathEl(shown, it.configured_missing ? "strike" : "") : el("span", "path dim", "미감지"));
    if (it.available && it.binary_source_label) chip.append(pill(it.binary_source_label, ""));
    if (it.available && it.binary_version) chip.append(pill(it.binary_version, "", true));
    chip.append(statePill(it));
    const open = ui.open[id] || !!ui.custom[id];
    const tg = btn(open ? "닫기" : "변경", "pri", () => { ui.open[id] = !open; if (open) delete ui.custom[id]; render(); });
    tg.setAttribute("aria-expanded", String(open));
    tg.disabled = !!ui.busy[id];
    chip.append(tg);
    add(line, chip);
    if (it.configured_missing && !open) line.append(btn("Auto로 복원", "warn", () => save(id, "", "✓ Auto로 복원됨"), "지정 경로를 비우고 자동 탐색으로 되돌립니다"));
    if (!it.available && !open) line.append(rescanBtn(id, it, true));
    if (ui.busy[id] === "save") line.append(spinner());
    box.append(line);
    if (open) {
      const list = el("div", "opts");
      list.setAttribute("role", "radiogroup");
      const row = (val, title, extra) => {
        const on = !ui.custom[id] && it.configured_binary === val;
        const b = el("button", "opt" + (on ? " sel-on" : ""));
        b.type = "button"; b.setAttribute("role", "radio"); b.setAttribute("aria-checked", String(on));
        b.append(el("span", "dot"), el("span", "t", title));
        if (extra && extra.path) b.append(pathEl(extra.path));
        if (extra && extra.source_label) b.append(pill(extra.source_label, ""));
        if (extra && extra.recommended) b.append(pill("추천", "ok"));
        if (extra && extra.version) b.append(pill(extra.version, "", true));
        if (extra && extra.tag) b.append(pill(extra.tag, extra.tone));
        b.addEventListener("click", () => {
          if (val === CUSTOM) openCustom(id);
          else { delete ui.custom[id]; save(id, val); }
        });
        return b;
      };
      list.append(row("", "Auto (우선순위 자동)", it.available && !it.configured_binary ? {path: it.resolved_binary} : {}));
      it.discovered_binaries.forEach(c => list.append(row(c.path, "", c)));
      if (it.configured_binary && !it.discovered_binaries.some(c => c.path === it.configured_binary)) {
        list.append(row(it.configured_binary, "", {path: it.configured_binary, tag: it.configured_missing ? "누락" : "직접 지정", tone: it.configured_missing ? "warn" : "pri"}));
      }
      const cr = row(CUSTOM, "직접 경로 입력...");
      if (ui.custom[id]) { cr.classList.add("sel-on"); cr.querySelector(".dot").style.background = "var(--wb-primary)"; }
      list.append(cr);
      box.append(list);
      if (ui.custom[id]) box.append(customForm(id));
      else add(box, rescanBtnRow(id, it));
    } else {
      const m = messageLine(id, it);
      m && box.append(m);
    }
    return box;
  }
  function rescanBtnRow(id, it) {
    const r = el("div", "bin-res");
    r.append(rescanBtn(id, it, false));
    return r;
  }

  // ---- Settings view ----
  function providerBlock(id) {
    const it = item(id), meta = META[id];
    const blk = el("section", "acc-prov");
    blk.dataset.harness = id;
    const h = el("div", "acc-prov-h");
    const id_ = el("div", "acc-prov-id");
    id_.append(el("b", "", meta.title), el("span", "acc-prov-sub", "계정 슬롯 · 실행 바이너리"));
    h.append(el("span", "acc-mono-ic " + meta.ic, meta.mono), id_);
    const act = el("div", "acc-prov-act");
    if (ui.layout === "A") {
      if (it.configured_missing) act.append(btn("Auto로 복원", "warn", () => save(id, "", "✓ Auto로 복원됨"), "지정 경로를 비우고 자동 탐색으로 되돌립니다"));
      if (!it.available || it.configured_missing) act.append(rescanBtn(id, it, !it.configured_missing));
      else act.append(rescanBtn(id, it, false));
    }
    h.append(act);
    blk.append(h);
    const kids = el("div", "acc-kids");
    kids.append(ui.layout === "A" ? binA(id, it) : binB(id, it));
    blk.append(kids);
    return blk;
  }
  function piBlock() {
    const blk = el("section", "acc-prov pi-ref");
    const h = el("div", "acc-prov-h");
    const id_ = el("div", "acc-prov-id");
    id_.append(el("b", "", "Pi 런타임"), el("span", "acc-prov-sub", "기존 binary_path 행 · 정렬 기준"));
    h.append(el("span", "acc-mono-ic ic-pirpc", "π"), id_);
    blk.append(h);
    const kids = el("div", "acc-kids");
    const box = el("div", "bin");
    const line = el("div", "bin-line");
    const inp = el("div", "sumchip");
    inp.append(pathEl(ui.status.pi_runtime.binary_path), pill("v" + ui.status.pi_runtime.version, "", true));
    add(line, el("span", "bin-lbl", "binary_path"), inp);
    box.append(line);
    kids.append(box);
    blk.append(kids);
    return blk;
  }
  function renderSettings() {
    const g = el("section", "acc-grp");
    g.append(add(el("div", "acc-grp-h"), el("span", "acc-grp-n", "1"),
      add(el("div"), el("h3", "", "외부 CLI 하네스 계정"), el("p", "", "Claude Code · Codex CLI · Antigravity — 계정 슬롯과 실행 바이너리를 함께 관리합니다"))));
    ORDER.forEach(id => g.append(providerBlock(id)));
    g.append(piBlock());
    const demo = el("div", "mk-demo");
    demo.append(el("span", "", "데모:"), btn("↺ 초기 상태로 되돌리기 (Codex 재탐색 · AgY 복원 다시 보기)", "", reset));
    return add(el("div", "mk-col-inner"), g, demo);
  }

  // ---- Onboarding view ----
  function renderOnboarding() {
    const w = el("section", "wob");
    w.append(el("h3", "", "1단계 · 하네스 준비 상태"), el("p", "lead", "사용할 CLI 하네스를 하나 이상 준비하세요. 방금 설치했다면 다시 탐색만 누르면 됩니다."));
    const cards = el("div", "wob-cards");
    ORDER.forEach(id => {
      const it = item(id);
      const c = el("article", "wob-card");
      c.dataset.harness = id;
      const head = el("div", "wob-card-head");
      head.append(el("span", "acc-mono-ic " + META[id].ic, META[id].mono), el("span", "wob-card-name", META[id].title));
      head.append(it.available ? pill("준비됨", "ok") : it.configured_missing ? pill("경로 누락", "warn") : pill("미설치", ""));
      c.append(head);
      if (it.available) {
        const f = el("div", "wob-found");
        f.append(pathEl(it.resolved_binary), add(el("div", "bin-res"), ...[it.binary_source_label && pill(it.binary_source_label, ""), it.binary_version && pill(it.binary_version, "", true)]));
        f.querySelector(".bin-res").style.paddingLeft = "0";
        c.append(f);
        if (id === "claude") c.append(el("p", "wob-note", "~/.local/bin 에서 자동으로 찾았습니다."));
      } else if (it.configured_missing) {
        c.append(el("p", "wob-note", "지정한 경로 " + it.configured_binary + " 가 없습니다. Account 설정에서 Auto로 복원하세요."));
        const a = el("div", "wob-acts");
        a.append(btnWob("Account 설정 열기", "ghost", () => setView("settings")));
        c.append(a);
      } else {
        c.append(el("p", "wob-note", "CLI를 찾지 못했습니다. 설치 후 아래 버튼으로 다시 탐색하세요."));
        const a = el("div", "wob-acts");
        const busy = ui.busy[id] === "rescan";
        const b = btnWob("", "primary", onbRescan);
        b.disabled = busy;
        b.append(busy ? spinner() : el("span", "", "↻"), el("span", "", busy ? "탐색 중…" : "다시 탐색"));
        a.append(b);
        c.append(a);
        if (ui.onbMsg) { const m = el("p", "wob-note flash", ui.onbMsg); m.setAttribute("role", "status"); c.append(m); }
      }
      cards.append(c);
    });
    w.append(cards);
    if (ui.onbMsg && item("codex").available) w.append(el("p", "wob-note flash", ui.onbMsg));
    const pi = el("div", "wob-pi");
    add(pi, el("b", "", "Pi 런타임"), pill("선택", ""), pill("설치됨 v" + ui.status.pi_runtime.version, "ok"));
    w.append(pi);
    const demo = el("div", "mk-demo");
    demo.append(el("span", "", "데모:"), btn("↺ 초기 상태로 되돌리기", "", reset));
    return add(el("div"), w, demo);
  }
  function btnWob(text, cls, fn) {
    const b = el("button", "wob-btn " + cls, text);
    b.type = "button"; b.addEventListener("click", fn);
    return b;
  }

  // ---- shell ----
  function render() {
    root.replaceChildren(ui.loading ? el("p", "mk-demo", "불러오는 중…") : ui.view === "settings" ? renderSettings() : renderOnboarding());
    if (ui.focus) {
      const t = root.querySelector('[data-focus="' + ui.focus + '"]');
      if (t) t.focus();
      ui.focus = null;
    }
    document.querySelectorAll("[data-view]").forEach(b => b.setAttribute("aria-pressed", String(b.dataset.view === ui.view)));
    document.querySelectorAll("[data-layout]").forEach(b => b.setAttribute("aria-pressed", String(b.dataset.layout === ui.layout)));
    document.querySelectorAll("#seg-theme [data-theme]").forEach(b => b.setAttribute("aria-pressed", String(b.dataset.theme === document.documentElement.dataset.theme)));
    document.getElementById("seg-layout").style.visibility = ui.view === "settings" ? "visible" : "hidden";
    document.querySelector(".mk-lbl").style.visibility = ui.view === "settings" ? "visible" : "hidden";
  }
  function setView(v) { ui.view = v; render(); }
  async function reset() {
    api.__reset(); ui.custom = {}; ui.open = {}; ui.flash = {}; ui.busy = {}; ui.onbMsg = "";
    await load(); render();
  }
  document.querySelectorAll("[data-view]").forEach(b => b.addEventListener("click", () => setView(b.dataset.view)));
  document.querySelectorAll("[data-layout]").forEach(b => b.addEventListener("click", () => { ui.layout = b.dataset.layout; render(); }));
  document.querySelectorAll("#seg-theme [data-theme]").forEach(b => b.addEventListener("click", () => { document.documentElement.dataset.theme = b.dataset.theme; render(); }));

  render();
  load().then(render);
}());
