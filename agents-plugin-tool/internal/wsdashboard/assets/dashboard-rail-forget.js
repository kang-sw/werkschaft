  // --- rail workspace forget: hold-to-confirm ------------------------------------
  // The stored workspace bar's x (.rforget) forgets the workspace only after a
  // 1.5s radial WsHoldConfirm hold, like an unsafe .drstop; a plain click or an
  // early release only shows the hold hint (rail click handler: railForgetHint).
  var forgetHeldAt = 0;
  if (window.WsHoldConfirm && railEl) {
    window.WsHoldConfirm.delegate(railEl, ".rforget", {
      mode: "radial",
      onConfirm: function (el) { forgetHeldAt = Date.now(); railForget(el); }
    });
  }
  function railForgetHint() { if (Date.now() - forgetHeldAt > 400) toast(wsT("js.hold.hint")); }
