  // Hosted adapter shared by the rail card and every session composer.
  var harnessSwitchingIds = new Set();
  function hostedHarnessAdapter(o) {
    function state() { return o.getState() || {}; }
    function gates() {
      var st = state(), id = o.getId();
      return {
        canControl: !!(st.can_control && !leadGone(st)),
        isChild: !!st.is_child,
        inFlight: harnessSwitchingIds.has(id) || leadActions.has(id) || !!o.isBusy(),
        turnBusy: st.status === "running" || !!st.compacting ||
          (id === rid && typeof leadWorking === "function" && leadWorking())
      };
    }
    return {
      selection: function () {
        var st = state();
        return { harness: String(st.backend || ""), model: String(st.model || ""), effort: String(st.effort || ""), provider: String(st.provider || "") };
      },
      gates: gates,
      targets: function () {
        var st = state(), cur = String(st.backend || "");
        if (!st.lead || st.is_child || !harnessSwitchCurrentSupported(cur)) return [];
        var keys = harnessSwitchChoices(cur).map(function (h) { return h.harness; });
        return ((supChoices && supChoices.harnesses) || []).filter(function (h) {
          return (h.harness === cur || keys.indexOf(h.harness) >= 0) && !harnessSwitchDisabled(h.harness);
        }).map(function (h) { return { harness: h.harness, available: h.available !== false, tooltip: "" }; });
      },
      models: function (harness, provider) {
        if (harnessSwitchDisabled(harness)) return [];
        var h = supHarness(harness); return h && h.available !== false ? leadModelEntries(harness, provider, false) : [];
      },
      efforts: function (harness, model, provider) {
        if (harnessSwitchDisabled(harness)) return [];
        var h = supHarness(harness), entries = leadModelEntries(harness, provider, false);
        var m = entries.filter(function (en) { return en.id === model; })[0];
        if (!h || h.available === false || !h.efforts || !h.efforts.length || (m && m.thinking === false)) return [];
        return m && Array.isArray(m.efforts) ? m.efforts.map(String) : leadEfforts(harness, model, provider);
      },
      pickTarget: function () { return "stage"; },
      apply: function (body) {
        var g = gates(), cur = String(state().backend || "");
        if (g.inFlight || !g.canControl || g.isChild) return;
        if (body && body.harness ? harnessSwitchDisabled(body.harness) : harnessSwitchDisabled(cur)) return;
        o.apply(body);
      },
      commit: function (target, model, effort, done, extra) {
        var g = gates(), st = state(), id = o.getId();
        if (!g.canControl || g.isChild || g.inFlight || g.turnBusy || !st.lead ||
            !harnessSwitchCurrentSupported(st.backend) ||
            !harnessSwitchChoices(st.backend).some(function (h) { return h.harness === target; })) return;
        var gen = o.getGen ? o.getGen() : 0, payload = { harness: target };
        if (model) {
          payload.model = model;
          // The same ID can occur on another provider in the raw catalog.
          if (extra && extra.provider) payload.provider = extra.provider;
        }
        if (effort) payload.effort = effort;
        leadActions.add(id);
        harnessSwitchingIds.add(id);
        if (o.onStart) o.onStart(id, gen);
        railPost("/agents/" + encodeURIComponent(id) + "/harness", payload, function (status, v, txt) {
          leadActions.delete(id);
          harnessSwitchingIds.delete(id);
          var live = !o.isLive || o.isLive(gen);
          if (o.onDone) o.onDone(id, gen);
          if (status === 200 && v && v.id) {
            // onUpdated may refuse the answer ({error}: completed as that
            // failure) or keep its success quiet ({quiet}: no switched toast).
            var verdict = o.onUpdated ? o.onUpdated(id, v, gen) : null;
            if (verdict && verdict.error) { done(verdict.error, live); return; }
            done("", live);
            if (!(verdict && verdict.quiet)) toast(wsT("js.hswitch.done", String(v.backend || target)));
          } else {
            var msg = harnessSwitchErr(status, txt);
            done(msg, live);
            if (!live) toast(msg);
            if (o.onError) o.onError(id, status, msg, gen);
          }
        });
      },
      load: function (refresh) {
        var gen = o.getGen ? o.getGen() : 0;
        function live() { return !o.isLive || o.isLive(gen); }
        function redraw() { if (live()) refresh(); }
        leadChoices(redraw, redraw, live);
      },
      strings: { title: wsT("js.hswitch.title"), confirm: wsT("js.hswitch.go"), cue: wsT("js.lead.menu.note") },
      onResize: o.onResize
    };
  }

  // One fixed body portal per document. Nested model lists remain part of
  // the card, so Escape unwinds the list before closing the card itself.
  var harnessPopover = null;
  function harnessPopoverClose(focus) {
    var p = harnessPopover;
    if (!p || p.el.hidden) return;
    var trigger = p.trigger, onClose = p.onClose;
    p.el.hidden = true;
    p.card.dispose();
    p.el.textContent = "";
    p.card = p.trigger = p.onClose = p.adapter = null;
    trigger.setAttribute("aria-expanded", "false");
    if (onClose) onClose();
    if (focus && trigger.isConnected) trigger.focus({ preventScroll: true });
  }
  function harnessPopoverPlace() {
    var p = harnessPopover;
    if (p && !p.el.hidden) lmenuFloat(p.el, p.trigger, 356, true);
  }
  function harnessPopoverDraw() {
    var p = harnessPopover;
    if (!p || p.el.hidden) return;
    p.card.draw();
  }
  function harnessPopoverOpen(trigger, adapter, onClose) {
    var p = harnessPopover;
    if (p && !p.el.hidden && p.trigger === trigger) { harnessPopoverClose(true); return; }
    harnessPopoverClose(false);
    if (!p) {
      var el = mk("div", "harness-popover");
      el.id = "harness-popover";
      el.hidden = true;
      el.setAttribute("role", "dialog");
      el.setAttribute("aria-label", wsT("js.lmenu.hero.model"));
      document.body.appendChild(el);
      p = harnessPopover = { el: el };
      function outside(target) {
        return !p.el.hidden && !p.trigger.contains(target) && !p.el.contains(target) && !window.WsModelPicker?.owns(p.el, target);
      }
      document.addEventListener("pointerdown", function (e) {
        if (outside(e.target)) { e.preventDefault(); harnessPopoverClose(true); }
      }, true);
      document.addEventListener("keydown", function (e) {
        if (p.el.hidden || e.key !== "Escape" || window.WsModelPicker?.owns(p.el, e.target)) return;
        e.preventDefault(); e.stopPropagation();
        if (lmenuTipHide() || p.card.back()) return;
        harnessPopoverClose(true);
      }, true);
      document.addEventListener("focusin", function (e) {
        if (outside(e.target)) harnessPopoverClose(false);
      });
      document.addEventListener("ws-account-changed", function (e) {
        if (p.el.hidden) return;
        var detail = e && e.detail;
        if (!detail || !Array.isArray(detail.disabled_harnesses)) return;
        if (supChoices) { harnessPopoverDraw(); return; }
        // The account listener clears cached choices before the replacement
        // GET. Redraw now only when the current or staged harness was disabled
        // so an unrelated event cannot close the picker and drop its state.
        var sel = p.adapter && p.adapter.selection ? p.adapter.selection() : {};
        var cur = String(sel && sel.harness || "");
        var checked = p.el.querySelector('[data-hs-target][aria-checked="true"]');
        var target = checked ? String(checked.getAttribute("data-hs-target") || "") : "";
        var staged = target && target !== cur ? target : "";
        if ((staged && harnessSwitchDisabled(staged)) ||
            (!staged && cur && harnessSwitchDisabled(cur))) harnessPopoverDraw();
      });
      window.addEventListener("resize", harnessPopoverPlace);
    }
    p.trigger = trigger;
    p.onClose = onClose;
    p.adapter = adapter;
    p.card = lmenuHero(adapter);
    p.el.appendChild(p.card.el);
    p.el.hidden = false;
    trigger.setAttribute("aria-expanded", "true");
    trigger.setAttribute("aria-controls", p.el.id);
    p.card.open(false);
    harnessPopoverPlace();
    p.card.focus();
  }
