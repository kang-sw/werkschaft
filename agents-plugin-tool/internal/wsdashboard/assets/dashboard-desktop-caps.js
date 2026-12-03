;(function () {
  // Desktop shell capabilities (window.WsDesktopCaps). A shell that declares
  // its bridges sets window.__wsDesktopCaps = { shell, apiVersion,
  // shellVersion, features } before the page's scripts run; then a feature
  // is on only when features lists it, whatever globals exist. Without a
  // well-formed declaration (an older shell, a plain browser) each feature
  // reads as on exactly when the bridge global the dashboard detected before
  // exists, so such a page behaves as it did. Every call reads the window
  // live: an older shell injects its bridges after load.
  //
  // WsDesktopCaps.present()      a well-formed declaration exists
  // WsDesktopCaps.shell()        its shell name, or "" without one
  // WsDesktopCaps.apiVersion()   its shell API version, or 0 without one
  // WsDesktopCaps.shellVersion() its shell version, or ""
  // WsDesktopCaps.features()     a copy of its feature list, or null
  // WsDesktopCaps.has(feature)   the feature is available (see above)
  // WsDesktopCaps.forWindow(win) the same API over another window object
  if (typeof window === "undefined" || window.WsDesktopCaps) return;

  function desktop(win) { return win.werkschaftDesktop; }
  // The detection each caller used before shells declared capabilities.
  var LEGACY = {
    "browser.v1": function (win) { return !!win.wsDaemonNativeBrowser; },
    "capture.v1": function (win) { return !!(win.wsDaemonNativeCapture && typeof win.wsDaemonNativeCapture.capture === "function"); },
    "drag.v1": function (win) { return !!win.wsDaemonNativeDrag; },
    "notify.v1": function (win) { return !!win.werkschaftNotify; },
    "speech.v1": function (win) { return !!win.werkschaftSpeech; },
    "theme.v1": function (win) { return !!win.werkschaftThemeBridge; },
    "update.v1": function (win) { return !!(desktop(win) && desktop(win).update); },
    "runtime-update.v1": function (win) { return !!(desktop(win) && desktop(win).runtimeUpdate); },
    "login.v1": function (win) { return !!(desktop(win) && desktop(win).login); },
    "daemon.v1": function (win) { return !!(desktop(win) && desktop(win).daemon); }
  };

  // declared returns the shell's declaration when it is well formed, else
  // null; a malformed one counts as absent rather than disabling features.
  function declared(win) {
    var c;
    try { c = win.__wsDesktopCaps; } catch (e) { return null; }
    if (!c || typeof c !== "object") return null;
    var shell = c.shell, api = c.apiVersion, list = c.features;
    if (typeof shell !== "string" || !shell) return null;
    if (typeof api !== "number" || !(api >= 1) || Math.floor(api) !== api) return null;
    if (!Array.isArray(list)) return null;
    for (var i = 0; i < list.length; i++) {
      if (typeof list[i] !== "string") return null;
    }
    if (c.shellVersion !== undefined && typeof c.shellVersion !== "string") return null;
    return c;
  }

  function forWindow(win) {
    return {
      present: function () { return !!declared(win); },
      shell: function () { var c = declared(win); return c ? c.shell : ""; },
      apiVersion: function () { var c = declared(win); return c ? c.apiVersion : 0; },
      shellVersion: function () { var c = declared(win); return c && typeof c.shellVersion === "string" ? c.shellVersion : ""; },
      features: function () { var c = declared(win); return c ? c.features.slice() : null; },
      has: function (feature) {
        if (typeof feature !== "string") return false;
        var c = declared(win);
        if (c) return c.features.indexOf(feature) !== -1;
        var legacy = Object.prototype.hasOwnProperty.call(LEGACY, feature) ? LEGACY[feature] : null;
        try { return !!(legacy && legacy(win)); } catch (e) { return false; }
      }
    };
  }

  var caps = forWindow(window);
  caps.forWindow = forWindow;
  window.WsDesktopCaps = caps;
})();

;(function () {
  window.WsDesktopTitlebarInset = {
    set: function (root, inset) {
      inset = Number(inset);
      if (!Number.isFinite(inset) || inset < 0) return false;
      var value = inset + "px";
      if (root.style.getPropertyValue("--desktop-caption-inset") === value) return false;
      root.style.setProperty("--desktop-caption-inset", value);
      return true;
    }
  };
})();
