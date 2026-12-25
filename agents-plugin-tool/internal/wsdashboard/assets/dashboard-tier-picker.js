  // --- new-session modal controls: combobox, named-tier pill, effort jog ---
  // Named-tier text filters the list. Blur restores the picked value.
  // Items may carry a group key: o.groups maps it to a header label, and a
  // header (with the group's match count) precedes the first shown item of
  // each group, so a group the filter empties shows no header.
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
        return !q || (it.val + " " + it.label + " " + (it.sub || "") + " " + (it.search || "")).toLowerCase().indexOf(q) >= 0;
      });
      var cur = o.current();
      var sig = JSON.stringify([q, cur, hi, items.map(function (it) { return [it.val, it.label, it.sub || "", !!it.disabled, it.title || "", it.badge || null, it.group || ""]; })]);
      if (!force && sig === listSig) return;
      listSig = sig;
      ul.textContent = "";
      if (!items.length) {
        var none = ul.appendChild(mk("li", "none", wsT("js.lead.ns.nomatch")));
        none.setAttribute("aria-disabled", "true");
        return;
      }
      var groups = o.groups || null, lastGroup = "", headId = "";
      items.forEach(function (it, i) {
        var g = groups && it.group && groups[it.group] ? it.group : "";
        if (g && g !== lastGroup) {
          var n = items.filter(function (x) { return x.group === g; }).length;
          var hd = ul.appendChild(mk("li", "ns-cb-grp"));
          hd.id = headId = rpId();
          hd.setAttribute("role", "presentation");
          hd.setAttribute("data-tier-group", g);
          hd.appendChild(mk("span", null, groups[g]));
          hd.appendChild(mk("span", "ns-cb-grp-n", String(n)));
        }
        if (!g) headId = "";
        lastGroup = g;
        var cls = [i === hi ? "hi" : "", it.disabled ? "dis" : ""].filter(Boolean).join(" ");
        var li = ul.appendChild(mk("li", cls));
        li.setAttribute("role", "option");
        if (g) li.setAttribute("data-tier-group", g);
        if (headId) li.setAttribute("aria-describedby", headId);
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
  // Inline searchable combobox for the /support/choices tiers
  // (supChoices.tiers), in two labeled groups: custom bundles first, then
  // native harness tiers ("<harness>.<size>"). An entry without group comes
  // from an older daemon and is a bundle. Picking one calls fill(tier),
  // which fills harness, model, and effort; launch sends those concrete fields
  // (a native tier carries no bundle, so no tier_bundle provenance), and
  // permission + plugin isolation stay the user's own. manual() returns to
  // manual selection when the user edits any of the three fields. The picker
  // hides only when the returned list is empty.
  function tierGroup(t) { return t && t.group === "native" ? "native" : "bundle"; }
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
      list = list.filter(function (t) { return !isPinToken(t && t.name) && !tierDisabled(t && t.harness); });
      // Bundles first, natives second; each group keeps the daemon's order.
      return list.filter(function (t) { return tierGroup(t) === "bundle"; })
        .concat(list.filter(function (t) { return tierGroup(t) === "native"; }));
    }
    function find(name) { return tiers().filter(function (t) { return t.name === name; })[0]; }
    function shown(t) { return [t.harness, t.provider, t.model, t.effort].filter(Boolean).join(" · "); }
    function why(t) { return t.error || (usable(t) ? "" : wsT("js.lead.tier.off", t.harness || "")); }
    // Custom Global bundle badges and per-tier overrides come from the existing
    // tier-routing GET, read once per modal open (reset) and only while tiers are listed.
    var BG = { gen: 0, at: -1, map: null, tiers: null };
    function badgeOf(t) {
      var B = window.WsBundleBadge;
      // A native tier is its harness: the plain harness chip, no bundle badge.
      if (tierGroup(t) === "native") return B && t.harness ? { native: true, harness: t.harness, title: t.harness } : null;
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
      groups: { bundle: wsT("js.lead.tier.group.bundle"), native: wsT("js.lead.tier.group.native") },
      items: function () {
        var a = [{ val: "", label: wsT("js.lead.tier.manual"), manual: true }];
        tiers().forEach(function (t) {
          var reason = why(t);
          a.push({
            val: t.name, label: t.name, sub: reason || shown(t), disabled: !!reason, title: reason || t.trace || "", badge: badgeOf(t),
            group: tierGroup(t), search: [t.bundle, t.harness, t.provider, t.model, t.effort].filter(Boolean).join(" ")
          });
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
      // Native tiers keep the picker visible with no custom bundles; only an
      // empty list (invalid routing graph, every lead harness disabled) hides it.
      box.hidden = !list.length;
      if (list.some(function (t) { return tierGroup(t) === "bundle"; })) loadBadges();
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

  // --- discrete horizontal effort Jog slider (new-session modal) -----------
  // Stops are the caller's levels (the default "" first, then the model's
  // efforts), so their count follows the harness and model. A filled primary
  // rail runs up to a circular thumb over discrete stop dots; dots and stop
  // labels are clickable, and a pointer drag previews live and commits on
  // release. Pointer listeners only record intent: the rail is measured in a
  // read phase and painted in a write phase, and one drag's move/up/cancel
  // listeners share an AbortController aborted when the drag ends (no
  // document listeners). Keyboard: Arrow keys step, Home/End jump, and
  // Backspace/Delete return to the default stop; focus stays on the slider.
  // Fill and thumb motion use transforms driven by --jog-p (0..1).
  function nsEffortJog(el, onPick, onPreview) {
    el.setAttribute("role", "slider");
    el.setAttribute("data-effort-knob", "1");
    el.setAttribute("data-effort-jog", "1");
    el.setAttribute("aria-label", wsT("js.sup.effort"));
    el.setAttribute("aria-orientation", "horizontal");
    var rail = el.appendChild(mk("div", "ns-jog-rail"));
    var fill = rail.appendChild(mk("span", "ns-jog-fill"));
    var thumbTrack = rail.appendChild(mk("span", "ns-jog-tt"));
    var thumb = thumbTrack.appendChild(mk("span", "ns-jog-thumb"));
    thumb.setAttribute("aria-hidden", "true");
    var lbls = el.appendChild(mk("div", "ns-jog-lbls"));
    lbls.setAttribute("aria-hidden", "true");
    var K = { levels: [], value: "", disabled: false };
    var dots = [], labels = [], stopSig = null, drag = null;
    function off() { return K.disabled || !K.levels.length; }
    function frac(i, n) { return n < 2 || i < 0 ? 0 : i / (n - 1); }
    function name(l) { return l || wsT("js.sup.default"); }
    function readPhase(fn) { if (typeof wsReadPhase === "function") wsReadPhase(fn); else fn(); }
    function writePhase(fn) { if (typeof wsWritePhase === "function") wsWritePhase(fn); else fn(); }
    // Read phase only: the nearest stop under clientX.
    function idxAt(x) {
      var n = K.levels.length;
      if (n < 2 || !rail.getBoundingClientRect) return 0;
      var r = rail.getBoundingClientRect();
      return Math.round(Math.max(0, Math.min(1, (x - r.left) / (r.width || 1))) * (n - 1));
    }
    function hitIdx(t) {
      var hit = t && t.closest ? t.closest("[data-jog-idx]") : null;
      var i = hit ? Number(hit.getAttribute("data-jog-idx")) : -1;
      return i >= 0 && i < K.levels.length ? i : -1;
    }
    function buildStops() {
      var lv = K.levels, sig = JSON.stringify(lv);
      if (sig === stopSig) return;
      stopSig = sig;
      rail.textContent = "";
      lbls.textContent = "";
      rail.appendChild(fill);
      dots = lv.map(function (l, i) {
        var d = rail.appendChild(mk("span", "ns-jog-dot"));
        if (d.style) d.style.left = frac(i, lv.length) * 100 + "%";
        d.setAttribute("data-effort", l);
        d.setAttribute("data-jog-idx", String(i));
        d.title = name(l);
        return d;
      });
      rail.appendChild(thumbTrack);
      labels = lv.map(function (l, i) {
        var s = lbls.appendChild(mk("span", "ns-jog-lbl" + (l ? "" : " is-def"), name(l)));
        if (s.style) s.style.left = frac(i, lv.length) * 100 + "%";
        s.setAttribute("data-jog-idx", String(i));
        s.setAttribute("data-jog-stop", l);
        return s;
      });
    }
    function render(pv) {
      var lv = K.levels, isOff = off();
      var at = pv != null ? pv : lv.indexOf(K.value);
      if (el.toggleAttribute) el.toggleAttribute("data-off", isOff);
      else if (isOff) el.setAttribute("data-off", "");
      else if (el.removeAttribute) el.removeAttribute("data-off");
      el.setAttribute("aria-disabled", String(isOff));
      el.tabIndex = isOff ? -1 : 0;
      el.setAttribute("aria-valuemin", "0");
      el.setAttribute("aria-valuemax", String(Math.max(0, lv.length - 1)));
      el.setAttribute("aria-valuenow", String(Math.max(at, 0)));
      el.setAttribute("aria-valuetext", at >= 0 && lv[at] ? lv[at] : wsT("js.sup.default"));
      el.title = isOff ? "" : wsT("js.lead.ns.effort.tip", lv.map(name).join(" · "));
      buildStops();
      if (el.style && el.style.setProperty) el.style.setProperty("--jog-p", String(frac(at, lv.length)));
      thumbTrack.hidden = at < 0;
      dots.forEach(function (d, i) {
        d.classList.toggle("passed", at >= 0 && i < at);
        d.classList.toggle("on", i === at);
      });
      labels.forEach(function (s, i) { s.classList.toggle("on", i === at); });
      if (onPreview) onPreview(isOff ? "" : (at >= 0 && lv[at] ? lv[at] : ""), isOff);
    }
    function choose(i) {
      if (i < 0 || i >= K.levels.length) return;
      var v = K.levels[i];
      K.value = v;
      render();
      onPick(v);
    }
    function endDrag(d) {
      if (!d || drag !== d) return false;
      drag = null;
      if (d.ac) d.ac.abort();
      else {
        el.removeEventListener("pointermove", onMove);
        el.removeEventListener("pointerup", onUp);
        el.removeEventListener("pointercancel", onCancel);
        el.removeEventListener("lostpointercapture", onCancel);
      }
      if (el.classList) el.classList.remove("dragging");
      return true;
    }
    // Coalesced per drag: one pending read, then one paint of the preview.
    function queueMeasure(d) {
      if (d.queued) return;
      d.queued = true;
      readPhase(function () {
        d.queued = false;
        if (drag !== d) return;
        var i = idxAt(d.x);
        writePhase(function () {
          if (drag !== d || i === d.i) return;
          d.i = i;
          render(i);
        });
      });
    }
    function onMove(e) {
      var d = drag;
      if (!d || e.pointerId !== d.id) return;
      d.x = e.clientX;
      if (d.fixed >= 0 && Math.abs(d.x - d.sx) <= 3) return;
      d.fixed = -1;
      queueMeasure(d);
    }
    function onUp(e) {
      var d = drag;
      if (!d || e.pointerId !== d.id || !endDrag(d)) return;
      if (d.fixed >= 0) { choose(d.fixed); return; }
      var x = e.clientX, sig = stopSig;
      readPhase(function () {
        var i = idxAt(x);
        writePhase(function () {
          // A newer drag, a disabled slider, or new stops drop the release.
          if (drag) return;
          if (off() || sig !== stopSig) { render(); return; }
          choose(i);
        });
      });
    }
    function onCancel(e) {
      var d = drag;
      if (!d || (e && e.pointerId != null && e.pointerId !== d.id) || !endDrag(d)) return;
      render();
    }
    el.addEventListener("pointerdown", function (e) {
      if ((e && e.button) || off() || drag) return;
      var d = {
        id: e.pointerId, x: e.clientX, sx: e.clientX, fixed: hitIdx(e.target), i: -1, queued: false,
        ac: typeof AbortController === "function" ? new AbortController() : null
      };
      drag = d;
      var opt = d.ac ? { signal: d.ac.signal } : false;
      el.addEventListener("pointermove", onMove, opt);
      el.addEventListener("pointerup", onUp, opt);
      el.addEventListener("pointercancel", onCancel, opt);
      el.addEventListener("lostpointercapture", onCancel, opt);
      if (el.setPointerCapture && e.pointerId != null) { try { el.setPointerCapture(e.pointerId); } catch (_) {} }
      if (el.classList) el.classList.add("dragging");
      if (d.fixed >= 0) { d.i = d.fixed; render(d.fixed); } else queueMeasure(d);
      if (e.preventDefault) e.preventDefault();
      if (el.focus) el.focus({ preventScroll: true });
    });
    el.addEventListener("keydown", function (e) {
      if (off() || drag || (e && e.isComposing)) return;
      var lv = K.levels, n = lv.length, cur = Math.max(0, lv.indexOf(K.value)), i;
      switch (e.key) {
        case "ArrowRight": case "ArrowUp": i = Math.min(n - 1, cur + 1); break;
        case "ArrowLeft": case "ArrowDown": i = Math.max(0, cur - 1); break;
        case "Home": i = 0; break;
        case "End": i = n - 1; break;
        case "Backspace": case "Delete": i = Math.max(0, lv.indexOf("")); break;
        default: return;
      }
      e.preventDefault();
      if (lv[i] !== K.value) choose(i);
    });
    K.set = function (levels, value, disabled) {
      var list = (levels || []).slice();
      if (value && list.indexOf(value) < 0) list.push(value);
      K.levels = list;
      K.value = value || "";
      K.disabled = !!disabled || !list.length;
      if (drag && (K.disabled || JSON.stringify(list) !== stopSig)) endDrag(drag);
      render(drag && drag.i >= 0 ? drag.i : null);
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
