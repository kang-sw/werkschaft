  // --- cross-harness session switch (Phase 2 of 261128) ----------------------
  // Hosted leads can switch across non-durable external harnesses with a
  // checkpoint handoff via POST /agents/<id>/harness. Eligible targets come
  // solely from /support/choices's harness_switch flag (never hardcoded
  // harness names), and the switcher never preselects a target harness.
  function harnessSwitchChoices(curBackend) {
    var cur = String(curBackend || "");
    var list = supChoices && Array.isArray(supChoices.harnesses) ? supChoices.harnesses : [];
    return list.filter(function (h) {
      return !!(h && h.harness_switch === true && h.available !== false && h.harness && String(h.harness) !== cur);
    });
  }
  function harnessSwitchCurrentSupported(curBackend) {
    var cur = String(curBackend || "");
    if (!cur) return false;
    if (!supChoices || !Array.isArray(supChoices.harnesses)) return true;
    var h = typeof supHarness === "function" ? supHarness(cur) : null;
    return !!(h && h.harness_switch === true);
  }
  function harnessSwitchErr(status, text) {
    var raw = String(text || "").trim();
    if (status === 409) {
      if (raw.indexOf("conversation_busy") >= 0) return wsT("js.hswitch.err.busy");
      return raw || wsT("js.hswitch.err.conflict");
    }
    if (status === 400) {
      if (raw.indexOf("harness_unsupported") >= 0) return wsT("js.hswitch.err.unsupported");
      if (raw.indexOf("harness_unchanged") >= 0) return wsT("js.hswitch.err.unchanged");
      return raw || wsT("js.hswitch.err.invalid");
    }
    if (status === 403) return raw || wsT("js.hswitch.err.forbidden");
    if (status === 404) return raw || wsT("js.hswitch.err.notfound");
    return leadErr(status, raw);
  }
  function openHarnessSwitcher(anchorBtn) {
    if (typeof leadCan === "function" && !leadCan()) return;
    if (typeof rp !== "undefined" && rp.P && rp.kind === "sess") {
      if (typeof rp.P.openHarnessSwitch === "function") rp.P.openHarnessSwitch(true);
      return;
    }
    var anchor = anchorBtn;
    if (!anchor || typeof railPopOpen !== "function") return;
    railPopOpen("sess", anchor);
    if (typeof rp !== "undefined" && rp.P && rp.kind === "sess" && typeof rp.P.openHarnessSwitch === "function") {
      rp.P.openHarnessSwitch(true);
    }
  }
