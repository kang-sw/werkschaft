(function (root) {
  "use strict";

  var SYSTEM_FONTS = [
    { name: "Pretendard", cat: "한글 · UI", stack: '"Pretendard", "Noto Sans KR", sans-serif', kind: "sans" },
    { name: "Pretendard Variable", cat: "한글 · UI", stack: '"Pretendard Variable", "Pretendard", sans-serif', kind: "sans" },
    { name: "SUIT", cat: "한글 · UI", stack: '"SUIT", "Noto Sans KR", sans-serif', kind: "sans" },
    { name: "Wanted Sans", cat: "한글 · UI", stack: '"Wanted Sans", "Noto Sans KR", sans-serif', kind: "sans" },
    { name: "Noto Sans KR", cat: "한글 · UI", stack: '"Noto Sans KR", "Apple SD Gothic Neo", sans-serif', kind: "sans" },
    { name: "Malgun Gothic", cat: "한글 · OS", stack: '"Malgun Gothic", "맑은 고딕", sans-serif', kind: "sans" },
    { name: "Apple SD Gothic Neo", cat: "한글 · OS", stack: '"Apple SD Gothic Neo", "Noto Sans KR", sans-serif', kind: "sans" },
    { name: "NanumSquareRound", cat: "한글 · 라운드", stack: '"NanumSquareRound", "Noto Sans KR", sans-serif', kind: "sans" },
    { name: "IBM Plex Sans KR", cat: "한글 · UI", stack: '"IBM Plex Sans KR", "Noto Sans KR", sans-serif', kind: "sans" },
    { name: "Inter", cat: "UI · 영문", stack: '"Inter", "Pretendard", sans-serif', kind: "sans" },
    { name: "Segoe UI", cat: "UI · OS", stack: '"Segoe UI", "Malgun Gothic", sans-serif', kind: "sans" },
    { name: "SF Pro Text", cat: "UI · OS", stack: '"SF Pro Text", -apple-system, sans-serif', kind: "sans" },
    { name: "RIDIBatang", cat: "세리프 · 본문", stack: '"RIDIBatang", "Noto Serif KR", Georgia, serif', kind: "serif" },
    { name: "Noto Serif KR", cat: "세리프 · 본문", stack: '"Noto Serif KR", Georgia, serif', kind: "serif" },
    { name: "Georgia", cat: "세리프 · OS", stack: 'Georgia, "Noto Serif KR", serif', kind: "serif" },
    { name: "JetBrains Mono", cat: "코딩 · 모노", stack: '"JetBrains Mono", "D2Coding", monospace', kind: "mono" },
    { name: "Cascadia Code", cat: "코딩 · 모노", stack: '"Cascadia Code", Consolas, monospace', kind: "mono" },
    { name: "Cascadia Mono", cat: "터미널 · 모노", stack: '"Cascadia Mono", Consolas, monospace', kind: "mono" },
    { name: "Fira Code", cat: "코딩 · 모노", stack: '"Fira Code", Menlo, monospace', kind: "mono" },
    { name: "IBM Plex Mono", cat: "코딩 · 모노", stack: '"IBM Plex Mono", monospace', kind: "mono" },
    { name: "SF Mono", cat: "코딩 · OS", stack: '"SF Mono", Menlo, monospace', kind: "mono" },
    { name: "Consolas", cat: "코딩 · OS", stack: 'Consolas, "Courier New", monospace', kind: "mono" },
    { name: "D2Coding", cat: "한글 · 모노", stack: '"D2Coding", "NanumGothicCoding", monospace', kind: "mono" },
    { name: "NanumGothicCoding", cat: "한글 · 모노", stack: '"NanumGothicCoding", "D2Coding", monospace', kind: "mono" },
    { name: "Sarasa Mono K", cat: "한글 · 모노", stack: '"Sarasa Mono K", "D2Coding", monospace', kind: "mono" },
    { name: "MesloLGS NF", cat: "터미널 · Nerd", stack: '"MesloLGS NF", "Hack Nerd Font", monospace', kind: "mono" },
    { name: "Hack Nerd Font", cat: "터미널 · Nerd", stack: '"Hack Nerd Font", "MesloLGS NF", monospace', kind: "mono" }
  ];

  var FONT_AREAS = {
    ui: {
      cssVar: "--ws-font-ui",
      preferKind: "sans",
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
      preferKind: "sans",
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
      preferKind: "mono",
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
      preferKind: "mono",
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
      preferKind: "sans",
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

  function fuzzyMatch(query, target) {
    var q = query.trim().toLowerCase();
    if (!q) return { score: 0, indices: [] };
    var t = target.toLowerCase();
    var indices = [];
    var qi = 0;
    var score = 0;
    var prev = -1;
    for (var ti = 0; ti < t.length && qi < q.length; ti++) {
      if (t[ti] === q[qi]) {
        indices.push(ti);
        if (ti === 0) score += 12;
        else if (t[ti - 1] === " " || t[ti - 1] === "-") score += 8;
        if (prev === ti - 1) score += 6;
        else score += 1;
        prev = ti;
        qi++;
      }
    }
    if (qi < q.length) return null;
    score -= (t.length - q.length) * 0.1;
    return { score: score, indices: indices };
  }

  function appendHighlightedName(doc, container, text, indices) {
    if (!indices || !indices.length) {
      container.textContent = text;
      return;
    }
    var set = new Set(indices);
    var buf = "";
    var inMark = false;
    function flush() {
      if (!buf) return;
      if (inMark) {
        var m = doc.createElement("mark");
        m.textContent = buf;
        container.append(m);
      } else {
        container.append(doc.createTextNode(buf));
      }
      buf = "";
    }
    for (var i = 0; i < text.length; i++) {
      var hit = set.has(i);
      if (hit !== inMark) {
        flush();
        inMark = hit;
      }
      buf += text[i];
    }
    flush();
  }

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
    var capToggleBtn = doc.getElementById("font-cap-toggle");
    var capLabel = doc.getElementById("font-cap-label");

    var state = {
      themeChoice: "dark",
      resolvedTheme: "dark",
      cmTheme: "default",
      localFontsConnected: true,
      openComboArea: null,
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
        { label: "창 헤더", color: cs.getPropertyValue("--cm-header").trim() },
        { label: "캔버스 배경", color: cs.getPropertyValue("--cm-bg").trim() || cs.backgroundColor },
        { label: "AI 말풍선", color: cs.getPropertyValue("--cm-bubble-ai").trim() },
        { label: state.cmTheme === "channel" ? "전송 버튼" : "내 말풍선", color: state.cmTheme === "channel" ? cs.getPropertyValue("--cm-send-bg").trim() : cs.getPropertyValue("--cm-bubble-user").trim() }
      ];
      swatchesEl.textContent = "";
      items.forEach(function (item) {
        var box = doc.createElement("div");
        box.className = "swatch-item";
        var chip = doc.createElement("span");
        chip.className = "swatch-chip";
        chip.style.background = item.color === "transparent"
          ? "repeating-conic-gradient(#8883 0% 25%, transparent 0% 50%) 50% / 8px 8px"
          : item.color;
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

    function closeAllDropdowns() {
      state.openComboArea = null;
      doc.querySelectorAll(".font-card.is-dropdown-open").forEach(function (c) {
        c.classList.remove("is-dropdown-open");
      });
      doc.querySelectorAll(".font-dropdown").forEach(function (dd) {
        dd.hidden = true;
      });
      doc.querySelectorAll(".font-input[aria-expanded]").forEach(function (inp) {
        inp.setAttribute("aria-expanded", "false");
      });
    }

    function renderDropdown(area, query, forceShowAll) {
      var spec = FONT_AREAS[area];
      var card = doc.querySelector('[data-font-area="' + area + '"]');
      if (!card || !spec) return;
      var dd = card.querySelector(".font-dropdown");
      var input = card.querySelector('[data-font-input="' + area + '"]');
      if (!dd || !input) return;

      dd.textContent = "";

      if (!state.localFontsConnected) {
        var banner = doc.createElement("div");
        banner.className = "font-dd-banner";
        banner.textContent = "브라우저 로컬 폰트 API 미지원(Safari/Firefox/HTTP LAN) — 추천 스택 목록 또는 CSS 직접 입력을 사용합니다.";
        dd.append(banner);
      }

      var pool = state.localFontsConnected
        ? SYSTEM_FONTS
        : SYSTEM_FONTS.filter(function (f) { return f.kind === spec.preferKind || f.name === "Noto Sans KR" || f.name === "Pretendard"; }).slice(0, 8);

      var q = forceShowAll ? "" : (query || "");
      var matches = [];
      pool.forEach(function (f) {
        var hit = fuzzyMatch(q, f.name);
        if (!hit) return;
        var kindBoost = f.kind === spec.preferKind ? 4 : 0;
        matches.push({ font: f, score: hit.score + kindBoost, indices: hit.indices });
      });

      matches.sort(function (a, b) {
        if (b.score !== a.score) return b.score - a.score;
        return a.font.name.localeCompare(b.font.name);
      });

      var head = doc.createElement("div");
      head.className = "font-dd-head";
      var headLeft = doc.createElement("span");
      headLeft.textContent = state.localFontsConnected
        ? "queryLocalFonts() · " + matches.length + "개 폰트"
        : "폴백 추천 목록 · " + matches.length + "개";
      var headRight = doc.createElement("span");
      headRight.textContent = "↑↓ 이동 · Enter 선택";
      head.append(headLeft, headRight);
      dd.append(head);

      if (matches.length === 0) {
        var empty = doc.createElement("div");
        empty.className = "font-dd-empty";
        empty.textContent = "일치하는 로컬 폰트가 없습니다. 입력한 CSS font-family가 그대로 적용됩니다.";
        dd.append(empty);
      } else {
        matches.forEach(function (m, idx) {
          var opt = doc.createElement("button");
          opt.type = "button";
          opt.className = "font-opt" + (idx === 0 ? " is-highlighted" : "") + (state.fonts[area] === m.font.stack ? " is-selected" : "");
          opt.setAttribute("role", "option");
          opt.dataset.stack = m.font.stack;

          var main = doc.createElement("span");
          main.className = "font-opt-main";
          var nameSpan = doc.createElement("span");
          nameSpan.className = "font-opt-name";
          nameSpan.style.fontFamily = m.font.stack;
          appendHighlightedName(doc, nameSpan, m.font.name, m.indices);
          main.append(nameSpan);

          var cat = doc.createElement("span");
          cat.className = "font-opt-cat";
          cat.textContent = m.font.cat;

          opt.append(main, cat);
          opt.addEventListener("mousedown", function (ev) {
            ev.preventDefault();
            input.value = m.font.stack;
            applyFont(area, m.font.stack);
            closeAllDropdowns();
          });
          dd.append(opt);
        });
      }

      closeAllDropdowns();
      state.openComboArea = area;
      card.classList.add("is-dropdown-open");
      dd.hidden = false;
      input.setAttribute("aria-expanded", "true");
    }

    function moveHighlight(area, delta) {
      var card = doc.querySelector('[data-font-area="' + area + '"]');
      if (!card) return;
      var dd = card.querySelector(".font-dropdown");
      if (!dd || dd.hidden) return;
      var opts = Array.from(dd.querySelectorAll(".font-opt"));
      if (!opts.length) return;
      var cur = opts.findIndex(function (o) { return o.classList.contains("is-highlighted"); });
      if (cur >= 0) opts[cur].classList.remove("is-highlighted");
      var next = (cur + delta + opts.length) % opts.length;
      opts[next].classList.add("is-highlighted");
      opts[next].scrollIntoView({ block: "nearest" });
    }

    function initFontControls() {
      if (capToggleBtn && capLabel) {
        capToggleBtn.addEventListener("click", function () {
          state.localFontsConnected = !state.localFontsConnected;
          capToggleBtn.classList.toggle("is-connected", state.localFontsConnected);
          capToggleBtn.classList.toggle("is-fallback", !state.localFontsConnected);
          capToggleBtn.setAttribute("aria-pressed", String(state.localFontsConnected));
          capLabel.textContent = state.localFontsConnected
            ? "Electron 로컬 폰트 연결됨"
            : "미지원 브라우저 폴백";
          if (state.openComboArea) {
            var openInp = doc.querySelector('[data-font-input="' + state.openComboArea + '"]');
            renderDropdown(state.openComboArea, openInp ? openInp.value : "", false);
          }
        });
      }

      Object.keys(FONT_AREAS).forEach(function (area) {
        var spec = FONT_AREAS[area];
        var card = doc.querySelector('[data-font-area="' + area + '"]');
        if (!card) return;
        var presetsWrap = card.querySelector(".font-presets");
        var input = card.querySelector('[data-font-input="' + area + '"]');
        var toggleBtn = card.querySelector('[data-combo-toggle="' + area + '"]');
        var resetBtn = card.querySelector('[data-font-reset="' + area + '"]');

        if (input) {
          input.placeholder = spec.placeholder;
          input.addEventListener("focus", function () {
            renderDropdown(area, input.value, input.value === state.fonts[area]);
          });
          input.addEventListener("click", function () {
            if (state.openComboArea !== area) {
              renderDropdown(area, input.value, input.value === state.fonts[area]);
            }
          });
          input.addEventListener("input", function () {
            applyFont(area, input.value);
            renderDropdown(area, input.value, false);
          });
          input.addEventListener("keydown", function (ev) {
            var dd = card.querySelector(".font-dropdown");
            var isOpen = dd && !dd.hidden;
            if (ev.key === "ArrowDown") {
              ev.preventDefault();
              if (!isOpen) renderDropdown(area, input.value, true);
              else moveHighlight(area, 1);
            } else if (ev.key === "ArrowUp") {
              ev.preventDefault();
              if (isOpen) moveHighlight(area, -1);
            } else if (ev.key === "Enter" && isOpen) {
              var hi = dd.querySelector(".font-opt.is-highlighted");
              if (hi) {
                ev.preventDefault();
                var stack = hi.dataset.stack || "";
                input.value = stack;
                applyFont(area, stack);
                closeAllDropdowns();
              }
            } else if (ev.key === "Escape") {
              closeAllDropdowns();
            }
          });
        }

        if (toggleBtn) {
          toggleBtn.addEventListener("mousedown", function (ev) {
            ev.preventDefault();
            if (state.openComboArea === area) {
              closeAllDropdowns();
            } else {
              if (input) input.focus();
              renderDropdown(area, "", true);
            }
          });
        }

        if (resetBtn) {
          resetBtn.disabled = true;
          resetBtn.addEventListener("click", function () {
            if (input) input.value = "";
            applyFont(area, "");
            closeAllDropdowns();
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
              closeAllDropdowns();
            });
            presetsWrap.append(pill);
          });
        }
      });

      doc.addEventListener("mousedown", function (ev) {
        if (!ev.target.closest(".font-combobox")) {
          closeAllDropdowns();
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
          closeAllDropdowns();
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
        var hhmm = (now.getHours() < 12 ? "오전 " : "오후 ") + hh + ":" + mm;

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

        var inMeta = doc.createElement("span");
        inMeta.className = "ws-cm-inbubble-meta";
        inMeta.setAttribute("aria-hidden", "true");
        var inTime = doc.createElement("span");
        inTime.className = "ws-cm-inbubble-time";
        inTime.textContent = hhmm;
        var svgNS = "http://www.w3.org/2000/svg";
        var chk = doc.createElementNS(svgNS, "svg");
        chk.setAttribute("class", "ws-cm-dblcheck");
        var use = doc.createElementNS(svgNS, "use");
        use.setAttribute("href", "#i-dblcheck");
        chk.appendChild(use);
        inMeta.append(inTime, chk);
        bub.append(inMeta);

        var outMeta = doc.createElement("div");
        outMeta.className = "ws-cm-out-meta";
        var readEl = doc.createElement("span");
        readEl.className = "ws-cm-read";
        readEl.textContent = "읽음";
        var time = doc.createElement("time");
        time.className = "ws-cm-time";
        time.textContent = hhmm;
        outMeta.append(readEl, time);

        line.append(bub, outMeta);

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
