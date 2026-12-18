  // --- new-session modal controls: combobox, named-tier pill, effort knob ---
  // Named-tier text filters the list. Blur restores the picked value.
  function nsCombo(root, o) {
    var inBox = root.appendChild(mk("div", "ns-cb-in"));
    if (o.prefix) inBox.appendChild(mk("span", "ns-tl", o.prefix));
    var input = inBox.appendChild(mk("input"));
    input.type = "text";
    input.autocomplete = "off";
    input.spellcheck = false;
    input.setAttribute("role", "combobox");
    input.setAttribute("aria-autocomplete", "list");
    input.setAttribute("aria-expanded", "false");
    if (o.ariaLabel) input.setAttribute("aria-label", o.ariaLabel);
    if (o.placeholder) input.placeholder = o.placeholder;
    if (o.inputAttr) input.setAttribute(o.inputAttr[0], o.inputAttr[1]);
    var tg = inBox.appendChild(rpBtn("ns-cb-tg", "▾"));
    tg.tabIndex = -1;
    tg.setAttribute("aria-hidden", "true");
    var ul = root.appendChild(mk("ul", "ns-cb-list"));
    ul.id = rpId();
    ul.setAttribute("role", "listbox");
    ul.hidden = true;
    input.setAttribute("aria-controls", ul.id);
    var open = false, filtering = false, hi = -1, items = [], listSig = "";
    function focused() {
      var d = typeof document !== "undefined" ? document : (typeof doc !== "undefined" ? doc : null);
      return !!(d && d.activeElement === input);
    }
    function renderList(force) {
      var q = filtering ? input.value.trim().toLowerCase() : "";
      var all = o.items();
      items = all.filter(function (it) {
        return !q || (it.val + " " + it.label + " " + (it.sub || "")).toLowerCase().indexOf(q) >= 0;
      });
      var cur = o.current();
      var sig = JSON.stringify([q, cur, hi, items.map(function (it) { return [it.val, it.label, it.sub || "", !!it.disabled, it.title || "", it.badge || null]; })]);
      if (!force && sig === listSig) return;
      listSig = sig;
      ul.textContent = "";
      if (!items.length) {
        var none = ul.appendChild(mk("li", "none", wsT("js.lead.ns.nomatch")));
        none.setAttribute("aria-disabled", "true");
        return;
      }
      items.forEach(function (it, i) {
        var cls = [i === hi ? "hi" : "", it.disabled ? "dis" : ""].filter(Boolean).join(" ");
        var li = ul.appendChild(mk("li", cls));
        li.setAttribute("role", "option");
        li.setAttribute("data-val", it.val);
        li.setAttribute("aria-selected", String(it.val === cur));
        if (it.disabled) li.setAttribute("aria-disabled", "true");
        if (it.title) li.title = it.title;
        // A custom Global bundle badge or explicit native harness override: canonical span.hb, data-h the actual harness.
        if (it.badge && window.WsBundleBadge) {
          var hb = li.appendChild(mk("span", "hb sm"));
          hb.setAttribute("data-h", it.badge.harness || "");
          if (it.badge.native) {
            if (window.WsBundleBadge.clear) window.WsBundleBadge.clear(hb);
            if (it.badge.title) hb.setAttribute("title", it.badge.title);
          } else {
            window.WsBundleBadge.apply(hb, it.badge);
          }
        }
        li.appendChild(it.manual ? mk("i", null, it.label) : mk("span", null, it.label));
        if (it.sub) li.appendChild(mk("small", null, it.sub));
        li.addEventListener("mousedown", function (e) {
          if (e && e.preventDefault) e.preventDefault();
          if (!it.disabled) choose(it);
        });
      });
    }
    function placeList() {
      if (!ul.classList || !inBox.getBoundingClientRect) return;
      var modal = root.closest && root.closest(".ns-modal");
      if (!modal || !modal.getBoundingClientRect) { ul.classList.remove("ns-cb-up"); return; }
      var ir = inBox.getBoundingClientRect(), mr = modal.getBoundingClientRect();
      var below = mr.bottom - ir.bottom, above = ir.top - mr.top;
      ul.classList.toggle("ns-cb-up", below < 150 && above > below);
    }
    function show(v) {
      if (v && input.disabled) v = false;
      open = !!v;
      ul.hidden = !open;
      input.setAttribute("aria-expanded", String(open));
      if (open) { renderList(false); placeList(); }
    }
    function choose(it) {
      show(false);
      filtering = false;
      hi = -1;
      o.pick(it);
      C.sync(true);
      if (input.blur) input.blur();
    }
    function step(d) {
      if (!items.length) return;
      var n = items.length, next = hi;
      for (var k = 0; k < n; k++) {
        next = next < 0 ? (d > 0 ? 0 : n - 1) : (next + d + n) % n;
        if (!items[next].disabled) { hi = next; break; }
      }
      renderList(true);
      var h = ul.querySelector && ul.querySelector(".hi");
      if (h && h.scrollIntoView) h.scrollIntoView({ block: "nearest" });
    }
    input.addEventListener("focus", function () {
      if (input.disabled) return;
      filtering = false;
      hi = -1;
      if (input.select) input.select();
      show(true);
    });
    input.addEventListener("blur", function () {
      show(false);
      filtering = false;
      hi = -1;
      if (o.onBlur) o.onBlur(input.value);
      C.sync(true);
    });
    input.addEventListener("input", function () {
      filtering = true;
      hi = -1;
      show(true);
    });
    input.addEventListener("keydown", function (e) {
      if (e.isComposing) return;
      if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        e.preventDefault();
        if (!open) show(true);
        step(e.key === "ArrowDown" ? 1 : -1);
      } else if (e.key === "Enter") {
        e.preventDefault();
        if (open && hi >= 0 && items[hi] && !items[hi].disabled) choose(items[hi]);
        else { show(false); if (input.blur) input.blur(); }
      } else if (e.key === "Escape") {
        if (open) {
          e.preventDefault();
          if (e.stopPropagation) e.stopPropagation();
          show(false);
        }
      }
    });
    tg.addEventListener("mousedown", function (e) {
      if (e && e.preventDefault) e.preventDefault();
      if (input.disabled) return;
      if (open) show(false);
      else if (input.focus) input.focus();
    });
    var C = {
      input: input,
      list: ul,
      inBox: inBox,
      isOpen: function () { return open; },
      close: function () {
        if (!open) return false;
        show(false);
        return true;
      },
      setDisabled: function (dis) {
        var off = !!dis;
        input.disabled = tg.disabled = off;
        if (inBox.toggleAttribute) inBox.toggleAttribute("data-off", off);
        else if (off) inBox.setAttribute("data-off", "");
        else if (inBox.removeAttribute) inBox.removeAttribute("data-off");
        if (off && open) show(false);
      },
      sync: function (force) {
        if (force || !focused()) {
          var v = o.display ? o.display(o.current()) : o.current();
          if (input.value !== v) input.value = v;
        }
        renderList(false);
      }
    };
    return C;
  }

  // --- named-tier picker (new-session modal header pill) -------------------
  // Inline searchable combobox for agent.tier_routing named bundles from
  // /support/choices (supChoices.tiers). Picking one calls fill(tier),
  // which fills harness, model, and effort; launch sends those concrete fields,
  // and permission + plugin isolation stay the user's own. manual() returns to
  // manual selection when the user edits any of the three fields.
  function leadTierPicker(box, usable, fill) {
    var T = { name: "", busy: false, note: "" };
    function isPinToken(name) {
      var pins = typeof window !== "undefined" ? window.WsTierPins : null;
      return !!(pins && typeof pins.isPinToken === "function" && pins.isPinToken(name));
    }
    function tierDisabled(harness) {
      if (typeof wsDisabledHarness === "function" && wsDisabledHarness(harness)) return true;
      var list = typeof supChoices !== "undefined" && supChoices && Array.isArray(supChoices.disabled_harnesses) ? supChoices.disabled_harnesses : [];
      var key = String(harness == null ? "" : harness).trim().toLowerCase();
      if (key === "pi") key = "werk";
      return !!key && list.some(function (item) { return String(item == null ? "" : item).trim().toLowerCase() === key; });
    }
    function tiers() {
      var list = supChoices && Array.isArray(supChoices.tiers) ? supChoices.tiers : [];
      return list.filter(function (t) { return !isPinToken(t && t.name) && !tierDisabled(t && t.harness); });
    }
    function find(name) { return tiers().filter(function (t) { return t.name === name; })[0]; }
    function shown(t) { return [t.harness, t.provider, t.model, t.effort].filter(Boolean).join(" · "); }
    function why(t) { return t.error || (usable(t) ? "" : wsT("js.lead.tier.off", t.harness || "")); }
    // Custom Global bundle badges and per-tier overrides come from the existing
    // tier-routing GET, read once per modal open (reset) and only while tiers are listed.
    var BG = { gen: 0, at: -1, map: null, tiers: null };
    function badgeOf(t) {
      var B = window.WsBundleBadge;
      if (!B || (!BG.map && !BG.tiers)) return null;
      var slug = t.bundle || t.name;
      var size = typeof t.tier_bundle_tier === "string" ? t.tier_bundle_tier : "";
      var harness = t.harness || "";
      var b = B.resolveTier ? B.resolveTier(BG.map, BG.tiers, slug, size, harness) : B.resolve(BG.map, slug);
      if (b) {
        var opts = { slug: slug, text: b.text, color: b.color, harness: harness, title: wsT("js.hb.bundle.title", slug, harness) };
        if (size) opts.tier = size;
        return opts;
      }
      if (B.isHarness && B.isHarness(BG.tiers, slug, size, harness)) {
        return { native: true, harness: harness, title: harness };
      }
      return null;
    }
    function loadBadges() {
      if (BG.at === BG.gen || !window.WsBundleBadge || typeof fetch !== "function") return;
      var gen = BG.at = BG.gen;
      try {
        fetch("/api/config/tier-routing?scope=global", { credentials: "same-origin", cache: "no-store" })
          .then(function (r) { return r && r.ok ? r.json() : null; })
          .then(function (v) {
            if (gen !== BG.gen || !v) return;
            var B = window.WsBundleBadge;
            BG.map = B.read(v.badges);
            BG.tiers = B.readTiers ? B.readTiers(v.tier_badges) : {};
            combo.sync(false);
          })
          .catch(function () { /* badges stay default */ });
      } catch (_) { /* badges stay default */ }
    }
    var combo = nsCombo(box, {
      prefix: wsT("js.lead.ns.tier.short"),
      ariaLabel: wsT("js.lead.tier"),
      placeholder: wsT("js.lead.tier.manual"),
      inputAttr: ["data-tier-picker", "1"],
      items: function () {
        var a = [{ val: "", label: wsT("js.lead.tier.manual"), manual: true }];
        tiers().forEach(function (t) {
          var reason = why(t);
          a.push({ val: t.name, label: t.name, sub: reason || shown(t), disabled: !!reason, title: reason || t.trace || "", badge: badgeOf(t) });
        });
        return a;
      },
      current: function () { return T.name; },
      pick: function (it) { T.pick(it.val); },
      onBlur: function () { T.draw(); }
    });
    T.input = combo.input;
    T.list = combo.list;
    T.close = combo.close;
    T.pick = function (name) {
      var t = name && find(name);
      if (!t || why(t)) { T.name = ""; T.draw(); return; }
      T.name = t.name;
      fill(t);
      T.draw();
    };
    T.draw = function () {
      var list = tiers();
      var cur = T.name && find(T.name);
      if (!cur || why(cur)) T.name = "";
      cur = T.name && find(T.name);
      box.hidden = !list.length;
      if (list.length) loadBadges();
      combo.setDisabled(T.busy || !list.length);
      if (combo.input.classList) combo.input.classList.toggle("set", !!T.name);
      T.note = cur ? wsT("js.lead.tier.picked", cur.name, shown(cur)) : wsT("js.lead.tier.hint");
      box.title = T.note;
      combo.sync(false);
    };
    T.manual = function () {
      if (!T.name) return;
      T.name = "";
      T.draw();
    };
    T.reset = function () { T.name = ""; BG.gen++; BG.map = null; BG.tiers = null; T.draw(); };
    T.current = function () {
      var t = T.name && find(T.name);
      return t && !why(t) ? t : null;
    };
    if (typeof doc !== "undefined" && doc && typeof doc.addEventListener === "function") {
      doc.addEventListener("ws-account-changed", function () { T.draw(); });
    }
    return T;
  }

  // --- horizontal effort knob (new-session modal) --------------------------
  // Reuses tracker chat's .lmenu-knob/.ktrack/.kdot/.kthumb + lmenuEffort pointer
  // capture and snap-to-nearest mechanics, plus Arrow/Home/End keyboard steps.
  function nsEffortKnob(el, onPick, onPreview) {
    el.setAttribute("role", "slider");
    el.setAttribute("data-effort-knob", "1");
    el.setAttribute("aria-label", wsT("js.sup.effort"));
    var track = el.appendChild(mk("div", "ktrack"));
    var K = { levels: [], value: "", disabled: false };
    var drag = null;
    function pct(i, n) { return n < 2 ? 50 : i / (n - 1) * 100; }
    function idxAt(x) {
      var r = track.getBoundingClientRect ? track.getBoundingClientRect() : { left: 0, width: 100 };
      return Math.round(Math.max(0, Math.min(1, (x - r.left) / (r.width || 1))) * (K.levels.length - 1));
    }
    function render(pv) {
      var lv = K.levels, off = K.disabled || !lv.length;
      var at = pv != null ? pv : lv.indexOf(K.value);
      if (el.toggleAttribute) el.toggleAttribute("data-off", off);
      else if (off) el.setAttribute("data-off", "");
      else if (el.removeAttribute) el.removeAttribute("data-off");
      el.setAttribute("aria-disabled", String(off));
      el.tabIndex = off ? -1 : 0;
      el.setAttribute("aria-valuemin", "0");
      el.setAttribute("aria-valuemax", String(Math.max(0, lv.length - 1)));
      el.setAttribute("aria-valuenow", String(Math.max(at, 0)));
      el.setAttribute("aria-valuetext", at >= 0 && lv[at] ? lv[at] : wsT("js.sup.default"));
      el.title = off ? "" : wsT("js.lead.ns.effort.tip", lv.join(" · "));
      track.textContent = "";
      if (!off) {
        lv.forEach(function (l, i) {
          var d = track.appendChild(mk("span", "kdot" + (i === at ? " on" : "")));
          if (d.style) d.style.left = pct(i, lv.length) + "%";
          d.setAttribute("data-effort", l);
          d.title = l;
        });
        if (at >= 0) {
          var th = track.appendChild(mk("span", "kthumb"));
          if (th.style) th.style.left = pct(at, lv.length) + "%";
        }
      }
      if (onPreview) onPreview(off ? "" : (at >= 0 && lv[at] ? lv[at] : ""), off);
    }
    function choose(i) {
      if (i < 0 || i >= K.levels.length) return;
      var v = K.levels[i];
      K.value = v;
      render();
      onPick(v);
    }
    el.addEventListener("pointerdown", function (e) {
      if ((e && e.button) || K.disabled || !K.levels.length) return;
      drag = { i: idxAt(e.clientX) };
      if (el.setPointerCapture && e.pointerId != null) { try { el.setPointerCapture(e.pointerId); } catch (_) {} }
      render(drag.i);
      if (e.preventDefault) e.preventDefault();
      if (el.focus) el.focus({ preventScroll: true });
    });
    el.addEventListener("pointermove", function (e) {
      if (!drag) return;
      var i = idxAt(e.clientX);
      if (i !== drag.i) { drag.i = i; render(i); }
    });
    el.addEventListener("pointerup", function () {
      if (!drag) return;
      var i = drag.i;
      drag = null;
      choose(i);
    });
    el.addEventListener("pointercancel", function () {
      if (!drag) return;
      drag = null;
      render();
    });
    el.addEventListener("keydown", function (e) {
      if (K.disabled || !K.levels.length) return;
      var n = K.levels.length, cur = K.levels.indexOf(K.value), i = cur;
      if (e.key === "ArrowRight" || e.key === "ArrowUp") i = cur < 0 ? 0 : Math.min(n - 1, cur + 1);
      else if (e.key === "ArrowLeft" || e.key === "ArrowDown") i = cur < 0 ? 0 : Math.max(0, cur - 1);
      else if (e.key === "Home") i = 0;
      else if (e.key === "End") i = n - 1;
      else if (e.key === "Backspace" || e.key === "Delete") {
        e.preventDefault();
        if (K.value) { K.value = ""; render(); onPick(""); }
        return;
      } else return;
      e.preventDefault();
      if (i !== cur) choose(i);
    });
    K.set = function (levels, value, disabled) {
      var list = (levels || []).slice();
      if (value && list.indexOf(value) < 0) list.push(value);
      K.levels = list;
      K.value = value || "";
      K.disabled = !!disabled || !list.length;
      if (drag && K.disabled) drag = null;
      render();
    };
    return K;
  }

  // Keep rail.js's shared leadBody contract while adding named-tier provenance.
  // The new-session form passes the selected resolution as an internal field;
  // only an exact harness/provider/model/effort match earns tier_bundle (and
  // optional tier_bundle_tier alongside a bare bundle slug).
  (function installTierBundleLeadBody() {
    if (typeof WsRail === "undefined" || typeof WsRail.leadBody !== "function") return;
    var base = WsRail.leadBody;
    if (base.__tierBundleProvenance) return;
    function matches(f, tier) {
      return !!tier && typeof tier === "object" &&
        String(tier.harness || "") === String(f.harness || "") &&
        String(tier.provider || "") === String(f.provider || "") &&
        String(tier.model || "") === String(f.model || "") &&
        String(tier.effort || "") === String(f.effort || "");
    }
    function leadBody(root, f) {
      var body = base(root, f), tier = f && f.tier_resolution;
      if (f && typeof f.tier_bundle === "string" && f.tier_bundle && matches(f, tier)) {
        body.tier_bundle = f.tier_bundle;
        var tierSize = typeof tier.tier_bundle_tier === "string" ? tier.tier_bundle_tier.trim() : "";
        var formTier = typeof f.tier_bundle_tier === "string" ? f.tier_bundle_tier.trim() : "";
        if (tierSize && f.tier_bundle.indexOf(":") < 0 && (!formTier || formTier === tierSize)) {
          body.tier_bundle_tier = tierSize;
        }
      }
      return body;
    }
    leadBody.__tierBundleProvenance = true;
    leadBody.base = base;
    WsRail.leadBody = leadBody;
  })();
