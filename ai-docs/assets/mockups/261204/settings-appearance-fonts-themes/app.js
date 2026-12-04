(function (root) {
  "use strict";

  var FONT_AREAS = {
    ui: {
      cssVar: "--ws-font-ui",
      defaultVal: "var(--wb-sans)",
      placeholder: 'system-ui, -apple-system, "Segoe UI", "Noto Sans KR", sans-serif',
      presets: [
        { label: "System UI", value: "" },
        { label: "Pretendard", value: '"Pretendard", "Pretendard Variable", var(--wb-sans)' },
        { label: "Inter", value: '"Inter", "Noto Sans KR", sans-serif' },
        { label: "Segoe UI", value: '"Segoe UI", "Malgun Gothic", sans-serif' }
      ]
    },
    chat: {
      cssVar: "--ws-font-chat",
      defaultVal: "var(--wb-sans)",
      placeholder: 'system-ui, "Noto Sans KR", sans-serif',
      presets: [
        { label: "System UI", value: "" },
        { label: "Pretendard", value: '"Pretendard", "Noto Sans KR", sans-serif' },
        { label: "Noto Sans KR", value: '"Noto Sans KR", "Apple SD Gothic Neo", sans-serif' },
        { label: "Georgia (Serif)", value: 'Georgia, "Noto Serif KR", "Batang", serif' }
      ]
    },
    code: {
      cssVar: "--ws-font-code",
      defaultVal: "var(--wb-mono)",
      placeholder: 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace',
      presets: [
        { label: "System Mono", value: "" },
        { label: "JetBrains Mono", value: '"JetBrains Mono", "D2Coding", monospace' },
        { label: "Cascadia Code", value: '"Cascadia Code", Consolas, monospace' },
        { label: "Fira Code", value: '"Fira Code", Menlo, monospace' },
        { label: "Consolas", value: 'Consolas, "Courier New", monospace' }
      ]
    },
    term: {
      cssVar: "--ws-font-term",
      defaultVal: "var(--wb-mono)",
      placeholder: 'ui-monospace, Menlo, Consolas, monospace',
      presets: [
        { label: "System Mono", value: "" },
        { label: "JetBrains Mono", value: '"JetBrains Mono", monospace' },
        { label: "MesloLGS NF", value: '"MesloLGS NF", "Hack Nerd Font", monospace' },
        { label: "D2Coding", value: '"D2Coding", "NanumGothicCoding", monospace' },
        { label: "Cascadia Mono", value: '"Cascadia Mono", Consolas, monospace' }
      ]
    },
    messenger: {
      cssVar: "--ws-font-messenger",
      defaultVal: "var(--ws-font-ui)",
      placeholder: "UI 크롬 폰트 따름",
      presets: [
        { label: "UI 기본 따름", value: "" },
        { label: "Pretendard", value: '"Pretendard", "Noto Sans KR", sans-serif' },
        { label: "NanumSquareRound", value: '"NanumSquareRound", "Noto Sans KR", sans-serif' },
        { label: "Noto Sans KR", value: '"Noto Sans KR", "Malgun Gothic", sans-serif' }
      ]
    }
  };

  var PRESETS = {
    default: { name: "기본", label: "기본 (Default)" },
    butter: { name: "버터 옐로", label: "버터 옐로 (Butter)" },
    skyline: { name: "스카이 클린", label: "스카이 클린 (Skyline)" },
    channel: { name: "채널 피드", label: "채널 피드 (Channel)" },
    mint: { name: "민트 버블", label: "민트 버블 (Mint)" },
    forest: { name: "포레스트 챗", label: "포레스트 챗 (Forest)" }
  };

  var NAV_TITLES = {
    workflow: "워크플로 · 기본 · 화이트보드",
    execution: "워크플로 · 실행 · 워크트리",
    compaction: "워크플로 · 컴팩션",
    review: "워크플로 · 리뷰 · 티켓",
    prompts: "워크플로 · 프롬프트",
    appearance: "외관 · 테마 · 폰트 · 메신저",
    agents: "에이전트 · 티어",
    tier_routing: "티어 라우팅",
    account: "계정",
    voice: "음성",
    companion: "컴패니언 · 일반",
    companion_avatars: "컴패니언 · 아바타 · 팩",
    companion_soul: "컴패니언 · 소울 · 메모리",
    hosted: "시스템 · 호스팅 세션",
    adapters: "시스템 · 하네스 어댑터",
    extensions: "시스템 · 확장 기능"
  };

  function rgbToHex(rgb) {
    if (!rgb) return "-";
    if (rgb === "transparent" || rgb === "rgba(0, 0, 0, 0)") return "transparent";
    var m = rgb.match(/\d+/g);
    if (!m || m.length < 3) return rgb;
    var r = Number(m[0]).toString(16).padStart(2, "0");
    var g = Number(m[1]).toString(16).padStart(2, "0");
    var b = Number(m[2]).toString(16).padStart(2, "0");
    return "#" + r + g + b;
  }

  function init() {
    var doc = root.document;
    var html = doc.documentElement;
    var stage = doc.querySelector(".stage");
    var livePopup = doc.getElementById("live-cm-popup");
    var liveThread = doc.getElementById("live-cm-thread");
    var liveCodeSample = doc.getElementById("live-cm-code-sample");
    var livePresetTag = doc.getElementById("live-cm-preset-tag");
    var statusCounter = doc.getElementById("appearance-status-counter");
    var swatchesEl = doc.getElementById("palette-swatches");
    var modeChip = doc.getElementById("palette-mode-chip");
    var previewThemePill = doc.getElementById("preview-theme-pill");
    var previewThemePillTxt = doc.getElementById("preview-theme-pill-txt");

    var state = {
      themeChoice: "dark",
      resolvedTheme: "dark",
      cmTheme: "default",
      fonts: { ui: "", chat: "", code: "", term: "", messenger: "" }
    };

    function resolveTheme(choice) {
      if (choice === "light" || choice === "dark") return choice;
      if (root.matchMedia && root.matchMedia("(prefers-color-scheme: light)").matches) {
        return "light";
      }
      return "dark";
    }

    function applyTheme(choice) {
      state.themeChoice = choice;
      state.resolvedTheme = resolveTheme(choice);
      html.setAttribute("data-theme", state.resolvedTheme);

      doc.querySelectorAll("[data-theme-choice]").forEach(function (btn) {
        btn.setAttribute("aria-pressed", String(btn.dataset.themeChoice === choice));
      });
      doc.querySelectorAll("[data-quick-theme]").forEach(function (btn) {
        btn.setAttribute("aria-pressed", String(btn.dataset.quickTheme === state.resolvedTheme));
      });

      var isDark = state.resolvedTheme === "dark";
      if (modeChip) {
        modeChip.textContent = (isDark ? "Dark" : "Light") + " 모드 팔레트";
      }
      if (previewThemePillTxt) {
        previewThemePillTxt.textContent = isDark ? "라이트에서도 확인" : "다크로 돌아가기";
      }
      updateSwatches();
    }

    function updateSwatches() {
      if (!swatchesEl || !livePopup) return;
      var cs = root.getComputedStyle(livePopup);
      var items = [
        { label: "캔버스 배경", color: cs.getPropertyValue("--cm-bg").trim() || cs.backgroundColor },
        { label: "헤더 표면", color: cs.getPropertyValue("--cm-header").trim() },
        { label: "AI 말풍선", color: cs.getPropertyValue("--cm-bubble-ai").trim() },
        { label: state.cmTheme === "channel" ? "내 피드 강조" : "내 말풍선", color: cs.getPropertyValue("--cm-bubble-user").trim() }
      ];
      swatchesEl.textContent = "";
      items.forEach(function (item) {
        var box = doc.createElement("div");
        box.className = "swatch-item";
        var chip = doc.createElement("span");
        chip.className = "swatch-chip";
        chip.style.background = item.color === "transparent" ? "repeating-conic-gradient(#8883 0% 25%, transparent 0% 50%) 50% / 8px 8px" : item.color;
        var meta = doc.createElement("div");
        meta.className = "swatch-meta";
        var lbl = doc.createElement("span");
        lbl.className = "swatch-lbl";
        lbl.textContent = item.label;
        var hex = doc.createElement("span");
        hex.className = "swatch-hex";
        hex.textContent = rgbToHex(item.color);
        meta.append(lbl, hex);
        box.append(chip, meta);
        swatchesEl.append(box);
      });
    }

    function updateCounter() {
      var changed = Object.keys(state.fonts).filter(function (k) {
        return state.fonts[k].trim() !== "";
      }).length;
      if (statusCounter) {
        statusCounter.textContent = "로컬 폰트 " + changed + "개 변경 · 메신저 테마: " + state.cmTheme;
      }
    }

    function applyFont(area, value) {
      var spec = FONT_AREAS[area];
      if (!spec) return;
      var trimmed = (value || "").trim();
      state.fonts[area] = trimmed;
      if (trimmed) {
        var applied = area === "term" ? trimmed + ', "WsNerdSymbols", monospace' : trimmed;
        html.style.setProperty(spec.cssVar, applied);
      } else {
        html.style.removeProperty(spec.cssVar);
      }

      var card = doc.querySelector('[data-font-area="' + area + '"]');
      if (card) {
        card.classList.toggle("is-custom", trimmed !== "");
        var input = card.querySelector('[data-font-input="' + area + '"]');
        if (input && input.value !== value) input.value = value;
        var resetBtn = card.querySelector('[data-font-reset="' + area + '"]');
        if (resetBtn) resetBtn.disabled = trimmed === "";
        card.querySelectorAll(".fpill").forEach(function (pill) {
          pill.setAttribute("aria-pressed", String(pill.dataset.presetValue === trimmed));
        });
      }
      updateCounter();
    }

    function initFontControls() {
      Object.keys(FONT_AREAS).forEach(function (area) {
        var spec = FONT_AREAS[area];
        var card = doc.querySelector('[data-font-area="' + area + '"]');
        if (!card) return;
        var presetsWrap = card.querySelector(".font-presets");
        var input = card.querySelector('[data-font-input="' + area + '"]');
        var resetBtn = card.querySelector('[data-font-reset="' + area + '"]');

        if (input) {
          input.placeholder = spec.placeholder;
          input.addEventListener("input", function () {
            applyFont(area, input.value);
          });
        }
        if (resetBtn) {
          resetBtn.disabled = true;
          resetBtn.addEventListener("click", function () {
            if (input) input.value = "";
            applyFont(area, "");
          });
        }
        if (presetsWrap) {
          spec.presets.forEach(function (preset) {
            var pill = doc.createElement("button");
            pill.type = "button";
            pill.className = "fpill";
            pill.textContent = preset.label;
            pill.dataset.presetValue = preset.value;
            pill.setAttribute("aria-pressed", String(preset.value === ""));
            pill.addEventListener("click", function () {
              if (input) input.value = preset.value;
              applyFont(area, preset.value);
            });
            presetsWrap.append(pill);
          });
        }
      });

      var resetAllBtn = doc.getElementById("reset-all-fonts-btn");
      if (resetAllBtn) {
        resetAllBtn.addEventListener("click", function () {
          Object.keys(FONT_AREAS).forEach(function (area) {
            var input = doc.querySelector('[data-font-input="' + area + '"]');
            if (input) input.value = "";
            applyFont(area, "");
          });
        });
      }
    }

    function applyMessengerPreset(id) {
      if (!PRESETS[id]) return;
      state.cmTheme = id;
      html.setAttribute("data-cm-theme", id);
      if (livePopup) livePopup.setAttribute("data-cm-theme", id);
      if (liveCodeSample) {
        liveCodeSample.textContent = 'root.dataset.cmTheme = "' + id + '";';
      }
      if (livePresetTag) {
        livePresetTag.textContent = "테마: " + PRESETS[id].name + " (" + id + ")";
      }

      doc.querySelectorAll("[data-preset-card]").forEach(function (card) {
        card.setAttribute("aria-checked", String(card.dataset.presetCard === id));
      });
      updateCounter();
      updateSwatches();
    }

    function initPresets() {
      doc.querySelectorAll("[data-preset-card]").forEach(function (card) {
        card.addEventListener("click", function () {
          applyMessengerPreset(card.dataset.presetCard);
        });
      });
    }

    function initThemeControls() {
      doc.querySelectorAll("[data-theme-choice]").forEach(function (btn) {
        btn.addEventListener("click", function () {
          applyTheme(btn.dataset.themeChoice);
        });
      });
      doc.querySelectorAll("[data-quick-theme]").forEach(function (btn) {
        btn.addEventListener("click", function () {
          applyTheme(btn.dataset.quickTheme);
        });
      });
      if (previewThemePill) {
        previewThemePill.addEventListener("click", function () {
          applyTheme(state.resolvedTheme === "dark" ? "light" : "dark");
        });
      }
    }

    function initViewportAndNav() {
      doc.querySelectorAll("[data-viewport]").forEach(function (btn) {
        btn.addEventListener("click", function () {
          var mode = btn.dataset.viewport;
          if (stage) stage.setAttribute("data-viewport-mode", mode);
          doc.querySelectorAll("[data-viewport]").forEach(function (b) {
            b.setAttribute("aria-pressed", String(b === btn));
          });
        });
      });

      var banner = doc.getElementById("other-section-banner");
      var bannerTitle = doc.getElementById("other-section-title");
      var returnBtn = doc.querySelector("[data-return-appearance]");
      var navBtns = Array.from(doc.querySelectorAll("[data-settings-section]"));

      function selectNav(sec) {
        navBtns.forEach(function (b) {
          var active = b.dataset.settingsSection === sec;
          b.setAttribute("aria-current", String(active));
          var dot = b.querySelector(".dot");
          if (dot) dot.classList.toggle("none", !active);
        });
        if (banner && bannerTitle) {
          if (sec === "appearance") {
            banner.hidden = true;
          } else {
            bannerTitle.textContent = NAV_TITLES[sec] || sec;
            banner.hidden = false;
          }
        }
      }

      navBtns.forEach(function (b) {
        b.addEventListener("click", function () {
          selectNav(b.dataset.settingsSection);
        });
      });
      if (returnBtn) {
        returnBtn.addEventListener("click", function () {
          selectNav("appearance");
        });
      }
    }

    function initSearchFilter() {
      var searchInput = doc.querySelector("[data-appearance-search]");
      if (!searchInput) return;
      searchInput.addEventListener("input", function () {
        var q = searchInput.value.trim().toLowerCase();
        doc.querySelectorAll("[data-search-text]").forEach(function (node) {
          if (!q) {
            node.hidden = false;
            return;
          }
          var hay = (node.getAttribute("data-search-text") + " " + node.textContent).toLowerCase();
          node.hidden = hay.indexOf(q) < 0;
        });
      });
    }

    function initPreviewComposer() {
      var input = doc.getElementById("live-cm-input");
      var sendBtn = doc.getElementById("live-cm-send");
      if (!input || !sendBtn || !liveThread) return;

      function appendUserMessage() {
        var text = input.value.trim();
        if (!text) return;
        var now = new Date();
        var hh = String(now.getHours()).padStart(2, "0");
        var mm = String(now.getMinutes()).padStart(2, "0");
        var hhmm = hh + ":" + mm;

        var msg = doc.createElement("div");
        msg.className = "ws-cm-msg user";

        var av = doc.createElement("div");
        av.className = "ws-cm-msg-av user-av";
        av.setAttribute("aria-hidden", "true");
        av.textContent = "나";

        var col = doc.createElement("div");
        col.className = "ws-cm-msg-col";

        var srow = doc.createElement("div");
        srow.className = "ws-cm-sender-row";
        var sender = doc.createElement("span");
        sender.className = "ws-cm-sender";
        sender.textContent = "사용자";
        var itime = doc.createElement("time");
        itime.className = "ws-cm-inline-time";
        itime.textContent = hhmm;
        srow.append(sender, itime);

        var line = doc.createElement("div");
        line.className = "ws-cm-bubble-line";
        var bub = doc.createElement("div");
        bub.className = "ws-cm-bubble ws-cm-md";
        var p = doc.createElement("p");
        p.className = "ws-cm-md-p";
        p.textContent = text;
        bub.append(p);
        var time = doc.createElement("time");
        time.className = "ws-cm-time";
        time.textContent = hhmm;
        line.append(bub, time);

        col.append(srow, line);
        msg.append(av, col);
        liveThread.append(msg);
        liveThread.scrollTop = liveThread.scrollHeight;
        input.value = "";
      }

      sendBtn.addEventListener("click", appendUserMessage);
      input.addEventListener("keydown", function (ev) {
        if (ev.key === "Enter" && !ev.isComposing) {
          ev.preventDefault();
          appendUserMessage();
        }
      });
    }

    initFontControls();
    initPresets();
    initThemeControls();
    initViewportAndNav();
    initSearchFilter();
    initPreviewComposer();
    applyTheme("dark");
    applyMessengerPreset("default");
  }

  if (root.document.readyState === "loading") {
    root.document.addEventListener("DOMContentLoaded", init);
  } else {
    init();
  }
})(window);
