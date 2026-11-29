(function () {
  "use strict";

  var api = window.CompanionMockApi;
  var HOLD_MS = 900;

  var NAV_ITEMS = [
    { id: "workflow", label: "워크플로우" },
    { id: "agents", label: "에이전트" },
    { id: "tier_routing", label: "티어 라우팅" },
    { kind: "group", label: "계정 · 인증" },
    { id: "account", label: "계정" },
    { id: "voice", label: "음성" },
    { kind: "sep" },
    { id: "compaction", label: "컴팩션" },
    { id: "adapters", label: "어댑터" },
    { kind: "group", label: "컴패니언" },
    { id: "companion", label: "컴패니언" },
    { id: "companion_avatars", label: "아바타 · 팩" },
    { id: "companion_soul", label: "소울 · 메모리", attentionBadge: true },
    { kind: "sep" },
    { id: "profiles", label: "프로필" },
    { id: "prompts", label: "프롬프트" }
  ];

  var SECTION_META = {
    workflow: { title: "워크플로우", icon: "gear" },
    agents: { title: "에이전트", icon: "robot" },
    tier_routing: { title: "티어 라우팅", icon: "gear" },
    account: { title: "계정", icon: "person" },
    voice: { title: "음성", icon: "gear" },
    compaction: { title: "컴팩션", icon: "gear" },
    adapters: { title: "어댑터", icon: "gear" },
    companion: { title: "컴패니언", icon: "robot" },
    companion_avatars: { title: "아바타 · 팩", icon: "person" },
    companion_soul: { title: "소울 · 메모리", icon: "soul" },
    profiles: { title: "프로필", icon: "person" },
    prompts: { title: "프롬프트", icon: "doc" }
  };

  var state = {
    activeSection: "companion",
    viewportMode: "desktop",
    settings: null,
    agentsData: null,
    packsData: null,
    soulData: null,
    pendingItems: [],
    pendingCount: 2,
    episodesData: { episodes: [], projects: [], total: 0 },

    // Sub-page 2 transient UI
    sourcesExpanded: false,
    advancedOpen: false,
    sourceInput: "",
    zipCandidate: null,
    activeDocPreview: null,

    // Sub-page 3 transient UI
    memoryTab: "soul", // "soul" | "approvals" | "episodes" | "sync"
    newSoulOpen: false,
    newSoulName: "",
    personaDraft: "",
    profileDraft: "",
    personaDirty: false,
    profileDirty: false,
    soulDirDraft: "",
    soulDirDirty: false,
    episodesQuery: "",
    episodesProject: ""
  };

  /* ------------------------------------------------------------------------
     DOM & SVG Helpers
     ------------------------------------------------------------------------ */
  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined && text !== null) node.textContent = text;
    return node;
  }

  function append(parent) {
    for (var i = 1; i < arguments.length; i++) {
      var child = arguments[i];
      if (child) parent.append(child);
    }
    return parent;
  }

  function svgEl(viewBox, paths) {
    var ns = "http://www.w3.org/2000/svg";
    var svg = document.createElementNS(ns, "svg");
    svg.setAttribute("viewBox", viewBox);
    svg.setAttribute("class", "i");
    svg.setAttribute("aria-hidden", "true");
    paths.forEach(function (def) {
      var node = document.createElementNS(ns, def.tag || "path");
      Object.keys(def).forEach(function (k) {
        if (k !== "tag") node.setAttribute(k, def[k]);
      });
      svg.append(node);
    });
    return svg;
  }

  function icon(name) {
    switch (name) {
      case "robot":
        return svgEl("0 0 16 16", [
          { tag: "rect", x: "3", y: "5", width: "10", height: "8", rx: "2.2" },
          { d: "M8 2v3M6 9h.01M10 9h.01M6 11.2h4" }
        ]);
      case "person":
        return svgEl("0 0 16 16", [
          { tag: "circle", cx: "8", cy: "5.5", r: "2.5" },
          { d: "M3.2 13.5c.8-2.6 2.6-4 4.8-4s4 1.4 4.8 4" }
        ]);
      case "soul":
        return svgEl("0 0 16 16", [
          { d: "M8 2.2l1.6 3.6 3.9.5-2.9 2.7.8 3.9L8 11l-3.4 1.9.8-3.9L2.5 6.3l3.9-.5z" }
        ]);
      case "upload":
        return svgEl("0 0 16 16", [
          { d: "M8 10.5V3M5.2 5.6L8 2.8l2.8 2.8M3 11.5v1.3A1.2 1.2 0 0 0 4.2 14h7.6a1.2 1.2 0 0 0 1.2-1.2v-1.3" }
        ]);
      case "download":
        return svgEl("0 0 16 16", [
          { d: "M8 2.8v7.5M5.2 7.8L8 10.6l2.8-2.8M3 12v1.2A1.2 1.2 0 0 0 4.2 14.4h7.6a1.2 1.2 0 0 0 1.2-1.2V12" }
        ]);
      case "trash":
        return svgEl("0 0 16 16", [
          { d: "M3 4.5h10M6.2 4.5V3.1h3.6v1.4M4.8 4.5l.6 8.3h5.2l.6-8.3" }
        ]);
      case "external":
        return svgEl("0 0 16 16", [
          { d: "M9.5 2.5h4v4M13.2 2.8L7.5 8.5M6.5 3.5H3.8A1.3 1.3 0 0 0 2.5 4.8v7.4a1.3 1.3 0 0 0 1.3 1.3h7.4a1.3 1.3 0 0 0 1.3-1.3V9.5" }
        ]);
      case "doc":
        return svgEl("0 0 16 16", [
          { d: "M4 2.2h5.2l2.8 2.8v8.8H4zM9.2 2.2v2.8H12M5.8 7.8h4.4M5.8 10.3h3.2" }
        ]);
      case "sliders":
        return svgEl("0 0 16 16", [
          { d: "M2.5 4.5h11M2.5 11.5h11" },
          { tag: "circle", cx: "5.5", cy: "4.5", r: "1.5" },
          { tag: "circle", cx: "10.5", cy: "11.5", r: "1.5" }
        ]);
      case "plus":
        return svgEl("0 0 16 16", [
          { d: "M8 3v10M3 8h10" }
        ]);
      default:
        return svgEl("0 0 16 16", [
          { tag: "circle", cx: "8", cy: "8", r: "2.3" },
          { d: "M8 2v1.6M8 12.4V14M2 8h1.6M12.4 8H14M3.8 3.8l1.1 1.1M11.1 11.1l1.1 1.1M12.2 3.8l-1.1 1.1M4.9 11.1l-1.1 1.1" }
        ]);
    }
  }

  function avatarBustSvg() {
    var ns = "http://www.w3.org/2000/svg";
    var svg = document.createElementNS(ns, "svg");
    svg.setAttribute("viewBox", "0 0 48 48");
    svg.setAttribute("fill", "none");
    svg.setAttribute("aria-hidden", "true");
    var halo = document.createElementNS(ns, "circle");
    halo.setAttribute("cx", "24");
    halo.setAttribute("cy", "18");
    halo.setAttribute("r", "12");
    halo.setAttribute("stroke", "currentColor");
    halo.setAttribute("stroke-width", "1.4");
    halo.setAttribute("opacity", "0.32");
    var head = document.createElementNS(ns, "circle");
    head.setAttribute("cx", "24");
    head.setAttribute("cy", "17");
    head.setAttribute("r", "7");
    head.setAttribute("fill", "currentColor");
    head.setAttribute("opacity", "0.22");
    head.setAttribute("stroke", "currentColor");
    head.setAttribute("stroke-width", "1.8");
    var body = document.createElementNS(ns, "path");
    body.setAttribute("d", "M11 40c1.8-8.2 6.8-12 13-12s11.2 3.8 13 12");
    body.setAttribute("fill", "currentColor");
    body.setAttribute("opacity", "0.18");
    body.setAttribute("stroke", "currentColor");
    body.setAttribute("stroke-width", "1.8");
    body.setAttribute("stroke-linecap", "round");
    svg.append(halo, head, body);
    return svg;
  }

  function showToast(text, kind) {
    var host = document.querySelector("[data-toast-host]");
    if (!host) return;
    var toast = el("div", "cs-toast " + (kind || "ok"), text);
    host.append(toast);
    setTimeout(function () {
      toast.remove();
    }, 2800);
  }

  /* ------------------------------------------------------------------------
     WsHoldConfirm (900ms press-and-hold destructive guard)
     ------------------------------------------------------------------------ */
  var activeHold = null;

  function clearHold(h) {
    if (!h) return;
    if (h.timer) clearTimeout(h.timer);
    h.el.classList.remove("d-hold-active", "d-hold-ready");
    h.el.removeAttribute("data-hold-state");
    h.el.style.removeProperty("--d-hold-dur");
  }

  function cancelActiveHold() {
    if (!activeHold) return;
    var h = activeHold;
    activeHold = null;
    clearHold(h);
  }

  window.addEventListener("pointerup", function () {
    if (!activeHold || activeHold.source !== "pointer") return;
    var h = activeHold;
    activeHold = null;
    var ready = h.ready;
    clearHold(h);
    if (ready) {
      h.onConfirm();
    } else {
      showToast("삭제하려면 버튼을 0.9초간 길게 누르세요.", "warn");
    }
  }, true);

  window.addEventListener("pointercancel", cancelActiveHold, true);
  window.addEventListener("blur", cancelActiveHold);
  window.addEventListener("keydown", function (e) {
    if (activeHold && e.key === "Escape") {
      e.preventDefault();
      cancelActiveHold();
    }
  }, true);

  function attachHoldConfirm(btn, mode, onConfirm) {
    btn.classList.add("d-hold-btn");
    btn.setAttribute("data-hold-mode", mode || "bar");

    function start(source, key) {
      cancelActiveHold();
      var h = {
        el: btn,
        source: source,
        key: key || "",
        ready: false,
        onConfirm: onConfirm,
        timer: 0
      };
      activeHold = h;
      btn.setAttribute("data-hold-state", "holding");
      btn.style.setProperty("--d-hold-dur", HOLD_MS + "ms");
      btn.classList.add("d-hold-active");
      h.timer = setTimeout(function () {
        if (activeHold !== h) return;
        h.ready = true;
        btn.setAttribute("data-hold-state", "ready");
        btn.classList.add("d-hold-ready");
      }, HOLD_MS);
    }

    btn.addEventListener("pointerdown", function (e) {
      if (e.button !== 0 || btn.disabled) return;
      e.preventDefault();
      start("pointer");
    });

    btn.addEventListener("pointerleave", function () {
      if (activeHold && activeHold.el === btn && activeHold.source === "pointer") {
        cancelActiveHold();
      }
    });

    btn.addEventListener("keydown", function (e) {
      if ((e.key === " " || e.key === "Enter") && !e.repeat && !btn.disabled) {
        e.preventDefault();
        start("key", e.key);
      }
    });

    btn.addEventListener("keyup", function (e) {
      if (!activeHold || activeHold.el !== btn || activeHold.source !== "key" || e.key !== activeHold.key) return;
      e.preventDefault();
      var h = activeHold;
      activeHold = null;
      var ready = h.ready;
      clearHold(h);
      if (ready) h.onConfirm();
      else showToast("삭제하려면 Space/Enter 키를 0.9초간 누르세요.", "warn");
    });
  }

  /* ------------------------------------------------------------------------
     Shell Rendering (Header + Left Rail + Viewport Toggle)
     ------------------------------------------------------------------------ */
  function renderHeader() {
    var meta = SECTION_META[state.activeSection] || { title: "컴패니언", icon: "robot" };
    var titleEl = document.getElementById("settings-page-title");
    var iconHost = document.querySelector("[data-header-icon]");
    if (titleEl) titleEl.textContent = meta.title;
    if (iconHost) iconHost.replaceChildren(icon(meta.icon));
  }

  function renderNav() {
    var nav = document.querySelector("[data-settings-sections]");
    if (!nav) return;
    var nodes = [];
    NAV_ITEMS.forEach(function (item) {
      if (item.kind === "group") {
        var lbl = el("div", "snav-group-lbl", item.label);
        lbl.setAttribute("aria-hidden", "true");
        nodes.push(lbl);
        return;
      }
      if (item.kind === "sep") {
        var sep = el("div", "snav-sep");
        sep.setAttribute("aria-hidden", "true");
        nodes.push(sep);
        return;
      }
      var btn = el("button", "snav-btn");
      btn.type = "button";
      btn.dataset.settingsSection = item.id;
      btn.setAttribute("aria-current", String(state.activeSection === item.id));

      var hasAttention = !!(item.attentionBadge && state.pendingCount > 0);
      var dot = el("span", "dot" + (hasAttention ? "" : " none"));
      var labelSpan = el("span", "", item.label);
      var cnt = el("span", "cnt", hasAttention ? String(state.pendingCount) : "");
      if (item.attentionBadge) cnt.dataset.soulNavBadge = "1";

      btn.append(dot, labelSpan, cnt);
      btn.addEventListener("click", function () {
        state.activeSection = item.id;
        renderAll();
      });
      nodes.push(btn);
    });
    nav.replaceChildren.apply(nav, nodes);
  }

  function updateRailBadge() {
    var btn = document.querySelector('[data-settings-section="companion_soul"]');
    if (!btn) return;
    var dot = btn.querySelector(".dot");
    var cnt = btn.querySelector(".cnt");
    if (dot) dot.classList.toggle("none", state.pendingCount <= 0);
    if (cnt) cnt.textContent = state.pendingCount > 0 ? String(state.pendingCount) : "";
  }

  /* ------------------------------------------------------------------------
     Sub-page 1: 컴패니언 (일반 · 디렉터 · 에이전트)
     ------------------------------------------------------------------------ */
  function renderCompanionGeneral(container) {
    var s = state.settings;
    var panel = el("div", "cs-panel");
    panel.dataset.subpage = "companion";

    // Section 1: 기본 동작
    var coreGroup = el("section", "cs-group");
    var enabled = !!s.companion_enabled;
    var coreHead = append(el("div", "cs-group-head"),
      append(el("div", "cs-group-head-left"),
        icon("robot"),
        el("h3", "", "기본 동작"),
        el("span", "cs-group-sub", "표시 여부와 무대 위치·크기 빠른 제어")),
      el("span", "cs-pill " + (enabled ? "ok" : "warn"), enabled ? "표시 중" : "비활성화됨"));
    coreGroup.append(coreHead);

    if (!enabled) {
      coreGroup.append(el("div", "cs-disabled-banner",
        "컴패니언 표시가 꺼져 있습니다. 지금도 아바타와 소울 설정은 미리 준비할 수 있습니다."));
    }

    var toggleRow = el("div", "srow");
    var toggleMeta = append(el("div", "kmeta"),
      append(el("div", "klabel-line"),
        el("span", "klabel", "컴패니언 활성화"),
        el("span", "skey", "companion_enabled")),
      el("p", "kdesc", "대시보드 우측 하단 무대에 3D 컴패니언 캐릭터를 표시합니다."));
    var toggleBtn = el("button", "tg");
    toggleBtn.type = "button";
    toggleBtn.setAttribute("role", "switch");
    toggleBtn.setAttribute("aria-checked", String(enabled));
    toggleBtn.setAttribute("aria-label", "컴패니언 활성화");
    toggleBtn.dataset.companionEnabledToggle = "1";
    toggleBtn.addEventListener("click", async function () {
      var next = !state.settings.companion_enabled;
      await api.updateSetting("companion_enabled", next);
      state.settings.companion_enabled = next;
      showToast(next ? "컴패니언 표시를 켰습니다." : "컴패니언 표시를 껐습니다.", "ok");
      renderContent();
    });
    toggleRow.append(toggleMeta, append(el("div", "kctl-inline"), toggleBtn));

    var stageRow = el("div", "srow");
    var stageMeta = append(el("div", "kmeta"),
      append(el("div", "klabel-line"),
        el("span", "klabel", "무대 빠른 동작")),
      el("p", "kdesc", "컴패니언의 무대 위치와 크기를 기본값으로 되돌립니다."));
    var homeBtn = el("button", "cs-btn sm soft-pri", "홈으로 복귀");
    homeBtn.type = "button";
    homeBtn.dataset.stageAction = "return-home";
    homeBtn.addEventListener("click", function () {
      showToast("컴패니언을 기본 위치로 복귀했습니다.", "ok");
    });
    var sizeBtn = el("button", "cs-btn sm", "크기 초기화");
    sizeBtn.type = "button";
    sizeBtn.dataset.stageAction = "reset-size";
    sizeBtn.addEventListener("click", function () {
      showToast("컴패니언 무대 크기를 초기화했습니다.", "ok");
    });
    stageRow.append(stageMeta, append(el("div", "kctl-inline"), homeBtn, sizeBtn));

    coreGroup.append(toggleRow, stageRow);
    panel.append(coreGroup);

    // Section 2: 디렉터 모드
    var dirGroup = el("section", "cs-group");
    var isAgentDirector = s.companion_director === "agent";
    var dirHead = append(el("div", "cs-group-head"),
      append(el("div", "cs-group-head-left"),
        icon("sliders"),
        el("h3", "", "디렉터 모드"),
        el("span", "cs-group-sub", "세션 이벤트에 반응하는 움직임과 말풍선 제어 방식")),
      el("span", "cs-pill " + (isAgentDirector ? "pri" : ""), isAgentDirector ? "AI 디렉터" : "규칙 기반"));
    dirGroup.append(dirHead);

    var modeRow = el("div", "srow");
    var modeMeta = append(el("div", "kmeta"),
      append(el("div", "klabel-line"),
        el("span", "klabel", "반응 디렉터"),
        el("span", "skey", "companion_director")),
      el("p", "kdesc", "내장 규칙(rules)으로 즉각 반응하거나 경량 AI 디렉터(agent)가 맥락에 맞춰 연출합니다."));

    var seg = el("div", "seg");
    seg.setAttribute("role", "group");
    seg.setAttribute("aria-label", "디렉터 모드 선택");
    [
      { value: "rules", label: "규칙 기반 (rules)" },
      { value: "agent", label: "AI 디렉터 (agent)" }
    ].forEach(function (opt) {
      var b = el("button", "", opt.label);
      b.type = "button";
      b.dataset.directorMode = opt.value;
      b.setAttribute("aria-pressed", String(s.companion_director === opt.value));
      b.addEventListener("click", async function () {
        if (state.settings.companion_director === opt.value) return;
        await api.updateSetting("companion_director", opt.value);
        state.settings.companion_director = opt.value;
        showToast("디렉터 모드를 " + opt.label + "(으)로 변경했습니다.", "ok");
        renderContent();
      });
      seg.append(b);
    });
    modeRow.append(modeMeta, append(el("div", "kctl-inline"), seg));
    dirGroup.append(modeRow);

    // Coupled AI Director inputs — shown ONLY when AI 디렉터 (agent) is active
    if (isAgentDirector) {
      var cdRow = el("div", "srow cs-coupled");
      cdRow.dataset.coupledDirector = "cooldown";
      var cdMeta = append(el("div", "kmeta"),
        append(el("div", "klabel-line"),
          el("span", "klabel", "쿨다운 (초)"),
          el("span", "skey", "companion_agent_cooldown_seconds")),
        el("p", "kdesc", "AI 디렉터를 연속 호출하기 전 최소 대기 시간입니다."));
      var cdInp = el("input", "inp");
      cdInp.type = "number";
      cdInp.min = "0";
      cdInp.max = "3600";
      cdInp.value = String(s.companion_agent_cooldown_seconds);
      cdInp.setAttribute("aria-label", "쿨다운 (초)");
      cdInp.addEventListener("change", async function () {
        var v = Math.max(0, Number(cdInp.value) || 0);
        cdInp.value = String(v);
        await api.updateSetting("companion_agent_cooldown_seconds", v);
        state.settings.companion_agent_cooldown_seconds = v;
        showToast("쿨다운을 " + v + "초로 저장했습니다.", "ok");
      });
      cdRow.append(cdMeta, append(el("div", "kctl-inline"), append(el("div", "num-ctl"), cdInp, el("span", "unit", "초"))));

      var capRow = el("div", "srow cs-coupled");
      capRow.dataset.coupledDirector = "hourly_cap";
      var capMeta = append(el("div", "kmeta"),
        append(el("div", "klabel-line"),
          el("span", "klabel", "시간당 최대 호출"),
          el("span", "skey", "companion_agent_hourly_cap")),
        el("p", "kdesc", "최근 1시간 동안 AI 디렉터가 호출될 수 있는 최대 횟수입니다."));
      var capInp = el("input", "inp");
      capInp.type = "number";
      capInp.min = "1";
      capInp.max = "500";
      capInp.value = String(s.companion_agent_hourly_cap);
      capInp.setAttribute("aria-label", "시간당 최대 호출");
      capInp.addEventListener("change", async function () {
        var v = Math.max(1, Number(capInp.value) || 1);
        capInp.value = String(v);
        await api.updateSetting("companion_agent_hourly_cap", v);
        state.settings.companion_agent_hourly_cap = v;
        showToast("시간당 최대 호출을 " + v + "회로 저장했습니다.", "ok");
      });
      capRow.append(capMeta, append(el("div", "kctl-inline"), append(el("div", "num-ctl"), capInp, el("span", "unit", "회/시간"))));

      dirGroup.append(cdRow, capRow);
    }

    panel.append(dirGroup);

    // Section 3: 컴패니언 에이전트 (Flat 2-row tonal surface)
    var agentGroup = el("section", "cs-group");
    var agentHead = append(el("div", "cs-group-head"),
      append(el("div", "cs-group-head-left"),
        icon("person"),
        el("h3", "", "컴패니언 에이전트"),
        el("span", "cs-group-sub", "각 컴패니언 세션이 실행될 능력 티어 (다음 실행부터 적용)")));
    agentGroup.append(agentHead);

    var tierOptions = [
      { value: "auto", label: "자동 (auto)" },
      { value: "small", label: "small" },
      { value: "medium", label: "medium" },
      { value: "large", label: "large" }
    ];

    var roles = [
      {
        id: "body",
        key: "companion_body_tier",
        label: "바디 티어 (body)",
        desc: "경량 코스메틱 퍼펫티어 — VRM 리액션과 무대 말풍선 한마디를 생성합니다."
      },
      {
        id: "work",
        key: "companion_work_tier",
        label: "워크 티어 (work)",
        desc: "고용량 모바일 풀 리드 — 메신저 대화, 소울·에피소드 메모리 및 서브에이전트를 조율합니다."
      }
    ];

    roles.forEach(function (role) {
      var row = el("div", "srow");
      row.dataset.agentRole = role.id;
      var meta = append(el("div", "kmeta"),
        append(el("div", "klabel-line"),
          el("span", "klabel", role.label),
          el("span", "skey", role.key)),
        el("p", "kdesc", role.desc));

      var selWrap = el("div", "cs-agent-select-wrap");
      var sel = el("select", "sel mono");
      sel.setAttribute("aria-label", role.label);
      sel.dataset.agentTierSelect = role.id;
      tierOptions.forEach(function (opt) {
        var o = el("option", "", opt.label);
        o.value = opt.value;
        sel.append(o);
      });
      sel.value = s[role.key] || "auto";

      var resolved = state.agentsData && state.agentsData[role.id];
      var readbackText = resolved
        ? [resolved.harness, resolved.model, resolved.effort].join(" · ")
        : "해석 중…";
      var readback = el("span", "cs-pill ok cs-agent-readback", readbackText);
      readback.dataset.agentReadback = role.id;

      sel.addEventListener("change", async function () {
        var next = sel.value;
        await api.updateSetting(role.key, next);
        state.settings[role.key] = next;
        state.agentsData = await api.getAgents();
        showToast(role.label + "를 " + next + "(으)로 설정했습니다.", "ok");
        renderContent();
      });

      selWrap.append(sel, readback);
      row.append(meta, selWrap);
      agentGroup.append(row);
    });

    panel.append(agentGroup);
    container.append(panel);
  }

  /* ------------------------------------------------------------------------
     Sub-page 2: 아바타 · 팩 (히어로 · 설치 목록 · 통합 추가 + 접힘 제작/고급)
     ------------------------------------------------------------------------ */
  function renderAvatarsPacks(container) {
    var data = state.packsData;
    var packs = data.packs || [];
    var activePack = packs.find(function (p) { return p.id === data.activeId; }) || null;
    var panel = el("div", "cs-panel");
    panel.dataset.subpage = "companion_avatars";

    // 1. 활성 아바타 히어로
    var hero = el("section", "cs-avatar-hero");
    hero.dataset.avatarHero = "1";
    var emblem = el("div", "cs-avatar-emblem" + (activePack ? "" : " is-empty"));
    emblem.append(avatarBustSvg());

    var info = el("div", "cs-avatar-info");
    if (activePack) {
      var titleRow = append(el("div", "cs-avatar-title-row"),
        el("span", "cs-avatar-name", activePack.name),
        el("span", "cs-pill", "v" + activePack.version));
      if (data.isAuto) {
        titleRow.append(el("span", "cs-pill ok", "자동 선택됨"));
      }
      var originLabel = activePack.origin && activePack.origin.official
        ? "공식 팩"
        : activePack.origin && activePack.origin.kind === "local"
          ? "로컬 VRM"
          : "원격 소스";
      info.append(
        titleRow,
        el("div", "cs-avatar-meta", "제작: " + activePack.author + " · " + originLabel + " (" + activePack.id + ")")
      );
    } else {
      info.append(
        append(el("div", "cs-avatar-title-row"), el("span", "cs-avatar-name", "활성화된 아바타가 없습니다")),
        el("div", "cs-avatar-meta", "아래 스토어나 .vrm 파일 업로드로 아바타를 추가하세요.")
      );
    }

    var heroActions = el("div", "cs-avatar-hero-actions");
    var isLocalActive = !!(activePack && activePack.origin && activePack.origin.kind === "local");
    var studioBtn = el("button", "cs-btn sm " + (isLocalActive ? "pri" : "ghost"));
    studioBtn.type = "button";
    studioBtn.append(icon("external"), el("span", "", "Control Rig Studio 열기"));
    studioBtn.disabled = !isLocalActive;
    studioBtn.title = isLocalActive
      ? "Control Rig Studio에서 포즈와 클립을 편집합니다"
      : "Control Rig Studio는 로컬 .vrm 팩에서만 사용할 수 있습니다";
    studioBtn.dataset.openStudio = "1";
    studioBtn.addEventListener("click", function () {
      if (!activePack) return;
      showToast(activePack.name + "의 Control Rig Studio 미리보기를 열었습니다.", "ok");
    });

    var autoBtn = el("button", "cs-btn sm soft-pri", data.isAuto ? "자동 선택 사용 중" : "자동 선택으로 전환");
    autoBtn.type = "button";
    autoBtn.disabled = data.isAuto || !packs.length;
    autoBtn.dataset.useAutoPack = "1";
    autoBtn.addEventListener("click", async function () {
      state.packsData = await api.applyPack("auto");
      showToast("아바타 선택을 자동(auto)으로 전환했습니다.", "ok");
      renderContent();
    });

    heroActions.append(studioBtn, autoBtn);
    hero.append(emblem, info, heroActions);
    panel.append(hero);

    // 2. 설치된 팩 목록 (Clean single-tier rows, ZERO 3D VRM badge spam)
    var installedGroup = el("section", "cs-group");
    var installedHead = append(el("div", "cs-group-head"),
      append(el("div", "cs-group-head-left"),
        icon("person"),
        el("h3", "", "설치된 팩 목록"),
        el("span", "cs-group-sub", "현재 기기에 설치된 아바타 팩")),
      el("span", "cs-pill", packs.length + "개 설치됨"));
    installedGroup.append(installedHead);

    var installedBody = el("div", "cs-group-body");
    if (!packs.length) {
      installedBody.append(el("div", "cs-mem-empty", "설치된 팩이 없습니다. 아래에서 아바타를 추가해 주세요."));
    } else {
      var list = el("ul", "cs-pack-list");
      list.dataset.installedPackList = "1";
      packs.forEach(function (pack) {
        var isActive = pack.id === data.activeId;
        var li = el("li", "cs-pack-row" + (isActive ? " is-active" : ""));
        li.dataset.packId = pack.id;

        var srcMeta = pack.origin && pack.origin.official
          ? "공식 레지스트리"
          : pack.origin && pack.origin.kind === "local"
            ? "로컬 · " + (pack.origin.source || pack.id)
            : "원격 소스";

        var main = append(el("div", "cs-pack-main"),
          append(el("div", "cs-pack-title"),
            el("strong", "", pack.name),
            isActive ? el("span", "cs-pill ok", "적용됨") : null),
          el("span", "cs-pack-meta", "v" + pack.version + " · " + srcMeta));

        var actions = el("div", "cs-pack-actions");
        if (!isActive) {
          var applyBtn = el("button", "cs-btn sm soft-pri", "적용");
          applyBtn.type = "button";
          applyBtn.dataset.applyPack = pack.id;
          applyBtn.addEventListener("click", async function () {
            state.packsData = await api.applyPack(pack.id);
            showToast(pack.name + " 아바타를 적용했습니다.", "ok");
            renderContent();
          });
          actions.append(applyBtn);
        }

        var exportBtn = el("button", "cs-ibtn");
        exportBtn.type = "button";
        exportBtn.title = "내보내기";
        exportBtn.setAttribute("aria-label", pack.name + " 내보내기");
        exportBtn.dataset.exportPack = pack.id;
        exportBtn.append(icon("download"));
        exportBtn.addEventListener("click", function () {
          showToast(pack.name + " (" + pack.id + ".zip) 내보내기를 준비했습니다.", "ok");
        });

        var delBtn = el("button", "cs-ibtn danger");
        delBtn.type = "button";
        delBtn.title = "길게 눌러 삭제 (0.9초)";
        delBtn.setAttribute("aria-label", pack.name + " 길게 눌러 삭제");
        delBtn.dataset.deletePack = pack.id;
        delBtn.append(icon("trash"));
        attachHoldConfirm(delBtn, "radial", async function () {
          await api.uninstallPack(pack.id);
          state.packsData = await api.getPacks();
          showToast(pack.name + " 팩을 삭제했습니다.", "ok");
          renderContent();
        });

        actions.append(exportBtn, delBtn);
        li.append(main, actions);
        list.append(li);
      });
      installedBody.append(list);
    }
    installedGroup.append(installedBody);
    panel.append(installedGroup);

    // 3. 아바타 추가 (통합: 공식·원격 스토어 + .vrm 파일 업로드 + 접힘 소스 URL)
    var addGroup = el("section", "cs-group");
    var addHead = append(el("div", "cs-group-head"),
      append(el("div", "cs-group-head-left"),
        icon("plus"),
        el("h3", "", "아바타 추가"),
        el("span", "cs-group-sub", "공식·원격 스토어에서 설치하거나 .vrm 파일을 직접 업로드")));
    addGroup.append(addHead);

    var addBody = el("div", "cs-group-body");

    // 3a. 공식 · 원격 스토어
    var storeBlock = el("div", "cs-sub-block");
    storeBlock.append(append(el("div", "cs-sub-head"),
      el("h4", "", "공식 · 원격 스토어"),
      el("span", "cs-group-sub", "등록된 소스에서 바로 설치")));

    var storeGrid = el("div", "cs-store-grid");
    (data.storeCatalog || []).forEach(function (item) {
      var card = el("div", "cs-store-card");
      card.dataset.storePack = item.id;
      var cardHead = append(el("div", "cs-store-head"),
        el("strong", "", item.name),
        el("span", "cs-pill", "v" + item.version));
      var desc = el("p", "cs-store-desc", item.description);
      var foot = el("div", "cs-store-foot");
      foot.append(el("span", "cs-pack-meta", item.source === "official" ? "공식 스토어" : "원격 저장소"));
      if (item.installed) {
        foot.append(el("span", "cs-pill ok", "설치됨"));
      } else {
        var instBtn = el("button", "cs-btn sm pri", "설치");
        instBtn.type = "button";
        instBtn.dataset.installStorePack = item.id;
        instBtn.addEventListener("click", async function () {
          instBtn.disabled = true;
          instBtn.textContent = "설치 중…";
          await api.installStorePack(item.id);
          state.packsData = await api.getPacks();
          showToast(item.name + " 팩을 설치했습니다.", "ok");
          renderContent();
        });
        foot.append(instBtn);
      }
      card.append(cardHead, desc, foot);
      storeGrid.append(card);
    });
    storeBlock.append(storeGrid);

    // Collapsible source URL list
    var srcDetails = el("details", "cs-disclosure inline");
    srcDetails.open = state.sourcesExpanded;
    srcDetails.addEventListener("toggle", function () {
      state.sourcesExpanded = srcDetails.open;
    });
    var srcSummary = el("summary");
    srcSummary.append(
      el("span", "", "원격 소스 URL 목록 (" + (data.sources || []).length + ")"),
      el("span", "cs-disclosure-chev", "▾"));
    srcDetails.append(srcSummary);

    var srcRows = el("div", "cs-source-rows");
    var addUrlForm = el("form", "cs-source-add-row");
    var urlInp = el("input", "inp mono");
    urlInp.type = "url";
    urlInp.placeholder = "https://github.com/owner/companion-packs";
    urlInp.value = state.sourceInput;
    urlInp.setAttribute("aria-label", "원격 소스 URL 추가");
    urlInp.addEventListener("input", function () { state.sourceInput = urlInp.value; });
    var urlAddBtn = el("button", "cs-btn sm soft-pri", "소스 추가");
    urlAddBtn.type = "submit";
    addUrlForm.addEventListener("submit", async function (e) {
      e.preventDefault();
      var res = await api.addSourceUrl(state.sourceInput);
      if (!res.ok) {
        showToast(res.error || "유효한 https:// URL을 입력하세요.", "warn");
        return;
      }
      state.sourceInput = "";
      state.packsData = await api.getPacks();
      showToast("원격 소스를 추가했습니다.", "ok");
      renderContent();
    });
    addUrlForm.append(urlInp, urlAddBtn);
    srcRows.append(addUrlForm);

    (data.sources || []).forEach(function (srcUrl) {
      var sItem = el("div", "cs-source-item");
      sItem.append(el("span", "cs-source-url", srcUrl));
      var rmBtn = el("button", "cs-btn sm ghost", "제거");
      rmBtn.type = "button";
      rmBtn.addEventListener("click", async function () {
        await api.removeSourceUrl(srcUrl);
        state.packsData = await api.getPacks();
        showToast("원격 소스를 제거했습니다.", "ok");
        renderContent();
      });
      sItem.append(rmBtn);
      srcRows.append(sItem);
    });
    srcDetails.append(srcRows);
    storeBlock.append(srcDetails);
    addBody.append(storeBlock);

    // 3b. .vrm 파일 업로드
    var vrmBlock = el("div", "cs-sub-block");
    vrmBlock.append(append(el("div", "cs-sub-head"), el("h4", "", ".vrm 파일 업로드")));

    var dropzone = el("div", "cs-vrm-dropzone");
    dropzone.dataset.vrmDropzone = "1";
    var fileInp = el("input", "cs-sr-only");
    fileInp.type = "file";
    fileInp.accept = ".vrm";
    fileInp.dataset.vrmFileInput = "1";

    async function handleVrmImport(name) {
      var res = await api.uploadVrm(name);
      state.packsData = await api.getPacks();
      if (res && res.pack) {
        showToast(res.pack.name + " (.vrm) 아바타를 설치하고 적용했습니다.", "ok");
      }
      renderContent();
    }

    fileInp.addEventListener("change", function () {
      var file = fileInp.files && fileInp.files[0];
      fileInp.value = "";
      if (file) handleVrmImport(file.name);
    });

    dropzone.addEventListener("dragover", function (e) {
      e.preventDefault();
      dropzone.dataset.drag = "over";
    });
    dropzone.addEventListener("dragleave", function () {
      delete dropzone.dataset.drag;
    });
    dropzone.addEventListener("drop", function (e) {
      e.preventDefault();
      delete dropzone.dataset.drag;
      var file = e.dataTransfer && e.dataTransfer.files && e.dataTransfer.files[0];
      if (file) handleVrmImport(file.name);
    });

    var pickBtn = el("button", "cs-btn sm pri");
    pickBtn.type = "button";
    pickBtn.append(icon("upload"), el("span", "", ".vrm 파일 선택"));
    pickBtn.addEventListener("click", function () { fileInp.click(); });

    var simBtn = el("button", "cs-btn sm soft-pri", "샘플 .vrm 업로드");
    simBtn.type = "button";
    simBtn.dataset.simulateVrmUpload = "1";
    simBtn.addEventListener("click", function () {
      handleVrmImport("aria-custom.vrm");
    });

    dropzone.append(
      append(el("div", "cs-vrm-drop-left"),
        append(el("div", "cs-vrm-icon"), icon("upload")),
        append(el("div", "cs-vrm-copy"),
          el("strong", "", ".vrm 파일 끌어놓기 또는 선택"),
          el("p", "", "VRM 0.x / 1.0 파일을 올리면 로컬 컴패니언 팩으로 즉시 패키징됩니다."))),
      append(el("div", "cs-vrm-actions"), pickBtn, simBtn, fileInp));
    vrmBlock.append(dropzone);
    addBody.append(vrmBlock);

    addGroup.append(addBody);
    panel.append(addGroup);

    // 4. 제작 · 고급 (.zip 가져오기 & 문서) — Collapsed by default (<details>)
    var advDetails = el("details", "cs-disclosure");
    advDetails.dataset.advancedDisclosure = "1";
    advDetails.open = state.advancedOpen;
    advDetails.addEventListener("toggle", function () {
      state.advancedOpen = advDetails.open;
    });

    var advSummary = el("summary");
    advSummary.append(
      append(el("div", "cs-group-head-left"),
        icon("gear"),
        el("h3", "", "제작 · 고급 (.zip 가져오기 & 문서)"),
        el("span", "cs-group-sub", "로컬 .zip 번들 가져오기 및 스키마 안내")),
      el("span", "cs-disclosure-chev", "▾"));
    advDetails.append(advSummary);

    var advBody = el("div", "cs-group-body");
    var advGrid = el("div", "cs-adv-grid");

    // Left: .zip bundle importer
    var zipCard = el("div", "cs-adv-card");
    zipCard.append(
      el("h4", "", ".zip 팩 번들 가져오기"),
      el("p", "", "직접 제작한 컴패니언 팩 또는 마켓플레이스 .zip 번들을 검증해 설치합니다."));
    var zipInp = el("input", "cs-sr-only");
    zipInp.type = "file";
    zipInp.accept = ".zip,application/zip";
    zipInp.addEventListener("change", async function () {
      var f = zipInp.files && zipInp.files[0];
      zipInp.value = "";
      if (!f) return;
      state.zipCandidate = await api.validateZipBundle(f.name);
      renderContent();
    });
    var zipChooseBtn = el("button", "cs-btn sm soft-pri", ".zip 파일 선택");
    zipChooseBtn.type = "button";
    zipChooseBtn.addEventListener("click", function () { zipInp.click(); });
    var zipSimBtn = el("button", "cs-btn sm", "샘플 .zip 검증");
    zipSimBtn.type = "button";
    zipSimBtn.dataset.simulateZipValidate = "1";
    zipSimBtn.addEventListener("click", async function () {
      state.zipCandidate = await api.validateZipBundle("creator-bundle-v1.zip");
      renderContent();
    });
    zipCard.append(append(el("div", "cs-vrm-actions"), zipChooseBtn, zipSimBtn, zipInp));

    if (state.zipCandidate && state.zipCandidate.packs) {
      var preview = el("div", "cs-sync-kv");
      preview.append(
        el("span", "", state.zipCandidate.filename + " (" + state.zipCandidate.packs.length + "개 팩 검증됨)"),
        (function () {
          var b = el("button", "cs-btn sm pri", "모두 가져오기");
          b.type = "button";
          b.dataset.confirmZipImport = "1";
          b.addEventListener("click", async function () {
            var res = await api.importZipPacks(state.zipCandidate.packs);
            state.zipCandidate = null;
            state.packsData = await api.getPacks();
            showToast(res.importedCount + "개 번들 팩을 가져왔습니다.", "ok");
            renderContent();
          });
          return b;
        })()
      );
      zipCard.append(preview);
    }

    // Right: Authoring docs & schema links
    var docsCard = el("div", "cs-adv-card");
    docsCard.append(
      el("h4", "", "제작 가이드 · 스키마"),
      el("p", "", "팩 매니페스트 규격과 Control Rig 연동 가이드를 확인하세요."));
    var docLinks = el("div", "cs-doc-links");
    [
      { key: "manifest", label: "manifest.json 스키마" },
      { key: "guide", label: "컴패니언 제작 가이드" },
      { key: "rig", label: "Control Rig 안내" }
    ].forEach(function (doc) {
      var linkBtn = el("button", "cs-doc-link");
      linkBtn.type = "button";
      linkBtn.dataset.authoringDoc = doc.key;
      linkBtn.append(el("span", "", doc.label), icon("external"));
      linkBtn.addEventListener("click", async function () {
        state.activeDocPreview = await api.getAuthoringDoc(doc.key);
        renderContent();
      });
      docLinks.append(linkBtn);
    });
    docsCard.append(docLinks);
    if (state.activeDocPreview) {
      docsCard.append(el("pre", "cs-doc-preview", state.activeDocPreview.title + "\n\n" + state.activeDocPreview.body));
    }

    advGrid.append(zipCard, docsCard);
    advBody.append(advGrid);
    advDetails.append(advBody);
    panel.append(advDetails);

    container.append(panel);
  }

  /* ------------------------------------------------------------------------
     Sub-page 3: 소울 · 메모리 (4탭 + 좌측 미승인 배지 연동)
     ------------------------------------------------------------------------ */
  function renderSoulMemory(container) {
    var soul = state.soulData;
    var panel = el("div", "cs-panel");
    panel.dataset.subpage = "companion_soul";

    // Top bar: Active Soul selector + 새 소울 action (NO companion_soul_dir here)
    var topbar = el("div", "cs-soul-topbar");
    var picker = el("div", "cs-soul-picker");
    var selId = "active-soul-select";
    var lbl = el("label", "", "활성 소울");
    lbl.setAttribute("for", selId);
    var soulSel = el("select", "sel");
    soulSel.id = selId;
    soulSel.dataset.activeSoulSelect = "1";
    (soul.souls || []).forEach(function (item) {
      var opt = el("option", "", item.label);
      opt.value = item.id;
      soulSel.append(opt);
    });
    soulSel.value = soul.activeSoulId;
    soulSel.addEventListener("change", async function () {
      state.soulData = await api.switchSoul(soulSel.value);
      state.personaDraft = state.soulData.persona;
      state.profileDraft = state.soulData.profile;
      state.personaDirty = false;
      state.profileDirty = false;
      showToast("활성 소울을 전환했습니다.", "ok");
      renderContent();
    });
    picker.append(lbl, soulSel);
    topbar.append(picker);

    if (!state.newSoulOpen) {
      var newBtn = el("button", "cs-btn sm soft-pri");
      newBtn.type = "button";
      newBtn.append(icon("plus"), el("span", "", "새 소울"));
      newBtn.dataset.newSoulBtn = "1";
      newBtn.addEventListener("click", function () {
        state.newSoulOpen = true;
        renderContent();
      });
      topbar.append(newBtn);
    } else {
      var form = el("form", "cs-new-soul-form");
      var inp = el("input", "inp");
      inp.type = "text";
      inp.placeholder = "예: 리뷰어, 어시스턴트";
      inp.value = state.newSoulName;
      inp.setAttribute("aria-label", "새 소울 이름");
      inp.addEventListener("input", function () { state.newSoulName = inp.value; });
      var createBtn = el("button", "cs-btn sm pri", "생성");
      createBtn.type = "submit";
      var cancelBtn = el("button", "cs-btn sm ghost", "취소");
      cancelBtn.type = "button";
      cancelBtn.addEventListener("click", function () {
        state.newSoulOpen = false;
        state.newSoulName = "";
        renderContent();
      });
      form.addEventListener("submit", async function (e) {
        e.preventDefault();
        var res = await api.createSoul(state.newSoulName);
        if (!res.ok) {
          showToast(res.error || "이름을 입력하세요.", "warn");
          return;
        }
        state.newSoulOpen = false;
        state.newSoulName = "";
        state.soulData = await api.getSoulState();
        state.personaDraft = state.soulData.persona;
        state.profileDraft = state.soulData.profile;
        state.personaDirty = false;
        state.profileDirty = false;
        showToast("새 소울 '" + res.label + "'을 생성했습니다.", "ok");
        renderContent();
      });
      form.append(inp, createBtn, cancelBtn);
      topbar.append(form);
    }
    panel.append(topbar);

    // 4 top-level tabs directly inside .scontent (ZERO double-tab chrome)
    var tabBar = el("div", "cs-mem-tabs");
    tabBar.setAttribute("role", "tablist");
    tabBar.setAttribute("aria-label", "소울 및 메모리 탭");

    var tabs = [
      { id: "soul", label: "소울" },
      { id: "approvals", label: "승인 대기", badge: state.pendingCount },
      { id: "episodes", label: "로컬 에피소드" },
      { id: "sync", label: "동기화 · 백업" }
    ];

    tabs.forEach(function (t) {
      var btn = el("button", "cs-mem-tab" + (state.memoryTab === t.id ? " active" : ""));
      btn.type = "button";
      btn.setAttribute("role", "tab");
      btn.setAttribute("aria-selected", String(state.memoryTab === t.id));
      btn.dataset.memoryTab = t.id;
      btn.append(el("span", "", t.label));
      if (typeof t.badge === "number" && t.badge > 0) {
        var b = el("span", "cs-mem-badge", String(t.badge));
        b.dataset.approvalsTabBadge = "1";
        btn.append(b);
      }
      btn.addEventListener("click", async function () {
        state.memoryTab = t.id;
        if (t.id === "approvals") {
          var p = await api.getPendingApprovals();
          state.pendingItems = p.items;
          state.pendingCount = p.count;
        } else if (t.id === "episodes") {
          state.episodesData = await api.getEpisodes(state.episodesQuery, state.episodesProject);
        }
        renderContent();
      });
      tabBar.append(btn);
    });
    panel.append(tabBar);

    if (state.memoryTab === "soul") {
      panel.append(renderSoulTab());
    } else if (state.memoryTab === "approvals") {
      panel.append(renderApprovalsTab());
    } else if (state.memoryTab === "episodes") {
      panel.append(renderEpisodesTab());
    } else {
      panel.append(renderSyncTab());
    }

    container.append(panel);
  }

  function renderSoulTab() {
    var soul = state.soulData;
    var pane = el("div", "cs-mem-pane");
    pane.dataset.memoryPane = "soul";

    // Persona preset chips
    var presetBar = el("div", "cs-mem-presets");
    presetBar.append(el("span", "cs-group-sub", "공식 프리셋:"));
    (soul.presets || []).forEach(function (preset) {
      var chip = el("button", "cs-preset-chip", preset.title);
      chip.type = "button";
      chip.dataset.personaPreset = preset.id;
      chip.setAttribute("aria-pressed", String(soul.activePresetId === preset.id && !state.personaDirty));
      chip.addEventListener("click", async function () {
        var res = await api.applyPersonaPreset(preset.id);
        state.soulData = await api.getSoulState();
        state.personaDraft = res.persona;
        state.personaDirty = false;
        showToast("'" + preset.title + "' 프리셋을 적용했습니다.", "ok");
        renderContent();
      });
      presetBar.append(chip);
    });
    pane.append(presetBar);

    // Editable persona.md & profile.md cards
    var grid = el("div", "cs-mem-doc-grid");
    [
      {
        target: "persona.md",
        hint: "컴패니언의 이름, 말투, 반응 성격을 정의합니다.",
        getVal: function () { return state.personaDraft; },
        setVal: function (v) { state.personaDraft = v; state.personaDirty = true; }
      },
      {
        target: "profile.md",
        hint: "기기 간 안전하게 동기화되는 장기 사용자 선호와 작업 맥락입니다.",
        getVal: function () { return state.profileDraft; },
        setVal: function (v) { state.profileDraft = v; state.profileDirty = true; }
      }
    ].forEach(function (doc) {
      var card = el("div", "cs-mem-card");
      var head = el("div", "cs-mem-card-head");
      head.append(el("h4", "mono", doc.target));
      var saveBtn = el("button", "cs-btn sm pri", "저장");
      saveBtn.type = "button";
      saveBtn.dataset.saveSoulDoc = doc.target;
      saveBtn.addEventListener("click", async function () {
        await api.saveSoulDoc(doc.target, doc.getVal());
        if (doc.target === "persona.md") state.personaDirty = false;
        else state.profileDirty = false;
        state.soulData = await api.getSoulState();
        showToast(doc.target + " 저장 완료.", "ok");
        renderContent();
      });
      head.append(saveBtn);

      var ta = el("textarea", "cs-mem-textarea mono");
      ta.rows = 6;
      ta.value = doc.getVal();
      ta.setAttribute("aria-label", doc.target + " 편집");
      ta.dataset.soulEditor = doc.target;
      ta.addEventListener("input", function () {
        doc.setVal(ta.value);
      });

      card.append(head, el("p", "cs-mem-hint", doc.hint), ta);
      grid.append(card);
    });
    pane.append(grid);

    // Active shards list
    var shardCard = el("div", "cs-mem-card");
    var shards = soul.shards || [];
    shardCard.append(append(el("div", "cs-mem-card-head"),
      el("h4", "", "활성 메모리 샤드"),
      el("span", "cs-pill", shards.length + "건")));

    if (!shards.length) {
      shardCard.append(el("div", "cs-mem-empty", "아직 기록된 메모리 샤드가 없습니다."));
    } else {
      var list = el("ul", "cs-mem-list");
      shards.forEach(function (sh) {
        var li = el("li", "cs-mem-item");
        li.append(
          append(el("div", "cs-mem-item-meta"),
            el("span", "cs-pill pri", sh.kind),
            el("span", "cs-mem-tag mono", sh.machineId),
            el("span", "cs-mem-time", sh.ts)),
          el("div", "cs-mem-item-body", sh.content)
        );
        list.append(li);
      });
      shardCard.append(list);
    }
    pane.append(shardCard);
    return pane;
  }

  function renderApprovalsTab() {
    var pane = el("div", "cs-mem-pane");
    pane.dataset.memoryPane = "approvals";
    pane.append(el("p", "cs-mem-hint",
      "개인정보·경로 필터가 감지한 메모리 제안입니다. 승인하면 Portable Soul 샤드에 기록되며, 승인/거절 시 좌측 배지가 즉시 갱신됩니다."));

    var items = state.pendingItems || [];
    if (!items.length) {
      pane.append(el("div", "cs-mem-empty", "승인 대기 중인 메모리 항목이 없습니다."));
      return pane;
    }

    var list = el("div", "cs-mem-list");
    list.dataset.pendingApprovalsList = "1";
    items.forEach(function (item) {
      var card = el("div", "cs-mem-card cs-mem-pending-card");
      card.dataset.pendingId = String(item.id);

      var meta = el("div", "cs-mem-item-meta");
      meta.append(el("span", "cs-pill warn mono", item.target));
      (item.findings || []).forEach(function (f) {
        meta.append(el("span", "cs-pill fail", f.category + ": " + f.sample));
      });
      meta.append(el("span", "cs-mem-time", item.createdAt));

      var ta = el("textarea", "cs-mem-textarea mono");
      ta.rows = 2;
      ta.value = item.content;
      ta.setAttribute("aria-label", "대기 메모리 내용 편집");

      var actions = el("div", "cs-pack-actions");
      var approveBtn = el("button", "cs-btn sm pri", "승인");
      approveBtn.type = "button";
      approveBtn.dataset.approvePending = String(item.id);
      approveBtn.addEventListener("click", async function () {
        var res = await api.approvePending(item.id, ta.value);
        var pending = await api.getPendingApprovals();
        state.pendingItems = pending.items;
        state.pendingCount = res.remainingCount;
        state.soulData = await api.getSoulState();
        updateRailBadge();
        showToast("메모리를 승인하여 Soul 샤드에 기록했습니다.", "ok");
        renderContent();
      });

      var rejectBtn = el("button", "cs-btn sm danger", "거절");
      rejectBtn.type = "button";
      rejectBtn.dataset.rejectPending = String(item.id);
      rejectBtn.addEventListener("click", async function () {
        var res = await api.rejectPending(item.id);
        var pending = await api.getPendingApprovals();
        state.pendingItems = pending.items;
        state.pendingCount = res.remainingCount;
        state.soulData = await api.getSoulState();
        updateRailBadge();
        showToast("대기 항목을 거절했습니다.", "ok");
        renderContent();
      });

      actions.append(approveBtn, rejectBtn);
      card.append(meta, ta, actions);
      list.append(card);
    });

    pane.append(list);
    return pane;
  }

  function renderEpisodesList(listHost) {
    var episodes = (state.episodesData && state.episodesData.episodes) || [];
    if (!episodes.length) {
      listHost.replaceChildren(el("div", "cs-mem-empty", "일치하는 로컬 에피소드가 없습니다."));
      return;
    }
    var ul = el("ul", "cs-mem-list");
    ul.dataset.episodesList = "1";
    episodes.forEach(function (ep) {
      var li = el("li", "cs-mem-item");
      li.dataset.episodeId = String(ep.id);

      var top = el("div", "cs-mem-item-top");
      var meta = el("div", "cs-mem-item-meta");
      meta.append(el("span", "cs-pill", ep.projectKey));
      (ep.tags || []).forEach(function (tag) {
        meta.append(el("span", "cs-mem-tag", "#" + tag));
      });
      meta.append(el("span", "cs-mem-time", ep.createdAt));

      var delBtn = el("button", "cs-btn sm danger", "길게 눌러 삭제");
      delBtn.type = "button";
      delBtn.title = "0.9초간 길게 눌러 에피소드 삭제";
      delBtn.dataset.deleteEpisode = String(ep.id);
      attachHoldConfirm(delBtn, "bar", async function () {
        await api.deleteEpisode(ep.id);
        state.episodesData = await api.getEpisodes(state.episodesQuery, state.episodesProject);
        showToast("로컬 에피소드를 삭제했습니다.", "ok");
        renderEpisodesList(listHost);
      });

      top.append(meta, delBtn);
      li.append(top, el("div", "cs-mem-item-body", ep.summary));
      ul.append(li);
    });
    listHost.replaceChildren(ul);
  }

  function renderEpisodesTab() {
    var pane = el("div", "cs-mem-pane");
    pane.dataset.memoryPane = "episodes";
    pane.append(el("p", "cs-mem-hint",
      "SQLite FTS5에 로컬 저장되는 프로젝트별 작업 기억입니다. Git 동기화나 Soul ZIP 내보내기에는 포함되지 않습니다."));

    var searchRow = el("div", "cs-mem-search-row");
    var qInp = el("input", "inp");
    qInp.type = "search";
    qInp.value = state.episodesQuery;
    qInp.placeholder = "로컬 에피소드 실시간 검색…";
    qInp.setAttribute("aria-label", "로컬 에피소드 검색");
    qInp.dataset.episodesSearch = "1";

    var projSel = el("select", "sel");
    projSel.setAttribute("aria-label", "프로젝트 필터");
    projSel.append(el("option", "", "모든 프로젝트"));
    projSel.firstChild.value = "";
    ((state.episodesData && state.episodesData.projects) || []).forEach(function (p) {
      var opt = el("option", "", p);
      opt.value = p;
      projSel.append(opt);
    });
    projSel.value = state.episodesProject;

    var listHost = el("div", "");
    listHost.dataset.episodesResults = "1";

    qInp.addEventListener("input", async function () {
      state.episodesQuery = qInp.value;
      state.episodesData = await api.getEpisodes(state.episodesQuery, state.episodesProject);
      renderEpisodesList(listHost);
    });

    projSel.addEventListener("change", async function () {
      state.episodesProject = projSel.value;
      state.episodesData = await api.getEpisodes(state.episodesQuery, state.episodesProject);
      renderEpisodesList(listHost);
    });

    searchRow.append(qInp, projSel);
    pane.append(searchRow, listHost);
    renderEpisodesList(listHost);
    return pane;
  }

  function renderSyncTab() {
    var pane = el("div", "cs-mem-pane");
    pane.dataset.memoryPane = "sync";

    // Single authoritative location for companion_soul_dir
    var dirCard = el("div", "cs-mem-card");
    dirCard.append(
      append(el("div", "cs-mem-card-head"),
        el("h4", "", "소울 저장 경로"),
        el("span", "skey", "companion_soul_dir")),
      el("p", "cs-mem-hint",
        "Portable Soul 폴더(persona.md, profile.md, 월간 샤드)가 저장될 절대 경로입니다. 비워 두면 ~/.ws/companion-soul을 사용합니다."));

    var dirRow = el("form", "cs-sync-dir-row");
    var dirInp = el("input", "inp mono");
    dirInp.type = "text";
    dirInp.value = state.soulDirDraft;
    dirInp.placeholder = "~/.ws/companion-soul";
    dirInp.setAttribute("aria-label", "소울 저장 경로");
    dirInp.dataset.soulDirInput = "1";
    dirInp.addEventListener("input", function () {
      state.soulDirDraft = dirInp.value;
      state.soulDirDirty = true;
    });
    var dirSaveBtn = el("button", "cs-btn sm pri", "경로 저장");
    dirSaveBtn.type = "submit";
    dirSaveBtn.dataset.soulDirSave = "1";
    dirRow.addEventListener("submit", async function (e) {
      e.preventDefault();
      var val = state.soulDirDraft.trim() || "~/.ws/companion-soul";
      await api.updateSetting("companion_soul_dir", val);
      state.settings.companion_soul_dir = val;
      state.soulDirDraft = val;
      state.soulDirDirty = false;
      state.soulData = await api.getSoulState();
      showToast("소울 저장 경로를 업데이트했습니다.", "ok");
      renderContent();
    });
    dirRow.append(dirInp, dirSaveBtn);
    dirCard.append(
      dirRow,
      append(el("div", "cs-sync-kv"),
        el("span", "cs-group-sub", "머신 샤드 ID"),
        el("code", "mono", state.soulData.machineId || "mac-studio-01"))
    );
    pane.append(dirCard);

    // ZIP Export / Import
    var zipCard = el("div", "cs-mem-card");
    zipCard.append(
      append(el("div", "cs-mem-card-head"), el("h4", "", "Portable Soul 백업 및 이동")),
      el("p", "cs-mem-hint",
        "현재 활성 소울의 페르소나와 머신 샤드를 .zip 아카이브로 내보내거나 다른 기기의 백업을 병합합니다."));

    var zipInp = el("input", "cs-sr-only");
    zipInp.type = "file";
    zipInp.accept = ".zip,application/zip";
    zipInp.addEventListener("change", async function () {
      var f = zipInp.files && zipInp.files[0];
      zipInp.value = "";
      if (!f) return;
      var res = await api.importSoulZip(f.name);
      state.soulData = await api.getSoulState();
      showToast(f.name + "에서 샤드 " + res.mergedCount + "건을 병합했습니다.", "ok");
      renderContent();
    });

    var exportBtn = el("button", "cs-btn sm soft-pri");
    exportBtn.type = "button";
    exportBtn.append(icon("download"), el("span", "", "ZIP 내보내기"));
    exportBtn.dataset.soulExportZip = "1";
    exportBtn.addEventListener("click", async function () {
      var res = await api.exportSoulZip();
      showToast(res.filename + " 내보내기 완료 (샤드 " + res.shardCount + "건).", "ok");
    });

    var importBtn = el("button", "cs-btn sm pri");
    importBtn.type = "button";
    importBtn.append(icon("upload"), el("span", "", "ZIP 가져오기"));
    importBtn.dataset.soulImportZip = "1";
    importBtn.addEventListener("click", async function () {
      var res = await api.importSoulZip("companion-soul-backup.zip");
      state.soulData = await api.getSoulState();
      showToast("백업 ZIP에서 샤드 " + res.mergedCount + "건을 병합했습니다.", "ok");
      renderContent();
    });

    zipCard.append(append(el("div", "cs-vrm-actions"), exportBtn, importBtn, zipInp));
    pane.append(zipCard);
    return pane;
  }

  /* ------------------------------------------------------------------------
     Stub View for Non-Companion Left-Rail Items
     ------------------------------------------------------------------------ */
  function renderStubSection(container, sectionId) {
    var meta = SECTION_META[sectionId] || { title: sectionId };
    var card = el("div", "cs-stub-card");
    card.append(
      el("h3", "", meta.title + " (IA 참조 영역)"),
      el("p", "", "이 프로토타입은 좌측 레일에 통합된 3개의 컴패니언 하위 페이지(컴패니언, 아바타 · 팩, 소울 · 메모리)의 정보 구조와 인터랙션을 검증합니다."),
      append(el("div", "cs-stub-actions"),
        (function () {
          var b = el("button", "cs-btn sm pri", "컴패니언으로 이동");
          b.type = "button";
          b.addEventListener("click", function () { state.activeSection = "companion"; renderAll(); });
          return b;
        })(),
        (function () {
          var b = el("button", "cs-btn sm soft-pri", "아바타 · 팩으로 이동");
          b.type = "button";
          b.addEventListener("click", function () { state.activeSection = "companion_avatars"; renderAll(); });
          return b;
        })(),
        (function () {
          var b = el("button", "cs-btn sm soft-pri", "소울 · 메모리로 이동");
          b.type = "button";
          b.addEventListener("click", function () { state.activeSection = "companion_soul"; renderAll(); });
          return b;
        })()
      )
    );
    container.replaceChildren(card);
  }

  /* ------------------------------------------------------------------------
     Root Render Orchestration & Viewport Frame Switcher
     ------------------------------------------------------------------------ */
  function renderContent() {
    var host = document.querySelector("[data-settings-content]");
    if (!host) return;
    host.replaceChildren();
    if (state.activeSection === "companion") {
      renderCompanionGeneral(host);
    } else if (state.activeSection === "companion_avatars") {
      renderAvatarsPacks(host);
    } else if (state.activeSection === "companion_soul") {
      renderSoulMemory(host);
    } else {
      renderStubSection(host, state.activeSection);
    }
  }

  function renderAll() {
    renderHeader();
    renderNav();
    renderContent();
  }

  function bindPreviewToolbar() {
    var stage = document.querySelector(".stage");
    var btns = document.querySelectorAll("[data-viewport-mode]");
    btns.forEach(function (btn) {
      btn.addEventListener("click", function () {
        var mode = btn.dataset.viewportMode;
        state.viewportMode = mode;
        btns.forEach(function (b) {
          b.setAttribute("aria-pressed", String(b.dataset.viewportMode === mode));
        });
        if (stage) {
          stage.dataset.viewport = mode;
          stage.classList.toggle("is-mobile-frame", mode === "mobile");
        }
      });
    });
  }

  async function init() {
    bindPreviewToolbar();
    var results = await Promise.all([
      api.getSettings(),
      api.getAgents(),
      api.getPacks(),
      api.getSoulState(),
      api.getPendingApprovals(),
      api.getEpisodes("", "")
    ]);
    state.settings = results[0].settings;
    state.agentsData = results[1];
    state.packsData = results[2];
    state.soulData = results[3];
    state.pendingItems = results[4].items;
    state.pendingCount = results[4].count;
    state.episodesData = results[5];

    state.personaDraft = state.soulData.persona || "";
    state.profileDraft = state.soulData.profile || "";
    state.soulDirDraft = state.settings.companion_soul_dir || "~/.ws/companion-soul";

    renderAll();
  }

  document.addEventListener("DOMContentLoaded", init);
})();
