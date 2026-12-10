/* Interactive Settings -> Account -> External CLI Harness Accounts mockup (proposed vs legacy UX). */
(function () {
  "use strict";

  const HARNESS_ORDER = ["claude", "codex", "agy"];
  const HARNESS_META = {
    claude: {title: "Claude Code", monogram: "C", iconClass: "ic-claude", dirLabel: "기존 CLAUDE_CONFIG_DIR 폴더", dirPlaceholder: "/path/to/claude-config", dirHelp: "기본 홈(~/.claude)이 아닌 기존 격리된 CLAUDE_CONFIG_DIR 디렉터리의 절대 경로입니다."},
    codex: {title: "Codex CLI", monogram: "X", iconClass: "ic-codex", dirLabel: "기존 CODEX_HOME 폴더", dirPlaceholder: "/path/to/codex-home", dirHelp: "기본 홈(~/.codex)이 아닌 기존 격리된 CODEX_HOME 디렉터리의 절대 경로입니다."},
    agy: {title: "Antigravity", monogram: "A", iconClass: "ic-agy", dirLabel: "", dirPlaceholder: "", dirHelp: ""}
  };
  const REAUTH_MODE_KEY = "ws.account.codexReauthMode";
  const pending = attempt => !!(attempt && ["starting", "waiting", "cancelling"].includes(attempt.state));

  function el(tag, cls, text) {
    const node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text !== undefined && text !== null) node.textContent = text;
    return node;
  }

  function append(parent, ...children) {
    for (const c of children) {
      if (c !== null && c !== undefined && c !== false) parent.append(c);
    }
    return parent;
  }

  function externalIcon() {
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("class", "i");
    svg.setAttribute("viewBox", "0 0 16 16");
    svg.setAttribute("aria-hidden", "true");
    const p = document.createElementNS("http://www.w3.org/2000/svg", "path");
    p.setAttribute("d", "M9.5 2.5H13.5V6.5M13.5 2.5L7 9M11.5 9V13.5H2.5V4.5H7");
    svg.append(p);
    return svg;
  }

  function ab(label, action, opts) {
    const o = opts || {};
    const btn = el("button", "acc-ab" + (o.cls ? " " + o.cls : ""));
    btn.type = o.submit ? "submit" : "button";
    if (o.title) btn.title = o.title;
    if (o.ariaLabel) btn.setAttribute("aria-label", o.ariaLabel);
    if (o.disabled) btn.disabled = true;
    btn.append(el("span", "", label));
    if (o.icon === "external") btn.append(externalIcon());
    if (action) btn.addEventListener("click", action);
    return btn;
  }

  function attachHoldConfirm(btn, onConfirm) {
    const DURATION = 1500;
    let timer = 0;
    let ready = false;
    let holding = false;

    function reset() {
      if (timer) { clearTimeout(timer); timer = 0; }
      holding = false;
      ready = false;
      btn.classList.remove("d-hold-active", "d-hold-ready");
      btn.style.removeProperty("--d-hold-dur");
    }

    function start() {
      if (btn.disabled || holding) return;
      holding = true;
      ready = false;
      btn.style.setProperty("--d-hold-dur", DURATION + "ms");
      btn.classList.add("d-hold-active");
      timer = window.setTimeout(() => {
        timer = 0;
        ready = true;
        btn.classList.add("d-hold-ready");
      }, DURATION);
    }

    function release(trigger) {
      if (!holding) return;
      const shouldConfirm = trigger && ready;
      reset();
      if (shouldConfirm) onConfirm();
    }

    btn.addEventListener("pointerdown", e => {
      if (e.button !== 0) return;
      start();
    });
    btn.addEventListener("pointerup", () => release(true));
    btn.addEventListener("pointerleave", () => release(false));
    btn.addEventListener("pointercancel", () => release(false));
    btn.addEventListener("keydown", e => {
      if ((e.key === " " || e.key === "Enter") && !e.repeat) {
        e.preventDefault();
        start();
      } else if (e.key === "Escape" && holding) {
        e.preventDefault();
        reset();
      }
    });
    btn.addEventListener("keyup", e => {
      if (e.key === " " || e.key === "Enter") release(true);
    });
    btn.addEventListener("blur", () => release(false));
  }

  function holdBar(label, ariaLabel, onConfirm, opts) {
    const o = opts || {};
    const btn = ab(label, null, {
      cls: "danger d-hold-btn" + (o.cls ? " " + o.cls : ""),
      ariaLabel,
      title: ariaLabel + " · 1.5초 길게 눌러 확인",
      disabled: o.disabled
    });
    attachHoldConfirm(btn, onConfirm);
    return btn;
  }

  function pill(label, tone, check) {
    const node = el("span", "acc-pill" + (tone ? " " + tone : "") + (check ? " has-check" : " dot"));
    if (check) node.append(el("span", "acc-check", "✓"));
    node.append(el("span", "lbl", label));
    return node;
  }

  function copyText(text, btn) {
    if (!text) return;
    const done = () => {
      const span = btn.querySelector("span") || btn;
      const prev = span.textContent;
      span.textContent = "복사됨";
      window.setTimeout(() => { if (btn.isConnected) span.textContent = prev; }, 1400);
    };
    if (navigator.clipboard && typeof navigator.clipboard.writeText === "function") {
      navigator.clipboard.writeText(text).then(done).catch(done);
    } else {
      done();
    }
  }

  function readPreferredMode(modes) {
    try {
      const saved = window.localStorage && window.localStorage.getItem(REAUTH_MODE_KEY);
      if (saved && modes.includes(saved)) return saved;
    } catch (_) {}
    return modes.includes("browser") ? "browser" : modes[0];
  }

  function savePreferredMode(mode) {
    try { if (window.localStorage) window.localStorage.setItem(REAUTH_MODE_KEY, mode); } catch (_) {}
  }

  function sourceLabel(src) {
    if (src === "path") return "PATH";
    if (src === "heuristic") return "자동 탐색";
    if (src === "explicit") return "지정 경로";
    return src || "";
  }

  function errorMessage(code) {
    const map = {
      config_dir_is_default: "기본 홈은 이미 기본 슬롯으로 등록되어 있습니다.",
      invalid_config_dir: "유효한 폴더 경로를 입력하세요.",
      invalid_auth_code: "로그인 코드 또는 콜백 URL을 입력하세요.",
      default_slot_immutable: "기본 슬롯은 이름을 변경하거나 삭제할 수 없습니다.",
      account_slot_not_found: "해당 계정 슬롯을 찾을 수 없습니다."
    };
    return map[code] || "요청을 처리하지 못했습니다. 다시 시도하세요.";
  }

  const mount = document.getElementById("account-mount");
  const modeCallout = document.getElementById("mode-callout");
  const btnProposed = document.getElementById("mode-proposed");
  const btnLegacy = document.getElementById("mode-legacy");
  const btnReset = document.getElementById("mock-reset-btn");

  const ui = {
    uxMode: "proposed", // "proposed" | "legacy"
    status: null,
    busy: false,
    rescanning: false,
    probingAgy: false,
    noticeByHarness: {}, // harness -> {text, tone}
    binFlash: {}, // harness -> {text, tone}
    binCustom: {}, // harness -> {value, error}
    modePicker: null, // {harness, slotId, isNew}
    addFolder: null, // {harness, label, dir, error}
    newLabelDraft: "",
    rename: null, // {harness, slotId, value, error}
    slotSignIn: null, // active sign-in object
    legacyAuthSignIn: null // legacy agy harness-auth object
  };

  function setHarnessNotice(harness, text, tone) {
    if (!text) delete ui.noticeByHarness[harness];
    else ui.noticeByHarness[harness] = {text, tone: tone || ""};
  }

  function clearInteractiveOverlays() {
    ui.modePicker = null;
    ui.addFolder = null;
    ui.rename = null;
    ui.slotSignIn = null;
    ui.legacyAuthSignIn = null;
    ui.newLabelDraft = "";
    ui.noticeByHarness = {};
  }

  async function loadStatus() {
    ui.status = await window.MockAccountApi.request("status");
    render();
  }

  async function switchSlot(harness, slotId) {
    if (ui.busy) return;
    ui.busy = true;
    render();
    try {
      ui.status = await window.MockAccountApi.request("slots/switch", {harness, slot_id: slotId});
      const slot = (ui.status.slots[harness] || []).find(s => s.id === slotId);
      setHarnessNotice(harness, "활성 계정을 " + (slot ? slot.label : slotId) + "(으)로 전환했습니다.", "ok");
    } catch (err) {
      setHarnessNotice(harness, errorMessage(err.code), "fail");
    } finally {
      ui.busy = false;
      render();
    }
  }

  async function removeSlot(harness, slot) {
    if (ui.busy || slot.id === "default") return;
    ui.busy = true;
    render();
    try {
      ui.status = await window.MockAccountApi.request("slots/remove", {harness, slot_id: slot.id, delete_dir: !!slot.managed});
      if (ui.slotSignIn && ui.slotSignIn.harness === harness && ui.slotSignIn.slot_id === slot.id) ui.slotSignIn = null;
      if (ui.modePicker && ui.modePicker.harness === harness && ui.modePicker.slotId === slot.id) ui.modePicker = null;
      setHarnessNotice(harness, "슬롯 " + slot.label + "을(를) 제거했습니다.", "");
    } catch (err) {
      setHarnessNotice(harness, errorMessage(err.code), "fail");
    } finally {
      ui.busy = false;
      render();
    }
  }

  async function saveRename(harness, slot) {
    if (!ui.rename || ui.busy) return;
    const trimmed = ui.rename.value.trim();
    if (!trimmed) {
      ui.rename.error = "슬롯 이름을 입력하세요.";
      render();
      return;
    }
    if (Array.from(trimmed).length > 80) {
      ui.rename.error = "슬롯 이름은 1~80자여야 합니다.";
      render();
      return;
    }
    ui.busy = true;
    render();
    try {
      await window.MockAccountApi.request("slots/rename", {harness, slot_id: slot.id, label: trimmed});
      ui.rename = null;
      ui.status = await window.MockAccountApi.request("status");
      setHarnessNotice(harness, "슬롯 이름을 " + trimmed + "(으)로 변경했습니다.", "ok");
    } catch (err) {
      ui.rename.error = errorMessage(err.code);
    } finally {
      ui.busy = false;
      render();
    }
  }

  async function startSlotSignIn({harness, slotId, mode, reauth, label}) {
    if (ui.busy) return;
    ui.busy = true;
    ui.modePicker = null;
    ui.addFolder = null;
    ui.rename = null;
    setHarnessNotice(harness, "", "");
    render();
    try {
      ui.slotSignIn = await window.MockAccountApi.request("slots/sign-in/start", {
        harness,
        slot_id: slotId || "",
        mode: mode || "browser",
        reauth: !!reauth,
        label: label || ""
      });
    } catch (err) {
      setHarnessNotice(harness, errorMessage(err.code), "fail");
    } finally {
      ui.busy = false;
      render();
    }
  }

  async function completeSlotSignIn(inputValue) {
    if (!ui.slotSignIn || ui.busy) return;
    ui.busy = true;
    render();
    try {
      const completed = await window.MockAccountApi.request("slots/sign-in/complete", {
        attempt: ui.slotSignIn.attempt,
        input: inputValue
      });
      ui.status = await window.MockAccountApi.request("status");
      const targetLabel = completed.label || completed.slot_id || "새 계정";
      const msg = completed.reauth
        ? targetLabel + " 로그인 새로 고침 완료."
        : "새 관리형 슬롯 '" + targetLabel + "'을(를) 추가했습니다.";
      setHarnessNotice(completed.harness, msg, "ok");
      ui.slotSignIn = null;
      ui.newLabelDraft = "";
    } catch (err) {
      setHarnessNotice(ui.slotSignIn.harness, errorMessage(err.code), "fail");
    } finally {
      ui.busy = false;
      render();
    }
  }

  async function cancelSlotSignIn() {
    if (!ui.slotSignIn || ui.busy) return;
    const h = ui.slotSignIn.harness;
    ui.busy = true;
    render();
    try {
      await window.MockAccountApi.request("slots/sign-in/cancel", {attempt: ui.slotSignIn.attempt});
      ui.slotSignIn = null;
      ui.newLabelDraft = "";
      setHarnessNotice(h, "로그인이 취소되었습니다.", "");
    } finally {
      ui.busy = false;
      render();
    }
  }

  async function submitAddFolder(harness) {
    if (!ui.addFolder || ui.busy) return;
    const dir = ui.addFolder.dir.trim();
    if (!dir) {
      ui.addFolder.error = "폴더 경로를 입력하세요.";
      render();
      return;
    }
    ui.busy = true;
    render();
    try {
      ui.status = await window.MockAccountApi.request("slots/add", {
        harness,
        label: ui.addFolder.label.trim(),
        config_dir: dir
      });
      const added = ui.status.slots[harness][ui.status.slots[harness].length - 1];
      ui.addFolder = null;
      setHarnessNotice(harness, "사용자 지정 슬롯 '" + added.label + "'을(를) 추가했습니다.", "ok");
    } catch (err) {
      ui.addFolder.error = errorMessage(err.code);
    } finally {
      ui.busy = false;
      render();
    }
  }

  async function rescanBinaries(harness) {
    if (ui.rescanning || ui.busy) return;
    ui.rescanning = true;
    render();
    try {
      ui.status = await window.MockAccountApi.request("harness-binary/rescan", {});
      const item = (ui.status.harness_auth || []).find(a => a.harness === harness);
      const cnt = item && Array.isArray(item.discovered_binaries) ? item.discovered_binaries.length : 0;
      ui.binFlash[harness] = {text: "다시 탐색 완료 · 후보 " + cnt + "개", tone: "ok"};
    } finally {
      ui.rescanning = false;
      render();
    }
  }

  async function selectBinary(harness, path, flashText) {
    if (ui.busy) return;
    ui.busy = true;
    render();
    try {
      ui.status = await window.MockAccountApi.request("harness-binary/select", {harness, path});
      delete ui.binCustom[harness];
      ui.binFlash[harness] = {text: flashText || "저장됨", tone: "ok"};
    } catch (err) {
      if (ui.binCustom[harness]) ui.binCustom[harness].error = errorMessage(err.code);
      else ui.binFlash[harness] = {text: errorMessage(err.code), tone: "fail"};
    } finally {
      ui.busy = false;
      render();
    }
  }

  async function reverifyAgy() {
    if (ui.probingAgy || ui.busy) return;
    ui.probingAgy = true;
    render();
    try {
      ui.status = await window.MockAccountApi.request("harness-auth/reverify", {harness: "agy"});
      const agy = (ui.status.harness_auth || []).find(a => a.harness === "agy");
      setHarnessNotice("agy", agy && agy.auth_required ? "다시 확인 결과: 재인증이 필요합니다." : "Antigravity 인증 상태를 확인했습니다.", agy && agy.auth_required ? "warn" : "ok");
    } finally {
      ui.probingAgy = false;
      render();
    }
  }

  // Legacy mode helpers for Antigravity default auth
  async function startLegacyAgyAuth() {
    if (ui.busy) return;
    ui.busy = true;
    ui.slotSignIn = null;
    render();
    try {
      ui.legacyAuthSignIn = await window.MockAccountApi.request("harness-auth/start", {harness: "agy"});
    } finally {
      ui.busy = false;
      render();
    }
  }

  async function completeLegacyAgyAuth(input) {
    if (!ui.legacyAuthSignIn || ui.busy) return;
    ui.busy = true;
    render();
    try {
      await window.MockAccountApi.request("harness-auth/complete", {
        harness: "agy",
        attempt: ui.legacyAuthSignIn.attempt,
        input
      });
      ui.legacyAuthSignIn = null;
      ui.status = await window.MockAccountApi.request("status");
      setHarnessNotice("agy", "Antigravity 기본 계정 로그인을 완료했습니다.", "ok");
    } catch (err) {
      setHarnessNotice("agy", errorMessage(err.code), "fail");
    } finally {
      ui.busy = false;
      render();
    }
  }

  async function cancelLegacyAgyAuth() {
    if (!ui.legacyAuthSignIn || ui.busy) return;
    ui.busy = true;
    render();
    try {
      await window.MockAccountApi.request("harness-auth/cancel", {
        harness: "agy",
        attempt: ui.legacyAuthSignIn.attempt
      });
      ui.legacyAuthSignIn = null;
      setHarnessNotice("agy", "로그인이 취소되었습니다.", "");
    } finally {
      ui.busy = false;
      render();
    }
  }

  function renderBinaryPicker(harness, authItem) {
    if (!authItem) return null;
    const box = el("div", "acc-bin");
    const line = el("div", "acc-bin-line");
    line.append(el("span", "acc-bin-lbl", "CLI 바이너리"));

    const wrap = el("div", "acc-bin-sel");
    const sel = el("select");
    sel.setAttribute("aria-label", HARNESS_META[harness].title + " CLI 바이너리");

    const autoOpt = el("option", "", "Auto (우선순위 자동)");
    autoOpt.value = "";
    sel.append(autoOpt);

    for (const d of (authItem.discovered_binaries || [])) {
      const parts = [d.path];
      const tags = [];
      if (d.version) tags.push(d.version);
      if (d.source) tags.push(sourceLabel(d.source));
      if (d.recommended) tags.push("추천");
      const opt = el("option", "", parts[0] + (tags.length ? " (" + tags.join(" · ") + ")" : ""));
      opt.value = d.path;
      sel.append(opt);
    }

    const customOpt = el("option", "", "직접 경로 입력…");
    customOpt.value = "__custom__";
    sel.append(customOpt);

    const customOpen = !!ui.binCustom[harness];
    sel.value = customOpen ? "__custom__" : (authItem.configured_override || "");
    sel.disabled = ui.busy || ui.rescanning;
    sel.addEventListener("change", () => {
      if (sel.value === "__custom__") {
        ui.binCustom[harness] = {value: authItem.configured_override || "", error: ""};
        render();
      } else {
        delete ui.binCustom[harness];
        selectBinary(harness, sel.value, sel.value ? "저장됨" : "Auto로 복원됨");
      }
    });
    wrap.append(sel);

    const statePill = authItem.configured_override
      ? el("span", "acc-bin-pill pri", "지정 경로")
      : el("span", "acc-bin-pill ok", "Auto");
    const customToggle = ab("직접 입력", () => {
      if (customOpen) delete ui.binCustom[harness];
      else ui.binCustom[harness] = {value: authItem.configured_override || "", error: ""};
      render();
    }, {cls: customOpen ? "pri" : "", disabled: ui.busy || ui.rescanning});

    append(line, wrap, statePill, customToggle);
    box.append(line);

    if (customOpen) {
      const form = el("form", "acc-bin-custom");
      const inp = el("input", "acc-bin-inp");
      inp.type = "text";
      inp.placeholder = "/path/to/" + harness;
      inp.value = ui.binCustom[harness].value;
      inp.addEventListener("input", () => {
        ui.binCustom[harness].value = inp.value;
        ui.binCustom[harness].error = "";
      });
      const applyBtn = ab("적용", null, {cls: "solid", submit: true, disabled: ui.busy});
      const cancelBtn = ab("취소", () => { delete ui.binCustom[harness]; render(); });
      form.addEventListener("submit", e => {
        e.preventDefault();
        const v = inp.value.trim();
        if (!v) {
          ui.binCustom[harness].error = "경로를 입력하세요.";
          render();
          return;
        }
        selectBinary(harness, v, "저장됨");
      });
      append(form, inp, applyBtn, cancelBtn);
      box.append(form);
      if (ui.binCustom[harness].error) {
        box.append(el("div", "acc-bin-msg fail", ui.binCustom[harness].error));
      } else {
        box.append(el("div", "acc-bin-msg", "실행 파일의 절대 경로를 입력하세요."));
      }
    } else {
      const res = el("div", "acc-bin-res");
      res.append(el("span", "acc-bin-pill ok", "사용 중"));
      res.append(el("span", "acc-bin-path", authItem.binary_path));
      if (authItem.binary_source) res.append(el("span", "acc-bin-pill", sourceLabel(authItem.binary_source)));
      if (authItem.version) res.append(el("span", "acc-bin-pill mono", authItem.version));
      box.append(res);
      if (ui.binFlash[harness]) {
        box.append(el("div", "acc-bin-msg " + (ui.binFlash[harness].tone || ""), ui.binFlash[harness].text));
      }
    }
    return box;
  }

  function renderModePickerDrawer(harness, list, pickerState) {
    const modes = (ui.status.slot_login_modes && ui.status.slot_login_modes[harness]) || ["browser"];
    const preferred = readPreferredMode(modes);
    const targetSlot = pickerState.isNew ? null : list.find(s => s.id === pickerState.slotId);
    const targetName = pickerState.isNew ? "새 계정 추가" : (targetSlot ? targetSlot.label : pickerState.slotId);

    const drawer = el("div", "acc-drawer");
    const head = el("div", "acc-dr-head");
    const title = el("div", "acc-dr-t");
    title.append(el("span", "acc-tag pri", pickerState.isNew ? "새 계정" : targetName));
    title.append(el("span", "", pickerState.isNew ? "Codex CLI 새 계정 로그인 방식 선택" : targetName + " 슬롯 로그인 새로 고침"));
    head.append(title);
    drawer.append(head);

    drawer.append(el("p", "hint", pickerState.isNew
      ? "새 관리형 슬롯을 만들고 로그인할 방식을 선택하세요. 마지막 선택을 기억합니다."
      : "이 슬롯의 자격 증명을 다시 로그인할 방식을 선택하세요. 마지막 선택을 기억합니다."));

    const grid = el("div", "acc-mode-grid");
    const modeBtns = el("div", "acc-mode-btns");

    for (const mode of modes) {
      const isPref = mode === preferred;
      const label = mode === "device_auth" ? "디바이스 로그인" : "브라우저 로그인";
      const btn = ab(label, () => {
        savePreferredMode(mode);
        startSlotSignIn({
          harness,
          slotId: pickerState.slotId,
          mode,
          reauth: !pickerState.isNew,
          label: ui.newLabelDraft
        });
      }, {cls: isPref ? "solid" : "pri", disabled: ui.busy});
      if (isPref) {
        btn.append(el("span", "acc-mode-badge", "최근 선택"));
      }
      modeBtns.append(btn);
    }

    const cancelBtn = ab("취소", () => {
      ui.modePicker = null;
      render();
    });
    append(grid, modeBtns, cancelBtn);
    drawer.append(grid);
    return drawer;
  }

  function renderSignInDrawer(harness, list, signIn) {
    const drawer = el("div", "acc-drawer");
    const isReauth = !!signIn.reauth;
    const slot = isReauth ? list.find(s => s.id === signIn.slot_id) : null;
    const slotName = slot ? slot.label : (signIn.slot_id === "default" ? "기본" : (signIn.label || signIn.slot_id));

    const head = el("div", "acc-dr-head");
    const title = el("div", "acc-dr-t");
    if (isReauth) {
      title.append(el("span", "acc-tag pri", slotName + " 슬롯"));
      title.append(el("span", "", slotName + " 로그인 새로 고침 (" + (signIn.mode === "device_auth" ? "디바이스" : "브라우저") + ")"));
    } else {
      title.append(el("span", "acc-tag pri", "새 관리형 슬롯"));
      title.append(el("span", "", HARNESS_META[harness].title + " 새 계정 추가 (" + (signIn.mode === "device_auth" ? "디바이스" : "브라우저") + ")"));
    }
    const statusRight = el("div", "account-actions");
    statusRight.append(pill(isReauth ? "로그인 새로 고침 중…" : "로그인 대기 중…", "busy"));
    head.append(title, statusRight);
    drawer.append(head);

    if (isReauth) {
      const note = signIn.slot_id === "default"
        ? "기본 슬롯(" + (slot?.config_dir || "기본 홈") + ")의 자격 증명을 새로 고칩니다. 슬롯 이름과 위치는 변경되지 않습니다."
        : "이미 실행 중인 세션은 계속 유지되며 다음 새 턴 또는 하위 프로세스 재시작 시 새로 고친 자격 증명을 적용합니다.";
      drawer.append(el("p", "hint", note));
    } else {
      const lblField = el("div", "account-field");
      const lblTitle = el("label", "", "계정 이름 (선택)");
      const lblInp = el("input", "acc-inp");
      lblInp.type = "text";
      lblInp.placeholder = "비워 두면 '새 계정 N'으로 자동 지정됩니다";
      lblInp.maxLength = 80;
      lblInp.value = ui.newLabelDraft;
      lblInp.addEventListener("input", () => {
        ui.newLabelDraft = lblInp.value;
        signIn.label = lblInp.value;
      });
      append(lblField, lblTitle, lblInp);
      drawer.append(lblField);
    }

    if (signIn.mode === "device_auth") {
      if (signIn.verify_url) {
        drawer.append(buildLinkCopyRow(signIn.verify_url, "인증 링크"));
      }
      if (signIn.user_code) {
        const codeField = el("div", "account-field");
        codeField.append(el("label", "", "일회용 디바이스 코드"));
        const codeRow = el("div", "account-copy-row");
        codeRow.append(el("span", "account-device-code", signIn.user_code));
        const copyCodeBtn = ab("코드 복사", () => copyText(signIn.user_code, copyCodeBtn), {cls: "pri"});
        codeRow.append(copyCodeBtn);
        codeField.append(codeRow);
        codeField.append(el("p", "hint", "아무 기기에서나 인증 링크를 열거나 복사한 뒤 이 코드를 입력하세요."));
        drawer.append(codeField);
      }
      const foot = el("div", "acc-dr-foot");
      foot.append(ab("취소", cancelSlotSignIn, {disabled: ui.busy}));
      foot.append(ab("로그인 성공 시뮬레이션", () => {
        signIn.label = ui.newLabelDraft;
        completeSlotSignIn("device-auth-ok");
      }, {cls: "solid", disabled: ui.busy}));
      drawer.append(foot);
    } else {
      if (signIn.authorize_url) {
        drawer.append(buildLinkCopyRow(signIn.authorize_url, "로그인 링크 (로컬 또는 다른 기기)"));
      }
      const form = el("form", "account-form");
      const cbField = el("div", "account-field");
      const isAgy = harness === "agy";
      cbField.append(el("label", "", isAgy ? "인증 코드 또는 전체 콜백 URL" : "콜백 URL 또는 로그인 코드 붙여넣기"));
      const cbInp = el("input", "acc-inp mono");
      cbInp.type = "text";
      cbInp.placeholder = isAgy
        ? "인증 코드 또는 http://127.0.0.1 콜백 URL 붙여넣기"
        : "http://127.0.0.1:.../callback?code=... 또는 로그인 코드";
      cbField.append(cbInp);
      cbField.append(el("p", "hint", isAgy
        ? "브라우저에서 승인한 뒤 표시되는 인증 코드 또는 전체 콜백 URL을 붙여넣으세요."
        : "원격 로그인 시 리디렉션된 http://127.0.0.1 콜백 URL 또는 인증 후 표시된 로그인 코드를 붙여 넣으세요."));

      const acts = el("div", "account-actions");
      acts.append(ab("취소", cancelSlotSignIn, {disabled: ui.busy}));
      acts.append(ab("로그인 성공 시뮬레이션", () => {
        signIn.label = ui.newLabelDraft;
        completeSlotSignIn("http://127.0.0.1:54321/callback?code=mock_ok");
      }, {cls: "pri", disabled: ui.busy}));
      acts.append(ab("로그인 완료", null, {cls: "solid", submit: true, disabled: ui.busy}));

      form.addEventListener("submit", e => {
        e.preventDefault();
        signIn.label = ui.newLabelDraft;
        completeSlotSignIn(cbInp.value);
      });
      append(form, cbField, acts);
      drawer.append(form);
    }

    return drawer;
  }

  function renderLegacyAuthDrawer(authSignIn) {
    const drawer = el("div", "acc-drawer");
    const head = el("div", "acc-dr-head");
    const title = el("div", "acc-dr-t");
    title.append(el("span", "", "Antigravity 기본 계정 로그인"));
    head.append(title, pill("로그인 중…", "busy"));
    drawer.append(head);
    drawer.append(el("p", "hint", "브라우저에서 로그인을 완료하거나 링크를 복사한 뒤 아래에 로그인 코드 또는 콜백 URL을 붙여 넣으세요."));
    drawer.append(buildLinkCopyRow(authSignIn.authorize_url, "로그인 링크 (로컬 또는 다른 기기)"));

    const form = el("form", "account-form");
    const field = el("div", "account-field");
    field.append(el("label", "", "로그인 코드 또는 콜백 URL 붙여넣기"));
    const inp = el("input", "acc-inp mono");
    inp.placeholder = "인증 코드 또는 전체 콜백 URL";
    field.append(inp);
    const acts = el("div", "account-actions");
    acts.append(ab("취소", cancelLegacyAgyAuth, {disabled: ui.busy}));
    acts.append(ab("로그인 성공 시뮬레이션", () => completeLegacyAgyAuth("mock_agy_ok"), {cls: "pri", disabled: ui.busy}));
    acts.append(ab("로그인 완료", null, {cls: "solid", submit: true, disabled: ui.busy}));
    form.addEventListener("submit", e => {
      e.preventDefault();
      completeLegacyAgyAuth(inp.value);
    });
    append(form, field, acts);
    drawer.append(form);
    return drawer;
  }

  function buildLinkCopyRow(url, labelText) {
    const field = el("div", "account-field");
    field.append(el("label", "", labelText));
    const row = el("div", "account-copy-row");
    const inp = el("input", "acc-inp mono");
    inp.readOnly = true;
    inp.value = url;
    inp.addEventListener("focus", () => inp.select());
    const copyBtn = ab("링크 복사", () => copyText(url, copyBtn), {cls: "pri"});
    const openLink = el("a", "acc-ab", "");
    openLink.href = url;
    openLink.target = "_blank";
    openLink.rel = "noopener noreferrer";
    openLink.append(el("span", "", "브라우저에서 열기"), externalIcon());
    openLink.addEventListener("click", e => {
      e.preventDefault();
      copyBtn.focus();
    });
    append(row, inp, copyBtn, openLink);
    field.append(row);
    return field;
  }

  function renderAddFolderDrawer(harness) {
    const meta = HARNESS_META[harness];
    const form = el("form", "acc-drawer");
    const head = el("div", "acc-dr-head");
    const title = el("div", "acc-dr-t");
    title.append(el("span", "acc-tag", "사용자 지정"));
    title.append(el("span", "", "기존 폴더 추가 (" + meta.title + ")"));
    head.append(title);
    form.append(head);

    const grid = el("div", "account-slot-form-grid");
    const lblField = el("div", "account-field");
    lblField.append(el("label", "", "슬롯 이름"));
    const lblInp = el("input", "acc-inp");
    lblInp.placeholder = "예: 사내계정";
    lblInp.maxLength = 80;
    lblInp.value = ui.addFolder.label;
    lblInp.addEventListener("input", () => { ui.addFolder.label = lblInp.value; });
    lblField.append(lblInp);

    const dirField = el("div", "account-field");
    dirField.append(el("label", "", meta.dirLabel));
    const dirInp = el("input", "acc-inp mono");
    dirInp.placeholder = meta.dirPlaceholder;
    dirInp.value = ui.addFolder.dir;
    dirInp.addEventListener("input", () => {
      ui.addFolder.dir = dirInp.value;
      ui.addFolder.error = "";
    });
    dirField.append(dirInp, el("p", "hint", meta.dirHelp));
    grid.append(lblField, dirField);
    form.append(grid);

    if (ui.addFolder.error) {
      form.append(el("p", "hint fail", ui.addFolder.error));
    }

    const foot = el("div", "acc-dr-foot");
    foot.append(ab("취소", () => { ui.addFolder = null; render(); }));
    foot.append(ab("샘플 경로 채우기", () => {
      ui.addFolder.label = harness === "claude" ? "외부팀" : "팀공용";
      ui.addFolder.dir = harness === "claude" ? "/Users/dev/.claude-team" : "/Users/dev/.codex-team";
      ui.addFolder.error = "";
      render();
    }, {cls: "pri"}));
    foot.append(ab("추가", null, {cls: "solid", submit: true, disabled: ui.busy}));
    form.append(foot);

    form.addEventListener("submit", e => {
      e.preventDefault();
      submitAddFolder(harness);
    });
    return form;
  }

  function triggerSlotRefresh(harness, slot) {
    const modes = (ui.status.slot_login_modes && ui.status.slot_login_modes[harness]) || ["browser"];
    if (modes.length > 1) {
      ui.slotSignIn = null;
      ui.addFolder = null;
      ui.rename = null;
      ui.modePicker = {harness, slotId: slot.id, isNew: false};
      render();
      return;
    }
    startSlotSignIn({
      harness,
      slotId: slot.id,
      mode: modes[0] || "browser",
      reauth: true
    });
  }

  function triggerAddNewAccount(harness) {
    const modes = (ui.status.slot_login_modes && ui.status.slot_login_modes[harness]) || ["browser"];
    ui.newLabelDraft = "";
    if (modes.length > 1) {
      ui.slotSignIn = null;
      ui.addFolder = null;
      ui.rename = null;
      ui.modePicker = {harness, slotId: "", isNew: true};
      render();
      return;
    }
    startSlotSignIn({
      harness,
      slotId: "",
      mode: modes[0] || "browser",
      reauth: false,
      label: ""
    });
  }

  function renderSlotRow(harness, slot, authItem, isProposed) {
    const isRenaming = !!(ui.rename && ui.rename.harness === harness && ui.rename.slotId === slot.id);
    const isReauthDrawerOpen = !!(
      (ui.slotSignIn && ui.slotSignIn.harness === harness && ui.slotSignIn.reauth && ui.slotSignIn.slot_id === slot.id) ||
      (ui.modePicker && ui.modePicker.harness === harness && !ui.modePicker.isNew && ui.modePicker.slotId === slot.id)
    );
    const label = slot.id === "default" ? "기본" : slot.label;
    const row = el("div", "acc-row" + (slot.active ? " is-active" : "") + (isReauthDrawerOpen ? " is-drawer-open" : ""));

    const lead = el("div", "acc-lead");
    if (slot.active) {
      lead.append(pill("활성", "on", true));
    } else {
      lead.append(ab("사용", () => switchSlot(harness, slot.id), {cls: "pri", disabled: ui.busy}));
    }

    const main = el("div", "acc-row-main");
    if (isRenaming) {
      const form = el("form", "acc-row-edit");
      const inp = el("input", "acc-inp");
      inp.value = ui.rename.value;
      inp.maxLength = 80;
      inp.addEventListener("input", () => {
        ui.rename.value = inp.value;
        ui.rename.error = "";
      });
      inp.addEventListener("keydown", e => {
        if (e.key === "Escape") {
          e.preventDefault();
          ui.rename = null;
          render();
        }
      });
      form.append(inp, ab("저장", null, {cls: "pri", submit: true, disabled: ui.busy}), ab("취소", () => {
        ui.rename = null;
        render();
      }));
      if (ui.rename.error) form.append(el("p", "hint fail acc-rename-err", ui.rename.error));
      form.addEventListener("submit", e => {
        e.preventDefault();
        saveRename(harness, slot);
      });
      main.append(form);
    } else {
      main.append(el("span", "acc-row-name", label));
    }

    const kindLabel = slot.id === "default" ? "기본" : (slot.managed ? "관리형" : "사용자 지정");
    main.append(el("span", "acc-tag", kindLabel));

    // Antigravity default row auth pill (toggleable in mock)
    if (harness === "agy" && slot.id === "default" && authItem) {
      if (ui.probingAgy) {
        main.append(pill("확인 중…", "busy"));
      } else {
        const isAuthed = !authItem.auth_required;
        const statusBtn = el("button", "acc-pill acc-pill-btn " + (isAuthed ? "ok has-check" : "fail dot"));
        statusBtn.type = "button";
        statusBtn.title = "클릭하여 목업 상태 전환 (인증됨 ↔ 인증 필요)";
        if (isAuthed) statusBtn.append(el("span", "acc-check", "✓"));
        statusBtn.append(el("span", "lbl", isAuthed ? "인증됨" : "인증 필요"));
        statusBtn.append(el("span", "acc-pill-hint", "↻전환"));
        statusBtn.addEventListener("click", () => {
          ui.status = window.MockAccountApi.toggleAgyAuthState();
          render();
        });
        main.append(statusBtn);
      }
    }

    if (slot.config_dir) {
      const pathEl = el("span", "acc-row-sub", slot.config_dir);
      pathEl.title = slot.config_dir;
      main.append(pathEl);
    }

    const acts = el("div", "acc-row-act" + (isProposed ? "" : " is-legacy"));
    const anySignBusy = pending(ui.slotSignIn) || pending(ui.legacyAuthSignIn);

    if (isProposed) {
      const priCol = el("div", "acc-act-primary");
      const secCol = el("div", "acc-act-secondary");

      if (slot.id === "default") {
        // Default slot: unified "로그인 새로 고침" aligned vertically with managed rows; immutable (no rename/delete)
        const rfBtn = ab("로그인 새로 고침", () => triggerSlotRefresh(harness, slot), {
          cls: isReauthDrawerOpen ? "is-selected" : "",
          disabled: ui.busy || anySignBusy
        });
        priCol.append(rfBtn);

        if (harness === "agy") {
          secCol.append(ab("다시 확인", reverifyAgy, {disabled: ui.busy || ui.probingAgy || anySignBusy}));
        }
      } else {
        if (slot.managed) {
          priCol.append(ab("로그인 새로 고침", () => triggerSlotRefresh(harness, slot), {
            cls: isReauthDrawerOpen ? "is-selected" : "",
            disabled: ui.busy || anySignBusy
          }));
        }
        if (!isRenaming) {
          secCol.append(ab("이름 변경", () => {
            ui.rename = {harness, slotId: slot.id, value: slot.label, error: ""};
            render();
          }, {disabled: ui.busy || isReauthDrawerOpen}));
        }
        secCol.append(holdBar("삭제", "슬롯 " + label + " 제거", () => removeSlot(harness, slot), {
          disabled: ui.busy || isReauthDrawerOpen
        }));
      }
      acts.append(priCol, secCol);
    } else {
      // Legacy UX behavior
      if (harness === "agy" && slot.id === "default" && authItem) {
        if (authItem.auth_required) {
          acts.append(ab("다시 로그인", startLegacyAgyAuth, {cls: "pri", icon: "external", disabled: ui.busy || anySignBusy}));
        }
        acts.append(ab("다시 확인", reverifyAgy, {disabled: ui.busy || ui.probingAgy || anySignBusy}));
      }
      if (slot.id !== "default") {
        if (slot.managed) {
          acts.append(ab("로그인 새로 고침", () => triggerSlotRefresh(harness, slot), {disabled: ui.busy || anySignBusy}));
        }
        if (!isRenaming) {
          acts.append(ab("이름 변경", () => {
            ui.rename = {harness, slotId: slot.id, value: slot.label, error: ""};
            render();
          }, {disabled: ui.busy}));
        }
        acts.append(holdBar("삭제", "슬롯 " + label + " 제거", () => removeSlot(harness, slot), {disabled: ui.busy}));
      }
    }

    row.append(lead, main, acts);
    return row;
  }

  function renderHarnessBlock(harness) {
    const meta = HARNESS_META[harness];
    const list = (ui.status.slots && ui.status.slots[harness]) || [];
    const authItem = (ui.status.harness_auth || []).find(a => a.harness === harness) || null;
    const isProposed = ui.uxMode === "proposed";

    const activeSlot = list.find(s => s.active) || list[0];
    const activeLabel = activeSlot ? (activeSlot.id === "default" ? "기본" : activeSlot.label) : "기본";
    const summary = "활성: " + activeLabel + " · 슬롯 " + list.length + "개";

    const block = el("div", "acc-prov");
    const head = el("div", "acc-prov-h");
    const icon = el("div", "acc-mono-ic " + meta.iconClass, meta.monogram);
    const idWrap = el("div", "acc-prov-id");
    idWrap.append(el("b", "", meta.title), el("span", "acc-prov-sub", summary));

    if (ui.noticeByHarness[harness]) {
      const nWrap = el("div", "acc-prov-notice");
      nWrap.append(el("p", "hint " + (ui.noticeByHarness[harness].tone || ""), ui.noticeByHarness[harness].text));
      idWrap.append(nWrap);
    }

    const acts = el("div", "acc-prov-act");
    const rescanBtn = ab(ui.rescanning ? "탐색 중…" : "다시 탐색", () => rescanBinaries(harness), {
      cls: "pri",
      title: "데몬 재시작 없이 PATH와 기본 설치 위치를 다시 탐색합니다.",
      disabled: ui.busy || ui.rescanning
    });
    const leadIco = ui.rescanning ? el("span", "acc-bin-spin") : el("span", "acc-bin-ico", "↻");
    rescanBtn.prepend(leadIco);
    acts.append(rescanBtn);

    if (!isProposed) {
      // Legacy UX header buttons that caused confusion with "기본" slot
      const modes = (ui.status.slot_login_modes && ui.status.slot_login_modes[harness]) || ["browser"];
      const anySignBusy = pending(ui.slotSignIn) || pending(ui.legacyAuthSignIn);
      if (modes.includes("browser")) {
        acts.append(ab("로그인 (브라우저)", () => startSlotSignIn({harness, mode: "browser", reauth: false}), {
          cls: "pri", disabled: ui.busy || anySignBusy
        }));
      }
      if (modes.includes("device_auth")) {
        acts.append(ab("디바이스 로그인", () => startSlotSignIn({harness, mode: "device_auth", reauth: false}), {
          cls: "pri", disabled: ui.busy || anySignBusy
        }));
      }
      if (harness !== "agy") {
        acts.append(ab("기존 폴더 추가", () => {
          ui.addFolder = {harness, label: "", dir: "", error: ""};
          ui.slotSignIn = null;
          ui.modePicker = null;
          render();
        }, {disabled: ui.busy || anySignBusy}));
      }
    }

    head.append(icon, idWrap, acts);
    block.append(head);

    const kids = el("div", "acc-kids");
    const binRow = renderBinaryPicker(harness, authItem);
    if (binRow) kids.append(binRow);

    const activeSign = pending(ui.slotSignIn) && ui.slotSignIn.harness === harness ? ui.slotSignIn : null;
    const activePicker = ui.modePicker && ui.modePicker.harness === harness ? ui.modePicker : null;
    const activeFolder = ui.addFolder && ui.addFolder.harness === harness ? ui.addFolder : null;

    for (const slot of list) {
      kids.append(renderSlotRow(harness, slot, authItem, isProposed));
      if (isProposed) {
        if (activePicker && !activePicker.isNew && activePicker.slotId === slot.id) {
          kids.append(renderModePickerDrawer(harness, list, activePicker));
        }
        if (activeSign && activeSign.reauth && activeSign.slot_id === slot.id) {
          kids.append(renderSignInDrawer(harness, list, activeSign));
        }
      }
    }

    if (isProposed) {
      // Bottom "+" add-slot footer row
      const footer = el("div", "acc-add-footer");
      const anySignBusy = pending(ui.slotSignIn) || pending(ui.legacyAuthSignIn);
      const isNewSignOpen = !!(
        (activeSign && !activeSign.reauth) ||
        (activePicker && activePicker.isNew)
      );
      const addNewBtn = el("button", "acc-add-btn primary-subtle" + (isNewSignOpen ? " is-open" : ""), "+ 새 계정 추가");
      addNewBtn.type = "button";
      addNewBtn.disabled = ui.busy || anySignBusy;
      addNewBtn.addEventListener("click", () => triggerAddNewAccount(harness));
      footer.append(addNewBtn);

      if (harness !== "agy") {
        const isFolderOpen = !!activeFolder;
        const addFolderBtn = el("button", "acc-add-btn secondary-subtle" + (isFolderOpen ? " is-open" : ""), "기존 폴더 추가");
        addFolderBtn.type = "button";
        addFolderBtn.disabled = ui.busy || anySignBusy;
        addFolderBtn.addEventListener("click", () => {
          if (isFolderOpen) ui.addFolder = null;
          else {
            ui.addFolder = {harness, label: "", dir: "", error: ""};
            ui.modePicker = null;
          }
          render();
        });
        footer.append(addFolderBtn);
      }
      kids.append(footer);

      if (activePicker && activePicker.isNew) {
        kids.append(renderModePickerDrawer(harness, list, activePicker));
      }
      if (activeSign && !activeSign.reauth) {
        kids.append(renderSignInDrawer(harness, list, activeSign));
      }
      if (activeFolder) {
        kids.append(renderAddFolderDrawer(harness));
      }
    } else {
      // Legacy mode places all drawers at the bottom of .acc-kids
      if (harness === "agy" && pending(ui.legacyAuthSignIn)) {
        kids.append(renderLegacyAuthDrawer(ui.legacyAuthSignIn));
      }
      if (activePicker) {
        kids.append(renderModePickerDrawer(harness, list, activePicker));
      }
      if (activeSign) {
        kids.append(renderSignInDrawer(harness, list, activeSign));
      }
      if (activeFolder) {
        kids.append(renderAddFolderDrawer(harness));
      }
    }

    block.append(kids);
    return block;
  }

  function render() {
    if (!ui.status) return;
    btnProposed.setAttribute("aria-pressed", String(ui.uxMode === "proposed"));
    btnLegacy.setAttribute("aria-pressed", String(ui.uxMode === "legacy"));

    if (ui.uxMode === "legacy") {
      modeCallout.hidden = false;
      modeCallout.replaceChildren();
      const strong = el("strong", "", "기존 UX (비교 모드)의 혼동 요인:");
      const ul = el("ul");
      ul.append(
        el("li", "", "우측 상단 헤더에 '로그인 (브라우저)'·'디바이스 로그인'·'기존 폴더 추가'가 몰려 있어 기본 슬롯 재로그인으로 오해하기 쉽습니다."),
        el("li", "", "Claude Code / Codex CLI '기본' 슬롯 행에 '로그인 새로 고침' 버튼이 없어 기본 계정 재인증 경로가 불명확합니다."),
        el("li", "", "새 슬롯 추가 동선이 상단 헤더와 혼재되어 있으며, 하단 '+' 추가 행이 없습니다.")
      );
      modeCallout.append(strong, ul);
    } else {
      modeCallout.hidden = true;
    }

    const note = el("p", "info-note", "프로바이더 자격 증명은 이 컴퓨터의 데몬에 저장됩니다.");
    const group = el("section", "acc-grp");
    const head = el("div", "acc-grp-h");
    const num = el("div", "acc-grp-n", "1");
    const tWrap = el("div", "acc-grp-t");
    tWrap.append(
      el("h3", "", "외부 CLI 하네스 계정"),
      el("p", "", "에이전트가 실행하는 외부 CLI 도구(Claude Code · Codex CLI · Antigravity)가 사용하는 로그인 계정입니다.")
    );
    head.append(num, tWrap);

    const body = el("div", "acc-grp-body");
    for (const h of HARNESS_ORDER) {
      body.append(renderHarnessBlock(h));
    }
    group.append(head, body);

    mount.replaceChildren(note, group);
  }

  btnProposed.addEventListener("click", () => {
    if (ui.uxMode === "proposed") return;
    ui.uxMode = "proposed";
    clearInteractiveOverlays();
    render();
  });

  btnLegacy.addEventListener("click", () => {
    if (ui.uxMode === "legacy") return;
    ui.uxMode = "legacy";
    clearInteractiveOverlays();
    render();
  });

  btnReset.addEventListener("click", () => {
    clearInteractiveOverlays();
    ui.binFlash = {};
    ui.binCustom = {};
    ui.status = window.MockAccountApi.reset();
    render();
  });

  loadStatus();
}());
