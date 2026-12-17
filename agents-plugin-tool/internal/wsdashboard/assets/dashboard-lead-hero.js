  // --- rail context menu: unified hero card -----------------------------------
  // The session menu (dashboard-lead-menu.js) leads its setup column with one
  // hero card. On the session's own harness it is "model · effort": a pick is
  // sent at once and applies from the next turn. Another harness picked in
  // its pill bar (the targets come solely from /support/choices's
  // harness_switch flag, and no target, model, or effort is ever preselected)
  // turns it into the harness switch: the same model and effort fields then
  // describe the target, and the switch is posted to /agents/<id>/harness
  // only from its own button. Its popups (model list, tooltips) stay inside
  // the menu's element, fixed to the viewport, so the menu's outside click and
  // Escape (P.back) treat them as part of the menu.

  // lmenuFuzzy scores text against query as an in-order subsequence (null
  // when it is not one): runs and word starts score higher, longer text a
  // little lower; indices are the matched characters.
  function lmenuFuzzy(text, query) {
    var q = String(query || "").toLowerCase().replace(/\s+/g, "");
    if (!q) return { score: 0, indices: [] };
    var s = String(text || "").toLowerCase(), at = -1, score = 0, run = 0, indices = [];
    for (var i = 0; i < q.length; i++) {
      var j = s.indexOf(q[i], at + 1);
      if (j < 0) return null;
      run = j === at + 1 ? run + 1 : 0;
      score += 1 + run * 2 + (j === 0 || /[^a-z0-9]/.test(s[j - 1]) ? 3 : 0);
      indices.push(j);
      at = j;
    }
    return { score: score - s.length / 100, indices: indices };
  }
  // lmenuFilter keeps the items ({id, label, sub}) query matches, best
  // first: a label match ranks above a match on the sub line alone, which
  // is listed without highlights. An empty query keeps them all, in order.
  function lmenuFilter(items, query) {
    if (!String(query || "").trim()) return items.map(function (it) { return { item: it, indices: [] }; });
    var out = [];
    items.forEach(function (it, idx) {
      var m = lmenuFuzzy(it.label, query);
      if (m) out.push({ item: it, indices: m.indices, score: m.score + 10, idx: idx });
      else if (it.sub && (m = lmenuFuzzy(it.sub, query))) out.push({ item: it, indices: [], score: m.score, idx: idx });
    });
    out.sort(function (a, b) { return b.score - a.score || a.idx - b.idx; });
    return out;
  }
  // lmenuMark writes text under box with the characters at indices marked.
  function lmenuMark(box, text, indices) {
    var str = String(text || ""), hit = Object.create(null), buf = "", on = false;
    (indices || []).forEach(function (i) { hit[i] = true; });
    function flush() {
      if (buf) box.appendChild(mk(on ? "mark" : "span", on ? "lmenu-hit" : null, buf));
      buf = "";
    }
    for (var i = 0; i < str.length; i++) {
      if (!!hit[i] !== on) { flush(); on = !on; }
      buf += str[i];
    }
    flush();
  }

  // One floating layer (the model list or the permission list) is open at
  // a time; a press outside it and its anchor, a scroll outside it, or a
  // resize closes it. Tooltips hide on a scroll or resize.
  var lmenuLayer = null, lmenuTipOn = null, lmenuDocOn = false;
  function lmenuDocInit() {
    if (lmenuDocOn || typeof document === "undefined" || !document.addEventListener) return;
    lmenuDocOn = true;
    function inside(el, t) { return !!(el && t && t.nodeType === 1 && el.contains(t)); }
    document.addEventListener("pointerdown", function (e) {
      var L = lmenuLayer;
      if (L && !inside(L.el, e.target) && !inside(L.anchor, e.target)) L.close(false);
    }, true);
    document.addEventListener("scroll", function (e) {
      var L = lmenuLayer;
      if (L && !inside(L.el, e.target)) L.close(false);
      lmenuTipHide();
    }, true);
    if (typeof window !== "undefined" && window.addEventListener) {
      window.addEventListener("resize", function () {
        if (lmenuLayer) lmenuLayer.close(false);
        lmenuTipHide();
      });
    }
  }
  // lmenuAttr and lmenuHide write only a change, so a stream redraw that
  // changes nothing records no mutation (v null removes the attribute).
  function lmenuAttr(el, k, v) {
    if (v === null) { if (el.getAttribute(k) !== null) el.removeAttribute(k); }
    else if (el.getAttribute(k) !== v) el.setAttribute(k, v);
  }
  function lmenuClass(el, cls, on) { if (el.classList.contains(cls) !== !!on) el.classList.toggle(cls, !!on); }
  function lmenuHide(el, h) { if (el.hidden !== !!h) el.hidden = !!h; }
  function lmenuLayerSet(L) {
    if (lmenuLayer && lmenuLayer !== L) lmenuLayer.close(false);
    lmenuLayer = L;
    lmenuDocInit();
  }
  function lmenuLayerDrop(el) {
    if (lmenuLayer && lmenuLayer.el === el) lmenuLayer = null;
  }
  // lmenuFloat fixes pop under anchor (above it when there is more room
  // there), at least minW wide, inside the viewport, its height capped to
  // the room it has.
  function lmenuFloat(pop, anchor, minW, fixedWidth) {
    if (!anchor || typeof anchor.getBoundingClientRect !== "function" || typeof window === "undefined" || !window.innerWidth) return;
    var a = anchor.getBoundingClientRect(), vw = window.innerWidth, vh = window.innerHeight, m = 8, gap = 4;
    var w = Math.min((fixedWidth ? minW : Math.max(minW || 0, a.width)), vw - 2 * m);
    pop.style.width = Math.round(w) + "px";
    pop.style.maxHeight = "";
    var h = pop.offsetHeight || 0, below = vh - a.bottom - gap - m, above = a.top - gap - m;
    var up = h > below && above > below, room = Math.max(0, Math.floor(up ? above : below));
    if (h > room) { pop.style.maxHeight = room + "px"; h = room; }
    pop.style.left = Math.round(Math.max(m, Math.min(a.left, vw - w - m))) + "px";
    pop.style.top = Math.round(up ? Math.max(m, a.top - gap - h) : Math.max(m, Math.min(a.bottom + gap, vh - h - m))) + "px";
  }

  // lmenuTip is a "?" button whose tooltip shows on hover or focus, and
  // stays on a click until the next one; set(text) replaces its text.
  // lmenuTipHide hides the open tooltip and reports whether it was one the
  // user opened (clicked or focused): a tooltip shown only by the hovering
  // pointer is not a layer an Escape or ArrowLeft should stop at.
  function lmenuTipHide() {
    var T = lmenuTipOn;
    lmenuTipOn = null;
    if (!T) return false;
    var held = T.pinned || (typeof document !== "undefined" && document.activeElement === T.q);
    T.hide();
    return !!held;
  }
  function lmenuTip(text) {
    var T = { el: mk("span", "lmenu-tip"), pinned: false };
    var q = T.q = T.el.appendChild(rpBtn("lmenu-q", "?"));
    q.setAttribute("aria-label", wsT("js.lmenu.help"));
    var tip = T.el.appendChild(mk("span", "lmenu-tooltip", text));
    tip.setAttribute("role", "tooltip");
    tip.id = rpId();
    tip.hidden = true;
    q.setAttribute("aria-describedby", tip.id);
    T.show = function () {
      if (lmenuTipOn !== T) lmenuTipHide();
      lmenuTipOn = T;
      lmenuDocInit();
      tip.hidden = false;
      if (typeof q.getBoundingClientRect !== "function" || typeof window === "undefined" || !window.innerWidth) return;
      var a = q.getBoundingClientRect(), vw = window.innerWidth, m = 8;
      var w = Math.min(236, vw - 2 * m);
      tip.style.width = w + "px";
      var h = tip.offsetHeight || 0, top = a.top - h - 6;
      if (top < m) top = a.bottom + 6;
      tip.style.left = Math.round(Math.max(m, Math.min(a.left - 12, vw - w - m))) + "px";
      tip.style.top = Math.round(top) + "px";
    };
    T.hide = function () {
      T.pinned = false;
      tip.hidden = true;
      if (lmenuTipOn === T) lmenuTipOn = null;
    };
    T.set = function (t) { if (tip.textContent !== t) tip.textContent = t; };
    q.addEventListener("pointerenter", function () { T.show(); });
    q.addEventListener("pointerleave", function () { if (!T.pinned) T.hide(); });
    q.addEventListener("focus", function () { T.show(); });
    q.addEventListener("blur", function () { T.hide(); });
    q.addEventListener("click", function () {
      if (T.pinned) { T.hide(); return; }
      T.show();
      T.pinned = true;
    });
    return T;
  }

  // lmenuPicker is the model field's searchable list: a trigger showing the
  // pick and a popup with a fuzzy search box (arrows, Enter, Escape) over
  // the items ({id, label, sub, isDefault}); onPick(id) runs on a pick.
  function lmenuPicker(onPick) {
    var C = { items: [], value: "", off: true, open: false, q: "", hi: -1, shown: [], sig: null };
    var el = mk("div", "lmenu-model-cb");
    var trig = el.appendChild(rpBtn("lmenu-model-trig"));
    trig.setAttribute("data-hs-model", "1");
    trig.setAttribute("aria-haspopup", "listbox");
    trig.setAttribute("aria-expanded", "false");
    var tName = trig.appendChild(mk("span", "lmenu-model-name"));
    var tSub = trig.appendChild(mk("span", "lmenu-model-sub"));
    trig.appendChild(gIcon("chev")).setAttribute("class", "i lmenu-model-chev");
    var pop = el.appendChild(mk("div", "lmenu-model-pop"));
    pop.hidden = true;
    var sw = pop.appendChild(mk("div", "lmenu-model-search-wrap"));
    sw.appendChild(luIcon("search"));
    var input = sw.appendChild(mk("input", "lmenu-model-search"));
    input.type = "text";
    input.autocomplete = "off";
    input.spellcheck = false;
    input.placeholder = wsT("js.lmenu.model.search");
    input.setAttribute("aria-label", wsT("js.lmenu.model.search"));
    var list = pop.appendChild(mk("ul", "lmenu-model-list"));
    list.id = rpId();
    list.setAttribute("role", "listbox");
    list.setAttribute("aria-label", wsT("js.sup.model"));
    input.setAttribute("aria-controls", list.id);
    C.el = el;
    C.trig = trig;
    function hiShow() {
      Array.prototype.forEach.call(list.children, function (li, i) { lmenuClass(li, "is-hi", i === C.hi); });
      var li = C.hi >= 0 ? list.children[C.hi] : null;
      if (li) {
        input.setAttribute("aria-activedescendant", li.id);
        if (li.scrollIntoView) li.scrollIntoView({ block: "nearest" });
      } else input.removeAttribute("aria-activedescendant");
    }
    function render() {
      list.textContent = "";
      C.shown = lmenuFilter(C.items, C.q);
      if (!C.shown.length) {
        C.hi = -1;
        list.appendChild(mk("li", "lmenu-model-empty", wsT("js.lead.ns.nomatch")));
        hiShow();
        return;
      }
      if (C.hi >= C.shown.length) C.hi = C.shown.length - 1;
      C.shown.forEach(function (en, i) {
        var it = en.item, sel = it.id === C.value;
        var li = list.appendChild(mk("li", "lmenu-model-opt"));
        li.id = list.id + "-" + i;
        li.setAttribute("role", "option");
        li.setAttribute("aria-selected", String(sel));
        li.setAttribute("data-model-id", it.id);
        var nm = li.appendChild(mk("span", "lmenu-model-oname" + (it.isDefault ? " is-default" : "")));
        if (en.indices.length) lmenuMark(nm, it.label, en.indices);
        else nm.textContent = it.label;
        if (it.sub) li.appendChild(mk("small", "lmenu-model-osub", it.sub));
        // No sprite carries a check; the tick is drawn by the stylesheet.
        if (sel) li.appendChild(mk("span", "lmenu-model-chk")).setAttribute("aria-hidden", "true");
        // The press keeps the focus in the search box; the click picks.
        li.addEventListener("mousedown", function (e) { e.preventDefault(); });
        li.addEventListener("click", function () { pick(it.id); });
      });
      hiShow();
    }
    function drawTrig() {
      var cur = null;
      C.items.forEach(function (it) { if (it.id === C.value) cur = it; });
      var name = cur ? cur.label : C.value || wsT("js.sup.default"), sub = cur ? cur.sub || "" : "";
      if (tName.textContent !== name) tName.textContent = name;
      lmenuClass(tName, "is-default", !C.value);
      if (tSub.textContent !== sub) tSub.textContent = sub;
      lmenuHide(tSub, !sub);
      var label = wsT("js.sup.model") + ": " + name + (sub ? " · " + sub : "");
      if (trig.getAttribute("aria-label") !== label) {
        trig.setAttribute("aria-label", label);
        trig.title = name + (sub ? " · " + sub : "");
      }
    }
    function pick(id) {
      C.close(true);
      onPick(id);
    }
    // set shows items with value picked; an open list follows a change.
    C.set = function (items, value, off) {
      var sig = JSON.stringify(items.map(function (it) { return [it.id, it.label, it.sub || ""]; }));
      var changed = sig !== C.sig || value !== C.value;
      C.items = items;
      C.sig = sig;
      C.value = value;
      C.off = !!off;
      if (trig.disabled !== C.off) trig.disabled = C.off;
      if (C.off) C.close(false);
      drawTrig();
      if (C.open && changed) render();
    };
    C.show = function () {
      if (C.off || C.open) return;
      C.open = true;
      C.q = "";
      input.value = "";
      C.hi = -1;
      C.items.forEach(function (it, i) { if (it.id === C.value) C.hi = i; });
      render();
      pop.hidden = false;
      trig.setAttribute("aria-expanded", "true");
      lmenuFloat(pop, trig, 0);
      // render ran while the list was hidden; scroll the pick into view now.
      hiShow();
      lmenuLayerSet({ el: pop, anchor: trig, close: C.close });
      if (input.focus) input.focus({ preventScroll: true });
    };
    // close hides the list, the focus back on the trigger with focus;
    // false when it was not open.
    C.close = function (focus) {
      if (!C.open) return false;
      C.open = false;
      pop.hidden = true;
      trig.setAttribute("aria-expanded", "false");
      lmenuLayerDrop(pop);
      if (focus && trig.focus) trig.focus();
      return true;
    };
    trig.addEventListener("click", function () {
      if (C.open) C.close(true);
      else C.show();
    });
    trig.addEventListener("keydown", function (e) {
      if ((e.key === "ArrowDown" || e.key === "ArrowUp") && !C.open) {
        e.preventDefault();
        C.show();
      }
    });
    input.addEventListener("input", function () {
      C.q = input.value;
      C.hi = String(C.q).trim() ? 0 : -1;
      render();
    });
    input.addEventListener("keydown", function (e) {
      var n = C.shown.length;
      if (e.isComposing) return;
      if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        e.preventDefault();
        if (!n) return;
        if (e.key === "ArrowDown") C.hi = C.hi < 0 ? 0 : (C.hi + 1) % n;
        else C.hi = C.hi <= 0 ? n - 1 : C.hi - 1;
        hiShow();
      } else if (e.key === "Enter") {
        e.preventDefault();
        if (n) pick(C.shown[C.hi >= 0 ? C.hi : 0].item.id);
      } else if (e.key === "Escape") {
        // In the rail the popover's capture listener takes Escape first and
        // closes the list through P.back; this serves any other host.
        e.preventDefault();
        e.stopPropagation();
        C.close(true);
      } else if (e.key === "Tab") C.close(false);
    });
    return C;
  }

  // lmenuEffort is the effort field's track: dots on a line with a thumb
  // on the pick (drag, click, arrows, Home, End; Backspace or Delete for
  // the default) and a labelled stop button under each dot. onPick(level)
  // runs on a pick; "" is the default.
  function lmenuEffort(onPick) {
    var E = { levels: [], value: "", off: true, sig: null, drag: -1 };
    var el = mk("div", "lmenu-eff-wrap");
    var knob = el.appendChild(mk("div", "lmenu-knob"));
    knob.setAttribute("role", "slider");
    knob.setAttribute("aria-label", wsT("js.sup.effort"));
    knob.setAttribute("aria-valuemin", "0");
    var track = knob.appendChild(mk("div", "lmenu-ktrack"));
    var thumb = null, dots = [], btns = [];
    var stops = el.appendChild(mk("div", "lmenu-eff-stops"));
    stops.setAttribute("data-hs-effort", "1");
    var none = el.appendChild(mk("p", "lmenu-eff-none", wsT("js.lmenu.effort.none")));
    none.hidden = true;
    E.el = el;
    E.knob = knob;
    function pct(i) { var n = E.levels.length; return n < 2 ? 50 : i / (n - 1) * 100; }
    function show(i) {
      dots.forEach(function (d, j) { lmenuClass(d, "on", j === i); });
      btns.forEach(function (b, j) {
        lmenuClass(b, "is-active", j === i);
        lmenuAttr(b, "aria-pressed", String(j === i));
      });
      if (!thumb) return;
      lmenuHide(thumb, i < 0);
      if (i >= 0) {
        var left = pct(i) + "%";
        if (thumb.style.left !== left) thumb.style.left = left;
      }
    }
    function build() {
      track.textContent = "";
      stops.textContent = "";
      dots = [];
      btns = [];
      E.levels.forEach(function (lv, i) {
        var d = track.appendChild(mk("span", "lmenu-kdot"));
        d.style.left = pct(i) + "%";
        d.setAttribute("data-effort", lv);
        dots.push(d);
        var b = stops.appendChild(rpBtn("lmenu-eff-stop", lv));
        b.style.left = pct(i) + "%";
        b.setAttribute("data-effort-stop", lv);
        b.addEventListener("click", function () { if (!E.off && !b.disabled) onPick(lv); });
        btns.push(b);
      });
      thumb = track.appendChild(mk("span", "lmenu-kthumb"));
      thumb.hidden = true;
    }
    // set shows levels (plus value when they lack it) with value picked.
    E.set = function (levels, value, off) {
      var all = levels.slice();
      if (value && all.indexOf(value) < 0) all.push(value);
      var sig = all.join("\n");
      E.levels = all;
      E.value = value;
      E.off = !!off || !all.length;
      if (E.sig !== sig) {
        E.sig = sig;
        build();
      }
      lmenuHide(knob, !all.length);
      lmenuHide(stops, !all.length);
      lmenuHide(none, !!all.length);
      lmenuAttr(knob, "aria-disabled", String(E.off));
      lmenuAttr(knob, "aria-valuemax", String(Math.max(0, all.length - 1)));
      var i = all.indexOf(value);
      lmenuAttr(knob, "aria-valuenow", String(Math.max(0, i)));
      lmenuAttr(knob, "aria-valuetext", value || wsT("js.sup.default"));
      lmenuAttr(knob, "data-off", E.off ? "true" : null);
      var tab = E.off ? -1 : 0;
      if (knob.tabIndex !== tab) knob.tabIndex = tab;
      btns.forEach(function (b) { if (b.disabled !== E.off) b.disabled = E.off; });
      if (E.drag < 0) show(i);
    };
    function at(e) {
      var r = track.getBoundingClientRect ? track.getBoundingClientRect() : null, n = E.levels.length;
      if (!r || !r.width || n < 2) return 0;
      return Math.round(Math.max(0, Math.min(1, (e.clientX - r.left) / r.width)) * (n - 1));
    }
    knob.addEventListener("pointerdown", function (e) {
      if (E.off || e.button) return;
      E.drag = at(e);
      if (knob.setPointerCapture && e.pointerId != null) {
        try { knob.setPointerCapture(e.pointerId); } catch (_) {}
      }
      show(E.drag);
      e.preventDefault();
      if (knob.focus) knob.focus({ preventScroll: true });
    });
    knob.addEventListener("pointermove", function (e) {
      if (E.drag < 0) return;
      var i = at(e);
      if (i !== E.drag) { E.drag = i; show(i); }
    });
    knob.addEventListener("pointerup", function () {
      if (E.drag < 0) return;
      var lv = E.levels[E.drag];
      E.drag = -1;
      if (lv !== E.value) onPick(lv);
      else show(E.levels.indexOf(E.value));
    });
    knob.addEventListener("pointercancel", function () {
      E.drag = -1;
      show(E.levels.indexOf(E.value));
    });
    knob.addEventListener("keydown", function (e) {
      if (E.off) return;
      var n = E.levels.length, cur = E.levels.indexOf(E.value), next = cur;
      if (e.key === "ArrowRight" || e.key === "ArrowUp") next = cur < 0 ? 0 : Math.min(n - 1, cur + 1);
      else if (e.key === "ArrowLeft" || e.key === "ArrowDown") next = cur < 0 ? 0 : Math.max(0, cur - 1);
      else if (e.key === "Home") next = 0;
      else if (e.key === "End") next = n - 1;
      else if (e.key === "Backspace" || e.key === "Delete") {
        e.preventDefault();
        if (E.value) onPick("");
        return;
      } else return;
      e.preventDefault();
      if (next !== cur && E.levels[next] !== undefined) onPick(E.levels[next]);
    });
    return E;
  }

  // lmenuHero owns presentation and staging; its adapter owns choices, gates,
  // immediate picks, and confirmed changes. It returns
  // {el, draw, open(focus), reset, back, focus}.
  // Optional adapter capabilities (absent for ordinary sessions):
  // requiresModel(harness) refuses the harness-default row (else the choices'
  // model_providers say so); presets() lists {value,label,sub,harness,model,
  // effort,available} rows shown inside the card, presetCurrent() names the
  // saved one ("" for a direct choice), choosePreset(value, done) saves one;
  // isDirect() false lets the saved model or effort be re-picked as a direct
  // choice; status() answers {pending, error, note} for the saved choice.
  // commit's fifth argument {explicitModel} tells a picked model (the
  // harness default included) from the target profile's fallback.
  function lmenuHero(o) {
    var H = { backend: "", target: "", tModel: "", tEffort: "", tPicked: false, preset: "", err: "", pillSig: null, preSig: null, mOff: true, eOff: true };
    function hname(k) { return typeof permHarness === "function" ? permHarness(k) : k; }
    function text(node, t) { if (node.textContent !== t) node.textContent = t; }
    var el = mk("section", "lmenu-card lmenu-hero");
    var hd = el.appendChild(mk("div", "lmenu-card-hd"));
    var title = hd.appendChild(mk("div", "lmenu-card-title"));
    var tText = title.appendChild(mk("span", null, wsT("js.lmenu.hero.model")));
    var tTip = lmenuTip(wsT("js.lmenu.hero.model.tip"));
    title.appendChild(tTip.el);
    var chip = hd.appendChild(mk("span", "lmenu-hs-cur"));
    var hs = el.appendChild(mk("div", "lmenu-hs"));
    hs.setAttribute("data-harness-switch", "1");
    hs.hidden = true;
    var bar = hs.appendChild(mk("div", "lmenu-hs-bar"));
    bar.setAttribute("role", "radiogroup");
    bar.setAttribute("aria-label", wsT("js.hswitch.target"));
    bar.setAttribute("aria-description", wsT("js.hswitch.pick"));
    var none = hs.appendChild(mk("p", "lmenu-hs-none", wsT("js.hswitch.none")));
    none.hidden = true;
    var pre = el.appendChild(mk("div", "lmenu-field lmenu-presets"));
    pre.setAttribute("data-hs-presets", "1");
    pre.hidden = true;
    pre.appendChild(mk("div", "lmenu-flbl-row")).appendChild(mk("span", "lmenu-flbl", wsT("js.lmenu.presets")));
    var preList = pre.appendChild(mk("div", "lmenu-preset-list"));
    preList.setAttribute("role", "radiogroup");
    preList.setAttribute("aria-label", wsT("js.lmenu.presets"));
    var stack = el.appendChild(mk("div", "lmenu-hero-stack"));
    var mf = stack.appendChild(mk("div", "lmenu-field"));
    var mfl = mf.appendChild(mk("div", "lmenu-flbl-row"));
    mfl.appendChild(mk("span", "lmenu-flbl", wsT("js.sup.model")));
    var mTag = mfl.appendChild(mk("span", "lmenu-model-tag", wsT("js.lmenu.target_model")));
    mTag.hidden = true;
    var picker = lmenuPicker(pickModel);
    mf.appendChild(picker.el);
    var ef = stack.appendChild(mk("div", "lmenu-field"));
    var efl = ef.appendChild(mk("div", "lmenu-flbl-row"));
    var efll = efl.appendChild(mk("div", "lmenu-flbl-l"));
    efll.appendChild(mk("span", "lmenu-flbl", wsT("js.sup.effort")));
    var eVal = efll.appendChild(mk("span", "lmenu-eff-val"));
    var eRst = efl.appendChild(rpBtn("lmenu-eff-rst", wsT("js.sup.default")));
    eRst.setAttribute("aria-label", wsT("js.sup.effort.reset"));
    eRst.hidden = true;
    var eff = lmenuEffort(pickEffort);
    ef.appendChild(eff.el);
    var cue = el.appendChild(mk("div", "lmenu-hero-cue"));
    cue.appendChild(mk("span", "lmenu-cue-dot"));
    cue.appendChild(mk("span", null, o.strings.cue));
    var foot = el.appendChild(mk("div", "lmenu-hs-foot"));
    foot.hidden = true;
    var flow = foot.appendChild(mk("span", "lmenu-hs-flow"));
    var fCur = flow.appendChild(mk("span")), fTgt = flow.appendChild(mk("b")), fRest = flow.appendChild(mk("span"));
    var go = foot.appendChild(rpBtn("lmenu-hs-go", wsT("js.hswitch.go")));
    go.setAttribute("data-hs-submit", "1");
    go.disabled = true;
    var warning = el.appendChild(mk("p", "lmenu-hs-warning"));
    var busyHint = el.appendChild(mk("p", "lmenu-hs-busy", wsT("js.hswitch.idle")));
    busyHint.hidden = true;
    var errLine = el.appendChild(mk("p", "lmenu-hs-err"));
    errLine.setAttribute("aria-live", "polite");
    errLine.setAttribute("data-hs-error", "1");
    errLine.hidden = true;
    var stLine = el.appendChild(mk("p", "lmenu-hs-status"));
    stLine.setAttribute("aria-live", "polite");
    stLine.setAttribute("data-hs-status", "1");
    stLine.hidden = true;
    if (o.mountModelReload) o.mountModelReload(title, el);

    function clearTarget() {
      H.target = H.tModel = H.tEffort = H.preset = "";
      H.tPicked = false;
    }
    function needsModel(harness) {
      if (o.requiresModel) return !!o.requiresModel(harness);
      var h = typeof supHarness === "function" ? supHarness(harness) : null;
      return !!(h && (Array.isArray(h.model_providers) || h.model_notice));
    }
    function presetList() {
      var list = o.presets ? o.presets() : null;
      return Array.isArray(list) ? list : [];
    }
    function presetCurrent() { return o.presetCurrent ? String(o.presetCurrent() || "") : ""; }
    // A preset on another harness is reachable only where a switch is.
    function presetReachable(p, cur, targets) {
      if (!p || p.available === false) return false;
      var h = String(p.harness || "");
      return !h || h === cur || targets.some(function (t) { return String(t.harness) === h && t.available; });
    }
    function presetLabel(value) {
      var p = presetList().filter(function (x) { return x.value === value; })[0];
      return p ? String(p.label || p.value) : value;
    }
    function drawPresets(cur, targets, off) {
      var list = presetList();
      lmenuHide(pre, !list.length);
      if (!list.length) return;
      var sig = list.map(function (p) { return p.value + "\u0001" + (p.label || "") + "\u0001" + (p.sub || ""); }).join("\n");
      if (H.preSig !== sig) {
        H.preSig = sig;
        preList.textContent = "";
        list.forEach(function (p) {
          var b = preList.appendChild(rpBtn("lmenu-preset", ""));
          b.textContent = "";
          b.setAttribute("role", "radio");
          b.setAttribute("data-hs-preset", String(p.value));
          b.appendChild(mk("span", "lmenu-preset-name", String(p.label || p.value)));
          if (p.sub) b.appendChild(mk("span", "lmenu-preset-sub", String(p.sub)));
          b.title = String(p.label || p.value) + (p.sub ? " — " + p.sub : "");
          b.addEventListener("click", function () { pickPreset(p.value); });
        });
      }
      var on = H.target ? H.preset : presetCurrent();
      Array.prototype.forEach.call(preList.children, function (b, i) {
        var p = list[i], checked = String(!!on && p.value === on);
        if (b.getAttribute("aria-checked") !== checked) b.setAttribute("aria-checked", checked);
        var tab = checked === "true" || (!on && i === 0) ? 0 : -1;
        if (b.tabIndex !== tab) b.tabIndex = tab;
        var disabled = off || !presetReachable(p, cur, targets);
        if (b.disabled !== disabled) b.disabled = disabled;
      });
    }
    // drawPills lists the session's harness (tinted) and the targets in the
    // choices' order; the one the fields describe is checked.
    function drawPills(cur, targets, off) {
      var all = targets.map(function (h) { return String(h.harness); });
      if (cur && all.indexOf(cur) < 0) all.unshift(cur);
      var sig = cur + "\n" + all.join("\n");
      if (H.pillSig !== sig) {
        H.pillSig = sig;
        bar.textContent = "";
        all.forEach(function (k) {
          var b = bar.appendChild(rpBtn("lmenu-hs-pill" + (k === cur ? " is-current" : ""), hname(k)));
          b.setAttribute("role", "radio");
          b.setAttribute("data-hs-target", k);
          b.title = wsT(k === cur ? "js.lmenu.hs.current" : "js.lmenu.hs.pick", hname(k));
          b.addEventListener("click", function () { pickTarget(k); });
        });
      }
      var on = H.target || cur;
      Array.prototype.forEach.call(bar.children, function (b) {
        var k = b.getAttribute("data-hs-target"), checked = String(k === on);
        if (b.getAttribute("aria-checked") !== checked) b.setAttribute("aria-checked", checked);
        var tab = k === on ? 0 : -1;
        if (b.tabIndex !== tab) b.tabIndex = tab;
        var entry = targets.filter(function (h) { return h.harness === k; })[0];
        var disabled = off || !!(entry && !entry.available);
        if (b.disabled !== disabled) b.disabled = disabled;
        var tip = entry && entry.tooltip || wsT(k === cur ? "js.lmenu.hs.current" : "js.lmenu.hs.pick", hname(k));
        if (b.title !== tip) b.title = tip;
      });
    }
    function draw() {
      var st = o.selection();
      if (!st) return;
      var cur = String(st.harness || ""), gates = o.gates(), targets = o.targets(), sw = targets.length > 0;
      if (H.backend !== cur) {
        H.backend = cur;
        clearTarget();
        H.err = "";
        picker.close(false);
      }
      if (H.target && !targets.some(function (h) { return String(h.harness) === H.target; })) clearTarget();
      var busy = !!gates.inFlight, off = busy || !gates.canControl || gates.isChild;
      var hasT = sw && !!H.target;
      if (hs.hidden !== !sw) hs.hidden = !sw;
      if (sw) {
        drawPills(cur, targets, off);
        lmenuHide(none, true);
      }
      drawPresets(cur, targets, off);
      lmenuClass(el, "has-target", hasT);
      text(tText, hasT ? o.strings.title : wsT("js.lmenu.hero.model"));
      tTip.set(wsT(hasT ? "js.hswitch.desc" : "js.lmenu.hero.model.tip"));
      text(chip, cur ? (hasT ? hname(cur) + " → " + hname(H.target) : hname(cur)) : "");
      lmenuClass(chip, "is-switch", hasT);
      lmenuHide(chip, !cur);
      var harness = hasT ? H.target : cur;
      var provider = hasT ? "" : String(st.provider || "");
      var entries = o.models(harness, provider), models = entries.map(function (m) { return String(m.id); });
      var mval = hasT ? H.tModel : String(st.model || ""), evalue = hasT ? H.tEffort : String(st.effort || "");
      var efforts = o.efforts(harness, mval, provider);
      // A staged preset keeps its server-resolved effort as listed.
      if (hasT && !H.preset && H.tEffort && efforts.indexOf(H.tEffort) < 0) H.tEffort = evalue = "";
      if (hasT && H.preset && H.tEffort && efforts.length && efforts.indexOf(H.tEffort) < 0) efforts = efforts.concat([H.tEffort]);
      H.mOff = off || !models.length;
      H.eOff = off || !efforts.length;
      var items = needsModel(harness) ? [] : [{ id: "", label: wsT("js.sup.default"), sub: wsT("js.lmenu.model.harness_default"), isDefault: true }];
      models.forEach(function (m) {
        var entry = entries.filter(function (en) { return String(en.id) === m; })[0];
        var lbl = entry && entry.display_name || "";
        items.push({ id: m, label: m, sub: lbl && lbl !== m ? lbl : "" });
      });
      if (mval && models.indexOf(mval) < 0) items.push({ id: mval, label: mval, sub: "" });
      lmenuHide(mTag, !hasT);
      picker.set(items, mval, H.mOff);
      var levels = efforts.slice();
      if (levels.length && !hasT && evalue && levels.indexOf(evalue) < 0) levels.push(evalue);
      // An adapter that cannot tell the running level apart from an
      // unsupported one (no level data yet) shows it, still not editable.
      var held = !levels.length && !hasT && !!evalue && !!o.effortUnknown && !!o.effortUnknown(harness, mval, provider);
      text(eVal, held ? evalue : !levels.length ? wsT("js.lmenu.effort.unsupported") : evalue || wsT("js.sup.default"));
      lmenuClass(eVal, "is-muted", !evalue || !levels.length);
      lmenuHide(eRst, !evalue || H.eOff);
      if (eRst.disabled !== H.eOff) eRst.disabled = H.eOff;
      eff.set(levels.length ? [""].concat(levels) : [], levels.length ? evalue : "", H.eOff);
      lmenuHide(cue, hasT);
      lmenuHide(foot, !hasT);
      if (hasT) {
        text(fCur, hname(cur) + " → ");
        text(fTgt, hname(H.target));
        text(fRest, " · " + (H.preset ? presetLabel(H.preset) : (H.tModel || wsT("js.sup.default")) + (H.tEffort ? " · " + H.tEffort : "")));
        var full = fCur.textContent + fTgt.textContent + fRest.textContent;
        if (flow.title !== full) flow.title = full;
      }
      text(go, busy ? wsT("js.hswitch.switching") : o.strings.confirm);
      var gated = hasT && !!gates.turnBusy;
      lmenuHide(busyHint, !gated);
      text(warning, hasT && o.strings.warning ? o.strings.warning(hname(H.target)) : "");
      lmenuHide(warning, !warning.textContent);
      var disabled = off || gated || !H.target || !targets.length;
      if (go.disabled !== disabled) go.disabled = disabled;
      var s = (o.status && o.status()) || {};
      var errText = H.err || String(s.error || "");
      text(errLine, errText);
      lmenuHide(errLine, !errText);
      var note = s.pending ? wsT("js.lmenu.choice.saving") : String(s.note || "");
      text(stLine, note);
      lmenuHide(stLine, !note);
      lmenuClass(stLine, "is-pending", !!s.pending);
    }
    function pickPreset(value) {
      var st = o.selection(), gates = o.gates(), targets = o.targets();
      var p = presetList().filter(function (x) { return x.value === value; })[0];
      if (!st || !p || !o.choosePreset || gates.inFlight || !gates.canControl || gates.isChild) return;
      var cur = String(st.harness || ""), h = String(p.harness || "");
      if (!presetReachable(p, cur, targets)) return;
      picker.close(false);
      H.err = "";
      if (!h || h === cur) {
        clearTarget();
        if (value !== presetCurrent()) o.choosePreset(value, completed);
        draw();
        if (o.onResize) o.onResize();
        return;
      }
      if (H.preset === value) return;
      clearTarget();
      H.target = h;
      H.preset = value;
      H.tModel = String(p.model || "");
      H.tEffort = String(p.effort || "");
      draw();
      if (o.onResize) o.onResize();
    }
    function direct() { return !o.isDirect || !!o.isDirect(); }
    function pickTarget(k) {
      var st = o.selection();
      var gates = o.gates(), entry = o.targets().filter(function (h) { return h.harness === k; })[0];
      if (!st || gates.inFlight || !gates.canControl || gates.isChild || !entry || !entry.available) return;
      var next = k === String(st.harness || "") ? "" : k;
      picker.close(false);
      if (next === H.target) return;
      clearTarget();
      if (next && o.pickTarget(next) === "commit") { o.commit(next, "", "", completed); return; }
      H.target = next;
      H.err = "";
      draw();
      if (o.onResize) o.onResize();
    }
    function pickModel(id) {
      var st = o.selection();
      if (!st || H.mOff) return;
      if (H.target) {
        H.tModel = id;
        H.tPicked = true;
        H.preset = "";
        draw();
        return;
      }
      if (id !== String(st.model || "") || !direct()) o.apply({ model: id });
    }
    function pickEffort(v) {
      var st = o.selection();
      if (!st || H.eOff) return;
      if (H.target) {
        H.tEffort = v;
        if (H.preset) { H.tPicked = true; H.preset = ""; }
        draw();
        return;
      }
      if (v !== String(st.effort || "") || !direct()) o.apply({ effort: v });
    }
    eRst.addEventListener("click", function () { if (!H.eOff) pickEffort(""); });
    bar.addEventListener("keydown", function (e) {
      if (e.key !== "ArrowRight" && e.key !== "ArrowLeft") return;
      var bs = Array.prototype.filter.call(bar.children, function (b) { return !b.disabled; });
      var i = bs.indexOf(e.target);
      if (i < 0 || !bs.length) return;
      e.preventDefault();
      var b = bs[(i + (e.key === "ArrowRight" ? 1 : bs.length - 1)) % bs.length];
      b.focus();
      b.click();
    });
    function completed(msg, live) {
      if (live === false) return;
      if (!msg) clearTarget();
      H.err = msg || "";
      draw();
      if (o.onResize) o.onResize();
    }
    go.addEventListener("click", function () {
      draw();
      if (go.disabled) return;
      picker.close(false);
      if (H.preset && o.choosePreset) o.choosePreset(H.preset, completed);
      else o.commit(H.target, H.mOff ? "" : H.tModel, H.eOff ? "" : H.tEffort, completed, { explicitModel: H.tPicked && !H.mOff });
      draw();
    });
    // open starts the harness switch afresh (no target picked), the focus
    // on the pill bar with focus.
    function open(focus) {
      picker.close(false);
      clearTarget();
      H.err = "";
      draw();
      o.load(function () { draw(); if (o.onResize) o.onResize(); });
      if (o.onResize) o.onResize();
      if (!focus || hs.hidden) return;
      var bs = Array.prototype.filter.call(bar.children, function (b) { return !b.disabled; });
      var f = bs.filter(function (b) { return !b.classList.contains("is-current"); })[0] || bs[0];
      if (f && f.focus) f.focus();
    }
    function reset() {
      picker.close(false);
      if (lmenuTipOn === tTip) tTip.hide();
      clearTarget();
      H.err = "";
      H.backend = "";
    }
    // back closes the open model list (the focus back on its trigger);
    // false when none is open.
    function back() {
      return picker.close(true);
    }
    function focus() {
      if (!picker.trig.disabled && picker.trig.focus) { picker.trig.focus(); return; }
      var f = Array.prototype.filter.call(bar.children, function (b) { return !b.disabled; })[0];
      if (f && !hs.hidden && f.focus) f.focus();
    }
    return { el: el, draw: draw, open: open, reset: reset, back: back, focus: focus };
  }
