(function () {
  "use strict";

  var Api = window.WsMockApi;
  var SIZES = Api.SIZES;
  var SHORT = Api.SHORT;
  var PALETTE = Api.PALETTE;

  var HARNESS_CODE = {
    claude: "Cl",
    codex: "Cx",
    agy: "Ag",
    werk: "Wk",
    "pi-rpc": "Pi"
  };

  function el(tag, cls, text) {
    var node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text !== undefined) node.textContent = text;
    return node;
  }

  function btn(cls, text, handler, title) {
    var node = el("button", cls, text);
    node.type = "button";
    if (handler) node.addEventListener("click", handler);
    if (title) {
      node.title = title;
      node.setAttribute("aria-label", title);
    }
    return node;
  }

  function optionEl(value, text) {
    var o = el("option", "", text);
    o.value = value;
    return o;
  }

  /* ========================================================================
     Hold-to-Confirm Helper (1.5s progress fill, keyboard + pointer safe)
     ======================================================================== */
  var holdState = null;

  function clearHoldVisuals(h) {
    if (!h) return;
    if (h.timer) {
      clearTimeout(h.timer);
      h.timer = 0;
    }
    if (h.el) {
      h.el.classList.remove("d-hold-active", "d-hold-ready");
      h.el.style.removeProperty("--d-hold-dur");
    }
  }

  function cancelHold(reason) {
    if (!holdState) return;
    var h = holdState;
    holdState = null;
    clearHoldVisuals(h);
    if (h.onCancel) h.onCancel(reason);
  }

  function attachHoldConfirm(button, opts) {
    opts = opts || {};
    var duration = typeof opts.duration === "number" ? opts.duration : 1500;
    button.classList.add("d-hold-btn");

    function canStart() {
      return !button.disabled && button.getAttribute("aria-disabled") !== "true";
    }

    function begin(source, extra) {
      cancelHold("replaced");
      if (!canStart()) return;
      var h = {
        el: button,
        source: source,
        pointerId: extra && extra.pointerId,
        key: extra && extra.key,
        ready: false,
        timer: 0,
        onConfirm: opts.onConfirm,
        onCancel: opts.onCancel
      };
      holdState = h;
      button.style.setProperty("--d-hold-dur", duration + "ms");
      button.classList.add("d-hold-active");
      button.classList.remove("d-hold-ready");
      h.timer = setTimeout(function () {
        if (holdState !== h) return;
        h.timer = 0;
        if (!button.isConnected || !canStart()) {
          cancelHold("detached");
          return;
        }
        h.ready = true;
        button.classList.add("d-hold-ready");
      }, duration);
    }

    button.addEventListener("pointerdown", function (e) {
      if (e.button !== 0 || e.ctrlKey || e.metaKey || e.altKey) return;
      begin("pointer", { pointerId: e.pointerId });
    });

    button.addEventListener("pointerleave", function () {
      if (holdState && holdState.el === button && holdState.source === "pointer") {
        cancelHold("leave");
      }
    });

    button.addEventListener("keydown", function (e) {
      if (e.key !== " " && e.key !== "Enter") return;
      if (e.ctrlKey || e.metaKey || e.altKey) return;
      if (!canStart()) return;
      e.preventDefault();
      if (e.repeat) return;
      begin("key", { key: e.key });
    });

    button.addEventListener("click", function (e) {
      if (!canStart()) return;
      e.preventDefault();
      e.stopPropagation();
    });
  }

  window.addEventListener("pointerup", function (e) {
    if (!holdState || holdState.source !== "pointer") return;
    if (holdState.pointerId !== undefined && e.pointerId !== undefined && e.pointerId !== holdState.pointerId) return;
    var h = holdState;
    var rect = h.el.getBoundingClientRect();
    var inside = e.clientX >= rect.left && e.clientX <= rect.right && e.clientY >= rect.top && e.clientY <= rect.bottom;
    if (h.ready && inside && h.el.isConnected && !h.el.disabled) {
      holdState = null;
      clearHoldVisuals(h);
      if (h.onConfirm) h.onConfirm();
    } else {
      cancelHold("early-release");
    }
  }, true);

  window.addEventListener("pointercancel", function () {
    if (holdState && holdState.source === "pointer") cancelHold("cancel");
  }, true);

  window.addEventListener("keyup", function (e) {
    if (!holdState || holdState.source !== "key" || e.key !== holdState.key) return;
    e.preventDefault();
    var h = holdState;
    if (h.ready && h.el.isConnected && !h.el.disabled) {
      holdState = null;
      clearHoldVisuals(h);
      if (h.onConfirm) h.onConfirm();
    } else {
      cancelHold("early-release");
    }
  }, true);

  window.addEventListener("blur", function () {
    if (holdState) cancelHold("blur");
  });

  document.addEventListener("visibilitychange", function () {
    if (holdState && document.hidden) cancelHold("hidden");
  });

  /* ========================================================================
     Wide Fuzzy Combobox (.scb-*)
     ======================================================================== */
  var activeComboClose = null;
  var comboSeq = 0;

  function fuzzyScore(text, query) {
    if (!query) return 0;
    var s = String(text).toLowerCase();
    var qs = String(query).toLowerCase().replace(/\s+/g, "");
    if (!qs) return 0;
    var at = -1;
    var score = 0;
    var run = 0;
    for (var i = 0; i < qs.length; i++) {
      var j = s.indexOf(qs[i], at + 1);
      if (j < 0) return -1;
      run = j === at + 1 ? run + 1 : 0;
      score += 1 + run * 2 + (j === 0 || /[^a-z0-9]/.test(s[j - 1]) ? 3 : 0);
      at = j;
    }
    return score - s.length / 100;
  }

  function filterModelOptions(options, query) {
    var q = String(query || "").trim();
    if (!q) return options.slice();
    return options
      .map(function (opt, idx) {
        var hay = opt.provider ? opt.id + " " + opt.provider : opt.id;
        return { opt: opt, idx: idx, score: fuzzyScore(hay, q) };
      })
      .filter(function (x) { return x.score >= 0; })
      .sort(function (a, b) { return b.score - a.score || a.idx - b.idx; })
      .map(function (x) { return x.opt; });
  }

  function attachCombobox(input, opts) {
    var listId = "bm-scb-" + (++comboSeq);
    var wrap = el("div", "scb");
    input.classList.add("scb-inp");
    input.setAttribute("role", "combobox");
    input.setAttribute("aria-autocomplete", "list");
    input.setAttribute("aria-expanded", "false");
    input.setAttribute("aria-controls", listId);
    input.autocomplete = "off";
    input.spellcheck = false;

    var toggle = el("button", "scb-btn");
    toggle.type = "button";
    toggle.tabIndex = -1;
    toggle.setAttribute("aria-label", "모델 목록 펼치기");
    toggle.setAttribute("aria-expanded", "false");
    toggle.setAttribute("aria-controls", listId);
    var chev = el("span", "scb-chev", "▾");
    chev.setAttribute("aria-hidden", "true");
    toggle.append(chev);

    wrap.append(input, toggle);

    var popup = el("ul", "scb-pop");
    popup.id = listId;
    popup.setAttribute("role", "listbox");
    popup.hidden = true;

    var isOpen = false;
    var showAll = false;
    var activeIdx = -1;
    var items = [];
    var suppressFocus = false;

    function syncAria() {
      var exp = isOpen ? "true" : "false";
      input.setAttribute("aria-expanded", exp);
      toggle.setAttribute("aria-expanded", exp);
      if (isOpen && activeIdx >= 0 && items[activeIdx]) {
        input.setAttribute("aria-activedescendant", listId + "-opt-" + activeIdx);
      } else {
        input.removeAttribute("aria-activedescendant");
      }
    }

    function positionPopup() {
      if (!isOpen || !wrap.isConnected) {
        if (isOpen) close();
        return;
      }
      var rect = wrap.getBoundingClientRect();
      var vw = window.innerWidth || 1024;
      var vh = window.innerHeight || 768;
      var minW = Math.max(rect.width, 380);
      var maxW = Math.min(560, vw - 32);
      var width = Math.min(Math.max(minW, rect.width), maxW);
      var left = Math.max(16, Math.min(rect.left, vw - width - 16));
      var gap = 4;
      var spaceBelow = vh - rect.bottom - gap - 12;
      var spaceAbove = rect.top - gap - 12;
      var maxH = 260;

      if (spaceBelow >= 150 || spaceBelow >= spaceAbove) {
        popup.style.top = Math.round(rect.bottom + gap) + "px";
        popup.style.bottom = "auto";
        popup.style.maxHeight = Math.max(96, Math.min(maxH, Math.floor(spaceBelow))) + "px";
      } else {
        popup.style.top = "auto";
        popup.style.bottom = Math.round(vh - rect.top + gap) + "px";
        popup.style.maxHeight = Math.max(96, Math.min(maxH, Math.floor(spaceAbove))) + "px";
      }
      popup.style.left = Math.round(left) + "px";
      popup.style.width = Math.round(width) + "px";
    }

    function onDocPointerDown(e) {
      if (!wrap.isConnected) { close(); return; }
      if (!wrap.contains(e.target) && !popup.contains(e.target)) close();
    }

    function onScroll(e) {
      if (e.target === popup || popup.contains(e.target)) return;
      positionPopup();
    }

    function close() {
      if (!isOpen && popup.hidden) return;
      if (activeComboClose === close) activeComboClose = null;
      popup.hidden = true;
      if (popup.parentNode) popup.parentNode.removeChild(popup);
      isOpen = false;
      showAll = false;
      activeIdx = -1;
      items = [];
      syncAria();
      document.removeEventListener("pointerdown", onDocPointerDown, true);
      window.removeEventListener("resize", positionPopup);
      window.removeEventListener("scroll", onScroll, true);
    }

    function setActive(idx) {
      activeIdx = idx;
      for (var i = 0; i < popup.children.length; i++) {
        popup.children[i].classList.toggle("is-active", i === activeIdx);
      }
      syncAria();
      if (activeIdx >= 0 && popup.children[activeIdx] && popup.children[activeIdx].scrollIntoView) {
        popup.children[activeIdx].scrollIntoView({ block: "nearest" });
      }
    }

    function selectOption(opt) {
      input.value = opt.id;
      close();
      if (opts.onPick) opts.onPick(opt);
    }

    function renderList() {
      if (!wrap.isConnected) { close(); return; }
      var all = (opts.getOptions && opts.getOptions()) || [];
      items = showAll ? all.slice() : filterModelOptions(all, input.value);
      if (activeComboClose && activeComboClose !== close) activeComboClose();
      activeComboClose = close;

      popup.replaceChildren();
      if (!items.length) {
        var empty = el("li", "scb-empty", "일치하는 모델이 없습니다. 직접 입력한 ID를 사용할 수 있습니다.");
        popup.append(empty);
      } else {
        if (activeIdx >= items.length) activeIdx = items.length - 1;
        items.forEach(function (opt, idx) {
          var li = el("li", "scb-opt" + (idx === activeIdx ? " is-active" : ""));
          li.id = listId + "-opt-" + idx;
          li.setAttribute("role", "option");
          li.setAttribute("aria-selected", String(opt.id === input.value));
          li.dataset.idx = String(idx);

          var main = el("div", "scb-opt-main");
          main.append(el("span", "scb-opt-id", opt.id));
          if (opt.efforts && opt.efforts.length) {
            main.append(el("span", "scb-opt-efforts", "노력도: " + opt.efforts.join(" · ")));
          }
          li.append(main);

          var tags = el("div", "scb-opt-tags");
          if (opt.provider) tags.append(el("span", "scb-opt-tag", opt.provider));
          if (opt.thinking) tags.append(el("span", "scb-opt-tag thinking", "thinking"));
          if (tags.children.length) li.append(tags);

          popup.append(li);
        });
      }

      if (popup.parentNode !== document.body) document.body.append(popup);
      popup.hidden = false;
      isOpen = true;
      syncAria();
      document.addEventListener("pointerdown", onDocPointerDown, true);
      window.addEventListener("resize", positionPopup);
      window.addEventListener("scroll", onScroll, true);
      positionPopup();
    }

    function open(unfiltered) {
      showAll = !!unfiltered;
      activeIdx = -1;
      renderList();
    }

    input.addEventListener("focus", function () {
      if (suppressFocus) return;
      open(false);
    });

    input.addEventListener("click", function () {
      if (!isOpen) open(false);
    });

    input.addEventListener("input", function () {
      open(false);
    });

    input.addEventListener("keydown", function (e) {
      if (e.isComposing) return;
      if (e.key === "ArrowDown") {
        e.preventDefault();
        if (!isOpen) {
          open(true);
          if (items.length) setActive(0);
        } else if (items.length) {
          setActive(activeIdx < 0 ? 0 : (activeIdx + 1) % items.length);
        }
      } else if (e.key === "ArrowUp") {
        if (!isOpen) return;
        e.preventDefault();
        if (items.length) {
          setActive(activeIdx <= 0 ? items.length - 1 : activeIdx - 1);
        }
      } else if (e.key === "Enter") {
        if (!isOpen) return;
        if (activeIdx >= 0 && items[activeIdx]) {
          e.preventDefault();
          selectOption(items[activeIdx]);
        } else {
          close();
        }
      } else if (e.key === "Escape") {
        if (isOpen) {
          e.preventDefault();
          e.stopPropagation();
          close();
        }
      }
    });

    input.addEventListener("blur", function (e) {
      if (e.relatedTarget && (popup.contains(e.relatedTarget) || e.relatedTarget === toggle)) return;
      close();
    });

    toggle.addEventListener("mousedown", function (e) { e.preventDefault(); });
    toggle.addEventListener("click", function (e) {
      e.preventDefault();
      e.stopPropagation();
      if (isOpen) {
        close();
        return;
      }
      suppressFocus = true;
      try { input.focus({ preventScroll: true }); } catch (_) {}
      suppressFocus = false;
      open(true);
    });

    popup.addEventListener("mousedown", function (e) { e.preventDefault(); });
    popup.addEventListener("click", function (e) {
      var optEl = e.target.closest ? e.target.closest("li.scb-opt") : null;
      if (!optEl) return;
      var idx = Number(optEl.dataset.idx);
      if (items[idx]) selectOption(items[idx]);
    });

    return {
      node: wrap,
      input: input,
      close: close,
      isOpen: function () { return isOpen; }
    };
  }

  /* ========================================================================
     Copy Popover Menu (.bm-copy-pop)
     ======================================================================== */
  var activeCopyPop = null;

  function closeCopyMenu() {
    if (!activeCopyPop) return;
    var pop = activeCopyPop;
    activeCopyPop = null;
    if (pop.cleanup) pop.cleanup();
    if (pop.el && pop.el.parentNode) pop.el.parentNode.removeChild(pop.el);
  }

  function openCopyMenu(anchorBtn, sourceSize, onAction) {
    if (activeCopyPop && activeCopyPop.anchor === anchorBtn) {
      closeCopyMenu();
      return;
    }
    closeCopyMenu();
    if (activeComboClose) activeComboClose();

    var idx = SIZES.indexOf(sourceSize);
    var prevSize = idx > 0 ? SIZES[idx - 1] : null;
    var nextSize = idx < SIZES.length - 1 ? SIZES[idx + 1] : null;

    var pop = el("div", "bm-copy-pop");
    pop.setAttribute("role", "menu");
    pop.setAttribute("aria-label", SHORT[sourceSize] + " 행 복사 메뉴");

    if (nextSize) {
      var downItem = btn("bm-copy-item", "↓ 바로 아래 티어로 복사", function () {
        closeCopyMenu();
        onAction("copy-one", nextSize, true);
      });
      downItem.append(el("span", "bm-copy-sub", SHORT[sourceSize] + " → " + SHORT[nextSize]));
      pop.append(downItem);
    }
    if (prevSize) {
      var upItem = btn("bm-copy-item", "↑ 바로 위 티어로 복사", function () {
        closeCopyMenu();
        onAction("copy-one", prevSize, true);
      });
      upItem.append(el("span", "bm-copy-sub", SHORT[sourceSize] + " → " + SHORT[prevSize]));
      pop.append(upItem);
    }

    pop.append(el("div", "bm-copy-div"));
    pop.append(el("div", "bm-copy-sect-lbl", "전체 티어(S·M·L·XL)에 채우기"));

    var fillModelsOnly = btn("bm-copy-item", "모델만 전체 채우기", function () {
      closeCopyMenu();
      onAction("fill-all", null, false);
    });
    fillModelsOnly.append(el("span", "bm-copy-sub", "노력도 유지"));
    pop.append(fillModelsOnly);

    var fillAllWithEffort = btn("bm-copy-item", "노력도 포함 전체 채우기", function () {
      closeCopyMenu();
      onAction("fill-all", null, true);
    });
    pop.append(fillAllWithEffort);

    pop.append(el("div", "bm-copy-div"));
    pop.append(el("div", "bm-copy-sect-lbl", "특정 티어로 복사"));
    var targets = el("div", "bm-copy-targets");
    SIZES.forEach(function (targetSize) {
      var tBtn = btn("bm-copy-tier-btn", SHORT[targetSize], function () {
        closeCopyMenu();
        onAction("copy-one", targetSize, true);
      });
      tBtn.disabled = targetSize === sourceSize;
      targets.append(tBtn);
    });
    pop.append(targets);

    document.body.append(pop);

    var rect = anchorBtn.getBoundingClientRect();
    var popRect = pop.getBoundingClientRect();
    var vw = window.innerWidth || 1024;
    var vh = window.innerHeight || 768;
    var left = Math.max(12, Math.min(rect.right - popRect.width, vw - popRect.width - 12));
    var top = rect.bottom + 6 + popRect.height <= vh - 12
      ? rect.bottom + 6
      : Math.max(12, rect.top - popRect.height - 6);
    pop.style.left = Math.round(left) + "px";
    pop.style.top = Math.round(top) + "px";

    function onOutside(e) {
      if (!pop.contains(e.target) && !anchorBtn.contains(e.target)) closeCopyMenu();
    }
    function onKey(e) {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        closeCopyMenu();
      }
    }
    document.addEventListener("pointerdown", onOutside, true);
    document.addEventListener("keydown", onKey, true);

    activeCopyPop = {
      el: pop,
      anchor: anchorBtn,
      cleanup: function () {
        document.removeEventListener("pointerdown", onOutside, true);
        document.removeEventListener("keydown", onKey, true);
      }
    };
  }

  /* ========================================================================
     Application State & Helpers
     ======================================================================== */
  var state = {
    theme: "dark",
    preset: "matrix",
    revision: "",
    savedRouting: null,
    draftRouting: null,
    pendingRenames: [],
    choices: null,
    modal: null
  };

  var toastTimer = 0;
  function showToast(msg, tone) {
    var node = document.getElementById("toast");
    if (!node) return;
    node.textContent = msg;
    node.className = "toast on" + (tone ? " " + tone : "");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () {
      node.classList.remove("on");
    }, 2800);
  }

  function applyTheme(theme) {
    state.theme = theme === "light" ? "light" : "dark";
    document.documentElement.setAttribute("data-theme", state.theme);
    document.querySelectorAll("[data-theme-btn]").forEach(function (b) {
      b.setAttribute("aria-pressed", String(b.dataset.themeBtn === state.theme));
    });
  }

  function setActivePreset(preset) {
    state.preset = preset;
    document.querySelectorAll("[data-preset]").forEach(function (b) {
      b.setAttribute("aria-pressed", String(b.dataset.preset === preset));
    });
  }

  function slotChip(harness) {
    var chip = el("span", "bm-chip", HARNESS_CODE[harness] || harness);
    chip.dataset.harness = harness;
    chip.title = harness;
    return chip;
  }

  function isDirty() {
    return !Api.same(state.draftRouting, state.savedRouting);
  }

  function draftChangesSummary() {
    var changes = [];
    var sb = (state.savedRouting && state.savedRouting.bundles) || {};
    var db = (state.draftRouting && state.draftRouting.bundles) || {};
    var allB = Array.from(new Set(Object.keys(sb).concat(Object.keys(db))));
    var bundleDiffs = allB.filter(function (k) { return !Api.same(sb[k], db[k]); }).length;
    if (bundleDiffs) changes.push("번들 " + bundleDiffs + "건");
    if (state.pendingRenames.length) {
      changes.push("이름 변경 " + state.pendingRenames.map(function (r) { return r.from + "→" + r.to; }).join(", "));
    }
    var sn = (state.savedRouting && state.savedRouting.nodes) || {};
    var dn = (state.draftRouting && state.draftRouting.nodes) || {};
    if (!Api.same(sn, dn)) changes.push("그래프 라우트");
    return changes.join(" · ") || "변경 사항 있음";
  }

  function findAdjacentConfiguredSize(slots, targetSize) {
    var idx = SIZES.indexOf(targetSize);
    for (var d = 1; d < SIZES.length; d++) {
      if (idx - d >= 0 && slots[SIZES[idx - d]]) return SIZES[idx - d];
      if (idx + d < SIZES.length && slots[SIZES[idx + d]]) return SIZES[idx + d];
    }
    return null;
  }

  function createDefaultSlot(harness) {
    var h = harness || "werk";
    return {
      harness: h,
      provider: h === "werk" ? "local/pangyo" : "",
      model: "",
      effort: ""
    };
  }

  /* ========================================================================
     DAG Context Strip & Bottom Global Bundles Matrix Rendering
     ======================================================================== */
  function renderDagStrip(view) {
    var wrap = document.getElementById("dag-nodes");
    wrap.replaceChildren();
    var bundleNames = {};
    view.bundles.forEach(function (b) { bundleNames[b.name] = true; });

    view.nodes.forEach(function (node) {
      var ptrs = node.pointers || {};
      var primaryPtr = ptrs["*"] || "";
      var destClass = "d-other";
      if (primaryPtr.indexOf("@caller") === 0) destClass = "d-caller";
      else if (primaryPtr.indexOf("agy") === 0) destClass = "d-agy";
      else if (primaryPtr.indexOf("codex") === 0) destClass = "d-codex";
      else if (primaryPtr.indexOf("claude") === 0) destClass = "d-claude";
      else if (primaryPtr.indexOf("werk") === 0) destClass = "d-werk";
      else if (primaryPtr.indexOf("pi-rpc") === 0) destClass = "d-pi-rpc";
      if (Object.keys(ptrs).some(function (sel) {
        var base = String(ptrs[sel] || "").split(":")[0];
        return bundleNames[base];
      })) {
        destClass = "d-bundle";
      }

      var card = el("div", "dag-node-card " + destClass);
      var top = el("div", "dag-node-top");
      top.append(
        el("span", "dag-dot"),
        el("span", "dag-node-name", node.name),
        el("span", "dag-node-kind", node.kind === "role" ? "역할" : "그룹")
      );
      if (node.size) top.append(el("span", "tag", SHORT[node.size]));
      card.append(top);

      var routes = el("div", "dag-routes");
      Object.keys(ptrs).forEach(function (sel) {
        var ptr = ptrs[sel];
        var baseName = String(ptr).split(":")[0];
        if (bundleNames[baseName]) {
          var suffix = ptr.indexOf(":") >= 0 ? ":" + ptr.slice(ptr.indexOf(":") + 1) : "";
          var chip = btn("dag-bundle-chip", "", function () {
            openEditModal(baseName);
          }, baseName + " 번들 편집 열기");
          if (sel !== "*") chip.append(el("span", "sel-tag", SHORT[sel] + " →"));
          chip.append(el("span", "", baseName + suffix));
          routes.append(chip);
        } else {
          var staticChip = el("span", "dag-static-chip", (sel === "*" ? "" : SHORT[sel] + " → ") + ptr);
          routes.append(staticChip);
        }
      });
      card.append(routes);
      wrap.append(card);
    });
  }

  var refsTipEl = null;
  function showRefsTip(anchor, bundle) {
    if (!refsTipEl) refsTipEl = document.getElementById("refs-tip");
    if (!bundle.inbound || !bundle.inbound.length) return;
    refsTipEl.replaceChildren();
    refsTipEl.append(el("div", "tr-tip-title", bundle.name + " 참조 라우트 (" + bundle.inbound.length + ")"));
    var list = el("div", "tr-tip-list");
    bundle.inbound.forEach(function (r) {
      list.append(el("span", "bm-ref-chip", r));
    });
    refsTipEl.append(list);
    refsTipEl.hidden = false;

    var rect = anchor.getBoundingClientRect();
    var tipRect = refsTipEl.getBoundingClientRect();
    var vw = window.innerWidth || 1024;
    var left = Math.max(12, Math.min(rect.left + rect.width / 2 - tipRect.width / 2, vw - tipRect.width - 12));
    var top = rect.top - tipRect.height - 8 >= 12 ? rect.top - tipRect.height - 8 : rect.bottom + 8;
    refsTipEl.style.left = Math.round(left) + "px";
    refsTipEl.style.top = Math.round(top) + "px";
  }

  function hideRefsTip() {
    if (!refsTipEl) refsTipEl = document.getElementById("refs-tip");
    if (refsTipEl) refsTipEl.hidden = true;
  }

  function renderMatrix(view) {
    var tbody = document.getElementById("bm-tbody");
    var countEl = document.getElementById("bm-count");
    tbody.replaceChildren();
    countEl.textContent = String(view.bundles.length);

    if (!view.bundles.length) {
      var emptyTr = el("tr");
      var emptyTd = el("td", "dim", "등록된 전역 번들이 없습니다. '+ 새 번들'을 눌러 추가하세요.");
      emptyTd.colSpan = 7;
      emptyTr.append(emptyTd);
      tbody.append(emptyTr);
      return;
    }

    view.bundles.forEach(function (bundle) {
      var isMulti = Boolean(bundle.slots);
      var isSelected = state.modal && state.modal.open && state.modal.originalName === bundle.name;
      var tr = el("tr", "bm-row" + (isSelected ? " bm-selected" : ""));
      tr.tabIndex = 0;
      tr.dataset.bundleRow = bundle.name;

      tr.addEventListener("click", function () {
        openEditModal(bundle.name);
      });
      tr.addEventListener("keydown", function (e) {
        if (e.key === "Enter" || e.key === " ") {
          if (e.target.closest("button") && !e.target.classList.contains("bm-name-btn")) return;
          e.preventDefault();
          openEditModal(bundle.name);
        }
      });

      // Column 1: Bundle name + calm mode tag
      var nameTd = el("td");
      var nameCell = el("div", "bm-name-cell");
      var nameBtn = btn("bm-name-btn", bundle.name, function (e) {
        e.stopPropagation();
        openEditModal(bundle.name);
      });
      var tagsWrap = el("div", "bm-name-tags");
      tagsWrap.append(el("span", "tag " + (isMulti ? "multi" : "single"), isMulti ? "티어별" : "단일 모델"));
      nameCell.append(nameBtn, tagsWrap);
      nameTd.append(nameCell);
      tr.append(nameTd);

      // Columns 2..5: S, M, L, XL (or colSpan=4 for Single-Model)
      if (!isMulti) {
        var tdSpan = el("td");
        tdSpan.colSpan = 4;
        var spanBox = el("div", "bm-single-span");
        spanBox.append(
          el("span", "tag single", "모든 티어 공통"),
          slotChip(bundle.harness),
          el("span", "bm-single-model", bundle.model || "(모델 미지정)")
        );
        if (bundle.provider || bundle.effort) {
          var metaParts = [];
          if (bundle.provider) metaParts.push(bundle.provider);
          if (bundle.effort) metaParts.push("effort: " + bundle.effort);
          spanBox.append(el("span", "bm-single-meta", "· " + metaParts.join(" · ")));
        }
        tdSpan.append(spanBox);
        tr.append(tdSpan);
      } else {
        SIZES.forEach(function (size) {
          var slot = bundle.slots[size];
          var td = el("td");
          if (!slot) {
            td.append(el("span", "tag sink", "→ caller." + SHORT[size]));
          } else {
            var cell = el("div", "bm-tier-cell");
            cell.title = [slot.harness, slot.provider, slot.model, slot.effort].filter(Boolean).join(" · ");
            var line1 = el("div", "bm-tier-line1");
            line1.append(slotChip(slot.harness));
            if (slot.effort) line1.append(el("span", "bm-effort-pill", slot.effort));
            cell.append(line1, el("div", "bm-tier-model", slot.model || "(모델 미지정)"));
            td.append(cell);
          }
          tr.append(td);
        });
      }

      // Column 6: Refs pill with hover breakdown
      var refsTd = el("td", "bm-refs-cell");
      var refsPill = el("button", "bm-refs-pill" + (bundle.refs > 0 ? " has-refs" : ""), String(bundle.refs));
      refsPill.type = "button";
      refsPill.setAttribute("aria-label", bundle.refs > 0 ? "참조 라우트: " + bundle.inbound.join(", ") : "참조 없음");
      if (bundle.refs > 0) {
        refsPill.addEventListener("mouseenter", function () { showRefsTip(refsPill, bundle); });
        refsPill.addEventListener("mouseleave", hideRefsTip);
        refsPill.addEventListener("focus", function () { showRefsTip(refsPill, bundle); });
        refsPill.addEventListener("blur", hideRefsTip);
        refsPill.addEventListener("click", function (e) { e.stopPropagation(); });
      } else {
        refsPill.addEventListener("click", function (e) { e.stopPropagation(); openEditModal(bundle.name); });
      }
      refsTd.append(refsPill);
      tr.append(refsTd);

      // Column 7: Row quick actions (Edit / Clone)
      var actTd = el("td");
      var acts = el("div", "bm-row-acts");
      acts.append(
        btn("bm-act-btn", "편집", function (e) {
          e.stopPropagation();
          openEditModal(bundle.name);
        }),
        btn("bm-act-btn", "복제", function (e) {
          e.stopPropagation();
          openCloneModal(bundle.name, Api.toPersistedBundle(bundle));
        })
      );
      actTd.append(acts);
      tr.append(actTd);

      tbody.append(tr);
    });
  }

  function renderDock() {
    var dock = document.getElementById("settings-dock");
    var summary = document.getElementById("dock-summary");
    var dirty = isDirty();
    dock.hidden = !dirty;
    if (dirty) {
      summary.textContent = draftChangesSummary();
    }
  }

  function renderPage() {
    var view = Api.buildView(state.draftRouting, state.choices);
    renderDagStrip(view);
    renderMatrix(view);
    renderDock();
  }

  /* ========================================================================
     Wide Centered Bundle Editor Modal
     ======================================================================== */
  function openEditModal(bundleName) {
    var raw = state.draftRouting.bundles && state.draftRouting.bundles[bundleName];
    if (!raw) return;
    if (bundleName === "local-qwen-4-a3b") setActivePreset("edit-single");
    else if (bundleName === "hybrid-local-cloud") setActivePreset("edit-multi");
    else setActivePreset("matrix");

    state.modal = {
      open: true,
      mode: "edit",
      originalName: bundleName,
      draftName: bundleName,
      renamingInline: false,
      draftBundle: Api.clone(raw),
      pendingModeSwitch: null,
      flashSizes: {}
    };
    renderModal();
  }

  function openNewModal() {
    setActivePreset("new-bundle");
    state.modal = {
      open: true,
      mode: "new",
      originalName: "",
      draftName: "",
      renamingInline: true,
      draftBundle: {
        harness: "werk",
        provider: "local/pangyo",
        model: "",
        effort: ""
      },
      pendingModeSwitch: null,
      flashSizes: {}
    };
    renderModal();
  }

  function openCloneModal(sourceName, sourceBundle) {
    setActivePreset("matrix");
    var existing = state.draftRouting.bundles || {};
    var base = sourceName + "-copy";
    var candidate = base;
    var n = 2;
    while (Object.prototype.hasOwnProperty.call(existing, candidate)) {
      candidate = base + "-" + n;
      n += 1;
    }
    state.modal = {
      open: true,
      mode: "clone",
      originalName: "",
      draftName: candidate,
      renamingInline: true,
      draftBundle: Api.clone(sourceBundle),
      pendingModeSwitch: null,
      flashSizes: {}
    };
    renderModal();
  }

  function closeModal() {
    if (activeComboClose) activeComboClose();
    closeCopyMenu();
    cancelHold("modal-close");
    state.modal = null;
    document.getElementById("bundle-modal-backdrop").hidden = true;
    setActivePreset("matrix");
    renderPage();
  }

  function validateModalState() {
    var m = state.modal;
    if (!m) return { ok: false };
    var nameErr = Api.validateBundleName(m.draftName, state.draftRouting.bundles, m.mode === "edit" ? m.originalName : "");
    var isMulti = Boolean(m.draftBundle.slots);
    var slotErrors = {};
    var configuredCount = 0;

    if (isMulti) {
      SIZES.forEach(function (size) {
        var s = m.draftBundle.slots[size];
        if (!s) return;
        configuredCount += 1;
        var e = Api.validateSlot(s);
        if (e) slotErrors[size] = e;
      });
    } else {
      configuredCount = 1;
      var se = Api.validateSlot(m.draftBundle);
      if (se) slotErrors["*"] = se;
    }

    var globalErr = "";
    if (isMulti && configuredCount === 0) {
      globalErr = "최소 1개 이상의 티어(S·M·L·XL)에 모델을 지정해야 합니다.";
    }

    var ok = !nameErr && !globalErr && Object.keys(slotErrors).length === 0;
    return {
      ok: ok,
      nameErr: nameErr,
      globalErr: globalErr,
      slotErrors: slotErrors
    };
  }

  function updateModalLiveFeedback() {
    var m = state.modal;
    if (!m) return;
    var v = validateModalState();
    var isMulti = Boolean(m.draftBundle.slots);

    // Update Apply button disabled state
    var applyBtn = document.getElementById("bm-apply-btn");
    if (applyBtn) {
      applyBtn.disabled = !v.ok;
      applyBtn.title = v.ok ? "변경 사항을 설정 드래프트에 반영합니다." : (v.nameErr || v.globalErr || "필수 입력 항목을 확인하세요.");
    }

    // Update name validation error if inline input is open
    var nameErrEl = document.getElementById("bm-name-err");
    if (nameErrEl) {
      nameErrEl.textContent = v.nameErr || "";
      nameErrEl.hidden = !v.nameErr;
    }
    var nameInp = document.getElementById("bm-name-input");
    if (nameInp) {
      nameInp.classList.toggle("is-invalid", Boolean(v.nameErr));
    }

    // Update global error banner
    var globalErrEl = document.getElementById("bm-global-err");
    if (globalErrEl) {
      globalErrEl.textContent = v.globalErr || "";
      globalErrEl.hidden = !v.globalErr;
    }

    // Update per-row validation status without replacing inputs
    if (isMulti) {
      SIZES.forEach(function (size) {
        var row = document.querySelector('[data-editor-row="' + size + '"]');
        if (!row) return;
        var slot = m.draftBundle.slots[size];
        var errMsg = v.slotErrors[size] || "";
        row.classList.toggle("is-invalid-row", Boolean(errMsg));
        var inp = row.querySelector(".tr-bundle-model");
        if (inp) inp.classList.toggle("is-invalid", Boolean(errMsg));
        var errNode = row.querySelector(".bm-row-err");
        if (errNode) {
          errNode.textContent = errMsg;
          errNode.hidden = !errMsg;
        }
        var okNode = row.querySelector(".bm-row-status-inline");
        if (okNode) {
          okNode.hidden = Boolean(errMsg) || !slot;
        }
      });
    } else {
      var singleRow = document.querySelector('[data-editor-row="*"]');
      var singleErr = v.slotErrors["*"] || "";
      if (singleRow) {
        singleRow.classList.toggle("is-invalid-row", Boolean(singleErr));
        var sInp = singleRow.querySelector(".tr-bundle-model");
        if (sInp) sInp.classList.toggle("is-invalid", Boolean(singleErr));
        var sErrNode = singleRow.querySelector(".bm-row-err");
        if (sErrNode) {
          sErrNode.textContent = singleErr;
          sErrNode.hidden = !singleErr;
        }
      }
      renderSinglePreviewBar();
    }
  }

  function renderSinglePreviewBar() {
    var m = state.modal;
    var bar = document.getElementById("bm-single-preview");
    if (!m || !bar || m.draftBundle.slots) return;
    bar.replaceChildren();

    var left = el("div", "bm-single-preview-left");
    left.append(
      el("span", "bm-single-tiers-lbl", "S · M · L · XL 모두"),
      el("span", "bm-single-arrow", "→"),
      slotChip(m.draftBundle.harness)
    );
    var err = Api.validateSlot(m.draftBundle);
    if (err) {
      left.append(el("span", "bm-single-model dim", "(미지정)"));
    } else {
      var modelText = m.draftBundle.model;
      var meta = [];
      if (m.draftBundle.provider) meta.push(m.draftBundle.provider);
      if (m.draftBundle.effort) meta.push(m.draftBundle.effort);
      left.append(el("span", "bm-single-model", modelText));
      if (meta.length) left.append(el("span", "bm-single-meta", "· " + meta.join(" · ")));
    }
    bar.append(left);

    var badge = el("span", "tag " + (err ? "err" : "ok"), err || "사용 가능");
    bar.append(badge);
  }

  function renderModalHeader() {
    var m = state.modal;
    var titleWrap = document.getElementById("bm-modal-title-wrap");
    var modeSeg = document.getElementById("bm-mode-seg");
    titleWrap.replaceChildren();
    modeSeg.replaceChildren();

    var isMulti = Boolean(m.draftBundle.slots);

    if (m.renamingInline) {
      var inlineWrap = el("div", "bm-name-edit-inline");
      if (m.mode === "new") inlineWrap.append(el("span", "bm-modal-title", "새 번들"));
      var inp = el("input", "inp mono bm-name-input");
      inp.id = "bm-name-input";
      inp.value = m.draftName;
      inp.placeholder = "예: local-qwen-4-a3b";
      inp.setAttribute("aria-label", "번들 이름");
      inp.addEventListener("input", function () {
        m.draftName = inp.value;
        updateModalLiveFeedback();
      });
      inp.addEventListener("keydown", function (e) {
        if (e.key === "Enter" && m.mode === "edit") {
          e.preventDefault();
          var v = validateModalState();
          if (!v.nameErr) {
            m.draftName = inp.value.trim();
            m.renamingInline = false;
            renderModalHeader();
            updateModalLiveFeedback();
          }
        } else if (e.key === "Escape" && m.mode === "edit") {
          e.preventDefault();
          e.stopPropagation();
          m.draftName = m.originalName;
          m.renamingInline = false;
          renderModalHeader();
          updateModalLiveFeedback();
        }
      });
      inlineWrap.append(inp);

      if (m.mode === "edit") {
        inlineWrap.append(
          btn("btn sm pri", "확인", function () {
            var trimmed = inp.value.trim();
            m.draftName = trimmed;
            var err = Api.validateBundleName(trimmed, state.draftRouting.bundles, m.originalName);
            if (err) {
              updateModalLiveFeedback();
              inp.focus();
              return;
            }
            m.renamingInline = false;
            renderModalHeader();
            updateModalLiveFeedback();
          }),
          btn("btn sm ghost", "취소", function () {
            m.draftName = m.originalName;
            m.renamingInline = false;
            renderModalHeader();
            updateModalLiveFeedback();
          })
        );
      }

      inlineWrap.append(el("span", "tag " + (isMulti ? "multi" : "single"), isMulti ? "티어별" : "단일 모델"));
      titleWrap.append(inlineWrap);
      var nameErr = el("div", "bm-row-err");
      nameErr.id = "bm-name-err";
      nameErr.hidden = true;
      titleWrap.append(nameErr);

      setTimeout(function () {
        if (inp.isConnected && document.activeElement !== inp) {
          inp.focus({ preventScroll: true });
          if (m.mode === "clone") inp.select();
        }
      }, 0);
    } else {
      var titleEl = el("h2", "bm-modal-title mono", m.draftName);
      titleEl.id = "bm-modal-title";
      titleWrap.append(
        titleEl,
        el("span", "tag " + (isMulti ? "multi" : "single"), isMulti ? "티어별" : "단일 모델")
      );
      if (m.mode === "edit" && m.draftName !== m.originalName) {
        titleWrap.append(el("span", "tag draft-rename", m.originalName + " → " + m.draftName));
      }
      titleWrap.append(btn("bm-rename-trigger", "✎ 이름 변경", function () {
        m.renamingInline = true;
        renderModalHeader();
        updateModalLiveFeedback();
      }, "번들 이름 변경 (드래프트에 안전하게 스테이징)"));
    }

    // Mode Segmented Switch: 단일 모델 | 티어별
    [
      { multi: false, label: "단일 모델" },
      { multi: true, label: "티어별" }
    ].forEach(function (opt) {
      var b = btn("", opt.label, function () {
        if (opt.multi === isMulti) return;
        handleModeSwitch(opt.multi);
      });
      b.setAttribute("aria-pressed", String(opt.multi === isMulti));
      modeSeg.append(b);
    });
  }

  function handleModeSwitch(toMulti) {
    var m = state.modal;
    if (!m) return;
    closeCopyMenu();
    if (activeComboClose) activeComboClose();

    if (toMulti) {
      // Single -> Multi: seed large (or medium) if configured, else empty slots
      var base = Api.clone(m.draftBundle);
      var nextSlots = {};
      if (String(base.model || "").trim()) {
        nextSlots.large = {
          harness: base.harness,
          provider: base.harness === "werk" ? (base.provider || "") : "",
          model: base.model,
          effort: base.effort || ""
        };
      } else {
        nextSlots.large = createDefaultSlot(base.harness);
      }
      m.draftBundle = { slots: nextSlots };
      m.pendingModeSwitch = null;
      renderModal();
      return;
    }

    // Multi -> Single: check how many tiers are configured
    var configured = SIZES.filter(function (s) { return Boolean(m.draftBundle.slots[s]); });
    if (configured.length <= 1) {
      var chosen = configured[0];
      var src = chosen ? m.draftBundle.slots[chosen] : createDefaultSlot("werk");
      m.draftBundle = Api.clone(src);
      m.pendingModeSwitch = null;
      renderModal();
      return;
    }

    // > 1 tiers configured: show clean inline confirmation banner instead of silent loss
    var defaultSize = configured.indexOf("large") >= 0 ? "large" : configured[0];
    m.pendingModeSwitch = {
      choices: configured,
      selectedSize: defaultSize
    };
    renderModeConfirmBanner();
  }

  function renderModeConfirmBanner() {
    var m = state.modal;
    var banner = document.getElementById("bm-mode-confirm");
    if (!m || !m.pendingModeSwitch) {
      banner.hidden = true;
      banner.replaceChildren();
      return;
    }
    banner.hidden = false;
    banner.replaceChildren();

    var top = el("div", "bm-confirm-top");
    top.append(
      el("span", "bm-confirm-title", "단일 모델로 전환하면 나머지 티어 설정은 제거됩니다 (" + m.pendingModeSwitch.choices.length + "개 티어 중 1개 선택):")
    );
    banner.append(top);

    var row = el("div", "bm-confirm-choices");
    m.pendingModeSwitch.choices.forEach(function (size) {
      var s = m.draftBundle.slots[size];
      var label = SHORT[size] + ": " + (s.model || s.harness);
      var pill = btn("bm-choice-pill", label, function () {
        m.pendingModeSwitch.selectedSize = size;
        renderModeConfirmBanner();
      });
      pill.setAttribute("aria-pressed", String(m.pendingModeSwitch.selectedSize === size));
      row.append(pill);
    });

    var acts = el("div", "bm-confirm-acts");
    acts.append(
      btn("btn sm ghost", "유지", function () {
        m.pendingModeSwitch = null;
        renderModeConfirmBanner();
      }),
      btn("btn sm pri", "단일 모델로 전환", function () {
        var picked = m.draftBundle.slots[m.pendingModeSwitch.selectedSize];
        m.draftBundle = Api.clone(picked);
        m.pendingModeSwitch = null;
        renderModal();
      })
    );
    row.append(acts);
    banner.append(row);
  }

  function buildSlotControls(slot, size, hasWerkCol, onMutate) {
    var harnessSel = el("select", "sel mono");
    harnessSel.setAttribute("aria-label", (size ? SHORT[size] + " " : "") + "하네스");
    PALETTE.forEach(function (h) { harnessSel.append(optionEl(h, h)); });
    harnessSel.value = slot.harness;

    var providerWrap = null;
    var providerSel = null;
    if (hasWerkCol) {
      if (slot.harness === "werk") {
        providerSel = el("select", "sel mono");
        providerSel.setAttribute("aria-label", (size ? SHORT[size] + " " : "") + "프로바이더");
        providerSel.append(optionEl("", "(전체/자동)"));
        Api.providerOptions("werk").forEach(function (p) {
          providerSel.append(optionEl(p, p));
        });
        providerSel.value = slot.provider || "";
        providerWrap = providerSel;
      } else {
        providerWrap = el("span", "bm-provider-na", "—");
        providerWrap.title = "werk 하네스에서만 프로바이더를 지정합니다.";
      }
    }

    var modelWrap = el("div", "bm-model-wrap");
    var modelInput = el("input", "inp mono tr-bundle-model");
    modelInput.value = slot.model || "";
    modelInput.placeholder = slot.harness + " 모델 검색 또는 입력...";
    modelInput.setAttribute("aria-label", (size ? SHORT[size] + " " : "") + "모델");

    var effortSel = el("select", "sel mono");
    effortSel.setAttribute("aria-label", (size ? SHORT[size] + " " : "") + "노력도");

    function syncEfforts(keepEffort) {
      var opts = Api.effortOptions(slot.harness, slot.model, keepEffort);
      effortSel.replaceChildren();
      opts.forEach(function (e) {
        effortSel.append(optionEl(e, e || "—"));
      });
      effortSel.value = opts.indexOf(keepEffort || "") >= 0 ? (keepEffort || "") : "";
      slot.effort = effortSel.value;
    }
    syncEfforts(slot.effort);

    var combo = attachCombobox(modelInput, {
      getOptions: function () {
        var provFilter = slot.harness === "werk" && providerSel ? providerSel.value : "";
        var list = Api.modelOptions(slot.harness, provFilter);
        if (slot.harness === "werk" && provFilter && !list.length) {
          return Api.modelOptions("werk", "");
        }
        return list;
      },
      onPick: function (picked) {
        slot.model = picked.id;
        if (slot.harness === "werk" && picked.provider) {
          slot.provider = picked.provider;
          if (providerSel) providerSel.value = picked.provider;
        }
        syncEfforts(slot.effort);
        onMutate(false);
      }
    });

    modelInput.addEventListener("input", function () {
      slot.model = modelInput.value.trim();
      syncEfforts(slot.effort);
      onMutate(false);
    });

    effortSel.addEventListener("change", function () {
      slot.effort = effortSel.value;
      onMutate(false);
    });

    if (providerSel) {
      providerSel.addEventListener("change", function () {
        slot.provider = providerSel.value;
        // If current model belongs to a different provider, keep or let user pick cleanly
        if (slot.model) {
          var matching = Api.modelOptions("werk", slot.provider).some(function (x) { return x.id === slot.model; });
          if (slot.provider && !matching) {
            slot.model = "";
            modelInput.value = "";
            slot.effort = "";
          }
        }
        syncEfforts(slot.effort);
        onMutate(false);
      });
    }

    harnessSel.addEventListener("change", function () {
      slot.harness = harnessSel.value;
      slot.provider = slot.harness === "werk" ? "local/pangyo" : "";
      // Switching harness MUST clear stale model data and warn explicitly
      slot.model = "";
      slot.effort = "";
      onMutate(true);
    });

    var rowErr = el("div", "bm-row-err");
    rowErr.hidden = true;
    modelWrap.append(combo.node, rowErr);

    if (size) {
      var statusLine = el("div", "bm-row-status-inline");
      statusLine.append(el("span", "ok-dot", "준비됨"));
      modelWrap.append(statusLine);
    }

    return {
      harnessSel: harnessSel,
      providerWrap: providerWrap,
      modelWrap: modelWrap,
      effortSel: effortSel
    };
  }

  function renderModalBody() {
    var m = state.modal;
    var body = document.getElementById("bm-modal-body");
    body.replaceChildren();

    var isMulti = Boolean(m.draftBundle.slots);
    var hasWerk = isMulti
      ? SIZES.some(function (s) { return m.draftBundle.slots[s] && m.draftBundle.slots[s].harness === "werk"; })
      : m.draftBundle.harness === "werk";

    var scroll = el("div", "bm-edit-scroll");
    var grid = el("div", "bm-grid " + (isMulti ? "is-multi" : "is-single") + (hasWerk ? " has-werk" : ""));

    // Header Row (non-wrapping Korean headers)
    var headRow = el("div", "bm-grid-head");
    var cols = isMulti
      ? (hasWerk ? ["티어", "하네스", "프로바이더", "모델", "노력도", "행 작업"] : ["티어", "하네스", "모델", "노력도", "행 작업"])
      : (hasWerk ? ["하네스", "프로바이더", "모델", "노력도"] : ["하네스", "모델", "노력도"]);

    cols.forEach(function (label, idx) {
      var isLastAction = isMulti && idx === cols.length - 1;
      headRow.append(el("div", "bm-col-th" + (isLastAction ? " right" : ""), label));
    });
    grid.append(headRow);

    if (!isMulti) {
      var singleRow = el("div", "bm-grid-row");
      singleRow.dataset.editorRow = "*";
      var ctrls = buildSlotControls(m.draftBundle, "", hasWerk, function (needsRebuild) {
        if (needsRebuild) renderModalBody();
        updateModalLiveFeedback();
      });
      singleRow.append(ctrls.harnessSel);
      if (hasWerk) singleRow.append(ctrls.providerWrap);
      singleRow.append(ctrls.modelWrap, ctrls.effortSel);
      grid.append(singleRow);
    } else {
      SIZES.forEach(function (size, idx) {
        var slot = m.draftBundle.slots[size];
        var row = el("div", "bm-grid-row" + (slot ? "" : " is-unset") + (m.flashSizes[size] ? " row-flash" : ""));
        row.dataset.editorRow = size;

        row.append(el("span", "bm-tier-badge", SHORT[size]));

        if (!slot) {
          var unsetSpan = el("div", "bm-unset-span");
          unsetSpan.append(
            el("span", "tag sink", "→ 호출자 티어 (caller." + SHORT[size] + ")"),
            el("span", "bm-unset-hint", "미지정 시 호출자의 " + SHORT[size] + " 티어 모델로 자동 해석됩니다.")
          );
          row.append(unsetSpan);

          var unsetActs = el("div", "bm-unset-actions");
          var adj = findAdjacentConfiguredSize(m.draftBundle.slots, size);
          if (adj) {
            unsetActs.append(btn("btn sm ghost", "+ " + SHORT[adj] + "에서 복사", function () {
              m.draftBundle.slots[size] = Api.clone(m.draftBundle.slots[adj]);
              m.flashSizes = {};
              m.flashSizes[size] = true;
              renderModalBody();
              updateModalLiveFeedback();
            }, SHORT[adj] + " 티어 설정을 " + SHORT[size] + "로 복사"));
          }
          unsetActs.append(btn("btn sm", "+ 지정", function () {
            var seedHarness = adj ? m.draftBundle.slots[adj].harness : "werk";
            m.draftBundle.slots[size] = createDefaultSlot(seedHarness);
            m.flashSizes = {};
            m.flashSizes[size] = true;
            renderModalBody();
            updateModalLiveFeedback();
            var targetInput = body.querySelector('[data-editor-row="' + size + '"] .tr-bundle-model');
            if (targetInput) targetInput.focus();
          }, SHORT[size] + " 티어 직접 지정"));
          row.append(unsetActs);
        } else {
          var sCtrls = buildSlotControls(slot, size, hasWerk, function (needsRebuild) {
            if (needsRebuild) renderModalBody();
            updateModalLiveFeedback();
          });
          row.append(sCtrls.harnessSel);
          if (hasWerk) row.append(sCtrls.providerWrap);
          row.append(sCtrls.modelWrap, sCtrls.effortSel);

          var rowActs = el("div", "bm-row-actions");
          var upBtn = btn("ibtn", "↑", function () {
            var prev = SIZES[idx - 1];
            var curCopy = Api.clone(m.draftBundle.slots[size]);
            var adjCopy = Api.clone(m.draftBundle.slots[prev]);
            if (adjCopy) m.draftBundle.slots[size] = adjCopy;
            else delete m.draftBundle.slots[size];
            m.draftBundle.slots[prev] = curCopy;
            m.flashSizes = {};
            m.flashSizes[size] = true;
            m.flashSizes[prev] = true;
            renderModalBody();
            updateModalLiveFeedback();
          }, SHORT[size] + " ↔ " + (idx > 0 ? SHORT[SIZES[idx - 1]] : "") + " 맞바꾸기");
          upBtn.disabled = idx === 0;

          var downBtn = btn("ibtn", "↓", function () {
            var next = SIZES[idx + 1];
            var curCopy = Api.clone(m.draftBundle.slots[size]);
            var adjCopy = Api.clone(m.draftBundle.slots[next]);
            if (adjCopy) m.draftBundle.slots[size] = adjCopy;
            else delete m.draftBundle.slots[size];
            m.draftBundle.slots[next] = curCopy;
            m.flashSizes = {};
            m.flashSizes[size] = true;
            m.flashSizes[next] = true;
            renderModalBody();
            updateModalLiveFeedback();
          }, SHORT[size] + " ↔ " + (idx < SIZES.length - 1 ? SHORT[SIZES[idx + 1]] : "") + " 맞바꾸기");
          downBtn.disabled = idx === SIZES.length - 1;

          var copyBtn = btn("bm-copy-btn", "복사 ▾", null, "다른 티어로 복사");
          copyBtn.addEventListener("click", function (e) {
            e.stopPropagation();
            openCopyMenu(copyBtn, size, function (action, targetSize, includeEffort) {
              var sourceSlot = m.draftBundle.slots[size];
              if (!sourceSlot) return;
              if (action === "copy-one" && targetSize) {
                m.draftBundle.slots[targetSize] = Api.clone(sourceSlot);
                m.flashSizes = {};
                m.flashSizes[targetSize] = true;
                showToast(SHORT[size] + " 설정을 " + SHORT[targetSize] + " 티어로 복사했습니다.", "ok");
              } else if (action === "fill-all") {
                m.flashSizes = {};
                SIZES.forEach(function (ts) {
                  if (ts === size) return;
                  var prevEffort = m.draftBundle.slots[ts] ? m.draftBundle.slots[ts].effort : "";
                  var cloned = Api.clone(sourceSlot);
                  if (!includeEffort) {
                    var supported = Api.effortOptions(cloned.harness, cloned.model, prevEffort);
                    cloned.effort = prevEffort && supported.indexOf(prevEffort) >= 0 ? prevEffort : "";
                  }
                  m.draftBundle.slots[ts] = cloned;
                  m.flashSizes[ts] = true;
                });
                showToast(
                  includeEffort ? "모델과 노력도를 모든 티어에 채웠습니다." : "모델을 모든 티어에 채웠습니다 (기존 노력도 유지).",
                  "ok"
                );
              }
              renderModalBody();
              updateModalLiveFeedback();
            });
          });

          var clearBtn = btn("ibtn danger-ico", "×", function () {
            delete m.draftBundle.slots[size];
            m.flashSizes = {};
            renderModalBody();
            updateModalLiveFeedback();
          }, SHORT[size] + " 비우기 (호출자 티어 사용)");

          rowActs.append(upBtn, downBtn, copyBtn, clearBtn);
          row.append(rowActs);
        }

        grid.append(row);
      });
      m.flashSizes = {};
    }

    scroll.append(grid);
    body.append(scroll);

    // Inline Global Error Banner
    var globalErr = el("p", "ierr");
    globalErr.id = "bm-global-err";
    globalErr.setAttribute("role", "alert");
    globalErr.hidden = true;
    body.append(globalErr);

    // Single-Model Live Resolution Summary Bar (ONLY in Single-model mode; NO 4-card grid!)
    if (!isMulti) {
      var singlePreview = el("div", "bm-single-preview");
      singlePreview.id = "bm-single-preview";
      body.append(singlePreview);
    }
  }

  function renderModalFooter() {
    var m = state.modal;
    var foot = document.getElementById("bm-modal-foot");
    foot.replaceChildren();

    var refsWrap = el("div", "bm-foot-refs");
    var refsMap = Api.computeInboundRefs(state.draftRouting);
    var refs = m.mode === "edit" ? (refsMap[m.originalName] || []) : [];

    if (m.mode !== "edit") {
      refsWrap.append(el("span", "", m.mode === "clone" ? "복제된 새 번들 드래프트" : "새 전역 번들 생성"));
    } else if (refs.length) {
      refsWrap.append(el("span", "", "참조 상태:"));
      refs.forEach(function (r) {
        refsWrap.append(el("span", "bm-ref-chip", r.label));
      });
    } else {
      refsWrap.append(el("span", "", "참조 없음 (안전하게 삭제 가능)"));
    }
    foot.append(refsWrap);

    var acts = el("div", "bm-foot-acts");

    // Clone button inside edit modal
    if (m.mode === "edit") {
      acts.append(btn("btn ghost", "복제", function () {
        var nameGuess = m.draftName.trim() || m.originalName;
        openCloneModal(nameGuess, Api.toPersistedBundle(m.draftBundle));
      }, "현재 설정으로 새 번들 복제"));
    }

    // Hold-to-Confirm Delete (when editing existing bundle)
    if (m.mode === "edit") {
      var delWrap = el("div", "bm-delete-wrap");
      var delBtn = el("button", "btn danger", "꾹 눌러 삭제");
      delBtn.type = "button";
      if (refs.length > 0) {
        delBtn.disabled = true;
        delBtn.title = refs.map(function (r) { return r.label; }).join(", ") + "에서 참조 중이므로 삭제할 수 없습니다.";
        delWrap.append(delBtn, el("span", "bm-delete-reason", refs.map(function (r) { return r.label; }).join(", ") + "에서 참조 중"));
      } else {
        delBtn.title = "1.5초간 꾹 눌러 번들 삭제";
        attachHoldConfirm(delBtn, {
          duration: 1500,
          onConfirm: function () {
            var deletedName = m.originalName;
            delete state.draftRouting.bundles[deletedName];
            closeModal();
            showToast("'" + deletedName + "' 번들을 드래프트에서 삭제했습니다.", "warn");
          },
          onCancel: function (reason) {
            if (reason === "early-release") {
              showToast("1.5초간 꾹 누르면 삭제됩니다.", "warn");
            }
          }
        });
        delWrap.append(delBtn);
      }
      acts.append(delWrap);
    }

    acts.append(btn("btn ghost", "취소", closeModal));

    var applyBtn = btn("btn pri", m.mode === "edit" ? "적용" : "추가", function () {
      var v = validateModalState();
      if (!v.ok) {
        updateModalLiveFeedback();
        return;
      }
      var finalName = m.draftName.trim();
      var persisted = Api.toPersistedBundle(m.draftBundle);
      state.draftRouting.bundles = state.draftRouting.bundles || {};

      if (m.mode === "edit" && finalName !== m.originalName) {
        // Safe draft-scoped rename: preserves order/data and updates node refs in draft without saving unrelated graph edits
        var rebuilt = {};
        Object.keys(state.draftRouting.bundles).forEach(function (k) {
          if (k === m.originalName) rebuilt[finalName] = persisted;
          else rebuilt[k] = state.draftRouting.bundles[k];
        });
        state.draftRouting.bundles = rebuilt;
        Api.rewriteBundleRenameInNodes(state.draftRouting.nodes, m.originalName, finalName);
        state.pendingRenames.push({ from: m.originalName, to: finalName });
        showToast("'" + m.originalName + "' → '" + finalName + "' 변경이 드래프트에 반영되었습니다. (저장 전)", "ok");
      } else {
        state.draftRouting.bundles[finalName] = persisted;
        showToast("'" + finalName + "' 번들이 드래프트에 적용되었습니다.", "ok");
      }
      closeModal();
    });
    applyBtn.id = "bm-apply-btn";
    acts.append(applyBtn);

    foot.append(acts);
  }

  function renderModal() {
    var backdrop = document.getElementById("bundle-modal-backdrop");
    if (!state.modal || !state.modal.open) {
      backdrop.hidden = true;
      return;
    }
    backdrop.hidden = false;
    renderModalHeader();
    renderModeConfirmBanner();
    renderModalBody();
    renderModalFooter();
    updateModalLiveFeedback();
    renderPage();
  }

  /* ========================================================================
     Initialization & Global Wire-Up
     ======================================================================== */
  function init() {
    var initial = Api.getTierRouting();
    state.revision = initial.revision;
    state.savedRouting = Api.clone(initial.routing);
    state.draftRouting = Api.clone(initial.routing);
    state.choices = Api.getSupportChoices();

    applyTheme("dark");
    setActivePreset("matrix");
    renderPage();

    // Theme toggles
    document.querySelectorAll("[data-theme-btn]").forEach(function (b) {
      b.addEventListener("click", function () {
        applyTheme(b.dataset.themeBtn);
      });
    });

    // Preset quick-open buttons
    document.querySelectorAll("[data-preset]").forEach(function (b) {
      b.addEventListener("click", function () {
        var p = b.dataset.preset;
        if (p === "matrix") closeModal();
        else if (p === "edit-single") {
          if (state.draftRouting.bundles["local-qwen-4-a3b"]) openEditModal("local-qwen-4-a3b");
          else {
            var firstSingle = Object.keys(state.draftRouting.bundles).find(function (k) { return !state.draftRouting.bundles[k].slots; });
            if (firstSingle) openEditModal(firstSingle);
          }
        } else if (p === "edit-multi") {
          if (state.draftRouting.bundles["hybrid-local-cloud"]) openEditModal("hybrid-local-cloud");
          else {
            var firstMulti = Object.keys(state.draftRouting.bundles).find(function (k) { return Boolean(state.draftRouting.bundles[k].slots); });
            if (firstMulti) openEditModal(firstMulti);
          }
        } else if (p === "new-bundle") {
          openNewModal();
        }
      });
    });

    document.getElementById("btn-new-bundle").addEventListener("click", openNewModal);

    document.getElementById("btn-reset-fixtures").addEventListener("click", function () {
      var reset = Api.resetFixtures();
      state.revision = reset.revision;
      state.savedRouting = Api.clone(reset.routing);
      state.draftRouting = Api.clone(reset.routing);
      state.pendingRenames = [];
      closeModal();
      showToast("시드 데이터로 초기화했습니다.", "ok");
    });

    // Simulate unrelated graph edit to demonstrate draft-scoped rename isolation
    document.getElementById("btn-sim-graph-edit").addEventListener("click", function () {
      var cur = (state.draftRouting.nodes.plan && state.draftRouting.nodes.plan["*"]) || "agy.medium";
      state.draftRouting.nodes.plan["*"] = cur === "agy.medium" ? "codex.medium" : "agy.medium";
      renderPage();
      showToast("plan 라우트를 '" + state.draftRouting.nodes.plan["*"] + "'(으)로 드래프트 변경했습니다.", "ok");
    });

    // Dock actions
    document.getElementById("btn-dock-discard").addEventListener("click", function () {
      state.draftRouting = Api.clone(state.savedRouting);
      state.pendingRenames = [];
      renderPage();
      showToast("미저장 드래프트를 취소했습니다.", "warn");
    });

    document.getElementById("btn-dock-save").addEventListener("click", function () {
      var res = Api.saveTierRouting({
        revision: state.revision,
        value: state.draftRouting,
        bundle_renames: state.pendingRenames
      });
      if (res && res.ok) {
        state.revision = res.revision;
        state.savedRouting = Api.clone(res.routing);
        state.draftRouting = Api.clone(res.routing);
        state.pendingRenames = [];
        renderPage();
        showToast("전역 티어 라우팅 설정이 저장되었습니다. (" + res.revision + ")", "ok");
      }
    });

    // Modal close handlers
    document.getElementById("bm-modal-close").addEventListener("click", closeModal);
    document.getElementById("bundle-modal-backdrop").addEventListener("click", function (e) {
      if (e.target === e.currentTarget) closeModal();
    });
    document.addEventListener("keydown", function (e) {
      if (e.key === "Escape" && state.modal && state.modal.open) {
        if (activeCopyPop || activeComboClose) return;
        e.preventDefault();
        closeModal();
      }
    });
  }

  init();
})();
