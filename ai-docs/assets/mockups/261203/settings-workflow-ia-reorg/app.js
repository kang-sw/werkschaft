(function (root) {
  "use strict";

  var DATA = root.WS_SETTINGS_MOCKUP_DATA;
  if (!DATA) return;

  var SCOPES = [
    { id: "builtin", label: "내장 기본값", path: "builtin://defaults" },
    { id: "synced", label: "동기화", path: "", planned: true },
    { id: "global", label: "전역", path: "~/.ws/config.json" },
    { id: "repo", label: "저장소", path: "D:\\Workspace\\Repos\\devenv\\.ws\\config.json" },
    { id: "project", label: "프로젝트", path: "~/.ws/projects/devenv.json" },
    { id: "session", label: "세션", path: "sess_261203_ia" }
  ];

  var CHOICE_LABELS = {
    "review.watermark_mode": { off: "끄기 (off)", nudge: "권고 (nudge)", require: "차단 (require)" },
    "sage_review": { off: "건너뜀 (off)", ask: "권장 (ask)", auto: "필수 (auto)" },
    "sage_review_design": { off: "건너뜀 (off)", ask: "권장 (ask)", auto: "필수 (auto)" },
    "review_phase": { off: "생략 (off)", lite: "Lite", full: "Full" },
    "workflow.whiteboard_log_emoji": { off: "꺼짐", on: "켜짐" },
    "hosted.plugin_package": { ws: "ws", wsflow: "wsflow" },
    "agent.quota_continuation": { off: "off (수동)", auto: "auto (자동)" },
    "agent.werk_web_search_engine": { exa: "exa", native: "native", auto: "auto" },
    "compaction.lead_mode": { native: "native", ws: "ws" },
    "compaction.worker_mode": { native: "native", ws: "ws" },
    "compaction.summary_mode": { self: "self", pooled: "pooled" },
    "claude.mailbox_drain": { direct: "direct", notice: "notice" },
    "dashboard.companion_level": { off: "비활성", messenger: "메신저", avatar: "아바타" },
    "dashboard.companion_director": { rules: "규칙만", agent: "규칙+퍼페티어" },
    "dashboard.companion_stage_scene": { off: "끄기", moraine: "모레인 호수", colosseum: "콜로세움" },
    "dashboard.companion_window_mode": { bottom: "하단 고정", "menu-slot": "메뉴 우선", "scene-front": "배경 우선" },
    "dashboard.companion_stage_scene_tod": { auto: "자동", day: "낮", golden: "골든 아워" },
    "dashboard.companion_stage_scene_quality": { low: "낮음", balanced: "균형", high: "높음" }
  };

  var SCOPE_LABELS = {
    builtin: "내장 기본값",
    synced: "동기화",
    global: "전역",
    repo: "저장소",
    project: "프로젝트",
    session: "세션"
  };

  var BUCKET_NAMES = {
    "*": "공통 (*)",
    claude: "Claude",
    codex: "Codex",
    agy: "AgY",
    werk: "Werk"
  };

  var ADAPTER_LABELS = {
    claude: "Claude",
    agy: "AgY",
    dashboard: "Dashboard"
  };

  var FILTER_LABELS = [
    { id: "all", label: "전체" },
    { id: "overridden", label: "이 스코프의 오버라이드" },
    { id: "shadowed", label: "가려짐" },
    { id: "editable", label: "편집 가능" }
  ];

  function initSettingsMockup(doc) {
    doc = doc || root.document;
    if (!doc) return null;
    var view = doc.querySelector("[data-settings-view]");
    if (!view) return null;

    var navEl = view.querySelector("[data-settings-sections]");
    var precEl = view.querySelector("[data-settings-precedence]");
    var filterEl = view.querySelector("[data-settings-filters]");
    var searchEl = view.querySelector("[data-settings-search]");
    var clearBtn = view.querySelector("[data-search-clear]");
    var countEl = view.querySelector("[data-settings-count]");
    var contentEl = view.querySelector("[data-settings-content]");
    var targetDisplay = view.querySelector("[data-settings-target-display]");
    var sampleChips = Array.from(view.querySelectorAll("[data-sample-query]"));
    var summaryToggle = doc.querySelector("[data-summary-toggle]");
    var summaryDrawer = doc.querySelector("#mockup-diff-drawer");
    var vpButtons = Array.from(doc.querySelectorAll("[data-viewport]"));

    var state = {
      activeSection: "workflow",
      activeAdapter: "claude",
      activeTierHarness: "claude",
      compactionBucket: "*",
      scope: "global",
      filter: "all",
      query: "",
      openLayers: new Set(),
      buckets: new Map(),
      values: new Map()
    };

    DATA.entries.forEach(function (entry) {
      state.values.set(entry.key, entry.value);
      if (entry.selectors && entry.selectors.indexOf("harness") >= 0) {
        state.buckets.set(entry.key, "*");
      }
    });

    function el(tag, cls, text) {
      var node = doc.createElement(tag);
      if (cls) node.className = cls;
      if (text !== undefined) node.textContent = String(text);
      return node;
    }

    function btn(cls, text, onClick) {
      var node = el("button", cls, text);
      node.type = "button";
      if (onClick) node.addEventListener("click", onClick);
      return node;
    }

    function svgIcon(name) {
      var wrap = doc.createElement("div");
      wrap.innerHTML = '<svg class="i" aria-hidden="true"><use href="#' + name + '"></use></svg>';
      return wrap.firstChild;
    }

    function activeEntries() {
      return DATA.entries.filter(function (entry) {
        return entry.surface !== "deprecated";
      });
    }

    function isOverriddenIn(entry, sc) {
      return Array.isArray(entry.overriddenIn) && entry.overriddenIn.indexOf(sc) >= 0;
    }

    function isShadowedIn(entry, sc) {
      var order = ["builtin", "synced", "global", "repo", "project", "session"];
      return order.indexOf(entry.sourceScope) > order.indexOf(sc);
    }

    function isEditableIn(entry, sc) {
      if (sc === "builtin" || sc === "synced") return false;
      if (entry.control === "profile" || entry.control === "tier" || entry.control === "tier_routing" || entry.control === "werk_endpoints") return false;
      var sec = DATA.sections[entry.section];
      if (sec && sec.machine && sc !== "global") return false;
      return true;
    }

    function matchesFilter(entry) {
      if (state.filter === "overridden") return isOverriddenIn(entry, state.scope);
      if (state.filter === "shadowed") return isShadowedIn(entry, state.scope);
      if (state.filter === "editable") return isEditableIn(entry, state.scope);
      return true;
    }

    function matchesQuery(entry, q) {
      if (!q) return true;
      var needle = q.trim().toLocaleLowerCase();
      if (!needle) return true;
      var sec = DATA.sections[entry.section];
      var secTitle = sec ? sec.title : "";
      var grp = sec ? DATA.groups.find(function (g) { return g.id === sec.group; }) : null;
      var grpLabel = grp ? grp.label : "";
      var adapterLabel = entry.adapterTab ? ADAPTER_LABELS[entry.adapterTab] || entry.adapterTab : "";
      var sgLabel = "";
      if (sec && sec.subgroups) {
        var foundSg = sec.subgroups.find(function (s) { return s.id === entry.subgroup; });
        if (foundSg) sgLabel = foundSg.label;
      } else if (sec && sec.adapters && entry.adapterTab) {
        var ad = sec.adapters.find(function (a) { return a.id === entry.adapterTab; });
        var foundAdSg = ad && ad.subgroups.find(function (s) { return s.id === entry.subgroup; });
        if (foundAdSg) sgLabel = foundAdSg.label;
      }
      var haystack = [
        entry.key,
        entry.label,
        entry.description,
        secTitle,
        grpLabel,
        adapterLabel,
        sgLabel
      ].join(" ").toLocaleLowerCase();
      return haystack.indexOf(needle) >= 0;
    }

    function appendHighlighted(parent, text, query) {
      var raw = String(text || "");
      var q = (query || "").trim();
      if (!q) {
        parent.textContent = raw;
        return;
      }
      var lower = raw.toLocaleLowerCase();
      var needle = q.toLocaleLowerCase();
      var idx = 0;
      var hit = lower.indexOf(needle, idx);
      if (hit < 0) {
        parent.textContent = raw;
        return;
      }
      while (hit >= 0) {
        if (hit > idx) parent.appendChild(doc.createTextNode(raw.slice(idx, hit)));
        var mark = doc.createElement("mark");
        mark.className = "qhit";
        mark.textContent = raw.slice(hit, hit + q.length);
        parent.appendChild(mark);
        idx = hit + q.length;
        hit = lower.indexOf(needle, idx);
      }
      if (idx < raw.length) parent.appendChild(doc.createTextNode(raw.slice(idx)));
    }

    function shownValue(entry, rawVal) {
      if (rawVal === undefined || rawVal === null || rawVal === "") return "지정되지 않음";
      if (rawVal === true) return "켜짐";
      if (rawVal === false) return "꺼짐";
      var map = CHOICE_LABELS[entry.key];
      if (map && Object.prototype.hasOwnProperty.call(map, String(rawVal))) return map[String(rawVal)];
      return String(rawVal);
    }

    function renderHeader() {
      var sec = DATA.sections[state.activeSection];
      var machine = !!(sec && sec.machine) && !state.query.trim();
      var scopeObj = SCOPES.find(function (s) { return s.id === state.scope; }) || SCOPES[2];
      targetDisplay.className = "scope-target-pill" +
        (machine ? " scope-machine" : state.scope === "repo" ? " scope-repo" : state.scope === "builtin" ? " scope-builtin" : "");
      var span = targetDisplay.querySelector("span");
      var code = targetDisplay.querySelector("code");
      span.textContent = machine ? "머신 전역" : scopeObj.label;
      code.textContent = machine ? "~/.ws/config.json" : scopeObj.path;

      precEl.hidden = machine;
      if (!machine) {
        precEl.replaceChildren();
        precEl.appendChild(el("strong", "prec-lbl", "우선순위"));
        SCOPES.forEach(function (sc, idx) {
          if (idx > 0) precEl.appendChild(el("span", "prec-arrow", "→"));
          var active = sc.id === state.scope;
          var cls = "prec-node" + (sc.planned ? " synced" : "") + (active ? " active " + sc.id + "-mode" : "");
          var node = btn(cls, sc.label, function () {
            if (sc.planned) return;
            state.scope = sc.id;
            renderAll();
          });
          node.dataset.settingsScope = sc.id;
          node.disabled = !!sc.planned;
          if (sc.planned) node.appendChild(el("span", "sub", "준비 중"));
          precEl.appendChild(node);
        });
        precEl.appendChild(el("span", "prec-hint", "오른쪽 레이어가 왼쪽을 덮어씀"));
      }

      filterEl.hidden = machine;
      if (!machine) {
        filterEl.replaceChildren();
        FILTER_LABELS.forEach(function (f) {
          var node = btn("fchip", f.label, function () {
            state.filter = f.id;
            renderAll();
          });
          node.setAttribute("aria-pressed", String(state.filter === f.id));
          filterEl.appendChild(node);
        });
      }

      var ovCount = activeEntries().filter(function (e) { return isOverriddenIn(e, state.scope); }).length;
      countEl.textContent = machine ? "머신 전역 설정" : ("이 스코프의 오버라이드 " + ovCount + "개");
    }

    function sectionMatches(secId, query) {
      return activeEntries().filter(function (e) {
        return e.section === secId && matchesQuery(e, query) && matchesFilter(e);
      });
    }

    function renderNav() {
      var q = state.query.trim();
      navEl.replaceChildren();

      DATA.groups.forEach(function (grp) {
        var grpLbl = el("div", "snav-group-lbl", grp.label);
        grpLbl.dataset.settingsNavGroup = grp.id;
        navEl.appendChild(grpLbl);

        grp.items.forEach(function (secId) {
          var sec = DATA.sections[secId];
          var current = !q && state.activeSection === secId;
          var node = btn("snav-btn", "", function () {
            if (q) {
              state.query = "";
              if (searchEl) searchEl.value = "";
              if (clearBtn) clearBtn.hidden = true;
            }
            state.activeSection = secId;
            renderAll();
          });
          node.dataset.settingsSection = secId;
          node.setAttribute("aria-current", String(current));

          var dot = el("span", "dot");
          var lbl = el("span", "snav-lbl", sec.navLabel);
          var cnt = el("span", "cnt");

          if (q) {
            var matchCount = sectionMatches(secId, q).length;
            cnt.textContent = String(matchCount);
            if (matchCount === 0) {
              node.classList.add("is-dimmed");
              dot.classList.add("none");
            } else {
              node.classList.add("is-match");
            }
          } else {
            var ov = activeEntries().filter(function (e) {
              return e.section === secId && isOverriddenIn(e, state.scope);
            }).length;
            cnt.textContent = ov > 0 ? String(ov) : "";
            if (ov === 0) dot.classList.add("none");
          }

          node.appendChild(dot);
          node.appendChild(lbl);
          node.appendChild(cnt);
          navEl.appendChild(node);
        });
      });

      sampleChips.forEach(function (chip) {
        chip.classList.toggle("is-active", q.toLocaleLowerCase() === (chip.dataset.sampleQuery || "").toLocaleLowerCase());
      });
    }

    function buildLayerDrawer(entry) {
      var drawer = el("div", "layer-drawer");
      var chain = el("div", "layer-chain");
      drawer.appendChild(el("span", "layer-drawer-lbl", "레이어 보기"));
      var order = ["session", "project", "repo", "global", "builtin"];
      order.forEach(function (sc, idx) {
        if (idx > 0) chain.appendChild(el("span", "larrow", "→"));
        var chip = el("span", "lchip");
        var isWinner = sc === entry.sourceScope;
        var hasHere = sc === "builtin" || isOverriddenIn(entry, sc);
        var val = sc === "builtin" ? entry.defaultValue : (hasHere ? state.values.get(entry.key) : undefined);
        if (!hasHere && !isWinner) chip.classList.add("is-empty");
        if (isWinner) chip.classList.add("is-winner");
        if (sc === state.scope) chip.classList.add("is-active-scope");
        chip.appendChild(el("span", "lscope", SCOPE_LABELS[sc]));
        chip.appendChild(el("span", "lsep", "·"));
        chip.appendChild(el("span", "lval", hasHere ? shownValue(entry, val) : "—"));
        if (isWinner) chip.appendChild(el("span", "lmark", "✓"));
        chain.appendChild(chip);
      });
      drawer.appendChild(chain);
      drawer.appendChild(el("span", "layer-drawer-note", "유효 값 · " + shownValue(entry, state.values.get(entry.key))));
      return drawer;
    }

    function renderControl(entry, disabled) {
      var val = state.scope === "builtin" ? entry.defaultValue : state.values.get(entry.key);
      if (entry.control === "toggle") {
        var on = val === true || val === "on";
        var row = el("div", "ctl-row");
        var tg = btn("tg", "", function () {
          if (disabled) return;
          state.values.set(entry.key, !on);
          if (!isOverriddenIn(entry, state.scope)) entry.overriddenIn.push(state.scope);
          entry.sourceScope = state.scope;
          renderAll();
        });
        tg.setAttribute("role", "switch");
        tg.setAttribute("aria-checked", String(on));
        tg.setAttribute("aria-label", entry.label);
        tg.disabled = disabled;
        row.appendChild(tg);
        row.appendChild(el("span", "tgl", on ? "켜짐" : "꺼짐"));
        return row;
      }
      if (entry.control === "choice" && Array.isArray(entry.choices)) {
        var seg = el("div", "seg settings-choice");
        seg.setAttribute("role", "group");
        seg.setAttribute("aria-label", entry.label);
        entry.choices.forEach(function (ch) {
          var b = btn("", shownValue(entry, ch), function () {
            if (disabled) return;
            state.values.set(entry.key, ch);
            if (!isOverriddenIn(entry, state.scope)) entry.overriddenIn.push(state.scope);
            entry.sourceScope = state.scope;
            renderAll();
          });
          b.setAttribute("aria-pressed", String(ch === val));
          b.disabled = disabled;
          seg.appendChild(b);
        });
        return seg;
      }
      if (entry.control === "textarea") {
        var ta = el("textarea", "ta-inline");
        ta.value = val == null ? "" : String(val);
        ta.setAttribute("aria-label", entry.label);
        ta.disabled = disabled;
        return ta;
      }
      if (entry.control === "number") {
        var inp = el("input", "inp mono");
        inp.type = "number";
        inp.value = val == null ? "" : String(val);
        inp.setAttribute("aria-label", entry.label);
        inp.disabled = disabled;
        if (entry.unit) {
          var wrap = el("div", "ctl-row has-unit");
          wrap.appendChild(inp);
          wrap.appendChild(el("span", "unit", entry.unit));
          return wrap;
        }
        return inp;
      }
      var textInp = el("input", "inp mono");
      textInp.type = "text";
      textInp.value = val == null ? "" : String(val);
      textInp.setAttribute("aria-label", entry.label);
      textInp.disabled = disabled;
      return textInp;
    }

    function renderProfileCards(key) {
      var list = DATA.profiles[key] || [];
      var wrap = el("div", "prof-grid");
      wrap.dataset.profileFamily = key;
      list.forEach(function (prof) {
        var card = el("article", "prof-card");
        var head = el("div", "prof-head");
        var title = el("div", "prof-head-title");
        title.appendChild(el("strong", "klabel", prof.name));
        title.appendChild(el("code", "skey", key.replace("*", prof.name)));
        title.appendChild(el("span", "tag lock", "보기 전용"));
        head.appendChild(title);
        head.appendChild(el("span", "tag", SCOPE_LABELS[prof.scope] || prof.scope));
        card.appendChild(head);
        card.appendChild(el("p", "kdesc", prof.desc));
        var pills = el("div", "prof-pills");
        prof.pills.forEach(function (p) {
          var pill = el("span", "ppill");
          pill.appendChild(el("b", "", p.k));
          pill.appendChild(el("code", "", p.v));
          pills.appendChild(pill);
        });
        card.appendChild(pills);
        wrap.appendChild(card);
      });
      return wrap;
    }

    function renderTierMatrixCard() {
      var card = el("div", "sgroup tier-group");
      card.dataset.configKey = "agents.tier";
      var head = el("div", "tier-group-head");
      var top = el("div", "tier-head-top");
      var meta = el("div", "kmeta");
      var line = el("div", "klabel-line");
      line.appendChild(el("span", "klabel", "능력 티어 매트릭스"));
      line.appendChild(el("code", "skey", "agents.tier"));
      line.appendChild(el("span", "tag bucket", "하네스 버킷"));
      meta.appendChild(line);
      meta.appendChild(el("p", "kdesc", "하네스별 백엔드, 모델, 추론 강도를 각 능력 티어에 연결합니다."));
      top.appendChild(meta);
      head.appendChild(top);

      var htabs = el("div", "tier-htabs");
      DATA.tierMatrix.harnesses.forEach(function (h) {
        var tab = btn("tier-htab", "", function () {
          state.activeTierHarness = h.id;
          renderContent();
        });
        tab.setAttribute("aria-selected", String(state.activeTierHarness === h.id));
        var htop = el("div", "tier-htab-top");
        htop.appendChild(el("span", "tier-htab-id", h.label));
        htop.appendChild(el("span", "tier-htab-badge " + h.badgeKind, h.badge));
        tab.appendChild(htop);
        tab.appendChild(el("span", "tier-htab-sub", h.sub));
        htabs.appendChild(tab);
      });
      head.appendChild(htabs);
      card.appendChild(head);

      var tbl = el("table", "tier-tbl");
      var thead = el("thead");
      var hr = el("tr");
      ["티어", "백엔드", "모델", "추론 강도", "출처 · 상태"].forEach(function (col) {
        hr.appendChild(el("th", "", col));
      });
      thead.appendChild(hr);
      tbl.appendChild(thead);

      var tbody = el("tbody");
      var rows = DATA.tierMatrix.rowsByHarness[state.activeTierHarness] || [];
      rows.forEach(function (r) {
        var tr = el("tr");
        tr.appendChild(el("td", "tname", r.tier));
        tr.appendChild(el("td", "tmono", r.backend));
        tr.appendChild(el("td", "tmono", r.model));
        tr.appendChild(el("td", "tmono", r.effort));
        var srcTd = el("td");
        var pill = el("span", "origin-pill" + (r.source === "전역" ? " here" : ""));
        pill.textContent = r.source;
        srcTd.appendChild(pill);
        tr.appendChild(srcTd);
        tbody.appendChild(tr);
      });
      tbl.appendChild(tbody);
      card.appendChild(tbl);
      return card;
    }

    function renderTierRoutingPreview() {
      var card = el("div", "card-preview");
      card.dataset.configKey = "agent.tier_routing";
      var head = el("div", "card-preview-head");
      var left = el("div", "klabel-line");
      left.appendChild(el("h3", "", "티어 라우팅 그래프"));
      left.appendChild(el("code", "skey", "agent.tier_routing"));
      left.appendChild(el("span", "tag", "DAG 유효 · 깊이 2"));
      head.appendChild(left);
      head.appendChild(el("span", "origin-pill here", "전역"));
      card.appendChild(head);
      card.appendChild(el("p", "kdesc", "플레이북 역할, 그룹, 사용자 노드, 번들을 하네스·모델·노력도로 연결하는 포인터 그래프입니다."));

      var flow = el("div", "dag-flow");
      var nodes = [
        { cls: "role", text: "explore:small → agy.small" },
        { cls: "role", text: "implement:large → claude.large" },
        { cls: "bundle", text: "mockup:large → werk.large" }
      ];
      nodes.forEach(function (n, idx) {
        if (idx > 0) flow.appendChild(el("span", "dag-arrow", "·"));
        flow.appendChild(el("span", "dag-node " + n.cls, n.text));
      });
      card.appendChild(flow);
      return card;
    }

    function renderPromptsSpecial() {
      var wrap = el("div", "klist");
      var card = el("div", "card-preview");
      card.dataset.configKey = "prompt.*";
      var head = el("div", "card-preview-head");
      var left = el("div", "klabel-line");
      left.appendChild(el("h3", "", "플레이북 오버라이드"));
      left.appendChild(el("code", "skey", "prompt.lead-workflow-manual.*"));
      left.appendChild(el("span", "tag bucket", "하네스 버킷"));
      head.appendChild(left);
      head.appendChild(el("span", "origin-pill", "내장 기본값"));
      card.appendChild(head);
      var panes = el("div", "prompt-panes");
      var p1 = el("div", "pane-box");
      p1.appendChild(el("span", "ptitle", "원본 Seed (읽기 전용)"));
      p1.appendChild(el("pre", "seed-pre", "## Review Handoff\nRun code-review before merging back to review-track."));
      var p2 = el("div", "pane-box");
      p2.appendChild(el("span", "ptitle", "오버라이드 텍스트"));
      var ta = el("textarea", "prompt-ta");
      ta.value = "";
      ta.placeholder = "필요 시 이 지점의 플레이북 텍스트를 덮어씁니다…";
      p2.appendChild(ta);
      panes.appendChild(p1);
      panes.appendChild(p2);
      card.appendChild(panes);
      wrap.appendChild(card);
      return wrap;
    }

    function renderAccountPreview() {
      var wrap = el("div", "klist");
      var card1 = el("div", "card-preview");
      var h1 = el("div", "card-preview-head");
      h1.appendChild(el("h3", "", "외부 CLI 하네스 계정"));
      h1.appendChild(el("span", "tag", "Claude · Codex · Antigravity"));
      card1.appendChild(h1);
      card1.appendChild(el("p", "kdesc", "에이전트가 실행하는 외부 CLI 도구(Claude Code · Codex CLI · Antigravity)의 인증 슬롯과 동의 상태를 관리합니다."));
      wrap.appendChild(card1);

      var card2 = el("div", "card-preview");
      card2.dataset.configKey = "agent.werk_endpoints";
      var h2 = el("div", "card-preview-head");
      var l2 = el("div", "klabel-line");
      l2.appendChild(el("h3", "", "내장 Werk 런타임 및 로컬 엔드포인트"));
      l2.appendChild(el("code", "skey", "agent.werk_endpoints"));
      h2.appendChild(l2);
      h2.appendChild(el("span", "origin-pill here", "전역"));
      card2.appendChild(h2);
      card2.appendChild(el("p", "kdesc", "직접 운영하는 vLLM·Ollama 서버입니다. 각 엔드포인트는 티어에서 local/<이름> 프로바이더로 고를 수 있습니다."));
      var pills = el("div", "prof-pills");
      ["OpenRouter: 연결됨", "OpenAI (SIWC): 활성", "ollama-local: localhost:11434"].forEach(function (txt) {
        pills.appendChild(el("span", "ppill", txt));
      });
      card2.appendChild(pills);
      wrap.appendChild(card2);
      return wrap;
    }

    function renderVoicePowerline() {
      var vsec = el("section", "vsec");
      var head = el("div", "vsec-head");
      head.appendChild(el("h4", "", "음성 API 제공자 우선순위"));
      head.appendChild(el("p", "vsec-sub", "음성 입력에 쓸 제공자를 우선순위대로 정렬합니다. 왼쪽부터 사용 가능한 첫 제공자가 선택됩니다."));
      vsec.appendChild(head);

      var vpl = el("div", "vpl");
      DATA.voiceProviders.forEach(function (vp) {
        var seg = el("div", "vpl-seg" + (vp.active ? " is-active" : ""));
        var sn = el("div", "vpl-sn");
        sn.appendChild(el("span", "vpl-num", vp.rank));
        sn.appendChild(el("span", "", vp.name));
        seg.appendChild(sn);
        seg.appendChild(el("div", "vpl-si", vp.state));
        vpl.appendChild(seg);
      });
      vsec.appendChild(vpl);
      return vsec;
    }

    function renderRow(entry, query) {
      if (entry.control === "profile") {
        return renderProfileCards(entry.key);
      }
      if (entry.control === "tier") {
        return renderTierMatrixCard();
      }
      if (entry.control === "tier_routing") {
        return renderTierRoutingPreview();
      }
      if (entry.control === "prompt") {
        return renderPromptsSpecial();
      }

      var canEdit = isEditableIn(entry, state.scope);
      var overridden = isOverriddenIn(entry, state.scope);
      var multiline = entry.control === "textarea";
      var row = el("article", "srow krow" + (multiline ? " srow-multiline" : "") + (overridden ? " overridden" : "") + (!canEdit ? " disabled" : ""));
      row.dataset.configKey = entry.key;

      var meta = el("div", "kmeta");
      var line = el("div", "klabel-line");
      var klabel = el("span", "klabel");
      appendHighlighted(klabel, entry.label, query);
      var skey = el("code", "skey");
      appendHighlighted(skey, entry.key, query);
      line.appendChild(klabel);
      line.appendChild(skey);

      if (entry.selectors && entry.selectors.indexOf("harness") >= 0) {
        line.appendChild(el("span", "tag bucket", entry.section === "compaction" ? "레이어 우선 버킷" : "하네스 버킷"));
      }
      if (!canEdit) {
        line.appendChild(el("span", "tag lock", state.scope === "builtin" ? "내장 기본값은 읽기 전용입니다" : "전역 스코프 전용"));
      }

      var desc = el("p", "kdesc");
      appendHighlighted(desc, entry.description, query);
      meta.appendChild(line);
      meta.appendChild(desc);

      if (entry.selectors && entry.selectors.indexOf("harness") >= 0 && entry.section !== "compaction") {
        var bbar = el("div", "bucket-bar");
        bbar.appendChild(el("span", "blbl", "하네스 버킷"));
        var bseg = el("div", "seg bucket-seg");
        var curBucket = state.buckets.get(entry.key) || "*";
        ["*", "claude", "codex", "agy", "werk"].forEach(function (bId) {
          var bbtn = btn("", bId === "*" ? "*" : BUCKET_NAMES[bId], function () {
            state.buckets.set(entry.key, bId);
            renderContent();
          });
          bbtn.setAttribute("aria-pressed", String(curBucket === bId));
          bseg.appendChild(bbtn);
        });
        bbar.appendChild(bseg);
        meta.appendChild(bbar);
      }

      var ctlWrap = el("div", "kctl-wrap");
      var form = el("div", "kctl");
      form.appendChild(renderControl(entry, !canEdit));
      ctlWrap.appendChild(form);

      var prov = el("div", "kprov");
      var isOpen = state.openLayers.has(entry.key);
      var pillStyle = state.scope === "builtin" ? " lock" : overridden ? " here" : isShadowedIn(entry, state.scope) ? " shadowed" : "";
      var pill = btn("origin-pill" + pillStyle, "", function () {
        if (state.openLayers.has(entry.key)) state.openLayers.delete(entry.key);
        else state.openLayers.add(entry.key);
        renderContent();
      });
      if (state.scope === "builtin") pill.appendChild(svgIcon("i-lock"));
      pill.appendChild(el("span", "lbl", SCOPE_LABELS[overridden ? state.scope : entry.sourceScope] || entry.sourceScope));
      pill.appendChild(el("span", "chev", isOpen ? "▴" : "▾"));
      pill.setAttribute("aria-expanded", String(isOpen));
      prov.appendChild(pill);

      var resetBtn = btn("reset-icon-btn" + (!(overridden && canEdit) ? " placeholder" : ""), "", function () {
        if (!overridden || !canEdit) return;
        entry.overriddenIn = entry.overriddenIn.filter(function (s) { return s !== state.scope; });
        entry.sourceScope = entry.overriddenIn.length ? entry.overriddenIn[entry.overriddenIn.length - 1] : "builtin";
        if (entry.sourceScope === "builtin") state.values.set(entry.key, entry.defaultValue);
        renderAll();
      });
      resetBtn.title = "오버라이드 해제";
      resetBtn.setAttribute("aria-label", "오버라이드 해제");
      resetBtn.appendChild(svgIcon("i-undo"));
      prov.appendChild(resetBtn);

      var rail = el("div", "sctl-rail");
      rail.appendChild(ctlWrap);
      rail.appendChild(prov);

      row.appendChild(meta);
      row.appendChild(rail);

      if (isOpen) {
        row.appendChild(buildLayerDrawer(entry));
      }

      return row;
    }

    function appendSubgroups(container, sectionEntries, subgroupDefs, query, extraAfter) {
      var list = el("div", "klist");
      var renderedAny = false;

      subgroupDefs.forEach(function (sg) {
        var sgEntries = sectionEntries.filter(function (e) { return e.subgroup === sg.id; });
        if (!sgEntries.length) return;
        renderedAny = true;

        var block = el("div", "subgroup-block");
        block.dataset.subgroup = sg.id;

        if (sg.label) {
          var sgHead = el("div", "sgroup-head");
          sgHead.appendChild(el("span", "sgroup-title", sg.label));
          sgHead.appendChild(el("span", "sgroup-cnt", sgEntries.length + "개"));
          block.appendChild(sgHead);
        }

        var scalarGroup = null;
        function flushScalar(node) {
          if (!scalarGroup) {
            scalarGroup = el("div", "sgroup");
            block.appendChild(scalarGroup);
          }
          scalarGroup.appendChild(node);
        }

        sgEntries.forEach(function (entry) {
          if (entry.control === "profile" || entry.control === "tier" || entry.control === "tier_routing" || entry.control === "prompt") {
            scalarGroup = null;
            block.appendChild(renderRow(entry, query));
          } else {
            flushScalar(renderRow(entry, query));
          }
        });

        if (extraAfter && extraAfter[sg.id]) {
          if (scalarGroup) scalarGroup.appendChild(extraAfter[sg.id]);
          else block.appendChild(extraAfter[sg.id]);
        }

        list.appendChild(block);
      });

      if (renderedAny) container.appendChild(list);
      return renderedAny;
    }

    function renderCrossSectionSearch(q) {
      contentEl.replaceChildren();
      var allMatched = activeEntries().filter(function (e) {
        return matchesQuery(e, q) && matchesFilter(e);
      });

      var matchedSections = [];
      DATA.groups.forEach(function (grp) {
        grp.items.forEach(function (secId) {
          var sec = DATA.sections[secId];
          if (secId === "adapters") {
            sec.adapters.forEach(function (ad) {
              var items = allMatched.filter(function (e) { return e.section === "adapters" && e.adapterTab === ad.id; });
              if (items.length) {
                matchedSections.push({
                  groupLabel: grp.label,
                  sectionId: "adapters",
                  adapterTab: ad.id,
                  title: sec.title + " · " + ad.label,
                  subgroups: ad.subgroups,
                  items: items
                });
              }
            });
          } else {
            var items = allMatched.filter(function (e) { return e.section === secId; });
            if (items.length) {
              matchedSections.push({
                groupLabel: grp.label,
                sectionId: secId,
                adapterTab: "",
                title: sec.title,
                subgroups: sec.subgroups || [{ id: items[0].subgroup, label: "" }],
                items: items
              });
            }
          }
        });
      });

      var summary = el("div", "search-summary");
      summary.dataset.searchResults = "1";
      var stext = el("div", "search-summary-text");
      stext.appendChild(doc.createTextNode("전체 섹션 검색 결과 · "));
      stext.appendChild(el("code", "", "\"" + q + "\""));
      stext.appendChild(doc.createTextNode(" " + allMatched.length + "건"));
      summary.appendChild(stext);
      summary.appendChild(el("span", "search-summary-meta", matchedSections.length + "개 섹션 일치"));
      var clr = btn("btn", "검색 지우기 (Esc)", function () {
        clearSearch();
      });
      summary.appendChild(clr);
      contentEl.appendChild(summary);

      if (!matchedSections.length) {
        contentEl.appendChild(el("p", "info-note", "일치하는 항목이 없습니다."));
        return;
      }

      matchedSections.forEach(function (secGroup) {
        var box = el("section", "search-sec-group");
        box.dataset.searchSection = secGroup.adapterTab ? ("adapters:" + secGroup.adapterTab) : secGroup.sectionId;

        var head = el("div", "search-sec-head");
        var titleWrap = el("div", "search-sec-title");
        titleWrap.appendChild(el("span", "search-grp-chip", secGroup.groupLabel));
        titleWrap.appendChild(el("span", "search-sec-chip", secGroup.title));
        titleWrap.appendChild(el("span", "search-sec-cnt", secGroup.items.length + "건"));
        head.appendChild(titleWrap);

        var jump = btn("search-sec-jump", "이 섹션으로 이동 →", function () {
          state.activeSection = secGroup.sectionId;
          if (secGroup.adapterTab) state.activeAdapter = secGroup.adapterTab;
          clearSearch();
        });
        head.appendChild(jump);
        box.appendChild(head);

        appendSubgroups(box, secGroup.items, secGroup.subgroups, q);
        contentEl.appendChild(box);
      });
    }

    function renderContent() {
      var q = state.query.trim();
      if (q) {
        renderCrossSectionSearch(q);
        return;
      }

      contentEl.replaceChildren();
      var secId = state.activeSection;
      var sec = DATA.sections[secId];
      if (!sec) return;

      if (sec.showSyncCard && state.scope === "global") {
        var sync = el("div", "sync-card");
        var sleft = el("div", "sync-card-left");
        var stitle = el("div", "sync-card-title");
        stitle.appendChild(svgIcon("i-cloud"));
        stitle.appendChild(el("strong", "", "Git 동기화 레이어"));
        stitle.appendChild(el("span", "tag", "준비 중"));
        sleft.appendChild(stitle);
        sleft.appendChild(el("span", "sync-card-desc", "장치 간 설정을 동기화하는 기능을 준비 중입니다."));
        sync.appendChild(sleft);
        var sact = el("div", "settings-sync-actions");
        var stg = btn("tg", "");
        stg.disabled = true;
        stg.setAttribute("role", "switch");
        stg.setAttribute("aria-checked", "false");
        sact.appendChild(stg);
        var sbtn = btn("btn", "동기화 사용 불가");
        sbtn.disabled = true;
        sact.appendChild(sbtn);
        sync.appendChild(sact);
        contentEl.appendChild(sync);
      }

      var head = el("header", "sec-head");
      var headLeft = el("div", "sec-head-title");
      headLeft.appendChild(el("h2", "", sec.title));
      head.appendChild(headLeft);
      head.appendChild(el("p", "", sec.note));
      contentEl.appendChild(head);

      if (secId === "account") {
        contentEl.appendChild(renderAccountPreview());
        return;
      }

      if (secId === "voice") {
        var vNote = el("p", "info-note voice-dedup-note");
        vNote.appendChild(el("span", "tag", "단독 소유"));
        vNote.appendChild(doc.createTextNode("6개의 "));
        vNote.appendChild(el("code", "", "dashboard.voice_*"));
        vNote.appendChild(doc.createTextNode(" 설정은 이 음성 섹션에서만 관리되며 하네스 어댑터 → Dashboard 탭에는 중복 표시되지 않습니다."));
        contentEl.appendChild(vNote);
        contentEl.appendChild(renderVoicePowerline());
      }

      if (secId === "compaction") {
        var cb = el("div", "info-note compaction-buckets");
        cb.appendChild(el("span", "", "컴팩션은 각 레이어에서 하네스 버킷을 먼저, 공통 버킷을 그다음 확인합니다."));
        var cseg = el("div", "seg bucket-seg");
        ["*", "claude", "codex", "agy", "werk"].forEach(function (bId) {
          var bbtn = btn("", bId === "*" ? "공통 (*)" : BUCKET_NAMES[bId], function () {
            state.compactionBucket = bId;
            renderContent();
          });
          bbtn.setAttribute("aria-pressed", String(state.compactionBucket === bId));
          cseg.appendChild(bbtn);
        });
        cb.appendChild(cseg);
        contentEl.appendChild(cb);
      }

      if (secId === "agents") {
        var anote = el("p", "info-note");
        anote.appendChild(doc.createTextNode("프로바이더 자격 증명·로컬 엔드포인트 상태는 "));
        anote.appendChild(btn("account-link", "계정에서 관리 →", function () {
          state.activeSection = "account";
          renderAll();
        }));
        contentEl.appendChild(anote);
      }

      var subgroupDefs = sec.subgroups || [];
      var entriesForSec = activeEntries().filter(function (e) {
        return e.section === secId && matchesFilter(e);
      });

      if (secId === "adapters") {
        var tabs = el("div", "subtabs");
        sec.adapters.forEach(function (ad) {
          var tb = btn("subtab", ad.label, function () {
            state.activeAdapter = ad.id;
            renderContent();
          });
          tb.dataset.adapterTab = ad.id;
          tb.setAttribute("aria-pressed", String(state.activeAdapter === ad.id));
          tb.appendChild(el("span", "scnt", String(ad.count)));
          tabs.appendChild(tb);
        });
        contentEl.appendChild(tabs);

        var curAd = sec.adapters.find(function (a) { return a.id === state.activeAdapter; }) || sec.adapters[0];
        subgroupDefs = curAd.subgroups;
        entriesForSec = entriesForSec.filter(function (e) { return e.adapterTab === curAd.id; });
      }

      var extraAfter = {};
      if (secId === "agents") {
        var supNote = el("div", "info-note");
        supNote.appendChild(btn("account-link", "티어 라우팅 바로가기", function () {
          state.activeSection = "tier_routing";
          renderAll();
        }));
        supNote.appendChild(doc.createTextNode(" · 1단계 및 2단계 감독 역할을 설정합니다."));
        extraAfter["supervisor"] = supNote;
      }

      var hasRows = appendSubgroups(contentEl, entriesForSec, subgroupDefs, "", extraAfter);
      if (secId === "adapters" && state.activeAdapter === "dashboard") {
        var dNote = el("p", "info-note voice-dedup-note");
        dNote.appendChild(el("span", "tag", "중복 제거"));
        dNote.appendChild(doc.createTextNode("음성 설정 6건("));
        dNote.appendChild(el("code", "", "dashboard.voice_*"));
        dNote.appendChild(doc.createTextNode(")은 "));
        dNote.appendChild(el("code", "", "surface: \"voice\""));
        dNote.appendChild(doc.createTextNode("로 분리되어 "));
        dNote.appendChild(btn("account-link", "계정 · 음성 → 음성", function () {
          state.activeSection = "voice";
          renderAll();
        }));
        dNote.appendChild(doc.createTextNode("에서만 표시됩니다."));
        contentEl.appendChild(dNote);
      }

      if (!hasRows && secId !== "prompts") {
        contentEl.appendChild(el("p", "info-note", "이 필터 조건에 일치하는 항목이 없습니다."));
      }
    }

    function clearSearch() {
      state.query = "";
      if (searchEl) searchEl.value = "";
      if (clearBtn) clearBtn.hidden = true;
      renderAll();
    }

    function renderAll() {
      if (clearBtn) clearBtn.hidden = !state.query.trim();
      renderHeader();
      renderNav();
      renderContent();
    }

    if (searchEl) {
      searchEl.addEventListener("input", function () {
        state.query = searchEl.value || "";
        renderAll();
      });
      searchEl.addEventListener("keydown", function (e) {
        if (e.key === "Escape" && state.query) {
          e.preventDefault();
          clearSearch();
        }
      });
    }

    if (clearBtn) {
      clearBtn.addEventListener("click", clearSearch);
    }

    sampleChips.forEach(function (chip) {
      chip.addEventListener("click", function () {
        var q = chip.dataset.sampleQuery || "";
        state.query = state.query === q ? "" : q;
        if (searchEl) searchEl.value = state.query;
        renderAll();
      });
    });

    if (summaryToggle && summaryDrawer) {
      summaryToggle.addEventListener("click", function () {
        var next = summaryDrawer.hidden;
        summaryDrawer.hidden = !next;
        summaryToggle.setAttribute("aria-expanded", String(next));
      });
    }

    vpButtons.forEach(function (b) {
      b.addEventListener("click", function () {
        var mode = b.dataset.viewport || "wide";
        view.setAttribute("data-viewport-mode", mode);
        vpButtons.forEach(function (other) {
          other.setAttribute("aria-pressed", String(other === b));
        });
      });
    });

    renderAll();

    return {
      getState: function () { return state; },
      selectSection: function (secId, adapterTab) {
        if (secId === "claude" || secId === "agy" || secId === "dashboard") {
          state.activeSection = "adapters";
          state.activeAdapter = secId;
        } else {
          state.activeSection = secId;
          if (adapterTab) state.activeAdapter = adapterTab;
        }
        renderAll();
      },
      setSearch: function (q) {
        state.query = String(q || "");
        if (searchEl) searchEl.value = state.query;
        renderAll();
      },
      clearSearch: clearSearch,
      renderAll: renderAll
    };
  }

  root.WsSettingsMockup = { init: initSettingsMockup };

  if (root.document && !root.__WS_SETTINGS_MOCKUP_MANUAL__) {
    if (root.document.readyState === "loading") {
      root.document.addEventListener("DOMContentLoaded", function () { initSettingsMockup(root.document); });
    } else {
      initSettingsMockup(root.document);
    }
  }
})(typeof window !== "undefined" ? window : globalThis);
