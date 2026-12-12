  var shCompanion = null, shCompanionKind = "", shCompanionHost = null, shCompanionFrame = null, shCompanionMuted = false, shCompanionLevel = null;

  function shCompanionTarget(ent, refreshed, switched) {
    if (!shCompanion || shCompanionFrame === ent && !refreshed) return;
    if (shCompanionFrame && shCompanionFrame !== ent) shSend(shCompanionFrame, "companion-gate", { active: false });
    shCompanionFrame = ent;
    shCompanion.reset(ent?.f.rid, switched);
    shCompanion.trackFrame(ent?.el || null);
    if (ent) shSend(ent, "companion-gate", { active: true });
  }
  function shCompanionStop() {
    if (!shCompanion) return;
    if (shCompanionFrame) shSend(shCompanionFrame, "companion-gate", { active: false });
    shCompanionFrame = null;
    if (window.WsJank?.mode?.() !== "none") window.WsJank?.crumb("stage.dispose", { reason: shCompanionMuted ? "muted" : "level-change" });
    shCompanion.dispose();
    shCompanion = null;
    shCompanionKind = "";
  }
  function shCompanionHostStop() {
    if (!shCompanionHost) return;
    shCompanionHost.dispose();
    shCompanionHost = null;
  }
  function shCompanionSettings(opener) {
    shOpenSettings(new URL("/settings?section=companion", location.origin), opener);
  }
  function shCompanionConfigure(config) {
    if (!config || !window.WsCompanion) return;
    var level = window.WsCompanion.levelOf(config);
    if (level !== shCompanionLevel) {
      shCompanionMuted = false;
      if (shCompanionLevel !== null) {
        try { localStorage.removeItem("ws.companion.characterHidden"); } catch (_) { /* storage unavailable */ }
        shCompanion?.showCharacter?.();
      }
    }
    shCompanionLevel = level;
    // The stage kind follows the level and the scenery setting independently:
    // the avatar stage at the avatar level, otherwise a scenery-only stage
    // (rail window, no character) while a scene is chosen, otherwise none.
    var avatar = level === "avatar" && !shCompanionMuted;
    var scenery = !!config.stageScene && config.stageScene !== "off";
    var kind = avatar ? "avatar" : scenery ? "scenery" : "";
    if (shCompanionKind !== kind) shCompanionStop();
    if (level !== "messenger") shCompanionHostStop();
    if (level === "messenger") {
      if (shCompanionHost) shCompanionHost.apply(config);
      else shCompanionHost = window.WsCompanion.mountMessengerHost(config, shCompanionSettings);
      window.WsCompanionMessenger?.syncMessengerTheme?.(config.messengerTheme);
    }
    if (!kind) return;
    if (shCompanion) shCompanion.apply(config);
    else {
      if (window.WsJank?.mode?.() !== "none") window.WsJank?.crumb("stage.mount", { reason: kind + "-level" });
      shCompanionKind = kind;
      shCompanion = window.WsCompanion.mount(config, function () {
        shCompanionMuted = true;
        shCompanionStop();
      }, shCompanionSettings, undefined, { sceneryOnly: kind === "scenery" });
      if (!shWant && shOn?.loaded) shCompanionTarget(shOn);
    }
    if (kind === "avatar") window.WsCompanionMessenger?.syncMessengerTheme?.(config.messengerTheme);
  }
