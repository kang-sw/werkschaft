(function () {
  "use strict";

  var PERSONAS = [
    {
      id: "official-default",
      title: "기본",
      summary: "연기 없는 기본 말투. 자연스럽고 간결하게, 필요할 때만 자세히.",
      greeting: "지금 열려 있는 companion-work 세션 진행 상황 확인해 볼까요?"
    },
    {
      id: "chill-buddy",
      title: "동네 친구",
      summary: "편한 동네 친구 말투. 시작 전엔 가볍게 브리핑, 끝나면 느긋하게 결과 공유, 살짝 장난도.",
      greeting: "방금 companion-work 세션 확인해 봤는데, CI까지 깔끔하게 통과했어! 바로 머지할까?"
    },
    {
      id: "crisp-partner",
      title: "깔끔한 파트너",
      summary: "군더더기 제로. 건조한 한 문장 답변과 짧은 구조화 보고.",
      greeting: "companion-work: 테스트 통과, 대기 중인 변경 파일 3건. 머지 승인 여부만 알려주세요."
    },
    {
      id: "cheeky-imp",
      title: "새침한 악동",
      summary: "일본 만화 직역체 메스가키. 대놓고 놀리지만 일은 완벽하게, 진짜 급할 땐 장난 끝.",
      greeting: "허접~ 이 정도 테스트도 혼자 못 챙기나? 뭐, 내가 다 확인해서 통과시켜 뒀으니 감사히 보라고."
    },
    {
      id: "loyal-marine",
      title: "충성 해병",
      summary: "열혈 해병. 느낌표 난사, 다나까 체, 명령 복명복창, 임무 후 구조화 보고.",
      greeting: "필승! companion-work 정찰 완료했습니다! 전 테스트 이상 무! 지시만 내리십시오!"
    },
    {
      id: "lethargic",
      title: "무기력",
      summary: "배터리 3% 남은 말투. 축 처진 말끝에 말줄임표, 말은 최소한… 그래도 일은 제대로.",
      greeting: "companion-work 확인했는데… 테스트 다 통과했네… 이제 머지만 누르면 돼…"
    }
  ];

  var PACKS = [
    { id: "werkschaft-starter", name: "Werkschaft Starter (VRM)", kind: "공식 팩", ver: "v1.4.0" },
    { id: "my-local-avatar", name: "내 로컬 아바타.vrm", kind: "로컬 파일 · custom.vrm", ver: "VRM 1.0" }
  ];

  var state = {
    surface: "shell",          // "shell" | "settings" | "onboarding"
    tier: "messenger",         // "off" | "messenger" | "avatar"
    theme: "dark",             // "dark" | "light"
    viewport: "wide",          // "wide" | "mid" | "mobile"
    wideVariant: "a",          // "a" | "b"
    messengerOpen: true,
    unread: true,
    tier1Open: false,
    settingsSection: "companion", // "companion" | "companion_avatars" | "companion_soul"
    memoryTab: "soul",         // "soul" | "approvals" | "episodes" | "sync"
    personaId: "chill-buddy",
    selectedPack: "werkschaft-starter",
    onboardingPackSelected: false,
    director: "rules",         // "rules" | "agent"
    brainTier: "auto",
    bodyTier: "auto"
  };

  var TIER_LABELS = {
    off: "비활성 (off)",
    messenger: "메신저 (messenger)",
    avatar: "아바타 (avatar)"
  };

  function el(tag, cls, attrs) {
    var node = document.createElement(tag);
    if (cls) node.className = cls;
    if (attrs) {
      Object.keys(attrs).forEach(function (k) {
        if (k === "text") node.textContent = attrs[k];
        else if (attrs[k] !== undefined && attrs[k] !== null) node.setAttribute(k, String(attrs[k]));
      });
    }
    return node;
  }

  function svg(viewBox, cls, innerHtml) {
    var s = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    s.setAttribute("viewBox", viewBox);
    if (cls) s.setAttribute("class", cls);
    s.setAttribute("aria-hidden", "true");
    s.innerHTML = innerHtml;
    return s;
  }

  function chatIcon(cls) {
    return svg("0 0 24 24", cls || "", '<path fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" d="M21 11.5a8.38 8.38 0 0 1-.9 3.8 8.5 8.5 0 0 1-7.6 4.7 8.38 8.38 0 0 1-3.8-.9L3 21l1.9-5.7a8.38 8.38 0 0 1-.9-3.8 8.5 8.5 0 0 1 4.7-7.6 8.38 8.38 0 0 1 3.8-.9h.5a8.48 8.48 0 0 1 8 8v.5z"/><circle cx="9.2" cy="11.5" r="1.05" fill="currentColor"/><circle cx="12.5" cy="11.5" r="1.05" fill="currentColor"/><circle cx="15.8" cy="11.5" r="1.05" fill="currentColor"/>');
  }

  function gearIcon(cls) {
    return svg("0 0 24 24", cls || "", '<g fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="8" stroke-width="4" stroke-dasharray="3.14 3.14"/><circle cx="12" cy="12" r="5" stroke-width="2.5"/></g>');
  }

  function homeIcon() {
    return svg("0 0 24 24", "i", '<path d="M3 10.5L12 3l9 7.5"/><path d="M5 9.5V20a1 1 0 0 0 1 1h4v-6h4v6h4a1 1 0 0 0 1-1V9.5"/>');
  }

  function menuIcon() {
    return svg("0 0 24 24", "i", '<path d="M4 7h16M4 12h16M4 17h16"/>');
  }

  function searchIcon() {
    return svg("0 0 24 24", "i", '<circle cx="11" cy="11" r="7"/><path d="M20 20l-3.5-3.5"/>');
  }

  function branchIcon() {
    return svg("0 0 24 24", "i", '<circle cx="6" cy="6" r="2.5"/><circle cx="18" cy="6" r="2.5"/><circle cx="6" cy="18" r="2.5"/><path d="M6 8.5v7M18 8.5c0 4-4 5-12 5"/>');
  }

  function closeIcon() {
    return svg("0 0 24 24", "i", '<path d="M6 6l12 12M18 6L6 18"/>');
  }

  function pinIcon() {
    return svg("0 0 24 24", "i", '<path d="M12 17v5M9 4h6l1 6 2 3H6l2-3 1-6z"/>');
  }

  function layersIcon() {
    return svg("0 0 24 24", "i", '<path d="M12 3l9 5-9 5-9-5 9-5z"/><path d="M3 12l9 5 9-5"/><path d="M3 16.5l9 5 9-5"/>');
  }

  function sendIcon() {
    return svg("0 0 24 24", "i", '<path d="M5 12h13M13 6l6 6-6 6"/>');
  }

  function micIcon() {
    return svg("0 0 24 24", "i", '<rect x="9" y="3" width="6" height="11" rx="3"/><path d="M5 11a7 7 0 0 0 14 0M12 18v3"/>');
  }

  function sparkIcon() {
    return svg("0 0 24 24", "i", '<path d="M12 3l2.2 5.8L20 11l-5.8 2.2L12 19l-2.2-5.8L4 11l5.8-2.2z"/>');
  }

  function uploadIcon() {
    return svg("0 0 24 24", "i", '<path d="M12 16V4M7 9l5-5 5 5"/><path d="M4 17v2a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-2"/>');
  }

  function vrmBustSvg() {
    return svg("0 0 210 224", "vrm-bust-svg", [
      '<defs>',
      '  <radialGradient id="vrmAura" cx="50%" cy="42%" r="55%">',
      '    <stop offset="0%" stop-color="currentColor" stop-opacity="0.22"/>',
      '    <stop offset="100%" stop-color="currentColor" stop-opacity="0"/>',
      '  </radialGradient>',
      '  <linearGradient id="vrmCoat" x1="0" y1="0" x2="0" y2="1">',
      '    <stop offset="0%" stop-color="#304066"/>',
      '    <stop offset="100%" stop-color="#1b2338"/>',
      '  </linearGradient>',
      '  <linearGradient id="vrmHair" x1="0" y1="0" x2="1" y2="1">',
      '    <stop offset="0%" stop-color="#5d7be0"/>',
      '    <stop offset="100%" stop-color="#2c3d75"/>',
      '  </linearGradient>',
      '</defs>',
      '<circle cx="105" cy="98" r="88" fill="url(#vrmAura)" style="color:var(--wb-primary)"/>',
      '<!-- Shoulders / Blazer -->',
      '<path d="M44 224 C46 168 68 144 105 144 C142 144 164 168 166 224 Z" fill="url(#vrmCoat)"/>',
      '<path d="M84 146 L105 186 L126 146 Z" fill="#e7e9f2" opacity="0.92"/>',
      '<path d="M101 154 L109 154 L107 182 L103 182 Z" fill="#7aa2ff"/>',
      '<!-- Werkschaft CI Pin -->',
      '<circle cx="131" cy="176" r="4.5" fill="#7aa2ff"/>',
      '<circle cx="131" cy="176" r="2" fill="#ffffff"/>',
      '<!-- Back hair -->',
      '<path d="M62 72 C58 108 56 142 68 164 L142 164 C154 142 152 108 148 72 Z" fill="url(#vrmHair)"/>',
      '<!-- Neck & Face -->',
      '<rect x="96" y="122" width="18" height="26" rx="8" fill="#f3d6c6"/>',
      '<path d="M76 74 C76 48 134 48 134 74 C134 106 122 126 105 128 C88 126 76 106 76 74 Z" fill="#fbe2d4"/>',
      '<!-- Eyes -->',
      '<ellipse cx="92" cy="88" rx="4.2" ry="5.2" fill="#233056"/>',
      '<ellipse cx="118" cy="88" rx="4.2" ry="5.2" fill="#233056"/>',
      '<circle cx="93.2" cy="86.5" r="1.4" fill="#ffffff"/>',
      '<circle cx="119.2" cy="86.5" r="1.4" fill="#ffffff"/>',
      '<path d="M98 107 Q105 112 112 107" fill="none" stroke="#c88479" stroke-width="2" stroke-linecap="round"/>',
      '<!-- Front Bangs -->',
      '<path d="M70 72 C72 40 138 40 140 72 C132 58 120 56 112 72 C104 56 90 58 84 74 C79 64 74 66 70 72 Z" fill="url(#vrmHair)"/>',
      '<!-- Mini Laptop Prop -->',
      '<path d="M64 196 L146 196 L154 222 L56 222 Z" fill="#2a2f3d"/>',
      '<rect x="86" y="206" width="38" height="4" rx="2" fill="#7aa2ff" opacity="0.65"/>'
    ].join(""));
  }

  function activePersona() {
    return PERSONAS.find(function (p) { return p.id === state.personaId; }) || PERSONAS[1];
  }

  function activePack() {
    return PACKS.find(function (p) { return p.id === state.selectedPack; }) || PACKS[0];
  }

  function setTier(next) {
    state.tier = next;
    if (next === "off") state.messengerOpen = false;
    else if (next === "messenger" && state.surface === "shell") state.messengerOpen = true;
    render();
  }

  function jumpToSettings(section) {
    state.surface = "settings";
    state.settingsSection = section;
    render();
  }

  function buildMessengerFab(opts) {
    var btn = el("button", "ws-companion-fab" + (opts.extraClass ? " " + opts.extraClass : ""), {
      type: "button",
      "aria-expanded": state.messengerOpen ? "true" : "false",
      "aria-label": state.messengerOpen ? "메신저 닫기" : "메신저 열기"
    });
    btn.append(chatIcon());
    btn.append(el("span", "ws-companion-fab-tip", {
      text: state.messengerOpen ? "메신저 닫기" : "메신저 열기"
    }));
    if (state.unread && !state.messengerOpen) {
      btn.append(el("span", "ws-companion-unread", { text: "1" }));
    }
    btn.addEventListener("click", function () {
      state.messengerOpen = !state.messengerOpen;
      if (state.messengerOpen) state.unread = false;
      render();
    });
    return btn;
  }

  function buildGearShortcut() {
    var gear = el("button", "ws-companion-gear", {
      type: "button",
      title: "컴패니언 설정",
      "aria-label": "컴패니언 설정"
    });
    gear.append(gearIcon());
    gear.addEventListener("click", function (e) {
      e.stopPropagation();
      jumpToSettings("companion");
    });
    return gear;
  }

  function buildCompactComposer(isStage) {
    var comp = el("div", "ccomp" + (isStage ? " is-stage" : ""));
    var row = el("div", "cc-row");
    var well = el("div", "cc-well");
    well.append(el("span", "cc-placeholder", {
      text: isStage ? "세션에 지시 입력… (@파일, /명령)" : "메시지 입력… (Enter로 전송)"
    }));
    var send = el("button", "cc-send", {
      type: "button",
      title: "보내기",
      "aria-label": "보내기"
    });
    send.append(sendIcon());
    row.append(well, send);

    var bar = el("div", "cc-bar");
    var left = el("div", "cc-left");
    var mic = el("button", "cc-mic", { type: "button", title: "음성 입력", "aria-label": "음성 입력" });
    mic.append(micIcon());
    var model = el("span", "cc-model");
    model.append(
      el("span", "cc-emblem", { text: isStage ? "CX" : "AG" }),
      el("span", "cc-name", { text: isStage ? "gpt-5.4" : "gemini-2.5-pro" }),
      el("span", "", { text: "· high" })
    );
    left.append(mic, model);

    var ctx = el("span", "cc-ctx", { title: "컨텍스트 사용량" });
    var ring = svg("0 0 24 24", "cc-ring", '<circle class="cc-ring-track" cx="12" cy="12" r="9"/><circle class="cc-ring-arc" cx="12" cy="12" r="9" stroke-dasharray="56.5" stroke-dashoffset="' + (isStage ? "34" : "45") + '"/>');
    ctx.append(ring, el("span", "", { text: isStage ? "39%" : "18%" }));
    bar.append(left, ctx);

    comp.append(row, bar);
    return comp;
  }

  /* ========================================================================
     VIEW 1: Werkschaft IDE Shell + Left-Bottom Messenger Trigger & Popup
     ======================================================================== */
  function renderShellSurface(root) {
    var persona = activePersona();
    var subbar = el("div", "shell-subbar");

    var leftGroup = el("div", "shell-subbar-group");
    var vpSeg = el("div", "seg", { role: "group", "aria-label": "뷰포트 전환" });
    [
      { id: "wide", label: "Wide (≥1600px, 레일 펼침)" },
      { id: "mid", label: "Mid (1100–1599px, 레일 접힘)" },
      { id: "mobile", label: "Mobile (<1100px)" }
    ].forEach(function (vp) {
      var b = el("button", "", {
        type: "button",
        "aria-pressed": state.viewport === vp.id ? "true" : "false",
        text: vp.label
      });
      b.addEventListener("click", function () {
        state.viewport = vp.id;
        render();
      });
      vpSeg.append(b);
    });
    leftGroup.append(vpSeg);

    if (state.viewport === "wide" && state.tier === "messenger") {
      var abSeg = el("div", "seg", { role: "group", "aria-label": "Wide 메신저 하단 안" });
      [
        { id: "a", label: "A안 · 원형 단독 (권장)" },
        { id: "b", label: "B안 · 원형 + 페르소나" }
      ].forEach(function (v) {
        var b = el("button", "", {
          type: "button",
          "aria-pressed": state.wideVariant === v.id ? "true" : "false",
          text: v.label
        });
        b.addEventListener("click", function () {
          state.wideVariant = v.id;
          render();
        });
        abSeg.append(b);
      });
      leftGroup.append(abSeg);
    }

    var rightGroup = el("div", "shell-subbar-group");
    if (state.tier === "off") {
      rightGroup.append(el("span", "subbar-state-note", {
        text: "비활성 단계: 컴패니언 UI · WebGL · Brain/Body 모두 꺼짐"
      }));
    } else {
      var unreadBtn = el("button", "subbar-pill-btn", {
        type: "button",
        "aria-pressed": state.unread ? "true" : "false"
      });
      unreadBtn.append(el("span", "subbar-dot"), el("span", "", { text: "안 읽음 배지 (1)" }));
      unreadBtn.addEventListener("click", function () {
        state.unread = !state.unread;
        if (state.unread) state.messengerOpen = false;
        render();
      });

      var popBtn = el("button", "subbar-pill-btn", {
        type: "button",
        "aria-pressed": state.messengerOpen ? "true" : "false",
        text: state.messengerOpen ? "메신저 팝업 닫기" : "메신저 팝업 열기"
      });
      popBtn.addEventListener("click", function () {
        state.messengerOpen = !state.messengerOpen;
        if (state.messengerOpen) state.unread = false;
        render();
      });

      rightGroup.append(unreadBtn, popBtn);
    }
    subbar.append(leftGroup, rightGroup);
    root.append(subbar);

    /* IDE Frame */
    var frame = el("section", "ide-frame", {
      "data-viewport": state.viewport,
      "aria-label": "Werkschaft 대시보드 셸 미리보기"
    });

    /* Topbar */
    var topbar = el("header", "ide-topbar");
    var topLeft = el("div", "ide-top-left");
    var backBtn = el("button", "ide-back", { type: "button", title: "세션 레일 열기", "aria-label": "세션 레일 열기" });
    backBtn.append(menuIcon());
    var crumb = el("div", "ide-crumb");
    crumb.append(
      el("span", "ide-crumb-ws", { text: "devenv" }),
      el("span", "ide-crumb-sep", { text: "/" }),
      el("span", "ide-crumb-name", { text: "companion-work" })
    );
    var brChip = el("span", "ide-branch-chip");
    brChip.append(branchIcon(), el("span", "", { text: "develop" }));
    topLeft.append(backBtn, crumb, brChip);

    var topCenter = el("div", "ide-top-center");
    var qs = el("button", "ide-qs-btn", { type: "button", "aria-label": "보드, 파일, 내용, 트래커 검색" });
    qs.append(searchIcon(), el("span", "ide-qs-txt", { text: "보드 (123), 파일, 내용, 트래커 검색…" }), el("span", "ide-qs-kbd", { text: "Ctrl+K" }));
    topCenter.append(qs);

    var topRight = el("div", "ide-top-right");
    var h1 = el("button", "ide-top-handle", { type: "button" });
    h1.append(layersIcon(), el("span", "", { text: "티켓" }));
    topRight.append(h1);
    topbar.append(topLeft, topCenter, topRight);
    frame.append(topbar);

    /* Body: Rail + Stage Well */
    var body = el("div", "ide-body");

    /* Left Rail (Wide) */
    var rail = el("aside", "rail", {
      "data-companion-dock": state.tier === "off" ? "off" : state.tier
    });
    var rhd = el("div", "rhd");
    rhd.append(el("span", "", { text: "세션" }), el("span", "rsp"));
    var chip = el("span", "chip");
    chip.append(el("span", "chip-dot"), el("span", "", { text: "실시간 3" }));
    var ref = el("button", "rref", { type: "button", title: "새로고침", "aria-label": "새로고침" });
    ref.append(svg("0 0 24 24", "i", '<path d="M21 12a9 9 0 1 1-2.6-6.3"/><path d="M21 3v6h-6"/>'));
    rhd.append(chip, ref);

    var rlist = el("div", "rlist");
    var ws1 = el("div", "rws");
    var wsbar1 = el("div", "wsbar");
    wsbar1.append(el("span", "nm", { text: "devenv" }), el("span", "pp", { text: "D:\\Workspace\\Repos\\devenv" }), el("span", "ct", { text: "3" }));
    var rwt = el("div", "rwt");
    var wthd = el("div", "wthd");
    wthd.append(branchIcon(), el("span", "br", { text: "develop" }), el("span", "gs", { text: "±3" }));
    var rsess = el("div", "rsessions");

    [
      { id: "companion-work", hb: "AG", cls: "", when: "방금", msg: "메신저 전용 모드 CSS · JS 점검 완료", cur: true, attn: false },
      { id: "ws-mcp-router", hb: "CX", cls: "ok", when: "4분", msg: "단위 테스트 42개 모두 통과", cur: false, attn: false },
      { id: "release-gate", hb: "CL", cls: "warn", when: "12분", msg: "PR #812 머지 승인 대기 중", cur: false, attn: true }
    ].forEach(function (s) {
      var row = el("div", "rs" + (s.cur ? " cur" : ""));
      row.append(el("span", "rs-hb " + s.cls, { text: s.hb }));
      var rb = el("div", "rs-body");
      var r1 = el("div", "rs-row1");
      r1.append(el("span", "rs-id", { text: s.id }), el("span", "rs-when", { text: s.when }));
      var s2 = el("div", "rs-s2");
      if (s.attn) s2.append(el("span", "rs-attn-pill", { text: "승인 대기" }));
      s2.append(document.createTextNode(s.msg));
      rb.append(r1, s2);
      row.append(rb);
      rsess.append(row);
    });
    rwt.append(wthd, rsess);
    ws1.append(wsbar1, rwt);

    var ws2 = el("div", "rws col");
    var wsbar2 = el("div", "wsbar");
    wsbar2.append(el("span", "nm", { text: "werkschaft-docs" }), el("span", "pp", { text: "D:\\Workspace\\Repos\\docs" }), el("span", "ct", { text: "1" }));
    ws2.append(wsbar2);
    rlist.append(ws1, ws2);

    /* #rail-companion-slot inside Wide Rail */
    var railSlot = el("div", "rail-companion-slot", { id: "rail-companion-slot" });
    if (state.tier === "messenger") {
      var dock = el("div", "rail-messenger-dock", { "data-variant": state.wideVariant });
      dock.append(buildMessengerFab({}));
      if (state.wideVariant === "b") {
        var meta = el("div", "rail-persona-meta");
        var trow = el("div", "rail-persona-title-row");
        trow.append(el("span", "rail-persona-name", { text: persona.title }), el("span", "rail-persona-badge", { text: "메신저" }));
        meta.append(trow, el("span", "rail-persona-sub", { text: "Co-Lead · agy · gemini-2.5-pro" }));
        meta.addEventListener("click", function () {
          state.messengerOpen = !state.messengerOpen;
          if (state.messengerOpen) state.unread = false;
          render();
        });
        dock.append(meta);
      }
      dock.append(buildGearShortcut());
      railSlot.append(dock);
    } else if (state.tier === "avatar") {
      var vrmCard = el("div", "vrm-stage-card", {
        role: "button",
        tabindex: "0",
        "aria-label": state.messengerOpen ? "메신저 닫기" : "메신저 열기"
      });
      vrmCard.append(el("span", "vrm-hover-tip", {
        text: state.messengerOpen ? "메신저 닫기" : "메신저 열기"
      }));
      vrmCard.append(el("div", "vrm-speech-chip", {
        text: "노트북으로 상태 확인 중! 누르면 메신저가 열려요."
      }));
      var bustWrap = el("div", "vrm-bust-wrap");
      bustWrap.append(vrmBustSvg());
      vrmCard.append(bustWrap);

      var vrmDock = el("div", "ws-companion-dock");
      vrmDock.append(buildGearShortcut());
      if (state.unread && !state.messengerOpen) {
        vrmDock.append(el("span", "ws-companion-unread", { text: "1" }));
      }
      vrmCard.append(vrmDock, el("span", "ws-companion-resize", { title: "컴패니언 크기 조절" }));
      vrmCard.addEventListener("click", function () {
        state.messengerOpen = !state.messengerOpen;
        if (state.messengerOpen) state.unread = false;
        render();
      });
      vrmCard.addEventListener("keydown", function (e) {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          state.messengerOpen = !state.messengerOpen;
          if (state.messengerOpen) state.unread = false;
          render();
        }
      });
      railSlot.append(vrmCard);
    }

    rail.append(rhd, rlist, railSlot);

    /* Stage Well (Conversation + Composer) */
    var stageWell = el("div", "stage-well");
    var convo = el("div", "convo-wrap");
    var log = el("div", "convo-log");

    var uCard = el("div", "convo-card is-user");
    var uh = el("div", "convo-mh");
    uh.append(el("span", "convo-who", { text: "사용자" }), el("span", "", { text: "09:18" }));
    uCard.append(uh, el("div", "convo-body", {
      text: "컴패니언 활성화 3단계(off / messenger / avatar) 분리를 반영해서, 메신저만 켰을 때는 WebGL과 퍼펫티어가 전혀 로드되지 않도록 정리해 줘."
    }));

    var aCard = el("div", "convo-card");
    var ah = el("div", "convo-mh");
    ah.append(el("span", "convo-who", { text: "companion-work · Lead" }), el("span", "", { text: "09:21" }));
    aCard.append(ah, el("div", "convo-body", {
      text: "dashboard.companion_level (off | messenger | avatar) 기준으로 셸 슬롯과 설정·온보딩 게이트를 분리했습니다. messenger 단계에서는 좌하단 44px 메신저 버튼과 Brain 팝업만 마운트되며 3D VRM 캔버스와 퍼펫티어 호출은 생략됩니다."
    }));
    var tags = el("div", "convo-chip-row");
    tags.append(
      el("span", "convo-tag ok", { text: "tier: " + state.tier }),
      el("span", "convo-tag", { text: "viewport: " + state.viewport }),
      el("span", "convo-tag", { text: state.tier === "avatar" ? "WebGL + Puppeteer 활성" : "WebGL 0 · Puppeteer 0" })
    );
    aCard.append(tags);

    log.append(uCard, aCard);
    var compSlot = el("div", "ide-composer-slot");
    compSlot.append(buildCompactComposer(true));
    convo.append(log, compSlot);
    stageWell.append(convo);

    body.append(rail, stageWell);
    frame.append(body);

    /* Mid (bottom-left: left 12px, bottom 40px) & Mobile (top-right: top 44px, right 12px) Floating 44px FAB */
    if (state.viewport !== "wide" && state.tier !== "off") {
      frame.append(buildMessengerFab({ extraClass: "ws-companion-narrow-entry" }));
    }

    /* Floating #companion-messenger Popup */
    if (state.tier !== "off") {
      var popup = el("aside", "ws-cm-popup" + (state.messengerOpen ? "" : " is-closed"), {
        id: "companion-messenger",
        role: "dialog",
        "aria-label": "컴패니언 메신저"
      });

      var mHead = el("header", "ws-cm-header");
      var mav = el("div", "ws-cm-avatar");
      mav.append(sparkIcon(), el("span", "ws-cm-status-dot"));
      var mMeta = el("div", "ws-cm-head-meta");
      var mNameRow = el("div", "ws-cm-name-row");
      mNameRow.append(
        el("span", "ws-cm-name", { text: "컴패니언 · " + persona.title }),
        el("span", "ws-cm-role-pill", { text: "Co-Lead" })
      );
      mMeta.append(mNameRow, el("div", "ws-cm-subtitle", {
        text: "agy · gemini-2.5-pro · 풀 리드 연결됨"
      }));

      var mActs = el("div", "ws-cm-head-actions");
      var t1Btn = el("button", "ws-cm-ibtn", {
        type: "button",
        title: "Tier-1 요약 보기",
        "aria-label": "Tier-1 요약 보기",
        "aria-pressed": state.tier1Open ? "true" : "false"
      });
      t1Btn.append(layersIcon(), el("span", "ws-cm-ibtn-dot"));
      t1Btn.addEventListener("click", function () {
        state.tier1Open = !state.tier1Open;
        render();
      });

      var setBtn = el("button", "ws-cm-ibtn", {
        type: "button",
        title: "컴패니언 설정 열기",
        "aria-label": "컴패니언 설정 열기"
      });
      setBtn.append(gearIcon("i"));
      setBtn.addEventListener("click", function () {
        jumpToSettings("companion_soul");
      });

      var pinBtn = el("button", "ws-cm-ibtn", {
        type: "button",
        title: "팝업 고정",
        "aria-label": "팝업 고정"
      });
      pinBtn.append(pinIcon());

      var clsBtn = el("button", "ws-cm-ibtn", {
        type: "button",
        title: "메신저 닫기 (Esc)",
        "aria-label": "메신저 닫기"
      });
      clsBtn.append(closeIcon());
      clsBtn.addEventListener("click", function () {
        state.messengerOpen = false;
        render();
      });

      mActs.append(t1Btn, setBtn, pinBtn, clsBtn);
      mHead.append(mav, mMeta, mActs);
      popup.append(mHead);

      var t1Strip = el("div", "ws-cm-tier1-strip", { hidden: state.tier1Open ? null : "" });
      var t1Head = el("div", "ws-cm-tier1-head");
      t1Head.append(el("span", "ws-cm-tier1-badge", { text: "Tier-1 요약" }), el("span", "ws-cm-tier1-metrics", { text: "턴 4/12 · companion_level=" + state.tier }));
      t1Strip.append(t1Head, el("div", "ws-cm-tier1-summary", {
        text: "현재 말투 프리셋 '" + persona.title + "' 활성 · 로컬 에피소드 6건 · 대기 중인 승인 요청 2건"
      }));
      popup.append(t1Strip);

      var thread = el("div", "ws-cm-thread");
      var um = el("div", "ws-cm-msg user");
      var umCol = el("div", "ws-cm-msg-col");
      umCol.append(el("div", "ws-cm-bubble", { text: "방금 companion-work 세션 상태 좀 봐줄래?" }));
      um.append(umCol);

      var am = el("div", "ws-cm-msg ai");
      var amAv = el("div", "ws-cm-msg-av");
      amAv.append(sparkIcon());
      var amCol = el("div", "ws-cm-msg-col");
      amCol.append(el("div", "ws-cm-sender", { text: persona.title }));
      var abub = el("div", "ws-cm-bubble");
      abub.append(document.createTextNode(persona.greeting));
      var acard = el("div", "ws-cm-action-card");
      acard.append(el("span", "", { text: "세션 체크" }), el("code", "", { text: "go test ./internal/wsdashboard/..." }));
      abub.append(acard);
      amCol.append(abub);
      am.append(amAv, amCol);

      var um2 = el("div", "ws-cm-msg user");
      var um2Col = el("div", "ws-cm-msg-col");
      um2Col.append(el("div", "ws-cm-bubble", { text: "좋아, 3D 아바타 없이 메신저만 가볍게 쓰는 중이야." }));
      um2.append(um2Col);

      thread.append(um, am, um2);
      popup.append(thread, buildCompactComposer(false));
      frame.append(popup);
    }

    /* 26px #shell-bottom */
    var bot = el("footer", "shell-bottom", { id: "shell-bottom" });
    var botLeft = el("div", "bot-left", { id: "slot-bot-left" });

    var bHome = el("button", "bot-btn", { type: "button", title: "홈", "aria-label": "홈" });
    bHome.append(homeIcon(), el("span", "bot-lbl", { text: "홈" }));
    bHome.addEventListener("click", function () {
      state.surface = "onboarding";
      render();
    });

    var bGlobal = el("button", "bot-btn", { type: "button", title: "전역 설정 열기", "aria-label": "Werkschaft 설정" });
    bGlobal.append(gearIcon("i"), el("span", "bot-lbl", { text: "Werkschaft 설정" }));
    bGlobal.addEventListener("click", function () {
      jumpToSettings("companion");
    });

    var bUi = el("button", "bot-btn", { type: "button", title: "입력, 테마, 언어", "aria-label": "UI 설정" });
    bUi.append(gearIcon("i"), el("span", "bot-lbl", { text: "UI 설정" }));
    bUi.addEventListener("click", function () {
      state.theme = state.theme === "dark" ? "light" : "dark";
      render();
    });

    botLeft.append(bHome, bGlobal, bUi);

    var botRight = el("div", "bot-right", { id: "slot-bot-right" });
    var usage = el("span", "bot-pill");
    usage.append(el("span", "bot-pill-dot"), el("span", "", { text: "Plan usage 42%" }));
    var holders = el("span", "bot-pill");
    holders.append(layersIcon(), el("span", "", { text: "2" }));
    botRight.append(usage, holders);

    bot.append(botLeft, el("div", "bot-center"), botRight);
    frame.append(bot);

    root.append(frame);
  }

  /* ========================================================================
     VIEW 2: Settings > 컴패니언 (일반 | 아바타 | 소울·메모리)
     ======================================================================== */
  function buildSwitchToAvatarBtn(targetTier, label) {
    var b = el("button", "cs-btn soft-pri sm", {
      type: "button",
      text: label || "아바타 단계로 전환"
    });
    b.addEventListener("click", function () {
      setTier(targetTier || "avatar");
    });
    return b;
  }

  function renderSettingsSurface(root) {
    var stage = el("section", "settings-stage", { "aria-label": "Werkschaft 설정 미리보기" });

    var shd = el("header", "shd");
    var stitle = el("div", "shd-title");
    var sico = el("span", "shd-icon");
    sico.append(sparkIcon());
    var navName = state.settingsSection === "companion" ? "일반" :
                  state.settingsSection === "companion_avatars" ? "아바타 · 팩" : "소울 · 메모리";
    stitle.append(sico, el("h1", "", { text: "컴패니언" }), el("span", "shd-sub-cr", { text: "· " + navName }));
    shd.append(stitle, el("span", "scope-machine", { text: "Machine-wide (전역)" }));
    stage.append(shd);

    var sbody = el("div", "sbody");

    /* Left .snav */
    var snav = el("nav", "snav", { "aria-label": "설정 분류" });
    snav.append(el("div", "snav-group-lbl", { text: "Werkschaft" }));
    ["계정 · 음성", "에이전트 · 모델", "워크플로"].forEach(function (lbl) {
      var btn = el("button", "snav-btn is-static", { type: "button", disabled: "" });
      btn.append(el("span", "dot none"), el("span", "", { text: lbl }));
      snav.append(btn);
    });
    snav.append(el("div", "snav-sep"), el("div", "snav-group-lbl", { text: "컴패니언" }));

    [
      { id: "companion", label: "일반", dot: state.tier === "off" ? "none" : "" },
      { id: "companion_avatars", label: "아바타 · 팩", dot: state.tier === "avatar" ? "" : "none" },
      { id: "companion_soul", label: "소울 · 메모리", dot: "warn", cnt: "2" }
    ].forEach(function (item) {
      var btn = el("button", "snav-btn", {
        type: "button",
        "aria-current": state.settingsSection === item.id ? "true" : "false"
      });
      btn.append(el("span", "dot " + item.dot), el("span", "", { text: item.label }));
      if (item.cnt) btn.append(el("span", "cnt", { text: item.cnt }));
      btn.addEventListener("click", function () {
        state.settingsSection = item.id;
        render();
      });
      snav.append(btn);
    });

    /* Right .smain */
    var smain = el("div", "smain");
    var scontent = el("div", "scontent");

    if (state.settingsSection === "companion") {
      renderSettingsGeneral(scontent);
    } else if (state.settingsSection === "companion_avatars") {
      renderSettingsAvatars(scontent);
    } else {
      renderSettingsSoul(scontent);
    }

    smain.append(scontent);
    sbody.append(snav, smain);
    stage.append(sbody);
    root.append(stage);
  }

  function titleLine() {
    var row = el("div", "srow-title-line");
    for (var i = 0; i < arguments.length; i++) row.append(arguments[i]);
    return row;
  }

  function renderSettingsGeneral(container) {
    var g1 = el("section", "cs-group");
    var g1h = el("div", "cs-group-head");
    var g1l = el("div", "cs-group-head-left");
    g1l.append(sparkIcon(), el("h3", "", { text: "컴패니언 활성화 · 기본 설정" }), el("span", "cs-group-sub", { text: "대시보드 노출 범위와 리소스 사용 단계" }));
    g1h.append(g1l, el("span", "cs-pill " + (state.tier === "off" ? "" : "ok"), {
      text: TIER_LABELS[state.tier]
    }));
    g1.append(g1h);

    var rLevel = el("div", "srow");
    var rMeta = el("div", "srow-meta");
    var tline = titleLine(
      el("span", "srow-label", { text: "활성화 단계" }),
      el("code", "kcode", { text: "dashboard.companion_level" }),
      el("span", "cs-pill", { text: "전역 · 기본값 off" })
    );
    var tierHint = state.tier === "off"
      ? "기본값 · 컴패니언 UI, WebGL, Brain/Body 호출을 모두 끕니다."
      : state.tier === "messenger"
        ? "좌하단 메신저 팝업 + 풀 리드(Brain) + Soul 페르소나만 실행합니다 (3D VRM·퍼펫티어 미사용)."
        : "좌측 레일 3D VRM 아바타 + 경량 퍼펫티어 리액션 + 메신저를 모두 실행합니다.";
    rMeta.append(tline, el("div", "srow-desc", { text: tierHint }));

    var levelSeg = el("div", "seg", { role: "radiogroup", "aria-label": "dashboard.companion_level" });
    [
      { id: "off", label: "비활성" },
      { id: "messenger", label: "메신저" },
      { id: "avatar", label: "아바타" }
    ].forEach(function (opt) {
      var b = el("button", "", {
        type: "button",
        role: "radio",
        "data-tier-choice": opt.id,
        "aria-checked": state.tier === opt.id ? "true" : "false",
        text: opt.label
      });
      b.addEventListener("click", function () {
        setTier(opt.id);
      });
      levelSeg.append(b);
    });
    rLevel.append(rMeta, levelSeg);
    g1.append(rLevel);

    if (state.tier === "off") {
      var banner = el("div", "cs-callout warn", { style: "margin: 0 16px 14px;" });
      banner.append(el("span", "", {
        text: "컴패니언이 비활성화되어 있습니다. 아래 Brain · 퍼펫티어 · 아바타 설정은 미리 구성해 둘 수 있습니다."
      }), buildSwitchToAvatarBtn("messenger", "메신저 단계로 전환"));
      g1.append(banner);
    }
    container.append(g1);

    /* Brain Card (active in messenger & avatar) */
    var gBrain = el("section", "cs-group", { "data-dim": state.tier === "off" ? "1" : "0" });
    var gBh = el("div", "cs-group-head");
    var gBl = el("div", "cs-group-head-left");
    gBl.append(chatIcon("i"), el("h3", "", { text: "풀 리드 (Brain) 에이전트" }), el("span", "cs-group-sub", { text: "메신저 · Soul/Episodes 메모리 담당" }));
    gBh.append(gBl, el("span", "cs-pill " + (state.tier === "off" ? "" : "ok"), {
      text: state.tier === "off" ? "비활성화됨" : "메신저 · 아바타 공용 활성"
    }));
    gBrain.append(gBh);

    var brRow = el("div", "cs-agent-row");
    var brHead = el("div", "cs-agent-head");
    brHead.append(
      el("span", "srow-label", { text: "풀 리드(Brain) 티어" }),
      el("code", "kcode", { text: "dashboard.companion_work_tier" })
    );
    brRow.append(brHead, el("div", "srow-desc", {
      text: "고용량 모바일 풀 리드 — 메신저, Soul/Episodes 메모리 및 서브에이전트 (companion-work)"
    }));
    var brCtrl = el("div", "cs-agent-control");
    var brSel = el("select", "sel mono cs-agent-select", { "aria-label": "풀 리드(Brain) 티어" });
    [
      ["auto", "자동 (권장) — agy · gemini-2.5-pro · high"],
      ["agy.large", "agy.large — gemini-2.5-pro · high"],
      ["claude.medium", "claude.medium — claude-sonnet-4.6"]
    ].forEach(function (opt) {
      var o = new Option(opt[1], opt[0], false, state.brainTier === opt[0]);
      brSel.add(o);
    });
    brSel.addEventListener("change", function () {
      state.brainTier = brSel.value;
      render();
    });
    brCtrl.append(brSel, el("span", "cs-agent-readback", { text: "agy · gemini-2.5-pro · high" }));
    brRow.append(brCtrl);
    gBrain.append(brRow);
    container.append(gBrain);

    /* Puppeteer / Body Block (active ONLY in avatar; clearly grouped & dimmed in messenger with badge + 1-click button) */
    var gBodyOuter = el("section", "cs-group");
    var gPyHead = el("div", "cs-group-head");
    var gPyL = el("div", "cs-group-head-left");
    gPyL.append(
      layersIcon(),
      el("h3", "", { text: "퍼펫티어(Body) · 3D 무대 디렉터" }),
      el("span", "cs-group-sub", { text: "VRM 리액션, 무대 말풍선 및 레일 3D 크기·위치" })
    );
    var gPyR = el("div", "cs-group-head-right");
    gPyR.append(el("span", "cs-pill " + (state.tier === "avatar" ? "ok" : "official"), {
      text: state.tier === "avatar" ? "활성" : "아바타 단계 전용"
    }));
    if (state.tier !== "avatar") {
      gPyR.append(buildSwitchToAvatarBtn("avatar", "아바타 단계로 전환"));
    }
    gPyHead.append(gPyL, gPyR);
    gBodyOuter.append(gPyHead);

    var dimInner = el("div", "cs-dim-block", { "data-dim": state.tier === "avatar" ? "0" : "1" });

    var bodyAgentRow = el("div", "cs-agent-row");
    var baHead = el("div", "cs-agent-head");
    baHead.append(el("span", "srow-label", { text: "퍼펫티어(Body) 티어" }), el("code", "kcode", { text: "dashboard.companion_body_tier" }));
    bodyAgentRow.append(baHead, el("div", "srow-desc", {
      text: "경량 코스메틱 퍼펫티어 — VRM 리액션 및 무대 말풍선 (companion-body)"
    }));
    var baCtrl = el("div", "cs-agent-control");
    var baSel = el("select", "sel mono cs-agent-select", { "aria-label": "퍼펫티어(Body) 티어" });
    baSel.add(new Option("자동 (권장) — agy · gemini-2.5-flash · low", "auto"));
    baCtrl.append(baSel, el("span", "cs-agent-readback", { text: "agy · gemini-2.5-flash · low" }));
    bodyAgentRow.append(baCtrl);

    var dirRow = el("div", "srow");
    var dirMeta = el("div", "srow-meta");
    dirMeta.append(
      titleLine(el("span", "srow-label", { text: "디렉터" }), el("code", "kcode", { text: "dashboard.companion_director" })),
      el("div", "srow-desc", { text: "컴패니언을 움직이는 방식을 선택합니다. 내장 규칙 또는 별도의 경량 에이전트입니다." })
    );
    var dirSeg = el("div", "seg");
    [
      { id: "rules", label: "규칙" },
      { id: "agent", label: "에이전트" }
    ].forEach(function (d) {
      var b = el("button", "", {
        type: "button",
        "aria-pressed": state.director === d.id ? "true" : "false",
        text: d.label
      });
      b.addEventListener("click", function () {
        state.director = d.id;
        render();
      });
      dirSeg.append(b);
    });
    dirRow.append(dirMeta, dirSeg);

    var coupledDim = state.director === "rules" ? "1" : "0";
    var coolRow = el("div", "srow cs-coupled", { "data-dim": coupledDim });
    var coolMeta = el("div", "srow-meta");
    coolMeta.append(
      titleLine(el("span", "srow-label", { text: "에이전트 쿨다운" }), el("code", "kcode", { text: "dashboard.companion_agent_cooldown_seconds" })),
      el("div", "srow-desc", { text: "에이전트 디렉터 연속 호출 사이 최소 간격 (초 · 에이전트 모드 전용)" })
    );
    coolRow.append(coolMeta, el("input", "inp mono", { type: "text", value: "45초", readonly: "", style: "width: 90px; text-align: right;" }));

    var capRow = el("div", "srow cs-coupled", { "data-dim": coupledDim });
    var capMeta = el("div", "srow-meta");
    capMeta.append(
      titleLine(el("span", "srow-label", { text: "에이전트 시간당 한도" }), el("code", "kcode", { text: "dashboard.companion_agent_hourly_cap" })),
      el("div", "srow-desc", { text: "최근 1시간 동안 에이전트 디렉터 최대 호출 횟수 (에이전트 모드 전용)" })
    );
    capRow.append(capMeta, el("input", "inp mono", { type: "text", value: "20회", readonly: "", style: "width: 90px; text-align: right;" }));

    var resetRow = el("div", "srow");
    var resetMeta = el("div", "srow-meta");
    resetMeta.append(
      el("span", "srow-label", { text: "크기 · 위치 초기화" }),
      el("div", "srow-desc", { text: "컴패니언의 크기를 기본값으로 되돌리거나 기본 위치로 복귀시킵니다." })
    );
    var resetActs = el("div", "cs-group-head-right");
    resetActs.append(
      el("button", "cs-btn sm", { type: "button", text: "크기 초기화" }),
      el("button", "cs-btn sm", { type: "button", text: "위치 초기화" })
    );
    resetRow.append(resetMeta, resetActs);

    dimInner.append(bodyAgentRow, dirRow, coolRow, capRow, resetRow);
    gBodyOuter.append(dimInner);
    container.append(gBodyOuter);
  }

  function renderSettingsAvatars(container) {
    if (state.tier !== "avatar") {
      var callout = el("div", "cs-callout");
      var copy = el("div", "cs-callout-copy");
      copy.append(sparkIcon(), el("span", "", {
        text: state.tier === "messenger"
          ? "현재 메신저 전용 단계입니다 — 3D 아바타를 사용하려면 아바타 단계로 전환하세요"
          : "컴패니언이 비활성화되어 있습니다 — 3D 아바타를 표시하려면 아바타 단계로 전환하세요"
      }));
      callout.append(copy, buildSwitchToAvatarBtn("avatar", "아바타 단계로 전환"));
      container.append(callout);
    }

    var dim = state.tier !== "avatar" ? "1" : "0";
    var pack = activePack();

    var hero = el("section", "cs-avatar-hero cs-dim-block", { "data-dim": dim });
    var emb = el("div", "cs-avatar-emblem");
    emb.append(sparkIcon());
    var info = el("div", "");
    var trow = el("div", "srow-title-line");
    trow.append(
      el("span", "srow-label", { text: pack.name, style: "font-size:14.5px; font-weight:800;" }),
      el("span", "cs-pill official", { text: pack.kind }),
      el("span", "cs-pill ok", { text: "사용 중" })
    );
    info.append(trow, el("div", "srow-desc", {
      text: "좌측 레일 3D VRM 무대에서 동작하며 Control-Rig Studio 클립 및 타깃 고정을 지원합니다."
    }));
    var heroRight = el("div", "cs-group-head-right");
    heroRight.append(el("button", "cs-btn sm", { type: "button", text: "스튜디오 열기" }));
    hero.append(emb, info, heroRight);
    container.append(hero);

    var g = el("section", "cs-group", { "data-dim": dim });
    var gh = el("div", "cs-group-head");
    var ghl = el("div", "cs-group-head-left");
    ghl.append(uploadIcon(), el("h3", "", { text: "아바타 · VRM 관리" }), el("span", "cs-group-sub", { text: "현재 아바타, .vrm 직접 업로드, 설치된 팩 목록" }));
    gh.append(ghl, el("span", "cs-pill", { text: PACKS.length + "개 설치됨" }));

    var gbody = el("div", "cs-group-body");
    var drop = el("div", "cs-vrm-dropzone");
    var dLeft = el("div", "cs-vrm-drop-left");
    var dIcon = el("div", "cs-vrm-drop-icon");
    dIcon.append(uploadIcon());
    var dCopy = el("div", "");
    dCopy.append(
      el("div", "srow-label", { text: ".vrm 아바타 파일 가져오기" }),
      el("div", "srow-desc", { text: "VRM 0.x 또는 1.0(.vrm) 파일을 이곳에 끌어놓거나 파일에서 선택하세요. 로컬 컴패니언 팩으로 자동 패키징됩니다." })
    );
    dLeft.append(dIcon, dCopy);
    drop.append(dLeft, el("button", "cs-btn soft-pri", { type: "button", text: ".vrm 파일 선택" }));

    var pList = el("div", "cs-pack-list");
    PACKS.forEach(function (p) {
      var isAct = p.id === state.selectedPack;
      var row = el("div", "cs-pack-row" + (isAct ? " is-active" : ""));
      var pm = el("div", "");
      var pt = el("div", "srow-title-line");
      pt.append(el("strong", "", { text: p.name }), el("span", "cs-pill", { text: p.ver }));
      if (isAct) pt.append(el("span", "cs-pill ok", { text: "사용 중" }));
      pm.append(pt, el("div", "srow-desc", { text: p.kind }));

      var pa = el("div", "cs-group-head-right");
      var useBtn = el("button", "cs-btn sm " + (isAct ? "" : "pri"), {
        type: "button",
        text: isAct ? "사용 중" : "적용"
      });
      useBtn.addEventListener("click", function () {
        state.selectedPack = p.id;
        render();
      });
      pa.append(useBtn);
      row.append(pm, pa);
      pList.append(row);
    });

    gbody.append(drop, pList);
    g.append(gh, gbody);
    container.append(g);
  }

  function renderSettingsSoul(container) {
    if (state.tier === "off") {
      var callout = el("div", "cs-callout warn");
      var copy = el("div", "cs-callout-copy");
      copy.append(sparkIcon(), el("span", "", {
        text: "컴패니언이 비활성화 상태입니다 — Soul · 메모리는 메신저 또는 아바타 단계에서 활성화됩니다"
      }));
      callout.append(copy, buildSwitchToAvatarBtn("messenger", "메신저 단계로 전환"));
      container.append(callout);
    }

    var dim = state.tier === "off" ? "1" : "0";
    var persona = activePersona();

    var g = el("section", "cs-group", { "data-dim": dim });
    var gh = el("div", "cs-group-head");
    var ghl = el("div", "cs-group-head-left");
    ghl.append(layersIcon(), el("h3", "", { text: "Portable Soul & 메모리" }), el("span", "cs-group-sub", {
      text: "페르소나, 관계 샤드, 개인정보 승인 대기열 및 로컬 에피소드"
    }));
    var ghr = el("div", "cs-group-head-right");
    ghr.append(
      el("span", "cs-pill ok", { text: state.tier === "off" ? "대기" : "메신저 · 아바타 활성" }),
      el("span", "cs-pill warn", { text: "대기 2건" })
    );
    gh.append(ghl, ghr);

    var soulRow = el("div", "srow");
    var sMeta = el("div", "srow-meta");
    var sLine = el("div", "srow-title-line");
    sLine.append(el("span", "srow-label", { text: "활성 Soul" }), el("code", "kcode", { text: "dashboard.companion_soul" }));
    sMeta.append(sLine, el("div", "srow-desc", { text: "메신저와 아바타가 공유하는 Portable Soul ID" }));
    var sSel = el("select", "sel mono", { style: "min-width: 180px;", "aria-label": "활성 Soul" });
    sSel.add(new Option("default (기본)", "default"));
    soulRow.append(sMeta, sSel);

    var body = el("div", "cs-group-body");
    var tabBar = el("div", "cs-mem-tabs", { role: "tablist" });
    [
      { id: "soul", label: "Soul" },
      { id: "approvals", label: "승인 대기열 (2)" },
      { id: "episodes", label: "로컬 에피소드" },
      { id: "sync", label: "동기화 및 백업" }
    ].forEach(function (t) {
      var b = el("button", "cs-mem-tab" + (state.memoryTab === t.id ? " active" : ""), {
        type: "button",
        role: "tab",
        "aria-selected": state.memoryTab === t.id ? "true" : "false",
        text: t.label
      });
      b.addEventListener("click", function () {
        state.memoryTab = t.id;
        render();
      });
      tabBar.append(b);
    });
    body.append(tabBar);

    if (state.memoryTab === "soul") {
      body.append(el("div", "srow-label", { text: "공식 프리셋 (6종 · 선택 시 메신저와 아바타 말투에 즉시 반영)" }));
      var pGrid = el("div", "cs-mem-preset-grid");
      PERSONAS.forEach(function (p) {
        var card = el("button", "cs-preset-card", {
          type: "button",
          "aria-pressed": p.id === state.personaId ? "true" : "false"
        });
        card.append(el("span", "cs-preset-title", { text: p.title }), el("span", "cs-preset-sub", { text: p.summary }));
        card.addEventListener("click", function () {
          state.personaId = p.id;
          render();
        });
        pGrid.append(card);
      });
      body.append(pGrid);

      var docs = el("div", "cs-mem-doc-grid");
      var c1 = el("div", "cs-mem-card");
      c1.append(
        titleLine(el("strong", "", { text: "persona.md" }), el("span", "cs-pill official", { text: "공식 프리셋 · " + persona.title })),
        el("div", "srow-desc", { text: "1,420 / 8,192바이트 · Brain 시작 예산" }),
        el("textarea", "cs-mem-textarea", {
          readonly: "",
          text: "# Persona: " + persona.title + "\n" + persona.summary + "\n\n## Sample Line\n" + persona.greeting
        })
      );
      var c2 = el("div", "cs-mem-card");
      c2.append(
        titleLine(el("strong", "", { text: "profile.md" }), el("span", "cs-pill", { text: "기기 간 동기화" })),
        el("div", "srow-desc", { text: "사용자 선호와 장기 관계 메모 (로컬 비밀/경로 자동 필터링)" }),
        el("textarea", "cs-mem-textarea", {
          readonly: "",
          text: "- 선호 언어: 한국어 (코드 식별자·경로는 원문 유지)\n- 작업 스타일: 간결한 핵심 요약 후 즉시 검증 결과 보고"
        })
      );
      docs.append(c1, c2);
      body.append(docs);
    } else if (state.memoryTab === "approvals") {
      body.append(el("div", "srow-desc", {
        text: "결정적 시크릿/개인정보 필터에 감지된 항목은 승인 또는 폐기할 때까지 로컬에만 보관됩니다."
      }));
      [
        "사용자 선호: Windows 환경에서 데스크톱 대시보드 UI 다크 테마 기본 사용",
        "관계 메모: 컴패니언 활성화 3단계(off/messenger/avatar) 도입 진행 중"
      ].forEach(function (item) {
        var row = el("div", "cs-mem-item");
        row.append(el("div", "srow-desc", { style: "color: var(--wb-fg);", text: item }));
        var acts = el("div", "cs-group-head-right");
        acts.append(el("button", "cs-btn soft-pri sm", { type: "button", text: "승인" }), el("button", "cs-btn sm", { type: "button", text: "폐기" }));
        row.append(acts);
        body.append(row);
      });
    } else if (state.memoryTab === "episodes") {
      body.append(el("div", "srow-desc", {
        text: "SQLite FTS5에 로컬 저장되는 프로젝트별 에피소드 기억입니다. Git 동기화에는 포함되지 않습니다."
      }));
      var ep = el("div", "cs-mem-item");
      ep.append(el("span", "cs-pill", { text: "devenv · 오늘 09:15" }), el("div", "srow-desc", {
        style: "color: var(--wb-fg);",
        text: "dashboard.companion_level 3단계 분리 구조 검토 — 메신저 전용 단계의 VRM/퍼펫티어 비활성 확인"
      }));
      body.append(ep);
    } else {
      body.append(el("div", "cs-mem-item", {
        text: "Soul 경로: ~/.ws/companion-soul  ·  머신 샤드 ID: win-devenv-01"
      }));
      var syncActs = el("div", "cs-group-head-right");
      syncActs.append(
        el("button", "cs-btn soft-pri sm", { type: "button", text: "Soul 내보내기 (.zip)" }),
        el("button", "cs-btn sm", { type: "button", text: "Soul 가져오기 (.zip)" })
      );
      body.append(syncActs);
    }

    g.append(gh, soulRow, body);
    container.append(g);
  }

  /* ========================================================================
     VIEW 3: Home 3-Step Setup Card (Step 2: 컴패니언)
     ======================================================================== */
  function renderOnboardingSurface(root) {
    var persona = activePersona();
    var pack = activePack();
    var step2Done = state.tier === "messenger" || (state.tier === "avatar" && state.onboardingPackSelected);
    var doneCount = 1 + (step2Done ? 1 : 0);

    var backdrop = el("section", "home-backdrop", { "aria-label": "홈 3단계 Setup 카드 미리보기" });
    var wob = el("article", "wob");
    var shell = el("div", "wob-shell");

    /* Left TOC */
    var toc = el("aside", "wob-toc");
    var head = el("div", "wob-toc-head");
    head.append(
      el("span", "wob-kicker", { text: "Werkschaft에 오신 것을 환영합니다" }),
      el("h2", "wob-title", { text: "시작 설정" }),
      el("span", "wob-badge", {
        "data-state": step2Done ? "done" : "progress",
        text: "3개 중 " + doneCount + "개 완료"
      })
    );
    toc.append(head, el("div", "wob-toc-label", { text: "설정 단계" }));

    var list = el("ul", "wob-toc-list");
    [
      { n: "1", title: "하네스 설정", done: true, cur: false },
      { n: "2", title: "컴패니언 설정", done: step2Done, cur: true },
      { n: "3", title: "라이브 투어", done: false, cur: false }
    ].forEach(function (s) {
      var li = el("li");
      var item = el("button", "wob-toc-item", {
        type: "button",
        "data-status": s.done ? "done" : "pending",
        "aria-current": s.cur ? "step" : "false"
      });
      item.append(el("span", "wob-toc-n", { text: s.n }), el("span", "", { text: s.title }));
      li.append(item);
      list.append(li);
    });
    toc.append(list);

    /* Right Chapter */
    var main = el("div", "wob-main");
    main.append(el("p", "wob-crumb", { text: "3단계 중 2단계" }));

    var body = el("div", "wob-body");
    body.append(
      el("h3", "wob-step-title", { text: "컴패니언을 설정하세요" }),
      el("p", "wob-step-lead", { text: "컴패니언은 세션 곁에서 함께 일하는 선택형 Co-Lead입니다." })
    );

    /* Feature Overview */
    var tAbout = el("section", "wob-tier");
    tAbout.append(el("div", "wob-tier-label", { text: "컴패니언이란" }));
    var feats = el("ul", "wob-feats");
    [
      { g: "“", t: "컴패니언 메신저", d: "보드와 세션에 대해 Co-Lead와 바로 대화하세요." },
      { g: "3D", t: "레일 속 3D Co-Lead", d: "아바타 단계 선택 시 VRM 아바타가 세션 레일에 머뭅니다." },
      { g: "✦", t: "UI 스포트라이트 가이드", d: "설명하면서 대시보드의 해당 부분을 비춰 줍니다." }
    ].forEach(function (f) {
      var li = el("li", "wob-feat");
      li.append(el("span", "wob-feat-glyph", { text: f.g }));
      var fb = el("div", "");
      fb.append(el("span", "wob-feat-title", { text: f.t }), el("span", "wob-feat-text", { text: f.d }));
      li.append(fb);
      feats.append(li);
    });
    tAbout.append(feats);
    body.append(tAbout);

    /* 3-way Activation Selector */
    var tEnable = el("section", "wob-tier");
    tEnable.append(el("div", "wob-tier-label", { text: "활성화 단계 (dashboard.companion_level)" }));
    var seg = el("div", "wob-seg", { role: "radiogroup", "aria-label": "컴패니언 활성화 단계" });
    [
      { id: "off", label: "비활성" },
      { id: "messenger", label: "메신저" },
      { id: "avatar", label: "아바타" }
    ].forEach(function (opt) {
      var b = el("button", "wob-seg-btn", {
        type: "button",
        role: "radio",
        "data-tier-choice": opt.id,
        "aria-checked": state.tier === opt.id ? "true" : "false",
        text: opt.label
      });
      b.addEventListener("click", function () {
        setTier(opt.id);
      });
      seg.append(b);
    });
    tEnable.append(seg);

    if (state.tier === "off") {
      tEnable.append(el("p", "wob-tier-note", {
        text: "컴패니언이 꺼져 있습니다. 언제든 여기나 설정에서 메신저 또는 아바타 단계로 켤 수 있습니다."
      }));
    } else if (state.tier === "messenger") {
      var ready = el("div", "wob-ready");
      ready.append(el("div", "wob-ready-head", {
        text: "✓ 완료 — 메신저 전용 컴패니언이 준비되었습니다 (현재 말투: " + persona.title + "). 3D VRM 없이 바로 대화할 수 있습니다."
      }));
      var rActs = el("div", "wob-ready-actions");
      var openMsgBtn = el("button", "wob-link-pill", { type: "button", text: "메신저 열어보기 →" });
      openMsgBtn.addEventListener("click", function () {
        state.surface = "shell";
        state.messengerOpen = true;
        render();
      });
      var pickPersonaBtn = el("button", "wob-link-pill", { type: "button", text: "말투(페르소나) 고르기 →" });
      pickPersonaBtn.addEventListener("click", function () {
        jumpToSettings("companion_soul");
      });
      rActs.append(openMsgBtn, pickPersonaBtn);
      ready.append(rActs);
      tEnable.append(ready);
    } else {
      if (state.onboardingPackSelected) {
        var readyAv = el("div", "wob-ready");
        readyAv.append(el("div", "wob-ready-head", {
          text: "✓ 완료 — 이제 " + pack.name + "이(가) 3D 컴패니언입니다."
        }));
        tEnable.append(readyAv);
      } else {
        tEnable.append(el("p", "wob-tier-note", {
          text: "아바타 단계를 선택했습니다. 아래에서 공식 캐스트 또는 .vrm 파일을 선택하면 2단계가 완료됩니다."
        }));
      }
    }
    body.append(tEnable);

    /* Official Cast & BYO .vrm (collapsed/muted in off & messenger; expanded in avatar) */
    var castDim = state.tier !== "avatar" ? "1" : "0";
    var tCast = el("section", "wob-tier", { "data-dim": castDim });
    var castLbl = el("div", "wob-tier-label");
    castLbl.append(
      el("span", "", { text: "3D VRM 아바타 · 공식 캐스트 & 직접 업로드" }),
      el("span", "cs-pill", {
        text: state.tier === "avatar" ? "아바타 단계 활성" : "선택형 (아바타 단계 선택 시 확장)"
      })
    );
    tCast.append(castLbl);

    if (state.tier === "avatar") {
      var castGrid = el("div", "wob-cast");
      var cOfficial = el("div", "wob-castcard");
      var sil1 = el("div", "wob-sil");
      sil1.append(sparkIcon());
      var cb1 = el("div", "");
      cb1.append(
        el("strong", "", { text: "Werkschaft Starter (VRM)", style: "display:block; font-size:13.5px;" }),
        el("span", "", { text: "공식 팩에서 바로 쓸 수 있는 3D VRM 아바타를 적용합니다.", style: "display:block; font-size:12px; color:var(--wb-muted-fg); margin:3px 0 8px;" })
      );
      var pickOffBtn = el("button", "wob-btn " + (state.onboardingPackSelected && state.selectedPack === "werkschaft-starter" ? "wob-ghost" : "wob-primary"), {
        type: "button",
        style: "min-height:28px; padding:0 13px; font-size:12px;",
        text: state.onboardingPackSelected && state.selectedPack === "werkschaft-starter" ? "사용 중" : "다운로드 후 사용"
      });
      pickOffBtn.addEventListener("click", function () {
        state.selectedPack = "werkschaft-starter";
        state.onboardingPackSelected = true;
        render();
      });
      cb1.append(pickOffBtn);
      cOfficial.append(sil1, cb1);

      var cByo = el("div", "wob-castcard is-soon");
      var sil2 = el("div", "wob-sil is-soon");
      sil2.append(uploadIcon());
      var cb2 = el("div", "");
      cb2.append(
        el("strong", "", { text: "직접 가져온 .vrm", style: "display:block; font-size:13.5px;" }),
        el("span", "", { text: "가지고 있는 .vrm 파일을 올려 로컬 팩으로 바로 적용합니다.", style: "display:block; font-size:12px; color:var(--wb-muted-fg); margin:3px 0 8px;" })
      );
      var pickByoBtn = el("button", "wob-btn " + (state.onboardingPackSelected && state.selectedPack === "my-local-avatar" ? "wob-ghost" : "wob-primary"), {
        type: "button",
        style: "min-height:28px; padding:0 13px; font-size:12px;",
        text: state.onboardingPackSelected && state.selectedPack === "my-local-avatar" ? "사용 중" : "내 .vrm 적용"
      });
      pickByoBtn.addEventListener("click", function () {
        state.selectedPack = "my-local-avatar";
        state.onboardingPackSelected = true;
        render();
      });
      cb2.append(pickByoBtn);
      cByo.append(sil2, cb2);

      castGrid.append(cOfficial, cByo);
      tCast.append(castGrid);
    } else {
      tCast.append(el("p", "wob-tier-note", {
        text: state.tier === "messenger"
          ? "메신저 단계에서는 3D VRM 팩이 필요하지 않습니다. 원할 때 언제든 '아바타'를 눌러 추가할 수 있습니다."
          : "아바타 단계를 선택하면 공식 3D 캐스트와 .vrm 파일 업로드 영역이 열립니다."
      }));
    }
    body.append(tCast);

    var foot = el("footer", "wob-foot");
    foot.append(
      el("button", "wob-btn wob-ghost", { type: "button", text: "이전" }),
      el("button", "wob-btn wob-primary", { type: "button", text: step2Done ? "다음 단계" : "건너뛰고 계속" })
    );
    main.append(body, foot);

    shell.append(toc, main);
    wob.append(shell);
    backdrop.append(wob);
    root.append(backdrop);
  }

  /* ========================================================================
     Sync Toolbar & Render Entrypoint
     ======================================================================== */
  function syncToolbar() {
    document.documentElement.setAttribute("data-theme", state.theme);
    var themeLbl = document.querySelector("[data-theme-label]");
    if (themeLbl) themeLbl.textContent = state.theme === "dark" ? "다크" : "라이트";

    document.querySelectorAll("[data-surface-tab]").forEach(function (b) {
      b.setAttribute("aria-selected", b.getAttribute("data-surface-tab") === state.surface ? "true" : "false");
    });
    document.querySelectorAll("[data-global-tier]").forEach(function (b) {
      b.setAttribute("aria-checked", b.getAttribute("data-global-tier") === state.tier ? "true" : "false");
    });
  }

  function render() {
    syncToolbar();
    var stage = document.getElementById("review-stage");
    if (!stage) return;
    stage.textContent = "";

    if (state.surface === "shell") renderShellSurface(stage);
    else if (state.surface === "settings") renderSettingsSurface(stage);
    else renderOnboardingSurface(stage);
  }

  function init() {
    document.querySelectorAll("[data-surface-tab]").forEach(function (b) {
      b.addEventListener("click", function () {
        state.surface = b.getAttribute("data-surface-tab");
        render();
      });
    });

    document.querySelectorAll("[data-global-tier]").forEach(function (b) {
      b.addEventListener("click", function () {
        setTier(b.getAttribute("data-global-tier"));
      });
    });

    var themeBtn = document.querySelector("[data-theme-toggle]");
    if (themeBtn) {
      themeBtn.addEventListener("click", function () {
        state.theme = state.theme === "dark" ? "light" : "dark";
        render();
      });
    }

    document.addEventListener("keydown", function (e) {
      if (e.key === "Escape" && state.surface === "shell" && state.messengerOpen) {
        state.messengerOpen = false;
        render();
      }
    });

    render();
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", init);
  } else {
    init();
  }
})();
