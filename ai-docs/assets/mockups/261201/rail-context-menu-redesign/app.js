(function () {
  "use strict";

  var HARNESSES = [
    { key: "claude", label: "Claude", code: "C" },
    { key: "codex", label: "Codex", code: "X" },
    { key: "agy", label: "AgY", code: "A" },
    { key: "pi-rpc", label: "pi-rpc", code: "P" },
    { key: "werk", label: "Werk", code: "W" }
  ];

  var PERM_LEVELS = [
    { key: "", label: "기본" },
    { key: "read-only", label: "읽기 전용" },
    { key: "workdir-write", label: "작업폴더 쓰기" },
    { key: "full", label: "전체 (바이패스)", full: true }
  ];

  var NATIVE_MAP = {
    claude: {
      modes: ["auto", "default", "acceptEdits", "plan", "dontAsk", "bypassPermissions"],
      map: { "read-only": "plan", "workdir-write": "acceptEdits", full: "bypassPermissions" },
      models: ["claude-opus-4-6", "claude-sonnet-4-6", "claude-haiku-4-5"],
      efforts: ["low", "medium", "high", "xhigh", "max"]
    },
    codex: {
      modes: ["read-only", "workspace-write", "danger-full-access"],
      map: { "read-only": "read-only", "workdir-write": "workspace-write", full: "danger-full-access" },
      models: ["gpt-5.4", "gpt-5.4-mini", "gpt-5.3-codex"],
      efforts: ["low", "medium", "high", "xhigh"]
    },
    agy: {
      modes: ["default", "bypass"],
      map: {},
      models: ["gemini-4-neon", "gemini-4-hydrogen", "claude-opus-4-6"],
      efforts: ["low", "medium", "high"]
    },
    "pi-rpc": {
      modes: [],
      map: {},
      models: ["claude-opus-4-6", "gpt-5.4", "gemini-4-hydrogen"],
      efforts: ["low", "medium", "high"]
    },
    werk: {
      modes: [],
      map: {},
      models: ["anthropic/claude-opus-4-6", "openai/gpt-5.4", "anthropic/claude-haiku-4.5"],
      efforts: ["low", "medium", "high"]
    }
  };

  var STATE_PRESETS = {
    active_lead: {
      id: "active_lead",
      tabLabel: "활성 리드 (기본)",
      sessionName: "ws-dashboard-redesign",
      replyId: "eaterybotanicalsnifffreeness",
      harness: "claude",
      model: "claude-opus-4-6",
      effort: "high",
      permSupported: true,
      permLevel: "workdir-write",
      permSource: "explicit",
      derivedLevel: "",
      nativeMode: "acceptEdits",
      activeMode: "acceptEdits",
      evidence: "advisory",
      dcSupported: true,
      dcEnabled: false,
      dcPending: false,
      convEnabled: true,
      convPending: false,
      mcpBroken: "",
      safeStop: true,
      processRunning: true,
      hidden: false,
      isChild: false,
      starred: false,
      canMoveUnder: true,
      moveTargets: [
        { id: "plum-otter-kite", name: "ws-core-refactor" },
        { id: "amber-lynx-reef", name: "release-0.54-audit" }
      ],
      moveOpen: false,
      advOpen: false,
      hsTarget: "",
      hsModel: "",
      hsEffort: "",
      hsSwitching: false,
      revive: ""
    },
    harness_selected: {
      id: "harness_selected",
      tabLabel: "하네스 전환 선택됨",
      sessionName: "frontend-ts-migration",
      replyId: "calmcedarorbit",
      harness: "claude",
      model: "claude-sonnet-4-6",
      effort: "medium",
      permSupported: true,
      permLevel: "",
      permSource: "derived",
      derivedLevel: "workdir-write",
      nativeMode: "acceptEdits",
      activeMode: "acceptEdits",
      evidence: "advisory",
      dcSupported: true,
      dcEnabled: false,
      dcPending: false,
      convEnabled: false,
      convPending: false,
      mcpBroken: "",
      safeStop: true,
      processRunning: true,
      hidden: false,
      isChild: false,
      starred: false,
      canMoveUnder: true,
      moveTargets: [
        { id: "plum-otter-kite", name: "ws-core-refactor" },
        { id: "amber-lynx-reef", name: "release-0.54-audit" }
      ],
      moveOpen: true,
      advOpen: false,
      hsTarget: "codex",
      hsModel: "gpt-5.4",
      hsEffort: "high",
      hsSwitching: false,
      revive: ""
    },
    warning_pending: {
      id: "warning_pending",
      tabLabel: "전체 권한 · 재시작 대기 · MCP 오류",
      sessionName: "hotfix-daemon-ipc",
      replyId: "briskwalnutplummet",
      harness: "claude",
      model: "claude-opus-4-6",
      effort: "xhigh",
      permSupported: true,
      permLevel: "full",
      permSource: "explicit",
      derivedLevel: "",
      nativeMode: "bypassPermissions",
      activeMode: "bypassPermissions",
      evidence: "advisory",
      dcSupported: true,
      dcEnabled: true,
      dcPending: true,
      convEnabled: true,
      convPending: true,
      mcpBroken: "ws",
      safeStop: false,
      processRunning: true,
      hidden: false,
      isChild: false,
      starred: true,
      canMoveUnder: true,
      moveTargets: [
        { id: "plum-otter-kite", name: "ws-core-refactor" }
      ],
      moveOpen: false,
      advOpen: false,
      hsTarget: "",
      hsModel: "",
      hsEffort: "",
      hsSwitching: false,
      revive: ""
    },
    child_and_ended: {
      id: "child_and_ended",
      tabLabel: "하위 에이전트 / 보관됨",
      sessionName: "sub-review-pass",
      replyId: "mintcanaryridge",
      harness: "codex",
      model: "gpt-5.4",
      effort: "high",
      permSupported: false,
      permLevel: "read-only",
      permSource: "explicit",
      derivedLevel: "",
      nativeMode: "read-only",
      activeMode: "read-only",
      evidence: "partial",
      dcSupported: false,
      dcEnabled: false,
      dcPending: false,
      convEnabled: false,
      convPending: false,
      mcpBroken: "",
      safeStop: false,
      processRunning: false,
      hidden: false,
      isChild: true,
      starred: false,
      canMoveUnder: false,
      moveTargets: [],
      moveOpen: false,
      advOpen: false,
      hsTarget: "",
      hsModel: "",
      hsEffort: "",
      hsSwitching: false,
      revive: ""
    }
  };

  var currentView = "wide";
  var currentStateKey = "active_lead";
  var subVariantChild = true;
  var liveState = cloneState(STATE_PRESETS.active_lead);
  var renaming = false;
  var copiedFlash = false;

  function cloneState(src) {
    return JSON.parse(JSON.stringify(src));
  }

  function harnessMeta(key) {
    for (var i = 0; i < HARNESSES.length; i++) {
      if (HARNESSES[i].key === key) return HARNESSES[i];
    }
    return { key: key || "claude", label: key || "Claude", code: (key || "C").slice(0, 1).toUpperCase() };
  }

  function icon(name, extraCls) {
    var s = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    s.setAttribute("class", "i" + (extraCls ? " " + extraCls : ""));
    s.setAttribute("viewBox", "0 0 16 16");
    s.setAttribute("aria-hidden", "true");
    var u = document.createElementNS("http://www.w3.org/2000/svg", "use");
    u.setAttribute("href", "#i-" + name);
    s.appendChild(u);
    return s;
  }

  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined && text !== null) n.textContent = text;
    return n;
  }

  function btn(cls, text) {
    var b = el("button", cls, text);
    b.type = "button";
    return b;
  }

  function createHelpTip(text, alignLeft) {
    var wrap = el("span", "rm-tip-wrap" + (alignLeft ? " align-left" : ""));
    var q = wrap.appendChild(btn("rm-qmark", "?"));
    q.setAttribute("aria-label", "설명 보기");
    var tip = wrap.appendChild(el("span", "rm-tooltip", text));
    tip.setAttribute("role", "tooltip");
    q.addEventListener("click", function (e) {
      e.stopPropagation();
      var wasOpen = wrap.classList.contains("is-open");
      document.querySelectorAll(".rm-tip-wrap.is-open").forEach(function (w) {
        w.classList.remove("is-open");
      });
      if (!wasOpen) wrap.classList.add("is-open");
    });
    return wrap;
  }

  function applyHoldConfirm(button, shouldHold, onConfirm) {
    var timer = 0;
    var ready = false;
    var active = false;
    var DUR = 1500;

    function reset() {
      if (timer) { clearTimeout(timer); timer = 0; }
      ready = false;
      active = false;
      button.classList.remove("hold-active", "hold-ready");
    }

    button.addEventListener("pointerdown", function (e) {
      if (button.disabled || e.button !== 0) return;
      if (!shouldHold()) return;
      e.preventDefault();
      reset();
      active = true;
      button.classList.add("hold-active");
      timer = setTimeout(function () {
        timer = 0;
        ready = true;
        button.classList.remove("hold-active");
        button.classList.add("hold-ready");
      }, DUR);
    });

    button.addEventListener("pointerup", function () {
      if (!shouldHold()) {
        if (!button.disabled) onConfirm(false);
        return;
      }
      var wasReady = ready;
      reset();
      if (wasReady && !button.disabled) onConfirm(true);
    });

    button.addEventListener("keydown", function (e) {
      if (button.disabled || e.repeat) return;
      if (e.key !== " " && e.key !== "Enter") return;
      if (!shouldHold()) return;
      e.preventDefault();
      if (active) return;
      reset();
      active = true;
      button.classList.add("hold-active");
      timer = setTimeout(function () {
        timer = 0;
        ready = true;
        button.classList.remove("hold-active");
        button.classList.add("hold-ready");
      }, DUR);
    });

    button.addEventListener("keyup", function (e) {
      if (e.key !== " " && e.key !== "Enter") return;
      if (!shouldHold()) return;
      var wasReady = ready;
      reset();
      if (wasReady && !button.disabled) onConfirm(true);
    });

    button.addEventListener("pointerleave", reset);
    button.addEventListener("pointercancel", reset);
    button.addEventListener("blur", reset);
    button.addEventListener("click", function () {
      if (!shouldHold() && !active && !button.disabled) onConfirm(false);
    });
  }

  function buildSelectField(labelText, value, options, disabled, compact, onChange) {
    var field = el("div", "rm-field");
    if (labelText) field.appendChild(el("div", "rm-flbl", labelText));
    var wrap = field.appendChild(el("div", "rm-sel-wrap" + (compact ? " compact" : "")));
    if (disabled) wrap.setAttribute("data-off", "true");
    var sel = wrap.appendChild(el("select", "rm-sel"));
    sel.disabled = !!disabled;
    var defOpt = el("option", null, "기본값");
    defOpt.value = "";
    sel.appendChild(defOpt);
    options.forEach(function (optVal) {
      var o = el("option", null, optVal);
      o.value = optVal;
      sel.appendChild(o);
    });
    sel.value = value || "";
    wrap.appendChild(icon("chev", "rm-sel-chev"));
    sel.addEventListener("change", function () { onChange(sel.value); });
    return field;
  }

  function permLabel(lvl) {
    var found = PERM_LEVELS.filter(function (x) { return x.key === lvl; })[0];
    return found ? found.label : "기본";
  }

  function evidenceLabel(ev) {
    if (ev === "partial") return "부분";
    if (ev === "advisory") return "권고";
    if (ev === "mismatch") return "불일치";
    return "관측 대기";
  }

  function statusSummary(st) {
    if (st.hidden) return { cls: "idle", txt: "보관됨" };
    if (st.mcpBroken) return { cls: "warn", txt: "MCP 오류" };
    if (st.isChild) return { cls: "child", txt: st.processRunning ? "하위 · 실행 중" : "하위 · 읽기 전용" };
    if (st.processRunning) return { cls: "", txt: "실행 중" };
    return { cls: "idle", txt: "휴면" };
  }

  /* ===== LEFT COLUMN: Identity + Generic Actions + Lifecycle/Danger ===== */
  function renderLeftColumn(st) {
    var col = el("div", "rm-col-act");
    var hm = harnessMeta(st.harness);
    var stat = statusSummary(st);

    // 1. Compact Session Identity Mini-Header
    var idHead = col.appendChild(el("div", "rm-id-head"));
    var idTop = idHead.appendChild(el("div", "rm-id-top"));
    var badge = idTop.appendChild(el("span", "rm-id-badge" + (st.mcpBroken ? " warn" : (!st.processRunning ? " ended" : "")), hm.code));
    badge.title = hm.label;

    if (renaming) {
      var inp = idTop.appendChild(el("input", "rm-id-rename"));
      inp.type = "text";
      inp.value = st.sessionName;
      inp.setAttribute("aria-label", "세션 이름 입력");
      setTimeout(function () { inp.focus(); inp.select(); }, 0);
      inp.addEventListener("keydown", function (e) {
        if (e.key === "Enter") {
          var v = inp.value.trim();
          if (v) st.sessionName = v;
          renaming = false;
          showToast("이름이 변경되었습니다.");
          renderAll();
        } else if (e.key === "Escape") {
          renaming = false;
          renderAll();
        }
      });
      inp.addEventListener("blur", function () {
        renaming = false;
        renderAll();
      });
    } else {
      idTop.appendChild(el("span", "rm-id-title", st.sessionName));
    }

    var idMeta = idHead.appendChild(el("div", "rm-id-meta"));
    idMeta.appendChild(el("span", "rm-status-pill " + stat.cls, stat.txt));
    idMeta.appendChild(el("span", "rm-id-rid", st.replyId));

    // 2. Generic Row Actions
    var actGrp = col.appendChild(el("div", "rm-act-group"));
    actGrp.appendChild(el("div", "rm-sec-lbl", "액션"));

    var bRen = actGrp.appendChild(btn("rm-item"));
    bRen.appendChild(icon("pencil"));
    bRen.appendChild(el("span", "rm-t", "이름 변경"));
    bRen.addEventListener("click", function () {
      renaming = true;
      renderAll();
    });

    var bCopy = actGrp.appendChild(btn("rm-item"));
    bCopy.appendChild(icon(copiedFlash ? "check" : "copy"));
    bCopy.appendChild(el("span", "rm-t", "주소 복사"));
    if (copiedFlash) bCopy.appendChild(el("span", "rm-tag-ok", "복사됨"));
    bCopy.addEventListener("click", function () {
      copiedFlash = true;
      showToast("복사됨: " + st.replyId + "@worktree");
      renderAll();
      setTimeout(function () {
        copiedFlash = false;
        renderAll();
      }, 1200);
    });

    var bStar = actGrp.appendChild(btn("rm-item"));
    bStar.setAttribute("data-star", String(!!st.starred));
    bStar.appendChild(icon("pin", "rm-star"));
    bStar.appendChild(el("span", "rm-t", st.starred ? "즐겨찾기 해제" : "즐겨찾기"));
    bStar.addEventListener("click", function () {
      st.starred = !st.starred;
      showToast(st.starred ? "즐겨찾기에 추가했습니다." : "즐겨찾기를 해제했습니다.");
      renderAll();
    });

    if (st.processRunning || !st.revive) {
      var bUnder = actGrp.appendChild(btn("rm-item"));
      bUnder.appendChild(icon("swap"));
      bUnder.appendChild(el("span", "rm-t", "하위로 이동"));
      bUnder.appendChild(icon("chev", "rm-chev"));
      if (!st.canMoveUnder || !st.moveTargets.length) {
        bUnder.setAttribute("aria-disabled", "true");
        bUnder.title = "아래로 옮길 세션이 없음";
      } else {
        bUnder.setAttribute("aria-expanded", String(!!st.moveOpen));
        bUnder.addEventListener("click", function () {
          st.moveOpen = !st.moveOpen;
          renderAll();
        });
      }

      if (st.canMoveUnder && st.moveTargets.length && st.moveOpen) {
        var sub = actGrp.appendChild(el("div", "rm-sub"));
        st.moveTargets.forEach(function (t) {
          var sb = sub.appendChild(btn("rm-item"));
          sb.appendChild(el("span", "rm-t", t.name));
          sb.appendChild(el("span", "rm-sub-id", t.id));
          sb.addEventListener("click", function () {
            st.moveOpen = false;
            showToast(t.name + " 아래로 이동");
            renderAll();
          });
        });
      }
    }

    if (st.isChild) {
      var bDet = actGrp.appendChild(btn("rm-item"));
      bDet.appendChild(icon("back"));
      bDet.appendChild(el("span", "rm-t", "분리"));
      bDet.title = "상위 세션에서 분리";
      bDet.addEventListener("click", function () {
        st.isChild = false;
        showToast("상위 세션에서 분리되었습니다.");
        renderAll();
      });
    }

    if (st.revive) {
      var bRev = actGrp.appendChild(btn("rm-item rm-revive"));
      bRev.appendChild(icon("reload"));
      bRev.appendChild(el("span", "rm-t", st.revive === "takeover" ? "이어받기" : "복구/재개"));
      bRev.addEventListener("click", function () {
        st.revive = "";
        st.hidden = false;
        st.processRunning = true;
        showToast("세션을 다시 열었습니다.");
        renderAll();
      });
    }

    // 3. Bottom Lifecycle & Danger Section
    var life = col.appendChild(el("div", "rm-life"));
    life.appendChild(el("div", "rm-sec-lbl", "세션 제어"));

    // Restart (shown only when MCP broken)
    if (st.mcpBroken) {
      var resBtn = life.appendChild(btn("rm-lbtn warn"));
      resBtn.appendChild(icon("reload"));
      resBtn.appendChild(el("span", "rm-lbtn-lbl", "재시작"));
      resBtn.appendChild(el("span", "rm-lbtn-hint", "MCP: " + st.mcpBroken));
      resBtn.title = "MCP 끊김(" + st.mcpBroken + ")을 복구하기 위해 프로세스를 재시작합니다.";
      resBtn.addEventListener("click", function () {
        st.mcpBroken = "";
        st.dcPending = false;
        st.convPending = false;
        showToast("MCP 재연결을 위해 세션을 재시작했습니다.");
        renderAll();
      });
    }

    // Stop (safe-stop moon click vs unsafe 1.5s hold red progress bar)
    var unsafeStop = st.processRunning && !st.safeStop;
    var stopBtn = life.appendChild(btn("rm-lbtn rm-hold" + (unsafeStop ? " danger" : "")));
    stopBtn.disabled = !st.processRunning;
    stopBtn.appendChild(icon(st.processRunning && st.safeStop ? "moon" : "stop"));
    stopBtn.appendChild(el("span", "rm-lbtn-lbl", "중지"));
    stopBtn.appendChild(el("span", "rm-lbtn-hint", !st.processRunning ? "실행 안 됨" : st.safeStop ? "즉시 실행" : "1.5초 누르기"));
    stopBtn.appendChild(el("span", "rm-lbtn-ready", "놓으면 중지"));
    applyHoldConfirm(stopBtn, function () { return unsafeStop; }, function () {
      st.processRunning = false;
      st.dcPending = false;
      st.convPending = false;
      showToast("세션을 중지했습니다.");
      renderAll();
    });

    // Archive / Unarchive (hidden for child)
    if (!st.isChild) {
      var archBtn = life.appendChild(btn("rm-lbtn rm-hold"));
      archBtn.appendChild(icon(st.hidden ? "archive-restore" : "archive"));
      archBtn.appendChild(el("span", "rm-lbtn-lbl", st.hidden ? "보관 해제" : "보관"));
      archBtn.appendChild(el("span", "rm-lbtn-hint", st.hidden ? "즉시 실행" : "1.5초 누르기"));
      archBtn.appendChild(el("span", "rm-lbtn-ready", "놓으면 보관"));
      applyHoldConfirm(archBtn, function () { return !st.hidden; }, function () {
        st.hidden = !st.hidden;
        if (st.hidden) {
          st.processRunning = false;
          st.revive = "reopen";
        }
        showToast(st.hidden ? "세션을 보관했습니다." : "보관을 해제했습니다.");
        renderAll();
      });
    }

    // Close (1.5s hold red)
    var closeBtn = life.appendChild(btn("rm-lbtn rm-hold danger"));
    closeBtn.appendChild(icon("power"));
    closeBtn.appendChild(el("span", "rm-lbtn-lbl", "닫기"));
    closeBtn.appendChild(el("span", "rm-lbtn-hint", "1.5초 누르기"));
    closeBtn.appendChild(el("span", "rm-lbtn-ready", "놓으면 닫기"));
    closeBtn.title = "대화와 프로세스를 종료합니다 (1.5초 길게 눌러 실행)";
    applyHoldConfirm(closeBtn, function () { return true; }, function () {
      st.processRunning = false;
      st.revive = "reopen";
      showToast("세션을 닫았습니다.");
      renderAll();
    });

    return col;
  }

  /* ===== RIGHT COLUMN: Setup (Hero Harness Switch + Model/Effort + Perm + Toggles) ===== */
  function renderRightColumn(st) {
    var col = el("div", "rm-col-setup");
    var cfg = NATIVE_MAP[st.harness] || NATIVE_MAP.claude;
    var isLead = !st.isChild;
    var hm = harnessMeta(st.harness);

    // 1. Hero Harness Switch Card (Lead only)
    if (isLead) {
      var hsCard = col.appendChild(el("div", "rm-card rm-hs-card" + (st.hsTarget ? " has-target" : "")));
      var hsHd = hsCard.appendChild(el("div", "rm-card-hd"));
      var hsTitle = hsHd.appendChild(el("div", "rm-card-title"));
      hsTitle.appendChild(el("span", null, "하네스 전환"));
      hsTitle.appendChild(createHelpTip("체크포인트 핸드오프로 다른 하네스에서 세션을 이어갑니다. 세션 ID, 대화 기록, 보드 상태가 유지됩니다.", true));
      hsHd.appendChild(el("span", "rm-hs-cur", "현재 · " + hm.label));

      // Interactive Target Harness Pill Bar
      var hsBar = hsCard.appendChild(el("div", "rm-hs-bar"));
      hsBar.setAttribute("role", "radiogroup");
      hsBar.setAttribute("aria-label", "대상 하네스 선택");
      HARNESSES.forEach(function (h) {
        var isCur = h.key === st.harness;
        var isPicked = !isCur && st.hsTarget === h.key;
        var pill = hsBar.appendChild(btn("rm-hs-pill" + (isCur ? " is-current" : ""), h.label));
        pill.setAttribute("role", "radio");
        pill.setAttribute("aria-checked", String(isPicked));
        if (isCur) {
          pill.disabled = true;
          pill.title = "현재 실행 중인 하네스";
        } else {
          pill.addEventListener("click", function () {
            if (st.hsSwitching) return;
            if (st.hsTarget === h.key) {
              st.hsTarget = "";
              st.hsModel = "";
              st.hsEffort = "";
            } else {
              st.hsTarget = h.key;
              var tCfg = NATIVE_MAP[h.key];
              st.hsModel = tCfg ? tCfg.models[0] : "";
              st.hsEffort = tCfg ? tCfg.efforts[Math.min(2, tCfg.efforts.length - 1)] : "";
            }
            renderAll();
          });
        }
      });

      // Target Model & Effort when target is selected
      if (st.hsTarget && NATIVE_MAP[st.hsTarget]) {
        var tCfg = NATIVE_MAP[st.hsTarget];
        var tOpts = hsCard.appendChild(el("div", "rm-hs-target-opts"));
        tOpts.appendChild(buildSelectField("대상 모델", st.hsModel, tCfg.models, st.hsSwitching, true, function (v) {
          st.hsModel = v;
        }));
        tOpts.appendChild(buildSelectField("대상 추론 강도", st.hsEffort, tCfg.efforts, st.hsSwitching, true, function (v) {
          st.hsEffort = v;
        }));
      }

      var hsFoot = hsCard.appendChild(el("div", "rm-hs-foot"));
      var targetMeta = st.hsTarget ? harnessMeta(st.hsTarget) : null;
      var flowTxt = hsFoot.appendChild(el("span", "rm-hs-flow"));
      if (targetMeta) {
        flowTxt.appendChild(document.createTextNode(hm.label + " → "));
        flowTxt.appendChild(el("b", null, targetMeta.label));
      } else {
        flowTxt.textContent = "전환할 하네스를 위에서 선택하세요";
      }

      var hsGo = hsFoot.appendChild(btn("rm-hs-go", st.hsSwitching ? "전환 중…" : "하네스 전환"));
      hsGo.disabled = !st.hsTarget || st.hsSwitching;
      hsGo.addEventListener("click", function () {
        if (!st.hsTarget || st.hsSwitching) return;
        st.hsSwitching = true;
        renderAll();
        setTimeout(function () {
          var nextHarness = st.hsTarget;
          var nextCfg = NATIVE_MAP[nextHarness] || NATIVE_MAP.claude;
          st.harness = nextHarness;
          st.model = st.hsModel || nextCfg.models[0] || "";
          st.effort = st.hsEffort || nextCfg.efforts[0] || "";
          st.nativeMode = nextCfg.map[st.permLevel] || nextCfg.modes[0] || "default";
          st.activeMode = st.processRunning ? st.nativeMode : "";
          st.hsTarget = "";
          st.hsModel = "";
          st.hsEffort = "";
          st.hsSwitching = false;
          showToast("하네스를 " + harnessMeta(nextHarness).label + "(으)로 전환했습니다.");
          renderAll();
        }, 550);
      });
    } else {
      var ro = col.appendChild(el("div", "rm-readonly-note"));
      ro.appendChild(icon("lock"));
      ro.appendChild(el("span", null, "하위 에이전트는 하네스 전환, 권한, MCP 토글을 변경할 수 없습니다."));
    }

    // 2. Current Session Model & Effort Card
    var sessCard = col.appendChild(el("div", "rm-card"));
    var sessHd = sessCard.appendChild(el("div", "rm-card-hd"));
    sessHd.appendChild(el("span", "rm-card-title", "모델 · 추론 강도"));
    sessHd.appendChild(el("span", "rm-card-note", st.isChild ? "읽기 전용" : "다음 턴부터 적용"));

    var modEff = sessCard.appendChild(el("div", "rm-mod-eff"));
    modEff.appendChild(buildSelectField("모델", st.model, cfg.models, st.isChild, false, function (v) {
      st.model = v;
      showToast("모델 변경: " + (v || "기본값"));
      renderAll();
    }));
    modEff.appendChild(buildSelectField("추론 강도", st.effort, cfg.efforts, st.isChild, false, function (v) {
      st.effort = v;
      showToast("추론 강도 변경: " + (v || "기본값"));
      renderAll();
    }));

    // 3. Compressed Permission Row Card
    if (isLead) {
      var permCard = col.appendChild(el("div", "rm-card"));
      var permRow = permCard.appendChild(el("div", "rm-perm-row"));

      var pLbl = permRow.appendChild(el("span", "rm-perm-lbl"));
      pLbl.appendChild(el("span", null, "권한"));
      pLbl.appendChild(createHelpTip("세션의 파일·셸 접근 수준을 지정합니다. 낮추기는 유지되며 전체(바이패스)는 확인 후 적용됩니다.", true));

      var pSelWrap = permRow.appendChild(el("div", "rm-sel-wrap compact"));
      if (!st.permSupported) pSelWrap.setAttribute("data-off", "true");
      var pSel = pSelWrap.appendChild(el("select", "rm-sel sans"));
      pSel.setAttribute("aria-label", "권한 수준 선택");
      pSel.disabled = !st.permSupported;
      PERM_LEVELS.forEach(function (lvl) {
        var o = el("option", null, lvl.label);
        o.value = lvl.key;
        pSel.appendChild(o);
      });
      var effectiveLvl = st.permSource === "explicit" ? st.permLevel : (st.derivedLevel || "");
      pSel.value = st.permSource === "explicit" ? st.permLevel : "";
      pSelWrap.appendChild(icon("chev", "rm-sel-chev"));
      pSel.addEventListener("change", function () {
        st.permSource = "explicit";
        st.permLevel = pSel.value;
        st.derivedLevel = "";
        var mapped = cfg.map[pSel.value];
        if (mapped) {
          st.nativeMode = mapped;
          st.activeMode = st.processRunning ? mapped : "";
        }
        st.evidence = pSel.value === "read-only" ? "partial" : "advisory";
        showToast("권한 변경: " + permLabel(pSel.value));
        renderAll();
      });

      // Subtle Status Pill
      var pillInfo = st.permSource === "derived"
        ? { cls: "derived", txt: "파생" }
        : effectiveLvl === "full"
          ? { cls: "bypass", txt: "바이패스" }
          : effectiveLvl
            ? { cls: "applied", txt: "적용됨" }
            : { cls: "", txt: "기본값" };
      permRow.appendChild(el("span", "rm-perm-pill " + pillInfo.cls, pillInfo.txt));

      // Quiet Advanced Disclosure Toggle
      if (cfg.modes.length) {
        var advBtn = permRow.appendChild(btn("rm-adv-btn"));
        advBtn.setAttribute("aria-expanded", String(!!st.advOpen));
        advBtn.appendChild(el("span", null, "고급"));
        advBtn.appendChild(el("span", "rm-ar", "▾"));
        advBtn.addEventListener("click", function () {
          st.advOpen = !st.advOpen;
          renderAll();
        });
      }

      if (st.advOpen && cfg.modes.length) {
        var ownedMode = st.permSupported && st.permSource === "explicit" && st.permLevel ? (cfg.map[st.permLevel] || "") : "";
        var advTray = permCard.appendChild(el("div", "rm-perm-adv"));
        var advHd = advTray.appendChild(el("div", "rm-perm-adv-hd"));
        advHd.appendChild(el("span", null, "네이티브 모드 · " + hm.label + " · 근거: " + evidenceLabel(st.evidence)));
        advHd.appendChild(el("span", "rm-own-badge", ownedMode ? "권한 수준이 결정" : "직접 선택 가능"));

        var cap = advTray.appendChild(el("div", "rm-cap"));
        cfg.modes.forEach(function (m) {
          var isDng = m === "bypassPermissions" || m === "danger-full-access" || m === "bypass";
          var mb = cap.appendChild(btn(isDng ? "dng" : "", m));
          var curNative = ownedMode || st.nativeMode;
          mb.setAttribute("aria-checked", String(m === curNative));
          mb.disabled = !!ownedMode;
          mb.addEventListener("click", function () {
            if (mb.disabled) return;
            st.nativeMode = m;
            st.activeMode = st.processRunning ? m : "";
            showToast("네이티브 모드: " + m);
            renderAll();
          });
        });
      }
    }

    // 4. Compressed Single-Line Toggle Rows with [?] Hover Tooltips
    if (isLead) {
      var togCard = col.appendChild(el("div", "rm-card rm-tog-card"));

      if (st.dcSupported) {
        togCard.appendChild(buildToggleBlock({
          title: "대시보드 제어 MCP",
          tip: "이 리드 세션이 ws/daemon.* 대시보드 제어 도구를 호출하도록 허용합니다. 변경 작업은 원클릭 승인이 필요합니다.",
          checked: !!st.dcEnabled,
          pending: !!st.dcPending,
          pendingText: st.dcEnabled ? "재시작 후 도구 활성화" : "재시작 후 목록에서 제거",
          processRunning: st.processRunning,
          onToggle: function () {
            st.dcEnabled = !st.dcEnabled;
            st.dcPending = st.processRunning;
            renderAll();
          },
          onStopNow: function () {
            st.processRunning = false;
            st.dcPending = false;
            st.convPending = false;
            showToast("세션을 중지했습니다.");
            renderAll();
          }
        }));
      }

      togCard.appendChild(buildToggleBlock({
        title: "전체 대화 기록 접근",
        tip: "이전 세션의 대화 기록을 검색·조회하는 conv.* MCP 도구를 이 세션에 노출합니다.",
        checked: !!st.convEnabled,
        pending: !!st.convPending,
        pendingText: "스키마 반영을 위해 중지 필요",
        processRunning: st.processRunning,
        onToggle: function () {
          st.convEnabled = !st.convEnabled;
          st.convPending = st.processRunning;
          renderAll();
        },
        onStopNow: function () {
          st.processRunning = false;
          st.dcPending = false;
          st.convPending = false;
          showToast("세션을 중지했습니다.");
          renderAll();
        }
      }));
    }

    return col;
  }

  function buildToggleBlock(opts) {
    var blk = el("div", "rm-tog-blk");
    var row = blk.appendChild(el("div", "rm-tog-row"));
    var left = row.appendChild(el("div", "rm-tog-left"));
    left.appendChild(el("span", "rm-tog-title", opts.title));
    left.appendChild(createHelpTip(opts.tip, false));

    var sw = row.appendChild(btn("rm-sw"));
    sw.setAttribute("role", "switch");
    sw.setAttribute("aria-checked", String(!!opts.checked));
    sw.setAttribute("aria-label", opts.title);
    sw.appendChild(el("span", "rm-sw-state", opts.checked ? "켬" : "끔"));
    sw.appendChild(el("i"));
    sw.addEventListener("click", opts.onToggle);

    if (opts.pending) {
      var pend = blk.appendChild(el("div", "rm-pend-strip"));
      pend.appendChild(el("span", "rm-pend-badge", "재시작 필요"));
      pend.appendChild(el("span", "rm-pend-msg", opts.pendingText));
      var stopNow = pend.appendChild(btn("rm-pend-stop", "지금 중지"));
      stopNow.disabled = !opts.processRunning;
      stopNow.addEventListener("click", opts.onStopNow);
    }
    return blk;
  }

  function renderRedesignPopover(st, viewMode) {
    var pop = el("div", "rm-pop " + (viewMode === "mobile" ? "is-mobile" : "is-wide"));
    pop.appendChild(renderLeftColumn(st));
    pop.appendChild(renderRightColumn(st));
    return pop;
  }

  /* ===== BEFORE: Production Single-Column Reference ===== */
  function renderBeforePopover(st) {
    var pop = el("div", "rm-before");
    var list = pop.appendChild(el("div", "bf-list"));

    var items = [
      { ic: "pencil", t: "이름 바꾸기 (대시보드 표시용)" },
      { ic: "copy", t: "메일함 주소 복사" },
      { ic: "pin", t: st.starred ? "즐겨찾기 해제" : "즐겨찾기에 추가" },
      { ic: "", t: "다른 세션 아래로 이동", chev: true }
    ];
    if (st.isChild) items.push({ ic: "back", t: "상위 세션에서 분리" });
    if (st.revive) items.push({ ic: "", t: "다시 열기" });

    items.forEach(function (it) {
      var r = list.appendChild(el("div", "bf-rmi"));
      r.appendChild(it.ic ? icon(it.ic) : el("span", "i"));
      r.appendChild(el("span", null, it.t));
      if (it.chev) r.appendChild(icon("chev", "bf-go"));
    });

    var sess = pop.appendChild(el("div", "bf-sess"));
    sess.appendChild(el("div", "bf-hd", "대시보드가 실행하는 세션"));

    var pms = sess.appendChild(el("div", "bf-pmstate"));
    pms.appendChild(el("span", "bf-pmk", "의도"));
    pms.appendChild(el("span", null, permLabel(st.permLevel || st.derivedLevel) + (st.permSource === "explicit" ? " · 명시적 선택" : " · 추정")));
    pms.appendChild(el("span", "bf-pmk", "네이티브"));
    pms.appendChild(el("span", null, st.harness + " " + st.nativeMode));
    pms.appendChild(el("span", "bf-pmk", "근거"));
    pms.appendChild(el("span", null, evidenceLabel(st.evidence)));

    if (!st.isChild && st.dcSupported) {
      var dc = sess.appendChild(el("div", "bf-dc"));
      var dchd = dc.appendChild(el("div", "bf-dchd"));
      dchd.appendChild(el("span", null, "대시보드 제어 MCP"));
      var swm = dchd.appendChild(el("span", "bf-sw-mock"));
      swm.appendChild(el("i"));
      swm.appendChild(el("span", null, st.dcEnabled ? "켬" : "끔"));
      dc.appendChild(el("p", "bf-desc", "이 리드 세션이 ws/daemon.* 대시보드 제어 도구를 호출하도록 허용합니다(변경 작업은 여전히 원클릭 승인이 필요합니다)."));
    }

    var opts = sess.appendChild(el("div", "bf-opts"));
    var r1 = opts.appendChild(el("div", "bf-row"));
    r1.appendChild(el("label", null, "모델"));
    r1.appendChild(el("span", "bf-sel", st.model || "기본값"));
    var r2 = opts.appendChild(el("div", "bf-row"));
    r2.appendChild(el("label", null, "권한 모드"));
    r2.appendChild(el("span", "bf-sel", st.nativeMode));
    var r3 = opts.appendChild(el("div", "bf-row"));
    r3.appendChild(el("label", null, "노력 수준"));
    r3.appendChild(el("span", "bf-sel", st.effort || "기본값"));

    if (!st.isChild) {
      var conv = sess.appendChild(el("div", "bf-conv"));
      var swc = conv.appendChild(el("span", "bf-sw-mock"));
      swc.appendChild(el("i"));
      swc.appendChild(el("span", null, "전체 대화 기록 접근 권한"));
      swc.style.fontWeight = "600";
      conv.appendChild(el("p", "bf-desc", "이전 세션의 대화 기록을 검색·조회하는 conv.* MCP 도구를 이 세션에 노출합니다."));

      var hs = sess.appendChild(el("div", "bf-hs"));
      hs.appendChild(el("span", null, "▸ 하네스 전환"));
      hs.appendChild(el("span", "bf-cur", st.harness));
    }

    var acts = sess.appendChild(el("div", "bf-acts"));
    var bfActs = [
      { ic: st.processRunning && st.safeStop ? "moon" : "stop", cls: st.processRunning && !st.safeStop ? " danger" : "", t: "중지", sub: "프로세스를 끝냅니다. 다음 메시지나 메일이 오면 다시 시작합니다." }
    ];
    if (st.mcpBroken) {
      bfActs.push({ ic: "reload", cls: "", t: "재시작", sub: "MCP 끊김: " + st.mcpBroken + ". 새 프로세스에서 대화를 이어갑니다." });
    }
    if (!st.isChild) {
      bfActs.push({ ic: st.hidden ? "archive-restore" : "archive", cls: "", t: st.hidden ? "보관 해제" : "보관", sub: "레일에서 숨깁니다. · 길게 눌러 실행" });
    }
    bfActs.push({ ic: "power", cls: " danger", t: "삭제", sub: "대화와 프로세스를 종료합니다. · 길게 눌러 실행" });
    bfActs.forEach(function (a) {
      var row = acts.appendChild(el("div", "bf-act" + a.cls));
      row.appendChild(icon(a.ic));
      var b = row.appendChild(el("div"));
      b.appendChild(el("div", null, a.t));
      b.appendChild(el("div", "bf-act-sub", a.sub));
    });

    return pop;
  }

  var toastTimer = 0;
  function showToast(msg) {
    var t = document.getElementById("mk-toast");
    if (!t) return;
    t.textContent = msg;
    t.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () { t.hidden = true; }, 2200);
  }

  function renderRailSim() {
    var box = document.getElementById("mk-rail-sim");
    if (!box) return;
    box.textContent = "";

    var ws = box.appendChild(el("div", "mk-rail-ws"));
    ws.appendChild(icon("repo"));
    ws.appendChild(el("span", null, "devenv"));

    var wt = box.appendChild(el("div", "mk-rail-wt"));
    wt.appendChild(icon("branch"));
    wt.appendChild(el("span", null, "develop"));

    var rows = [
      { key: "active_lead", name: "ws-dashboard-redesign", h: "C", time: "2m", cur: currentStateKey === "active_lead" },
      { key: "harness_selected", name: "frontend-ts-migration", h: "C", time: "14m", cur: currentStateKey === "harness_selected" },
      { key: "warning_pending", name: "hotfix-daemon-ipc", h: "C", warn: true, time: "방금", cur: currentStateKey === "warning_pending" },
      { key: "child_and_ended", name: subVariantChild ? "sub-review-pass" : "archived-legacy-lead", h: subVariantChild ? "X" : "A", child: subVariantChild, ended: true, time: "1h", cur: currentStateKey === "child_and_ended" }
    ];

    rows.forEach(function (r) {
      var row = box.appendChild(el("div", "mk-rs" + (r.cur ? " cur" : "") + (r.child ? " child" : "") + (r.ended ? " archived" : "")));
      row.appendChild(el("span", "mk-hi" + (r.warn ? " warn" : "") + (r.ended ? " ended" : ""), r.h));
      row.appendChild(el("span", "mk-rid", r.name));
      row.appendChild(el("span", "mk-rtime", r.time));
      row.addEventListener("click", function () {
        selectState(r.key);
      });
    });

    var tip = box.appendChild(el("div", "mk-rail-tip"));
    tip.appendChild(el("b", null, "v2 인터랙션 가이드"));
    tip.appendChild(el("span", null, "• 우측 상단 하네스 필을 눌러 바로 전환 대상을 고를 수 있습니다."));
    tip.appendChild(el("span", null, "• [?] 아이콘에 마우스를 올리거나 클릭하면 설명 툴팁이 뜹니다."));
    tip.appendChild(el("span", null, "• 위험 중지·보관·닫기는 1.5초 길게 누르면 실행됩니다."));

    if (currentStateKey === "child_and_ended") {
      var subToggle = box.appendChild(btn("mk-rail-subbtn", subVariantChild ? "보관됨/종료 리드 상태로 전환" : "하위 에이전트 상태로 돌아가기"));
      subToggle.addEventListener("click", function () {
        toggleChildOrArchived();
      });
    }
  }

  function toggleChildOrArchived() {
    subVariantChild = !subVariantChild;
    liveState = cloneState(STATE_PRESETS.child_and_ended);
    if (!subVariantChild) {
      liveState.isChild = false;
      liveState.sessionName = "archived-legacy-lead";
      liveState.harness = "agy";
      liveState.model = "gemini-4-neon";
      liveState.effort = "high";
      liveState.nativeMode = "bypass";
      liveState.activeMode = "";
      liveState.permSupported = true;
      liveState.permLevel = "full";
      liveState.dcSupported = true;
      liveState.dcEnabled = false;
      liveState.hidden = true;
      liveState.processRunning = false;
      liveState.revive = "reopen";
    }
    renderAll();
  }

  function renderPreview() {
    var stageGrid = document.getElementById("mk-stage-grid");
    var railSim = document.getElementById("mk-rail-sim");
    var previewCol = document.getElementById("mk-preview-col");
    if (!stageGrid || !previewCol) return;

    previewCol.textContent = "";
    var isCompare = currentView === "compare";
    stageGrid.classList.toggle("compare", isCompare);
    railSim.hidden = isCompare;

    if (isCompare) {
      var beforeCard = previewCol.appendChild(el("div", "mk-col-card"));
      var bfHd = beforeCard.appendChild(el("div", "mk-col-hd"));
      bfHd.appendChild(el("span", "mk-pill", "Before"));
      bfHd.appendChild(el("span", null, "기존 단일 열 (330px · 긴 설명 문단 + 접힌 하네스 전환)"));
      if (currentStateKey === "child_and_ended") {
        var cmpToggle = bfHd.appendChild(btn("mk-pill-btn", subVariantChild ? "보관됨 상태로 전환" : "하위 에이전트로 전환"));
        cmpToggle.addEventListener("click", toggleChildOrArchived);
      }
      beforeCard.appendChild(renderBeforePopover(liveState));

      var afterWideCard = previewCol.appendChild(el("div", "mk-col-card"));
      var afHd = afterWideCard.appendChild(el("div", "mk-col-hd"));
      afHd.appendChild(el("span", "mk-pill new", "After · v2 넓은 뷰"));
      afHd.appendChild(el("span", null, "2컬럼 액션/셋업 분리 (644px · 히어로 하네스 전환 + [?] 툴팁 압축)"));
      afterWideCard.appendChild(renderRedesignPopover(liveState, "wide"));
      return;
    }

    var card = previewCol.appendChild(el("div", "mk-col-card"));
    var hd = card.appendChild(el("div", "mk-col-hd"));
    hd.appendChild(el("span", "mk-pill new", currentView === "wide" ? "넓은 뷰 · 2컬럼 (644px)" : "모바일 뷰 · 1컬럼 (356px)"));
    hd.appendChild(el("span", null, STATE_PRESETS[currentStateKey].tabLabel));
    if (currentStateKey === "child_and_ended") {
      var hdToggle = hd.appendChild(btn("mk-pill-btn", subVariantChild ? "보관됨 상태로 전환" : "하위 에이전트로 전환"));
      hdToggle.addEventListener("click", toggleChildOrArchived);
    }
    card.appendChild(renderRedesignPopover(liveState, currentView));
  }

  function selectState(key) {
    currentStateKey = key;
    subVariantChild = true;
    renaming = false;
    copiedFlash = false;
    liveState = cloneState(STATE_PRESETS[key]);
    renderTabs();
    renderAll();
  }

  function renderTabs() {
    document.querySelectorAll("[data-view]").forEach(function (b) {
      b.setAttribute("aria-selected", String(b.getAttribute("data-view") === currentView));
    });
    document.querySelectorAll("[data-state]").forEach(function (b) {
      b.setAttribute("aria-selected", String(b.getAttribute("data-state") === currentStateKey));
    });
  }

  function renderAll() {
    renderRailSim();
    renderPreview();
  }

  document.addEventListener("click", function () {
    document.querySelectorAll(".rm-tip-wrap.is-open").forEach(function (w) {
      w.classList.remove("is-open");
    });
  });

  document.addEventListener("DOMContentLoaded", function () {
    document.querySelectorAll("[data-view]").forEach(function (b) {
      b.addEventListener("click", function () {
        currentView = b.getAttribute("data-view");
        renderTabs();
        renderAll();
      });
    });
    document.querySelectorAll("[data-state]").forEach(function (b) {
      b.addEventListener("click", function () {
        selectState(b.getAttribute("data-state"));
      });
    });
    renderTabs();
    renderAll();
  });
})();
