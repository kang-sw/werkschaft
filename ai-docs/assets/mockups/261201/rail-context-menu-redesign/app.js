(function () {
  "use strict";

  var PERM_LEVELS = [
    { key: "", label: "기본(기존 동작)" },
    { key: "read-only", label: "읽기 전용" },
    { key: "workdir-write", label: "작업 폴더 쓰기" },
    { key: "full", label: "전체", full: true }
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
    }
  };

  var STATE_PRESETS = {
    active_lead: {
      id: "active_lead",
      tabLabel: "기본 호스트 리드",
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
      hsOpen: false,
      hsTarget: "",
      hsModel: "",
      hsEffort: "",
      revive: ""
    },
    warning_pending: {
      id: "warning_pending",
      tabLabel: "전체 권한 · 재시작 대기 · MCP 끊김",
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
      hsOpen: false,
      hsTarget: "",
      hsModel: "",
      hsEffort: "",
      revive: ""
    },
    derived_switch: {
      id: "derived_switch",
      tabLabel: "추정 권한 · 하네스 전환 · 하위 이동",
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
      advOpen: true,
      hsOpen: true,
      hsTarget: "codex",
      hsModel: "gpt-5.4",
      hsEffort: "high",
      revive: ""
    },
    child_and_ended: {
      id: "child_and_ended",
      tabLabel: "하위 에이전트 · 보관/종료",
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
      hidden: true,
      isChild: true,
      starred: false,
      canMoveUnder: false,
      moveTargets: [],
      moveOpen: false,
      advOpen: false,
      hsOpen: false,
      hsTarget: "",
      hsModel: "",
      hsEffort: "",
      revive: "reopen"
    }
  };

  var currentOption = "a";
  var currentStateKey = "active_lead";
  var subVariantChild = true; // inside child_and_ended, allow toggling child vs archived-ended lead
  var liveState = cloneState(STATE_PRESETS.active_lead);

  function cloneState(src) {
    return JSON.parse(JSON.stringify(src));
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

    button.addEventListener("pointerleave", reset);
    button.addEventListener("pointercancel", reset);
    button.addEventListener("blur", reset);
    button.addEventListener("click", function () {
      if (!shouldHold() && !active && !button.disabled) onConfirm(false);
    });
  }

  function buildSelectField(labelText, value, options, disabled, onChange) {
    var field = el("div", "rm-field");
    var lbl = field.appendChild(el("div", "rm-flbl"));
    lbl.appendChild(el("span", null, labelText));
    var wrap = field.appendChild(el("div", "rm-sel-wrap"));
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
    return found ? found.label : "기본(기존 동작)";
  }

  function evidenceLabel(ev) {
    if (ev === "partial") return { cls: "partial", txt: "부분" };
    if (ev === "advisory") return { cls: "advisory", txt: "권고" };
    if (ev === "mismatch") return { cls: "mismatch", txt: "불일치" };
    return { cls: "pending", txt: "관측 대기" };
  }

  function renderGenericMenuA(st) {
    var list = el("div", "rm-list");

    var bRen = list.appendChild(btn("rm-item"));
    bRen.appendChild(icon("pencil"));
    bRen.appendChild(el("span", "rm-t", "이름 바꾸기 (대시보드 표시용)"));
    bRen.addEventListener("click", function () { showToast("이름 바꾸기 입력창 열림 (미리보기)"); });

    var bCopy = list.appendChild(btn("rm-item"));
    bCopy.appendChild(icon("copy"));
    bCopy.appendChild(el("span", "rm-t", "메일함 주소 복사"));
    bCopy.addEventListener("click", function () { showToast("복사됨: " + st.replyId + "@worktree"); });

    var bStar = list.appendChild(btn("rm-item"));
    bStar.setAttribute("data-star", String(!!st.starred));
    bStar.appendChild(icon("pin", "rm-star"));
    bStar.appendChild(el("span", "rm-t", st.starred ? "즐겨찾기 해제" : "즐겨찾기에 추가"));
    bStar.addEventListener("click", function () {
      st.starred = !st.starred;
      renderAll();
    });

    if (st.processRunning || !st.revive) {
      var bUnder = list.appendChild(btn("rm-item"));
      bUnder.appendChild(el("span", "i"));
      bUnder.appendChild(el("span", "rm-t", "다른 세션 아래로 이동"));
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
        var sub = list.appendChild(el("div", "rm-sub"));
        st.moveTargets.forEach(function (t) {
          var sb = sub.appendChild(btn("rm-item"));
          sb.appendChild(el("span", "rm-t", t.name));
          sb.appendChild(el("span", "rm-sub-id", t.id));
          sb.addEventListener("click", function () {
            showToast(t.name + " 아래로 이동");
          });
        });
      }
    }

    if (st.isChild) {
      var bDet = list.appendChild(btn("rm-item"));
      bDet.appendChild(icon("back"));
      bDet.appendChild(el("span", "rm-t", "상위 세션에서 분리"));
      bDet.addEventListener("click", function () { showToast("상위 세션에서 분리됨"); });
    }

    if (st.revive) {
      var bRev = list.appendChild(btn("rm-item rm-revive"));
      bRev.appendChild(icon("reload"));
      bRev.appendChild(el("span", "rm-t", st.revive === "takeover" ? "이어받기" : "다시 열기"));
      bRev.addEventListener("click", function () { showToast("세션을 다시 엽니다"); });
    }

    return list;
  }

  function renderGenericMenuB(st) {
    var box = el("div", "rm-list");

    var qhd = box.appendChild(el("div", "rm-qhd"));
    var meta = qhd.appendChild(el("div", "rm-qhd-meta"));
    meta.appendChild(el("div", "rm-qhd-name", st.sessionName));
    var sub = meta.appendChild(el("div", "rm-qhd-sub"));
    sub.appendChild(el("span", null, st.harness));
    sub.appendChild(el("span", null, "·"));
    sub.appendChild(el("span", null, st.replyId));

    var qacts = qhd.appendChild(el("div", "rm-qacts"));

    var bRen = qacts.appendChild(btn("rm-qbtn"));
    bRen.title = "이름 바꾸기 (대시보드 표시용)";
    bRen.setAttribute("aria-label", "이름 바꾸기 (대시보드 표시용)");
    bRen.appendChild(icon("pencil"));
    bRen.addEventListener("click", function () { showToast("이름 바꾸기 입력창 열림 (미리보기)"); });

    var bCopy = qacts.appendChild(btn("rm-qbtn"));
    bCopy.title = "메일함 주소 복사";
    bCopy.setAttribute("aria-label", "메일함 주소 복사");
    bCopy.appendChild(icon("copy"));
    bCopy.addEventListener("click", function () {
      bCopy.classList.add("copied");
      showToast("복사됨: " + st.replyId + "@worktree");
      setTimeout(function () { bCopy.classList.remove("copied"); }, 900);
    });

    var bStar = qacts.appendChild(btn("rm-qbtn"));
    bStar.setAttribute("data-star", String(!!st.starred));
    bStar.title = st.starred ? "즐겨찾기 해제" : "즐겨찾기에 추가";
    bStar.setAttribute("aria-label", bStar.title);
    bStar.appendChild(icon("pin", "rm-star"));
    bStar.addEventListener("click", function () {
      st.starred = !st.starred;
      renderAll();
    });

    var needHier = st.canMoveUnder || st.isChild || st.revive;
    if (needHier) {
      var hier = box.appendChild(el("div", "rm-hier"));
      if (st.processRunning || !st.revive) {
        var bUnder = hier.appendChild(btn("rm-item"));
        bUnder.appendChild(el("span", "rm-t", "다른 세션 아래로 이동"));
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
          var subList = hier.appendChild(el("div", "rm-sub"));
          subList.style.marginLeft = "4px";
          st.moveTargets.forEach(function (t) {
            var sb = subList.appendChild(btn("rm-item"));
            sb.appendChild(el("span", "rm-t", t.name));
            sb.appendChild(el("span", "rm-sub-id", t.id));
            sb.addEventListener("click", function () { showToast(t.name + " 아래로 이동"); });
          });
        }
      }

      if (st.isChild) {
        var bDet = hier.appendChild(btn("rm-item"));
        bDet.appendChild(icon("back"));
        bDet.appendChild(el("span", "rm-t", "상위 세션에서 분리"));
        bDet.addEventListener("click", function () { showToast("상위 세션에서 분리됨"); });
      }

      if (st.revive) {
        var bRev = hier.appendChild(btn("rm-item rm-revive"));
        bRev.appendChild(icon("reload"));
        bRev.appendChild(el("span", "rm-t", st.revive === "takeover" ? "이어받기" : "다시 열기"));
        bRev.addEventListener("click", function () { showToast("세션을 다시 엽니다"); });
      }
    }

    return box;
  }

  function renderHostedSession(st, optMode) {
    var sess = el("div", "rm-sess");
    var cfg = NATIVE_MAP[st.harness] || NATIVE_MAP.claude;
    var isLead = !st.isChild;

    var shd = sess.appendChild(el("div", "rm-shd"));
    shd.appendChild(el("span", "rm-shd-title", "대시보드가 실행하는 세션"));
    var hPill = shd.appendChild(el("span", "rm-hpill" + (st.isChild ? " child" : ""), st.isChild ? "하위 에이전트 · 읽기 전용" : st.harness));
    void hPill;

    // 1. Model & Effort side-by-side (matching New Session 5fr / 4fr)
    var modEff = sess.appendChild(el("div", "rm-mod-eff"));
    modEff.appendChild(buildSelectField("모델", st.model, cfg.models, st.isChild, function (v) {
      st.model = v;
      renderAll();
    }));
    modEff.appendChild(buildSelectField("노력 수준", st.effort, cfg.efforts, st.isChild, function (v) {
      st.effort = v;
      renderAll();
    }));

    // 2. Permission Well
    var permWell = sess.appendChild(el("div", "rm-well"));
    var pSum = permWell.appendChild(el("div", "rm-perm-sum"));
    var pTop = pSum.appendChild(el("div", "rm-perm-top"));
    var shownIntent = st.permLevel || (st.permSource === "derived" && st.derivedLevel ? st.derivedLevel : "");
    var intentEl = pTop.appendChild(el("span", "rm-perm-intent" + (shownIntent === "full" ? " danger" : ""), permLabel(shownIntent)));
    void intentEl;
    pTop.appendChild(el("span", "rm-perm-src", st.permSource === "explicit" ? "· 명시적 선택" : "· 기존 설정에서 추정"));
    var ev = evidenceLabel(st.evidence);
    pTop.appendChild(el("span", "rm-qpill " + ev.cls, ev.txt));

    var pNat = pSum.appendChild(el("div", "rm-perm-native"));
    pNat.appendChild(el("span", null, "네이티브"));
    var natShown = st.activeMode || st.nativeMode;
    pNat.appendChild(el("span", null, st.harness === "claude" ? "Claude" : st.harness));
    pNat.appendChild(el("code", "rm-code", natShown));
    pNat.appendChild(el("span", null, st.processRunning ? "· 하네스가 보고함" : "· 요청됨, 보고 대기"));

    if (isLead && st.permSupported) {
      var capLbl = permWell.appendChild(el("div", "rm-cap-lbl"));
      capLbl.appendChild(el("span", null, "권한 수준"));

      var cap = permWell.appendChild(el("div", "rm-cap"));
      cap.setAttribute("role", "radiogroup");
      cap.setAttribute("aria-label", "권한 수준");
      var explicitLevel = st.permSource === "explicit" ? st.permLevel : "";
      PERM_LEVELS.forEach(function (lvl) {
        var b = cap.appendChild(btn(lvl.full ? "full" : ""));
        var isDerived = st.permSource === "derived" && st.derivedLevel === lvl.key;
        if (isDerived) b.classList.add("derived");
        b.setAttribute("role", "radio");
        b.setAttribute("aria-checked", String(explicitLevel === lvl.key));
        b.textContent = lvl.label;
        if (isDerived) b.appendChild(el("span", "rm-tag-derived", "추정"));
        b.addEventListener("click", function () {
          st.permSource = "explicit";
          st.permLevel = lvl.key;
          st.derivedLevel = "";
          var mapped = cfg.map[lvl.key];
          if (mapped) {
            st.nativeMode = mapped;
            st.activeMode = st.processRunning ? mapped : "";
          }
          st.evidence = lvl.key === "read-only" ? "partial" : "advisory";
          renderAll();
        });
      });

      var fineTxt = st.permSource === "explicit" && st.permLevel
        ? "낮추기는 저장되어 재시작해도 유지됩니다. 올리기는 사용자만 할 수 있습니다."
        : "아직 고른 수준이 없습니다. 고르면 명시적 선택이 됩니다.";
      permWell.appendChild(el("p", "rm-fine", fineTxt));
    }

    // Advanced Native Mode disclosure
    if (cfg.modes.length) {
      var ownedMode = isLead && st.permSupported && st.permSource === "explicit" && st.permLevel ? (cfg.map[st.permLevel] || "") : "";
      var adv = permWell.appendChild(el("details", "rm-adv"));
      adv.open = !!st.advOpen;
      adv.addEventListener("toggle", function () { st.advOpen = adv.open; });
      var advSum = adv.appendChild(el("summary"));
      advSum.appendChild(el("span", "rm-ar", "▸"));
      advSum.appendChild(el("span", null, "고급: 네이티브 권한 모드"));
      if (ownedMode) advSum.appendChild(el("span", "rm-own", "권한 수준이 결정"));

      var advBody = adv.appendChild(el("div", "rm-adv-body"));
      var advCap = advBody.appendChild(el("div", "rm-cap"));
      cfg.modes.forEach(function (m) {
        var mb = advCap.appendChild(btn(m === "bypassPermissions" || m === "danger-full-access" ? "dng" : "", m));
        var curNative = ownedMode || st.nativeMode;
        mb.setAttribute("aria-checked", String(m === curNative));
        mb.disabled = !!ownedMode || st.isChild;
        mb.addEventListener("click", function () {
          if (mb.disabled) return;
          st.nativeMode = m;
          st.activeMode = st.processRunning ? m : "";
          renderAll();
        });
      });
      if (ownedMode) {
        advBody.appendChild(el("p", "rm-fine", "권한 수준(" + permLabel(st.permLevel) + ")에서 정해집니다. 바꾸려면 위에서 수준을 고르세요."));
      }
    }

    // 3. Lead Runtime Switches + Harness Switch Well
    if (isLead) {
      var optWell = sess.appendChild(el("div", "rm-well"));

      if (st.dcSupported) {
        var dcBlk = optWell.appendChild(el("div", "rm-sw-blk"));
        var dcBtn = dcBlk.appendChild(btn("rm-sw"));
        dcBtn.setAttribute("role", "switch");
        dcBtn.setAttribute("aria-checked", String(!!st.dcEnabled));
        dcBtn.appendChild(el("span", "rm-sw-title", "대시보드 제어 MCP"));
        var dcRight = dcBtn.appendChild(el("span", "rm-sw-right"));
        dcRight.appendChild(el("span", "rm-sw-state", st.dcEnabled ? "켬" : "끔"));
        dcRight.appendChild(el("i"));
        dcBtn.addEventListener("click", function () {
          st.dcEnabled = !st.dcEnabled;
          st.dcPending = st.processRunning;
          renderAll();
        });
        if (optMode === "a" || st.dcPending) {
          dcBlk.appendChild(el("p", "rm-sw-desc", "이 리드 세션이 ws/daemon.* 대시보드 제어 도구를 호출하도록 허용합니다(변경 작업은 여전히 원클릭 승인이 필요합니다)."));
        } else {
          dcBtn.title = "이 리드 세션이 ws/daemon.* 대시보드 제어 도구를 호출하도록 허용합니다(변경 작업은 여전히 원클릭 승인이 필요합니다).";
        }
        if (st.dcPending) {
          var dcPend = dcBlk.appendChild(el("div", "rm-pend"));
          dcPend.appendChild(el("span", "rm-pend-badge", "재시작 필요"));
          dcPend.appendChild(el("span", "rm-pend-txt", st.dcEnabled
            ? "세션을 중지하고 다시 시작할 때까지 도구는 비활성 상태로 유지됩니다."
            : "접근은 즉시 차단됩니다. 세션 도구 목록에서 제거하려면 재시작하세요."));
          var dcStop = dcPend.appendChild(btn("rm-pend-stop", "지금 중지"));
          dcStop.disabled = !st.processRunning;
          dcStop.addEventListener("click", function () {
            st.processRunning = false;
            st.dcPending = false;
            st.convPending = false;
            showToast("프로세스 중지됨");
            renderAll();
          });
        }
        optWell.appendChild(el("div", "rm-well-sep"));
      }

      // Conversation History Access Switch
      var convBlk = optWell.appendChild(el("div", "rm-sw-blk"));
      var convBtn = convBlk.appendChild(btn("rm-sw"));
      convBtn.setAttribute("role", "switch");
      convBtn.setAttribute("aria-checked", String(!!st.convEnabled));
      convBtn.appendChild(el("span", "rm-sw-title", "전체 대화 기록 접근 권한"));
      var convRight = convBtn.appendChild(el("span", "rm-sw-right"));
      convRight.appendChild(el("span", "rm-sw-state", st.convEnabled ? "켬" : "끔"));
      convRight.appendChild(el("i"));
      convBtn.addEventListener("click", function () {
        st.convEnabled = !st.convEnabled;
        st.convPending = st.processRunning;
        renderAll();
      });
      if (optMode === "a" || st.convPending) {
        convBlk.appendChild(el("p", "rm-sw-desc", "이전 세션의 대화 기록을 검색·조회하는 conv.* MCP 도구를 이 세션에 노출합니다."));
      } else {
        convBtn.title = "이전 세션의 대화 기록을 검색·조회하는 conv.* MCP 도구를 이 세션에 노출합니다.";
      }
      if (st.convPending) {
        var cPend = convBlk.appendChild(el("div", "rm-pend"));
        cPend.appendChild(el("span", "rm-pend-badge", "재시작 필요"));
        cPend.appendChild(el("span", "rm-pend-txt", "스키마 반영을 위해 중지 후 재시작 필요"));
        var cStop = cPend.appendChild(btn("rm-pend-stop", "지금 중지"));
        cStop.disabled = !st.processRunning;
        cStop.addEventListener("click", function () {
          st.processRunning = false;
          st.convPending = false;
          st.dcPending = false;
          showToast("프로세스 중지됨");
          renderAll();
        });
      }

      optWell.appendChild(el("div", "rm-well-sep"));

      // Harness Switch Disclosure
      var hs = optWell.appendChild(el("details", "rm-adv"));
      hs.open = !!st.hsOpen;
      hs.addEventListener("toggle", function () { st.hsOpen = hs.open; });
      var hsSum = hs.appendChild(el("summary"));
      hsSum.appendChild(el("span", "rm-ar", "▸"));
      hsSum.appendChild(el("span", null, "하네스 전환"));
      hsSum.appendChild(el("span", "rm-own", st.harness));

      var hsBody = hs.appendChild(el("div", "rm-hs-body"));
      hsBody.appendChild(el("p", "rm-sw-desc", "체크포인트 핸드오프로 다른 하네스에서 새 세션을 시작합니다. 세션 ID, 대화 기록, 보드 상태는 유지됩니다."));

      var targets = ["claude", "codex", "agy"].filter(function (h) { return h !== st.harness; });
      var tRow = hsBody.appendChild(el("div", "rm-hs-row"));
      tRow.appendChild(el("label", null, "대상 하네스"));
      var tWrap = tRow.appendChild(el("div", "rm-sel-wrap"));
      var tSel = tWrap.appendChild(el("select", "rm-sel"));
      tSel.appendChild(el("option", null, "대상 하네스 선택…")).value = "";
      targets.forEach(function (t) { tSel.appendChild(el("option", null, t)).value = t; });
      tSel.value = st.hsTarget || "";
      tWrap.appendChild(icon("chev", "rm-sel-chev"));
      tSel.addEventListener("change", function () {
        st.hsTarget = tSel.value;
        st.hsModel = "";
        st.hsEffort = "";
        renderAll();
      });

      if (st.hsTarget && NATIVE_MAP[st.hsTarget]) {
        var tCfg = NATIVE_MAP[st.hsTarget];
        var mRow = hsBody.appendChild(el("div", "rm-hs-row"));
        mRow.appendChild(el("label", null, "모델"));
        var mWrap = mRow.appendChild(el("div", "rm-sel-wrap"));
        var mSel = mWrap.appendChild(el("select", "rm-sel"));
        mSel.appendChild(el("option", null, "기본값")).value = "";
        tCfg.models.forEach(function (m) { mSel.appendChild(el("option", null, m)).value = m; });
        mSel.value = st.hsModel || "";
        mWrap.appendChild(icon("chev", "rm-sel-chev"));
        mSel.addEventListener("change", function () { st.hsModel = mSel.value; });

        var eRow = hsBody.appendChild(el("div", "rm-hs-row"));
        eRow.appendChild(el("label", null, "노력 수준"));
        var eWrap = eRow.appendChild(el("div", "rm-sel-wrap"));
        var eSel = eWrap.appendChild(el("select", "rm-sel"));
        eSel.appendChild(el("option", null, "기본값")).value = "";
        tCfg.efforts.forEach(function (ef) { eSel.appendChild(el("option", null, ef)).value = ef; });
        eSel.value = st.hsEffort || "";
        eWrap.appendChild(icon("chev", "rm-sel-chev"));
        eSel.addEventListener("change", function () { st.hsEffort = eSel.value; });
      }

      var hsAct = hsBody.appendChild(el("div", "rm-hs-act"));
      var hsGo = hsAct.appendChild(btn("rm-pbtn", "하네스 전환"));
      hsGo.disabled = !st.hsTarget;
      hsGo.addEventListener("click", function () {
        st.harness = st.hsTarget;
        st.model = st.hsModel || NATIVE_MAP[st.harness].models[0];
        st.effort = st.hsEffort || NATIVE_MAP[st.harness].efforts[0];
        st.hsTarget = "";
        st.hsOpen = false;
        showToast("하네스를 " + st.harness + "(으)로 전환했습니다.");
        renderAll();
      });
    }

    sess.appendChild(el("p", "rm-turn-note", "변경은 다음 턴부터 적용됩니다."));

    // 4. Bottom Action Bar (Option A stacked vs Option B compact dock)
    if (optMode === "a") {
      sess.appendChild(renderActionsA(st));
    } else {
      sess.appendChild(renderActionsB(st));
    }

    return sess;
  }

  function renderActionsA(st) {
    var box = el("div", "rm-acts");
    var unsafeStop = st.processRunning && !st.safeStop;

    // Stop
    var stopBtn = box.appendChild(btn("rm-act rm-hold" + (unsafeStop ? " danger" : "")));
    stopBtn.disabled = !st.processRunning;
    stopBtn.appendChild(icon(st.processRunning && st.safeStop ? "moon" : "stop"));
    var sbBody = stopBtn.appendChild(el("div", "rm-act-body"));
    sbBody.appendChild(el("span", null, "중지"));
    var sbGs = sbBody.appendChild(el("span", "rm-gs"));
    var stopDesc = !st.processRunning
      ? "실행 중인 프로세스가 없습니다. 다음 메시지나 메일이 오면 시작합니다."
      : st.safeStop
        ? "프로세스를 끝냅니다. 다음 메시지나 메일이 오면 다시 시작합니다."
        : "프로세스를 끝냅니다. 다음 메시지나 메일이 오면 다시 시작합니다. · 길게 눌러 실행";
    sbGs.appendChild(el("span", "rm-gs-idle", stopDesc));
    sbGs.appendChild(el("span", "rm-gs-ready", "놓으면 실행"));
    applyHoldConfirm(stopBtn, function () { return unsafeStop; }, function () {
      st.processRunning = false;
      st.dcPending = false;
      st.convPending = false;
      showToast("세션을 중지했습니다.");
      renderAll();
    });

    // Restart (when MCP broken)
    if (st.mcpBroken) {
      var resBtn = box.appendChild(btn("rm-act warn"));
      resBtn.appendChild(icon("reload"));
      var rbBody = resBtn.appendChild(el("div", "rm-act-body"));
      rbBody.appendChild(el("span", null, "재시작"));
      rbBody.appendChild(el("span", "rm-gs", "MCP 끊김: " + st.mcpBroken + ". 프로세스를 끝내고 새 프로세스에서 대화를 이어갑니다."));
      resBtn.addEventListener("click", function () {
        st.mcpBroken = "";
        showToast("MCP 재연결을 위해 세션을 재시작했습니다.");
        renderAll();
      });
    }

    // Archive / Unarchive
    if (!st.isChild) {
      var archBtn = box.appendChild(btn("rm-act rm-hold"));
      archBtn.appendChild(icon(st.hidden ? "archive-restore" : "archive"));
      var abBody = archBtn.appendChild(el("div", "rm-act-body"));
      abBody.appendChild(el("span", null, st.hidden ? "보관 해제" : "보관"));
      var abGs = abBody.appendChild(el("span", "rm-gs"));
      var archDesc = st.hidden
        ? "레일의 잠듦 상태로 돌아갑니다. 쌓인 메일은 그때 전달합니다."
        : "레일에서 숨깁니다. 메일로 깨어나지 않고, 메일은 보관 해제 후 전달합니다. · 길게 눌러 실행";
      abGs.appendChild(el("span", "rm-gs-idle", archDesc));
      abGs.appendChild(el("span", "rm-gs-ready", "놓으면 실행"));
      applyHoldConfirm(archBtn, function () { return !st.hidden; }, function () {
        st.hidden = !st.hidden;
        showToast(st.hidden ? "세션을 보관했습니다." : "보관을 해제했습니다.");
        renderAll();
      });
    }

    // Close / Delete
    var closeBtn = box.appendChild(btn("rm-act rm-hold danger"));
    closeBtn.appendChild(icon("power"));
    var cbBody = closeBtn.appendChild(el("div", "rm-act-body"));
    cbBody.appendChild(el("span", null, "삭제"));
    var cbGs = cbBody.appendChild(el("span", "rm-gs"));
    cbGs.appendChild(el("span", "rm-gs-idle", "대화와 프로세스를 종료하고 메일 깨우기를 중지합니다. 레일에서 다시 열 수 있습니다. · 길게 눌러 실행"));
    cbGs.appendChild(el("span", "rm-gs-ready", "놓으면 실행"));
    applyHoldConfirm(closeBtn, function () { return true; }, function () {
      st.processRunning = false;
      st.revive = "reopen";
      showToast("세션을 종료했습니다.");
      renderAll();
    });

    return box;
  }

  function renderActionsB(st) {
    var dock = el("div", "rm-dock");
    var row = dock.appendChild(el("div", "rm-dock-btns" + (st.mcpBroken ? " has-restart" : "")));
    var unsafeStop = st.processRunning && !st.safeStop;

    var stopBtn = row.appendChild(btn("rm-dbtn rm-hold" + (unsafeStop ? " danger" : "")));
    stopBtn.disabled = !st.processRunning;
    stopBtn.appendChild(icon(st.processRunning && st.safeStop ? "moon" : "stop"));
    var stopLbl = stopBtn.appendChild(el("span", null, "중지"));
    stopBtn.title = !st.processRunning
      ? "실행 중인 프로세스가 없습니다"
      : st.safeStop
        ? "안전 중지 (클릭하여 즉시 실행)"
        : "위험 중지 (1.5초 길게 눌러 실행)";
    applyHoldConfirm(stopBtn, function () { return unsafeStop; }, function () {
      st.processRunning = false;
      st.dcPending = false;
      st.convPending = false;
      showToast("세션을 중지했습니다.");
      renderAll();
    });
    void stopLbl;

    if (st.mcpBroken) {
      var resBtn = row.appendChild(btn("rm-dbtn warn"));
      resBtn.appendChild(icon("reload"));
      resBtn.appendChild(el("span", null, "재시작"));
      resBtn.title = "MCP 끊김: " + st.mcpBroken;
      resBtn.addEventListener("click", function () {
        st.mcpBroken = "";
        showToast("MCP 재연결을 위해 세션을 재시작했습니다.");
        renderAll();
      });
    }

    if (!st.isChild) {
      var archBtn = row.appendChild(btn("rm-dbtn rm-hold"));
      archBtn.appendChild(icon(st.hidden ? "archive-restore" : "archive"));
      archBtn.appendChild(el("span", null, st.hidden ? "보관 해제" : "보관"));
      archBtn.title = st.hidden ? "보관 해제" : "레일에서 숨김 (1.5초 길게 눌러 실행)";
      applyHoldConfirm(archBtn, function () { return !st.hidden; }, function () {
        st.hidden = !st.hidden;
        showToast(st.hidden ? "세션을 보관했습니다." : "보관을 해제했습니다.");
        renderAll();
      });
    }

    var closeBtn = row.appendChild(btn("rm-dbtn rm-hold danger"));
    closeBtn.appendChild(icon("power"));
    closeBtn.appendChild(el("span", null, "삭제"));
    closeBtn.title = "대화·프로세스 종료 (1.5초 길게 눌러 실행)";
    applyHoldConfirm(closeBtn, function () { return true; }, function () {
      st.processRunning = false;
      st.revive = "reopen";
      showToast("세션을 종료했습니다.");
      renderAll();
    });

    var hintTxt = unsafeStop
      ? "중지(위험) · 보관 · 삭제는 1.5초 길게 눌러 실행 (버튼 위 호버 시 상세 설명)"
      : "보관 · 삭제는 1.5초 길게 눌러 실행 · 안전 중지는 즉시 실행";
    dock.appendChild(el("p", "rm-dock-hint", hintTxt));
    return dock;
  }

  function renderRedesignPopover(st, optMode) {
    var pop = el("div", "rm-pop" + (optMode === "b" ? " opt-b" : ""));
    pop.appendChild(optMode === "a" ? renderGenericMenuA(st) : renderGenericMenuB(st));
    pop.appendChild(renderHostedSession(st, optMode));
    return pop;
  }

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
    pms.appendChild(el("span", null, evidenceLabel(st.evidence).txt));

    if (!st.isChild && st.dcSupported) {
      var dc = sess.appendChild(el("div", "bf-dc"));
      var dchd = dc.appendChild(el("div", "bf-dchd"));
      dchd.appendChild(el("span", null, "대시보드 제어 MCP"));
      var swm = dchd.appendChild(el("span", "bf-sw-mock"));
      swm.appendChild(el("i"));
      swm.appendChild(el("span", null, st.dcEnabled ? "켬" : "끔"));
      dc.appendChild(el("p", "bf-desc", "이 리드 세션이 ws/daemon.* 대시보드 제어 도구를 호출하도록 허용합니다(변경 작업은 여전히 원클릭 승인이 필요합니다)."));
      dc.lastChild.style.textAlign = "left";
    }

    var opts = sess.appendChild(el("div", "bf-opts"));
    var r1 = opts.appendChild(el("div", "bf-row"));
    r1.appendChild(el("label", null, "모델"));
    r1.appendChild(el("span", "bf-sel", st.model || "기본값"));
    var r2 = opts.appendChild(el("div", "bf-row"));
    r2.appendChild(el("label", null, "권한 모드"));
    r2.appendChild(el("span", "bf-sel", st.nativeMode));
    opts.appendChild(el("p", "bf-desc", st.nativeMode + " default(으)로 실행 중."));
    var r3 = opts.appendChild(el("div", "bf-row"));
    r3.appendChild(el("label", null, "노력 수준"));
    r3.appendChild(el("span", "bf-sel", st.effort || "기본값"));
    opts.appendChild(el("p", "bf-desc", st.effort || "기본값"));

    if (!st.isChild) {
      var conv = sess.appendChild(el("div", "bf-conv"));
      var swc = conv.appendChild(el("span", "bf-sw-mock"));
      swc.appendChild(el("i"));
      swc.appendChild(el("span", null, "전체 대화 기록 접근 권한"));
      swc.style.color = "var(--wb-fg)";
      swc.style.fontWeight = "600";
      conv.appendChild(el("p", "bf-desc", "이전 세션의 대화 기록을 검색·조회하는 conv.* MCP 도구를 이 세션에 노출합니다."));
      conv.lastChild.style.textAlign = "left";

      var hs = sess.appendChild(el("div", "bf-hs"));
      hs.appendChild(el("span", null, "▸ 하네스 전환"));
      hs.appendChild(el("span", "bf-cur", st.harness));
    }

    var acts = sess.appendChild(el("div", "bf-acts"));
    var bfActs = [
      { ic: st.processRunning && st.safeStop ? "moon" : "stop", cls: st.processRunning && !st.safeStop ? " danger" : "", t: "중지", sub: st.processRunning ? "프로세스를 끝냅니다. 다음 메시지나 메일이 오면 다시 시작합니다. · 길게 눌러 실행" : "실행 중인 프로세스가 없습니다. 다음 메시지나 메일이 오면 시작합니다." }
    ];
    if (st.mcpBroken) {
      bfActs.push({ ic: "reload", cls: "", t: "재시작", sub: "MCP 끊김: " + st.mcpBroken + ". 프로세스를 끝내고 새 프로세스에서 대화를 이어갑니다." });
    }
    if (!st.isChild) {
      bfActs.push({ ic: st.hidden ? "archive-restore" : "archive", cls: "", t: st.hidden ? "보관 해제" : "보관", sub: st.hidden ? "레일의 잠듦 상태로 돌아갑니다. 쌓인 메일은 그때 전달합니다." : "레일에서 숨깁니다. 메일로 깨어나지 않고, 메일은 보관 해제 후 전달합니다. · 길게 눌러 실행" });
    }
    bfActs.push({ ic: "power", cls: " danger", t: "삭제", sub: "대화와 프로세스를 종료하고 메일 깨우기를 중지합니다. 레일에서 다시 열 수 있습니다. · 길게 눌러 실행" });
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
      { key: "warning_pending", name: "hotfix-daemon-ipc", h: "C", warn: true, time: "방금", cur: currentStateKey === "warning_pending" },
      { key: "derived_switch", name: "frontend-ts-migration", h: "C", time: "14m", cur: currentStateKey === "derived_switch" },
      { key: "child_and_ended", name: "sub-review-pass", h: "X", child: true, ended: true, time: "1h", cur: currentStateKey === "child_and_ended" }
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
    tip.appendChild(el("div", null, "인터랙션 테스트 가이드"));
    tip.appendChild(el("span", null, "• 권한 캡슐·스위치·하네스 전환을 직접 클릭해 상태 변화를 확인하세요."));
    tip.appendChild(el("span", null, "• 위험 중지·보관·삭제 버튼은 1.5초 길게 누르면 진행 막대가 채워집니다."));

    if (currentStateKey === "child_and_ended") {
      var subToggle = box.appendChild(btn("mk-pbtn-inline"));
      subToggle.className = "rm-pbtn";
      subToggle.style.marginTop = "4px";
      subToggle.textContent = subVariantChild ? "아카이브된 종료 리드로 전환해 보기" : "하위 에이전트(Child) 상태로 돌아가기";
      subToggle.addEventListener("click", function () {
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
          liveState.permSupported = false;
          liveState.dcSupported = true;
          liveState.dcEnabled = false;
          liveState.hidden = true;
          liveState.processRunning = false;
          liveState.revive = "reopen";
        }
        renderAll();
      });
    }
  }

  function renderPreview() {
    var stageGrid = document.getElementById("mk-stage-grid");
    var railSim = document.getElementById("mk-rail-sim");
    var previewCol = document.getElementById("mk-preview-col");
    if (!stageGrid || !previewCol) return;

    previewCol.textContent = "";
    var isCompare = currentOption === "compare";
    stageGrid.classList.toggle("compare", isCompare);
    railSim.hidden = isCompare;

    if (isCompare) {
      var beforeCard = previewCol.appendChild(el("div", "mk-col-card"));
      var bfHd = beforeCard.appendChild(el("div", "mk-col-hd"));
      bfHd.appendChild(el("span", "mk-pill", "Before"));
      bfHd.appendChild(el("span", null, "현재 프로덕션 (.rpop.rmenu · 330px)"));
      beforeCard.appendChild(renderBeforePopover(liveState));

      var afterACard = previewCol.appendChild(el("div", "mk-col-card"));
      var afHd = afterACard.appendChild(el("div", "mk-col-hd"));
      afHd.appendChild(el("span", "mk-pill new", "After · Option A"));
      afHd.appendChild(el("span", null, "컴팩트 단일 열 토널 스택 (340px)"));
      afterACard.appendChild(renderRedesignPopover(liveState, "a"));

      var afterBCard = previewCol.appendChild(el("div", "mk-col-card"));
      var bfBHd = afterBCard.appendChild(el("div", "mk-col-hd"));
      bfBHd.appendChild(el("span", "mk-pill new", "After · Option B"));
      bfBHd.appendChild(el("span", null, "퀵 액션 헤더 + 컴팩트 도크 (360px)"));
      afterBCard.appendChild(renderRedesignPopover(liveState, "b"));
      return;
    }

    var card = previewCol.appendChild(el("div", "mk-col-card"));
    var hd = card.appendChild(el("div", "mk-col-hd"));
    hd.appendChild(el("span", "mk-pill new", currentOption === "a" ? "Option A · 340px" : "Option B · 360px"));
    hd.appendChild(el("span", null, STATE_PRESETS[currentStateKey].tabLabel));
    card.appendChild(renderRedesignPopover(liveState, currentOption));
  }

  function selectState(key) {
    currentStateKey = key;
    subVariantChild = true;
    liveState = cloneState(STATE_PRESETS[key]);
    renderTabs();
    renderAll();
  }

  function renderTabs() {
    document.querySelectorAll("[data-opt]").forEach(function (b) {
      b.setAttribute("aria-selected", String(b.getAttribute("data-opt") === currentOption));
    });
    document.querySelectorAll("[data-state]").forEach(function (b) {
      b.setAttribute("aria-selected", String(b.getAttribute("data-state") === currentStateKey));
    });
  }

  function renderAll() {
    renderRailSim();
    renderPreview();
  }

  document.addEventListener("DOMContentLoaded", function () {
    document.querySelectorAll("[data-opt]").forEach(function (b) {
      b.addEventListener("click", function () {
        currentOption = b.getAttribute("data-opt");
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
