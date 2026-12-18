var WsSettingsCombobox = (function () {
  "use strict";
  var FALLBACK_HARNESSES = ["claude", "codex", "agy", "werk"];
  var PENDING_RETRY_MS = 1500;
  var CHOICES_TTL_MS = 5 * 60 * 1000;
  var choicesLoadedAt = 0;
  var choicesPromise = null;
  var choicesData = null;
  var choicesGeneration = 0;
  var disabledHarnesses = [];
  var disabledPolicyGen = 0;
  var seq = 0;
  var activeClose = null;
  // Initial loads, pending retries and explicit reloads all notify the same
  // subscribers. Disposal removes a control even during an in-flight load.
  var refreshHooks = [];
  var MAX_PENDING_RETRIES = 20;
  var pendingRetries = 0;

  function tr() {
    return typeof window !== "undefined" && typeof window.wsT === "function" ? window.wsT.apply(window, arguments) : arguments[0];
  }

  function normalizeHarnessName(name) {
    var key = String(name == null ? "" : name).trim().toLowerCase();
    return key === "pi" ? "werk" : key;
  }

  function normalizeDisabledHarnesses(names) {
    var raw = Array.isArray(names) ? names : String(names == null ? "" : names).split(",");
    var out = [];
    raw.forEach(function (item) {
      var name = normalizeHarnessName(item);
      if (name && out.indexOf(name) < 0) out.push(name);
    });
    return out;
  }

  function applyDisabledHarnesses(names) {
    var next = normalizeDisabledHarnesses(names);
    var changed = next.join(",") !== disabledHarnesses.join(",");
    disabledHarnesses = next;
    if (changed) disabledPolicyGen++;
    return changed;
  }

  function isHarnessDisabled(name) {
    var key = normalizeHarnessName(name);
    if (!key) return false;
    return disabledHarnesses.some(function (item) { return normalizeHarnessName(item) === key; });
  }

  function disabledHarnessLabel(name) {
    var key = normalizeHarnessName(name) || String(name || "");
    return tr("js.settings.tier_routing.disabled.reference", key);
  }

  function invalidateChoices() {
    choicesGeneration++;
    choicesData = null;
    choicesPromise = null;
    pendingRetries = 0;
  }

  function notifyRefreshHooks() {
    refreshHooks.slice().forEach(function (hook) {
      if (!hook.gone()) { try { hook.refresh(); } catch (_) {} }
    });
    pruneRefreshHooks();
  }

  function expireChoices() {
    // Drop the resolved promise too, and fence any outstanding pending retry.
    if (choicesData && Date.now() - choicesLoadedAt >= CHOICES_TTL_MS) invalidateChoices();
  }

  function loadChoices() {
    expireChoices();
    if (choicesData) return Promise.resolve(choicesData);
    if (choicesPromise) return choicesPromise;
    if (typeof fetch !== "function") {
      choicesLoadedAt = Date.now();
      choicesData = { harnesses: [], all_harnesses: [], disabled_harnesses: disabledHarnesses.slice(), failed: true };
      return Promise.resolve(choicesData);
    }
    var generation = choicesGeneration;
    var policyGen = disabledPolicyGen;
    choicesPromise = fetch("/support/choices", { credentials: "same-origin", cache: "no-store" })
      .then(function (resp) {
        if (!resp || !resp.ok) throw new Error("choices unavailable");
        return resp.json();
      })
      .then(function (json) {
        if (generation !== choicesGeneration || policyGen !== disabledPolicyGen) return;
        if (!json || !Array.isArray(json.harnesses)) throw new Error("invalid choices");
        if (Array.isArray(json.disabled_harnesses)) {
          applyDisabledHarnesses(json.disabled_harnesses);
          policyGen = disabledPolicyGen;
        }
        // pickers are harnesses that list models for this picker but open no
        // support conversation or lead (a worker-only backend): beside the rest here.
        choicesLoadedAt = Date.now();
        var listed = json.harnesses.concat(Array.isArray(json.pickers) ? json.pickers : []);
        choicesData = {
          harnesses: listed.filter(function (h) { return h && !isHarnessDisabled(h.harness); }),
          all_harnesses: listed.slice(),
          disabled_harnesses: disabledHarnesses.slice(),
          failed: false
        };
        // A picker's model list is fetched in the background and is missing from
        // this answer: ask again shortly rather than keep the answer for the page.
        if (json.pickers_pending && typeof setTimeout === "function" && pendingRetries < MAX_PENDING_RETRIES) {
          pendingRetries++;
          setTimeout(function () {
            if (generation !== choicesGeneration) return;
            choicesData = null;
            choicesPromise = null;
            // Fetched here, not left for the next interaction: an open picker
            // shows the list as soon as it arrives.
            loadChoices();
          }, PENDING_RETRY_MS);
        } else if (!json.pickers_pending) {
          pendingRetries = 0;
        }
        return choicesData;
      })
      .catch(function () {
        if (generation !== choicesGeneration || policyGen !== disabledPolicyGen) return;
        choicesLoadedAt = Date.now();
        choicesData = { harnesses: [], all_harnesses: [], disabled_harnesses: disabledHarnesses.slice(), failed: true };
        return choicesData;
      })
      .then(function (resolved) {
        if (generation !== choicesGeneration || policyGen !== disabledPolicyGen) return;
        notifyRefreshHooks();
        return resolved;
      });
    return choicesPromise;
  }

  function pruneRefreshHooks() {
    refreshHooks = refreshHooks.filter(function (hook) { return !hook.gone(); });
  }

  // subscribe registers a refresh hook and returns an idempotent unsubscribe, so
  // an owner that replaces its controls drops the hook at once instead of
  // waiting for a later check to see the controls connected and then detached.
  function subscribe(refresh, gone) {
    if (typeof refresh !== "function" || typeof gone !== "function") return function () {};
    pruneRefreshHooks();
    var hook = { gone: gone, refresh: refresh };
    refreshHooks.push(hook);
    return function unsubscribe() {
      refreshHooks = refreshHooks.filter(function (h) { return h !== hook; });
    };
  }

  // liveHookCount reports how many refresh hooks are registered (test seam).
  function liveHookCount() {
    return refreshHooks.length;
  }

  function reloadChoices() {
    invalidateChoices();
    pruneRefreshHooks();
    if (!refreshHooks.length) return Promise.resolve(null);
    return loadChoices();
  }

  // Shared manual "Reload Models" flow: one in-flight request and one state
  // visible to every header button (Tier Routing and Capability Tier Matrix).
  var modelReload = { state: "", pending: null, listeners: [] };

  function notifyModelReload() {
    modelReload.listeners = modelReload.listeners.filter(function (l) { return !l.gone(); });
    modelReload.listeners.slice().forEach(function (l) { try { l.fn(modelReload.state); } catch (_) {} });
  }

  function reloadModels() {
    if (modelReload.pending) return modelReload.pending;
    modelReload.state = "loading";
    notifyModelReload();
    modelReload.pending = fetch("/support/choices/refresh", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: "{}",
      credentials: "same-origin",
      cache: "no-store"
    }).then(function (response) {
      if (!response.ok) throw new Error("model choices refresh failed");
      return response.json();
    }).then(function () {
      return reloadChoices();
    }).then(function () {
      modelReload.state = "success";
    }, function () {
      modelReload.state = "error";
    }).then(function () {
      modelReload.pending = null;
      notifyModelReload();
      return modelReload.state;
    });
    return modelReload.pending;
  }

  function modelReloadState() { return modelReload.state; }

  function onModelReload(fn, gone) {
    if (typeof fn !== "function" || typeof gone !== "function") return;
    modelReload.listeners = modelReload.listeners.filter(function (l) { return !l.gone(); });
    var listener = { fn: fn, gone: gone };
    modelReload.listeners.push(listener);
    return function () {
      modelReload.listeners = modelReload.listeners.filter(function (l) { return l !== listener; });
    };
  }

  function harnessEntry(name) {
    var key = String(name || "").trim().toLowerCase();
    var list = choicesData && Array.isArray(choicesData.all_harnesses) ? choicesData.all_harnesses
      : choicesData && Array.isArray(choicesData.harnesses) ? choicesData.harnesses : null;
    if (!key || !list) return null;
    for (var i = 0; i < list.length; i++) {
      var h = list[i];
      if (h && String(h.harness || "").trim().toLowerCase() === key) return h;
    }
    return null;
  }

  function backendOptions(current) {
    var out = [];
    var listed = choicesData && Array.isArray(choicesData.all_harnesses) ? choicesData.all_harnesses
      : choicesData && Array.isArray(choicesData.harnesses) ? choicesData.harnesses : [];
    if (listed.length) {
      out = listed
        .filter(function (h) { return h && h.harness && !isHarnessDisabled(h.harness); })
        .map(function (h) {
          return {
            id: String(h.harness),
            tag: h.available === false ? tr("js.settings.combo.unavailable") : "",
            unavailable: h.available === false
          };
        });
    } else {
      out = FALLBACK_HARNESSES.filter(function (id) { return !isHarnessDisabled(id); }).map(function (id) { return { id: id }; });
    }
    var cur = String(current == null ? "" : current).trim();
    if (cur && isHarnessDisabled(cur) && !out.some(function (o) { return o.id === cur; })) {
      out.push({ id: cur, tag: tr("js.settings.tier_routing.disabled.tag"), unavailable: true, disabled: true, title: disabledHarnessLabel(cur) });
    }
    return out;
  }

  function modelKey(model, provider) {
    return model && provider ? provider + " " + model : model;
  }

  function modelSelection(key, provider) {
    var match = /^(openai|openrouter|local\/[a-z0-9-]+) (.+)$/.exec(key);
    return match ? { model: match[2], provider: match[1] } : { model: key, provider: provider || "" };
  }

  function modelChoices(harnessName, provider) {
    if (isHarnessDisabled(harnessName)) return [];
    var h = harnessEntry(harnessName);
    if (!h || !Array.isArray(h.models)) return [];
    var werk = h.harness === "werk";
    var choices = [];
    h.models.forEach(function (m) {
      if (!m || !m.id) return;
      var endpoint = m.provider || (werk ? "openrouter" : "");
      if (werk && provider && endpoint !== provider) return;
      var id = String(m.id);
      choices.push({
        harness: h.harness, provider: endpoint, id: id, label: m.display_name,
        value: modelKey(id, endpoint), thinking: m.thinking,
        available: m.available ?? h.available, isDefault: m.is_default
      });
    });
    return choices;
  }

  function modelOptions(harnessName) {
    return modelChoices(harnessName).map(function (choice) {
      return { id: choice.value, thinking: choice.thinking === true };
    });
  }

  function providerOptions(harnessName) {
    var key = String(harnessName || "").trim().toLowerCase();
    if (key !== "werk" || isHarnessDisabled(key)) return [];
    var out = ["openrouter", "openai"];
    var h = harnessEntry(key);
    function add(value) {
      var id = String(value || "").trim();
      if (id && out.indexOf(id) < 0) out.push(id);
    }
    if (h && Array.isArray(h.model_providers)) h.model_providers.forEach(add);
    if (h && Array.isArray(h.models)) h.models.forEach(function (m) { if (m && m.provider) add(m.provider); });
    return out;
  }

  function effortOptions(harnessName, model, provider, current) {
    if (isHarnessDisabled(harnessName)) return current ? [{ id: String(current), tag: "" }] : [];
    var h = harnessEntry(harnessName);
    var werk = String(harnessName || "").trim().toLowerCase() === "werk";
    var picked = werk ? modelSelection(String(model || ""), provider) : { model: model || "", provider: provider || "" };
    var entry = h && Array.isArray(h.models) && h.models.find(function (m) {
      return m && m.id === picked.model && (m.provider || (werk ? "openrouter" : "")) === (picked.provider || (werk ? "openrouter" : ""));
    });
    var efforts = entry && Array.isArray(entry.efforts) && entry.efforts.length ? entry.efforts : h && h.efforts;
    var ids = [""];
    (Array.isArray(efforts) ? efforts : []).forEach(function (e) {
      if (e && ids.indexOf(String(e)) < 0) ids.push(String(e));
    });
    if (current && ids.indexOf(current) < 0) ids.push(current);
    return ids.map(function (id) { return { id: id, tag: id ? "" : "—" }; });
  }

  function fuzzyScore(id, qq) {
    if (!qq) return 0;
    var s = String(id).toLowerCase();
    var qs = String(qq).toLowerCase().replace(/\s+/g, "");
    if (!qs) return 0;
    var at = -1, score = 0, run = 0;
    for (var i = 0; i < qs.length; i++) {
      var j = s.indexOf(qs[i], at + 1);
      if (j < 0) return -1;
      run = j === at + 1 ? run + 1 : 0;
      score += 1 + run * 2 + (j === 0 || /[^a-z0-9]/.test(s[j - 1]) ? 3 : 0);
      at = j;
    }
    return score - s.length / 100;
  }

  function filterOptions(options, query) {
    var q = String(query || "").trim();
    if (!q) return options.slice();
    return options
      .map(function (opt, idx) { return { opt: opt, idx: idx, score: fuzzyScore(opt.id, q) }; })
      .filter(function (item) { return item.score >= 0; })
      .sort(function (a, b) { return b.score - a.score || a.idx - b.idx; })
      .map(function (item) { return item.opt; });
  }

  // Settings' capturing Escape handlers close the innermost layer before
  // keydown reaches the trigger. Only the open picker owns a catalog hook.
  function attachModel(input, wrap, btn, opts, translate) {
    var unsubscribe;
    var picker = window.WsModelPicker.attach(input, {
      anchor: wrap, toggle: btn, tr: translate, minWidth: opts.popupMinWidth,
      label: input.getAttribute("aria-label") || opts.label || translate("js.settings.tier.model"),
      choices: function () {
        return modelChoices(opts.modelHarness(), opts.modelProvider && opts.modelProvider());
      },
      onOpen: function () {
        if (activeClose) activeClose();
        activeClose = picker.close;
        unsubscribe = subscribe(picker.refresh, function () { return !wrap.isConnected; });
        loadChoices();
      },
      onClose: function () {
        if (activeClose === picker.close) activeClose = null;
        unsubscribe();
      },
      onPick: function () {
        input.dispatchEvent(new Event("input", { bubbles: true }));
        input.dispatchEvent(new Event("change", { bubbles: true }));
      }
    });
    return { node: wrap, input: input, button: btn, open: picker.open, close: picker.close,
      refresh: picker.refresh, dispose: picker.dispose };
  }

  function attach(input, opts) {
    opts = opts || {};
    var doc = input.ownerDocument || document;
    var win = doc.defaultView || (typeof window !== "undefined" ? window : null);
    var translate = opts.tr || tr;
    var wrap = doc.createElement("div");
    wrap.className = "scb";
    if (input.parentNode) input.parentNode.insertBefore(wrap, input);
    input.classList.add("scb-inp");

    var btn = doc.createElement("button");
    btn.type = "button";
    btn.className = "scb-btn";
    btn.tabIndex = -1;
    btn.disabled = !!(input.disabled || input.readOnly);
    btn.setAttribute("aria-label", translate("js.settings.combo.toggle"));
    btn.title = translate("js.settings.combo.toggle");
    var chev = doc.createElement("span");
    chev.className = "scb-chev";
    chev.setAttribute("aria-hidden", "true");
    chev.textContent = "▾";
    btn.appendChild(chev);
    wrap.appendChild(input);
    // A source build may omit the picker. Keep native input/change and the
    // control lifecycle used by tier rows and bundle editors, without a toggle.
    if (opts.modelHarness && !window.WsModelPicker) {
      btn.disabled = true;
      function noop() {}
      return { node: wrap, input: input, button: btn, open: noop, close: function () { return false; },
        refresh: noop, dispose: noop };
    }
    wrap.appendChild(btn);

    if (opts.modelHarness) return attachModel(input, wrap, btn, opts, translate);

    var listId = "ws-scb-list-" + (++seq);
    input.setAttribute("role", "combobox");
    input.setAttribute("aria-autocomplete", "list");
    input.setAttribute("aria-expanded", "false");
    input.setAttribute("aria-controls", listId);
    input.autocomplete = "off";
    input.spellcheck = false;
    btn.setAttribute("aria-expanded", "false");
    btn.setAttribute("aria-controls", listId);
    var popup = doc.createElement("ul");
    popup.id = listId;
    popup.className = "scb-pop";
    popup.setAttribute("role", "listbox");
    var lbl = input.getAttribute("aria-label") || opts.label || "";
    if (lbl) popup.setAttribute("aria-label", lbl);
    popup.hidden = true;

    var isOpen = false;
    var showAll = false;
    var activeIndex = -1;
    var renderedItems = [];
    var suppressFocusOpen = false;
    var suppressInputOpen = false;
    var pendingOpen = null;
    var listenersAttached = false;
    var boundDialog = null;

    function isDisabled() {
      return !!(input.disabled || input.readOnly);
    }

    function syncAria() {
      var expanded = isOpen ? "true" : "false";
      input.setAttribute("aria-expanded", expanded);
      btn.setAttribute("aria-expanded", expanded);
      btn.disabled = isDisabled();
      if (isOpen && activeIndex >= 0 && renderedItems[activeIndex]) {
        input.setAttribute("aria-activedescendant", listId + "-opt-" + activeIndex);
      } else {
        input.removeAttribute("aria-activedescendant");
      }
    }

    function positionPopup() {
      if (!isOpen || !wrap.isConnected || isDisabled()) {
        if (isOpen) close();
        return;
      }
      var rect = wrap.getBoundingClientRect();
      var vw = (win && win.innerWidth) || doc.documentElement.clientWidth || 1024;
      var vh = (win && win.innerHeight) || doc.documentElement.clientHeight || 768;
      if ((rect.width === 0 && rect.height === 0) || rect.bottom < 0 || rect.top > vh) {
        close();
        return;
      }
      var minW = Number(opts.popupMinWidth);
      if (!(minW > 0)) minW = 176;
      var width = Math.min(Math.max(rect.width, minW), Math.max(176, vw - 16));
      var left = Math.max(8, Math.min(rect.left, vw - width - 8));
      var gap = 4;
      var spaceBelow = vh - rect.bottom - gap - 8;
      var spaceAbove = rect.top - gap - 8;
      var maxH = 240;
      if (spaceBelow >= 130 || spaceBelow >= spaceAbove) {
        popup.style.top = Math.round(rect.bottom + gap) + "px";
        popup.style.bottom = "auto";
        popup.style.maxHeight = Math.max(80, Math.min(maxH, Math.floor(spaceBelow))) + "px";
      } else {
        popup.style.top = "auto";
        popup.style.bottom = Math.round(vh - rect.top + gap) + "px";
        popup.style.maxHeight = Math.max(80, Math.min(maxH, Math.floor(spaceAbove))) + "px";
      }
      popup.style.left = Math.round(left) + "px";
      popup.style.width = Math.round(width) + "px";
    }

    function onDocPointerDown(e) {
      if (!wrap.isConnected) { close(); return; }
      if (!wrap.contains(e.target) && !popup.contains(e.target)) close();
    }

    function onWinResize() {
      positionPopup();
    }

    function onWinScroll(e) {
      if (e.target === popup || (popup.contains && popup.contains(e.target))) return;
      positionPopup();
    }

    function onDialogClose() {
      close();
    }

    function attachListeners() {
      if (listenersAttached) return;
      listenersAttached = true;
      doc.addEventListener("pointerdown", onDocPointerDown, true);
      if (win) {
        win.addEventListener("resize", onWinResize);
        win.addEventListener("scroll", onWinScroll, true);
      }
      boundDialog = input.closest ? input.closest("dialog") : null;
      if (boundDialog) boundDialog.addEventListener("close", onDialogClose);
    }

    function detachListeners() {
      if (!listenersAttached) return;
      listenersAttached = false;
      doc.removeEventListener("pointerdown", onDocPointerDown, true);
      if (win) {
        win.removeEventListener("resize", onWinResize);
        win.removeEventListener("scroll", onWinScroll, true);
      }
      if (boundDialog) {
        boundDialog.removeEventListener("close", onDialogClose);
        boundDialog = null;
      }
    }

    function close() {
      pendingOpen = null;
      if (activeClose === close) activeClose = null;
      popup.hidden = true;
      if (popup.parentNode) popup.parentNode.removeChild(popup);
      isOpen = false;
      showAll = false;
      activeIndex = -1;
      renderedItems = [];
      syncAria();
      detachListeners();
    }

    function setActive(index) {
      activeIndex = index;
      var children = popup.children;
      for (var i = 0; i < children.length; i++) {
        children[i].classList.toggle("is-active", i === activeIndex);
      }
      syncAria();
      if (activeIndex >= 0 && children[activeIndex] && children[activeIndex].scrollIntoView) {
        children[activeIndex].scrollIntoView({ block: "nearest" });
      }
    }

    function renderList() {
      if (isDisabled() || !wrap.isConnected) {
        close();
        return;
      }
      var all = (opts.getOptions && opts.getOptions()) || [];
      var items = showAll ? all.slice() : filterOptions(all, input.value);
      renderedItems = items;
      if (!items.length) {
        var keepPending = pendingOpen;
        close();
        pendingOpen = keepPending;
        return;
      }
      if (activeIndex >= items.length) activeIndex = items.length - 1;
      if (activeClose && activeClose !== close) activeClose();
      activeClose = close;

      popup.replaceChildren();
      var selectedEl = null;
      items.forEach(function (opt, idx) {
        var li = doc.createElement("li");
        li.id = listId + "-opt-" + idx;
        li.className = "scb-opt" + (idx === activeIndex ? " is-active" : "") + (opt.unavailable ? " is-unavail" : "") + (opt.disabled ? " is-disabled" : "");
        li.setAttribute("role", "option");
        if (opt.disabled) { li.disabled = true; li.setAttribute("aria-disabled", "true"); }
        var isSel = opt.id === input.value;
        li.setAttribute("aria-selected", String(isSel));
        li.dataset.value = opt.id;
        // opt.badge {harness, bundle, text, color, title}: a canonical span.hb
        // for the row; a custom bundle badge paints it, data-h stays the harness.
        if (opt.badge) {
          var hb = doc.createElement("span");
          hb.className = "hb sm";
          hb.setAttribute("data-h", String(opt.badge.harness || ""));
          hb.setAttribute("title", String(opt.badge.title || opt.badge.harness || ""));
          if (window.WsBundleBadge && (opt.badge.text || opt.badge.color)) {
            window.WsBundleBadge.apply(hb, { slug: String(opt.badge.bundle || ""), text: opt.badge.text, color: opt.badge.color, harness: String(opt.badge.harness || ""), title: opt.badge.title });
          }
          li.appendChild(hb);
        }
        var idSpan = doc.createElement("span");
        idSpan.className = "scb-opt-id";
        idSpan.textContent = opt.id;
        li.appendChild(idSpan);
        if (opt.tag) {
          var mTag = doc.createElement("span");
          mTag.className = "scb-opt-tag muted";
          mTag.textContent = opt.tag;
          li.appendChild(mTag);
        }
        if (isSel) selectedEl = li;
        popup.appendChild(li);
      });

      var mount = (input.closest && input.closest("dialog")) || doc.body;
      if (popup.parentNode !== mount) mount.appendChild(popup);
      popup.hidden = false;
      isOpen = true;
      syncAria();
      attachListeners();
      positionPopup();
      if (activeIndex >= 0 && popup.children[activeIndex] && popup.children[activeIndex].scrollIntoView) {
        popup.children[activeIndex].scrollIntoView({ block: "nearest" });
      } else if (showAll && selectedEl && selectedEl.scrollIntoView) {
        selectedEl.scrollIntoView({ block: "nearest" });
      }
    }

    function onChoicesArrived() {
      if (!wrap.isConnected || isDisabled()) return;
      if (isOpen || pendingOpen) {
        var wantAll = isOpen ? showAll : pendingOpen === "all";
        if (isOpen || doc.activeElement === input || wantAll) {
          showAll = wantAll;
          renderList();
        }
      }
    }

    // A retried choices answer (a picker's model list that was still being
    // fetched) re-renders this picker if it is open, without a keystroke.
    var seen = false;
    var unsubscribeHook = subscribe(onChoicesArrived, function () {
      // Not gone before it was ever attached: the page builds its pickers
      // before it inserts them.
      if (wrap.isConnected) seen = true;
      return seen && !wrap.isConnected;
    });

    // dispose drops the refresh hook and closes the popup; safe to call twice.
    function dispose() {
      unsubscribeHook();
      close();
    }

    function open(unfiltered) {
      if (isDisabled()) return;
      // Expire before deciding whether the opening control needs a callback.
      expireChoices();
      pendingOpen = unfiltered ? "all" : "filter";
      showAll = !!unfiltered;
      activeIndex = -1;
      loadChoices();
      renderList();
    }

    function selectOption(opt) {
      if (opt && opt.disabled) return;
      pendingOpen = null;
      suppressInputOpen = true;
      input.value = opt.id;
      close();
      input.dispatchEvent(new Event("input", { bubbles: true }));
      input.dispatchEvent(new Event("change", { bubbles: true }));
      suppressInputOpen = false;
    }

    input.addEventListener("focus", function () {
      if (suppressFocusOpen || isDisabled()) return;
      open(false);
    });

    input.addEventListener("click", function () {
      if (!isOpen && !isDisabled()) open(false);
    });

    input.addEventListener("input", function () {
      if (suppressInputOpen || isDisabled()) return;
      open(false);
    });

    input.addEventListener("keydown", function (e) {
      if (e.isComposing || isDisabled()) return;
      if (e.key === "ArrowDown") {
        e.preventDefault();
        if (!isOpen) {
          open(false);
          if (!isOpen) open(true);
          if (isOpen && renderedItems.length) setActive(0);
        } else if (renderedItems.length) {
          setActive(activeIndex < 0 ? 0 : (activeIndex + 1) % renderedItems.length);
        }
      } else if (e.key === "ArrowUp") {
        if (!isOpen) return;
        e.preventDefault();
        if (renderedItems.length) {
          setActive(activeIndex <= 0 ? renderedItems.length - 1 : activeIndex - 1);
        }
      } else if (e.key === "Enter") {
        if (!isOpen) return;
        if (activeIndex >= 0 && renderedItems[activeIndex]) {
          var chosen = renderedItems[activeIndex];
          if (chosen.disabled) return;
          e.preventDefault();
          selectOption(chosen);
        } else {
          close();
        }
      } else if (e.key === "Escape") {
        pendingOpen = null;
        if (isOpen) {
          e.preventDefault();
          e.stopPropagation();
          close();
        }
      }
    });

    input.addEventListener("blur", function (e) {
      if (e.relatedTarget && (popup.contains(e.relatedTarget) || e.relatedTarget === btn)) return;
      close();
    });

    btn.addEventListener("mousedown", function (e) {
      e.preventDefault();
    });

    btn.addEventListener("click", function (e) {
      e.preventDefault();
      e.stopPropagation();
      if (isDisabled()) return;
      if (isOpen) {
        close();
        return;
      }
      suppressFocusOpen = true;
      try { input.focus({ preventScroll: true }); } catch (_) {}
      suppressFocusOpen = false;
      open(true);
    });

    popup.addEventListener("mousedown", function (e) {
      e.preventDefault();
    });

    popup.addEventListener("click", function (e) {
      var optEl = e.target && e.target.closest ? e.target.closest("li.scb-opt") : null;
      if (!optEl || optEl.getAttribute("aria-disabled") === "true" || optEl.disabled) return;
      e.preventDefault();
      e.stopPropagation();
      selectOption({ id: optEl.dataset.value });
    });

    return {
      node: wrap,
      input: input,
      button: btn,
      popup: popup,
      open: open,
      close: close,
      dispose: dispose,
      refresh: function () {
        btn.disabled = isDisabled();
        if (isDisabled()) {
          close();
        } else if (isOpen) {
          renderList();
        }
      }
    };
  }

  return {
    closeActive: function () {
      if (!activeClose) return false;
      activeClose();
      return true;
    },
    attach: attach,
    loadChoices: loadChoices,
    invalidateChoices: invalidateChoices,
    reloadChoices: reloadChoices,
    reloadModels: reloadModels,
    modelReloadState: modelReloadState,
    onModelReload: onModelReload,
    subscribe: subscribe,
    liveHookCount: liveHookCount,
    backendOptions: backendOptions,
    modelOptions: modelOptions,
    providerOptions: providerOptions,
    modelKey: modelKey,
    modelSelection: modelSelection,
    effortOptions: effortOptions,
    filterOptions: filterOptions,
    disabledHarnesses: function () { return disabledHarnesses.slice(); },
    isHarnessDisabled: isHarnessDisabled,
    setDisabledHarnesses: function (names) {
      var changed = applyDisabledHarnesses(names);
      if (changed) {
        if (choicesPromise && !choicesData) invalidateChoices();
        if (choicesData) {
          choicesData.disabled_harnesses = disabledHarnesses.slice();
          var listed = Array.isArray(choicesData.all_harnesses) ? choicesData.all_harnesses : null;
          if (listed) choicesData.harnesses = listed.filter(function (h) { return h && !isHarnessDisabled(h.harness); });
        }
        notifyRefreshHooks();
      }
      return disabledHarnesses.slice();
    },
    _resetForTest: function () {
      invalidateChoices();
      refreshHooks = [];
      modelReload = { state: "", pending: null, listeners: [] };
      if (activeClose) activeClose();
    }
  };
})();
if (typeof window !== "undefined") {
  window.WsSettingsCombobox = WsSettingsCombobox;
  (function () {
    var eventDoc = null;
    try {
      if (window.parent && window.parent !== window && window.parent.document) {
        eventDoc = window.parent.document;
      }
    } catch (_) {}
    if (!eventDoc && typeof document !== "undefined") eventDoc = document;
    if (!eventDoc || typeof eventDoc.addEventListener !== "function") return;
    function onAccountChanged(event) {
      var detail = event && event.detail;
      if (detail && Array.isArray(detail.disabled_harnesses)) {
        WsSettingsCombobox.setDisabledHarnesses(detail.disabled_harnesses);
      }
      WsSettingsCombobox.reloadChoices();
    }
    eventDoc.addEventListener("ws-account-changed", onAccountChanged);
    if (typeof window.addEventListener === "function") {
      window.addEventListener("pagehide", function () {
        if (typeof eventDoc.removeEventListener === "function") {
          eventDoc.removeEventListener("ws-account-changed", onAccountChanged);
        }
      });
    }
  })();
}
