/* Interactive Mock UI for Pi v1.5.2 Full Native Desktop Login UI
 * Uses window.PiMockApi for state and AuthInteraction event streams. */
(function () {
  "use strict";

  const api = window.PiMockApi;

  const appState = {
    theme: "dark",
    scenario: "main",
    status: api.getStatus(),
    providers: api.listProviders(),
    renameSlotId: null,
    renameDraft: "",
    renameError: "",
    // Modal stack: null | "picker" | "auth" | "pty"
    modal: null,
    picker: {
      mode: "existing", // "existing" | "new"
      slotId: "personal",
      newSlotLabel: "",
      search: "",
      filter: "all" // "all" | "oauth" | "api_key" | "connected"
    },
    auth: null, // active AuthInteraction UI model
    pty: null,  // { slotId, slotLabel, providerId }
    toastTimer: null
  };

  /* ===== Tiny DOM & SVG Helpers ===== */
  function el(tag, cls, text) {
    const node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text !== undefined && text !== null) node.textContent = text;
    return node;
  }

  function svgIcon(name) {
    const ns = "http://www.w3.org/2000/svg";
    const svg = document.createElementNS(ns, "svg");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("fill", "none");
    svg.setAttribute("stroke", "currentColor");
    svg.setAttribute("stroke-width", "1.9");
    svg.setAttribute("stroke-linecap", "round");
    svg.setAttribute("stroke-linejoin", "round");
    svg.setAttribute("aria-hidden", "true");
    svg.classList.add("i");

    const paths = {
      search: ['<circle cx="11" cy="11" r="7"/>', '<path d="m20 20-3.5-3.5"/>'],
      eye: ['<path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7-10-7-10-7Z"/>', '<circle cx="12" cy="12" r="3"/>'],
      "eye-off": ['<path d="M9.88 9.88a3 3 0 1 0 4.24 4.24"/>', '<path d="M10.73 5.08A10.43 10.43 0 0 1 12 5c6.5 0 10 7 10 7a13.16 13.16 0 0 1-1.67 2.68"/>', '<path d="M6.61 6.61A13.526 13.526 0 0 0 2 12s3.5 7 10 7a9.74 9.74 0 0 0 5.39-1.61"/>', '<line x1="2" y1="2" x2="22" y2="22"/>'],
      "external-link": ['<path d="M15 3h6v6"/>', '<path d="M10 14 21 3"/>', '<path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"/>'],
      copy: ['<rect x="9" y="9" width="13" height="13" rx="2"/>', '<path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/>'],
      check: ['<path d="M20 6 9 17l-5-5"/>'],
      plus: ['<path d="M12 5v14"/>', '<path d="M5 12h14"/>'],
      terminal: ['<polyline points="4 17 10 11 4 5"/>', '<line x1="12" y1="19" x2="20" y2="19"/>'],
      "arrow-left": ['<path d="m12 19-7-7 7-7"/>', '<path d="M19 12H5"/>'],
      sun: ['<circle cx="12" cy="12" r="4"/>', '<path d="M12 2v2m0 16v2M4.93 4.93l1.41 1.41m11.32 11.32 1.41 1.41M2 12h2m16 0h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41"/>'],
      moon: ['<path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"/>'],
      "alert-circle": ['<circle cx="12" cy="12" r="10"/>', '<line x1="12" y1="8" x2="12" y2="12"/>', '<line x1="12" y1="16" x2="12.01" y2="16"/>']
    };
    svg.innerHTML = (paths[name] || []).join("");
    return svg;
  }

  function showToast(msg) {
    const toast = document.getElementById("mock-toast");
    if (!toast) return;
    if (appState.toastTimer) window.clearTimeout(appState.toastTimer);
    toast.replaceChildren(el("span", "toast-dot"), el("span", "", msg));
    toast.hidden = false;
    appState.toastTimer = window.setTimeout(() => {
      toast.hidden = true;
      appState.toastTimer = null;
    }, 2800);
  }

  function copyText(text, btn) {
    if (!text) return;
    const labelEl = btn ? (btn.querySelector("span") || btn) : null;
    const prev = labelEl ? labelEl.textContent : "";
    const flash = () => {
      if (labelEl && btn.isConnected) {
        labelEl.textContent = "복사됨";
        window.setTimeout(() => {
          if (btn.isConnected) labelEl.textContent = prev;
        }, 1400);
      }
      showToast("클립보드에 복사되었습니다.");
    };
    if (navigator.clipboard && typeof navigator.clipboard.writeText === "function") {
      navigator.clipboard.writeText(text).then(flash).catch(flash);
    } else {
      flash();
    }
  }

  /* ===== 1.5s Hold-to-Confirm (WsHoldConfirm pattern) ===== */
  let activeHold = null;

  function cancelActiveHold() {
    if (!activeHold) return;
    const h = activeHold;
    activeHold = null;
    window.clearTimeout(h.timer);
    if (h.targetEl) {
      h.targetEl.classList.remove("d-hold-active", "d-hold-ready");
      h.targetEl.style.removeProperty("--d-hold-dur");
    }
    if (typeof h.onCancel === "function") h.onCancel();
  }

  if (typeof window !== "undefined") {
    window.addEventListener("pointerup", (e) => {
      if (!activeHold || e.pointerId !== activeHold.pointerId) return;
      const h = activeHold;
      const rect = h.triggerEl.getBoundingClientRect();
      const inside = e.clientX >= rect.left && e.clientX <= rect.right && e.clientY >= rect.top && e.clientY <= rect.bottom;
      if (h.ready && inside) {
        activeHold = null;
        window.clearTimeout(h.timer);
        h.targetEl.classList.remove("d-hold-active", "d-hold-ready");
        h.onConfirm();
      } else {
        cancelActiveHold();
      }
    }, true);

    window.addEventListener("pointermove", (e) => {
      if (!activeHold || e.pointerId !== activeHold.pointerId) return;
      const rect = activeHold.triggerEl.getBoundingClientRect();
      const inside = e.clientX >= rect.left && e.clientX <= rect.right && e.clientY >= rect.top && e.clientY <= rect.bottom;
      if (!inside) cancelActiveHold();
    }, true);

    window.addEventListener("pointercancel", cancelActiveHold, true);
    window.addEventListener("blur", cancelActiveHold);
  }

  function attachHoldConfirm(triggerEl, opts) {
    const targetEl = opts.targetEl || triggerEl;
    const dur = opts.duration || 1500;
    triggerEl.classList.add("d-hold-btn-trigger");
    targetEl.classList.add("d-hold-btn");

    const begin = (source, meta) => {
      if (triggerEl.disabled) return;
      cancelActiveHold();
      const h = {
        triggerEl,
        targetEl,
        source,
        pointerId: meta.pointerId,
        key: meta.key,
        ready: false,
        onConfirm: opts.onConfirm,
        onCancel: opts.onCancel,
        timer: 0
      };
      activeHold = h;
      targetEl.style.setProperty("--d-hold-dur", dur + "ms");
      targetEl.classList.add("d-hold-active");
      if (typeof opts.onStart === "function") opts.onStart();
      h.timer = window.setTimeout(() => {
        if (activeHold !== h) return;
        h.ready = true;
        targetEl.classList.add("d-hold-ready");
        if (typeof opts.onReady === "function") opts.onReady();
      }, dur);
    };

    triggerEl.addEventListener("pointerdown", (e) => {
      if (e.button !== 0) return;
      e.preventDefault();
      begin("pointer", { pointerId: e.pointerId });
    });

    triggerEl.addEventListener("keydown", (e) => {
      if (e.key === " " || e.key === "Enter") {
        if (e.repeat) return;
        e.preventDefault();
        begin("key", { key: e.key });
      } else if (e.key === "Escape" && activeHold) {
        e.preventDefault();
        cancelActiveHold();
      }
    });

    triggerEl.addEventListener("keyup", (e) => {
      if (!activeHold || activeHold.source !== "key" || e.key !== activeHold.key) return;
      const h = activeHold;
      if (h.ready) {
        activeHold = null;
        window.clearTimeout(h.timer);
        h.targetEl.classList.remove("d-hold-active", "d-hold-ready");
        h.onConfirm();
      } else {
        cancelActiveHold();
      }
    });
  }

  /* ===== Top Mockup Bar & Scenario Quick-Jumps ===== */
  const SCENARIOS = [
    { id: "main", label: "메인 화면" },
    { id: "picker", label: "43개 프로바이더" },
    { id: "simple-apikey", label: "API 키 (DeepSeek)" },
    { id: "multistep-bedrock", label: "다단계 (Bedrock)" },
    { id: "oauth-anthropic", label: "OAuth 콜백 (Anthropic)" },
    { id: "device-codex", label: "디바이스 코드 (Codex)" },
    { id: "error-recovery", label: "오류 복구" },
    { id: "pty-fallback", label: "터미널 폴백" }
  ];

  function jumpToScenario(scenarioId) {
    appState.scenario = scenarioId;
    appState.renameSlotId = null;

    if (scenarioId === "main") {
      closeAnyModal(false);
      renderAll();
      return;
    }

    const activeSlot = appState.status.slots.find(s => s.active) || appState.status.slots[0];
    const slotId = activeSlot ? activeSlot.id : "";

    if (scenarioId === "picker") {
      openPickerModal({ mode: "existing", slotId });
      return;
    }
    if (scenarioId === "simple-apikey") {
      startNativeAuthFlow({ slotId, providerId: "deepseek", method: "api_key" });
      return;
    }
    if (scenarioId === "multistep-bedrock") {
      startNativeAuthFlow({ slotId, providerId: "amazon-bedrock", method: "api_key" });
      return;
    }
    if (scenarioId === "oauth-anthropic") {
      startNativeAuthFlow({ slotId, providerId: "anthropic", method: "oauth" });
      return;
    }
    if (scenarioId === "device-codex") {
      startNativeAuthFlow({ slotId, providerId: "openai-codex", method: "oauth" });
      return;
    }
    if (scenarioId === "error-recovery") {
      startNativeAuthFlow({ slotId, providerId: "openai", method: "oauth" }, () => {
        if (appState.auth?.session) {
          appState.auth.session.simulateError(
            "OAuth 토큰 교환에 실패했습니다 (invalid_grant 또는 리디렉션 시간 초과). 다시 시도하거나 터미널 로그인으로 전환하세요."
          );
        }
      });
      return;
    }
    if (scenarioId === "pty-fallback") {
      openPtyPreview({ slotId, providerId: "" });
    }
  }

  function renderMockBar() {
    const bar = document.getElementById("mock-bar");
    if (!bar) return;

    const inner = el("div", "mock-bar-inner");
    const brand = el("div", "mock-brand");
    brand.append(el("span", "", "Pi v1.5.2 Native Login UI"), el("span", "mock-badge", "interactive-mock"));

    const jumps = el("div", "mock-jumps");
    for (const sc of SCENARIOS) {
      const btn = el("button", "mock-pill" + (appState.scenario === sc.id ? " is-active" : ""), sc.label);
      btn.type = "button";
      btn.addEventListener("click", () => jumpToScenario(sc.id));
      jumps.append(btn);
    }

    const utils = el("div", "mock-utils");
    const themeBtn = el("button", "acc-ab tonal");
    themeBtn.type = "button";
    themeBtn.append(
      svgIcon(appState.theme === "dark" ? "sun" : "moon"),
      el("span", "", appState.theme === "dark" ? "라이트" : "다크")
    );
    themeBtn.title = "다크 / 라이트 테마 전환";
    themeBtn.addEventListener("click", () => {
      appState.theme = appState.theme === "dark" ? "light" : "dark";
      document.documentElement.setAttribute("data-theme", appState.theme);
      renderMockBar();
    });

    const resetBtn = el("button", "acc-ab subtle", "초기화");
    resetBtn.type = "button";
    resetBtn.title = "목업 계정 및 런타임 상태를 초기 데모로 복원";
    resetBtn.addEventListener("click", () => {
      closeAnyModal(false);
      appState.status = api.resetDemoState();
      appState.scenario = "main";
      appState.renameSlotId = null;
      showToast("데모 상태를 초기화했습니다.");
      renderAll();
    });

    utils.append(themeBtn, resetBtn);
    inner.append(brand, jumps, utils);
    bar.replaceChildren(inner);
  }

  /* ===== Main Surface: Settings -> Accounts -> Pi (Group 3) ===== */
  function formatMb(bytes) {
    return (Math.max(0, Number(bytes) || 0) / (1024 * 1024)).toFixed(1);
  }

  function phaseLabel(phase) {
    if (phase === "verify_manifest") return "릴리스 매니페스트 검증 중…";
    if (phase === "extract") return "런타임 압축 해제 중…";
    return "런타임 다운로드 중…";
  }

  function renderMainGroup() {
    const host = document.getElementById("main-surface");
    if (!host) return;

    const rt = appState.status.pi_runtime;
    const slots = appState.status.slots;

    const grp = el("section", "acc-grp");
    const grpHead = el("div", "acc-grp-h");
    grpHead.append(
      el("div", "acc-grp-n", "3"),
      (() => {
        const t = el("div", "acc-grp-t");
        t.append(
          el("h3", "", "관리형 Pi 런타임 및 계정"),
          el("p", "", "고정 버전 Pi CLI 런타임을 설치하고 격리된 멀티 프로바이더 계정 슬롯을 관리합니다.")
        );
        return t;
      })()
    );

    const body = el("div", "acc-grp-body");

    // 1) Compact Pi Runtime Block
    const rtBlock = el("div", "acc-prov");
    const rtHead = el("div", "acc-prov-h");
    const rtIcon = el("div", "acc-mono-ic ic-pirpc", "Pi");
    const rtId = el("div", "acc-prov-id");
    const rtTitle = el("b", "", "Pi");
    if (rt.version) rtTitle.append(" ", el("span", "acc-tag", "v" + rt.version));
    rtId.append(rtTitle, el("span", "acc-prov-sub", "고정 버전 독립형 Pi 런타임 (전역 설치 불필요)."));

    const rtActs = el("div", "acc-prov-act");
    if (rt.installing) {
      rtActs.append(el("span", "acc-pill busy dot", "설치 중…"));
    } else if (rt.installed) {
      rtActs.append(el("span", "acc-pill ok", "✓ Pi v" + rt.version + " 설치됨"));
    } else {
      rtActs.append(el("span", "acc-pill", "미설치"));
    }

    const installBtn = el("button", "acc-ab " + (rt.installed ? "tonal" : "solid"), "");
    installBtn.type = "button";
    installBtn.disabled = rt.installing;
    installBtn.append(el("span", "", rt.installed ? "재설치" : "설치"));
    installBtn.addEventListener("click", () => {
      if (rt.installing) return;
      api.installRuntime((nextStatus) => {
        appState.status = nextStatus;
        renderMainGroup();
      });
    });
    rtActs.append(installBtn);

    if (rt.installed) {
      const uninstallBtn = el("button", "acc-ab danger", "");
      uninstallBtn.type = "button";
      uninstallBtn.disabled = rt.installing;
      uninstallBtn.title = "1.5초 길게 눌러 관리형 Pi 런타임 제거";
      const unSpan = el("span", "", "제거");
      uninstallBtn.append(unSpan);
      attachHoldConfirm(uninstallBtn, {
        onStart: () => { unSpan.textContent = "유지 중…"; },
        onReady: () => { unSpan.textContent = "놓으면 제거"; },
        onCancel: () => { unSpan.textContent = "제거"; },
        onConfirm: async () => {
          appState.status = await api.uninstallRuntime();
          showToast("관리형 Pi 런타임이 제거되었습니다.");
          renderMainGroup();
        }
      });
      rtActs.append(uninstallBtn);
    }

    rtHead.append(rtIcon, rtId, rtActs);
    rtBlock.append(rtHead);

    if (rt.installing) {
      const prog = rt.progress || {};
      const total = Number(prog.total) || 0;
      const downloaded = Number(prog.downloaded) || 0;
      const wrap = el("div", "acc-pi-prog-wrap");
      const pHead = el("div", "acc-pi-prog-head");
      pHead.append(el("span", "acc-pi-prog-phase", phaseLabel(prog.phase)));
      if (total > 0) {
        pHead.append(el("span", "acc-pi-prog-bytes", formatMb(downloaded) + " / " + formatMb(total) + " MB"));
      }
      const track = el("div", "acc-pi-prog");
      const bar = el("div", "acc-pi-prog-bar" + (total <= 0 ? " is-indeterminate" : ""));
      if (total > 0) {
        bar.style.setProperty("--p", Math.max(0, Math.min(1, downloaded / total)).toFixed(4));
      }
      track.append(bar);
      wrap.append(pHead, track);
      const kids = el("div", "acc-kids");
      kids.append(wrap);
      rtBlock.append(kids);
    }

    // 2) Pi Accounts Block
    const accBlock = el("div", "acc-prov");
    const accHead = el("div", "acc-prov-h");
    const accIcon = el("div", "acc-mono-ic ic-pirpc", "Pi");
    const accId = el("div", "acc-prov-id");
    accId.append(
      el("b", "", "Pi 계정"),
      el("span", "acc-prov-sub", "격리된 PI_CODING_AGENT_DIR 슬롯입니다. 자격 증명은 Pi 자체 auth.json에만 저장됩니다.")
    );
    const accActs = el("div", "acc-prov-act");
    const addAccountBtn = el("button", "acc-ab solid");
    addAccountBtn.type = "button";
    addAccountBtn.disabled = !rt.installed;
    addAccountBtn.append(svgIcon("plus"), el("span", "", "새 계정 추가"));
    addAccountBtn.addEventListener("click", () => {
      openPickerModal({ mode: "new", slotId: "" });
    });
    accActs.append(addAccountBtn);
    accHead.append(accIcon, accId, accActs);

    const accKids = el("div", "acc-kids");
    if (!rt.installed) {
      accKids.append(el("div", "pi-slot-empty", "Pi 런타임을 설치하면 43개 프로바이더 네이티브 로그인을 사용할 수 있습니다."));
    } else if (slots.length === 0) {
      accKids.append(el("div", "pi-slot-empty", "등록된 Pi 계정이 없습니다. '+ 새 계정 추가'를 눌러 시작하세요."));
    } else {
      for (const slot of slots) {
        accKids.append(renderSlotCard(slot));
      }
    }

    accBlock.append(accHead, accKids);
    body.append(rtBlock, accBlock);
    grp.append(grpHead, body);
    host.replaceChildren(grp);
  }

  function renderSlotCard(slot) {
    const card = el("div", "pi-slot-card" + (slot.active ? " is-active" : ""));
    card.dataset.slotId = slot.id;

    // Header line
    const head = el("div", "pi-slot-head");
    const lead = el("div", "pi-slot-lead");
    if (slot.active) {
      lead.append(el("span", "acc-pill on dot", "사용 중"));
    } else {
      const useBtn = el("button", "acc-ab pri", "");
      useBtn.type = "button";
      useBtn.append(el("span", "", "사용"));
      useBtn.addEventListener("click", async () => {
        appState.status = await api.switchSlot(slot.id);
        showToast("'" + slot.label + "' 슬롯을 활성 계정으로 전환했습니다.");
        renderMainGroup();
      });
      lead.append(useBtn);
    }

    const titleWrap = el("div", "pi-slot-title-wrap");
    if (appState.renameSlotId === slot.id) {
      const rForm = el("form", "acc-rename-form");
      const rInp = el("input", "inp acc-rename-inp");
      rInp.type = "text";
      rInp.maxLength = 80;
      rInp.value = appState.renameDraft;
      rInp.setAttribute("aria-label", "계정 슬롯 이름 변경");
      rInp.addEventListener("input", () => {
        appState.renameDraft = rInp.value;
        appState.renameError = "";
      });
      rInp.addEventListener("keydown", (e) => {
        if (e.key === "Escape") {
          e.preventDefault();
          appState.renameSlotId = null;
          renderMainGroup();
        }
      });
      const saveBtn = el("button", "acc-ab pri", "");
      saveBtn.type = "submit";
      saveBtn.append(el("span", "", "저장"));
      const cancelBtn = el("button", "acc-ab", "");
      cancelBtn.type = "button";
      cancelBtn.append(el("span", "", "취소"));
      cancelBtn.addEventListener("click", () => {
        appState.renameSlotId = null;
        renderMainGroup();
      });
      rForm.append(rInp, saveBtn, cancelBtn);
      rForm.addEventListener("submit", async (e) => {
        e.preventDefault();
        const trimmed = rInp.value.trim();
        if (!trimmed) {
          rInp.setAttribute("aria-invalid", "true");
          rInp.focus();
          return;
        }
        await api.renameSlot(slot.id, trimmed);
        appState.status = api.getStatus();
        appState.renameSlotId = null;
        renderMainGroup();
      });
      titleWrap.append(rForm);
      window.setTimeout(() => rInp.focus(), 0);
    } else {
      titleWrap.append(
        el("span", "pi-slot-name", slot.label),
        el("span", "acc-tag", slot.managed ? "관리형" : "사용자 지정"),
        el("span", "pi-slot-dir", slot.config_dir)
      );
    }

    const headActs = el("div", "pi-slot-head-acts");
    if (appState.renameSlotId !== slot.id) {
      const rnBtn = el("button", "acc-ab subtle", "");
      rnBtn.type = "button";
      rnBtn.append(el("span", "", "이름 변경"));
      rnBtn.addEventListener("click", () => {
        appState.renameSlotId = slot.id;
        appState.renameDraft = slot.label;
        renderMainGroup();
      });
      headActs.append(rnBtn);
    }

    const rmBtn = el("button", "acc-ab danger", "");
    rmBtn.type = "button";
    rmBtn.title = "1.5초 길게 눌러 슬롯 '" + slot.label + "' 삭제";
    const rmLbl = el("span", "", "삭제");
    rmBtn.append(rmLbl);
    attachHoldConfirm(rmBtn, {
      onStart: () => { rmLbl.textContent = "유지 중…"; },
      onReady: () => { rmLbl.textContent = "놓으면 삭제"; },
      onCancel: () => { rmLbl.textContent = "삭제"; },
      onConfirm: async () => {
        appState.status = await api.removeSlot(slot.id);
        showToast("'" + slot.label + "' 슬롯이 삭제되었습니다.");
        renderMainGroup();
      }
    });
    headActs.append(rmBtn);
    head.append(lead, titleWrap, headActs);

    // Stored provider pills (with 1.5s hold-to-logout directly on each pill)
    const pillsRow = el("div", "pi-prov-pills");
    if (!slot.providers.length) {
      pillsRow.append(el("span", "pi-slot-empty", "연결된 프로바이더가 없습니다. 아래 버튼으로 로그인하세요."));
    } else {
      for (const prov of slot.providers) {
        const isOauth = prov.method === "oauth";
        const pill = el("span", "pi-prov-pill" + (isOauth ? " is-oauth" : ""));
        const dot = el("span", "pi-prov-pill-dot");
        const nameEl = el("span", "pi-prov-pill-name", prov.label);
        const sep = el("span", "pi-prov-pill-sep", "·");
        const authEl = el("span", "pi-prov-pill-auth", isOauth ? "OAuth" : "API 키");
        const logoutBtn = el("button", "pi-pill-logout", "×");
        logoutBtn.type = "button";
        logoutBtn.title = prov.label + " 로그아웃 · 1.5초 길게 눌러 확인";
        logoutBtn.setAttribute("aria-label", prov.label + " 로그아웃 (1.5초 길게 눌러 확인)");

        let holdFeedback = null;
        attachHoldConfirm(logoutBtn, {
          targetEl: pill,
          onStart: () => {
            authEl.dataset.prev = authEl.textContent;
            authEl.textContent = "길게 눌러 로그아웃…";
            authEl.style.color = "var(--wb-fail)";
          },
          onReady: () => {
            authEl.textContent = "놓으면 로그아웃";
            authEl.style.color = "#fff";
          },
          onCancel: () => {
            if (authEl.dataset.prev) authEl.textContent = authEl.dataset.prev;
            authEl.style.removeProperty("color");
          },
          onConfirm: async () => {
            appState.status = await api.logoutProvider(slot.id, prov.id);
            showToast(prov.label + " 자격 증명을 '" + slot.label + "' 슬롯에서 제거했습니다.");
            renderMainGroup();
          }
        });

        pill.append(dot, nameEl, sep, authEl, logoutBtn);
        if (holdFeedback) pill.append(holdFeedback);
        pillsRow.append(pill);
      }
    }

    // Slot footer actions
    const foot = el("div", "pi-slot-foot");
    const loginBtn = el("button", "acc-ab pri", "");
    loginBtn.type = "button";
    loginBtn.append(svgIcon("plus"), el("span", "", "로그인 / 프로바이더 추가"));
    loginBtn.addEventListener("click", () => {
      openPickerModal({ mode: "existing", slotId: slot.id });
    });

    const ptyBtn = el("button", "acc-ab subtle", "");
    ptyBtn.type = "button";
    ptyBtn.append(svgIcon("terminal"), el("span", "", "터미널 로그인 (폴백)"));
    ptyBtn.addEventListener("click", () => {
      openPtyPreview({ slotId: slot.id, providerId: "" });
    });

    foot.append(loginBtn, ptyBtn);
    card.append(head, pillsRow, foot);
    return card;
  }

  /* ===== Modal Lifecycle ===== */
  function closeAnyModal(resetScenario) {
    if (appState.auth?.session) {
      appState.auth.session.cancel();
    }
    appState.modal = null;
    appState.auth = null;
    appState.pty = null;
    if (resetScenario !== false) {
      appState.scenario = "main";
      renderMockBar();
    }
    renderModal();
  }

  function openPickerModal({ mode, slotId }) {
    if (appState.auth?.session) appState.auth.session.cancel();
    appState.modal = "picker";
    appState.auth = null;
    appState.pty = null;
    appState.picker.mode = mode || "existing";
    appState.picker.slotId = slotId || (appState.status.slots[0]?.id || "");
    if (mode === "new") {
      appState.picker.newSlotLabel = "";
    }
    appState.scenario = "picker";
    renderMockBar();
    renderModal();
    window.setTimeout(() => {
      const inp = document.getElementById("pi-picker-search");
      if (inp) inp.focus();
    }, 0);
  }

  /* ===== 43-Provider Picker Modal ===== */
  function getConnectedSetForPicker() {
    if (appState.picker.mode === "new") return new Set();
    const slot = appState.status.slots.find(s => s.id === appState.picker.slotId);
    return new Set((slot?.providers || []).map(p => p.id));
  }

  function filterProviders(connectedSet) {
    const q = appState.picker.search.trim().toLowerCase();
    const filter = appState.picker.filter;
    return appState.providers.filter(p => {
      if (filter === "oauth" && !p.methods.includes("oauth")) return false;
      if (filter === "api_key" && !p.methods.includes("api_key")) return false;
      if (filter === "connected" && !connectedSet.has(p.id)) return false;
      if (!q) return true;
      return p.name.toLowerCase().includes(q) ||
        p.id.toLowerCase().includes(q) ||
        (p.hint && p.hint.toLowerCase().includes(q));
    });
  }

  function renderPickerModal(backdrop) {
    const dialog = el("div", "pi-modal");
    dialog.setAttribute("role", "dialog");
    dialog.setAttribute("aria-modal", "true");
    dialog.setAttribute("aria-labelledby", "pi-picker-title");

    const isNew = appState.picker.mode === "new";
    const targetSlot = !isNew ? appState.status.slots.find(s => s.id === appState.picker.slotId) : null;
    const connectedSet = getConnectedSetForPicker();

    // Header
    const head = el("div", "pi-modal-head");
    const tGroup = el("div", "pi-modal-title-group");
    const title = el("h3", "pi-modal-title", isNew ? "새 Pi 계정 · 프로바이더 선택" : "프로바이더 선택");
    title.id = "pi-picker-title";
    tGroup.append(title);
    if (targetSlot) {
      tGroup.append(el("span", "acc-pill on", "대상 슬롯: " + targetSlot.label));
    } else if (isNew) {
      tGroup.append(el("span", "acc-pill", "새 격리 슬롯 생성"));
    }
    const closeBtn = el("button", "pi-modal-close", "×");
    closeBtn.type = "button";
    closeBtn.setAttribute("aria-label", "닫기");
    closeBtn.addEventListener("click", () => closeAnyModal());
    head.append(tGroup, closeBtn);

    // Controls (Optional new slot label + Search + Filter Chips)
    const controls = el("div", "pi-picker-controls");

    if (isNew) {
      const labelRow = el("div", "pi-new-slot-row");
      const lbl = el("label", "pi-field-lbl", "계정 라벨 (선택)");
      lbl.htmlFor = "pi-new-slot-label";
      lbl.append(el("span", "", "비워두면 자동 이름 지정"));
      const labelInp = el("input", "inp");
      labelInp.id = "pi-new-slot-label";
      labelInp.type = "text";
      labelInp.maxLength = 80;
      labelInp.placeholder = "예: 업무용 Pi, 실험용 계정";
      labelInp.value = appState.picker.newSlotLabel;
      labelInp.addEventListener("input", () => {
        appState.picker.newSlotLabel = labelInp.value;
      });
      labelRow.append(lbl, labelInp);
      controls.append(labelRow);
    }

    const searchWrap = el("div", "pi-search-wrap");
    const sIcon = svgIcon("search");
    sIcon.classList.add("pi-search-ic");
    const searchInp = el("input", "inp pi-search-inp");
    searchInp.id = "pi-picker-search";
    searchInp.type = "search";
    searchInp.placeholder = "프로바이더 이름 또는 ID 검색 (예: anthropic, bedrock, codex)…";
    searchInp.value = appState.picker.search;
    const countSpan = el("span", "pi-search-cnt", "");

    searchWrap.append(sIcon, searchInp, countSpan);

    const chipsWrap = el("div", "pi-filter-chips");
    const allCount = appState.providers.length;
    const oauthCount = appState.providers.filter(p => p.methods.includes("oauth")).length;
    const apiCount = appState.providers.filter(p => p.methods.includes("api_key")).length;
    const connCount = connectedSet.size;

    const filterDefs = [
      { id: "all", label: "전체 (" + allCount + ")" },
      { id: "oauth", label: "OAuth (" + oauthCount + ")" },
      { id: "api_key", label: "API 키 (" + apiCount + ")" },
      { id: "connected", label: "연결됨 (" + connCount + ")" }
    ];

    const listEl = el("div", "pi-picker-list");

    const renderList = () => {
      const matched = filterProviders(connectedSet);
      countSpan.textContent = matched.length + " / " + allCount + "개";
      listEl.replaceChildren();

      if (!matched.length) {
        listEl.append(el("div", "pi-picker-empty", "조건에 맞는 프로바이더가 없습니다. 검색어 또는 필터를 변경해 보세요."));
        return;
      }

      for (const prov of matched) {
        const isConn = connectedSet.has(prov.id);
        const isDual = prov.methods.length > 1;
        const row = el(isDual ? "div" : "button", "pi-prov-row" + (isDual ? " is-dual" : " is-single") + (isConn ? " is-connected" : ""));
        if (!isDual) row.type = "button";

        const left = el("div", "pi-prov-row-left");
        const icon = el("div", "pi-prov-badge-ic", prov.name.slice(0, 2).toUpperCase());
        const meta = el("div", "pi-prov-meta");
        const nameLine = el("div", "pi-prov-name-line");
        nameLine.append(
          el("span", "pi-prov-display", prov.name),
          el("span", "pi-prov-id-mono", prov.id)
        );
        if (isConn) {
          nameLine.append(el("span", "acc-pill ok", "✓ 연결됨"));
        }
        meta.append(nameLine);
        if (prov.hint) {
          meta.append(el("span", "pi-prov-hint-line", prov.hint));
        }
        left.append(icon, meta);

        const right = el("div", "pi-prov-row-right");
        if (isDual) {
          const oauthBtn = el("button", "acc-ab pri", "");
          oauthBtn.type = "button";
          oauthBtn.append(el("span", "", prov.oauthLabel || "OAuth 로그인"));
          oauthBtn.addEventListener("click", () => {
            startNativeAuthFlow({
              slotId: isNew ? "" : appState.picker.slotId,
              newSlotLabel: isNew ? appState.picker.newSlotLabel : "",
              providerId: prov.id,
              method: "oauth",
              fromPicker: true
            });
          });

          const keyBtn = el("button", "acc-ab tonal", "");
          keyBtn.type = "button";
          keyBtn.append(el("span", "", "API 키"));
          keyBtn.addEventListener("click", () => {
            startNativeAuthFlow({
              slotId: isNew ? "" : appState.picker.slotId,
              newSlotLabel: isNew ? appState.picker.newSlotLabel : "",
              providerId: prov.id,
              method: "api_key",
              fromPicker: true
            });
          });

          right.append(oauthBtn, keyBtn);
        } else {
          const methodLabel = prov.methods[0] === "oauth" ? "OAuth" : "API 키";
          right.append(
            el("span", "acc-pill" + (prov.methods[0] === "oauth" ? " on" : ""), methodLabel),
            el("span", "pi-single-go", isConn ? "재로그인 →" : "로그인 →")
          );
          row.addEventListener("click", () => {
            startNativeAuthFlow({
              slotId: isNew ? "" : appState.picker.slotId,
              newSlotLabel: isNew ? appState.picker.newSlotLabel : "",
              providerId: prov.id,
              method: prov.methods[0],
              fromPicker: true
            });
          });
        }

        row.append(left, right);
        listEl.append(row);
      }
    };

    const renderChips = () => {
      chipsWrap.replaceChildren();
      for (const f of filterDefs) {
        const chip = el("button", "pi-chip-btn" + (appState.picker.filter === f.id ? " is-active" : ""), f.label);
        chip.type = "button";
        chip.addEventListener("click", () => {
          appState.picker.filter = f.id;
          renderChips();
          renderList();
        });
        chipsWrap.append(chip);
      }
    };

    searchInp.addEventListener("input", () => {
      appState.picker.search = searchInp.value;
      renderList();
    });

    renderChips();
    renderList();
    controls.append(searchWrap, chipsWrap);

    // Footer
    const foot = el("div", "pi-modal-foot");
    const ptyFallbackBtn = el("button", "acc-ab subtle", "");
    ptyFallbackBtn.type = "button";
    ptyFallbackBtn.append(svgIcon("terminal"), el("span", "", "터미널 로그인으로 열기 (비상 폴백)"));
    ptyFallbackBtn.addEventListener("click", () => {
      openPtyPreview({ slotId: appState.picker.slotId, providerId: "" });
    });

    const footActs = el("div", "pi-foot-acts");
    const cancelBtn = el("button", "acc-ab tonal", "");
    cancelBtn.type = "button";
    cancelBtn.append(el("span", "", "취소"));
    cancelBtn.addEventListener("click", () => closeAnyModal());
    footActs.append(cancelBtn);

    foot.append(ptyFallbackBtn, footActs);
    dialog.append(head, controls, listEl, foot);
    backdrop.replaceChildren(dialog);
  }

  /* ===== Native AuthInteraction Login Modal ===== */
  function startNativeAuthFlow({ slotId, newSlotLabel, providerId, method, fromPicker }, afterInit) {
    if (appState.auth?.session) appState.auth.session.cancel();
    const prov = api.getProvider(providerId);
    if (!prov) return;

    const slot = slotId ? appState.status.slots.find(s => s.id === slotId) : null;

    const model = {
      slotId: slotId || "",
      slotLabel: slot ? slot.label : (newSlotLabel || "새 계정 슬롯"),
      newSlotLabel: newSlotLabel || "",
      provider: prov,
      method: method || prov.methods[0],
      fromPicker: !!fromPicker,
      prompt: null,
      info: null,
      authUrl: null,
      deviceCode: null,
      progress: null,
      done: null,
      error: null,
      raceNotice: "",
      manualDismissing: false,
      secretVisible: false,
      inputDraft: "",
      session: null
    };

    appState.modal = "auth";
    appState.auth = model;
    appState.pty = null;

    model.session = api.startNativeLogin(
      { slot_id: model.slotId, label: model.newSlotLabel, providerId: prov.id, method: model.method },
      (ev) => {
        if (appState.auth !== model) return;

        if (ev.type === "prompt") {
          model.prompt = ev;
          model.inputDraft = "";
          model.secretVisible = false;
          model.error = null;
          // When moving to a fresh non-race prompt, clear progress banner unless polling
          if (model.progress && !model.progress.polling) model.progress = null;
        } else if (ev.type === "info") {
          model.info = ev;
        } else if (ev.type === "auth_url") {
          model.authUrl = ev;
          model.raceNotice = "";
        } else if (ev.type === "device_code") {
          model.deviceCode = ev;
          model.prompt = null;
        } else if (ev.type === "prompt_cancel") {
          if (model.prompt && model.prompt.id === ev.id) {
            model.manualDismissing = true;
            model.raceNotice = ev.message || "로컬 콜백 수신됨";
            renderModal();
            window.setTimeout(() => {
              if (appState.auth !== model) return;
              model.prompt = null;
              model.manualDismissing = false;
              renderModal();
            }, 220);
            return;
          }
        } else if (ev.type === "progress") {
          model.progress = ev;
          if (!ev.polling) {
            model.prompt = null;
          }
        } else if (ev.type === "done") {
          model.done = ev;
          model.progress = null;
          model.prompt = null;
          model.error = null;
          appState.status = api.getStatus();
          renderMainGroup();
        } else if (ev.type === "error") {
          model.error = ev;
          model.progress = null;
        }

        renderModal();
      }
    );

    renderMockBar();
    renderModal();
    if (typeof afterInit === "function") {
      window.setTimeout(afterInit, 90);
    }
  }

  function buildLinkCopyRow(url, labelText) {
    const field = el("div", "pi-new-slot-row");
    const lbl = el("span", "pi-field-lbl", labelText);
    const row = el("div", "account-copy-row");
    const inp = el("input", "inp mono");
    inp.type = "text";
    inp.readOnly = true;
    inp.value = url;
    inp.addEventListener("focus", () => inp.select());

    const copyBtn = el("button", "acc-ab pri", "");
    copyBtn.type = "button";
    copyBtn.append(svgIcon("copy"), el("span", "", "링크 복사"));
    copyBtn.addEventListener("click", () => copyText(url, copyBtn));

    row.append(inp, copyBtn);
    field.append(lbl, row);
    return field;
  }

  function renderAuthModal(backdrop) {
    const m = appState.auth;
    if (!m) return;

    const dialog = el("div", "pi-modal pi-auth-modal");
    dialog.setAttribute("role", "dialog");
    dialog.setAttribute("aria-modal", "true");
    dialog.setAttribute("aria-labelledby", "pi-auth-title");

    // Header
    const head = el("div", "pi-modal-head");
    const backBtn = el("button", "acc-ab subtle", "");
    backBtn.type = "button";
    backBtn.title = "43개 프로바이더 목록으로 돌아가기";
    backBtn.append(svgIcon("arrow-left"), el("span", "", "목록"));
    backBtn.addEventListener("click", () => {
      openPickerModal({ mode: m.slotId ? "existing" : "new", slotId: m.slotId });
    });

    const tGroup = el("div", "pi-modal-title-group");
    const title = el("h3", "pi-modal-title", m.provider.name);
    title.id = "pi-auth-title";
    tGroup.append(
      title,
      el("span", "pi-prov-id-mono", m.provider.id),
      el("span", "acc-pill" + (m.method === "oauth" ? " on" : ""), m.method === "oauth" ? "OAuth" : "API 키"),
      el("span", "acc-tag", m.slotLabel)
    );

    const closeBtn = el("button", "pi-modal-close", "×");
    closeBtn.type = "button";
    closeBtn.setAttribute("aria-label", "닫기");
    closeBtn.addEventListener("click", () => closeAnyModal());
    head.append(backBtn, tGroup, closeBtn);

    // Body
    const body = el("div", "pi-auth-body");

    if (m.error) {
      const errCard = el("div", "pi-state-card is-fail");
      const errTitle = el("div", "pi-state-title");
      errTitle.append(svgIcon("alert-circle"), el("span", "", "인증 실패"));
      const errMsg = el("p", "pi-auth-help", m.error.message);
      const errActs = el("div", "pi-form-actions");
      const retryBtn = el("button", "acc-ab solid", "");
      retryBtn.type = "button";
      retryBtn.append(el("span", "", "다시 시도"));
      retryBtn.addEventListener("click", () => {
        startNativeAuthFlow({
          slotId: m.slotId,
          newSlotLabel: m.newSlotLabel,
          providerId: m.provider.id,
          method: m.method,
          fromPicker: m.fromPicker
        });
      });

      const ptyBtn = el("button", "acc-ab tonal", "");
      ptyBtn.type = "button";
      ptyBtn.append(svgIcon("terminal"), el("span", "", "터미널 로그인 (폴백)으로 전환"));
      ptyBtn.addEventListener("click", () => {
        openPtyPreview({ slotId: m.slotId, providerId: m.provider.id });
      });

      errActs.append(ptyBtn, retryBtn);
      errCard.append(errTitle, errMsg, errActs);
      body.append(errCard);
    } else if (m.done) {
      const okCard = el("div", "pi-state-card is-ok");
      const okTitle = el("div", "pi-state-title");
      okTitle.append(svgIcon("check"), el("span", "", "로그인 완료"));
      const okMsg = el("p", "pi-auth-help", m.done.message);
      const okMeta = el("div", "pi-prov-pills");
      const pill = el("span", "pi-prov-pill" + (m.method === "oauth" ? " is-oauth" : ""));
      pill.append(
        el("span", "pi-prov-pill-dot"),
        el("span", "pi-prov-pill-name", m.provider.name),
        el("span", "pi-prov-pill-sep", "·"),
        el("span", "pi-prov-pill-auth", m.method === "oauth" ? "OAuth" : "API 키")
      );
      okMeta.append(pill);
      okCard.append(okTitle, okMsg, okMeta);
      body.append(okCard);
    } else {
      // Info box if present (e.g. Amazon Bedrock docs)
      if (m.info) {
        const infoBox = el("div", "pi-info-box");
        infoBox.append(el("div", "pi-info-title", m.info.title), el("p", "pi-info-msg", m.info.message));
        if (m.info.linkLabel) {
          const docBtn = el("button", "pi-info-link", "");
          docBtn.type = "button";
          docBtn.append(el("span", "", m.info.linkLabel), svgIcon("external-link"));
          docBtn.addEventListener("click", () => {
            showToast("문서 링크 (시뮬레이션): " + m.info.linkUrl);
          });
          infoBox.append(docBtn);
        }
        body.append(infoBox);
      }

      // Auth URL Card (Browser + Localhost Callback Race)
      if (m.authUrl) {
        const urlCard = el("div", "pi-url-card");
        const top = el("div", "pi-url-top");
        top.append(el("h4", "pi-auth-heading", "브라우저에서 로그인"));
        const openBtn = el("button", "acc-ab solid", "");
        openBtn.type = "button";
        openBtn.append(el("span", "", m.authUrl.openLabel || "브라우저에서 열기"), svgIcon("external-link"));
        openBtn.addEventListener("click", () => {
          showToast("외부 브라우저 열기 (시뮬레이션): " + m.authUrl.url.slice(0, 56) + "…");
        });
        top.append(openBtn);

        urlCard.append(
          top,
          el("p", "pi-auth-help", m.authUrl.instructions),
          buildLinkCopyRow(m.authUrl.url, "인증 URL (필요 시 직접 복사)")
        );
        body.append(urlCard);
      }

      if (m.raceNotice) {
        const notice = el("div", "pi-race-notice");
        notice.append(svgIcon("check"), el("span", "", m.raceNotice));
        body.append(notice);
      }

      // Device Code Card
      if (m.deviceCode) {
        const dCard = el("div", "pi-device-card");
        const dTop = el("div", "pi-url-top");
        dTop.append(el("h4", "pi-auth-heading", "일회용 디바이스 코드"));
        const openUriBtn = el("button", "acc-ab solid", "");
        openUriBtn.type = "button";
        openUriBtn.append(el("span", "", "인증 페이지 열기"), svgIcon("external-link"));
        openUriBtn.addEventListener("click", () => {
          showToast("디바이스 인증 페이지 열기 (시뮬레이션): " + m.deviceCode.verificationUri);
        });
        dTop.append(openUriBtn);

        const codeRow = el("div", "pi-device-code-row");
        codeRow.append(el("span", "account-device-code", m.deviceCode.userCode));
        const copyCodeBtn = el("button", "acc-ab pri", "");
        copyCodeBtn.type = "button";
        copyCodeBtn.append(svgIcon("copy"), el("span", "", "코드 복사"));
        copyCodeBtn.addEventListener("click", () => copyText(m.deviceCode.userCode, copyCodeBtn));
        codeRow.append(copyCodeBtn);

        dCard.append(
          dTop,
          codeRow,
          el("p", "pi-auth-help", m.deviceCode.instructions),
          buildLinkCopyRow(m.deviceCode.verificationUri, "인증 링크")
        );
        body.append(dCard);
      }

      // Progress Banner (Polling or Saving)
      if (m.progress) {
        const progBox = el("div", "acc-pi-prog-wrap");
        const pHead = el("div", "acc-pi-prog-head");
        pHead.append(
          el("span", "acc-pi-prog-phase", m.progress.message),
          el("span", "acc-pill busy dot", m.progress.polling ? "폴링 중" : "처리 중")
        );
        const track = el("div", "acc-pi-prog");
        const bar = el("div", "acc-pi-prog-bar is-indeterminate");
        track.append(bar);
        progBox.append(pHead, track);
        body.append(progBox);
      }

      // Active Prompt (select / secret / text / manual_code)
      if (m.prompt) {
        const p = m.prompt;
        if (p.kind === "select") {
          if (p.stepLabel) body.append(el("span", "pi-step-pill", p.stepLabel));
          body.append(el("h4", "pi-auth-heading", p.title));
          const list = el("div", "pi-select-list");
          for (const opt of p.options) {
            const btn = el("button", "pi-select-opt");
            btn.type = "button";
            const main = el("div", "pi-select-opt-main");
            main.append(el("span", "pi-select-opt-lbl", opt.label));
            if (opt.desc) main.append(el("span", "pi-select-opt-desc", opt.desc));
            btn.append(main, el("span", "pi-select-opt-arrow", "→"));
            btn.addEventListener("click", () => {
              m.session.submit(p.id, opt.value);
            });
            list.append(btn);
          }
          body.append(list);
        } else {
          const isRaceManual = !!p.canRaceCallback;
          const wrap = el("form", (isRaceManual ? "pi-manual-box" : "pi-auth-form") + (m.manualDismissing ? " is-dismissing" : ""));
          wrap.autocomplete = "off";

          if (p.stepLabel) wrap.append(el("span", "pi-step-pill", p.stepLabel));
          const lbl = el("label", "pi-auth-heading", p.title);
          lbl.htmlFor = "pi-auth-prompt-input";
          wrap.append(lbl);

          const inpGroup = el("div", "pi-input-group");
          const inp = el("input", "inp mono");
          inp.id = "pi-auth-prompt-input";
          inp.type = (p.kind === "secret" && !m.secretVisible) ? "password" : "text";
          inp.placeholder = p.placeholder || "";
          inp.value = m.inputDraft;
          inp.spellcheck = false;
          inp.autocomplete = "off";
          inp.addEventListener("input", () => {
            m.inputDraft = inp.value;
            inp.removeAttribute("aria-invalid");
            syncSubmitLabel();
          });
          inpGroup.append(inp);

          if (p.kind === "secret") {
            const eyeBtn = el("button", "pi-eye-btn");
            eyeBtn.type = "button";
            eyeBtn.title = m.secretVisible ? "키 숨기기" : "키 보기";
            eyeBtn.setAttribute("aria-label", eyeBtn.title);
            eyeBtn.append(svgIcon(m.secretVisible ? "eye-off" : "eye"));
            eyeBtn.addEventListener("click", () => {
              m.secretVisible = !m.secretVisible;
              inp.type = m.secretVisible ? "text" : "password";
              eyeBtn.replaceChildren(svgIcon(m.secretVisible ? "eye-off" : "eye"));
              eyeBtn.title = m.secretVisible ? "키 숨기기" : "키 보기";
            });
            inpGroup.append(eyeBtn);
          }

          wrap.append(inpGroup);
          if (p.help) wrap.append(el("p", "pi-auth-help", p.help));

          const acts = el("div", "pi-form-actions");
          const submitBtn = el("button", "acc-ab solid", "");
          submitBtn.type = "submit";
          const submitSpan = el("span", "", "");
          submitBtn.append(submitSpan);

          function syncSubmitLabel() {
            const hasVal = inp.value.trim().length > 0;
            if (p.allowEmpty && !hasVal) {
              submitSpan.textContent = p.emptyCta || "비워두고 계속";
            } else {
              submitSpan.textContent = p.submitCta || (isRaceManual ? "코드 제출" : "확인");
            }
          }
          syncSubmitLabel();

          wrap.addEventListener("submit", (e) => {
            e.preventDefault();
            const val = inp.value.trim();
            if (!p.allowEmpty && !val) {
              inp.setAttribute("aria-invalid", "true");
              inp.focus();
              return;
            }
            m.session.submit(p.id, val);
          });

          acts.append(submitBtn);
          wrap.append(acts);
          body.append(wrap);

          window.setTimeout(() => {
            if (!isRaceManual && inp.isConnected) inp.focus();
          }, 0);
        }
      }
    }

    // Footer with contextual Mock Triggers + standard modal controls
    const foot = el("div", "pi-modal-foot");
    const mockWrap = el("div", "pi-mock-triggers");

    if (!m.done && !m.error) {
      if (m.authUrl && m.prompt && m.prompt.canRaceCallback && !m.manualDismissing) {
        const cbBtn = el("button", "pi-mock-btn", "[목업] 로컬 콜백 수신 시뮬레이션");
        cbBtn.type = "button";
        cbBtn.addEventListener("click", () => m.session.simulateLocalCallback());
        mockWrap.append(cbBtn);
      }
      if (m.deviceCode && m.progress?.polling) {
        const devBtn = el("button", "pi-mock-btn", "[목업] 브라우저 승인 완료 시뮬레이션");
        devBtn.type = "button";
        devBtn.addEventListener("click", () => m.session.simulateDeviceApproval());
        mockWrap.append(devBtn);
      }
      const errSimBtn = el("button", "pi-mock-btn", "[목업] 오류 상태 보기");
      errSimBtn.type = "button";
      errSimBtn.addEventListener("click", () => m.session.simulateError());
      mockWrap.append(errSimBtn);
    }

    const footActs = el("div", "pi-foot-acts");
    if (m.done) {
      const finishBtn = el("button", "acc-ab solid", "");
      finishBtn.type = "button";
      finishBtn.append(el("span", "", "완료"));
      finishBtn.addEventListener("click", () => closeAnyModal());
      footActs.append(finishBtn);
    } else {
      const cancelBtn = el("button", "acc-ab tonal", "");
      cancelBtn.type = "button";
      cancelBtn.append(el("span", "", "취소"));
      cancelBtn.addEventListener("click", () => closeAnyModal());
      footActs.append(cancelBtn);
    }

    foot.append(mockWrap, footActs);
    dialog.append(head, body, foot);
    backdrop.replaceChildren(dialog);
  }

  /* ===== Lightweight PTY Fallback Preview Modal ===== */
  function openPtyPreview({ slotId, providerId }) {
    if (appState.auth?.session) appState.auth.session.cancel();
    const slot = slotId ? appState.status.slots.find(s => s.id === slotId) : null;
    appState.modal = "pty";
    appState.auth = null;
    appState.pty = {
      slotId: slotId || "",
      slotLabel: slot ? slot.label : "새 Pi 계정",
      providerId: providerId || ""
    };
    appState.scenario = "pty-fallback";
    renderMockBar();
    renderModal();
  }

  function renderPtyModal(backdrop) {
    const pty = appState.pty;
    if (!pty) return;

    const dialog = el("div", "pi-modal pi-pty-modal");
    dialog.setAttribute("role", "dialog");
    dialog.setAttribute("aria-modal", "true");
    dialog.setAttribute("aria-labelledby", "pi-pty-title");

    const head = el("div", "pi-modal-head");
    const tGroup = el("div", "pi-modal-title-group");
    const title = el("h3", "pi-modal-title", "Pi 터미널 로그인 (비상 폴백 미리보기)");
    title.id = "pi-pty-title";
    tGroup.append(title, el("span", "acc-tag", pty.slotLabel), el("span", "acc-pill busy dot", "실행 중"));
    const closeBtn = el("button", "pi-modal-close", "×");
    closeBtn.type = "button";
    closeBtn.setAttribute("aria-label", "닫기");
    closeBtn.addEventListener("click", () => closeAnyModal());
    head.append(tGroup, closeBtn);

    const hint = el("p", "acc-pty-hint", "Pi 안에서 /login을 실행해 원하는 프로바이더에 로그인한 뒤 종료하거나 '확인 후 저장'을 누르세요.");

    const term = el("div", "pi-pty-term-preview");
    const cmdLine = pty.providerId ? ("/login " + pty.providerId) : "/login";
    term.innerHTML = [
      '<div><span class="pty-dim">$</span> <span class="pty-pri">PI_CODING_AGENT_DIR</span>=~/.ws/pi-slots/' + (pty.slotId || "new") + ' pi</div>',
      '<div class="pty-dim">────────────────────────────────────────────────────────────</div>',
      '<div><span class="pty-ok">pi v1.5.2</span> · interactive fallback PTY session</div>',
      '<div style="margin-top:8px"><span class="pty-dim">&gt;</span> ' + cmdLine + '</div>',
      '<div style="margin-top:6px">Select provider (43 built-in):</div>',
      '<div class="pty-dim">  › openai-codex     (OAuth)</div>',
      '<div class="pty-dim">    anthropic        (OAuth / API key)</div>',
      '<div class="pty-dim">    amazon-bedrock   (API key / AWS Profile)</div>',
      '<div style="margin-top:8px"><span class="pty-dim">네이티브 데스크톱 UI에서 지원되지 않는 특수 환경일 때만 사용하는 비상 터미널 폴백입니다.</span> <span class="pty-cursor"></span></div>'
    ].join("");

    const foot = el("div", "pi-modal-foot");
    const backNative = el("button", "acc-ab pri", "");
    backNative.type = "button";
    backNative.append(svgIcon("arrow-left"), el("span", "", "네이티브 43개 프로바이더 선택기로 돌아가기"));
    backNative.addEventListener("click", () => {
      openPickerModal({ mode: pty.slotId ? "existing" : "new", slotId: pty.slotId });
    });

    const acts = el("div", "pi-foot-acts");
    const cancelBtn = el("button", "acc-ab tonal", "");
    cancelBtn.type = "button";
    cancelBtn.append(el("span", "", "취소"));
    cancelBtn.addEventListener("click", () => closeAnyModal());

    const verifyBtn = el("button", "acc-ab solid", "");
    verifyBtn.type = "button";
    verifyBtn.append(el("span", "", "확인 후 저장"));
    verifyBtn.addEventListener("click", () => {
      showToast("터미널 폴백 세션 검증 완료 (미리보기).");
      closeAnyModal();
    });

    acts.append(cancelBtn, verifyBtn);
    foot.append(backNative, acts);

    dialog.append(head, hint, term, foot);
    backdrop.replaceChildren(dialog);
  }

  function renderModal() {
    const backdrop = document.getElementById("modal-backdrop");
    if (!backdrop) return;

    if (!appState.modal) {
      backdrop.hidden = true;
      backdrop.replaceChildren();
      return;
    }

    backdrop.hidden = false;
    if (appState.modal === "picker") {
      renderPickerModal(backdrop);
    } else if (appState.modal === "auth") {
      renderAuthModal(backdrop);
    } else if (appState.modal === "pty") {
      renderPtyModal(backdrop);
    }
  }

  function renderAll() {
    renderMockBar();
    renderMainGroup();
    renderModal();
  }

  // Global Escape key + backdrop click to close modals cleanly
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && appState.modal) {
      e.preventDefault();
      closeAnyModal();
    }
  });

  document.addEventListener("DOMContentLoaded", () => {
    const backdrop = document.getElementById("modal-backdrop");
    if (backdrop) {
      backdrop.addEventListener("click", (e) => {
        if (e.target === backdrop) closeAnyModal();
      });
    }
    renderAll();
  });
}());
